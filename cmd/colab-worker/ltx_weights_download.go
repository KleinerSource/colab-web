package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	weightDownloadMethodAuto     = "auto"
	weightDownloadMethodChunked  = "chunked"
	weightDownloadMethodAria2c   = "aria2c"
	weightDownloadMethodHFCLI    = "hf_cli"
	weightDownloadMethodOfficial = "official"
)

var (
	ltxWeightSourceBases = []string{
		"https://huggingface.co/Kruk2/ltx-restore/resolve",
		"https://hf-mirror.com/Kruk2/ltx-restore/resolve",
	}

	// 64 MiB keeps each HTTP Range request well below the ~450 MB per-TCP-connection throttle ceiling.
	ltxChunkSizeBytes     int64 = 64 << 20
	ltxChunkConcurrency         = 8
	ltxChunkMaxRetries          = 6
	ltxChunkStallTimeout        = 15 * time.Second
	ltxChunkMinSpeedBPS   int64 = 512 * 1024
	ltxChunkMinSpeedGrace       = 8 * time.Second

	ltxProbeOfficialFn   = probeOfficialMissingLTXWeights
	ltxDownloadChunkedFn = downloadLTXWeightsChunked
	ltxDownloadAria2Fn   = downloadLTXWeightsAria2
	ltxDownloadHFCLIFn   = downloadLTXWeightsHFCLI

	errChunkStalled = errors.New("分片读取超时卡住")
	errChunkTooSlow = errors.New("分片速度过低触发换线重连")

	reAria2Pct = regexp.MustCompile(`\((\d{1,3})%\)`)
	reHFPct    = regexp.MustCompile(`(\d{1,3})%\|`)
)

type chunkDownloadState struct {
	TotalSize int64  `json:"total_size"`
	ChunkSize int64  `json:"chunk_size"`
	SHA256    string `json:"sha256,omitempty"`
	Completed []int  `json:"completed"`
}

type probedWeightSource struct {
	FileName string
	Total    int64
	SHA256   string
	BaseURLs []string
	CdnURLs  []string
}

func normalizeWeightDownloadMethod(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return weightDownloadMethodAuto
	case "chunked", "range", "multi":
		return weightDownloadMethodChunked
	case "aria2c", "aria2":
		return weightDownloadMethodAria2c
	case "hf_cli", "hf-cli", "hf", "huggingface-cli":
		return weightDownloadMethodHFCLI
	case "official", "jasna":
		return weightDownloadMethodOfficial
	default:
		return weightDownloadMethodAuto
	}
}

func weightDownloadMethodLabel(method string) string {
	switch normalizeWeightDownloadMethod(method) {
	case weightDownloadMethodChunked:
		return "并发分段直连引擎 (防单连接限速)"
	case weightDownloadMethodAria2c:
		return "aria2c 多线程"
	case weightDownloadMethodHFCLI:
		return "hf-cli (HuggingFace CLI)"
	case weightDownloadMethodOfficial:
		return "官方 Jasna 原生下载"
	default:
		return "自动加速（并发分段优先 + 官方校验）"
	}
}

func formatWeightBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	const unit = 1024.0
	val := float64(n)
	for _, suffix := range []string{"KB", "MB", "GB", "TB"} {
		val /= unit
		if val < 1024 || suffix == "TB" {
			return fmt.Sprintf("%.2f %s", val, suffix)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func buildWeightHTTPTransport(httpProxy, httpsProxy, noProxy string) *http.Transport {
	hp := strings.TrimSpace(httpProxy)
	hsp := strings.TrimSpace(httpsProxy)
	np := strings.TrimSpace(noProxy)

	proxyFn := http.ProxyFromEnvironment
	if hp != "" || hsp != "" {
		var httpURL, httpsURL *url.URL
		if hp != "" {
			httpURL, _ = url.Parse(hp)
		}
		if hsp != "" {
			httpsURL, _ = url.Parse(hsp)
		}
		proxyFn = func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil && matchesNoProxyHost(req.URL.Hostname(), np) {
				return nil, nil
			}
			if req != nil && req.URL != nil && strings.EqualFold(req.URL.Scheme, "https") && httpsURL != nil {
				return httpsURL, nil
			}
			if httpURL != nil {
				return httpURL, nil
			}
			return httpsURL, nil
		}
	}

	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 15 * time.Second,
	}
	return &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           dialer.DialContext,
		DisableKeepAlives:     true, // New TCP connection per 64 MiB chunk to avoid ~450 MB connection throttle
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	}
}

func normalizeHexSHA256Header(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "W/")
	s = strings.Trim(s, `"`)
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 64 {
		return ""
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return s
}

func probeWeightFileURL(ctx context.Context, tr *http.Transport, sourceURL string) (finalURL string, size int64, sha string, supportsRange bool, err error) {
	noRedirectClient := &http.Client{
		Transport: tr,
		Timeout:   25 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	followClient := &http.Client{
		Transport: tr,
		Timeout:   30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if r := via[0].Header.Get("Range"); r != "" && req.Header.Get("Range") == "" {
				req.Header.Set("Range", r)
			}
			return nil
		},
	}

	curURL := sourceURL
	for hop := 0; hop < 6; hop++ {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodHead, curURL, nil)
		if rErr != nil {
			return "", 0, "", false, rErr
		}
		req.Header.Set("User-Agent", "jasna-studio-worker/2.6")
		resp, doErr := noRedirectClient.Do(req)
		if doErr != nil {
			return "", 0, "", false, doErr
		}
		_ = resp.Body.Close()

		if s := normalizeHexSHA256Header(resp.Header.Get("X-Linked-Etag")); s != "" && sha == "" {
			sha = s
		}
		if s := normalizeHexSHA256Header(resp.Header.Get("ETag")); s != "" && sha == "" {
			sha = s
		}
		if ls := strings.TrimSpace(resp.Header.Get("X-Linked-Size")); ls != "" && size <= 0 {
			if v, pErr := strconv.ParseInt(ls, 10, 64); pErr == nil && v > 0 {
				size = v
			}
		}

		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			if loc == "" {
				return "", 0, "", false, fmt.Errorf("HTTP %d missing Location", resp.StatusCode)
			}
			baseU, _ := url.Parse(curURL)
			nextU, pErr := url.Parse(loc)
			if pErr != nil {
				return "", 0, "", false, pErr
			}
			if baseU != nil {
				nextU = baseU.ResolveReference(nextU)
			}
			curURL = nextU.String()
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if resp.ContentLength > 0 && size <= 0 {
				size = resp.ContentLength
			}
			if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes") {
				supportsRange = true
			}
			finalURL = curURL
			break
		}

		if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusForbidden {
			break
		}
		return "", 0, "", false, fmt.Errorf("HEAD %s HTTP %d", curURL, resp.StatusCode)
	}

	if finalURL == "" || !supportsRange || size <= 0 {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
		if rErr != nil {
			return "", 0, "", false, rErr
		}
		req.Header.Set("User-Agent", "jasna-studio-worker/2.6")
		req.Header.Set("Range", "bytes=0-0")
		resp, doErr := followClient.Do(req)
		if doErr != nil {
			return "", 0, "", false, doErr
		}
		_, _ = io.CopyN(io.Discard, resp.Body, 64)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusPartialContent {
			return "", 0, "", false, fmt.Errorf("远端不支持分段 Range 请求 (HTTP %d)", resp.StatusCode)
		}
		supportsRange = true
		if resp.Request != nil && resp.Request.URL != nil {
			finalURL = resp.Request.URL.String()
		} else {
			finalURL = sourceURL
		}
		if s := normalizeHexSHA256Header(resp.Header.Get("X-Linked-Etag")); s != "" && sha == "" {
			sha = s
		}
		if s := normalizeHexSHA256Header(resp.Header.Get("ETag")); s != "" && sha == "" {
			sha = s
		}
		if cr := strings.TrimSpace(resp.Header.Get("Content-Range")); cr != "" {
			if slash := strings.LastIndex(cr, "/"); slash >= 0 {
				if total, pErr := strconv.ParseInt(strings.TrimSpace(cr[slash+1:]), 10, 64); pErr == nil && total > 0 {
					size = total
				}
			}
		}
	}

	if size <= 0 {
		return "", 0, "", false, errors.New("无法确定远端文件大小")
	}
	if !supportsRange {
		return "", 0, "", false, errors.New("远端未启用 Accept-Ranges")
	}
	return finalURL, size, sha, true, nil
}

func probeMissingWeightSources(
	ctx context.Context,
	tr *http.Transport,
	branch string,
	files []string,
) ([]probedWeightSource, int64, error) {
	results := make([]probedWeightSource, 0, len(files))
	var totalBytes int64
	for _, name := range files {
		var pws probedWeightSource
		pws.FileName = name
		var lastErr error
		for _, base := range ltxWeightSourceBases {
			baseTrimmed := strings.TrimRight(base, "/")
			resolveURL := fmt.Sprintf("%s/%s/%s", baseTrimmed, branch, name)
			finalURL, sz, sha, okRange, err := probeWeightFileURL(ctx, tr, resolveURL)
			if err != nil || !okRange || sz <= 0 {
				if err != nil {
					lastErr = err
				}
				continue
			}
			pws.Total = sz
			pws.SHA256 = sha
			pws.CdnURLs = []string{finalURL}
			// Record primary resolve URL first, plus fallback bases for chunk retries.
			pws.BaseURLs = append(pws.BaseURLs, resolveURL)
			for _, other := range ltxWeightSourceBases {
				otherURL := fmt.Sprintf("%s/%s/%s", strings.TrimRight(other, "/"), branch, name)
				if otherURL != resolveURL {
					pws.BaseURLs = append(pws.BaseURLs, otherURL)
				}
			}
			break
		}
		if pws.Total <= 0 || len(pws.CdnURLs) == 0 {
			if lastErr == nil {
				lastErr = errors.New("无可用下载源或不支持 Range 分段")
			}
			return nil, 0, fmt.Errorf("探测权重 %s 失败: %w", name, lastErr)
		}
		totalBytes += pws.Total
		results = append(results, pws)
	}
	return results, totalBytes, nil
}

func loadOrInitChunkState(statePath, partPath string, totalSize, chunkSize int64, sha string) (*chunkDownloadState, map[int]bool, error) {
	st := &chunkDownloadState{
		TotalSize: totalSize,
		ChunkSize: chunkSize,
		SHA256:    sha,
	}
	completed := make(map[int]bool)

	partInfo, partErr := os.Stat(partPath)
	raw, readErr := os.ReadFile(statePath)
	if readErr == nil && partErr == nil && !partInfo.IsDir() {
		var saved chunkDownloadState
		if json.Unmarshal(raw, &saved) == nil &&
			saved.TotalSize == totalSize &&
			saved.ChunkSize == chunkSize &&
			(sha == "" || saved.SHA256 == "" || strings.EqualFold(saved.SHA256, sha)) &&
			partInfo.Size() >= totalSize {
			numChunks := int((totalSize + chunkSize - 1) / chunkSize)
			for _, idx := range saved.Completed {
				if idx >= 0 && idx < numChunks {
					completed[idx] = true
				}
			}
			st.Completed = make([]int, 0, len(completed))
			for idx := range completed {
				st.Completed = append(st.Completed, idx)
			}
			sort.Ints(st.Completed)
			return st, completed, nil
		}
	}

	// Fresh or mismatched state: pre-allocate/truncate .part to exact size so concurrent WriteAt works cleanly.
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, nil, err
	}
	if err := f.Truncate(totalSize); err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	_ = f.Close()
	_ = saveJSONAtomic(statePath, st)
	return st, completed, nil
}

func downloadSingleChunk(
	ctx context.Context,
	client *http.Client,
	targetURL string,
	start, end int64,
	dstFile *os.File,
	onBytes func(int64),
) error {
	expectedLen := end - start + 1
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "jasna-studio-worker/2.6")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	req.Close = true

	var chunkGot atomic.Int64
	var lastReadNano atomic.Int64
	lastReadNano.Store(time.Now().UnixNano())
	startTime := time.Now()
	var wdErr atomic.Value

	stopWD := make(chan struct{})
	var wdWG sync.WaitGroup
	wdWG.Add(1)
	go func() {
		defer wdWG.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopWD:
				return
			case <-reqCtx.Done():
				return
			case <-ticker.C:
				lastAt := time.Unix(0, lastReadNano.Load())
				if ltxChunkStallTimeout > 0 && time.Since(lastAt) >= ltxChunkStallTimeout {
					wdErr.Store(errChunkStalled)
					cancelReq()
					return
				}
				elapsed := time.Since(startTime)
				if ltxChunkMinSpeedGrace > 0 && elapsed >= ltxChunkMinSpeedGrace && ltxChunkMinSpeedBPS > 0 {
					avgBPS := float64(chunkGot.Load()) / elapsed.Seconds()
					if avgBPS < float64(ltxChunkMinSpeedBPS) {
						wdErr.Store(errChunkTooSlow)
						cancelReq()
						return
					}
				}
			}
		}
	}()

	resp, doErr := client.Do(req)
	if doErr != nil {
		close(stopWD)
		wdWG.Wait()
		if v := wdErr.Load(); v != nil {
			return v.(error)
		}
		return doErr
	}
	defer func() {
		_ = resp.Body.Close()
		close(stopWD)
		wdWG.Wait()
	}()

	if resp.StatusCode != http.StatusPartialContent {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone {
			return fmt.Errorf("CDN link expired HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("HTTP %d (expected 206 Partial Content)", resp.StatusCode)
	}

	buf := make([]byte, 256*1024)
	writeOff := start
	var totalWritten int64

	for totalWritten < expectedLen {
		maxRead := int64(len(buf))
		if rem := expectedLen - totalWritten; rem < maxRead {
			maxRead = rem
		}
		n, readErr := resp.Body.Read(buf[:maxRead])
		if n > 0 {
			if _, wErr := dstFile.WriteAt(buf[:n], writeOff); wErr != nil {
				return wErr
			}
			writeOff += int64(n)
			totalWritten += int64(n)
			chunkGot.Add(int64(n))
			lastReadNano.Store(time.Now().UnixNano())
			if onBytes != nil {
				onBytes(int64(n))
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			if v := wdErr.Load(); v != nil {
				return v.(error)
			}
			return readErr
		}
	}

	if totalWritten != expectedLen {
		return fmt.Errorf("分片大小不匹配: got %d want %d", totalWritten, expectedLen)
	}
	return nil
}

func verifyFileSHA256(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, 4<<20)); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, expectedHex) {
		return fmt.Errorf("SHA256 校验失败: got %s want %s", got, expectedHex)
	}
	return nil
}

func downloadLTXWeightsChunked(
	ctx context.Context,
	sharedWeightDir, branch string,
	missingFiles []string,
	opts OfficialWeightDownloadOptions,
	logBoth func(string),
	onProgress func(float64, string),
) error {
	if len(missingFiles) == 0 {
		return nil
	}
	tr := buildWeightHTTPTransport(opts.HTTPProxy, opts.HTTPSProxy, opts.NoProxy)
	defer tr.CloseIdleConnections()

	if logBoth != nil {
		logBoth(fmt.Sprintf("[jasna-studio] 正在探测并发分段下载源（文件数: %d，分片: %d MiB × %d 并发连接）...", len(missingFiles), ltxChunkSizeBytes/(1<<20), ltxChunkConcurrency))
	}
	probed, totalAllBytes, err := probeMissingWeightSources(ctx, tr, branch, missingFiles)
	if err != nil {
		return err
	}

	chunkClient := &http.Client{
		Transport: tr,
		Timeout:   0, // Enforced dynamically by per-chunk stall/min-speed watchdog
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if r := via[0].Header.Get("Range"); r != "" && req.Header.Get("Range") == "" {
				req.Header.Set("Range", r)
			}
			return nil
		},
	}

	chunkSize := ltxChunkSizeBytes
	if chunkSize <= 0 {
		chunkSize = 64 << 20
	}
	concurrency := ltxChunkConcurrency
	if concurrency <= 0 {
		concurrency = 8
	}
	maxRetries := ltxChunkMaxRetries
	if maxRetries <= 0 {
		maxRetries = 6
	}

	// Calculate total already-completed bytes across all missing files for accurate global %.
	var completedBeforeGlobal int64
	type preparedFile struct {
		src       probedWeightSource
		partPath  string
		statePath string
		finalPath string
		state     *chunkDownloadState
		doneMap   map[int]bool
		numChunks int
	}
	prepared := make([]preparedFile, 0, len(probed))
	for _, pws := range probed {
		finalPath := filepath.Join(sharedWeightDir, pws.FileName)
		partPath := finalPath + ".part"
		statePath := finalPath + ".chunks.json"
		st, doneMap, stErr := loadOrInitChunkState(statePath, partPath, pws.Total, chunkSize, pws.SHA256)
		if stErr != nil {
			return stErr
		}
		numChunks := int((pws.Total + chunkSize - 1) / chunkSize)
		for idx := range doneMap {
			cs := int64(idx) * chunkSize
			ce := cs + chunkSize - 1
			if ce >= pws.Total {
				ce = pws.Total - 1
			}
			completedBeforeGlobal += ce - cs + 1
		}
		prepared = append(prepared, preparedFile{
			src:       pws,
			partPath:  partPath,
			statePath: statePath,
			finalPath: finalPath,
			state:     st,
			doneMap:   doneMap,
			numChunks: numChunks,
		})
	}

	var globalBytes atomic.Int64
	globalBytes.Store(completedBeforeGlobal)
	startSession := time.Now()
	sessionBaseBytes := completedBeforeGlobal

	for _, pf := range prepared {
		if ctx.Err() != nil || cancelRequested.Load() {
			return errors.New("用户手动取消")
		}

		dstFile, err := os.OpenFile(pf.partPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}

		pending := make([]int, 0, pf.numChunks)
		for idx := 0; idx < pf.numChunks; idx++ {
			if !pf.doneMap[idx] {
				pending = append(pending, idx)
			}
		}

		if len(pending) > 0 {
			if logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] 并发分段下载 %s（总计 %s，剩余 %d/%d 片，每片独立 TCP 连接绕过限速）",
					pf.src.FileName, formatWeightBytes(pf.src.Total), len(pending), pf.numChunks))
			}

			fileCtx, cancelFile := context.WithCancel(ctx)
			chunkCh := make(chan int, len(pending))
			for _, idx := range pending {
				chunkCh <- idx
			}
			close(chunkCh)

			var stateMu sync.Mutex
			var completedCount atomic.Int64
			completedCount.Store(int64(len(pf.doneMap)))

			var firstErrMu sync.Mutex
			var firstErr error
			setFirstErr := func(e error) {
				firstErrMu.Lock()
				if firstErr == nil {
					firstErr = e
					cancelFile()
				}
				firstErrMu.Unlock()
			}

			reportDone := make(chan struct{})
			var reportWG sync.WaitGroup
			reportWG.Add(1)
			go func() {
				defer reportWG.Done()
				ticker := time.NewTicker(1500 * time.Millisecond)
				defer ticker.Stop()
				emit := func() {
					cur := globalBytes.Load()
					if cur > totalAllBytes {
						cur = totalAllBytes
					}
					pct := 0.0
					if totalAllBytes > 0 {
						pct = float64(cur) * 99.0 / float64(totalAllBytes)
					}
					elapsed := time.Since(startSession).Seconds()
					speedMB := 0.0
					if elapsed > 0.2 && cur >= sessionBaseBytes {
						speedMB = float64(cur-sessionBaseBytes) / (1024 * 1024) / elapsed
					}
					detail := fmt.Sprintf("并发分段下载 %s/%s | %.1f MB/s | %s (%d/%d 片)",
						formatWeightBytes(cur), formatWeightBytes(totalAllBytes), speedMB, pf.src.FileName, completedCount.Load(), pf.numChunks)
					if onProgress != nil {
						onProgress(pct, detail)
					}
					if logBoth != nil {
						logBoth(fmt.Sprintf("%.1f%%|%s", pct, detail))
					}
				}
				emit()
				for {
					select {
					case <-reportDone:
						return
					case <-ticker.C:
						emit()
					}
				}
			}()

			workerCount := concurrency
			if workerCount > len(pending) {
				workerCount = len(pending)
			}
			var wg sync.WaitGroup
			for w := 0; w < workerCount; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for idx := range chunkCh {
						if fileCtx.Err() != nil || cancelRequested.Load() {
							return
						}
						cStart := int64(idx) * chunkSize
						cEnd := cStart + chunkSize - 1
						if cEnd >= pf.src.Total {
							cEnd = pf.src.Total - 1
						}
						var chunkErr error
						for retry := 0; retry < maxRetries; retry++ {
							if fileCtx.Err() != nil || cancelRequested.Load() {
								return
							}
							var writtenThisAttempt int64
							useBaseURL := retry > 0 && len(pf.src.BaseURLs) > 0
							var targetURL string
							if useBaseURL {
								targetURL = pf.src.BaseURLs[(idx+retry)%len(pf.src.BaseURLs)]
							} else {
								targetURL = pf.src.CdnURLs[(idx+retry)%len(pf.src.CdnURLs)]
							}
							chunkErr = downloadSingleChunk(fileCtx, chunkClient, targetURL, cStart, cEnd, dstFile, func(delta int64) {
								writtenThisAttempt += delta
								globalBytes.Add(delta)
							})
							if chunkErr == nil {
								break
							}
							// Roll back partial progress from this failed chunk attempt before retrying it.
							if writtenThisAttempt > 0 {
								globalBytes.Add(-writtenThisAttempt)
							}
							if fileCtx.Err() != nil || cancelRequested.Load() {
								return
							}
							waitDur := time.Duration(retry+1) * 2 * time.Second
							if waitDur > 8*time.Second {
								waitDur = 8 * time.Second
							}
							select {
							case <-fileCtx.Done():
								return
							case <-time.After(waitDur):
							}
						}
						if chunkErr != nil {
							setFirstErr(fmt.Errorf("分片 #%d (%s) 下载失败: %w", idx, pf.src.FileName, chunkErr))
							return
						}
						stateMu.Lock()
						pf.doneMap[idx] = true
						pf.state.Completed = make([]int, 0, len(pf.doneMap))
						for k := range pf.doneMap {
							pf.state.Completed = append(pf.state.Completed, k)
						}
						sort.Ints(pf.state.Completed)
						_ = saveJSONAtomic(pf.statePath, pf.state)
						stateMu.Unlock()
						completedCount.Add(1)
					}
				}()
			}
			wg.Wait()
			close(reportDone)
			reportWG.Wait()
			cancelFile()

			if cancelRequested.Load() || ctx.Err() != nil {
				_ = dstFile.Close()
				return errors.New("用户手动取消")
			}
			if firstErr != nil {
				_ = dstFile.Close()
				return firstErr
			}
		}

		_ = dstFile.Sync()
		_ = dstFile.Close()

		if pf.src.SHA256 != "" {
			if logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] 正在校验 %s 的 SHA256 完整性...", pf.src.FileName))
			}
			if onProgress != nil {
				onProgress(98.5, fmt.Sprintf("正在校验 %s SHA256...", pf.src.FileName))
			}
			if vErr := verifyFileSHA256(pf.partPath, pf.src.SHA256); vErr != nil {
				_ = os.Remove(pf.partPath)
				_ = os.Remove(pf.statePath)
				return fmt.Errorf("%s %w", pf.src.FileName, vErr)
			}
		}

		if err := os.Rename(pf.partPath, pf.finalPath); err != nil {
			return err
		}
		_ = os.Remove(pf.statePath)
		writeWeightSidecarSize(pf.finalPath, pf.src.Total)
	}

	return nil
}

func downloadLTXWeightsAria2(
	ctx context.Context,
	sharedWeightDir, branch string,
	missingFiles []string,
	opts OfficialWeightDownloadOptions,
	logBoth func(string),
	onProgress func(float64, string),
) error {
	aria2Bin, err := exec.LookPath("aria2c")
	if err != nil {
		return errors.New("节点未安装 aria2c")
	}
	if len(missingFiles) == 0 {
		return nil
	}

	env := buildProxyEnv(opts.HTTPProxy, opts.HTTPSProxy, opts.NoProxy)
	total := len(missingFiles)
	for i, name := range missingFiles {
		if ctx.Err() != nil || cancelRequested.Load() {
			return errors.New("用户手动取消")
		}
		partName := name + ".part"
		partPath := filepath.Join(sharedWeightDir, partName)
		finalPath := filepath.Join(sharedWeightDir, name)

		urls := make([]string, 0, len(ltxWeightSourceBases))
		for _, base := range ltxWeightSourceBases {
			urls = append(urls, fmt.Sprintf("%s/%s/%s", strings.TrimRight(base, "/"), branch, name))
		}
		args := []string{
			"-x", "16",
			"-s", "16",
			"-k", "16M",
			"--continue=true",
			"--allow-overwrite=false",
			"--auto-file-renaming=false",
			"--max-tries=5",
			"--retry-wait=3",
			"--lowest-speed-limit=256K",
			"--timeout=20",
			"--connect-timeout=15",
			"--summary-interval=2",
			"-d", sharedWeightDir,
			"-o", partName,
		}
		args = append(args, urls...)

		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 使用 aria2c 多线程下载 %s (%d/%d)...", name, i+1, total))
		}
		cmd := exec.CommandContext(ctx, aria2Bin, args...)
		cmd.Dir = sharedWeightDir
		cmd.Env = env
		configureProcessGroupKill(cmd)

		_, combined, rc, runErr := streamProcessWithPTYReply(cmd, "", func(line string, sep byte) {
			if m := reAria2Pct.FindStringSubmatch(line); len(m) == 2 {
				if p, pErr := strconv.ParseFloat(m[1], 64); pErr == nil {
					overall := (float64(i) + p/100.0) * 99.0 / float64(total)
					if onProgress != nil {
						onProgress(overall, fmt.Sprintf("aria2c 下载 %s (%.0f%%)", name, p))
					}
				}
			}
			if sep == '\n' && logBoth != nil {
				if clean := strings.TrimSpace(line); clean != "" {
					logBoth(clean)
				}
			}
		}, logBoth)

		if cancelRequested.Load() || ctx.Err() != nil {
			return errors.New("用户手动取消")
		}
		if runErr != nil || rc != 0 {
			summary := pickMostRelevantErrorLine(combined)
			if summary == "" && runErr != nil {
				summary = runErr.Error()
			}
			return fmt.Errorf("aria2c 下载 %s 失败 (退出码 %d): %s", name, rc, summary)
		}
		if st, sErr := os.Stat(partPath); sErr != nil || st.IsDir() || st.Size() == 0 {
			return fmt.Errorf("aria2c 未生成有效的分片文件: %s", partPath)
		}
		if err := os.Rename(partPath, finalPath); err != nil {
			return err
		}
	}
	return nil
}

func downloadLTXWeightsHFCLI(
	ctx context.Context,
	sharedWeightDir, branch string,
	missingFiles []string,
	opts OfficialWeightDownloadOptions,
	logBoth func(string),
	onProgress func(float64, string),
) error {
	if len(missingFiles) == 0 {
		return nil
	}
	var bin string
	var isLegacy bool
	if p, err := exec.LookPath("hf"); err == nil {
		bin = p
	} else if p, err := exec.LookPath("huggingface-cli"); err == nil {
		bin = p
		isLegacy = true
	} else {
		return errors.New("节点未安装 hf 或 huggingface-cli")
	}

	args := []string{"download", "Kruk2/ltx-restore"}
	args = append(args, missingFiles...)
	args = append(args, "--revision", branch, "--local-dir", sharedWeightDir)
	if isLegacy {
		args = append(args, "--local-dir-use-symlinks", "False")
	}

	if logBoth != nil {
		logBoth(fmt.Sprintf("[jasna-studio] 使用 %s 下载 %d 个权重文件...", filepath.Base(bin), len(missingFiles)))
	}
	watchCtx, touch, stalled, cleanup := withStallWatchdog(ctx, ltxSubprocessStallTimeout)
	defer cleanup()

	cmd := exec.CommandContext(watchCtx, bin, args...)
	cmd.Dir = sharedWeightDir
	cmd.Env = buildProxyEnv(opts.HTTPProxy, opts.HTTPSProxy, opts.NoProxy)
	configureProcessGroupKill(cmd)

	_, combined, rc, runErr := streamProcessWithPTYReply(cmd, "", func(line string, sep byte) {
		touch()
		if m := reHFPct.FindStringSubmatch(line); len(m) == 2 {
			if p, pErr := strconv.ParseFloat(m[1], 64); pErr == nil && onProgress != nil {
				onProgress(p*0.99, fmt.Sprintf("hf-cli 下载权重 (%.0f%%)", p))
			}
		}
		if sep == '\n' && logBoth != nil {
			if clean := strings.TrimSpace(line); clean != "" {
				logBoth(clean)
			}
		}
	}, logBoth)

	if stalled() {
		return errors.New("模型权重下载长时间无响应（可能因网络断开导致连接卡住），已自动终止；请检查网络后点击重试继续断点续传")
	}
	if cancelRequested.Load() || ctx.Err() != nil {
		return errors.New("用户手动取消")
	}
	if runErr != nil || rc != 0 {
		summary := pickMostRelevantErrorLine(combined)
		if summary == "" && runErr != nil {
			summary = runErr.Error()
		}
		return fmt.Errorf("%s 下载权重失败 (退出码 %d): %s", filepath.Base(bin), rc, summary)
	}
	return nil
}

func probeOfficialMissingLTXWeights(
	ctx context.Context,
	curDir, jasnaBin string,
	args, env []string,
	sharedWeightDir string,
) (ready bool, missingFiles []string, combined string, err error) {
	cmd := exec.CommandContext(ctx, jasnaBin, args...)
	cmd.Dir = curDir
	cmd.Env = env
	configureProcessGroupKill(cmd)

	_, combined, rc, runErr := streamProcessWithPTYReply(cmd, "n\n", nil, nil)
	if cancelRequested.Load() || (ctx != nil && ctx.Err() != nil) {
		return false, nil, combined, errors.New("用户手动取消")
	}

	low := strings.ToLower(combined)
	explicitFatal := []string{
		"ltx can't use",
		"needs an rtx 50",
		"unsigned or modified jasna runtime",
		"unsafe jasna launch environment",
		"no space left on device",
		"failed to open",
	}
	for _, pat := range explicitFatal {
		if strings.Contains(low, pat) {
			summary := pickMostRelevantErrorLine(combined)
			if summary == "" {
				summary = pat
			}
			return false, nil, combined, fmt.Errorf("官方 Jasna 校验失败: %s", summary)
		}
	}

	missing := parseMissingLTXWeightsFromOutput(combined)
	if len(missing) > 0 {
		return false, missing, combined, nil
	}

	isActivationBoundary := rc == 0 ||
		strings.Contains(low, "no activation") ||
		strings.Contains(low, "activate jasna") ||
		strings.Contains(low, "license code") ||
		strings.Contains(low, "not activated") ||
		strings.Contains(low, "license") ||
		strings.Contains(low, "尚未激活") ||
		strings.Contains(low, "激活码")

	files, parts := collectCompletedWeightFiles(sharedWeightDir)
	if isActivationBoundary && len(parts) == 0 && len(files) > 0 {
		return true, nil, combined, nil
	}
	if len(parts) > 0 {
		missingParts := make([]string, 0, len(parts))
		for _, p := range parts {
			missingParts = append(missingParts, strings.TrimSuffix(p, ".part"))
		}
		return false, missingParts, combined, nil
	}

	summary := pickMostRelevantErrorLine(combined)
	if summary == "" && runErr != nil {
		summary = runErr.Error()
	}
	if summary == "" {
		summary = fmt.Sprintf("官方 Jasna 探测异常退出 (退出码 %d)", rc)
	}
	return false, nil, combined, errors.New(summary)
}

func runPreDownloadEngine(
	ctx context.Context,
	method string,
	sharedWeightDir, branch string,
	missingFiles []string,
	opts OfficialWeightDownloadOptions,
	logBoth func(string),
	onProgress func(float64, string),
) error {
	switch method {
	case weightDownloadMethodChunked:
		return ltxDownloadChunkedFn(ctx, sharedWeightDir, branch, missingFiles, opts, logBoth, onProgress)
	case weightDownloadMethodAria2c:
		return ltxDownloadAria2Fn(ctx, sharedWeightDir, branch, missingFiles, opts, logBoth, onProgress)
	case weightDownloadMethodHFCLI:
		return ltxDownloadHFCLIFn(ctx, sharedWeightDir, branch, missingFiles, opts, logBoth, onProgress)
	default:
		return fmt.Errorf("未知下载方式: %s", method)
	}
}

func isToolMissingError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "未安装 aria2c") || strings.Contains(msg, "未安装 hf")
}

// runAcceleratedLTXPreDownload orchestrates non-official download engines and confirms completion
// via an activation-free official jasna probe before recording .official-verified.json.
func runAcceleratedLTXPreDownload(
	ctx context.Context,
	method string,
	curDir, jasnaBin string,
	args, env []string,
	sharedWeightDir, ver, branch string,
	opts OfficialWeightDownloadOptions,
	logBoth func(string),
	onProgress func(float64, string),
) ([]officialVerifiedWeightFile, error) {
	if logBoth != nil {
		logBoth(fmt.Sprintf("[jasna-studio] 正在通过「%s」预下载 LTX 模型权重（模型: %s, 分支: %s）...",
			weightDownloadMethodLabel(method), opts.Model, branch))
	}
	if onProgress != nil {
		onProgress(0, "正在通过官方程序检测缺失的模型权重清单...")
	}

	ready, missing, _, probeErr := ltxProbeOfficialFn(ctx, curDir, jasnaBin, args, env, sharedWeightDir)
	if probeErr != nil {
		if method == weightDownloadMethodAuto {
			if logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] 官方清单探测返回异常（%v），自动回退到官方原生下载...", probeErr))
			}
			_, combined, rc, runErr := ltxRunOfficialPreDownloadFn(ctx, curDir, jasnaBin, args, env, logBoth, onProgress)
			return finishOfficialPTYDownload(combined, rc, runErr, sharedWeightDir)
		}
		return nil, probeErr
	}
	if ready {
		files, _ := collectCompletedWeightFiles(sharedWeightDir)
		if len(files) > 0 {
			return files, nil
		}
	}
	if len(missing) == 0 {
		missing = requiredLTXWeightFiles(ver, opts.Model, opts.LTXFast, opts.LTXVAEEncoder, opts.LTXVAEDecoder)
	}

	var dlErr error
	if method == weightDownloadMethodAuto {
		engines := []struct {
			name string
			fn   func() error
		}{
			{"并发分段引擎", func() error { return ltxDownloadChunkedFn(ctx, sharedWeightDir, branch, missing, opts, logBoth, onProgress) }},
			{"aria2c", func() error { return ltxDownloadAria2Fn(ctx, sharedWeightDir, branch, missing, opts, logBoth, onProgress) }},
			{"hf-cli", func() error { return ltxDownloadHFCLIFn(ctx, sharedWeightDir, branch, missing, opts, logBoth, onProgress) }},
		}
		dlErr = errors.New("所有加速下载方式均失败")
		for _, eng := range engines {
			err := eng.fn()
			if err == nil {
				dlErr = nil
				break
			}
			if cancelRequested.Load() || ctx.Err() != nil {
				return nil, errors.New("用户手动取消")
			}
			dlErr = err
			if !isToolMissingError(err) && logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] %s 下载未成功（%v），正在切换下一个备用下载方式...", eng.name, err))
			}
		}
		if dlErr != nil {
			if logBoth != nil {
				logBoth("[jasna-studio] 加速下载通道均未完成，回退到官方 Jasna 原生下载...")
			}
			_, combined, rc, runErr := ltxRunOfficialPreDownloadFn(ctx, curDir, jasnaBin, args, env, logBoth, onProgress)
			return finishOfficialPTYDownload(combined, rc, runErr, sharedWeightDir)
		}
	} else {
		dlErr = runPreDownloadEngine(ctx, method, sharedWeightDir, branch, missing, opts, logBoth, onProgress)
		if dlErr != nil {
			return nil, dlErr
		}
	}

	if onProgress != nil {
		onProgress(99, "下载完成，正在通过官方 Jasna 校验文件规格...")
	}
	readyAfter, missingAfter, _, verifyErr := ltxProbeOfficialFn(ctx, curDir, jasnaBin, args, env, sharedWeightDir)
	if verifyErr != nil {
		if method == weightDownloadMethodAuto {
			if logBoth != nil {
				logBoth(fmt.Sprintf("[jasna-studio] 权重校验探测异常（%v），转交官方 Jasna 补齐验证...", verifyErr))
			}
			_, combined, rc, runErr := ltxRunOfficialPreDownloadFn(ctx, curDir, jasnaBin, args, env, logBoth, onProgress)
			return finishOfficialPTYDownload(combined, rc, runErr, sharedWeightDir)
		}
		return nil, verifyErr
	}
	if readyAfter {
		files, parts := collectCompletedWeightFiles(sharedWeightDir)
		if len(parts) == 0 && len(files) > 0 {
			return files, nil
		}
	}

	if method == weightDownloadMethodAuto {
		if logBoth != nil {
			logBoth(fmt.Sprintf("[jasna-studio] 官方校验检测到仍有缺失或未通过校验的文件 (%s)，交由官方 Jasna 补齐...", strings.Join(missingAfter, ", ")))
		}
		_, combined, rc, runErr := ltxRunOfficialPreDownloadFn(ctx, curDir, jasnaBin, args, env, logBoth, onProgress)
		return finishOfficialPTYDownload(combined, rc, runErr, sharedWeightDir)
	}
	if len(missingAfter) > 0 {
		return nil, fmt.Errorf("下载完成但官方 Jasna 校验未通过，仍缺失或无效的文件: %s", strings.Join(missingAfter, ", "))
	}
	return nil, errors.New("下载完成但官方 Jasna 校验未确认通过，请尝试「官方 Jasna 原生下载」或重试")
}

func finishOfficialPTYDownload(combined string, rc int, runErr error, sharedWeightDir string) ([]officialVerifiedWeightFile, error) {
	files, clsErr := classifyOfficialPreDownloadOutcome(combined, rc, sharedWeightDir)
	if clsErr != nil {
		if runErr != nil && !strings.Contains(clsErr.Error(), runErr.Error()) && !strings.Contains(combined, "\n") && strings.TrimSpace(combined) == "" {
			return nil, fmt.Errorf("%s (%v)", clsErr.Error(), runErr)
		}
		return nil, clsErr
	}
	return files, nil
}
