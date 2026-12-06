package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ltxWeightMirrors = []string{
		"https://huggingface.co/Kruk2/ltx-restore/resolve",
		"https://hf-mirror.com/Kruk2/ltx-restore/resolve",
	}
	ltxWeightHTTPClient *http.Client
	reMissingLTXHeader  = regexp.MustCompile(`(?i)LTX model files missing in [^:]+:\s*([^\r\n]+)`)
	reEncWeightToken    = regexp.MustCompile(`[A-Za-z0-9._-]+\.safetensors\.enc`)
)

func hostMatchesNoProxy(host, noProxy string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || strings.TrimSpace(noProxy) == "" {
		return false
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil && parsedHost != "" {
		h = parsedHost
	}
	for _, rawEntry := range strings.Split(noProxy, ",") {
		entry := strings.ToLower(strings.TrimSpace(rawEntry))
		if entry == "" {
			continue
		}
		if entry == "*" {
			return true
		}
		if eh, _, err := net.SplitHostPort(entry); err == nil && eh != "" {
			entry = eh
		}
		if strings.Contains(entry, "/") {
			if ip := net.ParseIP(h); ip != nil {
				if _, ipNet, err := net.ParseCIDR(entry); err == nil && ipNet.Contains(ip) {
					return true
				}
			}
			continue
		}
		bare := strings.TrimPrefix(entry, ".")
		if bare == "" {
			continue
		}
		if h == bare || strings.HasSuffix(h, "."+bare) {
			return true
		}
	}
	return false
}

func newLTXWeightHTTPClient(httpProxy, httpsProxy, noProxy string) *http.Client {
	if ltxWeightHTTPClient != nil {
		return ltxWeightHTTPClient
	}
	hp := strings.TrimSpace(httpProxy)
	hsp := strings.TrimSpace(httpsProxy)
	np := strings.TrimSpace(noProxy)

	proxyFn := http.ProxyFromEnvironment
	if hp != "" || hsp != "" {
		var httpU, httpsU *url.URL
		if hp != "" {
			if u, err := url.Parse(hp); err == nil {
				httpU = u
			}
		}
		if hsp != "" {
			if u, err := url.Parse(hsp); err == nil {
				httpsU = u
			}
		}
		if httpU != nil || httpsU != nil {
			proxyFn = func(req *http.Request) (*url.URL, error) {
				if req == nil || req.URL == nil {
					return nil, nil
				}
				if np != "" && hostMatchesNoProxy(req.URL.Hostname(), np) {
					return nil, nil
				}
				if strings.EqualFold(req.URL.Scheme, "https") {
					if httpsU != nil {
						return httpsU, nil
					}
					return httpU, nil
				}
				if httpU != nil {
					return httpU, nil
				}
				return httpsU, nil
			}
		}
	}

	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 proxyFn,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       60 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("不允许重定向到非 HTTP/HTTPS 协议")
			}
			return nil
		},
	}
}

func getLTXWeightHTTPClient() *http.Client {
	return newLTXWeightHTTPClient("", "", "")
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

func fetchLTXWeightExpectedSize(ctx context.Context, client *http.Client, branch, filename string) int64 {
	if client == nil {
		client = getLTXWeightHTTPClient()
	}
	for _, mirror := range ltxWeightMirrors {
		base := strings.TrimRight(strings.TrimSpace(mirror), "/")
		if base == "" {
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		url := fmt.Sprintf("%s/%s/%s.manifest.json", base, branch, filename)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		var doc struct {
			Payload struct {
				Size int64 `json:"size"`
			} `json:"payload"`
		}
		if resp.StatusCode == http.StatusOK {
			_ = json.NewDecoder(resp.Body).Decode(&doc)
		}
		_ = resp.Body.Close()
		cancel()
		if doc.Payload.Size > 0 {
			return doc.Payload.Size
		}
	}
	return 0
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

func reuseCachedLTXWeight(jasnaRoot, curTarget, branch, filename string, expectedSize int64) (string, bool) {
	var targetPath string
	if strings.TrimSpace(curTarget) != "" {
		targetPath = filepath.Join(curTarget, "model_weights", "ltx-restore", filename)
		if validWeightFileSize(targetPath, expectedSize) {
			return targetPath, true
		}
	}
	cachePath := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch, filename)
	if validWeightFileSize(cachePath, expectedSize) {
		if targetPath != "" {
			if err := linkOrCopyWeightFile(cachePath, targetPath); err != nil {
				return "", false
			}
			return targetPath, true
		}
		return cachePath, true
	}

	candidates, _ := filepath.Glob(filepath.Join(jasnaRoot, "releases", "*", "model_weights", "ltx-restore", filename))
	for _, cand := range candidates {
		linfo, err := os.Lstat(cand)
		if err != nil || linfo.IsDir() || (linfo.Mode()&os.ModeSymlink != 0) {
			continue
		}
		if !validWeightFileSize(cand, expectedSize) {
			continue
		}
		if err := linkOrCopyWeightFile(cand, cachePath); err == nil && validWeightFileSize(cachePath, expectedSize) {
			if targetPath != "" {
				if err := linkOrCopyWeightFile(cachePath, targetPath); err != nil {
					return "", false
				}
				return targetPath, true
			}
			return cachePath, true
		}
		if targetPath != "" {
			if err := linkOrCopyWeightFile(cand, targetPath); err == nil {
				return targetPath, true
			}
		}
	}
	return "", false
}

func parseContentRangeTotal(hdr string) int64 {
	// Format: "bytes start-end/total"
	slash := strings.LastIndex(hdr, "/")
	if slash < 0 {
		return -1
	}
	rawTotal := strings.TrimSpace(hdr[slash+1:])
	if rawTotal == "" || rawTotal == "*" {
		return -1
	}
	v, err := strconv.ParseInt(rawTotal, 10, 64)
	if err != nil || v <= 0 {
		return -1
	}
	return v
}

type LTXWeightInspectResult struct {
	Model         string   `json:"model"`
	Branch        string   `json:"branch"`
	Required      bool     `json:"required"`
	Ready         bool     `json:"ready"`
	RequiredFiles []string `json:"required_files,omitempty"`
	PresentFiles  []string `json:"present_files,omitempty"`
	MissingFiles  []string `json:"missing_files,omitempty"`
	PartialFiles  []string `json:"partial_files,omitempty"`
	TotalBytes    int64    `json:"total_bytes"`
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

	curTarget := ""
	if strings.TrimSpace(jasnaRoot) != "" && isExecFile(filepath.Join(jasnaRoot, "current", "jasna")) {
		curTarget = resolveCurrentReleaseTarget(jasnaRoot)
	}

	for _, filename := range files {
		cachePath := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch, filename)
		expSize := readWeightSidecarSize(cachePath)
		foundPath := ""
		if curTarget != "" {
			cand := filepath.Join(curTarget, "model_weights", "ltx-restore", filename)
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
			partPath := cachePath + ".part"
			if st, err := os.Stat(partPath); err == nil && !st.IsDir() && st.Size() > 0 {
				res.PartialFiles = append(res.PartialFiles, filename)
			}
		}
	}
	res.Ready = len(res.MissingFiles) == 0
	return res
}

func downloadLTXWeightFileResumable(ctx context.Context, client *http.Client, branch, filename, dstPath string, expectedSize int64, logBoth func(string)) error {
	return downloadLTXWeightFileResumableWithProgress(ctx, client, branch, filename, dstPath, expectedSize, logBoth, nil)
}

func downloadLTXWeightFileResumableWithProgress(ctx context.Context, client *http.Client, branch, filename, dstPath string, expectedSize int64, logBoth func(string), onProgress func(filePct float64, written, total int64, speed float64)) error {
	if client == nil {
		client = getLTXWeightHTTPClient()
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	if validWeightFileSize(dstPath, expectedSize) {
		if onProgress != nil {
			var sz int64
			if st, err := os.Stat(dstPath); err == nil {
				sz = st.Size()
			}
			onProgress(100, sz, sz, 0)
		}
		return nil
	}

	partPath := dstPath + ".part"
	if st, err := os.Stat(partPath); err == nil {
		if st.IsDir() {
			_ = os.RemoveAll(partPath)
		} else if expectedSize > 0 && st.Size() > expectedSize {
			_ = os.Remove(partPath)
		} else if expectedSize > 0 && st.Size() == expectedSize {
			if err := os.Rename(partPath, dstPath); err != nil {
				return err
			}
			writeWeightSidecarSize(dstPath, expectedSize)
			if onProgress != nil {
				onProgress(100, expectedSize, expectedSize, 0)
			}
			return nil
		}
	}

	var lastErr error
	for _, mirror := range ltxWeightMirrors {
		base := strings.TrimRight(strings.TrimSpace(mirror), "/")
		if base == "" {
			continue
		}
		fileURL := fmt.Sprintf("%s/%s/%s", base, branch, filename)
		for attempt := 0; attempt < 3; attempt++ {
			if cancelRequested.Load() || ctx.Err() != nil {
				return errors.New("用户手动取消")
			}
			if attempt > 0 {
				if !sleepInterruptible(ctx, 2*time.Second, nil) {
					return errors.New("用户手动取消")
				}
			}

			var offset int64
			if st, err := os.Stat(partPath); err == nil && !st.IsDir() {
				if expectedSize > 0 && st.Size() > expectedSize {
					_ = os.Remove(partPath)
				} else if expectedSize > 0 && st.Size() == expectedSize {
					if err := os.Rename(partPath, dstPath); err != nil {
						return err
					}
					writeWeightSidecarSize(dstPath, expectedSize)
					if onProgress != nil {
						onProgress(100, expectedSize, expectedSize, 0)
					}
					return nil
				} else {
					offset = st.Size()
				}
			}

			req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
			if err != nil {
				lastErr = err
				break
			}
			if offset > 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			}

			resp, err := client.Do(req)
			if err != nil {
				lastErr = err
				continue
			}

			if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
				_ = resp.Body.Close()
				if expectedSize > 0 && offset == expectedSize {
					if err := os.Rename(partPath, dstPath); err != nil {
						return err
					}
					writeWeightSidecarSize(dstPath, expectedSize)
					if onProgress != nil {
						onProgress(100, expectedSize, expectedSize, 0)
					}
					return nil
				}
				_ = os.Remove(partPath)
				lastErr = fmt.Errorf("HTTP 416 Range 校验失败，已重置临时分片")
				continue
			}

			if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
				lastErr = fmt.Errorf("下载 %s 失败: HTTP %d (%s)", filename, resp.StatusCode, base)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusNotFound {
					break
				}
				continue
			}

			flags := os.O_CREATE | os.O_WRONLY
			if resp.StatusCode == http.StatusPartialContent && offset > 0 {
				flags |= os.O_APPEND
			} else {
				offset = 0
				flags |= os.O_TRUNC
			}

			totalSize := expectedSize
			if totalSize <= 0 {
				if resp.StatusCode == http.StatusPartialContent {
					if crTotal := parseContentRangeTotal(resp.Header.Get("Content-Range")); crTotal > 0 {
						totalSize = crTotal
					} else if resp.ContentLength > 0 {
						totalSize = offset + resp.ContentLength
					}
				} else if resp.ContentLength > 0 {
					totalSize = resp.ContentLength
				}
			}

			f, err := os.OpenFile(partPath, flags, 0o644)
			if err != nil {
				_ = resp.Body.Close()
				return err
			}

			buf := make([]byte, 256*1024)
			written := offset
			startAt := time.Now()
			lastLogAt := time.Now()
			var streamErr error
			for {
				if cancelRequested.Load() || ctx.Err() != nil {
					streamErr = errors.New("用户手动取消")
					break
				}
				nr, rErr := resp.Body.Read(buf)
				if nr > 0 {
					nw, wErr := f.Write(buf[:nr])
					if wErr != nil {
						streamErr = wErr
						break
					}
					written += int64(nw)
					if time.Since(lastLogAt) >= 2*time.Second {
						elapsedSec := time.Since(startAt).Seconds()
						var speed float64
						if elapsedSec > 0.1 {
							speed = float64(written-offset) / elapsedSec
						}
						pct := 0.0
						if totalSize > 0 {
							pct = float64(written) * 100.0 / float64(totalSize)
							if pct > 99.9 {
								pct = 99.9
							}
						}
						if logBoth != nil {
							logBoth(fmt.Sprintf("%.1f%%|权重 %s: %s / %s (%s)", pct, filename, fmtSizeBytes(written), fmtSizeBytes(totalSize), fmtSpeed(speed)))
						}
						if onProgress != nil {
							onProgress(pct, written, totalSize, speed)
						}
						lastLogAt = time.Now()
					}
				}
				if rErr != nil {
					if rErr != io.EOF {
						streamErr = rErr
					}
					break
				}
			}
			_ = resp.Body.Close()
			if cErr := f.Close(); cErr != nil && streamErr == nil {
				streamErr = cErr
			}

			if streamErr != nil {
				lastErr = streamErr
				if cancelRequested.Load() || ctx.Err() != nil {
					return errors.New("用户手动取消")
				}
				continue
			}

			if expectedSize > 0 && written != expectedSize {
				lastErr = fmt.Errorf("权重文件 %s 下载大小不完整 (%d != %d)", filename, written, expectedSize)
				continue
			}
			if expectedSize <= 0 && totalSize > 0 && written != totalSize {
				lastErr = fmt.Errorf("权重文件 %s 下载大小不完整 (%d != %d)", filename, written, totalSize)
				continue
			}

			if logBoth != nil && totalSize > 0 {
				logBoth(fmt.Sprintf("100.0%%|权重 %s: %s / %s", filename, fmtSizeBytes(written), fmtSizeBytes(totalSize)))
			}
			if err := os.Rename(partPath, dstPath); err != nil {
				return err
			}
			writeWeightSidecarSize(dstPath, written)
			if onProgress != nil {
				onProgress(100, written, totalSize, 0)
			}
			return nil
		}
	}

	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("下载 LTX 权重文件 %s 失败", filename)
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

func ensureLTXModelWeightsForFiles(ctx context.Context, jasnaRoot, curTarget, branch string, files []string, logBoth func(string)) error {
	return ensureLTXModelWeightsForFilesWithOptions(ctx, jasnaRoot, curTarget, branch, files, "", "", "", logBoth, nil)
}

func ensureLTXModelWeightsForFilesWithOptions(
	ctx context.Context,
	jasnaRoot, curTarget, branch string,
	files []string,
	httpProxy, httpsProxy, noProxy string,
	logBoth func(string),
	onProgress func(overallPct float64, detail string),
) error {
	if len(files) == 0 {
		return nil
	}
	lockFile, err := acquireLTXWeightsLock(ctx, jasnaRoot)
	if err != nil {
		return err
	}
	defer lockFile.Close()

	client := newLTXWeightHTTPClient(httpProxy, httpsProxy, noProxy)
	totalFiles := float64(len(files))
	for idx, filename := range files {
		if cancelRequested.Load() || ctx.Err() != nil {
			return errors.New("用户手动取消")
		}
		expectedSize := fetchLTXWeightExpectedSize(ctx, client, branch, filename)
		if _, ok := reuseCachedLTXWeight(jasnaRoot, curTarget, branch, filename, expectedSize); ok {
			if logBoth != nil {
				logBoth("[jasna-studio] 复用已缓存 LTX 权重: " + filename)
			}
			if onProgress != nil {
				pct := float64(idx+1) * 100.0 / totalFiles
				onProgress(pct, fmt.Sprintf("复用已缓存权重 (%d/%d): %s", idx+1, len(files), filename))
			}
			continue
		}
		if logBoth != nil {
			logBoth("[jasna-studio] 开始预下载 LTX 模型权重（不占用激活码）: " + filename)
		}
		if onProgress != nil {
			pct := float64(idx) * 100.0 / totalFiles
			onProgress(pct, fmt.Sprintf("正在连接下载权重 (%d/%d): %s", idx+1, len(files), filename))
		}
		cachePath := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch, filename)
		err := downloadLTXWeightFileResumableWithProgress(ctx, client, branch, filename, cachePath, expectedSize, logBoth, func(filePct float64, written, total int64, speed float64) {
			if onProgress == nil {
				return
			}
			overall := (float64(idx) + filePct/100.0) * 100.0 / totalFiles
			var detail string
			if total > 0 {
				if speed > 0 {
					detail = fmt.Sprintf("权重 (%d/%d) %s: %s / %s (%s)", idx+1, len(files), filename, fmtSizeBytes(written), fmtSizeBytes(total), fmtSpeed(speed))
				} else {
					detail = fmt.Sprintf("权重 (%d/%d) %s: %s / %s", idx+1, len(files), filename, fmtSizeBytes(written), fmtSizeBytes(total))
				}
			} else {
				detail = fmt.Sprintf("权重 (%d/%d) %s: 已下载 %s", idx+1, len(files), filename, fmtSizeBytes(written))
			}
			onProgress(overall, detail)
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(curTarget) != "" {
			targetPath := filepath.Join(curTarget, "model_weights", "ltx-restore", filename)
			if err := linkOrCopyWeightFile(cachePath, targetPath); err != nil {
				return fmt.Errorf("关联权重文件 %s 到运行目录失败: %w", filename, err)
			}
		}
		if logBoth != nil {
			logBoth("[jasna-studio] LTX 模型权重就绪: " + filename)
		}
		if onProgress != nil {
			pct := float64(idx+1) * 100.0 / totalFiles
			onProgress(pct, fmt.Sprintf("权重就绪 (%d/%d): %s", idx+1, len(files), filename))
		}
	}
	return nil
}

func ensureLTXModelWeights(ctx context.Context, m *TaskManifest, logBoth func(string)) error {
	if m == nil || strings.EqualFold(strings.TrimSpace(m.Mode), "trial") {
		return nil
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Model)), "ltx") {
		return nil
	}
	jasnaRoot := resolveJasnaRoot(m.JasnaRoot)
	curTarget := resolveCurrentReleaseTarget(jasnaRoot)
	ver := extractVersionFromCurrentLink(jasnaRoot)
	branch := resolveLTXWeightBranch(ver)
	files := requiredLTXWeightFiles(ver, m.Model, m.LTXFast, m.LTXVAEEncoder, m.LTXVAEDecoder)
	if len(files) == 0 {
		return nil
	}
	return ensureLTXModelWeightsForFiles(ctx, jasnaRoot, curTarget, branch, files, logBoth)
}

func hasAllLTXModelWeightsCached(m *TaskManifest) bool {
	if m == nil || strings.EqualFold(strings.TrimSpace(m.Mode), "trial") {
		return true
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Model)), "ltx") {
		return true
	}
	jasnaRoot := resolveJasnaRoot(m.JasnaRoot)
	curTarget := resolveCurrentReleaseTarget(jasnaRoot)
	ver := extractVersionFromCurrentLink(jasnaRoot)
	branch := resolveLTXWeightBranch(ver)
	files := requiredLTXWeightFiles(ver, m.Model, m.LTXFast, m.LTXVAEEncoder, m.LTXVAEDecoder)
	for _, filename := range files {
		targetPath := filepath.Join(curTarget, "model_weights", "ltx-restore", filename)
		cachePath := filepath.Join(jasnaRoot, "model_weights", "ltx-restore", branch, filename)
		exp := readWeightSidecarSize(cachePath)
		if !validWeightFileSize(targetPath, exp) && !validWeightFileSize(cachePath, exp) {
			return false
		}
	}
	return true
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
