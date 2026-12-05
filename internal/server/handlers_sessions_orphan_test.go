package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

func TestOrphanSessionRoutesValidation(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(config.AccountProfile{
		ID:       "acc_jasna",
		Name:     "Jasna账号",
		Enabled:  true,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := colab.NewService(&mockRunner{}, store)
	defer svc.Shutdown()
	srv := New(Options{
		Store:    store,
		ColabSvc: svc,
	})
	h := srv.Handler()

	// 1. Adopt rejects invalid/missing endpoint with 400
	for _, payload := range []map[string]any{
		{"account_id": "acc_jasna", "endpoint": ""},
		{"account_id": "acc_jasna", "endpoint": "bad/endpoint"},
		{"account_id": "acc_jasna", "endpoint": "gpu-t4-s-valid123", "name": "?"},
		{"account_id": "acc_jasna", "endpoint": "gpu-t4-s-valid123", "name": "invalid name with spaces"},
		{"account_id": "acc_jasna", "key": "bad-orphan-key"},
	} {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/orphan/adopt", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/sessions/orphan/adopt with %v expected 400, got %d (%s)", payload, rec.Code, rec.Body.String())
		}
	}

	// 2. Stop rejects invalid/missing endpoint with 400
	for _, payload := range []map[string]any{
		{"account_id": "acc_jasna", "endpoint": ""},
		{"account_id": "acc_jasna", "endpoint": "../escape"},
		{"key": "acc_jasna::not-orphan"},
	} {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/orphan/stop", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/sessions/orphan/stop with %v expected 400, got %d (%s)", payload, rec.Code, rec.Body.String())
		}
	}

	// 3. Test resolveOrphanTarget helper parses orphan key when account/endpoint omitted
	accID, ep, err := resolveOrphanTarget("", "", "acc_ultra::?::gpu-t4-s-unw4b0-c3rbwhmipp2o")
	if err != nil || accID != "acc_ultra" || ep != "gpu-t4-s-unw4b0-c3rbwhmipp2o" {
		t.Fatalf("resolveOrphanTarget failed: acc=%q ep=%q err=%v", accID, ep, err)
	}
}
