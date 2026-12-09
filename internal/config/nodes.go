package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	// LocalNodeKey is the canonical node key for the local Linux host.
	LocalNodeKey = "local::host"

	// SSHAuthManagedKey uses the app-managed or discovered Ed25519/ECDSA SSH key.
	SSHAuthManagedKey = "managed_key"
	// SSHAuthKeyFile uses a local private key file path on the control server.
	SSHAuthKeyFile = "key_file"
	// SSHAuthPrivateKey uses an inline PEM private key stored in config.json.
	SSHAuthPrivateKey = "private_key"
	// SSHAuthPassword uses SSH password / keyboard-interactive auth.
	SSHAuthPassword = "password"
)

var reSSHNodeID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// LocalNodeConfig configures optional direct execution on the local Linux host.
type LocalNodeConfig struct {
	Enabled       bool                  `json:"enabled"`
	Name          string                `json:"name"`
	JasnaRoot     string                `json:"jasna_root,omitempty"`
	WorkDir       string                `json:"work_dir,omitempty"`
	DownloadDir   string                `json:"download_dir,omitempty"`
	OutputDir     string                `json:"output_dir,omitempty"`
	HTTPProxy     string                `json:"http_proxy,omitempty"`
	HTTPSProxy    string                `json:"https_proxy,omitempty"`
	NoProxy       string                `json:"no_proxy,omitempty"`
	MaxConcurrent int                   `json:"max_concurrent,omitempty"`
	GPUIndex      string                `json:"gpu_index,omitempty"`
	JasnaOverride *AccountJasnaOverride `json:"jasna_override,omitempty"`
}

// SSHNodeConfig stores connection, authentication, path, and Jasna overrides for a remote Linux server.
type SSHNodeConfig struct {
	ID              string                `json:"id"`
	Name            string                `json:"name"`
	Color           string                `json:"color"`
	Enabled         bool                  `json:"enabled"`
	Host            string                `json:"host"`
	Port            int                   `json:"port"`
	User            string                `json:"user"`
	AuthType        string                `json:"auth_type"` // managed_key | key_file | private_key | password
	KeyPath         string                `json:"key_path,omitempty"`
	PrivateKeyPEM   string                `json:"private_key_pem,omitempty"`
	Passphrase      string                `json:"passphrase,omitempty"`
	Password        string                `json:"password,omitempty"`
	HostKeyPolicy   string                `json:"host_key_policy,omitempty"` // insecure | tofu
	HostFingerprint string                `json:"host_fingerprint,omitempty"`
	SudoEnabled     bool                  `json:"sudo_enabled,omitempty"`
	SudoPassword    string                `json:"sudo_password,omitempty"`
	JasnaRoot       string                `json:"jasna_root,omitempty"`
	WorkDir         string                `json:"work_dir,omitempty"`
	DownloadDir     string                `json:"download_dir,omitempty"`
	OutputDir       string                `json:"output_dir,omitempty"`
	HTTPProxy       string                `json:"http_proxy,omitempty"`
	HTTPSProxy      string                `json:"https_proxy,omitempty"`
	NoProxy         string                `json:"no_proxy,omitempty"`
	MaxConcurrent   int                   `json:"max_concurrent,omitempty"`
	GPUIndex        string                `json:"gpu_index,omitempty"`
	JasnaOverride   *AccountJasnaOverride `json:"jasna_override,omitempty"`
	Notes           string                `json:"notes,omitempty"`
	CreatedAt       time.Time             `json:"created_at,omitempty"`

	// Redacted status flags populated by SanitizeSSHNode / API responses.
	HasPassword     bool `json:"has_password,omitempty"`
	HasSudoPassword bool `json:"has_sudo_password,omitempty"`
	HasPrivateKey   bool `json:"has_private_key,omitempty"`
	HasPassphrase   bool `json:"has_passphrase,omitempty"`
	HasRcloneConfig bool `json:"has_rclone_config,omitempty"`
}

// EffectiveSudoEnabled reports whether non-root sudo -i escalation should be used on this SSH node.
func (n SSHNodeConfig) EffectiveSudoEnabled() bool {
	return n.SudoEnabled && !strings.EqualFold(strings.TrimSpace(n.User), "root")
}

// EffectiveSudoPassword returns the dedicated sudo password if set, or falls back to the SSH login password.
func (n SSHNodeConfig) EffectiveSudoPassword() string {
	if n.SudoPassword != "" {
		return n.SudoPassword
	}
	return n.Password
}

// IsValidSSHNodeID checks whether id is safe for API routes, NodeKey strings, and filenames.
func IsValidSSHNodeID(id string) bool {
	return reSSHNodeID.MatchString(id)
}

// GenerateSSHNodeID generates a short unique SSH server ID such as "srv_a1b2c3d4".
func GenerateSSHNodeID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("srv_%x", time.Now().UnixNano()&0xffffffff)
	}
	return "srv_" + hex.EncodeToString(b[:])
}

func defaultLocalNodeConfig() LocalNodeConfig {
	return LocalNodeConfig{
		Enabled: false,
		Name:    "本机 GPU 服务器",
	}
}

const (
	// DefaultJasnaRoot is the canonical Jasna pipeline installation directory across all node types.
	DefaultJasnaRoot = "/root/jasna-pipeline"
	// DefaultNonColabWorkDir is the canonical workspace directory for local Linux and SSH nodes.
	DefaultNonColabWorkDir = "~/jasna-work"
	// DefaultColabWorkDir is the fixed workspace directory for Colab sessions.
	DefaultColabWorkDir = "/content"
	// DefaultDownloadSubdir is the default download/input subdirectory name relative to a node's work_dir.
	DefaultDownloadSubdir = "inputs"
	// DefaultOutputSubdir is the default output subdirectory name relative to a node's work_dir.
	DefaultOutputSubdir = "outputs"
	// DefaultArchiveSubdir is the default local archive subdirectory name relative to a node's work_dir.
	DefaultArchiveSubdir = "jasna-archive"
)

func cleanOptionalUnixDir(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	if s == "~" || strings.HasPrefix(s, "~/") {
		if s == "~" {
			return "~"
		}
		cleaned := path.Clean(strings.TrimPrefix(s, "~/"))
		if cleaned == "." {
			return "~"
		}
		return "~/" + strings.TrimPrefix(cleaned, "/")
	}
	if strings.HasPrefix(s, "/") {
		return path.Clean(s)
	}
	return ""
}

// CleanOptionalSubdirOrUnixDir normalizes either an absolute/tilde Unix path or a safe relative subdirectory under work_dir.
func CleanOptionalSubdirOrUnixDir(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "/") {
		return cleanOptionalUnixDir(s)
	}
	cleaned := strings.TrimPrefix(path.Clean(s), "./")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

// JoinWorkSubdir resolves subdirOrPath under workDir when subdirOrPath is relative, or keeps absolute/tilde paths intact.
func JoinWorkSubdir(workDir, subdirOrPath string) string {
	val := CleanOptionalSubdirOrUnixDir(subdirOrPath)
	if val == "" {
		return ""
	}
	if val == "~" || strings.HasPrefix(val, "~/") || strings.HasPrefix(val, "/") {
		return val
	}
	base := cleanOptionalUnixDir(workDir)
	if base == "" {
		return val
	}
	if base == "~" {
		return "~/" + val
	}
	return path.Join(strings.TrimRight(base, "/"), val)
}

// ResolveUnderWorkDir normalizes raw (defaulting to defaultSubdir when empty) and resolves relative paths under workDir.
func ResolveUnderWorkDir(raw, workDir, defaultSubdir string) string {
	val := CleanOptionalSubdirOrUnixDir(raw)
	if val == "" {
		val = CleanOptionalSubdirOrUnixDir(defaultSubdir)
	}
	if val == "" {
		return ""
	}
	return JoinWorkSubdir(workDir, val)
}

func isLegacyDefaultDownloadDir(s string) bool {
	switch strings.TrimRight(strings.TrimSpace(s), "/") {
	case "/content/jasna-inputs", "~/jasna-work/inputs", "~/jasna-workspace/inputs":
		return true
	default:
		return false
	}
}

func isLegacyDefaultOutputDir(s string) bool {
	switch strings.TrimRight(strings.TrimSpace(s), "/") {
	case "~/jasna-work/outputs", "~/jasna-workspace/outputs":
		return true
	default:
		return false
	}
}

func isLegacyDefaultArchiveDir(s string) bool {
	switch strings.TrimRight(strings.TrimSpace(s), "/") {
	case "~/jasna-archive", "~/jasna-work/jasna-archive", "~/jasna-workspace/jasna-archive":
		return true
	default:
		return false
	}
}

func normalizeNodeJasnaOverride(raw *AccountJasnaOverride) *AccountJasnaOverride {
	if raw == nil {
		return nil
	}
	ov := cloneJasnaOverride(raw)
	// Paths and MaxConcurrent live at top-level on LocalNodeConfig / SSHNodeConfig.
	ov.JasnaRoot = ""
	ov.DownloadDir = ""
	ov.OutputDir = ""
	ov.MaxConcurrent = 0
	ov.ReleaseVersion = strings.TrimSpace(ov.ReleaseVersion)
	ov.UploadMode = normalizeUploadMode(ov.UploadMode, true)
	if ov.UploadMode == "drive_mount" {
		ov.UploadMode = ""
	}
	ov.LocalCopyDir = CleanOptionalSubdirOrUnixDir(ov.LocalCopyDir)
	if isLegacyDefaultArchiveDir(ov.LocalCopyDir) {
		ov.LocalCopyDir = ""
	}
	ov.DriveDest = strings.TrimSpace(ov.DriveDest)
	ov.DriveMountDir = ""
	ov.RcloneConfig = ""
	ov.DriveChunkSize = strings.TrimSpace(ov.DriveChunkSize)
	if ov.DriveTransfers < 0 {
		ov.DriveTransfers = 0
	} else if ov.DriveTransfers > 16 {
		ov.DriveTransfers = 16
	}
	if ov.UploadSuffix != nil {
		if norm, err := NormalizeUploadSuffix(*ov.UploadSuffix); err == nil {
			ov.UploadSuffix = &norm
		} else {
			ov.UploadSuffix = nil
		}
	}
	if ov.ReleaseVersion == "" &&
		ov.UploadMode == "" &&
		ov.LocalCopyDir == "" &&
		ov.DriveDest == "" &&
		ov.RcloneConfig == "" &&
		ov.DriveChunkSize == "" &&
		ov.DriveTransfers == 0 &&
		ov.UploadSuffix == nil {
		return nil
	}
	return ov
}

func normalizeLocalNodeConfig(cfg *LocalNodeConfig) {
	cfg.Name = strings.TrimSpace(cfg.Name)
	if cfg.Name == "" {
		cfg.Name = "本机 GPU 服务器"
	}
	cfg.JasnaRoot = cleanOptionalUnixDir(cfg.JasnaRoot)
	cfg.WorkDir = cleanOptionalUnixDir(cfg.WorkDir)
	cfg.DownloadDir = CleanOptionalSubdirOrUnixDir(cfg.DownloadDir)
	if isLegacyDefaultDownloadDir(cfg.DownloadDir) {
		cfg.DownloadDir = ""
	}
	cfg.OutputDir = CleanOptionalSubdirOrUnixDir(cfg.OutputDir)
	if isLegacyDefaultOutputDir(cfg.OutputDir) {
		cfg.OutputDir = ""
	}
	cfg.HTTPProxy = strings.TrimSpace(cfg.HTTPProxy)
	cfg.HTTPSProxy = strings.TrimSpace(cfg.HTTPSProxy)
	cfg.NoProxy = strings.TrimSpace(cfg.NoProxy)
	if cfg.MaxConcurrent < 0 {
		cfg.MaxConcurrent = 0
	} else if cfg.MaxConcurrent > MaxNodeConcurrent {
		cfg.MaxConcurrent = MaxNodeConcurrent
	}
	if normGPU, err := NormalizeGPUIndex(cfg.GPUIndex); err == nil {
		cfg.GPUIndex = normGPU
	} else {
		cfg.GPUIndex = ""
	}
	cfg.JasnaOverride = normalizeNodeJasnaOverride(cfg.JasnaOverride)
}

func normalizeSSHNodeConfig(node SSHNodeConfig, idx int) (SSHNodeConfig, bool) {
	node.ID = strings.ToLower(strings.TrimSpace(node.ID))
	if !IsValidSSHNodeID(node.ID) {
		return SSHNodeConfig{}, false
	}
	node.Host = strings.TrimSpace(node.Host)
	node.Name = strings.TrimSpace(node.Name)
	if node.Name == "" {
		if node.Host != "" {
			node.Name = node.Host
		} else {
			node.Name = node.ID
		}
	}
	node.Color = NormalizeAccountColor(node.Color, idx+1)
	if node.Port <= 0 || node.Port > 65535 {
		node.Port = 22
	}
	node.User = strings.TrimSpace(node.User)
	if node.User == "" {
		node.User = "root"
	}
	node.AuthType = strings.ToLower(strings.TrimSpace(node.AuthType))
	switch node.AuthType {
	case SSHAuthManagedKey, SSHAuthKeyFile, SSHAuthPrivateKey, SSHAuthPassword:
	default:
		switch {
		case strings.TrimSpace(node.Password) != "":
			node.AuthType = SSHAuthPassword
		case strings.TrimSpace(node.PrivateKeyPEM) != "":
			node.AuthType = SSHAuthPrivateKey
		case strings.TrimSpace(node.KeyPath) != "":
			node.AuthType = SSHAuthKeyFile
		default:
			node.AuthType = SSHAuthManagedKey
		}
	}
	node.KeyPath = strings.TrimSpace(node.KeyPath)
	node.PrivateKeyPEM = strings.ReplaceAll(strings.TrimSpace(node.PrivateKeyPEM), "\r\n", "\n")
	node.HostKeyPolicy = strings.ToLower(strings.TrimSpace(node.HostKeyPolicy))
	if node.HostKeyPolicy != "tofu" && node.HostKeyPolicy != "insecure" {
		node.HostKeyPolicy = "insecure"
	}
	node.HostFingerprint = strings.TrimSpace(node.HostFingerprint)
	node.JasnaRoot = cleanOptionalUnixDir(node.JasnaRoot)
	node.WorkDir = cleanOptionalUnixDir(node.WorkDir)
	node.DownloadDir = CleanOptionalSubdirOrUnixDir(node.DownloadDir)
	if isLegacyDefaultDownloadDir(node.DownloadDir) {
		node.DownloadDir = ""
	}
	node.OutputDir = CleanOptionalSubdirOrUnixDir(node.OutputDir)
	if isLegacyDefaultOutputDir(node.OutputDir) {
		node.OutputDir = ""
	}
	node.HTTPProxy = strings.TrimSpace(node.HTTPProxy)
	node.HTTPSProxy = strings.TrimSpace(node.HTTPSProxy)
	node.NoProxy = strings.TrimSpace(node.NoProxy)
	node.Notes = strings.TrimSpace(node.Notes)
	if node.MaxConcurrent < 0 {
		node.MaxConcurrent = 0
	} else if node.MaxConcurrent > MaxNodeConcurrent {
		node.MaxConcurrent = MaxNodeConcurrent
	}
	if normGPU, err := NormalizeGPUIndex(node.GPUIndex); err == nil {
		node.GPUIndex = normGPU
	} else {
		node.GPUIndex = ""
	}
	node.JasnaOverride = normalizeNodeJasnaOverride(node.JasnaOverride)
	node.HasPassword = false
	node.HasSudoPassword = false
	node.HasPrivateKey = false
	node.HasPassphrase = false
	node.HasRcloneConfig = false
	return node, true
}

func cloneSSHNode(src SSHNodeConfig) SSHNodeConfig {
	cp := src
	cp.JasnaOverride = cloneJasnaOverride(src.JasnaOverride)
	return cp
}

func cloneSSHNodes(src []SSHNodeConfig) []SSHNodeConfig {
	if src == nil {
		return nil
	}
	out := make([]SSHNodeConfig, len(src))
	for i := range src {
		out[i] = cloneSSHNode(src[i])
	}
	return out
}

// SanitizeSSHNode strips secret credentials from an SSHNodeConfig for API responses.
func SanitizeSSHNode(node SSHNodeConfig) SSHNodeConfig {
	cp := cloneSSHNode(node)
	cp.HasPassword = cp.Password != ""
	cp.HasSudoPassword = cp.SudoPassword != ""
	cp.HasPrivateKey = cp.PrivateKeyPEM != ""
	cp.HasPassphrase = cp.Passphrase != ""
	cp.HasRcloneConfig = cp.JasnaOverride != nil && cp.JasnaOverride.RcloneConfig != ""
	cp.Password = ""
	cp.SudoPassword = ""
	cp.PrivateKeyPEM = ""
	cp.Passphrase = ""
	if cp.JasnaOverride != nil {
		cp.JasnaOverride.RcloneConfig = ""
	}
	return cp
}

func normalizeSSHNodesConfig(cfg *AppConfig) {
	normalizeLocalNodeConfig(&cfg.LocalNode)
	if len(cfg.SSHNodes) == 0 {
		return
	}
	cleaned := make([]SSHNodeConfig, 0, len(cfg.SSHNodes))
	seen := make(map[string]struct{}, len(cfg.SSHNodes))
	for i, raw := range cfg.SSHNodes {
		norm, ok := normalizeSSHNodeConfig(raw, i)
		if !ok {
			continue
		}
		if _, dup := seen[norm.ID]; dup {
			continue
		}
		seen[norm.ID] = struct{}{}
		cleaned = append(cleaned, norm)
	}
	cfg.SSHNodes = cleaned
}

func validateSSHNodeInput(node SSHNodeConfig) error {
	if strings.TrimSpace(node.Host) == "" {
		return errors.New("服务器地址 (Host) 不能为空")
	}
	if strings.ContainsAny(node.Host, " \t\r\n") {
		return errors.New("服务器地址不能包含空格或换行")
	}
	if node.Port < 0 || node.Port > 65535 {
		return errors.New("SSH 端口必须为 1-65535 之间的整数")
	}
	if strings.ContainsAny(node.User, " \t\r\n") {
		return errors.New("SSH 用户名不能包含空格或换行")
	}
	if err := ValidateProxyURL(node.HTTPProxy); err != nil {
		return fmt.Errorf("HTTP 代理无效: %w", err)
	}
	if err := ValidateProxyURL(node.HTTPSProxy); err != nil {
		return fmt.Errorf("HTTPS 代理无效: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(node.AuthType)) {
	case "", SSHAuthManagedKey:
	case SSHAuthKeyFile:
		if strings.TrimSpace(node.KeyPath) == "" {
			return errors.New("选择本地私钥文件认证时，必须填写私钥路径")
		}
	case SSHAuthPrivateKey:
		if strings.TrimSpace(node.PrivateKeyPEM) == "" {
			return errors.New("选择粘贴私钥认证时，私钥内容不能为空")
		}
	case SSHAuthPassword:
		if node.Password == "" {
			return errors.New("选择密码认证时，SSH 密码不能为空")
		}
	default:
		return fmt.Errorf("不支持的认证方式 %q", node.AuthType)
	}
	return nil
}

// IsColabEnabled reports whether the optional Google Colab compute provider is enabled.
// When ColabEnabled is unset (nil), it auto-enables if colab-cli is detected or legacy multi-accounts exist.
func (s *Store) IsColabEnabled() bool {
	cfg := s.Get()
	if cfg.ColabEnabled != nil {
		return *cfg.ColabEnabled
	}
	if _, err := s.ResolveColabBin(); err == nil {
		return true
	}
	if len(cfg.Accounts) > 1 {
		return true
	}
	if s.hasPersistedFile() {
		// Existing colab-web installations without explicit flag keep Colab enabled by default unless turned off.
		return true
	}
	return false
}

func (s *Store) hasPersistedFile() bool {
	if s == nil || s.path == "" {
		return false
	}
	st, err := os.Stat(s.path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

// GetLocalNode returns the local Linux GPU node configuration.
func (s *Store) GetLocalNode() LocalNodeConfig {
	return s.Get().LocalNode
}

// UpdateLocalNode mutates and persists LocalNodeConfig.
func (s *Store) UpdateLocalNode(fn func(*LocalNodeConfig)) (LocalNodeConfig, error) {
	var res LocalNodeConfig
	var valErr error
	_, err := s.Update(func(c *AppConfig) {
		cand := c.LocalNode
		fn(&cand)
		if err := ValidateProxyURL(cand.HTTPProxy); err != nil {
			valErr = fmt.Errorf("HTTP 代理无效: %w", err)
			return
		}
		if err := ValidateProxyURL(cand.HTTPSProxy); err != nil {
			valErr = fmt.Errorf("HTTPS 代理无效: %w", err)
			return
		}
		normalizeLocalNodeConfig(&cand)
		c.LocalNode = cand
		res = cand
	})
	if valErr != nil {
		return LocalNodeConfig{}, valErr
	}
	if err != nil {
		return LocalNodeConfig{}, err
	}
	return res, nil
}

// ListSSHNodes returns a deep copy of all configured remote SSH server nodes.
func (s *Store) ListSSHNodes() []SSHNodeConfig {
	return cloneSSHNodes(s.Get().SSHNodes)
}

// EnabledSSHNodes returns all enabled remote SSH server nodes.
func (s *Store) EnabledSSHNodes() []SSHNodeConfig {
	list := s.ListSSHNodes()
	out := make([]SSHNodeConfig, 0, len(list))
	for _, n := range list {
		if n.Enabled {
			out = append(out, n)
		}
	}
	return out
}

// GetSSHNode looks up an SSH server node by ID.
func (s *Store) GetSSHNode(id string) (SSHNodeConfig, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return SSHNodeConfig{}, false
	}
	for _, n := range s.Get().SSHNodes {
		if n.ID == want {
			return cloneSSHNode(n), true
		}
	}
	return SSHNodeConfig{}, false
}

// AddSSHNode validates and persists a new remote SSH server node.
func (s *Store) AddSSHNode(node SSHNodeConfig) (SSHNodeConfig, error) {
	if strings.TrimSpace(node.ID) == "" {
		node.ID = GenerateSSHNodeID()
	}
	node.ID = strings.ToLower(strings.TrimSpace(node.ID))
	if !IsValidSSHNodeID(node.ID) {
		return SSHNodeConfig{}, errors.New("节点 ID 格式无效（仅允许小写字母、数字、下划线和连字符，1-32位）")
	}
	if err := validateSSHNodeInput(node); err != nil {
		return SSHNodeConfig{}, err
	}
	if node.CreatedAt.IsZero() {
		node.CreatedAt = time.Now().UTC()
	}

	var created SSHNodeConfig
	var addErr error
	_, err := s.Update(func(c *AppConfig) {
		for _, existing := range c.SSHNodes {
			if existing.ID == node.ID {
				addErr = fmt.Errorf("SSH 节点 ID %q 已存在", node.ID)
				return
			}
		}
		norm, ok := normalizeSSHNodeConfig(node, len(c.SSHNodes))
		if !ok {
			addErr = errors.New("SSH 节点配置无效")
			return
		}
		c.SSHNodes = append(c.SSHNodes, norm)
		created = cloneSSHNode(norm)
	})
	if addErr != nil {
		return SSHNodeConfig{}, addErr
	}
	if err != nil {
		return SSHNodeConfig{}, err
	}
	return created, nil
}

// UpdateSSHNode atomically updates an existing SSH server node.
func (s *Store) UpdateSSHNode(id string, fn func(*SSHNodeConfig)) (SSHNodeConfig, error) {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return SSHNodeConfig{}, errors.New("SSH 节点 ID 不能为空")
	}

	var updated SSHNodeConfig
	var updateErr error
	_, err := s.Update(func(c *AppConfig) {
		idx := -1
		for i := range c.SSHNodes {
			if c.SSHNodes[i].ID == want {
				idx = i
				break
			}
		}
		if idx < 0 {
			updateErr = fmt.Errorf("SSH 节点 %q 不存在", id)
			return
		}
		candidate := cloneSSHNode(c.SSHNodes[idx])
		fn(&candidate)
		if err := validateSSHNodeInput(candidate); err != nil {
			updateErr = err
			return
		}
		norm, ok := normalizeSSHNodeConfig(candidate, idx)
		if !ok {
			updateErr = errors.New("SSH 节点配置无效")
			return
		}
		c.SSHNodes[idx] = norm
		updated = cloneSSHNode(norm)
	})
	if updateErr != nil {
		return SSHNodeConfig{}, updateErr
	}
	if err != nil {
		return SSHNodeConfig{}, err
	}
	return updated, nil
}

// DeleteSSHNode deletes an SSH server node by ID.
func (s *Store) DeleteSSHNode(id string) error {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return errors.New("SSH 节点 ID 不能为空")
	}
	var delErr error
	_, err := s.Update(func(c *AppConfig) {
		idx := -1
		for i := range c.SSHNodes {
			if c.SSHNodes[i].ID == want {
				idx = i
				break
			}
		}
		if idx < 0 {
			delErr = fmt.Errorf("SSH 节点 %q 不存在", id)
			return
		}
		next := make([]SSHNodeConfig, 0, len(c.SSHNodes)-1)
		next = append(next, c.SSHNodes[:idx]...)
		next = append(next, c.SSHNodes[idx+1:]...)
		c.SSHNodes = next
	})
	if delErr != nil {
		return delErr
	}
	return err
}

func applyNonColabDefaults(j JasnaConfig, jasnaRoot, workDir, dlDir, outputDir string, maxConc int, gpuIndex string, ov *AccountJasnaOverride) JasnaConfig {
	effectiveWorkDir := cleanOptionalUnixDir(workDir)
	if effectiveWorkDir == "" {
		effectiveWorkDir = cleanOptionalUnixDir(j.WorkDir)
	}
	if effectiveWorkDir == "" {
		effectiveWorkDir = DefaultNonColabWorkDir
	}
	j.WorkDir = effectiveWorkDir

	if cleanedRoot := cleanOptionalUnixDir(jasnaRoot); cleanedRoot != "" {
		j.JasnaRoot = cleanedRoot
	} else if strings.TrimSpace(j.JasnaRoot) == "" {
		j.JasnaRoot = DefaultJasnaRoot
	}

	if cleanedDL := CleanOptionalSubdirOrUnixDir(dlDir); cleanedDL != "" {
		j.DownloadDir = JoinWorkSubdir(effectiveWorkDir, cleanedDL)
	} else if strings.TrimSpace(j.DownloadDir) == "" || strings.TrimSpace(j.DownloadDir) == "/content/jasna-inputs" {
		j.DownloadDir = JoinWorkSubdir(effectiveWorkDir, DefaultDownloadSubdir)
	} else {
		j.DownloadDir = ResolveUnderWorkDir(j.DownloadDir, effectiveWorkDir, DefaultDownloadSubdir)
	}

	if maxConc > 0 {
		j.MaxConcurrent = maxConc
	}
	// Default CUDA GPU is strictly per-node; never inherit global cfg.Jasna.GPUIndex.
	j.GPUIndex = strings.TrimSpace(gpuIndex)

	if cleanedOut := CleanOptionalSubdirOrUnixDir(outputDir); cleanedOut != "" {
		j.OutputDir = JoinWorkSubdir(effectiveWorkDir, cleanedOut)
	} else {
		j.OutputDir = ResolveUnderWorkDir(j.OutputDir, effectiveWorkDir, DefaultOutputSubdir)
	}

	// SSH and local nodes never support Colab /content/drive mount; clear DriveMountDir.
	j.DriveMountDir = ""
	// rclone.conf is strictly one-shot per node; never inherit global cfg.Jasna.RcloneConfig.
	j.RcloneConfig = ""
	hasExplicitUpload := false
	if ov != nil {
		if ov.ReleaseVersion != "" {
			j.ReleaseVersion = ov.ReleaseVersion
		}
		if ov.UploadMode != "" && ov.UploadMode != "drive_mount" {
			j.UploadMode = ov.UploadMode
			hasExplicitUpload = true
		}
		if ov.LocalCopyDir != "" {
			j.LocalCopyDir = ov.LocalCopyDir
		}
		if ov.DriveDest != "" {
			j.DriveDest = ov.DriveDest
		}
		if ov.RcloneConfig != "" {
			j.RcloneConfig = ov.RcloneConfig
			hasExplicitUpload = true
		}
		if ov.DriveChunkSize != "" {
			j.DriveChunkSize = ov.DriveChunkSize
		}
		if ov.DriveTransfers > 0 {
			j.DriveTransfers = ov.DriveTransfers
		}
		if ov.UploadSuffix != nil {
			j.UploadSuffix = *ov.UploadSuffix
		}
	}
	j.LocalCopyDir = ResolveUnderWorkDir(j.LocalCopyDir, effectiveWorkDir, DefaultArchiveSubdir)
	if j.UploadMode == "drive_mount" {
		if strings.TrimSpace(j.RcloneConfig) != "" {
			j.UploadMode = "rclone"
			j.AutoUpload = true
		} else {
			j.UploadMode = "none"
			j.AutoUpload = false
		}
	}
	if !hasExplicitUpload {
		// Private servers default to keeping outputs locally unless rclone or local_dir is configured.
		if j.UploadMode == "rclone" && strings.TrimSpace(j.RcloneConfig) == "" {
			j.UploadMode = "none"
			j.AutoUpload = false
		}
	} else if j.UploadMode == "none" {
		j.AutoUpload = false
	} else if j.UploadMode == "rclone" || j.UploadMode == "local_dir" {
		j.AutoUpload = true
	}
	return j
}

// ResolveLocalNodeJasnaConfig returns JasnaConfig adapted for the local Linux node.
func (s *Store) ResolveLocalNodeJasnaConfig() JasnaConfig {
	cfg := s.Get()
	ln := cfg.LocalNode
	j := applyNonColabDefaults(cfg.Jasna, ln.JasnaRoot, ln.WorkDir, ln.DownloadDir, ln.OutputDir, ln.MaxConcurrent, ln.GPUIndex, ln.JasnaOverride)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		j.WorkDir = ExpandUnixTilde(j.WorkDir, home)
		j.JasnaRoot = ExpandUnixTilde(j.JasnaRoot, home)
		j.DownloadDir = ExpandUnixTilde(j.DownloadDir, home)
		if j.OutputDir != "" {
			j.OutputDir = ExpandUnixTilde(j.OutputDir, home)
		}
		if j.LocalCopyDir != "" {
			j.LocalCopyDir = ExpandUnixTilde(j.LocalCopyDir, home)
		}
	}
	return j
}

// ResolveSSHNodeJasnaConfig returns JasnaConfig merged with an SSH server node's paths and upload overrides.
func (s *Store) ResolveSSHNodeJasnaConfig(nodeID string) JasnaConfig {
	cfg := s.Get()
	j := cfg.Jasna
	node, ok := s.GetSSHNode(nodeID)
	if !ok {
		return applyNonColabDefaults(j, "", "", "", "", 0, "", nil)
	}
	return applyNonColabDefaults(j, node.JasnaRoot, node.WorkDir, node.DownloadDir, node.OutputDir, node.MaxConcurrent, node.GPUIndex, node.JasnaOverride)
}

// ExpandUnixTilde expands leading "~" or "~/" using homeDir.
func ExpandUnixTilde(p, homeDir string) string {
	p = strings.TrimSpace(p)
	if p == "" || homeDir == "" {
		return p
	}
	if p == "~" {
		return homeDir
	}
	if strings.HasPrefix(p, "~/") {
		return path.Join(strings.TrimRight(homeDir, "/"), strings.TrimPrefix(p, "~/"))
	}
	return p
}
