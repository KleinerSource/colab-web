package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setupFakeWeightServer(
	t *testing.T,
	payload []byte,
	branch, filename string,
	onRangeReq func(start, end int64, r *http.Request) (status int, stall time.Duration),
) (*httptest.Server, string) {
	t.Helper()
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])
	resolvePath := fmt.Sprintf("/%s/%s", branch, filename)
	cdnPath := "/cdn/" + filename

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case resolvePath:
			w.Header().Set("Location", srv.URL+cdnPath)
			w.Header().Set("X-Linked-Size", strconv.Itoa(len(payload)))
			w.Header().Set("X-Linked-Etag", `"`+shaHex+`"`)
			w.WriteHeader(http.StatusFound)
		case cdnPath:
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Method == http.MethodHead {
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				w.WriteHeader(http.StatusOK)
				return
			}
			rng := r.Header.Get("Range")
			if rng == "" || !strings.HasPrefix(rng, "bytes=") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
			start, _ := strconv.ParseInt(parts[0], 10, 64)
			end, _ := strconv.ParseInt(parts[1], 10, 64)
			if start < 0 || end >= int64(len(payload)) || start > end {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			if onRangeReq != nil {
				st, stall := onRangeReq(start, end, r)
				if stall > 0 {
					select {
					case <-time.After(stall):
					case <-r.Context().Done():
						return
					}
				}
				if st != 0 && st != http.StatusPartialContent {
					w.WriteHeader(st)
					return
				}
			}
			slice := payload[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, shaHex
}

func TestDownloadLTXWeightsChunkedParallelSHA256AndConnectionClose(t *testing.T) {
	payload := make([]byte, 400*1024+137)
	for i := range payload {
		payload[i] = byte((i*31 + 7) % 251)
	}

	var mu sync.Mutex
	var connCloseSeen int
	var reqCount int
	srv, wantSHA := setupFakeWeightServer(t, payload, "0.13.0", "vae.safetensors.enc", func(start, end int64, r *http.Request) (int, time.Duration) {
		mu.Lock()
		reqCount++
		if strings.EqualFold(r.Header.Get("Connection"), "close") || r.Close {
			connCloseSeen++
		}
		mu.Unlock()
		return http.StatusPartialContent, 0
	})

	origBases := ltxWeightSourceBases
	origChunkSz := ltxChunkSizeBytes
	origConc := ltxChunkConcurrency
	t.Cleanup(func() {
		ltxWeightSourceBases = origBases
		ltxChunkSizeBytes = origChunkSz
		ltxChunkConcurrency = origConc
	})
	ltxWeightSourceBases = []string{srv.URL}
	ltxChunkSizeBytes = 64 * 1024
	ltxChunkConcurrency = 4

	dir := t.TempDir()
	var progressUpdates int
	err := downloadLTXWeightsChunked(context.Background(), dir, "0.13.0", []string{"vae.safetensors.enc"}, OfficialWeightDownloadOptions{}, nil, func(float64, string) {
		progressUpdates++
	})
	if err != nil {
		t.Fatalf("downloadLTXWeightsChunked failed: %v", err)
	}

	outPath := filepath.Join(dir, "vae.safetensors.enc")
	gotBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("failed to read downloaded file: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded payload mismatch (got=%d want=%d)", len(gotBytes), len(payload))
	}
	sum := sha256.Sum256(gotBytes)
	if hex.EncodeToString(sum[:]) != wantSHA {
		t.Fatalf("SHA256 mismatch")
	}
	if _, err := os.Stat(outPath + ".chunks.json"); !os.IsNotExist(err) {
		t.Fatalf("expected .chunks.json removed after commit")
	}
	if reqCount < 7 || connCloseSeen == 0 {
		t.Fatalf("expected >=7 chunk requests with Connection: close, got reqCount=%d connClose=%d", reqCount, connCloseSeen)
	}
	if progressUpdates == 0 {
		t.Fatalf("expected progress updates")
	}
}

func TestDownloadLTXWeightsChunkedResumesOnlyPendingChunks(t *testing.T) {
	chunkSz := int64(32 * 1024)
	payload := make([]byte, int(chunkSz*4+1000))
	for i := range payload {
		payload[i] = byte((i*13 + 3) % 199)
	}
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	var mu sync.Mutex
	var requestedStarts []int64
	srv, _ := setupFakeWeightServer(t, payload, "0.13.0", "vae.safetensors.enc", func(start, end int64, r *http.Request) (int, time.Duration) {
		mu.Lock()
		requestedStarts = append(requestedStarts, start)
		mu.Unlock()
		return http.StatusPartialContent, 0
	})

	origBases := ltxWeightSourceBases
	origChunkSz := ltxChunkSizeBytes
	origConc := ltxChunkConcurrency
	t.Cleanup(func() {
		ltxWeightSourceBases = origBases
		ltxChunkSizeBytes = origChunkSz
		ltxChunkConcurrency = origConc
	})
	ltxWeightSourceBases = []string{srv.URL}
	ltxChunkSizeBytes = chunkSz
	ltxChunkConcurrency = 3

	dir := t.TempDir()
	partPath := filepath.Join(dir, "vae.safetensors.enc.part")
	statePath := filepath.Join(dir, "vae.safetensors.enc.chunks.json")

	// Pre-populate .part with chunks 0 and 1 already written accurately, leave chunks 2,3,4 pending.
	partialBuf := make([]byte, len(payload))
	copy(partialBuf[:chunkSz*2], payload[:chunkSz*2])
	if err := os.WriteFile(partPath, partialBuf, 0o644); err != nil {
		t.Fatal(err)
	}
	st := chunkDownloadState{
		TotalSize: int64(len(payload)),
		ChunkSize: chunkSz,
		SHA256:    wantSHA,
		Completed: []int{0, 1},
	}
	rawState, _ := json.Marshal(st)
	if err := os.WriteFile(statePath, rawState, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := downloadLTXWeightsChunked(context.Background(), dir, "0.13.0", []string{"vae.safetensors.enc"}, OfficialWeightDownloadOptions{}, nil, nil); err != nil {
		t.Fatalf("resumed download failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "vae.safetensors.enc"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("resumed file content mismatch: err=%v len=%d/%d", err, len(got), len(payload))
	}

	// Filter out the initial bytes=0-0 probe if any and verify chunks 0 and 1 (32KB..64KB) were NOT re-fetched.
	for _, s := range requestedStarts {
		if s == 0 || s == chunkSz {
			t.Fatalf("expected completed chunks 0 and 1 to be skipped on resume, requestedStarts=%v", requestedStarts)
		}
	}
	if len(requestedStarts) != 3 {
		t.Fatalf("expected exactly 3 remaining chunk requests (chunks 2,3,4), got %v", requestedStarts)
	}
}

func TestDownloadLTXWeightsChunkedStallWatchdogAndRetry(t *testing.T) {
	chunkSz := int64(16 * 1024)
	payload := make([]byte, int(chunkSz*2))
	for i := range payload {
		payload[i] = byte((i + 17) % 241)
	}

	var chunk1Attempts atomic.Int32
	srv, _ := setupFakeWeightServer(t, payload, "0.13.0", "vae.safetensors.enc", func(start, end int64, r *http.Request) (int, time.Duration) {
		if start == chunkSz && chunk1Attempts.Add(1) == 1 {
			// Stall longer than ltxChunkStallTimeout on first attempt of chunk #1.
			return http.StatusPartialContent, 2 * time.Second
		}
		return http.StatusPartialContent, 0
	})

	origBases := ltxWeightSourceBases
	origChunkSz := ltxChunkSizeBytes
	origConc := ltxChunkConcurrency
	origStall := ltxChunkStallTimeout
	origGrace := ltxChunkMinSpeedGrace
	t.Cleanup(func() {
		ltxWeightSourceBases = origBases
		ltxChunkSizeBytes = origChunkSz
		ltxChunkConcurrency = origConc
		ltxChunkStallTimeout = origStall
		ltxChunkMinSpeedGrace = origGrace
	})
	ltxWeightSourceBases = []string{srv.URL}
	ltxChunkSizeBytes = chunkSz
	ltxChunkConcurrency = 2
	ltxChunkStallTimeout = 150 * time.Millisecond
	ltxChunkMinSpeedGrace = 10 * time.Second

	dir := t.TempDir()
	if err := downloadLTXWeightsChunked(context.Background(), dir, "0.13.0", []string{"vae.safetensors.enc"}, OfficialWeightDownloadOptions{}, nil, nil); err != nil {
		t.Fatalf("expected stalled chunk retry to succeed, got %v", err)
	}
	if chunk1Attempts.Load() < 2 {
		t.Fatalf("expected chunk 1 to be retried after stall, attempts=%d", chunk1Attempts.Load())
	}
	got, err := os.ReadFile(filepath.Join(dir, "vae.safetensors.enc"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded file mismatch after stall retry: err=%v", err)
	}
}

func setupOrchestrationFakeEnv(t *testing.T) (jasnaRoot string) {
	t.Helper()
	prevCheck := deployCheckExecFn
	prevDummy := ltxCreateDummyVideoFn
	prevProbe := ltxProbeOfficialFn
	prevChunked := ltxDownloadChunkedFn
	prevAria2 := ltxDownloadAria2Fn
	prevHF := ltxDownloadHFCLIFn
	prevOfficial := ltxRunOfficialPreDownloadFn
	deployCheckExecFn = fileExists
	ltxCreateDummyVideoFn = func(root, dst string) error {
		return os.WriteFile(dst, []byte("dummy"), 0o644)
	}
	t.Cleanup(func() {
		deployCheckExecFn = prevCheck
		ltxCreateDummyVideoFn = prevDummy
		ltxProbeOfficialFn = prevProbe
		ltxDownloadChunkedFn = prevChunked
		ltxDownloadAria2Fn = prevAria2
		ltxDownloadHFCLIFn = prevHF
		ltxRunOfficialPreDownloadFn = prevOfficial
	})

	tmp := t.TempDir()
	jasnaRoot = filepath.Join(tmp, "jasna-pipeline")
	curDir := filepath.Join(jasnaRoot, "current")
	if err := os.MkdirAll(curDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(curDir, "jasna"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return jasnaRoot
}

func TestEnsureLTXModelWeightsAutoUsesChunkedAndOfficialVerify(t *testing.T) {
	jasnaRoot := setupOrchestrationFakeEnv(t)

	var probeCalls int
	var chunkedCalls int
	var officialCalls int

	ltxProbeOfficialFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, sharedWeightDir string) (bool, []string, string, error) {
		probeCalls++
		if probeCalls == 1 {
			return false, []string{"vae.safetensors.enc"}, "LTX model files missing", nil
		}
		return true, nil, "No activation found.", nil
	}
	ltxDownloadChunkedFn = func(ctx context.Context, sharedWeightDir, branch string, missingFiles []string, opts OfficialWeightDownloadOptions, logBoth func(string), onProgress func(float64, string)) error {
		chunkedCalls++
		for _, f := range missingFiles {
			_ = os.WriteFile(filepath.Join(sharedWeightDir, f), make([]byte, 4096), 0o644)
		}
		return nil
	}
	ltxRunOfficialPreDownloadFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, logBoth func(string), onProgress func(float64, string)) ([]string, string, int, error) {
		officialCalls++
		return nil, "", 1, errors.New("should not run official PTY when chunked + probe verify succeed")
	}

	cnt, br, err := ensureLTXModelWeightsOfficial(context.Background(), OfficialWeightDownloadOptions{
		JasnaRoot:    jasnaRoot,
		JasnaVersion: "0.13.0",
		Model:        "ltx-undistilled",
	}, nil, nil)
	if err != nil {
		t.Fatalf("auto orchestration failed: %v", err)
	}
	if cnt != 1 || br != "0.13.0" || probeCalls != 2 || chunkedCalls != 1 || officialCalls != 0 {
		t.Fatalf("unexpected call counts: cnt=%d br=%q probe=%d chunked=%d official=%d", cnt, br, probeCalls, chunkedCalls, officialCalls)
	}
	manifestPath := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", "0.13.0", officialVerifiedWeightsFilename)
	if !fileExists(manifestPath) {
		t.Fatalf("expected .official-verified.json written at %s", manifestPath)
	}
}

func TestEnsureLTXModelWeightsAutoFallsBackToOfficial(t *testing.T) {
	jasnaRoot := setupOrchestrationFakeEnv(t)

	ltxProbeOfficialFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, sharedWeightDir string) (bool, []string, string, error) {
		return false, []string{"vae.safetensors.enc"}, "LTX model files missing", nil
	}
	ltxDownloadChunkedFn = func(ctx context.Context, sharedWeightDir, branch string, missingFiles []string, opts OfficialWeightDownloadOptions, logBoth func(string), onProgress func(float64, string)) error {
		return errors.New("chunked source unreachable")
	}
	ltxDownloadAria2Fn = func(ctx context.Context, sharedWeightDir, branch string, missingFiles []string, opts OfficialWeightDownloadOptions, logBoth func(string), onProgress func(float64, string)) error {
		return errors.New("节点未安装 aria2c")
	}
	ltxDownloadHFCLIFn = func(ctx context.Context, sharedWeightDir, branch string, missingFiles []string, opts OfficialWeightDownloadOptions, logBoth func(string), onProgress func(float64, string)) error {
		return errors.New("节点未安装 hf 或 huggingface-cli")
	}

	var officialCalls int
	ltxRunOfficialPreDownloadFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, logBoth func(string), onProgress func(float64, string)) ([]string, string, int, error) {
		officialCalls++
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--restoration-model-path" {
				_ = os.WriteFile(filepath.Join(args[i+1], "vae.safetensors.enc"), make([]byte, 2048), 0o644)
			}
		}
		return nil, "No activation found.", 1, nil
	}

	cnt, _, err := ensureLTXModelWeightsOfficial(context.Background(), OfficialWeightDownloadOptions{
		JasnaRoot:            jasnaRoot,
		JasnaVersion:         "0.13.0",
		Model:                "ltx-undistilled",
		WeightDownloadMethod: "auto",
	}, nil, nil)
	if err != nil {
		t.Fatalf("expected auto fallback to official to succeed, got %v", err)
	}
	if cnt != 1 || officialCalls != 1 {
		t.Fatalf("unexpected fallback outcome: cnt=%d officialCalls=%d", cnt, officialCalls)
	}
}
