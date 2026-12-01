package colab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"colab-web/internal/config"
)

var (
	sessionNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	envKeyRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// IsValidSessionName prevents flag injection and path traversal in session names.
func IsValidSessionName(name string) bool {
	return sessionNameRe.MatchString(name)
}

// ValidateEnvPair validates KEY=VALUE pairs before forwarding to --env.
func ValidateEnvPair(key, value string) error {
	if !envKeyRe.MatchString(key) {
		return fmt.Errorf("无效环境变量名 %q（仅允许字母、数字和下划线，且不能以数字开头）", key)
	}
	if strings.ContainsAny(key, "\r\n") {
		return errors.New("环境变量名不能包含换行符")
	}
	return nil
}

// SSHExecutor abstracts running multiplexed SSH commands and binary file streams over a shared SSH tunnel.
type SSHExecutor interface {
	Exec(ctx context.Context, session, command string, stdin io.Reader) (stdout string, stderr string, err error)
	OpenReadStream(ctx context.Context, session, remotePath string) (size int64, rc io.ReadCloser, release func(), err error)
	OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error
}

// FileStat describes metadata for a remote file before streaming download.
type FileStat struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	Exists       bool   `json:"exists"`
	IsDir        bool   `json:"is_dir"`
	Size         int64  `json:"size"`
	StreamViaSSH bool   `json:"stream_via_ssh"`
}

type cachedInflight[T any] struct {
	done chan struct{}
	val  T
	err  error
}

type cachedSlot[T any] struct {
	mu        sync.Mutex
	has       bool
	val       T
	fetchedAt time.Time
	inflight  *cachedInflight[T]
}

func (s *cachedSlot[T]) peek(clone func(T) T) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.has {
		var zero T
		return zero, false
	}
	out := s.val
	if clone != nil {
		out = clone(s.val)
	}
	return out, true
}

func (s *cachedSlot[T]) invalidate() {
	s.mu.Lock()
	s.has = false
	s.fetchedAt = time.Time{}
	s.mu.Unlock()
}

func (s *cachedSlot[T]) startRefresh(fetch func(context.Context) (T, error)) *cachedInflight[T] {
	call := &cachedInflight[T]{done: make(chan struct{})}
	s.inflight = call
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		val, err := fetch(ctx)

		s.mu.Lock()
		if err == nil {
			s.has = true
			s.val = val
			s.fetchedAt = time.Now()
		}
		if s.inflight == call {
			s.inflight = nil
		}
		s.mu.Unlock()

		call.val = val
		call.err = err
		close(call.done)
	}()
	return call
}

func (s *cachedSlot[T]) get(
	ctx context.Context,
	force bool,
	ttlFn func(T) time.Duration,
	fetch func(context.Context) (T, error),
	clone func(T) T,
) (T, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if !force && s.has {
		stale := time.Since(s.fetchedAt) >= ttlFn(s.val)
		out := s.val
		if clone != nil {
			out = clone(s.val)
		}
		if stale && s.inflight == nil {
			s.startRefresh(fetch)
		}
		s.mu.Unlock()
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		var zero T
		return zero, err
	}
	call := s.inflight
	if call == nil {
		call = s.startRefresh(fetch)
	}
	s.mu.Unlock()

	select {
	case <-call.done:
		if call.err != nil {
			var zero T
			return zero, call.err
		}
		out := call.val
		if clone != nil {
			out = clone(call.val)
		}
		return out, nil
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func cloneSessions(src []SessionInfo) []SessionInfo {
	if src == nil {
		return nil
	}
	out := make([]SessionInfo, len(src))
	copy(out, src)
	return out
}

// Service exposes high-level typed operations over colab CLI and local state.
type Service struct {
	runner  Runner
	store   *config.Store
	sshExec SSHExecutor

	sessionsCache cachedSlot[[]SessionInfo]
	usageCache    cachedSlot[UsageInfo]
	whoamiCache   cachedSlot[WhoAmIInfo]
	versionCache  cachedSlot[VersionInfo]

	hookMu            sync.RWMutex
	onSessionsChanged func([]SessionInfo)
	onUsageChanged    func(UsageInfo)

	stopCh   chan struct{}
	stopOnce sync.Once
}

// SetChangeHooks registers optional callbacks invoked when sessions or usage snapshots update.
func (s *Service) SetChangeHooks(onSessions func([]SessionInfo), onUsage func(UsageInfo)) {
	s.hookMu.Lock()
	s.onSessionsChanged = onSessions
	s.onUsageChanged = onUsage
	s.hookMu.Unlock()
}

// CachedSessions returns the latest cached session list without blocking on CLI execution.
func (s *Service) CachedSessions() ([]SessionInfo, bool) {
	return s.sessionsCache.peek(cloneSessions)
}

// CachedUsage returns the latest cached compute-unit usage without blocking on CLI execution.
func (s *Service) CachedUsage() (UsageInfo, bool) {
	return s.usageCache.peek(nil)
}

func (s *Service) notifySessionsChanged(list []SessionInfo) {
	s.hookMu.RLock()
	fn := s.onSessionsChanged
	s.hookMu.RUnlock()
	if fn != nil {
		fn(cloneSessions(list))
	}
}

func (s *Service) notifyUsageChanged(u UsageInfo) {
	s.hookMu.RLock()
	fn := s.onUsageChanged
	s.hookMu.RUnlock()
	if fn != nil {
		fn(u)
	}
}

// NewService creates a Colab Service.
func NewService(runner Runner, store *config.Store) *Service {
	return &Service{
		runner: runner,
		store:  store,
		stopCh: make(chan struct{}),
	}
}

// StartBackground warms caches on startup and refreshes sessions/usage periodically
// so browser refreshes serve warm backend state without blocking.
func (s *Service) StartBackground() {
	go func() {
		// Initial warm-up pass concurrently so startup probes finish quickly.
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = s.GetVersion(ctx)
		}()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			_, _ = s.ListSessionsWithOptions(ctx, false)
		}()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, _ = s.GetUsageWithOptions(ctx, false)
		}()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = s.WhoAmIWithOptions(ctx, false)
		}()
		wg.Wait()

		sessTicker := time.NewTicker(25 * time.Second)
		usageTicker := time.NewTicker(90 * time.Second)
		defer sessTicker.Stop()
		defer usageTicker.Stop()

		for {
			select {
			case <-s.stopCh:
				return
			case <-sessTicker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				_, _ = s.ListSessionsWithOptions(ctx, true)
				cancel()
			case <-usageTicker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				_, _ = s.GetUsageWithOptions(ctx, true)
				cancel()
			}
		}
	}()
}

// Shutdown stops background cache refresh loops.
func (s *Service) Shutdown() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
}

// InvalidateSessions clears the cached session list.
func (s *Service) InvalidateSessions() {
	s.sessionsCache.invalidate()
}

// InvalidateAllCaches clears all cached CLI responses (sessions, usage, whoami, version).
func (s *Service) InvalidateAllCaches() {
	s.sessionsCache.invalidate()
	s.usageCache.invalidate()
	s.whoamiCache.invalidate()
	s.versionCache.invalidate()
}

// SetSSHExecutor attaches an optional shared SSH multiplexer for zero-buffering streaming file transfers.
func (s *Service) SetSSHExecutor(exec SSHExecutor) {
	s.sshExec = exec
}

// Runner returns the underlying Runner for async jobs and telemetry.
func (s *Service) Runner() Runner {
	return s.runner
}

// Store returns the config store.
func (s *Service) Store() *config.Store {
	return s.store
}

// ListSessions syncs active server sessions, combines status & sanitized local metadata (using cache unless stale).
func (s *Service) ListSessions(ctx context.Context) ([]SessionInfo, error) {
	return s.ListSessionsWithOptions(ctx, false)
}

// ListSessionsWithOptions returns active sessions, optionally bypassing cache when force is true.
func (s *Service) ListSessionsWithOptions(ctx context.Context, force bool) ([]SessionInfo, error) {
	return s.sessionsCache.get(
		ctx,
		force,
		func([]SessionInfo) time.Duration { return 15 * time.Second },
		s.fetchSessions,
		cloneSessions,
	)
}

func (s *Service) fetchSessions(ctx context.Context) ([]SessionInfo, error) {
	res, err := s.runner.Run(ctx, RunOptions{}, "sessions")
	if err != nil {
		return nil, err
	}
	serverSessions := ParseSessionsOutput(res.Stdout)

	// Query status for IDLE/BUSY & last execution (also reconciles local state).
	statusMap := make(map[string]SessionInfo)
	if stRes, stErr := s.runner.Run(ctx, RunOptions{}, "status"); stErr == nil {
		for _, item := range ParseStatusOutput(stRes.Stdout) {
			statusMap[item.Name] = item
		}
	}

	// Read local sessions.json strictly read-only and strip sensitive token.
	localMap, _ := loadLocalSessions(s.store.ResolveSessionFilePath())

	merged := make([]SessionInfo, 0, len(serverSessions))
	for _, srv := range serverSessions {
		if st, ok := statusMap[srv.Name]; ok {
			srv.Status = st.Status
			srv.Running = st.Running
			srv.LastExecution = st.LastExecution
		}
		if loc, ok := localMap[srv.Name]; ok {
			if srv.Status == "ACTIVE" {
				if loc.Running != "" {
					srv.Status = "BUSY"
					srv.Running = loc.Running
				} else {
					srv.Status = "IDLE"
				}
			}
			srv.KernelID = loc.KernelID
			srv.SessionID = loc.SessionID
			srv.TokenExpiresAt = loc.TokenExpiresAt
			if srv.LastExecution == nil {
				srv.LastExecution = parseLastExecutionTuple(loc.LastExecution)
			}
			if loc.Accelerator != "" {
				srv.Accelerator = loc.Accelerator
				srv.Hardware = hardwareLabel(loc.Accelerator)
			}
			if loc.MachineShape != "" {
				srv.Shape = shapeDisplayLabel(loc.MachineShape)
			}
			if loc.Variant != "" {
				srv.Variant = loc.Variant
			}
		}
		merged = append(merged, srv)
	}
	s.notifySessionsChanged(merged)
	return merged, nil
}

// GetSessionStatus queries `colab status -s <name>`.
func (s *Service) GetSessionStatus(ctx context.Context, name string) (*SessionInfo, error) {
	if !IsValidSessionName(name) {
		return nil, errors.New("无效的会话名称")
	}
	res, err := s.runner.Run(ctx, RunOptions{}, "status", "-s", name)
	if err != nil {
		return nil, err
	}
	parsed := ParseStatusOutput(res.Stdout)
	if len(parsed) == 0 {
		return nil, fmt.Errorf("未找到会话 %q（可能已被服务端释放）", name)
	}
	info := parsed[0]
	localMap, _ := loadLocalSessions(s.store.ResolveSessionFilePath())
	if loc, ok := localMap[name]; ok {
		info.KernelID = loc.KernelID
		info.SessionID = loc.SessionID
		info.TokenExpiresAt = loc.TokenExpiresAt
	}
	return &info, nil
}

// StopSession terminates a session and releases the remote VM.
func (s *Service) StopSession(ctx context.Context, name string) (string, error) {
	if !IsValidSessionName(name) {
		return "", errors.New("无效的会话名称")
	}
	res, err := s.runner.Run(ctx, RunOptions{}, "stop", "-s", name)
	s.InvalidateSessions()
	if err != nil {
		return strings.TrimSpace(res.Stdout + "\n" + res.Stderr), err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// StopIdleSessions stops all locally tracked IDLE sessions and returns stopped names.
func (s *Service) StopIdleSessions(ctx context.Context) ([]string, []string, error) {
	sessions, err := s.ListSessionsWithOptions(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	var stopped []string
	var errs []string
	for _, sess := range sessions {
		if sess.IsOrphan || sess.Status == "BUSY" {
			continue
		}
		if _, stopErr := s.StopSession(ctx, sess.Name); stopErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", sess.Name, stopErr))
		} else {
			stopped = append(stopped, sess.Name)
		}
	}
	s.InvalidateSessions()
	return stopped, errs, nil
}

// RestartKernel restarts a session's Jupyter kernel while preserving the VM.
func (s *Service) RestartKernel(ctx context.Context, name string) (string, error) {
	if !IsValidSessionName(name) {
		return "", errors.New("无效的会话名称")
	}
	res, err := s.runner.Run(ctx, RunOptions{}, "restart-kernel", "-s", name)
	s.InvalidateSessions()
	if err != nil {
		return strings.TrimSpace(res.Stdout + "\n" + res.Stderr), err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// GetSessionURL retrieves the browser attachment URL via `colab url`.
func (s *Service) GetSessionURL(ctx context.Context, name, host string) (string, error) {
	if !IsValidSessionName(name) {
		return "", errors.New("无效的会话名称")
	}
	args := []string{"url", "-s", name}
	if strings.TrimSpace(host) != "" {
		args = append(args, "--host", strings.TrimSpace(host))
	}
	res, err := s.runner.Run(ctx, RunOptions{}, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// GetUsage fetches compute-unit balance and usage rate (cached for 60s with stale-while-revalidate).
func (s *Service) GetUsage(ctx context.Context) (UsageInfo, error) {
	return s.GetUsageWithOptions(ctx, false)
}

// GetUsageWithOptions fetches compute-unit balance, optionally bypassing cache when force is true.
func (s *Service) GetUsageWithOptions(ctx context.Context, force bool) (UsageInfo, error) {
	return s.usageCache.get(
		ctx,
		force,
		func(UsageInfo) time.Duration { return 60 * time.Second },
		s.fetchUsage,
		nil,
	)
}

func (s *Service) fetchUsage(ctx context.Context) (UsageInfo, error) {
	res, err := s.runner.Run(ctx, RunOptions{}, "usage")
	if err != nil {
		return UsageInfo{}, err
	}
	threshold := s.store.Get().AlertLowBalance
	u, err := ParseUsageOutput(res.Stdout, threshold)
	if err == nil {
		s.notifyUsageChanged(u)
	}
	return u, err
}

// WhoAmI runs `colab whoami` and returns structured auth/scope diagnostics (cached with stale-while-revalidate).
// Network/tokeninfo failures are returned cleanly inside WhoAmIInfo.Error so the UI can display hints.
func (s *Service) WhoAmI(ctx context.Context) WhoAmIInfo {
	return s.WhoAmIWithOptions(ctx, false)
}

// WhoAmIWithOptions runs `colab whoami`, optionally bypassing cache when force is true.
func (s *Service) WhoAmIWithOptions(ctx context.Context, force bool) WhoAmIInfo {
	info, err := s.whoamiCache.get(
		ctx,
		force,
		func(v WhoAmIInfo) time.Duration {
			if v.Error != "" {
				return 15 * time.Second
			}
			return 120 * time.Second
		},
		func(fetchCtx context.Context) (WhoAmIInfo, error) {
			return s.fetchWhoAmI(fetchCtx), nil
		},
		nil,
	)
	if err != nil {
		return WhoAmIInfo{
			AuthProvider: s.store.Get().AuthMode,
			Error:        err.Error(),
			Healthy:      false,
		}
	}
	return info
}

func (s *Service) fetchWhoAmI(ctx context.Context) WhoAmIInfo {
	res, err := s.runner.Run(ctx, RunOptions{}, "whoami")
	if err != nil {
		out := ParseWhoAmIOutput(res.Stdout)
		out.Error = strings.TrimSpace(res.Stderr)
		if out.Error == "" {
			out.Error = err.Error()
		}
		if cliErr, ok := err.(*CLIError); ok && cliErr.Hint != "" {
			out.Hint = cliErr.Hint
		}
		out.AuthProvider = s.store.Get().AuthMode
		out.Healthy = false
		return out
	}
	return ParseWhoAmIOutput(res.Stdout)
}

// GetVersion reads `colab version` and local settings.json update metadata (cached 10m).
func (s *Service) GetVersion(ctx context.Context) VersionInfo {
	v, err := s.versionCache.get(
		ctx,
		false,
		func(VersionInfo) time.Duration { return 10 * time.Minute },
		func(fetchCtx context.Context) (VersionInfo, error) {
			return s.fetchVersion(fetchCtx), nil
		},
		nil,
	)
	if err != nil {
		return s.fetchVersion(ctx)
	}
	return v
}

func (s *Service) fetchVersion(ctx context.Context) VersionInfo {
	v := VersionInfo{}
	if res, err := s.runner.Run(ctx, RunOptions{}, "version"); err == nil {
		v.CLIVersion = ParseVersionOutput(res.Stdout)
	}
	if cfg, err := loadCLISettings(s.store.ResolveColabConfigDir()); err == nil {
		v.LatestVersion = cfg.LatestVersion
		v.LastCheck = cfg.LastCheck
		v.EnableUpdateCheck = cfg.EnableUpdateCheck
		if v.CLIVersion != "" && v.LatestVersion != "" && v.CLIVersion != v.LatestVersion {
			v.UpdateAvailable = true
		}
	}
	return v
}

// CheckUpdate triggers `colab update` to check PyPI for newer versions.
func (s *Service) CheckUpdate(ctx context.Context) (VersionInfo, error) {
	res, err := s.runner.Run(ctx, RunOptions{}, "update")
	s.InvalidateAllCaches()
	v := s.GetVersion(ctx)
	v.Message = strings.TrimSpace(res.Stdout)
	if v.Message == "" {
		v.Message = strings.TrimSpace(res.Stderr)
	}
	return v, err
}

// ListFiles lists directory contents via `colab ls`, optionally enriching file sizes via Python stat.
func (s *Service) ListFiles(ctx context.Context, session, remotePath string, detail bool) ([]FileEntry, error) {
	if !IsValidSessionName(session) {
		return nil, errors.New("无效的会话名称")
	}
	target := NormalizeRemotePath(remotePath)

	if detail {
		if enriched, ok := s.listFilesDetailed(ctx, session, target); ok {
			return enriched, nil
		}
	}

	res, err := s.runner.Run(ctx, RunOptions{}, "ls", "-s", session, target)
	if err != nil {
		return nil, err
	}
	entries := ParseLSOutput(target, res.Stdout)
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func parseDetailedListOutput(stdout, sentinel string) ([]FileEntry, bool) {
	for _, line := range strings.Split(stdout, "\n") {
		if idx := strings.Index(line, sentinel); idx >= 0 {
			payload := strings.TrimSpace(line[idx+len(sentinel):])
			if strings.HasPrefix(payload, "{") {
				return nil, false
			}
			var items []FileEntry
			if jsonErr := json.Unmarshal([]byte(payload), &items); jsonErr == nil {
				return items, true
			}
		}
	}
	return nil, false
}

func (s *Service) listFilesDetailed(ctx context.Context, session, target string) ([]FileEntry, bool) {
	const sentinel = "__COLAB_WEB_LS__"
	probe := fmt.Sprintf(`import json, os, datetime
_target = %q
_out = []
try:
    for _name in os.listdir(_target):
        _p = os.path.join(_target, _name)
        try:
            _st = os.stat(_p)
            _is_dir = os.path.isdir(_p)
            _out.append({
                "name": _name,
                "path": os.path.join(_target, _name).replace("\\", "/"),
                "is_dir": _is_dir,
                "size": 0 if _is_dir else _st.st_size,
                "mod_time": datetime.datetime.fromtimestamp(_st.st_mtime, datetime.timezone.utc).strftime("%%Y-%%m-%%d %%H:%%M:%%S")
            })
        except Exception:
            _out.append({"name": _name, "path": os.path.join(_target, _name), "is_dir": os.path.isdir(_p)})
    _out.sort(key=lambda x: (not x["is_dir"], x["name"].lower()))
    print(%q + json.dumps(_out))
except Exception as _e:
    print(%q + json.dumps({"error": str(_e)}))
`, target, sentinel, sentinel)

	if s.sshExec != nil {
		if stdout, _, sshErr := s.sshExec.Exec(ctx, session, "python3 -", strings.NewReader(probe)); sshErr == nil {
			if items, ok := parseDetailedListOutput(stdout, sentinel); ok {
				return items, true
			}
		}
	}

	res, err := s.runner.Run(ctx, RunOptions{Stdin: strings.NewReader(probe)}, "exec", "-s", session, "--timeout", "15")
	if err != nil {
		return nil, false
	}
	return parseDetailedListOutput(res.Stdout, sentinel)
}

// UploadFile uploads a local reader stream to a remote path, preferring zero-buffering SSH streaming
// and falling back to `colab upload` if SSH is unavailable or rejected.
func (s *Service) UploadFile(ctx context.Context, session, remotePath, filename string, r io.Reader) error {
	if err := s.requireLocalSession(session); err != nil {
		return err
	}
	target := NormalizeRemotePath(remotePath)

	if s.sshExec != nil {
		// Buffer into temp file only if needed so fallback can still read intact bytes if SSH Dial fails?
		// Wait: OpenWriteStream guarantees it acquires the SSH lease and starts remote `cat` BEFORE reading `r`.
		if err := s.sshExec.OpenWriteStream(ctx, session, target, r); err == nil {
			return nil
		}
	}

	tmpDir, err := os.MkdirTemp("", "colab-web-up-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	base := filepath.Base(filename)
	if base == "" || base == "." || base == "/" {
		base = "upload.bin"
	}
	tmpFile := filepath.Join(tmpDir, base)
	f, err := os.Create(tmpFile)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	_, err = s.runner.Run(ctx, RunOptions{}, "upload", "-s", session, tmpFile, target)
	return err
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// StatFile inspects a remote path quickly (preferring shared SSH, falling back to `colab exec`).
func (s *Service) StatFile(ctx context.Context, session, remotePath string) (FileStat, error) {
	if err := s.requireLocalSession(session); err != nil {
		return FileStat{}, err
	}
	target := NormalizeRemotePath(remotePath)
	base := path.Base(target)

	if s.sshExec != nil && s.store != nil && s.store.InspectSSHKeys().Ready {
		cmd := fmt.Sprintf("if [ ! -e %s ]; then echo 'MISSING'; elif [ -d %s ]; then echo 'DIR|0'; else stat -L -c 'FILE|%%s' -- %s; fi",
			shellQuoteSingle(target), shellQuoteSingle(target), shellQuoteSingle(target))
		if out, _, err := s.sshExec.Exec(ctx, session, cmd, nil); err == nil {
			trimmed := strings.TrimSpace(out)
			if trimmed == "MISSING" {
				return FileStat{Path: target, Name: base, Exists: false}, nil
			}
			if strings.HasPrefix(trimmed, "DIR|") {
				return FileStat{Path: target, Name: base, Exists: true, IsDir: true, StreamViaSSH: true}, nil
			}
			if strings.HasPrefix(trimmed, "FILE|") {
				var sz int64
				_, _ = fmt.Sscanf(strings.TrimPrefix(trimmed, "FILE|"), "%d", &sz)
				return FileStat{Path: target, Name: base, Exists: true, IsDir: false, Size: sz, StreamViaSSH: true}, nil
			}
		}
	}

	reqJSON, _ := json.Marshal(target)
	py := fmt.Sprintf(`import json, os
_p = json.loads(%q)
try:
    if not os.path.exists(_p):
        print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "exists": False}))
    elif os.path.isdir(_p):
        print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "exists": True, "is_dir": True, "size": 0}))
    else:
        print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "exists": True, "is_dir": False, "size": os.path.getsize(_p)}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	out, err := s.runFileOpPython(ctx, session, py, 20)
	if err != nil {
		return FileStat{}, err
	}
	exists, _ := out["exists"].(bool)
	isDir, _ := out["is_dir"].(bool)
	var size int64
	if f, ok := out["size"].(float64); ok {
		size = int64(f)
	}
	return FileStat{
		Path:         target,
		Name:         base,
		Exists:       exists,
		IsDir:        isDir,
		Size:         size,
		StreamViaSSH: false,
	}, nil
}

// OpenDownloadStream opens a streaming binary reader (and exact byte size) for a remote file.
// Uses shared SSH `cat` streaming first so multi-GB files begin transferring to the browser immediately;
// falls back to disk-streamed `colab download` when SSH is unavailable.
func (s *Service) OpenDownloadStream(ctx context.Context, session, remotePath string) (string, int64, io.ReadCloser, func(), error) {
	if err := s.requireLocalSession(session); err != nil {
		return "", 0, nil, nil, err
	}
	target := NormalizeRemotePath(remotePath)
	base := path.Base(target)
	if base == "" || base == "/" || base == "." {
		base = "download.bin"
	}

	if s.sshExec != nil {
		size, rc, release, err := s.sshExec.OpenReadStream(ctx, session, target)
		if err == nil {
			return base, size, rc, release, nil
		}
		// If the remote explicitly reported a directory, do not fall back silently.
		if strings.Contains(err.Error(), "不支持直接下载整个目录") || strings.Contains(err.Error(), "No such file") {
			return "", 0, nil, nil, err
		}
	}

	tmpDir, err := os.MkdirTemp("", "colab-web-dl-*")
	if err != nil {
		return "", 0, nil, nil, err
	}
	localPath := filepath.Join(tmpDir, base)
	if _, err := s.runner.Run(ctx, RunOptions{}, "download", "-s", session, target, localPath); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", 0, nil, nil, err
	}
	f, err := os.Open(localPath)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", 0, nil, nil, err
	}
	info, err := f.Stat()
	var size int64 = -1
	if err == nil {
		size = info.Size()
	}
	closeFn := func() {
		_ = f.Close()
		_ = os.RemoveAll(tmpDir)
	}
	return base, size, f, closeFn, nil
}

// DownloadFile downloads a remote file and returns its bytes in memory (used for small text editor files <= 2MB).
func (s *Service) DownloadFile(ctx context.Context, session, remotePath string) ([]byte, string, error) {
	base, _, rc, closeFn, err := s.OpenDownloadStream(ctx, session, remotePath)
	if err != nil {
		return nil, "", err
	}
	defer closeFn()
	const maxEditorBytes = 3 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(rc, maxEditorBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxEditorBytes {
		return nil, base, fmt.Errorf("文件超过 %d MB，不支持文本编辑器载入，请使用直接流式下载", maxEditorBytes/(1024*1024))
	}
	return data, base, nil
}

// ReadTextFile downloads and returns UTF-8 text content capped at 2MB for the web editor.
func (s *Service) ReadTextFile(ctx context.Context, session, remotePath string) (string, error) {
	data, _, err := s.DownloadFile(ctx, session, remotePath)
	if err != nil {
		return "", err
	}
	const maxEditorBytes = 2 * 1024 * 1024
	if len(data) > maxEditorBytes {
		return "", fmt.Errorf("文件过大（%.2f MB），在线编辑器仅支持 2 MB 以内的文本文件，请使用直接下载", float64(len(data))/(1024*1024))
	}
	return string(data), nil
}

// WriteTextFile uploads edited text back to the remote VM.
func (s *Service) WriteTextFile(ctx context.Context, session, remotePath, content string) error {
	target := NormalizeRemotePath(remotePath)
	base := path.Base(target)
	return s.UploadFile(ctx, session, target, base, strings.NewReader(content))
}

// RemoveFile removes a remote file via `colab rm`, falling back to Python rmtree for non-empty directories.
func (s *Service) RemoveFile(ctx context.Context, session, remotePath string) error {
	if err := s.requireLocalSession(session); err != nil {
		return err
	}
	target := NormalizeRemotePath(remotePath)
	if isProtectedPath(target) {
		return fmt.Errorf("禁止删除受保护的系统目录或根目录 %q", target)
	}
	_, err := s.runner.Run(ctx, RunOptions{}, "rm", "-s", session, target)
	if err == nil {
		return nil
	}
	// If `colab rm` failed (e.g., directory not empty), use safe Python deletion.
	if _, delErr := s.DeletePaths(ctx, session, []string{target}); delErr == nil {
		return nil
	}
	return err
}

func (s *Service) requireLocalSession(session string) error {
	if !IsValidSessionName(session) {
		return errors.New("无效的会话名称")
	}
	if s.store != nil && !HasLocalSession(s.store.ResolveSessionFilePath(), session) {
		return fmt.Errorf("设备 %q 不存在或已离线，请先确认设备在线", session)
	}
	return nil
}

func isProtectedPath(p string) bool {
	norm := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
	switch norm {
	case "/", ".", "/content", "/root", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/var", "/proc", "/sys", "/dev":
		return true
	default:
		return false
	}
}

func sanitizeSingleName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, "/\\\r\n\x00") {
		return "", errors.New("文件名不能为空，且不能包含斜杠、.. 或非法字符")
	}
	return trimmed, nil
}

func (s *Service) runFileOpPython(ctx context.Context, session, pyScript string, timeoutSec int) (map[string]any, error) {
	if err := s.requireLocalSession(session); err != nil {
		return nil, err
	}
	res, err := s.runner.Run(
		ctx,
		RunOptions{Stdin: strings.NewReader(pyScript)},
		"exec", "-s", session, "--timeout", fmt.Sprintf("%d", timeoutSec),
	)
	if err != nil {
		return nil, err
	}
	const sentinel = "__COLAB_WEB_FOP__"
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, sentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(sentinel):])
			var out map[string]any
			if jsonErr := json.Unmarshal([]byte(raw), &out); jsonErr == nil {
				if okVal, _ := out["ok"].(bool); !okVal {
					errMsg, _ := out["error"].(string)
					if errMsg == "" {
						errMsg = "远端文件操作失败"
					}
					return out, errors.New(errMsg)
				}
				return out, nil
			}
		}
	}
	return nil, errors.New("未收到有效的远端文件操作结果")
}

// MovePaths renames a single path (when newName is provided) or moves sources into destDir.
func (s *Service) MovePaths(ctx context.Context, session string, sources []string, destDir, newName string, overwrite bool) ([]string, error) {
	if len(sources) == 0 {
		return nil, errors.New("请选择要移动或重命名的文件/目录")
	}
	cleanSources := make([]string, 0, len(sources))
	for _, src := range sources {
		n := NormalizeRemotePath(src)
		if isProtectedPath(n) {
			return nil, fmt.Errorf("禁止移动或重命名受保护目录 %q", n)
		}
		cleanSources = append(cleanSources, n)
	}

	var cleanNewName string
	if newName != "" {
		if len(cleanSources) != 1 {
			return nil, errors.New("批量操作不支持指定单个新文件名")
		}
		var err error
		cleanNewName, err = sanitizeSingleName(newName)
		if err != nil {
			return nil, err
		}
	}

	targetDir := ""
	if cleanNewName == "" {
		if strings.TrimSpace(destDir) == "" {
			return nil, errors.New("缺少目标目录")
		}
		targetDir = NormalizeRemotePath(destDir)
	}

	reqJSON, _ := json.Marshal(map[string]any{
		"sources":   cleanSources,
		"dest_dir":  targetDir,
		"new_name":  cleanNewName,
		"overwrite": overwrite,
	})

	py := fmt.Sprintf(`import json, os, shutil
_req = json.loads(%q)
_results = []
try:
    _sources = _req["sources"]
    _dest_dir = _req["dest_dir"]
    _new_name = _req["new_name"]
    _overwrite = bool(_req["overwrite"])

    if _new_name:
        _src = _sources[0]
        if not os.path.exists(_src):
            raise FileNotFoundError("源路径不存在: " + _src)
        _dst = os.path.join(os.path.dirname(_src.rstrip("/")), _new_name).replace("\\", "/")
        if os.path.abspath(_src) == os.path.abspath(_dst):
            _results.append(_dst)
        else:
            if os.path.exists(_dst):
                if not _overwrite:
                    raise FileExistsError("目标名称已存在: " + _dst)
                if os.path.isdir(_dst) and not os.path.islink(_dst):
                    shutil.rmtree(_dst)
                else:
                    os.remove(_dst)
            shutil.move(_src, _dst)
            _results.append(_dst)
    else:
        os.makedirs(_dest_dir, exist_ok=True)
        for _src in _sources:
            if not os.path.exists(_src):
                raise FileNotFoundError("源路径不存在: " + _src)
            _base = os.path.basename(_src.rstrip("/"))
            _dst = os.path.join(_dest_dir, _base).replace("\\", "/")
            _abs_src = os.path.realpath(_src)
            _abs_dst_dir = os.path.realpath(_dest_dir)
            if _abs_src == os.path.realpath(_dst):
                _results.append(_dst)
                continue
            if os.path.isdir(_src) and (_abs_dst_dir == _abs_src or _abs_dst_dir.startswith(_abs_src.rstrip("/") + "/")):
                raise ValueError("不能将目录移动到其自身或子目录中: " + _src)
            if os.path.exists(_dst):
                if not _overwrite:
                    raise FileExistsError("目标目录已存在同名项: " + _dst)
                if os.path.isdir(_dst) and not os.path.islink(_dst):
                    shutil.rmtree(_dst)
                else:
                    os.remove(_dst)
            shutil.move(_src, _dst)
            _results.append(_dst)
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "paths": _results}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	out, err := s.runFileOpPython(ctx, session, py, 45)
	if err != nil {
		return nil, err
	}
	return toStringSlice(out["paths"]), nil
}

// CopyPaths copies one or more files or directories into destDir (auto-suffixing same-folder copies).
func (s *Service) CopyPaths(ctx context.Context, session string, sources []string, destDir string, overwrite bool) ([]string, error) {
	if len(sources) == 0 {
		return nil, errors.New("请选择要复制的文件/目录")
	}
	if strings.TrimSpace(destDir) == "" {
		return nil, errors.New("缺少粘贴目标目录")
	}
	cleanSources := make([]string, 0, len(sources))
	for _, src := range sources {
		cleanSources = append(cleanSources, NormalizeRemotePath(src))
	}
	targetDir := NormalizeRemotePath(destDir)

	reqJSON, _ := json.Marshal(map[string]any{
		"sources":   cleanSources,
		"dest_dir":  targetDir,
		"overwrite": overwrite,
	})

	py := fmt.Sprintf(`import json, os, shutil
_req = json.loads(%q)
_results = []
def _unique_copy_path(dst):
    if not os.path.exists(dst):
        return dst
    _dir = os.path.dirname(dst)
    _name = os.path.basename(dst)
    if os.path.isdir(dst):
        _stem, _ext = _name, ""
    else:
        _stem, _ext = os.path.splitext(_name)
    _idx = 1
    while True:
        _suffix = "_copy" if _idx == 1 else f"_copy{_idx}"
        _cand = os.path.join(_dir, f"{_stem}{_suffix}{_ext}").replace("\\", "/")
        if not os.path.exists(_cand):
            return _cand
        _idx += 1

try:
    _dest_dir = _req["dest_dir"]
    _overwrite = bool(_req["overwrite"])
    os.makedirs(_dest_dir, exist_ok=True)
    for _src in _req["sources"]:
        if not os.path.exists(_src):
            raise FileNotFoundError("源路径不存在: " + _src)
        _abs_src = os.path.realpath(_src)
        _abs_dest_dir = os.path.realpath(_dest_dir)
        if os.path.isdir(_src) and (_abs_dest_dir == _abs_src or _abs_dest_dir.startswith(_abs_src.rstrip("/") + "/")):
            raise ValueError("不能将目录复制到其自身或子目录中: " + _src)
        _base = os.path.basename(_src.rstrip("/"))
        _dst = os.path.join(_dest_dir, _base).replace("\\", "/")
        if os.path.exists(_dst):
            if os.path.realpath(os.path.dirname(_src.rstrip("/"))) == _abs_dest_dir:
                _dst = _unique_copy_path(_dst)
            elif not _overwrite:
                raise FileExistsError("目标目录已存在同名项: " + _dst)
            else:
                if os.path.isdir(_dst) and not os.path.islink(_dst):
                    shutil.rmtree(_dst)
                else:
                    os.remove(_dst)
        if os.path.isdir(_src):
            shutil.copytree(_src, _dst, symlinks=True)
        else:
            shutil.copy2(_src, _dst)
        _results.append(_dst)
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "paths": _results}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	out, err := s.runFileOpPython(ctx, session, py, 90)
	if err != nil {
		return nil, err
	}
	return toStringSlice(out["paths"]), nil
}

// DeletePaths removes one or more remote files or directories (including non-empty directories).
func (s *Service) DeletePaths(ctx context.Context, session string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New("请指定要删除的路径")
	}
	cleanPaths := make([]string, 0, len(paths))
	for _, p := range paths {
		n := NormalizeRemotePath(p)
		if isProtectedPath(n) {
			return nil, fmt.Errorf("禁止删除受保护的系统目录或根目录 %q", n)
		}
		cleanPaths = append(cleanPaths, n)
	}
	reqJSON, _ := json.Marshal(cleanPaths)
	py := fmt.Sprintf(`import json, os, shutil
_paths = json.loads(%q)
_deleted = []
try:
    for _p in _paths:
        if not os.path.lexists(_p):
            continue
        if os.path.isdir(_p) and not os.path.islink(_p):
            shutil.rmtree(_p)
        else:
            os.remove(_p)
        _deleted.append(_p)
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "paths": _deleted}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	out, err := s.runFileOpPython(ctx, session, py, 60)
	if err != nil {
		return nil, err
	}
	return toStringSlice(out["paths"]), nil
}

// ExtractArchive safely extracts .zip/.tar* archives with zip-slip traversal protection.
func (s *Service) ExtractArchive(ctx context.Context, session, archivePath, destDir string) (string, error) {
	if strings.TrimSpace(archivePath) == "" {
		return "", errors.New("缺少压缩包路径")
	}
	src := NormalizeRemotePath(archivePath)
	target := strings.TrimSpace(destDir)
	if target == "" {
		target = path.Dir(src)
	} else {
		target = NormalizeRemotePath(target)
	}
	reqJSON, _ := json.Marshal(map[string]string{
		"src":      src,
		"dest_dir": target,
	})
	py := fmt.Sprintf(`import json, os, subprocess, tarfile, zipfile
_req = json.loads(%q)
_src = _req["src"]
_dest = _req["dest_dir"]
try:
    if not os.path.isfile(_src):
        raise FileNotFoundError("压缩包不存在: " + _src)
    os.makedirs(_dest, exist_ok=True)
    _dest_real = os.path.realpath(_dest)
    def _ensure_safe(member_path):
        _cand = os.path.realpath(os.path.join(_dest_real, member_path))
        if _cand != _dest_real and not _cand.startswith(_dest_real.rstrip("/") + "/"):
            raise ValueError("检测到不安全的压缩包路径穿越: " + member_path)
    _low = _src.lower()
    if _low.endswith(".zip"):
        with zipfile.ZipFile(_src, "r") as _zf:
            for _m in _zf.infolist():
                _ensure_safe(_m.filename)
            _zf.extractall(_dest_real)
    elif _low.endswith(".tar.zst") or _low.endswith(".tzst"):
        subprocess.run(["bash", "-lc", f"zstd -dc {json.dumps(_src)} | tar -xf - -C {json.dumps(_dest_real)}"], check=True)
    elif _low.endswith(".tar") or _low.endswith(".tar.gz") or _low.endswith(".tgz") or _low.endswith(".tar.bz2") or _low.endswith(".tar.xz"):
        with tarfile.open(_src, "r:*") as _tf:
            for _m in _tf.getmembers():
                _ensure_safe(_m.name)
            _tf.extractall(_dest_real)
    else:
        raise ValueError("不支持的压缩格式（支持 .zip / .tar / .tar.gz / .tgz / .tar.bz2 / .tar.xz / .tar.zst）")
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "dest_dir": _dest_real}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	out, err := s.runFileOpPython(ctx, session, py, 90)
	if err != nil {
		return "", err
	}
	resDest, _ := out["dest_dir"].(string)
	if resDest == "" {
		resDest = target
	}
	return resDest, nil
}

// CompressPaths packs one or more files or directories into a .zip archive on the remote VM.
func (s *Service) CompressPaths(ctx context.Context, session string, sources []string, outputZip string) (string, error) {
	if len(sources) == 0 {
		return "", errors.New("请选择要打包的文件/目录")
	}
	outPath := NormalizeRemotePath(outputZip)
	if !strings.HasSuffix(strings.ToLower(outPath), ".zip") {
		outPath += ".zip"
	}
	if isProtectedPath(outPath) {
		return "", errors.New("输出路径非法")
	}
	cleanSources := make([]string, 0, len(sources))
	for _, src := range sources {
		n := NormalizeRemotePath(src)
		if isProtectedPath(n) {
			return "", fmt.Errorf("禁止直接打包受保护目录 %q", n)
		}
		cleanSources = append(cleanSources, n)
	}
	reqJSON, _ := json.Marshal(map[string]any{
		"sources": cleanSources,
		"output":  outPath,
	})
	py := fmt.Sprintf(`import json, os, zipfile
_req = json.loads(%q)
_sources = _req["sources"]
_out = _req["output"]
try:
    os.makedirs(os.path.dirname(_out), exist_ok=True)
    with zipfile.ZipFile(_out, "w", compression=zipfile.ZIP_DEFLATED) as _zf:
        for _src in _sources:
            if not os.path.exists(_src):
                raise FileNotFoundError("源路径不存在: " + _src)
            _base = os.path.dirname(_src.rstrip("/"))
            if os.path.isdir(_src):
                for _root, _, _files in os.walk(_src):
                    if not _files:
                        _rel = os.path.relpath(_root, _base)
                        _zf.write(_root, _rel)
                    for _fn in _files:
                        _fp = os.path.join(_root, _fn)
                        if os.path.abspath(_fp) == os.path.abspath(_out):
                            continue
                        _zf.write(_fp, os.path.relpath(_fp, _base))
            else:
                _zf.write(_src, os.path.basename(_src))
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "output": _out}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	out, err := s.runFileOpPython(ctx, session, py, 90)
	if err != nil {
		return "", err
	}
	resOut, _ := out["output"].(string)
	if resOut == "" {
		resOut = outPath
	}
	return resOut, nil
}

// ChmodPath sets Unix file permissions (e.g. "755" or "644") on a remote file or directory.
func (s *Service) ChmodPath(ctx context.Context, session, remotePath, mode string) error {
	target := NormalizeRemotePath(remotePath)
	if isProtectedPath(target) {
		return fmt.Errorf("禁止修改受保护目录权限 %q", target)
	}
	cleanMode := strings.TrimSpace(mode)
	if !regexp.MustCompile(`^[0-7]{3,4}$`).MatchString(cleanMode) {
		return errors.New("权限格式必须为 3-4 位八进制数字，例如 755 或 644")
	}
	reqJSON, _ := json.Marshal(map[string]string{
		"path": target,
		"mode": cleanMode,
	})
	py := fmt.Sprintf(`import json, os
_req = json.loads(%q)
try:
    os.chmod(_req["path"], int(_req["mode"], 8))
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	_, err := s.runFileOpPython(ctx, session, py, 15)
	return err
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if str, ok := item.(string); ok {
			out = append(out, str)
		}
	}
	return out
}

// MakeDir creates a directory on the remote VM using Python os.makedirs.
func (s *Service) MakeDir(ctx context.Context, session, remotePath string) error {
	if !IsValidSessionName(session) {
		return errors.New("无效的会话名称")
	}
	target := NormalizeRemotePath(remotePath)
	code := fmt.Sprintf("import os; os.makedirs(%q, exist_ok=True); print('OK')\n", target)
	_, err := s.runner.Run(ctx, RunOptions{Stdin: strings.NewReader(code)}, "exec", "-s", session, "--timeout", "15")
	return err
}

// ListInstalledPackages queries `pip list --format=json` inside the remote VM.
func (s *Service) ListInstalledPackages(ctx context.Context, session string) ([]PackageInfo, error) {
	if !IsValidSessionName(session) {
		return nil, errors.New("无效的会话名称")
	}
	const sentinel = "__COLAB_WEB_PIP__"
	code := fmt.Sprintf(`import subprocess, sys, json
_p = subprocess.run([sys.executable, "-m", "pip", "list", "--format=json"], capture_output=True, text=True)
print(%q + (_p.stdout.strip() or "[]"))
`, sentinel)
	res, err := s.runner.Run(ctx, RunOptions{Stdin: strings.NewReader(code)}, "exec", "-s", session, "--timeout", "30")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if idx := strings.Index(line, sentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(sentinel):])
			var pkgs []PackageInfo
			if jsonErr := json.Unmarshal([]byte(raw), &pkgs); jsonErr == nil {
				return pkgs, nil
			}
		}
	}
	return []PackageInfo{}, nil
}

// ExportHistory invokes `colab log -s <name> -o <tmp.ext>` to export session history.
func (s *Service) ExportHistory(ctx context.Context, session, format, eventType string, lines int) ([]byte, string, error) {
	if !IsValidSessionName(session) {
		return nil, "", errors.New("无效的会话名称")
	}
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	switch ext {
	case "ipynb", "md", "txt", "jsonl":
	default:
		return nil, "", fmt.Errorf("不支持的导出格式 %q（支持 ipynb/md/txt/jsonl）", format)
	}

	tmpDir, err := os.MkdirTemp("", "colab-web-export-*")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(tmpDir)

	filename := fmt.Sprintf("%s.%s", session, ext)
	outPath := filepath.Join(tmpDir, filename)

	args := []string{"log", "-s", session, "-o", outPath}
	if lines > 0 {
		args = append(args, "-n", fmt.Sprintf("%d", lines))
	}
	if strings.TrimSpace(eventType) != "" {
		args = append(args, "-t", strings.TrimSpace(eventType))
	}
	if _, err := s.runner.Run(ctx, RunOptions{}, args...); err != nil {
		return nil, "", err
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, "", err
	}
	return data, filename, nil
}

// CheckDriveStatus checks if Google Drive is mounted at /content/drive (or custom path).
func (s *Service) CheckDriveStatus(ctx context.Context, session, mountPath string) (bool, string, error) {
	if !IsValidSessionName(session) {
		return false, "", errors.New("无效的会话名称")
	}
	p := NormalizeRemotePath(mountPath)
	if p == "/content" {
		p = "/content/drive"
	}
	code := fmt.Sprintf("import os; print('MOUNTED' if os.path.ismount(%q) or os.path.exists(os.path.join(%q, 'MyDrive')) else 'UNMOUNTED')\n", p, p)
	res, err := s.runner.Run(ctx, RunOptions{Stdin: strings.NewReader(code)}, "exec", "-s", session, "--timeout", "15")
	if err != nil {
		return false, p, err
	}
	return strings.Contains(res.Stdout, "MOUNTED"), p, nil
}
