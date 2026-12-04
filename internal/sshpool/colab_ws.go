package sshpool

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

func buildColabSSHWSURL(proxyURL, token string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(proxyURL), "/"))
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("无效的 Colab 运行时代理地址")
	}
	scheme := "wss"
	if strings.EqualFold(parsed.Scheme, "http") {
		scheme = "ws"
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	q := url.Values{}
	q.Set("colab-runtime-proxy-token", token)
	q.Add("colab-client-agent", "colab-cli")
	q.Add("colab-client-agent", "ssh-mode-proxy")

	u := url.URL{
		Scheme:   scheme,
		Host:     parsed.Host,
		Path:     basePath + "/colab/ssh",
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}

func buildColabSSHHTTPClient(store *config.Store, accountID, targetURL string) *http.Client {
	if u, err := url.Parse(strings.TrimSpace(targetURL)); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return &http.Client{Transport: &http.Transport{}, Timeout: 0}
		}
	}
	if store != nil {
		if c, err := store.BuildHTTPClientForAccount(accountID, 20*time.Second); err == nil && c != nil {
			// Timeout must be 0 so long-lived SSH-over-WebSocket tunnels are not aborted after 15s/20s.
			return &http.Client{Transport: c.Transport, Timeout: 0}
		}
	}
	return &http.Client{Timeout: 0}
}

func translateColabSSHHTTPFailure(status int, body []byte) error {
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 200 {
		snippet = snippet[:200]
	}
	switch status {
	case http.StatusForbidden:
		return fmt.Errorf("Colab 运行时 SSH 通道被拒绝 (HTTP 403)：当前实例的 runtime-proxy token 无 SSH 权限，请改用 exec 通道或重建实例。")
	case http.StatusNotFound:
		return fmt.Errorf("当前 Colab 实例未开启 SSH 端点 (HTTP 404)：请改用 exec 通道或重新创建实例。")
	case http.StatusUnauthorized:
		return fmt.Errorf("Colab 运行时 SSH 令牌已失效 (HTTP 401)：该会话的 runtime-proxy token 已过期，请刷新设备或重建实例。")
	case http.StatusTooManyRequests:
		return fmt.Errorf("Colab SSH 会话数已达上限 (HTTP 429)：请关闭其他占用的 SSH 连接后重试。")
	case http.StatusBadRequest:
		if snippet != "" {
			return fmt.Errorf("Colab SSH 公钥被拒绝 (HTTP 400)：%s", snippet)
		}
		return fmt.Errorf("Colab SSH 公钥被拒绝 (HTTP 400)")
	case http.StatusBadGateway:
		return fmt.Errorf("Colab 运行时 sshd 无响应 (HTTP 502)：请检查实例状态或重建实例。")
	default:
		if snippet != "" {
			return fmt.Errorf("Colab SSH 握手被拒绝 (HTTP %d): %s", status, snippet)
		}
		return fmt.Errorf("Colab SSH 握手被拒绝 (HTTP %d)", status)
	}
}

func (p *Pool) dialColabWebSocketSSH(ctx context.Context, ref colab.SessionRef, proxyURL, token string, signer ssh.Signer) (*ssh.Client, func(), error) {
	wsURL, err := buildColabSSHWSURL(proxyURL, token)
	if err != nil {
		return nil, nil, err
	}

	pubKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	hdr := http.Header{}
	hdr.Set("X-Colab-Ssh-Pubkey", pubKey)
	hdr.Set("X-Colab-Client-Agent", "colab-cli")
	// Intentionally omit Origin header: Google Colab /colab/ssh rejects Origin with HTTP 403.

	wsClient := buildColabSSHHTTPClient(p.store, ref.AccountID, proxyURL)
	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	wsConn, resp, dialErr := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: wsClient,
		HTTPHeader: hdr,
	})
	dialCancel()
	if dialErr != nil {
		if resp != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			return nil, nil, translateColabSSHHTTPFailure(resp.StatusCode, body)
		}
		return nil, nil, fmt.Errorf("连接 Colab SSH WebSocket 失败: %w", dialErr)
	}

	// Disable coder/websocket's default 32 KiB read limit for multiplexed SSH / SFTP payloads.
	wsConn.SetReadLimit(-1)

	// Tunnel lifetime belongs to the pool, not the initial dial or caller context.
	tunnelCtx, tunnelCancel := context.WithCancel(context.Background())
	netConn := websocket.NetConn(tunnelCtx, wsConn, websocket.MessageBinary)

	var client *ssh.Client
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			if client != nil {
				_ = client.Close()
			}
			_ = netConn.Close()
			_ = wsConn.CloseNow()
			tunnelCancel()
		})
	}

	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-handshakeDone:
		case <-ctx.Done():
			_ = netConn.Close()
			_ = wsConn.CloseNow()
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

	sshConn, chans, reqs, err := ssh.NewClientConn(netConn, "colab-runtime:22", sshCfg)
	close(handshakeDone)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("SSH 握手失败: %w", err)
	}

	client = ssh.NewClient(sshConn, chans, reqs)
	return client, cleanup, nil
}
