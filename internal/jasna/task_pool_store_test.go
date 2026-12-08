package jasna

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestTaskPoolStorePersistenceAndRecovery(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna-task-pool.json")
	store := NewTaskPoolStore(storePath)

	now := time.Now().UTC().Format(time.RFC3339)
	tasks := []ManagedTask{
		{
			ID:          "mt_11111111",
			Title:       "clip_a.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://example.com/a.mp4", FileName: "clip_a.mp4"},
			Spec: TaskSpec{
				Mode:               "run",
				Model:              "ltx-undistilled",
				OutputFormat:       "mkv",
				Codec:              "hevc",
				CQ:                 18,
				LTXOverlap:         25,
				Upscale:            "span",
				UpscaleHeight:      1440,
				AutoUpload:         true,
				UploadMode:         "rclone",
				UploadSuffix:       ".bin",
				DriveDest:          "gdrive:Jasna/output",
				CleanupStagedInput: true,
			},
			Dispatch: DispatchPolicy{
				Mode:              DispatchModeAuto,
				AllowAutoReassign: true,
				MaxRetries:        2,
			},
			State:            StateDispatching,
			AssignedNode:     "ssh::gpu1",
			AssignedNodeName: "GPU-1",
			RemoteTaskID:     "jasna_abcd1234",
			CreatedAt:        now,
			QueuedAt:         now,
			UpdatedAt:        now,
		},
		{
			ID:          "mt_22222222",
			Title:       "clip_b.mp4",
			InputSource: "rclone",
			InputItem:   &TaskInputItem{Source: "rclone", RclonePath: "gdrive:Raw/b.mp4"},
			Spec: TaskSpec{
				Mode:         "run",
				Model:        "ltx-4step",
				OutputFormat: "mp4",
				Codec:        "h264",
				CQ:           20,
			},
			Dispatch:  DispatchPolicy{Mode: DispatchModePool, CandidateNodes: []string{"ssh::gpu1", "ssh::gpu2"}},
			State:     StateDispatching, // No RemoteTaskID -> should revert to pending on reload
			CreatedAt: now,
			QueuedAt:  now,
			UpdatedAt: now,
		},
		{
			ID:          "mt_33333333",
			Title:       "clip_c.mp4",
			InputSource: "shared_path",
			InputItem:   &TaskInputItem{Source: "shared_path", Path: "/mnt/nas/c.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx", OutputFormat: "mp4", Codec: "hevc", CQ: 20},
			Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "local::host", TargetGPU: "1"},
			State:       StatePending,
			CreatedAt:   now,
			QueuedAt:    now,
			UpdatedAt:   now,
		},
	}

	added := store.AddBatch(tasks)
	if len(added) != 3 {
		t.Fatalf("expected 3 tasks added, got %d", len(added))
	}
	if added[0].QueueOrder != 1 || added[1].QueueOrder != 2 || added[2].QueueOrder != 3 {
		t.Fatalf("expected sequential QueueOrder 1,2,3, got %d,%d,%d", added[0].QueueOrder, added[1].QueueOrder, added[2].QueueOrder)
	}

	// Reload from disk into a fresh store instance
	reloaded := NewTaskPoolStore(storePath)
	t1, ok1 := reloaded.Get("mt_11111111")
	if !ok1 || t1.State != StateRunning {
		t.Fatalf("expected mt_11111111 with RemoteTaskID to recover as running, got ok=%v state=%q", ok1, t1.State)
	}
	if t1.Spec.CQ != 18 || t1.Spec.Upscale != "span" || t1.Spec.DriveDest != "gdrive:Jasna/output" || !t1.Spec.CleanupStagedInput {
		t.Fatalf("full TaskSpec fields were not preserved across disk reload: %+v", t1.Spec)
	}

	t2, ok2 := reloaded.Get("mt_22222222")
	if !ok2 || t2.State != StatePending || t2.AssignedNode != "" {
		t.Fatalf("expected mt_22222222 without RemoteTaskID to revert to pending, got state=%q node=%q", t2.State, t2.AssignedNode)
	}

	// Reorder pending tasks
	ordered, err := reloaded.ReorderPending([]string{"mt_33333333", "mt_22222222"})
	if err != nil {
		t.Fatalf("ReorderPending failed: %v", err)
	}
	if len(ordered) != 2 || ordered[0] != "mt_33333333" || ordered[1] != "mt_22222222" {
		t.Fatalf("unexpected reorder output: %v", ordered)
	}
	pendingList := reloaded.PendingTasksOrdered()
	if len(pendingList) != 2 || pendingList[0].ID != "mt_33333333" {
		t.Fatalf("expected mt_33333333 first in pending queue, got %v", pendingList)
	}
}

func TestTaskPoolStoreTerminalEvictionCap(t *testing.T) {
	store := NewTaskPoolStore("")
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	batch := make([]ManagedTask, 0, maxPersistedPoolTasks+5)
	for i := 0; i < maxPersistedPoolTasks+5; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339)
		st := StateSucceeded
		if i == 0 {
			// Oldest task is still pending -> must NOT be evicted!
			st = StatePending
		}
		batch = append(batch, ManagedTask{
			ID:        fmt.Sprintf("mt_%08x", i+1),
			Title:     fmt.Sprintf("vid_%d", i+1),
			State:     st,
			CreatedAt: ts,
			UpdatedAt: ts,
		})
	}
	store.AddBatch(batch)
	list := store.List()
	if len(list) != maxPersistedPoolTasks {
		t.Fatalf("expected pool store capped at %d, got %d", maxPersistedPoolTasks, len(list))
	}
	if _, ok := store.Get("mt_00000001"); !ok {
		t.Fatalf("expected active pending task mt_00000001 to survive terminal eviction")
	}
	if _, ok := store.Get("mt_00000002"); ok {
		t.Fatalf("expected oldest terminal task mt_00000002 to be evicted first")
	}
}

func TestTaskPoolStoreDisabledNodesPersistence(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna-task-pool.json")
	store := NewTaskPoolStore(storePath)

	if store.IsNodeDispatchDisabled("ssh::gpu1") {
		t.Fatal("expected initial ssh::gpu1 dispatch enabled")
	}
	if !store.SetNodeDispatchDisabled("ssh::gpu1", true) {
		t.Fatal("expected SetNodeDispatchDisabled(true) to report changed")
	}
	if store.SetNodeDispatchDisabled("ssh::gpu1", true) {
		t.Fatal("expected idempotent SetNodeDispatchDisabled(true) to return false")
	}
	if !store.IsNodeDispatchDisabled("ssh::gpu1") {
		t.Fatal("expected ssh::gpu1 disabled")
	}
	// Also normalize default-scoped colab key equivalently
	if !store.SetNodeDispatchDisabled("default::colab1", true) {
		t.Fatal("expected SetNodeDispatchDisabled on default::colab1 to report changed")
	}
	if !store.IsNodeDispatchDisabled("colab1") {
		t.Fatal("expected normalized lookup for colab1 to report disabled")
	}

	reloaded := NewTaskPoolStore(storePath)
	if !reloaded.IsNodeDispatchDisabled("ssh::gpu1") || !reloaded.IsNodeDispatchDisabled("default::colab1") {
		t.Fatalf("expected disabled nodes to survive reload, got %v", reloaded.ListDisabledNodes())
	}

	if !reloaded.SetNodeDispatchDisabled("ssh::gpu1", false) {
		t.Fatal("expected re-enabling ssh::gpu1 to report changed")
	}
	reloaded2 := NewTaskPoolStore(storePath)
	if reloaded2.IsNodeDispatchDisabled("ssh::gpu1") {
		t.Fatal("expected re-enabled ssh::gpu1 to stay enabled after reload")
	}
	if !reloaded2.IsNodeDispatchDisabled("colab1") {
		t.Fatal("expected colab1 to remain disabled")
	}
}
