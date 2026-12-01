package config

import (
	"path/filepath"
	"testing"
)

func TestGenerateManagedEd25519Key(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}

	info, err := store.GenerateManagedEd25519Key(false)
	if err != nil {
		t.Fatalf("failed to generate key: %v", err)
	}
	if !info.Supported || info.KeyType != "ssh-ed25519" {
		t.Fatalf("unexpected key info: %+v", info)
	}

	signer, keyPath, err := store.ResolveSSHSigner(false)
	if err != nil {
		t.Fatalf("failed to load generated signer: %v", err)
	}
	if signer.PublicKey().Type() != "ssh-ed25519" || keyPath != info.Path {
		t.Fatalf("unexpected signer or path: %s %s", signer.PublicKey().Type(), keyPath)
	}

	if IsSupportedKeyType("ssh-rsa") {
		t.Fatalf("ssh-rsa must not be marked supported")
	}
}
