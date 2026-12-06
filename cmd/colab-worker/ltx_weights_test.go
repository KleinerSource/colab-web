package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestRequiredLTXWeightFilesMapping(t *testing.T) {
	cases := []struct {
		name       string
		ver, model string
		fast       bool
		enc, dec   string
		want       []string
	}{
		{
			name: "0.13.0 ltx default",
			ver:  "0.13.0", model: "ltx", fast: false, enc: "auto", dec: "auto",
			want: []string{
				"ltx-restore-alpha2-distill2-int8.safetensors.enc",
				"vae.safetensors.enc",
				"vae-decoder-full.safetensors.enc",
			},
		},
		{
			name: "0.13.0 ltx-undistilled default",
			ver:  "v0.13.0", model: "ltx-undistilled", fast: false, enc: "", dec: "",
			want: []string{
				"ltx-restore-alpha1-int8.safetensors.enc",
				"vae.safetensors.enc",
				"vae-decoder-full.safetensors.enc",
			},
		},
		{
			name: "0.13.0 ltx-basic fast auto vae",
			ver:  "0.13.0", model: "ltx-basic", fast: true, enc: "auto", dec: "auto",
			want: []string{
				"ltx-restore-alpha1-distill1-nvfp4.safetensors.enc",
				"vae.safetensors.enc",
				"vae-encoder-half.safetensors.enc",
				"vae-decoder-max.safetensors.enc",
			},
		},
		{
			name: "0.12.1 ltx-4step uses alpha1",
			ver:  "0.12.1", model: "ltx-4step", fast: false, enc: "max", dec: "half",
			want: []string{
				"ltx-restore-alpha1-distill4-int8.safetensors.enc",
				"vae.safetensors.enc",
				"vae-encoder-max.safetensors.enc",
				"vae-decoder-half.safetensors.enc",
			},
		},
		{
			name: "0.13.0 ltx-8step",
			ver:  "0.13.0", model: "ltx-8step", fast: true, enc: "full", dec: "full",
			want: []string{
				"ltx-restore-alpha1-distill8-nvfp4.safetensors.enc",
				"vae.safetensors.enc",
				"vae-decoder-full.safetensors.enc",
			},
		},
		{
			name: "basicvsrpp returns nil",
			ver:  "0.13.0", model: "basicvsrpp",
			want: nil,
		},
	}

	for _, tc := range cases {
		got := requiredLTXWeightFiles(tc.ver, tc.model, tc.fast, tc.enc, tc.dec)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestParseMissingLTXWeightsFromOutput(t *testing.T) {
	sample := `jasna: installation verified.
Error: LTX model files missing in /root/jasna-pipeline/releases/v0.13.0-1796527356-963/model_weights/ltx-restore: ltx-restore-alpha1-int8.safetensors.enc, vae.safetensors.enc, vae-decoder-full.safetensors.enc. Run jasna in a terminal to download them (14.9 GB).`
	got := parseMissingLTXWeightsFromOutput(sample)
	want := []string{
		"ltx-restore-alpha1-int8.safetensors.enc",
		"vae.safetensors.enc",
		"vae-decoder-full.safetensors.enc",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseMissingLTXWeightsFromOutput = %v, want %v", got, want)
	}
}

func TestEnsureLTXModelWeightsResumableAndMirrorFailover(t *testing.T) {
	payload := strings.Repeat("ABCDEF0123456789", 256) // 4096 bytes
	expectedSize := int64(len(payload))
	filename := "vae-decoder-full.safetensors.enc"

	mirror1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "mirror 1 unavailable", http.StatusInternalServerError)
	}))
	defer mirror1.Close()

	var rangeRequests int
	mirror2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".manifest.json") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"payload": map[string]any{"size": expectedSize},
			})
			return
		}
		rng := r.Header.Get("Range")
		if strings.HasPrefix(rng, "bytes=") {
			rangeRequests++
			rawStart := strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-")
			start, err := strconv.Atoi(rawStart)
			if err == nil && start >= 0 && start < len(payload) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)-start))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte(payload[start:]))
				return
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write([]byte(payload))
	}))
	defer mirror2.Close()

	prevMirrors := ltxWeightMirrors
	ltxWeightMirrors = []string{mirror1.URL, mirror2.URL}
	defer func() { ltxWeightMirrors = prevMirrors }()

	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	rel1 := filepath.Join(jasnaRoot, "releases", "v0.13.0-1")
	rel2 := filepath.Join(jasnaRoot, "releases", "v0.13.0-2")
	if err := os.MkdirAll(rel1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rel2, 0o755); err != nil {
		t.Fatal(err)
	}

	// Pre-populate a 1024-byte partial .part file in the shared cache to test Range resume.
	cachePath := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", "0.13.0", filename)
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath+".part", []byte(payload[:1024]), 0o644); err != nil {
		t.Fatal(err)
	}

	var logs []string
	err := ensureLTXModelWeightsForFiles(context.Background(), jasnaRoot, rel1, "0.13.0", []string{filename}, func(s string) {
		logs = append(logs, s)
	})
	if err != nil {
		t.Fatalf("ensureLTXModelWeightsForFiles failed: %v (logs=%v)", err, logs)
	}
	if rangeRequests == 0 {
		t.Fatalf("expected Range resume request to mirror2")
	}

	gotCache, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("expected completed cache file at %s: %v", cachePath, err)
	}
	if string(gotCache) != payload {
		t.Fatalf("cache payload mismatch: got %d bytes, want %d", len(gotCache), len(payload))
	}

	rel1Weight := filepath.Join(rel1, "model_weights", "ltx-restore", filename)
	gotRel1, err := os.ReadFile(rel1Weight)
	if err != nil || string(gotRel1) != payload {
		t.Fatalf("expected rel1 weight file to match payload: err=%v len=%d", err, len(gotRel1))
	}

	// Stop mirror2 completely and verify a new release dir reuses the shared cache with zero network access.
	mirror2.Close()
	if err := ensureLTXModelWeightsForFiles(context.Background(), jasnaRoot, rel2, "0.13.0", []string{filename}, nil); err != nil {
		t.Fatalf("expected rel2 to reuse cached weight offline, got %v", err)
	}
	rel2Weight := filepath.Join(rel2, "model_weights", "ltx-restore", filename)
	gotRel2, err := os.ReadFile(rel2Weight)
	if err != nil || string(gotRel2) != payload {
		t.Fatalf("expected rel2 weight file to match cached payload: err=%v len=%d", err, len(gotRel2))
	}
}

func TestInspectLTXWeightsPresentMissingPartialAndNonLTX(t *testing.T) {
	// 1. Non-LTX model requires no weights
	nonLTX := inspectLTXWeights(t.TempDir(), "0.13.0", "basicvsrpp", false, "auto", "auto")
	if nonLTX.Required || !nonLTX.Ready {
		t.Fatalf("expected basicvsrpp to require no weights and be ready, got %+v", nonLTX)
	}

	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	branch := "0.13.0"
	cacheDir := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	reqFiles := requiredLTXWeightFiles("0.13.0", "ltx", false, "auto", "auto")
	if len(reqFiles) != 3 {
		t.Fatalf("expected 3 required files for ltx, got %v", reqFiles)
	}

	// 2. Partial state: first file complete (>1 MiB), second file .part, third file missing
	bigPayload := make([]byte, 1024*1024+16)
	if err := os.WriteFile(filepath.Join(cacheDir, reqFiles[0]), bigPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, reqFiles[1]+".part"), []byte("partial-chunk"), 0o644); err != nil {
		t.Fatal(err)
	}

	partialRes := inspectLTXWeights(jasnaRoot, "0.13.0", "ltx", false, "auto", "auto")
	if !partialRes.Required || partialRes.Ready {
		t.Fatalf("expected partial weights inspection to report not ready, got %+v", partialRes)
	}
	if !reflect.DeepEqual(partialRes.PresentFiles, []string{reqFiles[0]}) {
		t.Fatalf("unexpected present files: %v", partialRes.PresentFiles)
	}
	if !reflect.DeepEqual(partialRes.MissingFiles, []string{reqFiles[1], reqFiles[2]}) {
		t.Fatalf("unexpected missing files: %v", partialRes.MissingFiles)
	}
	if !reflect.DeepEqual(partialRes.PartialFiles, []string{reqFiles[1]}) {
		t.Fatalf("unexpected partial files: %v", partialRes.PartialFiles)
	}

	// 3. Complete state: all files valid
	for _, f := range reqFiles[1:] {
		if err := os.WriteFile(filepath.Join(cacheDir, f), bigPayload, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	readyRes := inspectLTXWeights(jasnaRoot, "0.13.0", "ltx", false, "auto", "auto")
	if !readyRes.Ready || len(readyRes.MissingFiles) != 0 || len(readyRes.PresentFiles) != len(reqFiles) {
		t.Fatalf("expected ready weights inspection, got %+v", readyRes)
	}
	if readyRes.TotalBytes != int64(len(reqFiles)*len(bigPayload)) {
		t.Fatalf("unexpected total bytes: got %d, want %d", readyRes.TotalBytes, len(reqFiles)*len(bigPayload))
	}
}

func TestNewLTXWeightHTTPClientProxyAndNoProxy(t *testing.T) {
	prev := ltxWeightHTTPClient
	ltxWeightHTTPClient = nil
	defer func() { ltxWeightHTTPClient = prev }()

	c := newLTXWeightHTTPClient("http://127.0.0.1:7890", "http://127.0.0.1:7891", "hf-mirror.com,.internal.local")
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("expected http.Transport with Proxy function")
	}

	reqHF, _ := http.NewRequest(http.MethodGet, "https://huggingface.co/Kruk2/ltx-restore/resolve/0.13.0/vae.safetensors.enc", nil)
	proxyURL, err := tr.Proxy(reqHF)
	if err != nil || proxyURL == nil || proxyURL.String() != "http://127.0.0.1:7891" {
		t.Fatalf("expected https proxy http://127.0.0.1:7891 for huggingface.co, got %v (err=%v)", proxyURL, err)
	}

	reqBypass, _ := http.NewRequest(http.MethodGet, "https://hf-mirror.com/Kruk2/ltx-restore/resolve/0.13.0/vae.safetensors.enc", nil)
	bypassURL, err := tr.Proxy(reqBypass)
	if err != nil || bypassURL != nil {
		t.Fatalf("expected no_proxy bypass for hf-mirror.com, got %v (err=%v)", bypassURL, err)
	}
}
