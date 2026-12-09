package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const officialVerifiedWeightsFilename = ".official-verified.json"

var (
	reMissingLTXHeader = regexp.MustCompile(`(?i)LTX model files (?:missing|need updating) in [^:]+:\s*([^\r\n]+)`)
	reEncWeightToken   = regexp.MustCompile(`[A-Za-z0-9._-]+\.safetensors\.enc`)
	reOfficialTqdmPct  = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*%\|[^|\r\n]*\|(.*)$`)

	ltxCreateDummyVideoFn       = createDummyPreDownloadVideo
	ltxRunOfficialPreDownloadFn = runOfficialJasnaPreDownloadPTY
)

type OfficialWeightDownloadOptions struct {
	JasnaRoot            string
	JasnaVersion         string
	Model                string
	LTXFast              bool
	LTXVAEEncoder        string
	LTXVAEDecoder        string
	WeightDownloadMethod string
	HTTPProxy            string
	HTTPSProxy           string
	NoProxy              string
}

type officialVerifiedWeightFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type officialVerifiedWeightsMeta struct {
	JasnaVersion  string                       `json:"jasna_version"`
	Model         string                       `json:"model"`
	LTXFast       bool                         `json:"ltx_fast"`
	LTXVAEEncoder string                       `json:"ltx_vae_encoder"`
	LTXVAEDecoder string                       `json:"ltx_vae_decoder"`
	Files         []officialVerifiedWeightFile `json:"files"`
	VerifiedAt    string                       `json:"verified_at"`
}

type LTXWeightInspectResult struct {
	Model                string   `json:"model"`
	Branch               string   `json:"branch"`
	Required             bool     `json:"required"`
	Ready                bool     `json:"ready"`
	FromOfficialManifest bool     `json:"from_official_manifest,omitempty"`
	RequiredFiles        []string `json:"required_files,omitempty"`
	PresentFiles         []string `json:"present_files,omitempty"`
	MissingFiles         []string `json:"missing_files,omitempty"`
	PartialFiles         []string `json:"partial_files,omitempty"`
	TotalBytes           int64    `json:"total_bytes"`
}

func normalizePreDownloadVAEChoice(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "auto"
	}
	return s
}

func resolveLTXWeightBranch(jasnaVersion string) string {
	ver := strings.TrimLeft(strings.TrimSpace(jasnaVersion), "vV")
	if ver == "" {
		return "0.13.0"
	}
	parts := strings.Split(ver, ".")
	if len(parts) < 2 {
		return "0.13.0"
	}
	maj, err1 := strconv.Atoi(parts[0])
	minRaw := parts[1]
	for i, r := range minRaw {
		if r < '0' || r > '9' {
			minRaw = minRaw[:i]
			break
		}
	}
	min, err2 := strconv.Atoi(minRaw)
	if err1 != nil || err2 != nil {
		return "0.13.0"
	}
	if maj == 0 && min == 12 {
		return "0.12.1"
	}
	if maj == 0 && min > 0 && min <= 11 {
		return "main"
	}
	return "0.13.0"
}

func requiredLTXWeightFiles(jasnaVersion, model string, ltxFast bool, vaeEncoder, vaeDecoder string) []string {
	m := strings.ToLower(strings.TrimSpace(model))
	if !strings.HasPrefix(m, "ltx") {
		return nil
	}
	branch := resolveLTXWeightBranch(jasnaVersion)
	quant := "int8"
	if ltxFast {
		quant = "nvfp4"
	}
	alpha := "alpha2"
	if branch == "0.12.1" || branch == "main" {
		alpha = "alpha1"
	}

	var mainFile string
	switch m {
	case "ltx-basic":
		mainFile = "ltx-restore-alpha1-distill1-" + quant + ".safetensors.enc"
	case "ltx":
		mainFile = "ltx-restore-" + alpha + "-distill2-" + quant + ".safetensors.enc"
	case "ltx-4step":
		mainFile = "ltx-restore-" + alpha + "-distill4-" + quant + ".safetensors.enc"
	case "ltx-8step":
		mainFile = "ltx-restore-alpha1-distill8-" + quant + ".safetensors.enc"
	case "ltx-undistilled":
		mainFile = "ltx-restore-alpha1-" + quant + ".safetensors.enc"
	default:
		return nil
	}

	files := []string{mainFile, "vae.safetensors.enc"}

	enc := strings.ToLower(strings.TrimSpace(vaeEncoder))
	switch enc {
	case "half":
		files = append(files, "vae-encoder-half.safetensors.enc")
	case "max":
		files = append(files, "vae-encoder-max.safetensors.enc")
	case "", "auto":
		if m == "ltx-basic" {
			files = append(files, "vae-encoder-half.safetensors.enc")
		}
	}

	dec := strings.ToLower(strings.TrimSpace(vaeDecoder))
	switch dec {
	case "full":
		files = append(files, "vae-decoder-full.safetensors.enc")
	case "half":
		files = append(files, "vae-decoder-half.safetensors.enc")
	case "max":
		files = append(files, "vae-decoder-max.safetensors.enc")
	case "", "auto":
		if m == "ltx-basic" {
			files = append(files, "vae-decoder-max.safetensors.enc")
		} else {
			files = append(files, "vae-decoder-full.safetensors.enc")
		}
	}

	seen := make(map[string]struct{}, len(files))
	deduped := make([]string, 0, len(files))
	for _, f := range files {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		deduped = append(deduped, f)
	}
	return deduped
}

func parseMissingLTXWeightsFromOutput(combined string) []string {
	matches := reMissingLTXHeader.FindAllStringSubmatch(combined, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		line := m[1]
		if idx := strings.Index(line, "Run jasna"); idx >= 0 {
			line = line[:idx]
		}
		for _, tok := range reEncWeightToken.FindAllString(line, -1) {
			if _, ok := seen[tok]; ok {
				continue
			}
			seen[tok] = struct{}{}
			out = append(out, tok)
		}
	}
	return out
}

func readWeightSidecarSize(p string) int64 {
	raw, err := os.ReadFile(p + ".size")
	if err != nil {
		return 0
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func writeWeightSidecarSize(p string, sz int64) {
	if sz <= 0 {
		return
	}
	_ = writeFileAtomic(p+".size", []byte(strconv.FormatInt(sz, 10)+"\n"), 0o644)
}

func validWeightFileSize(p string, expectedSize int64) bool {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return false
	}
	if expectedSize > 0 {
		return info.Size() == expectedSize
	}
	if sidecar := readWeightSidecarSize(p); sidecar > 0 {
		return info.Size() == sidecar
	}
	return info.Size() > 1024*1024
}

func linkOrCopyWeightFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if absSrc, err := filepath.Abs(src); err == nil {
		src = absSrc
	}
	if absDst, err := filepath.Abs(dst); err == nil {
		dst = absDst
	}
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	_ = os.Remove(dst)
	if err := os.Symlink(src, dst); err == nil {
		return nil
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.CopyBuffer(out, in, make([]byte, 1024*1024)); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func acquireLTXWeightsLock(ctx context.Context, jasnaRoot string) (*os.File, error) {
	locksDir := filepath.Join(jasnaRoot, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(locksDir, "ltx-weights.lock")
	for {
		if cancelRequested.Load() || ctx.Err() != nil {
			return nil, errors.New("用户手动取消")
		}
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := flockFile(f, true, true); err == nil {
			return f, nil
		}
		_ = f.Close()
		if !sleepInterruptible(ctx, 500*time.Millisecond, nil) {
			return nil, errors.New("用户手动取消")
		}
	}
}

func resolveCurrentReleaseTarget(jasnaRoot string) string {
	curPath := filepath.Join(jasnaRoot, "current")
	if resolved, err := filepath.EvalSymlinks(curPath); err == nil && strings.TrimSpace(resolved) != "" {
		return resolved
	}
	return curPath
}

func hasPendingPartFiles(dirs ...string) []string {
	seen := make(map[string]struct{})
	var partial []string
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".safetensors.enc.part") {
				continue
			}
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				base := strings.TrimSuffix(e.Name(), ".part")
				if _, ok := seen[base]; !ok {
					seen[base] = struct{}{}
					partial = append(partial, base)
				}
			}
		}
	}
	sort.Strings(partial)
	return partial
}

func verifyOfficialManifestWeights(sharedDir, curTarget, ver, model string, ltxFast bool, vaeEncoder, vaeDecoder string) (*officialVerifiedWeightsMeta, []string, int64, bool) {
	metaPath := filepath.Join(sharedDir, officialVerifiedWeightsFilename)
	var meta officialVerifiedWeightsMeta
	if err := loadJSON(metaPath, &meta); err != nil || len(meta.Files) == 0 {
		return nil, nil, 0, false
	}
	if !strings.EqualFold(strings.TrimSpace(meta.Model), strings.TrimSpace(model)) {
		return nil, nil, 0, false
	}
	if meta.LTXFast != ltxFast {
		return nil, nil, 0, false
	}
	if normalizePreDownloadVAEChoice(meta.LTXVAEEncoder) != normalizePreDownloadVAEChoice(vaeEncoder) ||
		normalizePreDownloadVAEChoice(meta.LTXVAEDecoder) != normalizePreDownloadVAEChoice(vaeDecoder) {
		return nil, nil, 0, false
	}
	normReqVer := strings.TrimLeft(strings.TrimSpace(ver), "vV")
	normMetaVer := strings.TrimLeft(strings.TrimSpace(meta.JasnaVersion), "vV")
	if normReqVer != "" && normMetaVer != "" && normReqVer != normMetaVer {
		return nil, nil, 0, false
	}
	curWeightsDir := ""
	if strings.TrimSpace(curTarget) != "" {
		curWeightsDir = filepath.Join(curTarget, "model_weights", "ltx-restore")
	}
	if len(hasPendingPartFiles(sharedDir, curWeightsDir)) > 0 {
		return nil, nil, 0, false
	}

	present := make([]string, 0, len(meta.Files))
	var totalBytes int64
	for _, wf := range meta.Files {
		if strings.TrimSpace(wf.Name) == "" || wf.Size <= 0 {
			return nil, nil, 0, false
		}
		sharedPath := filepath.Join(sharedDir, wf.Name)
		ok := validWeightFileSize(sharedPath, wf.Size)
		if !ok && curWeightsDir != "" {
			ok = validWeightFileSize(filepath.Join(curWeightsDir, wf.Name), wf.Size)
		}
		if !ok {
			return nil, nil, 0, false
		}
		present = append(present, wf.Name)
		totalBytes += wf.Size
	}
	return &meta, present, totalBytes, true
}

func inspectLTXWeights(jasnaRoot, jasnaVersion, model string, ltxFast bool, vaeEncoder, vaeDecoder string) LTXWeightInspectResult {
	resolvedModel := strings.TrimSpace(model)
	if resolvedModel == "" {
		resolvedModel = "ltx-undistilled"
	}
	if !strings.HasPrefix(strings.ToLower(resolvedModel), "ltx") {
		return LTXWeightInspectResult{
			Model:    resolvedModel,
			Required: false,
			Ready:    true,
		}
	}
	ver := strings.TrimSpace(jasnaVersion)
	if ver == "" && strings.TrimSpace(jasnaRoot) != "" {
		ver = extractVersionFromCurrentLink(jasnaRoot)
	}
	branch := resolveLTXWeightBranch(ver)
	sharedDir := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch)
	curTarget := ""
	if strings.TrimSpace(jasnaRoot) != "" && deployCheckExecFn(filepath.Join(jasnaRoot, "current", "jasna")) {
		curTarget = resolveCurrentReleaseTarget(jasnaRoot)
	}

	if _, present, totalBytes, ok := verifyOfficialManifestWeights(sharedDir, curTarget, ver, resolvedModel, ltxFast, vaeEncoder, vaeDecoder); ok {
		return LTXWeightInspectResult{
			Model:                resolvedModel,
			Branch:               branch,
			Required:             true,
			Ready:                true,
			FromOfficialManifest: true,
			RequiredFiles:        append([]string(nil), present...),
			PresentFiles:         present,
			TotalBytes:           totalBytes,
		}
	}

	files := requiredLTXWeightFiles(ver, resolvedModel, ltxFast, vaeEncoder, vaeDecoder)
	res := LTXWeightInspectResult{
		Model:         resolvedModel,
		Branch:        branch,
		Required:      true,
		RequiredFiles: files,
	}
	if len(files) == 0 {
		res.Ready = true
		return res
	}

	curWeightsDir := ""
	if curTarget != "" {
		curWeightsDir = filepath.Join(curTarget, "model_weights", "ltx-restore")
	}

	for _, filename := range files {
		cachePath := filepath.Join(sharedDir, filename)
		expSize := readWeightSidecarSize(cachePath)
		foundPath := ""
		if curWeightsDir != "" {
			cand := filepath.Join(curWeightsDir, filename)
			if validWeightFileSize(cand, expSize) {
				foundPath = cand
			}
		}
		if foundPath == "" && validWeightFileSize(cachePath, expSize) {
			foundPath = cachePath
		}
		if foundPath == "" {
			candidates, _ := filepath.Glob(filepath.Join(jasnaRoot, "releases", "*", "model_weights", "ltx-restore", filename))
			for _, cand := range candidates {
				linfo, err := os.Lstat(cand)
				if err != nil || linfo.IsDir() || (linfo.Mode()&os.ModeSymlink != 0) {
					continue
				}
				if validWeightFileSize(cand, expSize) {
					foundPath = cand
					break
				}
			}
		}

		if foundPath != "" {
			res.PresentFiles = append(res.PresentFiles, filename)
			if info, err := os.Stat(foundPath); err == nil && !info.IsDir() {
				res.TotalBytes += info.Size()
			}
		} else {
			res.MissingFiles = append(res.MissingFiles, filename)
			for _, pDir := range []string{sharedDir, curWeightsDir} {
				if pDir == "" {
					continue
				}
				partPath := filepath.Join(pDir, filename+".part")
				if st, err := os.Stat(partPath); err == nil && !st.IsDir() && st.Size() > 0 {
					res.PartialFiles = append(res.PartialFiles, filename)
					break
				}
			}
		}
	}
	res.Ready = len(res.MissingFiles) == 0
	return res
}

func seedSharedLTXWeightsFromExisting(jasnaRoot, curTarget, sharedWeightDir string) {
	if strings.TrimSpace(jasnaRoot) == "" || strings.TrimSpace(sharedWeightDir) == "" {
		return
	}
	if err := os.MkdirAll(sharedWeightDir, 0o755); err != nil {
		return
	}
	var sourceDirs []string
	if strings.TrimSpace(curTarget) != "" {
		sourceDirs = append(sourceDirs, filepath.Join(curTarget, "model_weights", "ltx-restore"))
	}
	if relDirs, err := filepath.Glob(filepath.Join(jasnaRoot, "releases", "*", "model_weights", "ltx-restore")); err == nil {
		sourceDirs = append(sourceDirs, relDirs...)
	}
	for _, dir := range sourceDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".safetensors.enc") {
				continue
			}
			src := filepath.Join(dir, e.Name())
			linfo, err := os.Lstat(src)
			if err != nil || linfo.IsDir() || (linfo.Mode()&os.ModeSymlink != 0) || linfo.Size() <= 1024*1024 {
				continue
			}
			dst := filepath.Join(sharedWeightDir, e.Name())
			if st, err := os.Stat(dst); err == nil && !st.IsDir() && st.Size() > 1024*1024 {
				continue
			}
			_ = linkOrCopyWeightFile(src, dst)
		}
	}
}

func buildJasnaEnvForPreDownload(jasnaRoot, tmpXDGConfigDir, httpProxy, httpsProxy, noProxy string) []string {
	stripNvidiaLD := fileExists("/usr/lib64-nvidia/libcuda.so.1") && hasStdLibcuda()
	hasHTTP := strings.TrimSpace(httpProxy) != ""
	hasHTTPS := strings.TrimSpace(httpsProxy) != ""
	hasNoProxy := strings.TrimSpace(noProxy) != ""

	env := make([]string, 0, len(os.Environ())+8)
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case "PYTHONPATH", "PYTHONHOME", "LD_PRELOAD", "XDG_CONFIG_HOME", "JASNA_LICENSE_CODE", "CUDA_VISIBLE_DEVICES":
			continue
		case "HTTP_PROXY", "http_proxy":
			if hasHTTP {
				continue
			}
		case "HTTPS_PROXY", "https_proxy":
			if hasHTTPS {
				continue
			}
		case "NO_PROXY", "no_proxy":
			if hasNoProxy {
				continue
			}
		case "LD_LIBRARY_PATH":
			if stripNvidiaLD && strings.Contains(v, "/usr/lib64-nvidia") {
				continue
			}
		}
		env = append(env, entry)
	}
	// Always isolate XDG_CONFIG_HOME to an empty directory so official jasna stops at
	// check_ltx_license() immediately after ensure_ltx_model() without touching real activation state.
	env = append(env, "XDG_CONFIG_HOME="+tmpXDGConfigDir)
	if hasHTTP {
		hp := strings.TrimSpace(httpProxy)
		env = append(env, "HTTP_PROXY="+hp, "http_proxy="+hp)
	}
	if hasHTTPS {
		hsp := strings.TrimSpace(httpsProxy)
		env = append(env, "HTTPS_PROXY="+hsp, "https_proxy="+hsp)
	}
	if hasNoProxy {
		np := strings.TrimSpace(noProxy)
		env = append(env, "NO_PROXY="+np, "no_proxy="+np)
	}
	return env
}

func createDummyPreDownloadVideo(jasnaRoot, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	ffmpegBin := filepath.Join(jasnaRoot, "current", "tools", "ffmpeg")
	if !isExecFile(ffmpegBin) {
		lp, err := exec.LookPath("ffmpeg")
		if err != nil {
			return errors.New("未找到 ffmpeg，无法生成权重预下载探测视频")
		}
		ffmpegBin = lp
	}
	codecs := []string{"mpeg4", "libx264", "hevc_nvenc"}
	var lastErr error
	var lastOut string
	for _, codec := range codecs {
		cmd := exec.Command(ffmpegBin,
			"-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c=black:s=320x240:d=0.12:r=25",
			"-c:v", codec, "-pix_fmt", "yuv420p", "-y", dstPath,
		)
		out, err := cmd.CombinedOutput()
		if err == nil && fileExists(dstPath) {
			return nil
		}
		lastErr = err
		lastOut = strings.TrimSpace(string(out))
	}
	if lastOut != "" {
		return fmt.Errorf("生成权重预下载辅助视频失败: %v (%s)", lastErr, lastOut)
	}
	return fmt.Errorf("生成权重预下载辅助视频失败: %w", lastErr)
}

func parseOfficialTqdmDownloadLine(line string) (pct float64, detail string, ok bool) {
	cleaned := strings.TrimSpace(line)
	if cleaned == "" {
		return 0, "", false
	}
	m := reOfficialTqdmPct.FindStringSubmatch(cleaned)
	if len(m) != 3 {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v < 0 || v > 100 {
		return 0, "", false
	}
	tail := strings.TrimSpace(m[2])
	if tail == "" {
		return v, fmt.Sprintf("%.1f%%", v), true
	}
	if brStart := strings.Index(tail, "["); brStart >= 0 {
		if brEnd := strings.Index(tail[brStart+1:], "]"); brEnd >= 0 {
			sizePart := strings.TrimSpace(tail[:brStart])
			ratePart := strings.TrimSpace(tail[brStart+1 : brStart+1+brEnd])
			var parts []string
			if sizePart != "" {
				parts = append(parts, sizePart)
			}
			if ratePart != "" {
				parts = append(parts, ratePart)
			}
			if len(parts) > 0 {
				return v, strings.Join(parts, " | "), true
			}
		}
	}
	return v, tail, true
}

var ltxSubprocessStallTimeout = 90 * time.Second

func withStallWatchdog(parent context.Context, stallTimeout time.Duration) (ctx context.Context, touch func(), stalled func() bool, cleanup func()) {
	if parent == nil {
		parent = context.Background()
	}
	if stallTimeout <= 0 {
		return parent, func() {}, func() bool { return false }, func() {}
	}
	wCtx, cancel := context.WithCancel(parent)
	var didStall atomic.Bool
	pingCh := make(chan struct{}, 1)
	doneCh := make(chan struct{})

	go func() {
		defer close(doneCh)
		timer := time.NewTimer(stallTimeout)
		defer timer.Stop()
		for {
			select {
			case <-wCtx.Done():
				return
			case <-pingCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(stallTimeout)
			case <-timer.C:
				didStall.Store(true)
				cancel()
				return
			}
		}
	}()

	touchFn := func() {
		select {
		case pingCh <- struct{}{}:
		default:
		}
	}
	stalledFn := func() bool {
		return didStall.Load()
	}
	cleanupFn := func() {
		cancel()
		<-doneCh
	}
	return wCtx, touchFn, stalledFn, cleanupFn
}

func runOfficialJasnaPreDownloadPTY(
	ctx context.Context,
	curDir, jasnaBin string,
	args, env []string,
	logBoth func(string),
	onProgress func(float64, string),
) ([]string, string, int, error) {
	watchCtx, touch, stalled, cleanup := withStallWatchdog(ctx, ltxSubprocessStallTimeout)
	defer cleanup()

	cmd := exec.CommandContext(watchCtx, jasnaBin, args...)
	cmd.Dir = curDir
	cmd.Env = env
	configureProcessGroupKill(cmd)

	var lastProgressLogAt time.Time
	lastLoggedPct := -1.0
	onLine := func(txt string, sep byte) {
		touch()
		if pct, detail, ok := parseOfficialTqdmDownloadLine(txt); ok {
			if onProgress != nil {
				onProgress(pct, detail)
			}
			if logBoth != nil && (lastProgressLogAt.IsZero() || time.Since(lastProgressLogAt) >= 1500*time.Millisecond || (pct >= 100 && lastLoggedPct < 100)) {
				lastProgressLogAt = time.Now()
				lastLoggedPct = pct
				logBoth(fmt.Sprintf("%.1f%%|官方权重下载 %s", pct, detail))
			}
			return
		}
		if sep == '\n' {
			clean := strings.TrimSpace(txt)
			if clean != "" && logBoth != nil {
				logBoth(clean)
			}
		}
	}

	lines, combined, rc, runErr := streamProcessWithPTY(cmd, true, onLine, logBoth)
	if stalled() {
		return lines, combined, rc, errors.New("模型权重下载长时间无响应（可能因网络断开导致连接卡住），已自动终止；请检查网络后点击重试继续断点续传")
	}
	return lines, combined, rc, runErr
}

func pickMostRelevantErrorLine(combined string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(combined, "\r\n", "\n"), "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		s := strings.TrimSpace(lines[i])
		if s == "" {
			continue
		}
		low := strings.ToLower(s)
		if strings.Contains(low, "error:") ||
			strings.Contains(low, "could not download") ||
			strings.Contains(low, "checksum mismatch") ||
			strings.Contains(low, "is corrupted") ||
			strings.Contains(low, "ltx can't use") ||
			strings.Contains(low, "needs an rtx 50") ||
			strings.Contains(low, "unsigned or modified") ||
			strings.Contains(low, "unsafe jasna") ||
			strings.Contains(low, "no space left") {
			return truncateStr(s, 300)
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		s := strings.TrimSpace(lines[i])
		if s != "" {
			return truncateStr(s, 300)
		}
	}
	return ""
}

func collectCompletedWeightFiles(sharedWeightDir string) ([]officialVerifiedWeightFile, []string) {
	entries, err := os.ReadDir(sharedWeightDir)
	if err != nil {
		return nil, nil
	}
	var files []officialVerifiedWeightFile
	var partNames []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".safetensors.enc.part") {
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				partNames = append(partNames, name)
			}
			continue
		}
		if strings.HasSuffix(name, ".safetensors.enc") {
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				files = append(files, officialVerifiedWeightFile{Name: name, Size: info.Size()})
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	sort.Strings(partNames)
	return files, partNames
}

func classifyOfficialPreDownloadOutcome(combined string, rc int, sharedWeightDir string) ([]officialVerifiedWeightFile, error) {
	if cancelRequested.Load() {
		return nil, errors.New("用户手动取消")
	}
	low := strings.ToLower(combined)

	explicitFailPatterns := []string{
		"could not download",
		"checksum mismatch",
		"is corrupted",
		"ltx can't use",
		"needs an rtx 50",
		"run jasna in a terminal to download",
		"unsigned or modified jasna runtime",
		"unsafe jasna launch environment",
		"no space left on device",
		"failed to open",
		"traceback (most recent call last)",
	}
	for _, pat := range explicitFailPatterns {
		if strings.Contains(low, pat) {
			summary := pickMostRelevantErrorLine(combined)
			if summary == "" {
				summary = pat
			}
			return nil, fmt.Errorf("官方 Jasna 模型权重预下载失败: %s", summary)
		}
	}

	isActivationBoundary := rc == 0 ||
		strings.Contains(low, "no activation") ||
		strings.Contains(low, "activate jasna") ||
		strings.Contains(low, "license code") ||
		strings.Contains(low, "not activated") ||
		strings.Contains(low, "license") ||
		strings.Contains(low, "尚未激活") ||
		strings.Contains(low, "激活码")

	if !isActivationBoundary {
		summary := pickMostRelevantErrorLine(combined)
		if summary == "" {
			summary = fmt.Sprintf("官方 Jasna 进程异常退出 (退出码 %d)", rc)
		}
		return nil, fmt.Errorf("官方 Jasna 模型权重预下载失败: %s", summary)
	}

	files, parts := collectCompletedWeightFiles(sharedWeightDir)
	if len(parts) > 0 {
		return nil, fmt.Errorf("官方权重下载未完成，存在残留断点分片 (%s)，请重试下载", strings.Join(parts, ", "))
	}
	if len(files) == 0 {
		return nil, errors.New("官方程序未在权重目录生成有效 .safetensors.enc 文件，请查看部署日志")
	}
	return files, nil
}

func ensureLTXModelWeightsOfficial(
	ctx context.Context,
	opts OfficialWeightDownloadOptions,
	logBoth func(string),
	onProgress func(overallPct float64, detail string),
) (int, string, error) {
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = "ltx-undistilled"
	}
	if !strings.HasPrefix(strings.ToLower(model), "ltx") {
		return 0, "", nil
	}
	jasnaRoot := resolveJasnaRoot(opts.JasnaRoot)
	curDir := filepath.Join(jasnaRoot, "current")
	jasnaBin := filepath.Join(curDir, "jasna")
	if !deployCheckExecFn(jasnaBin) {
		return 0, "", fmt.Errorf("尚未检测到 Jasna 运行时 (%s)，请先完成「Jasna 运行时」安装阶段后再通过官方程序预下载模型权重", jasnaBin)
	}

	lockFile, err := acquireLTXWeightsLock(ctx, jasnaRoot)
	if err != nil {
		return 0, "", err
	}
	defer lockFile.Close()

	if err := ensureColabNvidiaLibs(logBoth); err != nil {
		return 0, "", err
	}

	curTarget := resolveCurrentReleaseTarget(jasnaRoot)
	ver := strings.TrimSpace(opts.JasnaVersion)
	if ver == "" {
		ver = extractVersionFromCurrentLink(jasnaRoot)
	}
	if ver == "" {
		if tag, _, ok := detectInstalledJasnaVersion(jasnaRoot); ok && tag != "" {
			ver = tag
		}
	}
	branch := resolveLTXWeightBranch(ver)
	sharedWeightDir := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch)
	if err := os.MkdirAll(sharedWeightDir, 0o755); err != nil {
		return 0, "", err
	}

	// Fast-path when already verified by an earlier official run on matching version/model/VAE options.
	inspectRes := inspectLTXWeights(jasnaRoot, ver, model, opts.LTXFast, opts.LTXVAEEncoder, opts.LTXVAEDecoder)
	if inspectRes.FromOfficialManifest && inspectRes.Ready {
		linkSharedLTXWeightsIntoRelease(jasnaRoot, curTarget, ver)
		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 已复用官方校验就绪的 LTX 模型权重（%d 个文件，模型: %s，分支: %s）", len(inspectRes.PresentFiles), model, branch))
		}
		if onProgress != nil {
			onProgress(100, fmt.Sprintf("已复用就绪权重 (%d 个文件)", len(inspectRes.PresentFiles)))
		}
		return len(inspectRes.PresentFiles), branch, nil
	}

	// Seed any pre-existing weights from releases/* into sharedWeightDir so official jasna skips re-downloading them.
	seedSharedLTXWeightsFromExisting(jasnaRoot, curTarget, sharedWeightDir)

	tmpDir, err := os.MkdirTemp("", "jasna-weights-predl-*")
	if err != nil {
		return 0, "", err
	}
	defer os.RemoveAll(tmpDir)

	tmpCfgDir := filepath.Join(tmpDir, "xdg-config")
	if err := os.MkdirAll(tmpCfgDir, 0o700); err != nil {
		return 0, "", err
	}
	dummyIn := filepath.Join(tmpDir, "predl_dummy.mp4")
	dummyOut := filepath.Join(tmpDir, "predl_dummy_out.mkv")
	dummyWork := filepath.Join(tmpDir, "work")
	if err := os.MkdirAll(dummyWork, 0o700); err != nil {
		return 0, "", err
	}
	if err := ltxCreateDummyVideoFn(jasnaRoot, dummyIn); err != nil {
		return 0, "", err
	}

	enc := normalizePreDownloadVAEChoice(opts.LTXVAEEncoder)
	dec := normalizePreDownloadVAEChoice(opts.LTXVAEDecoder)
	args := []string{
		"--input", dummyIn,
		"--output", dummyOut,
		"--device", "cuda:0",
		"--restoration-model-name", model,
		"--restoration-model-path", sharedWeightDir,
		"--codec", "hevc",
		"--cq", "20",
		"--working-directory", dummyWork,
		"--log-level", "info",
		"--ltx-vae-encoder", enc,
		"--ltx-vae-decoder", dec,
	}
	if opts.LTXFast {
		args = append(args, "--ltx-fast")
	}

	env := buildJasnaEnvForPreDownload(jasnaRoot, tmpCfgDir, opts.HTTPProxy, opts.HTTPSProxy, opts.NoProxy)
	method := normalizeWeightDownloadMethod(opts.WeightDownloadMethod)
	optsCopy := opts
	optsCopy.Model = model
	optsCopy.WeightDownloadMethod = method

	var files []officialVerifiedWeightFile
	var dlErr error
	if method == weightDownloadMethodOfficial {
		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 正在通过官方 Jasna 程序预下载 LTX 模型权重（模型: %s, 分支: %s）...", model, branch))
		}
		if onProgress != nil {
			onProgress(0, "正在启动官方 Jasna 校验并准备下载模型权重...")
		}
		_, combined, rc, runErr := ltxRunOfficialPreDownloadFn(ctx, curDir, jasnaBin, args, env, logBoth, onProgress)
		if cancelRequested.Load() || ctx.Err() != nil {
			return 0, "", errors.New("用户手动取消")
		}
		files, dlErr = finishOfficialPTYDownload(combined, rc, runErr, sharedWeightDir)
	} else {
		files, dlErr = runAcceleratedLTXPreDownload(
			ctx, method, curDir, jasnaBin, args, env, sharedWeightDir, ver, branch, optsCopy, logBoth, onProgress,
		)
	}
	if dlErr != nil {
		return 0, "", dlErr
	}

	for _, wf := range files {
		writeWeightSidecarSize(filepath.Join(sharedWeightDir, wf.Name), wf.Size)
	}
	meta := officialVerifiedWeightsMeta{
		JasnaVersion:  strings.TrimLeft(strings.TrimSpace(ver), "vV"),
		Model:         model,
		LTXFast:       opts.LTXFast,
		LTXVAEEncoder: enc,
		LTXVAEDecoder: dec,
		Files:         files,
		VerifiedAt:    utcNow(),
	}
	_ = saveJSONAtomic(filepath.Join(sharedWeightDir, officialVerifiedWeightsFilename), meta)
	linkSharedLTXWeightsIntoRelease(jasnaRoot, curTarget, ver)

	if logBoth != nil {
		logBoth(fmt.Sprintf("[jasna-studio] 官方 LTX 模型权重校验与预下载完成（共 %d 个文件，已关联到运行目录）", len(files)))
	}
	if onProgress != nil {
		onProgress(100, fmt.Sprintf("官方权重就绪 (%d 个文件)", len(files)))
	}
	return len(files), branch, nil
}

func ensureLTXModelWeights(ctx context.Context, m *TaskManifest, logBoth func(string)) error {
	if m == nil || strings.EqualFold(strings.TrimSpace(m.Mode), "trial") {
		return nil
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Model)), "ltx") {
		return nil
	}
	_, _, err := ensureLTXModelWeightsOfficial(ctx, OfficialWeightDownloadOptions{
		JasnaRoot:     m.JasnaRoot,
		Model:         m.Model,
		LTXFast:       m.LTXFast,
		LTXVAEEncoder: m.LTXVAEEncoder,
		LTXVAEDecoder: m.LTXVAEDecoder,
	}, logBoth, nil)
	return err
}

func hasAllLTXModelWeightsCached(m *TaskManifest) bool {
	if m == nil || strings.EqualFold(strings.TrimSpace(m.Mode), "trial") {
		return true
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Model)), "ltx") {
		return true
	}
	jasnaRoot := resolveJasnaRoot(m.JasnaRoot)
	ver := extractVersionFromCurrentLink(jasnaRoot)
	return inspectLTXWeights(jasnaRoot, ver, m.Model, m.LTXFast, m.LTXVAEEncoder, m.LTXVAEDecoder).Ready
}

func linkSharedLTXWeightsIntoRelease(jasnaRoot, releaseDir, tag string) {
	if strings.TrimSpace(jasnaRoot) == "" || strings.TrimSpace(releaseDir) == "" {
		return
	}
	branch := resolveLTXWeightBranch(tag)
	sharedDir := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch)
	entries, err := os.ReadDir(sharedDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".safetensors.enc") {
			continue
		}
		src := filepath.Join(sharedDir, e.Name())
		dst := filepath.Join(releaseDir, "model_weights", "ltx-restore", e.Name())
		_ = linkOrCopyWeightFile(src, dst)
	}
}
