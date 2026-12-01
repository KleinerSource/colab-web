package jasna

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const stageMarkerPrefix = "=== [COLAB_STAGE:"

var (
	rePercentBracket = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*%\|[^|\r\n]*\|(?:\s*(\d+/\d+))?(?:[^\r\n]*?\[([^\]]+)\])?`)
	reGenericPct     = regexp.MustCompile(`\b(\d{1,3}(?:\.\d+)?)\s*%`)
	reFrameRatio     = regexp.MustCompile(`(?i)(?:frame|step|frames)[s:=\s]+(\d+)\s*/\s*(\d+)`)
	reDriveCopy      = regexp.MustCompile(`^\[DRIVE_COPY\]\s*(\d{1,3}(?:\.\d+)?)%\s*\|\s*(.+)$`)
	reRcloneDetailed = regexp.MustCompile(`(?:Transferred:\s*|NOTICE:\s*|\b)(\d+(?:\.\d+)?\s*[KMGTPE]?i?B\s*/\s*\d+(?:\.\d+)?\s*[KMGTPE]?i?B),\s*(\d{1,3})%(?:,\s*([^,\r\n]+))?(?:,\s*ETA\s*([^\r\n]+))?`)
	reRclonePct      = regexp.MustCompile(`Transferred:\s+[^,\r\n]+,\s*(\d{1,3})%(?:,\s*([^,\r\n]+))?(?:,\s*ETA\s*([^\r\n]+))?`)
	reCurlTable      = regexp.MustCompile(`^\s*(\d{1,3})\s+(\S+)\s+(\d{1,3})\s+(\S+)\s+\d+\s+\S+\s+(\S+)\s+\S+\s+(\S+)\s+(\S+)\s+(\S+)\s+(\S+)\s*$`)
	reCurlTime       = regexp.MustCompile(`^(?:--:--:--|\d+:\d{2}:\d{2})$`)
	reWgetPct        = regexp.MustCompile(`(\d{1,3})%\s+(?:\[[^\]]*\]\s+)?(?:[0-9,.]+[KMG]?\s+)?([0-9.]+\s*[KMGTP]?B?/s|[0-9.]+[KMG])\s+(?:eta\s+)?([0-9dhms.]+)`)
	reFFmpegStat     = regexp.MustCompile(`frame=\s*(\d+)\s+fps=\s*([0-9.]+).*?time=\s*([0-9:.]+)(?:.*?speed=\s*([0-9.]+x))?`)
	reExplicitStage  = regexp.MustCompile(`(?i)\b(?:stage|phase|step)\s*[:#]?\s*(\d+)\s*/\s*(\d+)(?:\s*[:-]?\s*(.+))?`)
	reBracketStage   = regexp.MustCompile(`^\s*\[(\d+)\s*/\s*(\d+)\]\s*(.+)$`)
	reVersionTag     = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	reVideoExt       = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)
	reEncoderSafe    = regexp.MustCompile(`^[A-Za-z0-9_=.,:-]{0,128}$`)
	reRemoteSafe     = regexp.MustCompile(`^[A-Za-z0-9_-]+:[^\r\n;|&$` + "`" + `]*$`)
)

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

// ValidateSubmitRequest validates all task parameters strictly before remote shell generation.
func ValidateSubmitRequest(req *SubmitTaskRequest) error {
	if req.Mode == "" {
		req.Mode = "run"
	}
	if req.Mode != "run" && req.Mode != "trial" {
		return errors.New("运行模式仅支持 run（正式修复）或 trial（测速试用）")
	}
	if req.InputSource == "" {
		if strings.TrimSpace(req.VideoURL) != "" {
			req.InputSource = "url"
		} else {
			req.InputSource = "remote"
		}
	}
	switch req.InputSource {
	case "url":
		u := strings.TrimSpace(req.VideoURL)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return errors.New("视频下载 URL 必须以 http:// 或 https:// 开头")
		}
		if strings.ContainsAny(u, "\r\n\x00") {
			return errors.New("视频下载 URL 包含非法换行符")
		}
		req.VideoURL = u
	case "remote":
		p := strings.TrimSpace(req.InputPath)
		if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\r\n\x00") {
			return errors.New("远端输入视频路径必须为以 / 开头的绝对路径")
		}
		req.InputPath = p
	default:
		return errors.New("无效的输入来源类型")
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
	if req.EncoderSettings != "" && !reEncoderSafe.MatchString(req.EncoderSettings) {
		return errors.New("EncoderSettings 包含非法字符")
	}
	if req.OutputPath != "" {
		op := strings.TrimSpace(req.OutputPath)
		lower := strings.ToLower(op)
		if !strings.HasPrefix(op, "/") || strings.ContainsAny(op, "\r\n\x00") || (!strings.HasSuffix(lower, ".mkv") && !strings.HasSuffix(lower, ".mp4")) {
			return errors.New("输出路径必须是以 / 开头且扩展名为 .mkv 或 .mp4 的文件")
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
	if req.UploadMode != "" && req.UploadMode != "rclone" && req.UploadMode != "drive_mount" {
		return errors.New("上传方式仅支持 rclone 或 drive_mount")
	}
	if strings.TrimSpace(req.DriveDest) != "" {
		dest := strings.TrimSpace(req.DriveDest)
		if req.UploadMode == "drive_mount" {
			if !strings.HasPrefix(dest, "/") || strings.ContainsAny(dest, "\r\n\x00") {
				return errors.New("挂载盘目标目录必须是以 / 开头的路径")
			}
		} else {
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

func extractStageSlice(stage, rawText string) string {
	switch stage {
	case "downloading", "activating", "processing", "uploading":
	default:
		return rawText
	}
	marker := stageMarkerPrefix + stage + "] ==="
	idx := strings.LastIndex(rawText, marker)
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
	cleaned := strings.ReplaceAll(rawText, "\r\n", "\n")
	rawLines := strings.Split(cleaned, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, rl := range rawLines {
		// When tqdm/curl/wget uses `\r` to overwrite in-place, take the last segment.
		if idx := strings.LastIndex(rl, "\r"); idx >= 0 {
			rl = rl[idx+1:]
		}
		rl = strings.TrimSpace(rl)
		if rl != "" {
			lines = append(lines, rl)
		}
	}
	return lines
}

// ParseProgressFromLog extracts percentage progress, human-readable details, and [y/N] confirmation prompts
// from raw Jasna, curl, wget, ffmpeg, tqdm, [DRIVE_COPY], or rclone log lines (isolated per stage).
func ParseProgressFromLog(stage, rawText string) (progress float64, detail string, needsConfirm bool, confirmPrompt string) {
	return ParseTaskProgressFromLog(stage, "run", "none", rawText)
}

// ParseTaskProgressFromLog extracts stage-aware task progress, using mode and upscale settings
// to compute smooth monotonic progress across multi-phase `processing` sub-stages.
func ParseTaskProgressFromLog(stage, mode, upscale, rawText string) (progress float64, detail string, needsConfirm bool, confirmPrompt string) {
	if stage == "succeeded" {
		return 100, "全部阶段已完成", false, ""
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

	stageSlice := extractStageSlice(stage, rawText)
	if stage == "processing" {
		p, d := parseProcessingProgress(mode, upscale, stageSlice)
		return p, d, needsConfirm, confirmPrompt
	}

	lines := splitCleanedLines(stageSlice)

	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if m := reDriveCopy.FindStringSubmatch(line); len(m) == 3 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				return clampPct(v), strings.TrimSpace(m[2]), needsConfirm, confirmPrompt
			}
		}
		if m := reRcloneDetailed.FindStringSubmatch(line); len(m) >= 3 {
			if v, err := strconv.ParseFloat(m[2], 64); err == nil {
				progress = clampPct(v)
			}
			parts := []string{"已上传 " + strings.TrimSpace(m[1])}
			if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
				parts = append(parts, "速度 "+strings.TrimSpace(m[3]))
			}
			if len(m) >= 5 && strings.TrimSpace(m[4]) != "" {
				parts = append(parts, "ETA "+strings.TrimSpace(m[4]))
			}
			return progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := reRclonePct.FindStringSubmatch(line); len(m) >= 2 {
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
			return progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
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
				return progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
			}
			if received != "0" {
				return 0, "已下载 " + received + " | 速度 " + speed + "/s", needsConfirm, confirmPrompt
			}
		}
		if m := rePercentBracket.FindStringSubmatch(line); len(m) >= 2 {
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
			return progress, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := reWgetPct.FindStringSubmatch(line); len(m) == 4 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				progress = clampPct(v)
			}
			spd := strings.TrimSpace(m[2])
			eta := strings.TrimSpace(m[3])
			return progress, fmt.Sprintf("下载 %s%% | 速度 %s | 剩余 %s", m[1], spd, eta), needsConfirm, confirmPrompt
		}
		if m := reFrameRatio.FindStringSubmatch(line); len(m) == 3 {
			cur, err1 := strconv.ParseFloat(m[1], 64)
			tot, err2 := strconv.ParseFloat(m[2], 64)
			if err1 == nil && err2 == nil && tot > 0 {
				progress = clampPct((cur / tot) * 100)
				detail = fmt.Sprintf("帧 %s/%s", m[1], m[2])
				return progress, detail, needsConfirm, confirmPrompt
			}
		}
		if m := reFFmpegStat.FindStringSubmatch(line); len(m) >= 4 {
			parts := []string{"编码中 frame " + m[1], m[2] + " fps", m[3]}
			if len(m) >= 5 && strings.TrimSpace(m[4]) != "" {
				parts = append(parts, strings.TrimSpace(m[4]))
			}
			return 0, strings.Join(parts, " | "), needsConfirm, confirmPrompt
		}
		if m := reGenericPct.FindStringSubmatch(line); len(m) == 2 {
			if !strings.Contains(line, "% Total") && !strings.Contains(line, "% Received") {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && v <= 100 {
					progress = clampPct(v)
					detail = line
					if len(detail) > 90 {
						detail = detail[:90]
					}
					return progress, detail, needsConfirm, confirmPrompt
				}
			}
		}
	}

	switch stage {
	case "downloading":
		if strings.Contains(stageSlice, "校验视频流") {
			return 99, "下载完成，正在校验视频流...", needsConfirm, confirmPrompt
		}
		return 0, "正在连接下载源...", needsConfirm, confirmPrompt
	case "activating":
		return 10, "正在校验在线激活状态...", needsConfirm, confirmPrompt
	case "uploading":
		if strings.Contains(stageSlice, "MD5") || strings.Contains(stageSlice, "SHA256") {
			return 99, "传输完成，正在校验文件哈希...", needsConfirm, confirmPrompt
		}
		if strings.Contains(stageSlice, "重命名后缀为 .bin") {
			return 2, "已重命名为 .bin，正在连接 Google Drive...", needsConfirm, confirmPrompt
		}
		return 0, "正在准备上传至 Google Drive...", needsConfirm, confirmPrompt
	}
	return 0, "", needsConfirm, confirmPrompt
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
			{key: "restore", label: "AI 推理修复", start: 10, end: 65},
			{key: "upscale", label: "超分增强", start: 65, end: 88},
			{key: "export", label: "编码导出", start: 88, end: 99},
		}
	}
	return []subStageWeight{
		{key: "detect", label: "检测扫描", start: 0, end: 15},
		{key: "restore", label: "AI 推理修复", start: 15, end: 85},
		{key: "export", label: "编码导出", start: 85, end: 99},
	}
}

func isExportKeyword(low string) bool {
	if strings.Contains(low, "vae_encoder") ||
		strings.Contains(low, "vae-encoder") ||
		strings.Contains(low, "vae_decoder") ||
		strings.Contains(low, "vae-decoder") ||
		strings.Contains(low, "latent") ||
		strings.Contains(low, "post-export") ||
		strings.Contains(low, "export.ok") ||
		strings.Contains(low, "encoder_settings") ||
		strings.Contains(low, "nvenc") ||
		strings.Contains(low, "--codec") {
		return false
	}
	return strings.Contains(low, "exporting") ||
		strings.Contains(low, "export video") ||
		strings.Contains(low, "muxing") ||
		strings.Contains(low, "mux") ||
		strings.Contains(low, "encoding video") ||
		strings.Contains(low, "writing output") ||
		strings.Contains(low, "finalizing") ||
		strings.Contains(low, "编码导出") ||
		strings.Contains(low, "导出视频")
}

func detectSubStageKey(line string, hasUpscale bool) string {
	low := strings.ToLower(line)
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
		strings.Contains(low, "step/s") ||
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
	if m := rePercentBracket.FindStringSubmatch(line); len(m) >= 2 {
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
	if m := reFrameRatio.FindStringSubmatch(line); len(m) == 3 {
		cur, err1 := strconv.ParseFloat(m[1], 64)
		tot, err2 := strconv.ParseFloat(m[2], 64)
		if err1 == nil && err2 == nil && tot > 0 {
			return clampPct((cur / tot) * 100), m[2], fmt.Sprintf("帧 %s/%s", m[1], m[2]), false, true
		}
	}
	if m := reFFmpegStat.FindStringSubmatch(line); len(m) >= 4 {
		parts := []string{"frame " + m[1], m[2] + " fps", m[3]}
		if len(m) >= 5 && strings.TrimSpace(m[4]) != "" {
			parts = append(parts, strings.TrimSpace(m[4]))
		}
		return 0, "", strings.Join(parts, " | "), true, true
	}
	if m := reGenericPct.FindStringSubmatch(line); len(m) == 2 {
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

func parseProcessingProgress(mode, upscale, stageSlice string) (float64, string) {
	weights := processingWeights(mode, upscale)
	hasUpscale := len(weights) == 4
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
	hasFFmpeg := false

	slotForKey := func(k string) int {
		for i, w := range weights {
			if w.key == k {
				return i
			}
		}
		return -1
	}

	for _, line := range lines {
		// 1. Check explicit N/M marker.
		if m := reExplicitStage.FindStringSubmatch(line); len(m) >= 3 {
			idx, err1 := strconv.Atoi(m[1])
			tot, err2 := strconv.Atoi(m[2])
			if err1 == nil && err2 == nil && idx >= 1 && tot >= idx && tot <= 10 {
				if idx != explicitIdx || tot != explicitTotal {
					explicitIdx = idx
					explicitTotal = tot
					curSubPct = 0
					subPeakPct = 0
					lastInfo = ""
					inTransition = false
				}
				if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
					explicitName = strings.TrimSpace(m[3])
				}
			}
		} else if m := reBracketStage.FindStringSubmatch(line); len(m) == 4 {
			idx, err1 := strconv.Atoi(m[1])
			tot, err2 := strconv.Atoi(m[2])
			hint := strings.TrimSpace(m[3])
			if err1 == nil && err2 == nil && idx >= 1 && tot >= idx && tot <= 10 && detectSubStageKey(hint, hasUpscale) != "" {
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

		// 2. Check semantic sub-stage name.
		if semKey := detectSubStageKey(line, hasUpscale); semKey != "" {
			if sIdx := slotForKey(semKey); sIdx > semanticSlot {
				semanticSlot = sIdx
			}
		}

		// 3. Extract progress bar or ffmpeg stats from this line.
		pct, totItems, info, isFFmpeg, ok := extractProcessingLineProgress(line)
		if !ok {
			continue
		}
		isStepProgress := strings.Contains(strings.ToLower(line), "step/s")
		if isStepProgress {
			if rIdx := slotForKey("restore"); rIdx >= 0 {
				semanticSlot = rIdx
				if barIdx > rIdx {
					barIdx = rIdx
				}
			}
		}
		if isFFmpeg {
			if len(weights)-1 > semanticSlot {
				semanticSlot = len(weights) - 1
			}
			hasFFmpeg = true
			lastInfo = info
			inTransition = false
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
			hasFFmpeg = false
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
			hasFFmpeg = false
		}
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
			return overall, fmt.Sprintf("子阶段 %d/%d %s已完成，准备进入下一阶段...", idx, totalStages, label)
		}
		overall := clampProcessingPct(segStart + (curSubPct/100.0)*(segEnd-segStart))
		detail := fmt.Sprintf("子阶段 %d/%d %s (%s)", idx, totalStages, label, formatSubPctLabel(curSubPct))
		if lastInfo != "" {
			detail += " | " + lastInfo
		}
		return overall, detail
	}

	if !hasBar && !hasFFmpeg {
		if semanticSlot > 0 && semanticSlot < len(weights) {
			w := weights[semanticSlot]
			return clampProcessingPct(w.start), fmt.Sprintf("子阶段 %d/%d %s | 正在准备...", semanticSlot+1, len(weights), w.label)
		}
		return 0, "正在加载模型与初始化推理..."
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

	if hasFFmpeg && !hasBar || (hasFFmpeg && curSlot == len(weights)-1 && lastInfo != "") {
		overall := clampProcessingPct(w.start)
		return overall, fmt.Sprintf("子阶段 %d/%d %s | %s", curSlot+1, totalStages, w.label, lastInfo)
	}

	// If previous bar reached 100% and a later semantic sub-stage has started without a bar yet:
	if inTransition && semanticSlot > barIdx {
		overall := clampProcessingPct(weights[semanticSlot].start)
		return overall, fmt.Sprintf("子阶段 %d/%d %s (0%%) | 正在初始化...", semanticSlot+1, totalStages, weights[semanticSlot].label)
	}

	if inTransition && curSlot < totalStages-1 {
		overall := clampProcessingPct(w.end)
		return overall, fmt.Sprintf("子阶段 %d/%d %s已完成，准备进入下一阶段...", curSlot+1, totalStages, w.label)
	}

	overall := clampProcessingPct(w.start + (curSubPct/100.0)*(w.end-w.start))
	detail := fmt.Sprintf("子阶段 %d/%d %s (%s)", curSlot+1, totalStages, w.label, formatSubPctLabel(curSubPct))
	if lastInfo != "" {
		detail += " | " + lastInfo
	}
	return overall, detail
}

func clampProcessingPct(v float64) float64 {
	c := clampPct(v)
	if c > 99 {
		return 99
	}
	return c
}

// BuildTaskStages builds the ordered stage steps (downloading -> activating -> processing -> uploading)
// with completion state and per-stage progress details for a Jasna task.
func BuildTaskStages(t *TaskStatus, rawTail string) []StageStep {
	if t == nil {
		return nil
	}
	var steps []StageStep
	if t.InputSource == "url" {
		steps = append(steps, StageStep{Key: "downloading", Label: "下载视频"})
	}
	hasActualActivation := false
	if strings.Contains(rawTail, stageMarkerPrefix+"activating] ===") {
		if strings.TrimSpace(extractStageSlice("activating", rawTail)) != "" {
			hasActualActivation = true
		}
	}
	includeActivating := t.Stage == "activating" ||
		t.LastStage == "activating" ||
		hasActualActivation
	if t.Mode == "run" && strings.HasPrefix(t.Model, "ltx") && includeActivating {
		steps = append(steps, StageStep{Key: "activating", Label: "在线激活"})
	}
	procLabel := "推理编码"
	if t.Mode == "trial" {
		procLabel = "试用测速"
	}
	steps = append(steps, StageStep{Key: "processing", Label: procLabel})
	if t.AutoUpload && t.Mode == "run" {
		steps = append(steps, StageStep{Key: "uploading", Label: "上传 GD"})
	}

	if t.Stage == "succeeded" {
		for i := range steps {
			steps[i].Status = "done"
			steps[i].Progress = 100
		}
		return steps
	}
	if t.Stage == "queued" {
		for i := range steps {
			steps[i].Status = "pending"
			steps[i].Progress = 0
		}
		return steps
	}

	curKey := t.Stage
	isFailed := t.Stage == "failed" || t.Stage == "cancelled"
	if isFailed {
		if t.LastStage != "" {
			curKey = t.LastStage
		} else if len(steps) > 0 {
			curKey = steps[0].Key
		} else {
			curKey = "processing"
		}
	}

	curIdx := -1
	for i, s := range steps {
		if s.Key == curKey {
			curIdx = i
			break
		}
	}
	if curIdx < 0 {
		// e.g. task had retry-upload triggered even though auto_upload was originally false,
		// or stage wasn't matched directly.
		if curKey == "uploading" {
			steps = append(steps, StageStep{Key: "uploading", Label: "上传 GD"})
			curIdx = len(steps) - 1
		} else {
			curIdx = 0
		}
	}

	for i := range steps {
		if i < curIdx {
			steps[i].Status = "done"
			steps[i].Progress = 100
		} else if i == curIdx {
			if isFailed {
				steps[i].Status = "failed"
				if rawTail != "" {
					p, d, _, _ := ParseTaskProgressFromLog(steps[i].Key, t.Mode, t.Upscale, rawTail)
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
				steps[i].Progress = t.Progress
				steps[i].Detail = t.ProgressText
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
