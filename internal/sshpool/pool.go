package sshpool

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"golang.org/x/crypto/ssh"
)

// TunnelStatus summarizes the shared single SSH tunnel state for a Colab session.
type TunnelStatus struct {
	Session        string     `json:"session"`
	Active         bool       `json:"active"`
	ActiveChannels int        `json:"active_channels"`
	ConnectedAt    *time.Time `json:"connected_at,omitempty"`
	IdleTimeoutSec int        `json:"idle_timeout_sec"`
}

// Lease represents one active multiplexed channel usage on a shared SSH tunnel.
type Lease struct {
	client      *ssh.Client
	releaseOnce sync.Once
	releaseFn   func()
}

// Client returns the shared *ssh.Client. Caller may open channels/sessions on it but must NEVER call Close().
func (l *Lease) Client() *ssh.Client {
	return l.client
}

// Release releases this reference on the shared tunnel.
func (l *Lease) Release() {
	l.releaseOnce.Do(func() {
		if l.releaseFn != nil {
			l.releaseFn()
		}
	})
}

type dialResult struct {
	client  *ssh.Client
	cleanup func()
}

type dialCall struct {
	done chan struct{}
	res  *dialResult
	err  error
}

type poolEntry struct {
	session     string
	client      *ssh.Client
	cleanup     func()
	connectedAt time.Time
	refs        int
	idleTimer   *time.Timer
	closed      bool
}

const (
	laneControl               = "control"
	laneData                  = "data"
	defaultDirectSSHIdleGrace = 10 * time.Minute
	defaultDirectMaxChannels  = 6
	defaultColabSSHUnsupTTL   = 5 * time.Minute
)

type unsupportedSSHEntry struct {
	err   error
	until time.Time
}

// IsColabSSHUnavailableError reports whether err indicates Colab runtime-proxy rejected SSH (403/404)
// so callers should fall back to Jupyter / `colab exec` instead of retrying `/colab/ssh`.
func IsColabSSHUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "runtime-proxy token 无 SSH 权限") ||
		strings.Contains(msg, "未开启 SSH 端点") ||
		strings.Contains(msg, "Forbidden (HTTP 403)") ||
		strings.Contains(msg, "Endpoint not found (HTTP 404)") {
		return true
	}
	if strings.Contains(msg, "/colab/ssh") && (strings.Contains(msg, "403") || strings.Contains(msg, "404")) {
		return true
	}
	return false
}

// Pool enforces at most one underlying `colab ssh --proxy-mode` tunnel per Colab device
// and multiplexes SSH channels (terminals, streaming files, fast probes) over it, while allowing
// direct SSH nodes (`ssh::`) isolated control/data connections and automatic multi-connection scale-out.
type Pool struct {
	runner            colab.Runner
	store             *config.Store
	idleGrace         time.Duration
	directIdleGrace   time.Duration
	directMaxChannels int
	unsupportedTTL    time.Duration

	mu          sync.Mutex
	entries     map[string]*poolEntry         // Colab single-tunnel pool: session -> entry
	sshLanes    map[string][]*poolEntry       // Direct SSH multi-lane pool: session::lane -> entries
	inflight    map[string]*dialCall
	unsupported map[string]unsupportedSSHEntry // Short negative cache when /colab/ssh returns 403/404

	dialFn func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error)
}

// NewPool creates a per-device SSH pool (strict single-tunnel for Colab, multi-lane for direct SSH).
func NewPool(runner colab.Runner, store *config.Store) *Pool {
	p := &Pool{
		runner:            runner,
		store:             store,
		idleGrace:         90 * time.Second,
		directIdleGrace:   defaultDirectSSHIdleGrace,
		directMaxChannels: defaultDirectMaxChannels,
		unsupportedTTL:    defaultColabSSHUnsupTTL,
		entries:           make(map[string]*poolEntry),
		sshLanes:          make(map[string][]*poolEntry),
		inflight:          make(map[string]*dialCall),
		unsupported:       make(map[string]unsupportedSSHEntry),
	}
	p.dialFn = p.dialReal
	return p
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func canonicalSessionKey(rawSession string) string {
	if nk, err := nodes.ParseNodeKey(rawSession); err == nil {
		return nk.Raw
	}
	return strings.TrimSpace(rawSession)
}

func (p *Pool) requireOnlineTarget(rawSession string) (nodes.NodeKey, error) {
	nk, err := nodes.ParseNodeKey(rawSession)
	if err != nil {
		return nodes.NodeKey{}, err
	}
	switch nk.Provider {
	case nodes.ProviderLocal:
		return nodes.NodeKey{}, errors.New("本机节点无需通过 SSH 连接池建立隧道")
	case nodes.ProviderSSH:
		if p.store == nil {
			return nodes.NodeKey{}, errors.New("配置存储未初始化")
		}
		node, ok := p.store.GetSSHNode(nk.ID)
		if !ok {
			return nodes.NodeKey{}, fmt.Errorf("SSH 节点 %q 不存在", nk.ID)
		}
		if !node.Enabled {
			return nodes.NodeKey{}, fmt.Errorf("SSH 节点 %q 已被禁用", node.Name)
		}
		return nk, nil
	default:
		if !colab.HasLocalSession(p.store.ResolveAccountSessionFilePath(nk.AccountID), nk.ID) {
			return nodes.NodeKey{}, fmt.Errorf("会话 %q 已不存在或已离线，为防止 colab ssh 自动创建默认 CPU 设备，已拦截本次连接；请先在“算力节点”中手动创建设备", nk.Raw)
		}
		return nk, nil
	}
}

// Acquire returns a Lease on the device's control SSH tunnel (strict 1/1 for Colab; isolated control lane for direct SSH).
func (p *Pool) Acquire(ctx context.Context, rawSession string, autoKey bool) (*Lease, error) {
	nk, err := p.requireOnlineTarget(rawSession)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderSSH {
		return p.acquireDirectSSH(ctx, nk.Raw, laneControl, autoKey, false)
	}
	session := nk.Raw

	for {
		p.mu.Lock()
		if ue, ok := p.unsupported[session]; ok {
			if time.Now().Before(ue.until) {
				p.mu.Unlock()
				return nil, ue.err
			}
			delete(p.unsupported, session)
		}
		if ent, ok := p.entries[session]; ok && !ent.closed {
			if ent.idleTimer != nil {
				ent.idleTimer.Stop()
				ent.idleTimer = nil
			}
			ent.refs++
			p.mu.Unlock()
			return p.newLease(session, ent), nil
		}

		if call, ok := p.inflight[session]; ok {
			p.mu.Unlock()
			select {
			case <-call.done:
				if call.err != nil {
					return nil, call.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		call := &dialCall{done: make(chan struct{})}
		p.inflight[session] = call
		p.mu.Unlock()

		return func() (*Lease, error) {
			completed := false
			defer func() {
				if completed {
					return
				}
				p.mu.Lock()
				if cur, ok := p.inflight[session]; ok && cur == call {
					delete(p.inflight, session)
				}
				call.err = errors.New("ssh dial aborted")
				close(call.done)
				p.mu.Unlock()
			}()

			client, cleanup, err := p.dialFn(ctx, session, autoKey)

			p.mu.Lock()
			if cur, ok := p.inflight[session]; ok && cur == call {
				delete(p.inflight, session)
			}
			if err != nil {
				if IsColabSSHUnavailableError(err) && p.unsupportedTTL > 0 {
					p.unsupported[session] = unsupportedSSHEntry{
						err:   err,
						until: time.Now().Add(p.unsupportedTTL),
					}
				}
				call.err = err
				completed = true
				close(call.done)
				p.mu.Unlock()
				return nil, err
			}
			delete(p.unsupported, session)

			ent := &poolEntry{
				session:     session,
				client:      client,
				cleanup:     cleanup,
				connectedAt: time.Now(),
				refs:        1,
			}
			p.entries[session] = ent
			call.res = &dialResult{client: client, cleanup: cleanup}
			completed = true
			close(call.done)
			p.mu.Unlock()

			go p.watchEntry(session, ent)
			return p.newLease(session, ent), nil
		}()
	}
}

// AcquireForData acquires a Lease for bulk file reads/writes. Colab shares the single 1/1 tunnel;
// direct SSH uses the dedicated data lane isolated from control/watch streams.
func (p *Pool) AcquireForData(ctx context.Context, rawSession string, autoKey bool) (*Lease, error) {
	nk, err := p.requireOnlineTarget(rawSession)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderSSH {
		return p.acquireDirectSSH(ctx, nk.Raw, laneData, autoKey, false)
	}
	return p.Acquire(ctx, nk.Raw, autoKey)
}

// AcquireForTerminal acquires a Lease for an interactive PTY terminal. Colab shares the single 1/1 tunnel;
// direct SSH uses the dedicated data lane isolated from monitoring streams.
func (p *Pool) AcquireForTerminal(ctx context.Context, rawSession string, autoKey bool) (*Lease, error) {
	nk, err := p.requireOnlineTarget(rawSession)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderSSH {
		return p.acquireDirectSSH(ctx, nk.Raw, laneData, autoKey, false)
	}
	return p.Acquire(ctx, nk.Raw, autoKey)
}

// OpenTerminalSession acquires a terminal Lease and opens an SSH session, automatically scaling out
// to a fresh overflow connection if a reused direct SSH connection rejects opening a new session.
func (p *Pool) OpenTerminalSession(ctx context.Context, rawSession string, autoKey bool) (*Lease, *ssh.Session, error) {
	lease, err := p.AcquireForTerminal(ctx, rawSession, autoKey)
	if err != nil {
		return nil, nil, err
	}
	return p.openSessionWithScaleOut(ctx, rawSession, laneData, lease)
}

func (p *Pool) acquireDirectSSH(ctx context.Context, session, lane string, autoKey, forceNew bool) (*Lease, error) {
	laneKey := session + "::" + lane
	maxCh := p.directMaxChannels
	if maxCh <= 0 {
		maxCh = defaultDirectMaxChannels
	}

	for {
		p.mu.Lock()
		list := p.sshLanes[laneKey]
		if !forceNew {
			var best *poolEntry
			for _, ent := range list {
				if ent.closed || ent.refs >= maxCh {
					continue
				}
				if best == nil || ent.refs < best.refs {
					best = ent
				}
			}
			if best != nil {
				if best.idleTimer != nil {
					best.idleTimer.Stop()
					best.idleTimer = nil
				}
				best.refs++
				p.mu.Unlock()
				return p.newDirectLease(laneKey, best), nil
			}
		}

		// Coalesce initial concurrent dials only when the lane has no active entries yet and !forceNew.
		if !forceNew && len(list) == 0 {
			if call, ok := p.inflight[laneKey]; ok {
				p.mu.Unlock()
				select {
				case <-call.done:
					if call.err != nil {
						return nil, call.err
					}
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}

		var call *dialCall
		if !forceNew && len(list) == 0 {
			call = &dialCall{done: make(chan struct{})}
			p.inflight[laneKey] = call
		}
		p.mu.Unlock()

		return func() (*Lease, error) {
			completed := false
			defer func() {
				if completed || call == nil {
					return
				}
				p.mu.Lock()
				if cur, ok := p.inflight[laneKey]; ok && cur == call {
					delete(p.inflight, laneKey)
				}
				call.err = errors.New("ssh dial aborted")
				close(call.done)
				p.mu.Unlock()
			}()

			client, cleanup, err := p.dialFn(ctx, session, autoKey)

			p.mu.Lock()
			if call != nil {
				if cur, ok := p.inflight[laneKey]; ok && cur == call {
					delete(p.inflight, laneKey)
				}
			}
			if err != nil {
				if call != nil {
					call.err = err
					completed = true
					close(call.done)
				}
				p.mu.Unlock()
				return nil, err
			}

			ent := &poolEntry{
				session:     session,
				client:      client,
				cleanup:     cleanup,
				connectedAt: time.Now(),
				refs:        1,
			}
			p.sshLanes[laneKey] = append(p.sshLanes[laneKey], ent)
			if call != nil {
				call.res = &dialResult{client: client, cleanup: cleanup}
				completed = true
				close(call.done)
			}
			p.mu.Unlock()

			go p.watchDirectEntry(laneKey, ent)
			return p.newDirectLease(laneKey, ent), nil
		}()
	}
}

func (p *Pool) newDirectLease(laneKey string, ent *poolEntry) *Lease {
	return &Lease{
		client: ent.client,
		releaseFn: func() {
			p.releaseDirectEntry(laneKey, ent)
		},
	}
}

func (p *Pool) releaseDirectEntry(laneKey string, ent *poolEntry) {
	p.mu.Lock()
	if ent.closed {
		p.mu.Unlock()
		return
	}
	if ent.refs > 0 {
		ent.refs--
	}
	if ent.refs == 0 {
		grace := p.directIdleGrace
		if grace <= 0 {
			p.removeDirectEntryLocked(laneKey, ent)
			ent.closed = true
			p.mu.Unlock()
			if ent.cleanup != nil {
				ent.cleanup()
			}
			return
		}
		ent.idleTimer = time.AfterFunc(grace, func() {
			p.closeDirectIfIdle(laneKey, ent)
		})
	}
	p.mu.Unlock()
}

func (p *Pool) removeDirectEntryLocked(laneKey string, ent *poolEntry) {
	list := p.sshLanes[laneKey]
	if len(list) == 0 {
		return
	}
	filtered := list[:0]
	for _, item := range list {
		if item != ent {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 {
		delete(p.sshLanes, laneKey)
	} else {
		p.sshLanes[laneKey] = filtered
	}
}

func (p *Pool) closeDirectIfIdle(laneKey string, ent *poolEntry) {
	p.mu.Lock()
	if ent.closed || ent.refs > 0 {
		p.mu.Unlock()
		return
	}
	p.removeDirectEntryLocked(laneKey, ent)
	ent.closed = true
	p.mu.Unlock()

	if ent.cleanup != nil {
		ent.cleanup()
	}
}

func (p *Pool) evictDirectEntry(laneKey string, ent *poolEntry) {
	p.mu.Lock()
	if ent.closed {
		p.mu.Unlock()
		return
	}
	if ent.idleTimer != nil {
		ent.idleTimer.Stop()
		ent.idleTimer = nil
	}
	p.removeDirectEntryLocked(laneKey, ent)
	ent.closed = true
	p.mu.Unlock()

	if ent.cleanup != nil {
		ent.cleanup()
	}
}

func (p *Pool) watchDirectEntry(laneKey string, ent *poolEntry) {
	if ent.client == nil {
		return
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- ent.client.Wait()
	}()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-waitDone:
			p.evictDirectEntry(laneKey, ent)
			return
		case <-ticker.C:
			p.mu.Lock()
			isClosed := ent.closed
			p.mu.Unlock()
			if isClosed {
				return
			}
			probeDone := make(chan error, 1)
			go func() {
				_, _, err := ent.client.SendRequest("keepalive@openssh.com", true, nil)
				probeDone <- err
			}()
			timer := time.NewTimer(10 * time.Second)
			select {
			case err := <-probeDone:
				timer.Stop()
				if err != nil {
					p.evictDirectEntry(laneKey, ent)
					return
				}
			case <-timer.C:
				p.evictDirectEntry(laneKey, ent)
				return
			case <-waitDone:
				timer.Stop()
				p.evictDirectEntry(laneKey, ent)
				return
			}
		}
	}
}

func isDirectSSHSession(session string) bool {
	nk, err := nodes.ParseNodeKey(session)
	return err == nil && nk.Provider == nodes.ProviderSSH
}

func (p *Pool) openSessionWithScaleOut(ctx context.Context, session, lane string, lease *Lease) (*Lease, *ssh.Session, error) {
	sess, err := lease.Client().NewSession()
	if err == nil || !isDirectSSHSession(session) {
		return lease, sess, err
	}
	// On direct SSH nodes, server MaxSessions may be lower than directMaxChannels; open an overflow client and retry.
	overflowLease, acqErr := p.acquireDirectSSH(ctx, session, lane, false, true)
	if acqErr != nil {
		return lease, nil, err
	}
	sess2, err2 := overflowLease.Client().NewSession()
	if err2 != nil {
		overflowLease.Release()
		return lease, nil, err2
	}
	lease.Release()
	return overflowLease, sess2, nil
}

func (p *Pool) newLease(session string, ent *poolEntry) *Lease {
	return &Lease{
		client: ent.client,
		releaseFn: func() {
			p.releaseEntry(session, ent)
		},
	}
}

func (p *Pool) releaseEntry(session string, ent *poolEntry) {
	p.mu.Lock()
	if ent.closed {
		p.mu.Unlock()
		return
	}
	if ent.refs > 0 {
		ent.refs--
	}
	if ent.refs == 0 && p.entries[session] == ent {
		grace := p.idleGrace
		if grace <= 0 {
			delete(p.entries, session)
			ent.closed = true
			p.mu.Unlock()
			if ent.cleanup != nil {
				ent.cleanup()
			}
			return
		}
		ent.idleTimer = time.AfterFunc(grace, func() {
			p.closeIfIdle(session, ent)
		})
	}
	p.mu.Unlock()
}

func (p *Pool) closeIfIdle(session string, ent *poolEntry) {
	p.mu.Lock()
	if ent.closed || ent.refs > 0 || p.entries[session] != ent {
		p.mu.Unlock()
		return
	}
	delete(p.entries, session)
	ent.closed = true
	p.mu.Unlock()

	if ent.cleanup != nil {
		ent.cleanup()
	}
}

func (p *Pool) watchEntry(session string, ent *poolEntry) {
	if ent.client == nil {
		return
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- ent.client.Wait()
	}()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-waitDone:
			p.evictEntry(session, ent)
			return
		case <-ticker.C:
			p.mu.Lock()
			isClosed := ent.closed
			p.mu.Unlock()
			if isClosed {
				return
			}
			probeDone := make(chan error, 1)
			go func() {
				_, _, err := ent.client.SendRequest("keepalive@openssh.com", true, nil)
				probeDone <- err
			}()
			timer := time.NewTimer(10 * time.Second)
			select {
			case err := <-probeDone:
				timer.Stop()
				if err != nil {
					p.evictEntry(session, ent)
					return
				}
			case <-timer.C:
				p.evictEntry(session, ent)
				return
			case <-waitDone:
				timer.Stop()
				p.evictEntry(session, ent)
				return
			}
		}
	}
}

// probeAndEvictIfHung checks whether a pooled SSH connection is still responsive
// after an operation times out, evicting the tunnel if keepalive hangs or fails.
func (p *Pool) probeAndEvictIfHung(rawSession string, client *ssh.Client) {
	if client == nil {
		return
	}
	session := canonicalSessionKey(rawSession)
	p.mu.Lock()
	var targetEnt *poolEntry
	var directLaneKey string
	if ent, ok := p.entries[session]; ok && !ent.closed && ent.client == client {
		targetEnt = ent
	} else {
		for _, lane := range []string{laneControl, laneData} {
			lk := session + "::" + lane
			for _, ent := range p.sshLanes[lk] {
				if !ent.closed && ent.client == client {
					targetEnt = ent
					directLaneKey = lk
					break
				}
			}
			if targetEnt != nil {
				break
			}
		}
	}
	p.mu.Unlock()
	if targetEnt == nil {
		return
	}

	probeDone := make(chan error, 1)
	go func() {
		_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
		probeDone <- err
	}()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	select {
	case err := <-probeDone:
		if err != nil {
			if directLaneKey != "" {
				p.evictDirectEntry(directLaneKey, targetEnt)
			} else {
				p.evictEntry(session, targetEnt)
			}
		}
	case <-timer.C:
		if directLaneKey != "" {
			p.evictDirectEntry(directLaneKey, targetEnt)
		} else {
			p.evictEntry(session, targetEnt)
		}
	}
}

func (p *Pool) evictEntry(session string, ent *poolEntry) {
	p.mu.Lock()
	if ent.closed {
		p.mu.Unlock()
		return
	}
	if ent.idleTimer != nil {
		ent.idleTimer.Stop()
		ent.idleTimer = nil
	}
	if p.entries[session] == ent {
		delete(p.entries, session)
	}
	ent.closed = true
	p.mu.Unlock()

	if ent.cleanup != nil {
		ent.cleanup()
	}
}

// Status returns the current tunnel state for a session (Colab single tunnel; non-Colab aggregates lanes if active).
func (p *Pool) Status(rawSession string) TunnelStatus {
	session := canonicalSessionKey(rawSession)
	p.mu.Lock()
	defer p.mu.Unlock()
	if ent, ok := p.entries[session]; ok && !ent.closed {
		ts := ent.connectedAt
		return TunnelStatus{
			Session:        session,
			Active:         true,
			ActiveChannels: ent.refs,
			ConnectedAt:    &ts,
			IdleTimeoutSec: int(p.idleGrace.Seconds()),
		}
	}
	if isDirectSSHSession(session) {
		var totalRefs int
		var earliest *time.Time
		active := false
		for _, lane := range []string{laneControl, laneData} {
			for _, ent := range p.sshLanes[session+"::"+lane] {
				if ent.closed {
					continue
				}
				active = true
				totalRefs += ent.refs
				ts := ent.connectedAt
				if earliest == nil || ts.Before(*earliest) {
					earliest = &ts
				}
			}
		}
		if active {
			return TunnelStatus{
				Session:        session,
				Active:         true,
				ActiveChannels: totalRefs,
				ConnectedAt:    earliest,
				IdleTimeoutSec: int(p.directIdleGrace.Seconds()),
			}
		}
		return TunnelStatus{
			Session:        session,
			Active:         false,
			IdleTimeoutSec: int(p.directIdleGrace.Seconds()),
		}
	}
	return TunnelStatus{
		Session:        session,
		Active:         false,
		IdleTimeoutSec: int(p.idleGrace.Seconds()),
	}
}

// Disconnect closes all active pooled SSH connections for a session. For Colab this frees the 1/1 SSH slot;
// for direct SSH nodes it tears down both control and data lanes. Remote tmux processes keep running undisturbed.
func (p *Pool) Disconnect(rawSession string) bool {
	session := canonicalSessionKey(rawSession)
	p.mu.Lock()
	delete(p.unsupported, session)
	var toClose []*poolEntry
	if ent, ok := p.entries[session]; ok && !ent.closed {
		if ent.idleTimer != nil {
			ent.idleTimer.Stop()
			ent.idleTimer = nil
		}
		delete(p.entries, session)
		ent.closed = true
		toClose = append(toClose, ent)
	}
	for _, lane := range []string{laneControl, laneData} {
		lk := session + "::" + lane
		for _, ent := range p.sshLanes[lk] {
			if ent.closed {
				continue
			}
			if ent.idleTimer != nil {
				ent.idleTimer.Stop()
				ent.idleTimer = nil
			}
			ent.closed = true
			toClose = append(toClose, ent)
		}
		delete(p.sshLanes, lk)
	}
	p.unsupported = make(map[string]unsupportedSSHEntry)
	p.mu.Unlock()

	for _, ent := range toClose {
		if ent.cleanup != nil {
			ent.cleanup()
		}
	}
	return len(toClose) > 0
}

// DisconnectAccount closes all pooled SSH tunnels belonging to accountID and returns the closed count.
func (p *Pool) DisconnectAccount(accountID string) int {
	want := strings.ToLower(strings.TrimSpace(accountID))
	if want == "" {
		want = config.DefaultSystemAccountID
	}
	p.mu.Lock()
	for k := range p.unsupported {
		ref, err := colab.ParseSessionRef(k, config.DefaultSystemAccountID)
		if err == nil && ref.AccountID == want {
			delete(p.unsupported, k)
		}
	}
	var toClose []*poolEntry
	for k, ent := range p.entries {
		ref, err := colab.ParseSessionRef(k, config.DefaultSystemAccountID)
		if err != nil || ref.AccountID != want {
			continue
		}
		if ent.idleTimer != nil {
			ent.idleTimer.Stop()
			ent.idleTimer = nil
		}
		ent.closed = true
		delete(p.entries, k)
		toClose = append(toClose, ent)
	}
	p.mu.Unlock()

	for _, ent := range toClose {
		if ent.cleanup != nil {
			ent.cleanup()
		}
	}
	return len(toClose)
}

// Shutdown closes all pooled SSH tunnels on server shutdown.
func (p *Pool) Shutdown() {
	p.mu.Lock()
	list := make([]*poolEntry, 0, len(p.entries))
	for k, ent := range p.entries {
		if ent.idleTimer != nil {
			ent.idleTimer.Stop()
			ent.idleTimer = nil
		}
		ent.closed = true
		delete(p.entries, k)
		list = append(list, ent)
	}
	for lk, ents := range p.sshLanes {
		for _, ent := range ents {
			if ent.idleTimer != nil {
				ent.idleTimer.Stop()
				ent.idleTimer = nil
			}
			ent.closed = true
			list = append(list, ent)
		}
		delete(p.sshLanes, lk)
	}
	p.unsupported = make(map[string]unsupportedSSHEntry)
	p.mu.Unlock()

	for _, ent := range list {
		if ent.cleanup != nil {
			ent.cleanup()
		}
	}
}

func (p *Pool) dialReal(ctx context.Context, rawSession string, autoKey bool) (*ssh.Client, func(), error) {
	nk, err := p.requireOnlineTarget(rawSession)
	if err != nil {
		return nil, nil, err
	}
	if nk.Provider == nodes.ProviderSSH {
		node, ok := p.store.GetSSHNode(nk.ID)
		if !ok {
			return nil, nil, fmt.Errorf("SSH 节点 %q 不存在", nk.ID)
		}
		client, _, err := dialDirectSSH(ctx, node, p.store, autoKey)
		if err != nil {
			return nil, nil, err
		}
		return client, func() { _ = client.Close() }, nil
	}

	ref := colab.SessionRef{AccountID: nk.AccountID, SessionName: nk.ID}

	// Verify live server status right before spawning `colab ssh --proxy-mode` to prevent auto-create.
	checkCtx, checkCancel := context.WithTimeout(ctx, 15*time.Second)
	stRes, stErr := p.runner.Run(checkCtx, colab.RunOptions{AccountID: ref.AccountID}, "status", "-s", ref.SessionName)
	checkCancel()
	if stErr != nil || len(colab.ParseStatusOutput(stRes.Stdout)) == 0 || !colab.HasLocalSession(p.store.ResolveAccountSessionFilePath(ref.AccountID), ref.SessionName) {
		return nil, nil, fmt.Errorf("会话 %q 在 Colab 服务端已离线或无法确认在线状态，为防止自动创建默认 CPU 实例，已拒绝建立 SSH 管道", ref.StorageKey())
	}

	signer, keyPath, err := p.store.ResolveSSHSigner(autoKey)
	if err != nil {
		return nil, nil, err
	}
	if proxyURL, token, hasProxy := colab.GetLocalSessionProxy(p.store.ResolveAccountSessionFilePath(ref.AccountID), ref.SessionName); hasProxy {
		return p.dialColabWebSocketSSH(ctx, ref, proxyURL, token, signer)
	}
	bin, err := p.store.ResolveColabBin()
	if err != nil {
		return nil, nil, errors.New("未找到 colab 可执行文件，请检查系统设置")
	}

	// Subprocess lifetime belongs to the shared pool, not any single caller request context.
	procCtx, procCancel := context.WithCancel(context.Background())
	args := p.runner.BuildCommandArgsForAccount(ref.AccountID, "ssh", "--proxy-mode", "-s", ref.SessionName, "-i", keyPath)
	cmd := exec.CommandContext(procCtx, bin, args...)
	cmd.Env = p.store.BuildSubprocessEnvForAccount(ref.AccountID)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		procCancel()
		return nil, nil, fmt.Errorf("创建终端输出管道失败: %w", err)
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, nil, fmt.Errorf("创建终端输入管道失败: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		procCancel()
		return nil, nil, fmt.Errorf("创建终端错误管道失败: %w", err)
	}

	if err := cmd.Start(); err != nil {
		procCancel()
		return nil, nil, fmt.Errorf("启动 colab ssh 代理失败: %w", err)
	}

	var stderrMu sync.Mutex
	var stderrLines []string
	go func() {
		scanner := bufio.NewScanner(stderrPipe)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line != "" {
				stderrMu.Lock()
				stderrLines = append(stderrLines, line)
				stderrMu.Unlock()
			}
		}
	}()

	var pipeConn *PipeConn
	var client *ssh.Client
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			if client != nil {
				_ = client.Close()
			}
			if pipeConn != nil {
				_ = pipeConn.Close()
			}
			procCancel()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}

	pipeConn = NewPipeConn(stdoutPipe, stdinPipe, func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})

	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-handshakeDone:
		case <-ctx.Done():
			_ = pipeConn.Close()
		}
	}()

	sshCfg := &ssh.ClientConfig{
		User: "root",
		Auth: []ssh.AuthMethod{
			ssh.PublicKeys(signer),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         25 * time.Second,
	}

	sshConn, chans, reqs, err := ssh.NewClientConn(pipeConn, "colab-runtime:22", sshCfg)
	close(handshakeDone)
	if err != nil {
		time.Sleep(120 * time.Millisecond)
		stderrMu.Lock()
		errText := strings.Join(stderrLines, "\n")
		stderrMu.Unlock()
		cleanup()

		hint := colab.TranslateError(errText, "", 1)
		if hint != "" && hint != errText {
			return nil, nil, errors.New(hint)
		}
		if errText != "" {
			return nil, nil, errors.New("SSH 握手失败: " + errText)
		}
		return nil, nil, errors.New("SSH 握手失败: " + err.Error())
	}

	client = ssh.NewClient(sshConn, chans, reqs)
	return client, cleanup, nil
}

// Exec runs a short-lived non-PTY command on an ephemeral channel over the session's control SSH tunnel.
func (p *Pool) Exec(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	lease, err := p.Acquire(ctx, session, false)
	if err != nil {
		return "", "", err
	}
	defer func() {
		if lease != nil {
			lease.Release()
		}
	}()

	type newSessionResult struct {
		lease *Lease
		sess  *ssh.Session
		err   error
	}
	origLease := lease
	sessCh := make(chan newSessionResult, 1)
	go func(curLease *Lease) {
		nextLease, s, sErr := p.openSessionWithScaleOut(ctx, session, laneControl, curLease)
		sessCh <- newSessionResult{lease: nextLease, sess: s, err: sErr}
	}(origLease)

	var sess *ssh.Session
	select {
	case res := <-sessCh:
		if res.lease != nil {
			lease = res.lease
		}
		if res.err != nil {
			return "", "", res.err
		}
		sess = res.sess
	case <-ctx.Done():
		go func() {
			res := <-sessCh
			if res.sess != nil {
				_ = res.sess.Close()
			}
			if res.lease != nil && res.lease != origLease {
				res.lease.Release()
			}
		}()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			go p.probeAndEvictIfHung(session, origLease.Client())
		}
		return "", "", ctx.Err()
	}
	defer sess.Close()
	client := lease.Client()

	stdout := &boundedBuffer{max: 8 * 1024 * 1024}
	stderr := &boundedBuffer{max: 4 * 1024 * 1024}
	sess.Stdout = stdout
	sess.Stderr = stderr
	if stdin != nil {
		sess.Stdin = stdin
	}

	execCmd := p.wrapNodeCommand(session, command)
	done := make(chan error, 1)
	go func() {
		done <- sess.Run(execCmd)
	}()

	select {
	case runErr := <-done:
		return stdout.String(), stderr.String(), runErr
	case <-ctx.Done():
		_ = sess.Close()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			go p.probeAndEvictIfHung(session, client)
		}
		return stdout.String(), stderr.String(), ctx.Err()
	}
}

func parseReadStreamStatOutput(raw string) (isDir bool, isRegular bool, size int64, readable bool, err error) {
	parts := strings.Split(strings.TrimSpace(raw), "|")
	if len(parts) < 2 {
		return false, false, 0, false, errors.New("无法解析远端文件大小信息")
	}
	fileType := strings.ToLower(strings.TrimSpace(parts[0]))
	isDir = strings.Contains(fileType, "directory")
	isRegular = strings.Contains(fileType, "regular")
	size, err = strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil {
		return false, false, 0, false, fmt.Errorf("解析文件大小失败: %w", err)
	}
	readable = true
	if len(parts) >= 3 {
		readable = strings.TrimSpace(parts[2]) != "N"
	}
	return isDir, isRegular, size, readable, nil
}

func buildReadStreamCommand(remotePath string, isRegular bool, size int64) string {
	quoted := shellQuote(remotePath)
	if isRegular && size > 0 {
		// Cap rapidly growing regular files (such as active logs) at the stat-time
		// snapshot size so the download always reaches a clean EOF.
		return fmt.Sprintf("head -c %d < %s", size, quoted)
	}
	return fmt.Sprintf("cat < %s", quoted)
}

type sshStreamReadCloser struct {
	stdout     io.Reader
	sess       *ssh.Session
	errBuf     *bytes.Buffer
	remotePath string
	ctx        context.Context
	waitOnce   sync.Once
	waitErr    error
	closed     atomic.Bool
	releaseFn  func()
}

func (r *sshStreamReadCloser) wait() error {
	r.waitOnce.Do(func() {
		r.waitErr = r.sess.Wait()
	})
	return r.waitErr
}

func (r *sshStreamReadCloser) Read(p []byte) (int, error) {
	n, err := r.stdout.Read(p)
	if err == io.EOF && !r.closed.Load() && r.ctx.Err() == nil {
		if wErr := r.wait(); wErr != nil {
			msg := strings.TrimSpace(r.errBuf.String())
			if msg == "" {
				msg = wErr.Error()
			}
			return n, fmt.Errorf("读取远端文件 %s 失败: %s", r.remotePath, msg)
		}
	}
	return n, err
}

func (r *sshStreamReadCloser) Close() error {
	if r.releaseFn != nil {
		r.releaseFn()
	}
	return nil
}

// OpenReadStream stats a remote file and returns a zero-buffering binary stream bounded to a snapshot for growing regular files.
func (p *Pool) OpenReadStream(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
	lease, err := p.AcquireForData(ctx, session, false)
	if err != nil {
		return 0, nil, nil, err
	}

	// Step 1: stat + readability check over data/shared channel
	var statSess *ssh.Session
	lease, statSess, err = p.openSessionWithScaleOut(ctx, session, laneData, lease)
	if err != nil {
		lease.Release()
		return 0, nil, nil, err
	}
	var statOut, statErr bytes.Buffer
	statSess.Stdout = &statOut
	statSess.Stderr = &statErr
	statCmd := p.wrapNodeCommand(
		session,
		fmt.Sprintf(
			"p=%s; out=$(stat -L -c '%%F|%%s' -- \"$p\") || exit $?; if [ -r \"$p\" ]; then printf '%%s|R\\n' \"$out\"; else printf '%%s|N\\n' \"$out\"; fi",
			shellQuote(remotePath),
		),
	)
	stopStatWatch := context.AfterFunc(ctx, func() {
		_ = statSess.Close()
	})
	runErr := statSess.Run(statCmd)
	stopStatWatch()
	_ = statSess.Close()
	if runErr != nil {
		lease.Release()
		if ctx.Err() != nil {
			return 0, nil, nil, ctx.Err()
		}
		msg := strings.TrimSpace(statErr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		return 0, nil, nil, fmt.Errorf("无法读取远端文件 %s: %s", remotePath, msg)
	}

	isDir, isRegular, size, readable, parseErr := parseReadStreamStatOutput(statOut.String())
	if parseErr != nil {
		lease.Release()
		return 0, nil, nil, parseErr
	}
	if isDir {
		lease.Release()
		return 0, nil, nil, errors.New("暂不支持直接下载整个目录，请先使用「打包 ZIP」后下载")
	}
	if !readable {
		lease.Release()
		return 0, nil, nil, fmt.Errorf("无法读取远端文件 %s: 权限不足 (Permission denied)", remotePath)
	}

	// Step 2: open streaming binary channel
	var streamSess *ssh.Session
	lease, streamSess, err = p.openSessionWithScaleOut(ctx, session, laneData, lease)
	if err != nil {
		lease.Release()
		return 0, nil, nil, err
	}
	stdout, err := streamSess.StdoutPipe()
	if err != nil {
		_ = streamSess.Close()
		lease.Release()
		return 0, nil, nil, err
	}
	var errBuf bytes.Buffer
	streamSess.Stderr = &errBuf

	readCmd := p.wrapNodeCommand(session, buildReadStreamCommand(remotePath, isRegular, size))
	if err := streamSess.Start(readCmd); err != nil {
		_ = streamSess.Close()
		lease.Release()
		return 0, nil, nil, err
	}

	stopStreamWatch := context.AfterFunc(ctx, func() {
		_ = streamSess.Close()
	})
	rc := &sshStreamReadCloser{
		stdout:     stdout,
		sess:       streamSess,
		errBuf:     &errBuf,
		remotePath: remotePath,
		ctx:        ctx,
	}

	var closeOnce sync.Once
	releaseFn := func() {
		closeOnce.Do(func() {
			rc.closed.Store(true)
			stopStreamWatch()
			_ = streamSess.Close()
			waitDone := make(chan struct{})
			go func() {
				_ = rc.wait()
				close(waitDone)
			}()
			select {
			case <-waitDone:
			case <-time.After(3 * time.Second):
			}
			lease.Release()
		})
	}
	rc.releaseFn = releaseFn
	return size, rc, releaseFn, nil
}

// OpenWriteStream streams data directly into a remote file atomically over the shared SSH tunnel.
// It acquires the SSH lease and starts the remote write process BEFORE reading any byte from r
// so callers can safely fall back if SSH setup fails.
func (p *Pool) OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error {
	lease, err := p.AcquireForData(ctx, session, false)
	if err != nil {
		return err
	}
	defer func() {
		if lease != nil {
			lease.Release()
		}
	}()

	var sess *ssh.Session
	lease, sess, err = p.openSessionWithScaleOut(ctx, session, laneData, lease)
	if err != nil {
		return err
	}
	defer sess.Close()

	stdinPipe, err := sess.StdinPipe()
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	sess.Stderr = &errBuf

	parent := path.Dir(remotePath)
	tmpPath := fmt.Sprintf("%s.%d.colabweb.tmp", remotePath, time.Now().UnixNano())
	remoteCmd := p.wrapNodeCommand(session, fmt.Sprintf(
		"set -e; mkdir -p -- %s; trap 'rm -f -- %s' ERR; cat > %s; mv -f -- %s %s",
		shellQuote(parent),
		shellQuote(tmpPath),
		shellQuote(tmpPath),
		shellQuote(tmpPath),
		shellQuote(remotePath),
	))
	if err := sess.Start(remoteCmd); err != nil {
		return err
	}

	if _, copyErr := io.Copy(stdinPipe, r); copyErr != nil {
		_ = stdinPipe.Close()
		_ = sess.Wait()
		return copyErr
	}
	if err := stdinPipe.Close(); err != nil {
		_ = sess.Wait()
		return err
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- sess.Wait()
	}()

	select {
	case waitErr := <-waitCh:
		if waitErr != nil {
			msg := strings.TrimSpace(errBuf.String())
			if msg != "" {
				return fmt.Errorf("SSH 流式写入失败: %s", msg)
			}
			return waitErr
		}
		return nil
	case <-ctx.Done():
		_ = sess.Close()
		return ctx.Err()
	}
}

// CommandStream represents a long-lived multiplexed SSH command stream with stdin EOF close notification.
type CommandStream struct {
	Stdout         io.ReadCloser
	StderrSnapshot func() string
	Wait           func() error
	Close          func()
}

type boundedBuffer struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return len(p), nil
	}
	if b.buf.Len()+len(p) > b.max {
		keep := b.max - len(p)
		if keep <= 0 {
			b.buf.Reset()
			if len(p) > b.max {
				b.buf.Write(p[len(p)-b.max:])
			} else {
				b.buf.Write(p)
			}
			return len(p), nil
		}
		cur := b.buf.Bytes()
		b.buf.Reset()
		b.buf.Write(cur[len(cur)-keep:])
	}
	return b.buf.Write(p)
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// OpenCommandStream starts a long-lived remote command over the shared SSH tunnel.
// Closing the returned stream closes stdin (signaling EOF to the remote process), tears down the SSH session, and releases the tunnel lease.
func (p *Pool) OpenCommandStream(ctx context.Context, session, command string) (*CommandStream, error) {
	lease, err := p.Acquire(ctx, session, false)
	if err != nil {
		return nil, err
	}

	var sess *ssh.Session
	lease, sess, err = p.openSessionWithScaleOut(ctx, session, laneControl, lease)
	if err != nil {
		lease.Release()
		return nil, err
	}

	stdinPipe, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		lease.Release()
		return nil, err
	}
	stdoutPipe, err := sess.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		_ = sess.Close()
		lease.Release()
		return nil, err
	}

	errBuf := &boundedBuffer{max: 16 * 1024}
	sess.Stderr = errBuf

	if err := sess.Start(p.wrapNodeCommand(session, command)); err != nil {
		_ = stdinPipe.Close()
		_ = sess.Close()
		lease.Release()
		return nil, err
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- sess.Wait()
		close(waitDone)
	}()

	var waitOnce sync.Once
	var waitErr error
	waitFn := func() error {
		waitOnce.Do(func() {
			waitErr = <-waitDone
		})
		return waitErr
	}

	var closeOnce sync.Once
	closeFn := func() {
		closeOnce.Do(func() {
			_ = stdinPipe.Close()
			select {
			case <-waitDone:
			case <-time.After(400 * time.Millisecond):
				_ = sess.Close()
				select {
				case <-waitDone:
				case <-time.After(400 * time.Millisecond):
				}
			}
			_ = sess.Close()
			lease.Release()
		})
	}

	watchCtx, stopWatch := context.WithCancel(context.Background())
	go func() {
		select {
		case <-ctx.Done():
			closeFn()
		case <-watchCtx.Done():
		}
	}()

	return &CommandStream{
		Stdout: io.NopCloser(stdoutPipe),
		StderrSnapshot: func() string {
			return errBuf.String()
		},
		Wait: func() error {
			err := waitFn()
			stopWatch()
			return err
		},
		Close: func() {
			stopWatch()
			closeFn()
		},
	}, nil
}
