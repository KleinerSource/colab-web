package sshpool

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

type noopRunner struct{}

func (n *noopRunner) BuildCommandArgs(args ...string) []string { return args }
func (n *noopRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (n *noopRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return colab.RunResult{}, nil
}
func (n *noopRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return colab.RunResult{}, nil
}

func TestPoolRejectsMissingSessionAndCoalescesDials(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	pool := NewPool(&noopRunner{}, store)
	pool.idleGrace = 100 * time.Millisecond
	defer pool.Shutdown()

	var dialCount atomic.Int32
	var cleaned atomic.Int32
	pool.dialFn = func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error) {
		dialCount.Add(1)
		time.Sleep(40 * time.Millisecond)
		return nil, func() { cleaned.Add(1) }, nil
	}

	// 1. Missing session must fail fast with 0 dials
	if _, err := pool.Acquire(context.Background(), "missing", false); err == nil || !strings.Contains(err.Error(), "已不存在") {
		t.Fatalf("expected missing session rejection, got %v", err)
	}
	if dialCount.Load() != 0 {
		t.Fatalf("expected 0 dials for missing session, got %d", dialCount.Load())
	}

	// 2. 5 concurrent Acquire calls for "g4" must coalesce into exactly 1 dial
	const n = 5
	leases := make([]*Lease, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(idx int) {
			defer wg.Done()
			l, acqErr := pool.Acquire(context.Background(), "g4", false)
			if acqErr != nil {
				t.Errorf("acquire %d failed: %v", idx, acqErr)
				return
			}
			leases[idx] = l
		}(i)
	}
	wg.Wait()

	if dialCount.Load() != 1 {
		t.Fatalf("expected 5 concurrent Acquire calls to share 1 dial, got %d", dialCount.Load())
	}
	st := pool.Status("g4")
	if !st.Active || st.ActiveChannels != n {
		t.Fatalf("expected Active=true ActiveChannels=%d, got %+v", n, st)
	}

	// 3. Releasing all leases triggers idle cleanup after grace period
	for _, l := range leases {
		l.Release()
	}
	if st2 := pool.Status("g4"); !st2.Active || st2.ActiveChannels != 0 {
		t.Fatalf("expected Active=true ActiveChannels=0 during idle grace, got %+v", st2)
	}

	// Explicit Disconnect tears down immediately
	if !pool.Disconnect("g4") {
		t.Fatalf("expected Disconnect to return true")
	}
	if st3 := pool.Status("g4"); st3.Active {
		t.Fatalf("expected Active=false after Disconnect, got %+v", st3)
	}
	if cleaned.Load() != 1 {
		t.Fatalf("expected cleanup called once, got %d", cleaned.Load())
	}
}

func TestOpenCommandStreamStreamsAndReleasesOnClose(t *testing.T) {
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var serverSawEOF atomic.Bool
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		_, chans, reqs, hsErr := ssh.NewServerConn(conn, srvCfg)
		if hsErr != nil {
			_ = conn.Close()
			return
		}
		go ssh.DiscardRequests(reqs)
		for newChan := range chans {
			if newChan.ChannelType() != "session" {
				_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			ch, chReqs, chErr := newChan.Accept()
			if chErr != nil {
				continue
			}
			go func(ch ssh.Channel, reqs <-chan *ssh.Request) {
				defer ch.Close()
				for req := range reqs {
					if req.Type == "exec" {
						if req.WantReply {
							_ = req.Reply(true, nil)
						}
						_, _ = io.WriteString(ch, "{\"type\":\"overview\",\"tick\":1}\n")
						_, _ = io.WriteString(ch.Stderr(), "sample-stderr\n")
						go func() {
							_, _ = io.Copy(io.Discard, ch)
							serverSawEOF.Store(true)
						}()
						for !serverSawEOF.Load() {
							time.Sleep(10 * time.Millisecond)
						}
						_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						return
					}
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
				}
			}(ch, chReqs)
		}
	}()

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	pool := NewPool(&noopRunner{}, store)
	defer pool.Shutdown()
	pool.dialFn = func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error) {
		c, dialErr := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
			User:            "root",
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         3 * time.Second,
		})
		if dialErr != nil {
			return nil, nil, dialErr
		}
		return c, func() { _ = c.Close() }, nil
	}

	stream, err := pool.OpenCommandStream(context.Background(), "g4", "colab-worker watch")
	if err != nil {
		t.Fatalf("OpenCommandStream failed: %v", err)
	}
	if st := pool.Status("g4"); !st.Active || st.ActiveChannels != 1 {
		t.Fatalf("expected ActiveChannels=1 while stream open, got %+v", st)
	}

	sc := bufio.NewScanner(stream.Stdout)
	if !sc.Scan() {
		t.Fatalf("expected one stdout NDJSON line, err=%v", sc.Err())
	}
	if !strings.Contains(sc.Text(), `"tick":1`) {
		t.Fatalf("unexpected line: %q", sc.Text())
	}

	// Wait briefly for stderr delivery, then close stream and confirm stdin EOF + refcount release.
	time.Sleep(30 * time.Millisecond)
	if gotErr := stream.StderrSnapshot(); !strings.Contains(gotErr, "sample-stderr") {
		t.Fatalf("expected stderr snapshot to contain sample-stderr, got %q", gotErr)
	}

	stream.Close()
	if err := stream.Wait(); err != nil {
		t.Fatalf("expected clean exit on Close, got %v", err)
	}
	if !serverSawEOF.Load() {
		t.Fatalf("expected remote command to observe stdin EOF on Close")
	}
	if st := pool.Status("g4"); st.ActiveChannels != 0 {
		t.Fatalf("expected ActiveChannels=0 after Close, got %+v", st)
	}
}

func TestDirectSSHLaneIsolationOverflowAndDisconnect(t *testing.T) {
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_, chans, reqs, hsErr := ssh.NewServerConn(conn, srvCfg)
			if hsErr != nil {
				_ = conn.Close()
				continue
			}
			go ssh.DiscardRequests(reqs)
			go func() {
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, chErr := newChan.Accept()
					if chErr != nil {
						continue
					}
					go func(ch ssh.Channel, reqs <-chan *ssh.Request) {
						defer ch.Close()
						for req := range reqs {
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
						}
					}(ch, chReqs)
				}
			}()
		}
	}()

	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "gpu-box",
		Host:    "10.0.0.10",
		User:    "ubuntu",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeKey := nodes.FormatSSHNodeKey(node.ID)

	pool := NewPool(&noopRunner{}, store)
	pool.directMaxChannels = 2
	pool.idleGrace = 200 * time.Millisecond
	defer pool.Shutdown()

	var dialCount atomic.Int32
	var cleanCount atomic.Int32
	pool.dialFn = func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error) {
		dialCount.Add(1)
		c, dialErr := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
			User:            "ubuntu",
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         3 * time.Second,
		})
		if dialErr != nil {
			return nil, nil, dialErr
		}
		return c, func() {
			cleanCount.Add(1)
			_ = c.Close()
		}, nil
	}

	ctx := context.Background()
	ctrlLease, err := pool.Acquire(ctx, nodeKey, false)
	if err != nil {
		t.Fatalf("Acquire(control) failed: %v", err)
	}
	defer ctrlLease.Release()

	data1, err := pool.AcquireForData(ctx, nodeKey, false)
	if err != nil {
		t.Fatalf("AcquireForData 1 failed: %v", err)
	}
	defer data1.Release()

	// Control and data lanes must live on distinct SSH clients.
	if ctrlLease.Client() == data1.Client() {
		t.Fatalf("expected direct SSH control and data lanes to use separate clients")
	}

	// Second data lease shares primary data connection (capacity=2).
	data2, err := pool.AcquireForData(ctx, nodeKey, false)
	if err != nil {
		t.Fatalf("AcquireForData 2 failed: %v", err)
	}
	defer data2.Release()
	if data1.Client() != data2.Client() {
		t.Fatalf("expected 2nd data lease to multiplex onto primary data client")
	}

	// 3rd data/terminal lease overflows directMaxChannels=2 and scales out to a fresh SSH client.
	termLease, termSess, err := pool.OpenTerminalSession(ctx, nodeKey, false)
	if err != nil {
		t.Fatalf("OpenTerminalSession overflow failed: %v", err)
	}
	defer func() {
		_ = termSess.Close()
		termLease.Release()
	}()
	if termLease.Client() == data1.Client() || termLease.Client() == ctrlLease.Client() {
		t.Fatalf("expected OpenTerminalSession to scale out to an overflow data client when primary hit capacity")
	}
	if got := dialCount.Load(); got != 3 {
		t.Fatalf("expected 3 SSH clients (1 control + 1 primary data + 1 overflow data), got %d", got)
	}
	if st := pool.Status(nodeKey); !st.Active || st.ActiveChannels != 4 {
		t.Fatalf("expected aggregated ActiveChannels=4 across direct lanes, got %+v", st)
	}

	// Disconnect tears down every control and data lane client for nodeKey.
	if !pool.Disconnect(nodeKey) {
		t.Fatalf("expected Disconnect to return true for direct SSH node")
	}
	if got := cleanCount.Load(); got != 3 {
		t.Fatalf("expected all 3 direct SSH clients cleaned on Disconnect, got %d", got)
	}
	if st := pool.Status(nodeKey); st.Active {
		t.Fatalf("expected Active=false after Disconnect, got %+v", st)
	}
}

func TestColabSSHUnavailableNegativeCache(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	pool := NewPool(&noopRunner{}, store)
	pool.unsupportedTTL = 30 * time.Second
	defer pool.Shutdown()

	var dialCount atomic.Int32
	ssh403Err := errors.New("Colab 运行时 SSH 通道被拒绝 (HTTP 403)：当前实例的 runtime-proxy token 无 SSH 权限，请改用 exec 通道或重建实例。")
	pool.dialFn = func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error) {
		dialCount.Add(1)
		return nil, nil, ssh403Err
	}

	if !IsColabSSHUnavailableError(ssh403Err) {
		t.Fatalf("expected IsColabSSHUnavailableError=true for 403 error")
	}
	if IsColabSSHUnavailableError(errors.New("network timeout")) {
		t.Fatalf("expected IsColabSSHUnavailableError=false for generic error")
	}

	// First Acquire triggers dialFn and caches the 403 error.
	if _, err := pool.Acquire(context.Background(), "g4", false); err == nil || !IsColabSSHUnavailableError(err) {
		t.Fatalf("expected cached 403 error, got %v", err)
	}
	// Second Acquire must fail immediately from negative cache without calling dialFn again.
	if _, err := pool.Acquire(context.Background(), "g4", false); err == nil || !IsColabSSHUnavailableError(err) {
		t.Fatalf("expected cached 403 error on second Acquire, got %v", err)
	}
	if got := dialCount.Load(); got != 1 {
		t.Fatalf("expected exactly 1 dial attempt due to negative cache, got %d", got)
	}

	// Disconnect clears the negative cache entry.
	pool.Disconnect("g4")
	if _, err := pool.Acquire(context.Background(), "g4", false); err == nil || !IsColabSSHUnavailableError(err) {
		t.Fatalf("expected 403 error after Disconnect re-dial, got %v", err)
	}
	if got := dialCount.Load(); got != 2 {
		t.Fatalf("expected second dial attempt after Disconnect cleared negative cache, got %d", got)
	}
}

type statusStubRunner struct {
	noopRunner
	stdout string
}

func (r *statusStubRunner) Run(_ context.Context, _ colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) > 0 && args[0] == "status" {
		return colab.RunResult{Stdout: r.stdout}, nil
	}
	return colab.RunResult{}, nil
}

func TestDialColabSSHOverWebSocketOmitsOriginAndRunsSSH(t *testing.T) {
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}

	var sawErr atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/colab/ssh" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Origin") != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Forbidden"}`))
			return
		}
		if got := r.URL.Query().Get("colab-runtime-proxy-token"); got != "tok-123" {
			sawErr.Store(fmt.Errorf("unexpected token query: %q", got))
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		agents := r.URL.Query()["colab-client-agent"]
		if len(agents) != 2 || agents[0] != "colab-cli" || agents[1] != "ssh-mode-proxy" {
			sawErr.Store(fmt.Errorf("unexpected agent query params: %v", agents))
			http.Error(w, "bad agent", http.StatusBadRequest)
			return
		}
		if got := r.Header.Get("X-Colab-Client-Agent"); got != "colab-cli" {
			sawErr.Store(fmt.Errorf("unexpected X-Colab-Client-Agent: %q", got))
			http.Error(w, "bad agent header", http.StatusBadRequest)
			return
		}
		pubHdr := r.Header.Get("X-Colab-Ssh-Pubkey")
		if !strings.HasPrefix(pubHdr, "ssh-ed25519 ") {
			sawErr.Store(fmt.Errorf("unexpected X-Colab-Ssh-Pubkey: %q", pubHdr))
			http.Error(w, "bad pubkey", http.StatusBadRequest)
			return
		}
		parsedPub, _, _, _, pubErr := ssh.ParseAuthorizedKey([]byte(pubHdr))
		if pubErr != nil {
			sawErr.Store(fmt.Errorf("ParseAuthorizedKey: %w", pubErr))
			http.Error(w, "invalid pubkey", http.StatusBadRequest)
			return
		}

		wsConn, acceptErr := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if acceptErr != nil {
			sawErr.Store(acceptErr)
			return
		}
		wsConn.SetReadLimit(-1)
		netConn := websocket.NetConn(r.Context(), wsConn, websocket.MessageBinary)
		defer netConn.Close()

		srvCfg := &ssh.ServerConfig{
			PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
				if string(key.Marshal()) != string(parsedPub.Marshal()) {
					return nil, errors.New("public key mismatch")
				}
				return &ssh.Permissions{}, nil
			},
		}
		srvCfg.AddHostKey(hostSigner)

		_, chans, reqs, hsErr := ssh.NewServerConn(netConn, srvCfg)
		if hsErr != nil {
			sawErr.Store(hsErr)
			return
		}
		go ssh.DiscardRequests(reqs)
		for newChan := range chans {
			if newChan.ChannelType() != "session" {
				_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			ch, chReqs, chErr := newChan.Accept()
			if chErr != nil {
				continue
			}
			go func(ch ssh.Channel, reqs <-chan *ssh.Request) {
				defer ch.Close()
				for req := range reqs {
					if req.Type != "exec" {
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
						continue
					}
					var cmdText string
					if len(req.Payload) >= 4 {
						ln := binary.BigEndian.Uint32(req.Payload[:4])
						if int(ln)+4 <= len(req.Payload) {
							cmdText = string(req.Payload[4 : 4+ln])
						}
					}
					if req.WantReply {
						_ = req.Reply(true, nil)
					}
					if cmdText == "echo hello-colab-ssh" {
						_, _ = io.WriteString(ch, "hello-colab-ssh\n")
					}
					var exitBuf [4]byte
					binary.BigEndian.PutUint32(exitBuf[:], 0)
					_, _ = ch.SendRequest("exit-status", false, exitBuf[:])
					return
				}
			}(ch, chReqs)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	sessJSON := fmt.Sprintf(`{"g4":{"name":"g4","url":%q,"token":"tok-123","endpoint":"gpu-1"}}`, srv.URL)
	if err := os.WriteFile(sessFile, []byte(sessJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.GenerateManagedEd25519Key(true); err != nil {
		t.Fatal(err)
	}

	runner := &statusStubRunner{
		stdout: "[g4] gpu-1 | Hardware: T4 | Shape: STANDARD | Variant: GPU | Status: IDLE\n",
	}
	pool := NewPool(runner, store)
	defer pool.Shutdown()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stdout, stderr, err := pool.Exec(ctx, "g4", "echo hello-colab-ssh", nil)
	if v := sawErr.Load(); v != nil {
		t.Fatalf("server reported error: %v", v)
	}
	if err != nil {
		t.Fatalf("pool.Exec failed: %v (stderr=%q)", err, stderr)
	}
	if stdout != "hello-colab-ssh\n" {
		t.Fatalf("unexpected stdout %q, want %q", stdout, "hello-colab-ssh\n")
	}
	if st := pool.Status("g4"); !st.Active {
		t.Fatalf("expected pool status Active=true after Colab WS SSH dial, got %+v", st)
	}
}

func TestDialColabSSHOverWebSocketMapsHTTP403And404(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "http403", status: http.StatusForbidden, body: `{"message":"Forbidden"}`},
		{name: "http404", status: http.StatusNotFound, body: "Not Found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			tmp := t.TempDir()
			sessFile := filepath.Join(tmp, "sessions.json")
			sessJSON := fmt.Sprintf(`{"g4":{"name":"g4","url":%q,"token":"tok-123","endpoint":"gpu-1"}}`, srv.URL)
			if err := os.WriteFile(sessFile, []byte(sessJSON), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
				SessionConfigPath: sessFile,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()

			if _, err := store.GenerateManagedEd25519Key(true); err != nil {
				t.Fatal(err)
			}

			runner := &statusStubRunner{
				stdout: "[g4] gpu-1 | Hardware: T4 | Shape: STANDARD | Variant: GPU | Status: IDLE\n",
			}
			pool := NewPool(runner, store)
			pool.unsupportedTTL = 30 * time.Second
			defer pool.Shutdown()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			_, err = pool.Acquire(ctx, "g4", false)
			if err == nil || !IsColabSSHUnavailableError(err) {
				t.Fatalf("expected IsColabSSHUnavailableError=true for status %d, got %v", tc.status, err)
			}

			_, err2 := pool.Acquire(ctx, "g4", false)
			if err2 == nil || !IsColabSSHUnavailableError(err2) {
				t.Fatalf("expected cached unavailable error on second Acquire, got %v", err2)
			}
			if got := hits.Load(); got != 1 {
				t.Fatalf("expected exactly 1 HTTP hit due to negative cache, got %d", got)
			}
		})
	}
}

func TestPoolAcquireSingleflightUnblocksOnDialPanic(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	pool := NewPool(&noopRunner{}, store)
	defer pool.Shutdown()

	var dialCalls atomic.Int32
	pool.dialFn = func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error) {
		if dialCalls.Add(1) == 1 {
			panic("simulated dialFn panic")
		}
		return nil, func() {}, nil
	}

	func() {
		defer func() {
			_ = recover()
		}()
		_, _ = pool.Acquire(context.Background(), "g4", false)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lease, err := pool.Acquire(ctx, "g4", false)
	if err != nil {
		t.Fatalf("second Acquire after dial panic failed: %v", err)
	}
	lease.Release()
}
