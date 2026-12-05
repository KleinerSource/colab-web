package colab

import (
	"errors"
	"regexp"
	"strings"

	"jasna-studio/internal/config"
)

const sessionRefSeparator = "::"

var endpointRe = regexp.MustCompile(`^[A-Za-z0-9._-]{3,128}$`)

// SessionRef identifies a session scoped to a specific Colab account.
// For the built-in default account ("default"), StorageKey() returns the bare SessionName
// to stay 100% backward compatible with existing API routes, task stores, and clients.
type SessionRef struct {
	AccountID   string
	SessionName string
}

// IsDefaultAccount reports whether ref targets the built-in system default account.
func (r SessionRef) IsDefaultAccount() bool {
	return r.AccountID == "" || r.AccountID == config.DefaultSystemAccountID
}

// StorageKey returns the globally unique key representing this account + session pair.
func (r SessionRef) StorageKey() string {
	return FormatSessionRef(r.AccountID, r.SessionName)
}

// FormatSessionRef returns the canonical API/storage key for (accountID, sessionName).
func FormatSessionRef(accountID, sessionName string) string {
	acc := strings.ToLower(strings.TrimSpace(accountID))
	name := strings.TrimSpace(sessionName)
	if acc == "" || acc == config.DefaultSystemAccountID {
		return name
	}
	return acc + sessionRefSeparator + name
}

// IsValidEndpoint reports whether endpoint matches a safe Colab runtime endpoint identifier.
func IsValidEndpoint(endpoint string) bool {
	return endpointRe.MatchString(strings.TrimSpace(endpoint))
}

// ParseOrphanSessionKey parses "<accountID>::?::<endpoint>" (or legacy "<accountID>::orphan::<endpoint>")
// into normalized accountID and endpoint components.
func ParseOrphanSessionKey(raw string) (accountID, endpoint string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false
	}
	parts := strings.SplitN(trimmed, sessionRefSeparator, 3)
	if len(parts) != 3 {
		return "", "", false
	}
	marker := strings.TrimSpace(parts[1])
	if marker != "?" && marker != "orphan" {
		return "", "", false
	}
	acc := strings.ToLower(strings.TrimSpace(parts[0]))
	if acc == "" {
		acc = config.DefaultSystemAccountID
	}
	if !config.IsValidAccountID(acc) {
		return "", "", false
	}
	ep := strings.TrimSpace(parts[2])
	if !IsValidEndpoint(ep) {
		return "", "", false
	}
	return acc, ep, true
}

// FormatOrphanSessionKey produces a stable unique display/React key for orphan (`?`) sessions.
func FormatOrphanSessionKey(accountID, endpoint string) string {
	acc := strings.ToLower(strings.TrimSpace(accountID))
	if acc == "" {
		acc = config.DefaultSystemAccountID
	}
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		ep = "unknown"
	}
	return acc + sessionRefSeparator + "?" + sessionRefSeparator + ep
}

// ParseSessionRef parses either "<accountID>::<sessionName>" or bare "<sessionName>"
// using fallbackAccountID (defaulting to "default") when no prefix is present.
func ParseSessionRef(raw, fallbackAccountID string) (SessionRef, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return SessionRef{}, errors.New("无效的会话名称")
	}

	fallback := strings.ToLower(strings.TrimSpace(fallbackAccountID))
	if fallback == "" {
		fallback = config.DefaultSystemAccountID
	}
	if !config.IsValidAccountID(fallback) {
		return SessionRef{}, errors.New("无效的默认账号 ID")
	}

	if accPart, sessPart, ok := strings.Cut(trimmed, sessionRefSeparator); ok {
		acc := strings.ToLower(strings.TrimSpace(accPart))
		sess := strings.TrimSpace(sessPart)
		if !config.IsValidAccountID(acc) {
			return SessionRef{}, errors.New("无效的账号 ID")
		}
		if !IsValidSessionName(sess) {
			return SessionRef{}, errors.New("无效的会话名称")
		}
		return SessionRef{
			AccountID:   acc,
			SessionName: sess,
		}, nil
	}

	if !IsValidSessionName(trimmed) {
		return SessionRef{}, errors.New("无效的会话名称")
	}
	return SessionRef{
		AccountID:   fallback,
		SessionName: trimmed,
	}, nil
}
