package jasna

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"jasna-studio/internal/config"
)

const stageMarkerPrefix = "=== [COLAB_STAGE:"

var (
	reTqdmBytesPct   = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*%\|[^|\r\n]*\|\s*([0-9.]+\s*[KMGTPE]?i?B?\s*/\s*[0-9.]+\s*[KMGTPE]?i?B?)(?:[^\r\n]*?\[([^\]]+)\])?`)
	rePercentBracket = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*%\|[^|\r\n]*\|(?:\s*(\d+/\d+))?(?:[^\r\n]*?\[([^\]]+)\])?`)
	reGenericPct     = regexp.MustCompile(`\b(\d{1,3}(?:\.\d+)?)\s*%`)
	reFrameRatio     = regexp.MustCompile(`(?i)(?:frame|step|frames)[s:=\s]+(\d+)\s*/\s*(\d+)`)
	reDriveCopy      = regexp.MustCompile(`^\[DRIVE_COPY\]\s*(\d{1,3}(?:\.\d+)?)%\s*\|\s*(.+)$`)
	reWeightPipePct  = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)%\|\s*([^|\r\n]+)$`)
	reRcloneDetailed = regexp.MustCompile(`(?:Transferred:\s*|NOTICE:\s*|\b)(\d+(?:\.\d+)?\s*[KMGTPE]?i?B\s*/\s*\d+(?:\.\d+)?\s*[KMGTPE]?i?B),\s*(\d{1,3})%(?:,\s*([^,\r\n]+))?(?:,\s*ETA\s*([^\r\n]+))?`)
	reRclonePct      = regexp.MustCompile(`Transferred:\s+[^,\r\n]+,\s*(\d{1,3})%(?:,\s*([^,\r\n]+))?(?:,\s*ETA\s*([^\r\n]+))?`)
	reCurlTable      = regexp.MustCompile(`^\s*(\d{1,3})\s+(\S+)\s+(\d{1,3})\s+(\S+)\s+\d+\s+\S+\s+(\S+)\s+\S+\s+(\S+)\s+(\S+)\s+(\S+)\s+(\S+)\s*$`)
	reCurlTime       = regexp.MustCompile(`^(?:--:--:--|\d+:\d{2}:\d{2})$`)
	reWgetPct        = regexp.MustCompile(`(\d{1,3})%\s+(?:\[[^\]]*\]\s+)?(?:[0-9,.]+[KMG]?\s+)?([0-9.]+\s*[KMGTP]?B?/s|[0-9.]+[KMG])\s+(?:eta\s+)?([0-9dhms.]+)`)
	reFFmpegStat        = regexp.MustCompile(`frame=\s*(\d+)\s+fps=\s*([0-9.]+).*?time=\s*([0-9:.]+)(?:.*?speed=\s*([0-9.]+x))?`)
	reExplicitStage     = regexp.MustCompile(`(?i)\b(?:stage|phase|step)\s*[:#]?\s*(\d+)\s*/\s*(\d+)(?:\s*[:-]?\s*(.+))?`)
	reBracketStage      = regexp.MustCompile(`^\s*\[(\d+)\s*/\s*(\d+)\]\s*(.+)$`)
	reLTXStage          = regexp.MustCompile(`(?i)\bLTX(?:\s+(speed[\s-]+test|speed|test|trial))?\s+(\d+)\s*/\s*(\d+)\s+([a-zA-Z0-9_-]+)`)
	reStepRate          = regexp.MustCompile(`(?i)(?:step/s|s/step)`)
	reVersionTag        = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	reVideoExt          = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)
	reEncoderSafe       = regexp.MustCompile(`^[A-Za-z0-9_=.,:-]{0,128}$`)
	reRemoteSafe        = regexp.MustCompile(`^[A-Za-z0-9_-]+:[^\r\n;|&$` + "`" + `]*$`)
	reRenamedSuffix     = regexp.MustCompile(`重命名后缀为\s+(\.[A-Za-z0-9][A-Za-z0-9._-]{0,31})`)
	reOutputPatternSafe = regexp.MustCompile(`^[A-Za-z0-9._\-{}\s]{1,128}$`)
	reMuxWord           = regexp.MustCompile(`\bmux(?:er|ing|ed)?\b`)
	reANSIEscape        = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
)

func lastSubmatch(re *regexp.Regexp, s string) []string {
	matches := re.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	return matches[len(matches)-1]
}

const maxBatchTaskItems = 50

// ModelDisplayName maps Jasna CLI model keys to official Jasna LTX GUI/CLI display labels.
func ModelDisplayName(model string) string {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "ltx-undistilled":
		return "LTX Top Quality (ltx-undistilled)"
	case "ltx-8step":
		return "LTX High Quality (ltx-8step)"
	case "ltx-4step":
		return "LTX Good Quality (ltx-4step)"
	case "ltx":
		return "LTX Standard Quality (ltx)"
	case "ltx-basic":
		return "LTX Basic Quality (ltx-basic)"
	case "basicvsrpp":
		return "BasicVSR++ (basicvsrpp)"
	default:
		if model == "" {
			return "LTX Standard Quality (ltx)"
		}
		return "LTX (" + model + ")"
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func cleanAbsRemotePath(raw, fieldLabel string) (string, error) {
	p := strings.TrimSpace(raw)
	isTilde := p == "~" || strings.HasPrefix(p, "~/")
	if p == "" || (!strings.HasPrefix(p, "/") && !isTilde) || strings.ContainsAny(p, "\r\n\x00") {
		return "", fmt.Errorf("%s必须为以 / 或 ~/ 开头的有效路径", fieldLabel)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%s不能包含 .. 路径段", fieldLabel)
		}
	}
	if isTilde {
		if p == "~" {
			return "~", nil
		}
		cleaned := path.Clean(strings.TrimPrefix(p, "~/"))
		if cleaned == "." {
			return "~", nil
		}
		return "~/" + strings.TrimPrefix(cleaned, "/"), nil
	}
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%s无效", fieldLabel)
	}
	return cleaned, nil
}

func validateOutputPattern(raw string) (string, error) {
	pat := strings.TrimSpace(raw)
	if pat == "" {
		return "", nil
	}
	if strings.ContainsAny(pat, "/\\\r\n\x00") || strings.Contains(pat, "..") || !reOutputPatternSafe.MatchString(pat) {
		return "", errors.New("输出命名模板仅支持字母、数字、._-{} 与空格，且不能包含斜杠或 ..")
	}
	return pat, nil
}

// ValidateSubmitRequest validates all task parameters strictly before remote shell generation.
func ValidateSubmitRequest(req *SubmitTaskRequest) error {
	if req.Mode == "" {
		req.Mode = "run"
	}
	if req.Mode != "run" && req.Mode != "trial" {
		return errors.New("运行模式仅支持 run（正式修复）或 trial（测速试用）")
	}
	if req.InputSource == "url" || strings.TrimSpace(req.VideoURL) != "" {
		if req.PoolTaskID == "" {
			return errors.New("新建视频任务仅支持处理已保存在设备上的视频，请先上传或批量下载到指定目录后再提交修复")
		}
	}
	if req.InputSource == "" {
		switch {
		case len(req.InputPaths) > 0 || len(req.InputItems) > 0:
			req.InputSource = "batch"
		case strings.TrimSpace(req.InputDir) != "":
			req.InputSource = "dir"
		default:
			req.InputSource = "remote"
		}
	}
	switch req.InputSource {
	case "url":
		u := strings.TrimSpace(req.VideoURL)
		if (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || strings.ContainsAny(u, "\r\n\t \x00") {
			return errors.New("视频直链 URL 必须为不含空白的 http:// 或 https:// 链接")
		}
		req.VideoURL = u
	case "rclone":
		rp := strings.TrimSpace(req.InputRclonePath)
		if !reRemoteSafe.MatchString(rp) {
			return errors.New("rclone 源视频路径格式应类似 gdrive:Jasna/raw/video.mp4")
		}
		req.InputRclonePath = rp
	case "shared_path":
		p, err := cleanAbsRemotePath(req.InputPath, "共享源视频路径")
		if err != nil {
			return err
		}
		req.InputPath = p
	case "remote":
		p, err := cleanAbsRemotePath(req.InputPath, "输入视频路径")
		if err != nil {
			return err
		}
		req.InputPath = p
	case "batch":
		if len(req.InputItems) > 0 && len(req.InputPaths) == 0 {
			for i := range req.InputItems {
				it := &req.InputItems[i]
				switch strings.ToLower(strings.TrimSpace(it.Source)) {
				case "url":
					u := strings.TrimSpace(it.URL)
					if (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || strings.ContainsAny(u, "\r\n\t \x00") {
						return fmt.Errorf("第 %d 项视频直链无效", i+1)
					}
					it.URL = u
				case "rclone":
					rp := strings.TrimSpace(it.RclonePath)
					if !reRemoteSafe.MatchString(rp) {
						return fmt.Errorf("第 %d 项 rclone 路径格式无效", i+1)
					}
					it.RclonePath = rp
				case "shared_path", "remote", "":
					p, err := cleanAbsRemotePath(it.Path, "队列输入视频路径")
					if err != nil {
						return err
					}
					it.Path = p
				default:
					return fmt.Errorf("不支持的输入条目类型 %q", it.Source)
				}
			}
			if len(req.InputItems) > maxBatchTaskItems {
				return fmt.Errorf("多视频队列单次最多支持 %d 个视频", maxBatchTaskItems)
			}
			if strings.TrimSpace(req.OutputDir) != "" {
				od, err := cleanAbsRemotePath(req.OutputDir, "批量输出目录")
				if err != nil {
					return err
				}
				req.OutputDir = od
			}
			pat, err := validateOutputPattern(req.OutputPattern)
			if err != nil {
				return err
			}
			req.OutputPattern = pat
			break
		}
		if len(req.InputPaths) == 0 {
			return errors.New("多视频队列至少需要 1 个远端视频路径")
		}
		seen := make(map[string]struct{}, len(req.InputPaths))
		dedup := make([]string, 0, len(req.InputPaths))
		for _, raw := range req.InputPaths {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			cleaned, err := cleanAbsRemotePath(trimmed, "队列输入视频路径")
			if err != nil {
				return err
			}
			if _, dup := seen[cleaned]; dup {
				continue
			}
			seen[cleaned] = struct{}{}
			dedup = append(dedup, cleaned)
		}
		if len(dedup) == 0 {
			return errors.New("多视频队列至少需要 1 个有效视频路径")
		}
		if len(dedup) > maxBatchTaskItems {
			return fmt.Errorf("多视频队列单次最多支持 %d 个视频", maxBatchTaskItems)
		}
		req.InputPaths = dedup
		if strings.TrimSpace(req.OutputDir) != "" {
			od, err := cleanAbsRemotePath(req.OutputDir, "批量输出目录")
			if err != nil {
				return err
			}
			req.OutputDir = od
		}
		pat, err := validateOutputPattern(req.OutputPattern)
		if err != nil {
			return err
		}
		req.OutputPattern = pat
	case "dir":
		rawDir := strings.TrimSpace(req.InputDir)
		if rawDir == "" {
			rawDir = strings.TrimSpace(req.InputPath)
		}
		inDir, err := cleanAbsRemotePath(rawDir, "远端输入目录")
		if err != nil {
			return err
		}
		if inDir == "/" {
			return errors.New("输入目录不能为根目录 /")
		}
		req.InputDir = inDir
		req.InputPath = inDir
		if strings.TrimSpace(req.OutputDir) != "" {
			od, err := cleanAbsRemotePath(req.OutputDir, "批量输出目录")
			if err != nil {
				return err
			}
			if od == inDir {
				return errors.New("输出目录不能与输入目录相同")
			}
			req.OutputDir = od
		}
		pat, err := validateOutputPattern(req.OutputPattern)
		if err != nil {
			return err
		}
		req.OutputPattern = pat
	default:
		return errors.New("无效的输入来源类型，仅支持单视频、多视频队列或目录批处理")
	}

	if req.Mode == "trial" && (req.InputSource == "batch" || req.InputSource == "dir") {
		return errors.New("试用测速模式 (trial) 仅支持单个视频，不支持多视频队列或目录批处理")
	}

	if req.Model == "" {
		req.Model = "ltx-undistilled"
	}
	switch req.Model {
	case "ltx", "ltx-basic", "ltx-4step", "ltx-8step", "ltx-undistilled", "basicvsrpp":
	default:
		return fmt.Errorf("不支持的处理模型 %q", req.Model)
	}
	if req.Mode == "trial" && !strings.HasPrefix(req.Model, "ltx") {
		return errors.New("试用测速模式 (trial) 仅支持 LTX 系列模型")
	}

	if req.Codec != "" && req.Codec != "hevc" && req.Codec != "h264" && req.Codec != "av1" {
		return errors.New("输出编码格式仅支持 hevc、h264 或 av1")
	}
	if req.CQ != 0 {
		maxCQ := 51
		if req.Codec == "av1" {
			maxCQ = 63
		}
		if req.CQ < 1 || req.CQ > maxCQ {
			return fmt.Errorf("CQ 质量值必须在 1 到 %d 之间", maxCQ)
		}
	}
	if req.LTXOverlap != 0 {
		switch req.LTXOverlap {
		case 17, 25, 33, 41, 49:
		default:
			return errors.New("LTX Overlap 仅支持 17、25、33、41、49")
		}
	}
	if req.LTXVAEEncoder != "" {
		switch req.LTXVAEEncoder {
		case "auto", "full", "half", "max":
		default:
			return errors.New("LTX VAE Encoder 仅支持 auto/full/half/max")
		}
	}
	if req.LTXVAEDecoder != "" {
		switch req.LTXVAEDecoder {
		case "auto", "full", "half", "max":
		default:
			return errors.New("LTX VAE Decoder 仅支持 auto/full/half/max")
		}
	}
	if req.Upscale != "" {
		switch req.Upscale {
		case "none", "span", "realplksr", "rtx-super-res":
		default:
			return errors.New("超分算法仅支持 none、span、realplksr 或 rtx-super-res")
		}
	}
	if req.UpscaleHeight != 0 && req.UpscaleHeight != 1080 && req.UpscaleHeight != 1440 && req.UpscaleHeight != 2160 {
		return errors.New("超分目标高度仅支持 1080、1440 或 2160")
	}
	if req.EncoderSettings != nil {
		trimmedEnc := strings.TrimSpace(*req.EncoderSettings)
		if trimmedEnc != "" && !reEncoderSafe.MatchString(trimmedEnc) {
			return errors.New("EncoderSettings 包含非法字符")
		}
		req.EncoderSettings = &trimmedEnc
	}
	if req.OutputPath != "" {
		op := strings.TrimSpace(req.OutputPath)
		lower := strings.ToLower(op)
		isTilde := strings.HasPrefix(op, "~/")
		if (!strings.HasPrefix(op, "/") && !isTilde) || strings.ContainsAny(op, "\r\n\x00") || (!strings.HasSuffix(lower, ".mkv") && !strings.HasSuffix(lower, ".mp4")) {
			return errors.New("输出路径必须是以 / 或 ~/ 开头且扩展名为 .mkv 或 .mp4 的文件")
		}
		req.OutputPath = op
	}
	if req.OutputFormat != "" {
		fmtLow := strings.ToLower(strings.TrimSpace(req.OutputFormat))
		if fmtLow != "mp4" && fmtLow != "mkv" {
			return errors.New("输出文件后缀仅支持 mp4 或 mkv")
		}
		req.OutputFormat = fmtLow
	}
	if req.UploadMode != "" && req.UploadMode != "none" && req.UploadMode != "local_dir" && req.UploadMode != "rclone" && req.UploadMode != "drive_mount" {
		return errors.New("输出方式仅支持 none、local_dir、rclone 或 drive_mount")
	}
	if req.UploadMode == "local_dir" && strings.TrimSpace(req.LocalCopyDir) != "" {
		lcd, err := cleanAbsRemotePath(req.LocalCopyDir, "本地归档拷贝目录")
		if err != nil {
			return err
		}
		req.LocalCopyDir = lcd
	}
	normGPU, err := config.NormalizeGPUIndex(req.GPUIndex)
	if err != nil {
		return err
	}
	req.GPUIndex = normGPU
	if req.UploadSuffix != nil {
		norm, err := config.NormalizeUploadSuffix(*req.UploadSuffix)
		if err != nil {
			return err
		}
		*req.UploadSuffix = norm
	}
	if strings.TrimSpace(req.DriveDest) != "" {
		dest := strings.TrimSpace(req.DriveDest)
		if req.UploadMode == "drive_mount" {
			if !strings.HasPrefix(dest, "/") || strings.ContainsAny(dest, "\r\n\x00") {
				return errors.New("挂载盘目标目录必须是以 / 开头的路径")
			}
		} else if req.UploadMode == "local_dir" {
			if _, err := cleanAbsRemotePath(dest, "本地归档拷贝目录"); err != nil {
				return err
			}
		} else if req.UploadMode != "none" {
			if !reRemoteSafe.MatchString(dest) {
				return errors.New("rclone 远程目录格式应类似 gdrive:Jasna/output")
			}
		}
		req.DriveDest = dest
	}
	return nil
}

// DeriveVideoNames extracts a safe downloaded filename and source stem from either VideoURL or InputPath.
// For example, `ap-514cd2.mp4` yields ("ap-514cd2.mp4", "ap-514cd2").
func DeriveVideoNames(inputSource, videoURL, inputPath string) (downloadFileName string, stem string) {
	rawBase := ""
	if inputSource == "url" {
		if u, err := url.Parse(strings.TrimSpace(videoURL)); err == nil {
			p := strings.TrimSpace(u.Path)
			if p != "" && p != "/" {
				rawBase = path.Base(p)
				if dec, err := url.PathUnescape(rawBase); err == nil && dec != "" {
					rawBase = dec
				}
			}
		}
	} else {
		p := strings.ReplaceAll(strings.TrimSpace(inputPath), "\\", "/")
		if p != "" && p != "/" {
			rawBase = path.Base(p)
		}
	}

	var b strings.Builder
	for _, r := range rawBase {
		if r < 32 || r == '/' || r == '\\' || r == 127 {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimLeft(strings.TrimSpace(b.String()), ".")
	if clean == "" || clean == "." || clean == ".." {
		return "video.mp4", "video"
	}

	dot := strings.LastIndex(clean, ".")
	if dot > 0 && dot < len(clean)-1 && reVideoExt.MatchString(clean[dot+1:]) {
		stem = strings.TrimSpace(clean[:dot])
		if stem == "" {
			stem = "video"
			return "video." + clean[dot+1:], stem
		}
		return clean, stem
	}
	return clean + ".mp4", clean
}

func isLTXModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "ltx")
}

func isProcessingSubStage(stage string) bool {
	switch stage {
	case "scanning", "encoding", "denoising", "upscaling", "exporting":
		return true
	default:
		return false
	}
}

func isProcessingFamilyStage(stage string) bool {
	return stage == "processing" || isProcessingSubStage(stage)
}

func isLTXSpeedTestQualifier(q string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(q)), "test")
}

func isLTXPipelineStepKey(key string) bool {
	switch key {
	case "scanning", "encoding", "denoising", "upscaling", "exporting":
		return true
	default:
		return false
	}
}

func processingProgressRank(stage string, isLTX, isSpeedTest bool) int {
	if isLTX && stage == "processing" {
		return 0
	}
	base := processingStageRank(stage)
	if base == 0 {
		return 0
	}
	if isSpeedTest {
		return base
	}
	return 10 + base
}

func mapLTXPhaseToStage(phase string) string {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case "scan", "scanning", "detect", "detecting":
		return "scanning"
	case "encode", "encoding", "vae", "vae_encode", "vae-encode":
		return "encoding"
	case "denoise", "denoising", "restore", "restoring", "infer", "inference", "sample", "sampling":
		return "denoising"
	case "upscale", "upscaling", "super-res", "super_res":
		return "upscaling"
	case "compose", "composing", "decode", "decoding", "export", "exporting", "mux", "muxing", "finalize", "finalizing":
		return "exporting"
	default:
		return ""
	}
}

func defaultPreparingDetail(stage string) string {
	switch stage {
	case "scanning":
		return "正在扫描视频帧与检测区域..."
	case "encoding":
		return "正在准备 VAE 潜空间编码..."
	case "denoising":
		return "正在加载 LTX 推理模型..."
	case "upscaling":
		return "正在准备超分增强..."
	case "exporting":
		return "正在准备合成导出..."
	default:
		return "正在准备处理..."
	}
}

func extractStageSlice(stage, rawText string) string {
	switch stage {
	case "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading",
		"deploy_runtime", "deploy_rclone", "deploy_weights":
	default:
		return rawText
	}
	marker := stageMarkerPrefix + stage + "] ==="
	idx := strings.LastIndex(rawText, marker)
	if idx < 0 && isProcessingSubStage(stage) {
		marker = stageMarkerPrefix + "processing] ==="
		idx = strings.LastIndex(rawText, marker)
	}
	if idx < 0 {
		return rawText
	}
	rest := rawText[idx+len(marker):]
	if nextIdx := strings.Index(rest, stageMarkerPrefix); nextIdx >= 0 {
		rest = rest[:nextIdx]
	}
	return rest
}

func splitCleanedLines(rawText string) []string {
	cleaned := reANSIEscape.ReplaceAllString(rawText, "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	rawLines := strings.Split(cleaned, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, rl := range rawLines {
		if strings.Contains(rl, "\r") {
			for _, seg := range strings.Split(rl, "\r") {
				seg = strings.TrimSpace(seg)
				if seg != "" {
					lines = append(lines, seg)
				}
			}
			continue
		}
		rl = strings.TrimSpace(rl)
		if rl != "" {
			lines = append(lines, rl)
		}
	}
	return lines
}

// LogTailAll requests all available log lines (capped by logAllMaxBytes).
const (
	LogTailAll     = -1
	logAllMaxBytes = 4 * 1024 * 1024
)

// NormalizeLogTailLines validates a tail-line count while preserving LogTailAll (-1).
func NormalizeLogTailLines(tailLines int) int {
	if tailLines == LogTailAll {
		return LogTailAll
	}
	if tailLines <= 0 || tailLines > 2000 {
		return 200
	}
	return tailLines
}

// ClampTailLogText normalizes `\r` carriage-return bursts and ANSI sequences into readable lines
// and retains only the trailing maxLines lines (default 200, max 2000, or LogTailAll for all lines) within a safe byte budget.
func ClampTailLogText(raw string, maxLines int) string {
	maxLines = NormalizeLogTailLines(maxLines)
	var maxBytes int
	var preTrimLimit int
	if maxLines == LogTailAll {
		maxBytes = logAllMaxBytes
		preTrimLimit = maxBytes * 4
	} else {
		maxBytes = maxLines * 512
		if maxBytes < 128*1024 {
			maxBytes = 128 * 1024
		} else if maxBytes > 1024*1024 {
			maxBytes = 1024 * 1024
		}
		preTrimLimit = maxBytes * 2
	}

	cleaned := reANSIEscape.ReplaceAllString(raw, "")
	if len(cleaned) > preTrimLimit {
		cleaned = cleaned[len(cleaned)-preTrimLimit:]
		if idx := strings.IndexAny(cleaned, "\n\r"); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
	}
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")

	rawLines := strings.Split(cleaned, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, ln := range rawLines {
		trimmed := strings.TrimRight(ln, " \t")
		if trimmed == "" {
			continue
		}
		lines = append(lines, trimmed)
	}
	if maxLines != LogTailAll && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxBytes {
		out = out[len(out)-maxBytes:]
		if idx := strings.IndexByte(out, '\n'); idx >= 0 {
			out = out[idx+1:]
		}
	}
	return out
}

func processingStageRank(stage string) int {
	switch stage {
	case "scanning":
		return 1
	case "encoding":
		return 2
	case "denoising", "processing":
		return 3
	case "upscaling":
		return 4
	case "exporting":
		return 5
	default:
		return 0
	}
}

func hasRunBoundaryBetween(segment string) bool {
	return strings.Contains(segment, "用户手动取消") ||
		strings.Contains(segment, "执行失败") ||
		strings.Contains(segment, "断点续传") ||
		strings.Contains(segment, "恢复编码") ||
		strings.Contains(segment, "正式处理成功") ||
		strings.Contains(segment, "试用结束") ||
		strings.Contains(segment, "[jasna-studio] 错误：") ||
		strings.Contains(segment, stageMarkerPrefix+"uploading] ===") ||
		strings.Contains(segment, stageMarkerPrefix+"downloading] ===")
}

func parseBestProcessingPipelineSlice(stage, mode, model, upscale, rawText string) (string, float64, string) {
	effStage, pct, detail, _ := parseBestProcessingPipelineSliceWithMeta(stage, mode, model, upscale, rawText)
	return effStage, pct, detail
}

func parseBestProcessingPipelineSliceWithMeta(stage, mode, model, upscale, rawText string) (string, float64, string, bool) {
	marker := stageMarkerPrefix + stage + "] ==="
	lastIdx := strings.LastIndex(rawText, marker)
	if lastIdx < 0 && isProcessingSubStage(stage) {
		marker = stageMarkerPrefix + "processing] ==="
		lastIdx = strings.LastIndex(rawText, marker)
	}
	primarySlice := extractStageSlice(stage, rawText)
	effStage, pct, detail, isSpeedTest := parseProcessingPipelineProgressWithMeta(mode, model, upscale, primarySlice)

	if lastIdx <= 0 {
		return effStage, pct, detail, isSpeedTest
	}
	// If tmux pane echoed an earlier stage banner after task.log tailBytes without any intervening terminal/resume boundary,
	// evaluate the preceding processing slice from the same active run and keep the farther progress.
	prevIdx := strings.LastIndex(rawText[:lastIdx], marker)
	if prevIdx < 0 {
		return effStage, pct, detail, isSpeedTest
	}
	between := rawText[prevIdx+len(marker) : lastIdx]
	if hasRunBoundaryBetween(between) {
		return effStage, pct, detail, isSpeedTest
	}
	prevStage, prevPct, prevDetail, prevSpeedTest := parseProcessingPipelineProgressWithMeta(mode, model, upscale, between)
	isLTX := isLTXModel(model) || reLTXStage.MatchString(rawText)
	prevRank := processingProgressRank(prevStage, isLTX, prevSpeedTest)
	effRank := processingProgressRank(effStage, isLTX, isSpeedTest)
	if prevRank > effRank || (prevRank == effRank && prevPct > pct) {
		return prevStage, prevPct, prevDetail, prevSpeedTest
	}
	return effStage, pct, detail, isSpeedTest
}

// ParseProgressFromLog extracts percentage progress, human-readable details, and [y/N] confirmation prompts
// from raw Jasna, curl, wget, ffmpeg, tqdm, [DRIVE_COPY], or rclone log lines (isolated per stage).
func ParseProgressFromLog(stage, rawText string) (progress float64, detail string, needsConfirm bool, confirmPrompt string) {
	return ParseTaskProgressFromLog(stage, "run", "none", rawText)
}

// ParseTaskProgressFromLog extracts stage-aware task progress, using mode and upscale settings
// to compute smooth monotonic progress across multi-phase `processing` sub-stages.
func ParseTaskProgressFromLog(stage, mode, upscale, rawText string) (progress float64, detail string, needsConfirm bool, confirmPrompt string) {
	_, progress, detail, needsConfirm, confirmPrompt = ParseTaskStageAndProgressFromLog(stage, mode, upscale, rawText)
	return progress, detail, needsConfirm, confirmPrompt
}

// ParseTaskStageAndProgressFromLog extracts both the effective pipeline stage and stage-aware progress details.
func ParseTaskStageAndProgressFromLog(stage, mode, upscale, rawText string) (effectiveStage string, progress float64, detail string, needsConfirm bool, confirmPrompt string) {
	return ParseTaskStageAndProgressForModel(stage, mode, "", upscale, rawText)
}

// ParseTaskStageAndProgressForModel extracts both the effective pipeline stage (e.g. LTX 4-phase
// scanning/encoding/denoising/exporting or non-LTX processing/exporting) and stage-aware progress details.
func ParseTaskStageAndProgressForModel(stage, mode, model, upscale, rawText string) (effectiveStage string, progress float64, detail string, needsConfirm bool, confirmPrompt string) {
	if stage == "waiting" {
		return "waiting", 0, "等待排队中（前序任务结束后自动开始，或手动并行执行）", false, ""
	}
	if stage == "retrying" {
		return "retrying", 0, "", false, ""
	}
	if stage == "succeeded" {
		return "succeeded", 100, "全部阶段已完成", false, ""
	}

	allLines := splitCleanedLines(rawText)
	startIdx := 0
	if len(allLines) > 6 {
		startIdx = len(allLines) - 6
	}
	for i := len(allLines) - 1; i >= startIdx; i-- {
		low := strings.ToLower(allLines[i])
		if strings.Contains(low, "[y/n]") ||
			strings.Contains(low, "[n/y]") ||
			strings.Contains(low, "(y/n)") ||
			strings.Contains(low, "download model") ||
			strings.Contains(low, "proceed?") ||
			strings.Contains(low, "请输入 jasna 在线激活码") {
			needsConfirm = true
			confirmPrompt = allLines[i]
			break
		}
	}

	if isProcessingFamilyStage(stage) {
		effStage, p, d := parseBestProcessingPipelineSlice(stage, mode, model, upscale, rawText)
		if stage == "processing" {
			return effStage, p, d, needsConfirm, confirmPrompt
		}
		if isProcessingSubStage(stage) {
			if effStage != "" && effStage != "processing" {
				return effStage, p, d, needsConfirm, confirmPrompt
			}
			return stage, 0, defaultPreparingDetail(stage), needsConfirm, confirmPrompt
		}
		return stage, p, d, needsConfirm, confirmPrompt
	}

	stageSlice := extractStageSlice(stage, rawText)
	lines := splitCleanedLines(stageSlice)

	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if m := reDriveCopy.FindStringSubmatch(line); len(m) == 3 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				return stage, clampPct(v), strings.TrimSpace(m[2]), needsConfirm, confirmPrompt
			}
		}
		if m := reWeightPipePct.FindStringSubmatch(line); len(m) == 3 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				return stage, clampPct(v), strings.TrimSpace(m[2]), needsConfirm, confirmPrompt
			}
		}
		if m := lastSubmatch(reRcloneDetailed, line); len(m) >= 3 {
			if v, err := strconv.ParseFloat(m[2], 64); err == nil {
				progress = clampPct(v)
			}
			prefixVerb := "已上传 "
			if stage == "downloading" {
				prefixVerb = "已拉取 "
			}
			parts := []string{prefixVerb + strings.TrimSpace(m[1])}
			if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
				parts = append(parts, "速度 "+strings.TrimSpace(m[3]))
			}
			if len(m) >= 5 && strings.TrimSpace(m[4]) != "" {
				parts = append(parts, "ETA "+strings.TrimSpace(m[4]))
			}
			return stage, progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := lastSubmatch(reRclonePct, line); len(m) >= 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				progress = clampPct(v)
			}
			var parts []string
			if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
				parts = append(parts, "速度 "+strings.TrimSpace(m[2]))
			}
			if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
				parts = append(parts, "ETA "+strings.TrimSpace(m[3]))
			}
			return stage, progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := reCurlTable.FindStringSubmatch(line); len(m) == 10 && reCurlTime.MatchString(m[7]) {
			total := m[2]
			received := m[4]
			speed := m[9]
			if speed == "0" {
				speed = m[5]
			}
			eta := m[8]
			if total != "0" {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil {
					progress = clampPct(v)
				}
				parts := []string{"已下载 " + received + " / " + total, "速度 " + speed + "/s"}
				if eta != "--:--:--" && eta != "0" {
					parts = append(parts, "剩余 "+eta)
				}
				return stage, progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
			}
			if received != "0" {
				return stage, 0, "已下载 " + received + " | 速度 " + speed + "/s", needsConfirm, confirmPrompt
			}
		}
		if m := lastSubmatch(reTqdmBytesPct, line); len(m) >= 3 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				progress = clampPct(v)
			}
			var parts []string
			if strings.TrimSpace(m[2]) != "" {
				parts = append(parts, strings.TrimSpace(m[2]))
			}
			if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
				parts = append(parts, strings.TrimSpace(m[3]))
			}
			return stage, progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := lastSubmatch(rePercentBracket, line); len(m) >= 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				progress = clampPct(v)
			}
			var parts []string
			if len(m) >= 3 && m[2] != "" {
				parts = append(parts, "进度 "+m[2])
			}
			if len(m) >= 4 && m[3] != "" {
				parts = append(parts, m[3])
			}
			return stage, progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := lastSubmatch(reWgetPct, line); len(m) == 4 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				progress = clampPct(v)
			}
			spd := strings.TrimSpace(m[2])
			eta := strings.TrimSpace(m[3])
			return stage, progress, fmt.Sprintf("下载 %s%% | 速度 %s | 剩余 %s", m[1], spd, eta), needsConfirm, confirmPrompt
		}
		if m := lastSubmatch(reFrameRatio, line); len(m) == 3 {
			cur, err1 := strconv.ParseFloat(m[1], 64)
			tot, err2 := strconv.ParseFloat(m[2], 64)
			if err1 == nil && err2 == nil && tot > 0 {
				progress = clampPct((cur / tot) * 100)
				detail = fmt.Sprintf("帧 %s/%s", m[1], m[2])
				return stage, progress, detail, needsConfirm, confirmPrompt
			}
		}
		if m := lastSubmatch(reFFmpegStat, line); len(m) >= 4 {
			parts := []string{"编码中 frame " + m[1], m[2] + " fps", m[3]}
			if len(m) >= 5 && strings.TrimSpace(m[4]) != "" {
				parts = append(parts, strings.TrimSpace(m[4]))
			}
			return stage, 0, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := lastSubmatch(reGenericPct, line); len(m) == 2 {
			if !strings.Contains(line, "% Total") && !strings.Contains(line, "% Received") {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && v <= 100 {
					progress = clampPct(v)
					detail = truncateRunes(line, 90)
					return stage, progress, detail, needsConfirm, confirmPrompt
				}
			}
		}
	}

	switch stage {
	case "downloading":
		if strings.Contains(stageSlice, "校验视频流") {
			return stage, 99, "下载完成，正在校验视频流...", needsConfirm, confirmPrompt
		}
		return stage, 0, "正在连接下载源...", needsConfirm, confirmPrompt
	case "activating":
		return stage, 10, "正在校验在线激活状态...", needsConfirm, confirmPrompt
	case "uploading":
		if strings.Contains(stageSlice, "MD5") || strings.Contains(stageSlice, "SHA256") {
			return stage, 99, "传输完成，正在校验文件哈希...", needsConfirm, confirmPrompt
		}
		if m := reRenamedSuffix.FindStringSubmatch(stageSlice); len(m) == 2 {
			return stage, 2, fmt.Sprintf("已重命名为 %s，正在连接远程存储...", m[1]), needsConfirm, confirmPrompt
		}
		return stage, 0, "正在准备上传影片...", needsConfirm, confirmPrompt
	}
	return stage, 0, "", needsConfirm, confirmPrompt
}

type subStageWeight struct {
	key   string
	label string
	start float64
	end   float64
}

func processingWeights(mode, upscale string) []subStageWeight {
	if strings.EqualFold(strings.TrimSpace(mode), "trial") {
		return []subStageWeight{
			{key: "detect", label: "检测扫描", start: 0, end: 20},
			{key: "restore", label: "试用推理", start: 20, end: 99},
		}
	}
	up := strings.ToLower(strings.TrimSpace(upscale))
	if up != "" && up != "none" {
		return []subStageWeight{
			{key: "detect", label: "检测扫描", start: 0, end: 10},
			{key: "restore", label: "AI 推理修复", start: 10, end: 70},
			{key: "upscale", label: "超分增强", start: 70, end: 99},
		}
	}
	return []subStageWeight{
		{key: "detect", label: "检测扫描", start: 0, end: 15},
		{key: "restore", label: "AI 推理修复", start: 15, end: 99},
	}
}

func isNoiseConfigLine(low string) bool {
	return strings.HasPrefix(low, "[jasna-studio]") ||
		strings.HasPrefix(low, "[colab-web]") ||
		strings.HasPrefix(low, "[jasna-batch]") ||
		strings.HasPrefix(low, "args:") ||
		strings.Contains(low, "开始处理:") ||
		strings.Contains(low, "开始正式处理") ||
		strings.Contains(low, "开始试用测速") ||
		strings.Contains(low, "--restoration-model") ||
		strings.Contains(low, "--post-export-video-command") ||
		strings.Contains(low, "--vae-encoder") ||
		strings.Contains(low, "--vae-decoder") ||
		strings.Contains(low, "--encoder-settings")
}

func isExportKeyword(low string) bool {
	if isNoiseConfigLine(low) ||
		strings.Contains(low, "vae_encoder") ||
		strings.Contains(low, "vae_decoder") ||
		strings.Contains(low, "latent") ||
		strings.Contains(low, "post-export") ||
		strings.Contains(low, "export.ok") ||
		strings.Contains(low, "encoder_settings") ||
		strings.Contains(low, "nvenc") ||
		strings.Contains(low, "--codec") {
		return false
	}
	if m := reLTXStage.FindStringSubmatch(low); len(m) == 5 {
		return mapLTXPhaseToStage(m[4]) == "exporting"
	}
	return strings.Contains(low, "exporting") ||
		strings.Contains(low, "export video") ||
		strings.Contains(low, "muxing") ||
		reMuxWord.MatchString(low) ||
		strings.Contains(low, "encoding video") ||
		strings.Contains(low, "writing output") ||
		strings.Contains(low, "finalizing") ||
		strings.Contains(low, "composing") ||
		strings.Contains(low, "编码导出") ||
		strings.Contains(low, "合成导出") ||
		strings.Contains(low, "导出视频")
}

func detectSubStageKey(line string, hasUpscale bool) string {
	low := strings.ToLower(line)
	if isNoiseConfigLine(low) {
		return ""
	}
	if m := reLTXStage.FindStringSubmatch(low); len(m) == 5 {
		switch mapLTXPhaseToStage(m[4]) {
		case "scanning":
			return "detect"
		case "encoding":
			return "encode"
		case "denoising":
			return "restore"
		case "upscaling":
			return "upscale"
		case "exporting":
			return "export"
		}
	}
	switch {
	case isExportKeyword(low):
		return "export"
	case hasUpscale && (strings.Contains(low, "upscal") || strings.Contains(low, "super-res") || strings.Contains(low, "realplksr") || strings.Contains(low, "超分")):
		return "upscale"
	case strings.Contains(low, "restor") ||
		strings.Contains(low, "inpaint") ||
		strings.Contains(low, "basicvsr") ||
		strings.Contains(low, "ltx inference") ||
		strings.Contains(low, "inference worker") ||
		reStepRate.MatchString(low) ||
		strings.Contains(low, "推理") ||
		(strings.Contains(low, "修复") && !strings.Contains(low, "开始正式处理") && !strings.Contains(low, "不代表真实修复")):
		return "restore"
	case strings.Contains(low, "detect") ||
		strings.Contains(low, "scanning") ||
		strings.Contains(low, "rf-detr") ||
		strings.Contains(low, "检测") ||
		strings.Contains(low, "扫描"):
		return "detect"
	default:
		return ""
	}
}

func extractProcessingLineProgress(line string) (pct float64, totalItems string, info string, isFFmpeg bool, ok bool) {
	if m := lastSubmatch(rePercentBracket, line); len(m) >= 2 {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, "", "", false, false
		}
		finalPct := clampPct(v)
		var parts []string
		if len(m) >= 3 && m[2] != "" {
			if idx := strings.Index(m[2], "/"); idx > 0 {
				totalItems = m[2][idx+1:]
				cur, errCur := strconv.ParseFloat(m[2][:idx], 64)
				tot, errTot := strconv.ParseFloat(totalItems, 64)
				if errCur == nil && errTot == nil && tot > 0 && cur > 0 {
					ratioPct := clampPct((cur / tot) * 100)
					if ratioPct < 0.1 {
						ratioPct = 0.1
					}
					if v == 0 || (ratioPct >= v && ratioPct-v < 1.0) {
						finalPct = ratioPct
					}
				}
			}
			parts = append(parts, "进度 "+m[2])
		}
		if len(m) >= 4 && m[3] != "" {
			parts = append(parts, m[3])
		}
		return finalPct, totalItems, strings.Join(parts, " | "), false, true
	}
	if m := lastSubmatch(reFrameRatio, line); len(m) == 3 {
		cur, err1 := strconv.ParseFloat(m[1], 64)
		tot, err2 := strconv.ParseFloat(m[2], 64)
		if err1 == nil && err2 == nil && tot > 0 {
			return clampPct((cur / tot) * 100), m[2], fmt.Sprintf("帧 %s/%s", m[1], m[2]), false, true
		}
	}
	if m := lastSubmatch(reFFmpegStat, line); len(m) >= 4 {
		parts := []string{"frame " + m[1], m[2] + " fps", m[3]}
		if len(m) >= 5 && strings.TrimSpace(m[4]) != "" {
			parts = append(parts, strings.TrimSpace(m[4]))
		}
		return 0, "", strings.Join(parts, " | "), true, true
	}
	if m := lastSubmatch(reGenericPct, line); len(m) == 2 {
		if !strings.Contains(line, "% Total") && !strings.Contains(line, "% Received") {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v <= 100 {
				return clampPct(v), "", "", false, true
			}
		}
	}
	return 0, "", "", false, false
}

func formatSubPctLabel(v float64) string {
	c := clampPct(v)
	if c == float64(int(c)) {
		return fmt.Sprintf("%d%%", int(c))
	}
	return fmt.Sprintf("%.1f%%", c)
}

func parseProcessingPipelineProgress(mode, model, upscale, stageSlice string) (string, float64, string) {
	effStage, pct, detail, _ := parseProcessingPipelineProgressWithMeta(mode, model, upscale, stageSlice)
	return effStage, pct, detail
}

func parseProcessingPipelineProgressWithMeta(mode, model, upscale, stageSlice string) (string, float64, string, bool) {
	if isLTXModel(model) || reLTXStage.MatchString(stageSlice) {
		return parseLTXPipelineProgressWithMeta(mode, upscale, stageSlice)
	}
	isExporting, p, d := parseGenericProcessingProgress(mode, upscale, stageSlice)
	if isExporting {
		return "exporting", p, d, false
	}
	return "processing", p, d, false
}

func parseLTXPipelineProgress(mode, upscale, stageSlice string) (string, float64, string) {
	effStage, pct, detail, _ := parseLTXPipelineProgressWithMeta(mode, upscale, stageSlice)
	return effStage, pct, detail
}

func parseLTXPipelineProgressWithMeta(mode, upscale, stageSlice string) (string, float64, string, bool) {
	hasUpscale := strings.TrimSpace(upscale) != "" && !strings.EqualFold(strings.TrimSpace(upscale), "none")
	lines := splitCleanedLines(stageSlice)

	activeStage := ""
	activeSpeedTest := false
	hasBar := false
	isFFmpeg := false
	curPct := 0.0
	curInfo := ""
	atEnd := false

	setStage := func(st string, speedTest bool) {
		if st == "" || (st == activeStage && speedTest == activeSpeedTest) {
			return
		}
		activeStage = st
		activeSpeedTest = speedTest
		hasBar = false
		isFFmpeg = false
		curPct = 0
		curInfo = ""
		atEnd = false
	}

	for _, line := range lines {
		low := strings.ToLower(line)
		if strings.Contains(low, "[jasna-batch]") && strings.Contains(low, "视频导出完成") {
			activeStage = "scanning"
			activeSpeedTest = false
			hasBar = false
			isFFmpeg = false
			curPct = 0
			curInfo = "上一部视频已导出，准备处理下一部..."
			atEnd = false
			continue
		}
		if isNoiseConfigLine(low) {
			continue
		}

		if m := lastSubmatch(reLTXStage, line); len(m) == 5 {
			if mapped := mapLTXPhaseToStage(m[4]); mapped != "" {
				isTest := isLTXSpeedTestQualifier(m[1])
				setStage(mapped, isTest)
				if pct, _, info, isFF, ok := extractProcessingLineProgress(line); ok {
					hasBar = true
					isFFmpeg = isFF
					curPct = pct
					curInfo = info
					atEnd = !isFF && pct >= 99.5
				}
				continue
			}
		}

		if pct, _, info, isFF, ok := extractProcessingLineProgress(line); ok {
			if isFF {
				setStage("exporting", activeSpeedTest)
				hasBar = true
				isFFmpeg = true
				curPct = 0
				curInfo = info
				atEnd = false
				continue
			}

			if reStepRate.MatchString(line) {
				setStage("denoising", activeSpeedTest)
			} else {
				prefix := low
				if idx := strings.Index(prefix, "%"); idx >= 0 {
					prefix = prefix[:idx]
				}
				switch {
				case isExportKeyword(prefix) || strings.Contains(prefix, "compose"):
					setStage("exporting", activeSpeedTest)
				case (hasUpscale || strings.Contains(prefix, "upscal")) &&
					(strings.Contains(prefix, "upscal") || strings.Contains(prefix, "super-res") || strings.Contains(prefix, "超分")):
					setStage("upscaling", activeSpeedTest)
				case strings.Contains(prefix, "vae") && strings.Contains(prefix, "encod"):
					setStage("encoding", activeSpeedTest)
				case strings.Contains(prefix, "denois") || strings.Contains(prefix, "restor") || strings.Contains(prefix, "inpaint"):
					setStage("denoising", activeSpeedTest)
				case strings.Contains(prefix, "detect") || strings.Contains(prefix, "scan"):
					setStage("scanning", activeSpeedTest)
				case activeStage == "":
					setStage("scanning", activeSpeedTest)
				}
			}

			hasBar = true
			isFFmpeg = false
			curPct = pct
			curInfo = info
			atEnd = pct >= 99.5
			continue
		}

		if isExportKeyword(low) {
			setStage("exporting", activeSpeedTest)
		} else if hasUpscale && (strings.Contains(low, "upscaling") || strings.Contains(low, "超分")) {
			setStage("upscaling", activeSpeedTest)
		}
	}

	if activeStage == "" {
		return "processing", 0, "正在加载模型与初始化推理...", false
	}
	if !hasBar {
		if curInfo != "" {
			return activeStage, 0, curInfo, activeSpeedTest
		}
		return activeStage, 0, defaultPreparingDetail(activeStage), activeSpeedTest
	}
	if isFFmpeg {
		return "exporting", 0, curInfo, activeSpeedTest
	}
	if atEnd {
		if activeSpeedTest {
			switch activeStage {
			case "scanning":
				return "scanning", 99, "测速检测扫描已完成，准备进入 VAE 编码...", true
			case "encoding":
				return "encoding", 99, "测速 VAE 编码已完成，准备进入 AI 修复...", true
			case "denoising":
				return "denoising", 99, "测速 AI 修复已完成，准备进入合成...", true
			case "upscaling":
				return "upscaling", 99, "测速超分增强已完成，准备进入合成...", true
			case "exporting":
				return "exporting", 99, "测速合成已完成，准备进入正式检测扫描...", true
			}
		} else {
			switch activeStage {
			case "scanning":
				return "scanning", 99, "检测扫描已完成，准备进入 VAE 编码...", false
			case "encoding":
				return "encoding", 99, "VAE 编码已完成，准备进入 AI 修复...", false
			case "denoising":
				return "denoising", 99, "AI 修复已完成，准备进入合成导出...", false
			case "upscaling":
				return "upscaling", 99, "超分增强已完成，准备进入合成导出...", false
			case "exporting":
				return "exporting", 99, "合成导出已完成，正在封装输出...", false
			}
		}
	}
	if curInfo != "" {
		return activeStage, clampProcessingPct(curPct), curInfo, activeSpeedTest
	}
	return activeStage, clampProcessingPct(curPct), "正在处理...", activeSpeedTest
}

func parseGenericProcessingProgress(mode, upscale, stageSlice string) (bool, float64, string) {
	allowExport := !strings.EqualFold(strings.TrimSpace(mode), "trial")
	weights := processingWeights(mode, upscale)
	hasUpscale := len(weights) == 3
	lines := splitCleanedLines(stageSlice)

	explicitIdx, explicitTotal := 0, 0
	explicitName := ""
	semanticSlot := -1
	barIdx := 0
	hasBar := false
	subPeakPct := 0.0
	curSubPct := 0.0
	curTotal := ""
	lastInfo := ""
	inTransition := false

	inExport := false
	exportHasBar := false
	exportHasFFmpeg := false
	exportPct := 0.0
	exportPeakPct := 0.0
	exportInfo := ""
	exportTransition := false

	enterExport := func() {
		if !inExport {
			inExport = true
			exportHasBar = false
			exportHasFFmpeg = false
			exportPct = 0
			exportPeakPct = 0
			exportInfo = ""
			exportTransition = false
		}
	}

	slotForKey := func(k string) int {
		for i, w := range weights {
			if w.key == k {
				return i
			}
		}
		return -1
	}

	for _, line := range lines {
		low := strings.ToLower(line)
		if strings.Contains(low, "[jasna-batch]") && strings.Contains(low, "视频导出完成") {
			inExport = false
			explicitIdx, explicitTotal = 0, 0
			explicitName = ""
			semanticSlot = -1
			barIdx = 0
			hasBar = false
			subPeakPct = 0
			curSubPct = 0
			curTotal = ""
			lastInfo = ""
			inTransition = false
			continue
		}
		if isNoiseConfigLine(low) {
			continue
		}

		// 1. Check explicit N/M marker.
		if m := reExplicitStage.FindStringSubmatch(line); len(m) >= 3 {
			idx, err1 := strconv.Atoi(m[1])
			tot, err2 := strconv.Atoi(m[2])
			if err1 == nil && err2 == nil && idx >= 1 && tot >= idx && tot <= 10 {
				hint := ""
				if len(m) >= 4 {
					hint = strings.TrimSpace(m[3])
				}
				if allowExport && (isExportKeyword(strings.ToLower(hint)) || isExportKeyword(low)) {
					enterExport()
				} else {
					inExport = false
					if idx != explicitIdx || tot != explicitTotal {
						explicitIdx = idx
						explicitTotal = tot
						curSubPct = 0
						subPeakPct = 0
						lastInfo = ""
						inTransition = false
					}
					if hint != "" {
						explicitName = hint
					}
				}
			}
		} else if m := reBracketStage.FindStringSubmatch(line); len(m) == 4 {
			idx, err1 := strconv.Atoi(m[1])
			tot, err2 := strconv.Atoi(m[2])
			hint := strings.TrimSpace(m[3])
			if err1 == nil && err2 == nil && idx >= 1 && tot >= idx && tot <= 10 && detectSubStageKey(hint, hasUpscale) != "" {
				if allowExport && isExportKeyword(strings.ToLower(hint)) {
					enterExport()
				} else {
					inExport = false
					if idx != explicitIdx || tot != explicitTotal {
						explicitIdx = idx
						explicitTotal = tot
						curSubPct = 0
						subPeakPct = 0
						lastInfo = ""
						inTransition = false
					}
					explicitName = hint
				}
			}
		}

		// 2. Check semantic sub-stage name.
		if semKey := detectSubStageKey(line, hasUpscale); semKey != "" {
			if semKey == "export" {
				if allowExport {
					enterExport()
				}
			} else if sIdx := slotForKey(semKey); sIdx > semanticSlot {
				semanticSlot = sIdx
			}
		}

		// 3. Extract progress bar or ffmpeg stats from this line.
		pct, totItems, info, isFFmpeg, ok := extractProcessingLineProgress(line)
		if !ok {
			continue
		}
		isStepProgress := reStepRate.MatchString(line)
		if isStepProgress {
			inExport = false
			if rIdx := slotForKey("restore"); rIdx >= 0 {
				semanticSlot = rIdx
				if barIdx > rIdx {
					barIdx = rIdx
				}
			}
		}
		if isFFmpeg {
			if allowExport {
				enterExport()
				exportHasFFmpeg = true
				exportInfo = info
				exportTransition = false
			} else {
				lastInfo = info
			}
			continue
		}

		if inExport {
			exportHasBar = true
			exportPct = pct
			if pct > exportPeakPct {
				exportPeakPct = pct
			}
			exportHasFFmpeg = false
			exportInfo = info
			exportTransition = pct >= 99.5
			continue
		}

		if !hasBar {
			hasBar = true
			barIdx = 0
			if semanticSlot > barIdx {
				barIdx = semanticSlot
			}
			curSubPct = pct
			subPeakPct = pct
			curTotal = totItems
			lastInfo = info
			inTransition = pct >= 99.5
			continue
		}

		totalChanged := curTotal != "" && totItems != "" && curTotal != totItems
		semanticAhead := semanticSlot > barIdx

		if (subPeakPct >= 99.5 && (pct < 90 || totalChanged || semanticAhead)) || (semanticAhead && pct < curSubPct) {
			barIdx++
			if semanticSlot > barIdx {
				barIdx = semanticSlot
			}
			if barIdx >= len(weights) {
				barIdx = len(weights) - 1
			}
			curSubPct = pct
			subPeakPct = pct
			curTotal = totItems
			lastInfo = info
			inTransition = pct >= 99.5
		} else {
			curSubPct = pct
			if pct > subPeakPct {
				subPeakPct = pct
			}
			if totItems != "" {
				curTotal = totItems
			}
			lastInfo = info
			inTransition = pct >= 99.5
		}
	}

	if inExport {
		if !exportHasBar && !exportHasFFmpeg {
			return true, 0, "正在准备编码导出..."
		}
		if exportHasFFmpeg && !exportHasBar {
			return true, 0, exportInfo
		}
		if exportTransition {
			return true, 99, "编码导出已完成，正在封装输出..."
		}
		overall := clampProcessingPct(exportPct)
		if exportInfo != "" {
			return true, overall, exportInfo
		}
		return true, overall, "正在编码导出视频..."
	}

	if explicitTotal > 0 && explicitIdx >= 1 {
		totalStages := explicitTotal
		idx := explicitIdx
		if idx > totalStages {
			idx = totalStages
		}
		segStart := float64(idx-1) * 99.0 / float64(totalStages)
		segEnd := float64(idx) * 99.0 / float64(totalStages)
		if totalStages == len(weights) {
			segStart = weights[idx-1].start
			segEnd = weights[idx-1].end
		}
		label := explicitName
		if sem := detectSubStageKey(explicitName, hasUpscale); sem != "" {
			if sIdx := slotForKey(sem); sIdx >= 0 {
				label = weights[sIdx].label
			}
		}
		if label == "" {
			if idx-1 < len(weights) {
				label = weights[idx-1].label
			} else {
				label = fmt.Sprintf("阶段 %d", idx)
			}
		}
		if idx < totalStages && inTransition {
			overall := clampProcessingPct(segEnd)
			return false, overall, fmt.Sprintf("子阶段 %d/%d %s已完成，准备进入下一阶段...", idx, totalStages, label)
		}
		overall := clampProcessingPct(segStart + (curSubPct/100.0)*(segEnd-segStart))
		detail := fmt.Sprintf("子阶段 %d/%d %s (%s)", idx, totalStages, label, formatSubPctLabel(curSubPct))
		if lastInfo != "" {
			detail += " | " + lastInfo
		}
		return false, overall, detail
	}

	if !hasBar {
		if semanticSlot > 0 && semanticSlot < len(weights) {
			w := weights[semanticSlot]
			return false, clampProcessingPct(w.start), fmt.Sprintf("子阶段 %d/%d %s | 正在准备...", semanticSlot+1, len(weights), w.label)
		}
		return false, 0, "正在加载模型与初始化推理..."
	}

	curSlot := barIdx
	if semanticSlot > curSlot {
		curSlot = semanticSlot
	}
	if curSlot >= len(weights) {
		curSlot = len(weights) - 1
	}
	w := weights[curSlot]
	totalStages := len(weights)

	// If previous bar reached 100% and a later semantic sub-stage has started without a bar yet:
	if inTransition && semanticSlot > barIdx {
		overall := clampProcessingPct(weights[semanticSlot].start)
		return false, overall, fmt.Sprintf("子阶段 %d/%d %s (0%%) | 正在初始化...", semanticSlot+1, totalStages, weights[semanticSlot].label)
	}

	if inTransition {
		overall := clampProcessingPct(w.end)
		if curSlot < totalStages-1 {
			return false, overall, fmt.Sprintf("子阶段 %d/%d %s已完成，准备进入下一阶段...", curSlot+1, totalStages, w.label)
		}
		if allowExport {
			return false, overall, fmt.Sprintf("子阶段 %d/%d %s已完成，准备进入编码导出...", curSlot+1, totalStages, w.label)
		}
	}

	overall := clampProcessingPct(w.start + (curSubPct/100.0)*(w.end-w.start))
	detail := fmt.Sprintf("子阶段 %d/%d %s (%s)", curSlot+1, totalStages, w.label, formatSubPctLabel(curSubPct))
	if lastInfo != "" {
		detail += " | " + lastInfo
	}
	return false, overall, detail
}

func clampProcessingPct(v float64) float64 {
	c := clampPct(v)
	if c > 99 {
		return 99
	}
	return c
}

func taskHasStagingStage(t *TaskStatus) bool {
	if t == nil {
		return false
	}
	if t.PoolTaskID == "" && t.InputRclonePath == "" {
		return false
	}
	src := strings.ToLower(strings.TrimSpace(t.InputSource))
	if src == "url" || src == "rclone" {
		return true
	}
	if t.InputRclonePath != "" || t.VideoURL != "" {
		return true
	}
	return t.Stage == "downloading" || t.LastStage == "downloading" ||
		t.Stage == "downloading_weights" || t.LastStage == "downloading_weights"
}

// BuildTaskStages builds the ordered stage steps (model-aware: [downloading] -> [activating] -> LTX scanning/encoding/denoising -> [upscaling] -> exporting -> [uploading])
// with completion state and per-stage progress details.
func BuildTaskStages(t *TaskStatus, rawTail string) []StageStep {
	if t == nil {
		return nil
	}
	isLTX := isLTXModel(t.Model)
	isTrial := strings.EqualFold(strings.TrimSpace(t.Mode), "trial")
	hasStaging := taskHasStagingStage(t)

	hasActualActivation := false
	if strings.Contains(rawTail, stageMarkerPrefix+"activating] ===") {
		if strings.TrimSpace(extractStageSlice("activating", rawTail)) != "" {
			hasActualActivation = true
		}
	}
	includeActivating := t.Stage == "activating" ||
		t.LastStage == "activating" ||
		hasActualActivation

	curKey := t.Stage
	isFailed := t.Stage == "failed" || t.Stage == "cancelled"
	if isFailed || t.Stage == "retrying" {
		if t.LastStage != "" {
			curKey = t.LastStage
		} else if isLTX {
			curKey = "scanning"
		} else {
			curKey = "processing"
		}
	}

	promotedFromLog := false
	promotedPct := 0.0
	promotedDetail := ""
	activeSpeedTest := false
	if rawTail != "" && isProcessingFamilyStage(curKey) {
		if isLTX {
			effStage, effPct, effDetail, effSpeedTest := parseBestProcessingPipelineSliceWithMeta(curKey, t.Mode, t.Model, t.Upscale, rawTail)
			if t.Stage != "succeeded" && isProcessingSubStage(effStage) {
				activeSpeedTest = effSpeedTest
			}
			if (curKey == "processing" || isFailed) && isProcessingSubStage(effStage) {
				curKey = effStage
				promotedFromLog = true
				promotedPct = effPct
				promotedDetail = effDetail
			}
		} else if curKey == "processing" || isFailed {
			effStage, effPct, effDetail, _, _ := ParseTaskStageAndProgressForModel("processing", t.Mode, t.Model, t.Upscale, rawTail)
			if isProcessingSubStage(effStage) && effStage != "processing" {
				curKey = effStage
				promotedFromLog = true
				promotedPct = effPct
				promotedDetail = effDetail
			}
		}
	}

	var steps []StageStep
	if hasStaging {
		steps = append(steps, StageStep{Key: "downloading", Label: "拉取影片"})
	}
	if t.Mode == "run" && isLTX && includeActivating {
		steps = append(steps, StageStep{Key: "activating", Label: "在线激活"})
	}
	if isLTX {
		steps = append(steps,
			StageStep{Key: "scanning", Label: "检测扫描"},
			StageStep{Key: "encoding", Label: "VAE 编码"},
			StageStep{Key: "denoising", Label: "AI 修复"},
		)
		if curKey == "upscaling" || t.Stage == "upscaling" || t.LastStage == "upscaling" {
			steps = append(steps, StageStep{Key: "upscaling", Label: "超分增强"})
		}
		steps = append(steps, StageStep{Key: "exporting", Label: "合成导出"})
	} else {
		procLabel := "推理修复"
		if isTrial {
			procLabel = "试用测速"
		}
		steps = append(steps, StageStep{Key: "processing", Label: procLabel})
		if curKey == "upscaling" || t.Stage == "upscaling" || t.LastStage == "upscaling" {
			steps = append(steps, StageStep{Key: "upscaling", Label: "超分增强"})
		}
		if !isTrial {
			steps = append(steps, StageStep{Key: "exporting", Label: "编码导出"})
		}
	}
	if (t.AutoUpload && t.Mode == "run") || curKey == "uploading" {
		steps = append(steps, StageStep{Key: "uploading", Label: "上传影片"})
	}

	if t.Stage == "succeeded" {
		for i := range steps {
			steps[i].Status = "done"
			steps[i].Progress = 100
		}
		return steps
	}
	if t.Stage == "waiting" || t.Stage == "queued" {
		for i := range steps {
			steps[i].Status = "pending"
			steps[i].Progress = 0
		}
		return steps
	}

	targetKey := curKey
	if targetKey == "downloading_weights" {
		targetKey = "downloading"
	} else if isLTX && targetKey == "processing" {
		targetKey = "scanning"
	} else if !isLTX && (targetKey == "scanning" || targetKey == "encoding" || targetKey == "denoising") {
		targetKey = "processing"
	}

	curIdx := -1
	for i, s := range steps {
		if s.Key == targetKey {
			curIdx = i
			break
		}
	}
	if curIdx < 0 {
		if targetKey == "downloading" {
			for i := range steps {
				steps[i].Status = "pending"
				steps[i].Progress = 0
			}
			return steps
		}
		curIdx = 0
	}

	for i := range steps {
		if i < curIdx {
			steps[i].Status = "done"
			steps[i].Progress = 100
			if activeSpeedTest && isLTXPipelineStepKey(steps[i].Key) {
				steps[i].SpeedTest = true
			}
		} else if i == curIdx {
			if activeSpeedTest && isLTXPipelineStepKey(steps[i].Key) {
				steps[i].SpeedTest = true
			}
			if isFailed {
				steps[i].Status = "failed"
				if rawTail != "" {
					_, p, d, _, _ := ParseTaskStageAndProgressForModel(steps[i].Key, t.Mode, t.Model, t.Upscale, rawTail)
					steps[i].Progress = p
					steps[i].Detail = d
				} else {
					steps[i].Progress = t.Progress
					steps[i].Detail = t.ProgressText
				}
				if steps[i].Detail == "" && t.Error != "" {
					steps[i].Detail = t.Error
				}
			} else {
				steps[i].Status = "active"
				if promotedFromLog && t.TotalItems == 0 && len(t.Items) == 0 {
					steps[i].Progress = promotedPct
					steps[i].Detail = promotedDetail
				} else {
					steps[i].Progress = t.Progress
					steps[i].Detail = t.ProgressText
				}
			}
		} else {
			steps[i].Status = "pending"
			steps[i].Progress = 0
		}
	}
	return steps
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return float64(int(v*10+0.5)) / 10
}

// DefaultOutputPattern returns the unified filename pattern "{original}-LTX".
func DefaultOutputPattern(_ string) string {
	return "{original}-LTX"
}

// ApplyOutputPattern expands {original} in pattern and appends .ext.
func ApplyOutputPattern(pattern, stem, ext string) string {
	pat := strings.TrimSpace(pattern)
	if pat == "" {
		pat = "{original}-LTX"
	}
	if stem == "" {
		stem = "video"
	}
	base := strings.ReplaceAll(pat, "{original}", stem)
	if !strings.Contains(pat, "{original}") {
		base = stem + "-" + base
	}
	base = strings.TrimLeft(strings.TrimSpace(base), ".")
	if base == "" {
		base = stem + "-LTX"
	}
	lower := strings.ToLower(base)
	if (strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".mkv")) && len(base) > 4 {
		return base
	}
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext != "mkv" && ext != "mp4" {
		ext = "mp4"
	}
	return base + "." + ext
}

// BuildBatchTaskItems builds ordered, collision-free TaskItemStatus entries for a batch queue.
func BuildBatchTaskItems(inputPaths []string, outputDir, pattern, ext, mode string) []TaskItemStatus {
	if strings.TrimSpace(pattern) == "" {
		pattern = DefaultOutputPattern(mode)
	}
	used := make(map[string]int, len(inputPaths))
	items := make([]TaskItemStatus, 0, len(inputPaths))
	for i, inPath := range inputPaths {
		_, stem := DeriveVideoNames("remote", "", inPath)
		fileName := ApplyOutputPattern(pattern, stem, ext)
		lower := strings.ToLower(fileName)
		if cnt, exists := used[lower]; exists {
			cnt++
			used[lower] = cnt
			dot := strings.LastIndex(fileName, ".")
			stemPart := fileName
			extPart := ""
			if dot > 0 {
				stemPart = fileName[:dot]
				extPart = fileName[dot:]
			}
			candidate := fmt.Sprintf("%s_%d%s", stemPart, cnt, extPart)
			for used[strings.ToLower(candidate)] > 0 {
				cnt++
				candidate = fmt.Sprintf("%s_%d%s", stemPart, cnt, extPart)
			}
			fileName = candidate
			used[strings.ToLower(fileName)] = 1
		} else {
			used[lower] = 1
		}
		items = append(items, TaskItemStatus{
			Index:      i,
			InputPath:  inPath,
			OutputPath: path.Join(outputDir, fileName),
			Stage:      "pending",
			Progress:   0,
		})
	}
	return items
}

// ComputeBatchProgress updates active per-item progress and aggregates total batch percentage.
func ComputeBatchProgress(t *TaskStatus, activeItemPct float64, activeItemDetail string) {
	if t == nil {
		return
	}
	total := t.TotalItems
	if total <= 0 {
		total = len(t.Items)
		t.TotalItems = total
	}
	if total <= 0 {
		return
	}
	if t.Stage == "succeeded" {
		t.Progress = 100
		if t.ProgressText == "" {
			t.ProgressText = fmt.Sprintf("全部 %d 部视频处理完成", total)
		}
		return
	}

	completed := 0
	failed := 0
	skipped := 0
	firstComputeIdx := -1
	firstDownloadIdx := -1
	firstUploadIdx := -1
	for i := range t.Items {
		st := t.Items[i].Stage
		switch st {
		case "succeeded":
			completed++
			t.Items[i].Progress = 100
		case "failed", "cancelled":
			failed++
		case "skipped":
			skipped++
			t.Items[i].Progress = 100
		case "downloading":
			if firstDownloadIdx < 0 {
				firstDownloadIdx = i
			}
		case "uploading":
			if firstUploadIdx < 0 {
				firstUploadIdx = i
			}
		case "scanning", "encoding", "denoising", "processing", "upscaling", "exporting":
			if firstComputeIdx < 0 {
				firstComputeIdx = i
			}
		}
	}
	t.CompletedItems = completed
	t.FailedItems = failed

	activeIdx := -1
	if t.Stage == "uploading" {
		if t.CurrentItemIndex >= 0 && t.CurrentItemIndex < len(t.Items) && t.Items[t.CurrentItemIndex].Stage == "uploading" {
			activeIdx = t.CurrentItemIndex
		} else if firstUploadIdx >= 0 {
			activeIdx = firstUploadIdx
		}
	} else {
		if t.CurrentItemIndex >= 0 && t.CurrentItemIndex < len(t.Items) {
			curSt := t.Items[t.CurrentItemIndex].Stage
			if curSt == "pending" || curSt == "downloading" || isProcessingFamilyStage(curSt) {
				activeIdx = t.CurrentItemIndex
			}
		}
		if activeIdx < 0 {
			if firstComputeIdx >= 0 {
				activeIdx = firstComputeIdx
			} else if firstDownloadIdx >= 0 {
				activeIdx = firstDownloadIdx
			} else if isProcessingFamilyStage(t.Stage) || t.Stage == "downloading" {
				for i := range t.Items {
					if t.Items[i].Stage == "pending" {
						activeIdx = i
						break
					}
				}
			}
			if activeIdx < 0 && firstUploadIdx >= 0 {
				activeIdx = firstUploadIdx
			}
		}
	}

	itemPct := clampPct(activeItemPct)
	itemStageLabel := ""
	if activeIdx >= 0 && activeIdx < len(t.Items) {
		it := &t.Items[activeIdx]
		if t.Stage == "uploading" {
			if it.Stage == "pending" || isProcessingFamilyStage(it.Stage) {
				it.Stage = "uploading"
			}
		} else if isProcessingFamilyStage(t.Stage) {
			if it.Stage == "pending" || it.Stage == "downloading" || isProcessingFamilyStage(it.Stage) {
				it.Stage = t.Stage
			}
		} else if t.Stage == "downloading" {
			if it.Stage == "pending" || it.Stage == "downloading" {
				it.Stage = "downloading"
			}
		}
		itemStageLabel = it.Stage
		var mapped float64
		if it.Stage == "downloading" {
			mapped = clampProcessingPct(itemPct * 0.05)
		} else if isLTXModel(t.Model) {
			switch it.Stage {
			case "scanning":
				mapped = clampProcessingPct(itemPct * 0.08)
			case "encoding":
				mapped = clampProcessingPct(8 + itemPct*0.10)
			case "denoising":
				mapped = clampProcessingPct(18 + itemPct*0.60)
			case "upscaling":
				mapped = clampProcessingPct(78 + itemPct*0.06)
			case "exporting":
				if t.AutoUpload && t.Mode == "run" {
					mapped = clampProcessingPct(78 + itemPct*0.12)
				} else {
					mapped = clampProcessingPct(78 + itemPct*0.21)
				}
			case "uploading":
				mapped = clampProcessingPct(90 + itemPct*0.09)
			default:
				mapped = clampProcessingPct(itemPct * 0.08)
			}
		} else {
			switch it.Stage {
			case "scanning":
				mapped = clampProcessingPct(itemPct * 0.15)
			case "upscaling":
				mapped = clampProcessingPct(70 + itemPct*0.10)
			case "exporting":
				mapped = clampProcessingPct(70 + itemPct*0.15)
			case "uploading":
				mapped = clampProcessingPct(85 + itemPct*0.14)
			default:
				mapped = clampProcessingPct(itemPct * 0.70)
			}
		}
		if mapped > it.Progress {
			it.Progress = mapped
		}
		if activeItemDetail != "" {
			if itemPct > 0 && !strings.Contains(activeItemDetail, "%") && it.Stage != "uploading" {
				it.Detail = fmt.Sprintf("阶段 %s | %s", formatSubPctLabel(itemPct), activeItemDetail)
			} else {
				it.Detail = activeItemDetail
			}
		}
		if t.CurrentItemName == "" {
			_, stem := DeriveVideoNames("remote", "", it.InputPath)
			t.CurrentItemName = stem
		}
	}

	doneCount := completed + failed + skipped
	if doneCount > total {
		doneCount = total
	}
	var itemSum float64
	for i := range t.Items {
		st := t.Items[i].Stage
		switch st {
		case "succeeded", "failed", "cancelled", "skipped":
			itemSum += 100.0
		case "uploading":
			if i == activeIdx {
				itemSum += t.Items[i].Progress
			} else {
				p := t.Items[i].Progress
				if p < 90 {
					p = 90
				}
				itemSum += p
			}
		default:
			itemSum += t.Items[i].Progress
		}
	}
	overall := itemSum / float64(total)
	if isTaskActive(t.Stage) && overall > 99 {
		overall = 99
	}
	t.Progress = clampPct(overall)

	prefix := fmt.Sprintf("批量 %d/%d", min(doneCount+1, total), total)
	if t.CurrentItemName != "" && isTaskActive(t.Stage) {
		prefix += " · " + t.CurrentItemName
	}
	if activeItemDetail != "" {
		if itemPct > 0 && !strings.Contains(activeItemDetail, "%") && itemStageLabel != "uploading" {
			t.ProgressText = fmt.Sprintf("%s (%s) | %s", prefix, formatSubPctLabel(itemPct), activeItemDetail)
		} else {
			t.ProgressText = prefix + " | " + activeItemDetail
		}
	} else if t.Stage == "failed" || t.Stage == "cancelled" {
		t.ProgressText = fmt.Sprintf("已完成 %d/%d（失败 %d）", completed, total, failed)
	} else {
		t.ProgressText = prefix
	}
}

// ValidatePublishRequest validates and normalizes a PublishTasksRequest for the central task pool.
func ValidatePublishRequest(req *PublishTasksRequest) error {
	if req == nil {
		return errors.New("发布任务请求不能为空")
	}
	req.Mode = strings.ToLower(strings.TrimSpace(req.Mode))
	if req.Mode == "" {
		req.Mode = "run"
	}
	if req.Mode != "run" && req.Mode != "trial" {
		return errors.New("运行模式仅支持 run（正式修复）或 trial（测速试用）")
	}

	req.Dispatch.Mode = DispatchMode(strings.ToLower(strings.TrimSpace(string(req.Dispatch.Mode))))
	if req.Dispatch.Mode == "" {
		req.Dispatch.Mode = DispatchModeAuto
	}
	switch req.Dispatch.Mode {
	case DispatchModeAuto, DispatchModePool, DispatchModePinned:
	default:
		return errors.New("调度模式仅支持 auto（系统自动）、pool（自定义节点池）或 pinned（指定节点）")
	}
	req.Dispatch.TargetNode = strings.TrimSpace(req.Dispatch.TargetNode)
	req.Dispatch.TargetGPU = strings.TrimSpace(req.Dispatch.TargetGPU)
	if req.Dispatch.TargetGPU != "" {
		normGPU, err := config.NormalizeGPUIndex(req.Dispatch.TargetGPU)
		if err != nil {
			return err
		}
		req.Dispatch.TargetGPU = normGPU
	}
	if req.Dispatch.Mode == DispatchModePinned && req.Dispatch.TargetNode == "" {
		return errors.New("指定节点模式下必须选择目标算力节点")
	}
	if len(req.Dispatch.CandidateNodes) > 0 {
		seenNodes := make(map[string]struct{}, len(req.Dispatch.CandidateNodes))
		cleanNodes := make([]string, 0, len(req.Dispatch.CandidateNodes))
		for _, n := range req.Dispatch.CandidateNodes {
			t := strings.TrimSpace(n)
			if t == "" {
				continue
			}
			if _, ok := seenNodes[t]; ok {
				continue
			}
			seenNodes[t] = struct{}{}
			cleanNodes = append(cleanNodes, t)
		}
		req.Dispatch.CandidateNodes = cleanNodes
	}
	if req.Dispatch.Mode == DispatchModePool && len(req.Dispatch.CandidateNodes) == 0 {
		return errors.New("自定义节点池模式下请至少选择一个候选算力节点")
	}
	if req.Dispatch.MaxRetries < 0 {
		req.Dispatch.MaxRetries = 0
	} else if req.Dispatch.MaxRetries > 5 {
		req.Dispatch.MaxRetries = 5
	}

	req.SplitMode = SplitMode(strings.ToLower(strings.TrimSpace(string(req.SplitMode))))
	if req.SplitMode == "" {
		req.SplitMode = SplitModeSplit
	}
	if req.SplitMode != SplitModeSplit && req.SplitMode != SplitModeSingleBatch {
		return errors.New("多影片调度方式仅支持 split（拆分为独立任务）或 single_batch（合并为单节点批处理）")
	}

	req.InputSource = strings.ToLower(strings.TrimSpace(req.InputSource))
	if req.InputSource == "" {
		switch {
		case len(req.URLs) > 0:
			req.InputSource = "url"
		case len(req.Inputs) > 0:
			req.InputSource = strings.ToLower(strings.TrimSpace(req.Inputs[0].Source))
		case len(req.InputPaths) > 0:
			req.InputSource = "batch"
		case strings.TrimSpace(req.InputDir) != "":
			req.InputSource = "dir"
		default:
			req.InputSource = "remote"
		}
	}

	// Expand convenience URLs lines into structured Inputs
	if len(req.URLs) > 0 {
		for _, rawLine := range req.URLs {
			line := strings.TrimSpace(rawLine)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			uPart := line
			fPart := ""
			if idx := strings.Index(line, "|"); idx >= 0 {
				uPart = strings.TrimSpace(line[:idx])
				fPart = strings.TrimSpace(line[idx+1:])
			}
			if uPart == "" {
				continue
			}
			req.Inputs = append(req.Inputs, TaskInputItem{
				Source:   "url",
				URL:      uPart,
				FileName: fPart,
			})
		}
	}

	// Expand convenience InputPath / InputPaths into structured Inputs when Inputs is empty
	if len(req.Inputs) == 0 {
		switch req.InputSource {
		case "remote":
			if strings.TrimSpace(req.InputPath) != "" {
				req.Inputs = append(req.Inputs, TaskInputItem{Source: "remote", Path: strings.TrimSpace(req.InputPath)})
			}
		case "shared_path":
			if strings.TrimSpace(req.InputPath) != "" {
				req.Inputs = append(req.Inputs, TaskInputItem{Source: "shared_path", Path: strings.TrimSpace(req.InputPath)})
			}
		case "batch":
			for _, p := range req.InputPaths {
				p = strings.TrimSpace(p)
				if p != "" {
					req.Inputs = append(req.Inputs, TaskInputItem{Source: "remote", Path: p})
				}
			}
		}
	}

	switch req.InputSource {
	case "dir":
		if req.Dispatch.Mode != DispatchModePinned {
			return errors.New("目录批处理仅支持在「指定单节点」模式下使用，自动或节点池模式请使用 URL 直链、rclone 路径或共享路径")
		}
		if req.Mode == "trial" {
			return errors.New("试用测速模式 (trial) 仅支持单个视频，不支持目录批处理")
		}
		rawDir := strings.TrimSpace(req.InputDir)
		if rawDir == "" {
			rawDir = strings.TrimSpace(req.InputPath)
		}
		inDir, err := cleanAbsRemotePath(rawDir, "远端输入目录")
		if err != nil {
			return err
		}
		if inDir == "/" {
			return errors.New("输入目录不能为根目录 /")
		}
		req.InputDir = inDir
		req.InputPath = inDir
		// Node output directory is strictly controlled by compute node configuration.
		req.OutputDir = ""
		pat, err := validateOutputPattern(req.OutputPattern)
		if err != nil {
			return err
		}
		req.OutputPattern = pat

	case "url", "rclone", "shared_path", "remote", "batch":
		if req.Dispatch.Mode != DispatchModePinned && req.InputSource == "remote" {
			return errors.New("「节点已有路径」仅支持在「指定单节点」模式下使用，自动或节点池模式请使用 URL 直链、rclone 路径或共享路径")
		}
		if len(req.Inputs) == 0 {
			return errors.New("请至少提供 1 个有效视频输入")
		}
		if len(req.Inputs) > maxBatchTaskItems {
			return fmt.Errorf("单次发布最多支持 %d 个视频", maxBatchTaskItems)
		}
		cleaned := make([]TaskInputItem, 0, len(req.Inputs))
		for i, raw := range req.Inputs {
			src := strings.ToLower(strings.TrimSpace(raw.Source))
			if src == "" {
				if req.InputSource == "batch" {
					src = "remote"
				} else {
					src = req.InputSource
				}
			}
			switch src {
			case "url":
				u := strings.TrimSpace(raw.URL)
				if (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || strings.ContainsAny(u, "\r\n\t \x00") {
					return fmt.Errorf("第 %d 条视频直链无效（仅支持不含空白的 http:// 或 https:// 链接）", i+1)
				}
				cleaned = append(cleaned, TaskInputItem{
					Source:   "url",
					URL:      u,
					FileName: strings.TrimSpace(raw.FileName),
				})
			case "rclone":
				rp := strings.TrimSpace(raw.RclonePath)
				if !reRemoteSafe.MatchString(rp) {
					return fmt.Errorf("第 %d 条 rclone 路径格式应类似 gdrive:Jasna/raw/video.mp4", i+1)
				}
				cleaned = append(cleaned, TaskInputItem{
					Source:     "rclone",
					RclonePath: rp,
					FileName:   strings.TrimSpace(raw.FileName),
				})
			case "shared_path":
				p, err := cleanAbsRemotePath(raw.Path, fmt.Sprintf("第 %d 条共享视频路径", i+1))
				if err != nil {
					return err
				}
				cleaned = append(cleaned, TaskInputItem{
					Source: "shared_path",
					Path:   p,
				})
			case "remote":
				if req.Dispatch.Mode != DispatchModePinned {
					return errors.New("「节点已有路径」仅支持在「指定单节点」模式下使用，自动或节点池模式请使用 URL 直链、rclone 路径或共享路径")
				}
				p, err := cleanAbsRemotePath(raw.Path, fmt.Sprintf("第 %d 条节点视频路径", i+1))
				if err != nil {
					return err
				}
				cleaned = append(cleaned, TaskInputItem{
					Source: "remote",
					Path:   p,
				})
			default:
				return fmt.Errorf("第 %d 条输入来源类型 %q 不受支持", i+1, src)
			}
		}
		req.Inputs = cleaned
		if req.Mode == "trial" && len(req.Inputs) > 1 && req.SplitMode == SplitModeSingleBatch {
			return errors.New("试用测速模式 (trial) 不支持合并为单节点批处理，请选择「拆分为独立任务」")
		}
		// Node output directory is strictly controlled by compute node configuration.
		req.OutputDir = ""
		pat, err := validateOutputPattern(req.OutputPattern)
		if err != nil {
			return err
		}
		req.OutputPattern = pat
	default:
		return errors.New("不支持的输入来源类型")
	}

	if req.Model == "" {
		req.Model = "ltx-undistilled"
	}
	switch req.Model {
	case "ltx", "ltx-basic", "ltx-4step", "ltx-8step", "ltx-undistilled", "basicvsrpp":
	default:
		return fmt.Errorf("不支持的处理模型 %q", req.Model)
	}
	if req.Mode == "trial" && !strings.HasPrefix(req.Model, "ltx") {
		return errors.New("试用测速模式 (trial) 仅支持 LTX 系列模型")
	}
	if req.Codec != "" && req.Codec != "hevc" && req.Codec != "h264" && req.Codec != "av1" {
		return errors.New("输出编码格式仅支持 hevc、h264 或 av1")
	}
	if req.CQ != 0 {
		maxCQ := 51
		if req.Codec == "av1" {
			maxCQ = 63
		}
		if req.CQ < 1 || req.CQ > maxCQ {
			return fmt.Errorf("CQ 质量值必须在 1 到 %d 之间", maxCQ)
		}
	}
	if req.LTXOverlap != 0 {
		switch req.LTXOverlap {
		case 17, 25, 33, 41, 49:
		default:
			return errors.New("LTX Overlap 仅支持 17、25、33、41、49")
		}
	}
	if req.LTXVAEEncoder != "" {
		switch req.LTXVAEEncoder {
		case "auto", "full", "half", "max":
		default:
			return errors.New("LTX VAE Encoder 仅支持 auto/full/half/max")
		}
	}
	if req.LTXVAEDecoder != "" {
		switch req.LTXVAEDecoder {
		case "auto", "full", "half", "max":
		default:
			return errors.New("LTX VAE Decoder 仅支持 auto/full/half/max")
		}
	}
	if req.Upscale != "" {
		switch req.Upscale {
		case "none", "span", "realplksr", "rtx-super-res":
		default:
			return errors.New("超分算法仅支持 none、span、realplksr 或 rtx-super-res")
		}
	}
	if req.UpscaleHeight != 0 && req.UpscaleHeight != 1080 && req.UpscaleHeight != 1440 && req.UpscaleHeight != 2160 {
		return errors.New("超分目标高度仅支持 1080、1440 或 2160")
	}
	if req.EncoderSettings != nil {
		trimmedEnc := strings.TrimSpace(*req.EncoderSettings)
		if trimmedEnc != "" && !reEncoderSafe.MatchString(trimmedEnc) {
			return errors.New("EncoderSettings 包含非法字符")
		}
		req.EncoderSettings = &trimmedEnc
	}
	// Node-local paths and upload destinations are always controlled by compute-node config, never by the task publisher.
	req.OutputPath = ""
	req.OutputDir = ""
	req.LocalCopyDir = ""
	req.DriveDest = ""
	if req.OutputFormat != "" {
		fmtLow := strings.ToLower(strings.TrimSpace(req.OutputFormat))
		if fmtLow != "mp4" && fmtLow != "mkv" {
			return errors.New("输出文件后缀仅支持 mp4 或 mkv")
		}
		req.OutputFormat = fmtLow
	}
	uploadModeLow := strings.ToLower(strings.TrimSpace(req.UploadMode))
	if uploadModeLow == "drive_mount" {
		return errors.New("发布任务不支持 Google Drive 挂载拷贝，请由执行节点独立配置")
	}
	if uploadModeLow != "" && uploadModeLow != "none" && uploadModeLow != "local_dir" && uploadModeLow != "rclone" {
		return errors.New("输出方式仅支持 none、local_dir、rclone 或留空跟随节点配置")
	}
	req.UploadMode = uploadModeLow
	return nil
}

// DeriveInputItemName returns a clean display name and stem for any TaskInputItem.
func DeriveInputItemName(it TaskInputItem) (fileName, stem string) {
	if strings.TrimSpace(it.FileName) != "" {
		_, s := DeriveVideoNames("remote", "", it.FileName)
		return strings.TrimSpace(it.FileName), s
	}
	switch strings.ToLower(strings.TrimSpace(it.Source)) {
	case "url":
		return DeriveVideoNames("url", it.URL, "")
	case "rclone":
		rp := strings.TrimSpace(it.RclonePath)
		if idx := strings.Index(rp, ":"); idx >= 0 {
			rp = rp[idx+1:]
		}
		return DeriveVideoNames("remote", "", rp)
	default:
		return DeriveVideoNames("remote", "", it.Path)
	}
}

func truncateRunes(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 || s == "" {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return strings.TrimSpace(string(runes[:maxLen])) + "..."
}

// StageDisplayNameCN returns a concise Chinese stage label for a Jasna task stage key.
func StageDisplayNameCN(stage, mode string) string {
	isTrial := strings.EqualFold(strings.TrimSpace(mode), "trial")
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "downloading":
		return "下载阶段"
	case "activating":
		return "在线激活阶段"
	case "scanning":
		return "检测扫描阶段"
	case "encoding":
		return "VAE 编码阶段"
	case "denoising":
		return "AI 推理阶段"
	case "processing":
		if isTrial {
			return "试用测速阶段"
		}
		return "AI 处理阶段"
	case "upscaling":
		return "超分增强阶段"
	case "exporting":
		return "合成导出阶段"
	case "uploading":
		return "上传成品阶段"
	case "queued", "waiting":
		return "启动准备阶段"
	default:
		return "执行阶段"
	}
}

var (
	reStageMarkerLine = regexp.MustCompile(`=== \[COLAB_STAGE:([a-zA-Z0-9_-]+)\] ===`)
	reGenericExitCode = regexp.MustCompile(`^(?:退出码\s*-?\d+|exit status \d+|进程异常退出(?:\s*\(退出码\s*-?\d+\))?)$`)
	reHTTP401         = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+401\b|\b(?:status|code|error)[:=\s]+401\b|\b401\s+unauthorized\b|\bunauthorized\b)`)
	reHTTP403         = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+403\b|\b(?:status|code|error)[:=\s]+403\b|\b403\s+forbidden\b|\bforbidden\b)`)
	reHTTP404         = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+404\b|\b(?:status|code|error)[:=\s]+404\b|\b404\s+not\s+found\b)`)
	reHTTP429         = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+429\b|\b(?:status|code|error)[:=\s]+429\b|\b429\s+too\s+many\b|\btoo\s+many\s+requests\b|\brate\s*limit)`)
	reHTTP5xx         = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+5[0-9]{2}\b|\b(?:status|code|error)[:=\s]+5[0-9]{2}\b|\b50[0234]\s+(?:internal|bad\s+gateway|service\s+unavailable|gateway)|\bhttp\s+5xx\b|\bservice\s+unavailable\b|\bbad\s+gateway\b|\bgateway\s+timeout\b)`)
	reHTTP408         = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+408\b|\b(?:status|code|error)[:=\s]+408\b|\b408\s+request\s+timeout\b)`)
	reHTTP4xxPerm     = regexp.MustCompile(`(?i)(?:\bhttp(?:/[0-9.]+)?\s+(?:400|410|451)\b|\b(?:status|code|error)[:=\s]+(?:400|410|451)\b|\b400\s+bad\s+request\b|\b410\s+gone\b)`)
)

func isGenericTaskError(errMsg string) bool {
	s := strings.TrimSpace(errMsg)
	if s == "" {
		return true
	}
	if strings.Contains(s, "后台 tmux 进程意外退出") {
		return true
	}
	switch s {
	case "下载失败", "拉取失败", "拉取输入视频失败", "执行失败", "任务失败", "处理失败", "上传失败":
		return true
	}
	return reGenericExitCode.MatchString(s)
}

func hasStageErrorPrefix(errMsg string) bool {
	s := strings.TrimSpace(errMsg)
	return strings.Contains(s, "阶段报错：") || strings.Contains(s, "阶段失败") || strings.HasPrefix(s, "派发阶段")
}

func stripWorkerLogErrorPrefix(line string) string {
	s := strings.TrimSpace(line)
	for _, prefix := range []string{
		"[jasna-studio] 错误：",
		"[jasna-studio] 错误:",
		"[jasna-studio] 拉取输入视频失败:",
		"[jasna-studio] 拉取输入视频失败：",
		"[jasna-studio] 上传失败:",
		"[jasna-studio] 上传失败：",
	} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
		}
	}
	return s
}

// ExtractFailureReasonFromLog inspects the task log tail from bottom to top and extracts a human-readable root cause.
func ExtractFailureReasonFromLog(rawTail string) string {
	if strings.TrimSpace(rawTail) == "" {
		return ""
	}
	lines := splitCleanedLines(rawTail)
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || reStageMarkerLine.MatchString(line) {
			continue
		}
		cleaned := stripWorkerLogErrorPrefix(line)
		if cleaned == "" {
			continue
		}
		low := strings.ToLower(cleaned)
		if strings.Contains(low, "cuda out of memory") ||
			strings.Contains(low, "outofmemoryerror") ||
			strings.Contains(low, "cumemalloc") ||
			strings.Contains(low, "cublas_status_alloc_failed") ||
			strings.Contains(low, "out of memory") {
			return "显存不足 (CUDA OOM)：" + truncateRunes(cleaned, 140)
		}
		if strings.Contains(low, "oom-killer") ||
			strings.Contains(low, "sigkill") ||
			strings.Contains(low, "exit status 137") ||
			low == "killed" ||
			strings.HasSuffix(low, " killed") ||
			strings.Contains(low, ": killed") {
			return "进程被系统强杀（疑似内存或显存耗尽 / OOM）"
		}
		if strings.Contains(low, "no space left on device") || strings.Contains(low, "disk full") {
			return "节点磁盘空间不足 (No space left on device)"
		}
		if reHTTP403.MatchString(cleaned) {
			return "HTTP 403 拒绝访问（链接已过期或无访问权限）"
		}
		if reHTTP404.MatchString(cleaned) ||
			(strings.Contains(low, "not found") &&
				(strings.Contains(low, "http") || strings.Contains(low, "status") || strings.Contains(low, "download") ||
					strings.Contains(low, "curl") || strings.Contains(low, "wget") || strings.Contains(low, "rclone") ||
					strings.Contains(low, "拉取") || strings.Contains(low, "下载"))) {
			return "HTTP 404 资源不存在（链接失效或路径错误）"
		}
		if reHTTP401.MatchString(cleaned) {
			return "HTTP 401 未授权（需要鉴权或链接已失效）"
		}
		if reHTTP429.MatchString(cleaned) {
			return "HTTP 429 请求过于频繁被限流"
		}
		if reHTTP5xx.MatchString(cleaned) {
			return "远端服务器错误 (HTTP 5xx)"
		}
		if strings.Contains(low, "no such host") ||
			strings.Contains(low, "temporary failure in name resolution") ||
			strings.Contains(low, "could not resolve host") {
			return "域名解析失败（DNS 或网络异常）"
		}
		if strings.Contains(low, "connection refused") ||
			strings.Contains(low, "connection reset") ||
			strings.Contains(low, "i/o timeout") ||
			strings.Contains(low, "timed out") ||
			strings.Contains(low, "tls handshake") ||
			strings.Contains(low, "unexpected eof") ||
			strings.Contains(low, "broken pipe") {
			return "网络连接超时或中断（" + truncateRunes(cleaned, 120) + "）"
		}
		if strings.Contains(low, "permission denied") {
			return "文件或目录权限不足（" + truncateRunes(cleaned, 120) + "）"
		}
		if strings.Contains(low, "no such file or directory") {
			return "文件或目录不存在（" + truncateRunes(cleaned, 120) + "）"
		}
		if strings.Contains(low, "invalid data found when processing input") ||
			strings.Contains(low, "moov atom not found") ||
			strings.Contains(cleaned, "不是有效视频") ||
			strings.Contains(cleaned, "缺少视频流") {
			return "视频文件损坏或不是有效视频格式"
		}
		if strings.Contains(low, "nvenc") ||
			strings.Contains(low, "openencodesession") ||
			strings.Contains(low, "cuda driver") ||
			(strings.Contains(low, "nvidia-smi") && strings.Contains(low, "fail")) {
			return "GPU 驱动或 NVENC 编码器异常（" + truncateRunes(cleaned, 120) + "）"
		}
		if IsJasnaLicenseLimitError(cleaned) {
			return "Jasna 激活码触发 3 设备 / 15 分钟并发限制（可能正在其他未登记设备使用）：" + truncateRunes(cleaned, 140)
		}
		if strings.Contains(low, "license") ||
			strings.Contains(cleaned, "尚未完成 Jasna 在线激活") ||
			strings.Contains(cleaned, "未激活") {
			return "Jasna 在线激活或授权异常（" + truncateRunes(cleaned, 120) + "）"
		}
	}

	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || reStageMarkerLine.MatchString(line) {
			continue
		}
		cleaned := stripWorkerLogErrorPrefix(line)
		low := strings.ToLower(cleaned)
		if strings.Contains(line, "[jasna-studio] 错误") ||
			strings.Contains(line, "[jasna-studio] 拉取输入视频失败") ||
			strings.Contains(line, "[jasna-studio] 上传失败") ||
			strings.Contains(low, "runtimeerror:") ||
			strings.Contains(low, "valueerror:") ||
			strings.Contains(low, "error:") ||
			strings.Contains(low, "fatal:") ||
			strings.Contains(low, "exception:") {
			return truncateRunes(cleaned, 180)
		}
	}
	return ""
}

func resolveFailedStageKey(lastStage string, stages []StageStep, rawTail, mode, model, upscale string) string {
	cand := strings.ToLower(strings.TrimSpace(lastStage))
	if cand == "failed" || cand == "cancelled" {
		cand = ""
	}
	for _, st := range stages {
		if st.Status == "failed" && strings.TrimSpace(st.Key) != "" {
			stKey := strings.ToLower(strings.TrimSpace(st.Key))
			if cand == "" || cand == "processing" {
				cand = stKey
			}
			break
		}
	}
	if cand == "" && rawTail != "" {
		if m := reStageMarkerLine.FindAllStringSubmatch(rawTail, -1); len(m) > 0 {
			cand = strings.ToLower(strings.TrimSpace(m[len(m)-1][1]))
		}
	}
	if (cand == "" || cand == "processing") && rawTail != "" {
		effStage, _, _, _, _ := ParseTaskStageAndProgressForModel("processing", mode, model, upscale, rawTail)
		if isProcessingSubStage(effStage) {
			cand = effStage
		}
	}
	return cand
}

// FormatTaskFailureReason formats a failure message that states both the failed stage and the concrete cause.
func FormatTaskFailureReason(t *TaskStatus, rawTail string) string {
	if t == nil {
		return "执行阶段报错：未知错误"
	}
	rawErr := strings.TrimSpace(t.Error)
	if hasStageErrorPrefix(rawErr) && !isGenericTaskError(rawErr) {
		return rawErr
	}

	stageKey := resolveFailedStageKey(t.LastStage, t.Stages, rawTail, t.Mode, t.Model, t.Upscale)
	stageLabel := StageDisplayNameCN(stageKey, t.Mode)
	logReason := ExtractFailureReasonFromLog(rawTail)

	var reason string
	switch {
	case logReason != "" && isGenericTaskError(rawErr):
		if strings.Contains(rawErr, "后台 tmux 进程意外退出") {
			reason = logReason + "（后台 tmux 进程已退出）"
		} else {
			reason = logReason
		}
	case rawErr != "":
		if strings.Contains(rawErr, "后台 tmux 进程意外退出") {
			reason = "后台 tmux 进程意外退出（疑似 OOM 或进程崩溃，请检查处理日志）"
		} else {
			reason = rawErr
		}
	case logReason != "":
		reason = logReason
	case t.ExitCode != 0:
		reason = fmt.Sprintf("进程异常退出 (退出码 %d)", t.ExitCode)
	default:
		reason = "未知错误，请检查处理日志"
	}

	return stageLabel + "报错：" + reason
}

// FormatManagedFailureReason formats a stage-qualified error message for ManagedTask records.
func FormatManagedFailureReason(rawErr, lastStage string, stages []StageStep, mode string, exitCode int) string {
	return FormatTaskFailureReason(&TaskStatus{
		Error:     rawErr,
		LastStage: lastStage,
		Stages:    stages,
		Mode:      mode,
		ExitCode:  exitCode,
	}, "")
}

func isNonRetryableDownloadError(errMsg string) bool {
	s := strings.TrimSpace(errMsg)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	if reHTTP429.MatchString(s) || reHTTP5xx.MatchString(s) || reHTTP408.MatchString(s) {
		return false
	}
	for _, transient := range []string{
		"限流", "overloaded", "connection reset", "connection refused", "connection closed",
		"i/o timeout", "timed out", "timeout", "unexpected eof", "broken pipe", "tls handshake",
		"no such host", "name resolution", "could not resolve", "网络连接超时", "网络中断",
		"域名解析失败", "network is unreachable", "temporary failure",
	} {
		if strings.Contains(low, transient) {
			return false
		}
	}
	if reHTTP404.MatchString(s) || reHTTP401.MatchString(s) || reHTTP403.MatchString(s) || reHTTP4xxPerm.MatchString(s) {
		return true
	}
	for _, perm := range []string{
		"not found", "资源不存在", "链接失效", "object not found", "does not exist",
		"未授权", "需要鉴权", "authentication required", "拒绝访问", "access denied",
		"permission denied", "无访问权限", "invalid url", "unsupported protocol",
		"链接无效", "不是有效视频", "缺少视频流", "视频文件损坏", "moov atom not found",
		"invalid data found when processing input", "rclone 远程路径不能为空",
		"未安装 rclone", "缺少有效的 rclone.conf",
	} {
		if strings.Contains(low, perm) {
			return true
		}
	}
	return false
}

// IsJasnaLicenseLimitError reports whether msg indicates Jasna hit its 3-device / 15-minute online license concurrency limit.
func IsJasnaLicenseLimitError(msg string) bool {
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
	for _, zh := range []string{
		"触发 15 分钟授权限制",
		"3 设备 / 15 分钟",
		"3 设备/15 分钟",
		"已在 3 台设备",
		"3 台设备并发上限",
		"3 台设备上限",
	} {
		if strings.Contains(s, zh) {
			return true
		}
	}
	return false
}

func isJasnaLicenseCooldownStage(stage string) bool {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "scanning", "encoding", "denoising", "exporting", "upscaling", "processing":
		return true
	default:
		return false
	}
}

