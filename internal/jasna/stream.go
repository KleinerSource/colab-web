package jasna

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/workerbin"
)

const (
	defaultHubIdleGrace            = 15 * time.Second
	defaultWatchActiveMs           = 1000
	defaultWatchIdleMs             = 3000
	defaultUnrestrictedWatchIdleMs = 2000
	defaultLogsWatchMs             = 500
	defaultFallbackActiveMs        = 1500
	defaultFallbackExecMs          = 2500
	defaultFallbackIdleMs          = 6000
	defaultFallbackLogsMs          = 1500
	maxScannerLineBytes            = 8 * 1024 * 1024
)

func isUnrestrictedNodeKey(session string) bool {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return false
	}
	return nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH
}

// StreamModeInfo describes the active transport powering a Jasna real-time SSE stream.
type StreamModeInfo struct {
	Transport  string `json:"transport"`   // "ssh-stream" | "poll-fallback" | "ssh-paused"
	IntervalMs int    `json:"interval_ms"`
	Reason     string `json:"reason,omitempty"`
}

// SessionStreamEvent represents a single event emitted on GET /api/sessions/{name}/jasna/stream.
type SessionStreamEvent struct {
	Type      string                `json:"type"` // "overview" | "downloads" | "mode" | "error"
	Overview  *DeviceOverview       `json:"overview,omitempty"`
	Downloads []DownloadBatchStatus `json:"downloads,omitempty"`
	Mode      *StreamModeInfo       `json:"mode,omitempty"`
	Error     string                `json:"error,omitempty"`
}

// SessionSubscription is a handle to a subscribed session stream. Call Unsub when finished.
type SessionSubscription struct {
	Events <-chan SessionStreamEvent
	Unsub  func()
}

// LogStreamEvent represents a single event emitted on task/download log SSE streams.
type LogStreamEvent struct {
	Type         string                `json:"type"` // "logs" | "done" | "error"
	TaskLogs     *TaskLogsResponse     `json:"task_logs,omitempty"`
	DownloadLogs *DownloadLogsResponse `json:"download_logs,omitempty"`
	Error        string                `json:"error,omitempty"`
}

type workerNDJSONFrame struct {
	Type string          `json:"type"`
	TS   int64           `json:"ts"`
	Data json.RawMessage `json:"data"`
}

type sessionStreamHub struct {
	mgr        *Manager
	session    string
	idleGrace  time.Duration
	persistent bool

	mu                 sync.Mutex
	subs               map[chan SessionStreamEvent]struct{}
	stopped            bool
	streamingActive    bool
	receivedDownloads  bool
	idleTimer          *time.Timer
	lastMode           *StreamModeInfo
	lastAutoUpgrade    time.Time
	autoUpgradeRunning bool
	streamCancel       context.CancelFunc
	pumpCancel         context.CancelFunc

	wakeCh chan struct{}
	doneCh chan struct{}
}

func newSessionStreamHub(mgr *Manager, session string, persistent bool) *sessionStreamHub {
	grace := defaultHubIdleGrace
	if mgr != nil && mgr.idleGraceOverride > 0 {
		grace = mgr.idleGraceOverride
	}
	ctx, cancel := context.WithCancel(mgr.bgCtx)
	h := &sessionStreamHub{
		mgr:        mgr,
		session:    session,
		idleGrace:  grace,
		persistent: persistent,
		subs:       make(map[chan SessionStreamEvent]struct{}),
		pumpCancel: cancel,
		wakeCh:     make(chan struct{}, 1),
		doneCh:     make(chan struct{}),
	}
	mgr.bgWG.Add(1)
	go func() {
		defer mgr.bgWG.Done()
		defer close(h.doneCh)
		h.pump(ctx)
	}()
	return h
}

func (h *sessionStreamHub) isStreamingHealthy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.stopped && h.streamingActive
}

func (h *sessionStreamHub) setStreamingActive(active bool) {
	h.mu.Lock()
	h.streamingActive = active
	h.mu.Unlock()
}

func (h *sessionStreamHub) markReceivedDownloads() {
	h.mu.Lock()
	h.receivedDownloads = true
	h.mu.Unlock()
}

func (h *sessionStreamHub) hasReceivedDownloads() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.receivedDownloads
}

func (h *sessionStreamHub) hasSubscribers() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs) > 0
}

func (h *sessionStreamHub) stop() {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return
	}
	h.stopped = true
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	cancel := h.pumpCancel
	sCancel := h.streamCancel
	h.mu.Unlock()

	if sCancel != nil {
		sCancel()
	}
	if cancel != nil {
		cancel()
	}
	h.nudge()
}

func (h *sessionStreamHub) interruptStream() {
	h.mu.Lock()
	sCancel := h.streamCancel
	h.mu.Unlock()
	if sCancel != nil {
		sCancel()
	}
	h.nudge()
}

func (h *sessionStreamHub) nudge() {
	select {
	case h.wakeCh <- struct{}{}:
	default:
	}
}

func (h *sessionStreamHub) maybeTriggerAutoWorkerUpgrade() {
	h.mu.Lock()
	if h.stopped || h.autoUpgradeRunning || time.Since(h.lastAutoUpgrade) < 15*time.Second {
		h.mu.Unlock()
		return
	}
	h.autoUpgradeRunning = true
	h.lastAutoUpgrade = time.Now()
	h.mu.Unlock()

	h.mgr.bgWG.Add(1)
	go func() {
		defer h.mgr.bgWG.Done()
		defer func() {
			h.mu.Lock()
			h.autoUpgradeRunning = false
			h.mu.Unlock()
		}()

		upCtx, cancel := context.WithTimeout(h.mgr.bgCtx, 45*time.Second)
		defer cancel()
		policy := workerEnsureAuto
		if h.mgr.isWorkerUpgradeMandatory(h.session) {
			policy = workerEnsureMandatory
		}
		if err := h.mgr.ensureWorkerWithPolicy(upCtx, h.session, policy); err != nil {
			return
		}
		h.mgr.mu.Lock()
		readyNow := h.mgr.workerReady[h.session] == workerbin.SHA256()
		pendingLeft := h.mgr.workerUpgradePending[h.session]
		h.mgr.mu.Unlock()
		if readyNow && pendingLeft == "" {
			h.interruptStream()
		}
	}()
}

func (h *sessionStreamHub) isStopped() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopped
}

func (h *sessionStreamHub) addSubscriber(initial []SessionStreamEvent) (<-chan SessionStreamEvent, func(), bool) {
	ch := make(chan SessionStreamEvent, 16)
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return nil, nil, false
	}
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	h.subs[ch] = struct{}{}
	mode := h.lastMode
	h.mu.Unlock()

	for _, evt := range initial {
		enqueueLatest(ch, evt)
	}
	if mode != nil {
		cp := *mode
		enqueueLatest(ch, SessionStreamEvent{Type: "mode", Mode: &cp})
	}

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.removeSubscriber(ch)
		})
	}
	return ch, unsub, true
}

func (h *sessionStreamHub) removeSubscriber(ch chan SessionStreamEvent) {
	h.mu.Lock()
	delete(h.subs, ch)
	empty := !h.persistent && len(h.subs) == 0 && !h.stopped
	if empty && h.idleTimer == nil {
		grace := h.idleGrace
		h.idleTimer = time.AfterFunc(grace, func() {
			h.closeIfIdle()
		})
	}
	h.mu.Unlock()
}

func (h *sessionStreamHub) closeIfIdle() {
	h.mu.Lock()
	if h.stopped || len(h.subs) > 0 {
		h.mu.Unlock()
		return
	}
	h.stopped = true
	h.idleTimer = nil
	cancel := h.pumpCancel
	sCancel := h.streamCancel
	h.mu.Unlock()

	h.mgr.mu.Lock()
	if cur, ok := h.mgr.streamHubs[h.session]; ok && cur == h {
		delete(h.mgr.streamHubs, h.session)
	}
	h.mgr.mu.Unlock()

	if sCancel != nil {
		sCancel()
	}
	if cancel != nil {
		cancel()
	}
}

func enqueueLatest(ch chan SessionStreamEvent, evt SessionStreamEvent) {
	select {
	case ch <- evt:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- evt:
	default:
	}
}

func (h *sessionStreamHub) broadcast(evt SessionStreamEvent) {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return
	}
	if evt.Type == "mode" && evt.Mode != nil {
		cp := *evt.Mode
		h.lastMode = &cp
	}
	targets := make([]chan SessionStreamEvent, 0, len(h.subs))
	for ch := range h.subs {
		targets = append(targets, ch)
	}
	h.mu.Unlock()

	for _, ch := range targets {
		enqueueLatest(ch, evt)
	}
}

func (m *Manager) canStreamSSHFor(session string) bool {
	if m.openStreamFn != nil {
		return true
	}
	return m.isTransportReadyForSession(session)
}

func (m *Manager) openWorkerBinaryStream(ctx context.Context, session, binPath string, args []string) (*sshpool.CommandStream, error) {
	if m.openStreamFn != nil {
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(binPath))
		for _, a := range args {
			quoted = append(quoted, shellQuote(a))
		}
		return m.openStreamFn(ctx, session, strings.Join(quoted, " "))
	}
	if m.transport != nil {
		return m.transport.OpenBinaryStream(ctx, session, binPath, args)
	}
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, shellQuote(binPath))
	for _, a := range args {
		quoted = append(quoted, shellQuote(a))
	}
	if m.sshPool == nil {
		return nil, errors.New("SSH pool not configured")
	}
	return m.sshPool.OpenCommandStream(ctx, session, strings.Join(quoted, " "))
}

func (m *Manager) isSSHWatchPaused(session string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sshWatchPaused[session]
}

// OnSSHDisconnected pauses the SSH watch stream for Colab sessions so manually released 1/1 SSH slots
// (e.g. for local VS Code) are never immediately reclaimed by background auto-reconnect.
func (m *Manager) OnSSHDisconnected(session string) {
	if session == "" || !isColabNodeKey(session) {
		return
	}
	m.mu.Lock()
	if m.sshWatchPaused == nil {
		m.sshWatchPaused = make(map[string]bool)
	}
	m.sshWatchPaused[session] = true
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		hub.broadcast(SessionStreamEvent{
			Type: "mode",
			Mode: &StreamModeInfo{
				Transport:  "ssh-paused",
				IntervalMs: 0,
				Reason:     "已释放共享 SSH 管道，点击「刷新状态」恢复实时流",
			},
		})
		hub.interruptStream()
	}
}

// ResumeSSHWatch clears the manual SSH pause flag for session and wakes any active stream hub.
func (m *Manager) ResumeSSHWatch(session string) {
	if session == "" {
		return
	}
	m.mu.Lock()
	delete(m.sshWatchPaused, session)
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		hub.nudge()
	}
}

// SubscribeSession subscribes to real-time overview, download batch, and transport mode updates for session.
func (m *Manager) SubscribeSession(ctx context.Context, session string) (*SessionSubscription, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}

	for {
		m.mu.Lock()
		if m.stopped {
			m.mu.Unlock()
			return nil, errors.New("Jasna 服务已停止")
		}
		var initial []SessionStreamEvent
		if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
			initial = append(initial, SessionStreamEvent{
				Type:     "overview",
				Overview: cloneOverview(ce.data),
			})
		}
		if de, ok := m.downloadsCache[session]; ok && de.data != nil {
			initial = append(initial, SessionStreamEvent{
				Type:      "downloads",
				Downloads: cloneDownloadBatches(de.data),
			})
		}

		hub := m.streamHubs[session]
		if hub == nil {
			hub = newSessionStreamHub(m, session, isUnrestrictedNodeKey(session))
			m.streamHubs[session] = hub
		}
		m.mu.Unlock()

		ch, unsub, ok := hub.addSubscriber(initial)
		if !ok {
			// Race with idle close -> create a fresh hub on next iteration.
			m.mu.Lock()
			if cur, exists := m.streamHubs[session]; exists && cur == hub {
				delete(m.streamHubs, session)
			}
			m.mu.Unlock()
			continue
		}

		stopCtx, stopCancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-ctx.Done():
				unsub()
			case <-stopCtx.Done():
			}
		}()

		return &SessionSubscription{
			Events: ch,
			Unsub: func() {
				stopCancel()
				unsub()
			},
		}, nil
	}
}

func (h *sessionStreamHub) pump(ctx context.Context) {
	legacyUnsupported := false
	backoff := time.Second

	for {
		if ctx.Err() != nil || h.isStopped() {
			return
		}
		if err := h.mgr.requireOnlineSession(h.session); err != nil {
			h.broadcast(SessionStreamEvent{Type: "error", Error: err.Error()})
			return
		}

		if h.mgr.isSSHWatchPaused(h.session) {
			h.broadcast(SessionStreamEvent{
				Type: "mode",
				Mode: &StreamModeInfo{
					Transport:  "ssh-paused",
					IntervalMs: 0,
					Reason:     "已释放共享 SSH 管道，点击「刷新状态」恢复实时流",
				},
			})
			select {
			case <-ctx.Done():
				return
			case <-h.wakeCh:
				continue
			}
		}

		// Re-check whether deferred worker upgrade completed since last watch check.
		if legacyUnsupported {
			h.mgr.mu.Lock()
			ready := h.mgr.workerReady[h.session] == workerbin.SHA256()
			h.mgr.mu.Unlock()
			if ready {
				legacyUnsupported = false
			}
		}

		if !h.mgr.canStreamSSHFor(h.session) {
			h.runPollFallback(ctx, "未配置 SSH 密钥，已启用高频兼容实时推送", true)
			backoff = time.Second
			continue
		}
		if legacyUnsupported {
			h.runPollFallback(ctx, "远端 Worker 暂未升级（任务运行保护中），已切换兼容实时推送", false)
			backoff = time.Second
			continue
		}

		reason, isLegacy, okOnce := h.runSSHWatchOnce(ctx)
		if h.isStopped() || ctx.Err() != nil {
			return
		}
		if h.mgr.isSSHWatchPaused(h.session) {
			backoff = time.Second
			continue
		}
		if isLegacy {
			legacyUnsupported = true
			continue
		}
		if okOnce {
			backoff = time.Second
		}

		// Brief fallback poll round after disconnect only when frontend subscribers are watching, then retry SSH stream with backoff.
		h.broadcast(SessionStreamEvent{
			Type: "mode",
			Mode: &StreamModeInfo{
				Transport:  "poll-fallback",
				IntervalMs: defaultFallbackActiveMs,
				Reason:     reason,
			},
		})
		if h.hasSubscribers() {
			h.pollAndBroadcastOnce(ctx)
		}

		maxBackoff := 8 * time.Second
		if h.persistent {
			maxBackoff = 30 * time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-h.wakeCh:
			timer.Stop()
			backoff = time.Second
		case <-timer.C:
			if backoff < maxBackoff {
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
			}
		}
	}
}

func (h *sessionStreamHub) runSSHWatchOnce(ctx context.Context) (failReason string, legacy bool, receivedFrame bool) {
	streamCtx, streamCancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.streamCancel = streamCancel
	h.mu.Unlock()
	defer func() {
		h.setStreamingActive(false)
		streamCancel()
		h.mu.Lock()
		h.streamCancel = nil
		h.mu.Unlock()
	}()

	// Skip remote SHA check when openStreamFn is mocked in tests without sshPool/transport.
	if h.mgr.openStreamFn == nil && (h.mgr.sshPool != nil || h.mgr.transport != nil) {
		if err := h.mgr.ensureWorker(streamCtx, h.session); err != nil {
			return err.Error(), false, false
		}
	}

	cfg := h.mgr.sessionJasnaConfig(h.session)
	jasnaRoot := strings.TrimRight(cfg.JasnaRoot, "/")
	if jasnaRoot == "" {
		jasnaRoot = "/root/jasna-pipeline"
	}
	workDir := h.mgr.sessionWorkDir(h.session)
	maxConc := effectiveMaxConcurrent(cfg)
	wp := h.mgr.workerPathForSession(h.session)

	idleMs := defaultWatchIdleMs
	if h.persistent {
		idleMs = defaultUnrestrictedWatchIdleMs
	}
	watchArgs := []string{
		"watch",
		"--jasna-root", jasnaRoot,
		"--work-dir", workDir,
		"--max-conc", fmt.Sprintf("%d", maxConc),
		"--active-ms", fmt.Sprintf("%d", defaultWatchActiveMs),
		"--idle-ms", fmt.Sprintf("%d", idleMs),
	}

	stream, err := h.mgr.openWorkerBinaryStream(streamCtx, h.session, wp, watchArgs)
	if err != nil {
		return err.Error(), false, false
	}
	defer stream.Close()

	h.broadcast(SessionStreamEvent{
		Type: "mode",
		Mode: &StreamModeInfo{
			Transport:  "ssh-stream",
			IntervalMs: defaultWatchActiveMs,
		},
	})

	scanner := bufio.NewScanner(stream.Stdout)
	scanner.Buffer(make([]byte, 64*1024), maxScannerLineBytes)
	for scanner.Scan() {
		if streamCtx.Err() != nil {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame workerNDJSONFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue
		}
		receivedFrame = true
		h.setStreamingActive(true)

		switch frame.Type {
		case "overview":
			var raw rawOverviewPayload
			if err := json.Unmarshal(frame.Data, &raw); err == nil {
				ov := h.mgr.hydrateRawOverview(streamCtx, h.session, raw)
				now := time.Now()
				dlRenewed := h.hasReceivedDownloads()
				h.mgr.mu.Lock()
				h.mgr.overviewCache[h.session] = overviewCacheEntry{
					data:      cloneOverview(ov),
					fetchedAt: now,
				}
				if dlRenewed {
					if de, ok := h.mgr.downloadsCache[h.session]; ok {
						de.fetchedAt = now
						h.mgr.downloadsCache[h.session] = de
					}
				}
				pendingUpgrade := h.mgr.workerUpgradePending[h.session] != ""
				mandatoryUpgrade := h.mgr.workerUpgradeMandatory[h.session]
				h.mgr.mu.Unlock()
				h.mgr.syncProbeCacheFromOverview(h.session, ov)
				h.mgr.maybeNotifyActivityChanged(h.session)
				if h.mgr.scheduler != nil {
					h.mgr.scheduler.SyncNodeOverview(h.session, ov)
				}
				h.broadcast(SessionStreamEvent{
					Type:     "overview",
					Overview: ov,
				})
				if pendingUpgrade &&
					(h.mgr.isAutoUpgradeWorkerEnabled() || mandatoryUpgrade) {
					h.maybeTriggerAutoWorkerUpgrade()
				}
			}
		case "downloads":
			var batches []DownloadBatchStatus
			if err := json.Unmarshal(frame.Data, &batches); err == nil {
				h.markReceivedDownloads()
				now := time.Now()
				for i := range batches {
					enrichDownloadTiming(&batches[i], now)
				}
				h.mgr.mu.Lock()
				h.mgr.downloadsCache[h.session] = downloadsCacheEntry{
					data:      cloneDownloadBatches(batches),
					fetchedAt: now,
				}
				h.mgr.mu.Unlock()
				h.mgr.maybeNotifyActivityChanged(h.session)
				h.mgr.checkAndNotifyDownloadTransitions(h.session, batches)
				h.broadcast(SessionStreamEvent{
					Type:      "downloads",
					Downloads: batches,
				})
			}
		}
	}

	scanErr := scanner.Err()
	waitErr := stream.Wait()
	stderrTxt := ""
	if stream.StderrSnapshot != nil {
		stderrTxt = stream.StderrSnapshot()
	}
	if strings.Contains(stderrTxt, "unknown subcommand") || (waitErr != nil && strings.Contains(waitErr.Error(), "unknown subcommand")) {
		h.mgr.markWorkerUpgradeMandatory(h.session, "实时状态流需要新版 Worker，将在满足升级条件后自动强制升级")
		return "legacy worker without watch", true, receivedFrame
	}
	if scanErr != nil && !errors.Is(scanErr, io.EOF) {
		return scanErr.Error(), false, receivedFrame
	}
	if waitErr != nil {
		if stderrTxt != "" {
			return strings.TrimSpace(stderrTxt), false, receivedFrame
		}
		return waitErr.Error(), false, receivedFrame
	}
	return "SSH 实时流已断开，正在重连", false, receivedFrame
}

func (h *sessionStreamHub) runPollFallback(ctx context.Context, reason string, exitWhenSSHReady bool) {
	activeMs := defaultFallbackActiveMs
	if !h.mgr.canStreamSSHFor(h.session) {
		activeMs = defaultFallbackExecMs
	}
	h.broadcast(SessionStreamEvent{
		Type: "mode",
		Mode: &StreamModeInfo{
			Transport:  "poll-fallback",
			IntervalMs: activeMs,
			Reason:     reason,
		},
	})

	var prevDlHash [32]byte
	hasSentDl := false
	rounds := 0

	for {
		if ctx.Err() != nil || h.isStopped() {
			return
		}
		if h.mgr.isSSHWatchPaused(h.session) {
			return
		}
		if exitWhenSSHReady && h.mgr.canStreamSSHFor(h.session) {
			return
		}
		if !exitWhenSSHReady {
			h.mgr.mu.Lock()
			upgraded := h.mgr.workerReady[h.session] == workerbin.SHA256()
			h.mgr.mu.Unlock()
			if upgraded && h.mgr.canStreamSSHFor(h.session) {
				return
			}
			// Periodically re-check worker readiness after ~18s in case an active task finished.
			if rounds > 0 && rounds%8 == 0 && h.mgr.canStreamSSHFor(h.session) {
				return
			}
		}
		rounds++

		ov, dls := h.pollAndBroadcastOnceWithData(ctx, &prevDlHash, &hasSentDl)
		active := false
		if ov != nil && (ov.ActiveTask != nil || ov.WaitingTaskCount > 0 || (ov.Deploy != nil && ov.Deploy.Stage == "deploying")) {
			active = true
		}
		for _, b := range dls {
			if b.Stage == "queued" || b.Stage == "downloading" {
				active = true
				break
			}
		}

		waitDur := time.Duration(defaultFallbackIdleMs) * time.Millisecond
		if active {
			waitDur = time.Duration(activeMs) * time.Millisecond
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-h.wakeCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (h *sessionStreamHub) pollAndBroadcastOnce(ctx context.Context) {
	var dummy [32]byte
	has := false
	h.pollAndBroadcastOnceWithData(ctx, &dummy, &has)
}

func (h *sessionStreamHub) pollAndBroadcastOnceWithData(ctx context.Context, prevDlHash *[32]byte, hasSentDl *bool) (*DeviceOverview, []DownloadBatchStatus) {
	pCtx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	var ov *DeviceOverview
	var ovErr error
	var dls []DownloadBatchStatus
	var dlErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		ov, ovErr = h.mgr.probeOverview(pCtx, h.session)
	}()
	go func() {
		defer wg.Done()
		dls, dlErr = h.mgr.probeDownloadBatches(pCtx, h.session)
	}()
	wg.Wait()

	if ovErr == nil && ov != nil {
		h.mgr.mu.Lock()
		h.mgr.overviewCache[h.session] = overviewCacheEntry{
			data:      cloneOverview(ov),
			fetchedAt: time.Now(),
		}
		h.mgr.mu.Unlock()
		if h.mgr.scheduler != nil {
			h.mgr.scheduler.SyncNodeOverview(h.session, ov)
		}
		h.broadcast(SessionStreamEvent{
			Type:     "overview",
			Overview: ov,
		})
	} else if ovErr != nil && ctx.Err() == nil {
		h.broadcast(SessionStreamEvent{
			Type:  "error",
			Error: ovErr.Error(),
		})
	}

	if dlErr == nil && dls != nil {
		h.mgr.mu.Lock()
		h.mgr.downloadsCache[h.session] = downloadsCacheEntry{
			data:      cloneDownloadBatches(dls),
			fetchedAt: time.Now(),
		}
		h.mgr.mu.Unlock()
		h.mgr.checkAndNotifyDownloadTransitions(h.session, dls)

		if b, err := json.Marshal(dls); err == nil {
			sum := sha256.Sum256(b)
			if !*hasSentDl || sum != *prevDlHash {
				*prevDlHash = sum
				*hasSentDl = true
				h.broadcast(SessionStreamEvent{
					Type:      "downloads",
					Downloads: dls,
				})
			}
		}
	}
	return ov, dls
}

// SubscribeTaskLogs streams real-time task/deploy logs over SSH `logs-watch`, falling back to server-side diff polling,
// and serves locally archived logs immediately for terminal tasks when the node is offline or already synced.
func (m *Manager) SubscribeTaskLogs(ctx context.Context, session, taskID string, tailLines int) (<-chan LogStreamEvent, error) {
	if !reTaskID.MatchString(taskID) {
		return nil, errors.New("无效的任务 ID")
	}
	tailLines = NormalizeLogTailLines(tailLines)

	if taskID != "deploy" {
		if onlineErr := m.requireOnlineSession(session); onlineErr != nil {
			if localRes, ok := m.loadLocalSessionTaskLogs(session, taskID, tailLines); ok {
				return staticTaskLogsStream(localRes), nil
			}
			return nil, onlineErr
		}
		if m.taskStore != nil && m.taskLogStore != nil && !m.isTaskActiveInOverview(session, taskID) {
			if ts, ok := m.taskStore.Get(session, taskID); ok && isTerminalStage(ts.Stage) && m.HasSyncedSessionTaskLog(session, taskID) {
				if localRes, ok := m.loadLocalSessionTaskLogs(session, taskID, tailLines); ok {
					return staticTaskLogsStream(localRes), nil
				}
			}
		}
	} else if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	return m.subscribeLogsCommon(ctx, session, "task", taskID, tailLines), nil
}

// SubscribeDownloadLogs streams real-time batch download logs over SSH `logs-watch`, falling back to server-side diff polling.
func (m *Manager) SubscribeDownloadLogs(ctx context.Context, session, batchID string, tailLines int) (<-chan LogStreamEvent, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reBatchID.MatchString(batchID) {
		return nil, errors.New("无效的下载批次 ID")
	}
	tailLines = NormalizeLogTailLines(tailLines)
	return m.subscribeLogsCommon(ctx, session, "download", batchID, tailLines), nil
}

func (m *Manager) subscribeLogsCommon(ctx context.Context, session, kind, id string, tailLines int) <-chan LogStreamEvent {
	out := make(chan LogStreamEvent, 16)
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		defer close(out)

		send := func(evt LogStreamEvent) bool {
			select {
			case out <- evt:
				return true
			case <-ctx.Done():
				return false
			}
		}

		// Use SSH/transport logs-watch if available and not manually paused.
		if m.canStreamSSHFor(session) && !m.isSSHWatchPaused(session) {
			fallbackNeeded, finished := m.runSSHLogsWatch(ctx, session, kind, id, tailLines, send)
			if finished || ctx.Err() != nil {
				return
			}
			if !fallbackNeeded {
				return
			}
		}

		// Fallback diff polling (legacy worker / exec mode / paused SSH when colab exec still works).
		m.runLogsPollFallback(ctx, session, kind, id, tailLines, send)
	}()
	return out
}

func (m *Manager) runSSHLogsWatch(
	ctx context.Context,
	session, kind, id string,
	tailLines int,
	send func(LogStreamEvent) bool,
) (fallbackNeeded bool, finished bool) {
	if m.openStreamFn == nil && (m.sshPool != nil || m.transport != nil) {
		if err := m.ensureWorker(ctx, session); err != nil {
			return true, false
		}
	}
	logArgs := []string{
		"logs-watch",
		"--kind", kind,
		"--id", id,
		"--tail", fmt.Sprintf("%d", tailLines),
		"--interval-ms", fmt.Sprintf("%d", defaultLogsWatchMs),
	}
	stream, err := m.openWorkerBinaryStream(ctx, session, m.workerPathForSession(session), logArgs)
	if err != nil {
		return true, false
	}
	defer stream.Close()

	parseTaskFrame := func(rawData json.RawMessage) (*TaskLogsResponse, bool) {
		var raw struct {
			TmuxAlive bool   `json:"tmux_alive"`
			Stage     string `json:"stage"`
			Mode      string `json:"mode"`
			Model     string `json:"model"`
			Upscale   string `json:"upscale"`
			LogText   string `json:"log_text"`
			PaneText  string `json:"pane_text"`
		}
		if err := json.Unmarshal(rawData, &raw); err != nil {
			return nil, false
		}
		combined := raw.LogText + "\n" + raw.PaneText
		effStage, p, d, nc, cp := ParseTaskStageAndProgressForModel(raw.Stage, raw.Mode, raw.Model, raw.Upscale, combined)
		if raw.Stage == "processing" && isProcessingSubStage(effStage) {
			raw.Stage = effStage
		}
		return &TaskLogsResponse{
			TaskID:        id,
			TmuxAlive:     raw.TmuxAlive,
			Stage:         raw.Stage,
			Progress:      p,
			ProgressText:  d,
			NeedsConfirm:  nc,
			ConfirmPrompt: cp,
			LogText:       ClampTailLogText(raw.LogText, tailLines),
			PaneText:      raw.PaneText,
		}, true
	}

	scanner := bufio.NewScanner(stream.Stdout)
	scanner.Buffer(make([]byte, 64*1024), maxScannerLineBytes)
	received := false

	for scanner.Scan() {
		if ctx.Err() != nil {
			return false, true
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame workerNDJSONFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue
		}
		received = true
		evtType := frame.Type
		if evtType != "logs" && evtType != "done" {
			continue
		}
		if kind == "download" {
			var dl DownloadLogsResponse
			if err := json.Unmarshal(frame.Data, &dl); err == nil {
				dl.LogText = ClampTailLogText(dl.LogText, tailLines)
				if !send(LogStreamEvent{Type: evtType, DownloadLogs: &dl}) {
					return false, true
				}
				if evtType == "done" {
					return false, true
				}
			}
		} else {
			if tl, ok := parseTaskFrame(frame.Data); ok {
				if evtType == "done" && id != "deploy" && tl != nil && !tl.TmuxAlive && isTerminalTaskStage(tl.Stage) && strings.TrimSpace(tl.LogText) != "" {
					poolTaskID := m.findPoolTaskIDForRemote(session, id)
					if tailLines == LogTailAll {
						m.persistSyncedTaskLog(poolTaskID, session, id, tl.LogText)
					} else {
						m.SyncTaskLogAsync(poolTaskID, session, id)
					}
				}
				if !send(LogStreamEvent{Type: evtType, TaskLogs: tl}) {
					return false, true
				}
				if evtType == "done" {
					return false, true
				}
			}
		}
	}

	waitErr := stream.Wait()
	stderrTxt := ""
	if stream.StderrSnapshot != nil {
		stderrTxt = stream.StderrSnapshot()
	}
	if strings.Contains(stderrTxt, "unknown subcommand") || (waitErr != nil && strings.Contains(waitErr.Error(), "unknown subcommand")) {
		return true, false
	}
	if !received {
		return true, false
	}
	return false, true
}

func isTerminalTaskStage(stage string) bool {
	switch stage {
	case "succeeded", "failed", "cancelled":
		return true
	}
	return false
}

func isTerminalDownloadStage(stage string) bool {
	switch stage {
	case "succeeded", "partial", "failed", "cancelled":
		return true
	}
	return false
}

func (m *Manager) runLogsPollFallback(
	ctx context.Context,
	session, kind, id string,
	tailLines int,
	send func(LogStreamEvent) bool,
) {
	var prevHash [32]byte
	hasSent := false

	for {
		if ctx.Err() != nil {
			return
		}
		if m.isSSHWatchPaused(session) && m.isSSHReady() {
			_ = send(LogStreamEvent{
				Type:  "error",
				Error: "已手动释放共享 SSH 管道，请刷新恢复连接后再查看实时日志",
			})
			return
		}

		pCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		if kind == "download" {
			res, err := m.GetDownloadLogs(pCtx, session, id, tailLines)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					_ = send(LogStreamEvent{Type: "error", Error: err.Error()})
				}
			} else if res != nil {
				if b, jErr := json.Marshal(res); jErr == nil {
					sum := sha256.Sum256(b)
					if !hasSent || sum != prevHash {
						prevHash = sum
						hasSent = true
						if !send(LogStreamEvent{Type: "logs", DownloadLogs: res}) {
							return
						}
					}
				}
				if !res.TmuxAlive && isTerminalDownloadStage(res.Stage) {
					_ = send(LogStreamEvent{Type: "done", DownloadLogs: res})
					return
				}
			}
		} else {
			res, err := m.GetTaskLogs(pCtx, session, id, tailLines)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					_ = send(LogStreamEvent{Type: "error", Error: err.Error()})
				}
			} else if res != nil {
				if b, jErr := json.Marshal(res); jErr == nil {
					sum := sha256.Sum256(b)
					if !hasSent || sum != prevHash {
						prevHash = sum
						hasSent = true
						if !send(LogStreamEvent{Type: "logs", TaskLogs: res}) {
							return
						}
					}
				}
				if !res.TmuxAlive && isTerminalTaskStage(res.Stage) {
					_ = send(LogStreamEvent{Type: "done", TaskLogs: res})
					return
				}
			}
		}

		timer := time.NewTimer(time.Duration(defaultFallbackLogsMs) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
