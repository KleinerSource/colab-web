package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DownloadItemStatus struct {
	Index      int     `json:"index"`
	URL        string  `json:"url"`
	FileName   string  `json:"file_name"`
	OutputPath string  `json:"output_path"`
	Stage      string  `json:"stage"`
	Progress   float64 `json:"progress"`
	Detail     string  `json:"detail,omitempty"`
	SizeBytes  int64   `json:"size_bytes,omitempty"`
	Error      string  `json:"error,omitempty"`
}

type DownloadBatchStatus struct {
	ID           string               `json:"id"`
	TabID        string               `json:"tab_id"`
	TmuxSession  string               `json:"tmux_session"`
	Session      string               `json:"session"`
	TargetDir    string               `json:"target_dir"`
	Concurrency  int                  `json:"concurrency"`
	SkipExisting bool                 `json:"skip_existing"`
	SkipProbe    bool                 `json:"skip_probe"`
	Stage        string               `json:"stage"`
	Total        int                  `json:"total"`
	Completed    int                  `json:"completed"`
	Failed       int                  `json:"failed"`
	Running      int                  `json:"running"`
	Progress     float64              `json:"progress"`
	TmuxAlive    bool                 `json:"tmux_alive"`
	CreatedAt    string               `json:"created_at,omitempty"`
	StartedAt    string               `json:"started_at,omitempty"`
	UpdatedAt    string               `json:"updated_at,omitempty"`
	FinishedAt   string               `json:"finished_at,omitempty"`
	DurationSec  int64                `json:"duration_sec"`
	Error        string               `json:"error,omitempty"`
	Items        []DownloadItemStatus `json:"items"`
}

type DownloadManifest struct {
	BatchID      string               `json:"batch_id"`
	Session      string               `json:"session"`
	TargetDir    string               `json:"target_dir"`
	Concurrency  int                  `json:"concurrency"`
	SkipExisting bool                 `json:"skip_existing"`
	SkipProbe    bool                 `json:"skip_probe"`
	Items        []DownloadItemStatus `json:"items"`
}

func fmtSizeBytes(n int64) string {
	val := float64(n)
	if val < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		val /= 1024.0
		if val < 1024.0 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", val, unit)
		}
	}
	return fmt.Sprintf("%.1f TB", val)
}

func fmtSpeed(bytesPerSec float64) string {
	if bytesPerSec < 1024 {
		return fmt.Sprintf("%.0f B/s", bytesPerSec)
	}
	val := bytesPerSec / 1024.0
	if val < 1024 {
		return fmt.Sprintf("%.1f KB/s", val)
	}
	val /= 1024.0
	if val < 1024 {
		return fmt.Sprintf("%.1f MB/s", val)
	}
	return fmt.Sprintf("%.2f GB/s", val/1024.0)
}

func fmtETA(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func cmdDownloadSubmit() error {
	var req struct {
		Manifest DownloadManifest    `json:"manifest"`
		Status   DownloadBatchStatus `json:"status"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析批量下载请求失败: %w", err)
	}
	bid := req.Manifest.BatchID
	if bid == "" {
		bid = req.Status.ID
	}
	if bid == "" {
		return errors.New("missing batch_id")
	}
	batchDir := filepath.Join(downloadStateBase, bid)
	if err := os.MkdirAll(batchDir, 0o700); err != nil {
		return err
	}
	if err := saveJSONAtomic(filepath.Join(batchDir, "manifest.json"), req.Manifest); err != nil {
		return err
	}
	if err := saveJSONAtomic(filepath.Join(batchDir, "status.json"), req.Status); err != nil {
		return err
	}
	if err := ensureTmux(); err != nil {
		return err
	}
	tmuxName := req.Status.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + bid
	}
	if err := launchTmux(tmuxName, 20000, nil, selfExePath(), "download-run", "--batch-id", bid); err != nil {
		return err
	}
	fmt.Println("__DOWNLOAD_BATCH_LAUNCHED__")
	return nil
}

func cmdDownloadRun(args []string) error {
	var batchID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--batch-id" && i+1 < len(args) {
			batchID = args[i+1]
			i++
		}
	}
	if batchID == "" {
		return errors.New("missing --batch-id")
	}
	batchDir := filepath.Join(downloadStateBase, batchID)
	manifestPath := filepath.Join(batchDir, "manifest.json")
	statusPath := filepath.Join(batchDir, "status.json")
	logPath := filepath.Join(batchDir, "batch.log")

	var manifest DownloadManifest
	if err := loadJSON(manifestPath, &manifest); err != nil {
		return err
	}
	var statusData DownloadBatchStatus
	if err := loadJSON(statusPath, &statusData); err != nil {
		statusData = DownloadBatchStatus{
			ID:           manifest.BatchID,
			TabID:        manifest.BatchID,
			TmuxSession:  "cw_" + manifest.BatchID,
			Session:      manifest.Session,
			TargetDir:    manifest.TargetDir,
			Concurrency:  manifest.Concurrency,
			SkipExisting: manifest.SkipExisting,
			SkipProbe:    manifest.SkipProbe,
			Stage:        "downloading",
			Items:        manifest.Items,
			CreatedAt:    utcNow(),
			StartedAt:    utcNow(),
		}
	}

	if err := os.MkdirAll(manifest.TargetDir, 0o755); err != nil {
		return err
	}

	var mu sync.Mutex
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logLine := func(msg string) {
		ts := time.Now().Format("2006-01-02 15:04:05")
		line := fmt.Sprintf("[%s] %s", ts, msg)
		fmt.Println(line)
		appendLog(logPath, line)
	}

	recomputeLocked := func(terminal bool) {
		total := len(statusData.Items)
		completed, failed, running := 0, 0, 0
		var pctSum float64
		for _, it := range statusData.Items {
			switch it.Stage {
			case "succeeded":
				completed++
				pctSum += 100.0
			case "failed", "cancelled":
				failed++
				pctSum += it.Progress
			case "downloading":
				running++
				pctSum += it.Progress
			}
		}
		statusData.Total = total
		statusData.Completed = completed
		statusData.Failed = failed
		statusData.Running = running
		if total > 0 {
			statusData.Progress = math.Round((pctSum/float64(total))*10) / 10
		} else {
			statusData.Progress = 0
		}
		statusData.UpdatedAt = utcNow()
		if terminal {
			switch {
			case ctx.Err() != nil:
				statusData.Stage = "cancelled"
			case failed == 0:
				statusData.Stage = "succeeded"
			case completed > 0:
				statusData.Stage = "partial"
			default:
				statusData.Stage = "failed"
			}
			statusData.FinishedAt = statusData.UpdatedAt
		}
	}

	writeStatusLocked := func() {
		_ = saveJSONAtomic(statusPath, statusData)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for sig := range sigCh {
			mu.Lock()
			logLine(fmt.Sprintf("收到终止信号 (%v)，正在取消未完成的下载任务...", sig))
			mu.Unlock()
			cancel()
		}
	}()
	defer func() {
		signal.Stop(sigCh)
		close(sigCh)
	}()

	mu.Lock()
	statusData.Stage = "downloading"
	if statusData.StartedAt == "" {
		statusData.StartedAt = utcNow()
	}
	recomputeLocked(false)
	writeStatusLocked()
	logLine(fmt.Sprintf("[colab-web] 开始批量下载: 共 %d 项, 并发 %d, 目标目录: %s", len(statusData.Items), manifest.Concurrency, manifest.TargetDir))
	mu.Unlock()

	workers := manifest.Concurrency
	if workers < 1 {
		workers = 1
	} else if workers > 4 {
		workers = 4
	}

	jobsCh := make(chan int, len(statusData.Items))
	for i := range statusData.Items {
		jobsCh <- i
	}
	close(jobsCh)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobsCh {
				runOneDownload(ctx, idx, &manifest, &statusData, &mu, logLine, recomputeLocked, writeStatusLocked)
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	if ctx.Err() != nil {
		for i := range statusData.Items {
			if statusData.Items[i].Stage == "pending" || statusData.Items[i].Stage == "downloading" {
				statusData.Items[i].Stage = "cancelled"
				statusData.Items[i].Detail = "用户手动取消"
			}
		}
	}
	recomputeLocked(true)
	writeStatusLocked()
	logLine(fmt.Sprintf("[colab-web] 批量下载结束: 状态=%s, 成功=%d/%d, 失败=%d", statusData.Stage, statusData.Completed, statusData.Total, statusData.Failed))
	mu.Unlock()
	return nil
}

func runOneDownload(
	ctx context.Context,
	idx int,
	manifest *DownloadManifest,
	statusData *DownloadBatchStatus,
	mu *sync.Mutex,
	logLine func(string),
	recomputeLocked func(bool),
	writeStatusLocked func(),
) {
	mu.Lock()
	it := &statusData.Items[idx]
	rawURL := it.URL
	outPath := it.OutputPath
	fname := it.FileName
	if ctx.Err() != nil {
		it.Stage = "cancelled"
		it.Detail = "已取消"
		recomputeLocked(false)
		writeStatusLocked()
		mu.Unlock()
		return
	}
	if manifest.SkipExisting {
		if st, err := os.Stat(outPath); err == nil && !st.IsDir() && st.Size() > 0 {
			it.Stage = "succeeded"
			it.Progress = 100
			it.SizeBytes = st.Size()
			it.Detail = fmt.Sprintf("文件已存在，已跳过 (%s)", fmtSizeBytes(st.Size()))
			recomputeLocked(false)
			writeStatusLocked()
			logLine(fmt.Sprintf("[SKIP] #%d %s -> %s (%s)", idx+1, fname, outPath, fmtSizeBytes(st.Size())))
			mu.Unlock()
			return
		}
	}
	it.Stage = "downloading"
	it.Progress = 0
	it.Detail = "正在启动下载..."
	it.Error = ""
	recomputeLocked(false)
	writeStatusLocked()
	logLine(fmt.Sprintf("[START] #%d %s <- %s", idx+1, fname, rawURL))
	mu.Unlock()

	err := downloadFileHTTP(ctx, rawURL, outPath, manifest.SkipProbe, func(msg string) {
		mu.Lock()
		logLine(fmt.Sprintf("[#%d %s] %s", idx+1, fname, msg))
		if strings.Contains(msg, "校验视频流") || strings.Contains(msg, "续传") {
			statusData.Items[idx].Detail = truncateStr(msg, 120)
			recomputeLocked(false)
			writeStatusLocked()
		}
		mu.Unlock()
	}, func(pct float64, detail string) {
		mu.Lock()
		statusData.Items[idx].Progress = math.Round(pct*10) / 10
		statusData.Items[idx].Detail = detail
		recomputeLocked(false)
		writeStatusLocked()
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()
	if ctx.Err() != nil {
		statusData.Items[idx].Stage = "cancelled"
		statusData.Items[idx].Detail = "用户手动取消"
		recomputeLocked(false)
		writeStatusLocked()
		return
	}
	if err != nil {
		statusData.Items[idx].Stage = "failed"
		statusData.Items[idx].Error = truncateStr(err.Error(), 240)
		statusData.Items[idx].Detail = statusData.Items[idx].Error
		logLine(fmt.Sprintf("[FAIL] #%d %s: %v", idx+1, fname, err))
	} else {
		var sz int64
		if st, stErr := os.Stat(outPath); stErr == nil {
			sz = st.Size()
		}
		statusData.Items[idx].Stage = "succeeded"
		statusData.Items[idx].Progress = 100
		statusData.Items[idx].SizeBytes = sz
		statusData.Items[idx].Detail = fmt.Sprintf("下载完成 (%s)", fmtSizeBytes(sz))
		statusData.Items[idx].Error = ""
		logLine(fmt.Sprintf("[DONE] #%d %s -> %s (%s)", idx+1, fname, outPath, fmtSizeBytes(sz)))
	}
	recomputeLocked(false)
	writeStatusLocked()
}

func downloadFileHTTP(
	ctx context.Context,
	rawURL, outPath string,
	skipProbe bool,
	logFn func(string),
	onProgress func(pct float64, detail string),
) error {
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return errors.New("只支持 HTTP 或 HTTPS 视频直链。")
	}
	absOut, err := filepath.Abs(outPath)
	if err == nil {
		outPath = absOut
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}

	lockPath := outPath + ".download.lock"
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = lockFile.Close()
		_ = os.Remove(lockPath)
	}()
	if err := flockFile(lockFile, true, true); err != nil {
		return errors.New("文件正在下载。")
	}

	if _, err := os.Lstat(outPath); err == nil {
		return fmt.Errorf("目标文件已存在：%s", outPath)
	}

	partPath := outPath + ".part"
	metaPath := partPath + ".url.sha256"
	if info, err := os.Lstat(partPath); err == nil && (info.Mode()&os.ModeSymlink) != 0 {
		return errors.New("拒绝使用符号链接临时文件。")
	}
	if info, err := os.Lstat(metaPath); err == nil && (info.Mode()&os.ModeSymlink) != 0 {
		return errors.New("拒绝使用符号链接临时文件。")
	}

	sig := computeSHA256Hex(rawURL)
	if _, err := os.Stat(partPath); err == nil {
		metaBytes, metaErr := os.ReadFile(metaPath)
		if metaErr != nil || strings.TrimSpace(string(metaBytes)) != sig {
			return errors.New("下载来源已变化，请使用另一文件名或移除旧 .part 文件。")
		}
	}
	if err := writeFileAtomic(metaPath, []byte(sig+"\n"), 0o600); err != nil {
		return err
	}

	client := &http.Client{
		Transport: &http.Transport{
			ResponseHeaderTimeout: 20 * time.Second,
			IdleConnTimeout:       30 * time.Second,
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

	if logFn != nil {
		logFn("开始下载视频。")
	}

	var lastErr error
	const maxAttempts = 5
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}

		var offset int64
		if st, err := os.Stat(partPath); err == nil && !st.IsDir() {
			offset = st.Size()
		}

		lastErr = downloadAttempt(ctx, client, rawURL, partPath, offset, logFn, onProgress)
		if lastErr == nil {
			break
		}
		if errors.Is(lastErr, context.Canceled) {
			return lastErr
		}
	}
	if lastErr != nil {
		return fmt.Errorf("下载失败（%v），保留临时文件。", lastErr)
	}

	if !skipProbe {
		if logFn != nil {
			logFn("下载传输完成，正在校验视频流...")
		}
		if !ffprobeHasVideo(partPath) {
			return errors.New("下载内容不是有效视频或没有视频流。")
		}
	} else {
		st, err := os.Stat(partPath)
		if err != nil || st.Size() == 0 {
			return errors.New("下载文件为空。")
		}
	}

	if _, err := os.Lstat(outPath); err == nil {
		return errors.New("目标文件已被其他进程创建。")
	}
	if err := os.Rename(partPath, outPath); err != nil {
		return err
	}
	_ = os.Remove(metaPath)
	if logFn != nil {
		logFn("下载完成：" + outPath)
	}
	return nil
}

func downloadAttempt(
	ctx context.Context,
	client *http.Client,
	rawURL, partPath string,
	offset int64,
	logFn func(string),
	onProgress func(pct float64, detail string),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "colab-worker/1.0")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
		_ = resp.Body.Close()
		if logFn != nil {
			logFn("服务器不支持续传，从头下载。")
		}
		_ = os.Remove(partPath)
		req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		req2.Header.Set("User-Agent", "colab-worker/1.0")
		resp, err = client.Do(req2)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		offset = 0
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	openFlags := os.O_CREATE | os.O_WRONLY
	var totalBytes int64
	if offset > 0 && resp.StatusCode == http.StatusPartialContent {
		openFlags |= os.O_APPEND
		if resp.ContentLength > 0 {
			totalBytes = offset + resp.ContentLength
		}
	} else {
		if offset > 0 && logFn != nil {
			logFn("服务器返回全量响应，从头写入文件。")
		}
		offset = 0
		openFlags |= os.O_TRUNC
		if resp.ContentLength > 0 {
			totalBytes = resp.ContentLength
		}
	}

	wf, err := os.OpenFile(partPath, openFlags, 0o600)
	if err != nil {
		return err
	}
	defer wf.Close()

	buf := make([]byte, 256*1024)
	downloadedSession := int64(0)
	curTotalDownloaded := offset
	t0 := time.Now()
	lastFlush := time.Time{}

	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := wf.Write(buf[:n]); wErr != nil {
				return wErr
			}
			downloadedSession += int64(n)
			curTotalDownloaded += int64(n)
			now := time.Now()
			if onProgress != nil && (lastFlush.IsZero() || now.Sub(lastFlush) >= 800*time.Millisecond) {
				lastFlush = now
				elapsed := now.Sub(t0).Seconds()
				if elapsed < 0.05 {
					elapsed = 0.05
				}
				bps := float64(downloadedSession) / elapsed
				if totalBytes > 0 {
					pct := float64(curTotalDownloaded) * 100.0 / float64(totalBytes)
					if pct > 100 {
						pct = 100
					}
					detail := fmt.Sprintf("%s / %s | 速度 %s", fmtSizeBytes(curTotalDownloaded), fmtSizeBytes(totalBytes), fmtSpeed(bps))
					if bps > 0 && totalBytes > curTotalDownloaded {
						rem := int(float64(totalBytes-curTotalDownloaded) / bps)
						detail += " | 剩余 " + fmtETA(rem)
					}
					onProgress(pct, detail)
				} else {
					onProgress(0, fmt.Sprintf("已下载 %s | 速度 %s", fmtSizeBytes(curTotalDownloaded), fmtSpeed(bps)))
				}
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	return wf.Sync()
}

func cmdDownloadList() error {
	paths, _ := filepath.Glob(filepath.Join(downloadStateBase, "dl_*", "status.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	batches := []DownloadBatchStatus{}
	for _, stPath := range paths {
		var b DownloadBatchStatus
		if loadJSON(stPath, &b) != nil {
			continue
		}
		tname := b.TmuxSession
		if tname == "" {
			tname = "cw_" + b.ID
		}
		alive := tmuxAlive(tname)
		b.TmuxAlive = alive
		if !alive && (b.Stage == "queued" || b.Stage == "downloading") {
			b.Stage = "failed"
			if b.FinishedAt == "" {
				b.FinishedAt = utcNow()
			}
			if b.Error == "" {
				b.Error = "后台下载进程意外退出，请检查下载日志"
			}
		}
		batches = append(batches, b)
	}
	sort.SliceStable(batches, func(i, j int) bool {
		return batches[i].CreatedAt > batches[j].CreatedAt
	})
	raw, _ := json.Marshal(batches)
	fmt.Println(downloadsListSentinel + string(raw))
	return nil
}

func cmdDownloadLogs(args []string) error {
	var batchID string
	tailLines := 300
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--batch-id":
			if i+1 < len(args) {
				batchID = args[i+1]
				i++
			}
		case "--tail":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					tailLines = n
				}
				i++
			}
		}
	}
	dir := filepath.Join(downloadStateBase, batchID)
	var b DownloadBatchStatus
	_ = loadJSON(filepath.Join(dir, "status.json"), &b)
	tmuxName := b.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + batchID
	}
	alive := tmuxAlive(tmuxName)
	logTxt := readTailLines(filepath.Join(dir, "batch.log"), tailLines)
	paneTxt := ""
	if alive {
		paneTxt = captureTmuxPane(tmuxName, -100)
	}
	payload := map[string]any{
		"batch_id":   batchID,
		"tmux_alive": alive,
		"stage":      b.Stage,
		"log_text":   logTxt,
		"pane_text":  paneTxt,
	}
	raw, _ := json.Marshal(payload)
	fmt.Println(downloadLogsSentinel + string(raw))
	return nil
}

func cmdDownloadCancel(args []string) error {
	var batchID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--batch-id" && i+1 < len(args) {
			batchID = args[i+1]
			i++
		}
	}
	stPath := filepath.Join(downloadStateBase, batchID, "status.json")
	var b DownloadBatchStatus
	stLoaded := loadJSON(stPath, &b) == nil
	tmuxName := "cw_" + batchID
	if stLoaded && b.TmuxSession != "" {
		tmuxName = b.TmuxSession
	}
	if tmuxAlive(tmuxName) {
		_ = exec.Command("tmux", "send-keys", "-t", "="+tmuxName, "C-c").Run()
		time.Sleep(800 * time.Millisecond)
		_ = exec.Command("tmux", "kill-session", "-t", "="+tmuxName).Run()
	}
	if stLoaded {
		now := utcNow()
		for i := range b.Items {
			if b.Items[i].Stage == "pending" || b.Items[i].Stage == "downloading" {
				b.Items[i].Stage = "cancelled"
				b.Items[i].Detail = "用户手动取消"
			}
		}
		b.Stage = "cancelled"
		b.Running = 0
		b.UpdatedAt = now
		b.FinishedAt = now
		_ = saveJSONAtomic(stPath, b)
	}
	fmt.Println("__DOWNLOAD_CANCEL_OK__")
	return nil
}

var reWorkerDownloadBatchID = regexp.MustCompile(`^dl_[a-f0-9]{8}$`)

func deleteDownloadBatch(batchID string) error {
	batchID = strings.TrimSpace(batchID)
	if !reWorkerDownloadBatchID.MatchString(batchID) {
		return errors.New("无效的下载批次 ID")
	}
	if tmuxAlive("cw_" + batchID) {
		return fmt.Errorf("下载任务 %s 正在运行，请先停止后再删除记录", batchID)
	}
	bdir := filepath.Join(downloadStateBase, batchID)
	var b DownloadBatchStatus
	if loadJSON(filepath.Join(bdir, "status.json"), &b) == nil {
		if b.Stage == "queued" || b.Stage == "downloading" {
			return fmt.Errorf("下载任务 %s 正在进行中，无法删除记录", batchID)
		}
	}
	// Only remove /tmp/colab-web-downloads/<batchID> metadata & logs; never delete downloaded media files.
	if err := os.RemoveAll(bdir); err != nil {
		return fmt.Errorf("删除下载记录目录失败: %w", err)
	}
	return nil
}

func cmdDownloadDelete(args []string) error {
	var batchID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--batch-id" && i+1 < len(args) {
			batchID = args[i+1]
			i++
		}
	}
	if err := deleteDownloadBatch(batchID); err != nil {
		return err
	}
	fmt.Println("__DOWNLOAD_DELETE_OK__")
	return nil
}
