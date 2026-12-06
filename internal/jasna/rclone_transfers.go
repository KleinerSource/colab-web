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
)

const (
	rcloneTransferSubmitSentinel = "__COLAB_WEB_RCLONE_TRANSFER_SUBMIT__"
	rcloneTransferListSentinel   = "__COLAB_WEB_RCLONE_TRANSFER_LIST__"
	rcloneTransferLogsSentinel   = "__COLAB_WEB_RCLONE_TRANSFER_LOGS__"
	maxRcloneTransferBatchItems  = 100
)

var reTransferID = regexp.MustCompile(`^xfer_[a-f0-9]{8}$`)

func isProtectedLocalTransferPath(p string) bool {
	norm := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
	switch norm {
	case "/", ".", "~", "/content", "/root", "/home", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/var", "/proc", "/sys", "/dev":
		return true
	default:
		return false
	}
}

func joinRcloneRemotePath(dir, name string) string {
	d := strings.TrimRight(strings.TrimSpace(dir), "/")
	n := strings.Trim(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"), "/")
	if d == "" {
		return n
	}
	if n == "" {
		return d
	}
	if strings.HasSuffix(d, ":") {
		return d + n
	}
	return d + "/" + n
}

func parentRclonePath(cleanPath, remote string) string {
	sub := strings.TrimPrefix(cleanPath, remote)
	sub = strings.Trim(sub, "/")
	if sub == "" || !strings.Contains(sub, "/") {
		return remote
	}
	return remote + path.Dir(sub)
}

func enrichTransferJobTiming(job *RcloneTransferJob, now time.Time) {
	if job == nil {
		return
	}
	start, okStart := parseTaskTimestamp(job.StartedAt)
	if !okStart {
		start, okStart = parseTaskTimestamp(job.CreatedAt)
	}
	if !okStart {
		return
	}
	if job.Stage == "succeeded" || job.Stage == "partial" || job.Stage == "failed" || job.Stage == "cancelled" {
		end, okEnd := parseTaskTimestamp(job.FinishedAt)
		if !okEnd {
			end, okEnd = parseTaskTimestamp(job.UpdatedAt)
		}
		if okEnd && !end.Before(start) {
			job.DurationSec = int64(end.Sub(start).Seconds())
		}
		return
	}
	if !now.Before(start) {
		job.DurationSec = int64(now.Sub(start).Seconds())
	}
}

func (m *Manager) buildRcloneAnyPayload(session string) (map[string]any, error) {
	cfg := m.sessionJasnaConfig(session)
	payload := map[string]any{
		"jasna_root":    cfg.JasnaRoot,
		"rclone_config": "",
	}
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	if v := strings.TrimSpace(httpProxy); v != "" {
		payload["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		payload["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		payload["no_proxy"] = v
	}
	return payload, nil
}

// MakeRcloneDir creates a directory on the configured rclone remote.
func (m *Manager) MakeRcloneDir(ctx context.Context, session, targetPath string) (string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return "", err
	}
	if strings.TrimSpace(targetPath) == "" {
		return "", errors.New("请指定要创建的云盘目录路径")
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	remote, cleanPath, err := normalizeRcloneBrowsePath(targetPath, "", remotes)
	if err != nil {
		return "", err
	}
	if cleanPath == remote {
		return "", errors.New("禁止创建远端根目录")
	}

	payload, _ := m.buildRcloneAnyPayload(session)
	payload["path"] = cleanPath
	res, err := m.execWorker(ctx, session, []string{"rclone-mkdir"}, payload, 45)
	if err != nil {
		return "", formatRcloneWorkerErr(res, err)
	}
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			var resp struct {
				OK   bool   `json:"ok"`
				Path string `json:"path"`
			}
			if jErr := json.Unmarshal([]byte(line), &resp); jErr == nil && resp.OK {
				if resp.Path != "" {
					return resp.Path, nil
				}
				return cleanPath, nil
			}
		}
	}
	return "", errors.New("创建 rclone 远端目录未收到确认响应")
}

// ResolveRcloneRenamePaths validates and normalizes source & destination paths for renaming/moving within rclone.
func ResolveRcloneRenamePaths(rawSource, rawDest, rawNewName string, remotes []string) (srcFull, dstFull string, err error) {
	if strings.TrimSpace(rawSource) == "" {
		return "", "", errors.New("缺少源路径")
	}
	srcRemote, srcClean, err := normalizeRcloneBrowsePath(rawSource, "", remotes)
	if err != nil {
		return "", "", err
	}
	if srcClean == srcRemote {
		return "", "", errors.New("禁止重命名或移动远端根目录")
	}

	dstRaw := strings.TrimSpace(rawDest)
	if dstRaw == "" {
		newName := strings.TrimSpace(rawNewName)
		if newName == "" || newName == "." || newName == ".." || strings.ContainsAny(newName, "/\\:\r\n\x00") {
			return "", "", errors.New("新名称不能为空，且不能包含斜杠、冒号或非法字符")
		}
		parent := parentRclonePath(srcClean, srcRemote)
		dstRaw = joinRcloneRemotePath(parent, newName)
	}
	dstRemote, dstClean, err := normalizeRcloneBrowsePath(dstRaw, "", remotes)
	if err != nil {
		return "", "", err
	}
	if dstClean == dstRemote {
		return "", "", errors.New("禁止覆盖远端根目录")
	}
	if srcClean == dstClean {
		return "", "", errors.New("目标路径与源路径相同")
	}
	if strings.HasPrefix(dstClean, srcClean+"/") {
		return "", "", errors.New("不能将目录移动到自身子目录中")
	}
	return srcClean, dstClean, nil
}

// RenameRcloneEntry renames or moves an rclone file or directory via `rclone moveto`.
func (m *Manager) RenameRcloneEntry(ctx context.Context, session, sourcePath, destPath, newName string) (string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return "", err
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	srcClean, dstClean, err := ResolveRcloneRenamePaths(sourcePath, destPath, newName, remotes)
	if err != nil {
		return "", err
	}

	payload, _ := m.buildRcloneAnyPayload(session)
	payload["source"] = srcClean
	payload["dest"] = dstClean
	res, err := m.execWorker(ctx, session, []string{"rclone-rename"}, payload, 90)
	if err != nil {
		return "", formatRcloneWorkerErr(res, err)
	}
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			var resp struct {
				OK   bool   `json:"ok"`
				Dest string `json:"dest"`
			}
			if jErr := json.Unmarshal([]byte(line), &resp); jErr == nil && resp.OK {
				if resp.Dest != "" {
					return resp.Dest, nil
				}
				return dstClean, nil
			}
		}
	}
	return "", errors.New("重命名 rclone 远端条目未收到确认响应")
}

// BatchDeleteRcloneEntries removes one or more rclone files or folders (never remote roots).
func (m *Manager) BatchDeleteRcloneEntries(ctx context.Context, session string, items []RcloneDeleteItem) ([]string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("未选择要删除的云盘文件或目录")
	}
	if len(items) > maxRcloneTransferBatchItems {
		return nil, fmt.Errorf("单次最多删除 %d 项", maxRcloneTransferBatchItems)
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)

	cleaned := make([]RcloneDeleteItem, 0, len(items))
	for _, it := range items {
		remote, cleanPath, err := normalizeRcloneBrowsePath(it.Path, "", remotes)
		if err != nil {
			return nil, err
		}
		if cleanPath == remote {
			return nil, errors.New("禁止删除远端根目录")
		}
		cleaned = append(cleaned, RcloneDeleteItem{Path: cleanPath, IsDir: it.IsDir})
	}

	payload, _ := m.buildRcloneAnyPayload(session)
	payload["items"] = cleaned
	res, err := m.execWorker(ctx, session, []string{"rclone-delete"}, payload, 120)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			var resp struct {
				OK      bool     `json:"ok"`
				Deleted []string `json:"deleted"`
			}
			if jErr := json.Unmarshal([]byte(line), &resp); jErr == nil && resp.OK {
				m.invalidateRcloneQuotaCacheLockedSafe(session)
				if len(resp.Deleted) > 0 {
					return resp.Deleted, nil
				}
				out := make([]string, len(cleaned))
				for idx, it := range cleaned {
					out[idx] = it.Path
				}
				return out, nil
			}
		}
	}
	return nil, errors.New("批量删除 rclone 远端条目未收到确认响应")
}

// ValidateAndPrepareRcloneTransfer validates a transfer request and builds normalized transfer items.
func ValidateAndPrepareRcloneTransfer(req *SubmitRcloneTransferRequest, remotes []string) ([]RcloneTransferItem, error) {
	if req == nil {
		return nil, errors.New("传输请求不能为空")
	}
	dir := strings.TrimSpace(req.Direction)
	if dir != "local_to_rclone" && dir != "rclone_to_local" && dir != "rclone_to_rclone" {
		return nil, fmt.Errorf("不支持的传输方向: %q", dir)
	}
	req.Direction = dir

	op := strings.TrimSpace(req.Op)
	if op == "" {
		op = "copy"
	}
	if op != "copy" && op != "move" {
		return nil, fmt.Errorf("不支持的传输操作: %q", op)
	}
	req.Op = op

	if len(req.Sources) == 0 {
		return nil, errors.New("请至少选择一项要传输的文件或目录")
	}
	if len(req.Sources) > maxRcloneTransferBatchItems {
		return nil, fmt.Errorf("单次传输最多支持 %d 项", maxRcloneTransferBatchItems)
	}

	items := make([]RcloneTransferItem, 0, len(req.Sources))
	switch dir {
	case "local_to_rclone":
		_, destClean, err := normalizeRcloneBrowsePath(req.DestDir, "", remotes)
		if err != nil {
			return nil, err
		}
		req.DestDir = destClean
		if strings.TrimSpace(req.SourceDir) != "" {
			if cleanSrcDir, cErr := cleanAbsRemotePath(req.SourceDir, "源目录"); cErr == nil {
				req.SourceDir = cleanSrcDir
			}
		}
		for i, src := range req.Sources {
			cleanSrc, cErr := cleanAbsRemotePath(src.Path, "本地源路径")
			if cErr != nil {
				return nil, cErr
			}
			if op == "move" && isProtectedLocalTransferPath(cleanSrc) {
				return nil, fmt.Errorf("禁止移动受保护的系统目录 %q", cleanSrc)
			}
			name := strings.TrimSpace(src.Name)
			if name == "" {
				name = path.Base(cleanSrc)
			}
			items = append(items, RcloneTransferItem{
				Index:      i,
				Name:       name,
				SourcePath: cleanSrc,
				DestPath:   joinRcloneRemotePath(destClean, name),
				IsDir:      src.IsDir,
				Stage:      "pending",
			})
		}

	case "rclone_to_local":
		cleanDest, dErr := cleanAbsRemotePath(req.DestDir, "本地目标目录")
		if dErr != nil {
			return nil, dErr
		}
		req.DestDir = cleanDest
		if strings.TrimSpace(req.SourceDir) != "" {
			if _, cleanSrcDir, sErr := normalizeRcloneBrowsePath(req.SourceDir, "", remotes); sErr == nil {
				req.SourceDir = cleanSrcDir
			}
		}
		for i, src := range req.Sources {
			srcRemote, srcClean, sErr := normalizeRcloneBrowsePath(src.Path, "", remotes)
			if sErr != nil {
				return nil, sErr
			}
			if op == "move" && srcClean == srcRemote {
				return nil, errors.New("禁止移动整个云盘根目录")
			}
			sub := strings.Trim(strings.TrimPrefix(srcClean, srcRemote), "/")
			name := strings.TrimSpace(src.Name)
			if name == "" && sub != "" {
				name = path.Base(sub)
			}
			if name == "" || name == "." || name == "/" {
				return nil, fmt.Errorf("无法确定云盘条目名称: %s", srcClean)
			}
			items = append(items, RcloneTransferItem{
				Index:      i,
				Name:       name,
				SourcePath: srcClean,
				DestPath:   path.Join(cleanDest, name),
				IsDir:      src.IsDir,
				Stage:      "pending",
			})
		}

	case "rclone_to_rclone":
		_, destClean, err := normalizeRcloneBrowsePath(req.DestDir, "", remotes)
		if err != nil {
			return nil, err
		}
		req.DestDir = destClean
		if strings.TrimSpace(req.SourceDir) != "" {
			if _, cleanSrcDir, sErr := normalizeRcloneBrowsePath(req.SourceDir, "", remotes); sErr == nil {
				req.SourceDir = cleanSrcDir
			}
		}
		for i, src := range req.Sources {
			srcRemote, srcClean, sErr := normalizeRcloneBrowsePath(src.Path, "", remotes)
			if sErr != nil {
				return nil, sErr
			}
			if op == "move" && srcClean == srcRemote {
				return nil, errors.New("禁止移动整个云盘根目录")
			}
			if destClean == srcClean || strings.HasPrefix(destClean, srcClean+"/") {
				return nil, fmt.Errorf("不能将 %s 复制或移动到自身或其子目录中", srcClean)
			}
			sub := strings.Trim(strings.TrimPrefix(srcClean, srcRemote), "/")
			name := strings.TrimSpace(src.Name)
			if name == "" && sub != "" {
				name = path.Base(sub)
			}
			if name == "" || name == "." || name == "/" {
				return nil, fmt.Errorf("无法确定云盘条目名称: %s", srcClean)
			}
			items = append(items, RcloneTransferItem{
				Index:      i,
				Name:       name,
				SourcePath: srcClean,
				DestPath:   joinRcloneRemotePath(destClean, name),
				IsDir:      src.IsDir,
				Stage:      "pending",
			})
		}
	}

	return items, nil
}

// SubmitRcloneTransfer validates and starts an async detached transfer job on session.
func (m *Manager) SubmitRcloneTransfer(ctx context.Context, session string, req SubmitRcloneTransferRequest) (*RcloneTransferJob, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	items, err := ValidateAndPrepareRcloneTransfer(&req, remotes)
	if err != nil {
		return nil, err
	}

	jobID := "xfer_" + randomHex(4)
	nowISO := time.Now().UTC().Format(time.RFC3339)
	status := RcloneTransferJob{
		ID:        jobID,
		Session:   session,
		Direction: req.Direction,
		Op:        req.Op,
		Overwrite: req.Overwrite,
		SourceDir: req.SourceDir,
		DestDir:   req.DestDir,
		Stage:     "queued",
		Total:     len(items),
		CreatedAt: nowISO,
		UpdatedAt: nowISO,
		Items:     items,
	}

	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	manifest := map[string]any{
		"job_id":           jobID,
		"session":          session,
		"jasna_root":       cfg.JasnaRoot,
		"rclone_config":    "",
		"direction":        req.Direction,
		"op":               req.Op,
		"overwrite":        req.Overwrite,
		"source_dir":       req.SourceDir,
		"dest_dir":         req.DestDir,
		"drive_chunk_size": cfg.DriveChunkSize,
		"transfers":        cfg.DriveTransfers,
		"items":            items,
	}
	if v := strings.TrimSpace(httpProxy); v != "" {
		manifest["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		manifest["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		manifest["no_proxy"] = v
	}

	res, err := m.execWorker(ctx, session, []string{"rclone-transfer-submit"}, map[string]any{
		"manifest": manifest,
		"status":   status,
	}, 35)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}

	var parsed RcloneTransferJob
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, rcloneTransferSubmitSentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(rcloneTransferSubmitSentinel):])
			if jErr := json.Unmarshal([]byte(raw), &parsed); jErr == nil && parsed.ID != "" {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("启动 rclone 传输任务失败：未收到有效响应")
	}
	enrichTransferJobTiming(&parsed, time.Now())
	return &parsed, nil
}

// ListRcloneTransfers returns all recorded transfer jobs on session.
func (m *Manager) ListRcloneTransfers(ctx context.Context, session string) ([]RcloneTransferJob, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	res, err := m.execWorker(ctx, session, []string{"rclone-transfer-list"}, map[string]any{}, 25)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}
	var jobs []RcloneTransferJob
	found := false
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if idx := strings.Index(line, rcloneTransferListSentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(rcloneTransferListSentinel):])
			if jErr := json.Unmarshal([]byte(raw), &jobs); jErr == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("读取 rclone 传输列表未收到有效响应")
	}
	if jobs == nil {
		jobs = []RcloneTransferJob{}
	}
	now := time.Now()
	for i := range jobs {
		enrichTransferJobTiming(&jobs[i], now)
	}
	return jobs, nil
}

// CancelRcloneTransfer terminates a running transfer job on session.
func (m *Manager) CancelRcloneTransfer(ctx context.Context, session, transferID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	id := strings.TrimSpace(transferID)
	if !reTransferID.MatchString(id) {
		return errors.New("无效的传输任务 ID")
	}
	res, err := m.execWorker(ctx, session, []string{"rclone-transfer-cancel"}, map[string]any{"id": id}, 25)
	if err != nil {
		return formatRcloneWorkerErr(res, err)
	}
	return nil
}

// DeleteRcloneTransfer deletes a finished transfer record or clears all completed records.
func (m *Manager) DeleteRcloneTransfer(ctx context.Context, session, transferID string, clearCompleted bool) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	id := strings.TrimSpace(transferID)
	if !clearCompleted && !reTransferID.MatchString(id) {
		return errors.New("无效的传输任务 ID")
	}
	res, err := m.execWorker(ctx, session, []string{"rclone-transfer-delete"}, map[string]any{
		"id":              id,
		"clear_completed": clearCompleted,
	}, 25)
	if err != nil {
		return formatRcloneWorkerErr(res, err)
	}
	return nil
}

// GetRcloneTransferLogs returns tail log lines for a transfer job on session.
func (m *Manager) GetRcloneTransferLogs(ctx context.Context, session, transferID string, tail int) (*RcloneTransferLogsResult, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(transferID)
	if !reTransferID.MatchString(id) {
		return nil, errors.New("无效的传输任务 ID")
	}
	if tail <= 0 {
		tail = 200
	} else if tail > 2000 {
		tail = 2000
	}
	res, err := m.execWorker(ctx, session, []string{"rclone-transfer-logs"}, map[string]any{
		"id":   id,
		"tail": tail,
	}, 25)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}
	var out RcloneTransferLogsResult
	found := false
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if idx := strings.Index(line, rcloneTransferLogsSentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(rcloneTransferLogsSentinel):])
			if jErr := json.Unmarshal([]byte(raw), &out); jErr == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("读取 rclone 传输日志未收到有效响应")
	}
	if out.Lines == nil {
		out.Lines = []string{}
	}
	return &out, nil
}

// SaveNodeRcloneConfig writes or clears rclone.conf on the node and returns the updated NodeRcloneConfig.
func (m *Manager) SaveNodeRcloneConfig(ctx context.Context, session, rawConfig string, clear bool) (*NodeRcloneConfig, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if clear {
		if err := m.ClearNodeRcloneConfig(ctx, session); err != nil {
			return nil, err
		}
		return &NodeRcloneConfig{
			Exists:        false,
			Content:       "",
			Remotes:       []string{},
			RemoteDetails: []RcloneRemoteDetail{},
		}, nil
	}
	trimmed := strings.ReplaceAll(strings.TrimSpace(rawConfig), "\r\n", "\n")
	if trimmed == "" {
		return nil, errors.New("请粘贴或导入需要保存的 rclone.conf 内容")
	}
	if _, err := m.SyncNodeRcloneConfig(ctx, session, trimmed); err != nil {
		return nil, err
	}
	cfgOut, err := m.ReadNodeRcloneConfig(ctx, session)
	if err == nil && cfgOut != nil {
		return cfgOut, nil
	}
	details := ParseRcloneRemoteDetailsFromINI(trimmed)
	remotes := extractRcloneRemotesFromINI(trimmed)
	return &NodeRcloneConfig{
		Exists:        true,
		Content:       trimmed + "\n",
		Remotes:       remotes,
		RemoteDetails: details,
	}, nil
}

// UpsertNodeRcloneRemote merges a single remote section into the node's rclone.conf and syncs it.
func (m *Manager) UpsertNodeRcloneRemote(ctx context.Context, session string, req UpsertRcloneRemoteRequest) (*NodeRcloneConfig, string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, "", err
	}
	secName, kvPairs, err := BuildRcloneRemoteSection(req)
	if err != nil {
		return nil, "", err
	}
	existingINI := ""
	if cur, readErr := m.ReadNodeRcloneConfig(ctx, session); readErr == nil && cur != nil && cur.Exists {
		existingINI = cur.Content
	}
	merged := UpsertRcloneINISection(existingINI, secName, kvPairs)
	saved, err := m.SaveNodeRcloneConfig(ctx, session, merged, false)
	if err != nil {
		return nil, "", err
	}
	return saved, secName + ":", nil
}

// DeleteNodeRcloneRemote removes a named remote section from the node's rclone.conf.
func (m *Manager) DeleteNodeRcloneRemote(ctx context.Context, session, remoteName string) (*NodeRcloneConfig, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	target := strings.TrimSuffix(strings.TrimSpace(remoteName), ":")
	if !reSafeRemoteSectionName.MatchString(target) {
		return nil, errors.New("无效的远端名称")
	}
	cur, err := m.ReadNodeRcloneConfig(ctx, session)
	if err != nil {
		return nil, err
	}
	if cur == nil || !cur.Exists || strings.TrimSpace(cur.Content) == "" {
		return &NodeRcloneConfig{
			Exists:        false,
			Content:       "",
			Remotes:       []string{},
			RemoteDetails: []RcloneRemoteDetail{},
		}, nil
	}
	updated := RemoveRcloneINISection(cur.Content, target)
	if strings.TrimSpace(updated) == "" {
		return m.SaveNodeRcloneConfig(ctx, session, "", true)
	}
	return m.SaveNodeRcloneConfig(ctx, session, updated, false)
}

// TestRcloneRemote tests connectivity to a specific rclone remote or path on session.
func (m *Manager) TestRcloneRemote(ctx context.Context, session, target string) (bool, string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return false, "", err
	}
	trimmed := strings.TrimSpace(target)
	if trimmed != "" && !strings.Contains(trimmed, ":") {
		trimmed += ":"
	}
	return m.TestUpload(ctx, session, &TestUploadRequest{
		UploadMode: "rclone",
		DriveDest:  trimmed,
	})
}
