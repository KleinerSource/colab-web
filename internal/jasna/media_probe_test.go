package jasna

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

func TestSchedulerMediaProbingAllInputModes(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "nodea",
		Name:          "Node-A",
		Host:          "10.0.0.1",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 3,
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::nodea", nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["ssh::nodea"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:         "ssh::nodea",
			MaxConcurrent:   3,
			ActiveTaskCount: 3, // Full slots so tasks stay pending while probing runs
			GPUs:            []GPUStatus{{Index: 0, Name: "L4", UtilPercent: 0, MemUsedMB: 100, MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      true,
				ActiveSlots:    3,
				WorkerReady:    true,
				WorkerVersion:  "2.7.3",
				DiskFreeGB:     100,
			},
		},
	}
	mgr.mu.Unlock()

	mgr.scheduler.probeMediaFn = func(_ context.Context, session string, paths []string, dir string) ([]MediaProbeItem, error) {
		if session != "ssh::nodea" {
			return nil, nil
		}
		if dir == "/content/batch_dir" {
			return []MediaProbeItem{
				{Path: "/content/batch_dir/d1.mp4", FileSizeBytes: 1000, MediaDurationSec: 30.0, FrameCount: 900, FPS: 30},
				{Path: "/content/batch_dir/d2.mp4", FileSizeBytes: 2500, MediaDurationSec: 60.0, FrameCount: 1800, FPS: 30},
			}, nil
		}
		out := make([]MediaProbeItem, 0, len(paths))
		for _, p := range paths {
			switch p {
			case "/content/drive/MyDrive/Jasna/input/shared.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 1500000000, MediaDurationSec: 420.5, FrameCount: 12602, FPS: 29.97})
			case "/content/local/single.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 800000000, MediaDurationSec: 180.0, FrameCount: 4320, FPS: 24})
			case "/content/local/m1.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 500000, MediaDurationSec: 10.0, FrameCount: 300, FPS: 30})
			case "/content/local/m2.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 700000, MediaDurationSec: 15.0, FrameCount: 900, FPS: 60})
			}
		}
		return out, nil
	}

	// 1. Shared path
	respShared, err := mgr.scheduler.PublishTasks(context.Background(), PublishTasksRequest{
		InputSource: "shared_path",
		InputPath:   "/content/drive/MyDrive/Jasna/input/shared.mp4",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true},
	})
	if err != nil || len(respShared.Tasks) != 1 {
		t.Fatalf("publish shared_path failed: err=%v resp=%+v", err, respShared)
	}

	// 2. Node single video (remote)
	respRemote, err := mgr.scheduler.PublishTasks(context.Background(), PublishTasksRequest{
		InputSource: "remote",
		InputPath:   "/content/local/single.mp4",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::nodea"},
	})
	if err != nil || len(respRemote.Tasks) != 1 {
		t.Fatalf("publish remote failed: err=%v resp=%+v", err, respRemote)
	}

	// 3. Node multi-video merged (batch single_batch, mixed FPS)
	respBatch, err := mgr.scheduler.PublishTasks(context.Background(), PublishTasksRequest{
		InputSource: "batch",
		InputPaths:  []string{"/content/local/m1.mp4", "/content/local/m2.mp4"},
		SplitMode:   SplitModeSingleBatch,
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::nodea"},
	})
	if err != nil || len(respBatch.Tasks) != 1 {
		t.Fatalf("publish batch failed: err=%v resp=%+v", err, respBatch)
	}

	// 4. Node directory (dir)
	respDir, err := mgr.scheduler.PublishTasks(context.Background(), PublishTasksRequest{
		InputSource: "dir",
		InputDir:    "/content/batch_dir",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::nodea"},
	})
	if err != nil || len(respDir.Tasks) != 1 {
		t.Fatalf("publish dir failed: err=%v resp=%+v", err, respDir)
	}

	// Wait for async probes
	mgr.scheduler.wg.Wait()

	// Assert shared_path
	gotShared, _ := mgr.poolStore.Get(respShared.Tasks[0].ID)
	if gotShared.FileSizeBytes != 1500000000 || gotShared.MediaDurationSec != 420.5 || gotShared.FrameCount != 12602 || gotShared.FPS != 29.97 {
		t.Fatalf("unexpected shared_path media: %+v", gotShared)
	}

	// Assert remote single
	gotRemote, _ := mgr.poolStore.Get(respRemote.Tasks[0].ID)
	if gotRemote.FileSizeBytes != 800000000 || gotRemote.MediaDurationSec != 180.0 || gotRemote.FrameCount != 4320 || gotRemote.FPS != 24 {
		t.Fatalf("unexpected remote media: %+v", gotRemote)
	}

	// Assert batch single_batch (mixed FPS -> task FPS 0, totals summed)
	gotBatch, _ := mgr.poolStore.Get(respBatch.Tasks[0].ID)
	if gotBatch.FileSizeBytes != 1200000 || gotBatch.MediaDurationSec != 25.0 || gotBatch.FrameCount != 1200 || gotBatch.FPS != 0 {
		t.Fatalf("unexpected batch aggregate media: size=%d dur=%.2f frames=%d fps=%.2f",
			gotBatch.FileSizeBytes, gotBatch.MediaDurationSec, gotBatch.FrameCount, gotBatch.FPS)
	}
	if len(gotBatch.InputItems) != 2 || gotBatch.InputItems[0].FrameCount != 300 || gotBatch.InputItems[1].FPS != 60 {
		t.Fatalf("unexpected batch input_items media: %+v", gotBatch.InputItems)
	}

	// Assert dir (populates Items + TotalItems, keeps InputItems empty!)
	gotDir, _ := mgr.poolStore.Get(respDir.Tasks[0].ID)
	if len(gotDir.InputItems) != 0 {
		t.Fatalf("dir task must NOT populate InputItems, got %+v", gotDir.InputItems)
	}
	if gotDir.TotalItems != 2 || len(gotDir.Items) != 2 {
		t.Fatalf("expected dir TotalItems=2 Items=2, got total=%d len=%d", gotDir.TotalItems, len(gotDir.Items))
	}
	if gotDir.FileSizeBytes != 3500 || gotDir.MediaDurationSec != 90.0 || gotDir.FrameCount != 2700 || gotDir.FPS != 30 {
		t.Fatalf("unexpected dir aggregate media: size=%d dur=%.2f frames=%d fps=%.2f",
			gotDir.FileSizeBytes, gotDir.MediaDurationSec, gotDir.FrameCount, gotDir.FPS)
	}
}

func TestSyncAndTaskStorePreserveMediaMetadata(t *testing.T) {
	taskStore := NewTaskStore("")
	taskStore.Upsert(TaskStatus{
		ID:               "t1",
		Session:          "ssh::node1",
		InputSource:      "batch",
		Stage:            "queued",
		FileSizeBytes:    3000,
		MediaDurationSec: 45.5,
		FrameCount:       1365,
		FPS:              30,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/a.mp4", FileSizeBytes: 1000, MediaDurationSec: 15.5, FrameCount: 465, FPS: 30, Stage: "pending"},
			{Index: 1, InputPath: "/b.mp4", FileSizeBytes: 2000, MediaDurationSec: 30.0, FrameCount: 900, FPS: 30, Stage: "pending"},
		},
	})

	// Simulate remote update omitting media metadata fields (zeros)
	merged := taskStore.MergeSessionTasks("ssh::node1", []TaskStatus{
		{
			ID:          "t1",
			Session:     "ssh::node1",
			InputSource: "batch",
			Stage:       "processing",
			Items: []TaskItemStatus{
				{Index: 0, InputPath: "/a.mp4", Stage: "processing", Progress: 50},
				{Index: 1, InputPath: "/b.mp4", Stage: "pending", Progress: 0},
			},
		},
	}, time.Now())

	if len(merged) != 1 {
		t.Fatalf("expected 1 merged task, got %d", len(merged))
	}
	if merged[0].FileSizeBytes != 3000 || merged[0].MediaDurationSec != 45.5 || merged[0].FrameCount != 1365 || merged[0].FPS != 30 {
		t.Fatalf("expected preserved task media metadata, got %+v", merged[0])
	}
	if merged[0].Items[0].FileSizeBytes != 1000 || merged[0].Items[1].FrameCount != 900 || merged[0].Items[1].FPS != 30 {
		t.Fatalf("expected preserved item media metadata, got %+v", merged[0].Items)
	}

	// Verify mergeTaskMediaMetadata preserves probed ManagedTask info across empty remote fields
	mt := ManagedTask{
		ID:               "mt_1",
		InputSource:      "dir",
		TotalItems:       1,
		FileSizeBytes:    5000,
		MediaDurationSec: 60,
		FrameCount:       1800,
		FPS:              30,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/dir/v1.mp4", FileSizeBytes: 5000, MediaDurationSec: 60, FrameCount: 1800, FPS: 30, Stage: "pending"},
		},
	}
	mergeTaskMediaMetadata(&mt, TaskStatus{
		Stage: "processing",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/dir/v1.mp4", Stage: "processing", Progress: 20},
		},
	})
	if mt.FileSizeBytes != 5000 || mt.MediaDurationSec != 60 || mt.FrameCount != 1800 || mt.FPS != 30 {
		t.Fatalf("mergeTaskMediaMetadata lost probed metadata: %+v", mt)
	}
}
