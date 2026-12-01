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

	"colab-web/internal/config"
)

const (
	downloadStateBase     = "/tmp/colab-web-downloads"
	downloadsListSentinel = "__COLAB_WEB_DOWNLOADS_LIST__"
	downloadLogsSentinel  = "__COLAB_WEB_DOWNLOAD_LOGS__"
	maxDownloadBatchURLs  = 50
)

var reBatchID = regexp.MustCompile(`^dl_[a-f0-9]{8}$`)

const runDownloadPyScript = `#!/usr/bin/env python3
import concurrent.futures
import datetime
import json
import os
import re
import signal
import subprocess
import sys
import threading
import time

BATCH_DIR = os.path.dirname(os.path.abspath(__file__))
MANIFEST_PATH = os.path.join(BATCH_DIR, "manifest.json")
STATUS_PATH = os.path.join(BATCH_DIR, "status.json")
LOG_PATH = os.path.join(BATCH_DIR, "batch.log")

RE_CURL = re.compile(r"^\s*(\d{1,3})\s+(\S+)\s+(\d{1,3})\s+(\S+)\s+\d+\s+\S+\s+(\S+)\s+\S+\s+(\S+)\s+(\S+)\s+(\S+)\s+(\S+)\s*$")
RE_CURL_TIME = re.compile(r"^(?:--:--:--|\d+:\d{2}:\d{2})$")

lock = threading.Lock()
cancel_event = threading.Event()
active_procs = set()


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def fmt_size(n):
    if n < 1024:
        return f"{n} B"
    for unit in ("KB", "MB", "GB", "TB"):
        n /= 1024.0
        if n < 1024.0 or unit == "TB":
            return f"{n:.1f} {unit}"
    return f"{n:.1f} TB"


def log_line(msg):
    ts = datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    line = f"[{ts}] {msg}\n"
    try:
        sys.stdout.write(line)
        sys.stdout.flush()
    except Exception:
        pass
    try:
        with open(LOG_PATH, "a", encoding="utf-8") as lf:
            lf.write(line)
    except Exception:
        pass


with open(MANIFEST_PATH, "r", encoding="utf-8") as mf:
    manifest = json.load(mf)

if os.path.isfile(STATUS_PATH):
    with open(STATUS_PATH, "r", encoding="utf-8") as sf:
        status_data = json.load(sf)
else:
    status_data = {
        "id": manifest["batch_id"],
        "tab_id": manifest["batch_id"],
        "tmux_session": "cw_" + manifest["batch_id"],
        "session": manifest.get("session", ""),
        "target_dir": manifest["target_dir"],
        "concurrency": manifest["concurrency"],
        "skip_existing": manifest.get("skip_existing", True),
        "skip_probe": manifest.get("skip_probe", False),
        "stage": "downloading",
        "items": manifest["items"],
        "created_at": utc_now(),
        "started_at": utc_now(),
    }


def recompute_aggregates(terminal=False):
    items = status_data.get("items", [])
    total = len(items)
    completed = 0
    failed = 0
    running = 0
    pct_sum = 0.0
    for it in items:
        st = it.get("stage", "pending")
        if st == "succeeded":
            completed += 1
            pct_sum += 100.0
        elif st in ("failed", "cancelled"):
            failed += 1
            pct_sum += float(it.get("progress", 0.0) or 0.0)
        elif st == "downloading":
            running += 1
            pct_sum += float(it.get("progress", 0.0) or 0.0)
    status_data["total"] = total
    status_data["completed"] = completed
    status_data["failed"] = failed
    status_data["running"] = running
    status_data["progress"] = round(pct_sum / total, 1) if total > 0 else 0.0
    status_data["updated_at"] = utc_now()
    if terminal:
        if cancel_event.is_set():
            status_data["stage"] = "cancelled"
        elif failed == 0:
            status_data["stage"] = "succeeded"
        elif completed > 0:
            status_data["stage"] = "partial"
        else:
            status_data["stage"] = "failed"
        status_data["finished_at"] = status_data["updated_at"]


def write_status():
    tmp = STATUS_PATH + ".tmp"
    with open(tmp, "w", encoding="utf-8") as wf:
        json.dump(status_data, wf, ensure_ascii=False)
    os.replace(tmp, STATUS_PATH)


def handle_sig(signum, frame):
    cancel_event.set()
    with lock:
        log_line(f"收到终止信号 ({signum})，正在取消未完成的下载任务...")
        for p in list(active_procs):
            try:
                p.terminate()
            except Exception:
                pass


signal.signal(signal.SIGTERM, handle_sig)
signal.signal(signal.SIGINT, handle_sig)


def parse_curl_line(line):
    m = RE_CURL.match(line)
    if not m:
        return None
    total_sz, received, time_total, time_left, curr_speed = (
        m.group(2),
        m.group(4),
        m.group(7),
        m.group(8),
        m.group(9),
    )
    if not RE_CURL_TIME.match(time_total) or not RE_CURL_TIME.match(time_left):
        return None
    try:
        pct = float(m.group(1))
    except Exception:
        pct = 0.0
    if pct > 100.0:
        pct = 100.0
    if pct > 0:
        detail = f"{received} / {total_sz} | 速度 {curr_speed}/s"
        if time_left != "--:--:--":
            detail += f" | 剩余 {time_left}"
        return pct, detail
    if received != "0":
        return 0.0, f"已下载 {received} | 速度 {curr_speed}/s"
    return None


def is_curl_noise(line):
    low = line.lower().strip()
    if not low:
        return True
    if low.startswith("% total") or low.startswith("dload  upload"):
        return True
    if RE_CURL.match(line):
        return True
    return False


def download_one(idx):
    item = status_data["items"][idx]
    url = item["url"]
    out_path = item["output_path"]
    fname = item["file_name"]
    skip_existing = bool(manifest.get("skip_existing", True))
    skip_probe = bool(manifest.get("skip_probe", False))
    download_sh = manifest["download_sh"]

    with lock:
        if cancel_event.is_set():
            item["stage"] = "cancelled"
            item["detail"] = "已取消"
            recompute_aggregates(False)
            write_status()
            return
        if skip_existing and os.path.isfile(out_path) and os.path.getsize(out_path) > 0:
            sz = os.path.getsize(out_path)
            item["stage"] = "succeeded"
            item["progress"] = 100.0
            item["size_bytes"] = sz
            item["detail"] = f"文件已存在，已跳过 ({fmt_size(sz)})"
            recompute_aggregates(False)
            write_status()
            log_line(f"[SKIP] #{idx + 1} {fname} -> {out_path} ({fmt_size(sz)})")
            return
        item["stage"] = "downloading"
        item["progress"] = 0.0
        item["detail"] = "正在启动下载..."
        item["error"] = ""
        recompute_aggregates(False)
        write_status()
        log_line(f"[START] #{idx + 1} {fname} <- {url}")

    cmd = ["bash", download_sh, url, "-o", out_path]
    if skip_probe:
        cmd.append("--skip-probe")

    proc = subprocess.Popen(
        cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        bufsize=0,
    )
    with lock:
        active_procs.add(proc)

    last_flush = time.monotonic()
    last_err = ""
    buf = bytearray()

    def process_chunk(raw_line):
        nonlocal last_flush, last_err
        text = raw_line.decode("utf-8", errors="replace").strip()
        if not text:
            return
        parsed = parse_curl_line(text)
        if parsed is not None:
            pct, detail = parsed
            now_t = time.monotonic()
            with lock:
                item["progress"] = round(pct, 1)
                item["detail"] = detail
                if now_t - last_flush >= 0.8:
                    recompute_aggregates(False)
                    write_status()
                    last_flush = now_t
            return
        if not is_curl_noise(text):
            last_err = text[:240]
            with lock:
                log_line(f"[#{idx + 1} {fname}] {text}")
                if "校验视频流" in text or "续传" in text:
                    item["detail"] = text[:120]
                    recompute_aggregates(False)
                    write_status()

    try:
        while True:
            ch = proc.stdout.read(256) if proc.stdout else b""
            if not ch:
                break
            for b in ch:
                if b in (10, 13):
                    if buf:
                        process_chunk(bytes(buf))
                        buf.clear()
                else:
                    buf.append(b)
        if buf:
            process_chunk(bytes(buf))
            buf.clear()
        rc = proc.wait()
    finally:
        with lock:
            active_procs.discard(proc)

    with lock:
        if cancel_event.is_set():
            item["stage"] = "cancelled"
            item["detail"] = "用户手动取消"
            recompute_aggregates(False)
            write_status()
            return
        if rc == 0 and os.path.isfile(out_path):
            sz = os.path.getsize(out_path)
            item["stage"] = "succeeded"
            item["progress"] = 100.0
            item["size_bytes"] = sz
            item["detail"] = f"下载完成 ({fmt_size(sz)})"
            item["error"] = ""
            log_line(f"[DONE] #{idx + 1} {fname} -> {out_path} ({fmt_size(sz)})")
        else:
            msg = last_err or f"下载失败 (退出码 {rc})"
            item["stage"] = "failed"
            item["error"] = msg
            item["detail"] = msg
            log_line(f"[FAIL] #{idx + 1} {fname}: {msg}")
        recompute_aggregates(False)
        write_status()


def main():
    target_dir = manifest["target_dir"]
    os.makedirs(target_dir, exist_ok=True)
    with lock:
        status_data["stage"] = "downloading"
        status_data["started_at"] = status_data.get("started_at") or utc_now()
        recompute_aggregates(False)
        write_status()
        log_line(
            f"[colab-web] 开始批量下载: 共 {len(status_data['items'])} 项, "
            f"并发 {manifest['concurrency']}, 目标目录: {target_dir}"
        )

    workers = max(1, min(4, int(manifest.get("concurrency", 2) or 2)))
    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
        futs = [pool.submit(download_one, i) for i in range(len(status_data["items"]))]
        for fut in futs:
            try:
                fut.result()
            except Exception as exc:
                with lock:
                    log_line(f"[ERROR] 工作线程异常: {exc}")

    with lock:
        if cancel_event.is_set():
            for it in status_data["items"]:
                if it.get("stage") in ("pending", "downloading"):
                    it["stage"] = "cancelled"
                    it["detail"] = "用户手动取消"
        recompute_aggregates(True)
        write_status()
        log_line(
            f"[colab-web] 批量下载结束: 状态={status_data['stage']}, "
            f"成功={status_data['completed']}/{status_data['total']}, 失败={status_data['failed']}"
        )


if __name__ == "__main__":
    main()
`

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
		dir = "/content/jasna-inputs"
	}
	dir = strings.ReplaceAll(dir, "\\", "/")
	if !strings.HasPrefix(dir, "/") || strings.ContainsAny(dir, "\r\n\x00") {
		return nil, errors.New("目标保存目录必须是以 / 开头的远端绝对路径")
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == ".." {
			return nil, errors.New("目标保存目录不能包含 .. 路径段")
		}
	}
	cleanedDir := path.Clean(dir)
	if !strings.HasPrefix(cleanedDir, "/") {
		return nil, errors.New("目标保存目录无效")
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

// SubmitDownloadBatch creates an independent persistent tmux batch download job on the target VM.
func (m *Manager) SubmitDownloadBatch(ctx context.Context, session string, req SubmitDownloadRequest) (*DownloadBatchStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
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

	downloadShText, err := ReadAsset("download.sh")
	if err != nil {
		return nil, err
	}

	batchID := "dl_" + randomHex(4)
	tmuxName := "cw_" + batchID
	batchDir := downloadStateBase + "/" + batchID
	downloadShPath := downloadStateBase + "/download.sh"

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
		"download_sh":   downloadShPath,
		"items":         items,
	}
	manifestBytes, _ := json.Marshal(manifestObj)
	statusBytes, _ := json.Marshal(status)

	files := map[string]string{
		downloadShPath:              downloadShText,
		batchDir + "/manifest.json": string(manifestBytes) + "\n",
		batchDir + "/status.json":   string(statusBytes) + "\n",
		batchDir + "/run_download.py": runDownloadPyScript,
	}
	execFiles := []string{downloadShPath, batchDir + "/run_download.py"}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return nil, err
	}

	launchPy := fmt.Sprintf(`import shutil, subprocess
if not shutil.which("tmux"):
    subprocess.run(["bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux"], check=True)
subprocess.run(["tmux", "new-session", "-d", "-s", %q, "-x", "120", "-y", "34", "python3", %q], check=True)
subprocess.run(["tmux", "set-option", "-t", "=%s", "status", "off"], check=False)
subprocess.run(["tmux", "set-option", "-t", "=%s", "history-limit", "20000"], check=False)
subprocess.run(["tmux", "set-option", "-t", "=%s", "mouse", "off"], check=False)
print("__DOWNLOAD_BATCH_LAUNCHED__")
`, tmuxName, batchDir+"/run_download.py", tmuxName, tmuxName, tmuxName)

	res, err := m.execPython(ctx, session, launchPy, 30)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(res.Stdout, "__DOWNLOAD_BATCH_LAUNCHED__") {
		return nil, errors.New("启动远端批量下载任务失败")
	}

	if m.store != nil {
		_, _ = m.store.Update(func(c *config.AppConfig) {
			c.Jasna.DownloadDir = req.TargetDir
			c.Jasna.DownloadConcurrency = req.Concurrency
		})
	}

	m.markDownloadsStaleAndRefresh(session, &status)
	return &status, nil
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
		}
		m.downloadsCache[session] = ce
	}
	m.mu.Unlock()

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
	m.mu.Unlock()

	call.res = res
	call.err = err
	close(call.done)
	if err != nil {
		return nil, err
	}
	return cloneDownloadBatches(res), nil
}

// ListDownloadBatches lists all remote batch download tasks on the given VM ordered newest first (using cache unless stale).
func (m *Manager) ListDownloadBatches(ctx context.Context, session string) ([]DownloadBatchStatus, error) {
	return m.ListDownloadBatchesWithOptions(ctx, session, false)
}

// ListDownloadBatchesWithOptions lists remote batch downloads, bypassing cache when force is true.
func (m *Manager) ListDownloadBatchesWithOptions(ctx context.Context, session string, force bool) ([]DownloadBatchStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		m.InvalidateSession(session)
		return nil, err
	}

	m.mu.Lock()
	if !force {
		if ce, ok := m.downloadsCache[session]; ok {
			freshTTL := 15 * time.Second
			for _, b := range ce.data {
				if b.Stage == "queued" || b.Stage == "downloading" {
					freshTTL = 3 * time.Second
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

	py := fmt.Sprintf(`import datetime, glob, json, os, shutil, subprocess
_base = %q
_has_tmux = bool(shutil.which("tmux"))
_batches = []
for _st in sorted(glob.glob(os.path.join(_base, "dl_*", "status.json")), reverse=True):
    try:
        with open(_st, "r", encoding="utf-8") as _f:
            _b = json.load(_f)
        _bid = _b.get("id", "")
        _tname = _b.get("tmux_session", "cw_" + _bid)
        _alive = False
        if _has_tmux and _tname:
            _alive = subprocess.run(["tmux", "has-session", "-t", "=" + _tname], capture_output=True).returncode == 0
        _b["tmux_alive"] = _alive
        if not _alive and _b.get("stage") in ("queued", "downloading"):
            _b["stage"] = "failed"
            if not _b.get("finished_at"):
                _b["finished_at"] = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
            if not _b.get("error"):
                _b["error"] = "后台下载进程意外退出，请检查下载日志"
        _batches.append(_b)
    except Exception:
        pass
_batches.sort(key=lambda x: x.get("created_at", ""), reverse=True)
print(%q + json.dumps(_batches, ensure_ascii=False))
`, downloadStateBase, downloadsListSentinel)

	res, err := m.execPython(ctx, session, py, 20)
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
	if tailLines <= 0 || tailLines > 2000 {
		tailLines = 300
	}

	tmuxName := "cw_" + batchID
	py := fmt.Sprintf(`import json, os, shutil, subprocess
_dir = os.path.join(%q, %q)
_log_p = os.path.join(_dir, "batch.log")
_st_p = os.path.join(_dir, "status.json")
_tmux = %q
_alive = bool(shutil.which("tmux")) and subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode == 0
_stage = ""
if os.path.isfile(_st_p):
    try:
        with open(_st_p, "r", encoding="utf-8") as _f:
            _stage = json.load(_f).get("stage", "")
    except Exception:
        pass
_log_txt = ""
if os.path.isfile(_log_p):
    with open(_log_p, "r", encoding="utf-8", errors="replace") as _f:
        _log_txt = "".join(_f.readlines()[-%d:])
_pane_txt = ""
if _alive:
    _cap = subprocess.run(["tmux", "capture-pane", "-p", "-t", "=" + _tmux, "-S", "-100"], capture_output=True, text=True, timeout=3)
    if _cap.returncode == 0:
        _pane_txt = _cap.stdout
print(%q + json.dumps({"batch_id": %q, "tmux_alive": _alive, "stage": _stage, "log_text": _log_txt, "pane_text": _pane_txt}, ensure_ascii=False))
`, downloadStateBase, batchID, tmuxName, tailLines, downloadLogsSentinel, batchID)

	res, err := m.execPython(ctx, session, py, 15)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, downloadLogsSentinel); idx >= 0 {
			var out DownloadLogsResponse
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(downloadLogsSentinel):])), &out); err == nil {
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

	tmuxName := "cw_" + batchID
	stPath := downloadStateBase + "/" + batchID + "/status.json"
	py := fmt.Sprintf(`import datetime, json, os, subprocess, time
subprocess.run(["tmux", "send-keys", "-t", "=%s", "C-c"], check=False)
time.sleep(0.8)
subprocess.run(["tmux", "kill-session", "-t", "=%s"], check=False)
_p = %q
if os.path.isfile(_p):
    with open(_p, "r", encoding="utf-8") as _f:
        _d = json.load(_f)
    now = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
    for _it in _d.get("items", []):
        if _it.get("stage") in ("pending", "downloading"):
            _it["stage"] = "cancelled"
            _it["detail"] = "用户手动取消"
    _d["stage"] = "cancelled"
    _d["running"] = 0
    _d["updated_at"] = now
    _d["finished_at"] = now
    with open(_p + ".tmp", "w", encoding="utf-8") as _f:
        json.dump(_d, _f, ensure_ascii=False)
    os.replace(_p + ".tmp", _p)
print("__DOWNLOAD_CANCEL_OK__")
`, tmuxName, tmuxName, stPath)

	_, err := m.execPython(ctx, session, py, 15)
	if err == nil {
		m.markDownloadsStaleAndRefresh(session, nil)
	}
	return err
}
