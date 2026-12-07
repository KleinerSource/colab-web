package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	socks5Version        = 0x05
	socks5AuthNone       = 0x00
	socks5AuthUserPass   = 0x02
	socks5AuthNoAccept   = 0xff
	socks5CmdConnect     = 0x01
	socks5AddrIPv4       = 0x01
	socks5AddrDomain     = 0x03
	socks5AddrIPv6       = 0x04
	socks5UserPassVer    = 0x01
	socks5DialTimeout    = 15 * time.Second
	socks5ReplySucceeded = 0x00
)

var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Proxy-Connection",
	"Te",
	"Trailers",
	"Transfer-Encoding",
	"Upgrade",
}

func isSOCKS5ProxyURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "socks5" || scheme == "socks5h") && u.Hostname() != ""
}

// socksHTTPBridge exposes a local 127.0.0.1 HTTP CONNECT / HTTP proxy backed by an upstream SOCKS5 proxy.
// This allows Python websocket-client (which only speaks HTTP CONNECT via env vars) to tunnel through SOCKS5.
type socksHTTPBridge struct {
	upstreamRaw string
	proxyAddr   string
	username    string
	password    string
	hasAuth     bool

	listener  net.Listener
	server    *http.Server
	transport *http.Transport
	localURL  string

	closeOnce sync.Once
}

func newSOCKSHTTPBridge(rawURL string) (*socksHTTPBridge, error) {
	s := strings.TrimSpace(rawURL)
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("invalid socks5 proxy URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "socks5" && scheme != "socks5h" {
		return nil, fmt.Errorf("unsupported socks proxy scheme: %s", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("missing socks5 proxy host")
	}
	port := u.Port()
	if port == "" {
		port = "1080"
	}

	var username, password string
	var hasAuth bool
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
		if len(username) > 255 || len(password) > 255 {
			return nil, errors.New("socks5 username or password exceeds 255 bytes")
		}
		hasAuth = true
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen local proxy bridge: %w", err)
	}

	b := &socksHTTPBridge{
		upstreamRaw: s,
		proxyAddr:   net.JoinHostPort(host, port),
		username:    username,
		password:    password,
		hasAuth:     hasAuth,
		listener:    ln,
		localURL:    "http://" + ln.Addr().String(),
	}
	b.transport = &http.Transport{
		Proxy:                 nil,
		DialContext:           b.dialSOCKS5,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	b.server = &http.Server{
		Handler:           b,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		_ = b.server.Serve(ln)
	}()

	return b, nil
}

func (b *socksHTTPBridge) URL() string {
	return b.localURL
}

func (b *socksHTTPBridge) Close() error {
	var err error
	b.closeOnce.Do(func() {
		if b.server != nil {
			err = b.server.Close()
		}
		if b.listener != nil {
			_ = b.listener.Close()
		}
		if b.transport != nil {
			b.transport.CloseIdleConnections()
		}
	})
	return err
}

func (b *socksHTTPBridge) dialSOCKS5(ctx context.Context, network, targetAddr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid target port %q", portStr)
	}

	dialer := &net.Dialer{
		Timeout:   socks5DialTimeout,
		KeepAlive: 30 * time.Second,
	}
	conn, err := dialer.DialContext(ctx, "tcp", b.proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("dial socks5 upstream %s: %w", b.proxyAddr, err)
	}

	deadline := time.Now().Add(socks5DialTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	success := false
	defer func() {
		if !success {
			_ = conn.Close()
		}
	}()

	if err := b.handshakeSOCKS5(conn, host, port); err != nil {
		return nil, err
	}

	// Clear handshake deadline so long-lived WebSocket/SSH tunnels never expire after 15s.
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	success = true
	return conn, nil
}

func (b *socksHTTPBridge) handshakeSOCKS5(conn net.Conn, host string, port int) error {
	var greeting []byte
	if b.hasAuth {
		greeting = []byte{socks5Version, 0x02, socks5AuthNone, socks5AuthUserPass}
	} else {
		greeting = []byte{socks5Version, 0x01, socks5AuthNone}
	}
	if _, err := conn.Write(greeting); err != nil {
		return fmt.Errorf("socks5 greeting write: %w", err)
	}

	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return fmt.Errorf("socks5 greeting read: %w", err)
	}
	if methodResp[0] != socks5Version {
		return fmt.Errorf("unexpected socks5 version: %d", methodResp[0])
	}

	switch methodResp[1] {
	case socks5AuthNone:
		// No authentication required.
	case socks5AuthUserPass:
		if !b.hasAuth {
			return errors.New("socks5 server requested username/password auth, but none configured")
		}
		authReq := make([]byte, 0, 3+len(b.username)+len(b.password))
		authReq = append(authReq, socks5UserPassVer, byte(len(b.username)))
		authReq = append(authReq, b.username...)
		authReq = append(authReq, byte(len(b.password)))
		authReq = append(authReq, b.password...)
		if _, err := conn.Write(authReq); err != nil {
			return fmt.Errorf("socks5 auth write: %w", err)
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return fmt.Errorf("socks5 auth read: %w", err)
		}
		if authResp[0] != socks5UserPassVer || authResp[1] != 0x00 {
			return fmt.Errorf("socks5 authentication failed (status=%d)", authResp[1])
		}
	case socks5AuthNoAccept:
		return errors.New("socks5 server rejected all offered auth methods")
	default:
		return fmt.Errorf("socks5 server selected unsupported auth method: %d", methodResp[1])
	}

	req := make([]byte, 0, 7+len(host))
	req = append(req, socks5Version, socks5CmdConnect, 0x00)
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, socks5AddrIPv4)
			req = append(req, ip4...)
		} else {
			req = append(req, socks5AddrIPv6)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) == 0 || len(host) > 255 {
			return fmt.Errorf("invalid socks5 target hostname length: %d", len(host))
		}
		req = append(req, socks5AddrDomain, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port&0xff))

	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("socks5 connect write: %w", err)
	}

	var replyHdr [4]byte
	if _, err := io.ReadFull(conn, replyHdr[:]); err != nil {
		return fmt.Errorf("socks5 connect reply read: %w", err)
	}
	if replyHdr[0] != socks5Version {
		return fmt.Errorf("unexpected socks5 reply version: %d", replyHdr[0])
	}
	if replyHdr[1] != socks5ReplySucceeded {
		return fmt.Errorf("socks5 connect failed (reply=%d)", replyHdr[1])
	}

	// Drain BND.ADDR and BND.PORT before handing the stream over.
	switch replyHdr[3] {
	case socks5AddrIPv4:
		var discard [4 + 2]byte
		if _, err := io.ReadFull(conn, discard[:]); err != nil {
			return fmt.Errorf("socks5 drain ipv4 bind addr: %w", err)
		}
	case socks5AddrIPv6:
		var discard [16 + 2]byte
		if _, err := io.ReadFull(conn, discard[:]); err != nil {
			return fmt.Errorf("socks5 drain ipv6 bind addr: %w", err)
		}
	case socks5AddrDomain:
		var lnBuf [1]byte
		if _, err := io.ReadFull(conn, lnBuf[:]); err != nil {
			return fmt.Errorf("socks5 drain domain len: %w", err)
		}
		discard := make([]byte, int(lnBuf[0])+2)
		if _, err := io.ReadFull(conn, discard); err != nil {
			return fmt.Errorf("socks5 drain domain bind addr: %w", err)
		}
	default:
		return fmt.Errorf("socks5 unknown reply address type: %d", replyHdr[3])
	}

	return nil
}

func (b *socksHTTPBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		b.handleConnect(w, r)
		return
	}
	b.handleHTTP(w, r)
}

func (b *socksHTTPBridge) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.Host)
	if target == "" && r.URL != nil {
		target = strings.TrimSpace(r.URL.Host)
	}
	if target == "" {
		http.Error(w, "missing CONNECT target host", http.StatusBadRequest)
		return
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		target = net.JoinHostPort(strings.Trim(target, "[]"), "443")
	}

	upstreamConn, err := b.dialSOCKS5(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, "SOCKS5 proxy dial failed: "+err.Error(), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstreamConn.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		http.Error(w, "hijack failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = upstreamConn.Close()
		_ = clientConn.Close()
		return
	}

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = upstreamConn.Close()
			_ = clientConn.Close()
		})
	}

	var wg sync.WaitGroup
	wg.Add(2)

	// Read client->upstream from rw.Reader so any pipelined bytes already buffered are preserved.
	go func() {
		defer wg.Done()
		_, _ = io.Copy(upstreamConn, rw.Reader)
		closeBoth()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upstreamConn)
		closeBoth()
	}()

	wg.Wait()
}

func (b *socksHTTPBridge) handleHTTP(w http.ResponseWriter, r *http.Request) {
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	if outReq.URL.Scheme == "" {
		outReq.URL.Scheme = "http"
	}
	if outReq.URL.Host == "" {
		outReq.URL.Host = r.Host
	}
	removeHopByHopHeaders(outReq.Header)

	resp, err := b.transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "SOCKS5 proxy request failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	removeHopByHopHeaders(resp.Header)
	dst := w.Header()
	for k, vv := range resp.Header {
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func removeHopByHopHeaders(h http.Header) {
	if connHdr := h.Get("Connection"); connHdr != "" {
		for _, field := range strings.Split(connHdr, ",") {
			if f := strings.TrimSpace(field); f != "" {
				h.Del(f)
			}
		}
	}
	for _, hdr := range hopByHopHeaders {
		h.Del(hdr)
	}
}

// DialThroughProxy opens a raw TCP tunnel to targetAddr (host:port) through an optional HTTP or SOCKS5 proxy URL.
func DialThroughProxy(ctx context.Context, rawProxyURL, targetAddr string) (net.Conn, error) {
	s := strings.TrimSpace(rawProxyURL)
	if s == "" {
		return (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", targetAddr)
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("proxy URL missing host")
	}
	port := u.Port()
	switch scheme {
	case "socks5", "socks5h":
		if port == "" {
			port = "1080"
		}
		var username, password string
		var hasAuth bool
		if u.User != nil {
			username = u.User.Username()
			password, _ = u.User.Password()
			hasAuth = true
		}
		b := &socksHTTPBridge{
			proxyAddr: net.JoinHostPort(host, port),
			username:  username,
			password:  password,
			hasAuth:   hasAuth,
		}
		return b.dialSOCKS5(ctx, "tcp", targetAddr)
	case "http", "https":
		if port == "" {
			if scheme == "https" {
				port = "443"
			} else {
				port = "8080"
			}
		}
		proxyAddr := net.JoinHostPort(host, port)
		conn, err := (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			return nil, fmt.Errorf("dial http proxy %s: %w", proxyAddr, err)
		}
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		reqLine := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
		if u.User != nil {
			user := u.User.Username()
			pass, _ := u.User.Password()
			reqLine += "Proxy-Authorization: Basic " + basicAuthHeader(user, pass) + "\r\n"
		}
		reqLine += "\r\n"
		if _, err := io.WriteString(conn, reqLine); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("write CONNECT request: %w", err)
		}
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("read CONNECT response: %w", err)
		}
		respText := string(buf[:n])
		firstLine, _, _ := strings.Cut(respText, "\r\n")
		if !strings.Contains(firstLine, " 200 ") {
			_ = conn.Close()
			return nil, fmt.Errorf("http proxy CONNECT rejected: %s", strings.TrimSpace(firstLine))
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q", u.Scheme)
	}
}

func basicAuthHeader(user, pass string) string {
	const b64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	raw := []byte(user + ":" + pass)
	var out strings.Builder
	for i := 0; i < len(raw); i += 3 {
		var b [3]byte
		rem := len(raw) - i
		b[0] = raw[i]
		if rem > 1 {
			b[1] = raw[i+1]
		}
		if rem > 2 {
			b[2] = raw[i+2]
		}
		out.WriteByte(b64[b[0]>>2])
		out.WriteByte(b64[((b[0]&0x03)<<4)|(b[1]>>4)])
		if rem > 1 {
			out.WriteByte(b64[((b[1]&0x0f)<<2)|(b[2]>>6)])
		} else {
			out.WriteByte('=')
		}
		if rem > 2 {
			out.WriteByte(b64[b[2]&0x3f])
		} else {
			out.WriteByte('=')
		}
	}
	return out.String()
}
