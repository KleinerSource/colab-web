package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
)

func parseLogFilterFromRequest(r *http.Request) eventlog.QueryFilter {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	beforeSeq, _ := strconv.ParseInt(q.Get("before_seq"), 10, 64)
	return eventlog.QueryFilter{
		Level:     eventlog.Level(strings.TrimSpace(q.Get("level"))),
		Category:  eventlog.Category(strings.TrimSpace(q.Get("category"))),
		AccountID: strings.TrimSpace(q.Get("account")),
		Session:   strings.TrimSpace(q.Get("session")),
		Q:         strings.TrimSpace(q.Get("q")),
		BeforeSeq: beforeSeq,
		Limit:     limit,
	}
}

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	if s.eventLog == nil {
		writeJSON(w, http.StatusOK, eventlog.QueryResult{Entries: []eventlog.Entry{}})
		return
	}
	res := s.eventLog.Query(parseLogFilterFromRequest(r))
	if res.Entries == nil {
		res.Entries = []eventlog.Entry{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMarkLogsRead(w http.ResponseWriter, r *http.Request) {
	if s.eventLog == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"last_read_seq": 0,
			"latest_seq":    0,
			"read_seqs":     []int64{},
		})
		return
	}
	var body struct {
		Seq    int64 `json:"seq"`
		Single bool  `json:"single"`
	}
	if r.Body != nil {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "请求参数格式无效: "+err.Error(), "")
			return
		}
	}
	var (
		lastRead int64
		latest   int64
		readSeqs []int64
	)
	if body.Single && body.Seq > 0 {
		lastRead, latest, readSeqs = s.eventLog.MarkEntryRead(body.Seq)
	} else {
		lastRead, latest, readSeqs = s.eventLog.MarkRead(body.Seq)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"last_read_seq": lastRead,
		"latest_seq":    latest,
		"read_seqs":     readSeqs,
	})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	if s.eventLog == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"deleted":       0,
			"remaining":     0,
			"latest_seq":    0,
			"last_read_seq": 0,
			"read_seqs":     []int64{},
		})
		return
	}
	deleted, remaining := s.eventLog.Clear(parseLogFilterFromRequest(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":       deleted,
		"remaining":     remaining,
		"latest_seq":    s.eventLog.LatestSeq(),
		"last_read_seq": s.eventLog.LastReadSeq(),
		"read_seqs":     s.eventLog.ReadSeqs(),
	})
}

func (s *Server) handleExportLogs(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format != "json" {
		format = "txt"
	}
	filter := parseLogFilterFromRequest(r)
	if filter.Limit <= 0 {
		filter.Limit = 500
	}

	var entries []eventlog.Entry
	if s.eventLog != nil {
		entries = s.eventLog.Query(filter).Entries
	}
	if entries == nil {
		entries = []eventlog.Entry{}
	}

	stamp := time.Now().Format("20060102-150405")
	filename := fmt.Sprintf("jasna-studio-logs-%s.%s", stamp, format)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")

	if format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"exported_at": time.Now(),
			"count":       len(entries),
			"entries":     entries,
		})
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(eventlog.FormatPlainText(entries)))
}

func (s *Server) recordEvent(
	level eventlog.Level,
	cat eventlog.Category,
	action, title, detail, sessionRef, targetID, targetTab string,
) {
	if s.eventLog == nil {
		return
	}
	entry := eventlog.Entry{
		Level:     level,
		Category:  cat,
		Action:    action,
		Title:     title,
		Detail:    detail,
		Session:   strings.TrimSpace(sessionRef),
		TargetID:  targetID,
		TargetTab: targetTab,
	}
	if entry.Session != "" {
		if nk, err := nodes.ParseNodeKey(entry.Session); err == nil {
			switch nk.Provider {
			case nodes.ProviderLocal:
				name := "本机节点"
				if s.store != nil {
					if custom := strings.TrimSpace(s.store.GetLocalNode().Name); custom != "" {
						name = custom
					}
				}
				entry.SessionName = name
				s.eventLog.Add(entry)
				return
			case nodes.ProviderSSH:
				name := nk.ID
				if s.store != nil {
					if cfg, ok := s.store.GetSSHNode(nk.ID); ok {
						if custom := strings.TrimSpace(cfg.Name); custom != "" {
							name = custom
						}
					}
				}
				entry.SessionName = name
				s.eventLog.Add(entry)
				return
			}
		}
		if ref, err := colab.ParseSessionRef(entry.Session, config.DefaultSystemAccountID); err == nil {
			entry.SessionName = ref.SessionName
			entry.AccountID = ref.AccountID
		} else {
			entry.SessionName = entry.Session
		}
	}
	if entry.AccountID != "" && s.store != nil {
		acc := s.store.ResolveAccount(entry.AccountID)
		entry.AccountName = acc.Name
		entry.AccountColor = acc.Color
	}
	s.eventLog.Add(entry)
}

func (s *Server) recordAccountEvent(
	level eventlog.Level,
	cat eventlog.Category,
	action, title, detail, accountID, targetID, targetTab string,
) {
	if s.eventLog == nil {
		return
	}
	entry := eventlog.Entry{
		Level:     level,
		Category:  cat,
		Action:    action,
		Title:     title,
		Detail:    detail,
		AccountID: strings.TrimSpace(accountID),
		TargetID:  targetID,
		TargetTab: targetTab,
	}
	if entry.AccountID != "" && s.store != nil {
		acc := s.store.ResolveAccount(entry.AccountID)
		entry.AccountID = acc.ID
		entry.AccountName = acc.Name
		entry.AccountColor = acc.Color
	}
	s.eventLog.Add(entry)
}

func extractErrDetail(err error) string {
	if err == nil {
		return ""
	}
	var cliErr *colab.CLIError
	if errors.As(err, &cliErr) {
		msg := strings.TrimSpace(cliErr.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(cliErr.Stdout)
		}
		if msg == "" {
			msg = strings.TrimSpace(cliErr.Error())
		}
		if cliErr.Hint != "" && !strings.Contains(msg, cliErr.Hint) {
			if msg != "" {
				return msg + " (" + cliErr.Hint + ")"
			}
			return cliErr.Hint
		}
		return msg
	}
	return strings.TrimSpace(err.Error())
}

func redactProxyURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "系统环境代理"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.User != nil {
		u.User = nil
	}
	return u.String()
}
