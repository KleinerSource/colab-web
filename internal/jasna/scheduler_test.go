package jasna

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/notify"
	"jasna-studio/internal/workerbin"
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
		OutputDir:       "/mnt/nvme/out",
	}, ManagedTask{
		InputSource: "url",
		Spec:        TaskSpec{Mode: "run", AutoUpload: true, UploadMode: "local_dir"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}, config.JasnaConfig{OutputDir: "/mnt/nvme/out"})
	if ok || !strings.Contains(reason, "未配置本地归档目录") {
		t.Fatalf("expected local_dir missing local_copy_dir rejection even when output_dir is set, got ok=%v reason=%q", ok, reason)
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
	defer reg.Shutdown()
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

func TestSyncNodeOverviewRedispatchSameNodeDoesNotPingPongOrSpamNotifications(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	var mu sync.Mutex
	var failedEvents []eventlog.Entry
	mgr.SetEventHook(func(e eventlog.Entry) {
		if e.Action == "jasna.failed" {
			mu.Lock()
			failedEvents = append(failedEvents, e)
			mu.Unlock()
		}
	})

	now := time.Now().UTC()
	oldStarted := now.Add(-2 * time.Minute).Format(time.RFC3339)
	oldFinished := now.Add(-100 * time.Second).Format(time.RFC3339)
	newStarted := now.Add(-16 * time.Second).Format(time.RFC3339)

	// 1. StateDispatching task with RemoteTaskID == "" must NOT bind to old failed attempt jasna_old1.
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_de4620d2",
		Title:            "SW-318.mkv",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/SW-318.mkv"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto},
		State:            StateDispatching,
		AssignedNode:     "259bf0",
		AssignedNodeName: "259bf0",
		Attempts: []TaskAttempt{
			{Attempt: 1, NodeKey: "259bf0", RemoteTaskID: "jasna_old1", StartedAt: oldStarted, FinishedAt: oldFinished, Status: "failed", Error: "后台 tmux 进程意外退出，请检查处理日志"},
		},
		CreatedAt: oldStarted,
		UpdatedAt: now.Format(time.RFC3339),
	}})

	// Even when overview carries both [jasna_new1 (newest), jasna_old1 (older failed)] or only [jasna_old1],
	// StateDispatching must remain untouched until executeDispatch writes back RemoteTaskID.
	mgr.scheduler.SyncNodeOverview("259bf0", &DeviceOverview{
		Session: "259bf0",
		Tasks: []TaskStatus{
			{ID: "jasna_old1", PoolTaskID: "mt_de4620d2", Stage: "failed", Error: "后台 tmux 进程意外退出，请检查处理日志", CreatedAt: oldStarted, FinishedAt: oldFinished},
		},
	})
	dispatchingTask, _ := mgr.GetManagedTask("mt_de4620d2")
	if dispatchingTask.State != StateDispatching || dispatchingTask.RemoteTaskID != "" {
		t.Fatalf("expected StateDispatching task not to bind to old failed task, got %+v", dispatchingTask)
	}

	// 2. Simulate corrupted state {StateFailed, RemoteTaskID: "jasna_old1"} while [jasna_new1 (active), jasna_old1 (failed)] exist.
	// Tick 1 must self-heal to StateRunning + RemoteTaskID="jasna_new1", and stay stable across 5 ticks with 0 failed notifications.
	_, _ = mgr.poolStore.Update("mt_de4620d2", func(mt *ManagedTask) error {
		mt.State = StateFailed
		mt.RemoteTaskID = "jasna_old1"
		mt.FinishedAt = oldFinished
		mt.Attempts = append(mt.Attempts, TaskAttempt{
			Attempt:      2,
			NodeKey:      "259bf0",
			RemoteTaskID: "jasna_new1",
			StartedAt:    newStarted,
			Status:       "running",
		})
		return nil
	})

	activePairOverview := &DeviceOverview{
		Session: "259bf0",
		Tasks: []TaskStatus{
			{ID: "jasna_new1", PoolTaskID: "mt_de4620d2", Stage: "scanning", Progress: 10, TmuxAlive: true, CreatedAt: newStarted, StartedAt: newStarted, UpdatedAt: now.Format(time.RFC3339)},
			{ID: "jasna_old1", PoolTaskID: "mt_de4620d2", Stage: "failed", Error: "后台 tmux 进程意外退出，请检查处理日志", CreatedAt: oldStarted, FinishedAt: oldFinished},
		},
	}
	for i := 0; i < 5; i++ {
		mgr.scheduler.SyncNodeOverview("259bf0", activePairOverview)
		cur, _ := mgr.GetManagedTask("mt_de4620d2")
		if cur.State != StateRunning || cur.RemoteTaskID != "jasna_new1" {
			t.Fatalf("tick %d: expected self-healed StateRunning tracking jasna_new1, got state=%s remote=%s", i+1, cur.State, cur.RemoteTaskID)
		}
	}
	mu.Lock()
	if len(failedEvents) != 0 {
		t.Fatalf("expected 0 jasna.failed events during active ticks, got %d: %+v", len(failedEvents), failedEvents)
	}
	mu.Unlock()

	// 3. When jasna_new1 actually fails in downloading stage after 16s, repeated SyncNodeOverview calls must emit exactly 1 failed notification with accurate duration.
	newFinished := now.Format(time.RFC3339)
	failedOverview := &DeviceOverview{
		Session: "259bf0",
		Tasks: []TaskStatus{
			{ID: "jasna_new1", PoolTaskID: "mt_de4620d2", Stage: "failed", LastStage: "downloading", Error: "HTTP 404 Not Found", CreatedAt: newStarted, StartedAt: newStarted, FinishedAt: newFinished, UpdatedAt: newFinished},
			{ID: "jasna_old1", PoolTaskID: "mt_de4620d2", Stage: "failed", Error: "后台 tmux 进程意外退出，请检查处理日志", CreatedAt: oldStarted, FinishedAt: oldFinished},
		},
	}
	for i := 0; i < 3; i++ {
		mgr.scheduler.SyncNodeOverview("259bf0", failedOverview)
	}
	finalTask, _ := mgr.GetManagedTask("mt_de4620d2")
	if finalTask.State != StateFailed || finalTask.RemoteTaskID != "jasna_new1" {
		t.Fatalf("expected final StateFailed on jasna_new1, got %+v", finalTask)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failedEvents) != 1 {
		t.Fatalf("expected exactly 1 jasna.failed event, got %d: %+v", len(failedEvents), failedEvents)
	}
	if !strings.Contains(failedEvents[0].Detail, "耗时 16秒") {
		t.Fatalf("expected failure detail to include exact duration '耗时 16秒', got %q", failedEvents[0].Detail)
	}
}

func TestSyncNodeOverviewRunningTaskDoesNotFallbackToOlderFailedAttempt(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	var failedCount int
	mgr.SetEventHook(func(e eventlog.Entry) {
		if e.Action == "jasna.failed" {
			failedCount++
		}
	})

	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_nofallback",
		Title:            "clip.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/clip.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto},
		State:            StateRunning,
		AssignedNode:     "ssh::n1",
		AssignedNodeName: "n1",
		RemoteTaskID:     "jasna_new2",
		Stage:            "denoising",
		StartedAt:        nowISO,
		Attempts: []TaskAttempt{
			{Attempt: 1, NodeKey: "ssh::n1", RemoteTaskID: "jasna_old2", Status: "failed"},
			{Attempt: 2, NodeKey: "ssh::n1", RemoteTaskID: "jasna_new2", Status: "running", StartedAt: nowISO},
		},
		CreatedAt: nowISO,
		UpdatedAt: nowISO,
	}})

	// Receive stale overview containing only jasna_old2 (jasna_new2 temporarily absent)
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Tasks: []TaskStatus{
			{ID: "jasna_old2", PoolTaskID: "mt_nofallback", Stage: "failed", Error: "old error"},
		},
	})

	got, _ := mgr.GetManagedTask("mt_nofallback")
	if got.State != StateRunning || got.RemoteTaskID != "jasna_new2" {
		t.Fatalf("expected running task with RemoteTaskID=jasna_new2 not to fall back to jasna_old2, got %+v", got)
	}
	if failedCount != 0 {
		t.Fatalf("expected 0 failed notifications, got %d", failedCount)
	}
}

func TestSyncNodeOverviewGuardsSucceededAndFreshCancelledTasks(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	now := time.Now().UTC()
	finishedRecent := now.Add(-1 * time.Second).Format(time.RFC3339)
	staleUpdated := now.Add(-3 * time.Second).Format(time.RFC3339)
	freshUpdated := now.Format(time.RFC3339)

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt_done_guard",
			Title:        "done.mp4",
			InputSource:  "url",
			InputItem:    &TaskInputItem{Source: "url", URL: "https://cdn.example.com/done.mp4"},
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateSucceeded,
			AssignedNode: "ssh::n2",
			RemoteTaskID: "jasna_done2",
			Stage:        "succeeded",
			FinishedAt:   finishedRecent,
			CreatedAt:    staleUpdated,
			UpdatedAt:    finishedRecent,
		},
		{
			ID:           "mt_cancel_guard",
			Title:        "cancel.mp4",
			InputSource:  "url",
			InputItem:    &TaskInputItem{Source: "url", URL: "https://cdn.example.com/cancel.mp4"},
			Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled"},
			Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
			State:        StateCancelled,
			AssignedNode: "ssh::n1",
			RemoteTaskID: "jasna_can1",
			Stage:        "cancelled",
			ResumeCount:  0,
			FinishedAt:   finishedRecent,
			CreatedAt:    staleUpdated,
			UpdatedAt:    finishedRecent,
		},
	})

	// 1. StateSucceeded must NOT be reverted to StateRunning; stale active frame before cancel must NOT bounce StateCancelled.
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Tasks: []TaskStatus{
			{ID: "jasna_old_n1", PoolTaskID: "mt_done_guard", Stage: "processing", TmuxAlive: true, UpdatedAt: freshUpdated},
			{ID: "jasna_can1", PoolTaskID: "mt_cancel_guard", Stage: "denoising", TmuxAlive: true, ResumeCount: 0, UpdatedAt: staleUpdated},
		},
	})
	doneGot, _ := mgr.GetManagedTask("mt_done_guard")
	if doneGot.State != StateSucceeded || doneGot.AssignedNode != "ssh::n2" {
		t.Fatalf("expected StateSucceeded task not to revert, got %+v", doneGot)
	}
	cancelGot, _ := mgr.GetManagedTask("mt_cancel_guard")
	if cancelGot.State != StateCancelled {
		t.Fatalf("expected freshly cancelled task not to bounce on stale pre-cancel frame, got %+v", cancelGot)
	}

	// 2. Explicit resume on node (ResumeCount: 1) MUST promote StateCancelled back to StateRunning.
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Tasks: []TaskStatus{
			{ID: "jasna_can1", PoolTaskID: "mt_cancel_guard", Stage: "denoising", TmuxAlive: true, ResumeCount: 1, UpdatedAt: freshUpdated},
		},
	})
	resumedGot, _ := mgr.GetManagedTask("mt_cancel_guard")
	if resumedGot.State != StateRunning || resumedGot.ResumeCount != 1 {
		t.Fatalf("expected explicitly resumed cancelled task to promote to StateRunning, got %+v", resumedGot)
	}
}

func TestRunDispatchCycleSerializesConcurrentSlotAllocation(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"259bf0":{"name":"259bf0","endpoint":"m-s-259bf0"}}`), 0o600); err != nil {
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
		"[259bf0] m-s-259bf0 | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[259bf0] m-s-259bf0 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var submitCount atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitCount.Add(1)
				time.Sleep(80 * time.Millisecond)
				launched := TaskStatus{ID: "jasna_conc_" + string(rune('0'+n)), Stage: "downloading", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["259bf0"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "259bf0",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
		},
	}
	mgr.mu.Unlock()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_conc_1",
			Title:       "a.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/a.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			QueueOrder:  1,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
		{
			ID:          "mt_conc_2",
			Title:       "b.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/b.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	startGate := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			mgr.scheduler.runDispatchCycle()
		}()
	}
	close(startGate)
	wg.Wait()
	mgr.scheduler.wg.Wait()

	if gotSubmits := submitCount.Load(); gotSubmits != 1 {
		t.Fatalf("expected exactly 1 remote task submit on 1-GPU node under concurrent runDispatchCycle, got %d", gotSubmits)
	}
	t1, _ := mgr.GetManagedTask("mt_conc_1")
	t2, _ := mgr.GetManagedTask("mt_conc_2")
	if t1.State != StateRunning || t2.State != StatePending {
		t.Fatalf("expected mt_conc_1=running and mt_conc_2=pending, got t1=%s t2=%s", t1.State, t2.State)
	}
}

func TestFormatTaskFailureReasonExplainsStageAndCause(t *testing.T) {
	// 1. Download stage HTTP 403 error replacing generic/raw message
	dlErr := FormatTaskFailureReason(&TaskStatus{
		Stage:     "failed",
		LastStage: "downloading",
		Mode:      "run",
		Error:     "下载失败",
	}, "=== [COLAB_STAGE:downloading] ===\ncurl: (22) The requested URL returned error: 403 Forbidden\n")
	if !strings.Contains(dlErr, "下载阶段报错：") || !strings.Contains(dlErr, "HTTP 403") {
		t.Fatalf("expected download stage + HTTP 403 reason, got %q", dlErr)
	}

	// 2. Download stage rclone failure
	rcloneErr := FormatTaskFailureReason(&TaskStatus{
		Stage:     "failed",
		LastStage: "downloading",
		Mode:      "run",
		Error:     "rclone 拉取视频失败 (退出码 1)",
	}, "")
	if !strings.Contains(rcloneErr, "下载阶段报错：") || !strings.Contains(rcloneErr, "rclone") {
		t.Fatalf("expected download stage + rclone reason, got %q", rcloneErr)
	}

	// 3. Denoising stage CUDA OOM replacing generic tmux exit message
	oomErr := FormatTaskFailureReason(&TaskStatus{
		Stage:     "failed",
		LastStage: "denoising",
		Mode:      "run",
		Error:     "后台 tmux 进程意外退出，请检查处理日志",
	}, "=== [COLAB_STAGE:processing] ===\nRuntimeError: CUDA out of memory. Tried to allocate 2.00 GiB\n")
	if !strings.Contains(oomErr, "AI 推理阶段报错：") || !strings.Contains(oomErr, "显存不足 (CUDA OOM)") {
		t.Fatalf("expected AI inference stage + CUDA OOM reason, got %q", oomErr)
	}

	// 4. Encoding stage SIGKILL / Killed
	killErr := FormatTaskFailureReason(&TaskStatus{
		Stage:     "failed",
		LastStage: "encoding",
		Mode:      "run",
		Error:     "后台 tmux 进程意外退出，请检查处理日志",
	}, "=== [COLAB_STAGE:processing] ===\nLTX 2/4 encode 50%|...| 100/200\nKilled\n")
	if !strings.Contains(killErr, "VAE 编码阶段报错：") || !strings.Contains(killErr, "OOM") {
		t.Fatalf("expected VAE encoding stage + OOM reason, got %q", killErr)
	}

	// 5. Uploading stage error
	upErr := FormatTaskFailureReason(&TaskStatus{
		Stage:     "failed",
		LastStage: "uploading",
		Mode:      "run",
		Error:     "Google Drive 配额已满",
	}, "")
	if !strings.Contains(upErr, "上传成品阶段报错：") || !strings.Contains(upErr, "配额已满") {
		t.Fatalf("expected upload stage + reason, got %q", upErr)
	}

	// 6. Idempotent when already formatted
	if got := FormatTaskFailureReason(&TaskStatus{Stage: "failed", LastStage: "downloading", Error: dlErr}, ""); got != dlErr {
		t.Fatalf("expected idempotent formatting, got %q vs %q", got, dlErr)
	}
}

func TestSchedulerRetriesFailedTaskUpTo3TimesThenPausesAndDispatchesOthers(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_1gpu":{"name":"n_1gpu","endpoint":"m-s-n_1gpu"}}`), 0o600); err != nil {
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
		"[n_1gpu] m-s-n_1gpu | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[n_1gpu] m-s-n_1gpu | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var submitSeq atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitSeq.Add(1)
				launched := TaskStatus{ID: "jasna_try_" + string(rune('0'+n)), Stage: "downloading", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	var evMu sync.Mutex
	var failedEvents []eventlog.Entry
	mgr.SetEventHook(func(e eventlog.Entry) {
		if e.Action == "jasna.failed" {
			evMu.Lock()
			failedEvents = append(failedEvents, e)
			evMu.Unlock()
		}
	})

	setNodeIdle := func() {
		mgr.mu.Lock()
		mgr.overviewCache["n_1gpu"] = overviewCacheEntry{
			fetchedAt: time.Now(),
			data: &DeviceOverview{
				Session:       "n_1gpu",
				MaxConcurrent: 1,
				GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
				Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			},
		}
		mgr.mu.Unlock()
	}
	setNodeIdle()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_bad",
			Title:       "bad-link.mkv",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/bad.mkv"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  1,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
		{
			ID:          "mt_good",
			Title:       "good-video.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/good.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	// Initial dispatch picks mt_bad (QueueOrder=1)
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	bad, _ := mgr.GetManagedTask("mt_bad")
	if bad.State != StateRunning {
		t.Fatalf("expected mt_bad to start running first, got %s", bad.State)
	}

	failBad := func(remoteID string) {
		mgr.scheduler.SyncNodeOverview("n_1gpu", &DeviceOverview{
			Session:       "n_1gpu",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			Tasks: []TaskStatus{{
				ID:         remoteID,
				PoolTaskID: "mt_bad",
				Mode:       "trial",
				Stage:      "failed",
				LastStage:  "downloading",
				Error:      "下载阶段报错：HTTP 429 请求过于频繁被限流",
			}},
		})
	}

	// Failure in downloading stage (even HTTP 429) immediately abandons mt_bad to StateFailed (history),
	// frees the device with NO 15m cooldown, and dispatches mt_good immediately!
	failBad(bad.RemoteTaskID)
	setNodeIdle()
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	finalBad, _ := mgr.GetManagedTask("mt_bad")
	if finalBad.State != StateFailed || finalBad.RetryCount != 0 {
		t.Fatalf("expected downloading failure to immediately abandon to StateFailed with 0 retries, got state=%s retry=%d", finalBad.State, finalBad.RetryCount)
	}
	if !strings.Contains(finalBad.Error, "下载阶段报错") || !strings.Contains(finalBad.Error, "HTTP 429") {
		t.Fatalf("expected failed task to keep stage+cause Error, got %q", finalBad.Error)
	}
	if finalBad.WaitReason != "" {
		t.Fatalf("expected abandoned failed task NOT to stay queued, got WaitReason=%q", finalBad.WaitReason)
	}

	goodAfterAbort, _ := mgr.GetManagedTask("mt_good")
	if goodAfterAbort.State != StateRunning {
		t.Fatalf("expected mt_good to dispatch immediately once downloading task abandoned, got %s", goodAfterAbort.State)
	}

	evMu.Lock()
	if len(failedEvents) != 1 || !strings.Contains(failedEvents[0].Detail, "下载阶段报错") {
		t.Fatalf("expected 1 terminal failed notification on download abandonment, got %+v", failedEvents)
	}
	evMu.Unlock()
}

func TestSchedulerSelectBestNodePrefersHealthyNodeOnRetry(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	cands := []NodeScheduleCandidate{
		{NodeKey: "ssh::n1", Name: "N1", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, SupportsStaging: true, FreeSlots: 1, AutoDispatchLimit: 1, Score: 1300},
		{NodeKey: "ssh::n2", Name: "N2", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, SupportsStaging: true, FreeSlots: 1, AutoDispatchLimit: 1, Score: 1280},
	}
	task := ManagedTask{
		ID:          "mt_retry_node",
		InputSource: "url",
		Spec:        TaskSpec{Mode: "run", UploadMode: "none"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
		Attempts: []TaskAttempt{
			{Attempt: 1, NodeKey: "ssh::n1", Status: "failed", Error: "下载阶段报错：HTTP 403"},
		},
	}
	picked, reason := mgr.scheduler.selectBestNodeForTask(cands, task)
	if picked == nil || picked.NodeKey != "ssh::n2" {
		t.Fatalf("expected retry to prefer healthy node ssh::n2 over failed ssh::n1, got picked=%+v reason=%q", picked, reason)
	}
}

func TestSchedulerStopsImmediatelyOnNonRetryableDownloadError(t *testing.T) {
	// 1. Unit assertions for isNonRetryableDownloadError including filename boundary checks
	dlCases := []struct {
		err      string
		expected bool
	}{
		{"下载阶段报错：HTTP 404 资源不存在（链接失效或路径错误）", true},
		{"下载阶段报错：HTTP 401 未授权（需要鉴权或链接已失效）", true},
		{"下载阶段报错：HTTP 403 拒绝访问（链接已过期或无访问权限）", true},
		{"下载阶段报错：rclone 远程路径不能为空", true},
		{"下载阶段报错：视频文件损坏或不是有效视频格式", true},
		{"下载阶段报错：HTTP 429 请求过于频繁被限流", false},
		{"下载阶段报错：远端服务器错误 (HTTP 5xx)", false},
		{"下载阶段报错：网络连接超时或中断（connection reset by peer）", false},
		{"下载阶段报错：域名解析失败（DNS 或网络异常）", false},
		{"下载阶段报错：网络连接超时或中断（downloading SW-404.mkv: i/o timeout）", false},
	}
	for _, tc := range dlCases {
		if got := isNonRetryableDownloadError(tc.err); got != tc.expected {
			t.Fatalf("isNonRetryableDownloadError(%q) = %v, want %v", tc.err, got, tc.expected)
		}
	}

	// 2. End-to-end scheduler check: HTTP 404 and HTTP 403 stop immediately without retry and dispatch next task
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_dl":{"name":"n_dl","endpoint":"m-s-n_dl"}}`), 0o600); err != nil {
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
		"[n_dl] m-s-n_dl | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[n_dl] m-s-n_dl | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var submitSeq atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitSeq.Add(1)
				launched := TaskStatus{ID: "jasna_dl_" + string(rune('0'+n)), Stage: "downloading", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	var evMu sync.Mutex
	var failedEvents []eventlog.Entry
	mgr.SetEventHook(func(e eventlog.Entry) {
		if e.Action == "jasna.failed" {
			evMu.Lock()
			failedEvents = append(failedEvents, e)
			evMu.Unlock()
		}
	})

	setNodeIdle := func() {
		mgr.mu.Lock()
		mgr.overviewCache["n_dl"] = overviewCacheEntry{
			fetchedAt: time.Now(),
			data: &DeviceOverview{
				Session:       "n_dl",
				MaxConcurrent: 1,
				GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
				Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			},
		}
		mgr.mu.Unlock()
	}
	setNodeIdle()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_404",
			Title:       "missing-404.mkv",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/404.mkv"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  1,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
		{
			ID:          "mt_403",
			Title:       "auth-403.mkv",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/403.mkv"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
		{
			ID:          "mt_next",
			Title:       "valid.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/valid.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  3,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	// 1. Dispatch mt_404 -> fail with HTTP 404 -> immediately StatePaused with RetryCount=0 -> mt_403 dispatches
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	cur404, _ := mgr.GetManagedTask("mt_404")
	mgr.scheduler.SyncNodeOverview("n_dl", &DeviceOverview{
		Session: "n_dl",
		Tasks: []TaskStatus{{
			ID:         cur404.RemoteTaskID,
			PoolTaskID: "mt_404",
			Mode:       "trial",
			Stage:      "failed",
			LastStage:  "downloading",
			Error:      "下载阶段报错：HTTP 404 资源不存在（链接失效或路径错误）",
		}},
	})
	setNodeIdle()
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	after404, _ := mgr.GetManagedTask("mt_404")
	if after404.State != StateFailed || after404.RetryCount != 0 {
		t.Fatalf("expected HTTP 404 download error to abandon immediately to StateFailed with 0 retries, got state=%s retry=%d", after404.State, after404.RetryCount)
	}
	if !strings.Contains(after404.Error, "HTTP 404") {
		t.Fatalf("unexpected failed 404 Error: err=%q", after404.Error)
	}

	// 2. mt_403 should now be running -> fail with HTTP 403 -> immediately StateFailed with RetryCount=0 -> mt_next dispatches!
	cur403, _ := mgr.GetManagedTask("mt_403")
	if cur403.State != StateRunning {
		t.Fatalf("expected mt_403 dispatched after mt_404 abandoned, got %s", cur403.State)
	}
	mgr.scheduler.SyncNodeOverview("n_dl", &DeviceOverview{
		Session: "n_dl",
		Tasks: []TaskStatus{{
			ID:         cur403.RemoteTaskID,
			PoolTaskID: "mt_403",
			Mode:       "trial",
			Stage:      "failed",
			LastStage:  "downloading",
			Error:      "下载阶段报错：HTTP 403 拒绝访问（链接已过期或无访问权限）",
		}},
	})
	setNodeIdle()
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	after403, _ := mgr.GetManagedTask("mt_403")
	if after403.State != StateFailed || after403.RetryCount != 0 {
		t.Fatalf("expected HTTP 403 download error to abandon immediately to StateFailed with 0 retries, got state=%s retry=%d", after403.State, after403.RetryCount)
	}
	nextTask, _ := mgr.GetManagedTask("mt_next")
	if nextTask.State != StateRunning {
		t.Fatalf("expected mt_next to be dispatched while non-retryable tasks paused, got %s", nextTask.State)
	}

	evMu.Lock()
	defer evMu.Unlock()
	if len(failedEvents) != 2 {
		t.Fatalf("expected 2 immediate failure events (mt_404 and mt_403), got %d", len(failedEvents))
	}
}

func TestSchedulerApplies15MinLicenseCooldownForJasnaProcessingStages(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_cd":{"name":"n_cd","endpoint":"m-s-n_cd"}}`), 0o600); err != nil {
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
		"[n_cd] m-s-n_cd | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[n_cd] m-s-n_cd | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var submitSeq atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitSeq.Add(1)
				launched := TaskStatus{ID: "jasna_cd_" + string(rune('0'+n)), Stage: "scanning", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	setNodeIdle := func() {
		mgr.mu.Lock()
		mgr.overviewCache["n_cd"] = overviewCacheEntry{
			fetchedAt: time.Now(),
			data: &DeviceOverview{
				Session:       "n_cd",
				MaxConcurrent: 1,
				GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
				Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			},
		}
		mgr.mu.Unlock()
	}
	setNodeIdle()

	// Part 1: Verify 15-minute cooldown timing starts at Jasna video task start time (jasnaStartedAt + 15m)
	now := time.Now().UTC()
	for _, stage := range []string{"scanning", "encoding", "denoising", "exporting"} {
		// Task ran 4m -> requires remaining cooldown until jasnaStartedAt + 15m (~11m left)
		start4m := now.Add(-4 * time.Minute).Format(time.RFC3339)
		ra, elapsed, needsCD := computeJasnaLicenseRetryAfter(stage, start4m, "", now.Format(time.RFC3339), now)
		if !needsCD || elapsed < 3*time.Minute || ra.Sub(now) < 10*time.Minute || ra.Sub(now) > 12*time.Minute {
			t.Fatalf("stage %s (started 4m ago): expected ~11m remaining cooldown from jasnaStartedAt, got needs=%v elapsed=%v ra=%v", stage, needsCD, elapsed, ra)
		}
		// Task ran 20m (>= 15m) -> already past 15m window -> NO cooldown!
		start20m := now.Add(-20 * time.Minute).Format(time.RFC3339)
		ra20, elapsed20, needsCD20 := computeJasnaLicenseRetryAfter(stage, start20m, "", now.Format(time.RFC3339), now)
		if needsCD20 || elapsed20 < 19*time.Minute || !ra20.IsZero() {
			t.Fatalf("stage %s (started 20m ago): expected immediate retry without cooldown, got needs=%v elapsed=%v ra=%v", stage, needsCD20, elapsed20, ra20)
		}
		// Started 20m ago with FinishedAt 16m ago -> still no cooldown
		stopped16m := now.Add(-16 * time.Minute).Format(time.RFC3339)
		if _, _, needsCDExpired := computeJasnaLicenseRetryAfter(stage, start20m, "", stopped16m, now); needsCDExpired {
			t.Fatalf("stage %s (started 20m ago, stopped 16m ago): expected no cooldown, got needs=true", stage)
		}
		// Long download (StartedAt 20m ago) but Jasna only started 2m ago -> anchored at jasnaStartedAt (~13m remaining)!
		jasna2m := now.Add(-2 * time.Minute).Format(time.RFC3339)
		raDL, elapsedDL, needsDL := computeJasnaLicenseRetryAfterWithJasnaStart(stage, jasna2m, start20m, "", now.Format(time.RFC3339), now)
		if !needsDL || elapsedDL > 3*time.Minute || raDL.Sub(now) < 12*time.Minute || raDL.Sub(now) > 14*time.Minute {
			t.Fatalf("stage %s (long download, jasnaStarted 2m ago): expected ~13m remaining cooldown from jasnaStartedAt, got needs=%v elapsed=%v ra=%v", stage, needsDL, elapsedDL, raDL)
		}
	}
	// Downloading stage failure before Jasna starts produces NO license cooldown
	if _, _, needsDl := computeJasnaLicenseRetryAfter("downloading", now.Add(-1*time.Minute).Format(time.RFC3339), "", now.Format(time.RFC3339), now); needsDl {
		t.Fatalf("expected downloading stage failure NOT to require license cooldown")
	}

	// Part 2a: On a 3/3 key, a crash after 4m takes 1 residual slot (2/3 still free) -> short retry (15s), NOT 15m node lock!
	ks := mgr.GetKeyStore()
	max1 := 1
	kFullOn1, err := ks.Add(CreateJasnaKeyInput{Name: "Single-Slot-Key", LicenseCode: "KEY-FULL1-1234", MaxSlots: &max1})
	if err != nil {
		t.Fatal(err)
	}
	kThreeSlot, err := ks.Add(CreateJasnaKeyInput{Name: "Three-Slot-Key", LicenseCode: "KEY-THREE-5678"})
	if err != nil {
		t.Fatal(err)
	}
	ks.SetNodeBinding(kThreeSlot.ID, "n_cd", "n_cd", now)

	start4mISO := now.Add(-4 * time.Minute).Format(time.RFC3339)
	start25mISO := now.Add(-25 * time.Minute).Format(time.RFC3339)
	nowISO := now.Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_partial_cd",
			Title:            "partial-cooldown.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/partial.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:            StateRunning,
			QueueOrder:       1,
			AssignedNode:     "n_cd",
			AssignedNodeName: "n_cd",
			AssignedKeyID:    kThreeSlot.ID,
			RemoteTaskID:     "jasna_part1",
			Stage:            "denoising",
			StartedAt:        start4mISO,
			JasnaStartedAt:   start4mISO,
			CreatedAt:        start4mISO,
			UpdatedAt:        nowISO,
		},
	})
	mgr.scheduler.SyncNodeOverview("n_cd", &DeviceOverview{
		Session: "n_cd",
		Tasks: []TaskStatus{{
			ID:             "jasna_part1",
			PoolTaskID:     "mt_partial_cd",
			KeyID:          kThreeSlot.ID,
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "denoising",
			Error:          "后台 tmux 进程意外退出，请检查处理日志",
			StartedAt:      start4mISO,
			JasnaStartedAt: start4mISO,
			FinishedAt:     nowISO,
		}},
	})
	partialAfter, _ := mgr.GetManagedTask("mt_partial_cd")
	partialRA, okRA := parseTaskTimestamp(partialAfter.RetryAfter)
	if partialAfter.State != StateRunning || partialAfter.Stage != "retrying" || !okRA || partialRA.Sub(now) > 2*time.Minute {
		t.Fatalf("expected 1/3 cooling key to schedule ~15s quick retry (2 free slots remain), got stage=%s retryAfter=%q waitReason=%q",
			partialAfter.Stage, partialAfter.RetryAfter, partialAfter.WaitReason)
	}
	if !strings.Contains(partialAfter.WaitReason, "仍有 2 个可用名额") {
		t.Fatalf("expected WaitReason to explain 2 remaining free slots, got %q", partialAfter.WaitReason)
	}
	candsPartial := mgr.EvaluateNodeReadiness(context.Background())
	if len(candsPartial) != 1 || !candsPartial[0].EligibleForRun || candsPartial[0].LicenseCooldownUntil != "" {
		t.Fatalf("expected node with 2/3 remaining key slots to stay EligibleForRun=true, got %+v", candsPartial)
	}
	mgr.poolStore.Delete("mt_partial_cd")
	ks.ClearCooldown(kThreeSlot.ID, "n_cd")

	// Part 2a-bis: On a 1/1 key, crash AFTER 25m of Jasna execution requires NO cooldown and retries immediately!
	ks.SetNodeBinding(kFullOn1.ID, "n_cd", "n_cd", now)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_over15_cd",
			Title:            "over15-crash.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/over15.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:            StateRunning,
			QueueOrder:       1,
			AssignedNode:     "n_cd",
			AssignedNodeName: "n_cd",
			AssignedKeyID:    kFullOn1.ID,
			RemoteTaskID:     "jasna_over15",
			Stage:            "denoising",
			StartedAt:        start25mISO,
			JasnaStartedAt:   start25mISO,
			CreatedAt:        start25mISO,
			UpdatedAt:        nowISO,
		},
	})
	mgr.scheduler.SyncNodeOverview("n_cd", &DeviceOverview{
		Session: "n_cd",
		Tasks: []TaskStatus{{
			ID:             "jasna_over15",
			PoolTaskID:     "mt_over15_cd",
			KeyID:          kFullOn1.ID,
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "denoising",
			Error:          "后台 tmux 进程意外退出，请检查处理日志",
			StartedAt:      start25mISO,
			JasnaStartedAt: start25mISO,
			FinishedAt:     nowISO,
		}},
	})
	over15After, _ := mgr.GetManagedTask("mt_over15_cd")
	if over15After.State != StateRunning || over15After.Stage != "retrying" || over15After.RetryAfter != "" || !strings.Contains(over15After.WaitReason, "已运行满 15 分钟") {
		t.Fatalf("expected crash after 25m (>=15m) to retry immediately with no cooldown, got state=%s stage=%s retryAfter=%q waitReason=%q",
			over15After.State, over15After.Stage, over15After.RetryAfter, over15After.WaitReason)
	}
	mgr.poolStore.Delete("mt_over15_cd")

	// Part 2b: Switch n_cd to MaxSlots=1 key -> 1 crash after 4m fills 1/1 -> parks until jasnaStartedAt+15m (~11m left), blocks mt_cd_other, and retries mt_cd_short first on expiry!
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_cd_short",
			Title:            "short-crash.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/short.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:            StateRunning,
			QueueOrder:       1,
			AssignedNode:     "n_cd",
			AssignedNodeName: "n_cd",
			AssignedKeyID:    kFullOn1.ID,
			RemoteTaskID:     "jasna_short1",
			Stage:            "encoding",
			StartedAt:        start4mISO,
			JasnaStartedAt:   start4mISO,
			CreatedAt:        start4mISO,
			UpdatedAt:        nowISO,
		},
		{
			ID:          "mt_cd_other",
			Title:       "other-task.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/other.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  5,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	mgr.scheduler.SyncNodeOverview("n_cd", &DeviceOverview{
		Session: "n_cd",
		Tasks: []TaskStatus{{
			ID:             "jasna_short1",
			PoolTaskID:     "mt_cd_short",
			KeyID:          kFullOn1.ID,
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "encoding",
			Error:          "后台 tmux 进程意外退出，请检查处理日志",
			StartedAt:      start4mISO,
			JasnaStartedAt: start4mISO,
			FinishedAt:     nowISO,
		}},
	})
	setNodeIdle()
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	shortAfter, _ := mgr.GetManagedTask("mt_cd_short")
	otherAfter, _ := mgr.GetManagedTask("mt_cd_other")
	if shortAfter.State != StateRunning || shortAfter.Stage != "retrying" || shortAfter.AssignedNode != "n_cd" || shortAfter.RetryCount != 1 || shortAfter.RetryAfter == "" {
		t.Fatalf("expected mt_cd_short bound to n_cd in StateRunning/retrying during full-pool cooldown, got state=%s stage=%s node=%q retry=%d retryAfter=%q",
			shortAfter.State, shortAfter.Stage, shortAfter.AssignedNode, shortAfter.RetryCount, shortAfter.RetryAfter)
	}
	if fullRA, okFullRA := parseTaskTimestamp(shortAfter.RetryAfter); !okFullRA || fullRA.Sub(now) < 10*time.Minute || fullRA.Sub(now) > 12*time.Minute {
		t.Fatalf("expected full-key cooldown RetryAfter ~11m left (jasnaStartedAt+15m), got %q", shortAfter.RetryAfter)
	}
	if !strings.Contains(shortAfter.WaitReason, "保留当前设备") || !strings.Contains(shortAfter.WaitReason, "原地自动重试") {
		t.Fatalf("expected in-place cooldown WaitReason, got %q", shortAfter.WaitReason)
	}
	if otherAfter.State != StatePending {
		t.Fatalf("expected mt_cd_other NOT to launch on full-cooldown key within 15m, got %s", otherAfter.State)
	}
	if !strings.Contains(otherAfter.WaitReason, "激活码") {
		t.Fatalf("expected mt_cd_other WaitReason to explain license cooldown, got %q", otherAfter.WaitReason)
	}

	// Expire both key cooldown and mt_cd_short's RetryAfter -> mt_cd_short (original task) re-dispatches automatically onto n_cd!
	mgr.mu.Lock()
	mgr.overviewCache["n_cd"].data.Tasks = nil
	mgr.mu.Unlock()
	mgr.scheduler.mu.Lock()
	delete(mgr.scheduler.keyNodeCooldown, kFullOn1.ID+"|n_cd")
	mgr.scheduler.mu.Unlock()
	ks.ClearCooldown(kFullOn1.ID, "n_cd")
	_, _ = mgr.poolStore.Update("mt_cd_short", func(t *ManagedTask) error {
		t.RetryAfter = time.Now().UTC().Add(-2 * time.Second).Format(time.RFC3339)
		return nil
	})
	setNodeIdle()
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	shortResumed, _ := mgr.GetManagedTask("mt_cd_short")
	otherStillPending, _ := mgr.GetManagedTask("mt_cd_other")
	if shortResumed.State != StateRunning || shortResumed.Stage == "retrying" || shortResumed.RetryAfter != "" {
		t.Fatalf("expected mt_cd_short to dispatch onto n_cd after cooldown expired, got state=%s stage=%s retryAfter=%q", shortResumed.State, shortResumed.Stage, shortResumed.RetryAfter)
	}
	if otherStillPending.State != StatePending {
		t.Fatalf("expected mt_cd_other to wait while original task mt_cd_short retries in place, got %s", otherStillPending.State)
	}

	// Part 3: Cleanly succeeded task (even completing in 2m) must record ZERO residual cooldown leases!
	mgr.scheduler.SyncNodeOverview("n_cd", &DeviceOverview{
		Session: "n_cd",
		Tasks: []TaskStatus{{
			ID:         shortResumed.RemoteTaskID,
			PoolTaskID: "mt_cd_short",
			KeyID:      kFullOn1.ID,
			Mode:       "run",
			Stage:      "succeeded",
			LastStage:  "exporting",
			StartedAt:  time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339),
			FinishedAt: time.Now().UTC().Format(time.RFC3339),
		}},
	})
	snapAfterSucc := mgr.GetKeyPoolSnapshot()
	for _, k := range snapAfterSucc.Keys {
		if k.ID == kFullOn1.ID && k.CooldownSlots != 0 {
			t.Fatalf("expected cleanly succeeded task NOT to record any cooldown lease, got CooldownSlots=%d (%+v)", k.CooldownSlots, k)
		}
	}

	// Part 4: MaxRetries=0 Jasna processing failure STILL keeps retrying on n_cd (never abandons) and blocks next task when key is 1/1 full!
	mgr.poolStore.Delete("mt_cd_short")
	mgr.poolStore.Delete("mt_cd_other")
	pinnedStart2m := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_pinned_0retry",
			Title:            "pinned-missing-weights.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/pw.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "n_cd", MaxRetries: 0},
			State:            StateRunning,
			QueueOrder:       1,
			AssignedNode:     "n_cd",
			AssignedNodeName: "n_cd",
			AssignedKeyID:    kFullOn1.ID,
			RemoteTaskID:     "jasna_pin0",
			Stage:            "processing",
			StartedAt:        pinnedStart2m,
			JasnaStartedAt:   pinnedStart2m,
			CreatedAt:        pinnedStart2m,
			UpdatedAt:        pinnedStart2m,
		},
		{
			ID:          "mt_next_wait",
			Title:       "next-blocked.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/nb.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})
	mgr.scheduler.SyncNodeOverview("n_cd", &DeviceOverview{
		Session: "n_cd",
		Tasks: []TaskStatus{{
			ID:             "jasna_pin0",
			PoolTaskID:     "mt_pinned_0retry",
			KeyID:          kFullOn1.ID,
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "processing",
			Error:          "Error: LTX model files missing",
			StartedAt:      pinnedStart2m,
			JasnaStartedAt: pinnedStart2m,
			FinishedAt:     time.Now().UTC().Format(time.RFC3339),
		}},
	})
	setNodeIdle()
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	pinAfter, _ := mgr.GetManagedTask("mt_pinned_0retry")
	nextAfter, _ := mgr.GetManagedTask("mt_next_wait")
	if pinAfter.State != StateRunning || pinAfter.Stage != "retrying" || pinAfter.AssignedNode != "n_cd" {
		t.Fatalf("expected MaxRetries=0 Jasna failure NOT to abandon and stay retrying on n_cd, got state=%s stage=%s node=%q", pinAfter.State, pinAfter.Stage, pinAfter.AssignedNode)
	}
	if nextAfter.State != StatePending || !strings.Contains(nextAfter.WaitReason, "激活码") {
		t.Fatalf("expected next task to be blocked by 15m key cooldown, got state=%s waitReason=%q", nextAfter.State, nextAfter.WaitReason)
	}
}

func TestAutoDispatchNeverExceedsOneTaskOnSingleGPUNodeEvenWithStaleOverview(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_1gpu_stale":{"name":"n_1gpu_stale","endpoint":"m-s-n_1gpu_stale"}}`), 0o600); err != nil {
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
		"[n_1gpu_stale] m-s-n_1gpu_stale | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[n_1gpu_stale] m-s-n_1gpu_stale | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var submitCount atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitCount.Add(1)
				launched := TaskStatus{ID: "jasna_stale_" + string(rune('0'+n)), Stage: "downloading", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	setStaleEmptyOverview := func() {
		mgr.mu.Lock()
		mgr.overviewCache["n_1gpu_stale"] = overviewCacheEntry{
			fetchedAt: time.Now(),
			data: &DeviceOverview{
				Session:         "n_1gpu_stale",
				MaxConcurrent:   3,
				ActiveTaskCount: 0,
				GPUs:            []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
				Env:             EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			},
		}
		mgr.mu.Unlock()
	}
	setStaleEmptyOverview()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_stale_1",
			Title:       "one.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/1.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			QueueOrder:  1,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
		{
			ID:          "mt_stale_2",
			Title:       "two.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/2.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	// 1. Dispatch mt_stale_1 -> inFlight drops back to 0, mt_stale_1 is StateRunning.
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	t1, _ := mgr.GetManagedTask("mt_stale_1")
	t2, _ := mgr.GetManagedTask("mt_stale_2")
	if t1.State != StateRunning || t2.State != StatePending {
		t.Fatalf("expected only mt_stale_1 running and mt_stale_2 pending, got t1=%s t2=%s", t1.State, t2.State)
	}

	// 2. Overwrite overviewCache with stale pre-submit empty DeviceOverview (simulates lagged SSH watch frame).
	setStaleEmptyOverview()
	cands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(cands) != 1 || cands[0].ActiveSlots != 1 || cands[0].AutoDispatchLimit != 1 || cands[0].FreeSlots != 0 {
		t.Fatalf("expected stale overview still to report ActiveSlots=1 AutoDispatchLimit=1 FreeSlots=0, got %+v", cands)
	}

	// 3. Running dispatch cycle again must NOT push mt_stale_2 onto the 1-GPU node!
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	if got := submitCount.Load(); got != 1 {
		t.Fatalf("expected total remote submits to remain 1 despite stale overview, got %d", got)
	}
	t2After, _ := mgr.GetManagedTask("mt_stale_2")
	if t2After.State != StatePending {
		t.Fatalf("expected mt_stale_2 to remain StatePending, got %s", t2After.State)
	}
}

func TestManualDispatchAllowsUpTo3TasksOnSingleGPUNodeAndRejects4th(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_manual":{"name":"n_manual","endpoint":"m-s-n_manual"}}`), 0o600); err != nil {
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
		"[n_manual] m-s-n_manual | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[n_manual] m-s-n_manual | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var submitSeq atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitSeq.Add(1)
				launched := TaskStatus{ID: "jasna_man_" + string(rune('0'+n)), Stage: "downloading", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["n_manual"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "n_manual",
			MaxConcurrent: 3,
			GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
		},
	}
	mgr.mu.Unlock()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{ID: "mt_m1", Title: "m1.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/1.mp4"}, Spec: TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto}, State: StatePending, QueueOrder: 1, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_m2", Title: "m2.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/2.mp4"}, Spec: TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto}, State: StatePending, QueueOrder: 2, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_m3", Title: "m3.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/3.mp4"}, Spec: TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto}, State: StatePending, QueueOrder: 3, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_m4", Title: "m4.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/4.mp4"}, Spec: TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto}, State: StatePending, QueueOrder: 4, CreatedAt: nowISO, UpdatedAt: nowISO},
	})

	// 1. Auto dispatch pushes only mt_m1 (1/1 auto slot)
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	if m1, _ := mgr.GetManagedTask("mt_m1"); m1.State != StateRunning {
		t.Fatalf("expected mt_m1 running, got %s", m1.State)
	}
	if m2, _ := mgr.GetManagedTask("mt_m2"); m2.State != StatePending {
		t.Fatalf("expected mt_m2 still pending after auto-dispatch, got %s", m2.State)
	}

	// 2. Manual DispatchNow pushes mt_m2 (2/3) and mt_m3 (3/3)
	if _, err := mgr.DispatchNowManagedTask(context.Background(), "mt_m2", DispatchNowRequest{TargetNode: "n_manual"}); err != nil {
		t.Fatalf("expected manual push #2 to succeed, got %v", err)
	}
	mgr.scheduler.wg.Wait()
	if m2, _ := mgr.GetManagedTask("mt_m2"); m2.State != StateRunning {
		t.Fatalf("expected mt_m2 running after manual push, got %s", m2.State)
	}

	if _, err := mgr.DispatchNowManagedTask(context.Background(), "mt_m3", DispatchNowRequest{TargetNode: "n_manual"}); err != nil {
		t.Fatalf("expected manual push #3 to succeed, got %v", err)
	}
	mgr.scheduler.wg.Wait()
	if m3, _ := mgr.GetManagedTask("mt_m3"); m3.State != StateRunning {
		t.Fatalf("expected mt_m3 running after manual push, got %s", m3.State)
	}

	// 3. Manual DispatchNow for 4th task MUST fail with max-3 limit error and keep mt_m4 pending
	if _, err := mgr.DispatchNowManagedTask(context.Background(), "mt_m4", DispatchNowRequest{TargetNode: "n_manual"}); err == nil || !strings.Contains(err.Error(), "3/3") {
		t.Fatalf("expected 4th manual push to reject with (3/3) cap error, got err=%v", err)
	}
	if m4, _ := mgr.GetManagedTask("mt_m4"); m4.State != StatePending {
		t.Fatalf("expected mt_m4 to remain StatePending after rejection, got %s", m4.State)
	}
}

func TestMultiGPUAutoDispatchAssignsOneTaskPerIndependentGPUUpTo3(t *testing.T) {
	// Part A: 4-GPU node -> auto-dispatch pushes at most 3 tasks, each assigned to a distinct GPU index!
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "gpu4",
		Name:          "Node-4GPU",
		Host:          "10.0.5.1",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 3,
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::gpu4", nodes.ProbeSummary{
		Online:      true,
		GPUNames:    []string{"RTX 4090", "RTX 4090", "RTX 4090", "RTX 4090"},
		GPUCount:    4,
		ProbedAtSec: time.Now().Unix(),
	})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["ssh::gpu4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::gpu4",
			MaxConcurrent: 3,
			GPUs: []GPUStatus{
				{Index: 0, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
				{Index: 1, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
				{Index: 2, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
				{Index: 3, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
			},
			Env: EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 500},
		},
	}
	mgr.mu.Unlock()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{ID: "mt_4g_1", Title: "g1.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/1.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 1, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_4g_2", Title: "g2.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/2.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 2, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_4g_3", Title: "g3.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/3.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 3, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_4g_4", Title: "g4.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/4.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 4, CreatedAt: nowISO, UpdatedAt: nowISO},
	})

	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	seenGPUs := make(map[string]bool)
	for _, tid := range []string{"mt_4g_1", "mt_4g_2", "mt_4g_3"} {
		tk, _ := mgr.GetManagedTask(tid)
		if len(tk.Attempts) != 1 || tk.Attempts[0].GPUIndex == "" {
			t.Fatalf("expected %s to have been dispatched with explicit GPUIndex in attempt, got %+v", tid, tk)
		}
		gpu := tk.Attempts[0].GPUIndex
		if seenGPUs[gpu] {
			t.Fatalf("duplicate GPU %s assigned across concurrent auto-dispatched tasks", gpu)
		}
		seenGPUs[gpu] = true
		if req := buildSubmitTaskRequestFromManaged(tk); req.GPUIndex != gpu {
			t.Fatalf("expected buildSubmitTaskRequestFromManaged GPUIndex=%q, got %q", gpu, req.GPUIndex)
		}
	}
	if len(seenGPUs) != 3 {
		t.Fatalf("expected 3 distinct GPUs assigned, got %v", seenGPUs)
	}
	t4, _ := mgr.GetManagedTask("mt_4g_4")
	if t4.State != StatePending || len(t4.Attempts) != 0 {
		t.Fatalf("expected 4th task mt_4g_4 to stay StatePending due to max-3 node cap, got state=%s attempts=%d", t4.State, len(t4.Attempts))
	}

	// Part B: 2-GPU node -> auto-dispatch pushes only 2 tasks (1 per GPU), leaving 3rd pending even though hard cap is 3
	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "gpu2",
		Name:          "Node-2GPU",
		Host:          "10.0.5.2",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	reg.UpdateProbeCache("ssh::gpu2", nodes.ProbeSummary{
		Online:      true,
		GPUNames:    []string{"RTX 4090", "RTX 4090"},
		GPUCount:    2,
		ProbedAtSec: time.Now().Unix(),
	})

	tmp2 := t.TempDir()
	store2, err := config.NewStore(filepath.Join(tmp2, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	_, _ = store2.AddSSHNode(config.SSHNodeConfig{ID: "gpu2", Name: "Node-2GPU", Host: "10.0.5.2", User: "root", Enabled: true, MaxConcurrent: 3})
	reg2 := nodes.NewRegistry(store2, nil)
	reg2.UpdateProbeCache("ssh::gpu2", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090", "RTX 4090"}, GPUCount: 2, ProbedAtSec: time.Now().Unix()})
	mgr2 := NewManager(&spyRunner{}, store2, nil, nil)
	mgr2.SetRegistry(reg2)
	defer mgr2.Shutdown()

	mgr2.mu.Lock()
	mgr2.overviewCache["ssh::gpu2"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::gpu2",
			MaxConcurrent: 3,
			GPUs: []GPUStatus{
				{Index: 0, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
				{Index: 1, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 500, MemTotalMB: 24576},
			},
			Env: EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 500},
		},
	}
	mgr2.mu.Unlock()

	mgr2.poolStore.AddBatch([]ManagedTask{
		{ID: "mt_2g_1", Title: "a.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/a.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 1, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_2g_2", Title: "b.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/b.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 2, CreatedAt: nowISO, UpdatedAt: nowISO},
		{ID: "mt_2g_3", Title: "c.mp4", InputSource: "url", InputItem: &TaskInputItem{Source: "url", URL: "https://cdn.example.com/c.mp4"}, Spec: TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"}, Dispatch: DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false}, State: StatePending, QueueOrder: 3, CreatedAt: nowISO, UpdatedAt: nowISO},
	})
	mgr2.scheduler.runDispatchCycle()
	mgr2.scheduler.wg.Wait()

	g1, _ := mgr2.GetManagedTask("mt_2g_1")
	g2, _ := mgr2.GetManagedTask("mt_2g_2")
	g3, _ := mgr2.GetManagedTask("mt_2g_3")
	if len(g1.Attempts) != 1 || len(g2.Attempts) != 1 || g1.Attempts[0].GPUIndex == g2.Attempts[0].GPUIndex {
		t.Fatalf("expected 2-GPU node to dispatch 2 tasks onto distinct GPUs, got g1=%+v g2=%+v", g1.Attempts, g2.Attempts)
	}
	if g3.State != StatePending || len(g3.Attempts) != 0 {
		t.Fatalf("expected 3rd task on 2-GPU node to stay pending under auto-dispatch, got state=%s attempts=%d", g3.State, len(g3.Attempts))
	}
}

func TestSyncNodeOverviewAdoptsPendingAndPausedPoolTaskRunningOnNode(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"259bf0":{"name":"259bf0","endpoint":"m-s-259bf0"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	colabRunner := &mockReclaimColabRunner{}
	colabRunner.setSessions(
		"[259bf0] m-s-259bf0 | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[259bf0] m-s-259bf0 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(colabRunner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "n1", Name: "Node-1", Host: "10.0.6.1", User: "root", Enabled: true})
	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "n2", Name: "Node-2", Host: "10.0.6.2", User: "root", Enabled: true})

	reg := nodes.NewRegistry(store, colabSvc)
	reg.UpdateProbeCache("default::259bf0", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})
	reg.UpdateProbeCache("ssh::n1", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})
	reg.UpdateProbeCache("ssh::n2", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	now := time.Now().UTC()
	nowISO := now.Format(time.RFC3339)
	olderISO := now.Add(-2 * time.Minute).Format(time.RFC3339)
	failAtISO := now.Add(-10 * time.Second).Format(time.RFC3339)
	staleBeforeFailISO := now.Add(-15 * time.Second).Format(time.RFC3339)

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_a69d3a9c",
			Title:       "sdam-8303.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/sdam-8303.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			WaitReason:  "等待调度",
			QueueOrder:  1,
			CreatedAt:   olderISO,
			UpdatedAt:   olderISO,
		},
		{
			ID:          "mt_flap",
			Title:       "flap.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/flap.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			WaitReason:  "原 Colab 设备 259bf0 已被回收，已自动回到队列等待新设备",
			RetryCount:  1,
			QueueOrder:  2,
			CreatedAt:   olderISO,
			UpdatedAt:   olderISO,
			Attempts: []TaskAttempt{
				{
					Attempt:      1,
					NodeKey:      "default::259bf0",
					NodeName:     "259bf0",
					Provider:     "colab",
					RemoteTaskID: "jasna_flap",
					StartedAt:    olderISO,
					FinishedAt:   failAtISO,
					Status:       "failed",
					Error:        "Colab 设备已被回收或离线",
				},
			},
		},
		{
			ID:          "mt_stale",
			Title:       "stale.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/stale.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			RetryAfter:  now.Add(10 * time.Minute).Format(time.RFC3339),
			QueueOrder:  3,
			CreatedAt:   olderISO,
			UpdatedAt:   olderISO,
			Attempts: []TaskAttempt{
				{
					Attempt:      1,
					NodeKey:      "ssh::n1",
					NodeName:     "Node-1",
					Provider:     "ssh",
					RemoteTaskID: "jasna_dead",
					StartedAt:    olderISO,
					FinishedAt:   failAtISO,
					Status:       "failed",
					Error:        "编码阶段报错：CUDA OOM",
				},
			},
		},
		{
			ID:          "mt_paused_live",
			Title:       "paused-live.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/paused.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePaused,
			WaitReason:  "已手动暂停调度",
			QueueOrder:  4,
			CreatedAt:   olderISO,
			UpdatedAt:   olderISO,
		},
	})

	// Part 1 & 2 & 3: SyncNodeOverview adopts live pending task (mt_a69d3a9c) and offline-flap task (mt_flap),
	// while ignoring stale pre-failure frame for mt_stale.
	colabOv := &DeviceOverview{
		Session: "default::259bf0",
		Env:     EnvStatus{JasnaInstalled: true, Activated: false, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		Tasks: []TaskStatus{
			{
				ID:           "jasna_live1",
				PoolTaskID:   "mt_a69d3a9c",
				Mode:         "trial",
				Model:        "ltx-undistilled",
				Stage:        "scanning",
				Progress:     12,
				ProgressText: "正在加载模型与初始化推理...",
				TmuxAlive:    true,
				StartedAt:    olderISO,
				UpdatedAt:    nowISO,
			},
			{
				ID:           "jasna_flap",
				PoolTaskID:   "mt_flap",
				Mode:         "run",
				Model:        "ltx-undistilled",
				Stage:        "encoding",
				Progress:     35,
				ProgressText: "VAE 编码中",
				TmuxAlive:    true,
				StartedAt:    olderISO,
				UpdatedAt:    nowISO,
			},
		},
	}
	mgr.mu.Lock()
	mgr.overviewCache["default::259bf0"] = overviewCacheEntry{fetchedAt: time.Now(), data: cloneOverview(colabOv)}
	mgr.mu.Unlock()
	mgr.scheduler.SyncNodeOverview("default::259bf0", colabOv)

	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Env:     EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		Tasks: []TaskStatus{
			{
				ID:           "jasna_dead",
				PoolTaskID:   "mt_stale",
				Mode:         "run",
				Model:        "ltx-undistilled",
				Stage:        "encoding",
				TmuxAlive:    true,
				ResumeCount:  0,
				StartedAt:    olderISO,
				UpdatedAt:    staleBeforeFailISO,
			},
		},
	})

	liveGot, _ := mgr.GetManagedTask("mt_a69d3a9c")
	if liveGot.State != StateRunning || liveGot.RemoteTaskID != "jasna_live1" || liveGot.AssignedNodeName != "259bf0" || liveGot.WaitReason != "" {
		t.Fatalf("expected mt_a69d3a9c to be adopted as StateRunning on 259bf0, got %+v", liveGot)
	}
	if len(liveGot.Attempts) != 1 || liveGot.Attempts[0].Status != "running" || liveGot.Attempts[0].RemoteTaskID != "jasna_live1" {
		t.Fatalf("expected 1 running attempt recorded for mt_a69d3a9c, got %+v", liveGot.Attempts)
	}

	flapGot, _ := mgr.GetManagedTask("mt_flap")
	if flapGot.State != StateRunning || flapGot.RemoteTaskID != "jasna_flap" || flapGot.Stage != "encoding" || flapGot.WaitReason != "" {
		t.Fatalf("expected offline-flap task mt_flap to be re-adopted as StateRunning, got %+v", flapGot)
	}
	if len(flapGot.Attempts) != 1 || flapGot.Attempts[0].Status != "running" || flapGot.Attempts[0].Error != "" {
		t.Fatalf("expected flap attempt reopened as running, got %+v", flapGot.Attempts)
	}

	staleGot, _ := mgr.GetManagedTask("mt_stale")
	if staleGot.State != StatePending {
		t.Fatalf("expected stale pre-failure frame NOT to adopt mt_stale, got state=%s", staleGot.State)
	}

	// Part 4: BuildSnapshot reconciles cached overview for StatePaused task without an explicit SyncNodeOverview call,
	// and runDispatchCycle does NOT double-dispatch already-adopted tasks to ssh::n2.
	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n1",
			Env:     EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
			Tasks: []TaskStatus{
				{
					ID:           "jasna_paused_live",
					PoolTaskID:   "mt_paused_live",
					Mode:         "run",
					Model:        "ltx-undistilled",
					Stage:        "denoising",
					Progress:     50,
					ProgressText: "AI 推理中",
					TmuxAlive:    true,
					StartedAt:    olderISO,
					UpdatedAt:    nowISO,
				},
			},
		},
	}
	mgr.overviewCache["ssh::n2"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n2",
			Env:     EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		},
	}
	mgr.mu.Unlock()

	snap := mgr.GetTaskPoolSnapshot(context.Background())
	if snap.Summary.Running != 3 || snap.Summary.Paused != 0 {
		t.Fatalf("expected Summary.Running=3 and Summary.Paused=0 after BuildSnapshot reconciliation, got %+v", snap.Summary)
	}
	for _, tk := range snap.Tasks {
		if tk.External && (tk.RemoteTaskID == "jasna_live1" || tk.RemoteTaskID == "jasna_paused_live") {
			t.Fatalf("expected no duplicate external task after adoption, got %+v", tk)
		}
	}

	pausedGot, _ := mgr.GetManagedTask("mt_paused_live")
	if pausedGot.State != StateRunning || pausedGot.AssignedNodeName != "Node-1" || pausedGot.RemoteTaskID != "jasna_paused_live" {
		t.Fatalf("expected StatePaused task to be reconciled into StateRunning on Node-1, got %+v", pausedGot)
	}

	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	liveAfterCycle, _ := mgr.GetManagedTask("mt_a69d3a9c")
	if liveAfterCycle.AssignedNode != "default::259bf0" || len(liveAfterCycle.Attempts) != 1 {
		t.Fatalf("expected runDispatchCycle NOT to double-dispatch mt_a69d3a9c, got node=%s attempts=%d", liveAfterCycle.AssignedNode, len(liveAfterCycle.Attempts))
	}
}

func TestGPUOverloadAndLowVRAMBlocksDispatch(t *testing.T) {
	// 1. Boundary checks for isGPUOverloadedAndLowVRAM (>80% util AND <8GB free VRAM)
	if !isGPUOverloadedAndLowVRAM(GPUStatus{Index: 0, UtilPercent: 85, MemUsedMB: 9216, MemTotalMB: 15360}) {
		t.Fatal("expected util 85% and free 6GB to be blocked")
	}
	if isGPUOverloadedAndLowVRAM(GPUStatus{Index: 0, UtilPercent: 80, MemUsedMB: 9216, MemTotalMB: 15360}) {
		t.Fatal("expected exact 80% util NOT to be blocked (requires > 80%)")
	}
	if isGPUOverloadedAndLowVRAM(GPUStatus{Index: 0, UtilPercent: 90, MemUsedMB: 7168, MemTotalMB: 15360}) {
		t.Fatal("expected exact 8GB free VRAM NOT to be blocked (requires < 8GB)")
	}
	if isGPUOverloadedAndLowVRAM(GPUStatus{Index: 0, UtilPercent: 95, MemUsedMB: 2048, MemTotalMB: 15360}) {
		t.Fatal("expected 95% util with 13GB free VRAM NOT to be blocked")
	}
	if isGPUOverloadedAndLowVRAM(GPUStatus{Index: 0, UtilPercent: 30, MemUsedMB: 12000, MemTotalMB: 15360}) {
		t.Fatal("expected 30% util with 3.3GB free VRAM NOT to be blocked")
	}
	if isGPUOverloadedAndLowVRAM(GPUStatus{Index: 0, UtilPercent: 95, MemTotalMB: 0}) {
		t.Fatal("expected missing MemTotalMB telemetry NOT to be blocked")
	}

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"healthy":{"name":"healthy","endpoint":"m-s-healthy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	colabRunner := &mockReclaimColabRunner{}
	colabRunner.setSessions(
		"[healthy] m-s-healthy | Hardware: L4 | Shape: Standard | Variant: GPU\n",
		"[healthy] m-s-healthy | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(colabRunner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "overloaded", Name: "Node-Busy", Host: "10.0.8.1", User: "root", Enabled: true, MaxConcurrent: 3})
	reg := nodes.NewRegistry(store, colabSvc)
	reg.UpdateProbeCache("ssh::overloaded", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	var submitCount atomic.Int32
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				n := submitCount.Add(1)
				launched := TaskStatus{ID: fmt.Sprintf("jasna_gpu_%d", n), Stage: "downloading", TmuxAlive: true}
				b, _ := json.Marshal(launched)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + string(b) + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.mu.Lock()
	mgr.overviewCache["ssh::overloaded"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::overloaded",
			MaxConcurrent: 3,
			GPU:           &GPUStatus{Index: 0, Name: "Tesla T4", UtilPercent: 92, MemUsedMB: 12000, MemTotalMB: 15360},
			GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", UtilPercent: 92, MemUsedMB: 12000, MemTotalMB: 15360}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		},
	}
	// Keep healthy Colab unready until part 4
	mgr.overviewCache["healthy"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "healthy",
			Env:     EnvStatus{JasnaInstalled: false},
		},
	}
	mgr.mu.Unlock()

	// 2. EvaluateNodes shows FreeSlots == 0 and GPU reason
	cands := mgr.EvaluateNodeReadiness(context.Background())
	var busyCand *NodeScheduleCandidate
	for i := range cands {
		if cands[i].NodeKey == "ssh::overloaded" {
			busyCand = &cands[i]
			break
		}
	}
	if busyCand == nil || busyCand.FreeSlots != 0 {
		t.Fatalf("expected overloaded low-VRAM node to have 0 free slots, got %+v", busyCand)
	}
	joinedReasons := strings.Join(busyCand.IneligibleReasons, " ")
	if !strings.Contains(joinedReasons, "负载过高") || !strings.Contains(joinedReasons, "显存") {
		t.Fatalf("expected IneligibleReasons to mention GPU overload and VRAM, got %v", busyCand.IneligibleReasons)
	}

	// 3. Auto-dispatch skips overloaded node; manual DispatchNow & direct SubmitTask also reject
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_gpu_wait",
			Title:       "wait.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/wait.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: false},
			State:       StatePending,
			QueueOrder:  1,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	tkWait, _ := mgr.GetManagedTask("mt_gpu_wait")
	if tkWait.State != StatePending || len(tkWait.Attempts) != 0 || submitCount.Load() != 0 {
		t.Fatalf("expected auto-dispatch NOT to push task to overloaded node, got state=%s attempts=%d submits=%d", tkWait.State, len(tkWait.Attempts), submitCount.Load())
	}
	if !strings.Contains(tkWait.WaitReason, "负载过高") || !strings.Contains(tkWait.WaitReason, "显存") {
		t.Fatalf("expected WaitReason to explain GPU overload & VRAM, got %q", tkWait.WaitReason)
	}

	if _, err := mgr.DispatchNowManagedTask(context.Background(), "mt_gpu_wait", DispatchNowRequest{TargetNode: "ssh::overloaded"}); err == nil || !strings.Contains(err.Error(), "负载过高") || !strings.Contains(err.Error(), "显存") {
		t.Fatalf("expected manual DispatchNow to reject overloaded node, got err=%v", err)
	}
	if _, err := mgr.SubmitTask(context.Background(), "ssh::overloaded", SubmitTaskRequest{
		Mode: "run", Model: "ltx-undistilled", InputSource: "remote", InputPath: "/content/direct.mp4",
	}); err == nil || !errors.Is(err, errGPUOverloadedLowVRAM) {
		t.Fatalf("expected direct SubmitTask to fail with errGPUOverloadedLowVRAM, got err=%v", err)
	}

	// 4. Readying healthy node routes auto-dispatch there instead of overloaded node
	mgr.mu.Lock()
	mgr.overviewCache["healthy"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "healthy",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", UtilPercent: 20, MemUsedMB: 1000, MemTotalMB: 23034}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		},
	}
	mgr.mu.Unlock()

	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	tkWait, _ = mgr.GetManagedTask("mt_gpu_wait")
	if tkWait.State != StateRunning || tkWait.AssignedNode != "healthy" {
		t.Fatalf("expected task to dispatch to healthy node healthy, got state=%s node=%s wait=%q", tkWait.State, tkWait.AssignedNode, tkWait.WaitReason)
	}

	// 5. Multi-GPU node skips overloaded GPU #0 and only uses healthy GPU #1 (FreeSlots=1, not 2)
	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "multi", Name: "Node-MultiGPU", Host: "10.0.8.3", User: "root", Enabled: true, MaxConcurrent: 3})
	reg.UpdateProbeCache("ssh::multi", nodes.ProbeSummary{Online: true, GPUCount: 2, ProbedAtSec: time.Now().Unix()})
	mgr.mu.Lock()
	mgr.overviewCache["ssh::multi"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::multi",
			MaxConcurrent: 3,
			GPUs: []GPUStatus{
				{Index: 0, Name: "RTX 4090", UtilPercent: 90, MemUsedMB: 20000, MemTotalMB: 24576}, // 4.5GB free -> blocked
				{Index: 1, Name: "RTX 4090", UtilPercent: 15, MemUsedMB: 2000, MemTotalMB: 24576},  // 22GB free -> healthy
			},
			Env: EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		},
	}
	mgr.mu.Unlock()

	candsAfter := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range candsAfter {
		if c.NodeKey == "ssh::multi" && c.FreeSlots != 1 {
			t.Fatalf("expected multi-GPU node with 1 overloaded GPU to expose FreeSlots=1, got %d", c.FreeSlots)
		}
	}

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_mg_1",
			Title:       "mg1.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/mg1.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::multi", AllowAutoReassign: false},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
		{
			ID:          "mt_mg_2",
			Title:       "mg2.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/mg2.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::multi", AllowAutoReassign: false},
			State:       StatePending,
			QueueOrder:  3,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()

	mg1, _ := mgr.GetManagedTask("mt_mg_1")
	mg2, _ := mgr.GetManagedTask("mt_mg_2")
	if len(mg1.Attempts) != 1 || mg1.Attempts[0].NodeKey != "ssh::multi" || mg1.Attempts[0].GPUIndex != "1" {
		t.Fatalf("expected mt_mg_1 to be dispatched to ssh::multi GPU #1, got attempts=%+v state=%s", mg1.Attempts, mg1.State)
	}
	if mg2.State != StatePending || len(mg2.Attempts) != 0 {
		t.Fatalf("expected mt_mg_2 NOT to use overloaded GPU #0, got state=%s attempts=%d", mg2.State, len(mg2.Attempts))
	}
	if _, err := mgr.DispatchNowManagedTask(context.Background(), "mt_mg_2", DispatchNowRequest{TargetNode: "ssh::multi", TargetGPU: "0"}); err == nil || !strings.Contains(err.Error(), "GPU #0") || !strings.Contains(err.Error(), "负载过高") {
		t.Fatalf("expected manual DispatchNow pinning overloaded GPU #0 to be rejected, got err=%v", err)
	}
}

func TestEvaluateNodesSupportsStagingDuringNativeTasksVsLegacyTasks(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "n1", Name: "Node-Native", Host: "10.0.9.1", User: "root", Enabled: true, MaxConcurrent: 2})
	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "n2", Name: "Node-Legacy", Host: "10.0.9.2", User: "root", Enabled: true, MaxConcurrent: 2})

	reg := nodes.NewRegistry(store, nil)
	defer reg.Shutdown()
	reg.UpdateProbeCache("ssh::n1", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})
	reg.UpdateProbeCache("ssh::n2", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:         "ssh::n1",
			ActiveTaskCount: 1,
			Env:             EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: "2.1.0", ActiveSlots: 1, DiskFreeGB: 100},
		},
	}
	mgr.overviewCache["ssh::n2"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:         "ssh::n2",
			ActiveTaskCount: 1,
			Env:             EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: "2.2.5", ActiveSlots: 1, DiskFreeGB: 100},
		},
	}
	mgr.mu.Unlock()

	cands := mgr.EvaluateNodeReadiness(context.Background())
	byKey := make(map[string]NodeScheduleCandidate, len(cands))
	for _, c := range cands {
		byKey[c.NodeKey] = c
	}
	if !byKey["ssh::n1"].SupportsStaging {
		t.Fatalf("expected SupportsStaging=true when autoUpgrade=true even with active tasks, got %+v", byKey["ssh::n1"])
	}
	if !byKey["ssh::n2"].SupportsStaging {
		t.Fatalf("expected SupportsStaging=true when WorkerVersion >= 2.2.0, got %+v", byKey["ssh::n2"])
	}

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.AutoUpgradeWorker = false
	}); err != nil {
		t.Fatal(err)
	}
	candsDisabled := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range candsDisabled {
		if c.NodeKey == "ssh::n1" && c.SupportsStaging {
			t.Fatalf("expected SupportsStaging=false when WorkerVersion < 2.2.0 and autoUpgrade=false, got %+v", c)
		}
	}
}

func TestSyncNodeOverviewReconcilesSucceededTrialTaskAfterRequeue(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.AddSSHNode(config.SSHNodeConfig{ID: "n1", Name: "Node-1", Host: "10.0.8.1", User: "root", Enabled: true})
	reg := nodes.NewRegistry(store, nil)
	defer reg.Shutdown()
	reg.UpdateProbeCache("ssh::n1", nodes.ProbeSummary{Online: true, GPUCount: 1, ProbedAtSec: time.Now().Unix()})

	var submitCount atomic.Int32
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(strings.Join(args, " "), "task-submit") || strings.Contains(script, "task-submit") {
				submitCount.Add(1)
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	now := time.Now().UTC()
	createdISO := now.Add(-10 * time.Minute).Format(time.RFC3339)
	failAtISO := now.Add(-5 * time.Second).Format(time.RFC3339)
	finAtISO := now.Add(-2 * time.Second).Format(time.RFC3339)
	retryQueuedISO := now.Add(-1 * time.Second).Format(time.RFC3339)

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_trial_ok",
			Title:       "trial-done.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/trial-done.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			WaitReason:  "原 Colab 设备已被回收，已自动回到队列等待新设备",
			RetryCount:  1,
			QueueOrder:  1,
			CreatedAt:   createdISO,
			QueuedAt:    failAtISO,
			UpdatedAt:   failAtISO,
			Attempts: []TaskAttempt{
				{
					Attempt:      1,
					NodeKey:      "ssh::n1",
					NodeName:     "Node-1",
					Provider:     "ssh",
					RemoteTaskID: "jasna_trial_1",
					StartedAt:    createdISO,
					FinishedAt:   failAtISO,
					Status:       "failed",
					Error:        "Colab 设备已被回收或离线",
				},
			},
		},
		{
			ID:          "mt_trial_retried",
			Title:       "trial-retried.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/trial-retried.mp4"},
			Spec:        TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n1"},
			State:       StatePending,
			WaitReason:  "已重新排队，等待调度器分配节点...",
			QueueOrder:  2,
			CreatedAt:   createdISO,
			QueuedAt:    retryQueuedISO,
			UpdatedAt:   retryQueuedISO,
			Attempts: []TaskAttempt{
				{
					Attempt:      1,
					NodeKey:      "ssh::n1",
					NodeName:     "Node-1",
					Provider:     "ssh",
					RemoteTaskID: "jasna_old_ok",
					StartedAt:    createdISO,
					FinishedAt:   finAtISO,
					Status:       "succeeded",
				},
			},
		},
	})

	ov := &DeviceOverview{
		Session: "ssh::n1",
		Env:     EnvStatus{JasnaInstalled: true, Activated: false, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 200},
		Tasks: []TaskStatus{
			{
				ID:           "jasna_trial_1",
				PoolTaskID:   "mt_trial_ok",
				Mode:         "trial",
				Model:        "ltx-undistilled",
				Stage:        "succeeded",
				TmuxAlive:    true, // Simulates terminal status while tmux session is tearing down.
				Progress:     100,
				ProgressText: "已完成",
				OutputPath:   "/root/jasna-work/outputs/trial-done-LTX-trial.mp4",
				CreatedAt:    createdISO,
				StartedAt:    createdISO,
				FinishedAt:   finAtISO,
				UpdatedAt:    finAtISO,
			},
			{
				ID:         "jasna_old_ok",
				PoolTaskID: "mt_trial_retried",
				Mode:       "trial",
				Model:      "ltx-undistilled",
				Stage:      "succeeded",
				Progress:   100,
				CreatedAt:  createdISO,
				StartedAt:  createdISO,
				FinishedAt: finAtISO,
				UpdatedAt:  finAtISO,
			},
		},
	}

	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"] = overviewCacheEntry{fetchedAt: time.Now(), data: cloneOverview(ov)}
	mgr.mu.Unlock()

	// SyncNodeOverview must adopt mt_trial_ok to StateSucceeded even with TmuxAlive=true,
	// while NOT prematurely closing mt_trial_retried whose previous attempt already succeeded before retry.
	mgr.scheduler.SyncNodeOverview("ssh::n1", ov)
	if isRemoteTaskActive(ov.Tasks[0]) {
		t.Fatalf("expected terminal succeeded task with TmuxAlive=true NOT to be considered active")
	}

	gotOK, _ := mgr.GetManagedTask("mt_trial_ok")
	if gotOK.State != StateSucceeded || gotOK.Progress != 100 || gotOK.Error != "" || gotOK.WaitReason != "" {
		t.Fatalf("expected mt_trial_ok reconciled to StateSucceeded, got %+v", gotOK)
	}
	if len(gotOK.Attempts) != 1 || gotOK.Attempts[0].Status != "succeeded" || gotOK.Attempts[0].Error != "" {
		t.Fatalf("expected mt_trial_ok attempt updated to succeeded without error, got %+v", gotOK.Attempts)
	}

	// Ensure scheduler never re-dispatches mt_trial_ok on subsequent cycles.
	if _, err := mgr.PauseManagedTask("mt_trial_retried"); err != nil {
		t.Fatalf("PauseManagedTask failed: %v", err)
	}
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	if submitCount.Load() != 0 {
		t.Fatalf("expected 0 new submits for reconciled succeeded trial task, got %d", submitCount.Load())
	}

	gotRetried, _ := mgr.GetManagedTask("mt_trial_retried")
	if gotRetried.State != StatePaused {
		t.Fatalf("expected manually retried mt_trial_retried NOT to be auto-closed by prior succeeded attempt, got %s", gotRetried.State)
	}
}

func TestPollOnlineSessionsCanonicalKeyDoesNotFalselyRequeueLiveColabTask(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"259bf0":{"name":"259bf0","endpoint":"m-s-259bf0"}}`), 0o600); err != nil {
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
		ID:               "mt_canon_live",
		Title:            "sdam-8303.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/sdam-8303.mp4"},
		Spec:             TaskSpec{Mode: "trial", Model: "ltx-undistilled", UploadMode: "none"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
		State:            StateRunning,
		AssignedNode:     "259bf0",
		AssignedNodeName: "259bf0",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_canon1",
		Stage:            "scanning",
		StartedAt:        nowISO,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})

	mgr.mu.Lock()
	mgr.overviewCache["259bf0"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data:      &DeviceOverview{Session: "259bf0"},
	}
	mgr.overviewCache["default::259bf0"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data:      &DeviceOverview{Session: "default::259bf0"},
	}
	mgr.mu.Unlock()

	mgr.pollOnlineSessions()

	got, _ := mgr.GetManagedTask("mt_canon_live")
	if got.State != StateRunning || got.RetryCount != 0 || got.AssignedNode != "259bf0" {
		t.Fatalf("expected live Colab task under canonical key default::259bf0 NOT to be falsely requeued, got %+v", got)
	}
}

func TestNotifyManagedTerminalRunAndTrialLogsAndTelegram(t *testing.T) {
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

	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.Update(func(c *config.AppConfig) {
		c.SSHNodes = []config.SSHNodeConfig{{
			ID:      "n1",
			Name:    "4090服务器",
			Enabled: true,
			Host:    "10.0.0.10",
			Port:    22,
			User:    "root",
		}}
		c.Telegram.Enabled = true
		c.Telegram.BotToken = "123:TEST"
		c.Telegram.ChatID = "888"
		c.Telegram.APIBaseURL = srv.URL
		c.Telegram.NotifyJasnaDone = true
		c.Telegram.NotifyJasnaUploaded = true
		c.Telegram.NotifyJasnaFailed = true
	})
	if err != nil {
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
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tgMu.Lock()
			got := len(tgTexts)
			tgMu.Unlock()
			if got >= want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		tgMu.Lock()
		got := len(tgTexts)
		tgMu.Unlock()
		t.Fatalf("expected %d Telegram pushes, got %d: %+v", want, got, tgTexts)
	}

	startedAt := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	finishedAt := time.Now().UTC().Format(time.RFC3339)
	nowISO := finishedAt

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_formal_run",
			Title:            "movie-a.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/movie-a.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", ModelLabel: "LTX Top Quality", AutoUpload: true, UploadMode: "rclone"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n1"},
			State:            StateRunning,
			AssignedNode:     "ssh::n1",
			AssignedNodeName: "4090服务器",
			AssignedProvider: "ssh",
			RemoteTaskID:     "jasna_run00001",
			Stage:            "uploading",
			StartedAt:        startedAt,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
		{
			ID:               "mt_trial_ok",
			Title:            "trial-b.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/trial-b.mp4"},
			Spec:             TaskSpec{Mode: "trial", Model: "ltx-undistilled", ModelLabel: "LTX Top Quality", AutoUpload: true, UploadMode: "rclone"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto},
			State:            StateRunning,
			AssignedNode:     "default::259bf0",
			AssignedNodeName: "259bf0",
			AssignedProvider: "colab",
			RemoteTaskID:     "jasna_tri00001",
			Stage:            "processing",
			StartedAt:        startedAt,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
		{
			ID:               "mt_trial_fail",
			Title:            "trial-c.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/trial-c.mp4"},
			Spec:             TaskSpec{Mode: "trial", Model: "ltx-8step", ModelLabel: "LTX 8-Step"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n1", MaxRetries: 0},
			State:            StateRunning,
			AssignedNode:     "ssh::n1",
			AssignedNodeName: "4090服务器",
			AssignedProvider: "ssh",
			RemoteTaskID:     "jasna_tri00002",
			Stage:            "processing",
			StartedAt:        startedAt,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
	})

	// (a) Pooled formal run succeeds + auto-uploaded + (c) trial fails on SSH node
	sshOv := &DeviceOverview{
		Session: "ssh::n1",
		Env:     EnvStatus{JasnaInstalled: true, Activated: true},
		Tasks: []TaskStatus{
			{
				ID:         "jasna_run00001",
				PoolTaskID: "mt_formal_run",
				Mode:       "run",
				Stage:      "succeeded",
				Progress:   100,
				OutputPath: "/root/outputs/movie-a.mp4",
				RemotePath: "r2:bucket/movie-a.bin",
				StartedAt:  startedAt,
				FinishedAt: finishedAt,
				UpdatedAt:  finishedAt,
			},
			{
				ID:         "jasna_tri00002",
				PoolTaskID: "mt_trial_fail",
				Mode:       "trial",
				Stage:      "failed",
				LastStage:  "downloading",
				Error:      "HTTP 404 Not Found",
				ExitCode:   1,
				StartedAt:  startedAt,
				FinishedAt: finishedAt,
				UpdatedAt:  finishedAt,
			},
		},
	}
	mgr.scheduler.SyncNodeOverview("ssh::n1", sshOv)
	// Repeat SyncNodeOverview must deduplicate events & Telegram pushes
	mgr.scheduler.SyncNodeOverview("ssh::n1", sshOv)

	// (b) Pooled trial succeeds on Colab (even with AutoUpload:true, must NOT record or push uploaded)
	colabOv := &DeviceOverview{
		Session: "default::259bf0",
		Env:     EnvStatus{JasnaInstalled: true, Activated: true},
		Tasks: []TaskStatus{
			{
				ID:         "jasna_tri00001",
				PoolTaskID: "mt_trial_ok",
				Mode:       "trial",
				Stage:      "succeeded",
				Progress:   100,
				OutputPath: "/content/outputs/trial-b.mp4",
				RemotePath: "gdrive:should-not-upload",
				StartedAt:  startedAt,
				FinishedAt: finishedAt,
				UpdatedAt:  finishedAt,
			},
		},
	}
	mgr.scheduler.SyncNodeOverview("default::259bf0", colabOv)
	mgr.scheduler.SyncNodeOverview("default::259bf0", colabOv)

	waitTG(3)
	time.Sleep(50 * time.Millisecond)

	evMu.Lock()
	gotEvents := append([]eventlog.Entry(nil), events...)
	evMu.Unlock()
	if len(gotEvents) != 3 {
		t.Fatalf("expected 3 event logs (run done merged with upload, trial failed, trial done), got %d: %+v", len(gotEvents), gotEvents)
	}
	if gotEvents[0].Action != "jasna.done" || !strings.Contains(gotEvents[0].Title, "Jasna 视频修复完成") ||
		!strings.Contains(gotEvents[0].Detail, "上传目录: r2:bucket/movie-a.bin") ||
		strings.Contains(gotEvents[0].Detail, "输出文件") ||
		strings.Contains(gotEvents[0].Detail, "/root/outputs/movie-a.mp4") ||
		gotEvents[1].Action != "jasna.failed" || !strings.Contains(gotEvents[1].Title, "Jasna 试用测速失败") ||
		gotEvents[2].Action != "jasna.done" || !strings.Contains(gotEvents[2].Title, "Jasna 试用测速完成") ||
		!strings.Contains(gotEvents[2].Detail, "试用测速") {
		t.Fatalf("unexpected pooled event log sequence: %+v", gotEvents)
	}

	tgMu.Lock()
	gotTG := append([]string(nil), tgTexts...)
	tgMu.Unlock()
	if len(gotTG) != 3 {
		t.Fatalf("expected exactly 3 Telegram messages after dedup, got %d: %+v", len(gotTG), gotTG)
	}
	joinedTG := strings.Join(gotTG, "\n---\n")
	if !strings.Contains(joinedTG, "Jasna LTX 视频修复完成") ||
		!strings.Contains(joinedTG, "Jasna LTX 试用测速完成") ||
		!strings.Contains(joinedTG, "Jasna LTX 试用测速失败") {
		t.Fatalf("missing expected Telegram message headers in %q", joinedTG)
	}
	if strings.Contains(joinedTG, "Jasna 成品已自动上传/归档") {
		t.Fatalf("uploaded notification must be suppressed when done notification already sent: %q", joinedTG)
	}
	if !strings.Contains(gotTG[0], "上传目录") || !strings.Contains(gotTG[0], "r2:bucket/movie-a.bin") ||
		strings.Contains(gotTG[0], "输出文件") || strings.Contains(gotTG[0], "/root/outputs/movie-a.mp4") {
		t.Fatalf("expected uploaded done message to show only 上传目录 without local 输出文件: %q", gotTG[0])
	}
	if strings.Contains(joinedTG, "gdrive:should-not-upload") {
		t.Fatalf("trial task must not emit upload notification: %q", joinedTG)
	}

	// (d) Pooled formal run configured as local-only (AutoUpload:false, UploadMode:"none", RemotePath:"")
	// must emit a warning-level jasna.done event with [仅保留本地] + 输出文件 + 上传目录: 仅保留本地, and Telegram done_local_only reminder.
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_local_only_run",
		Title:            "local-clip.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/local-clip.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", ModelLabel: "LTX Top Quality", AutoUpload: false, UploadMode: "none"},
		Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "default::259bf0"},
		State:            StateRunning,
		AssignedNode:     "default::259bf0",
		AssignedNodeName: "259bf0",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_local01",
		Stage:            "exporting",
		StartedAt:        startedAt,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})
	mgr.scheduler.SyncNodeOverview("default::259bf0", &DeviceOverview{
		Session: "default::259bf0",
		Env:     EnvStatus{JasnaInstalled: true, Activated: true},
		Tasks: []TaskStatus{{
			ID:         "jasna_local01",
			PoolTaskID: "mt_local_only_run",
			Mode:       "run",
			Stage:      "succeeded",
			Progress:   100,
			OutputPath: "/content/outputs/local-clip.mp4",
			StartedAt:  startedAt,
			FinishedAt: finishedAt,
			UpdatedAt:  finishedAt,
		}},
	})
	waitTG(4)

	evMu.Lock()
	localEvs := append([]eventlog.Entry(nil), events...)
	evMu.Unlock()
	if len(localEvs) != 4 {
		t.Fatalf("expected 4 total events (no jasna.uploaded for local-only), got %d: %+v", len(localEvs), localEvs)
	}
	lastEv := localEvs[3]
	if lastEv.Action != "jasna.done" ||
		lastEv.Level != eventlog.LevelWarning ||
		!strings.Contains(lastEv.Title, "[仅保留本地]") ||
		!strings.Contains(lastEv.Detail, "输出文件: /content/outputs/local-clip.mp4") ||
		!strings.Contains(lastEv.Detail, "上传目录: 仅保留本地") {
		t.Fatalf("expected warning jasna.done with [仅保留本地] detail, got %+v", lastEv)
	}

	tgMu.Lock()
	localTG := gotTG
	if len(tgTexts) >= 4 {
		localTG = append([]string(nil), tgTexts...)
	}
	tgMu.Unlock()
	if len(localTG) != 4 ||
		!strings.Contains(localTG[3], "🔴") ||
		!strings.Contains(localTG[3], "[仅保留本地 · 未上传]") ||
		!strings.Contains(localTG[3], "输出文件") ||
		!strings.Contains(localTG[3], "/content/outputs/local-clip.mp4") ||
		!strings.Contains(localTG[3], "设备回收后将丢失") {
		t.Fatalf("expected done_local_only Telegram push with red alert and Colab reminder, got %+v", localTG)
	}

	// (e) When NotifyJasnaDone=false and NotifyJasnaUploaded=true, uploaded formal run falls back to standalone uploaded push.
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Telegram.NotifyJasnaDone = false
		c.Telegram.NotifyJasnaUploaded = true
	}); err != nil {
		t.Fatal(err)
	}
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_uploaded_fallback",
		Title:            "movie-e.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/movie-e.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", ModelLabel: "LTX Top Quality", AutoUpload: true},
		Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n1"},
		State:            StateRunning,
		AssignedNode:     "ssh::n1",
		AssignedNodeName: "4090服务器",
		AssignedProvider: "ssh",
		RemoteTaskID:     "jasna_run00002",
		Stage:            "uploading",
		StartedAt:        startedAt,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Env:     EnvStatus{JasnaInstalled: true, Activated: true},
		Tasks: []TaskStatus{{
			ID:         "jasna_run00002",
			PoolTaskID: "mt_uploaded_fallback",
			Mode:       "run",
			Stage:      "succeeded",
			Progress:   100,
			OutputPath: "/root/outputs/movie-e.mp4",
			RemotePath: "r2:bucket/movie-e.bin",
			StartedAt:  startedAt,
			FinishedAt: finishedAt,
			UpdatedAt:  finishedAt,
		}},
	})
	waitTG(5)

	tgMu.Lock()
	fallbackTG := append([]string(nil), tgTexts...)
	tgMu.Unlock()
	if len(fallbackTG) != 5 ||
		!strings.Contains(fallbackTG[4], "Jasna 成品已自动上传/归档") ||
		!strings.Contains(fallbackTG[4], "r2:bucket/movie-e.bin") {
		t.Fatalf("expected fallback uploaded Telegram push when NotifyJasnaDone=false, got %+v", fallbackTG)
	}
}

func TestSchedulerOnlyRequeuesUnfinishedTasksWhenDeviceDeletedNotTempOffline(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sshNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "GPU-Server-A",
		Enabled: true,
		Host:    "10.0.0.10",
		Port:    22,
		User:    "root",
	})
	if err != nil {
		t.Fatal(err)
	}
	sshKey := nodes.FormatSSHNodeKey(sshNode.ID)

	colabSvc := colab.NewService(&mockReclaimColabRunner{}, store)
	defer colabSvc.Shutdown()
	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_ssh_retrying",
		Title:            "ssh-keep-bound.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/a.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 0},
		State:            StateRunning,
		QueueOrder:       1,
		AssignedNode:     sshKey,
		AssignedNodeName: "GPU-Server-A",
		AssignedProvider: "ssh",
		Stage:            "retrying",
		StartedAt:        nowISO,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})

	// 1. Existing SSH node temporarily goes offline (Online=false) -> task MUST stay bound (NOT return to StatePending).
	reg.UpdateProbeCache(sshKey, nodes.ProbeSummary{Online: false, Error: "connection refused", ProbedAtSec: time.Now().Unix()})
	for i := 0; i < 3; i++ {
		mgr.scheduler.runDispatchCycle()
	}
	afterTempOffline, _ := mgr.GetManagedTask("mt_ssh_retrying")
	if afterTempOffline.State != StateRunning || afterTempOffline.AssignedNode != sshKey {
		t.Fatalf("expected temporary offline NOT to requeue unfinished task, got state=%s node=%q", afterTempOffline.State, afterTempOffline.AssignedNode)
	}

	// 2. Device is actually deleted/removed -> unfinished task immediately returns to Waiting Queue (StatePending) without retry-cap abandonment!
	if err := store.DeleteSSHNode(sshNode.ID); err != nil {
		t.Fatal(err)
	}
	mgr.scheduler.runDispatchCycle()
	afterDelete, _ := mgr.GetManagedTask("mt_ssh_retrying")
	if afterDelete.State != StatePending || afterDelete.AssignedNode != "" {
		t.Fatalf("expected deleted device to return unfinished retrying task to StatePending, got state=%s node=%q", afterDelete.State, afterDelete.AssignedNode)
	}
}

func TestSchedulerDoesNotShowLicenseCooldownWhileTaskRunning(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_run":{"name":"n_run","endpoint":"m-s-n_run"}}`), 0o600); err != nil {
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
		"[n_run] m-s-n_run | Hardware: L4 | Shape: Standard | Variant: GPU\n",
		"[n_run] m-s-n_run | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, colabSvc)
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	started1mAgo := time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339)

	// 1. Active running task: must NOT show license cooldown or mark EligibleForRun=false.
	mgr.mu.Lock()
	mgr.overviewCache["n_run"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "n_run",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100, ActiveSlots: 1},
			Tasks: []TaskStatus{{
				ID:             "jasna_active1",
				Mode:           "run",
				Stage:          "processing",
				TmuxAlive:      true,
				JasnaStartedAt: started1mAgo,
			}},
		},
	}
	mgr.mu.Unlock()

	candsRunning := mgr.scheduler.EvaluateNodes(context.Background())
	if len(candsRunning) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(candsRunning))
	}
	cRunning := candsRunning[0]
	if !cRunning.EligibleForRun || cRunning.LicenseCooldownUntil != "" || cRunning.FreeSlots != 0 {
		t.Fatalf("expected active running node EligibleForRun=true, no LicenseCooldownUntil, FreeSlots=0; got eligible=%v cd=%q free=%d reasons=%v",
			cRunning.EligibleForRun, cRunning.LicenseCooldownUntil, cRunning.FreeSlots, cRunning.IneligibleReasons)
	}
	for _, r := range cRunning.IneligibleReasons {
		if strings.Contains(r, "激活码冷却中") {
			t.Fatalf("unexpected cooldown reason while task running: %v", cRunning.IneligibleReasons)
		}
	}

	// 2. Cleanly succeeded task within 15m: must NOT show failure cooldown either.
	mgr.mu.Lock()
	mgr.overviewCache["n_run"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "n_run",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			Tasks: []TaskStatus{{
				ID:             "jasna_done1",
				Mode:           "run",
				Stage:          "succeeded",
				TmuxAlive:      false,
				JasnaStartedAt: started1mAgo,
			}},
		},
	}
	mgr.mu.Unlock()

	candsDone := mgr.scheduler.EvaluateNodes(context.Background())
	if len(candsDone) != 1 || candsDone[0].LicenseCooldownUntil != "" || !candsDone[0].EligibleForRun {
		t.Fatalf("expected succeeded task NOT to show cooldown, got %+v", candsDone)
	}

	// 3. Failed task whose JasnaStartedAt was >= 15m ago (even if FinishedAt was 1m ago) does NOT consume a cooldown slot;
	// 1 failed task within 15m of JasnaStartedAt takes 1/3 slots (leaving 2/3 free, EligibleForRun=true);
	// 3 failed tasks within 15m fill all 3/3 slots and enforce & show earliest license cooldown countdown.
	now := time.Now().UTC()
	jasna3mAgo := now.Add(-3 * time.Minute).Format(time.RFC3339)
	jasna2mAgo := now.Add(-2 * time.Minute).Format(time.RFC3339)
	jasna1mAgo := now.Add(-1 * time.Minute).Format(time.RFC3339)
	stopped1mAgo := now.Add(-1 * time.Minute).Format(time.RFC3339)
	mgr.mu.Lock()
	mgr.overviewCache["n_run"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "n_run",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
			Tasks: []TaskStatus{
				{
					ID:             "jasna_old_over15",
					Mode:           "run",
					Stage:          "failed",
					LastStage:      "processing",
					TmuxAlive:      false,
					JasnaStartedAt: now.Add(-25 * time.Minute).Format(time.RFC3339),
					FinishedAt:     stopped1mAgo,
				},
				{
					ID:             "jasna_fail1",
					Mode:           "run",
					Stage:          "failed",
					LastStage:      "processing",
					TmuxAlive:      false,
					JasnaStartedAt: jasna3mAgo,
					FinishedAt:     stopped1mAgo,
				},
			},
		},
	}
	mgr.mu.Unlock()

	candsOneFail := mgr.scheduler.EvaluateNodes(context.Background())
	if len(candsOneFail) != 1 || !candsOneFail[0].EligibleForRun || candsOneFail[0].FreeSlots != 1 || candsOneFail[0].LicenseCooldownUntil != "" {
		t.Fatalf("expected 1 recent fail + 1 >=15m fail on 3-slot key to leave 2/3 key slots (1 GPU FreeSlot, EligibleForRun=true), got %+v", candsOneFail)
	}

	mgr.mu.Lock()
	mgr.overviewCache["n_run"].data.Tasks = []TaskStatus{
		{
			ID:             "jasna_old_over15",
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "processing",
			JasnaStartedAt: now.Add(-25 * time.Minute).Format(time.RFC3339),
			FinishedAt:     stopped1mAgo,
		},
		{
			ID:             "jasna_fail1",
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "processing",
			JasnaStartedAt: jasna3mAgo,
			FinishedAt:     stopped1mAgo,
		},
		{
			ID:             "jasna_fail2",
			Mode:           "run",
			Stage:          "cancelled",
			LastStage:      "encoding",
			JasnaStartedAt: jasna2mAgo,
			FinishedAt:     stopped1mAgo,
		},
		{
			ID:             "jasna_fail3",
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "denoising",
			JasnaStartedAt: jasna1mAgo,
			FinishedAt:     stopped1mAgo,
		},
	}
	mgr.mu.Unlock()

	candsFailed := mgr.scheduler.EvaluateNodes(context.Background())
	if len(candsFailed) != 1 || candsFailed[0].LicenseCooldownUntil == "" || candsFailed[0].EligibleForRun {
		t.Fatalf("expected 3 failed tasks within 15m to exhaust 3/3 slots and enforce cooldown countdown, got %+v", candsFailed)
	}
	wantEarliest := now.Add(-3 * time.Minute).Add(jasnaLicenseCooldown).UTC().Format(time.RFC3339)
	if candsFailed[0].LicenseCooldownUntil != wantEarliest {
		t.Fatalf("expected earliest LicenseCooldownUntil=%q, got %q", wantEarliest, candsFailed[0].LicenseCooldownUntil)
	}
	foundCD := false
	for _, r := range candsFailed[0].IneligibleReasons {
		if strings.Contains(r, "激活码冷却中") {
			foundCD = true
		}
	}
	if !foundCD {
		t.Fatalf("expected exhausted 3/3 cooldown IneligibleReasons to contain cooldown countdown, got %v", candsFailed[0].IneligibleReasons)
	}
}

func TestSortNodeCandidatesForOverviewOrder(t *testing.T) {
	nodesList := []NodeScheduleCandidate{
		{NodeKey: "n_offline", Name: "alpha-offline", Online: false},
		{NodeKey: "n_undeployed", Name: "beta-undeployed", Online: true, OverviewReady: true, JasnaInstalled: false},
		{NodeKey: "n_deploying", Name: "gamma-deploying", Online: true, OverviewReady: true, DeployBusy: true, DeployStage: "deploying"},
		{NodeKey: "n_unactivated", Name: "delta-unactivated", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: false},
		{NodeKey: "n_not_ready", Name: "epsilon-not-ready", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: false},
		{NodeKey: "n_full_load", Name: "kappa-full-load", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 0, RunningTaskCount: 0, ActiveSlots: 0, Score: 120},
		{NodeKey: "n_ready_idle_1slot", Name: "zeta-idle-1", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 1, Score: 100},
		{NodeKey: "n_ready_idle_2slot", Name: "eta-idle-2", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 2, Score: 90},
		{NodeKey: "n_ready_run_1", Name: "theta-run-1", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, RunningTaskCount: 1, ActiveSlots: 1, FreeSlots: 0, Score: 80},
		{NodeKey: "n_ready_run_2", Name: "iota-run-2", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, RunningTaskCount: 0, ActiveSlots: 0, FreeSlots: 1, Score: 70},
	}
	tasks := []ManagedTask{
		{ID: "t1", State: StateRunning, Stage: "processing", AssignedNode: "n_ready_run_2"},
		{ID: "t2", State: StateDispatching, Stage: "queued", AssignedNode: "n_ready_run_2"},
	}

	sortNodeCandidatesForOverview(nodesList, tasks)

	want := []string{
		"n_ready_run_2",      // rank 0, 2 running tasks via task list
		"n_ready_run_1",      // rank 0, 1 running task
		"n_ready_idle_2slot", // rank 1, 2 free slots
		"n_ready_idle_1slot", // rank 1, 1 free slot
		"n_full_load",        // rank 2, eligible but 0 free slots (not running Jasna)
		"n_not_ready",        // rank 3
		"n_unactivated",      // rank 4
		"n_deploying",        // rank 5
		"n_undeployed",       // rank 6
		"n_offline",          // rank 7
	}
	for idx, w := range want {
		if nodesList[idx].NodeKey != w {
			got := make([]string, len(nodesList))
			for i, n := range nodesList {
				got[i] = n.NodeKey
			}
			t.Fatalf("unexpected overview order:\n got: %v\nwant: %v", got, want)
		}
	}
}

func TestSortNodeCandidatesForOverviewProgressColabAndStability(t *testing.T) {
	ptrF := func(v float64) *float64 { return &v }
	baseNodes := []NodeScheduleCandidate{
		// Rank 0: running nodes — must sort by highest task progress DESC, then shortest Colab remaining ASC, ignoring Score.
		{NodeKey: "ssh::slow", Name: "ssh-slow", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, RunningTaskCount: 1, ActiveSlots: 1, FreeSlots: 0, Score: 9999},
		{NodeKey: "colab::mid_long", Name: "g4-mid-long", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, RunningTaskCount: 1, ActiveSlots: 1, FreeSlots: 0, ColabRemainingHours: ptrF(6.5), Score: 100},
		{NodeKey: "colab::mid_short", Name: "g4-mid-short", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, RunningTaskCount: 1, ActiveSlots: 1, FreeSlots: 0, ColabRemainingHours: ptrF(1.25), Score: 10},
		{NodeKey: "ssh::fast", Name: "ssh-fast", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, RunningTaskCount: 1, ActiveSlots: 1, FreeSlots: 0, Score: 5},
		// Rank 1: idle ready — Colab shortest remaining first (including overdue negative), then non-Colab regardless of Score.
		{NodeKey: "ssh::idle_high_score", Name: "ssh-idle", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 2, Score: 5000},
		{NodeKey: "colab::idle_8h", Name: "l4-8h", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 1, ColabRemainingHours: ptrF(8.0), Score: 300},
		{NodeKey: "colab::idle_0.5h", Name: "l4-0.5h", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 1, ColabRemainingHours: ptrF(0.5), Score: 10},
		{NodeKey: "colab::idle_overdue", Name: "l4-overdue", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, EligibleForRun: true, FreeSlots: 1, ColabRemainingHours: ptrF(-0.1), Score: 1},
		// Rank 3: paused Colab vs disabled vs unready — sub-status order, paused Colab by shortest remaining time.
		{NodeKey: "ssh::disabled", Name: "ssh-disabled", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, DispatchDisabled: true, EligibleForRun: false},
		{NodeKey: "colab::paused_long", Name: "g4-paused-long", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, ColabDispatchBlocked: true, EligibleForRun: false, ColabRemainingHours: ptrF(3.5)},
		{NodeKey: "colab::paused_short", Name: "g4-paused-short", Online: true, OverviewReady: true, JasnaInstalled: true, Activated: true, ColabDispatchBlocked: true, EligibleForRun: false, ColabRemainingHours: ptrF(0.8)},
		// Rank 5: deploying ahead of probing, deploying sorted by deploy progress DESC then Colab remaining ASC.
		{NodeKey: "ssh::probing", Name: "ssh-probing", Online: true, OverviewReady: false, JasnaInstalled: false},
		{NodeKey: "colab::deploy_20", Name: "g4-dep-20", Online: true, OverviewReady: true, DeployBusy: true, DeployStage: "deploying", DeployProgress: 20, ColabRemainingHours: ptrF(1.0)},
		{NodeKey: "colab::deploy_75", Name: "g4-dep-75", Online: true, OverviewReady: true, DeployBusy: true, DeployStage: "deploying", DeployProgress: 75, ColabRemainingHours: ptrF(5.0)},
	}
	tasks := []ManagedTask{
		{ID: "t_fast", State: StateRunning, Stage: "processing", AssignedNode: "ssh::fast", Progress: 86.2},
		{ID: "t_mid_short", State: StateRunning, Stage: "processing", AssignedNode: "colab::mid_short", Progress: 45.4},
		{ID: "t_mid_long", State: StateRunning, Stage: "processing", AssignedNode: "colab::mid_long", Progress: 45.1},
		{ID: "t_slow", State: StateRunning, Stage: "processing", AssignedNode: "ssh::slow", Progress: 12.0},
		// Upload-only task must NOT override progress or count as active compute slot.
		{ID: "t_upload_only", State: StateRunning, Stage: "uploading", AssignedNode: "ssh::slow", Progress: 99.0},
	}

	gotNodes := append([]NodeScheduleCandidate(nil), baseNodes...)
	sortNodeCandidatesForOverview(gotNodes, tasks)

	want := []string{
		"ssh::fast",
		"colab::mid_short",
		"colab::mid_long",
		"ssh::slow",
		"colab::idle_overdue",
		"colab::idle_0.5h",
		"colab::idle_8h",
		"ssh::idle_high_score",
		"colab::paused_short",
		"colab::paused_long",
		"ssh::disabled",
		"colab::deploy_75",
		"colab::deploy_20",
		"ssh::probing",
	}
	for idx, w := range want {
		if gotNodes[idx].NodeKey != w {
			got := make([]string, len(gotNodes))
			for i, n := range gotNodes {
				got[i] = n.NodeKey
			}
			t.Fatalf("unexpected overview order:\n got: %v\nwant: %v", got, want)
		}
	}

	// Simulate severe live GPU telemetry score jitter: order must stay identical.
	jitterNodes := append([]NodeScheduleCandidate(nil), baseNodes...)
	for i := range jitterNodes {
		jitterNodes[i].Score = float64(len(jitterNodes)-i) * 777.7
	}
	sortNodeCandidatesForOverview(jitterNodes, tasks)
	for idx, w := range want {
		if jitterNodes[idx].NodeKey != w {
			t.Fatalf("order shifted when live GPU Score jittered at index %d: got %s, want %s", idx, jitterNodes[idx].NodeKey, w)
		}
	}
}

func TestUpdateManagedTaskTrialToRunDispatchesRunAndClearsStaleRemote(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g_edit":{"name":"g_edit","endpoint":"m-s-gedit"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	colabRunner := &mockReclaimColabRunner{}
	colabRunner.setSessions(
		"[g_edit] m-s-gedit | Hardware: L4 | Shape: Standard | Variant: GPU\n",
		"[g_edit] m-s-gedit | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(colabRunner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var submittedManifests []map[string]any
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				const b64Prefix = `_in = base64.b64decode("`
				var taskID string
				if idxStart := strings.Index(script, b64Prefix); idxStart >= 0 {
					rest := script[idxStart+len(b64Prefix):]
					if idxEnd := strings.Index(rest, `"`); idxEnd >= 0 {
						rawJSON, decErr := base64.StdEncoding.DecodeString(rest[:idxEnd])
						if decErr == nil {
							var payload struct {
								Manifest map[string]any `json:"manifest"`
								Status   TaskStatus     `json:"status"`
							}
							if json.Unmarshal(rawJSON, &payload) == nil {
								mu.Lock()
								submittedManifests = append(submittedManifests, payload.Manifest)
								mu.Unlock()
								taskID = payload.Status.ID
							}
						}
					}
				}
				if taskID == "" {
					taskID = "jasna_edit0001"
				}
				return colab.RunResult{
					Stdout: workerReadySentinel + "\n" + submitSentinel + fmt.Sprintf(`{"id":%q,"mode":"run","stage":"queued","tmux_alive":true}`, taskID) + "\n",
				}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()
	nodeKey := "g_edit"

	mgr := NewManager(runner, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()
	mgr.mu.Lock()
	mgr.workerReady[nodeKey] = workerbin.SHA256()
	mgr.overviewCache[nodeKey] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       nodeKey,
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env: EnvStatus{
				JasnaInstalled: false,
				Activated:      false,
				WorkerVersion:  minWorkerVersionForStaging,
				DiskFreeGB:     100,
			},
		},
	}
	mgr.mu.Unlock()

	// 1. Publish as trial while pending, edit to run before dispatch -> dispatched manifest must be run
	autoUp := true
	pub, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		Inputs:      []TaskInputItem{{Source: "url", URL: "https://cdn.example.com/edit-test.mp4"}},
		Mode:        "trial",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: nodeKey},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks trial failed: %v", err)
	}
	mt := pub.Tasks[0]
	if _, err := mgr.PauseManagedTask(mt.ID); err != nil {
		t.Fatalf("PauseManagedTask failed: %v", err)
	}
	mgr.mu.Lock()
	mgr.overviewCache[nodeKey] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       nodeKey,
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      true,
				WorkerVersion:  minWorkerVersionForStaging,
				DiskFreeGB:     100,
			},
		},
	}
	mgr.mu.Unlock()
	updatedSpec := mt.Spec
	updatedSpec.Mode = "run"
	updatedSpec.AutoUpload = autoUp
	updatedSpec.UploadMode = ""
	if _, err := mgr.UpdateManagedTask(context.Background(), mt.ID, UpdateManagedTaskRequest{
		Spec: &updatedSpec,
	}); err != nil {
		t.Fatalf("UpdateManagedTask trial->run failed: %v", err)
	}
	if _, err := mgr.DispatchNowManagedTask(context.Background(), mt.ID, DispatchNowRequest{}); err != nil {
		t.Fatalf("DispatchNowManagedTask failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(submittedManifests)
		mu.Unlock()
		if n >= 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if len(submittedManifests) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 submitted manifest, got %d", len(submittedManifests))
	}
	m0 := submittedManifests[0]
	mu.Unlock()
	if m0["mode"] != "run" {
		t.Fatalf("expected dispatched manifest mode=run after edit, got %v", m0["mode"])
	}
	if m0["auto_upload"] != true {
		t.Fatalf("expected dispatched manifest auto_upload=true after edit, got %v", m0["auto_upload"])
	}

	// Free slot from task 1 and reset mock node overview to idle before testing redispatch on task 2
	if _, err := mgr.CancelManagedTask(context.Background(), mt.ID); err != nil {
		t.Fatalf("CancelManagedTask on task 1 failed: %v", err)
	}
	mgr.mu.Lock()
	mgr.overviewCache[nodeKey] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       nodeKey,
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      true,
				WorkerVersion:  minWorkerVersionForStaging,
				DiskFreeGB:     100,
			},
		},
	}
	mgr.mu.Unlock()

	// 2. Task that already ran as trial (failed/cancelled with RemoteTaskID/Resumable) edited to run:
	// must clear stale RemoteTaskID/Resumable and block resume_in_place, forcing clean redispatch as run.
	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_stale_trial",
		Title:            "stale-trial.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/stale.mp4"},
		Spec:             TaskSpec{Mode: "trial", Model: "ltx-undistilled", OutputFormat: "mp4", UploadMode: "none"},
		Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: nodeKey},
		State:            StateFailed,
		AssignedNode:     nodeKey,
		AssignedNodeName: "EditNode",
		RemoteTaskID:     "jasna_oldtrial1",
		Stage:            "failed",
		Stages:           []StageStep{{Key: "denoising", Label: "AI 修复", Status: "failed", SpeedTest: true}},
		Resumable:        true,
		HasResumeCache:   true,
		ResumeCount:      1,
		OutputPath:       "/root/stale-LTX-trial.mp4",
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
	}})

	edited, err := mgr.UpdateManagedTask(context.Background(), "mt_stale_trial", UpdateManagedTaskRequest{
		Spec: &TaskSpec{
			Mode:         "run",
			Model:        "ltx-undistilled",
			OutputFormat: "mp4",
			AutoUpload:   true,
			UploadMode:   "",
		},
	})
	if err != nil {
		t.Fatalf("UpdateManagedTask on failed trial failed: %v", err)
	}
	if edited.RemoteTaskID != "" || edited.Resumable || edited.HasResumeCache || edited.ResumeCount != 0 || edited.OutputPath != "" || len(edited.Stages) != 0 {
		t.Fatalf("expected stale remote state cleared on spec change, got %+v", edited)
	}
	if _, err := mgr.RetryManagedTask(context.Background(), "mt_stale_trial", RetryManagedTaskRequest{Mode: "resume_in_place"}); err == nil {
		t.Fatalf("expected resume_in_place to be rejected after editing spec mode from trial to run")
	}
	if _, err := mgr.RetryManagedTask(context.Background(), "mt_stale_trial", RetryManagedTaskRequest{Mode: "redispatch"}); err != nil {
		t.Fatalf("expected redispatch to succeed after editing spec mode, got %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(submittedManifests)
		mu.Unlock()
		if n >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if len(submittedManifests) != 2 {
		mu.Unlock()
		gotStale, _ := mgr.GetManagedTask("mt_stale_trial")
		t.Fatalf("expected 2nd submitted manifest from redispatch, got %d (state=%s wait=%q err=%q)", len(submittedManifests), gotStale.State, gotStale.WaitReason, gotStale.Error)
	}
	m1 := submittedManifests[1]
	mu.Unlock()
	if m1["mode"] != "run" {
		t.Fatalf("expected redispatched manifest mode=run, got %v", m1["mode"])
	}

	// 3. Reject invalid mode / model / input source combinations in UpdateTask
	if _, err := mgr.UpdateManagedTask(context.Background(), mt.ID, UpdateManagedTaskRequest{
		Spec: &TaskSpec{Mode: "bogus", Model: "ltx-undistilled"},
	}); err == nil {
		t.Fatalf("expected invalid mode rejected")
	}
	if _, err := mgr.UpdateManagedTask(context.Background(), mt.ID, UpdateManagedTaskRequest{
		Spec: &TaskSpec{Mode: "trial", Model: "basicvsrpp"},
	}); err == nil {
		t.Fatalf("expected trial + basicvsrpp rejected")
	}

	// 4. Cross-mode remote task adoption guard
	mtRun := ManagedTask{State: StatePending, Spec: TaskSpec{Mode: "run"}}
	rtTrial := TaskStatus{ID: "jasna_oldtrial1", Mode: "trial", Stage: "processing", TmuxAlive: true}
	if canAdoptActiveRemoteAttempt(mtRun, nodeKey, rtTrial, time.Now(), time.Now()) {
		t.Fatalf("expected canAdoptActiveRemoteAttempt to reject trial remote task for run ManagedTask")
	}
	rtTrialDone := TaskStatus{ID: "jasna_oldtrial1", Mode: "trial", Stage: "succeeded"}
	if canAdoptSucceededRemoteAttempt(mtRun, nodeKey, rtTrialDone) {
		t.Fatalf("expected canAdoptSucceededRemoteAttempt to reject trial remote task for run ManagedTask")
	}
}

func TestSchedulerDoesNotReplayActiveWorkerInPlaceRetryingTask(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"n_replay":{"name":"n_replay","endpoint":"m-s-n_replay"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	colabRunner := &mockReclaimColabRunner{}
	colabRunner.setSessions(
		"[n_replay] m-s-n_replay | Hardware: T4 | Shape: Standard | Variant: GPU\n",
		"[n_replay] m-s-n_replay | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	colabSvc := colab.NewService(colabRunner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()

	var submitCount atomic.Int32
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				submitCount.Add(1)
				return colab.RunResult{Stdout: workerReadySentinel + "\n" + submitSentinel + `{"id":"jasna_replay99","stage":"queued","tmux_alive":true}` + "\n"}, nil
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	nodeKey := "n_replay"
	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_8578db4c",
		Title:            "dvaj-434.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/dvaj-434.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: true, UploadMode: "rclone"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
		State:            StateRunning,
		AssignedNode:     nodeKey,
		AssignedNodeName: "n_replay",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_orig0001",
		Stage:            "uploading",
		TmuxAlive:        true,
		StartedAt:        nowISO,
		CreatedAt:        nowISO,
		UpdatedAt:        nowISO,
		Attempts: []TaskAttempt{{
			Attempt:      1,
			NodeKey:      nodeKey,
			NodeName:     "n_replay",
			Provider:     "colab",
			RemoteTaskID: "jasna_orig0001",
			StartedAt:    nowISO,
			Status:       "running",
		}},
	}})

	// 1. Worker enters in-place upload retry: remote stage becomes "retrying" while tmux is still alive.
	workerOverview := &DeviceOverview{
		Session:       nodeKey,
		MaxConcurrent: 1,
		GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
		Env: EnvStatus{
			JasnaInstalled: true,
			Activated:      true,
			WorkerReady:    true,
			WorkerVersion:  minWorkerVersionForStaging,
			DiskFreeGB:     100,
			ActiveSlots:    1,
		},
		Tasks: []TaskStatus{{
			ID:           "jasna_orig0001",
			PoolTaskID:   "mt_8578db4c",
			Mode:         "run",
			Stage:        "retrying",
			LastStage:    "uploading",
			TmuxAlive:    true,
			ProgressText: "上传出错，2 分 后原地自动重试上传（第 13 次）",
			Error:        "rename ~/jasna-work/outputs/dvaj-434-LTX-328a3072.mp4: no such file or directory",
			StartedAt:    nowISO,
			UpdatedAt:    nowISO,
		}},
	}
	mgr.mu.Lock()
	mgr.overviewCache[nodeKey] = overviewCacheEntry{fetchedAt: time.Now(), data: workerOverview}
	mgr.mu.Unlock()
	mgr.scheduler.SyncNodeOverview(nodeKey, workerOverview)

	for i := 0; i < 3; i++ {
		mgr.scheduler.runDispatchCycle()
	}

	if submitCount.Load() != 0 {
		t.Fatalf("expected 0 duplicate dispatches for active worker in-place retrying task, got %d", submitCount.Load())
	}
	got, ok := mgr.GetManagedTask("mt_8578db4c")
	if !ok {
		t.Fatal("missing managed task mt_8578db4c")
	}
	if got.State != StateRunning || got.RemoteTaskID != "jasna_orig0001" || !got.TmuxAlive || len(got.Attempts) != 1 {
		t.Fatalf("expected original attempt preserved without replay, got state=%s remote=%q alive=%v attempts=%d",
			got.State, got.RemoteTaskID, got.TmuxAlive, len(got.Attempts))
	}

	// 2. If remote task actually finishes as "failed" (TmuxAlive=false) and scheduler parks it with RemoteTaskID=="" and expired RetryAfter,
	// runDispatchCycle MUST re-dispatch as expected.
	failedOverview := &DeviceOverview{
		Session:       nodeKey,
		MaxConcurrent: 1,
		GPUs:          []GPUStatus{{Index: 0, Name: "Tesla T4", MemTotalMB: 15360}},
		Env: EnvStatus{
			JasnaInstalled: true,
			Activated:      true,
			WorkerReady:    true,
			WorkerVersion:  minWorkerVersionForStaging,
			DiskFreeGB:     100,
			ActiveSlots:    0,
		},
		Tasks: []TaskStatus{{
			ID:         "jasna_orig0001",
			PoolTaskID: "mt_8578db4c",
			Mode:       "run",
			Stage:      "failed",
			LastStage:  "uploading",
			TmuxAlive:  false,
			Error:      "upload failed",
			StartedAt:  nowISO,
			FinishedAt: nowISO,
			UpdatedAt:  nowISO,
		}},
	}
	mgr.mu.Lock()
	mgr.overviewCache[nodeKey] = overviewCacheEntry{fetchedAt: time.Now(), data: failedOverview}
	mgr.mu.Unlock()
	mgr.scheduler.SyncNodeOverview(nodeKey, failedOverview)

	_, _ = mgr.poolStore.Update("mt_8578db4c", func(mt *ManagedTask) error {
		mt.RetryAfter = time.Now().UTC().Add(-1 * time.Second).Format(time.RFC3339)
		return nil
	})
	mgr.scheduler.runDispatchCycle()

	deadline := time.Now().Add(2 * time.Second)
	for submitCount.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if submitCount.Load() != 1 {
		t.Fatalf("expected 1 re-dispatch after scheduler-parked retry cooldown expired, got %d", submitCount.Load())
	}
}

func TestManagedTaskEffectiveUploadPathEnrichmentAndSync(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := nodes.NewRegistry(store, nil)
	defer reg.Shutdown()
	runner := &spyRunner{}
	mgr := NewManager(runner, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "Upload Host",
		Enabled: true,
		Host:    "10.0.0.198",
		JasnaOverride: &config.AccountJasnaOverride{
			UploadMode: "rclone",
			DriveDest:  "gdrive:Jasna/node198",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeKey := nodes.FormatSSHNodeKey(node.ID)
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// 1. Auto-upload task using node defaults resolves node-level rclone destination in BuildSnapshot.
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:          "mt_up_auto",
		Title:       "run-auto",
		InputSource: "url",
		Spec: TaskSpec{
			Mode:       "run",
			Model:      "ltx-undistilled",
			AutoUpload: true,
			UploadMode: "",
		},
		Dispatch:     DispatchPolicy{Mode: DispatchModePinned, TargetNode: nodeKey},
		State:        StatePending,
		AssignedNode: nodeKey,
		CreatedAt:    nowISO,
		UpdatedAt:    nowISO,
	}})

	// 2. Trial task & disabled upload task always report none / empty dest.
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:          "mt_up_trial",
		Title:       "trial-task",
		InputSource: "url",
		Spec: TaskSpec{
			Mode:       "trial",
			Model:      "ltx-undistilled",
			AutoUpload: true,
			UploadMode: "rclone",
			DriveDest:  "gdrive:ignored",
		},
		Dispatch:     DispatchPolicy{Mode: DispatchModePinned, TargetNode: nodeKey},
		State:        StatePending,
		AssignedNode: nodeKey,
		CreatedAt:    nowISO,
		UpdatedAt:    nowISO,
	}, {
		ID:          "mt_up_disabled",
		Title:       "no-upload",
		InputSource: "url",
		Spec: TaskSpec{
			Mode:       "run",
			Model:      "ltx-undistilled",
			AutoUpload: false,
		},
		Dispatch:     DispatchPolicy{Mode: DispatchModePinned, TargetNode: nodeKey},
		State:        StatePending,
		AssignedNode: nodeKey,
		CreatedAt:    nowISO,
		UpdatedAt:    nowISO,
	}})

	snap := mgr.scheduler.BuildSnapshot(context.Background())
	byID := map[string]ManagedTask{}
	for _, tk := range snap.Tasks {
		byID[tk.ID] = tk
	}
	if tk := byID["mt_up_auto"]; tk.EffectiveUploadMode != "rclone" || tk.EffectiveUploadDest != "gdrive:Jasna/node198" || tk.EffectiveUploadSuffix == nil || *tk.EffectiveUploadSuffix != ".bin" {
		gotSuf := "<nil>"
		if tk.EffectiveUploadSuffix != nil {
			gotSuf = *tk.EffectiveUploadSuffix
		}
		t.Fatalf("expected node upload target resolved, got mode=%q dest=%q suffix=%s", tk.EffectiveUploadMode, tk.EffectiveUploadDest, gotSuf)
	}
	if tk := byID["mt_up_trial"]; tk.EffectiveUploadMode != "none" || tk.EffectiveUploadDest != "" || tk.EffectiveUploadSuffix != nil {
		t.Fatalf("expected trial upload none/empty, got mode=%q dest=%q suffix=%v", tk.EffectiveUploadMode, tk.EffectiveUploadDest, tk.EffectiveUploadSuffix)
	}
	if tk := byID["mt_up_disabled"]; tk.EffectiveUploadMode != "none" || tk.EffectiveUploadDest != "" || tk.EffectiveUploadSuffix != nil {
		t.Fatalf("expected disabled upload none/empty, got mode=%q dest=%q suffix=%v", tk.EffectiveUploadMode, tk.EffectiveUploadDest, tk.EffectiveUploadSuffix)
	}

	// 3. Running task receives live updated upload path from SyncNodeOverview.
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:           "mt_up_live",
		Title:        "live-task",
		InputSource:  "url",
		Spec:         TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: true},
		Dispatch:     DispatchPolicy{Mode: DispatchModeAuto},
		State:        StateRunning,
		AssignedNode: nodeKey,
		RemoteTaskID: "jasna_live_1",
		Stage:        "processing",
		CreatedAt:    nowISO,
		UpdatedAt:    nowISO,
	}})

	ov := &DeviceOverview{
		Session:       nodeKey,
		MaxConcurrent: 1,
		GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
		Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerReady: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
		Tasks: []TaskStatus{{
			ID:           "jasna_live_1",
			PoolTaskID:   "mt_up_live",
			Mode:         "run",
			Stage:        "processing",
			TmuxAlive:    true,
			AutoUpload:   true,
			UploadMode:   "local_dir",
			UploadSuffix: ".zip",
			LocalCopyDir: "/mnt/archive/exports",
			StartedAt:    nowISO,
			UpdatedAt:    nowISO,
		}},
	}
	mgr.scheduler.SyncNodeOverview(nodeKey, ov)

	liveGot, ok := mgr.GetManagedTask("mt_up_live")
	if !ok {
		t.Fatal("missing mt_up_live")
	}
	if liveGot.EffectiveUploadMode != "local_dir" || liveGot.EffectiveUploadDest != "/mnt/archive/exports" ||
		liveGot.EffectiveUploadSuffix == nil || *liveGot.EffectiveUploadSuffix != ".zip" {
		t.Fatalf("expected live upload path synced to ManagedTask, got mode=%q dest=%q suffix=%v",
			liveGot.EffectiveUploadMode, liveGot.EffectiveUploadDest, liveGot.EffectiveUploadSuffix)
	}

	ov.Tasks[0].UploadSuffix = ""
	mgr.scheduler.SyncNodeOverview(nodeKey, ov)
	liveGot2, ok := mgr.GetManagedTask("mt_up_live")
	if !ok || liveGot2.EffectiveUploadSuffix == nil || *liveGot2.EffectiveUploadSuffix != "" {
		t.Fatalf("expected live empty upload suffix synced to ManagedTask, got %v", liveGot2.EffectiveUploadSuffix)
	}
}

func TestManagedTaskQueuedDynamicUploadEnrichmentAndEdit(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.Update(func(c *config.AppConfig) {
		c.Jasna.AutoUpload = false
		c.Jasna.UploadMode = "none"
	})

	reg := nodes.NewRegistry(store, nil)
	defer reg.Shutdown()
	runner := &spyRunner{}
	mgr := NewManager(runner, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "Upload Host",
		Enabled: true,
		Host:    "10.0.0.198",
		JasnaOverride: &config.AccountJasnaOverride{
			UploadMode: "rclone",
			DriveDest:  "gdrive:Jasna/node198",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeKey := nodes.FormatSSHNodeKey(node.ID)
	nowISO := time.Now().UTC().Format(time.RFC3339)

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:          "mt_q_pool",
			Title:       "queued-pool",
			InputSource: "url",
			Spec: TaskSpec{
				Mode:       "run",
				Model:      "ltx-undistilled",
				AutoUpload: true,
				UploadMode: "",
			},
			Dispatch:  DispatchPolicy{Mode: DispatchModePool, CandidateNodes: []string{nodeKey}},
			State:     StatePending,
			CreatedAt: nowISO,
			UpdatedAt: nowISO,
		},
		{
			ID:          "mt_q_auto",
			Title:       "queued-auto",
			InputSource: "url",
			Spec: TaskSpec{
				Mode:       "run",
				Model:      "ltx-undistilled",
				AutoUpload: true,
				UploadMode: "",
			},
			Dispatch:  DispatchPolicy{Mode: DispatchModeAuto},
			State:     StatePending,
			CreatedAt: nowISO,
			UpdatedAt: nowISO,
		},
		{
			ID:          "mt_q_pinned",
			Title:       "queued-pinned",
			InputSource: "url",
			Spec: TaskSpec{
				Mode:       "run",
				Model:      "ltx-undistilled",
				AutoUpload: true,
				UploadMode: "",
			},
			Dispatch:  DispatchPolicy{Mode: DispatchModePinned, TargetNode: nodeKey},
			State:     StatePending,
			CreatedAt: nowISO,
			UpdatedAt: nowISO,
		},
	})

	snap := mgr.scheduler.BuildSnapshot(context.Background())
	byID := map[string]ManagedTask{}
	for _, tk := range snap.Tasks {
		byID[tk.ID] = tk
	}
	for _, id := range []string{"mt_q_pool", "mt_q_auto"} {
		tk := byID[id]
		if tk.EffectiveUploadMode != "" || tk.EffectiveUploadDest != "" {
			t.Fatalf("%s expected dynamic empty effective upload mode/dest, got mode=%q dest=%q", id, tk.EffectiveUploadMode, tk.EffectiveUploadDest)
		}
		got, ok := mgr.GetManagedTask(id)
		if !ok || got.EffectiveUploadMode != "" || got.EffectiveUploadDest != "" {
			t.Fatalf("%s GetManagedTask expected dynamic empty effective upload mode/dest, got mode=%q dest=%q", id, got.EffectiveUploadMode, got.EffectiveUploadDest)
		}
	}
	if tk := byID["mt_q_pinned"]; tk.EffectiveUploadMode != "rclone" || tk.EffectiveUploadDest != "gdrive:Jasna/node198" {
		t.Fatalf("mt_q_pinned expected node-resolved rclone target, got mode=%q dest=%q", tk.EffectiveUploadMode, tk.EffectiveUploadDest)
	}

	// Edit queued pool task: disable -> enable auto_upload with dynamic upload_mode ""
	disabled := byID["mt_q_pool"].Spec
	disabled.AutoUpload = false
	disabled.UploadMode = "none"
	upd1, err := mgr.UpdateManagedTask(context.Background(), "mt_q_pool", UpdateManagedTaskRequest{
		Spec: &disabled,
	})
	if err != nil {
		t.Fatalf("UpdateTask disable failed: %v", err)
	}
	if upd1.EffectiveUploadMode != "none" || upd1.EffectiveUploadDest != "" {
		t.Fatalf("expected EffectiveUploadMode=none after disabling upload, got mode=%q dest=%q", upd1.EffectiveUploadMode, upd1.EffectiveUploadDest)
	}

	enabled := upd1.Spec
	enabled.AutoUpload = true
	enabled.UploadMode = ""
	upd2, err := mgr.UpdateManagedTask(context.Background(), "mt_q_pool", UpdateManagedTaskRequest{
		Spec: &enabled,
	})
	if err != nil {
		t.Fatalf("UpdateTask re-enable failed: %v", err)
	}
	if upd2.EffectiveUploadMode != "" || upd2.EffectiveUploadDest != "" {
		t.Fatalf("expected EffectiveUploadMode=\"\" after re-enabling pool upload, got mode=%q dest=%q", upd2.EffectiveUploadMode, upd2.EffectiveUploadDest)
	}

	// Switching queued pinned task to pool must clear stale resolved node upload target
	poolDispatch := DispatchPolicy{Mode: DispatchModePool, CandidateNodes: []string{nodeKey}}
	upd3, err := mgr.UpdateManagedTask(context.Background(), "mt_q_pinned", UpdateManagedTaskRequest{
		Dispatch: &poolDispatch,
	})
	if err != nil {
		t.Fatalf("UpdateTask pinned->pool failed: %v", err)
	}
	if upd3.EffectiveUploadMode != "" || upd3.EffectiveUploadDest != "" {
		t.Fatalf("expected stale pinned upload target cleared on switch to pool, got mode=%q dest=%q", upd3.EffectiveUploadMode, upd3.EffectiveUploadDest)
	}

	// resetManagedTaskForRequeue must also clear effective upload metadata
	stale := ManagedTask{
		State:                 StateRunning,
		EffectiveUploadMode:   "rclone",
		EffectiveUploadDest:   "gdrive:Jasna/old",
		EffectiveUploadSuffix: func() *string { s := ".bin"; return &s }(),
	}
	resetManagedTaskForRequeue(&stale, nowISO, "requeue")
	if stale.EffectiveUploadMode != "" || stale.EffectiveUploadDest != "" || stale.EffectiveUploadSuffix != nil {
		t.Fatalf("expected resetManagedTaskForRequeue to clear effective upload fields, got mode=%q dest=%q suf=%v",
			stale.EffectiveUploadMode, stale.EffectiveUploadDest, stale.EffectiveUploadSuffix)
	}
}

type multiAcctColabRunner struct {
	mu          sync.Mutex
	failAccB    bool
	hideAccBSess bool
}

func (r *multiAcctColabRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *multiAcctColabRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *multiAcctColabRunner) Run(_ context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) == 0 {
		return colab.RunResult{}, nil
	}
	r.mu.Lock()
	failB := r.failAccB
	hideB := r.hideAccBSess
	r.mu.Unlock()

	if args[0] == "sessions" {
		if opts.AccountID == "acc_b" {
			if failB {
				return colab.RunResult{}, errors.New("network timeout fetching colab sessions")
			}
			if hideB {
				return colab.RunResult{Stdout: ""}, nil
			}
			return colab.RunResult{Stdout: "[gpu-568] m-s-568 | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
		}
		return colab.RunResult{Stdout: "[idle-a] m-s-idlea | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
	}
	if args[0] == "status" {
		if opts.AccountID == "acc_b" {
			if failB {
				return colab.RunResult{}, errors.New("network timeout fetching colab status")
			}
			if hideB {
				return colab.RunResult{Stdout: ""}, nil
			}
			return colab.RunResult{Stdout: "[gpu-568] m-s-568 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		}
		return colab.RunResult{Stdout: "[idle-a] m-s-idlea | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return colab.RunResult{}, nil
}
func (r *multiAcctColabRunner) RunStream(ctx context.Context, opts colab.RunOptions, _ colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestSchedulerDoesNotRequeueColabTasksOnTransientAccountNetworkError(t *testing.T) {
	tmp := t.TempDir()
	sessDef := filepath.Join(tmp, "def-sessions.json")
	if err := os.WriteFile(sessDef, []byte(`{"idle-a":{"name":"idle-a","endpoint":"m-s-idlea"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessDef,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	accB, err := store.AddAccount(config.AccountProfile{
		ID:              "acc_b",
		Name:            "王总",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: filepath.Join(tmp, "acc_b_creds.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sessB := store.ResolveAccountSessionFilePath(accB.ID)
	if err := os.MkdirAll(filepath.Dir(sessB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessB, []byte(`{"gpu-568":{"name":"gpu-568","endpoint":"m-s-568"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &multiAcctColabRunner{failAccB: true}
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	// Pre-ready idle node idle-a on default account so any false requeue would immediately get reassigned there.
	mgr.mu.Lock()
	mgr.overviewCache["idle-a"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "idle-a",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 23034}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 120},
		},
	}
	mgr.mu.Unlock()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_acc_b_run",
		Title:            "sdam-8303.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/sdam-8303.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
		State:            StateRunning,
		QueueOrder:       1,
		AssignedNode:     "acc_b::gpu-568",
		AssignedNodeName: "gpu-568",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_b1",
		Stage:            "encoding",
		TmuxAlive:        true,
		StartedAt:        nowISO,
		Attempts: []TaskAttempt{{
			Attempt:      1,
			NodeKey:      "acc_b::gpu-568",
			NodeName:     "gpu-568",
			Provider:     "colab",
			RemoteTaskID: "jasna_g1",
			StartedAt:    nowISO,
			Status:       "running",
		}},
		CreatedAt: nowISO,
		UpdatedAt: nowISO,
	}})

	// 1. Cold partial failure: default account succeeds while acc_b fails -> acc_b::gpu-568 MUST stay running!
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("partial refresh failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		mgr.scheduler.runDispatchCycle()
	}
	got, _ := mgr.GetManagedTask("mt_acc_b_run")
	if got.State != StateRunning || got.AssignedNode != "acc_b::gpu-568" {
		t.Fatalf("expected mt_acc_b_run to remain bound to acc_b::gpu-568 on cold account network error, got state=%s node=%q wait=%q", got.State, got.AssignedNode, got.WaitReason)
	}

	// 2. Warm account, then transient failure sets SessionError -> pollOnlineSessions & scheduler must both keep task bound.
	runner.mu.Lock()
	runner.failAccB = false
	runner.mu.Unlock()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("warm acc_b refresh failed: %v", err)
	}

	runner.mu.Lock()
	runner.failAccB = true
	runner.mu.Unlock()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("warm partial failure refresh failed: %v", err)
	}
	mgr.pollOnlineSessions()
	for i := 0; i < 4; i++ {
		mgr.scheduler.runDispatchCycle()
	}
	got2, _ := mgr.GetManagedTask("mt_acc_b_run")
	if got2.State != StateRunning || got2.AssignedNode != "acc_b::gpu-568" {
		t.Fatalf("expected mt_acc_b_run to remain bound when acc_b has SessionError, got state=%s node=%q", got2.State, got2.AssignedNode)
	}
}

func TestSchedulerColabTransientMissingWithLocalSessionRespectsGraceWindow(t *testing.T) {
	tmp := t.TempDir()
	sessDef := filepath.Join(tmp, "def-sessions.json")
	if err := os.WriteFile(sessDef, []byte(`{"idle-a":{"name":"idle-a","endpoint":"m-s-idlea"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessDef,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	accB, err := store.AddAccount(config.AccountProfile{
		ID:              "acc_b",
		Name:            "王总",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: filepath.Join(tmp, "acc_b_creds.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sessB := store.ResolveAccountSessionFilePath(accB.ID)
	if err := os.MkdirAll(filepath.Dir(sessB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessB, []byte(`{"gpu-568":{"name":"gpu-568","endpoint":"m-s-568"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &multiAcctColabRunner{}
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("initial warm failed: %v", err)
	}
	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	now := time.Now()
	mgr.scheduler.nowFn = func() time.Time { return now }

	mgr.mu.Lock()
	mgr.overviewCache["idle-a"] = overviewCacheEntry{
		fetchedAt: now,
		data: &DeviceOverview{
			Session:       "idle-a",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 23034}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 120},
		},
	}
	mgr.mu.Unlock()

	nowISO := now.UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:               "mt_grace_run",
		Title:            "AP-315.mp4",
		InputSource:      "url",
		InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/AP-315.mp4"},
		Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
		Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
		State:            StateRunning,
		QueueOrder:       1,
		AssignedNode:     "acc_b::gpu-568",
		AssignedNodeName: "gpu-568",
		AssignedProvider: "colab",
		RemoteTaskID:     "jasna_g1",
		Stage:            "encoding",
		TmuxAlive:        true,
		StartedAt:        nowISO,
		Attempts: []TaskAttempt{{
			Attempt:      1,
			NodeKey:      "acc_b::gpu-568",
			NodeName:     "gpu-568",
			Provider:     "colab",
			RemoteTaskID: "jasna_g1",
			StartedAt:    nowISO,
			Status:       "running",
		}},
		CreatedAt: nowISO,
		UpdatedAt: nowISO,
	}})

	// Simulate Colab server temporarily omitting gpu-568 while sessions.json still has it.
	runner.mu.Lock()
	runner.hideAccBSess = true
	runner.mu.Unlock()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("refresh hiding gpu-568 failed: %v", err)
	}

	// Within grace window (even after 3 cycles within 30s), task MUST stay bound.
	for i := 0; i < 3; i++ {
		now = now.Add(10 * time.Second)
		mgr.scheduler.runDispatchCycle()
	}
	mid, _ := mgr.GetManagedTask("mt_grace_run")
	if mid.State != StateRunning || mid.AssignedNode != "acc_b::gpu-568" {
		t.Fatalf("expected task to stay bound during transient missing grace window, got state=%s node=%q", mid.State, mid.AssignedNode)
	}

	// If gpu-568 reappears before grace expires, streak resets cleanly.
	runner.mu.Lock()
	runner.hideAccBSess = false
	runner.mu.Unlock()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("refresh restoring gpu-568 failed: %v", err)
	}
	now = now.Add(10 * time.Second)
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.mu.Lock()
	streakAfterRecover := mgr.scheduler.nodeOfflineStreak[canonicalSessionKey("acc_b::gpu-568")]
	mgr.scheduler.mu.Unlock()
	if streakAfterRecover != 0 {
		t.Fatalf("expected missing streak to reset when node reappeared, got %d", streakAfterRecover)
	}

	// Sustained disappearance past both streak (>=3) and grace (>=90s) confirms removal and requeues.
	runner.mu.Lock()
	runner.hideAccBSess = true
	runner.mu.Unlock()
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("refresh hiding gpu-568 again failed: %v", err)
	}
	mgr.scheduler.runDispatchCycle() // streak=1
	now = now.Add(50 * time.Second)
	mgr.scheduler.runDispatchCycle() // streak=2, elapsed=50s
	stillBound, _ := mgr.GetManagedTask("mt_grace_run")
	if stillBound.State != StateRunning {
		t.Fatalf("expected task still bound before grace window expires, got %s", stillBound.State)
	}
	now = now.Add(50 * time.Second)
	mgr.scheduler.runDispatchCycle() // streak=3, elapsed=100s >= 90s -> confirmed, requeued, and re-dispatched to idle-a!
	mgr.scheduler.wg.Wait()
	afterConfirmed, _ := mgr.GetManagedTask("mt_grace_run")
	if len(afterConfirmed.Attempts) == 0 || afterConfirmed.Attempts[0].NodeKey != "acc_b::gpu-568" || afterConfirmed.Attempts[0].Status != "failed" {
		t.Fatalf("expected original acc_b::gpu-568 attempt marked failed after sustained disappearance, got %+v", afterConfirmed.Attempts)
	}
	if afterConfirmed.AssignedNode != "idle-a" {
		t.Fatalf("expected task to be reassigned to idle-a only after sustained streak>=3 and grace>=90s, got state=%s node=%q", afterConfirmed.State, afterConfirmed.AssignedNode)
	}
}

func TestHandleNodeOfflineRequeuesTasksToEndOfQueue(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	now := time.Now().UTC()
	t1ISO := now.Add(-4 * time.Minute).Format(time.RFC3339)
	t2ISO := now.Add(-3 * time.Minute).Format(time.RFC3339)
	t3ISO := now.Add(-2 * time.Minute).Format(time.RFC3339)
	t4ISO := now.Add(-1 * time.Minute).Format(time.RFC3339)

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_req_first",
			Title:            "first-running.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/1.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
			State:            StateRunning,
			Priority:         10, // previously elevated by DispatchNow -> must reset to 0 on requeue
			QueueOrder:       1,
			AssignedNode:     "gpu-removed",
			AssignedNodeName: "gpu-removed",
			AssignedProvider: "colab",
			RemoteTaskID:     "jasna_r1",
			Stage:            "encoding",
			StartedAt:        t1ISO,
			CreatedAt:        t1ISO,
			UpdatedAt:        t1ISO,
		},
		{
			ID:               "mt_req_second",
			Title:            "second-running.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/2.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
			State:            StateRunning,
			QueueOrder:       2,
			AssignedNode:     "gpu-removed",
			AssignedNodeName: "gpu-removed",
			AssignedProvider: "colab",
			RemoteTaskID:     "jasna_r2",
			Stage:            "scanning",
			StartedAt:        t2ISO,
			CreatedAt:        t2ISO,
			UpdatedAt:        t2ISO,
		},
		{
			ID:          "mt_wait_3",
			Title:       "wait-3.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/3.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
			State:       StatePending,
			QueueOrder:  3,
			QueuedAt:    t3ISO,
			CreatedAt:   t3ISO,
			UpdatedAt:   t3ISO,
		},
		{
			ID:          "mt_wait_4",
			Title:       "wait-4.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/4.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 2},
			State:       StatePending,
			QueueOrder:  4,
			QueuedAt:    t4ISO,
			CreatedAt:   t4ISO,
			UpdatedAt:   t4ISO,
		},
	})

	if !mgr.scheduler.handleNodeOffline("gpu-removed", true, true) {
		t.Fatal("expected handleNodeOffline to requeue tasks from gpu-removed")
	}

	ordered := mgr.poolStore.PendingTasksOrdered()
	if len(ordered) != 4 {
		t.Fatalf("expected 4 pending tasks, got %d", len(ordered))
	}
	wantOrder := []string{"mt_wait_3", "mt_wait_4", "mt_req_first", "mt_req_second"}
	for i, wantID := range wantOrder {
		if ordered[i].ID != wantID {
			t.Fatalf("expected pending queue position %d to be %s, got %+v", i, wantID, ordered)
		}
	}
	if ordered[2].Priority != 0 || ordered[2].QueueOrder != 5 || ordered[3].QueueOrder != 6 {
		t.Fatalf("expected requeued tasks at tail with Priority=0 and QueueOrder 5,6; got %+v", ordered)
	}
}

func TestEvaluateNodesBlocksColabBelowDeviceDispatchRemainingHours(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{
		"g4-low":{"name":"g4-low","endpoint":"m-s-g4low"},
		"l4-ok":{"name":"l4-ok","endpoint":"m-s-l4ok"},
		"l4-low":{"name":"l4-low","endpoint":"m-s-l4low"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now()
	if err := colab.AppendSessionCreatedEvent(tmp, "g4-low", "m-s-g4low", "GPU", "G4", "Standard", now.Add(-20*time.Hour-30*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}
	if err := colab.AppendSessionCreatedEvent(tmp, "l4-ok", "m-s-l4ok", "GPU", "L4", "Standard", now.Add(-22*time.Hour-30*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}
	if err := colab.AppendSessionCreatedEvent(tmp, "l4-low", "m-s-l4low", "GPU", "L4", "Standard", now.Add(-23*time.Hour-12*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Update(func(c *config.AppConfig) {
		c.ColabRuntimeHoursPro = 4
		c.ColabRuntimeHoursProPlus = 24
		c.SSHNodes = []config.SSHNodeConfig{
			{
				ID:      "ssh-g4",
				Name:    "SSH-Server",
				Host:    "10.0.0.8",
				User:    "root",
				Enabled: true,
			},
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(c *config.AppConfig) {
		c.ColabDispatchMinRemainingMinutesProPlus = map[string]int{
			"G4": 240,
			"L4": 60,
		}
		c.ColabDispatchMinRemainingMinutesPro = map[string]int{
			"L4": 20,
		}
	}); err != nil {
		t.Fatal(err)
	}
	accPro, err := store.AddAccount(config.AccountProfile{
		ID:              "acc_pro",
		Name:            "Pro Account",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: filepath.Join(tmp, "acc_pro_creds.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sessPro := store.ResolveAccountSessionFilePath(accPro.ID)
	if err := os.MkdirAll(filepath.Dir(sessPro), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessPro, []byte(`{
		"pro-g4-new":{"name":"pro-g4-new","endpoint":"m-s-pro-g4"},
		"pro-l4-low":{"name":"pro-l4-low","endpoint":"m-s-pro-l4"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := colab.AppendSessionCreatedEvent(filepath.Dir(sessPro), "pro-g4-new", "m-s-pro-g4", "GPU", "G4", "Standard", now.Add(-5*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}
	if err := colab.AppendSessionCreatedEvent(filepath.Dir(sessPro), "pro-l4-low", "m-s-pro-l4", "GPU", "L4", "Standard", now.Add(-3*time.Hour-45*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}

	colabRunner := &perAccountReclaimColabRunner{
		byAccount: map[string][2]string{
			config.DefaultSystemAccountID: {
				"[g4-low] m-s-g4low | Hardware: G4 | Shape: Standard | Variant: GPU\n" +
					"[l4-ok] m-s-l4ok | Hardware: L4 | Shape: Standard | Variant: GPU\n" +
					"[l4-low] m-s-l4low | Hardware: L4 | Shape: Standard | Variant: GPU\n",
				"[g4-low] m-s-g4low | Hardware: G4 | Shape: Standard | Variant: GPU | Status: IDLE\n" +
					"[l4-ok] m-s-l4ok | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n" +
					"[l4-low] m-s-l4low | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
			},
			"acc_pro": {
				"[pro-g4-new] m-s-pro-g4 | Hardware: G4 | Shape: Standard | Variant: GPU\n" +
					"[pro-l4-low] m-s-pro-l4 | Hardware: L4 | Shape: Standard | Variant: GPU\n",
				"[pro-g4-new] m-s-pro-g4 | Hardware: G4 | Shape: Standard | Variant: GPU | Status: IDLE\n" +
					"[pro-l4-low] m-s-pro-l4 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
			},
		},
	}
	colabSvc := colab.NewService(colabRunner, store)
	defer colabSvc.Shutdown()
	colabSvc.SetTierFetcher(func(_ context.Context, acc config.AccountProfile, _ bool) (colab.AccountTierInfo, bool, error) {
		tier := colab.SubscriptionTierProPlus
		if acc.ID == "acc_pro" {
			tier = colab.SubscriptionTierPro
		}
		return colab.AccountTierInfo{
			SubscriptionTier:       tier,
			SubscriptionTierSource: colab.TierSourcePublicAPI,
			EligibleGPUs:           []string{"G4", "L4", "T4"},
		}, false, nil
	})
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	for _, key := range []string{"g4-low", "l4-ok", "l4-low", "acc_pro::pro-g4-new", "acc_pro::pro-l4-low", "ssh::ssh-g4"} {
		mgr.overviewCache[key] = overviewCacheEntry{
			data: &DeviceOverview{
				Session: key,
				Env: EnvStatus{
					JasnaInstalled:   true,
					Activated:        true,
					RcloneInstalled:  true,
					RcloneConfigured: true,
					DiskFreeGB:       80,
				},
			},
			fetchedAt: now,
		}
	}
	mgr.mu.Unlock()

	cands := mgr.scheduler.EvaluateNodes(context.Background())
	byKey := make(map[string]NodeScheduleCandidate, len(cands))
	for _, c := range cands {
		byKey[c.NodeKey] = c
	}

	g4Cand := byKey["g4-low"]
	if !g4Cand.ColabDispatchBlocked || g4Cand.ColabDispatchMinMinutes != 240 || g4Cand.EligibleForRun || g4Cand.FreeSlots != 0 {
		t.Fatalf("expected g4-low (<240m) blocked from dispatch, got %+v", g4Cand)
	}
	if ok, _ := checkNodeEligibleForTask(g4Cand, ManagedTask{Spec: TaskSpec{Mode: "run", UploadMode: "none"}}, config.JasnaConfig{}); ok {
		t.Fatal("expected checkNodeEligibleForTask to reject blocked G4 candidate")
	}

	l4OK := byKey["l4-ok"]
	if l4OK.ColabDispatchBlocked || !l4OK.EligibleForRun || l4OK.FreeSlots == 0 {
		t.Fatalf("expected l4-ok (1.5h >= 60m) eligible for dispatch, got %+v", l4OK)
	}

	// Pro account's fresh G4 (3h55m remaining) must NOT be blocked by default account's 240m G4 threshold.
	proG4 := byKey["acc_pro::pro-g4-new"]
	if proG4.ColabDispatchBlocked || !proG4.EligibleForRun || proG4.FreeSlots == 0 || proG4.ColabDispatchMinMinutes != 0 {
		t.Fatalf("expected acc_pro fresh G4 (3h55m left) eligible when acc_pro has no G4 limit, got %+v", proG4)
	}
	// Pro account's L4 with 15m left (< 20m minute-level threshold) MUST be blocked.
	proL4Low := byKey["acc_pro::pro-l4-low"]
	if !proL4Low.ColabDispatchBlocked || proL4Low.ColabDispatchMinMinutes != 20 || proL4Low.EligibleForRun || proL4Low.FreeSlots != 0 {
		t.Fatalf("expected acc_pro L4 (15m < 20m) blocked from dispatch, got %+v", proL4Low)
	}

	l4Low := byKey["l4-low"]
	if !l4Low.ColabDispatchBlocked || l4Low.EligibleForRun || l4Low.FreeSlots != 0 {
		t.Fatalf("expected l4-low (0.8h < 1h) blocked from dispatch, got %+v", l4Low)
	}

	sshCand := byKey["ssh::ssh-g4"]
	if sshCand.ColabDispatchBlocked || !sshCand.EligibleForRun {
		t.Fatalf("expected SSH node unaffected by Colab dispatch thresholds, got %+v", sshCand)
	}

	// Busy Colab node with low remaining time must stay eligible_for_run (free_slots=0 -> 满负荷)
	// without triggering ColabDispatchBlocked or "剩余时间不足" reason, while still blocking extra dispatches.
	if err := os.WriteFile(sessFile, []byte(`{
		"g4-low":{"name":"g4-low","endpoint":"m-s-g4low"},
		"l4-ok":{"name":"l4-ok","endpoint":"m-s-l4ok"},
		"l4-low":{"name":"l4-low","endpoint":"m-s-l4low"},
		"l4-busy":{"name":"l4-busy","endpoint":"m-s-l4busy"},
		"l4-over":{"name":"l4-over","endpoint":"m-s-l4over"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := colab.AppendSessionCreatedEvent(tmp, "l4-busy", "m-s-l4busy", "GPU", "L4", "Standard", now.Add(-23*time.Hour-15*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}
	if err := colab.AppendSessionCreatedEvent(tmp, "l4-over", "m-s-l4over", "GPU", "L4", "Standard", now.Add(-23*time.Hour-20*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}
	colabRunner.setAccountSessions(config.DefaultSystemAccountID,
		"[g4-low] m-s-g4low | Hardware: G4 | Shape: Standard | Variant: GPU\n"+
			"[l4-ok] m-s-l4ok | Hardware: L4 | Shape: Standard | Variant: GPU\n"+
			"[l4-low] m-s-l4low | Hardware: L4 | Shape: Standard | Variant: GPU\n"+
			"[l4-busy] m-s-l4busy | Hardware: L4 | Shape: Standard | Variant: GPU\n"+
			"[l4-over] m-s-l4over | Hardware: L4 | Shape: Standard | Variant: GPU\n",
		"[g4-low] m-s-g4low | Hardware: G4 | Shape: Standard | Variant: GPU | Status: IDLE\n"+
			"[l4-ok] m-s-l4ok | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"+
			"[l4-low] m-s-l4low | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"+
			"[l4-busy] m-s-l4busy | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"+
			"[l4-over] m-s-l4over | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n",
	)
	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.overviewCache["l4-busy"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session:       "l4-busy",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", UtilPercent: 89, MemUsedMB: 2970, MemTotalMB: 23034}},
			Env: EnvStatus{
				JasnaInstalled:   true,
				Activated:        true,
				RcloneInstalled:  true,
				RcloneConfigured: true,
				DiskFreeGB:       80,
				ActiveSlots:      1,
			},
			Tasks: []TaskStatus{{
				ID:        "jasna_busy01",
				Mode:      "run",
				Stage:     "denoising",
				TmuxAlive: true,
				StartedAt: now.UTC().Format(time.RFC3339),
			}},
		},
		fetchedAt: now,
	}
	mgr.overviewCache["l4-over"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session:       "l4-over",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", UtilPercent: 95, MemUsedMB: 21000, MemTotalMB: 23034}},
			Env: EnvStatus{
				JasnaInstalled:   true,
				Activated:        true,
				RcloneInstalled:  true,
				RcloneConfigured: true,
				DiskFreeGB:       80,
			},
		},
		fetchedAt: now,
	}
	mgr.mu.Unlock()

	cands2 := mgr.scheduler.EvaluateNodes(context.Background())
	byKey2 := make(map[string]NodeScheduleCandidate, len(cands2))
	for _, c := range cands2 {
		byKey2[c.NodeKey] = c
	}

	l4Busy := byKey2["l4-busy"]
	if l4Busy.ColabDispatchBlocked || !l4Busy.EligibleForRun || l4Busy.FreeSlots != 0 || l4Busy.ActiveSlots != 1 || l4Busy.ColabDispatchMinHours != 1.0 {
		t.Fatalf("expected busy l4-busy to report 满负荷 state (eligible_for_run=true, free_slots=0, colab_dispatch_blocked=false), got %+v", l4Busy)
	}
	for _, r := range l4Busy.IneligibleReasons {
		if strings.Contains(r, "剩余时间不足") {
			t.Fatalf("expected busy l4-busy not to emit low-remaining-time reason, got %v", l4Busy.IneligibleReasons)
		}
	}
	if ok, _ := checkNodeEligibleForTaskWithForce(l4Busy, ManagedTask{Spec: TaskSpec{Mode: "run", UploadMode: "none"}}, config.JasnaConfig{}, true); ok {
		t.Fatal("expected checkNodeEligibleForTaskWithForce to still reject force-dispatching to low-remaining-time busy Colab node")
	}

	l4Over := byKey2["l4-over"]
	if l4Over.ColabDispatchBlocked || !l4Over.EligibleForRun || l4Over.FreeSlots != 0 {
		t.Fatalf("expected GPU-overloaded l4-over to report 满负荷 state rather than 暂停, got %+v", l4Over)
	}
}

type perAccountReclaimColabRunner struct {
	mu        sync.Mutex
	byAccount map[string][2]string
}

func (r *perAccountReclaimColabRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *perAccountReclaimColabRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *perAccountReclaimColabRunner) setAccountSessions(accountID, sessionsOut, statusOut string) {
	r.mu.Lock()
	if r.byAccount == nil {
		r.byAccount = make(map[string][2]string)
	}
	r.byAccount[accountID] = [2]string{sessionsOut, statusOut}
	r.mu.Unlock()
}
func (r *perAccountReclaimColabRunner) Run(_ context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) > 0 {
		accID := strings.TrimSpace(opts.AccountID)
		if accID == "" {
			accID = config.DefaultSystemAccountID
		}
		r.mu.Lock()
		pair := r.byAccount[accID]
		r.mu.Unlock()
		switch args[0] {
		case "sessions":
			return colab.RunResult{Stdout: pair[0]}, nil
		case "status":
			return colab.RunResult{Stdout: pair[1]}, nil
		}
	}
	return colab.RunResult{}, nil
}
func (r *perAccountReclaimColabRunner) RunStream(ctx context.Context, opts colab.RunOptions, _ colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestSchedulerFreesComputeSlotDuringUploadAndDispatchesNextTask(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"g4-up":{"name":"g4-up","endpoint":"ep-up"}}`), 0o600)
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{SessionConfigPath: sessionsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.MaxConcurrent = 1
		c.Jasna.AutoUpload = false
	}); err != nil {
		t.Fatal(err)
	}

	var dispatchedTitles []string
	var mu sync.Mutex
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-submit") {
				mu.Lock()
				dispatchedTitles = append(dispatchedTitles, script)
				mu.Unlock()
				return colab.RunResult{
					Stdout: submitSentinel + `{"id":"jasna_next001","stage":"queued","model":"ltx-undistilled"}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.mu.Lock()
	mgr.workerReady["g4-up"] = workerbin.SHA256()
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_up_a",
			Title:            "video-a.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/a.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: true, UploadMode: "local_dir"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto},
			State:            StateRunning,
			AssignedNode:     "g4-up",
			AssignedNodeName: "g4-up",
			RemoteTaskID:     "jasna_up0001",
			Stage:            "uploading",
			TmuxAlive:        true,
			StartedAt:        nowISO,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
		{
			ID:          "mt_next_b",
			Title:       "video-b.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/b.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: false, UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
			State:       StatePending,
			CreatedAt:   nowISO,
			UpdatedAt:   nowISO,
		},
	})

	uploadOv := &DeviceOverview{
		Session:       "g4-up",
		MaxConcurrent: 1,
		GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA RTX PRO 6000", MemTotalMB: 24576}},
		Env: EnvStatus{
			JasnaInstalled: true,
			Activated:      true,
			WorkerReady:    true,
			WorkerVersion:  "2.6.9",
			DiskFreeGB:     100,
			ActiveSlots:    0,
		},
		Tasks: []TaskStatus{{
			ID:         "jasna_up0001",
			PoolTaskID: "mt_up_a",
			Mode:       "run",
			Stage:      "uploading",
			TmuxAlive:  true,
			StartedAt:  nowISO,
			UpdatedAt:  nowISO,
		}},
	}
	recomputeOverviewTaskStats(uploadOv, 1)

	mgr.mu.Lock()
	mgr.overviewCache["g4-up"] = overviewCacheEntry{fetchedAt: time.Now(), data: uploadOv}
	mgr.mu.Unlock()

	cands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(cands) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(cands))
	}
	c := cands[0]
	if c.ActiveSlots != 0 || c.FreeSlots != 1 || c.RunningTaskCount != 0 || len(c.BusyGPUs) != 0 || !c.EligibleForRun {
		t.Fatalf("expected upload-only task to free compute slot, got %+v", c)
	}

	mgr.scheduler.runDispatchCycle()
	var nextTask ManagedTask
	var ok bool
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		nextTask, ok = mgr.GetManagedTask("mt_next_b")
		if ok && nextTask.State == StateRunning && nextTask.RemoteTaskID == "jasna_next001" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ok {
		t.Fatal("missing mt_next_b")
	}
	if nextTask.State != StateRunning || nextTask.AssignedNode != "g4-up" || nextTask.RemoteTaskID != "jasna_next001" {
		t.Fatalf("expected mt_next_b dispatched to g4-up while mt_up_a uploads, got state=%s node=%q remote=%q",
			nextTask.State, nextTask.AssignedNode, nextTask.RemoteTaskID)
	}
	mu.Lock()
	dispatchCnt := len(dispatchedTitles)
	mu.Unlock()
	if dispatchCnt != 1 {
		t.Fatalf("expected 1 task-submit call, got %d", dispatchCnt)
	}

	// Backward compatibility: an old worker still holding slot-1.lock (Env.ActiveSlots == 1) must still block auto-dispatch.
	_, _ = mgr.poolStore.Update("mt_next_b", func(mt *ManagedTask) error {
		mt.State = StateSucceeded
		return nil
	})
	oldOv := *uploadOv
	oldOv.Env.WorkerVersion = "2.6.8"
	oldOv.Env.ActiveSlots = 1
	mgr.mu.Lock()
	mgr.overviewCache["g4-up"] = overviewCacheEntry{fetchedAt: time.Now(), data: &oldOv}
	mgr.mu.Unlock()
	oldCands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(oldCands) != 1 || oldCands[0].ActiveSlots != 1 || oldCands[0].FreeSlots != 0 {
		t.Fatalf("expected Env.ActiveSlots=1 from older worker to keep slot occupied, got %+v", oldCands)
	}
}

func TestPollOnlineSessionsDoesNotDeadlockWithColabActivityProvider(t *testing.T) {
	tmp := t.TempDir()
	sessDef := filepath.Join(tmp, "def-sessions.json")
	if err := os.WriteFile(sessDef, []byte(`{"idle-a":{"name":"idle-a","endpoint":"m-s-idlea"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessDef,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &multiAcctColabRunner{failAccB: false}
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()
	reg := nodes.NewRegistry(store, colabSvc)
	defer reg.Shutdown()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	// Wire production-like bidirectional activity hook: colab.Service -> jasna.Manager.SessionActivity.
	colabSvc.SetActivityProvider(func(sessionKey string) (bool, string) {
		return mgr.SessionActivity(sessionKey)
	})

	if _, err := colabSvc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("warm ListSessionsWithOptions failed: %v", err)
	}

	// Seed cached state for idle-a, then remove it from sessions.json so pollOnlineSessions
	// enters shouldSkipVanishedColab -> nodeReg.CanTrustColabRemovalForNode -> colabSvc.
	mgr.mu.Lock()
	mgr.overviewCache["idle-a"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data:      &DeviceOverview{Session: "idle-a"},
	}
	mgr.lastActivity["idle-a"] = SessionActivitySummary{}
	mgr.mu.Unlock()

	if err := os.WriteFile(sessDef, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		mgr.pollOnlineSessions()
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("pollOnlineSessions deadlocked when colabSvc activityProvider calls mgr.SessionActivity")
	}

	if cached := mgr.cachedOverviewClone("idle-a"); cached != nil {
		t.Fatalf("expected vanished session overviewCache to be purged, got %+v", cached)
	}
}

func TestSchedulerManualNodeDispatchDisableAndReenable(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"g4-ctrl":{"name":"g4-ctrl","endpoint":"ep-ctrl"}}`), 0o600)
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{SessionConfigPath: sessionsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.MaxConcurrent = 2
		c.Jasna.AutoUpload = false
	}); err != nil {
		t.Fatal(err)
	}

	var dispatchedCount int
	var mu sync.Mutex
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-submit") {
				mu.Lock()
				dispatchedCount++
				idx := dispatchedCount
				mu.Unlock()
				return colab.RunResult{
					Stdout: fmt.Sprintf(`%s{"id":"jasna_ctrl%03d","stage":"queued","model":"ltx-undistilled"}`+"\n", submitSentinel, idx),
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.mu.Lock()
	mgr.workerReady["g4-ctrl"] = workerbin.SHA256()
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	mgr.poolStore.AddBatch([]ManagedTask{{
		ID:          "mt_ctrl_01",
		Title:       "ctrl-clip.mp4",
		InputSource: "url",
		InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/ctrl.mp4"},
		Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: false, UploadMode: "none"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
		State:       StatePending,
		CreatedAt:   nowISO,
		UpdatedAt:   nowISO,
	}})

	ov := &DeviceOverview{
		Session:       "g4-ctrl",
		MaxConcurrent: 2,
		GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 24576}},
		Env: EnvStatus{
			JasnaInstalled: true,
			Activated:      true,
			WorkerReady:    true,
			WorkerVersion:  "2.6.9",
			DiskFreeGB:     100,
			ActiveSlots:    0,
		},
	}
	mgr.mu.Lock()
	mgr.overviewCache["g4-ctrl"] = overviewCacheEntry{fetchedAt: time.Now(), data: ov}
	mgr.mu.Unlock()

	// Disable node dispatch -> must mark unavailable and block both auto & manual dispatch
	cand, snap, err := mgr.SetNodeDispatchDisabled(context.Background(), "g4-ctrl", true)
	if err != nil {
		t.Fatalf("SetNodeDispatchDisabled(true) failed: %v", err)
	}
	if !cand.DispatchDisabled || cand.EligibleForRun || cand.EligibleForTrial || cand.FreeSlots != 0 || cand.Score != -1 {
		t.Fatalf("expected disabled candidate to block run/trial and reset slots/score, got %+v", cand)
	}
	if len(cand.IneligibleReasons) == 0 || !strings.Contains(cand.IneligibleReasons[0], "已手动停用") {
		t.Fatalf("expected manual disable reason, got %v", cand.IneligibleReasons)
	}
	if snap.Summary.ReadyNodes != 0 || snap.Summary.FreeSlots != 0 {
		t.Fatalf("expected snapshot summary ready_nodes=0 free_slots=0, got %+v", snap.Summary)
	}

	mgr.scheduler.runDispatchCycle()
	mt, _ := mgr.GetManagedTask("mt_ctrl_01")
	if mt.State != StatePending {
		t.Fatalf("expected task to stay pending while node disabled, got state=%s reason=%q", mt.State, mt.WaitReason)
	}
	if !strings.Contains(mt.WaitReason, "已手动停用") {
		t.Fatalf("expected wait_reason to mention manual disable, got %q", mt.WaitReason)
	}

	if _, err := mgr.DispatchNowManagedTask(context.Background(), "mt_ctrl_01", DispatchNowRequest{TargetNode: "g4-ctrl"}); err == nil || !strings.Contains(err.Error(), "已手动停用") {
		t.Fatalf("expected manual DispatchNow to fail on disabled node, got %v", err)
	}

	mu.Lock()
	cntBeforeEnable := dispatchedCount
	mu.Unlock()
	if cntBeforeEnable != 0 {
		t.Fatalf("expected 0 dispatches while node disabled, got %d", cntBeforeEnable)
	}

	// Re-enable node dispatch -> node becomes eligible again and can receive dispatch
	candEnabled, _, err := mgr.SetNodeDispatchDisabled(context.Background(), "g4-ctrl", false)
	if err != nil {
		t.Fatalf("SetNodeDispatchDisabled(false) failed: %v", err)
	}
	if candEnabled.DispatchDisabled || !candEnabled.EligibleForRun || !candEnabled.EligibleForTrial || candEnabled.FreeSlots != 1 || candEnabled.AutoDispatchLimit != 1 {
		t.Fatalf("expected re-enabled candidate ready with 1 free slot, got %+v", candEnabled)
	}

	mgr.scheduler.runDispatchCycle()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mt, _ = mgr.GetManagedTask("mt_ctrl_01")
		if mt.State == StateRunning && mt.AssignedNode == "g4-ctrl" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if mt.State != StateRunning || mt.AssignedNode != "g4-ctrl" {
		t.Fatalf("expected mt_ctrl_01 dispatched to g4-ctrl after re-enable, got state=%s node=%q", mt.State, mt.AssignedNode)
	}
}

func TestUpscaleNoneOmitsHeightAndPreservesDefaults(t *testing.T) {
	// 1. taskExecutionSpecChanged ignores height differences when upscale is disabled
	if taskExecutionSpecChanged(
		TaskSpec{Mode: "run", Model: "ltx-undistilled", OutputFormat: "mp4", Codec: "hevc", CQ: 20, Upscale: "none", UpscaleHeight: 1080},
		TaskSpec{Mode: "run", Model: "ltx-undistilled", OutputFormat: "mp4", Codec: "hevc", CQ: 20, Upscale: "none", UpscaleHeight: 0},
	) {
		t.Fatalf("expected taskExecutionSpecChanged to return false for none+1080 vs none+0")
	}
	if !taskExecutionSpecChanged(
		TaskSpec{Mode: "run", Model: "ltx-undistilled", OutputFormat: "mp4", Codec: "hevc", CQ: 20, Upscale: "span", UpscaleHeight: 1080},
		TaskSpec{Mode: "run", Model: "ltx-undistilled", OutputFormat: "mp4", Codec: "hevc", CQ: 20, Upscale: "span", UpscaleHeight: 1440},
	) {
		t.Fatalf("expected taskExecutionSpecChanged to return true when enabled upscale height changes")
	}
	if !taskExecutionSpecChanged(
		TaskSpec{Mode: "run", Model: "ltx-undistilled", OutputFormat: "mp4", Codec: "hevc", CQ: 20, Upscale: "none", UpscaleHeight: 0},
		TaskSpec{Mode: "run", Model: "ltx-undistilled", OutputFormat: "mp4", Codec: "hevc", CQ: 20, Upscale: "span", UpscaleHeight: 1080},
	) {
		t.Fatalf("expected taskExecutionSpecChanged to return true when upscale mode changes")
	}

	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.Upscale = "span"
		c.Jasna.UpscaleHeight = 1440
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	// 2. Publish with upscale=none & upscale_height=1080 stores UpscaleHeight=0 and keeps c.Jasna.UpscaleHeight=1440
	pubNone, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource:   "url",
		URLs:          []string{"https://example.com/720p.mp4"},
		Mode:          "run",
		Model:         "ltx-undistilled",
		Upscale:       "none",
		UpscaleHeight: 1080,
		Dispatch:      DispatchPolicy{Mode: DispatchModeAuto},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks(none) failed: %v", err)
	}
	if pubNone == nil || len(pubNone.Tasks) != 1 || pubNone.Tasks[0].Spec.Upscale != "none" || pubNone.Tasks[0].Spec.UpscaleHeight != 0 {
		t.Fatalf("expected upscale=none and upscale_height=0, got %+v", pubNone)
	}
	if cfg := store.Get().Jasna; cfg.Upscale != "none" || cfg.UpscaleHeight != 1440 {
		t.Fatalf("expected Jasna config Upscale=none and preserved UpscaleHeight=1440, got %+v", cfg)
	}

	// 3. Publish with upscale=span & upscale_height=1440 stores UpscaleHeight=1440
	pubSpan, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource:   "url",
		URLs:          []string{"https://example.com/480p.mp4"},
		Mode:          "run",
		Model:         "ltx-undistilled",
		Upscale:       "span",
		UpscaleHeight: 1440,
		Dispatch:      DispatchPolicy{Mode: DispatchModeAuto},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks(span) failed: %v", err)
	}
	if pubSpan == nil || len(pubSpan.Tasks) != 1 || pubSpan.Tasks[0].Spec.Upscale != "span" || pubSpan.Tasks[0].Spec.UpscaleHeight != 1440 {
		t.Fatalf("expected upscale=span and upscale_height=1440, got %+v", pubSpan)
	}

	// 4. UpdateTask switching back to upscale=none clears UpscaleHeight to 0
	updatedSpec := pubSpan.Tasks[0].Spec
	updatedSpec.Upscale = "none"
	updatedSpec.UpscaleHeight = 1440
	updated, err := mgr.UpdateManagedTask(context.Background(), pubSpan.Tasks[0].ID, UpdateManagedTaskRequest{Spec: &updatedSpec})
	if err != nil {
		t.Fatalf("UpdateManagedTask failed: %v", err)
	}
	if updated.Spec.Upscale != "none" || updated.Spec.UpscaleHeight != 0 {
		t.Fatalf("expected updated task spec upscale=none and upscale_height=0, got %+v", updated.Spec)
	}
}

func TestPublishPinnedTaskOnUndeployedNodeQueuesUntilReady(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:            "node_raw",
		Name:          "Raw-Node",
		Host:          "10.0.0.99",
		User:          "root",
		Enabled:       true,
		MaxConcurrent: 2,
	}); err != nil {
		t.Fatal(err)
	}

	reg := nodes.NewRegistry(store, nil)
	reg.UpdateProbeCache("ssh::node_raw", nodes.ProbeSummary{
		Online:      true,
		GPUNames:    []string{"RTX 4090"},
		GPUCount:    1,
		ProbedAtSec: time.Now().Unix(),
	})

	var submitCalled atomic.Bool
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-submit") {
				submitCalled.Store(true)
			}
			return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["ssh::node_raw"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::node_raw",
			MaxConcurrent: 2,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: false,
				WorkerReady:    true,
				WorkerVersion:  minWorkerVersionForStaging,
				DiskFreeGB:     100,
			},
		},
	}
	mgr.mu.Unlock()

	pubResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/raw-node-demo.mp4"},
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch: DispatchPolicy{
			Mode:       DispatchModePinned,
			TargetNode: "ssh::node_raw",
		},
	})
	if err != nil {
		t.Fatalf("PublishManagedTasks pinned to undeployed node failed: %v", err)
	}
	if pubResp == nil || len(pubResp.Tasks) != 1 {
		t.Fatalf("expected 1 queued task, got %+v", pubResp)
	}
	mt := pubResp.Tasks[0]
	if mt.State != StatePending {
		t.Fatalf("expected task to stay in StatePending on undeployed node, got %s", mt.State)
	}
	if !strings.Contains(mt.WaitReason, "未部署 Jasna") {
		t.Fatalf("expected WaitReason to mention 未部署 Jasna, got %q", mt.WaitReason)
	}
	if submitCalled.Load() {
		t.Fatalf("expected task NOT to dispatch remotely while Jasna is not installed")
	}
}

func TestPublishTasksDedupeExactURLAndPaths(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	pinnedOffline := DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::offline_mock"}

	// 1. Seed initial active URL, rclone, remote, shared_path, and dir tasks (pending + paused)
	firstURLResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://CDN.Example.com:443/videos/ep01.mp4?token=abc"},
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil || len(firstURLResp.Tasks) != 1 {
		t.Fatalf("initial URL publish failed: resp=%+v err=%v", firstURLResp, err)
	}

	// Pause it so we also verify StatePaused blocks duplicates
	if _, err := mgr.PauseManagedTask(firstURLResp.Tasks[0].ID); err != nil {
		t.Fatalf("PauseManagedTask failed: %v", err)
	}

	// Same URL normalized (lowercase host, default port :443, fragment stripped) -> skipped;
	// Different URLs even with the same filename -> NOT skipped!
	dupURLResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		Inputs: []TaskInputItem{
			{Source: "url", URL: "https://cdn.example.com/videos/ep01.mp4?token=abc#t=10", FileName: "custom.mp4"},
			{Source: "url", URL: "https://cdn2.example.com/mirror/ep01.mp4?token=abc", FileName: "ep01.mp4"},
			{Source: "url", URL: "https://cdn.example.com/videos/ep01.mp4?token=def"},
		},
		SplitMode: SplitModeSplit,
		Mode:      "run",
		Model:     "ltx-undistilled",
		Dispatch:  pinnedOffline,
	})
	if err != nil {
		t.Fatalf("dup URL check failed: %v", err)
	}
	if len(dupURLResp.Tasks) != 2 || dupURLResp.SkippedDuplicates != 1 || len(dupURLResp.SkippedItems) != 1 {
		t.Fatalf("expected 2 created and 1 exact-URL skipped, got created=%d skipped=%d items=%+v",
			len(dupURLResp.Tasks), dupURLResp.SkippedDuplicates, dupURLResp.SkippedItems)
	}
	if dupURLResp.SkippedItems[0].ExistingTaskID != firstURLResp.Tasks[0].ID || dupURLResp.SkippedItems[0].ExistingState != string(StatePaused) {
		t.Fatalf("unexpected skipped metadata: %+v", dupURLResp.SkippedItems[0])
	}

	// 2. rclone & path normalization: exact same normalized path skipped, different dir with same filename allowed
	r1, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "rclone",
		Inputs:      []TaskInputItem{{Source: "rclone", RclonePath: "gdrive:/Jasna/in//clip.mp4"}},
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil || len(r1.Tasks) != 1 {
		t.Fatalf("initial rclone publish failed: %v %+v", err, r1)
	}
	r2, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "rclone",
		Inputs: []TaskInputItem{
			{Source: "rclone", RclonePath: "GDrive:Jasna/in/clip.mp4"},
			{Source: "rclone", RclonePath: "gdrive:Jasna/other_dir/clip.mp4"},
		},
		Mode:     "run",
		Model:    "ltx-undistilled",
		Dispatch: pinnedOffline,
	})
	if err != nil {
		t.Fatalf("rclone dedupe publish failed: %v", err)
	}
	if len(r2.Tasks) != 1 || r2.SkippedDuplicates != 1 {
		t.Fatalf("expected 1 created (other_dir) and 1 skipped (same normalized rclone path), got %+v", r2)
	}

	// 3. Same local/shared paths & dir task (+ running item inside dir)
	p1, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "remote",
		InputPath:   "/content/dirA/video.mp4",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil || len(p1.Tasks) != 1 {
		t.Fatalf("initial remote path failed: %v", err)
	}
	p2, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "shared_path",
		Inputs: []TaskInputItem{
			{Source: "shared_path", Path: "/content/dirA//video.mp4"},
			{Source: "shared_path", Path: "/content/dirB/video.mp4"},
		},
		Mode:     "run",
		Model:    "ltx-undistilled",
		Dispatch: DispatchPolicy{Mode: DispatchModeAuto},
	})
	if err != nil {
		t.Fatalf("shared_path dedupe failed: %v", err)
	}
	if len(p2.Tasks) != 1 || p2.SkippedDuplicates != 1 {
		t.Fatalf("expected /content/dirA//video.mp4 skipped and /content/dirB/video.mp4 created, got created=%d skipped=%d",
			len(p2.Tasks), p2.SkippedDuplicates)
	}

	// Active dir task blocks duplicate dir and active child Items
	d1, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "dir",
		InputDir:    "/content/batch_dir/",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil || len(d1.Tasks) != 1 {
		t.Fatalf("initial dir publish failed: %v", err)
	}
	if _, err := mgr.scheduler.poolStore.Update(d1.Tasks[0].ID, func(mt *ManagedTask) error {
		mt.State = StateRunning
		mt.Items = []TaskItemStatus{
			{Index: 0, InputPath: "/content/batch_dir/active.mp4", Stage: "processing"},
			{Index: 1, InputPath: "/content/batch_dir/done.mp4", Stage: "succeeded"},
		}
		return nil
	}); err != nil {
		t.Fatalf("poolStore.Update dir failed: %v", err)
	}
	d2, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "dir",
		InputDir:    "/content/batch_dir",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil {
		t.Fatalf("dup dir publish failed: %v", err)
	}
	if d2.Tasks == nil || len(d2.Tasks) != 0 || d2.SkippedDuplicates != 1 {
		t.Fatalf("expected all-skipped non-nil empty slice for dup dir, got tasks=%#v skipped=%d", d2.Tasks, d2.SkippedDuplicates)
	}
	childCheck, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "remote",
		Inputs: []TaskInputItem{
			{Source: "remote", Path: "/content/batch_dir/active.mp4"},
			{Source: "remote", Path: "/content/batch_dir/done.mp4"},
		},
		Mode:     "run",
		Model:    "ltx-undistilled",
		Dispatch: pinnedOffline,
	})
	if err != nil {
		t.Fatalf("childCheck publish failed: %v", err)
	}
	if len(childCheck.Tasks) != 1 || childCheck.SkippedDuplicates != 1 || childCheck.Tasks[0].InputItem.Path != "/content/batch_dir/done.mp4" {
		t.Fatalf("expected active child skipped and terminal child allowed, got %+v", childCheck)
	}
}

func TestPublishTasksDedupeIntraBatchExternalAndTerminal(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	pinnedOffline := DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::offline_mock"}

	// 1. Seed an external running task
	mgr.scheduler.mu.Lock()
	mgr.scheduler.externalTasks["ext::ssh::node1::rt1"] = ManagedTask{
		ID:          "ext::ssh::node1::rt1",
		InputSource: "url",
		InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/ext-running.mp4"},
		State:       StateRunning,
	}
	mgr.scheduler.mu.Unlock()

	// 2. SingleBatch with 1 external dup + 2 identical new URLs (intra-request dup) -> degrades to 1 single task, 2 skipped
	batchResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs: []string{
			"https://cdn.example.com/ext-running.mp4",
			"https://cdn.example.com/intra-once.mp4",
			"https://CDN.example.com:443/intra-once.mp4#frag",
		},
		SplitMode: SplitModeSingleBatch,
		Mode:      "run",
		Model:     "ltx-undistilled",
		Dispatch:  pinnedOffline,
	})
	if err != nil {
		t.Fatalf("batch dedupe failed: %v", err)
	}
	if len(batchResp.Tasks) != 1 || batchResp.SkippedDuplicates != 2 {
		t.Fatalf("expected 1 created and 2 skipped, got created=%d skipped=%d items=%+v",
			len(batchResp.Tasks), batchResp.SkippedDuplicates, batchResp.SkippedItems)
	}
	if batchResp.Tasks[0].InputSource != "url" || batchResp.BatchID != "" {
		t.Fatalf("expected filtered single_batch with 1 remaining item to degrade to single task, got %+v", batchResp.Tasks[0])
	}
	if batchResp.SkippedItems[0].ExistingTaskID != "ext::ssh::node1::rt1" ||
		batchResp.SkippedItems[1].ExistingState != "duplicate_in_request" {
		t.Fatalf("unexpected skipped details: %+v", batchResp.SkippedItems)
	}

	// 3. Multi-item active batch task: terminal sub-item is allowed, non-terminal sub-item is skipped
	sbResp, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "batch",
		InputPaths:  []string{"/content/b1.mp4", "/content/b2.mp4"},
		SplitMode:   SplitModeSingleBatch,
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil || len(sbResp.Tasks) != 1 {
		t.Fatalf("multi-item batch publish failed: %v", err)
	}
	if _, err := mgr.scheduler.poolStore.Update(sbResp.Tasks[0].ID, func(mt *ManagedTask) error {
		mt.State = StateRunning
		mt.Items = []TaskItemStatus{
			{Index: 0, InputPath: "/content/b1.mp4", Stage: "succeeded"},
			{Index: 1, InputPath: "/content/b2.mp4", Stage: "processing"},
		}
		return nil
	}); err != nil {
		t.Fatalf("update batch items failed: %v", err)
	}
	repubBatch, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "batch",
		InputPaths:  []string{"/content/b1.mp4", "/content/b2.mp4"},
		SplitMode:   SplitModeSplit,
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil {
		t.Fatalf("repub batch check failed: %v", err)
	}
	if len(repubBatch.Tasks) != 1 || repubBatch.SkippedDuplicates != 1 || repubBatch.Tasks[0].InputItem.Path != "/content/b1.mp4" {
		t.Fatalf("expected succeeded batch sub-item allowed and processing sub-item skipped, got %+v", repubBatch)
	}

	// 4. Terminal tasks (cancelled / failed / succeeded) must NOT block re-publishing
	for _, st := range []ManagedTaskState{StateCancelled, StateFailed, StateSucceeded} {
		if _, err := mgr.scheduler.poolStore.Update(batchResp.Tasks[0].ID, func(mt *ManagedTask) error {
			mt.State = st
			return nil
		}); err != nil {
			t.Fatalf("update terminal state %s failed: %v", st, err)
		}
	}
	repubTerm, err := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://cdn.example.com/intra-once.mp4"},
		Mode:        "run",
		Model:       "ltx-undistilled",
		Dispatch:    pinnedOffline,
	})
	if err != nil {
		t.Fatalf("republish after terminal failed: %v", err)
	}
	if len(repubTerm.Tasks) != 1 || repubTerm.SkippedDuplicates != 0 {
		t.Fatalf("expected terminal task NOT to block republish, got %+v", repubTerm)
	}
}

func TestPublishTasksDedupeConcurrentPublish(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	const workers = 6
	var wg sync.WaitGroup
	var totalCreated atomic.Int32
	var totalSkipped atomic.Int32
	startCh := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			resp, pubErr := mgr.PublishManagedTasks(context.Background(), PublishTasksRequest{
				InputSource: "url",
				URLs:        []string{"https://cdn.example.com/race-video.mp4"},
				Mode:        "run",
				Model:       "ltx-undistilled",
				Dispatch:    DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::offline_mock"},
			})
			if pubErr != nil {
				t.Errorf("concurrent PublishManagedTasks failed: %v", pubErr)
				return
			}
			totalCreated.Add(int32(len(resp.Tasks)))
			totalSkipped.Add(int32(resp.SkippedDuplicates))
		}()
	}
	close(startCh)
	wg.Wait()

	if totalCreated.Load() != 1 || totalSkipped.Load() != workers-1 {
		t.Fatalf("expected exactly 1 created and %d skipped under concurrent publish, got created=%d skipped=%d",
			workers-1, totalCreated.Load(), totalSkipped.Load())
	}
}

func TestLegacyNodeRuntimeLicenseLimitEnforces15MinNodeProtection(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	now := time.Now().UTC()
	mgr.mu.Lock()
	mgr.overviewCache["n_legacy"] = overviewCacheEntry{
		fetchedAt: now,
		data: &DeviceOverview{
			Session:       "n_legacy",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
		},
	}
	mgr.mu.Unlock()

	// Standalone non-pool task hitting "in use on three devices" triggers node-wide 15m protection block.
	mgr.scheduler.SyncNodeOverview("n_legacy", &DeviceOverview{
		Session:       "n_legacy",
		MaxConcurrent: 1,
		GPUs:          []GPUStatus{{Index: 0, Name: "NVIDIA L4", MemTotalMB: 22528}},
		Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: minWorkerVersionForStaging, DiskFreeGB: 100},
		Tasks: []TaskStatus{{
			ID:             "standalone_1",
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "denoising",
			Error:          "Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes.",
			JasnaStartedAt: now.Add(-20 * time.Minute).Format(time.RFC3339),
			FinishedAt:     now.Add(-30 * time.Second).Format(time.RFC3339),
		}},
	})

	cands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(cands) != 1 || cands[0].EligibleForRun || cands[0].FreeSlots != 0 || cands[0].LicenseCooldownUntil == "" {
		t.Fatalf("expected legacy node hitting license limit to enforce 15m node block (FreeSlots=0, EligibleForRun=false), got %+v", cands)
	}
}

func TestSchedulerFreesComputeSlotForDirAndBatchUploadOnlyAndMultiGPU(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"ssh::multi":{"name":"multi-gpu","endpoint":"ep-m"}}`), 0o600)
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{SessionConfigPath: sessionsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.MaxConcurrent = 2
		c.Jasna.AutoUpload = false
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.mu.Lock()
	mgr.workerReady["ssh::multi"] = workerbin.SHA256()
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	// ManagedTask still has stale Stage="exporting" while remote overview already transitioned to dir upload-only on GPU 0.
	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_dir_up",
			Title:            "dir-job",
			InputSource:      "dir",
			InputDir:         "/in",
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: true, UploadMode: "local_dir"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto},
			State:            StateRunning,
			AssignedNode:     "ssh::multi",
			AssignedNodeName: "multi-gpu",
			AssignedGPU:      "0",
			RemoteTaskID:     "jasna_dir_up1",
			Stage:            "exporting",
			TmuxAlive:        true,
			StartedAt:        nowISO,
			CreatedAt:        nowISO,
			UpdatedAt:        nowISO,
		},
		{
			ID:               "mt_batch_up",
			Title:            "batch-job",
			InputSource:      "batch",
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: true, UploadMode: "local_dir"},
			Dispatch:         DispatchPolicy{Mode: DispatchModeAuto},
			State:            StateRunning,
			AssignedNode:     "ssh::multi",
			AssignedNodeName: "multi-gpu",
			AssignedGPU:      "1",
			RemoteTaskID:     "jasna_batch_up1",
			Stage:            "uploading",
			CurrentItemIndex: 1,
			Items: []TaskItemStatus{
				{Index: 0, Stage: "succeeded"},
				{Index: 1, Stage: "uploading"},
			},
			TmuxAlive: true,
			StartedAt: nowISO,
			CreatedAt: nowISO,
			UpdatedAt: nowISO,
		},
	})

	ov := &DeviceOverview{
		Session:       "ssh::multi",
		MaxConcurrent: 2,
		GPUs: []GPUStatus{
			{Index: 0, Name: "RTX 4090", MemTotalMB: 24576},
			{Index: 1, Name: "RTX 4090", MemTotalMB: 24576},
		},
		Env: EnvStatus{
			JasnaInstalled: true,
			Activated:      true,
			WorkerReady:    true,
			WorkerVersion:  "2.7.2",
			DiskFreeGB:     100,
			ActiveSlots:    0,
		},
		Tasks: []TaskStatus{
			{
				ID:          "jasna_dir_up1",
				PoolTaskID:  "mt_dir_up",
				Mode:        "run",
				InputSource: "dir",
				GPUIndex:    "0",
				Stage:       "uploading",
				LastStage:   "uploading",
				TmuxAlive:   true,
				Items: []TaskItemStatus{
					{Index: 0, Stage: "succeeded"},
					{Index: 1, Stage: "uploading"},
				},
				StartedAt: nowISO,
				UpdatedAt: nowISO,
			},
			{
				ID:               "jasna_batch_up1",
				PoolTaskID:       "mt_batch_up",
				Mode:             "run",
				InputSource:      "batch",
				GPUIndex:         "1",
				Stage:            "uploading",
				LastStage:        "uploading",
				CurrentItemIndex: 1,
				TmuxAlive:        true,
				Items: []TaskItemStatus{
					{Index: 0, Stage: "succeeded"},
					{Index: 1, Stage: "uploading"},
				},
				StartedAt: nowISO,
				UpdatedAt: nowISO,
			},
		},
	}
	recomputeOverviewTaskStats(ov, 2)

	mgr.mu.Lock()
	mgr.overviewCache["ssh::multi"] = overviewCacheEntry{fetchedAt: time.Now(), data: ov}
	mgr.mu.Unlock()

	cands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(cands) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(cands))
	}
	if cands[0].ActiveSlots != 0 || cands[0].FreeSlots != 2 || len(cands[0].BusyGPUs) != 0 || !cands[0].EligibleForRun {
		t.Fatalf("expected both GPUs & slots freed during dir/batch upload-only, got %+v", cands[0])
	}
}

func TestSelectBestNodeWaitReasonOmitsKeyQuotaFull(t *testing.T) {
	s := NewScheduler(nil, NewTaskPoolStore(""))
	now := time.Now()
	task := ManagedTask{
		ID:          "mt_wait_test",
		InputSource: "shared_path",
		Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", AutoUpload: true, UploadMode: "drive_mount"},
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}

	proUninstalled := NodeScheduleCandidate{
		NodeKey:        "ssh::pro6000",
		Name:           "Pro 6000",
		Online:         true,
		OverviewReady:  true,
		JasnaInstalled: false,
	}
	nodeAKeyFull := NodeScheduleCandidate{
		NodeKey:          "g4-124",
		Name:             "g4-124",
		Online:           true,
		OverviewReady:    true,
		JasnaInstalled:   true,
		Activated:        true,
		DriveMounted:     true,
		DiskFreeGB:       100,
		AutoDispatchLimit: 1,
		FreeSlots:        0,
		KeyBlockedReason: "Key「JSN1」名额已满（3/3）",
	}
	nodeBKeyFull := NodeScheduleCandidate{
		NodeKey:          "g4-820",
		Name:             "g4-820",
		Online:           true,
		OverviewReady:    true,
		JasnaInstalled:   true,
		Activated:        true,
		DriveMounted:     true,
		DiskFreeGB:       100,
		AutoDispatchLimit: 1,
		FreeSlots:        0,
		KeyBlockedReason: "Key「JSN1」名额已满（3/3）",
	}

	chosen, _, _, waitMixed := s.selectBestNodeAndKeyForTask([]NodeScheduleCandidate{proUninstalled, nodeAKeyFull, nodeBKeyFull}, task, nil, now)
	if chosen != nil {
		t.Fatalf("expected nil chosen node, got %+v", chosen)
	}
	if strings.Contains(waitMixed, "名额已满") || strings.Contains(waitMixed, "JSN1") || strings.Contains(waitMixed, "Key") {
		t.Fatalf("expected waitReason to omit Key quota-full info, got %q", waitMixed)
	}
	if waitMixed != "暂无可用节点：Pro 6000: 未部署 Jasna" {
		t.Fatalf("unexpected mixed waitReason: %q", waitMixed)
	}

	chosen2, _, _, waitBusy := s.selectBestNodeAndKeyForTask([]NodeScheduleCandidate{nodeAKeyFull, nodeBKeyFull}, task, nil, now)
	if chosen2 != nil {
		t.Fatalf("expected nil chosen node, got %+v", chosen2)
	}
	if waitBusy != "等待空闲算力槽位（2 台配置完整节点均在运行中）" {
		t.Fatalf("unexpected all-busy waitReason: %q", waitBusy)
	}
}
