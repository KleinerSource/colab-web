package colab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jasna-studio/internal/config"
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
	gen       uint64
	has       bool
	stale     bool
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
	s.gen++
	s.stale = true
	s.fetchedAt = time.Time{}
	s.inflight = nil
	s.mu.Unlock()
}

func (s *cachedSlot[T]) startRefresh(fetch func(context.Context) (T, error)) *cachedInflight[T] {
	myGen := s.gen
	call := &cachedInflight[T]{done: make(chan struct{})}
	s.inflight = call
	go func() {
		completed := false
		defer func() {
			if completed {
				return
			}
			s.mu.Lock()
			if s.inflight == call {
				s.inflight = nil
			}
			s.mu.Unlock()
			call.err = errors.New("cache refresh aborted")
			close(call.done)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		val, err := fetch(ctx)

		s.mu.Lock()
		if err == nil && s.gen == myGen {
			s.has = true
			s.stale = false
			s.val = val
			s.fetchedAt = time.Now()
		}
		if s.inflight == call {
			s.inflight = nil
		}
		s.mu.Unlock()

		call.val = val
		call.err = err
		completed = true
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
	if !force && s.has && !s.stale {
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
	if force || call == nil {
		if force {
			s.gen++
		}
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
	for i := range out {
		if src[i].TokenExpiresAt != nil {
			t := *src[i].TokenExpiresAt
			out[i].TokenExpiresAt = &t
		}
		if src[i].ColabKernelLastActivity != nil {
			t := *src[i].ColabKernelLastActivity
			out[i].ColabKernelLastActivity = &t
		}
		if src[i].CreatedAt != nil {
			t := *src[i].CreatedAt
			out[i].CreatedAt = &t
		}
	}
	return out
}

type accountCache struct {
	sessionsCache cachedSlot[[]SessionInfo]
	usageCache    cachedSlot[UsageInfo]
	whoamiCache   cachedSlot[WhoAmIInfo]
	tierCache     cachedSlot[AccountTierInfo]

	errMu                  sync.RWMutex
	lastSessionErr         string
	lastUsageErr           string
	usageUpdatedAt         time.Time
	officialAPIDeniedUntil time.Time
	cachedAccessToken      string
	cachedTokenExpiresAt   time.Time
}

func (a *accountCache) setSessionError(msg string) {
	a.errMu.Lock()
	a.lastSessionErr = msg
	a.errMu.Unlock()
}

func (a *accountCache) setUsageResult(msg string, ok bool) {
	a.errMu.Lock()
	a.lastUsageErr = msg
	if ok {
		a.usageUpdatedAt = time.Now().UTC()
	}
	a.errMu.Unlock()
}

func (a *accountCache) errors() (sessErr, usageErr string, usageAt time.Time) {
	a.errMu.RLock()
	sessErr = a.lastSessionErr
	usageErr = a.lastUsageErr
	usageAt = a.usageUpdatedAt
	a.errMu.RUnlock()
	return sessErr, usageErr, usageAt
}

func (a *accountCache) isOfficialAPIDenied() bool {
	a.errMu.RLock()
	until := a.officialAPIDeniedUntil
	a.errMu.RUnlock()
	return !until.IsZero() && time.Now().Before(until)
}

func (a *accountCache) markOfficialAPIDenied(dur time.Duration) {
	a.errMu.Lock()
	if dur <= 0 {
		a.officialAPIDeniedUntil = time.Time{}
	} else {
		a.officialAPIDeniedUntil = time.Now().Add(dur)
	}
	a.errMu.Unlock()
}

func (a *accountCache) getAccessToken() (string, time.Time) {
	a.errMu.RLock()
	tok := a.cachedAccessToken
	exp := a.cachedTokenExpiresAt
	a.errMu.RUnlock()
	return tok, exp
}

func (a *accountCache) setAccessToken(tok string, exp time.Time) {
	a.errMu.Lock()
	a.cachedAccessToken = tok
	a.cachedTokenExpiresAt = exp
	a.errMu.Unlock()
}

// AccountCachedSnapshot summarizes non-blocking cached state for a single account.
type AccountCachedSnapshot struct {
	SessionCount int
	HasSessions  bool
	SessionError string
	Usage        *UsageInfo
	UsageError   string
	UsageAt      time.Time
	WhoAmI       *WhoAmIInfo
	Tier         *AccountTierInfo
}

// Service exposes high-level typed operations over colab CLI and local state across one or more accounts.
type Service struct {
	runner        Runner
	store         *config.Store
	sshExec       SSHExecutor
	colabAPIBase  string
	oauthTokenURL string
	tierFetcher   func(ctx context.Context, acc config.AccountProfile, skipOfficial bool) (AccountTierInfo, bool, error)
	kernelProber  func(ctx context.Context, acc config.AccountProfile, proxyURL, token string) RuntimeKernelProbe

	acctMu        sync.Mutex
	accountCaches map[string]*accountCache

	aggMu             sync.RWMutex
	aggSessions       []SessionInfo
	hasAggSessions    bool
	aggSessionsStale  bool
	aggUsage          UsageInfo
	hasAggUsage       bool
	aggInflightMu     sync.Mutex
	aggSessionsGen    uint64
	aggSessionsFlight *cachedInflight[[]SessionInfo]
	aggUsageFlight    *cachedInflight[UsageInfo]

	versionCache cachedSlot[VersionInfo]

	createdMu           sync.RWMutex
	sessionCreatedCache map[string]time.Time

	driveMu                   sync.Mutex
	driveMounts               map[string]*activeDriveMount
	driveMountStartingTimeout time.Duration
	driveMountMountingTimeout time.Duration
	driveMountInterruptHook   func(ctx context.Context, ref SessionRef)

	hookMu                sync.RWMutex
	onSessionsChanged     func([]SessionInfo)
	onUsageChanged        func(UsageInfo)
	onAccountUsageChanged func(string, UsageInfo)
	activityProvider      func(sessionKey string) (busy bool, label string)
	preStopBusyCheck      func(ctx context.Context, sessionKey string) (busy bool, label string)

	stopCh   chan struct{}
	stopOnce sync.Once
	bridge   *kernelTaskBridge
}

// SetChangeHooks registers optional callbacks invoked when sessions or usage snapshots update.
func (s *Service) SetChangeHooks(onSessions func([]SessionInfo), onUsage func(UsageInfo)) {
	s.hookMu.Lock()
	s.onSessionsChanged = onSessions
	s.onUsageChanged = onUsage
	s.hookMu.Unlock()
}

// SetAccountUsageHook registers an optional per-account usage callback (e.g. per-account low-balance alerts).
func (s *Service) SetAccountUsageHook(fn func(accountID string, usage UsageInfo)) {
	s.hookMu.Lock()
	s.onAccountUsageChanged = fn
	s.hookMu.Unlock()
}

// SetActivityProvider registers a live activity resolver used to overlay BUSY state onto raw CLI sessions.
func (s *Service) SetActivityProvider(fn func(sessionKey string) (busy bool, label string)) {
	s.hookMu.Lock()
	s.activityProvider = fn
	s.hookMu.Unlock()
}

// SetPreStopBusyChecker registers an optional verification callback invoked before StopIdleSessions terminates an IDLE session.
func (s *Service) SetPreStopBusyChecker(fn func(ctx context.Context, sessionKey string) (busy bool, label string)) {
	s.hookMu.Lock()
	s.preStopBusyCheck = fn
	s.hookMu.Unlock()
}

// EmitSessionsSnapshot re-evaluates live session activities over the cached raw snapshot
// and publishes an updated sessions event to SSE listeners without invoking the colab CLI.
func (s *Service) EmitSessionsSnapshot() {
	if list, ok := s.CachedSessions(); ok {
		s.notifySessionsChanged(list)
	}
}

func (s *Service) getAccountCache(accountID string) *accountCache {
	id := strings.ToLower(strings.TrimSpace(accountID))
	if id == "" {
		id = config.DefaultSystemAccountID
	}
	s.acctMu.Lock()
	defer s.acctMu.Unlock()
	if s.accountCaches == nil {
		s.accountCaches = make(map[string]*accountCache)
	}
	c, ok := s.accountCaches[id]
	if !ok {
		c = &accountCache{}
		s.accountCaches[id] = c
	}
	return c
}

func (s *Service) resolveAccount(accountID string) config.AccountProfile {
	if s.store != nil {
		return s.store.ResolveAccount(accountID)
	}
	return config.AccountProfile{
		ID:       config.DefaultSystemAccountID,
		Name:     "默认账号",
		Color:    "amber",
		Enabled:  true,
		AuthType: config.AuthTypeSystemDefault,
	}
}

func (s *Service) enabledAccounts() []config.AccountProfile {
	if s.store != nil {
		list := s.store.EnabledAccounts()
		if len(list) > 0 {
			return list
		}
		return []config.AccountProfile{s.store.ResolveAccount("")}
	}
	return []config.AccountProfile{s.resolveAccount("")}
}

func (s *Service) resolveSessionFilePath(accountID string) string {
	if s.store != nil {
		return s.store.ResolveAccountSessionFilePath(accountID)
	}
	return ""
}

func (s *Service) resolveAuthMode(accountID string) string {
	if s.store != nil {
		return s.store.ResolveAccountAuthMode(accountID)
	}
	return "oauth2"
}

func (s *Service) resolveAlertThreshold(accountID string) float64 {
	if s.store != nil {
		return s.store.ResolveAccountAlertLowBalance(accountID)
	}
	return 50.0
}

func (s *Service) parseRef(raw string) (SessionRef, error) {
	return ParseSessionRef(raw, config.DefaultSystemAccountID)
}

// CachedSessions returns the latest cached aggregated session list overlaid with live activity,
// without blocking on CLI execution.
func (s *Service) CachedSessions() ([]SessionInfo, bool) {
	s.aggMu.RLock()
	if !s.hasAggSessions {
		s.aggMu.RUnlock()
		return nil, false
	}
	out := cloneSessions(s.aggSessions)
	s.aggMu.RUnlock()
	return s.enrichSessionsWithActivity(out), true
}

// HasCachedSessions reports whether at least one aggregated session snapshot has been cached,
// without cloning sessions or invoking external activity callbacks.
func (s *Service) HasCachedSessions() bool {
	s.aggMu.RLock()
	has := s.hasAggSessions
	s.aggMu.RUnlock()
	return has
}

// CachedSessionsForAccount returns the latest cached session list for one account overlaid with live activity.
func (s *Service) CachedSessionsForAccount(accountID string) ([]SessionInfo, bool) {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	list, ok := c.sessionsCache.peek(cloneSessions)
	if !ok {
		return nil, false
	}
	return s.enrichSessionsWithActivity(list), true
}

func (s *Service) isAggSessionsStale() bool {
	s.aggMu.RLock()
	stale := s.aggSessionsStale
	s.aggMu.RUnlock()
	return stale
}

// CachedUsage returns the latest cached aggregated compute-unit usage without blocking on CLI execution.
func (s *Service) CachedUsage() (UsageInfo, bool) {
	s.aggMu.RLock()
	defer s.aggMu.RUnlock()
	if !s.hasAggUsage {
		return UsageInfo{}, false
	}
	return cloneUsageInfo(s.aggUsage), true
}

// CachedAccountSnapshot returns non-blocking cached state for one account.
func (s *Service) CachedAccountSnapshot(accountID string) AccountCachedSnapshot {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	sessErr, usageErr, usageAt := c.errors()
	snap := AccountCachedSnapshot{
		SessionError: sessErr,
		UsageError:   usageErr,
		UsageAt:      usageAt,
	}
	if list, ok := c.sessionsCache.peek(cloneSessions); ok {
		snap.HasSessions = true
		snap.SessionCount = len(list)
	}
	if u, ok := c.usageCache.peek(nil); ok {
		cp := cloneUsageInfo(u)
		snap.Usage = &cp
	}
	if w, ok := c.whoamiCache.peek(nil); ok {
		snap.WhoAmI = &w
	}
	if t, ok := c.tierCache.peek(cloneAccountTierInfo); ok {
		snap.Tier = &t
	}
	return snap
}

func cloneUsageInfo(u UsageInfo) UsageInfo {
	u.EligibleGPUs = cloneStringSlice(u.EligibleGPUs)
	u.IneligibleGPUs = cloneStringSlice(u.IneligibleGPUs)
	u.EligibleTPUs = cloneStringSlice(u.EligibleTPUs)
	u.IneligibleTPUs = cloneStringSlice(u.IneligibleTPUs)
	if u.Accounts != nil {
		items := make([]AccountUsageItem, len(u.Accounts))
		for i, item := range u.Accounts {
			item.EligibleGPUs = cloneStringSlice(item.EligibleGPUs)
			item.IneligibleGPUs = cloneStringSlice(item.IneligibleGPUs)
			item.EligibleTPUs = cloneStringSlice(item.EligibleTPUs)
			item.IneligibleTPUs = cloneStringSlice(item.IneligibleTPUs)
			items[i] = item
		}
		u.Accounts = items
	}
	return u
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
		fn(cloneUsageInfo(u))
	}
}

func (s *Service) notifyAccountUsageChanged(accountID string, u UsageInfo) {
	s.hookMu.RLock()
	fn := s.onAccountUsageChanged
	s.hookMu.RUnlock()
	if fn != nil {
		fn(accountID, cloneUsageInfo(u))
	}
}

// NewService creates a Colab Service.
func NewService(runner Runner, store *config.Store) *Service {
	svc := &Service{
		runner:              runner,
		store:               store,
		accountCaches:       make(map[string]*accountCache),
		sessionCreatedCache: make(map[string]time.Time),
		driveMounts:         make(map[string]*activeDriveMount),
		stopCh:              make(chan struct{}),
	}
	_, isExec := runner.(*ExecRunner)
	svc.bridge = newKernelTaskBridge(svc, isExec)
	svc.kernelProber = svc.probeRuntimeKernel
	if isExec {
		svc.tierFetcher = svc.probeAccountTierDefault
	}
	return svc
}

// SetTierFetcher overrides the subscription-tier prober (primarily for tests).
func (s *Service) SetTierFetcher(fn func(ctx context.Context, acc config.AccountProfile, skipOfficial bool) (AccountTierInfo, bool, error)) {
	s.hookMu.Lock()
	s.tierFetcher = fn
	s.hookMu.Unlock()
}

func (s *Service) cacheSessionCreatedAt(endpoint string, ts time.Time) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" || ts.IsZero() {
		return
	}
	utc := ts.UTC()
	s.createdMu.Lock()
	if s.sessionCreatedCache == nil {
		s.sessionCreatedCache = make(map[string]time.Time)
	}
	if len(s.sessionCreatedCache) >= 512 {
		s.sessionCreatedCache = make(map[string]time.Time)
	}
	s.sessionCreatedCache[ep] = utc
	s.createdMu.Unlock()
}

func (s *Service) recordSessionCreatedAt(accountID, sessionName, endpoint, variant, accelerator, machineShape string, createdAt time.Time, source string) bool {
	if s == nil || s.store == nil {
		return false
	}
	ep := strings.TrimSpace(endpoint)
	if ep == "" || createdAt.IsZero() {
		return false
	}
	if s.resolveSessionCreatedAt(accountID, sessionName, ep) != nil {
		return false
	}
	ts := createdAt.UTC()
	s.cacheSessionCreatedAt(ep, ts)
	if sessPath := s.resolveSessionFilePath(accountID); strings.TrimSpace(sessPath) != "" {
		_ = AppendSessionCreatedEvent(filepath.Dir(sessPath), sessionName, ep, variant, accelerator, machineShape, ts, source)
	}
	return true
}

// BackfillSessionCreatedAtFromUptime estimates and persists a missing session_created timestamp
// using observed VM uptime (e.g. from /proc/uptime) when no authoritative creation record exists.
func (s *Service) BackfillSessionCreatedAtFromUptime(rawSession string, uptimeSec float64, observedAt time.Time) bool {
	if s == nil || s.store == nil || !s.store.IsColabEnabled() {
		return false
	}
	if math.IsNaN(uptimeSec) || math.IsInf(uptimeSec, 0) || uptimeSec <= 0 || uptimeSec > 30*3600 {
		return false
	}
	trimmed := strings.TrimSpace(rawSession)
	if trimmed == "" || trimmed == config.LocalNodeKey || strings.HasPrefix(strings.ToLower(trimmed), "ssh::") {
		return false
	}
	ref, err := s.parseRef(trimmed)
	if err != nil {
		return false
	}
	acc := s.resolveAccount(ref.AccountID)
	sessPath := s.resolveSessionFilePath(acc.ID)
	if strings.TrimSpace(sessPath) == "" {
		return false
	}
	localMap, err := loadLocalSessions(sessPath)
	if err != nil {
		return false
	}
	loc, ok := localMap[ref.SessionName]
	if !ok || strings.TrimSpace(loc.Endpoint) == "" {
		return false
	}
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	estimated := observedAt.UTC().Add(-time.Duration(uptimeSec * float64(time.Second)))
	return s.recordSessionCreatedAt(acc.ID, ref.SessionName, loc.Endpoint, loc.Variant, loc.Accelerator, loc.MachineShape, estimated, "telemetry_uptime")
}

func (s *Service) resolveSessionCreatedAt(accountID, sessionName, endpoint string) *time.Time {
	ep := strings.TrimSpace(endpoint)
	if ep != "" {
		s.createdMu.RLock()
		cached, ok := s.sessionCreatedCache[ep]
		s.createdMu.RUnlock()
		if ok && !cached.IsZero() {
			t := cached
			return &t
		}
	}

	if s.store == nil {
		return nil
	}

	dirs := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	addDir := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		cleaned := filepath.Clean(d)
		if _, ok := seen[cleaned]; ok {
			return
		}
		seen[cleaned] = struct{}{}
		dirs = append(dirs, cleaned)
	}
	addDir(s.store.ResolveColabConfigDir())
	if sessPath := s.resolveSessionFilePath(accountID); sessPath != "" {
		addDir(filepath.Dir(sessPath))
	}

	for _, dir := range dirs {
		if ts, ok := FindSessionCreatedAt(dir, sessionName, ep); ok && !ts.IsZero() {
			if ep != "" {
				s.cacheSessionCreatedAt(ep, ts)
			}
			t := ts
			return &t
		}
	}
	return nil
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
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _ = s.ListSessionsWithOptions(ctx, false)
		}()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			_, _ = s.GetUsageWithOptions(ctx, false)
		}()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			_ = s.WhoAmIAll(ctx, false)
		}()
		wg.Wait()

		sessTicker := time.NewTicker(20 * time.Second)
		usageTicker := time.NewTicker(90 * time.Second)
		bridgeTicker := time.NewTicker(10 * time.Second)
		defer sessTicker.Stop()
		defer usageTicker.Stop()
		defer bridgeTicker.Stop()

		for {
			select {
			case <-s.stopCh:
				return
			case <-sessTicker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				_, _ = s.ListSessionsWithOptions(ctx, true)
				cancel()
			case <-usageTicker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				_, _ = s.GetUsageWithOptions(ctx, true)
				cancel()
			case <-bridgeTicker.C:
				s.SyncAllKernelBridges()
			}
		}
	}()
}

// Shutdown stops background cache refresh loops.
func (s *Service) Shutdown() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.cancelAllDriveMounts()
		if s.bridge != nil {
			s.bridge.shutdown()
		}
	})
}

// InvalidateSessions marks the cached session list for all accounts as stale while preserving fallback data.
func (s *Service) InvalidateSessions() {
	s.acctMu.Lock()
	for _, c := range s.accountCaches {
		c.sessionsCache.invalidate()
	}
	s.acctMu.Unlock()
	s.aggInflightMu.Lock()
	s.aggSessionsGen++
	s.aggSessionsFlight = nil
	s.aggInflightMu.Unlock()
	s.aggMu.Lock()
	s.aggSessionsStale = true
	s.aggMu.Unlock()
}

// InvalidateSessionsForAccount marks the cached session list for one account as stale while preserving fallback data.
func (s *Service) InvalidateSessionsForAccount(accountID string) {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	c.sessionsCache.invalidate()
	s.aggInflightMu.Lock()
	s.aggSessionsGen++
	s.aggSessionsFlight = nil
	s.aggInflightMu.Unlock()
	s.aggMu.Lock()
	s.aggSessionsStale = true
	s.aggMu.Unlock()
}

func (s *Service) dropAggSessionsForAccountLocked(accountID string) {
	id := strings.ToLower(strings.TrimSpace(accountID))
	if id == "" || len(s.aggSessions) == 0 {
		return
	}
	filtered := make([]SessionInfo, 0, len(s.aggSessions))
	for _, sess := range s.aggSessions {
		accID := strings.ToLower(strings.TrimSpace(sess.AccountID))
		if accID == "" {
			accID = config.DefaultSystemAccountID
		}
		if accID == id {
			continue
		}
		filtered = append(filtered, sess)
	}
	s.aggSessions = filtered
}

// InvalidateAccount clears/stales cached CLI responses for a specific account.
func (s *Service) InvalidateAccount(accountID string) {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	c.sessionsCache.invalidate()
	c.usageCache.invalidate()
	c.whoamiCache.invalidate()
	c.tierCache.invalidate()
	c.setSessionError("")
	c.setUsageResult("", false)
	c.markOfficialAPIDenied(0)
	c.setAccessToken("", time.Time{})

	s.aggInflightMu.Lock()
	s.aggSessionsGen++
	s.aggSessionsFlight = nil
	s.aggInflightMu.Unlock()
	s.aggMu.Lock()
	if !acc.Enabled {
		s.dropAggSessionsForAccountLocked(acc.ID)
	}
	s.aggSessionsStale = true
	s.hasAggUsage = false
	s.aggMu.Unlock()
}

// RemoveAccountState removes cached buckets for a deleted account.
func (s *Service) RemoveAccountState(accountID string) {
	id := strings.ToLower(strings.TrimSpace(accountID))
	if id != "" {
		s.acctMu.Lock()
		delete(s.accountCaches, id)
		s.acctMu.Unlock()
	}
	s.aggInflightMu.Lock()
	s.aggSessionsGen++
	s.aggSessionsFlight = nil
	s.aggInflightMu.Unlock()
	s.aggMu.Lock()
	s.dropAggSessionsForAccountLocked(id)
	s.aggSessionsStale = true
	s.hasAggUsage = false
	s.aggMu.Unlock()
}

// InvalidateAllCaches marks all cached CLI responses across all accounts as stale.
func (s *Service) InvalidateAllCaches() {
	s.acctMu.Lock()
	for _, c := range s.accountCaches {
		c.sessionsCache.invalidate()
		c.usageCache.invalidate()
		c.whoamiCache.invalidate()
		c.tierCache.invalidate()
		c.markOfficialAPIDenied(0)
	}
	s.acctMu.Unlock()
	s.aggInflightMu.Lock()
	s.aggSessionsGen++
	s.aggSessionsFlight = nil
	s.aggInflightMu.Unlock()
	s.aggMu.Lock()
	s.aggSessionsStale = true
	s.hasAggUsage = false
	s.aggMu.Unlock()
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

// ListSessions syncs active server sessions across all enabled accounts (using cache unless stale).
func (s *Service) ListSessions(ctx context.Context) ([]SessionInfo, error) {
	return s.ListSessionsWithOptions(ctx, false)
}

func (s *Service) listSessionsForAccountRaw(ctx context.Context, accountID string, force bool) ([]SessionInfo, error) {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	return c.sessionsCache.get(
		ctx,
		force,
		func([]SessionInfo) time.Duration { return 15 * time.Second },
		func(fetchCtx context.Context) ([]SessionInfo, error) {
			return s.fetchSessionsForAccount(fetchCtx, acc, c)
		},
		cloneSessions,
	)
}

// ListSessionsForAccount returns active sessions for a single account (cached unless force=true),
// overlaid with live non-CLI activity.
func (s *Service) ListSessionsForAccount(ctx context.Context, accountID string, force bool) ([]SessionInfo, error) {
	list, err := s.listSessionsForAccountRaw(ctx, accountID, force)
	if err != nil {
		return nil, err
	}
	return s.enrichSessionsWithActivity(list), nil
}

// ListSessionsWithOptions returns aggregated active sessions across all enabled accounts,
// optionally bypassing cache when force is true.
func (s *Service) ListSessionsWithOptions(ctx context.Context, force bool) ([]SessionInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !force {
		if cached, ok := s.CachedSessions(); ok && !s.isAggSessionsStale() {
			// Check whether any enabled account cache is missing or stale; if all warm, return immediately.
			accounts := s.enabledAccounts()
			allFresh := true
			for _, acc := range accounts {
				c := s.getAccountCache(acc.ID)
				c.sessionsCache.mu.Lock()
				fresh := c.sessionsCache.has && !c.sessionsCache.stale && time.Since(c.sessionsCache.fetchedAt) < 30*time.Second
				c.sessionsCache.mu.Unlock()
				if !fresh {
					allFresh = false
					break
				}
			}
			if allFresh {
				return cached, nil
			}
		}
	}

	s.aggInflightMu.Lock()
	if !force && s.aggSessionsFlight != nil {
		flight := s.aggSessionsFlight
		s.aggInflightMu.Unlock()
		select {
		case <-flight.done:
			if flight.err != nil {
				return nil, flight.err
			}
			return s.enrichSessionsWithActivity(cloneSessions(flight.val)), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if force {
		s.aggSessionsGen++
	}
	myGen := s.aggSessionsGen
	flight := &cachedInflight[[]SessionInfo]{done: make(chan struct{})}
	s.aggSessionsFlight = flight
	s.aggInflightMu.Unlock()

	sessionsFlightCompleted := false
	defer func() {
		if sessionsFlightCompleted {
			return
		}
		s.aggInflightMu.Lock()
		if s.aggSessionsFlight == flight {
			s.aggSessionsFlight = nil
		}
		s.aggInflightMu.Unlock()
		flight.err = errors.New("sessions refresh aborted")
		close(flight.done)
	}()

	accounts := s.enabledAccounts()
	type acctSessionsRes struct {
		list []SessionInfo
		err  error
	}
	results := make([]acctSessionsRes, len(accounts))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, account config.AccountProfile) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			list, err := s.listSessionsForAccountRaw(ctx, account.ID, force)
			results[idx] = acctSessionsRes{list: list, err: err}
		}(i, acc)
	}
	wg.Wait()

	merged := make([]SessionInfo, 0)
	var firstErr error
	anySucceeded := false
	usedFallback := false
	for i, res := range results {
		if res.err != nil {
			if firstErr == nil {
				firstErr = res.err
			}
			usedFallback = true
			if cachedAcc, ok := s.getAccountCache(accounts[i].ID).sessionsCache.peek(cloneSessions); ok {
				merged = append(merged, cachedAcc...)
			}
			continue
		}
		anySucceeded = true
		merged = append(merged, res.list...)
	}

	s.aggInflightMu.Lock()
	staleGen := s.aggSessionsGen != myGen
	if s.aggSessionsFlight == flight {
		s.aggSessionsFlight = nil
	}
	s.aggInflightMu.Unlock()

	var outErr error
	var enriched []SessionInfo
	if !anySucceeded && firstErr != nil {
		outErr = firstErr
	} else {
		enriched = s.enrichSessionsWithActivity(cloneSessions(merged))
		if !staleGen {
			s.aggMu.Lock()
			s.aggSessions = cloneSessions(merged)
			s.hasAggSessions = true
			s.aggSessionsStale = usedFallback
			s.aggMu.Unlock()
			s.notifySessionsChanged(enriched)
		}
	}

	flight.val = cloneSessions(merged)
	flight.err = outErr
	sessionsFlightCompleted = true
	close(flight.done)

	if outErr != nil {
		return nil, outErr
	}
	return enriched, nil
}

func (s *Service) configuredRuntimeHours() (float64, float64) {
	proHours := ColabRuntimeHoursStandard
	proPlusHours := ColabRuntimeHoursProPlus
	if s != nil && s.store != nil {
		cfg := s.store.Get()
		if cfg.ColabRuntimeHoursPro > 0 {
			proHours = cfg.ColabRuntimeHoursPro
		}
		if cfg.ColabRuntimeHoursProPlus > 0 {
			proPlusHours = cfg.ColabRuntimeHoursProPlus
		}
	}
	return proHours, proPlusHours
}

func (s *Service) resolveAccountTierAndRuntimeHours(accountID string) (string, float64) {
	if s == nil {
		return "", 0
	}
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	if t, ok := c.tierCache.peek(cloneAccountTierInfo); ok && strings.TrimSpace(t.SubscriptionTier) != "" {
		tier := strings.TrimSpace(t.SubscriptionTier)
		proHours, proPlusHours := s.configuredRuntimeHours()
		return tier, MaxRuntimeHoursForTierWithLimits(tier, proHours, proPlusHours)
	}
	return "", 0
}

func (s *Service) fetchSessionsForAccount(ctx context.Context, acc config.AccountProfile, cache *accountCache) ([]SessionInfo, error) {
	tierDone := make(chan struct{})
	s.hookMu.RLock()
	hasTierFetcher := s.tierFetcher != nil
	s.hookMu.RUnlock()
	_, hasCachedTier := cache.tierCache.peek(cloneAccountTierInfo)
	if hasTierFetcher && !hasCachedTier {
		go func() {
			defer close(tierDone)
			tCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			_, _ = s.GetAccountTierForAccount(tCtx, acc.ID, false)
		}()
	} else {
		close(tierDone)
	}

	res, err := s.runner.Run(ctx, RunOptions{AccountID: acc.ID}, "sessions")
	if err != nil {
		cache.setSessionError(err.Error())
		return nil, err
	}
	serverSessions := ParseSessionsOutput(res.Stdout)

	// Query status for IDLE/BUSY & last execution (also reconciles local state).
	statusMap := make(map[string]SessionInfo)
	stRes, stErr := s.runner.Run(ctx, RunOptions{AccountID: acc.ID}, "status")
	if stErr == nil {
		for _, item := range ParseStatusOutput(stRes.Stdout) {
			statusMap[item.Name] = item
		}
	}

	// Read local sessions.json strictly read-only and strip sensitive token.
	localMap, _ := loadLocalSessions(s.resolveSessionFilePath(acc.ID))
	if len(serverSessions) == 0 && stErr != nil && len(localMap) > 0 {
		cache.setSessionError(stErr.Error())
		return nil, stErr
	}
	cache.setSessionError("")
	endpointToLocal := make(map[string]string, len(localMap))
	for name, loc := range localMap {
		ep := strings.TrimSpace(loc.Endpoint)
		if ep != "" && name != "" && name != "?" {
			endpointToLocal[ep] = name
		}
	}

	<-tierDone
	proHours, _ := s.configuredRuntimeHours()
	accTier, accMaxHours := s.resolveAccountTierAndRuntimeHours(acc.ID)
	if accMaxHours <= 0 {
		accMaxHours = proHours
	}

	merged := make([]SessionInfo, 0, len(serverSessions))
	for _, srv := range serverSessions {
		srv.AccountID = acc.ID
		srv.AccountName = acc.Name
		srv.AccountEmail = acc.Email
		srv.AccountColor = acc.Color
		srv.AccountSubscriptionTier = accTier
		srv.MaxRuntimeHours = accMaxHours
		if (srv.IsOrphan || srv.Name == "?") && strings.TrimSpace(srv.Endpoint) != "" {
			if localName, ok := endpointToLocal[strings.TrimSpace(srv.Endpoint)]; ok {
				srv.Name = localName
				srv.IsOrphan = false
			}
		}
		if srv.IsOrphan {
			srv.Key = FormatOrphanSessionKey(acc.ID, srv.Endpoint)
		} else {
			srv.Key = FormatSessionRef(acc.ID, srv.Name)
		}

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
		srv.CreatedAt = s.resolveSessionCreatedAt(acc.ID, srv.Name, srv.Endpoint)
		merged = append(merged, srv)
	}

	if len(merged) > 0 {
		probes := make([]RuntimeKernelProbe, len(merged))
		probeCtx, probeCancel := context.WithTimeout(ctx, 5*time.Second)
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i := range merged {
			if merged[i].IsOrphan {
				continue
			}
			loc, ok := localMap[merged[i].Name]
			if !ok || strings.TrimSpace(loc.URL) == "" || strings.TrimSpace(loc.Token) == "" {
				continue
			}
			wg.Add(1)
			go func(idx int, proxyURL, token string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				probes[idx] = s.probeKernelForAccount(probeCtx, acc, proxyURL, token)
			}(i, loc.URL, loc.Token)
		}
		wg.Wait()
		probeCancel()
		for i := range merged {
			localRunning := ""
			if loc, ok := localMap[merged[i].Name]; ok {
				localRunning = loc.Running
			}
			applyKernelProbeToSession(&merged[i], probes[i], localRunning)
		}
	}
	return merged, nil
}

func (s *Service) probeKernelForAccount(ctx context.Context, acc config.AccountProfile, proxyURL, token string) RuntimeKernelProbe {
	s.hookMu.RLock()
	prober := s.kernelProber
	s.hookMu.RUnlock()
	if prober == nil {
		prober = s.probeRuntimeKernel
	}
	return prober(ctx, acc, proxyURL, token)
}

func applyKernelProbeToSession(sess *SessionInfo, probe RuntimeKernelProbe, localRunning string) {
	if sess == nil {
		return
	}
	if probe.OK {
		sess.ColabStatusSource = ColabStatusSourceRuntimeAPI
		sess.ColabKernelStatus = probe.Status
		if probe.LastActivity != nil {
			t := *probe.LastActivity
			sess.ColabKernelLastActivity = &t
		} else {
			sess.ColabKernelLastActivity = nil
		}
		sess.ColabKernelConnections = probe.Connections
		if strings.TrimSpace(sess.KernelID) == "" && strings.TrimSpace(probe.KernelID) != "" {
			sess.KernelID = probe.KernelID
		}
		if probe.Status == ColabKernelStatusBusy || probe.Status == ColabKernelStatusStarting {
			sess.Status = "BUSY"
		} else if strings.TrimSpace(localRunning) == "" && sess.Status != "BUSY" {
			sess.Status = "IDLE"
		}
		return
	}
	sess.ColabStatusSource = ColabStatusSourceCLILocal
	switch sess.Status {
	case "BUSY":
		sess.ColabKernelStatus = ColabKernelStatusBusy
	case "IDLE":
		sess.ColabKernelStatus = ColabKernelStatusIdle
	}
}

// GetSessionStatus queries `colab status -s <name>`.
func (s *Service) GetSessionStatus(ctx context.Context, rawSession string) (*SessionInfo, error) {
	ref, err := s.parseRef(rawSession)
	if err != nil {
		return nil, err
	}
	acc := s.resolveAccount(ref.AccountID)
	res, err := s.runner.Run(ctx, RunOptions{AccountID: acc.ID}, "status", "-s", ref.SessionName)
	if err != nil {
		return nil, err
	}
	parsed := ParseStatusOutput(res.Stdout)
	if len(parsed) == 0 {
		return nil, fmt.Errorf("未找到会话 %q（可能已被服务端释放）", ref.SessionName)
	}
	info := parsed[0]
	info.Key = ref.StorageKey()
	info.AccountID = acc.ID
	info.AccountName = acc.Name
	info.AccountEmail = acc.Email
	info.AccountColor = acc.Color
	proHours, _ := s.configuredRuntimeHours()
	info.AccountSubscriptionTier, info.MaxRuntimeHours = s.resolveAccountTierAndRuntimeHours(acc.ID)
	if info.MaxRuntimeHours <= 0 {
		info.MaxRuntimeHours = proHours
	}
	var probe RuntimeKernelProbe
	localRunning := ""
	localMap, _ := loadLocalSessions(s.resolveSessionFilePath(acc.ID))
	if loc, ok := localMap[ref.SessionName]; ok {
		info.KernelID = loc.KernelID
		info.SessionID = loc.SessionID
		info.TokenExpiresAt = loc.TokenExpiresAt
		localRunning = loc.Running
		if strings.TrimSpace(loc.URL) != "" && strings.TrimSpace(loc.Token) != "" {
			probeCtx, probeCancel := context.WithTimeout(ctx, 5*time.Second)
			probe = s.probeKernelForAccount(probeCtx, acc, loc.URL, loc.Token)
			probeCancel()
		}
	}
	applyKernelProbeToSession(&info, probe, localRunning)
	info.CreatedAt = s.resolveSessionCreatedAt(acc.ID, info.Name, info.Endpoint)
	s.enrichSessionWithActivity(&info)
	return &info, nil
}

func (s *Service) activeDriveMountLabel(sessionKey string) string {
	s.driveMu.Lock()
	job := s.driveMounts[sessionKey]
	s.driveMu.Unlock()
	if job == nil || job.isExpired() {
		return ""
	}
	st := job.snapshot()
	switch st.Stage {
	case "starting", "awaiting_auth", "mounting":
		return "Drive 挂载"
	default:
		return ""
	}
}

func (s *Service) enrichSessionsWithActivity(list []SessionInfo) []SessionInfo {
	for i := range list {
		s.enrichSessionWithActivity(&list[i])
	}
	return list
}

func (s *Service) enrichSessionWithActivity(sess *SessionInfo) {
	if sess == nil {
		return
	}
	if sess.Provider == "" {
		sess.Provider = "colab"
	}
	if sess.Capabilities == nil {
		sess.Capabilities = DefaultCapabilitiesForProvider("colab")
	}
	if sess.WorkDir == "" {
		sess.WorkDir = "/content"
	}
	if sess.Provider == "colab" {
		proHours, proPlusHours := s.configuredRuntimeHours()
		if tier, maxHours := s.resolveAccountTierAndRuntimeHours(sess.AccountID); tier != "" {
			sess.AccountSubscriptionTier = tier
			sess.MaxRuntimeHours = maxHours
		} else if sess.AccountSubscriptionTier != "" {
			sess.MaxRuntimeHours = MaxRuntimeHoursForTierWithLimits(sess.AccountSubscriptionTier, proHours, proPlusHours)
		} else {
			sess.MaxRuntimeHours = proHours
		}
	}
	if sess.CreatedAt == nil {
		if ep := strings.TrimSpace(sess.Endpoint); ep != "" {
			s.createdMu.RLock()
			cached, ok := s.sessionCreatedCache[ep]
			s.createdMu.RUnlock()
			if ok && !cached.IsZero() {
				t := cached
				sess.CreatedAt = &t
			}
		}
	}
	if sess.IsOrphan {
		return
	}
	key := strings.TrimSpace(sess.Key)
	if key == "" {
		key = FormatSessionRef(sess.AccountID, sess.Name)
	}

	var labels []string
	seen := make(map[string]struct{}, 4)
	addLabel := func(lbl string) {
		lbl = strings.TrimSpace(lbl)
		if lbl == "" {
			return
		}
		if _, ok := seen[lbl]; ok {
			return
		}
		seen[lbl] = struct{}{}
		labels = append(labels, lbl)
	}

	rawRunning := strings.TrimSpace(sess.Running)
	hasBridgeRaw := isBridgeRunnerScriptLabel(rawRunning)
	hasCLIExec := strings.HasPrefix(rawRunning, "exec(")
	hasCLIInstall := strings.Contains(rawRunning, "automation(install)")
	hasCLIDriveMount := strings.Contains(rawRunning, "automation(drivemount)")

	busy := sess.Status == "BUSY"
	if busy && rawRunning != "" && !hasBridgeRaw {
		addLabel(rawRunning)
	}
	if sess.ColabStatusSource == ColabStatusSourceRuntimeAPI &&
		(sess.ColabKernelStatus == ColabKernelStatusBusy || sess.ColabKernelStatus == ColabKernelStatusStarting) {
		busy = true
	}

	if dmLabel := s.activeDriveMountLabel(key); dmLabel != "" {
		busy = true
		if !hasCLIDriveMount {
			addLabel(dmLabel)
		}
	}

	s.hookMu.RLock()
	provider := s.activityProvider
	s.hookMu.RUnlock()

	if provider != nil {
		if extBusy, extLabel := provider(key); extBusy {
			busy = true
			for _, part := range strings.Split(extLabel, " + ") {
				p := strings.TrimSpace(part)
				if p == "" {
					continue
				}
				if hasCLIExec && (p == "代码执行" || strings.HasPrefix(p, "代码执行 (")) {
					continue
				}
				if hasCLIInstall && p == "安装依赖" {
					continue
				}
				addLabel(p)
			}
		}
	}

	if busy {
		sess.Status = "BUSY"
		if len(labels) == 0 {
			if hasBridgeRaw {
				addLabel("Jasna 内核桥接")
			} else if sess.ColabStatusSource == ColabStatusSourceRuntimeAPI &&
				(sess.ColabKernelStatus == ColabKernelStatusBusy || sess.ColabKernelStatus == ColabKernelStatusStarting) {
				addLabel("Colab Kernel")
			}
		}
		if len(labels) > 0 {
			sess.Running = strings.Join(labels, " + ")
		}
	}
}

// StopSession terminates a session and releases the remote VM.
// Also supports orphan keys ("<accountID>::?::<endpoint>") for backward compatibility.
func (s *Service) StopSession(ctx context.Context, rawSession string) (string, error) {
	if accID, ep, ok := ParseOrphanSessionKey(rawSession); ok {
		return s.StopOrphanSession(ctx, accID, ep)
	}
	ref, err := s.parseRef(rawSession)
	if err != nil {
		return "", err
	}
	if s.activeDriveMountLabel(ref.StorageKey()) != "" {
		s.CancelDriveMount(ref.StorageKey())
	}
	s.yieldKernelBridgeNoInterrupt(ctx, ref.StorageKey(), 30*time.Second)
	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, "stop", "-s", ref.SessionName)
	s.InvalidateSessionsForAccount(ref.AccountID)
	if err != nil {
		return strings.TrimSpace(res.Stdout + "\n" + res.Stderr), err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// StopIdleSessions stops all locally tracked IDLE sessions (across all enabled accounts or a specific accountID).
func (s *Service) StopIdleSessions(ctx context.Context, accountID string) ([]string, []string, error) {
	var (
		sessions []SessionInfo
		err      error
	)
	trimmedAcc := strings.TrimSpace(accountID)
	if trimmedAcc != "" {
		acc := s.resolveAccount(trimmedAcc)
		sessions, err = s.ListSessionsForAccount(ctx, acc.ID, true)
	} else {
		sessions, err = s.ListSessionsWithOptions(ctx, true)
	}
	if err != nil {
		return nil, nil, err
	}

	s.hookMu.RLock()
	preStopCheck := s.preStopBusyCheck
	s.hookMu.RUnlock()

	var stopped []string
	var errs []string
	skippedBusy := false
	for _, sess := range sessions {
		if sess.IsOrphan || sess.Status == "BUSY" {
			continue
		}
		targetKey := sess.Key
		if targetKey == "" {
			targetKey = FormatSessionRef(sess.AccountID, sess.Name)
		}
		if preStopCheck != nil {
			if busy, _ := preStopCheck(ctx, targetKey); busy {
				skippedBusy = true
				continue
			}
		}
		if _, stopErr := s.StopSession(ctx, targetKey); stopErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", targetKey, stopErr))
		} else {
			stopped = append(stopped, targetKey)
		}
	}
	if skippedBusy && len(stopped) == 0 {
		s.EmitSessionsSnapshot()
	}
	if trimmedAcc != "" {
		s.InvalidateSessionsForAccount(trimmedAcc)
	} else {
		s.InvalidateSessions()
	}
	return stopped, errs, nil
}

// RestartKernel restarts a session's Jupyter kernel while preserving the VM.
func (s *Service) RestartKernel(ctx context.Context, rawSession string) (string, error) {
	ref, err := s.parseRef(rawSession)
	if err != nil {
		return "", err
	}
	if s.activeDriveMountLabel(ref.StorageKey()) != "" {
		s.CancelDriveMount(ref.StorageKey())
	}
	s.YieldKernelBridge(ctx, ref.StorageKey(), 20*time.Second)
	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, "restart-kernel", "-s", ref.SessionName)
	s.InvalidateSessionsForAccount(ref.AccountID)
	if err != nil {
		return strings.TrimSpace(res.Stdout + "\n" + res.Stderr), err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// GetSessionURL retrieves the browser attachment URL via `colab url`.
func (s *Service) GetSessionURL(ctx context.Context, rawSession, host string) (string, error) {
	ref, err := s.parseRef(rawSession)
	if err != nil {
		return "", err
	}
	args := []string{"url", "-s", ref.SessionName}
	if strings.TrimSpace(host) != "" {
		args = append(args, "--host", strings.TrimSpace(host))
	}
	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// GetUsage fetches aggregated compute-unit balance and rate across all enabled accounts.
func (s *Service) GetUsage(ctx context.Context) (UsageInfo, error) {
	return s.GetUsageWithOptions(ctx, false)
}

// GetUsageForAccount fetches compute-unit balance and rate for a single account.
func (s *Service) GetUsageForAccount(ctx context.Context, accountID string, force bool) (UsageInfo, error) {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	return c.usageCache.get(
		ctx,
		force,
		func(UsageInfo) time.Duration { return 60 * time.Second },
		func(fetchCtx context.Context) (UsageInfo, error) {
			return s.fetchUsageForAccount(fetchCtx, acc, c)
		},
		cloneUsageInfo,
	)
}

// GetUsageWithOptions fetches compute-unit balance across all enabled accounts, optionally bypassing cache.
func (s *Service) GetUsageWithOptions(ctx context.Context, force bool) (UsageInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !force {
		if cached, ok := s.CachedUsage(); ok {
			accounts := s.enabledAccounts()
			allFresh := true
			for _, acc := range accounts {
				c := s.getAccountCache(acc.ID)
				c.usageCache.mu.Lock()
				fresh := c.usageCache.has && time.Since(c.usageCache.fetchedAt) < 60*time.Second
				c.usageCache.mu.Unlock()
				if !fresh {
					allFresh = false
					break
				}
			}
			if allFresh {
				return cached, nil
			}
		}
	}

	s.aggInflightMu.Lock()
	if !force && s.aggUsageFlight != nil {
		flight := s.aggUsageFlight
		s.aggInflightMu.Unlock()
		select {
		case <-flight.done:
			return cloneUsageInfo(flight.val), flight.err
		case <-ctx.Done():
			return UsageInfo{}, ctx.Err()
		}
	}
	flight := &cachedInflight[UsageInfo]{done: make(chan struct{})}
	s.aggUsageFlight = flight
	s.aggInflightMu.Unlock()

	usageFlightCompleted := false
	defer func() {
		if usageFlightCompleted {
			return
		}
		s.aggInflightMu.Lock()
		if s.aggUsageFlight == flight {
			s.aggUsageFlight = nil
		}
		s.aggInflightMu.Unlock()
		flight.err = errors.New("usage refresh aborted")
		close(flight.done)
	}()

	accounts := s.enabledAccounts()
	type acctUsageRes struct {
		acc   config.AccountProfile
		usage UsageInfo
		err   error
	}
	results := make([]acctUsageRes, len(accounts))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, account config.AccountProfile) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			u, err := s.GetUsageForAccount(ctx, account.ID, force)
			results[idx] = acctUsageRes{acc: account, usage: u, err: err}
		}(i, acc)
	}
	wg.Wait()

	agg := UsageInfo{
		Accounts: make([]AccountUsageItem, 0, len(results)),
	}
	var firstErr error
	anySucceeded := false
	nowStr := time.Now().UTC().Format(time.RFC3339)

	for _, res := range results {
		item := AccountUsageItem{
			AccountID:    res.acc.ID,
			AccountName:  res.acc.Name,
			AccountEmail: res.acc.Email,
			AccountColor: res.acc.Color,
		}
		if res.err != nil {
			item.Error = res.err.Error()
			if firstErr == nil {
				firstErr = res.err
			}
		} else {
			anySucceeded = true
			item.SubscriptionTier = res.usage.SubscriptionTier
			item.SubscriptionTierSource = res.usage.SubscriptionTierSource
			item.EligibleGPUs = cloneStringSlice(res.usage.EligibleGPUs)
			item.IneligibleGPUs = cloneStringSlice(res.usage.IneligibleGPUs)
			item.EligibleTPUs = cloneStringSlice(res.usage.EligibleTPUs)
			item.IneligibleTPUs = cloneStringSlice(res.usage.IneligibleTPUs)
			item.Balance = res.usage.Balance
			item.UsageRateHourly = res.usage.UsageRateHourly
			item.ActiveAssignments = res.usage.ActiveAssignments
			item.EstimatedHoursRemaining = res.usage.EstimatedHoursRemaining
			item.LowBalanceAlert = res.usage.LowBalanceAlert
			item.UpdatedAt = nowStr

			agg.Balance += res.usage.Balance
			agg.UsageRateHourly += res.usage.UsageRateHourly
			agg.ActiveAssignments += res.usage.ActiveAssignments
			if res.usage.LowBalanceAlert {
				agg.LowBalanceAlert = true
			}
		}
		agg.Accounts = append(agg.Accounts, item)
	}

	if agg.UsageRateHourly > 0 {
		rem := agg.Balance / agg.UsageRateHourly
		agg.EstimatedHoursRemaining = &rem
	}

	var outErr error
	if !anySucceeded && firstErr != nil {
		outErr = firstErr
	} else {
		if len(results) == 1 && results[0].err == nil {
			agg.AccountID = results[0].acc.ID
			agg.AccountName = results[0].acc.Name
			agg.AccountEmail = results[0].acc.Email
			agg.AccountColor = results[0].acc.Color
			agg.SubscriptionTier = results[0].usage.SubscriptionTier
			agg.SubscriptionTierSource = results[0].usage.SubscriptionTierSource
			agg.EligibleGPUs = cloneStringSlice(results[0].usage.EligibleGPUs)
			agg.IneligibleGPUs = cloneStringSlice(results[0].usage.IneligibleGPUs)
			agg.EligibleTPUs = cloneStringSlice(results[0].usage.EligibleTPUs)
			agg.IneligibleTPUs = cloneStringSlice(results[0].usage.IneligibleTPUs)
			agg.Raw = results[0].usage.Raw
		}
		s.aggMu.Lock()
		s.aggUsage = cloneUsageInfo(agg)
		s.hasAggUsage = true
		s.aggMu.Unlock()
		s.notifyUsageChanged(agg)
	}

	s.aggInflightMu.Lock()
	if s.aggUsageFlight == flight {
		s.aggUsageFlight = nil
	}
	s.aggInflightMu.Unlock()

	flight.val = cloneUsageInfo(agg)
	flight.err = outErr
	usageFlightCompleted = true
	close(flight.done)

	if outErr != nil {
		return UsageInfo{}, outErr
	}
	return agg, nil
}

// GetAccountTierForAccount probes or returns cached Colab subscription tier and eligible hardware for one account.
func (s *Service) GetAccountTierForAccount(ctx context.Context, accountID string, force bool) (AccountTierInfo, error) {
	s.hookMu.RLock()
	fetcher := s.tierFetcher
	s.hookMu.RUnlock()
	if fetcher == nil {
		return AccountTierInfo{}, errors.New("tier fetcher not configured")
	}

	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	prevTier := ""
	if prev, ok := c.tierCache.peek(cloneAccountTierInfo); ok {
		prevTier = prev.SubscriptionTier
	}
	info, err := c.tierCache.get(
		ctx,
		force,
		func(v AccountTierInfo) time.Duration {
			if v.SubscriptionTier == "" {
				return 60 * time.Second
			}
			return 5 * time.Minute
		},
		func(fetchCtx context.Context) (AccountTierInfo, error) {
			skipOfficial := !force && c.isOfficialAPIDenied()
			info, bothDenied, err := fetcher(fetchCtx, acc, skipOfficial)
			if bothDenied {
				c.markOfficialAPIDenied(30 * time.Minute)
			} else if info.SubscriptionTierSource == TierSourcePublicAPI || info.SubscriptionTierSource == TierSourceGAPI {
				c.markOfficialAPIDenied(0)
			}
			return info, err
		},
		cloneAccountTierInfo,
	)
	if err == nil && info.SubscriptionTier != "" && info.SubscriptionTier != prevTier {
		s.EmitSessionsSnapshot()
	}
	return info, err
}

func (s *Service) fetchUsageForAccount(ctx context.Context, acc config.AccountProfile, cache *accountCache) (UsageInfo, error) {
	var (
		tierInfo AccountTierInfo
		tierErr  error
		tierDone = make(chan struct{})
	)
	s.hookMu.RLock()
	hasFetcher := s.tierFetcher != nil
	s.hookMu.RUnlock()

	if hasFetcher {
		go func() {
			defer close(tierDone)
			tCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			tierInfo, tierErr = s.GetAccountTierForAccount(tCtx, acc.ID, false)
		}()
	} else {
		close(tierDone)
	}

	res, err := s.runner.Run(ctx, RunOptions{AccountID: acc.ID}, "usage")
	if err != nil {
		cache.setUsageResult(err.Error(), false)
		return UsageInfo{}, err
	}
	threshold := s.resolveAlertThreshold(acc.ID)
	u, err := ParseUsageOutput(res.Stdout, threshold)
	if err != nil {
		cache.setUsageResult(err.Error(), false)
		return UsageInfo{}, err
	}
	u.AccountID = acc.ID
	u.AccountName = acc.Name
	u.AccountEmail = acc.Email
	u.AccountColor = acc.Color

	<-tierDone
	if tierErr == nil {
		u.SubscriptionTier = tierInfo.SubscriptionTier
		u.SubscriptionTierSource = tierInfo.SubscriptionTierSource
		u.EligibleGPUs = cloneStringSlice(tierInfo.EligibleGPUs)
		u.IneligibleGPUs = cloneStringSlice(tierInfo.IneligibleGPUs)
		u.EligibleTPUs = cloneStringSlice(tierInfo.EligibleTPUs)
		u.IneligibleTPUs = cloneStringSlice(tierInfo.IneligibleTPUs)
	}

	cache.setUsageResult("", true)
	s.notifyAccountUsageChanged(acc.ID, u)
	return u, nil
}

// WhoAmI runs `colab whoami` for the default account.
func (s *Service) WhoAmI(ctx context.Context) WhoAmIInfo {
	return s.WhoAmIWithOptions(ctx, false)
}

// WhoAmIWithOptions runs `colab whoami` for the default account, optionally bypassing cache.
func (s *Service) WhoAmIWithOptions(ctx context.Context, force bool) WhoAmIInfo {
	return s.WhoAmIForAccount(ctx, "", force)
}

// WhoAmIForAccount runs `colab whoami` for a specific account (or default when accountID is empty).
func (s *Service) WhoAmIForAccount(ctx context.Context, accountID string, force bool) WhoAmIInfo {
	acc := s.resolveAccount(accountID)
	c := s.getAccountCache(acc.ID)
	info, err := c.whoamiCache.get(
		ctx,
		force,
		func(v WhoAmIInfo) time.Duration {
			if v.Error != "" {
				return 15 * time.Second
			}
			return 120 * time.Second
		},
		func(fetchCtx context.Context) (WhoAmIInfo, error) {
			return s.fetchWhoAmIForAccount(fetchCtx, acc), nil
		},
		nil,
	)
	if err != nil {
		return WhoAmIInfo{
			AccountID:    acc.ID,
			AccountName:  acc.Name,
			AccountColor: acc.Color,
			AuthProvider: s.resolveAuthMode(acc.ID),
			Error:        err.Error(),
			Healthy:      false,
		}
	}
	return info
}

// WhoAmIAll runs `colab whoami` across all enabled accounts concurrently.
func (s *Service) WhoAmIAll(ctx context.Context, force bool) []WhoAmIInfo {
	accounts := s.enabledAccounts()
	out := make([]WhoAmIInfo, len(accounts))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, account config.AccountProfile) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[idx] = s.WhoAmIForAccount(ctx, account.ID, force)
		}(i, acc)
	}
	wg.Wait()
	return out
}

func (s *Service) fetchWhoAmIForAccount(ctx context.Context, acc config.AccountProfile) WhoAmIInfo {
	res, err := s.runner.Run(ctx, RunOptions{AccountID: acc.ID}, "whoami")
	if err != nil {
		out := ParseWhoAmIOutput(res.Stdout)
		out.Error = strings.TrimSpace(res.Stderr)
		if out.Error == "" {
			out.Error = err.Error()
		}
		if cliErr, ok := err.(*CLIError); ok && cliErr.Hint != "" {
			out.Hint = cliErr.Hint
		}
		out.AccountID = acc.ID
		out.AccountName = acc.Name
		out.AccountColor = acc.Color
		out.AuthProvider = s.resolveAuthMode(acc.ID)
		out.Healthy = false
		return out
	}
	out := ParseWhoAmIOutput(res.Stdout)
	out.AccountID = acc.ID
	out.AccountName = acc.Name
	out.AccountColor = acc.Color
	if out.AuthProvider == "" {
		out.AuthProvider = s.resolveAuthMode(acc.ID)
	}
	if s.store != nil && out.Email != "" && !strings.HasPrefix(out.Email, "<") && out.Email != acc.Email {
		_, _ = s.store.UpdateAccount(acc.ID, func(a *config.AccountProfile) {
			a.Email = out.Email
		})
	}
	s.applyCachedOrProbeTierToWhoAmI(ctx, acc.ID, &out)
	return out
}

func (s *Service) applyCachedOrProbeTierToWhoAmI(ctx context.Context, accountID string, out *WhoAmIInfo) {
	if out == nil {
		return
	}
	cache := s.getAccountCache(accountID)
	if t, ok := cache.tierCache.peek(cloneAccountTierInfo); ok {
		out.SubscriptionTier = t.SubscriptionTier
		out.SubscriptionTierSource = t.SubscriptionTierSource
		out.EligibleGPUs = cloneStringSlice(t.EligibleGPUs)
		out.IneligibleGPUs = cloneStringSlice(t.IneligibleGPUs)
		out.EligibleTPUs = cloneStringSlice(t.EligibleTPUs)
		out.IneligibleTPUs = cloneStringSlice(t.IneligibleTPUs)
		return
	}
	s.hookMu.RLock()
	hasFetcher := s.tierFetcher != nil
	s.hookMu.RUnlock()
	if !hasFetcher || !out.Healthy {
		return
	}
	tCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if t, err := s.GetAccountTierForAccount(tCtx, accountID, false); err == nil {
		out.SubscriptionTier = t.SubscriptionTier
		out.SubscriptionTierSource = t.SubscriptionTierSource
		out.EligibleGPUs = cloneStringSlice(t.EligibleGPUs)
		out.IneligibleGPUs = cloneStringSlice(t.IneligibleGPUs)
		out.EligibleTPUs = cloneStringSlice(t.EligibleTPUs)
		out.IneligibleTPUs = cloneStringSlice(t.IneligibleTPUs)
	}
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
	return s.ListFilesWithAutoCreate(ctx, session, remotePath, detail, false)
}

// ListFilesWithAutoCreate lists directory contents and, when autoCreate is true, creates missing safe target directories (never unmounted /content/drive paths).
func (s *Service) ListFilesWithAutoCreate(ctx context.Context, session, remotePath string, detail, autoCreate bool) ([]FileEntry, error) {
	ref, err := s.parseRef(session)
	if err != nil {
		return nil, err
	}
	target := NormalizeRemotePath(remotePath)

	if detail {
		if enriched, ok := s.listFilesDetailed(ctx, ref, target, autoCreate); ok {
			return enriched, nil
		}
	} else if autoCreate {
		_ = s.EnsureDirs(ctx, session, []string{target})
	}

	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, "ls", "-s", ref.SessionName, target)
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

func (s *Service) listFilesDetailed(ctx context.Context, ref SessionRef, target string, autoCreate bool) ([]FileEntry, bool) {
	const sentinel = "__COLAB_WEB_LS__"
	pyAutoCreate := "False"
	if autoCreate {
		pyAutoCreate = "True"
	}
	probe := fmt.Sprintf(`import json, os, datetime
_target = %q
_auto_create = %s
def _is_drive_subpath(p):
    p = (p or "").rstrip("/")
    return p == "/content/drive" or p.startswith("/content/drive/")
def _is_drive_mounted():
    try:
        return os.path.ismount("/content/drive") or os.stat("/content/drive").st_dev != os.stat("/content").st_dev
    except Exception:
        return False
_out = []
try:
    if _auto_create and not os.path.isdir(_target):
        if not _is_drive_subpath(_target) or _is_drive_mounted():
            os.makedirs(_target, exist_ok=True)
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
`, target, pyAutoCreate, sentinel, sentinel)

	if s.sshExec != nil {
		if stdout, _, sshErr := s.sshExec.Exec(ctx, ref.StorageKey(), "python3 -", strings.NewReader(probe)); sshErr == nil {
			if items, ok := parseDetailedListOutput(stdout, sentinel); ok {
				return items, true
			}
		}
	}

	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(probe)}, "exec", "-s", ref.SessionName, "--timeout", "15")
	if err != nil {
		return nil, false
	}
	return parseDetailedListOutput(res.Stdout, sentinel)
}

// UploadFile uploads a local reader stream to a remote path, preferring zero-buffering SSH streaming
// and falling back to `colab upload` if SSH is unavailable or rejected.
func (s *Service) UploadFile(ctx context.Context, session, remotePath, filename string, r io.Reader) error {
	ref, err := s.requireLocalSessionRef(session)
	if err != nil {
		return err
	}
	target := NormalizeRemotePath(remotePath)

	if s.sshExec != nil {
		// Buffer into temp file only if needed so fallback can still read intact bytes if SSH Dial fails?
		// Wait: OpenWriteStream guarantees it acquires the SSH lease and starts remote `cat` BEFORE reading `r`.
		if err := s.sshExec.OpenWriteStream(ctx, ref.StorageKey(), target, r); err == nil {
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

	if parent := path.Dir(target); parent != "" && parent != "." && parent != "/" {
		_ = s.EnsureDirs(ctx, session, []string{parent})
	}
	_, err = s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, "upload", "-s", ref.SessionName, tmpFile, target)
	return err
}

// EnsureDirs creates any missing directories on a Colab session while refusing to create /content/drive subpaths unless mounted.
func (s *Service) EnsureDirs(ctx context.Context, session string, dirs []string) error {
	seen := make(map[string]struct{}, len(dirs))
	cleaned := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
			continue
		}
		norm := NormalizeRemotePath(trimmed)
		if norm == "" || norm == "/" || norm == "." {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		cleaned = append(cleaned, norm)
	}
	if len(cleaned) == 0 {
		return nil
	}
	reqJSON, _ := json.Marshal(map[string]any{"dirs": cleaned})
	py := fmt.Sprintf(`import json, os
_req = json.loads(%q)
def _is_drive_subpath(p):
    p = (p or "").rstrip("/")
    return p == "/content/drive" or p.startswith("/content/drive/")
def _is_drive_mounted():
    try:
        return os.path.ismount("/content/drive") or os.stat("/content/drive").st_dev != os.stat("/content").st_dev
    except Exception:
        return False
try:
    _mounted = _is_drive_mounted()
    _created = []
    for _d in _req.get("dirs", []):
        if not _d or (_is_drive_subpath(_d) and not _mounted):
            continue
        if os.path.exists(_d) and not os.path.isdir(_d):
            continue
        os.makedirs(_d, exist_ok=True)
        _created.append(_d)
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "created": _created}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))
	_, err := s.runFileOpPython(ctx, session, py, 20)
	return err
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// StatFile inspects a remote path quickly (preferring shared SSH, falling back to `colab exec`).
func (s *Service) StatFile(ctx context.Context, session, remotePath string) (FileStat, error) {
	ref, err := s.requireLocalSessionRef(session)
	if err != nil {
		return FileStat{}, err
	}
	target := NormalizeRemotePath(remotePath)
	base := path.Base(target)

	if s.sshExec != nil && s.store != nil && s.store.InspectSSHKeys().Ready {
		cmd := fmt.Sprintf("if [ ! -e %s ]; then echo 'MISSING'; elif [ -d %s ]; then echo 'DIR|0'; else stat -L -c 'FILE|%%s' -- %s; fi",
			shellQuoteSingle(target), shellQuoteSingle(target), shellQuoteSingle(target))
		if out, _, err := s.sshExec.Exec(ctx, ref.StorageKey(), cmd, nil); err == nil {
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
	ref, err := s.requireLocalSessionRef(session)
	if err != nil {
		return "", 0, nil, nil, err
	}
	target := NormalizeRemotePath(remotePath)
	base := path.Base(target)
	if base == "" || base == "/" || base == "." {
		base = "download.bin"
	}

	if s.sshExec != nil {
		size, rc, release, err := s.sshExec.OpenReadStream(ctx, ref.StorageKey(), target)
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
	if _, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, "download", "-s", ref.SessionName, target, localPath); err != nil {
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

var colabZipDownloadSeq atomic.Uint64

// OpenDownloadZipStream packs a remote file or directory into a temporary .zip archive
// and returns a streaming reader whose cleanup removes the temporary remote archive.
func (s *Service) OpenDownloadZipStream(ctx context.Context, session, remotePath string) (string, int64, io.ReadCloser, func(), error) {
	if _, err := s.requireLocalSessionRef(session); err != nil {
		return "", 0, nil, nil, err
	}
	target := NormalizeRemotePath(remotePath)
	if isProtectedPath(target) {
		return "", 0, nil, nil, fmt.Errorf("禁止直接打包下载受保护目录 %q", target)
	}
	base := path.Base(strings.TrimRight(target, "/"))
	if base == "" || base == "/" || base == "." {
		base = "archive"
	}
	zipName := base
	if !strings.HasSuffix(strings.ToLower(zipName), ".zip") {
		zipName += ".zip"
	}
	seq := colabZipDownloadSeq.Add(1)
	tmpRemoteZip := fmt.Sprintf("/tmp/jasna_dl_%d_%d.zip", time.Now().UnixNano(), seq)
	if _, err := s.CompressPaths(ctx, session, []string{target}, tmpRemoteZip); err != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = s.DeletePaths(cleanCtx, session, []string{tmpRemoteZip})
		cancel()
		return "", 0, nil, nil, err
	}
	_, size, rc, release, err := s.OpenDownloadStream(ctx, session, tmpRemoteZip)
	if err != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = s.DeletePaths(cleanCtx, session, []string{tmpRemoteZip})
		cancel()
		return "", 0, nil, nil, err
	}
	var once sync.Once
	cleanupFn := func() {
		once.Do(func() {
			if release != nil {
				release()
			}
			cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_, _ = s.DeletePaths(cleanCtx, session, []string{tmpRemoteZip})
			cancel()
		})
	}
	return zipName, size, rc, cleanupFn, nil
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

// RemoveFile removes a remote file or directory, preferring SSH-first deletion when available.
func (s *Service) RemoveFile(ctx context.Context, session, remotePath string) error {
	ref, err := s.requireLocalSessionRef(session)
	if err != nil {
		return err
	}
	target := NormalizeRemotePath(remotePath)
	if isProtectedPath(target) {
		return fmt.Errorf("禁止删除受保护的系统目录或根目录 %q", target)
	}
	if s.sshExec != nil {
		_, delErr := s.DeletePaths(ctx, session, []string{target})
		return delErr
	}
	_, err = s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, "rm", "-s", ref.SessionName, target)
	if err == nil {
		return nil
	}
	// If `colab rm` failed (e.g., directory not empty), use safe Python deletion.
	if _, delErr := s.DeletePaths(ctx, session, []string{target}); delErr == nil {
		return nil
	}
	return err
}

func (s *Service) requireLocalSessionRef(session string) (SessionRef, error) {
	ref, err := s.parseRef(session)
	if err != nil {
		return SessionRef{}, err
	}
	if s.store != nil && !HasLocalSession(s.resolveSessionFilePath(ref.AccountID), ref.SessionName) {
		return SessionRef{}, fmt.Errorf("设备 %q 不存在或已离线，请先确认设备在线", ref.StorageKey())
	}
	return ref, nil
}

func isProtectedPath(p string) bool {
	norm := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
	switch norm {
	case "/", ".", "/content", "/root", "/home", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/var", "/proc", "/sys", "/dev":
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

func parseFileOpPythonOutput(stdout string) (map[string]any, error, bool) {
	const sentinel = "__COLAB_WEB_FOP__"
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, sentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(sentinel):])
			var out map[string]any
			if jsonErr := json.Unmarshal([]byte(raw), &out); jsonErr == nil {
				if okVal, _ := out["ok"].(bool); !okVal {
					errMsg, _ := out["error"].(string)
					if errMsg == "" {
						errMsg = "远端文件操作失败"
					}
					return out, errors.New(errMsg), true
				}
				return out, nil, true
			}
		}
	}
	return nil, nil, false
}

func (s *Service) runFileOpPython(ctx context.Context, session, pyScript string, timeoutSec int) (map[string]any, error) {
	ref, err := s.requireLocalSessionRef(session)
	if err != nil {
		return nil, err
	}
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if s.sshExec != nil {
		sshCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		stdout, _, _ := s.sshExec.Exec(sshCtx, ref.StorageKey(), "python3 -", strings.NewReader(pyScript))
		cancel()
		if out, opErr, parsed := parseFileOpPythonOutput(stdout); parsed {
			return out, opErr
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	hold := time.Duration(timeoutSec) * time.Second
	if hold > 30*time.Second {
		hold = 30 * time.Second
	}
	s.YieldKernelBridge(ctx, ref.StorageKey(), hold)
	res, err := s.runner.Run(
		ctx,
		RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(pyScript)},
		"exec", "-s", ref.SessionName, "--timeout", fmt.Sprintf("%d", timeoutSec),
	)
	if err != nil {
		return nil, err
	}
	if out, opErr, parsed := parseFileOpPythonOutput(res.Stdout); parsed {
		return out, opErr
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

	out, err := s.runFileOpPython(ctx, session, py, 300)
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

	out, err := s.runFileOpPython(ctx, session, py, 600)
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

	out, err := s.runFileOpPython(ctx, session, py, 120)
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

	out, err := s.runFileOpPython(ctx, session, py, 600)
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

	out, err := s.runFileOpPython(ctx, session, py, 600)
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

	_, err := s.runFileOpPython(ctx, session, py, 30)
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

// MakeDir creates a directory on the remote VM using Python os.makedirs (SSH-first, exec fallback).
func (s *Service) MakeDir(ctx context.Context, session, remotePath string) error {
	target := NormalizeRemotePath(remotePath)
	reqJSON, _ := json.Marshal(target)
	py := fmt.Sprintf(`import json, os
_target = json.loads(%q)
try:
    os.makedirs(_target, exist_ok=True)
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": True, "path": _target}))
except Exception as _e:
    print("__COLAB_WEB_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))
	_, err := s.runFileOpPython(ctx, session, py, 30)
	return err
}

// ListInstalledPackages queries `pip list --format=json` inside the remote VM.
func (s *Service) ListInstalledPackages(ctx context.Context, session string) ([]PackageInfo, error) {
	ref, err := s.parseRef(session)
	if err != nil {
		return nil, err
	}
	s.YieldKernelBridge(ctx, ref.StorageKey(), 15*time.Second)
	const sentinel = "__COLAB_WEB_PIP__"
	code := fmt.Sprintf(`import subprocess, sys, json
_p = subprocess.run([sys.executable, "-m", "pip", "list", "--format=json"], capture_output=True, text=True)
print(%q + (_p.stdout.strip() or "[]"))
`, sentinel)
	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(code)}, "exec", "-s", ref.SessionName, "--timeout", "30")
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
	ref, err := s.parseRef(session)
	if err != nil {
		return nil, "", err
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

	filename := fmt.Sprintf("%s.%s", ref.SessionName, ext)
	outPath := filepath.Join(tmpDir, filename)

	args := []string{"log", "-s", ref.SessionName, "-o", outPath}
	if lines > 0 {
		args = append(args, "-n", fmt.Sprintf("%d", lines))
	}
	if strings.TrimSpace(eventType) != "" {
		args = append(args, "-t", strings.TrimSpace(eventType))
	}
	if _, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID}, args...); err != nil {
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
	ref, err := s.parseRef(session)
	if err != nil {
		return false, "", err
	}
	s.YieldKernelBridge(ctx, ref.StorageKey(), 15*time.Second)
	p := NormalizeRemotePath(mountPath)
	if p == "/content" {
		p = "/content/drive"
	}
	code := fmt.Sprintf("import os; print('MOUNTED' if os.path.ismount(%q) or os.path.exists(os.path.join(%q, 'MyDrive')) else 'UNMOUNTED')\n", p, p)
	res, err := s.runner.Run(ctx, RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(code)}, "exec", "-s", ref.SessionName, "--timeout", "15")
	if err != nil {
		return false, p, err
	}
	return strings.Contains(res.Stdout, "MOUNTED"), p, nil
}
