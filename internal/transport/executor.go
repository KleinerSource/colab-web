package transport

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
)

// Executor provides unified command execution, streaming, and file I/O across
// local Linux hosts, direct SSH servers, and Google Colab runtimes.
type Executor struct {
	pool  *sshpool.Pool
	store *config.Store
}

// NewExecutor creates a unified TargetExecutor.
func NewExecutor(pool *sshpool.Pool, store *config.Store) *Executor {
	return &Executor{
		pool:  pool,
		store: store,
	}
}

// Pool returns the underlying SSH multiplexing pool.
func (e *Executor) Pool() *sshpool.Pool {
	return e.pool
}

// IsReady reports whether commands can be executed on nodeKey via this transport.
func (e *Executor) IsReady(nodeKey string) bool {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return false
	}
	switch nk.Provider {
	case nodes.ProviderLocal:
		return runtime.GOOS == "linux" && e.store != nil && e.store.GetLocalNode().Enabled
	case nodes.ProviderSSH:
		if e.pool == nil || e.store == nil {
			return false
		}
		n, ok := e.store.GetSSHNode(nk.ID)
		return ok && n.Enabled
	default:
		return e.pool != nil && e.store != nil && e.store.InspectSSHKeys().Ready
	}
}

// Status returns the SSH tunnel status (for local nodes, reports Active=true when enabled on Linux).
func (e *Executor) Status(nodeKey string) sshpool.TunnelStatus {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err == nil && nk.Provider == nodes.ProviderLocal {
		now := time.Now()
		active := runtime.GOOS == "linux" && e.store != nil && e.store.GetLocalNode().Enabled
		st := sshpool.TunnelStatus{
			Session:        nk.Raw,
			Active:         active,
			ActiveChannels: 0,
		}
		if active {
			st.ConnectedAt = &now
		}
		return st
	}
	if e.pool == nil {
		return sshpool.TunnelStatus{Session: nodeKey}
	}
	return e.pool.Status(nodeKey)
}

// Disconnect closes the shared SSH tunnel for SSH/Colab nodes (no-op for local).
func (e *Executor) Disconnect(nodeKey string) bool {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err == nil && nk.Provider == nodes.ProviderLocal {
		return false
	}
	if e.pool == nil {
		return false
	}
	return e.pool.Disconnect(nodeKey)
}

// Exec executes a non-PTY shell command on the target node.
func (e *Executor) Exec(ctx context.Context, nodeKey, command string, stdin io.Reader) (string, string, error) {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return "", "", err
	}
	if nk.Provider == nodes.ProviderLocal {
		if e.store == nil || !e.store.GetLocalNode().Enabled {
			return "", "", errors.New("本机 GPU 节点未启用")
		}
		return execLocalShell(ctx, command, stdin)
	}
	if e.pool == nil {
		return "", "", errors.New("SSH 连接池未初始化")
	}
	return e.pool.Exec(ctx, nk.Raw, command, stdin)
}

// ExecBinary runs an executable directly on local nodes or via quoted shell command over SSH.
func (e *Executor) ExecBinary(ctx context.Context, nodeKey, binPath string, args []string, stdin io.Reader) (string, string, error) {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return "", "", err
	}
	if nk.Provider == nodes.ProviderLocal {
		if e.store == nil || !e.store.GetLocalNode().Enabled {
			return "", "", errors.New("本机 GPU 节点未启用")
		}
		return execLocalBinary(ctx, binPath, args, stdin)
	}
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, shellQuote(binPath))
	for _, a := range args {
		quoted = append(quoted, shellQuote(a))
	}
	return e.Exec(ctx, nk.Raw, strings.Join(quoted, " "), stdin)
}

// OpenCommandStream launches a long-lived streaming command on the target node.
func (e *Executor) OpenCommandStream(ctx context.Context, nodeKey, command string) (*sshpool.CommandStream, error) {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderLocal {
		if e.store == nil || !e.store.GetLocalNode().Enabled {
			return nil, errors.New("本机 GPU 节点未启用")
		}
		return openLocalCommandStream(ctx, command)
	}
	if e.pool == nil {
		return nil, errors.New("SSH 连接池未初始化")
	}
	return e.pool.OpenCommandStream(ctx, nk.Raw, command)
}

// OpenBinaryStream launches a long-lived streaming binary directly on local Linux hosts (bypassing bash -lc)
// or via safely quoted SSH execution on remote SSH / Colab nodes.
func (e *Executor) OpenBinaryStream(ctx context.Context, nodeKey, binPath string, args []string) (*sshpool.CommandStream, error) {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return nil, err
	}
	if nk.Provider == nodes.ProviderLocal {
		if e.store == nil || !e.store.GetLocalNode().Enabled {
			return nil, errors.New("本机 GPU 节点未启用")
		}
		return openLocalBinaryStream(ctx, binPath, args)
	}
	if e.pool == nil {
		return nil, errors.New("SSH 连接池未初始化")
	}
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, shellQuote(binPath))
	for _, a := range args {
		quoted = append(quoted, shellQuote(a))
	}
	return e.pool.OpenCommandStream(ctx, nk.Raw, strings.Join(quoted, " "))
}

// OpenReadStream opens a streaming file reader for remotePath on the target node.
func (e *Executor) OpenReadStream(ctx context.Context, nodeKey, remotePath string) (int64, io.ReadCloser, func(), error) {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return 0, nil, nil, err
	}
	if nk.Provider == nodes.ProviderLocal {
		if e.store == nil || !e.store.GetLocalNode().Enabled {
			return 0, nil, nil, errors.New("本机 GPU 节点未启用")
		}
		return openLocalReadStream(remotePath)
	}
	if e.pool == nil {
		return 0, nil, nil, errors.New("SSH 连接池未初始化")
	}
	return e.pool.OpenReadStream(ctx, nk.Raw, remotePath)
}

// OpenWriteStream atomically streams data into remotePath on the target node.
func (e *Executor) OpenWriteStream(ctx context.Context, nodeKey, remotePath string, r io.Reader) error {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return err
	}
	if nk.Provider == nodes.ProviderLocal {
		if e.store == nil || !e.store.GetLocalNode().Enabled {
			return errors.New("本机 GPU 节点未启用")
		}
		return openLocalWriteStream(ctx, remotePath, r)
	}
	if e.pool == nil {
		return errors.New("SSH 连接池未初始化")
	}
	return e.pool.OpenWriteStream(ctx, nk.Raw, remotePath, r)
}

// ProbeNode gathers lightweight OS, arch, HOME, and GPU summary for local or SSH nodes.
func (e *Executor) ProbeNode(ctx context.Context, nodeKey string) (nodes.ProbeSummary, error) {
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return nodes.ProbeSummary{}, err
	}
	if nk.Provider == nodes.ProviderLocal {
		return probeLocalNode(ctx)
	}
	if e.pool == nil {
		return nodes.ProbeSummary{}, errors.New("SSH 连接池未初始化")
	}
	return e.pool.ProbeNode(ctx, nk.Raw)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func probeLocalHostFallback() nodes.ProbeSummary {
	sum := nodes.ProbeSummary{
		Online:      runtime.GOOS == "linux",
		OSInfo:      runtime.GOOS + "/" + runtime.GOARCH,
		Arch:        runtime.GOARCH,
		ProbedAtSec: time.Now().Unix(),
	}
	if out, err := exec.Command("nvidia-smi", "--query-gpu=name,driver_version", "--format=csv,noheader").Output(); err == nil {
		for _, ln := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
			parts := strings.SplitN(strings.TrimSpace(ln), ",", 2)
			if len(parts) >= 1 && strings.TrimSpace(parts[0]) != "" {
				sum.GPUNames = append(sum.GPUNames, strings.TrimSpace(parts[0]))
				sum.GPUCount = len(sum.GPUNames)
			}
			if len(parts) >= 2 && sum.DriverVer == "" {
				sum.DriverVer = strings.TrimSpace(parts[1])
			}
		}
	}
	_ = filepath.Separator
	_ = strconv.Itoa(0)
	return sum
}
