package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

var (
	reFatalLTX = regexp.MustCompile(`(?i)LTX worker could not start|LTX inference worker failed|could not verify this library or module|executable mapping policy was not enforced`)

	fatalBatchPatterns = []string{
		"尚未完成 Jasna 在线激活",
		"GPU 无法访问",
		"NVENC 编码测试失败",
		"LTX 运行时验证或推理失败",
		"could not verify this library or module",
	}

	videoExts = map[string]bool{
		".mp4": true, ".mkv": true, ".mov": true, ".avi": true, ".webm": true, ".flv": true, ".m4v": true,
		".ts": true, ".m2ts": true, ".wmv": true, ".mpg": true, ".mpeg": true, ".3gp": true, ".ogv": true, ".rmvb": true, ".vob": true,
	}

	cancelRequested atomic.Bool
	activeChildMu   sync.Mutex
	activeChildCmd  *exec.Cmd
)

type TaskInputManifestItem struct {
	Source     string `json:"source"` // url | rclone | shared_path | remote
	URL        string `json:"url,omitempty"`
	FileName   string `json:"file_name,omitempty"`
	RclonePath string `json:"rclone_path,omitempty"`
	Path       string `json:"path,omitempty"`
}

type TaskManifest struct {
	Runner             string                  `json:"runner,omitempty"`
	ScriptDir          string                  `json:"script_dir,omitempty"`
	ID                 string                  `json:"id"`
	PoolTaskID         string                  `json:"pool_task_id,omitempty"`
	Session            string                  `json:"session"`
	Mode               string                  `json:"mode"`
	Model              string                  `json:"model"`
	Codec              string                  `json:"codec"`
	CQ                 int                     `json:"cq"`
	LTXFast            bool                    `json:"ltx_fast"`
	LTXLargeCanvas     bool                    `json:"ltx_large_canvas"`
	LTXOverlap         int                     `json:"ltx_overlap"`
	LTXVAEEncoder      string                  `json:"ltx_vae_encoder"`
	LTXVAEDecoder      string                  `json:"ltx_vae_decoder"`
	LTXSeed            int64                   `json:"ltx_seed"`
	Upscale            string                  `json:"upscale"`
	UpscaleHeight      int                     `json:"upscale_height"`
	EncoderSettings    string                  `json:"encoder_settings,omitempty"`
	AutoUpload         bool                    `json:"auto_upload"`
	UploadMode         string                  `json:"upload_mode"`
	LocalCopyDir       string                  `json:"local_copy_dir,omitempty"`
	UploadSuffix       string                  `json:"upload_suffix,omitempty"`
	DriveDest          string                  `json:"drive_dest,omitempty"`
	RcloneConfig       string                  `json:"rclone_config,omitempty"`
	DriveChunkSize     string                  `json:"drive_chunk_size,omitempty"`
	DriveTransfers     int                     `json:"drive_transfers,omitempty"`
	GPUIndex           string                  `json:"gpu_index,omitempty"`
	InputSource        string                  `json:"input_source"`
	InputURL           string                  `json:"input_url,omitempty"`
	InputFileName      string                  `json:"input_file_name,omitempty"`
	InputRclonePath    string                  `json:"input_rclone_path,omitempty"`
	InputPath          string                  `json:"input_path,omitempty"`
	InputPaths         []string                `json:"input_paths,omitempty"`
	InputItems         []TaskInputManifestItem `json:"input_items,omitempty"`
	InputDir           string                  `json:"input_dir,omitempty"`
	OutputPath         string                  `json:"output_path,omitempty"`
	OutputDir          string                  `json:"output_dir,omitempty"`
	OutputPattern      string                  `json:"output_pattern,omitempty"`
	OutputFormat       string                  `json:"output_format,omitempty"`
	WorkDir            string                  `json:"work_dir"`
	StageDir           string                  `json:"stage_dir,omitempty"`
	JasnaRoot          string                  `json:"jasna_root"`
	MaxConcurrent      int                     `json:"max_concurrent"`
	CleanupStagedInput bool                    `json:"cleanup_staged_input,omitempty"`
	ForceStart         bool                    `json:"force_start,omitempty"`
}

type StageStep struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Status   string  `json:"status"`
	Progress float64 `json:"progress"`
	Detail   string  `json:"detail,omitempty"`
}

type TaskItemStatus struct {
	Index      int     `json:"index"`
	InputPath  string  `json:"input_path"`
	OutputPath string  `json:"output_path,omitempty"`
	RemotePath string  `json:"remote_path,omitempty"`
	Stage      string  `json:"stage"`
	Progress   float64 `json:"progress"`
	Detail     string  `json:"detail,omitempty"`
	Error      string  `json:"error,omitempty"`
	StartedAt  string  `json:"started_at,omitempty"`
	FinishedAt string  `json:"finished_at,omitempty"`
}

type TaskStatus struct {
	ID               string           `json:"id"`
	PoolTaskID       string           `json:"pool_task_id,omitempty"`
	TabID            string           `json:"tab_id"`
	TmuxSession      string           `json:"tmux_session"`
	Session          string           `json:"session"`
	Mode             string           `json:"mode"`
	Model            string           `json:"model"`
	ModelLabel       string           `json:"model_label"`
	Upscale          string           `json:"upscale,omitempty"`
	InputSource      string           `json:"input_source"`
	VideoURL         string           `json:"video_url,omitempty"`
	InputRclonePath  string           `json:"input_rclone_path,omitempty"`
	InputPath        string           `json:"input_path,omitempty"`
	InputPaths       []string         `json:"input_paths,omitempty"`
	InputDir         string           `json:"input_dir,omitempty"`
	OutputPath       string           `json:"output_path,omitempty"`
	OutputDir        string           `json:"output_dir,omitempty"`
	OutputPattern    string           `json:"output_pattern,omitempty"`
	WorkDir          string           `json:"work_dir,omitempty"`
	AutoUpload       bool             `json:"auto_upload"`
	UploadMode       string           `json:"upload_mode"`
	LocalCopyDir     string           `json:"local_copy_dir,omitempty"`
	UploadSuffix     string           `json:"upload_suffix,omitempty"`
	DriveDest        string           `json:"drive_dest,omitempty"`
	RemotePath       string           `json:"remote_path,omitempty"`
	GPUIndex         string           `json:"gpu_index,omitempty"`
	Stage            string           `json:"stage"`
	LastStage        string           `json:"last_stage,omitempty"`
	Stages           []StageStep      `json:"stages,omitempty"`
	Progress         float64          `json:"progress"`
	ProgressText     string           `json:"progress_text,omitempty"`
	NeedsConfirm     bool             `json:"needs_confirm,omitempty"`
	ConfirmPrompt    string           `json:"confirm_prompt,omitempty"`
	TmuxAlive        bool             `json:"tmux_alive"`
	LocalOnly        bool             `json:"local_only,omitempty"`
	TotalItems       int              `json:"total_items,omitempty"`
	CompletedItems   int              `json:"completed_items,omitempty"`
	FailedItems      int              `json:"failed_items,omitempty"`
	CurrentItemIndex int              `json:"current_item_index,omitempty"`
	CurrentItemName  string           `json:"current_item_name,omitempty"`
	Items            []TaskItemStatus `json:"items,omitempty"`
	ResumeCount      int              `json:"resume_count,omitempty"`
	Resumable        bool             `json:"resumable,omitempty"`
	HasResumeCache   bool             `json:"has_resume_cache,omitempty"`
	QueuedAt         string           `json:"queued_at,omitempty"`
	QueueOrder       int              `json:"queue_order,omitempty"`
	QueuePosition    int              `json:"queue_position,omitempty"`
	CreatedAt        string           `json:"created_at,omitempty"`
	StartedAt        string           `json:"started_at,omitempty"`
	UpdatedAt        string           `json:"updated_at,omitempty"`
	FinishedAt       string           `json:"finished_at,omitempty"`
	DurationSec      int64            `json:"duration_sec"`
	ExitCode         int              `json:"exit_code"`
	Error            string           `json:"error,omitempty"`
}

func recomputeTaskCounts(st *TaskStatus) {
	completed := 0
	failed := 0
	for _, it := range st.Items {
		switch it.Stage {
		case "succeeded":
			completed++
		case "failed", "cancelled":
			failed++
		}
	}
	if len(st.Items) > 0 {
		st.TotalItems = len(st.Items)
		st.CompletedItems = completed
		st.FailedItems = failed
	}
}

func setActiveChild(cmd *exec.Cmd) {
	activeChildMu.Lock()
	activeChildCmd = cmd
	activeChildMu.Unlock()
}

func interruptActiveChild() {
	activeChildMu.Lock()
	c := activeChildCmd
	activeChildMu.Unlock()
	if c != nil && c.Process != nil {
		_ = c.Process.Signal(os.Interrupt)
	}
}

func streamProcess(cmd *exec.Cmd, onLine func(line string, sep byte)) ([]string, string, int, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, "", 1, err
	}
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return nil, "", 1, err
	}
	_ = pw.Close()
	setActiveChild(cmd)
	defer func() {
		setActiveChild(nil)
		_ = pr.Close()
	}()

	var tail []string
	var fullBuf strings.Builder
	var lineBuf []byte
	readBuf := make([]byte, 256)

	flush := func(sep byte) {
		if len(lineBuf) == 0 {
			return
		}
		txt := string(lineBuf)
		lineBuf = lineBuf[:0]
		if onLine != nil {
			onLine(txt, sep)
		}
		if fullBuf.Len() < 128*1024 {
			fullBuf.WriteString(txt)
			fullBuf.WriteByte(sep)
		}
		if sep == '\n' {
			clean := strings.TrimSpace(txt)
			if clean != "" {
				tail = append(tail, truncateStr(clean, 300))
				if len(tail) > 12 {
					tail = tail[1:]
				}
			}
		}
	}

	for {
		n, readErr := pr.Read(readBuf)
		if n > 0 {
			for _, b := range readBuf[:n] {
				if b == '\n' || b == '\r' {
					flush(b)
				} else {
					lineBuf = append(lineBuf, b)
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	flush('\n')

	waitErr := cmd.Wait()
	rc := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			rc = exitErr.ExitCode()
		} else {
			rc = 1
		}
	}
	return tail, fullBuf.String(), rc, waitErr
}

func acquireProcessSlot(jasnaRoot string, maxConc int) (*os.File, int, error) {
	maxConc = clampMaxConc(maxConc)
	locksDir := filepath.Join(jasnaRoot, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return nil, 0, err
	}
	for i := 1; i <= maxConc; i++ {
		slotPath := filepath.Join(locksDir, fmt.Sprintf("slot-%d.lock", i))
		f, err := os.OpenFile(slotPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		if err := flockFile(f, true, true); err == nil {
			return f, i, nil
		}
		_ = f.Close()
	}
	return nil, 0, fmt.Errorf("已达到最大并发任务数上限 (%d/%d)，请等待已有任务完成后再试。", maxConc, maxConc)
}

func computeSHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func computeFileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, 4*1024*1024)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyDoneSHA256(shaFile, outputFile string) bool {
	raw, err := os.ReadFile(shaFile)
	if err != nil {
		return false
	}
	parts := strings.Fields(strings.TrimSpace(string(raw)))
	if len(parts) < 1 {
		return false
	}
	actual, err := computeFileSHA256(outputFile)
	if err != nil {
		return false
	}
	return strings.EqualFold(parts[0], actual) && ffprobeHasVideo(outputFile)
}

func computeSpecSignatures(m *TaskManifest, inputPath, outputPath, curTarget string, isDir bool) (primarySig, compatLegacyWorkerSig string) {
	ltxFastInt := 0
	if m.LTXFast {
		ltxFastInt = 1
	}
	ltxLargeInt := 0
	if m.LTXLargeCanvas {
		ltxLargeInt = 1
	}
	if isDir {
		pat := m.OutputPattern
		if pat == "" {
			pat = "{original}-LTX"
		}
		parts := []string{
			"dir", m.Mode, inputPath, outputPath, pat, m.Model, "cuda:0", m.Codec,
			fmt.Sprintf("%d", m.CQ), fmt.Sprintf("%d", ltxFastInt), fmt.Sprintf("%d", ltxLargeInt),
			fmt.Sprintf("%d", m.LTXOverlap), m.LTXVAEEncoder, m.LTXVAEDecoder, fmt.Sprintf("%d", m.LTXSeed),
			m.Upscale, fmt.Sprintf("%d", m.UpscaleHeight), m.EncoderSettings, curTarget,
		}
		primarySig = computeSHA256Hex(strings.Join(parts, "\x00") + "\x00")
		compatLegacyWorkerSig = computeSHA256Hex(strings.Join(parts, "\x00"))
		return primarySig, compatLegacyWorkerSig
	}
	partsPrimary := []string{
		m.Mode, inputPath, fileStatSigJasnaSh(inputPath), outputPath, m.Model, "cuda:0", m.Codec,
		fmt.Sprintf("%d", m.CQ), fmt.Sprintf("%d", ltxFastInt), fmt.Sprintf("%d", ltxLargeInt),
		fmt.Sprintf("%d", m.LTXOverlap), m.LTXVAEEncoder, m.LTXVAEDecoder, fmt.Sprintf("%d", m.LTXSeed),
		m.Upscale, fmt.Sprintf("%d", m.UpscaleHeight), m.EncoderSettings, curTarget,
	}
	partsCompat := []string{
		m.Mode, inputPath, fileStatSig(inputPath), outputPath, m.Model, "cuda:0", m.Codec,
		fmt.Sprintf("%d", m.CQ), fmt.Sprintf("%d", ltxFastInt), fmt.Sprintf("%d", ltxLargeInt),
		fmt.Sprintf("%d", m.LTXOverlap), m.LTXVAEEncoder, m.LTXVAEDecoder, fmt.Sprintf("%d", m.LTXSeed),
		m.Upscale, fmt.Sprintf("%d", m.UpscaleHeight), m.EncoderSettings, curTarget,
	}
	primarySig = computeSHA256Hex(strings.Join(partsPrimary, "\x00") + "\x00")
	compatLegacyWorkerSig = computeSHA256Hex(strings.Join(partsCompat, "\x00"))
	return primarySig, compatLegacyWorkerSig
}

func selectBestGPU(gpus []GPUDeviceInfo, busyCounts map[string]int, requested string, isColab bool) (idx string, name string, autoPicked bool, err error) {
	if isColab {
		return "0", "", false, nil
	}
	req := strings.TrimSpace(requested)
	if req != "" && !strings.EqualFold(req, "auto") {
		if len(gpus) == 0 {
			return req, "", false, nil
		}
		for _, g := range gpus {
			if strconv.Itoa(g.Index) == req {
				return req, g.Name, false, nil
			}
		}
		avail := make([]string, 0, len(gpus))
		for _, g := range gpus {
			avail = append(avail, fmt.Sprintf("#%d (%s)", g.Index, g.Name))
		}
		return "", "", false, fmt.Errorf("指定的 GPU #%s 不存在，当前节点可用 GPU: %s", req, strings.Join(avail, ", "))
	}
	if len(gpus) == 0 {
		return "0", "", false, nil
	}
	if len(gpus) == 1 {
		return strconv.Itoa(gpus[0].Index), gpus[0].Name, false, nil
	}
	sorted := make([]GPUDeviceInfo, len(gpus))
	copy(sorted, gpus)
	sort.Slice(sorted, func(i, j int) bool {
		idxI := strconv.Itoa(sorted[i].Index)
		idxJ := strconv.Itoa(sorted[j].Index)
		busyI := busyCounts[idxI]
		busyJ := busyCounts[idxJ]
		if busyI != busyJ {
			return busyI < busyJ
		}
		freeI := sorted[i].MemTotalMB - sorted[i].MemUsedMB
		freeJ := sorted[j].MemTotalMB - sorted[j].MemUsedMB
		if freeI != freeJ {
			return freeI > freeJ
		}
		if sorted[i].UtilPercent != sorted[j].UtilPercent {
			return sorted[i].UtilPercent < sorted[j].UtilPercent
		}
		return sorted[i].Index < sorted[j].Index
	})
	chosen := sorted[0]
	return strconv.Itoa(chosen.Index), chosen.Name, true, nil
}

func collectActiveTaskGPUCounts(excludeTaskID string) map[string]int {
	counts := make(map[string]int)
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	for _, p := range paths {
		var t TaskStatus
		if loadJSON(p, &t) != nil {
			continue
		}
		tid := t.ID
		if tid == "" {
			tid = filepath.Base(filepath.Dir(p))
		}
		if tid == excludeTaskID || !isActiveTaskStage(t.Stage) {
			continue
		}
		tname := t.TmuxSession
		if tname == "" {
			tname = "cw_" + tid
		}
		if !tmuxAlive(tname) {
			continue
		}
		gIdx := strings.TrimSpace(t.GPUIndex)
		if gIdx == "" || strings.EqualFold(gIdx, "auto") {
			gIdx = "0"
		}
		counts[gIdx]++
	}
	return counts
}

func runJasnaProcess(m *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logLineRaw func(string, byte)) ([]string, int, error) {
	jasnaRoot := resolveJasnaRoot(m.JasnaRoot)
	curDir := filepath.Join(jasnaRoot, "current")
	jasnaBin := filepath.Join(curDir, "jasna")
	if !isExecFile(jasnaBin) {
		return nil, 1, fmt.Errorf("尚未检测到 Jasna 运行时 (%s)，请先完成部署安装", jasnaBin)
	}

	_ = os.MkdirAll(filepath.Join(jasnaRoot, "config-online"), 0o700)
	installLock, err := os.OpenFile(filepath.Join(jasnaRoot, "install.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		defer installLock.Close()
		if err := flockFile(installLock, false, true); err != nil {
			return nil, 1, errors.New("正在安装或更新，请稍后重试。")
		}
	}

	if err := ensureColabNvidiaLibs(logBoth); err != nil {
		return nil, 1, err
	}

	inputPath = expandHomeTilde(inputPath)
	outputPath = expandHomeTilde(outputPath)
	absIn, err := filepath.Abs(inputPath)
	if err == nil {
		inputPath = absIn
	}
	if isDir {
		if !dirExists(inputPath) {
			return nil, 1, errors.New("请指定存在的本地视频目录。")
		}
		entries, err := os.ReadDir(inputPath)
		if err != nil {
			return nil, 1, err
		}
		hasFile := false
		for _, e := range entries {
			if !e.IsDir() {
				hasFile = true
				break
			}
		}
		if !hasFile {
			return nil, 1, errors.New("输入目录为空，未找到任何文件。")
		}
	} else {
		if !fileExists(inputPath) {
			return nil, 1, errors.New("请指定存在的本地输入视频。")
		}
		if !ffprobeHasVideo(inputPath) {
			return nil, 1, errors.New("输入文件无法读取为视频。")
		}
	}

	if absOut, err := filepath.Abs(outputPath); err == nil {
		outputPath = absOut
	}
	if isDir {
		if outputPath == inputPath || fileExists(outputPath) {
			return nil, 1, errors.New("输出目录不能与输入目录相同，且不能是已存在的普通文件。")
		}
		if err := os.MkdirAll(outputPath, 0o755); err != nil {
			return nil, 1, err
		}
	} else {
		if outputPath == inputPath {
			return nil, 1, errors.New("输出与输入指向同一文件。")
		}
		if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
			return nil, 1, err
		}
	}

	workDir := m.WorkDir
	if workDir == "" {
		if isDir {
			workDir = filepath.Join(outputPath, ".jasna-work")
		} else {
			workDir = filepath.Join(filepath.Dir(outputPath), ".jasna-work")
		}
	}

	keyInput := outputPath
	if isDir {
		keyInput = "dir:" + outputPath
	}
	key := computeSHA256Hex(keyInput)[:24]
	jobDir := filepath.Join(workDir, key)
	jobWork := filepath.Join(jobDir, "work")
	if err := os.MkdirAll(jobWork, 0o700); err != nil {
		return nil, 1, err
	}

	jobLock, err := os.OpenFile(filepath.Join(jobDir, "job.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, 1, err
	}
	defer jobLock.Close()
	if err := flockFile(jobLock, true, true); err != nil {
		return nil, 1, errors.New("该输出路径已有任务正在处理。")
	}

	curTarget, _ := filepath.EvalSymlinks(curDir)
	if curTarget == "" {
		curTarget = curDir
	}
	sig, compatSig := computeSpecSignatures(m, inputPath, outputPath, curTarget, isDir)
	specPath := filepath.Join(jobDir, "spec")
	if existingSpec, err := os.ReadFile(specPath); err == nil {
		trimmedSpec := strings.TrimSpace(string(existingSpec))
		if trimmedSpec != sig && trimmedSpec != compatSig {
			return nil, 1, errors.New("输入或处理规格已变化，请使用不同输出路径或新工作目录。")
		}
		hasResume := false
		_ = filepath.WalkDir(jobWork, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr == nil && d.IsDir() && d.Name() == ".jasna-resume" {
				hasResume = true
				return filepath.SkipAll
			}
			return nil
		})
		if hasResume {
			logBoth("[jasna-studio] 检测到已有工作目录规格一致，启用断点续传模式...")
		}
	} else {
		if !isDir {
			if _, statErr := os.Stat(outputPath); statErr == nil {
				return nil, 1, errors.New("输出文件已存在，拒绝覆盖。")
			}
		}
		if err := writeFileAtomic(specPath, []byte(sig+"\n"), 0o600); err != nil {
			return nil, 1, err
		}
	}

	if isDir {
		if fileExists(filepath.Join(jobDir, "done.dir")) && os.Getenv("JASNA_FORCE_RECHECK") != "1" {
			logBoth("[jasna-studio] 目录批处理任务已完成，跳过重复推理。")
			return nil, 0, nil
		}
	} else {
		if fileExists(filepath.Join(jobDir, "done.sha256")) {
			if verifyDoneSHA256(filepath.Join(jobDir, "done.sha256"), outputPath) {
				logBoth("[jasna-studio] 任务已完成，跳过重复推理。")
				return nil, 0, nil
			}
			return nil, 1, errors.New("已完成的输出文件校验失败。")
		}
	}

	if !hasCmd("nvidia-smi") || exec.Command("nvidia-smi").Run() != nil {
		return nil, 1, errors.New("GPU 无法访问，先排查 NVIDIA 驱动。")
	}
	gpuIdx := strings.TrimSpace(m.GPUIndex)
	if gpuIdx == "" || strings.EqualFold(gpuIdx, "auto") {
		gpuIdx = "0"
	}
	if err := testNVENC(jasnaRoot, m.Codec, gpuIdx); err != nil {
		return nil, 1, err
	}

	if strings.HasPrefix(m.Model, "ltx") && detectIsColabEnv() {
		logBoth("[jasna-studio] 提示：Colab 非官方支持环境（Issue #768），已确保驱动库注册到 /usr/lib64/nvidia 与 ldconfig，继续运行官方程序。")
	}

	markerPath := filepath.Join(jobDir, "export.ok")
	_ = os.Remove(markerPath)

	jasnaArgs := []string{
		"--input", inputPath,
		"--output", outputPath,
		"--device", "cuda:0",
		"--restoration-model-name", m.Model,
		"--codec", m.Codec,
		"--cq", fmt.Sprintf("%d", m.CQ),
		"--working-directory", jobWork,
		"--log-level", "info",
	}
	if isDir {
		pat := m.OutputPattern
		if pat == "" {
			pat = "{original}-LTX"
		}
		jasnaArgs = append(jasnaArgs, "--output-pattern", pat)
	}
	if strings.HasPrefix(m.Model, "ltx") {
		jasnaArgs = append(jasnaArgs,
			"--ltx-overlap", fmt.Sprintf("%d", m.LTXOverlap),
			"--ltx-vae-encoder", m.LTXVAEEncoder,
			"--ltx-vae-decoder", m.LTXVAEDecoder,
			"--ltx-seed", fmt.Sprintf("%d", m.LTXSeed),
		)
		if m.LTXFast {
			jasnaArgs = append(jasnaArgs, "--ltx-fast")
		}
		if m.LTXLargeCanvas {
			jasnaArgs = append(jasnaArgs, "--ltx-large-canvas")
		}
		if m.Mode == "trial" {
			jasnaArgs = append(jasnaArgs, "--ltx-trial")
		}
	}
	if m.Upscale != "" && m.Upscale != "none" {
		jasnaArgs = append(jasnaArgs, "--upscale", m.Upscale, "--upscale-height", fmt.Sprintf("%d", m.UpscaleHeight))
	}
	if m.EncoderSettings != "" {
		jasnaArgs = append(jasnaArgs, "--encoder-settings", m.EncoderSettings)
	}

	self := selfExePath()
	if isDir {
		tsvPath := filepath.Join(jobDir, "exported.tsv")
		hookCmd := fmt.Sprintf("%s post-export-hook --task-id %s --marker %s --exported-tsv %s --input {input} --output {output}",
			shellQuote(self), shellQuote(taskID), shellQuote(markerPath), shellQuote(tsvPath))
		jasnaArgs = append(jasnaArgs, "--post-export-video-command", hookCmd)
	} else {
		hookCmd := fmt.Sprintf("%s post-export-hook --marker %s", shellQuote(self), shellQuote(markerPath))
		jasnaArgs = append(jasnaArgs, "--post-export-video-command", hookCmd)
	}

	latestLog := filepath.Join(jobDir, "latest.log")
	if m.Mode == "trial" {
		logBoth("[jasna-studio] 开始试用测速，日志：" + latestLog)
	} else {
		logBoth("[jasna-studio] 开始正式处理，日志：" + latestLog)
	}

	latestFile, _ := os.OpenFile(latestLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if latestFile != nil {
		defer latestFile.Close()
	}

	cmd := exec.Command(jasnaBin, jasnaArgs...)
	cmd.Dir = curDir
	env := buildJasnaEnv(jasnaRoot, "", true)
	if gpuIdx != "" && gpuIdx != "auto" {
		env = append(env, "CUDA_VISIBLE_DEVICES="+gpuIdx)
	}
	cmd.Env = env
	tail, combined, rc, runErr := streamProcess(cmd, func(txt string, sep byte) {
		if logLineRaw != nil {
			logLineRaw(txt, sep)
		}
		if latestFile != nil {
			_, _ = latestFile.WriteString(txt + string(sep))
		}
	})

	if cancelRequested.Load() {
		return tail, rc, errors.New("用户手动取消")
	}
	if runErr != nil || rc != 0 {
		if rc == 0 {
			rc = 1
		}
		return tail, rc, fmt.Errorf("Jasna 执行失败（退出码 %d），请检查日志。", rc)
	}
	if reFatalLTX.MatchString(combined) {
		return tail, 1, errors.New("LTX 运行时验证或推理失败。")
	}
	if m.Mode == "trial" {
		logBoth("[jasna-studio] 试用结束（仅测速，不代表真实修复成功）。")
		return tail, 0, nil
	}

	if isDir {
		tsvPath := filepath.Join(jobDir, "exported.tsv")
		tsvInfo, tsvErr := os.Stat(tsvPath)
		if !fileExists(markerPath) && (tsvErr != nil || tsvInfo.Size() == 0) {
			if !hasNonEmptyVideoInDir(outputPath) {
				return tail, 1, errors.New("未收到官方导出成功回调且输出目录无有效视频文件。")
			}
		}
		_ = writeFileAtomic(filepath.Join(jobDir, "done.dir"), []byte("ok\n"), 0o600)
		logBoth("目录批处理成功：" + outputPath)
		return tail, 0, nil
	}

	if !fileExists(markerPath) {
		if !ffprobeHasVideo(outputPath) {
			return tail, 1, errors.New("未收到官方导出成功回调。")
		}
		logBoth("[jasna-studio] 提示：未检测到回调标记，但输出视频已存在且通过 FFprobe 校验，继续后续流程。")
	}
	if !ffprobeHasVideo(outputPath) {
		return tail, 1, errors.New("输出视频校验失败。")
	}
	hexSum, err := computeFileSHA256(outputPath)
	if err != nil {
		return tail, 1, err
	}
	if err := writeFileAtomic(filepath.Join(jobDir, "done.sha256"), []byte(hexSum+"  "+outputPath+"\n"), 0o600); err != nil {
		return tail, 1, err
	}
	logBoth("正式处理成功：" + outputPath)
	return tail, 0, nil
}

func hasNonEmptyVideoInDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".mp4" && ext != ".mkv" && ext != ".mov" {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

func cmdTaskRun(args []string) error {
	var taskID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--task-id" && i+1 < len(args) {
			taskID = args[i+1]
			i++
		}
	}
	if taskID == "" {
		return errors.New("missing --task-id")
	}

	tdir := filepath.Join(stateBase, taskID)
	manifestPath := filepath.Join(tdir, "manifest.json")
	stPath := filepath.Join(tdir, "status.json")
	logPath := filepath.Join(tdir, "task.log")

	var m TaskManifest
	if err := loadJSON(manifestPath, &m); err != nil {
		return fmt.Errorf("读取任务清单失败: %w", err)
	}
	m.JasnaRoot = resolveJasnaRoot(m.JasnaRoot)
	maxConc := clampMaxConc(m.MaxConcurrent)
	if envConc := os.Getenv("JASNA_MAX_CONCURRENT"); envConc != "" {
		var parsed int
		if _, err := fmt.Sscanf(envConc, "%d", &parsed); err == nil && parsed > 0 {
			maxConc = clampMaxConc(parsed)
		}
	}

	var st TaskStatus
	if err := loadJSON(stPath, &st); err != nil {
		return fmt.Errorf("读取任务状态失败: %w", err)
	}
	tmuxName := st.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + taskID
	}

	taskCtx, taskCancel := context.WithCancel(context.Background())
	defer taskCancel()

	cancelRequested.Store(false)
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for sig := range sigCh {
			cancelRequested.Store(true)
			taskCancel()
			msg := fmt.Sprintf("[jasna-studio] 收到停止信号 (%v)，正在优雅中断当前视频以保留断点缓存...", sig)
			fmt.Println(msg)
			appendLog(logPath, msg)
			interruptActiveChild()
		}
	}()
	defer func() {
		signal.Stop(sigCh)
		close(sigCh)
		_ = dispatchNextWaiting(tmuxName, maxConc, m.JasnaRoot)
	}()

	logBoth := func(msg string) {
		fmt.Println(msg)
		appendLog(logPath, msg)
	}
	logRaw := func(txt string, sep byte) {
		fmt.Print(txt + string(sep))
		if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = lf.WriteString(txt + string(sep))
			_ = lf.Close()
		}
	}

	setStage := func(stage string, rc int, errMsg, rpath, outp string) {
		_ = loadJSON(stPath, &st)
		if stage == "downloading" || stage == "activating" || stage == "processing" || stage == "uploading" {
			logBoth(fmt.Sprintf("=== [COLAB_STAGE:%s] ===", stage))
			st.LastStage = stage
			if st.StartedAt == "" {
				st.StartedAt = utcNow()
			}
		}
		st.Stage = stage
		st.ExitCode = rc
		if errMsg != "" {
			st.Error = errMsg
		} else if stage == "queued" || stage == "processing" || stage == "uploading" || stage == "succeeded" {
			st.Error = ""
		}
		if rpath != "" {
			st.RemotePath = rpath
		}
		if outp != "" {
			st.OutputPath = outp
		}
		now := utcNow()
		st.UpdatedAt = now
		if stage == "succeeded" || stage == "failed" || stage == "cancelled" {
			st.FinishedAt = now
		} else {
			st.FinishedAt = ""
		}
		recomputeTaskCounts(&st)
		_ = saveJSONAtomic(stPath, st)
	}

	slotFile, _, slotErr := acquireProcessSlot(m.JasnaRoot, maxConc)
	if slotErr != nil {
		logBoth("[jasna-studio] 错误：" + slotErr.Error())
		setStage("failed", 1, slotErr.Error(), "", "")
		return slotErr
	}
	defer slotFile.Close()

	rawRequestedGPU := strings.TrimSpace(m.GPUIndex)
	wasExplicitGPU := rawRequestedGPU != "" && !strings.EqualFold(rawRequestedGPU, "auto")
	resolvedGPU, resolvedGPUName, autoPickedGPU, gpuErr := selectBestGPU(
		queryAllGPUs(),
		collectActiveTaskGPUCounts(taskID),
		rawRequestedGPU,
		detectIsColabEnv(),
	)
	if gpuErr != nil {
		logBoth("[jasna-studio] 错误：" + gpuErr.Error())
		setStage("failed", 1, gpuErr.Error(), "", "")
		return gpuErr
	}
	if !detectIsColabEnv() {
		m.GPUIndex = resolvedGPU
		_ = loadJSON(stPath, &st)
		st.GPUIndex = resolvedGPU
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		if autoPickedGPU {
			logBoth(fmt.Sprintf("[jasna-studio] 多卡自动调度：已选择空闲 GPU #%s (%s)", resolvedGPU, resolvedGPUName))
		} else if wasExplicitGPU && resolvedGPUName != "" {
			logBoth(fmt.Sprintf("[jasna-studio] 使用指定 GPU #%s (%s)", resolvedGPU, resolvedGPUName))
		}
	}

	if _, err := syncRcloneConfig(m.JasnaRoot, m.RcloneConfig); err != nil {
		logBoth("[jasna-studio] 同步 rclone.conf 失败: " + err.Error())
	}

	if m.Mode == "run" && strings.HasPrefix(m.Model, "ltx") {
		if !checkActivationStatus(m.JasnaRoot) {
			msg := "当前设备尚未完成 Jasna 在线激活，请先在控制台输入激活码完成一次性在线激活"
			logBoth("[jasna-studio] 错误：" + msg)
			setStage("failed", 1, msg, "", "")
			return errors.New(msg)
		}
	}

	switch m.InputSource {
	case "batch":
		return runBatchMode(taskCtx, &m, &st, tdir, stPath, setStage, logBoth, logRaw)
	case "dir":
		return runDirMode(&m, &st, tdir, stPath, setStage, logBoth, logRaw)
	default:
		return runSingleMode(taskCtx, &m, &st, tdir, stPath, setStage, logBoth, logRaw)
	}
}

func sanitizeStageFileName(raw string) string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if raw == "" {
		return ""
	}
	base := path.Base(raw)
	var b strings.Builder
	for _, r := range base {
		if r < 32 || r == '/' || r == '\\' || r == 127 || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimLeft(strings.TrimSpace(b.String()), ".")
	if clean == "" || clean == "." || clean == ".." {
		return ""
	}
	return clean
}

func resolveStageFileName(item TaskInputManifestItem, fallbackIdx int) string {
	if name := sanitizeStageFileName(item.FileName); name != "" {
		if !strings.Contains(name, ".") {
			return name + ".mp4"
		}
		return name
	}
	switch strings.ToLower(strings.TrimSpace(item.Source)) {
	case "url":
		if u, err := url.Parse(strings.TrimSpace(item.URL)); err == nil {
			p := strings.TrimSpace(u.Path)
			if p != "" && p != "/" {
				base := path.Base(p)
				if dec, err := url.PathUnescape(base); err == nil && dec != "" {
					base = dec
				}
				if clean := sanitizeStageFileName(base); clean != "" {
					if !strings.Contains(clean, ".") {
						return clean + ".mp4"
					}
					return clean
				}
			}
		}
	case "rclone":
		rp := strings.TrimSpace(item.RclonePath)
		if idx := strings.Index(rp, ":"); idx >= 0 {
			rp = rp[idx+1:]
		}
		if clean := sanitizeStageFileName(path.Base(strings.ReplaceAll(rp, "\\", "/"))); clean != "" {
			if !strings.Contains(clean, ".") {
				return clean + ".mp4"
			}
			return clean
		}
	}
	if fallbackIdx > 0 {
		return fmt.Sprintf("video_%d.mp4", fallbackIdx)
	}
	return "input.mp4"
}

func stageTaskInput(
	ctx context.Context,
	m *TaskManifest,
	item TaskInputManifestItem,
	stageDir string,
	idxHint int,
	logBoth func(string),
	logRaw func(string, byte),
) (localPath string, staged bool, err error) {
	srcType := strings.ToLower(strings.TrimSpace(item.Source))
	if srcType == "" {
		srcType = strings.ToLower(strings.TrimSpace(m.InputSource))
	}
	switch srcType {
	case "", "remote", "shared_path":
		p := expandHomeTilde(strings.TrimSpace(item.Path))
		if p == "" {
			p = expandHomeTilde(strings.TrimSpace(m.InputPath))
		}
		if p == "" {
			return "", false, errors.New("输入视频路径为空")
		}
		if absP, absErr := filepath.Abs(p); absErr == nil {
			p = absP
		}
		if !fileExists(p) {
			return "", false, fmt.Errorf("输入视频不存在: %s", p)
		}
		return p, false, nil

	case "url":
		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" {
			return "", false, errors.New("视频直链 URL 不能为空")
		}
		if stageDir == "" {
			stageDir = filepath.Join(filepath.Dir(m.WorkDir), "inputs")
		}
		if err := os.MkdirAll(stageDir, 0o755); err != nil {
			return "", false, err
		}
		fileName := resolveStageFileName(item, idxHint)
		if idxHint > 0 {
			ext := filepath.Ext(fileName)
			stem := strings.TrimSuffix(fileName, ext)
			fileName = fmt.Sprintf("%02d_%s%s", idxHint, stem, ext)
		}
		dst := filepath.Join(stageDir, fileName)
		if st, stErr := os.Stat(dst); stErr == nil && !st.IsDir() && st.Size() > 0 {
			if ffprobeHasVideo(dst) {
				if logBoth != nil {
					logBoth("[jasna-studio] 检测到已拉取的视频缓存，跳过重复下载: " + dst)
				}
				return dst, true, nil
			}
			_ = os.Remove(dst)
		}
		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 正在从直链拉取视频: %s -> %s", rawURL, dst))
		}
		dlErr := downloadFileHTTP(ctx, rawURL, dst, false, func(msg string) {
			if logBoth != nil {
				logBoth("[jasna-studio] " + msg)
			}
		}, func(pct float64, detail string) {
			if logBoth != nil {
				logBoth(fmt.Sprintf("%.1f%%|%s", pct, detail))
			}
		})
		if dlErr != nil {
			return "", false, dlErr
		}
		return dst, true, nil

	case "rclone":
		rclonePath := strings.TrimSpace(item.RclonePath)
		if rclonePath == "" {
			rclonePath = strings.TrimSpace(m.InputRclonePath)
		}
		if rclonePath == "" {
			return "", false, errors.New("rclone 远程路径不能为空")
		}
		if !hasCmd("rclone") {
			return "", false, errors.New("当前节点未安装 rclone，无法拉取远程文件")
		}
		if stageDir == "" {
			stageDir = filepath.Join(filepath.Dir(m.WorkDir), "inputs")
		}
		if err := os.MkdirAll(stageDir, 0o755); err != nil {
			return "", false, err
		}
		fileName := resolveStageFileName(item, idxHint)
		if idxHint > 0 {
			ext := filepath.Ext(fileName)
			stem := strings.TrimSuffix(fileName, ext)
			fileName = fmt.Sprintf("%02d_%s%s", idxHint, stem, ext)
		}
		dst := filepath.Join(stageDir, fileName)
		if st, stErr := os.Stat(dst); stErr == nil && !st.IsDir() && st.Size() > 0 {
			if ffprobeHasVideo(dst) {
				if logBoth != nil {
					logBoth("[jasna-studio] 检测到已拉取的 rclone 视频缓存，跳过重复拉取: " + dst)
				}
				return dst, true, nil
			}
			_ = os.Remove(dst)
		}
		if _, err := syncRcloneConfig(m.JasnaRoot, m.RcloneConfig); err != nil && logBoth != nil {
			logBoth("[jasna-studio] 同步 rclone.conf 警告: " + err.Error())
		}
		rcPath := findRcloneConfigPath(m.JasnaRoot)
		if rcPath == "" {
			return "", false, errors.New("当前节点缺少有效的 rclone.conf 配置")
		}
		tmpDst := dst + ".part"
		_ = os.Remove(tmpDst)
		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 正在通过 rclone 拉取视频: %s -> %s", rclonePath, dst))
		}
		cmd := exec.CommandContext(ctx, "rclone", "copyto", rclonePath, tmpDst,
			"--retries", "5", "--low-level-retries", "10",
			"--stats", "2s", "--stats-one-line", "--stats-log-level", "NOTICE",
		)
		_ = os.Chmod(rcPath, 0o600)
		cmd.Env = append(os.Environ(), "RCLONE_CONFIG="+rcPath)
		_, _, rc, runErr := streamProcess(cmd, func(txt string, sep byte) {
			if logRaw != nil {
				logRaw(txt, sep)
			} else if logBoth != nil {
				logBoth(txt)
			}
		})
		if cancelRequested.Load() || ctx.Err() != nil {
			_ = os.Remove(tmpDst)
			return "", false, errors.New("用户手动取消")
		}
		if runErr != nil || rc != 0 {
			_ = os.Remove(tmpDst)
			return "", false, fmt.Errorf("rclone 拉取视频失败 (退出码 %d)", rc)
		}
		if !ffprobeHasVideo(tmpDst) {
			_ = os.Remove(tmpDst)
			return "", false, errors.New("rclone 拉取的文件不是有效视频或缺少视频流")
		}
		if err := os.Rename(tmpDst, dst); err != nil {
			_ = os.Remove(tmpDst)
			return "", false, err
		}
		if logBoth != nil {
			logBoth("[jasna-studio] rclone 拉取完成: " + dst)
		}
		return dst, true, nil

	default:
		return "", false, fmt.Errorf("不支持的输入来源类型: %s", srcType)
	}
}

func cleanupStagedFileIfSafe(stageDir, stagedPath string, logBoth func(string)) {
	if stageDir == "" || stagedPath == "" {
		return
	}
	absDir, err1 := filepath.Abs(stageDir)
	absFile, err2 := filepath.Abs(stagedPath)
	if err1 != nil || err2 != nil {
		return
	}
	rel, err := filepath.Rel(absDir, absFile)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	if err := os.Remove(absFile); err == nil && logBoth != nil {
		logBoth("[jasna-studio] 已自动清理临时拉取的源视频: " + absFile)
	}
}

func resolveTaskStageDir(m *TaskManifest) string {
	if m != nil && strings.TrimSpace(m.StageDir) != "" {
		return expandHomeTilde(strings.TrimSpace(m.StageDir))
	}
	if m != nil && strings.TrimSpace(m.WorkDir) != "" {
		return filepath.Join(filepath.Dir(m.WorkDir), "inputs")
	}
	return filepath.Join(stateBase, "inputs")
}

func runSingleMode(ctx context.Context, m *TaskManifest, st *TaskStatus, tdir, stPath string, setStage func(string, int, string, string, string), logBoth func(string), logRaw func(string, byte)) error {
	outputFile := m.OutputPath
	inferDoneFile := filepath.Join(tdir, "infer.done")
	stageDir := resolveTaskStageDir(m)
	if outputFile != "" {
		outParent := filepath.Dir(outputFile)
		if err := os.MkdirAll(outParent, 0o755); err != nil {
			errMsg := fmt.Sprintf("创建输出目录失败 (%s): %v", outParent, err)
			logBoth("[jasna-studio] " + errMsg)
			setStage("failed", 1, errMsg, "", "")
			return errors.New(errMsg)
		}
	}
	var resolvedOut string
	if fileExists(inferDoneFile) {
		resolvedOut = resolveLocalOutput(outputFile, m.UploadSuffix, "")
	}

	stagedSource := false
	inputPath := m.InputPath
	if resolvedOut != "" {
		outputFile = resolvedOut
		logBoth("[jasna-studio] 检测到推理已完成，跳过推理直接继续后续阶段: " + outputFile)
	} else {
		srcType := strings.ToLower(strings.TrimSpace(m.InputSource))
		if srcType == "url" || srcType == "rclone" || srcType == "shared_path" {
			item := TaskInputManifestItem{
				Source:     srcType,
				URL:        m.InputURL,
				FileName:   m.InputFileName,
				RclonePath: m.InputRclonePath,
				Path:       m.InputPath,
			}
			if srcType == "url" || srcType == "rclone" {
				setStage("downloading", 0, "", "", "")
			}
			var stageErr error
			inputPath, stagedSource, stageErr = stageTaskInput(ctx, m, item, stageDir, 0, logBoth, logRaw)
			if cancelRequested.Load() {
				setStage("cancelled", 130, "用户手动取消", "", "")
				return errors.New("用户手动取消")
			}
			if stageErr != nil {
				logBoth("[jasna-studio] 拉取输入视频失败: " + stageErr.Error())
				setStage("failed", 1, stageErr.Error(), "", "")
				return stageErr
			}
			m.InputPath = inputPath
			_ = loadJSON(stPath, st)
			st.InputPath = inputPath
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
		}

		setStage("processing", 0, "", "", "")
		_, rc, err := runJasnaProcess(m, m.ID, inputPath, outputFile, false, logBoth, logRaw)
		if cancelRequested.Load() {
			setStage("cancelled", 130, "用户手动取消", "", "")
			return errors.New("用户手动取消")
		}
		if err != nil {
			logBoth("[jasna-studio] 错误：" + err.Error())
			setStage("failed", rc, err.Error(), "", "")
			return err
		}
		if m.Mode == "run" {
			_ = writeFileAtomic(inferDoneFile, []byte("ok\n"), 0o600)
		}
	}

	remotePath := ""
	if m.AutoUpload && m.Mode == "run" && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none" {
		setStage("uploading", 0, "", "", outputFile)
		var upErr error
		destTarget := effectiveUploadDest(m.UploadMode, m.DriveDest, m.LocalCopyDir)
		remotePath, upErr = uploadOneFile(
			outputFile, m.UploadMode, m.UploadSuffix, destTarget, m.JasnaRoot,
			m.DriveChunkSize, m.DriveTransfers, "", logBoth,
			func(renamed string) {
				outputFile = renamed
				_ = loadJSON(stPath, st)
				st.OutputPath = renamed
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
			},
		)
		if upErr != nil {
			logBoth("[jasna-studio] 上传失败: " + upErr.Error())
			setStage("failed", 1, upErr.Error(), "", outputFile)
			return upErr
		}
	}

	if m.CleanupStagedInput && stagedSource {
		cleanupStagedFileIfSafe(stageDir, inputPath, logBoth)
	}

	setStage("succeeded", 0, "", remotePath, outputFile)
	logBoth("[jasna-studio] Jasna 任务完成！输出文件: " + outputFile)
	return nil
}

func runBatchMode(ctx context.Context, m *TaskManifest, st *TaskStatus, tdir, stPath string, setStage func(string, int, string, string, string), logBoth func(string), logRaw func(string, byte)) error {
	if m.OutputDir != "" {
		if err := os.MkdirAll(m.OutputDir, 0o755); err != nil {
			errMsg := fmt.Sprintf("创建批量输出目录失败 (%s): %v", m.OutputDir, err)
			logBoth("[jasna-studio] " + errMsg)
			setStage("failed", 1, errMsg, "", "")
			return errors.New(errMsg)
		}
	}
	if err := os.MkdirAll(m.WorkDir, 0o700); err != nil {
		errMsg := fmt.Sprintf("创建工作目录失败 (%s): %v", m.WorkDir, err)
		logBoth("[jasna-studio] " + errMsg)
		setStage("failed", 1, errMsg, "", "")
		return errors.New(errMsg)
	}
	stageDir := resolveTaskStageDir(m)

	total := len(st.Items)
	autoUpload := m.AutoUpload && m.Mode == "run" && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none"
	logBoth(fmt.Sprintf("[jasna-studio] 开始顺序队列处理: 共 %d 部视频 (模型: %s, 模式: %s)", total, m.Model, m.Mode))

	for idx := 0; idx < total; idx++ {
		if cancelRequested.Load() {
			st.Items[idx].Stage = "cancelled"
			st.Items[idx].Error = "用户手动取消"
			st.Items[idx].FinishedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			break
		}
		it := &st.Items[idx]
		if it.Stage == "succeeded" {
			logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 已完成，跳过: %s", idx+1, total, it.InputPath))
			continue
		}

		inPath := it.InputPath
		outPath := it.OutputPath
		stemName := filepath.Base(inPath)
		if stemName == "" || stemName == "." {
			stemName = fmt.Sprintf("item_%d", idx+1)
		}
		st.CurrentItemIndex = idx
		st.CurrentItemName = stemName
		if it.StartedAt == "" {
			it.StartedAt = utcNow()
		}
		it.FinishedAt = ""
		outRef := m.OutputDir
		if outRef == "" {
			outRef = outPath
		}

		inferMarker := filepath.Join(tdir, fmt.Sprintf("infer_done_%d", idx))
		var existingOut string
		if fileExists(inferMarker) {
			existingOut = resolveLocalOutput(outPath, m.UploadSuffix, "")
		}

		stagedSource := false
		if existingOut != "" {
			outPath = existingOut
			it.OutputPath = outPath
			logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 检测到已完成推理输出 (%s)，跳过推理直接进入后续阶段", idx+1, total, outPath))
		} else {
			if idx < len(m.InputItems) {
				itemCfg := m.InputItems[idx]
				srcType := strings.ToLower(strings.TrimSpace(itemCfg.Source))
				if srcType == "url" || srcType == "rclone" || srcType == "shared_path" {
					if srcType == "url" || srcType == "rclone" {
						it.Stage = "downloading"
						it.Error = ""
						it.Progress = 0
						it.Detail = "正在拉取源视频 " + stemName
						setStage("downloading", 0, "", st.RemotePath, outRef)
					}
					resolvedIn, isStaged, stageErr := stageTaskInput(ctx, m, itemCfg, stageDir, idx+1, logBoth, logRaw)
					if cancelRequested.Load() {
						it.Stage = "cancelled"
						it.Error = "用户手动取消"
						it.FinishedAt = utcNow()
						setStage("cancelled", 130, "用户手动取消", "", "")
						return errors.New("用户手动取消")
					}
					if stageErr != nil {
						errMsg := truncateStr(stageErr.Error(), 400)
						it.Stage = "failed"
						it.Error = errMsg
						it.Detail = errMsg
						it.FinishedAt = utcNow()
						recomputeTaskCounts(st)
						st.UpdatedAt = utcNow()
						_ = saveJSONAtomic(stPath, st)
						logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 拉取失败: %s", idx+1, total, errMsg))
						continue
					}
					inPath = resolvedIn
					stagedSource = isStaged
					it.InputPath = inPath
					stemName = filepath.Base(inPath)
					st.CurrentItemName = stemName
				}
			}

			it.Stage = "processing"
			it.Error = ""
			it.Progress = 0
			it.Detail = "准备处理 " + stemName
			setStage("processing", 0, "", st.RemotePath, outRef)
			logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 开始处理: %s -> %s", idx+1, total, inPath, outPath))

			tail, rc, runErr := runJasnaProcess(m, m.ID, inPath, outPath, false, logBoth, logRaw)
			if cancelRequested.Load() {
				it.Stage = "cancelled"
				it.Error = "用户手动取消"
				it.FinishedAt = utcNow()
				setStage("cancelled", 130, "用户手动取消", "", "")
				return errors.New("用户手动取消")
			}
			if runErr != nil {
				errMsg := runErr.Error()
				if len(tail) > 0 {
					start := len(tail) - 3
					if start < 0 {
						start = 0
					}
					errMsg = strings.Join(tail[start:], " | ")
				}
				it.Stage = "failed"
				it.Error = truncateStr(errMsg, 400)
				it.Detail = it.Error
				it.FinishedAt = utcNow()
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 失败: %s", idx+1, total, errMsg))
				for _, pat := range fatalBatchPatterns {
					if strings.Contains(errMsg, pat) {
						setStage("failed", rc, fmt.Sprintf("致命环境错误 (%s): %s", stemName, errMsg), "", "")
						return fmt.Errorf("致命环境错误: %s", errMsg)
					}
				}
				continue
			}
			if m.Mode == "run" {
				_ = writeFileAtomic(inferMarker, []byte("ok\n"), 0o600)
			}
		}

		if autoUpload {
			it.Stage = "uploading"
			it.Detail = "正在上传/归档输出..."
			setStage("uploading", 0, "", st.RemotePath, outRef)
			destTarget := effectiveUploadDest(m.UploadMode, m.DriveDest, m.LocalCopyDir)
			rpath, upErr := uploadOneFile(
				outPath, m.UploadMode, m.UploadSuffix, destTarget, m.JasnaRoot,
				m.DriveChunkSize, m.DriveTransfers, "", logBoth,
				func(renamed string) {
					outPath = renamed
					it.OutputPath = renamed
					_ = saveJSONAtomic(stPath, st)
				},
			)
			if upErr != nil {
				it.Stage = "failed"
				it.Error = truncateStr(upErr.Error(), 400)
				it.Detail = it.Error
				it.FinishedAt = utcNow()
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 上传失败: %v", idx+1, total, upErr))
				continue
			}
			it.RemotePath = rpath
			if rpath != "" {
				st.RemotePath = rpath
			}
		}

		if m.CleanupStagedInput && stagedSource {
			cleanupStagedFileIfSafe(stageDir, inPath, logBoth)
		}

		it.Stage = "succeeded"
		it.Progress = 100
		it.Error = ""
		it.Detail = "已完成"
		if it.RemotePath != "" {
			it.Detail += " -> " + it.RemotePath
		}
		it.FinishedAt = utcNow()
		recomputeTaskCounts(st)
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		logBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 完成: %s", idx+1, total, it.OutputPath))
	}

	recomputeTaskCounts(st)
	if cancelRequested.Load() {
		setStage("cancelled", 130, fmt.Sprintf("用户手动取消（已完成 %d/%d）", st.CompletedItems, total), "", "")
		return errors.New("用户手动取消")
	}
	if st.FailedItems == 0 {
		setStage("succeeded", 0, "", st.RemotePath, m.OutputDir)
		logBoth(fmt.Sprintf("[jasna-studio] 顺序队列全部完成！共 %d/%d 部成功", st.CompletedItems, total))
		return nil
	}
	errSummary := fmt.Sprintf("已完成 %d/%d 部，%d 部失败，可点击「断点续传」仅重跑未完成项", st.CompletedItems, total, st.FailedItems)
	setStage("failed", 1, errSummary, st.RemotePath, m.OutputDir)
	logBoth("[jasna-studio] " + errSummary)
	return errors.New(errSummary)
}

func runDirMode(m *TaskManifest, st *TaskStatus, tdir, stPath string, setStage func(string, int, string, string, string), logBoth func(string), logRaw func(string, byte)) error {
	if m.OutputDir != "" {
		if err := os.MkdirAll(m.OutputDir, 0o755); err != nil {
			errMsg := fmt.Sprintf("创建批量输出目录失败 (%s): %v", m.OutputDir, err)
			logBoth("[jasna-studio] " + errMsg)
			setStage("failed", 1, errMsg, "", m.OutputDir)
			return errors.New(errMsg)
		}
	}
	scanDirItems(st, m.InputDir, m.OutputDir, m.OutputPattern, m.OutputFormat, stPath)
	setStage("processing", 0, "", "", m.OutputDir)

	_, rc, err := runJasnaProcess(m, m.ID, m.InputDir, m.OutputDir, true, logBoth, logRaw)
	if cancelRequested.Load() {
		setStage("cancelled", 130, "用户手动取消", "", m.OutputDir)
		return errors.New("用户手动取消")
	}
	if err != nil {
		logBoth("[jasna-studio] 错误：" + err.Error())
		setStage("failed", rc, err.Error(), "", m.OutputDir)
		return err
	}

	finalizeDirItems(stPath)
	_ = loadJSON(stPath, st)
	setStage("succeeded", 0, "", st.RemotePath, m.OutputDir)
	logBoth("[jasna-studio] 目录批处理任务全部完成！输出目录: " + m.OutputDir)
	return nil
}

func scanDirItems(st *TaskStatus, inDir, outDir, pattern, outFmt, stPath string) {
	prevMap := make(map[string]TaskItemStatus, len(st.Items))
	for _, it := range st.Items {
		if it.InputPath != "" {
			prevMap[it.InputPath] = it
		}
	}

	var files []string
	if entries, err := os.ReadDir(inDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if videoExts[strings.ToLower(filepath.Ext(e.Name()))] {
				files = append(files, filepath.Join(inDir, e.Name()))
			}
		}
	}
	sort.Strings(files)

	items := make([]TaskItemStatus, 0, len(files))
	for idx, full := range files {
		if prev, ok := prevMap[full]; ok {
			prev.Index = idx
			if prev.Stage == "failed" || prev.Stage == "cancelled" {
				prev.Stage = "pending"
				prev.Error = ""
			}
			items = append(items, prev)
		} else {
			base := filepath.Base(full)
			stem := strings.TrimSuffix(base, filepath.Ext(base))
			pat := pattern
			if pat == "" {
				pat = "{original}-LTX"
			}
			var outName string
			if strings.Contains(pat, "{original}") {
				outName = strings.ReplaceAll(pat, "{original}", stem)
			} else {
				outName = stem + "-" + pat
			}
			items = append(items, TaskItemStatus{
				Index:      idx,
				InputPath:  full,
				OutputPath: filepath.Join(outDir, outName+"."+outFmt),
				Stage:      "pending",
				Progress:   0,
			})
		}
	}

	st.Items = items
	for i := range st.Items {
		if st.Items[i].Stage != "succeeded" {
			st.CurrentItemIndex = i
			st.CurrentItemName = filepath.Base(st.Items[i].InputPath)
			if st.Items[i].Stage == "pending" {
				st.Items[i].Stage = "processing"
				if st.Items[i].StartedAt == "" {
					st.Items[i].StartedAt = utcNow()
				}
			}
			break
		}
	}
	recomputeTaskCounts(st)
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(stPath, st)
}

func findDirItem(items []TaskItemStatus, inPath string) int {
	normIn, _ := filepath.EvalSymlinks(inPath)
	for i := range items {
		ip := items[i].InputPath
		if ip == inPath {
			return i
		}
		if normIn != "" {
			if normItem, err := filepath.EvalSymlinks(ip); err == nil && normItem == normIn {
				return i
			}
		}
	}
	base := filepath.Base(inPath)
	for i := range items {
		if filepath.Base(items[i].InputPath) == base {
			return i
		}
	}
	return -1
}

func finalizeDirItems(stPath string) {
	var st TaskStatus
	if err := loadJSON(stPath, &st); err != nil {
		return
	}
	for i := range st.Items {
		it := &st.Items[i]
		if it.Stage == "pending" || it.Stage == "processing" || it.Stage == "exporting" {
			if it.OutputPath != "" && fileExists(it.OutputPath) {
				if info, err := os.Stat(it.OutputPath); err == nil && info.Size() > 0 {
					it.Stage = "succeeded"
					it.Progress = 100
					if it.FinishedAt == "" {
						it.FinishedAt = utcNow()
					}
				}
			}
		}
	}
	recomputeTaskCounts(&st)
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(stPath, st)
}

func cmdPostExportHook(args []string) error {
	var taskID, markerPath, tsvPath, inFile, outFile string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--task-id":
			if i+1 < len(args) {
				taskID = args[i+1]
				i++
			}
		case "--marker":
			if i+1 < len(args) {
				markerPath = args[i+1]
				i++
			}
		case "--exported-tsv":
			if i+1 < len(args) {
				tsvPath = args[i+1]
				i++
			}
		case "--input":
			if i+1 < len(args) {
				inFile = args[i+1]
				i++
			}
		case "--output":
			if i+1 < len(args) {
				outFile = args[i+1]
				i++
			}
		}
	}

	if tsvPath != "" && inFile != "" && outFile != "" {
		_ = os.MkdirAll(filepath.Dir(tsvPath), 0o700)
		if f, err := os.OpenFile(tsvPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "%s\t%s\n", inFile, outFile)
			_ = f.Close()
		}
	}
	if markerPath != "" {
		_ = os.MkdirAll(filepath.Dir(markerPath), 0o700)
		_ = os.WriteFile(markerPath, []byte("ok\n"), 0o600)
	}
	if outFile != "" {
		fmt.Println("[jasna-batch] 视频导出完成: " + outFile)
	}

	if taskID == "" {
		return nil
	}

	tdir := filepath.Join(stateBase, taskID)
	stPath := filepath.Join(tdir, "status.json")
	manifestPath := filepath.Join(tdir, "manifest.json")
	logPath := filepath.Join(tdir, "task.log")

	var m TaskManifest
	if err := loadJSON(manifestPath, &m); err != nil {
		return err
	}
	var st TaskStatus
	if err := loadJSON(stPath, &st); err != nil {
		return err
	}

	logBoth := func(msg string) {
		fmt.Println(msg)
		appendLog(logPath, msg)
	}

	idx := findDirItem(st.Items, inFile)
	if idx >= 0 && st.Items[idx].Stage == "succeeded" {
		if !st.AutoUpload || st.Mode != "run" || st.Items[idx].RemotePath != "" {
			logBoth("[jasna-studio] 跳过已完成上传的视频: " + inFile)
			return nil
		}
	}

	if idx < 0 {
		st.Items = append(st.Items, TaskItemStatus{
			Index:      len(st.Items),
			InputPath:  inFile,
			OutputPath: outFile,
			Stage:      "processing",
		})
		idx = len(st.Items) - 1
	}

	var remotePath string
	if m.AutoUpload && m.Mode == "run" && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none" {
		st.Items[idx].OutputPath = outFile
		st.Items[idx].Stage = "uploading"
		if st.Items[idx].Progress < 85 {
			st.Items[idx].Progress = 85
		}
		st.Items[idx].Detail = "正在上传/归档输出..."
		st.CurrentItemIndex = st.Items[idx].Index
		st.CurrentItemName = filepath.Base(inFile)
		st.Stage = "uploading"
		st.LastStage = "uploading"
		st.UpdatedAt = utcNow()
		recomputeTaskCounts(&st)
		_ = saveJSONAtomic(stPath, st)
		appendLog(logPath, "=== [COLAB_STAGE:uploading] ===")

		stageDir := filepath.Join(tdir, ".upload_stage")
		var upErr error
		destTarget := effectiveUploadDest(m.UploadMode, m.DriveDest, m.LocalCopyDir)
		remotePath, upErr = uploadOneFile(
			outFile, m.UploadMode, m.UploadSuffix, destTarget, m.JasnaRoot,
			m.DriveChunkSize, m.DriveTransfers, stageDir, logBoth, nil,
		)
		if upErr != nil {
			st.Items[idx].Stage = "failed"
			st.Items[idx].Error = truncateStr(upErr.Error(), 300)
			st.Items[idx].FinishedAt = utcNow()
			recomputeTaskCounts(&st)
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			return upErr
		}
	}

	st.Items[idx].OutputPath = outFile
	if remotePath != "" {
		st.Items[idx].RemotePath = remotePath
		st.RemotePath = remotePath
	}
	st.Items[idx].Stage = "succeeded"
	st.Items[idx].Progress = 100
	st.Items[idx].Error = ""
	st.Items[idx].Detail = "已完成"
	if remotePath != "" {
		st.Items[idx].Detail += " -> " + remotePath
	}
	st.Items[idx].FinishedAt = utcNow()

	for candIdx := idx + 1; candIdx < len(st.Items); candIdx++ {
		if st.Items[candIdx].Stage != "succeeded" {
			st.CurrentItemIndex = candIdx
			st.CurrentItemName = filepath.Base(st.Items[candIdx].InputPath)
			if st.Items[candIdx].Stage == "pending" {
				st.Items[candIdx].Stage = "processing"
				if st.Items[candIdx].StartedAt == "" {
					st.Items[candIdx].StartedAt = utcNow()
				}
			}
			break
		}
	}
	st.Stage = "processing"
	st.LastStage = "processing"
	st.UpdatedAt = utcNow()
	recomputeTaskCounts(&st)
	_ = saveJSONAtomic(stPath, st)
	appendLog(logPath, "=== [COLAB_STAGE:processing] ===")
	return nil
}
