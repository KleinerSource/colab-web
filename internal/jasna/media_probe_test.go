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
				{Path: "/content/batch_dir/d1.mp4", FileSizeBytes: 1000, MediaDurationSec: 30.0, FrameCount: 900, FPS: 30, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 5000000},
				{Path: "/content/batch_dir/d2.mp4", FileSizeBytes: 2500, MediaDurationSec: 60.0, FrameCount: 1800, FPS: 30, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 8000000},
			}, nil
		}
		out := make([]MediaProbeItem, 0, len(paths))
		for _, p := range paths {
			switch p {
			case "/content/drive/MyDrive/Jasna/input/shared.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 1500000000, MediaDurationSec: 420.5, FrameCount: 12602, FPS: 29.97, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 28500000})
			case "/content/local/single.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 800000000, MediaDurationSec: 180.0, FrameCount: 4320, FPS: 24, VideoWidth: 3840, VideoHeight: 2160, BitrateBps: 35500000})
			case "/content/local/m1.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 500000, MediaDurationSec: 10.0, FrameCount: 300, FPS: 30, VideoWidth: 1280, VideoHeight: 720, BitrateBps: 4000000})
			case "/content/local/m2.mp4":
				out = append(out, MediaProbeItem{Path: p, FileSizeBytes: 700000, MediaDurationSec: 15.0, FrameCount: 900, FPS: 60, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 6000000})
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
	if gotShared.FileSizeBytes != 1500000000 || gotShared.MediaDurationSec != 420.5 || gotShared.FrameCount != 12602 || gotShared.FPS != 29.97 ||
		gotShared.VideoWidth != 1920 || gotShared.VideoHeight != 1080 || gotShared.BitrateBps != 28500000 {
		t.Fatalf("unexpected shared_path media: %+v", gotShared)
	}

	// Assert remote single
	gotRemote, _ := mgr.poolStore.Get(respRemote.Tasks[0].ID)
	if gotRemote.FileSizeBytes != 800000000 || gotRemote.MediaDurationSec != 180.0 || gotRemote.FrameCount != 4320 || gotRemote.FPS != 24 ||
		gotRemote.VideoWidth != 3840 || gotRemote.VideoHeight != 2160 || gotRemote.BitrateBps != 35500000 {
		t.Fatalf("unexpected remote media: %+v", gotRemote)
	}

	// Assert batch single_batch (mixed FPS + mixed resolution -> task FPS 0 & res 0x0, duration-weighted bitrate 5200000)
	gotBatch, _ := mgr.poolStore.Get(respBatch.Tasks[0].ID)
	if gotBatch.FileSizeBytes != 1200000 || gotBatch.MediaDurationSec != 25.0 || gotBatch.FrameCount != 1200 || gotBatch.FPS != 0 ||
		gotBatch.VideoWidth != 0 || gotBatch.VideoHeight != 0 || gotBatch.BitrateBps != 5200000 {
		t.Fatalf("unexpected batch aggregate media: size=%d dur=%.2f frames=%d fps=%.2f res=%dx%d br=%d",
			gotBatch.FileSizeBytes, gotBatch.MediaDurationSec, gotBatch.FrameCount, gotBatch.FPS, gotBatch.VideoWidth, gotBatch.VideoHeight, gotBatch.BitrateBps)
	}
	if len(gotBatch.InputItems) != 2 || gotBatch.InputItems[0].FrameCount != 300 || gotBatch.InputItems[1].FPS != 60 || gotBatch.InputItems[0].VideoWidth != 1280 || gotBatch.InputItems[1].BitrateBps != 6000000 {
		t.Fatalf("unexpected batch input_items media: %+v", gotBatch.InputItems)
	}

	// Assert dir (populates Items + TotalItems, keeps InputItems empty, uniform resolution 1920x1080, weighted bitrate 7000000)
	gotDir, _ := mgr.poolStore.Get(respDir.Tasks[0].ID)
	if len(gotDir.InputItems) != 0 {
		t.Fatalf("dir task must NOT populate InputItems, got %+v", gotDir.InputItems)
	}
	if gotDir.TotalItems != 2 || len(gotDir.Items) != 2 {
		t.Fatalf("expected dir TotalItems=2 Items=2, got total=%d len=%d", gotDir.TotalItems, len(gotDir.Items))
	}
	if gotDir.FileSizeBytes != 3500 || gotDir.MediaDurationSec != 90.0 || gotDir.FrameCount != 2700 || gotDir.FPS != 30 ||
		gotDir.VideoWidth != 1920 || gotDir.VideoHeight != 1080 || gotDir.BitrateBps != 7000000 {
		t.Fatalf("unexpected dir aggregate media: size=%d dur=%.2f frames=%d fps=%.2f res=%dx%d br=%d",
			gotDir.FileSizeBytes, gotDir.MediaDurationSec, gotDir.FrameCount, gotDir.FPS, gotDir.VideoWidth, gotDir.VideoHeight, gotDir.BitrateBps)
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
		VideoWidth:       1920,
		VideoHeight:      1080,
		BitrateBps:       5000000,
		OutputMedia: &OutputMediaInfo{
			FileSizeBytes:    4500,
			MediaDurationSec: 45.5,
			FrameCount:       1365,
			FPS:              30,
			VideoWidth:       1920,
			VideoHeight:      1080,
			BitrateBps:       7912000,
		},
		Items: []TaskItemStatus{
			{
				Index: 0, InputPath: "/a.mp4", FileSizeBytes: 1000, MediaDurationSec: 15.5, FrameCount: 465, FPS: 30,
				VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 4500000,
				OutputMedia: &OutputMediaInfo{FileSizeBytes: 1500, MediaDurationSec: 15.5, FrameCount: 465, FPS: 30, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 774000},
				Stage:       "pending",
			},
			{Index: 1, InputPath: "/b.mp4", FileSizeBytes: 2000, MediaDurationSec: 30.0, FrameCount: 900, FPS: 30, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 5300000, Stage: "pending"},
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
	if merged[0].FileSizeBytes != 3000 || merged[0].MediaDurationSec != 45.5 || merged[0].FrameCount != 1365 || merged[0].FPS != 30 ||
		merged[0].VideoWidth != 1920 || merged[0].VideoHeight != 1080 || merged[0].BitrateBps != 5000000 {
		t.Fatalf("expected preserved task media metadata, got %+v", merged[0])
	}
	if merged[0].OutputMedia == nil || merged[0].OutputMedia.BitrateBps != 7912000 || merged[0].OutputMedia.VideoWidth != 1920 {
		t.Fatalf("expected preserved task OutputMedia, got %+v", merged[0].OutputMedia)
	}
	if merged[0].Items[0].FileSizeBytes != 1000 || merged[0].Items[0].VideoWidth != 1920 || merged[0].Items[0].OutputMedia == nil || merged[0].Items[0].OutputMedia.BitrateBps != 774000 || merged[0].Items[1].BitrateBps != 5300000 {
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
		VideoWidth:       1920,
		VideoHeight:      1080,
		BitrateBps:       6500000,
		OutputMedia: &OutputMediaInfo{
			FileSizeBytes: 8000, MediaDurationSec: 60, FrameCount: 1800, FPS: 30, VideoWidth: 3840, VideoHeight: 2160, BitrateBps: 10666667,
		},
		Items: []TaskItemStatus{
			{
				Index: 0, InputPath: "/dir/v1.mp4", FileSizeBytes: 5000, MediaDurationSec: 60, FrameCount: 1800, FPS: 30, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 6500000,
				OutputMedia: &OutputMediaInfo{FileSizeBytes: 8000, MediaDurationSec: 60, FrameCount: 1800, FPS: 30, VideoWidth: 3840, VideoHeight: 2160, BitrateBps: 10666667},
				Stage:       "pending",
			},
		},
	}
	mergeTaskMediaMetadata(&mt, TaskStatus{
		Stage: "processing",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/dir/v1.mp4", Stage: "processing", Progress: 20},
		},
	})
	if mt.FileSizeBytes != 5000 || mt.MediaDurationSec != 60 || mt.FrameCount != 1800 || mt.FPS != 30 ||
		mt.VideoWidth != 1920 || mt.VideoHeight != 1080 || mt.BitrateBps != 6500000 {
		t.Fatalf("mergeTaskMediaMetadata lost probed metadata: %+v", mt)
	}
	if mt.OutputMedia == nil || mt.OutputMedia.VideoWidth != 3840 || mt.OutputMedia.BitrateBps != 10666667 {
		t.Fatalf("mergeTaskMediaMetadata lost OutputMedia: %+v", mt.OutputMedia)
	}
}

func TestShouldNotBackfillPersistedSucceededHistory(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "nodeb",
		Name:          "Node-B",
		Host:          "10.0.0.2",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::nodeb", nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	probeCalls := 0
	mgr.scheduler.probeMediaFn = func(_ context.Context, _ string, _ []string, _ string) ([]MediaProbeItem, error) {
		probeCalls++
		return nil, nil
	}

	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:          "mt_hist_old",
		Title:       "old-succeeded.mp4",
		InputSource: "shared_path",
		InputItem:   &TaskInputItem{Source: "shared_path", Path: "/content/drive/MyDrive/Jasna/input/old.mp4"},
		OutputPath:  "/content/outputs/old-LTX.mp4",
		RemotePath:  "/content/drive/MyDrive/Jasna/output/old-LTX.mp4",
		AssignedNode: "ssh::nodeb",
		State:       StateSucceeded,
		Stage:       "succeeded",
		Progress:    100,
		Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::nodeb"},
	}})

	mgr.scheduler.probeIncompletePoolMediaAsync()
	mgr.scheduler.wg.Wait()

	if probeCalls != 0 {
		t.Fatalf("expected persisted StateSucceeded history task NOT to trigger periodic probe, got %d calls", probeCalls)
	}
}

func TestProbeCompletedTaskOutputOnTransition(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "nodec",
		Name:          "Node-C",
		Host:          "10.0.0.3",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::nodec", nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["ssh::nodec"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::nodec",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "L4", UtilPercent: 0, MemUsedMB: 100, MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      true,
				ActiveSlots:    1,
				WorkerReady:    true,
				WorkerVersion:  "2.7.3",
				DriveMounted:   true,
				DiskFreeGB:     100,
			},
		},
	}
	mgr.mu.Unlock()

	mgr.scheduler.probeMediaFn = func(_ context.Context, session string, paths []string, _ string) ([]MediaProbeItem, error) {
		if session != "ssh::nodec" {
			return nil, nil
		}
		out := make([]MediaProbeItem, 0, len(paths))
		for _, p := range paths {
			if p == "/content/drive/MyDrive/Jasna/output/done-LTX.mp4" {
				out = append(out, MediaProbeItem{
					Path: p, FileSizeBytes: 4800000000, MediaDurationSec: 10393.0, FrameCount: 311480, FPS: 29.97,
					VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 3694800,
				})
			}
		}
		return out, nil
	}

	finishedTask := ManagedTask{
		ID:          "mt_done_transition",
		Title:       "done.mp4",
		InputSource: "shared_path",
		InputItem:   &TaskInputItem{Source: "shared_path", Path: "/content/drive/MyDrive/Jasna/input/done.mp4"},
		OutputPath:  "/content/outputs/done-LTX.mp4",
		RemotePath:  "/content/drive/MyDrive/Jasna/output/done-LTX.mp4",
		AssignedNode: "ssh::nodec",
		State:       StateSucceeded,
		Stage:       "succeeded",
		Progress:    100,
		Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::nodec"},
	}
	mgr.poolStore.AddBatch([]ManagedTask{finishedTask})

	mgr.scheduler.probeCompletedTaskOutputAsync(finishedTask)
	mgr.scheduler.wg.Wait()

	got, ok := mgr.poolStore.Get("mt_done_transition")
	if !ok {
		t.Fatal("expected completed task to remain in poolStore")
	}
	if got.VideoWidth != 0 || got.FileSizeBytes != 0 {
		t.Fatalf("expected source fields untouched by output probe, got %+v", got)
	}
	if got.OutputMedia == nil {
		t.Fatal("expected OutputMedia populated on StateSucceeded transition, got nil")
	}
	if got.OutputMedia.FileSizeBytes != 4800000000 || got.OutputMedia.MediaDurationSec != 10393.0 ||
		got.OutputMedia.FrameCount != 311480 || got.OutputMedia.FPS != 29.97 ||
		got.OutputMedia.VideoWidth != 1920 || got.OutputMedia.VideoHeight != 1080 ||
		got.OutputMedia.BitrateBps != 3694800 {
		t.Fatalf("unexpected OutputMedia: %+v", got.OutputMedia)
	}
}

func TestProbeItemsMissingExtendedMeta(t *testing.T) {
	v273 := []MediaProbeItem{{
		Path: "/a.mp4", FileSizeBytes: 1000, MediaDurationSec: 10, FrameCount: 300, FPS: 30,
	}}
	if !probeItemsMissingExtendedMeta(v273) {
		t.Fatal("expected v273 probe item without resolution/bitrate to trigger fallback")
	}
	v274 := []MediaProbeItem{{
		Path: "/a.mp4", FileSizeBytes: 1000, MediaDurationSec: 10, FrameCount: 300, FPS: 30, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 800000,
	}}
	if probeItemsMissingExtendedMeta(v274) {
		t.Fatal("expected v274 probe item with resolution and bitrate not to trigger fallback")
	}
	missingFile := []MediaProbeItem{{
		Path: "/missing.mp4", Error: "no such file",
	}}
	if probeItemsMissingExtendedMeta(missingFile) {
		t.Fatal("expected missing file error not to trigger fallback")
	}
}
