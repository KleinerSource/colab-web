package main

import (
	"archive/zip"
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
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const maxRcloneBinarySize = 256 * 1024 * 1024

var (
	rcloneDownloadURLFunc = func(arch string) string {
		return fmt.Sprintf("https://downloads.rclone.org/rclone-current-linux-%s.zip", arch)
	}
	rcloneVerifyBinFunc = func(binPath string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, binPath, "version").CombinedOutput()
		if err != nil {
			return fmt.Errorf("rclone 可执行校验失败: %v (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
)

func resolveRcloneBin(jasnaRoot string) string {
	if p, err := exec.LookPath("rclone"); err == nil && p != "" {
		return p
	}
	candidates := []string{
		filepath.Join(resolveJasnaRoot(jasnaRoot), "bin", "rclone"),
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "rclone"))
	}
	candidates = append(candidates,
		"/usr/local/bin/rclone",
		"/usr/bin/rclone",
		"/snap/bin/rclone",
	)
	for _, p := range candidates {
		if isExecFile(p) {
			return p
		}
	}
	return ""
}

func rcloneDownloadArch(goarch string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(goarch)) {
	case "amd64":
		return "amd64", true
	case "arm64":
		return "arm64", true
	case "386":
		return "386", true
	case "arm":
		return "arm-v7", true
	default:
		return "", false
	}
}

func matchesNoProxyHost(host, noProxy string) bool {
	if strings.TrimSpace(noProxy) == "" || strings.TrimSpace(host) == "" {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(host))
	for _, entry := range strings.Split(noProxy, ",") {
		p := strings.ToLower(strings.TrimSpace(entry))
		if p == "" {
			continue
		}
		if p == "*" {
			return true
		}
		if idx := strings.Index(p, ":"); idx >= 0 && !strings.Contains(p, "]") {
			p = p[:idx]
		}
		trimmed := strings.TrimPrefix(p, ".")
		if h == trimmed || strings.HasSuffix(h, "."+trimmed) {
			return true
		}
	}
	return false
}

func newRcloneHTTPClient(httpProxy, httpsProxy, noProxy string, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	hp := strings.TrimSpace(httpProxy)
	hsp := strings.TrimSpace(httpsProxy)
	np := strings.TrimSpace(noProxy)
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second,
		Proxy: func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil && matchesNoProxyHost(req.URL.Hostname(), np) {
				return nil, nil
			}
			var rawProxy string
			if req != nil && req.URL != nil && strings.EqualFold(req.URL.Scheme, "https") {
				rawProxy = hsp
				if rawProxy == "" {
					rawProxy = hp
				}
			} else {
				rawProxy = hp
				if rawProxy == "" {
					rawProxy = hsp
				}
			}
			if rawProxy != "" {
				u, err := url.Parse(rawProxy)
				if err == nil {
					return u, nil
				}
			}
			return http.ProxyFromEnvironment(req)
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

func installRcloneFromZipReader(zr *zip.Reader, destPath string) error {
	if zr == nil {
		return errors.New("空的压缩包对象")
	}
	var target *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if path.Base(strings.ReplaceAll(f.Name, "\\", "/")) == "rclone" {
			target = f
			break
		}
	}
	if target == nil {
		return errors.New("rclone 压缩包内未找到可执行文件")
	}
	if target.UncompressedSize64 > maxRcloneBinarySize {
		return fmt.Errorf("rclone 二进制体积异常 (%d 字节)", target.UncompressedSize64)
	}

	destDir := filepath.Dir(destPath)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建 rclone 目录失败: %w", err)
	}

	rc, err := target.Open()
	if err != nil {
		return fmt.Errorf("打开压缩包内 rclone 失败: %w", err)
	}
	defer rc.Close()

	tmpFile, err := os.CreateTemp(destDir, ".rclone_tmp_*")
	if err != nil {
		return fmt.Errorf("创建 rclone 临时文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	written, copyErr := io.Copy(tmpFile, io.LimitReader(rc, maxRcloneBinarySize+1))
	if copyErr != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("解压写入 rclone 失败: %w", copyErr)
	}
	if written <= 0 || written > maxRcloneBinarySize {
		_ = tmpFile.Close()
		return fmt.Errorf("rclone 解压后体积无效 (%d 字节)", written)
	}
	if err := tmpFile.Chmod(0o755); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("设置 rclone 可执行权限失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("保存 rclone 临时文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("写入 rclone 至目标路径失败: %w", err)
	}
	cleanup = false
	return nil
}

func downloadAndInstallRcloneBinary(jasnaRoot, httpProxy, httpsProxy, noProxy string, logFn func(string)) (string, error) {
	arch, ok := rcloneDownloadArch(runtime.GOARCH)
	if !ok {
		return "", fmt.Errorf("不支持自动下载 rclone 的 CPU 架构: %s", runtime.GOARCH)
	}
	dlURL := strings.TrimSpace(rcloneDownloadURLFunc(arch))
	if dlURL == "" {
		return "", errors.New("rclone 下载地址为空")
	}

	if logFn != nil {
		logFn("正在从官方源下载 rclone (" + arch + ")...")
	}
	client := newRcloneHTTPClient(httpProxy, httpsProxy, noProxy, 90*time.Second)
	req, err := http.NewRequest(http.MethodGet, dlURL, nil)
	if err != nil {
		return "", fmt.Errorf("构造 rclone 下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "colab-worker/"+workerVersion)

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求 rclone 下载失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("下载 rclone 返回异常状态码 HTTP %d", resp.StatusCode)
	}

	tmpZip, err := os.CreateTemp("", "rclone-dl-*.zip")
	if err != nil {
		return "", fmt.Errorf("创建临时压缩包失败: %w", err)
	}
	tmpZipPath := tmpZip.Name()
	defer os.Remove(tmpZipPath)

	if _, err := io.Copy(tmpZip, io.LimitReader(resp.Body, maxRcloneBinarySize+16*1024*1024)); err != nil {
		_ = tmpZip.Close()
		return "", fmt.Errorf("下载 rclone 压缩包失败: %w", err)
	}
	if err := tmpZip.Close(); err != nil {
		return "", fmt.Errorf("写入临时压缩包失败: %w", err)
	}

	zr, err := zip.OpenReader(tmpZipPath)
	if err != nil {
		return "", fmt.Errorf("解析 rclone zip 压缩包失败: %w", err)
	}
	destPath := filepath.Join(resolveJasnaRoot(jasnaRoot), "bin", "rclone")
	extractErr := installRcloneFromZipReader(&zr.Reader, destPath)
	_ = zr.Close()
	if extractErr != nil {
		return "", extractErr
	}

	if rcloneVerifyBinFunc != nil {
		if err := rcloneVerifyBinFunc(destPath); err != nil {
			_ = os.Remove(destPath)
			return "", err
		}
	}

	if isRootUser() && !fileExists("/usr/local/bin/rclone") && dirExists("/usr/local/bin") {
		_ = os.Symlink(destPath, "/usr/local/bin/rclone")
	}
	return destPath, nil
}

func ensureRcloneInstalled(jasnaRoot, logPath, httpProxy, httpsProxy, noProxy string, logFn func(string)) (string, bool, error) {
	if p := resolveRcloneBin(jasnaRoot); p != "" {
		return p, false, nil
	}
	if logFn != nil {
		logFn("未检测到 rclone，正在自动下载并部署...")
	}
	p, dlErr := downloadAndInstallRcloneBinary(jasnaRoot, httpProxy, httpsProxy, noProxy, logFn)
	if dlErr == nil {
		if logFn != nil {
			logFn("rclone 已自动部署至 " + p)
		}
		return p, true, nil
	}
	if logFn != nil {
		logFn("直连下载 rclone 失败（" + dlErr.Error() + "），尝试通过系统包管理器安装...")
	}
	pkgErr := installMissingSystemPackages(logPath, []string{"rclone"})
	if pkgErr == nil {
		if resolved := resolveRcloneBin(jasnaRoot); resolved != "" {
			if logFn != nil {
				logFn("rclone 已通过系统包管理器安装完成：" + resolved)
			}
			return resolved, true, nil
		}
		pkgErr = errors.New("系统包管理器执行完成但未找到 rclone 可执行文件")
	}
	return "", false, fmt.Errorf("自动下载并部署 rclone 失败（直连下载：%v；包管理器：%v）。请检查网络或代理配置后重试", dlErr, pkgErr)
}

type rcloneQuotaPayload struct {
	Remote       string `json:"remote"`
	TotalBytes   int64  `json:"total_bytes"`
	UsedBytes    int64  `json:"used_bytes"`
	FreeBytes    int64  `json:"free_bytes"`
	TrashedBytes int64  `json:"trashed_bytes"`
	OtherBytes   int64  `json:"other_bytes,omitempty"`
	HasQuota     bool   `json:"has_quota"`
}

type rcloneListEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	ModTime  string `json:"mod_time,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

type rcloneRemoteDetail struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Provider string `json:"provider,omitempty"`
	Label    string `json:"label"`
}

type rcloneListPayload struct {
	Remote        string               `json:"remote"`
	Path          string               `json:"path"`
	Exists        bool                 `json:"exists"`
	Entries       []rcloneListEntry    `json:"entries"`
	RemoteDetails []rcloneRemoteDetail `json:"remote_details,omitempty"`
}

func joinRclonePath(dir, name string) string {
	trimmedDir := strings.TrimRight(strings.TrimSpace(dir), "/")
	trimmedName := strings.Trim(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"), "/")
	if trimmedDir == "" {
		return trimmedName
	}
	if trimmedName == "" {
		return trimmedDir
	}
	if strings.HasSuffix(trimmedDir, ":") {
		return trimmedDir + trimmedName
	}
	return trimmedDir + "/" + trimmedName
}

func splitAndValidateRclonePath(raw string) (remote, subPath, fullPath string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", errors.New("rclone 路径不能为空")
	}
	colonIdx := strings.IndexByte(trimmed, ':')
	if colonIdx <= 0 {
		return "", "", "", errors.New("rclone 路径必须包含远端名称前缀（如 gdrive:）")
	}
	remotePrefix := trimmed[:colonIdx+1]
	if !reRcloneRemote.MatchString(remotePrefix) {
		return "", "", "", fmt.Errorf("无效的 rclone 远端名称: %q", remotePrefix)
	}
	rawSub := strings.ReplaceAll(trimmed[colonIdx+1:], "\\", "/")
	rawSub = strings.Trim(rawSub, "/")
	var cleanParts []string
	if rawSub != "" {
		for _, seg := range strings.Split(rawSub, "/") {
			if seg == "" {
				continue
			}
			if seg == "." || seg == ".." {
				return "", "", "", errors.New("rclone 路径不允许包含 . 或 ..")
			}
			cleanParts = append(cleanParts, seg)
		}
	}
	subPath = strings.Join(cleanParts, "/")
	fullPath = remotePrefix + subPath
	return remotePrefix, subPath, fullPath, nil
}

func prepareRcloneAboutRuntime(jasnaRoot, rcloneCfg, httpProxy, httpsProxy, noProxy string) (rcloneBin, rcPath string, env []string, cleanup func(), err error) {
	resolvedRoot := resolveJasnaRoot(jasnaRoot)
	rcloneBin = resolveRcloneBin(resolvedRoot)
	if rcloneBin == "" {
		return "", "", nil, nil, errors.New("当前节点尚未安装 rclone")
	}
	rcPath = findRcloneConfigPath(resolvedRoot)
	if rcPath == "" {
		trimmed := strings.TrimSpace(strings.ReplaceAll(rcloneCfg, "\r\n", "\n"))
		if trimmed == "" {
			return "", "", nil, nil, errors.New("当前节点尚未配置 rclone.conf")
		}
		f, tmpErr := os.CreateTemp("", "jasna-rclone-about-*.conf")
		if tmpErr != nil {
			return "", "", nil, nil, fmt.Errorf("创建临时 rclone 配置失败: %w", tmpErr)
		}
		tmpPath := f.Name()
		cleanup = func() { _ = os.Remove(tmpPath) }
		if chmodErr := f.Chmod(0o600); chmodErr != nil {
			_ = f.Close()
			cleanup()
			return "", "", nil, nil, fmt.Errorf("设置临时 rclone 配置权限失败: %w", chmodErr)
		}
		if _, writeErr := f.WriteString(trimmed + "\n"); writeErr != nil {
			_ = f.Close()
			cleanup()
			return "", "", nil, nil, fmt.Errorf("写入临时 rclone 配置失败: %w", writeErr)
		}
		if closeErr := f.Close(); closeErr != nil {
			cleanup()
			return "", "", nil, nil, fmt.Errorf("关闭临时 rclone 配置失败: %w", closeErr)
		}
		rcPath = tmpPath
	} else {
		_ = os.Chmod(rcPath, 0o600)
	}
	env = append(buildProxyEnv(httpProxy, httpsProxy, noProxy), "RCLONE_CONFIG="+rcPath)
	return rcloneBin, rcPath, env, cleanup, nil
}

func formatRcloneCmdError(out []byte, runErr error, fallback string) string {
	msg := strings.TrimSpace(string(out))
	if msg == "" && runErr != nil {
		msg = fallback + ": " + runErr.Error()
	}
	if strings.Contains(msg, "didn't find section in config file") {
		msg += "（请检查远端名称是否与 rclone.conf 中的 [section] 一致）"
	}
	return msg
}

func isRcloneNotFoundOutput(out []byte, runErr error) bool {
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 3 {
		return true
	}
	lower := strings.ToLower(string(out))
	return strings.Contains(lower, "directory not found") ||
		strings.Contains(lower, "object not found") ||
		strings.Contains(lower, "not found")
}

func cmdRcloneAbout() error {
	var req struct {
		JasnaRoot    string `json:"jasna_root"`
		Remote       string `json:"remote"`
		RcloneConfig string `json:"rclone_config"`
		HTTPProxy    string `json:"http_proxy"`
		HTTPSProxy   string `json:"https_proxy"`
		NoProxy      string `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-about 参数失败: %w", err)
	}
	rawRemote := strings.TrimSpace(req.Remote)
	if rawRemote == "" {
		return errors.New("请指定 rclone 远端名称")
	}
	if !strings.HasSuffix(rawRemote, ":") {
		if idx := strings.IndexByte(rawRemote, ':'); idx > 0 {
			rawRemote = rawRemote[:idx+1]
		} else {
			rawRemote += ":"
		}
	}
	if !reRcloneRemote.MatchString(rawRemote) {
		return fmt.Errorf("无效的 rclone 远端名称: %q", rawRemote)
	}

	rcloneBin, _, env, cleanup, err := prepareRcloneAboutRuntime(req.JasnaRoot, req.RcloneConfig, req.HTTPProxy, req.HTTPSProxy, req.NoProxy)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rcloneBin, "about", rawRemote, "--json")
	cmd.Env = env
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		lowerOut := strings.ToLower(string(out))
		if strings.Contains(lowerOut, "doesn't support about") ||
			strings.Contains(lowerOut, "not implemented") ||
			strings.Contains(lowerOut, "not supported") ||
			strings.Contains(lowerOut, "unsupported") {
			payload := rcloneQuotaPayload{
				Remote:   rawRemote,
				HasQuota: false,
			}
			b, _ := json.Marshal(payload)
			fmt.Println(string(b))
			return nil
		}
		return errors.New(formatRcloneCmdError(out, runErr, "查询 rclone 远端空间失败"))
	}

	var rawAbout struct {
		Total   *int64 `json:"total"`
		Used    *int64 `json:"used"`
		Free    *int64 `json:"free"`
		Trashed *int64 `json:"trashed"`
		Other   *int64 `json:"other"`
	}
	trimmedOut := strings.TrimSpace(string(out))
	if start := strings.IndexByte(trimmedOut, '{'); start >= 0 {
		trimmedOut = trimmedOut[start:]
	}
	if err := json.Unmarshal([]byte(trimmedOut), &rawAbout); err != nil {
		return fmt.Errorf("解析 rclone about 输出失败: %w", err)
	}

	payload := rcloneQuotaPayload{
		Remote:   rawRemote,
		HasQuota: rawAbout.Total != nil || rawAbout.Free != nil || rawAbout.Used != nil,
	}
	if rawAbout.Total != nil {
		payload.TotalBytes = *rawAbout.Total
	}
	if rawAbout.Used != nil {
		payload.UsedBytes = *rawAbout.Used
	}
	if rawAbout.Free != nil {
		payload.FreeBytes = *rawAbout.Free
	} else if rawAbout.Total != nil && rawAbout.Used != nil && *rawAbout.Total > *rawAbout.Used {
		payload.FreeBytes = *rawAbout.Total - *rawAbout.Used
	}
	if rawAbout.Trashed != nil {
		payload.TrashedBytes = *rawAbout.Trashed
	}
	if rawAbout.Other != nil {
		payload.OtherBytes = *rawAbout.Other
	}

	b, _ := json.Marshal(payload)
	fmt.Println(string(b))
	return nil
}

func cmdRcloneList() error {
	var req struct {
		JasnaRoot    string `json:"jasna_root"`
		Path         string `json:"path"`
		RcloneConfig string `json:"rclone_config"`
		HTTPProxy    string `json:"http_proxy"`
		HTTPSProxy   string `json:"https_proxy"`
		NoProxy      string `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-list 参数失败: %w", err)
	}
	remote, subPath, fullPath, err := splitAndValidateRclonePath(req.Path)
	if err != nil {
		return err
	}

	rcloneBin, rcPath, env, cleanup, err := prepareRcloneAboutRuntime(req.JasnaRoot, req.RcloneConfig, req.HTTPProxy, req.HTTPSProxy, req.NoProxy)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}
	remoteDetails := parseRcloneRemoteDetailsFromFile(rcPath)

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rcloneBin, "lsjson", fullPath)
	cmd.Env = env
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		if isRcloneNotFoundOutput(out, runErr) {
			res := rcloneListPayload{
				Remote:        remote,
				Path:          fullPath,
				Exists:        false,
				Entries:       []rcloneListEntry{},
				RemoteDetails: remoteDetails,
			}
			b, _ := json.Marshal(res)
			fmt.Println(string(b))
			return nil
		}
		return errors.New(formatRcloneCmdError(out, runErr, "列出 rclone 远端目录失败"))
	}

	var rawItems []struct {
		Path     string `json:"Path"`
		Name     string `json:"Name"`
		Size     int64  `json:"Size"`
		MimeType string `json:"MimeType"`
		ModTime  string `json:"ModTime"`
		IsDir    bool   `json:"IsDir"`
	}
	trimmedOut := strings.TrimSpace(string(out))
	if start := strings.IndexByte(trimmedOut, '['); start >= 0 {
		trimmedOut = trimmedOut[start:]
	}
	if err := json.Unmarshal([]byte(trimmedOut), &rawItems); err != nil {
		return fmt.Errorf("解析 rclone lsjson 输出失败: %w", err)
	}

	entries := make([]rcloneListEntry, 0, len(rawItems))
	for _, it := range rawItems {
		name := strings.TrimSpace(it.Name)
		if name == "" {
			name = path.Base(strings.Trim(it.Path, "/"))
		}
		if name == "" || name == "." || name == ".." {
			continue
		}
		entryPath := remote + name
		if subPath != "" {
			entryPath = remote + subPath + "/" + name
		}
		sz := it.Size
		if it.IsDir || sz < 0 {
			sz = 0
		}
		entries = append(entries, rcloneListEntry{
			Name:     name,
			Path:     entryPath,
			IsDir:    it.IsDir,
			Size:     sz,
			ModTime:  it.ModTime,
			MimeType: it.MimeType,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		if entries[i].ModTime != entries[j].ModTime {
			return entries[i].ModTime > entries[j].ModTime
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	res := rcloneListPayload{
		Remote:        remote,
		Path:          fullPath,
		Exists:        true,
		Entries:       entries,
		RemoteDetails: remoteDetails,
	}
	b, _ := json.Marshal(res)
	fmt.Println(string(b))
	return nil
}

type rcloneDeleteReqItem struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
}

func cmdRcloneDelete() error {
	var req struct {
		JasnaRoot    string                `json:"jasna_root"`
		Path         string                `json:"path"`
		IsDir        bool                  `json:"is_dir"`
		Items        []rcloneDeleteReqItem `json:"items"`
		RcloneConfig string                `json:"rclone_config"`
		HTTPProxy    string                `json:"http_proxy"`
		HTTPSProxy   string                `json:"https_proxy"`
		NoProxy      string                `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-delete 参数失败: %w", err)
	}
	items := req.Items
	if len(items) == 0 && strings.TrimSpace(req.Path) != "" {
		items = []rcloneDeleteReqItem{{Path: req.Path, IsDir: req.IsDir}}
	}
	if len(items) == 0 {
		return errors.New("未指定要删除的 rclone 条目")
	}

	type validatedDel struct {
		fullPath string
		isDir    bool
	}
	targets := make([]validatedDel, 0, len(items))
	for _, it := range items {
		_, subPath, fullPath, err := splitAndValidateRclonePath(it.Path)
		if err != nil {
			return err
		}
		if subPath == "" {
			return errors.New("禁止删除远端根目录")
		}
		targets = append(targets, validatedDel{fullPath: fullPath, isDir: it.IsDir})
	}

	rcloneBin, _, env, cleanup, err := prepareRcloneAboutRuntime(req.JasnaRoot, req.RcloneConfig, req.HTTPProxy, req.HTTPSProxy, req.NoProxy)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}

	deleted := make([]string, 0, len(targets))
	for _, tgt := range targets {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		subCmd := "deletefile"
		if tgt.isDir {
			subCmd = "purge"
		}
		cmd := exec.CommandContext(ctx, rcloneBin, subCmd, tgt.fullPath)
		cmd.Env = env
		out, runErr := cmd.CombinedOutput()
		cancel()
		if runErr != nil {
			return errors.New(formatRcloneCmdError(out, runErr, "删除 rclone 远端条目失败"))
		}
		deleted = append(deleted, tgt.fullPath)
	}

	b, _ := json.Marshal(map[string]any{
		"ok":      true,
		"path":    deleted[0],
		"deleted": deleted,
	})
	fmt.Println(string(b))
	return nil
}

func cmdRcloneMkdir() error {
	var req struct {
		JasnaRoot    string `json:"jasna_root"`
		Path         string `json:"path"`
		RcloneConfig string `json:"rclone_config"`
		HTTPProxy    string `json:"http_proxy"`
		HTTPSProxy   string `json:"https_proxy"`
		NoProxy      string `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-mkdir 参数失败: %w", err)
	}
	_, subPath, fullPath, err := splitAndValidateRclonePath(req.Path)
	if err != nil {
		return err
	}
	if subPath == "" {
		return errors.New("禁止创建远端根目录")
	}

	rcloneBin, _, env, cleanup, err := prepareRcloneAboutRuntime(req.JasnaRoot, req.RcloneConfig, req.HTTPProxy, req.HTTPSProxy, req.NoProxy)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rcloneBin, "mkdir", fullPath)
	cmd.Env = env
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return errors.New(formatRcloneCmdError(out, runErr, "创建 rclone 远端目录失败"))
	}

	b, _ := json.Marshal(map[string]any{"ok": true, "path": fullPath})
	fmt.Println(string(b))
	return nil
}

func validateRcloneRenamePaths(rawSource, rawDest string) (srcFull, dstFull string, err error) {
	_, srcSub, srcFull, err := splitAndValidateRclonePath(rawSource)
	if err != nil {
		return "", "", err
	}
	if srcSub == "" {
		return "", "", errors.New("禁止重命名或移动远端根目录")
	}
	_, dstSub, dstFull, err := splitAndValidateRclonePath(rawDest)
	if err != nil {
		return "", "", err
	}
	if dstSub == "" {
		return "", "", errors.New("禁止覆盖远端根目录")
	}
	if srcFull == dstFull {
		return "", "", errors.New("目标路径与源路径相同")
	}
	if strings.HasPrefix(dstFull, srcFull+"/") {
		return "", "", errors.New("不能将目录移动到自身子目录中")
	}
	return srcFull, dstFull, nil
}

func cmdRcloneRename() error {
	var req struct {
		JasnaRoot    string `json:"jasna_root"`
		Source       string `json:"source"`
		Dest         string `json:"dest"`
		RcloneConfig string `json:"rclone_config"`
		HTTPProxy    string `json:"http_proxy"`
		HTTPSProxy   string `json:"https_proxy"`
		NoProxy      string `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 rclone-rename 参数失败: %w", err)
	}
	srcFull, dstFull, err := validateRcloneRenamePaths(req.Source, req.Dest)
	if err != nil {
		return err
	}

	rcloneBin, _, env, cleanup, err := prepareRcloneAboutRuntime(req.JasnaRoot, req.RcloneConfig, req.HTTPProxy, req.HTTPSProxy, req.NoProxy)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rcloneBin, "moveto", srcFull, dstFull)
	cmd.Env = env
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return errors.New(formatRcloneCmdError(out, runErr, "重命名或移动 rclone 远端条目失败"))
	}

	b, _ := json.Marshal(map[string]any{"ok": true, "source": srcFull, "dest": dstFull})
	fmt.Println(string(b))
	return nil
}

func rcloneProviderDisplayLabel(remoteType, provider string) string {
	rt := strings.ToLower(strings.TrimSpace(remoteType))
	pv := strings.ToLower(strings.TrimSpace(provider))
	switch rt {
	case "drive":
		return "Google Drive"
	case "onedrive":
		return "OneDrive"
	case "dropbox":
		return "Dropbox"
	case "s3":
		switch pv {
		case "cloudflare":
			return "Cloudflare R2"
		case "alibaba":
			return "阿里云 OSS"
		case "tencentcos":
			return "腾讯云 COS"
		case "aws":
			return "AWS S3"
		case "minio":
			return "MinIO"
		case "backblaze":
			return "Backblaze S3"
		default:
			return "S3 对象存储"
		}
	case "webdav":
		switch pv {
		case "nextcloud":
			return "Nextcloud (WebDAV)"
		case "owncloud":
			return "ownCloud (WebDAV)"
		case "sharepoint", "sharepoint-ntlm":
			return "SharePoint (WebDAV)"
		default:
			return "WebDAV"
		}
	case "b2":
		return "Backblaze B2"
	case "sftp":
		return "SFTP"
	case "ftp":
		return "FTP"
	case "smb":
		return "SMB / NAS"
	case "mega":
		return "MEGA"
	case "pikpak":
		return "PikPak"
	case "box":
		return "Box"
	case "pcloud":
		return "pCloud"
	case "yandex":
		return "Yandex Disk"
	case "crypt":
		return "rclone Crypt"
	case "alias":
		return "rclone Alias"
	default:
		if rt == "" {
			return "rclone 云盘"
		}
		return strings.ToUpper(rt[:1]) + rt[1:]
	}
}

func parseRcloneRemoteDetailsFromINI(raw string) []rcloneRemoteDetail {
	var out []rcloneRemoteDetail
	idxByName := make(map[string]int)
	curIdx := -1
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if len(s) >= 3 && s[0] == '[' && s[len(s)-1] == ']' {
			name := strings.TrimSpace(s[1 : len(s)-1])
			if name == "" || strings.ContainsAny(name, " \t:/\\[]") {
				curIdx = -1
				continue
			}
			fullName := name + ":"
			if existing, ok := idxByName[fullName]; ok {
				curIdx = existing
				continue
			}
			idxByName[fullName] = len(out)
			curIdx = len(out)
			out = append(out, rcloneRemoteDetail{
				Name:  fullName,
				Label: "rclone 云盘",
			})
			continue
		}
		if curIdx < 0 {
			continue
		}
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(s[:eq]))
		v := strings.TrimSpace(s[eq+1:])
		switch k {
		case "type":
			out[curIdx].Type = strings.ToLower(v)
		case "provider", "vendor":
			if out[curIdx].Provider == "" || k == "provider" {
				out[curIdx].Provider = v
			}
		}
	}
	for i := range out {
		out[i].Label = rcloneProviderDisplayLabel(out[i].Type, out[i].Provider)
	}
	return out
}

func parseRcloneRemoteDetailsFromFile(rcPath string) []rcloneRemoteDetail {
	if strings.TrimSpace(rcPath) == "" {
		return nil
	}
	raw, err := os.ReadFile(rcPath)
	if err != nil {
		return nil
	}
	return parseRcloneRemoteDetailsFromINI(string(raw))
}

func lookupRcloneRemoteType(rcPath, remotePrefix string) (remoteType, provider string) {
	target := strings.TrimSpace(remotePrefix)
	if target == "" {
		return "", ""
	}
	if idx := strings.IndexByte(target, ':'); idx >= 0 {
		target = target[:idx+1]
	} else {
		target += ":"
	}
	for _, det := range parseRcloneRemoteDetailsFromFile(rcPath) {
		if strings.EqualFold(det.Name, target) {
			return det.Type, det.Provider
		}
	}
	return "", ""
}

func rcloneChunkFlags(remoteType, chunkSize string) []string {
	cs := strings.TrimSpace(chunkSize)
	if cs == "" {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(remoteType)) {
	case "drive":
		return []string{"--drive-chunk-size", cs}
	case "s3":
		return []string{"--s3-chunk-size", cs}
	case "onedrive":
		return []string{"--onedrive-chunk-size", cs}
	case "dropbox":
		return []string{"--dropbox-chunk-size", cs}
	case "b2":
		return []string{"--b2-chunk-size", cs}
	default:
		return nil
	}
}

func parseRcloneRemotesFromFile(rcPath string) []string {
	if strings.TrimSpace(rcPath) == "" {
		return nil
	}
	raw, err := os.ReadFile(rcPath)
	if err != nil {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if len(s) < 3 || s[0] != '[' || s[len(s)-1] != ']' {
			continue
		}
		name := strings.TrimSpace(s[1 : len(s)-1])
		if name == "" || strings.ContainsAny(name, " \t:/\\[]") {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

func cmdSyncRclone() error {
	var req struct {
		JasnaRoot    string `json:"jasna_root"`
		RcloneConfig string `json:"rclone_config"`
		Clear        bool   `json:"clear"`
		EnsureOnly   bool   `json:"ensure_only"`
		HTTPProxy    string `json:"http_proxy"`
		HTTPSProxy   string `json:"https_proxy"`
		NoProxy      string `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 sync-rclone 参数失败: %w", err)
	}
	resolvedRoot := resolveJasnaRoot(req.JasnaRoot)
	if req.Clear {
		targetPath := filepath.Join(resolvedRoot, "config", "rclone", "rclone.conf")
		if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除 rclone.conf 失败: %w", err)
		}
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			for _, extra := range []string{
				filepath.Join(home, ".config", "rclone", "rclone.conf"),
				filepath.Join(home, ".rclone.conf"),
			} {
				_ = os.Remove(extra)
			}
		}
		remaining := findRcloneConfigPath(resolvedRoot)
		b, _ := json.Marshal(map[string]any{
			"ok":                true,
			"rclone_configured": remaining != "",
			"rclone_remotes":    parseRcloneRemotesFromFile(remaining),
			"remote_details":    parseRcloneRemoteDetailsFromFile(remaining),
		})
		fmt.Println(string(b))
		return nil
	}

	if req.EnsureOnly {
		binPath, installedNow, err := ensureRcloneInstalled(resolvedRoot, "", req.HTTPProxy, req.HTTPSProxy, req.NoProxy, nil)
		if err != nil {
			return err
		}
		rcPath := findRcloneConfigPath(resolvedRoot)
		b, _ := json.Marshal(map[string]any{
			"ok":                true,
			"rclone_installed":  binPath != "",
			"installed_now":     installedNow,
			"rclone_configured": rcPath != "",
			"rclone_remotes":    parseRcloneRemotesFromFile(rcPath),
			"remote_details":    parseRcloneRemoteDetailsFromFile(rcPath),
		})
		fmt.Println(string(b))
		return nil
	}

	if strings.TrimSpace(req.RcloneConfig) == "" {
		return errors.New("未提供需要写入的 rclone.conf 内容")
	}
	binPath, installedNow, err := ensureRcloneInstalled(resolvedRoot, "", req.HTTPProxy, req.HTTPSProxy, req.NoProxy, nil)
	if err != nil {
		return err
	}
	rcPath, err := syncRcloneConfig(resolvedRoot, req.RcloneConfig)
	if err != nil {
		return fmt.Errorf("写入 rclone.conf 失败: %w", err)
	}
	remotes := parseRcloneRemotesFromFile(rcPath)
	b, _ := json.Marshal(map[string]any{
		"ok":                true,
		"rclone_installed":  binPath != "",
		"installed_now":     installedNow,
		"rclone_configured": rcPath != "",
		"rclone_remotes":    remotes,
		"remote_details":    parseRcloneRemoteDetailsFromFile(rcPath),
	})
	fmt.Println(string(b))
	return nil
}

const maxRcloneConfigReadBytes = 512 * 1024

func cmdReadRclone() error {
	var req struct {
		JasnaRoot string `json:"jasna_root"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("解析 read-rclone 参数失败: %w", err)
	}
	resolvedRoot := resolveJasnaRoot(req.JasnaRoot)
	rcPath := findRcloneConfigPath(resolvedRoot)
	if rcPath == "" {
		b, _ := json.Marshal(map[string]any{
			"ok":      true,
			"exists":  false,
			"path":    "",
			"content": "",
			"remotes": []string{},
		})
		fmt.Println(string(b))
		return nil
	}

	f, err := os.Open(rcPath)
	if err != nil {
		return fmt.Errorf("读取 rclone.conf 失败: %w", err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxRcloneConfigReadBytes+1))
	if err != nil {
		return fmt.Errorf("读取 rclone.conf 失败: %w", err)
	}
	if len(raw) > maxRcloneConfigReadBytes {
		return errors.New("rclone.conf 文件过大，超出读取上限")
	}

	remotes := parseRcloneRemotesFromFile(rcPath)
	if remotes == nil {
		remotes = []string{}
	}
	details := parseRcloneRemoteDetailsFromFile(rcPath)
	if details == nil {
		details = []rcloneRemoteDetail{}
	}
	b, _ := json.Marshal(map[string]any{
		"ok":             true,
		"exists":         true,
		"path":           rcPath,
		"content":        strings.ReplaceAll(string(raw), "\r\n", "\n"),
		"remotes":        remotes,
		"remote_details": details,
	})
	fmt.Println(string(b))
	return nil
}
