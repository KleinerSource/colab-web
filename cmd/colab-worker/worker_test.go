package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeAndRenameSuffix(t *testing.T) {
	if got := normalizeSuffix("bin"); got != ".bin" {
		t.Fatalf("normalizeSuffix(bin) = %q, want .bin", got)
	}
	if got := normalizeSuffix(""); got != "" {
		t.Fatalf("normalizeSuffix('') = %q, want ''", got)
	}

	tmp := t.TempDir()
	src := filepath.Join(tmp, "output-restored.mkv")
	if err := os.WriteFile(src, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs []string
	renamed, err := renameFileWithSuffix(src, ".bin", func(s string) { logs = append(logs, s) })
	if err != nil {
		t.Fatalf("renameFileWithSuffix failed: %v", err)
	}
	want := filepath.Join(tmp, "output-restored.bin")
	if renamed != want || !fileExists(want) || fileExists(src) {
		t.Fatalf("unexpected rename result: %q -> %q", src, renamed)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "重命名后缀为 .bin") {
		t.Fatalf("expected rename log, got %v", logs)
	}
}

func TestCopyToDriveMount(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "clip.bin")
	dst := filepath.Join(tmp, "drive", "clip.bin")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("ABCDEF0123456789"), 4096)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	var logs []string
	if err := copyToDriveMount(src, dst, func(s string) { logs = append(logs, s) }); err != nil {
		t.Fatalf("copyToDriveMount failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("copied bytes mismatch (err=%v, len=%d)", err, len(got))
	}
	if len(logs) == 0 || !strings.Contains(logs[len(logs)-1], "[DRIVE_COPY] 100.0%") {
		t.Fatalf("expected [DRIVE_COPY] 100.0%% progress log, got %v", logs)
	}
}

func TestDownloadFileHTTPRangeResume(t *testing.T) {
	fullContent := bytes.Repeat([]byte("0123456789abcdef"), 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if strings.HasPrefix(rng, "bytes=512-") {
			w.Header().Set("Content-Length", "15872")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(fullContent[512:])
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fullContent)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "video.mp4")
	partPath := outPath + ".part"
	metaPath := partPath + ".url.sha256"
	urlStr := srv.URL + "/video.mp4"

	// Seed partial file + matching URL sha256
	if err := os.WriteFile(partPath, fullContent[:512], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, []byte(computeSHA256Hex(urlStr)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := downloadFileHTTP(context.Background(), urlStr, outPath, true, nil, nil); err != nil {
		t.Fatalf("downloadFileHTTP failed: %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil || !bytes.Equal(got, fullContent) {
		t.Fatalf("resumed content mismatch (err=%v, len=%d)", err, len(got))
	}
	if fileExists(partPath) || fileExists(metaPath) {
		t.Fatalf("expected .part and metadata files to be cleaned up")
	}

	// Mismatched source URL on existing .part must fail
	outPath2 := filepath.Join(tmp, "video2.mp4")
	_ = os.WriteFile(outPath2+".part", []byte("partial"), 0o600)
	_ = os.WriteFile(outPath2+".part.url.sha256", []byte("wrongsha\n"), 0o600)
	if err := downloadFileHTTP(context.Background(), urlStr, outPath2, true, nil, nil); err == nil {
		t.Fatalf("expected error on mismatched source URL sha256")
	}
}

func TestPostExportHookAndReorder(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	stateBase = tmp
	defer func() { stateBase = prevState }()

	marker := filepath.Join(tmp, "export.ok")
	tsv := filepath.Join(tmp, "exported.tsv")
	if err := cmdPostExportHook([]string{"--marker", marker, "--exported-tsv", tsv, "--input", "/in.mp4", "--output", "/out.mkv"}); err != nil {
		t.Fatalf("cmdPostExportHook failed: %v", err)
	}
	if !fileExists(marker) || !fileExists(tsv) {
		t.Fatalf("expected marker and tsv to be created")
	}

	// Queue reorder test
	for _, id := range []string{"jasna_11111111", "jasna_22222222"} {
		tdir := filepath.Join(tmp, id)
		_ = os.MkdirAll(tdir, 0o700)
		_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), TaskManifest{ID: id})
		_ = saveJSONAtomic(filepath.Join(tdir, "status.json"), TaskStatus{ID: id, Stage: "waiting", CreatedAt: "2026-12-01T00:00:00Z"})
	}
	ordered, err := reorderWaitingLocked([]string{"jasna_22222222", "jasna_11111111"})
	if err != nil {
		t.Fatalf("reorderWaitingLocked failed: %v", err)
	}
	if len(ordered) != 2 || ordered[0] != "jasna_22222222" || ordered[1] != "jasna_11111111" {
		t.Fatalf("unexpected reorder result: %v", ordered)
	}
	var st2 TaskStatus
	_ = loadJSON(filepath.Join(tmp, "jasna_22222222", "status.json"), &st2)
	if st2.QueueOrder != 1 {
		t.Fatalf("expected jasna_22222222 queue_order=1, got %d", st2.QueueOrder)
	}
}

func TestDeleteTaskAndDownloadRecord(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	prevDlState := downloadStateBase
	stateBase = filepath.Join(tmp, "jasna")
	downloadStateBase = filepath.Join(tmp, "downloads")
	defer func() {
		stateBase = prevState
		downloadStateBase = prevDlState
	}()

	// Seed inference tasks (terminal + active + waiting) and an output file outside stateBase
	outputDir := filepath.Join(tmp, "outputs")
	_ = os.MkdirAll(outputDir, 0o755)
	outputFile := filepath.Join(outputDir, "kept.mkv")
	_ = os.WriteFile(outputFile, []byte("video"), 0o600)

	for _, tc := range []struct {
		id    string
		stage string
	}{
		{"jasna_aaaa1111", "succeeded"},
		{"jasna_aaaa2222", "failed"},
		{"jasna_aaaa3333", "cancelled"},
		{"jasna_bbbb1111", "waiting"},
		{"jasna_bbbb2222", "denoising"},
	} {
		tdir := filepath.Join(stateBase, tc.id)
		_ = os.MkdirAll(tdir, 0o700)
		_ = saveJSONAtomic(filepath.Join(tdir, "status.json"), TaskStatus{
			ID:         tc.id,
			Stage:      tc.stage,
			OutputPath: outputFile,
		})
	}

	// Terminal records delete cleanly while preserving output files
	for _, id := range []string{"jasna_aaaa1111", "jasna_aaaa2222", "jasna_aaaa3333"} {
		if err := deleteTaskLocked(id); err != nil {
			t.Fatalf("deleteTaskLocked(%s) failed: %v", id, err)
		}
		if fileExists(filepath.Join(stateBase, id)) {
			t.Fatalf("expected %s state dir removed", id)
		}
	}
	if !fileExists(outputFile) {
		t.Fatalf("expected user output video %s to be preserved", outputFile)
	}

	// Idempotent when task state dir does not exist (e.g. local_only)
	if err := deleteTaskLocked("jasna_cccc9999"); err != nil {
		t.Fatalf("expected idempotent delete for absent dir, got %v", err)
	}

	// Waiting and active tasks must be rejected
	for _, id := range []string{"jasna_bbbb1111", "jasna_bbbb2222", "deploy", "../escape"} {
		if err := deleteTaskLocked(id); err == nil {
			t.Fatalf("expected deleteTaskLocked(%s) to fail", id)
		}
	}

	// Seed download batches (terminal + active) and downloaded file outside downloadStateBase
	dlOut := filepath.Join(outputDir, "downloaded.mp4")
	_ = os.WriteFile(dlOut, []byte("dl"), 0o600)
	for _, tc := range []struct {
		id    string
		stage string
	}{
		{"dl_1111aaaa", "succeeded"},
		{"dl_2222aaaa", "partial"},
		{"dl_3333aaaa", "failed"},
		{"dl_4444aaaa", "cancelled"},
		{"dl_5555bbbb", "downloading"},
		{"dl_6666bbbb", "queued"},
	} {
		bdir := filepath.Join(downloadStateBase, tc.id)
		_ = os.MkdirAll(bdir, 0o700)
		_ = saveJSONAtomic(filepath.Join(bdir, "status.json"), DownloadBatchStatus{
			ID:        tc.id,
			Stage:     tc.stage,
			TargetDir: outputDir,
		})
	}

	for _, id := range []string{"dl_1111aaaa", "dl_2222aaaa", "dl_3333aaaa", "dl_4444aaaa"} {
		if err := deleteDownloadBatch(id); err != nil {
			t.Fatalf("deleteDownloadBatch(%s) failed: %v", id, err)
		}
		if fileExists(filepath.Join(downloadStateBase, id)) {
			t.Fatalf("expected %s state dir removed", id)
		}
	}
	if !fileExists(dlOut) {
		t.Fatalf("expected downloaded file %s to be preserved", dlOut)
	}
	if err := deleteDownloadBatch("dl_9999cccc"); err != nil {
		t.Fatalf("expected idempotent download delete for absent dir, got %v", err)
	}
	for _, id := range []string{"dl_5555bbbb", "dl_6666bbbb", "invalid_id"} {
		if err := deleteDownloadBatch(id); err == nil {
			t.Fatalf("expected deleteDownloadBatch(%s) to fail", id)
		}
	}
}

func TestHasTaskRunnerRequiresManifest(t *testing.T) {
	tmp := t.TempDir()

	noManifestDir := filepath.Join(tmp, "jasna_1111aaaa")
	_ = os.MkdirAll(noManifestDir, 0o700)
	if hasTaskRunner(noManifestDir) {
		t.Fatalf("expected task dir without manifest.json to not have runner")
	}

	workerDir := filepath.Join(tmp, "jasna_2222bbbb")
	_ = os.MkdirAll(workerDir, 0o700)
	_ = saveJSONAtomic(filepath.Join(workerDir, "manifest.json"), TaskManifest{Runner: "colab-worker", ID: "jasna_2222bbbb", InputSource: "batch"})
	if !hasTaskRunner(workerDir) {
		t.Fatalf("expected task dir with manifest.json to have runner")
	}
}

func TestComputeSpecSignatureDeterministic(t *testing.T) {
	tmp := t.TempDir()
	inFile := filepath.Join(tmp, "in.mp4")
	_ = os.WriteFile(inFile, []byte("video"), 0o600)

	m := &TaskManifest{
		Mode:          "run",
		Model:         "ltx-undistilled",
		Codec:         "hevc",
		CQ:            20,
		LTXOverlap:    17,
		LTXVAEEncoder: "auto",
		LTXVAEDecoder: "auto",
		LTXSeed:       20260923,
		Upscale:       "none",
		UpscaleHeight: 1080,
	}
	outFile := filepath.Join(tmp, "out.mkv")
	curTarget := "/root/jasna-pipeline/releases/v0.12.3"

	sig1 := computeSpecSignature(m, inFile, outFile, curTarget, false)
	sig2 := computeSpecSignature(m, inFile, outFile, curTarget, false)
	if sig1 == "" || sig1 != sig2 {
		t.Fatalf("expected deterministic non-empty signature, got %q vs %q", sig1, sig2)
	}
	m.CQ = 18
	sig3 := computeSpecSignature(m, inFile, outFile, curTarget, false)
	if sig3 == sig1 {
		t.Fatalf("expected signature to change when CQ changes")
	}

	inDir := filepath.Join(tmp, "in_dir")
	outDir := filepath.Join(tmp, "out_dir")
	dirM := &TaskManifest{
		Mode:          "run",
		Model:         "ltx-undistilled",
		Codec:         "hevc",
		CQ:            20,
		OutputPattern: "{original}-LTX",
		OutputFormat:  "mp4",
		LTXOverlap:    17,
		LTXVAEEncoder: "auto",
		LTXVAEDecoder: "auto",
		LTXSeed:       20260923,
		Upscale:       "none",
		UpscaleHeight: 1080,
	}
	dirSigMP4 := computeSpecSignature(dirM, inDir, outDir, curTarget, true)
	dirM.OutputFormat = "mkv"
	dirSigMKV := computeSpecSignature(dirM, inDir, outDir, curTarget, true)
	if dirSigMP4 == dirSigMKV {
		t.Fatalf("expected dir spec signature to differ between mp4 and mkv")
	}
}

func TestSelfExePathStripsDeletedAndPrefersCanonical(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	stateBase = tmp
	defer func() { stateBase = prevState }()

	exe := selfExePath()
	if strings.HasSuffix(exe, " (deleted)") {
		t.Fatalf("selfExePath must never contain (deleted) suffix: %q", exe)
	}

	canonical := filepath.Join(tmp, "colab-worker")
	_ = os.WriteFile(canonical, []byte("bin"), 0o755)
	if got := selfExePath(); got != canonical {
		// On Windows where mode 0o755 isn't POSIX x-bit, check only that no (deleted) is returned;
		// on Linux/Unix POSIX executable check will match canonical.
		if isExecFile(canonical) {
			t.Fatalf("expected canonical path %q, got %q", canonical, got)
		}
	}
}

func TestUpgradeWorkerWritesMeta(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	prevDlState := downloadStateBase
	stateBase = filepath.Join(tmp, "state")
	downloadStateBase = filepath.Join(tmp, "dl")
	defer func() {
		stateBase = prevState
		downloadStateBase = prevDlState
	}()
	_ = os.MkdirAll(stateBase, 0o700)

	if err := cmdUpgradeWorker([]string{"--jasna-root", filepath.Join(tmp, "jasna-root"), "--worker-sha", "abc123"}); err != nil {
		t.Fatalf("cmdUpgradeWorker failed: %v", err)
	}

	var meta map[string]any
	if err := loadJSON(filepath.Join(stateBase, "worker_meta.json"), &meta); err != nil {
		t.Fatalf("expected worker_meta.json written, err=%v", err)
	}
	if meta["worker_version"] != workerVersion || meta["worker_sha256"] != "abc123" {
		t.Fatalf("unexpected worker_meta.json content: %+v", meta)
	}
}

func TestUpgradeWorkerAllowsNativeTasks(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	prevDlState := downloadStateBase
	stateBase = filepath.Join(tmp, "state")
	downloadStateBase = filepath.Join(tmp, "dl")
	defer func() {
		stateBase = prevState
		downloadStateBase = prevDlState
	}()
	_ = os.MkdirAll(stateBase, 0o700)
	_ = os.MkdirAll(downloadStateBase, 0o700)

	jasnaRoot := filepath.Join(tmp, "jasna-root")
	_ = os.MkdirAll(filepath.Join(jasnaRoot, "locks"), 0o700)

	nativeTaskDir := filepath.Join(stateBase, "jasna_native01")
	_ = os.MkdirAll(nativeTaskDir, 0o700)
	_ = saveJSONAtomic(filepath.Join(nativeTaskDir, "manifest.json"), TaskManifest{
		Runner:      "colab-worker",
		ID:          "jasna_native01",
		InputSource: "url",
	})
	_ = saveJSONAtomic(filepath.Join(nativeTaskDir, "status.json"), TaskStatus{
		ID:          "jasna_native01",
		Session:     "g4",
		Stage:       "processing",
		TmuxSession: "cw_jasna_native01",
	})

	nativeDlDir := filepath.Join(downloadStateBase, "dl_native01")
	_ = os.MkdirAll(nativeDlDir, 0o700)
	_ = saveJSONAtomic(filepath.Join(nativeDlDir, "status.json"), DownloadBatchStatus{
		ID:          "dl_native01",
		Session:     "g4",
		Stage:       "downloading",
		TmuxSession: "cw_dl_native01",
	})

	if err := cmdUpgradeWorker([]string{"--jasna-root", jasnaRoot, "--worker-sha", "sha-native"}); err != nil {
		t.Fatalf("expected cmdUpgradeWorker to succeed with native tasks present, got %v", err)
	}
	var st TaskStatus
	if err := loadJSON(filepath.Join(nativeTaskDir, "status.json"), &st); err != nil || st.Stage != "processing" {
		t.Fatalf("expected native task status preserved untouched, err=%v st=%+v", err, st)
	}
}

func TestDownloadQueueMergesIntoActiveBatchAndEnforcesConcurrency(t *testing.T) {
	tmp := t.TempDir()
	prevDlState := downloadStateBase
	downloadStateBase = filepath.Join(tmp, "dl")
	defer func() { downloadStateBase = prevDlState }()

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var startedCnt atomic.Int32
	firstGate := make(chan struct{})
	var gateOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		n := startedCnt.Add(1)
		if n <= 2 {
			<-firstGate
		} else {
			time.Sleep(40 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("video-payload-" + r.URL.Path))
	}))
	defer srv.Close()

	dirA := filepath.Join(tmp, "dirA")
	dirB := filepath.Join(tmp, "dirB")

	req1 := DownloadSubmitRequest{
		Manifest: DownloadManifest{
			BatchID:      "dl_1111aaaa",
			Session:      "g4",
			TargetDir:    dirA,
			Concurrency:  2,
			SkipExisting: true,
			SkipProbe:    true,
			Items: []DownloadItemStatus{
				{Index: 0, URL: srv.URL + "/a1", FileName: "v1.mp4", OutputPath: filepath.Join(dirA, "v1.mp4"), Stage: "pending"},
				{Index: 1, URL: srv.URL + "/a2", FileName: "v2.mp4", OutputPath: filepath.Join(dirA, "v2.mp4"), Stage: "pending"},
				{Index: 2, URL: srv.URL + "/a3", FileName: "v3.mp4", OutputPath: filepath.Join(dirA, "v3.mp4"), Stage: "pending"},
			},
		},
		Status: DownloadBatchStatus{
			ID:           "dl_1111aaaa",
			TabID:        "dl_1111aaaa",
			TmuxSession:  "cw_dl_1111aaaa",
			Session:      "g4",
			TargetDir:    dirA,
			Concurrency:  2,
			SkipExisting: true,
			SkipProbe:    true,
			Stage:        "queued",
			Total:        3,
			CreatedAt:    "2026-12-01T10:00:00Z",
			StartedAt:    "2026-12-01T10:00:00Z",
			Items: []DownloadItemStatus{
				{Index: 0, URL: srv.URL + "/a1", FileName: "v1.mp4", OutputPath: filepath.Join(dirA, "v1.mp4"), Stage: "pending"},
				{Index: 1, URL: srv.URL + "/a2", FileName: "v2.mp4", OutputPath: filepath.Join(dirA, "v2.mp4"), Stage: "pending"},
				{Index: 2, URL: srv.URL + "/a3", FileName: "v3.mp4", OutputPath: filepath.Join(dirA, "v3.mp4"), Stage: "pending"},
			},
		},
	}

	aliveTmux := map[string]bool{}
	var tmuxLaunches atomic.Int32
	isAlive := func(name string) bool { return aliveTmux[name] }

	res1, err := submitDownloadLocked(req1, isAlive, func(tmuxName, bid string) error {
		tmuxLaunches.Add(1)
		aliveTmux[tmuxName] = true
		return nil
	})
	if err != nil {
		t.Fatalf("submit 1 failed: %v", err)
	}
	if res1.Merged || tmuxLaunches.Load() != 1 {
		t.Fatalf("expected initial batch not merged with 1 tmux launch, got %+v", res1)
	}

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- runDownloadBatch(context.Background(), "dl_1111aaaa")
	}()

	// Wait until 2 workers are blocked at firstGate (strictly bounded at 2).
	deadline := time.Now().Add(3 * time.Second)
	for startedCnt.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if startedCnt.Load() != 2 {
		gateOnce.Do(func() { close(firstGate) })
		t.Fatalf("expected exactly 2 concurrent downloads started initially, got %d", startedCnt.Load())
	}

	// Submit batch #2 while batch #1 is actively running:
	// - same URL + outputPath for v3.mp4 should be deduplicated (skippedDup=1)
	// - different URL colliding on v1.mp4 in dirA should auto-rename to v1_2.mp4
	// - different target dir (dirB/b1.mp4) should also work
	req2 := DownloadSubmitRequest{
		Manifest: DownloadManifest{
			BatchID:      "dl_2222bbbb",
			Session:      "g4",
			TargetDir:    dirA,
			Concurrency:  2,
			SkipExisting: true,
			SkipProbe:    true,
			Items: []DownloadItemStatus{
				{Index: 0, URL: srv.URL + "/a3", FileName: "v3.mp4", OutputPath: filepath.Join(dirA, "v3.mp4"), Stage: "pending"},
				{Index: 1, URL: srv.URL + "/new1", FileName: "v1.mp4", OutputPath: filepath.Join(dirA, "v1.mp4"), Stage: "pending"},
				{Index: 2, URL: srv.URL + "/b1", FileName: "b1.mp4", OutputPath: filepath.Join(dirB, "b1.mp4"), Stage: "pending"},
			},
		},
		Status: DownloadBatchStatus{
			ID:           "dl_2222bbbb",
			TabID:        "dl_2222bbbb",
			TmuxSession:  "cw_dl_2222bbbb",
			Session:      "g4",
			TargetDir:    dirA,
			Concurrency:  2,
			SkipExisting: true,
			SkipProbe:    true,
			Stage:        "queued",
			Total:        3,
			CreatedAt:    "2026-12-01T10:00:05Z",
			Items: []DownloadItemStatus{
				{Index: 0, URL: srv.URL + "/a3", FileName: "v3.mp4", OutputPath: filepath.Join(dirA, "v3.mp4"), Stage: "pending"},
				{Index: 1, URL: srv.URL + "/new1", FileName: "v1.mp4", OutputPath: filepath.Join(dirA, "v1.mp4"), Stage: "pending"},
				{Index: 2, URL: srv.URL + "/b1", FileName: "b1.mp4", OutputPath: filepath.Join(dirB, "b1.mp4"), Stage: "pending"},
			},
		},
	}

	res2, err := submitDownloadLocked(req2, isAlive, func(tmuxName, bid string) error {
		tmuxLaunches.Add(1)
		return nil
	})
	if err != nil {
		gateOnce.Do(func() { close(firstGate) })
		t.Fatalf("submit 2 failed: %v", err)
	}
	if !res2.Merged || res2.Batch.ID != "dl_1111aaaa" {
		gateOnce.Do(func() { close(firstGate) })
		t.Fatalf("expected submit 2 merged into dl_1111aaaa, got %+v", res2)
	}
	if tmuxLaunches.Load() != 1 {
		gateOnce.Do(func() { close(firstGate) })
		t.Fatalf("expected NO second tmux session launched when merging, total=%d", tmuxLaunches.Load())
	}
	if res2.AddedCount != 2 || res2.SkippedDuplicates != 1 || res2.Batch.Total != 5 {
		gateOnce.Do(func() { close(firstGate) })
		t.Fatalf("unexpected merge counts: added=%d skipped=%d total=%d", res2.AddedCount, res2.SkippedDuplicates, res2.Batch.Total)
	}
	if fileExists(filepath.Join(downloadStateBase, "dl_2222bbbb")) {
		gateOnce.Do(func() { close(firstGate) })
		t.Fatalf("expected merged batch dl_2222bbbb NOT to create a separate state dir")
	}

	// Unblock downloads and wait for unified queue completion
	gateOnce.Do(func() { close(firstGate) })
	if err := <-runErrCh; err != nil {
		t.Fatalf("runDownloadBatch returned error: %v", err)
	}

	if peak := maxInFlight.Load(); peak > 2 {
		t.Fatalf("strict concurrency violated: peak inFlight=%d, want <= 2", peak)
	}

	var finalSt DownloadBatchStatus
	if err := loadJSON(filepath.Join(downloadStateBase, "dl_1111aaaa", "status.json"), &finalSt); err != nil {
		t.Fatalf("failed reading final status.json: %v", err)
	}
	if finalSt.Stage != "succeeded" || finalSt.Total != 5 || finalSt.Completed != 5 || finalSt.Progress != 100 {
		t.Fatalf("unexpected final merged status: stage=%s total=%d completed=%d progress=%.1f",
			finalSt.Stage, finalSt.Total, finalSt.Completed, finalSt.Progress)
	}
	for _, wantFile := range []string{
		filepath.Join(dirA, "v1.mp4"),
		filepath.Join(dirA, "v2.mp4"),
		filepath.Join(dirA, "v3.mp4"),
		filepath.Join(dirA, "v1_2.mp4"),
		filepath.Join(dirB, "b1.mp4"),
	} {
		if !fileExists(wantFile) {
			t.Fatalf("expected downloaded file missing: %s", wantFile)
		}
	}
}

func TestParseJasnaVersionOutput(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		stderr string
		want   string
	}{
		{
			name:   "stderr checking banner ignored with clean stdout",
			stdout: "Jasna 0.12.5\n",
			stderr: "Jasna: checking the installation...\n",
			want:   "0.12.5",
		},
		{
			name:   "both lines combined with banner first",
			stdout: "Jasna: checking the installation...\n0.12.5\n",
			stderr: "",
			want:   "0.12.5",
		},
		{
			name:   "banner only yields empty",
			stdout: "",
			stderr: "Jasna: checking the installation...\n",
			want:   "",
		},
	}
	for _, tc := range cases {
		if got := parseJasnaVersionOutput(tc.stdout, tc.stderr); got != tc.want {
			t.Fatalf("%s: parseJasnaVersionOutput = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseProcMeminfoAndCPU(t *testing.T) {
	memSample := "MemTotal:       134217728 kB\nMemFree:         2097152 kB\nMemAvailable:   100663296 kB\n"
	usedGB, totalGB := parseMeminfoGB(memSample)
	if totalGB != 128.0 || usedGB != 32.0 {
		t.Fatalf("parseMeminfoGB = (used=%.1f, total=%.1f), want (32.0, 128.0)", usedGB, totalGB)
	}

	s1 := "cpu  1000 0 500 8500 0 0 0 0 0 0\ncpu0 500 0 250 4250\n"
	s2 := "cpu  1500 0 500 9000 0 0 0 0 0 0\ncpu0 750 0 250 4500\n"
	t1, i1, ok1 := parseProcStatCPU(s1)
	t2, i2, ok2 := parseProcStatCPU(s2)
	if !ok1 || !ok2 {
		t.Fatalf("expected parseProcStatCPU ok=true, got ok1=%v ok2=%v", ok1, ok2)
	}
	pct := computeCPUDeltaPercent(t1, i1, t2, i2)
	if pct != 50.0 {
		t.Fatalf("computeCPUDeltaPercent = %.1f, want 50.0", pct)
	}
}

func TestParsePaneBusyLine(t *testing.T) {
	noChild := func(int) bool { return false }
	hasChild := func(pid int) bool { return pid == 4242 }

	if parsePaneBusyLine("0|bash|1000", noChild) {
		t.Fatalf("expected idle bash without child processes to not be busy")
	}
	if parsePaneBusyLine("0|-bash|1000", noChild) {
		t.Fatalf("expected idle login shell -bash without child processes to not be busy")
	}
	if !parsePaneBusyLine("0|bash|4242", hasChild) {
		t.Fatalf("expected bash with active child process to be busy")
	}
	if !parsePaneBusyLine("0|colab-worker|1001", noChild) {
		t.Fatalf("expected colab-worker pane to be busy")
	}
	if !parsePaneBusyLine("0|python3|1002", noChild) {
		t.Fatalf("expected python3 pane to be busy")
	}
	if parsePaneBusyLine("1|python3|1002", hasChild) {
		t.Fatalf("expected dead pane to not be busy")
	}
}

func TestDetectRunningJasnaFromSnapshots(t *testing.T) {
	procs := map[int]procSnapshot{
		// Self + parent shell + read-only worker watch
		100: {PID: 100, PPID: 1, State: 'S', Parts: []string{"bash"}},
		200: {PID: 200, PPID: 100, State: 'S', Parts: []string{"/tmp/colab-web-jasna/colab-worker", "deploy-start"}},
		300: {PID: 300, PPID: 1, State: 'S', Parts: []string{"/tmp/colab-web-jasna/colab-worker", "watch", "--jasna-root", "/root/jasna-pipeline"}},
		// Read-only probes (under watch and standalone) -> must be ignored
		301: {PID: 301, PPID: 300, State: 'S', Parts: []string{"/root/jasna-pipeline/current/jasna", "--activation-status"}},
		302: {PID: 302, PPID: 301, State: 'S', Parts: []string{"/root/jasna-pipeline/current/jasna"}}, // PyInstaller child under probe
		303: {PID: 303, PPID: 1, State: 'S', Parts: []string{"/root/jasna-pipeline/current/jasna", "--version"}},
		304: {PID: 304, PPID: 1, State: 'S', Parts: []string{"/root/jasna-pipeline/current/jasna", "--help"}},
		// Zombie real task -> must be ignored
		305: {PID: 305, PPID: 1, State: 'Z', Parts: []string{"/root/jasna-pipeline/current/jasna", "--input", "/content/a.mp4"}},
		// Unrelated commands mentioning paths or tmux -> must be ignored
		306: {PID: 306, PPID: 1, State: 'S', Parts: []string{"ls", "-la", "/root/jasna-pipeline/current/jasna"}},
		308: {PID: 308, PPID: 1, State: 'S', Parts: []string{"python3", "-c", "subprocess.run(['/root/jasna-pipeline/current/jasna', '--version'])"}},
		309: {PID: 309, PPID: 1, State: 'S', Parts: []string{"tmux", "new-session", "-d", "/tmp/colab-web-jasna/colab-worker", "task-run"}},
		// Real active processes -> MUST be detected
		401: {PID: 401, PPID: 1, State: 'R', Parts: []string{"/root/jasna-pipeline/current/jasna", "--input", "/content/a.mp4", "--output", "/content/b.mkv"}},
		402: {PID: 402, PPID: 1, State: 'S', Parts: []string{"env", "XDG_CONFIG_HOME=/x", "./jasna", "--input", "/a.mp4"}},
		403: {PID: 403, PPID: 1, State: 'S', Parts: []string{"/root/jasna-pipeline/current/jasna", "--online"}},
		405: {PID: 405, PPID: 1, State: 'S', Parts: []string{"/tmp/colab-web-jasna/colab-worker", "task-run", "--task-id", "jasna_1"}},
		406: {PID: 406, PPID: 1, State: 'S', Parts: []string{"/tmp/colab-web-jasna/colab-worker", "download-run", "--batch-id", "dl_1"}},
	}

	got := detectRunningJasnaFromSnapshots(procs, 200, 100)
	want := []string{
		"pid:401(jasna)",
		"pid:402(jasna)",
		"pid:403(jasna)",
		"pid:405(colab-worker:task-run)",
		"pid:406(colab-worker:download-run)",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("detectRunningJasnaFromSnapshots = %v, want %v", got, want)
	}
}

func TestNormalizeAndCompareJasnaVersionTags(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"0.12.5", "v0.12.5"},
		{"v0.12.5", "v0.12.5"},
		{"Jasna 0.12.5", "v0.12.5"},
		{"Jasna: checking the installation...\nJasna 0.13.0\n", "v0.13.0"},
		{"v0.12.6-1710000000-123", "v0.12.6"},
		{"no version here", ""},
	}
	for _, tc := range cases {
		if got := normalizeJasnaVersionTag(tc.in); got != tc.want {
			t.Fatalf("normalizeJasnaVersionTag(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	cmpCases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"v0.12.5", "v0.12.5", 0, true},
		{"0.12.6", "v0.12.5", 1, true},
		{"v0.12.5", "v0.13.0", -1, true},
		{"v1.0.0", "v0.99.99", 1, true},
		{"bad", "v0.12.5", 0, false},
	}
	for _, tc := range cmpCases {
		got, ok := compareSemverTags(tc.a, tc.b)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("compareSemverTags(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.want, tc.ok)
		}
	}
}

func TestShouldSkipJasnaInstall(t *testing.T) {
	if skip, reason := shouldSkipJasnaInstall("v0.12.5", "v0.12.5", ""); !skip || !strings.Contains(reason, "一致") {
		t.Fatalf("expected same latest version to skip, got skip=%v reason=%q", skip, reason)
	}
	if skip, reason := shouldSkipJasnaInstall("v0.12.6", "v0.12.5", ""); !skip || !strings.Contains(reason, "高于") {
		t.Fatalf("expected newer local version to skip latest update, got skip=%v reason=%q", skip, reason)
	}
	if skip, _ := shouldSkipJasnaInstall("v0.12.4", "v0.12.5", ""); skip {
		t.Fatalf("expected older local version to proceed with update")
	}
	if skip, reason := shouldSkipJasnaInstall("v0.12.5", "v0.12.5", "v0.12.5"); !skip || !strings.Contains(reason, "目标版本") {
		t.Fatalf("expected same pinned version to skip, got skip=%v reason=%q", skip, reason)
	}
	if skip, _ := shouldSkipJasnaInstall("v0.12.6", "v0.12.5", "v0.12.5"); skip {
		t.Fatalf("expected downgrade to explicit pinned version NOT to skip")
	}
	if skip, _ := shouldSkipJasnaInstall("", "v0.12.5", ""); skip {
		t.Fatalf("expected empty installed version NOT to skip")
	}
}

func TestFetchJasnaReleaseAssetsWithOptions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.12.6",
				"assets": []map[string]any{
					{"name": "jasna-linux-nvidia-v0.12.6.tar.zst.part02", "browser_download_url": "https://example.invalid/p2"},
					{"name": "other-file.txt", "browser_download_url": "https://example.invalid/other"},
					{"name": "jasna-linux-nvidia-v0.12.6.tar.zst.part01", "browser_download_url": "https://example.invalid/p1"},
				},
			})
		case "/tags/v0.12.5":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.12.5",
				"assets": []map[string]any{
					{"name": "jasna-linux-nvidia-v0.12.5.tar.zst.part01", "browser_download_url": "https://example.invalid/125_p1"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prevBase := jasnaReleaseAPIBase
	jasnaReleaseAPIBase = srv.URL
	defer func() { jasnaReleaseAPIBase = prevBase }()

	ep, err := jasnaReleaseEndpoint("")
	if err != nil {
		t.Fatalf("jasnaReleaseEndpoint('') failed: %v", err)
	}
	tag, assets, err := fetchJasnaReleaseAssetsWithOptions(ep, 5*time.Second, 1)
	if err != nil {
		t.Fatalf("fetchJasnaReleaseAssetsWithOptions failed: %v", err)
	}
	if tag != "v0.12.6" || len(assets) != 2 || assets[0].Part != 1 || assets[1].Part != 2 {
		t.Fatalf("unexpected release parse result: tag=%q assets=%+v", tag, assets)
	}

	epPinned, err := jasnaReleaseEndpoint("v0.12.5")
	if err != nil {
		t.Fatalf("jasnaReleaseEndpoint('v0.12.5') failed: %v", err)
	}
	tag2, assets2, err := fetchJasnaReleaseAssetsWithOptions(epPinned, 5*time.Second, 1)
	if err != nil || tag2 != "v0.12.5" || len(assets2) != 1 {
		t.Fatalf("unexpected pinned release parse result: tag=%q assets=%+v err=%v", tag2, assets2, err)
	}
}

func TestExtractVersionFromCurrentLinkAndWatchPreservesStateAcrossUpdate(t *testing.T) {
	if got := extractVersionFromReleasePath("/root/jasna-pipeline/releases/v0.12.6-1710000000-123"); got != "0.12.6" {
		t.Fatalf("extractVersionFromReleasePath = %q, want 0.12.6", got)
	}
	rawFP, _ := json.Marshal("/root/jasna-pipeline/releases/v0.12.5-100|/cfg/key.json:12:1700000000")
	if got := extractConfigFPFromEnvFP(rawFP); got != "/cfg/key.json:12:1700000000" {
		t.Fatalf("extractConfigFPFromEnvFP = %q, want /cfg/key.json:12:1700000000", got)
	}

	tmp := t.TempDir()
	prevState := stateBase
	prevCfgOverride := jasnaOnlineConfigDirOverride
	stateBase = filepath.Join(tmp, "state")
	jasnaOnlineConfigDirOverride = filepath.Join(tmp, "jasna-online-cfg")
	defer func() {
		stateBase = prevState
		jasnaOnlineConfigDirOverride = prevCfgOverride
	}()

	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	cfgDir := filepath.Join(jasnaRoot, "config-online")
	rel1 := filepath.Join(jasnaRoot, "releases", "v0.12.5-1000-1")
	rel2 := filepath.Join(jasnaRoot, "releases", "v0.12.6-2000-2")
	for _, d := range []string{cfgDir, rel1, rel2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "license.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rel1, "jasna"), []byte("#!/bin/sh\necho 0.12.5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rel2, "jasna"), []byte("#!/bin/sh\necho 0.12.6\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	curLink := filepath.Join(jasnaRoot, "current")
	if err := os.Symlink(rel1, curLink); err != nil {
		t.Skipf("symlinks unsupported in this test environment: %v", err)
	}

	// 1. Seed cache for v0.12.5 and verify extractVersionFromCurrentLink + cache hit.
	seedEnvProbeCache(jasnaRoot, "0.12.5", true)
	if got := extractVersionFromCurrentLink(jasnaRoot); got != "0.12.5" {
		t.Fatalf("extractVersionFromCurrentLink = %q, want 0.12.5", got)
	}

	ws := newWatchState()
	ver1, act1 := resolveJasnaEnvStatus(jasnaRoot, ws)
	if ver1 != "0.12.5" || !act1 {
		t.Fatalf("expected cached v0.12.5 activated=true, got ver=%q act=%v", ver1, act1)
	}
	if isExecFile(filepath.Join(curLink, "jasna")) {
		ov1, _ := collectOverview(jasnaRoot, 3, ws)
		if ov1.Env.JasnaVersion != "0.12.5" || !ov1.Env.Activated {
			t.Fatalf("expected collectOverview cached v0.12.5 activated=true, got ver=%q act=%v", ov1.Env.JasnaVersion, ov1.Env.Activated)
		}
	}

	// 2. Switch symlink to v0.12.6 while old cache still holds v0.12.5 fingerprint (fpMatch=false).
	_ = os.Remove(curLink)
	if err := os.Symlink(rel2, curLink); err != nil {
		t.Fatal(err)
	}

	// Watch mode must return non-blocking fallback immediately: new version 0.12.6 and preserved Activated=true.
	ws.envProbeMu.Lock()
	ws.envProbeInflight = true // prevent background exec of dummy jasna binary during unit test
	ws.envProbeMu.Unlock()

	ver2, act2 := resolveJasnaEnvStatus(jasnaRoot, ws)
	if ver2 != "0.12.6" || !act2 {
		t.Fatalf("expected seamless version 0.12.6 & preserved activated=true across update, got ver=%q act=%v", ver2, act2)
	}
	if isExecFile(filepath.Join(curLink, "jasna")) {
		ov2, _ := collectOverview(jasnaRoot, 3, ws)
		if ov2.Env.JasnaVersion != "0.12.6" || !ov2.Env.Activated {
			t.Fatalf("expected collectOverview seamless version 0.12.6 & activated=true, got ver=%q act=%v", ov2.Env.JasnaVersion, ov2.Env.Activated)
		}
	}
}

func TestIsJasnaActivatedFastRespectsFreshCache(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	prevCfgOverride := jasnaOnlineConfigDirOverride
	stateBase = filepath.Join(tmp, "state")
	jasnaOnlineConfigDirOverride = filepath.Join(tmp, "jasna-online-cfg")
	defer func() {
		stateBase = prevState
		jasnaOnlineConfigDirOverride = prevCfgOverride
	}()

	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	if err := os.MkdirAll(filepath.Join(jasnaRoot, "config-online"), 0o755); err != nil {
		t.Fatal(err)
	}
	seedEnvProbeCache(jasnaRoot, "0.12.6", true)
	if !isJasnaActivatedFast(jasnaRoot) {
		t.Fatalf("expected isJasnaActivatedFast to return true when fresh cache has Activated=true")
	}
}

func TestCmdActivateAlwaysPassesOnlineAndLicenseCodeFlag(t *testing.T) {
	tmp := t.TempDir()
	prevState := stateBase
	prevTimeout := activateExecTimeout
	prevRunFn := activateRunJasnaFn
	prevExecFn := activateCheckExecFn
	prevCfgOverride := jasnaOnlineConfigDirOverride
	stateBase = filepath.Join(tmp, "state")
	jasnaOnlineConfigDirOverride = filepath.Join(tmp, "jasna-online-cfg")
	defer func() {
		stateBase = prevState
		activateExecTimeout = prevTimeout
		activateRunJasnaFn = prevRunFn
		activateCheckExecFn = prevExecFn
		jasnaOnlineConfigDirOverride = prevCfgOverride
	}()

	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	curBin := filepath.Join(jasnaRoot, "current", "jasna")
	if err := os.MkdirAll(filepath.Dir(curBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(curBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	activateCheckExecFn = fileExists

	runWithStdin := func(payload any) error {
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
		origStdin := os.Stdin
		os.Stdin = r
		defer func() {
			os.Stdin = origStdin
			_ = r.Close()
		}()
		return cmdActivate()
	}

	// 1. Success: must invoke --online --license-code <code> with clearLicense=true and no extra status probe.
	var callCount int
	var gotLicense string
	var gotClear bool
	var gotArgs []string
	activateRunJasnaFn = func(ctx context.Context, root, licenseCode string, clearLicense bool, args ...string) (string, error) {
		callCount++
		gotLicense = licenseCode
		gotClear = clearLicense
		gotArgs = append([]string(nil), args...)
		return "Jasna: installation verified.\nActivated successfully.", nil
	}
	if err := runWithStdin(map[string]string{
		"jasna_root":   jasnaRoot,
		"license_code": "TEST-CODE-123",
	}); err != nil {
		t.Fatalf("expected cmdActivate success, got %v", err)
	}
	if callCount != 1 || gotLicense != "" || !gotClear {
		t.Fatalf("unexpected call signature: count=%d license=%q clear=%v", callCount, gotLicense, gotClear)
	}
	wantArgs := []string{"--online", "--license-code", "TEST-CODE-123"}
	if len(gotArgs) != len(wantArgs) {
		t.Fatalf("unexpected args: %v, want %v", gotArgs, wantArgs)
	}
	for i := range wantArgs {
		if gotArgs[i] != wantArgs[i] {
			t.Fatalf("arg[%d] = %q, want %q (all=%v)", i, gotArgs[i], wantArgs[i], gotArgs)
		}
	}

	// 2. Clean error output preserved when jasna returns non-zero with message.
	activateRunJasnaFn = func(ctx context.Context, root, licenseCode string, clearLicense bool, args ...string) (string, error) {
		return "Jasna: installation verified.\nActivation error: The License code was not found.", errors.New("exit status 1")
	}
	err := runWithStdin(map[string]string{
		"jasna_root":   jasnaRoot,
		"license_code": "BAD-CODE",
	})
	if err == nil || !strings.Contains(err.Error(), "Activation error: The License code was not found.") {
		t.Fatalf("expected clean jasna activation error, got %v", err)
	}

	// 3. Context deadline exceeded produces localized timeout error.
	activateExecTimeout = 20 * time.Millisecond
	activateRunJasnaFn = func(ctx context.Context, root, licenseCode string, clearLicense bool, args ...string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	err = runWithStdin(map[string]string{
		"jasna_root":   jasnaRoot,
		"license_code": "SLOW-CODE",
	})
	if err == nil || !strings.Contains(err.Error(), "Jasna 在线激活超时") {
		t.Fatalf("expected localized timeout error, got %v", err)
	}

	// 4. Symlinked release seeds env_probe_cache with Activated=true immediately on cmdActivate success.
	activateExecTimeout = 5 * time.Second
	activateRunJasnaFn = func(ctx context.Context, root, licenseCode string, clearLicense bool, args ...string) (string, error) {
		return "Jasna activated.", nil
	}
	relRoot := filepath.Join(tmp, "jasna-sym")
	relDir := filepath.Join(relRoot, "releases", "v0.13.0-1796547299-1277")
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "jasna"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relDir, filepath.Join(relRoot, "current")); err == nil {
		if err := runWithStdin(map[string]string{
			"jasna_root":   relRoot,
			"license_code": "TEST-CODE-SYMLINK",
		}); err != nil {
			t.Fatalf("expected symlinked cmdActivate success, got %v", err)
		}
		var seeded envProbeCache
		if err := loadJSON(envProbeCachePath(), &seeded); err != nil {
			t.Fatalf("expected seeded env probe cache, got %v", err)
		}
		if !seeded.Activated || seeded.JasnaVersion != "0.13.0" {
			t.Fatalf("expected seeded cache activated=true version=0.13.0, got %+v", seeded)
		}
	}
}

func TestIsJasnaActivationPositive(t *testing.T) {
	if !isJasnaActivationPositive("Jasna: installation verified.\nJasna activated. It checks your license online while it uses supporter models.\nDevices in use: 0 of 3", "", errors.New("exit status 1")) {
		t.Fatalf("expected positive activation output to return true even with non-zero exit")
	}
	if isJasnaActivationPositive("Jasna is not activated.", "", nil) {
		t.Fatalf("expected explicit unactivated output to return false even with exit 0")
	}
	if !isJasnaActivationPositive("", "", nil) {
		t.Fatalf("expected clean exit 0 fallback to return true")
	}
	if isJasnaActivationPositive("", "unknown error", errors.New("exit status 1")) {
		t.Fatalf("expected non-zero exit without positive text to return false")
	}
}

func TestResolveJasnaOnlineConfigDirMigratesLegacyAndSurvivesRootDrift(t *testing.T) {
	tmp := t.TempDir()
	prevCfgOverride := jasnaOnlineConfigDirOverride
	canonical := filepath.Join(tmp, "canonical-config-online")
	jasnaOnlineConfigDirOverride = canonical
	defer func() { jasnaOnlineConfigDirOverride = prevCfgOverride }()

	oldRoot := filepath.Join(tmp, "old-jasna-root")
	oldCredFile := filepath.Join(oldRoot, "config-online", "jasna", "license.json")
	if err := os.MkdirAll(filepath.Dir(oldCredFile), 0o700); err != nil {
		t.Fatal(err)
	}
	wantPayload := `{"token":"abc-123","plan":"pro"}`
	if err := os.WriteFile(oldCredFile, []byte(wantPayload), 0o600); err != nil {
		t.Fatal(err)
	}
	fixedTime := time.Unix(1730000000, 0)
	if err := os.Chtimes(oldCredFile, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	gotDir := resolveJasnaOnlineConfigDir(oldRoot)
	if gotDir != canonical {
		t.Fatalf("resolveJasnaOnlineConfigDir = %q, want %q", gotDir, canonical)
	}
	migratedFile := filepath.Join(canonical, "jasna", "license.json")
	migratedBytes, err := os.ReadFile(migratedFile)
	if err != nil {
		t.Fatalf("expected migrated file at %s: %v", migratedFile, err)
	}
	if string(migratedBytes) != wantPayload {
		t.Fatalf("migrated payload = %q, want %q", string(migratedBytes), wantPayload)
	}

	newRoot := filepath.Join(tmp, "new-jasna-root")
	env := buildJasnaEnv(newRoot, "", true)
	var gotXDG string
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "XDG_CONFIG_HOME" {
			gotXDG = v
			break
		}
	}
	if gotXDG != canonical {
		t.Fatalf("buildJasnaEnv XDG_CONFIG_HOME = %q, want %q", gotXDG, canonical)
	}

	fpOld := computeConfigOnlineFingerprint(oldRoot)
	fpNew := computeConfigOnlineFingerprint(newRoot)
	if fpOld == "" || fpOld != fpNew {
		t.Fatalf("expected non-empty identical fingerprints across root drift: old=%q new=%q", fpOld, fpNew)
	}

	// Non-empty canonical dir must never be clobbered by stale/empty files under a new root.
	otherFile := filepath.Join(newRoot, "config-online", "jasna", "license.json")
	if err := os.MkdirAll(filepath.Dir(otherFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherFile, []byte(`{"token":"stale"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = resolveJasnaOnlineConfigDir(newRoot)
	afterBytes, err := os.ReadFile(migratedFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterBytes) != wantPayload {
		t.Fatalf("canonical credentials must not be overwritten, got %q", string(afterBytes))
	}
}

func TestEnsureJasnaCLIWrapper(t *testing.T) {
	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "custom'root", "jasna")
	ensureJasnaCLIWrapper(jasnaRoot)

	wrapperPath := filepath.Join(jasnaRoot, "bin", "jasna")
	raw, err := os.ReadFile(wrapperPath)
	if err != nil {
		t.Fatalf("expected CLI wrapper at %s: %v", wrapperPath, err)
	}
	text := string(raw)
	for _, needle := range []string{
		`XDG_CONFIG_HOME`,
		`.jasna-studio/config-online`,
		`exec '`,
		filepath.Join("current", "jasna"),
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("expected wrapper script to contain %q, got:\n%s", needle, text)
		}
	}
}

func TestSelectBestGPUAndEnvDedup(t *testing.T) {
	gpus := []GPUDeviceInfo{
		{Index: 0, Name: "RTX 4090", MemUsedMB: 18000, MemTotalMB: 24576, UtilPercent: 85},
		{Index: 1, Name: "RTX 4090", MemUsedMB: 512, MemTotalMB: 24576, UtilPercent: 0},
		{Index: 2, Name: "RTX 3090", MemUsedMB: 2000, MemTotalMB: 24576, UtilPercent: 10},
	}

	// 1. Colab always forces GPU 0 regardless of requested index.
	idx, _, autoPicked, err := selectBestGPU(gpus, map[string]int{"0": 1}, "1", true)
	if err != nil || idx != "0" || autoPicked {
		t.Fatalf("expected colab to force GPU 0 without autoPicked, got idx=%q auto=%v err=%v", idx, autoPicked, err)
	}

	// 2. Explicit valid GPU returns exact requested GPU.
	idx, name, autoPicked, err := selectBestGPU(gpus, map[string]int{"1": 1}, "2", false)
	if err != nil || idx != "2" || name != "RTX 3090" || autoPicked {
		t.Fatalf("expected explicit GPU 2, got idx=%q name=%q auto=%v err=%v", idx, name, autoPicked, err)
	}

	// 3. Explicit invalid GPU returns error listing available GPUs.
	if _, _, _, err := selectBestGPU(gpus, nil, "5", false); err == nil || !strings.Contains(err.Error(), "#2") {
		t.Fatalf("expected invalid GPU error listing available GPUs, got %v", err)
	}

	// 4. Auto selection picks idle GPU with lowest busy count and highest free VRAM.
	idx, name, autoPicked, err = selectBestGPU(gpus, map[string]int{"0": 1}, "", false)
	if err != nil || idx != "1" || name != "RTX 4090" || !autoPicked {
		t.Fatalf("expected auto selection to pick idle GPU 1, got idx=%q name=%q auto=%v err=%v", idx, name, autoPicked, err)
	}

	// 5. If GPU 1 is also busy with 1 task, GPU 2 (0 busy) wins even if GPU 1 had more free VRAM.
	idx, _, autoPicked, err = selectBestGPU(gpus, map[string]int{"0": 1, "1": 1}, "auto", false)
	if err != nil || idx != "2" || !autoPicked {
		t.Fatalf("expected auto selection to pick GPU 2 with 0 busy tasks, got idx=%q auto=%v err=%v", idx, autoPicked, err)
	}

	// 6. buildJasnaEnv strips pre-existing CUDA_VISIBLE_DEVICES to prevent duplicates.
	t.Setenv("CUDA_VISIBLE_DEVICES", "0")
	env := buildJasnaEnv("/tmp/jasna", "", true)
	for _, entry := range env {
		if strings.HasPrefix(entry, "CUDA_VISIBLE_DEVICES=") {
			t.Fatalf("expected buildJasnaEnv to strip inherited CUDA_VISIBLE_DEVICES, found %q", entry)
		}
	}
}

func TestStageTaskInputSharedAndCleanup(t *testing.T) {
	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "shared")
	stageDir := filepath.Join(tmp, "stage")
	_ = os.MkdirAll(sharedDir, 0o755)
	_ = os.MkdirAll(stageDir, 0o755)

	sharedFile := filepath.Join(sharedDir, "ep01.mp4")
	_ = os.WriteFile(sharedFile, []byte("shared-video"), 0o600)

	m := &TaskManifest{
		ID:          "jasna_12345678",
		InputSource: "shared_path",
		InputPath:   sharedFile,
		WorkDir:     filepath.Join(tmp, "work"),
	}
	gotPath, staged, err := stageTaskInput(context.Background(), m, TaskInputManifestItem{
		Source: "shared_path",
		Path:   sharedFile,
	}, stageDir, 0, nil, nil)
	if err != nil {
		t.Fatalf("stageTaskInput(shared_path) failed: %v", err)
	}
	if staged || gotPath != sharedFile {
		t.Fatalf("expected non-staged shared path %q, got %q (staged=%v)", sharedFile, gotPath, staged)
	}
	// cleanupStagedFileIfSafe must NEVER delete files outside stageDir
	cleanupStagedFileIfSafe(stageDir, sharedFile, nil)
	if !fileExists(sharedFile) {
		t.Fatalf("shared source file outside stageDir must never be deleted")
	}

	// File inside stageDir is cleaned up safely
	tempStaged := filepath.Join(stageDir, "temp.mp4")
	_ = os.WriteFile(tempStaged, []byte("temp"), 0o600)
	cleanupStagedFileIfSafe(stageDir, tempStaged, nil)
	if fileExists(tempStaged) {
		t.Fatalf("expected temp staged file to be removed")
	}

	// resolveStageFileName parses URL & rclone paths cleanly
	if got := resolveStageFileName(TaskInputManifestItem{Source: "url", URL: "https://cdn.example.com/a/b/clip%2001.mkv?token=1"}, 0); got != "clip 01.mkv" {
		t.Fatalf("unexpected url filename: %q", got)
	}
	if got := resolveStageFileName(TaskInputManifestItem{Source: "rclone", RclonePath: "gdrive:Raw/ep02"}, 0); got != "ep02.mp4" {
		t.Fatalf("unexpected rclone filename: %q", got)
	}
}

func TestResolveTaskStageDir(t *testing.T) {
	m := &TaskManifest{WorkDir: "/data/node/jasna-jobs/jasna_1/.jasna-work"}
	if got := resolveTaskStageDir(m); got != filepath.Join("/data/node/jasna-jobs/jasna_1", "inputs") {
		t.Fatalf("unexpected fallback stage dir: %q", got)
	}
	m.StageDir = "/mnt/fast-nvme/inputs/.jasna-stage/jasna_1"
	if got := resolveTaskStageDir(m); got != "/mnt/fast-nvme/inputs/.jasna-stage/jasna_1" {
		t.Fatalf("unexpected custom stage dir: %q", got)
	}
}

func TestParseTmuxSessionsOutputAndStaticHostMetadataCache(t *testing.T) {
	snap := parseTmuxSessionsOutput("cw_main|bash\ncw_jasna_11112222|python3\n\ncw_term_1|zsh\n")
	if !snap.ok {
		t.Fatalf("expected parseTmuxSessionsOutput ok=true")
	}
	if len(snap.order) != 3 || snap.order[0] != "cw_main" || snap.order[1] != "cw_jasna_11112222" {
		t.Fatalf("unexpected tmux order slice: %v", snap.order)
	}
	if snap.commands["cw_jasna_11112222"] != "python3" || snap.commands["cw_term_1"] != "zsh" {
		t.Fatalf("unexpected tmux command map: %+v", snap.commands)
	}

	ws := &watchState{
		staticFetchedAt: time.Now(),
		osInfo: osReleaseInfo{
			ID:         "ubuntu",
			PrettyName: "Ubuntu 24.04 LTS",
		},
		username:   "cached-user",
		isRoot:     false,
		isColab:    false,
		hasLibCUDA: true,
		hasRclone:  true,
		hasTmux:    true,
	}
	got := ws.readStaticHostMetadata()
	if got.username != "cached-user" || got.osInfo.PrettyName != "Ubuntu 24.04 LTS" || !got.hasTmux {
		t.Fatalf("expected cached staticHostMetadata within 60s TTL, got %+v", got)
	}
}

func setupStageTestEnv(t *testing.T) (stateDir, dlStateDir, downloadDir string) {
	t.Helper()
	tmp := t.TempDir()
	prevState := stateBase
	prevDlState := downloadStateBase
	prevProbe := videoProbeFn
	stateDir = filepath.Join(tmp, "jasna-state")
	dlStateDir = filepath.Join(tmp, "dl-state")
	downloadDir = filepath.Join(tmp, "downloads")
	stateBase = stateDir
	downloadStateBase = dlStateDir
	_ = os.MkdirAll(stateDir, 0o700)
	_ = os.MkdirAll(dlStateDir, 0o700)
	_ = os.MkdirAll(downloadDir, 0o755)
	videoProbeFn = func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir() && st.Size() > 0
	}
	t.Cleanup(func() {
		stateBase = prevState
		downloadStateBase = prevDlState
		videoProbeFn = prevProbe
	})
	return stateDir, dlStateDir, downloadDir
}

func TestStageTaskInputReusesCacheAcrossTaskIDsAndModes(t *testing.T) {
	_, _, downloadDir := setupStageTestEnv(t)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fake-mp4-video-stream-payload"))
	}))
	defer srv.Close()

	videoURL := srv.URL + "/episodes/ep01.mp4"

	// Task 1 (single mode) downloads the file into shared cache
	m1 := &TaskManifest{
		ID:          "jasna_11111111",
		InputSource: "url",
		InputURL:    videoURL,
		DownloadDir: downloadDir,
		StageDir:    filepath.Join(downloadDir, ".jasna-stage", "jasna_11111111"),
	}
	dlStarts1 := 0
	p1, staged1, rel1, err := stageTaskInputWithLease(
		context.Background(), m1,
		TaskInputManifestItem{Source: "url", URL: videoURL},
		m1.StageDir, 0,
		func() { dlStarts1++ }, nil, nil,
	)
	if err != nil {
		t.Fatalf("task 1 stageTaskInputWithLease failed: %v", err)
	}
	rel1()
	if !staged1 || hits.Load() != 1 || dlStarts1 != 1 {
		t.Fatalf("expected task 1 to download once (staged=%v hits=%d dlStarts=%d)", staged1, hits.Load(), dlStarts1)
	}

	// Task 2 (new taskID after mid-run cancel) reuses cached file with 0 HTTP hits
	m2 := &TaskManifest{
		ID:          "jasna_22222222",
		InputSource: "url",
		InputURL:    videoURL,
		DownloadDir: downloadDir,
		StageDir:    filepath.Join(downloadDir, ".jasna-stage", "jasna_22222222"),
	}
	dlStarts2 := 0
	p2, staged2, rel2, err := stageTaskInputWithLease(
		context.Background(), m2,
		TaskInputManifestItem{Source: "url", URL: videoURL},
		m2.StageDir, 0,
		func() { dlStarts2++ }, nil, nil,
	)
	if err != nil {
		t.Fatalf("task 2 stageTaskInputWithLease failed: %v", err)
	}
	rel2()
	if !staged2 || p2 != p1 || hits.Load() != 1 || dlStarts2 != 0 {
		t.Fatalf("expected task 2 to reuse %q without downloading (got %q staged=%v hits=%d dlStarts=%d)", p1, p2, staged2, hits.Load(), dlStarts2)
	}

	// Task 3 (batch mode with idxHint=2) also reuses the same cached file without %02d_ duplication
	m3 := &TaskManifest{
		ID:          "jasna_33333333",
		InputSource: "batch",
		DownloadDir: downloadDir,
		StageDir:    filepath.Join(downloadDir, ".jasna-stage", "jasna_33333333"),
	}
	dlStarts3 := 0
	p3, staged3, rel3, err := stageTaskInputWithLease(
		context.Background(), m3,
		TaskInputManifestItem{Source: "url", URL: videoURL},
		m3.StageDir, 2,
		func() { dlStarts3++ }, nil, nil,
	)
	if err != nil {
		t.Fatalf("task 3 stageTaskInputWithLease failed: %v", err)
	}
	rel3()
	if !staged3 || p3 != p1 || hits.Load() != 1 || dlStarts3 != 0 {
		t.Fatalf("expected batch task 3 to reuse %q without downloading (got %q staged=%v hits=%d dlStarts=%d)", p1, p3, staged3, hits.Load(), dlStarts3)
	}
}

func TestStageTaskInputNoCollisionSameFileNameDifferentURL(t *testing.T) {
	_, _, downloadDir := setupStageTestEnv(t)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("payload-" + r.URL.Path))
	}))
	defer srv.Close()

	u1 := srv.URL + "/v1/clip.mp4"
	u2 := srv.URL + "/v2/clip.mp4"

	m1 := &TaskManifest{ID: "jasna_a1", InputSource: "url", InputURL: u1, DownloadDir: downloadDir}
	p1, _, rel1, err := stageTaskInputWithLease(context.Background(), m1, TaskInputManifestItem{Source: "url", URL: u1}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rel1()

	m2 := &TaskManifest{ID: "jasna_a2", InputSource: "url", InputURL: u2, DownloadDir: downloadDir}
	p2, _, rel2, err := stageTaskInputWithLease(context.Background(), m2, TaskInputManifestItem{Source: "url", URL: u2}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rel2()

	if p1 == p2 || hits.Load() != 2 {
		t.Fatalf("expected distinct cache paths and 2 downloads for different URLs sharing filename, got p1=%q p2=%q hits=%d", p1, p2, hits.Load())
	}
}

func TestStageTaskInputReusesDownloadDirAndProtectsFromCleanup(t *testing.T) {
	_, dlStateDir, downloadDir := setupStageTestEnv(t)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fresh-download"))
	}))
	defer srv.Close()

	// Case 1: Completed record in downloadStateBase (dl_*/status.json) -> reuse with staged=false & never cleanup
	dlFile := filepath.Join(downloadDir, "movie_4k.mp4")
	_ = os.WriteFile(dlFile, []byte("already-downloaded-movie"), 0o600)
	dlBatchDir := filepath.Join(dlStateDir, "dl_abcd1234")
	_ = os.MkdirAll(dlBatchDir, 0o700)
	dlURL := srv.URL + "/cdn/movie_4k.mp4"
	_ = saveJSONAtomic(filepath.Join(dlBatchDir, "status.json"), DownloadBatchStatus{
		ID:        "dl_abcd1234",
		TargetDir: downloadDir,
		Stage:     "succeeded",
		Items: []DownloadItemStatus{{
			Index:      0,
			URL:        dlURL,
			FileName:   "movie_4k.mp4",
			OutputPath: dlFile,
			Stage:      "succeeded",
		}},
	})

	m := &TaskManifest{ID: "jasna_dl01", InputSource: "url", InputURL: dlURL, DownloadDir: downloadDir}
	got1, staged1, rel1, err := stageTaskInputWithLease(context.Background(), m, TaskInputManifestItem{Source: "url", URL: dlURL}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatalf("reuse from dl_* failed: %v", err)
	}
	rel1()
	if staged1 || got1 != dlFile || hits.Load() != 0 {
		t.Fatalf("expected non-staged reuse of %q (got %q staged=%v hits=%d)", dlFile, got1, staged1, hits.Load())
	}
	stageRoot := resolveTaskStageRoot(m, "")
	cleanupStagedFileIfUnused(stageRoot, got1, m.ID, "url:"+dlURL, nil, nil)
	if !fileExists(dlFile) {
		t.Fatalf("file in DownloadDir outside stageRoot must never be deleted")
	}

	// Case 2: Direct non-generic file in DownloadDir without dl_* record -> reused with staged=false
	namedFile := filepath.Join(downloadDir, "named_video.mp4")
	_ = os.WriteFile(namedFile, []byte("named-local-video"), 0o600)
	namedURL := srv.URL + "/assets/named_video.mp4"
	m2 := &TaskManifest{ID: "jasna_dl02", InputSource: "url", InputURL: namedURL, DownloadDir: downloadDir}
	got2, staged2, rel2, err := stageTaskInputWithLease(context.Background(), m2, TaskInputManifestItem{Source: "url", URL: namedURL}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatalf("reuse direct named file failed: %v", err)
	}
	rel2()
	if staged2 || got2 != namedFile || hits.Load() != 0 {
		t.Fatalf("expected direct DownloadDir reuse %q (got %q staged=%v hits=%d)", namedFile, got2, staged2, hits.Load())
	}

	// Case 3: Another URL sharing filename named_video.mp4 conflicts with source_index -> must NOT reuse namedFile
	otherNamedURL := srv.URL + "/other/named_video.mp4"
	m3 := &TaskManifest{ID: "jasna_dl03", InputSource: "url", InputURL: otherNamedURL, DownloadDir: downloadDir}
	got3, staged3, rel3, err := stageTaskInputWithLease(context.Background(), m3, TaskInputManifestItem{Source: "url", URL: otherNamedURL}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatalf("conflicting named URL failed: %v", err)
	}
	rel3()
	if !staged3 || got3 == namedFile || hits.Load() != 1 {
		t.Fatalf("expected conflicting source to download separately (got %q staged=%v hits=%d)", got3, staged3, hits.Load())
	}

	// Case 4: Generic fallback filename (download.mp4) in DownloadDir without explicit FileName -> must NOT reuse by name alone
	genericFile := filepath.Join(downloadDir, "download.mp4")
	_ = os.WriteFile(genericFile, []byte("generic-download"), 0o600)
	genericURL := srv.URL + "/download"
	m4 := &TaskManifest{ID: "jasna_dl04", InputSource: "url", InputURL: genericURL, DownloadDir: downloadDir}
	got4, staged4, rel4, err := stageTaskInputWithLease(context.Background(), m4, TaskInputManifestItem{Source: "url", URL: genericURL}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatalf("generic URL failed: %v", err)
	}
	rel4()
	if !staged4 || got4 == genericFile || hits.Load() != 2 {
		t.Fatalf("expected generic filename NOT to match DownloadDir file by name alone (got %q staged=%v hits=%d)", got4, staged4, hits.Load())
	}
}

func TestStageTaskInputReusesLegacyTaskStageFile(t *testing.T) {
	stateDir, _, downloadDir := setupStageTestEnv(t)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("unexpected"))
	}))
	defer srv.Close()

	legacyURL := srv.URL + "/legacy/ep99.mp4"
	oldStageDir := filepath.Join(downloadDir, ".jasna-stage", "jasna_old11111")
	_ = os.MkdirAll(oldStageDir, 0o755)
	legacyFile := filepath.Join(oldStageDir, "ep99.mp4")
	_ = os.WriteFile(legacyFile, []byte("legacy-staged-video"), 0o600)

	oldTaskDir := filepath.Join(stateDir, "jasna_old11111")
	_ = os.MkdirAll(oldTaskDir, 0o700)
	_ = saveJSONAtomic(filepath.Join(oldTaskDir, "manifest.json"), TaskManifest{
		ID:          "jasna_old11111",
		InputSource: "url",
		InputURL:    legacyURL,
		StageDir:    oldStageDir,
		DownloadDir: downloadDir,
	})
	_ = saveJSONAtomic(filepath.Join(oldTaskDir, "status.json"), TaskStatus{
		ID:        "jasna_old11111",
		Stage:     "cancelled",
		InputPath: legacyFile,
	})

	newM := &TaskManifest{
		ID:          "jasna_new22222",
		InputSource: "url",
		InputURL:    legacyURL,
		DownloadDir: downloadDir,
	}
	got, staged, rel, err := stageTaskInputWithLease(context.Background(), newM, TaskInputManifestItem{Source: "url", URL: legacyURL}, "", 0, nil, nil, nil)
	if err != nil {
		t.Fatalf("legacy reuse failed: %v", err)
	}
	rel()
	if !staged || got != legacyFile || hits.Load() != 0 {
		t.Fatalf("expected legacy staged file %q to be reused (got %q staged=%v hits=%d)", legacyFile, got, staged, hits.Load())
	}
}

func TestCleanupStagedFileSkipsWhenOtherTaskNeedsSource(t *testing.T) {
	stateDir, _, downloadDir := setupStageTestEnv(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("shared-cached-video"))
	}))
	defer srv.Close()

	sharedURL := srv.URL + "/shared/clip.mp4"
	m1 := &TaskManifest{ID: "jasna_curr1111", InputSource: "url", InputURL: sharedURL, DownloadDir: downloadDir}
	cachedPath, staged, rel, err := stageTaskInputWithLease(context.Background(), m1, TaskInputManifestItem{Source: "url", URL: sharedURL}, "", 0, nil, nil, nil)
	if err != nil || !staged {
		t.Fatalf("stageTaskInputWithLease failed: err=%v staged=%v", err, staged)
	}
	rel()

	// Seed a waiting task in stateBase that also needs sharedURL
	otherDir := filepath.Join(stateDir, "jasna_wait2222")
	_ = os.MkdirAll(otherDir, 0o700)
	_ = saveJSONAtomic(filepath.Join(otherDir, "manifest.json"), TaskManifest{
		ID:          "jasna_wait2222",
		InputSource: "url",
		InputURL:    sharedURL,
		DownloadDir: downloadDir,
	})
	otherStPath := filepath.Join(otherDir, "status.json")
	_ = saveJSONAtomic(otherStPath, TaskStatus{ID: "jasna_wait2222", Stage: "waiting"})

	stageRoot := resolveTaskStageRoot(m1, "")
	cleanupStagedFileIfUnused(stageRoot, cachedPath, m1.ID, "url:"+sharedURL, nil, nil)
	if !fileExists(cachedPath) {
		t.Fatalf("expected cached file to be preserved while waiting task needs it")
	}

	// Once the other task finishes, cleanup should delete the cached file and clear source_index
	_ = saveJSONAtomic(otherStPath, TaskStatus{ID: "jasna_wait2222", Stage: "succeeded"})
	cleanupStagedFileIfUnused(stageRoot, cachedPath, m1.ID, "url:"+sharedURL, nil, nil)
	if fileExists(cachedPath) {
		t.Fatalf("expected cached file to be cleaned up once no other active task needs it")
	}
	if got := lookupSourceIndex(stageRoot, "url:"+sharedURL); got != "" {
		t.Fatalf("expected source_index entry to be pruned after cleanup, got %q", got)
	}
}

func TestInstallRcloneFromZipAndResolve(t *testing.T) {
	cases := map[string]string{
		"amd64": "amd64",
		"arm64": "arm64",
		"386":   "386",
		"arm":   "arm-v7",
	}
	for in, want := range cases {
		got, ok := rcloneDownloadArch(in)
		if !ok || got != want {
			t.Fatalf("rcloneDownloadArch(%q) = (%q, %v), want (%q, true)", in, got, ok, want)
		}
	}
	if _, ok := rcloneDownloadArch("mips64"); ok {
		t.Fatal("expected unsupported arch to return false")
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, err := zw.Create("rclone-v1.68.2-linux-amd64/rclone")
	if err != nil {
		t.Fatal(err)
	}
	wantPayload := []byte("#!/bin/sh\necho rclone v1.68.2\n")
	if _, err := fw.Write(wantPayload); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	var badZipBuf bytes.Buffer
	zwBad := zip.NewWriter(&badZipBuf)
	fwBad, err := zwBad.Create("rclone-v1.68.2-linux-amd64/README.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fwBad.Write([]byte("no binary here"))
	_ = zwBad.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "bad") {
			_, _ = w.Write(badZipBuf.Bytes())
			return
		}
		_, _ = w.Write(zipBuf.Bytes())
	}))
	defer srv.Close()

	prevURLFn := rcloneDownloadURLFunc
	prevVerifyFn := rcloneVerifyBinFunc
	t.Cleanup(func() {
		rcloneDownloadURLFunc = prevURLFn
		rcloneVerifyBinFunc = prevVerifyFn
	})

	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna")
	rcloneDownloadURLFunc = func(arch string) string {
		return srv.URL + "/rclone-current-linux-" + arch + ".zip"
	}
	verifiedPath := ""
	rcloneVerifyBinFunc = func(binPath string) error {
		verifiedPath = binPath
		return nil
	}

	destPath, err := downloadAndInstallRcloneBinary(jasnaRoot, "", "", "", nil)
	if err != nil {
		t.Fatalf("downloadAndInstallRcloneBinary failed: %v", err)
	}
	wantDest := filepath.Join(jasnaRoot, "bin", "rclone")
	if destPath != wantDest || verifiedPath != wantDest {
		t.Fatalf("unexpected rclone dest=%q verified=%q want=%q", destPath, verifiedPath, wantDest)
	}
	gotBytes, err := os.ReadFile(destPath)
	if err != nil || !bytes.Equal(gotBytes, wantPayload) {
		t.Fatalf("installed rclone content mismatch: err=%v len=%d", err, len(gotBytes))
	}
	if runtime.GOOS != "windows" {
		if resolved := resolveRcloneBin(jasnaRoot); resolved != wantDest {
			t.Fatalf("resolveRcloneBin(%q) = %q, want %q", jasnaRoot, resolved, wantDest)
		}
	}

	// Verify invalid archive fails cleanly and removes temp files
	badRoot := filepath.Join(tmp, "bad-jasna")
	rcloneDownloadURLFunc = func(arch string) string {
		return srv.URL + "/bad.zip"
	}
	if _, err := downloadAndInstallRcloneBinary(badRoot, "", "", "", nil); err == nil {
		t.Fatal("expected archive without rclone entry to fail")
	}
	if fileExists(filepath.Join(badRoot, "bin", "rclone")) {
		t.Fatal("expected failed archive not to leave bin/rclone behind")
	}
}

func TestSplitAndValidateRclonePath(t *testing.T) {
	rem, sub, full, err := splitAndValidateRclonePath("gdrive:")
	if err != nil || rem != "gdrive:" || sub != "" || full != "gdrive:" {
		t.Fatalf("unexpected parse for gdrive:: (%q, %q, %q, %v)", rem, sub, full, err)
	}
	rem, sub, full, err = splitAndValidateRclonePath(`  gdrive:/Jasna//output\clip.mp4/ `)
	if err != nil || rem != "gdrive:" || sub != "Jasna/output/clip.mp4" || full != "gdrive:Jasna/output/clip.mp4" {
		t.Fatalf("unexpected parse for subpath: (%q, %q, %q, %v)", rem, sub, full, err)
	}
	for _, bad := range []string{"", "no-colon", "bad/rem:path", "gdrive:../secret", "gdrive:a/./b"} {
		if _, _, _, err := splitAndValidateRclonePath(bad); err == nil {
			t.Fatalf("expected splitAndValidateRclonePath(%q) to fail", bad)
		}
	}
}

func TestPrepareRcloneAboutRuntimeDoesNotWritePersistentConf(t *testing.T) {
	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna")
	if err := os.MkdirAll(jasnaRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	// Isolate home dir and PATH so pre-existing host rclone binary/conf cannot leak into the test.
	homeDir := filepath.Join(tmp, "home")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)

	emptyBin := filepath.Join(tmp, "empty-bin")
	if err := os.MkdirAll(emptyBin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyBin)

	if _, _, _, _, err := prepareRcloneAboutRuntime(jasnaRoot, "[gdrive]\ntype = drive\n", "", "", ""); err == nil {
		t.Fatal("expected prepareRcloneAboutRuntime to fail when rclone binary is not installed instead of downloading it")
	}
	if fileExists(filepath.Join(jasnaRoot, "rclone.conf")) {
		t.Fatal("expected prepareRcloneAboutRuntime not to write persistent rclone.conf when binary missing")
	}

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binName := "rclone"
	if runtime.GOOS == "windows" {
		binName = "rclone.bat"
	}
	if err := os.WriteFile(filepath.Join(binDir, binName), []byte("@echo off\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	rcloneBin, rcPath, _, cleanup, err := prepareRcloneAboutRuntime(jasnaRoot, "[gdrive]\ntype = drive\n", "", "", "")
	if err != nil {
		t.Fatalf("prepareRcloneAboutRuntime failed: %v", err)
	}
	if rcloneBin == "" || rcPath == "" || cleanup == nil {
		t.Fatalf("expected resolved binary, temp rcPath, and cleanup; got bin=%q rc=%q cleanup=%v", rcloneBin, rcPath, cleanup != nil)
	}
	if !fileExists(rcPath) {
		t.Fatalf("expected ephemeral config file %q to exist before cleanup", rcPath)
	}
	if fileExists(filepath.Join(jasnaRoot, "rclone.conf")) {
		t.Fatalf("expected jasna_root/rclone.conf NOT to be persisted by read-only about probe")
	}
	cleanup()
	if fileExists(rcPath) {
		t.Fatalf("expected cleanup to delete temp config file %q", rcPath)
	}
}

func TestCmdSyncRcloneWriteParseAndClear(t *testing.T) {
	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna")
	homeDir := filepath.Join(tmp, "home")
	if err := os.MkdirAll(jasnaRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binName := "rclone"
	if runtime.GOOS == "windows" {
		binName = "rclone.bat"
	}
	if err := os.WriteFile(filepath.Join(binDir, binName), []byte("@echo off\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	runSync := func(payload string) {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteString(payload); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		origStdin := os.Stdin
		os.Stdin = r
		defer func() {
			os.Stdin = origStdin
			_ = r.Close()
		}()
		if err := cmdSyncRclone(); err != nil {
			t.Fatalf("cmdSyncRclone(%s) failed: %v", payload, err)
		}
	}

	writePayload, _ := json.Marshal(map[string]any{
		"jasna_root":    jasnaRoot,
		"rclone_config": "[gd_one]\ntype = drive\n\n[gd_two]\ntype = s3\n",
	})
	runSync(string(writePayload))
	rcPath := filepath.Join(jasnaRoot, "config", "rclone", "rclone.conf")
	if !fileExists(rcPath) {
		t.Fatalf("expected sync-rclone to write %q", rcPath)
	}
	remotes := parseRcloneRemotesFromFile(rcPath)
	if len(remotes) != 2 || remotes[0] != "gd_one" || remotes[1] != "gd_two" {
		t.Fatalf("unexpected parsed remotes: %+v", remotes)
	}

	clearPayload, _ := json.Marshal(map[string]any{
		"jasna_root": jasnaRoot,
		"clear":      true,
	})
	runSync(string(clearPayload))
	if fileExists(rcPath) {
		t.Fatalf("expected sync-rclone clear=true to delete %q", rcPath)
	}
	if got := parseRcloneRemotesFromFile(rcPath); len(got) != 0 {
		t.Fatalf("expected no remotes after clear, got %+v", got)
	}
}

func TestCmdSyncRcloneEnsureOnly(t *testing.T) {
	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna")
	homeDir := filepath.Join(tmp, "home")
	emptyPathDir := filepath.Join(tmp, "empty-path")
	for _, d := range []string{jasnaRoot, homeDir, emptyPathDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv("PATH", emptyPathDir)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	zf, err := zw.Create("rclone-v1.69.1-linux-amd64/rclone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zf.Write([]byte("#!/bin/sh\necho rclone v1.69.1\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBuf.Bytes())
	}))
	defer srv.Close()

	origURLFunc := rcloneDownloadURLFunc
	origVerifyFunc := rcloneVerifyBinFunc
	rcloneDownloadURLFunc = func(arch string) string { return srv.URL + "/rclone-" + arch + ".zip" }
	rcloneVerifyBinFunc = func(binPath string) error { return nil }
	defer func() {
		rcloneDownloadURLFunc = origURLFunc
		rcloneVerifyBinFunc = origVerifyFunc
	}()

	payload, _ := json.Marshal(map[string]any{
		"jasna_root":  jasnaRoot,
		"ensure_only": true,
	})
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inW.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = inW.Close()

	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdin := os.Stdin
	origStdout := os.Stdout
	os.Stdin = inR
	os.Stdout = outW
	callErr := cmdSyncRclone()
	_ = outW.Close()
	os.Stdin = origStdin
	os.Stdout = origStdout
	_ = inR.Close()

	var outBuf bytes.Buffer
	_, _ = outBuf.ReadFrom(outR)
	_ = outR.Close()

	if callErr != nil {
		t.Fatalf("cmdSyncRclone(ensure_only) failed: %v", callErr)
	}
	var resp map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &resp); err != nil {
		t.Fatalf("invalid json from cmdSyncRclone: %v (%s)", err, outBuf.String())
	}
	if installed, _ := resp["rclone_installed"].(bool); !installed {
		t.Fatalf("expected rclone_installed=true, got %+v", resp)
	}
	if installedNow, _ := resp["installed_now"].(bool); !installedNow {
		t.Fatalf("expected installed_now=true, got %+v", resp)
	}
	if configured, _ := resp["rclone_configured"].(bool); configured {
		t.Fatalf("expected rclone_configured=false, got %+v", resp)
	}
	if !fileExists(filepath.Join(jasnaRoot, "bin", "rclone")) {
		t.Fatalf("expected rclone binary extracted under jasnaRoot/bin/rclone")
	}
}

func TestCmdReadRclone(t *testing.T) {
	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna")
	homeDir := filepath.Join(tmp, "home")
	if err := os.MkdirAll(jasnaRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binName := "rclone"
	if runtime.GOOS == "windows" {
		binName = "rclone.bat"
	}
	if err := os.WriteFile(filepath.Join(binDir, binName), []byte("@echo off\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	runRead := func(payload string) map[string]any {
		t.Helper()
		inR, inW, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := inW.WriteString(payload); err != nil {
			t.Fatal(err)
		}
		_ = inW.Close()

		outR, outW, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		origStdin := os.Stdin
		origStdout := os.Stdout
		os.Stdin = inR
		os.Stdout = outW
		callErr := cmdReadRclone()
		_ = outW.Close()
		os.Stdin = origStdin
		os.Stdout = origStdout
		_ = inR.Close()

		var outBuf strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rErr := outR.Read(buf)
			if n > 0 {
				outBuf.Write(buf[:n])
			}
			if rErr != nil {
				break
			}
		}
		_ = outR.Close()
		if callErr != nil {
			t.Fatalf("cmdReadRclone failed: %v", callErr)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(outBuf.String())), &parsed); err != nil {
			t.Fatalf("decode read-rclone output %q: %v", outBuf.String(), err)
		}
		return parsed
	}

	readReq, _ := json.Marshal(map[string]any{"jasna_root": jasnaRoot})
	resMissing := runRead(string(readReq))
	if exists, _ := resMissing["exists"].(bool); exists {
		t.Fatalf("expected exists=false before sync, got %+v", resMissing)
	}
	if content, _ := resMissing["content"].(string); content != "" {
		t.Fatalf("expected empty content before sync, got %q", content)
	}

	// Sync a config with CRLF and multiple remotes, then verify cmdReadRclone returns full content.
	syncPayload, _ := json.Marshal(map[string]any{
		"jasna_root":    jasnaRoot,
		"rclone_config": "[gdrive]\r\ntype = drive\r\nscope = drive\r\n\r\n[onedrive]\r\ntype = onedrive\r\n",
	})
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = inW.Write(syncPayload)
	_ = inW.Close()
	origStdin := os.Stdin
	os.Stdin = inR
	syncErr := cmdSyncRclone()
	os.Stdin = origStdin
	_ = inR.Close()
	if syncErr != nil {
		t.Fatalf("cmdSyncRclone failed: %v", syncErr)
	}

	resPresent := runRead(string(readReq))
	if exists, _ := resPresent["exists"].(bool); !exists {
		t.Fatalf("expected exists=true after sync, got %+v", resPresent)
	}
	if p, _ := resPresent["path"].(string); p == "" {
		t.Fatalf("expected non-empty path after sync, got %+v", resPresent)
	}
	if content, _ := resPresent["content"].(string); !strings.Contains(content, "[gdrive]") || !strings.Contains(content, "[onedrive]") || strings.Contains(content, "\r\n") {
		t.Fatalf("unexpected content from read-rclone: %q", content)
	}
	remsRaw, _ := resPresent["remotes"].([]any)
	if len(remsRaw) != 2 || remsRaw[0] != "gdrive" || remsRaw[1] != "onedrive" {
		t.Fatalf("unexpected remotes from read-rclone: %+v", remsRaw)
	}
}

func TestCollectOverviewPreservesSucceededTaskAndTerminalHelper(t *testing.T) {
	if !isTerminalTaskStage("succeeded") || !isTerminalTaskStage("failed") || !isTerminalTaskStage("cancelled") {
		t.Fatalf("expected succeeded/failed/cancelled to be terminal")
	}
	if isTerminalTaskStage("scanning") || isTerminalTaskStage("waiting") {
		t.Fatalf("unexpected non-terminal stage reported terminal")
	}

	tmp := t.TempDir()
	prevState := stateBase
	prevDlState := downloadStateBase
	stateBase = filepath.Join(tmp, "jasna")
	downloadStateBase = filepath.Join(tmp, "downloads")
	defer func() {
		stateBase = prevState
		downloadStateBase = prevDlState
	}()

	jasnaRoot := filepath.Join(tmp, "jasna-root")
	workDir := filepath.Join(tmp, "work")
	tdir := filepath.Join(stateBase, "jasna_trialdone1")
	if err := os.MkdirAll(tdir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), TaskManifest{
		ID:          "jasna_trialdone1",
		Runner:      "colab-worker",
		Mode:        "trial",
		Model:       "ltx-undistilled",
		InputSource: "url",
	})
	_ = saveJSONAtomic(filepath.Join(tdir, "status.json"), TaskStatus{
		ID:         "jasna_trialdone1",
		PoolTaskID: "mt_trial_1",
		Mode:       "trial",
		Model:      "ltx-undistilled",
		Stage:      "succeeded",
		Progress:   100,
		FinishedAt: "2026-12-06T01:00:00Z",
	})

	payload, hasActive := collectOverviewWithWorkDir(jasnaRoot, workDir, 1, nil)
	if hasActive {
		t.Fatalf("expected hasActive=false when only task is succeeded")
	}
	if len(payload.Tasks) != 1 || payload.Tasks[0].Stage != "succeeded" || payload.Tasks[0].Error != "" {
		t.Fatalf("expected succeeded trial task preserved without overwriting, got %+v", payload.Tasks)
	}
}

func TestShouldAutoConfirmModelDownload(t *testing.T) {
	positives := []string{
		"Download LTX model files (14.9 GB)? [Y/n]:",
		"Model weights missing. Download 14.9 GB now? [y/N]",
		"Proceed to download model weights? (y/n)",
		"需要下载模型权重 (14.9 GB)，是否继续? [Y/n]",
	}
	for _, s := range positives {
		if !shouldAutoConfirmModelDownload(s) {
			t.Fatalf("expected shouldAutoConfirmModelDownload(%q) = true", s)
		}
	}

	negatives := []string{
		"",
		"Error: LTX model files missing in /root/jasna-pipeline/model_weights/ltx-restore. Run jasna in a terminal to download them (14.9 GB).",
		"LTX 1/4 scan: 50%|█████     | 500/1000",
		"Download finished: model.mp4",
	}
	for _, s := range negatives {
		if shouldAutoConfirmModelDownload(s) {
			t.Fatalf("expected shouldAutoConfirmModelDownload(%q) = false", s)
		}
	}
}

func TestRunJasnaWithInPlaceRetryWeightFailureNeverLaunchesJasnaOrStampsCooldown(t *testing.T) {
	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "status.json")
	if err := saveJSONAtomic(stPath, TaskStatus{ID: "jasna_w1", Stage: "queued"}); err != nil {
		t.Fatal(err)
	}

	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	prevSleep := workerRetrySleepFn
	defer func() {
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		workerRetrySleepFn = prevSleep
	}()

	var sleepCalls []time.Duration
	workerRetrySleepFn = func(ctx context.Context, d time.Duration, _ func(time.Duration)) bool {
		sleepCalls = append(sleepCalls, d)
		return true
	}

	weightAttempts := 0
	jasnaCalls := 0
	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error {
		weightAttempts++
		if jasnaCalls > 0 {
			t.Fatalf("jasna must not launch before weights succeed")
		}
		var cur TaskStatus
		if loadJSON(stPath, &cur) == nil && cur.JasnaStartedAt != "" {
			t.Fatalf("JasnaStartedAt must stay empty when weight pre-download fails, got %q", cur.JasnaStartedAt)
		}
		if weightAttempts < 3 {
			return errors.New("network timeout downloading weights")
		}
		return nil
	}

	workerRunJasnaFn = func(m *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		jasnaCalls++
		if onLaunch != nil {
			onLaunch(time.Now())
		}
		return nil, "", 0, nil
	}

	var st TaskStatus
	_ = loadJSON(stPath, &st)
	setStage := func(stage string, rc int, errMsg, _, _ string) {
		_ = loadJSON(stPath, &st)
		st.Stage = stage
		st.ExitCode = rc
		st.Error = errMsg
		_ = saveJSONAtomic(stPath, st)
	}

	m := &TaskManifest{
		ID:        "jasna_w1",
		JasnaRoot: filepath.Join(tmp, "jasna"),
		Mode:      "run",
		Model:     "ltx-undistilled",
	}
	_, rc, err := runJasnaWithInPlaceRetry(context.Background(), m, &st, stPath, m.ID, "/in.mp4", "/out.mkv", false, setStage, func(string) {}, nil)
	if err != nil || rc != 0 {
		t.Fatalf("expected success after weight pre-download retries, got rc=%d err=%v", rc, err)
	}
	if weightAttempts != 3 || jasnaCalls != 1 {
		t.Fatalf("expected 3 weight attempts and 1 jasna launch, got weight=%d jasna=%d", weightAttempts, jasnaCalls)
	}
	if len(sleepCalls) != 2 || sleepCalls[0] != 30*time.Second || sleepCalls[1] != 60*time.Second {
		t.Fatalf("expected 30s/60s weight backoff sleeps, got %v", sleepCalls)
	}
	_ = loadJSON(stPath, &st)
	if st.JasnaStartedAt == "" {
		t.Fatalf("expected JasnaStartedAt recorded once jasna launched")
	}
}

func TestRunJasnaWithInPlaceRetryRespects15MinCooldownAndRetriesInPlace(t *testing.T) {
	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "status.json")
	if err := saveJSONAtomic(stPath, TaskStatus{ID: "jasna_r1", Stage: "queued"}); err != nil {
		t.Fatal(err)
	}

	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	prevSleep := workerRetrySleepFn
	prevCooldown := workerJasnaCooldown
	defer func() {
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		workerRetrySleepFn = prevSleep
		workerJasnaCooldown = prevCooldown
	}()

	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }
	workerJasnaCooldown = 15 * time.Minute

	var sleepCalls []time.Duration
	workerRetrySleepFn = func(ctx context.Context, d time.Duration, _ func(time.Duration)) bool {
		sleepCalls = append(sleepCalls, d)
		return true
	}

	jasnaCalls := 0
	workerRunJasnaFn = func(m *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		jasnaCalls++
		switch jasnaCalls {
		case 1:
			// Failed immediately after launch (<15m) -> must wait ~15m
			if onLaunch != nil {
				onLaunch(time.Now().Add(-30 * time.Second))
			}
			return []string{"CUDA OOM"}, "CUDA OOM", 1, errors.New("exit status 1")
		case 2:
			// Failed after 16m runtime (>=15m) -> waits only 10s stabilization
			if onLaunch != nil {
				onLaunch(time.Now().Add(-16 * time.Minute))
			}
			return []string{"transient error"}, "transient error", 1, errors.New("exit status 1")
		default:
			if onLaunch != nil {
				onLaunch(time.Now())
			}
			return nil, "", 0, nil
		}
	}

	var st TaskStatus
	_ = loadJSON(stPath, &st)
	var stagesSeen []string
	setStage := func(stage string, rc int, errMsg, _, _ string) {
		stagesSeen = append(stagesSeen, stage)
		_ = loadJSON(stPath, &st)
		st.Stage = stage
		st.ExitCode = rc
		st.Error = errMsg
		_ = saveJSONAtomic(stPath, st)
	}

	m := &TaskManifest{
		ID:        "jasna_r1",
		JasnaRoot: filepath.Join(tmp, "jasna"),
		Mode:      "run",
		Model:     "ltx-undistilled",
	}
	_, rc, err := runJasnaWithInPlaceRetry(context.Background(), m, &st, stPath, m.ID, "/in.mp4", "/out.mkv", false, setStage, func(string) {}, nil)
	if err != nil || rc != 0 {
		t.Fatalf("expected in-place retry success, got rc=%d err=%v", rc, err)
	}
	if jasnaCalls != 3 {
		t.Fatalf("expected 3 jasna attempts, got %d", jasnaCalls)
	}
	if len(sleepCalls) != 2 || sleepCalls[0] < 14*time.Minute || sleepCalls[1] != 10*time.Second {
		t.Fatalf("expected [~14.5m, 10s] sleeps, got %v", sleepCalls)
	}
	if !strings.Contains(strings.Join(stagesSeen, ","), "retrying") {
		t.Fatalf("expected retrying stage recorded, got %v", stagesSeen)
	}
}

func TestExecuteDeployPipelineStagedAndSingleStageRetry(t *testing.T) {
	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	m := &DeployManifest{
		JasnaRoot: jasnaRoot,
		Model:     "ltx-undistilled",
	}

	var calls []string
	var lastStatus DeployStatus
	failWeights := true

	hooks := deployStageHooks{
		runRuntime: func() (bool, string, string, error) {
			calls = append(calls, "runtime")
			return false, "v0.13.0", "", nil
		},
		runRclone: func() (string, error) {
			calls = append(calls, "rclone")
			return "已安装 rclone 组件", nil
		},
		runWeights: func(resolvedTag string, onProgress func(float64, string)) (bool, string, error) {
			calls = append(calls, "weights")
			if onProgress != nil {
				onProgress(45.5, "权重 (1/3) downloading")
			}
			if failWeights {
				return false, "", errors.New("connection reset while downloading weights")
			}
			return false, "已就绪 3 个权重文件", nil
		},
	}

	// 1. Full run: runtime -> rclone -> weights (fails at weights)
	initial := buildInitialDeployStages(m, jasnaRoot, nil)
	err := executeDeployPipeline(context.Background(), m, jasnaRoot, initial, hooks, func(string) {}, func(st DeployStatus) {
		lastStatus = st
	})
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("expected weights failure, got %v", err)
	}
	if strings.Join(calls, ",") != "runtime,rclone,weights" {
		t.Fatalf("expected runtime,rclone,weights call sequence, got %v", calls)
	}
	if lastStatus.Stage != "failed" || lastStatus.FailedStage != "weights" {
		t.Fatalf("expected failed stage=weights, got %+v", lastStatus)
	}
	if len(lastStatus.Stages) != 3 ||
		lastStatus.Stages[0].Status != "done" ||
		lastStatus.Stages[1].Status != "done" ||
		lastStatus.Stages[2].Status != "failed" {
		t.Fatalf("expected [done, done, failed], got %+v", lastStatus.Stages)
	}

	// 2. Single-stage retry ("weights"): must skip runtime & rclone (0 invocations) and succeed
	calls = nil
	failWeights = false
	mRetry := &DeployManifest{
		JasnaRoot: jasnaRoot,
		Model:     "ltx-undistilled",
		Stage:     "weights",
	}
	retryInitial := buildInitialDeployStages(mRetry, jasnaRoot, &lastStatus)
	var retryStatus DeployStatus
	err = executeDeployPipeline(context.Background(), mRetry, jasnaRoot, retryInitial, hooks, func(string) {}, func(st DeployStatus) {
		retryStatus = st
	})
	if err != nil {
		t.Fatalf("expected weights retry to succeed, got %v", err)
	}
	if strings.Join(calls, ",") != "weights" {
		t.Fatalf("expected ONLY weights stage to execute on single-stage retry, got %v", calls)
	}
	if retryStatus.Stage != "succeeded" || retryStatus.FailedStage != "" || retryStatus.Progress != 100 {
		t.Fatalf("expected succeeded status after weights retry, got %+v", retryStatus)
	}
	if retryStatus.Stages[0].Status != "done" || retryStatus.Stages[1].Status != "done" || retryStatus.Stages[2].Status != "done" {
		t.Fatalf("expected all 3 stages done after retry, got %+v", retryStatus.Stages)
	}
}

func TestExecuteDeployPipelineResumeFromFailedRcloneStage(t *testing.T) {
	prevCheck := deployCheckExecFn
	deployCheckExecFn = fileExists
	defer func() { deployCheckExecFn = prevCheck }()

	tmp := t.TempDir()
	jasnaRoot := filepath.Join(tmp, "jasna-pipeline")
	curDir := filepath.Join(jasnaRoot, "current")
	if err := os.MkdirAll(curDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(curDir, "jasna"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	prevStatus := DeployStatus{
		Stage:       "failed",
		FailedStage: "rclone",
		Stages: []DeployStageStep{
			{Key: "runtime", Label: "Jasna 运行时", Status: "done", Progress: 100},
			{Key: "rclone", Label: "远程上传组件 (rclone)", Status: "failed", Error: "network timeout"},
			{Key: "weights", Label: "LTX 模型权重", Status: "pending"},
		},
	}

	mResume := &DeployManifest{
		JasnaRoot: jasnaRoot,
		Model:     "ltx-undistilled",
		Stage:     "resume",
	}
	initial := buildInitialDeployStages(mResume, jasnaRoot, &prevStatus)

	var calls []string
	var finalSt DeployStatus
	hooks := deployStageHooks{
		runRuntime: func() (bool, string, string, error) {
			calls = append(calls, "runtime")
			return false, "v0.13.0", "", nil
		},
		runRclone: func() (string, error) {
			calls = append(calls, "rclone")
			return "rclone 已就绪", nil
		},
		runWeights: func(resolvedTag string, onProgress func(float64, string)) (bool, string, error) {
			calls = append(calls, "weights")
			return false, "已就绪 3 个权重文件", nil
		},
	}

	err := executeDeployPipeline(context.Background(), mResume, jasnaRoot, initial, hooks, func(string) {}, func(st DeployStatus) {
		finalSt = st
	})
	if err != nil {
		t.Fatalf("expected resume deploy to succeed, got %v", err)
	}
	if strings.Join(calls, ",") != "rclone,weights" {
		t.Fatalf("expected resume to skip runtime and run rclone,weights, got %v", calls)
	}
	if finalSt.Stage != "succeeded" || len(finalSt.Stages) != 3 {
		t.Fatalf("unexpected final status: %+v", finalSt)
	}
}

func TestApplyUploadUpdateToTasks(t *testing.T) {
	prevState := stateBase
	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "state")
	defer func() { stateBase = prevState }()

	// 1. Waiting run task -> should update manifest.json AND status.json (tmux is not alive)
	waitDir := filepath.Join(stateBase, "jasna_aa11bb22")
	if err := saveJSONAtomic(filepath.Join(waitDir, "manifest.json"), TaskManifest{
		ID:           "jasna_aa11bb22",
		Mode:         "run",
		AutoUpload:   false,
		UploadMode:   "none",
		UploadSuffix: ".bin",
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSONAtomic(filepath.Join(waitDir, "status.json"), TaskStatus{
		ID:         "jasna_aa11bb22",
		Stage:      "waiting",
		AutoUpload: false,
		UploadMode: "none",
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Active processing run task -> should update manifest.json (and status.json when not alive)
	procDir := filepath.Join(stateBase, "jasna_cc33dd44")
	if err := saveJSONAtomic(filepath.Join(procDir, "manifest.json"), TaskManifest{
		ID:         "jasna_cc33dd44",
		Mode:       "run",
		AutoUpload: true,
		UploadMode: "local_dir",
		LocalCopyDir: "/old/dir",
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSONAtomic(filepath.Join(procDir, "status.json"), TaskStatus{
		ID:           "jasna_cc33dd44",
		Stage:        "processing",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "/old/dir",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Trial task -> must be skipped
	trialDir := filepath.Join(stateBase, "jasna_ee55ff66")
	if err := saveJSONAtomic(filepath.Join(trialDir, "manifest.json"), TaskManifest{
		ID:         "jasna_ee55ff66",
		Mode:       "trial",
		AutoUpload: false,
		UploadMode: "none",
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSONAtomic(filepath.Join(trialDir, "status.json"), TaskStatus{
		ID:    "jasna_ee55ff66",
		Stage: "processing",
	}); err != nil {
		t.Fatal(err)
	}

	// 4. Terminal succeeded task -> must be skipped
	doneDir := filepath.Join(stateBase, "jasna_77889900")
	if err := saveJSONAtomic(filepath.Join(doneDir, "manifest.json"), TaskManifest{
		ID:         "jasna_77889900",
		Mode:       "run",
		AutoUpload: true,
		UploadMode: "local_dir",
		LocalCopyDir: "/done/dir",
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSONAtomic(filepath.Join(doneDir, "status.json"), TaskStatus{
		ID:    "jasna_77889900",
		Stage: "succeeded",
	}); err != nil {
		t.Fatal(err)
	}

	// Update to rclone
	updated, err := applyUploadUpdateToTasks(TaskUploadUpdateRequest{
		AutoUpload:     true,
		UploadMode:     "rclone",
		DriveDest:      "gdrive:NewOut",
		UploadSuffix:   "",
		DriveChunkSize: "128M",
		DriveTransfers: 4,
	})
	if err != nil {
		t.Fatalf("applyUploadUpdateToTasks rclone failed: %v", err)
	}
	if strings.Join(updated, ",") != "jasna_aa11bb22,jasna_cc33dd44" {
		t.Fatalf("unexpected updated IDs: %v", updated)
	}
	var mWait TaskManifest
	if err := loadJSON(filepath.Join(waitDir, "manifest.json"), &mWait); err != nil {
		t.Fatal(err)
	}
	if !mWait.AutoUpload || mWait.UploadMode != "rclone" || mWait.DriveDest != "gdrive:NewOut" || mWait.UploadSuffix != "" || mWait.DriveChunkSize != "128M" || mWait.DriveTransfers != 4 {
		t.Fatalf("unexpected updated waiting manifest: %+v", mWait)
	}
	var stWait TaskStatus
	if err := loadJSON(filepath.Join(waitDir, "status.json"), &stWait); err != nil {
		t.Fatal(err)
	}
	if !stWait.AutoUpload || stWait.UploadMode != "rclone" || stWait.DriveDest != "gdrive:NewOut" {
		t.Fatalf("unexpected synced waiting status: %+v", stWait)
	}
	var mTrial TaskManifest
	_ = loadJSON(filepath.Join(trialDir, "manifest.json"), &mTrial)
	if mTrial.AutoUpload || mTrial.UploadMode != "none" {
		t.Fatalf("trial task must remain non-uploading, got %+v", mTrial)
	}
	var mDone TaskManifest
	_ = loadJSON(filepath.Join(doneDir, "manifest.json"), &mDone)
	if mDone.UploadMode != "local_dir" || mDone.LocalCopyDir != "/done/dir" {
		t.Fatalf("terminal task must not be modified, got %+v", mDone)
	}

	// Update to drive_mount, then local_dir, then none
	if _, err := applyUploadUpdateToTasks(TaskUploadUpdateRequest{
		AutoUpload: true,
		UploadMode: "drive_mount",
		DriveDest:  "/content/drive/MyDrive/Custom",
	}); err != nil {
		t.Fatalf("drive_mount update failed: %v", err)
	}
	var mDrive TaskManifest
	_ = loadJSON(filepath.Join(procDir, "manifest.json"), &mDrive)
	if mDrive.UploadMode != "drive_mount" || mDrive.DriveDest != "/content/drive/MyDrive/Custom" || mDrive.LocalCopyDir != "" {
		t.Fatalf("unexpected drive_mount manifest: %+v", mDrive)
	}

	if _, err := applyUploadUpdateToTasks(TaskUploadUpdateRequest{
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "/new/archive",
	}); err != nil {
		t.Fatalf("local_dir update failed: %v", err)
	}
	var mLocal TaskManifest
	_ = loadJSON(filepath.Join(procDir, "manifest.json"), &mLocal)
	if mLocal.UploadMode != "local_dir" || mLocal.LocalCopyDir != "/new/archive" || mLocal.DriveDest != "" {
		t.Fatalf("unexpected local_dir manifest: %+v", mLocal)
	}

	if _, err := applyUploadUpdateToTasks(TaskUploadUpdateRequest{
		AutoUpload: false,
		UploadMode: "none",
	}); err != nil {
		t.Fatalf("none update failed: %v", err)
	}
	var mNone TaskManifest
	_ = loadJSON(filepath.Join(procDir, "manifest.json"), &mNone)
	if mNone.AutoUpload || mNone.UploadMode != "none" {
		t.Fatalf("unexpected none manifest: %+v", mNone)
	}
}

func TestRunSingleModeAppliesUpdatedUploadDirAfterInference(t *testing.T) {
	prevState := stateBase
	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	defer func() {
		stateBase = prevState
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		cancelRequested.Store(false)
	}()

	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }

	runCase := func(name string, initAuto bool, initMode, initDir string, updateReq TaskUploadUpdateRequest, wantUploaded bool, wantDir, wantSuffix string) {
		t.Run(name, func(t *testing.T) {
			cancelRequested.Store(false)
			tmp := t.TempDir()
			stateBase = filepath.Join(tmp, "state")
			tid := "jasna_11223344"
			tdir := filepath.Join(stateBase, tid)
			inFile := filepath.Join(tmp, "in.mp4")
			outFile := filepath.Join(tmp, "out-LTX.mp4")
			if err := os.WriteFile(inFile, []byte("input-video"), 0o600); err != nil {
				t.Fatal(err)
			}

			m := TaskManifest{
				ID:           tid,
				Mode:         "run",
				Model:        "ltx-undistilled",
				InputSource:  "remote",
				InputPath:    inFile,
				OutputPath:   outFile,
				WorkDir:      filepath.Join(tmp, "work"),
				JasnaRoot:    filepath.Join(tmp, "jasna"),
				AutoUpload:   initAuto,
				UploadMode:   initMode,
				LocalCopyDir: initDir,
				UploadSuffix: ".bin",
			}
			st := TaskStatus{
				ID:           tid,
				Stage:        "processing",
				Mode:         "run",
				AutoUpload:   initAuto,
				UploadMode:   initMode,
				LocalCopyDir: initDir,
				UploadSuffix: ".bin",
			}
			stPath := filepath.Join(tdir, "status.json")
			if err := saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m); err != nil {
				t.Fatal(err)
			}
			if err := saveJSONAtomic(stPath, st); err != nil {
				t.Fatal(err)
			}

			workerRunJasnaFn = func(curM *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
				if err := os.WriteFile(outputPath, []byte("restored-video-bytes"), 0o600); err != nil {
					return nil, "", 1, err
				}
				updateReq.TaskIDs = []string{tid}
				if _, err := applyUploadUpdateToTasks(updateReq); err != nil {
					return nil, "", 1, err
				}
				return nil, "", 0, nil
			}

			setStage := func(stage string, rc int, errMsg, rpath, outp string) {
				_ = loadJSON(stPath, &st)
				syncStatusUploadFields(&st, &m)
				st.Stage = stage
				st.ExitCode = rc
				st.Error = errMsg
				if rpath != "" {
					st.RemotePath = rpath
				}
				if outp != "" {
					st.OutputPath = outp
				}
				_ = saveJSONAtomic(stPath, st)
			}

			if err := runSingleMode(context.Background(), &m, &st, tdir, stPath, setStage, func(string) {}, nil, nil); err != nil {
				t.Fatalf("runSingleMode failed: %v", err)
			}

			var finalSt TaskStatus
			if err := loadJSON(stPath, &finalSt); err != nil {
				t.Fatal(err)
			}
			if finalSt.Stage != "succeeded" {
				t.Fatalf("expected succeeded stage, got %+v", finalSt)
			}
			if !wantUploaded {
				if finalSt.AutoUpload || finalSt.UploadMode != "none" || finalSt.RemotePath != "" {
					t.Fatalf("expected upload skipped, got %+v", finalSt)
				}
				if initDir != "" {
					if ents, err := os.ReadDir(initDir); err == nil && len(ents) > 0 {
						t.Fatalf("expected initial archive dir %s to remain empty, found %v", initDir, ents)
					}
				}
				return
			}

			wantName := "out-LTX" + wantSuffix
			if wantSuffix == "" {
				wantName = "out-LTX.mp4"
			}
			wantPath := filepath.Join(wantDir, wantName)
			if !fileExists(wantPath) {
				t.Fatalf("expected uploaded file at new dir %s", wantPath)
			}
			if finalSt.RemotePath != wantPath || finalSt.LocalCopyDir != wantDir || finalSt.UploadMode != "local_dir" || !finalSt.AutoUpload {
				t.Fatalf("unexpected final status after dynamic upload dir change: %+v", finalSt)
			}
			if initDir != "" && initDir != wantDir {
				if ents, err := os.ReadDir(initDir); err == nil && len(ents) > 0 {
					t.Fatalf("expected old archive dir %s not to receive file, found %v", initDir, ents)
				}
			}
		})
	}

	tmpBase := t.TempDir()
	runCase("none_to_local_dir", false, "none", "", TaskUploadUpdateRequest{
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: filepath.Join(tmpBase, "new1"),
		UploadSuffix: ".bin",
	}, true, filepath.Join(tmpBase, "new1"), ".bin")

	runCase("old_local_dir_to_new_local_dir", true, "local_dir", filepath.Join(tmpBase, "old2"), TaskUploadUpdateRequest{
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: filepath.Join(tmpBase, "new2"),
		UploadSuffix: ".dat",
	}, true, filepath.Join(tmpBase, "new2"), ".dat")

	runCase("local_dir_to_none", true, "local_dir", filepath.Join(tmpBase, "old3"), TaskUploadUpdateRequest{
		AutoUpload: false,
		UploadMode: "none",
	}, false, "", "")
}

func TestRunUploadWithRetryPicksUpUpdatedManifest(t *testing.T) {
	prevSleep := workerRetrySleepFn
	defer func() {
		workerRetrySleepFn = prevSleep
		cancelRequested.Store(false)
	}()
	cancelRequested.Store(false)
	workerRetrySleepFn = sleepInterruptible

	tmp := t.TempDir()
	tdir := filepath.Join(tmp, "jasna_retry1")
	manifestPath := filepath.Join(tdir, "manifest.json")
	stPath := filepath.Join(tdir, "status.json")
	outFile := filepath.Join(tmp, "clip-LTX.mp4")
	validDir := filepath.Join(tmp, "new-archive")
	if err := os.WriteFile(outFile, []byte("video-payload"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := TaskManifest{
		ID:           "jasna_retry1",
		Mode:         "run",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "", // invalid initially so attempt 1 fails
		UploadSuffix: ".bin",
	}
	st := TaskStatus{ID: "jasna_retry1", Stage: "uploading"}
	if err := saveJSONAtomic(manifestPath, m); err != nil {
		t.Fatal(err)
	}
	if err := saveJSONAtomic(stPath, st); err != nil {
		t.Fatal(err)
	}

	// Mutate manifest.json after 150ms while runUploadWithRetry is sleeping in 30s backoff
	go func() {
		time.Sleep(150 * time.Millisecond)
		updated := m
		updated.LocalCopyDir = validDir
		_ = saveJSONAtomic(manifestPath, updated)
	}()

	start := time.Now()
	rpath, err := runUploadWithRetry(context.Background(), &st, stPath, manifestPath, func(string) {}, func() (string, error) {
		reloadTaskUploadConfig(tdir, &m, nil)
		dest := effectiveUploadDest(m.UploadMode, m.DriveDest, m.LocalCopyDir)
		return uploadOneFile(outFile, m.UploadMode, m.UploadSuffix, dest, tmp, "", 1, "", nil, func(renamed string) {
			outFile = renamed
		})
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected runUploadWithRetry to succeed after manifest update, got %v", err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("expected early wakeup before 30s backoff, took %v", elapsed)
	}
	wantPath := filepath.Join(validDir, "clip-LTX.bin")
	if rpath != wantPath || !fileExists(wantPath) {
		t.Fatalf("expected uploaded file at %s, got rpath=%q", wantPath, rpath)
	}
}

func TestRunBatchModeReloadsUploadConfigMidBatch(t *testing.T) {
	prevState := stateBase
	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	defer func() {
		stateBase = prevState
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		cancelRequested.Store(false)
	}()
	cancelRequested.Store(false)
	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }

	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "state")
	tid := "jasna_ba7c1111"
	tdir := filepath.Join(stateBase, tid)
	dir1 := filepath.Join(tmp, "archive1")
	dir2 := filepath.Join(tmp, "archive2")

	in1 := filepath.Join(tmp, "v1.mp4")
	in2 := filepath.Join(tmp, "v2.mp4")
	out1 := filepath.Join(tmp, "out", "v1-LTX.mp4")
	out2 := filepath.Join(tmp, "out", "v2-LTX.mp4")
	_ = os.WriteFile(in1, []byte("v1"), 0o600)
	_ = os.WriteFile(in2, []byte("v2"), 0o600)

	m := TaskManifest{
		ID:           tid,
		Mode:         "run",
		Model:        "ltx-undistilled",
		InputSource:  "batch",
		WorkDir:      filepath.Join(tmp, "work"),
		OutputDir:    filepath.Join(tmp, "out"),
		JasnaRoot:    filepath.Join(tmp, "jasna"),
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: dir1,
		UploadSuffix: ".bin",
	}
	st := TaskStatus{
		ID:           tid,
		Mode:         "run",
		Stage:        "processing",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: dir1,
		UploadSuffix: ".bin",
		TotalItems:   2,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: in1, OutputPath: out1, Stage: "pending"},
			{Index: 1, InputPath: in2, OutputPath: out2, Stage: "pending"},
		},
	}
	stPath := filepath.Join(tdir, "status.json")
	_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m)
	_ = saveJSONAtomic(stPath, st)

	callCount := 0
	workerRunJasnaFn = func(curM *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		callCount++
		if err := os.WriteFile(outputPath, []byte("video-"+filepath.Base(outputPath)), 0o600); err != nil {
			return nil, "", 1, err
		}
		if callCount == 2 {
			if _, err := applyUploadUpdateToTasks(TaskUploadUpdateRequest{
				TaskIDs:      []string{tid},
				AutoUpload:   true,
				UploadMode:   "local_dir",
				LocalCopyDir: dir2,
				UploadSuffix: ".bin",
			}); err != nil {
				return nil, "", 1, err
			}
		}
		return nil, "", 0, nil
	}

	setStage := func(stage string, rc int, errMsg, rpath, outp string) {
		_ = loadJSON(stPath, &st)
		syncStatusUploadFields(&st, &m)
		st.Stage = stage
		st.ExitCode = rc
		st.Error = errMsg
		if rpath != "" {
			st.RemotePath = rpath
		}
		_ = saveJSONAtomic(stPath, st)
	}

	if err := runBatchMode(context.Background(), &m, &st, tdir, stPath, setStage, func(string) {}, nil, nil); err != nil {
		t.Fatalf("runBatchMode failed: %v", err)
	}

	if !fileExists(filepath.Join(dir1, "v1-LTX.bin")) {
		t.Fatalf("expected item 1 uploaded to dir1")
	}
	if fileExists(filepath.Join(dir1, "v2-LTX.bin")) {
		t.Fatalf("expected item 2 NOT uploaded to dir1")
	}
	if !fileExists(filepath.Join(dir2, "v2-LTX.bin")) {
		t.Fatalf("expected item 2 uploaded to updated dir2")
	}
}

func TestOverviewOverlaysManifestUploadFields(t *testing.T) {
	prevState := stateBase
	prevDlState := downloadStateBase
	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "jasna")
	downloadStateBase = filepath.Join(tmp, "dl")
	defer func() {
		stateBase = prevState
		downloadStateBase = prevDlState
	}()

	tid := "jasna_ov01aabb"
	tdir := filepath.Join(stateBase, tid)
	_ = saveJSONAtomic(filepath.Join(tdir, "status.json"), TaskStatus{
		ID:         tid,
		Stage:      "waiting",
		AutoUpload: false,
		UploadMode: "none",
	})
	_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), TaskManifest{
		ID:           tid,
		Mode:         "run",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "/tmp/new-archive",
		UploadSuffix: ".bin",
	})

	ov, _ := collectOverviewWithWorkDir(filepath.Join(tmp, "root"), filepath.Join(tmp, "work"), 3, newWatchState())
	if len(ov.Tasks) != 1 {
		t.Fatalf("expected 1 task in overview, got %d", len(ov.Tasks))
	}
	got := ov.Tasks[0]
	if !got.AutoUpload || got.UploadMode != "local_dir" || got.LocalCopyDir != "/tmp/new-archive" || got.UploadSuffix != ".bin" {
		t.Fatalf("expected overview to reflect manifest upload fields, got %+v", got)
	}
}

func TestFormatJasnaCommandForLog(t *testing.T) {
	runCmd := formatJasnaCommandForLog(
		"/root/.jasna/current/jasna",
		[]string{
			"--input", "/mnt/data/sample video.mp4",
			"--output", "/mnt/out/sample's-LTX.mp4",
			"--device", "cuda:0",
			"--restoration-model-name", "ltx-undistilled",
			"--codec", "hevc",
			"--cq", "20",
			"--post-export-video-command", "/tmp/colab-worker post-export-hook --marker '/tmp/export.ok' --input {input}",
		},
		"0",
	)
	if !strings.HasPrefix(runCmd, "CUDA_VISIBLE_DEVICES=0 /root/.jasna/current/jasna --input '/mnt/data/sample video.mp4'") {
		t.Fatalf("unexpected run command prefix/quoting: %s", runCmd)
	}
	if !strings.Contains(runCmd, "'/mnt/out/sample'\\''s-LTX.mp4'") {
		t.Fatalf("expected single quote escaping in output path: %s", runCmd)
	}
	if !strings.Contains(runCmd, "--post-export-video-command '/tmp/colab-worker post-export-hook") {
		t.Fatalf("expected quoted hook command: %s", runCmd)
	}
	if strings.Contains(runCmd, "--ltx-trial") {
		t.Fatalf("expected run command not to contain --ltx-trial: %s", runCmd)
	}

	trialCmd := formatJasnaCommandForLog(
		"/root/.jasna/current/jasna",
		[]string{
			"--input", "/mnt/data/a.mp4",
			"--output", "/mnt/out/a-LTX-trial.mp4",
			"--restoration-model-name", "ltx-undistilled",
			"--ltx-trial",
		},
		"auto",
	)
	if strings.Contains(trialCmd, "CUDA_VISIBLE_DEVICES=") {
		t.Fatalf("expected auto GPU not to prepend CUDA_VISIBLE_DEVICES: %s", trialCmd)
	}
	if !strings.Contains(trialCmd, "--ltx-trial") {
		t.Fatalf("expected trial command to contain --ltx-trial: %s", trialCmd)
	}
	if emptyArg := formatJasnaCommandForLog("/bin/jasna", []string{"--encoder-settings", ""}, ""); !strings.Contains(emptyArg, "--encoder-settings ''") {
		t.Fatalf("expected empty arg quoted as '': %s", emptyArg)
	}
}

func TestUploadAndTaskPathsExpandHomeTilde(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)

	m := TaskManifest{
		ID:           "jasna_tilde1",
		WorkDir:      "~/jasna-work/jasna-jobs/jasna_tilde1/.jasna-work",
		OutputPath:   "~/jasna-work/outputs/dvaj-434-LTX-328a3072.mp4",
		LocalCopyDir: "~/jasna-archive",
		InputURL:     "https://cdn.example.com/dvaj-434.mp4",
	}
	st := TaskStatus{
		ID:           "jasna_tilde1",
		WorkDir:      "~/jasna-work/jasna-jobs/jasna_tilde1/.jasna-work",
		OutputPath:   "~/jasna-work/outputs/dvaj-434-LTX-328a3072.mp4",
		LocalCopyDir: "~/jasna-archive",
	}
	normalizeTaskPaths(&m, &st)

	wantOut := filepath.Join(tmpHome, "jasna-work", "outputs", "dvaj-434-LTX-328a3072.mp4")
	wantArchive := filepath.Join(tmpHome, "jasna-archive")
	if m.OutputPath != wantOut || st.OutputPath != wantOut {
		t.Fatalf("expected expanded OutputPath %q, got manifest=%q status=%q", wantOut, m.OutputPath, st.OutputPath)
	}
	if m.LocalCopyDir != wantArchive || st.LocalCopyDir != wantArchive {
		t.Fatalf("expected expanded LocalCopyDir %q, got manifest=%q status=%q", wantArchive, m.LocalCopyDir, st.LocalCopyDir)
	}

	if err := os.MkdirAll(filepath.Dir(wantOut), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wantOut, []byte("fake-mp4-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	tildeOut := "~/jasna-work/outputs/dvaj-434-LTX-328a3072.mp4"
	resolved := resolveLocalOutput(tildeOut, ".zip", "")
	if resolved != wantOut {
		t.Fatalf("resolveLocalOutput(%q) = %q, want %q", tildeOut, resolved, wantOut)
	}

	var renamedTo string
	rpath, err := uploadOneFile(
		tildeOut,
		"local_dir",
		".zip",
		"~/jasna-archive",
		filepath.Join(tmpHome, "jasna-root"),
		"",
		1,
		"",
		nil,
		func(renamed string) { renamedTo = renamed },
	)
	if err != nil {
		t.Fatalf("uploadOneFile with tilde paths failed: %v", err)
	}
	wantRenamed := filepath.Join(tmpHome, "jasna-work", "outputs", "dvaj-434-LTX-328a3072.zip")
	wantDst := filepath.Join(wantArchive, "dvaj-434-LTX-328a3072.zip")
	if renamedTo != wantRenamed {
		t.Fatalf("expected renamed path %q, got %q", wantRenamed, renamedTo)
	}
	if rpath != wantDst || !fileExists(wantDst) {
		t.Fatalf("expected uploaded target %q to exist, got rpath=%q", wantDst, rpath)
	}
}

func TestFindActiveRemoteTaskForPoolLocked(t *testing.T) {
	prevState := stateBase
	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "state")
	defer func() { stateBase = prevState }()

	_ = saveJSONAtomic(filepath.Join(stateBase, "jasna_done0001", "status.json"), TaskStatus{
		ID:         "jasna_done0001",
		PoolTaskID: "mt_8578db4c",
		Stage:      "succeeded",
	})
	_ = saveJSONAtomic(filepath.Join(stateBase, "jasna_dead0002", "status.json"), TaskStatus{
		ID:         "jasna_dead0002",
		PoolTaskID: "mt_8578db4c",
		Stage:      "uploading",
	})

	aliveMap := map[string]bool{}
	isAlive := func(name string) bool { return aliveMap[name] }

	if dupID, dup := findActiveRemoteTaskForPoolLocked("mt_8578db4c", "jasna_new0003", isAlive); dup {
		t.Fatalf("expected no duplicate when prior tasks are terminal/dead, got %q", dupID)
	}

	_ = saveJSONAtomic(filepath.Join(stateBase, "jasna_live0004", "status.json"), TaskStatus{
		ID:          "jasna_live0004",
		PoolTaskID:  "mt_8578db4c",
		TmuxSession: "cw_jasna_live0004",
		Stage:       "retrying",
	})
	aliveMap["cw_jasna_live0004"] = true

	dupID, dup := findActiveRemoteTaskForPoolLocked("mt_8578db4c", "jasna_new0005", isAlive)
	if !dup || dupID != "jasna_live0004" {
		t.Fatalf("expected duplicate active task jasna_live0004, got dup=%v id=%q", dup, dupID)
	}

	if _, dupSelf := findActiveRemoteTaskForPoolLocked("mt_8578db4c", "jasna_live0004", isAlive); dupSelf {
		t.Fatalf("expected excludeTaskID to skip itself")
	}

	aliveMap["cw_jasna_live0004"] = false
	_ = saveJSONAtomic(filepath.Join(stateBase, "jasna_wait0006", "status.json"), TaskStatus{
		ID:         "jasna_wait0006",
		PoolTaskID: "mt_8578db4c",
		Stage:      "waiting",
	})
	dupWaitID, dupWait := findActiveRemoteTaskForPoolLocked("mt_8578db4c", "jasna_new0007", isAlive)
	if !dupWait || dupWaitID != "jasna_wait0006" {
		t.Fatalf("expected duplicate waiting task jasna_wait0006, got dup=%v id=%q", dupWait, dupWaitID)
	}
}

func TestRenameFileWithSuffixIdempotentWhenTargetAlreadyExists(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)

	outDir := filepath.Join(tmpHome, "jasna-work", "outputs")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(outDir, "sdam-8303-LTX-e9f46fe7.zip")
	if err := os.WriteFile(zipPath, []byte("renamed-video-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := renameFileWithSuffix("~/jasna-work/outputs/sdam-8303-LTX-e9f46fe7.mp4", ".zip", nil)
	if err != nil {
		t.Fatalf("expected idempotent renameFileWithSuffix to succeed when .zip already exists, got %v", err)
	}
	if got != zipPath {
		t.Fatalf("expected %q, got %q", zipPath, got)
	}
}

func TestReloadTaskUploadConfigExpandsTildeLocalCopyDir(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)

	tdir := t.TempDir()
	manifest := TaskManifest{
		ID:           "jasna_reload1",
		Mode:         "run",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "~/jasna-archive",
	}
	if err := saveJSONAtomic(filepath.Join(tdir, "manifest.json"), manifest); err != nil {
		t.Fatal(err)
	}

	m := TaskManifest{
		ID:           "jasna_reload1",
		Mode:         "run",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: filepath.Join(tmpHome, "jasna-archive"),
	}
	if changed := reloadTaskUploadConfig(tdir, &m, nil); changed {
		t.Fatalf("expected no spurious reload when tilde and expanded LocalCopyDir match")
	}

	manifest.LocalCopyDir = "~/jasna-archive-new"
	if err := saveJSONAtomic(filepath.Join(tdir, "manifest.json"), manifest); err != nil {
		t.Fatal(err)
	}
	if changed := reloadTaskUploadConfig(tdir, &m, nil); !changed {
		t.Fatalf("expected reload when LocalCopyDir changed")
	}
	wantNew := filepath.Join(tmpHome, "jasna-archive-new")
	if m.LocalCopyDir != wantNew {
		t.Fatalf("expected expanded LocalCopyDir %q, got %q", wantNew, m.LocalCopyDir)
	}
}

func TestCanTakeOverUploadRetry(t *testing.T) {
	if !canTakeOverUploadRetry(TaskStatus{Stage: "retrying", LastStage: "uploading"}) {
		t.Fatalf("expected retrying+uploading to allow takeover")
	}
	if canTakeOverUploadRetry(TaskStatus{Stage: "uploading", LastStage: "uploading"}) {
		t.Fatalf("expected active uploading not to trigger takeover")
	}
	if canTakeOverUploadRetry(TaskStatus{Stage: "retrying", LastStage: "processing"}) {
		t.Fatalf("expected retrying+processing not to trigger upload takeover")
	}
}

func TestRunSingleModeUploadEmitsUploadingStageOnceAndHandlesTilde(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)

	prevState := stateBase
	stateBase = filepath.Join(t.TempDir(), "state")
	defer func() { stateBase = prevState }()

	taskID := "jasna_single_up"
	tdir := filepath.Join(stateBase, taskID)
	stPath := filepath.Join(tdir, "status.json")
	outFile := filepath.Join(tmpHome, "jasna-work", "outputs", "clip-LTX.mp4")
	if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outFile, []byte("video-payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(tdir, "infer.done"), []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := TaskManifest{
		ID:           taskID,
		Mode:         "run",
		InputSource:  "remote",
		InputPath:    filepath.Join(tmpHome, "clip.mp4"),
		OutputPath:   "~/jasna-work/outputs/clip-LTX.mp4",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		UploadSuffix: ".zip",
		LocalCopyDir: "~/jasna-archive",
	}
	st := TaskStatus{
		ID:         taskID,
		Mode:       "run",
		OutputPath: m.OutputPath,
	}
	if err := saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m); err != nil {
		t.Fatal(err)
	}
	if err := saveJSONAtomic(stPath, st); err != nil {
		t.Fatal(err)
	}

	var stageTransitions []string
	var releasedAtStage string
	var releasedDispatchWaiting bool
	releasedCalled := false
	setStage := func(stage string, rc int, errMsg, rpath, outp string) {
		stageTransitions = append(stageTransitions, stage)
		st.Stage = stage
		st.ExitCode = rc
		st.Error = errMsg
		if rpath != "" {
			st.RemotePath = rpath
		}
		if outp != "" {
			st.OutputPath = outp
		}
	}

	if err := runSingleMode(context.Background(), &m, &st, tdir, stPath, setStage, func(string) {}, func(string, byte) {}, func(dispatchWaiting bool) {
		releasedCalled = true
		releasedDispatchWaiting = dispatchWaiting
		releasedAtStage = st.Stage
	}); err != nil {
		t.Fatalf("runSingleMode failed: %v", err)
	}

	if !releasedCalled || !releasedDispatchWaiting || releasedAtStage != "uploading" {
		t.Fatalf("expected releaseComputeSlot(true) at uploading stage before upload, got called=%v dispatch=%v stage=%q",
			releasedCalled, releasedDispatchWaiting, releasedAtStage)
	}

	uploadingCount := 0
	for _, s := range stageTransitions {
		if s == "uploading" {
			uploadingCount++
		}
	}
	if uploadingCount != 1 {
		t.Fatalf("expected exactly 1 uploading stage emission on first attempt, got %d (%v)", uploadingCount, stageTransitions)
	}
	wantDst := filepath.Join(tmpHome, "jasna-archive", "clip-LTX.zip")
	if st.Stage != "succeeded" || st.RemotePath != wantDst || !fileExists(wantDst) {
		t.Fatalf("expected succeeded upload to %q, got stage=%q remote=%q", wantDst, st.Stage, st.RemotePath)
	}
}

func TestIsTaskOccupyingComputeSlot(t *testing.T) {
	if isTaskOccupyingComputeSlot(TaskStatus{Stage: "uploading"}) {
		t.Fatalf("expected single uploading task not to occupy compute slot")
	}
	if isTaskOccupyingComputeSlot(TaskStatus{Stage: "retrying", LastStage: "uploading"}) {
		t.Fatalf("expected retrying+uploading task not to occupy compute slot")
	}
	if !isTaskOccupyingComputeSlot(TaskStatus{Stage: "processing"}) {
		t.Fatalf("expected processing task to occupy compute slot")
	}
	if !isTaskOccupyingComputeSlot(TaskStatus{Stage: "retrying", LastStage: "processing"}) {
		t.Fatalf("expected retrying+processing task to occupy compute slot")
	}
	midBatch := TaskStatus{
		InputSource:      "batch",
		Stage:            "uploading",
		CurrentItemIndex: 0,
		Items: []TaskItemStatus{
			{Index: 0, Stage: "uploading"},
			{Index: 1, Stage: "pending"},
		},
	}
	if !isTaskOccupyingComputeSlot(midBatch) {
		t.Fatalf("expected mid-batch task with pending items to still occupy compute slot")
	}
	lastBatch := TaskStatus{
		InputSource:      "batch",
		Stage:            "uploading",
		CurrentItemIndex: 1,
		Items: []TaskItemStatus{
			{Index: 0, Stage: "succeeded"},
			{Index: 1, Stage: "uploading"},
		},
	}
	if isTaskOccupyingComputeSlot(lastBatch) {
		t.Fatalf("expected final-item uploading batch task not to occupy compute slot")
	}
	dirPending := TaskStatus{
		InputSource: "dir",
		Stage:       "uploading",
		Items: []TaskItemStatus{
			{Index: 0, Stage: "uploading"},
			{Index: 1, Stage: "processing"},
		},
	}
	if !isTaskOccupyingComputeSlot(dirPending) {
		t.Fatalf("expected dir task with active inference item to occupy compute slot")
	}
	dirDone := TaskStatus{
		InputSource: "dir",
		Stage:       "uploading",
		Items: []TaskItemStatus{
			{Index: 0, Stage: "succeeded"},
			{Index: 1, Stage: "uploading"},
		},
	}
	if isTaskOccupyingComputeSlot(dirDone) {
		t.Fatalf("expected dir task with no remaining inference items not to occupy compute slot")
	}
}

func TestResolveDirOutputPatternAndBuildJasnaArgs(t *testing.T) {
	cases := []struct {
		pattern string
		outFmt  string
		want    string
	}{
		{"", "mp4", "{original}-LTX.mp4"},
		{"{original}-LTX", "mkv", "{original}-LTX.mkv"},
		{"{original}-LTX", "", "{original}-LTX.mp4"},
		{"{original}-LTX", "webm", "{original}-LTX.mp4"},
		{"custom", "mkv", "{original}-custom.mkv"},
		{"{original}.v2", "mkv", "{original}.v2.mkv"},
		{"{original}_fixed.mkv", "mp4", "{original}_fixed.mkv"},
	}
	for _, tc := range cases {
		if got := resolveDirOutputPattern(tc.pattern, tc.outFmt); got != tc.want {
			t.Fatalf("resolveDirOutputPattern(%q, %q) = %q, want %q", tc.pattern, tc.outFmt, got, tc.want)
		}
	}

	m := &TaskManifest{
		Mode:          "run",
		Model:         "ltx-undistilled",
		Codec:         "hevc",
		CQ:            20,
		OutputPattern: "{original}-LTX",
		OutputFormat:  "mkv",
		LTXOverlap:    17,
		LTXVAEEncoder: "auto",
		LTXVAEDecoder: "auto",
		LTXSeed:       20260923,
	}
	args := buildJasnaArgs(m, "jasna_dir1", "/mnt/in", "/mnt/out", "/tmp/work", "/tmp/export.ok", "/tmp/job", "/tmp/colab-worker", true)
	foundPat := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--output-pattern" {
			foundPat = args[i+1]
			break
		}
	}
	if foundPat != "{original}-LTX.mkv" {
		t.Fatalf("expected dir mode --output-pattern {original}-LTX.mkv, got %q (args=%v)", foundPat, args)
	}
}

func TestScanDirItemsUsesResolvedOutputPattern(t *testing.T) {
	tmp := t.TempDir()
	inDir := filepath.Join(tmp, "in")
	outDir := filepath.Join(tmp, "out")
	if err := os.MkdirAll(inDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inDir, "clip01.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	stPath := filepath.Join(tmp, "status.json")

	stMKV := &TaskStatus{}
	scanDirItems(stMKV, inDir, outDir, "{original}-LTX", "mkv", stPath)
	if len(stMKV.Items) != 1 || stMKV.Items[0].OutputPath != filepath.Join(outDir, "clip01-LTX.mkv") {
		t.Fatalf("expected mkv output path, got %+v", stMKV.Items)
	}

	stDefaultFmt := &TaskStatus{}
	scanDirItems(stDefaultFmt, inDir, outDir, "", "", stPath)
	if len(stDefaultFmt.Items) != 1 || stDefaultFmt.Items[0].OutputPath != filepath.Join(outDir, "clip01-LTX.mp4") {
		t.Fatalf("expected fallback mp4 output path, got %+v", stDefaultFmt.Items)
	}

	stExplicit := &TaskStatus{}
	scanDirItems(stExplicit, inDir, outDir, "{original}_fixed.mkv", "mp4", stPath)
	if len(stExplicit.Items) != 1 || stExplicit.Items[0].OutputPath != filepath.Join(outDir, "clip01_fixed.mkv") {
		t.Fatalf("expected explicit extension without doubling, got %+v", stExplicit.Items)
	}
}

func TestReconcileDeployStatusMarksDeadTmuxFailedAndRespectsGrace(t *testing.T) {
	prevBase := stateBase
	prevGrace := deployStartupGrace
	stateBase = t.TempDir()
	deployStartupGrace = 10 * time.Second
	t.Cleanup(func() {
		stateBase = prevBase
		deployStartupGrace = prevGrace
	})

	deployDir := filepath.Join(stateBase, "deploy")
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(deployDir, "status.json")
	logPath := filepath.Join(deployDir, "deploy.log")
	now := time.Now().UTC()

	// Within grace period -> stays deploying
	fresh := DeployStatus{
		Stage:        "deploying",
		Step:         "LTX 模型权重",
		CurrentStage: "weights",
		StartedAt:    now.Add(-2 * time.Second).Format(time.RFC3339),
		UpdatedAt:    now.Add(-2 * time.Second).Format(time.RFC3339),
		Stages: []DeployStageStep{
			{Key: "runtime", Label: "Jasna 运行时", Status: "done", Progress: 100},
			{Key: "rclone", Label: "远程上传组件 (rclone)", Status: "done", Progress: 100},
			{Key: "weights", Label: "LTX 模型权重", Status: "active", Progress: 15},
		},
	}
	if err := saveJSONAtomic(statusPath, fresh); err != nil {
		t.Fatal(err)
	}
	gotGrace, reconciledGrace := reconcileDeployStatus(statusPath, logPath, "", false, false, now)
	if reconciledGrace || gotGrace == nil || gotGrace.Stage != "deploying" {
		t.Fatalf("expected deploy within grace period to stay deploying, got reconciled=%v st=%+v", reconciledGrace, gotGrace)
	}

	// Past grace period with dead tmux -> reconciled to failed, preserving done stages
	stale := fresh
	stale.StartedAt = now.Add(-2 * time.Minute).Format(time.RFC3339)
	stale.UpdatedAt = now.Add(-30 * time.Second).Format(time.RFC3339)
	if err := saveJSONAtomic(statusPath, stale); err != nil {
		t.Fatal(err)
	}
	gotDead, reconciledDead := reconcileDeployStatus(statusPath, logPath, "", false, false, now)
	if !reconciledDead || gotDead == nil || gotDead.Stage != "failed" || gotDead.FailedStage != "weights" {
		t.Fatalf("expected stale dead deploy reconciled to failed(weights), got reconciled=%v st=%+v", reconciledDead, gotDead)
	}
	if len(gotDead.Stages) != 3 || gotDead.Stages[0].Status != "done" || gotDead.Stages[1].Status != "done" || gotDead.Stages[2].Status != "failed" || !gotDead.Stages[2].Retryable {
		t.Fatalf("expected runtime/rclone done and weights failed+retryable, got %+v", gotDead.Stages)
	}

	var persisted DeployStatus
	if err := loadJSON(statusPath, &persisted); err != nil || persisted.Stage != "failed" {
		t.Fatalf("expected failed status persisted to disk, err=%v st=%+v", err, persisted)
	}
	logRaw, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logRaw), "已自动将部署状态标记为失败") {
		t.Fatalf("expected reconciliation note appended to deploy.log, got %q", string(logRaw))
	}
}

func TestExecuteDeployPipelineCancelledPersistsFailedStatus(t *testing.T) {
	cancelRequested.Store(false)
	t.Cleanup(func() { cancelRequested.Store(false) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	m := &DeployManifest{JasnaRoot: t.TempDir(), Model: "ltx-undistilled"}
	initial := buildInitialDeployStages(m, m.JasnaRoot, nil)
	var lastSt DeployStatus
	err := executeDeployPipeline(ctx, m, m.JasnaRoot, initial, deployStageHooks{}, func(string) {}, func(st DeployStatus) {
		lastSt = st
	})
	if err == nil {
		t.Fatalf("expected cancelled error")
	}
	if lastSt.Stage != "failed" || lastSt.FailedStage != "runtime" || lastSt.Step != "部署已取消" {
		t.Fatalf("expected cancelled pipeline to emit failed status, got %+v", lastSt)
	}
}

func TestCancelDeployStateMarksFailedAndPreservesDoneStages(t *testing.T) {
	prevBase := stateBase
	stateBase = t.TempDir()
	t.Cleanup(func() { stateBase = prevBase })

	deployDir := filepath.Join(stateBase, "deploy")
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(deployDir, "status.json")
	inFlight := DeployStatus{
		Stage:        "deploying",
		Step:         "LTX 模型权重",
		CurrentStage: "weights",
		Stages: []DeployStageStep{
			{Key: "runtime", Label: "Jasna 运行时", Status: "done", Progress: 100},
			{Key: "rclone", Label: "远程上传组件 (rclone)", Status: "done", Progress: 100},
			{Key: "weights", Label: "LTX 模型权重", Status: "active", Progress: 35},
		},
	}
	if err := saveJSONAtomic(statusPath, inFlight); err != nil {
		t.Fatal(err)
	}

	st, err := cancelDeployState("", 3)
	if err != nil {
		t.Fatalf("cancelDeployState failed: %v", err)
	}
	if st.Stage != "failed" || st.FailedStage != "weights" || st.Step != "部署已手动终止" {
		t.Fatalf("unexpected cancelled deploy status: %+v", st)
	}
	if st.Stages[0].Status != "done" || st.Stages[2].Status != "failed" || !st.Stages[2].Retryable {
		t.Fatalf("expected runtime done and weights failed+retryable, got %+v", st.Stages)
	}
}

func TestWithStallWatchdogCancelsOnInactivity(t *testing.T) {
	ctx, touch, stalled, cleanup := withStallWatchdog(context.Background(), 80*time.Millisecond)
	defer cleanup()

	time.Sleep(45 * time.Millisecond)
	touch()
	time.Sleep(45 * time.Millisecond)
	if ctx.Err() != nil || stalled() {
		t.Fatalf("expected touch() to reset stall watchdog")
	}

	select {
	case <-ctx.Done():
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("expected stall watchdog to cancel after inactivity")
	}
	if !stalled() {
		t.Fatalf("expected stalled() == true after timeout")
	}
}

func TestWorkerDetectsLicenseLimitAndEnforcesFull15MinSleep(t *testing.T) {
	if !isWorkerJasnaLicenseLimitError("Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes.") {
		t.Fatalf("expected three devices message to match")
	}
	if !isWorkerJasnaLicenseLimitError("license is in use on 3 devices") {
		t.Fatalf("expected 3 devices message to match")
	}
	if isWorkerJasnaLicenseLimitError("CUDA out of memory") {
		t.Fatalf("unrelated CUDA OOM must not match license limit")
	}

	// summarizeWorkerErrTail prioritizes the license-limit line even if followed by generic exit lines.
	tail := []string{
		"Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes.",
		"exit status 1",
	}
	gotErr := summarizeWorkerErrTail(tail, errors.New("exit status 1"))
	if !isWorkerJasnaLicenseLimitError(gotErr) {
		t.Fatalf("expected summarizeWorkerErrTail to preserve license-limit line, got %q", gotErr)
	}

	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "status.json")
	if err := saveJSONAtomic(stPath, &TaskStatus{ID: "jasna_lim", Stage: "processing"}); err != nil {
		t.Fatal(err)
	}

	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	prevSleep := workerRetrySleepFn
	prevCooldown := workerJasnaCooldown
	defer func() {
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		workerRetrySleepFn = prevSleep
		workerJasnaCooldown = prevCooldown
	}()

	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }
	workerJasnaCooldown = 15 * time.Minute

	var sleepCalls []time.Duration
	workerRetrySleepFn = func(ctx context.Context, d time.Duration, _ func(time.Duration)) bool {
		sleepCalls = append(sleepCalls, d)
		return true
	}

	calls := 0
	workerRunJasnaFn = func(m *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		calls++
		if calls == 1 {
			// Even if launched 20m ago, hitting license limit mid-run MUST sleep full 15m!
			if onLaunch != nil {
				onLaunch(time.Now().Add(-20 * time.Minute))
			}
			line := "Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes."
			return []string{line, "exit status 1"}, line + "\nexit status 1", 1, errors.New("exit status 1")
		}
		return nil, "", 0, nil
	}

	var st TaskStatus
	_ = loadJSON(stPath, &st)
	var errSeen string
	setStage := func(stage string, rc int, errMsg, _, _ string) {
		if stage == "retrying" {
			errSeen = errMsg
		}
		_ = loadJSON(stPath, &st)
		st.Stage = stage
		st.Error = errMsg
		_ = saveJSONAtomic(stPath, st)
	}

	m := &TaskManifest{
		ID:        "jasna_lim",
		JasnaRoot: filepath.Join(tmp, "jasna"),
		Mode:      "run",
		Model:     "ltx-undistilled",
	}
	if _, rc, err := runJasnaWithInPlaceRetry(context.Background(), m, &st, stPath, m.ID, "/in.mp4", "/out.mkv", false, setStage, func(string) {}, nil); err != nil || rc != 0 {
		t.Fatalf("expected retry success, got rc=%d err=%v", rc, err)
	}
	if len(sleepCalls) != 1 || sleepCalls[0] != 15*time.Minute {
		t.Fatalf("expected full 15m sleep on runtime license limit even after >15m elapsed, got %v", sleepCalls)
	}
	if !strings.Contains(errSeen, "触发 Jasna 3 设备 / 15 分钟授权限制") {
		t.Fatalf("expected retrying error tagged with 15m license limit message, got %q", errSeen)
	}
}

func TestRunBatchModePipelinesUploadWithNextItemAndReleasesSlotBeforeFinalDrain(t *testing.T) {
	prevState := stateBase
	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	prevUpload := workerUploadOneFileFn
	defer func() {
		stateBase = prevState
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		workerUploadOneFileFn = prevUpload
		cancelRequested.Store(false)
	}()
	cancelRequested.Store(false)
	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }

	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "state")
	tid := "jasna_pipe1111"
	tdir := filepath.Join(stateBase, tid)
	archiveDir := filepath.Join(tmp, "archive")

	in1 := filepath.Join(tmp, "v1.mp4")
	in2 := filepath.Join(tmp, "v2.mp4")
	out1 := filepath.Join(tmp, "out", "v1-LTX.mp4")
	out2 := filepath.Join(tmp, "out", "v2-LTX.mp4")
	_ = os.WriteFile(in1, []byte("v1"), 0o600)
	_ = os.WriteFile(in2, []byte("v2"), 0o600)

	m := TaskManifest{
		ID:           tid,
		Mode:         "run",
		Model:        "ltx-undistilled",
		InputSource:  "batch",
		WorkDir:      filepath.Join(tmp, "work"),
		OutputDir:    filepath.Join(tmp, "out"),
		JasnaRoot:    filepath.Join(tmp, "jasna"),
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: archiveDir,
	}
	st := TaskStatus{
		ID:           tid,
		Mode:         "run",
		InputSource:  "batch",
		Stage:        "processing",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: archiveDir,
		TotalItems:   2,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: in1, OutputPath: out1, Stage: "pending"},
			{Index: 1, InputPath: in2, OutputPath: out2, Stage: "pending"},
		},
	}
	stPath := filepath.Join(tdir, "status.json")
	_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m)
	_ = saveJSONAtomic(stPath, st)

	upload1Started := make(chan struct{})
	upload2Started := make(chan struct{})
	unblockUpload1 := make(chan struct{})
	unblockUpload2 := make(chan struct{})
	var uploadCallCount atomic.Int32
	workerUploadOneFileFn = func(ctx context.Context, filePath, uploadMode, uploadSuffix, driveDest, jasnaRoot, chunkSize string, transfers int, stageInDir string, logFn func(string), onRenamed func(string)) (string, error) {
		n := uploadCallCount.Add(1)
		if n == 1 {
			close(upload1Started)
			<-unblockUpload1
		} else {
			if n == 2 {
				close(upload2Started)
			}
			<-unblockUpload2
		}
		return filepath.Join(driveDest, filepath.Base(filePath)), nil
	}

	item2StartedWhileUpload1Blocked := make(chan bool, 1)
	var runCount atomic.Int32
	workerRunJasnaFn = func(curM *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		n := runCount.Add(1)
		if n == 2 {
			select {
			case <-upload1Started:
				item2StartedWhileUpload1Blocked <- true
			case <-time.After(2 * time.Second):
				item2StartedWhileUpload1Blocked <- false
			}
		}
		if err := os.WriteFile(outputPath, []byte("video-"+filepath.Base(outputPath)), 0o600); err != nil {
			return nil, "", 1, err
		}
		return nil, "", 0, nil
	}

	var stMuTest sync.Mutex
	setStage := func(stage string, rc int, errMsg, rpath, outp string) {
		stMuTest.Lock()
		defer stMuTest.Unlock()
		_ = loadJSON(stPath, &st)
		syncStatusUploadFields(&st, &m)
		st.Stage = stage
		if stage != "retrying" {
			st.LastStage = stage
		}
		st.ExitCode = rc
		st.Error = errMsg
		if rpath != "" {
			st.RemotePath = rpath
		}
		_ = saveJSONAtomic(stPath, st)
	}

	slotReleasedCh := make(chan bool, 1)
	var releaseStatusOK atomic.Bool
	releaseSlot := func(dispatchWaiting bool) {
		var diskSt TaskStatus
		_ = loadJSON(stPath, &diskSt)
		if dispatchWaiting && diskSt.Stage == "uploading" && !isTaskOccupyingComputeSlot(diskSt) {
			releaseStatusOK.Store(true)
		}
		slotReleasedCh <- dispatchWaiting
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- runBatchMode(context.Background(), &m, &st, tdir, stPath, setStage, func(string) {}, nil, releaseSlot)
	}()

	select {
	case ok := <-item2StartedWhileUpload1Blocked:
		if !ok {
			t.Fatal("expected item 2 inference to start while item 1 upload was still running")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for item 2 inference")
	}

	select {
	case dw := <-slotReleasedCh:
		if !dw {
			t.Fatal("expected releaseComputeSlot(true) while uploads drain")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for releaseComputeSlot before upload drain")
	}

	if !releaseStatusOK.Load() {
		t.Fatal("expected status.json to report upload-only (non-compute-occupying) when slot was released")
	}

	// Slot was released while upload 1 was still blocked; now let upload 1 finish and verify upload 2 runs.
	close(unblockUpload1)
	select {
	case <-upload2Started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for item 2 upload to start")
	}
	close(unblockUpload2)

	if err := <-errCh; err != nil {
		t.Fatalf("runBatchMode failed: %v", err)
	}
	var finalSt TaskStatus
	if err := loadJSON(stPath, &finalSt); err != nil {
		t.Fatal(err)
	}
	if finalSt.Stage != "succeeded" || finalSt.CompletedItems != 2 || finalSt.FailedItems != 0 {
		t.Fatalf("expected final batch succeeded 2/2, got %+v", finalSt)
	}
}

func TestRunDirModePipelinesPostExportUploadAndReleasesSlotBeforeDrain(t *testing.T) {
	prevState := stateBase
	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	prevUpload := workerUploadOneFileFn
	defer func() {
		stateBase = prevState
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		workerUploadOneFileFn = prevUpload
		cancelRequested.Store(false)
	}()
	cancelRequested.Store(false)
	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }

	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "state")
	tid := "jasna_dirp1111"
	tdir := filepath.Join(stateBase, tid)
	inDir := filepath.Join(tmp, "in")
	outDir := filepath.Join(tmp, "out")
	archiveDir := filepath.Join(tmp, "archive")
	_ = os.MkdirAll(inDir, 0o755)
	_ = os.MkdirAll(outDir, 0o755)
	in1 := filepath.Join(inDir, "clip1.mp4")
	in2 := filepath.Join(inDir, "clip2.mp4")
	out1 := filepath.Join(outDir, "clip1-LTX.mp4")
	out2 := filepath.Join(outDir, "clip2-LTX.mp4")
	_ = os.WriteFile(in1, []byte("v1"), 0o600)
	_ = os.WriteFile(in2, []byte("v2"), 0o600)

	m := TaskManifest{
		ID:           tid,
		Mode:         "run",
		Model:        "ltx-undistilled",
		InputSource:  "dir",
		InputDir:     inDir,
		OutputDir:    outDir,
		OutputFormat: "mp4",
		WorkDir:      filepath.Join(tmp, "work"),
		JasnaRoot:    filepath.Join(tmp, "jasna"),
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: archiveDir,
	}
	st := TaskStatus{
		ID:           tid,
		Mode:         "run",
		InputSource:  "dir",
		InputDir:     inDir,
		OutputDir:    outDir,
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: archiveDir,
	}
	stPath := filepath.Join(tdir, "status.json")
	_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m)
	_ = saveJSONAtomic(stPath, st)

	upload1Started := make(chan struct{})
	unblockUploads := make(chan struct{})
	var uploadCount atomic.Int32
	workerUploadOneFileFn = func(ctx context.Context, filePath, uploadMode, uploadSuffix, driveDest, jasnaRoot, chunkSize string, transfers int, stageInDir string, logFn func(string), onRenamed func(string)) (string, error) {
		n := uploadCount.Add(1)
		if n == 1 {
			close(upload1Started)
		}
		<-unblockUploads
		return filepath.Join(driveDest, filepath.Base(filePath)), nil
	}

	exported2WhileUpload1Blocked := make(chan bool, 1)
	dirExportsPath := filepath.Join(tdir, "dir_exports.tsv")
	workerRunJasnaFn = func(curM *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		if err := os.WriteFile(out1, []byte("out1"), 0o600); err != nil {
			return nil, "", 1, err
		}
		if err := cmdPostExportHook([]string{
			"--task-id", tid,
			"--dir-exports", dirExportsPath,
			"--async-upload",
			"--input", in1,
			"--output", out1,
		}); err != nil {
			return nil, "", 1, err
		}
		select {
		case <-upload1Started:
			exported2WhileUpload1Blocked <- true
		case <-time.After(2 * time.Second):
			exported2WhileUpload1Blocked <- false
		}
		if err := os.WriteFile(out2, []byte("out2"), 0o600); err != nil {
			return nil, "", 1, err
		}
		if err := cmdPostExportHook([]string{
			"--task-id", tid,
			"--dir-exports", dirExportsPath,
			"--async-upload",
			"--input", in2,
			"--output", out2,
		}); err != nil {
			return nil, "", 1, err
		}
		return nil, "", 0, nil
	}

	var stMuTest sync.Mutex
	setStage := func(stage string, rc int, errMsg, rpath, outp string) {
		stMuTest.Lock()
		defer stMuTest.Unlock()
		_ = loadJSON(stPath, &st)
		syncStatusUploadFields(&st, &m)
		st.Stage = stage
		if stage != "retrying" {
			st.LastStage = stage
		}
		st.ExitCode = rc
		st.Error = errMsg
		if rpath != "" {
			st.RemotePath = rpath
		}
		_ = saveJSONAtomic(stPath, st)
	}

	slotReleasedCh := make(chan bool, 1)
	var releaseStatusOK atomic.Bool
	releaseSlot := func(dispatchWaiting bool) {
		var diskSt TaskStatus
		_ = loadJSON(stPath, &diskSt)
		if dispatchWaiting && diskSt.Stage == "uploading" && !isTaskOccupyingComputeSlot(diskSt) {
			releaseStatusOK.Store(true)
		}
		slotReleasedCh <- dispatchWaiting
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- runDirMode(context.Background(), &m, &st, tdir, stPath, setStage, func(string) {}, nil, releaseSlot)
	}()

	select {
	case ok := <-exported2WhileUpload1Blocked:
		if !ok {
			t.Fatal("expected dir mode video 2 to continue while video 1 upload ran in background")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for dir export pipeline")
	}

	select {
	case dw := <-slotReleasedCh:
		if !dw {
			t.Fatal("expected releaseComputeSlot(true) before dir uploads drained")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for releaseComputeSlot in dir mode")
	}

	if !releaseStatusOK.Load() {
		t.Fatal("expected status.json to be upload-only when dir compute slot released")
	}

	close(unblockUploads)
	if err := <-errCh; err != nil {
		t.Fatalf("runDirMode failed: %v", err)
	}

	var finalSt TaskStatus
	if err := loadJSON(stPath, &finalSt); err != nil {
		t.Fatal(err)
	}
	if finalSt.Stage != "succeeded" || finalSt.CompletedItems != 2 || finalSt.FailedItems != 0 {
		t.Fatalf("expected dir mode succeeded 2/2, got %+v", finalSt)
	}
	for _, it := range finalSt.Items {
		if it.RemotePath == "" {
			t.Fatalf("expected remote path populated for dir item %+v", it)
		}
	}
}

func TestRunSingleModeCleansStagedInputBeforeUploadStarts(t *testing.T) {
	prevState := stateBase
	prevEnsure := workerEnsureWeightsFn
	prevRun := workerRunJasnaFn
	prevUpload := workerUploadOneFileFn
	prevProbe := videoProbeFn
	defer func() {
		stateBase = prevState
		workerEnsureWeightsFn = prevEnsure
		workerRunJasnaFn = prevRun
		workerUploadOneFileFn = prevUpload
		videoProbeFn = prevProbe
		cancelRequested.Store(false)
	}()
	cancelRequested.Store(false)
	workerEnsureWeightsFn = func(ctx context.Context, m *TaskManifest, logBoth func(string)) error { return nil }
	videoProbeFn = func(p string) bool { return fileExists(p) }

	tmp := t.TempDir()
	stateBase = filepath.Join(tmp, "state")
	tid := "jasna_singlestage"
	tdir := filepath.Join(stateBase, tid)
	stageDir := filepath.Join(tmp, "work-root", ".jasna-stage")
	outFile := filepath.Join(tmp, "out", "clip-LTX.mp4")
	archiveDir := filepath.Join(tmp, "archive")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-video-bytes"))
	}))
	defer srv.Close()

	m := TaskManifest{
		ID:                 tid,
		Mode:               "run",
		Model:              "ltx-undistilled",
		InputSource:        "url",
		InputURL:           srv.URL + "/clip.mp4",
		InputFileName:      "clip.mp4",
		StageDir:           stageDir,
		OutputPath:         outFile,
		WorkDir:            filepath.Join(tmp, "work-root", tid, ".jasna-work"),
		JasnaRoot:          filepath.Join(tmp, "jasna"),
		AutoUpload:         true,
		UploadMode:         "local_dir",
		LocalCopyDir:       archiveDir,
		CleanupStagedInput: true,
	}
	st := TaskStatus{
		ID:         tid,
		Mode:       "run",
		OutputPath: outFile,
	}
	stPath := filepath.Join(tdir, "status.json")
	_ = saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m)
	_ = saveJSONAtomic(stPath, st)

	var stagedPath string
	workerRunJasnaFn = func(curM *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logRaw func(string, byte), onLaunch func(time.Time)) ([]string, string, int, error) {
		stagedPath = inputPath
		if !fileExists(stagedPath) {
			return nil, "", 1, errors.New("staged input missing during jasna")
		}
		if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
			return nil, "", 1, err
		}
		if err := os.WriteFile(outputPath, []byte("encoded-video"), 0o600); err != nil {
			return nil, "", 1, err
		}
		return nil, "", 0, nil
	}

	stagedExistsDuringUpload := true
	workerUploadOneFileFn = func(ctx context.Context, filePath, uploadMode, uploadSuffix, driveDest, jasnaRoot, chunkSize string, transfers int, stageInDir string, logFn func(string), onRenamed func(string)) (string, error) {
		stagedExistsDuringUpload = fileExists(stagedPath)
		return filepath.Join(driveDest, filepath.Base(filePath)), nil
	}

	setStage := func(stage string, rc int, errMsg, rpath, outp string) {
		_ = loadJSON(stPath, &st)
		st.Stage = stage
		if stage != "retrying" {
			st.LastStage = stage
		}
		st.ExitCode = rc
		st.Error = errMsg
		if rpath != "" {
			st.RemotePath = rpath
		}
		_ = saveJSONAtomic(stPath, st)
	}

	if err := runSingleMode(context.Background(), &m, &st, tdir, stPath, setStage, func(string) {}, nil, nil); err != nil {
		t.Fatalf("runSingleMode failed: %v", err)
	}
	if stagedPath == "" {
		t.Fatal("expected stagedPath to be recorded")
	}
	if stagedExistsDuringUpload {
		t.Fatalf("expected staged input %q to be cleaned up before upload started", stagedPath)
	}
}

func TestRunUploadWithRetryPreservesLastStageUploading(t *testing.T) {
	prevSleep := workerRetrySleepFn
	defer func() {
		workerRetrySleepFn = prevSleep
		cancelRequested.Store(false)
	}()
	cancelRequested.Store(false)

	tmp := t.TempDir()
	stPath := filepath.Join(tmp, "status.json")
	st := TaskStatus{
		ID:        "jasna_upretry",
		Stage:     "uploading",
		LastStage: "uploading",
	}
	_ = saveJSONAtomic(stPath, st)

	var seenStage, seenLastStage string
	var seenUploadOnly bool
	workerRetrySleepFn = func(ctx context.Context, d time.Duration, onTick func(rem time.Duration)) bool {
		if onTick != nil {
			onTick(d)
		}
		var diskSt TaskStatus
		_ = loadJSON(stPath, &diskSt)
		seenStage = diskSt.Stage
		seenLastStage = diskSt.LastStage
		seenUploadOnly = isTaskUploadOnly(diskSt)
		return true
	}

	attempts := 0
	rpath, err := runUploadWithRetry(context.Background(), &st, stPath, "", nil, func() (string, error) {
		attempts++
		if attempts == 1 {
			return "", errors.New("temporary network error")
		}
		return "gdrive:out/clip.mp4", nil
	})
	if err != nil || rpath != "gdrive:out/clip.mp4" {
		t.Fatalf("expected retry upload success, got rpath=%q err=%v", rpath, err)
	}
	if seenStage != "retrying" || seenLastStage != "uploading" || !seenUploadOnly {
		t.Fatalf("expected retrying+uploading to remain upload-only, got stage=%q last=%q uploadOnly=%v", seenStage, seenLastStage, seenUploadOnly)
	}
}
