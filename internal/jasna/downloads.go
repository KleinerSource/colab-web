package jasna

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
)

const (
	downloadSubmitSentinel = "__COLAB_WEB_DOWNLOAD_SUBMIT__"
	downloadsListSentinel  = "__COLAB_WEB_DOWNLOADS_LIST__"
	downloadLogsSentinel   = "__COLAB_WEB_DOWNLOAD_LOGS__"
	maxDownloadBatchURLs   = 50
)

var reBatchID = regexp.MustCompile(`^dl_[a-f0-9]{8}$`)

// SanitizeDownloadFileName normalizes an explicit download filename and strips unsafe characters.
func SanitizeDownloadFileName(raw string) string {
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

// ResolveDownloadItems validates a batch download request, normalizes target_dir & concurrency,
// and resolves deduplicated per-item output file paths.
func ResolveDownloadItems(req *SubmitDownloadRequest) ([]DownloadItemStatus, error) {
	if req == nil {
		return nil, errors.New("下载请求不能为空")
	}

	dir := strings.TrimSpace(req.TargetDir)
	if dir == "" {
		dir = path.Join(config.DefaultColabWorkDir, config.DefaultDownloadSubdir)
	}
	dir = strings.ReplaceAll(dir, "\\", "/")
	isTilde := dir == "~" || strings.HasPrefix(dir, "~/")
	if (!strings.HasPrefix(dir, "/") && !isTilde) || strings.ContainsAny(dir, "\r\n\x00") {
		return nil, errors.New("目标保存目录必须是以 / 或 ~/ 开头的有效路径")
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == ".." {
			return nil, errors.New("目标保存目录不能包含 .. 路径段")
		}
	}
	var cleanedDir string
	if isTilde {
		if dir == "~" {
			cleanedDir = "~"
		} else {
			sub := path.Clean(strings.TrimPrefix(dir, "~/"))
			if sub == "." {
				cleanedDir = "~"
			} else {
				cleanedDir = "~/" + strings.TrimPrefix(sub, "/")
			}
		}
	} else {
		cleanedDir = path.Clean(dir)
		if !strings.HasPrefix(cleanedDir, "/") {
			return nil, errors.New("目标保存目录无效")
		}
	}
	req.TargetDir = cleanedDir

	if req.Concurrency <= 0 {
		req.Concurrency = 2
	} else if req.Concurrency > 4 {
		req.Concurrency = 4
	}

	rawItems := make([]DownloadItemInput, 0, len(req.Items)+len(req.URLs))
	for _, it := range req.Items {
		if strings.TrimSpace(it.URL) == "" {
			continue
		}
		rawItems = append(rawItems, it)
	}
	for _, rawLine := range req.URLs {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		urlPart := line
		namePart := ""
		if idx := strings.Index(line, "|"); idx >= 0 {
			urlPart = strings.TrimSpace(line[:idx])
			namePart = strings.TrimSpace(line[idx+1:])
		}
		if urlPart == "" {
			continue
		}
		rawItems = append(rawItems, DownloadItemInput{URL: urlPart, FileName: namePart})
	}

	if len(rawItems) == 0 {
		return nil, errors.New("请至少填写一条有效视频下载 URL")
	}
	if len(rawItems) > maxDownloadBatchURLs {
		return nil, fmt.Errorf("单批最多支持 %d 条视频链接，请分批提交", maxDownloadBatchURLs)
	}

	usedNames := make(map[string]int, len(rawItems))
	items := make([]DownloadItemStatus, 0, len(rawItems))

	for i, raw := range rawItems {
		u := strings.TrimSpace(raw.URL)
		if (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) ||
			strings.ContainsAny(u, "\r\n\t \x00") {
			return nil, fmt.Errorf("第 %d 条链接无效（仅支持不含空白的 http:// 或 https:// 直链）: %s", i+1, u)
		}

		fileName := SanitizeDownloadFileName(raw.FileName)
		if fileName == "" {
			fileName, _ = DeriveVideoNames("url", u, "")
		} else if !strings.Contains(fileName, ".") {
			fileName += ".mp4"
		}

		lowerName := strings.ToLower(fileName)
		if count, exists := usedNames[lowerName]; exists {
			count++
			usedNames[lowerName] = count
			ext := path.Ext(fileName)
			stem := strings.TrimSuffix(fileName, ext)
			candidate := fmt.Sprintf("%s_%d%s", stem, count, ext)
			for usedNames[strings.ToLower(candidate)] > 0 {
				count++
				candidate = fmt.Sprintf("%s_%d%s", stem, count, ext)
			}
			fileName = candidate
			usedNames[strings.ToLower(fileName)] = 1
		} else {
			usedNames[lowerName] = 1
		}

		outPath := path.Join(req.TargetDir, fileName)
		items = append(items, DownloadItemStatus{
			Index:      i,
			URL:        u,
			FileName:   fileName,
			OutputPath: outPath,
			Stage:      "pending",
			Progress:   0,
		})
	}

	return items, nil
}

func enrichDownloadTiming(b *DownloadBatchStatus, now time.Time) {
	if b == nil {
		return
	}
	start, okStart := parseTaskTimestamp(b.StartedAt)
	if !okStart {
		start, okStart = parseTaskTimestamp(b.CreatedAt)
	}
	if !okStart {
		return
	}
	if b.Stage == "succeeded" || b.Stage == "partial" || b.Stage == "failed" || b.Stage == "cancelled" {
		end, okEnd := parseTaskTimestamp(b.FinishedAt)
		if !okEnd {
			end, okEnd = parseTaskTimestamp(b.UpdatedAt)
		}
		if okEnd && !end.Before(start) {
			b.DurationSec = int64(end.Sub(start).Seconds())
		}
		return
	}
	if !now.Before(start) {
		b.DurationSec = int64(now.Sub(start).Seconds())
	}
}

// SubmitDownloadBatch submits a batch download or merges items into the active download queue.
func (m *Manager) SubmitDownloadBatch(ctx context.Context, session string, req SubmitDownloadRequest) (*DownloadBatchStatus, error) {
	res, err := m.SubmitDownloadBatchWithMeta(ctx, session, req)
	if err != nil {
		return nil, err
	}
	b := res.Batch
	return &b, nil
}

// SubmitDownloadBatchWithMeta creates a download batch or merges into an existing active download queue,
// returning both the resulting batch status and merge/deduplication metadata.
func (m *Manager) SubmitDownloadBatchWithMeta(ctx context.Context, session string, req SubmitDownloadRequest) (*DownloadSubmitResult, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	rawTarget := strings.TrimSpace(req.TargetDir)
	if rawTarget == "" {
		workDir, _, dlDir, _ := m.sessionNodePaths(session)
		if strings.TrimSpace(dlDir) != "" {
			req.TargetDir = dlDir
		} else if strings.TrimSpace(workDir) != "" {
			req.TargetDir = path.Join(strings.TrimRight(workDir, "/"), config.DefaultDownloadSubdir)
		}
	} else if !strings.HasPrefix(rawTarget, "/") && rawTarget != "~" && !strings.HasPrefix(rawTarget, "~/") {
		if rel := config.CleanOptionalSubdirOrUnixDir(rawTarget); rel != "" {
			workDir, _, _, _ := m.sessionNodePaths(session)
			if strings.TrimSpace(workDir) != "" {
				req.TargetDir = config.JoinWorkSubdir(workDir, rel)
			}
		}
	}
	items, err := ResolveDownloadItems(&req)
	if err != nil {
		return nil, err
	}

	skipExisting := true
	if req.SkipExisting != nil {
		skipExisting = *req.SkipExisting
	}
	skipProbe := false
	if req.SkipProbe != nil {
		skipProbe = *req.SkipProbe
	}

	batchID := "dl_" + randomHex(4)
	tmuxName := "cw_" + batchID

	nowISO := time.Now().UTC().Format(time.RFC3339)
	status := DownloadBatchStatus{
		ID:           batchID,
		TabID:        batchID,
		TmuxSession:  tmuxName,
		Session:      session,
		TargetDir:    req.TargetDir,
		Concurrency:  req.Concurrency,
		SkipExisting: skipExisting,
		SkipProbe:    skipProbe,
		Stage:        "queued",
		Total:        len(items),
		CreatedAt:    nowISO,
		StartedAt:    nowISO,
		UpdatedAt:    nowISO,
		Items:        items,
	}

	manifestObj := map[string]any{
		"batch_id":      batchID,
		"session":       session,
		"target_dir":    req.TargetDir,
		"concurrency":   req.Concurrency,
		"skip_existing": skipExisting,
		"skip_probe":    skipProbe,
		"items":         items,
	}

	payload := map[string]any{
		"manifest": manifestObj,
		"status":   status,
	}
	res, err := m.execWorker(ctx, session, []string{"download-submit"}, payload, 30)
	if err != nil {
		return nil, err
	}

	var parsed DownloadSubmitResult
	foundStructured := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, downloadSubmitSentinel); idx >= 0 {
			if jErr := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(downloadSubmitSentinel):])), &parsed); jErr == nil && parsed.Batch.ID != "" {
				foundStructured = true
				break
			}
		}
	}
	if !foundStructured {
		if !strings.Contains(res.Stdout, "__DOWNLOAD_BATCH_LAUNCHED__") {
			return nil, errors.New("启动远端批量下载任务失败")
		}
		parsed = DownloadSubmitResult{
			Batch:      status,
			Merged:     false,
			AddedCount: len(items),
		}
	}
	enrichDownloadTiming(&parsed.Batch, time.Now())

	if m.store != nil {
		_, _ = m.store.Update(func(c *config.AppConfig) {
			c.Jasna.DownloadConcurrency = req.Concurrency
		})
	}

	m.markDownloadsStaleAndRefresh(session, &parsed.Batch)
	return &parsed, nil
}

func cloneDownloadBatches(src []DownloadBatchStatus) []DownloadBatchStatus {
	if src == nil {
		return nil
	}
	out := make([]DownloadBatchStatus, len(src))
	copy(out, src)
	return out
}

func (m *Manager) markDownloadsStaleAndRefresh(session string, optimisticBatch *DownloadBatchStatus) {
	var broadcastList []DownloadBatchStatus
	m.mu.Lock()
	if ce, ok := m.downloadsCache[session]; ok {
		ce.fetchedAt = time.Time{}
		if optimisticBatch != nil {
			cloned := cloneDownloadBatches(ce.data)
			replaced := false
			for i := range cloned {
				if cloned[i].ID == optimisticBatch.ID {
					cloned[i] = *optimisticBatch
					replaced = true
					break
				}
			}
			if !replaced {
				cloned = append([]DownloadBatchStatus{*optimisticBatch}, cloned...)
			}
			ce.data = cloned
			broadcastList = cloneDownloadBatches(cloned)
		}
		m.downloadsCache[session] = ce
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		if broadcastList != nil {
			hub.broadcast(SessionStreamEvent{Type: "downloads", Downloads: broadcastList})
		}
		hub.nudge()
	}
	m.maybeNotifyActivityChanged(session)

	if m.requireOnlineSession(session) == nil {
		m.refreshDownloadsAsync(session)
	}
}

func (m *Manager) refreshDownloadsAsync(session string) {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	if _, ok := m.downloadsInflight[session]; ok {
		m.mu.Unlock()
		return
	}
	call := &downloadsInflightCall{done: make(chan struct{})}
	m.downloadsInflight[session] = call
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		ctx, cancel := context.WithTimeout(m.bgCtx, 22*time.Second)
		defer cancel()
		_, _ = m.executeAndStoreDownloads(ctx, session, call)
	}()
}

func (m *Manager) executeAndStoreDownloads(ctx context.Context, session string, call *downloadsInflightCall) ([]DownloadBatchStatus, error) {
	completed := false
	defer func() {
		if completed {
			return
		}
		m.mu.Lock()
		if cur, ok := m.downloadsInflight[session]; ok && cur == call {
			delete(m.downloadsInflight, session)
		}
		m.mu.Unlock()
		call.err = errors.New("downloads probe aborted")
		close(call.done)
	}()

	res, err := m.probeDownloadBatches(ctx, session)

	m.mu.Lock()
	if cur, ok := m.downloadsInflight[session]; ok && cur == call {
		delete(m.downloadsInflight, session)
	}
	if err == nil && res != nil {
		m.downloadsCache[session] = downloadsCacheEntry{
			data:      res,
			fetchedAt: time.Now(),
		}
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if err == nil && res != nil {
		m.maybeNotifyActivityChanged(session)
		m.checkAndNotifyDownloadTransitions(session, res)
		if hub != nil {
			hub.broadcast(SessionStreamEvent{Type: "downloads", Downloads: cloneDownloadBatches(res)})
		}
	}

	call.res = res
	call.err = err
	completed = true
	close(call.done)
	if err != nil {
		return nil, err
	}
	return cloneDownloadBatches(res), nil
}

func (m *Manager) checkAndNotifyDownloadTransitions(session string, batches []DownloadBatchStatus) {
	m.mu.Lock()
	hook := m.eventHook
	if hook == nil {
		m.mu.Unlock()
		return
	}
	if m.notifiedDownloads == nil {
		m.notifiedDownloads = make(map[string]string)
	}
	if m.downloadsSeeded == nil {
		m.downloadsSeeded = make(map[string]bool)
	}
	if !m.downloadsSeeded[session] {
		m.downloadsSeeded[session] = true
		for _, b := range batches {
			if b.Stage == "succeeded" || b.Stage == "partial" || b.Stage == "failed" || b.Stage == "cancelled" {
				m.notifiedDownloads[session+":"+b.ID] = b.Stage
			}
		}
		m.mu.Unlock()
		return
	}

	var entries []eventlog.Entry
	for _, b := range batches {
		if b.Stage != "succeeded" && b.Stage != "partial" && b.Stage != "failed" {
			continue
		}
		key := session + ":" + b.ID
		if prev, seen := m.notifiedDownloads[key]; seen && prev == b.Stage {
			continue
		}
		m.notifiedDownloads[key] = b.Stage

		detail := fmt.Sprintf("完成 %d/%d", b.Completed, b.Total)
		if b.Failed > 0 {
			detail += fmt.Sprintf("，失败 %d 条", b.Failed)
		}
		if b.TargetDir != "" {
			detail += " · 保存目录: " + b.TargetDir
		}
		if b.DurationSec > 0 {
			detail += " · 耗时 " + FormatDurationCN(b.DurationSec)
		}
		if strings.TrimSpace(b.Error) != "" {
			detail += "\n错误: " + strings.TrimSpace(b.Error)
		}

		var (
			lvl    eventlog.Level
			action string
			title  string
		)
		switch b.Stage {
		case "succeeded":
			lvl = eventlog.LevelSuccess
			action = "download.done"
			title = fmt.Sprintf("批量视频下载完成 (%d/%d)", b.Completed, b.Total)
		case "partial":
			lvl = eventlog.LevelWarning
			action = "download.partial"
			title = fmt.Sprintf("批量视频下载部分失败 (成功 %d / 失败 %d)", b.Completed, b.Failed)
		default:
			lvl = eventlog.LevelError
			action = "download.failed"
			title = fmt.Sprintf("批量视频下载失败 (%s)", b.ID)
		}

		entries = append(entries, eventlog.Entry{
			Level:     lvl,
			Category:  eventlog.CategoryDownload,
			Action:    action,
			Title:     title,
			Detail:    detail,
			Session:   session,
			TargetID:  b.ID,
			TargetTab: "files",
		})
	}
	m.mu.Unlock()

	for _, e := range entries {
		hook(e)
	}
}

// ListDownloadBatchesWithOptions lists remote batch downloads, bypassing cache when force is true.
func (m *Manager) ListDownloadBatchesWithOptions(ctx context.Context, session string, force bool) ([]DownloadBatchStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		m.InvalidateSession(session)
		return nil, err
	}

	m.mu.Lock()
	if force {
		if m.sshWatchPaused != nil && m.sshWatchPaused[session] {
			delete(m.sshWatchPaused, session)
			if hub := m.streamHubs[session]; hub != nil {
				hub.nudge()
			}
		}
	} else {
		if ce, ok := m.downloadsCache[session]; ok {
			freshTTL := 15 * time.Second
			for _, b := range ce.data {
				if b.Stage == "queued" || b.Stage == "downloading" {
					freshTTL = 1500 * time.Millisecond
					break
				}
			}
			stale := time.Since(ce.fetchedAt) >= freshTTL
			cached := cloneDownloadBatches(ce.data)
			m.mu.Unlock()
			if stale {
				m.refreshDownloadsAsync(session)
			}
			return cached, nil
		}
	}
	if call, ok := m.downloadsInflight[session]; ok {
		m.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return cloneDownloadBatches(call.res), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &downloadsInflightCall{done: make(chan struct{})}
	m.downloadsInflight[session] = call
	m.mu.Unlock()

	return m.executeAndStoreDownloads(ctx, session, call)
}

func (m *Manager) probeDownloadBatches(ctx context.Context, session string) ([]DownloadBatchStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}

	res, err := m.execWorker(ctx, session, []string{"download-list"}, nil, 20)
	if err != nil {
		return nil, err
	}

	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, downloadsListSentinel); idx >= 0 {
			var batches []DownloadBatchStatus
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(downloadsListSentinel):])), &batches); err == nil {
				now := time.Now()
				for i := range batches {
					enrichDownloadTiming(&batches[i], now)
				}
				return batches, nil
			}
		}
	}
	return []DownloadBatchStatus{}, nil
}

// GetDownloadLogs fetches log tail and live tmux pane text for a download batch.
func (m *Manager) GetDownloadLogs(ctx context.Context, session, batchID string, tailLines int) (*DownloadLogsResponse, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reBatchID.MatchString(batchID) {
		return nil, errors.New("无效的下载批次 ID")
	}
	tailLines = NormalizeLogTailLines(tailLines)

	res, err := m.execWorker(ctx, session, []string{
		"download-logs",
		"--batch-id", batchID,
		"--tail", fmt.Sprintf("%d", tailLines),
	}, nil, 15)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, downloadLogsSentinel); idx >= 0 {
			var out DownloadLogsResponse
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(downloadLogsSentinel):])), &out); err == nil {
				out.LogText = ClampTailLogText(out.LogText, tailLines)
				return &out, nil
			}
		}
	}
	return nil, errors.New("读取批量下载日志失败")
}

// CancelDownloadBatch gracefully cancels an active remote download batch.
func (m *Manager) CancelDownloadBatch(ctx context.Context, session, batchID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reBatchID.MatchString(batchID) {
		return errors.New("无效的下载批次 ID")
	}

	_, err := m.execWorker(ctx, session, []string{
		"download-cancel",
		"--batch-id", batchID,
	}, nil, 20)
	if err == nil {
		m.markDownloadsStaleAndRefresh(session, nil)
	}
	return err
}

// DeleteDownloadBatch deletes a finished/failed/cancelled download batch record and logs without deleting downloaded files.
func (m *Manager) DeleteDownloadBatch(ctx context.Context, session, batchID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reBatchID.MatchString(batchID) {
		return errors.New("无效的下载批次 ID")
	}

	res, err := m.execWorker(ctx, session, []string{
		"download-delete",
		"--batch-id", batchID,
	}, nil, 25)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "__DOWNLOAD_DELETE_OK__") {
		return errors.New("删除下载记录失败，未收到远端确认")
	}

	var broadcastList []DownloadBatchStatus
	m.mu.Lock()
	if ce, ok := m.downloadsCache[session]; ok {
		filtered := make([]DownloadBatchStatus, 0, len(ce.data))
		for _, b := range ce.data {
			if b.ID != batchID {
				filtered = append(filtered, b)
			}
		}
		ce.data = filtered
		ce.fetchedAt = time.Time{}
		m.downloadsCache[session] = ce
		broadcastList = cloneDownloadBatches(filtered)
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		if broadcastList != nil {
			hub.broadcast(SessionStreamEvent{Type: "downloads", Downloads: broadcastList})
		}
		hub.nudge()
	}
	m.maybeNotifyActivityChanged(session)

	if m.requireOnlineSession(session) == nil {
		m.refreshDownloadsAsync(session)
	}
	return nil
}
