package filesvc

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/transport"
)

var chmodModeRe = regexp.MustCompile(`^[0-7]{3,4}$`)

type remoteExecutor interface {
	Exec(ctx context.Context, nodeKey, command string, stdin io.Reader) (string, string, error)
	OpenReadStream(ctx context.Context, nodeKey, remotePath string) (int64, io.ReadCloser, func(), error)
	OpenWriteStream(ctx context.Context, nodeKey, remotePath string, r io.Reader) error
}

// Service provides unified remote and local file operations across Colab, SSH, and local Linux nodes.
type Service struct {
	colabSvc *colab.Service
	exec     remoteExecutor
	reg      *nodes.Registry
	store    *config.Store
}

// NewService constructs a unified file service.
func NewService(colabSvc *colab.Service, exec *transport.Executor, reg *nodes.Registry, store *config.Store) *Service {
	var re remoteExecutor
	if exec != nil {
		re = exec
	}
	return &Service{
		colabSvc: colabSvc,
		exec:     re,
		reg:      reg,
		store:    store,
	}
}

// DefaultWorkDir returns the default directory to browse for nodeKey.
func (s *Service) DefaultWorkDir(ctx context.Context, nodeKey string) string {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil || nk.Provider == nodes.ProviderColab {
		return "/content"
	}
	if s.reg != nil {
		workDir, _, _ := s.reg.ResolveNodePaths(nk.Raw)
		if workDir != "" && !strings.HasPrefix(workDir, "~") {
			return workDir
		}
	}
	if nk.Provider == nodes.ProviderLocal {
		if home, hErr := os.UserHomeDir(); hErr == nil && home != "" {
			ln := s.store.GetLocalNode()
			if ln.WorkDir != "" {
				return config.ExpandUnixTilde(ln.WorkDir, home)
			}
			return filepath.Clean(config.ExpandUnixTilde(config.DefaultNonColabWorkDir, home))
		}
		return "/root"
	}
	// Resolve remote HOME when work_dir still contains "~"
	if s.exec != nil {
		out, _, exErr := s.exec.Exec(ctx, nk.Raw, `printf '%s' "$HOME"`, nil)
		if exErr == nil {
			home := strings.TrimSpace(out)
			if home != "" {
				node, ok := s.store.GetSSHNode(nk.ID)
				if ok && node.WorkDir != "" {
					return config.ExpandUnixTilde(node.WorkDir, home)
				}
				return config.ExpandUnixTilde(config.DefaultNonColabWorkDir, home)
			}
		}
	}
	return "/root"
}

func (s *Service) resolvePath(ctx context.Context, nk nodes.NodeKey, rawPath string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return s.DefaultWorkDir(ctx, nk.Raw)
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if nk.Provider == nodes.ProviderLocal {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				return filepath.Clean(config.ExpandUnixTilde(p, home))
			}
		} else if nk.Provider == nodes.ProviderSSH && s.exec != nil {
			if out, _, err := s.exec.Exec(ctx, nk.Raw, `printf '%s' "$HOME"`, nil); err == nil {
				if home := strings.TrimSpace(out); home != "" {
					return colab.NormalizeRemotePath(config.ExpandUnixTilde(p, home))
				}
			}
		}
	}
	return colab.NormalizeRemotePath(p)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func isProtectedPath(p string) bool {
	norm := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
	switch norm {
	case "/", ".", "/content", "/root", "/home", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/var", "/proc", "/sys", "/dev":
		return true
	default:
		return false
	}
}

func sanitizeSingleName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, "/\\\r\n\x00") {
		return "", errors.New("文件名不能为空，且不能包含斜杠、.. 或非法字符")
	}
	return trimmed, nil
}

func (s *Service) configuredNodeDirs(ctx context.Context, nk nodes.NodeKey) []string {
	if s.store == nil {
		return nil
	}
	var rawDirs []string
	switch nk.Provider {
	case nodes.ProviderLocal:
		jCfg := s.store.ResolveLocalNodeJasnaConfig()
		rawDirs = []string{jCfg.WorkDir, jCfg.JasnaRoot, jCfg.DownloadDir, jCfg.OutputDir, jCfg.LocalCopyDir}
	case nodes.ProviderSSH:
		jCfg := s.store.ResolveSSHNodeJasnaConfig(nk.ID)
		rawDirs = []string{jCfg.WorkDir, jCfg.JasnaRoot, jCfg.DownloadDir, jCfg.OutputDir, jCfg.LocalCopyDir}
	case nodes.ProviderColab:
		jCfg := s.store.ResolveColabSessionJasnaConfig(nk.AccountID, nk.Raw)
		rawDirs = []string{jCfg.WorkDir, jCfg.JasnaRoot, jCfg.DownloadDir, jCfg.OutputDir, jCfg.LocalCopyDir, jCfg.DriveMountDir}
	}
	seen := make(map[string]struct{}, len(rawDirs))
	out := make([]string, 0, len(rawDirs))
	for _, raw := range rawDirs {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		resolved := s.resolvePath(ctx, nk, raw)
		norm := strings.TrimRight(strings.ReplaceAll(resolved, "\\", "/"), "/")
		if norm == "" {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func (s *Service) shouldAutoCreateDir(ctx context.Context, nk nodes.NodeKey, rawPath, target string) bool {
	if nk.Provider != nodes.ProviderLocal && nk.Provider != nodes.ProviderSSH && nk.Provider != nodes.ProviderColab {
		return false
	}
	if strings.TrimSpace(rawPath) == "" {
		return true
	}
	normTarget := strings.TrimRight(strings.ReplaceAll(target, "\\", "/"), "/")
	if normTarget == "" {
		return false
	}
	for _, cfgDir := range s.configuredNodeDirs(ctx, nk) {
		if cfgDir == normTarget {
			return true
		}
	}
	return false
}

func (s *Service) ensureParentDir(ctx context.Context, nk nodes.NodeKey, targetFile string) {
	if nk.Provider == nodes.ProviderLocal {
		parent := filepath.Dir(targetFile)
		if parent != "" && parent != "." {
			_ = os.MkdirAll(parent, 0o755)
		}
		return
	}
	if nk.Provider == nodes.ProviderSSH && s.exec != nil {
		parent := path.Dir(colab.NormalizeRemotePath(targetFile))
		if parent != "" && parent != "." && parent != "/" {
			_, _, _ = s.exec.Exec(ctx, nk.Raw, "mkdir -p -- "+shellQuote(parent), nil)
		}
	}
}

// ListFiles lists directory contents for any compute node.
func (s *Service) ListFiles(ctx context.Context, session, remotePath string, detail bool) ([]colab.FileEntry, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderColab {
		if s.colabSvc == nil {
			return nil, errors.New("Colab 服务未初始化")
		}
		target := s.resolvePath(ctx, nk, remotePath)
		autoCreate := s.shouldAutoCreateDir(ctx, nk, remotePath, target)
		return s.colabSvc.ListFilesWithAutoCreate(ctx, nk.Raw, remotePath, detail, autoCreate)
	}

	target := s.resolvePath(ctx, nk, remotePath)
	autoCreate := s.shouldAutoCreateDir(ctx, nk, remotePath, target)
	if nk.Provider == nodes.ProviderLocal {
		if autoCreate {
			_ = os.MkdirAll(target, 0o755)
		}
		return listLocalFiles(target)
	}
	return s.listSSHFiles(ctx, nk.Raw, target, autoCreate)
}

func listLocalFiles(target string) ([]colab.FileEntry, error) {
	// Auto-create default workspace if listing it for the first time doesn't exist? Keep standard os.ReadDir behavior,
	// unless target doesn't exist and is not root: return clear error.
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	out := make([]colab.FileEntry, 0, len(entries))
	for _, ent := range entries {
		full := filepath.Join(target, ent.Name())
		info, stErr := os.Stat(full)
		isDir := ent.IsDir()
		var szVal int64
		modStr := ""
		if stErr == nil {
			isDir = info.IsDir()
			if !isDir {
				szVal = info.Size()
			}
			modStr = info.ModTime().UTC().Format("2006-01-02 15:04:05")
		}
		szCopy := szVal
		out = append(out, colab.FileEntry{
			Name:    ent.Name(),
			Path:    filepath.ToSlash(full),
			IsDir:   isDir,
			Size:    &szCopy,
			ModTime: modStr,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (s *Service) listSSHFiles(ctx context.Context, nodeKey, target string, autoCreate bool) ([]colab.FileEntry, error) {
	if s.exec == nil {
		return nil, errors.New("传输执行层未初始化")
	}
	const sentinel = "__JASNA_LS__"
	pyAutoCreate := "False"
	shAutoCreate := ""
	if autoCreate {
		pyAutoCreate = "True"
		shAutoCreate = `mkdir -p -- "$TARGET" 2>/dev/null || true; `
	}
	py := fmt.Sprintf(`import datetime, json, os
_target = %q
_auto_create = %s
_out = []
try:
    if _auto_create and not os.path.isdir(_target):
        os.makedirs(_target, exist_ok=True)
    for _name in os.listdir(_target):
        _p = os.path.join(_target, _name)
        try:
            _st = os.stat(_p)
            _is_dir = os.path.isdir(_p)
            _out.append({
                "name": _name,
                "path": os.path.join(_target, _name).replace("\\", "/"),
                "is_dir": _is_dir,
                "size": 0 if _is_dir else _st.st_size,
                "mod_time": datetime.datetime.fromtimestamp(_st.st_mtime, datetime.timezone.utc).strftime("%%Y-%%m-%%d %%H:%%M:%%S")
            })
        except Exception:
            _out.append({"name": _name, "path": os.path.join(_target, _name), "is_dir": os.path.isdir(_p)})
    _out.sort(key=lambda x: (not x["is_dir"], x["name"].lower()))
    print(%q + json.dumps(_out))
except Exception as _e:
    print(%q + json.dumps({"error": str(_e)}))
`, target, pyAutoCreate, sentinel, sentinel)

	cmd := fmt.Sprintf(
		`if command -v python3 >/dev/null 2>&1; then python3 -; else TARGET=%s; %s[ -d "$TARGET" ] || { echo '%s{"error":"directory not found"}'; exit 0; }; for f in "$TARGET"/* "$TARGET"/.[!.]* "$TARGET"/..?*; do [ -e "$f" ] || continue; n="${f##*/}"; if [ -d "$f" ]; then d=true; sz=0; else d=false; sz=$(stat -c %%s -- "$f" 2>/dev/null || wc -c < "$f" 2>/dev/null || echo 0); fi; printf '__ITEM__\t%%s\t%%s\t%%s\n' "$n" "$d" "$sz"; done; fi`,
		shellQuote(target), shAutoCreate, sentinel,
	)
	stdout, stderr, err := s.exec.Exec(ctx, nodeKey, cmd, strings.NewReader(py))
	if err != nil && strings.TrimSpace(stdout) == "" {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}

	var fallback []colab.FileEntry
	for _, ln := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(ln, sentinel); idx >= 0 {
			raw := strings.TrimSpace(ln[idx+len(sentinel):])
			if strings.HasPrefix(raw, "{") {
				var errObj struct {
					Error string `json:"error"`
				}
				if json.Unmarshal([]byte(raw), &errObj) == nil && errObj.Error != "" {
					return nil, errors.New(errObj.Error)
				}
			}
			var items []colab.FileEntry
			if json.Unmarshal([]byte(raw), &items) == nil {
				return items, nil
			}
		}
		if strings.HasPrefix(ln, "__ITEM__\t") {
			parts := strings.SplitN(ln, "\t", 4)
			if len(parts) == 4 {
				name := parts[1]
				isDir := parts[2] == "true"
				sz, _ := strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
				fallback = append(fallback, colab.FileEntry{
					Name:  name,
					Path:  path.Join(target, name),
					IsDir: isDir,
					Size:  &sz,
				})
			}
		}
	}
	sort.Slice(fallback, func(i, j int) bool {
		if fallback[i].IsDir != fallback[j].IsDir {
			return fallback[i].IsDir
		}
		return strings.ToLower(fallback[i].Name) < strings.ToLower(fallback[j].Name)
	})
	return fallback, nil
}

// StatFile inspects metadata for remotePath.
func (s *Service) StatFile(ctx context.Context, session, remotePath string) (colab.FileStat, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return colab.FileStat{}, err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.StatFile(ctx, nk.Raw, remotePath)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	base := path.Base(target)

	if nk.Provider == nodes.ProviderLocal {
		info, stErr := os.Stat(target)
		if stErr != nil {
			if errors.Is(stErr, os.ErrNotExist) {
				return colab.FileStat{Path: target, Name: base, Exists: false}, nil
			}
			return colab.FileStat{}, stErr
		}
		return colab.FileStat{
			Path:         target,
			Name:         base,
			Exists:       true,
			IsDir:        info.IsDir(),
			Size:         info.Size(),
			StreamViaSSH: false,
		}, nil
	}

	cmd := fmt.Sprintf(
		"if [ ! -e %s ]; then echo 'MISSING'; elif [ -d %s ]; then echo 'DIR|0'; else stat -L -c 'FILE|%%s' -- %s; fi",
		shellQuote(target), shellQuote(target), shellQuote(target),
	)
	out, stderr, err := s.exec.Exec(ctx, nk.Raw, cmd, nil)
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return colab.FileStat{}, errors.New(msg)
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "MISSING" {
		return colab.FileStat{Path: target, Name: base, Exists: false}, nil
	}
	if strings.HasPrefix(trimmed, "DIR|") {
		return colab.FileStat{Path: target, Name: base, Exists: true, IsDir: true, StreamViaSSH: true}, nil
	}
	if strings.HasPrefix(trimmed, "FILE|") {
		var sz int64
		_, _ = fmt.Sscanf(strings.TrimPrefix(trimmed, "FILE|"), "%d", &sz)
		return colab.FileStat{Path: target, Name: base, Exists: true, IsDir: false, Size: sz, StreamViaSSH: true}, nil
	}
	return colab.FileStat{}, errors.New("无法解析远端文件信息")
}

// OpenDownloadStream opens a streaming file reader.
func (s *Service) OpenDownloadStream(ctx context.Context, session, remotePath string) (string, int64, io.ReadCloser, func(), error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return "", 0, nil, nil, err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.OpenDownloadStream(ctx, nk.Raw, remotePath)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	base := path.Base(target)
	if base == "" || base == "/" || base == "." {
		base = "download.bin"
	}
	size, rc, release, err := s.exec.OpenReadStream(ctx, nk.Raw, target)
	if err != nil {
		return "", 0, nil, nil, err
	}
	return base, size, rc, release, nil
}

var filesvcZipDownloadSeq atomic.Uint64

func isProtectedZipSource(p string) bool {
	norm := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
	switch norm {
	case "", ".", "/", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/var", "/proc", "/sys", "/dev":
		return true
	default:
		return false
	}
}

// OpenDownloadZipStream packs a target file/directory into a temporary .zip archive and streams it,
// cleaning up the temporary archive once closed.
func (s *Service) OpenDownloadZipStream(ctx context.Context, session, remotePath string) (string, int64, io.ReadCloser, func(), error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return "", 0, nil, nil, err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.OpenDownloadZipStream(ctx, nk.Raw, remotePath)
	}
	var target string
	if nk.Provider == nodes.ProviderLocal && filepath.IsAbs(strings.TrimSpace(remotePath)) {
		target = filepath.Clean(strings.TrimSpace(remotePath))
	} else {
		target = s.resolvePath(ctx, nk, remotePath)
	}
	if isProtectedZipSource(target) {
		return "", 0, nil, nil, fmt.Errorf("禁止直接打包下载受保护目录 %q", target)
	}
	slashTarget := strings.TrimRight(filepath.ToSlash(target), "/")
	base := path.Base(slashTarget)
	if base == "" || base == "/" || base == "." {
		base = "archive"
	}
	zipName := base
	if !strings.HasSuffix(strings.ToLower(zipName), ".zip") {
		zipName += ".zip"
	}

	if nk.Provider == nodes.ProviderLocal {
		tmpFile, cErr := os.CreateTemp("", "jasna-dl-*.zip")
		if cErr != nil {
			return "", 0, nil, nil, cErr
		}
		tmpZip := tmpFile.Name()
		_ = tmpFile.Close()
		if zErr := compressLocalZip([]string{target}, tmpZip); zErr != nil {
			_ = os.Remove(tmpZip)
			return "", 0, nil, nil, zErr
		}
		f, oErr := os.Open(tmpZip)
		if oErr != nil {
			_ = os.Remove(tmpZip)
			return "", 0, nil, nil, oErr
		}
		var size int64 = -1
		if st, stErr := f.Stat(); stErr == nil {
			size = st.Size()
		}
		var once sync.Once
		cleanupFn := func() {
			once.Do(func() {
				_ = f.Close()
				_ = os.Remove(tmpZip)
			})
		}
		return zipName, size, f, cleanupFn, nil
	}

	seq := filesvcZipDownloadSeq.Add(1)
	tmpRemoteZip := fmt.Sprintf("/tmp/jasna_dl_%d_%d.zip", time.Now().UnixNano(), seq)
	if _, cErr := s.CompressPaths(ctx, session, []string{target}, tmpRemoteZip); cErr != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = s.DeletePaths(cleanCtx, session, []string{tmpRemoteZip})
		cancel()
		return "", 0, nil, nil, cErr
	}
	_, size, rc, release, rErr := s.OpenDownloadStream(ctx, session, tmpRemoteZip)
	if rErr != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = s.DeletePaths(cleanCtx, session, []string{tmpRemoteZip})
		cancel()
		return "", 0, nil, nil, rErr
	}
	var once sync.Once
	cleanupFn := func() {
		once.Do(func() {
			if release != nil {
				release()
			}
			cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_, _ = s.DeletePaths(cleanCtx, session, []string{tmpRemoteZip})
			cancel()
		})
	}
	return zipName, size, rc, cleanupFn, nil
}

// ReadTextFile reads a UTF-8 text file up to 2MB.
func (s *Service) ReadTextFile(ctx context.Context, session, remotePath string) (string, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return "", err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.ReadTextFile(ctx, nk.Raw, remotePath)
	}
	_, _, rc, closeFn, err := s.OpenDownloadStream(ctx, nk.Raw, remotePath)
	if err != nil {
		return "", err
	}
	defer closeFn()
	const maxEditorBytes = 2 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(rc, maxEditorBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxEditorBytes {
		return "", fmt.Errorf("文件超过 2 MB，请使用直接下载")
	}
	return string(data), nil
}

// WriteTextFile writes text content atomically to remotePath.
func (s *Service) WriteTextFile(ctx context.Context, session, remotePath, content string) error {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.WriteTextFile(ctx, nk.Raw, remotePath, content)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	s.ensureParentDir(ctx, nk, target)
	return s.exec.OpenWriteStream(ctx, nk.Raw, target, strings.NewReader(content))
}

// UploadFile streams r into remotePath.
func (s *Service) UploadFile(ctx context.Context, session, remotePath, filename string, r io.Reader) error {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.UploadFile(ctx, nk.Raw, remotePath, filename, r)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	s.ensureParentDir(ctx, nk, target)
	return s.exec.OpenWriteStream(ctx, nk.Raw, target, r)
}

// MakeDir creates remotePath recursively.
func (s *Service) MakeDir(ctx context.Context, session, remotePath string) error {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.MakeDir(ctx, nk.Raw, remotePath)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	if nk.Provider == nodes.ProviderLocal {
		return os.MkdirAll(target, 0o755)
	}
	_, stderr, err := s.exec.Exec(ctx, nk.Raw, "mkdir -p -- "+shellQuote(target), nil)
	if err != nil {
		return execErrMessage(stderr, err)
	}
	return nil
}

// RemoveFile deletes a single file or directory.
func (s *Service) RemoveFile(ctx context.Context, session, remotePath string) error {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.RemoveFile(ctx, nk.Raw, remotePath)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	if isProtectedPath(target) {
		return fmt.Errorf("禁止删除受保护的系统目录或根目录 %q", target)
	}
	if nk.Provider == nodes.ProviderLocal {
		return os.RemoveAll(target)
	}
	_, stderr, err := s.exec.Exec(ctx, nk.Raw, "rm -rf -- "+shellQuote(target), nil)
	if err != nil {
		return execErrMessage(stderr, err)
	}
	return nil
}

// DeletePaths deletes multiple paths safely.
func (s *Service) DeletePaths(ctx context.Context, session string, paths []string) ([]string, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.DeletePaths(ctx, nk.Raw, paths)
	}
	if len(paths) == 0 {
		return nil, errors.New("未选择要删除的文件或目录")
	}
	cleaned := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := s.resolvePath(ctx, nk, raw)
		if isProtectedPath(p) {
			return nil, fmt.Errorf("禁止删除受保护的系统目录或根目录 %q", p)
		}
		cleaned = append(cleaned, p)
	}
	if nk.Provider == nodes.ProviderLocal {
		for _, p := range cleaned {
			if err := os.RemoveAll(p); err != nil {
				return nil, err
			}
		}
		return cleaned, nil
	}
	quoted := make([]string, len(cleaned))
	for i, p := range cleaned {
		quoted[i] = shellQuote(p)
	}
	_, stderr, err := s.exec.Exec(ctx, nk.Raw, "rm -rf -- "+strings.Join(quoted, " "), nil)
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return cleaned, nil
}

func execErrMessage(stderr string, err error) error {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return errors.New(msg)
	}
	return err
}

func isSameOrSubpath(parent, target string) bool {
	p := path.Clean(strings.ReplaceAll(strings.TrimSpace(parent), "\\", "/"))
	t := path.Clean(strings.ReplaceAll(strings.TrimSpace(target), "\\", "/"))
	if p == "" || t == "" {
		return false
	}
	if t == p {
		return true
	}
	return strings.HasPrefix(t, strings.TrimRight(p, "/")+"/")
}

func uniqueLocalCopyPath(dst string) string {
	if _, err := os.Lstat(dst); err != nil {
		return dst
	}
	dir := filepath.Dir(dst)
	name := filepath.Base(dst)
	stem := name
	ext := ""
	if info, err := os.Stat(dst); err != nil || !info.IsDir() {
		ext = filepath.Ext(name)
		stem = strings.TrimSuffix(name, ext)
	}
	for idx := 1; ; idx++ {
		suffix := "_copy"
		if idx > 1 {
			suffix = fmt.Sprintf("_copy%d", idx)
		}
		cand := filepath.Join(dir, stem+suffix+ext)
		if _, err := os.Lstat(cand); err != nil {
			return cand
		}
	}
}

func moveLocalPath(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else {
		// Fall back to recursive copy + remove when moving across mount points (EXDEV).
		if cpErr := copyLocalRecursive(src, dst); cpErr != nil {
			return err
		}
		return os.RemoveAll(src)
	}
}

func parseSSHFileOpOutput(stdout string) (map[string]any, error, bool) {
	const sentinel = "__JASNA_FOP__"
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, sentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(sentinel):])
			var out map[string]any
			if jsonErr := json.Unmarshal([]byte(raw), &out); jsonErr == nil {
				if okVal, _ := out["ok"].(bool); !okVal {
					errMsg, _ := out["error"].(string)
					if errMsg == "" {
						errMsg = "远端文件操作失败"
					}
					return out, errors.New(errMsg), true
				}
				return out, nil, true
			}
		}
	}
	return nil, nil, false
}

func (s *Service) runSSHFileOpPython(ctx context.Context, nodeKey, pyScript string) (map[string]any, error, bool) {
	if s.exec == nil {
		return nil, errors.New("SSH 执行器未初始化"), false
	}
	stdout, _, _ := s.exec.Exec(ctx, nodeKey, "python3 -", strings.NewReader(pyScript))
	return parseSSHFileOpOutput(stdout)
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if str, ok := item.(string); ok {
			out = append(out, str)
		}
	}
	return out
}

func moveLocalPaths(cleanedSrc []string, targetDir, cleanNewName string, overwrite bool) ([]string, error) {
	if cleanNewName != "" {
		src := cleanedSrc[0]
		if _, stErr := os.Lstat(src); stErr != nil {
			return nil, stErr
		}
		dst := filepath.Join(filepath.Dir(src), cleanNewName)
		if filepath.Clean(src) == filepath.Clean(dst) {
			return []string{dst}, nil
		}
		if !overwrite {
			if _, stErr := os.Lstat(dst); stErr == nil {
				return nil, fmt.Errorf("目标已存在: %s", dst)
			}
		} else {
			_ = os.RemoveAll(dst)
		}
		if err := moveLocalPath(src, dst); err != nil {
			return nil, err
		}
		return []string{dst}, nil
	}

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, err
	}
	results := make([]string, 0, len(cleanedSrc))
	for _, src := range cleanedSrc {
		info, stErr := os.Lstat(src)
		if stErr != nil {
			return nil, stErr
		}
		if info.IsDir() && isSameOrSubpath(src, targetDir) {
			return nil, fmt.Errorf("不能将目录移动到其自身或子目录中: %s", src)
		}
		dst := filepath.Join(targetDir, filepath.Base(src))
		if filepath.Clean(src) == filepath.Clean(dst) {
			results = append(results, dst)
			continue
		}
		if !overwrite {
			if _, err := os.Lstat(dst); err == nil {
				return nil, fmt.Errorf("目标已存在: %s", dst)
			}
		} else {
			_ = os.RemoveAll(dst)
		}
		if err := moveLocalPath(src, dst); err != nil {
			return nil, err
		}
		results = append(results, dst)
	}
	return results, nil
}

func copyLocalPaths(cleanedSrc []string, targetDir string, overwrite bool) ([]string, error) {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, err
	}
	cleanDest := path.Clean(strings.ReplaceAll(targetDir, "\\", "/"))
	results := make([]string, 0, len(cleanedSrc))
	for _, src := range cleanedSrc {
		info, stErr := os.Lstat(src)
		if stErr != nil {
			return nil, stErr
		}
		if info.IsDir() && isSameOrSubpath(src, targetDir) {
			return nil, fmt.Errorf("不能将目录复制到其自身或子目录中: %s", src)
		}
		dst := filepath.Join(targetDir, filepath.Base(src))
		if _, err := os.Lstat(dst); err == nil {
			srcParent := path.Clean(strings.ReplaceAll(filepath.Dir(src), "\\", "/"))
			if srcParent == cleanDest {
				dst = uniqueLocalCopyPath(dst)
			} else if !overwrite {
				return nil, fmt.Errorf("目标已存在: %s", dst)
			} else {
				_ = os.RemoveAll(dst)
			}
		}
		if err := copyLocalRecursive(src, dst); err != nil {
			return nil, err
		}
		results = append(results, dst)
	}
	return results, nil
}

// MovePaths moves or renames files/directories.
func (s *Service) MovePaths(ctx context.Context, session string, sources []string, destDir, newName string, overwrite bool) ([]string, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.MovePaths(ctx, nk.Raw, sources, destDir, newName, overwrite)
	}
	if len(sources) == 0 {
		return nil, errors.New("缺少源路径")
	}
	cleanedSrc := make([]string, 0, len(sources))
	for _, src := range sources {
		p := s.resolvePath(ctx, nk, src)
		if isProtectedPath(p) {
			return nil, fmt.Errorf("禁止移动系统关键目录 %q", p)
		}
		cleanedSrc = append(cleanedSrc, p)
	}

	var cleanNewName string
	if strings.TrimSpace(newName) != "" {
		if len(cleanedSrc) != 1 {
			return nil, errors.New("重命名操作仅支持单个文件或目录")
		}
		var nameErr error
		cleanNewName, nameErr = sanitizeSingleName(newName)
		if nameErr != nil {
			return nil, nameErr
		}
	}

	var targetDir string
	if cleanNewName == "" {
		if strings.TrimSpace(destDir) == "" {
			return nil, errors.New("缺少目标目录")
		}
		targetDir = s.resolvePath(ctx, nk, destDir)
	}

	if nk.Provider == nodes.ProviderLocal {
		return moveLocalPaths(cleanedSrc, targetDir, cleanNewName, overwrite)
	}

	reqJSON, _ := json.Marshal(map[string]any{
		"sources":   cleanedSrc,
		"dest_dir":  targetDir,
		"new_name":  cleanNewName,
		"overwrite": overwrite,
	})
	py := fmt.Sprintf(`import json, os, shutil
_req = json.loads(%q)
_results = []
try:
    _sources = _req["sources"]
    _dest_dir = _req["dest_dir"]
    _new_name = _req["new_name"]
    _overwrite = bool(_req["overwrite"])
    if _new_name:
        _src = _sources[0]
        if not os.path.lexists(_src):
            raise FileNotFoundError("源路径不存在: " + _src)
        _dst = os.path.join(os.path.dirname(_src.rstrip("/")), _new_name).replace("\\", "/")
        if os.path.abspath(_src) == os.path.abspath(_dst):
            _results.append(_dst)
        else:
            if os.path.lexists(_dst):
                if not _overwrite:
                    raise FileExistsError("目标已存在: " + _dst)
                if os.path.isdir(_dst) and not os.path.islink(_dst):
                    shutil.rmtree(_dst)
                else:
                    os.remove(_dst)
            shutil.move(_src, _dst)
            _results.append(_dst)
    else:
        os.makedirs(_dest_dir, exist_ok=True)
        for _src in _sources:
            if not os.path.lexists(_src):
                raise FileNotFoundError("源路径不存在: " + _src)
            _base = os.path.basename(_src.rstrip("/"))
            _dst = os.path.join(_dest_dir, _base).replace("\\", "/")
            _abs_src = os.path.realpath(_src)
            _abs_dst_dir = os.path.realpath(_dest_dir)
            if _abs_src == os.path.realpath(_dst):
                _results.append(_dst)
                continue
            if os.path.isdir(_src) and (_abs_dst_dir == _abs_src or _abs_dst_dir.startswith(_abs_src.rstrip("/") + "/")):
                raise ValueError("不能将目录移动到其自身或子目录中: " + _src)
            if os.path.lexists(_dst):
                if not _overwrite:
                    raise FileExistsError("目标目录已存在同名项: " + _dst)
                if os.path.isdir(_dst) and not os.path.islink(_dst):
                    shutil.rmtree(_dst)
                else:
                    os.remove(_dst)
            shutil.move(_src, _dst)
            _results.append(_dst)
    print("__JASNA_FOP__" + json.dumps({"ok": True, "paths": _results}))
except Exception as _e:
    print("__JASNA_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	if out, opErr, parsed := s.runSSHFileOpPython(ctx, nk.Raw, py); parsed {
		if opErr != nil {
			return nil, opErr
		}
		return toStringSlice(out["paths"]), nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Shell fallback when python3 is not installed on the target host.
	if cleanNewName != "" {
		dst := path.Join(path.Dir(cleanedSrc[0]), cleanNewName)
		if cleanedSrc[0] == dst {
			return []string{dst}, nil
		}
		var cmd string
		if !overwrite {
			cmd = fmt.Sprintf("if [ -e %s ]; then printf '%%s\\n' %s >&2; exit 1; fi; mv -- %s %s", shellQuote(dst), shellQuote("目标已存在: "+dst), shellQuote(cleanedSrc[0]), shellQuote(dst))
		} else {
			cmd = fmt.Sprintf("rm -rf -- %s && mv -- %s %s", shellQuote(dst), shellQuote(cleanedSrc[0]), shellQuote(dst))
		}
		_, stderr, mvErr := s.exec.Exec(ctx, nk.Raw, cmd, nil)
		if mvErr != nil {
			return nil, execErrMessage(stderr, mvErr)
		}
		return []string{dst}, nil
	}

	results := make([]string, 0, len(cleanedSrc))
	cmds := []string{"set -e", "mkdir -p -- " + shellQuote(targetDir)}
	for _, src := range cleanedSrc {
		dst := path.Join(targetDir, path.Base(src))
		results = append(results, dst)
		if src == dst {
			continue
		}
		if overwrite {
			cmds = append(cmds, fmt.Sprintf("rm -rf -- %s && mv -- %s %s", shellQuote(dst), shellQuote(src), shellQuote(dst)))
		} else {
			cmds = append(cmds, fmt.Sprintf("[ ! -e %s ] || { printf '%%s\\n' %s >&2; exit 1; }; mv -- %s %s", shellQuote(dst), shellQuote("目标已存在: "+dst), shellQuote(src), shellQuote(dst)))
		}
	}
	_, stderr, mvErr := s.exec.Exec(ctx, nk.Raw, strings.Join(cmds, "; "), nil)
	if mvErr != nil {
		return nil, execErrMessage(stderr, mvErr)
	}
	return results, nil
}

// CopyPaths copies files/directories into destDir (auto-suffixing same-folder copies).
func (s *Service) CopyPaths(ctx context.Context, session string, sources []string, destDir string, overwrite bool) ([]string, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.CopyPaths(ctx, nk.Raw, sources, destDir, overwrite)
	}
	if len(sources) == 0 || strings.TrimSpace(destDir) == "" {
		return nil, errors.New("缺少源路径或目标目录")
	}
	targetDir := s.resolvePath(ctx, nk, destDir)
	cleanedSrc := make([]string, 0, len(sources))
	for _, raw := range sources {
		cleanedSrc = append(cleanedSrc, s.resolvePath(ctx, nk, raw))
	}
	if nk.Provider == nodes.ProviderLocal {
		return copyLocalPaths(cleanedSrc, targetDir, overwrite)
	}

	reqJSON, _ := json.Marshal(map[string]any{
		"sources":   cleanedSrc,
		"dest_dir":  targetDir,
		"overwrite": overwrite,
	})
	py := fmt.Sprintf(`import json, os, shutil
_req = json.loads(%q)
_results = []
def _unique_copy_path(dst):
    if not os.path.lexists(dst):
        return dst
    _dir = os.path.dirname(dst)
    _name = os.path.basename(dst)
    if os.path.isdir(dst):
        _stem, _ext = _name, ""
    else:
        _stem, _ext = os.path.splitext(_name)
    _idx = 1
    while True:
        _suffix = "_copy" if _idx == 1 else f"_copy{_idx}"
        _cand = os.path.join(_dir, f"{_stem}{_suffix}{_ext}").replace("\\", "/")
        if not os.path.lexists(_cand):
            return _cand
        _idx += 1

try:
    _dest_dir = _req["dest_dir"]
    _overwrite = bool(_req["overwrite"])
    os.makedirs(_dest_dir, exist_ok=True)
    for _src in _req["sources"]:
        if not os.path.lexists(_src):
            raise FileNotFoundError("源路径不存在: " + _src)
        _abs_src = os.path.realpath(_src)
        _abs_dest_dir = os.path.realpath(_dest_dir)
        if os.path.isdir(_src) and (_abs_dest_dir == _abs_src or _abs_dest_dir.startswith(_abs_src.rstrip("/") + "/")):
            raise ValueError("不能将目录复制到其自身或子目录中: " + _src)
        _base = os.path.basename(_src.rstrip("/"))
        _dst = os.path.join(_dest_dir, _base).replace("\\", "/")
        if os.path.lexists(_dst):
            if os.path.realpath(os.path.dirname(_src.rstrip("/"))) == _abs_dest_dir:
                _dst = _unique_copy_path(_dst)
            elif not _overwrite:
                raise FileExistsError("目标目录已存在同名项: " + _dst)
            else:
                if os.path.isdir(_dst) and not os.path.islink(_dst):
                    shutil.rmtree(_dst)
                else:
                    os.remove(_dst)
        if os.path.isdir(_src):
            shutil.copytree(_src, _dst, symlinks=True)
        else:
            shutil.copy2(_src, _dst)
        _results.append(_dst)
    print("__JASNA_FOP__" + json.dumps({"ok": True, "paths": _results}))
except Exception as _e:
    print("__JASNA_FOP__" + json.dumps({"ok": False, "error": str(_e)}))
`, string(reqJSON))

	if out, opErr, parsed := s.runSSHFileOpPython(ctx, nk.Raw, py); parsed {
		if opErr != nil {
			return nil, opErr
		}
		return toStringSlice(out["paths"]), nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Shell fallback when python3 is not installed on the target host.
	results := make([]string, 0, len(cleanedSrc))
	cmds := []string{"set -e", "mkdir -p -- " + shellQuote(targetDir)}
	for _, src := range cleanedSrc {
		dst := path.Join(targetDir, path.Base(src))
		if path.Clean(path.Dir(src)) == path.Clean(targetDir) {
			return nil, fmt.Errorf("同目录复制需要远端 python3 或请指定其他目标目录: %s", src)
		}
		results = append(results, dst)
		if !overwrite {
			cmds = append(cmds, fmt.Sprintf("[ ! -e %s ] || { printf '%%s\\n' %s >&2; exit 1; }", shellQuote(dst), shellQuote("目标已存在: "+dst)))
		} else {
			cmds = append(cmds, fmt.Sprintf("rm -rf -- %s", shellQuote(dst)))
		}
		cmds = append(cmds, fmt.Sprintf("cp -a -- %s %s", shellQuote(src), shellQuote(dst)))
	}
	_, stderr, cpErr := s.exec.Exec(ctx, nk.Raw, strings.Join(cmds, "; "), nil)
	if cpErr != nil {
		return nil, execErrMessage(stderr, cpErr)
	}
	return results, nil
}

func copyLocalRecursive(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyLocalRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	rf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer rf.Close()
	wf, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	if _, err := io.Copy(wf, rf); err != nil {
		_ = wf.Close()
		return err
	}
	return wf.Close()
}

// ExtractArchive extracts zip/tar archives on any node.
func (s *Service) ExtractArchive(ctx context.Context, session, archivePath, destDir string) (string, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return "", err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.ExtractArchive(ctx, nk.Raw, archivePath, destDir)
	}
	src := s.resolvePath(ctx, nk, archivePath)
	dst := strings.TrimSpace(destDir)
	if dst == "" {
		dst = path.Dir(src)
	} else {
		dst = s.resolvePath(ctx, nk, dst)
	}
	if nk.Provider == nodes.ProviderLocal {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return "", err
		}
		low := strings.ToLower(src)
		if strings.HasSuffix(low, ".zip") {
			if err := extractLocalZip(src, dst); err != nil {
				return "", err
			}
			return dst, nil
		}
		if out, cmdErr := exec.CommandContext(ctx, "tar", "-xf", src, "-C", dst).CombinedOutput(); cmdErr != nil {
			return "", fmt.Errorf("解压失败: %s", strings.TrimSpace(string(out)))
		}
		return dst, nil
	}

	cmd := fmt.Sprintf(
		`set -e; SRC=%s; DST=%s; mkdir -p -- "$DST"; case "$SRC" in *.zip) if command -v unzip >/dev/null 2>&1; then unzip -o -q "$SRC" -d "$DST"; else python3 -m zipfile -e "$SRC" "$DST"; fi ;; *.tar.zst) zstd -dc "$SRC" | tar -xpf - --no-same-owner -C "$DST" ;; *) tar -xf "$SRC" -C "$DST" ;; esac`,
		shellQuote(src), shellQuote(dst),
	)
	_, stderr, exErr := s.exec.Exec(ctx, nk.Raw, cmd, nil)
	if exErr != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = exErr.Error()
		}
		return "", errors.New(msg)
	}
	return dst, nil
}

func extractLocalZip(archivePath, destDir string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer r.Close()
	cleanDest := filepath.Clean(destDir)
	for _, f := range r.File {
		target := filepath.Join(cleanDest, f.Name)
		rel, relErr := filepath.Rel(cleanDest, target)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("不安全的压缩包路径: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, cpErr := io.Copy(outFile, rc)
		_ = rc.Close()
		_ = outFile.Close()
		if cpErr != nil {
			return cpErr
		}
	}
	return nil
}

// CompressPaths packs files/directories into a zip archive.
func (s *Service) CompressPaths(ctx context.Context, session string, sources []string, outputZip string) (string, error) {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return "", err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.CompressPaths(ctx, nk.Raw, sources, outputZip)
	}
	if len(sources) == 0 {
		return "", errors.New("未选择要压缩的文件或目录")
	}
	cleanedSrc := make([]string, 0, len(sources))
	for _, raw := range sources {
		cleanedSrc = append(cleanedSrc, s.resolvePath(ctx, nk, raw))
	}
	outPath := strings.TrimSpace(outputZip)
	if outPath == "" {
		baseName := "archive"
		if len(cleanedSrc) == 1 {
			baseName = path.Base(cleanedSrc[0])
		}
		outPath = path.Join(path.Dir(cleanedSrc[0]), fmt.Sprintf("%s_%s.zip", baseName, time.Now().Format("20060102_150405")))
	} else {
		outPath = s.resolvePath(ctx, nk, outPath)
	}
	if !strings.HasSuffix(strings.ToLower(outPath), ".zip") {
		outPath += ".zip"
	}

	if nk.Provider == nodes.ProviderLocal {
		if err := compressLocalZip(cleanedSrc, outPath); err != nil {
			return "", err
		}
		return outPath, nil
	}

	reqPayload, _ := json.Marshal(map[string]any{
		"sources": cleanedSrc,
		"output":  outPath,
	})
	py := fmt.Sprintf(`import json, os, zipfile
_req = json.loads(%q)
_out = _req["output"]
os.makedirs(os.path.dirname(_out) or ".", exist_ok=True)
with zipfile.ZipFile(_out, "w", zipfile.ZIP_DEFLATED) as _zf:
    for _src in _req["sources"]:
        _base = os.path.dirname(_src.rstrip("/"))
        if os.path.isdir(_src):
            for _root, _dirs, _files in os.walk(_src):
                if not _files and not _dirs:
                    _zf.write(_root, os.path.relpath(_root, _base))
                for _f in _files:
                    _fp = os.path.join(_root, _f)
                    if os.path.abspath(_fp) == os.path.abspath(_out):
                        continue
                    _zf.write(_fp, os.path.relpath(_fp, _base))
        elif os.path.exists(_src):
            _zf.write(_src, os.path.basename(_src))
`, string(reqPayload))
	_, stderr, cpErr := s.exec.Exec(ctx, nk.Raw, "python3 -", strings.NewReader(py))
	if cpErr != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = cpErr.Error()
		}
		return "", errors.New(msg)
	}
	return outPath, nil
}

func compressLocalZip(sources []string, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	zfFile, err := os.Create(outPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(zfFile)
	closed := false
	defer func() {
		if !closed {
			_ = zw.Close()
			_ = zfFile.Close()
		}
	}()

	for _, src := range sources {
		info, err := os.Stat(src)
		if err != nil {
			return err
		}
		baseDir := filepath.Dir(src)
		if info.IsDir() {
			if err := filepath.WalkDir(src, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.IsDir() {
					entries, rErr := os.ReadDir(p)
					if rErr == nil && len(entries) == 0 {
						rel, err := filepath.Rel(baseDir, p)
						if err != nil {
							return err
						}
						slash := filepath.ToSlash(rel)
						if !strings.HasSuffix(slash, "/") {
							slash += "/"
						}
						_, err = zw.Create(slash)
						return err
					}
					return nil
				}
				rel, err := filepath.Rel(baseDir, p)
				if err != nil {
					return err
				}
				w, err := zw.Create(filepath.ToSlash(rel))
				if err != nil {
					return err
				}
				rf, err := os.Open(p)
				if err != nil {
					return err
				}
				_, cpErr := io.Copy(w, rf)
				_ = rf.Close()
				return cpErr
			}); err != nil {
				return err
			}
		} else {
			w, err := zw.Create(filepath.Base(src))
			if err != nil {
				return err
			}
			rf, err := os.Open(src)
			if err != nil {
				return err
			}
			_, cpErr := io.Copy(w, rf)
			_ = rf.Close()
			if cpErr != nil {
				return cpErr
			}
		}
	}
	closed = true
	if err := zw.Close(); err != nil {
		_ = zfFile.Close()
		return err
	}
	return zfFile.Close()
}

// ChmodPath changes UNIX file permissions.
func (s *Service) ChmodPath(ctx context.Context, session, remotePath, mode string) error {
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		return err
	}
	if nk.Provider == nodes.ProviderColab {
		return s.colabSvc.ChmodPath(ctx, nk.Raw, remotePath, mode)
	}
	target := s.resolvePath(ctx, nk, remotePath)
	m := strings.TrimSpace(mode)
	if !chmodModeRe.MatchString(m) {
		return errors.New("权限值必须是 3 到 4 位八进制数字（例如 755 或 0644）")
	}
	if nk.Provider == nodes.ProviderLocal {
		val, pErr := strconv.ParseUint(m, 8, 32)
		if pErr != nil {
			return pErr
		}
		return os.Chmod(target, os.FileMode(val))
	}
	_, stderr, chErr := s.exec.Exec(ctx, nk.Raw, fmt.Sprintf("chmod %s -- %s", m, shellQuote(target)), nil)
	if chErr != nil {
		return execErrMessage(stderr, chErr)
	}
	return nil
}
