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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/config"
	"colab-web/internal/jobs"
)

const defaultTelegramAPIBase = "https://api.telegram.org"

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
	store              *config.Store
	logger             *slog.Logger
	mu                 sync.Mutex
	records            []NotificationRecord
	maxRecords         int
	lastLowBalanceAt   time.Time
	lowBalanceCooldown time.Duration
	httpClientOverride *http.Client
}

// NewTelegramNotifier initializes a TelegramNotifier backed by config.Store.
func NewTelegramNotifier(store *config.Store, logger *slog.Logger) *TelegramNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &TelegramNotifier{
		store:              store,
		logger:             logger,
		records:            make([]NotificationRecord, 0, 20),
		maxRecords:         20,
		lowBalanceCooldown: 60 * time.Minute,
	}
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
	defer n.mu.Unlock()
	n.records = append([]NotificationRecord{rec}, n.records...)
	if len(n.records) > n.maxRecords {
		n.records = n.records[:n.maxRecords]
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

	switch job.Type {
	case jobs.JobNew:
		if job.Status == jobs.StatusSucceeded {
			eventType = "device_ready"
			allowed = tg.NotifyDeviceReady
			sessionStr := job.Session
			if sessionStr == "" {
				sessionStr = "自动命名 (请在设备页查看)"
			}
			msg = fmt.Sprintf(
				"🎉 <b>Colab 设备创建成功</b>\n"+
					"• 任务：<code>%s</code>\n"+
					"• 会话：<code>%s</code>\n"+
					"• 尝试次数：第 %d 次\n"+
					"• 耗时：%s\n"+
					"• 时间：%s",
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
				"❌ <b>Colab 设备创建失败</b>\n"+
					"• 任务：<code>%s</code>\n"+
					"• 已尝试：%d 次\n"+
					"• 原因：%s",
				escTitle,
				max(1, job.Attempt),
				html.EscapeString(truncateText(reason, 400)),
			)
		}

	case jobs.JobRun:
		eventType = "run_done"
		allowed = tg.NotifyRunDone
		icon := "✅"
		label := "一次性任务完成"
		if job.Status == jobs.StatusFailed {
			icon = "❌"
			label = "一次性任务失败"
		}
		msg = fmt.Sprintf(
			"%s <b>%s</b>\n• 任务：<code>%s</code>\n• 退出码：<code>%d</code>\n• 耗时：%s",
			icon, label, escTitle, job.ExitCode, durStr,
		)
		if job.Status == jobs.StatusFailed {
			reason := job.Hint
			if reason == "" {
				reason = job.Error
			}
			if reason != "" {
				msg += fmt.Sprintf("\n• 详情：%s", html.EscapeString(truncateText(reason, 350)))
			}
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
		msg = fmt.Sprintf(
			"%s <b>%s</b>\n• 任务：<code>%s</code>\n• 会话：<code>%s</code>\n• 退出码：<code>%d</code>\n• 产物数：%d",
			icon, label, escTitle, html.EscapeString(job.Session), job.ExitCode, len(job.Artifacts),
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
		msg = fmt.Sprintf(
			"%s <b>%s</b>\n• 任务：<code>%s</code>\n• 会话：<code>%s</code>\n• 退出码：<code>%d</code>",
			icon, label, escTitle, html.EscapeString(job.Session), job.ExitCode,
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

	reason := job.LastError
	if reason == "" {
		reason = job.Hint
	}
	msg := fmt.Sprintf(
		"⏳ <b>后台抢卡重试中</b>\n"+
			"• 任务：<code>%s</code>\n"+
			"• 进度：第 %d 次尝试失败，%d 秒后自动重试\n"+
			"• 最近错误：%s",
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

	title := "释放设备 " + strings.Join(names, ", ")
	header := "🛑 <b>Colab 设备已停止并释放</b>"
	if isBatch {
		header = fmt.Sprintf("🛑 <b>已批量释放 %d 台闲置设备</b>", len(names))
	}
	msg := fmt.Sprintf("%s\n• 设备：<code>%s</code>\n• 时间：%s",
		header,
		html.EscapeString(strings.Join(names, ", ")),
		time.Now().Format("2006-01-02 15:04:05"),
	)
	n.dispatchAsync(cfg, "device_stop", title, msg)
}

// CheckLowBalance triggers a cooldown-throttled low balance alert when usage drops below threshold.
func (n *TelegramNotifier) CheckLowBalance(usage colab.UsageInfo) {
	if !usage.LowBalanceAlert {
		n.mu.Lock()
		n.lastLowBalanceAt = time.Time{}
		n.mu.Unlock()
		return
	}

	cfg := n.store.Get()
	tg := cfg.Telegram
	if !tg.Enabled || !tg.NotifyLowBalance || tg.BotToken == "" || tg.ChatID == "" {
		return
	}

	n.mu.Lock()
	if !n.lastLowBalanceAt.IsZero() && time.Since(n.lastLowBalanceAt) < n.lowBalanceCooldown {
		n.mu.Unlock()
		return
	}
	n.lastLowBalanceAt = time.Now()
	n.mu.Unlock()

	msg := fmt.Sprintf(
		"⚠️ <b>Colab 计算单元余额低阈值告警</b>\n"+
			"• 当前余额：<code>%.2f</code> compute units\n"+
			"• 预警阈值：<code>%.2f</code>\n"+
			"• 消耗速率：<code>%.2f/hr</code>（活跃分配 %d 个）",
		usage.Balance,
		cfg.AlertLowBalance,
		usage.UsageRateHourly,
		usage.ActiveAssignments,
	)
	n.dispatchAsync(cfg, "low_balance", fmt.Sprintf("余额 %.2f", usage.Balance), msg)
}

// NotifyJasnaEvent sends notifications for Jasna LTX task completion, failure, or Drive upload completion.
func (n *TelegramNotifier) NotifyJasnaEvent(eventKind, session, taskID, modelLabel, detail string) {
	cfg := n.store.Get()
	tg := cfg.Telegram
	if !tg.Enabled || tg.BotToken == "" || tg.ChatID == "" {
		return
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
	case "uploaded":
		allowed = tg.NotifyJasnaUploaded
		eventType = "jasna_uploaded"
		header = "☁️ <b>Jasna 成品已自动上传至 Google Drive</b>"
	case "failed":
		allowed = tg.NotifyJasnaFailed
		eventType = "jasna_failed"
		header = "❌ <b>Jasna LTX 任务失败</b>"
	default:
		return
	}
	if !allowed {
		return
	}

	msg := fmt.Sprintf(
		"%s\n• 设备：<code>%s</code>\n• 任务：<code>%s</code>\n• 模型：<code>%s</code>",
		header,
		html.EscapeString(session),
		html.EscapeString(taskID),
		html.EscapeString(modelLabel),
	)
	if strings.TrimSpace(detail) != "" {
		msg += "\n• 详情：" + html.EscapeString(truncateText(detail, 500))
	}
	msg += "\n• 时间：" + time.Now().Format("2006-01-02 15:04:05")

	title := fmt.Sprintf("%s (%s)", modelLabel, session)
	n.dispatchAsync(cfg, eventType, title, msg)
}

// SendTest synchronously sends a test notification using persisted config merged with optional overrides.
func (n *TelegramNotifier) SendTest(ctx context.Context, override *config.TelegramConfig) error {
	cfg := n.mergeConfig(override)
	msg := fmt.Sprintf(
		"🧪 <b>Colab Web Telegram 通知测试成功</b>\n"+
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

func (n *TelegramNotifier) sendRaw(ctx context.Context, cfg config.AppConfig, htmlText string) error {
	tg := cfg.Telegram
	if tg.BotToken == "" {
		return errors.New("未配置 Telegram Bot Token")
	}
	if tg.ChatID == "" {
		return errors.New("未配置 Telegram Chat ID")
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

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", resolveBaseURL(tg), tg.BotToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := n.buildHTTPClient(cfg).Do(req)
	if err != nil {
		return fmt.Errorf("连接 Telegram API 失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	var tgResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if json.Unmarshal(respBytes, &tgResp) == nil {
		if !tgResp.OK {
			if tgResp.Description != "" {
				return fmt.Errorf("Telegram 返回错误: %s", tgResp.Description)
			}
			return fmt.Errorf("Telegram 返回 HTTP %d", resp.StatusCode)
		}
		return nil
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("Telegram 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return nil
}

func (n *TelegramNotifier) buildHTTPClient(cfg config.AppConfig) *http.Client {
	if n.httpClientOverride != nil {
		return n.httpClientOverride
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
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
