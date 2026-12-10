package main

import (
	"context"
	"encoding/json"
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
	"syscall"
	"time"
)

func withQueueLock(fn func() error) error {
	if err := os.MkdirAll(stateBase, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(queueLockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := flockWait(f, true, 30*time.Second); err != nil {
		return err
	}
	return fn()
}

func waitingSortLess(aSt, bSt *TaskStatus, aID, bID string) bool {
	ordA := int(^uint(0) >> 1)
	if aSt.QueueOrder > 0 {
		ordA = aSt.QueueOrder
	}
	ordB := int(^uint(0) >> 1)
	if bSt.QueueOrder > 0 {
		ordB = bSt.QueueOrder
	}
	if ordA != ordB {
		return ordA < ordB
	}
	tsA := aSt.QueuedAt
	if tsA == "" {
		tsA = aSt.CreatedAt
	}
	tsB := bSt.QueuedAt
	if tsB == "" {
		tsB = bSt.CreatedAt
	}
	if tsA != tsB {
		return tsA < tsB
	}
	return aID < bID
}

func nextWaitingOrder() int {
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	maxOrder := 0
	for _, p := range paths {
		var st TaskStatus
		if loadJSON(p, &st) != nil {
			continue
		}
		if st.Stage == "waiting" && st.QueueOrder > maxOrder {
			maxOrder = st.QueueOrder
		}
	}
	if maxOrder > 0 {
		return maxOrder + 1
	}
	return 0
}

func checkJasnaBinary(jasnaRoot string) error {
	if jasnaRoot == "" {
		return nil
	}
	binPath := filepath.Join(resolveJasnaRoot(jasnaRoot), "current", "jasna")
	if !fileExists(binPath) {
		return fmt.Errorf("尚未检测到 Jasna 运行时 (%s)，请先点击「一键部署 Jasna LTX」完成安装", binPath)
	}
	return nil
}

func resolveTaskTmuxName(tdir, taskID string) string {
	var st TaskStatus
	if loadJSON(filepath.Join(tdir, "status.json"), &st) == nil && st.TmuxSession != "" {
		return st.TmuxSession
	}
	if taskID == "deploy" {
		return deployTmuxName
	}
	return "cw_" + taskID
}

func activeJasnaCount(excludeSession, jasnaRoot string) int {
	tmuxCnt := len(listComputeJasnaSessions(excludeSession))
	slotCnt := countHeldProcessSlots(jasnaRoot)
	if slotCnt > tmuxCnt {
		return slotCnt
	}
	return tmuxCnt
}

func isDeployOrInstallBusy(jasnaRoot string) bool {
	return isDeployRunning() || isInstallLockHeld(jasnaRoot)
}

func launchTaskTmux(tdir, tmuxName, taskID string, maxConc int) error {
	if !hasTaskRunner(tdir) {
		return fmt.Errorf("未找到任务清单 (%s)", filepath.Join(tdir, "manifest.json"))
	}
	envExtra := []string{fmt.Sprintf("JASNA_MAX_CONCURRENT=%d", clampMaxConc(maxConc))}
	return launchTmux(tmuxName, 50000, envExtra, selfExePath(), "task-run", "--task-id", taskID)
}

func hasTaskRunner(tdir string) bool {
	return fileExists(filepath.Join(tdir, "manifest.json"))
}

func isJasnaActivatedFast(jasnaRoot string) bool {
	ok, _ := isJasnaActivatedForKeyFast(jasnaRoot, "")
	return ok
}

func isJasnaActivatedForKeyFast(jasnaRoot, keyID string) (bool, string) {
	reqKey := strings.TrimSpace(keyID)
	pickMatch := func(legacy bool, keys []string) (bool, string) {
		if reqKey == "legacy" {
			return legacy, "legacy"
		}
		if reqKey != "" {
			for _, k := range keys {
				if k == reqKey {
					return true, k
				}
			}
			return false, ""
		}
		if legacy {
			return true, ""
		}
		if len(keys) > 0 {
			return true, keys[0]
		}
		return false, ""
	}

	fp := computeEnvFingerprint(jasnaRoot)
	var cache envProbeCache
	if loadJSON(envProbeCachePath(), &cache) == nil {
		age := float64(time.Now().UnixNano())/1e9 - cache.TS
		if fpRawMatches(cache.FP, fp) && cache.Activated && age >= 0 && age < 120 {
			legacy := cache.LegacyActivated
			if !legacy && len(cache.ActivatedKeyIDs) == 0 {
				legacy = true
			}
			if ok, resolved := pickMatch(legacy, cache.ActivatedKeyIDs); ok {
				return true, resolved
			}
		}
	}

	legacyAct, keyIDs, anyAct := probeAllActivations(jasnaRoot)
	if anyAct {
		ver := extractVersionFromCurrentLink(jasnaRoot)
		if ver == "" {
			if tag, _, ok := detectInstalledJasnaVersion(jasnaRoot); ok {
				ver = strings.TrimPrefix(tag, "v")
			}
		}
		if ver != "" {
			seedEnvProbeCacheFull(jasnaRoot, ver, anyAct, legacyAct, keyIDs)
		}
	}
	return pickMatch(legacyAct, keyIDs)
}

func findActiveRemoteTaskForPoolLocked(poolTaskID, excludeTaskID string, isAlive func(string) bool) (string, bool) {
	pid := strings.TrimSpace(poolTaskID)
	if pid == "" {
		return "", false
	}
	if isAlive == nil {
		isAlive = tmuxAlive
	}
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	for _, p := range paths {
		var other TaskStatus
		if loadJSON(p, &other) != nil {
			continue
		}
		otherID := strings.TrimSpace(other.ID)
		if otherID == "" {
			otherID = filepath.Base(filepath.Dir(p))
		}
		if otherID == "" || otherID == excludeTaskID {
			continue
		}
		if strings.TrimSpace(other.PoolTaskID) != pid {
			continue
		}
		if other.Stage == "waiting" {
			return otherID, true
		}
		if isActiveTaskStage(other.Stage) {
			tmuxName := strings.TrimSpace(other.TmuxSession)
			if tmuxName == "" {
				tmuxName = "cw_" + otherID
			}
			if isAlive(tmuxName) {
				return otherID, true
			}
		}
	}
	return "", false
}

func cmdTaskSubmit() error {
	var req struct {
		Manifest TaskManifest `json:"manifest"`
		Status   TaskStatus   `json:"status"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析提交任务请求失败: %w", err)
	}
	m := &req.Manifest
	st := &req.Status
	taskID := st.ID
	if taskID == "" {
		taskID = m.ID
	}
	if taskID == "" {
		return errors.New("missing task id")
	}
	m.Runner = "colab-worker"
	m.JasnaRoot = resolveJasnaRoot(m.JasnaRoot)
	normalizeTaskPaths(m, st)
	maxConc := clampMaxConc(m.MaxConcurrent)

	if err := checkJasnaBinary(m.JasnaRoot); err != nil {
		return err
	}
	if m.Mode != "trial" {
		actOK, resolvedKeyID := isJasnaActivatedForKeyFast(m.JasnaRoot, m.KeyID)
		if !actOK {
			if strings.TrimSpace(m.KeyID) != "" {
				return fmt.Errorf("指定的 Jasna Key (%s) 尚未在当前设备激活，请先完成在线激活或切换其他 Key", m.KeyID)
			}
			return errors.New("当前设备尚未完成 Jasna 在线激活，未激活状态下禁止创建正式修复任务，仅允许创建试用测速 (trial)；请先在主界面完成在线激活")
		}
		if strings.TrimSpace(m.KeyID) == "" && resolvedKeyID != "" {
			m.KeyID = resolvedKeyID
			st.KeyID = resolvedKeyID
		}
	}
	if strings.TrimSpace(m.KeyID) != "" && strings.TrimSpace(st.KeyID) == "" {
		st.KeyID = m.KeyID
	}
	if strings.TrimSpace(m.KeyName) != "" && strings.TrimSpace(st.KeyName) == "" {
		st.KeyName = m.KeyName
	}
	if m.Mode == "trial" && (m.InputSource == "batch" || m.InputSource == "dir") {
		return errors.New("试用测速模式 (trial) 仅支持单个视频，不支持多视频队列或目录批处理")
	}
	if m.PoolTaskID != "" && st.PoolTaskID == "" {
		st.PoolTaskID = m.PoolTaskID
	}

	tdir := filepath.Join(stateBase, taskID)
	if err := os.MkdirAll(tdir, 0o700); err != nil {
		return err
	}
	if m.WorkDir != "" {
		if _, err := ensureDirReady(m.WorkDir, 0o700); err != nil {
			return fmt.Errorf("创建工作目录失败 (%s): %w", m.WorkDir, err)
		}
	}
	if m.DownloadDir != "" {
		if _, err := ensureDirReady(m.DownloadDir, 0o755); err != nil {
			return fmt.Errorf("创建下载目录失败 (%s): %w", m.DownloadDir, err)
		}
	}
	if m.StageDir != "" {
		if _, err := ensureDirReady(m.StageDir, 0o755); err != nil {
			return fmt.Errorf("创建暂存目录失败 (%s): %w", m.StageDir, err)
		}
	}
	if m.OutputDir != "" {
		if _, err := ensureDirReady(m.OutputDir, 0o755); err != nil {
			return fmt.Errorf("创建输出目录失败 (%s): %w", m.OutputDir, err)
		}
	}
	if m.OutputPath != "" {
		outParent := filepath.Dir(m.OutputPath)
		if _, err := ensureDirReady(outParent, 0o755); err != nil {
			return fmt.Errorf("创建输出父目录失败 (%s): %w", outParent, err)
		}
	}
	if strings.EqualFold(strings.TrimSpace(m.UploadMode), "local_dir") && strings.TrimSpace(m.LocalCopyDir) != "" {
		if _, err := ensureDirReady(m.LocalCopyDir, 0o755); err != nil {
			return fmt.Errorf("创建归档目录失败 (%s): %w", m.LocalCopyDir, err)
		}
	}
	if strings.EqualFold(strings.TrimSpace(m.UploadMode), "drive_mount") && strings.TrimSpace(m.DriveDest) != "" && isGoogleDriveMounted() {
		if _, err := ensureDirReady(m.DriveDest, 0o755); err != nil {
			return fmt.Errorf("创建 Drive 挂载目录失败 (%s): %w", m.DriveDest, err)
		}
	}
	if _, err := syncRcloneConfig(m.JasnaRoot, m.RcloneConfig); err != nil {
		return err
	}
	if src := strings.ToLower(strings.TrimSpace(m.InputSource)); src == "remote" || src == "shared_path" || src == "batch" {
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 8*time.Second)
		populateTaskMediaInfo(probeCtx, st, m.JasnaRoot)
		probeCancel()
	}
	if err := saveJSONAtomic(filepath.Join(tdir, "manifest.json"), m); err != nil {
		return err
	}
	if err := saveJSONAtomic(filepath.Join(tdir, "status.json"), st); err != nil {
		return err
	}
	logPath := filepath.Join(tdir, "task.log")
	if !fileExists(logPath) {
		_ = writeFileAtomic(logPath, []byte{}, 0o600)
	}

	return withQueueLock(func() error {
		if err := checkJasnaBinary(m.JasnaRoot); err != nil {
			return err
		}
		if strings.TrimSpace(m.PoolTaskID) != "" {
			if existingID, dup := findActiveRemoteTaskForPoolLocked(m.PoolTaskID, taskID, tmuxAlive); dup {
				_ = os.RemoveAll(tdir)
				return fmt.Errorf("任务 %s 已在当前节点运行中（远端任务 %s），拒绝重复派发", m.PoolTaskID, existingID)
			}
		}
		stPath := filepath.Join(tdir, "status.json")
		tmuxName := st.TmuxSession
		if tmuxName == "" {
			tmuxName = "cw_" + taskID
		}
		runningCnt := activeJasnaCount("", m.JasnaRoot)
		deploying := isDeployOrInstallBusy(m.JasnaRoot)
		now := utcNow()

		canStartNow := !deploying && (runningCnt == 0 || (m.ForceStart && runningCnt < maxConc))
		if canStartNow {
			if err := ensureTmux(); err != nil {
				return err
			}
			st.Stage = "queued"
			st.QueueOrder = 0
			st.StartedAt = now
			st.UpdatedAt = now
			st.FinishedAt = ""
			st.Error = ""
			st.ExitCode = 0
			if err := saveJSONAtomic(stPath, st); err != nil {
				return err
			}
			if err := launchTaskTmux(tdir, tmuxName, taskID, maxConc); err != nil {
				return err
			}
			st.TmuxAlive = true
		} else {
			st.Stage = "waiting"
			st.StartedAt = ""
			if st.QueuedAt == "" {
				st.QueuedAt = now
			}
			st.QueueOrder = nextWaitingOrder()
			st.UpdatedAt = now
			st.FinishedAt = ""
			st.Error = ""
			st.ExitCode = 0
			if err := saveJSONAtomic(stPath, st); err != nil {
				return err
			}
			appendLog(logPath, "[jasna-studio] 当前设备已有运行中任务，已加入等待队列（不占用并发槽位；前序任务结束后自动启动，也可手动点击「并行执行」）")
			st.TmuxAlive = false
		}

		b, _ := json.Marshal(st)
		fmt.Println(submitSentinel + string(b))
		return nil
	})
}

func cmdQueueStart(args []string) error {
	var taskID, jasnaRoot string
	maxConc := 3
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--task-id":
			if i+1 < len(args) {
				taskID = args[i+1]
				i++
			}
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		case "--max-conc":
			if i+1 < len(args) {
				maxConc, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}
	maxConc = clampMaxConc(maxConc)
	return withQueueLock(func() error {
		if err := checkJasnaBinary(jasnaRoot); err != nil {
			return err
		}
		tdir := filepath.Join(stateBase, taskID)
		stPath := filepath.Join(tdir, "status.json")
		if !fileExists(stPath) || !hasTaskRunner(tdir) {
			return errors.New("远端任务工作状态已清理，无法并行启动（请重新提交任务）")
		}
		var st TaskStatus
		if err := loadJSON(stPath, &st); err != nil {
			return err
		}
		tmuxName := st.TmuxSession
		if tmuxName == "" {
			tmuxName = "cw_" + taskID
		}
		if tmuxAlive(tmuxName) {
			return errors.New("该任务已在运行中")
		}
		if st.Stage != "waiting" {
			return errors.New("仅支持对等待队列中的任务执行并行启动，失败或已取消任务请使用断点续传")
		}
		if isDeployOrInstallBusy(jasnaRoot) {
			return errors.New("当前设备正在部署或更新 Jasna，请等待部署完成后再启动任务")
		}
		runningCnt := activeJasnaCount("", jasnaRoot)
		if runningCnt >= maxConc {
			return fmt.Errorf("当前设备已有 %d 个运行中的 Jasna 任务，已达到最高并发上限 (%d)（单 Key 最多支持 3 个在线并发，多卡节点绑定多个 Key 可突破上限）", runningCnt, maxConc)
		}
		if err := ensureTmux(); err != nil {
			return err
		}
		now := utcNow()
		st.Stage = "queued"
		st.QueueOrder = 0
		st.StartedAt = now
		st.UpdatedAt = now
		st.FinishedAt = ""
		st.Error = ""
		st.ExitCode = 0
		if err := saveJSONAtomic(stPath, st); err != nil {
			return err
		}
		appendLog(filepath.Join(tdir, "task.log"), fmt.Sprintf("[jasna-studio] 用户手动触发并行执行（当前并发 %d/%d）", runningCnt+1, maxConc))
		if err := launchTaskTmux(tdir, tmuxName, taskID, maxConc); err != nil {
			return err
		}
		st.TmuxAlive = true
		b, _ := json.Marshal(st)
		fmt.Println(startSentinel + string(b))
		return nil
	})
}

func cmdQueueResume(args []string) error {
	var taskID, jasnaRoot string
	maxConc := 3
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--task-id":
			if i+1 < len(args) {
				taskID = args[i+1]
				i++
			}
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		case "--max-conc":
			if i+1 < len(args) {
				maxConc, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}
	maxConc = clampMaxConc(maxConc)
	return withQueueLock(func() error {
		if err := checkJasnaBinary(jasnaRoot); err != nil {
			return err
		}
		tdir := filepath.Join(stateBase, taskID)
		stPath := filepath.Join(tdir, "status.json")
		if !fileExists(stPath) || !hasTaskRunner(tdir) {
			return errors.New("远端任务工作状态已清理，无法原地续传（请重新提交任务）")
		}
		var st TaskStatus
		if err := loadJSON(stPath, &st); err != nil {
			return err
		}
		tmuxName := st.TmuxSession
		if tmuxName == "" {
			tmuxName = "cw_" + taskID
		}
		if tmuxAlive(tmuxName) {
			return errors.New("该任务当前仍在运行中，无需续传")
		}
		if st.Stage == "succeeded" {
			return errors.New("已完成的任务无需续传")
		}
		switch st.Stage {
		case "failed", "cancelled", "queued", "downloading", "downloading_weights", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading", "retrying":
		default:
			return errors.New("当前任务状态不支持断点续传")
		}

		now := utcNow()
		rcnt := st.ResumeCount + 1
		st.ResumeCount = rcnt
		st.Error = ""
		st.FinishedAt = ""
		st.ExitCode = 0
		st.UpdatedAt = now
		st.Resumable = false
		for i := range st.Items {
			switch st.Items[i].Stage {
			case "failed", "cancelled", "downloading", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
				st.Items[i].Stage = "pending"
				st.Items[i].Error = ""
				st.Items[i].FinishedAt = ""
			}
		}
		st.FailedItems = 0

		runningCnt := activeJasnaCount("", jasnaRoot)
		deploying := isDeployOrInstallBusy(jasnaRoot)
		logPath := filepath.Join(tdir, "task.log")
		if runningCnt == 0 && !deploying {
			if err := ensureTmux(); err != nil {
				return err
			}
			st.Stage = "queued"
			st.QueueOrder = 0
			if st.StartedAt == "" {
				st.StartedAt = now
			}
			if err := saveJSONAtomic(stPath, st); err != nil {
				return err
			}
			appendLog(logPath, fmt.Sprintf("\n=== [COLAB_RESUME:#%d] 正在复用工作目录断点续传 ===", rcnt))
			if err := launchTaskTmux(tdir, tmuxName, taskID, maxConc); err != nil {
				return err
			}
			st.TmuxAlive = true
		} else {
			st.Stage = "waiting"
			st.StartedAt = ""
			st.QueuedAt = now
			st.QueueOrder = nextWaitingOrder()
			if err := saveJSONAtomic(stPath, st); err != nil {
				return err
			}
			appendLog(logPath, fmt.Sprintf("\n=== [COLAB_RESUME:#%d] 断点续传已加入等待队列（前序任务结束后自动恢复，也可手动点击「并行执行」） ===", rcnt))
			st.TmuxAlive = false
		}

		b, _ := json.Marshal(st)
		fmt.Println(resumeSentinel + string(b))
		return nil
	})
}

func dispatchNextWaiting(excludeSession string, maxConc int, jasnaRoot string) error {
	return withQueueLock(func() error {
		tid, _ := dispatchNextWaitingLocked(excludeSession, maxConc, jasnaRoot)
		if tid != "" {
			fmt.Println("__DISPATCHED__:" + tid)
		}
		return nil
	})
}

func dispatchNextWaitingLocked(excludeSession string, maxConc int, jasnaRoot string) (string, *TaskStatus) {
	if isDeployOrInstallBusy(jasnaRoot) {
		return "", nil
	}
	if activeJasnaCount(excludeSession, jasnaRoot) > 0 {
		return "", nil
	}
	if jasnaRoot != "" && !fileExists(filepath.Join(resolveJasnaRoot(jasnaRoot), "current", "jasna")) {
		return "", nil
	}

	type cand struct {
		tid      string
		tdir     string
		stPath   string
		tmuxName string
		st       TaskStatus
	}
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	var cands []cand
	for _, stPath := range paths {
		var st TaskStatus
		if loadJSON(stPath, &st) != nil {
			continue
		}
		if st.Stage != "waiting" {
			continue
		}
		tdir := filepath.Dir(stPath)
		if !hasTaskRunner(tdir) {
			continue
		}
		tid := st.ID
		if tid == "" {
			tid = filepath.Base(tdir)
		}
		tmuxName := st.TmuxSession
		if tmuxName == "" {
			tmuxName = "cw_" + tid
		}
		if tmuxAlive(tmuxName) {
			continue
		}
		cands = append(cands, cand{tid: tid, tdir: tdir, stPath: stPath, tmuxName: tmuxName, st: st})
	}
	if len(cands) == 0 {
		return "", nil
	}
	sort.Slice(cands, func(i, j int) bool {
		return waitingSortLess(&cands[i].st, &cands[j].st, cands[i].tid, cands[j].tid)
	})
	chosen := cands[0]
	if err := ensureTmux(); err != nil {
		return "", nil
	}
	now := utcNow()
	chosen.st.Stage = "queued"
	chosen.st.QueueOrder = 0
	chosen.st.StartedAt = now
	chosen.st.UpdatedAt = now
	chosen.st.FinishedAt = ""
	chosen.st.Error = ""
	chosen.st.ExitCode = 0
	if err := saveJSONAtomic(chosen.stPath, chosen.st); err != nil {
		return "", nil
	}
	appendLog(filepath.Join(chosen.tdir, "task.log"), "[jasna-studio] 前序任务已结束，等待队列自动顺位启动")
	if err := launchTaskTmux(chosen.tdir, chosen.tmuxName, chosen.tid, maxConc); err != nil {
		return "", nil
	}
	chosen.st.TmuxAlive = true
	return chosen.tid, &chosen.st
}

func cmdQueueDispatch(args []string) error {
	var excludeSession, jasnaRoot string
	maxConc := 3
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--exclude-session":
			if i+1 < len(args) {
				excludeSession = args[i+1]
				i++
			}
		case "--max-conc":
			if i+1 < len(args) {
				maxConc, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		}
	}
	return dispatchNextWaiting(excludeSession, clampMaxConc(maxConc), jasnaRoot)
}

func cmdQueueReorder() error {
	var requested []string
	if err := json.NewDecoder(os.Stdin).Decode(&requested); err != nil {
		return fmt.Errorf("解析队列排序请求失败: %w", err)
	}
	return withQueueLock(func() error {
		ordered, err := reorderWaitingLocked(requested)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(ordered)
		fmt.Println(reorderSentinel + string(b))
		return nil
	})
}

func reorderWaitingLocked(requested []string) ([]string, error) {
	type entry struct {
		stPath string
		st     TaskStatus
	}
	waitingMap := make(map[string]entry)
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	for _, stPath := range paths {
		var st TaskStatus
		if loadJSON(stPath, &st) != nil || st.Stage != "waiting" {
			continue
		}
		tdir := filepath.Dir(stPath)
		if !hasTaskRunner(tdir) {
			continue
		}
		tid := st.ID
		if tid == "" {
			tid = filepath.Base(tdir)
		}
		tmuxName := st.TmuxSession
		if tmuxName == "" {
			tmuxName = "cw_" + tid
		}
		if tmuxAlive(tmuxName) {
			continue
		}
		waitingMap[tid] = entry{stPath: stPath, st: st}
	}

	var ordered []string
	seen := make(map[string]bool)
	for _, raw := range requested {
		tid := strings.TrimSpace(raw)
		if _, ok := waitingMap[tid]; ok && !seen[tid] {
			seen[tid] = true
			ordered = append(ordered, tid)
		}
	}
	type remEntry struct {
		tid string
		st  TaskStatus
	}
	var remaining []remEntry
	for tid, ent := range waitingMap {
		if !seen[tid] {
			remaining = append(remaining, remEntry{tid: tid, st: ent.st})
		}
	}
	sort.Slice(remaining, func(i, j int) bool {
		return waitingSortLess(&remaining[i].st, &remaining[j].st, remaining[i].tid, remaining[j].tid)
	})
	for _, r := range remaining {
		ordered = append(ordered, r.tid)
	}

	now := utcNow()
	for idx, tid := range ordered {
		ent := waitingMap[tid]
		ent.st.QueueOrder = idx + 1
		ent.st.UpdatedAt = now
		_ = saveJSONAtomic(ent.stPath, ent.st)
	}
	if ordered == nil {
		ordered = []string{}
	}
	return ordered, nil
}

func cmdTaskCancel(args []string) error {
	var taskID, jasnaRoot string
	maxConc := 3
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--task-id":
			if i+1 < len(args) {
				taskID = args[i+1]
				i++
			}
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		case "--max-conc":
			if i+1 < len(args) {
				maxConc, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}
	maxConc = clampMaxConc(maxConc)
	tdir := filepath.Join(stateBase, taskID)
	tmuxName := resolveTaskTmuxName(tdir, taskID)

	if tmuxAlive(tmuxName) {
		var pids []int
		if out, err := exec.Command("tmux", "list-panes", "-t", "="+tmuxName, "-F", "#{pane_pid}").Output(); err == nil {
			for _, row := range strings.Split(string(out), "\n") {
				if p, err := strconv.Atoi(strings.TrimSpace(row)); err == nil && p > 0 {
					pids = append(pids, p)
				}
			}
		}
		_ = exec.Command("tmux", "send-keys", "-t", "="+tmuxName, "C-c").Run()
		for i := 0; i < 20 && tmuxAlive(tmuxName); i++ {
			time.Sleep(250 * time.Millisecond)
		}
		if tmuxAlive(tmuxName) {
			for _, pid := range pids {
				_ = killProcessGroup(pid, syscall.SIGTERM)
			}
			for i := 0; i < 8 && tmuxAlive(tmuxName); i++ {
				time.Sleep(250 * time.Millisecond)
			}
		}
		if tmuxAlive(tmuxName) {
			_ = exec.Command("tmux", "kill-session", "-t", "="+tmuxName).Run()
			for _, pid := range pids {
				_ = killProcessGroup(pid, syscall.SIGKILL)
			}
		}
	}

	stPath := filepath.Join(stateBase, taskID, "status.json")
	_ = withQueueLock(func() error {
		var st TaskStatus
		if loadJSON(stPath, &st) == nil {
			now := utcNow()
			st.Stage = "cancelled"
			st.TmuxAlive = false
			st.Error = "用户手动取消"
			st.UpdatedAt = now
			st.FinishedAt = now
			for i := range st.Items {
				switch st.Items[i].Stage {
				case "downloading", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
					st.Items[i].Stage = "cancelled"
					st.Items[i].Error = "用户手动取消"
					st.Items[i].FinishedAt = now
				}
			}
			recomputeTaskCounts(&st)
			_ = saveJSONAtomic(stPath, st)
		}
		_, _ = dispatchNextWaitingLocked("", maxConc, jasnaRoot)
		return nil
	})
	fmt.Println("__CANCEL_OK__")
	return nil
}

var reWorkerTaskID = regexp.MustCompile(`^jasna_[a-f0-9]{8}$`)

func isWorkerTaskActiveStage(stage string) bool {
	switch stage {
	case "queued", "downloading", "downloading_weights", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading", "retrying":
		return true
	default:
		return false
	}
}

func deleteTaskLocked(taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if !reWorkerTaskID.MatchString(taskID) {
		return errors.New("无效的任务 ID")
	}
	tdir := filepath.Join(stateBase, taskID)
	var st TaskStatus
	stLoaded := loadJSON(filepath.Join(tdir, "status.json"), &st) == nil
	tmuxName := "cw_" + taskID
	if stLoaded && st.TmuxSession != "" {
		tmuxName = st.TmuxSession
	}
	if tmuxAlive(tmuxName) {
		return fmt.Errorf("任务 %s 正在运行，请先停止后再删除记录", taskID)
	}
	if stLoaded {
		if st.Stage == "waiting" || isWorkerTaskActiveStage(st.Stage) {
			return fmt.Errorf("任务 %s 当前处于 %s 状态，无法删除记录", taskID, st.Stage)
		}
	}
	// Only remove /tmp/colab-web-jasna/<taskID> metadata & logs; never delete user video outputs.
	if err := os.RemoveAll(tdir); err != nil {
		return fmt.Errorf("删除任务状态目录失败: %w", err)
	}
	return nil
}

func cmdTaskDelete(args []string) error {
	var taskID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--task-id" && i+1 < len(args) {
			taskID = args[i+1]
			i++
		}
	}
	if !reWorkerTaskID.MatchString(strings.TrimSpace(taskID)) {
		return errors.New("无效的任务 ID")
	}
	if err := withQueueLock(func() error {
		return deleteTaskLocked(taskID)
	}); err != nil {
		return err
	}
	fmt.Println("__TASK_DELETE_OK__")
	return nil
}

const (
	logTailAll         = -1
	logAllReadCapBytes = 8 * 1024 * 1024
	logAllMaxOutBytes  = 4 * 1024 * 1024
)

func parseTailArg(raw string, fallback int) int {
	s := strings.TrimSpace(raw)
	if strings.EqualFold(s, "all") {
		return logTailAll
	}
	if n, err := strconv.Atoi(s); err == nil && (n == logTailAll || n > 0) {
		return n
	}
	return fallback
}

func normalizeTailLines(n int) int {
	if n == logTailAll {
		return logTailAll
	}
	if n <= 0 {
		return 200
	}
	if n > 2000 {
		return 2000
	}
	return n
}

func collectTaskLogs(taskID string, tailLines int) (map[string]any, bool, string) {
	tailLines = normalizeTailLines(tailLines)
	dirName := taskID
	logFile := "task.log"
	tdir := filepath.Join(stateBase, dirName)
	if taskID == "deploy" {
		logFile = "deploy.log"
		stPath := filepath.Join(tdir, "status.json")
		logPath := filepath.Join(tdir, logFile)
		var d DeployStatus
		if reconciled, _ := reconcileDeployStatus(stPath, logPath, "", isDeployRunning(), false, time.Now().UTC()); reconciled != nil {
			d = *reconciled
		}
		tmuxName := d.TmuxSession
		if tmuxName == "" {
			tmuxName = deployTmuxName
		}
		alive := d.TmuxAlive
		logTxt := readTailLines(logPath, tailLines)
		paneTxt := ""
		if alive {
			paneTxt = captureTmuxPane(tmuxName, -120)
		}
		payload := map[string]any{
			"tmux_alive": alive,
			"stage":      d.Stage,
			"mode":       "run",
			"model":      "",
			"upscale":    "none",
			"log_text":   logTxt,
			"pane_text":  paneTxt,
		}
		return payload, alive, d.Stage
	}
	var st TaskStatus
	_ = loadJSON(filepath.Join(tdir, "status.json"), &st)
	tmuxName := st.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + taskID
	}
	alive := tmuxAlive(tmuxName)
	if st.Mode == "" {
		st.Mode = "run"
	}
	if st.Upscale == "" {
		st.Upscale = "none"
	}
	logTxt := readTailLines(filepath.Join(tdir, logFile), tailLines)
	paneTxt := ""
	if alive {
		paneTxt = captureTmuxPane(tmuxName, -120)
	}
	payload := map[string]any{
		"tmux_alive": alive,
		"stage":      st.Stage,
		"mode":       st.Mode,
		"model":      st.Model,
		"upscale":    st.Upscale,
		"log_text":   logTxt,
		"pane_text":  paneTxt,
	}
	return payload, alive, st.Stage
}

func cmdTaskLogs(args []string) error {
	var taskID string
	tailLines := 200
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--task-id":
			if i+1 < len(args) {
				taskID = args[i+1]
				i++
			}
		case "--tail":
			if i+1 < len(args) {
				tailLines = parseTailArg(args[i+1], tailLines)
				i++
			}
		}
	}
	payload, _, _ := collectTaskLogs(taskID, tailLines)
	b, _ := json.Marshal(payload)
	fmt.Println(logsSentinel + string(b))
	return nil
}

func readTailLines(p string, n int) string {
	n = normalizeTailLines(n)
	var readCap int64
	if n == logTailAll {
		readCap = logAllReadCapBytes
	} else {
		readCap = int64(n * 512)
		if readCap < 128*1024 {
			readCap = 128 * 1024
		} else if readCap > 512*1024 {
			readCap = 512 * 1024
		}
	}

	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return ""
	}
	sz := info.Size()
	if sz <= 0 {
		return ""
	}

	offset := sz - readCap
	if offset < 0 {
		offset = 0
	}
	if offset > 0 {
		if _, err := f.Seek(offset, 0); err != nil {
			return ""
		}
	}
	buf := make([]byte, sz-offset)
	readN, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return ""
	}
	txt := string(buf[:readN])
	if offset > 0 {
		if idx := strings.IndexAny(txt, "\n\r"); idx >= 0 {
			txt = txt[idx+1:]
		}
	}

	txt = strings.ReplaceAll(txt, "\r\n", "\n")
	txt = strings.ReplaceAll(txt, "\r", "\n")
	rawLines := strings.Split(txt, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, ln := range rawLines {
		trimmed := strings.TrimRight(ln, " \t")
		if trimmed == "" {
			continue
		}
		lines = append(lines, trimmed)
	}
	if n != logTailAll && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, "\n")
	if n == logTailAll && len(out) > logAllMaxOutBytes {
		out = out[len(out)-logAllMaxOutBytes:]
		if idx := strings.IndexByte(out, '\n'); idx >= 0 {
			out = out[idx+1:]
		}
	}
	return out
}

func cmdConfirm(args []string) error {
	var taskID, answer string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--task-id":
			if i+1 < len(args) {
				taskID = args[i+1]
				i++
			}
		case "--answer":
			if i+1 < len(args) {
				answer = args[i+1]
				i++
			}
		}
	}
	tmuxName := resolveTaskTmuxName(filepath.Join(stateBase, taskID), taskID)
	var cmd *exec.Cmd
	if answer == "Enter" {
		cmd = exec.Command("tmux", "send-keys", "-t", "="+tmuxName, "Enter")
	} else {
		cmd = exec.Command("tmux", "send-keys", "-t", "="+tmuxName, answer, "Enter")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("发送确认失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
