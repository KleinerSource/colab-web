package colab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/config"
)

// DriveMountState tracks an interactive or automatic `colab drivemount` execution on a session VM.
type DriveMountState struct {
	ID             string `json:"id"`
	Session        string `json:"session"`
	MountPath      string `json:"mount_path"`
	Stage          string `json:"stage"` // idle | starting | awaiting_auth | mounting | succeeded | failed | cancelled
	AuthURL        string `json:"auth_url,omitempty"`
	AuthProbeError string `json:"auth_probe_error,omitempty"`
	Output         string `json:"output,omitempty"`
	Error          string `json:"error,omitempty"`
	Mounted        bool   `json:"mounted"`
	UpdatedAt      string `json:"updated_at"`
}

const (
	defaultDriveMountStartingTimeout = 90 * time.Second
	defaultDriveMountMountingTimeout = 120 * time.Second
	driveMountRunningMarker          = "automation(drivemount)"
)

type activeDriveMount struct {
	mu                sync.Mutex
	state             DriveMountState
	cancel            context.CancelFunc
	stdinW            *io.PipeWriter
	confirmed         bool
	sawAuthPrompt     bool
	manualCancelled   bool
	timedOutReason    string
	authReadyCh       chan struct{}
	probeTriggerCh    chan struct{}
	endpoint          string
	startedAt         time.Time
	mountingStartedAt time.Time
	deadline          time.Time
	done              chan struct{}
}

var reDriveAuthURL = regexp.MustCompile(`https://[^\s"'<>]+`)

func newDriveMountID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "dm_" + hex.EncodeToString(b[:])
}

func (m *activeDriveMount) snapshot() DriveMountState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *activeDriveMount) isExpired() bool {
	m.mu.Lock()
	dl := m.deadline
	m.mu.Unlock()
	return !dl.IsZero() && time.Now().After(dl)
}

func (m *activeDriveMount) isConfirmed() bool {
	m.mu.Lock()
	c := m.confirmed
	m.mu.Unlock()
	return c
}

// triggerConfirm writes a newline to the awaiting `colab drivemount` stdin pipe once.
// It returns (state, didSend, err) and is safe for concurrent manual + automatic triggers.
func (m *activeDriveMount) triggerConfirm() (DriveMountState, bool, error) {
	m.mu.Lock()
	st := m.state
	w := m.stdinW
	if st.Stage == "succeeded" || st.Stage == "failed" || st.Stage == "cancelled" || w == nil {
		m.mu.Unlock()
		return st, false, errors.New("挂载流程已结束或当前无需确认，请查看最新状态")
	}
	if m.confirmed {
		m.mu.Unlock()
		return st, false, nil
	}
	m.confirmed = true
	m.state.Stage = "mounting"
	m.state.AuthProbeError = ""
	if m.mountingStartedAt.IsZero() {
		m.mountingStartedAt = time.Now()
	}
	m.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	out := m.state
	m.mu.Unlock()

	go func() {
		_, _ = io.WriteString(w, "\n")
	}()
	return out, true, nil
}

func (m *activeDriveMount) appendLine(line string) {
	clean := strings.TrimSpace(line)
	if clean == "" {
		return
	}
	low := strings.ToLower(clean)

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state.Output != "" {
		m.state.Output += "\n" + clean
	} else {
		m.state.Output = clean
	}
	if len(m.state.Output) > 4000 {
		m.state.Output = m.state.Output[len(m.state.Output)-4000:]
	}

	if strings.Contains(low, "authorization needed") || strings.Contains(low, "please visit") {
		m.sawAuthPrompt = true
	}
	if strings.Contains(low, "authorizing vm") || strings.Contains(low, "credentials propagated") || strings.Contains(low, "resuming mount") {
		if m.state.Stage != "succeeded" && m.state.Stage != "failed" && m.state.Stage != "cancelled" {
			m.state.Stage = "mounting"
			m.state.AuthProbeError = ""
			if m.mountingStartedAt.IsZero() {
				m.mountingStartedAt = time.Now()
			}
		}
	}
	if !strings.Contains(low, "connecting to ") {
		if u := reDriveAuthURL.FindString(clean); u != "" {
			u = strings.TrimRight(u, ".,;)")
			uLow := strings.ToLower(u)
			isBareColabRoot := strings.TrimRight(uLow, "/") == "https://colab.research.google.com"
			if !isBareColabRoot &&
				(strings.Contains(uLow, "accounts.google.com") ||
					strings.Contains(uLow, "oauth") ||
					m.sawAuthPrompt) {
				m.state.AuthURL = u
				if !m.confirmed && m.state.Stage != "succeeded" && m.state.Stage != "failed" && m.state.Stage != "cancelled" {
					m.state.Stage = "awaiting_auth"
					if m.authReadyCh != nil {
						select {
						case m.authReadyCh <- struct{}{}:
						default:
						}
					}
				}
			}
		}
	}
	if strings.Contains(clean, "Mounted at") || strings.Contains(low, "already mounted at") {
		m.state.Mounted = true
	}
	m.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (m *activeDriveMount) abort(reason string, manual bool) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	stage := m.state.Stage
	if stage != "starting" && stage != "awaiting_auth" && stage != "mounting" {
		m.mu.Unlock()
		return false
	}
	if manual {
		m.manualCancelled = true
		m.state.Stage = "cancelled"
		m.state.AuthProbeError = ""
		if reason != "" {
			m.state.Error = reason
		}
		m.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	} else if reason != "" && m.timedOutReason == "" {
		m.timedOutReason = reason
	}
	w := m.stdinW
	m.stdinW = nil
	cancel := m.cancel
	m.mu.Unlock()

	if w != nil {
		_ = w.CloseWithError(context.Canceled)
	}
	if cancel != nil {
		cancel()
	}
	return true
}

func latestDriveOutputLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func normalizeDriveMountPath(raw string) string {
	p := NormalizeRemotePath(raw)
	if p == "/content" || p == "/" {
		return "/content/drive"
	}
	return p
}

// StartDriveMount starts an interactive `colab drivemount -s <session> <mountPath>` flow directly on the target VM.
func (s *Service) StartDriveMount(session, mountPath string, onMounted func()) (DriveMountState, error) {
	ref, err := s.parseRef(session)
	if err != nil {
		return DriveMountState{}, err
	}
	if s.store != nil && !HasLocalSession(s.resolveSessionFilePath(ref.AccountID), ref.SessionName) {
		return DriveMountState{}, fmt.Errorf("设备 %q 不存在或未启动，请先在“设备管理”创建并启动设备", session)
	}

	targetPath := normalizeDriveMountPath(mountPath)
	key := ref.StorageKey()
	endpoint := ""
	if localMap, err := loadLocalSessions(s.resolveSessionFilePath(ref.AccountID)); err == nil {
		endpoint = strings.TrimSpace(localMap[ref.SessionName].Endpoint)
	}

	var prevJob *activeDriveMount
	s.driveMu.Lock()
	if s.driveMounts == nil {
		s.driveMounts = make(map[string]*activeDriveMount)
	}
	if existing, ok := s.driveMounts[key]; ok {
		st := existing.snapshot()
		if (st.Stage == "starting" || st.Stage == "awaiting_auth" || st.Stage == "mounting") && !existing.isExpired() {
			s.driveMu.Unlock()
			return st, nil
		}
		prevJob = existing
		if st.Stage == "starting" || st.Stage == "awaiting_auth" || st.Stage == "mounting" {
			existing.abort("Google Drive 授权或挂载超时，已自动中止", false)
		}
	}

	now := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	pr, pw := io.Pipe()
	job := &activeDriveMount{
		state: DriveMountState{
			ID:        newDriveMountID(),
			Session:   key,
			MountPath: targetPath,
			Stage:     "starting",
			UpdatedAt: now.UTC().Format(time.RFC3339),
		},
		cancel:         cancel,
		stdinW:         pw,
		authReadyCh:    make(chan struct{}, 1),
		probeTriggerCh: make(chan struct{}, 1),
		endpoint:       endpoint,
		startedAt:      now,
		deadline:    now.Add(10 * time.Minute),
		done:        make(chan struct{}),
	}
	s.driveMounts[key] = job
	s.driveMu.Unlock()
	s.EmitSessionsSnapshot()

	go func() {
		defer close(job.done)
		defer func() {
			if s.isCurrentDriveMount(key, job) {
				if s.bridge != nil {
					s.bridge.clearYield(key)
				}
				s.SyncKernelBridge(key)
			}
		}()
		defer s.EmitSessionsSnapshot()
		defer cancel()
		defer func() { _ = pw.Close() }()
		defer func() { _ = pr.Close() }()

		if prevJob != nil && prevJob.done != nil {
			waitTimer := time.NewTimer(2 * time.Second)
			select {
			case <-prevJob.done:
			case <-waitTimer.C:
			case <-ctx.Done():
			}
			waitTimer.Stop()
		}

		go s.watchDriveAuthStatus(ctx, job, ref, endpoint)
		go s.watchDriveMountStageTimeout(ctx, job, ref)

		s.YieldKernelBridge(ctx, key, 60*time.Second)
		s.interruptStaleDriveMountKernelIfBusy(ctx, ref)
		res, runErr := s.runner.RunStream(
			ctx,
			RunOptions{
				AccountID:    ref.AccountID,
				Stdin:        pr,
				DetachTTY:    true,
				EnvOverrides: driveMountSubprocessEnvOverrides(),
			},
			func(_ string, line string) {
				job.appendLine(line)
			},
			"drivemount", "-s", ref.SessionName, targetPath,
		)

		job.mu.Lock()
		wasManualCancelled := job.manualCancelled || job.state.Stage == "cancelled"
		timedOutReason := job.timedOutReason
		job.stdinW = nil
		if wasManualCancelled {
			job.state.Stage = "cancelled"
			job.state.AuthProbeError = ""
			if job.state.Error == "" {
				job.state.Error = "已取消挂载"
			}
			job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			job.mu.Unlock()
			if s.isCurrentDriveMount(key, job) {
				s.clearStaleDriveMountRunningFlag(ref)
			}
			return
		}
		if timedOutReason != "" {
			job.state.Stage = "failed"
			job.state.AuthProbeError = ""
			job.state.Mounted = false
			job.state.Error = timedOutReason
			job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			job.mu.Unlock()
			if s.isCurrentDriveMount(key, job) {
				s.clearStaleDriveMountRunningFlag(ref)
			}
			return
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			job.state.Stage = "cancelled"
			job.state.AuthProbeError = ""
			if job.state.Error == "" {
				job.state.Error = "已取消挂载"
			}
			job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			job.mu.Unlock()
			if s.isCurrentDriveMount(key, job) {
				s.clearStaleDriveMountRunningFlag(ref)
			}
			return
		}
		job.mu.Unlock()

		mounted := strings.Contains(res.Stdout, "Mounted at") || strings.Contains(strings.ToLower(res.Stdout), "already mounted at")
		if !mounted && runErr == nil {
			checkCtx, checkCancel := context.WithTimeout(ctx, 12*time.Second)
			ok, _, _ := s.CheckDriveStatus(checkCtx, session, targetPath)
			checkCancel()
			mounted = ok
		}

		if mounted {
			job.mu.Lock()
			if job.manualCancelled || job.state.Stage == "cancelled" {
				job.mu.Unlock()
				if s.isCurrentDriveMount(key, job) {
					s.clearStaleDriveMountRunningFlag(ref)
				}
				return
			}
			if job.timedOutReason != "" {
				reason := job.timedOutReason
				job.state.Stage = "failed"
				job.state.Mounted = false
				job.state.Error = reason
				job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				job.mu.Unlock()
				if s.isCurrentDriveMount(key, job) {
					s.clearStaleDriveMountRunningFlag(ref)
				}
				return
			}
			job.state.Stage = "succeeded"
			job.state.AuthProbeError = ""
			job.state.Mounted = true
			job.state.Error = ""
			job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			job.mu.Unlock()
			if onMounted != nil {
				onMounted()
			}
			return
		}

		errMsg := ""
		if runErr != nil {
			var cliErr *CLIError
			if errors.As(runErr, &cliErr) && strings.TrimSpace(cliErr.Hint) != "" {
				errMsg = strings.TrimSpace(cliErr.Hint)
			} else {
				errMsg = strings.TrimSpace(runErr.Error())
			}
		}
		if errMsg == "" {
			errMsg = strings.TrimSpace(res.Stderr)
		}
		if errMsg == "" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			errMsg = "Google Drive 授权或挂载超时（10 分钟），请重试"
		}
		if errMsg == "" {
			errMsg = "挂载未完成，请确认授权页已点击允许后继续，或改用 rclone 无头上传模式"
		}

		job.mu.Lock()
		if job.manualCancelled || job.state.Stage == "cancelled" {
			job.mu.Unlock()
			if s.isCurrentDriveMount(key, job) {
				s.clearStaleDriveMountRunningFlag(ref)
			}
			return
		}
		if job.timedOutReason != "" {
			errMsg = job.timedOutReason
		}
		job.state.Stage = "failed"
		job.state.AuthProbeError = ""
		job.state.Mounted = false
		job.state.Error = errMsg
		job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		job.mu.Unlock()
		if s.isCurrentDriveMount(key, job) {
			s.clearStaleDriveMountRunningFlag(ref)
		}
	}()

	return job.snapshot(), nil
}

// GetDriveMountStatus returns the latest drive mount workflow state for the session.
func (s *Service) GetDriveMountStatus(session string) DriveMountState {
	ref, err := s.parseRef(session)
	if err != nil {
		return DriveMountState{Session: session, MountPath: "/content/drive", Stage: "idle"}
	}
	key := ref.StorageKey()

	s.driveMu.Lock()
	job := s.driveMounts[key]
	s.driveMu.Unlock()
	if job == nil {
		return DriveMountState{Session: key, MountPath: "/content/drive", Stage: "idle"}
	}
	st := job.snapshot()
	if job.isExpired() && (st.Stage == "starting" || st.Stage == "awaiting_auth" || st.Stage == "mounting") {
		st.Stage = "failed"
		if st.Error == "" {
			st.Error = "Google Drive 授权或挂载超时，请重新发起"
		}
	}
	return st
}

// ConfirmDriveMount sends Enter to an awaiting `colab drivemount` process so credentials propagate into the VM.
func (s *Service) ConfirmDriveMount(session string) (DriveMountState, error) {
	ref, err := s.parseRef(session)
	if err != nil {
		return DriveMountState{}, err
	}
	key := ref.StorageKey()

	s.driveMu.Lock()
	job := s.driveMounts[key]
	s.driveMu.Unlock()
	if job == nil {
		return DriveMountState{}, errors.New("当前没有正在等待授权确认的挂载任务，请重新点击「一键挂载 Drive 到当前设备」")
	}

	st, _, confirmErr := job.triggerConfirm()
	if confirmErr != nil {
		return st, confirmErr
	}
	return st, nil
}

// TriggerDriveAuthProbe wakes up any active awaiting_auth probe immediately (e.g. when returning to the app/tab).
func (s *Service) TriggerDriveAuthProbe(session string) {
	if s == nil {
		return
	}
	ref, err := s.parseRef(session)
	if err != nil {
		return
	}
	key := ref.StorageKey()

	s.driveMu.Lock()
	job := s.driveMounts[key]
	s.driveMu.Unlock()
	if job == nil || job.probeTriggerCh == nil {
		return
	}
	st := job.snapshot()
	if st.Stage != "awaiting_auth" || job.isConfirmed() {
		return
	}
	select {
	case job.probeTriggerCh <- struct{}{}:
	default:
	}
}

func (s *Service) watchDriveAuthStatus(ctx context.Context, job *activeDriveMount, ref SessionRef, endpoint string) {
	if job == nil || job.authReadyCh == nil {
		return
	}
	select {
	case <-job.authReadyCh:
	case <-job.done:
		return
	case <-ctx.Done():
		return
	}

	interval := s.driveAuthPollInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	minTriggerGap := interval / 2
	if minTriggerGap > 800*time.Millisecond {
		minTriggerGap = 800 * time.Millisecond
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var (
		lastProbeAt     time.Time
		consecutiveErrs int
		lastLoggedErr   string
	)

	setProbeErr := func(msg string) {
		job.mu.Lock()
		changed := job.state.Stage == "awaiting_auth" && job.state.AuthProbeError != msg
		if job.state.Stage == "awaiting_auth" {
			job.state.AuthProbeError = msg
			if changed {
				job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			}
		}
		job.mu.Unlock()
		if changed {
			s.EmitSessionsSnapshot()
		}
	}

	runProbe := func() bool {
		st := job.snapshot()
		if st.Stage != "awaiting_auth" || job.isConfirmed() {
			return false
		}
		lastProbeAt = time.Now()
		probeCtx, probeCancel := context.WithTimeout(ctx, 15*time.Second)
		granted, err := s.probeDriveAuthGranted(probeCtx, ref, endpoint)
		probeCancel()
		if err != nil {
			errText := strings.TrimSpace(err.Error())
			consecutiveErrs++
			if consecutiveErrs == 1 || errText != lastLoggedErr {
				lastLoggedErr = errText
				log.Printf("[drivemount] session=%s auto-auth probe error: %v", job.state.Session, err)
			}
			if consecutiveErrs >= 3 {
				if len(errText) > 180 {
					errText = errText[:180] + "..."
				}
				setProbeErr(errText)
			}
			return true
		}

		consecutiveErrs = 0
		lastLoggedErr = ""
		setProbeErr("")
		if granted {
			log.Printf("[drivemount] session=%s auto-auth granted, confirming mount", job.state.Session)
			_, _, _ = job.triggerConfirm()
			return false
		}
		return true
	}

	for {
		select {
		case <-job.done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !runProbe() {
				return
			}
		case <-job.probeTriggerCh:
			if !lastProbeAt.IsZero() && time.Since(lastProbeAt) < minTriggerGap {
				continue
			}
			if !runProbe() {
				return
			}
		}
	}
}

func parsePropagationJSON(body []byte, dst any) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return errors.New("empty response body")
	}
	candidates := make([][]byte, 0, 4)
	if stripped := stripXSSIPrefix(trimmed); len(stripped) > 0 {
		candidates = append(candidates, stripped)
	}
	candidates = append(candidates, trimmed)
	if idx := bytes.IndexByte(trimmed, '\n'); idx >= 0 {
		if tail := bytes.TrimSpace(trimmed[idx+1:]); len(tail) > 0 {
			candidates = append(candidates, tail)
		}
	}
	if idx := bytes.LastIndexByte(trimmed, '\n'); idx >= 0 {
		if tail := bytes.TrimSpace(trimmed[idx+1:]); len(tail) > 0 {
			candidates = append(candidates, tail)
		}
	}
	var lastErr error
	for _, cand := range candidates {
		if err := json.Unmarshal(cand, dst); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("invalid json payload")
	}
	return lastErr
}

func (s *Service) probeDriveAuthGranted(ctx context.Context, ref SessionRef, endpoint string) (bool, error) {
	if s.driveAuthProber != nil {
		return s.driveAuthProber(ctx, ref.AccountID, endpoint)
	}
	if s.store == nil {
		return false, nil
	}
	if _, isExec := s.runner.(*ExecRunner); !isExec {
		return false, nil
	}

	acc := s.store.ResolveAccount(ref.AccountID)
	ep := strings.TrimSpace(endpoint)
	if ep == "" && strings.TrimSpace(ref.SessionName) != "" {
		if localMap, err := loadLocalSessions(s.resolveSessionFilePath(acc.ID)); err == nil {
			ep = strings.TrimSpace(localMap[ref.SessionName].Endpoint)
		}
	}
	if ep == "" {
		return false, errors.New("未找到会话 endpoint")
	}

	baseURL, tokenURL := s.resolveOrphanAPIBases()
	cache := s.getAccountCache(acc.ID)
	httpClient, tok, creds, hasFileCreds, err := s.getAuthorizedHTTPClientAndToken(ctx, acc)
	if hasFileCreds {
		if err == nil {
			granted, status, probeErr := probeDriveCredentialsPropagationHTTP(ctx, httpClient, baseURL, ep, tok)
			if status == http.StatusUnauthorized {
				cache.setAccessToken("", time.Time{})
				freshTok, freshExp, refErr := refreshAccessTokenWithCreds(ctx, httpClient, tokenURL, creds)
				if refErr == nil && freshTok != "" {
					cache.setAccessToken(freshTok, freshExp)
					granted, status, probeErr = probeDriveCredentialsPropagationHTTP(ctx, httpClient, baseURL, ep, freshTok)
				} else if refErr != nil {
					probeErr = refErr
				}
			}
			if probeErr == nil {
				return granted, nil
			}
			if acc.AuthType == config.AuthTypeSystemDefault &&
				(status == http.StatusUnauthorized || strings.Contains(strings.ToLower(probeErr.Error()), "401")) {
				if pyGranted, pyErr := s.probeDriveAuthViaPython(ctx, acc, ep, baseURL); pyErr == nil {
					return pyGranted, nil
				}
			}
			return granted, probeErr
		}
		if acc.AuthType == config.AuthTypeSystemDefault {
			if pyGranted, pyErr := s.probeDriveAuthViaPython(ctx, acc, ep, baseURL); pyErr == nil {
				return pyGranted, nil
			}
		}
		return false, err
	}

	return s.probeDriveAuthViaPython(ctx, acc, ep, baseURL)
}

func probeDriveCredentialsPropagationHTTP(ctx context.Context, httpClient *http.Client, baseURL, endpoint, accessToken string) (bool, int, error) {
	var probeClient *http.Client
	if httpClient == nil {
		probeClient = &http.Client{Timeout: 10 * time.Second}
	} else {
		cp := *httpClient
		probeClient = &cp
	}
	if probeClient.Jar == nil {
		if jar, jarErr := cookiejar.New(nil); jarErr == nil {
			probeClient.Jar = jar
		}
	}

	epURL := fmt.Sprintf(
		"%s/tun/m/credentials-propagation/%s?authuser=0&authtype=dfs_ephemeral&version=2&dryrun=true&propagate=true&record=false",
		strings.TrimRight(baseURL, "/"),
		url.PathEscape(strings.TrimSpace(endpoint)),
	)

	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, epURL, nil)
	if err != nil {
		return false, 0, err
	}
	getReq.Header.Set("Authorization", "Bearer "+accessToken)
	getReq.Header.Set("Accept", "application/json")
	getReq.Header.Set("X-Colab-Client-Agent", "colab-cli")

	getResp, err := probeClient.Do(getReq)
	if err != nil {
		return false, 0, err
	}
	getBody, readErr := io.ReadAll(io.LimitReader(getResp.Body, 1<<20))
	_ = getResp.Body.Close()
	if readErr != nil {
		return false, getResp.StatusCode, readErr
	}
	if getResp.StatusCode != http.StatusOK {
		return false, getResp.StatusCode, fmt.Errorf("credentials-propagation GET HTTP %d", getResp.StatusCode)
	}

	var tokenPayload struct {
		Token string `json:"token"`
	}
	if err := parsePropagationJSON(getBody, &tokenPayload); err != nil {
		return false, getResp.StatusCode, err
	}
	if strings.TrimSpace(tokenPayload.Token) == "" {
		return false, getResp.StatusCode, errors.New("credentials-propagation missing xsrf token")
	}

	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	if err := mw.WriteField("file_id", "empty.ipynb"); err != nil {
		return false, 0, err
	}
	if err := mw.Close(); err != nil {
		return false, 0, err
	}

	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, epURL, &formBuf)
	if err != nil {
		return false, 0, err
	}
	postReq.Header.Set("Content-Type", mw.FormDataContentType())
	postReq.Header.Set("Authorization", "Bearer "+accessToken)
	postReq.Header.Set("Accept", "application/json")
	postReq.Header.Set("X-Colab-Client-Agent", "colab-cli")
	postReq.Header.Set("X-Goog-Colab-Token", tokenPayload.Token)

	postResp, err := probeClient.Do(postReq)
	if err != nil {
		return false, 0, err
	}
	postBody, readErr := io.ReadAll(io.LimitReader(postResp.Body, 1<<20))
	_ = postResp.Body.Close()
	if readErr != nil {
		return false, postResp.StatusCode, readErr
	}
	if postResp.StatusCode == http.StatusUnauthorized {
		return false, postResp.StatusCode, errors.New("credentials-propagation POST HTTP 401")
	}
	if postResp.StatusCode != http.StatusOK {
		snippet := strings.TrimSpace(string(stripXSSIPrefix(postBody)))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		if snippet == "" {
			return false, postResp.StatusCode, fmt.Errorf("credentials-propagation POST HTTP %d", postResp.StatusCode)
		}
		return false, postResp.StatusCode, fmt.Errorf("credentials-propagation POST HTTP %d: %s", postResp.StatusCode, snippet)
	}

	var propPayload struct {
		Success                 bool   `json:"success"`
		UnauthorizedRedirectURI string `json:"unauthorized_redirect_uri"`
		Error                   string `json:"error"`
		Message                 string `json:"message"`
	}
	if err := parsePropagationJSON(postBody, &propPayload); err != nil {
		return false, postResp.StatusCode, err
	}
	if propPayload.Success {
		return true, postResp.StatusCode, nil
	}
	if strings.TrimSpace(propPayload.UnauthorizedRedirectURI) != "" {
		return false, postResp.StatusCode, nil
	}
	detail := strings.TrimSpace(propPayload.Error)
	if detail == "" {
		detail = strings.TrimSpace(propPayload.Message)
	}
	if detail != "" {
		return false, postResp.StatusCode, fmt.Errorf("credentials-propagation 返回失败: %s", detail)
	}
	return false, postResp.StatusCode, errors.New("credentials-propagation 返回未授权且无重定向链接")
}

const colabDriveAuthProbePythonHelper = `
import json, os, sys, warnings
from urllib.parse import quote
from unittest.mock import patch

auth_mode = (sys.argv[1] if len(sys.argv) > 1 else "oauth2").strip().lower()
endpoint = (sys.argv[2] if len(sys.argv) > 2 else "").strip()
base_url = (sys.argv[3] if len(sys.argv) > 3 else "https://colab.research.google.com").strip().rstrip("/")

import google.auth
from google.auth import _cloud_sdk
from google.auth.transport.requests import AuthorizedSession, Request
from google.oauth2.credentials import Credentials
from colab_cli.auth import PUBLIC_SCOPES, _get_token_from_keyring, LEGACY_TOKEN_PATH

def parse_json_body(text):
    text = text or ""
    for candidate in (text, text.split("\n", 1)[-1], text.rsplit("\n", 1)[-1]):
        candidate = candidate.strip()
        if not candidate:
            continue
        try:
            data = json.loads(candidate)
            if isinstance(data, dict):
                return data
        except Exception:
            continue
    return {}

creds = None
if auth_mode == "adc":
    with warnings.catch_warnings(), patch.object(_cloud_sdk, "get_project_id", return_value="colab-cli"):
        warnings.filterwarnings("ignore", message=r"Your application has authenticated using end user credentials.*", category=UserWarning)
        creds, _ = google.auth.default(scopes=list(PUBLIC_SCOPES))
    if not creds or not creds.valid:
        if creds and creds.refresh_token:
            creds.refresh(Request())
    if creds and getattr(creds, "requires_scopes", False):
        try:
            creds = creds.with_scopes(list(PUBLIC_SCOPES))
        except Exception:
            pass
else:
    token_json = None
    try:
        token_json = _get_token_from_keyring()
    except Exception:
        token_json = None
    if not token_json and os.path.exists(LEGACY_TOKEN_PATH):
        with open(LEGACY_TOKEN_PATH, "r", encoding="utf-8") as f:
            token_json = f.read()
    if not token_json:
        sys.exit(2)
    creds = Credentials.from_authorized_user_info(json.loads(token_json))
    if not creds.valid:
        if creds.expired and creds.refresh_token:
            creds.refresh(Request())
        else:
            sys.exit(2)

if not creds or not endpoint:
    print(json.dumps({"success": False, "status": 0, "has_redirect": False, "error": "missing credentials or endpoint"}))
    sys.exit(0)

sess = AuthorizedSession(creds)
url = f"{base_url}/tun/m/credentials-propagation/{quote(endpoint, safe='')}"
params = {
    "authuser": "0",
    "authtype": "dfs_ephemeral",
    "version": "2",
    "dryrun": "true",
    "propagate": "true",
    "record": "false",
}
r1 = sess.get(url, params=params, headers={"Accept": "application/json", "X-Colab-Client-Agent": "colab-cli"}, timeout=10)
d1 = parse_json_body(r1.text)
tok = d1.get("token") if r1.status_code == 200 else None
if not tok:
    print(json.dumps({"success": False, "status": int(r1.status_code), "has_redirect": False, "error": f"GET HTTP {r1.status_code}"}))
    sys.exit(0)
r2 = sess.post(
    url,
    params=params,
    headers={"Accept": "application/json", "X-Colab-Client-Agent": "colab-cli", "X-Goog-Colab-Token": tok},
    files={"file_id": (None, "empty.ipynb")},
    timeout=10,
)
d2 = parse_json_body(r2.text)
success = bool(d2.get("success"))
has_redirect = bool(d2.get("unauthorized_redirect_uri"))
err_msg = ""
if not success and not has_redirect:
    detail = d2.get("error") or d2.get("message") or ""
    err_msg = str(detail).strip()[:200] if isinstance(detail, str) and detail.strip() else f"POST HTTP {r2.status_code}"
print(json.dumps({"success": success, "status": int(r2.status_code), "has_redirect": has_redirect, "error": err_msg}))
`

func (s *Service) probeDriveAuthViaPython(ctx context.Context, acc config.AccountProfile, endpoint, baseURL string) (bool, error) {
	if s == nil || s.store == nil {
		return false, errors.New("service store unavailable")
	}
	colabBin, err := s.store.ResolveColabBin()
	if err != nil {
		return false, err
	}
	pyBin := resolveColabPython(colabBin)
	if pyBin == "" {
		return false, errors.New("未找到 colab-cli Python 运行环境")
	}
	authMode := s.store.ResolveAccountAuthMode(acc.ID)
	cmd := exec.CommandContext(ctx, pyBin, "-", authMode, endpoint, baseURL)
	cmd.WaitDelay = 2 * time.Second
	configureSubprocessCancel(cmd)
	cmd.Env = s.store.BuildSubprocessEnvForAccount(acc.ID)
	cmd.Stdin = strings.NewReader(colabDriveAuthProbePythonHelper)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if runErr := cmd.Run(); runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		return false, fmt.Errorf("探测 Drive 授权状态失败: %s", msg)
	}
	var out struct {
		Success     bool   `json:"success"`
		Status      int    `json:"status"`
		HasRedirect bool   `json:"has_redirect"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &out); err != nil {
		return false, err
	}
	if out.Success {
		return true, nil
	}
	if strings.TrimSpace(out.Error) != "" {
		return false, errors.New(strings.TrimSpace(out.Error))
	}
	return false, nil
}

func (s *Service) isCurrentDriveMount(key string, job *activeDriveMount) bool {
	if s == nil || job == nil {
		return false
	}
	s.driveMu.Lock()
	cur := s.driveMounts[key]
	s.driveMu.Unlock()
	return cur == job
}

func (s *Service) driveMountStageTimeouts() (startingTimeout, mountingTimeout time.Duration) {
	startingTimeout = defaultDriveMountStartingTimeout
	mountingTimeout = defaultDriveMountMountingTimeout
	if s != nil {
		if s.driveMountStartingTimeout > 0 {
			startingTimeout = s.driveMountStartingTimeout
		}
		if s.driveMountMountingTimeout > 0 {
			mountingTimeout = s.driveMountMountingTimeout
		}
	}
	return startingTimeout, mountingTimeout
}

func (s *Service) interruptDriveMountKernel(ctx context.Context, ref SessionRef) {
	if s == nil {
		return
	}
	if s.driveMountInterruptHook != nil {
		s.driveMountInterruptHook(ctx, ref)
		return
	}
	if _, isExec := s.runner.(*ExecRunner); !isExec || s.store == nil {
		return
	}
	acc := s.resolveAccount(ref.AccountID)
	sessPath := s.resolveSessionFilePath(acc.ID)
	localMap, err := loadLocalSessions(sessPath)
	if err != nil {
		return
	}
	loc, exists := localMap[ref.SessionName]
	if !exists || strings.TrimSpace(loc.URL) == "" || strings.TrimSpace(loc.Token) == "" {
		return
	}
	_ = s.interruptRuntimeKernel(ctx, acc, loc.URL, loc.Token, loc.KernelID)
}

func (s *Service) interruptStaleDriveMountKernelIfBusy(ctx context.Context, ref SessionRef) {
	if s == nil || s.store == nil {
		return
	}
	_, isExec := s.runner.(*ExecRunner)
	if !isExec && s.driveMountInterruptHook == nil {
		return
	}
	acc := s.resolveAccount(ref.AccountID)
	sessPath := s.resolveSessionFilePath(acc.ID)
	localMap, err := loadLocalSessions(sessPath)
	if err != nil {
		return
	}
	loc, exists := localMap[ref.SessionName]
	if !exists {
		return
	}
	isStaleDriveMount := strings.TrimSpace(loc.Running) == driveMountRunningMarker
	if !isStaleDriveMount {
		if lastExec := parseLastExecutionTuple(loc.LastExecution); lastExec != nil && strings.TrimSpace(lastExec.File) == "automation:drivemount" {
			isStaleDriveMount = true
		}
	}
	if !isStaleDriveMount {
		return
	}
	if !isExec {
		intCtx, intCancel := context.WithTimeout(ctx, 2*time.Second)
		s.interruptDriveMountKernel(intCtx, ref)
		intCancel()
		return
	}
	if strings.TrimSpace(loc.URL) == "" || strings.TrimSpace(loc.Token) == "" {
		return
	}
	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
	probe := s.probeKernelForAccount(probeCtx, acc, loc.URL, loc.Token)
	probeCancel()
	if !probe.OK || (probe.Status != ColabKernelStatusBusy && probe.Status != ColabKernelStatusStarting) {
		return
	}
	intCtx, intCancel := context.WithTimeout(ctx, 2*time.Second)
	s.interruptDriveMountKernel(intCtx, ref)
	intCancel()
}

func (s *Service) clearStaleDriveMountRunningFlag(ref SessionRef) {
	if s == nil || s.store == nil {
		return
	}
	_ = clearLocalSessionRunningIfMatch(s.resolveSessionFilePath(ref.AccountID), ref.SessionName, driveMountRunningMarker)
}

func (s *Service) watchDriveMountStageTimeout(ctx context.Context, job *activeDriveMount, ref SessionRef) {
	if job == nil {
		return
	}
	startingTimeout, mountingTimeout := s.driveMountStageTimeouts()
	minTimeout := startingTimeout
	if mountingTimeout < minTimeout {
		minTimeout = mountingTimeout
	}
	pollEvery := minTimeout / 4
	if pollEvery > time.Second {
		pollEvery = time.Second
	}
	if pollEvery < 10*time.Millisecond {
		pollEvery = 10 * time.Millisecond
	}

	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-job.done:
			return
		case <-ticker.C:
			var reason string
			job.mu.Lock()
			stage := job.state.Stage
			startedAt := job.startedAt
			mountingStartedAt := job.mountingStartedAt
			lastLine := latestDriveOutputLine(job.state.Output)
			switch stage {
			case "starting":
				if !startedAt.IsZero() && time.Since(startedAt) >= startingTimeout {
					secs := int(startingTimeout.Round(time.Second).Seconds())
					if secs < 1 {
						secs = 1
					}
					reason = fmt.Sprintf("连接设备或等待 Google Drive 授权响应超时（%d 秒），已自动中止该挂载进程并中断远端内核，请重试（若持续超时请先重启内核或检查代理）", secs)
				}
			case "mounting":
				if !mountingStartedAt.IsZero() && time.Since(mountingStartedAt) >= mountingTimeout {
					secs := int(mountingTimeout.Round(time.Second).Seconds())
					if secs < 1 {
						secs = 1
					}
					reason = fmt.Sprintf("写入凭证并挂载 Google Drive 超时（%d 秒），已自动中止该挂载进程并中断远端内核，请重试", secs)
				}
			}
			job.mu.Unlock()

			if reason == "" {
				continue
			}
			if lastLine != "" {
				if len(lastLine) > 160 {
					lastLine = lastLine[:160] + "..."
				}
				reason += "；最后输出: " + lastLine
			}
			if job.abort(reason, false) {
				go func() {
					intCtx, intCancel := context.WithTimeout(context.Background(), 3*time.Second)
					s.interruptDriveMountKernel(intCtx, ref)
					intCancel()
				}()
			}
			return
		}
	}
}

// CancelDriveMount aborts any active `colab drivemount` flow for the session.
func (s *Service) CancelDriveMount(session string) DriveMountState {
	ref, err := s.parseRef(session)
	if err != nil {
		return DriveMountState{Session: session, MountPath: "/content/drive", Stage: "idle"}
	}
	key := ref.StorageKey()

	s.driveMu.Lock()
	job := s.driveMounts[key]
	s.driveMu.Unlock()
	if job == nil {
		s.clearStaleDriveMountRunningFlag(ref)
		return DriveMountState{Session: key, MountPath: "/content/drive", Stage: "idle"}
	}

	wasActive := job.abort("已手动取消挂载", true)
	out := job.snapshot()

	if s.bridge != nil {
		s.bridge.clearYield(key)
	}
	s.SyncKernelBridge(key)
	s.EmitSessionsSnapshot()

	if wasActive {
		go func() {
			intCtx, intCancel := context.WithTimeout(context.Background(), 4*time.Second)
			s.interruptDriveMountKernel(intCtx, ref)
			intCancel()
			if job.done != nil {
				waitTimer := time.NewTimer(3 * time.Second)
				select {
				case <-job.done:
				case <-waitTimer.C:
				}
				waitTimer.Stop()
			}
			if s.isCurrentDriveMount(key, job) {
				s.clearStaleDriveMountRunningFlag(ref)
			}
			s.EmitSessionsSnapshot()
		}()
	} else if s.isCurrentDriveMount(key, job) {
		s.clearStaleDriveMountRunningFlag(ref)
	}
	return out
}

func (s *Service) cancelAllDriveMounts() {
	s.driveMu.Lock()
	jobs := make([]*activeDriveMount, 0, len(s.driveMounts))
	for _, j := range s.driveMounts {
		jobs = append(jobs, j)
	}
	s.driveMu.Unlock()

	for _, j := range jobs {
		j.mu.Lock()
		w := j.stdinW
		cancel := j.cancel
		j.mu.Unlock()
		if w != nil {
			_ = w.CloseWithError(context.Canceled)
		}
		if cancel != nil {
			cancel()
		}
	}
}
