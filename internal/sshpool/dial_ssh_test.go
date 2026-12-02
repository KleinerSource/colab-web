package sshpool

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"golang.org/x/crypto/ssh"
)

func startMockSSHServer(t *testing.T, expectedPass string, expectedPub ssh.PublicKey, handler func(cmd string, stdin io.Reader, stdout, stderr io.Writer) int) (string, int, func()) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}

	srvCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if expectedPass != "" && string(pass) == expectedPass {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if expectedPub != nil && bytes.Equal(key.Marshal(), expectedPub.Marshal()) {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				_, chans, reqs, err := ssh.NewServerConn(nc, srvCfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func(c ssh.Channel, in <-chan *ssh.Request) {
						defer c.Close()
						for req := range in {
							switch req.Type {
							case "exec":
								if len(req.Payload) < 4 {
									_ = req.Reply(false, nil)
									return
								}
								l := int(req.Payload[0])<<24 | int(req.Payload[1])<<16 | int(req.Payload[2])<<8 | int(req.Payload[3])
								if 4+l > len(req.Payload) {
									_ = req.Reply(false, nil)
									return
								}
								cmd := string(req.Payload[4 : 4+l])
								_ = req.Reply(true, nil)
								rc := handler(cmd, c, c, c.Stderr())
								_, _ = c.SendRequest("exit-status", false, []byte{0, 0, 0, byte(rc)})
								return
							default:
								_ = req.Reply(false, nil)
							}
						}
					}(ch, chReqs)
				}
			}(conn)
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return host, port, func() { _ = ln.Close() }
}

func TestDirectSSHPoolPasswordAndKeyAuth(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Generate client keypair for private_key auth
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	privPEM := string(pem.EncodeToMemory(pemBlock))

	host, port, stopSrv := startMockSSHServer(t, "pass123", sshPub, func(cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
		switch {
		case strings.Contains(cmd, "__OS__="):
			_, _ = io.WriteString(stdout, "__H__=gpu-box\n__A__=x86_64\n__D__=/home/ubuntu\n__OS__=Ubuntu 24.04.1 LTS\n__GPU__=NVIDIA RTX 4090, 580.65.06\n")
		case strings.HasPrefix(cmd, "echo "):
			_, _ = io.WriteString(stdout, "hello-ssh\n")
		case strings.HasPrefix(cmd, "cat"):
			data, _ := io.ReadAll(stdin)
			_, _ = stdout.Write(data)
		}
		return 0
	})
	defer stopSrv()

	passNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:     "Pass Node",
		Enabled:  true,
		Host:     host,
		Port:     port,
		User:     "ubuntu",
		AuthType: config.SSHAuthPassword,
		Password: "pass123",
	})
	if err != nil {
		t.Fatal(err)
	}

	keyNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:          "Key Node",
		Enabled:       true,
		Host:          host,
		Port:          port,
		User:          "ubuntu",
		AuthType:      config.SSHAuthPrivateKey,
		PrivateKeyPEM: privPEM,
	})
	if err != nil {
		t.Fatal(err)
	}

	pool := NewPool(nil, store)
	defer pool.Shutdown()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	passKey := nodes.FormatSSHNodeKey(passNode.ID)
	stdout, _, err := pool.Exec(ctx, passKey, "echo hi", nil)
	if err != nil || strings.TrimSpace(stdout) != "hello-ssh" {
		t.Fatalf("password Exec failed: out=%q err=%v", stdout, err)
	}

	keyKey := nodes.FormatSSHNodeKey(keyNode.ID)
	sum, err := pool.ProbeNode(ctx, keyKey)
	if err != nil {
		t.Fatalf("ProbeNode failed: %v", err)
	}
	if !sum.Online || sum.Arch != "amd64" || sum.HomeDir != "/home/ubuntu" || sum.GPUCount != 1 || sum.DriverVer != "580.65.06" {
		t.Fatalf("unexpected probe summary: %+v", sum)
	}

	testRes, err := TestSSHConnection(ctx, passNode, store)
	if err != nil || !testRes.OK || testRes.GPUCount != 1 {
		t.Fatalf("TestSSHConnection failed: res=%+v err=%v", testRes, err)
	}
}
