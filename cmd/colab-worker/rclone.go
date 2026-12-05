package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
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
	tr := &http.Transport{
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
	client := newRcloneHTTPClient(httpProxy, httpsProxy, noProxy, 45*time.Second)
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
