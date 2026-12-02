package server

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"
)

func (s *Server) resolveSessionActivity(sessionKey string) (bool, string) {
	if s == nil || strings.TrimSpace(sessionKey) == "" {
		return false, ""
	}

	var labels []string
	seen := make(map[string]struct{}, 6)
	addLabel := func(raw string) {
		for _, part := range strings.Split(raw, " + ") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			labels = append(labels, p)
		}
	}

	if s.jobs != nil {
		if busy, label := s.jobs.ActiveSessionActivity(sessionKey); busy {
			addLabel(label)
		}
	}
	if s.jasna != nil {
		if busy, label := s.jasna.SessionActivity(sessionKey); busy {
			addLabel(label)
		}
	}
	if len(labels) == 0 && s.telemetry != nil {
		if util, ok := s.telemetry.CachedBusyGPU(sessionKey, 90*time.Second); ok {
			addLabel(fmt.Sprintf("GPU %.0f%%", util))
		}
	}

	if len(labels) == 0 {
		return false, ""
	}
	return true, strings.Join(labels, " + ")
}

func (s *Server) preStopCheckSessionBusy(ctx context.Context, sessionKey string) (bool, string) {
	if busy, label := s.resolveSessionActivity(sessionKey); busy {
		return true, label
	}
	if s.jasna != nil && !s.jasna.HasFreshActivityCache(sessionKey, 8*time.Second) {
		baseCtx := ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		probeCtx, cancel := context.WithTimeout(baseCtx, 6*time.Second)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = s.jasna.GetOverviewWithOptions(probeCtx, sessionKey, true)
		}()
		go func() {
			defer wg.Done()
			_, _ = s.jasna.ListDownloadBatchesWithOptions(probeCtx, sessionKey, true)
		}()
		wg.Wait()
		cancel()

		if busy, label := s.resolveSessionActivity(sessionKey); busy {
			return true, label
		}
	}
	return false, ""
}

func (s *Server) syncJobActivityChange() bool {
	if s.jobs == nil {
		return false
	}
	next := s.jobs.ActiveSessionActivities()
	s.jobActivityMu.Lock()
	if s.lastJobActivity == nil {
		s.lastJobActivity = make(map[string]string)
	}
	changed := !maps.Equal(s.lastJobActivity, next)
	if changed {
		s.lastJobActivity = next
	}
	s.jobActivityMu.Unlock()
	return changed
}
