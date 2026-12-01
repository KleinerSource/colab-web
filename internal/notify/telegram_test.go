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

	"colab-web/internal/colab"
	"colab-web/internal/config"
	"colab-web/internal/jobs"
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
		c.Telegram.NotifyRunDone = true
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
