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
	"strings"
	"sync"
	"syscall"
	"time"
)

type DownloadItemStatus struct {
	Index        int     `json:"index"`
	URL          string  `json:"url"`
	FileName     string  `json:"file_name"`
	OutputPath   string  `json:"output_path"`
	Stage        string  `json:"stage"`
	Progress     float64 `json:"progress"`
	Detail       string  `json:"detail,omitempty"`
	SizeBytes    int64   `json:"size_bytes,omitempty"`
	Error        string  `json:"error,omitempty"`
	SkipExisting *bool   `json:"skip_existing,omitempty"`
	SkipProbe    *bool   `json:"skip_probe,omitempty"`
}

type DownloadAppendBatch struct {
	Concurrency int                  `json:"concurrency,omitempty"`
	Items       []DownloadItemStatus `json:"items"`
}

type DownloadSubmitResult struct {
	Batch             DownloadBatchStatus `json:"batch"`
	Merged            bool                `json:"merged,omitempty"`
	AddedCount        int                 `json:"added_count"`
	SkippedDuplicates int                 `json:"skipped_duplicates,omitempty"`
}

type DownloadSubmitRequest struct {
	Manifest DownloadManifest    `json:"manifest"`
	Status   DownloadBatchStatus `json:"status"`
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

func clampDownloadConcurrency(v int) int {
	if v <= 0 {
		return 2
	}
	if v > 4 {
		return 4
	}
	return v
}

func withDownloadQueueLock(fn func() error) error {
	if err := os.MkdirAll(downloadStateBase, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(downloadStateBase, "queue.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := flockWait(f, true, 30*time.Second); err != nil {
		return err
	}
	return fn()
}

func appendFileNameVariant(outPath string, used map[string]bool) string {
	dir := filepath.Dir(outPath)
	base := filepath.Base(outPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		if !used[strings.ToLower(cand)] {
			return cand
		}
	}
	return outPath
}

func dedupeAndPrepareAppendItems(existing, incoming []DownloadItemStatus, skipExisting, skipProbe bool) (added []DownloadItemStatus, skippedDup int) {
	type activeKey struct {
		pathLower string
		url       string
	}
	activeKeys := make(map[activeKey]bool, len(existing))
	usedPaths := make(map[string]bool, len(existing)+len(incoming))
	for _, it := range existing {
		lp := strings.ToLower(it.OutputPath)
		usedPaths[lp] = true
		if it.Stage == "" || it.Stage == "pending" || it.Stage == "downloading" {
			activeKeys[activeKey{pathLower: lp, url: it.URL}] = true
		}
	}

	nextIdx := len(existing)
	for _, raw := range incoming {
		lp := strings.ToLower(raw.OutputPath)
		if activeKeys[activeKey{pathLower: lp, url: raw.URL}] {
			skippedDup++
			continue
		}
		outPath := raw.OutputPath
		fileName := raw.FileName
		if usedPaths[lp] {
			outPath = appendFileNameVariant(outPath, usedPaths)
			fileName = filepath.Base(outPath)
		}
		usedPaths[strings.ToLower(outPath)] = true
		activeKeys[activeKey{pathLower: strings.ToLower(outPath), url: raw.URL}] = true

		se := skipExisting
		sp := skipProbe
		if raw.SkipExisting != nil {
			se = *raw.SkipExisting
		}
		if raw.SkipProbe != nil {
			sp = *raw.SkipProbe
		}

		added = append(added, DownloadItemStatus{
			Index:        nextIdx,
			URL:          raw.URL,
			FileName:     fileName,
			OutputPath:   outPath,
			Stage:        "pending",
			Progress:     0,
			SkipExisting: &se,
			SkipProbe:    &sp,
		})
		nextIdx++
	}
	return added, skippedDup
}

func loadAppendQueue(batchDir string) []DownloadAppendBatch {
	var q []DownloadAppendBatch
	_ = loadJSON(filepath.Join(batchDir, "append_queue.json"), &q)
	return q
}

func overlayAppendQueueStatus(b *DownloadBatchStatus, batchDir string) {
	q := loadAppendQueue(batchDir)
	if len(q) == 0 {
		return
	}
	for _, entry := range q {
		if entry.Concurrency >= 1 && entry.Concurrency <= 4 {
			b.Concurrency = entry.Concurrency
		}
		added, _ := dedupeAndPrepareAppendItems(b.Items, entry.Items, b.SkipExisting, b.SkipProbe)
		b.Items = append(b.Items, added...)
	}
	recomputeDownloadStatus(&DownloadBatchStatus{}, b, false)
}

func recomputeDownloadStatus(prev, dst *DownloadBatchStatus, terminal bool) {
	_ = prev
	total := len(dst.Items)
	completed, failed, running := 0, 0, 0
	var pctSum float64
	for _, it := range dst.Items {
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
	dst.Total = total
	dst.Completed = completed
	dst.Failed = failed
	dst.Running = running
	if total > 0 {
		dst.Progress = math.Round((pctSum/float64(total))*10) / 10
	} else {
		dst.Progress = 0
	}
	if !terminal && (dst.Stage == "succeeded" || dst.Stage == "partial" || dst.Stage == "failed" || dst.Stage == "cancelled") {
		dst.Stage = "downloading"
		dst.FinishedAt = ""
	}
}

func findActiveWorkerDownloadBatchLocked(isAlive func(string) bool) (batchID, batchDir, tmuxName string, st DownloadBatchStatus, found bool) {
	paths, _ := filepath.Glob(filepath.Join(downloadStateBase, "dl_*", "status.json"))
	type cand struct {
		id       string
		dir      string
		tmuxName string
		st       DownloadBatchStatus
	}
	var cands []cand
	for _, stPath := range paths {
		var b DownloadBatchStatus
		if loadJSON(stPath, &b) != nil {
			continue
		}
		if b.Stage != "queued" && b.Stage != "downloading" {
			continue
		}
		bdir := filepath.Dir(stPath)
		bid := b.ID
		if bid == "" {
			bid = filepath.Base(bdir)
			b.ID = bid
		}
		tname := b.TmuxSession
		if tname == "" {
			tname = "cw_" + bid
		}
		if !isAlive(tname) {
			continue
		}
		cands = append(cands, cand{id: bid, dir: bdir, tmuxName: tname, st: b})
	}
	if len(cands) == 0 {
		return "", "", "", DownloadBatchStatus{}, false
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].st.CreatedAt != cands[j].st.CreatedAt {
			return cands[i].st.CreatedAt < cands[j].st.CreatedAt
		}
		return cands[i].id < cands[j].id
	})
	chosen := cands[0]
	return chosen.id, chosen.dir, chosen.tmuxName, chosen.st, true
}

func submitDownloadLocked(
	req DownloadSubmitRequest,
	isAlive func(string) bool,
	launchFn func(tmuxName, bid string) error,
) (*DownloadSubmitResult, error) {
	bid := req.Manifest.BatchID
	if bid == "" {
		bid = req.Status.ID
	}
	if bid == "" {
		return nil, errors.New("missing batch_id")
	}

	req.Manifest.TargetDir = expandHomeTilde(req.Manifest.TargetDir)
	req.Status.TargetDir = expandHomeTilde(req.Status.TargetDir)
	targetDir := strings.TrimSpace(req.Manifest.TargetDir)
	if targetDir == "" {
		targetDir = strings.TrimSpace(req.Status.TargetDir)
	}
	if targetDir != "" {
		if _, err := ensureDirReady(targetDir, 0o755); err != nil {
			return nil, fmt.Errorf("创建目标下载目录失败 (%s): %w", targetDir, err)
		}
	}
	for i := range req.Manifest.Items {
		req.Manifest.Items[i].OutputPath = expandHomeTilde(req.Manifest.Items[i].OutputPath)
	}
	for i := range req.Status.Items {
		req.Status.Items[i].OutputPath = expandHomeTilde(req.Status.Items[i].OutputPath)
	}

	reqConc := clampDownloadConcurrency(req.Manifest.Concurrency)
	req.Manifest.Concurrency = reqConc
	req.Status.Concurrency = reqConc

	if _, activeDir, _, activeSt, found := findActiveWorkerDownloadBatchLocked(isAlive); found {
		preview := activeSt
		existingQueue := loadAppendQueue(activeDir)
		combinedItems := append([]DownloadItemStatus(nil), activeSt.Items...)
		for _, qEntry := range existingQueue {
			if qEntry.Concurrency >= 1 && qEntry.Concurrency <= 4 {
				preview.Concurrency = qEntry.Concurrency
			}
			prevAdded, _ := dedupeAndPrepareAppendItems(combinedItems, qEntry.Items, activeSt.SkipExisting, activeSt.SkipProbe)
			combinedItems = append(combinedItems, prevAdded...)
		}

		incoming := req.Status.Items
		if len(incoming) == 0 {
			incoming = req.Manifest.Items
		}
		added, skipped := dedupeAndPrepareAppendItems(combinedItems, incoming, req.Manifest.SkipExisting, req.Manifest.SkipProbe)
		if len(added) > 0 || reqConc != preview.Concurrency {
			newQueue := append(existingQueue, DownloadAppendBatch{
				Concurrency: reqConc,
				Items:       added,
			})
			if err := saveJSONAtomic(filepath.Join(activeDir, "append_queue.json"), newQueue); err != nil {
				return nil, err
			}
			preview.Concurrency = reqConc
		}
		combinedItems = append(combinedItems, added...)
		preview.Items = combinedItems
		preview.TmuxAlive = true
		preview.UpdatedAt = utcNow()
		recomputeDownloadStatus(nil, &preview, false)

		return &DownloadSubmitResult{
			Batch:             preview,
			Merged:            true,
			AddedCount:        len(added),
			SkippedDuplicates: skipped,
		}, nil
	}

	batchDir := filepath.Join(downloadStateBase, bid)
	if err := os.MkdirAll(batchDir, 0o700); err != nil {
		return nil, err
	}
	if err := saveJSONAtomic(filepath.Join(batchDir, "manifest.json"), req.Manifest); err != nil {
		return nil, err
	}
	if err := saveJSONAtomic(filepath.Join(batchDir, "status.json"), req.Status); err != nil {
		return nil, err
	}
	tmuxName := req.Status.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + bid
	}
	if err := launchFn(tmuxName, bid); err != nil {
		return nil, err
	}
	req.Status.TmuxAlive = true
	return &DownloadSubmitResult{
		Batch:      req.Status,
		Merged:     false,
		AddedCount: len(req.Status.Items),
	}, nil
}

func cmdDownloadSubmit() error {
	var req DownloadSubmitRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析批量下载请求失败: %w", err)
	}

	var result *DownloadSubmitResult
	err := withDownloadQueueLock(func() error {
		var subErr error
		result, subErr = submitDownloadLocked(req, tmuxAlive, func(tmuxName, bid string) error {
			if err := ensureTmux(); err != nil {
				return err
			}
			return launchTmux(tmuxName, 20000, nil, selfExePath(), "download-run", "--batch-id", bid)
		})
		return subErr
	})
	if err != nil {
		return err
	}
	b, _ := json.Marshal(result)
	fmt.Println(downloadSubmitSentinel + string(b))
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for range sigCh {
			cancel()
		}
	}()
	defer func() {
		signal.Stop(sigCh)
		close(sigCh)
	}()

	return runDownloadBatch(ctx, batchID)
}

func runDownloadBatch(ctx context.Context, batchID string) error {
	batchDir := filepath.Join(downloadStateBase, batchID)
	manifestPath := filepath.Join(batchDir, "manifest.json")
	statusPath := filepath.Join(batchDir, "status.json")
	logPath := filepath.Join(batchDir, "batch.log")
	appendQueuePath := filepath.Join(batchDir, "append_queue.json")

	var manifest DownloadManifest
	if err := loadJSON(manifestPath, &manifest); err != nil {
		return err
	}
	manifest.TargetDir = expandHomeTilde(manifest.TargetDir)
	for i := range manifest.Items {
		manifest.Items[i].OutputPath = expandHomeTilde(manifest.Items[i].OutputPath)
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

	if manifest.TargetDir != "" {
		if _, err := ensureDirReady(manifest.TargetDir, 0o755); err != nil {
			return err
		}
	}

	var mu sync.Mutex
	maxWorkers := clampDownloadConcurrency(manifest.Concurrency)
	manifest.Concurrency = maxWorkers
	statusData.Concurrency = maxWorkers

	logLine := func(msg string) {
		ts := time.Now().Format("2006-01-02 15:04:05")
		line := fmt.Sprintf("[%s] %s", ts, msg)
		fmt.Println(line)
		appendLog(logPath, line)
	}

	recomputeLocked := func(terminal bool) {
		recomputeDownloadStatus(nil, &statusData, terminal)
		statusData.UpdatedAt = utcNow()
		if terminal {
			switch {
			case ctx.Err() != nil:
				statusData.Stage = "cancelled"
			case statusData.Failed == 0:
				statusData.Stage = "succeeded"
			case statusData.Completed > 0:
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

	// drainAppendsLocked MUST be called while holding withDownloadQueueLock AND mu.
	drainAppendsLocked := func() int {
		if !fileExists(appendQueuePath) {
			return 0
		}
		queue := loadAppendQueue(batchDir)
		_ = os.Remove(appendQueuePath)
		if len(queue) == 0 {
			return 0
		}
		totalAdded := 0
		for _, entry := range queue {
			if entry.Concurrency >= 1 && entry.Concurrency <= 4 {
				maxWorkers = entry.Concurrency
				manifest.Concurrency = maxWorkers
				statusData.Concurrency = maxWorkers
			}
			added, _ := dedupeAndPrepareAppendItems(statusData.Items, entry.Items, manifest.SkipExisting, manifest.SkipProbe)
			if len(added) > 0 {
				statusData.Items = append(statusData.Items, added...)
				manifest.Items = append(manifest.Items, added...)
				totalAdded += len(added)
			}
		}
		_ = saveJSONAtomic(manifestPath, manifest)
		recomputeLocked(false)
		writeStatusLocked()
		if totalAdded > 0 {
			logLine(fmt.Sprintf("[jasna-studio] 已融合追加 %d 个下载任务到当前队列 (总计 %d 项, 并发 %d 线程)", totalAdded, len(statusData.Items), maxWorkers))
		} else {
			logLine(fmt.Sprintf("[jasna-studio] 已同步下载队列并发设置: %d 线程", maxWorkers))
		}
		return totalAdded
	}

	mu.Lock()
	statusData.Stage = "downloading"
	if statusData.StartedAt == "" {
		statusData.StartedAt = utcNow()
	}
	recomputeLocked(false)
	writeStatusLocked()
	logLine(fmt.Sprintf("[jasna-studio] 开始批量下载: 共 %d 项, 并发 %d, 目标目录: %s", len(statusData.Items), maxWorkers, manifest.TargetDir))
	mu.Unlock()

	cancelLogged := false
	activeWorkers := 0
	doneCh := make(chan struct{}, 16)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil && !cancelLogged {
			mu.Lock()
			logLine("[jasna-studio] 收到终止信号，正在取消未完成的下载任务...")
			mu.Unlock()
			cancelLogged = true
		}

		if ctx.Err() == nil && fileExists(appendQueuePath) {
			_ = withDownloadQueueLock(func() error {
				mu.Lock()
				drainAppendsLocked()
				mu.Unlock()
				return nil
			})
		}

		// Dispatch pending items up to the strict maxWorkers concurrency cap.
		for ctx.Err() == nil {
			mu.Lock()
			if activeWorkers >= maxWorkers {
				mu.Unlock()
				break
			}
			nextIdx := -1
			for i := range statusData.Items {
				if statusData.Items[i].Stage == "pending" {
					nextIdx = i
					break
				}
			}
			if nextIdx < 0 {
				mu.Unlock()
				break
			}
			// Transition to downloading BEFORE unlocking & spawning goroutine to avoid double-dispatch.
			statusData.Items[nextIdx].Stage = "downloading"
			statusData.Items[nextIdx].Progress = 0
			statusData.Items[nextIdx].Detail = "正在启动下载..."
			statusData.Items[nextIdx].Error = ""
			recomputeLocked(false)
			writeStatusLocked()
			activeWorkers++
			mu.Unlock()

			idxCopy := nextIdx
			go func() {
				defer func() {
					doneCh <- struct{}{}
				}()
				runOneDownload(ctx, idxCopy, &manifest, &statusData, &mu, logLine, recomputeLocked, writeStatusLocked)
			}()
		}

		if activeWorkers > 0 {
			select {
			case <-doneCh:
				activeWorkers--
			case <-ticker.C:
			}
			continue
		}

		// Zero active workers: check append_queue & finalize atomically under queue.lock to prevent exit race.
		morePending := false
		_ = withDownloadQueueLock(func() error {
			mu.Lock()
			defer mu.Unlock()
			if ctx.Err() == nil {
				drainAppendsLocked()
				for i := range statusData.Items {
					if statusData.Items[i].Stage == "pending" {
						morePending = true
						break
					}
				}
			}
			if !morePending {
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
				logLine(fmt.Sprintf("[jasna-studio] 批量下载结束: 状态=%s, 成功=%d/%d, 失败=%d", statusData.Stage, statusData.Completed, statusData.Total, statusData.Failed))
			}
			return nil
		})
		if morePending {
			continue
		}
		break
	}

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
	skipExisting := manifest.SkipExisting
	if it.SkipExisting != nil {
		skipExisting = *it.SkipExisting
	}
	skipProbe := manifest.SkipProbe
	if it.SkipProbe != nil {
		skipProbe = *it.SkipProbe
	}
	if ctx.Err() != nil {
		it.Stage = "cancelled"
		it.Detail = "已取消"
		recomputeLocked(false)
		writeStatusLocked()
		mu.Unlock()
		return
	}
	if _, err := ensureDirReady(filepath.Dir(outPath), 0o755); err != nil {
		it.Stage = "failed"
		it.Error = truncateStr(err.Error(), 240)
		it.Detail = it.Error
		recomputeLocked(false)
		writeStatusLocked()
		logLine(fmt.Sprintf("[FAIL] #%d %s: %v", idx+1, fname, err))
		mu.Unlock()
		return
	}
	if skipExisting {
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

	err := downloadFileHTTP(ctx, rawURL, outPath, skipProbe, func(msg string) {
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
		var modUnix int64
		if st, stErr := os.Stat(outPath); stErr == nil {
			sz = st.Size()
			modUnix = st.ModTime().Unix()
		}
		indexBase := strings.TrimSpace(manifest.TargetDir)
		if indexBase == "" {
			indexBase = filepath.Dir(outPath)
		}
		recordSourceIndex(filepath.Join(indexBase, ".jasna-stage"), "url:"+strings.TrimSpace(rawURL), outPath, sz, modUnix)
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
	if _, err := ensureDirReady(filepath.Dir(outPath), 0o755); err != nil {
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
		if !videoProbeFn(partPath) {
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

func collectDownloadBatches() ([]DownloadBatchStatus, bool) {
	paths, _ := filepath.Glob(filepath.Join(downloadStateBase, "dl_*", "status.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	batches := []DownloadBatchStatus{}
	hasActive := false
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
		if alive && (b.Stage == "queued" || b.Stage == "downloading") {
			overlayAppendQueueStatus(&b, filepath.Dir(stPath))
		}
		if !alive && (b.Stage == "queued" || b.Stage == "downloading") {
			b.Stage = "failed"
			if b.FinishedAt == "" {
				b.FinishedAt = utcNow()
			}
			if b.Error == "" {
				b.Error = "后台下载进程意外退出，请检查下载日志"
			}
		}
		if b.Stage == "queued" || b.Stage == "downloading" {
			hasActive = true
		}
		batches = append(batches, b)
	}
	sort.SliceStable(batches, func(i, j int) bool {
		return batches[i].CreatedAt > batches[j].CreatedAt
	})
	return batches, hasActive
}

func cmdDownloadList() error {
	batches, _ := collectDownloadBatches()
	raw, _ := json.Marshal(batches)
	fmt.Println(downloadsListSentinel + string(raw))
	return nil
}

func collectDownloadLogs(batchID string, tailLines int) (map[string]any, bool, string) {
	tailLines = normalizeTailLines(tailLines)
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
	return payload, alive, b.Stage
}

func cmdDownloadLogs(args []string) error {
	var batchID string
	tailLines := 200
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--batch-id":
			if i+1 < len(args) {
				batchID = args[i+1]
				i++
			}
		case "--tail":
			if i+1 < len(args) {
				tailLines = parseTailArg(args[i+1], tailLines)
				i++
			}
		}
	}
	payload, _, _ := collectDownloadLogs(batchID, tailLines)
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
		bdir := filepath.Dir(stPath)
		overlayAppendQueueStatus(&b, bdir)
		_ = os.Remove(filepath.Join(bdir, "append_queue.json"))
		now := utcNow()
		for i := range b.Items {
			if b.Items[i].Stage == "pending" || b.Items[i].Stage == "downloading" {
				b.Items[i].Stage = "cancelled"
				b.Items[i].Detail = "用户手动取消"
			}
		}
		recomputeDownloadStatus(nil, &b, true)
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
