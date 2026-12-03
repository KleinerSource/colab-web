package sshpool

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"golang.org/x/crypto/ssh"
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
