package colab

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DriveMountState tracks an interactive or automatic `colab drivemount` execution on a session VM.
type DriveMountState struct {
	ID        string `json:"id"`
	Session   string `json:"session"`
	MountPath string `json:"mount_path"`
	Stage     string `json:"stage"` // idle | starting | awaiting_auth | mounting | succeeded | failed | cancelled
	AuthURL   string `json:"auth_url,omitempty"`
	Output    string `json:"output,omitempty"`
	Error     string `json:"error,omitempty"`
	Mounted   bool   `json:"mounted"`
	UpdatedAt string `json:"updated_at"`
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

// triggerConfirm writes a newline to the awaiting `colab drivemount` stdin pipe once.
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
		cancel:      cancel,
		stdinW:      pw,
		startedAt:   now,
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
