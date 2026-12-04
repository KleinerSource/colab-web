package jasna

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

func TestValidatePublishRequest(t *testing.T) {
	// 1. Auto dispatch rejects node-local remote/dir inputs
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "remote",
		InputPath:   "/content/a.mp4",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}); err == nil {
		t.Fatalf("expected auto dispatch to reject node-local remote path")
	}

	// 2. Pool dispatch requires at least 1 candidate node
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/a.mp4"},
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModePool},
	}); err == nil {
		t.Fatalf("expected pool dispatch without candidate nodes to fail")
	}

	// 3. Valid URLs line syntax parses into Inputs cleanly
	req := PublishTasksRequest{
		InputSource: "url",
		URLs: []string{
			"https://cdn.example.com/1.mp4 | ep01.mp4",
			"# comment",
			"https://cdn.example.com/2.mp4",
		},
		Mode:     "run",
		Model:    "ltx-undistilled",
		Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true},
	}
	if err := ValidatePublishRequest(&req); err != nil {
		t.Fatalf("expected valid publish request, got %v", err)
	}
	if len(req.Inputs) != 2 || req.Inputs[0].FileName != "ep01.mp4" || req.Inputs[1].URL != "https://cdn.example.com/2.mp4" {
		t.Fatalf("unexpected parsed inputs: %+v", req.Inputs)
	}

	// 4. Trial allows multiple inputs when split into independent tasks, but rejects single_batch and dir
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/a.mp4", "https://example.com/b.mp4"},
		Mode:        "trial",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}); err != nil {
		t.Fatalf("expected trial mode with >1 video in split mode to pass, got %v", err)
	}
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/a.mp4", "https://example.com/b.mp4"},
		SplitMode:   SplitModeSingleBatch,
		Mode:        "trial",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}); err == nil {
		t.Fatalf("expected trial mode with >1 video and single_batch to fail")
	}
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "dir",
		InputDir:    "/content/inputs",
		Mode:        "trial",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::node1"},
	}); err == nil {
		t.Fatalf("expected trial mode with dir input to fail")
	}
}

func TestSchedulerEligibilityScoringAndDispatch(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "nodea",
		Name:          "Node-A (Idle 2GPU)",
		Host:          "10.0.0.1",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "nodeb",
		Name:          "Node-B (Unactivated)",
		Host:          "10.0.0.2",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "nodec",
		Name:          "Node-C (Busy 1GPU)",
		Host:          "10.0.0.3",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 3,
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::nodea", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090", "RTX 4090"}, GPUCount: 2, ProbedAtSec: time.Now().Unix()})
	reg.UpdateProbeCache("ssh::nodeb", nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: time.Now().Unix()})
	reg.UpdateProbeCache("ssh::nodec", nodes.ProbeSummary{Online: true, GPUNames: []string{"A100"}, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	// Seed overviewCache for the three nodes
	mgr.mu.Lock()
	mgr.overviewCache["ssh::nodea"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::nodea",
			MaxConcurrent: 3,
			GPUs: []GPUStatus{
				{Index: 0, Name: "RTX 4090", UtilPercent: 5, MemUsedMB: 1000, MemTotalMB: 24576},
				{Index: 1, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
			},
			Env: EnvStatus{
				JasnaInstalled:  true,
				JasnaVersion:    "1.2.0",
				Activated:       true,
				WorkerReady:     true,
				WorkerVersion:   "2.2.0",
				RcloneInstalled: true,
				RcloneConfigured: true,
				DiskFreeGB:      120,
			},
		},
	}
	mgr.overviewCache["ssh::nodeb"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::nodeb",
			MaxConcurrent: 3,
			GPUs:          []GPUStatus{{Index: 0, Name: "L4", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      false, // Incomplete for run mode!
				WorkerReady:    true,
				WorkerVersion:  "2.2.0",
				DiskFreeGB:     80,
			},
		},
	}
	mgr.overviewCache["ssh::nodec"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:         "ssh::nodec",
			MaxConcurrent:   3,
			ActiveTaskCount: 1, // Already running 1/1 auto slot!
			GPUs:            []GPUStatus{{Index: 0, Name: "A100", UtilPercent: 95, MemUsedMB: 38000, MemTotalMB: 40960}},
			Env: EnvStatus{
				JasnaInstalled:   true,
				Activated:        true,
				ActiveSlots:      1,
				WorkerReady:      true,
				WorkerVersion:    "2.2.0",
				RcloneInstalled:  true,
				RcloneConfigured: true,
				DiskFreeGB:       150,
			},
		},
	}
	mgr.mu.Unlock()

	cands := mgr.EvaluateNodeReadiness(context.Background())
	if len(cands) != 3 {
		t.Fatalf("expected 3 candidate nodes, got %d", len(cands))
	}
	candMap := make(map[string]NodeScheduleCandidate, 3)
	for _, c := range cands {
		candMap[c.NodeKey] = c
	}
	if !candMap["ssh::nodea"].EligibleForRun || candMap["ssh::nodea"].FreeSlots != 2 {
		t.Fatalf("expected nodea eligible with 2 free slots, got %+v", candMap["ssh::nodea"])
	}
	if candMap["ssh::nodeb"].EligibleForRun || !candMap["ssh::nodeb"].EligibleForTrial {
		t.Fatalf("expected nodeb ineligible for run but eligible for trial, got %+v", candMap["ssh::nodeb"])
	}
	if candMap["ssh::nodec"].FreeSlots != 0 {
		t.Fatalf("expected nodec 0 free slots, got %+v", candMap["ssh::nodec"])
	}

	// Test selection picks nodea for run URL task
	sampleTask := ManagedTask{
		ID:          "mt_test0001",
		InputSource: "url",
		InputItem:   &TaskInputItem{Source: "url", URL: "https://example.com/v.mp4"},
		Spec:        TaskSpec{Mode: "run", UploadMode: "none"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}
	picked, reason := mgr.scheduler.selectBestNodeForTask(cands, sampleTask)
	if picked == nil || picked.NodeKey != "ssh::nodea" {
		t.Fatalf("expected nodea to be selected, got picked=%v reason=%q", picked, reason)
	}

	// Test pool mode restricted to nodeb only fails with clear activation reason
	poolTask := sampleTask
	poolTask.Dispatch = DispatchPolicy{Mode: DispatchModePool, CandidateNodes: []string{"ssh::nodeb"}}
	picked, reason = mgr.scheduler.selectBestNodeForTask(cands, poolTask)
	if picked != nil || !strings.Contains(reason, "未在线激活") {
		t.Fatalf("expected pool restricted to nodeb to report unactivated reason, got picked=%v reason=%q", picked, reason)
	}

	// Test PublishTasks split mode creates 2 tasks & persists locally; Pause/Unpause/Cancel/Sync lifecycle
	noUpload := false
	pubResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/1.mp4", "https://example.com/2.mp4"},
		SplitMode:   SplitModeSplit,
		Mode:        "run",
		Model:       "ltx-undistilled",
		AutoUpload:  &noUpload,
		UploadMode:  "none",
		// Target unavailable node so tasks stay pending cleanly without invoking SSH transport in this unit test
		Dispatch: DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::offline_mock"},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks split failed: %v", err)
	}
	if len(pubResp.Tasks) != 2 || pubResp.BatchID == "" {
		t.Fatalf("expected 2 split tasks with BatchID, got %d (%q)", len(pubResp.Tasks), pubResp.BatchID)
	}
	if pubResp.Tasks[0].State != StatePending || !strings.Contains(pubResp.Tasks[0].WaitReason, "offline_mock") {
		t.Fatalf("expected pending task with clear wait reason, got state=%q wait=%q", pubResp.Tasks[0].State, pubResp.Tasks[0].WaitReason)
	}

	// Single batch mode merges 2 inputs into 1 task
	batchResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/3.mp4", "https://example.com/4.mp4"},
		SplitMode:   SplitModeSingleBatch,
		Mode:        "run",
		Model:       "ltx-4step",
		AutoUpload:  &noUpload,
		UploadMode:  "none",
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::offline_mock"},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks single_batch failed: %v", err)
	}
	if len(batchResp.Tasks) != 1 || batchResp.Tasks[0].InputSource != "batch" || len(batchResp.Tasks[0].InputItems) != 2 {
		t.Fatalf("expected 1 merged batch task with 2 input_items, got %+v", batchResp.Tasks)
	}

	// Pause, unpause, sync terminal state, and redispatch
	tID := pubResp.Tasks[0].ID
	paused, err := mgr.PauseManagedTask(tID)
	if err != nil || paused.State != StatePaused {
		t.Fatalf("PauseManagedTask failed: %+v err=%v", paused, err)
	}
	unpaused, err := mgr.UnpauseManagedTask(tID)
	if err != nil || unpaused.State != StatePending {
		t.Fatalf("UnpauseManagedTask failed: %+v err=%v", unpaused, err)
	}

	// Simulate running task synced from nodeA overview -> succeeds -> frees slot & records attempt
	_, _ = mgr.poolStore.Update(tID, func(mt *ManagedTask) error {
		mt.State = StateRunning
		mt.AssignedNode = "ssh::nodea"
		mt.AssignedNodeName = "Node-A"
		mt.RemoteTaskID = "jasna_deadbeef"
		mt.Attempts = []TaskAttempt{{Attempt: 1, NodeKey: "ssh::nodea", RemoteTaskID: "jasna_deadbeef", StartedAt: time.Now().UTC().Format(time.RFC3339), Status: "running"}}
		return nil
	})
	mgr.scheduler.SyncNodeOverview("ssh::nodea", &DeviceOverview{
		Session: "ssh::nodea",
		Tasks: []TaskStatus{{
			ID:         "jasna_deadbeef",
			PoolTaskID: tID,
			Stage:      "succeeded",
			Progress:   100,
			OutputPath: "/root/jasna-workspace/jasna-jobs/jasna_deadbeef/1-LTX.mp4",
			FinishedAt: time.Now().UTC().Format(time.RFC3339),
		}},
	})
	doneTask, ok := mgr.GetManagedTask(tID)
	if !ok || doneTask.State != StateSucceeded || len(doneTask.Attempts) != 1 || doneTask.Attempts[0].Status != "succeeded" {
		t.Fatalf("expected synced succeeded task with closed attempt, got %+v", doneTask)
	}

	// Verify TaskPoolSnapshot JSON round-trip
	snap := mgr.GetTaskPoolSnapshot(context.Background())
	rawJSON, err := json.Marshal(snap)
	if err != nil || len(rawJSON) == 0 {
		t.Fatalf("marshal TaskPoolSnapshot failed: %v", err)
	}
}

func TestPublishStripsNodePathsAndEnforcesPinnedInputs(t *testing.T) {
	// 1. Auto/pool must reject remote, batch, and dir
	for _, dm := range []DispatchMode{DispatchModeAuto, DispatchModePool} {
		cand := []string{}
		if dm == DispatchModePool {
			cand = []string{"ssh::n1"}
		}
		if err := ValidatePublishRequest(&PublishTasksRequest{
			InputSource: "remote",
			InputPath:   "/mnt/local/a.mp4",
			Mode:        "run",
			Model:       "ltx",
			Dispatch:    DispatchPolicy{Mode: dm, CandidateNodes: cand},
		}); err == nil {
			t.Fatalf("expected error for mode %s with remote input", dm)
		}
		if err := ValidatePublishRequest(&PublishTasksRequest{
			InputSource: "batch",
			InputPaths:  []string{"/mnt/local/a.mp4", "/mnt/local/b.mp4"},
			Mode:        "run",
			Model:       "ltx",
			Dispatch:    DispatchPolicy{Mode: dm, CandidateNodes: cand},
		}); err == nil {
			t.Fatalf("expected error for mode %s with batch remote paths", dm)
		}
		if err := ValidatePublishRequest(&PublishTasksRequest{
			InputSource: "dir",
			InputDir:    "/mnt/local/in",
			Mode:        "run",
			Model:       "ltx",
			Dispatch:    DispatchPolicy{Mode: dm, CandidateNodes: cand},
		}); err == nil {
			t.Fatalf("expected error for mode %s with dir input", dm)
		}
	}

	// 2. Reject drive_mount on publish, and strip all node-local paths & drive_dest
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/v1.mp4"},
		Mode:        "run",
		Model:       "ltx",
		UploadMode:  "drive_mount",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}); err == nil {
		t.Fatalf("expected error when UploadMode=drive_mount on publish")
	}

	req := PublishTasksRequest{
		InputSource:  "url",
		URLs:         []string{"https://example.com/v1.mp4"},
		Mode:         "run",
		Model:        "ltx",
		OutputPath:   "/tmp/custom-out.mp4",
		OutputDir:    "/tmp/custom-dir",
		LocalCopyDir: "/tmp/custom-archive",
		UploadMode:   "local_dir",
		DriveDest:    "/content/drive/MyDrive/hacked",
		Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
	}
	if err := ValidatePublishRequest(&req); err != nil {
		t.Fatalf("ValidatePublishRequest(url/local_dir) failed: %v", err)
	}
	if req.OutputPath != "" || req.OutputDir != "" || req.LocalCopyDir != "" || req.DriveDest != "" {
		t.Fatalf("expected node-local paths and driveDest stripped, got outPath=%q outDir=%q localCopy=%q driveDest=%q",
			req.OutputPath, req.OutputDir, req.LocalCopyDir, req.DriveDest)
	}

	reqRclone := PublishTasksRequest{
		InputSource: "rclone",
		Inputs:      []TaskInputItem{{Source: "rclone", RclonePath: "gdrive:in/a.mp4"}},
		Mode:        "run",
		Model:       "ltx",
		UploadMode:  "rclone",
		DriveDest:   "gdrive:Jasna/custom",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}
	if err := ValidatePublishRequest(&reqRclone); err != nil {
		t.Fatalf("ValidatePublishRequest(rclone) failed: %v", err)
	}
	if reqRclone.DriveDest != "" {
		t.Fatalf("expected DriveDest stripped even when UploadMode=rclone, got %q", reqRclone.DriveDest)
	}

	// Verify empty UploadMode follows node config during eligibility checks
	if ok, reason := checkNodeEligibleForTask(NodeScheduleCandidate{
		NodeKey:         "ssh::n1",
		Online:          true,
		OverviewReady:   true,
		JasnaInstalled:  true,
		Activated:       true,
		SupportsStaging: true,
		RcloneReady:     false,
		DiskFreeGB:      50,
		FreeSlots:       1,
	}, ManagedTask{
		InputSource: "url",
		Spec:        TaskSpec{Mode: "run", AutoUpload: true, UploadMode: ""},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}, config.JasnaConfig{UploadMode: "rclone"}); ok || !strings.Contains(reason, "rclone") {
		t.Fatalf("expected empty UploadMode with node UploadMode=rclone and !RcloneReady to reject, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := checkNodeEligibleForTask(NodeScheduleCandidate{
		NodeKey:         "ssh::n1",
		Online:          true,
		OverviewReady:   true,
		JasnaInstalled:  true,
		Activated:       true,
		SupportsStaging: true,
		RcloneReady:     true,
		DiskFreeGB:      50,
		FreeSlots:       1,
	}, ManagedTask{
		InputSource: "url",
		Spec:        TaskSpec{Mode: "run", AutoUpload: true, UploadMode: ""},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}, config.JasnaConfig{UploadMode: "rclone"}); !ok {
		t.Fatalf("expected empty UploadMode with node UploadMode=rclone and RcloneReady=true to pass, got reason=%q", reason)
	}
}

func TestSchedulerGuardsNodeLocalReassignmentAndDiskCheck(t *testing.T) {
	cfgDir := t.TempDir()
	store, err := config.NewStore(filepath.Join(cfgDir, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:        "n1",
		Name:      "Node-1",
		Enabled:   true,
		Host:      "10.0.0.1",
		User:      "ubuntu",
		WorkDir:   "/mnt/nvme/work",
		OutputDir: "/mnt/nvme/out",
	})
	if err != nil {
		t.Fatalf("AddSSHNode failed: %v", err)
	}
	reg := nodes.NewRegistry(store, nil)
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	// Verify node-configured paths resolve independently per node
	wd, _, _, od := mgr.sessionNodePaths("ssh::n1")
	if wd != "/mnt/nvme/work" || od != "/mnt/nvme/out" {
		t.Fatalf("unexpected resolved paths for ssh::n1: work=%q out=%q", wd, od)
	}

	// Verify disk space check applies even to non-staging (shared_path) tasks, and local_dir requires node config
	lowDisk := NodeScheduleCandidate{
		NodeKey:        "ssh::n1",
		Online:         true,
		OverviewReady:  true,
		JasnaInstalled: true,
		Activated:      true,
		DiskFreeGB:     3.5,
		FreeSlots:      1,
	}
	ok, reason := checkNodeEligibleForTask(lowDisk, ManagedTask{
		InputSource: "shared_path",
		Spec:        TaskSpec{Mode: "run", UploadMode: "none"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}, config.JasnaConfig{})
	if ok || !strings.Contains(reason, "磁盘空间不足") {
		t.Fatalf("expected low disk rejection for non-staging task, got ok=%v reason=%q", ok, reason)
	}

	ok, reason = checkNodeEligibleForTask(NodeScheduleCandidate{
		NodeKey:         "ssh::n1",
		Online:          true,
		OverviewReady:   true,
		JasnaInstalled:  true,
		Activated:       true,
		SupportsStaging: true,
		DiskFreeGB:      50,
		FreeSlots:       1,
	}, ManagedTask{
		InputSource: "url",
		Spec:        TaskSpec{Mode: "run", AutoUpload: true, UploadMode: "local_dir"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}, config.JasnaConfig{})
	if ok || !strings.Contains(reason, "未配置本地输出/归档目录") {
		t.Fatalf("expected local_dir missing output dir rejection, got ok=%v reason=%q", ok, reason)
	}

	noUpload := false
	// Configure distinct node/batch defaults before publishing to ensure PublishManagedTasks does NOT overwrite them.
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.OutputFormat = "mkv"
		c.Jasna.UploadMode = "local_dir"
		c.Jasna.DriveDest = "gdrive:Jasna/node-kept"
	}); err != nil {
		t.Fatalf("store.Update failed: %v", err)
	}
	// Publish a pinned batch(remote) task targeting offline node ssh::n1
	resp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource:  "batch",
		InputPaths:   []string{"/data/a.mp4", "/data/b.mp4"},
		SplitMode:    SplitModeSingleBatch,
		Mode:         "run",
		Model:        "ltx-4step",
		OutputFormat: "mp4",
		AutoUpload:   &noUpload,
		UploadMode:   "none",
		OutputDir:    "/should/be/stripped",
		DriveDest:    "gdrive:Jasna/should-not-overwrite",
		Dispatch:     DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n1"},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks pinned batch failed: %v", err)
	}
	mt := resp.Tasks[0]
	if mt.Spec.OutputDir != "" || mt.Spec.OutputPath != "" || mt.Spec.LocalCopyDir != "" || mt.Spec.DriveDest != "" {
		t.Fatalf("expected TaskSpec node paths and driveDest empty, got %+v", mt.Spec)
	}
	afterCfg := store.Get().Jasna
	if afterCfg.OutputFormat != "mp4" || afterCfg.UploadMode != "local_dir" || afterCfg.DriveDest != "gdrive:Jasna/node-kept" {
		t.Fatalf("expected PublishManagedTasks to save OutputFormat=mp4 without overwriting batch/node upload defaults, got fmt=%q uploadMode=%q driveDest=%q",
			afterCfg.OutputFormat, afterCfg.UploadMode, afterCfg.DriveDest)
	}

	// UpdateTask must block switching batch(remote) to auto or another node
	if _, err := mgr.UpdateManagedTask(context.Background(), mt.ID, UpdateManagedTaskRequest{
		Dispatch: &DispatchPolicy{Mode: DispatchModeAuto},
	}); err == nil {
		t.Fatalf("expected UpdateManagedTask to reject switching node-local batch to auto")
	}
	if _, err := mgr.UpdateManagedTask(context.Background(), mt.ID, UpdateManagedTaskRequest{
		Dispatch: &DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n2"},
	}); err == nil {
		t.Fatalf("expected UpdateManagedTask to reject changing target node for node-local batch")
	}

	// DispatchNow must block dispatching node-local task to a different node
	if _, err := mgr.DispatchNowManagedTask(context.Background(), mt.ID, DispatchNowRequest{
		TargetNode: "ssh::n2",
	}); err == nil {
		t.Fatalf("expected DispatchNowManagedTask to reject dispatching node-local task to ssh::n2")
	}

	// Cancel then attempt RetryTask with cross-node or auto dispatch
	if _, err := mgr.CancelManagedTask(context.Background(), mt.ID); err != nil {
		t.Fatalf("CancelManagedTask failed: %v", err)
	}
	if _, err := mgr.RetryManagedTask(context.Background(), mt.ID, RetryManagedTaskRequest{
		Mode:     "redispatch",
		Dispatch: &DispatchPolicy{Mode: DispatchModeAuto},
	}); err == nil {
		t.Fatalf("expected RetryManagedTask to reject switching node-local task to auto")
	}
	if _, err := mgr.RetryManagedTask(context.Background(), mt.ID, RetryManagedTaskRequest{
		Mode:     "redispatch",
		Dispatch: &DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n2"},
	}); err == nil {
		t.Fatalf("expected RetryManagedTask to reject cross-node target ssh::n2")
	}
}

func TestBuildSnapshotExcludesUndeployedAndUnactivatedNodes(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, n := range []config.SSHNodeConfig{
		{ID: "raw", Name: "Raw Node (No Jasna)", Host: "10.0.1.1", User: "root", Enabled: true, MaxConcurrent: 2},
		{ID: "unact", Name: "Unactivated Node", Host: "10.0.1.2", User: "root", Enabled: true, MaxConcurrent: 2},
		{ID: "ready", Name: "Ready Node", Host: "10.0.1.3", User: "root", Enabled: true, MaxConcurrent: 2},
	} {
		if _, err := store.AddSSHNode(n); err != nil {
			t.Fatal(err)
		}
	}

	reg := nodes.NewRegistry(store, nil)
	now := time.Now().Unix()
	reg.UpdateProbeCache("ssh::raw", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090"}, GPUCount: 1, ProbedAtSec: now})
	reg.UpdateProbeCache("ssh::unact", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090"}, GPUCount: 1, ProbedAtSec: now})
	reg.UpdateProbeCache("ssh::ready", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090"}, GPUCount: 1, ProbedAtSec: now})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["ssh::raw"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::raw",
			MaxConcurrent: 2,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:           EnvStatus{JasnaInstalled: false, Activated: false, DiskFreeGB: 100},
		},
	}
	mgr.overviewCache["ssh::unact"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::unact",
			MaxConcurrent: 2,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: false, WorkerReady: true, WorkerVersion: "2.2.1", DiskFreeGB: 100},
		},
	}
	readyDisks := []DiskMountInfo{
		{MountPoint: "/mnt/nvme2", Device: "/dev/nvme2n1", FSType: "xfs", UsedGB: 100.0, TotalGB: 2000.0, FreeGB: 1900.0, IsPrimary: true},
		{MountPoint: "/", Device: "/dev/nvme0n1p2", FSType: "ext4", UsedGB: 40.0, TotalGB: 1000.0, FreeGB: 960.0},
	}
	mgr.overviewCache["ssh::ready"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::ready",
			MaxConcurrent: 2,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      true,
				WorkerReady:    true,
				WorkerVersion:  "2.3.1",
				DiskUsedGB:     100.0,
				DiskTotalGB:    2000.0,
				DiskFreeGB:     1900.0,
				Disks:          readyDisks,
			},
		},
	}
	mgr.mu.Unlock()

	snap := mgr.GetTaskPoolSnapshot(context.Background())
	if snap.Summary.TotalNodes != 3 {
		t.Fatalf("expected TotalNodes=3, got %d", snap.Summary.TotalNodes)
	}
	if snap.Summary.ReadyNodes != 1 {
		t.Fatalf("expected ReadyNodes=1 (excluding raw and unactivated), got %d", snap.Summary.ReadyNodes)
	}
	if snap.Summary.FreeSlots != 1 {
		t.Fatalf("expected FreeSlots=1 (only from ssh::ready), got %d", snap.Summary.FreeSlots)
	}

	byKey := make(map[string]NodeScheduleCandidate, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byKey[n.NodeKey] = n
	}
	ready := byKey["ssh::ready"]
	if ready.DiskUsedGB != 100.0 || ready.DiskTotalGB != 2000.0 || ready.DiskFreeGB != 1900.0 {
		t.Fatalf("expected ready node disk scalars propagated, got %+v", ready)
	}
	if len(ready.Disks) != 2 || ready.Disks[0].MountPoint != "/mnt/nvme2" || !ready.Disks[0].IsPrimary || ready.Disks[1].MountPoint != "/" {
		t.Fatalf("expected ready node disks propagated, got %+v", ready.Disks)
	}
	readyDisks[0].FreeGB = 1.0
	if ready.Disks[0].FreeGB != 1900.0 {
		t.Fatalf("expected candidate disks slice to be copied independently, got %+v", ready.Disks)
	}
	raw := byKey["ssh::raw"]
	if raw.EligibleForRun || raw.EligibleForTrial || raw.FreeSlots != 0 {
		t.Fatalf("expected undeployed node not eligible and 0 free slots, got %+v", raw)
	}
	if !strings.Contains(strings.Join(raw.IneligibleReasons, ","), "未部署 Jasna") {
		t.Fatalf("expected未部署 Jasna reason, got %+v", raw.IneligibleReasons)
	}

	unact := byKey["ssh::unact"]
	if unact.EligibleForRun {
		t.Fatalf("expected unactivated node EligibleForRun=false, got %+v", unact)
	}
	if !strings.Contains(strings.Join(unact.IneligibleReasons, ","), "未在线激活") {
		t.Fatalf("expected 未在线激活 reason, got %+v", unact.IneligibleReasons)
	}
}

func TestSyncNodeOverviewEmitsSnapshotForUninstalledNode(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:      "raw1",
		Name:    "Raw-1",
		Enabled: true,
		Host:    "10.0.0.10",
		User:    "ubuntu",
	}); err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::raw1", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090"}, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	emitted := make(chan TaskPoolSnapshot, 4)
	mgr.SetTaskPoolHook(func(snap TaskPoolSnapshot) {
		emitted <- snap
	})

	ov := &DeviceOverview{
		Session:       "ssh::raw1",
		MaxConcurrent: 2,
		GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
		Env: EnvStatus{
			JasnaInstalled: false,
			Activated:      false,
			DiskFreeGB:     500,
		},
	}
	mgr.mu.Lock()
	mgr.overviewCache["ssh::raw1"] = overviewCacheEntry{fetchedAt: time.Now(), data: ov}
	mgr.mu.Unlock()

	mgr.scheduler.SyncNodeOverview("ssh::raw1", ov)

	select {
	case snap := <-emitted:
		if len(snap.Nodes) != 1 || snap.Nodes[0].NodeKey != "ssh::raw1" || !snap.Nodes[0].OverviewReady {
			t.Fatalf("expected immediate task_pool snapshot with OverviewReady=true for uninstalled node, got %+v", snap.Nodes)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected SyncNodeOverview to emit immediate task_pool snapshot even when JasnaInstalled=false")
	}
}

func TestEvaluateNodesDoesNotBlockOnSlowProbe(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:      "slow1",
		Name:    "Slow-SSH",
		Enabled: true,
		Host:    "10.0.0.11",
		User:    "ubuntu",
	}); err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	defer reg.Shutdown()
	reg.SetProbeFunc(func(ctx context.Context, nodeKey string) (nodes.ProbeSummary, error) {
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
		return nodes.ProbeSummary{Online: true, GPUNames: []string{"L40S"}, GPUCount: 1}, nil
	})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	start := time.Now()
	snap := mgr.GetTaskPoolSnapshot(context.Background())
	elapsed := time.Since(start)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected GetTaskPoolSnapshot to return immediately from cache without waiting for slow probe, took %v", elapsed)
	}
	if len(snap.Nodes) != 1 || snap.Nodes[0].NodeKey != "ssh::slow1" {
		t.Fatalf("expected configured SSH node present in non-blocking snapshot, got %+v", snap.Nodes)
	}
}

func TestPublishMultiVideoTrialSplitsIntoIndependentTasks(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.DefaultSplitMode = string(SplitModeSingleBatch)
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	resp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs: []string{
			"https://cdn.example.com/v1.mp4",
			"https://cdn.example.com/v2.mp4",
			"https://cdn.example.com/v3.mp4",
		},
		SplitMode: SplitModeSplit,
		Mode:      "trial",
		Model:     "ltx-undistilled",
		Dispatch:  DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::offline_mock"},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks multi-video trial failed: %v", err)
	}
	if len(resp.Tasks) != 3 || resp.BatchID == "" {
		t.Fatalf("expected 3 independent trial tasks with shared BatchID, got len=%d batchID=%q", len(resp.Tasks), resp.BatchID)
	}
	for i, mt := range resp.Tasks {
		if mt.InputSource != "url" || mt.Spec.Mode != "trial" || mt.InputItem == nil || mt.BatchID != resp.BatchID {
			t.Fatalf("unexpected trial split task[%d]: %+v", i, mt)
		}
		if mt.Spec.AutoUpload || mt.Spec.UploadMode != "none" {
			t.Fatalf("expected trial split task[%d] to disable upload, got autoUpload=%v uploadMode=%q", i, mt.Spec.AutoUpload, mt.Spec.UploadMode)
		}
	}
	// Publishing trial must not overwrite saved run-mode DefaultSplitMode preference
	if got := store.Get().Jasna.DefaultSplitMode; got != string(SplitModeSingleBatch) {
		t.Fatalf("expected saved DefaultSplitMode to stay %q after trial publish, got %q", SplitModeSingleBatch, got)
	}
}
