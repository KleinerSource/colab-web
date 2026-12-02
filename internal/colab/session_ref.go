package colab

import (
	"errors"
	"strings"

	"jasna-studio/internal/config"
)

const sessionRefSeparator = "::"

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
