package jasna

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/notify"
	"jasna-studio/internal/workerbin"
)

func TestResolveDownloadItems(t *testing.T) {
	req := SubmitDownloadRequest{
		TargetDir: "/content/custom-videos/",
		URLs: []string{
			"https://cdn.example.com/clip.mp4?token=1",
			"https://cdn2.example.com/clip.mp4?token=2",
			"https://cdn3.example.com/raw/file?id=99 | my-named-clip.mkv",
			"https://cdn4.example.com/v/clip.mp4",
			"# comment line ignored",
			"",
		},
		Concurrency: 9,
	}

	items, err := ResolveDownloadItems(&req)
	if err != nil {
		t.Fatalf("expected valid batch request, got %v", err)
	}
	if req.TargetDir != "/content/custom-videos" {
		t.Fatalf("expected cleaned target_dir /content/custom-videos, got %q", req.TargetDir)
	}
	if req.Concurrency != 4 {
		t.Fatalf("expected clamped concurrency 4, got %d", req.Concurrency)
	}
	if len(items) != 4 {
		t.Fatalf("expected 4 resolved items, got %d", len(items))
	}

	wantPaths := []string{
		"/content/custom-videos/clip.mp4",
		"/content/custom-videos/clip_2.mp4",
		"/content/custom-videos/my-named-clip.mkv",
		"/content/custom-videos/clip_3.mp4",
	}
	for i, want := range wantPaths {
		if items[i].OutputPath != want {
			t.Fatalf("item %d output_path = %q, want %q", i, items[i].OutputPath, want)
		}
	}

	// Default concurrency when omitted
	reqDefault := SubmitDownloadRequest{
		TargetDir: "",
		Items:     []DownloadItemInput{{URL: "http://example.com/one.mp4"}},
	}
	if _, err := ResolveDownloadItems(&reqDefault); err != nil {
		t.Fatalf("expected default target_dir/concurrency request to pass, got %v", err)
	}
	if reqDefault.TargetDir != "/content/inputs" || reqDefault.Concurrency != 2 {
		t.Fatalf("unexpected defaults: dir=%q conc=%d", reqDefault.TargetDir, reqDefault.Concurrency)
	}

	// Invalid cases
	tooMany := make([]string, 0, maxDownloadBatchURLs+1)
	for i := 0; i <= maxDownloadBatchURLs; i++ {
		tooMany = append(tooMany, "https://example.com/v.mp4")
	}
	invalid := []struct {
		name string
		req  SubmitDownloadRequest
	}{
		{"empty urls", SubmitDownloadRequest{TargetDir: "/content/v"}},
		{"too many urls", SubmitDownloadRequest{TargetDir: "/content/v", URLs: tooMany}},
		{"ftp rejected", SubmitDownloadRequest{TargetDir: "/content/v", URLs: []string{"ftp://example.com/a.mp4"}}},
		{"url whitespace", SubmitDownloadRequest{TargetDir: "/content/v", URLs: []string{"https://example.com/a b.mp4"}}},
		{"relative target_dir", SubmitDownloadRequest{TargetDir: "content/v", URLs: []string{"https://example.com/a.mp4"}}},
		{"dotdot traversal", SubmitDownloadRequest{TargetDir: "/content/../etc", URLs: []string{"https://example.com/a.mp4"}}},
	}
	for _, tc := range invalid {
		r := tc.req
		if _, err := ResolveDownloadItems(&r); err == nil {
			t.Fatalf("case %s: expected error, got nil", tc.name)
		}
	}
}

func TestSubmitDownloadBatchRequiresOnlineSession(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := &spyRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	if _, err := mgr.SubmitDownloadBatch(context.Background(), "missing-g4", SubmitDownloadRequest{
		TargetDir: "/content/downloads",
		URLs:      []string{"https://example.com/clip.mp4"},
	}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session SubmitDownloadBatch to fail cleanly, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls for missing session, got %v", runner.calls)
	}
}

func TestDeleteDownloadBatch(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	var cmds []string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			cmds = append(cmds, script)
			if strings.Contains(script, "download-delete") {
				return colab.RunResult{Stdout: "__DOWNLOAD_DELETE_OK__\n"}, nil
			}
			if strings.Contains(script, "download-list") {
				return colab.RunResult{Stdout: downloadsListSentinel + "[]\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.workerReady["g4"] = workerbin.SHA256()
	mgr.downloadsCache["g4"] = downloadsCacheEntry{
		data: []DownloadBatchStatus{
			{ID: "dl_aaaa1111", Session: "g4", Stage: "succeeded"},
			{ID: "dl_bbbb2222", Session: "g4", Stage: "failed"},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	if err := mgr.DeleteDownloadBatch(context.Background(), "g4", "bad_id"); err == nil {
		t.Fatalf("expected invalid batchID to be rejected")
	}

	if err := mgr.DeleteDownloadBatch(context.Background(), "g4", "dl_aaaa1111"); err != nil {
		t.Fatalf("DeleteDownloadBatch failed: %v", err)
	}

	found := false
	for _, s := range cmds {
		if strings.Contains(s, "download-delete") && strings.Contains(s, "dl_aaaa1111") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected download-delete command to run, got %v", cmds)
	}

	mgr.mu.Lock()
	remaining := mgr.downloadsCache["g4"].data
	mgr.mu.Unlock()
	if len(remaining) != 1 || remaining[0].ID != "dl_bbbb2222" {
		t.Fatalf("expected only dl_bbbb2222 in downloadsCache, got %+v", remaining)
	}
}

func TestSubmitDownloadBatchParsesMergedResult(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "download-submit") {
				return colab.RunResult{
					Stdout: downloadSubmitSentinel + `{"batch":{"id":"dl_existing1","tab_id":"dl_existing1","tmux_session":"cw_dl_existing1","session":"g4","target_dir":"/content/jasna-inputs1","concurrency":2,"skip_existing":true,"skip_probe":false,"stage":"downloading","total":4,"completed":1,"failed":0,"running":2,"progress":35.5,"tmux_alive":true,"items":[]},"merged":true,"added_count":1,"skipped_duplicates":0}` + "\n__DOWNLOAD_BATCH_LAUNCHED__\n",
				}, nil
			}
			if strings.Contains(script, "download-list") {
				return colab.RunResult{Stdout: downloadsListSentinel + "[]\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.workerReady["g4"] = workerbin.SHA256()
	mgr.downloadsCache["g4"] = downloadsCacheEntry{
		data: []DownloadBatchStatus{
			{ID: "dl_existing1", Session: "g4", Stage: "downloading", Total: 3},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	subRes, err := mgr.SubmitDownloadBatchWithMeta(context.Background(), "g4", SubmitDownloadRequest{
		TargetDir:   "/content/jasna-inputs1",
		Concurrency: 2,
		URLs:        []string{"https://example.com/extra.mp4"},
	})
	if err != nil {
		t.Fatalf("SubmitDownloadBatchWithMeta failed: %v", err)
	}
	if !subRes.Merged || subRes.Batch.ID != "dl_existing1" || subRes.AddedCount != 1 || subRes.Batch.Total != 4 {
		t.Fatalf("unexpected merged submit result: %+v", subRes)
	}

	mgr.mu.Lock()
	cached := mgr.downloadsCache["g4"].data
	mgr.mu.Unlock()
	if len(cached) != 1 || cached[0].ID != "dl_existing1" || cached[0].Total != 4 {
		t.Fatalf("expected existing batch updated in-place in downloadsCache, got %+v", cached)
	}
}

func TestJasnaAndDownloadEventHookTransitions(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	var events []eventlog.Entry
	mgr.SetEventHook(func(e eventlog.Entry) {
		events = append(events, e)
	})

	// 1. Task transitions without Telegram notifier
	mgr.checkAndNotifyTransitions("g4", []TaskStatus{
		{ID: "jasna_11111111", Stage: "succeeded", Model: "ltx-undistilled", OutputPath: "/tmp/out.mp4", AutoUpload: true, RemotePath: "gdrive:Jasna/out.bin"},
		{ID: "jasna_22222222", Stage: "failed", Model: "ltx-8step", Error: "CUDA OOM"},
		{ID: "jasna_33333333", Stage: "succeeded", LocalOnly: true, Model: "ltx-8step"},
	})
	if len(events) != 2 {
		t.Fatalf("expected 2 events (merged done+uploaded, failed), got %d: %+v", len(events), events)
	}
	if events[0].Action != "jasna.done" ||
		!strings.Contains(events[0].Detail, "上传目录: gdrive:Jasna/out.bin") ||
		strings.Contains(events[0].Detail, "输出文件") {
		t.Fatalf("expected merged jasna.done detail with 上传目录 only, got %+v", events[0])
	}
	// Repeat call must deduplicate
	mgr.checkAndNotifyTransitions("g4", []TaskStatus{
		{ID: "jasna_11111111", Stage: "succeeded", Model: "ltx-undistilled", OutputPath: "/tmp/out.mp4", AutoUpload: true, RemotePath: "gdrive:Jasna/out.bin"},
		{ID: "jasna_22222222", Stage: "failed", Model: "ltx-8step", Error: "CUDA OOM"},
	})
	if len(events) != 2 {
		t.Fatalf("expected deduplicated task events, got %d", len(events))
	}

	// 2. Download batch transitions: first call seeds existing terminal batches without emitting
	events = nil
	mgr.checkAndNotifyDownloadTransitions("g4", []DownloadBatchStatus{
		{ID: "dl_old11111", Stage: "succeeded", Total: 2, Completed: 2},
		{ID: "dl_run22222", Stage: "downloading", Total: 3, Completed: 1},
	})
	if len(events) != 0 {
		t.Fatalf("expected 0 events on initial seed, got %d", len(events))
	}

	mgr.checkAndNotifyDownloadTransitions("g4", []DownloadBatchStatus{
		{ID: "dl_old11111", Stage: "succeeded", Total: 2, Completed: 2},
		{ID: "dl_run22222", Stage: "partial", Total: 3, Completed: 2, Failed: 1, TargetDir: "/content/v"},
		{ID: "dl_new33333", Stage: "failed", Total: 1, Completed: 0, Failed: 1, Error: "HTTP 403"},
	})
	if len(events) != 2 {
		t.Fatalf("expected 2 download transition events, got %d: %+v", len(events), events)
	}
	if events[0].Level != eventlog.LevelWarning || events[1].Level != eventlog.LevelError {
		t.Fatalf("unexpected download event levels: %+v", events)
	}
}

func TestCheckAndNotifyTransitionsTrialAndCanonicalDedup(t *testing.T) {
	tmp := t.TempDir()
	var tgMu sync.Mutex
	var tgTexts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if txt, _ := body["text"].(string); txt != "" {
			tgMu.Lock()
			tgTexts = append(tgTexts, txt)
			tgMu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()

	cfgPath := filepath.Join(tmp, "webcfg.json")
	store, err := config.NewStore(cfgPath, config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Telegram.Enabled = true
		c.Telegram.BotToken = "123:TEST"
		c.Telegram.ChatID = "888"
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
		c.Telegram.NotifyJasnaFailed = true
	}); err != nil {
		t.Fatal(err)
	}

	notifier := notify.NewTelegramNotifier(store, nil)
	mgr := NewManager(&spyRunner{}, store, notifier, nil)
	defer mgr.Shutdown()

	var evMu sync.Mutex
	var events []eventlog.Entry
	mgr.SetEventHook(func(e eventlog.Entry) {
		evMu.Lock()
		events = append(events, e)
		evMu.Unlock()
	})

	// 1. Standalone trial done + trial failed under bare and default::-prefixed session keys
	mgr.checkAndNotifyTransitions("g4", []TaskStatus{
		{ID: "jasna_tri_ok", Session: "g4", Stage: "succeeded", Mode: "trial", Model: "ltx-undistilled", OutputPath: "/tmp/ignored.mp4", AutoUpload: true, RemotePath: "gdrive:nope", DurationSec: 45},
		{ID: "jasna_tri_bad", Session: "g4", Stage: "failed", Mode: "trial", Model: "ltx-8step", Error: "OOM"},
	})
	// Repeat under default::g4 must be deduplicated cleanly
	mgr.checkAndNotifyTransitions("default::g4", []TaskStatus{
		{ID: "jasna_tri_ok", Session: "default::g4", Stage: "succeeded", Mode: "trial", Model: "ltx-undistilled", OutputPath: "/tmp/ignored.mp4", AutoUpload: true, RemotePath: "gdrive:nope"},
		{ID: "jasna_tri_bad", Session: "default::g4", Stage: "failed", Mode: "trial", Model: "ltx-8step", Error: "OOM"},
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tgMu.Lock()
		n := len(tgTexts)
		tgMu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)

	evMu.Lock()
	gotEvents := append([]eventlog.Entry(nil), events...)
	evMu.Unlock()
	if len(gotEvents) != 2 {
		t.Fatalf("expected 2 deduplicated standalone trial events (done + failed, no uploaded), got %d: %+v", len(gotEvents), gotEvents)
	}
	if !strings.Contains(gotEvents[0].Title, "Jasna 试用测速完成") || !strings.Contains(gotEvents[0].Detail, "试用测速") {
		t.Fatalf("unexpected standalone trial done event: %+v", gotEvents[0])
	}
	if !strings.Contains(gotEvents[1].Title, "Jasna 试用测速失败") {
		t.Fatalf("unexpected standalone trial fail event: %+v", gotEvents[1])
	}

	tgMu.Lock()
	gotTG := append([]string(nil), tgTexts...)
	tgMu.Unlock()
	if len(gotTG) != 2 {
		t.Fatalf("expected 2 deduplicated Telegram pushes, got %d: %+v", len(gotTG), gotTG)
	}
	joinedTG := strings.Join(gotTG, "\n---\n")
	if !strings.Contains(joinedTG, "Jasna LTX 试用测速完成") || !strings.Contains(joinedTG, "Jasna LTX 试用测速失败") {
		t.Fatalf("unexpected Telegram trial headers: %+v", gotTG)
	}

	// 2. Startup seeding via TaskStore must suppress duplicates even if persisted session key differs ("g4" vs "default::g4").
	mgr.taskStore.Upsert(TaskStatus{ID: "jasna_seed1", Session: "g4", Stage: "succeeded", Mode: "run", Model: "ltx-undistilled"})
	mgr2 := NewManager(&spyRunner{}, store, notifier, nil)
	defer mgr2.Shutdown()
	var seededEvents []eventlog.Entry
	mgr2.SetEventHook(func(e eventlog.Entry) {
		seededEvents = append(seededEvents, e)
	})
	mgr2.checkAndNotifyTransitions("default::g4", []TaskStatus{
		{ID: "jasna_seed1", Session: "default::g4", Stage: "succeeded", Mode: "run", Model: "ltx-undistilled"},
	})
	time.Sleep(60 * time.Millisecond)
	if len(seededEvents) != 0 {
		t.Fatalf("expected 0 events after restart for canonical pre-seeded terminal task, got %+v", seededEvents)
	}
	tgMu.Lock()
	afterSeedTG := len(tgTexts)
	tgMu.Unlock()
	if afterSeedTG != 2 {
		t.Fatalf("expected 0 extra Telegram pushes for pre-seeded task, got %d", afterSeedTG)
	}
}

func TestCheckAndNotifyTransitionsUploadedDedupAndFallback(t *testing.T) {
	tmp := t.TempDir()
	var tgMu sync.Mutex
	var tgTexts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if txt, _ := body["text"].(string); txt != "" {
			tgMu.Lock()
			tgTexts = append(tgTexts, txt)
			tgMu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Telegram.Enabled = true
		c.Telegram.BotToken = "123:TEST"
		c.Telegram.ChatID = "888"
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
	}); err != nil {
		t.Fatal(err)
	}

	notifier := notify.NewTelegramNotifier(store, nil)
	mgr := NewManager(&spyRunner{}, store, notifier, nil)
	defer mgr.Shutdown()

	var evMu sync.Mutex
	var events []eventlog.Entry
	mgr.SetEventHook(func(e eventlog.Entry) {
		evMu.Lock()
		events = append(events, e)
		evMu.Unlock()
	})

	waitTG := func(want int) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tgMu.Lock()
			n := len(tgTexts)
			tgMu.Unlock()
			if n >= want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(60 * time.Millisecond)
	}

	// 1. Both NotifyJasnaDone and NotifyJasnaUploaded enabled -> single merged done message without 输出文件 or duplicate uploaded
	mgr.checkAndNotifyTransitions("default::g4", []TaskStatus{
		{
			ID:         "jasna_up0001",
			Session:    "default::g4",
			Stage:      "succeeded",
			Mode:       "run",
			Model:      "ltx-undistilled",
			OutputPath: "/content/outputs/clip.mp4",
			AutoUpload: true,
			RemotePath: "/content/drive/MyDrive/Jasna/output/clip.mp4",
		},
	})
	waitTG(1)
	time.Sleep(50 * time.Millisecond)

	evMu.Lock()
	gotEvents := append([]eventlog.Entry(nil), events...)
	evMu.Unlock()
	if len(gotEvents) != 1 || gotEvents[0].Action != "jasna.done" {
		t.Fatalf("expected single jasna.done event, got %+v", gotEvents)
	}

	tgMu.Lock()
	gotTG := append([]string(nil), tgTexts...)
	tgMu.Unlock()
	if len(gotTG) != 1 ||
		!strings.Contains(gotTG[0], "Jasna LTX 视频修复完成") ||
		!strings.Contains(gotTG[0], "上传目录：<code>/content/drive/MyDrive/Jasna/output/clip.mp4</code>") ||
		strings.Contains(gotTG[0], "输出文件") ||
		strings.Contains(gotTG[0], "Jasna 成品已自动上传/归档") {
		t.Fatalf("unexpected merged Telegram push: %+v", gotTG)
	}

	// 2. NotifyJasnaDone=false, NotifyJasnaUploaded=true -> falls back to standalone uploaded push
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = false
		c.Telegram.NotifyJasnaUploaded = true
	}); err != nil {
		t.Fatal(err)
	}
	mgr.checkAndNotifyTransitions("default::g4", []TaskStatus{
		{
			ID:         "jasna_up0002",
			Session:    "default::g4",
			Stage:      "succeeded",
			Mode:       "run",
			Model:      "ltx-undistilled",
			OutputPath: "/content/outputs/clip2.mp4",
			AutoUpload: true,
			RemotePath: "r2:bucket/clip2.mp4",
		},
	})
	waitTG(2)

	tgMu.Lock()
	gotTG = append([]string(nil), tgTexts...)
	tgMu.Unlock()
	if len(gotTG) != 2 ||
		!strings.Contains(gotTG[1], "Jasna 成品已自动上传/归档") ||
		!strings.Contains(gotTG[1], "r2:bucket/clip2.mp4") {
		t.Fatalf("expected fallback uploaded push, got %+v", gotTG)
	}
}
