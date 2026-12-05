package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/jobs"
)

func TestCreateSessionRestrictedByAccountTier(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(config.AccountProfile{
		ID:       "acc_pro",
		Name:     "ProPlus账号",
		Enabled:  true,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	svc.SetTierFetcher(func(_ context.Context, acc config.AccountProfile, _ bool) (colab.AccountTierInfo, bool, error) {
		if acc.ID == "acc_pro" {
			return colab.AccountTierInfo{
				SubscriptionTier:       colab.SubscriptionTierProPlus,
				SubscriptionTierSource: colab.TierSourcePublicAPI,
				EligibleGPUs:           []string{"H100", "A100", "L4", "T4"},
				EligibleTPUs:           []string{"V6E1", "V5E1"},
			}, false, nil
		}
		return colab.AccountTierInfo{
			SubscriptionTier:       colab.SubscriptionTierFree,
			SubscriptionTierSource: colab.TierSourceCCUInfo,
			EligibleGPUs:           []string{"T4"},
			IneligibleGPUs:         []string{"H100", "A100", "L4"},
		}, true, nil
	})

	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	srv := New(Options{
		Store:    store,
		ColabSvc: svc,
		Jobs:     jm,
	})

	postCreate := func(payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Free account cannot create A100
	if rec := postCreate(map[string]any{"account_id": "default", "name": "free-a100", "gpu": "A100"}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for A100 on free account, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Free account cannot create High-RAM T4
	if rec := postCreate(map[string]any{"account_id": "default", "name": "free-t4hm", "gpu": "T4", "high_mem": true}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for High-RAM T4 on free account, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Free account CAN create standard T4
	if rec := postCreate(map[string]any{"account_id": "default", "name": "free-t4", "gpu": "T4", "high_mem": false}); rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for standard T4 on free account, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Pro+ account CAN create High-RAM H100
	if rec := postCreate(map[string]any{"account_id": "acc_pro", "name": "pro-h100", "gpu": "H100", "high_mem": true}); rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for High-RAM H100 on pro_plus account, got %d (%s)", rec.Code, rec.Body.String())
	}
}
