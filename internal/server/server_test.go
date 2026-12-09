package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/telemetry"
	"jasna-studio/internal/terminal"
	"jasna-studio/internal/version"
	"github.com/coder/websocket"
)

type mockRunner struct{}

func (m *mockRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *mockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (m *mockRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) == 0 {
		return colab.RunResult{}, nil
	}
	switch args[0] {
	case "sessions":
		return colab.RunResult{Stdout: "[dev1] m-s-123 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	case "status":
		return colab.RunResult{Stdout: "[dev1] m-s-123 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	case "usage":
		return colab.RunResult{Stdout: "Current balance: 120.50 compute units\nUsage rate: 1.50/hr\nActive assignments: 1\n"}, nil
	case "version":
		return colab.RunResult{Stdout: "Version: 0.8.0\n"}, nil
	}
	return colab.RunResult{}, nil
}

func (m *mockRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return m.Run(ctx, opts, args...)
}

func TestServerSecurityAndSessionsRedaction(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	rawSessions := `{
  "dev1": {
    "name": "dev1",
    "token": "SUPER_SECRET_PROXY_TOKEN_NEVER_LEAK",
    "url": "https://colab.example/tun/m/m-s-123",
    "endpoint": "m-s-123",
    "variant": "GPU",
    "accelerator": "T4",
    "machine_shape": "STANDARD",
    "kernel_id": "kern-1",
    "session_id": "sess-1"
  }
}`
	if err := os.WriteFile(sessFile, []byte(rawSessions), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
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
		AuthToken: "secret-123",
	})

	// 1. Unauthenticated request must return 401
	req := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. Authenticated /api/sessions must return 200 and NEVER leak token
	req = httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with token, got %d (%s)", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	if strings.Contains(bodyStr, "SUPER_SECRET_PROXY_TOKEN_NEVER_LEAK") {
		t.Fatalf("token leaked in /api/sessions response!")
	}

	var parsed struct {
		Sessions []colab.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Sessions) != 1 || parsed.Sessions[0].KernelID != "kern-1" {
		t.Fatalf("unexpected sessions payload: %+v", parsed.Sessions)
	}

	// 3. Invalid session name rejected
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/..bad/stop", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("expected invalid session name to fail")
	}

	// 4. SPA module routes return HTTP 200 HTML (even on direct refresh)
	for _, route := range []string{"/", "/dashboard", "/devices", "/jasna", "/jobs", "/workbench?session=dev1", "/files", "/terminal", "/packages", "/history", "/settings"} {
		req = httptest.NewRequest(http.MethodGet, route, nil)
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
			t.Fatalf("expected SPA HTML 200 for route %s, got %d", route, rec.Code)
		}
	}

	// 4.5 /api/health returns app_version matching version.Version
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"app_version":"`+version.Version+`"`) {
		t.Fatalf("expected /api/health to report app_version %q, got %d %s", version.Version, rec.Code, rec.Body.String())
	}

	// 5. Telegram Bot Token must NEVER leak in GET /api/settings and must be preserved when omitted on PUT
	putBody := `{"auth_mode":"oauth2","alert_low_balance":50,"colab_runtime_hours_pro":3.5,"colab_runtime_hours_pro_plus":22.5,"auto_refresh_sec":30,"telegram":{"enabled":true,"bot_token":"123456:SECRET_BOT_TOKEN_XYZ","chat_id":"777","notify_device_ready":true}}`
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(putBody))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "SECRET_BOT_TOKEN_XYZ") {
		t.Fatalf("bot token leaked in PUT /api/settings response!")
	}
	if store.Get().ColabRuntimeHoursPro != 3.5 || store.Get().ColabRuntimeHoursProPlus != 22.5 {
		t.Fatalf("expected configured colab runtime hours (3.5, 22.5), got (%v, %v)", store.Get().ColabRuntimeHoursPro, store.Get().ColabRuntimeHoursProPlus)
	}

	// Invalid runtime hours must return 400.
	for _, invalidBody := range []string{
		`{"auth_mode":"oauth2","colab_runtime_hours_pro":0.1}`,
		`{"auth_mode":"oauth2","colab_runtime_hours_pro_plus":100}`,
	} {
		req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(invalidBody))
		req.Header.Set("Authorization", "Bearer secret-123")
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid runtime hours %s, got %d %s", invalidBody, rec.Code, rec.Body.String())
		}
	}

	// Subsequent PUT without bot_token or runtime hours must preserve the stored values
	putBody2 := `{"auth_mode":"oauth2","alert_low_balance":60,"auto_refresh_sec":30,"telegram":{"enabled":true,"bot_token":"","chat_id":"777","notify_device_ready":true}}`
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(putBody2))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second PUT /api/settings failed: %d", rec.Code)
	}
	if store.Get().Telegram.BotToken != "123456:SECRET_BOT_TOKEN_XYZ" {
		t.Fatalf("expected stored bot token to be preserved, got %q", store.Get().Telegram.BotToken)
	}
	if store.Get().ColabRuntimeHoursPro != 3.5 || store.Get().ColabRuntimeHoursProPlus != 22.5 {
		t.Fatalf("expected stored colab runtime hours to be preserved when omitted, got (%v, %v)", store.Get().ColabRuntimeHoursPro, store.Get().ColabRuntimeHoursProPlus)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "SECRET_BOT_TOKEN_XYZ") || !strings.Contains(rec.Body.String(), `"telegram_token_set":true`) {
		t.Fatalf("GET /api/settings leaked token or missing telegram_token_set: %s", rec.Body.String())
	}

	// 6. Neither Jasna license_code nor global rclone_config is EVER persisted or leaked
	jasnaPut := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-undistilled","license_code":"JASNA-LIVE-KEY-9876","rclone_config":"[gdrive]\ntoken=RCLONE_SECRET_ABC"}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPut))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/jasna/config failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "JASNA-LIVE-KEY-9876") || strings.Contains(rec.Body.String(), "RCLONE_SECRET_ABC") || !strings.Contains(rec.Body.String(), `"license_set":false`) || !strings.Contains(rec.Body.String(), `"rclone_config_set":false`) {
		t.Fatalf("jasna secret leaked or unexpected flags in PUT /api/jasna/config response: %s", rec.Body.String())
	}

	jasnaPut2 := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-4step","license_code":"","rclone_config":""}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPut2))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second PUT /api/jasna/config failed: %d", rec.Code)
	}
	if store.Get().Jasna.LicenseCode != "" || store.Get().Jasna.RcloneConfig != "" || store.Get().Jasna.UploadSuffix != ".bin" || !store.Get().Jasna.AutoUpgradeWorker {
		t.Fatalf("expected neither license_code nor rclone_config stored, upload_suffix=.bin preserved, and auto_upgrade_worker=true preserved, got %+v", store.Get().Jasna)
	}

	// Explicit auto_upgrade_worker=false persists and can be switched back without losing existing setting when omitted
	jasnaPutManual := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-4step","auto_upgrade_worker":false}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPutManual))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || store.Get().Jasna.AutoUpgradeWorker {
		t.Fatalf("expected explicit auto_upgrade_worker=false persisted, got code=%d flag=%v", rec.Code, store.Get().Jasna.AutoUpgradeWorker)
	}

	// Custom upload_suffix normalization, explicit empty string preservation, and invalid suffix rejection
	jasnaPutCustom := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-4step","upload_suffix":"dat"}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPutCustom))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || store.Get().Jasna.UploadSuffix != ".dat" {
		t.Fatalf("expected custom upload_suffix normalized to .dat, got code=%d suffix=%q body=%s", rec.Code, store.Get().Jasna.UploadSuffix, rec.Body.String())
	}

	jasnaPutEmpty := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-4step","upload_suffix":""}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPutEmpty))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || store.Get().Jasna.UploadSuffix != "" {
		t.Fatalf("expected explicit empty upload_suffix persisted, got code=%d suffix=%q body=%s", rec.Code, store.Get().Jasna.UploadSuffix, rec.Body.String())
	}

	jasnaPutInvalid := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-4step","upload_suffix":"../bad"}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPutInvalid))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid upload_suffix, got %d %s", rec.Code, rec.Body.String())
	}

	// Task presets with input_dir / output_dir / drive_dest round-trip & validation
	jasnaPutPresets := `{"jasna_root":"/root/jasna-pipeline","default_model":"ltx-undistilled","task_presets":[{"id":"p_dir","name":"目录预设","mode":"run","input_source":"dir","input_dir":"/content/in/","output_dir":"/content/out/","model":"ltx-undistilled","output_format":"mp4","codec":"hevc","cq":20,"ltx_overlap":17,"ltx_vae_encoder":"auto","ltx_vae_decoder":"auto","upscale":"none","upscale_height":1080,"auto_upload":false,"upload_mode":"drive_mount","upload_suffix":"","drive_dest":"/content/drive/MyDrive/CustomDir"}]}`
	req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(jasnaPutPresets))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/jasna/config with presets failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/jasna/config", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/jasna/config failed: %d %s", rec.Code, rec.Body.String())
	}
	gotPresets := store.Get().Jasna.TaskPresets
	if len(gotPresets) != 1 || gotPresets[0].InputDir != "/content/in" || gotPresets[0].OutputDir != "/content/out" ||
		gotPresets[0].DriveDest != "/content/drive/MyDrive/CustomDir" || gotPresets[0].AutoUpload || gotPresets[0].UploadSuffix != "" {
		t.Fatalf("unexpected persisted presets after GET/PUT: %+v body=%s", gotPresets, rec.Body.String())
	}

	for _, badPresetBody := range []string{
		`{"jasna_root":"/root/jasna-pipeline","task_presets":[{"id":"p1","name":"bad-suffix","upload_suffix":"../bad"}]}`,
		`{"jasna_root":"/root/jasna-pipeline","task_presets":[{"id":"p2","name":"bad-indir","input_source":"dir","input_dir":"relative/dir"}]}`,
		`{"jasna_root":"/root/jasna-pipeline","task_presets":[{"id":"p3","name":"root-outdir","input_source":"dir","input_dir":"/content/in","output_dir":"/"}]}`,
		`{"jasna_root":"/root/jasna-pipeline","task_presets":[{"id":"p4","name":"same-dir","input_source":"dir","input_dir":"/content/in","output_dir":"/content/in/"}]}`,
	} {
		req = httptest.NewRequest(http.MethodPut, "/api/jasna/config", strings.NewReader(badPresetBody))
		req.Header.Set("Authorization", "Bearer secret-123")
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid preset payload %s, got %d %s", badPresetBody, rec.Code, rec.Body.String())
		}
	}

	// 7. SSH Pool status & disconnect endpoints
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/dev1/ssh-pool", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"active":false`) {
		t.Fatalf("GET /ssh-pool failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/sessions/dev1/ssh-pool/disconnect", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /ssh-pool/disconnect failed: %d %s", rec.Code, rec.Body.String())
	}

	// Non-Colab nodes (ssh & local) must never expose single-tunnel multiplexing limits or release state
	for _, nonColabKey := range []string{"ssh::gpu1", "local::host"} {
		req = httptest.NewRequest(http.MethodGet, "/api/sessions/"+nonColabKey+"/ssh-pool", nil)
		req.Header.Set("Authorization", "Bearer secret-123")
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"active":false`) || !strings.Contains(rec.Body.String(), `"active_channels":0`) {
			t.Fatalf("GET non-colab /ssh-pool (%s) failed: %d %s", nonColabKey, rec.Code, rec.Body.String())
		}

		req = httptest.NewRequest(http.MethodPost, "/api/sessions/"+nonColabKey+"/ssh-pool/disconnect", nil)
		req.Header.Set("Authorization", "Bearer secret-123")
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"disconnected":false`) {
			t.Fatalf("POST non-colab /ssh-pool/disconnect (%s) failed: %d %s", nonColabKey, rec.Code, rec.Body.String())
		}
	}
}

func TestTerminalWebSocketUpgrade(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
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
		AuthToken: "secret-123",
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http")

	// 1. Unauthenticated WebSocket attempt must be rejected with 401
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, respUnauth, err := websocket.Dial(ctx, wsBase+"/ws/terminal/dev1?autoKey=0", nil)
	if err == nil {
		t.Fatalf("expected unauthenticated websocket dial to fail")
	}
	if respUnauth == nil || respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated ws dial, got %+v (err=%v)", respUnauth, err)
	}

	// 2. Authenticated WebSocket must upgrade with HTTP 101 through loggingMiddleware + authMiddleware
	conn, resp, err := websocket.Dial(ctx, wsBase+"/ws/terminal/dev1?token=secret-123&autoKey=0", nil)
	if err != nil {
		t.Fatalf("expected websocket upgrade to succeed through middleware, got err=%v resp=%+v", err, resp)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("expected HTTP 101 Switching Protocols, got %d", resp.StatusCode)
	}

	// Verify we can read the bridge's protection message for missing session without hijack failure
	_, msg, readErr := conn.Read(ctx)
	if readErr != nil {
		t.Fatalf("failed reading initial ws message: %v", readErr)
	}
	msgText := string(msg)
	if !strings.Contains(msgText, "已不存在") || !strings.Contains(msgText, "已拦截本次连接") {
		t.Fatalf("expected session-missing protection message, got %q", msgText)
	}
}

func TestSettingsProxyValidationAndTestEndpoint(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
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
		AuthToken: "secret-123",
	})

	// 1. Invalid proxy URL without scheme is rejected with 400
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","http_proxy":"127.0.0.1:7890"}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing proxy scheme, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Invalid port is rejected with 400
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","https_proxy":"http://127.0.0.1:99999"}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid proxy port, got %d %s", rec.Code, rec.Body.String())
	}

	// 3. Valid socks5 proxy persists cleanly
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","http_proxy":"socks5://127.0.0.1:1080","https_proxy":"socks5://127.0.0.1:1080"}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid socks5 proxy, got %d %s", rec.Code, rec.Body.String())
	}
	if store.Get().HTTPProxy != "socks5://127.0.0.1:1080" || store.Get().HTTPSProxy != "socks5://127.0.0.1:1080" {
		t.Fatalf("expected persisted socks5 proxy, got %+v", store.Get())
	}

	// 4. Clearing proxy persists empty strings
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","http_proxy":"","https_proxy":""}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 when clearing proxies, got %d %s", rec.Code, rec.Body.String())
	}
	if store.Get().HTTPProxy != "" || store.Get().HTTPSProxy != "" {
		t.Fatalf("expected cleared proxy fields, got %+v", store.Get())
	}

	// 5. Draft override on /api/settings/test-proxy validates invalid URL with 400
	req = httptest.NewRequest(http.MethodPost, "/api/settings/test-proxy", strings.NewReader(`{"http_proxy":"ftp://127.0.0.1:7890"}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid override proxy on test-proxy, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestJasnaResumeRouteWiring(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Jasna:     jasnaMgr,
		Telemetry: telemetry.NewCollector(runner, store),
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})

	// Unauthenticated POST resume must be rejected with 401.
	req := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/tasks/jasna_12345678/resume", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth on resume route, got %d", rec.Code)
	}

	// Authenticated POST resume on missing session reaches handler and returns 400 (not 404).
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/tasks/jasna_12345678/resume", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "不存在") {
		t.Fatalf("expected 400 missing-session response from handleJasnaResumeTask, got %d %s", rec.Code, rec.Body.String())
	}

	// Unauthenticated POST start must be rejected with 401.
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/tasks/jasna_12345678/start", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated POST start, got %d", rec.Code)
	}

	// Authenticated POST start on missing session reaches handler and returns 400 (not 404).
	req = httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/tasks/jasna_12345678/start", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "不存在") {
		t.Fatalf("expected 400 missing-session response from handleJasnaStartTask, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestSSEEndpointsAuthAndStreaming(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"dev1":{"name":"dev1","endpoint":"ep-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Jasna:     jasnaMgr,
		Telemetry: telemetry.NewCollector(runner, store),
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Unauthenticated SSE requests must be rejected with 401
	for _, path := range []string{
		"/api/events/stream",
		"/api/sessions/dev1/jasna/stream",
		"/api/sessions/dev1/jasna/tasks/jasna_12345678/logs/stream",
		"/api/sessions/dev1/downloads/dl_12345678/logs/stream",
	} {
		resp, reqErr := http.Get(ts.URL + path)
		if reqErr != nil {
			t.Fatalf("GET %s failed: %v", path, reqErr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 without token on %s, got %d", path, resp.StatusCode)
		}
	}

	// 2. Global /api/events/stream with ?token= returns text/event-stream and emits initial jobs snapshot
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events/stream?token=secret-123", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("global events stream failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected global SSE status/header: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	var seenJobs bool
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "event: jobs") {
			seenJobs = true
			break
		}
	}
	if !seenJobs {
		t.Fatalf("expected initial event: jobs on /api/events/stream, err=%v", sc.Err())
	}
	cancel()

	// 3. Jasna session SSE emits initial mode event even when SSH is paused
	jasnaMgr.OnSSHDisconnected("dev1")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, ts.URL+"/api/sessions/dev1/jasna/stream?token=secret-123", nil)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("jasna stream failed: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(resp2.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected jasna SSE status/header: %d %q", resp2.StatusCode, resp2.Header.Get("Content-Type"))
	}
	sc2 := bufio.NewScanner(resp2.Body)
	var seenPaused bool
	for sc2.Scan() {
		line := sc2.Text()
		if strings.Contains(line, `"transport":"ssh-paused"`) {
			seenPaused = true
			break
		}
	}
	if !seenPaused {
		t.Fatalf("expected ssh-paused mode event on /api/sessions/dev1/jasna/stream, err=%v", sc2.Err())
	}
}

type multiAcctMockRunner struct{}

func (m *multiAcctMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *multiAcctMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (m *multiAcctMockRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) == 0 {
		return colab.RunResult{}, nil
	}
	switch args[0] {
	case "sessions":
		if opts.AccountID == "acc_extra" {
			return colab.RunResult{Stdout: "[dev1] m-s-extra | Hardware: A100 | Shape: Standard | Variant: GPU\n"}, nil
		}
		return colab.RunResult{Stdout: "[dev1] m-s-def | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	case "status":
		if opts.AccountID == "acc_extra" {
			return colab.RunResult{Stdout: "[dev1] m-s-extra | Hardware: A100 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		}
		return colab.RunResult{Stdout: "[dev1] m-s-def | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	case "usage":
		if opts.AccountID == "acc_extra" {
			return colab.RunResult{Stdout: "Current balance: 300.0 compute units\nUsage rate: 5.00/hr\nActive assignments: 1\n"}, nil
		}
		return colab.RunResult{Stdout: "Current balance: 100.0 compute units\nUsage rate: 1.00/hr\nActive assignments: 1\n"}, nil
	case "whoami":
		if opts.AccountID == "acc_extra" {
			return colab.RunResult{Stdout: "Auth provider: adc\nEmail: extra@example.com\nAudience: aud\nExpires in: 59m\nScopes:\n  - openid\n  - https://www.googleapis.com/auth/cloud-platform\n  - https://www.googleapis.com/auth/userinfo.email\n  - https://www.googleapis.com/auth/colaboratory\n"}, nil
		}
		return colab.RunResult{Stdout: "Auth provider: oauth2\nEmail: main@example.com\nAudience: aud\nExpires in: 59m\nScopes:\n  - openid\n  - https://www.googleapis.com/auth/cloud-platform\n  - https://www.googleapis.com/auth/userinfo.email\n  - https://www.googleapis.com/auth/colaboratory\n"}, nil
	}
	return colab.RunResult{}, nil
}
func (m *multiAcctMockRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return m.Run(ctx, opts, args...)
}

func TestMultiAccountEndpointsAndAggregation(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "default_sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &multiAcctMockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	jm.SetStore(store)
	defer jm.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Telemetry: telemetry.NewCollector(runner, store),
		Terminal:  terminal.NewBridge(runner, store, nil),
		OAuth:     colab.NewOAuthFlowManager(store),
	})

	// 1. Create second account via POST /api/accounts with ADC credentials JSON
	createPayload := `{
		"id": "acc_extra",
		"name": "备用号",
		"color": "emerald",
		"auth_type": "adc_file",
		"credentials_json": "{\"type\":\"authorized_user\",\"client_id\":\"cid\",\"client_secret\":\"csec\",\"refresh_token\":\"rtok\"}",
		"jasna_override": {"drive_dest":"gdrive:Extra","rclone_config":"[gdrive]\ntoken=SECRET"}
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/accounts", strings.NewReader(createPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating account, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "SECRET") || strings.Contains(rec.Body.String(), "rtok") {
		t.Fatalf("sensitive credential/rclone secret leaked in response: %s", rec.Body.String())
	}

	// 2. Aggregated sessions returns both accounts with distinct keys
	req2 := httptest.NewRequest(http.MethodGet, "/api/sessions?force=1", nil)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/sessions failed: %d %s", rec2.Code, rec2.Body.String())
	}
	var sessResp struct {
		Sessions []colab.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &sessResp); err != nil {
		t.Fatal(err)
	}
	if len(sessResp.Sessions) != 2 || sessResp.Sessions[0].Key != "dev1" || sessResp.Sessions[1].Key != "acc_extra::dev1" {
		t.Fatalf("unexpected aggregated sessions: %+v", sessResp.Sessions)
	}

	// 3. Account-filtered sessions returns only that account
	req3 := httptest.NewRequest(http.MethodGet, "/api/sessions?account=acc_extra", nil)
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /api/sessions?account=acc_extra failed: %d", rec3.Code)
	}
	var filteredResp struct {
		Sessions []colab.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &filteredResp); err != nil {
		t.Fatal(err)
	}
	if len(filteredResp.Sessions) != 1 || filteredResp.Sessions[0].AccountID != "acc_extra" {
		t.Fatalf("unexpected filtered sessions: %+v", filteredResp.Sessions)
	}

	// 4. Aggregated usage sums both accounts
	req4 := httptest.NewRequest(http.MethodGet, "/api/usage?force=1", nil)
	rec4 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("GET /api/usage failed: %d", rec4.Code)
	}
	var usageResp colab.UsageInfo
	if err := json.Unmarshal(rec4.Body.Bytes(), &usageResp); err != nil {
		t.Fatal(err)
	}
	if usageResp.Balance != 400.0 || len(usageResp.Accounts) != 2 {
		t.Fatalf("unexpected aggregated usage: %+v", usageResp)
	}

	// 5. OAuth start endpoint returns valid Google auth_url
	req5 := httptest.NewRequest(http.MethodPost, "/api/accounts/oauth/start", strings.NewReader(`{}`))
	rec5 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec5, req5)
	if rec5.Code != http.StatusOK || !strings.Contains(rec5.Body.String(), "accounts.google.com") {
		t.Fatalf("oauth/start failed: %d %s", rec5.Code, rec5.Body.String())
	}

	// 6. Set default + delete account
	req6 := httptest.NewRequest(http.MethodPost, "/api/accounts/acc_extra/default", nil)
	rec6 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec6, req6)
	if rec6.Code != http.StatusOK {
		t.Fatalf("set default failed: %d %s", rec6.Code, rec6.Body.String())
	}
	req7 := httptest.NewRequest(http.MethodDelete, "/api/accounts/acc_extra", nil)
	rec7 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec7, req7)
	if rec7.Code != http.StatusOK {
		t.Fatalf("delete account failed: %d %s", rec7.Code, rec7.Body.String())
	}
	if store.Get().DefaultAccountID != config.DefaultSystemAccountID {
		t.Fatalf("expected fallback default account, got %q", store.Get().DefaultAccountID)
	}
}

func TestJasnaTestUploadRouteWiring(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Jasna:     jasnaMgr,
		Telemetry: telemetry.NewCollector(runner, store),
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})

	// Empty body POST reaches TestUpload handler (returns 400 missing session, not 400 invalid JSON).
	req := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/test-upload", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "不存在") {
		t.Fatalf("expected empty-body test-upload to reach missing-session check, got %d %s", rec.Code, rec.Body.String())
	}

	// JSON override POST also passes JSON decode validation and reaches missing-session check.
	req2 := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/test-upload", strings.NewReader(`{"upload_mode":"rclone","drive_dest":"gdrive:Out"}`))
	req2.Header.Set("Authorization", "Bearer secret-123")
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadRequest || !strings.Contains(rec2.Body.String(), "不存在") {
		t.Fatalf("expected JSON-override test-upload to reach missing-session check, got %d %s", rec2.Code, rec2.Body.String())
	}

	// Malformed JSON returns 400 parse error.
	req3 := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/jasna/test-upload", strings.NewReader(`{bad json`))
	req3.Header.Set("Authorization", "Bearer secret-123")
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest || !strings.Contains(rec3.Body.String(), "无效的上传测试参数") {
		t.Fatalf("expected malformed JSON error on test-upload, got %d %s", rec3.Code, rec3.Body.String())
	}

	// Rclone about, list, and delete routes reach handler & missing-session / validation checks.
	reqAbout := httptest.NewRequest(http.MethodGet, "/api/sessions/missing-dev/jasna/rclone/about", nil)
	reqAbout.Header.Set("Authorization", "Bearer secret-123")
	recAbout := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAbout, reqAbout)
	if recAbout.Code != http.StatusBadRequest || !strings.Contains(recAbout.Body.String(), "不存在") {
		t.Fatalf("expected GET rclone/about to reach missing-session check, got %d %s", recAbout.Code, recAbout.Body.String())
	}

	reqFiles := httptest.NewRequest(http.MethodGet, "/api/sessions/missing-dev/jasna/rclone/files?path=gdrive:Jasna", nil)
	reqFiles.Header.Set("Authorization", "Bearer secret-123")
	recFiles := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recFiles, reqFiles)
	if recFiles.Code != http.StatusBadRequest || !strings.Contains(recFiles.Body.String(), "不存在") {
		t.Fatalf("expected GET rclone/files to reach missing-session check, got %d %s", recFiles.Code, recFiles.Body.String())
	}

	reqDel := httptest.NewRequest(http.MethodDelete, "/api/sessions/missing-dev/jasna/rclone/files", strings.NewReader(`{"path":"gdrive:Jasna/a.mp4"}`))
	reqDel.Header.Set("Authorization", "Bearer secret-123")
	recDel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusBadRequest || !strings.Contains(recDel.Body.String(), "不存在") {
		t.Fatalf("expected DELETE rclone/files to reach missing-session check, got %d %s", recDel.Code, recDel.Body.String())
	}
}

func TestDriveMountRouteWiring(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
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
		AuthToken: "secret-123",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/drivemount/start", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "不存在") {
		t.Fatalf("expected missing session 400 on drivemount/start, got %d %s", rec.Code, rec.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/sessions/missing-dev/drivemount/status", nil)
	req2.Header.Set("Authorization", "Bearer secret-123")
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), `"idle"`) {
		t.Fatalf("expected idle state on drivemount/status, got %d %s", rec2.Code, rec2.Body.String())
	}

	req3 := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/drivemount/confirm", nil)
	req3.Header.Set("Authorization", "Bearer secret-123")
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when confirming non-existent mount, got %d %s", rec3.Code, rec3.Body.String())
	}

	req4 := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/drivemount/cancel", nil)
	req4.Header.Set("Authorization", "Bearer secret-123")
	rec4 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 on drivemount/cancel, got %d %s", rec4.Code, rec4.Body.String())
	}
}

func TestLogCenterAPIsAndLiveSSE(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := &mockRunner{}
	svc := colab.NewService(runner, store)
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	evtStore := eventlog.NewStore(filepath.Join(tmp, "event-logs.json"), 100)
	defer evtStore.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Telemetry: telemetry.NewCollector(runner, store),
		Terminal:  terminal.NewBridge(runner, store, nil),
		EventLog:  evtStore,
		AuthToken: "secret-123",
	})

	// Trigger a failed action via HTTP handler (e.g. drivemount start on missing session)
	reqErr := httptest.NewRequest(http.MethodPost, "/api/sessions/missing-dev/drivemount/start", strings.NewReader(`{}`))
	reqErr.Header.Set("Authorization", "Bearer secret-123")
	recErr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recErr, reqErr)
	if recErr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", recErr.Code)
	}

	// Saving settings should NOT pollute notification/log center
	reqSettings := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2"}`))
	reqSettings.Header.Set("Authorization", "Bearer secret-123")
	recSettings := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recSettings, reqSettings)
	if recSettings.Code != http.StatusOK {
		t.Fatalf("expected 200 saving settings, got %d %s", recSettings.Code, recSettings.Body.String())
	}

	// Record a task/device success entry
	evtStore.Add(eventlog.Entry{
		Level:     eventlog.LevelSuccess,
		Category:  eventlog.CategoryDevice,
		Action:    "device.created",
		Title:     "设备创建成功 · 创建设备 dev1 (T4)",
		TargetTab: "devices",
	})

	// Query logs
	reqList := httptest.NewRequest(http.MethodGet, "/api/logs?level=error", nil)
	reqList.Header.Set("Authorization", "Bearer secret-123")
	recList := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/logs, got %d", recList.Code)
	}
	var listed eventlog.QueryResult
	if err := json.Unmarshal(recList.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Counts.All != 2 || listed.Counts.Error != 1 || listed.Counts.Success != 1 || len(listed.Entries) != 1 {
		t.Fatalf("unexpected log query result (expected settings save skipped): %+v", listed)
	}

	// Export txt & json
	reqTxt := httptest.NewRequest(http.MethodGet, "/api/logs/export?format=txt", nil)
	reqTxt.Header.Set("Authorization", "Bearer secret-123")
	recTxt := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recTxt, reqTxt)
	if recTxt.Code != http.StatusOK || !strings.Contains(recTxt.Body.String(), "[ERROR]") {
		t.Fatalf("unexpected txt export: %d %s", recTxt.Code, recTxt.Body.String())
	}

	reqJSON := httptest.NewRequest(http.MethodGet, "/api/logs/export?format=json", nil)
	reqJSON.Header.Set("Authorization", "Bearer secret-123")
	recJSON := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recJSON, reqJSON)
	if recJSON.Code != http.StatusOK || !strings.Contains(recJSON.Body.String(), `"entries"`) {
		t.Fatalf("unexpected json export: %d %s", recJSON.Code, recJSON.Body.String())
	}

	// Live SSE logs_snapshot & log_entry
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events/stream?token=secret-123", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE connect failed: %v", err)
	}
	defer sseResp.Body.Close()

	sc := bufio.NewScanner(sseResp.Body)
	seenSnapshot := false
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "event: logs_snapshot") {
			seenSnapshot = true
			break
		}
	}
	if !seenSnapshot {
		t.Fatalf("expected logs_snapshot event on SSE connect, err=%v", sc.Err())
	}

	// Emit a new log entry and confirm live log_entry arrives
	evtStore.Add(eventlog.Entry{Level: eventlog.LevelSuccess, Category: eventlog.CategoryDevice, Title: "live sse ping"})
	seenLiveEntry := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: log_entry") {
			seenLiveEntry = true
			break
		}
	}
	if !seenLiveEntry {
		t.Fatalf("expected live log_entry over SSE, err=%v", sc.Err())
	}
	cancel()

	// Clear logs
	reqClr := httptest.NewRequest(http.MethodDelete, "/api/logs", nil)
	reqClr.Header.Set("Authorization", "Bearer secret-123")
	recClr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recClr, reqClr)
	if recClr.Code != http.StatusOK || !strings.Contains(recClr.Body.String(), `"remaining":0`) {
		t.Fatalf("expected logs cleared, got %d %s", recClr.Code, recClr.Body.String())
	}
}

type idleStatusStopMockRunner struct {
	stopCalled bool
}

func (m *idleStatusStopMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *idleStatusStopMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (m *idleStatusStopMockRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) > 0 {
		switch args[0] {
		case "sessions":
			return colab.RunResult{Stdout: "[dev1] m-s-123 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
		case "status":
			return colab.RunResult{Stdout: "[dev1] m-s-123 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		case "stop":
			m.stopCalled = true
			return colab.RunResult{Stdout: "stopped"}, nil
		}
	}
	return colab.RunResult{}, nil
}
func (m *idleStatusStopMockRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return m.Run(ctx, opts, args...)
}

func TestSessionsAPIAndStopIdleRespectTelemetryGPUActivity(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"dev1":{"name":"dev1","endpoint":"m-s-123","accelerator":"T4","variant":"GPU"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &idleStatusStopMockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	telRunner := &telemetryBusyMockRunner{}
	telCollector := telemetry.NewCollector(telRunner, store)
	defer telCollector.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Telemetry: telCollector,
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})

	if _, err := telCollector.Collect(context.Background(), "dev1", true); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}

	// GET /api/sessions must report BUSY (GPU 72%) even though colab status returned IDLE
	req := httptest.NewRequest(http.MethodGet, "/api/sessions?force=1", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/sessions, got %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Sessions []colab.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].Status != "BUSY" || listResp.Sessions[0].Running != "GPU 72%" {
		t.Fatalf("expected BUSY (GPU 72%%), got %+v", listResp.Sessions)
	}

	// GET /api/sessions/dev1/status must also report BUSY (GPU 72%)
	reqSt := httptest.NewRequest(http.MethodGet, "/api/sessions/dev1/status", nil)
	reqSt.Header.Set("Authorization", "Bearer secret-123")
	recSt := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recSt, reqSt)
	if recSt.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/sessions/dev1/status, got %d %s", recSt.Code, recSt.Body.String())
	}
	var single colab.SessionInfo
	if err := json.Unmarshal(recSt.Body.Bytes(), &single); err != nil {
		t.Fatal(err)
	}
	if single.Status != "BUSY" || single.Running != "GPU 72%" {
		t.Fatalf("expected single status BUSY (GPU 72%%), got %+v", single)
	}

	// POST /api/sessions/stop-idle must NOT stop dev1
	reqStop := httptest.NewRequest(http.MethodPost, "/api/sessions/stop-idle", nil)
	reqStop.Header.Set("Authorization", "Bearer secret-123")
	recStop := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recStop, reqStop)
	if recStop.Code != http.StatusOK {
		t.Fatalf("expected 200 on POST /api/sessions/stop-idle, got %d %s", recStop.Code, recStop.Body.String())
	}
	if runner.stopCalled {
		t.Fatalf("expected stop-idle to NOT stop dev1 while GPU is busy")
	}
}

func TestSessionsAPIBackfillsMissingCreatedAtFromTelemetryUptime(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"dev1":{"name":"dev1","endpoint":"m-s-123","accelerator":"L4","variant":"GPU","machine_shape":"STANDARD"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &idleStatusStopMockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	jm, err := jobs.NewManager(runner, filepath.Join(tmp, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer jm.Shutdown()

	telRunner := &telemetryBusyMockRunner{}
	telCollector := telemetry.NewCollector(telRunner, store)
	defer telCollector.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jobs:      jm,
		Telemetry: telCollector,
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})

	if _, err := telCollector.Collect(context.Background(), "dev1", true); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/sessions?force=1", nil)
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/sessions, got %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Sessions []colab.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].CreatedAt == nil || listResp.Sessions[0].CreatedAt.IsZero() {
		t.Fatalf("expected backfilled CreatedAt on GET /api/sessions, got %+v", listResp.Sessions)
	}
}

func TestDisableColabAccountDoesNotDeadlock(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &idleStatusStopMockRunner{}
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
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})
	h := srv.Handler()

	// 1. Disabling the only enabled account must return 400 promptly (not deadlock).
	req := httptest.NewRequest(http.MethodPut, "/api/accounts/default", strings.NewReader(`{"enabled":false}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when disabling last enabled account, got %d %s", rec.Code, rec.Body.String())
	}

	reqList1 := httptest.NewRequest(http.MethodGet, "/api/accounts", nil)
	reqList1.Header.Set("Authorization", "Bearer secret-123")
	recList1 := httptest.NewRecorder()
	h.ServeHTTP(recList1, reqList1)
	if recList1.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/accounts after 400, got %d %s", recList1.Code, recList1.Body.String())
	}

	// 2. Add a second enabled account and disable it -> must return 200 without deadlocking subsequent reads.
	if _, err := store.AddAccount(config.AccountProfile{
		ID:              "acc_second",
		Name:            "Second Account",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: filepath.Join(tmp, "second-creds.json"),
	}); err != nil {
		t.Fatal(err)
	}

	reqDisable := httptest.NewRequest(http.MethodPut, "/api/accounts/acc_second", strings.NewReader(`{"enabled":false}`))
	reqDisable.Header.Set("Authorization", "Bearer secret-123")
	recDisable := httptest.NewRecorder()
	h.ServeHTTP(recDisable, reqDisable)
	if recDisable.Code != http.StatusOK {
		t.Fatalf("expected 200 when disabling acc_second, got %d %s", recDisable.Code, recDisable.Body.String())
	}
	var updResp struct {
		Account struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"account"`
	}
	if err := json.Unmarshal(recDisable.Body.Bytes(), &updResp); err != nil {
		t.Fatal(err)
	}
	if updResp.Account.ID != "acc_second" || updResp.Account.Enabled {
		t.Fatalf("expected acc_second disabled in response, got %+v", updResp.Account)
	}

	reqList2 := httptest.NewRequest(http.MethodGet, "/api/accounts", nil)
	reqList2.Header.Set("Authorization", "Bearer secret-123")
	recList2 := httptest.NewRecorder()
	h.ServeHTTP(recList2, reqList2)
	if recList2.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/accounts, got %d %s", recList2.Code, recList2.Body.String())
	}

	reqSess := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	reqSess.Header.Set("Authorization", "Bearer secret-123")
	recSess := httptest.NewRecorder()
	h.ServeHTTP(recSess, reqSess)
	if recSess.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/sessions, got %d %s", recSess.Code, recSess.Body.String())
	}
}

type telemetryBusyMockRunner struct{}

func (m *telemetryBusyMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *telemetryBusyMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (m *telemetryBusyMockRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return colab.RunResult{
		Stdout: `__COLAB_WEB_TELEMETRY__{"hostname":"colab-vm","os_info":"Linux","python_version":"3.11","cpu_cores":4,"load_1m":1.2,"cpu_usage_percent":30,"ram_used_mb":4096,"ram_total_mb":16384,"disk_used_gb":20,"disk_total_gb":100,"uptime_sec":120,"cuda_version":"12.4","torch_version":"2.5.0","torch_cuda_available":true,"drive_mounted":false,"gpus":[{"name":"Tesla T4","util_percent":72,"mem_used_mb":5120,"mem_total_mb":15360,"temp_c":61,"power_w":55}]}`,
	}, nil
}
func (m *telemetryBusyMockRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return m.Run(ctx, opts, args...)
}

func TestUpdateSettingsColabTierDispatchLimitsAndAutoRelease(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &idleStatusStopMockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})
	h := srv.Handler()

	// 1. Save valid tier-based dispatch limits (minutes) & auto-release switches via PUT /api/settings.
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{
		"auth_mode":"oauth2",
		"colab_dispatch_min_remaining_minutes_pro_plus":{"g4":240,"l4":60},
		"colab_auto_release_idle_devices_pro_plus":{"g4":true,"l4":false},
		"colab_dispatch_min_remaining_minutes_pro":{"l4":45},
		"colab_auto_release_idle_devices_pro":{"l4":true}
	}`))
	req.Header.Set("Authorization", "Bearer secret-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving valid tier dispatch policy, got %d %s", rec.Code, rec.Body.String())
	}
	gotCfg := store.Get()
	if gotCfg.ColabDispatchMinRemainingMinutesProPlus["G4"] != 240 || gotCfg.ColabDispatchMinRemainingMinutesProPlus["L4"] != 60 {
		t.Fatalf("expected Pro+ G4=240m, L4=60m dispatch limits, got %+v", gotCfg.ColabDispatchMinRemainingMinutesProPlus)
	}
	if !gotCfg.ColabAutoReleaseIdleDevicesProPlus["G4"] {
		t.Fatalf("expected Pro+ G4 auto-release enabled, got %+v", gotCfg.ColabAutoReleaseIdleDevicesProPlus)
	}
	if _, exists := gotCfg.ColabAutoReleaseIdleDevicesProPlus["L4"]; exists {
		t.Fatalf("expected false Pro+ L4 auto-release entry omitted, got %+v", gotCfg.ColabAutoReleaseIdleDevicesProPlus)
	}
	if gotCfg.ColabDispatchMinRemainingMinutesPro["L4"] != 45 || !gotCfg.ColabAutoReleaseIdleDevicesPro["L4"] {
		t.Fatalf("expected Pro L4=45m auto-release=true, got limits=%+v rel=%+v", gotCfg.ColabDispatchMinRemainingMinutesPro, gotCfg.ColabAutoReleaseIdleDevicesPro)
	}
	if _, hasG4 := gotCfg.ColabDispatchMinRemainingMinutesPro["G4"]; hasG4 {
		t.Fatalf("expected Pro G4 dispatch limit unset, got %+v", gotCfg.ColabDispatchMinRemainingMinutesPro)
	}

	// 2. Partial PUT omitting tier policy fields preserves existing values.
	reqKeep := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","alert_low_balance":55}`))
	reqKeep.Header.Set("Authorization", "Bearer secret-123")
	recKeep := httptest.NewRecorder()
	h.ServeHTTP(recKeep, reqKeep)
	if recKeep.Code != http.StatusOK {
		t.Fatalf("expected 200 on partial settings save, got %d %s", recKeep.Code, recKeep.Body.String())
	}
	kept := store.Get()
	if kept.ColabDispatchMinRemainingMinutesProPlus["G4"] != 240 || !kept.ColabAutoReleaseIdleDevicesProPlus["G4"] || kept.ColabDispatchMinRemainingMinutesPro["L4"] != 45 {
		t.Fatalf("expected omitted tier policy fields preserved, got proPlus=%+v pro=%+v", kept.ColabDispatchMinRemainingMinutesProPlus, kept.ColabDispatchMinRemainingMinutesPro)
	}

	// 3. Invalid device type key or out-of-range minutes returns 400.
	for _, payload := range []string{
		`{"auth_mode":"oauth2","colab_auto_release_idle_devices_pro_plus":{"bad key!":true}}`,
		`{"auth_mode":"oauth2","colab_dispatch_min_remaining_minutes_pro_plus":{"g4":4321}}`,
		`{"auth_mode":"oauth2","colab_dispatch_min_remaining_minutes_pro":{"g4":-1}}`,
	} {
		reqBad := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(payload))
		reqBad.Header.Set("Authorization", "Bearer secret-123")
		recBad := httptest.NewRecorder()
		h.ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for payload %s, got %d %s", payload, recBad.Code, recBad.Body.String())
		}
	}

	// 4. Explicit empty maps clear tier dispatch limits and auto-release switches.
	reqClear := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{
		"auth_mode":"oauth2",
		"colab_dispatch_min_remaining_minutes_pro_plus":{},
		"colab_auto_release_idle_devices_pro_plus":{},
		"colab_dispatch_min_remaining_minutes_pro":{},
		"colab_auto_release_idle_devices_pro":{}
	}`))
	reqClear.Header.Set("Authorization", "Bearer secret-123")
	recClear := httptest.NewRecorder()
	h.ServeHTTP(recClear, reqClear)
	if recClear.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing tier dispatch limits, got %d %s", recClear.Code, recClear.Body.String())
	}
	cleared := store.Get()
	if len(cleared.ColabDispatchMinRemainingMinutesProPlus) != 0 ||
		len(cleared.ColabAutoReleaseIdleDevicesProPlus) != 0 ||
		len(cleared.ColabDispatchMinRemainingMinutesPro) != 0 ||
		len(cleared.ColabAutoReleaseIdleDevicesPro) != 0 {
		t.Fatalf("expected cleared tier dispatch limits and auto-release devices, got %+v", cleared)
	}
}

func TestSettingsEndpointUpdatesJasnaDefaults(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := New(Options{Store: store})
	h := srv.Handler()

	badReq := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{
		"auth_mode":"oauth2",
		"jasna_defaults":{"download_dir":"../bad"}
	}`))
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal jasna_defaults.download_dir, got %d %s", badRec.Code, badRec.Body.String())
	}

	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{
		"auth_mode":"oauth2",
		"jasna_defaults":{
			"work_dir":"/mnt/jasna-work",
			"jasna_root":"/opt/jasna",
			"download_dir":"raw_in",
			"output_dir":"done_out",
			"local_copy_dir":"archive_dir"
		}
	}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings jasna_defaults failed: %d %s", rec.Code, rec.Body.String())
	}

	cfg := store.Get()
	if cfg.Jasna.WorkDir != "/mnt/jasna-work" ||
		cfg.Jasna.JasnaRoot != "/opt/jasna" ||
		cfg.Jasna.DownloadDir != "raw_in" ||
		cfg.Jasna.OutputDir != "done_out" ||
		cfg.Jasna.LocalCopyDir != "archive_dir" {
		t.Fatalf("unexpected saved Jasna defaults: %+v", cfg.Jasna)
	}

	effColab := store.ResolveColabSessionJasnaConfig("default", "T4-1")
	if effColab.WorkDir != "/content" || effColab.DownloadDir != "/content/raw_in" ||
		effColab.OutputDir != "/content/done_out" || effColab.LocalCopyDir != "/content/archive_dir" {
		t.Fatalf("expected Colab to resolve relative defaults under /content, got %+v", effColab)
	}
}

func TestBuildTaskProgressSnapshotFiltersExportAndUpload(t *testing.T) {
	poolSnap := jasna.TaskPoolSnapshot{
		Summary: jasna.TaskPoolSummary{
			Total:     7,
			Running:   4,
			Pending:   1,
			Succeeded: 1,
			Failed:    1,
		},
		Tasks: []jasna.ManagedTask{
			{ID: "t_denoise", State: jasna.StateRunning, Stage: "denoising", Progress: 50},
			{ID: "t_export", State: jasna.StateRunning, Stage: "exporting", Progress: 40, StageProgress: 40, AssignedNodeName: "n1", Title: "export_clip"},
			{ID: "t_upload_batch", State: jasna.StateRunning, Stage: "uploading", Progress: 92, StageProgress: 65.5, TotalItems: 2, CompletedItems: 1, CurrentItemIndex: 1, CurrentItemName: "ep2.mp4", AssignedNodeName: "n2", Title: "batch_job", EffectiveUploadMode: "rclone", EffectiveUploadDest: "gdrive:out"},
			{ID: "t_retry_up", State: jasna.StateRunning, Stage: "retrying", LastStage: "uploading", AssignedNodeName: "n3", Title: "retry_clip", Spec: jasna.TaskSpec{UploadMode: "local_dir", LocalCopyDir: "/archive"}},
			{ID: "t_retry_denoise", State: jasna.StateRunning, Stage: "retrying", LastStage: "denoising"},
			{ID: "t_done", State: jasna.StateSucceeded, Stage: "uploading", Progress: 100},
			{ID: "t_pending", State: jasna.StatePending, Stage: "exporting"},
		},
	}

	got := buildTaskProgressSnapshot(poolSnap)
	if got.Summary.Total != 7 || got.Summary.Running != 4 || got.Summary.Exporting != 1 || got.Summary.Uploading != 2 {
		t.Fatalf("unexpected summary counts: %+v", got.Summary)
	}
	if len(got.Items) != 3 {
		t.Fatalf("expected exactly 3 exporting/uploading items, got %d (%+v)", len(got.Items), got.Items)
	}
	// Sorted: uploading -> retrying -> exporting
	if got.Items[0].ID != "t_upload_batch" || got.Items[0].StageProgress != 65.5 || got.Items[0].BatchProgress != 92 || got.Items[0].UploadDest != "gdrive:out" {
		t.Fatalf("unexpected first item: %+v", got.Items[0])
	}
	if got.Items[1].ID != "t_retry_up" || got.Items[1].UploadMode != "local_dir" || got.Items[1].UploadDest != "/archive" {
		t.Fatalf("unexpected second item: %+v", got.Items[1])
	}
	if got.Items[2].ID != "t_export" {
		t.Fatalf("unexpected third item: %+v", got.Items[2])
	}
}

func TestSettingsAndStopBlockedWhenJasnaRunning(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4-busy":{"name":"g4-busy","endpoint":"m-s-busy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	poolPayload := `{"tasks":[{"id":"t-run-1","title":"demo.mp4","state":"running","assigned_node":"g4-busy","remote_task_id":"jasna_111"}]}`
	if err := os.WriteFile(filepath.Join(tmp, "jasna-task-pool.json"), []byte(poolPayload), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &idleStatusStopMockRunner{}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		Jasna:     jasnaMgr,
		Terminal:  terminal.NewBridge(runner, store, nil),
		AuthToken: "secret-123",
	})
	h := srv.Handler()

	// 1. Default is false, enabling persists true and partial updates preserve it.
	if store.Get().ColabBlockStopWhenJasnaRunning {
		t.Fatalf("expected colab_block_stop_when_jasna_running default false")
	}
	reqEnable := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","colab_block_stop_when_jasna_running":true}`))
	reqEnable.Header.Set("Authorization", "Bearer secret-123")
	recEnable := httptest.NewRecorder()
	h.ServeHTTP(recEnable, reqEnable)
	if recEnable.Code != http.StatusOK || !store.Get().ColabBlockStopWhenJasnaRunning {
		t.Fatalf("expected 200 enabling colab_block_stop_when_jasna_running, got %d %s (val=%v)", recEnable.Code, recEnable.Body.String(), store.Get().ColabBlockStopWhenJasnaRunning)
	}

	reqPartial := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","alert_low_balance":66}`))
	reqPartial.Header.Set("Authorization", "Bearer secret-123")
	recPartial := httptest.NewRecorder()
	h.ServeHTTP(recPartial, reqPartial)
	if recPartial.Code != http.StatusOK || !store.Get().ColabBlockStopWhenJasnaRunning {
		t.Fatalf("expected omitted colab_block_stop_when_jasna_running preserved as true, got %d (val=%v)", recPartial.Code, store.Get().ColabBlockStopWhenJasnaRunning)
	}

	// 2. Stopping node with running Jasna task returns 409 Conflict when enabled.
	reqStopBlocked := httptest.NewRequest(http.MethodPost, "/api/sessions/g4-busy/stop", nil)
	reqStopBlocked.Header.Set("Authorization", "Bearer secret-123")
	recStopBlocked := httptest.NewRecorder()
	h.ServeHTTP(recStopBlocked, reqStopBlocked)
	if recStopBlocked.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when blocking enabled and Jasna running, got %d %s", recStopBlocked.Code, recStopBlocked.Body.String())
	}

	// 3. Disabling setting allows stopping again.
	reqDisable := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"auth_mode":"oauth2","colab_block_stop_when_jasna_running":false}`))
	reqDisable.Header.Set("Authorization", "Bearer secret-123")
	recDisable := httptest.NewRecorder()
	h.ServeHTTP(recDisable, reqDisable)
	if recDisable.Code != http.StatusOK || store.Get().ColabBlockStopWhenJasnaRunning {
		t.Fatalf("expected 200 disabling colab_block_stop_when_jasna_running, got %d", recDisable.Code)
	}

	reqStopAllowed := httptest.NewRequest(http.MethodPost, "/api/sessions/g4-busy/stop", nil)
	reqStopAllowed.Header.Set("Authorization", "Bearer secret-123")
	recStopAllowed := httptest.NewRecorder()
	h.ServeHTTP(recStopAllowed, reqStopAllowed)
	if recStopAllowed.Code != http.StatusOK {
		t.Fatalf("expected 200 after disabling block switch, got %d %s", recStopAllowed.Code, recStopAllowed.Body.String())
	}
}
