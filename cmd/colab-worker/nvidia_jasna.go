package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	reStdLibcuda        = regexp.MustCompile(`libcuda\.so\.1 .*=> (/usr/lib64/nvidia/|/usr/lib/x86_64-linux-gnu/|/usr/lib64/|/usr/local/nvidia/lib64/)`)
	reVersionTag        = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	reAssetPart         = regexp.MustCompile(`^jasna-linux-nvidia-[a-zA-Z0-9._-]+\.tar\.zst\.part([0-9]+)$`)
	reRcloneRemote      = regexp.MustCompile(`^[A-Za-z0-9_-]+:$`)
	reColabDeviceFn              = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	reJasnaKeyID                 = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	jasnaReleaseAPIBase          = "https://api.github.com/repos/Kruk2/jasna/releases"
	jasnaOnlineConfigDirOverride string
)

func isValidJasnaKeyID(id string) bool {
	return reJasnaKeyID.MatchString(strings.TrimSpace(id))
}

func sanitizeKeySlotLockPrefix(keyID string) string {
	kid := strings.TrimSpace(keyID)
	if kid == "" || kid == "legacy" || !isValidJasnaKeyID(kid) {
		return "key-legacy"
	}
	return "key-" + kid
}

type DeployStageStep struct {
	Key       string  `json:"key"`
	Label     string  `json:"label"`
	Status    string  `json:"status"` // pending | active | done | skipped | failed
	Progress  float64 `json:"progress"`
	Detail    string  `json:"detail,omitempty"`
	Error     string  `json:"error,omitempty"`
	Retryable bool    `json:"retryable,omitempty"`
	UpdatedAt string  `json:"updated_at,omitempty"`
}

type DeployManifest struct {
	JasnaRoot            string `json:"jasna_root"`
	WorkDir              string `json:"work_dir,omitempty"`
	DownloadDir          string `json:"download_dir,omitempty"`
	OutputDir            string `json:"output_dir,omitempty"`
	LocalCopyDir         string `json:"local_copy_dir,omitempty"`
	DriveMountDir        string `json:"drive_mount_dir,omitempty"`
	Version              string `json:"version,omitempty"`
	Update          bool   `json:"update,omitempty"`
	Stage           string `json:"stage,omitempty"` // "" | all | resume | runtime | rclone | weights
	Model           string `json:"model,omitempty"`
	LTXFast         bool   `json:"ltx_fast,omitempty"`
	LTXVAEEncoder   string `json:"ltx_vae_encoder,omitempty"`
	LTXVAEDecoder        string `json:"ltx_vae_decoder,omitempty"`
	DownloadWeights      *bool  `json:"download_weights,omitempty"`
	WeightDownloadMethod string `json:"weight_download_method,omitempty"`
	UploadMode           string `json:"upload_mode,omitempty"`
	DriveDest       string `json:"drive_dest,omitempty"`
	RcloneConfig    string `json:"rclone_config,omitempty"`
	DriveChunkSize  string `json:"drive_chunk_size,omitempty"`
	DriveTransfers  int    `json:"drive_transfers,omitempty"`
	HTTPProxy       string `json:"http_proxy,omitempty"`
	HTTPSProxy      string `json:"https_proxy,omitempty"`
	NoProxy         string `json:"no_proxy,omitempty"`
}

type DeployStatus struct {
	Stage        string            `json:"stage"`
	Step         string            `json:"step,omitempty"`
	CurrentStage string            `json:"current_stage,omitempty"`
	FailedStage  string            `json:"failed_stage,omitempty"`
	Stages       []DeployStageStep `json:"stages,omitempty"`
	TmuxSession  string            `json:"tmux_session"`
	TabID        string            `json:"tab_id"`
	TmuxAlive    bool              `json:"tmux_alive"`
	Progress     float64           `json:"progress,omitempty"`
	ProgressText string            `json:"progress_text,omitempty"`
	Error        string            `json:"error,omitempty"`
	StartedAt    string            `json:"started_at,omitempty"`
	UpdatedAt    string            `json:"updated_at,omitempty"`
	FinishedAt   string            `json:"finished_at,omitempty"`
	ExitCode     int               `json:"exit_code"`
}

func expandHomeTilde(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	if s == "~" || strings.HasPrefix(s, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			if u, uErr := user.Current(); uErr == nil && strings.TrimSpace(u.HomeDir) != "" {
				home = u.HomeDir
			} else if isRootUser() {
				home = "/root"
			}
		}
		if strings.TrimSpace(home) != "" {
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

func canonicalJasnaOnlineConfigDir() string {
	if raw := strings.TrimSpace(jasnaOnlineConfigDirOverride); raw != "" {
		return expandHomeTilde(raw)
	}
	if raw := strings.TrimSpace(os.Getenv("JASNA_ONLINE_CONFIG_DIR")); raw != "" {
		return expandHomeTilde(raw)
	}
	home, err := os.UserHomeDir()
	if (err != nil || strings.TrimSpace(home) == "") && isRootUser() {
		home = "/root"
	}
	if strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".jasna-studio", "config-online")
}

func dirHasRegularFiles(dir string) bool {
	if !dirExists(dir) {
		return false
	}
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func copyDirContents(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		if info, err := d.Info(); err == nil {
			_ = os.Chtimes(target, info.ModTime(), info.ModTime())
		}
		return nil
	})
}

func resolveJasnaOnlineConfigDir(jasnaRoot string) string {
	canonical := canonicalJasnaOnlineConfigDir()
	var legacy string
	if strings.TrimSpace(jasnaRoot) != "" {
		legacy = filepath.Join(jasnaRoot, "config-online")
	}
	if canonical == "" {
		return legacy
	}
	if !dirHasRegularFiles(canonical) {
		cleanCanonical := filepath.Clean(canonical)
		seen := make(map[string]struct{}, 2)
		var candidates []string
		for _, cand := range []string{legacy, filepath.Join(resolveJasnaRoot(""), "config-online")} {
			cand = strings.TrimSpace(cand)
			if cand == "" {
				continue
			}
			cleanCand := filepath.Clean(cand)
			if cleanCand == cleanCanonical {
				continue
			}
			if _, ok := seen[cleanCand]; ok {
				continue
			}
			seen[cleanCand] = struct{}{}
			candidates = append(candidates, cand)
		}
		for _, cand := range candidates {
			if dirHasRegularFiles(cand) {
				_ = os.MkdirAll(canonical, 0o700)
				if err := copyDirContents(cand, canonical); err == nil && dirHasRegularFiles(canonical) {
					return canonical
				}
			}
		}
		if strings.TrimSpace(jasnaOnlineConfigDirOverride) == "" && strings.TrimSpace(os.Getenv("JASNA_ONLINE_CONFIG_DIR")) == "" {
			if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
				xdgDefaultJasna := filepath.Join(home, ".config", "jasna")
				if dirHasRegularFiles(xdgDefaultJasna) {
					targetJasna := filepath.Join(canonical, "jasna")
					if err := copyDirContents(xdgDefaultJasna, targetJasna); err == nil {
						_ = os.Chmod(canonical, 0o700)
					}
				}
			}
		}
	}
	return canonical
}

func canonicalJasnaKeysBaseDir() string {
	canonical := canonicalJasnaOnlineConfigDir()
	if canonical == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(canonical), "keys")
}

func resolveJasnaKeyConfigDir(jasnaRoot, keyID string) string {
	kid := strings.TrimSpace(keyID)
	if kid == "" || kid == "legacy" {
		return resolveJasnaOnlineConfigDir(jasnaRoot)
	}
	if !isValidJasnaKeyID(kid) {
		return ""
	}
	if base := canonicalJasnaKeysBaseDir(); base != "" {
		return filepath.Join(base, kid)
	}
	if strings.TrimSpace(jasnaRoot) != "" {
		return filepath.Join(jasnaRoot, "keys", kid)
	}
	return ""
}

func listLocalJasnaKeyIDs(jasnaRoot string) []string {
	var dirs []string
	if base := canonicalJasnaKeysBaseDir(); base != "" {
		dirs = append(dirs, base)
	} else if strings.TrimSpace(jasnaRoot) != "" {
		dirs = append(dirs, filepath.Join(jasnaRoot, "keys"))
	}
	seen := make(map[string]struct{})
	var ids []string
	for _, base := range dirs {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			kid := ent.Name()
			if !isValidJasnaKeyID(kid) {
				continue
			}
			if _, ok := seen[kid]; ok {
				continue
			}
			if dirHasRegularFiles(filepath.Join(base, kid)) {
				seen[kid] = struct{}{}
				ids = append(ids, kid)
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func ensureJasnaCLIWrapper(jasnaRoot string) {
	if strings.TrimSpace(jasnaRoot) == "" {
		return
	}
	binDir := filepath.Join(jasnaRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return
	}
	targetBin := filepath.Join(jasnaRoot, "current", "jasna")
	quotedTarget := "'" + strings.ReplaceAll(targetBin, "'", "'\\''") + "'"
	script := fmt.Sprintf(`#!/usr/bin/env sh
set -e
export XDG_CONFIG_HOME="${JASNA_ONLINE_CONFIG_DIR:-$HOME/.jasna-studio/config-online}"
mkdir -p "$XDG_CONFIG_HOME" 2>/dev/null || true
chmod 700 "$XDG_CONFIG_HOME" 2>/dev/null || true
exec %s "$@"
`, quotedTarget)
	wrapperPath := filepath.Join(binDir, "jasna")
	_ = os.WriteFile(wrapperPath, []byte(script), 0o755)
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
		return filepath.Join(home, "jasna-work")
	}
	return "/tmp/jasna-work"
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
	return buildJasnaEnvWithKey(jasnaRoot, "", licenseCode, clearLicense)
}

func buildJasnaEnvWithKey(jasnaRoot, keyID, licenseCode string, clearLicense bool) []string {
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
	cfgDir := resolveJasnaKeyConfigDir(jasnaRoot, keyID)
	if cfgDir == "" {
		cfgDir = resolveJasnaOnlineConfigDir(jasnaRoot)
	}
	env = append(env, "XDG_CONFIG_HOME="+cfgDir)
	if !clearLicense && licenseCode != "" {
		env = append(env, "JASNA_LICENSE_CODE="+licenseCode)
	}
	return env
}

func runJasnaBinary(ctx context.Context, jasnaRoot, licenseCode string, clearLicense bool, args ...string) (string, error) {
	return runJasnaBinaryWithKey(ctx, jasnaRoot, "", licenseCode, clearLicense, args...)
}

func runJasnaBinaryWithKey(ctx context.Context, jasnaRoot, keyID, licenseCode string, clearLicense bool, args ...string) (string, error) {
	curDir := filepath.Join(jasnaRoot, "current")
	binPath := filepath.Join(curDir, "jasna")
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = curDir
	cmd.Env = buildJasnaEnvWithKey(jasnaRoot, keyID, licenseCode, clearLicense)
	configureProcessGroupKill(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func runJasnaBinarySplit(ctx context.Context, jasnaRoot, licenseCode string, clearLicense bool, args ...string) (stdout, stderr string, err error) {
	return runJasnaBinarySplitWithKey(ctx, jasnaRoot, "", licenseCode, clearLicense, args...)
}

func runJasnaBinarySplitWithKey(ctx context.Context, jasnaRoot, keyID, licenseCode string, clearLicense bool, args ...string) (stdout, stderr string, err error) {
	curDir := filepath.Join(jasnaRoot, "current")
	binPath := filepath.Join(curDir, "jasna")
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = curDir
	cmd.Env = buildJasnaEnvWithKey(jasnaRoot, keyID, licenseCode, clearLicense)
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

func isJasnaActivationPositive(stdout, stderr string, err error) bool {
	combined := strings.ToLower(stdout + "\n" + stderr)
	for _, neg := range []string{
		"not activated",
		"unactivated",
		"no license",
		"invalid license",
		"license expired",
		"activation required",
		"未激活",
	} {
		if strings.Contains(combined, neg) {
			return false
		}
	}
	for _, pos := range []string{
		"jasna activated",
		"it checks your license online",
		"devices in use:",
		"activated successfully",
	} {
		if strings.Contains(combined, pos) {
			return true
		}
	}
	return err == nil
}

func checkActivationStatusForKey(jasnaRoot, keyID string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	stdout, stderr, err := runJasnaBinarySplitWithKey(ctx, jasnaRoot, keyID, "", true, "--activation-status")
	return isJasnaActivationPositive(stdout, stderr, err)
}

func probeAllActivations(jasnaRoot string) (legacyActivated bool, keyIDs []string, anyActivated bool) {
	managedIDs := listLocalJasnaKeyIDs(jasnaRoot)
	legacyDir := resolveJasnaOnlineConfigDir(jasnaRoot)
	checkLegacy := len(managedIDs) == 0 || dirHasRegularFiles(legacyDir)

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	if checkLegacy {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if checkActivationStatusForKey(jasnaRoot, "") {
				mu.Lock()
				legacyActivated = true
				mu.Unlock()
			}
		}()
	}
	for _, kid := range managedIDs {
		kid := kid
		wg.Add(1)
		go func() {
			defer wg.Done()
			if checkActivationStatusForKey(jasnaRoot, kid) {
				mu.Lock()
				keyIDs = append(keyIDs, kid)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Strings(keyIDs)
	anyActivated = legacyActivated || len(keyIDs) > 0
	return legacyActivated, keyIDs, anyActivated
}

func checkActivationStatus(jasnaRoot string) bool {
	_, _, anyAct := probeAllActivations(jasnaRoot)
	return anyAct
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

	legacyActivated := false
	var activatedKeyIDs []string
	activated := false
	if oldCache.Activated && cfgFP != "" && extractConfigFPFromEnvFP(oldCache.FP) == cfgFP {
		activated = true
		legacyActivated = oldCache.LegacyActivated
		activatedKeyIDs = append([]string(nil), oldCache.ActivatedKeyIDs...)
		if !legacyActivated && len(activatedKeyIDs) == 0 {
			legacyActivated = true
		}
	} else {
		legacyActivated, activatedKeyIDs, activated = probeAllActivations(jasnaRoot)
	}

	ver := strings.TrimPrefix(normalizeJasnaVersionTag(resolvedTag), "v")
	if ver == "" {
		ver = extractVersionFromCurrentLink(jasnaRoot)
	}
	if ver != "" {
		seedEnvProbeCacheFull(jasnaRoot, ver, activated, legacyActivated, activatedKeyIDs)
		return
	}
	_ = os.Remove(envProbeCachePath())
}

func normalizeDeployStageMode(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "all":
		return "all", nil
	case "resume", "runtime", "rclone", "weights":
		return s, nil
	default:
		return "", fmt.Errorf("不支持的部署阶段参数 %q（仅支持 all, resume, runtime, rclone, weights）", raw)
	}
}

func deployStageLabel(key string) string {
	switch key {
	case "runtime":
		return "Jasna 运行时"
	case "rclone":
		return "远程上传组件 (rclone)"
	case "weights":
		return "LTX 模型权重"
	default:
		return key
	}
}

func shouldDownloadDeployWeights(m *DeployManifest) (bool, string) {
	if m != nil && m.DownloadWeights != nil && !*m.DownloadWeights {
		return false, "已关闭部署阶段权重预下载"
	}
	model := ""
	if m != nil {
		model = strings.TrimSpace(m.Model)
	}
	if model == "" {
		model = "ltx-undistilled"
	}
	if !strings.HasPrefix(strings.ToLower(model), "ltx") {
		return false, fmt.Sprintf("当前默认模型为 %s，无需下载 LTX 权重", model)
	}
	return true, model
}

func cloneDeployStages(src []DeployStageStep) []DeployStageStep {
	if len(src) == 0 {
		return nil
	}
	out := make([]DeployStageStep, len(src))
	copy(out, src)
	return out
}

func findDeployStageIndex(stages []DeployStageStep, key string) int {
	for i := range stages {
		if stages[i].Key == key {
			return i
		}
	}
	return -1
}

var deployCheckExecFn = isExecFile
var deployStartupGrace = 5 * time.Second

func markDeployStatusInterrupted(d *DeployStatus, stepLabel, errMsg string, now time.Time) {
	if d == nil {
		return
	}
	nowStr := now.UTC().Format(time.RFC3339)
	interruptedKey := strings.TrimSpace(d.CurrentStage)
	if interruptedKey == "" {
		for _, st := range d.Stages {
			if st.Status == "active" {
				interruptedKey = st.Key
				break
			}
		}
	}
	if interruptedKey == "" {
		interruptedKey = strings.TrimSpace(d.FailedStage)
	}
	if interruptedKey == "" {
		for _, st := range d.Stages {
			if st.Status != "done" && st.Status != "skipped" {
				interruptedKey = st.Key
				break
			}
		}
	}
	for i := range d.Stages {
		st := &d.Stages[i]
		if st.Status == "active" || (interruptedKey != "" && st.Key == interruptedKey && st.Status != "done" && st.Status != "skipped") {
			st.Status = "failed"
			st.Retryable = true
			st.Error = errMsg
			st.UpdatedAt = nowStr
		}
	}
	d.Stage = "failed"
	d.TmuxAlive = false
	d.FailedStage = interruptedKey
	d.CurrentStage = ""
	d.Step = stepLabel
	d.Error = errMsg
	d.ExitCode = 1
	d.FinishedAt = nowStr
	d.UpdatedAt = nowStr
}

func parseDeployTimestamp(d *DeployStatus) (time.Time, bool) {
	if d == nil {
		return time.Time{}, false
	}
	for _, raw := range []string{d.UpdatedAt, d.StartedAt} {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if ts, err := time.Parse(time.RFC3339, s); err == nil {
			return ts, true
		}
		if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

func reconcileDeployStatus(statusPath, logPath, jasnaRoot string, deployRunning, installLockHeld bool, now time.Time) (*DeployStatus, bool) {
	var d DeployStatus
	if loadJSON(statusPath, &d) != nil {
		return nil, false
	}
	d.TmuxAlive = deployRunning
	if d.Stage != "deploying" || deployRunning || installLockHeld {
		return &d, false
	}

	// Double-check live state to avoid transient snapshot race.
	liveDeploy := isDeployRunning()
	liveLock := strings.TrimSpace(jasnaRoot) != "" && isInstallLockHeld(jasnaRoot)
	if liveDeploy || liveLock {
		d.TmuxAlive = liveDeploy
		return &d, false
	}

	var fresh DeployStatus
	if loadJSON(statusPath, &fresh) == nil && fresh.Stage != "" && fresh.Stage != "deploying" {
		fresh.TmuxAlive = false
		return &fresh, false
	}

	if ts, ok := parseDeployTimestamp(&d); ok && now.Sub(ts) < deployStartupGrace {
		return &d, false
	}

	if tmuxAlive(deployTmuxName) {
		_ = exec.Command("tmux", "kill-session", "-t", "="+deployTmuxName).Run()
	}

	markDeployStatusInterrupted(
		&d,
		"部署意外中断",
		"设备重启或后台部署进程意外退出，部署已中断（可从失败阶段继续或重新部署）",
		now,
	)
	_ = saveJSONAtomic(statusPath, d)
	if logPath != "" {
		appendLog(logPath, fmt.Sprintf("[%s] [jasna-studio] 检测到后台部署进程已退出或设备重启，已自动将部署状态标记为失败以便恢复。", now.Local().Format("2006-01-02 15:04:05")))
	}
	return &d, true
}

func cancelDeployState(jasnaRoot string, maxConc int) (DeployStatus, error) {
	if tmuxAlive(deployTmuxName) {
		var pids []int
		if out, err := exec.Command("tmux", "list-panes", "-t", "="+deployTmuxName, "-F", "#{pane_pid}").Output(); err == nil {
			for _, row := range strings.Split(string(out), "\n") {
				if p, err := strconv.Atoi(strings.TrimSpace(row)); err == nil && p > 0 {
					pids = append(pids, p)
				}
			}
		}
		_ = exec.Command("tmux", "send-keys", "-t", "="+deployTmuxName, "C-c").Run()
		for i := 0; i < 12 && tmuxAlive(deployTmuxName); i++ {
			time.Sleep(250 * time.Millisecond)
		}
		if tmuxAlive(deployTmuxName) {
			for _, pid := range pids {
				_ = killProcessGroup(pid, syscall.SIGTERM)
			}
			for i := 0; i < 8 && tmuxAlive(deployTmuxName); i++ {
				time.Sleep(250 * time.Millisecond)
			}
		}
		if tmuxAlive(deployTmuxName) {
			_ = exec.Command("tmux", "kill-session", "-t", "="+deployTmuxName).Run()
			for _, pid := range pids {
				_ = killProcessGroup(pid, syscall.SIGKILL)
			}
		}
	}

	deployDir := filepath.Join(stateBase, "deploy")
	statusPath := filepath.Join(deployDir, "status.json")
	logPath := filepath.Join(deployDir, "deploy.log")
	var st DeployStatus
	if loadJSON(statusPath, &st) != nil {
		st = DeployStatus{
			TmuxSession: deployTmuxName,
			TabID:       deployTabID,
		}
	}
	if st.TmuxSession == "" {
		st.TmuxSession = deployTmuxName
	}
	if st.TabID == "" {
		st.TabID = deployTabID
	}

	now := time.Now().UTC()
	markDeployStatusInterrupted(
		&st,
		"部署已手动终止",
		"用户手动终止部署（可从中断阶段继续或重新部署）",
		now,
	)
	if err := saveJSONAtomic(statusPath, st); err != nil {
		return st, err
	}
	appendLog(logPath, fmt.Sprintf("[%s] [jasna-studio] 用户手动终止部署，已停止后台进程并保留已完成阶段。", now.Local().Format("2006-01-02 15:04:05")))

	resolvedRoot := resolveJasnaRoot(jasnaRoot)
	if strings.TrimSpace(jasnaRoot) != "" && isExecFile(filepath.Join(resolvedRoot, "current", "jasna")) {
		_ = withQueueLock(func() error {
			_, _ = dispatchNextWaitingLocked("", clampMaxConc(maxConc), resolvedRoot)
			return nil
		})
	}
	return st, nil
}

func cmdDeployCancel(args []string) error {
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
	st, err := cancelDeployState(jasnaRoot, clampMaxConc(maxConc))
	if err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	fmt.Println(deployCancelSentinel + string(b))
	return nil
}

func buildInitialDeployStages(m *DeployManifest, jasnaRoot string, prev *DeployStatus) []DeployStageStep {
	stageMode := "all"
	if m != nil {
		if norm, err := normalizeDeployStageMode(m.Stage); err == nil {
			stageMode = norm
		}
	}
	wantW, weightModelOrReason := shouldDownloadDeployWeights(m)
	now := utcNow()

	jasnaInstalled := strings.TrimSpace(jasnaRoot) != "" && deployCheckExecFn(filepath.Join(jasnaRoot, "current", "jasna"))
	rcloneInstalled := strings.TrimSpace(jasnaRoot) != "" && resolveRcloneBin(jasnaRoot) != ""
	needSyncRclone := m != nil && strings.TrimSpace(m.RcloneConfig) != ""

	var weightsInfo LTXWeightInspectResult
	if wantW && strings.TrimSpace(jasnaRoot) != "" {
		ver := ""
		if m != nil {
			ver = strings.TrimSpace(m.Version)
		}
		if ver == "" {
			ver = extractVersionFromCurrentLink(jasnaRoot)
		}
		weightsInfo = inspectLTXWeights(jasnaRoot, ver, weightModelOrReason, m.LTXFast, m.LTXVAEEncoder, m.LTXVAEDecoder)
	}

	keys := []string{"runtime", "rclone", "weights"}
	prevMap := make(map[string]DeployStageStep, 3)
	if prev != nil {
		for _, st := range prev.Stages {
			prevMap[st.Key] = st
		}
	}

	diskDoneFor := func(key string) (bool, string) {
		switch key {
		case "runtime":
			if jasnaInstalled {
				return true, "Jasna 运行时已安装"
			}
		case "rclone":
			if rcloneInstalled && !needSyncRclone {
				return true, "rclone 组件已就绪"
			}
		case "weights":
			if !wantW {
				return true, weightModelOrReason
			}
			if weightsInfo.Ready {
				return true, fmt.Sprintf("已就绪 %d 个权重文件", len(weightsInfo.PresentFiles))
			}
		}
		return false, ""
	}

	stages := make([]DeployStageStep, 0, len(keys))
	switch stageMode {
	case "all":
		for _, k := range keys {
			step := DeployStageStep{
				Key:       k,
				Label:     deployStageLabel(k),
				Status:    "pending",
				UpdatedAt: now,
			}
			if k == "weights" && !wantW {
				step.Status = "skipped"
				step.Progress = 100
				step.Detail = weightModelOrReason
			}
			stages = append(stages, step)
		}
	case "resume":
		foundPending := false
		hasPrevStages := prev != nil && len(prev.Stages) > 0
		for _, k := range keys {
			step := DeployStageStep{
				Key:       k,
				Label:     deployStageLabel(k),
				Status:    "pending",
				UpdatedAt: now,
			}
			if k == "weights" && !wantW {
				step.Status = "skipped"
				step.Progress = 100
				step.Detail = weightModelOrReason
				stages = append(stages, step)
				continue
			}
			diskOK, diskDetail := diskDoneFor(k)
			if !foundPending {
				if hasPrevStages {
					if p, ok := prevMap[k]; ok && p.Status == "done" && diskOK {
						step = p
						step.Progress = 100
						if step.Detail == "" {
							step.Detail = diskDetail
						}
						stages = append(stages, step)
						continue
					}
				} else if diskOK {
					step.Status = "done"
					step.Progress = 100
					step.Detail = diskDetail
					stages = append(stages, step)
					continue
				}
				foundPending = true
			}
			stages = append(stages, step)
		}
	default:
		// Single-stage retry: runtime | rclone | weights
		for _, k := range keys {
			if k == stageMode {
				stages = append(stages, DeployStageStep{
					Key:       k,
					Label:     deployStageLabel(k),
					Status:    "pending",
					UpdatedAt: now,
				})
				continue
			}
			if p, ok := prevMap[k]; ok && (p.Status == "done" || p.Status == "skipped" || p.Status == "failed") {
				if k == "weights" && !wantW && p.Status != "done" {
					p.Status = "skipped"
					p.Progress = 100
					p.Detail = weightModelOrReason
					p.Error = ""
				}
				stages = append(stages, p)
				continue
			}
			step := DeployStageStep{
				Key:       k,
				Label:     deployStageLabel(k),
				Status:    "pending",
				UpdatedAt: now,
			}
			if k == "weights" && !wantW {
				step.Status = "skipped"
				step.Progress = 100
				step.Detail = weightModelOrReason
			} else if diskOK, diskDetail := diskDoneFor(k); diskOK {
				step.Status = "done"
				step.Progress = 100
				step.Detail = diskDetail
			}
			stages = append(stages, step)
		}
	}
	return stages
}

func willDeployRunRuntime(stageMode string, stages []DeployStageStep) bool {
	if stageMode == "all" || stageMode == "runtime" {
		return true
	}
	if stageMode == "resume" {
		if idx := findDeployStageIndex(stages, "runtime"); idx >= 0 {
			return stages[idx].Status != "done" && stages[idx].Status != "skipped"
		}
		return true
	}
	return false
}

func initialDeployStepLabel(stageMode string) string {
	switch stageMode {
	case "weights":
		return "准备预下载 LTX 模型权重"
	case "rclone":
		return "准备配置远程上传组件 (rclone)"
	case "runtime":
		return "准备安装/检查 Jasna 运行时"
	case "resume":
		return "从失败阶段继续部署"
	default:
		return "准备部署环境"
	}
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
	stageMode, err := normalizeDeployStageMode(m.Stage)
	if err != nil {
		return err
	}
	m.Stage = stageMode

	if isDeployRunning() {
		fmt.Println("__ALREADY_RUNNING__")
		return nil
	}

	deployDir := filepath.Join(stateBase, "deploy")
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		return err
	}

	var prevSt DeployStatus
	var prevPtr *DeployStatus
	if loadJSON(filepath.Join(deployDir, "status.json"), &prevSt) == nil {
		prevPtr = &prevSt
	}
	initialStages := buildInitialDeployStages(&m, m.JasnaRoot, prevPtr)

	if willDeployRunRuntime(stageMode, initialStages) {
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
	}

	// Clear any ghost idle shell left on cw_jasna_deploy from older builds before launching a fresh deploy.
	if tmuxAlive(deployTmuxName) {
		_ = exec.Command("tmux", "kill-session", "-t", "="+deployTmuxName).Run()
	}

	if stageMode == "all" && (m.Update || m.Version != "") && isExecFile(filepath.Join(m.JasnaRoot, "current", "jasna")) {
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
				wantW, weightModelOrReason := shouldDownloadDeployWeights(&m)
				weightsOK := !wantW
				var weightsInspect LTXWeightInspectResult
				if wantW {
					weightsInspect = inspectLTXWeights(m.JasnaRoot, installedTag, weightModelOrReason, m.LTXFast, m.LTXVAEEncoder, m.LTXVAEDecoder)
					weightsOK = weightsInspect.Ready
				}
				if rcloneOK && weightsOK && testNVENC(m.JasnaRoot, "hevc", "0") == nil {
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
					if wantW {
						nowLog(fmt.Sprintf("LTX 模型权重已就绪 (%s, %d 个文件)。", weightModelOrReason, len(weightsInspect.PresentFiles)))
					}

					step := fmt.Sprintf("已是最新版本 (%s)，无需更新", installedTag)
					if m.Version != "" {
						step = fmt.Sprintf("已安装目标版本 (%s)，无需重复安装", installedTag)
					}
					now := utcNow()
					doneStages := []DeployStageStep{
						{Key: "runtime", Label: deployStageLabel("runtime"), Status: "done", Progress: 100, Detail: reason, UpdatedAt: now},
						{Key: "rclone", Label: deployStageLabel("rclone"), Status: "done", Progress: 100, Detail: "rclone 已就绪", UpdatedAt: now},
					}
					if wantW {
						doneStages = append(doneStages, DeployStageStep{
							Key: "weights", Label: deployStageLabel("weights"), Status: "done", Progress: 100,
							Detail:    fmt.Sprintf("已就绪 %d 个权重文件 (%s)", len(weightsInspect.PresentFiles), weightModelOrReason),
							UpdatedAt: now,
						})
					} else {
						doneStages = append(doneStages, DeployStageStep{
							Key: "weights", Label: deployStageLabel("weights"), Status: "skipped", Progress: 100,
							Detail: weightModelOrReason, UpdatedAt: now,
						})
					}
					upToDateSt := DeployStatus{
						Stage:        "succeeded",
						Step:         step,
						Stages:       doneStages,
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
	now := utcNow()
	firstStage := ""
	for _, st := range initialStages {
		if st.Status != "done" && st.Status != "skipped" {
			firstStage = st.Key
			break
		}
	}
	initSt := DeployStatus{
		Stage:        "deploying",
		Step:         initialDeployStepLabel(stageMode),
		CurrentStage: firstStage,
		Stages:       initialStages,
		TmuxSession:  deployTmuxName,
		TabID:        deployTabID,
		StartedAt:    now,
		UpdatedAt:    now,
	}
	if err := saveJSONAtomic(filepath.Join(deployDir, "status.json"), initSt); err != nil {
		return err
	}
	_ = writeFileAtomic(filepath.Join(deployDir, "deploy.log"), []byte{}, 0o600)

	if err := ensureTmux(); err != nil {
		markDeployStatusInterrupted(&initSt, "启动部署失败", err.Error(), time.Now().UTC())
		_ = saveJSONAtomic(filepath.Join(deployDir, "status.json"), initSt)
		return err
	}
	if err := launchTmux(deployTmuxName, 50000, nil, selfExePath(), "deploy-run"); err != nil {
		markDeployStatusInterrupted(&initSt, "启动部署失败", err.Error(), time.Now().UTC())
		_ = saveJSONAtomic(filepath.Join(deployDir, "status.json"), initSt)
		return err
	}
	fmt.Println("__DEPLOY_LAUNCHED__")
	return nil
}

type deployStageHooks struct {
	runRuntime   func() (skipped bool, resolvedTag, skipReason string, err error)
	afterRuntime func(resolvedTag string)
	runRclone    func() (detail string, err error)
	runWeights   func(resolvedTag string, onProgress func(float64, string)) (skipped bool, detail string, err error)
}

func selectDeployStagesToRun(stageMode string, stages []DeployStageStep) []string {
	switch stageMode {
	case "runtime", "rclone", "weights":
		return []string{stageMode}
	case "resume":
		var out []string
		for _, st := range stages {
			if st.Status != "done" && st.Status != "skipped" {
				out = append(out, st.Key)
			}
		}
		return out
	default:
		return []string{"runtime", "rclone", "weights"}
	}
}

func executeDeployPipeline(
	ctx context.Context,
	m *DeployManifest,
	jasnaRoot string,
	initialStages []DeployStageStep,
	hooks deployStageHooks,
	logBoth func(string),
	saveStatus func(DeployStatus),
) error {
	stageMode, err := normalizeDeployStageMode(m.Stage)
	if err != nil {
		return err
	}
	stages := cloneDeployStages(initialStages)
	if len(stages) == 0 {
		stages = buildInitialDeployStages(m, jasnaRoot, nil)
	}
	toRun := selectDeployStagesToRun(stageMode, stages)

	var skippedLabels []string
	runSet := make(map[string]bool, len(toRun))
	for _, k := range toRun {
		runSet[k] = true
	}
	for _, st := range stages {
		if !runSet[st.Key] && (st.Status == "done" || st.Status == "skipped") {
			skippedLabels = append(skippedLabels, st.Label)
		}
	}
	if len(skippedLabels) > 0 && logBoth != nil {
		logBoth("[jasna-studio] 保留已完成/跳过阶段：" + strings.Join(skippedLabels, "、"))
	}

	resolvedTag := strings.TrimSpace(m.Version)
	runtimeSkipped := false
	runtimeSkipReason := ""
	lastRanLabel := ""

	startedAt := utcNow()
	emitStatus := func(stage, step, currentStage, failedStage string, progress float64, progressText string, rc int, errMsg string) {
		if saveStatus == nil {
			return
		}
		now := utcNow()
		st := DeployStatus{
			Stage:        stage,
			Step:         step,
			CurrentStage: currentStage,
			FailedStage:  failedStage,
			Stages:       cloneDeployStages(stages),
			TmuxSession:  deployTmuxName,
			TabID:        deployTabID,
			Progress:     progress,
			ProgressText: progressText,
			Error:        errMsg,
			StartedAt:    startedAt,
			UpdatedAt:    now,
			ExitCode:     rc,
		}
		if stage == "succeeded" || stage == "failed" {
			st.FinishedAt = now
		}
		saveStatus(st)
	}

	if len(toRun) == 0 {
		emitStatus("succeeded", "部署完成", "", "", 100, "", 0, "")
		if logBoth != nil {
			logBoth("[jasna-studio] 所有部署阶段均已完成。")
		}
		return nil
	}

	for _, key := range toRun {
		idx := findDeployStageIndex(stages, key)
		if idx < 0 {
			stages = append(stages, DeployStageStep{Key: key, Label: deployStageLabel(key)})
			idx = len(stages) - 1
		}
		if (ctx != nil && ctx.Err() != nil) || cancelRequested.Load() {
			errMsg := "部署已取消"
			stages[idx].Status = "failed"
			stages[idx].Error = errMsg
			stages[idx].Retryable = true
			stages[idx].UpdatedAt = utcNow()
			if logBoth != nil {
				logBoth("[jasna-studio] " + errMsg)
			}
			emitStatus("failed", errMsg, "", key, stages[idx].Progress, stages[idx].Detail, 1, errMsg)
			return errors.New(errMsg)
		}
		label := stages[idx].Label
		lastRanLabel = label

		if logBoth != nil {
			logBoth(fmt.Sprintf("=== [COLAB_STAGE:deploy_%s] ===", key))
		}
		stages[idx].Status = "active"
		stages[idx].Progress = 0
		stages[idx].Error = ""
		stages[idx].Detail = ""
		stages[idx].Retryable = false
		stages[idx].UpdatedAt = utcNow()
		emitStatus("deploying", label, key, "", 0, "", 0, "")

		var stageErr error
		switch key {
		case "runtime":
			if hooks.runRuntime != nil {
				sk, tag, reason, rErr := hooks.runRuntime()
				stageErr = rErr
				if rErr == nil {
					runtimeSkipped = sk
					runtimeSkipReason = reason
					if strings.TrimSpace(tag) != "" {
						resolvedTag = strings.TrimSpace(tag)
					}
					if hooks.afterRuntime != nil {
						hooks.afterRuntime(resolvedTag)
					}
					detail := "Jasna 运行时已就绪"
					if sk && reason != "" {
						detail = reason
					} else if resolvedTag != "" {
						detail = "已安装 " + resolvedTag
					}
					stages[idx].Status = "done"
					stages[idx].Progress = 100
					stages[idx].Detail = detail
					stages[idx].UpdatedAt = utcNow()
				}
			} else {
				stages[idx].Status = "done"
				stages[idx].Progress = 100
				stages[idx].UpdatedAt = utcNow()
			}

		case "rclone":
			if hooks.runRclone != nil {
				detail, rErr := hooks.runRclone()
				stageErr = rErr
				if rErr == nil {
					stages[idx].Status = "done"
					stages[idx].Progress = 100
					stages[idx].Detail = detail
					stages[idx].UpdatedAt = utcNow()
				}
			} else {
				stages[idx].Status = "done"
				stages[idx].Progress = 100
				stages[idx].UpdatedAt = utcNow()
			}

		case "weights":
			if hooks.runWeights != nil {
				sk, detail, wErr := hooks.runWeights(resolvedTag, func(pct float64, detailText string) {
					stages[idx].Status = "active"
					stages[idx].Progress = pct
					stages[idx].Detail = detailText
					stages[idx].UpdatedAt = utcNow()
					emitStatus("deploying", label, "weights", "", pct, detailText, 0, "")
				})
				stageErr = wErr
				if wErr == nil {
					if sk {
						stages[idx].Status = "skipped"
					} else {
						stages[idx].Status = "done"
					}
					stages[idx].Progress = 100
					stages[idx].Detail = detail
					stages[idx].UpdatedAt = utcNow()
				}
			} else {
				stages[idx].Status = "done"
				stages[idx].Progress = 100
				stages[idx].UpdatedAt = utcNow()
			}
		}

		if stageErr != nil {
			errMsg := stageErr.Error()
			stages[idx].Status = "failed"
			stages[idx].Error = errMsg
			stages[idx].Retryable = true
			stages[idx].UpdatedAt = utcNow()
			if logBoth != nil {
				logBoth(fmt.Sprintf("错误（%s）：%s", label, errMsg))
			}
			emitStatus("failed", label+"失败", key, key, stages[idx].Progress, stages[idx].Detail, 1, errMsg)
			return stageErr
		}
	}

	for _, st := range stages {
		if st.Status == "failed" {
			step := fmt.Sprintf("%s已完成，仍有未完成阶段：%s", lastRanLabel, st.Label)
			emitStatus("failed", step, "", st.Key, 0, "", 1, st.Error)
			return fmt.Errorf("%s: %s", step, st.Error)
		}
	}

	finalStep := "部署完成"
	finalText := ""
	switch stageMode {
	case "weights":
		finalStep = "模型权重预下载完成"
		if idx := findDeployStageIndex(stages, "weights"); idx >= 0 {
			finalText = stages[idx].Detail
		}
	case "rclone":
		finalStep = "rclone 组件配置完成"
		if idx := findDeployStageIndex(stages, "rclone"); idx >= 0 {
			finalText = stages[idx].Detail
		}
	default:
		if runtimeSkipped && resolvedTag != "" && (m.Update || m.Version != "") {
			if m.Version != "" {
				finalStep = fmt.Sprintf("已安装目标版本 (%s)，无需重复安装", resolvedTag)
			} else {
				finalStep = fmt.Sprintf("已是最新版本 (%s)，无需更新", resolvedTag)
			}
			finalText = runtimeSkipReason
		}
	}
	emitStatus("succeeded", finalStep, "", "", 100, finalText, 0, "")
	if logBoth != nil {
		logBoth("[jasna-studio] " + finalStep)
	}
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

	var prevSt DeployStatus
	_ = loadJSON(statusPath, &prevSt)
	initialStartedAt := prevSt.StartedAt

	logBoth := func(msg string) {
		line := fmt.Sprintf("[%s] %s", time.Now().Format("2006-01-02 15:04:05"), msg)
		fmt.Println(line)
		appendLog(logPath, line)
	}
	saveStatus := func(st DeployStatus) {
		if initialStartedAt != "" {
			st.StartedAt = initialStartedAt
		}
		_ = saveJSONAtomic(statusPath, st)
	}

	cancelRequested.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		select {
		case <-sigCh:
			cancelRequested.Store(true)
			cancel()
		case <-ctx.Done():
		}
	}()

	var runErr error
	defer func() {
		if r := recover(); r != nil {
			runErr = fmt.Errorf("部署过程发生异常: %v", r)
			logBoth("[jasna-studio] " + runErr.Error())
		}
		var cur DeployStatus
		if loadJSON(statusPath, &cur) == nil && cur.Stage == "deploying" {
			stepLabel := "部署意外中断"
			errMsg := "部署进程意外退出，请检查日志后重试"
			if cancelRequested.Load() || ctx.Err() != nil {
				stepLabel = "部署已手动终止"
				errMsg = "用户手动终止部署（可从中断阶段继续或重新部署）"
			} else if runErr != nil {
				stepLabel = "部署失败"
				errMsg = runErr.Error()
			}
			markDeployStatusInterrupted(&cur, stepLabel, errMsg, time.Now().UTC())
			saveStatus(cur)
		}
	}()

	hooks := deployStageHooks{
		runRuntime: func() (bool, string, string, error) {
			return installOrCheckJasna(ctx, &m, jasnaRoot, logBoth, logPath)
		},
		afterRuntime: func(resolvedTag string) {
			preserveOrSeedEnvProbeCache(jasnaRoot, resolvedTag)
		},
		runRclone: func() (string, error) {
			needOneShotRclone := strings.TrimSpace(m.RcloneConfig) != ""
			rcloneBin, installedRcloneNow, rcErr := ensureRcloneInstalled(jasnaRoot, logPath, m.HTTPProxy, m.HTTPSProxy, m.NoProxy, logBoth)
			if rcErr != nil {
				if m.UploadMode == "rclone" || needOneShotRclone {
					return "", rcErr
				}
				logBoth("提示：自动安装 rclone 失败（当前未启用 rclone 上传模式，已继续完成 Jasna 部署；可稍后检查网络或代理后重试）：" + rcErr.Error())
				return "自动安装失败（当前未启用 rclone 上传，已跳过）", nil
			}
			if installedRcloneNow {
				logBoth("rclone 组件安装完成：" + rcloneBin)
			} else {
				logBoth("rclone 已就绪：" + rcloneBin)
			}
			if needOneShotRclone {
				rcPath, err := syncRcloneConfig(jasnaRoot, m.RcloneConfig)
				if err != nil {
					return "", fmt.Errorf("写入 rclone.conf 失败: %w", err)
				}
				if rcPath != "" {
					logBoth("已下发一次性 rclone.conf 到当前节点：" + rcPath)
					remote := strings.SplitN(m.DriveDest, ":", 2)[0] + ":"
					if reRcloneRemote.MatchString(remote) {
						lsdCtx, lsdCancel := context.WithTimeout(ctx, 20*time.Second)
						cmd := exec.CommandContext(lsdCtx, rcloneBin, "lsd", remote)
						cmd.Env = append(buildProxyEnv(m.HTTPProxy, m.HTTPSProxy, m.NoProxy), "RCLONE_CONFIG="+rcPath)
						configureProcessGroupKill(cmd)
						out, err := cmd.CombinedOutput()
						lsdCancel()
						if err == nil {
							logBoth("Google Drive (rclone) 连接校验通过。")
						} else {
							logBoth("提示：rclone 连接校验未通过（可稍后在控制台重试）：" + strings.TrimSpace(string(out)))
						}
					}
				}
				return "已安装并同步 rclone.conf", nil
			}
			if installedRcloneNow {
				return "已安装 rclone 组件", nil
			}
			return "rclone 已就绪", nil
		},
		runWeights: func(resolvedTag string, onProgress func(float64, string)) (bool, string, error) {
			wantW, modelOrReason := shouldDownloadDeployWeights(&m)
			if !wantW {
				logBoth("[jasna-studio] 跳过权重预下载：" + modelOrReason)
				return true, modelOrReason, nil
			}
			ver := strings.TrimSpace(resolvedTag)
			if ver == "" {
				ver = extractVersionFromCurrentLink(jasnaRoot)
			}
			if ver == "" && isExecFile(filepath.Join(jasnaRoot, "current", "jasna")) {
				if tag, _, ok := detectInstalledJasnaVersion(jasnaRoot); ok && tag != "" {
					ver = tag
				}
			}
			if ver == "" {
				ver = strings.TrimSpace(m.Version)
			}
			logBoth(fmt.Sprintf("[jasna-studio] 准备通过「%s」预下载 LTX 模型权重（模型: %s）",
				weightDownloadMethodLabel(m.WeightDownloadMethod), modelOrReason))
			fileCount, branch, err := ensureLTXModelWeightsOfficial(
				ctx,
				OfficialWeightDownloadOptions{
					JasnaRoot:            jasnaRoot,
					JasnaVersion:         ver,
					Model:                modelOrReason,
					LTXFast:              m.LTXFast,
					LTXVAEEncoder:        m.LTXVAEEncoder,
					LTXVAEDecoder:        m.LTXVAEDecoder,
					WeightDownloadMethod: m.WeightDownloadMethod,
					HTTPProxy:            m.HTTPProxy,
					HTTPSProxy:           m.HTTPSProxy,
					NoProxy:              m.NoProxy,
				},
				logBoth,
				onProgress,
			)
			if err != nil {
				return false, "", err
			}
			return false, fmt.Sprintf("官方权重已就绪 %d 个文件 (%s · 分支 %s)", fileCount, modelOrReason, branch), nil
		},
	}

	runErr = executeDeployPipeline(ctx, &m, jasnaRoot, prevSt.Stages, hooks, logBoth, saveStatus)
	return runErr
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
	return installMissingSystemPackagesContext(context.Background(), logPath, pkgs)
}

func installMissingSystemPackagesContext(ctx context.Context, logPath string, pkgs []string) error {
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
	aptOpts := "-o Acquire::http::Timeout=20 -o Acquire::https::Timeout=20 -o Acquire::Retries=2"
	if isRootUser() {
		switch pm {
		case "apt-get":
			cmdStr = fmt.Sprintf("DEBIAN_FRONTEND=noninteractive apt-get %s update && DEBIAN_FRONTEND=noninteractive apt-get %s install -y %s ca-certificates", aptOpts, aptOpts, joined)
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
			cmdStr = fmt.Sprintf("sudo -n apt-get %s update && sudo -n DEBIAN_FRONTEND=noninteractive apt-get %s install -y %s ca-certificates", aptOpts, aptOpts, joined)
		case "dnf":
			cmdStr = fmt.Sprintf("sudo -n dnf install -y %s ca-certificates", joined)
		case "yum":
			cmdStr = fmt.Sprintf("sudo -n yum install -y %s ca-certificates", joined)
		case "pacman":
			cmdStr = fmt.Sprintf("sudo -n pacman -Sy --noconfirm %s ca-certificates", joined)
		}
	}
	return runStreamedCmdContext(ctx, logPath, "", nil, "bash", "-lc", cmdStr)
}

func installOrCheckJasna(ctx context.Context, m *DeployManifest, jasnaRoot string, logBoth func(string), logPath string) (skipped bool, resolvedTag string, skipReason string, err error) {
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

	cfgOnline := resolveJasnaOnlineConfigDir(jasnaRoot)
	releasesDir := filepath.Join(jasnaRoot, "releases")
	downloadsDir := filepath.Join(jasnaRoot, "downloads")
	for _, d := range []string{jasnaRoot, cfgOnline, releasesDir, downloadsDir} {
		if _, err := ensureDirReady(d, 0o700); err != nil {
			return false, "", "", err
		}
	}
	for _, d := range []string{m.WorkDir, m.DownloadDir, m.OutputDir, m.LocalCopyDir} {
		if strings.TrimSpace(d) != "" {
			_, _ = ensureDirReady(d, 0o755)
		}
	}
	if strings.TrimSpace(m.DriveMountDir) != "" && isGoogleDriveMounted() {
		_, _ = ensureDirReady(m.DriveMountDir, 0o755)
	}
	ensureJasnaCLIWrapper(jasnaRoot)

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
		if err := installMissingSystemPackagesContext(ctx, logPath, installPkgs); err != nil {
			return false, "", "", err
		}
	}

	tag := preFetchedTag
	assets := preFetchedAssets
	if tag == "" || len(assets) == 0 {
		tag, assets, err = fetchJasnaReleaseAssetsWithProxyContext(ctx, endpoint, 30*time.Second, 3, m.HTTPProxy, m.HTTPSProxy)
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
		if ctx != nil && ctx.Err() != nil {
			return false, "", "", errors.New("部署已取消")
		}
		logBoth("正在下载 " + a.Name)
		if err := runStreamedCmdContext(ctx, logPath, "", dlEnv, "wget", "-c", "--connect-timeout=20", "--read-timeout=30", "--tries=3", "--waitretry=3", "-P", dlDir, a.URL); err != nil {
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
	if err := runStreamedCmdContext(ctx, logPath, "", nil, "sh", extractArgs...); err != nil {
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
	linkSharedLTXWeightsIntoRelease(jasnaRoot, targetDir, tag)
	ensureJasnaCLIWrapper(jasnaRoot)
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
	return fetchJasnaReleaseAssetsWithProxyContext(context.Background(), endpoint, timeout, retries, httpProxy, httpsProxy)
}

func fetchJasnaReleaseAssetsWithProxyContext(ctx context.Context, endpoint string, timeout time.Duration, retries int, httpProxy, httpsProxy string) (string, []releaseAsset, error) {
	if ctx == nil {
		ctx = context.Background()
	}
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
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}
	if proxyStr != "" {
		if u, uErr := url.Parse(proxyStr); uErr == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	client := &http.Client{Transport: tr, Timeout: timeout}
	var lastErr error
	var body []byte
	for attempt := 0; attempt < retries; attempt++ {
		if ctx.Err() != nil {
			return "", nil, errors.New("部署已取消")
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", nil, errors.New("部署已取消")
			case <-time.After(time.Second):
			}
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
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
	return runStreamedCmdContext(context.Background(), logPath, dir, env, name, args...)
}

func runStreamedCmdContext(ctx context.Context, logPath, dir string, env []string, name string, args ...string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	configureProcessGroupKill(cmd)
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
	activateLockTimeout        = 15 * time.Second
	activateExecTimeout        = 90 * time.Second
	activateRunJasnaFn         = runJasnaBinary
	activateRunJasnaWithKeyFn  func(ctx context.Context, jasnaRoot, keyID, licenseCode string, clearLicense bool, args ...string) (string, error)
	activateCheckExecFn        = isExecFile
)

type jasnaKeyLocalMeta struct {
	KeyID           string `json:"key_id"`
	ActivatedAt     string `json:"activated_at"`
	CodeFingerprint string `json:"code_fingerprint,omitempty"`
}

func cmdActivate() error {
	var req struct {
		JasnaRoot       string `json:"jasna_root"`
		LicenseCode     string `json:"license_code"`
		KeyID           string `json:"key_id,omitempty"`
		CodeFingerprint string `json:"code_fingerprint,omitempty"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析激活参数失败: %w", err)
	}
	jasnaRoot := resolveJasnaRoot(req.JasnaRoot)
	code := strings.TrimSpace(req.LicenseCode)
	if code == "" {
		return errors.New("激活码不能为空。")
	}
	keyID := strings.TrimSpace(req.KeyID)
	if keyID == "legacy" {
		keyID = ""
	}
	if keyID != "" && !isValidJasnaKeyID(keyID) {
		return fmt.Errorf("无效的 Key ID: %q", keyID)
	}
	curBin := filepath.Join(jasnaRoot, "current", "jasna")
	if !activateCheckExecFn(curBin) {
		return fmt.Errorf("尚未检测到 Jasna 运行时 (%s)，请先点击「一键部署 Jasna LTX」完成安装", curBin)
	}
	if err := ensureColabNvidiaLibs(nil); err != nil {
		return err
	}

	targetCfgDir := resolveJasnaKeyConfigDir(jasnaRoot, keyID)
	if targetCfgDir == "" {
		return errors.New("无法解析 Jasna 在线激活配置目录")
	}
	_ = os.MkdirAll(targetCfgDir, 0o700)
	ensureJasnaCLIWrapper(jasnaRoot)

	lockName := "activate.lock"
	if keyID != "" {
		lockName = fmt.Sprintf("activate-%s.lock", keyID)
	}
	lockFile, err := os.OpenFile(filepath.Join(jasnaRoot, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lockFile.Close()
	if err := flockWait(lockFile, true, activateLockTimeout); err != nil {
		return errors.New("已有另一项在线激活正在进行，请稍后重试。")
	}

	ctx, cancel := context.WithTimeout(context.Background(), activateExecTimeout)
	defer cancel()
	var (
		out    string
		actErr error
	)
	if activateRunJasnaWithKeyFn != nil {
		out, actErr = activateRunJasnaWithKeyFn(ctx, jasnaRoot, keyID, "", true, "--online", "--license-code", code)
	} else if keyID == "" {
		out, actErr = activateRunJasnaFn(ctx, jasnaRoot, "", true, "--online", "--license-code", code)
	} else {
		out, actErr = runJasnaBinaryWithKey(ctx, jasnaRoot, keyID, "", true, "--online", "--license-code", code)
	}
	trimmed := strings.TrimSpace(out)
	if actErr != nil {
		_ = os.Remove(envProbeCachePath())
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
	if keyID != "" {
		meta := jasnaKeyLocalMeta{
			KeyID:           keyID,
			ActivatedAt:     utcNow(),
			CodeFingerprint: strings.TrimSpace(req.CodeFingerprint),
		}
		_ = saveJSONAtomic(filepath.Join(targetCfgDir, ".jasna-key-meta.json"), meta)
	}
	if ver := extractVersionFromCurrentLink(jasnaRoot); ver != "" {
		var oldCache envProbeCache
		_ = loadJSON(envProbeCachePath(), &oldCache)
		legacyAct := oldCache.LegacyActivated
		keyIDs := append([]string(nil), oldCache.ActivatedKeyIDs...)
		if keyID == "" {
			legacyAct = true
		} else {
			found := false
			for _, existing := range keyIDs {
				if existing == keyID {
					found = true
					break
				}
			}
			if !found {
				keyIDs = append(keyIDs, keyID)
			}
			sort.Strings(keyIDs)
		}
		seedEnvProbeCacheFull(jasnaRoot, ver, true, legacyAct, keyIDs)
	} else {
		_ = os.Remove(envProbeCachePath())
	}
	if trimmed != "" {
		fmt.Println(trimmed)
	}
	return nil
}

func isKeyActiveInStateOrLocks(jasnaRoot, keyID string) bool {
	target := strings.TrimSpace(keyID)
	if target == "" {
		target = "legacy"
	}
	if isKeySlotLockHeld(jasnaRoot, target) {
		return true
	}
	paths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	for _, p := range paths {
		var st TaskStatus
		if loadJSON(p, &st) != nil {
			continue
		}
		if !isActiveTaskStage(st.Stage) {
			continue
		}
		tname := st.TmuxSession
		if tname == "" {
			tname = "cw_" + st.ID
		}
		if !tmuxAlive(tname) {
			continue
		}
		stKey := strings.TrimSpace(st.KeyID)
		if stKey == "" {
			stKey = "legacy"
		}
		if stKey == target {
			return true
		}
	}
	return false
}

func cmdDeactivateKey() error {
	var req struct {
		JasnaRoot string `json:"jasna_root"`
		KeyID     string `json:"key_id"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析解绑 Key 参数失败: %w", err)
	}
	jasnaRoot := resolveJasnaRoot(req.JasnaRoot)
	keyID := strings.TrimSpace(req.KeyID)
	if keyID == "" {
		return errors.New("key_id 不能为空")
	}
	if keyID != "legacy" && !isValidJasnaKeyID(keyID) {
		return fmt.Errorf("无效的 Key ID: %q", keyID)
	}
	if isKeyActiveInStateOrLocks(jasnaRoot, keyID) {
		return errors.New("该 Key 当前仍有运行中的 Jasna 任务，请先等待任务完成或取消后再解绑")
	}
	targetDir := resolveJasnaKeyConfigDir(jasnaRoot, keyID)
	if targetDir == "" {
		return errors.New("无法解析目标 Key 目录")
	}
	if err := os.RemoveAll(targetDir); err != nil {
		return fmt.Errorf("清理 Key 配置目录失败: %w", err)
	}
	_ = os.Remove(envProbeCachePath())
	b, _ := json.Marshal(map[string]any{
		"ok":     true,
		"key_id": keyID,
	})
	fmt.Println(string(b))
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
		if strings.TrimSpace(req.LocalCopyDir) == "" {
			return respond(false, "请先填写本地/NAS 归档拷贝目录路径")
		}
		targetDir, err := ensureDirReady(req.LocalCopyDir, 0o755)
		if err != nil {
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
		if !isGoogleDriveMounted() {
			return respond(false, "尚未挂载 /content/drive。请点击「凭证与配置」→ 选择「/content/drive 挂载盘」→ 点击「一键挂载 Drive 到当前设备」直接为当前虚拟机挂载，或切换为 rclone 无头上传模式。")
		}
		createdDir, err := ensureDirReady(targetDir, 0o755)
		if err != nil {
			return respond(false, "创建 Drive 挂载目录失败: "+err.Error())
		}
		return respond(true, "Google Drive 本地挂载目录可用: "+createdDir)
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
