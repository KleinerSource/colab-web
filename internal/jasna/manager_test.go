package jasna

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/transport"
	"jasna-studio/internal/workerbin"
)

type spyRunner struct {
	mu      sync.Mutex
	calls   [][]string
	scripts []string
	onRun   func(args []string, script string) (colab.RunResult, error)
}

func (s *spyRunner) BuildCommandArgs(args ...string) []string { return args }
func (s *spyRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (s *spyRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	script := ""
	if opts.Stdin != nil {
		if raw, err := io.ReadAll(opts.Stdin); err == nil {
			script = string(raw)
		}
	}
	s.mu.Lock()
	s.calls = append(s.calls, append([]string(nil), args...))
	s.scripts = append(s.scripts, script)
	s.mu.Unlock()
	if s.onRun != nil {
		return s.onRun(args, script)
	}
	return colab.RunResult{}, nil
}

func (s *spyRunner) snapshotScripts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.scripts...)
}

func (s *spyRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return s.Run(ctx, opts, args...)
}

func TestValidateSubmitRequest(t *testing.T) {
	valid := SubmitTaskRequest{
		Mode:         "run",
		InputSource:  "remote",
		InputPath:    "/content/jasna-inputs/demo.mp4",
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

	customSuffix := "dat"
	validCustom := valid
	validCustom.UploadSuffix = &customSuffix
	if err := ValidateSubmitRequest(&validCustom); err != nil {
		t.Fatalf("expected custom suffix to pass, got %v", err)
	}
	if *validCustom.UploadSuffix != ".dat" {
		t.Fatalf("expected normalized upload suffix .dat, got %q", *validCustom.UploadSuffix)
	}

	emptySuffix := "  "
	validEmpty := valid
	validEmpty.UploadSuffix = &emptySuffix
	if err := ValidateSubmitRequest(&validEmpty); err != nil {
		t.Fatalf("expected empty suffix to pass, got %v", err)
	}
	if *validEmpty.UploadSuffix != "" {
		t.Fatalf("expected normalized empty upload suffix, got %q", *validEmpty.UploadSuffix)
	}

	badSuffixTraversal := "../bad"
	badSuffixShell := ".bin;rm"

	invalidCases := []struct {
		name string
		req  SubmitTaskRequest
	}{
		{"direct url rejected", SubmitTaskRequest{Mode: "run", InputSource: "url", VideoURL: "https://example.com/a.mp4", Model: "ltx"}},
		{"non-empty video_url rejected", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", VideoURL: "https://example.com/a.mp4", Model: "ltx"}},
		{"relative input_path rejected", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "a.mp4", Model: "ltx"}},
		{"bad model", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "rm -rf"}},
		{"trial basicvsrpp", SubmitTaskRequest{Mode: "trial", InputSource: "remote", InputPath: "/content/a.mp4", Model: "basicvsrpp"}},
		{"bad overlap", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", LTXOverlap: 99}},
		{"bad output ext", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", OutputPath: "/content/out.exe"}},
		{"bad output format", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", OutputFormat: "avi"}},
		{"bad rclone remote", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", UploadMode: "rclone", DriveDest: "gdrive:out;rm -rf /"}},
		{"bad upload suffix traversal", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", UploadSuffix: &badSuffixTraversal}},
		{"bad upload suffix shell", SubmitTaskRequest{Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx", UploadSuffix: &badSuffixShell}},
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
	if pct != 10.2 || !strings.Contains(detail, "子阶段 1/2") || !strings.Contains(detail, "1360/2000") || needsConfirm {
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

	// 8. ffmpeg encoding stats & wget bar (ffmpeg promotes processing -> independent exporting stage)
	ffmpegRaw := "frame=  420 fps= 18.5 q=-0.0 size=  12345kB time=00:00:17.50 bitrate=5780.1kbits/s speed=0.77x\n"
	effStage, pct, detail, _, _ := ParseTaskStageAndProgressFromLog("processing", "run", "none", ffmpegRaw)
	if effStage != "exporting" || pct != 0 || !strings.Contains(detail, "frame 420") || !strings.Contains(detail, "18.5 fps") || !strings.Contains(detail, "0.77x") {
		t.Fatalf("unexpected ffmpeg parse: stage=%q pct=%v detail=%q", effStage, pct, detail)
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

	// 10. custom pre-upload suffix rename log parsing
	renameLog := "=== [COLAB_STAGE:uploading] ===\n[colab-web] 上传 Google Drive 前已重命名后缀为 .dat: /content/demo-LTX.dat\n"
	pct, detail, _, _ = ParseProgressFromLog("uploading", renameLog)
	if pct != 2 || !strings.Contains(detail, "已重命名为 .dat") {
		t.Fatalf("unexpected custom suffix rename parse: pct=%v detail=%q", pct, detail)
	}
}

func TestParseProcessingMultiStageProgress(t *testing.T) {
	// 1. Sub-stage 1 at 100% should stop at weight end (15%), NOT 100%.
	stage1Done := "Detecting: 100%|██████████| 200/200 [00:12<00:00]\n"
	effStage, pct, detail, _, _ := ParseTaskStageAndProgressFromLog("processing", "run", "none", stage1Done)
	if effStage != "processing" || pct != 15 || !strings.Contains(detail, "子阶段 1/2") || !strings.Contains(detail, "准备进入下一阶段") {
		t.Fatalf("expected stage 1 done -> 15%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 2. Stage 2 starting at 5% after Stage 1 100% should advance smoothly to 19.2% without resetting to 0%.
	stage2Start := stage1Done + "  5%|▌         | 10/200 [00:10<03:10]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "none", stage2Start)
	if effStage != "processing" || pct != 19.2 || !strings.Contains(detail, "子阶段 2/2") || !strings.Contains(detail, "5%") {
		t.Fatalf("expected stage 2 5%% -> 19.2%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 3. Stage 2 100% -> independent Exporting stage at 22% (direct 22%, NOT compressed into processing).
	export22 := stage2Start + "Restoring: 100%|██████████| 200/200\nExporting: 22%|██▏       | 44/200 [00:12<00:42, 3.70it/s]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "none", export22)
	if effStage != "exporting" || pct != 22 || strings.Contains(detail, "子阶段") || !strings.Contains(detail, "44/200") {
		t.Fatalf("expected independent exporting 22%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 4. Independent Exporting stage at 50% -> 50%.
	export50 := stage2Start + "Restoring: 100%|██████████| 200/200\nExporting: 50%|█████     | 100/200\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "none", export50)
	if effStage != "exporting" || pct != 50 || !strings.Contains(detail, "100/200") {
		t.Fatalf("expected independent exporting 50%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 5. Upscale enabled (3 inference sub-stages + independent export) & max cap <= 99% while exporting.
	upscaleFull := "Detecting: 100%|██| 100/100\nRestoring: 100%|██| 100/100\nUpscaling: 100%|██| 100/100\nExporting: 100%|██| 100/100\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "span", upscaleFull)
	if effStage != "exporting" || pct != 99 {
		t.Fatalf("expected exporting stage max cap 99%% even when export bar reaches 100%%, got stage=%q pct=%v", effStage, pct)
	}

	// 6. Trial mode (2 phases: 0..20, 20..99, no independent exporting).
	trialMid := "Detecting: 100%|██| 50/50\nRestoring: 50%|█████| 25/50\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "trial", "none", trialMid)
	if effStage != "processing" || pct != 59.5 || !strings.Contains(detail, "子阶段 2/2") {
		t.Fatalf("expected trial stage 2 50%% -> 59.5%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 7. Explicit Stage N/M marker.
	explicitLog := "Stage 2/4: Restoring windows\n  50%|█████     | 20/40\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "none", explicitLog)
	if effStage != "processing" || pct != 37.1 || !strings.Contains(detail, "子阶段 2/4") || !strings.Contains(detail, "AI 推理修复") {
		t.Fatalf("expected explicit Stage 2/4 50%% -> 37.1%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 8. Tiny fractional progress (26/26640 with 0% integer tqdm label and step/s).
	tinyStepLog := "  0%|          | 26/26640 [00:25<7:08:19, 1.04step/s, run 7:24:23 left]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "none", tinyStepLog)
	if effStage != "processing" || pct != 15.1 || !strings.Contains(detail, "子阶段 2/2") || !strings.Contains(detail, "AI 推理修复") || !strings.Contains(detail, "0.1%") {
		t.Fatalf("expected tiny step/s progress -> 15.1%% in sub-stage 2/2, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 9. Initialization config lines mentioning vae_encoder / post-export / remux.mp4 must NOT falsely switch to export stage.
	initWithStepLog := "[colab-web] [1/2] 开始处理: /content/remux.mp4 -> /content/remux-LTX.mp4\n" +
		"Args: --vae-encoder auto --post-export-video-command touch\nvae_encoder=auto\n" +
		"  4%|▍         | 1109/26640 [16:57<6:50:29, 1.04step/s, run 6:50:29 left]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressFromLog("processing", "run", "none", initWithStepLog)
	if effStage != "processing" || pct != 18.5 || !strings.Contains(detail, "子阶段 2/2") || !strings.Contains(detail, "AI 推理修复") || !strings.Contains(detail, "4.2%") {
		t.Fatalf("expected init args + remux.mp4 + step/s -> 18.5%% in sub-stage 2/2 AI 推理修复, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}
}

func TestParseLTXProgressHandlesTrailingCRAndConcatenatedBarsAndClampTail(t *testing.T) {
	// 1. Exact user scenario: early newline entry at 220/242964 followed by CR-terminated (\r) tqdm stream at 148064/242964 (61%).
	crTrailingLog := "=== [COLAB_STAGE:processing] ===\n" +
		"LTX 1/4 scan:   0%|          | 220/242964 [00:05<1:12:44, 55.62frame/s]\n" +
		"LTX 1/4 scan:  61%|██████    | 147992/242964 [46:38<31:59, 49.47frame/s]\r" +
		"LTX 1/4 scan:  61%|██████    | 148064/242964 [46:39<33:21, 47.43frame/s]\r"
	effStage, pct, detail, _, _ := ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", crTrailingLog)
	if effStage != "scanning" || pct != 61 || !strings.Contains(detail, "148064/242964") {
		t.Fatalf("expected trailing CR tqdm stream -> scanning 61%% (148064/242964), got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 2. Concatenated progress updates on a single line without separators must resolve to the LAST bar.
	concatLog := "=== [COLAB_STAGE:processing] ===\n" +
		"LTX 1/4 scan:   0%|          | 220/242964 [00:05<1:12:44, 55.62frame/s]" +
		"LTX 1/4 scan:  61%|██████    | 148064/242964 [46:39<33:21, 47.43frame/s]"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", concatLog)
	if effStage != "scanning" || pct != 61 || !strings.Contains(detail, "148064/242964") {
		t.Fatalf("expected concatenated tqdm line -> scanning 61%% (148064/242964), got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 3. Tmux pane replay echoing early `=== [COLAB_STAGE:processing] ===` header must not revert live progress back to 0.1%.
	paneReplayLog := crTrailingLog + "\n" +
		"=== [COLAB_STAGE:processing] ===\n" +
		"LTX 1/4 scan:   0%|          | 220/242964 [00:05<1:12:44, 55.62frame/s]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", paneReplayLog)
	if effStage != "scanning" || pct != 61 || !strings.Contains(detail, "148064/242964") {
		t.Fatalf("expected pane replay not to revert 61%% back to 0.1%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 4. Real user cancel + resume boundary must still isolate the resumed run's earlier progress.
	resumedLog := crTrailingLog + "\n" +
		"[jasna-studio] 错误：用户手动取消\n" +
		"=== [COLAB_STAGE:processing] ===\n" +
		"LTX 1/4 scan:   0%|          | 220/242964 [00:05<1:12:44, 55.62frame/s]\r"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", resumedLog)
	if effStage != "scanning" || pct != 0.1 || !strings.Contains(detail, "220/242964") {
		t.Fatalf("expected resumed run after cancel to stay isolated at 0.1%% (220/242964), got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 5. ClampTailLogText normalizes CR bursts + strips ANSI + clamps cleanly to 200 / 500 / 1000 lines.
	var rawSB strings.Builder
	for i := 1; i <= 1200; i++ {
		rawSB.WriteString(fmt.Sprintf("\x1b[32mLTX 1/4 scan:\x1b[0m line-%d\r", i))
	}
	for _, want := range []int{200, 500, 1000, LogTailAll} {
		clamped := ClampTailLogText(rawSB.String(), want)
		if strings.Contains(clamped, "\x1b[") {
			t.Fatalf("expected ANSI escape sequences stripped from clamped tail")
		}
		lines := strings.Split(clamped, "\n")
		expectedCount := want
		if want == LogTailAll {
			expectedCount = 1200
		}
		if len(lines) != expectedCount {
			t.Fatalf("ClampTailLogText(%d) returned %d lines, want %d", want, len(lines), expectedCount)
		}
		if lines[0] != fmt.Sprintf("LTX 1/4 scan: line-%d", 1200-expectedCount+1) || lines[len(lines)-1] != "LTX 1/4 scan: line-1200" {
			t.Fatalf("ClampTailLogText(%d) bounds mismatch: first=%q last=%q", want, lines[0], lines[len(lines)-1])
		}
	}
}

func TestBuildTaskStages(t *testing.T) {
	// 1. Steady-state already-activated LTX VM: even legacy InputSource="url" must NOT show downloading badge;
	//    LTX run + auto_upload -> 5 stages: scanning, encoding, denoising, exporting (合成导出), uploading (上传影片).
	ltxTask := &TaskStatus{
		ID:           "jasna_12345678",
		Mode:         "run",
		Model:        "ltx-undistilled",
		InputSource:  "url",
		AutoUpload:   true,
		Stage:        "denoising",
		LastStage:    "denoising",
		Progress:     55,
		ProgressText: "进度 12000/22000 | 1.04step/s",
	}
	stages := BuildTaskStages(ltxTask, "")
	if len(stages) != 5 {
		t.Fatalf("expected 5 LTX stages on already-activated VM, got %d (%+v)", len(stages), stages)
	}
	for _, st := range stages {
		if st.Key == "downloading" {
			t.Fatalf("unexpected downloading badge in stages: %+v", stages)
		}
	}
	if stages[0].Key != "scanning" || stages[0].Status != "done" || stages[1].Key != "encoding" || stages[1].Status != "done" {
		t.Fatalf("unexpected prior LTX stages: %+v", stages[:2])
	}
	if stages[2].Key != "denoising" || stages[2].Label != "AI 修复" || stages[2].Status != "active" || stages[2].Progress != 55 {
		t.Fatalf("unexpected denoising stage: %+v", stages[2])
	}
	if stages[3].Key != "exporting" || stages[3].Label != "合成导出" || stages[3].Status != "pending" {
		t.Fatalf("unexpected exporting stage: %+v", stages[3])
	}
	if stages[4].Key != "uploading" || stages[4].Label != "上传影片" || stages[4].Status != "pending" {
		t.Fatalf("unexpected uploading stage: %+v", stages[4])
	}

	// 2. Legacy/skipped activating marker with empty body must NOT render activating step -> 5 stages for LTX
	emptyActivatingStages := BuildTaskStages(ltxTask, "=== [COLAB_STAGE:activating] ===\n=== [COLAB_STAGE:processing] ===\n")
	if len(emptyActivatingStages) != 5 {
		t.Fatalf("expected 5 LTX stages when activating slice is empty, got %d (%+v)", len(emptyActivatingStages), emptyActivatingStages)
	}

	// 3. First-run task that actually ran online activation includes activating step -> 6 stages for LTX
	firstRunStages := BuildTaskStages(ltxTask, "=== [COLAB_STAGE:activating] ===\n正在请求官方在线激活，不申请离线绑定。\n=== [COLAB_STAGE:processing] ===\n")
	if len(firstRunStages) != 6 {
		t.Fatalf("expected 6 LTX stages when activating slice has real output, got %d (%+v)", len(firstRunStages), firstRunStages)
	}
	if firstRunStages[0].Key != "activating" || firstRunStages[0].Status != "done" || firstRunStages[0].Progress != 100 {
		t.Fatalf("unexpected activating stage: %+v", firstRunStages[0])
	}
	if firstRunStages[3].Key != "denoising" || firstRunStages[3].Status != "active" || firstRunStages[3].Progress != 55 {
		t.Fatalf("unexpected denoising stage in first-run flow: %+v", firstRunStages[3])
	}

	// 4. Non-LTX (BasicVSR++) exporting log promotes processing -> exporting as independent active stage (22%) while processing is done (100%).
	basicTask := &TaskStatus{
		ID:          "jasna_basic001",
		Mode:        "run",
		Model:       "basicvsrpp",
		InputSource: "remote",
		AutoUpload:  true,
		Stage:       "processing",
		LastStage:   "processing",
	}
	exportTail := "=== [COLAB_STAGE:processing] ===\nRestoring: 100%|██| 200/200\nExporting: 22%|██▏ | 44/200 [00:12<00:42, 3.70it/s]\n"
	exportStages := BuildTaskStages(basicTask, exportTail)
	if len(exportStages) != 3 {
		t.Fatalf("expected 3 stages for basicvsrpp during export, got %d (%+v)", len(exportStages), exportStages)
	}
	if exportStages[0].Key != "processing" || exportStages[0].Label != "推理修复" || exportStages[0].Status != "done" || exportStages[0].Progress != 100 {
		t.Fatalf("expected processing done at 100%% when exporting, got %+v", exportStages[0])
	}
	if exportStages[1].Key != "exporting" || exportStages[1].Label != "编码导出" || exportStages[1].Status != "active" || exportStages[1].Progress != 22 {
		t.Fatalf("expected exporting active at 22%%, got %+v", exportStages[1])
	}
	if exportStages[2].Key != "uploading" || exportStages[2].Status != "pending" {
		t.Fatalf("expected uploading pending when exporting, got %+v", exportStages[2])
	}

	// 5. Failed during uploading preserves processing & exporting done and marks uploading failed (3 stages for basicvsrpp)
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
	if len(failedStages) != 3 {
		t.Fatalf("expected 3 stages for remote basicvsrpp + auto_upload, got %d (%+v)", len(failedStages), failedStages)
	}
	if failedStages[0].Status != "done" || failedStages[1].Status != "done" || failedStages[2].Status != "failed" || failedStages[2].Progress != 50 {
		t.Fatalf("unexpected failed stages: %+v", failedStages)
	}

	// 6. Failed during LTX compose/exporting (even if status.json LastStage was processing) marks scanning/encoding/denoising done and exporting failed
	failedExportTask := &TaskStatus{
		ID:          "jasna_expfail1",
		Mode:        "run",
		Model:       "ltx-undistilled",
		InputSource: "remote",
		AutoUpload:  true,
		Stage:       "failed",
		LastStage:   "processing",
	}
	ltxExportTail := "=== [COLAB_STAGE:processing] ===\nLTX 3/4 denoise: 100%|██| 200/200\nLTX 4/4 compose: 22%|██▏ | 44/200 [00:12<00:42, 3.70frame/s]\n"
	failedExportStages := BuildTaskStages(failedExportTask, ltxExportTail)
	if len(failedExportStages) != 5 ||
		failedExportStages[0].Status != "done" ||
		failedExportStages[1].Status != "done" ||
		failedExportStages[2].Status != "done" ||
		failedExportStages[3].Key != "exporting" ||
		failedExportStages[3].Label != "合成导出" ||
		failedExportStages[3].Status != "failed" ||
		failedExportStages[3].Progress != 22 {
		t.Fatalf("unexpected failed LTX export stages: %+v", failedExportStages)
	}

	// 7. LTX trial skips activating and uploading, uses 4 steps with AI 修复
	ltxTrialTask := &TaskStatus{
		Mode:        "trial",
		Model:       "ltx",
		InputSource: "remote",
		AutoUpload:  true,
		Stage:       "succeeded",
	}
	ltxTrialStages := BuildTaskStages(ltxTrialTask, "")
	if len(ltxTrialStages) != 4 || ltxTrialStages[2].Key != "denoising" || ltxTrialStages[2].Label != "AI 修复" || ltxTrialStages[3].Key != "exporting" || ltxTrialStages[0].Status != "done" {
		t.Fatalf("unexpected LTX trial succeeded stages: %+v", ltxTrialStages)
	}

	// 8. Non-LTX trial skips activating, exporting, and uploading -> only 1 step (试用测速)
	basicTrialTask := &TaskStatus{
		Mode:        "trial",
		Model:       "basicvsrpp",
		InputSource: "remote",
		AutoUpload:  true,
		Stage:       "succeeded",
	}
	basicTrialStages := BuildTaskStages(basicTrialTask, "")
	if len(basicTrialStages) != 1 || basicTrialStages[0].Key != "processing" || basicTrialStages[0].Label != "试用测速" || basicTrialStages[0].Status != "done" {
		t.Fatalf("unexpected non-LTX trial succeeded stages: %+v", basicTrialStages)
	}

	// 9. Legacy InputSource="url" task that failed during downloading keeps all post-download stages pending without a downloading badge
	legacyDlFailed := &TaskStatus{
		ID:          "jasna_87e3fc97",
		Mode:        "run",
		Model:       "ltx-undistilled",
		InputSource: "url",
		AutoUpload:  true,
		Stage:       "failed",
		LastStage:   "downloading",
		Error:       "错误：目标文件已存在：/content/jasna-jobs/jasna_87e3fc97/input.mp4",
	}
	legacyDlStages := BuildTaskStages(legacyDlFailed, "")
	if len(legacyDlStages) == 0 {
		t.Fatalf("expected non-empty stages for legacy downloading failure")
	}
	for _, st := range legacyDlStages {
		if st.Key == "downloading" {
			t.Fatalf("unexpected downloading badge in legacy failed stages: %+v", legacyDlStages)
		}
		if st.Status != "pending" || st.Progress != 0 {
			t.Fatalf("expected stage %q pending with 0 progress for pre-inference download failure, got %+v", st.Key, st)
		}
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
		Mode: "run", InputSource: "remote", InputPath: "/content/a.mp4", Model: "ltx",
	}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session SubmitTask to be blocked, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls when session is offline, got %v", runner.calls)
	}
}

func TestEffectiveMaxConcurrent(t *testing.T) {
	for in, want := range map[int]int{0: 3, 1: 1, 2: 2, 3: 3, 4: 4, 16: 16, 24: 24, 30: 24} {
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
		".dat",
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
	if got.AutoUpload || got.UploadMode != "drive_mount" || got.UploadSuffix != ".dat" || got.DriveMountDir != "/content/drive/MyDrive/CustomOut" {
		t.Fatalf("unexpected upload persisted defaults: %+v", got)
	}
	if got.DriveDest != "gdrive:Original/Dir" {
		t.Fatalf("expected rclone DriveDest preserved when saving drive_mount, got %q", got.DriveDest)
	}
	if got.LicenseCode != "" || got.RcloneConfig != "" {
		t.Fatalf("expected neither license code nor rclone_config persisted in config.json, got license=%q rclone=%q", got.LicenseCode, got.RcloneConfig)
	}

	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	rawJSON := string(rawBytes)
	for _, excluded := range []string{secretURL, secretInput, secretOutput, "JASNA-SECRET-KEY-XYZ", "SECRET_TOKEN"} {
		if strings.Contains(rawJSON, excluded) {
			t.Fatalf("expected %q NOT to be persisted in %s", excluded, cfgPath)
		}
	}

	// Verify trial mode does not overwrite AutoUpload=true or UploadSuffix=".dat".
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.AutoUpload = true
		c.Jasna.UploadSuffix = ".dat"
	}); err != nil {
		t.Fatal(err)
	}
	mgr.persistTaskDefaults(
		SubmitTaskRequest{Mode: "trial", InputSource: "url", Model: "ltx"},
		"mp4", "hevc", 20, false, false, 17, "auto", "auto", 20260923, "none", 1080, "",
		false, "rclone", ".zip", "gdrive:Jasna/output",
	)
	if !store.Get().Jasna.AutoUpload || store.Get().Jasna.UploadSuffix != ".dat" {
		t.Fatalf("expected trial mode submission not to overwrite AutoUpload=true or UploadSuffix=.dat, got %+v", store.Get().Jasna)
	}
}

func TestValidateAndClearEncoderSettings(t *testing.T) {
	empty := "   "
	req := SubmitTaskRequest{
		Mode:            "run",
		InputSource:     "remote",
		InputPath:       "/content/clip.mp4",
		Model:           "ltx-undistilled",
		EncoderSettings: &empty,
	}
	if err := ValidateSubmitRequest(&req); err != nil {
		t.Fatalf("expected empty encoder_settings pointer to validate, got %v", err)
	}
	if req.EncoderSettings == nil || *req.EncoderSettings != "" {
		t.Fatalf("expected normalized non-nil empty encoder_settings, got %+v", req.EncoderSettings)
	}

	unsafe := "preset=p5;rm -rf /"
	badReq := SubmitTaskRequest{
		Mode:            "run",
		InputSource:     "remote",
		InputPath:       "/content/clip.mp4",
		Model:           "ltx-undistilled",
		EncoderSettings: &unsafe,
	}
	if err := ValidateSubmitRequest(&badReq); err == nil {
		t.Fatalf("expected unsafe encoder_settings to fail validation")
	}

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.EncoderSettings = "preset=p5"
	}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(&queueFlowRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	if _, err := mgr.SubmitTask(t.Context(), "g4", req); err != nil {
		t.Fatalf("SubmitTask failed: %v", err)
	}
	if got := store.Get().Jasna.EncoderSettings; got != "" {
		t.Fatalf("expected explicit empty encoder_settings to clear persisted default, got %q", got)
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
	if got := store.Get().Jasna.RcloneConfig; got != "" {
		t.Fatalf("expected legacy rclone_config cleared on load, got %q", got)
	}

	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskBytes), "LEGACY-CODE-123") || strings.Contains(string(diskBytes), "token=OK") {
		t.Fatalf("expected legacy license_code and rclone_config purged from disk %s", cfgPath)
	}
}

func TestValidateSubmitRequestBatchAndDir(t *testing.T) {
	// Valid multi-file batch deduplicates and cleans paths.
	batchReq := SubmitTaskRequest{
		InputSource: "batch",
		InputPaths:  []string{" /content/a.mp4 ", "/content/b.mp4", "/content/a.mp4"},
		OutputDir:   "/content/out",
		Model:       "ltx-undistilled",
	}
	if err := ValidateSubmitRequest(&batchReq); err != nil {
		t.Fatalf("expected valid batch request, got err: %v", err)
	}
	if len(batchReq.InputPaths) != 2 || batchReq.InputPaths[0] != "/content/a.mp4" || batchReq.InputPaths[1] != "/content/b.mp4" {
		t.Fatalf("expected deduplicated clean input_paths, got %+v", batchReq.InputPaths)
	}

	// Empty batch rejected.
	if err := ValidateSubmitRequest(&SubmitTaskRequest{InputSource: "batch"}); err == nil {
		t.Fatalf("expected empty batch request to fail")
	}

	// Relative path in batch rejected.
	if err := ValidateSubmitRequest(&SubmitTaskRequest{InputSource: "batch", InputPaths: []string{"relative/a.mp4"}}); err == nil {
		t.Fatalf("expected relative batch path to fail")
	}

	// >50 batch items rejected.
	over50 := make([]string, 51)
	for i := range over50 {
		over50[i] = "/content/v_" + strings.Repeat("1", i+1) + ".mp4"
	}
	if err := ValidateSubmitRequest(&SubmitTaskRequest{InputSource: "batch", InputPaths: over50}); err == nil {
		t.Fatalf("expected >50 batch paths to fail")
	}

	// Valid dir mode with different output dir & safe pattern.
	dirReq := SubmitTaskRequest{
		InputSource:   "dir",
		InputDir:      "/content/raw",
		OutputDir:     "/content/fixed",
		OutputPattern: "{original}-LTX",
		Model:         "ltx-undistilled",
	}
	if err := ValidateSubmitRequest(&dirReq); err != nil {
		t.Fatalf("expected valid dir request, got err: %v", err)
	}

	// Same output_dir as input_dir rejected.
	if err := ValidateSubmitRequest(&SubmitTaskRequest{
		InputSource: "dir",
		InputDir:    "/content/raw",
		OutputDir:   "/content/raw",
	}); err == nil {
		t.Fatalf("expected output_dir == input_dir to fail")
	}

	// Unsafe output_pattern with traversal or slash rejected.
	for _, badPat := range []string{"../escape", "sub/{original}", "{original};rm"} {
		if err := ValidateSubmitRequest(&SubmitTaskRequest{
			InputSource:   "dir",
			InputDir:      "/content/raw",
			OutputPattern: badPat,
		}); err == nil {
			t.Fatalf("expected unsafe output_pattern %q to fail", badPat)
		}
	}

	// Legacy url input_source remains rejected.
	if err := ValidateSubmitRequest(&SubmitTaskRequest{InputSource: "url", VideoURL: "https://example.com/v.mp4"}); err == nil {
		t.Fatalf("expected url input_source to stay rejected")
	}

	// Upload input_source is also rejected; uploads go directly to a target directory.
	if err := ValidateSubmitRequest(&SubmitTaskRequest{InputSource: "upload", InputPath: "/content/a.mp4"}); err == nil {
		t.Fatalf("expected upload input_source to be rejected")
	}
}

func TestApplyOutputPatternAndBatchProgress(t *testing.T) {
	if got := ApplyOutputPattern("", "clip", "mp4"); got != "clip-LTX.mp4" {
		t.Fatalf("unexpected default ApplyOutputPattern output: %q", got)
	}
	if got := ApplyOutputPattern("{original}_fixed", "clip", "mkv"); got != "clip_fixed.mkv" {
		t.Fatalf("unexpected custom ApplyOutputPattern output: %q", got)
	}
	if got := ApplyOutputPattern("{original}_fixed.mkv", "clip", "mp4"); got != "clip_fixed.mkv" {
		t.Fatalf("expected explicit extension in pattern not to double, got: %q", got)
	}
	if pat := DefaultOutputPattern("trial"); pat != "{original}-LTX" {
		t.Fatalf("unexpected unified DefaultOutputPattern: %q", pat)
	}

	items := BuildBatchTaskItems([]string{"/content/a/clip.mp4", "/content/b/clip.mp4"}, "/content/out", "", "mp4", "run")
	if len(items) != 2 {
		t.Fatalf("expected 2 built items, got %d", len(items))
	}
	if items[0].OutputPath != "/content/out/clip-LTX.mp4" || items[1].OutputPath != "/content/out/clip-LTX_2.mp4" {
		t.Fatalf("expected collision-free output paths, got %q and %q", items[0].OutputPath, items[1].OutputPath)
	}

	task := TaskStatus{
		ID:               "jasna_batch_prog",
		InputSource:      "batch",
		Stage:            "processing",
		TotalItems:       2,
		CurrentItemIndex: 1,
		CurrentItemName:  "clip2",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/clip1.mp4", Stage: "succeeded", Progress: 100},
			{Index: 1, InputPath: "/content/clip2.mp4", Stage: "processing", Progress: 0},
		},
	}
	ComputeBatchProgress(&task, 50, "Sampling stage 1/2")
	if task.CompletedItems != 1 || task.FailedItems != 0 {
		t.Fatalf("expected completed=1 failed=0, got %d / %d", task.CompletedItems, task.FailedItems)
	}
	if task.Progress <= 50 || task.Progress >= 99 {
		t.Fatalf("expected weighted batch progress in (50, 99), got %.2f", task.Progress)
	}
	if !strings.Contains(task.ProgressText, "批量 2/2") || !strings.Contains(task.ProgressText, "Sampling stage 1/2") {
		t.Fatalf("unexpected batch progress text: %q", task.ProgressText)
	}
}

func TestTaskStorePersistsBatchAndResumeFields(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna_tasks.json")
	ts := NewTaskStore(storePath)

	orig := TaskStatus{
		ID:            "jasna_batch_store",
		Session:       "g4",
		TabID:         "jasna_jasna_batch_store",
		Mode:          "run",
		Model:         "ltx-undistilled",
		InputSource:   "batch",
		InputPaths:    []string{"/content/a.mp4", "/content/b.mp4"},
		InputDir:      "",
		OutputDir:     "/content/out",
		OutputPattern: "{original}-LTX",
		WorkDir:       "/root/.jasna-web/tasks/jasna_batch_store",
		TotalItems:    2,
		ResumeCount:   2,
		Stage:         "failed",
		Progress:      50,
		CreatedAt:     "2026-12-01T10:00:00Z",
		StartedAt:     "2026-12-01T10:00:05Z",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/a.mp4", OutputPath: "/content/out/a-LTX.mp4", Stage: "succeeded", Progress: 100},
			{Index: 1, InputPath: "/content/b.mp4", OutputPath: "/content/out/b-LTX.mp4", Stage: "failed", Progress: 20, Error: "interrupted"},
		},
	}
	ts.Upsert(orig)

	reloaded := NewTaskStore(storePath)
	merged := reloaded.MergeSessionTasks("g4", []TaskStatus{{
		ID:       "jasna_batch_store",
		Session:  "g4",
		Stage:    "failed",
		Progress: 50,
	}}, time.Now())
	if len(merged) != 1 {
		t.Fatalf("expected 1 merged task, got %d", len(merged))
	}
	got := merged[0]
	if got.WorkDir != orig.WorkDir || got.ResumeCount != 2 || got.TotalItems != 2 || len(got.Items) != 2 || len(got.InputPaths) != 2 {
		t.Fatalf("expected batch/resume metadata preserved on merge, got %+v", got)
	}
	if got.OutputDir != "/content/out" || got.OutputPattern != "{original}-LTX" {
		t.Fatalf("expected output_dir and output_pattern preserved, got dir=%q pat=%q", got.OutputDir, got.OutputPattern)
	}
}

func TestTaskStoreMarkCancelledSetsResumableAndItems(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna_tasks.json")
	ts := NewTaskStore(storePath)

	ts.Upsert(TaskStatus{
		ID:          "jasna_aa11bb22",
		Session:     "g4",
		TabID:       "jasna_aa11bb22",
		Mode:        "run",
		Model:       "ltx-undistilled",
		InputSource: "batch",
		Stage:       "processing",
		TmuxAlive:   true,
		TotalItems:  3,
		CreatedAt:   "2026-12-01T10:00:00Z",
		StartedAt:   "2026-12-01T10:00:05Z",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/1.mp4", Stage: "succeeded", Progress: 100},
			{Index: 1, InputPath: "/content/2.mp4", Stage: "processing", Progress: 40},
			{Index: 2, InputPath: "/content/3.mp4", Stage: "pending", Progress: 0},
		},
	})
	ts.Upsert(TaskStatus{
		ID:        "jasna_cc33dd44",
		Session:   "g4",
		Stage:     "processing",
		LocalOnly: true,
		CreatedAt: "2026-12-01T09:00:00Z",
	})

	now := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)
	ts.MarkCancelled("g4", "jasna_aa11bb22", now)
	ts.MarkCancelled("g4", "jasna_cc33dd44", now)

	reloaded := NewTaskStore(storePath)
	merged := reloaded.MergeSessionTasks("g4", []TaskStatus{
		{
			ID:             "jasna_aa11bb22",
			Session:        "g4",
			Stage:          "cancelled",
			Resumable:      true,
			CompletedItems: 1,
			FailedItems:    1,
			Items: []TaskItemStatus{
				{Index: 0, InputPath: "/content/1.mp4", Stage: "succeeded", Progress: 100},
				{Index: 1, InputPath: "/content/2.mp4", Stage: "cancelled", Progress: 40, Error: "用户手动取消"},
				{Index: 2, InputPath: "/content/3.mp4", Stage: "pending", Progress: 0},
			},
		},
	}, now)

	if len(merged) != 2 {
		t.Fatalf("expected 2 merged tasks, got %d", len(merged))
	}
	got := merged[0]
	if got.ID != "jasna_aa11bb22" || got.Stage != "cancelled" || got.TmuxAlive || !got.Resumable {
		t.Fatalf("unexpected cancelled task state: %+v", got)
	}
	if got.CompletedItems != 1 || got.FailedItems != 1 || got.Items[1].Stage != "cancelled" {
		t.Fatalf("expected item 1 cancelled and counts 1/1, got completed=%d failed=%d items=%+v", got.CompletedItems, got.FailedItems, got.Items)
	}

	localArchive := merged[1]
	if localArchive.ID != "jasna_cc33dd44" || !localArchive.LocalOnly || localArchive.Resumable {
		t.Fatalf("expected local_only task not resumable after cancel, got %+v", localArchive)
	}
}

func TestCancelAndResumeTaskScripts(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "queue-resume") {
				return colab.RunResult{
					Stdout: resumeSentinel + `{"id":"jasna_deadbeef","tab_id":"jasna_deadbeef","tmux_session":"cw_jasna_deadbeef","session":"g4","mode":"run","model":"ltx-undistilled","stage":"queued","resume_count":1,"tmux_alive":true,"resumable":false}` + "\n",
				}, nil
			}
			if strings.Contains(script, "task-cancel") {
				return colab.RunResult{Stdout: "__CANCEL_OK__\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.taskStore.Upsert(TaskStatus{
		ID:          "jasna_deadbeef",
		TabID:       "jasna_deadbeef",
		TmuxSession: "cw_jasna_deadbeef",
		Session:     "g4",
		Mode:        "run",
		Model:       "ltx-undistilled",
		Stage:       "processing",
		TmuxAlive:   true,
	})

	if err := mgr.CancelTask(context.Background(), "g4", "jasna_deadbeef"); err != nil {
		t.Fatalf("CancelTask failed: %v", err)
	}
	foundCancel := false
	for _, s := range runner.snapshotScripts() {
		if strings.Contains(s, workerRemotePath) && strings.Contains(s, "task-cancel") && strings.Contains(s, "jasna_deadbeef") {
			foundCancel = true
			break
		}
	}
	if !foundCancel {
		t.Fatalf("expected CancelTask to invoke worker task-cancel for jasna_deadbeef")
	}

	resumed, err := mgr.ResumeTask(context.Background(), "g4", "jasna_deadbeef")
	if err != nil {
		t.Fatalf("ResumeTask failed: %v", err)
	}
	if resumed.Stage != "queued" || resumed.ResumeCount != 1 || !resumed.TmuxAlive || resumed.Resumable {
		t.Fatalf("unexpected resumed task status: %+v", resumed)
	}
	foundResume := false
	for _, s := range runner.snapshotScripts() {
		if strings.Contains(s, workerRemotePath) && strings.Contains(s, "queue-resume") && strings.Contains(s, "jasna_deadbeef") {
			foundResume = true
			break
		}
	}
	if !foundResume {
		t.Fatalf("expected ResumeTask to invoke worker queue-resume for jasna_deadbeef")
	}
}

type overviewCacheRunner struct {
	calls atomic.Int32
}

func (r *overviewCacheRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *overviewCacheRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *overviewCacheRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	raw, _ := io.ReadAll(opts.Stdin)
	if strings.Contains(string(raw), workerReadySentinel) {
		return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
	}
	r.calls.Add(1)
	return colab.RunResult{
		Stdout: overviewSentinel + `{"env":{"activated":true,"worker_ready":true,"jasna_installed":true,"rclone_configured":true},"tasks":[],"tmux_sessions":[]}` + "\n",
	}, nil
}

func (r *overviewCacheRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestOverviewCacheAndInvalidateSession(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &overviewCacheRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ctx := context.Background()
	ov1, err := mgr.GetOverview(ctx, "g4")
	if err != nil || !ov1.Env.Activated {
		t.Fatalf("unexpected initial GetOverview: ov=%+v err=%v", ov1, err)
	}
	if runner.calls.Load() != 1 {
		t.Fatalf("expected 1 probe call on initial GetOverview, got %d", runner.calls.Load())
	}

	// Second non-forced GetOverview within TTL must return cached snapshot without new probe.
	ov2, err := mgr.GetOverview(ctx, "g4")
	if err != nil || !ov2.Env.Activated {
		t.Fatalf("unexpected cached GetOverview: ov=%+v err=%v", ov2, err)
	}
	if runner.calls.Load() != 1 {
		t.Fatalf("expected cache hit on second GetOverview, got %d calls", runner.calls.Load())
	}

	// force=true bypasses cache.
	if _, err := mgr.GetOverviewWithOptions(ctx, "g4", true); err != nil {
		t.Fatalf("unexpected forced GetOverview error: %v", err)
	}
	if runner.calls.Load() != 2 {
		t.Fatalf("expected forced GetOverview to invoke probe (calls=2), got %d", runner.calls.Load())
	}

	// InvalidateSession purges cached snapshot.
	mgr.InvalidateSession("g4")
	if _, err := mgr.GetOverview(ctx, "g4"); err != nil {
		t.Fatalf("unexpected GetOverview after InvalidateSession: %v", err)
	}
	if runner.calls.Load() != 3 {
		t.Fatalf("expected GetOverview after InvalidateSession to re-probe (calls=3), got %d", runner.calls.Load())
	}
}

func TestWaitingStageParsingAndTiming(t *testing.T) {
	pct, detail, needsConfirm, _ := ParseTaskProgressFromLog("waiting", "run", "none", "some stale log")
	if pct != 0 || needsConfirm || !strings.Contains(detail, "等待排队中") {
		t.Fatalf("unexpected waiting progress parse: pct=%v detail=%q needsConfirm=%v", pct, detail, needsConfirm)
	}

	task := TaskStatus{
		ID:          "jasna_wait_01",
		Session:     "g4",
		Mode:        "run",
		Model:       "ltx-undistilled",
		InputSource: "remote",
		AutoUpload:  true,
		Stage:       "waiting",
		CreatedAt:   "2026-12-01T09:00:00Z",
		QueuedAt:    "2026-12-01T09:00:00Z",
	}
	stages := BuildTaskStages(&task, "")
	if len(stages) != 5 || stages[0].Status != "pending" || stages[1].Status != "pending" || stages[2].Status != "pending" || stages[3].Status != "pending" || stages[4].Status != "pending" {
		t.Fatalf("expected 5 pending LTX stages (scanning, encoding, denoising, exporting, uploading) for waiting task, got %+v", stages)
	}

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	EnrichTaskTiming(&task, now)
	if task.StartedAt != "" || task.DurationSec != 0 {
		t.Fatalf("expected waiting task not to backfill started_at or accrue duration, got started=%q dur=%d", task.StartedAt, task.DurationSec)
	}

	// Resuming a previously started failed task into waiting must keep StartedAt empty and preserve QueuedAt.
	ts := NewTaskStore("")
	ts.Upsert(TaskStatus{
		ID:        "jasna_wait_02",
		Session:   "g4",
		Stage:     "failed",
		CreatedAt: "2026-12-01T08:00:00Z",
		StartedAt: "2026-12-01T08:01:00Z",
	})
	merged := ts.MergeSessionTasks("g4", []TaskStatus{{
		ID:        "jasna_wait_02",
		Session:   "g4",
		Stage:     "waiting",
		CreatedAt: "2026-12-01T08:00:00Z",
		QueuedAt:  "2026-12-01T09:50:00Z",
	}}, now)
	if len(merged) != 1 || merged[0].StartedAt != "" || merged[0].DurationSec != 0 || merged[0].QueuedAt != "2026-12-01T09:50:00Z" {
		t.Fatalf("expected waiting merge to clear started_at and keep duration=0, got %+v", merged)
	}
}

func TestOverviewRecomputeStatsAndQueuePosition(t *testing.T) {
	ov := &DeviceOverview{
		Tasks: []TaskStatus{
			{ID: "jasna_done", Stage: "succeeded"},
			{ID: "jasna_w2", Stage: "waiting", QueuedAt: "2026-12-01T10:02:00Z"},
			{ID: "jasna_run1", Stage: "processing"},
			{ID: "jasna_w1", Stage: "waiting", QueuedAt: "2026-12-01T10:01:00Z"},
			{ID: "jasna_local_w", Stage: "waiting", LocalOnly: true, QueuedAt: "2026-12-01T09:00:00Z"},
		},
	}
	recomputeOverviewTaskStats(ov, 3)

	if ov.ActiveTaskCount != 1 || ov.ActiveTask == nil || ov.ActiveTask.ID != "jasna_run1" {
		t.Fatalf("expected ActiveTaskCount=1 with jasna_run1, got count=%d active=%+v", ov.ActiveTaskCount, ov.ActiveTask)
	}
	if ov.WaitingTaskCount != 2 {
		t.Fatalf("expected WaitingTaskCount=2 (excluding local_only), got %d", ov.WaitingTaskCount)
	}
	if ov.Env.ProcessLocked {
		t.Fatalf("expected ProcessLocked=false at 1/3")
	}

	posByID := map[string]int{}
	for _, tk := range ov.Tasks {
		posByID[tk.ID] = tk.QueuePosition
	}
	if posByID["jasna_w1"] != 1 || posByID["jasna_w2"] != 2 || posByID["jasna_local_w"] != 0 || posByID["jasna_run1"] != 0 {
		t.Fatalf("unexpected FIFO queue positions: %+v", posByID)
	}

	// Verify explicit QueueOrder takes precedence over QueuedAt while QueueOrder==0 keeps FIFO timestamp ordering.
	ov.Tasks[1].QueueOrder = 1
	ov.Tasks[3].QueueOrder = 2
	recomputeOverviewTaskStats(ov, 3)
	posByID = map[string]int{}
	for _, tk := range ov.Tasks {
		posByID[tk.ID] = tk.QueuePosition
	}
	if posByID["jasna_w2"] != 1 || posByID["jasna_w1"] != 2 {
		t.Fatalf("expected explicit QueueOrder to place jasna_w2 first and jasna_w1 second, got %+v", posByID)
	}

	// Verify uploading does NOT increment ActiveTaskCount or trigger ProcessLocked, while a 3rd compute task does.
	ov.Tasks = append(ov.Tasks,
		TaskStatus{ID: "jasna_up1", Stage: "uploading"},
		TaskStatus{ID: "jasna_run2", Stage: "queued"},
		TaskStatus{ID: "jasna_run3", Stage: "exporting"},
	)
	recomputeOverviewTaskStats(ov, 3)
	if ov.ActiveTaskCount != 3 || !ov.Env.ProcessLocked {
		t.Fatalf("expected ActiveTaskCount=3 and ProcessLocked=true (excluding uploading), got count=%d locked=%v", ov.ActiveTaskCount, ov.Env.ProcessLocked)
	}

	// Verify upload-only overview keeps ActiveTask non-nil and session activity busy while ActiveTaskCount==0.
	uploadOnlyOv := &DeviceOverview{
		Tasks: []TaskStatus{{ID: "jasna_up_only", Stage: "uploading"}},
	}
	recomputeOverviewTaskStats(uploadOnlyOv, 1)
	if uploadOnlyOv.ActiveTaskCount != 0 || uploadOnlyOv.Env.ProcessLocked || uploadOnlyOv.ActiveTask == nil || uploadOnlyOv.ActiveTask.ID != "jasna_up_only" {
		t.Fatalf("expected upload-only overview ActiveTaskCount=0, ProcessLocked=false, ActiveTask=jasna_up_only, got %+v", uploadOnlyOv)
	}
	mgr := NewManager(&spyRunner{}, nil, nil, nil)
	defer mgr.Shutdown()
	mgr.mu.Lock()
	mgr.overviewCache["sess_upload_only"] = overviewCacheEntry{fetchedAt: time.Now(), data: uploadOnlyOv}
	summary := mgr.computeSessionActivityLocked("sess_upload_only")
	mgr.mu.Unlock()
	if !summary.Busy || summary.Label != "Jasna 上传中" {
		t.Fatalf("expected Busy=true with label 'Jasna 上传中' during upload, got %+v", summary)
	}
}

type queueFlowRunner struct{}

func (r *queueFlowRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *queueFlowRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *queueFlowRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	scriptBytes, _ := io.ReadAll(opts.Stdin)
	script := string(scriptBytes)
	switch {
	case strings.Contains(script, workerReadySentinel):
		return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
	case strings.Contains(script, "task-submit"):
		return colab.RunResult{
			Stdout: submitSentinel + `{"id":"jasna_aaaabbbb","tab_id":"jasna_aaaabbbb","tmux_session":"cw_jasna_aaaabbbb","session":"g4","mode":"run","model":"ltx-undistilled","input_source":"remote","input_path":"/content/a.mp4","stage":"waiting","queued_at":"2026-12-01T10:00:00Z","created_at":"2026-12-01T10:00:00Z","tmux_alive":false}` + "\n",
		}, nil
	case strings.Contains(script, "queue-start"):
		return colab.RunResult{
			Stdout: startSentinel + `{"id":"jasna_aaaabbbb","tab_id":"jasna_aaaabbbb","tmux_session":"cw_jasna_aaaabbbb","session":"g4","mode":"run","model":"ltx-undistilled","input_source":"remote","input_path":"/content/a.mp4","stage":"queued","started_at":"2026-12-01T10:01:00Z","created_at":"2026-12-01T10:00:00Z","tmux_alive":true}` + "\n",
		}, nil
	case strings.Contains(script, "queue-reorder"):
		return colab.RunResult{
			Stdout: reorderSentinel + `["jasna_bbbbcccc","jasna_aaaabbbb"]` + "\n",
		}, nil
	case strings.Contains(script, "overview"):
		return colab.RunResult{
			Stdout: overviewSentinel + `{"env":{"activated":true,"worker_ready":true,"jasna_installed":true,"rclone_configured":true},"tasks":[],"tmux_sessions":[]}` + "\n",
		}, nil
	default:
		return colab.RunResult{}, nil
	}
}

func (r *queueFlowRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestSubmitAndStartWaitingTaskFlow(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &queueFlowRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ctx := context.Background()
	sub, err := mgr.SubmitTask(ctx, "g4", SubmitTaskRequest{
		Mode:        "run",
		InputSource: "remote",
		InputPath:   "/content/a.mp4",
		Model:       "ltx-undistilled",
	})
	if err != nil {
		t.Fatalf("SubmitTask failed: %v", err)
	}
	if sub.Stage != "waiting" || sub.TmuxAlive || sub.DurationSec != 0 {
		t.Fatalf("expected busy submit to stay waiting without tmux or duration, got %+v", sub)
	}

	started, err := mgr.StartTask(ctx, "g4", "jasna_aaaabbbb")
	if err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}
	if started.Stage != "queued" || !started.TmuxAlive {
		t.Fatalf("expected StartTask to transition task to queued with tmux_alive=true, got %+v", started)
	}

	if _, err := mgr.StartTask(ctx, "g4", "bad-id"); err == nil {
		t.Fatalf("expected invalid task ID to be rejected by StartTask")
	}
}

func TestReorderWaitingTasksFlow(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &queueFlowRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ctx := context.Background()
	ordered, err := mgr.ReorderWaitingTasks(ctx, "g4", []string{"jasna_bbbbcccc", "jasna_aaaabbbb", "jasna_bbbbcccc"})
	if err != nil {
		t.Fatalf("ReorderWaitingTasks failed: %v", err)
	}
	if len(ordered) != 2 || ordered[0] != "jasna_bbbbcccc" || ordered[1] != "jasna_aaaabbbb" {
		t.Fatalf("unexpected reordered result: %v", ordered)
	}

	if _, err := mgr.ReorderWaitingTasks(ctx, "g4", nil); err == nil {
		t.Fatalf("expected empty task_ids to be rejected")
	}
	if _, err := mgr.ReorderWaitingTasks(ctx, "g4", []string{"bad-id"}); err == nil {
		t.Fatalf("expected invalid task ID to be rejected")
	}
}

func TestTaskStoreStripsLegacyDownloadingAndBatchExportProgress(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna_legacy.json")
	ts := NewTaskStore(storePath)
	ts.Upsert(TaskStatus{
		ID:      "jasna_legacy01",
		Session: "g4",
		Stage:   "succeeded",
		Stages: []StageStep{
			{Key: "downloading", Label: "下载视频", Status: "done", Progress: 100},
			{Key: "processing", Label: "推理修复", Status: "done", Progress: 100},
			{Key: "exporting", Label: "编码导出", Status: "done", Progress: 100},
		},
	})

	reloaded := NewTaskStore(storePath)
	merged := reloaded.MergeSessionTasks("g4", nil, time.Now())
	if len(merged) != 1 {
		t.Fatalf("expected 1 persisted task, got %d", len(merged))
	}
	for _, st := range merged[0].Stages {
		if st.Key == "downloading" {
			t.Fatalf("expected legacy downloading badge stripped on reload, got %+v", merged[0].Stages)
		}
	}

	batch := TaskStatus{
		ID:               "jasna_batch_exp",
		InputSource:      "batch",
		Stage:            "exporting",
		TotalItems:       1,
		CurrentItemIndex: 0,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/clip1.mp4", Stage: "processing", Progress: 70},
		},
	}
	ComputeBatchProgress(&batch, 22, "44/200")
	if batch.Items[0].Stage != "exporting" || batch.Items[0].Progress <= 70 {
		t.Fatalf("expected batch item promoted to exporting with monotonic progress > 70, got %+v", batch.Items[0])
	}
}

func TestComputeBatchProgressPromotesPendingDirItem(t *testing.T) {
	// 1. Dir task in processing promotes active pending item -> processing, keeping subsequent items pending.
	dirProc := TaskStatus{
		ID:               "jasna_dir_proc",
		InputSource:      "dir",
		Stage:            "processing",
		TotalItems:       2,
		CurrentItemIndex: 0,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/in/a.mp4", Stage: "pending", Progress: 0},
			{Index: 1, InputPath: "/content/in/b.mp4", Stage: "pending", Progress: 0},
		},
	}
	ComputeBatchProgress(&dirProc, 50, "子阶段 2/2 AI 推理修复 (50%)")
	if dirProc.Items[0].Stage != "processing" || dirProc.Items[0].Progress != 35 {
		t.Fatalf("expected item 0 promoted to processing at 35%%, got %+v", dirProc.Items[0])
	}
	if dirProc.Items[1].Stage != "pending" || dirProc.Items[1].Progress != 0 {
		t.Fatalf("expected item 1 to stay pending at 0%%, got %+v", dirProc.Items[1])
	}

	// 2. Dir task in exporting promotes active pending item -> exporting with monotonic progress > 70.
	dirExp := TaskStatus{
		ID:               "jasna_dir_exp",
		InputSource:      "dir",
		Stage:            "exporting",
		TotalItems:       2,
		CurrentItemIndex: 0,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/in/a.mp4", Stage: "pending", Progress: 0},
			{Index: 1, InputPath: "/content/in/b.mp4", Stage: "pending", Progress: 0},
		},
	}
	ComputeBatchProgress(&dirExp, 62, "219644/355656")
	if dirExp.Items[0].Stage != "exporting" || dirExp.Items[0].Progress <= 70 {
		t.Fatalf("expected item 0 promoted to exporting with progress > 70, got %+v", dirExp.Items[0])
	}
	if dirExp.Items[1].Stage != "pending" {
		t.Fatalf("expected item 1 to stay pending, got %+v", dirExp.Items[1])
	}

	// 3. Waiting task leaves items pending.
	dirWait := TaskStatus{
		ID:               "jasna_dir_wait",
		InputSource:      "dir",
		Stage:            "waiting",
		TotalItems:       1,
		CurrentItemIndex: 0,
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/in/a.mp4", Stage: "pending", Progress: 0},
		},
	}
	ComputeBatchProgress(&dirWait, 0, "")
	if dirWait.Items[0].Stage != "pending" {
		t.Fatalf("expected waiting task item to stay pending, got %+v", dirWait.Items[0])
	}
}

func TestLTXScreenshotRegressionAndStageLifecycle(t *testing.T) {
	// 1. Exact screenshot regression: LTX 2/4 encode at 93% must stay in `encoding`, NEVER jump to `exporting`
	screenshotLog := "=== [COLAB_STAGE:processing] ===\n" +
		"[2026-12-01 15:40:09] 开始正式处理，日志：/content/jasna-output/.jasna-work/abc/latest.log\n" +
		"LTX 1/4 scan: 100%|██████████| 355656/355656 [08:10<00:00, 725.10frame/s]\n" +
		"LTX 2/4 encode: 93%|█████████▎| 330700/355656 [23:48<01:43, 240.93frame/s, run 8:26:12 left]\n"

	effStage, pct, detail, _, _ := ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", screenshotLog)
	if effStage != "encoding" || pct != 93 || !strings.Contains(detail, "330700/355656") || !strings.Contains(detail, "240.93frame/s") {
		t.Fatalf("expected LTX 2/4 encode at 93%% in encoding stage, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	task := &TaskStatus{
		ID:               "jasna_639a8cd4",
		Mode:             "run",
		Model:            "ltx-undistilled",
		InputSource:      "dir",
		AutoUpload:       true,
		Stage:            effStage,
		LastStage:        effStage,
		TotalItems:       3,
		CurrentItemIndex: 0,
		CurrentItemName:  "YRZ-042.mp4",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/content/in/YRZ-042.mp4", Stage: "processing", Progress: 0},
			{Index: 1, InputPath: "/content/in/hmn-242.mp4", Stage: "pending", Progress: 0},
			{Index: 2, InputPath: "/content/in/sdam-8303.mp4", Stage: "pending", Progress: 0},
		},
	}
	ComputeBatchProgress(task, pct, detail)
	if task.Items[0].Stage != "encoding" || task.Items[0].Progress != 17.3 {
		t.Fatalf("expected item 0 stage=encoding progress=17.3%%, got %+v", task.Items[0])
	}
	if task.Progress != 5.8 {
		t.Fatalf("expected 3-item batch progress=5.8%%, got %v", task.Progress)
	}
	stages := BuildTaskStages(task, screenshotLog)
	if len(stages) != 5 ||
		stages[0].Key != "scanning" || stages[0].Status != "done" ||
		stages[1].Key != "encoding" || stages[1].Status != "active" ||
		stages[2].Key != "denoising" || stages[2].Status != "pending" ||
		stages[3].Key != "exporting" || stages[3].Status != "pending" ||
		stages[4].Key != "uploading" || stages[4].Status != "pending" {
		t.Fatalf("unexpected LTX stepper during encoding: %+v", stages)
	}

	// 2. Full LTX 4-stage lifecycle: scan -> encode -> denoise (both step/s and s/step) -> compose (exporting)
	denoiseStepPerSec := screenshotLog + "LTX 3/4 denoise: 12%|█▏        | 600/5000 [09:30<1:10:00, 1.04step/s, run 1:05:00 left]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", denoiseStepPerSec)
	if effStage != "denoising" || pct != 12 {
		t.Fatalf("expected denoise with step/s at 12%%, got stage=%q pct=%v", effStage, pct)
	}

	denoiseSecPerStep := screenshotLog + "LTX 3/4 denoise: 50%|█████     | 2536/5072 [1:32:00<1:32:00, 2.19s/step, run 2:55:31 left]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", denoiseSecPerStep)
	if effStage != "denoising" || pct != 50 {
		t.Fatalf("expected denoise with s/step at 50%%, got stage=%q pct=%v", effStage, pct)
	}

	composeLog := denoiseSecPerStep + "LTX 4/4 compose: 39%|███▉      | 91852/235518 [12:10<19:01, 125.80frame/s, run 19:01 left]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", composeLog)
	if effStage != "exporting" || pct != 39 || !strings.Contains(detail, "91852/235518") {
		t.Fatalf("expected LTX 4/4 compose -> exporting 39%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 3. Directory batch Video #1 export completion -> Video #2 scan resets cleanly back to scanning
	dirBatchTransitionLog := composeLog +
		"LTX 4/4 compose: 100%|██████████| 235518/235518 [31:00<00:00, 126.60frame/s]\n" +
		"[jasna-batch] 视频导出完成: /content/out/clip1-LTX.mp4\n" +
		"LTX 1/4 scan: 12%|█▏        | 1200/10000 [00:02<00:15, 550.00frame/s]\n"
	effStage, pct, detail, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", dirBatchTransitionLog)
	if effStage != "scanning" || pct != 12 || !strings.Contains(detail, "1200/10000") {
		t.Fatalf("expected video #2 after [jasna-batch] 视频导出完成 to reset to scanning 12%%, got stage=%q pct=%v detail=%q", effStage, pct, detail)
	}

	// 4. Generic / BasicVSR++ must NOT blindly jump to exporting on a second unlabeled tqdm bar
	noBlindJumpLog := "Detecting: 100%|██████████| 100/100 [00:05<00:00]\n" +
		"Restoring: 100%|██████████| 100/100 [00:40<00:00]\n" +
		" 10%|█         | 10/100 [00:02<00:18]\n"
	effStage, _, _, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "basicvsrpp", "none", noBlindJumpLog)
	if effStage != "processing" {
		t.Fatalf("expected generic second bar without export keyword to stay in processing, got %q", effStage)
	}

	// 5. Startup CLI flags / noise must never trigger false exporting or denoising
	noiseLog := "Args: --restoration-model-name ltx-undistilled --vae-encoder auto --post-export-video-command touch\n" +
		"[colab-web] 开始处理: /content/remux.mp4 -> /content/remux-LTX.mp4\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", noiseLog)
	if effStage != "processing" || pct != 0 {
		t.Fatalf("expected noise-only startup log to remain in processing 0%%, got stage=%q pct=%v", effStage, pct)
	}
}

func TestLTXTrialEightStageTwoRoundLifecycle(t *testing.T) {
	baseTrial := func(stage string, pct float64, text string) *TaskStatus {
		return &TaskStatus{
			ID:              "jasna_trial8",
			Mode:            "trial",
			Model:           "ltx-undistilled",
			InputSource:     "rclone",
			InputRclonePath: "gdrive:/in/sample.mp4",
			Stage:           stage,
			LastStage:       stage,
			Progress:        pct,
			ProgressText:    text,
		}
	}

	// Round 1: LTX speed test 1/4..4/4 -> SpeedTest=true for active/done LTX steps, downloading stays non-test, badge count fixed at 5
	r1ScanLog := "=== [COLAB_STAGE:downloading] ===\nTransferred: 1 GiB / 1 GiB, 100%\n=== [COLAB_STAGE:processing] ===\n" +
		"LTX speed test 1/4 scan: 40%|████      | 400/1000 [00:02<00:03, 200.00frame/s]\n"
	effStage, pct, _, _, _ := ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r1ScanLog)
	if effStage != "scanning" || pct != 40 {
		t.Fatalf("Round 1 scan expected scanning 40%%, got %q %v", effStage, pct)
	}
	stages := BuildTaskStages(baseTrial(effStage, pct, ""), r1ScanLog)
	if len(stages) != 5 || stages[0].Key != "downloading" || stages[0].SpeedTest ||
		stages[1].Key != "scanning" || stages[1].Status != "active" || !stages[1].SpeedTest ||
		stages[2].SpeedTest || stages[3].SpeedTest || stages[4].SpeedTest {
		t.Fatalf("unexpected Round 1 scan stages: %+v", stages)
	}

	r1EncodeLog := r1ScanLog +
		"LTX speed test 1/4 scan: 100%|██████████| 1000/1000\n" +
		"LTX speed test 2/4 encode: 55%|█████▌    | 550/1000 [00:05<00:04, 110.00frame/s]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r1EncodeLog)
	if effStage != "encoding" || pct != 55 {
		t.Fatalf("Round 1 encode expected encoding 55%%, got %q %v", effStage, pct)
	}
	stages = BuildTaskStages(baseTrial(effStage, pct, ""), r1EncodeLog)
	if !stages[1].SpeedTest || stages[1].Status != "done" ||
		!stages[2].SpeedTest || stages[2].Status != "active" ||
		stages[3].SpeedTest || stages[4].SpeedTest {
		t.Fatalf("unexpected Round 1 encode stages: %+v", stages)
	}

	r1DenoiseLog := r1EncodeLog +
		"LTX speed test 2/4 encode: 100%|██████████| 1000/1000\n" +
		"LTX speed test 3/4 denoise: 70%|███████   | 70/100 [00:10<00:04, 7.00step/s]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r1DenoiseLog)
	if effStage != "denoising" || pct != 70 {
		t.Fatalf("Round 1 denoise expected denoising 70%%, got %q %v", effStage, pct)
	}
	stages = BuildTaskStages(baseTrial(effStage, pct, ""), r1DenoiseLog)
	if !stages[1].SpeedTest || !stages[2].SpeedTest || !stages[3].SpeedTest || stages[3].Label != "AI 修复" || stages[4].SpeedTest {
		t.Fatalf("unexpected Round 1 denoise stages: %+v", stages)
	}

	r1ComposeLog := r1DenoiseLog +
		"LTX speed test 3/4 denoise: 100%|██████████| 100/100\n" +
		"LTX speed test 4/4 compose: 60%|██████    | 600/1000 [00:03<00:02, 200.00frame/s]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r1ComposeLog)
	if effStage != "exporting" || pct != 60 {
		t.Fatalf("Round 1 compose expected exporting 60%%, got %q %v", effStage, pct)
	}
	stages = BuildTaskStages(baseTrial(effStage, pct, ""), r1ComposeLog)
	if len(stages) != 5 || !stages[4].SpeedTest || stages[4].Status != "active" || stages[4].Label != "合成导出" {
		t.Fatalf("unexpected Round 1 compose stages: %+v", stages)
	}

	// Transition Round 1 -> Round 2 (including repeated tmux processing banner replay must NOT regress back to Round 1 compose)
	r2ScanLog := r1ComposeLog +
		"LTX speed test 4/4 compose: 100%|██████████| 1000/1000\n" +
		"=== [COLAB_STAGE:processing] ===\n" +
		"LTX 1/4 scan: 20%|██        | 200/1000 [00:01<00:04, 200.00frame/s]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r2ScanLog)
	if effStage != "scanning" || pct != 20 {
		t.Fatalf("Round 2 scan transition expected scanning 20%%, got %q %v", effStage, pct)
	}
	stages = BuildTaskStages(baseTrial(effStage, pct, ""), r2ScanLog)
	if len(stages) != 5 ||
		stages[1].Status != "active" || stages[1].SpeedTest ||
		stages[2].Status != "pending" || stages[2].SpeedTest ||
		stages[3].Status != "pending" || stages[4].Status != "pending" {
		t.Fatalf("expected Round 2 reset to scanning active (non-test) and downstream pending, got %+v", stages)
	}

	// Exact user screenshot scenario: Round 2 LTX 3/4 denoise at 88%
	r2DenoiseLog := r2ScanLog +
		"LTX 1/4 scan: 100%|██████████| 1000/1000\n" +
		"LTX 2/4 encode: 100%|██████████| 1000/1000\n" +
		"LTX 3/4 denoise: 88%|████████▊ | 8517/9675 [53:07<12:35, 1.53step/s, run 15:52 left]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r2DenoiseLog)
	if effStage != "denoising" || pct != 88 {
		t.Fatalf("Round 2 denoise expected denoising 88%%, got %q %v", effStage, pct)
	}
	stages = BuildTaskStages(baseTrial(effStage, pct, ""), r2DenoiseLog)
	if stages[3].Key != "denoising" || stages[3].Label != "AI 修复" || stages[3].Status != "active" || stages[3].SpeedTest ||
		stages[4].Key != "exporting" || stages[4].Status != "pending" {
		t.Fatalf("unexpected Round 2 denoise stages: %+v", stages)
	}

	// Round 2 & formal mode LTX speed 4/4 compose: qualifier "speed" without "test" is NOT speed_test
	r2ComposeLog := r2DenoiseLog +
		"LTX 3/4 denoise: 100%|██████████| 9675/9675\n" +
		"LTX speed 4/4 compose: 65%|██████▌   | 650/1000 [00:04<00:02, 160.00frame/s]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", r2ComposeLog)
	if effStage != "exporting" || pct != 65 {
		t.Fatalf("Round 2 compose expected exporting 65%%, got %q %v", effStage, pct)
	}
	stages = BuildTaskStages(baseTrial(effStage, pct, ""), r2ComposeLog)
	if stages[4].Key != "exporting" || stages[4].Status != "active" || stages[4].SpeedTest {
		t.Fatalf("expected LTX speed 4/4 compose to be non-test exporting active, got %+v", stages[4])
	}

	formalComposeLog := "=== [COLAB_STAGE:processing] ===\nLTX 3/4 denoise: 100%|██| 100/100\nLTX speed 4/4 compose: 42%|████▏     | 420/1000 [00:03<00:04]\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", formalComposeLog)
	if effStage != "exporting" || pct != 42 {
		t.Fatalf("Formal LTX speed 4/4 compose expected exporting 42%%, got %q %v", effStage, pct)
	}
	formalStages := BuildTaskStages(&TaskStatus{
		ID:        "jasna_formal4",
		Mode:      "run",
		Model:     "ltx-undistilled",
		Stage:     effStage,
		LastStage: effStage,
		Progress:  pct,
	}, formalComposeLog)
	if len(formalStages) != 4 || formalStages[3].Key != "exporting" || formalStages[3].Status != "active" || formalStages[3].SpeedTest {
		t.Fatalf("unexpected formal LTX speed 4/4 compose stages: %+v", formalStages)
	}
}

func TestEnsureWorkerDeploysAtomicallyAndCaches(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "hashlib.sha256") {
				return colab.RunResult{Stdout: workerMissingSentinel + "\n"}, nil
			}
			if strings.Contains(script, "gzip.decompress") {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			return colab.RunResult{Stdout: `{"ok":true,"message":"ok"}` + "\n"}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ok, msg, err := mgr.TestUpload(context.Background(), "g4", nil)
	if err != nil || !ok || msg != "ok" {
		t.Fatalf("TestUpload failed: ok=%v msg=%q err=%v", ok, msg, err)
	}
	workerAndUploadScripts := func() []string {
		var out []string
		for _, sc := range runner.snapshotScripts() {
			if strings.Contains(sc, workerMissingSentinel) || strings.Contains(sc, "gzip.decompress") || strings.Contains(sc, "test-upload") {
				out = append(out, sc)
			}
		}
		return out
	}
	scripts1 := workerAndUploadScripts()
	if len(scripts1) != 3 {
		t.Fatalf("expected 3 calls (sha check, atomic upload, test-upload), got %d", len(scripts1))
	}
	uploadScript := scripts1[1]
	for _, needle := range []string{"tempfile.mkstemp", "os.replace(_tmp, _p)", "gzip.decompress"} {
		if !strings.Contains(uploadScript, needle) {
			t.Fatalf("expected worker upload script to contain %q", needle)
		}
	}
	if strings.Contains(uploadScript, `open(_p, "wb")`) {
		t.Fatalf("worker upload must not overwrite target in-place via open(_p, \"wb\")")
	}
	if !strings.Contains(scripts1[2], "test-upload") {
		t.Fatalf("expected 3rd call to invoke test-upload on colab-worker")
	}

	// Subsequent call must reuse cached workerReady without re-checking or re-uploading.
	if _, _, err := mgr.TestUpload(context.Background(), "g4", nil); err != nil {
		t.Fatalf("2nd TestUpload failed: %v", err)
	}
	scripts2 := workerAndUploadScripts()
	if len(scripts2) != 4 {
		t.Fatalf("expected cached workerReady to skip deploy on 2nd call (total 4 calls), got %d", len(scripts2))
	}
}

func TestTestUploadOverrideAndOverviewInvalidation(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "drive_mount"
		c.Jasna.DriveDest = "gdrive:Old"
		c.Jasna.DriveMountDir = "/content/drive/MyDrive/Old"
	}); err != nil {
		t.Fatal(err)
	}

	var capturedStdin string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "test-upload") {
				capturedStdin = script
				return colab.RunResult{Stdout: `{"ok":true,"message":"custom ready"}` + "\n"}, nil
			}
			return colab.RunResult{Stdout: overviewSentinel + `{"env":{"jasna_installed":true,"rclone_configured":true},"tasks":[]}` + "\n"}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.workerReady["g4"] = workerbin.SHA256()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data:      &DeviceOverview{Env: EnvStatus{JasnaInstalled: true, RcloneConfigured: false}},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	ok, msg, err := mgr.TestUpload(context.Background(), "g4", &TestUploadRequest{
		UploadMode:   "rclone",
		DriveDest:    "custom:Jasna/output",
		RcloneConfig: "[custom]\ntype = drive\n",
	})
	if err != nil || !ok || msg != "custom ready" {
		t.Fatalf("unexpected TestUpload override result: ok=%v msg=%q err=%v", ok, msg, err)
	}
	decodedPayload := capturedStdin
	if _, after, ok := strings.Cut(capturedStdin, `_in = base64.b64decode("`); ok {
		if b64Str, _, ok2 := strings.Cut(after, `"`); ok2 {
			if raw, decErr := base64.StdEncoding.DecodeString(b64Str); decErr == nil {
				decodedPayload = string(raw)
			}
		}
	}
	for _, want := range []string{`"upload_mode":"rclone"`, `"drive_dest":"custom:Jasna/output"`, `"rclone_config":"[custom]\ntype = drive\n"`} {
		if !strings.Contains(decodedPayload, want) {
			t.Fatalf("expected worker stdin payload to contain %s, got %s", want, decodedPayload)
		}
	}

	// Verify SSH node proxy env resolution used by TestUpload
	if _, addErr := store.AddSSHNode(config.SSHNodeConfig{
		ID:         "p1",
		Name:       "ProxySSH",
		Host:       "10.0.9.9",
		User:       "root",
		Enabled:    true,
		HTTPProxy:  "http://127.0.0.1:7890",
		HTTPSProxy: "http://127.0.0.1:7891",
		NoProxy:    "localhost,127.0.0.1",
	}); addErr != nil {
		t.Fatal(addErr)
	}
	hp, hsp, np := mgr.sessionNodeProxyEnv("ssh::p1")
	if hp != "http://127.0.0.1:7890" || hsp != "http://127.0.0.1:7891" || np != "localhost,127.0.0.1" {
		t.Fatalf("unexpected sessionNodeProxyEnv(ssh::p1): (%q, %q, %q)", hp, hsp, np)
	}

	mgr.mu.Lock()
	ceAfter := mgr.overviewCache["g4"]
	staleAt := ceAfter.fetchedAt
	rcloneCfgAfter := ceAfter.data.Env.RcloneConfigured
	rcloneInstAfter := ceAfter.data.Env.RcloneInstalled
	mgr.mu.Unlock()
	if !staleAt.IsZero() {
		t.Fatalf("expected overview cache for g4 to be invalidated after TestUpload, got fetchedAt=%v", staleAt)
	}
	if !rcloneCfgAfter || !rcloneInstAfter {
		t.Fatalf("expected TestUpload(ok=true, rclone) to optimistically mark RcloneInstalled & RcloneConfigured true, got installed=%v configured=%v", rcloneInstAfter, rcloneCfgAfter)
	}
}

func TestTestUploadOptimisticallyUpdatesOverviewAndBlocksStaleInflight(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	probeStarted := make(chan struct{})
	releaseFirstProbe := make(chan struct{})
	var probeSeq atomic.Int32

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "test-upload") {
				return colab.RunResult{Stdout: `{"ok":true,"message":"rclone ready"}` + "\n"}, nil
			}
			seq := probeSeq.Add(1)
			if seq == 1 {
				close(probeStarted)
				<-releaseFirstProbe
				return colab.RunResult{Stdout: overviewSentinel + `{"env":{"jasna_installed":true,"rclone_installed":false,"rclone_configured":false},"tasks":[]}` + "\n"}, nil
			}
			return colab.RunResult{Stdout: overviewSentinel + `{"env":{"jasna_installed":true,"rclone_installed":true,"rclone_configured":true},"tasks":[]}` + "\n"}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.workerReady["g4"] = workerbin.SHA256()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data:      &DeviceOverview{Env: EnvStatus{JasnaInstalled: true, RcloneInstalled: false, RcloneConfigured: false}},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	// Start a concurrent force overview probe BEFORE TestUpload completes (epoch 0).
	staleCallDone := make(chan struct{})
	go func() {
		defer close(staleCallDone)
		_, _ = mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	}()

	<-probeStarted

	// Perform TestUpload while the pre-sync probe is still in flight; this bumps overviewEpoch to 1
	// and optimistically sets RcloneInstalled=true, RcloneConfigured=true.
	ok, _, err := mgr.TestUpload(context.Background(), "g4", &TestUploadRequest{
		UploadMode:   "rclone",
		DriveDest:    "gdrive:Jasna/output",
		RcloneConfig: "[gdrive]\ntype = drive\n",
	})
	if err != nil || !ok {
		t.Fatalf("TestUpload failed: ok=%v err=%v", ok, err)
	}

	// Release the pre-sync probe which returns rclone_configured: false; it must NOT overwrite epoch 1 cache.
	close(releaseFirstProbe)
	<-staleCallDone

	mgr.mu.Lock()
	cachedEnv := mgr.overviewCache["g4"].data.Env
	mgr.mu.Unlock()
	if !cachedEnv.RcloneConfigured || !cachedEnv.RcloneInstalled {
		t.Fatalf("expected stale pre-sync probe NOT to overwrite optimistic rclone state, got %+v", cachedEnv)
	}

	// Force-fetching overview afterwards returns fresh post-sync state (rclone_configured: true).
	fresh, err := mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err != nil || fresh == nil || !fresh.Env.RcloneConfigured || !fresh.Env.RcloneInstalled {
		t.Fatalf("expected fresh force GetOverview to report rclone_configured=true, got err=%v ov=%+v", err, fresh)
	}
}

func TestDeleteTask(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	var cmds []string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			cmds = append(cmds, script)
			if strings.Contains(script, "task-delete") {
				return colab.RunResult{Stdout: "__TASK_DELETE_OK__\n"}, nil
			}
			if strings.Contains(script, overviewSentinel) || strings.Contains(script, " overview ") {
				return colab.RunResult{Stdout: overviewSentinel + `{"env":{"jasna_installed":true},"tasks":[]}` + "\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.workerReady["g4"] = workerbin.SHA256()
	mgr.notified["g4:jasna_1234abcd"] = "succeeded"
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Tasks: []TaskStatus{
				{ID: "jasna_1234abcd", Session: "g4", Stage: "succeeded"},
				{ID: "jasna_5678ef01", Session: "g4", Stage: "failed"},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	mgr.taskStore.Upsert(TaskStatus{ID: "jasna_1234abcd", Session: "g4", Stage: "succeeded"})
	mgr.taskStore.Upsert(TaskStatus{ID: "jasna_5678ef01", Session: "g4", Stage: "failed"})

	if err := mgr.DeleteTask(context.Background(), "g4", "deploy"); err == nil {
		t.Fatalf("expected DeleteTask(deploy) to be rejected")
	}

	if err := mgr.DeleteTask(context.Background(), "g4", "jasna_1234abcd"); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}

	// Ensure remote task-delete command was invoked
	foundCmd := false
	for _, s := range cmds {
		if strings.Contains(s, "task-delete") && strings.Contains(s, "jasna_1234abcd") {
			foundCmd = true
			break
		}
	}
	if !foundCmd {
		t.Fatalf("expected worker task-delete invocation, got %v", cmds)
	}

	// Ensure task was removed from TaskStore & overviewCache & notified map
	merged := mgr.taskStore.MergeSessionTasks("g4", nil, time.Now())
	if len(merged) != 1 || merged[0].ID != "jasna_5678ef01" {
		t.Fatalf("expected only jasna_5678ef01 left in taskStore, got %+v", merged)
	}
	mgr.mu.Lock()
	if _, stillNotified := mgr.notified["g4:jasna_1234abcd"]; stillNotified {
		mgr.mu.Unlock()
		t.Fatalf("expected notified key to be deleted")
	}
	cachedTasks := mgr.overviewCache["g4"].data.Tasks
	mgr.mu.Unlock()
	if len(cachedTasks) != 1 || cachedTasks[0].ID != "jasna_5678ef01" {
		t.Fatalf("expected jasna_1234abcd removed from overviewCache, got %+v", cachedTasks)
	}
}

func TestEnsureWorkerDefersUpgradeWhenTasksRunning(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	var uploadCalls atomic.Int32
	busy := true

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerOutdatedSentinel) {
				return colab.RunResult{Stdout: workerOutdatedSentinel + "\n"}, nil
			}
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, workerRemotePath) && strings.Contains(script, "os.replace") {
				if busy {
					return colab.RunResult{Stdout: workerInstallBusySentinel + ":queue.lock held\n"}, nil
				}
				uploadCalls.Add(1)
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "upgrade-worker") {
				return colab.RunResult{
					Stdout: upgradeSentinel + `{"upgraded":true,"worker_version":"1.1.0","message":"ok"}` + "\n",
				}, nil
			}
			if strings.Contains(script, "overview") {
				return colab.RunResult{
					Stdout: overviewSentinel + `{"env":{"worker_ready":true,"worker_version":"1.0.0"},"tasks":[]}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	// 1. While queue.lock is held, GetOverview/ensureWorker must NOT overwrite existing worker binary,
	//    and must surface WorkerUpgradePending=true.
	ov, err := mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err != nil {
		t.Fatalf("GetOverviewWithOptions while worker busy should succeed cleanly, got %v", err)
	}
	if uploadCalls.Load() != 0 {
		t.Fatalf("expected 0 binary overwrites while queue.lock is held, got %d", uploadCalls.Load())
	}
	if !ov.Env.WorkerUpgradePending || ov.Env.WorkerUpgradeBlockedReason == "" {
		t.Fatalf("expected WorkerUpgradePending=true and non-empty blocked reason, got %+v", ov.Env)
	}

	// 2. Explicit UpgradeWorker while queue.lock is held must refuse cleanly without replacing the remote binary.
	if _, err := mgr.UpgradeWorker(context.Background(), "g4"); err == nil {
		t.Fatalf("expected UpgradeWorker to refuse while queue.lock is held")
	}
	if uploadCalls.Load() != 0 {
		t.Fatalf("expected 0 binary overwrites on refused UpgradeWorker, got %d", uploadCalls.Load())
	}

	// 3. Once idle, UpgradeWorker atomically deploys the new binary, runs upgrade-worker, and clears pending state.
	busy = false
	upRes, err := mgr.UpgradeWorker(context.Background(), "g4")
	if err != nil {
		t.Fatalf("expected UpgradeWorker to succeed once idle, got %v", err)
	}
	if uploadCalls.Load() != 1 || !upRes.Upgraded || upRes.WorkerVersion != "1.1.0" {
		t.Fatalf("unexpected upgrade outcome (uploads=%d, res=%+v)", uploadCalls.Load(), upRes)
	}
	mgr.mu.Lock()
	_, stillPending := mgr.workerUpgradePending["g4"]
	cached := mgr.workerReady["g4"]
	mgr.mu.Unlock()
	if stillPending || cached != workerbin.SHA256() {
		t.Fatalf("expected workerUpgradePending cleared and workerReady updated, pending=%v cached=%q", stillPending, cached)
	}
}

func TestEnsureWorkerFirstInstallWhenMissing(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	var uploadCalls atomic.Int32

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerMissingSentinel) {
				return colab.RunResult{Stdout: workerMissingSentinel + "\n"}, nil
			}
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, workerRemotePath) && strings.Contains(script, "os.replace") {
				uploadCalls.Add(1)
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	if err := mgr.ensureWorker(context.Background(), "g4"); err != nil {
		t.Fatalf("expected first-time worker deploy while missing to succeed, got %v", err)
	}
	if uploadCalls.Load() != 1 {
		t.Fatalf("expected 1 atomic upload for missing worker, got %d", uploadCalls.Load())
	}
}

func TestProbeOverviewSanitizesOldWorkerVersionAndDetectsActivation(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerOutdatedSentinel) {
				return colab.RunResult{Stdout: workerOutdatedSentinel + "\n"}, nil
			}
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, "os.replace") {
				return colab.RunResult{Stdout: workerInstallBusySentinel + ":queue.lock held\n"}, nil
			}
			if strings.Contains(script, envCompatSentinel) {
				return colab.RunResult{
					Stdout: envCompatSentinel + `{"version":"Jasna 0.12.6","activated":true}` + "\n",
				}, nil
			}
			if strings.Contains(script, sysMetricsSentinel) {
				return colab.RunResult{
					Stdout: sysMetricsSentinel + `{"cpu_cores":24,"cpu_usage_percent":37.5,"ram_used_gb":28.4,"ram_total_gb":128.0,"disk_used_gb":61.5,"disk_total_gb":235.8,"disk_free_gb":174.3,"disks":[{"mount_point":"/mnt/nvme2","device":"/dev/nvme2n1","fs_type":"xfs","used_gb":61.5,"total_gb":235.8,"free_gb":174.3,"is_primary":true},{"mount_point":"/","device":"/dev/nvme0n1p2","fs_type":"ext4","used_gb":30.0,"total_gb":100.0,"free_gb":70.0}]}` + "\n",
				}, nil
			}
			if strings.Contains(script, "overview") {
				return colab.RunResult{
					Stdout: overviewSentinel + `{"env":{"worker_ready":true,"jasna_installed":true,"jasna_version":"Jasna: checking the installation...","activated":false},"tasks":[{"id":"jasna_639a8cd4","session":"g4","mode":"run","model":"ltx-undistilled","stage":"denoising","tmux_alive":true}]}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ov, err := mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err != nil {
		t.Fatalf("GetOverviewWithOptions failed: %v", err)
	}
	if ov.Env.JasnaVersion != "0.12.6" {
		t.Fatalf("expected sanitized jasna_version '0.12.6', got %q", ov.Env.JasnaVersion)
	}
	if !ov.Env.Activated {
		t.Fatalf("expected Activated=true from pre-upgrade compat probe / active LTX run task")
	}
	if !ov.Env.WorkerUpgradePending {
		t.Fatalf("expected WorkerUpgradePending=true when worker busy")
	}
	if ov.Env.CPUCores != 24 || ov.Env.RAMTotalGB != 128.0 || ov.Env.DiskTotalGB != 235.8 {
		t.Fatalf("expected compat system metrics populated, got %+v", ov.Env)
	}
	if len(ov.Env.Disks) != 2 || ov.Env.Disks[0].MountPoint != "/mnt/nvme2" || !ov.Env.Disks[0].IsPrimary {
		t.Fatalf("expected compat disks populated, got %+v", ov.Env.Disks)
	}
}

func TestProbeOverviewBackfillsDisksWhenV230WorkerUpgradePending(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerOutdatedSentinel) {
				return colab.RunResult{Stdout: workerOutdatedSentinel + "\n"}, nil
			}
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, "os.replace") {
				return colab.RunResult{Stdout: workerInstallBusySentinel + ":queue.lock held\n"}, nil
			}
			if strings.Contains(script, sysMetricsSentinel) {
				return colab.RunResult{
					Stdout: sysMetricsSentinel + `{"cpu_cores":99,"cpu_usage_percent":99.0,"ram_used_gb":99.0,"ram_total_gb":999.0,"disk_used_gb":9.0,"disk_total_gb":99.0,"disk_free_gb":90.0,"disks":[{"mount_point":"/mnt/nvme2","device":"/dev/nvme2n1","fs_type":"xfs","used_gb":200.0,"total_gb":2000.0,"free_gb":1800.0,"is_primary":true},{"mount_point":"/","device":"/dev/nvme0n1p2","fs_type":"ext4","used_gb":38.2,"total_gb":1000.0,"free_gb":961.8}]}` + "\n",
				}, nil
			}
			if strings.Contains(script, "overview") {
				return colab.RunResult{
					Stdout: overviewSentinel + `{"env":{"worker_ready":true,"worker_version":"2.3.0","jasna_installed":true,"jasna_version":"0.12.6","activated":true,"cpu_cores":24,"cpu_usage_percent":12.5,"ram_used_gb":32.0,"ram_total_gb":128.0,"disk_used_gb":38.2,"disk_total_gb":1000.0,"disk_free_gb":961.8},"tasks":[]}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ov, err := mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err != nil {
		t.Fatalf("GetOverviewWithOptions failed: %v", err)
	}
	if !ov.Env.WorkerUpgradePending {
		t.Fatalf("expected WorkerUpgradePending=true")
	}
	if ov.Env.CPUCores != 24 || ov.Env.RAMTotalGB != 128.0 || ov.Env.DiskTotalGB != 1000.0 || ov.Env.DiskFreeGB != 961.8 {
		t.Fatalf("expected existing worker sys metrics preserved, got %+v", ov.Env)
	}
	if len(ov.Env.Disks) != 2 || ov.Env.Disks[0].MountPoint != "/mnt/nvme2" || !ov.Env.Disks[0].IsPrimary {
		t.Fatalf("expected compat disks backfilled for v2.3.0 worker, got %+v", ov.Env.Disks)
	}
}

func TestExtractWorkerBusyDetailAndSurfaceError(t *testing.T) {
	if busy, detail := extractWorkerBusyDetail(workerOutdatedSentinel + "\n"); busy || detail != "" {
		t.Fatalf("expected outdated sentinel not to be busy, got busy=%v detail=%q", busy, detail)
	}
	if busy, detail := extractWorkerBusyDetail(workerInstallBusySentinel + "\n"); !busy || detail != "" {
		t.Fatalf("expected bare busy sentinel with empty detail, got busy=%v detail=%q", busy, detail)
	}
	if busy, detail := extractWorkerBusyDetail(workerInstallBusySentinel + ":queue.lock held\n"); !busy || !strings.Contains(detail, "queue.lock held") {
		t.Fatalf("expected busy detail with queue.lock held, got busy=%v detail=%q", busy, detail)
	}

	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerOutdatedSentinel) {
				return colab.RunResult{Stdout: workerOutdatedSentinel + "\n"}, nil
			}
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, "os.replace") {
				return colab.RunResult{Stdout: workerInstallBusySentinel + ":queue.lock held\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	_, upErr := mgr.UpgradeWorker(context.Background(), "g4")
	if upErr == nil || !strings.Contains(upErr.Error(), "queue.lock held") {
		t.Fatalf("expected UpgradeWorker error to surface queue.lock held detail, got %v", upErr)
	}
}

func TestManagerDeployHandlesUpToDateSentinel(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "deploy-start") {
				return colab.RunResult{
					Stdout: deployUpToDateSentinel + `{"stage":"succeeded","step":"已是最新版本 (v0.12.6)，无需更新","tmux_session":"cw_jasna_deploy","tab_id":"jasna_deploy","tmux_alive":false,"progress":100,"progress_text":"当前已安装 Jasna v0.12.6 已与 GitHub 最新版本 v0.12.6 一致，无需重复更新。","exit_code":0}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	st, err := mgr.Deploy(context.Background(), "g4", DeployRequest{Update: true})
	if err != nil {
		t.Fatalf("Deploy returned unexpected error: %v", err)
	}
	if st == nil || st.Stage != "succeeded" || st.Progress != 100 || !strings.Contains(st.Step, "v0.12.6") || !strings.Contains(st.ProgressText, "无需重复更新") {
		t.Fatalf("unexpected DeployStatus for up-to-date sentinel: %+v", st)
	}
}

func TestManagerDeployForwardsStageAndModelOptionsAndHydratesStages(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.DefaultModel = "ltx"
		c.Jasna.LTXFast = true
		c.Jasna.LTXVAEEncoder = "half"
		c.Jasna.LTXVAEDecoder = "max"
	}); err != nil {
		t.Fatal(err)
	}

	var capturedDeployScript string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "deploy-start") {
				capturedDeployScript = script
				return colab.RunResult{Stdout: "__DEPLOY_LAUNCHED__\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	dlFalse := false
	st, err := mgr.Deploy(context.Background(), "g4", DeployRequest{
		Stage:           "weights",
		DownloadWeights: &dlFalse,
	})
	if err != nil {
		t.Fatalf("Deploy returned unexpected error: %v", err)
	}
	if st == nil || st.Stage != "deploying" || !strings.Contains(st.Step, "权重") {
		t.Fatalf("unexpected initial DeployStatus: %+v", st)
	}
	const b64Prefix = `_in = base64.b64decode("`
	idxStart := strings.Index(capturedDeployScript, b64Prefix)
	if idxStart < 0 {
		t.Fatalf("expected base64 stdin payload in deploy script, got:\n%s", capturedDeployScript)
	}
	rest := capturedDeployScript[idxStart+len(b64Prefix):]
	idxEnd := strings.Index(rest, `"`)
	if idxEnd < 0 {
		t.Fatalf("expected closing quote for base64 stdin payload")
	}
	rawJSON, decErr := base64.StdEncoding.DecodeString(rest[:idxEnd])
	if decErr != nil {
		t.Fatalf("failed to decode deploy stdin base64: %v", decErr)
	}
	payload := string(rawJSON)
	if !strings.Contains(payload, `"stage":"weights"`) ||
		!strings.Contains(payload, `"model":"ltx"`) ||
		!strings.Contains(payload, `"ltx_fast":true`) ||
		!strings.Contains(payload, `"download_weights":false`) {
		t.Fatalf("expected deploy payload to include stage/model/ltx_fast/download_weights, got %s", payload)
	}

	// Verify hydrateRawOverview isolates deploy_weights log progress and preserves Stages
	hydrated := mgr.hydrateRawOverview(context.Background(), "g4", rawOverviewPayload{
		Deploy: &DeployStatus{
			Stage:        "deploying",
			Step:         "LTX 模型权重",
			CurrentStage: "weights",
			Stages: []DeployStageStep{
				{Key: "runtime", Label: "Jasna 运行时", Status: "done", Progress: 100},
				{Key: "rclone", Label: "远程上传组件 (rclone)", Status: "done", Progress: 100},
				{Key: "weights", Label: "LTX 模型权重", Status: "active", Progress: 0},
			},
		},
		DeployTail: strings.Join([]string{
			"=== [COLAB_STAGE:deploy_runtime] ===",
			"100% done",
			"=== [COLAB_STAGE:deploy_weights] ===",
			"[2026-12-06 12:30:00] 42.5%|权重 ltx-restore-alpha2-distill2-nvfp4.safetensors.enc: 2.1 GiB / 5.0 GiB (85.0 MB/s)",
		}, "\n"),
	})
	if hydrated.Deploy == nil || hydrated.Deploy.Progress != 42.5 || !strings.Contains(hydrated.Deploy.ProgressText, "权重 ltx-restore") {
		t.Fatalf("expected deploy_weights progress hydrated to 42.5, got %+v", hydrated.Deploy)
	}
	if len(hydrated.Deploy.Stages) != 3 || hydrated.Deploy.Stages[2].Progress != 42.5 {
		t.Fatalf("expected active weights stage progress mirrored, got %+v", hydrated.Deploy.Stages)
	}

	// Verify official tqdm byte progress lines parse cleanly during deploy_weights
	hydratedTqdm := mgr.hydrateRawOverview(context.Background(), "g4", rawOverviewPayload{
		Deploy: &DeployStatus{
			Stage:        "deploying",
			Step:         "LTX 模型权重",
			CurrentStage: "weights",
			Stages: []DeployStageStep{
				{Key: "runtime", Label: "Jasna 运行时", Status: "done", Progress: 100},
				{Key: "rclone", Label: "远程上传组件 (rclone)", Status: "done", Progress: 100},
				{Key: "weights", Label: "LTX 模型权重", Status: "active", Progress: 0},
			},
		},
		DeployTail: "=== [COLAB_STAGE:deploy_weights] ===\nLTX download:  68%|██████▊   | 10.1G/14.9G [00:45<00:21, 220MB/s]\n",
	})
	if hydratedTqdm.Deploy == nil || hydratedTqdm.Deploy.Progress != 68 || !strings.Contains(hydratedTqdm.Deploy.ProgressText, "10.1G/14.9G") {
		t.Fatalf("expected official tqdm byte progress hydrated to 68%%, got %+v", hydratedTqdm.Deploy)
	}
}

func TestSubmitTaskBlocksFormalRunWhenUnactivated(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &queueFlowRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				JasnaInstalled: true,
				Activated:      false,
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	_, runErr := mgr.SubmitTask(context.Background(), "g4", SubmitTaskRequest{
		Mode:        "run",
		InputSource: "remote",
		InputPath:   "/content/a.mp4",
		Model:       "ltx-undistilled",
	})
	if runErr == nil || !strings.Contains(runErr.Error(), "尚未完成 Jasna 在线激活") {
		t.Fatalf("expected formal run to be blocked when unactivated, got %v", runErr)
	}

	trialTask, trialErr := mgr.SubmitTask(context.Background(), "g4", SubmitTaskRequest{
		Mode:        "trial",
		InputSource: "remote",
		InputPath:   "/content/a.mp4",
		Model:       "ltx-undistilled",
	})
	if trialErr != nil || trialTask == nil || store.Get().Jasna.DefaultMode != "trial" {
		t.Fatalf("expected trial mode to be allowed when unactivated, got task=%+v default_mode=%q err=%v", trialTask, store.Get().Jasna.DefaultMode, trialErr)
	}
}

func TestValidateSubmitRequestRejectsTrialBatchAndDir(t *testing.T) {
	if err := ValidateSubmitRequest(&SubmitTaskRequest{
		Mode:        "trial",
		InputSource: "batch",
		InputPaths:  []string{"/content/a.mp4", "/content/b.mp4"},
		Model:       "ltx-undistilled",
	}); err == nil || !strings.Contains(err.Error(), "仅支持单个视频") {
		t.Fatalf("expected trial+batch to be rejected, got %v", err)
	}

	if err := ValidateSubmitRequest(&SubmitTaskRequest{
		Mode:        "trial",
		InputSource: "dir",
		InputDir:    "/content/inputs",
		Model:       "ltx-undistilled",
	}); err == nil || !strings.Contains(err.Error(), "仅支持单个视频") {
		t.Fatalf("expected trial+dir to be rejected, got %v", err)
	}

	if err := ValidateSubmitRequest(&SubmitTaskRequest{
		Mode:        "trial",
		InputSource: "remote",
		InputPath:   "/content/a.mp4",
		Model:       "ltx-undistilled",
	}); err != nil {
		t.Fatalf("expected trial+remote to pass validation, got %v", err)
	}
}

func TestGetOverviewTimeoutFallsBackToCacheAndTranslatesError(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	overviewCalls := 0
	failTimeout := true
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "overview") {
				overviewCalls++
				if failTimeout {
					return colab.RunResult{}, context.DeadlineExceeded
				}
				return colab.RunResult{
					Stdout: overviewSentinel + `{"session":"g4","worker_version":"1.3.2","env":{"jasna_installed":true,"jasna_version":"v0.12.6","activated":true}}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	// 1. Empty cache + DeadlineExceeded -> translated Chinese timeout error.
	_, err = mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err == nil || !strings.Contains(err.Error(), "探测远端 Jasna 状态超时") {
		t.Fatalf("expected friendly Chinese timeout message, got %v", err)
	}

	// 2. Stale cache present + !force -> returns cached overview without surfacing timeout error.
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env:     EnvStatus{JasnaInstalled: true, JasnaVersion: "v0.12.6", Activated: true},
		},
		fetchedAt: time.Now().Add(-30 * time.Second),
	}
	mgr.mu.Unlock()

	ov, err := mgr.GetOverview(context.Background(), "g4")
	if err != nil || ov == nil || ov.Env.JasnaVersion != "v0.12.6" {
		t.Fatalf("expected cached overview fallback when stale, got ov=%+v err=%v", ov, err)
	}

	// 3. Waiter coalescing on timed-out inflight call retries once when cache is empty and force=true.
	mgr.mu.Lock()
	delete(mgr.overviewCache, "g4")
	inflight := &overviewInflightCall{done: make(chan struct{})}
	mgr.overviewInflight["g4"] = inflight
	mgr.mu.Unlock()

	failTimeout = false
	go func() {
		time.Sleep(15 * time.Millisecond)
		inflight.err = context.DeadlineExceeded
		mgr.mu.Lock()
		if mgr.overviewInflight["g4"] == inflight {
			delete(mgr.overviewInflight, "g4")
		}
		mgr.mu.Unlock()
		close(inflight.done)
	}()

	ovRetry, err := mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err != nil || ovRetry == nil || !ovRetry.Env.Activated || ovRetry.Env.JasnaVersion != "v0.12.6" {
		t.Fatalf("expected retry after timed-out inflight call to succeed, got ov=%+v err=%v", ovRetry, err)
	}
}

func TestEnsureWorkerInstallTimeTOCTOUBusyDefersCleanly(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	var pushCalls atomic.Int32
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, "os.replace") {
				pushCalls.Add(1)
				return colab.RunResult{
					Stdout: workerInstallBusySentinel + ":PID 4321: /tmp/colab-web-jasna/colab-worker task-run\n",
				}, nil
			}
			if strings.Contains(script, workerOutdatedSentinel) {
				return colab.RunResult{Stdout: workerOutdatedSentinel + "\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	if err := mgr.ensureWorker(context.Background(), "g4"); err != nil {
		t.Fatalf("expected TOCTOU install-time busy to defer cleanly, got %v", err)
	}
	if pushCalls.Load() != 1 {
		t.Fatalf("expected 1 install attempt, got %d", pushCalls.Load())
	}

	mgr.mu.Lock()
	pendingReason := mgr.workerUpgradePending["g4"]
	_, ready := mgr.workerReady["g4"]
	mgr.mu.Unlock()
	if !strings.Contains(pendingReason, "PID 4321") {
		t.Fatalf("expected workerUpgradePending reason to preserve PID 4321, got %q", pendingReason)
	}
	if ready {
		t.Fatalf("expected workerReady not to be cached when install-time check deferred upgrade")
	}

	_, upErr := mgr.UpgradeWorker(context.Background(), "g4")
	if upErr == nil || !strings.Contains(upErr.Error(), "PID 4321") {
		t.Fatalf("expected explicit UpgradeWorker to fail with PID 4321 detail, got %v", upErr)
	}
}

func TestWorkerInstallUsesQueueLockAndNoLegacyScriptChecks(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	var chkPyScript, pushPyScript string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, "os.replace") {
				pushPyScript = script
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, workerOutdatedSentinel) {
				chkPyScript = script
				return colab.RunResult{Stdout: workerOutdatedSentinel + "\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	if err := mgr.ensureWorker(context.Background(), "g4"); err != nil {
		t.Fatalf("ensureWorker failed: %v", err)
	}

	legacyTokens := []string{
		"jasna.sh",
		"run_task.sh",
		"run_batch_queue.py",
		"run_download.py",
		"run_deploy.sh",
	}

	for _, tok := range legacyTokens {
		if strings.Contains(chkPyScript, tok) {
			t.Fatalf("expected chkPy NOT to contain legacy token %q", tok)
		}
		if strings.Contains(pushPyScript, tok) {
			t.Fatalf("expected pushPy NOT to contain legacy token %q", tok)
		}
	}
	if !strings.Contains(pushPyScript, "queue.lock") || !strings.Contains(pushPyScript, workerInstallBusySentinel) || !strings.Contains(pushPyScript, "time.monotonic()") {
		t.Fatalf("expected pushPy to use queue.lock bounded flock wait and workerInstallBusySentinel")
	}

	sshChk := buildSSHWorkerCheckCmd(workerbin.SHA256(), "/root/jasna-pipeline")
	sshInstall := buildSSHWorkerInstallCmd("/root/jasna-pipeline")
	sshDynChk := buildSSHWorkerCheckCmdDynamic(workerbin.SHA256(), "~/jasna-pipeline")
	sshDynInstall := buildSSHWorkerInstallCmdDynamic("~/jasna-pipeline")
	for _, tok := range legacyTokens {
		for _, script := range []string{sshChk, sshInstall, sshDynChk, sshDynInstall} {
			if strings.Contains(script, tok) {
				t.Fatalf("expected SSH script NOT to contain legacy token %q", tok)
			}
		}
	}
	for _, inst := range []string{sshInstall, sshDynInstall} {
		if !strings.Contains(inst, "queue.lock") || !strings.Contains(inst, workerInstallBusySentinel) || !strings.Contains(inst, "flock -w 5 9") {
			t.Fatalf("expected SSH install script to hold queue.lock via flock -w 5 9 and emit workerInstallBusySentinel")
		}
	}
}

func TestAutoUpgradeWorkerToggleManualAndMandatoryPolicy(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Get().Jasna.AutoUpgradeWorker {
		t.Fatalf("expected AutoUpgradeWorker to default to true")
	}
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.AutoUpgradeWorker = false
	}); err != nil {
		t.Fatal(err)
	}

	remoteVer := "colab-worker 1.3.2"
	busy := false
	failUnknownSubcmdOnce := false
	var uploadCalls atomic.Int32
	var featureCalls atomic.Int32

	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerRemoteVerSentinel) {
				return colab.RunResult{
					Stdout: fmt.Sprintf("%s:%s\n%s\n", workerRemoteVerSentinel, remoteVer, workerOutdatedSentinel),
				}, nil
			}
			if strings.Contains(script, "base64.b64decode") && strings.Contains(script, workerRemotePath) && strings.Contains(script, "os.replace") {
				if busy {
					return colab.RunResult{Stdout: workerInstallBusySentinel + ":queue.lock held\n"}, nil
				}
				uploadCalls.Add(1)
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "upgrade-worker") {
				return colab.RunResult{
					Stdout: upgradeSentinel + `{"upgraded":true,"worker_version":"1.3.3","message":"ok"}` + "\n",
				}, nil
			}
			if strings.Contains(script, "overview") {
				return colab.RunResult{
					Stdout: overviewSentinel + `{"env":{"worker_ready":true,"worker_version":"1.3.2"},"tasks":[]}` + "\n",
				}, nil
			}
			if strings.Contains(script, "queue-dispatch") {
				n := featureCalls.Add(1)
				if failUnknownSubcmdOnce && n == 1 {
					return colab.RunResult{Stderr: "unknown subcommand: queue-dispatch"}, errors.New("unknown subcommand: queue-dispatch")
				}
				return colab.RunResult{Stdout: "DISPATCH_OK\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	// 1. AutoUpgradeWorker=false + compatible 1.3.2 >= 1.3.0 -> skips auto-upload, marks pending (non-mandatory),
	//    and manual UpgradeWorker upgrades cleanly.
	ov, err := mgr.GetOverviewWithOptions(context.Background(), "g4", true)
	if err != nil {
		t.Fatalf("GetOverviewWithOptions failed: %v", err)
	}
	if uploadCalls.Load() != 0 {
		t.Fatalf("expected 0 auto uploads when AutoUpgradeWorker=false and remote 1.3.2 is compatible, got %d", uploadCalls.Load())
	}
	if !ov.Env.WorkerUpgradePending || ov.Env.WorkerUpgradeMandatory {
		t.Fatalf("expected WorkerUpgradePending=true and WorkerUpgradeMandatory=false, got %+v", ov.Env)
	}

	upRes, err := mgr.UpgradeWorker(context.Background(), "g4")
	if err != nil || !upRes.Upgraded || uploadCalls.Load() != 1 {
		t.Fatalf("expected manual UpgradeWorker to succeed with 1 upload, got err=%v res=%+v uploads=%d", err, upRes, uploadCalls.Load())
	}

	// 2. Incompatible version 1.2.0 < 1.3.0 -> defers cleanly while busy (marking mandatory),
	//    and automatically forces upgrade once idle even though AutoUpgradeWorker=false.
	mgr.InvalidateSession("g4")
	remoteVer = "colab-worker 1.2.0"
	busy = true
	if err := mgr.ensureWorker(context.Background(), "g4"); err != nil {
		t.Fatalf("expected busy mandatory upgrade to defer without error, got %v", err)
	}
	if uploadCalls.Load() != 1 {
		t.Fatalf("expected no upload while task is busy, got %d", uploadCalls.Load())
	}
	if !mgr.isWorkerUpgradeMandatory("g4") {
		t.Fatalf("expected incompatible 1.2.0 to mark workerUpgradeMandatory=true")
	}

	busy = false
	if err := mgr.ensureWorker(context.Background(), "g4"); err != nil {
		t.Fatalf("expected mandatory upgrade to run once idle, got %v", err)
	}
	if uploadCalls.Load() != 2 || mgr.isWorkerUpgradeMandatory("g4") || !mgr.isWorkerCachedReady("g4") {
		t.Fatalf("expected mandatory upgrade on idle (uploads=%d, mandatory=%v, ready=%v)", uploadCalls.Load(), mgr.isWorkerUpgradeMandatory("g4"), mgr.isWorkerCachedReady("g4"))
	}

	// 3. Compatible 1.3.2 held under manual mode, then execWorker hits unknown subcommand ->
	//    forces mandatory upgrade and retries the command once automatically.
	mgr.InvalidateSession("g4")
	remoteVer = "colab-worker 1.3.2"
	failUnknownSubcmdOnce = true
	res, err := mgr.execWorker(context.Background(), "g4", []string{"queue-dispatch"}, nil, 15)
	if err != nil || !strings.Contains(res.Stdout, "DISPATCH_OK") {
		t.Fatalf("expected unknown subcommand to force upgrade and retry cleanly, got res=%+v err=%v", res, err)
	}
	if uploadCalls.Load() != 3 || featureCalls.Load() != 2 || !mgr.isWorkerCachedReady("g4") {
		t.Fatalf("expected 1 forced upload and command retry (uploads=%d, featureCalls=%d)", uploadCalls.Load(), featureCalls.Load())
	}
}

func TestSessionActivityAndHookTransitions(t *testing.T) {
	mgr := NewManager(&spyRunner{}, nil, nil, nil)
	defer mgr.Shutdown()

	var hookCalls atomic.Int32
	var lastSession atomic.Value
	mgr.SetActivityHook(func(session string) {
		hookCalls.Add(1)
		lastSession.Store(session)
	})

	// 1. Idle shell in tmux + low GPU -> IDLE
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "g4",
			GPU:     &GPUStatus{Name: "T4", UtilPercent: 3},
			TmuxSessions: []TmuxSessionInfo{
				{Name: "cw_term1", TabID: "term1", Command: "bash"},
			},
		},
	}
	mgr.mu.Unlock()
	mgr.maybeNotifyActivityChanged("g4")
	if busy, _ := mgr.SessionActivity("g4"); busy || hookCalls.Load() != 0 {
		t.Fatalf("expected idle bash + 3%% GPU to remain IDLE with 0 hook calls, got busy=%v hooks=%d", busy, hookCalls.Load())
	}

	// 2. Running Jasna task + queued task -> BUSY and triggers hook once
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:          "g4",
			ActiveTaskCount:  1,
			WaitingTaskCount: 2,
		},
	}
	mgr.mu.Unlock()
	mgr.maybeNotifyActivityChanged("g4")
	mgr.maybeNotifyActivityChanged("g4") // duplicate identical state must not re-fire
	if busy, label := mgr.SessionActivity("g4"); !busy || label != "Jasna 1运行/2排队" || hookCalls.Load() != 1 {
		t.Fatalf("expected BUSY 'Jasna 1运行/2排队' with 1 hook call, got busy=%v label=%q hooks=%d", busy, label, hookCalls.Load())
	}

	// 3. Batch download + active terminal python3 command -> combined label
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "g4",
			Deploy:  &DeployStatus{Stage: "deploying"},
			TmuxSessions: []TmuxSessionInfo{
				{Name: "cw_t1", TabID: "t1", Command: "python3"},
			},
		},
	}
	mgr.downloadsCache["g4"] = downloadsCacheEntry{
		fetchedAt: time.Now(),
		data: []DownloadBatchStatus{
			{ID: "dl_11112222", Stage: "downloading"},
		},
	}
	mgr.mu.Unlock()
	mgr.maybeNotifyActivityChanged("g4")
	if busy, label := mgr.SessionActivity("g4"); !busy || label != "Jasna 部署 + 视频下载 + 终端: python3" {
		t.Fatalf("unexpected combined activity: busy=%v label=%q", busy, label)
	}

	// 4. GPU >= 15% fallback when fresh, ignored when stale (> 90s)
	mgr.mu.Lock()
	delete(mgr.downloadsCache, "g4")
	mgr.overviewCache["g4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "g4",
			GPU:     &GPUStatus{Name: "L4", UtilPercent: 68},
		},
	}
	mgr.mu.Unlock()
	mgr.maybeNotifyActivityChanged("g4")
	if busy, label := mgr.SessionActivity("g4"); !busy || label != "GPU 68%" {
		t.Fatalf("expected GPU fallback 'GPU 68%%', got busy=%v label=%q", busy, label)
	}

	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		fetchedAt: time.Now().Add(-2 * time.Minute),
		data: &DeviceOverview{
			Session: "g4",
			GPU:     &GPUStatus{Name: "L4", UtilPercent: 68},
		},
	}
	mgr.mu.Unlock()
	mgr.maybeNotifyActivityChanged("g4")
	if busy, _ := mgr.SessionActivity("g4"); busy {
		t.Fatalf("expected stale GPU cache (>90s) to not mark session busy")
	}
	if lastSession.Load() != "g4" {
		t.Fatalf("expected last hook session 'g4', got %v", lastSession.Load())
	}
}

func TestActivateOnlineTranslatesTimeoutAndPreservesCleanError(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	mode := "timeout"
	var seenTimeoutArg string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "--timeout" {
					seenTimeoutArg = args[i+1]
				}
			}
			switch mode {
			case "timeout":
				return colab.RunResult{}, context.DeadlineExceeded
			case "jasna_err":
				return colab.RunResult{
					Stdout: "Jasna: installation verified.\nActivation error: The License code was not found.",
				}, errors.New("Process exited with status 1")
			default:
				return colab.RunResult{
					Stdout: "Jasna: installation verified.\nActivated successfully.",
				}, nil
			}
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	// 1. DeadlineExceeded -> Chinese timeout message without raw context deadline exceeded.
	msg, err := mgr.ActivateOnline(context.Background(), "g4", "TEST-CODE-1")
	if err == nil {
		t.Fatalf("expected error on timeout, got nil (msg=%q)", msg)
	}
	if !strings.Contains(err.Error(), "在线激活超时") || strings.Contains(strings.ToLower(err.Error()), "context deadline exceeded") {
		t.Fatalf("expected translated timeout message without raw context deadline exceeded, got %q", err.Error())
	}
	if seenTimeoutArg != "120" {
		t.Fatalf("expected worker exec timeout 120, got %q", seenTimeoutArg)
	}

	// 2. Non-zero exit with clean stdout -> strips "Process exited with status 1" suffix.
	mode = "jasna_err"
	msg, err = mgr.ActivateOnline(context.Background(), "g4", "BAD-CODE")
	if err == nil {
		t.Fatalf("expected activation error, got nil")
	}
	if strings.Contains(err.Error(), "Process exited with status 1") || !strings.Contains(err.Error(), "Activation error: The License code was not found.") {
		t.Fatalf("expected clean jasna stdout error without exit status suffix, got err=%q msg=%q", err.Error(), msg)
	}

	// 3. Success returns jasna output.
	mode = "ok"
	msg, err = mgr.ActivateOnline(context.Background(), "g4", "GOOD-CODE")
	if err != nil || !strings.Contains(msg, "Activated successfully.") {
		t.Fatalf("expected success with output, got msg=%q err=%v", msg, err)
	}
}

func TestMultiGPUValidationColabIsolationAndActivity(t *testing.T) {
	// 1. ValidateSubmitRequest rejects multi-index "0,1" and negative indices, normalizes "auto".
	if err := ValidateSubmitRequest(&SubmitTaskRequest{
		Mode: "run", InputSource: "remote", InputPath: "/tmp/a.mp4", Model: "ltx", GPUIndex: "0,1",
	}); err == nil {
		t.Fatalf("expected comma-separated gpu_index '0,1' to be rejected")
	}
	if err := ValidateSubmitRequest(&SubmitTaskRequest{
		Mode: "run", InputSource: "remote", InputPath: "/tmp/a.mp4", Model: "ltx", GPUIndex: "-1",
	}); err == nil {
		t.Fatalf("expected negative gpu_index '-1' to be rejected")
	}
	autoReq := SubmitTaskRequest{
		Mode: "run", InputSource: "remote", InputPath: "/tmp/a.mp4", Model: "ltx", GPUIndex: "AUTO",
	}
	if err := ValidateSubmitRequest(&autoReq); err != nil || autoReq.GPUIndex != "" {
		t.Fatalf("expected AUTO to normalize to empty string, got %q err=%v", autoReq.GPUIndex, err)
	}

	// 2. Colab SubmitTask ignores global/request gpu_index (Colab has no multi-GPU).
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.GPUIndex = "1"
	}); err != nil {
		t.Fatal(err)
	}

	var capturedStdin string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-submit") {
				capturedStdin = script
				return colab.RunResult{
					Stdout: submitSentinel + `{"id":"jasna_11223344","tab_id":"jasna_11223344","tmux_session":"cw_jasna_11223344","session":"g4","mode":"run","model":"ltx","input_source":"remote","input_path":"/content/a.mp4","stage":"waiting","tmux_alive":false}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	sub, err := mgr.SubmitTask(context.Background(), "g4", SubmitTaskRequest{
		Mode:        "run",
		InputSource: "remote",
		InputPath:   "/content/a.mp4",
		Model:       "ltx",
		GPUIndex:    "1",
	})
	if err != nil {
		t.Fatalf("Colab SubmitTask failed: %v", err)
	}
	if sub.GPUIndex != "" {
		t.Fatalf("expected Colab task GPUIndex cleared, got %q", sub.GPUIndex)
	}
	const b64Prefix = `_in = base64.b64decode("`
	idxStart := strings.Index(capturedStdin, b64Prefix)
	if idxStart < 0 {
		t.Fatalf("expected base64 stdin payload in bridge script")
	}
	rest := capturedStdin[idxStart+len(b64Prefix):]
	idxEnd := strings.Index(rest, `"`)
	if idxEnd < 0 {
		t.Fatalf("expected closing quote for base64 stdin payload")
	}
	decodedBytes, decErr := base64.StdEncoding.DecodeString(rest[:idxEnd])
	if decErr != nil {
		t.Fatalf("failed to decode bridge stdin base64: %v", decErr)
	}
	decodedPayload := string(decodedBytes)
	if strings.Contains(decodedPayload, `"gpu_index":"1"`) || !strings.Contains(decodedPayload, `"gpu_index":""`) {
		t.Fatalf("expected Colab task manifest to strip gpu_index to empty, got %s", decodedPayload)
	}

	// 3. SSH node rejects out-of-range gpu_index when overviewCache lists available GPUs.
	sshNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "Dual GPU SSH",
		Enabled: true,
		Host:    "10.0.0.88",
		User:    "root",
	})
	if err != nil {
		t.Fatal(err)
	}
	sshSessionKey := nodes.FormatSSHNodeKey(sshNode.ID)
	reg := nodes.NewRegistry(store, nil)
	mgr.SetRegistry(reg)
	mgr.mu.Lock()
	mgr.overviewCache[sshSessionKey] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: sshSessionKey,
			GPU:     &GPUStatus{Index: 0, Name: "RTX 4090", UtilPercent: 2},
			GPUs: []GPUStatus{
				{Index: 0, Name: "RTX 4090", UtilPercent: 2},
				{Index: 1, Name: "RTX 4090", UtilPercent: 88},
			},
		},
	}
	mgr.mu.Unlock()

	if _, err := mgr.SubmitTask(context.Background(), sshSessionKey, SubmitTaskRequest{
		Mode:        "run",
		InputSource: "remote",
		InputPath:   "/root/a.mp4",
		Model:       "ltx",
		GPUIndex:    "3",
	}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected out-of-range GPUIndex '3' on SSH node to fail with 不存在, got %v", err)
	}

	// 4. computeSessionActivityLocked checks max utilization across all GPUs (not only GPUs[0]).
	busy, lbl := mgr.SessionActivity(sshSessionKey)
	if !busy || !strings.Contains(lbl, "GPU 88%") {
		t.Fatalf("expected multi-GPU activity to report max utilization GPU 88%%, got busy=%v lbl=%q", busy, lbl)
	}
}

func TestPreflightColabFallsBackFromSSHToExecAndSendsRequestJSON(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "rclone"
		c.Jasna.JasnaRoot = "/content/jasna-custom"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GenerateManagedEd25519Key(true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAccount(config.AccountProfile{
		ID:              "acc_4b2dc971",
		Name:            "Colab Test",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: filepath.Join(tmp, "creds.json"),
	}); err != nil {
		t.Fatal(err)
	}
	sessFile := store.ResolveAccountSessionFilePath("acc_4b2dc971")
	if err := os.MkdirAll(filepath.Dir(sessFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessFile, []byte(`{"fada7d":{"name":"fada7d","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var capturedStdin string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if len(args) > 0 && args[0] == "status" {
				return colab.RunResult{Stderr: "Forbidden (HTTP 403): runtime-proxy token lacks permission"}, errors.New("exit 1")
			}
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "preflight") {
				capturedStdin = script
				return colab.RunResult{
					Stdout: preflightSentinel + `{"os_id":"ubuntu","arch":"amd64","is_colab":true,"ready_to_deploy":true,"checks":[{"key":"libcuda","label":"CUDA 运行时库 (libcuda)","status":"pass","summary":"libcuda.so.1 已注册到系统动态库缓存"}]}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	pool := sshpool.NewPool(runner, store)
	defer pool.Shutdown()
	execTransport := transport.NewExecutor(pool, store)

	mgr := NewManager(runner, store, nil, nil)
	mgr.SetSSHPool(pool)
	mgr.SetTransport(execTransport)
	defer mgr.Shutdown()

	report, err := mgr.Preflight(context.Background(), "acc_4b2dc971::fada7d", true)
	if err != nil {
		t.Fatalf("expected Colab Preflight to fall back from SSH to colab exec, got error: %v", err)
	}
	if report.Session != "acc_4b2dc971::fada7d" || !report.IsColab || len(report.Checks) != 1 {
		t.Fatalf("unexpected preflight report: %+v", report)
	}

	const b64Prefix = `_in = base64.b64decode("`
	idxStart := strings.Index(capturedStdin, b64Prefix)
	if idxStart < 0 {
		t.Fatalf("expected base64 stdin payload in colab exec bridge script")
	}
	rest := capturedStdin[idxStart+len(b64Prefix):]
	idxEnd := strings.Index(rest, `"`)
	if idxEnd < 0 {
		t.Fatalf("expected closing quote for base64 stdin payload")
	}
	rawJSON, decErr := base64.StdEncoding.DecodeString(rest[:idxEnd])
	if decErr != nil {
		t.Fatalf("failed to decode preflight stdin base64: %v", decErr)
	}
	payload := string(rawJSON)
	if !strings.Contains(payload, `"jasna_root":"/content/jasna-custom"`) ||
		!strings.Contains(payload, `"work_dir":"/content"`) ||
		!strings.Contains(payload, `"model":"ltx-undistilled"`) ||
		!strings.Contains(payload, `"upload_mode":"none"`) {
		t.Fatalf("expected preflight stdin JSON to include jasna_root, work_dir, model, upload_mode=none (never inheriting global rclone), got %s", payload)
	}
}

func TestKillTmuxSessionValidationAndFallback(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"sess1":{"name":"sess1","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	var scripts []string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			scripts = append(scripts, script)
			if strings.Contains(script, overviewSentinel) || strings.Contains(script, " overview ") {
				return colab.RunResult{Stdout: overviewSentinel + `{"env":{"jasna_installed":true},"tasks":[],"tmux_sessions":[{"name":"cw_term-2","tab_id":"term-2"}]}` + "\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	for _, badID := range []string{"", "../bad", "a;rm -rf /", "term with space"} {
		if err := mgr.KillTmuxSession(context.Background(), "sess1", badID); err == nil {
			t.Fatalf("expected KillTmuxSession(%q) to reject invalid tab ID", badID)
		}
	}

	mgr.mu.Lock()
	mgr.overviewCache["sess1"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "sess1",
			TmuxSessions: []TmuxSessionInfo{
				{Name: "cw_term-1", TabID: "term-1"},
				{Name: "cw_term-2", TabID: "term-2"},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	if err := mgr.KillTmuxSession(context.Background(), "sess1", "term-1"); err != nil {
		t.Fatalf("KillTmuxSession failed: %v", err)
	}

	foundKill := false
	for _, sc := range scripts {
		if strings.Contains(sc, `"cw_term-1"`) && strings.Contains(sc, "kill-session") {
			foundKill = true
			break
		}
	}
	if !foundKill {
		t.Fatalf("expected fallback python script to kill cw_term-1, got scripts=%v", scripts)
	}

	mgr.mu.Lock()
	cached := mgr.overviewCache["sess1"]
	mgr.mu.Unlock()
	if cached.data == nil || len(cached.data.TmuxSessions) != 1 || cached.data.TmuxSessions[0].TabID != "term-2" {
		t.Fatalf("expected cached overview to retain only term-2, got %+v", cached.data)
	}
}

func TestSubmitTaskToNodeDeterministicStageDirAndDownloadDir(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"sess_dl":{"name":"sess_dl","endpoint":"ep1"}}`), 0o600)
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{SessionConfigPath: sessionsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.DownloadDir = "/content/my-downloads"
	}); err != nil {
		t.Fatal(err)
	}

	var manifests []map[string]any
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-submit") {
				const b64Prefix = `_in = base64.b64decode("`
				if idx := strings.Index(script, b64Prefix); idx >= 0 {
					rest := script[idx+len(b64Prefix):]
					if end := strings.Index(rest, `"`); end > 0 {
						if raw, dErr := base64.StdEncoding.DecodeString(rest[:end]); dErr == nil {
							var body map[string]any
							if json.Unmarshal(raw, &body) == nil {
								if mf, ok := body["manifest"].(map[string]any); ok {
									manifests = append(manifests, mf)
								}
							}
						}
					}
				}
				return colab.RunResult{
					Stdout: submitSentinel + `{"id":"jasna_deadbeef","stage":"queued","model":"ltx-undistilled"}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.mu.Lock()
	mgr.workerReady["sess_dl"] = workerbin.SHA256()
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	req := SubmitTaskRequest{
		PoolTaskID:  "mt_test1",
		Mode:        "run",
		InputSource: "url",
		VideoURL:    "https://cdn.example.com/demo.mp4",
		Model:       "ltx-undistilled",
	}
	if _, err := mgr.submitTaskToNode(context.Background(), "sess_dl", req); err != nil {
		t.Fatalf("first submitTaskToNode failed: %v", err)
	}
	req.PoolTaskID = "mt_test2"
	if _, err := mgr.submitTaskToNode(context.Background(), "sess_dl", req); err != nil {
		t.Fatalf("second submitTaskToNode failed: %v", err)
	}

	if len(manifests) != 2 {
		t.Fatalf("expected 2 captured manifests, got %d", len(manifests))
	}
	sd1, _ := manifests[0]["stage_dir"].(string)
	sd2, _ := manifests[1]["stage_dir"].(string)
	dd1, _ := manifests[0]["download_dir"].(string)
	wantPrefix := "/content/my-downloads/.jasna-stage/cache/"
	if dd1 != "/content/my-downloads" {
		t.Fatalf("expected download_dir=/content/my-downloads, got %q", dd1)
	}
	if sd1 == "" || sd1 != sd2 || !strings.HasPrefix(sd1, wantPrefix) {
		t.Fatalf("expected identical deterministic cache stage_dir with prefix %q, got sd1=%q sd2=%q", wantPrefix, sd1, sd2)
	}
}

func TestRcloneAboutListAndDelete(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g_rc":{"name":"g_rc","endpoint":"m-s-rc"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "rclone"
		c.Jasna.DriveDest = "gdrive:Jasna/output"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n[onedrive]\ntype = onedrive\n"
	})

	var aboutCalls, listCalls, deleteCalls int
	missingDir := false
	failOldWorker := false

	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if failOldWorker && strings.Contains(script, "rclone-list") {
				return colab.RunResult{Stderr: "unknown subcommand: rclone-list"}, errors.New("exit status 1")
			}
			if strings.Contains(script, "rclone-about") {
				aboutCalls++
				free := int64(500 * 1024 * 1024 * 1024)
				if aboutCalls > 1 {
					free = int64(520 * 1024 * 1024 * 1024)
				}
				return colab.RunResult{
					Stdout: fmt.Sprintf(`{"remote":"gdrive:","total_bytes":%d,"used_bytes":%d,"free_bytes":%d,"trashed_bytes":0,"has_quota":true}`+"\n",
						int64(1024*1024*1024*1024), int64(524*1024*1024*1024), free),
				}, nil
			}
			if strings.Contains(script, "rclone-list") {
				listCalls++
				if missingDir {
					return colab.RunResult{
						Stdout: `{"remote":"gdrive:","path":"gdrive:Jasna/output","exists":false,"entries":[]}` + "\n",
					}, nil
				}
				return colab.RunResult{
					Stdout: `{"remote":"gdrive:","path":"gdrive:Jasna/output","exists":true,"entries":[{"name":"sub","path":"gdrive:Jasna/output/sub","is_dir":true,"size":0},{"name":"out.mp4","path":"gdrive:Jasna/output/out.mp4","is_dir":false,"size":104857600,"mod_time":"2026-12-05T02:00:00Z"}]}` + "\n",
				}, nil
			}
			if strings.Contains(script, "rclone-delete") {
				deleteCalls++
				return colab.RunResult{Stdout: `{"ok":true,"path":"gdrive:Jasna/output/out.mp4"}` + "\n"}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.mu.Lock()
	mgr.workerReady["g_rc"] = workerbin.SHA256()
	mgr.overviewCache["g_rc"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g_rc",
			Env: EnvStatus{
				RcloneInstalled:  true,
				RcloneConfigured: true,
				RcloneRemotes:    []string{"gdrive", "onedrive"},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	// 1. GetRcloneAbout caches 60s unless force=true
	q1, err := mgr.GetRcloneAbout(context.Background(), "g_rc", "", false)
	if err != nil || !q1.HasQuota || q1.Remote != "gdrive:" || q1.FreeBytes != 500*1024*1024*1024 {
		t.Fatalf("unexpected GetRcloneAbout(1): err=%v q=%+v", err, q1)
	}
	q2, err := mgr.GetRcloneAbout(context.Background(), "g_rc", "gdrive:", false)
	if err != nil || aboutCalls != 1 || q2.FreeBytes != q1.FreeBytes {
		t.Fatalf("expected cached GetRcloneAbout without worker call, aboutCalls=%d err=%v q2=%+v", aboutCalls, err, q2)
	}

	// 2. ListRcloneFiles returns entries, Remotes from rclone.conf, DefaultPath, and attaches cached quota
	listRes, err := mgr.ListRcloneFiles(context.Background(), "g_rc", "", true, false)
	if err != nil || !listRes.Exists || len(listRes.Entries) != 2 || listRes.DefaultPath != "gdrive:Jasna/output" || len(listRes.Remotes) != 2 {
		t.Fatalf("unexpected ListRcloneFiles result: err=%v res=%+v", err, listRes)
	}
	if listRes.Quota == nil || listRes.Quota.FreeBytes != 500*1024*1024*1024 {
		t.Fatalf("expected attached cached quota, got %+v", listRes.Quota)
	}

	// 3. Non-existent directory returns exists=false cleanly
	missingDir = true
	missRes, err := mgr.ListRcloneFiles(context.Background(), "g_rc", "gdrive:Jasna/output", false, false)
	if err != nil || missRes.Exists || len(missRes.Entries) != 0 {
		t.Fatalf("expected exists=false empty entries, got err=%v res=%+v", err, missRes)
	}
	missingDir = false

	// 4. DeleteRcloneEntry rejects remote root and path traversal; valid delete invalidates quota cache
	if err := mgr.DeleteRcloneEntry(context.Background(), "g_rc", "gdrive:", true); err == nil {
		t.Fatal("expected deleting remote root gdrive: to be rejected")
	}
	if err := mgr.DeleteRcloneEntry(context.Background(), "g_rc", "gdrive:../escape", false); err == nil {
		t.Fatal("expected deleting traversal path to be rejected")
	}
	if err := mgr.DeleteRcloneEntry(context.Background(), "g_rc", "gdrive:Jasna/output/out.mp4", false); err != nil || deleteCalls != 1 {
		t.Fatalf("expected DeleteRcloneEntry to succeed, err=%v calls=%d", err, deleteCalls)
	}
	q3, err := mgr.GetRcloneAbout(context.Background(), "g_rc", "", false)
	if err != nil || aboutCalls != 2 || q3.FreeBytes != 520*1024*1024*1024 {
		t.Fatalf("expected quota cache invalidated after delete, calls=%d err=%v q3=%+v", aboutCalls, err, q3)
	}

	// 5. Old worker unknown subcommand surfaces clear upgrade prompt
	failOldWorker = true
	if _, err := mgr.ListRcloneFiles(context.Background(), "g_rc", "", false, false); err == nil || !strings.Contains(err.Error(), "升级 Worker") {
		t.Fatalf("expected friendly Worker upgrade message on unknown subcommand, got err=%v", err)
	}
	_ = listCalls
}

func TestReadNodeRcloneConfig(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"g_rc_read":{"name":"g_rc_read","endpoint":"m-s-rc-read"}}`), 0o600)

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	oldWorker := false
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "read-rclone") {
				if oldWorker {
					return colab.RunResult{Stderr: "unknown subcommand: read-rclone"}, errors.New("exit status 1")
				}
				return colab.RunResult{
					Stdout: `{"ok":true,"exists":true,"path":"/root/jasna-pipeline/config/rclone/rclone.conf","content":"[gdrive]\ntype = drive\ntoken = {\"access_token\":\"LIVE\"}\n","remotes":["gdrive"]}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(spy, store, nil, nil)
	mgr.mu.Lock()
	mgr.workerReady["g_rc_read"] = workerbin.SHA256()
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	got, err := mgr.ReadNodeRcloneConfig(context.Background(), "g_rc_read")
	if err != nil {
		t.Fatalf("ReadNodeRcloneConfig failed: %v", err)
	}
	if !got.Exists || got.Path != "/root/jasna-pipeline/config/rclone/rclone.conf" || !strings.Contains(got.Content, "LIVE") || len(got.Remotes) != 1 || got.Remotes[0] != "gdrive" {
		t.Fatalf("unexpected ReadNodeRcloneConfig result: %+v", got)
	}

	// Live read must never persist rclone_config into config.json.
	if stored := store.Get().Jasna.RcloneConfig; stored != "" {
		t.Fatalf("expected live ReadNodeRcloneConfig not to persist global rclone_config, got %q", stored)
	}

	oldWorker = true
	if _, err := mgr.ReadNodeRcloneConfig(context.Background(), "g_rc_read"); err == nil || !strings.Contains(err.Error(), "升级 Worker") {
		t.Fatalf("expected friendly upgrade prompt for old worker, got %v", err)
	}
}

func TestWorkerShellAndPythonScriptsHaveValidSyntax(t *testing.T) {
	shellCases := []struct {
		name   string
		script string
	}{
		{"sshCheck", buildSSHWorkerCheckCmd(workerbin.SHA256(), "/root/jasna-pipeline")},
		{"sshInstall", buildSSHWorkerInstallCmd("/root/jasna-pipeline")},
		{"sshDynamicCheck", buildSSHWorkerCheckCmdDynamic(workerbin.SHA256(), "~/jasna-pipeline")},
		{"sshDynamicInstall", buildSSHWorkerInstallCmdDynamic("~/jasna-pipeline")},
		{"localSwap", buildLocalWorkerSwapCmd("/tmp/colab-web-jasna", "/tmp/colab-web-jasna/colab-worker", "/tmp/colab-web-jasna/.tmp", "~/jasna-pipeline")},
	}

	for _, tc := range shellCases {
		if strings.Contains(tc.script, "; ;") || strings.Contains(tc.script, ";  ;") {
			t.Fatalf("%s contains invalid double semicolon in generated shell script:\n%s", tc.name, tc.script)
		}
	}

	bashPath, err := exec.LookPath("bash")
	if err != nil && runtime.GOOS == "windows" {
		for _, cand := range []string{`C:\Program Files\Git\bin\bash.exe`, `C:\Program Files\Git\usr\bin\bash.exe`} {
			if _, statErr := os.Stat(cand); statErr == nil {
				bashPath = cand
				err = nil
				break
			}
		}
	}
	if err != nil {
		t.Skipf("bash not found in environment: %v", err)
	}

	for _, tc := range shellCases {
		cmd := exec.Command(bashPath, "-n", "-c", tc.script)
		if out, runErr := cmd.CombinedOutput(); runErr != nil {
			t.Fatalf("bash -n failed for %s: %v\noutput: %s\nscript: %s", tc.name, runErr, strings.TrimSpace(string(out)), tc.script)
		}
	}

	var pyPath string
	for _, cand := range []string{"python3", "python"} {
		if p, pErr := exec.LookPath(cand); pErr == nil {
			if exec.Command(p, "--version").Run() == nil {
				pyPath = p
				break
			}
		}
	}
	if pyPath == "" {
		t.Skip("python interpreter not found in environment")
	}

	pyCases := []struct {
		name   string
		script string
	}{
		{"pyCheck", buildPyWorkerCheckScript(workerbin.SHA256(), "/root/jasna-pipeline")},
		{"pyPush", buildPyWorkerPushScript(base64.StdEncoding.EncodeToString([]byte("test")), "/root/jasna-pipeline")},
	}
	for _, tc := range pyCases {
		cmd := exec.Command(pyPath, "-c", "import sys; compile(sys.stdin.read(), '<script>', 'exec')")
		cmd.Stdin = strings.NewReader(tc.script)
		if out, runErr := cmd.CombinedOutput(); runErr != nil {
			t.Fatalf("python compile check failed for %s: %v\noutput: %s", tc.name, runErr, strings.TrimSpace(string(out)))
		}
	}
}

func TestResolveEffectiveSessionUpload(t *testing.T) {
	// Colab cases
	cRclone := resolveEffectiveSessionUpload("acc::T4-1", config.JasnaConfig{
		AutoUpload:     true,
		UploadMode:     "rclone",
		DriveDest:      "gdrive:Out",
		UploadSuffix:   ".bin",
		DriveChunkSize: "64M",
		DriveTransfers: 2,
	})
	if !cRclone.AutoUpload || cRclone.UploadMode != "rclone" || cRclone.DriveDest != "gdrive:Out" || cRclone.LocalCopyDir != "" {
		t.Fatalf("unexpected Colab rclone result: %+v", cRclone)
	}

	cMount := resolveEffectiveSessionUpload("acc::T4-1", config.JasnaConfig{
		AutoUpload:    true,
		UploadMode:    "drive_mount",
		DriveMountDir: "/content/drive/MyDrive/Out",
		DriveDest:     "gdrive:Ignored",
	})
	if !cMount.AutoUpload || cMount.UploadMode != "drive_mount" || cMount.DriveDest != "/content/drive/MyDrive/Out" || cMount.LocalCopyDir != "" {
		t.Fatalf("unexpected Colab drive_mount result: %+v", cMount)
	}

	cLocalDefault := resolveEffectiveSessionUpload("acc::T4-1", config.JasnaConfig{
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "",
	})
	if !cLocalDefault.AutoUpload || cLocalDefault.UploadMode != "local_dir" || cLocalDefault.LocalCopyDir != "/content/jasna-archive" {
		t.Fatalf("unexpected Colab local_dir default result: %+v", cLocalDefault)
	}

	sshLocalDefault := resolveEffectiveSessionUpload("ssh::gpu1", config.JasnaConfig{
		WorkDir:      "/mnt/jasna-work",
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "",
	})
	if !sshLocalDefault.AutoUpload || sshLocalDefault.UploadMode != "local_dir" || sshLocalDefault.LocalCopyDir != "/mnt/jasna-work/jasna-archive" {
		t.Fatalf("unexpected SSH local_dir default result: %+v", sshLocalDefault)
	}

	cNone := resolveEffectiveSessionUpload("acc::T4-1", config.JasnaConfig{
		AutoUpload: false,
		UploadMode: "rclone",
		DriveDest:  "gdrive:Out",
	})
	if cNone.AutoUpload || cNone.UploadMode != "none" || cNone.DriveDest != "" {
		t.Fatalf("unexpected disabled upload result: %+v", cNone)
	}

	// SSH / Local cases
	sshMount := resolveEffectiveSessionUpload("ssh::node1", config.JasnaConfig{
		AutoUpload:    true,
		UploadMode:    "drive_mount",
		DriveMountDir: "/content/drive/MyDrive/Out",
	})
	if sshMount.AutoUpload || sshMount.UploadMode != "none" {
		t.Fatalf("expected SSH drive_mount downgraded to none, got %+v", sshMount)
	}

	localArchive := resolveEffectiveSessionUpload(config.LocalNodeKey, config.JasnaConfig{
		AutoUpload:   true,
		UploadMode:   "local_dir",
		LocalCopyDir: "/mnt/archive",
	})
	if !localArchive.AutoUpload || localArchive.UploadMode != "local_dir" || localArchive.LocalCopyDir != "/mnt/archive" {
		t.Fatalf("unexpected local node archive result: %+v", localArchive)
	}
}

func TestSyncActiveTasksUploadConfig(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g_sync":{"name":"g_sync","endpoint":"m-s-sync"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateColabSessionJasnaOverride("g_sync", func(ov *config.AccountJasnaOverride) {
		ov.UploadMode = "local_dir"
		ov.LocalCopyDir = "/content/new-archive"
		suf := ".dat"
		ov.UploadSuffix = &suf
	}); err != nil {
		t.Fatal(err)
	}

	var capturedPayload string
	runner := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, "task-update-upload") {
				const b64Prefix = `_in = base64.b64decode("`
				if idxStart := strings.Index(script, b64Prefix); idxStart >= 0 {
					rest := script[idxStart+len(b64Prefix):]
					if idxEnd := strings.Index(rest, `"`); idxEnd >= 0 {
						rawJSON, decErr := base64.StdEncoding.DecodeString(rest[:idxEnd])
						if decErr == nil {
							capturedPayload = string(rawJSON)
						}
					}
				}
				return colab.RunResult{
					Stdout: uploadUpdateSentinel + `["jasna_12345678"]` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.workerReady["g_sync"] = workerbin.SHA256()
	mgr.overviewCache["g_sync"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g_sync",
			Tasks: []TaskStatus{
				{
					ID:         "jasna_12345678",
					Stage:      "processing",
					AutoUpload: false,
					UploadMode: "none",
				},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	updatedIDs, err := mgr.SyncActiveTasksUploadConfig(context.Background(), "g_sync")
	if err != nil {
		t.Fatalf("SyncActiveTasksUploadConfig failed: %v", err)
	}
	if len(updatedIDs) != 1 || updatedIDs[0] != "jasna_12345678" {
		t.Fatalf("unexpected updatedIDs: %v", updatedIDs)
	}

	var sent map[string]any
	if err := json.Unmarshal([]byte(capturedPayload), &sent); err != nil {
		t.Fatalf("failed to decode captured payload %q: %v", capturedPayload, err)
	}
	if sent["auto_upload"] != true || sent["upload_mode"] != "local_dir" || sent["local_copy_dir"] != "/content/new-archive" || sent["upload_suffix"] != ".dat" {
		t.Fatalf("unexpected task-update-upload payload: %+v", sent)
	}

	ov := mgr.CachedOverview("g_sync")
	if ov == nil || len(ov.Tasks) != 1 {
		t.Fatalf("expected cached overview with 1 task")
	}
	if !ov.Tasks[0].AutoUpload || ov.Tasks[0].UploadMode != "local_dir" || ov.Tasks[0].LocalCopyDir != "/content/new-archive" || ov.Tasks[0].UploadSuffix != ".dat" {
		t.Fatalf("expected optimistic overview task update, got %+v", ov.Tasks[0])
	}
}

func TestWorkerCommandLogIgnoredByStageParser(t *testing.T) {
	runLog := "=== [COLAB_STAGE:processing] ===\n" +
		"[jasna-studio] 开始正式处理，日志：/root/work/latest.log\n" +
		"[jasna-studio] 执行命令 (mode=run): CUDA_VISIBLE_DEVICES=0 /root/.jasna/current/jasna --input /a.mp4 --output /b.mp4 --device cuda:0 --restoration-model-name ltx-undistilled --codec hevc --cq 20 --post-export-video-command '/tmp/colab-worker post-export-hook --marker /tmp/export.ok'\n" +
		"LTX 1/4 scan: 25%|██▌       | 25/100\n"
	effStage, pct, _, _, _ := ParseTaskStageAndProgressForModel("processing", "run", "ltx-undistilled", "none", runLog)
	if effStage != "scanning" || pct != 25 {
		t.Fatalf("expected scanning 25%%, got stage=%q pct=%v", effStage, pct)
	}
	stages := BuildTaskStages(&TaskStatus{
		ID:        "jasna_cmdlog_run",
		Mode:      "run",
		Model:     "ltx-undistilled",
		Stage:     effStage,
		LastStage: effStage,
		Progress:  pct,
	}, runLog)
	if len(stages) != 4 || stages[0].Key != "scanning" || stages[0].Status != "active" || stages[0].SpeedTest {
		t.Fatalf("unexpected run stages with command log line: %+v", stages)
	}

	trialLog := "=== [COLAB_STAGE:processing] ===\n" +
		"[jasna-studio] 开始试用测速，日志：/root/work/latest.log\n" +
		"[jasna-studio] 执行命令 (mode=trial): /root/.jasna/current/jasna --input /a.mp4 --output /b-trial.mp4 --device cuda:0 --restoration-model-name ltx-undistilled --ltx-trial --post-export-video-command '/tmp/colab-worker post-export-hook --marker /tmp/export.ok'\n"
	effStage, pct, _, _, _ = ParseTaskStageAndProgressForModel("processing", "trial", "ltx-undistilled", "none", trialLog)
	if effStage != "processing" || pct != 0 {
		t.Fatalf("expected trial init processing 0%% before LTX lines, got stage=%q pct=%v", effStage, pct)
	}
}

func TestHydrateOverviewPreservesRetryingProgressText(t *testing.T) {
	mgr := NewManager(&spyRunner{}, nil, nil, nil)
	defer mgr.Shutdown()

	raw := rawOverviewPayload{
		Env: EnvStatus{WorkerReady: true, JasnaInstalled: true, Activated: true},
		Tasks: []TaskStatus{
			{
				ID:           "jasna_retry_txt1",
				Mode:         "run",
				Model:        "ltx-undistilled",
				AutoUpload:   true,
				UploadMode:   "rclone",
				Stage:        "retrying",
				LastStage:    "uploading",
				TmuxAlive:    true,
				ProgressText: "上传出错，2 分 后原地自动重试上传（第 13 次）",
				Error:        "rename failed",
			},
			{
				ID:         "jasna_retry_txt2",
				Mode:       "run",
				Model:      "ltx-undistilled",
				AutoUpload: true,
				UploadMode: "rclone",
				Stage:      "retrying",
				LastStage:  "uploading",
				TmuxAlive:  true,
				Error:      "fallback error text",
			},
		},
		TaskTails: map[string]string{
			"jasna_retry_txt1": "=== [COLAB_STAGE:uploading] ===\n[jasna-studio] 成品上传失败",
			"jasna_retry_txt2": "=== [COLAB_STAGE:uploading] ===\n[jasna-studio] 成品上传失败",
		},
	}

	ov := mgr.hydrateRawOverview(context.Background(), "ssh:n1", raw)
	if len(ov.Tasks) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(ov.Tasks))
	}
	byID := make(map[string]TaskStatus, len(ov.Tasks))
	for _, tk := range ov.Tasks {
		byID[tk.ID] = tk
	}
	tk1 := byID["jasna_retry_txt1"]
	if tk1.ProgressText != "上传出错，2 分 后原地自动重试上传（第 13 次）" {
		t.Fatalf("expected worker retrying ProgressText preserved, got %q", tk1.ProgressText)
	}
	var upDetail0 string
	for _, st := range tk1.Stages {
		if st.Key == "uploading" {
			upDetail0 = st.Detail
		}
	}
	if upDetail0 != "上传出错，2 分 后原地自动重试上传（第 13 次）" {
		t.Fatalf("expected uploading stage detail to match retrying ProgressText, got %q", upDetail0)
	}
	tk2 := byID["jasna_retry_txt2"]
	if tk2.ProgressText != "fallback error text" {
		t.Fatalf("expected fallback to Error when ProgressText is empty, got %q", tk2.ProgressText)
	}
}

func TestSubmitTaskExpandsTildePathsForColabOutputDir(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"sess_tilde":{"name":"sess_tilde","endpoint":"ep_tilde"}}`), 0o600)
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{SessionConfigPath: sessionsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.JasnaRoot = "~/jasna-pipeline"
		c.Jasna.DownloadDir = "~/jasna-inputs"
		c.Jasna.OutputDir = "~/custom-work/outputs"
		c.Jasna.AutoUpload = true
		c.Jasna.UploadMode = "local_dir"
		c.Jasna.LocalCopyDir = "~/custom-archive"
	}); err != nil {
		t.Fatal(err)
	}

	var capturedManifest map[string]any
	var capturedStatus map[string]any
	spy := &spyRunner{
		onRun: func(args []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			if strings.Contains(script, "task-submit") {
				const b64Prefix = `_in = base64.b64decode("`
				if idx := strings.Index(script, b64Prefix); idx >= 0 {
					rest := script[idx+len(b64Prefix):]
					if end := strings.Index(rest, `"`); end > 0 {
						if raw, dErr := base64.StdEncoding.DecodeString(rest[:end]); dErr == nil {
							var body map[string]any
							if json.Unmarshal(raw, &body) == nil {
								capturedManifest, _ = body["manifest"].(map[string]any)
								capturedStatus, _ = body["status"].(map[string]any)
							}
						}
					}
				}
				return colab.RunResult{
					Stdout: submitSentinel + `{"id":"jasna_deadbeef","stage":"queued","model":"ltx-undistilled"}` + "\n",
				}, nil
			}
			return colab.RunResult{}, nil
		},
	}

	nodeReg := nodes.NewRegistry(store, nil)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(nodeReg)
	mgr.mu.Lock()
	mgr.workerReady["sess_tilde"] = workerbin.SHA256()
	mgr.mu.Unlock()
	defer mgr.Shutdown()

	req := SubmitTaskRequest{
		PoolTaskID:  "mt_tilde_out",
		Mode:        "run",
		InputSource: "url",
		VideoURL:    "https://cdn.example.com/sdam-8303.mp4",
		Model:       "ltx-undistilled",
	}
	if _, err := mgr.submitTaskToNode(context.Background(), "sess_tilde", req); err != nil {
		t.Fatalf("submitTaskToNode failed: %v", err)
	}
	if capturedManifest == nil || capturedStatus == nil {
		t.Fatalf("expected captured task-submit payload")
	}

	manifestOut, _ := capturedManifest["output_path"].(string)
	statusOut, _ := capturedStatus["output_path"].(string)
	if !strings.HasPrefix(manifestOut, "/root/custom-work/outputs/sdam-8303-LTX-") || manifestOut != statusOut {
		t.Fatalf("expected expanded /root/custom-work/outputs path, got manifest=%q status=%q", manifestOut, statusOut)
	}
	if localDir, _ := capturedManifest["local_copy_dir"].(string); localDir != "/root/custom-archive" {
		t.Fatalf("expected expanded local_copy_dir /root/custom-archive, got %q", localDir)
	}
	if jr, _ := capturedManifest["jasna_root"].(string); jr != "/root/jasna-pipeline" {
		t.Fatalf("expected expanded jasna_root /root/jasna-pipeline, got %q", jr)
	}
	if dl, _ := capturedManifest["download_dir"].(string); dl != "/root/jasna-inputs" {
		t.Fatalf("expected expanded download_dir /root/jasna-inputs, got %q", dl)
	}
}

func TestHydrateRawOverviewReconcilesStaleDeadDeploy(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	// Stale dead deploy (>15s old, !TmuxAlive, !InstallLocked) -> reconciled to failed
	staleOv := mgr.hydrateRawOverview(context.Background(), "g4", rawOverviewPayload{
		Env: EnvStatus{InstallLocked: false},
		Deploy: &DeployStatus{
			Stage:        "deploying",
			Step:         "LTX 模型权重",
			CurrentStage: "weights",
			TmuxAlive:    false,
			UpdatedAt:    time.Now().UTC().Add(-60 * time.Second).Format(time.RFC3339),
			Stages: []DeployStageStep{
				{Key: "runtime", Label: "Jasna 运行时", Status: "done", Progress: 100},
				{Key: "weights", Label: "LTX 模型权重", Status: "active", Progress: 10},
			},
		},
	})
	if staleOv.Deploy == nil || staleOv.Deploy.Stage != "failed" || staleOv.Deploy.FailedStage != "weights" {
		t.Fatalf("expected stale dead deploy reconciled to failed(weights), got %+v", staleOv.Deploy)
	}

	// Fresh deploy (<15s old) -> remains deploying
	freshOv := mgr.hydrateRawOverview(context.Background(), "g4", rawOverviewPayload{
		Env: EnvStatus{InstallLocked: false},
		Deploy: &DeployStatus{
			Stage:        "deploying",
			Step:         "LTX 模型权重",
			CurrentStage: "weights",
			TmuxAlive:    false,
			UpdatedAt:    time.Now().UTC().Add(-2 * time.Second).Format(time.RFC3339),
		},
	})
	if freshOv.Deploy == nil || freshOv.Deploy.Stage != "deploying" {
		t.Fatalf("expected fresh deploy to stay deploying within grace, got %+v", freshOv.Deploy)
	}
}

func TestCancelDeployOnlineLegacyAndOfflineFallback(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	_ = os.WriteFile(sessionsPath, []byte(`{"sess_online":{"name":"sess_online","endpoint":"ep_online"}}`), 0o600)
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{SessionConfigPath: sessionsPath})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu2",
		Name:    "GPU-2",
		Host:    "10.0.0.2",
		User:    "root",
		Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}

	var cancelledScript string
	spy := &spyRunner{
		onRun: func(_ []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			cancelledScript = script
			b, _ := json.Marshal(DeployStatus{
				Stage:       "failed",
				Step:        "部署已手动终止",
				FailedStage: "weights",
				Error:       "用户手动终止部署",
			})
			return colab.RunResult{Stdout: deployCancelSentinel + string(b) + "\n"}, nil
		},
	}

	nodeReg := nodes.NewRegistry(store, nil)
	mgr := NewManager(spy, store, nil, nil)
	mgr.SetRegistry(nodeReg)
	mgr.mu.Lock()
	mgr.workerReady["sess_online"] = workerbin.SHA256()
	mgr.overviewCache["sess_online"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Env:    EnvStatus{InstallLocked: true},
			Deploy: &DeployStatus{Stage: "deploying", CurrentStage: "weights"},
		},
	}
	mgr.overviewCache["ssh::gpu2"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Env:    EnvStatus{InstallLocked: true},
			Deploy: &DeployStatus{Stage: "deploying", CurrentStage: "runtime"},
		},
	}
	mgr.mu.Unlock()
	mgr.MarkDeployQueued("sess_online", "正在后台下发部署")
	mgr.MarkDeployQueued("ssh::gpu2", "正在后台下发部署")
	defer mgr.Shutdown()

	// 1. Online node invokes worker deploy-cancel
	stOnline, reached, err := mgr.CancelDeploy(context.Background(), "sess_online")
	if err != nil || !reached || stOnline == nil || stOnline.Stage != "failed" {
		t.Fatalf("expected online CancelDeploy to succeed, err=%v reached=%v st=%+v", err, reached, stOnline)
	}
	if !strings.Contains(cancelledScript, "deploy-cancel") {
		t.Fatalf("expected deploy-cancel command, got %q", cancelledScript)
	}
	if mgr.GetPendingDeploy("sess_online") != nil {
		t.Fatalf("expected pendingDeploys cleared for sess_online")
	}

	// 2. Offline node still clears local deploy state cleanly
	stOffline, reachedOff, errOff := mgr.CancelDeploy(context.Background(), "ssh::gpu2")
	if errOff != nil || reachedOff || stOffline == nil || stOffline.Stage != "failed" {
		t.Fatalf("expected offline CancelDeploy force-reset, err=%v reached=%v st=%+v", errOff, reachedOff, stOffline)
	}
	if cached := mgr.CachedOverview("ssh::gpu2"); cached == nil || cached.Env.InstallLocked || cached.Deploy == nil || cached.Deploy.Stage != "failed" {
		t.Fatalf("expected cached overview cleared of InstallLocked and deploying, got %+v", cached)
	}
}

func TestGetPendingDeployExpiresStaleQueued(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	mgr.mu.Lock()
	mgr.pendingDeploys["ssh::stale"] = &DeployStatus{
		Stage:     "queued",
		Step:      "正在后台下发部署",
		StartedAt: time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339),
		UpdatedAt: time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339),
	}
	mgr.mu.Unlock()

	if pd := mgr.GetPendingDeploy("ssh::stale"); pd != nil {
		t.Fatalf("expected stale queued pendingDeploy to expire, got %+v", pd)
	}
}

func TestHasRunningJasnaTaskForNode(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	if running, count, _ := mgr.HasRunningJasnaTaskForNode("g4-idle"); running || count != 0 {
		t.Fatalf("expected idle node to report false, got running=%v count=%d", running, count)
	}

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:           "mt-run-1",
			Title:        "clip_alpha.mp4",
			State:        StateRunning,
			AssignedNode: "default::g4-busy",
		},
		{
			ID:           "mt-done-1",
			Title:        "clip_done.mp4",
			State:        StateSucceeded,
			AssignedNode: "default::g4-idle",
		},
	})

	if running, count, titles := mgr.HasRunningJasnaTaskForNode("default::g4-busy"); !running || count != 1 || len(titles) != 1 || titles[0] != "clip_alpha.mp4" {
		t.Fatalf("expected g4-busy pool running check true/1, got running=%v count=%d titles=%v", running, count, titles)
	}
	if running, _, _ := mgr.HasRunningJasnaTaskForNode("default::g4-idle"); running {
		t.Fatalf("expected finished task on g4-idle not to block stop")
	}

	mgr.mu.Lock()
	mgr.overviewCache[canonicalSessionKey("default::g4-ov")] = overviewCacheEntry{
		data: &DeviceOverview{
			ActiveTaskCount: 2,
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	if running, count, _ := mgr.HasRunningJasnaTaskForNode("default::g4-ov"); !running || count != 2 {
		t.Fatalf("expected overviewCache active count 2 on g4-ov, got running=%v count=%d", running, count)
	}
}

func TestComputeBatchProgressPipelinedUploadingAndProcessing(t *testing.T) {
	task := TaskStatus{
		ID:               "jasna_pipe_prog",
		Mode:             "run",
		Model:            "ltx-undistilled",
		InputSource:      "batch",
		AutoUpload:       true,
		Stage:            "denoising",
		TotalItems:       2,
		CurrentItemIndex: 1,
		CurrentItemName:  "clip2.mp4",
		Items: []TaskItemStatus{
			{Index: 0, InputPath: "/in/clip1.mp4", Stage: "uploading", Progress: 90, Detail: "正在上传/归档输出..."},
			{Index: 1, InputPath: "/in/clip2.mp4", Stage: "processing", Progress: 18},
		},
	}

	ComputeBatchProgress(&task, 50, "2500/5000")
	if task.Items[0].Stage != "uploading" || task.Items[0].Progress != 90 {
		t.Fatalf("expected item 0 to stay uploading at 90%%, got %+v", task.Items[0])
	}
	if task.Items[1].Stage != "denoising" || task.Items[1].Progress != 48 {
		t.Fatalf("expected item 1 updated to denoising 48%%, got %+v", task.Items[1])
	}
	if task.Progress != 69 {
		t.Fatalf("expected pipelined batch progress 69%% ((90+48)/2), got %.2f", task.Progress)
	}
}
