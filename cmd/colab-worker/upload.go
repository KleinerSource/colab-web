package main

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func copyToDriveMount(src, dst string, logFn func(string)) error {
	return copyToDriveMountCtx(context.Background(), src, dst, logFn)
}

func copyToDriveMountCtx(ctx context.Context, src, dst string, logFn func(string)) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if cancelRequested.Load() || ctx.Err() != nil {
		return errors.New("用户手动取消")
	}
	src = expandHomeTilde(src)
	dst = expandHomeTilde(dst)
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	total := info.Size()
	if _, err := ensureDirReady(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmpDst := dst + ".part"

	rf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer rf.Close()

	wf, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = wf.Close()
			_ = os.Remove(tmpDst)
		}
	}()

	hSrc := sha256.New()
	buf := make([]byte, 16*1024*1024)
	var done int64
	t0 := time.Now()
	lastEmit := time.Time{}

	emit := func(force bool) {
		now := time.Now()
		if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < time.Second {
			return
		}
		lastEmit = now
		elapsed := now.Sub(t0).Seconds()
		if elapsed < 0.01 {
			elapsed = 0.01
		}
		speed := float64(done) / elapsed / (1024 * 1024)
		pct := 100.0
		if total > 0 {
			pct = float64(done) * 100.0 / float64(total)
		}
		eta := "0s"
		if done > 0 && total > done {
			bps := float64(done) / elapsed
			if bps < 1 {
				bps = 1
			}
			rem := int(float64(total-done) / bps)
			if rem < 60 {
				eta = fmt.Sprintf("%ds", rem)
			} else {
				eta = fmt.Sprintf("%dm%ds", rem/60, rem%60)
			}
		}
		msg := fmt.Sprintf("[DRIVE_COPY] %.1f%% | %.1f MB / %.1f MB | %.1f MB/s | ETA %s",
			pct, float64(done)/(1024*1024), float64(total)/(1024*1024), speed, eta)
		if logFn != nil {
			logFn(msg)
		}
	}

	for {
		if cancelRequested.Load() || ctx.Err() != nil {
			return errors.New("用户手动取消")
		}
		n, readErr := rf.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, wErr := wf.Write(chunk); wErr != nil {
				return wErr
			}
			_, _ = hSrc.Write(chunk)
			done += int64(n)
			emit(false)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := wf.Sync(); err != nil {
		return err
	}
	if err := wf.Close(); err != nil {
		return err
	}
	emit(true)

	vf, err := os.Open(tmpDst)
	if err != nil {
		return err
	}
	hDst := sha256.New()
	for {
		if cancelRequested.Load() || ctx.Err() != nil {
			_ = vf.Close()
			return errors.New("用户手动取消")
		}
		n, readErr := vf.Read(buf)
		if n > 0 {
			_, _ = hDst.Write(buf[:n])
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = vf.Close()
			return readErr
		}
	}
	_ = vf.Close()
	if hex.EncodeToString(hSrc.Sum(nil)) != hex.EncodeToString(hDst.Sum(nil)) {
		return errors.New("Drive 拷贝 SHA256 校验失败")
	}
	if err := os.Rename(tmpDst, dst); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func computeFileHashesAndSize(p string) (md5Hex, sha1Hex, sha256Hex string, size int64, err error) {
	f, err := os.Open(p)
	if err != nil {
		return "", "", "", 0, err
	}
	defer f.Close()
	hMD5 := md5.New()
	hSHA1 := sha1.New()
	hSHA256 := sha256.New()
	mw := io.MultiWriter(hMD5, hSHA1, hSHA256)
	n, err := io.CopyBuffer(mw, f, make([]byte, 4*1024*1024))
	if err != nil {
		return "", "", "", 0, err
	}
	return hex.EncodeToString(hMD5.Sum(nil)), hex.EncodeToString(hSHA1.Sum(nil)), hex.EncodeToString(hSHA256.Sum(nil)), n, nil
}

func isStrictHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func verifyRemoteFileHashes(hashes map[string]string, localMD5, localSHA1, localSHA256 string) (matchedAlg string, err error) {
	if len(hashes) == 0 {
		return "", nil
	}
	norm := make(map[string]string, len(hashes))
	for k, v := range hashes {
		norm[strings.ToLower(strings.TrimSpace(k))] = strings.ToLower(strings.TrimSpace(v))
	}
	if v := norm["md5"]; isStrictHex(v, 32) {
		if v != strings.ToLower(localMD5) {
			return "", errors.New("远端文件 MD5 校验失败。")
		}
		return "MD5", nil
	}
	for _, k := range []string{"sha-1", "sha1"} {
		if v := norm[k]; isStrictHex(v, 40) {
			if v != strings.ToLower(localSHA1) {
				return "", errors.New("远端文件 SHA1 校验失败。")
			}
			return "SHA1", nil
		}
	}
	for _, k := range []string{"sha-256", "sha256"} {
		if v := norm[k]; isStrictHex(v, 64) {
			if v != strings.ToLower(localSHA256) {
				return "", errors.New("远端文件 SHA256 校验失败。")
			}
			return "SHA256", nil
		}
	}
	return "", nil
}

func findRcloneConfigPath(jasnaRoot string) string {
	candidates := []string{
		filepath.Join(jasnaRoot, "config", "rclone", "rclone.conf"),
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".config", "rclone", "rclone.conf"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Size() > 0 {
			return c
		}
	}
	return ""
}

func rcloneUpload(filePath, driveDest, jasnaRoot, chunkSize string, transfers int, logFn func(string)) (string, error) {
	return rcloneUploadCtx(context.Background(), filePath, driveDest, jasnaRoot, chunkSize, transfers, logFn)
}

func rcloneUploadCtx(ctx context.Context, filePath, driveDest, jasnaRoot, chunkSize string, transfers int, logFn func(string)) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cancelRequested.Load() || ctx.Err() != nil {
		return "", errors.New("用户手动取消")
	}
	filePath = expandHomeTilde(filePath)
	rcloneBin, _, rcErr := ensureRcloneInstalled(jasnaRoot, "", "", "", "", logFn)
	if rcErr != nil {
		return "", rcErr
	}
	st, err := os.Stat(filePath)
	if err != nil || st.IsDir() || st.Size() <= 0 {
		return "", errors.New("本地文件不存在或为空。")
	}
	absFile, err := filepath.Abs(filePath)
	if err == nil {
		filePath = absFile
	}
	rcPath := findRcloneConfigPath(jasnaRoot)
	dest := strings.TrimSpace(driveDest)
	if dest == "" {
		defaultRemote := "gdrive"
		if remotes := parseRcloneRemotesFromFile(rcPath); len(remotes) > 0 {
			defaultRemote = remotes[0]
		}
		dest = defaultRemote + ":Jasna/output"
	}
	if chunkSize == "" {
		chunkSize = "64M"
	}
	if transfers <= 0 {
		transfers = 1
	}

	remote := strings.TrimRight(dest, "/")
	if !strings.HasSuffix(remote, ":") {
		remote += "/"
	}
	remote += filepath.Base(filePath)

	localMD5, localSHA1, localSHA256, localSize, err := computeFileHashesAndSize(filePath)
	if err != nil {
		return "", err
	}

	var env []string
	if rcPath != "" {
		_ = os.Chmod(rcPath, 0o600)
		env = append(os.Environ(), "RCLONE_CONFIG="+rcPath)
	}

	remotePrefix := remote
	if idx := strings.IndexByte(remotePrefix, ':'); idx >= 0 {
		remotePrefix = remotePrefix[:idx+1]
	}
	remoteType, _ := lookupRcloneRemoteType(rcPath, remotePrefix)

	if logFn != nil {
		logFn("正在上传至 " + remote)
	}

	copyArgs := []string{
		"copyto", filePath, remote,
		"--retries", "5", "--low-level-retries", "10",
		"--transfers", fmt.Sprintf("%d", transfers),
		"--stats", "2s", "--stats-one-line", "--stats-log-level", "NOTICE",
	}
	copyArgs = append(copyArgs, rcloneChunkFlags(remoteType, chunkSize)...)

	cmd := exec.CommandContext(ctx, rcloneBin, copyArgs...)
	if env != nil {
		cmd.Env = env
	}
	_, _, rc, runErr := streamProcess(cmd, func(line string, _ byte) {
		if logFn != nil {
			logFn(line)
		}
	})
	if cancelRequested.Load() || ctx.Err() != nil {
		return "", errors.New("用户手动取消")
	}
	if runErr != nil || rc != 0 {
		return "", fmt.Errorf("rclone 上传失败 (退出码 %d)", rc)
	}

	statCmd := exec.CommandContext(ctx, rcloneBin, "lsjson", remote, "--stat", "--hash")
	if env != nil {
		statCmd.Env = env
	}
	statOut, err := statCmd.Output()
	if err != nil {
		return "", fmt.Errorf("远端文件校验失败: %w", err)
	}
	var statMeta struct {
		Size   int64             `json:"Size"`
		Hashes map[string]string `json:"Hashes"`
	}
	if err := json.Unmarshal(statOut, &statMeta); err != nil {
		return "", fmt.Errorf("解析远端校验结果失败: %w", err)
	}
	if statMeta.Size != localSize {
		return "", errors.New("远端文件大小校验失败。")
	}
	matchedAlg, hashErr := verifyRemoteFileHashes(statMeta.Hashes, localMD5, localSHA1, localSHA256)
	if hashErr != nil {
		return "", hashErr
	}
	if logFn != nil {
		if matchedAlg != "" {
			logFn("上传成功，远端大小及 " + matchedAlg + " 一致。")
		} else {
			logFn("上传成功，远端文件大小一致（已完成字节数校验）。")
		}
	}
	return remote, nil
}

func resolveLocalOutput(expectedPath, uploadSuffix, fallbackSuffix string) string {
	expectedPath = expandHomeTilde(expectedPath)
	if expectedPath != "" && fileExists(expectedPath) {
		if st, err := os.Stat(expectedPath); err == nil && st.Size() > 0 {
			return expectedPath
		}
	}
	if expectedPath != "" {
		ext := filepath.Ext(expectedPath)
		stem := strings.TrimSuffix(expectedPath, ext)
		for _, candExt := range []string{normalizeSuffix(uploadSuffix), normalizeSuffix(fallbackSuffix), ".bin"} {
			if candExt == "" {
				continue
			}
			cand := stem + candExt
			if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Size() > 0 {
				return cand
			}
		}
	}
	return ""
}

func effectiveUploadDest(uploadMode, driveDest, localCopyDir string) string {
	switch strings.ToLower(strings.TrimSpace(uploadMode)) {
	case "local_dir":
		if d := expandHomeTilde(localCopyDir); d != "" {
			return d
		}
		return expandHomeTilde(driveDest)
	default:
		return driveDest
	}
}

func uploadOneFile(
	filePath, uploadMode, uploadSuffix, driveDest, jasnaRoot, chunkSize string,
	transfers int, stageInDir string, logFn func(string), onRenamed func(string),
) (string, error) {
	return uploadOneFileCtx(context.Background(), filePath, uploadMode, uploadSuffix, driveDest, jasnaRoot, chunkSize, transfers, stageInDir, logFn, onRenamed)
}

func uploadOneFileCtx(
	ctx context.Context,
	filePath, uploadMode, uploadSuffix, driveDest, jasnaRoot, chunkSize string,
	transfers int, stageInDir string, logFn func(string), onRenamed func(string),
) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cancelRequested.Load() || ctx.Err() != nil {
		return "", errors.New("用户手动取消")
	}
	filePath = expandHomeTilde(filePath)
	stageInDir = expandHomeTilde(stageInDir)
	mode := strings.ToLower(strings.TrimSpace(uploadMode))
	if mode == "none" {
		return "", nil
	}
	// Validate destination readiness BEFORE any rename so failed preconditions never alter local filenames.
	switch mode {
	case "drive_mount":
		if !isGoogleDriveMounted() {
			return "", errors.New("/content/drive 未挂载，无法拷贝到 Google Drive")
		}
		if driveDest == "" {
			driveDest = "/content/drive/MyDrive/Jasna/output"
		}
		var err error
		if driveDest, err = ensureDirReady(driveDest, 0o755); err != nil {
			return "", err
		}
	case "local_dir":
		if strings.TrimSpace(driveDest) == "" {
			return "", errors.New("未指定本地归档拷贝目录 (local_copy_dir)")
		}
		var err error
		if driveDest, err = ensureDirReady(driveDest, 0o755); err != nil {
			return "", err
		}
	default:
		if _, _, rcErr := ensureRcloneInstalled(jasnaRoot, "", "", "", "", logFn); rcErr != nil {
			return "", rcErr
		}
		if driveDest == "" {
			driveDest = "gdrive:Jasna/output"
		}
	}

	srcForUpload := filePath
	var stageTmp string
	if stageInDir != "" {
		if err := os.MkdirAll(stageInDir, 0o700); err != nil {
			return "", err
		}
		stageTmp = filepath.Join(stageInDir, filepath.Base(filePath))
		_ = os.Remove(stageTmp)
		if err := os.Link(filePath, stageTmp); err != nil {
			if err := copySimpleFile(filePath, stageTmp); err != nil {
				return "", err
			}
		}
		srcForUpload = stageTmp
		defer func() {
			if stageTmp != "" {
				_ = os.Remove(stageTmp)
			}
		}()
	}

	renamed, err := renameFileWithSuffix(srcForUpload, uploadSuffix, logFn)
	if err != nil {
		return "", err
	}
	if stageInDir != "" {
		stageTmp = renamed
	} else if renamed != filePath && onRenamed != nil {
		onRenamed(renamed)
	}
	srcForUpload = renamed

	if mode == "drive_mount" || mode == "local_dir" {
		dstTarget := filepath.Join(driveDest, filepath.Base(srcForUpload))
		if err := copyToDriveMountCtx(ctx, srcForUpload, dstTarget, logFn); err != nil {
			return "", err
		}
		if logFn != nil {
			if mode == "local_dir" {
				logFn("[jasna-studio] 已归档拷贝至本地目录: " + dstTarget)
			} else {
				logFn("[jasna-studio] 已备份到 Google Drive 挂载目录: " + dstTarget)
			}
		}
		return dstTarget, nil
	}

	remotePath, err := rcloneUploadCtx(ctx, srcForUpload, driveDest, jasnaRoot, chunkSize, transfers, logFn)
	if err != nil {
		return "", err
	}
	if logFn != nil {
		logFn("[jasna-studio] Google Drive 上传完成: " + remotePath)
	}
	return remotePath, nil
}

func copySimpleFile(src, dst string) error {
	if _, err := ensureDirReady(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	rf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer rf.Close()
	wf, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyBuffer(wf, rf, make([]byte, 4*1024*1024))
	closeErr := wf.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	return closeErr
}

type RetryUploadManifest struct {
	TaskID         string `json:"task_id"`
	JasnaRoot      string `json:"jasna_root"`
	MaxConcurrent  int    `json:"max_concurrent"`
	UploadMode     string `json:"upload_mode"`
	LocalCopyDir   string `json:"local_copy_dir,omitempty"`
	UploadSuffix   string `json:"upload_suffix"`
	DriveDest      string `json:"drive_dest"`
	RcloneConfig   string `json:"rclone_config,omitempty"`
	DriveChunkSize string `json:"drive_chunk_size,omitempty"`
	DriveTransfers int    `json:"drive_transfers,omitempty"`
}

func canTakeOverUploadRetry(st TaskStatus) bool {
	return strings.EqualFold(strings.TrimSpace(st.Stage), "retrying") &&
		strings.EqualFold(strings.TrimSpace(st.LastStage), "uploading")
}

func cmdRetryUploadStart() error {
	var rm RetryUploadManifest
	if err := json.NewDecoder(os.Stdin).Decode(&rm); err != nil {
		return fmt.Errorf("解析重试上传请求失败: %w", err)
	}
	rm.JasnaRoot = resolveJasnaRoot(rm.JasnaRoot)
	rm.LocalCopyDir = expandHomeTilde(rm.LocalCopyDir)
	rm.MaxConcurrent = clampMaxConc(rm.MaxConcurrent)
	tdir := filepath.Join(stateBase, rm.TaskID)
	stPath := filepath.Join(tdir, "status.json")
	if !fileExists(stPath) {
		return errors.New("找不到任务状态文件")
	}
	var st TaskStatus
	if err := loadJSON(stPath, &st); err != nil {
		return fmt.Errorf("读取任务状态失败: %w", err)
	}
	normalizeTaskPaths(nil, &st)
	tmuxName := st.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + rm.TaskID
	}
	alive := tmuxAlive(tmuxName)
	takeOver := alive && canTakeOverUploadRetry(st)
	if alive && !takeOver {
		return errors.New("当前任务仍在运行中")
	}

	if len(st.Items) > 0 {
		hasAny := false
		for _, it := range st.Items {
			if resolveLocalOutput(it.OutputPath, st.UploadSuffix, rm.UploadSuffix) != "" {
				hasAny = true
				break
			}
		}
		if !hasAny {
			return errors.New("批量任务下未找到任何本地已完成的输出视频文件")
		}
	} else {
		loc := resolveLocalOutput(st.OutputPath, st.UploadSuffix, rm.UploadSuffix)
		if loc == "" {
			return errors.New("找不到本地输出视频: " + st.OutputPath)
		}
	}

	if _, err := syncRcloneConfig(rm.JasnaRoot, rm.RcloneConfig); err != nil {
		return err
	}
	if err := saveJSONAtomic(filepath.Join(tdir, "retry_manifest.json"), rm); err != nil {
		return err
	}
	if err := ensureTmux(); err != nil {
		return err
	}
	if takeOver {
		_ = exec.Command("tmux", "kill-session", "-t", "="+tmuxName).Run()
		deadline := time.Now().Add(2 * time.Second)
		for tmuxAlive(tmuxName) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		if tmuxAlive(tmuxName) {
			return errors.New("无法终止旧上传重试会话，请稍后重试")
		}
		appendLog(filepath.Join(tdir, "task.log"), "[jasna-studio] 检测到旧上传重试会话，已切换为当前 Worker 立即重新上传...")
	}
	if err := launchTmux(tmuxName, 50000, []string{fmt.Sprintf("JASNA_MAX_CONCURRENT=%d", rm.MaxConcurrent)},
		selfExePath(), "retry-upload-run", "--task-id", rm.TaskID); err != nil {
		return err
	}
	fmt.Println("__RETRY_UPLOAD_STARTED__")
	return nil
}

func cmdRetryUploadRun(args []string) error {
	var taskID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--task-id" && i+1 < len(args) {
			taskID = args[i+1]
			i++
		}
	}
	if taskID == "" {
		return errors.New("missing --task-id")
	}
	tdir := filepath.Join(stateBase, taskID)
	stPath := filepath.Join(tdir, "status.json")
	logPath := filepath.Join(tdir, "task.log")
	rmPath := filepath.Join(tdir, "retry_manifest.json")

	var rm RetryUploadManifest
	if err := loadJSON(rmPath, &rm); err != nil {
		return err
	}
	var st TaskStatus
	if err := loadJSON(stPath, &st); err != nil {
		return err
	}
	normalizeTaskPaths(nil, &st)
	tmuxName := st.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + taskID
	}
	defer func() {
		_ = dispatchNextWaiting(tmuxName, rm.MaxConcurrent, rm.JasnaRoot)
	}()

	logBoth := func(msg string) {
		fmt.Println(msg)
		appendLog(logPath, msg)
	}

	suf := st.UploadSuffix
	if suf == "" && rm.UploadSuffix != "" {
		suf = rm.UploadSuffix
	}

	if len(st.Items) > 0 {
		isDirMode := st.InputSource == "dir"
		st.Stage = "uploading"
		st.LastStage = "uploading"
		st.Error = ""
		st.FinishedAt = ""
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(stPath, st)
		logBoth("=== [COLAB_STAGE:uploading] ===")
		logBoth("[jasna-studio] 开始批量重新上传本地成品到 Google Drive...")

		uploadedCnt := 0
		failedCnt := 0
		for idx := range st.Items {
			it := &st.Items[idx]
			if it.RemotePath != "" {
				continue
			}
			loc := resolveLocalOutput(it.OutputPath, suf, rm.UploadSuffix)
			if loc == "" {
				continue
			}
			it.Stage = "uploading"
			it.Error = ""
			st.CurrentItemIndex = idx
			st.CurrentItemName = filepath.Base(loc)
			st.UpdatedAt = utcNow()
			_ = saveJSONAtomic(stPath, st)

			stageDir := ""
			if isDirMode {
				stageDir = filepath.Join(tdir, ".upload_stage")
			}
			destTarget := effectiveUploadDest(rm.UploadMode, rm.DriveDest, rm.LocalCopyDir)
			rpath, upErr := uploadOneFile(
				loc, rm.UploadMode, suf, destTarget, rm.JasnaRoot,
				rm.DriveChunkSize, rm.DriveTransfers, stageDir, logBoth,
				func(renamed string) {
					it.OutputPath = renamed
					_ = saveJSONAtomic(stPath, st)
				},
			)
			if upErr != nil {
				it.Stage = "failed"
				it.Error = truncateStr(upErr.Error(), 300)
				failedCnt++
				logBoth(fmt.Sprintf("[jasna-studio] 重试上传失败 (%s): %v", loc, upErr))
				continue
			}
			it.RemotePath = rpath
			it.Stage = "succeeded"
			it.Progress = 100
			it.FinishedAt = utcNow()
			st.RemotePath = rpath
			uploadedCnt++
		}

		recomputeTaskCounts(&st)
		st.UpdatedAt = utcNow()
		st.FinishedAt = utcNow()
		if failedCnt == 0 && st.FailedItems == 0 {
			st.Stage = "succeeded"
			st.Error = ""
			logBoth(fmt.Sprintf("[jasna-studio] 批量重试上传完成: 本次上传 %d 项", uploadedCnt))
		} else {
			st.Stage = "failed"
			st.Error = fmt.Sprintf("批量重试上传部分失败 (成功 %d，失败 %d)", uploadedCnt, failedCnt)
		}
		_ = saveJSONAtomic(stPath, st)
		if failedCnt > 0 {
			return errors.New(st.Error)
		}
		return nil
	}

	loc := resolveLocalOutput(st.OutputPath, suf, rm.UploadSuffix)
	if loc == "" {
		return errors.New("找不到本地输出视频: " + st.OutputPath)
	}
	st.Stage = "uploading"
	st.LastStage = "uploading"
	st.Error = ""
	st.FinishedAt = ""
	st.OutputPath = loc
	st.UpdatedAt = utcNow()
	if st.StartedAt == "" {
		st.StartedAt = st.UpdatedAt
	}
	_ = saveJSONAtomic(stPath, st)
	logBoth("[jasna-studio] 开始重新上传成品到 Google Drive...")
	logBoth("=== [COLAB_STAGE:uploading] ===")

	curOut := loc
	destTarget := effectiveUploadDest(rm.UploadMode, rm.DriveDest, rm.LocalCopyDir)
	rpath, upErr := uploadOneFile(
		loc, rm.UploadMode, suf, destTarget, rm.JasnaRoot,
		rm.DriveChunkSize, rm.DriveTransfers, "", logBoth,
		func(renamed string) {
			curOut = renamed
			st.OutputPath = renamed
			_ = saveJSONAtomic(stPath, st)
		},
	)
	if upErr != nil {
		st.Stage = "failed"
		st.ExitCode = 1
		st.Error = "重试上传失败: " + truncateStr(upErr.Error(), 300)
		st.UpdatedAt = utcNow()
		st.FinishedAt = st.UpdatedAt
		_ = saveJSONAtomic(stPath, st)
		return upErr
	}

	st.Stage = "succeeded"
	st.ExitCode = 0
	st.Error = ""
	st.RemotePath = rpath
	st.OutputPath = curOut
	st.UpdatedAt = utcNow()
	st.FinishedAt = st.UpdatedAt
	_ = saveJSONAtomic(stPath, st)
	logBoth("[jasna-studio] 重试上传完成: " + rpath)
	return nil
}

func truncateStr(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen])
}

type TaskUploadUpdateRequest struct {
	TaskIDs        []string `json:"task_ids,omitempty"`
	AutoUpload     bool     `json:"auto_upload"`
	UploadMode     string   `json:"upload_mode"`
	LocalCopyDir   string   `json:"local_copy_dir,omitempty"`
	UploadSuffix   string   `json:"upload_suffix"`
	DriveDest      string   `json:"drive_dest"`
	DriveChunkSize string   `json:"drive_chunk_size,omitempty"`
	DriveTransfers int      `json:"drive_transfers,omitempty"`
}

func formatUploadTargetSummary(autoUpload bool, uploadMode, driveDest, localCopyDir string) string {
	mode := strings.ToLower(strings.TrimSpace(uploadMode))
	if !autoUpload || mode == "" || mode == "none" {
		return "关闭自动上传 (none)"
	}
	dest := strings.TrimSpace(effectiveUploadDest(mode, driveDest, localCopyDir))
	if dest == "" {
		return mode
	}
	return fmt.Sprintf("%s -> %s", mode, dest)
}

func applyUploadUpdateToTasks(req TaskUploadUpdateRequest) ([]string, error) {
	mode := strings.ToLower(strings.TrimSpace(req.UploadMode))
	if !req.AutoUpload || mode == "" || mode == "none" {
		mode = "none"
		req.AutoUpload = false
	}
	switch mode {
	case "none", "rclone", "drive_mount", "local_dir":
	default:
		return nil, fmt.Errorf("不支持的上传通道: %s", req.UploadMode)
	}

	newAuto := req.AutoUpload && mode != "none"
	newMode := mode
	newDriveDest := strings.TrimSpace(req.DriveDest)
	newLocalCopyDir := expandHomeTilde(strings.TrimSpace(req.LocalCopyDir))
	newSuffix := strings.TrimSpace(req.UploadSuffix)
	reqChunk := strings.TrimSpace(req.DriveChunkSize)

	updatedIDs := []string{}
	err := withQueueLock(func() error {
		var candIDs []string
		explicitIDs := len(req.TaskIDs) > 0
		if explicitIDs {
			seen := make(map[string]struct{}, len(req.TaskIDs))
			for _, rawID := range req.TaskIDs {
				id := strings.TrimSpace(rawID)
				if id == "" {
					continue
				}
				if !reWorkerTaskID.MatchString(id) {
					return fmt.Errorf("无效的任务 ID: %s", id)
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				candIDs = append(candIDs, id)
			}
		} else {
			manifestPaths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "manifest.json"))
			sort.Strings(manifestPaths)
			for _, mp := range manifestPaths {
				candIDs = append(candIDs, filepath.Base(filepath.Dir(mp)))
			}
		}

		for _, tid := range candIDs {
			tdir := filepath.Join(stateBase, tid)
			manifestPath := filepath.Join(tdir, "manifest.json")
			stPath := filepath.Join(tdir, "status.json")
			logPath := filepath.Join(tdir, "task.log")

			var m TaskManifest
			if loadJSON(manifestPath, &m) != nil {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(m.Mode), "trial") {
				continue
			}

			var st TaskStatus
			stLoaded := loadJSON(stPath, &st) == nil
			tmuxName := st.TmuxSession
			if tmuxName == "" {
				tmuxName = "cw_" + tid
			}
			alive := tmuxAlive(tmuxName)
			if !explicitIDs {
				if !alive && (!stLoaded || (st.Stage != "waiting" && !isWorkerTaskActiveStage(st.Stage))) {
					continue
				}
			}

			newChunk := m.DriveChunkSize
			if reqChunk != "" {
				newChunk = reqChunk
			}
			newTransfers := m.DriveTransfers
			if req.DriveTransfers > 0 {
				newTransfers = req.DriveTransfers
			}

			changed := m.AutoUpload != newAuto ||
				strings.ToLower(strings.TrimSpace(m.UploadMode)) != newMode ||
				strings.TrimSpace(m.DriveDest) != newDriveDest ||
				expandHomeTilde(strings.TrimSpace(m.LocalCopyDir)) != newLocalCopyDir ||
				strings.TrimSpace(m.UploadSuffix) != newSuffix ||
				m.DriveChunkSize != newChunk ||
				m.DriveTransfers != newTransfers
			if !changed {
				continue
			}

			m.AutoUpload = newAuto
			m.UploadMode = newMode
			m.DriveDest = newDriveDest
			m.LocalCopyDir = newLocalCopyDir
			m.UploadSuffix = newSuffix
			m.DriveChunkSize = newChunk
			m.DriveTransfers = newTransfers

			if err := saveJSONAtomic(manifestPath, m); err != nil {
				return err
			}
			if !alive && stLoaded {
				syncStatusUploadFields(&st, &m)
				st.UpdatedAt = utcNow()
				_ = saveJSONAtomic(stPath, st)
			}
			appendLog(logPath, fmt.Sprintf("[jasna-studio] 检测到设备上传配置已更新，修复完成后将应用新目标: %s", formatUploadTargetSummary(m.AutoUpload, m.UploadMode, m.DriveDest, m.LocalCopyDir)))
			updatedIDs = append(updatedIDs, tid)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updatedIDs, nil
}

func cmdTaskUpdateUpload() error {
	var req TaskUploadUpdateRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析更新上传配置请求失败: %w", err)
	}
	updatedIDs, err := applyUploadUpdateToTasks(req)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(updatedIDs)
	fmt.Println(uploadUpdateSentinel + string(raw))
	return nil
}
