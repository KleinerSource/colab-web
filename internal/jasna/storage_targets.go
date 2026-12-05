package jasna

import (
	"context"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/nodes"
)

const storageTargetProbeSentinel = "__STORAGE_TARGET__"

type pathQuotaCacheEntry struct {
	data      *StorageTargetCapacity
	fetchedAt time.Time
}

type storageTargetSpec struct {
	kind     string
	label    string
	target   string
	isActive bool
}

func cloneStorageTarget(st *StorageTargetCapacity) *StorageTargetCapacity {
	if st == nil {
		return nil
	}
	cp := *st
	return &cp
}

func storageTargetEqual(a, b *StorageTargetCapacity) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind &&
		a.Label == b.Label &&
		a.Target == b.Target &&
		a.MountPoint == b.MountPoint &&
		a.TotalBytes == b.TotalBytes &&
		a.UsedBytes == b.UsedBytes &&
		a.FreeBytes == b.FreeBytes &&
		a.HasQuota == b.HasQuota &&
		a.IsActive == b.IsActive
}

func isColabTargetSession(session string, ov *DeviceOverview) bool {
	if nk, err := nodes.ParseNodeKey(strings.TrimSpace(session)); err == nil {
		if nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH {
			return false
		}
		if nk.Provider == nodes.ProviderColab {
			return true
		}
	}
	if ov != nil && !ov.Env.IsColab {
		// On legacy/direct Colab session keys IsColab may still be false before probe;
		// only treat as non-Colab if provider key explicitly indicates ssh/local above.
		return true
	}
	return true
}

func (m *Manager) configuredStorageTargetSpecsWithOverview(session string, ov *DeviceOverview) ([]storageTargetSpec, bool) {
	if m == nil {
		return nil, false
	}
	cfg := m.sessionJasnaConfig(session)
	isColab := isColabTargetSession(session, ov)
	mode := strings.ToLower(strings.TrimSpace(cfg.UploadMode))
	rcloneOK := m.isRcloneConfiguredWithOverview(session, cfg.RcloneConfig, ov)

	var specs []storageTargetSpec
	if isColab {
		driveMounted := ov != nil && ov.Env.DriveMounted
		if mode == "drive_mount" || driveMounted {
			target := strings.TrimSpace(cfg.DriveMountDir)
			if target == "" {
				target = "/content/drive/MyDrive"
			}
			specs = append(specs, storageTargetSpec{
				kind:     "drive_mount",
				label:    "GD 直连",
				target:   target,
				isActive: mode == "drive_mount",
			})
		}
	}

	if rcloneOK {
		specs = append(specs, storageTargetSpec{
			kind:     "rclone",
			label:    "rclone",
			target:   strings.TrimSpace(cfg.DriveDest),
			isActive: mode == "rclone",
		})
	}

	if mode == "local_dir" {
		localTarget := strings.TrimSpace(cfg.LocalCopyDir)
		if localTarget == "" {
			localTarget = strings.TrimSpace(cfg.OutputDir)
		}
		if localTarget != "" {
			specs = append(specs, storageTargetSpec{
				kind:     "local_dir",
				label:    "本地归档",
				target:   localTarget,
				isActive: true,
			})
		}
	}

	if len(specs) > 1 {
		ordered := make([]storageTargetSpec, 0, len(specs))
		for _, sp := range specs {
			if sp.isActive {
				ordered = append(ordered, sp)
			}
		}
		for _, sp := range specs {
			if !sp.isActive {
				ordered = append(ordered, sp)
			}
		}
		specs = ordered
	}

	driveMounted := ov != nil && ov.Env.DriveMounted
	return specs, driveMounted || mode == "drive_mount"
}

func (m *Manager) isRcloneConfiguredWithOverview(session, rcloneConfig string, ov *DeviceOverview) bool {
	if ov != nil && !ov.Env.RcloneInstalled {
		return false
	}
	if strings.TrimSpace(rcloneConfig) != "" {
		return true
	}
	return ov != nil && ov.Env.RcloneConfigured
}

func isPathPrefixClean(base, target string) bool {
	b := path.Clean(strings.TrimSpace(base))
	t := path.Clean(strings.TrimSpace(target))
	if b == "." || b == "" || t == "." || t == "" {
		return false
	}
	if b == "/" {
		return strings.HasPrefix(t, "/")
	}
	return t == b || strings.HasPrefix(t, b+"/")
}

func matchDiskForTargetPath(target string, diskSets ...[]DiskMountInfo) (DiskMountInfo, bool) {
	cleaned := path.Clean(strings.TrimSpace(target))
	if !strings.HasPrefix(cleaned, "/") {
		return DiskMountInfo{}, false
	}
	var best DiskMountInfo
	bestLen := -1
	for _, set := range diskSets {
		for _, d := range set {
			if d.TotalGB <= 0 || strings.TrimSpace(d.MountPoint) == "" {
				continue
			}
			mp := path.Clean(strings.TrimSpace(d.MountPoint))
			if isPathPrefixClean(mp, cleaned) && len(mp) > bestLen {
				best = d
				best.MountPoint = mp
				bestLen = len(mp)
			}
		}
	}
	return best, bestLen >= 0
}

func gbToBytes(gb float64) int64 {
	if gb <= 0 || math.IsNaN(gb) || math.IsInf(gb, 0) {
		return 0
	}
	return int64(math.Round(gb * 1024 * 1024 * 1024))
}

func (m *Manager) cachedStorageTargetsLocked(session string, ov *DeviceOverview, extraDisks ...[]DiskMountInfo) []StorageTargetCapacity {
	if m == nil {
		return nil
	}
	specs, _ := m.configuredStorageTargetSpecsWithOverview(session, ov)
	if len(specs) == 0 {
		return nil
	}
	canon := rcloneQuotaCacheSessionKey(session)
	var diskSets [][]DiskMountInfo
	if ov != nil && len(ov.Env.Disks) > 0 {
		diskSets = append(diskSets, ov.Env.Disks)
	}
	for _, set := range extraDisks {
		if len(set) > 0 {
			diskSets = append(diskSets, set)
		}
	}

	out := make([]StorageTargetCapacity, 0, len(specs))
	for _, sp := range specs {
		switch sp.kind {
		case "rclone":
			if !m.isRcloneConfiguredWithOverview(session, m.sessionJasnaConfig(session).RcloneConfig, ov) {
				continue
			}
			q := m.cachedRcloneQuotaLocked(session)
			if q == nil || !q.HasQuota {
				continue
			}
			targetName := strings.TrimSpace(q.Remote)
			if targetName == "" {
				targetName = sp.target
			}
			out = append(out, StorageTargetCapacity{
				Kind:       "rclone",
				Label:      sp.label,
				Target:     targetName,
				TotalBytes: q.TotalBytes,
				UsedBytes:  q.UsedBytes,
				FreeBytes:  q.FreeBytes,
				HasQuota:   true,
				IsActive:   sp.isActive,
				UpdatedAt:  q.UpdatedAt,
			})

		case "drive_mount", "local_dir":
			cacheKey := canon + "|" + sp.kind + "|" + sp.target
			if ce, ok := m.pathQuotaCache[cacheKey]; ok && ce.data != nil && ce.data.HasQuota && time.Since(ce.fetchedAt) < rcloneQuotaStaleDisplayTTL {
				cp := *ce.data
				cp.Label = sp.label
				cp.IsActive = sp.isActive
				out = append(out, cp)
				continue
			}
			if sp.kind == "local_dir" {
				if d, matched := matchDiskForTargetPath(sp.target, diskSets...); matched {
					totalB := gbToBytes(d.TotalGB)
					usedB := gbToBytes(d.UsedGB)
					freeB := gbToBytes(d.FreeGB)
					if freeB == 0 && totalB > usedB {
						freeB = totalB - usedB
					}
					if totalB > 0 {
						out = append(out, StorageTargetCapacity{
							Kind:       "local_dir",
							Label:      sp.label,
							Target:     sp.target,
							MountPoint: d.MountPoint,
							TotalBytes: totalB,
							UsedBytes:  usedB,
							FreeBytes:  freeB,
							HasQuota:   true,
							IsActive:   sp.isActive,
						})
					}
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// CachedStorageTargets returns cached capacity metrics for every configured storage target on session.
func (m *Manager) CachedStorageTargets(session string, extraDisks ...[]DiskMountInfo) []StorageTargetCapacity {
	if m == nil {
		return nil
	}
	ov := m.cachedOverviewClone(session)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cachedStorageTargetsLocked(session, ov, extraDisks...)
}

// WarmStorageTargetsAsync schedules background capacity probes for all configured storage targets on session.
func (m *Manager) WarmStorageTargetsAsync(session string) {
	m.WarmStorageTargetsAsyncWithForce(session, false)
}

// WarmStorageTargetsAsyncWithForce schedules background capacity probes for all configured storage targets (bypassing fresh TTL when force is true).
func (m *Manager) WarmStorageTargetsAsyncWithForce(session string, force bool) {
	if m == nil {
		return
	}
	if m.requireOnlineSession(session) != nil {
		return
	}
	m.WarmRcloneQuotaAsyncWithForce(session, force)

	ov := m.cachedOverviewClone(session)
	specs, driveEligible := m.configuredStorageTargetSpecsWithOverview(session, ov)
	if len(specs) == 0 {
		return
	}
	canon := rcloneQuotaCacheSessionKey(session)
	if canon == "" {
		return
	}

	var toProbe []storageTargetSpec
	var inflightKeys []string

	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	if m.pathQuotaCache == nil {
		m.pathQuotaCache = make(map[string]pathQuotaCacheEntry)
	}
	if m.pathQuotaInflight == nil {
		m.pathQuotaInflight = make(map[string]bool)
	}
	if m.pathQuotaRetryAfter == nil {
		m.pathQuotaRetryAfter = make(map[string]time.Time)
	}

	now := time.Now()
	for _, sp := range specs {
		if sp.kind != "drive_mount" && sp.kind != "local_dir" {
			continue
		}
		if sp.kind == "drive_mount" && !force && !driveEligible {
			continue
		}
		ck := canon + "|" + sp.kind + "|" + sp.target
		if m.pathQuotaInflight[ck] {
			continue
		}
		if !force {
			if ce, ok := m.pathQuotaCache[ck]; ok && ce.data != nil && now.Sub(ce.fetchedAt) < rcloneQuotaFreshTTL {
				continue
			}
			if retryAt, ok := m.pathQuotaRetryAfter[ck]; ok && now.Before(retryAt) {
				continue
			}
		}
		m.pathQuotaInflight[ck] = true
		toProbe = append(toProbe, sp)
		inflightKeys = append(inflightKeys, ck)
	}
	m.mu.Unlock()

	if len(toProbe) == 0 {
		return
	}

	script := buildStorageTargetProbeScript(toProbe)
	if script == "" {
		m.mu.Lock()
		for _, ck := range inflightKeys {
			delete(m.pathQuotaInflight, ck)
		}
		m.mu.Unlock()
		return
	}

	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		defer func() {
			m.mu.Lock()
			for _, ck := range inflightKeys {
				delete(m.pathQuotaInflight, ck)
			}
			m.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(m.bgCtx, 15*time.Second)
		defer cancel()
		stdout, _, err := m.execRemoteShell(ctx, session, script, nil)
		parsed := map[string]StorageTargetCapacity{}
		if err == nil || strings.Contains(stdout, storageTargetProbeSentinel) {
			parsed = parseStorageTargetProbeOutput(stdout)
		}

		updated := false
		failUntil := time.Now().Add(rcloneQuotaErrorBackoff)
		nowStamp := time.Now().UTC().Format(time.RFC3339)

		m.mu.Lock()
		for _, sp := range toProbe {
			ck := canon + "|" + sp.kind + "|" + sp.target
			lookupKey := sp.kind + "|" + sp.target
			if got, ok := parsed[lookupKey]; ok && got.HasQuota {
				got.Label = sp.label
				got.IsActive = sp.isActive
				got.UpdatedAt = nowStamp
				prev := m.pathQuotaCache[ck].data
				m.pathQuotaCache[ck] = pathQuotaCacheEntry{
					data:      cloneStorageTarget(&got),
					fetchedAt: time.Now(),
				}
				delete(m.pathQuotaRetryAfter, ck)
				if !storageTargetEqual(prev, &got) {
					updated = true
				}
			} else {
				m.pathQuotaRetryAfter[ck] = failUntil
			}
		}
		m.mu.Unlock()

		if updated {
			m.notifyRcloneQuotaUpdated(session)
		}
	}()
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func buildStorageTargetProbeScript(specs []storageTargetSpec) string {
	var calls []string
	for _, sp := range specs {
		if (sp.kind == "drive_mount" || sp.kind == "local_dir") && strings.TrimSpace(sp.target) != "" {
			calls = append(calls, fmt.Sprintf("_probe_path %s %s", shellSingleQuote(sp.kind), shellSingleQuote(sp.target)))
		}
	}
	if len(calls) == 0 {
		return ""
	}
	return `_probe_path() {
  _k="$1"
  _raw="$2"
  _p="$_raw"
  case "$_p" in
    "~") _p="$HOME" ;;
    "~/"*) _p="$HOME/${_p#~/}" ;;
  esac
  if [ "$_k" = "drive_mount" ]; then
    if [ ! -d "/content/drive/MyDrive" ]; then
      return 0
    fi
    _mounted=0
    if command -v mountpoint >/dev/null 2>&1 && mountpoint -q /content/drive 2>/dev/null; then
      _mounted=1
    else
      _d1=$(stat -c %d /content/drive/MyDrive 2>/dev/null || echo "")
      _d2=$(stat -c %d /content 2>/dev/null || echo "")
      if [ -n "$_d1" ] && [ -n "$_d2" ] && [ "$_d1" != "$_d2" ]; then
        _mounted=1
      fi
    fi
    if [ "$_mounted" -ne 1 ]; then
      return 0
    fi
  fi
  _cur="$_p"
  while [ -n "$_cur" ] && [ "$_cur" != "/" ] && [ ! -e "$_cur" ]; do
    _cur=$(dirname "$_cur")
  done
  [ -z "$_cur" ] && _cur="/"
  if [ ! -e "$_cur" ]; then
    return 0
  fi
  if _ln=$(df -PB1 "$_cur" 2>/dev/null | tail -n 1); then
    printf '` + storageTargetProbeSentinel + `\t%s\t%s\tB1\t%s\n' "$_k" "$_raw" "$_ln"
  elif _ln=$(df -Pk "$_cur" 2>/dev/null | tail -n 1); then
    printf '` + storageTargetProbeSentinel + `\t%s\t%s\tK1\t%s\n' "$_k" "$_raw" "$_ln"
  fi
}
` + strings.Join(calls, "\n") + "\n"
}

func parseDFTailLine(dfLine string, scale int64) (totalB, usedB, freeB int64, mountPoint string, ok bool) {
	trimmed := strings.TrimSpace(dfLine)
	if trimmed == "" {
		return 0, 0, 0, "", false
	}
	type tokenSpan struct {
		start int
		end   int
		text  string
	}
	var spans []tokenSpan
	i := 0
	for i < len(trimmed) && len(spans) < 5 {
		for i < len(trimmed) && (trimmed[i] == ' ' || trimmed[i] == '\t') {
			i++
		}
		if i >= len(trimmed) {
			break
		}
		st := i
		for i < len(trimmed) && trimmed[i] != ' ' && trimmed[i] != '\t' {
			i++
		}
		spans = append(spans, tokenSpan{start: st, end: i, text: trimmed[st:i]})
	}
	if len(spans) < 5 {
		return 0, 0, 0, "", false
	}
	for i < len(trimmed) && (trimmed[i] == ' ' || trimmed[i] == '\t') {
		i++
	}
	mp := strings.TrimSpace(trimmed[i:])
	if mp == "" {
		return 0, 0, 0, "", false
	}
	totalVal, err1 := strconv.ParseInt(spans[1].text, 10, 64)
	usedVal, err2 := strconv.ParseInt(spans[2].text, 10, 64)
	freeVal, err3 := strconv.ParseInt(spans[3].text, 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || totalVal <= 0 {
		return 0, 0, 0, "", false
	}
	return totalVal * scale, usedVal * scale, freeVal * scale, path.Clean(mp), true
}

func parseStorageTargetProbeOutput(stdout string) map[string]StorageTargetCapacity {
	out := make(map[string]StorageTargetCapacity)
	for _, rawLine := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(rawLine, storageTargetProbeSentinel+"\t") {
			continue
		}
		parts := strings.SplitN(rawLine, "\t", 5)
		if len(parts) < 5 {
			continue
		}
		kind := strings.TrimSpace(parts[1])
		target := strings.TrimSpace(parts[2])
		unit := strings.TrimSpace(parts[3])
		dfLine := parts[4]
		if (kind != "drive_mount" && kind != "local_dir") || target == "" {
			continue
		}
		var scale int64 = 1
		if unit == "K1" {
			scale = 1024
		} else if unit != "B1" {
			continue
		}
		totalB, usedB, freeB, mp, ok := parseDFTailLine(dfLine, scale)
		if !ok || totalB <= 0 {
			continue
		}
		if kind == "drive_mount" {
			// Guard against Colab /content overlay mistakenly matching before Drive is mounted.
			if mp == "/" || mp == "/content" || !strings.HasPrefix(mp, "/content/drive") {
				continue
			}
		}
		label := "本地归档"
		if kind == "drive_mount" {
			label = "GD 直连"
		}
		out[kind+"|"+target] = StorageTargetCapacity{
			Kind:       kind,
			Label:      label,
			Target:     target,
			MountPoint: mp,
			TotalBytes: totalB,
			UsedBytes:  usedB,
			FreeBytes:  freeB,
			HasQuota:   true,
		}
	}
	return out
}
