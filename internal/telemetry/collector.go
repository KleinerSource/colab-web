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

// DiskMountInfo describes one mounted storage volume reported in DeviceTelemetry.
type DiskMountInfo struct {
	MountPoint string  `json:"mount_point"`
	Device     string  `json:"device,omitempty"`
	FSType     string  `json:"fs_type,omitempty"`
	UsedGB     float64 `json:"used_gb"`
	TotalGB    float64 `json:"total_gb"`
	FreeGB     float64 `json:"free_gb"`
	IsPrimary  bool    `json:"is_primary,omitempty"`
}

// LiveNodeSnapshot holds recent host and GPU metrics fed by a persistent worker watch stream.
type LiveNodeSnapshot struct {
	Session         string
	Streaming       bool
	CollectedAt     time.Time
	Hostname        string
	OSInfo          string
	CPUCores        int
	CPUUsagePercent float64
	RAMUsedGB       float64
	RAMTotalGB      float64
	DiskUsedGB      float64
	DiskTotalGB     float64
	Disks           []DiskMountInfo
	LibCUDAOK        bool
	DriveMounted     bool
	RcloneConfigured bool
	RcloneQuota      *colab.RcloneQuota
	GPUs             []GPUInfo
}

// LiveSnapshotProvider returns a cached live node snapshot if available and fresher than maxAge.
type LiveSnapshotProvider func(session string, maxAge time.Duration) (*LiveNodeSnapshot, bool)

// DeviceTelemetry contains live CPU/RAM/Disk/GPU/runtime metrics for a Colab VM.
type DeviceTelemetry struct {
	Session            string          `json:"session"`
	Hostname           string          `json:"hostname"`
	OSInfo             string          `json:"os_info"`
	UptimeSec          float64         `json:"uptime_sec"`
	CPUCores           int             `json:"cpu_cores"`
	Load1M             float64         `json:"load_1m"`
	CPUUsagePercent    float64         `json:"cpu_usage_percent"`
	RAMUsedMB          float64         `json:"ram_used_mb"`
	RAMTotalMB         float64         `json:"ram_total_mb"`
	DiskUsedGB         float64         `json:"disk_used_gb"`
	DiskTotalGB        float64         `json:"disk_total_gb"`
	Disks              []DiskMountInfo `json:"disks,omitempty"`
	PythonVersion      string          `json:"python_version"`
	CUDAVersion        string          `json:"cuda_version"`
	CUDAAvailable      bool            `json:"cuda_available,omitempty"`
	TorchVersion       string          `json:"torch_version"`
	TorchCUDAAvailable bool               `json:"torch_cuda_available"`
	DriveMounted       bool                          `json:"drive_mounted"`
	RcloneConfigured   bool                          `json:"rclone_configured,omitempty"`
	RcloneQuota        *colab.RcloneQuota            `json:"rclone_quota,omitempty"`
	StorageTargets     []colab.StorageTargetCapacity `json:"storage_targets,omitempty"`
	GPUs               []GPUInfo          `json:"gpus"`
	ProbeMethod        string          `json:"probe_method"` // "ssh" or "exec"
	CollectedAt        time.Time       `json:"collected_at"`
}

const sentinel = "__COLAB_WEB_TELEMETRY__"

const probeScriptCommon = `import ctypes, json, os, platform, posixpath, re, shutil, subprocess, sys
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
    "disks": [],
    "uptime_sec": 0.0,
    "cuda_version": "",
    "cuda_available": False,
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
    _ignored_fs = {"proc","sysfs","tmpfs","devtmpfs","devpts","cgroup","cgroup2","pstore","securityfs","debugfs","tracefs","configfs","fusectl","mqueue","hugetlbfs","autofs","rpc_pipefs","nfsd","binfmt_misc","bpf","nsfs","efivarfs","squashfs","iso9660","udf","ramfs","swap","fuse.lxcfs","fuse.gvfsd-fuse","fuse.portal","fuse.snapfuse","fuse.vmware-vmblock"}
    _accepted_fs = {"ext2","ext3","ext4","xfs","btrfs","zfs","f2fs","jfs","reiserfs","bcachefs","ntfs","ntfs3","fuseblk","exfat","vfat","nfs","nfs4","cifs","smb3","fuse.sshfs","ceph","glusterfs","lustre","virtiofs","9p"}
    def _unescape_mnt(s):
        out = []
        i = 0
        while i < len(s):
            if s[i] == "\\" and i + 3 < len(s) and all(c in "01234567" for c in s[i+1:i+4]):
                out.append(chr(int(s[i+1:i+4], 8)))
                i += 4
            else:
                out.append(s[i])
                i += 1
        return "".join(out)
    def _is_prefix(b, t):
        return t.startswith("/") if b == "/" else (t == b or t.startswith(b + "/"))
    _entries = []
    for _mf in ("/proc/mounts", "/etc/mtab"):
        if os.path.exists(_mf):
            with open(_mf) as _f:
                for _ln in _f:
                    _ps = _ln.strip().split()
                    if len(_ps) >= 3:
                        _entries.append((_unescape_mnt(_ps[0]), posixpath.normpath(_unescape_mnt(_ps[1])), _ps[2].lower()))
            if _entries:
                break
    _tgt = posixpath.normpath(_du_path)
    _best_hint = ""
    for _, _mp, _ in _entries:
        if _is_prefix(_mp, _tgt) and len(_mp) > len(_best_hint):
            _best_hint = _mp
    _primary_dev = os.stat(_tgt).st_dev
    _dedup = {}
    for _dev, _mp, _fs in _entries:
        _mh = (_best_hint != "" and _mp == _best_hint)
        if _fs in _ignored_fs: continue
        if _fs == "overlay" and _mp not in ("/", "/content") and not _mh: continue
        if any(_dev.startswith(p) for p in ("/dev/loop","/dev/ram","/dev/zram","/dev/sr","/dev/cdrom","/dev/fd")): continue
        if not _mh and (_mp in ("/boot","/snap","/proc","/sys","/dev","/run","/etc/hosts","/etc/hostname","/etc/resolv.conf") or any(_mp.startswith(p) for p in ("/boot/","/snap/","/proc/","/sys/","/dev/","/run/","/var/lib/docker/","/var/lib/containerd/","/var/lib/kubelet/","/var/lib/snapd/","/var/snap/"))): continue
        if not (_dev.startswith("/dev/") or _fs in _accepted_fs or _mp in ("/", "/content") or _mh): continue
        try:
            _mdu = shutil.disk_usage(_mp)
            _mdev = os.stat(_mp).st_dev
        except Exception:
            continue
        if _mdu.total == 0 or (_mdu.total < 100 * 1024 * 1024 and _mdev != _primary_dev and not _mh): continue
        _cdev = os.path.realpath(_dev) if _dev.startswith("/dev/") else _dev
        _key = ("dev:" + _cdev) if _cdev.startswith("/dev/") else (("st_dev:" + str(_mdev)) if _mdev else ("mp:" + _dev + "@" + _mp))
        _item = {"mount_point": _mp, "device": _dev, "fs_type": _fs, "used_gb": round(_mdu.used / (1024**3), 1), "total_gb": round(_mdu.total / (1024**3), 1), "free_gb": round(_mdu.free / (1024**3), 1)}
        _prev = _dedup.get(_key)
        def _prefer_mp(c, e):
            if e is None: return True
            if c == "/" and e != "/": return True
            if e == "/" and c != "/": return False
            cc, ec = _is_prefix(c, _tgt), _is_prefix(e, _tgt)
            if cc != ec: return cc
            return (len(c) < len(e)) if len(c) != len(e) else (c < e)
        if _prev is None or _prefer_mp(_mp, _prev[0]["mount_point"]):
            _dedup[_key] = (_item, _mdev)
    _disks = [v[0] for v in _dedup.values()]
    _pidx = next((i for i, v in enumerate(_dedup.values()) if v[1] == _primary_dev), -1)
    if _pidx < 0:
        _best_l = -1
        for i, d in enumerate(_disks):
            if _is_prefix(d["mount_point"], _tgt) and len(d["mount_point"]) > _best_l:
                _best_l = len(d["mount_point"])
                _pidx = i
    if _pidx >= 0:
        _disks[_pidx]["is_primary"] = True
    elif _du.total > 0:
        _disks.append({"mount_point": _tgt, "used_gb": round(_du.used / (1024**3), 1), "total_gb": round(_du.total / (1024**3), 1), "free_gb": round(_du.free / (1024**3), 1), "is_primary": True})
    _disks.sort(key=lambda d: (0 if d.get("is_primary") else 1, 0 if d["mount_point"] == "/" else 1, d["mount_point"]))
    _res["disks"] = _disks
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
    for _clib in ("libcuda.so.1", "/usr/lib64-nvidia/libcuda.so.1", "/usr/lib/x86_64-linux-gnu/libcuda.so.1", "/usr/lib64/libcuda.so.1"):
        try:
            _lib = ctypes.CDLL(_clib)
            _drv_ver = ctypes.c_int(0)
            if hasattr(_lib, "cuDriverGetVersion") and _lib.cuDriverGetVersion(ctypes.byref(_drv_ver)) == 0 and _drv_ver.value > 0:
                _res["cuda_available"] = True
                if not _res["cuda_version"]:
                    _res["cuda_version"] = f"{_drv_ver.value // 1000}.{(_drv_ver.value % 1000) // 10}"
                break
        except Exception:
            continue
    if not _res["cuda_available"] and _res["gpus"]:
        _nv = subprocess.run(["nvidia-smi"], capture_output=True, text=True, timeout=3)
        _m = re.search(r"CUDA Version:\s*([0-9]+(?:\.[0-9]+)?)", _nv.stdout or "")
        if _m:
            _res["cuda_available"] = True
            if not _res["cuda_version"]:
                _res["cuda_version"] = _m.group(1)
except Exception:
    pass
`

const torchProbeSnippet = `try:
    import importlib.util
    if importlib.util.find_spec("torch") is not None:
        import torch
        _res["torch_version"] = getattr(torch, "__version__", "")
        _t_cuda = bool(torch.cuda.is_available())
        _res["torch_cuda_available"] = _t_cuda
        if _t_cuda:
            _res["cuda_available"] = True
        _tc_ver = getattr(torch.version, "cuda", "") or ""
        if _tc_ver:
            _res["cuda_version"] = _tc_ver
except Exception:
    pass
`

const probeFooter = `print("` + sentinel + `" + json.dumps(_res))
`

const fastProbeScript = probeScriptCommon + probeFooter
const fullProbeScript = probeScriptCommon + torchProbeSnippet + probeFooter

type cacheEntry struct {
	data      *DeviceTelemetry
	expiresAt time.Time
}

type staticEnvEntry struct {
	hostname           string
	osInfo             string
	pythonVersion      string
	cudaVersion        string
	cudaAvailable      bool
	torchVersion       string
	torchCUDAAvailable bool
	expiresAt          time.Time
}

type inflightCall struct {
	done chan struct{}
	res  *DeviceTelemetry
	err  error
}

const (
	gpuBusyThresholdPercent = 15.0
	staticEnvCacheTTL       = 10 * time.Minute
	liveSnapshotMaxAge      = 15 * time.Second
)

// Collector gathers hardware telemetry from compute nodes (local Linux, SSH servers, and Colab VMs) with TTL caching and deduplication.
type Collector struct {
	runner               colab.Runner
	store                *config.Store
	sshExec              colab.SSHExecutor
	transport            *transport.Executor
	nodeReg              *nodes.Registry
	liveProvider         LiveSnapshotProvider
	ttl                  time.Duration
	mu                   sync.Mutex
	cache                map[string]cacheEntry
	staticEnvCache       map[string]staticEnvEntry
	staticInflight       map[string]bool
	inflight             map[string]*inflightCall
	lastGPUBusy          map[string]bool
	onGPUActivityChanged func(session string)
	onUptimeObserved     func(session string, uptimeSec float64, collectedAt time.Time)
	stopCh               chan struct{}
	stopOnce             sync.Once
}

// NewCollector creates a Telemetry Collector.
func NewCollector(runner colab.Runner, store *config.Store) *Collector {
	return &Collector{
		runner:         runner,
		store:          store,
		ttl:            10 * time.Second,
		cache:          make(map[string]cacheEntry),
		staticEnvCache: make(map[string]staticEnvEntry),
		staticInflight: make(map[string]bool),
		inflight:       make(map[string]*inflightCall),
		lastGPUBusy:    make(map[string]bool),
		stopCh:         make(chan struct{}),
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

// SetLiveSnapshotProvider attaches a non-blocking live overview provider (e.g. from persistent worker watch streams).
func (c *Collector) SetLiveSnapshotProvider(fn LiveSnapshotProvider) {
	c.mu.Lock()
	c.liveProvider = fn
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

// SetUptimeHook registers a callback invoked when a fresh telemetry probe reports VM uptime.
func (c *Collector) SetUptimeHook(fn func(session string, uptimeSec float64, collectedAt time.Time)) {
	c.mu.Lock()
	c.onUptimeObserved = fn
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
	liveProvider := c.liveProvider
	c.mu.Unlock()

	if liveProvider != nil {
		if snap, snapOK := liveProvider(session, maxAge); snapOK && snap != nil && snap.Streaming {
			if !ok || ce.data == nil || snap.CollectedAt.After(ce.data.CollectedAt) {
				maxUtil := 0.0
				for _, g := range snap.GPUs {
					if g.UtilPercent > maxUtil {
						maxUtil = g.UtilPercent
					}
				}
				return maxUtil, maxUtil >= gpuBusyThresholdPercent
			}
		}
	}

	if !ok || ce.data == nil {
		return 0, false
	}
	if maxAge > 0 && (ce.data.CollectedAt.IsZero() || time.Since(ce.data.CollectedAt) > maxAge) {
		return 0, false
	}
	return maxGPUUtilPercent(ce.data)
}

// CachedGPUNames returns recently observed GPU model names for session without making network calls.
func (c *Collector) CachedGPUNames(rawSession string) []string {
	session := c.canonicalKey(rawSession)
	if session == "" {
		return nil
	}
	c.mu.Lock()
	ce, ok := c.cache[session]
	liveProvider := c.liveProvider
	c.mu.Unlock()

	collect := func(gpus []GPUInfo) []string {
		if len(gpus) == 0 {
			return nil
		}
		out := make([]string, 0, len(gpus))
		for _, g := range gpus {
			if name := strings.TrimSpace(g.Name); name != "" {
				out = append(out, name)
			}
		}
		return out
	}
	if liveProvider != nil {
		if snap, snapOK := liveProvider(session, 10*time.Minute); snapOK && snap != nil {
			if names := collect(snap.GPUs); len(names) > 0 {
				return names
			}
		}
	}
	if ok && ce.data != nil {
		return collect(ce.data.GPUs)
	}
	return nil
}

// Invalidate drops any cached telemetry snapshot for session.
func (c *Collector) Invalidate(session string) {
	session = c.canonicalKey(session)
	c.mu.Lock()
	delete(c.cache, session)
	delete(c.staticEnvCache, session)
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
			delete(c.staticEnvCache, k)
			if c.lastGPUBusy[k] {
				changedSessions = append(changedSessions, k)
			}
			delete(c.lastGPUBusy, k)
		}
	}
	for k := range c.staticEnvCache {
		if nk, err := nodes.ParseNodeKey(k); err == nil && nk.Provider != nodes.ProviderColab {
			continue
		}
		if ref, err := colab.ParseSessionRef(k, config.DefaultSystemAccountID); err == nil && ref.AccountID == want {
			delete(c.staticEnvCache, k)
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
	c.mu.Lock()
	liveProvider := c.liveProvider
	for k := range c.cache {
		if _, ok := onlineSet[k]; !ok {
			delete(c.cache, k)
		}
	}
	for k := range c.staticEnvCache {
		if _, ok := onlineSet[k]; !ok {
			delete(c.staticEnvCache, k)
		}
	}
	c.mu.Unlock()

	liveSnapshots := make(map[string]*LiveNodeSnapshot)
	if liveProvider != nil {
		for _, n := range names {
			if snap, ok := liveProvider(n, 20*time.Second); ok && snap != nil && snap.Streaming {
				liveSnapshots[n] = snap
			}
		}
	}

	var toRefresh []string
	var toRefreshStatic []string
	var gpuChangedHooks []func()

	c.mu.Lock()
	for _, n := range names {
		if snap, ok := liveSnapshots[n]; ok {
			tel, needStatic := c.synthesizeFromLiveSnapshotLocked(n, snap, now)
			c.cache[n] = cacheEntry{
				data:      tel,
				expiresAt: now.Add(c.ttl),
			}
			if changed, hook := c.updateGPUBusyLocked(n, tel); changed && hook != nil {
				sessCopy := n
				gpuChangedHooks = append(gpuChangedHooks, func() { hook(sessCopy) })
			}
			if needStatic {
				toRefreshStatic = append(toRefreshStatic, n)
			}
			continue
		}
		ce, ok := c.cache[n]
		if !ok || now.After(ce.expiresAt) {
			toRefresh = append(toRefresh, n)
		}
	}
	c.mu.Unlock()

	for _, fn := range gpuChangedHooks {
		fn()
	}
	for _, n := range toRefreshStatic {
		c.refreshStaticAsync(n)
	}
	for _, n := range toRefresh {
		c.refreshAsync(n, false)
	}
}

func (c *Collector) refreshAsync(session string, forceFull bool) {
	c.mu.Lock()
	if _, ok := c.inflight[session]; ok {
		c.mu.Unlock()
		return
	}
	includeTorch := forceFull || !c.hasFreshStaticEnvLocked(session, time.Now())
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[session] = call
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		c.executeAndStore(ctx, session, call, includeTorch)
	}()
}

func (c *Collector) refreshStaticAsync(session string) {
	c.mu.Lock()
	if c.staticInflight == nil {
		c.staticInflight = make(map[string]bool)
	}
	if c.staticInflight[session] {
		c.mu.Unlock()
		return
	}
	c.staticInflight[session] = true
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.staticInflight, session)
			c.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := c.probeWithOptions(ctx, session, true)
		if err != nil || res == nil {
			return
		}
		now := time.Now()
		c.mu.Lock()
		c.recordStaticEnvLocked(session, res, now)
		if ce, ok := c.cache[session]; ok && ce.data != nil {
			c.applyStaticEnvLocked(session, ce.data, now)
		}
		uptimeHook := c.onUptimeObserved
		c.mu.Unlock()
		if res.UptimeSec > 0 && uptimeHook != nil {
			uptimeHook(session, res.UptimeSec, res.CollectedAt)
		}
	}()
}

func (c *Collector) hasFreshStaticEnvLocked(session string, now time.Time) bool {
	if c.staticEnvCache == nil {
		return false
	}
	st, ok := c.staticEnvCache[session]
	return ok && now.Before(st.expiresAt)
}

func (c *Collector) recordStaticEnvLocked(session string, res *DeviceTelemetry, now time.Time) {
	if res == nil {
		return
	}
	if c.staticEnvCache == nil {
		c.staticEnvCache = make(map[string]staticEnvEntry)
	}
	prev := c.staticEnvCache[session]
	entry := staticEnvEntry{
		hostname:           firstNonEmpty(res.Hostname, prev.hostname),
		osInfo:             firstNonEmpty(res.OSInfo, prev.osInfo),
		pythonVersion:      firstNonEmpty(res.PythonVersion, prev.pythonVersion),
		cudaVersion:        firstNonEmpty(res.CUDAVersion, prev.cudaVersion),
		cudaAvailable:      res.CUDAAvailable || res.TorchCUDAAvailable || (res.TorchVersion == "" && prev.cudaAvailable),
		torchVersion:       firstNonEmpty(res.TorchVersion, prev.torchVersion),
		torchCUDAAvailable: res.TorchCUDAAvailable || (res.TorchVersion == "" && prev.torchCUDAAvailable),
		expiresAt:          now.Add(staticEnvCacheTTL),
	}
	c.staticEnvCache[session] = entry
}

func (c *Collector) applyStaticEnvLocked(session string, tel *DeviceTelemetry, now time.Time) bool {
	if tel == nil || c.staticEnvCache == nil {
		return true
	}
	st, ok := c.staticEnvCache[session]
	if !ok {
		return true
	}
	if tel.Hostname == "" {
		tel.Hostname = st.hostname
	}
	if tel.OSInfo == "" {
		tel.OSInfo = st.osInfo
	}
	if tel.PythonVersion == "" {
		tel.PythonVersion = st.pythonVersion
	}
	if tel.CUDAVersion == "" {
		tel.CUDAVersion = st.cudaVersion
	}
	if !tel.CUDAAvailable && st.cudaAvailable {
		tel.CUDAAvailable = true
	}
	if tel.TorchVersion == "" {
		tel.TorchVersion = st.torchVersion
	}
	if !tel.TorchCUDAAvailable && st.torchCUDAAvailable {
		tel.TorchCUDAAvailable = true
	}
	return now.After(st.expiresAt)
}

func (c *Collector) synthesizeFromLiveSnapshotLocked(session string, snap *LiveNodeSnapshot, now time.Time) (*DeviceTelemetry, bool) {
	gpus := make([]GPUInfo, len(snap.GPUs))
	copy(gpus, snap.GPUs)
	disks := make([]DiskMountInfo, len(snap.Disks))
	copy(disks, snap.Disks)
	collectedAt := snap.CollectedAt
	if collectedAt.IsZero() {
		collectedAt = now
	}
	var rcloneQuota *colab.RcloneQuota
	if snap.RcloneQuota != nil {
		cp := *snap.RcloneQuota
		rcloneQuota = &cp
	}
	tel := &DeviceTelemetry{
		Session:          session,
		Hostname:         snap.Hostname,
		OSInfo:           snap.OSInfo,
		CPUCores:         snap.CPUCores,
		CPUUsagePercent:  snap.CPUUsagePercent,
		RAMUsedMB:        snap.RAMUsedGB * 1024.0,
		RAMTotalMB:       snap.RAMTotalGB * 1024.0,
		DiskUsedGB:       snap.DiskUsedGB,
		DiskTotalGB:      snap.DiskTotalGB,
		Disks:            disks,
		CUDAAvailable:    snap.LibCUDAOK && len(snap.GPUs) > 0,
		DriveMounted:     snap.DriveMounted,
		RcloneConfigured: snap.RcloneConfigured,
		RcloneQuota:      rcloneQuota,
		GPUs:             gpus,
		ProbeMethod:     "watch",
		CollectedAt:     collectedAt,
	}
	needStatic := c.applyStaticEnvLocked(session, tel, now)
	return tel, needStatic
}

func (c *Collector) updateGPUBusyLocked(session string, res *DeviceTelemetry) (bool, func(string)) {
	if res == nil {
		return false, nil
	}
	if c.lastGPUBusy == nil {
		c.lastGPUBusy = make(map[string]bool)
	}
	_, nextBusy := maxGPUUtilPercent(res)
	prevBusy, existed := c.lastGPUBusy[session]
	gpuChanged := (!existed && nextBusy) || (existed && prevBusy != nextBusy)
	if nextBusy {
		c.lastGPUBusy[session] = true
	} else {
		delete(c.lastGPUBusy, session)
	}
	return gpuChanged, c.onGPUActivityChanged
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (c *Collector) executeAndStore(ctx context.Context, session string, call *inflightCall, includeTorch bool) (*DeviceTelemetry, error) {
	completed := false
	defer func() {
		if completed {
			return
		}
		c.mu.Lock()
		if cur, ok := c.inflight[session]; ok && cur == call {
			delete(c.inflight, session)
		}
		c.mu.Unlock()
		call.err = errors.New("telemetry probe aborted")
		close(call.done)
	}()

	res, err := c.probeWithOptions(ctx, session, includeTorch)

	now := time.Now()
	c.mu.Lock()
	if cur, ok := c.inflight[session]; ok && cur == call {
		delete(c.inflight, session)
	}
	gpuChanged := false
	var hook func(string)
	var uptimeHook func(string, float64, time.Time)
	if err == nil && res != nil {
		if includeTorch {
			c.recordStaticEnvLocked(session, res, now)
		} else {
			c.applyStaticEnvLocked(session, res, now)
		}
		c.cache[session] = cacheEntry{
			data:      res,
			expiresAt: now.Add(c.ttl),
		}
		gpuChanged, hook = c.updateGPUBusyLocked(session, res)
		uptimeHook = c.onUptimeObserved
	}
	c.mu.Unlock()

	if gpuChanged && hook != nil {
		hook(session)
	}
	if err == nil && res != nil && res.UptimeSec > 0 && uptimeHook != nil {
		uptimeHook(session, res.UptimeSec, res.CollectedAt)
	}

	call.res = res
	call.err = err
	completed = true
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
	liveProvider := c.liveProvider
	c.mu.Unlock()

	if !force && liveProvider != nil {
		if snap, ok := liveProvider(session, liveSnapshotMaxAge); ok && snap != nil && snap.Streaming {
			now := time.Now()
			c.mu.Lock()
			tel, needStatic := c.synthesizeFromLiveSnapshotLocked(session, snap, now)
			c.cache[session] = cacheEntry{
				data:      tel,
				expiresAt: now.Add(c.ttl),
			}
			gpuChanged, hook := c.updateGPUBusyLocked(session, tel)
			c.mu.Unlock()
			if gpuChanged && hook != nil {
				hook(session)
			}
			if needStatic {
				c.refreshStaticAsync(session)
			}
			return tel, nil
		}
	}

	c.mu.Lock()
	if !force {
		if ce, ok := c.cache[session]; ok {
			expired := time.Now().After(ce.expiresAt)
			cached := ce.data
			c.mu.Unlock()
			if expired {
				c.refreshAsync(session, false)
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
	includeTorch := force || !c.hasFreshStaticEnvLocked(session, time.Now())
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[session] = call
	c.mu.Unlock()

	return c.executeAndStore(ctx, session, call, includeTorch)
}

func (c *Collector) probe(ctx context.Context, rawSession string) (*DeviceTelemetry, error) {
	return c.probeWithOptions(ctx, rawSession, true)
}

func (c *Collector) probeWithOptions(ctx context.Context, rawSession string, includeTorch bool) (*DeviceTelemetry, error) {
	session, provider, workDir, ref, err := c.resolveNodeAvailabilityAndWorkDir(rawSession)
	if err != nil {
		return nil, err
	}

	script := fastProbeScript
	if includeTorch {
		script = fullProbeScript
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
			stdout, stderr, execErr := tExec.Exec(probeCtx, session, cmd, strings.NewReader(script))
			if execErr != nil {
				return nil, fmt.Errorf("采集节点遥测失败 (%s): %w", strings.TrimSpace(stderr), execErr)
			}
			if tel, ok := parseTelemetry(stdout, session, method); ok {
				return tel, nil
			}
			return nil, errors.New("未收到有效的节点遥测 JSON 数据")
		}
		if sExec != nil {
			stdout, stderr, execErr := sExec.Exec(probeCtx, session, cmd, strings.NewReader(script))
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
		if stdout, _, err := tExec.Exec(probeCtx, session, "python3 -", strings.NewReader(script)); err == nil {
			if tel, ok := parseTelemetry(stdout, session, "ssh"); ok {
				return tel, nil
			}
		}
	} else if sExec != nil && c.store != nil && c.store.InspectSSHKeys().Ready {
		if stdout, _, err := sExec.Exec(probeCtx, session, "python3 -", strings.NewReader(script)); err == nil {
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
		colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(script)},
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
				if tel.TorchCUDAAvailable {
					tel.CUDAAvailable = true
				}
				return &tel, true
			}
		}
	}
	return nil, false
}
