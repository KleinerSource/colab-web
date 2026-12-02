package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/transport"
)

// GPUInfo describes an attached NVIDIA GPU on the Colab VM.
type GPUInfo struct {
	Name        string  `json:"name"`
	UtilPercent float64 `json:"util_percent"`
	MemUsedMB   float64 `json:"mem_used_mb"`
	MemTotalMB  float64 `json:"mem_total_mb"`
	TempC       float64 `json:"temp_c"`
	PowerW      float64 `json:"power_w"`
}

// DeviceTelemetry contains live CPU/RAM/Disk/GPU/runtime metrics for a Colab VM.
type DeviceTelemetry struct {
	Session            string    `json:"session"`
	Hostname           string    `json:"hostname"`
	OSInfo             string    `json:"os_info"`
	UptimeSec          float64   `json:"uptime_sec"`
	CPUCores           int       `json:"cpu_cores"`
	Load1M             float64   `json:"load_1m"`
	CPUUsagePercent    float64   `json:"cpu_usage_percent"`
	RAMUsedMB          float64   `json:"ram_used_mb"`
	RAMTotalMB         float64   `json:"ram_total_mb"`
	DiskUsedGB         float64   `json:"disk_used_gb"`
	DiskTotalGB        float64   `json:"disk_total_gb"`
	PythonVersion      string    `json:"python_version"`
	CUDAVersion        string    `json:"cuda_version"`
	TorchVersion       string    `json:"torch_version"`
	TorchCUDAAvailable bool      `json:"torch_cuda_available"`
	DriveMounted       bool      `json:"drive_mounted"`
	GPUs               []GPUInfo `json:"gpus"`
	ProbeMethod        string    `json:"probe_method"` // "ssh" or "exec"
	CollectedAt        time.Time `json:"collected_at"`
}

const sentinel = "__COLAB_WEB_TELEMETRY__"

const probeScript = `import json, os, platform, shutil, subprocess, sys
_res = {
    "hostname": platform.node(),
    "os_info": f"{platform.system()} {platform.release()}",
    "python_version": platform.python_version(),
    "cpu_cores": os.cpu_count() or 0,
    "load_1m": 0.0,
    "cpu_usage_percent": 0.0,
    "ram_used_mb": 0.0,
    "ram_total_mb": 0.0,
    "disk_used_gb": 0.0,
    "disk_total_gb": 0.0,
    "uptime_sec": 0.0,
    "cuda_version": "",
    "torch_version": "",
    "torch_cuda_available": False,
    "drive_mounted": os.path.ismount("/content/drive") or os.path.exists("/content/drive/MyDrive"),
    "gpus": []
}
try:
    _load = os.getloadavg()[0]
    _res["load_1m"] = round(_load, 2)
    if _res["cpu_cores"] > 0:
        _res["cpu_usage_percent"] = round(min(100.0, (_load / _res["cpu_cores"]) * 100.0), 1)
except Exception:
    pass
try:
    with open("/proc/uptime") as _f:
        _res["uptime_sec"] = round(float(_f.read().split()[0]), 1)
except Exception:
    pass
try:
    _mem = {}
    with open("/proc/meminfo") as _f:
        for _l in _f:
            _k, _v = _l.split(":", 1)
            _mem[_k] = int(_v.strip().split()[0])
    _tot = _mem.get("MemTotal", 0) / 1024.0
    _avail = _mem.get("MemAvailable", _mem.get("MemFree", 0)) / 1024.0
    _res["ram_total_mb"] = round(_tot, 1)
    _res["ram_used_mb"] = round(max(0.0, _tot - _avail), 1)
except Exception:
    pass
try:
    _du_path = os.path.expanduser(os.environ.get("JASNA_WORK_DIR", "/content").strip() or "/content")
    if not os.path.exists(_du_path):
        try:
            os.makedirs(_du_path, exist_ok=True)
        except Exception:
            pass
    while _du_path and _du_path != "/" and not os.path.exists(_du_path):
        _parent = os.path.dirname(_du_path)
        if not _parent or _parent == _du_path:
            break
        _du_path = _parent
    if not os.path.exists(_du_path):
        _du_path = "/"
    _du = shutil.disk_usage(_du_path)
    _res["disk_total_gb"] = round(_du.total / (1024**3), 2)
    _res["disk_used_gb"] = round(_du.used / (1024**3), 2)
except Exception:
    pass
try:
    _smi = subprocess.run(
        ["nvidia-smi", "--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits"],
        capture_output=True, text=True, timeout=4
    )
    if _smi.returncode == 0:
        for _line in _smi.stdout.strip().splitlines():
            _parts = [p.strip() for p in _line.split(",")]
            if len(_parts) >= 6:
                def _flt(x):
                    try: return float(x)
                    except Exception: return 0.0
                _res["gpus"].append({
                    "name": _parts[0],
                    "util_percent": _flt(_parts[1]),
                    "mem_used_mb": _flt(_parts[2]),
                    "mem_total_mb": _flt(_parts[3]),
                    "temp_c": _flt(_parts[4]),
                    "power_w": _flt(_parts[5]),
                })
except Exception:
    pass
try:
    import importlib.util
    if importlib.util.find_spec("torch") is not None:
        import torch
        _res["torch_version"] = getattr(torch, "__version__", "")
        _res["torch_cuda_available"] = bool(torch.cuda.is_available())
        _res["cuda_version"] = getattr(torch.version, "cuda", "") or ""
except Exception:
    pass
print("` + sentinel + `" + json.dumps(_res))
`

type cacheEntry struct {
	data      *DeviceTelemetry
	expiresAt time.Time
}

type inflightCall struct {
	done chan struct{}
	res  *DeviceTelemetry
	err  error
}

const gpuBusyThresholdPercent = 15.0

// Collector gathers hardware telemetry from compute nodes (local Linux, SSH servers, and Colab VMs) with TTL caching and deduplication.
type Collector struct {
	runner               colab.Runner
	store                *config.Store
	sshExec              colab.SSHExecutor
	transport            *transport.Executor
	nodeReg              *nodes.Registry
	ttl                  time.Duration
	mu                   sync.Mutex
	cache                map[string]cacheEntry
	inflight             map[string]*inflightCall
	lastGPUBusy          map[string]bool
	onGPUActivityChanged func(session string)
	stopCh               chan struct{}
	stopOnce             sync.Once
}

// NewCollector creates a Telemetry Collector.
func NewCollector(runner colab.Runner, store *config.Store) *Collector {
	return &Collector{
		runner:      runner,
		store:       store,
		ttl:         10 * time.Second,
		cache:       make(map[string]cacheEntry),
		inflight:    make(map[string]*inflightCall),
		lastGPUBusy: make(map[string]bool),
		stopCh:      make(chan struct{}),
	}
}

// SetSSHExecutor attaches an optional shared SSH multiplexer for fast telemetry without touching Jupyter kernels.
func (c *Collector) SetSSHExecutor(exec colab.SSHExecutor) {
	c.mu.Lock()
	c.sshExec = exec
	c.mu.Unlock()
}

// SetTransport attaches a unified multi-provider transport executor.
func (c *Collector) SetTransport(t *transport.Executor) {
	c.mu.Lock()
	c.transport = t
	c.mu.Unlock()
}

// SetRegistry attaches a unified node registry.
func (c *Collector) SetRegistry(r *nodes.Registry) {
	c.mu.Lock()
	c.nodeReg = r
	c.mu.Unlock()
}

func (c *Collector) canonicalKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if nk, err := nodes.ParseNodeKey(trimmed); err == nil {
		if nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH {
			return nk.Raw
		}
	}
	if ref, err := colab.ParseSessionRef(trimmed, config.DefaultSystemAccountID); err == nil {
		return ref.StorageKey()
	}
	return trimmed
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// SetGPUActivityHook registers a callback invoked whenever a session's cached GPU busy state changes.
func (c *Collector) SetGPUActivityHook(fn func(session string)) {
	c.mu.Lock()
	c.onGPUActivityChanged = fn
	c.mu.Unlock()
}

func maxGPUUtilPercent(tel *DeviceTelemetry) (float64, bool) {
	if tel == nil || len(tel.GPUs) == 0 {
		return 0, false
	}
	maxUtil := 0.0
	for _, g := range tel.GPUs {
		if g.UtilPercent > maxUtil {
			maxUtil = g.UtilPercent
		}
	}
	return maxUtil, maxUtil >= gpuBusyThresholdPercent
}

// CachedBusyGPU reports whether session has a fresh telemetry snapshot with GPU utilization >= 15%.
func (c *Collector) CachedBusyGPU(rawSession string, maxAge time.Duration) (float64, bool) {
	session := c.canonicalKey(rawSession)
	if session == "" {
		return 0, false
	}

	c.mu.Lock()
	ce, ok := c.cache[session]
	c.mu.Unlock()
	if !ok || ce.data == nil {
		return 0, false
	}
	if maxAge > 0 && (ce.data.CollectedAt.IsZero() || time.Since(ce.data.CollectedAt) > maxAge) {
		return 0, false
	}
	return maxGPUUtilPercent(ce.data)
}

// Invalidate drops any cached telemetry snapshot for session.
func (c *Collector) Invalidate(session string) {
	session = c.canonicalKey(session)
	c.mu.Lock()
	delete(c.cache, session)
	wasBusy := c.lastGPUBusy[session]
	delete(c.lastGPUBusy, session)
	hook := c.onGPUActivityChanged
	c.mu.Unlock()
	if wasBusy && hook != nil {
		hook(session)
	}
}

// InvalidateAccount drops all cached telemetry snapshots belonging to accountID.
func (c *Collector) InvalidateAccount(accountID string) {
	want := strings.ToLower(strings.TrimSpace(accountID))
	if want == "" {
		want = config.DefaultSystemAccountID
	}
	var changedSessions []string
	c.mu.Lock()
	for k := range c.cache {
		if nk, err := nodes.ParseNodeKey(k); err == nil && nk.Provider != nodes.ProviderColab {
			continue
		}
		if ref, err := colab.ParseSessionRef(k, config.DefaultSystemAccountID); err == nil && ref.AccountID == want {
			delete(c.cache, k)
			if c.lastGPUBusy[k] {
				changedSessions = append(changedSessions, k)
			}
			delete(c.lastGPUBusy, k)
		}
	}
	hook := c.onGPUActivityChanged
	c.mu.Unlock()
	if hook != nil {
		for _, k := range changedSessions {
			hook(k)
		}
	}
}

// StartBackground warms telemetry for online sessions on startup and refreshes expired snapshots periodically.
func (c *Collector) StartBackground() {
	go func() {
		select {
		case <-c.stopCh:
			return
		case <-time.After(1500 * time.Millisecond):
		}
		c.pollOnlineSessions()

		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-c.stopCh:
				return
			case <-ticker.C:
				c.pollOnlineSessions()
			}
		}
	}()
}

// Shutdown stops the background telemetry warm-up loop.
func (c *Collector) Shutdown() {
	c.stopOnce.Do(func() {
		close(c.stopCh)
	})
}

func (c *Collector) pollOnlineSessions() {
	if c.store == nil {
		return
	}
	var names []string
	if c.store.GetLocalNode().Enabled && runtime.GOOS == "linux" {
		names = append(names, config.LocalNodeKey)
	}
	for _, n := range c.store.EnabledSSHNodes() {
		names = append(names, nodes.FormatSSHNodeKey(n.ID))
	}
	if c.store.IsColabEnabled() {
		for _, acc := range c.store.EnabledAccounts() {
			sessPath := c.store.ResolveAccountSessionFilePath(acc.ID)
			for _, rawName := range colab.ListLocalSessionNames(sessPath) {
				names = append(names, colab.FormatSessionRef(acc.ID, rawName))
			}
		}
	}
	onlineSet := make(map[string]struct{}, len(names))
	for _, n := range names {
		onlineSet[n] = struct{}{}
	}

	now := time.Now()
	var toRefresh []string
	c.mu.Lock()
	for k := range c.cache {
		if _, ok := onlineSet[k]; !ok {
			delete(c.cache, k)
		}
	}
	for _, n := range names {
		ce, ok := c.cache[n]
		if !ok || now.After(ce.expiresAt) {
			toRefresh = append(toRefresh, n)
		}
	}
	c.mu.Unlock()

	for _, n := range toRefresh {
		c.refreshAsync(n)
	}
}

func (c *Collector) refreshAsync(session string) {
	c.mu.Lock()
	if _, ok := c.inflight[session]; ok {
		c.mu.Unlock()
		return
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[session] = call
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		c.executeAndStore(ctx, session, call)
	}()
}

func (c *Collector) executeAndStore(ctx context.Context, session string, call *inflightCall) (*DeviceTelemetry, error) {
	res, err := c.probe(ctx, session)

	c.mu.Lock()
	if cur, ok := c.inflight[session]; ok && cur == call {
		delete(c.inflight, session)
	}
	gpuChanged := false
	var hook func(string)
	if err == nil && res != nil {
		c.cache[session] = cacheEntry{
			data:      res,
			expiresAt: time.Now().Add(c.ttl),
		}
		if c.lastGPUBusy == nil {
			c.lastGPUBusy = make(map[string]bool)
		}
		_, nextBusy := maxGPUUtilPercent(res)
		prevBusy, existed := c.lastGPUBusy[session]
		gpuChanged = (!existed && nextBusy) || (existed && prevBusy != nextBusy)
		if nextBusy {
			c.lastGPUBusy[session] = true
		} else {
			delete(c.lastGPUBusy, session)
		}
		hook = c.onGPUActivityChanged
	}
	c.mu.Unlock()

	if gpuChanged && hook != nil {
		hook(session)
	}

	call.res = res
	call.err = err
	close(call.done)
	return res, err
}

func (c *Collector) resolveNodeAvailabilityAndWorkDir(rawSession string) (sessionKey string, provider nodes.ProviderKind, workDir string, colabRef colab.SessionRef, err error) {
	if nk, nErr := nodes.ParseNodeKey(rawSession); nErr == nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			if runtime.GOOS != "linux" {
				return "", nk.Provider, "", colab.SessionRef{}, errors.New("当前服务端非 Linux 宿主机，本机算力节点不可用")
			}
			if c.store == nil || !c.store.GetLocalNode().Enabled {
				return "", nk.Provider, "", colab.SessionRef{}, errors.New("本机算力节点未启用")
			}
			wd := strings.TrimSpace(c.store.GetLocalNode().WorkDir)
			if c.nodeReg != nil {
				if rwd, _, _ := c.nodeReg.ResolveNodePaths(nk.Raw); strings.TrimSpace(rwd) != "" {
					wd = rwd
				}
			}
			if wd == "" {
				wd = "~/jasna-work"
			}
			return nk.Raw, nk.Provider, wd, colab.SessionRef{}, nil
		case nodes.ProviderSSH:
			if c.store == nil {
				return "", nk.Provider, "", colab.SessionRef{}, errors.New("配置存储未初始化")
			}
			node, ok := c.store.GetSSHNode(nk.ID)
			if !ok || !node.Enabled {
				return "", nk.Provider, "", colab.SessionRef{}, fmt.Errorf("SSH 节点 %q 不存在或已禁用", nk.Raw)
			}
			wd := strings.TrimSpace(node.WorkDir)
			if c.nodeReg != nil {
				if rwd, _, _ := c.nodeReg.ResolveNodePaths(nk.Raw); strings.TrimSpace(rwd) != "" {
					wd = rwd
				}
			}
			if wd == "" {
				wd = "~/jasna-work"
			}
			return nk.Raw, nk.Provider, wd, colab.SessionRef{}, nil
		}
	}
	ref, rErr := colab.ParseSessionRef(rawSession, config.DefaultSystemAccountID)
	if rErr != nil {
		return "", nodes.ProviderColab, "", colab.SessionRef{}, rErr
	}
	key := ref.StorageKey()
	if c.store == nil || !colab.HasLocalSession(c.store.ResolveAccountSessionFilePath(ref.AccountID), ref.SessionName) {
		return key, nodes.ProviderColab, "/content", ref, fmt.Errorf("会话 %q 不存在或已离线，已拒绝采集遥测（禁止自动创建设备）", key)
	}
	return key, nodes.ProviderColab, "/content", ref, nil
}

// Collect gathers live hardware metrics for a running node/session (stale-while-revalidate unless force is true).
func (c *Collector) Collect(ctx context.Context, rawSession string, force bool) (*DeviceTelemetry, error) {
	session, _, _, _, err := c.resolveNodeAvailabilityAndWorkDir(rawSession)
	if err != nil {
		if session != "" {
			c.Invalidate(session)
		}
		return nil, err
	}

	c.mu.Lock()
	if !force {
		if ce, ok := c.cache[session]; ok {
			expired := time.Now().After(ce.expiresAt)
			cached := ce.data
			c.mu.Unlock()
			if expired {
				c.refreshAsync(session)
			}
			return cached, nil
		}
	}
	if call, ok := c.inflight[session]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.res, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[session] = call
	c.mu.Unlock()

	return c.executeAndStore(ctx, session, call)
}

func (c *Collector) probe(ctx context.Context, rawSession string) (*DeviceTelemetry, error) {
	session, provider, workDir, ref, err := c.resolveNodeAvailabilityAndWorkDir(rawSession)
	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	c.mu.Lock()
	tExec := c.transport
	sExec := c.sshExec
	c.mu.Unlock()

	if provider == nodes.ProviderLocal || provider == nodes.ProviderSSH {
		method := "ssh"
		if provider == nodes.ProviderLocal {
			method = "local"
		}
		cmd := "JASNA_WORK_DIR=" + shellQuote(workDir) + " python3 -"
		if tExec != nil {
			stdout, stderr, execErr := tExec.Exec(probeCtx, session, cmd, strings.NewReader(probeScript))
			if execErr != nil {
				return nil, fmt.Errorf("采集节点遥测失败 (%s): %w", strings.TrimSpace(stderr), execErr)
			}
			if tel, ok := parseTelemetry(stdout, session, method); ok {
				return tel, nil
			}
			return nil, errors.New("未收到有效的节点遥测 JSON 数据")
		}
		if sExec != nil {
			stdout, stderr, execErr := sExec.Exec(probeCtx, session, cmd, strings.NewReader(probeScript))
			if execErr != nil {
				return nil, fmt.Errorf("采集节点遥测失败 (%s): %w", strings.TrimSpace(stderr), execErr)
			}
			if tel, ok := parseTelemetry(stdout, session, method); ok {
				return tel, nil
			}
			return nil, errors.New("未收到有效的节点遥测 JSON 数据")
		}
		return nil, fmt.Errorf("节点 %s 的执行传输通道未就绪", session)
	}

	// Colab: prefer the single-tunnel multiplexed SSH pool / transport (~60ms, zero Jupyter kernel blocking),
	// falling back to `colab exec` if SSH keys are not configured or external 429 occurs.
	if tExec != nil && c.store != nil && c.store.InspectSSHKeys().Ready {
		if stdout, _, err := tExec.Exec(probeCtx, session, "python3 -", strings.NewReader(probeScript)); err == nil {
			if tel, ok := parseTelemetry(stdout, session, "ssh"); ok {
				return tel, nil
			}
		}
	} else if sExec != nil && c.store != nil && c.store.InspectSSHKeys().Ready {
		if stdout, _, err := sExec.Exec(probeCtx, session, "python3 -", strings.NewReader(probeScript)); err == nil {
			if tel, ok := parseTelemetry(stdout, session, "ssh"); ok {
				return tel, nil
			}
		}
	}

	if c.runner == nil {
		return nil, errors.New("Colab runner 未配置")
	}
	res, err := c.runner.Run(
		probeCtx,
		colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(probeScript)},
		"exec", "-s", ref.SessionName, "--timeout", "20",
	)
	if err != nil {
		return nil, fmt.Errorf("采集设备遥测失败: %w", err)
	}
	tel, ok := parseTelemetry(res.Stdout, session, "exec")
	if !ok {
		return nil, errors.New("未收到有效的遥测 JSON 数据")
	}
	return tel, nil
}

func parseTelemetry(stdout, session, method string) (*DeviceTelemetry, bool) {
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, sentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(sentinel):])
			var tel DeviceTelemetry
			if err := json.Unmarshal([]byte(raw), &tel); err == nil {
				tel.Session = session
				tel.ProbeMethod = method
				tel.CollectedAt = time.Now()
				if tel.GPUs == nil {
					tel.GPUs = []GPUInfo{}
				}
				return &tel, true
			}
		}
	}
	return nil, false
}
