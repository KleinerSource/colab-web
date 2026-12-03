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

	// 4. Trial rejects multiple inputs
	if err := ValidatePublishRequest(&PublishTasksRequest{
		InputSource: "url",
		URLs:        []string{"https://example.com/a.mp4", "https://example.com/b.mp4"},
		Mode:        "trial",
		Model:       "ltx-undistilled",
		Dispatch:    DispatchPolicy{Mode: DispatchModeAuto},
	}); err == nil {
		t.Fatalf("expected trial mode with >1 video to fail")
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
