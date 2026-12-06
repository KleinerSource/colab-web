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

type activeDriveMount struct {
	mu            sync.Mutex
	state         DriveMountState
	cancel        context.CancelFunc
	stdinW        *io.PipeWriter
	confirmed     bool
	sawAuthPrompt bool
	deadline      time.Time
	done          chan struct{}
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
		}
	}
	if u := reDriveAuthURL.FindString(clean); u != "" {
		u = strings.TrimRight(u, ".,;)")
		uLow := strings.ToLower(u)
		if m.sawAuthPrompt ||
			strings.Contains(uLow, "accounts.google.com") ||
			strings.Contains(uLow, "oauth") ||
			strings.Contains(uLow, "colab.research.google.com") {
			m.state.AuthURL = u
			if !m.confirmed && m.state.Stage != "succeeded" && m.state.Stage != "failed" && m.state.Stage != "cancelled" {
				m.state.Stage = "awaiting_auth"
			}
		}
	}
	if strings.Contains(clean, "Mounted at") {
		m.state.Mounted = true
	}
	m.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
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
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	pr, pw := io.Pipe()
	job := &activeDriveMount{
		state: DriveMountState{
			ID:        newDriveMountID(),
			Session:   key,
			MountPath: targetPath,
			Stage:     "starting",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		},
		cancel:   cancel,
		stdinW:   pw,
		deadline: time.Now().Add(10 * time.Minute),
		done:     make(chan struct{}),
	}
	s.driveMounts[key] = job
	s.driveMu.Unlock()
	s.EmitSessionsSnapshot()

	go func() {
		defer close(job.done)
		defer func() {
			if s.bridge != nil {
				s.bridge.clearYield(key)
			}
			s.SyncKernelBridge(key)
		}()
		defer s.EmitSessionsSnapshot()
		defer cancel()
		defer func() { _ = pw.Close() }()
		defer func() { _ = pr.Close() }()

		s.YieldKernelBridge(ctx, key, 60*time.Second)
		res, runErr := s.runner.RunStream(
			ctx,
			RunOptions{AccountID: ref.AccountID, Stdin: pr},
			func(_ string, line string) {
				job.appendLine(line)
			},
			"drivemount", "-s", ref.SessionName, targetPath,
		)

		job.mu.Lock()
		wasCancelled := job.state.Stage == "cancelled" || errors.Is(ctx.Err(), context.Canceled)
		job.stdinW = nil
		job.mu.Unlock()

		if wasCancelled {
			job.mu.Lock()
			job.state.Stage = "cancelled"
			if job.state.Error == "" {
				job.state.Error = "已取消挂载"
			}
			job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			job.mu.Unlock()
			return
		}

		mounted := strings.Contains(res.Stdout, "Mounted at")
		if !mounted && runErr == nil {
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 12*time.Second)
			ok, _, _ := s.CheckDriveStatus(checkCtx, session, targetPath)
			checkCancel()
			mounted = ok
		}

		if mounted {
			job.mu.Lock()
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
		job.state.Stage = "failed"
		job.state.Mounted = false
		job.state.Error = errMsg
		job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		job.mu.Unlock()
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
	return job.snapshot()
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

	job.mu.Lock()
	st := job.state
	w := job.stdinW
	if st.Stage == "succeeded" || st.Stage == "failed" || st.Stage == "cancelled" || w == nil {
		job.mu.Unlock()
		return st, errors.New("挂载流程已结束或当前无需确认，请查看最新状态")
	}
	job.confirmed = true
	job.state.Stage = "mounting"
	job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	out := job.state
	job.mu.Unlock()

	go func() {
		_, _ = io.WriteString(w, "\n")
	}()
	return out, nil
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
		return DriveMountState{Session: key, MountPath: "/content/drive", Stage: "idle"}
	}

	job.mu.Lock()
	if job.state.Stage == "starting" || job.state.Stage == "awaiting_auth" || job.state.Stage == "mounting" {
		job.state.Stage = "cancelled"
		job.state.Error = "已手动取消挂载"
		job.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	w := job.stdinW
	cancel := job.cancel
	out := job.state
	job.mu.Unlock()

	if w != nil {
		_ = w.CloseWithError(context.Canceled)
	}
	if cancel != nil {
		cancel()
	}
	if s.bridge != nil {
		s.bridge.clearYield(key)
	}
	s.SyncKernelBridge(key)
	s.EmitSessionsSnapshot()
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
