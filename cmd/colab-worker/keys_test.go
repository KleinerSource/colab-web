package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildJasnaEnvWithKeyIsolation(t *testing.T) {
	tmp := t.TempDir()
	prevCfgOverride := jasnaOnlineConfigDirOverride
	jasnaOnlineConfigDirOverride = filepath.Join(tmp, "jasna-studio", "config-online")
	defer func() { jasnaOnlineConfigDirOverride = prevCfgOverride }()

	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	getXDG := func(env []string) string {
		for _, entry := range env {
			if k, v, ok := strings.Cut(entry, "="); ok && k == "XDG_CONFIG_HOME" {
				return v
			}
		}
		return ""
	}

	envLegacy := buildJasnaEnvWithKey(jasnaRoot, "", "", true)
	if got := getXDG(envLegacy); got != jasnaOnlineConfigDirOverride {
		t.Fatalf("legacy XDG_CONFIG_HOME = %q, want %q", got, jasnaOnlineConfigDirOverride)
	}

	envKey1 := buildJasnaEnvWithKey(jasnaRoot, "jkey_alpha01", "", true)
	wantKey1 := filepath.Join(tmp, "jasna-studio", "keys", "jkey_alpha01")
	if got := getXDG(envKey1); got != wantKey1 {
		t.Fatalf("managed key XDG_CONFIG_HOME = %q, want %q", got, wantKey1)
	}

	envKey2 := buildJasnaEnvWithKey(jasnaRoot, "jkey_beta02", "", true)
	wantKey2 := filepath.Join(tmp, "jasna-studio", "keys", "jkey_beta02")
	if got := getXDG(envKey2); got != wantKey2 {
		t.Fatalf("second key XDG_CONFIG_HOME = %q, want %q", got, wantKey2)
	}
	if wantKey1 == wantKey2 {
		t.Fatalf("expected distinct XDG_CONFIG_HOME directories per key")
	}

	if isValidJasnaKeyID("../bad") || isValidJasnaKeyID("BAD_KEY") || isValidJasnaKeyID("") {
		t.Fatalf("expected invalid key IDs to be rejected")
	}
	if !isValidJasnaKeyID("jkey_1a2b3c4d") {
		t.Fatalf("expected valid key ID to pass")
	}
}

func TestClampMaxConcSupportsMultiKeyExpansion(t *testing.T) {
	if got := clampMaxConc(0); got != 3 {
		t.Fatalf("clampMaxConc(0) = %d, want 3", got)
	}
	if got := clampMaxConc(6); got != 6 {
		t.Fatalf("clampMaxConc(6) = %d, want 6", got)
	}
	if got := clampMaxConc(99); got != 24 {
		t.Fatalf("clampMaxConc(99) = %d, want 24", got)
	}
}

func TestCmdActivateWithKeyAndDeactivateKey(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	prevRunWithKeyFn := activateRunJasnaWithKeyFn
	prevExecFn := activateCheckExecFn
	prevCfgOverride := jasnaOnlineConfigDirOverride
	stateBase = filepath.Join(tmp, "state")
	jasnaOnlineConfigDirOverride = filepath.Join(tmp, "jasna-studio", "config-online")
	defer func() {
		stateBase = prevState
		activateRunJasnaWithKeyFn = prevRunWithKeyFn
		activateCheckExecFn = prevExecFn
		jasnaOnlineConfigDirOverride = prevCfgOverride
	}()

	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	relDir := filepath.Join(jasnaRoot, "releases", "v0.13.1-1796547299-1277")
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	curBin := filepath.Join(relDir, "jasna")
	if err := os.WriteFile(curBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	curLink := filepath.Join(jasnaRoot, "current")
	if err := os.Symlink(relDir, curLink); err != nil {
		// Windows without symlink privilege fallback: create current dir directly
		_ = os.MkdirAll(curLink, 0o755)
		_ = os.WriteFile(filepath.Join(curLink, "jasna"), []byte("#!/bin/sh\n"), 0o755)
	}
	activateCheckExecFn = fileExists

	runStdin := func(payload any, fn func() error) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(raw); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		orig := os.Stdin
		os.Stdin = r
		defer func() {
			os.Stdin = orig
			_ = r.Close()
		}()
		return fn()
	}

	var gotKeyID string
	var gotArgs []string
	activateRunJasnaWithKeyFn = func(_ context.Context, _ string, keyID, _ string, _ bool, args ...string) (string, error) {
		gotKeyID = keyID
		gotArgs = append([]string(nil), args...)
		return "Jasna activated.", nil
	}

	secretCode := "JASNA-SECRET-9999-ABCD"
	if err := runStdin(map[string]string{
		"jasna_root":       jasnaRoot,
		"key_id":           "jkey_01",
		"license_code":     secretCode,
		"code_fingerprint": "deadbeef12345678",
	}, cmdActivate); err != nil {
		t.Fatalf("cmdActivate failed: %v", err)
	}
	if gotKeyID != "" || len(gotArgs) != 3 || gotArgs[2] != secretCode {
		t.Fatalf("unexpected key activation call (must use standard config-online with empty keyID): key=%q args=%v", gotKeyID, gotArgs)
	}

	// Verify NO keys/<key_id> directory, NO .jasna-key-meta.json, and NO plaintext license code saved anywhere under tmp.
	keyDir := filepath.Join(filepath.Dir(jasnaOnlineConfigDirOverride), "keys", "jkey_01")
	if dirExists(keyDir) {
		t.Fatalf("managed key directory %s must NEVER be created on remote node", keyDir)
	}
	_ = filepath.WalkDir(tmp, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if d.Name() == ".jasna-key-meta.json" {
			t.Fatalf(".jasna-key-meta.json must NEVER be written onto remote node (%s)", p)
		}
		raw, err := os.ReadFile(p)
		if err == nil && (strings.Contains(string(raw), secretCode) || strings.Contains(string(raw), "deadbeef12345678")) {
			t.Fatalf("node file %s leaked secret license code or fingerprint", p)
		}
		return nil
	})
	if ids := listLocalJasnaKeyIDs(jasnaRoot); len(ids) != 0 {
		t.Fatalf("listLocalJasnaKeyIDs = %v, want empty (no node-side key dirs)", ids)
	}

	// Verify activation error output containing the plaintext license code is redacted.
	activateRunJasnaWithKeyFn = func(_ context.Context, _ string, _ string, _ string, _ bool, _ ...string) (string, error) {
		return "invalid license " + secretCode + " rejected", errors.New("exit status 1")
	}
	if actErr := runStdin(map[string]string{
		"jasna_root":   jasnaRoot,
		"license_code": secretCode,
	}, cmdActivate); actErr == nil || strings.Contains(actErr.Error(), secretCode) || !strings.Contains(actErr.Error(), "***") {
		t.Fatalf("expected redacted activation error, got: %v", actErr)
	}

	// Pre-create both standard config-online and a leftover legacy keys/<key_id> dir; cmdDeactivateKey removes both.
	legacyTokenFile := filepath.Join(jasnaOnlineConfigDirOverride, "jasna", "license.token")
	if err := os.MkdirAll(filepath.Dir(legacyTokenFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyTokenFile, []byte("activated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runStdin(map[string]string{
		"jasna_root": jasnaRoot,
		"key_id":     "jkey_01",
	}, cmdDeactivateKey); err != nil {
		t.Fatalf("cmdDeactivateKey failed: %v", err)
	}
	if dirExists(jasnaOnlineConfigDirOverride) {
		t.Fatalf("expected standard config-online dir %s to be removed after deactivate-key", jasnaOnlineConfigDirOverride)
	}
	if dirExists(keyDir) {
		t.Fatalf("expected leftover key dir %s to be removed after deactivate-key", keyDir)
	}
}
