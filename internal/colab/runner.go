package colab

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/config"
)

// RunOptions configures a single colab CLI invocation.
type RunOptions struct {
	AccountID    string
	Stdin        io.Reader
	WorkDir      string
	ExtraArgs    []string
	IgnoreState  bool
	EnvOverrides map[string]string
	DetachTTY    bool
}

func mergeSubprocessEnv(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return base
	}
	stripUpper := make(map[string]struct{}, len(overrides))
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		clean := strings.TrimSpace(k)
		if clean == "" {
			continue
		}
		stripUpper[strings.ToUpper(clean)] = struct{}{}
		keys = append(keys, clean)
	}
	if len(keys) == 0 {
		return base
	}
	sort.Strings(keys)

	out := make([]string, 0, len(base)+len(keys))
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, stripped := stripUpper[strings.ToUpper(k)]; stripped {
			continue
		}
		out = append(out, entry)
	}
	for _, k := range keys {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

// StreamCallback receives each line produced on stdout or stderr.
type StreamCallback func(stream string, line string)

// RunResult contains the captured output of a completed CLI command.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Runner abstracts executing the `colab` CLI for easy mocking in tests.
type Runner interface {
	Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error)
	RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error)
	BuildCommandArgs(args ...string) []string
	BuildCommandArgsForAccount(accountID string, args ...string) []string
}

// ExecRunner executes the real `colab` binary via os/exec.
type ExecRunner struct {
	store *config.Store
}

// NewExecRunner creates a Runner backed by config.Store.
func NewExecRunner(store *config.Store) *ExecRunner {
	return &ExecRunner{store: store}
}

// BuildCommandArgs prepends global CLI flags (--auth, -c, --config) for the default account.
func (r *ExecRunner) BuildCommandArgs(args ...string) []string {
	return r.BuildCommandArgsForAccount("", args...)
}

// BuildCommandArgsForAccount prepends account-scoped global CLI flags (--auth, -c, --config) before subcommand args.
func (r *ExecRunner) BuildCommandArgsForAccount(accountID string, args ...string) []string {
	cfg := r.store.Get()
	acc := r.store.ResolveAccount(accountID)
	global := make([]string, 0, 6)
	authMode := r.store.ResolveAccountAuthMode(acc.ID)
	if authMode != "" {
		global = append(global, "--auth="+authMode)
	}
	if acc.AuthType == config.AuthTypeSystemDefault {
		if cfg.OAuthConfigPath != "" {
			global = append(global, "-c", config.ExpandPath(cfg.OAuthConfigPath))
		}
		if cfg.SessionConfigPath != "" {
			global = append(global, "--config", config.ExpandPath(cfg.SessionConfigPath))
		}
	} else {
		if sessPath := r.store.ResolveAccountSessionFilePath(acc.ID); sessPath != "" {
			global = append(global, "--config", sessPath)
		}
	}
	return append(global, args...)
}

func (r *ExecRunner) validateSafeArgs(args []string) error {
	return r.validateSafeArgsForAccount("", args)
}

func (r *ExecRunner) validateSafeArgsForAccount(accountID string, args []string) error {
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "ssh":
		var sessionName string
		for i := 1; i < len(args); i++ {
			arg := args[i]
			if arg == "--" {
				break
			}
			if arg == "--rm" {
				return errors.New("已禁止使用 colab ssh --rm（禁止自动释放设备）")
			}
			switch {
			case arg == "-s" || arg == "--session":
				if i+1 < len(args) {
					sessionName = args[i+1]
					i++
				}
			case strings.HasPrefix(arg, "--session="):
				sessionName = strings.TrimPrefix(arg, "--session=")
			}
		}
		if strings.TrimSpace(sessionName) == "" {
			return errors.New("已禁止无会话名称调用 colab ssh（防止自动创建默认 CPU 设备）")
		}
		if !HasLocalSession(r.store.ResolveAccountSessionFilePath(accountID), sessionName) {
			return fmt.Errorf("会话 %q 不存在于本地活跃列表，已禁止调用 colab ssh（防止自动创建默认 CPU 设备）；请先在“设备管理”中手动创建设备", sessionName)
		}
	case "run":
		return errors.New("已禁止调用 colab run（一次性任务功能已移除）")
	}
	return nil
}

func (r *ExecRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if err := r.validateSafeArgsForAccount(opts.AccountID, args); err != nil {
		return RunResult{ExitCode: -1}, &CLIError{
			Command:  "colab " + strings.Join(args, " "),
			ExitCode: -1,
			Hint:     err.Error(),
			Err:      err,
		}
	}

	bin, err := r.store.ResolveColabBin()
	if err != nil {
		return RunResult{ExitCode: -1}, &CLIError{
			Command:  "colab " + strings.Join(args, " "),
			ExitCode: -1,
			Hint:     "未找到 colab 可执行文件，请在“系统设置”中检查或指定 colab 路径（可通过 uv tool install google-colab-cli 安装）。",
			Err:      err,
		}
	}

	fullArgs := r.BuildCommandArgsForAccount(opts.AccountID, args...)
	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	cmd.WaitDelay = 3 * time.Second
	configureSubprocessCancel(cmd)
	if opts.DetachTTY {
		detachSubprocessTTY(cmd)
	}
	cmd.Env = mergeSubprocessEnv(r.store.BuildSubprocessEnvForAccount(opts.AccountID), opts.EnvOverrides)
	if opts.WorkDir != "" {
		cmd.Dir = opts.WorkDir
	}
	if opts.Stdin != nil {
		cmd.Stdin = opts.Stdin
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	res := RunResult{
		Stdout: strings.ReplaceAll(stdout.String(), "\r\n", "\n"),
		Stderr: strings.ReplaceAll(stderr.String(), "\r\n", "\n"),
	}

	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = -1
		}
		hint := TranslateError(res.Stderr, res.Stdout, res.ExitCode)
		return res, &CLIError{
			Command:  "colab " + strings.Join(args, " "),
			ExitCode: res.ExitCode,
			Stdout:   strings.TrimSpace(res.Stdout),
			Stderr:   strings.TrimSpace(res.Stderr),
			Hint:     hint,
			Err:      runErr,
		}
	}
	return res, nil
}

func (r *ExecRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	if err := r.validateSafeArgsForAccount(opts.AccountID, args); err != nil {
		return RunResult{ExitCode: -1}, &CLIError{
			Command:  "colab " + strings.Join(args, " "),
			ExitCode: -1,
			Hint:     err.Error(),
			Err:      err,
		}
	}

	bin, err := r.store.ResolveColabBin()
	if err != nil {
		return RunResult{ExitCode: -1}, &CLIError{
			Command:  "colab " + strings.Join(args, " "),
			ExitCode: -1,
			Hint:     "未找到 colab 可执行文件，请在“系统设置”中检查或指定 colab 路径。",
			Err:      err,
		}
	}

	fullArgs := r.BuildCommandArgsForAccount(opts.AccountID, args...)
	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	cmd.WaitDelay = 3 * time.Second
	configureSubprocessCancel(cmd)
	if opts.DetachTTY {
		detachSubprocessTTY(cmd)
	}
	cmd.Env = mergeSubprocessEnv(r.store.BuildSubprocessEnvForAccount(opts.AccountID), opts.EnvOverrides)
	if opts.WorkDir != "" {
		cmd.Dir = opts.WorkDir
	}
	if opts.Stdin != nil {
		cmd.Stdin = opts.Stdin
	}

	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	cmd.Stdout = outW
	cmd.Stderr = errW

	if err := cmd.Start(); err != nil {
		_ = outW.Close()
		_ = errW.Close()
		_ = outR.Close()
		_ = errR.Close()
		return RunResult{ExitCode: -1}, err
	}

	var outBuf, errBuf bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)

	readPipe := func(streamName string, rc io.ReadCloser, buf *bytes.Buffer) {
		defer wg.Done()
		defer rc.Close()
		scanner := bufio.NewScanner(rc)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			buf.WriteString(line)
			buf.WriteByte('\n')
			if onLine != nil {
				onLine(streamName, line)
			}
		}
	}

	go readPipe("stdout", outR, &outBuf)
	go readPipe("stderr", errR, &errBuf)

	waitErr := cmd.Wait()
	_ = outW.Close()
	_ = errW.Close()
	wg.Wait()

	res := RunResult{
		Stdout: outBuf.String(),
		Stderr: errBuf.String(),
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = -1
		}
		return res, &CLIError{
			Command:  "colab " + strings.Join(args, " "),
			ExitCode: res.ExitCode,
			Stdout:   strings.TrimSpace(res.Stdout),
			Stderr:   strings.TrimSpace(res.Stderr),
			Hint:     TranslateError(res.Stderr, res.Stdout, res.ExitCode),
			Err:      waitErr,
		}
	}
	return res, nil
}

// TranslateError maps common Colab CLI errors to actionable Chinese hints.
func TranslateError(stderr, stdout string, exitCode int) string {
	combined := strings.ToLower(stderr + "\n" + stdout)
	switch {
	case strings.Contains(combined, "websocketproxyexception") || strings.Contains(combined, "failed connect via proxy"):
		return "WebSocket 代理隧道握手失败：请检查上游代理是否在线、认证信息是否正确，或尝试切换代理节点后重试。"
	case strings.Contains(combined, "websocketconnectionclosedexception"):
		return "Colab WebSocket 通道连接中断：请检查本地代理是否稳定可达 Google Colab，或在设备管理中确认实例仍在线后重试。"
	case strings.Contains(combined, "503") || strings.Contains(combined, "service unavailable") || strings.Contains(combined, "temporarily unavailable"):
		return "服务端资源紧张或暂不可用 (HTTP 503 Service Unavailable)：Colab 算力池繁忙，建议保持自动重试继续排队申请。"
	case strings.Contains(combined, "502") || strings.Contains(combined, "504") || strings.Contains(combined, "bad gateway") || strings.Contains(combined, "gateway timeout"):
		return "Colab 网关暂时不可用 (502/504)：服务端短暂波动，可稍后自动重试。"
	case strings.Contains(combined, "412") || strings.Contains(combined, "allocation refused") || strings.Contains(combined, "precondition failed") || strings.Contains(combined, "too many active"):
		return "分配被拒绝 (HTTP 412)：当前账号活跃会话数或配额已达上限，已自动停止获取。请先停止闲置设备或切换其他账号/型号后再试。"
	case strings.Contains(combined, "backend rejected accelerator") || (strings.Contains(combined, "400") && strings.Contains(combined, "accelerator")):
		return "无该加速器配额或权限 (HTTP 400)：当前账号无法分配所选 GPU/TPU，请改用 T4 或 CPU 运行时。"
	case strings.Contains(combined, "runtime-proxy token") || strings.Contains(combined, "/colab/ssh"):
		switch {
		case strings.Contains(combined, "403"):
			return "Colab 运行时 SSH 通道被拒绝 (HTTP 403)：当前实例的 runtime-proxy token 无 SSH 权限，请改用 exec 通道或重建实例。"
		case strings.Contains(combined, "401"):
			return "Colab 运行时 SSH 令牌已失效 (HTTP 401)：该会话的 runtime-proxy token 已过期，请刷新设备或重建实例。"
		case strings.Contains(combined, "404"):
			return "当前 Colab 实例未开启 SSH 端点 (HTTP 404)：请改用 exec 通道或重新创建实例。"
		default:
			return "Colab 运行时 SSH 通道异常：请改用 exec 通道或检查会话状态。"
		}
	case strings.Contains(combined, "401") || strings.Contains(combined, "403") || strings.Contains(combined, "invalid_token"):
		return "身份凭据无效或权限 Scope 缺失 (401/403)：请在仪表盘查看“身份诊断”，或检查是否需要配置代理 / 重新登录。"
	case strings.Contains(combined, "session not found") || strings.Contains(combined, "404"):
		return "会话在服务端已不存在或已被回收 (404)：请刷新设备列表后重新创建设备。"
	case strings.Contains(combined, "429") || strings.Contains(combined, "already-active-session"):
		return "并发 SSH 会话数已达上限 (429)：请关闭其他占用的 Web 终端或 IDE 连接后重试。"
	case strings.Contains(combined, "urlopen error") || strings.Contains(combined, "connection") && strings.Contains(combined, "closed"):
		return "请求 Google 认证或后端超时/连接中断：若处于受限网络环境，请在“系统设置”中配置 HTTP/HTTPS 代理。"
	case strings.Contains(combined, "unsupported key type"):
		return "SSH 密钥类型不受支持（Colab 拒绝 RSA 密钥）：请在设置中一键生成 Ed25519 密钥。"
	case strings.Contains(combined, "timed out") || strings.Contains(combined, "timeout"):
		return fmt.Sprintf("命令执行超时（退出码 %d）：可在执行参数中调大 Timeout 或设为 0 表示不限制。", exitCode)
	default:
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		return msg
	}
}

// IsProvisionQuotaLimitError reports whether err is a Colab HTTP 412 / session-limit / precondition-failed refusal.
func IsProvisionQuotaLimitError(err error) bool {
	if err == nil {
		return false
	}
	var combined string
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		combined = strings.ToLower(cliErr.Stderr + "\n" + cliErr.Stdout + "\n" + cliErr.Hint)
	} else {
		combined = strings.ToLower(err.Error())
	}
	return strings.Contains(combined, "412") ||
		strings.Contains(combined, "allocation refused") ||
		strings.Contains(combined, "precondition failed") ||
		strings.Contains(combined, "too many active")
}

// IsRetryableProvisionError determines whether a `colab new` failure should be retried
// automatically (true for 503 Service Unavailable, 502/504/429, network errors)
// vs. failing fast (missing colab binary, 412 active-session/quota limits, 401/403 auth/scope errors, invalid CLI flags).
func IsRetryableProvisionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return false
	}
	if IsProvisionQuotaLimitError(err) {
		return false
	}
	var combined string
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		combined = strings.ToLower(cliErr.Stderr + "\n" + cliErr.Stdout + "\n" + cliErr.Hint)
	} else {
		combined = strings.ToLower(err.Error())
	}

	var filteredLines []string
	for _, line := range strings.Split(combined, "\n") {
		if strings.Contains(line, "not all requested scopes were granted by the authorization server") &&
			!strings.Contains(line, "refresherror") &&
			!strings.Contains(line, "failed to refresh") {
			continue
		}
		filteredLines = append(filteredLines, line)
	}
	filtered := strings.Join(filteredLines, "\n")

	nonRetryable := []string{
		"未找到 colab 可执行文件",
		"401",
		"403",
		"invalid_token",
		"unauthenticated",
		"failed to refresh credentials",
		"refresherror",
		"no valid default credentials found",
		"missing scope",
		"no such option",
		"unsupported value",
		"usage: colab",
	}
	for _, pat := range nonRetryable {
		if strings.Contains(filtered, pat) {
			return false
		}
	}
	return true
}
