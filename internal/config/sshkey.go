package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

// SSHKeyInfo describes an available or detected SSH key on the host.
type SSHKeyInfo struct {
	Path      string `json:"path"`
	PubPath   string `json:"pub_path"`
	KeyType   string `json:"key_type"`
	PublicKey string `json:"public_key"`
	Source    string `json:"source"` // "configured", "managed", "ssh_dir"
	Supported bool   `json:"supported"`
	Note      string `json:"note,omitempty"`
}

// SSHKeyStatus summarizes the host's SSH key readiness for `colab ssh`.
type SSHKeyStatus struct {
	Ready       bool         `json:"ready"`
	ActivePath  string       `json:"active_path,omitempty"`
	ActiveType  string       `json:"active_type,omitempty"`
	ManagedPath string       `json:"managed_path"`
	Keys        []SSHKeyInfo `json:"keys"`
	Warning     string       `json:"warning,omitempty"`
}

// ManagedKeyPath returns ~/.config/colab-web/id_ed25519.
func (s *Store) ManagedKeyPath() string {
	return filepath.Join(s.ConfigDir(), "id_ed25519")
}

// InspectSSHKeys checks configured, managed, and ~/.ssh keys without exposing private keys.
func (s *Store) InspectSSHKeys() SSHKeyStatus {
	managedPath := s.ManagedKeyPath()
	status := SSHKeyStatus{
		ManagedPath: managedPath,
		Keys:        make([]SSHKeyInfo, 0),
	}

	seen := make(map[string]bool)
	addCandidate := func(privPath, source string) {
		privPath = ExpandPath(privPath)
		if privPath == "" {
			return
		}
		clean := filepath.Clean(privPath)
		if seen[clean] {
			return
		}
		seen[clean] = true

		info, ok := probeKeyFile(clean, source)
		if ok {
			status.Keys = append(status.Keys, info)
			if !status.Ready && info.Supported {
				status.Ready = true
				status.ActivePath = info.Path
				status.ActiveType = info.KeyType
			}
		}
	}

	cfg := s.Get()
	if cfg.SSHIdentityPath != "" {
		p := cfg.SSHIdentityPath
		if strings.HasSuffix(p, ".pub") {
			p = strings.TrimSuffix(p, ".pub")
		}
		addCandidate(p, "configured")
	}

	addCandidate(managedPath, "managed")

	home, _ := os.UserHomeDir()
	if home != "" {
		sshDir := filepath.Join(home, ".ssh")
		addCandidate(filepath.Join(sshDir, "id_ed25519"), "ssh_dir")
		addCandidate(filepath.Join(sshDir, "id_ecdsa"), "ssh_dir")
		// Probe id_rsa only to warn the user if they only have RSA keys.
		if rsaInfo, ok := probeKeyFile(filepath.Join(sshDir, "id_rsa"), "ssh_dir"); ok {
			status.Keys = append(status.Keys, rsaInfo)
			if !status.Ready {
				status.Warning = "检测到 ~/.ssh/id_rsa，但 Google Colab 服务端拒绝 RSA 密钥；请点击一键生成 Ed25519 密钥。"
			}
		}
	}

	if !status.Ready && status.Warning == "" {
		status.Warning = "未检测到可用的 Ed25519 或 ECDSA SSH 密钥；可点击一键生成托管 Ed25519 密钥。"
	}
	return status
}

func probeKeyFile(privPath, source string) (SSHKeyInfo, bool) {
	pubPath := privPath + ".pub"
	privExists := fileExists(privPath)
	pubExists := fileExists(pubPath)
	if !privExists && !pubExists {
		return SSHKeyInfo{}, false
	}

	info := SSHKeyInfo{
		Path:    privPath,
		PubPath: pubPath,
		Source:  source,
	}

	if pubExists {
		if pubBytes, err := os.ReadFile(pubPath); err == nil {
			pubLine := strings.TrimSpace(string(pubBytes))
			fields := strings.Fields(pubLine)
			if len(fields) > 0 {
				info.KeyType = fields[0]
				info.PublicKey = pubLine
			}
		}
	}

	if info.KeyType == "" && privExists {
		if signer, err := readSignerFromFile(privPath); err == nil {
			info.KeyType = signer.PublicKey().Type()
			info.PublicKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
		}
	}

	info.Supported = IsSupportedKeyType(info.KeyType) && privExists
	if !privExists {
		info.Note = "仅存在公钥，缺少私钥文件，无法用于 Web SSH 登录"
	} else if !IsSupportedKeyType(info.KeyType) {
		info.Note = fmt.Sprintf("Colab 不支持 %s 密钥类型（仅支持 Ed25519 / ECDSA）", info.KeyType)
	}
	return info, true
}

// IsSupportedKeyType matches Colab SSH server requirements (rejects ssh-rsa).
func IsSupportedKeyType(keyType string) bool {
	if keyType == "ssh-ed25519" {
		return true
	}
	return strings.HasPrefix(keyType, "ecdsa-sha2-nistp")
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func readSignerFromFile(privPath string) (ssh.Signer, error) {
	raw, err := os.ReadFile(privPath)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, err
	}
	if !IsSupportedKeyType(signer.PublicKey().Type()) {
		return nil, fmt.Errorf("unsupported SSH key type %q (Colab requires ssh-ed25519 or ecdsa)", signer.PublicKey().Type())
	}
	return signer, nil
}

// GenerateManagedEd25519Key creates an OpenSSH-format Ed25519 key pair in ~/.config/colab-web/.
func (s *Store) GenerateManagedEd25519Key(overwrite bool) (SSHKeyInfo, error) {
	privPath := s.ManagedKeyPath()
	pubPath := privPath + ".pub"

	if !overwrite && fileExists(privPath) && fileExists(pubPath) {
		info, ok := probeKeyFile(privPath, "managed")
		if ok && info.Supported {
			return info, nil
		}
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return SSHKeyInfo{}, err
	}
	pemBlock, err := ssh.MarshalPrivateKey(priv, "jasna-studio@local")
	if err != nil {
		return SSHKeyInfo{}, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return SSHKeyInfo{}, err
	}
	pubBytes := ssh.MarshalAuthorizedKey(sshPub)

	if err := os.MkdirAll(filepath.Dir(privPath), 0o700); err != nil {
		return SSHKeyInfo{}, err
	}
	if err := os.WriteFile(privPath, pem.EncodeToMemory(pemBlock), 0o600); err != nil {
		return SSHKeyInfo{}, err
	}
	if err := os.WriteFile(pubPath, pubBytes, 0o644); err != nil {
		return SSHKeyInfo{}, err
	}

	// Automatically bind the managed key if no custom key is configured.
	if s.GetPersisted().SSHIdentityPath == "" {
		_, _ = s.Update(func(c *AppConfig) {
			c.SSHIdentityPath = privPath
		})
	}

	info, _ := probeKeyFile(privPath, "managed")
	return info, nil
}

// ResolveSSHSigner finds a usable Ed25519/ECDSA signer and returns (signer, keyPath, error).
func (s *Store) ResolveSSHSigner(autoGenerate bool) (ssh.Signer, string, error) {
	status := s.InspectSSHKeys()
	if status.Ready && status.ActivePath != "" {
		signer, err := readSignerFromFile(status.ActivePath)
		if err == nil {
			return signer, status.ActivePath, nil
		}
		return nil, status.ActivePath, fmt.Errorf("无法加载 SSH 私钥 %s（如设置了密码短语，请使用无密码托管密钥）: %w", status.ActivePath, err)
	}

	if autoGenerate {
		info, err := s.GenerateManagedEd25519Key(false)
		if err != nil {
			return nil, "", err
		}
		signer, err := readSignerFromFile(info.Path)
		if err != nil {
			return nil, "", err
		}
		return signer, info.Path, nil
	}

	return nil, "", errors.New("未找到可用的 Ed25519/ECDSA SSH 私钥，请先在设置中或终端页点击“一键生成 Ed25519 密钥”")
}
