package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/nodes"
)

func TestTaskPoolHTTPHandlersAndSSE(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu1",
		Name:    "GPU-1",
		Host:    "10.10.0.1",
		User:    "root",
		Enabled: true,
	})

	runner := &mockRunner{}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:    store,
		ColabSvc: colabSvc,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 100),
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Publish two URL tasks (split mode, pinned to an unprobed node so they stay pending locally)
	pubBody := `{
		"input_source": "url",
		"urls": ["https://example.com/v1.mp4 | v1.mp4", "https://example.com/v2.mp4 | v2.mp4"],
		"split_mode": "split",
		"mode": "run",
		"model": "ltx-undistilled",
		"auto_upload": false,
		"upload_mode": "none",
		"dispatch": {"mode": "pinned", "target_node": "ssh::offline_node"}
	}`
	resp, err := http.Post(ts.URL+"/api/jasna/tasks", "application/json", strings.NewReader(pubBody))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted on publish, got %d", resp.StatusCode)
	}
	var pubRes jasna.PublishTasksResponse
	if err := json.NewDecoder(resp.Body).Decode(&pubRes); err != nil {
		t.Fatal(err)
	}
	if len(pubRes.Tasks) != 2 || pubRes.BatchID == "" || pubRes.Snapshot.Summary.Pending != 2 {
		t.Fatalf("unexpected publish response: %+v", pubRes)
	}
	id1 := pubRes.Tasks[0].ID
	id2 := pubRes.Tasks[1].ID

	// 2. GET /api/jasna/tasks & readiness
	listResp, err := http.Get(ts.URL + "/api/jasna/tasks")
	if err != nil {
		t.Fatal(err)
	}
	var snap jasna.TaskPoolSnapshot
	_ = json.NewDecoder(listResp.Body).Decode(&snap)
	_ = listResp.Body.Close()
	if len(snap.Tasks) != 2 || len(snap.Nodes) < 1 {
		t.Fatalf("expected 2 tasks and >=1 node in snapshot, got %d tasks, %d nodes", len(snap.Tasks), len(snap.Nodes))
	}
	hasGPU1 := false
	for _, n := range snap.Nodes {
		if n.NodeKey == "ssh::gpu1" {
			hasGPU1 = true
			break
		}
	}
	if !hasGPU1 {
		t.Fatalf("expected ssh::gpu1 in snapshot nodes, got %+v", snap.Nodes)
	}

	readyResp, err := http.Get(ts.URL + "/api/jasna/nodes/readiness")
	if err != nil {
		t.Fatal(err)
	}
	_ = readyResp.Body.Close()
	if readyResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on readiness, got %d", readyResp.StatusCode)
	}

	// 3. Reorder pending queue
	reorderPayload, _ := json.Marshal(map[string]any{"task_ids": []string{id2, id1}})
	reResp, err := http.Post(ts.URL+"/api/jasna/tasks/reorder", "application/json", bytes.NewReader(reorderPayload))
	if err != nil {
		t.Fatal(err)
	}
	_ = reResp.Body.Close()
	if reResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on reorder, got %d", reResp.StatusCode)
	}

	// 4. Pause & resume-queue & PATCH dispatch policy
	pResp, err := http.Post(ts.URL+"/api/jasna/tasks/"+id1+"/pause", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on pause, got %d", pResp.StatusCode)
	}

	patchReq, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/jasna/tasks/"+id1, strings.NewReader(`{"dispatch":{"mode":"pool","candidate_nodes":["ssh::gpu1"],"allow_auto_reassign":true}}`))
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = patchResp.Body.Close()
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on patch, got %d", patchResp.StatusCode)
	}

	uResp, err := http.Post(ts.URL+"/api/jasna/tasks/"+id1+"/resume-queue", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = uResp.Body.Close()
	if uResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on resume-queue, got %d", uResp.StatusCode)
	}

	// 5. Cancel and Delete
	cResp, err := http.Post(ts.URL+"/api/jasna/tasks/"+id2+"/cancel", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = cResp.Body.Close()
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on cancel, got %d", cResp.StatusCode)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/jasna/tasks/"+id2, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on delete cancelled task, got %d", delResp.StatusCode)
	}

	// 6. Global SSE stream emits initial task_pool snapshot
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events/stream", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	scanner := bufio.NewScanner(sseResp.Body)
	sawTaskPool := false
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "event: task_pool" {
			sawTaskPool = true
			break
		}
	}
	if !sawTaskPool {
		t.Fatalf("expected initial event: task_pool on /api/events/stream")
	}
}

func TestHandleBatchDeployNodesValidationAndApplyConfig(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.Update(func(c *config.AppConfig) {
		c.Jasna.GPUIndex = "3"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\ntoken = SHARED_SECRET"
	})

	_, _ = store.AddSSHNode(config.SSHNodeConfig{
		ID:       "gpu1",
		Name:     "GPU-1",
		Host:     "10.10.0.1",
		User:     "root",
		Enabled:  true,
		GPUIndex: "1",
		JasnaOverride: &config.AccountJasnaOverride{
			DriveDest:     "gd1:custom-dir",
			DriveMountDir: "/mnt/gd1",
		},
	})
	_, _ = store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu2",
		Name:    "GPU-2",
		Host:    "10.10.0.2",
		User:    "root",
		Enabled: true,
	})
	_, _ = store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu3",
		Name:    "GPU-3 (Untouched)",
		Host:    "10.10.0.3",
		User:    "root",
		Enabled: true,
	})

	runner := &mockRunner{}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:    store,
		ColabSvc: colabSvc,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 100),
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Empty nodes list must fail 400
	respEmpty, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(`{"nodes":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respEmpty.Body.Close()
	if respEmpty.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty nodes, got %d", respEmpty.StatusCode)
	}

	// 2. drive_mount must fail 400 in batch deploy
	respMount, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(`{"nodes":["ssh::gpu1"],"apply_config":true,"upload_mode":"drive_mount"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respMount.Body.Close()
	if respMount.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for upload_mode=drive_mount in batch deploy, got %d", respMount.StatusCode)
	}

	// 2b. Invalid work_dir / download_dir must fail 400
	respBadDir, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(`{"nodes":["ssh::gpu1"],"apply_config":true,"work_dir":"relative/path"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respBadDir.Body.Close()
	if respBadDir.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid work_dir in batch deploy, got %d", respBadDir.StatusCode)
	}

	// 2d. sync_rclone_config without inline rclone_config must fail 400 (no global inheritance)
	respNoInlineRclone, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(`{"nodes":["ssh::gpu1"],"sync_rclone_config":true}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respNoInlineRclone.Body.Close()
	if respNoInlineRclone.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when sync_rclone_config=true without inline rclone_config, got %d", respNoInlineRclone.StatusCode)
	}

	// 2e. sync_rclone_config without apply_config=true + upload_mode=rclone must fail 400
	respWithoutApply, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(`{"nodes":["ssh::gpu1"],"apply_config":false,"sync_rclone_config":true,"rclone_config":"[gdrive]\ntype = drive\ntoken = X"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respWithoutApply.Body.Close()
	if respWithoutApply.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when sync_rclone_config=true with apply_config=false, got %d", respWithoutApply.StatusCode)
	}

	// 2f. sync_rclone_config with apply_config=true and upload_mode=none must fail 400
	respNonRcloneMode, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(`{"nodes":["ssh::gpu1"],"apply_config":true,"upload_mode":"none","sync_rclone_config":true,"rclone_config":"[gdrive]\ntype = drive\ntoken = X"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = respNonRcloneMode.Body.Close()
	if respNonRcloneMode.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when sync_rclone_config=true with upload_mode=none, got %d", respNonRcloneMode.StatusCode)
	}

	// 3. Valid apply_config + one-shot sync_rclone_config updates allowed fields on selected nodes ONLY,
	// without overwriting per-node GPU/DriveDest/DriveMountDir, and without persisting rclone_config or global upload_mode=rclone.
	body := `{
		"nodes": ["ssh::gpu1", "ssh::gpu2"],
		"apply_config": true,
		"work_dir": "/data/work",
		"jasna_root": "/opt/jasna-pipeline",
		"download_dir": "/data/inputs",
		"output_dir": "/data/outputs",
		"upload_mode": "rclone",
		"local_copy_dir": "/data/archive",
		"release_version": "v0.12.9",
		"max_concurrent": 2,
		"sync_rclone_config": true,
		"rclone_config": "[gdrive]\ntype = drive\ntoken = ONE_SHOT_SECRET"
	}`
	respOK, err := http.Post(ts.URL+"/api/jasna/nodes/batch-deploy", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var resPayload struct {
		Total   int  `json:"total"`
		Queued  bool `json:"queued"`
		Results []struct {
			NodeKey string `json:"node_key"`
		} `json:"results"`
	}
	_ = json.NewDecoder(respOK.Body).Decode(&resPayload)
	_ = respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK || !resPayload.Queued || resPayload.Total != 2 || len(resPayload.Results) != 2 {
		t.Fatalf("unexpected batch deploy response status=%d payload=%+v", respOK.StatusCode, resPayload)
	}

	gpu1, ok := store.GetSSHNode("gpu1")
	if !ok {
		t.Fatal("gpu1 missing")
	}
	if gpu1.WorkDir != "/data/work" || gpu1.JasnaRoot != "/opt/jasna-pipeline" || gpu1.DownloadDir != "/data/inputs" || gpu1.OutputDir != "/data/outputs" || gpu1.MaxConcurrent != 2 {
		t.Fatalf("unexpected gpu1 paths/concurrency after batch apply: %+v", gpu1)
	}
	if gpu1.GPUIndex != "1" {
		t.Fatalf("expected gpu1 GPUIndex preserved as 1, got %q", gpu1.GPUIndex)
	}
	if gpu1.JasnaOverride == nil ||
		gpu1.JasnaOverride.UploadMode != "rclone" ||
		gpu1.JasnaOverride.LocalCopyDir != "/data/archive" ||
		gpu1.JasnaOverride.RcloneConfig != "" ||
		gpu1.JasnaOverride.DriveDest != "gd1:custom-dir" ||
		gpu1.JasnaOverride.DriveMountDir != "" {
		t.Fatalf("unexpected gpu1 JasnaOverride after batch apply: %+v", gpu1.JasnaOverride)
	}
	globalJasna := store.GetPersisted().Jasna
	if globalJasna.RcloneConfig != "" || globalJasna.UploadMode == "rclone" {
		t.Fatalf("expected global Jasna not to inherit rclone_config or upload_mode=rclone, got %+v", globalJasna)
	}

	gpu2, _ := store.GetSSHNode("gpu2")
	if gpu2.GPUIndex != "" || store.ResolveSSHNodeJasnaConfig("gpu2").GPUIndex != "" {
		t.Fatalf("expected gpu2 GPUIndex to stay empty (auto) without inheriting global 3, got %q", gpu2.GPUIndex)
	}
	gpu3, _ := store.GetSSHNode("gpu3")
	if gpu3.WorkDir != "" || gpu3.JasnaRoot != "" || gpu3.DownloadDir != "" || gpu3.OutputDir != "" || gpu3.JasnaOverride != nil {
		t.Fatalf("expected unselected gpu3 to remain untouched, got %+v", gpu3)
	}
}

func TestNodeScheduleCandidateReflectsLiveDeployStatus(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu1",
		Name:    "GPU-1",
		Host:    "10.10.0.1",
		User:    "root",
		Enabled: true,
	})

	runner := &mockRunner{}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	jasnaMgr.MarkDeployQueued("ssh::gpu1", "正在后台下发部署")
	snap := jasnaMgr.GetTaskPoolSnapshot(t.Context())
	findGPU1 := func(nodes []jasna.NodeScheduleCandidate) *jasna.NodeScheduleCandidate {
		for i := range nodes {
			if nodes[i].NodeKey == "ssh::gpu1" {
				return &nodes[i]
			}
		}
		return nil
	}
	n := findGPU1(snap.Nodes)
	if n == nil {
		t.Fatalf("expected ssh::gpu1 candidate in %+v", snap.Nodes)
	}
	if !n.DeployBusy || n.DeployStage != "queued" || n.DeployStep != "正在后台下发部署" {
		t.Fatalf("expected queued deploy state on node candidate, got %+v", *n)
	}

	jasnaMgr.MarkDeployFailed("ssh::gpu1", "ssh timeout")
	snapAfterFail := jasnaMgr.GetTaskPoolSnapshot(t.Context())
	nFail := findGPU1(snapAfterFail.Nodes)
	if nFail == nil {
		t.Fatalf("expected ssh::gpu1 candidate in %+v", snapAfterFail.Nodes)
	}
	if nFail.DeployBusy || nFail.DeployStage != "failed" || nFail.DeployError != "ssh timeout" {
		t.Fatalf("expected failed deploy state on node candidate, got %+v", *nFail)
	}
}

func TestNodeEmitSnapshotBroadcastsTaskPoolSSE(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu1",
		Name:    "GPU-1",
		Host:    "10.0.0.1",
		User:    "ubuntu",
		Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	nodeReg := nodes.NewRegistry(store, nil)
	defer nodeReg.Shutdown()
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:    store,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 100),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events/stream", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	type sseMsg struct {
		event string
		data  string
	}
	msgCh := make(chan sseMsg, 16)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		var curEvt string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				curEvt = strings.TrimSpace(strings.TrimPrefix(line, "event: "))
			} else if strings.HasPrefix(line, "data: ") && curEvt != "" {
				msgCh <- sseMsg{event: curEvt, data: strings.TrimPrefix(line, "data: ")}
				curEvt = ""
			}
		}
	}()

	// Drain initial task_pool frame first
	seenInitial := false
	for !seenInitial {
		select {
		case msg := <-msgCh:
			if msg.event == "task_pool" {
				seenInitial = true
			}
		case <-time.After(1500 * time.Millisecond):
			t.Fatalf("timed out waiting for initial task_pool SSE event")
		}
	}

	// Update probe cache & emit snapshot: must trigger a fresh task_pool SSE frame
	nodeReg.UpdateProbeCache("ssh::gpu1", nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX PRO 6000", "RTX PRO 6000"}, GPUCount: 2})
	nodeReg.EmitSnapshot()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg := <-msgCh:
			if msg.event != "task_pool" {
				continue
			}
			var snap jasna.TaskPoolSnapshot
			if err := json.Unmarshal([]byte(msg.data), &snap); err != nil {
				continue
			}
			for _, n := range snap.Nodes {
				if n.NodeKey == "ssh::gpu1" && n.Status == "IDLE" && n.GPUCount == 2 {
					return
				}
			}
		case <-deadline:
			t.Fatalf("expected nodeReg.EmitSnapshot() to push updated task_pool SSE frame with IDLE status and GPUCount=2")
		}
	}
}

type taskLogsTestRunner struct {
	mu      sync.Mutex
	stopped bool
	logBody string
}

func (r *taskLogsTestRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *taskLogsTestRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *taskLogsTestRunner) RunStream(ctx context.Context, opts colab.RunOptions, _ colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func (r *taskLogsTestRunner) Run(_ context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	script := ""
	if opts.Stdin != nil {
		if raw, err := io.ReadAll(opts.Stdin); err == nil {
			script = string(raw)
		}
	}
	r.mu.Lock()
	stopped := r.stopped
	logBody := r.logBody
	r.mu.Unlock()

	if len(args) == 0 {
		return colab.RunResult{}, nil
	}
	switch args[0] {
	case "sessions":
		if stopped {
			return colab.RunResult{Stdout: ""}, nil
		}
		return colab.RunResult{Stdout: "[dev1] m-s-123 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	case "status":
		if stopped {
			return colab.RunResult{Stdout: ""}, nil
		}
		return colab.RunResult{Stdout: "[dev1] m-s-123 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	case "stop":
		r.mu.Lock()
		r.stopped = true
		r.mu.Unlock()
		return colab.RunResult{Stdout: "Stopped dev1\n"}, nil
	case "exec":
		if strings.Contains(script, "__COLAB_WEB_WORKER_OK__") {
			return colab.RunResult{Stdout: "__COLAB_WEB_WORKER_OK__\n"}, nil
		}
		if strings.Contains(script, "task-logs") {
			payload, _ := json.Marshal(map[string]any{
				"tmux_alive": false,
				"stage":      "succeeded",
				"mode":       "run",
				"model":      "ltx-undistilled",
				"upscale":    "none",
				"log_text":   logBody,
				"pane_text":  "",
			})
			return colab.RunResult{Stdout: "__COLAB_WEB_JASNA_LOGS__" + string(payload) + "\n"}, nil
		}
	}
	return colab.RunResult{}, nil
}

func TestManagedTaskLogsHTTPAndSSEAfterDeviceStopped(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"dev1":{"name":"dev1","endpoint":"m-s-123"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	poolPayload, _ := json.Marshal(map[string]any{
		"version": 1,
		"tasks": []jasna.ManagedTask{
			{
				ID:           "mt_http001",
				Title:        "clip_http.mp4",
				InputSource:  "url",
				Spec:         jasna.TaskSpec{Mode: "run", Model: "ltx-undistilled"},
				Dispatch:     jasna.DispatchPolicy{Mode: jasna.DispatchModeAuto},
				State:        jasna.StateSucceeded,
				Stage:        "succeeded",
				Progress:     100,
				AssignedNode: "default::dev1",
				RemoteTaskID: "jasna_cafe1234",
				CreatedAt:    now,
				FinishedAt:   now,
				UpdatedAt:    now,
			},
		},
	})
	if err := os.WriteFile(filepath.Join(tmp, "jasna-task-pool.json"), poolPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	var sb strings.Builder
	for i := 1; i <= 250; i++ {
		sb.WriteString(fmt.Sprintf("step %d/250 done\n", i))
	}
	runner := &taskLogsTestRunner{logBody: strings.TrimSpace(sb.String())}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	defer nodeReg.Shutdown()
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:    store,
		ColabSvc: colabSvc,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 100),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Stop & remove device via HTTP endpoint -> pre-removal sync barrier must persist full log before stop.
	stopResp, err := http.Post(ts.URL+"/api/sessions/default::dev1/stop", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = stopResp.Body.Close()
	if stopResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on stop session, got %d", stopResp.StatusCode)
	}
	// Remove from sessions.json as Colab CLI does after stop.
	_ = os.WriteFile(sessFile, []byte(`{}`), 0o600)

	// 1. GET /api/jasna/tasks/{id}/logs?tail=all must return 200 OK with all 250 lines.
	logsResp, err := http.Get(ts.URL + "/api/jasna/tasks/mt_http001/logs?tail=all")
	if err != nil {
		t.Fatal(err)
	}
	defer logsResp.Body.Close()
	if logsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on managed task logs after device removed, got %d", logsResp.StatusCode)
	}
	var tl jasna.TaskLogsResponse
	if err := json.NewDecoder(logsResp.Body).Decode(&tl); err != nil {
		t.Fatal(err)
	}
	if len(strings.Split(tl.LogText, "\n")) != 250 || !strings.Contains(tl.LogText, "step 1/250 done") {
		t.Fatalf("unexpected full archived log over HTTP: lines=%d", len(strings.Split(tl.LogText, "\n")))
	}

	// 2. GET /api/jasna/tasks/{id}/logs/stream?tail=200 must emit event: done with 200 lines.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/jasna/tasks/mt_http001/logs/stream?tail=200", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on managed task logs SSE after device removed, got %d", sseResp.StatusCode)
	}

	scanner := bufio.NewScanner(sseResp.Body)
	var curEvt, donePayload string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			curEvt = strings.TrimSpace(strings.TrimPrefix(line, "event: "))
		} else if strings.HasPrefix(line, "data: ") && curEvt == "done" {
			donePayload = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if donePayload == "" {
		t.Fatalf("expected SSE done event on managed task logs stream after device removed")
	}
	var sseLogs jasna.TaskLogsResponse
	if err := json.Unmarshal([]byte(donePayload), &sseLogs); err != nil {
		t.Fatal(err)
	}
	if len(strings.Split(sseLogs.LogText, "\n")) != 200 || !strings.Contains(sseLogs.LogText, "step 250/250 done") {
		t.Fatalf("unexpected SSE done log payload: lines=%d", len(strings.Split(sseLogs.LogText, "\n")))
	}
}

func TestSetJasnaNodeDispatchStateEndpoint(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu1",
		Name:    "GPU-1",
		Host:    "10.10.0.1",
		User:    "root",
		Enabled: true,
	})

	runner := &mockRunner{}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:    store,
		ColabSvc: colabSvc,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 100),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Empty node_key -> 400
	badResp, err := http.Post(ts.URL+"/api/jasna/nodes/dispatch-state", "application/json", strings.NewReader(`{"node_key":"","disabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty node_key, got %d", badResp.StatusCode)
	}

	// Disable ssh::gpu1 -> 200 OK with disabled=true
	disResp, err := http.Post(ts.URL+"/api/jasna/nodes/dispatch-state", "application/json", strings.NewReader(`{"node_key":"ssh::gpu1","disabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	defer disResp.Body.Close()
	if disResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on disable node, got %d", disResp.StatusCode)
	}
	var disPayload struct {
		NodeKey  string                      `json:"node_key"`
		Disabled bool                        `json:"disabled"`
		Node     jasna.NodeScheduleCandidate `json:"node"`
		Snapshot jasna.TaskPoolSnapshot      `json:"snapshot"`
	}
	if err := json.NewDecoder(disResp.Body).Decode(&disPayload); err != nil {
		t.Fatal(err)
	}
	if disPayload.NodeKey != "ssh::gpu1" || !disPayload.Disabled || !disPayload.Node.DispatchDisabled {
		t.Fatalf("unexpected disable payload: %+v", disPayload)
	}

	// Re-enable ssh::gpu1 -> 200 OK with disabled=false
	enResp, err := http.Post(ts.URL+"/api/jasna/nodes/dispatch-state", "application/json", strings.NewReader(`{"node_key":"ssh::gpu1","disabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	defer enResp.Body.Close()
	if enResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on re-enable node, got %d", enResp.StatusCode)
	}
	var enPayload struct {
		Disabled bool                        `json:"disabled"`
		Node     jasna.NodeScheduleCandidate `json:"node"`
	}
	if err := json.NewDecoder(enResp.Body).Decode(&enPayload); err != nil {
		t.Fatal(err)
	}
	if enPayload.Disabled || enPayload.Node.DispatchDisabled {
		t.Fatalf("expected disabled=false after re-enable, got %+v", enPayload)
	}
}

func TestJasnaCancelDeployEndpoint(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu1",
		Name:    "GPU-1",
		Host:    "10.0.0.1",
		User:    "root",
		Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	nodeReg := nodes.NewRegistry(store, nil)
	defer nodeReg.Shutdown()
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()
	jasnaMgr.MarkDeployQueued("ssh::gpu1", "正在后台下发部署")

	srv := New(Options{
		Store:   store,
		NodeReg: nodeReg,
		Jasna:   jasnaMgr,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/sessions/ssh::gpu1/jasna/deploy/cancel", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on deploy cancel, got %d", resp.StatusCode)
	}
	var payload struct {
		Deploy        *jasna.DeployStatus `json:"deploy"`
		RemoteReached bool                `json:"remote_reached"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.RemoteReached || payload.Deploy == nil || payload.Deploy.Stage != "failed" {
		t.Fatalf("unexpected cancel deploy response: %+v", payload)
	}
	if jasnaMgr.GetPendingDeploy("ssh::gpu1") != nil {
		t.Fatalf("expected pending deploy cleared after cancel endpoint")
	}
}
