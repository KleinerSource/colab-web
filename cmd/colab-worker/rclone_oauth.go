package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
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
	"strings"
	"syscall"
	"time"
)

const rcloneOAuthTmuxName = "cw_rclone_oauth"

var (
	reSafeOAuthFlowID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	reLocalAuthURL    = regexp.MustCompile(`https?://(?:127\.0\.0\.1|localhost):(\d+)/auth\?state=[^\s"'<>]+`)

	supportedRcloneOAuthTypes = map[string]bool{
		"drive":    true,
		"onedrive": true,
		"dropbox":  true,
		"box":      true,
		"pcloud":   true,
		"yandex":   true,
	}
)

type rcloneOAuthStartRequest struct {
	JasnaRoot    string `json:"jasna_root"`
	Type         string `json:"type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Scope        string `json:"scope"`
	Hostname     string `json:"hostname"`
	HTTPProxy    string `json:"http_proxy"`
	HTTPSProxy   string `json:"https_proxy"`
	NoProxy      string `json:"no_proxy"`
}

type rcloneOAuthFlowState struct {
	FlowID       string `json:"flow_id"`
	Type         string `json:"type"`
	Status       string `json:"status"` // starting | waiting | completed | failed
	AuthURL      string `json:"auth_url,omitempty"`
	LocalAuthURL string `json:"local_auth_url,omitempty"`
	Port         string `json:"port,omitempty"`
	State        string `json:"state,omitempty"`
	Token        string `json:"token,omitempty"`
	Error        string `json:"error,omitempty"`
	DaemonPID    int    `json:"daemon_pid,omitempty"`
	RclonePID    int    `json:"rclone_pid,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

type rcloneOAuthActiveRecord struct {
	FlowID    string `json:"flow_id"`
	DaemonPID int    `json:"daemon_pid,omitempty"`
	RclonePID int    `json:"rclone_pid,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func rcloneOAuthBaseDir() string {
	return filepath.Join(stateBase, "rclone-oauth")
}

func rcloneOAuthFlowDir(flowID string) (string, error) {
	id := strings.TrimSpace(flowID)
	if !reSafeOAuthFlowID.MatchString(id) {
		return "", errors.New("无效的 OAuth 会话 ID")
	}
	return filepath.Join(rcloneOAuthBaseDir(), id), nil
}

func newRandomOAuthFlowID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "rco_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("rco_%d", time.Now().UnixNano())
}

func buildRcloneAuthorizeArgs(backendType, clientID, clientSecret, scope, hostname string) []string {
	bt := strings.ToLower(strings.TrimSpace(backendType))
	cid := strings.TrimSpace(clientID)
	csec := strings.TrimSpace(clientSecret)
	sc := strings.TrimSpace(scope)
	hn := strings.TrimSpace(hostname)

	args := []string{"authorize", bt}
	if sc != "" || hn != "" {
		cfg := make(map[string]string)
		if sc != "" {
			cfg["scope"] = sc
		}
		if hn != "" {
			cfg["hostname"] = hn
		}
		if cid != "" {
			cfg["client_id"] = cid
		}
		if csec != "" {
			cfg["client_secret"] = csec
		}
		if b, err := json.Marshal(cfg); err == nil {
			args = append(args, base64.RawStdEncoding.EncodeToString(b))
		}
	} else if cid != "" && csec != "" {
		args = append(args, cid, csec)
	}
	args = append(args, "--auth-no-open-browser")
	return args
}

func parseOAuthCallbackInput(rawInput, expectedState string) (string, error) {
	s := strings.TrimSpace(rawInput)
	s = strings.Trim(s, "\"'")
	if s == "" {
		return "", errors.New("回调内容不能为空")
	}

	var q url.Values
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("无法解析回调网址: %w", err)
		}
		q = u.Query()
	case strings.Contains(s, "?"):
		idx := strings.IndexByte(s, '?')
		parsed, err := url.ParseQuery(strings.TrimSpace(s[idx+1:]))
		if err != nil {
			return "", fmt.Errorf("无法解析回调查询参数: %w", err)
		}
		q = parsed
	case strings.Contains(s, "code=") || strings.Contains(s, "error="):
		cleaned := strings.TrimLeft(s, "?&")
		parsed, err := url.ParseQuery(cleaned)
		if err != nil {
			return "", fmt.Errorf("无法解析授权响应参数: %w", err)
		}
		q = parsed
	default:
		q = url.Values{}
		q.Set("code", s)
	}

	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		if desc != "" {
			return "", fmt.Errorf("云盘官方授权未通过 (%s): %s", oauthErr, desc)
		}
		return "", fmt.Errorf("云盘官方授权未通过 (%s)", oauthErr)
	}

	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		return "", errors.New("回调网址中未包含授权码 (code)，请确认复制了跳转后的完整地址栏 URL（包含 ?code=...）")
	}
	if strings.TrimSpace(q.Get("state")) == "" && strings.TrimSpace(expectedState) != "" {
		q.Set("state", strings.TrimSpace(expectedState))
	}
	return q.Encode(), nil
}

func extractOAuthTokenFromAuthorizeOutput(raw string) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")

	var compactValidTokenJSON func(candidate string) string
	compactValidTokenJSON = func(candidate string) string {
		trimmed := strings.TrimSpace(candidate)
		if !strings.HasPrefix(trimmed, "{") {
			return ""
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return ""
		}
		if _, hasAccess := obj["access_token"]; !hasAccess {
			if _, hasRefresh := obj["refresh_token"]; !hasRefresh {
				if rawTok, hasTok := obj["token"]; hasTok {
					switch tv := rawTok.(type) {
					case string:
						return compactValidTokenJSON(tv)
					case map[string]any:
						if b, err := json.Marshal(tv); err == nil {
							return compactValidTokenJSON(string(b))
						}
					}
				}
				return ""
			}
		}
		b, err := json.Marshal(obj)
		if err != nil {
			return ""
		}
		return string(b)
	}

	b64Encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}

	extractCandidateToken := func(candidate string) string {
		if tok := compactValidTokenJSON(candidate); tok != "" {
			return tok
		}
		stripped := strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n':
				return -1
			default:
				return r
			}
		}, candidate)
		if len(stripped) < 16 {
			return ""
		}
		for _, enc := range b64Encodings {
			decoded, err := enc.DecodeString(stripped)
			if err != nil || len(decoded) == 0 {
				continue
			}
			if tok := compactValidTokenJSON(string(decoded)); tok != "" {
				return tok
			}
		}
		return ""
	}

	const startMarker = "Paste the following into your remote machine --->"
	const endMarker = "<---End paste"
	if sIdx := strings.Index(normalized, startMarker); sIdx >= 0 {
		after := normalized[sIdx+len(startMarker):]
		if eIdx := strings.Index(after, endMarker); eIdx >= 0 {
			if tok := extractCandidateToken(after[:eIdx]); tok != "" {
				return tok
			}
		}
		if tok := extractCandidateToken(after); tok != "" {
			return tok
		}
		for _, line := range strings.Split(after, "\n") {
			if tok := extractCandidateToken(line); tok != "" {
				return tok
			}
		}
	}

	for _, line := range strings.Split(normalized, "\n") {
		if tok := extractCandidateToken(line); tok != "" {
			return tok
		}
	}
	return ""
}

func newDirectLoopbackClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func fetchLocalAuthRedirectURL(localAuthURL string) (string, error) {
	client := newDirectLoopbackClient(10 * time.Second)
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			time.Sleep(120 * time.Millisecond)
		}
		req, err := http.NewRequest(http.MethodGet, localAuthURL, nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
			return loc, nil
		}
		lastErr = fmt.Errorf("本地 OAuth 跳转响应异常 (HTTP %d)", resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = errors.New("未能获取官方 OAuth 跳转链接")
	}
	return "", lastErr
}

func detectOneDriveDriveFields(tokenJSON, httpProxy, httpsProxy, noProxy string) map[string]string {
	var parsed struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(tokenJSON), &parsed); err != nil || strings.TrimSpace(parsed.AccessToken) == "" {
		return nil
	}
	client := newRcloneHTTPClient(httpProxy, httpsProxy, noProxy, 8*time.Second)
	req, err := http.NewRequest(http.MethodGet, "https://graph.microsoft.com/v1.0/me/drive", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+parsed.AccessToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var driveInfo struct {
		ID        string `json:"id"`
		DriveType string `json:"driveType"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&driveInfo); err != nil {
		return nil
	}
	out := make(map[string]string)
	if strings.TrimSpace(driveInfo.ID) != "" {
		out["drive_id"] = strings.TrimSpace(driveInfo.ID)
	}
	if strings.TrimSpace(driveInfo.DriveType) != "" {
		out["drive_type"] = strings.TrimSpace(driveInfo.DriveType)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func stopOAuthPIDs(daemonPID, rclonePID int) {
	killOne := func(pid int) {
		if pid <= 1 || pid == os.Getpid() {
			return
		}
		_ = killProcessGroup(pid, syscall.SIGKILL)
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	}
	killOne(rclonePID)
	killOne(daemonPID)
}

func stopAnyActiveRcloneOAuth() {
	if hasCmd("tmux") && tmuxAlive(rcloneOAuthTmuxName) {
		_ = exec.Command("tmux", "kill-session", "-t", "="+rcloneOAuthTmuxName).Run()
	}
	activePath := filepath.Join(rcloneOAuthBaseDir(), "active.json")
	var active rcloneOAuthActiveRecord
	if err := loadJSON(activePath, &active); err == nil {
		stopOAuthPIDs(active.DaemonPID, active.RclonePID)
		if active.FlowID != "" {
			if dir, err := rcloneOAuthFlowDir(active.FlowID); err == nil {
				_ = os.RemoveAll(dir)
			}
		}
		_ = os.Remove(activePath)
	}
	time.Sleep(200 * time.Millisecond)
}

func cmdRcloneOAuthStart() error {
	var req rcloneOAuthStartRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 OAuth 启动参数失败: %w", err)
	}
	rtype := strings.ToLower(strings.TrimSpace(req.Type))
	if !supportedRcloneOAuthTypes[rtype] {
		return fmt.Errorf("不支持交互式 OAuth 的网盘类型: %q", req.Type)
	}
	req.Type = rtype
	resolvedRoot := resolveJasnaRoot(req.JasnaRoot)
	req.JasnaRoot = resolvedRoot

	if _, _, err := ensureRcloneInstalled(resolvedRoot, "", req.HTTPProxy, req.HTTPSProxy, req.NoProxy, nil); err != nil {
		return err
	}

	stopAnyActiveRcloneOAuth()

	flowID := newRandomOAuthFlowID()
	flowDir, err := rcloneOAuthFlowDir(flowID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(flowDir, 0o700); err != nil {
		return fmt.Errorf("创建 OAuth 临时目录失败: %w", err)
	}

	if err := saveJSONAtomic(filepath.Join(flowDir, "req.json"), req); err != nil {
		return fmt.Errorf("写入 OAuth 请求参数失败: %w", err)
	}
	initState := rcloneOAuthFlowState{
		FlowID:    flowID,
		Type:      rtype,
		Status:    "starting",
		CreatedAt: utcNow(),
		UpdatedAt: utcNow(),
	}
	statePath := filepath.Join(flowDir, "state.json")
	if err := saveJSONAtomic(statePath, initState); err != nil {
		return fmt.Errorf("初始化 OAuth 状态文件失败: %w", err)
	}

	logPath := filepath.Join(flowDir, "oauth.log")
	launched := false
	if hasCmd("tmux") {
		if err := launchTmux(rcloneOAuthTmuxName, 2000, nil, selfExePath(), "rclone-oauth-daemon", "--id", flowID); err == nil {
			launched = true
		}
	}
	if !launched {
		if _, err := launchDetachedWorker(logPath, "rclone-oauth-daemon", "--id", flowID); err != nil {
			_ = os.RemoveAll(flowDir)
			return fmt.Errorf("启动节点 OAuth 守护进程失败: %w", err)
		}
	}

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var st rcloneOAuthFlowState
		if err := loadJSON(statePath, &st); err == nil {
			if st.Status == "waiting" && strings.TrimSpace(st.AuthURL) != "" {
				out, _ := json.Marshal(map[string]any{
					"ok":             true,
					"flow_id":        st.FlowID,
					"type":           st.Type,
					"auth_url":       st.AuthURL,
					"local_auth_url": st.LocalAuthURL,
					"state":          st.State,
					"expires_in_sec": 300,
				})
				fmt.Println(string(out))
				return nil
			}
			if st.Status == "failed" {
				errMsg := strings.TrimSpace(st.Error)
				if errMsg == "" {
					errMsg = "rclone authorize 进程异常退出"
				}
				return errors.New(errMsg)
			}
		}
		time.Sleep(150 * time.Millisecond)
	}

	logTail := ""
	if rawLog, err := os.ReadFile(logPath); err == nil {
		logTail = truncateStr(strings.TrimSpace(string(rawLog)), 400)
	}
	stopAnyActiveRcloneOAuth()
	if logTail != "" {
		return fmt.Errorf("等待生成官方授权链接超时：%s", logTail)
	}
	return errors.New("等待节点 rclone 生成官方授权链接超时，请重试")
}

func cmdRcloneOAuthDaemon(args []string) error {
	ignoreSIGHUP()

	flowID := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--id" && i+1 < len(args) {
			flowID = strings.TrimSpace(args[i+1])
			i++
		}
	}
	flowDir, err := rcloneOAuthFlowDir(flowID)
	if err != nil {
		return err
	}
	logFile, _ := os.OpenFile(filepath.Join(flowDir, "oauth.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if logFile != nil {
		defer logFile.Close()
	}
	writeLog := func(s string) {
		if logFile != nil {
			_, _ = logFile.WriteString(s)
		}
	}

	var req rcloneOAuthStartRequest
	if err := loadJSON(filepath.Join(flowDir, "req.json"), &req); err != nil {
		writeLog(fmt.Sprintf("load req failed: %v\n", err))
		return fmt.Errorf("读取 OAuth 请求参数失败: %w", err)
	}

	statePath := filepath.Join(flowDir, "state.json")
	activePath := filepath.Join(rcloneOAuthBaseDir(), "active.json")
	defer func() {
		var cur rcloneOAuthActiveRecord
		if loadJSON(activePath, &cur) == nil && cur.FlowID == flowID {
			_ = os.Remove(activePath)
		}
	}()
	st := rcloneOAuthFlowState{
		FlowID:    flowID,
		Type:      req.Type,
		Status:    "starting",
		DaemonPID: os.Getpid(),
		CreatedAt: utcNow(),
		UpdatedAt: utcNow(),
	}
	_ = saveJSONAtomic(statePath, st)
	_ = saveJSONAtomic(activePath, rcloneOAuthActiveRecord{
		FlowID:    flowID,
		DaemonPID: os.Getpid(),
		UpdatedAt: utcNow(),
	})

	rcloneBin := resolveRcloneBin(req.JasnaRoot)
	if rcloneBin == "" {
		st.Status = "failed"
		st.Error = "未找到 rclone 可执行文件"
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(statePath, st)
		writeLog(st.Error + "\n")
		return errors.New(st.Error)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	cmdArgs := buildRcloneAuthorizeArgs(req.Type, req.ClientID, req.ClientSecret, req.Scope, req.Hostname)
	cmd := exec.CommandContext(ctx, rcloneBin, cmdArgs...)
	configureProcessGroupKill(cmd)
	cmd.Env = append(buildProxyEnv(req.HTTPProxy, req.HTTPSProxy, req.NoProxy), "RCLONE_CONFIG=/dev/null")

	// Keep an open stdin pipe so rclone authorize never sees premature stdin EOF in tmux/detached shells.
	inR, inW, pipeErr := os.Pipe()
	if pipeErr == nil {
		cmd.Stdin = inR
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		if inR != nil {
			_ = inR.Close()
		}
		if inW != nil {
			_ = inW.Close()
		}
		st.Status = "failed"
		st.Error = err.Error()
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(statePath, st)
		return err
	}
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		if inR != nil {
			_ = inR.Close()
		}
		if inW != nil {
			_ = inW.Close()
		}
		st.Status = "failed"
		st.Error = fmt.Sprintf("启动 rclone authorize 失败: %v", err)
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(statePath, st)
		writeLog(st.Error + "\n")
		return err
	}
	_ = pw.Close()
	if inR != nil {
		_ = inR.Close()
	}

	rclonePID := 0
	if cmd.Process != nil {
		rclonePID = cmd.Process.Pid
	}
	st.RclonePID = rclonePID
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(statePath, st)
	_ = saveJSONAtomic(activePath, rcloneOAuthActiveRecord{
		FlowID:    flowID,
		DaemonPID: os.Getpid(),
		RclonePID: rclonePID,
		UpdatedAt: utcNow(),
	})

	var allBuf bytes.Buffer
	reader := bufio.NewReader(pr)
	resolvedAuth := false
	for {
		line, readErr := reader.ReadString('\n')
		if line != "" {
			allBuf.WriteString(line)
			writeLog(line)
			fmt.Print(line)
			if !resolvedAuth {
				if m := reLocalAuthURL.FindStringSubmatch(line); len(m) >= 2 {
					localURL := m[0]
					port := m[1]
					if port == "" {
						port = "53682"
					}
					var authState string
					if lu, uErr := url.Parse(localURL); uErr == nil {
						authState = lu.Query().Get("state")
					}
					authURL, redirErr := fetchLocalAuthRedirectURL(localURL)
					if redirErr == nil && authURL != "" {
						resolvedAuth = true
						st.Status = "waiting"
						st.AuthURL = authURL
						st.LocalAuthURL = localURL
						st.Port = port
						st.State = authState
						st.UpdatedAt = utcNow()
						_ = saveJSONAtomic(statePath, st)
					} else if redirErr != nil {
						resolvedAuth = true
						st.Status = "failed"
						st.Error = fmt.Sprintf("读取本地授权跳转地址失败: %v", redirErr)
						st.UpdatedAt = utcNow()
						_ = saveJSONAtomic(statePath, st)
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	_ = pr.Close()
	waitErr := cmd.Wait()
	if inW != nil {
		_ = inW.Close()
	}

	allText := allBuf.String()
	if tok := extractOAuthTokenFromAuthorizeOutput(allText); tok != "" {
		st.Status = "completed"
		st.Token = tok
		st.Error = ""
		st.UpdatedAt = utcNow()
		_ = saveJSONAtomic(statePath, st)
		return nil
	}

	errDetail := truncateStr(strings.TrimSpace(allText), 600)
	if errDetail == "" && waitErr != nil {
		errDetail = waitErr.Error()
	}
	if errDetail == "" {
		errDetail = "rclone authorize 未输出有效 OAuth Token"
	}
	writeLog("rclone authorize exited without token: " + errDetail + "\n")
	st.Status = "failed"
	st.Error = errDetail
	st.UpdatedAt = utcNow()
	_ = saveJSONAtomic(statePath, st)
	return errors.New(errDetail)
}

func cmdRcloneOAuthComplete() error {
	var req struct {
		JasnaRoot   string `json:"jasna_root"`
		FlowID      string `json:"flow_id"`
		CallbackURL string `json:"callback_url"`
		HTTPProxy   string `json:"http_proxy"`
		HTTPSProxy  string `json:"https_proxy"`
		NoProxy     string `json:"no_proxy"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析 OAuth 完成参数失败: %w", err)
	}
	flowDir, err := rcloneOAuthFlowDir(req.FlowID)
	if err != nil {
		return err
	}
	statePath := filepath.Join(flowDir, "state.json")
	var st rcloneOAuthFlowState
	if err := loadJSON(statePath, &st); err != nil {
		return errors.New("授权会话已失效或已过期，请重新点击「获取授权链接」")
	}

	if st.Status == "failed" {
		msg := strings.TrimSpace(st.Error)
		if msg == "" {
			msg = "节点 rclone 授权守护进程已退出，请点击「重新获取」重新发起授权"
		}
		return errors.New(msg)
	}

	if st.Status != "completed" {
		if cbRaw := strings.TrimSpace(req.CallbackURL); cbRaw != "" {
			query, err := parseOAuthCallbackInput(cbRaw, st.State)
			if err != nil {
				return err
			}
			port := strings.TrimSpace(st.Port)
			if port == "" {
				port = "53682"
			}
			loopbackTarget := fmt.Sprintf("http://127.0.0.1:%s/?%s", port, query)
			client := newDirectLoopbackClient(20 * time.Second)
			cbReq, err := http.NewRequest(http.MethodGet, loopbackTarget, nil)
			if err != nil {
				return fmt.Errorf("构造本地回调请求失败: %w", err)
			}
			resp, err := client.Do(cbReq)
			if err != nil {
				var latest rcloneOAuthFlowState
				if loadJSON(statePath, &latest) == nil {
					if latest.Status == "completed" && strings.TrimSpace(latest.Token) != "" {
						st = latest
						goto doneCheck
					}
					if latest.Status == "failed" && strings.TrimSpace(latest.Error) != "" {
						return fmt.Errorf("节点 rclone 授权守护进程已提前退出（请点击「重新获取」）：%s", strings.TrimSpace(latest.Error))
					}
				}
				logTail := ""
				if rawLog, rErr := os.ReadFile(filepath.Join(flowDir, "oauth.log")); rErr == nil {
					logTail = truncateStr(strings.TrimSpace(string(rawLog)), 300)
				}
				if logTail != "" {
					return fmt.Errorf("节点本地 OAuth 监听已关闭或超时（请点击「重新获取」重试）：%v；日志: %s", err, logTail)
				}
				return fmt.Errorf("节点本地 OAuth 监听 (127.0.0.1:%s) 未运行或已超时退出，请点击「重新获取」再试: %w", port, err)
			}
			bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
			_ = resp.Body.Close()
			if resp.StatusCode >= 400 {
				return fmt.Errorf("rclone 授权回调返回异常 (HTTP %d): %s", resp.StatusCode, truncateStr(strings.TrimSpace(string(bodyBytes)), 300))
			}
		}

		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) {
			if lErr := loadJSON(statePath, &st); lErr == nil {
				if st.Status == "completed" && strings.TrimSpace(st.Token) != "" {
					break
				}
				if st.Status == "failed" {
					msg := strings.TrimSpace(st.Error)
					if msg == "" {
						msg = "rclone 换取 OAuth Token 失败"
					}
					return errors.New(msg)
				}
			}
			time.Sleep(150 * time.Millisecond)
		}
	}

	doneCheck:
	if st.Status != "completed" || strings.TrimSpace(st.Token) == "" {
		if strings.TrimSpace(req.CallbackURL) == "" {
			return errors.New("尚未收到授权回调，请先在浏览器完成登录，再复制地址栏跳转后的完整网址粘贴到输入框中")
		}
		return errors.New("等待节点换取 OAuth Token 超时，请重新获取授权链接并完成授权")
	}

	var detected map[string]string
	if strings.EqualFold(st.Type, "onedrive") {
		detected = detectOneDriveDriveFields(st.Token, req.HTTPProxy, req.HTTPSProxy, req.NoProxy)
	}

	_ = os.RemoveAll(flowDir)
	_ = os.Remove(filepath.Join(rcloneOAuthBaseDir(), "active.json"))

	out, _ := json.Marshal(map[string]any{
		"ok":              true,
		"token":           st.Token,
		"detected_fields": detected,
	})
	fmt.Println(string(out))
	return nil
}

func cmdRcloneOAuthCancel() error {
	var req struct {
		FlowID string `json:"flow_id"`
	}
	_ = json.NewDecoder(os.Stdin).Decode(&req)
	if id := strings.TrimSpace(req.FlowID); id != "" {
		if flowDir, err := rcloneOAuthFlowDir(id); err == nil {
			var st rcloneOAuthFlowState
			if loadJSON(filepath.Join(flowDir, "state.json"), &st) == nil {
				stopOAuthPIDs(st.DaemonPID, st.RclonePID)
			}
			_ = os.RemoveAll(flowDir)
		}
	}
	stopAnyActiveRcloneOAuth()
	fmt.Println(`{"ok":true}`)
	return nil
}
