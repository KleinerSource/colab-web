package jasna

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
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

func TestBuildSnapshotSurfacesNodeStandaloneTasksAndNodeRunningSummary(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, n := range []config.SSHNodeConfig{
		{ID: "n1", Name: "Node-1", Host: "10.0.2.1", User: "root", Enabled: true, MaxConcurrent: 2},
		{ID: "n2", Name: "Node-2", Host: "10.0.2.2", User: "root", Enabled: true, MaxConcurrent: 2},
		{ID: "n3", Name: "Node-3", Host: "10.0.2.3", User: "root", Enabled: true, MaxConcurrent: 2},
		{ID: "n4", Name: "Node-4", Host: "10.0.2.4", User: "root", Enabled: true, MaxConcurrent: 2},
	} {
		if _, err := store.AddSSHNode(n); err != nil {
			t.Fatal(err)
		}
	}

	reg := nodes.NewRegistry(store, nil)
	now := time.Now().Unix()
	for _, k := range []string{"ssh::n1", "ssh::n2", "ssh::n3", "ssh::n4"} {
		reg.UpdateProbeCache(k, nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090"}, GPUCount: 1, ProbedAtSec: now})
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	// Seed a pool-tracked task on ssh::n1 (including an older attempt remote ID that must not duplicate)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:          "mt_pool01",
		Title:       "pool-video.mp4",
		InputSource: "url",
		InputItem:   &TaskInputItem{Source: "url", URL: "https://example.com/pool.mp4"},
		Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
		State:       StateFailed,
		AssignedNode: "ssh::n1",
		RemoteTaskID: "jasna_poolnew1",
		Attempts: []TaskAttempt{
			{Attempt: 1, NodeKey: "ssh::n1", RemoteTaskID: "jasna_poolold1", Status: "failed"},
		},
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}})

	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:         "ssh::n1",
			MaxConcurrent:   2,
			ActiveTaskCount: 2,
			GPUs:            []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:             EnvStatus{JasnaInstalled: true, Activated: true, DiskFreeGB: 100},
			Tasks: []TaskStatus{
				{
					ID:        "jasna_poolold1",
					Stage:     "failed",
					Mode:      "run",
					Model:     "ltx-undistilled",
					InputPath: "/data/pool.mp4",
				},
				{
					ID:           "jasna_ext0001",
					Mode:         "run",
					Model:        "ltx-undistilled",
					InputSource:  "remote",
					InputPath:    "/data/standalone_clip.mp4",
					Stage:        "denoising",
					Progress:     42.5,
					ProgressText: "42.5% | 100/240",
					TmuxAlive:    true,
					GPUIndex:     "0",
					CreatedAt:    time.Now().UTC().Format(time.RFC3339),
				},
				{
					ID:         "jasna_ext0002",
					PoolTaskID: "mt_foreign99",
					Mode:       "run",
					Model:      "ltx-4step",
					InputPath:  "/data/foreign_done.mkv",
					Stage:      "succeeded",
					Progress:   100,
					CreatedAt:  time.Now().UTC().Format(time.RFC3339),
				},
				{
					ID:        "jasna_local01",
					LocalOnly: true,
					Stage:     "succeeded",
				},
			},
		},
	}
	mgr.overviewCache["ssh::n2"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:         "ssh::n2",
			MaxConcurrent:   2,
			ActiveTaskCount: 1,
			GPUs:            []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:             EnvStatus{JasnaInstalled: true, Activated: true, DiskFreeGB: 100},
			Tasks: []TaskStatus{
				{
					ID:        "jasna_trial01",
					Mode:      "trial",
					Model:     "ltx-undistilled",
					InputPath: "/data/trial.mp4",
					Stage:     "processing",
					TmuxAlive: true,
				},
			},
		},
	}
	// n3 and n4 are unactivated so we can also test full wait_reason without 3-node truncation
	mgr.overviewCache["ssh::n3"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n3",
			GPUs:    []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:     EnvStatus{JasnaInstalled: false, DiskFreeGB: 100},
		},
	}
	mgr.overviewCache["ssh::n4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n4",
			GPUs:    []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:     EnvStatus{JasnaInstalled: true, Activated: false, DiskFreeGB: 100},
		},
	}
	mgr.mu.Unlock()

	snap := mgr.GetTaskPoolSnapshot(context.Background())

	// Check node running summary badges
	nodeByKey := make(map[string]NodeScheduleCandidate, len(snap.Nodes))
	for _, nd := range snap.Nodes {
		nodeByKey[nd.NodeKey] = nd
	}
	if nodeByKey["ssh::n1"].RunningTaskCount != 2 || nodeByKey["ssh::n1"].RunningTaskLabel != "修复中 (2)" {
		t.Fatalf("expected n1 RunningTaskCount=2 label='修复中 (2)', got count=%d label=%q", nodeByKey["ssh::n1"].RunningTaskCount, nodeByKey["ssh::n1"].RunningTaskLabel)
	}
	if nodeByKey["ssh::n2"].RunningTaskCount != 1 || nodeByKey["ssh::n2"].RunningTaskLabel != "测速中" {
		t.Fatalf("expected n2 RunningTaskCount=1 label='测速中', got count=%d label=%q", nodeByKey["ssh::n2"].RunningTaskCount, nodeByKey["ssh::n2"].RunningTaskLabel)
	}
	if nodeByKey["ssh::n4"].RunningTaskCount != 0 || nodeByKey["ssh::n4"].RunningTaskLabel != "" {
		t.Fatalf("expected idle n4 RunningTaskCount=0 empty label, got count=%d label=%q", nodeByKey["ssh::n4"].RunningTaskCount, nodeByKey["ssh::n4"].RunningTaskLabel)
	}

	// Verify external standalone tasks surfaced without duplicating pool attempts or LocalOnly records
	var extIDs []string
	var foundStandalone, foundForeign bool
	for _, tk := range snap.Tasks {
		if tk.ID == "mt_pool01" {
			continue
		}
		if !tk.External {
			t.Fatalf("unexpected non-external task %+v", tk)
		}
		extIDs = append(extIDs, tk.ID)
		switch tk.RemoteTaskID {
		case "jasna_ext0001":
			foundStandalone = true
			if tk.State != StateRunning || tk.Title != "standalone_clip.mp4" || tk.AssignedNode != "ssh::n1" {
				t.Fatalf("unexpected standalone running task: %+v", tk)
			}
		case "jasna_ext0002":
			foundForeign = true
			if tk.State != StateSucceeded || tk.Title != "foreign_done.mkv" {
				t.Fatalf("unexpected foreign succeeded task: %+v", tk)
			}
		case "jasna_poolold1", "jasna_local01":
			t.Fatalf("must not duplicate pool attempt or surface LocalOnly task %s", tk.RemoteTaskID)
		}
	}
	if !foundStandalone || !foundForeign || len(extIDs) != 3 {
		t.Fatalf("expected 3 external tasks (n1 standalone, n1 foreign, n2 trial), got len=%d foundStandalone=%v foundForeign=%v", len(extIDs), foundStandalone, foundForeign)
	}
	if snap.Summary.Running != 2 || snap.Summary.Succeeded != 1 || snap.Summary.Failed != 1 {
		t.Fatalf("unexpected summary counts including external tasks: %+v", snap.Summary)
	}

	// GetManagedTask resolves synthesized external task ID
	extGot, ok := mgr.GetManagedTask(externalNodeTaskID("ssh::n1", "jasna_ext0001"))
	if !ok || !extGot.External || extGot.RemoteTaskID != "jasna_ext0001" {
		t.Fatalf("expected GetManagedTask to resolve external task, got ok=%v task=%+v", ok, extGot)
	}

	// SyncNodeOverview promotes a terminal pool task back to StateRunning if resumed directly on node
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Tasks: []TaskStatus{{
			ID:         "jasna_poolnew1",
			PoolTaskID: "mt_pool01",
			Stage:      "denoising",
			Progress:   55,
			TmuxAlive:  true,
		}},
	})
	promoted, ok := mgr.GetManagedTask("mt_pool01")
	if !ok || promoted.State != StateRunning || promoted.Stage != "denoising" {
		t.Fatalf("expected SyncNodeOverview to promote resumed pool task to StateRunning, got %+v", promoted)
	}

	// selectBestNodeForTask returns all 4 node reasons without truncating at 3
	cands := []NodeScheduleCandidate{
		{NodeKey: "ssh::a", Name: "A", Online: false},
		{NodeKey: "ssh::b", Name: "B", Online: true, OverviewReady: true, JasnaInstalled: false},
		{NodeKey: "ssh::c", Name: "C", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: false},
		{NodeKey: "ssh::d", Name: "D", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, DiskFreeGB: 1.0},
	}
	_, waitReason := mgr.scheduler.selectBestNodeForTask(cands, ManagedTask{
		InputSource: "url",
		Spec:        TaskSpec{Mode: "run", UploadMode: "none"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	})
	if strings.Contains(waitReason, "等 4 台节点") || !strings.Contains(waitReason, "D: 磁盘空间不足") {
		t.Fatalf("expected full untruncated wait_reason with all 4 nodes, got %q", waitReason)
	}
}

type mockReclaimColabRunner struct {
	mu       sync.Mutex
	sessions string
	status   string
}

func (r *mockReclaimColabRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *mockReclaimColabRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *mockReclaimColabRunner) setSessions(sessionsOut, statusOut string) {
	r.mu.Lock()
	r.sessions = sessionsOut
	r.status = statusOut
	r.mu.Unlock()
}

func (r *mockReclaimColabRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) > 0 {
		r.mu.Lock()
		sessOut := r.sessions
		stOut := r.status
		r.mu.Unlock()
		switch args[0] {
		case "sessions":
			return colab.RunResult{Stdout: sessOut}, nil
		case "status":
			return colab.RunResult{Stdout: stOut}, nil
		}
	}
	return colab.RunResult{}, nil
}

func (r *mockReclaimColabRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestSchedulerRequeuesTasksOnColabReclamationAndRedispachesToNewVM(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"edcb1a":{"name":"edcb1a","endpoint":"m-s-edcb1a"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &mockReclaimColabRunner{}
	runner.setSessions(
		"[edcb1a] m-s-edcb1a | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[edcb1a] m-s-edcb1a | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessions(context.Background()); err != nil {
		t.Fatalf("warm colabSvc failed: %v", err)
	}

	reg := nodes.NewRegistry(store, colabSvc)
	spy := &spyRunner{}
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_colab_auto",
			Title:            "sdam-8303.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/sdam-8303.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePool, CandidateNodes: []string{"edcb1a"}, AllowAutoReassign: false, MaxRetries: 0},
			State:            StateRunning,
			QueueOrder:       2,
			AssignedNode:     "edcb1a",
			AssignedNodeName: "edcb1a",
			AssignedProvider: "colab",
			RemoteTaskID:     "jasna_old001",
			Stage:            "scanning",
			Stages:           []StageStep{{Key: "scanning", Status: "active"}},
			Progress:         0.3,
			ProgressText:     "[检测扫描] 进度 276/90803",
			TmuxAlive:        true,
			DispatchedAt:     nowISO,
			StartedAt:        nowISO,
			Attempts: []TaskAttempt{{
				Attempt:      1,
				NodeKey:      "edcb1a",
				NodeName:     "edcb1a",
				Provider:     "colab",
				RemoteTaskID: "jasna_old001",
				StartedAt:    nowISO,
				Status:       "running",
			}},
			CreatedAt: nowISO,
			UpdatedAt: nowISO,
		},
		{
			ID:               "mt_colab_pinned",
			Title:            "pinned-url.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/pinned-url.mp4"},
			Spec:             TaskSpec{Mode: "trial", Model: "ltx-4step", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "edcb1a", TargetGPU: "0"},
			State:            StateDispatching,
			QueueOrder:       1,
			AssignedNode:     "edcb1a",
			AssignedNodeName: "edcb1a",
			AssignedProvider: "colab",
			Stage:            "queued",
			ProgressText:     "正在派发到节点 edcb1a...",
			DispatchedAt:     nowISO,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
		{
			ID:               "mt_colab_local",
			Title:            "local-only.mp4",
			InputSource:      "remote",
			InputItem:        &TaskInputItem{Source: "remote", Path: "/content/local-only.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "edcb1a"},
			State:            StateRunning,
			QueueOrder:       3,
			AssignedNode:     "edcb1a",
			AssignedNodeName: "edcb1a",
			AssignedProvider: "colab",
			RemoteTaskID:     "jasna_local01",
			Stage:            "denoising",
			TmuxAlive:        true,
			StartedAt:        nowISO,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
	})

	// Simulate Colab abnormally reclaiming edcb1a (session disappears from server & sessions.json)
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner.setSessions("", "")
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("refresh after reclaim failed: %v", err)
	}

	mgr.scheduler.runDispatchCycle()

	snap := mgr.GetTaskPoolSnapshot(context.Background())
	if snap.Summary.Running != 0 || snap.Summary.Dispatching != 0 {
		t.Fatalf("expected 0 running/dispatching tasks after edcb1a reclamation, got running=%d dispatching=%d", snap.Summary.Running, snap.Summary.Dispatching)
	}

	poolTask, _ := mgr.GetManagedTask("mt_colab_auto")
	if poolTask.State != StatePending || poolTask.AssignedNode != "" || poolTask.RemoteTaskID != "" || poolTask.Stage != "" || len(poolTask.Stages) != 0 || poolTask.Progress != 0 || poolTask.StartedAt != "" || poolTask.DispatchedAt != "" {
		t.Fatalf("expected mt_colab_auto returned cleanly to pending queue, got %+v", poolTask)
	}
	if poolTask.Dispatch.Mode != DispatchModeAuto || len(poolTask.Dispatch.CandidateNodes) != 0 {
		t.Fatalf("expected exhausted Colab pool to widen to auto for new devices, got %+v", poolTask.Dispatch)
	}
	if len(poolTask.Attempts) != 1 || poolTask.Attempts[0].Status != "failed" || !strings.Contains(poolTask.Attempts[0].Error, "回收") {
		t.Fatalf("expected previous attempt recorded as failed due to reclamation, got %+v", poolTask.Attempts)
	}
	if !strings.Contains(poolTask.WaitReason, "当前没有可用的在线算力节点") && !strings.Contains(poolTask.WaitReason, "回收") {
		t.Fatalf("expected clear WaitReason after Colab reclamation, got %q", poolTask.WaitReason)
	}

	pinnedTask, _ := mgr.GetManagedTask("mt_colab_pinned")
	if pinnedTask.State != StatePending || pinnedTask.Dispatch.Mode != DispatchModeAuto || pinnedTask.Dispatch.TargetNode != "" {
		t.Fatalf("expected pinned dispatching Colab task requeued in auto mode, got %+v", pinnedTask)
	}

	localTask, _ := mgr.GetManagedTask("mt_colab_local")
	if localTask.State != StateFailed || !strings.Contains(localTask.Error, "本地文件") {
		t.Fatalf("expected node-local Colab task marked StateFailed cleanly, got %+v", localTask)
	}

	// Now bring up a brand new Colab VM f91c2b with ready Jasna overview -> queued task must auto-dispatch to it
	if err := os.WriteFile(sessFile, []byte(`{"f91c2b":{"name":"f91c2b","endpoint":"m-s-f91c2b"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner.setSessions(
		"[f91c2b] m-s-f91c2b | Hardware: L4 | Shape: Standard | Variant: GPU\n",
		"[f91c2b] m-s-f91c2b | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("refresh with new VM failed: %v", err)
	}
	mgr.mu.Lock()
	mgr.overviewCache["f91c2b"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "f91c2b",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 23034}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 120},
		},
	}
	mgr.mu.Unlock()

	launched := TaskStatus{ID: "jasna_newvm01", Stage: "downloading", TmuxAlive: true}
	launchedJSON, _ := json.Marshal(launched)
	spy.onRun = func(args []string, script string) (colab.RunResult, error) {
		return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(launchedJSON) + "\n"}, nil
	}

	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	dispatchedPinned, _ := mgr.GetManagedTask("mt_colab_pinned")
	if dispatchedPinned.State != StateRunning || dispatchedPinned.AssignedNode != "f91c2b" || dispatchedPinned.RemoteTaskID != "jasna_newvm01" {
		t.Fatalf("expected QueueOrder=1 requeued task to auto-dispatch to new Colab VM f91c2b, got %+v", dispatchedPinned)
	}
	queuedAuto, _ := mgr.GetManagedTask("mt_colab_auto")
	if queuedAuto.State != StatePending || !strings.Contains(queuedAuto.WaitReason, "槽位已满") && !strings.Contains(queuedAuto.WaitReason, "等待空闲算力槽位") {
		t.Fatalf("expected QueueOrder=2 requeued task to wait cleanly for free slot, got %+v", queuedAuto)
	}
}

func TestSchedulerReclaimGuardsColdStartWarmup(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Unwarmed colab.Service (ListSessions never called yet)
	runner := &mockReclaimColabRunner{}
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_coldstart",
		Title:            "cold.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/cold.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
		State:            StateRunning,
		AssignedNode:     "edcb1a",
		AssignedNodeName: "edcb1a",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_cold1",
		Stage:            "scanning",
		StartedAt:        nowISO,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})

	mgr.scheduler.runDispatchCycle()
	got, _ := mgr.GetManagedTask("mt_coldstart")
	if got.State != StateRunning || got.AssignedNode != "edcb1a" {
		t.Fatalf("expected cold startup before first Colab refresh NOT to requeue running task, got %+v", got)
	}
}

func TestPollOnlineSessionsRequeuesVanishedSession(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"edcb1a":{"name":"edcb1a","endpoint":"m-s-edcb1a"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_poll_vanished",
		Title:            "poll.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/poll.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
		State:            StateRunning,
		AssignedNode:     "edcb1a",
		AssignedNodeName: "edcb1a",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_poll1",
		Stage:            "encoding",
		StartedAt:        nowISO,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})

	mgr.mu.Lock()
	mgr.overviewCache["edcb1a"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data:      &DeviceOverview{Session: "edcb1a"},
	}
	mgr.mu.Unlock()

	// Remove session from sessions.json and run pollOnlineSessions once
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.pollOnlineSessions()

	got, _ := mgr.GetManagedTask("mt_poll_vanished")
	if got.State != StatePending || got.AssignedNode != "" {
		t.Fatalf("expected pollOnlineSessions to requeue vanished Colab session task on first detection, got %+v", got)
	}
	if cached := mgr.cachedOverviewClone("edcb1a"); cached != nil {
		t.Fatalf("expected vanished session overviewCache to be purged, got %+v", cached)
	}
}
