package jasna

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

func waitUntilTrue(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for condition: %s", msg)
}

func makeTaskLogsStdout(stage, mode, model, logText string, tmuxAlive bool) string {
	b, _ := json.Marshal(map[string]any{
		"tmux_alive": tmuxAlive,
		"stage":      stage,
		"mode":       mode,
		"model":      model,
		"upscale":    "none",
		"log_text":   logText,
		"pane_text":  "",
	})
	return logsSentinel + string(b) + "\n"
}

func TestManagedTaskLogSyncedAndReadableAfterDeviceRemoved(t *testing.T) {
	var taskLogsCalls atomic.Int32
	var fullLogSB strings.Builder
	for i := 1; i <= 260; i++ {
		fullLogSB.WriteString(fmt.Sprintf("[jasna] frame %d/260 processed\n", i))
	}
	fullLog := strings.TrimSpace(fullLogSB.String())

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-logs") {
				taskLogsCalls.Add(1)
				return colab.RunResult{
					Stdout: makeTaskLogsStdout("succeeded", "run", "ltx-undistilled", fullLog, false),
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr, tmp := newTestManagerWithSession(t, "g4", runner)
	now := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt_sync0001",
			Title:        "sample.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateRunning,
			AssignedNode: "default::g4",
			RemoteTaskID: "jasna_11112222",
			Stage:        "denoising",
			CreatedAt:    now,
			StartedAt:    now,
			UpdatedAt:    now,
		},
	})

	// Transition managed task to StateSucceeded via SyncNodeOverview -> triggers async full-log sync.
	mgr.scheduler.SyncNodeOverview("default::g4", &DeviceOverview{
		Session: "default::g4",
		Tasks: []TaskStatus{
			{
				ID:         "jasna_11112222",
				PoolTaskID: "mt_sync0001",
				Session:    "default::g4",
				Mode:       "run",
				Model:      "ltx-undistilled",
				Stage:      "succeeded",
				Progress:   100,
				FinishedAt: now,
			},
		},
	})

	waitUntilTrue(t, 3*time.Second, func() bool {
		if !mgr.HasSyncedManagedTaskLog("mt_sync0001") || !mgr.HasSyncedSessionTaskLog("default::g4", "jasna_11112222") {
			return false
		}
		mt, ok := mgr.GetManagedTask("mt_sync0001")
		return ok && mt.LogExcerpt != ""
	}, "managed and session task logs synced locally")

	// Verify only a single archive file (pool_mt_sync0001.log) exists on disk, with no duplicate node_*.log.
	entries, err := os.ReadDir(filepath.Join(tmp, "jasna-task-logs"))
	if err != nil {
		t.Fatal(err)
	}
	var logFiles []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".log") {
			logFiles = append(logFiles, ent.Name())
		}
	}
	if len(logFiles) != 1 || logFiles[0] != "pool_mt_sync0001.log" {
		t.Fatalf("expected exactly 1 log file (pool_mt_sync0001.log), got %v", logFiles)
	}

	// Verify LogExcerpt on ManagedTask is populated and compact.
	mtAfter, ok := mgr.GetManagedTask("mt_sync0001")
	if !ok || mtAfter.LogExcerpt == "" || !strings.Contains(mtAfter.LogExcerpt, "frame 260/260") {
		t.Fatalf("expected LogExcerpt populated on terminal ManagedTask, got %+v", mtAfter.LogExcerpt)
	}
	if len(mtAfter.LogExcerpt) > maxManagedLogExcerptByte {
		t.Fatalf("expected compact LogExcerpt <= %d bytes, got %d", maxManagedLogExcerptByte, len(mtAfter.LogExcerpt))
	}

	// Subsequent overview for already-synced terminal task must NOT re-trigger remote task-logs.
	callsBefore := taskLogsCalls.Load()
	mgr.scheduler.SyncNodeOverview("default::g4", &DeviceOverview{
		Session: "default::g4",
		Tasks: []TaskStatus{
			{
				ID:         "jasna_11112222",
				PoolTaskID: "mt_sync0001",
				Session:    "default::g4",
				Mode:       "run",
				Model:      "ltx-undistilled",
				Stage:      "succeeded",
				Progress:   100,
				FinishedAt: now,
			},
		},
	})
	time.Sleep(60 * time.Millisecond)
	if taskLogsCalls.Load() != callsBefore {
		t.Fatalf("expected no extra remote task-logs calls after initial sync, before=%d after=%d", callsBefore, taskLogsCalls.Load())
	}

	// Simulate device removed / stopped: empty sessions.json & InvalidateSession.
	if err := os.WriteFile(filepath.Join(tmp, "sessions.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.InvalidateSession("default::g4")
	if err := mgr.requireOnlineSession("default::g4"); err == nil {
		t.Fatalf("expected session default::g4 to be offline/removed")
	}

	// 1. GetManagedTaskLogs (tail=200 & LogTailAll) must succeed from local archive with 0 remote calls.
	callsAtOffline := taskLogsCalls.Load()
	res200, err := mgr.GetManagedTaskLogs(context.Background(), "mt_sync0001", 200)
	if err != nil {
		t.Fatalf("GetManagedTaskLogs(200) after device removal failed: %v", err)
	}
	if len(strings.Split(res200.LogText, "\n")) != 200 || !strings.Contains(res200.LogText, "frame 260/260") {
		t.Fatalf("unexpected tail=200 log content: lines=%d", len(strings.Split(res200.LogText, "\n")))
	}
	resAll, err := mgr.GetManagedTaskLogs(context.Background(), "mt_sync0001", LogTailAll)
	if err != nil {
		t.Fatalf("GetManagedTaskLogs(LogTailAll) after device removal failed: %v", err)
	}
	if len(strings.Split(resAll.LogText, "\n")) != 260 || !strings.Contains(resAll.LogText, "frame 1/260") {
		t.Fatalf("unexpected LogTailAll log content: lines=%d", len(strings.Split(resAll.LogText, "\n")))
	}
	if taskLogsCalls.Load() != callsAtOffline {
		t.Fatalf("expected 0 remote calls reading archived logs after removal")
	}

	// 2. SubscribeManagedTaskLogs must immediately emit a single `done` event with archived logs.
	ch, err := mgr.SubscribeManagedTaskLogs(context.Background(), "mt_sync0001", LogTailAll)
	if err != nil {
		t.Fatalf("SubscribeManagedTaskLogs after device removal failed: %v", err)
	}
	var events []LogStreamEvent
	for evt := range ch {
		events = append(events, evt)
	}
	if len(events) != 1 || events[0].Type != "done" || events[0].TaskLogs == nil || !strings.Contains(events[0].TaskLogs.LogText, "frame 1/260") {
		t.Fatalf("expected single done event with full archived log, got %+v", events)
	}

	// 3. Direct session task endpoints (GetTaskLogs & SubscribeTaskLogs) also serve archived logs after removal.
	sessRes, err := mgr.GetTaskLogs(context.Background(), "default::g4", "jasna_11112222", LogTailAll)
	if err != nil {
		t.Fatalf("GetTaskLogs after device removal failed: %v", err)
	}
	if !strings.Contains(sessRes.LogText, "frame 1/260") || sessRes.TmuxAlive {
		t.Fatalf("unexpected GetTaskLogs archived response: %+v", sessRes)
	}
	sessCh, err := mgr.SubscribeTaskLogs(context.Background(), "default::g4", "jasna_11112222", 200)
	if err != nil {
		t.Fatalf("SubscribeTaskLogs after device removal failed: %v", err)
	}
	var sessEvents []LogStreamEvent
	for evt := range sessCh {
		sessEvents = append(sessEvents, evt)
	}
	if len(sessEvents) != 1 || sessEvents[0].Type != "done" || sessEvents[0].TaskLogs == nil || len(strings.Split(sessEvents[0].TaskLogs.LogText, "\n")) != 200 {
		t.Fatalf("expected single done event for session logs, got %+v", sessEvents)
	}
}

func TestAlreadyTerminalManagedTaskBackfillAndPreRemovalBarrier(t *testing.T) {
	var taskLogsCalls atomic.Int32
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-logs") {
				taskLogsCalls.Add(1)
				return colab.RunResult{
					Stdout: makeTaskLogsStdout("succeeded", "run", "ltx-undistilled", "backfill-line-1\nbackfill-line-2", false),
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr, _ := newTestManagerWithSession(t, "g4", runner)
	now := time.Now().UTC().Format(time.RFC3339)

	// Task A is already terminal in poolStore without a local log archive yet -> overview triggers backfill.
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt_backfill1",
			Title:        "already_done.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateSucceeded,
			Stage:        "succeeded",
			AssignedNode: "default::g4",
			RemoteTaskID: "jasna_aaaa1111",
			CreatedAt:    now,
			FinishedAt:   now,
			UpdatedAt:    now,
		},
	})

	mgr.scheduler.SyncNodeOverview("default::g4", &DeviceOverview{
		Session: "default::g4",
		Tasks: []TaskStatus{
			{
				ID:         "jasna_aaaa1111",
				PoolTaskID: "mt_backfill1",
				Session:    "default::g4",
				Mode:       "run",
				Model:      "ltx-undistilled",
				Stage:      "succeeded",
				Progress:   100,
			},
		},
	})

	waitUntilTrue(t, 3*time.Second, func() bool {
		return mgr.HasSyncedManagedTaskLog("mt_backfill1")
	}, "already-terminal task backfilled")

	// Pre-removal barrier must do 0 extra remote calls when already synced.
	callsBeforeBarrier := taskLogsCalls.Load()
	mgr.SyncTerminalTaskLogsForNode(context.Background(), "default::g4")
	if taskLogsCalls.Load() != callsBeforeBarrier {
		t.Fatalf("expected SyncTerminalTaskLogsForNode to skip already-synced tasks, calls went %d -> %d", callsBeforeBarrier, taskLogsCalls.Load())
	}

	// Task B was never synced via overview; pre-removal barrier must synchronously fetch and save it before returning.
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt_barrier2",
			Title:        "unsynced_done.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateFailed,
			Stage:        "failed",
			AssignedNode: "default::g4",
			RemoteTaskID: "jasna_bbbb2222",
			CreatedAt:    now,
			FinishedAt:   now,
			UpdatedAt:    now,
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	mgr.SyncTerminalTaskLogsForNode(ctx, "default::g4")
	if !mgr.HasSyncedManagedTaskLog("mt_barrier2") {
		t.Fatalf("expected SyncTerminalTaskLogsForNode barrier to finish syncing mt_barrier2")
	}
}

func TestSessionTaskFallbackWhenRemoteEmptyAfterVMReset(t *testing.T) {
	returnEmpty := false
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-logs") {
				if returnEmpty {
					return colab.RunResult{
						Stdout: makeTaskLogsStdout("succeeded", "run", "ltx-undistilled", "", false),
					}, nil
				}
				return colab.RunResult{
					Stdout: makeTaskLogsStdout("succeeded", "run", "ltx-undistilled", "saved-before-reset", false),
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr, _ := newTestManagerWithSession(t, "g4", runner)
	mgr.taskLogStore.SaveSessionTask("default::g4", "jasna_99990000", "saved-before-reset")
	mgr.taskStore.Upsert(TaskStatus{
		ID:       "jasna_99990000",
		Session:  "default::g4",
		Stage:    "succeeded",
		Progress: 100,
	})
	returnEmpty = true

	res, err := mgr.GetTaskLogs(context.Background(), "default::g4", "jasna_99990000", 200)
	if err != nil {
		t.Fatalf("expected GetTaskLogs to succeed via local archive, got %v", err)
	}
	if res.LogText != "saved-before-reset" {
		t.Fatalf("expected archived log saved-before-reset, got %q", res.LogText)
	}

	// Also verify fallback when taskStore doesn't know it's terminal yet and remote returns empty log after /tmp wipe.
	mgr.taskStore.Delete("default::g4", "jasna_99990000")
	res2, err := mgr.GetTaskLogs(context.Background(), "default::g4", "jasna_99990000", 200)
	if err != nil || res2.LogText != "saved-before-reset" {
		t.Fatalf("expected fallback when remote returns empty log, got res=%+v err=%v", res2, err)
	}

	// And fallback when remote command errors out.
	mgr.runner = &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			return colab.RunResult{}, errors.New("ssh lost")
		},
	}
	res3, err := mgr.GetTaskLogs(context.Background(), "default::g4", "jasna_99990000", 200)
	if err != nil || res3.LogText != "saved-before-reset" {
		t.Fatalf("expected fallback on remote error, got res=%+v err=%v", res3, err)
	}
}

func TestRetryDeleteAndEvictionCleanupArchivedLogs(t *testing.T) {
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			switch {
			case strings.Contains(script, workerReadySentinel):
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			case strings.Contains(script, "queue-resume"):
				return colab.RunResult{
					Stdout: resumeSentinel + `{"id":"jasna_33334444","session":"g4","stage":"denoising","mode":"run","model":"ltx-undistilled","tmux_alive":true}` + "\n",
				}, nil
			case strings.Contains(script, "task-delete"):
				return colab.RunResult{Stdout: "__TASK_DELETE_OK__\n"}, nil
			default:
				return colab.RunResult{}, nil
			}
		},
	}

	mgr, _ := newTestManagerWithSession(t, "g4", runner)
	now := time.Now().UTC().Format(time.RFC3339)

	// 1. DeleteTask removes archived log.
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt_del0001",
			Title:        "del.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModePinned, TargetNode: "default::g4"},
			State:        StateSucceeded,
			AssignedNode: "default::g4",
			RemoteTaskID: "jasna_11110000",
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		{
			ID:           "mt_ret0002",
			Title:        "retry.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModePinned, TargetNode: "default::g4"},
			State:        StateFailed,
			AssignedNode: "default::g4",
			RemoteTaskID: "jasna_33334444",
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		{
			ID:           "mt_redisp3",
			Title:        "redispatch.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateFailed,
			AssignedNode: "default::g4",
			RemoteTaskID: "jasna_55556666",
			LogExcerpt:   "old error excerpt",
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	})
	mgr.taskLogStore.Save("mt_del0001", "default::g4", "jasna_11110000", "del log")
	// Pre-create a legacy duplicate node_* file alongside pool_mt_del0001 to verify ClearSyncedTaskLog removes both.
	mgr.taskLogStore.SaveSessionTask("default::g4", "jasna_11110000", "del log dup")
	mgr.taskLogStore.Save("mt_ret0002", "default::g4", "jasna_33334444", "retry log")
	mgr.taskLogStore.Save("mt_redisp3", "default::g4", "jasna_55556666", "redispatch log")

	if err := mgr.DeleteManagedTask(context.Background(), "mt_del0001"); err != nil {
		t.Fatalf("DeleteManagedTask failed: %v", err)
	}
	if mgr.HasSyncedManagedTaskLog("mt_del0001") || mgr.HasSyncedSessionTaskLog("default::g4", "jasna_11110000") {
		t.Fatalf("expected DeleteManagedTask to clean up local archived logs")
	}

	// 2. RetryTask (resume_in_place) clears stale archived logs.
	if _, err := mgr.RetryManagedTask(context.Background(), "mt_ret0002", RetryManagedTaskRequest{Mode: "resume_in_place"}); err != nil {
		t.Fatalf("RetryManagedTask resume_in_place failed: %v", err)
	}
	if mgr.HasSyncedManagedTaskLog("mt_ret0002") || mgr.HasSyncedSessionTaskLog("default::g4", "jasna_33334444") {
		t.Fatalf("expected resume_in_place retry to clear stale local archived logs")
	}

	// 3. RetryTask (redispatch) clears stale archived logs and LogExcerpt.
	if _, err := mgr.RetryManagedTask(context.Background(), "mt_redisp3", RetryManagedTaskRequest{Mode: "redispatch"}); err != nil {
		t.Fatalf("RetryManagedTask redispatch failed: %v", err)
	}
	if mgr.HasSyncedManagedTaskLog("mt_redisp3") || mgr.HasSyncedSessionTaskLog("default::g4", "jasna_55556666") {
		t.Fatalf("expected redispatch retry to clear stale local archived logs")
	}
	if got, ok := mgr.GetManagedTask("mt_redisp3"); !ok || got.LogExcerpt != "" {
		t.Fatalf("expected LogExcerpt cleared on redispatch, got %+v", got)
	}

	// 4. TaskPoolStore eviction hook deletes evicted task's archived log.
	evictLogStore := NewTaskLogStore("")
	pool := NewTaskPoolStore("")
	pool.SetEvictHook(evictLogStore.DeleteManagedBatch)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	batch := make([]ManagedTask, 0, maxPersistedPoolTasks+1)
	for i := 0; i < maxPersistedPoolTasks+1; i++ {
		id := fmt.Sprintf("mt_%08x", i+1)
		evictLogStore.SaveManaged(id, "log-"+id)
		batch = append(batch, ManagedTask{
			ID:        id,
			Title:     id,
			State:     StateSucceeded,
			CreatedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			UpdatedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
		})
	}
	pool.AddBatch(batch)
	if evictLogStore.HasManaged("mt_00000001") {
		t.Fatalf("expected evicted oldest task log mt_00000001 to be cleaned up via eviction hook")
	}
	if !evictLogStore.HasManaged("mt_00000002") {
		t.Fatalf("expected retained task log mt_00000002 to remain")
	}
}

func TestStartupDeduplicatesLegacyTaskLogPairs(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	poolPayload, err := json.MarshalIndent(persistedTaskPoolFile{
		Version: 1,
		Tasks: []ManagedTask{
			{
				ID:           "mt_legacyA",
				Title:        "legacyA.mp4",
				InputSource:  "url",
				Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
				Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
				State:        StateSucceeded,
				AssignedNode: "default::g4",
				RemoteTaskID: "jasna_aaaa0001",
				CreatedAt:    now,
				UpdatedAt:    now,
			},
			{
				ID:           "mt_legacyB",
				Title:        "legacyB.mp4",
				InputSource:  "url",
				Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
				Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
				State:        StateSucceeded,
				AssignedNode: "default::g4",
				RemoteTaskID: "jasna_bbbb0002",
				CreatedAt:    now,
				UpdatedAt:    now,
			},
		},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "jasna-task-pool.json"), poolPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	logDir := filepath.Join(tmp, "jasna-task-logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Task A: both pool_mt_legacyA.log and duplicate node_*_jasna_aaaa0001.log exist.
	keyA := sessionTaskLogKey("default::g4", "jasna_aaaa0001")
	if err := os.WriteFile(filepath.Join(logDir, "pool_mt_legacyA.log"), []byte("log-A"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, keyA+".log"), []byte("log-A"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Task B: only node_*_jasna_bbbb0002.log exists; should be promoted to pool_mt_legacyB.log.
	keyB := sessionTaskLogKey("default::g4", "jasna_bbbb0002")
	if err := os.WriteFile(filepath.Join(logDir, keyB+".log"), []byte("log-B"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Task C: standalone non-pool node_*_jasna_cccc0003.log should remain untouched.
	keyC := sessionTaskLogKey("default::g4", "jasna_cccc0003")
	if err := os.WriteFile(filepath.Join(logDir, keyC+".log"), []byte("log-C"), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	t.Cleanup(mgr.Shutdown)

	if !mgr.taskLogStore.HasManaged("mt_legacyA") || mgr.taskLogStore.HasSessionTask("default::g4", "jasna_aaaa0001") {
		t.Fatalf("expected task A to keep only pool_mt_legacyA.log and remove node_* duplicate")
	}
	if !mgr.taskLogStore.HasManaged("mt_legacyB") || mgr.taskLogStore.HasSessionTask("default::g4", "jasna_bbbb0002") {
		t.Fatalf("expected task B node_* file to be promoted to pool_mt_legacyB.log")
	}
	if !mgr.taskLogStore.HasSessionTask("default::g4", "jasna_cccc0003") {
		t.Fatalf("expected standalone task C node_* file to remain untouched")
	}
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected exactly 3 deduplicated log files on disk, got %d", len(entries))
	}
}

func TestExternalTaskLogsDoNotCreatePoolDuplicate(t *testing.T) {
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-logs") {
				return colab.RunResult{
					Stdout: makeTaskLogsStdout("succeeded", "run", "ltx-undistilled", "external-line-1\nexternal-line-2", false),
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr, tmp := newTestManagerWithSession(t, "g4", runner)
	now := time.Now().UTC().Format(time.RFC3339)

	// Discover standalone external task via overview & overviewCache.
	ov := &DeviceOverview{
		Session: "default::g4",
		Tasks: []TaskStatus{
			{
				ID:         "jasna_e1234567",
				Session:    "default::g4",
				Mode:       "run",
				Model:      "ltx-undistilled",
				Stage:      "succeeded",
				Progress:   100,
				FinishedAt: now,
			},
		},
	}
	mgr.mu.Lock()
	mgr.overviewCache["default::g4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data:      ov,
	}
	mgr.mu.Unlock()
	mgr.scheduler.SyncNodeOverview("default::g4", ov)

	extID := externalNodeTaskID("default::g4", "jasna_e1234567")
	res, err := mgr.GetManagedTaskLogs(context.Background(), extID, LogTailAll)
	if err != nil {
		t.Fatalf("GetManagedTaskLogs for external task failed: %v", err)
	}
	if !strings.Contains(res.LogText, "external-line-1") {
		t.Fatalf("unexpected external task log: %q", res.LogText)
	}

	entries, err := os.ReadDir(filepath.Join(tmp, "jasna-task-logs"))
	if err != nil {
		t.Fatal(err)
	}
	var logFiles []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".log") {
			logFiles = append(logFiles, ent.Name())
		}
	}
	wantName := sessionTaskLogKey("default::g4", "jasna_e1234567") + ".log"
	if len(logFiles) != 1 || logFiles[0] != wantName {
		t.Fatalf("expected only %s (no pool_ext_* duplicate), got %v", wantName, logFiles)
	}
}

func TestRedispatchedOldAttemptDoesNotOverwriteManagedLog(t *testing.T) {
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-logs") {
				return colab.RunResult{
					Stdout: makeTaskLogsStdout("failed", "run", "ltx-undistilled", "old-failed-attempt-log", false),
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr, _ := newTestManagerWithSession(t, "g4", runner)
	now := time.Now().UTC().Format(time.RFC3339)

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt_redispatched",
			Title:        "sample.mp4",
			InputSource:  "url",
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateSucceeded,
			Stage:        "succeeded",
			AssignedNode: "default::g5",
			RemoteTaskID: "jasna_b0222222",
			Attempts: []TaskAttempt{
				{
					Attempt:      1,
					NodeKey:      "default::g4",
					RemoteTaskID: "jasna_a0111111",
					StartedAt:    now,
					FinishedAt:   now,
					Status:       "failed",
				},
				{
					Attempt:      2,
					NodeKey:      "default::g5",
					RemoteTaskID: "jasna_b0222222",
					StartedAt:    now,
					FinishedAt:   now,
					Status:       "succeeded",
				},
			},
			CreatedAt:  now,
			FinishedAt: now,
			UpdatedAt:  now,
		},
	})
	mgr.taskLogStore.Save("mt_redispatched", "default::g5", "jasna_b0222222", "new-succeeded-attempt-log")

	// Overview on g4 reports the old failed attempt still carrying PoolTaskID: "mt_redispatched".
	call := mgr.startTaskLogSync("mt_redispatched", "default::g4", "jasna_a0111111", true)
	if call != nil {
		select {
		case <-call.done:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for old attempt sync")
		}
	}

	managedLog, ok := mgr.taskLogStore.LoadManaged("mt_redispatched", LogTailAll)
	if !ok || managedLog != "new-succeeded-attempt-log" {
		t.Fatalf("expected pool_mt_redispatched log to remain untouched, got ok=%v log=%q", ok, managedLog)
	}
	oldAttemptLog, okOld := mgr.taskLogStore.LoadSessionTask("default::g4", "jasna_a0111111", LogTailAll)
	if !okOld || oldAttemptLog != "old-failed-attempt-log" {
		t.Fatalf("expected superseded old attempt to archive under node_* key, got ok=%v log=%q", okOld, oldAttemptLog)
	}
}
