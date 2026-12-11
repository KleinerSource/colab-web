package notify

import (
	"context"
	"encoding/json"
	"fmt"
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
	deadline := time.Now().Add(5 * time.Second)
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

func TestLowBalanceAlertOnceAndReset(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	now := time.Date(2026, 12, 11, 4, 17, 0, 0, time.UTC)
	n.nowFn = func() time.Time { return now }

	// 1st alert triggers when balance <= threshold AND active assignments are consuming compute units
	n.CheckLowBalance(colab.UsageInfo{
		Balance:           27.92,
		UsageRateHourly:   24.70,
		ActiveAssignments: 2,
		LowBalanceAlert:   true,
	})
	waitForMsgCount(t, msgs, mu, 1)

	// Subsequent drops within the same low-balance episode (even hours later) must NOT resend
	now = now.Add(2 * time.Hour)
	n.CheckLowBalance(colab.UsageInfo{
		Balance:           3.26,
		UsageRateHourly:   24.70,
		ActiveAssignments: 2,
		LowBalanceAlert:   true,
	})
	n.CheckLowBalance(colab.UsageInfo{
		Balance:           0,
		UsageRateHourly:   0,
		ActiveAssignments: 0,
		LowBalanceAlert:   true,
	})
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	if len(*msgs) != 1 {
		mu.Unlock()
		t.Fatalf("expected only 1 alert during low-balance episode, got %d", len(*msgs))
	}
	mu.Unlock()

	// Simulated server restart preserves persisted sent state and continues suppressing duplicates
	nRestart := NewTelegramNotifier(n.store, nil)
	nRestart.httpClientOverride = n.httpClientOverride
	nRestart.CheckLowBalance(colab.UsageInfo{
		Balance:           1.50,
		UsageRateHourly:   12.0,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	if len(*msgs) != 1 {
		mu.Unlock()
		t.Fatalf("expected persisted suppression after restart, got %d", len(*msgs))
	}
	mu.Unlock()

	// Recovery above threshold resets persisted state; next drop while consuming alerts once again
	nRestart.CheckLowBalance(colab.UsageInfo{Balance: 100, LowBalanceAlert: false})
	nRestart.CheckLowBalance(colab.UsageInfo{
		Balance:           10,
		UsageRateHourly:   5.0,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
	waitForMsgCount(t, msgs, mu, 2)
}

func TestLowBalanceFiltersDisabledAndIdleAccounts(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)

	_, err := n.store.AddAccount(config.AccountProfile{
		ID:       "acc_disabled",
		Name:     "已禁用账号",
		Email:    "disabled@example.com",
		Color:    "slate",
		Enabled:  false,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = n.store.AddAccount(config.AccountProfile{
		ID:       "acc_active",
		Name:     "王总",
		Email:    "active@example.com",
		Color:    "amber",
		Enabled:  true,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Disabled account must never alert even if consuming compute units
	n.CheckLowBalanceForAccount("acc_disabled", colab.UsageInfo{
		AccountID:         "acc_disabled",
		AccountName:       "已禁用账号",
		Balance:           5,
		UsageRateHourly:   24.7,
		ActiveAssignments: 2,
		LowBalanceAlert:   true,
	})

	// Unknown / deleted account must not alert
	n.CheckLowBalanceForAccount("acc_missing", colab.UsageInfo{
		AccountID:         "acc_missing",
		AccountName:       "未知账号",
		Balance:           5,
		UsageRateHourly:   10,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})

	// Enabled account with 0 active assignments or 0 usage rate (not consuming balance) must not alert
	n.CheckLowBalanceForAccount("acc_active", colab.UsageInfo{
		AccountID:         "acc_active",
		AccountName:       "王总",
		AccountEmail:      "active@example.com",
		Balance:           10,
		UsageRateHourly:   0,
		ActiveAssignments: 0,
		LowBalanceAlert:   true,
	})
	n.CheckLowBalanceForAccount("acc_active", colab.UsageInfo{
		AccountID:         "acc_active",
		AccountName:       "王总",
		AccountEmail:      "active@example.com",
		Balance:           10,
		UsageRateHourly:   0,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	if len(*msgs) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 messages for disabled/idle accounts, got %d", len(*msgs))
	}
	mu.Unlock()

	// Once enabled account starts consuming compute units while still low balance, alert fires once
	n.CheckLowBalanceForAccount("acc_active", colab.UsageInfo{
		AccountID:         "acc_active",
		AccountName:       "王总",
		AccountEmail:      "active@example.com",
		Balance:           9.5,
		UsageRateHourly:   12.35,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
	waitForMsgCount(t, msgs, mu, 1)

	// Further drops while active or dropping to 0 assignments stay silent
	n.CheckLowBalanceForAccount("acc_active", colab.UsageInfo{
		AccountID:         "acc_active",
		AccountName:       "王总",
		AccountEmail:      "active@example.com",
		Balance:           3.26,
		UsageRateHourly:   24.70,
		ActiveAssignments: 2,
		LowBalanceAlert:   true,
	})
	n.CheckLowBalanceForAccount("acc_active", colab.UsageInfo{
		AccountID:         "acc_active",
		AccountName:       "王总",
		AccountEmail:      "active@example.com",
		Balance:           0,
		UsageRateHourly:   0,
		ActiveAssignments: 0,
		LowBalanceAlert:   true,
	})
	time.Sleep(80 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(*msgs) != 1 {
		t.Fatalf("expected exactly 1 low-balance notification for acc_active, got %d", len(*msgs))
	}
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

	// Default account triggers low balance -> acc_b must NOT be suppressed by default account's alert state.
	n.CheckLowBalanceForAccount("default", colab.UsageInfo{
		AccountID:         "default",
		AccountName:       "默认账号",
		Balance:           15,
		UsageRateHourly:   2.5,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
	waitForMsgCount(t, msgs, mu, 1)

	n.CheckLowBalanceForAccount("acc_b", colab.UsageInfo{
		AccountID:         "acc_b",
		AccountName:       "备用号B",
		AccountEmail:      "b@example.com",
		Balance:           12,
		UsageRateHourly:   2.5,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
	waitForMsgCount(t, msgs, mu, 2)

	// Repeat for acc_b must be suppressed.
	n.CheckLowBalanceForAccount("acc_b", colab.UsageInfo{
		AccountID:         "acc_b",
		AccountName:       "备用号B",
		Balance:           10,
		UsageRateHourly:   2.5,
		ActiveAssignments: 1,
		LowBalanceAlert:   true,
	})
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
		!strings.Contains(colabText, "• 输出文件：<code>/content/out/clip.mp4</code>") ||
		!strings.Contains(colabText, "上传目录") ||
		!strings.Contains(colabText, "仅保留本地（未上传云端）") ||
		!strings.Contains(colabText, "设备回收后将丢失") {
		t.Fatalf("unexpected Colab done_local_only notification text: %q", colabText)
	}

	sshText, _ := (*msgs)[1].Body["text"].(string)
	if !strings.Contains(sshText, "🔴") ||
		!strings.Contains(sshText, "[仅保留本地 · 未上传]") ||
		!strings.Contains(sshText, "• 输出文件：<code>/root/out/clip2.mp4</code>") ||
		!strings.Contains(sshText, "请确认保存位置") ||
		strings.Contains(sshText, "• 节点：4090服务器") {
		t.Fatalf("unexpected SSH done_local_only notification text: %q", sshText)
	}

	uploadedDoneText, _ := (*msgs)[2].Body["text"].(string)
	if !strings.Contains(uploadedDoneText, "• 上传目录：<code>r2:bucket/clip3.mp4</code>") ||
		strings.Contains(uploadedDoneText, "输出文件") ||
		strings.Contains(uploadedDoneText, "/root/out/clip3.mp4") ||
		strings.Contains(uploadedDoneText, "[仅保留本地") {
		t.Fatalf("unexpected multiline done notification text: %q", uploadedDoneText)
	}
}

func TestNotifyJasnaReturnBoolAndSingleLineStructuredDetail(t *testing.T) {
	n, msgs, mu := setupMockTelegram(t, nil)
	_, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
	})
	if err != nil {
		t.Fatal(err)
	}

	if ok := n.NotifyJasnaEvent("done", "ssh::gpu_box", "mt_single1", "LTX Top Quality · single.mp4", "上传目录: /content/drive/MyDrive/Jasna/output/single.mp4"); !ok {
		t.Fatalf("expected NotifyJasnaEvent to return true when enabled")
	}
	waitForMsgCount(t, msgs, mu, 1)

	if _, err := n.store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = false
	}); err != nil {
		t.Fatal(err)
	}
	if ok := n.NotifyJasnaEvent("done", "ssh::gpu_box", "mt_single2", "LTX Top Quality · gated.mp4", "上传目录: r2:bucket/gated.mp4"); ok {
		t.Fatalf("expected NotifyJasnaEvent to return false when toggle is disabled")
	}
	if ok := n.NotifyJasnaEvent("uploaded", "ssh::gpu_box", "mt_single2", "LTX Top Quality · gated.mp4", "r2:bucket/gated.mp4"); !ok {
		t.Fatalf("expected fallback uploaded NotifyJasnaEvent to return true")
	}
	waitForMsgCount(t, msgs, mu, 2)

	mu.Lock()
	defer mu.Unlock()
	t0, _ := (*msgs)[0].Body["text"].(string)
	if !strings.Contains(t0, "• 上传目录：<code>/content/drive/MyDrive/Jasna/output/single.mp4</code>") ||
		strings.Contains(t0, "详情：") {
		t.Fatalf("expected single-line structured 上传目录 formatting, got: %q", t0)
	}
	t1, _ := (*msgs)[1].Body["text"].(string)
	if !strings.Contains(t1, "Jasna 成品已自动上传/归档") || !strings.Contains(t1, "• 上传目录：<code>r2:bucket/gated.mp4</code>") {
		t.Fatalf("unexpected fallback uploaded notification text: %q", t1)
	}
}

func TestTaskProgressBoardLifecycleCreateEditAndFinalize(t *testing.T) {
	var nextMsgID int64 = 100
	n, msgs, mu := setupMockTelegram(t, nil)
	// Override mock handler via a dedicated httptest server that returns incrementing message_id values.
	var customMu sync.Mutex
	var customMsgs []capturedMsg
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		customMu.Lock()
		customMsgs = append(customMsgs, capturedMsg{Path: r.URL.Path, Body: body})
		var respID int64
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			nextMsgID++
			respID = nextMsgID
		} else {
			if mid, ok := body["message_id"].(float64); ok {
				respID = int64(mid)
			}
		}
		customMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"message_id": respID,
			},
		})
	}))
	defer srv.Close()
	_, _ = n.store.Update(func(c *config.AppConfig) {
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyTaskProgress = true
		c.Telegram.TaskProgressIntervalSec = 15
	})
	n.httpClientOverride = srv.Client()
	n.progressBoard.minIntervalOverride = 40 * time.Millisecond
	n.progressBoard.immediateFloor = 15 * time.Millisecond
	n.progressBoard.finalizeGrace = 50 * time.Millisecond
	defer n.Shutdown()
	_ = msgs
	_ = mu

	// 1. Empty items (e.g. only denoising tasks running) should remain completely silent.
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 3, Running: 1, Pending: 1, Succeeded: 1},
		Items:   nil,
	})
	time.Sleep(60 * time.Millisecond)
	customMu.Lock()
	if len(customMsgs) != 0 {
		customMu.Unlock()
		t.Fatalf("expected 0 messages when no exporting/uploading tasks exist")
	}
	customMu.Unlock()

	// 2. Task enters exporting -> sends initial board via sendMessage.
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 3, Running: 1, Pending: 1, Succeeded: 1, Exporting: 1},
		Items: []TaskProgressItem{{
			ID:            "mt_1",
			Title:         "clip_01.mp4",
			NodeSession:   "ssh::gpu_box",
			NodeName:      "4090服务器",
			Stage:         "exporting",
			StageProgress: 45.5,
			ProgressText:  "进度 91/200 | 2.5it/s",
		}},
	})
	waitForMsgCount(t, &customMsgs, &customMu, 1)

	// 3. Task transitions to uploading -> edits message_id 101 in place.
	time.Sleep(25 * time.Millisecond)
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 3, Running: 1, Pending: 1, Succeeded: 1, Uploading: 1},
		Items: []TaskProgressItem{{
			ID:            "mt_1",
			Title:         "clip_01.mp4",
			NodeSession:   "ssh::gpu_box",
			NodeName:      "4090服务器",
			Stage:         "uploading",
			StageProgress: 68.0,
			ProgressText:  "已上传 816 MiB / 1.2 GiB | 速度 32.5 MiB/s | ETA 12s",
			UploadMode:    "rclone",
			UploadDest:    "gdrive:Jasna/output",
		}},
	})
	waitForMsgCount(t, &customMsgs, &customMu, 2)

	// 4. Another progress update within same stage edits after interval.
	time.Sleep(50 * time.Millisecond)
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 3, Running: 1, Pending: 1, Succeeded: 1, Uploading: 1},
		Items: []TaskProgressItem{{
			ID:            "mt_1",
			Title:         "clip_01.mp4",
			NodeSession:   "ssh::gpu_box",
			NodeName:      "4090服务器",
			Stage:         "uploading",
			StageProgress: 92.0,
			ProgressText:  "已上传 1.1 GiB / 1.2 GiB | 速度 35.0 MiB/s | ETA 3s",
			UploadMode:    "rclone",
			UploadDest:    "gdrive:Jasna/output",
		}},
	})
	waitForMsgCount(t, &customMsgs, &customMu, 3)

	// 5. Drops to 0 active exporting/uploading tasks -> finalizes same message after grace.
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 3, Running: 0, Pending: 1, Succeeded: 2},
		Items:   nil,
	})
	waitForMsgCount(t, &customMsgs, &customMu, 4)

	// 6. Next wave starts a brand new sendMessage (message_id 102).
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 3, Running: 1, Pending: 0, Succeeded: 2, Exporting: 1},
		Items: []TaskProgressItem{{
			ID:            "mt_2",
			Title:         "clip_02.mp4",
			NodeName:      "4090服务器",
			Stage:         "exporting",
			StageProgress: 12.0,
		}},
	})
	waitForMsgCount(t, &customMsgs, &customMu, 5)

	customMu.Lock()
	defer customMu.Unlock()
	if !strings.HasSuffix(customMsgs[0].Path, "/sendMessage") {
		t.Fatalf("expected msg[0] sendMessage, got %s", customMsgs[0].Path)
	}
	for _, idx := range []int{1, 2, 3} {
		if !strings.HasSuffix(customMsgs[idx].Path, "/editMessageText") {
			t.Fatalf("expected msg[%d] editMessageText, got %s", idx, customMsgs[idx].Path)
		}
		if mid, _ := customMsgs[idx].Body["message_id"].(float64); int64(mid) != 101 {
			t.Fatalf("expected msg[%d] to edit message_id 101, got %v", idx, mid)
		}
	}
	if !strings.HasSuffix(customMsgs[4].Path, "/sendMessage") {
		t.Fatalf("expected msg[4] new wave sendMessage, got %s", customMsgs[4].Path)
	}

	txt1, _ := customMsgs[1].Body["text"].(string)
	if !strings.Contains(txt1, "68.0%") || !strings.Contains(txt1, "gdrive:Jasna/output") || !strings.Contains(txt1, "32.5 MiB/s") {
		t.Fatalf("expected uploading edit text to include percent, dest, and speed, got: %s", txt1)
	}
	txt3, _ := customMsgs[3].Body["text"].(string)
	if !strings.Contains(txt3, "Jasna 导出与上传进度汇总") || !strings.Contains(txt3, "排队中") {
		t.Fatalf("expected final edit text to show summary, got: %s", txt3)
	}

	// Routine intermediate edits must NOT spam Records() (only create + finalize + 2nd wave create = 3 records).
	recs := n.Records()
	if len(recs) != 3 {
		t.Fatalf("expected exactly 3 audit records (create, finalize, create), got %d: %+v", len(recs), recs)
	}
}

func TestTaskProgressBoardThrottleCoalesceAndDedupe(t *testing.T) {
	var mu sync.Mutex
	var msgs []capturedMsg
	var nextID int64 = 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		msgs = append(msgs, capturedMsg{Path: r.URL.Path, Body: body})
		var id int64
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			nextID++
			id = nextID
		} else if len(msgs) == 2 {
			// Simulate Telegram "message is not modified" on first edit
			mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
			return
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": id}})
	}))
	defer srv.Close()

	store, err := config.NewStore(filepath.Join(t.TempDir(), "cfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.Update(func(c *config.AppConfig) {
		c.Telegram.Enabled = true
		c.Telegram.BotToken = "123:TOK"
		c.Telegram.ChatID = "555"
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyTaskProgress = true
	})
	n := NewTelegramNotifier(store, nil)
	n.httpClientOverride = srv.Client()
	n.progressBoard.minIntervalOverride = 80 * time.Millisecond
	n.progressBoard.immediateFloor = 20 * time.Millisecond
	n.progressBoard.finalizeGrace = 500 * time.Millisecond
	defer n.Shutdown()

	snap := func(pct float64) TaskProgressSnapshot {
		return TaskProgressSnapshot{
			Summary: TaskProgressSummary{Total: 1, Running: 1, Uploading: 1},
			Items: []TaskProgressItem{{
				ID:            "t1",
				Title:         "video.mp4",
				NodeName:      "node1",
				Stage:         "uploading",
				StageProgress: pct,
				UploadMode:    "rclone",
				UploadDest:    "gdrive:out",
			}},
		}
	}

	// 1. Initial send (10%)
	n.UpdateTaskProgress(snap(10))
	waitForMsgCount(t, &msgs, &mu, 1)

	// 2. Identical snapshot should be deduplicated (no edit sent)
	time.Sleep(90 * time.Millisecond)
	n.UpdateTaskProgress(snap(10))
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	if len(msgs) != 1 {
		mu.Unlock()
		t.Fatalf("expected identical snapshot to skip edit, got %d requests", len(msgs))
	}
	mu.Unlock()

	// 3. Send 20% -> hits mocked "message is not modified" on edit #1 (handled as non-fatal no-op)
	n.UpdateTaskProgress(snap(20))
	waitForMsgCount(t, &msgs, &mu, 2)

	// 4. Burst of 3 updates inside 80ms interval -> coalesced into 1 trailing edit with 55.0%.
	n.UpdateTaskProgress(snap(35))
	n.UpdateTaskProgress(snap(45))
	n.UpdateTaskProgress(snap(55))
	waitForMsgCount(t, &msgs, &mu, 3)
	time.Sleep(110 * time.Millisecond)

	mu.Lock()
	if len(msgs) != 3 {
		mu.Unlock()
		t.Fatalf("expected coalesced trailing edit to emit 1 edit, got %d total msgs", len(msgs))
	}
	editTxt, _ := msgs[2].Body["text"].(string)
	mu.Unlock()
	if !strings.Contains(editTxt, "55.0%") {
		t.Fatalf("expected coalesced edit to contain latest 55.0%%, got: %s", editTxt)
	}
	// Verify "message is not modified" did NOT log an error audit record.
	for _, r := range n.Records() {
		if !r.Success {
			t.Fatalf("expected 'message is not modified' not to record failure, got %+v", r)
		}
	}
}

func TestTaskProgressBoardRecoveryRateLimitAndFormatting(t *testing.T) {
	var mu sync.Mutex
	var msgs []capturedMsg
	var nextID int64 = 300
	editCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		msgs = append(msgs, capturedMsg{Path: r.URL.Path, Body: body})
		isSend := strings.HasSuffix(r.URL.Path, "/sendMessage")
		if isSend {
			nextID++
			id := nextID
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": id}})
			return
		}
		editCalls++
		callNo := editCalls
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if callNo == 1 {
			// Simulate deleted message -> triggers automatic sendMessage recreation
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`))
			return
		}
		if callNo == 2 {
			// Simulate 429 rate limit with retry_after=1
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 1","parameters":{"retry_after":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":302}}`))
	}))
	defer srv.Close()

	store, err := config.NewStore(filepath.Join(t.TempDir(), "cfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.Update(func(c *config.AppConfig) {
		c.Telegram.Enabled = true
		c.Telegram.BotToken = "123:TOK"
		c.Telegram.ChatID = "555"
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyTaskProgress = true
	})
	n := NewTelegramNotifier(store, nil)
	n.httpClientOverride = srv.Client()
	n.progressBoard.minIntervalOverride = 30 * time.Millisecond
	n.progressBoard.immediateFloor = 10 * time.Millisecond
	n.progressBoard.finalizeGrace = 2 * time.Second
	defer n.Shutdown()

	// Build 12 items including HTML special chars, ffmpeg indeterminate exporting, and batch StageProgress
	items := make([]TaskProgressItem, 0, 12)
	items = append(items, TaskProgressItem{
		ID:               "b1",
		Title:            "batch_<1>&test",
		NodeName:         "gpu<0>",
		Stage:            "uploading",
		StageProgress:    77.5,
		BatchProgress:    44.0,
		TotalItems:       3,
		CompletedItems:   1,
		CurrentItemIndex: 1,
		CurrentItemName:  "ep<02>.mp4",
		UploadMode:       "rclone",
		UploadDest:       "r2:bucket/out",
		ProgressText:     "已上传 500 MiB / 645 MiB | 速度 20 MiB/s",
	})
	items = append(items, TaskProgressItem{
		ID:           "e1",
		Title:        "ffmpeg_export.mkv",
		NodeName:     "node2",
		Stage:        "exporting",
		ProgressText: "编码中 frame 1200 | 45.2 fps | 00:00:48 | 1.5x",
	})
	for i := 0; i < 10; i++ {
		items = append(items, TaskProgressItem{
			ID:            fmt.Sprintf("extra_%d", i),
			Title:         fmt.Sprintf("clip_%d.mp4", i),
			NodeName:      "node3",
			Stage:         "exporting",
			StageProgress: float64(10 + i),
		})
	}

	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 15, Running: 12, Pending: 3, Exporting: 11, Uploading: 1},
		Items:   items,
	})
	waitForMsgCount(t, &msgs, &mu, 1) // sendMessage -> 301

	// Trigger edit #1 -> fails with "message to edit not found" -> auto-recreates via sendMessage -> 302
	time.Sleep(45 * time.Millisecond)
	items[0].StageProgress = 80.0
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 15, Running: 12, Pending: 3, Exporting: 11, Uploading: 1},
		Items:   items,
	})
	waitForMsgCount(t, &msgs, &mu, 3) // edit(301 fail) + sendMessage(302)

	// Trigger edit #2 -> hits 429 retry_after=1 -> backs off and succeeds on retry edit #3
	time.Sleep(45 * time.Millisecond)
	items[0].StageProgress = 90.0
	n.UpdateTaskProgress(TaskProgressSnapshot{
		Summary: TaskProgressSummary{Total: 15, Running: 12, Pending: 3, Exporting: 11, Uploading: 1},
		Items:   items,
	})
	waitForMsgCount(t, &msgs, &mu, 5) // edit(429) + retry edit(ok)

	mu.Lock()
	defer mu.Unlock()
	if !strings.HasSuffix(msgs[2].Path, "/sendMessage") {
		t.Fatalf("expected recovery via sendMessage after uneditable error, got %s", msgs[2].Path)
	}
	recreatedTxt, _ := msgs[2].Body["text"].(string)
	if !strings.Contains(recreatedTxt, "batch_&lt;1&gt;&amp;test") ||
		!strings.Contains(recreatedTxt, "80.0%") ||
		!strings.Contains(recreatedTxt, "批次总计 44.0%") ||
		!strings.Contains(recreatedTxt, "编码封装中") ||
		!strings.Contains(recreatedTxt, "另有 2 个导出/上传任务未展开") {
		t.Fatalf("unexpected formatted progress board HTML: %s", recreatedTxt)
	}
	if !strings.HasSuffix(msgs[4].Path, "/editMessageText") {
		t.Fatalf("expected 429 backoff retry via editMessageText, got %s", msgs[4].Path)
	}
	if mid, _ := msgs[4].Body["message_id"].(float64); int64(mid) != 302 {
		t.Fatalf("expected retry to target recreated message_id 302, got %v", mid)
	}
}
