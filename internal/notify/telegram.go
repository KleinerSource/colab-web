package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/nodes"
)

const (
	defaultTelegramAPIBase       = "https://api.telegram.org"
	StandardColabRuntimeDuration = time.Duration(colab.ColabRuntimeHoursStandard * float64(time.Hour))
	ProPlusColabRuntimeDuration  = time.Duration(colab.ColabRuntimeHoursProPlus * float64(time.Hour))
	MaxColabRuntimeDuration      = ProPlusColabRuntimeDuration
	FinalRuntimeAlertLeadTime    = 30 * time.Minute
	RuntimeAlertStateRetention   = 48 * time.Hour
)

// RuntimeAlertEvent describes a triggered runtime milestone alert for an active Colab session.
type RuntimeAlertEvent struct {
	SessionKey       string    `json:"session_key"`
	SessionName      string    `json:"session_name"`
	AccountID        string    `json:"account_id"`
	AccountName      string    `json:"account_name"`
	AccountEmail     string    `json:"account_email,omitempty"`
	Endpoint         string    `json:"endpoint"`
	Hardware         string    `json:"hardware"`
	AlertKind        string    `json:"alert_kind"`                   // "milestone" | "final_countdown"
	FinalLeadMinutes int       `json:"final_lead_minutes,omitempty"` // 30 when AlertKind == "final_countdown"
	MilestoneHours   int       `json:"milestone_hours"`
	ElapsedSec       int64     `json:"elapsed_sec"`
	RemainingSec     int64     `json:"remaining_sec"`
	IntervalHours    int       `json:"interval_hours"`
	MaxRuntimeHours  float64   `json:"max_runtime_hours,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	ExpiresAt        time.Time `json:"expires_at"`
	Severity         string    `json:"severity"` // "info" | "warning" | "critical"
	TriggeredAt      time.Time `json:"triggered_at"`
}

type runtimeAlertStateFile struct {
	Milestones          map[string]int       `json:"milestones"`
	FinalAlertSent      map[string]bool      `json:"final_alert_sent,omitempty"`
	LastSeenAt          map[string]time.Time `json:"last_seen_at,omitempty"`
	LowBalanceAlertSent map[string]bool      `json:"low_balance_alert_sent,omitempty"`
}

// NotificationRecord captures an audit entry for a sent Telegram notification.
type NotificationRecord struct {
	ID        string    `json:"id"`
	EventType string    `json:"event_type"`
	Title     string    `json:"title"`
	Success   bool      `json:"success"`
	Error     string    `json:"error,omitempty"`
	SentAt    time.Time `json:"sent_at"`
}

// DetectedChat represents a Telegram chat extracted from getUpdates.
type DetectedChat struct {
	ChatID   string `json:"chat_id"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Username string `json:"username,omitempty"`
}

// TelegramNotifier dispatches asynchronous Telegram Bot alerts for selected events.
type TelegramNotifier struct {
	store                 *config.Store
	logger                *slog.Logger
	mu                    sync.Mutex
	records               []NotificationRecord
	maxRecords            int
	lowBalanceAlertSent   map[string]bool
	stateSaveMu           sync.Mutex
	lastRuntimeMilestone  map[string]int
	finalRuntimeAlertSent map[string]bool
	runtimeLastSeen       map[string]time.Time
	runtimeStateRetention time.Duration
	runtimeStatePath      string
	nowFn                 func() time.Time
	httpClientOverride    *http.Client
	onRecord              func(NotificationRecord)
	onLowBalance          func(accountID string, usage colab.UsageInfo, threshold float64)
	progressBoard         *taskProgressBoard
}

// NewTelegramNotifier initializes a TelegramNotifier backed by config.Store.
func NewTelegramNotifier(store *config.Store, logger *slog.Logger) *TelegramNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	var statePath string
	if store != nil {
		if cfgDir := strings.TrimSpace(store.ConfigDir()); cfgDir != "" {
			statePath = filepath.Join(cfgDir, "runtime-alerts.json")
		}
	}
	n := &TelegramNotifier{
		store:                 store,
		logger:                logger,
		records:               make([]NotificationRecord, 0, 20),
		maxRecords:            20,
		lowBalanceAlertSent:   make(map[string]bool),
		lastRuntimeMilestone:  make(map[string]int),
		finalRuntimeAlertSent: make(map[string]bool),
		runtimeLastSeen:       make(map[string]time.Time),
		runtimeStateRetention: RuntimeAlertStateRetention,
		runtimeStatePath:      statePath,
		nowFn:                 time.Now,
	}
	n.progressBoard = newTaskProgressBoard(n)
	n.loadRuntimeAlertState()
	return n
}

func (n *TelegramNotifier) now() time.Time {
	if n.nowFn != nil {
		return n.nowFn()
	}
	return time.Now()
}

func (n *TelegramNotifier) accountDisplayLabel(accountID string) string {
	if n.store == nil {
		return ""
	}
	acc := n.store.ResolveAccount(accountID)
	if acc.Email != "" && acc.Name != acc.Email {
		return fmt.Sprintf("%s (%s)", acc.Name, acc.Email)
	}
	return acc.Name
}

func (n *TelegramNotifier) sessionAccountLabel(rawSession string) (accountLabel, displaySession string) {
	if nk, err := nodes.ParseNodeKey(rawSession); err == nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			name := "本机节点"
			if n.store != nil {
				if custom := strings.TrimSpace(n.store.GetLocalNode().Name); custom != "" {
					name = custom
				}
			}
			return "", name
		case nodes.ProviderSSH:
			name := nk.ID
			if n.store != nil {
				if cfg, ok := n.store.GetSSHNode(nk.ID); ok {
					if custom := strings.TrimSpace(cfg.Name); custom != "" {
						name = custom
					}
				}
			}
			return "", name
		}
	}
	ref, err := colab.ParseSessionRef(rawSession, config.DefaultSystemAccountID)
	if err != nil {
		return "", rawSession
	}
	return n.accountDisplayLabel(ref.AccountID), ref.SessionName
}

// SetRecordHook registers a callback invoked outside internal locks whenever a delivery record is logged.
func (n *TelegramNotifier) SetRecordHook(fn func(NotificationRecord)) {
	n.mu.Lock()
	n.onRecord = fn
	n.mu.Unlock()
}

// SetLowBalanceHook registers a callback invoked outside internal locks when a low-balance alert triggers.
func (n *TelegramNotifier) SetLowBalanceHook(fn func(accountID string, usage colab.UsageInfo, threshold float64)) {
	n.mu.Lock()
	n.onLowBalance = fn
	n.mu.Unlock()
}

// Records returns a newest-first copy of recent notification delivery attempts.
func (n *TelegramNotifier) Records() []NotificationRecord {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]NotificationRecord, len(n.records))
	copy(out, n.records)
	return out
}

func (n *TelegramNotifier) addRecord(eventType, title string, err error) {
	rec := NotificationRecord{
		ID:        randomRecordID(),
		EventType: eventType,
		Title:     title,
		Success:   err == nil,
		SentAt:    time.Now(),
	}
	if err != nil {
		rec.Error = err.Error()
	}
	n.mu.Lock()
	n.records = append([]NotificationRecord{rec}, n.records...)
	if len(n.records) > n.maxRecords {
		n.records = n.records[:n.maxRecords]
	}
	hook := n.onRecord
	n.mu.Unlock()
	if hook != nil {
		hook(rec)
	}
}

// NotifyJobFinished handles terminal job completions (succeeded / failed) for enabled types.
func (n *TelegramNotifier) NotifyJobFinished(job jobs.Job) {
	if job.Status != jobs.StatusSucceeded && job.Status != jobs.StatusFailed {
		return
	}
	cfg := n.store.Get()
	tg := cfg.Telegram
	if !tg.Enabled || tg.BotToken == "" || tg.ChatID == "" {
		return
	}

	var (
		eventType string
		allowed   bool
		msg       string
	)
	durStr := formatJobDuration(job)
	escTitle := html.EscapeString(job.Title)
	accLabel := job.AccountName
	if accLabel == "" && job.AccountID != "" {
		accLabel = n.accountDisplayLabel(job.AccountID)
	} else if accLabel == "" && job.Session != "" {
		accLabel, _ = n.sessionAccountLabel(job.Session)
	}
	accLine := ""
	if accLabel != "" {
		accLine = "\n• 账号：" + html.EscapeString(accLabel)
	}

	switch job.Type {
	case jobs.JobNew:
		if job.Status == jobs.StatusSucceeded {
			eventType = "device_ready"
			allowed = tg.NotifyDeviceReady
			sessionStr := job.Session
			if sessionStr == "" {
				sessionStr = "自动命名 (请在设备页查看)"
			} else if _, shortName := n.sessionAccountLabel(job.Session); shortName != "" {
				sessionStr = shortName
			}
			msg = fmt.Sprintf(
				"🎉 <b>Colab 设备创建成功</b>%s\n"+
					"• 任务：<code>%s</code>\n"+
					"• 会话：<code>%s</code>\n"+
					"• 尝试次数：第 %d 次\n"+
					"• 耗时：%s\n"+
					"• 时间：%s",
				accLine,
				escTitle,
				html.EscapeString(sessionStr),
				max(1, job.Attempt),
				durStr,
				time.Now().Format("2006-01-02 15:04:05"),
			)
		} else {
			eventType = "device_fail"
			allowed = tg.NotifyDeviceFail
			reason := job.Hint
			if reason == "" {
				reason = job.Error
			}
			msg = fmt.Sprintf(
				"❌ <b>Colab 设备创建失败</b>%s\n"+
					"• 任务：<code>%s</code>\n"+
					"• 已尝试：%d 次\n"+
					"• 原因：%s",
				accLine,
				escTitle,
				max(1, job.Attempt),
				html.EscapeString(truncateText(reason, 400)),
			)
		}

	case jobs.JobExec:
		eventType = "exec_done"
		allowed = tg.NotifyExecDone
		icon := "✅"
		label := "代码执行完成"
		if job.Status == jobs.StatusFailed {
			icon = "❌"
			label = "代码执行失败"
		}
		_, shortSess := n.sessionAccountLabel(job.Session)
		msg = fmt.Sprintf(
			"%s <b>%s</b>%s\n• 任务：<code>%s</code>\n• 会话：<code>%s</code>\n• 退出码：<code>%d</code>\n• 产物数：%d",
			icon, label, accLine, escTitle, html.EscapeString(shortSess), job.ExitCode, len(job.Artifacts),
		)

	case jobs.JobInstall:
		eventType = "install_done"
		allowed = tg.NotifyInstallDone
		icon := "✅"
		label := "Python 包安装完成"
		if job.Status == jobs.StatusFailed {
			icon = "❌"
			label = "Python 包安装失败"
		}
		_, shortSess := n.sessionAccountLabel(job.Session)
		msg = fmt.Sprintf(
			"%s <b>%s</b>%s\n• 任务：<code>%s</code>\n• 会话：<code>%s</code>\n• 退出码：<code>%d</code>",
			icon, label, accLine, escTitle, html.EscapeString(shortSess), job.ExitCode,
		)
	}

	if !allowed || msg == "" {
		return
	}
	n.dispatchAsync(cfg, eventType, job.Title, msg)
}

// NotifyRetryProgress sends milestone retry updates (1st retry and every 5th retry) when enabled.
func (n *TelegramNotifier) NotifyRetryProgress(job jobs.Job) {
	if job.Status != jobs.StatusRetrying {
		return
	}
	if job.Attempt != 1 && job.Attempt%5 != 0 {
		return
	}
	cfg := n.store.Get()
	tg := cfg.Telegram
	if !tg.Enabled || !tg.NotifyRetryProgress || tg.BotToken == "" || tg.ChatID == "" {
		return
	}

	accLabel := job.AccountName
	if accLabel == "" && job.AccountID != "" {
		accLabel = n.accountDisplayLabel(job.AccountID)
	}
	accLine := ""
	if accLabel != "" {
		accLine = "\n• 账号：" + html.EscapeString(accLabel)
	}
	reason := job.LastError
	if reason == "" {
		reason = job.Hint
	}
	msg := fmt.Sprintf(
		"⏳ <b>后台抢卡重试中</b>%s\n"+
			"• 任务：<code>%s</code>\n"+
			"• 进度：第 %d 次尝试失败，%d 秒后自动重试\n"+
			"• 最近错误：%s",
		accLine,
		html.EscapeString(job.Title),
		job.Attempt,
		job.RetryInterval,
		html.EscapeString(truncateText(reason, 300)),
	)
	n.dispatchAsync(cfg, "retry_progress", job.Title, msg)
}

// NotifyDeviceStopped notifies when one or more Colab devices are stopped/released.
func (n *TelegramNotifier) NotifyDeviceStopped(names []string, isBatch bool) {
	if len(names) == 0 {
		return
	}
	cfg := n.store.Get()
	tg := cfg.Telegram
	if !tg.Enabled || !tg.NotifyDeviceStop || tg.BotToken == "" || tg.ChatID == "" {
		return
	}

	formatted := make([]string, 0, len(names))
	for _, raw := range names {
		accLabel, shortName := n.sessionAccountLabel(raw)
		if accLabel != "" && strings.Contains(raw, "::") {
			formatted = append(formatted, fmt.Sprintf("[%s] %s", accLabel, shortName))
		} else {
			formatted = append(formatted, raw)
		}
	}
	joined := strings.Join(formatted, ", ")
	title := "释放设备 " + joined
	header := "🛑 <b>Colab 设备已停止并释放</b>"
	if isBatch {
		header = fmt.Sprintf("🛑 <b>已批量释放 %d 台闲置设备</b>", len(names))
	}
	msg := fmt.Sprintf("%s\n• 设备：<code>%s</code>\n• 时间：%s",
		header,
		html.EscapeString(joined),
		time.Now().Format("2006-01-02 15:04:05"),
	)
	n.dispatchAsync(cfg, "device_stop", title, msg)
}

// CheckLowBalance triggers a once-per-episode low balance alert for the default/aggregated account.
func (n *TelegramNotifier) CheckLowBalance(usage colab.UsageInfo) {
	n.CheckLowBalanceForAccount(usage.AccountID, usage)
}

// CheckLowBalanceForAccount triggers at most one low-balance alert per account per low-balance episode,
// and only when the account is enabled and has active assignments consuming compute units.
func (n *TelegramNotifier) CheckLowBalanceForAccount(accountID string, usage colab.UsageInfo) {
	accID := strings.ToLower(strings.TrimSpace(accountID))
	if accID == "" {
		accID = strings.ToLower(strings.TrimSpace(usage.AccountID))
	}

	accountEnabled := true
	if n.store != nil {
		if accID != "" {
			if acc, ok := n.store.GetAccount(accID); ok {
				accountEnabled = acc.Enabled
			} else if accID == config.DefaultSystemAccountID {
				acc := n.store.ResolveAccount("")
				accountEnabled = acc.Enabled
			} else {
				accountEnabled = false
			}
		} else {
			acc := n.store.ResolveAccount("")
			accID = strings.ToLower(strings.TrimSpace(acc.ID))
			if accID == "" {
				accID = config.DefaultSystemAccountID
			}
			accountEnabled = acc.Enabled
		}
	} else if accID == "" {
		accID = config.DefaultSystemAccountID
	}

	if !usage.LowBalanceAlert {
		var (
			needSave bool
			snapshot runtimeAlertStateFile
		)
		n.mu.Lock()
		if n.lowBalanceAlertSent != nil && n.lowBalanceAlertSent[accID] {
			delete(n.lowBalanceAlertSent, accID)
			needSave = true
			snapshot = n.snapshotAlertStateLocked()
		}
		n.mu.Unlock()
		if needSave {
			n.saveRuntimeAlertState(snapshot)
		}
		return
	}

	// 1. 仅允许已启用的账号推送低余额告警
	if !accountEnabled {
		return
	}
	// 2. 仅允许有设备正在消耗计算单元的账号推送（空闲或 0 速率不触发）
	if usage.ActiveAssignments <= 0 || usage.UsageRateHourly <= 0 {
		return
	}
	if n.store == nil {
		return
	}

	cfg := n.store.Get()
	tg := cfg.Telegram
	canSendTelegram := tg.Enabled && tg.NotifyLowBalance && tg.BotToken != "" && tg.ChatID != ""

	n.mu.Lock()
	lbHook := n.onLowBalance
	if !canSendTelegram && lbHook == nil {
		n.mu.Unlock()
		return
	}
	if n.lowBalanceAlertSent == nil {
		n.lowBalanceAlertSent = make(map[string]bool)
	}
	// 3. 同一轮低余额期间仅推送一次（持久化防重，余额恢复至阈值以上后才重置）
	if n.lowBalanceAlertSent[accID] {
		n.mu.Unlock()
		return
	}
	n.lowBalanceAlertSent[accID] = true
	snapshot := n.snapshotAlertStateLocked()
	n.mu.Unlock()

	n.saveRuntimeAlertState(snapshot)

	threshold := n.store.ResolveAccountAlertLowBalance(accID)
	if lbHook != nil {
		lbHook(accID, usage, threshold)
	}
	if !canSendTelegram {
		return
	}
	accLabel := usage.AccountName
	if accLabel == "" {
		accLabel = n.accountDisplayLabel(accID)
	} else if usage.AccountEmail != "" && accLabel != usage.AccountEmail {
		accLabel = fmt.Sprintf("%s (%s)", accLabel, usage.AccountEmail)
	}
	accLine := ""
	if accLabel != "" {
		accLine = "\n• 账号：" + html.EscapeString(accLabel)
	}

	msg := fmt.Sprintf(
		"⚠️ <b>Colab 计算单元余额低阈值告警</b>%s\n"+
			"• 当前余额：<code>%.2f</code> compute units\n"+
			"• 预警阈值：<code>%.2f</code>\n"+
			"• 消耗速率：<code>%.2f/hr</code>（活跃分配 %d 个）",
		accLine,
		usage.Balance,
		threshold,
		usage.UsageRateHourly,
		usage.ActiveAssignments,
	)
	title := fmt.Sprintf("余额 %.2f", usage.Balance)
	if accLabel != "" {
		title = fmt.Sprintf("%s 余额 %.2f", accLabel, usage.Balance)
	}
	n.dispatchAsync(cfg, "low_balance", title, msg)
}

func (n *TelegramNotifier) loadRuntimeAlertState() {
	if n.runtimeStatePath == "" {
		return
	}
	data, err := os.ReadFile(n.runtimeStatePath)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return
	}
	var parsed runtimeAlertStateFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return
	}
	fallbackSeen := n.now()
	n.mu.Lock()
	for k, v := range parsed.Milestones {
		if k != "" && v > 0 {
			n.lastRuntimeMilestone[k] = v
			if _, ok := n.runtimeLastSeen[k]; !ok {
				n.runtimeLastSeen[k] = fallbackSeen
			}
		}
	}
	for k, sent := range parsed.FinalAlertSent {
		if k != "" && sent {
			n.finalRuntimeAlertSent[k] = true
			if _, ok := n.runtimeLastSeen[k]; !ok {
				n.runtimeLastSeen[k] = fallbackSeen
			}
		}
	}
	for k, ts := range parsed.LastSeenAt {
		if k != "" && !ts.IsZero() {
			n.runtimeLastSeen[k] = ts
		}
	}
	if n.lowBalanceAlertSent == nil {
		n.lowBalanceAlertSent = make(map[string]bool)
	}
	for k, sent := range parsed.LowBalanceAlertSent {
		if k != "" && sent {
			n.lowBalanceAlertSent[k] = true
		}
	}
	n.mu.Unlock()
}

func (n *TelegramNotifier) snapshotAlertStateLocked() runtimeAlertStateFile {
	milestonesSnapshot := make(map[string]int, len(n.lastRuntimeMilestone))
	for k, v := range n.lastRuntimeMilestone {
		milestonesSnapshot[k] = v
	}
	finalSnapshot := make(map[string]bool, len(n.finalRuntimeAlertSent))
	for k, v := range n.finalRuntimeAlertSent {
		finalSnapshot[k] = v
	}
	lastSeenSnapshot := make(map[string]time.Time, len(n.runtimeLastSeen))
	for k, v := range n.runtimeLastSeen {
		if _, hasM := n.lastRuntimeMilestone[k]; hasM {
			lastSeenSnapshot[k] = v
			continue
		}
		if _, hasF := n.finalRuntimeAlertSent[k]; hasF {
			lastSeenSnapshot[k] = v
		}
	}
	var lowBalanceSnapshot map[string]bool
	if len(n.lowBalanceAlertSent) > 0 {
		lowBalanceSnapshot = make(map[string]bool, len(n.lowBalanceAlertSent))
		for k, sent := range n.lowBalanceAlertSent {
			if k != "" && sent {
				lowBalanceSnapshot[k] = true
			}
		}
	}
	return runtimeAlertStateFile{
		Milestones:          milestonesSnapshot,
		FinalAlertSent:      finalSnapshot,
		LastSeenAt:          lastSeenSnapshot,
		LowBalanceAlertSent: lowBalanceSnapshot,
	}
}

func (n *TelegramNotifier) saveRuntimeAlertState(state runtimeAlertStateFile) {
	if n.runtimeStatePath == "" {
		return
	}
	n.stateSaveMu.Lock()
	defer n.stateSaveMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(n.runtimeStatePath), 0o700); err != nil {
		return
	}
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return
	}
	payload = append(payload, '\n')
	tmpPath := n.runtimeStatePath + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		_ = os.WriteFile(n.runtimeStatePath, payload, 0o600)
		return
	}
	if err := os.Rename(tmpPath, n.runtimeStatePath); err != nil {
		_ = os.Remove(tmpPath)
		_ = os.WriteFile(n.runtimeStatePath, payload, 0o600)
	}
}

func sessionRuntimeTrackKey(sess colab.SessionInfo) string {
	if ep := strings.TrimSpace(sess.Endpoint); ep != "" {
		return ep
	}
	if key := strings.TrimSpace(sess.Key); key != "" {
		return key
	}
	return strings.TrimSpace(sess.Name)
}

func hasRuntimeLimit(sess colab.SessionInfo) bool {
	if sess.Capabilities != nil {
		return sess.Capabilities.HasRuntimeLimit
	}
	p := strings.ToLower(strings.TrimSpace(sess.Provider))
	return p != "local" && p != "ssh"
}

func runtimeHoursToDuration(hours float64) time.Duration {
	return time.Duration(math.Round(hours * float64(time.Hour)))
}

func formatRuntimeThresholdText(d time.Duration) string {
	if d >= time.Hour && d%time.Hour == 0 {
		return fmt.Sprintf("%d 小时", int(d/time.Hour))
	}
	return formatHoursMinutes(d)
}

func resolveSessionMaxRuntime(sess colab.SessionInfo, proHours, proPlusHours float64) (time.Duration, float64) {
	if proHours <= 0 {
		proHours = colab.ColabRuntimeHoursStandard
	}
	if proPlusHours <= 0 {
		proPlusHours = colab.ColabRuntimeHoursProPlus
	}
	if sess.MaxRuntimeHours > 0 {
		return runtimeHoursToDuration(sess.MaxRuntimeHours), sess.MaxRuntimeHours
	}
	if h := colab.MaxRuntimeHoursForTierWithLimits(sess.AccountSubscriptionTier, proHours, proPlusHours); h > 0 {
		return runtimeHoursToDuration(h), h
	}
	return runtimeHoursToDuration(proHours), proHours
}

// CheckSessionRuntimes checks active sessions against RuntimeAlertIntervalHours (e.g. every 6h)
// and the final 30-minute countdown before Colab's configured tier runtime cap (default 24h for Pro+/Ultra, 4h for Pro/other), emitting deduplicated alerts.
func (n *TelegramNotifier) CheckSessionRuntimes(sessions []colab.SessionInfo) []RuntimeAlertEvent {
	if n.store == nil {
		return nil
	}
	cfg := n.store.Get()
	intervalHours := cfg.RuntimeAlertIntervalHours
	if intervalHours <= 0 {
		return nil
	}
	intervalDur := time.Duration(intervalHours) * time.Hour
	now := n.now()
	retention := n.runtimeStateRetention
	if retention <= 0 {
		retention = RuntimeAlertStateRetention
	}

	activeKeys := make(map[string]struct{}, len(sessions))
	for _, sess := range sessions {
		if !hasRuntimeLimit(sess) {
			continue
		}
		if k := sessionRuntimeTrackKey(sess); k != "" {
			activeKeys[k] = struct{}{}
		}
	}

	var (
		triggered     []RuntimeAlertEvent
		dirty         bool
		stateSnapshot runtimeAlertStateFile
	)

	n.mu.Lock()
	if n.lastRuntimeMilestone == nil {
		n.lastRuntimeMilestone = make(map[string]int)
	}
	if n.finalRuntimeAlertSent == nil {
		n.finalRuntimeAlertSent = make(map[string]bool)
	}
	if n.runtimeLastSeen == nil {
		n.runtimeLastSeen = make(map[string]time.Time)
	}

	// Refresh in-memory last-seen timestamps for active sessions (without forcing a disk write).
	for k := range activeKeys {
		n.runtimeLastSeen[k] = now
	}

	// Delay pruning until a missing endpoint has been gone for at least retention (default 48h),
	// preventing duplicate alerts caused by transient CLI timeouts or partial multi-account failures.
	for k := range n.lastRuntimeMilestone {
		if _, ok := activeKeys[k]; ok {
			continue
		}
		lastSeen := n.runtimeLastSeen[k]
		if lastSeen.IsZero() || now.Sub(lastSeen) >= retention {
			delete(n.lastRuntimeMilestone, k)
			delete(n.finalRuntimeAlertSent, k)
			delete(n.runtimeLastSeen, k)
			dirty = true
		}
	}
	for k := range n.finalRuntimeAlertSent {
		if _, ok := activeKeys[k]; ok {
			continue
		}
		lastSeen := n.runtimeLastSeen[k]
		if lastSeen.IsZero() || now.Sub(lastSeen) >= retention {
			delete(n.finalRuntimeAlertSent, k)
			delete(n.lastRuntimeMilestone, k)
			delete(n.runtimeLastSeen, k)
			dirty = true
		}
	}
	for k, lastSeen := range n.runtimeLastSeen {
		if _, ok := activeKeys[k]; ok {
			continue
		}
		if _, hasM := n.lastRuntimeMilestone[k]; hasM {
			continue
		}
		if _, hasF := n.finalRuntimeAlertSent[k]; hasF {
			continue
		}
		if lastSeen.IsZero() || now.Sub(lastSeen) >= retention {
			delete(n.runtimeLastSeen, k)
		}
	}

	for _, sess := range sessions {
		if !hasRuntimeLimit(sess) {
			continue
		}
		if sess.CreatedAt == nil || sess.CreatedAt.IsZero() {
			continue
		}
		trackKey := sessionRuntimeTrackKey(sess)
		if trackKey == "" {
			continue
		}
		elapsed := now.Sub(*sess.CreatedAt)
		if elapsed <= 0 {
			continue
		}
		maxDur, maxHours := resolveSessionMaxRuntime(sess, cfg.ColabRuntimeHoursPro, cfg.ColabRuntimeHoursProPlus)
		expiresAt := sess.CreatedAt.Add(maxDur)
		remaining := expiresAt.Sub(now)
		if remaining < 0 {
			remaining = 0
		}

		inFinalWindow := remaining <= FinalRuntimeAlertLeadTime
		currentMilestone := 0
		if elapsed >= intervalDur {
			currentMilestone = int(elapsed/intervalDur) * intervalHours
		}

		sessName := strings.TrimSpace(sess.Name)
		if sessName == "" || sess.IsOrphan {
			sessName = sess.Endpoint
		}
		sessKey := strings.TrimSpace(sess.Key)
		if sessKey == "" {
			sessKey = sessName
		}

		if inFinalWindow && !n.finalRuntimeAlertSent[trackKey] {
			n.finalRuntimeAlertSent[trackKey] = true
			if currentMilestone > n.lastRuntimeMilestone[trackKey] {
				n.lastRuntimeMilestone[trackKey] = currentMilestone
			}
			n.runtimeLastSeen[trackKey] = now
			dirty = true

			triggered = append(triggered, RuntimeAlertEvent{
				SessionKey:       sessKey,
				SessionName:      sessName,
				AccountID:        sess.AccountID,
				AccountName:      sess.AccountName,
				AccountEmail:     sess.AccountEmail,
				Endpoint:         sess.Endpoint,
				Hardware:         sess.Hardware,
				AlertKind:        "final_countdown",
				FinalLeadMinutes: int(FinalRuntimeAlertLeadTime / time.Minute),
				MilestoneHours:   0,
				ElapsedSec:       int64(elapsed.Seconds()),
				RemainingSec:     int64(remaining.Seconds()),
				IntervalHours:    intervalHours,
				MaxRuntimeHours:  maxHours,
				CreatedAt:        *sess.CreatedAt,
				ExpiresAt:        expiresAt,
				Severity:         "critical",
				TriggeredAt:      now,
			})
			continue
		}

		if !inFinalWindow && currentMilestone > 0 && currentMilestone > n.lastRuntimeMilestone[trackKey] {
			n.lastRuntimeMilestone[trackKey] = currentMilestone
			n.runtimeLastSeen[trackKey] = now
			dirty = true

			severity := "info"
			criticalThreshold := maxDur / 4
			warningThreshold := maxDur / 2
			if remaining <= criticalThreshold {
				severity = "critical"
			} else if remaining <= warningThreshold {
				severity = "warning"
			}

			triggered = append(triggered, RuntimeAlertEvent{
				SessionKey:      sessKey,
				SessionName:     sessName,
				AccountID:       sess.AccountID,
				AccountName:     sess.AccountName,
				AccountEmail:    sess.AccountEmail,
				Endpoint:        sess.Endpoint,
				Hardware:        sess.Hardware,
				AlertKind:       "milestone",
				MilestoneHours:  currentMilestone,
				ElapsedSec:      int64(elapsed.Seconds()),
				RemainingSec:    int64(remaining.Seconds()),
				IntervalHours:   intervalHours,
				MaxRuntimeHours: maxHours,
				CreatedAt:       *sess.CreatedAt,
				ExpiresAt:      expiresAt,
				Severity:       severity,
				TriggeredAt:    now,
			})
		}
	}

	if dirty {
		stateSnapshot = n.snapshotAlertStateLocked()
	}
	n.mu.Unlock()

	if dirty {
		n.saveRuntimeAlertState(stateSnapshot)
	}

	tg := cfg.Telegram
	if len(triggered) > 0 && tg.Enabled && tg.NotifyRuntimeAlert && tg.BotToken != "" && tg.ChatID != "" {
		for _, ev := range triggered {
			accLabel := ev.AccountName
			if accLabel == "" && ev.AccountID != "" {
				accLabel = n.accountDisplayLabel(ev.AccountID)
			} else if ev.AccountEmail != "" && accLabel != ev.AccountEmail {
				accLabel = fmt.Sprintf("%s (%s)", accLabel, ev.AccountEmail)
			}
			accLine := ""
			if accLabel != "" {
				accLine = "\n• 账号：" + html.EscapeString(accLabel)
			}

			hwPart := ""
			if strings.TrimSpace(ev.Hardware) != "" {
				hwPart = fmt.Sprintf(" (%s)", ev.Hardware)
			}
			maxHours := ev.MaxRuntimeHours
			if maxHours <= 0 {
				if cfg.ColabRuntimeHoursPro > 0 {
					maxHours = cfg.ColabRuntimeHoursPro
				} else {
					maxHours = colab.ColabRuntimeHoursStandard
				}
			}
			maxHoursLabel := colab.FormatRuntimeHours(maxHours)
			maxDur := runtimeHoursToDuration(maxHours)
			critDur := maxDur / 4
			if critDur < time.Minute {
				critDur = time.Minute
			}
			warnDur := maxDur / 2
			if warnDur < time.Minute {
				warnDur = time.Minute
			}
			critText := formatRuntimeThresholdText(critDur)
			warnText := formatRuntimeThresholdText(warnDur)

			remainingShort := "0m"
			remainingText := fmt.Sprintf("已达 %sh 上限，随时可能被回收", maxHoursLabel)
			if ev.RemainingSec > 0 {
				remainingShort = formatHoursMinutes(time.Duration(ev.RemainingSec) * time.Second)
				remainingText = fmt.Sprintf("约 %s（预计 %s 回收）",
					remainingShort,
					ev.ExpiresAt.Local().Format("01-02 15:04"),
				)
			}

			var (
				headerLine string
				advice     string
				title      string
			)
			if ev.AlertKind == "final_countdown" {
				headerLine = fmt.Sprintf("🚨 <b>Colab 设备即将强制回收（剩余不足 %d 分钟）</b>", ev.FinalLeadMinutes)
				advice = fmt.Sprintf("剩余使用时间不足 30 分钟，即将达到 Google Colab %s 小时强制回收上限并被直接销毁！请立即保存/导出数据、上传 Google Drive 或迁移任务至新设备", maxHoursLabel)
				title = fmt.Sprintf("%s 剩余不足 %d 分钟", ev.SessionName, ev.FinalLeadMinutes)
			} else {
				icon := "⏰"
				advice = fmt.Sprintf("当前账号单次运行时上限约 %s 小时，请根据剩余使用时间合理安排任务", maxHoursLabel)
				switch ev.Severity {
				case "critical":
					icon = "🚨"
					advice = fmt.Sprintf("剩余使用时间不足 %s，已临近 %s 小时强制回收上限，请及时保存数据、导出成品并避免新提交长耗时任务", critText, maxHoursLabel)
				case "warning":
					icon = "⚠️"
					advice = fmt.Sprintf("剩余使用时间不足 %s（当前账号单次上限 %s 小时），请注意规划后续长任务耗时", warnText, maxHoursLabel)
				}
				if ev.RemainingSec > 0 {
					headerLine = fmt.Sprintf("%s <b>Colab 设备剩余使用时间预警（剩余约 %s）</b>", icon, remainingShort)
					title = fmt.Sprintf("%s 剩余使用时间 %s", ev.SessionName, remainingShort)
				} else {
					headerLine = fmt.Sprintf("%s <b>Colab 设备剩余使用时间预警（已达 %sh 上限）</b>", icon, maxHoursLabel)
					title = fmt.Sprintf("%s 已达 %sh 上限", ev.SessionName, maxHoursLabel)
				}
			}

			msg := fmt.Sprintf(
				"%s%s\n"+
					"• 设备：<code>%s</code>%s\n"+
					"• 剩余使用时间：<code>%s</code>\n"+
					"• 创建时间：%s\n"+
					"• 提示：%s",
				headerLine,
				accLine,
				html.EscapeString(ev.SessionName),
				html.EscapeString(hwPart),
				html.EscapeString(remainingText),
				ev.CreatedAt.Local().Format("2006-01-02 15:04:05"),
				html.EscapeString(advice),
			)
			n.dispatchAsync(cfg, "runtime_alert", title, msg)
		}
	}

	return triggered
}

func isLocalOrSSHNodeSession(rawSession string) bool {
	if nk, err := nodes.ParseNodeKey(rawSession); err == nil {
		return nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH
	}
	return false
}

func parseStructuredDetailLine(line string) (key, val string, ok bool) {
	sepIdx := strings.IndexAny(line, ":：")
	if sepIdx <= 0 || sepIdx > 18 {
		return "", "", false
	}
	k := strings.TrimSpace(line[:sepIdx])
	v := strings.TrimSpace(line[sepIdx+1:])
	if strings.HasPrefix(line[sepIdx:], "：") {
		v = strings.TrimSpace(strings.TrimPrefix(line[sepIdx:], "："))
	}
	switch k {
	case "输出文件", "输出目录", "上传目录", "总耗时", "模式", "完成部数", "节点":
		return k, v, true
	default:
		return "", "", false
	}
}

func formatJasnaDetailHTML(eventKind, shortSession, detail string) string {
	trimmed := strings.TrimSpace(detail)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "\n") {
		if _, _, ok := parseStructuredDetailLine(trimmed); !ok {
			if eventKind == "uploaded" && !strings.HasPrefix(trimmed, "目标路径:") && !strings.HasPrefix(trimmed, "上传目录:") {
				return "\n• 上传目录：<code>" + html.EscapeString(truncateText(trimmed, 500)) + "</code>"
			}
			return "\n• 详情：" + html.EscapeString(truncateText(trimmed, 500))
		}
	}

	lines := strings.Split(truncateText(trimmed, 700), "\n")
	hasUploadedRemotePath := false
	if eventKind == "done" {
		for _, rawLine := range lines {
			line := strings.TrimSpace(rawLine)
			if k, v, ok := parseStructuredDetailLine(line); ok && k == "上传目录" && v != "" && !strings.Contains(v, "仅保留本地") {
				hasUploadedRemotePath = true
				break
			}
		}
	}

	var b strings.Builder
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if shortSession != "" && (line == "节点: "+shortSession || line == "节点："+shortSession) {
			continue
		}
		if strings.Contains(line, "仅保留本地") {
			b.WriteString("\n• 🔴 <b>")
			b.WriteString(html.EscapeString(line))
			b.WriteString("</b>")
			continue
		}
		if k, v, ok := parseStructuredDetailLine(line); ok {
			switch k {
			case "输出文件", "输出目录":
				if hasUploadedRemotePath {
					continue
				}
				b.WriteString("\n• ")
				b.WriteString(html.EscapeString(k))
				b.WriteString("：<code>")
				b.WriteString(html.EscapeString(v))
				b.WriteString("</code>")
				continue
			case "上传目录":
				b.WriteString("\n• 上传目录：<code>")
				b.WriteString(html.EscapeString(v))
				b.WriteString("</code>")
				continue
			case "总耗时", "模式", "完成部数", "节点":
				b.WriteString("\n• ")
				b.WriteString(html.EscapeString(k))
				b.WriteString("：")
				b.WriteString(html.EscapeString(v))
				continue
			}
		}
		b.WriteString("\n• ")
		b.WriteString(html.EscapeString(line))
	}
	return b.String()
}

// NotifyJasnaEvent sends notifications for Jasna LTX task completion, failure, or Drive upload completion.
// It returns true when a notification dispatch was queued (not gated off by config/toggle).
func (n *TelegramNotifier) NotifyJasnaEvent(eventKind, session, taskID, modelLabel, detail string) bool {
	cfg := n.store.Get()
	tg := cfg.Telegram
	if !tg.Enabled || tg.BotToken == "" || tg.ChatID == "" {
		return false
	}

	var (
		allowed   bool
		eventType string
		header    string
	)
	switch eventKind {
	case "done":
		allowed = tg.NotifyJasnaDone
		eventType = "jasna_done"
		header = "🎬 <b>Jasna LTX 视频修复完成</b>"
	case "done_local_only":
		allowed = tg.NotifyJasnaDone
		eventType = "jasna_done"
		header = "🎬 <b>Jasna LTX 视频修复完成</b>  🔴 <b>[仅保留本地 · 未上传]</b>"
	case "trial_done":
		allowed = tg.NotifyJasnaDone
		eventType = "jasna_trial_done"
		header = "⚡ <b>Jasna LTX 试用测速完成</b>"
	case "uploaded":
		allowed = tg.NotifyJasnaUploaded
		eventType = "jasna_uploaded"
		header = "☁️ <b>Jasna 成品已自动上传/归档</b>"
	case "failed":
		allowed = tg.NotifyJasnaFailed
		eventType = "jasna_failed"
		header = "❌ <b>Jasna LTX 任务失败</b>"
	case "trial_failed":
		allowed = tg.NotifyJasnaFailed
		eventType = "jasna_trial_failed"
		header = "❌ <b>Jasna LTX 试用测速失败</b>"
	default:
		return false
	}
	if !allowed {
		return false
	}

	accLabel, shortSession := n.sessionAccountLabel(session)
	accLine := ""
	if accLabel != "" {
		accLine = "\n• 账号：" + html.EscapeString(accLabel)
	}

	msg := fmt.Sprintf(
		"%s%s\n• 设备：<code>%s</code>\n• 任务：<code>%s</code>\n• 模型：<code>%s</code>",
		header,
		accLine,
		html.EscapeString(shortSession),
		html.EscapeString(taskID),
		html.EscapeString(modelLabel),
	)
	msg += formatJasnaDetailHTML(eventKind, shortSession, detail)
	if eventKind == "done_local_only" {
		if !isLocalOrSSHNodeSession(session) {
			msg += "\n⚠️ <b>提醒：成品仅保存在节点本地，未上传至云端，设备回收后将丢失，请及时手动下载或备份！</b>"
		} else {
			msg += "\n⚠️ <b>提醒：成品仅保存在节点本地，未上传至云端，请确认保存位置。</b>"
		}
	}
	msg += "\n• 时间：" + time.Now().Format("2006-01-02 15:04:05")

	title := fmt.Sprintf("%s (%s)", modelLabel, shortSession)
	if eventKind == "done_local_only" {
		title = fmt.Sprintf("[仅保留本地] %s (%s)", modelLabel, shortSession)
	}
	n.dispatchAsync(cfg, eventType, title, msg)
	return true
}

// SendTest synchronously sends a test notification using persisted config merged with optional overrides.
func (n *TelegramNotifier) SendTest(ctx context.Context, override *config.TelegramConfig) error {
	cfg := n.mergeConfig(override)
	msg := fmt.Sprintf(
		"🧪 <b>Jasna Studio Telegram 通知测试成功</b>\n"+
			"• 时间：%s\n"+
			"• 说明：您的机器人与 Chat ID 配置正常，后续将按已选通知类型为您推送。",
		time.Now().Format("2006-01-02 15:04:05"),
	)
	err := n.sendRaw(ctx, cfg, msg)
	n.addRecord("test", "发送测试通知", err)
	return err
}

// DetectChats calls Telegram getUpdates to discover recent chats that messaged the bot.
func (n *TelegramNotifier) DetectChats(ctx context.Context, override *config.TelegramConfig) ([]DetectedChat, error) {
	cfg := n.mergeConfig(override)
	if cfg.Telegram.BotToken == "" {
		return nil, errors.New("请先填写 Telegram Bot Token")
	}

	endpoint := fmt.Sprintf("%s/bot%s/getUpdates?limit=25", resolveBaseURL(cfg.Telegram), cfg.Telegram.BotToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := n.buildHTTPClient(cfg).Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Telegram API 失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      []struct {
			Message *struct {
				Chat tgChat `json:"chat"`
			} `json:"message"`
			ChannelPost *struct {
				Chat tgChat `json:"chat"`
			} `json:"channel_post"`
			MyChatMember *struct {
				Chat tgChat `json:"chat"`
			} `json:"my_chat_member"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析 Telegram 响应失败: %w", err)
	}
	if !parsed.OK {
		return nil, fmt.Errorf("Telegram API 错误: %s", parsed.Description)
	}

	seen := make(map[string]bool)
	chats := make([]DetectedChat, 0)
	addChat := func(c *tgChat) {
		if c == nil || c.ID == 0 {
			return
		}
		idStr := strconv.FormatInt(c.ID, 10)
		if seen[idStr] {
			return
		}
		seen[idStr] = true
		title := c.Title
		if title == "" {
			title = strings.TrimSpace(c.FirstName + " " + c.LastName)
		}
		if title == "" && c.Username != "" {
			title = "@" + c.Username
		}
		chats = append(chats, DetectedChat{
			ChatID:   idStr,
			Type:     c.Type,
			Title:    title,
			Username: c.Username,
		})
	}

	for _, upd := range parsed.Result {
		if upd.Message != nil {
			addChat(&upd.Message.Chat)
		}
		if upd.ChannelPost != nil {
			addChat(&upd.ChannelPost.Chat)
		}
		if upd.MyChatMember != nil {
			addChat(&upd.MyChatMember.Chat)
		}
	}
	return chats, nil
}

type tgChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

func (n *TelegramNotifier) mergeConfig(override *config.TelegramConfig) config.AppConfig {
	cfg := n.store.Get()
	if override == nil {
		return cfg
	}
	if tok := strings.TrimSpace(override.BotToken); tok != "" {
		cfg.Telegram.BotToken = tok
	}
	if cid := strings.TrimSpace(override.ChatID); cid != "" {
		cfg.Telegram.ChatID = cid
	}
	if tid := strings.TrimSpace(override.MessageThreadID); tid != "" {
		cfg.Telegram.MessageThreadID = tid
	}
	if base := strings.TrimRight(strings.TrimSpace(override.APIBaseURL), "/"); base != "" {
		cfg.Telegram.APIBaseURL = base
	}
	cfg.Telegram.Silent = override.Silent
	return cfg
}

func (n *TelegramNotifier) dispatchAsync(cfg config.AppConfig, eventType, title, htmlMsg string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := n.sendRaw(ctx, cfg, htmlMsg)
		n.addRecord(eventType, title, err)
		if err != nil {
			n.logger.Warn("telegram notification failed", "event", eventType, "err", err)
		}
	}()
}

type tgAPIError struct {
	StatusCode    int
	Description   string
	RetryAfterSec int
}

func (e *tgAPIError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("Telegram 返回错误: %s", e.Description)
	}
	return fmt.Sprintf("Telegram 返回 HTTP %d", e.StatusCode)
}

func (e *tgAPIError) isNotModified() bool {
	return strings.Contains(strings.ToLower(e.Description), "message is not modified")
}

func (e *tgAPIError) isUneditable() bool {
	low := strings.ToLower(e.Description)
	return strings.Contains(low, "message to edit not found") ||
		strings.Contains(low, "message can't be edited") ||
		strings.Contains(low, "message_id_invalid") ||
		strings.Contains(low, "message identifier is not specified")
}

func (e *tgAPIError) retryAfter() time.Duration {
	if e.RetryAfterSec > 0 {
		return time.Duration(e.RetryAfterSec) * time.Second
	}
	if e.StatusCode == http.StatusTooManyRequests {
		return 5 * time.Second
	}
	return 0
}

func (n *TelegramNotifier) sendRaw(ctx context.Context, cfg config.AppConfig, htmlText string) error {
	_, err := n.sendMessage(ctx, cfg, htmlText)
	return err
}

func (n *TelegramNotifier) sendMessage(ctx context.Context, cfg config.AppConfig, htmlText string) (int64, error) {
	tg := cfg.Telegram
	if tg.BotToken == "" {
		return 0, errors.New("未配置 Telegram Bot Token")
	}
	if tg.ChatID == "" {
		return 0, errors.New("未配置 Telegram Chat ID")
	}

	payload := map[string]any{
		"chat_id":                  tg.ChatID,
		"text":                     htmlText,
		"parse_mode":               "HTML",
		"disable_notification":     tg.Silent,
		"disable_web_page_preview": true,
	}
	if tg.MessageThreadID != "" {
		if tid, err := strconv.Atoi(tg.MessageThreadID); err == nil && tid > 0 {
			payload["message_thread_id"] = tid
		}
	}

	msgID, err := n.postTelegramMethod(ctx, cfg, "sendMessage", payload)
	return msgID, err
}

func (n *TelegramNotifier) editMessageText(ctx context.Context, cfg config.AppConfig, messageID int64, htmlText string) error {
	tg := cfg.Telegram
	if tg.BotToken == "" {
		return errors.New("未配置 Telegram Bot Token")
	}
	if tg.ChatID == "" {
		return errors.New("未配置 Telegram Chat ID")
	}
	if messageID <= 0 {
		return errors.New("无效的 Telegram Message ID")
	}

	payload := map[string]any{
		"chat_id":                  tg.ChatID,
		"message_id":               messageID,
		"text":                     htmlText,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	_, err := n.postTelegramMethod(ctx, cfg, "editMessageText", payload)
	return err
}

func (n *TelegramNotifier) postTelegramMethod(ctx context.Context, cfg config.AppConfig, method string, payload map[string]any) (int64, error) {
	tg := cfg.Telegram
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", resolveBaseURL(tg), tg.BotToken, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := n.buildHTTPClient(cfg).Do(req)
	if err != nil {
		return 0, fmt.Errorf("连接 Telegram API 失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	var tgResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if len(bytes.TrimSpace(respBytes)) > 0 && json.Unmarshal(respBytes, &tgResp) == nil {
		if !tgResp.OK {
			return 0, &tgAPIError{
				StatusCode:    resp.StatusCode,
				Description:   tgResp.Description,
				RetryAfterSec: tgResp.Parameters.RetryAfter,
			}
		}
		return tgResp.Result.MessageID, nil
	}
	if resp.StatusCode >= 400 {
		return 0, &tgAPIError{
			StatusCode:  resp.StatusCode,
			Description: strings.TrimSpace(string(respBytes)),
		}
	}
	return 0, nil
}

func (n *TelegramNotifier) buildHTTPClient(cfg config.AppConfig) *http.Client {
	if n.httpClientOverride != nil {
		return n.httpClientOverride
	}
	if n.store != nil {
		if client, err := n.store.BuildHTTPClientForProxy(cfg.HTTPProxy, cfg.HTTPSProxy, 12*time.Second); err == nil && client != nil {
			return client
		}
	}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	proxyStr := cfg.HTTPSProxy
	if proxyStr == "" {
		proxyStr = cfg.HTTPProxy
	}
	if proxyStr != "" {
		if parsed, err := url.Parse(proxyStr); err == nil {
			transport.Proxy = http.ProxyURL(parsed)
		}
	}
	return &http.Client{
		Transport: transport,
		Timeout:   12 * time.Second,
	}
}

func resolveBaseURL(tg config.TelegramConfig) string {
	if tg.APIBaseURL != "" {
		return strings.TrimRight(tg.APIBaseURL, "/")
	}
	return defaultTelegramAPIBase
}

func formatJobDuration(job jobs.Job) string {
	start := job.CreatedAt
	if job.StartedAt != nil {
		start = *job.StartedAt
	}
	end := time.Now()
	if job.FinishedAt != nil {
		end = *job.FinishedAt
	}
	d := end.Sub(start).Round(time.Second)
	if d < time.Second {
		return "< 1s"
	}
	return d.String()
}

func formatHoursMinutes(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	if d < time.Minute {
		return "< 1m"
	}
	totalMinutes := int(d / time.Minute)
	hours := totalMinutes / 60
	minutes := totalMinutes % 60
	if hours == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh %dm", hours, minutes)
}

func truncateText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

func randomRecordID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
