package jasna

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/config"
)

type spyRunner struct {
	calls [][]string
}

func (s *spyRunner) BuildCommandArgs(args ...string) []string { return args }

func (s *spyRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	s.calls = append(s.calls, append([]string(nil), args...))
	return colab.RunResult{}, nil
}

func (s *spyRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return s.Run(ctx, opts, args...)
}

func TestEmbeddedAssetsNoCRLF(t *testing.T) {
	for _, name := range AssetNames {
		txt, err := ReadAsset(name)
		if err != nil {
			t.Fatalf("failed reading embedded asset %s: %v", name, err)
		}
		if len(txt) == 0 {
			t.Fatalf("embedded asset %s is empty", name)
		}
		if strings.Contains(txt, "\r") {
			t.Fatalf("embedded asset %s still contains CR bytes", name)
		}
	}
}

func TestValidateSubmitRequest(t *testing.T) {
	valid := SubmitTaskRequest{
		Mode:         "run",
		InputSource:  "url",
		VideoURL:     "https://example.com/demo.mp4",
		OutputFormat: "MKV",
		Model:        "ltx-undistilled",
		CQ:           20,
		LTXOverlap:   17,
		Upscale:      "none",
	}
	if err := ValidateSubmitRequest(&valid); err != nil {
		t.Fatalf("expected valid request to pass, got %v", err)
	}
	if valid.OutputFormat != "mkv" {
		t.Fatalf("expected normalized output format mkv, got %q", valid.OutputFormat)
	}

	invalidCases := []struct {
		name string
		req  SubmitTaskRequest
	}{
		{"bad url", SubmitTaskRequest{Mode: "run", InputSource: "url", VideoURL: "ftp://example.com/a.mp4", Model: "ltx"}},
		{"bad model", SubmitTaskRequest{Mode: "run", InputSource: "url", VideoURL: "https://a.b/c.mp4", Model: "rm -rf"}},
		{"trial basicvsrpp", SubmitTaskRequest{Mode: "trial", InputSource: "url", VideoURL: "https://a.b/c.mp4", Model: "basicvsrpp"}},
		{"bad overlap", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", LTXOverlap: 99}},
		{"bad output ext", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", OutputPath: "/content/out.exe"}},
		{"bad output format", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", OutputFormat: "avi"}},
		{"bad rclone remote", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", UploadMode: "rclone", DriveDest: "gdrive:out;rm -rf /"}},
	}
	for _, tc := range invalidCases {
		if err := ValidateSubmitRequest(&tc.req); err == nil {
			t.Fatalf("case %s: expected validation error, got nil", tc.name)
		}
	}
}

func TestDeriveVideoNames(t *testing.T) {
	cases := []struct {
		name       string
		source     string
		videoURL   string
		inputPath  string
		wantFile   string
		wantStem   string
	}{
		{"remote simple", "remote", "", "/content/ap-514cd2.mp4", "ap-514cd2.mp4", "ap-514cd2"},
		{"url with query", "url", "https://cdn.example.com/v/ap-514cd2.mp4?token=123", "", "ap-514cd2.mp4", "ap-514cd2"},
		{"multi dot filename", "remote", "", "/content/drive/MyDrive/my.clip.v2.mkv", "my.clip.v2.mkv", "my.clip.v2"},
		{"url no ext", "url", "https://example.com/download", "", "download.mp4", "download"},
		{"root path fallback", "url", "https://example.com/", "", "video.mp4", "video"},
		{"empty fallback", "remote", "", "", "video.mp4", "video"},
	}
	for _, tc := range cases {
		gotFile, gotStem := DeriveVideoNames(tc.source, tc.videoURL, tc.inputPath)
		if gotFile != tc.wantFile || gotStem != tc.wantStem {
			t.Fatalf("%s: DeriveVideoNames = (%q, %q), want (%q, %q)", tc.name, gotFile, gotStem, tc.wantFile, tc.wantStem)
		}
	}
}

func TestParseProgressFromLog(t *testing.T) {
	// 1. tqdm/jasna carriage return progress + frame counter (first processing sub-stage 0..15)
	raw := "loading...\n  12%|██        | 240/2000 [00:30<03:40]\r  68%|██████▊   | 1360/2000 [05:10<02:26, 4.38it/s]\n"
	pct, detail, needsConfirm, _ := ParseProgressFromLog("processing", raw)
	if pct != 10.2 || !strings.Contains(detail, "子阶段 1/3") || !strings.Contains(detail, "1360/2000") || needsConfirm {
		t.Fatalf("unexpected tqdm parse: pct=%v detail=%q needsConfirm=%v", pct, detail, needsConfirm)
	}

	// 2. rclone transfer progress
	rcloneRaw := "Transferred:   2.5 GiB / 3.0 GiB, 83%, 42.1 MiB/s, ETA 12s\n"
	pct, detail, _, _ = ParseProgressFromLog("uploading", rcloneRaw)
	if pct != 83 || !strings.Contains(detail, "42.1 MiB/s") || !strings.Contains(detail, "12s") {
		t.Fatalf("unexpected rclone parse: pct=%v detail=%q", pct, detail)
	}

	// 3. interactive prompt detection
	promptRaw := "[colab] First run for ltx-undistilled weights.\nDownload model weights (~18 GB)? [y/N]:"
	_, _, needsConfirm, prompt := ParseProgressFromLog("processing", promptRaw)
	if !needsConfirm || !strings.Contains(prompt, "[y/N]") {
		t.Fatalf("expected interactive prompt detection, got needsConfirm=%v prompt=%q", needsConfirm, prompt)
	}

	// 4. curl 12-column progress table (known total size)
	curlKnown := "  % Total    % Received % Xferd  Average Speed   Time    Time     Time  Current\r" +
		" 42  1024M   42  430M    0     0  45.2M      0  0:00:22  0:00:09  0:00:13 48.1M\n"
	pct, detail, _, _ = ParseProgressFromLog("downloading", curlKnown)
	if pct != 42 || !strings.Contains(detail, "430M / 1024M") || !strings.Contains(detail, "48.1M/s") || !strings.Contains(detail, "0:00:13") {
		t.Fatalf("unexpected curl known parse: pct=%v detail=%q", pct, detail)
	}

	// 5. curl 12-column progress table (unknown total size)
	curlUnknown := "  0     0    0  128M    0     0  12.4M      0 --:--:--  0:00:10 --:--:-- 14.0M\n"
	pct, detail, _, _ = ParseProgressFromLog("downloading", curlUnknown)
	if pct != 0 || !strings.Contains(detail, "128M") || !strings.Contains(detail, "14.0M/s") {
		t.Fatalf("unexpected curl unknown parse: pct=%v detail=%q", pct, detail)
	}

	// 6. rclone --stats-one-line NOTICE format
	rcloneOneLine := "2026/12/01 09:20:01 NOTICE: 1.250 GiB / 3.000 GiB, 42%, 45.200 MiB/s, ETA 39s\n"
	pct, detail, _, _ = ParseProgressFromLog("uploading", rcloneOneLine)
	if pct != 42 || !strings.Contains(detail, "1.250 GiB / 3.000 GiB") || !strings.Contains(detail, "45.200 MiB/s") || !strings.Contains(detail, "39s") {
		t.Fatalf("unexpected rclone one-line parse: pct=%v detail=%q", pct, detail)
	}

	// 7. [DRIVE_COPY] mount copy progress
	driveCopy := "[DRIVE_COPY] 67.5% | 1350.0 MB / 2000.0 MB | 85.4 MB/s | ETA 8s\n"
	pct, detail, _, _ = ParseProgressFromLog("uploading", driveCopy)
	if pct != 67.5 || !strings.Contains(detail, "1350.0 MB / 2000.0 MB") || !strings.Contains(detail, "85.4 MB/s") {
		t.Fatalf("unexpected drive copy parse: pct=%v detail=%q", pct, detail)
	}

	// 8. ffmpeg encoding stats & wget bar
	ffmpegRaw := "frame=  420 fps= 18.5 q=-0.0 size=  12345kB time=00:00:17.50 bitrate=5780.1kbits/s speed=0.77x\n"
	pct, detail, _, _ = ParseProgressFromLog("processing", ffmpegRaw)
	if pct != 85 || !strings.Contains(detail, "编码导出") || !strings.Contains(detail, "frame 420") || !strings.Contains(detail, "18.5 fps") || !strings.Contains(detail, "0.77x") {
		t.Fatalf("unexpected ffmpeg parse: pct=%v detail=%q", pct, detail)
	}
	wgetRaw := " 35% [=======>       ] 254,123,008  42.1MB/s    eta 45s\n"
	pct, detail, _, _ = ParseProgressFromLog("deploying", wgetRaw)
	if pct != 35 || !strings.Contains(detail, "42.1MB/s") || !strings.Contains(detail, "45s") {
		t.Fatalf("unexpected wget parse: pct=%v detail=%q", pct, detail)
	}

	// 9. stage isolation prevents stale 100% download percentage from leaking into processing stage
	isolatedLog := "=== [COLAB_STAGE:downloading] ===\n100  500M  100  500M    0     0  50.0M      0  0:00:10  0:00:10 --:--:-- 50.0M\n" +
		"=== [COLAB_STAGE:processing] ===\nInitializing LTX pipeline...\n"
	pct, detail, _, _ = ParseProgressFromLog("processing", isolatedLog)
	if pct != 0 || !strings.Contains(detail, "初始化推理") {
		t.Fatalf("expected processing stage to stay isolated from 100%% download log, got pct=%v detail=%q", pct, detail)
	}
}

func TestParseProcessingMultiStageProgress(t *testing.T) {
	// 1. Sub-stage 1 at 100% should stop at weight end (15%), NOT 100%.
	stage1Done := "Detecting: 100%|██████████| 200/200 [00:12<00:00]\n"
	pct, detail, _, _ := ParseTaskProgressFromLog("processing", "run", "none", stage1Done)
	if pct != 15 || !strings.Contains(detail, "子阶段 1/3") || !strings.Contains(detail, "准备进入下一阶段") {
		t.Fatalf("expected stage 1 done -> 15%%, got pct=%v detail=%q", pct, detail)
	}

	// 2. Stage 2 starting at 5% after Stage 1 100% should advance smoothly to 18.5% without resetting to 0%.
	stage2Start := stage1Done + "  5%|▌         | 10/200 [00:10<03:10]\n"
	pct, detail, _, _ = ParseTaskProgressFromLog("processing", "run", "none", stage2Start)
	if pct != 18.5 || !strings.Contains(detail, "子阶段 2/3") || !strings.Contains(detail, "5%") {
		t.Fatalf("expected stage 2 5%% -> 18.5%%, got pct=%v detail=%q", pct, detail)
	}

	// 3. Stage 2 100% -> Stage 3 Exporting 50% -> 92%.
	stage3Half := stage2Start + "Restoring: 100%|██████████| 200/200\nExporting: 50%|█████     | 100/200\n"
	pct, detail, _, _ = ParseTaskProgressFromLog("processing", "run", "none", stage3Half)
	if pct != 92 || !strings.Contains(detail, "子阶段 3/3") || !strings.Contains(detail, "编码导出") {
		t.Fatalf("expected stage 3 50%% -> 92%%, got pct=%v detail=%q", pct, detail)
	}

	// 4. Upscale enabled (4 phases) & max cap <= 99% while still in processing.
	upscaleFull := "Detecting: 100%|██| 100/100\nRestoring: 100%|██| 100/100\nUpscaling: 100%|██| 100/100\nExporting: 100%|██| 100/100\n"
	pct, _, _, _ = ParseTaskProgressFromLog("processing", "run", "span", upscaleFull)
	if pct != 99 {
		t.Fatalf("expected processing stage max cap 99%% even when all bars reach 100%%, got %v", pct)
	}

	// 5. Trial mode (2 phases: 0..20, 20..99).
	trialMid := "Detecting: 100%|██| 50/50\nRestoring: 50%|█████| 25/50\n"
	pct, detail, _, _ = ParseTaskProgressFromLog("processing", "trial", "none", trialMid)
	if pct != 59.5 || !strings.Contains(detail, "子阶段 2/2") {
		t.Fatalf("expected trial stage 2 50%% -> 59.5%%, got pct=%v detail=%q", pct, detail)
	}

	// 6. Explicit Stage N/M marker.
	explicitLog := "Stage 2/4: Restoring windows\n  50%|█████     | 20/40\n"
	pct, detail, _, _ = ParseTaskProgressFromLog("processing", "run", "none", explicitLog)
	if pct != 37.1 || !strings.Contains(detail, "子阶段 2/4") || !strings.Contains(detail, "AI 推理修复") {
		t.Fatalf("expected explicit Stage 2/4 50%% -> 37.1%%, got pct=%v detail=%q", pct, detail)
	}

	// 7. Tiny fractional progress (26/26640 with 0% integer tqdm label and step/s).
	tinyStepLog := "  0%|          | 26/26640 [00:25<7:08:19, 1.04step/s, run 7:24:23 left]\n"
	pct, detail, _, _ = ParseTaskProgressFromLog("processing", "run", "none", tinyStepLog)
	if pct != 15.1 || !strings.Contains(detail, "子阶段 2/3") || !strings.Contains(detail, "AI 推理修复") || !strings.Contains(detail, "0.1%") {
		t.Fatalf("expected tiny step/s progress -> 15.1%% in sub-stage 2/3, got pct=%v detail=%q", pct, detail)
	}

	// 8. Initialization config lines mentioning vae_encoder / post-export must NOT falsely switch to export stage.
	initWithStepLog := "Args: --vae-encoder auto --post-export-video-command touch\nvae_encoder=auto\n" +
		"  4%|▍         | 1109/26640 [16:57<6:50:29, 1.04step/s, run 6:50:29 left]\n"
	pct, detail, _, _ = ParseTaskProgressFromLog("processing", "run", "none", initWithStepLog)
	if pct != 17.9 || !strings.Contains(detail, "子阶段 2/3") || !strings.Contains(detail, "AI 推理修复") || !strings.Contains(detail, "4.2%") {
		t.Fatalf("expected init args + step/s -> 17.9%% in sub-stage 2/3 AI 推理修复, got pct=%v detail=%q", pct, detail)
	}
}

func TestBuildTaskStages(t *testing.T) {
	// 1. Steady-state already-activated VM: URL + LTX + auto_upload skips activating step -> 3 stages
	task := &TaskStatus{
		ID:           "jasna_12345678",
		Mode:         "run",
		Model:        "ltx-undistilled",
		InputSource:  "url",
		AutoUpload:   true,
		Stage:        "processing",
		LastStage:    "processing",
		Progress:     55,
		ProgressText: "进度 1100/2000",
	}
	stages := BuildTaskStages(task, "")
	if len(stages) != 3 {
		t.Fatalf("expected 3 stages on already-activated VM, got %d (%+v)", len(stages), stages)
	}
	if stages[0].Key != "downloading" || stages[0].Status != "done" || stages[0].Progress != 100 {
		t.Fatalf("unexpected downloading stage: %+v", stages[0])
	}
	if stages[1].Key != "processing" || stages[1].Status != "active" || stages[1].Progress != 55 {
		t.Fatalf("unexpected processing stage: %+v", stages[1])
	}
	if stages[2].Key != "uploading" || stages[2].Status != "pending" || stages[2].Progress != 0 {
		t.Fatalf("unexpected uploading stage: %+v", stages[2])
	}

	// 2. Legacy/skipped activating marker with empty body must NOT render activating step -> 3 stages
	emptyActivatingStages := BuildTaskStages(task, "=== [COLAB_STAGE:downloading] ===\n=== [COLAB_STAGE:activating] ===\n=== [COLAB_STAGE:processing] ===\n")
	if len(emptyActivatingStages) != 3 {
		t.Fatalf("expected 3 stages when activating slice is empty, got %d (%+v)", len(emptyActivatingStages), emptyActivatingStages)
	}

	// 3. First-run task that actually ran online activation includes activating step -> 4 stages
	firstRunStages := BuildTaskStages(task, "=== [COLAB_STAGE:downloading] ===\n=== [COLAB_STAGE:activating] ===\n正在请求官方在线激活，不申请离线绑定。\n=== [COLAB_STAGE:processing] ===\n")
	if len(firstRunStages) != 4 {
		t.Fatalf("expected 4 stages when activating slice has real output, got %d (%+v)", len(firstRunStages), firstRunStages)
	}
	if firstRunStages[1].Key != "activating" || firstRunStages[1].Status != "done" || firstRunStages[1].Progress != 100 {
		t.Fatalf("unexpected activating stage: %+v", firstRunStages[1])
	}
	if firstRunStages[2].Key != "processing" || firstRunStages[2].Status != "active" || firstRunStages[2].Progress != 55 {
		t.Fatalf("unexpected processing stage in first-run flow: %+v", firstRunStages[2])
	}

	// Failed during uploading preserves previous steps done and marks uploading failed
	failedTask := &TaskStatus{
		ID:          "jasna_abcdef12",
		Mode:        "run",
		Model:       "basicvsrpp",
		InputSource: "remote",
		AutoUpload:  true,
		Stage:       "failed",
		LastStage:   "uploading",
		Error:       "rclone error",
	}
	failedStages := BuildTaskStages(failedTask, "=== [COLAB_STAGE:uploading] ===\nTransferred: 1.0 GiB / 2.0 GiB, 50%, 10.0 MiB/s, ETA 100s\n")
	if len(failedStages) != 2 {
		t.Fatalf("expected 2 stages for remote basicvsrpp + auto_upload, got %d", len(failedStages))
	}
	if failedStages[0].Status != "done" || failedStages[1].Status != "failed" || failedStages[1].Progress != 50 {
		t.Fatalf("unexpected failed stages: %+v", failedStages)
	}

	// Trial skips activating and uploading
	trialTask := &TaskStatus{
		Mode:        "trial",
		Model:       "ltx",
		InputSource: "url",
		AutoUpload:  true,
		Stage:       "succeeded",
	}
	trialStages := BuildTaskStages(trialTask, "")
	if len(trialStages) != 2 || trialStages[0].Status != "done" || trialStages[1].Status != "done" {
		t.Fatalf("unexpected trial succeeded stages: %+v", trialStages)
	}
}

func TestManagerRejectsMissingSessionAndSanitizesSecrets(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	updated, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.LicenseCode = "JASNA-SECRET-CODE-999"
		c.Jasna.RcloneConfig = "[gdrive]\ntoken=SECRET_RCLONE_TOKEN"
	})
	if err != nil {
		t.Fatal(err)
	}
	san := config.Sanitized(updated)
	if san.Jasna.LicenseCode != "" || san.Jasna.RcloneConfig != "" {
		t.Fatalf("expected Jasna secrets stripped in Sanitized config, got %+v", san.Jasna)
	}

	runner := &spyRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	if _, err := mgr.Deploy(context.Background(), "missing-g4", DeployRequest{}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session Deploy to be blocked, got %v", err)
	}
	if _, err := mgr.SubmitTask(context.Background(), "missing-g4", SubmitTaskRequest{
		Mode: "run", InputSource: "url", VideoURL: "https://example.com/a.mp4", Model: "ltx",
	}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session SubmitTask to be blocked, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls when session is offline, got %v", runner.calls)
	}
}

func TestUploadAssetRenamesToBin(t *testing.T) {
	txt, err := ReadAsset("upload.sh")
	if err != nil {
		t.Fatalf("failed reading upload.sh asset: %v", err)
	}
	if strings.Contains(txt, "\r") {
		t.Fatalf("upload.sh contains CR bytes")
	}
	for _, needle := range []string{`bin_base="${file_base%.*}.bin"`, `mv -f -- "$file" "$bin_file"`} {
		if !strings.Contains(txt, needle) {
			t.Fatalf("expected upload.sh to contain %q", needle)
		}
	}
	if !strings.Contains(renameOutputToBinScript, `bin_base="${base%.*}.bin"`) || !strings.Contains(renameOutputToBinScript, `mv -f -- "$OUTPUT_FILE" "$bin_file"`) {
		t.Fatalf("expected renameOutputToBinScript to contain .bin rename logic")
	}
}

func TestJasnaAssetSupportsConcurrency(t *testing.T) {
	txt, err := ReadAsset("jasna.sh")
	if err != nil {
		t.Fatalf("failed reading jasna.sh asset: %v", err)
	}
	if strings.Contains(txt, "\r") {
		t.Fatalf("jasna.sh contains CR bytes")
	}
	if strings.Contains(txt, "process.lock") {
		t.Fatalf("expected global single-task process.lock to be removed from jasna.sh")
	}
	for _, needle := range []string{"acquire_process_slot", "JASNA_MAX_CONCURRENT:-3", "activate.lock", "job.lock"} {
		if !strings.Contains(txt, needle) {
			t.Fatalf("expected jasna.sh to contain %q", needle)
		}
	}
	for in, want := range map[int]int{0: 3, 1: 1, 2: 2, 3: 3, 4: 3, 16: 3} {
		if got := effectiveMaxConcurrent(config.JasnaConfig{MaxConcurrent: in}); got != want {
			t.Fatalf("effectiveMaxConcurrent(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestTaskStorePersistenceAndTiming(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna-tasks.json")

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ts := NewTaskStore(storePath)

	// Task 1: succeeded after 15m 30s
	doneTask := TaskStatus{
		ID:         "jasna_11111111",
		Session:    "g4",
		Mode:       "run",
		Model:      "ltx-undistilled",
		Stage:      "succeeded",
		CreatedAt:  "2026-12-01T09:00:00Z",
		StartedAt:  "2026-12-01T09:00:00Z",
		FinishedAt: "2026-12-01T09:15:30Z",
		OutputPath: "/content/a-LTX.mp4",
	}
	// Task 2: previously active remotely, later missing after VM reset
	lostTask := TaskStatus{
		ID:        "jasna_22222222",
		Session:   "g4",
		Mode:      "run",
		Model:     "ltx",
		Stage:     "processing",
		CreatedAt: "2026-12-01T09:30:00Z",
		StartedAt: "2026-12-01T09:30:00Z",
		UpdatedAt: "2026-12-01T09:35:00Z",
	}
	ts.Upsert(doneTask)
	ts.Upsert(lostTask)

	// Reload from disk in a fresh TaskStore instance
	reloaded := NewTaskStore(storePath)
	// Remote now only has doneTask
	merged := reloaded.MergeSessionTasks("g4", []TaskStatus{{
		ID:         "jasna_11111111",
		Session:    "g4",
		Mode:       "run",
		Model:      "ltx-undistilled",
		Stage:      "succeeded",
		CreatedAt:  "2026-12-01T09:00:00Z",
		FinishedAt: "2026-12-01T09:15:30Z",
	}}, now)

	if len(merged) != 2 {
		t.Fatalf("expected 2 merged tasks (1 remote + 1 local archive), got %d", len(merged))
	}
	// Sorted newest first -> lostTask is index 0, doneTask is index 1
	if merged[0].ID != "jasna_22222222" || !merged[0].LocalOnly || merged[0].Stage != "failed" {
		t.Fatalf("expected vanished active task to become local_only failed archive, got %+v", merged[0])
	}
	if merged[0].FinishedAt != "2026-12-01T09:35:00Z" || merged[0].DurationSec != 300 {
		t.Fatalf("unexpected lostTask timing: finished=%q duration=%d", merged[0].FinishedAt, merged[0].DurationSec)
	}
	if merged[1].ID != "jasna_11111111" || merged[1].LocalOnly || merged[1].DurationSec != 930 {
		t.Fatalf("unexpected doneTask timing: local=%v duration=%d", merged[1].LocalOnly, merged[1].DurationSec)
	}
	if FormatDurationCN(930) != "15分30秒" || FormatDurationCN(3665) != "1小时1分5秒" {
		t.Fatalf("unexpected FormatDurationCN output: %s / %s", FormatDurationCN(930), FormatDurationCN(3665))
	}
}

func TestModelDisplayName(t *testing.T) {
	cases := map[string]string{
		"ltx-undistilled": "LTX Top Quality (ltx-undistilled)",
		"ltx-8step":       "LTX High Quality (ltx-8step)",
		"ltx-4step":       "LTX Good Quality (ltx-4step)",
		"ltx":             "LTX Standard Quality (ltx)",
		"ltx-basic":       "LTX Basic Quality (ltx-basic)",
		"basicvsrpp":      "BasicVSR++ (basicvsrpp)",
		"":                "LTX Standard Quality (ltx)",
	}
	for k, want := range cases {
		if got := ModelDisplayName(k); got != want {
			t.Fatalf("ModelDisplayName(%q) = %q, want %q", k, got, want)
		}
	}
}

func TestJasnaAssetOnlineActivationOnce(t *testing.T) {
	txt, err := ReadAsset("jasna.sh")
	if err != nil {
		t.Fatalf("failed reading jasna.sh asset: %v", err)
	}
	for _, needle := range []string{"JASNA_ACTIVATION_CHECKED", "-u LD_PRELOAD"} {
		if !strings.Contains(txt, needle) {
			t.Fatalf("expected jasna.sh to contain %q", needle)
		}
	}

	procStart := strings.Index(txt, "process(){")
	cmdStart := strings.Index(txt, "\ncmd=${1:-help}")
	if procStart < 0 || cmdStart <= procStart {
		t.Fatalf("could not locate process() block in jasna.sh")
	}
	procBlock := txt[procStart:cmdStart]
	if strings.Contains(procBlock, "activate_online force") {
		t.Fatalf("process() must not force re-activation on every run")
	}

	cmdBlock := txt[cmdStart:]
	if !strings.Contains(cmdBlock, "activate_online force") {
		t.Fatalf("explicit activate subcommand must still call activate_online force")
	}

	standalonePath := filepath.Join("..", "..", "scripts", "jasna-colab", "jasna.sh")
	rawStandalone, err := os.ReadFile(standalonePath)
	if err != nil {
		t.Fatalf("failed reading %s: %v", standalonePath, err)
	}
	standalone := string(rawStandalone)
	if strings.Contains(standalone, "\r") {
		t.Fatalf("%s contains CR bytes", standalonePath)
	}
	if standalone != txt {
		t.Fatalf("standalone scripts/jasna-colab/jasna.sh diverged from embedded internal/jasna/assets/jasna.sh")
	}
}

func TestPersistTaskDefaultsExcludesPathsAndPreservesSecrets(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "webcfg.json")
	store, err := config.NewStore(cfgPath, config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.LicenseCode = "JASNA-SECRET-KEY-XYZ"
		c.Jasna.RcloneConfig = "[gdrive]\ntoken=SECRET_TOKEN\n"
		c.Jasna.DriveDest = "gdrive:Original/Dir"
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	secretURL := "https://secret.example.com/private/movie.mp4?token=abc"
	secretInput := "/content/private-input/clip.mp4"
	secretOutput := "/content/private-output/clip-LTX.mkv"

	mgr.persistTaskDefaults(
		SubmitTaskRequest{
			Mode:        "run",
			InputSource: "remote",
			VideoURL:    secretURL,
			InputPath:   secretInput,
			OutputPath:  secretOutput,
			Model:       "ltx-4step",
		},
		"mkv",
		"h264",
		18,
		true,
		true,
		33,
		"half",
		"max",
		12345,
		"span",
		1440,
		"preset=p5",
		false,
		"drive_mount",
		"/content/drive/MyDrive/CustomOut",
	)

	reloaded, err := config.NewStore(cfgPath, config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.GetPersisted().Jasna
	if got.DefaultMode != "run" || got.InputSource != "remote" || got.DefaultModel != "ltx-4step" {
		t.Fatalf("unexpected basic persisted defaults: %+v", got)
	}
	if got.OutputFormat != "mkv" || got.Codec != "h264" || got.CQ != 18 || !got.LTXFast || !got.LTXLargeCanvas || got.LTXOverlap != 33 {
		t.Fatalf("unexpected LTX/codec persisted defaults: %+v", got)
	}
	if got.LTXVAEEncoder != "half" || got.LTXVAEDecoder != "max" || got.LTXSeed != 12345 || got.Upscale != "span" || got.UpscaleHeight != 1440 || got.EncoderSettings != "preset=p5" {
		t.Fatalf("unexpected upscale/encoder persisted defaults: %+v", got)
	}
	if got.AutoUpload || got.UploadMode != "drive_mount" || got.DriveMountDir != "/content/drive/MyDrive/CustomOut" {
		t.Fatalf("unexpected upload persisted defaults: %+v", got)
	}
	if got.DriveDest != "gdrive:Original/Dir" {
		t.Fatalf("expected rclone DriveDest preserved when saving drive_mount, got %q", got.DriveDest)
	}
	if got.LicenseCode != "" || !strings.Contains(got.RcloneConfig, "SECRET_TOKEN") {
		t.Fatalf("expected license code NOT persisted and rclone preserved, got license=%q rclone=%q", got.LicenseCode, got.RcloneConfig)
	}

	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	rawJSON := string(rawBytes)
	for _, excluded := range []string{secretURL, secretInput, secretOutput, "JASNA-SECRET-KEY-XYZ"} {
		if strings.Contains(rawJSON, excluded) {
			t.Fatalf("expected %q NOT to be persisted in %s", excluded, cfgPath)
		}
	}

	// Verify trial mode does not overwrite AutoUpload=true with false.
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.AutoUpload = true
	}); err != nil {
		t.Fatal(err)
	}
	mgr.persistTaskDefaults(
		SubmitTaskRequest{Mode: "trial", InputSource: "url", Model: "ltx"},
		"mp4", "hevc", 20, false, false, 17, "auto", "auto", 20260923, "none", 1080, "",
		false, "rclone", "gdrive:Jasna/output",
	)
	if !store.Get().Jasna.AutoUpload {
		t.Fatalf("expected trial mode submission not to overwrite AutoUpload=true")
	}
}

func TestLegacyLicenseCodePurgedOnStoreLoad(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	legacyJSON := `{
  "jasna": {
    "license_code": "LEGACY-CODE-123",
    "rclone_config": "[gdrive]\ntoken=OK"
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(cfgPath, config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Jasna.LicenseCode; got != "" {
		t.Fatalf("expected legacy license code cleared on load, got %q", got)
	}
	if !strings.Contains(store.Get().Jasna.RcloneConfig, "token=OK") {
		t.Fatalf("expected rclone_config preserved, got %q", store.Get().Jasna.RcloneConfig)
	}

	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskBytes), "LEGACY-CODE-123") {
		t.Fatalf("expected legacy license code purged from disk %s", cfgPath)
	}
}
