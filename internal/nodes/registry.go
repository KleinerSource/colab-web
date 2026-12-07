package nodes

import (
	"context"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

// ProbeFunc probes lightweight OS and GPU status for a local or SSH node.
type ProbeFunc func(ctx context.Context, nodeKey string) (ProbeSummary, error)

// Registry aggregates local, remote SSH, and optional Google Colab compute nodes into a unified SessionInfo view.
type Registry struct {
	store            *config.Store
	colabSvc         *colab.Service
	probeFn          ProbeFunc
	activityProvider func(key string) (bool, string)
	onChange         func([]colab.SessionInfo)

	mu         sync.RWMutex
	probeCache map[string]ProbeSummary

	bgMu       sync.Mutex
	started    bool
	warming    bool
	lastWarmAt time.Time
	stopCh     chan struct{}
	stopOnce   sync.Once
}

// NewRegistry constructs a unified node registry.
func NewRegistry(store *config.Store, colabSvc *colab.Service) *Registry {
	return &Registry{
		store:      store,
		colabSvc:   colabSvc,
		probeCache: make(map[string]ProbeSummary),
		stopCh:     make(chan struct{}),
	}
}

// SetProbeFunc registers the lightweight host/GPU probe implementation.
func (r *Registry) SetProbeFunc(fn ProbeFunc) {
	r.mu.Lock()
	r.probeFn = fn
	r.mu.Unlock()
}

// SetActivityProvider attaches a callback returning active Jasna/download/terminal/GPU labels for a node key.
func (r *Registry) SetActivityProvider(fn func(key string) (bool, string)) {
	r.mu.Lock()
	r.activityProvider = fn
	r.mu.Unlock()
}

// SetChangeHook registers a callback invoked when background node probes update the unified node snapshot.
func (r *Registry) SetChangeHook(fn func([]colab.SessionInfo)) {
	r.mu.Lock()
	r.onChange = fn
	r.mu.Unlock()
}

// UpdateProbeCache stores a fresh probe summary (e.g. from test connection or telemetry).
func (r *Registry) UpdateProbeCache(nodeKey string, summary ProbeSummary) {
	if r == nil || strings.TrimSpace(nodeKey) == "" {
		return
	}
	if summary.ProbedAtSec == 0 {
		summary.ProbedAtSec = time.Now().Unix()
	}
	r.mu.Lock()
	r.probeCache[nodeKey] = summary
	r.mu.Unlock()
}

// MergeLiveProbe merges fresh online OS/arch/GPU telemetry pushed by Jasna's persistent watch stream
// into probeCache while preserving existing HomeDir / LatencyMs metadata so background SSH probes can be skipped.
func (r *Registry) MergeLiveProbe(nodeKey string, update ProbeSummary) {
	if r == nil || strings.TrimSpace(nodeKey) == "" {
		return
	}
	if update.ProbedAtSec == 0 {
		update.ProbedAtSec = time.Now().Unix()
	}
	r.mu.Lock()
	prev := r.probeCache[nodeKey]
	if update.HomeDir == "" {
		update.HomeDir = prev.HomeDir
	}
	if update.LatencyMs == 0 {
		update.LatencyMs = prev.LatencyMs
	}
	if update.OSInfo == "" {
		update.OSInfo = prev.OSInfo
	}
	if update.Arch == "" {
		update.Arch = prev.Arch
	}
	if len(update.GPUNames) == 0 && len(prev.GPUNames) > 0 {
		update.GPUNames = append([]string(nil), prev.GPUNames...)
		update.GPUCount = prev.GPUCount
	}
	if update.DriverVer == "" {
		update.DriverVer = prev.DriverVer
	}
	r.probeCache[nodeKey] = update
	r.mu.Unlock()
}

// InvalidateNode drops cached probe metadata for nodeKey.
func (r *Registry) InvalidateNode(nodeKey string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.probeCache, nodeKey)
	r.mu.Unlock()
}

// StartBackground begins periodic lightweight probing of enabled local and SSH nodes.
func (r *Registry) StartBackground() {
	r.bgMu.Lock()
	if r.started {
		r.bgMu.Unlock()
		return
	}
	r.started = true
	r.bgMu.Unlock()

	go func() {
		// Brief initial warm-up shortly after startup.
		select {
		case <-time.After(200 * time.Millisecond):
		case <-r.stopCh:
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		list := r.refreshLocalAndSSHNodes(ctx, true)
		cancel()
		r.emitChanged(list)

		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.stopCh:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				list := r.refreshLocalAndSSHNodesWithSkip(ctx, true, 45*time.Second)
				cancel()
				r.emitChanged(list)
			}
		}
	}()
}

// Shutdown stops background polling.
func (r *Registry) Shutdown() {
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
}

func (r *Registry) emitChanged(list []colab.SessionInfo) {
	r.mu.RLock()
	fn := r.onChange
	r.mu.RUnlock()
	if fn != nil {
		fn(list)
	}
}

// RefreshAsync refreshes local and SSH node probes in the background while keeping cached Colab nodes, then notifies onChange.
func (r *Registry) RefreshAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list := r.refreshLocalAndSSHNodes(ctx, true)
		select {
		case <-r.stopCh:
			return
		default:
		}
		r.emitChanged(list)
	}()
}

// EnsureWarmAsync triggers a single non-blocking background warm-up when unprobed local/SSH nodes or uncached Colab sessions exist.
func (r *Registry) EnsureWarmAsync() {
	if r == nil {
		return
	}
	select {
	case <-r.stopCh:
		return
	default:
	}

	r.mu.RLock()
	hasProbeFn := r.probeFn != nil
	needWarm := false
	if hasProbeFn && r.store != nil {
		ln := r.store.GetLocalNode()
		if runtime.GOOS == "linux" && ln.Enabled {
			if s, ok := r.probeCache[config.LocalNodeKey]; !ok || s.ProbedAtSec == 0 {
				needWarm = true
			}
		}
		if !needWarm {
			for _, n := range r.store.EnabledSSHNodes() {
				key := FormatSSHNodeKey(n.ID)
				if s, ok := r.probeCache[key]; !ok || s.ProbedAtSec == 0 {
					needWarm = true
					break
				}
			}
		}
	}
	r.mu.RUnlock()

	if !needWarm && r.colabSvc != nil && (r.store == nil || r.store.IsColabEnabled()) {
		if _, hasColab := r.colabSvc.CachedSessions(); !hasColab {
			needWarm = true
		}
	}
	if !needWarm {
		return
	}

	r.bgMu.Lock()
	if r.warming || (!r.lastWarmAt.IsZero() && time.Since(r.lastWarmAt) < 5*time.Second) {
		r.bgMu.Unlock()
		return
	}
	r.warming = true
	r.lastWarmAt = time.Now()
	r.bgMu.Unlock()

	go func() {
		defer func() {
			r.bgMu.Lock()
			r.warming = false
			r.bgMu.Unlock()
		}()
		select {
		case <-r.stopCh:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list := r.refreshLocalAndSSHNodes(ctx, false)
		select {
		case <-r.stopCh:
			return
		default:
		}
		r.emitChanged(list)
	}()
}

func normalizeColabSessions(list []colab.SessionInfo) []colab.SessionInfo {
	if len(list) == 0 {
		return nil
	}
	out := make([]colab.SessionInfo, len(list))
	copy(out, list)
	for i := range out {
		if out[i].Provider == "" {
			out[i].Provider = string(ProviderColab)
		}
		if out[i].Capabilities == nil {
			out[i].Capabilities = colab.DefaultCapabilitiesForProvider("colab")
		}
		if out[i].WorkDir == "" {
			out[i].WorkDir = "/content"
		}
		if strings.TrimSpace(out[i].ConnectURL) == "" && strings.TrimSpace(out[i].Endpoint) != "" {
			out[i].ConnectURL = colab.BuildConnectURL("", out[i].Endpoint)
		}
	}
	return out
}

func (r *Registry) composeSnapshot(colabList []colab.SessionInfo) []colab.SessionInfo {
	if r == nil {
		return []colab.SessionInfo{}
	}
	r.mu.RLock()
	probeSnapshot := make(map[string]ProbeSummary, len(r.probeCache))
	for k, v := range r.probeCache {
		probeSnapshot[k] = v
	}
	r.mu.RUnlock()

	var out []colab.SessionInfo
	if r.store != nil {
		ln := r.store.GetLocalNode()
		if runtime.GOOS == "linux" && ln.Enabled {
			out = append(out, r.buildLocalNodeSessionWithSummary(ln, probeSnapshot[config.LocalNodeKey]))
		}
		sshNodes := r.store.EnabledSSHNodes()
		for _, n := range sshNodes {
			key := FormatSSHNodeKey(n.ID)
			out = append(out, r.buildSSHNodeSessionWithSummary(n, probeSnapshot[key]))
		}
	}
	if r.colabSvc != nil && (r.store == nil || r.store.IsColabEnabled()) {
		out = append(out, normalizeColabSessions(colabList)...)
	}
	if out == nil {
		out = []colab.SessionInfo{}
	}
	return out
}

// HasWarmColabSnapshot reports whether Colab session discovery has completed at least one snapshot refresh
// (or Colab is disabled/unconfigured), so callers avoid mistaking cold startup state for reclaimed VMs.
func (r *Registry) HasWarmColabSnapshot() bool {
	if r == nil || r.colabSvc == nil {
		return true
	}
	if r.store != nil && !r.store.IsColabEnabled() {
		return true
	}
	_, ok := r.colabSvc.CachedSessions()
	return ok
}

// CanTrustColabRemovalForNode reports whether the Colab account owning nodeKey
// has completed at least one clean (error-free) session refresh.
func (r *Registry) CanTrustColabRemovalForNode(nodeKey string) bool {
	if r == nil || r.colabSvc == nil {
		return true
	}
	if r.store != nil && !r.store.IsColabEnabled() {
		return true
	}
	if !r.HasWarmColabSnapshot() {
		return false
	}
	if ref, err := colab.ParseSessionRef(nodeKey, config.DefaultSystemAccountID); err == nil {
		snap := r.colabSvc.CachedAccountSnapshot(ref.AccountID)
		if !snap.HasSessions || strings.TrimSpace(snap.SessionError) != "" {
			return false
		}
	}
	return true
}

// CachedNodes returns the current unified node snapshot strictly from cached probes and cached Colab sessions (non-blocking).
func (r *Registry) CachedNodes() []colab.SessionInfo {
	if r == nil {
		return []colab.SessionInfo{}
	}
	var colabList []colab.SessionInfo
	if r.colabSvc != nil && (r.store == nil || r.store.IsColabEnabled()) {
		if cached, ok := r.colabSvc.CachedSessions(); ok {
			colabList = cached
		}
	}
	return r.composeSnapshot(colabList)
}

// EmitSnapshot emits the latest cached unified node list via onChange without blocking on network probes.
func (r *Registry) EmitSnapshot() {
	var colabList []colab.SessionInfo
	if r.colabSvc != nil && (r.store == nil || r.store.IsColabEnabled()) {
		if cached, ok := r.colabSvc.CachedSessions(); ok {
			colabList = cached
		}
	}
	r.EmitSnapshotWithColab(colabList)
}

// EmitSnapshotWithColab immediately emits local + SSH nodes (from cached probes only, zero network blocking)
// combined with the already-fresh colabList over onChange.
func (r *Registry) EmitSnapshotWithColab(colabList []colab.SessionInfo) {
	if r == nil {
		return
	}
	r.emitChanged(r.composeSnapshot(colabList))
}

func (r *Registry) refreshLocalAndSSHNodes(ctx context.Context, forceProbes bool) []colab.SessionInfo {
	return r.refreshLocalAndSSHNodesWithSkip(ctx, forceProbes, 0)
}

func (r *Registry) refreshLocalAndSSHNodesWithSkip(ctx context.Context, forceProbes bool, skipFreshOnlineTTL time.Duration) []colab.SessionInfo {
	if r == nil {
		return []colab.SessionInfo{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var out []colab.SessionInfo
	if r.store != nil {
		ln := r.store.GetLocalNode()
		if runtime.GOOS == "linux" && ln.Enabled {
			out = append(out, r.buildLocalNodeSessionWithSkip(ctx, ln, forceProbes, skipFreshOnlineTTL))
		}
		sshNodes := r.store.EnabledSSHNodes()
		if len(sshNodes) > 0 {
			out = append(out, r.buildSSHNodeSessionsWithSkip(ctx, sshNodes, forceProbes, skipFreshOnlineTTL)...)
		}
	}
	if r.colabSvc != nil && (r.store == nil || r.store.IsColabEnabled()) {
		if cached, ok := r.colabSvc.CachedSessions(); ok {
			out = append(out, normalizeColabSessions(cached)...)
		} else if list, err := r.colabSvc.ListSessionsWithOptions(ctx, false); err == nil {
			out = append(out, normalizeColabSessions(list)...)
		} else if cached, ok := r.colabSvc.CachedSessions(); ok {
			out = append(out, normalizeColabSessions(cached)...)
		}
	}
	if out == nil {
		out = []colab.SessionInfo{}
	}
	return out
}

// ResolveNodeHome returns the canonical home directory on the target node for ~ expansion.
func (r *Registry) ResolveNodeHome(rawKey string) string {
	nk, err := ParseNodeKey(rawKey)
	if err != nil {
		return "/root"
	}
	switch nk.Provider {
	case ProviderLocal:
		home, _ := os.UserHomeDir()
		if strings.TrimSpace(home) == "" {
			return "/root"
		}
		return strings.TrimRight(strings.TrimSpace(home), "/")
	case ProviderSSH:
		r.mu.RLock()
		probe := r.probeCache[nk.Raw]
		r.mu.RUnlock()
		if home := strings.TrimSpace(probe.HomeDir); home != "" {
			return strings.TrimRight(home, "/")
		}
		if r.store != nil {
			if node, ok := r.store.GetSSHNode(nk.ID); ok {
				if node.User == "" || node.User == "root" || node.EffectiveSudoEnabled() {
					return "/root"
				}
				return "/home/" + node.User
			}
		}
		return "/root"
	default:
		return "/root"
	}
}

// ResolveNodePaths returns effective (workDir, jasnaRoot, downloadDir) for any node key.
func (r *Registry) ResolveNodePaths(rawKey string) (workDir, jasnaRoot, downloadDir string) {
	workDir, jasnaRoot, downloadDir, _ = r.ResolveNodePathsFull(rawKey)
	return workDir, jasnaRoot, downloadDir
}

// ResolveNodePathsFull returns effective (workDir, jasnaRoot, downloadDir, outputDir) for any node key.
func (r *Registry) ResolveNodePathsFull(rawKey string) (workDir, jasnaRoot, downloadDir, outputDir string) {
	nk, err := ParseNodeKey(rawKey)
	if err != nil {
		return "/content", "/root/jasna-pipeline", "/content/jasna-inputs", ""
	}
	switch nk.Provider {
	case ProviderLocal:
		home, _ := os.UserHomeDir()
		if home == "" {
			home = "/root"
		}
		ln := r.store.GetLocalNode()
		jCfg := r.store.ResolveLocalNodeJasnaConfig()
		workDir = ln.WorkDir
		if workDir == "" {
			workDir = path.Join(strings.TrimRight(home, "/"), "jasna-workspace")
		} else {
			workDir = config.ExpandUnixTilde(workDir, home)
		}
		jasnaRoot = config.ExpandUnixTilde(jCfg.JasnaRoot, home)
		downloadDir = config.ExpandUnixTilde(jCfg.DownloadDir, home)
		outputDir = ln.OutputDir
		if strings.TrimSpace(outputDir) == "" {
			outputDir = jCfg.OutputDir
		}
		outputDir = config.ExpandUnixTilde(outputDir, home)
		return workDir, jasnaRoot, downloadDir, outputDir

	case ProviderSSH:
		node, ok := r.store.GetSSHNode(nk.ID)
		jCfg := r.store.ResolveSSHNodeJasnaConfig(nk.ID)
		r.mu.RLock()
		probe := r.probeCache[nk.Raw]
		r.mu.RUnlock()

		home := probe.HomeDir
		if home == "" && ok {
			if node.User == "" || node.User == "root" || node.EffectiveSudoEnabled() {
				home = "/root"
			} else {
				home = "/home/" + node.User
			}
		}
		workDir = ""
		outputDir = ""
		if ok {
			workDir = node.WorkDir
			outputDir = node.OutputDir
		}
		if strings.TrimSpace(outputDir) == "" {
			outputDir = jCfg.OutputDir
		}
		if workDir == "" {
			workDir = "~/jasna-workspace"
		}
		if home != "" {
			workDir = config.ExpandUnixTilde(workDir, home)
			jasnaRoot = config.ExpandUnixTilde(jCfg.JasnaRoot, home)
			downloadDir = config.ExpandUnixTilde(jCfg.DownloadDir, home)
			outputDir = config.ExpandUnixTilde(outputDir, home)
		} else {
			jasnaRoot = jCfg.JasnaRoot
			downloadDir = jCfg.DownloadDir
		}
		return workDir, jasnaRoot, downloadDir, outputDir

	default:
		jCfg := r.store.ResolveColabSessionJasnaConfig(nk.AccountID, nk.Raw)
		return "/content",
			config.ExpandUnixTilde(jCfg.JasnaRoot, "/root"),
			config.ExpandUnixTilde(jCfg.DownloadDir, "/root"),
			config.ExpandUnixTilde(strings.TrimSpace(jCfg.OutputDir), "/root")
	}
}

// ListNodes returns the unified list of compute nodes across local, SSH, and optional Colab providers.
func (r *Registry) ListNodes(ctx context.Context, force bool, providerFilter, accountFilter string) ([]colab.SessionInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pFilter := strings.ToLower(strings.TrimSpace(providerFilter))
	aFilter := strings.TrimSpace(accountFilter)
	if aFilter == "all" {
		aFilter = ""
	}

	var out []colab.SessionInfo

	// 1. Local Linux GPU node
	if (pFilter == "" || pFilter == "all" || pFilter == string(ProviderLocal)) && aFilter == "" {
		ln := r.store.GetLocalNode()
		if runtime.GOOS == "linux" && ln.Enabled {
			out = append(out, r.buildLocalNodeSession(ctx, ln, force))
		}
	}

	// 2. Remote SSH server nodes
	if (pFilter == "" || pFilter == "all" || pFilter == string(ProviderSSH)) && aFilter == "" {
		sshNodes := r.store.EnabledSSHNodes()
		if len(sshNodes) > 0 {
			sshItems := r.buildSSHNodeSessions(ctx, sshNodes, force)
			out = append(out, sshItems...)
		}
	}

	// 3. Optional Google Colab nodes
	if (pFilter == "" || pFilter == "all" || pFilter == string(ProviderColab)) && r.colabSvc != nil && r.store.IsColabEnabled() {
		var (
			colabList []colab.SessionInfo
			err       error
		)
		if aFilter != "" {
			colabList, err = r.colabSvc.ListSessionsForAccount(ctx, aFilter, force)
		} else {
			colabList, err = r.colabSvc.ListSessionsWithOptions(ctx, force)
		}
		if err == nil {
			out = append(out, normalizeColabSessions(colabList)...)
		} else {
			var (
				fallback []colab.SessionInfo
				hasFB    bool
			)
			if aFilter != "" {
				fallback, hasFB = r.colabSvc.CachedSessionsForAccount(aFilter)
			} else {
				fallback, hasFB = r.colabSvc.CachedSessions()
			}
			if hasFB {
				out = append(out, normalizeColabSessions(fallback)...)
			} else if pFilter == string(ProviderColab) && len(out) == 0 {
				// Only surface Colab CLI error if the user specifically asked for Colab only and no cached fallback exists.
				if _, binErr := r.store.ResolveColabBin(); binErr == nil {
					return nil, err
				}
			}
		}
	}

	if out == nil {
		out = []colab.SessionInfo{}
	}
	return out, nil
}

func (r *Registry) getOrProbe(ctx context.Context, key string, force bool) ProbeSummary {
	return r.getOrProbeWithSkip(ctx, key, force, 0)
}

func (r *Registry) getOrProbeWithSkip(ctx context.Context, key string, force bool, skipFreshOnlineTTL time.Duration) ProbeSummary {
	r.mu.RLock()
	cached, hasCached := r.probeCache[key]
	probeFn := r.probeFn
	r.mu.RUnlock()

	if !force && hasCached && time.Now().Unix()-cached.ProbedAtSec < 45 {
		return cached
	}
	if force && skipFreshOnlineTTL > 0 && hasCached && cached.Online {
		ageSec := time.Now().Unix() - cached.ProbedAtSec
		if ageSec >= 0 && ageSec < int64(skipFreshOnlineTTL.Seconds()) {
			return cached
		}
	}
	if probeFn == nil {
		return cached
	}
	if !force && hasCached {
		return cached
	}
	pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	sum, err := probeFn(pCtx, key)
	if err != nil {
		sum.Online = false
		if sum.Error == "" {
			sum.Error = err.Error()
		}
	}
	sum.ProbedAtSec = time.Now().Unix()
	r.UpdateProbeCache(key, sum)
	return sum
}

func (r *Registry) resolveActivity(key string) (bool, string) {
	r.mu.RLock()
	fn := r.activityProvider
	r.mu.RUnlock()
	if fn == nil {
		return false, ""
	}
	return fn(key)
}

func formatHardwareLabel(sum ProbeSummary, fallback string) (hardware, accel string) {
	if len(sum.GPUNames) > 0 {
		first := strings.TrimSpace(sum.GPUNames[0])
		if sum.GPUCount > 1 {
			seen := make(map[string]struct{}, len(sum.GPUNames))
			var unique []string
			for _, raw := range sum.GPUNames {
				name := strings.TrimSpace(raw)
				if name == "" {
					continue
				}
				if _, ok := seen[name]; !ok {
					seen[name] = struct{}{}
					unique = append(unique, name)
				}
			}
			if len(unique) > 1 {
				shown := unique
				suffix := ""
				if len(shown) > 2 {
					shown = shown[:2]
					suffix = " 等"
				}
				return fmt.Sprintf("%d× GPU (%s%s)", sum.GPUCount, strings.Join(shown, " + "), suffix), first
			}
			return fmt.Sprintf("%s ×%d", first, sum.GPUCount), first
		}
		return first, first
	}
	if sum.Online {
		return "Linux Host", ""
	}
	return fallback, ""
}

func (r *Registry) buildLocalNodeSession(ctx context.Context, ln config.LocalNodeConfig, force bool) colab.SessionInfo {
	return r.buildLocalNodeSessionWithSkip(ctx, ln, force, 0)
}

func (r *Registry) buildLocalNodeSessionWithSkip(ctx context.Context, ln config.LocalNodeConfig, force bool, skipFreshOnlineTTL time.Duration) colab.SessionInfo {
	sum := r.getOrProbeWithSkip(ctx, config.LocalNodeKey, force, skipFreshOnlineTTL)
	return r.buildLocalNodeSessionWithSummary(ln, sum)
}

func (r *Registry) buildLocalNodeSessionWithSummary(ln config.LocalNodeConfig, sum ProbeSummary) colab.SessionInfo {
	hw, accel := formatHardwareLabel(sum, "Local Linux")
	workDir, jasnaRoot, dlDir, outDir := r.ResolveNodePathsFull(config.LocalNodeKey)

	status := "IDLE"
	if !sum.Online && sum.Error != "" {
		status = "OFFLINE"
	}
	busy, label := r.resolveActivity(config.LocalNodeKey)
	if busy {
		status = "BUSY"
	}

	osInfo := sum.OSInfo
	if osInfo == "" {
		osInfo = runtime.GOOS + "/" + runtime.GOARCH
	}
	arch := sum.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}

	return colab.SessionInfo{
		Key:             config.LocalNodeKey,
		Provider:        string(ProviderLocal),
		NodeID:          "host",
		OSInfo:          osInfo,
		Arch:            arch,
		WorkDir:         workDir,
		JasnaRoot:       jasnaRoot,
		DownloadDir:     dlDir,
		OutputDir:       outDir,
		GPUCount:        sum.GPUCount,
		ConnectionError: sum.Error,
		Capabilities:    colab.DefaultCapabilitiesForProvider("local"),
		AccountID:       "local",
		AccountName:     "本机",
		AccountColor:    "emerald",
		Name:            ln.Name,
		Endpoint:        "localhost",
		Hardware:        hw,
		Accelerator:     accel,
		Shape:           sum.DriverVer,
		Variant:         osInfo,
		Status:          status,
		Running:         label,
	}
}

func (r *Registry) buildSSHNodeSessions(ctx context.Context, list []config.SSHNodeConfig, force bool) []colab.SessionInfo {
	return r.buildSSHNodeSessionsWithSkip(ctx, list, force, 0)
}

func (r *Registry) buildSSHNodeSessionsWithSkip(ctx context.Context, list []config.SSHNodeConfig, force bool, skipFreshOnlineTTL time.Duration) []colab.SessionInfo {
	out := make([]colab.SessionInfo, len(list))
	conc := len(list)
	if conc > 16 {
		conc = 16
	}
	if conc < 1 {
		conc = 1
	}
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup

	for i, node := range list {
		wg.Add(1)
		go func(idx int, n config.SSHNodeConfig) {
			defer wg.Done()
			key := FormatSSHNodeKey(n.ID)
			var sum ProbeSummary
			if force {
				select {
				case sem <- struct{}{}:
					sum = r.getOrProbeWithSkip(ctx, key, true, skipFreshOnlineTTL)
					<-sem
				case <-ctx.Done():
					sum = r.getOrProbe(ctx, key, false)
				}
			} else {
				sum = r.getOrProbe(ctx, key, false)
			}

			out[idx] = r.buildSSHNodeSessionWithSummary(n, sum)
		}(i, node)
	}
	wg.Wait()
	return out
}

func (r *Registry) buildSSHNodeSessionWithSummary(n config.SSHNodeConfig, sum ProbeSummary) colab.SessionInfo {
	key := FormatSSHNodeKey(n.ID)
	hw, accel := formatHardwareLabel(sum, fmt.Sprintf("%s@%s", n.User, n.Host))
	workDir, jasnaRoot, dlDir, outDir := r.ResolveNodePathsFull(key)

	status := "UNKNOWN"
	if sum.ProbedAtSec > 0 {
		if sum.Online {
			status = "IDLE"
		} else {
			status = "OFFLINE"
		}
	}
	busy, label := r.resolveActivity(key)
	if busy {
		status = "BUSY"
	}
	port := n.Port
	if port <= 0 {
		port = 22
	}
	createdAt := n.CreatedAt
	var createdPtr *time.Time
	if !createdAt.IsZero() {
		createdPtr = &createdAt
	}
	return colab.SessionInfo{
		Key:             key,
		Provider:        string(ProviderSSH),
		NodeID:          n.ID,
		Host:            n.Host,
		Port:            port,
		User:            n.User,
		OSInfo:          sum.OSInfo,
		Arch:            sum.Arch,
		WorkDir:         workDir,
		JasnaRoot:       jasnaRoot,
		DownloadDir:     dlDir,
		OutputDir:       outDir,
		GPUCount:        sum.GPUCount,
		ConnectionError: sum.Error,
		Capabilities:    colab.DefaultCapabilitiesForProvider("ssh"),
		AccountID:       "ssh",
		AccountName:     "私有服务器",
		AccountColor:    n.Color,
		Name:            n.Name,
		Endpoint:        fmt.Sprintf("%s@%s:%d", n.User, n.Host, port),
		Hardware:        hw,
		Accelerator:     accel,
		Shape:           sum.DriverVer,
		Variant:         sum.OSInfo,
		Status:          status,
		Running:         label,
		CreatedAt:       createdPtr,
	}
}
