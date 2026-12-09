package main

import (
	"context"
	"encoding/json"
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
		t.Fatalf("cmdActivate with key_id failed: %v", err)
	}
	if gotKeyID != "jkey_01" || len(gotArgs) != 3 || gotArgs[2] != secretCode {
		t.Fatalf("unexpected key activation call: key=%q args=%v", gotKeyID, gotArgs)
	}

	keyDir := resolveJasnaKeyConfigDir(jasnaRoot, "jkey_01")
	metaPath := filepath.Join(keyDir, ".jasna-key-meta.json")
	metaRaw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("expected .jasna-key-meta.json at %s: %v", metaPath, err)
	}
	if strings.Contains(string(metaRaw), secretCode) {
		t.Fatalf("plaintext license code must NEVER be stored in .jasna-key-meta.json")
	}
	if !strings.Contains(string(metaRaw), "deadbeef12345678") {
		t.Fatalf("expected code_fingerprint in meta, got %s", string(metaRaw))
	}

	ids := listLocalJasnaKeyIDs(jasnaRoot)
	if len(ids) != 1 || ids[0] != "jkey_01" {
		t.Fatalf("listLocalJasnaKeyIDs = %v, want [jkey_01]", ids)
	}

	// Activate a second key on the same node and verify fingerprint changes.
	fpBefore := computeConfigOnlineFingerprint(jasnaRoot)
	if err := runStdin(map[string]string{
		"jasna_root":       jasnaRoot,
		"key_id":           "jkey_02",
		"license_code":     "JASNA-OTHER-2222-XYZ",
		"code_fingerprint": "cafebabe87654321",
	}, cmdActivate); err != nil {
		t.Fatalf("cmdActivate second key failed: %v", err)
	}
	fpAfter := computeConfigOnlineFingerprint(jasnaRoot)
	if fpBefore == "" || fpAfter == "" || fpBefore == fpAfter {
		t.Fatalf("expected config-online fingerprint to change on second key activation: before=%q after=%q", fpBefore, fpAfter)
	}

	// Deactivate key 1 cleanly.
	if err := runStdin(map[string]string{
		"jasna_root": jasnaRoot,
		"key_id":     "jkey_01",
	}, cmdDeactivateKey); err != nil {
		t.Fatalf("cmdDeactivateKey failed: %v", err)
	}
	if dirExists(keyDir) {
		t.Fatalf("expected key dir %s to be removed after deactivate-key", keyDir)
	}
	idsAfter := listLocalJasnaKeyIDs(jasnaRoot)
	if len(idsAfter) != 1 || idsAfter[0] != "jkey_02" {
		t.Fatalf("listLocalJasnaKeyIDs after deactivate = %v, want [jkey_02]", idsAfter)
	}
}
