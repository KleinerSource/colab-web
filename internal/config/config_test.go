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
