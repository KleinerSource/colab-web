package config

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type mockSOCKS5Server struct {
	ln       net.Listener
	requireU string
	requireP string
	reject   bool

	mu        sync.Mutex
	lastATYP  byte
	lastHost  string
	lastPort  int
	dialLocal bool
	localAddr string
}

func startMockSOCKS5(t *testing.T, user, pass string) *mockSOCKS5Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock socks5: %v", err)
	}
	srv := &mockSOCKS5Server{
		ln:       ln,
		requireU: user,
		requireP: pass,
	}
	t.Cleanup(func() {
		_ = ln.Close()
	})
	go srv.serve()
	return srv
}

func (s *mockSOCKS5Server) Addr() string {
	return s.ln.Addr().String()
}

func (s *mockSOCKS5Server) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *mockSOCKS5Server) handleConn(conn net.Conn) {
	defer conn.Close()

	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return
	}
	if hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}

	if s.requireU != "" || s.requireP != "" {
		hasUserPass := false
		for _, m := range methods {
			if m == 0x02 {
				hasUserPass = true
				break
			}
		}
		if !hasUserPass {
			_, _ = conn.Write([]byte{0x05, 0xff})
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x02})

		var authVer [2]byte
		if _, err := io.ReadFull(conn, authVer[:]); err != nil {
			return
		}
		uBytes := make([]byte, int(authVer[1]))
		if _, err := io.ReadFull(conn, uBytes); err != nil {
			return
		}
		var pLen [1]byte
		if _, err := io.ReadFull(conn, pLen[:]); err != nil {
			return
		}
		pBytes := make([]byte, int(pLen[0]))
		if _, err := io.ReadFull(conn, pBytes); err != nil {
			return
		}
		if string(uBytes) != s.requireU || string(pBytes) != s.requireP {
			_, _ = conn.Write([]byte{0x01, 0x01})
			return
		}
		_, _ = conn.Write([]byte{0x01, 0x00})
	} else {
		_, _ = conn.Write([]byte{0x05, 0x00})
	}

	var reqHdr [4]byte
	if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
		return
	}
	if reqHdr[0] != 0x05 || reqHdr[1] != 0x01 {
		_, _ = conn.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	var host string
	switch reqHdr[3] {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03:
		var ln [1]byte
		if _, err := io.ReadFull(conn, ln[:]); err != nil {
			return
		}
		dom := make([]byte, int(ln[0]))
		if _, err := io.ReadFull(conn, dom); err != nil {
			return
		}
		host = string(dom)
	default:
		_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
		return
	}
	port := int(binary.BigEndian.Uint16(portBuf[:]))

	s.mu.Lock()
	s.lastATYP = reqHdr[3]
	s.lastHost = host
	s.lastPort = port
	reject := s.reject
	dialLocal := s.dialLocal
	localAddr := s.localAddr
	s.mu.Unlock()

	if reject {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	target := net.JoinHostPort(host, strconv.Itoa(port))
	if dialLocal && localAddr != "" {
		target = localAddr
	}
	remote, err := net.Dial("tcp", target)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()

	_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(remote, conn)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(conn, remote)
	}()
	wg.Wait()
}

func startEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	t.Cleanup(func() {
		_ = ln.Close()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestSOCKSHTTPBridgeConnectTunnel(t *testing.T) {
	echoAddr := startEchoServer(t)
	socks := startMockSOCKS5(t, "", "")

	bridge, err := newSOCKSHTTPBridge("socks5h://" + socks.Addr())
	if err != nil {
		t.Fatalf("newSOCKSHTTPBridge: %v", err)
	}
	defer bridge.Close()

	u, err := url.Parse(bridge.URL())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer conn.Close()

	// Send CONNECT plus pipelined payload in the exact same write to verify rw.Reader forwarding.
	reqPayload := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\nhello-tunnel", echoAddr, echoAddr)
	if _, err := io.WriteString(conn, reqPayload); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}

	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read status line: %v", err)
	}
	if !strings.Contains(statusLine, "200 Connection Established") {
		t.Fatalf("unexpected CONNECT response: %q", statusLine)
	}
	blank, err := br.ReadString('\n')
	if err != nil || blank != "\r\n" {
		t.Fatalf("expected blank header terminator, got %q err=%v", blank, err)
	}

	buf := make([]byte, len("hello-tunnel"))
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatalf("read pipelined echo: %v", err)
	}
	if string(buf) != "hello-tunnel" {
		t.Fatalf("got %q, want %q", string(buf), "hello-tunnel")
	}

	if _, err := io.WriteString(conn, "second-frame"); err != nil {
		t.Fatalf("write second frame: %v", err)
	}
	buf2 := make([]byte, len("second-frame"))
	if _, err := io.ReadFull(br, buf2); err != nil {
		t.Fatalf("read second echo: %v", err)
	}
	if string(buf2) != "second-frame" {
		t.Fatalf("got %q, want %q", string(buf2), "second-frame")
	}
}

func TestSOCKSHTTPBridgeAuthAndDomain(t *testing.T) {
	echoAddr := startEchoServer(t)
	socks := startMockSOCKS5(t, "alice", "s3cr3t")
	socks.mu.Lock()
	socks.dialLocal = true
	socks.localAddr = echoAddr
	socks.mu.Unlock()

	bridge, err := newSOCKSHTTPBridge("socks5h://alice:s3cr3t@" + socks.Addr())
	if err != nil {
		t.Fatalf("newSOCKSHTTPBridge: %v", err)
	}
	defer bridge.Close()

	u, _ := url.Parse(bridge.URL())
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer conn.Close()

	req := "CONNECT colab.research.google.com:443 HTTP/1.1\r\nHost: colab.research.google.com:443\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		t.Fatal(err)
	}

	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statusLine, "200") {
		t.Fatalf("expected 200 status, got %q", statusLine)
	}
	_, _ = br.ReadString('\n')

	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	var out [4]byte
	if _, err := io.ReadFull(br, out[:]); err != nil {
		t.Fatal(err)
	}
	if string(out[:]) != "ping" {
		t.Fatalf("got %q, want ping", string(out[:]))
	}

	socks.mu.Lock()
	atyp, host, port := socks.lastATYP, socks.lastHost, socks.lastPort
	socks.mu.Unlock()
	if atyp != 0x03 || host != "colab.research.google.com" || port != 443 {
		t.Fatalf("expected ATYP=0x03 domain colab.research.google.com:443, got atyp=%d host=%q port=%d", atyp, host, port)
	}
}

func TestSOCKSHTTPBridgePlainHTTP(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend", "ok")
		_, _ = io.WriteString(w, "plain-http-ok")
	}))
	defer backend.Close()

	socks := startMockSOCKS5(t, "", "")
	bridge, err := newSOCKSHTTPBridge("socks5://" + socks.Addr())
	if err != nil {
		t.Fatalf("newSOCKSHTTPBridge: %v", err)
	}
	defer bridge.Close()

	proxyURL, _ := url.Parse(bridge.URL())
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}
	resp, err := client.Get(backend.URL + "/hello")
	if err != nil {
		t.Fatalf("GET via bridge: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "plain-http-ok" || resp.Header.Get("X-Backend") != "ok" {
		t.Fatalf("unexpected plain HTTP response: status=%d body=%q header=%q", resp.StatusCode, string(body), resp.Header.Get("X-Backend"))
	}
}

func TestSOCKSHTTPBridgeBadUpstream(t *testing.T) {
	socks := startMockSOCKS5(t, "alice", "right")
	// Bridge has wrong credentials so SOCKS5 auth will fail.
	bridge, err := newSOCKSHTTPBridge("socks5h://alice:wrong@" + socks.Addr())
	if err != nil {
		t.Fatalf("newSOCKSHTTPBridge: %v", err)
	}
	defer bridge.Close()

	u, _ := url.Parse(bridge.URL())
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, _ = io.WriteString(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statusLine, "502") {
		t.Fatalf("expected 502 Bad Gateway on failed SOCKS5 auth, got %q", statusLine)
	}
}
