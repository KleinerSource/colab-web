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
	"time"
)

var (
	videoProbeFn          = ffprobeHasVideo
	reGenericVideoIdxName = regexp.MustCompile(`^video_\d+\.[a-z0-9]+$`)
	workerJasnaCooldown   = 15 * time.Minute
	workerRetrySleepFn    = sleepInterruptible
	workerEnsureWeightsFn = ensureLTXModelWeights
	workerRunJasnaFn      = runJasnaProcessWithHook
	workerUploadOneFileFn = uploadOneFileCtx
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
	activeChildren  []*activeChildEntry
)

type activeChildEntry struct {
	cmd  *exec.Cmd
	ptmx *os.File
}

type TaskInputManifestItem struct {
	Source     string `json:"source"` // url | rclone | shared_path | remote
	URL        string `json:"url,omitempty"`
	FileName   string `json:"file_name,omitempty"`
	RclonePath string `json:"rclone_path,omitempty"`
	Path       string `json:"path,omitempty"`
}

type TaskManifest struct {
	Runner             string                  `json:"runner,omitempty"`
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
	DownloadDir        string                  `json:"download_dir,omitempty"`
	JasnaRoot          string                  `json:"jasna_root"`
	KeyID              string                  `json:"key_id,omitempty"`
	KeyName            string                  `json:"key_name,omitempty"`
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

type OutputMediaInfo struct {
	FileSizeBytes    int64   `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64 `json:"media_duration_sec,omitempty"`
	FrameCount       int64   `json:"frame_count,omitempty"`
	FPS              float64 `json:"fps,omitempty"`
	VideoWidth       int     `json:"video_width,omitempty"`
	VideoHeight      int     `json:"video_height,omitempty"`
	BitrateBps       int64   `json:"bitrate_bps,omitempty"`
}

type TaskItemStatus struct {
	Index            int              `json:"index"`
	InputPath        string           `json:"input_path"`
	OutputPath       string           `json:"output_path,omitempty"`
	RemotePath       string           `json:"remote_path,omitempty"`
	FileSizeBytes    int64            `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64          `json:"media_duration_sec,omitempty"`
	FrameCount       int64            `json:"frame_count,omitempty"`
	FPS              float64          `json:"fps,omitempty"`
	VideoWidth       int              `json:"video_width,omitempty"`
	VideoHeight      int              `json:"video_height,omitempty"`
	BitrateBps       int64            `json:"bitrate_bps,omitempty"`
	OutputMedia      *OutputMediaInfo `json:"output_media,omitempty"`
	Stage            string           `json:"stage"`
	Progress         float64          `json:"progress"`
	Detail           string           `json:"detail,omitempty"`
	Error            string           `json:"error,omitempty"`
	StartedAt        string           `json:"started_at,omitempty"`
	FinishedAt       string           `json:"finished_at,omitempty"`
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
	FileSizeBytes    int64            `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64          `json:"media_duration_sec,omitempty"`
	FrameCount       int64            `json:"frame_count,omitempty"`
	FPS              float64          `json:"fps,omitempty"`
	VideoWidth       int              `json:"video_width,omitempty"`
	VideoHeight      int              `json:"video_height,omitempty"`
	BitrateBps       int64            `json:"bitrate_bps,omitempty"`
	OutputMedia      *OutputMediaInfo `json:"output_media,omitempty"`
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
	KeyID            string           `json:"key_id,omitempty"`
	KeyName          string           `json:"key_name,omitempty"`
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
	JasnaStartedAt   string           `json:"jasna_started_at,omitempty"`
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

var (
	ptyRelayOnce sync.Once
)

func registerActiveChild(cmd *exec.Cmd, ptmx *os.File) func() {
	if cmd == nil && ptmx == nil {
		return func() {}
	}
	entry := &activeChildEntry{cmd: cmd, ptmx: ptmx}
	activeChildMu.Lock()
	activeChildren = append(activeChildren, entry)
	activeChildMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			activeChildMu.Lock()
			for i, e := range activeChildren {
				if e == entry {
					activeChildren = append(activeChildren[:i], activeChildren[i+1:]...)
					break
				}
			}
			activeChildMu.Unlock()
		})
	}
}

func interruptActiveChild() {
	activeChildMu.Lock()
	snapshot := make([]*activeChildEntry, len(activeChildren))
	copy(snapshot, activeChildren)
	activeChildMu.Unlock()
	for _, entry := range snapshot {
		if entry == nil {
			continue
		}
		if entry.ptmx != nil {
			_, _ = entry.ptmx.Write([]byte{3})
		}
		if entry.cmd != nil && entry.cmd.Process != nil {
			interruptProcessGroup(entry.cmd.Process.Pid)
			_ = entry.cmd.Process.Signal(os.Interrupt)
		}
	}
}

func ensurePTYStdinRelay() {
	if !isTerminalFile(os.Stdin) {
		return
	}
	ptyRelayOnce.Do(func() {
		go func() {
			buf := make([]byte, 256)
			for {
				n, err := os.Stdin.Read(buf)
				if n > 0 {
					activeChildMu.Lock()
					var ptmx *os.File
					for i := len(activeChildren) - 1; i >= 0; i-- {
						if activeChildren[i] != nil && activeChildren[i].ptmx != nil {
							ptmx = activeChildren[i].ptmx
							break
						}
					}
					activeChildMu.Unlock()
					if ptmx != nil {
						_, _ = ptmx.Write(buf[:n])
					}
				}
				if err != nil {
					return
				}
			}
		}()
	})
}

func shouldAutoConfirmModelDownload(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	if low == "" {
		return false
	}
	hasDownload := strings.Contains(low, "download") || strings.Contains(low, "下载")
	if !hasDownload {
		return false
	}
	hasModelTarget := strings.Contains(low, "model") ||
		strings.Contains(low, "weight") ||
		strings.Contains(low, "ltx") ||
		strings.Contains(low, "gb") ||
		strings.Contains(low, "mb") ||
		strings.Contains(low, "gib") ||
		strings.Contains(low, "mib") ||
		strings.Contains(low, "download (") ||
		strings.Contains(low, "file") ||
		strings.Contains(low, "模型") ||
		strings.Contains(low, "权重")
	if !hasModelTarget {
		return false
	}
	return strings.Contains(low, "[y/n]") ||
		strings.Contains(low, "[n/y]") ||
		strings.Contains(low, "(y/n)") ||
		strings.Contains(low, "proceed?") ||
		strings.Contains(low, "continue?") ||
		strings.Contains(low, "yes/no") ||
		strings.Contains(low, "confirm")
}

var (
	errPTYUnavailable = errors.New("pty unavailable")
	startProcessPTYFn = startProcessPTY
)

func streamProcessWithPTY(cmd *exec.Cmd, autoConfirm bool, onLine func(line string, sep byte), logBoth func(string)) ([]string, string, int, error) {
	reply := ""
	if autoConfirm {
		reply = "y\n"
	}
	return streamProcessWithPTYReply(cmd, reply, onLine, logBoth)
}

func streamProcessWithPTYReply(cmd *exec.Cmd, autoReply string, onLine func(line string, sep byte), logBoth func(string)) ([]string, string, int, error) {
	ptmx, err := startProcessPTYFn(cmd, 40, 160)
	if err != nil {
		if errors.Is(err, errPTYUnavailable) {
			if cmd.Stdin == nil {
				cmd.Stdin = os.Stdin
			}
			return streamProcess(cmd, onLine)
		}
		return nil, "", 1, err
	}
	ensurePTYStdinRelay()
	unregisterChild := registerActiveChild(cmd, ptmx)
	defer func() {
		unregisterChild()
		_ = ptmx.Close()
	}()

	var tail []string
	var fullBuf strings.Builder
	var lineBuf []byte
	readBuf := make([]byte, 256)
	var lastAutoConfirm time.Time
	prevCR := false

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
		n, readErr := ptmx.Read(readBuf)
		if n > 0 {
			for _, b := range readBuf[:n] {
				if b == '\n' {
					if prevCR {
						// Complete \r\n sequence cleanly as a single newline
						prevCR = false
						flush('\n')
						continue
					}
					flush('\n')
					continue
				}
				if prevCR {
					flush('\r')
					prevCR = false
				}
				if b == '\r' {
					prevCR = true
					continue
				}
				lineBuf = append(lineBuf, b)
			}
			if autoReply != "" && len(lineBuf) > 0 && shouldAutoConfirmModelDownload(string(lineBuf)) {
				if lastAutoConfirm.IsZero() || time.Since(lastAutoConfirm) >= 5*time.Second {
					lastAutoConfirm = time.Now()
					_, _ = ptmx.Write([]byte(autoReply))
					flush('\n')
					if logBoth != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(autoReply)), "y") {
						logBoth("[jasna-studio] 检测到模型权重下载确认提示，已自动确认开始下载...")
					}
				}
			}
		}
		if readErr != nil {
			if prevCR {
				flush('\r')
				prevCR = false
			}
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
	unregisterChild := registerActiveChild(cmd, nil)
	defer func() {
		unregisterChild()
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

func acquireProcessSlot(jasnaRoot, keyID string, enforceKeyLimit bool, maxConc int) (*os.File, *os.File, int, error) {
	maxConc = clampMaxConc(maxConc)
	locksDir := filepath.Join(jasnaRoot, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return nil, nil, 0, err
	}
	var nodeFile *os.File
	slotIdx := 0
	for i := 1; i <= maxConc; i++ {
		slotPath := filepath.Join(locksDir, fmt.Sprintf("slot-%d.lock", i))
		f, err := os.OpenFile(slotPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		if err := flockFile(f, true, true); err == nil {
			nodeFile = f
			slotIdx = i
			break
		}
		_ = f.Close()
	}
	if nodeFile == nil {
		return nil, nil, 0, fmt.Errorf("已达到最大并发任务数上限 (%d/%d)，请等待已有任务完成后再试。", maxConc, maxConc)
	}
	if !enforceKeyLimit {
		return nodeFile, nil, slotIdx, nil
	}
	keyPrefix := sanitizeKeySlotLockPrefix(keyID)
	for i := 1; i <= 3; i++ {
		keySlotPath := filepath.Join(locksDir, fmt.Sprintf("%s-slot-%d.lock", keyPrefix, i))
		kf, err := os.OpenFile(keySlotPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		if err := flockFile(kf, true, true); err == nil {
			return nodeFile, kf, slotIdx, nil
		}
		_ = kf.Close()
	}
	_ = nodeFile.Close()
	return nil, nil, 0, errors.New("当前 Jasna Key 已达到单机最大并发上限 (3/3)，请等待已有任务完成或为该设备绑定更多 Key")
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

func resolveDirOutputPattern(pattern, outFmt string) string {
	pat := strings.TrimSpace(pattern)
	if pat == "" {
		pat = "{original}-LTX"
	}
	if !strings.Contains(pat, "{original}") {
		pat = "{original}-" + pat
	}
	pat = strings.TrimLeft(strings.TrimSpace(pat), ".")
	if pat == "" {
		pat = "{original}-LTX"
	}
	lower := strings.ToLower(pat)
	if (strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".mkv")) && len(pat) > 4 {
		return pat
	}
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(outFmt)), ".")
	if ext != "mkv" && ext != "mp4" {
		ext = "mp4"
	}
	return pat + "." + ext
}

func computeSpecSignature(m *TaskManifest, inputPath, outputPath, curTarget string, isDir bool) string {
	ltxFastInt := 0
	if m.LTXFast {
		ltxFastInt = 1
	}
	ltxLargeInt := 0
	if m.LTXLargeCanvas {
		ltxLargeInt = 1
	}
	if isDir {
		pat := resolveDirOutputPattern(m.OutputPattern, m.OutputFormat)
		parts := []string{
			"dir", m.Mode, inputPath, outputPath, pat, m.Model, "cuda:0", m.Codec,
			fmt.Sprintf("%d", m.CQ), fmt.Sprintf("%d", ltxFastInt), fmt.Sprintf("%d", ltxLargeInt),
			fmt.Sprintf("%d", m.LTXOverlap), m.LTXVAEEncoder, m.LTXVAEDecoder, fmt.Sprintf("%d", m.LTXSeed),
			m.Upscale, fmt.Sprintf("%d", m.UpscaleHeight), m.EncoderSettings, curTarget,
		}
		return computeSHA256Hex(strings.Join(parts, "\x00") + "\x00")
	}
	parts := []string{
		m.Mode, inputPath, fileStatSig(inputPath), outputPath, m.Model, "cuda:0", m.Codec,
		fmt.Sprintf("%d", m.CQ), fmt.Sprintf("%d", ltxFastInt), fmt.Sprintf("%d", ltxLargeInt),
		fmt.Sprintf("%d", m.LTXOverlap), m.LTXVAEEncoder, m.LTXVAEDecoder, fmt.Sprintf("%d", m.LTXSeed),
		m.Upscale, fmt.Sprintf("%d", m.UpscaleHeight), m.EncoderSettings, curTarget,
	}
	return computeSHA256Hex(strings.Join(parts, "\x00") + "\x00")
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
		if tid == excludeTaskID || !isTaskOccupyingComputeSlot(t) {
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
	tail, _, rc, err := runJasnaProcessWithHook(m, taskID, inputPath, outputPath, isDir, logBoth, logLineRaw, nil)
	return tail, rc, err
}

func formatJasnaArgForLog(arg string) string {
	if arg == "" {
		return "''"
	}
	for _, r := range arg {
		switch {
		case r <= ' ' || r == 127:
			return shellQuote(arg)
		case strings.ContainsRune("'\"\\$`|&;<>()*?[]{}~#", r):
			return shellQuote(arg)
		}
	}
	return arg
}

func formatJasnaCommandForLog(jasnaBin string, jasnaArgs []string, gpuIdx string) string {
	parts := make([]string, 0, 1+len(jasnaArgs))
	parts = append(parts, formatJasnaArgForLog(jasnaBin))
	for _, a := range jasnaArgs {
		parts = append(parts, formatJasnaArgForLog(a))
	}
	cmdLine := strings.Join(parts, " ")
	gpu := strings.TrimSpace(gpuIdx)
	if gpu != "" && !strings.EqualFold(gpu, "auto") {
		return fmt.Sprintf("CUDA_VISIBLE_DEVICES=%s %s", formatJasnaArgForLog(gpu), cmdLine)
	}
	return cmdLine
}

func buildJasnaArgs(m *TaskManifest, taskID, inputPath, outputPath, jobWork, markerPath, jobDir, selfExe string, isDir bool) []string {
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
		jasnaArgs = append(jasnaArgs, "--output-pattern", resolveDirOutputPattern(m.OutputPattern, m.OutputFormat))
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

	if isDir {
		tsvPath := filepath.Join(jobDir, "exported.tsv")
		dirExportsPath := filepath.Join(stateBase, taskID, "dir_exports.tsv")
		hookCmd := fmt.Sprintf("%s post-export-hook --task-id %s --marker %s --exported-tsv %s --dir-exports %s --async-upload --input {input} --output {output}",
			shellQuote(selfExe), shellQuote(taskID), shellQuote(markerPath), shellQuote(tsvPath), shellQuote(dirExportsPath))
		jasnaArgs = append(jasnaArgs, "--post-export-video-command", hookCmd)
	} else {
		hookCmd := fmt.Sprintf("%s post-export-hook --marker %s", shellQuote(selfExe), shellQuote(markerPath))
		jasnaArgs = append(jasnaArgs, "--post-export-video-command", hookCmd)
	}
	return jasnaArgs
}

func runJasnaProcessWithHook(m *TaskManifest, taskID, inputPath, outputPath string, isDir bool, logBoth func(string), logLineRaw func(string, byte), onJasnaLaunch func(time.Time)) ([]string, string, int, error) {
	mode := strings.ToLower(strings.TrimSpace(m.Mode))
	if mode == "" {
		mode = "run"
	}
	m.Mode = mode
	jasnaRoot := resolveJasnaRoot(m.JasnaRoot)
	curDir := filepath.Join(jasnaRoot, "current")
	jasnaBin := filepath.Join(curDir, "jasna")
	if !isExecFile(jasnaBin) {
		return nil, "", 1, fmt.Errorf("尚未检测到 Jasna 运行时 (%s)，请先完成部署安装", jasnaBin)
	}

	_ = os.MkdirAll(resolveJasnaOnlineConfigDir(jasnaRoot), 0o700)
	installLock, err := os.OpenFile(filepath.Join(jasnaRoot, "install.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		defer installLock.Close()
		if err := flockFile(installLock, false, true); err != nil {
			return nil, "", 1, errors.New("正在安装或更新，请稍后重试。")
		}
	}

	if err := ensureColabNvidiaLibs(logBoth); err != nil {
		return nil, "", 1, err
	}

	inputPath = expandHomeTilde(inputPath)
	outputPath = expandHomeTilde(outputPath)
	absIn, err := filepath.Abs(inputPath)
	if err == nil {
		inputPath = absIn
	}
	if isDir {
		if !dirExists(inputPath) {
			return nil, "", 1, errors.New("请指定存在的本地视频目录。")
		}
		entries, err := os.ReadDir(inputPath)
		if err != nil {
			return nil, "", 1, err
		}
		hasFile := false
		for _, e := range entries {
			if !e.IsDir() {
				hasFile = true
				break
			}
		}
		if !hasFile {
			return nil, "", 1, errors.New("输入目录为空，未找到任何文件。")
		}
	} else {
		if !fileExists(inputPath) {
			return nil, "", 1, errors.New("请指定存在的本地输入视频。")
		}
		if !ffprobeHasVideo(inputPath) {
			return nil, "", 1, errors.New("输入文件无法读取为视频。")
		}
	}

	if absOut, err := filepath.Abs(outputPath); err == nil {
		outputPath = absOut
	}
	if isDir {
		if outputPath == inputPath || fileExists(outputPath) {
			return nil, "", 1, errors.New("输出目录不能与输入目录相同，且不能是已存在的普通文件。")
		}
		if _, err := ensureDirReady(outputPath, 0o755); err != nil {
			return nil, "", 1, err
		}
	} else {
		if outputPath == inputPath {
			return nil, "", 1, errors.New("输出与输入指向同一文件。")
		}
		if _, err := ensureDirReady(filepath.Dir(outputPath), 0o755); err != nil {
			return nil, "", 1, err
		}
	}

	workDir := expandHomeTilde(m.WorkDir)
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
		return nil, "", 1, err
	}

	jobLock, err := os.OpenFile(filepath.Join(jobDir, "job.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, "", 1, err
	}
	defer jobLock.Close()
	if err := flockFile(jobLock, true, true); err != nil {
		return nil, "", 1, errors.New("该输出路径已有任务正在处理。")
	}

	curTarget, _ := filepath.EvalSymlinks(curDir)
	if curTarget == "" {
		curTarget = curDir
	}
	sig := computeSpecSignature(m, inputPath, outputPath, curTarget, isDir)
	specPath := filepath.Join(jobDir, "spec")
	if existingSpec, err := os.ReadFile(specPath); err == nil {
		trimmedSpec := strings.TrimSpace(string(existingSpec))
		if trimmedSpec != sig {
			return nil, "", 1, errors.New("输入或处理规格已变化，请使用不同输出路径或新工作目录。")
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
				return nil, "", 1, errors.New("输出文件已存在，拒绝覆盖。")
			}
		}
		if err := writeFileAtomic(specPath, []byte(sig+"\n"), 0o600); err != nil {
			return nil, "", 1, err
		}
	}

	if isDir {
		if fileExists(filepath.Join(jobDir, "done.dir")) && os.Getenv("JASNA_FORCE_RECHECK") != "1" {
			logBoth("[jasna-studio] 目录批处理任务已完成，跳过重复推理。")
			return nil, "", 0, nil
		}
	} else {
		if fileExists(filepath.Join(jobDir, "done.sha256")) {
			if verifyDoneSHA256(filepath.Join(jobDir, "done.sha256"), outputPath) {
				logBoth("[jasna-studio] 任务已完成，跳过重复推理。")
				return nil, "", 0, nil
			}
			return nil, "", 1, errors.New("已完成的输出文件校验失败。")
		}
	}

	if !hasCmd("nvidia-smi") || exec.Command("nvidia-smi").Run() != nil {
		return nil, "", 1, errors.New("GPU 无法访问，先排查 NVIDIA 驱动。")
	}
	gpuIdx := strings.TrimSpace(m.GPUIndex)
	if gpuIdx == "" || strings.EqualFold(gpuIdx, "auto") {
		gpuIdx = "0"
	}
	if err := testNVENC(jasnaRoot, m.Codec, gpuIdx); err != nil {
		return nil, "", 1, err
	}

	if strings.HasPrefix(m.Model, "ltx") && detectIsColabEnv() {
		logBoth("[jasna-studio] 提示：Colab 非官方支持环境（Issue #768），已确保驱动库注册到 /usr/lib64/nvidia 与 ldconfig，继续运行官方程序。")
	}

	markerPath := filepath.Join(jobDir, "export.ok")
	_ = os.Remove(markerPath)

	self := selfExePath()
	jasnaArgs := buildJasnaArgs(m, taskID, inputPath, outputPath, jobWork, markerPath, jobDir, self, isDir)

	latestLog := filepath.Join(jobDir, "latest.log")
	if mode == "trial" {
		logBoth("[jasna-studio] 开始试用测速，日志：" + latestLog)
	} else {
		logBoth("[jasna-studio] 开始正式处理，日志：" + latestLog)
	}
	cmdLine := formatJasnaCommandForLog(jasnaBin, jasnaArgs, gpuIdx)
	cmdLogMsg := fmt.Sprintf("[jasna-studio] 执行命令 (mode=%s): %s", mode, cmdLine)
	logBoth(cmdLogMsg)

	latestFile, _ := os.OpenFile(latestLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if latestFile != nil {
		_, _ = latestFile.WriteString(cmdLogMsg + "\n")
		defer latestFile.Close()
	}

	cmd := exec.Command(jasnaBin, jasnaArgs...)
	cmd.Dir = curDir
	env := buildJasnaEnvWithKey(jasnaRoot, m.KeyID, "", true)
	if gpuIdx != "" && gpuIdx != "auto" {
		env = append(env, "CUDA_VISIBLE_DEVICES="+gpuIdx)
	}
	cmd.Env = env
	if onJasnaLaunch != nil {
		onJasnaLaunch(time.Now())
	}
	tail, combined, rc, runErr := streamProcessWithPTY(cmd, true, func(txt string, sep byte) {
		if logLineRaw != nil {
			logLineRaw(txt, sep)
		}
		if latestFile != nil {
			_, _ = latestFile.WriteString(txt + string(sep))
		}
	}, logBoth)

	if cancelRequested.Load() {
		return tail, combined, rc, errors.New("用户手动取消")
	}
	if runErr != nil || rc != 0 {
		if rc == 0 {
			rc = 1
		}
		return tail, combined, rc, fmt.Errorf("Jasna 执行失败（退出码 %d），请检查日志。", rc)
	}
	if reFatalLTX.MatchString(combined) {
		return tail, combined, 1, errors.New("LTX 运行时验证或推理失败。")
	}
	if m.Mode == "trial" {
		logBoth("[jasna-studio] 试用结束（仅测速，不代表真实修复成功）。")
		return tail, combined, 0, nil
	}

	if isDir {
		tsvPath := filepath.Join(jobDir, "exported.tsv")
		tsvInfo, tsvErr := os.Stat(tsvPath)
		if !fileExists(markerPath) && (tsvErr != nil || tsvInfo.Size() == 0) {
			if !hasNonEmptyVideoInDir(outputPath) {
				return tail, combined, 1, errors.New("未收到官方导出成功回调且输出目录无有效视频文件。")
			}
		}
		_ = writeFileAtomic(filepath.Join(jobDir, "done.dir"), []byte("ok\n"), 0o600)
		logBoth("目录批处理成功：" + outputPath)
		return tail, combined, 0, nil
	}

	if !fileExists(markerPath) {
		if !ffprobeHasVideo(outputPath) {
			return tail, combined, 1, errors.New("未收到官方导出成功回调。")
		}
		logBoth("[jasna-studio] 提示：未检测到回调标记，但输出视频已存在且通过 FFprobe 校验，继续后续流程。")
	}
	if !ffprobeHasVideo(outputPath) {
		return tail, combined, 1, errors.New("输出视频校验失败。")
	}
	hexSum, err := computeFileSHA256(outputPath)
	if err != nil {
		return tail, combined, 1, err
	}
	if err := writeFileAtomic(filepath.Join(jobDir, "done.sha256"), []byte(hexSum+"  "+outputPath+"\n"), 0o600); err != nil {
		return tail, combined, 1, err
	}
	logBoth("正式处理成功：" + outputPath)
	return tail, combined, 0, nil
}

func sleepInterruptible(ctx context.Context, d time.Duration, onTick func(rem time.Duration)) bool {
	if d <= 0 {
		return !(cancelRequested.Load() || ctx.Err() != nil)
	}
	deadline := time.Now().Add(d)
	lastTick := time.Time{}
	for {
		if cancelRequested.Load() || ctx.Err() != nil {
			return false
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return true
		}
		if onTick != nil && (lastTick.IsZero() || time.Since(lastTick) >= 5*time.Second) {
			onTick(rem)
			lastTick = time.Now()
		}
		step := time.Second
		if rem < step {
			step = rem
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(step):
		}
	}
}

func formatShortDurationCN(d time.Duration) string {
	sec := int64((d + time.Second - 1) / time.Second)
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%d 秒", sec)
	}
	m := sec / 60
	s := sec % 60
	if s == 0 {
		return fmt.Sprintf("%d 分", m)
	}
	return fmt.Sprintf("%d 分 %d 秒", m, s)
}

func isWorkerJasnaLicenseLimitError(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	if strings.Contains(low, "in use on three devices") ||
		strings.Contains(low, "in use on 3 devices") ||
		strings.Contains(low, "wait 15 minutes") ||
		strings.Contains(low, "wait up to 15 minutes") ||
		strings.Contains(low, "too many devices") ||
		strings.Contains(low, "maximum number of devices") ||
		strings.Contains(low, "device limit") ||
		strings.Contains(low, "all three devices") ||
		strings.Contains(low, "all 3 devices") ||
		strings.Contains(low, "3 devices at the same time") ||
		strings.Contains(low, "three devices at the same time") {
		return true
	}
	if strings.Contains(low, "already in use on") &&
		(strings.Contains(low, "device") || strings.Contains(low, "3") || strings.Contains(low, "three")) {
		return true
	}
	if strings.Contains(low, "license") &&
		(strings.Contains(low, "in use") ||
			strings.Contains(low, "three devices") ||
			strings.Contains(low, "3 devices") ||
			strings.Contains(low, "15 minutes") ||
			strings.Contains(low, "limit reached") ||
			strings.Contains(low, "already active") ||
			strings.Contains(low, "too many")) {
		return true
	}
	return strings.Contains(s, "触发 Jasna 3 设备 / 15 分钟授权限制") ||
		strings.Contains(s, "3 设备 / 15 分钟")
}

func extractWorkerJasnaLicenseLimitLine(text string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" && !strings.HasPrefix(line, "[jasna-studio]") && isWorkerJasnaLicenseLimitError(line) {
			return truncateStr(line, 300)
		}
	}
	return ""
}

func summarizeWorkerErrTail(tail []string, runErr error) string {
	for i := len(tail) - 1; i >= 0; i-- {
		s := strings.TrimSpace(tail[i])
		if s != "" && !strings.HasPrefix(s, "[jasna-studio]") && isWorkerJasnaLicenseLimitError(s) {
			return truncateStr(s, 300)
		}
	}
	for i := len(tail) - 1; i >= 0; i-- {
		s := strings.TrimSpace(tail[i])
		if s != "" && !strings.HasPrefix(s, "[jasna-studio]") {
			return truncateStr(s, 300)
		}
	}
	if runErr != nil {
		return truncateStr(runErr.Error(), 300)
	}
	return "Jasna 运行时异常退出"
}

func runJasnaWithInPlaceRetry(
	ctx context.Context,
	m *TaskManifest,
	st *TaskStatus,
	stPath, taskID, inputPath, outputPath string,
	isDir bool,
	setStage func(string, int, string, string, string),
	logBoth func(string),
	logRaw func(string, byte),
) ([]string, int, error) {
	return runJasnaWithInPlaceRetryWithMu(ctx, m, st, stPath, taskID, inputPath, outputPath, isDir, nil, setStage, logBoth, logRaw)
}

func runJasnaWithInPlaceRetryWithMu(
	ctx context.Context,
	m *TaskManifest,
	st *TaskStatus,
	stPath, taskID, inputPath, outputPath string,
	isDir bool,
	stMu *sync.Mutex,
	setStage func(string, int, string, string, string),
	logBoth func(string),
	logRaw func(string, byte),
) ([]string, int, error) {
	weightFailCount := 0
	jasnaAttempt := 0
	backoffSteps := []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}

	updateProgressText := func(stageName, msg string) {
		if st == nil || stPath == "" {
			return
		}
		if stMu != nil {
			stMu.Lock()
			defer stMu.Unlock()
		}
		_ = loadJSON(stPath, st)
		st.Stage = stageName
		st.ProgressText = msg
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
	}

	for {
		if cancelRequested.Load() || ctx.Err() != nil {
			return nil, 130, errors.New("用户手动取消")
		}

		if m != nil && !strings.EqualFold(strings.TrimSpace(m.Mode), "trial") && strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Model)), "ltx") {
			if !hasAllLTXModelWeightsCached(m) {
				setStage("downloading_weights", 0, "", "", "")
			}
			wErr := workerEnsureWeightsFn(ctx, m, logBoth)
			if cancelRequested.Load() || ctx.Err() != nil {
				return nil, 130, errors.New("用户手动取消")
			}
			if wErr != nil {
				weightFailCount++
				idx := weightFailCount - 1
				if idx >= len(backoffSteps) {
					idx = len(backoffSteps) - 1
				}
				waitDur := backoffSteps[idx]
				errSummary := truncateStr(wErr.Error(), 240)
				logBoth(fmt.Sprintf("[jasna-studio] LTX 模型权重预下载失败: %s；将在 %s 后自动断点续传重试（第 %d 次）...", errSummary, formatShortDurationCN(waitDur), weightFailCount))
				setStage("downloading_weights", 0, errSummary, "", "")
				ok := workerRetrySleepFn(ctx, waitDur, func(rem time.Duration) {
					updateProgressText("downloading_weights", fmt.Sprintf("LTX 权重下载失败，%s 后断点续传重试（第 %d 次）", formatShortDurationCN(rem), weightFailCount))
				})
				if !ok {
					return nil, 130, errors.New("用户手动取消")
				}
				continue
			}
			weightFailCount = 0
		}

		jasnaAttempt++
		setStage("processing", 0, "", "", "")
		var launchedAt time.Time
		tail, combined, rc, runErr := workerRunJasnaFn(m, taskID, inputPath, outputPath, isDir, logBoth, logRaw, func(ts time.Time) {
			launchedAt = ts
			if st != nil && stPath != "" {
				if stMu != nil {
					stMu.Lock()
					defer stMu.Unlock()
				}
				_ = loadJSON(stPath, st)
				st.JasnaStartedAt = ts.UTC().Format(time.RFC3339)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
			}
		})

		if cancelRequested.Load() || ctx.Err() != nil {
			return tail, 130, errors.New("用户手动取消")
		}
		if runErr == nil && rc == 0 {
			return tail, 0, nil
		}

		errSummary := summarizeWorkerErrTail(tail, runErr)
		isLicenseLimit := !strings.EqualFold(strings.TrimSpace(m.Mode), "trial") &&
			(isWorkerJasnaLicenseLimitError(errSummary) || isWorkerJasnaLicenseLimitError(combined))
		if isLicenseLimit && !isWorkerJasnaLicenseLimitError(errSummary) {
			if extracted := extractWorkerJasnaLicenseLimitLine(combined); extracted != "" {
				errSummary = extracted
			}
		}
		if missing := parseMissingLTXWeightsFromOutput(combined); len(missing) > 0 {
			logBoth("[jasna-studio] 检测到 Jasna 报告缺失模型权重，正在通过官方程序补全下载: " + strings.Join(missing, ", "))
			if wErr := workerEnsureWeightsFn(ctx, m, logBoth); wErr != nil {
				logBoth("[jasna-studio] 补全下载缺失权重失败，将在下次重试前继续尝试: " + wErr.Error())
			}
			if cancelRequested.Load() || ctx.Err() != nil {
				return tail, 130, errors.New("用户手动取消")
			}
		}

		var waitDur time.Duration
		if isLicenseLimit {
			waitDur = workerJasnaCooldown
			if !strings.Contains(errSummary, "触发 Jasna 3 设备") && !strings.Contains(errSummary, "3 设备 / 15 分钟") {
				errSummary = "触发 Jasna 3 设备 / 15 分钟授权限制（可能在其他未登记设备使用）: " + errSummary
			}
			logBoth(fmt.Sprintf("[jasna-studio] 检测到 Jasna 触发 3 设备 / 15 分钟在线授权限制（%s），保留当前设备并将在 %s 后原地自动重试（第 %d 次）...", errSummary, formatShortDurationCN(waitDur), jasnaAttempt))
			setStage("retrying", rc, errSummary, "", "")
			ok := workerRetrySleepFn(ctx, waitDur, func(rem time.Duration) {
				updateProgressText("retrying", fmt.Sprintf("触发 3 设备 / 15 分钟授权限制，保留当前设备并等待 %s 后原地自动重试（第 %d 次）", formatShortDurationCN(rem), jasnaAttempt))
			})
			if !ok {
				return tail, 130, errors.New("用户手动取消")
			}
			continue
		}

		if !launchedAt.IsZero() {
			rem := time.Until(launchedAt.Add(workerJasnaCooldown))
			if rem > 10*time.Second {
				waitDur = rem
			} else {
				waitDur = 10 * time.Second
			}
		} else {
			idx := jasnaAttempt - 1
			if idx >= len(backoffSteps) {
				idx = len(backoffSteps) - 1
			}
			waitDur = backoffSteps[idx]
		}

		logBoth(fmt.Sprintf("[jasna-studio] Jasna 运行出错（%s），保留当前设备并将在 %s 后原地自动重试（第 %d 次，遵守 15 分钟激活限制）...", errSummary, formatShortDurationCN(waitDur), jasnaAttempt))
		setStage("retrying", rc, errSummary, "", "")
		ok := workerRetrySleepFn(ctx, waitDur, func(rem time.Duration) {
			updateProgressText("retrying", fmt.Sprintf("Jasna 运行出错，保留当前设备并等待 %s 后原地自动重试（第 %d 次）", formatShortDurationCN(rem), jasnaAttempt))
		})
		if !ok {
			return tail, 130, errors.New("用户手动取消")
		}
	}
}

func normalizeTaskPaths(m *TaskManifest, st *TaskStatus) {
	if m != nil {
		m.WorkDir = expandHomeTilde(m.WorkDir)
		m.StageDir = expandHomeTilde(m.StageDir)
		m.DownloadDir = expandHomeTilde(m.DownloadDir)
		m.OutputPath = expandHomeTilde(m.OutputPath)
		m.OutputDir = expandHomeTilde(m.OutputDir)
		m.InputDir = expandHomeTilde(m.InputDir)
		m.InputPath = expandHomeTilde(m.InputPath)
		m.LocalCopyDir = expandHomeTilde(m.LocalCopyDir)
		for i := range m.InputPaths {
			m.InputPaths[i] = expandHomeTilde(m.InputPaths[i])
		}
		for i := range m.InputItems {
			m.InputItems[i].Path = expandHomeTilde(m.InputItems[i].Path)
		}
	}
	if st != nil {
		st.WorkDir = expandHomeTilde(st.WorkDir)
		st.OutputPath = expandHomeTilde(st.OutputPath)
		st.OutputDir = expandHomeTilde(st.OutputDir)
		st.InputDir = expandHomeTilde(st.InputDir)
		st.InputPath = expandHomeTilde(st.InputPath)
		st.LocalCopyDir = expandHomeTilde(st.LocalCopyDir)
		for i := range st.InputPaths {
			st.InputPaths[i] = expandHomeTilde(st.InputPaths[i])
		}
		for i := range st.Items {
			st.Items[i].InputPath = expandHomeTilde(st.Items[i].InputPath)
			st.Items[i].OutputPath = expandHomeTilde(st.Items[i].OutputPath)
		}
	}
}

func syncStatusUploadFields(st *TaskStatus, m *TaskManifest) {
	if st == nil || m == nil {
		return
	}
	st.AutoUpload = m.AutoUpload
	st.UploadMode = m.UploadMode
	st.LocalCopyDir = m.LocalCopyDir
	st.UploadSuffix = m.UploadSuffix
	st.DriveDest = m.DriveDest
}

func manifestBytesHash(manifestPath string) string {
	if strings.TrimSpace(manifestPath) == "" {
		return ""
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func reloadTaskUploadConfig(tdir string, m *TaskManifest, logBoth func(string)) bool {
	if m == nil || strings.TrimSpace(tdir) == "" {
		return false
	}
	var latest TaskManifest
	if loadJSON(filepath.Join(tdir, "manifest.json"), &latest) != nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(m.Mode), "trial") {
		m.AutoUpload = false
		m.UploadMode = "none"
		return false
	}

	latestMode := strings.ToLower(strings.TrimSpace(latest.UploadMode))
	if latestMode == "" {
		latestMode = "none"
	}
	latestAuto := latest.AutoUpload && latestMode != "none"
	latestDest := strings.TrimSpace(latest.DriveDest)
	latestLocal := expandHomeTilde(strings.TrimSpace(latest.LocalCopyDir))
	latestSuffix := strings.TrimSpace(latest.UploadSuffix)
	latestChunk := strings.TrimSpace(latest.DriveChunkSize)
	latestTransfers := latest.DriveTransfers

	curMode := strings.ToLower(strings.TrimSpace(m.UploadMode))
	if curMode == "" {
		curMode = "none"
	}
	curLocal := expandHomeTilde(strings.TrimSpace(m.LocalCopyDir))

	changed := m.AutoUpload != latestAuto ||
		curMode != latestMode ||
		strings.TrimSpace(m.DriveDest) != latestDest ||
		curLocal != latestLocal ||
		strings.TrimSpace(m.UploadSuffix) != latestSuffix ||
		(latestChunk != "" && m.DriveChunkSize != latestChunk) ||
		(latestTransfers > 0 && m.DriveTransfers != latestTransfers)

	if !changed {
		return false
	}

	m.AutoUpload = latestAuto
	m.UploadMode = latestMode
	m.DriveDest = latestDest
	m.LocalCopyDir = latestLocal
	m.UploadSuffix = latestSuffix
	if latestChunk != "" {
		m.DriveChunkSize = latestChunk
	}
	if latestTransfers > 0 {
		m.DriveTransfers = latestTransfers
	}

	if logBoth != nil {
		logBoth("[jasna-studio] 即将按最新设备上传配置执行: " + formatUploadTargetSummary(m.AutoUpload, m.UploadMode, m.DriveDest, m.LocalCopyDir))
	}
	return true
}

func runUploadWithRetry(
	ctx context.Context,
	st *TaskStatus,
	stPath string,
	manifestPath string,
	logBoth func(string),
	uploadFn func() (string, error),
) (string, error) {
	backoffSteps := []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}
	attempt := 0
	for {
		if cancelRequested.Load() || ctx.Err() != nil {
			return "", errors.New("用户手动取消")
		}
		attempt++
		rpath, err := uploadFn()
		if cancelRequested.Load() || ctx.Err() != nil {
			return "", errors.New("用户手动取消")
		}
		if err == nil {
			return rpath, nil
		}
		idx := attempt - 1
		if idx >= len(backoffSteps) {
			idx = len(backoffSteps) - 1
		}
		waitDur := backoffSteps[idx]
		errSummary := truncateStr(err.Error(), 240)
		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 成品上传失败（%s），推理已完成且保留当前设备，%s 后自动重试上传（第 %d 次）...", errSummary, formatShortDurationCN(waitDur), attempt))
		}
		beforeHash := manifestBytesHash(manifestPath)
		sleepCtx, sleepCancel := context.WithCancel(ctx)
		var wokeByConfig atomic.Bool
		if manifestPath != "" && beforeHash != "" {
			go func() {
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-sleepCtx.Done():
						return
					case <-ticker.C:
						if h := manifestBytesHash(manifestPath); h != "" && h != beforeHash {
							wokeByConfig.Store(true)
							sleepCancel()
							return
						}
					}
				}
			}()
		}
		ok := workerRetrySleepFn(sleepCtx, waitDur, func(rem time.Duration) {
			if st == nil || stPath == "" {
				return
			}
			_ = loadJSON(stPath, st)
			st.Stage = "retrying"
			st.LastStage = "uploading"
			st.Error = errSummary
			st.ProgressText = fmt.Sprintf("上传出错，%s 后原地自动重试上传（第 %d 次）", formatShortDurationCN(rem), attempt)
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
		})
		sleepCancel()
		if cancelRequested.Load() || ctx.Err() != nil {
			return "", errors.New("用户手动取消")
		}
		if wokeByConfig.Load() {
			if logBoth != nil {
				logBoth("[jasna-studio] 检测到上传配置已更新，立即按新配置重试上传...")
			}
			attempt = 0
			continue
		}
		if !ok {
			return "", errors.New("用户手动取消")
		}
	}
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
	m.Mode = strings.ToLower(strings.TrimSpace(m.Mode))
	if m.Mode == "" {
		m.Mode = "run"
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
	normalizeTaskPaths(&m, &st)
	_ = saveJSONAtomic(stPath, st)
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
		syncStatusUploadFields(&st, &m)
		if stage == "downloading" || stage == "downloading_weights" || stage == "activating" || stage == "processing" || stage == "uploading" || stage == "retrying" {
			logBoth(fmt.Sprintf("=== [COLAB_STAGE:%s] ===", stage))
			if stage != "retrying" {
				st.LastStage = stage
			}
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

	slotFile, keySlotFile, _, slotErr := acquireProcessSlot(m.JasnaRoot, m.KeyID, m.Mode != "trial", maxConc)
	if slotErr != nil {
		logBoth("[jasna-studio] 错误：" + slotErr.Error())
		setStage("failed", 1, slotErr.Error(), "", "")
		return slotErr
	}
	var slotReleaseOnce sync.Once
	releaseComputeSlot := func(dispatchWaiting bool) {
		slotReleaseOnce.Do(func() {
			if keySlotFile != nil {
				_ = keySlotFile.Close()
				keySlotFile = nil
			}
			if slotFile != nil {
				_ = slotFile.Close()
				slotFile = nil
			}
			if dispatchWaiting {
				_ = dispatchNextWaiting(tmuxName, maxConc, m.JasnaRoot)
			}
		})
	}
	defer releaseComputeSlot(false)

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
		actOK := false
		if strings.TrimSpace(m.KeyID) != "" {
			actOK = checkActivationStatusForKey(m.JasnaRoot, m.KeyID)
		} else {
			actOK = checkActivationStatus(m.JasnaRoot)
		}
		if !actOK {
			msg := "当前设备尚未完成 Jasna 在线激活，请先在控制台输入激活码完成一次性在线激活"
			if strings.TrimSpace(m.KeyID) != "" {
				msg = fmt.Sprintf("指定的 Jasna Key (%s) 在当前设备未处于激活状态，请先重新激活或切换其他 Key", m.KeyID)
			}
			logBoth("[jasna-studio] 错误：" + msg)
			setStage("failed", 1, msg, "", "")
			return errors.New(msg)
		}
	}

	switch m.InputSource {
	case "batch":
		return runBatchMode(taskCtx, &m, &st, tdir, stPath, setStage, logBoth, logRaw, releaseComputeSlot)
	case "dir":
		return runDirMode(taskCtx, &m, &st, tdir, stPath, setStage, logBoth, logRaw, releaseComputeSlot)
	default:
		return runSingleMode(taskCtx, &m, &st, tdir, stPath, setStage, logBoth, logRaw, releaseComputeSlot)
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

func canonicalStageSource(srcType string, item TaskInputManifestItem, m *TaskManifest) string {
	switch strings.ToLower(strings.TrimSpace(srcType)) {
	case "url":
		u := strings.TrimSpace(item.URL)
		if u == "" && m != nil {
			u = strings.TrimSpace(m.InputURL)
		}
		if u == "" {
			return ""
		}
		return "url:" + u
	case "rclone":
		rp := strings.TrimSpace(item.RclonePath)
		if rp == "" && m != nil {
			rp = strings.TrimSpace(m.InputRclonePath)
		}
		if rp == "" {
			return ""
		}
		return "rclone:" + rp
	default:
		return ""
	}
}

func stageSourceKey(canonicalSource string) string {
	return computeSHA256Hex(canonicalSource)[:16]
}

func resolveTaskStageRoot(m *TaskManifest, stageDir string) string {
	if m != nil && strings.TrimSpace(m.DownloadDir) != "" {
		dlDir := expandHomeTilde(strings.TrimSpace(m.DownloadDir))
		return filepath.Join(filepath.Clean(dlDir), ".jasna-stage")
	}
	cand := strings.TrimSpace(stageDir)
	if cand == "" && m != nil {
		cand = strings.TrimSpace(m.StageDir)
	}
	if cand != "" {
		cleaned := filepath.Clean(expandHomeTilde(cand))
		sep := string(filepath.Separator)
		parts := strings.Split(cleaned, sep)
		for i, seg := range parts {
			if seg == ".jasna-stage" {
				prefix := strings.Join(parts[:i+1], sep)
				if prefix == "" || (filepath.IsAbs(cleaned) && !strings.HasPrefix(prefix, sep) && !strings.Contains(prefix, ":")) {
					prefix = sep + prefix
				}
				return filepath.Clean(prefix)
			}
		}
		return cleaned
	}
	if m != nil && strings.TrimSpace(m.WorkDir) != "" {
		workParent := filepath.Dir(filepath.Clean(expandHomeTilde(strings.TrimSpace(m.WorkDir))))
		jobsDir := filepath.Dir(workParent)
		if filepath.Base(jobsDir) == "jasna-jobs" {
			return filepath.Join(jobsDir, ".jasna-stage")
		}
		return filepath.Join(workParent, "inputs")
	}
	return filepath.Join(stateBase, "inputs")
}

func resolveTaskDownloadDir(m *TaskManifest, stageRoot string) string {
	if m != nil && strings.TrimSpace(m.DownloadDir) != "" {
		return filepath.Clean(expandHomeTilde(strings.TrimSpace(m.DownloadDir)))
	}
	if stageRoot != "" && filepath.Base(stageRoot) == ".jasna-stage" {
		parent := filepath.Dir(stageRoot)
		if filepath.Base(parent) != "jasna-jobs" && parent != "." && parent != string(filepath.Separator) {
			return parent
		}
	}
	return ""
}

type stageSourceIndexEntry struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	ModTime   int64  `json:"mod_time"`
	UpdatedAt string `json:"updated_at"`
}

type stageSourceIndex struct {
	Entries map[string]stageSourceIndexEntry `json:"entries"`
}

func withStageSourceIndexLock(stageRoot string, fn func(idxPath string, idx *stageSourceIndex, dirty *bool)) {
	if strings.TrimSpace(stageRoot) == "" {
		return
	}
	if err := os.MkdirAll(stageRoot, 0o755); err != nil {
		return
	}
	lockPath := filepath.Join(stageRoot, "source_index.lock")
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer lf.Close()
	if err := flockWait(lf, true, 5*time.Second); err != nil {
		return
	}
	idxPath := filepath.Join(stageRoot, "source_index.json")
	var idx stageSourceIndex
	_ = loadJSON(idxPath, &idx)
	if idx.Entries == nil {
		idx.Entries = make(map[string]stageSourceIndexEntry)
	}
	dirty := false
	fn(idxPath, &idx, &dirty)
	if dirty {
		_ = saveJSONAtomic(idxPath, idx)
	}
}

func recordSourceIndex(stageRoot, canonicalSource, localPath string, size, modTime int64) {
	if strings.TrimSpace(stageRoot) == "" || strings.TrimSpace(canonicalSource) == "" || strings.TrimSpace(localPath) == "" {
		return
	}
	absLocal := expandHomeTilde(localPath)
	if a, err := filepath.Abs(absLocal); err == nil {
		absLocal = a
	}
	withStageSourceIndexLock(stageRoot, func(_ string, idx *stageSourceIndex, dirty *bool) {
		idx.Entries[canonicalSource] = stageSourceIndexEntry{
			Path:      absLocal,
			Size:      size,
			ModTime:   modTime,
			UpdatedAt: utcNow(),
		}
		if len(idx.Entries) > 200 {
			for k, ent := range idx.Entries {
				if k == canonicalSource {
					continue
				}
				if !fileExists(ent.Path) {
					delete(idx.Entries, k)
				}
			}
		}
		*dirty = true
	})
}

func removeSourceIndexPath(stageRoot, localPath string) {
	if strings.TrimSpace(stageRoot) == "" || strings.TrimSpace(localPath) == "" {
		return
	}
	target := expandHomeTilde(localPath)
	if a, err := filepath.Abs(target); err == nil {
		target = a
	}
	target = filepath.Clean(target)
	withStageSourceIndexLock(stageRoot, func(_ string, idx *stageSourceIndex, dirty *bool) {
		for k, ent := range idx.Entries {
			p := filepath.Clean(expandHomeTilde(ent.Path))
			if p == target {
				delete(idx.Entries, k)
				*dirty = true
			}
		}
	})
}

func lookupSourceIndex(stageRoot, canonicalSource string) string {
	if strings.TrimSpace(stageRoot) == "" || strings.TrimSpace(canonicalSource) == "" {
		return ""
	}
	var out string
	withStageSourceIndexLock(stageRoot, func(_ string, idx *stageSourceIndex, _ *bool) {
		if ent, ok := idx.Entries[canonicalSource]; ok {
			out = strings.TrimSpace(ent.Path)
		}
	})
	return out
}

func sourceIndexHasConflictingSource(stageRoot, filePath, canonicalSource string) bool {
	if strings.TrimSpace(stageRoot) == "" || strings.TrimSpace(filePath) == "" {
		return false
	}
	target := expandHomeTilde(filePath)
	if a, err := filepath.Abs(target); err == nil {
		target = a
	}
	target = filepath.Clean(target)
	conflict := false
	withStageSourceIndexLock(stageRoot, func(_ string, idx *stageSourceIndex, _ *bool) {
		for k, ent := range idx.Entries {
			if k == canonicalSource {
				continue
			}
			p := expandHomeTilde(ent.Path)
			if a, err := filepath.Abs(p); err == nil {
				p = a
			}
			if filepath.Clean(p) == target {
				conflict = true
				return
			}
		}
	})
	return conflict
}

func isPathWithinDir(dir, target string) bool {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	absDir, err1 := filepath.Abs(expandHomeTilde(dir))
	absTarget, err2 := filepath.Abs(expandHomeTilde(target))
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	return true
}

func isReusableVideoFile(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		return false
	}
	p = expandHomeTilde(p)
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() <= 0 {
		return false
	}
	if isFileLockHeld(p + ".download.lock") {
		return false
	}
	if fileExists(p + ".part") {
		return false
	}
	return videoProbeFn(p)
}

func isGenericStageFileName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	switch lower {
	case "", "input.mp4", "video.mp4", "download.mp4", "index.mp4", "file.mp4", "media.mp4", "stream.mp4", "play.mp4", "output.mp4":
		return true
	}
	return reGenericVideoIdxName.MatchString(lower)
}

func acquireStageUseLease(stagedPath string) func() {
	if strings.TrimSpace(stagedPath) == "" {
		return func() {}
	}
	leasePath := stagedPath + ".use.lock"
	f, err := os.OpenFile(leasePath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	if err := flockFile(f, false, true); err != nil {
		_ = f.Close()
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = f.Close()
		})
	}
}

func findReusableLocalVideo(
	m *TaskManifest,
	item TaskInputManifestItem,
	srcType, canonicalSource, stageRoot, downloadDir, cleanFileName string,
) (localPath string, isStaged bool, reason string) {
	// Priority 2: persistent source index
	if indexedPath := lookupSourceIndex(stageRoot, canonicalSource); indexedPath != "" {
		if isReusableVideoFile(indexedPath) {
			return indexedPath, isPathWithinDir(stageRoot, indexedPath), "本地下载索引"
		}
	}

	// Priority 3: completed batch download records (downloadStateBase/dl_*/status.json)
	if srcType == "url" {
		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" && m != nil {
			rawURL = strings.TrimSpace(m.InputURL)
		}
		if rawURL != "" {
			dlPaths, _ := filepath.Glob(filepath.Join(downloadStateBase, "dl_*", "status.json"))
			sort.Sort(sort.Reverse(sort.StringSlice(dlPaths)))
			for _, stPath := range dlPaths {
				var b DownloadBatchStatus
				if loadJSON(stPath, &b) != nil {
					continue
				}
				for _, it := range b.Items {
					if strings.TrimSpace(it.URL) != rawURL {
						continue
					}
					cand := expandHomeTilde(strings.TrimSpace(it.OutputPath))
					if isReusableVideoFile(cand) {
						return cand, false, "下载目录已完成记录"
					}
				}
			}
		}
	}

	// Priority 4: historical / cancelled Jasna tasks with matching canonical source
	selfID := ""
	if m != nil {
		selfID = m.ID
	}
	manifestPaths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "manifest.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(manifestPaths)))
	for _, mp := range manifestPaths {
		var oldM TaskManifest
		if loadJSON(mp, &oldM) != nil {
			continue
		}
		if selfID != "" && oldM.ID == selfID {
			continue
		}
		tdir := filepath.Dir(mp)
		var oldSt TaskStatus
		stLoaded := loadJSON(filepath.Join(tdir, "status.json"), &oldSt) == nil

		var cands []string
		oldStageDir := resolveTaskStageDir(&oldM)
		if len(oldM.InputItems) > 0 {
			for i, oldIt := range oldM.InputItems {
				oldSrc := strings.ToLower(strings.TrimSpace(oldIt.Source))
				if oldSrc == "" {
					oldSrc = strings.ToLower(strings.TrimSpace(oldM.InputSource))
				}
				if canonicalStageSource(oldSrc, oldIt, &oldM) != canonicalSource {
					continue
				}
				if stLoaded && i < len(oldSt.Items) {
					if p := strings.TrimSpace(oldSt.Items[i].InputPath); p != "" {
						cands = append(cands, expandHomeTilde(p))
					}
				}
				if oldStageDir != "" {
					fn := resolveStageFileName(oldIt, i+1)
					cands = append(cands, filepath.Join(oldStageDir, fn))
					ext := filepath.Ext(fn)
					stem := strings.TrimSuffix(fn, ext)
					cands = append(cands, filepath.Join(oldStageDir, fmt.Sprintf("%02d_%s%s", i+1, stem, ext)))
				}
			}
		} else {
			oldSrc := strings.ToLower(strings.TrimSpace(oldM.InputSource))
			singleIt := TaskInputManifestItem{
				Source:     oldSrc,
				URL:        oldM.InputURL,
				FileName:   oldM.InputFileName,
				RclonePath: oldM.InputRclonePath,
			}
			if canonicalStageSource(oldSrc, singleIt, &oldM) == canonicalSource {
				if stLoaded && strings.TrimSpace(oldSt.InputPath) != "" {
					cands = append(cands, expandHomeTilde(strings.TrimSpace(oldSt.InputPath)))
				}
				if strings.TrimSpace(oldM.InputPath) != "" {
					cands = append(cands, expandHomeTilde(strings.TrimSpace(oldM.InputPath)))
				}
				if oldStageDir != "" {
					fn := resolveStageFileName(singleIt, 0)
					cands = append(cands, filepath.Join(oldStageDir, fn))
				}
			}
		}

		for _, cand := range cands {
			if isReusableVideoFile(cand) {
				return cand, isPathWithinDir(stageRoot, cand), "历史任务已下载缓存"
			}
		}
	}

	// Priority 5: directly in node DownloadDir by explicit/meaningful filename
	if downloadDir != "" && cleanFileName != "" && (strings.TrimSpace(item.FileName) != "" || !isGenericStageFileName(cleanFileName)) {
		cand := filepath.Join(downloadDir, cleanFileName)
		if !sourceIndexHasConflictingSource(stageRoot, cand, canonicalSource) && isReusableVideoFile(cand) {
			return cand, false, "下载目录同名本地视频"
		}
	}

	return "", false, ""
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
	p, s, release, err := stageTaskInputWithLease(ctx, m, item, stageDir, idxHint, nil, logBoth, logRaw)
	if release != nil {
		release()
	}
	return p, s, err
}

func stageTaskInputWithLease(
	ctx context.Context,
	m *TaskManifest,
	item TaskInputManifestItem,
	stageDir string,
	idxHint int,
	onDownloadStart func(),
	logBoth func(string),
	logRaw func(string, byte),
) (localPath string, staged bool, release func(), err error) {
	release = func() {}
	srcType := strings.ToLower(strings.TrimSpace(item.Source))
	if srcType == "" && m != nil {
		srcType = strings.ToLower(strings.TrimSpace(m.InputSource))
	}
	switch srcType {
	case "", "remote", "shared_path":
		p := expandHomeTilde(strings.TrimSpace(item.Path))
		if p == "" && m != nil {
			p = expandHomeTilde(strings.TrimSpace(m.InputPath))
		}
		if p == "" {
			return "", false, release, errors.New("输入视频路径为空")
		}
		if absP, absErr := filepath.Abs(p); absErr == nil {
			p = absP
		}
		if !fileExists(p) {
			return "", false, release, fmt.Errorf("输入视频不存在: %s", p)
		}
		return p, false, release, nil

	case "url", "rclone":
		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" && m != nil {
			rawURL = strings.TrimSpace(m.InputURL)
		}
		rclonePath := strings.TrimSpace(item.RclonePath)
		if rclonePath == "" && m != nil {
			rclonePath = strings.TrimSpace(m.InputRclonePath)
		}
		if srcType == "url" && rawURL == "" {
			return "", false, release, errors.New("视频直链 URL 不能为空")
		}
		if srcType == "rclone" && rclonePath == "" {
			return "", false, release, errors.New("rclone 远程路径不能为空")
		}

		canonicalSource := canonicalStageSource(srcType, item, m)
		stageRoot := resolveTaskStageRoot(m, stageDir)
		downloadDir := resolveTaskDownloadDir(m, stageRoot)
		cleanFileName := resolveStageFileName(item, idxHint)
		if strings.TrimSpace(downloadDir) != "" {
			if _, dlErr := ensureDirReady(downloadDir, 0o755); dlErr != nil {
				return "", false, release, dlErr
			}
		}

		sourceSHA := computeSHA256Hex(canonicalSource)
		cacheEntryDir := filepath.Join(stageRoot, "cache", stageSourceKey(canonicalSource))
		if _, err := ensureDirReady(cacheEntryDir, 0o755); err != nil {
			return "", false, release, err
		}
		// Guard against an improbable 16-hex-prefix collision by checking .source.sha256 before using cacheEntryDir.
		metaFile := filepath.Join(cacheEntryDir, ".source.sha256")
		if rawMeta, mErr := os.ReadFile(metaFile); mErr == nil {
			if existing := strings.TrimSpace(string(rawMeta)); existing != "" && existing != sourceSHA {
				taskFallback := "fallback_" + sourceSHA[:8]
				if m != nil && strings.TrimSpace(m.ID) != "" {
					taskFallback = m.ID
				}
				cacheEntryDir = filepath.Join(stageRoot, taskFallback)
				if err := os.MkdirAll(cacheEntryDir, 0o755); err != nil {
					return "", false, release, err
				}
				metaFile = filepath.Join(cacheEntryDir, ".source.sha256")
			}
		}

		dst := filepath.Join(cacheEntryDir, cleanFileName)
		stageLockPath := filepath.Join(cacheEntryDir, ".stage.lock")
		stageLockFile, lockErr := os.OpenFile(stageLockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if lockErr == nil {
			defer stageLockFile.Close()
			if err := flockWaitCtx(ctx, stageLockFile, true); err != nil {
				if errors.Is(err, context.Canceled) || cancelRequested.Load() {
					return "", false, release, errors.New("用户手动取消")
				}
				return "", false, release, err
			}
		}

		// Priority 1: shared source-keyed cache directory
		var cacheCandidates []string
		cacheCandidates = append(cacheCandidates, dst)
		if entries, rErr := os.ReadDir(cacheEntryDir); rErr == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				nm := ent.Name()
				if strings.HasPrefix(nm, ".") || strings.HasSuffix(nm, ".part") || strings.HasSuffix(nm, ".lock") || strings.HasSuffix(nm, ".sha256") {
					continue
				}
				cand := filepath.Join(cacheEntryDir, nm)
				if cand != dst {
					cacheCandidates = append(cacheCandidates, cand)
				}
			}
		}
		for _, cand := range cacheCandidates {
			if isReusableVideoFile(cand) {
				if !fileExists(metaFile) {
					_ = writeFileAtomic(metaFile, []byte(sourceSHA+"\n"), 0o600)
				}
				if st, stErr := os.Stat(cand); stErr == nil {
					recordSourceIndex(stageRoot, canonicalSource, cand, st.Size(), st.ModTime().Unix())
				}
				rel := acquireStageUseLease(cand)
				if logBoth != nil {
					logBoth("[jasna-studio] 检测到本地下载缓存已存在完整视频，跳过重复下载: " + cand)
				}
				return cand, true, rel, nil
			}
		}
		if st, stErr := os.Stat(dst); stErr == nil && !st.IsDir() && !isFileLockHeld(dst+".download.lock") {
			_ = os.Remove(dst)
		}

		// Priorities 2-5: source index, dl_* batches, prior jasna_* tasks, or DownloadDir file
		if foundPath, foundStaged, reason := findReusableLocalVideo(m, item, srcType, canonicalSource, stageRoot, downloadDir, cleanFileName); foundPath != "" {
			if st, stErr := os.Stat(foundPath); stErr == nil {
				recordSourceIndex(stageRoot, canonicalSource, foundPath, st.Size(), st.ModTime().Unix())
			}
			var rel func()
			if foundStaged {
				rel = acquireStageUseLease(foundPath)
			} else {
				rel = func() {}
			}
			if logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] 检测到%s已存在完整视频，跳过重复下载: %s", reason, foundPath))
			}
			return foundPath, foundStaged, rel, nil
		}

		// Cache miss: actual download required
		if onDownloadStart != nil {
			onDownloadStart()
		}

		if srcType == "url" {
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
				if cancelRequested.Load() || ctx.Err() != nil {
					return "", false, release, errors.New("用户手动取消")
				}
				return "", false, release, dlErr
			}
		} else {
			jasnaRoot := ""
			rcCfg := ""
			if m != nil {
				jasnaRoot = m.JasnaRoot
				rcCfg = m.RcloneConfig
			}
			rcloneBin, _, rcErr := ensureRcloneInstalled(jasnaRoot, "", "", "", "", logBoth)
			if rcErr != nil {
				return "", false, release, rcErr
			}
			if _, err := syncRcloneConfig(jasnaRoot, rcCfg); err != nil && logBoth != nil {
				logBoth("[jasna-studio] 同步 rclone.conf 警告: " + err.Error())
			}
			rcPath := findRcloneConfigPath(jasnaRoot)
			if rcPath == "" {
				return "", false, release, errors.New("当前节点缺少有效的 rclone.conf 配置")
			}
			tmpDst := dst + ".part"
			_ = os.Remove(tmpDst)
			if logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] 正在通过 rclone 拉取视频: %s -> %s", rclonePath, dst))
			}
			cmd := exec.CommandContext(ctx, rcloneBin, "copyto", rclonePath, tmpDst,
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
				return "", false, release, errors.New("用户手动取消")
			}
			if runErr != nil || rc != 0 {
				_ = os.Remove(tmpDst)
				return "", false, release, fmt.Errorf("rclone 拉取视频失败 (退出码 %d)", rc)
			}
			if !videoProbeFn(tmpDst) {
				_ = os.Remove(tmpDst)
				return "", false, release, errors.New("rclone 拉取的文件不是有效视频或缺少视频流")
			}
			if err := os.Rename(tmpDst, dst); err != nil {
				_ = os.Remove(tmpDst)
				return "", false, release, err
			}
			if logBoth != nil {
				logBoth("[jasna-studio] rclone 拉取完成: " + dst)
			}
		}

		_ = writeFileAtomic(metaFile, []byte(sourceSHA+"\n"), 0o600)
		if st, stErr := os.Stat(dst); stErr == nil {
			recordSourceIndex(stageRoot, canonicalSource, dst, st.Size(), st.ModTime().Unix())
		}
		rel := acquireStageUseLease(dst)
		return dst, true, rel, nil

	default:
		return "", false, release, fmt.Errorf("不支持的输入来源类型: %s", srcType)
	}
}

func hasOtherTaskNeedingSource(currentTaskID, canonicalSource string, remainingItems []TaskInputManifestItem) bool {
	if strings.TrimSpace(canonicalSource) == "" {
		return false
	}
	for _, rem := range remainingItems {
		if canonicalStageSource(rem.Source, rem, nil) == canonicalSource {
			return true
		}
	}
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	for _, stPath := range paths {
		var st TaskStatus
		if loadJSON(stPath, &st) != nil {
			continue
		}
		tid := st.ID
		if tid == "" {
			tid = filepath.Base(filepath.Dir(stPath))
		}
		if currentTaskID != "" && tid == currentTaskID {
			continue
		}
		if st.Stage != "waiting" && !isWorkerTaskActiveStage(st.Stage) {
			continue
		}
		var otherM TaskManifest
		if loadJSON(filepath.Join(filepath.Dir(stPath), "manifest.json"), &otherM) != nil {
			continue
		}
		if len(otherM.InputItems) > 0 {
			for idx, it := range otherM.InputItems {
				if idx < len(st.Items) && st.Items[idx].Stage == "succeeded" {
					continue
				}
				srcType := it.Source
				if srcType == "" {
					srcType = otherM.InputSource
				}
				if canonicalStageSource(srcType, it, &otherM) == canonicalSource {
					return true
				}
			}
		} else {
			singleIt := TaskInputManifestItem{
				Source:     otherM.InputSource,
				URL:        otherM.InputURL,
				FileName:   otherM.InputFileName,
				RclonePath: otherM.InputRclonePath,
			}
			if canonicalStageSource(otherM.InputSource, singleIt, &otherM) == canonicalSource {
				return true
			}
		}
	}
	return false
}

func cleanupStagedFileIfSafe(stageDir, stagedPath string, logBoth func(string)) {
	if !isPathWithinDir(stageDir, stagedPath) {
		return
	}
	absFile, err := filepath.Abs(expandHomeTilde(stagedPath))
	if err != nil {
		return
	}
	if err := os.Remove(absFile); err == nil && logBoth != nil {
		logBoth("[jasna-studio] 已自动清理临时拉取的源视频: " + absFile)
	}
}

func cleanupStagedFileIfUnused(
	stageRoot, stagedPath, currentTaskID, canonicalSource string,
	remainingItems []TaskInputManifestItem,
	logBoth func(string),
) {
	if !isPathWithinDir(stageRoot, stagedPath) {
		return
	}
	absFile, err := filepath.Abs(expandHomeTilde(stagedPath))
	if err != nil {
		return
	}
	if canonicalSource != "" && hasOtherTaskNeedingSource(currentTaskID, canonicalSource, remainingItems) {
		if logBoth != nil {
			logBoth("[jasna-studio] 检测到其他任务仍需使用该缓存视频，保留文件: " + absFile)
		}
		return
	}
	leasePath := absFile + ".use.lock"
	if lf, err := os.OpenFile(leasePath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		lockErr := flockFile(lf, true, true)
		_ = lf.Close()
		if lockErr != nil {
			if logBoth != nil {
				logBoth("[jasna-studio] 检测到其他任务正在使用该缓存视频，保留文件: " + absFile)
			}
			return
		}
	}
	removed := os.Remove(absFile) == nil
	_ = os.Remove(leasePath)
	parentDir := filepath.Dir(absFile)
	if filepath.Base(filepath.Dir(parentDir)) == "cache" {
		hasOtherMedia := false
		if entries, rErr := os.ReadDir(parentDir); rErr == nil {
			for _, ent := range entries {
				nm := ent.Name()
				if !strings.HasPrefix(nm, ".") && !strings.HasSuffix(nm, ".lock") && !strings.HasSuffix(nm, ".sha256") {
					hasOtherMedia = true
					break
				}
			}
		}
		if !hasOtherMedia {
			_ = os.Remove(filepath.Join(parentDir, ".source.sha256"))
			_ = os.Remove(filepath.Join(parentDir, ".stage.lock"))
			_ = os.Remove(parentDir)
		}
	}
	removeSourceIndexPath(stageRoot, absFile)
	if removed && logBoth != nil {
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

func runSingleMode(ctx context.Context, m *TaskManifest, st *TaskStatus, tdir, stPath string, setStage func(string, int, string, string, string), logBoth func(string), logRaw func(string, byte), releaseComputeSlot func(bool)) error {
	outputFile := expandHomeTilde(m.OutputPath)
	m.OutputPath = outputFile
	inferDoneFile := filepath.Join(tdir, "infer.done")
	stageDir := resolveTaskStageDir(m)
	if outputFile != "" {
		outParent := filepath.Dir(outputFile)
		if _, err := ensureDirReady(outParent, 0o755); err != nil {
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
	releaseLease := func() {}
	defer func() {
		releaseLease()
	}()
	canonicalSource := ""
	inputPath := m.InputPath
	if resolvedOut != "" {
		outputFile = resolvedOut
		logBoth("[jasna-studio] 检测到推理已完成，跳过推理直接继续后续阶段: " + outputFile)
	} else {
		srcType := strings.ToLower(strings.TrimSpace(m.InputSource))
		if srcType == "url" || srcType == "rclone" || srcType == "shared_path" {
			if srcType == "url" || srcType == "rclone" {
				setStage("downloading", 0, "", "", "")
			}
			item := TaskInputManifestItem{
				Source:     srcType,
				URL:        m.InputURL,
				FileName:   m.InputFileName,
				RclonePath: m.InputRclonePath,
				Path:       m.InputPath,
			}
			canonicalSource = canonicalStageSource(srcType, item, m)
			var stageErr error
			inputPath, stagedSource, releaseLease, stageErr = stageTaskInputWithLease(
				ctx, m, item, stageDir, 0,
				func() {
					if srcType == "url" || srcType == "rclone" {
						setStage("downloading", 0, "", "", "")
					}
				},
				logBoth, logRaw,
			)
			if cancelRequested.Load() {
				setStage("cancelled", 130, "用户手动取消", "", "")
				return errors.New("用户手动取消")
			}
			if stageErr != nil {
				logBoth("[jasna-studio] 拉取输入视频失败: " + stageErr.Error())
				_ = loadJSON(stPath, st)
				st.LastStage = "downloading"
				_ = saveJSONAtomic(stPath, st)
				setStage("failed", 1, stageErr.Error(), "", "")
				return stageErr
			}
			m.InputPath = inputPath
			_ = loadJSON(stPath, st)
			st.InputPath = inputPath
			probeCtx, probeCancel := context.WithTimeout(ctx, 15*time.Second)
			populateTaskMediaInfo(probeCtx, st, m.JasnaRoot)
			probeCancel()
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
		} else {
			_ = loadJSON(stPath, st)
			if st.FileSizeBytes <= 0 || st.MediaDurationSec <= 0 || st.FrameCount <= 0 || st.FPS <= 0 ||
				st.VideoWidth <= 0 || st.VideoHeight <= 0 || st.BitrateBps <= 0 {
				probeCtx, probeCancel := context.WithTimeout(ctx, 15*time.Second)
				populateTaskMediaInfo(probeCtx, st, m.JasnaRoot)
				probeCancel()
				if st.FileSizeBytes > 0 || st.MediaDurationSec > 0 || st.FrameCount > 0 || st.FPS > 0 ||
					(st.VideoWidth > 0 && st.VideoHeight > 0) || st.BitrateBps > 0 {
					st.UpdatedAt = utcNow()
					_ = saveJSONAtomic(stPath, st)
				}
			}
		}

		_, rc, err := runJasnaWithInPlaceRetry(ctx, m, st, stPath, m.ID, inputPath, outputFile, false, setStage, logBoth, logRaw)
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

	releaseLease()
	if m.CleanupStagedInput && stagedSource {
		cleanupStagedFileIfUnused(resolveTaskStageRoot(m, stageDir), inputPath, m.ID, canonicalSource, nil, logBoth)
		stagedSource = false
	}

	reloadTaskUploadConfig(tdir, m, logBoth)
	outputFile = expandHomeTilde(outputFile)
	if !fileExists(outputFile) {
		if loc := resolveLocalOutput(outputFile, m.UploadSuffix, ""); loc != "" {
			outputFile = loc
		}
	}
	if loadJSON(stPath, st) == nil {
		if st.OutputMedia == nil && m.Mode == "run" && fileExists(outputFile) {
			pCtx, pCancel := context.WithTimeout(ctx, 15*time.Second)
			populateTaskOutputMediaInfo(pCtx, st, outputFile, m.JasnaRoot)
			pCancel()
		}
		syncStatusUploadFields(st, m)
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
	}

	remotePath := ""
	if m.AutoUpload && m.Mode == "run" && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none" {
		outputFile = expandHomeTilde(outputFile)
		if !fileExists(outputFile) {
			if loc := resolveLocalOutput(outputFile, m.UploadSuffix, ""); loc != "" {
				outputFile = loc
			}
		}
		setStage("uploading", 0, "", "", outputFile)
		if releaseComputeSlot != nil {
			releaseComputeSlot(true)
		}
		uploadAttempt := 0
		var upErr error
		remotePath, upErr = runUploadWithRetry(ctx, st, stPath, filepath.Join(tdir, "manifest.json"), logBoth, func() (string, error) {
			uploadAttempt++
			reloadTaskUploadConfig(tdir, m, logBoth)
			if !m.AutoUpload || strings.ToLower(strings.TrimSpace(m.UploadMode)) == "none" {
				if loadJSON(stPath, st) == nil {
					syncStatusUploadFields(st, m)
					st.UpdatedAt = utcNow()
					_ = saveJSONAtomic(stPath, st)
				}
				return "", nil
			}
			outputFile = expandHomeTilde(outputFile)
			if !fileExists(outputFile) {
				if loc := resolveLocalOutput(outputFile, m.UploadSuffix, ""); loc != "" {
					outputFile = loc
				}
			}
			if uploadAttempt > 1 {
				setStage("uploading", 0, "", "", outputFile)
			}
			destTarget := effectiveUploadDest(m.UploadMode, m.DriveDest, m.LocalCopyDir)
			return workerUploadOneFileFn(
				ctx, outputFile, m.UploadMode, m.UploadSuffix, destTarget, m.JasnaRoot,
				m.DriveChunkSize, m.DriveTransfers, "", logBoth,
				func(renamed string) {
					outputFile = renamed
					_ = loadJSON(stPath, st)
					st.OutputPath = renamed
					st.UpdatedAt = utcNow()
					_ = saveJSONAtomic(stPath, st)
				},
			)
		})
		if cancelRequested.Load() {
			setStage("cancelled", 130, "用户手动取消", "", "")
			return errors.New("用户手动取消")
		}
		if upErr != nil {
			logBoth("[jasna-studio] 上传失败: " + upErr.Error())
			setStage("failed", 1, upErr.Error(), "", outputFile)
			return upErr
		}
	} else if releaseComputeSlot != nil {
		releaseComputeSlot(false)
	}

	setStage("succeeded", 0, "", remotePath, outputFile)
	if m.Mode == "trial" {
		logBoth("[jasna-studio] Jasna 试用测速任务完成！（仅测速模式，未生成正式成品文件）")
	} else {
		logBoth("[jasna-studio] Jasna 任务完成！输出文件: " + outputFile)
	}
	return nil
}

type batchUploadJob struct {
	idx            int
	outPath        string
	uploadMode     string
	uploadSuffix   string
	driveDest      string
	localCopyDir   string
	driveChunkSize string
	driveTransfers int
}

func runBatchMode(ctx context.Context, m *TaskManifest, st *TaskStatus, tdir, stPath string, setStage func(string, int, string, string, string), logBoth func(string), logRaw func(string, byte), releaseComputeSlot func(bool)) error {
	m.OutputDir = expandHomeTilde(m.OutputDir)
	m.WorkDir = expandHomeTilde(m.WorkDir)
	if m.OutputDir != "" {
		if _, err := ensureDirReady(m.OutputDir, 0o755); err != nil {
			errMsg := fmt.Sprintf("创建批量输出目录失败 (%s): %v", m.OutputDir, err)
			logBoth("[jasna-studio] " + errMsg)
			setStage("failed", 1, errMsg, "", "")
			return errors.New(errMsg)
		}
	}
	if _, err := ensureDirReady(m.WorkDir, 0o700); err != nil {
		errMsg := fmt.Sprintf("创建工作目录失败 (%s): %v", m.WorkDir, err)
		logBoth("[jasna-studio] " + errMsg)
		setStage("failed", 1, errMsg, "", "")
		return errors.New(errMsg)
	}
	stageDir := resolveTaskStageDir(m)

	var stMu sync.Mutex
	var logMu sync.Mutex
	safeLogBoth := func(msg string) {
		logMu.Lock()
		logBoth(msg)
		logMu.Unlock()
	}
	lockedSetStage := func(stage string, rc int, errMsg, rpath, outp string) {
		stMu.Lock()
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		setStage(stage, rc, errMsg, rpath, outp)
		stMu.Unlock()
	}

	total := len(st.Items)
	{
		probeCtx, probeCancel := context.WithTimeout(ctx, 30*time.Second)
		stMu.Lock()
		populateTaskMediaInfo(probeCtx, st, m.JasnaRoot)
		_ = saveJSONAtomic(stPath, st)
		stMu.Unlock()
		probeCancel()
	}
	safeLogBoth(fmt.Sprintf("[jasna-studio] 开始顺序队列处理: 共 %d 部视频 (模型: %s, 模式: %s)", total, m.Model, m.Mode))

	chSize := total
	if chSize < 1 {
		chSize = 1
	}
	uploadCh := make(chan batchUploadJob, chSize)
	var uploadWg sync.WaitGroup
	uploadWg.Add(1)
	go func() {
		defer uploadWg.Done()
		for job := range uploadCh {
			if cancelRequested.Load() || ctx.Err() != nil {
				stMu.Lock()
				if job.idx >= 0 && job.idx < len(st.Items) {
					st.Items[job.idx].Stage = "cancelled"
					st.Items[job.idx].Error = "用户手动取消"
					st.Items[job.idx].FinishedAt = utcNow()
				}
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				continue
			}

			stMu.Lock()
			if job.idx >= 0 && job.idx < len(st.Items) {
				st.Items[job.idx].Detail = "正在上传/归档输出..."
				if st.Stage == "uploading" {
					st.CurrentItemIndex = job.idx
					st.CurrentItemName = filepath.Base(job.outPath)
				}
			}
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			stMu.Unlock()

			destTarget := effectiveUploadDest(job.uploadMode, job.driveDest, job.localCopyDir)
			rpath, upErr := workerUploadOneFileFn(
				ctx, job.outPath, job.uploadMode, job.uploadSuffix, destTarget, m.JasnaRoot,
				job.driveChunkSize, job.driveTransfers, "", safeLogBoth,
				func(renamed string) {
					stMu.Lock()
					job.outPath = renamed
					if job.idx >= 0 && job.idx < len(st.Items) {
						st.Items[job.idx].OutputPath = renamed
					}
					st.UpdatedAt = utcNow()
					_ = saveJSONAtomic(stPath, st)
					stMu.Unlock()
				},
			)

			stMu.Lock()
			if cancelRequested.Load() || ctx.Err() != nil {
				if job.idx >= 0 && job.idx < len(st.Items) {
					st.Items[job.idx].Stage = "cancelled"
					st.Items[job.idx].Error = "用户手动取消"
					st.Items[job.idx].FinishedAt = utcNow()
				}
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				continue
			}
			if upErr != nil {
				if job.idx >= 0 && job.idx < len(st.Items) {
					st.Items[job.idx].Stage = "failed"
					st.Items[job.idx].Error = truncateStr(upErr.Error(), 400)
					st.Items[job.idx].Detail = st.Items[job.idx].Error
					st.Items[job.idx].FinishedAt = utcNow()
				}
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 上传失败: %v", job.idx+1, total, upErr))
				continue
			}
			if job.idx >= 0 && job.idx < len(st.Items) {
				st.Items[job.idx].RemotePath = rpath
				if rpath != "" {
					st.RemotePath = rpath
				}
				st.Items[job.idx].Stage = "succeeded"
				st.Items[job.idx].Progress = 100
				st.Items[job.idx].Error = ""
				st.Items[job.idx].Detail = "已完成"
				if rpath != "" {
					st.Items[job.idx].Detail += " -> " + rpath
				}
				st.Items[job.idx].FinishedAt = utcNow()
			}
			recomputeTaskCounts(st)
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			var doneOutPath string
			if job.idx >= 0 && job.idx < len(st.Items) {
				doneOutPath = st.Items[job.idx].OutputPath
			}
			stMu.Unlock()
			safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 完成: %s", job.idx+1, total, doneOutPath))
		}
	}()

	var fatalErr error
	var fatalRC int

	for idx := 0; idx < total; idx++ {
		if cancelRequested.Load() || ctx.Err() != nil {
			stMu.Lock()
			if idx < len(st.Items) {
				st.Items[idx].Stage = "cancelled"
				st.Items[idx].Error = "用户手动取消"
				st.Items[idx].FinishedAt = utcNow()
			}
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			stMu.Unlock()
			break
		}

		stMu.Lock()
		alreadySucceeded := st.Items[idx].Stage == "succeeded"
		inPath := expandHomeTilde(st.Items[idx].InputPath)
		outPath := expandHomeTilde(st.Items[idx].OutputPath)
		if alreadySucceeded {
			stMu.Unlock()
			safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 已完成，跳过: %s", idx+1, total, inPath))
			continue
		}
		st.Items[idx].InputPath = inPath
		st.Items[idx].OutputPath = outPath
		stemName := filepath.Base(inPath)
		if stemName == "" || stemName == "." {
			stemName = fmt.Sprintf("item_%d", idx+1)
		}
		st.CurrentItemIndex = idx
		st.CurrentItemName = stemName
		if st.Items[idx].StartedAt == "" {
			st.Items[idx].StartedAt = utcNow()
		}
		st.Items[idx].FinishedAt = ""
		outRef := m.OutputDir
		if outRef == "" {
			outRef = outPath
		}
		remotePathSnapshot := st.RemotePath
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		stMu.Unlock()

		inferMarker := filepath.Join(tdir, fmt.Sprintf("infer_done_%d", idx))
		var existingOut string
		if fileExists(inferMarker) {
			existingOut = resolveLocalOutput(outPath, m.UploadSuffix, "")
		}

		stagedSource := false
		releaseLease := func() {}
		canonicalSource := ""
		if existingOut != "" {
			outPath = existingOut
			stMu.Lock()
			st.Items[idx].OutputPath = outPath
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			stMu.Unlock()
			safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 检测到已完成推理输出 (%s)，跳过推理直接进入后续阶段", idx+1, total, outPath))
		} else {
			if idx < len(m.InputItems) {
				itemCfg := m.InputItems[idx]
				srcType := strings.ToLower(strings.TrimSpace(itemCfg.Source))
				if srcType == "url" || srcType == "rclone" || srcType == "shared_path" {
					canonicalSource = canonicalStageSource(srcType, itemCfg, m)
					resolvedIn, isStaged, rel, stageErr := stageTaskInputWithLease(
						ctx, m, itemCfg, stageDir, idx+1,
						func() {
							if srcType == "url" || srcType == "rclone" {
								stMu.Lock()
								st.Items[idx].Stage = "downloading"
								st.Items[idx].Error = ""
								st.Items[idx].Progress = 0
								st.Items[idx].Detail = "正在拉取源视频 " + stemName
								st.UpdatedAt = utcNow()
								_ = saveJSONAtomic(stPath, st)
								rem := st.RemotePath
								setStage("downloading", 0, "", rem, outRef)
								stMu.Unlock()
							}
						},
						safeLogBoth, logRaw,
					)
					releaseLease = rel
					if cancelRequested.Load() || ctx.Err() != nil {
						releaseLease()
						stMu.Lock()
						st.Items[idx].Stage = "cancelled"
						st.Items[idx].Error = "用户手动取消"
						st.Items[idx].FinishedAt = utcNow()
						st.UpdatedAt = utcNow()
						_ = saveJSONAtomic(stPath, st)
						setStage("cancelled", 130, "用户手动取消", "", "")
						stMu.Unlock()
						close(uploadCh)
						uploadWg.Wait()
						return errors.New("用户手动取消")
					}
					if stageErr != nil {
						releaseLease()
						errMsg := truncateStr(stageErr.Error(), 400)
						stMu.Lock()
						st.Items[idx].Stage = "failed"
						st.Items[idx].Error = errMsg
						st.Items[idx].Detail = errMsg
						st.Items[idx].FinishedAt = utcNow()
						recomputeTaskCounts(st)
						st.UpdatedAt = utcNow()
						_ = saveJSONAtomic(stPath, st)
						stMu.Unlock()
						safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 拉取失败: %s", idx+1, total, errMsg))
						continue
					}
					inPath = resolvedIn
					stagedSource = isStaged
					stemName = filepath.Base(inPath)
					var probedBatchItem MediaProbeItem
					if st.Items[idx].FileSizeBytes <= 0 || st.Items[idx].FrameCount <= 0 ||
						st.Items[idx].VideoWidth <= 0 || st.Items[idx].BitrateBps <= 0 {
						pCtx, pCancel := context.WithTimeout(ctx, 15*time.Second)
						probedBatchItem = probeVideoMediaFn(pCtx, inPath, m.JasnaRoot)
						pCancel()
					}
					stMu.Lock()
					st.Items[idx].InputPath = inPath
					if st.Items[idx].FileSizeBytes <= 0 && probedBatchItem.FileSizeBytes > 0 {
						st.Items[idx].FileSizeBytes = probedBatchItem.FileSizeBytes
					}
					if st.Items[idx].MediaDurationSec <= 0 && probedBatchItem.MediaDurationSec > 0 {
						st.Items[idx].MediaDurationSec = probedBatchItem.MediaDurationSec
					}
					if st.Items[idx].FrameCount <= 0 && probedBatchItem.FrameCount > 0 {
						st.Items[idx].FrameCount = probedBatchItem.FrameCount
					}
					if st.Items[idx].FPS <= 0 && probedBatchItem.FPS > 0 {
						st.Items[idx].FPS = probedBatchItem.FPS
					}
					if (st.Items[idx].VideoWidth <= 0 || st.Items[idx].VideoHeight <= 0) && probedBatchItem.VideoWidth > 0 && probedBatchItem.VideoHeight > 0 {
						st.Items[idx].VideoWidth = probedBatchItem.VideoWidth
						st.Items[idx].VideoHeight = probedBatchItem.VideoHeight
					}
					if st.Items[idx].BitrateBps <= 0 && probedBatchItem.BitrateBps > 0 {
						st.Items[idx].BitrateBps = probedBatchItem.BitrateBps
					}
					aggregateTaskMediaTotals(st)
					st.CurrentItemName = stemName
					st.UpdatedAt = utcNow()
					_ = saveJSONAtomic(stPath, st)
					stMu.Unlock()
				}
			}

			stMu.Lock()
			st.Items[idx].Stage = "processing"
			st.Items[idx].Error = ""
			st.Items[idx].Progress = 0
			st.Items[idx].Detail = "准备处理 " + stemName
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			remotePathSnapshot = st.RemotePath
			setStage("processing", 0, "", remotePathSnapshot, outRef)
			stMu.Unlock()
			safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 开始处理: %s -> %s", idx+1, total, inPath, outPath))

			tail, rc, runErr := runJasnaWithInPlaceRetryWithMu(ctx, m, st, stPath, m.ID, inPath, outPath, false, &stMu, lockedSetStage, safeLogBoth, logRaw)
			if cancelRequested.Load() || ctx.Err() != nil {
				releaseLease()
				stMu.Lock()
				st.Items[idx].Stage = "cancelled"
				st.Items[idx].Error = "用户手动取消"
				st.Items[idx].FinishedAt = utcNow()
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				setStage("cancelled", 130, "用户手动取消", "", "")
				stMu.Unlock()
				close(uploadCh)
				uploadWg.Wait()
				return errors.New("用户手动取消")
			}
			if runErr != nil {
				releaseLease()
				errMsg := runErr.Error()
				if len(tail) > 0 {
					start := len(tail) - 3
					if start < 0 {
						start = 0
					}
					errMsg = strings.Join(tail[start:], " | ")
				}
				stMu.Lock()
				st.Items[idx].Stage = "failed"
				st.Items[idx].Error = truncateStr(errMsg, 400)
				st.Items[idx].Detail = st.Items[idx].Error
				st.Items[idx].FinishedAt = utcNow()
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 失败: %s", idx+1, total, errMsg))
				matchedFatal := false
				for _, pat := range fatalBatchPatterns {
					if strings.Contains(errMsg, pat) {
						matchedFatal = true
						fatalRC = rc
						fatalErr = fmt.Errorf("致命环境错误 (%s): %s", stemName, errMsg)
						break
					}
				}
				if matchedFatal {
					break
				}
				continue
			}
			if m.Mode == "run" {
				_ = writeFileAtomic(inferMarker, []byte("ok\n"), 0o600)
			}
		}

		releaseLease()
		if m.CleanupStagedInput && stagedSource {
			var remainingItems []TaskInputManifestItem
			if idx+1 < len(m.InputItems) {
				remainingItems = m.InputItems[idx+1:]
			}
			cleanupStagedFileIfUnused(resolveTaskStageRoot(m, stageDir), inPath, m.ID, canonicalSource, remainingItems, safeLogBoth)
		}

		outPath = expandHomeTilde(outPath)
		if !fileExists(outPath) {
			if loc := resolveLocalOutput(outPath, m.UploadSuffix, ""); loc != "" {
				outPath = loc
			}
		}
		var probedOutOM *OutputMediaInfo
		if m.Mode == "run" && fileExists(outPath) {
			pCtx, pCancel := context.WithTimeout(ctx, 15*time.Second)
			probedOutOM = mediaProbeItemToOutputMedia(probeVideoMediaFn(pCtx, outPath, m.JasnaRoot))
			pCancel()
		}

		stMu.Lock()
		if probedOutOM != nil && idx >= 0 && idx < len(st.Items) && st.Items[idx].OutputMedia == nil {
			st.Items[idx].OutputMedia = probedOutOM
			aggregateTaskOutputMediaTotals(st)
		}
		reloadTaskUploadConfig(tdir, m, safeLogBoth)
		syncStatusUploadFields(st, m)
		autoUpload := m.AutoUpload && m.Mode == "run" && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none"
		var job batchUploadJob
		if autoUpload {
			outPath = expandHomeTilde(outPath)
			if !fileExists(outPath) {
				if loc := resolveLocalOutput(outPath, m.UploadSuffix, ""); loc != "" {
					outPath = loc
				}
			}
			st.Items[idx].OutputPath = outPath
			st.Items[idx].Stage = "uploading"
			if st.Items[idx].Progress < 90 {
				st.Items[idx].Progress = 90
			}
			st.Items[idx].Detail = "等待后台上传/归档..."
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			job = batchUploadJob{
				idx:            idx,
				outPath:        outPath,
				uploadMode:     m.UploadMode,
				uploadSuffix:   m.UploadSuffix,
				driveDest:      m.DriveDest,
				localCopyDir:   m.LocalCopyDir,
				driveChunkSize: m.DriveChunkSize,
				driveTransfers: m.DriveTransfers,
			}
		} else {
			st.Items[idx].Stage = "succeeded"
			st.Items[idx].Progress = 100
			st.Items[idx].Error = ""
			st.Items[idx].Detail = "已完成"
			st.Items[idx].FinishedAt = utcNow()
			recomputeTaskCounts(st)
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
		}
		stMu.Unlock()

		if autoUpload {
			uploadCh <- job
			if idx+1 < total {
				safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 推理完成，已转入后台上传/归档，继续处理下一项...", idx+1, total))
			}
		} else {
			safeLogBoth(fmt.Sprintf("[jasna-studio] [%d/%d] 完成: %s", idx+1, total, outPath))
		}
	}

	close(uploadCh)

	hasRemainingUploads := false
	firstUploadIdx := -1
	var firstUploadName string
	stMu.Lock()
	for i := range st.Items {
		if st.Items[i].Stage == "uploading" {
			hasRemainingUploads = true
			if firstUploadIdx < 0 {
				firstUploadIdx = i
				firstUploadName = filepath.Base(st.Items[i].OutputPath)
			}
		}
	}
	if hasRemainingUploads && !cancelRequested.Load() && ctx.Err() == nil && fatalErr == nil {
		if firstUploadIdx >= 0 {
			st.CurrentItemIndex = firstUploadIdx
			st.CurrentItemName = firstUploadName
		}
		outRef := m.OutputDir
		if outRef == "" && firstUploadIdx >= 0 {
			outRef = st.Items[firstUploadIdx].OutputPath
		}
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		setStage("uploading", 0, "", st.RemotePath, outRef)
	}
	stMu.Unlock()

	if hasRemainingUploads && !cancelRequested.Load() && ctx.Err() == nil {
		safeLogBoth("[jasna-studio] 批量推理已全部完成，正在后台上传/归档剩余成品，已释放算力槽位供下一任务启动...")
		if releaseComputeSlot != nil {
			releaseComputeSlot(true)
		}
	} else if releaseComputeSlot != nil {
		releaseComputeSlot(false)
	}

	uploadWg.Wait()

	stMu.Lock()
	recomputeTaskCounts(st)
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(stPath, st)
	completedCnt := st.CompletedItems
	failedCnt := st.FailedItems
	remotePathFinal := st.RemotePath
	stMu.Unlock()

	if cancelRequested.Load() || ctx.Err() != nil {
		lockedSetStage("cancelled", 130, fmt.Sprintf("用户手动取消（已完成 %d/%d）", completedCnt, total), "", "")
		return errors.New("用户手动取消")
	}
	if fatalErr != nil {
		lockedSetStage("failed", fatalRC, fatalErr.Error(), remotePathFinal, m.OutputDir)
		return fatalErr
	}
	if failedCnt == 0 {
		lockedSetStage("succeeded", 0, "", remotePathFinal, m.OutputDir)
		safeLogBoth(fmt.Sprintf("[jasna-studio] 顺序队列全部完成！共 %d/%d 部成功", completedCnt, total))
		return nil
	}
	errSummary := fmt.Sprintf("已完成 %d/%d 部，%d 部失败，可点击「断点续传」仅重跑未完成项", completedCnt, total, failedCnt)
	lockedSetStage("failed", 1, errSummary, remotePathFinal, m.OutputDir)
	safeLogBoth("[jasna-studio] " + errSummary)
	return errors.New(errSummary)
}

type dirUploadJob struct {
	idx            int
	inPath         string
	outPath        string
	uploadMode     string
	uploadSuffix   string
	driveDest      string
	localCopyDir   string
	driveChunkSize string
	driveTransfers int
}

func runDirMode(ctx context.Context, m *TaskManifest, st *TaskStatus, tdir, stPath string, setStage func(string, int, string, string, string), logBoth func(string), logRaw func(string, byte), releaseComputeSlot func(bool)) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.OutputDir = expandHomeTilde(m.OutputDir)
	m.InputDir = expandHomeTilde(m.InputDir)
	if m.OutputDir != "" {
		if _, err := ensureDirReady(m.OutputDir, 0o755); err != nil {
			errMsg := fmt.Sprintf("创建批量输出目录失败 (%s): %v", m.OutputDir, err)
			logBoth("[jasna-studio] " + errMsg)
			setStage("failed", 1, errMsg, "", m.OutputDir)
			return errors.New(errMsg)
		}
	}

	var stMu sync.Mutex
	var logMu sync.Mutex
	safeLogBoth := func(msg string) {
		logMu.Lock()
		logBoth(msg)
		logMu.Unlock()
	}
	lockedSetStage := func(stage string, rc int, errMsg, rpath, outp string) {
		stMu.Lock()
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		setStage(stage, rc, errMsg, rpath, outp)
		stMu.Unlock()
	}

	scanDirItems(st, m.InputDir, m.OutputDir, m.OutputPattern, m.OutputFormat, stPath)
	lockedSetStage("processing", 0, "", "", m.OutputDir)

	dirExportsPath := filepath.Join(tdir, "dir_exports.tsv")
	_ = os.Remove(dirExportsPath)

	var queueMu sync.Mutex
	var uploadQueue []dirUploadJob
	queueClosed := false
	queueCond := sync.NewCond(&queueMu)
	pushUploadJob := func(job dirUploadJob) {
		queueMu.Lock()
		if !queueClosed {
			uploadQueue = append(uploadQueue, job)
			queueCond.Signal()
		}
		queueMu.Unlock()
	}
	closeUploadQueue := func() {
		queueMu.Lock()
		queueClosed = true
		queueCond.Broadcast()
		queueMu.Unlock()
	}
	popUploadJob := func() (dirUploadJob, bool) {
		queueMu.Lock()
		defer queueMu.Unlock()
		for len(uploadQueue) == 0 && !queueClosed {
			queueCond.Wait()
		}
		if len(uploadQueue) == 0 {
			return dirUploadJob{}, false
		}
		job := uploadQueue[0]
		uploadQueue = uploadQueue[1:]
		return job, true
	}

	stageDir := filepath.Join(tdir, ".upload_stage")
	var uploadWg sync.WaitGroup
	uploadWg.Add(1)
	go func() {
		defer uploadWg.Done()
		for {
			job, ok := popUploadJob()
			if !ok {
				return
			}
			if cancelRequested.Load() || ctx.Err() != nil {
				stMu.Lock()
				if job.idx >= 0 && job.idx < len(st.Items) {
					st.Items[job.idx].Stage = "cancelled"
					st.Items[job.idx].Error = "用户手动取消"
					st.Items[job.idx].FinishedAt = utcNow()
				}
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				continue
			}

			stMu.Lock()
			if job.idx >= 0 && job.idx < len(st.Items) {
				st.Items[job.idx].Detail = "正在上传/归档输出..."
				if st.Stage == "uploading" {
					st.CurrentItemIndex = job.idx
					st.CurrentItemName = filepath.Base(job.outPath)
				}
			}
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			stMu.Unlock()

			destTarget := effectiveUploadDest(job.uploadMode, job.driveDest, job.localCopyDir)
			rpath, upErr := workerUploadOneFileFn(
				ctx, job.outPath, job.uploadMode, job.uploadSuffix, destTarget, m.JasnaRoot,
				job.driveChunkSize, job.driveTransfers, stageDir, safeLogBoth, nil,
			)

			stMu.Lock()
			if cancelRequested.Load() || ctx.Err() != nil {
				if job.idx >= 0 && job.idx < len(st.Items) {
					st.Items[job.idx].Stage = "cancelled"
					st.Items[job.idx].Error = "用户手动取消"
					st.Items[job.idx].FinishedAt = utcNow()
				}
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				continue
			}
			if upErr != nil {
				if job.idx >= 0 && job.idx < len(st.Items) {
					st.Items[job.idx].Stage = "failed"
					st.Items[job.idx].Error = truncateStr(upErr.Error(), 300)
					st.Items[job.idx].Detail = st.Items[job.idx].Error
					st.Items[job.idx].FinishedAt = utcNow()
				}
				recomputeTaskCounts(st)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
				stMu.Unlock()
				safeLogBoth(fmt.Sprintf("[jasna-studio] 上传失败 (%s): %v", job.outPath, upErr))
				continue
			}
			if job.idx >= 0 && job.idx < len(st.Items) {
				st.Items[job.idx].OutputPath = job.outPath
				if rpath != "" {
					st.Items[job.idx].RemotePath = rpath
					st.RemotePath = rpath
				}
				st.Items[job.idx].Stage = "succeeded"
				st.Items[job.idx].Progress = 100
				st.Items[job.idx].Error = ""
				st.Items[job.idx].Detail = "已完成"
				if rpath != "" {
					st.Items[job.idx].Detail += " -> " + rpath
				}
				st.Items[job.idx].FinishedAt = utcNow()
			}
			recomputeTaskCounts(st)
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)
			stMu.Unlock()
		}
	}()

	processedIdx := make(map[int]bool)
	processedOut := make(map[string]bool)

	enqueueDirExport := func(inFile, outFile string, jasnaRunning bool) {
		inFile = expandHomeTilde(strings.TrimSpace(inFile))
		outFile = expandHomeTilde(strings.TrimSpace(outFile))
		if inFile == "" && outFile == "" {
			return
		}
		var jobToPush *dirUploadJob

		stMu.Lock()
		idx := findDirItem(st.Items, inFile)
		if idx < 0 {
			st.Items = append(st.Items, TaskItemStatus{
				Index:      len(st.Items),
				InputPath:  inFile,
				OutputPath: outFile,
				Stage:      "processing",
			})
			idx = len(st.Items) - 1
		}
		if processedIdx[idx] || (outFile != "" && processedOut[outFile]) {
			stMu.Unlock()
			return
		}

		reloadTaskUploadConfig(tdir, m, safeLogBoth)
		syncStatusUploadFields(st, m)
		autoUpload := m.AutoUpload && m.Mode == "run" && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none"

		if st.Items[idx].Stage == "succeeded" && (!autoUpload || st.Items[idx].RemotePath != "") {
			processedIdx[idx] = true
			if outFile != "" {
				processedOut[outFile] = true
			}
			stMu.Unlock()
			return
		}

		processedIdx[idx] = true
		if outFile != "" {
			processedOut[outFile] = true
			st.Items[idx].OutputPath = outFile
		} else {
			outFile = expandHomeTilde(st.Items[idx].OutputPath)
		}
		needOutProbe := st.Items[idx].OutputMedia == nil && m.Mode == "run" && outFile != "" && fileExists(outFile)
		if needOutProbe {
			stMu.Unlock()
			pCtx, pCancel := context.WithTimeout(ctx, 15*time.Second)
			probedDirOM := mediaProbeItemToOutputMedia(probeVideoMediaFn(pCtx, outFile, m.JasnaRoot))
			pCancel()
			stMu.Lock()
			if probedDirOM != nil && idx >= 0 && idx < len(st.Items) && st.Items[idx].OutputMedia == nil {
				st.Items[idx].OutputMedia = probedDirOM
				aggregateTaskOutputMediaTotals(st)
			}
		}

		if autoUpload {
			st.Items[idx].Stage = "uploading"
			if st.Items[idx].Progress < 90 {
				st.Items[idx].Progress = 90
			}
			st.Items[idx].Detail = "等待后台上传/归档..."
			job := dirUploadJob{
				idx:            idx,
				inPath:         inFile,
				outPath:        outFile,
				uploadMode:     m.UploadMode,
				uploadSuffix:   m.UploadSuffix,
				driveDest:      m.DriveDest,
				localCopyDir:   m.LocalCopyDir,
				driveChunkSize: m.DriveChunkSize,
				driveTransfers: m.DriveTransfers,
			}
			jobToPush = &job
		} else {
			st.Items[idx].Stage = "succeeded"
			st.Items[idx].Progress = 100
			st.Items[idx].Error = ""
			st.Items[idx].Detail = "已完成"
			st.Items[idx].FinishedAt = utcNow()
		}

		if jasnaRunning {
			for candIdx := idx + 1; candIdx < len(st.Items); candIdx++ {
				if st.Items[candIdx].Stage == "pending" || st.Items[candIdx].Stage == "processing" {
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
		}
		recomputeTaskCounts(st)
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		stMu.Unlock()

		if jobToPush != nil {
			pushUploadJob(*jobToPush)
			if jasnaRunning {
				safeLogBoth(fmt.Sprintf("[jasna-studio] 视频导出完成 (%s)，已转入后台上传/归档，继续处理目录内其余视频...", filepath.Base(outFile)))
			}
		}
	}

	consumedLines := 0
	pollDirExports := func(jasnaRunning bool) {
		raw, rErr := os.ReadFile(dirExportsPath)
		if rErr != nil || len(raw) == 0 {
			return
		}
		txt := strings.ReplaceAll(string(raw), "\r\n", "\n")
		lastNL := strings.LastIndexByte(txt, '\n')
		if lastNL < 0 {
			return
		}
		complete := txt[:lastNL]
		lines := strings.Split(complete, "\n")
		for consumedLines < len(lines) {
			line := lines[consumedLines]
			consumedLines++
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) != 2 {
				continue
			}
			enqueueDirExport(parts[0], parts[1], jasnaRunning)
		}
	}

	stopWatchCh := make(chan struct{})
	var watchWg sync.WaitGroup
	watchWg.Add(1)
	go func() {
		defer watchWg.Done()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopWatchCh:
				return
			case <-ticker.C:
				pollDirExports(true)
			}
		}
	}()

	_, rc, err := runJasnaWithInPlaceRetryWithMu(ctx, m, st, stPath, m.ID, m.InputDir, m.OutputDir, true, &stMu, lockedSetStage, safeLogBoth, logRaw)

	close(stopWatchCh)
	watchWg.Wait()
	pollDirExports(false)

	type fallbackSweepItem struct {
		inPath  string
		outPath string
	}
	var sweepItems []fallbackSweepItem
	stMu.Lock()
	for i := range st.Items {
		stName := st.Items[i].Stage
		if stName == "pending" || stName == "processing" || stName == "exporting" {
			outP := expandHomeTilde(st.Items[i].OutputPath)
			if outP != "" && fileExists(outP) {
				if info, stErr := os.Stat(outP); stErr == nil && info.Size() > 0 {
					sweepItems = append(sweepItems, fallbackSweepItem{inPath: st.Items[i].InputPath, outPath: outP})
					continue
				}
			}
			if err == nil && !cancelRequested.Load() && ctx.Err() == nil {
				st.Items[i].Stage = "skipped"
				st.Items[i].Detail = "未生成输出视频"
				if st.Items[i].FinishedAt == "" {
					st.Items[i].FinishedAt = utcNow()
				}
			}
		}
	}
	recomputeTaskCounts(st)
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(stPath, st)
	stMu.Unlock()

	for _, sw := range sweepItems {
		enqueueDirExport(sw.inPath, sw.outPath, false)
	}

	closeUploadQueue()

	hasRemainingUploads := false
	firstUploadIdx := -1
	var firstUploadName string
	stMu.Lock()
	for i := range st.Items {
		if st.Items[i].Stage == "uploading" {
			hasRemainingUploads = true
			if firstUploadIdx < 0 {
				firstUploadIdx = i
				firstUploadName = filepath.Base(st.Items[i].OutputPath)
			}
		}
	}
	if hasRemainingUploads && !cancelRequested.Load() && ctx.Err() == nil && err == nil {
		if firstUploadIdx >= 0 {
			st.CurrentItemIndex = firstUploadIdx
			st.CurrentItemName = firstUploadName
		}
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		setStage("uploading", 0, "", st.RemotePath, m.OutputDir)
	}
	stMu.Unlock()

	if hasRemainingUploads && !cancelRequested.Load() && ctx.Err() == nil {
		safeLogBoth("[jasna-studio] 目录推理已全部完成，正在后台上传/归档剩余成品，已释放算力槽位供下一任务启动...")
		if releaseComputeSlot != nil {
			releaseComputeSlot(true)
		}
	} else if releaseComputeSlot != nil {
		releaseComputeSlot(false)
	}

	uploadWg.Wait()

	if cancelRequested.Load() || ctx.Err() != nil {
		stMu.Lock()
		now := utcNow()
		for i := range st.Items {
			if st.Items[i].Stage == "uploading" || st.Items[i].Stage == "processing" || st.Items[i].Stage == "exporting" {
				st.Items[i].Stage = "cancelled"
				st.Items[i].Error = "用户手动取消"
				st.Items[i].FinishedAt = now
			}
		}
		recomputeTaskCounts(st)
		stMu.Unlock()
		lockedSetStage("cancelled", 130, "用户手动取消", "", m.OutputDir)
		return errors.New("用户手动取消")
	}
	if err != nil {
		safeLogBoth("[jasna-studio] 错误：" + err.Error())
		stMu.Lock()
		remoteFinal := st.RemotePath
		stMu.Unlock()
		lockedSetStage("failed", rc, err.Error(), remoteFinal, m.OutputDir)
		return err
	}

	stMu.Lock()
	recomputeTaskCounts(st)
	failedCnt := st.FailedItems
	remoteFinal := st.RemotePath
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(stPath, st)
	stMu.Unlock()

	if failedCnt > 0 {
		errSummary := fmt.Sprintf("目录批处理推理已完成，但有 %d 项上传失败，可点击「重试上传」补传", failedCnt)
		lockedSetStage("failed", 1, errSummary, remoteFinal, m.OutputDir)
		safeLogBoth("[jasna-studio] " + errSummary)
		return errors.New(errSummary)
	}

	lockedSetStage("succeeded", 0, "", remoteFinal, m.OutputDir)
	safeLogBoth("[jasna-studio] 目录批处理任务全部完成！输出目录: " + m.OutputDir)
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
			resolvedPat := resolveDirOutputPattern(pattern, outFmt)
			outName := strings.ReplaceAll(resolvedPat, "{original}", stem)
			items = append(items, TaskItemStatus{
				Index:      idx,
				InputPath:  full,
				OutputPath: filepath.Join(outDir, outName),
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
	{
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 30*time.Second)
		populateTaskMediaInfo(probeCtx, st, "")
		probeCancel()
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
	var taskID, markerPath, tsvPath, dirExportsPath, inFile, outFile string
	asyncUpload := false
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
		case "--dir-exports":
			if i+1 < len(args) {
				dirExportsPath = args[i+1]
				i++
			}
		case "--async-upload":
			asyncUpload = true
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

	inFile = expandHomeTilde(inFile)
	outFile = expandHomeTilde(outFile)
	if tsvPath != "" && inFile != "" && outFile != "" {
		_ = os.MkdirAll(filepath.Dir(tsvPath), 0o700)
		if f, err := os.OpenFile(tsvPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "%s\t%s\n", inFile, outFile)
			_ = f.Close()
		}
	}
	if asyncUpload && dirExportsPath == "" && taskID != "" {
		dirExportsPath = filepath.Join(stateBase, taskID, "dir_exports.tsv")
	}
	if dirExportsPath != "" && inFile != "" && outFile != "" {
		_ = os.MkdirAll(filepath.Dir(dirExportsPath), 0o700)
		if f, err := os.OpenFile(dirExportsPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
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

	if asyncUpload || taskID == "" {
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
	normalizeTaskPaths(&m, &st)

	logBoth := func(msg string) {
		fmt.Println(msg)
		appendLog(logPath, msg)
	}

	idx := findDirItem(st.Items, inFile)
	if idx >= 0 && st.Items[idx].Stage == "succeeded" {
		if !(m.AutoUpload && strings.ToLower(strings.TrimSpace(m.UploadMode)) != "none") || m.Mode != "run" || st.Items[idx].RemotePath != "" {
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

	syncStatusUploadFields(&st, &m)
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
