package workerbin

import (
	"bytes"
	"testing"
)

func TestWorkerBinEmbedded(t *testing.T) {
	if len(Compressed()) < 1024 {
		t.Fatalf("expected non-trivial compressed worker binary, got %d bytes", len(Compressed()))
	}
	raw, err := Decompressed()
	if err != nil {
		t.Fatalf("Decompressed() failed: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte{0x7f, 'E', 'L', 'F'}) {
		t.Fatalf("expected ELF magic header in decompressed binary")
	}
	sha := SHA256()
	if len(sha) != 64 {
		t.Fatalf("expected 64-char hex sha256, got %q", sha)
	}
}
