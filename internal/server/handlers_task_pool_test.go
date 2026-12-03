package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
