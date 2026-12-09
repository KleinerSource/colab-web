package server

import (
	"bytes"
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
)

func newJasnaKeysTestServer(t *testing.T) (*Server, *config.Store, *jasna.Manager, *eventlog.Store) {
	t.Helper()
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	t.Cleanup(svc.Shutdown)

	evLog := eventlog.NewStore(filepath.Join(tmp, "events.json"), 100)
	t.Cleanup(evLog.Shutdown)

	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	t.Cleanup(jasnaMgr.Shutdown)

	srv := New(Options{
		Store:    store,
		ColabSvc: svc,
		EventLog: evLog,
		Jasna:    jasnaMgr,
	})
	return srv, store, jasnaMgr, evLog
}

func doJSONReq(t *testing.T, srv *Server, method, target string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var bodyBytes []byte
	if payload != nil {
		var err error
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, target, bytes.NewReader(bodyBytes))
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestJasnaKeysCRUDSecurityAndEvents(t *testing.T) {
	srv, store, mgr, evLog := newJasnaKeysTestServer(t)

	const secretA = "JSN-LIVE-SECRET-AAAABBBB-9911"
	const secretB = "JSN-LIVE-SECRET-CCCCDDDD-8822"
	const secretC = "JSN-LIVE-SECRET-EEEEFFFF-7733"

	// 1. Create single key -> 201 and never leak plaintext
	rec := doJSONReq(t, srv, http.MethodPost, "/api/jasna/keys", map[string]any{
		"name":         "Key-Alpha",
		"license_code": secretA,
		"notes":        "primary cluster",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating key, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretA) {
		t.Fatalf("plaintext license_code leaked in POST /api/jasna/keys response")
	}
	var createResp struct {
		Key      jasna.JasnaKeyStatus    `json:"key"`
		Snapshot jasna.JasnaKeysSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	if createResp.Key.ID == "" || createResp.Key.Name != "Key-Alpha" || createResp.Key.MaskedCode == "" {
		t.Fatalf("unexpected created key payload: %+v", createResp.Key)
	}

	// 2. Duplicate creation -> 409 Conflict
	dupRec := doJSONReq(t, srv, http.MethodPost, "/api/jasna/keys", map[string]any{
		"name":         "Key-Alpha-Dup",
		"license_code": secretA,
	})
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate key, got %d: %s", dupRec.Code, dupRec.Body.String())
	}

	// 3. Batch import (1 duplicate + 2 valid + 1 blank)
	batchRec := doJSONReq(t, srv, http.MethodPost, "/api/jasna/keys", map[string]any{
		"items": []map[string]any{
			{"name": "Dup-A", "license_code": secretA},
			{"name": "Key-Beta", "license_code": secretB},
			{"name": "Key-Gamma", "license_code": secretC},
			{"name": "Empty", "license_code": "   "},
		},
	})
	if batchRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on batch import, got %d: %s", batchRec.Code, batchRec.Body.String())
	}
	batchBody := batchRec.Body.String()
	for _, s := range []string{secretA, secretB, secretC} {
		if strings.Contains(batchBody, s) {
			t.Fatalf("plaintext secret %q leaked in batch response", s)
		}
	}
	var batchParsed struct {
		Created    int                     `json:"created"`
		Duplicates int                     `json:"duplicates"`
		Invalid    int                     `json:"invalid"`
		Snapshot   jasna.JasnaKeysSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(batchRec.Body.Bytes(), &batchParsed); err != nil {
		t.Fatal(err)
	}
	if batchParsed.Created != 2 || batchParsed.Duplicates != 1 || batchParsed.Invalid != 1 {
		t.Fatalf("unexpected batch counts: %+v", batchParsed)
	}
	if batchParsed.Snapshot.Summary.TotalKeys != 3 || batchParsed.Snapshot.Summary.TotalProcessCapacity != 9 {
		t.Fatalf("unexpected summary after batch import: %+v", batchParsed.Snapshot.Summary)
	}

	// 4. GET /api/jasna/keys must never expose plaintext
	listRec := doJSONReq(t, srv, http.MethodGet, "/api/jasna/keys", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /api/jasna/keys, got %d", listRec.Code)
	}
	for _, s := range []string{secretA, secretB, secretC} {
		if strings.Contains(listRec.Body.String(), s) {
			t.Fatalf("plaintext secret leaked in GET /api/jasna/keys")
		}
	}

	// 5. PUT /api/jasna/keys/{id}
	disabled := false
	updRec := doJSONReq(t, srv, http.MethodPut, "/api/jasna/keys/"+createResp.Key.ID, map[string]any{
		"name":    "Key-Alpha-Renamed",
		"enabled": disabled,
	})
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 PUT /api/jasna/keys/{id}, got %d: %s", updRec.Code, updRec.Body.String())
	}

	// 6. Delete while an active task uses the key -> 409 Conflict
	_, err := store.UpdateLocalNode(func(ln *config.LocalNodeConfig) {
		ln.Enabled = true
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.GetKeyStore().RecordActivation(createResp.Key.ID, config.LocalNodeKey, "Local", time.Now())
	mgr.SeedOverviewForTest(config.LocalNodeKey, &jasna.DeviceOverview{
		Session: config.LocalNodeKey,
		Tasks: []jasna.TaskStatus{
			{ID: "jasna_11112222", Stage: "encoding", KeyID: createResp.Key.ID},
		},
	})
	delBusyRec := doJSONReq(t, srv, http.MethodDelete, "/api/jasna/keys/"+createResp.Key.ID, nil)
	if delBusyRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting active key, got %d: %s", delBusyRec.Code, delBusyRec.Body.String())
	}

	// Clear active task -> DELETE succeeds (200)
	mgr.SeedOverviewForTest(config.LocalNodeKey, &jasna.DeviceOverview{
		Session: config.LocalNodeKey,
	})
	delOKRec := doJSONReq(t, srv, http.MethodDelete, "/api/jasna/keys/"+createResp.Key.ID, nil)
	if delOKRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting idle key, got %d: %s", delOKRec.Code, delOKRec.Body.String())
	}

	// 7. Verify EventLog never contains plaintext keys
	logs := evLog.Query(eventlog.QueryFilter{Limit: 100})
	rawLogs, _ := json.Marshal(logs)
	for _, s := range []string{secretA, secretB, secretC} {
		if strings.Contains(string(rawLogs), s) {
			t.Fatalf("plaintext key leaked in event logs: %s", string(rawLogs))
		}
	}
}

func TestJasnaKeysBatchActivateDryRunAndMaxConcurrentCap(t *testing.T) {
	srv, store, mgr, _ := newJasnaKeysTestServer(t)

	_, err := store.Update(func(c *config.AppConfig) {
		c.LocalNode.Enabled = true
		c.SSHNodes = []config.SSHNodeConfig{
			{ID: "ssh1", Name: "Node-1", Host: "10.0.0.1", Enabled: true},
			{ID: "ssh2", Name: "Node-2", Host: "10.0.0.2", Enabled: true},
			{ID: "ssh3", Name: "Node-3", Host: "10.0.0.3", Enabled: true},
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = mgr.GetKeyStore().Add(jasna.CreateJasnaKeyInput{
		Name:        "Pool-Key-1",
		LicenseCode: "JSN-DRYRUN-KEY-0001",
	})
	if err != nil {
		t.Fatal(err)
	}

	dryRec := doJSONReq(t, srv, http.MethodPost, "/api/jasna/keys/batch-activate", map[string]any{
		"nodes":   []string{"local", "ssh::ssh1", "ssh::ssh2", "ssh::ssh3"},
		"dry_run": true,
	})
	if dryRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on batch-activate dry_run, got %d: %s", dryRec.Code, dryRec.Body.String())
	}
	var dryResp jasna.BatchActivateKeysResponse
	if err := json.Unmarshal(dryRec.Body.Bytes(), &dryResp); err != nil {
		t.Fatal(err)
	}
	if len(dryResp.Plan) != 4 {
		t.Fatalf("expected 4 plan items, got %d", len(dryResp.Plan))
	}
	activateCount := 0
	overflowCount := 0
	for _, item := range dryResp.Plan {
		if item.Action == "activate" {
			activateCount++
		} else if item.Action == "skip_quota_exceeded" {
			overflowCount++
		}
	}
	if activateCount != 4 || overflowCount != 0 {
		t.Fatalf("expected all 4 nodes activated onto 1 key (devices unlimited; concurrency capped at 3), got activate=%d overflow=%d", activateCount, overflowCount)
	}

	// Verify session jasna config allows max_concurrent up to 24 (not capped at 3)
	cfgRec := doJSONReq(t, srv, http.MethodPut, "/api/sessions/local/jasna/config", map[string]any{
		"max_concurrent": 9,
	})
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating local max_concurrent=9, got %d: %s", cfgRec.Code, cfgRec.Body.String())
	}
	if store.Get().LocalNode.MaxConcurrent != 9 {
		t.Fatalf("expected persisted LocalNode.MaxConcurrent=9, got %d", store.Get().LocalNode.MaxConcurrent)
	}

	// Over-limit max_concurrent clamps at config.MaxNodeConcurrent (24)
	cfgOver := doJSONReq(t, srv, http.MethodPut, "/api/sessions/local/jasna/config", map[string]any{
		"max_concurrent": 99,
	})
	if cfgOver.Code != http.StatusOK {
		t.Fatalf("expected 200 updating local max_concurrent=99, got %d", cfgOver.Code)
	}
	if store.Get().LocalNode.MaxConcurrent != config.MaxNodeConcurrent {
		t.Fatalf("expected clamped LocalNode.MaxConcurrent=%d, got %d", config.MaxNodeConcurrent, store.Get().LocalNode.MaxConcurrent)
	}
}

func TestJasnaKeysManualRemainingQuotaAPI(t *testing.T) {
	srv, _, _, _ := newJasnaKeysTestServer(t)

	// Invalid max_slots must return 400
	badRec := doJSONReq(t, srv, http.MethodPost, "/api/jasna/keys", map[string]any{
		"name":         "BadQuota",
		"license_code": "JSN-BAD-QUOTA-1",
		"max_slots":    4,
	})
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for max_slots=4, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// Create key with max_slots=1 (2 external activations)
	createRec := doJSONReq(t, srv, http.MethodPost, "/api/jasna/keys", map[string]any{
		"name":         "SharedKey",
		"license_code": "JSN-SHARED-QUOTA-1",
		"max_slots":    1,
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating 1-slot key, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var createResp struct {
		Key      jasna.JasnaKeyStatus    `json:"key"`
		Snapshot jasna.JasnaKeysSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	if createResp.Key.MaxSlots != 1 || createResp.Key.ExternalUsedSlots != 2 || createResp.Snapshot.Summary.TotalProcessCapacity != 1 {
		t.Fatalf("unexpected 1-slot response: key=%+v summary=%+v", createResp.Key, createResp.Snapshot.Summary)
	}

	// Update max_slots to 0 -> full & capacity 0
	updZero := doJSONReq(t, srv, http.MethodPut, "/api/jasna/keys/"+createResp.Key.ID, map[string]any{
		"max_slots": 0,
	})
	if updZero.Code != http.StatusOK {
		t.Fatalf("expected 200 updating max_slots=0, got %d: %s", updZero.Code, updZero.Body.String())
	}
	var updResp struct {
		Key      jasna.JasnaKeyStatus    `json:"key"`
		Snapshot jasna.JasnaKeysSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(updZero.Body.Bytes(), &updResp); err != nil {
		t.Fatal(err)
	}
	if updResp.Key.MaxSlots != 0 || updResp.Key.ExternalUsedSlots != 3 || updResp.Key.Status != "full" {
		t.Fatalf("unexpected 0-slot update result: %+v", updResp.Key)
	}
}
