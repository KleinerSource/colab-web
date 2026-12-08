package server

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
)

const (
	autoReleaseBusyCooldown  = 45 * time.Second
	autoReleaseErrorCooldown = 2 * time.Minute
	autoReleaseStopTimeout   = 30 * time.Second
)

type autoReleaseCandidate struct {
	TargetKey        string
	AccountID        string
	SubscriptionTier string
	DeviceType       string
	RemainingHours   float64
	ThresholdMinutes int
}

func selectIdleColabSessionsForAutoRelease(sessions []colab.SessionInfo, cfg config.AppConfig, now time.Time, gpuNamesByKey map[string][]string) []autoReleaseCandidate {
	if !cfg.HasAnyColabAutoReleaseIdleEnabled() {
		return nil
	}
	var out []autoReleaseCandidate
	seen := make(map[string]struct{}, len(sessions))

	for _, sess := range sessions {
		if sess.IsOrphan {
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(sess.Provider))
		if provider != "" && provider != "colab" {
			continue
		}
		statusUpper := strings.ToUpper(strings.TrimSpace(sess.Status))
		if statusUpper == "OFFLINE" || statusUpper == "ERROR" || statusUpper == "STOPPED" || statusUpper == "BUSY" {
			continue
		}
		if strings.TrimSpace(sess.Running) != "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(sess.ColabKernelStatus), colab.ColabKernelStatusBusy) {
			continue
		}
		if sess.CreatedAt == nil || sess.CreatedAt.IsZero() {
			continue
		}
		maxHours := sess.MaxRuntimeHours
		if maxHours <= 0 {
			maxHours = colab.MaxRuntimeHoursForTierWithLimits(
				sess.AccountSubscriptionTier,
				cfg.ColabRuntimeHoursPro,
				cfg.ColabRuntimeHoursProPlus,
			)
		}
		if maxHours <= 0 {
			continue
		}

		targetKey := strings.TrimSpace(sess.Key)
		if targetKey == "" {
			targetKey = colab.FormatSessionRef(sess.AccountID, sess.Name)
		}
		if targetKey == "" {
			continue
		}
		if _, dup := seen[targetKey]; dup {
			continue
		}

		var gpuNames []string
		if len(gpuNamesByKey) > 0 {
			gpuNames = gpuNamesByKey[targetKey]
		}
		accountID := strings.TrimSpace(sess.AccountID)
		if accountID == "" {
			if ref, parseErr := colab.ParseSessionRef(targetKey, config.DefaultSystemAccountID); parseErr == nil && strings.TrimSpace(ref.AccountID) != "" {
				accountID = strings.TrimSpace(ref.AccountID)
			} else {
				accountID = config.DefaultSystemAccountID
			}
		}
		deviceType := config.ResolveColabDeviceType(sess.Accelerator, sess.Hardware, sess.Variant, gpuNames...)
		thresholdMins, enabled := cfg.ColabAutoReleaseThresholdMinutesForTierDevice(sess.AccountSubscriptionTier, deviceType)
		if !enabled {
			continue
		}

		remHours := maxHours - now.Sub(*sess.CreatedAt).Hours()
		if remHours*60.0 >= float64(thresholdMins) {
			continue
		}

		seen[targetKey] = struct{}{}
		out = append(out, autoReleaseCandidate{
			TargetKey:        targetKey,
			AccountID:        accountID,
			SubscriptionTier: sess.AccountSubscriptionTier,
			DeviceType:       deviceType,
			RemainingHours:   remHours,
			ThresholdMinutes: thresholdMins,
		})
	}
	return out
}

func formatAutoReleaseHours(hours float64) string {
	if hours <= 0 {
		return "0 分钟"
	}
	mins := int(math.Round(hours * 60))
	if mins < 60 {
		if mins < 1 {
			mins = 1
		}
		return fmt.Sprintf("%d 分钟", mins)
	}
	h := mins / 60
	m := mins % 60
	if m == 0 {
		return fmt.Sprintf("%d 小时", h)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", h, m)
}

func (s *Server) maybeAutoReleaseIdleColabSessions(sessions []colab.SessionInfo) {
	if s == nil || s.store == nil || s.colabSvc == nil {
		return
	}
	cfg := s.store.Get()
	if !cfg.HasAnyColabAutoReleaseIdleEnabled() {
		return
	}
	var gpuNamesByKey map[string][]string
	if s.telemetry != nil {
		gpuNamesByKey = make(map[string][]string, len(sessions))
		for _, sess := range sessions {
			targetKey := strings.TrimSpace(sess.Key)
			if targetKey == "" {
				targetKey = colab.FormatSessionRef(sess.AccountID, sess.Name)
			}
			if targetKey == "" {
				continue
			}
			if names := s.telemetry.CachedGPUNames(targetKey); len(names) > 0 {
				gpuNamesByKey[targetKey] = names
			}
		}
	}
	now := time.Now()
	candidates := selectIdleColabSessionsForAutoRelease(sessions, cfg, now, gpuNamesByKey)
	if len(candidates) == 0 {
		return
	}

	var toProcess []autoReleaseCandidate
	for _, cand := range candidates {
		if busy, _ := s.resolveSessionActivity(cand.TargetKey); busy {
			continue
		}
		if s.jasna != nil && s.jasna.HasPendingOrActivePoolWork(cand.TargetKey) {
			continue
		}
		toProcess = append(toProcess, cand)
	}
	if len(toProcess) == 0 {
		return
	}

	s.autoReleaseMu.Lock()
	if s.autoReleasing == nil {
		s.autoReleasing = make(map[string]struct{})
	}
	if s.autoReleaseCooldown == nil {
		s.autoReleaseCooldown = make(map[string]time.Time)
	}
	for k, until := range s.autoReleaseCooldown {
		if now.After(until) {
			delete(s.autoReleaseCooldown, k)
		}
	}
	var launch []autoReleaseCandidate
	for _, cand := range toProcess {
		if _, active := s.autoReleasing[cand.TargetKey]; active {
			continue
		}
		if until, cooling := s.autoReleaseCooldown[cand.TargetKey]; cooling && now.Before(until) {
			continue
		}
		s.autoReleasing[cand.TargetKey] = struct{}{}
		launch = append(launch, cand)
	}
	s.autoReleaseMu.Unlock()

	for _, cand := range launch {
		go s.runAutoReleaseCandidate(cand)
	}
}

func (s *Server) finishAutoReleaseCandidate(targetKey string, cooldown time.Duration) {
	s.autoReleaseMu.Lock()
	delete(s.autoReleasing, targetKey)
	if cooldown > 0 {
		if s.autoReleaseCooldown == nil {
			s.autoReleaseCooldown = make(map[string]time.Time)
		}
		s.autoReleaseCooldown[targetKey] = time.Now().Add(cooldown)
	}
	s.autoReleaseMu.Unlock()
}

func (s *Server) runAutoReleaseCandidate(cand autoReleaseCandidate) {
	var nextCooldown time.Duration
	defer func() {
		s.finishAutoReleaseCandidate(cand.TargetKey, nextCooldown)
	}()

	latestCfg := s.store.Get()
	latestThresholdMins, enabled := latestCfg.ColabAutoReleaseThresholdMinutesForTierDevice(cand.SubscriptionTier, cand.DeviceType)
	if !enabled || cand.RemainingHours*60.0 >= float64(latestThresholdMins) {
		return
	}
	cand.ThresholdMinutes = latestThresholdMins
	if s.jasna != nil && s.jasna.HasPendingOrActivePoolWork(cand.TargetKey) {
		nextCooldown = autoReleaseBusyCooldown
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), autoReleaseStopTimeout)
	defer cancel()

	if busy, _ := s.preStopCheckSessionBusy(ctx, cand.TargetKey); busy {
		nextCooldown = autoReleaseBusyCooldown
		return
	}
	if s.jasna != nil && s.jasna.HasPendingOrActivePoolWork(cand.TargetKey) {
		nextCooldown = autoReleaseBusyCooldown
		return
	}
	if s.jasna != nil {
		syncCtx, syncCancel := context.WithTimeout(ctx, 6*time.Second)
		s.jasna.SyncTerminalTaskLogsForNode(syncCtx, cand.TargetKey)
		syncCancel()
	}

	msg, err := s.colabSvc.StopSession(ctx, cand.TargetKey)
	if err != nil {
		nextCooldown = autoReleaseErrorCooldown
		s.recordAccountEvent(
			eventlog.LevelWarning,
			eventlog.CategoryDevice,
			"device.auto_release_failed",
			"空闲设备自动释放失败",
			fmt.Sprintf("%s (%s) 剩余 %s · %v", cand.TargetKey, cand.DeviceType, formatAutoReleaseHours(cand.RemainingHours), err),
			cand.AccountID,
			cand.TargetKey,
			"devices",
		)
		return
	}

	nextCooldown = autoReleaseBusyCooldown
	detail := fmt.Sprintf("机型 %s · 剩余 %s < 阈值 %s（设备空闲，已自动释放）",
		cand.DeviceType,
		formatAutoReleaseHours(cand.RemainingHours),
		config.FormatColabDurationMinutesCN(cand.ThresholdMinutes),
	)
	if strings.TrimSpace(msg) != "" {
		detail += " · " + strings.TrimSpace(msg)
	}
	s.recordAccountEvent(
		eventlog.LevelInfo,
		eventlog.CategoryDevice,
		"device.auto_released",
		"已自动释放临近回收闲置设备",
		detail,
		cand.AccountID,
		cand.TargetKey,
		"devices",
	)
	if ref, parseErr := colab.ParseSessionRef(cand.TargetKey, config.DefaultSystemAccountID); parseErr == nil {
		_ = s.store.DeleteColabSessionJasnaOverride(ref.StorageKey())
	}
	if s.telemetry != nil {
		s.telemetry.Invalidate(cand.TargetKey)
	}
	if s.jasna != nil {
		s.jasna.InvalidateSession(cand.TargetKey)
	}
	if s.notifier != nil {
		s.notifier.NotifyDeviceStopped([]string{cand.TargetKey}, true)
	}
	go func() {
		refreshCtx, refreshCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer refreshCancel()
		_, _ = s.colabSvc.ListSessionsWithOptions(refreshCtx, true)
	}()
}
