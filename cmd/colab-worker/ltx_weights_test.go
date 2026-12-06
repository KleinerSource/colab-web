package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

func TestParseOfficialTqdmDownloadLine(t *testing.T) {
	pct, detail, ok := parseOfficialTqdmDownloadLine("LTX download:  42%|████      | 6.25G/14.9G [00:45<01:02, 140MB/s]")
	if !ok || pct != 42 || !strings.Contains(detail, "6.25G/14.9G") || !strings.Contains(detail, "140MB/s") {
		t.Fatalf("unexpected tqdm parse: ok=%v pct=%v detail=%q", ok, pct, detail)
	}
	if _, _, ok := parseOfficialTqdmDownloadLine("No activation found."); ok {
		t.Fatalf("expected non-progress line to return ok=false")
	}
}

func TestEnsureLTXModelWeightsOfficialSuccessAtNoActivationBoundary(t *testing.T) {
	prevCheck := deployCheckExecFn
	prevDummy := ltxCreateDummyVideoFn
	prevRun := ltxRunOfficialPreDownloadFn
	deployCheckExecFn = fileExists
	defer func() {
		deployCheckExecFn = prevCheck
		ltxCreateDummyVideoFn = prevDummy
		ltxRunOfficialPreDownloadFn = prevRun
	}()

	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	relDir := filepath.Join(jasnaRoot, "releases", "v0.13.0-1")
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "jasna"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	curLink := filepath.Join(jasnaRoot, "current")
	if err := os.Symlink(relDir, curLink); err != nil {
		// Windows without symlink privilege fallback: create current/jasna directly.
		if err2 := os.MkdirAll(curLink, 0o755); err2 != nil {
			t.Fatal(err2)
		}
		if err2 := os.WriteFile(filepath.Join(curLink, "jasna"), []byte("#!/bin/sh\n"), 0o755); err2 != nil {
			t.Fatal(err2)
		}
	}

	ltxCreateDummyVideoFn = func(root, dst string) error {
		return os.WriteFile(dst, []byte("dummy-mp4"), 0o644)
	}

	var capturedArgs []string
	var capturedEnv []string
	var runCalls int
	ltxRunOfficialPreDownloadFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, logBoth func(string), onProgress func(float64, string)) ([]string, string, int, error) {
		runCalls++
		capturedArgs = append([]string(nil), args...)
		capturedEnv = append([]string(nil), env...)
		if onProgress != nil {
			onProgress(55.0, "8.2G/14.9G | 00:30<00:25, 180MB/s")
		}
		var modelDir string
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--restoration-model-path" {
				modelDir = args[i+1]
				break
			}
		}
		if modelDir == "" {
			t.Fatalf("expected --restoration-model-path in args: %v", args)
		}
		// Simulate official jasna downloading files (even with a future custom name!)
		for _, fname := range []string{"ltx-restore-alpha2-distill2-int8.safetensors.enc", "vae.safetensors.enc", "vae-decoder-full.safetensors.enc"} {
			if err := os.WriteFile(filepath.Join(modelDir, fname), []byte(strings.Repeat("W", 2048)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		combined := "LTX model files missing...\nDownload (14.9 GB)? [y/N]: y\nError: No activation found. Activate Jasna with your License code."
		return []string{"Error: No activation found."}, combined, 1, os.ErrInvalid
	}

	var pctUpdates []float64
	count, branch, err := ensureLTXModelWeightsOfficial(context.Background(), OfficialWeightDownloadOptions{
		JasnaRoot:            jasnaRoot,
		JasnaVersion:         "v0.13.0",
		Model:                "ltx",
		LTXVAEEncoder:        "auto",
		LTXVAEDecoder:        "auto",
		WeightDownloadMethod: "official",
		HTTPProxy:            "http://127.0.0.1:7890",
		HTTPSProxy:           "http://127.0.0.1:7891",
		NoProxy:              "localhost,127.0.0.1",
	}, func(string) {}, func(pct float64, _ string) {
		pctUpdates = append(pctUpdates, pct)
	})
	if err != nil {
		t.Fatalf("expected official pre-download to succeed at activation boundary, got %v", err)
	}
	if count != 3 || branch != "0.13.0" || runCalls != 1 {
		t.Fatalf("unexpected return: count=%d branch=%q runCalls=%d", count, branch, runCalls)
	}
	if len(pctUpdates) < 2 {
		t.Fatalf("expected progress callbacks emitted, got %v", pctUpdates)
	}

	// Verify XDG_CONFIG_HOME is isolated to a temp directory, JASNA_LICENSE_CODE is absent, and proxy env is set
	envMap := map[string]string{}
	for _, entry := range capturedEnv {
		if k, v, ok := strings.Cut(entry, "="); ok {
			envMap[k] = v
		}
	}
	if xdg := envMap["XDG_CONFIG_HOME"]; xdg == "" || !strings.Contains(xdg, "jasna-weights-predl-") {
		t.Fatalf("expected isolated temp XDG_CONFIG_HOME, got %q", xdg)
	}
	if _, hasLic := envMap["JASNA_LICENSE_CODE"]; hasLic {
		t.Fatalf("expected JASNA_LICENSE_CODE stripped from pre-download env")
	}
	if envMap["HTTPS_PROXY"] != "http://127.0.0.1:7891" || envMap["HTTP_PROXY"] != "http://127.0.0.1:7890" {
		t.Fatalf("expected proxy env forwarded, got http=%q https=%q", envMap["HTTP_PROXY"], envMap["HTTPS_PROXY"])
	}
	if !strings.Contains(strings.Join(capturedArgs, " "), "--restoration-model-name ltx") {
		t.Fatalf("expected --restoration-model-name ltx in args: %v", capturedArgs)
	}

	// Verify inspectLTXWeights uses .official-verified.json fast-path and reports Ready=true
	ins := inspectLTXWeights(jasnaRoot, "v0.13.0", "ltx", false, "auto", "auto")
	if !ins.Ready || !ins.FromOfficialManifest || len(ins.PresentFiles) != 3 {
		t.Fatalf("expected Ready=true from official manifest, got %+v", ins)
	}

	// Second call should reuse official manifest fast-path without invoking jasna again!
	count2, _, err2 := ensureLTXModelWeightsOfficial(context.Background(), OfficialWeightDownloadOptions{
		JasnaRoot:     jasnaRoot,
		JasnaVersion:  "v0.13.0",
		Model:         "ltx",
		LTXVAEEncoder: "auto",
		LTXVAEDecoder: "auto",
	}, nil, nil)
	if err2 != nil || count2 != 3 || runCalls != 1 {
		t.Fatalf("expected second call to reuse official manifest offline (runCalls=%d), got count=%d err=%v", runCalls, count2, err2)
	}
}

func TestEnsureLTXModelWeightsOfficialFailsOnDownloadErrorOrLeftoverPart(t *testing.T) {
	prevCheck := deployCheckExecFn
	prevDummy := ltxCreateDummyVideoFn
	prevRun := ltxRunOfficialPreDownloadFn
	deployCheckExecFn = fileExists
	defer func() {
		deployCheckExecFn = prevCheck
		ltxCreateDummyVideoFn = prevDummy
		ltxRunOfficialPreDownloadFn = prevRun
	}()

	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	curDir := filepath.Join(jasnaRoot, "current")
	if err := os.MkdirAll(curDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(curDir, "jasna"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ltxCreateDummyVideoFn = func(root, dst string) error {
		return os.WriteFile(dst, []byte("dummy-mp4"), 0o644)
	}

	// Case 1: Official downloader reports network / checksum failure
	ltxRunOfficialPreDownloadFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, logBoth func(string), onProgress func(float64, string)) ([]string, string, int, error) {
		return nil, "Could not download vae.safetensors.enc (timed out).", 1, os.ErrInvalid
	}
	if _, _, err := ensureLTXModelWeightsOfficial(context.Background(), OfficialWeightDownloadOptions{
		JasnaRoot:            jasnaRoot,
		JasnaVersion:         "0.13.0",
		Model:                "ltx-undistilled",
		WeightDownloadMethod: "official",
	}, nil, nil); err == nil || !strings.Contains(err.Error(), "Could not download") {
		t.Fatalf("expected official download error, got %v", err)
	}

	// Case 2: Leftover .part file even if output mentions No activation
	ltxRunOfficialPreDownloadFn = func(ctx context.Context, curDir, jasnaBin string, args, env []string, logBoth func(string), onProgress func(float64, string)) ([]string, string, int, error) {
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--restoration-model-path" {
				_ = os.WriteFile(filepath.Join(args[i+1], "vae.safetensors.enc.part"), []byte("partial"), 0o644)
			}
		}
		return nil, "No activation found.", 1, os.ErrInvalid
	}
	if _, _, err := ensureLTXModelWeightsOfficial(context.Background(), OfficialWeightDownloadOptions{
		JasnaRoot:            jasnaRoot,
		JasnaVersion:         "0.13.0",
		Model:                "ltx-undistilled",
		WeightDownloadMethod: "official",
	}, nil, nil); err == nil || !strings.Contains(err.Error(), ".part") {
		t.Fatalf("expected leftover .part error, got %v", err)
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

func TestStreamProcessWithPTYHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_PTY_FALLBACK_HELPER") != "1" {
		return
	}
	fmt.Println("helper fallback ok")
	os.Exit(0)
}

func TestStreamProcessWithPTYDoesNotMaskStartError(t *testing.T) {
	origPTY := startProcessPTYFn
	t.Cleanup(func() { startProcessPTYFn = origPTY })

	cmd := exec.Command("")
	startErr := errors.New("operation not permitted")
	startProcessPTYFn = func(c *exec.Cmd, _, _ int) (*os.File, error) {
		// Simulate cmd.Start() having been invoked inside startProcessPTY before failing.
		_ = c.Start()
		return nil, startErr
	}

	_, _, rc, err := streamProcessWithPTY(cmd, true, nil, nil)
	if !errors.Is(err, startErr) {
		t.Fatalf("expected original start error %v, got %v", startErr, err)
	}
	if strings.Contains(err.Error(), "already started") {
		t.Fatalf("expected error not to be masked by exec: already started, got %v", err)
	}
	if rc != 1 {
		t.Fatalf("expected exit code 1, got %d", rc)
	}
}

func TestStreamProcessWithPTYFallsBackOnPTYUnavailable(t *testing.T) {
	origPTY := startProcessPTYFn
	t.Cleanup(func() { startProcessPTYFn = origPTY })

	startProcessPTYFn = func(_ *exec.Cmd, _, _ int) (*os.File, error) {
		return nil, fmt.Errorf("%w: mock unavailable", errPTYUnavailable)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestStreamProcessWithPTYHelperProcess$")
	cmd.Env = append(os.Environ(), "GO_WANT_PTY_FALLBACK_HELPER=1")

	var lines []string
	_, combined, rc, err := streamProcessWithPTY(cmd, true, func(line string, sep byte) {
		if sep == '\n' && strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}, nil)
	if err != nil {
		t.Fatalf("expected clean fallback to streamProcess, got err=%v", err)
	}
	if rc != 0 {
		t.Fatalf("expected exit code 0, got %d", rc)
	}
	if !strings.Contains(combined, "helper fallback ok") {
		t.Fatalf("expected fallback output to contain helper marker, got %q (lines=%v)", combined, lines)
	}
}
