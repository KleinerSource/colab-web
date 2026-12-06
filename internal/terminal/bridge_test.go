package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

func TestSanitizeTabID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"term-1", "term-1"},
		{"tab_2", "tab_2"},
		{"A1", "A1"},
		{"", "main"},
		{"a;rm -rf /", "main"},
		{"../escape", "main"},
		{strings.Repeat("x", 33), "main"},
	}
	for _, tc := range cases {
		if got := sanitizeTabID(tc.in); got != tc.want {
			t.Fatalf("sanitizeTabID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildPersistentShellCommand(t *testing.T) {
	name1, cmd1 := buildPersistentShellCommand("term-1", 100, 30)
	if name1 != "cw_term-1" {
		t.Fatalf("expected persistName cw_term-1, got %q", name1)
	}
	for _, needle := range []string{
		`S="cw_term-1"`,
		`tmux has-session -t "=$S"`,
		`new-session -d -s "$S" -x 100 -y 30`,
		`exec tmux attach-session -d -t "=$S"`,
		`status off`,
		`history-limit 50000`,
		`mouse on`,
		`set-clipboard on`,
		`xterm*:clipboard`,
		`screen -D -R "$S"`,
		`trap '' HUP`,
	} {
		if !strings.Contains(cmd1, needle) {
			t.Fatalf("expected command to contain %q, got:\n%s", needle, cmd1)
		}
	}
	if strings.Contains(cmd1, "mouse off") {
		t.Fatalf("expected command not to disable mouse, got:\n%s", cmd1)
	}

	nameBad, cmdBad := buildPersistentShellCommand("; whoami", 0, 0)
	if nameBad != "cw_main" {
		t.Fatalf("expected malicious tabID to sanitize to cw_main, got %q", nameBad)
	}
	if strings.Contains(cmdBad, "whoami") {
		t.Fatalf("malicious tabID leaked into command: %s", cmdBad)
	}

	for _, taskTab := range []string{"jasna_deploy", "jasna_deadbeef", "dl_03769108"} {
		tName, tCmd := buildPersistentShellCommand(taskTab, 120, 32)
		if tName != "cw_"+taskTab {
			t.Fatalf("expected persistName cw_%s, got %q", taskTab, tName)
		}
		if strings.Contains(tCmd, "tmux new-session") {
			t.Fatalf("task tab %q must not create ghost tmux session when dead, got:\n%s", taskTab, tCmd)
		}
		for _, needle := range []string{
			`mouse on`,
			`status off`,
			`set-clipboard on`,
			`exec tmux attach-session -d -t "=$S"`,
		} {
			if !strings.Contains(tCmd, needle) {
				t.Fatalf("task tab %q command should contain %q, got:\n%s", taskTab, needle, tCmd)
			}
		}
	}
}

func TestBuildPersistentShellCommandForDirAndSSHConfig(t *testing.T) {
	_, cmd := buildPersistentShellCommandForDir("term-2", "~/jasna-workspace", 120, 32, false)
	if !strings.Contains(cmd, `WORKDIR="$HOME/"'jasna-workspace'`) {
		t.Fatalf("expected tilde workDir expansion, got:\n%s", cmd)
	}
	if !strings.Contains(cmd, `mkdir -p "$WORKDIR"`) {
		t.Fatalf("expected command to auto-create missing workDir, got:\n%s", cmd)
	}
	if strings.Contains(cmd, "apt-get") {
		t.Fatalf("expected no apt-get auto-install when autoInstallTmux=false, got:\n%s", cmd)
	}

	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:     "Debian Server",
		Enabled:  true,
		Host:     "192.168.10.20",
		Port:     2222,
		User:     "ubuntu",
		AuthType: config.SSHAuthPassword,
		Password: "pw",
		WorkDir:  "/data/videos",
	})
	if err != nil {
		t.Fatal(err)
	}

	key := nodes.FormatSSHNodeKey(node.ID)
	if !ValidateSession(key) || !ValidateSession(config.LocalNodeKey) {
		t.Fatal("ValidateSession should accept ssh and local node keys")
	}
	bundle := BuildSSHConfig(store, key)
	if !strings.Contains(bundle.SSHConfigText, "HostName 192.168.10.20") || !strings.Contains(bundle.SSHConfigText, "Port 2222") {
		t.Fatalf("unexpected SSHConfigText:\n%s", bundle.SSHConfigText)
	}
	if !strings.Contains(bundle.VSCodeCommand, "/data/videos") {
		t.Fatalf("expected VSCodeCommand with /data/videos, got %q", bundle.VSCodeCommand)
	}
}

type fakeExecRunner struct {
	mu      sync.Mutex
	calls   [][]string
	handler func(stdin string) (string, error)
}

func (f *fakeExecRunner) BuildCommandArgs(args ...string) []string { return args }
func (f *fakeExecRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (f *fakeExecRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string(nil), args...))
	f.mu.Unlock()
	var stdinStr string
	if opts.Stdin != nil {
		buf := new(strings.Builder)
		bufBytes := make([]byte, 4096)
		for {
			n, err := opts.Stdin.Read(bufBytes)
			if n > 0 {
				buf.Write(bufBytes[:n])
			}
			if err != nil {
				break
			}
		}
		stdinStr = buf.String()
	}
	if f.handler != nil {
		out, err := f.handler(stdinStr)
		return colab.RunResult{Stdout: out}, err
	}
	return colab.RunResult{}, nil
}
func (f *fakeExecRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return f.Run(ctx, opts, args...)
}

func TestParseExecShellOutput(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("/content/drive/MyDrive"))
	raw := "line 1\r\nline 2\n" + execShellSentinelPrefix + b64 + "__7__\n"
	out, cwd, rc := parseExecShellOutput(raw, "/content")
	if out != "line 1\nline 2" {
		t.Fatalf("unexpected parsed output: %q", out)
	}
	if cwd != "/content/drive/MyDrive" {
		t.Fatalf("unexpected parsed cwd: %q", cwd)
	}
	if rc != 7 {
		t.Fatalf("expected exitCode 7, got %d", rc)
	}
}

func TestColabJupyterTerminalFallback(t *testing.T) {
	gotInput := make(chan string, 4)
	jupyterSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/terminals":
			if r.Header.Get("X-Colab-Runtime-Proxy-Token") != "tok_123" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"1"}`))
		case r.URL.Path == "/terminals/websocket/1":
			c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer c.CloseNow()
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`["stdout","jupyter-pty-ready\r\n"]`))
			for {
				_, data, rErr := c.Read(r.Context())
				if rErr != nil {
					return
				}
				var frame []json.RawMessage
				if json.Unmarshal(data, &frame) == nil && len(frame) >= 2 {
					var kind, arg string
					if json.Unmarshal(frame[0], &kind) == nil && kind == "stdin" && json.Unmarshal(frame[1], &arg) == nil {
						gotInput <- arg
						if strings.Contains(arg, "ping-pty") {
							_ = c.Write(r.Context(), websocket.MessageText, []byte(`["stdout","pong-pty\r\n"]`))
							return
						}
					}
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer jupyterSrv.Close()

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	sessJSON := `{"gpu1":{"name":"gpu1","endpoint":"ep-1","url":"` + jupyterSrv.URL + `","token":"tok_123"}}`
	if err := os.WriteFile(sessFile, []byte(sessJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{SessionConfigPath: sessFile})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	bridge := NewBridge(&fakeExecRunner{}, store, nil)
	browserSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		var wMu sync.Mutex
		writeWSText := func(text string) {
			wMu.Lock()
			defer wMu.Unlock()
			_ = ws.Write(ctx, websocket.MessageText, []byte(text))
		}
		writeWSBinary := func(data []byte) {
			wMu.Lock()
			defer wMu.Unlock()
			_ = ws.Write(ctx, websocket.MessageBinary, data)
		}
		sendStatus := func(msg string) {
			writeWSText("\r\n" + msg + "\r\n")
		}
		nk, _ := nodes.ParseNodeKey("gpu1")
		bridge.handleColabSSHFallback(ctx, cancel, ws, nk, "main", "/content", 120, 32, writeWSText, writeWSBinary, sendStatus, sendStatus)
	}))
	defer browserSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(browserSrv.URL, "http")
	clientWS, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientWS.CloseNow()

	// Send marker stdin to verify bidirectional Jupyter PTY bridge
	_ = clientWS.Write(ctx, websocket.MessageText, []byte(`{"type":"input","data":"ping-pty\r"}`))

	var combined strings.Builder
	for {
		_, msg, rErr := clientWS.Read(ctx)
		if rErr != nil {
			break
		}
		combined.Write(msg)
		if strings.Contains(combined.String(), "pong-pty") {
			break
		}
	}
	out := combined.String()
	if !strings.Contains(out, "Jupyter 原生 PTY 终端") || !strings.Contains(out, "jupyter-pty-ready") || !strings.Contains(out, "pong-pty") {
		t.Fatalf("unexpected Jupyter PTY fallback output: %q", out)
	}
}

func TestColabExecFallbackTerminal(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	b64NextCwd := base64.StdEncoding.EncodeToString([]byte("/content/drive"))
	runner := &fakeExecRunner{
		handler: func(stdin string) (string, error) {
			return "hello-from-exec\n" + execShellSentinelPrefix + b64NextCwd + "__0__\n", nil
		},
	}
	bridge := NewBridge(runner, store, nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		var wMu sync.Mutex
		writeWSText := func(text string) {
			wMu.Lock()
			defer wMu.Unlock()
			_ = ws.Write(ctx, websocket.MessageText, []byte(text))
		}
		writeWSBinary := func(data []byte) {
			wMu.Lock()
			defer wMu.Unlock()
			_ = ws.Write(ctx, websocket.MessageBinary, data)
		}
		sendStatus := func(msg string) {
			writeWSText("\r\n" + msg + "\r\n")
		}
		nk, _ := nodes.ParseNodeKey("gpu1")
		bridge.handleColabSSHFallback(ctx, cancel, ws, nk, "main", "/content", 120, 32, writeWSText, writeWSBinary, sendStatus, sendStatus)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	clientWS, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientWS.CloseNow()

	if err := clientWS.Write(ctx, websocket.MessageText, []byte(`{"type":"input","data":"cd /content/drive && echo hi\r"}`)); err != nil {
		t.Fatal(err)
	}

	var combined strings.Builder
	for {
		_, msg, rErr := clientWS.Read(ctx)
		if rErr != nil {
			break
		}
		combined.Write(msg)
		s := combined.String()
		if strings.Contains(s, "hello-from-exec") && strings.Contains(s, "/content/drive") {
			return
		}
	}
	t.Fatalf("expected colab exec fallback output and updated cwd prompt, got %q", combined.String())
}

func TestBuildRcloneInteractiveCommand(t *testing.T) {
	label, cmd := buildRcloneInteractiveCommand("~/jasna-pipeline", "config", "")
	if label != "rclone-config" {
		t.Fatalf("unexpected label: %q", label)
	}
	if !strings.Contains(cmd, `JASNA_ROOT="$HOME/"'jasna-pipeline'`) || !strings.Contains(cmd, "rclone config") {
		t.Fatalf("unexpected rclone interactive command: %s", cmd)
	}

	labelReconn, cmdReconn := buildRcloneInteractiveCommand("/opt/jasna", "reconnect", "gdrive:")
	if labelReconn != "rclone-reconnect:gdrive" {
		t.Fatalf("unexpected reconnect label: %q", labelReconn)
	}
	if !strings.Contains(cmdReconn, "rclone config reconnect 'gdrive:'") {
		t.Fatalf("unexpected reconnect command: %s", cmdReconn)
	}

	// Unsafe remote name must fall back safely without injection
	_, cmdSafe := buildRcloneInteractiveCommand("/opt/jasna", "reconnect", "bad;rm -rf /")
	if strings.Contains(cmdSafe, "rm -rf") || strings.Contains(cmdSafe, "reconnect") {
		t.Fatalf("unsafe remote leaked into command: %s", cmdSafe)
	}
}

func TestBuildTerminalStartCommandInjectsStableJasnaEnv(t *testing.T) {
	_, cmd := buildTerminalStartCommand("term-jasna", "/content", 120, 32, false, terminalLaunchSpec{
		JasnaRoot: "/opt/custom-jasna",
	})
	for _, needle := range []string{
		`JASNA_ROOT='/opt/custom-jasna'`,
		`.jasna-studio/config-online`,
		`export XDG_CONFIG_HOME="$JASNA_ONLINE_CFG"`,
		`PATH="$JASNA_ROOT/bin:$JASNA_ROOT/current:`,
		`tmux set-environment -t "=$S" XDG_CONFIG_HOME "$XDG_CONFIG_HOME"`,
		`tmux set-environment -t "=$S" JASNA_ROOT "$JASNA_ROOT"`,
		`env XDG_CONFIG_HOME=\"$XDG_CONFIG_HOME\"`,
	} {
		if !strings.Contains(cmd, needle) {
			t.Fatalf("expected terminal start command to contain %q, got:\n%s", needle, cmd)
		}
	}
}

func TestBuildExecShellScriptWithRootInjectsXDGConfigHome(t *testing.T) {
	script := buildExecShellScriptWithRoot("/content", "jasna --activation-status", "/opt/custom-jasna")
	b64Root := base64.StdEncoding.EncodeToString([]byte("/opt/custom-jasna"))
	for _, needle := range []string{
		`.jasna-studio/config-online`,
		`XDG_CONFIG_HOME`,
		b64Root,
	} {
		if !strings.Contains(script, needle) {
			t.Fatalf("expected exec shell script to contain %q, got:\n%s", needle, script)
		}
	}
}
