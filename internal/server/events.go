package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/jobs"
)

type globalEvent struct {
	Event string
	Data  any
}

type globalEventHub struct {
	mu   sync.Mutex
	subs map[chan globalEvent]struct{}
}

func newGlobalEventHub() *globalEventHub {
	return &globalEventHub{
		subs: make(map[chan globalEvent]struct{}),
	}
}

func (h *globalEventHub) subscribe() (<-chan globalEvent, func()) {
	ch := make(chan globalEvent, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			h.mu.Unlock()
		})
	}
	return ch, unsub
}

func (h *globalEventHub) publish(event string, data any) {
	if h == nil {
		return
	}
	h.mu.Lock()
	targets := make([]chan globalEvent, 0, len(h.subs))
	for ch := range h.subs {
		targets = append(targets, ch)
	}
	h.mu.Unlock()

	evt := globalEvent{Event: event, Data: data}
	for _, ch := range targets {
		select {
		case ch <- evt:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- evt:
			default:
			}
		}
	}
}

func (s *Server) bindEventHooks() {
	if s.colabSvc != nil {
		s.colabSvc.SetChangeHooks(
			func(list []colab.SessionInfo) {
				s.eventsHub.publish("sessions", map[string]any{"sessions": list})
				if s.notifier != nil {
					for _, alert := range s.notifier.CheckSessionRuntimes(list) {
						s.eventsHub.publish("runtime_alert", alert)
					}
				}
				if s.store != nil {
					s.broadcastAccountsChanged()
				}
			},
			func(u colab.UsageInfo) {
				s.eventsHub.publish("usage", u)
				if s.store != nil {
					s.broadcastAccountsChanged()
				}
			},
		)
		s.colabSvc.SetAccountUsageHook(func(accountID string, u colab.UsageInfo) {
			if s.notifier != nil {
				s.notifier.CheckLowBalanceForAccount(accountID, u)
			}
		})
	}
	if s.jobs != nil {
		s.jobs.SetListChangeHook(func(list []jobs.Job) {
			s.eventsHub.publish("jobs", map[string]any{"jobs": list})
		})
	}
}

func initSSEWriter(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前响应不支持流式推送", "")
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	return flusher, true
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, payload any) bool {
	b, err := json.Marshal(payload)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func writeSSEPing(w http.ResponseWriter, flusher http.Flusher) bool {
	if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (s *Server) handleGlobalEventsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := initSSEWriter(w)
	if !ok {
		return
	}

	ch, unsub := s.eventsHub.subscribe()
	defer unsub()

	// Immediately push available cached snapshots (zero blocking).
	if s.colabSvc != nil {
		if list, has := s.colabSvc.CachedSessions(); has {
			if !writeSSEEvent(w, flusher, "sessions", map[string]any{"sessions": list}) {
				return
			}
		} else {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, _ = s.colabSvc.ListSessionsWithOptions(ctx, false)
			}()
		}
		if usage, has := s.colabSvc.CachedUsage(); has {
			if !writeSSEEvent(w, flusher, "usage", usage) {
				return
			}
		} else {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, _ = s.colabSvc.GetUsageWithOptions(ctx, false)
			}()
		}
	}
	if s.jobs != nil {
		if !writeSSEEvent(w, flusher, "jobs", map[string]any{"jobs": s.jobs.List()}) {
			return
		}
	}
	if s.store != nil {
		if !writeSSEEvent(w, flusher, "accounts", s.buildAccountsPayload()) {
			return
		}
	}

	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt := <-ch:
			if !writeSSEEvent(w, flusher, evt.Event, evt.Data) {
				return
			}
		case <-pingTicker.C:
			if !writeSSEPing(w, flusher) {
				return
			}
		}
	}
}
