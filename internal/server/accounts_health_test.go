package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/telemetry"
	"jasna-studio/internal/terminal"
)

func TestHealthAndAccountsReadyCount(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	fakeAppData := filepath.Join(tmp, "appdata")
	if err := os.MkdirAll(fakeHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fakeAppData, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("APPDATA", fakeAppData)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Telemetry: telemetry.NewCollector(runner, store),
		Terminal:  terminal.NewBridge(runner, store, nil),
	})

	// 1. Initially, no default credentials exist -> credentials_set must be false & ready count 0.
	reqAcc := httptest.NewRequest(http.MethodGet, "/api/accounts", nil)
	recAcc := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAcc, reqAcc)
	if recAcc.Code != http.StatusOK {
		t.Fatalf("GET /api/accounts failed: %d %s", recAcc.Code, recAcc.Body.String())
	}
	var accResp struct {
		Accounts []AccountSummary `json:"accounts"`
	}
	if err := json.Unmarshal(recAcc.Body.Bytes(), &accResp); err != nil {
		t.Fatal(err)
	}
	if len(accResp.Accounts) != 1 || accResp.Accounts[0].CredentialsSet {
		t.Fatalf("expected 1 default account with credentials_set=false, got %+v", accResp.Accounts)
	}

	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	recHealth := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("GET /api/health failed: %d %s", recHealth.Code, recHealth.Body.String())
	}
	var healthResp struct {
		ColabReadyAccountCount int `json:"colab_ready_account_count"`
	}
	if err := json.Unmarshal(recHealth.Body.Bytes(), &healthResp); err != nil {
		t.Fatal(err)
	}
	if healthResp.ColabReadyAccountCount != 0 {
		t.Fatalf("expected colab_ready_account_count=0, got %d", healthResp.ColabReadyAccountCount)
	}

	// 2. Add a managed ADC account with a real credential file -> ready count becomes 1.
	credFile := filepath.Join(tmp, "adc_work.json")
	if err := os.WriteFile(credFile, []byte(`{"type":"authorized_user","refresh_token":"rt"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAccount(config.AccountProfile{
		ID:              "work",
		Name:            "Work",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: credFile,
	}); err != nil {
		t.Fatal(err)
	}

	recHealth2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recHealth2, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if err := json.Unmarshal(recHealth2.Body.Bytes(), &healthResp); err != nil {
		t.Fatal(err)
	}
	if healthResp.ColabReadyAccountCount != 1 {
		t.Fatalf("expected colab_ready_account_count=1 after adding ADC account, got %d", healthResp.ColabReadyAccountCount)
	}

	// 3. Create colab-cli token.json for default account -> default becomes ready (count = 2).
	cliDir := store.ResolveColabConfigDir()
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliDir, "token.json"), []byte(`{"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	recHealth3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recHealth3, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if err := json.Unmarshal(recHealth3.Body.Bytes(), &healthResp); err != nil {
		t.Fatal(err)
	}
	if healthResp.ColabReadyAccountCount != 2 {
		t.Fatalf("expected colab_ready_account_count=2 with default token.json, got %d", healthResp.ColabReadyAccountCount)
	}
}
