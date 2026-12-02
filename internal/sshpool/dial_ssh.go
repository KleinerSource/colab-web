package sshpool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"golang.org/x/crypto/ssh"
)

// SSHTestResult summarizes a live connectivity and host/GPU probe for a remote SSH node.
type SSHTestResult struct {
	OK            bool     `json:"ok"`
	LatencyMs     int64    `json:"latency_ms"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	User          string   `json:"user"`
	EffectiveUser string   `json:"effective_user,omitempty"`
	SudoActive    bool     `json:"sudo_active,omitempty"`
	OSInfo        string   `json:"os_info,omitempty"`
	Arch          string   `json:"arch,omitempty"`
	HomeDir       string   `json:"home_dir,omitempty"`
	GPUNames      []string `json:"gpu_names,omitempty"`
	GPUCount      int      `json:"gpu_count"`
	DriverVer     string   `json:"driver_version,omitempty"`
	Fingerprint   string   `json:"fingerprint,omitempty"`
	Message       string   `json:"message,omitempty"`
}

func resolveSSHAuthMethods(node config.SSHNodeConfig, store *config.Store, autoKey bool) ([]ssh.AuthMethod, error) {
	authType := strings.ToLower(strings.TrimSpace(node.AuthType))
	switch authType {
	case "", config.SSHAuthManagedKey:
		if store == nil {
			return nil, errors.New("无法解析托管 SSH 密钥")
		}
		signer, _, err := store.ResolveSSHSigner(autoKey)
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil

	case config.SSHAuthKeyFile:
		p := config.ExpandPath(node.KeyPath)
		if p == "" {
			return nil, errors.New("未指定私钥文件路径")
		}
		pemBytes, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("读取私钥文件失败 (%s): %w", p, err)
		}
		signer, err := parsePrivateKeyWithOptionalPassphrase(pemBytes, node.Passphrase)
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil

	case config.SSHAuthPrivateKey:
		if strings.TrimSpace(node.PrivateKeyPEM) == "" {
			return nil, errors.New("私钥内容为空")
		}
		signer, err := parsePrivateKeyWithOptionalPassphrase([]byte(node.PrivateKeyPEM), node.Passphrase)
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil

	case config.SSHAuthPassword:
		if node.Password == "" {
			return nil, errors.New("SSH 密码为空")
		}
		pw := node.Password
		ki := ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			ans := make([]string, len(questions))
			for i := range questions {
				ans[i] = pw
			}
			return ans, nil
		})
		return []ssh.AuthMethod{ssh.Password(pw), ki}, nil

	default:
		return nil, fmt.Errorf("不支持的 SSH 认证方式: %s", node.AuthType)
	}
}

func parsePrivateKeyWithOptionalPassphrase(pemBytes []byte, passphrase string) (ssh.Signer, error) {
	if passphrase != "" {
		signer, err := ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(passphrase))
		if err != nil {
			return nil, fmt.Errorf("解析加密私钥失败: %w", err)
		}
		return signer, nil
	}
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		return nil, fmt.Errorf("解析 SSH 私钥失败: %w", err)
	}
	return signer, nil
}

func formatSSHHostFingerprint(pub ssh.PublicKey) string {
	sum := sha256.Sum256(pub.Marshal())
	return "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
}

func dialDirectSSH(ctx context.Context, node config.SSHNodeConfig, store *config.Store, autoKey bool) (*ssh.Client, string, error) {
	if strings.TrimSpace(node.Host) == "" {
		return nil, "", errors.New("SSH 服务器地址为空")
	}
	port := node.Port
	if port <= 0 {
		port = 22
	}
	user := strings.TrimSpace(node.User)
	if user == "" {
		user = "root"
	}

	authMethods, err := resolveSSHAuthMethods(node, store, autoKey)
	if err != nil {
		return nil, "", err
	}

	var capturedFingerprint string
	hostKeyCB := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fp := formatSSHHostFingerprint(key)
		capturedFingerprint = fp
		if strings.EqualFold(node.HostKeyPolicy, "tofu") && strings.TrimSpace(node.HostFingerprint) != "" {
			if fp != strings.TrimSpace(node.HostFingerprint) {
				return fmt.Errorf("SSH 主机指纹不匹配（期望 %s，实际 %s）", node.HostFingerprint, fp)
			}
		}
		return nil
	}

	targetAddr := net.JoinHostPort(strings.TrimSpace(node.Host), strconv.Itoa(port))
	proxyURL := strings.TrimSpace(node.HTTPSProxy)
	if proxyURL == "" {
		proxyURL = strings.TrimSpace(node.HTTPProxy)
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 18*time.Second)
	defer dialCancel()
	rawConn, err := config.DialThroughProxy(dialCtx, proxyURL, targetAddr)
	if err != nil {
		return nil, "", fmt.Errorf("连接 %s 失败: %w", targetAddr, err)
	}

	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-handshakeDone:
		case <-ctx.Done():
			_ = rawConn.Close()
		}
	}()

	sshCfg := &ssh.ClientConfig{
		User:            user,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCB,
		Timeout:         20 * time.Second,
	}

	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, targetAddr, sshCfg)
	close(handshakeDone)
	if err != nil {
		_ = rawConn.Close()
		return nil, "", fmt.Errorf("SSH 认证或握手失败 (%s@%s): %w", user, targetAddr, err)
	}

	return ssh.NewClient(sshConn, chans, reqs), capturedFingerprint, nil
}

const quickProbeCmd = `echo "__WHO__=$(id -un 2>/dev/null)"; ` +
	`echo "__UID__=$(id -u 2>/dev/null)"; ` +
	`echo "__H__=$(hostname -s 2>/dev/null || hostname 2>/dev/null)"; ` +
	`echo "__A__=$(uname -m 2>/dev/null)"; ` +
	`echo "__D__=$HOME"; ` +
	`if [ -r /etc/os-release ]; then . /etc/os-release 2>/dev/null; echo "__OS__=${PRETTY_NAME:-$NAME $VERSION_ID}"; else echo "__OS__=$(uname -sr)"; fi; ` +
	`if command -v nvidia-smi >/dev/null 2>&1; then nvidia-smi --query-gpu=name,driver_version --format=csv,noheader 2>/dev/null | sed 's/^/__GPU__=/'; fi`

// ProbeSSHClient collects lightweight OS, arch, HOME, and GPU info on an established *ssh.Client.
func ProbeSSHClient(ctx context.Context, client *ssh.Client) (nodes.ProbeSummary, error) {
	sum, _, err := ProbeSSHClientWithSudo(ctx, client, false, "")
	return sum, err
}

// ProbeSSHClientWithSudo collects host/GPU metadata on client, optionally escalating via `sudo -i`.
func ProbeSSHClientWithSudo(ctx context.Context, client *ssh.Client, sudoEnabled bool, sudoPassword string) (nodes.ProbeSummary, string, error) {
	if client == nil {
		return nodes.ProbeSummary{}, "", errors.New("nil ssh client")
	}
	sess, err := client.NewSession()
	if err != nil {
		return nodes.ProbeSummary{}, "", err
	}
	defer sess.Close()

	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr

	probeCmd := quickProbeCmd
	if sudoEnabled {
		probeCmd = WrapSudoCommand(quickProbeCmd, sudoPassword, false)
	}

	done := make(chan error, 1)
	go func() {
		done <- sess.Run(probeCmd)
	}()

	select {
	case runErr := <-done:
		if runErr != nil && stdout.Len() == 0 {
			if sudoEnabled {
				return nodes.ProbeSummary{}, "", FriendlySudoError(stderr.String(), runErr)
			}
			return nodes.ProbeSummary{}, "", fmt.Errorf("远端探测失败: %s", strings.TrimSpace(stderr.String()))
		}
	case <-ctx.Done():
		_ = sess.Close()
		return nodes.ProbeSummary{}, "", ctx.Err()
	}

	sum := nodes.ProbeSummary{
		Online:      true,
		ProbedAtSec: time.Now().Unix(),
	}
	effectiveUser := ""
	for _, rawLine := range strings.Split(strings.ReplaceAll(stdout.String(), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(line, "__WHO__="):
			effectiveUser = strings.TrimSpace(strings.TrimPrefix(line, "__WHO__="))
		case strings.HasPrefix(line, "__UID__="):
			if strings.TrimSpace(strings.TrimPrefix(line, "__UID__=")) == "0" && effectiveUser == "" {
				effectiveUser = "root"
			}
		case strings.HasPrefix(line, "__A__="):
			arch := strings.TrimSpace(strings.TrimPrefix(line, "__A__="))
			if arch == "x86_64" {
				arch = "amd64"
			}
			sum.Arch = arch
		case strings.HasPrefix(line, "__D__="):
			sum.HomeDir = strings.TrimSpace(strings.TrimPrefix(line, "__D__="))
		case strings.HasPrefix(line, "__OS__="):
			sum.OSInfo = strings.TrimSpace(strings.TrimPrefix(line, "__OS__="))
		case strings.HasPrefix(line, "__GPU__="):
			payload := strings.TrimSpace(strings.TrimPrefix(line, "__GPU__="))
			parts := strings.SplitN(payload, ",", 2)
			if len(parts) >= 1 && strings.TrimSpace(parts[0]) != "" {
				sum.GPUNames = append(sum.GPUNames, strings.TrimSpace(parts[0]))
				sum.GPUCount = len(sum.GPUNames)
			}
			if len(parts) >= 2 && sum.DriverVer == "" {
				sum.DriverVer = strings.TrimSpace(parts[1])
			}
		}
	}
	return sum, effectiveUser, nil
}

// ProbeNode establishes or reuses a pooled SSH connection to nodeKey and returns a lightweight host/GPU summary.
func (p *Pool) ProbeNode(ctx context.Context, nodeKey string) (nodes.ProbeSummary, error) {
	t0 := time.Now()
	lease, err := p.Acquire(ctx, nodeKey, false)
	if err != nil {
		return nodes.ProbeSummary{Online: false, Error: err.Error(), ProbedAtSec: time.Now().Unix()}, err
	}
	defer lease.Release()

	sudoEnabled := false
	sudoPassword := ""
	if p.store != nil {
		if nk, nkErr := nodes.ParseNodeKey(nodeKey); nkErr == nil && nk.Provider == nodes.ProviderSSH {
			if node, ok := p.store.GetSSHNode(nk.ID); ok && node.EffectiveSudoEnabled() {
				sudoEnabled = true
				sudoPassword = node.EffectiveSudoPassword()
			}
		}
	}

	sum, _, err := ProbeSSHClientWithSudo(ctx, lease.Client(), sudoEnabled, sudoPassword)
	sum.LatencyMs = time.Since(t0).Milliseconds()
	if err != nil {
		sum.Online = false
		sum.Error = err.Error()
		return sum, err
	}
	return sum, nil
}

// TestSSHConnection dials a temporary SSH connection (without storing in pool) and returns host & GPU info.
func TestSSHConnection(ctx context.Context, node config.SSHNodeConfig, store *config.Store) (*SSHTestResult, error) {
	t0 := time.Now()
	client, fp, err := dialDirectSSH(ctx, node, store, false)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	sudoEnabled := node.EffectiveSudoEnabled()
	sum, effectiveUser, err := ProbeSSHClientWithSudo(ctx, client, sudoEnabled, node.EffectiveSudoPassword())
	latency := time.Since(t0).Milliseconds()
	if err != nil {
		return nil, err
	}

	port := node.Port
	if port <= 0 {
		port = 22
	}
	user := strings.TrimSpace(node.User)
	if user == "" {
		user = "root"
	}
	if effectiveUser == "" {
		effectiveUser = user
	}
	sudoActive := sudoEnabled && effectiveUser == "root"

	msg := fmt.Sprintf("连接成功（%d ms），系统：%s", latency, sum.OSInfo)
	if sudoActive {
		msg += "，已通过 sudo -i 提权至 root"
	}
	if sum.GPUCount > 0 {
		msg += fmt.Sprintf("，GPU：%s ×%d（驱动 %s）", sum.GPUNames[0], sum.GPUCount, sum.DriverVer)
	} else {
		msg += "（未检测到 nvidia-smi）"
	}
	return &SSHTestResult{
		OK:            true,
		LatencyMs:     latency,
		Host:          node.Host,
		Port:          port,
		User:          user,
		EffectiveUser: effectiveUser,
		SudoActive:    sudoActive,
		OSInfo:        sum.OSInfo,
		Arch:          sum.Arch,
		HomeDir:       sum.HomeDir,
		GPUNames:      sum.GPUNames,
		GPUCount:      sum.GPUCount,
		DriverVer:     sum.DriverVer,
		Fingerprint:   fp,
		Message:       msg,
	}, nil
}

// InstallManagedPublicKey connects to node using its current credentials and installs the managed Ed25519 public key into ~/.ssh/authorized_keys.
func InstallManagedPublicKey(ctx context.Context, node config.SSHNodeConfig, store *config.Store) error {
	if store == nil {
		return errors.New("缺少配置存储")
	}
	if _, _, err := store.ResolveSSHSigner(true); err != nil {
		return fmt.Errorf("准备托管 Ed25519 密钥失败: %w", err)
	}
	status := store.InspectSSHKeys()
	var pubKey string
	for _, k := range status.Keys {
		if k.Path == status.ManagedPath && strings.TrimSpace(k.PublicKey) != "" {
			pubKey = strings.TrimSpace(k.PublicKey)
			break
		}
	}
	if pubKey == "" && len(status.Keys) > 0 {
		for _, k := range status.Keys {
			if k.Supported && strings.TrimSpace(k.PublicKey) != "" {
				pubKey = strings.TrimSpace(k.PublicKey)
				break
			}
		}
	}
	if pubKey == "" {
		return errors.New("未能读取到可用的公钥内容")
	}

	client, _, err := dialDirectSSH(ctx, node, store, false)
	if err != nil {
		return err
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()

	var stderr bytes.Buffer
	sess.Stderr = &stderr
	cmd := fmt.Sprintf(
		"set -e; mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys; "+
			"PUB=%s; grep -qxF \"$PUB\" ~/.ssh/authorized_keys || printf '%%s\\n' \"$PUB\" >> ~/.ssh/authorized_keys",
		shellQuote(pubKey),
	)
	if err := sess.Run(cmd); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("写入远端 authorized_keys 失败: %s", msg)
	}
	return nil
}
