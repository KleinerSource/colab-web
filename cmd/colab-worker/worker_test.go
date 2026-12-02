package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestPatchLegacyRunScript(t *testing.T) {
	tmp := t.TempDir()
	runSh := filepath.Join(tmp, "run_task.sh")
	legacy := `#!/usr/bin/env bash
set -Eeuo pipefail
: > "$LOG_FILE"
set_stage "downloading" 0 "" ""
'/content/jasna-colab/download.sh' 'https://example.com/a.mp4' -o '/content/jasna-jobs/t1/input.mp4' 2>&1 | tee -a "$LOG_FILE"
`
	if err := os.WriteFile(runSh, []byte(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	patchLegacyRunScript(runSh, "/content/jasna-jobs/t1/input.mp4")
	patchedBytes, err := os.ReadFile(runSh)
	if err != nil {
		t.Fatal(err)
	}
	patched := string(patchedBytes)
	if strings.Contains(patched, `: > "$LOG_FILE"`) {
		t.Fatalf("expected : > $LOG_FILE to be replaced")
	}
	if !strings.Contains(patched, `touch "$LOG_FILE"`) || !strings.Contains(patched, "# [colab-web-resume-skip-download]") {
		t.Fatalf("expected patched script to preserve log and wrap download.sh:\n%s", patched)
	}
	// Idempotent second call
	patchLegacyRunScript(runSh, "/content/jasna-jobs/t1/input.mp4")
	patched2, _ := os.ReadFile(runSh)
	if string(patched2) != patched {
		t.Fatalf("expected patchLegacyRunScript to be idempotent")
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

func TestIsWorkerTaskDirDistinguishesLegacyBatch(t *testing.T) {
	tmp := t.TempDir()

	// Legacy batch dir: old manifest.json (no runner/input_source) + run_task.sh
	legacyBatchDir := filepath.Join(tmp, "jasna_1111aaaa")
	_ = os.MkdirAll(legacyBatchDir, 0o700)
	_ = os.WriteFile(filepath.Join(legacyBatchDir, "manifest.json"), []byte(`{"mode":"run","model":"ltx","script_dir":"/content/jasna-colab"}`), 0o600)
	_ = os.WriteFile(filepath.Join(legacyBatchDir, "run_task.sh"), []byte("#!/usr/bin/env bash\nexec python3 run_batch_queue.py\n"), 0o700)
	if isWorkerTaskDir(legacyBatchDir) {
		t.Fatalf("expected legacy batch task dir with run_task.sh to NOT be treated as worker task dir")
	}
	if !hasTaskRunner(legacyBatchDir) {
		t.Fatalf("expected legacy batch task dir to have runnable task entry via run_task.sh")
	}

	// Explicit worker task dir (even if backup/leftover files exist)
	workerNewDir := filepath.Join(tmp, "jasna_2222bbbb")
	_ = os.MkdirAll(workerNewDir, 0o700)
	_ = saveJSONAtomic(filepath.Join(workerNewDir, "manifest.json"), TaskManifest{Runner: "colab-worker", ID: "jasna_2222bbbb", InputSource: "batch"})
	if !isWorkerTaskDir(workerNewDir) {
		t.Fatalf("expected explicit colab-worker manifest to be treated as worker task dir")
	}

	// v1.0.0 worker task dir (input_source set, no run_task.sh)
	workerV1Dir := filepath.Join(tmp, "jasna_3333cccc")
	_ = os.MkdirAll(workerV1Dir, 0o700)
	_ = saveJSONAtomic(filepath.Join(workerV1Dir, "manifest.json"), TaskManifest{ID: "jasna_3333cccc", InputSource: "remote"})
	if !isWorkerTaskDir(workerV1Dir) {
		t.Fatalf("expected v1.0.0 worker manifest without run_task.sh to be treated as worker task dir")
	}
}

func TestSpecSignatureMatchesJasnaSh(t *testing.T) {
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

	primary, compat := computeSpecSignatures(m, inFile, outFile, curTarget, false)
	if primary == "" || compat == "" {
		t.Fatalf("expected non-empty primary and compat signatures")
	}
	// Primary signature matches bash `printf '%s\0' ...` with trailing NUL byte, so it differs from v1 compat (no trailing NUL).
	if primary == compat {
		t.Fatalf("expected primary (trailing NUL) and v1 compat signature to differ")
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

func TestLegacyQueueBridgeAndUpgradeWorker(t *testing.T) {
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

	// Legacy queue_dispatch.py exists -> should be atomically replaced with bridge shim
	qPath := filepath.Join(stateBase, "queue_dispatch.py")
	_ = os.WriteFile(qPath, []byte("#!/usr/bin/env python3\nprint('legacy')\n"), 0o700)

	// Idle legacy batch task
	batchDir := filepath.Join(stateBase, "jasna_batch01")
	_ = os.MkdirAll(batchDir, 0o700)
	_ = os.WriteFile(filepath.Join(batchDir, "manifest.json"), []byte(`{"mode":"run","model":"ltx-4step","codec":"hevc","cq":20,"script_dir":"/content/jasna-colab"}`), 0o600)
	_ = os.WriteFile(filepath.Join(batchDir, "run_batch_queue.py"), []byte("#!/usr/bin/env python3\n"), 0o700)
	_ = os.WriteFile(filepath.Join(batchDir, "run_task.sh"), []byte("#!/usr/bin/env bash\nexec python3 run_batch_queue.py\n"), 0o700)
	_ = saveJSONAtomic(filepath.Join(batchDir, "status.json"), TaskStatus{
		ID:          "jasna_batch01",
		Session:     "g4",
		Stage:       "waiting",
		InputSource: "batch",
		InputPaths:  []string{"/content/a.mp4", "/content/b.mp4"},
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/a.mp4", Stage: "succeeded"},
			{Index: 1, InputPath: "/content/b.mp4", Stage: "pending"},
		},
	})

	// Idle legacy remote task -> patched safely, run_task.sh kept
	remoteDir := filepath.Join(stateBase, "jasna_rem0001")
	_ = os.MkdirAll(remoteDir, 0o700)
	_ = os.WriteFile(filepath.Join(remoteDir, "run_task.sh"), []byte("#!/usr/bin/env bash\n: > \"$LOG_FILE\"\n/content/jasna-colab/jasna.sh run /content/c.mp4\n"), 0o700)
	_ = saveJSONAtomic(filepath.Join(remoteDir, "status.json"), TaskStatus{
		ID:        "jasna_rem0001",
		Session:   "g4",
		Stage:     "failed",
		InputPath: "/content/c.mp4",
	})

	if err := cmdUpgradeWorker([]string{"--jasna-root", filepath.Join(tmp, "jasna-root"), "--worker-sha", "abc123"}); err != nil {
		t.Fatalf("cmdUpgradeWorker failed: %v", err)
	}

	// Bridge updated + idempotent
	bridgeRaw, err := os.ReadFile(qPath)
	if err != nil || !strings.Contains(string(bridgeRaw), legacyQueueBridgeMarker) {
		t.Fatalf("expected queue_dispatch.py to be bridged, err=%v", err)
	}
	if ensureLegacyQueueDispatchBridgeLocked() {
		t.Fatalf("expected second ensureLegacyQueueDispatchBridgeLocked call to be idempotent false")
	}

	// Legacy batch migrated cleanly to worker while keeping status.json
	var migratedManifest TaskManifest
	if err := loadJSON(filepath.Join(batchDir, "manifest.json"), &migratedManifest); err != nil {
		t.Fatalf("failed loading migrated manifest: %v", err)
	}
	if migratedManifest.Runner != "colab-worker" || len(migratedManifest.InputPaths) != 2 {
		t.Fatalf("unexpected migrated manifest: %+v", migratedManifest)
	}
	if fileExists(filepath.Join(batchDir, "run_task.sh")) || !fileExists(filepath.Join(batchDir, "run_task.sh.legacy.bak")) {
		t.Fatalf("expected batch run_task.sh backed up to run_task.sh.legacy.bak")
	}
	if !isWorkerTaskDir(batchDir) {
		t.Fatalf("expected migrated batch dir to now be worker task dir")
	}

	// Legacy remote run_task.sh preserved and log-truncation patched
	remRaw, _ := os.ReadFile(filepath.Join(remoteDir, "run_task.sh"))
	if strings.Contains(string(remRaw), ": > \"$LOG_FILE\"") || !strings.Contains(string(remRaw), "touch \"$LOG_FILE\"") {
		t.Fatalf("expected legacy remote run_task.sh log truncation patched, got:\n%s", string(remRaw))
	}

	// worker_meta.json written
	if !fileExists(filepath.Join(stateBase, "worker_meta.json")) {
		t.Fatalf("expected worker_meta.json written")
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
	if !isTaskCmdline("/root/.colab-web-jasna/colab-worker task-run --task-id jasna_123") {
		t.Fatalf("expected colab-worker task-run to match isTaskCmdline")
	}
	if !isTaskCmdline("/tmp/colab-web-jasna/colab-worker download-run --batch-id dl_03769108") {
		t.Fatalf("expected colab-worker download-run to match isTaskCmdline")
	}
	if isTaskCmdline("tmux new-session -d -s cw_dl_03769108 -x 120 -y 34 /tmp/colab-web-jasna/colab-worker download-run --batch-id dl_03769108") {
		t.Fatalf("expected tmux server daemon historical argv NOT to match isTaskCmdline")
	}
	if isTaskCmdline("tail -f /var/log/syslog") || isTaskCmdline("-bash") {
		t.Fatalf("expected non-task shell/utility command not to match isTaskCmdline")
	}
	if !isTaskCmdline("/root/jasna-pipeline/current/jasna --input /a.mp4 --output /b.mkv") {
		t.Fatalf("expected jasna --input/--output to match isTaskCmdline")
	}
	if isTaskCmdline("/root/jasna-pipeline/current/jasna --activation-status") || isTaskCmdline("/root/jasna-pipeline/current/jasna --version") {
		t.Fatalf("expected read-only jasna probe commands NOT to match isTaskCmdline")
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
		307: {PID: 307, PPID: 1, State: 'S', Parts: []string{"grep", "jasna.sh", "foo.txt"}},
		308: {PID: 308, PPID: 1, State: 'S', Parts: []string{"python3", "-c", "subprocess.run(['/root/jasna-pipeline/current/jasna', '--version'])"}},
		309: {PID: 309, PPID: 1, State: 'S', Parts: []string{"tmux", "new-session", "-d", "/tmp/colab-web-jasna/colab-worker", "task-run"}},
		// Read-only jasna.sh status -> must be ignored
		310: {PID: 310, PPID: 1, State: 'S', Parts: []string{"bash", "/content/jasna-colab/jasna.sh", "status"}},
		// Real active processes -> MUST be detected
		401: {PID: 401, PPID: 1, State: 'R', Parts: []string{"/root/jasna-pipeline/current/jasna", "--input", "/content/a.mp4", "--output", "/content/b.mkv"}},
		402: {PID: 402, PPID: 1, State: 'S', Parts: []string{"env", "XDG_CONFIG_HOME=/x", "./jasna", "--input", "/a.mp4"}},
		403: {PID: 403, PPID: 1, State: 'S', Parts: []string{"/root/jasna-pipeline/current/jasna", "--online"}},
		404: {PID: 404, PPID: 1, State: 'S', Parts: []string{"bash", "/content/jasna-colab/jasna.sh", "run", "/content/a.mp4"}},
		405: {PID: 405, PPID: 1, State: 'S', Parts: []string{"/tmp/colab-web-jasna/colab-worker", "task-run", "--task-id", "jasna_1"}},
		406: {PID: 406, PPID: 1, State: 'S', Parts: []string{"/tmp/colab-web-jasna/colab-worker", "download-run", "--batch-id", "dl_1"}},
		407: {PID: 407, PPID: 1, State: 'S', Parts: []string{"python3", "/tmp/run_batch_queue.py"}},
	}

	got := detectRunningJasnaFromSnapshots(procs, 200, 100)
	want := []string{
		"pid:401(jasna)",
		"pid:402(jasna)",
		"pid:403(jasna)",
		"pid:404(jasna.sh)",
		"pid:405(colab-worker:task-run)",
		"pid:406(colab-worker:download-run)",
		"pid:407(run_batch_queue.py)",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("detectRunningJasnaFromSnapshots = %v, want %v", got, want)
	}
}
