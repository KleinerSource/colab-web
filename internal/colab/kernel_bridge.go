package colab

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/config"
)

// KernelBridgeScriptName is the filename passed to `colab exec -f` when keeping
// a Colab Jupyter kernel busy while real `cw_*` tmux tasks are active.
const KernelBridgeScriptName = "jasna_task_bridge.py"

const kernelBridgePythonSource = `import subprocess
import sys
import time

IDLE_SHELLS = {"", "sh", "bash", "dash", "zsh", "ash", "fish", "tmux"}


def list_active_cw_sessions():
    try:
        proc = subprocess.run(
            ["tmux", "list-panes", "-a", "-F", "#{session_name}\t#{pane_current_command}"],
            capture_output=True,
            text=True,
            timeout=5,
        )
    except Exception:
        return []
    if proc.returncode != 0:
        return []
    active = []
    seen = set()
    for raw in proc.stdout.splitlines():
        line = raw.strip()
        if not line or "\t" not in line:
            continue
        sess, cmd = line.split("\t", 1)
        sess = sess.strip()
        cmd = cmd.strip().lower()
        if not sess.startswith("cw_") or cmd in IDLE_SHELLS:
            continue
        if sess not in seen:
            seen.add(sess)
            active.append(sess)
    return active


def main():
    misses = 0
    announced = False
    last_heartbeat = 0.0
    try:
        while True:
            active = list_active_cw_sessions()
            now = time.monotonic()
            if active:
                misses = 0
                if not announced:
                    print(f"[jasna-bridge] attached active={','.join(active)}", flush=True)
                    announced = True
                    last_heartbeat = now
                elif now - last_heartbeat >= 30.0:
                    print(f"[jasna-bridge] active={','.join(active)}", flush=True)
                    last_heartbeat = now
            else:
                misses += 1
                if not announced and misses == 1:
                    print("[jasna-bridge] waiting for cw_* task", flush=True)
                if misses >= 3:
                    print("[jasna-bridge] no active cw_* tasks, exiting", flush=True)
                    return
            time.sleep(3.0)
    except KeyboardInterrupt:
        print("[jasna-bridge] yielded", flush=True)
        return


if __name__ == "__main__":
    main()
`

var kernelBridgeScriptMu sync.Mutex

func ensureKernelBridgeScriptFile() (string, error) {
	kernelBridgeScriptMu.Lock()
	defer kernelBridgeScriptMu.Unlock()

	dir := filepath.Join(os.TempDir(), "jasna-studio-bridge")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(dir, KernelBridgeScriptName)
	want := []byte(kernelBridgePythonSource)
	if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, want) {
		return target, nil
	}

	tmp, err := os.CreateTemp(dir, ".bridge-*.py")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(want); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(target)
		if err2 := os.Rename(tmpPath, target); err2 != nil {
			return "", err2
		}
	}
	cleanup = false
	return target, nil
}

type bridgeEntry struct {
	running         bool
	cancel          context.CancelFunc
	done            chan struct{}
	yieldUntil      time.Time
	backoff         time.Duration
	nextRetryAt     time.Time
	retryTimer      *time.Timer
	reconciling     bool
	reconcileQueued bool
}

type kernelTaskBridge struct {
	svc *Service

	mu                sync.Mutex
	enabled           bool
	stopped           bool
	hasBackgroundTask func(sessionKey string) bool
	hasDirectKernelOp func(sessionKey string) bool
	entries           map[string]*bridgeEntry
	wg                sync.WaitGroup
}

func newKernelTaskBridge(svc *Service, enabled bool) *kernelTaskBridge {
	return &kernelTaskBridge{
		svc:     svc,
		enabled: enabled,
		entries: make(map[string]*bridgeEntry),
	}
}

func (b *kernelTaskBridge) setEnabled(enabled bool) {
	b.mu.Lock()
	b.enabled = enabled
	b.mu.Unlock()
}

func (b *kernelTaskBridge) setCallbacks(hasBackgroundTask, hasDirectKernelOp func(sessionKey string) bool) {
	b.mu.Lock()
	b.hasBackgroundTask = hasBackgroundTask
	b.hasDirectKernelOp = hasDirectKernelOp
	b.mu.Unlock()
}

func (b *kernelTaskBridge) entryLocked(key string) *bridgeEntry {
	ent, ok := b.entries[key]
	if !ok {
		ent = &bridgeEntry{}
		b.entries[key] = ent
	}
	return ent
}

func isColabBridgeTarget(rawSession string) bool {
	trimmed := strings.TrimSpace(rawSession)
	if trimmed == "" || trimmed == config.LocalNodeKey {
		return false
	}
	low := strings.ToLower(trimmed)
	if strings.HasPrefix(low, "ssh::") || strings.HasPrefix(low, "local::") {
		return false
	}
	if _, _, isOrphan := ParseOrphanSessionKey(trimmed); isOrphan {
		return false
	}
	return true
}

func (b *kernelTaskBridge) canonicalColabKey(rawSession string) (SessionRef, string, bool) {
	if !isColabBridgeTarget(rawSession) {
		return SessionRef{}, "", false
	}
	ref, err := b.svc.parseRef(rawSession)
	if err != nil || strings.TrimSpace(ref.SessionName) == "" {
		return SessionRef{}, "", false
	}
	return ref, ref.StorageKey(), true
}

func (b *kernelTaskBridge) syncSession(rawSession string) {
	_, key, ok := b.canonicalColabKey(rawSession)
	if !ok {
		return
	}
	b.mu.Lock()
	if !b.enabled || b.stopped {
		b.mu.Unlock()
		return
	}
	b.wg.Add(1)
	b.mu.Unlock()

	go func() {
		defer b.wg.Done()
		b.reconcileSession(key)
	}()
}

func (b *kernelTaskBridge) syncAll() {
	b.mu.Lock()
	if !b.enabled || b.stopped {
		b.mu.Unlock()
		return
	}
	tracked := make(map[string]struct{}, len(b.entries))
	for k := range b.entries {
		tracked[k] = struct{}{}
	}
	b.mu.Unlock()

	if cached, ok := b.svc.CachedSessions(); ok {
		for _, sess := range cached {
			if sess.IsOrphan || (sess.Provider != "" && sess.Provider != "colab") {
				continue
			}
			k := strings.TrimSpace(sess.Key)
			if k == "" && sess.Name != "" {
				k = FormatSessionRef(sess.AccountID, sess.Name)
			}
			if k != "" {
				tracked[k] = struct{}{}
			}
		}
	}

	for key := range tracked {
		b.syncSession(key)
	}
}

func (b *kernelTaskBridge) stopAndWait(ctx context.Context, key string, sendInterrupt bool, waitTimeout time.Duration) {
	b.mu.Lock()
	ent, ok := b.entries[key]
	if !ok || !ent.running {
		b.mu.Unlock()
		return
	}
	cancel := ent.cancel
	done := ent.done
	b.mu.Unlock()

	if sendInterrupt {
		if ref, err := b.svc.parseRef(key); err == nil {
			acc := b.svc.resolveAccount(ref.AccountID)
			if proxyURL, token, hasProxy := GetLocalSessionProxy(b.svc.resolveSessionFilePath(acc.ID), ref.SessionName); hasProxy {
				var kernelID string
				if localMap, err := loadLocalSessions(b.svc.resolveSessionFilePath(acc.ID)); err == nil {
					if loc, exists := localMap[ref.SessionName]; exists {
						kernelID = loc.KernelID
					}
				}
				intCtx, intCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				_ = b.svc.interruptRuntimeKernel(intCtx, acc, proxyURL, token, kernelID)
				intCancel()
			}
		}
	}

	if cancel != nil {
		cancel()
	}

	if done == nil || waitTimeout <= 0 {
		return
	}
	timer := time.NewTimer(waitTimeout)
	defer timer.Stop()
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (b *kernelTaskBridge) clearYield(rawSession string) {
	_, key, ok := b.canonicalColabKey(rawSession)
	if !ok {
		return
	}
	b.mu.Lock()
	if ent, exists := b.entries[key]; exists {
		ent.yieldUntil = time.Time{}
	}
	b.mu.Unlock()
}

func (b *kernelTaskBridge) yield(ctx context.Context, rawSession string, hold time.Duration, sendInterrupt bool) {
	ref, key, ok := b.canonicalColabKey(rawSession)
	if !ok {
		return
	}
	if hold <= 0 {
		hold = 20 * time.Second
	}

	b.mu.Lock()
	ent := b.entryLocked(key)
	until := time.Now().Add(hold)
	if until.After(ent.yieldUntil) {
		ent.yieldUntil = until
	}
	running := ent.running
	b.mu.Unlock()

	if running {
		b.stopAndWait(ctx, key, sendInterrupt, 2*time.Second)
		return
	}
	if sendInterrupt {
		b.interruptOrphanedBridgeIfBusy(ctx, ref)
	}
}

func (b *kernelTaskBridge) interruptOrphanedBridgeIfBusy(ctx context.Context, ref SessionRef) {
	acc := b.svc.resolveAccount(ref.AccountID)
	sessPath := b.svc.resolveSessionFilePath(acc.ID)
	localMap, err := loadLocalSessions(sessPath)
	if err != nil {
		return
	}
	loc, exists := localMap[ref.SessionName]
	if !exists || strings.TrimSpace(loc.URL) == "" || strings.TrimSpace(loc.Token) == "" {
		return
	}

	isBridge := isBridgeRunnerScriptLabel(loc.Running)
	if !isBridge {
		if lastExec := parseLastExecutionTuple(loc.LastExecution); lastExec != nil && isBridgeRunnerScriptLabel(lastExec.File) {
			isBridge = true
		}
	}
	if !isBridge {
		return
	}

	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	probeCtx, probeCancel := context.WithTimeout(baseCtx, 1500*time.Millisecond)
	probe := b.svc.probeKernelForAccount(probeCtx, acc, loc.URL, loc.Token)
	probeCancel()
	if !probe.OK || (probe.Status != ColabKernelStatusBusy && probe.Status != ColabKernelStatusStarting) {
		return
	}

	kernelID := strings.TrimSpace(probe.KernelID)
	if kernelID == "" {
		kernelID = strings.TrimSpace(loc.KernelID)
	}
	intCtx, intCancel := context.WithTimeout(baseCtx, 1500*time.Millisecond)
	_ = b.svc.interruptRuntimeKernel(intCtx, acc, loc.URL, loc.Token, kernelID)
	intCancel()
}

func (b *kernelTaskBridge) reconcileSession(rawKey string) {
	ref, key, ok := b.canonicalColabKey(rawKey)
	if !ok {
		return
	}

	b.mu.Lock()
	if !b.enabled || b.stopped {
		b.mu.Unlock()
		return
	}
	ent := b.entryLocked(key)
	if ent.reconciling {
		ent.reconcileQueued = true
		b.mu.Unlock()
		return
	}
	ent.reconciling = true
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		ent.reconciling = false
		requeue := ent.reconcileQueued && b.enabled && !b.stopped
		ent.reconcileQueued = false
		b.mu.Unlock()
		if requeue {
			b.syncSession(key)
		}
	}()

	acc := b.svc.resolveAccount(ref.AccountID)
	sessPath := b.svc.resolveSessionFilePath(acc.ID)
	hasLocal := HasLocalSession(sessPath, ref.SessionName)

	b.mu.Lock()
	enabled := b.enabled && !b.stopped
	hasTaskFn := b.hasBackgroundTask
	hasDirectFn := b.hasDirectKernelOp
	yieldUntil := ent.yieldUntil
	nextRetryAt := ent.nextRetryAt
	running := ent.running
	b.mu.Unlock()

	if !enabled || !hasLocal {
		if running {
			b.stopAndWait(context.Background(), key, false, 1500*time.Millisecond)
		}
		return
	}

	hasTask := hasTaskFn != nil && hasTaskFn(key)
	if !hasTask {
		b.mu.Lock()
		ent.backoff = 0
		ent.nextRetryAt = time.Time{}
		if ent.retryTimer != nil {
			ent.retryTimer.Stop()
			ent.retryTimer = nil
		}
		b.mu.Unlock()
		if running {
			b.stopAndWait(context.Background(), key, true, 1500*time.Millisecond)
		}
		return
	}

	now := time.Now()
	needYield := b.svc.activeDriveMountLabel(key) != "" ||
		(hasDirectFn != nil && hasDirectFn(key)) ||
		now.Before(yieldUntil)
	if needYield {
		if running {
			b.stopAndWait(context.Background(), key, true, 2*time.Second)
		}
		return
	}

	if running {
		return
	}

	if !nextRetryAt.IsZero() && now.Before(nextRetryAt) {
		return
	}

	// Avoid launching a competing `colab exec` if the remote kernel is already busy or starting externally.
	if proxyURL, token, hasProxy := GetLocalSessionProxy(sessPath, ref.SessionName); hasProxy {
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 3*time.Second)
		probe := b.svc.probeKernelForAccount(probeCtx, acc, proxyURL, token)
		probeCancel()
		if probe.OK && (probe.Status == ColabKernelStatusBusy || probe.Status == ColabKernelStatusStarting) {
			return
		}
	} else if cached, ok := b.svc.CachedSessions(); ok {
		for _, sess := range cached {
			if sess.Key == key && sess.ColabStatusSource == ColabStatusSourceRuntimeAPI &&
				(sess.ColabKernelStatus == ColabKernelStatusBusy || sess.ColabKernelStatus == ColabKernelStatusStarting) {
				return
			}
		}
	}

	scriptPath, err := ensureKernelBridgeScriptFile()
	if err != nil {
		return
	}

	runCtx, runCancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	b.mu.Lock()
	if !b.enabled || b.stopped || ent.running {
		b.mu.Unlock()
		runCancel()
		close(done)
		return
	}
	ent.running = true
	ent.cancel = runCancel
	ent.done = done
	if ent.retryTimer != nil {
		ent.retryTimer.Stop()
		ent.retryTimer = nil
	}
	b.mu.Unlock()

	b.wg.Add(1)
	go b.runBridgeExec(runCtx, runCancel, done, ref, key, ent, scriptPath)
}

func nextBridgeBackoff(prev time.Duration) time.Duration {
	switch {
	case prev <= 0:
		return 5 * time.Second
	case prev < 15*time.Second:
		return 15 * time.Second
	case prev < 30*time.Second:
		return 30 * time.Second
	default:
		return 60 * time.Second
	}
}

func (b *kernelTaskBridge) runBridgeExec(
	runCtx context.Context,
	runCancel context.CancelFunc,
	done chan struct{},
	ref SessionRef,
	key string,
	ent *bridgeEntry,
	scriptPath string,
) {
	defer b.wg.Done()
	defer close(done)
	defer runCancel()

	// Refresh status shortly after startup so UI reflects `Colab 内核: BUSY` promptly.
	refreshTimer := time.AfterFunc(3*time.Second, func() {
		if runCtx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = b.svc.ListSessionsForAccount(ctx, ref.AccountID, true)
		cancel()
		b.svc.EmitSessionsSnapshot()
	})

	_, runErr := b.svc.runner.RunStream(
		runCtx,
		RunOptions{AccountID: ref.AccountID},
		nil,
		"exec", "-s", ref.SessionName, "--timeout", "0", "-f", scriptPath,
	)
	refreshTimer.Stop()

	cancelled := runCtx.Err() != nil
	b.mu.Lock()
	ent.running = false
	ent.cancel = nil
	ent.done = nil

	var scheduleRetryIn time.Duration
	if cancelled || runErr == nil {
		ent.backoff = 0
		ent.nextRetryAt = time.Time{}
	} else {
		ent.backoff = nextBridgeBackoff(ent.backoff)
		ent.nextRetryAt = time.Now().Add(ent.backoff)
		scheduleRetryIn = ent.backoff
	}

	stillEnabled := b.enabled && !b.stopped
	hasTaskFn := b.hasBackgroundTask
	b.mu.Unlock()

	if stillEnabled && scheduleRetryIn > 0 && hasTaskFn != nil && hasTaskFn(key) {
		b.mu.Lock()
		if b.enabled && !b.stopped && !ent.running {
			if ent.retryTimer != nil {
				ent.retryTimer.Stop()
			}
			ent.retryTimer = time.AfterFunc(scheduleRetryIn, func() {
				b.syncSession(key)
			})
		}
		b.mu.Unlock()
	}

	if stillEnabled {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = b.svc.ListSessionsForAccount(ctx, ref.AccountID, true)
			cancel()
			b.svc.EmitSessionsSnapshot()
		}()
	}
}

func (b *kernelTaskBridge) shutdown() {
	b.mu.Lock()
	b.stopped = true
	cancels := make([]context.CancelFunc, 0, len(b.entries))
	for _, ent := range b.entries {
		if ent.retryTimer != nil {
			ent.retryTimer.Stop()
			ent.retryTimer = nil
		}
		if ent.running && ent.cancel != nil {
			cancels = append(cancels, ent.cancel)
		}
	}
	b.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	b.wg.Wait()
}

// SetKernelBridgeEnabled toggles background kernel task bridging (enabled automatically for real ExecRunner).
func (s *Service) SetKernelBridgeEnabled(enabled bool) {
	if s != nil && s.bridge != nil {
		s.bridge.setEnabled(enabled)
	}
}

// SetKernelBridgeCallbacks configures callbacks distinguishing real background tasks (e.g. Jasna/downloads)
// from direct Jupyter kernel operations (e.g. workbench exec / pip install).
func (s *Service) SetKernelBridgeCallbacks(hasBackgroundTask, hasDirectKernelOp func(sessionKey string) bool) {
	if s != nil && s.bridge != nil {
		s.bridge.setCallbacks(hasBackgroundTask, hasDirectKernelOp)
	}
}

// SyncKernelBridge asynchronously reconciles the Jupyter kernel bridge for rawSession.
func (s *Service) SyncKernelBridge(rawSession string) {
	if s != nil && s.bridge != nil {
		s.bridge.syncSession(rawSession)
	}
}

// SyncAllKernelBridges asynchronously reconciles kernel bridges across all tracked/online Colab sessions.
func (s *Service) SyncAllKernelBridges() {
	if s != nil && s.bridge != nil {
		s.bridge.syncAll()
	}
}

// YieldKernelBridge temporarily pauses any active kernel task bridge for rawSession so direct
// kernel operations (exec, install, drivemount, restart, stop) can run without queueing behind it.
func (s *Service) YieldKernelBridge(ctx context.Context, rawSession string, hold time.Duration) {
	if s != nil && s.bridge != nil {
		s.bridge.yield(ctx, rawSession, hold, true)
	}
}

func (s *Service) yieldKernelBridgeNoInterrupt(ctx context.Context, rawSession string, hold time.Duration) {
	if s != nil && s.bridge != nil {
		s.bridge.yield(ctx, rawSession, hold, false)
	}
}

func isBridgeRunnerScriptLabel(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return low != "" && strings.Contains(low, strings.ToLower(KernelBridgeScriptName))
}
