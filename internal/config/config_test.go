package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeUploadSuffix(t *testing.T) {
	validCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{".bin", ".bin"},
		{"bin", ".bin"},
		{" .dat ", ".dat"},
		{"tar.gz", ".tar.gz"},
		{".my_ext-2", ".my_ext-2"},
	}
	for _, tc := range validCases {
		got, err := NormalizeUploadSuffix(tc.in)
		if err != nil {
			t.Fatalf("NormalizeUploadSuffix(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeUploadSuffix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalidCases := []string{
		".",
		"..",
		"../bin",
		".bin.",
		"bin..gz",
		"a/b",
		"bin;rm",
		"a b",
		".abcdefghijklmnopqrstuvwxyz1234567",
	}
	for _, in := range invalidCases {
		if got, err := NormalizeUploadSuffix(in); err == nil {
			t.Fatalf("NormalizeUploadSuffix(%q) expected error, got %q", in, got)
		}
	}
}

func TestUploadSuffixPersistenceAndLegacyDefault(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{"jasna":{"default_model":"ltx"}}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Jasna.UploadSuffix; got != ".bin" {
		t.Fatalf("expected legacy config without upload_suffix to default to .bin, got %q", got)
	}

	// Updating to empty string disables renaming and must persist as empty string.
	if _, err := store.Update(func(c *AppConfig) {
		c.Jasna.UploadSuffix = ""
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get().Jasna.UploadSuffix; got != "" {
		t.Fatalf("expected persisted empty upload_suffix to remain empty, got %q", got)
	}
}

func TestInputSourceNormalization(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{"jasna":{"input_source":"upload"}}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Jasna.InputSource; got != "remote" {
		t.Fatalf("expected legacy upload input_source to normalize to remote, got %q", got)
	}

	if _, err := store.Update(func(c *AppConfig) {
		c.Jasna.InputSource = "url"
	}); err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Jasna.InputSource; got != "remote" {
		t.Fatalf("expected url input_source to normalize to remote, got %q", got)
	}

	for _, allowed := range []string{"remote", "batch", "dir"} {
		if _, err := store.Update(func(c *AppConfig) {
			c.Jasna.InputSource = allowed
		}); err != nil {
			t.Fatal(err)
		}
		if got := store.Get().Jasna.InputSource; got != allowed {
			t.Fatalf("expected input_source %q to persist unchanged, got %q", allowed, got)
		}
	}
}

func TestTaskPresetsPersistenceAndNormalization(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	updated, err := store.Update(func(c *AppConfig) {
		c.Jasna.TaskPresets = []JasnaTaskPreset{
			{Name: "   "}, // empty name should be dropped
			{
				ID:            "",
				Name:          " 高画质导出 ",
				Mode:          "invalid",
				InputSource:   "upload",
				InputDir:      " /content/raw/ ",
				OutputDir:     "relative/path", // invalid relative path -> cleared
				Model:         "",
				OutputFormat:  "MKV",
				Codec:         "AV1",
				CQ:            60, // valid for av1 (<=63)
				LTXOverlap:    99, // invalid -> 17
				LTXVAEEncoder: "FULL",
				LTXVAEDecoder: "unknown", // invalid -> auto
				Upscale:       "SPAN",
				UpscaleHeight: 999, // invalid -> 1080
				AutoUpload:    false,
				UploadMode:    "drive_mount",
				UploadSuffix:  "zip",
				DriveDest:     " /content/drive/MyDrive/Jasna/out ",
			},
			{
				ID:          "preset_1", // collides with generated preset_1 -> deduplicated
				Name:        "快速试用",
				Mode:        "trial",
				InputSource: "dir",
				InputDir:    "/content/in-dir/",
				OutputDir:   "/content/out-dir/",
				Model:       "basicvsrpp", // trial + non-ltx -> ltx-undistilled
				Codec:       "hevc",
				CQ:          60, // clamped to 51 for hevc
				AutoUpload:  true,
				UploadMode:  "rclone",
				UploadSuffix: "",
				DriveDest:   "gdrive:Jasna/custom",
			},
			{
				ID:          "same_dir",
				Name:        "同目录清理",
				Mode:        "run",
				InputSource: "dir",
				InputDir:    "/content/same/",
				OutputDir:   "/content/same", // same as input_dir in dir mode -> output_dir cleared
			},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Jasna.TaskPresets) != 3 {
		t.Fatalf("expected 3 valid presets, got %d", len(updated.Jasna.TaskPresets))
	}
	p0 := updated.Jasna.TaskPresets[0]
	if p0.ID != "preset_1" || p0.Name != "高画质导出" || p0.Mode != "run" || p0.InputSource != "remote" ||
		p0.InputDir != "/content/raw" || p0.OutputDir != "" ||
		p0.Model != "ltx-undistilled" || p0.OutputFormat != "mkv" || p0.Codec != "av1" || p0.CQ != 60 ||
		p0.LTXOverlap != 17 || p0.LTXVAEEncoder != "full" || p0.LTXVAEDecoder != "auto" ||
		p0.Upscale != "span" || p0.UpscaleHeight != 1080 || p0.AutoUpload ||
		p0.UploadSuffix != ".zip" || p0.DriveDest != "/content/drive/MyDrive/Jasna/out" {
		t.Fatalf("unexpected normalized first preset: %+v", p0)
	}
	p1 := updated.Jasna.TaskPresets[1]
	if p1.ID == p0.ID || p1.Mode != "trial" || p1.InputSource != "dir" ||
		p1.InputDir != "/content/in-dir" || p1.OutputDir != "/content/out-dir" ||
		p1.Model != "ltx-undistilled" || p1.CQ != 51 || !p1.AutoUpload ||
		p1.UploadSuffix != "" || p1.DriveDest != "gdrive:Jasna/custom" {
		t.Fatalf("unexpected normalized second preset: %+v", p1)
	}
	p2 := updated.Jasna.TaskPresets[2]
	if p2.InputDir != "/content/same" || p2.OutputDir != "" {
		t.Fatalf("expected output_dir cleared when equal to input_dir in dir mode, got %+v", p2)
	}

	reloaded, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	reloadedPresets := reloaded.Get().Jasna.TaskPresets
	if len(reloadedPresets) != 3 {
		t.Fatalf("expected 3 persisted presets on reload, got %d", len(reloadedPresets))
	}
	if reloadedPresets[1].InputDir != "/content/in-dir" || reloadedPresets[1].OutputDir != "/content/out-dir" ||
		reloadedPresets[0].AutoUpload || reloadedPresets[1].UploadSuffix != "" ||
		reloadedPresets[0].DriveDest != "/content/drive/MyDrive/Jasna/out" {
		t.Fatalf("unexpected reloaded preset fields: %+v", reloadedPresets)
	}
}

func TestValidateProxyURL(t *testing.T) {
	validCases := []string{
		"",
		"   ",
		"http://127.0.0.1:7890",
		"https://proxy.local:8443",
		"socks5://127.0.0.1:1080",
		"socks5h://user:pass@127.0.0.1:1080",
		"http://[::1]:7890",
	}
	for _, in := range validCases {
		if err := ValidateProxyURL(in); err != nil {
			t.Fatalf("ValidateProxyURL(%q) unexpected error: %v", in, err)
		}
	}

	invalidCases := []string{
		"127.0.0.1:7890",
		"ftp://127.0.0.1:21",
		"http://:7890",
		"http://127.0.0.1:0",
		"http://127.0.0.1:70000",
		"http://127.0.0.1:abc",
		"http://127.0.0.1:7890/path",
		"http://127.0.0.1 :7890",
	}
	for _, in := range invalidCases {
		if err := ValidateProxyURL(in); err == nil {
			t.Fatalf("ValidateProxyURL(%q) expected error, got nil", in)
		}
	}
}

func TestBuildSubprocessEnvProxy(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Ensure OS-level ALL_PROXY is stripped when explicit HTTP/HTTPS proxy or bridge is active.
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:9999")
	t.Setenv("all_proxy", "socks5://127.0.0.1:9999")

	// HTTP proxy sets HTTP_PROXY/HTTPS_PROXY directly and strips ALL_PROXY
	if _, err := store.Update(func(c *AppConfig) {
		c.HTTPProxy = "http://127.0.0.1:7890"
		c.HTTPSProxy = "http://127.0.0.1:7890"
		c.NoProxy = "localhost,127.0.0.1"
	}); err != nil {
		t.Fatal(err)
	}
	envMap := envSliceToMap(store.BuildSubprocessEnv())
	if envMap["HTTP_PROXY"] != "http://127.0.0.1:7890" || envMap["HTTPS_PROXY"] != "http://127.0.0.1:7890" {
		t.Fatalf("expected HTTP/HTTPS proxy env vars, got %v", envMap)
	}
	if envMap["NO_PROXY"] != "localhost,127.0.0.1" {
		t.Fatalf("expected NO_PROXY env var, got %q", envMap["NO_PROXY"])
	}
	if v, ok := envMap["ALL_PROXY"]; ok {
		t.Fatalf("expected ALL_PROXY to be stripped for explicit http proxy, got %q", v)
	}
	if v, ok := envMap["all_proxy"]; ok {
		t.Fatalf("expected all_proxy to be stripped for explicit http proxy, got %q", v)
	}

	// SOCKS5 proxy starts a local HTTP->SOCKS5 bridge and rewrites HTTP/HTTPS_PROXY while stripping ALL_PROXY
	if _, err := store.Update(func(c *AppConfig) {
		c.HTTPProxy = "socks5://127.0.0.1:1080"
		c.HTTPSProxy = "socks5h://127.0.0.1:1080"
	}); err != nil {
		t.Fatal(err)
	}
	envMap = envSliceToMap(store.BuildSubprocessEnv())
	if !strings.HasPrefix(envMap["HTTP_PROXY"], "http://127.0.0.1:") || envMap["HTTP_PROXY"] != envMap["http_proxy"] {
		t.Fatalf("expected HTTP_PROXY/http_proxy to be bridged to local http://127.0.0.1:<port>, got %q / %q", envMap["HTTP_PROXY"], envMap["http_proxy"])
	}
	if !strings.HasPrefix(envMap["HTTPS_PROXY"], "http://127.0.0.1:") || envMap["HTTPS_PROXY"] != envMap["https_proxy"] {
		t.Fatalf("expected HTTPS_PROXY/https_proxy to be bridged to local http://127.0.0.1:<port>, got %q / %q", envMap["HTTPS_PROXY"], envMap["https_proxy"])
	}
	if _, ok := envMap["ALL_PROXY"]; ok {
		t.Fatalf("did not expect ALL_PROXY when SOCKS5 is bridged to HTTP, got %q", envMap["ALL_PROXY"])
	}
	if _, ok := envMap["all_proxy"]; ok {
		t.Fatalf("did not expect all_proxy when SOCKS5 is bridged to HTTP, got %q", envMap["all_proxy"])
	}

	// Repeated calls reuse the same bridge address.
	envMap2 := envSliceToMap(store.BuildSubprocessEnv())
	if envMap2["HTTPS_PROXY"] != envMap["HTTPS_PROXY"] {
		t.Fatalf("expected bridge URL to be reused, got %q vs %q", envMap2["HTTPS_PROXY"], envMap["HTTPS_PROXY"])
	}

	// Updating proxy removes unused old bridges.
	if _, err := store.Update(func(c *AppConfig) {
		c.HTTPProxy = ""
		c.HTTPSProxy = "http://127.0.0.1:7891"
	}); err != nil {
		t.Fatal(err)
	}
	store.bridgeMu.Lock()
	remaining := len(store.socksBridges)
	store.bridgeMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected unused SOCKS5 bridges to be pruned on Update, got %d remaining", remaining)
	}
}

func TestBuildSubprocessEnvInheritedSOCKS5(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("HTTPS_PROXY", "socks5://127.0.0.1:10009")
	t.Setenv("https_proxy", "")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:10009")
	t.Setenv("all_proxy", "socks5://127.0.0.1:10009")

	envMap := envSliceToMap(store.BuildSubprocessEnv())
	if !strings.HasPrefix(envMap["HTTPS_PROXY"], "http://127.0.0.1:") || envMap["HTTPS_PROXY"] != envMap["https_proxy"] {
		t.Fatalf("expected inherited HTTPS_PROXY socks5 to be bridged, got %q / %q", envMap["HTTPS_PROXY"], envMap["https_proxy"])
	}
	if !strings.HasPrefix(envMap["HTTP_PROXY"], "http://127.0.0.1:") || envMap["HTTP_PROXY"] != envMap["http_proxy"] {
		t.Fatalf("expected inherited ALL_PROXY socks5 to bridge HTTP_PROXY, got %q / %q", envMap["HTTP_PROXY"], envMap["http_proxy"])
	}
	if _, ok := envMap["ALL_PROXY"]; ok {
		t.Fatalf("expected ALL_PROXY to be stripped after bridging")
	}
	if _, ok := envMap["all_proxy"]; ok {
		t.Fatalf("expected all_proxy to be stripped after bridging")
	}
}

func envSliceToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestMultiAccountMigrationCRUDAndIsolation(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{
  "auth_mode": "oauth2",
  "http_proxy": "http://127.0.0.1:7890",
  "https_proxy": "http://127.0.0.1:7890",
  "alert_low_balance": 50,
  "jasna": {
    "upload_mode": "rclone",
    "drive_dest": "gdrive:Jasna/global",
    "upload_suffix": ".bin",
    "rclone_config": "[gdrive]\ntoken=GLOBAL"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	accs := store.ListAccounts()
	if len(accs) != 1 || accs[0].ID != DefaultSystemAccountID || accs[0].AuthType != AuthTypeSystemDefault {
		t.Fatalf("expected legacy config to synthesize default system account, got %+v", accs)
	}
	if store.Get().DefaultAccountID != DefaultSystemAccountID {
		t.Fatalf("expected default_account_id=%q, got %q", DefaultSystemAccountID, store.Get().DefaultAccountID)
	}
	// Last remaining account cannot be deleted.
	if err := store.DeleteAccount(DefaultSystemAccountID); err == nil {
		t.Fatalf("expected error deleting last remaining account")
	}

	if san := Sanitized(store.Get()); san.Jasna.RcloneConfig != "" {
		t.Fatalf("expected global RcloneConfig purged on load, got %q", san.Jasna.RcloneConfig)
	}
	rawLoadedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawLoadedBytes), "GLOBAL") {
		t.Fatalf("expected legacy global rclone_config purged from %s on load, got %s", cfgPath, string(rawLoadedBytes))
	}

	// Add second managed OAuth account with per-account proxy & Jasna Drive override (no rclone_config persisted/inherited).
	emptySuffix := ""
	lowBal := 25.0
	added, err := store.AddAccount(AccountProfile{
		ID:              "acc_work",
		Name:            "工作号",
		Color:           "sky",
		Enabled:         true,
		AuthType:        AuthTypeOAuthManaged,
		Email:           "work@example.com",
		HTTPSProxy:      "socks5://127.0.0.1:10808",
		AlertLowBalance: &lowBal,
		JasnaOverride: &AccountJasnaOverride{
			DriveDest:    "gdrive:Jasna/work",
			UploadSuffix: &emptySuffix,
			RcloneConfig: "[gdrive]\ntoken=WORK_SECRET",
		},
	})
	if err != nil {
		t.Fatalf("AddAccount failed: %v", err)
	}
	if added.CredentialsPath == "" || added.SessionConfigPath == "" {
		t.Fatalf("expected managed credentials and session config paths, got %+v", added)
	}

	// Verify account jasna_override & rclone_config are stripped and never inherited.
	sanitized := Sanitized(store.Get())
	if sanitized.Accounts[1].JasnaOverride != nil {
		t.Fatalf("expected account jasna_override cleared, got %+v", sanitized.Accounts[1].JasnaOverride)
	}
	if got := store.ResolveAccountJasnaConfig("acc_work"); got.DriveDest != "gdrive:Jasna/global" || got.UploadSuffix != ".bin" || got.RcloneConfig != "" {
		t.Fatalf("expected ResolveAccountJasnaConfig to stay on global defaults without account override, got %+v", got)
	}
	if got := store.ResolveColabSessionJasnaConfig("acc_work", "acc_work::new-vm"); got.UploadMode != "none" || got.RcloneConfig != "" || got.LicenseCode != "" || got.DriveDest != "gdrive:Jasna/global" {
		t.Fatalf("expected new Colab session NOT to inherit account override or global upload_mode=rclone / rclone_config / license_code, got %+v", got)
	}
	if got := store.ResolveAccountJasnaConfig(DefaultSystemAccountID); got.DriveDest != "gdrive:Jasna/global" || got.UploadSuffix != ".bin" {
		t.Fatalf("default account Jasna config should stay global, got %+v", got)
	}
	if got := store.ResolveAccountAlertLowBalance("acc_work"); got != 25.0 {
		t.Fatalf("expected per-account alert threshold 25, got %v", got)
	}
	if got := store.ResolveAccountAuthMode("acc_work"); got != "adc" {
		t.Fatalf("expected managed account auth mode adc, got %q", got)
	}

	// Verify subprocess environment injects GOOGLE_APPLICATION_CREDENTIALS and bridged SOCKS5 proxy.
	envAcc := envSliceToMap(store.BuildSubprocessEnvForAccount("acc_work"))
	if envAcc["GOOGLE_APPLICATION_CREDENTIALS"] != added.CredentialsPath {
		t.Fatalf("expected GOOGLE_APPLICATION_CREDENTIALS=%q, got %q", added.CredentialsPath, envAcc["GOOGLE_APPLICATION_CREDENTIALS"])
	}
	if !strings.HasPrefix(envAcc["HTTPS_PROXY"], "http://127.0.0.1:") {
		t.Fatalf("expected per-account socks5 proxy to be bridged, got %q", envAcc["HTTPS_PROXY"])
	}
	if envAcc["HTTP_PROXY"] != "http://127.0.0.1:7890" {
		t.Fatalf("expected unset HTTP_PROXY on account to inherit global, got %q", envAcc["HTTP_PROXY"])
	}
	envDef := envSliceToMap(store.BuildSubprocessEnvForAccount(DefaultSystemAccountID))
	if _, hasCreds := envDef["GOOGLE_APPLICATION_CREDENTIALS"]; hasCreds && os.Getenv("GOOGLE_APPLICATION_CREDENTIALS") == "" {
		t.Fatalf("default system account should not inject managed GOOGLE_APPLICATION_CREDENTIALS")
	}

	// Set default account, then delete non-default and verify directory cleanup.
	if err := store.SetDefaultAccount("acc_work"); err != nil {
		t.Fatalf("SetDefaultAccount failed: %v", err)
	}
	if store.Get().DefaultAccountID != "acc_work" {
		t.Fatalf("expected default_account_id=acc_work, got %q", store.Get().DefaultAccountID)
	}
	if err := os.MkdirAll(store.AccountDir("acc_work"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(added.CredentialsPath, []byte(`{"type":"authorized_user"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteAccount("acc_work"); err != nil {
		t.Fatalf("DeleteAccount failed: %v", err)
	}
	if _, statErr := os.Stat(store.AccountDir("acc_work")); !os.IsNotExist(statErr) {
		t.Fatalf("expected managed account dir to be removed on delete, statErr=%v", statErr)
	}
	if store.Get().DefaultAccountID != DefaultSystemAccountID {
		t.Fatalf("expected default_account_id to fall back to default, got %q", store.Get().DefaultAccountID)
	}
}

func TestRuntimeAlertConfigDefaultsAndNormalization(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{"auth_mode":"oauth2","telegram":{"enabled":true,"notify_low_balance":true}}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := store.Get()
	if cfg.RuntimeAlertIntervalHours != 6 {
		t.Fatalf("expected legacy config to default runtime_alert_interval_hours=6, got %d", cfg.RuntimeAlertIntervalHours)
	}
	if cfg.ColabRuntimeHoursPro != DefaultColabRuntimeHoursPro || cfg.ColabRuntimeHoursProPlus != DefaultColabRuntimeHoursProPlus {
		t.Fatalf("expected legacy config to default colab runtime hours (4, 24), got (%v, %v)", cfg.ColabRuntimeHoursPro, cfg.ColabRuntimeHoursProPlus)
	}
	if !cfg.Telegram.NotifyRuntimeAlert {
		t.Fatalf("expected legacy config to default notify_runtime_alert=true")
	}

	// Fractional and custom Colab runtime hours persist and reload cleanly.
	updatedHours, err := store.Update(func(c *AppConfig) {
		c.ColabRuntimeHoursPro = 3.5
		c.ColabRuntimeHoursProPlus = 23.5
	})
	if err != nil {
		t.Fatal(err)
	}
	if updatedHours.ColabRuntimeHoursPro != 3.5 || updatedHours.ColabRuntimeHoursProPlus != 23.5 {
		t.Fatalf("expected fractional runtime hours (3.5, 23.5) to persist, got (%v, %v)", updatedHours.ColabRuntimeHoursPro, updatedHours.ColabRuntimeHoursProPlus)
	}

	// Out-of-range Colab runtime hours clamp/fallback properly.
	if _, err := store.Update(func(c *AppConfig) {
		c.ColabRuntimeHoursPro = 0.1
		c.ColabRuntimeHoursProPlus = 120
	}); err != nil {
		t.Fatal(err)
	}
	if got := store.Get(); got.ColabRuntimeHoursPro != MinColabRuntimeHours || got.ColabRuntimeHoursProPlus != MaxColabRuntimeHours {
		t.Fatalf("expected out-of-range runtime hours to clamp to (%v, %v), got (%v, %v)", MinColabRuntimeHours, MaxColabRuntimeHours, got.ColabRuntimeHoursPro, got.ColabRuntimeHoursProPlus)
	}
	if _, err := store.Update(func(c *AppConfig) {
		c.ColabRuntimeHoursPro = 0
		c.ColabRuntimeHoursProPlus = -2
	}); err != nil {
		t.Fatal(err)
	}
	if got := store.Get(); got.ColabRuntimeHoursPro != DefaultColabRuntimeHoursPro || got.ColabRuntimeHoursProPlus != DefaultColabRuntimeHoursProPlus {
		t.Fatalf("expected non-positive runtime hours to reset to defaults (%v, %v), got (%v, %v)", DefaultColabRuntimeHoursPro, DefaultColabRuntimeHoursProPlus, got.ColabRuntimeHoursPro, got.ColabRuntimeHoursProPlus)
	}

	// Explicit 0 disables runtime alerts and must persist as 0.
	updated, err := store.Update(func(c *AppConfig) {
		c.RuntimeAlertIntervalHours = 0
		c.Telegram.NotifyRuntimeAlert = false
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.RuntimeAlertIntervalHours != 0 || updated.Telegram.NotifyRuntimeAlert {
		t.Fatalf("expected explicit disable to stick, got interval=%d notify=%v", updated.RuntimeAlertIntervalHours, updated.Telegram.NotifyRuntimeAlert)
	}

	reloaded, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	if reloaded.Get().RuntimeAlertIntervalHours != 0 || reloaded.Get().Telegram.NotifyRuntimeAlert {
		t.Fatalf("expected reloaded runtime alert disable state to persist, got %+v", reloaded.Get())
	}

	// Negative values clamp to 0, >24 clamp to 24.
	if _, err := store.Update(func(c *AppConfig) { c.RuntimeAlertIntervalHours = -5 }); err != nil {
		t.Fatal(err)
	}
	if got := store.Get().RuntimeAlertIntervalHours; got != 0 {
		t.Fatalf("expected negative interval to clamp to 0, got %d", got)
	}
	if _, err := store.Update(func(c *AppConfig) { c.RuntimeAlertIntervalHours = 48 }); err != nil {
		t.Fatal(err)
	}
	if got := store.Get().RuntimeAlertIntervalHours; got != 24 {
		t.Fatalf("expected >24 interval to clamp to 24, got %d", got)
	}
}

func TestTelegramTaskProgressConfigDefaultsAndClamping(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{"auth_mode":"oauth2","telegram":{"enabled":true}}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := store.Get()
	if !cfg.Telegram.NotifyTaskProgress {
		t.Fatalf("expected legacy config to default notify_task_progress=true")
	}
	if cfg.Telegram.TaskProgressIntervalSec != DefaultTelegramTaskProgressIntervalSec {
		t.Fatalf("expected legacy config to default task_progress_interval_sec=%d, got %d", DefaultTelegramTaskProgressIntervalSec, cfg.Telegram.TaskProgressIntervalSec)
	}

	// Explicit disable and valid interval persist cleanly across reload.
	if _, err := store.Update(func(c *AppConfig) {
		c.Telegram.NotifyTaskProgress = false
		c.Telegram.TaskProgressIntervalSec = 30
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	if reloaded.Get().Telegram.NotifyTaskProgress || reloaded.Get().Telegram.TaskProgressIntervalSec != 30 {
		t.Fatalf("expected persisted false/30, got %+v", reloaded.Get().Telegram)
	}

	// Normalization & clamping: 0/-5 -> 15, 2 -> 5, 999 -> 300.
	cases := []struct {
		in   int
		want int
	}{
		{0, DefaultTelegramTaskProgressIntervalSec},
		{-5, DefaultTelegramTaskProgressIntervalSec},
		{2, MinTelegramTaskProgressIntervalSec},
		{999, MaxTelegramTaskProgressIntervalSec},
	}
	for _, tc := range cases {
		if _, err := store.Update(func(c *AppConfig) {
			c.Telegram.TaskProgressIntervalSec = tc.in
		}); err != nil {
			t.Fatal(err)
		}
		if got := store.Get().Telegram.TaskProgressIntervalSec; got != tc.want {
			t.Fatalf("interval %d normalized to %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeGPUIndex(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"auto", "", false},
		{"AUTO", "", false},
		{"0", "0", false},
		{" 1 ", "1", false},
		{"02", "2", false},
		{"-1", "", true},
		{"0,1", "", true},
		{"cuda:0", "", true},
		{"abc", "", true},
	}
	for _, tc := range cases {
		got, err := NormalizeGPUIndex(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("NormalizeGPUIndex(%q) err=%v wantErr=%v", tc.in, err, tc.wantErr)
		}
		if err == nil && got != tc.want {
			t.Fatalf("NormalizeGPUIndex(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestColabSessionOverridesIsolationSanitizationAndDelete(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(AccountProfile{
		ID:      "acc_work",
		Name:    "工作号",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("AddAccount failed: %v", err)
	}

	if err := store.UpdateColabSessionJasnaOverride("acc_work::T4-1", func(ov *AccountJasnaOverride) {
		ov.UploadMode = "rclone"
		ov.RcloneConfig = "[gdrive]\ntoken=SESSION1_SECRET"
		ov.OutputDir = "/content/out-1"
	}); err != nil {
		t.Fatalf("UpdateColabSessionJasnaOverride failed: %v", err)
	}

	eff1 := store.ResolveColabSessionJasnaConfig("acc_work", "acc_work::T4-1")
	if eff1.UploadMode != "rclone" || eff1.RcloneConfig != "" || eff1.OutputDir != "/content/out-1" {
		t.Fatalf("expected session 1 override applied with rclone_config never stored, got %+v", eff1)
	}

	// Same account's second session and account-level config must NOT inherit session 1's override.
	eff2 := store.ResolveColabSessionJasnaConfig("acc_work", "acc_work::T4-2")
	if eff2.RcloneConfig != "" || eff2.OutputDir == "/content/out-1" || eff2.UploadMode == "rclone" {
		t.Fatalf("expected session 2 not to inherit session 1 override, got %+v", eff2)
	}
	effAcc := store.ResolveAccountJasnaConfig("acc_work")
	if effAcc.RcloneConfig != "" || effAcc.OutputDir == "/content/out-1" {
		t.Fatalf("expected account-level config not polluted by session override, got %+v", effAcc)
	}

	san := Sanitized(store.Get())
	if sanOv := san.ColabSessionOverrides["acc_work::T4-1"]; sanOv == nil || sanOv.RcloneConfig != "" {
		t.Fatalf("expected zero-persistence of session rclone_config, got %+v", sanOv)
	}

	if err := store.DeleteColabSessionJasnaOverride("acc_work::T4-1"); err != nil {
		t.Fatalf("DeleteColabSessionJasnaOverride failed: %v", err)
	}
	if store.GetColabSessionJasnaOverride("acc_work::T4-1") != nil {
		t.Fatal("expected deleted session override to be nil")
	}
}

func TestUpdateAccountDisablePreventsLastEnabledAndReassignsDefault(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Disabling the sole enabled account must fail without hanging or mutating other fields.
	if _, err := store.UpdateAccount(DefaultSystemAccountID, func(a *AccountProfile) {
		a.Name = "changed-name"
		a.Enabled = false
	}); err == nil {
		t.Fatalf("expected error when disabling the only enabled account")
	}
	defAcc, ok := store.GetAccount(DefaultSystemAccountID)
	if !ok || !defAcc.Enabled || defAcc.Name == "changed-name" {
		t.Fatalf("expected default account to remain enabled with original name, got %+v (ok=%v)", defAcc, ok)
	}

	// Add second enabled account, then disabling default succeeds and moves DefaultAccountID to acc_b.
	if _, err := store.AddAccount(AccountProfile{
		ID:       "acc_b",
		Name:     "Account B",
		Enabled:  true,
		AuthType: AuthTypeOAuthManaged,
	}); err != nil {
		t.Fatal(err)
	}
	updatedDef, err := store.UpdateAccount(DefaultSystemAccountID, func(a *AccountProfile) {
		a.Enabled = false
	})
	if err != nil {
		t.Fatalf("expected disabling default when acc_b is enabled to succeed, got %v", err)
	}
	if updatedDef.Enabled {
		t.Fatalf("expected default account to be disabled, got %+v", updatedDef)
	}
	if gotDef := store.Get().DefaultAccountID; gotDef != "acc_b" {
		t.Fatalf("expected DefaultAccountID reassigned to acc_b, got %q", gotDef)
	}

	// Now acc_b is the last enabled account; disabling it must fail cleanly.
	if _, err := store.UpdateAccount("acc_b", func(a *AccountProfile) {
		a.Enabled = false
	}); err == nil {
		t.Fatalf("expected error when disabling the last remaining enabled account acc_b")
	}
}

func TestColabDispatchLimitsAndAutoReleaseConfigNormalization(t *testing.T) {
	if got := ResolveColabDeviceType("", "GPU", "", "NVIDIA RTX PRO 6000 Blackwell Server Edition"); got != "G4" {
		t.Fatalf("expected RTX PRO 6000 Blackwell to resolve to G4, got %q", got)
	}
	if got := ResolveColabDeviceType("l4", "", ""); got != "L4" {
		t.Fatalf("expected l4 accelerator to resolve to L4, got %q", got)
	}
	if _, err := ValidateColabDispatchMinRemainingMinutes(map[string]int{"g4": -1}); err == nil {
		t.Fatal("expected error for negative dispatch limit")
	}
	if _, err := ValidateColabDispatchMinRemainingMinutes(map[string]int{"l4": MaxColabRuntimeMinutes + 1}); err == nil {
		t.Fatal("expected error for dispatch limit > 72h (4320m)")
	}
	validLimits, err := ValidateColabDispatchMinRemainingMinutes(map[string]int{"g4": 240, "l4": 45, "t4": 0, "v100": 1})
	if err != nil {
		t.Fatalf("unexpected minutes validation error: %v", err)
	}
	if validLimits["G4"] != 240 || validLimits["L4"] != 45 || validLimits["V100"] != 1 {
		t.Fatalf("unexpected validated dispatch minutes: %+v", validLimits)
	}
	if _, exists := validLimits["T4"]; exists {
		t.Fatalf("expected zero threshold T4 to be dropped, got %+v", validLimits)
	}
	if _, err := ValidateColabAutoReleaseIdleDevices(map[string]bool{"bad key!": true}); err == nil {
		t.Fatal("expected error for invalid device type key")
	}
	validDevices, err := ValidateColabAutoReleaseIdleDevices(map[string]bool{"g4": true, "l4": false})
	if err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if !validDevices["G4"] || len(validDevices) != 1 {
		t.Fatalf("expected normalized map {G4: true}, got %+v", validDevices)
	}
	if FormatColabDurationMinutesCN(0) != "0 分钟" ||
		FormatColabDurationMinutesCN(1) != "1 分钟" ||
		FormatColabDurationMinutesCN(45) != "45 分钟" ||
		FormatColabDurationMinutesCN(60) != "1 小时" ||
		FormatColabDurationMinutesCN(90) != "1 小时 30 分钟" ||
		FormatColabDurationMinutesCN(240) != "4 小时" {
		t.Fatalf("unexpected FormatColabDurationMinutesCN outputs")
	}

	store, err := NewStore(filepath.Join(t.TempDir(), "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	def := store.Get()
	if def.HasAnyColabAutoReleaseIdleEnabled() {
		t.Fatal("expected HasAnyColabAutoReleaseIdleEnabled default false")
	}

	if ResolveColabPolicyTier("pro_plus") != ColabTierProPlus ||
		ResolveColabPolicyTier("ultra") != ColabTierProPlus ||
		ResolveColabPolicyTier("PRO") != ColabTierPro ||
		ResolveColabPolicyTier("free") != ColabTierPro ||
		ResolveColabPolicyTier("") != ColabTierPro {
		t.Fatal("unexpected ResolveColabPolicyTier mapping")
	}

	if _, err := store.Update(func(c *AppConfig) {
		c.ColabDispatchMinRemainingMinutesProPlus = map[string]int{
			"g4": 240,
			"l4": 60,
			"t4": 0, // dropped
		}
		c.ColabAutoReleaseIdleDevicesProPlus = map[string]bool{
			"g4": true,
			"l4": false, // dropped
			"t4": true,
		}
		c.ColabDispatchMinRemainingMinutesPro = map[string]int{
			"l4": 35,
		}
		c.ColabAutoReleaseIdleDevicesPro = map[string]bool{
			"l4": true,
		}
	}); err != nil {
		t.Fatal(err)
	}

	cfg := store.Get()
	if cfg.ColabDispatchMinRemainingMinutesProPlus["G4"] != 240 || cfg.ColabDispatchMinRemainingMinutesProPlus["L4"] != 60 {
		t.Fatalf("unexpected normalized Pro+ dispatch limits: %+v", cfg.ColabDispatchMinRemainingMinutesProPlus)
	}
	if _, exists := cfg.ColabDispatchMinRemainingMinutesProPlus["T4"]; exists {
		t.Fatalf("expected zero threshold T4 to be dropped, got %+v", cfg.ColabDispatchMinRemainingMinutesProPlus)
	}
	if !cfg.ColabAutoReleaseIdleDevicesProPlus["G4"] || !cfg.ColabAutoReleaseIdleDevicesProPlus["T4"] {
		t.Fatalf("expected G4 and T4 enabled in ColabAutoReleaseIdleDevicesProPlus, got %+v", cfg.ColabAutoReleaseIdleDevicesProPlus)
	}
	if _, exists := cfg.ColabAutoReleaseIdleDevicesProPlus["L4"]; exists {
		t.Fatalf("expected false L4 to be dropped from ColabAutoReleaseIdleDevicesProPlus, got %+v", cfg.ColabAutoReleaseIdleDevicesProPlus)
	}
	if !cfg.HasAnyColabAutoReleaseIdleEnabled() {
		t.Fatal("expected HasAnyColabAutoReleaseIdleEnabled true")
	}
	if th, ok := cfg.ColabAutoReleaseThresholdMinutesForTierDevice("pro_plus", "g4"); !ok || th != 240 {
		t.Fatalf("expected Pro+ G4 threshold 240m (ok=true), got %d (ok=%v)", th, ok)
	}
	if th, ok := cfg.ColabAutoReleaseThresholdMinutesForTierDevice("ultra", "g4"); !ok || th != 240 {
		t.Fatalf("expected Ultra alias G4 threshold 240m (ok=true), got %d (ok=%v)", th, ok)
	}
	if th, ok := cfg.ColabAutoReleaseThresholdMinutesForTierDevice("pro_plus", "L4"); ok || th != 0 {
		t.Fatalf("expected Pro+ L4 auto-release disabled (switch off), got %d (ok=%v)", th, ok)
	}
	if th, ok := cfg.ColabAutoReleaseThresholdMinutesForTierDevice("pro_plus", "T4"); ok || th != 0 {
		t.Fatalf("expected Pro+ T4 auto-release disabled (no dispatch threshold), got %d (ok=%v)", th, ok)
	}
	// Verify tier isolation: Pro+ rules must NOT affect Pro/Free/unknown tier accounts.
	if th := cfg.ColabDispatchMinRemainingMinutesForTierDevice("pro", "G4"); th != 0 {
		t.Fatalf("expected Pro G4 dispatch limit 0, got %d", th)
	}
	if th := cfg.ColabDispatchMinRemainingMinutesForTierDevice("", "G4"); th != 0 {
		t.Fatalf("expected unknown tier G4 dispatch limit 0, got %d", th)
	}
	if th, ok := cfg.ColabAutoReleaseThresholdMinutesForTierDevice("pro", "L4"); !ok || th != 35 {
		t.Fatalf("expected Pro L4 threshold 35m (ok=true), got %d (ok=%v)", th, ok)
	}
	if th := cfg.ColabDispatchMinRemainingMinutesForTierDevice("free", "L4"); th != 35 {
		t.Fatalf("expected free tier (Pro/Standard group) L4 dispatch limit 35m, got %d", th)
	}
}

func TestDefaultDataDirAndNewStoreUsesDataDir(t *testing.T) {
	t.Setenv("JASNA_STUDIO_DATA_DIR", "")
	dir, err := DefaultDataDir()
	if err != nil {
		t.Fatalf("DefaultDataDir failed: %v", err)
	}
	if filepath.Base(dir) != "data" {
		t.Fatalf("expected DefaultDataDir to end in data, got %q", dir)
	}
	low := strings.ToLower(filepath.ToSlash(dir))
	if strings.Contains(low, "/.config/colab-web") {
		t.Fatalf("expected DefaultDataDir not to use .config/colab-web, got %q", dir)
	}

	// Custom data directory via env var directs NewStore("", ...) cleanly without touching legacy ~/.config/colab-web.
	customDataDir := filepath.Join(t.TempDir(), "custom-data")
	t.Setenv("JASNA_STUDIO_DATA_DIR", customDataDir)
	envDir, err := DefaultDataDir()
	if err != nil {
		t.Fatalf("DefaultDataDir(env) failed: %v", err)
	}
	if envDir != customDataDir {
		t.Fatalf("expected env DefaultDataDir %q, got %q", customDataDir, envDir)
	}

	store, err := NewStore("", AppOverrides{})
	if err != nil {
		t.Fatalf("NewStore with empty path failed: %v", err)
	}
	defer store.Close()

	if store.ConfigDir() != customDataDir {
		t.Fatalf("expected store.ConfigDir()=%q, got %q", customDataDir, store.ConfigDir())
	}
	if _, err := store.Update(func(c *AppConfig) { c.AuthMode = "adc" }); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(customDataDir, "config.json")); err != nil {
		t.Fatalf("expected config.json written in %q: %v", customDataDir, err)
	}
}

func TestLoadRebasesLegacyManagedPathsWithoutTouchingOldDir(t *testing.T) {
	newDataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(newDataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(newDataDir, "config.json")
	movedJSON := `{
  "auth_mode": "oauth2",
  "ssh_identity_path": "C:\\Users\\Alice\\.config\\colab-web\\id_ed25519",
  "accounts": [
    {
      "id": "acc_1",
      "name": "Account 1",
      "auth_type": "oauth_managed",
      "credentials_path": "C:\\Users\\Alice\\.config\\colab-web\\accounts\\acc_1\\credentials.json",
      "session_config_path": "/home/alice/.config/colab-web/accounts/acc_1/sessions.json",
      "enabled": true
    }
  ],
  "ssh_nodes": [
    {
      "id": "n1",
      "name": "GPU-1",
      "host": "10.0.0.2",
      "user": "root",
      "key_path": "/home/alice/.config/colab-web/id_ed25519",
      "enabled": true
    },
    {
      "id": "n2",
      "name": "GPU-2",
      "host": "10.0.0.3",
      "user": "root",
      "key_path": "~/.ssh/id_custom",
      "enabled": true
    }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(movedJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer store.Close()

	cfg := store.Get()
	wantIDKey := filepath.Join(newDataDir, "id_ed25519")
	if cfg.SSHIdentityPath != wantIDKey {
		t.Fatalf("expected rebased SSHIdentityPath=%q, got %q", wantIDKey, cfg.SSHIdentityPath)
	}
	wantCreds := filepath.Join(newDataDir, "accounts", "acc_1", "credentials.json")
	if cfg.Accounts[0].CredentialsPath != wantCreds {
		t.Fatalf("expected rebased CredentialsPath=%q, got %q", wantCreds, cfg.Accounts[0].CredentialsPath)
	}
	wantSess := filepath.Join(newDataDir, "accounts", "acc_1", "sessions.json")
	if cfg.Accounts[0].SessionConfigPath != wantSess {
		t.Fatalf("expected rebased SessionConfigPath=%q, got %q", wantSess, cfg.Accounts[0].SessionConfigPath)
	}
	if cfg.SSHNodes[0].KeyPath != wantIDKey {
		t.Fatalf("expected rebased node KeyPath=%q, got %q", wantIDKey, cfg.SSHNodes[0].KeyPath)
	}
	if cfg.SSHNodes[1].KeyPath != "~/.ssh/id_custom" {
		t.Fatalf("expected unrelated SSH key path preserved, got %q", cfg.SSHNodes[1].KeyPath)
	}
	// Traversal outside legacy marker must never escape dataDir.
	if got := rebaseLegacyManagedPath("/home/alice/.config/colab-web/../../etc/passwd", newDataDir); got != "/home/alice/.config/colab-web/../../etc/passwd" {
		t.Fatalf("expected traversal path rejected, got %q", got)
	}
}
