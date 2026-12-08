package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/jobs"
)

type capturedMsg struct {
	Path string
	Body map[string]any
}

func setupMockTelegram(t *testing.T, customHandler http.HandlerFunc) (*TelegramNotifier, *[]capturedMsg, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var msgs []capturedMsg

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if customHandler != nil {
			customHandler(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		msgs = append(msgs, capturedMsg{Path: r.URL.Path, Body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	t.Cleanup(srv.Close)

	store, err := config.NewStore(filepath.Join(t.TempDir(), "cfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Update(func(c *config.AppConfig) {
		c.Telegram.Enabled = true
		c.Telegram.BotToken = "123:TESTTOKEN"
		c.Telegram.ChatID = "999888"
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyDeviceReady = true
		c.Telegram.NotifyDeviceFail = true
		c.Telegram.NotifyExecDone = false
		c.Telegram.NotifyInstallDone = false
		c.Telegram.NotifyRetryProgress = false
		c.Telegram.NotifyDeviceStop = true
		c.Telegram.NotifyLowBalance = true
	})
	if err != nil {
		t.Fatal(err)
	}
	n := NewTelegramNotifier(store, nil)
	n.httpClientOverride = srv.Client()
	return n, &msgs, &mu
}

func waitForMsgCount(t *testing.T, msgs *[]capturedMsg, mu *sync.Mutex, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := len(*msgs)
		mu.Unlock()
		if got >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	got := len(*msgs)
	mu.Unlock()
	t.Fatalf("expected at least %d telegram messages, got %d", want, got)
}

func TestSelectableNotificationTypesAndHTMLEscape(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)

	// 1. Enabled: JobNew succeeded with HTML special characters
	n.NotifyJobFinished(jobs.Job{
		ID:        "j1",
		Type:      jobs.JobNew,
		Session:   "gpu<1>&prod",
		Title:     "创建设备 gpu<1>&prod (G4)",
		Status:    jobs.StatusSucceeded,
		Attempt:   3,
		CreatedAt: time.Now().Add(-5 * time.Second),
	})
	waitForMsgCount(t, msgs, mu, 1)

	mu.Lock()
	txt, _ := (*msgs)[0].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(txt, "Colab 设备创建成功") || !strings.Contains(txt, "gpu&lt;1&gt;&amp;prod") {
		t.Fatalf("expected escaped HTML message, got: %s", txt)
	}

	// 2. Disabled: JobExec and JobInstall must NOT trigger messages
	n.NotifyJobFinished(jobs.Job{ID: "j2", Type: jobs.JobExec, Session: "s1", Status: jobs.StatusSucceeded})
	n.NotifyJobFinished(jobs.Job{ID: "j3", Type: jobs.JobInstall, Session: "s1", Status: jobs.StatusSucceeded})
	n.NotifyRetryProgress(jobs.Job{ID: "j4", Type: jobs.JobNew, Status: jobs.StatusRetrying, Attempt: 1})
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	if len(*msgs) != 1 {
		t.Fatalf("expected disabled event types not to send, got %d messages", len(*msgs))
	}
	mu.Unlock()

	// 3. Enabled: DeviceStop
	n.NotifyDeviceStopped([]string{"gpu1", "cpu2"}, true)
	waitForMsgCount(t, msgs, mu, 2)
}

func TestLowBalanceCooldownAndReset(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	n.lowBalanceCooldown = time.Hour

	// 1st alert triggers
	n.CheckLowBalance(colab.UsageInfo{Balance: 20, UsageRateHourly: 1.5, LowBalanceAlert: true})
	waitForMsgCount(t, msgs, mu, 1)

	// 2nd alert within cooldown is suppressed
	n.CheckLowBalance(colab.UsageInfo{Balance: 18, UsageRateHourly: 1.5, LowBalanceAlert: true})
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	if len(*msgs) != 1 {
		t.Fatalf("expected cooldown suppression, got %d", len(*msgs))
	}
	mu.Unlock()

	// Recovery resets cooldown, next drop alerts again
	n.CheckLowBalance(colab.UsageInfo{Balance: 100, LowBalanceAlert: false})
	n.CheckLowBalance(colab.UsageInfo{Balance: 10, LowBalanceAlert: true})
	waitForMsgCount(t, msgs, mu, 2)
}

func TestDetectChatsAndSendTestError(t *testing.T) {
	n, _, _ := setupMockTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "getUpdates") {
			_, _ = w.Write([]byte(`{"ok":true,"result":[
				{"message":{"chat":{"id":112233,"type":"private","first_name":"Alice","username":"alice"}}},
				{"message":{"chat":{"id":112233,"type":"private","first_name":"Alice","username":"alice"}}},
				{"channel_post":{"chat":{"id":-100999,"type":"channel","title":"GPU Alerts"}}}
			]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"description":"Unauthorized"}`))
	})

	chats, err := n.DetectChats(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 || chats[0].ChatID != "112233" || chats[1].ChatID != "-100999" {
		t.Fatalf("unexpected detected chats: %+v", chats)
	}

	err = n.SendTest(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "Unauthorized") {
		t.Fatalf("expected Unauthorized error, got %v", err)
	}
}

func TestNotifyJasnaEventsRespectToggles(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)

	// Enable only NotifyJasnaDone and NotifyJasnaUploaded; disable NotifyJasnaFailed.
	_, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
		c.Telegram.NotifyJasnaFailed = false
	})
	if err != nil {
		t.Fatal(err)
	}

	n.NotifyJasnaEvent("done", "jasna-g4", "jasna_11223344", "Jasna LTX Undistilled", "/content/out.mkv")
	waitForMsgCount(t, msgs, mu, 1)

	n.NotifyJasnaEvent("uploaded", "jasna-g4", "jasna_11223344", "Jasna LTX Undistilled", "gdrive:Jasna/output/out.mkv")
	waitForMsgCount(t, msgs, mu, 2)

	// Disabled failed toggle should not send a 3rd message
	n.NotifyJasnaEvent("failed", "jasna-g4", "jasna_11223344", "Jasna LTX Undistilled", "OOM")
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(*msgs) != 2 {
		t.Fatalf("expected exactly 2 Jasna telegram notifications, got %d", len(*msgs))
	}
}

func TestMultiAccountLowBalanceAndLabels(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	_, err := n.store.AddAccount(config.AccountProfile{
		ID:       "acc_b",
		Name:     "备用号B",
		Email:    "b@example.com",
		Color:    "sky",
		Enabled:  true,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Default account triggers low balance -> acc_b must NOT be suppressed by default account's cooldown.
	n.CheckLowBalanceForAccount("default", colab.UsageInfo{AccountID: "default", AccountName: "默认账号", Balance: 15, LowBalanceAlert: true})
	waitForMsgCount(t, msgs, mu, 1)

	n.CheckLowBalanceForAccount("acc_b", colab.UsageInfo{AccountID: "acc_b", AccountName: "备用号B", AccountEmail: "b@example.com", Balance: 12, LowBalanceAlert: true})
	waitForMsgCount(t, msgs, mu, 2)

	// Repeat for acc_b within cooldown must be suppressed.
	n.CheckLowBalanceForAccount("acc_b", colab.UsageInfo{AccountID: "acc_b", AccountName: "备用号B", Balance: 10, LowBalanceAlert: true})
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(*msgs) != 2 {
		t.Fatalf("expected 2 independent low-balance notifications, got %d", len(*msgs))
	}
	text, _ := (*msgs)[1].Body["text"].(string)
	if !strings.Contains(text, "备用号B") {
		t.Fatalf("expected second alert to include account label, got %q", text)
	}
}

func TestCheckSessionRuntimesMilestonesAndFinalCountdown(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	_, err := n.store.Update(func(c *config.AppConfig) {
		c.RuntimeAlertIntervalHours = 6
		c.Telegram.NotifyRuntimeAlert = true
	})
	if err != nil {
		t.Fatal(err)
	}

	baseCreated := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	now := baseCreated.Add(5*time.Hour + 59*time.Minute)
	n.nowFn = func() time.Time { return now }

	sess := colab.SessionInfo{
		Key:                     "g4-666",
		AccountID:               "default",
		AccountName:             "默认账号",
		AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		MaxRuntimeHours:         colab.ColabRuntimeHoursProPlus,
		Name:                    "g4-666",
		Endpoint:                "gpu-g4-ep1",
		Hardware:                "G4",
		CreatedAt:               &baseCreated,
	}

	// 5h59m: no alert
	if evs := n.CheckSessionRuntimes([]colab.SessionInfo{sess}); len(evs) != 0 {
		t.Fatalf("expected 0 alerts at 5h59m, got %+v", evs)
	}

	// 6h01m: 6h milestone ("info") -> shows remaining time (~17h 59m) rather than elapsed time
	now = baseCreated.Add(6*time.Hour + time.Minute)
	evs := n.CheckSessionRuntimes([]colab.SessionInfo{sess})
	if len(evs) != 1 || evs[0].AlertKind != "milestone" || evs[0].MilestoneHours != 6 || evs[0].Severity != "info" {
		t.Fatalf("unexpected 6h alert: %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 1)
	mu.Lock()
	firstText, _ := (*msgs)[0].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(firstText, "剩余使用时间") || !strings.Contains(firstText, "17h 59m") || strings.Contains(firstText, "已运行时长") {
		t.Fatalf("expected 6h alert to focus on 剩余使用时间 (17h 59m) without 已运行时长, got: %s", firstText)
	}

	// 6h30m: deduplicated
	now = baseCreated.Add(6*time.Hour + 30*time.Minute)
	if evs := n.CheckSessionRuntimes([]colab.SessionInfo{sess}); len(evs) != 0 {
		t.Fatalf("expected deduplication at 6h30m, got %+v", evs)
	}

	// Simulate restart: create a new TelegramNotifier sharing the same store dir.
	nRestarted := NewTelegramNotifier(n.store, nil)
	nRestarted.httpClientOverride = n.httpClientOverride
	now = baseCreated.Add(7 * time.Hour)
	nRestarted.nowFn = func() time.Time { return now }
	if evs := nRestarted.CheckSessionRuntimes([]colab.SessionInfo{sess}); len(evs) != 0 {
		t.Fatalf("expected persisted milestone to survive restart, got %+v", evs)
	}

	// 12h05m: 12h milestone ("warning")
	now = baseCreated.Add(12*time.Hour + 5*time.Minute)
	evs = nRestarted.CheckSessionRuntimes([]colab.SessionInfo{sess})
	if len(evs) != 1 || evs[0].AlertKind != "milestone" || evs[0].MilestoneHours != 12 || evs[0].Severity != "warning" {
		t.Fatalf("unexpected 12h alert: %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 2)

	// 18h05m: 18h milestone ("critical")
	now = baseCreated.Add(18*time.Hour + 5*time.Minute)
	evs = nRestarted.CheckSessionRuntimes([]colab.SessionInfo{sess})
	if len(evs) != 1 || evs[0].AlertKind != "milestone" || evs[0].MilestoneHours != 18 || evs[0].Severity != "critical" {
		t.Fatalf("unexpected 18h alert: %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 3)

	// 23h29m: before final 30m window -> no alert
	now = baseCreated.Add(23*time.Hour + 29*time.Minute)
	if evs := nRestarted.CheckSessionRuntimes([]colab.SessionInfo{sess}); len(evs) != 0 {
		t.Fatalf("expected no alert at 23h29m, got %+v", evs)
	}

	// 23h30m: final 30-minute countdown alert ("final_countdown", "critical")
	now = baseCreated.Add(23*time.Hour + 30*time.Minute)
	evs = nRestarted.CheckSessionRuntimes([]colab.SessionInfo{sess})
	if len(evs) != 1 || evs[0].AlertKind != "final_countdown" || evs[0].FinalLeadMinutes != 30 || evs[0].Severity != "critical" {
		t.Fatalf("unexpected final 30m alert: %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 4)
	mu.Lock()
	finalText, _ := (*msgs)[3].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(finalText, "剩余不足 30 分钟") || !strings.Contains(finalText, "剩余使用时间") || strings.Contains(finalText, "已运行时长") {
		t.Fatalf("expected final alert text to mention 剩余不足 30 分钟 and 剩余使用时间, got: %s", finalText)
	}

	// 23h45m, after another restart, and 24h01m: must NOT duplicate or emit 24h milestone
	nRestarted2 := NewTelegramNotifier(n.store, nil)
	nRestarted2.httpClientOverride = n.httpClientOverride
	now = baseCreated.Add(23*time.Hour + 45*time.Minute)
	nRestarted2.nowFn = func() time.Time { return now }
	if evs := nRestarted2.CheckSessionRuntimes([]colab.SessionInfo{sess}); len(evs) != 0 {
		t.Fatalf("expected persisted final_alert_sent to suppress repeat at 23h45m, got %+v", evs)
	}
	now = baseCreated.Add(24*time.Hour + time.Minute)
	if evs := nRestarted2.CheckSessionRuntimes([]colab.SessionInfo{sess}); len(evs) != 0 {
		t.Fatalf("expected no duplicate 24h milestone after final_countdown, got %+v", evs)
	}

	// Fresh session first observed inside final 30m window emits only 1 final_countdown alert (no double alert).
	freshCreated := now.Add(-23*time.Hour - 35*time.Minute)
	freshSess := colab.SessionInfo{
		Key:                     "g4-fresh",
		Name:                    "g4-fresh",
		AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		MaxRuntimeHours:         colab.ColabRuntimeHoursProPlus,
		Endpoint:                "gpu-g4-fresh",
		Hardware:                "G4",
		CreatedAt:               &freshCreated,
	}
	evs = nRestarted2.CheckSessionRuntimes([]colab.SessionInfo{sess, freshSess})
	if len(evs) != 1 || evs[0].AlertKind != "final_countdown" || evs[0].SessionName != "g4-fresh" {
		t.Fatalf("expected single final_countdown alert for fresh session in final 30m, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 5)

	// When NotifyRuntimeAlert=false, SSE event is still returned but Telegram message is NOT sent.
	if _, err := nRestarted2.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyRuntimeAlert = false
	}); err != nil {
		t.Fatal(err)
	}
	lateCreated := now.Add(-6*time.Hour - 10*time.Minute)
	lateSess := colab.SessionInfo{
		Key:                     "t4-quiet",
		Name:                    "t4-quiet",
		AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		MaxRuntimeHours:         colab.ColabRuntimeHoursProPlus,
		Endpoint:                "gpu-t4-quiet",
		Hardware:                "T4",
		CreatedAt:               &lateCreated,
	}
	evs = nRestarted2.CheckSessionRuntimes([]colab.SessionInfo{sess, freshSess, lateSess})
	if len(evs) != 1 || evs[0].SessionName != "t4-quiet" {
		t.Fatalf("expected SSE event even with Telegram toggle off, got %+v", evs)
	}
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	msgCountAfterQuiet := len(*msgs)
	mu.Unlock()
	if msgCountAfterQuiet != 5 {
		t.Fatalf("expected no Telegram sent when NotifyRuntimeAlert=false, got %d messages", msgCountAfterQuiet)
	}

	// When RuntimeAlertIntervalHours=0, no alerts are emitted.
	if _, err := nRestarted2.store.Update(func(c *config.AppConfig) {
		c.RuntimeAlertIntervalHours = 0
	}); err != nil {
		t.Fatal(err)
	}
	veryOld := now.Add(-23*time.Hour - 40*time.Minute)
	disabledSess := colab.SessionInfo{
		Key:                     "t4-disabled",
		Name:                    "t4-disabled",
		AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		MaxRuntimeHours:         colab.ColabRuntimeHoursProPlus,
		Endpoint:                "gpu-t4-disabled",
		Hardware:                "T4",
		CreatedAt:               &veryOld,
	}
	if evs := nRestarted2.CheckSessionRuntimes([]colab.SessionInfo{disabledSess}); len(evs) != 0 {
		t.Fatalf("expected 0 alerts when RuntimeAlertIntervalHours=0, got %+v", evs)
	}

	// Simulate transient network drop / partial multi-account timeout:
	// session disappears briefly, then returns 1 minute later -> must NOT clear dedupe state or re-alert.
	now = now.Add(time.Minute)
	if evs := nRestarted2.CheckSessionRuntimes(nil); len(evs) != 0 {
		t.Fatalf("expected no alerts on empty session poll, got %+v", evs)
	}
	now = now.Add(time.Minute)
	if evs := nRestarted2.CheckSessionRuntimes([]colab.SessionInfo{sess, freshSess}); len(evs) != 0 {
		t.Fatalf("expected transient disappearance not to trigger duplicate alert, got %+v", evs)
	}
	nRestarted2.mu.Lock()
	if !nRestarted2.finalRuntimeAlertSent[sess.Endpoint] || nRestarted2.lastRuntimeMilestone[sess.Endpoint] < 18 {
		nRestarted2.mu.Unlock()
		t.Fatalf("expected dedupe state to be preserved across transient drop")
	}
	nRestarted2.mu.Unlock()

	// When sessions disappear past retention (48h), state cleans up milestones, final_alert_sent & last_seen_at.
	if _, err := nRestarted2.store.Update(func(c *config.AppConfig) {
		c.RuntimeAlertIntervalHours = 6
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(RuntimeAlertStateRetention + time.Hour)
	nRestarted2.CheckSessionRuntimes(nil)
	nRestarted2.mu.Lock()
	mLen := len(nRestarted2.lastRuntimeMilestone)
	fLen := len(nRestarted2.finalRuntimeAlertSent)
	sLen := len(nRestarted2.runtimeLastSeen)
	nRestarted2.mu.Unlock()
	if mLen != 0 || fLen != 0 || sLen != 0 {
		t.Fatalf("expected stale runtime alert state cleaned up after retention, got milestones=%d final=%d seen=%d", mLen, fLen, sLen)
	}
}

func TestCheckSessionRuntimesProConfigurableLimit(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	if _, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyRuntimeAlert = true
		c.RuntimeAlertIntervalHours = 2
	}); err != nil {
		t.Fatal(err)
	}

	baseCreated := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	now := baseCreated.Add(2*time.Hour + time.Minute)
	n.nowFn = func() time.Time { return now }

	proSess := colab.SessionInfo{
		Key:                     "acc_pro::l4-pro",
		AccountID:               "acc_pro",
		AccountName:             "Pro账号",
		AccountSubscriptionTier: colab.SubscriptionTierPro,
		Name:                    "l4-pro",
		Endpoint:                "gpu-l4-pro-1",
		Hardware:                "L4",
		CreatedAt:               &baseCreated,
	}

	// 1. At 2h01m on a default 4h Pro session -> 1h 59m remaining, warning severity (<= 2h = half of 4h).
	evs := n.CheckSessionRuntimes([]colab.SessionInfo{proSess})
	if len(evs) != 1 || evs[0].AlertKind != "milestone" || evs[0].MaxRuntimeHours != 4 || evs[0].Severity != "warning" {
		t.Fatalf("expected 4h warning alert at 2h01m, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 1)
	mu.Lock()
	firstText, _ := (*msgs)[0].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(firstText, "1h 59m") || !strings.Contains(firstText, "4 小时") || strings.Contains(firstText, "24") {
		t.Fatalf("expected Pro 2h01m message to show 1h 59m and 4h cap without 24h, got: %s", firstText)
	}

	// 2. With 1h interval at 3h01m -> 59m remaining, critical severity (<= 1h = quarter of 4h).
	if _, err := n.store.Update(func(c *config.AppConfig) {
		c.RuntimeAlertIntervalHours = 1
	}); err != nil {
		t.Fatal(err)
	}
	now = baseCreated.Add(3*time.Hour + time.Minute)
	evs = n.CheckSessionRuntimes([]colab.SessionInfo{proSess})
	if len(evs) != 1 || evs[0].MilestoneHours != 3 || evs[0].Severity != "critical" || evs[0].MaxRuntimeHours != 4 {
		t.Fatalf("expected 3h critical alert for 4h Pro session, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 2)

	// 3. At 3h30m -> final 30m countdown alert citing 4h cap.
	now = baseCreated.Add(3*time.Hour + 30*time.Minute)
	evs = n.CheckSessionRuntimes([]colab.SessionInfo{proSess})
	if len(evs) != 1 || evs[0].AlertKind != "final_countdown" || evs[0].MaxRuntimeHours != 4 {
		t.Fatalf("expected final_countdown at 3h30m for 4h Pro session, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 3)
	mu.Lock()
	finalText, _ := (*msgs)[2].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(finalText, "4 小时") || strings.Contains(finalText, "24") {
		t.Fatalf("expected Pro final_countdown message to cite 4 小时 without 24, got: %s", finalText)
	}

	// 4. At 4h01m -> no duplicate milestone.
	now = baseCreated.Add(4*time.Hour + time.Minute)
	if evs := n.CheckSessionRuntimes([]colab.SessionInfo{proSess}); len(evs) != 0 {
		t.Fatalf("expected no duplicate alert at 4h01m, got %+v", evs)
	}

	// 5. Unknown tier defaults to 4h cap as well.
	unknownCreated := now.Add(-3*time.Hour - 40*time.Minute)
	unknownSess := colab.SessionInfo{
		Key:       "unknown-1",
		Name:      "unknown-1",
		Endpoint:  "gpu-unknown-1",
		Hardware:  "T4",
		CreatedAt: &unknownCreated,
	}
	evs = n.CheckSessionRuntimes([]colab.SessionInfo{proSess, unknownSess})
	if len(evs) != 1 || evs[0].AlertKind != "final_countdown" || evs[0].MaxRuntimeHours != 4 {
		t.Fatalf("expected unknown-tier session to default to 4h final_countdown, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 4)

	// 6. User-configured fractional Pro limit (3.5h) and custom Pro+ limit (20h).
	if _, err := n.store.Update(func(c *config.AppConfig) {
		c.ColabRuntimeHoursPro = 3.5
		c.ColabRuntimeHoursProPlus = 20
		c.RuntimeAlertIntervalHours = 1
	}); err != nil {
		t.Fatal(err)
	}
	fracCreated := baseCreated
	now = fracCreated.Add(2*time.Hour + time.Minute)
	fracSess := colab.SessionInfo{
		Key:                     "acc_pro::l4-frac",
		AccountID:               "acc_pro",
		AccountSubscriptionTier: colab.SubscriptionTierPro,
		Name:                    "l4-frac",
		Endpoint:                "gpu-l4-frac-1",
		Hardware:                "L4",
		CreatedAt:               &fracCreated,
	}
	evs = n.CheckSessionRuntimes([]colab.SessionInfo{fracSess})
	if len(evs) != 1 || evs[0].AlertKind != "milestone" || evs[0].MaxRuntimeHours != 3.5 || evs[0].Severity != "warning" {
		t.Fatalf("expected 3.5h warning alert at 2h01m, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 5)
	mu.Lock()
	fracWarnText, _ := (*msgs)[4].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(fracWarnText, "1h 29m") || !strings.Contains(fracWarnText, "3.5 小时") {
		t.Fatalf("expected 3.5h warning text to cite 1h 29m and 3.5 小时, got: %s", fracWarnText)
	}

	// At 3h00m on 3.5h limit -> final 30m countdown citing 3.5 小时.
	now = fracCreated.Add(3 * time.Hour)
	evs = n.CheckSessionRuntimes([]colab.SessionInfo{fracSess})
	if len(evs) != 1 || evs[0].AlertKind != "final_countdown" || evs[0].MaxRuntimeHours != 3.5 {
		t.Fatalf("expected final_countdown at 3h00m for 3.5h Pro session, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 6)
	mu.Lock()
	fracFinalText, _ := (*msgs)[5].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(fracFinalText, "3.5 小时") {
		t.Fatalf("expected 3.5h final_countdown text to cite 3.5 小时, got: %s", fracFinalText)
	}

	// Custom Pro+ limit 20h -> at 19h35m emits final_countdown with MaxRuntimeHours=20.
	proPlusCreated := now.Add(-19*time.Hour - 35*time.Minute)
	proPlusSess := colab.SessionInfo{
		Key:                     "acc_plus::a100",
		AccountID:               "acc_plus",
		AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		Name:                    "a100",
		Endpoint:                "gpu-a100-custom",
		Hardware:                "A100",
		CreatedAt:               &proPlusCreated,
	}
	evs = n.CheckSessionRuntimes([]colab.SessionInfo{proPlusSess})
	if len(evs) != 1 || evs[0].AlertKind != "final_countdown" || evs[0].MaxRuntimeHours != 20 {
		t.Fatalf("expected custom 20h Pro+ session final_countdown, got %+v", evs)
	}
	waitForMsgCount(t, msgs, mu, 7)
}

func TestNotifyJasnaRunAndTrialEventsAndNodeLabels(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	_, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
		c.Telegram.NotifyJasnaFailed = true
		c.LocalNode.Enabled = true
		c.LocalNode.Name = "本机工作站"
		c.SSHNodes = []config.SSHNodeConfig{{
			ID:      "gpu_box",
			Name:    "4090服务器",
			Enabled: true,
			Host:    "10.0.0.2",
			Port:    22,
			User:    "root",
		}}
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Formal run done & uploaded on SSH node -> displays SSH node name without Colab account line
	n.NotifyJasnaEvent("done", "ssh::gpu_box", "mt_run1", "LTX Top Quality · clip.mp4", "输出文件: /out/clip.mp4")
	waitForMsgCount(t, msgs, mu, 1)
	n.NotifyJasnaEvent("uploaded", "ssh::gpu_box", "mt_run1", "LTX Top Quality · clip.mp4", "r2:bucket/clip.bin")
	waitForMsgCount(t, msgs, mu, 2)

	// 2. Trial done & failed on Local / Colab nodes
	n.NotifyJasnaEvent("trial_done", "local::host", "mt_trial1", "LTX Top Quality · test.mp4", "模式: 试用测速")
	waitForMsgCount(t, msgs, mu, 3)
	n.NotifyJasnaEvent("trial_failed", "default::259bf0", "mt_trial2", "LTX Top Quality · bad.mp4", "CUDA OOM")
	waitForMsgCount(t, msgs, mu, 4)

	// 3. Toggle gating: NotifyJasnaDone=false blocks both done and trial_done; NotifyJasnaFailed=false blocks trial_failed
	if _, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = false
		c.Telegram.NotifyJasnaFailed = false
	}); err != nil {
		t.Fatal(err)
	}
	n.NotifyJasnaEvent("trial_done", "local::host", "mt_trial3", "LTX", "ok")
	n.NotifyJasnaEvent("trial_failed", "ssh::gpu_box", "mt_trial4", "LTX", "err")
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(*msgs) != 4 {
		t.Fatalf("expected 4 messages after toggle gating, got %d", len(*msgs))
	}
	t0, _ := (*msgs)[0].Body["text"].(string)
	if !strings.Contains(t0, "Jasna LTX 视频修复完成") || !strings.Contains(t0, "4090服务器") || strings.Contains(t0, "账号：") {
		t.Fatalf("unexpected SSH run done text: %q", t0)
	}
	t1, _ := (*msgs)[1].Body["text"].(string)
	if !strings.Contains(t1, "Jasna 成品已自动上传/归档") || strings.Contains(t1, "Google Drive") {
		t.Fatalf("unexpected multi-cloud uploaded text: %q", t1)
	}
	t2, _ := (*msgs)[2].Body["text"].(string)
	if !strings.Contains(t2, "Jasna LTX 试用测速完成") || !strings.Contains(t2, "本机工作站") || strings.Contains(t2, "账号：") {
		t.Fatalf("unexpected local trial_done text: %q", t2)
	}
	t3, _ := (*msgs)[3].Body["text"].(string)
	if !strings.Contains(t3, "Jasna LTX 试用测速失败") || !strings.Contains(t3, "259bf0") || !strings.Contains(t3, "账号：") {
		t.Fatalf("unexpected colab trial_failed text: %q", t3)
	}
}

func TestNotifyJasnaLocalOnlyReminder(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	_, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
		c.SSHNodes = []config.SSHNodeConfig{{
			ID:      "gpu_box",
			Name:    "4090服务器",
			Enabled: true,
			Host:    "10.0.0.2",
			Port:    22,
			User:    "root",
		}}
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Colab local-only completion emits red marker, [仅保留本地 · 未上传], upload dir line, and Colab reclamation reminder
	n.NotifyJasnaEvent("done_local_only", "default::colab_g4", "mt_local1", "LTX Top Quality · clip.mp4",
		"节点: colab_g4\n输出文件: /content/out/clip.mp4\n上传目录: 仅保留本地（未上传云端）\n总耗时: 2分10秒")
	waitForMsgCount(t, msgs, mu, 1)

	// 2. SSH local-only completion emits red marker and non-Colab reminder without duplicating node line
	n.NotifyJasnaEvent("done_local_only", "ssh::gpu_box", "mt_local2", "LTX Top Quality · clip2.mp4",
		"节点: 4090服务器\n输出文件: /root/out/clip2.mp4\n上传目录: 仅保留本地（未上传云端）")
	waitForMsgCount(t, msgs, mu, 2)

	// 3. Multiline uploaded run formats structured lines cleanly
	n.NotifyJasnaEvent("done", "ssh::gpu_box", "mt_up1", "LTX Top Quality · clip3.mp4",
		"节点: 4090服务器\n输出文件: /root/out/clip3.mp4\n上传目录: r2:bucket/clip3.mp4\n总耗时: 1分5秒")
	waitForMsgCount(t, msgs, mu, 3)

	mu.Lock()
	defer mu.Unlock()
	colabText, _ := (*msgs)[0].Body["text"].(string)
	if !strings.Contains(colabText, "🔴") ||
		!strings.Contains(colabText, "[仅保留本地 · 未上传]") ||
		!strings.Contains(colabText, "上传目录") ||
		!strings.Contains(colabText, "仅保留本地（未上传云端）") ||
		!strings.Contains(colabText, "设备回收后将丢失") {
		t.Fatalf("unexpected Colab done_local_only notification text: %q", colabText)
	}

	sshText, _ := (*msgs)[1].Body["text"].(string)
	if !strings.Contains(sshText, "🔴") ||
		!strings.Contains(sshText, "[仅保留本地 · 未上传]") ||
		!strings.Contains(sshText, "请确认保存位置") ||
		strings.Contains(sshText, "• 节点：4090服务器") {
		t.Fatalf("unexpected SSH done_local_only notification text: %q", sshText)
	}

	uploadedDoneText, _ := (*msgs)[2].Body["text"].(string)
	if !strings.Contains(uploadedDoneText, "• 上传目录：<code>r2:bucket/clip3.mp4</code>") ||
		strings.Contains(uploadedDoneText, "[仅保留本地") {
		t.Fatalf("unexpected multiline done notification text: %q", uploadedDoneText)
	}
}
