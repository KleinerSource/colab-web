package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	reStdLibcuda        = regexp.MustCompile(`libcuda\.so\.1 .*=> (/usr/lib64/nvidia/|/usr/lib/x86_64-linux-gnu/|/usr/lib64/|/usr/local/nvidia/lib64/)`)
	reVersionTag        = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	reAssetPart         = regexp.MustCompile(`^jasna-linux-nvidia-[a-zA-Z0-9._-]+\.tar\.zst\.part([0-9]+)$`)
	reRcloneRemote      = regexp.MustCompile(`^[A-Za-z0-9_-]+:$`)
	reColabDeviceFn     = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	jasnaReleaseAPIBase = "https://api.github.com/repos/Kruk2/jasna/releases"
)

type DeployManifest struct {
	JasnaRoot      string `json:"jasna_root"`
	Version        string `json:"version,omitempty"`
	Update         bool   `json:"update,omitempty"`
	UploadMode     string `json:"upload_mode,omitempty"`
	DriveDest      string `json:"drive_dest,omitempty"`
	RcloneConfig   string `json:"rclone_config,omitempty"`
	DriveChunkSize string `json:"drive_chunk_size,omitempty"`
	DriveTransfers int    `json:"drive_transfers,omitempty"`
}

type DeployStatus struct {
	Stage        string  `json:"stage"`
	Step         string  `json:"step,omitempty"`
	TmuxSession  string  `json:"tmux_session"`
	TabID        string  `json:"tab_id"`
	TmuxAlive    bool    `json:"tmux_alive"`
	Progress     float64 `json:"progress,omitempty"`
	ProgressText string  `json:"progress_text,omitempty"`
	Error        string  `json:"error,omitempty"`
	StartedAt    string  `json:"started_at,omitempty"`
	UpdatedAt    string  `json:"updated_at,omitempty"`
	FinishedAt   string  `json:"finished_at,omitempty"`
	ExitCode     int     `json:"exit_code"`
}

func resolveJasnaRoot(raw string) string {
	r := strings.TrimSpace(raw)
	if r == "" {
		r = "/root/jasna-pipeline"
	}
	if abs, err := filepath.Abs(r); err == nil {
		return abs
	}
	return filepath.Clean(r)
}

func hasStdLibcuda() bool {
	if fileExists("/usr/lib64/nvidia/libcuda.so.1") ||
		fileExists("/usr/lib/x86_64-linux-gnu/libcuda.so.1") ||
		fileExists("/usr/lib64/libcuda.so.1") {
		return true
	}
	for _, ldBin := range []string{"ldconfig", "/sbin/ldconfig", "/usr/sbin/ldconfig"} {
		out, err := exec.Command(ldBin, "-p").Output()
		if err == nil && reStdLibcuda.Match(out) {
			return true
		}
	}
	return false
}

func ensureColabNvidiaLibs(logFn func(string)) error {
	if _, err := os.Stat("/usr/lib64-nvidia/libcuda.so.1"); err != nil {
		return nil
	}
	if hasStdLibcuda() {
		return nil
	}
	if !isRootUser() {
		return errors.New("检测到 Colab 非标准驱动路径 /usr/lib64-nvidia，需要 root 权限将其注册到 /usr/lib64/nvidia 与 ldconfig。")
	}
	if logFn != nil {
		logFn("检测到 Colab 驱动目录 /usr/lib64-nvidia 未注册到系统库缓存，正在配置 /usr/lib64/nvidia 与 ldconfig...")
	}
	if err := os.MkdirAll("/usr/lib64/nvidia", 0o755); err != nil {
		return err
	}
	_ = os.Chown("/usr/lib64/nvidia", 0, 0)
	_ = os.Chmod("/usr/lib64/nvidia", 0o755)

	if !isMountPoint("/usr/lib64/nvidia") && !fileExists("/usr/lib64/nvidia/libcuda.so.1") {
		if err := exec.Command("mount", "--bind", "/usr/lib64-nvidia", "/usr/lib64/nvidia").Run(); err != nil {
			if logFn != nil {
				logFn("mount --bind 不可用，改用 cp -a 复制驱动库到 /usr/lib64/nvidia...")
			}
			if cpOut, cpErr := exec.Command("cp", "-a", "/usr/lib64-nvidia/.", "/usr/lib64/nvidia/").CombinedOutput(); cpErr != nil {
				return fmt.Errorf("复制驱动库失败: %v (%s)", cpErr, strings.TrimSpace(string(cpOut)))
			}
			_ = exec.Command("chown", "-R", "root:root", "/usr/lib64/nvidia").Run()
			_ = os.Chmod("/usr/lib64/nvidia", 0o755)
		}
	}

	if err := os.WriteFile("/etc/ld.so.conf.d/00-nvidia-driver.conf", []byte("/usr/lib64/nvidia\n"), 0o644); err != nil {
		return fmt.Errorf("写入 ld.so.conf.d 失败: %w", err)
	}
	_ = os.Chown("/etc/ld.so.conf.d/00-nvidia-driver.conf", 0, 0)
	if out, err := exec.Command("ldconfig").CombinedOutput(); err != nil {
		return fmt.Errorf("执行 ldconfig 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if !hasStdLibcuda() {
		return errors.New("已配置 /usr/lib64/nvidia，但 ldconfig 缓存仍未找到 libcuda.so.1。")
	}
	if logFn != nil {
		logFn("已将 Colab NVIDIA 驱动库注册到 /usr/lib64/nvidia 与 ldconfig。")
	}
	return nil
}

func buildJasnaEnv(jasnaRoot, licenseCode string, clearLicense bool) []string {
	stripNvidiaLD := fileExists("/usr/lib64-nvidia/libcuda.so.1") && hasStdLibcuda()
	env := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case "PYTHONPATH", "PYTHONHOME", "LD_PRELOAD", "XDG_CONFIG_HOME", "JASNA_LICENSE_CODE":
			continue
		case "LD_LIBRARY_PATH":
			if stripNvidiaLD && strings.Contains(v, "/usr/lib64-nvidia") {
				continue
			}
		}
		env = append(env, entry)
	}
	env = append(env, "XDG_CONFIG_HOME="+filepath.Join(jasnaRoot, "config-online"))
	if !clearLicense && licenseCode != "" {
		env = append(env, "JASNA_LICENSE_CODE="+licenseCode)
	}
	return env
}

func runJasnaBinary(ctx context.Context, jasnaRoot, licenseCode string, clearLicense bool, args ...string) (string, error) {
	curDir := filepath.Join(jasnaRoot, "current")
	binPath := filepath.Join(curDir, "jasna")
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = curDir
	cmd.Env = buildJasnaEnv(jasnaRoot, licenseCode, clearLicense)
	configureProcessGroupKill(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func runJasnaBinarySplit(ctx context.Context, jasnaRoot, licenseCode string, clearLicense bool, args ...string) (stdout, stderr string, err error) {
	curDir := filepath.Join(jasnaRoot, "current")
	binPath := filepath.Join(curDir, "jasna")
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = curDir
	cmd.Env = buildJasnaEnv(jasnaRoot, licenseCode, clearLicense)
	configureProcessGroupKill(cmd)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

var reSemverLike = regexp.MustCompile(`v?\d+\.\d+\.\d+`)

func parseJasnaVersionOutput(stdout, stderr string) string {
	pickFrom := func(raw string) string {
		var fallback string
		for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
			clean := strings.TrimSpace(ln)
			if clean == "" {
				continue
			}
			low := strings.ToLower(clean)
			if strings.Contains(low, "checking the installation") || strings.Contains(low, "checking installation") {
				continue
			}
			for _, prefix := range []string{"jasna:", "jasna "} {
				if strings.HasPrefix(strings.ToLower(clean), prefix) {
					clean = strings.TrimSpace(clean[len(prefix):])
					break
				}
			}
			if clean == "" {
				continue
			}
			if reSemverLike.MatchString(clean) {
				return truncateStr(clean, 64)
			}
			if fallback == "" {
				fallback = truncateStr(clean, 64)
			}
		}
		return fallback
	}
	if v := pickFrom(stdout); v != "" {
		return v
	}
	return pickFrom(stderr)
}

func checkActivationStatus(jasnaRoot string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _, err := runJasnaBinarySplit(ctx, jasnaRoot, "", true, "--activation-status")
	return err == nil
}

func ffprobeHasVideo(filePath string) bool {
	st, err := os.Stat(filePath)
	if err != nil || st.IsDir() || st.Size() <= 0 {
		return false
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_name", "-of", "csv=p=0", filePath).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

func testNVENC(jasnaRoot, codec, gpu string) error {
	if codec == "" {
		codec = "hevc"
	}
	if gpu == "" {
		gpu = "0"
	}
	curDir := filepath.Join(jasnaRoot, "current")
	ffmpegBin := filepath.Join(curDir, "tools", "ffmpeg")
	cmd := exec.Command(ffmpegBin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=1:size=1280x720", "-c:v", codec+"_nvenc", "-gpu", gpu, "-f", "null", "-")
	cmd.Dir = curDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("NVENC 编码测试失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func syncRcloneConfig(jasnaRoot, rcloneCfg string) (string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(rcloneCfg, "\r\n", "\n"))
	if trimmed == "" {
		return "", nil
	}
	p := filepath.Join(jasnaRoot, "config", "rclone", "rclone.conf")
	if err := writeFileAtomic(p, []byte(trimmed+"\n"), 0o600); err != nil {
		return "", err
	}
	return p, nil
}

func jasnaReleaseEndpoint(version string) (string, error) {
	v := strings.TrimSpace(version)
	if v == "" {
		return jasnaReleaseAPIBase + "/latest", nil
	}
	if !reVersionTag.MatchString(v) {
		return "", errors.New("版本号必须采用 vX.Y.Z 格式。")
	}
	return jasnaReleaseAPIBase + "/tags/" + v, nil
}

func normalizeJasnaVersionTag(raw string) string {
	cleaned := parseJasnaVersionOutput(raw, "")
	if cleaned == "" {
		cleaned = strings.TrimSpace(raw)
	}
	m := reSemverLike.FindString(cleaned)
	if m == "" {
		return ""
	}
	m = strings.TrimLeft(m, "vV")
	return "v" + m
}

func parseSemverParts(tag string) ([3]int, bool) {
	var parts [3]int
	norm := normalizeJasnaVersionTag(tag)
	if norm == "" {
		return parts, false
	}
	segs := strings.Split(strings.TrimPrefix(norm, "v"), ".")
	if len(segs) != 3 {
		return parts, false
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(segs[i])
		if err != nil {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

func compareSemverTags(a, b string) (int, bool) {
	pa, okA := parseSemverParts(a)
	pb, okB := parseSemverParts(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1, true
		}
		if pa[i] > pb[i] {
			return 1, true
		}
	}
	return 0, true
}

func detectInstalledJasnaVersion(jasnaRoot string) (tag string, rawOut string, ok bool) {
	curLink := filepath.Join(jasnaRoot, "current")
	curBin := filepath.Join(curLink, "jasna")
	if !isExecFile(curBin) {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	verOut, verErrOut, err := runJasnaBinarySplit(ctx, jasnaRoot, "", true, "--version")
	parsed := parseJasnaVersionOutput(verOut, verErrOut)
	if err != nil {
		if parsed == "" {
			parsed = strings.TrimSpace(verOut + "\n" + verErrOut)
		}
		return "", parsed, false
	}
	tag = normalizeJasnaVersionTag(parsed)
	if tag == "" {
		if resolved, rErr := filepath.EvalSymlinks(curLink); rErr == nil {
			tag = normalizeJasnaVersionTag(filepath.Base(resolved))
		}
	}
	return tag, parsed, true
}

func shouldSkipJasnaInstall(installedTag, targetTag, pinnedVersion string) (skip bool, reason string) {
	inst := normalizeJasnaVersionTag(installedTag)
	target := normalizeJasnaVersionTag(targetTag)
	if inst == "" || target == "" {
		return false, ""
	}
	pinned := strings.TrimSpace(pinnedVersion)
	if inst == target {
		if pinned != "" {
			return true, fmt.Sprintf("当前已安装 Jasna %s 与目标版本 %s 一致，跳过重复安装。", inst, target)
		}
		return true, fmt.Sprintf("当前已安装 Jasna %s 已与 GitHub 最新版本 %s 一致，无需重复更新。", inst, target)
	}
	if pinned == "" {
		if cmp, ok := compareSemverTags(inst, target); ok && cmp > 0 {
			return true, fmt.Sprintf("当前已安装 Jasna %s 高于 GitHub 最新正式版本 %s，无需重复更新。", inst, target)
		}
	}
	return false, ""
}

func preserveOrSeedEnvProbeCache(jasnaRoot, resolvedTag string) {
	var oldCache envProbeCache
	_ = loadJSON(envProbeCachePath(), &oldCache)
	cfgFP := computeConfigOnlineFingerprint(jasnaRoot)

	activated := false
	if oldCache.Activated && cfgFP != "" && extractConfigFPFromEnvFP(oldCache.FP) == cfgFP {
		activated = true
	} else {
		activated = checkActivationStatus(jasnaRoot)
	}

	ver := strings.TrimPrefix(normalizeJasnaVersionTag(resolvedTag), "v")
	if ver == "" {
		ver = extractVersionFromCurrentLink(jasnaRoot)
	}
	if ver != "" {
		seedEnvProbeCache(jasnaRoot, ver, activated)
		return
	}
	_ = os.Remove(envProbeCachePath())
}

func cmdDeployStart() error {
	var m DeployManifest
	if err := json.NewDecoder(os.Stdin).Decode(&m); err != nil {
		return fmt.Errorf("解析部署配置失败: %w", err)
	}
	m.JasnaRoot = resolveJasnaRoot(m.JasnaRoot)
	m.Version = strings.TrimSpace(m.Version)
	if m.Version != "" && !reVersionTag.MatchString(m.Version) {
		return errors.New("版本号必须符合 vX.Y.Z 格式，例如 v0.12.3")
	}

	if running := listRunningJasna(""); len(running) > 0 {
		return errors.New("当前设备有正在运行的 Jasna 任务，禁止在任务运行期间更新或重装版本")
	}
	if countHeldProcessSlots(m.JasnaRoot) > 0 {
		return errors.New("当前设备存在运行中的 Jasna 进程槽位占用，禁止在任务运行期间更新或重装版本")
	}
	if isInstallLockHeld(m.JasnaRoot) {
		return errors.New("已有安装或更新进程正在运行，请等待完成")
	}
	if procs := detectRunningJasnaProcesses(m.JasnaRoot); len(procs) > 0 {
		return fmt.Errorf("当前设备检测到正在运行的 Jasna 相关进程 (%s)，禁止在任务运行期间更新或重装版本", strings.Join(procs, ", "))
	}
	if isDeployRunning() {
		fmt.Println("__ALREADY_RUNNING__")
		return nil
	}
	// Clear any ghost idle shell left on cw_jasna_deploy from older builds before launching a fresh deploy.
	if tmuxAlive(deployTmuxName) {
		_ = exec.Command("tmux", "kill-session", "-t", "="+deployTmuxName).Run()
	}

	deployDir := filepath.Join(stateBase, "deploy")
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		return err
	}

	if (m.Update || m.Version != "") && isExecFile(filepath.Join(m.JasnaRoot, "current", "jasna")) {
		_ = ensureColabNvidiaLibs(nil)
		if installedTag, _, ok := detectInstalledJasnaVersion(m.JasnaRoot); ok && installedTag != "" {
			endpoint, err := jasnaReleaseEndpoint(m.Version)
			if err != nil {
				return err
			}
			targetTag, _, err := fetchJasnaReleaseAssetsWithOptions(endpoint, 10*time.Second, 2)
			if err != nil {
				return fmt.Errorf("检查 GitHub 发行版本失败: %w", err)
			}
			if skip, reason := shouldSkipJasnaInstall(installedTag, targetTag, m.Version); skip {
				if hasCmd("rclone") && testNVENC(m.JasnaRoot, "hevc", "0") == nil {
					if m.UploadMode == "rclone" && strings.TrimSpace(m.RcloneConfig) != "" {
						_, _ = syncRcloneConfig(m.JasnaRoot, m.RcloneConfig)
					}
					logPath := filepath.Join(deployDir, "deploy.log")
					_ = writeFileAtomic(logPath, []byte{}, 0o600)
					nowLog := func(msg string) {
						appendLog(logPath, fmt.Sprintf("[%s] %s", time.Now().Format("2006-01-02 15:04:05"), msg))
					}
					nowLog("当前已安装 Jasna 版本：" + installedTag)
					nowLog("GitHub 目标发行版本：" + targetTag)
					nowLog(reason)

					step := fmt.Sprintf("已是最新版本 (%s)，无需更新", installedTag)
					if m.Version != "" {
						step = fmt.Sprintf("已安装目标版本 (%s)，无需重复安装", installedTag)
					}
					now := utcNow()
					upToDateSt := DeployStatus{
						Stage:        "succeeded",
						Step:         step,
						TmuxSession:  deployTmuxName,
						TabID:        deployTabID,
						TmuxAlive:    false,
						Progress:     100,
						ProgressText: reason,
						StartedAt:    now,
						UpdatedAt:    now,
						FinishedAt:   now,
						ExitCode:     0,
					}
					if err := saveJSONAtomic(filepath.Join(deployDir, "status.json"), upToDateSt); err != nil {
						return err
					}
					preserveOrSeedEnvProbeCache(m.JasnaRoot, installedTag)
					b, err := json.Marshal(upToDateSt)
					if err != nil {
						return err
					}
					fmt.Println(deployUpToDateSentinel + string(b))
					return nil
				}
			}
		}
	}

	if err := saveJSONAtomic(filepath.Join(deployDir, "manifest.json"), m); err != nil {
		return err
	}
	initSt := DeployStatus{
		Stage:       "deploying",
		Step:        "准备部署环境",
		TmuxSession: deployTmuxName,
		TabID:       deployTabID,
		StartedAt:   utcNow(),
		UpdatedAt:   utcNow(),
	}
	if err := saveJSONAtomic(filepath.Join(deployDir, "status.json"), initSt); err != nil {
		return err
	}
	_ = writeFileAtomic(filepath.Join(deployDir, "deploy.log"), []byte{}, 0o600)

	if err := ensureTmux(); err != nil {
		return err
	}
	if err := launchTmux(deployTmuxName, 50000, nil, selfExePath(), "deploy-run"); err != nil {
		return err
	}
	fmt.Println("__DEPLOY_LAUNCHED__")
	return nil
}

func cmdDeployRun() error {
	deployDir := filepath.Join(stateBase, "deploy")
	manifestPath := filepath.Join(deployDir, "manifest.json")
	statusPath := filepath.Join(deployDir, "status.json")
	logPath := filepath.Join(deployDir, "deploy.log")

	var m DeployManifest
	if err := loadJSON(manifestPath, &m); err != nil {
		return fmt.Errorf("读取部署清单失败: %w", err)
	}
	jasnaRoot := resolveJasnaRoot(m.JasnaRoot)

	logBoth := func(msg string) {
		line := fmt.Sprintf("[%s] %s", time.Now().Format("2006-01-02 15:04:05"), msg)
		fmt.Println(line)
		appendLog(logPath, line)
	}
	setDeploy := func(stage, step string, progress float64, progressText string, rc int, errMsg string) {
		var cur DeployStatus
		_ = loadJSON(statusPath, &cur)
		now := utcNow()
		cur.Stage = stage
		cur.Step = step
		cur.TmuxSession = deployTmuxName
		cur.TabID = deployTabID
		cur.Progress = progress
		cur.ProgressText = progressText
		cur.ExitCode = rc
		cur.Error = errMsg
		cur.UpdatedAt = now
		if cur.StartedAt == "" {
			cur.StartedAt = now
		}
		if stage == "succeeded" || stage == "failed" {
			cur.FinishedAt = now
		} else {
			cur.FinishedAt = ""
		}
		_ = saveJSONAtomic(statusPath, cur)
	}

	fail := func(step string, err error) error {
		logBoth("错误：" + err.Error())
		setDeploy("failed", step, 0, "", 1, err.Error())
		return err
	}

	setDeploy("deploying", "安装/检查 Jasna 与 NVIDIA NVENC", 0, "", 0, "")
	skipped, resolvedTag, skipReason, err := installOrCheckJasna(&m, jasnaRoot, logBoth, logPath)
	if err != nil {
		return fail("部署失败", err)
	}

	setDeploy("deploying", "检查 Google Drive 上传工具 (rclone)", 0, "", 0, "")
	if !hasCmd("rclone") {
		logBoth("正在安装 rclone...")
		if err := runStreamedCmd(logPath, "", nil, "bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y rclone"); err != nil {
			return fail("安装 rclone 失败", err)
		}
	} else {
		logBoth("rclone 已就绪。")
	}

	if m.UploadMode == "rclone" && strings.TrimSpace(m.RcloneConfig) != "" {
		setDeploy("deploying", "校验 Google Drive (rclone)", 0, "", 0, "")
		if rcPath, err := syncRcloneConfig(jasnaRoot, m.RcloneConfig); err == nil && rcPath != "" {
			remote := strings.SplitN(m.DriveDest, ":", 2)[0] + ":"
			if reRcloneRemote.MatchString(remote) {
				cmd := exec.Command("rclone", "lsd", remote)
				cmd.Env = append(os.Environ(), "RCLONE_CONFIG="+rcPath)
				if out, err := cmd.CombinedOutput(); err == nil {
					logBoth("Google Drive (rclone) 连接校验通过。")
				} else {
					logBoth("提示：rclone 连接校验未通过（可稍后在控制台重试）：" + strings.TrimSpace(string(out)))
				}
			}
		}
	}

	preserveOrSeedEnvProbeCache(jasnaRoot, resolvedTag)
	if skipped && resolvedTag != "" && (m.Update || m.Version != "") {
		step := fmt.Sprintf("已是最新版本 (%s)，无需更新", resolvedTag)
		if m.Version != "" {
			step = fmt.Sprintf("已安装目标版本 (%s)，无需重复安装", resolvedTag)
		}
		setDeploy("succeeded", step, 100, skipReason, 0, "")
		logBoth("[colab-web] " + step)
		return nil
	}
	setDeploy("succeeded", "部署完成", 100, "", 0, "")
	logBoth("[colab-web] Jasna LTX 部署全部就绪！")
	return nil
}

func installOrCheckJasna(m *DeployManifest, jasnaRoot string, logBoth func(string), logPath string) (skipped bool, resolvedTag string, skipReason string, err error) {
	if !isRootUser() {
		return false, "", "", errors.New("请使用 root 用户执行 install（官方云端安装要求）。")
	}
	if runtime.GOARCH != "amd64" {
		return false, "", "", errors.New("需要 Linux x86_64 系统。")
	}
	if !hasCmd("nvidia-smi") {
		return false, "", "", errors.New("缺少命令 nvidia-smi，请确认 GPU 运行时已启用。")
	}
	smiOut, err := exec.Command("nvidia-smi", "--query-gpu=index,name,driver_version,memory.total", "--format=csv").CombinedOutput()
	if err != nil {
		return false, "", "", fmt.Errorf("调用 nvidia-smi 失败: %v (%s)", err, strings.TrimSpace(string(smiOut)))
	}
	for _, ln := range strings.Split(strings.TrimSpace(string(smiOut)), "\n") {
		if strings.TrimSpace(ln) != "" {
			logBoth(ln)
		}
	}
	drvOut, err := exec.Command("nvidia-smi", "--query-gpu=driver_version", "--format=csv,noheader").Output()
	if err != nil {
		return false, "", "", fmt.Errorf("读取 NVIDIA 驱动版本失败: %w", err)
	}
	firstLine := strings.TrimSpace(strings.Split(string(drvOut), "\n")[0])
	majorStr, _, _ := strings.Cut(firstLine, ".")
	drvMajor, convErr := strconv.Atoi(strings.TrimSpace(majorStr))
	if convErr != nil || drvMajor < 580 {
		return false, "", "", errors.New("需要 NVIDIA 580 或以上版本驱动。")
	}

	cfgOnline := filepath.Join(jasnaRoot, "config-online")
	releasesDir := filepath.Join(jasnaRoot, "releases")
	downloadsDir := filepath.Join(jasnaRoot, "downloads")
	for _, d := range []string{jasnaRoot, cfgOnline, releasesDir, downloadsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return false, "", "", err
		}
	}

	lockFile, err := os.OpenFile(filepath.Join(jasnaRoot, "install.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, "", "", err
	}
	defer lockFile.Close()
	if err := flockFile(lockFile, true, true); err != nil {
		return false, "", "", errors.New("已有安装任务正在运行。")
	}

	if err := ensureColabNvidiaLibs(logBoth); err != nil {
		return false, "", "", err
	}

	if !m.Update && m.Version == "" {
		if installedTag, rawOut, ok := detectInstalledJasnaVersion(jasnaRoot); ok {
			if rawOut != "" {
				logBoth(rawOut)
			}
			if err := testNVENC(jasnaRoot, "hevc", "0"); err != nil {
				return false, "", "", err
			}
			logBoth("现有安装检查通过。")
			return true, installedTag, "现有安装检查通过。", nil
		}
	}

	endpoint, err := jasnaReleaseEndpoint(m.Version)
	if err != nil {
		return false, "", "", err
	}

	var preFetchedTag string
	var preFetchedAssets []releaseAsset
	if isExecFile(filepath.Join(jasnaRoot, "current", "jasna")) {
		logBoth("正在检查当前已安装的 Jasna 版本...")
		if installedTag, _, ok := detectInstalledJasnaVersion(jasnaRoot); ok && installedTag != "" {
			logBoth("当前已安装 Jasna 版本：" + installedTag)
			logBoth("正在检查 GitHub 发行版本...")
			t, a, fetchErr := fetchJasnaReleaseAssets(endpoint)
			if fetchErr != nil {
				return false, "", "", fetchErr
			}
			logBoth("GitHub 目标发行版本：" + t)
			if skip, reason := shouldSkipJasnaInstall(installedTag, t, m.Version); skip {
				if err := testNVENC(jasnaRoot, "hevc", "0"); err != nil {
					return false, "", "", err
				}
				logBoth(reason)
				return true, installedTag, reason, nil
			}
			logBoth(fmt.Sprintf("检测到版本变更：%s -> %s，准备下载更新...", installedTag, t))
			preFetchedTag = t
			preFetchedAssets = a
		} else {
			logBoth("未获取到有效的已安装版本信息，将重新拉取并安装指定版本...")
		}
	}

	freeBytes, err := diskFreeBytes(jasnaRoot)
	if err == nil && freeBytes > 0 && freeBytes < 80*1024*1024*1024 {
		return false, "", "", errors.New("可用空间不足 80 GiB，请选择更大的本地磁盘。")
	}

	logBoth("正在安装系统运行依赖与下载工具...")
	if err := runStreamedCmd(logPath, "", nil, "bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y curl jq wget zstd tar libgl1 libglib2.0-0 ffmpeg util-linux ca-certificates rclone"); err != nil {
		return false, "", "", fmt.Errorf("安装系统依赖失败: %w", err)
	}

	tag := preFetchedTag
	assets := preFetchedAssets
	if tag == "" || len(assets) == 0 {
		tag, assets, err = fetchJasnaReleaseAssets(endpoint)
		if err != nil {
			return false, "", "", err
		}
	}
	dlDir := filepath.Join(downloadsDir, tag)
	if err := os.MkdirAll(dlDir, 0o700); err != nil {
		return false, "", "", err
	}

	parts := make([]string, 0, len(assets))
	for _, a := range assets {
		logBoth("正在下载 " + a.Name)
		if err := runStreamedCmd(logPath, "", nil, "wget", "-c", "-P", dlDir, a.URL); err != nil {
			return false, "", "", fmt.Errorf("下载 %s 失败: %w", a.Name, err)
		}
		parts = append(parts, filepath.Join(dlDir, a.Name))
	}

	stageDir, err := os.MkdirTemp(releasesDir, ".extract.")
	if err != nil {
		return false, "", "", err
	}
	defer os.RemoveAll(stageDir)

	extractArgs := append([]string{"-c", `stage="$1"; shift; cat "$@" | zstd -dc | tar -xpf - --same-owner -C "$stage"`, "_", stageDir}, parts...)
	if err := runStreamedCmd(logPath, "", nil, "sh", extractArgs...); err != nil {
		return false, "", "", fmt.Errorf("解压发行包失败: %w", err)
	}

	var foundBin string
	_ = filepath.WalkDir(stageDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || foundBin != "" {
			return nil
		}
		rel, _ := filepath.Rel(stageDir, p)
		depth := len(strings.Split(rel, string(os.PathSeparator)))
		if d.IsDir() && depth > 3 {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "jasna" && isExecFile(p) {
			foundBin = p
		}
		return nil
	})
	if foundBin == "" {
		return false, "", "", fmt.Errorf("在 %s 中未找到可执行程序", stageDir)
	}

	targetDir := filepath.Join(releasesDir, fmt.Sprintf("%s-%d-%d", tag, time.Now().Unix(), os.Getpid()))
	if err := os.Rename(filepath.Dir(foundBin), targetDir); err != nil {
		return false, "", "", fmt.Errorf("移动安装目录失败: %w", err)
	}

	verCmd := exec.Command(filepath.Join(targetDir, "jasna"), "--version")
	verCmd.Dir = targetDir
	if out, err := verCmd.CombinedOutput(); err != nil {
		return false, "", "", fmt.Errorf("验证 jasna --version 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	} else {
		logBoth(strings.TrimSpace(string(out)))
	}

	nvCmd := exec.Command(filepath.Join(targetDir, "tools", "ffmpeg"), "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=1:size=1280x720", "-c:v", "hevc_nvenc", "-f", "null", "-")
	nvCmd.Dir = targetDir
	if out, err := nvCmd.CombinedOutput(); err != nil {
		return false, "", "", fmt.Errorf("NVENC 测试失败，当前环境无法进行 HEVC 硬件编码: %s", strings.TrimSpace(string(out)))
	}

	curLink := filepath.Join(jasnaRoot, "current")
	tmpLink := fmt.Sprintf("%s.tmp.%d", curLink, os.Getpid())
	_ = os.Remove(tmpLink)
	if err := os.Symlink(targetDir, tmpLink); err != nil {
		return false, "", "", fmt.Errorf("创建版本软链失败: %w", err)
	}
	if err := os.Rename(tmpLink, curLink); err != nil {
		_ = os.Remove(tmpLink)
		return false, "", "", fmt.Errorf("切换版本软链失败: %w", err)
	}
	for _, p := range parts {
		_ = os.Remove(p)
	}
	logBoth(fmt.Sprintf("已安装 %s。安装成功不代表 LTX 运行时兼容。", tag))
	return false, tag, "", nil
}

type releaseAsset struct {
	Name string
	URL  string
	Part int
}

func fetchJasnaReleaseAssets(endpoint string) (string, []releaseAsset, error) {
	return fetchJasnaReleaseAssetsWithOptions(endpoint, 30*time.Second, 3)
}

func fetchJasnaReleaseAssetsWithOptions(endpoint string, timeout time.Duration, retries int) (string, []releaseAsset, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if retries <= 0 {
		retries = 1
	}
	client := &http.Client{Timeout: timeout}
	var lastErr error
	var body []byte
	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		req, _ := http.NewRequest(http.MethodGet, endpoint, nil)
		req.Header.Set("User-Agent", "colab-worker/1.0")
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && readErr == nil {
			body = raw
			lastErr = nil
			break
		}
		lastErr = fmt.Errorf("GitHub API 状态 %d", resp.StatusCode)
	}
	if lastErr != nil {
		return "", nil, fmt.Errorf("获取官方发行元数据失败: %w", lastErr)
	}

	var meta struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		return "", nil, fmt.Errorf("解析发行元数据失败: %w", err)
	}
	if !reVersionTag.MatchString(meta.TagName) {
		return "", nil, errors.New("发行版本标签格式异常。")
	}
	var out []releaseAsset
	for _, a := range meta.Assets {
		m := reAssetPart.FindStringSubmatch(a.Name)
		if len(m) != 2 {
			continue
		}
		pNum, _ := strconv.Atoi(m[1])
		out = append(out, releaseAsset{Name: a.Name, URL: a.URL, Part: pNum})
	}
	if len(out) == 0 {
		return "", nil, errors.New("未找到官方 NVIDIA 发行包分卷。")
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Part != out[j].Part {
			return out[i].Part < out[j].Part
		}
		return out[i].Name < out[j].Name
	})
	return meta.TagName, out, nil
}

func runStreamedCmd(logPath, dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if env != nil {
		cmd.Env = env
	}
	var lf *os.File
	if logPath != "" {
		var err error
		lf, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			defer lf.Close()
		}
	}
	var w io.Writer = os.Stdout
	if lf != nil {
		w = io.MultiWriter(os.Stdout, lf)
	}
	cmd.Stdout = w
	cmd.Stderr = w
	return cmd.Run()
}

var (
	activateLockTimeout = 15 * time.Second
	activateExecTimeout = 90 * time.Second
	activateRunJasnaFn  = runJasnaBinary
	activateCheckExecFn = isExecFile
)

func cmdActivate() error {
	var req struct {
		JasnaRoot   string `json:"jasna_root"`
		LicenseCode string `json:"license_code"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析激活参数失败: %w", err)
	}
	jasnaRoot := resolveJasnaRoot(req.JasnaRoot)
	code := strings.TrimSpace(req.LicenseCode)
	if code == "" {
		return errors.New("激活码不能为空。")
	}
	curBin := filepath.Join(jasnaRoot, "current", "jasna")
	if !activateCheckExecFn(curBin) {
		return fmt.Errorf("尚未检测到 Jasna 运行时 (%s)，请先点击「一键部署 Jasna LTX」完成安装", curBin)
	}
	if err := ensureColabNvidiaLibs(nil); err != nil {
		return err
	}

	_ = os.MkdirAll(filepath.Join(jasnaRoot, "config-online"), 0o700)
	lockFile, err := os.OpenFile(filepath.Join(jasnaRoot, "activate.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lockFile.Close()
	if err := flockWait(lockFile, true, activateLockTimeout); err != nil {
		return errors.New("已有另一项在线激活正在进行，请稍后重试。")
	}

	ctx, cancel := context.WithTimeout(context.Background(), activateExecTimeout)
	defer cancel()
	out, actErr := activateRunJasnaFn(ctx, jasnaRoot, "", true, "--online", "--license-code", code)
	_ = os.Remove(envProbeCachePath())
	trimmed := strings.TrimSpace(out)
	if actErr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if trimmed != "" {
				return fmt.Errorf("Jasna 在线激活超时（超过 %d 秒未完成）：\n%s", int(activateExecTimeout/time.Second), trimmed)
			}
			return fmt.Errorf("Jasna 在线激活超时（超过 %d 秒未完成），请检查远端网络连接后重试", int(activateExecTimeout/time.Second))
		}
		if trimmed != "" {
			fmt.Println(trimmed)
			return errors.New(trimmed)
		}
		return fmt.Errorf("在线激活失败: %w", actErr)
	}
	if trimmed != "" {
		fmt.Println(trimmed)
	}
	return nil
}

func cmdTestUpload() error {
	var req struct {
		JasnaRoot     string `json:"jasna_root"`
		UploadMode    string `json:"upload_mode"`
		DriveDest     string `json:"drive_dest"`
		DriveMountDir string `json:"drive_mount_dir"`
		RcloneConfig  string `json:"rclone_config"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析上传测试参数失败: %w", err)
	}

	respond := func(ok bool, msg string) error {
		b, _ := json.Marshal(map[string]any{"ok": ok, "message": msg})
		fmt.Println(string(b))
		return nil
	}

	uploadMode := strings.ToLower(strings.TrimSpace(req.UploadMode))
	if uploadMode == "" {
		uploadMode = "rclone"
	}

	if uploadMode == "drive_mount" {
		targetDir := strings.TrimSpace(req.DriveMountDir)
		if targetDir == "" {
			targetDir = "/content/drive/MyDrive/Jasna/output"
		}
		if !isMountPoint("/content/drive") && !dirExists("/content/drive/MyDrive") {
			return respond(false, "尚未挂载 /content/drive。请点击「凭证与配置」→ 选择「/content/drive 挂载盘」→ 点击「一键挂载 Drive 到当前设备」直接为当前虚拟机挂载，或切换为 rclone 无头上传模式。")
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return respond(false, "创建 Drive 挂载目录失败: "+err.Error())
		}
		return respond(true, "Google Drive 本地挂载目录可用: "+targetDir)
	}

	if !hasCmd("rclone") {
		return respond(false, "缺少 rclone，请先点击「一键部署 Jasna LTX」安装")
	}
	jasnaRoot := resolveJasnaRoot(req.JasnaRoot)
	rcPath, err := syncRcloneConfig(jasnaRoot, req.RcloneConfig)
	if err != nil {
		return respond(false, "写入 rclone.conf 失败: "+err.Error())
	}
	if rcPath == "" {
		rcPath = findRcloneConfigPath(jasnaRoot)
	}
	if rcPath == "" {
		return respond(false, "尚未配置 rclone.conf。请点击「凭证与配置」粘贴或导入 rclone.conf（支持本机 rclone authorize \"drive\" 或远端终端 rclone config），保存并测试同步后即可自动上传。")
	}
	driveDest := strings.TrimSpace(req.DriveDest)
	if driveDest == "" {
		driveDest = "gdrive:Jasna/output"
	}
	remote := strings.SplitN(driveDest, ":", 2)[0] + ":"
	if !reRcloneRemote.MatchString(remote) {
		return respond(false, "远程名应形如 gdrive:")
	}

	cmd := exec.Command("rclone", "lsd", remote)
	if rcPath != "" {
		cmd.Env = append(os.Environ(), "RCLONE_CONFIG="+rcPath)
	}
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = "rclone 连接测试失败: " + runErr.Error()
		}
		if strings.Contains(msg, "didn't find section in config file") {
			msg += "\n提示：请检查「Drive 目标目录」冒号前的远程名（如 gdrive:）是否与 rclone.conf 中的 [section] 名称一致。"
		}
		return respond(false, msg)
	}
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		msg = "Google Drive 连接正常。"
	} else {
		msg = msg + "\nGoogle Drive 连接正常。"
	}
	return respond(true, msg)
}
