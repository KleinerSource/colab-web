package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	WorkDir        string `json:"work_dir,omitempty"`
	Version        string `json:"version,omitempty"`
	Update         bool   `json:"update,omitempty"`
	UploadMode     string `json:"upload_mode,omitempty"`
	DriveDest      string `json:"drive_dest,omitempty"`
	RcloneConfig   string `json:"rclone_config,omitempty"`
	DriveChunkSize string `json:"drive_chunk_size,omitempty"`
	DriveTransfers int    `json:"drive_transfers,omitempty"`
	HTTPProxy      string `json:"http_proxy,omitempty"`
	HTTPSProxy     string `json:"https_proxy,omitempty"`
	NoProxy        string `json:"no_proxy,omitempty"`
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

func expandHomeTilde(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if s == "~" {
				return home
			}
			return filepath.Join(home, strings.TrimPrefix(s, "~/"))
		}
	}
	return s
}

func resolveJasnaRoot(raw string) string {
	r := expandHomeTilde(raw)
	if r == "" {
		if isRootUser() {
			r = "/root/jasna-pipeline"
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			r = filepath.Join(home, "jasna-pipeline")
		} else {
			r = "/tmp/jasna-pipeline"
		}
	}
	if abs, err := filepath.Abs(r); err == nil {
		return abs
	}
	return filepath.Clean(r)
}

func resolveDefaultWorkDir(raw string) string {
	r := expandHomeTilde(raw)
	if r != "" {
		if abs, err := filepath.Abs(r); err == nil {
			return abs
		}
		return filepath.Clean(r)
	}
	if detectIsColabEnv() || dirExists("/content") {
		if checkDirWritable("/content") {
			return "/content"
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "jasna-workspace")
	}
	return "/tmp/jasna-workspace"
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
		case "PYTHONPATH", "PYTHONHOME", "LD_PRELOAD", "XDG_CONFIG_HOME", "JASNA_LICENSE_CODE", "CUDA_VISIBLE_DEVICES":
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
	gpuIdx := strings.TrimSpace(gpu)
	if gpuIdx == "" || strings.EqualFold(gpuIdx, "auto") {
		gpuIdx = "0"
	}
	curDir := filepath.Join(jasnaRoot, "current")
	ffmpegBin := filepath.Join(curDir, "tools", "ffmpeg")
	cmd := exec.Command(ffmpegBin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=1:size=1280x720", "-c:v", codec+"_nvenc", "-gpu", "0", "-f", "null", "-")
	cmd.Dir = curDir
	baseEnv := os.Environ()
	env := make([]string, 0, len(baseEnv)+1)
	for _, entry := range baseEnv {
		if strings.HasPrefix(entry, "CUDA_VISIBLE_DEVICES=") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "CUDA_VISIBLE_DEVICES="+gpuIdx)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("NVENC 编码测试失败 (GPU %s): %v (%s)", gpuIdx, err, strings.TrimSpace(string(out)))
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
			targetTag, _, err := fetchJasnaReleaseAssetsWithProxy(endpoint, 10*time.Second, 2, m.HTTPProxy, m.HTTPSProxy)
			if err != nil {
				return fmt.Errorf("检查 GitHub 发行版本失败: %w", err)
			}
			if skip, reason := shouldSkipJasnaInstall(installedTag, targetTag, m.Version); skip {
				needOneShotRclone := strings.TrimSpace(m.RcloneConfig) != ""
				rcloneOK := resolveRcloneBin(m.JasnaRoot) != ""
				if rcloneOK && testNVENC(m.JasnaRoot, "hevc", "0") == nil {
					if needOneShotRclone {
						if _, err := syncRcloneConfig(m.JasnaRoot, m.RcloneConfig); err != nil {
							return fmt.Errorf("写入 rclone.conf 失败: %w", err)
						}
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

	needOneShotRclone := strings.TrimSpace(m.RcloneConfig) != ""
	setDeploy("deploying", "检查并安装远程上传组件 (rclone)", 0, "", 0, "")
	rcloneBin, installedRcloneNow, rcErr := ensureRcloneInstalled(jasnaRoot, logPath, m.HTTPProxy, m.HTTPSProxy, m.NoProxy, logBoth)
	if rcErr != nil {
		if m.UploadMode == "rclone" || needOneShotRclone {
			return fail("安装 rclone 失败", rcErr)
		}
		logBoth("提示：自动安装 rclone 失败（当前未启用 rclone 上传模式，已继续完成 Jasna 部署；可稍后检查网络或代理后重试）：" + rcErr.Error())
	} else {
		if installedRcloneNow {
			logBoth("rclone 组件安装完成：" + rcloneBin)
		} else {
			logBoth("rclone 已就绪：" + rcloneBin)
		}
		if needOneShotRclone {
			setDeploy("deploying", "写入一次性 rclone.conf 凭证", 0, "", 0, "")
			rcPath, err := syncRcloneConfig(jasnaRoot, m.RcloneConfig)
			if err != nil {
				return fail("写入 rclone.conf 失败", err)
			}
			if rcPath != "" {
				logBoth("已下发一次性 rclone.conf 到当前节点：" + rcPath)
				remote := strings.SplitN(m.DriveDest, ":", 2)[0] + ":"
				if reRcloneRemote.MatchString(remote) {
					cmd := exec.Command(rcloneBin, "lsd", remote)
					cmd.Env = append(buildProxyEnv(m.HTTPProxy, m.HTTPSProxy, m.NoProxy), "RCLONE_CONFIG="+rcPath)
					if out, err := cmd.CombinedOutput(); err == nil {
						logBoth("Google Drive (rclone) 连接校验通过。")
					} else {
						logBoth("提示：rclone 连接校验未通过（可稍后在控制台重试）：" + strings.TrimSpace(string(out)))
					}
				}
			}
		}
	}

	preserveOrSeedEnvProbeCache(jasnaRoot, resolvedTag)
	if skipped && resolvedTag != "" && (m.Update || m.Version != "") {
		step := fmt.Sprintf("已是最新版本 (%s)，无需更新", resolvedTag)
		if installedRcloneNow {
			step = fmt.Sprintf("Jasna 已是最新版本 (%s)，已补充安装 rclone 组件", resolvedTag)
		}
		if m.Version != "" {
			step = fmt.Sprintf("已安装目标版本 (%s)，无需重复安装", resolvedTag)
			if installedRcloneNow {
				step = fmt.Sprintf("已安装目标版本 (%s)，已补充安装 rclone 组件", resolvedTag)
			}
		}
		setDeploy("succeeded", step, 100, skipReason, 0, "")
		logBoth("[jasna-studio] " + step)
		return nil
	}
	setDeploy("succeeded", "部署完成", 100, "", 0, "")
	logBoth("[jasna-studio] Jasna LTX 部署全部就绪！")
	return nil
}

func buildProxyEnv(httpProxy, httpsProxy, noProxy string) []string {
	env := append([]string{}, os.Environ()...)
	if hp := strings.TrimSpace(httpProxy); hp != "" {
		env = append(env, "HTTP_PROXY="+hp, "http_proxy="+hp)
	}
	if hsp := strings.TrimSpace(httpsProxy); hsp != "" {
		env = append(env, "HTTPS_PROXY="+hsp, "https_proxy="+hsp)
	}
	if np := strings.TrimSpace(noProxy); np != "" {
		env = append(env, "NO_PROXY="+np, "no_proxy="+np)
	}
	return env
}

func installMissingSystemPackages(logPath string, pkgs []string) error {
	if len(pkgs) == 0 {
		return nil
	}
	pm := detectPackageManager()
	if pm == "none" {
		return fmt.Errorf("未检测到受支持的包管理器，请手动安装以下依赖: %s", strings.Join(pkgs, " "))
	}
	if !isRootUser() {
		if !hasCmd("sudo") || exec.Command("sudo", "-n", "true").Run() != nil {
			cmdHint := buildPkgInstallCommand(pm, pkgs, true)
			return fmt.Errorf("缺少系统依赖 (%s)，且当前非 root 用户无免密 sudo 权限。请在服务器终端手动执行：\n%s", strings.Join(pkgs, ", "), cmdHint)
		}
	}
	var cmdStr string
	joined := strings.Join(pkgs, " ")
	if isRootUser() {
		switch pm {
		case "apt-get":
			cmdStr = fmt.Sprintf("DEBIAN_FRONTEND=noninteractive apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y %s ca-certificates", joined)
		case "dnf":
			cmdStr = fmt.Sprintf("dnf install -y %s ca-certificates", joined)
		case "yum":
			cmdStr = fmt.Sprintf("yum install -y %s ca-certificates", joined)
		case "pacman":
			cmdStr = fmt.Sprintf("pacman -Sy --noconfirm %s ca-certificates", joined)
		}
	} else {
		switch pm {
		case "apt-get":
			cmdStr = fmt.Sprintf("sudo -n apt-get update && sudo -n DEBIAN_FRONTEND=noninteractive apt-get install -y %s ca-certificates", joined)
		case "dnf":
			cmdStr = fmt.Sprintf("sudo -n dnf install -y %s ca-certificates", joined)
		case "yum":
			cmdStr = fmt.Sprintf("sudo -n yum install -y %s ca-certificates", joined)
		case "pacman":
			cmdStr = fmt.Sprintf("sudo -n pacman -Sy --noconfirm %s ca-certificates", joined)
		}
	}
	return runStreamedCmd(logPath, "", nil, "bash", "-lc", cmdStr)
}

func installOrCheckJasna(m *DeployManifest, jasnaRoot string, logBoth func(string), logPath string) (skipped bool, resolvedTag string, skipReason string, err error) {
	if runtime.GOARCH != "amd64" {
		return false, "", "", errors.New("需要 Linux x86_64 (amd64) 系统。")
	}
	isColab := detectIsColabEnv()
	var osInfo osReleaseInfo
	if raw, osErr := os.ReadFile("/etc/os-release"); osErr == nil {
		osInfo = parseOSRelease(string(raw))
	}

	if !hasCmd("nvidia-smi") {
		_, doc := buildDriverRemediation(osInfo.ID, osInfo.VersionID, osInfo.IDLike, isColab)
		return false, "", "", errors.New("缺少命令 nvidia-smi，请确认 NVIDIA 驱动与 GPU 运行时已启用。" + doc)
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
	drvMajor := parseDriverMajor(firstLine)
	if drvMajor < 580 {
		cmdHint, doc := buildDriverRemediation(osInfo.ID, osInfo.VersionID, osInfo.IDLike, isColab)
		msg := fmt.Sprintf("当前 NVIDIA 驱动版本 (%s) 低于 580。%s", firstLine, doc)
		if cmdHint != "" {
			msg += "\n建议执行：\n" + cmdHint
		}
		return false, "", "", errors.New(msg)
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
			t, a, fetchErr := fetchJasnaReleaseAssetsWithProxy(endpoint, 30*time.Second, 3, m.HTTPProxy, m.HTTPSProxy)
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

	pm := detectPackageManager()
	missingNames, installPkgs := detectMissingPackages(pm, false)
	if len(installPkgs) == 0 {
		logBoth("系统运行依赖检查通过（无需额外安装软件包）。")
	} else {
		logBoth("检测到缺失系统依赖：" + strings.Join(missingNames, ", ") + "，准备自动安装...")
		if err := installMissingSystemPackages(logPath, installPkgs); err != nil {
			return false, "", "", err
		}
	}

	tag := preFetchedTag
	assets := preFetchedAssets
	if tag == "" || len(assets) == 0 {
		tag, assets, err = fetchJasnaReleaseAssetsWithProxy(endpoint, 30*time.Second, 3, m.HTTPProxy, m.HTTPSProxy)
		if err != nil {
			return false, "", "", err
		}
	}
	dlDir := filepath.Join(downloadsDir, tag)
	if err := os.MkdirAll(dlDir, 0o700); err != nil {
		return false, "", "", err
	}

	dlEnv := buildProxyEnv(m.HTTPProxy, m.HTTPSProxy, m.NoProxy)
	parts := make([]string, 0, len(assets))
	for _, a := range assets {
		logBoth("正在下载 " + a.Name)
		if err := runStreamedCmd(logPath, "", dlEnv, "wget", "-c", "-P", dlDir, a.URL); err != nil {
			return false, "", "", fmt.Errorf("下载 %s 失败: %w", a.Name, err)
		}
		parts = append(parts, filepath.Join(dlDir, a.Name))
	}

	stageDir, err := os.MkdirTemp(releasesDir, ".extract.")
	if err != nil {
		return false, "", "", err
	}
	defer os.RemoveAll(stageDir)

	ownerFlag := "--same-owner"
	if !isRootUser() {
		ownerFlag = "--no-same-owner"
	}
	extractScript := fmt.Sprintf(`stage="$1"; shift; cat "$@" | zstd -dc | tar -xpf - %s -C "$stage"`, ownerFlag)
	extractArgs := append([]string{"-c", extractScript, "_", stageDir}, parts...)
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

func fetchJasnaReleaseAssetsWithOptions(endpoint string, timeout time.Duration, retries int) (string, []releaseAsset, error) {
	return fetchJasnaReleaseAssetsWithProxy(endpoint, timeout, retries, "", "")
}

func fetchJasnaReleaseAssetsWithProxy(endpoint string, timeout time.Duration, retries int, httpProxy, httpsProxy string) (string, []releaseAsset, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if retries <= 0 {
		retries = 1
	}
	proxyStr := strings.TrimSpace(httpsProxy)
	if proxyStr == "" {
		proxyStr = strings.TrimSpace(httpProxy)
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if proxyStr != "" {
		if u, uErr := url.Parse(proxyStr); uErr == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	client := &http.Client{Transport: tr, Timeout: timeout}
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
		LocalCopyDir  string `json:"local_copy_dir"`
		DriveDest     string `json:"drive_dest"`
		DriveMountDir string `json:"drive_mount_dir"`
		RcloneConfig  string `json:"rclone_config"`
		HTTPProxy     string `json:"http_proxy"`
		HTTPSProxy    string `json:"https_proxy"`
		NoProxy       string `json:"no_proxy"`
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

	if uploadMode == "none" {
		return respond(true, "当前输出模式为“仅保留本地输出目录”，无需配置远程上传。")
	}

	if uploadMode == "local_dir" {
		targetDir := expandHomeTilde(req.LocalCopyDir)
		if targetDir == "" {
			return respond(false, "请先填写本地/NAS 归档拷贝目录路径")
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return respond(false, "创建目标目录失败: "+err.Error())
		}
		if !checkDirWritable(targetDir) {
			return respond(false, "目标目录无写入权限: "+targetDir)
		}
		return respond(true, "本地/NAS 输出拷贝目录可用: "+targetDir)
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

	jasnaRoot := resolveJasnaRoot(req.JasnaRoot)
	rcloneBin, installedNow, rcErr := ensureRcloneInstalled(jasnaRoot, "", req.HTTPProxy, req.HTTPSProxy, req.NoProxy, nil)
	if rcErr != nil {
		return respond(false, rcErr.Error())
	}
	rcPath, err := syncRcloneConfig(jasnaRoot, req.RcloneConfig)
	if err != nil {
		return respond(false, "写入 rclone.conf 失败: "+err.Error())
	}
	if rcPath == "" {
		rcPath = findRcloneConfigPath(jasnaRoot)
	}
	if rcPath == "" {
		prefix := ""
		if installedNow {
			prefix = "已自动下载并部署 rclone。\n"
		}
		return respond(false, prefix+"尚未配置 rclone.conf。请点击「凭证与配置」添加云盘或导入 rclone.conf（支持 Google Drive、OneDrive、S3/R2/OSS、WebDAV/AList、SFTP、B2、PikPak 等），保存并测试连接后即可使用。")
	}
	driveDest := strings.TrimSpace(req.DriveDest)
	if driveDest == "" {
		defaultRemote := "gdrive"
		if remotes := parseRcloneRemotesFromFile(rcPath); len(remotes) > 0 {
			defaultRemote = remotes[0]
		}
		driveDest = defaultRemote + ":Jasna/output"
	}
	remote := strings.SplitN(driveDest, ":", 2)[0] + ":"
	if !reRcloneRemote.MatchString(remote) {
		return respond(false, "远程名应形如 gdrive: 或 onedrive:")
	}

	remoteType, provider := lookupRcloneRemoteType(rcPath, remote)
	providerLabel := rcloneProviderDisplayLabel(remoteType, provider)
	env := append(buildProxyEnv(req.HTTPProxy, req.HTTPSProxy, req.NoProxy), "RCLONE_CONFIG="+rcPath)

	cmd := exec.Command(rcloneBin, "lsd", remote)
	cmd.Env = env
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		// Some bucket-scoped S3/WebDAV configs fail on bare `remote:` lsd; try listing first bucket/subpath.
		sub := strings.Trim(strings.TrimPrefix(driveDest, remote), "/ ")
		if sub != "" {
			firstSeg := strings.SplitN(sub, "/", 2)[0]
			fallbackTarget := remote + firstSeg
			fbCmd := exec.Command(rcloneBin, "lsf", "--max-depth", "1", fallbackTarget)
			fbCmd.Env = env
			if fbOut, fbErr := fbCmd.CombinedOutput(); fbErr == nil {
				out = fbOut
				runErr = nil
			}
		}
	}
	if runErr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = "rclone 连接测试失败: " + runErr.Error()
		}
		lowerMsg := strings.ToLower(msg)
		if strings.Contains(msg, "didn't find section in config file") {
			msg += "\n提示：请检查「rclone 目标目录」冒号前的远程名是否与 rclone.conf 中的 [section] 名称一致。"
		}
		if strings.Contains(lowerMsg, "invalid_grant") ||
			strings.Contains(lowerMsg, "token expired") ||
			strings.Contains(lowerMsg, "couldn't fetch token") {
			msg += fmt.Sprintf("\n提示：远端 %s 的 OAuth 授权令牌已过期或被撤销（invalid_grant），请在本地重新执行 rclone authorize 获取新 token 并更新 rclone.conf，或在节点终端运行 rclone config reconnect %s 重新授权。", remote, remote)
		}
		if installedNow {
			msg += "\n（提示：已自动完成 rclone 下载与部署，请检查 rclone.conf 凭证或远程目录配置）"
		}
		return respond(false, msg)
	}
	msg := strings.TrimSpace(string(out))
	okLine := fmt.Sprintf("%s (%s) 连接正常。", providerLabel, remote)
	if msg == "" {
		msg = okLine
	} else {
		msg = msg + "\n" + okLine
	}
	if installedNow {
		msg = "已自动下载并部署 rclone。\n" + msg
	}
	return respond(true, msg)
}
