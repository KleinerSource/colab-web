package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxRetainedTransfers  = 50
	defaultTransferTail   = 200
	maxTransferTail       = 2000
	transferSaveThrottle  = 600 * time.Millisecond
)

var (
	reTransferJobID    = regexp.MustCompile(`^xfer_[a-f0-9]{8}$`)
	reTransferStats    = regexp.MustCompile(`(?:Transferred:\s*|NOTICE:\s*|\b)(\d+(?:\.\d+)?\s*[KMGTPE]?i?B\s*/\s*\d+(?:\.\d+)?\s*[KMGTPE]?i?B),\s*(\d{1,3})%(?:,\s*([^,\r\n]+))?(?:,\s*ETA\s*([^\r\n]+))?`)
	reTransferFallback = regexp.MustCompile(`(?:Transferred:|NOTICE:)\s*.*?(\d{1,3})%`)
)

type RcloneTransferItem struct {
	Index           int     `json:"index"`
	Name            string  `json:"name"`
	SourcePath      string  `json:"source_path"`
	DestPath        string  `json:"dest_path"`
	IsDir           bool    `json:"is_dir"`
	SizeBytes       int64   `json:"size_bytes,omitempty"`
	Stage           string  `json:"stage"` // pending | running | succeeded | failed | cancelled
	Progress        float64 `json:"progress"`
	TransferredText string  `json:"transferred_text,omitempty"`
	SpeedText       string  `json:"speed_text,omitempty"`
	ETAText         string  `json:"eta_text,omitempty"`
	Detail          string  `json:"detail,omitempty"`
	Error           string  `json:"error,omitempty"`
}

type RcloneTransferJob struct {
	ID          string               `json:"id"`
	Session     string               `json:"session"`
	Direction   string               `json:"direction"` // local_to_rclone | rclone_to_local | rclone_to_rclone
	Op          string               `json:"op"`        // copy | move
	Overwrite   bool                 `json:"overwrite"`
	SourceDir   string               `json:"source_dir,omitempty"`
	DestDir     string               `json:"dest_dir"`
	Stage       string               `json:"stage"` // queued | running | succeeded | partial | failed | cancelled
	Total       int                  `json:"total"`
	Completed   int                  `json:"completed"`
	Failed      int                  `json:"failed"`
	Progress    float64              `json:"progress"`
	SpeedText   string               `json:"speed_text,omitempty"`
	ETAText     string               `json:"eta_text,omitempty"`
	CurrentItem string               `json:"current_item,omitempty"`
	PID         int                  `json:"pid,omitempty"`
	CreatedAt   string               `json:"created_at,omitempty"`
	StartedAt   string               `json:"started_at,omitempty"`
	UpdatedAt   string               `json:"updated_at,omitempty"`
	FinishedAt  string               `json:"finished_at,omitempty"`
	DurationSec int64                `json:"duration_sec"`
	Error       string               `json:"error,omitempty"`
	Items       []RcloneTransferItem `json:"items"`
}

type RcloneTransferManifest struct {
	JobID          string               `json:"job_id"`
	Session        string               `json:"session"`
	JasnaRoot      string               `json:"jasna_root"`
	RcloneConfig   string               `json:"rclone_config,omitempty"`
	HTTPProxy      string               `json:"http_proxy,omitempty"`
	HTTPSProxy     string               `json:"https_proxy,omitempty"`
	NoProxy        string               `json:"no_proxy,omitempty"`
	Direction      string               `json:"direction"`
	Op             string               `json:"op"`
	Overwrite      bool                 `json:"overwrite"`
	SourceDir      string               `json:"source_dir,omitempty"`
	DestDir        string               `json:"dest_dir"`
	DriveChunkSize string               `json:"drive_chunk_size,omitempty"`
	Transfers      int                  `json:"transfers,omitempty"`
	Items          []RcloneTransferItem `json:"items"`
}

type rcloneTransferSubmitReq struct {
	Manifest RcloneTransferManifest `json:"manifest"`
	Status   RcloneTransferJob      `json:"status"`
}

type parsedTransferStats struct {
	Matched     bool
	Pct         float64
	HasPct      bool
	Transferred string
	Speed       string
	ETA         string
}

func parseRcloneTransferStatsLine(line string) parsedTransferStats {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return parsedTransferStats{}
	}
	if m := reTransferStats.FindStringSubmatch(trimmed); len(m) >= 3 {
		pct, err := strconv.ParseFloat(m[2], 64)
		res := parsedTransferStats{
			Matched:     true,
			Transferred: strings.TrimSpace(m[1]),
		}
		if err == nil {
			if pct < 0 {
				pct = 0
			} else if pct > 100 {
				pct = 100
			}
			res.Pct = pct
			res.HasPct = true
		}
		if len(m) >= 4 {
			res.Speed = strings.TrimSpace(m[3])
		}
		if len(m) >= 5 {
			res.ETA = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[4]), "."))
		}
		return res
	}
	if m := reTransferFallback.FindStringSubmatch(trimmed); len(m) >= 2 {
		pct, err := strconv.ParseFloat(m[1], 64)
		if err == nil {
			if pct < 0 {
				pct = 0
			} else if pct > 100 {
				pct = 100
			}
			return parsedTransferStats{
				Matched: true,
				Pct:     pct,
				HasPct:  true,
			}
		}
	}
	return parsedTransferStats{}
}

func recomputeTransferJob(job *RcloneTransferJob) {
	if job == nil {
		return
	}
	total := len(job.Items)
	completed, failed := 0, 0
	var pctSum float64
	for _, it := range job.Items {
		switch it.Stage {
		case "succeeded":
			completed++
			pctSum += 100.0
		case "failed", "cancelled":
			failed++
			pctSum += it.Progress
		default:
			pctSum += it.Progress
		}
	}
	job.Total = total
	job.Completed = completed
	job.Failed = failed
	if total > 0 {
		job.Progress = math.Round((pctSum/float64(total))*10) / 10
	} else {
		job.Progress = 0
	}
	job.UpdatedAt = utcNow()
	enrichTransferDuration(job)
}

func enrichTransferDuration(job *RcloneTransferJob) {
	if job == nil {
		return
	}
	startStr := strings.TrimSpace(job.StartedAt)
	if startStr == "" {
		startStr = strings.TrimSpace(job.CreatedAt)
	}
	if startStr == "" {
		return
	}
	start, err := time.Parse(time.RFC3339, startStr)
	if err != nil {
		return
	}
	end := time.Now().UTC()
	if strings.TrimSpace(job.FinishedAt) != "" {
		if parsedEnd, err2 := time.Parse(time.RFC3339, job.FinishedAt); err2 == nil {
			end = parsedEnd
		}
	}
	if !end.Before(start) {
		job.DurationSec = int64(end.Sub(start).Seconds())
	}
}

func prepareAndValidateTransferManifest(m *RcloneTransferManifest, st *RcloneTransferJob) error {
	if m == nil || st == nil {
		return errors.New("传输参数不能为空")
	}
	id := strings.TrimSpace(m.JobID)
	if id == "" {
		id = strings.TrimSpace(st.ID)
	}
	if !reTransferJobID.MatchString(id) {
		return fmt.Errorf("无效的传输任务 ID: %q", id)
	}
	m.JobID = id
	st.ID = id

	dir := strings.TrimSpace(m.Direction)
	if dir != "local_to_rclone" && dir != "rclone_to_local" && dir != "rclone_to_rclone" {
		return fmt.Errorf("不支持的传输方向: %q", dir)
	}
	op := strings.TrimSpace(m.Op)
	if op == "" {
		op = "copy"
	}
	if op != "copy" && op != "move" {
		return fmt.Errorf("不支持的传输操作: %q", op)
	}
	m.Op = op
	st.Op = op
	st.Direction = dir

	if len(m.Items) == 0 {
		return errors.New("传输列表不能为空")
	}

	switch dir {
	case "local_to_rclone":
		_, _, destFull, err := splitAndValidateRclonePath(m.DestDir)
		if err != nil {
			return err
		}
		m.DestDir = destFull
		st.DestDir = destFull
		m.SourceDir = expandHomeTilde(strings.TrimSpace(m.SourceDir))
		st.SourceDir = m.SourceDir

		for i := range m.Items {
			src := expandHomeTilde(strings.TrimSpace(m.Items[i].SourcePath))
			if src == "" {
				return fmt.Errorf("第 %d 项源路径为空", i+1)
			}
			if absSrc, absErr := filepath.Abs(src); absErr == nil {
				src = absSrc
			}
			info, stErr := os.Stat(src)
			if stErr != nil {
				return fmt.Errorf("本地源文件/目录不存在: %s", src)
			}
			name := filepath.Base(src)
			m.Items[i].Index = i
			m.Items[i].Name = name
			m.Items[i].SourcePath = src
			m.Items[i].IsDir = info.IsDir()
			if !info.IsDir() {
				m.Items[i].SizeBytes = info.Size()
			} else {
				m.Items[i].SizeBytes = 0
			}
			m.Items[i].DestPath = joinRclonePath(destFull, name)
			m.Items[i].Stage = "pending"
			m.Items[i].Progress = 0
		}

	case "rclone_to_local":
		destLocal := expandHomeTilde(strings.TrimSpace(m.DestDir))
		if destLocal == "" {
			return errors.New("本地目标目录不能为空")
		}
		if absDest, absErr := filepath.Abs(destLocal); absErr == nil {
			destLocal = absDest
		}
		if info, stErr := os.Stat(destLocal); stErr == nil && !info.IsDir() {
			return fmt.Errorf("目标路径是已存在的文件而非目录: %s", destLocal)
		}
		m.DestDir = destLocal
		st.DestDir = destLocal

		for i := range m.Items {
			_, sub, srcFull, err := splitAndValidateRclonePath(m.Items[i].SourcePath)
			if err != nil {
				return err
			}
			if op == "move" && sub == "" {
				return errors.New("禁止移动整个云盘根目录")
			}
			name := strings.TrimSpace(m.Items[i].Name)
			if name == "" || name == "." || name == "/" {
				if sub != "" {
					name = path.Base(sub)
				}
			}
			if name == "" || name == "." || name == "/" {
				return fmt.Errorf("无法解析云盘源条目名称: %s", srcFull)
			}
			m.Items[i].Index = i
			m.Items[i].Name = name
			m.Items[i].SourcePath = srcFull
			m.Items[i].DestPath = filepath.Join(destLocal, name)
			m.Items[i].Stage = "pending"
			m.Items[i].Progress = 0
		}

	case "rclone_to_rclone":
		_, _, destFull, err := splitAndValidateRclonePath(m.DestDir)
		if err != nil {
			return err
		}
		m.DestDir = destFull
		st.DestDir = destFull

		for i := range m.Items {
			_, sub, srcFull, err := splitAndValidateRclonePath(m.Items[i].SourcePath)
			if err != nil {
				return err
			}
			if op == "move" && sub == "" {
				return errors.New("禁止移动整个云盘根目录")
			}
			if destFull == srcFull || strings.HasPrefix(destFull, srcFull+"/") {
				return fmt.Errorf("不能将 %s 复制或移动到自身或其子目录中", srcFull)
			}
			name := strings.TrimSpace(m.Items[i].Name)
			if name == "" || name == "." || name == "/" {
				if sub != "" {
					name = path.Base(sub)
				}
			}
			if name == "" || name == "." || name == "/" {
				return fmt.Errorf("无法解析云盘源条目名称: %s", srcFull)
			}
			m.Items[i].Index = i
			m.Items[i].Name = name
			m.Items[i].SourcePath = srcFull
			m.Items[i].DestPath = joinRclonePath(destFull, name)
			m.Items[i].Stage = "pending"
			m.Items[i].Progress = 0
		}
	}

	st.Items = make([]RcloneTransferItem, len(m.Items))
	copy(st.Items, m.Items)
	if strings.TrimSpace(st.CreatedAt) == "" {
		st.CreatedAt = utcNow()
	}
	st.Stage = "queued"
	recomputeTransferJob(st)
	return nil
}

func cmdRcloneTransferSubmit() error {
	var req rcloneTransferSubmitReq
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-transfer-submit 参数失败: %w", err)
	}
	if err := prepareAndValidateTransferManifest(&req.Manifest, &req.Status); err != nil {
		return err
	}

	jobDir := filepath.Join(transferStateBase, req.Manifest.JobID)
	if err := os.MkdirAll(jobDir, 0o700); err != nil {
		return fmt.Errorf("创建传输任务目录失败: %w", err)
	}
	if err := saveJSONAtomic(filepath.Join(jobDir, "manifest.json"), req.Manifest); err != nil {
		return err
	}
	if err := saveJSONAtomic(filepath.Join(jobDir, "status.json"), req.Status); err != nil {
		return err
	}

	logPath := filepath.Join(jobDir, "transfer.log")
	pid, err := launchDetachedWorker(logPath, "rclone-transfer-run", "--id", req.Manifest.JobID)
	if err != nil {
		req.Status.Stage = "failed"
		req.Status.Error = truncateStr(err.Error(), 240)
		req.Status.FinishedAt = utcNow()
		_ = saveJSONAtomic(filepath.Join(jobDir, "status.json"), req.Status)
		return fmt.Errorf("启动后台传输进程失败: %w", err)
	}
	req.Status.PID = pid
	_ = writeFileAtomic(filepath.Join(jobDir, "pid.txt"), []byte(strconv.Itoa(pid)+"\n"), 0o600)
	_ = saveJSONAtomic(filepath.Join(jobDir, "status.json"), req.Status)

	b, _ := json.Marshal(req.Status)
	fmt.Println(rcloneTransferSubmitSentinel + string(b))
	return nil
}

func cmdRcloneTransferRun(args []string) error {
	var jobID string
	for i := 0; i < len(args); i++ {
		if args[i] == "--id" && i+1 < len(args) {
			jobID = strings.TrimSpace(args[i+1])
			i++
		}
	}
	if !reTransferJobID.MatchString(jobID) {
		return errors.New("missing or invalid --id")
	}

	jobDir := filepath.Join(transferStateBase, jobID)
	manifestPath := filepath.Join(jobDir, "manifest.json")
	statusPath := filepath.Join(jobDir, "status.json")
	logPath := filepath.Join(jobDir, "transfer.log")

	var manifest RcloneTransferManifest
	if err := loadJSON(manifestPath, &manifest); err != nil {
		return fmt.Errorf("读取传输清单失败: %w", err)
	}
	var status RcloneTransferJob
	if err := loadJSON(statusPath, &status); err != nil {
		status = RcloneTransferJob{
			ID:        manifest.JobID,
			Session:   manifest.Session,
			Direction: manifest.Direction,
			Op:        manifest.Op,
			Overwrite: manifest.Overwrite,
			SourceDir: manifest.SourceDir,
			DestDir:   manifest.DestDir,
			CreatedAt: utcNow(),
			Items:     manifest.Items,
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		appendLog(logPath, "[transfer] 收到终止信号，正在停止当前传输...")
		cancel()
	}()

	status.Stage = "running"
	status.StartedAt = utcNow()
	status.PID = os.Getpid()
	status.Error = ""
	recomputeTransferJob(&status)
	_ = saveJSONAtomic(statusPath, status)
	_ = writeFileAtomic(filepath.Join(jobDir, "pid.txt"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)

	appendLog(logPath, fmt.Sprintf("[transfer] 开始任务 %s (%s / %s, 共 %d 项)", status.ID, manifest.Direction, manifest.Op, len(manifest.Items)))

	failAll := func(errMsg string) {
		for i := range status.Items {
			if status.Items[i].Stage == "pending" || status.Items[i].Stage == "running" {
				status.Items[i].Stage = "failed"
				status.Items[i].Error = truncateStr(errMsg, 240)
			}
		}
		status.Stage = "failed"
		status.Error = truncateStr(errMsg, 240)
		status.SpeedText = ""
		status.ETAText = ""
		status.CurrentItem = ""
		status.FinishedAt = utcNow()
		recomputeTransferJob(&status)
		_ = saveJSONAtomic(statusPath, status)
		appendLog(logPath, "[transfer] 任务失败: "+errMsg)
	}

	resolvedRoot := resolveJasnaRoot(manifest.JasnaRoot)
	if _, _, instErr := ensureRcloneInstalled(resolvedRoot, logPath, manifest.HTTPProxy, manifest.HTTPSProxy, manifest.NoProxy, func(msg string) {
		appendLog(logPath, "[rclone] "+msg)
	}); instErr != nil {
		failAll(instErr.Error())
		return nil
	}
	rcloneBin, rcPath, env, cleanup, rtErr := prepareRcloneAboutRuntime(resolvedRoot, manifest.RcloneConfig, manifest.HTTPProxy, manifest.HTTPSProxy, manifest.NoProxy)
	if rtErr != nil {
		failAll(rtErr.Error())
		return nil
	}
	if cleanup != nil {
		defer cleanup()
	}

	chunkSize := strings.TrimSpace(manifest.DriveChunkSize)
	if chunkSize == "" {
		chunkSize = "64M"
	}
	transfers := manifest.Transfers
	if transfers <= 0 || transfers > 8 {
		transfers = 2
	}

	for i := range status.Items {
		if ctx.Err() != nil {
			for j := i; j < len(status.Items); j++ {
				if status.Items[j].Stage == "pending" {
					status.Items[j].Stage = "cancelled"
					status.Items[j].Detail = "用户已取消"
				}
			}
			break
		}

		it := &status.Items[i]
		it.Stage = "running"
		it.Progress = 0
		it.Detail = "准备传输..."
		it.Error = ""
		status.CurrentItem = it.Name
		status.SpeedText = ""
		status.ETAText = ""
		recomputeTransferJob(&status)
		_ = saveJSONAtomic(statusPath, status)

		if manifest.Direction == "rclone_to_local" {
			if mkErr := os.MkdirAll(filepath.Dir(it.DestPath), 0o755); mkErr != nil {
				it.Stage = "failed"
				it.Error = truncateStr(mkErr.Error(), 240)
				it.Detail = it.Error
				appendLog(logPath, fmt.Sprintf("[#%d %s] 创建本地目录失败: %v", i+1, it.Name, mkErr))
				recomputeTransferJob(&status)
				_ = saveJSONAtomic(statusPath, status)
				continue
			}
		}

		subCmd := "copyto"
		if it.IsDir {
			if manifest.Op == "move" {
				subCmd = "move"
			} else {
				subCmd = "copy"
			}
		} else if manifest.Op == "move" {
			subCmd = "moveto"
		}

		remoteTarget := it.DestPath
		if manifest.Direction == "rclone_to_local" {
			remoteTarget = it.SourcePath
		}
		remoteType, _ := lookupRcloneRemoteType(rcPath, remoteTarget)

		cmdArgs := []string{
			subCmd,
			it.SourcePath,
			it.DestPath,
			"--retries", "3",
			"--low-level-retries", "8",
			"--transfers", strconv.Itoa(transfers),
			"--stats", "1s",
			"--stats-one-line",
			"--stats-log-level", "NOTICE",
		}
		cmdArgs = append(cmdArgs, rcloneChunkFlags(remoteType, chunkSize)...)
		if !manifest.Overwrite {
			cmdArgs = append(cmdArgs, "--ignore-existing")
		}
		if it.IsDir && manifest.Op == "move" {
			cmdArgs = append(cmdArgs, "--delete-empty-src-dirs")
		}

		appendLog(logPath, fmt.Sprintf("[#%d %s] rclone %s %s -> %s", i+1, it.Name, subCmd, it.SourcePath, it.DestPath))

		cmd := exec.CommandContext(ctx, rcloneBin, cmdArgs...)
		cmd.Env = env
		configureProcessGroupKill(cmd)

		lastErrLine := ""
		lastSave := time.Now()

		tail, _, rc, runErr := streamProcess(cmd, func(line string, sep byte) {
			clean := strings.TrimSpace(line)
			if clean == "" {
				return
			}
			if sep == '\n' {
				appendLog(logPath, fmt.Sprintf("[#%d] %s", i+1, clean))
			}
			stats := parseRcloneTransferStatsLine(clean)
			if stats.Matched {
				if stats.HasPct {
					it.Progress = stats.Pct
				}
				if stats.Transferred != "" {
					it.TransferredText = stats.Transferred
				}
				if stats.Speed != "" {
					it.SpeedText = stats.Speed
					status.SpeedText = stats.Speed
				}
				if stats.ETA != "" {
					it.ETAText = stats.ETA
					status.ETAText = stats.ETA
				}
				parts := make([]string, 0, 3)
				if stats.Transferred != "" {
					parts = append(parts, stats.Transferred)
				}
				if stats.Speed != "" {
					parts = append(parts, stats.Speed)
				}
				if stats.ETA != "" {
					parts = append(parts, "ETA "+stats.ETA)
				}
				if len(parts) > 0 {
					it.Detail = strings.Join(parts, " · ")
				}
				if time.Since(lastSave) >= transferSaveThrottle {
					recomputeTransferJob(&status)
					_ = saveJSONAtomic(statusPath, status)
					lastSave = time.Now()
				}
			} else if strings.Contains(strings.ToLower(clean), "error") || strings.Contains(strings.ToLower(clean), "failed") {
				lastErrLine = clean
			}
		})

		if ctx.Err() != nil {
			it.Stage = "cancelled"
			it.Detail = "用户已取消"
			for j := i + 1; j < len(status.Items); j++ {
				if status.Items[j].Stage == "pending" {
					status.Items[j].Stage = "cancelled"
					status.Items[j].Detail = "用户已取消"
				}
			}
			break
		}

		if runErr != nil || rc != 0 {
			errMsg := lastErrLine
			if errMsg == "" && len(tail) > 0 {
				errMsg = tail[len(tail)-1]
			}
			if errMsg == "" && runErr != nil {
				errMsg = runErr.Error()
			}
			if errMsg == "" {
				errMsg = fmt.Sprintf("rclone 传输失败 (退出码 %d)", rc)
			}
			it.Stage = "failed"
			it.Error = truncateStr(errMsg, 240)
			it.Detail = it.Error
			appendLog(logPath, fmt.Sprintf("[#%d %s] 传输失败: %s", i+1, it.Name, errMsg))
		} else {
			if manifest.Direction == "rclone_to_local" && !it.IsDir {
				if stInfo, stErr := os.Stat(it.DestPath); stErr == nil && !stInfo.IsDir() {
					it.SizeBytes = stInfo.Size()
				}
			}
			it.Stage = "succeeded"
			it.Progress = 100
			it.Error = ""
			if it.Detail == "" || it.Detail == "准备传输..." {
				it.Detail = "传输完成"
			}
			appendLog(logPath, fmt.Sprintf("[#%d %s] 传输完成", i+1, it.Name))
		}
		recomputeTransferJob(&status)
		_ = saveJSONAtomic(statusPath, status)
	}

	recomputeTransferJob(&status)
	switch {
	case ctx.Err() != nil:
		status.Stage = "cancelled"
		status.Error = "用户已取消传输"
	case status.Failed == 0:
		status.Stage = "succeeded"
		status.Progress = 100
	case status.Completed > 0:
		status.Stage = "partial"
		status.Error = fmt.Sprintf("部分完成：成功 %d 项，失败 %d 项", status.Completed, status.Failed)
	default:
		status.Stage = "failed"
		if status.Error == "" {
			for _, it := range status.Items {
				if it.Error != "" {
					status.Error = it.Error
					break
				}
			}
		}
	}
	status.SpeedText = ""
	status.ETAText = ""
	status.CurrentItem = ""
	status.FinishedAt = utcNow()
	enrichTransferDuration(&status)
	_ = saveJSONAtomic(statusPath, status)
	appendLog(logPath, fmt.Sprintf("[transfer] 任务结束: stage=%s completed=%d failed=%d", status.Stage, status.Completed, status.Failed))
	return nil
}

func cmdRcloneTransferList() error {
	paths, _ := filepath.Glob(filepath.Join(transferStateBase, "xfer_*", "status.json"))
	jobs := make([]RcloneTransferJob, 0, len(paths))
	for _, stPath := range paths {
		var job RcloneTransferJob
		if err := loadJSON(stPath, &job); err != nil {
			continue
		}
		if job.ID == "" {
			job.ID = filepath.Base(filepath.Dir(stPath))
		}
		if (job.Stage == "queued" || job.Stage == "running") && job.PID > 0 && !isProcessAlive(job.PID) {
			for i := range job.Items {
				if job.Items[i].Stage == "pending" || job.Items[i].Stage == "running" {
					job.Items[i].Stage = "failed"
					if job.Items[i].Error == "" {
						job.Items[i].Error = "传输进程已意外退出"
					}
				}
			}
			job.Stage = "failed"
			if job.Error == "" {
				job.Error = "传输进程已意外退出"
			}
			job.SpeedText = ""
			job.ETAText = ""
			job.CurrentItem = ""
			job.FinishedAt = utcNow()
			recomputeTransferJob(&job)
			_ = saveJSONAtomic(stPath, job)
		} else {
			enrichTransferDuration(&job)
		}
		jobs = append(jobs, job)
	}

	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].CreatedAt != jobs[j].CreatedAt {
			return jobs[i].CreatedAt > jobs[j].CreatedAt
		}
		return jobs[i].ID > jobs[j].ID
	})

	if len(jobs) > maxRetainedTransfers {
		kept := make([]RcloneTransferJob, 0, maxRetainedTransfers)
		for _, job := range jobs {
			if len(kept) < maxRetainedTransfers || job.Stage == "queued" || job.Stage == "running" {
				kept = append(kept, job)
			} else if reTransferJobID.MatchString(job.ID) {
				_ = os.RemoveAll(filepath.Join(transferStateBase, job.ID))
			}
		}
		jobs = kept
	}

	b, _ := json.Marshal(jobs)
	fmt.Println(rcloneTransferListSentinel + string(b))
	return nil
}

func cmdRcloneTransferCancel() error {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-transfer-cancel 参数失败: %w", err)
	}
	id := strings.TrimSpace(req.ID)
	if !reTransferJobID.MatchString(id) {
		return errors.New("无效的传输任务 ID")
	}
	stPath := filepath.Join(transferStateBase, id, "status.json")
	var job RcloneTransferJob
	if err := loadJSON(stPath, &job); err != nil {
		return fmt.Errorf("传输任务不存在: %s", id)
	}

	if (job.Stage == "queued" || job.Stage == "running") && job.PID > 0 {
		_ = killProcessTree(job.PID, syscall.SIGTERM)
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if !isProcessAlive(job.PID) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if isProcessAlive(job.PID) {
			_ = killProcessTree(job.PID, syscall.SIGKILL)
		}
	}

	// Reload in case child already finalized; if still active, mark cancelled.
	_ = loadJSON(stPath, &job)
	if job.Stage == "queued" || job.Stage == "running" {
		for i := range job.Items {
			if job.Items[i].Stage == "pending" || job.Items[i].Stage == "running" {
				job.Items[i].Stage = "cancelled"
				job.Items[i].Detail = "用户已取消"
			}
		}
		job.Stage = "cancelled"
		job.Error = "用户已取消传输"
		job.SpeedText = ""
		job.ETAText = ""
		job.CurrentItem = ""
		job.FinishedAt = utcNow()
		recomputeTransferJob(&job)
		_ = saveJSONAtomic(stPath, job)
	}

	b, _ := json.Marshal(map[string]any{"ok": true, "id": id})
	fmt.Println(string(b))
	return nil
}

func cmdRcloneTransferDelete() error {
	var req struct {
		ID             string `json:"id"`
		ClearCompleted bool   `json:"clear_completed"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-transfer-delete 参数失败: %w", err)
	}
	if req.ClearCompleted {
		paths, _ := filepath.Glob(filepath.Join(transferStateBase, "xfer_*", "status.json"))
		for _, stPath := range paths {
			var job RcloneTransferJob
			if err := loadJSON(stPath, &job); err != nil {
				_ = os.RemoveAll(filepath.Dir(stPath))
				continue
			}
			if (job.Stage == "queued" || job.Stage == "running") && isProcessAlive(job.PID) {
				continue
			}
			_ = os.RemoveAll(filepath.Dir(stPath))
		}
		b, _ := json.Marshal(map[string]any{"ok": true})
		fmt.Println(string(b))
		return nil
	}

	id := strings.TrimSpace(req.ID)
	if !reTransferJobID.MatchString(id) {
		return errors.New("无效的传输任务 ID")
	}
	jobDir := filepath.Join(transferStateBase, id)
	var job RcloneTransferJob
	if err := loadJSON(filepath.Join(jobDir, "status.json"), &job); err == nil {
		if (job.Stage == "queued" || job.Stage == "running") && isProcessAlive(job.PID) {
			return errors.New("传输任务仍在运行，请先取消后再删除")
		}
	}
	if err := os.RemoveAll(jobDir); err != nil {
		return fmt.Errorf("删除传输记录失败: %w", err)
	}
	b, _ := json.Marshal(map[string]any{"ok": true, "id": id})
	fmt.Println(string(b))
	return nil
}

func cmdRcloneTransferLogs() error {
	var req struct {
		ID   string `json:"id"`
		Tail int    `json:"tail"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-transfer-logs 参数失败: %w", err)
	}
	id := strings.TrimSpace(req.ID)
	if !reTransferJobID.MatchString(id) {
		return errors.New("无效的传输任务 ID")
	}
	tail := req.Tail
	if tail <= 0 {
		tail = defaultTransferTail
	} else if tail > maxTransferTail {
		tail = maxTransferTail
	}

	logPath := filepath.Join(transferStateBase, id, "transfer.log")
	raw, err := os.ReadFile(logPath)
	var lines []string
	if err == nil {
		all := strings.Split(strings.ReplaceAll(strings.TrimRight(string(raw), "\r\n"), "\r\n", "\n"), "\n")
		if len(all) == 1 && all[0] == "" {
			all = nil
		}
		if len(all) > tail {
			all = all[len(all)-tail:]
		}
		lines = all
	}
	if lines == nil {
		lines = []string{}
	}
	b, _ := json.Marshal(map[string]any{
		"id":    id,
		"lines": lines,
	})
	fmt.Println(rcloneTransferLogsSentinel + string(b))
	return nil
}
