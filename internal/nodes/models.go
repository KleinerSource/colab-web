package nodes

import (
	"errors"
	"strings"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

// ProviderKind identifies which compute backend powers a node.
type ProviderKind string

const (
	ProviderLocal ProviderKind = "local"
	ProviderSSH   ProviderKind = "ssh"
	ProviderColab ProviderKind = "colab"
)

// NodeKey uniquely identifies a compute node across local, SSH, and Colab providers.
type NodeKey struct {
	Provider  ProviderKind
	ID        string // "host" for local, ssh node ID for ssh, session name for colab
	AccountID string // populated for colab
	Raw       string // canonical key string: "local::host", "ssh::<id>", or colab StorageKey()
}

// ParseNodeKey parses a node/session identifier into a typed NodeKey.
func ParseNodeKey(raw string) (NodeKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return NodeKey{}, errors.New("节点或会话标识不能为空")
	}
	lower := strings.ToLower(trimmed)
	if lower == "local" || lower == config.LocalNodeKey {
		return NodeKey{
			Provider: ProviderLocal,
			ID:       "host",
			Raw:      config.LocalNodeKey,
		}, nil
	}
	if strings.HasPrefix(lower, "ssh::") {
		id := strings.ToLower(strings.TrimSpace(trimmed[len("ssh::"):]))
		if !config.IsValidSSHNodeID(id) {
			return NodeKey{}, errors.New("无效的 SSH 节点 ID")
		}
		return NodeKey{
			Provider: ProviderSSH,
			ID:       id,
			Raw:      "ssh::" + id,
		}, nil
	}

	ref, err := colab.ParseSessionRef(trimmed, config.DefaultSystemAccountID)
	if err != nil {
		return NodeKey{}, err
	}
	return NodeKey{
		Provider:  ProviderColab,
		ID:        ref.SessionName,
		AccountID: ref.AccountID,
		Raw:       ref.StorageKey(),
	}, nil
}

// FormatSSHNodeKey formats the canonical NodeKey string for an SSH node ID.
func FormatSSHNodeKey(id string) string {
	return "ssh::" + strings.ToLower(strings.TrimSpace(id))
}

// ProbeSummary holds lightweight host/GPU metadata collected from a local or SSH node.
type ProbeSummary struct {
	Online      bool
	OSInfo      string
	Arch        string
	HomeDir     string
	GPUNames    []string
	GPUCount    int
	DriverVer   string
	LatencyMs   int64
	Error       string
	ProbedAtSec int64
}
