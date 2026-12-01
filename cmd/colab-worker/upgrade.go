package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type LegacyInspection struct {
	LegacyScriptsDetected bool
	LegacyRunningTasks    []string
	LegacyWaitingTasks    []string
	ControlMode           string
}

type WorkerUpgradeResult struct {
	Upgraded      bool     `json:"upgraded"`
	ControlMode   string   `json:"control_mode"`
	WorkerVersion string   `json:"worker_version"`
	MigratedTasks []string `json:"migrated_tasks,omitempty"`
	BridgeUpdated bool     `json:"bridge_updated,omitempty"`
	Message       string   `json:"message"`
}

func collectActiveBlockers(jasnaRoot string) []string {
	var blockers []string
	var activeJasnaTmux int
	for _, s := range listRunningJasna("") {
		if isTmuxSessionRunningTask(s) {
			activeJasnaTmux++
			blockers = append(blockers, "tmux:"+s)
		}
	}
	if isTmuxSessionRunningTask(deployTmuxName) {
		blockers = append(blockers, "tmux:"+deployTmuxName)
	}
	for _, s := range listRunningDownloadTmux() {
		if isTmuxSessionRunningTask(s) {
			blockers = append(blockers, "tmux:"+s)
		}
	}
	slotCnt := countHeldProcessSlots(jasnaRoot)
	if slotCnt > activeJasnaTmux {
		blockers = append(blockers, fmt.Sprintf("外部 Jasna 槽位锁占用(%d)", slotCnt))
	}
	if isInstallLockHeld(jasnaRoot) {
		blockers = append(blockers, "install.lock 正在被安装进程占用")
	}
	if procs := detectRunningJasnaProcesses(jasnaRoot); len(procs) > 0 && len(blockers) == 0 {
		blockers = append(blockers, procs...)
	} else if len(procs) > 0 {
		// Append any external script/jasna process not obvious from tmux names alone.
		for _, p := range procs {
			if strings.Contains(p, "(jasna.sh)") || strings.Contains(p, "(run_task.sh)") || strings.Contains(p, "(run_batch_queue.py)") || strings.Contains(p, "(run_download.py)") {
				blockers = append(blockers, p)
			}
		}
	}
	return blockers
}

func inspectLegacyState(jasnaRoot string) LegacyInspection {
	out := LegacyInspection{
		ControlMode: "worker",
	}

	if fileExists("/content/jasna-colab/jasna.sh") {
		out.LegacyScriptsDetected = true
	}

	unbridgedQueuePy := false
	qPath := filepath.Join(stateBase, "queue_dispatch.py")
	if raw, err := os.ReadFile(qPath); err == nil {
		out.LegacyScriptsDetected = true
		if !strings.Contains(string(raw), legacyQueueBridgeMarker) {
			unbridgedQueuePy = true
		}
	}

	stPaths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	sort.Strings(stPaths)
	for _, stPath := range stPaths {
		var st TaskStatus
		if loadJSON(stPath, &st) != nil {
			continue
		}
		tdir := filepath.Dir(stPath)
		tid := st.ID
		if tid == "" {
			tid = filepath.Base(tdir)
		}
		tmuxName := st.TmuxSession
		if tmuxName == "" {
			tmuxName = "cw_" + tid
		}
		alive := tmuxAlive(tmuxName)
		workerTask := isWorkerTaskDir(tdir)
		legacyRunSh := fileExists(filepath.Join(tdir, "run_task.sh"))
		if legacyRunSh {
			out.LegacyScriptsDetected = true
		}
		if workerTask {
			continue
		}
		if alive {
			out.LegacyRunningTasks = append(out.LegacyRunningTasks, tid)
		} else if legacyRunSh && (st.Stage == "waiting" || st.Stage == "failed" || st.Stage == "cancelled" || isActiveTaskStage(st.Stage)) {
			out.LegacyWaitingTasks = append(out.LegacyWaitingTasks, tid)
		}
	}

	if len(out.LegacyRunningTasks) > 0 || len(out.LegacyWaitingTasks) > 0 || unbridgedQueuePy {
		out.ControlMode = "hybrid"
	}
	_ = jasnaRoot
	return out
}

func migrateIdleLegacyTaskDir(tdir, defaultJasnaRoot string) (bool, error) {
	stPath := filepath.Join(tdir, "status.json")
	var st TaskStatus
	if err := loadJSON(stPath, &st); err != nil {
		return false, nil
	}
	tid := st.ID
	if tid == "" {
		tid = filepath.Base(tdir)
	}
	tmuxName := st.TmuxSession
	if tmuxName == "" {
		tmuxName = "cw_" + tid
	}
	if tmuxAlive(tmuxName) || isActiveTaskStage(st.Stage) {
		return false, nil
	}

	runSh := filepath.Join(tdir, "run_task.sh")
	manifestPath := filepath.Join(tdir, "manifest.json")
	if isWorkerTaskDir(tdir) {
		return false, nil
	}

	// Legacy batch tasks already had manifest.json + run_batch_queue.py + run_task.sh.
	if fileExists(manifestPath) {
		var m TaskManifest
		if err := loadJSON(manifestPath, &m); err == nil {
			m.Runner = "colab-worker"
			if m.ID == "" {
				m.ID = tid
			}
			if m.Session == "" {
				m.Session = st.Session
			}
			if m.InputSource == "" {
				if st.InputSource != "" {
					m.InputSource = st.InputSource
				} else {
					m.InputSource = "batch"
				}
			}
			if len(m.InputPaths) == 0 {
				if len(st.InputPaths) > 0 {
					m.InputPaths = append([]string(nil), st.InputPaths...)
				} else if len(st.Items) > 0 {
					for _, it := range st.Items {
						if it.InputPath != "" {
							m.InputPaths = append(m.InputPaths, it.InputPath)
						}
					}
				}
			}
			m.JasnaRoot = resolveJasnaRoot(firstNonEmpty(m.JasnaRoot, defaultJasnaRoot))
			if m.WorkDir == "" {
				m.WorkDir = st.WorkDir
			}
			if err := saveJSONAtomic(manifestPath, &m); err != nil {
				return false, err
			}
			if fileExists(runSh) {
				bakPath := runSh + ".legacy.bak"
				if !fileExists(bakPath) {
					_ = os.Rename(runSh, bakPath)
				} else {
					_ = os.Remove(runSh)
				}
			}
			return true, nil
		}
	}

	// Legacy remote/dir tasks remain runnable via run_task.sh; patch log truncation & download-skip safeguards.
	if fileExists(runSh) {
		patchLegacyRunScript(runSh, st.InputPath)
	}
	return false, nil
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func cmdUpgradeWorker(args []string) error {
	var jasnaRoot, workerSHA string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		case "--worker-sha":
			if i+1 < len(args) {
				workerSHA = args[i+1]
				i++
			}
		}
	}
	jasnaRoot = resolveJasnaRoot(jasnaRoot)

	return withQueueLock(func() error {
		if blockers := collectActiveBlockers(jasnaRoot); len(blockers) > 0 {
			return fmt.Errorf("当前有任务正在执行中（%s），为避免正在运行的 Jasna 任务失控或损毁，已拒绝执行升级迁移；请等待任务完成后再试", strings.Join(blockers, ", "))
		}

		bridgeUpdated := ensureLegacyQueueDispatchBridgeLocked()

		var migrated []string
		stPaths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
		sort.Strings(stPaths)
		for _, stPath := range stPaths {
			tdir := filepath.Dir(stPath)
			ok, err := migrateIdleLegacyTaskDir(tdir, jasnaRoot)
			if err != nil {
				return err
			}
			if ok {
				migrated = append(migrated, filepath.Base(tdir))
			}
		}

		meta := map[string]any{
			"control_mode":   "worker",
			"worker_version": workerVersion,
			"worker_sha256":  workerSHA,
			"upgraded_at":    utcNow(),
			"migrated_tasks": migrated,
			"bridge_updated": bridgeUpdated,
		}
		if err := saveJSONAtomic(filepath.Join(stateBase, "worker_meta.json"), meta); err != nil {
			return err
		}

		msg := "已切换至原生 colab-worker 控制模式"
		if len(migrated) > 0 {
			msg = fmt.Sprintf("已安全升级为 Worker 控制（已迁移 %d 个待机批量任务）", len(migrated))
		} else if bridgeUpdated {
			msg = "已升级为 Worker 控制并更新遗留队列调度桥接"
		}

		res := WorkerUpgradeResult{
			Upgraded:      true,
			ControlMode:   "worker",
			WorkerVersion: workerVersion,
			MigratedTasks: migrated,
			BridgeUpdated: bridgeUpdated,
			Message:       msg,
		}
		b, _ := json.Marshal(res)
		fmt.Println(upgradeSentinel + string(b))
		return nil
	})
}
