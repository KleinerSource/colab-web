package jasna

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/sshpool"
)

func newTestManagerWithSession(t *testing.T, session string, runner colab.Runner) (*Manager, string) {
	t.Helper()
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	raw := `{"` + session + `":{"name":"` + session + `","endpoint":"ep-1"}}`
	if err := os.WriteFile(sessFile, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(runner, store, nil, nil)
	t.Cleanup(mgr.Shutdown)
	return mgr, tmp
}

func TestSessionStreamHubFanOutAndIdleCleanup(t *testing.T) {
	mgr, _ := newTestManagerWithSession(t, "g4", &spyRunner{})
	mgr.idleGraceOverride = 60 * time.Millisecond

	var streamOpens atomic.Int32
	var streamClosed atomic.Int32

	mgr.openStreamFn = func(ctx context.Context, session, command string) (*sshpool.CommandStream, error) {
		streamOpens.Add(1)
		pr, pw := io.Pipe()
		go func() {
			defer pw.Close()
			ovFrame, _ := json.Marshal(map[string]any{
				"type": "overview",
				"ts":   time.Now().Unix(),
				"data": rawOverviewPayload{
					Env: EnvStatus{JasnaInstalled: true, Activated: true},
					Tasks: []TaskStatus{
						{ID: "jasna_11112222", Session: session, Mode: "run", Model: "ltx-undistilled", Stage: "denoising", TmuxAlive: true},
					},
				},
			})
			dlFrame, _ := json.Marshal(map[string]any{
				"type": "downloads",
				"ts":   time.Now().Unix(),
				"data": []DownloadBatchStatus{
					{ID: "dl_aaaa1111", Session: session, Stage: "downloading", Total: 2, Completed: 1},
				},
			})
			_, _ = pw.Write(append(ovFrame, '\n'))
			_, _ = pw.Write(append(dlFrame, '\n'))
			<-ctx.Done()
		}()
		return &sshpool.CommandStream{
			Stdout:         pr,
			StderrSnapshot: func() string { return "" },
			Wait:           func() error { return nil },
			Close: func() {
				streamClosed.Add(1)
				_ = pr.Close()
			},
		}, nil
	}

	sub1, err := mgr.SubscribeSession(context.Background(), "g4")
	if err != nil {
		t.Fatalf("SubscribeSession 1 failed: %v", err)
	}
	sub2, err := mgr.SubscribeSession(context.Background(), "g4")
	if err != nil {
		t.Fatalf("SubscribeSession 2 failed: %v", err)
	}

	waitForOverview := func(sub *SessionSubscription, label string) {
		deadline := time.After(2 * time.Second)
		for {
			select {
			case evt := <-sub.Events:
				if evt.Type == "overview" && evt.Overview != nil && len(evt.Overview.Tasks) == 1 {
					return
				}
			case <-deadline:
				t.Fatalf("%s timed out waiting for overview event", label)
			}
		}
	}

	waitForOverview(sub1, "sub1")
	waitForOverview(sub2, "sub2")

	// Two subscribers share ONE remote stream!
	if opens := streamOpens.Load(); opens != 1 {
		t.Fatalf("expected 1 remote stream shared by 2 subscribers, got %d", opens)
	}

	// Unsubscribing both triggers idle cleanup after grace period.
	sub1.Unsub()
	sub2.Unsub()

	deadline := time.Now().Add(1 * time.Second)
	for streamClosed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if streamClosed.Load() == 0 {
		t.Fatalf("expected remote stream to close after idle grace")
	}
}

func TestSessionStreamHubLegacyWorkerFallback(t *testing.T) {
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "overview") {
				raw := `{"env":{"jasna_installed":true,"activated":true},"tasks":[]}`
				return colab.RunResult{Stdout: overviewSentinel + raw + "\n"}, nil
			}
			if strings.Contains(script, "download-list") {
				return colab.RunResult{Stdout: "__COLAB_WEB_DOWNLOADS_LIST__[]\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}
	mgr, _ := newTestManagerWithSession(t, "g4", runner)

	mgr.openStreamFn = func(ctx context.Context, session, command string) (*sshpool.CommandStream, error) {
		pr, pw := io.Pipe()
		_ = pw.Close()
		return &sshpool.CommandStream{
			Stdout:         pr,
			StderrSnapshot: func() string { return "unknown subcommand: watch" },
			Wait:           func() error { return errors.New("exit status 1") },
			Close:          func() { _ = pr.Close() },
		}, nil
	}

	sub, err := mgr.SubscribeSession(context.Background(), "g4")
	if err != nil {
		t.Fatalf("SubscribeSession failed: %v", err)
	}
	defer sub.Unsub()

	gotFallbackMode := false
	gotOverview := false
	deadline := time.After(3 * time.Second)
	for !(gotFallbackMode && gotOverview) {
		select {
		case evt := <-sub.Events:
			if evt.Type == "mode" && evt.Mode != nil && evt.Mode.Transport == "poll-fallback" {
				gotFallbackMode = true
			}
			if evt.Type == "overview" && evt.Overview != nil && evt.Overview.Env.JasnaInstalled {
				gotOverview = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for legacy worker fallback (mode=%v, ov=%v)", gotFallbackMode, gotOverview)
		}
	}
}

func TestOnSSHDisconnectedPausesAndAvoidsReconnect(t *testing.T) {
	mgr, _ := newTestManagerWithSession(t, "g4", &spyRunner{})

	var streamOpens atomic.Int32
	mgr.openStreamFn = func(ctx context.Context, session, command string) (*sshpool.CommandStream, error) {
		streamOpens.Add(1)
		pr, pw := io.Pipe()
		go func() {
			<-ctx.Done()
			_ = pw.Close()
		}()
		return &sshpool.CommandStream{
			Stdout:         pr,
			StderrSnapshot: func() string { return "" },
			Wait:           func() error { return nil },
			Close:          func() { _ = pr.Close() },
		}, nil
	}

	sub, err := mgr.SubscribeSession(context.Background(), "g4")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Unsub()

	// Wait for initial ssh-stream mode
	deadline := time.After(2 * time.Second)
	for {
		select {
		case evt := <-sub.Events:
			if evt.Type == "mode" && evt.Mode != nil && evt.Mode.Transport == "ssh-stream" {
				goto connected
			}
		case <-deadline:
			t.Fatal("timed out waiting for initial ssh-stream mode")
		}
	}

connected:
	mgr.OnSSHDisconnected("g4")

	// Must transition to ssh-paused and NOT reopen SSH stream
	gotPaused := false
	deadline2 := time.After(2 * time.Second)
	for !gotPaused {
		select {
		case evt := <-sub.Events:
			if evt.Type == "mode" && evt.Mode != nil && evt.Mode.Transport == "ssh-paused" {
				gotPaused = true
			}
		case <-deadline2:
			t.Fatal("timed out waiting for ssh-paused mode")
		}
	}
	time.Sleep(150 * time.Millisecond)
	if opens := streamOpens.Load(); opens != 1 {
		t.Fatalf("expected zero reconnect attempts while paused, opens=%d", opens)
	}

	// Resuming wakes hub and reopens ssh-stream
	mgr.ResumeSSHWatch("g4")
	gotResumed := false
	deadline3 := time.After(2 * time.Second)
	for !gotResumed {
		select {
		case evt := <-sub.Events:
			if evt.Type == "mode" && evt.Mode != nil && evt.Mode.Transport == "ssh-stream" {
				gotResumed = true
			}
		case <-deadline3:
			t.Fatal("timed out waiting for resumed ssh-stream mode")
		}
	}
	if opens := streamOpens.Load(); opens != 2 {
		t.Fatalf("expected 2nd stream open after ResumeSSHWatch, got %d", opens)
	}
}

func TestOptimisticOverviewBroadcastToActiveSubscribers(t *testing.T) {
	mgr, _ := newTestManagerWithSession(t, "g4", &spyRunner{})
	mgr.OnSSHDisconnected("g4") // Keep pump paused so only optimistic broadcast sends overview

	// Seed overview cache
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data:      &DeviceOverview{Session: "g4", MaxConcurrent: 3, Tasks: []TaskStatus{}},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	sub, err := mgr.SubscribeSession(context.Background(), "g4")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Unsub()

	// Drain initial snapshot
	select {
	case <-sub.Events:
	case <-time.After(time.Second):
		t.Fatal("expected initial snapshot")
	}

	mgr.markOverviewStaleAndRefresh("g4", &TaskStatus{
		ID:        "jasna_99998888",
		Session:   "g4",
		Mode:      "run",
		Model:     "ltx-undistilled",
		Stage:     "queued",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})

	var mu sync.Mutex
	var gotTask bool
	deadline := time.After(1 * time.Second)
	for {
		mu.Lock()
		done := gotTask
		mu.Unlock()
		if done {
			break
		}
		select {
		case evt := <-sub.Events:
			if evt.Type == "overview" && evt.Overview != nil && len(evt.Overview.Tasks) == 1 && evt.Overview.Tasks[0].ID == "jasna_99998888" {
				mu.Lock()
				gotTask = true
				mu.Unlock()
			}
		case <-deadline:
			t.Fatal("timed out waiting for optimistic overview broadcast")
		}
	}
}

func TestSubscribeTaskLogsStreamsAndStopsOnDone(t *testing.T) {
	mgr, _ := newTestManagerWithSession(t, "g4", &spyRunner{})
	mgr.openStreamFn = func(ctx context.Context, session, command string) (*sshpool.CommandStream, error) {
		pr, pw := io.Pipe()
		go func() {
			defer pw.Close()
			f1, _ := json.Marshal(map[string]any{
				"type": "logs",
				"ts":   time.Now().Unix(),
				"data": map[string]any{
					"tmux_alive": true,
					"stage":      "denoising",
					"mode":       "run",
					"model":      "ltx-undistilled",
					"log_text":   "step 5/20 25%",
					"pane_text":  "",
				},
			})
			f2, _ := json.Marshal(map[string]any{
				"type": "done",
				"ts":   time.Now().Unix(),
				"data": map[string]any{
					"tmux_alive": false,
					"stage":      "succeeded",
					"mode":       "run",
					"model":      "ltx-undistilled",
					"log_text":   "step 20/20 100%",
					"pane_text":  "",
				},
			})
			_, _ = pw.Write(append(f1, '\n'))
			_, _ = pw.Write(append(f2, '\n'))
		}()
		return &sshpool.CommandStream{
			Stdout:         pr,
			StderrSnapshot: func() string { return "" },
			Wait:           func() error { return nil },
			Close:          func() { _ = pr.Close() },
		}, nil
	}

	ch, err := mgr.SubscribeTaskLogs(context.Background(), "g4", "jasna_11112222", 200)
	if err != nil {
		t.Fatal(err)
	}
	var events []LogStreamEvent
	for evt := range ch {
		events = append(events, evt)
	}
	if len(events) != 2 || events[0].Type != "logs" || events[1].Type != "done" {
		t.Fatalf("unexpected task log stream events: %+v", events)
	}
	if events[0].TaskLogs == nil || !strings.Contains(events[0].TaskLogs.LogText, "step 5/20") {
		t.Fatalf("unexpected first task log payload: %+v", events[0].TaskLogs)
	}
}
