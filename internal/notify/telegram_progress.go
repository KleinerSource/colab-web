package notify

import (
	"context"
	"errors"
	"fmt"
	"html"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"jasna-studio/internal/config"
)

const (
	defaultProgressFinalizeGrace  = 3 * time.Second
	defaultProgressImmediateFloor = 2 * time.Second
	defaultProgressMaxItems       = 10
	defaultProgressMaxRunes       = 3800
)

// TaskProgressSummary aggregates overall Jasna task pool statistics and active export/upload counts.
type TaskProgressSummary struct {
	Total       int `json:"total"`
	Running     int `json:"running"`
	Pending     int `json:"pending"`
	Paused      int `json:"paused"`
	Dispatching int `json:"dispatching"`
	Succeeded   int `json:"succeeded"`
	Failed      int `json:"failed"`
	Cancelled   int `json:"cancelled"`
	Exporting   int `json:"exporting"`
	Uploading   int `json:"uploading"`
}

// TaskProgressItem captures a single Jasna task currently in the exporting or uploading phase.
type TaskProgressItem struct {
	ID               string  `json:"id"`
	Title            string  `json:"title"`
	NodeSession      string  `json:"node_session,omitempty"`
	NodeName         string  `json:"node_name,omitempty"`
	Stage            string  `json:"stage"`                // "exporting" | "uploading" | "retrying"
	LastStage        string  `json:"last_stage,omitempty"` // "uploading" when retrying upload
	StageProgress    float64 `json:"stage_progress"`       // 0-100 for current file/stage
	BatchProgress    float64 `json:"batch_progress"`       // 0-100 overall batch progress when TotalItems > 1
	ProgressText     string  `json:"progress_text,omitempty"`
	UploadMode       string  `json:"upload_mode,omitempty"`
	UploadDest       string  `json:"upload_dest,omitempty"`
	TotalItems       int     `json:"total_items,omitempty"`
	CompletedItems   int     `json:"completed_items,omitempty"`
	CurrentItemIndex int     `json:"current_item_index,omitempty"`
	CurrentItemName  string  `json:"current_item_name,omitempty"`
}

// TaskProgressSnapshot is a decoupled snapshot fed into TelegramNotifier for live progress board updates.
type TaskProgressSnapshot struct {
	Summary TaskProgressSummary `json:"summary"`
	Items   []TaskProgressItem  `json:"items"`
}

type taskProgressBoard struct {
	notifier *TelegramNotifier
	mu       sync.Mutex

	chatID              string
	threadID            string
	messageID           int64
	active              bool
	lastSentAt          time.Time
	lastBodyFingerprint string
	lastActiveSignature string
	backoffUntil        time.Time

	pendingSnap   *TaskProgressSnapshot
	pendingFinal  bool
	dirty         bool
	flushTimer    *time.Timer
	finalizeTimer *time.Timer
	inFlight      bool
	closed        bool
	errStreak     int

	minIntervalOverride time.Duration
	finalizeGrace       time.Duration
	immediateFloor      time.Duration
}

func newTaskProgressBoard(n *TelegramNotifier) *taskProgressBoard {
	return &taskProgressBoard{
		notifier:       n,
		finalizeGrace:  defaultProgressFinalizeGrace,
		immediateFloor: defaultProgressImmediateFloor,
	}
}

// UpdateTaskProgress feeds the latest Jasna task pool snapshot to the live Telegram progress board.
// It never blocks the caller and coalesces rapid updates via throttled editMessageText calls.
func (n *TelegramNotifier) UpdateTaskProgress(snap TaskProgressSnapshot) {
	if n == nil || n.store == nil || n.progressBoard == nil {
		return
	}
	cfg := n.store.Get()
	b := n.progressBoard
	if !isTaskProgressBoardEnabled(cfg) {
		b.mu.Lock()
		b.resetDisabledLocked()
		b.mu.Unlock()
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}

	if cfg.Telegram.ChatID != b.chatID || cfg.Telegram.MessageThreadID != b.threadID {
		b.resetTargetStateLocked()
		b.chatID = cfg.Telegram.ChatID
		b.threadID = cfg.Telegram.MessageThreadID
	}

	snapCopy := cloneTaskProgressSnapshot(snap)

	if len(snapCopy.Items) == 0 {
		if !b.active && !b.inFlight {
			if b.flushTimer != nil {
				b.flushTimer.Stop()
				b.flushTimer = nil
			}
			b.dirty = false
			b.pendingSnap = nil
			b.pendingFinal = false
			return
		}
		b.pendingSnap = &snapCopy
		if !b.pendingFinal && b.finalizeTimer == nil {
			grace := b.finalizeGrace
			if grace <= 0 {
				grace = defaultProgressFinalizeGrace
			}
			b.finalizeTimer = time.AfterFunc(grace, b.onFinalizeTimer)
		}
		return
	}

	if b.finalizeTimer != nil {
		b.finalizeTimer.Stop()
		b.finalizeTimer = nil
	}
	b.pendingFinal = false
	b.pendingSnap = &snapCopy
	b.dirty = true

	activeSig := buildActiveSignature(snapCopy.Items)
	isUrgent := !b.active || activeSig != b.lastActiveSignature
	b.scheduleFlushLocked(cfg, isUrgent)
}

// OnConfigUpdated reconciles live progress board state after Telegram settings are saved.
func (n *TelegramNotifier) OnConfigUpdated() {
	if n == nil || n.store == nil || n.progressBoard == nil {
		return
	}
	cfg := n.store.Get()
	b := n.progressBoard

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if !isTaskProgressBoardEnabled(cfg) {
		b.resetDisabledLocked()
		return
	}
	if cfg.Telegram.ChatID != b.chatID || cfg.Telegram.MessageThreadID != b.threadID {
		b.resetTargetStateLocked()
		b.chatID = cfg.Telegram.ChatID
		b.threadID = cfg.Telegram.MessageThreadID
	}
}

// Shutdown stops any pending timers and prevents further live progress board updates.
func (n *TelegramNotifier) Shutdown() {
	if n == nil || n.progressBoard == nil {
		return
	}
	b := n.progressBoard
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	if b.flushTimer != nil {
		b.flushTimer.Stop()
		b.flushTimer = nil
	}
	if b.finalizeTimer != nil {
		b.finalizeTimer.Stop()
		b.finalizeTimer = nil
	}
	b.dirty = false
}

func isTaskProgressBoardEnabled(cfg config.AppConfig) bool {
	tg := cfg.Telegram
	return tg.Enabled && tg.NotifyTaskProgress && tg.BotToken != "" && tg.ChatID != ""
}

func cloneTaskProgressSnapshot(snap TaskProgressSnapshot) TaskProgressSnapshot {
	out := TaskProgressSnapshot{
		Summary: snap.Summary,
	}
	if len(snap.Items) > 0 {
		out.Items = make([]TaskProgressItem, len(snap.Items))
		copy(out.Items, snap.Items)
	}
	return out
}

func buildActiveSignature(items []TaskProgressItem) string {
	if len(items) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, it := range items {
		if i > 0 {
			sb.WriteByte('|')
		}
		sb.WriteString(it.ID)
		sb.WriteByte(':')
		sb.WriteString(it.Stage)
	}
	return sb.String()
}

func (b *taskProgressBoard) resetTargetStateLocked() {
	if b.flushTimer != nil {
		b.flushTimer.Stop()
		b.flushTimer = nil
	}
	if b.finalizeTimer != nil {
		b.finalizeTimer.Stop()
		b.finalizeTimer = nil
	}
	b.messageID = 0
	b.active = false
	b.lastSentAt = time.Time{}
	b.lastBodyFingerprint = ""
	b.lastActiveSignature = ""
	b.backoffUntil = time.Time{}
	b.pendingFinal = false
	b.dirty = false
	b.errStreak = 0
}

func (b *taskProgressBoard) resetDisabledLocked() {
	b.resetTargetStateLocked()
	b.pendingSnap = nil
}

func (b *taskProgressBoard) effectiveInterval(cfg config.AppConfig) time.Duration {
	if b.minIntervalOverride > 0 {
		return b.minIntervalOverride
	}
	sec := cfg.Telegram.TaskProgressIntervalSec
	if sec <= 0 {
		sec = config.DefaultTelegramTaskProgressIntervalSec
	} else if sec < config.MinTelegramTaskProgressIntervalSec {
		sec = config.MinTelegramTaskProgressIntervalSec
	} else if sec > config.MaxTelegramTaskProgressIntervalSec {
		sec = config.MaxTelegramTaskProgressIntervalSec
	}
	return time.Duration(sec) * time.Second
}

func (b *taskProgressBoard) effectiveImmediateFloor(interval time.Duration) time.Duration {
	floor := b.immediateFloor
	if floor <= 0 {
		floor = defaultProgressImmediateFloor
	}
	if interval > 0 && interval < floor {
		return interval
	}
	return floor
}

func (b *taskProgressBoard) onFinalizeTimer() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.finalizeTimer = nil
	if b.closed || (!b.active && !b.inFlight) {
		return
	}
	if b.pendingSnap != nil && len(b.pendingSnap.Items) > 0 {
		return
	}
	b.pendingFinal = true
	b.dirty = true
	if b.notifier != nil && b.notifier.store != nil {
		b.scheduleFlushLocked(b.notifier.store.Get(), true)
	}
}

func (b *taskProgressBoard) onFlushTimer() {
	b.mu.Lock()
	b.flushTimer = nil
	if b.closed || b.inFlight || !b.dirty {
		b.mu.Unlock()
		return
	}
	b.inFlight = true
	b.mu.Unlock()
	go b.runFlush()
}

func (b *taskProgressBoard) scheduleFlushLocked(cfg config.AppConfig, urgent bool) {
	if b.closed || b.inFlight || !b.dirty {
		return
	}
	now := b.notifier.now()
	interval := b.effectiveInterval(cfg)
	floor := b.effectiveImmediateFloor(interval)

	nextDue := now
	if !b.lastSentAt.IsZero() && b.active {
		if urgent {
			nextDue = b.lastSentAt.Add(floor)
		} else {
			nextDue = b.lastSentAt.Add(interval)
		}
	}
	if !b.backoffUntil.IsZero() && b.backoffUntil.After(nextDue) {
		nextDue = b.backoffUntil
	}

	wait := nextDue.Sub(now)
	if wait <= 0 {
		if b.flushTimer != nil {
			b.flushTimer.Stop()
			b.flushTimer = nil
		}
		b.inFlight = true
		go b.runFlush()
		return
	}

	if b.flushTimer != nil {
		b.flushTimer.Stop()
	}
	b.flushTimer = time.AfterFunc(wait, b.onFlushTimer)
}

func (b *taskProgressBoard) runFlush() {
	b.mu.Lock()
	if b.closed || !b.dirty || b.pendingSnap == nil || b.notifier == nil || b.notifier.store == nil {
		b.inFlight = false
		b.mu.Unlock()
		return
	}
	cfg := b.notifier.store.Get()
	if !isTaskProgressBoardEnabled(cfg) {
		b.resetDisabledLocked()
		b.inFlight = false
		b.mu.Unlock()
		return
	}
	snap := cloneTaskProgressSnapshot(*b.pendingSnap)
	isFinal := b.pendingFinal || len(snap.Items) == 0
	if isFinal && !b.active && b.messageID <= 0 {
		// Nothing was ever sent for this wave; stay silent.
		b.pendingFinal = false
		b.pendingSnap = nil
		b.dirty = false
		b.inFlight = false
		b.mu.Unlock()
		return
	}
	msgID := b.messageID
	prevFingerprint := b.lastBodyFingerprint
	intervalSec := int(math.Round(b.effectiveInterval(cfg).Seconds()))
	if intervalSec <= 0 {
		intervalSec = config.DefaultTelegramTaskProgressIntervalSec
	}
	b.dirty = false
	b.mu.Unlock()

	now := b.notifier.now()
	htmlText, fingerprint := renderTaskProgressBoardHTML(b.notifier, snap, isFinal, now, intervalSec)

	if msgID > 0 && fingerprint == prevFingerprint {
		b.mu.Lock()
		if isFinal {
			b.active = false
			b.messageID = 0
			b.lastBodyFingerprint = ""
			b.lastActiveSignature = ""
			b.pendingFinal = false
			b.pendingSnap = nil
		} else {
			b.lastActiveSignature = buildActiveSignature(snap.Items)
		}
		b.errStreak = 0
		b.inFlight = false
		if b.dirty && !b.closed {
			b.scheduleFlushLocked(b.notifier.store.Get(), false)
		}
		b.mu.Unlock()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	var (
		sentMsgID  int64
		err        error
		createdNew bool
	)
	if msgID > 0 {
		err = b.notifier.editMessageText(ctx, cfg, msgID, htmlText)
		if err != nil {
			var apiErr *tgAPIError
			if errors.As(err, &apiErr) && apiErr.isUneditable() && !isFinal {
				msgID = 0
				err = nil
			}
		}
	}
	if msgID <= 0 && !isFinal {
		createdNew = true
		sentMsgID, err = b.notifier.sendMessage(ctx, cfg, htmlText)
	}

	var (
		auditEventTitle string
		auditErr        error
		shouldAudit     bool
		urgentRetry     bool
	)

	b.mu.Lock()
	var apiErr *tgAPIError
	if err != nil && errors.As(err, &apiErr) && apiErr.isNotModified() {
		err = nil
	}
	if err != nil && errors.As(err, &apiErr) && apiErr.isUneditable() && isFinal {
		// Message disappeared before finalization; clean up quietly.
		b.active = false
		b.messageID = 0
		b.lastBodyFingerprint = ""
		b.lastActiveSignature = ""
		b.pendingFinal = false
		b.pendingSnap = nil
		b.errStreak = 0
		b.inFlight = false
		if b.dirty && !b.closed {
			b.scheduleFlushLocked(b.notifier.store.Get(), false)
		}
		b.mu.Unlock()
		return
	}

	if err == nil {
		b.lastSentAt = b.notifier.now()
		b.backoffUntil = time.Time{}
		b.errStreak = 0
		if isFinal {
			b.active = false
			b.messageID = 0
			b.lastBodyFingerprint = ""
			b.lastActiveSignature = ""
			b.pendingFinal = false
			if !b.dirty && (b.pendingSnap == nil || len(b.pendingSnap.Items) == 0) {
				b.pendingSnap = nil
			}
			shouldAudit = true
			auditEventTitle = "导出/上传进度看板已汇总结束"
		} else {
			if createdNew {
				if sentMsgID > 0 {
					b.messageID = sentMsgID
				}
				shouldAudit = true
				auditEventTitle = fmt.Sprintf("开启导出/上传进度看板 (%d 个任务)", len(snap.Items))
			} else if msgID > 0 {
				b.messageID = msgID
			}
			b.active = true
			b.lastBodyFingerprint = fingerprint
			b.lastActiveSignature = buildActiveSignature(snap.Items)
		}
	} else {
		b.errStreak++
		if b.errStreak == 1 {
			shouldAudit = true
			auditEventTitle = "任务进度看板更新失败"
			auditErr = err
		}
		b.notifier.logger.Warn("telegram task progress update failed", "err", err, "streak", b.errStreak)

		delay := 5 * time.Second
		if apiErr != nil && apiErr.retryAfter() > 0 {
			delay = apiErr.retryAfter() + time.Second
		}
		b.backoffUntil = b.notifier.now().Add(delay)

		if isFinal {
			if b.errStreak >= 3 {
				b.active = false
				b.messageID = 0
				b.lastBodyFingerprint = ""
				b.lastActiveSignature = ""
				b.pendingFinal = false
				b.pendingSnap = nil
			} else {
				b.dirty = true
			}
		} else {
			b.dirty = true
			urgentRetry = true
		}
	}

	b.inFlight = false
	if b.dirty && !b.closed {
		b.scheduleFlushLocked(b.notifier.store.Get(), urgentRetry)
	}
	b.mu.Unlock()

	if shouldAudit {
		b.notifier.addRecord("task_progress", auditEventTitle, auditErr)
	}
}

func renderProgressBar(pct float64, width int) string {
	if width <= 0 {
		width = 10
	}
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	filled := int(math.Round(pct / 100.0 * float64(width)))
	if filled < 0 {
		filled = 0
	} else if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func formatBoardUploadTarget(mode, dest string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	d := strings.TrimSpace(dest)
	if m == "none" && d == "" {
		return ""
	}
	var modeLabel string
	switch m {
	case "", "rclone":
		modeLabel = "rclone"
	case "local_dir":
		modeLabel = "本地归档"
	case "drive_mount":
		modeLabel = "Drive 挂载"
	default:
		modeLabel = m
	}
	if d == "" {
		return modeLabel
	}
	return modeLabel + " → " + truncateText(d, 72)
}

func resolveBoardNodeLabel(n *TelegramNotifier, it TaskProgressItem) string {
	if name := strings.TrimSpace(it.NodeName); name != "" {
		return name
	}
	if n != nil && strings.TrimSpace(it.NodeSession) != "" {
		accLabel, shortName := n.sessionAccountLabel(it.NodeSession)
		if accLabel != "" && shortName != "" {
			return fmt.Sprintf("%s · %s", shortName, accLabel)
		}
		if shortName != "" {
			return shortName
		}
	}
	if sess := strings.TrimSpace(it.NodeSession); sess != "" {
		return sess
	}
	return "未知节点"
}

func renderBoardItemBlock(n *TelegramNotifier, it TaskProgressItem) string {
	var stageIcon, stageLabel string
	switch strings.ToLower(strings.TrimSpace(it.Stage)) {
	case "uploading":
		stageIcon = "☁️"
		stageLabel = "上传影片"
	case "retrying":
		stageIcon = "🔄"
		stageLabel = "上传重试"
	default:
		stageIcon = "📦"
		stageLabel = "合成导出"
	}

	title := strings.TrimSpace(it.Title)
	if title == "" {
		title = it.ID
	}
	titleHTML := "<code>" + html.EscapeString(truncateText(title, 64)) + "</code>"
	if it.TotalItems > 1 {
		curIdx := it.CompletedItems + 1
		if it.CurrentItemIndex >= 0 && it.CurrentItemIndex+1 > curIdx {
			curIdx = it.CurrentItemIndex + 1
		}
		if curIdx > it.TotalItems {
			curIdx = it.TotalItems
		}
		batchSuffix := fmt.Sprintf("批量 %d/%d", curIdx, it.TotalItems)
		if name := strings.TrimSpace(it.CurrentItemName); name != "" {
			batchSuffix += " · " + truncateText(name, 36)
		}
		titleHTML += "（" + html.EscapeString(batchSuffix) + "）"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s <b>%s</b> · %s\n", stageIcon, stageLabel, titleHTML)

	nodeLabel := resolveBoardNodeLabel(n, it)
	fmt.Fprintf(&b, "• 节点：<code>%s</code>", html.EscapeString(truncateText(nodeLabel, 48)))
	if strings.EqualFold(it.Stage, "uploading") || (strings.EqualFold(it.Stage, "retrying") && strings.EqualFold(it.LastStage, "uploading")) {
		if target := formatBoardUploadTarget(it.UploadMode, it.UploadDest); target != "" {
			fmt.Fprintf(&b, " ｜ 目标：<code>%s</code>", html.EscapeString(target))
		}
	}
	b.WriteByte('\n')

	pct := it.StageProgress
	if pct <= 0 && it.TotalItems <= 1 {
		pct = it.BatchProgress
	}
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}

	detail := strings.TrimSpace(it.ProgressText)
	if strings.EqualFold(it.Stage, "retrying") {
		b.WriteString("• 状态：<code>等待重试上传</code>\n")
	} else if strings.EqualFold(it.Stage, "exporting") && pct <= 0 && (strings.Contains(detail, "frame") || strings.Contains(detail, "编码中")) {
		b.WriteString("• 进度：<code>编码封装中</code>\n")
	} else {
		bar := renderProgressBar(pct, 10)
		fmt.Fprintf(&b, "• 进度：<code>[%s] %.1f%%</code>", bar, pct)
		if it.TotalItems > 1 && it.BatchProgress > 0 {
			fmt.Fprintf(&b, "（批次总计 %.1f%%）", it.BatchProgress)
		}
		b.WriteByte('\n')
	}

	if detail != "" {
		fmt.Fprintf(&b, "• 详情：%s\n", html.EscapeString(truncateText(detail, 160)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderTaskProgressBoardHTML(n *TelegramNotifier, snap TaskProgressSnapshot, isFinal bool, now time.Time, intervalSec int) (htmlText string, fingerprint string) {
	sum := snap.Summary
	overviewLine := fmt.Sprintf(
		"• 总览：共 <code>%d</code> ｜ 运行 <code>%d</code> ｜ 排队 <code>%d</code> ｜ 完成 <code>%d</code> ｜ 失败 <code>%d</code>",
		sum.Total, sum.Running, sum.Pending+sum.Dispatching, sum.Succeeded, sum.Failed,
	)
	if sum.Cancelled > 0 {
		overviewLine += fmt.Sprintf(" ｜ 取消 <code>%d</code>", sum.Cancelled)
	}

	var body strings.Builder
	if isFinal || len(snap.Items) == 0 {
		body.WriteString("✅ <b>Jasna 导出与上传进度汇总</b>\n")
		body.WriteString(overviewLine)
		body.WriteByte('\n')
		switch {
		case sum.Running > 0:
			fmt.Fprintf(&body, "• 状态：当前无导出或上传中的任务（另有 %d 个任务处于其他运行阶段）", sum.Running)
		case sum.Pending+sum.Dispatching > 0:
			fmt.Fprintf(&body, "• 状态：当前无导出或上传中的任务（另有 %d 个任务排队中）", sum.Pending+sum.Dispatching)
		default:
			body.WriteString("• 状态：当前队列导出与上传任务已全部结束")
		}
		fp := body.String()
		full := fp + "\n🕒 结束于 " + now.Local().Format("15:04:05")
		return full, fp
	}

	exportingCount := sum.Exporting
	uploadingCount := sum.Uploading
	if exportingCount == 0 && uploadingCount == 0 {
		for _, it := range snap.Items {
			if strings.EqualFold(it.Stage, "exporting") {
				exportingCount++
			} else {
				uploadingCount++
			}
		}
	}

	header := "📊 <b>Jasna 任务导出与上传进度</b>\n" +
		overviewLine + "\n" +
		fmt.Sprintf("• 导出 / 上传：导出中 <code>%d</code> ｜ 上传中 <code>%d</code>", exportingCount, uploadingCount)

	maxDisplay := min(len(snap.Items), defaultProgressMaxItems)
	blocks := make([]string, 0, maxDisplay)
	for i := 0; i < maxDisplay; i++ {
		blocks = append(blocks, renderBoardItemBlock(n, snap.Items[i]))
	}

	footer := fmt.Sprintf("🕒 更新于 %s · 每 %ds 自动刷新", now.Local().Format("15:04:05"), max(1, intervalSec))
	footerRunes := utf8.RuneCountInString(footer) + 1

	compose := func(shown int) string {
		var sb strings.Builder
		sb.WriteString(header)
		for i := 0; i < shown; i++ {
			sb.WriteString("\n\n")
			sb.WriteString(blocks[i])
		}
		if hidden := len(snap.Items) - shown; hidden > 0 {
			fmt.Fprintf(&sb, "\n\n… 另有 %d 个导出/上传任务未展开", hidden)
		}
		return sb.String()
	}

	shown := len(blocks)
	fp := compose(shown)
	for shown > 1 && utf8.RuneCountInString(fp)+footerRunes > defaultProgressMaxRunes {
		shown--
		fp = compose(shown)
	}
	return fp + "\n" + footer, fp
}
