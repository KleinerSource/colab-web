//go:build ignore

package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	tmpBin, err := os.CreateTemp("", "colab-worker-linux-*")
	if err != nil {
		panic(err)
	}
	tmpBinPath := tmpBin.Name()
	_ = tmpBin.Close()
	defer os.Remove(tmpBinPath)

	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-trimpath", "-o", tmpBinPath, "../../cmd/colab-worker")
	cmd.Env = append(os.Environ(),
		"CGO_ENABLED=0",
		"GOOS=linux",
		"GOARCH=amd64",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to cross-compile colab-worker: %v\n", err)
		os.Exit(1)
	}

	raw, err := os.ReadFile(tmpBinPath)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)

	outPath := filepath.Join(".", "worker_linux_amd64.gz")
	tmpGz := outPath + ".tmp"
	f, err := os.OpenFile(tmpGz, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		panic(err)
	}
	gw, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmpGz)
		panic(err)
	}
	if _, err := io.WriteString(gw, ""); err != nil {
		panic(err)
	}
	if _, err := gw.Write(raw); err != nil {
		_ = gw.Close()
		_ = f.Close()
		_ = os.Remove(tmpGz)
		panic(err)
	}
	if err := gw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpGz)
		panic(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpGz)
		panic(err)
	}
	if err := os.Rename(tmpGz, outPath); err != nil {
		_ = os.Remove(tmpGz)
		panic(err)
	}

	gzInfo, err := os.Stat(outPath)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Built worker_linux_amd64.gz: raw=%d bytes, gz=%d bytes, sha256=%s\n",
		len(raw), gzInfo.Size(), hex.EncodeToString(sum[:]))
}
