package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type GPUStatus struct {
	Name          string  `json:"name"`
	DriverVersion string  `json:"driver_version,omitempty"`
	UtilPercent   float64 `json:"util_percent"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemTotalMB    float64 `json:"mem_total_mb"`
	TempC         float64 `json:"temp_c"`
	PowerW        float64 `json:"power_w"`
}

type EnvStatus struct {
	ScriptsReady               bool     `json:"scripts_ready"`
	WorkerReady                bool     `json:"worker_ready"`
	WorkerVersion              string   `json:"worker_version,omitempty"`
	ControlMode                string   `json:"control_mode,omitempty"`
	ActiveSlots                int      `json:"active_slots,omitempty"`
	LegacyScriptsDetected      bool     `json:"legacy_scripts_detected,omitempty"`
	LegacyRunningTasks         []string `json:"legacy_running_tasks,omitempty"`
	LegacyWaitingTasks         []string `json:"legacy_waiting_tasks,omitempty"`
	WorkerUpgradePending       bool     `json:"worker_upgrade_pending,omitempty"`
	WorkerUpgradeBlockedReason string   `json:"worker_upgrade_blocked_reason,omitempty"`
	JasnaInstalled             bool     `json:"jasna_installed"`
	JasnaVersion               string   `json:"jasna_version,omitempty"`
	Activated                  bool     `json:"activated"`
	RcloneInstalled            bool     `json:"rclone_installed"`
	RcloneConfigured           bool     `json:"rclone_configured"`
	DriveMounted               bool     `json:"drive_mounted"`
	InstallLocked              bool     `json:"install_locked"`
	ProcessLocked              bool     `json:"process_locked"`
	DiskFreeGB                 float64  `json:"disk_free_gb"`
	TmuxReady                  bool     `json:"tmux_ready"`
}

type TmuxSessionInfo struct {
	Name      string `json:"name"`
	TabID     string `json:"tab_id"`
	Command   string `json:"command"`
	IsJasna   bool   `json:"is_jasna"`
	LastLines string `json:"last_lines,omitempty"`
}

type envProbeCache struct {
	FP           string  `json:"fp"`
	TS           float64 `json:"ts"`
	JasnaVersion string  `json:"jasna_version"`
	Activated    bool    `json:"activated"`
}

var smartTailKeywords = []string{
	"ltx ", "scan", "denoise", "compose", "stage ", "phase ", "step ",
	"detect", "restor", "upscal", "export", "encod", "mux",
	"视频导出完成", "在线激活", "jasna activated",
}

func buildSmartTail(logPath, tmuxName string) string {
	var parts []string
	if logPath != "" && fileExists(logPath) {
		if f, err := os.Open(logPath); err == nil {
			if info, stErr := f.Stat(); stErr == nil {
				sz := info.Size()
				headCut := sz - 65536
				if headCut < 0 {
					headCut = 0
				}
				if headCut > 0 {
					var clues []string
					var pos int64
					scanner := bufio.NewScanner(f)
					scanner.Buffer(make([]byte, 64*1024), 512*1024)
					for scanner.Scan() {
						rawLine := scanner.Text()
						pos += int64(len(rawLine)) + 1
						if pos > headCut {
							break
						}
						if idx := strings.LastIndex(rawLine, "\r"); idx >= 0 {
							rawLine = rawLine[idx+1:]
						}
						ln := strings.TrimSpace(rawLine)
						if ln == "" {
							continue
						}
						low := strings.ToLower(ln)
						matched := strings.Contains(low, "=== [colab_stage:") || strings.Contains(ln, "100%|")
						if !matched {
							for _, kw := range smartTailKeywords {
								if strings.Contains(low, kw) {
									matched = true
									break
								}
							}
						}
						if matched {
							clues = append(clues, truncateStr(ln, 200))
							if len(clues) > 200 {
								clues = clues[1:]
							}
						}
					}
					if len(clues) > 0 {
						parts = append(parts, strings.Join(clues, "\n"))
					}
				}
				if _, seekErr := f.Seek(headCut, 0); seekErr == nil {
					tailBytes := make([]byte, sz-headCut)
					n, _ := f.Read(tailBytes)
					if n > 0 {
						parts = append(parts, string(tailBytes[:n]))
					}
				}
			}
			_ = f.Close()
		}
	}
	if tmuxName != "" && tmuxAlive(tmuxName) {
		if pane := captureTmuxPane(tmuxName, -30); pane != "" {
			parts = append(parts, pane)
		}
	}
	return strings.Join(parts, "\n")
}

func computeEnvFingerprint(jasnaRoot string) string {
	curTarget, _ := filepath.EvalSymlinks(filepath.Join(jasnaRoot, "current"))
	cfgDir := filepath.Join(jasnaRoot, "config-online")
	var items []string
	if dirExists(cfgDir) {
		_ = filepath.WalkDir(cfgDir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(cfgDir, p)
			if info, stErr := d.Info(); stErr == nil {
				items = append(items, fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), info.Size(), info.ModTime().Unix()))
			}
			return nil
		})
		sort.Strings(items)
	}
	return curTarget + "|" + strings.Join(items, ";")
}

func hasResumeCache(t *TaskStatus, tdir string) bool {
	if t.CompletedItems > 0 || fileExists(filepath.Join(tdir, "infer.done")) {
		return true
	}
	if entries, err := os.ReadDir(tdir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "infer_done_") {
				return true
			}
		}
	}
	wdir := t.WorkDir
	if wdir == "" {
		wdir = filepath.Join("/content/jasna-jobs", t.ID, ".jasna-work")
	}
	if dirExists(wdir) {
		found := false
		_ = filepath.WalkDir(wdir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if (d.IsDir() && d.Name() == ".jasna-resume") || (!d.IsDir() && strings.HasPrefix(d.Name(), "infer_done_")) {
				found = true
				return filepath.SkipAll
			}
			return nil
		})
		return found
	}
	return false
}

func isActiveTaskStage(stage string) bool {
	switch stage {
	case "queued", "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
		return true
	}
	return false
}

func cmdOverview(args []string) error {
	var jasnaRoot string
	maxConc := 3
	for i := 0; i < len(args); i++ {
		switch args[i] {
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
	jasnaRoot = resolveJasnaRoot(jasnaRoot)
	maxConc = clampMaxConc(maxConc)

	var gpu *GPUStatus
	if hasCmd("nvidia-smi") {
		if out, err := exec.Command("nvidia-smi",
			"--query-gpu=name,driver_version,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw",
			"--format=csv,noheader,nounits").Output(); err == nil {
			for _, ln := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				parts := strings.Split(ln, ",")
				if len(parts) >= 7 {
					parseF := func(s string) float64 {
						v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
						return v
					}
					gpu = &GPUStatus{
						Name:          strings.TrimSpace(parts[0]),
						DriverVersion: strings.TrimSpace(parts[1]),
						UtilPercent:   parseF(parts[2]),
						MemUsedMB:     parseF(parts[3]),
						MemTotalMB:    parseF(parts[4]),
						TempC:         parseF(parts[5]),
						PowerW:        parseF(parts[6]),
					}
					break
				}
			}
		}
	}

	var diskFreeGB float64
	diskTarget := jasnaRoot
	if _, err := os.Stat(diskTarget); err != nil {
		diskTarget = "/root"
	}
	if freeB, err := diskFreeBytes(diskTarget); err == nil && freeB > 0 {
		diskFreeGB = math.Round(float64(freeB)/float64(1024*1024*1024)*10) / 10
	}

	legacyInfo := inspectLegacyState(jasnaRoot)
	activeSlots := countHeldProcessSlots(jasnaRoot)
	installBusy := isInstallLockHeld(jasnaRoot) || isDeployRunning()

	env := EnvStatus{
		ScriptsReady:          true,
		WorkerReady:           true,
		WorkerVersion:         workerVersion,
		ControlMode:           legacyInfo.ControlMode,
		ActiveSlots:           activeSlots,
		LegacyScriptsDetected: legacyInfo.LegacyScriptsDetected,
		LegacyRunningTasks:    legacyInfo.LegacyRunningTasks,
		LegacyWaitingTasks:    legacyInfo.LegacyWaitingTasks,
		JasnaInstalled:        isExecFile(filepath.Join(jasnaRoot, "current", "jasna")),
		RcloneInstalled:       hasCmd("rclone"),
		RcloneConfigured:      findRcloneConfigPath(jasnaRoot) != "",
		DriveMounted:          isMountPoint("/content/drive") || dirExists("/content/drive/MyDrive"),
		InstallLocked:         installBusy,
		DiskFreeGB:            diskFreeGB,
		TmuxReady:             hasCmd("tmux"),
	}

	if env.JasnaInstalled {
		fp := computeEnvFingerprint(jasnaRoot)
		var cache envProbeCache
		_ = loadJSON(envProbeCachePath(), &cache)
		age := float64(time.Now().UnixNano())/1e9 - cache.TS
		fpMatch := cache.FP == fp && fp != ""
		cacheFresh := fpMatch && ((cache.Activated && age < 120) || (!cache.Activated && age < 20))
		if cacheFresh {
			env.JasnaVersion = cache.JasnaVersion
			env.Activated = cache.Activated
		} else {
			verStr := ""
			actVal := false
			if fpMatch {
				verStr = cache.JasnaVersion
				actVal = cache.Activated
			}
			ctx1, c1 := context.WithTimeout(context.Background(), 12*time.Second)
			if verOut, vErr := runJasnaBinary(ctx1, jasnaRoot, "", true, "--version"); vErr == nil {
				lines := strings.Split(strings.TrimSpace(verOut), "\n")
				if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
					verStr = truncateStr(strings.TrimSpace(lines[0]), 64)
				}
			}
			c1()

			ctx2, c2 := context.WithTimeout(context.Background(), 12*time.Second)
			_, aErr := runJasnaBinary(ctx2, jasnaRoot, "", true, "--activation-status")
			c2()
			probeOK := ctx2.Err() == nil
			if probeOK {
				actVal = aErr == nil
			}
			env.JasnaVersion = verStr
			env.Activated = actVal
			if probeOK {
				_ = saveJSONAtomic(envProbeCachePath(), envProbeCache{
					FP:           fp,
					TS:           float64(time.Now().UnixNano()) / 1e9,
					JasnaVersion: verStr,
					Activated:    actVal,
				})
			}
		}
	}

	var deploy *DeployStatus
	deployTail := ""
	deployStatusPath := filepath.Join(stateBase, "deploy", "status.json")
	if fileExists(deployStatusPath) {
		var d DeployStatus
		if loadJSON(deployStatusPath, &d) == nil {
			tname := d.TmuxSession
			if tname == "" {
				tname = deployTmuxName
			}
			d.TmuxAlive = tmuxAlive(tname)
			deploy = &d
			deployTail = buildSmartTail(filepath.Join(stateBase, "deploy", "deploy.log"), tname)
		}
	}

	tasks := []TaskStatus{}
	taskTails := map[string]string{}
	runningCnt := 0
	hasWaiting := false

	stPaths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(stPaths)))
	for _, stPath := range stPaths {
		var t TaskStatus
		if loadJSON(stPath, &t) != nil {
			continue
		}
		tid := t.ID
		if tid == "" {
			tid = filepath.Base(filepath.Dir(stPath))
			t.ID = tid
		}
		tname := t.TmuxSession
		if tname == "" {
			tname = "cw_" + tid
		}
		alive := tmuxAlive(tname)
		t.TmuxAlive = alive
		tdir := filepath.Dir(stPath)
		runnerOK := hasTaskRunner(tdir)
		if !alive && t.Stage == "waiting" {
			if !runnerOK {
				t.Stage = "failed"
				if t.FinishedAt == "" {
					t.FinishedAt = utcNow()
				}
				if t.Error == "" {
					t.Error = "等待任务启动状态丢失，请重新提交任务"
				}
				_ = saveJSONAtomic(stPath, t)
			} else {
				hasWaiting = true
			}
		} else if !alive && isActiveTaskStage(t.Stage) {
			t.Stage = "failed"
			if t.FinishedAt == "" {
				t.FinishedAt = utcNow()
			}
			if t.Error == "" {
				t.Error = "后台 tmux 进程意外退出，请检查处理日志"
			}
			_ = saveJSONAtomic(stPath, t)
		}

		if alive || isActiveTaskStage(t.Stage) {
			runningCnt++
		}
		t.HasResumeCache = hasResumeCache(&t, tdir)
		t.Resumable = !alive && (t.Stage == "failed" || t.Stage == "cancelled") && runnerOK
		tasks = append(tasks, t)
		livePaneName := ""
		if alive {
			livePaneName = tname
		}
		taskTails[tid] = buildSmartTail(filepath.Join(tdir, "task.log"), livePaneName)
	}

	if runningCnt == 0 && hasWaiting && env.ActiveSlots == 0 && !env.InstallLocked {
		var dispatchedTID string
		_ = withQueueLock(func() error {
			dtid, _ := dispatchNextWaitingLocked("", maxConc, jasnaRoot)
			dispatchedTID = dtid
			return nil
		})
		if dispatchedTID != "" {
			dstPath := filepath.Join(stateBase, dispatchedTID, "status.json")
			var dt TaskStatus
			if loadJSON(dstPath, &dt) == nil {
				dtname := dt.TmuxSession
				if dtname == "" {
					dtname = "cw_" + dispatchedTID
				}
				dt.TmuxAlive = tmuxAlive(dtname)
				dt.Resumable = false
				for i := range tasks {
					if tasks[i].ID == dispatchedTID {
						dt.HasResumeCache = tasks[i].HasResumeCache
						tasks[i] = dt
						break
					}
				}
				paneName := ""
				if dt.TmuxAlive {
					paneName = dtname
				}
				taskTails[dispatchedTID] = buildSmartTail(filepath.Join(stateBase, dispatchedTID, "task.log"), paneName)
			}
		}
	}

	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].CreatedAt > tasks[j].CreatedAt
	})

	tmuxSessions := []TmuxSessionInfo{}
	if hasCmd("tmux") {
		if out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_name}|#{pane_current_command}").Output(); err == nil {
			for _, row := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				parts := strings.SplitN(row, "|", 2)
				sname := strings.TrimSpace(parts[0])
				if !strings.HasPrefix(sname, "cw_") {
					continue
				}
				cmdName := ""
				if len(parts) > 1 {
					cmdName = strings.TrimSpace(parts[1])
				}
				tabID := strings.TrimPrefix(sname, "cw_")
				lastLines := ""
				if capTxt := captureTmuxPane(sname, -12); capTxt != "" {
					var nonEmpty []string
					for _, ln := range strings.Split(capTxt, "\n") {
						if t := strings.TrimSpace(ln); t != "" {
							nonEmpty = append(nonEmpty, t)
						}
					}
					if len(nonEmpty) > 3 {
						nonEmpty = nonEmpty[len(nonEmpty)-3:]
					}
					lastLines = strings.Join(nonEmpty, "\n")
				}
				tmuxSessions = append(tmuxSessions, TmuxSessionInfo{
					Name:      sname,
					TabID:     tabID,
					Command:   cmdName,
					IsJasna:   strings.HasPrefix(tabID, "jasna_"),
					LastLines: lastLines,
				})
			}
		}
	}

	payload := map[string]any{
		"gpu":           gpu,
		"env":           env,
		"deploy":        deploy,
		"deploy_tail":   deployTail,
		"tasks":         tasks,
		"task_tails":    taskTails,
		"tmux_sessions": tmuxSessions,
	}
	b, _ := json.Marshal(payload)
	fmt.Println(overviewSentinel + string(b))
	return nil
}
