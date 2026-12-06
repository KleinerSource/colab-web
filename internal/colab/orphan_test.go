package colab

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

func TestParseOrphanSessionKey(t *testing.T) {
	cases := []struct {
		raw    string
		wantOK bool
		acc    string
		ep     string
	}{
		{"default::?::gpu-t4-s-unw4b0-c3rbwhmipp2o", true, "default", "gpu-t4-s-unw4b0-c3rbwhmipp2o"},
		{"acc_ultra::?::m-s-abc123def", true, "acc_ultra", "m-s-abc123def"},
		{"acc_ultra::orphan::m-s-abc123def", true, "acc_ultra", "m-s-abc123def"},
		{"ACC_1::?::gpu-t4_123.node", true, "acc_1", "gpu-t4_123.node"},
		{"acc_1::my-session", false, "", ""},
		{"my-session", false, "", ""},
		{"acc_1::?::bad/endpoint", false, "", ""},
		{"acc_1::?::a", false, "", ""},
		{"bad account::?::gpu-t4-1234", false, "", ""},
		{"", false, "", ""},
	}
	for _, tc := range cases {
		acc, ep, ok := ParseOrphanSessionKey(tc.raw)
		if ok != tc.wantOK || acc != tc.acc || ep != tc.ep {
			t.Fatalf("ParseOrphanSessionKey(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.raw, acc, ep, ok, tc.acc, tc.ep, tc.wantOK)
		}
	}
}

func setupOrphanTestService(t *testing.T, srv *httptest.Server, runner Runner) (*Service, *config.Store, string) {
	t.Helper()
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	credPath := filepath.Join(tmp, "acc_ultra_creds.json")
	accSessionsPath := filepath.Join(tmp, "acc_ultra_sessions.json")

	credJSON := `{
  "type": "authorized_user",
  "client_id": "test-client",
  "client_secret": "test-secret",
  "refresh_token": "test-refresh"
}`
	if err := os.WriteFile(credPath, []byte(credJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
		ColabBin:          "colab",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	_, err = store.AddAccount(config.AccountProfile{
		ID:                "acc_ultra",
		Name:              "羊村Ultra",
		Enabled:           true,
		AuthType:          config.AuthTypeOAuthManaged,
		CredentialsPath:   credPath,
		SessionConfigPath: accSessionsPath,
		NoProxy:           "127.0.0.1,localhost",
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := NewService(runner, store)
	svc.colabAPIBase = srv.URL
	svc.oauthTokenURL = srv.URL + "/token"
	t.Cleanup(svc.Shutdown)
	return svc, store, accSessionsPath
}

type orphanAdoptMockRunner struct {
	sessionsPath string
}

func (r *orphanAdoptMockRunner) Run(_ context.Context, _ RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		m, _ := loadLocalSessions(r.sessionsPath)
		var lines []string
		for name, st := range m {
			lines = append(lines, "["+name+"] "+st.Endpoint+" | Hardware: T4 | Shape: Standard | Variant: GPU | Status: ACTIVE")
		}
		return RunResult{Stdout: strings.Join(lines, "\n")}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		m, _ := loadLocalSessions(r.sessionsPath)
		var lines []string
		for name, st := range m {
			lines = append(lines, "["+name+"] "+st.Endpoint+" | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE")
		}
		return RunResult{Stdout: strings.Join(lines, "\n")}, nil
	}
	return RunResult{}, nil
}

func (r *orphanAdoptMockRunner) RunStream(_ context.Context, _ RunOptions, _ StreamCallback, _ ...string) (RunResult, error) {
	return RunResult{}, nil
}

func (r *orphanAdoptMockRunner) BuildCommandArgs(args ...string) []string {
	return args
}

func (r *orphanAdoptMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func TestAdoptOrphanSessionHTTP(t *testing.T) {
	const ep = "gpu-t4-s-unw4b0-c3rbwhmipp2o"
	const ep2 = "gpu-l4-s-second-endpoint999"

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-adopt-1",
				"expires_in":   3600,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/tun/m/assignments":
			if r.Header.Get("Authorization") != "Bearer tok-adopt-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(")]}'\n" + `{
  "assignments": [
    {
      "endpoint": "` + ep + `",
      "accelerator": "T4",
      "variant": 1,
      "machineShape": 0,
      "runtimeProxyInfo": {
        "token": "rt-proxy-token-1",
        "tokenExpiresInSeconds": 3600,
        "url": "https://8080-gpu-t4-s-unw4b0.prod.colab.dev"
      }
    },
    {
      "endpoint": "` + ep2 + `",
      "accelerator": "L4",
      "variant": "GPU",
      "machineShape": "HIGH_RAM",
      "runtimeProxyInfo": {
        "token": "rt-proxy-token-2",
        "tokenExpiresInSeconds": 3600,
        "url": "https://8080-gpu-l4-s-second.prod.colab.dev"
      }
    }
  ]
}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()

	runner := &orphanAdoptMockRunner{}
	svc, _, accSessionsPath := setupOrphanTestService(t, apiSrv, runner)
	runner.sessionsPath = accSessionsPath

	ctx := context.Background()

	// 1. Auto-named adoption
	adopted, err := svc.AdoptOrphanSession(ctx, "acc_ultra", ep, "")
	if err != nil {
		t.Fatalf("AdoptOrphanSession auto-name failed: %v", err)
	}
	if adopted.IsOrphan {
		t.Fatalf("expected adopted session IsOrphan=false, got true")
	}
	if adopted.Endpoint != ep || adopted.AccountID != "acc_ultra" {
		t.Fatalf("unexpected adopted session metadata: %+v", adopted)
	}
	if !strings.HasPrefix(adopted.Name, "t4-") || adopted.Key != "acc_ultra::"+adopted.Name {
		t.Fatalf("unexpected adopted name/key: name=%q key=%q", adopted.Name, adopted.Key)
	}

	localMap, err := loadLocalSessions(accSessionsPath)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := localMap[adopted.Name]
	if !ok {
		t.Fatalf("expected %q to be persisted in %s", adopted.Name, accSessionsPath)
	}
	if st.Token != "rt-proxy-token-1" || st.URL != "https://8080-gpu-t4-s-unw4b0.prod.colab.dev" || st.Variant != "GPU" || st.MachineShape != "STANDARD" {
		t.Fatalf("unexpected persisted session state: %+v", st)
	}

	// 2. Idempotent re-adopt of same endpoint
	reAdopted, err := svc.AdoptOrphanSession(ctx, "acc_ultra", ep, "")
	if err != nil {
		t.Fatalf("idempotent re-adopt failed: %v", err)
	}
	if reAdopted.Name != adopted.Name {
		t.Fatalf("expected idempotent name %q, got %q", adopted.Name, reAdopted.Name)
	}

	// 3. Conflicting desired name used by different endpoint returns validation error
	if _, err := svc.AdoptOrphanSession(ctx, "acc_ultra", ep2, adopted.Name); !errors.Is(err, ErrOrphanValidation) {
		t.Fatalf("expected ErrOrphanValidation for duplicate name across different endpoints, got %v", err)
	}

	// 4. Custom name for ep2
	custom, err := svc.AdoptOrphanSession(ctx, "acc_ultra", ep2, "my-l4-node")
	if err != nil {
		t.Fatalf("AdoptOrphanSession custom name failed: %v", err)
	}
	if custom.Name != "my-l4-node" || custom.Key != "acc_ultra::my-l4-node" {
		t.Fatalf("unexpected custom adopted session: %+v", custom)
	}

	// 5. Missing endpoint on server returns ErrOrphanValidation
	if _, err := svc.AdoptOrphanSession(ctx, "acc_ultra", "gpu-t4-nonexistent-999", ""); !errors.Is(err, ErrOrphanValidation) {
		t.Fatalf("expected ErrOrphanValidation for missing server endpoint, got %v", err)
	}
}

func TestStopOrphanSessionHTTPAndStopSessionCompat(t *testing.T) {
	const ep1 = "gpu-t4-s-unw4b0-c3rbwhmipp2o"
	const ep2 = "gpu-t4-s-compat-endpoint123"

	var getCount, postCount atomic.Int32
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-stop-1",
				"expires_in":   3600,
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/tun/m/unassign/"):
			if r.Header.Get("Authorization") != "Bearer tok-stop-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			getCount.Add(1)
			_, _ = w.Write([]byte(")]}'\n" + `{"token":"xsrf-stop-xyz"}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/tun/m/unassign/"):
			if r.Header.Get("Authorization") != "Bearer tok-stop-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-Goog-Colab-Token") != "xsrf-stop-xyz" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("missing xsrf header"))
				return
			}
			postCount.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(")]}'\n{}"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()

	runner := &orphanAdoptMockRunner{}
	svc, _, accSessionsPath := setupOrphanTestService(t, apiSrv, runner)
	runner.sessionsPath = accSessionsPath

	// Seed a stale local session referencing ep1 to verify cleanup on StopOrphanSession.
	if err := upsertLocalSession(accSessionsPath, localSessionState{
		Name:     "stale-ep1",
		Endpoint: ep1,
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	msg, err := svc.StopOrphanSession(ctx, "acc_ultra", ep1)
	if err != nil {
		t.Fatalf("StopOrphanSession failed: %v", err)
	}
	if !strings.Contains(msg, ep1) {
		t.Fatalf("unexpected StopOrphanSession message: %q", msg)
	}
	if HasLocalSession(accSessionsPath, "stale-ep1") {
		t.Fatalf("expected stale-ep1 to be removed after StopOrphanSession")
	}

	// Backward compatibility: Service.StopSession accepts orphan keys.
	orphanKey := FormatOrphanSessionKey("acc_ultra", ep2)
	msg2, err := svc.StopSession(ctx, orphanKey)
	if err != nil {
		t.Fatalf("StopSession with orphan key failed: %v", err)
	}
	if !strings.Contains(msg2, ep2) {
		t.Fatalf("unexpected StopSession orphan message: %q", msg2)
	}

	if getCount.Load() != 2 || postCount.Load() != 2 {
		t.Fatalf("expected 2 GET + 2 POST unassign calls, got get=%d post=%d", getCount.Load(), postCount.Load())
	}
}

func TestReconcileProvisionedSessionAdoptsOnlyNewMatchingOrphan(t *testing.T) {
	const (
		epPreExisting = "gpu-g4-s-existing-orphan-111"
		epManaged     = "gpu-g4-s-managed-local-222"
		epMismatch    = "gpu-t4-s-new-mismatch-333"
		epNewG4       = "gpu-g4-s-new-orphan-444"
	)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-reconcile-1",
				"expires_in":   3600,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/tun/m/assignments":
			_, _ = w.Write([]byte(")]}'\n" + `{
  "assignments": [
    {
      "endpoint": "` + epPreExisting + `",
      "accelerator": "G4",
      "variant": 1,
      "machineShape": 0,
      "runtimeProxyInfo": {"token": "t1", "tokenExpiresInSeconds": 3600, "url": "https://ep1.prod.colab.dev"}
    },
    {
      "endpoint": "` + epManaged + `",
      "accelerator": "G4",
      "variant": 1,
      "machineShape": 0,
      "runtimeProxyInfo": {"token": "t2", "tokenExpiresInSeconds": 3600, "url": "https://ep2.prod.colab.dev"}
    },
    {
      "endpoint": "` + epMismatch + `",
      "accelerator": "T4",
      "variant": 1,
      "machineShape": 0,
      "runtimeProxyInfo": {"token": "t3", "tokenExpiresInSeconds": 3600, "url": "https://ep3.prod.colab.dev"}
    },
    {
      "endpoint": "` + epNewG4 + `",
      "accelerator": "G4",
      "variant": 1,
      "machineShape": 0,
      "runtimeProxyInfo": {"token": "rt-new-g4", "tokenExpiresInSeconds": 3600, "url": "https://ep4.prod.colab.dev"}
    }
  ]
}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()

	runner := &orphanAdoptMockRunner{}
	svc, _, accSessionsPath := setupOrphanTestService(t, apiSrv, runner)
	runner.sessionsPath = accSessionsPath

	if err := upsertLocalSession(accSessionsPath, localSessionState{
		Name:        "existing-g4",
		Endpoint:    epManaged,
		Accelerator: "G4",
		Variant:     "GPU",
	}); err != nil {
		t.Fatal(err)
	}

	baseline := map[string]struct{}{
		epPreExisting: {},
	}
	ctx := context.Background()
	info, adopted, err := svc.ReconcileProvisionedSession(ctx, CreateSessionRequest{
		AccountID: "acc_ultra",
		GPU:       "G4",
	}, baseline, "e14207")
	if err != nil {
		t.Fatalf("ReconcileProvisionedSession failed: %v", err)
	}
	if !adopted || info == nil {
		t.Fatalf("expected new matching G4 orphan to be adopted")
	}
	if info.Endpoint != epNewG4 || info.Name != "e14207" || info.Key != "acc_ultra::e14207" || info.IsOrphan {
		t.Fatalf("unexpected adopted SessionInfo: %+v", info)
	}
	if info.CreatedAt == nil || info.CreatedAt.IsZero() {
		t.Fatalf("expected reconciled session to record non-zero CreatedAt")
	}
	if histTS, ok := FindSessionCreatedAt(filepath.Dir(accSessionsPath), "e14207", epNewG4); !ok || histTS.IsZero() {
		t.Fatalf("expected session_created history record for reconciled session, ok=%v ts=%v", ok, histTS)
	}
	if !HasLocalSession(accSessionsPath, "e14207") {
		t.Fatalf("expected e14207 to be written to %s", accSessionsPath)
	}
	url, tok, ok := GetLocalSessionProxy(accSessionsPath, "e14207")
	if !ok || url != "https://ep4.prod.colab.dev" || tok != "rt-new-g4" {
		t.Fatalf("unexpected saved local proxy info: ok=%v url=%q tok=%q", ok, url, tok)
	}

	// Second call must NOT re-adopt or touch pre-existing/mismatched endpoints.
	info2, adopted2, err := svc.ReconcileProvisionedSession(ctx, CreateSessionRequest{
		AccountID: "acc_ultra",
		GPU:       "G4",
	}, baseline, "e99999")
	if err != nil {
		t.Fatalf("second ReconcileProvisionedSession failed: %v", err)
	}
	if adopted2 || info2 != nil {
		t.Fatalf("expected no second adoption, got adopted=%v info=%+v", adopted2, info2)
	}
}

func TestBackfillSessionCreatedAtFromUptime(t *testing.T) {
	runner := &orphanAdoptMockRunner{}
	svc, _, accSessionsPath := setupOrphanTestService(t, httptest.NewServer(http.NotFoundHandler()), runner)
	const ep = "gpu-l4-s-backfill-517"
	if err := upsertLocalSession(accSessionsPath, localSessionState{
		Name:         "517f47",
		Endpoint:     ep,
		Variant:      "GPU",
		Accelerator:  "L4",
		MachineShape: "STANDARD",
	}); err != nil {
		t.Fatal(err)
	}

	// Reject non-Colab keys and out-of-range uptimes.
	if svc.BackfillSessionCreatedAtFromUptime("local", 120, time.Now()) {
		t.Fatalf("expected local node key to be rejected")
	}
	if svc.BackfillSessionCreatedAtFromUptime("ssh::srv_1", 120, time.Now()) {
		t.Fatalf("expected ssh node key to be rejected")
	}
	if svc.BackfillSessionCreatedAtFromUptime("acc_ultra::517f47", 0, time.Now()) {
		t.Fatalf("expected non-positive uptime to be rejected")
	}
	if svc.BackfillSessionCreatedAtFromUptime("acc_ultra::517f47", float64(31*3600), time.Now()) {
		t.Fatalf("expected excessive uptime (>30h) to be rejected")
	}

	observed := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	if !svc.BackfillSessionCreatedAtFromUptime("acc_ultra::517f47", 600, observed) {
		t.Fatalf("expected uptime backfill to succeed")
	}
	want := observed.Add(-600 * time.Second)
	resolved := svc.resolveSessionCreatedAt("acc_ultra", "517f47", ep)
	if resolved == nil || !resolved.Equal(want) {
		t.Fatalf("expected resolved CreatedAt=%v, got %v", want, resolved)
	}
	histTS, ok := FindSessionCreatedAt(filepath.Dir(accSessionsPath), "517f47", ep)
	if !ok || !histTS.Equal(want) {
		t.Fatalf("expected persisted history CreatedAt=%v, got %v (ok=%v)", want, histTS, ok)
	}

	// Enriching cached SessionInfo without CreatedAt should populate it from cache immediately.
	sess := SessionInfo{
		Key:       "acc_ultra::517f47",
		AccountID: "acc_ultra",
		Name:      "517f47",
		Endpoint:  ep,
	}
	svc.enrichSessionWithActivity(&sess)
	if sess.CreatedAt == nil || !sess.CreatedAt.Equal(want) {
		t.Fatalf("expected enrichSessionWithActivity to populate CreatedAt=%v, got %v", want, sess.CreatedAt)
	}

	// Subsequent backfill calls must NOT overwrite existing authoritative record.
	if svc.BackfillSessionCreatedAtFromUptime("acc_ultra::517f47", 120, observed.Add(time.Hour)) {
		t.Fatalf("expected duplicate backfill to return false and preserve existing record")
	}
	if still := svc.resolveSessionCreatedAt("acc_ultra", "517f47", ep); still == nil || !still.Equal(want) {
		t.Fatalf("expected original CreatedAt=%v to remain unchanged, got %v", want, still)
	}
}
