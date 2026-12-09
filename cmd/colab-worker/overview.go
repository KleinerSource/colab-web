package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type GPUStatus struct {
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	DriverVersion string  `json:"driver_version,omitempty"`
	UtilPercent   float64 `json:"util_percent"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemTotalMB    float64 `json:"mem_total_mb"`
	TempC         float64 `json:"temp_c"`
	PowerW        float64 `json:"power_w"`
}

type EnvStatus struct {
	WorkerReady                bool     `json:"worker_ready"`
	WorkerVersion              string   `json:"worker_version,omitempty"`
	ActiveSlots                int      `json:"active_slots,omitempty"`
	WorkerUpgradePending       bool     `json:"worker_upgrade_pending,omitempty"`
	WorkerUpgradeBlockedReason string   `json:"worker_upgrade_blocked_reason,omitempty"`
	OSID                       string   `json:"os_id,omitempty"`
	OSPrettyName               string   `json:"os_pretty_name,omitempty"`
	Arch                       string   `json:"arch,omitempty"`
	Username                   string   `json:"username,omitempty"`
	IsRoot                     bool     `json:"is_root,omitempty"`
	IsColab                    bool     `json:"is_colab,omitempty"`
	WorkDir                    string   `json:"work_dir,omitempty"`
	JasnaRoot                  string   `json:"jasna_root,omitempty"`
	DriverMajor                int      `json:"driver_major,omitempty"`
	DriverOK                   bool     `json:"driver_ok,omitempty"`
	LibCUDAOK                  bool     `json:"libcuda_ok,omitempty"`
	JasnaInstalled             bool     `json:"jasna_installed"`
	JasnaVersion               string   `json:"jasna_version,omitempty"`
	Activated                  bool     `json:"activated"`
	ActivatedKeyIDs            []string `json:"activated_key_ids,omitempty"`
	LegacyActivated            bool     `json:"legacy_activated,omitempty"`
	RcloneInstalled            bool     `json:"rclone_installed"`
	RcloneConfigured           bool     `json:"rclone_configured"`
	RcloneRemotes              []string `json:"rclone_remotes,omitempty"`
	DriveMounted               bool     `json:"drive_mounted"`
	InstallLocked              bool     `json:"install_locked"`
	ProcessLocked              bool     `json:"process_locked"`
	CPUCores                   int      `json:"cpu_cores,omitempty"`
	CPUUsagePercent            float64  `json:"cpu_usage_percent,omitempty"`
	RAMUsedGB                  float64  `json:"ram_used_gb,omitempty"`
	RAMTotalGB                 float64  `json:"ram_total_gb,omitempty"`
	DiskUsedGB                 float64         `json:"disk_used_gb,omitempty"`
	DiskTotalGB                float64         `json:"disk_total_gb,omitempty"`
	DiskFreeGB                 float64         `json:"disk_free_gb"`
	Disks                      []DiskMountInfo `json:"disks,omitempty"`
	TmuxReady                  bool            `json:"tmux_ready"`
}

func parseMeminfoGB(raw string) (usedGB, totalGB float64) {
	var memTotalKB, memAvailKB, memFreeKB float64
	hasAvail := false
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		k, v, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(k) {
		case "MemTotal":
			memTotalKB = kb
		case "MemAvailable":
			memAvailKB = kb
			hasAvail = true
		case "MemFree":
			memFreeKB = kb
		}
	}
	if memTotalKB <= 0 {
		return 0, 0
	}
	availKB := memFreeKB
	if hasAvail {
		availKB = memAvailKB
	}
	usedKB := memTotalKB - availKB
	if usedKB < 0 {
		usedKB = 0
	}
	totalGB = math.Round((memTotalKB/(1024*1024))*10) / 10
	usedGB = math.Round((usedKB/(1024*1024))*10) / 10
	return usedGB, totalGB
}

func parseProcStatCPU(raw string) (total, idle uint64, ok bool) {
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(ln, "cpu ") {
			continue
		}
		fields := strings.Fields(ln)
		if len(fields) < 5 {
			return 0, 0, false
		}
		for i := 1; i < len(fields); i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				continue
			}
			total += v
			if i == 4 || i == 5 { // idle + iowait
				idle += v
			}
		}
		return total, idle, total > 0
	}
	return 0, 0, false
}

func computeCPUDeltaPercent(t1, i1, t2, i2 uint64) float64 {
	if t2 <= t1 {
		return 0
	}
	dTotal := float64(t2 - t1)
	var dIdle float64
	if i2 >= i1 {
		dIdle = float64(i2 - i1)
	}
	pct := (1.0 - dIdle/dTotal) * 100.0
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	return math.Round(pct*10) / 10
}

type TmuxSessionInfo struct {
	Name      string `json:"name"`
	TabID     string `json:"tab_id"`
	Command   string `json:"command"`
	IsJasna   bool   `json:"is_jasna"`
	LastLines string `json:"last_lines,omitempty"`
}

type envProbeCache struct {
	FP              json.RawMessage `json:"fp"`
	TS              float64         `json:"ts"`
	JasnaVersion    string          `json:"jasna_version"`
	Activated       bool            `json:"activated"`
	ActivatedKeyIDs []string        `json:"activated_key_ids,omitempty"`
	LegacyActivated bool            `json:"legacy_activated,omitempty"`
}

func fpRawMatches(raw json.RawMessage, want string) bool {
	if want == "" || len(raw) == 0 {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s == want
	}
	return false
}

type logTailState struct {
	inode  uint64
	offset int64
	clues  []string
}

type watchState struct {
	prevCPUTotal uint64
	prevCPUIdle  uint64
	hasPrevCPU   bool
	lastCPUPct   float64
	logClues     map[string]*logTailState
	resumeCache  map[string]bool

	envProbeMu          sync.Mutex
	envProbeInflight    bool
	lastJasnaVersion    string
	lastActivated       bool
	lastLegacyActivated bool
	lastActivatedKeyIDs []string
	lastConfigFP        string
	hasLastEnv          bool

	staticFetchedAt time.Time
	osInfo          osReleaseInfo
	username        string
	isRoot          bool
	isColab         bool
	hasLibCUDA      bool
	hasRclone       bool
	hasTmux         bool
}

type staticHostMetadata struct {
	osInfo     osReleaseInfo
	username   string
	isRoot     bool
	isColab    bool
	hasLibCUDA bool
	hasRclone  bool
	hasTmux    bool
}

func (s *watchState) readStaticHostMetadata() staticHostMetadata {
	const staticCacheTTL = 60 * time.Second
	if s != nil && !s.staticFetchedAt.IsZero() && time.Since(s.staticFetchedAt) < staticCacheTTL {
		return staticHostMetadata{
			osInfo:     s.osInfo,
			username:   s.username,
			isRoot:     s.isRoot,
			isColab:    s.isColab,
			hasLibCUDA: s.hasLibCUDA,
			hasRclone:  s.hasRclone,
			hasTmux:    s.hasTmux,
		}
	}

	var osInfo osReleaseInfo
	if raw, osErr := os.ReadFile("/etc/os-release"); osErr == nil {
		osInfo = parseOSRelease(string(raw))
	} else {
		osInfo = osReleaseInfo{ID: runtime.GOOS, PrettyName: runtime.GOOS + "/" + runtime.GOARCH}
	}
	uname := ""
	if u, uErr := user.Current(); uErr == nil {
		uname = u.Username
	}
	meta := staticHostMetadata{
		osInfo:     osInfo,
		username:   uname,
		isRoot:     isRootUser(),
		isColab:    detectIsColabEnv(),
		hasLibCUDA: hasStdLibcuda(),
		hasRclone:  hasCmd("rclone"),
		hasTmux:    hasCmd("tmux"),
	}
	if s != nil {
		s.staticFetchedAt = time.Now()
		s.osInfo = meta.osInfo
		s.username = meta.username
		s.isRoot = meta.isRoot
		s.isColab = meta.isColab
		s.hasLibCUDA = meta.hasLibCUDA
		s.hasRclone = meta.hasRclone
		s.hasTmux = meta.hasTmux
	}
	return meta
}

type tmuxSessionSnapshot struct {
	commands map[string]string
	order    []string
	ok       bool
}

func parseTmuxSessionsOutput(raw string) tmuxSessionSnapshot {
	snap := tmuxSessionSnapshot{
		commands: make(map[string]string),
		ok:       true,
	}
	for _, row := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		row = strings.TrimSpace(row)
		if row == "" {
			continue
		}
		parts := strings.SplitN(row, "|", 2)
		sname := strings.TrimSpace(parts[0])
		if sname == "" {
			continue
		}
		cmdName := ""
		if len(parts) > 1 {
			cmdName = strings.TrimSpace(parts[1])
		}
		if _, exists := snap.commands[sname]; !exists {
			snap.order = append(snap.order, sname)
		}
		snap.commands[sname] = cmdName
	}
	return snap
}

func snapshotTmuxSessions(tmuxAvailable bool) tmuxSessionSnapshot {
	if !tmuxAvailable {
		return tmuxSessionSnapshot{commands: map[string]string{}}
	}
	out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_name}|#{pane_current_command}").Output()
	if err != nil {
		// tmux list-sessions exits non-zero when no tmux server is running yet ("no server running").
		return tmuxSessionSnapshot{commands: map[string]string{}, ok: true}
	}
	return parseTmuxSessionsOutput(string(out))
}

func (snap tmuxSessionSnapshot) isAlive(name string) bool {
	if name == "" {
		return false
	}
	if snap.ok {
		_, exists := snap.commands[name]
		return exists
	}
	return tmuxAlive(name)
}

func newWatchState() *watchState {
	return &watchState{
		logClues:    make(map[string]*logTailState),
		resumeCache: make(map[string]bool),
	}
}

type overviewPayload struct {
	GPU          *GPUStatus        `json:"gpu"`
	GPUs         []GPUStatus       `json:"gpus,omitempty"`
	Env          EnvStatus         `json:"env"`
	Deploy       *DeployStatus     `json:"deploy"`
	DeployTail   string            `json:"deploy_tail"`
	Tasks        []TaskStatus      `json:"tasks"`
	TaskTails    map[string]string `json:"task_tails"`
	TmuxSessions []TmuxSessionInfo `json:"tmux_sessions"`
}

func (s *watchState) readCPU() (int, float64) {
	if s == nil {
		return readCPUUsage()
	}
	cores, tot, idle, ok := readProcStatSample()
	if !ok {
		return readCPUUsage()
	}
	if !s.hasPrevCPU {
		s.prevCPUTotal = tot
		s.prevCPUIdle = idle
		s.hasPrevCPU = true
		c, pct := readCPUUsage()
		s.lastCPUPct = pct
		if c > 0 {
			cores = c
		}
		return cores, pct
	}
	if tot > s.prevCPUTotal {
		pct := computeCPUDeltaPercent(s.prevCPUTotal, s.prevCPUIdle, tot, idle)
		s.prevCPUTotal = tot
		s.prevCPUIdle = idle
		s.lastCPUPct = pct
		return cores, pct
	}
	return cores, s.lastCPUPct
}

var smartTailKeywords = []string{
	"ltx ", "scan", "denoise", "compose", "stage ", "phase ", "step ",
	"detect", "restor", "upscal", "export", "encod", "mux",
	"视频导出完成", "在线激活", "jasna activated",
}

func matchSmartClueLine(rawLine string) (string, bool) {
	ln := ""
	if strings.Contains(rawLine, "\r") {
		segs := strings.Split(rawLine, "\r")
		for i := len(segs) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(segs[i])
			if cand != "" {
				ln = cand
				break
			}
		}
	} else {
		ln = strings.TrimSpace(rawLine)
	}
	if ln == "" {
		return "", false
	}
	low := strings.ToLower(ln)
	matched := strings.Contains(low, "=== [colab_stage:") || strings.Contains(ln, "100%|")
	if !matched {
		for _, kw := range smartTailKeywords {
			if strings.Contains(low, kw) {
				matched = true
				break
			}
		}
	}
	if !matched {
		return "", false
	}
	return truncateStr(ln, 200), true
}

func scanSmartClues(f *os.File, startScan, headCut int64, initial []string) ([]string, int64) {
	clues := append([]string(nil), initial...)
	if headCut <= startScan {
		return clues, startScan
	}
	if startScan > 0 {
		if _, err := f.Seek(startScan, 0); err != nil {
			return clues, startScan
		}
	} else {
		if _, err := f.Seek(0, 0); err != nil {
			return clues, 0
		}
	}

	pos := startScan
	buf := make([]byte, 32*1024)
	seg := make([]byte, 0, 512)
	flushSeg := func() {
		if len(seg) == 0 {
			return
		}
		if clue, ok := matchSmartClueLine(string(seg)); ok {
			clues = append(clues, clue)
			if len(clues) > 200 {
				dropIdx := 0
				for i, c := range clues {
					if !strings.HasPrefix(strings.ToLower(c), "=== [colab_stage:") {
						dropIdx = i
						break
					}
				}
				clues = append(clues[:dropIdx], clues[dropIdx+1:]...)
			}
		}
		seg = seg[:0]
	}

	for pos < headCut {
		remain := headCut - pos
		toRead := len(buf)
		if int64(toRead) > remain {
			toRead = int(remain)
		}
		n, err := f.Read(buf[:toRead])
		if n > 0 {
			for i := 0; i < n; i++ {
				b := buf[i]
				if b == '\n' || b == '\r' {
					flushSeg()
				} else if len(seg) < 4096 {
					seg = append(seg, b)
				}
			}
			pos += int64(n)
		}
		if err != nil {
			if err != io.EOF {
				return clues, pos
			}
			break
		}
		if n == 0 {
			break
		}
	}
	if len(seg) > 0 {
		flushSeg()
	}
	return clues, pos
}

func stripPaneStageReplayBanner(pane string) string {
	const prefix = "=== [COLAB_STAGE:"
	idx := strings.LastIndex(pane, prefix)
	if idx < 0 {
		return pane
	}
	if nl := strings.IndexByte(pane[idx:], '\n'); nl >= 0 {
		return strings.TrimLeft(pane[idx+nl+1:], "\r\n")
	}
	return pane
}

func buildSmartTail(logPath, tmuxName string) string {
	return buildSmartTailCached(logPath, tmuxName, nil)
}

func buildSmartTailCached(logPath, tmuxName string, state *watchState) string {
	var parts []string
	if logPath != "" && fileExists(logPath) {
		if f, err := os.Open(logPath); err == nil {
			if info, stErr := f.Stat(); stErr == nil {
				sz := info.Size()
				ino := fileInode(info)
				headCut := sz - 65536
				if headCut < 0 {
					headCut = 0
				}
				if headCut > 0 {
					var cached *logTailState
					if state != nil {
						cached = state.logClues[logPath]
					}
					var initialClues []string
					var startScan int64
					if cached != nil && (ino == 0 || cached.inode == ino) && cached.offset <= headCut {
						initialClues = cached.clues
						startScan = cached.offset
					}
					clues, savedPos := scanSmartClues(f, startScan, headCut, initialClues)
					if state != nil {
						if savedPos > headCut {
							savedPos = headCut
						}
						cluesCopy := make([]string, len(clues))
						copy(cluesCopy, clues)
						state.logClues[logPath] = &logTailState{
							inode:  ino,
							offset: savedPos,
							clues:  cluesCopy,
						}
					}
					if len(clues) > 0 {
						parts = append(parts, strings.Join(clues, "\n"))
					}
				} else if state != nil {
					delete(state.logClues, logPath)
				}
				if _, seekErr := f.Seek(headCut, 0); seekErr == nil {
					tailBytes := make([]byte, sz-headCut)
					n, _ := io.ReadFull(f, tailBytes)
					if n > 0 {
						parts = append(parts, string(tailBytes[:n]))
					}
				}
			}
			_ = f.Close()
		}
	}
	if tmuxName != "" && tmuxAlive(tmuxName) {
		if pane := captureTmuxPane(tmuxName, -30); pane != "" {
			if len(parts) > 0 {
				pane = stripPaneStageReplayBanner(pane)
			}
			if strings.TrimSpace(pane) != "" {
				parts = append(parts, pane)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func computeConfigOnlineFingerprint(jasnaRoot string) string {
	var items []string
	walkCfgDir := func(prefix, dir string) {
		if dir == "" || !dirExists(dir) {
			return
		}
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			if strings.HasPrefix(filepath.Base(rel), ".tmp_") {
				return nil
			}
			if info, stErr := d.Info(); stErr == nil {
				items = append(items, fmt.Sprintf("%s%s:%d:%d", prefix, filepath.ToSlash(rel), info.Size(), info.ModTime().Unix()))
			}
			return nil
		})
	}
	walkCfgDir("", resolveJasnaOnlineConfigDir(jasnaRoot))
	if keysBase := canonicalJasnaKeysBaseDir(); keysBase != "" {
		walkCfgDir("keys/", keysBase)
	}
	sort.Strings(items)
	return strings.Join(items, ";")
}

func computeEnvFingerprint(jasnaRoot string) string {
	curTarget, _ := filepath.EvalSymlinks(filepath.Join(jasnaRoot, "current"))
	return curTarget + "|" + computeConfigOnlineFingerprint(jasnaRoot)
}

func extractConfigFPFromEnvFP(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	_, cfgFP, ok := strings.Cut(s, "|")
	if !ok {
		return ""
	}
	return cfgFP
}

func extractVersionFromReleasePath(targetPath string) string {
	base := filepath.Base(strings.TrimSpace(targetPath))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}
	m := reSemverLike.FindString(base)
	if m == "" {
		return ""
	}
	return strings.TrimLeft(m, "vV")
}

func extractVersionFromCurrentLink(jasnaRoot string) string {
	resolved, err := filepath.EvalSymlinks(filepath.Join(jasnaRoot, "current"))
	if err != nil || resolved == "" {
		return ""
	}
	return extractVersionFromReleasePath(resolved)
}

func seedEnvProbeCache(jasnaRoot, jasnaVersion string, activated bool) {
	seedEnvProbeCacheFull(jasnaRoot, jasnaVersion, activated, activated, nil)
}

func seedEnvProbeCacheFull(jasnaRoot, jasnaVersion string, activated, legacyActivated bool, keyIDs []string) {
	ver := strings.TrimLeft(strings.TrimSpace(jasnaVersion), "vV")
	if ver == "" {
		return
	}
	var copiedIDs []string
	if len(keyIDs) > 0 {
		copiedIDs = append([]string(nil), keyIDs...)
		sort.Strings(copiedIDs)
	}
	fp := computeEnvFingerprint(jasnaRoot)
	fpJSON, _ := json.Marshal(fp)
	_ = saveJSONAtomic(envProbeCachePath(), envProbeCache{
		FP:              fpJSON,
		TS:              float64(time.Now().UnixNano()) / 1e9,
		JasnaVersion:    ver,
		Activated:       activated || legacyActivated || len(copiedIDs) > 0,
		LegacyActivated: legacyActivated,
		ActivatedKeyIDs: copiedIDs,
	})
}

func (s *watchState) snapshotLastEnv() (ver string, act bool, legacyAct bool, keyIDs []string, cfgFP string, ok bool) {
	if s == nil {
		return "", false, false, nil, "", false
	}
	s.envProbeMu.Lock()
	defer s.envProbeMu.Unlock()
	return s.lastJasnaVersion, s.lastActivated, s.lastLegacyActivated, append([]string(nil), s.lastActivatedKeyIDs...), s.lastConfigFP, s.hasLastEnv
}

func (s *watchState) updateLastEnv(ver string, act, legacyAct bool, keyIDs []string, cfgFP string) {
	if s == nil {
		return
	}
	s.envProbeMu.Lock()
	if ver != "" {
		s.lastJasnaVersion = ver
	}
	s.lastActivated = act
	s.lastLegacyActivated = legacyAct
	s.lastActivatedKeyIDs = append([]string(nil), keyIDs...)
	s.lastConfigFP = cfgFP
	s.hasLastEnv = true
	s.envProbeMu.Unlock()
}

func probeJasnaEnvLive(jasnaRoot, fp, knownVer string, fallbackAct, fallbackLegacy bool, fallbackKeys []string) (verStr string, actVal bool, legacyVal bool, keyIDs []string, probeOK bool) {
	verStr = strings.TrimSpace(knownVer)
	if verStr == "" {
		verStr = extractVersionFromCurrentLink(jasnaRoot)
	}
	actVal = fallbackAct
	legacyVal = fallbackLegacy
	keyIDs = append([]string(nil), fallbackKeys...)

	var (
		wg         sync.WaitGroup
		probedVer  string
		probedAct  bool
		probedLeg  bool
		probedKeys []string
		actProbeOK bool
	)

	if verStr == "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx1, c1 := context.WithTimeout(context.Background(), 10*time.Second)
			defer c1()
			verOut, verErrOut, _ := runJasnaBinarySplit(ctx1, jasnaRoot, "", true, "--version")
			if parsed := parseJasnaVersionOutput(verOut, verErrOut); parsed != "" {
				probedVer = parsed
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		managedIDs := listLocalJasnaKeyIDs(jasnaRoot)
		legacyDir := resolveJasnaOnlineConfigDir(jasnaRoot)
		checkLegacy := len(managedIDs) == 0 || dirHasRegularFiles(legacyDir)

		var (
			pMu    sync.Mutex
			pWg    sync.WaitGroup
			anyCtx bool
		)
		if checkLegacy {
			pWg.Add(1)
			go func() {
				defer pWg.Done()
				ctx2, c2 := context.WithTimeout(context.Background(), 25*time.Second)
				defer c2()
				actOut, actErrOut, aErr := runJasnaBinarySplitWithKey(ctx2, jasnaRoot, "", "", true, "--activation-status")
				if ctx2.Err() == nil {
					pMu.Lock()
					anyCtx = true
					if isJasnaActivationPositive(actOut, actErrOut, aErr) {
						probedLeg = true
					}
					pMu.Unlock()
				}
			}()
		}
		for _, kid := range managedIDs {
			kid := kid
			pWg.Add(1)
			go func() {
				defer pWg.Done()
				ctx2, c2 := context.WithTimeout(context.Background(), 25*time.Second)
				defer c2()
				actOut, actErrOut, aErr := runJasnaBinarySplitWithKey(ctx2, jasnaRoot, kid, "", true, "--activation-status")
				if ctx2.Err() == nil {
					pMu.Lock()
					anyCtx = true
					if isJasnaActivationPositive(actOut, actErrOut, aErr) {
						probedKeys = append(probedKeys, kid)
					}
					pMu.Unlock()
				}
			}()
		}
		pWg.Wait()
		sort.Strings(probedKeys)
		actProbeOK = anyCtx
		probedAct = probedLeg || len(probedKeys) > 0
	}()

	wg.Wait()

	if verStr == "" {
		verStr = probedVer
	}

	probeOK = actProbeOK
	if probeOK {
		actVal = probedAct
		legacyVal = probedLeg
		keyIDs = probedKeys
	}
	if probeOK && verStr != "" {
		seedEnvProbeCacheFull(jasnaRoot, verStr, actVal, legacyVal, keyIDs)
	}
	return verStr, actVal, legacyVal, keyIDs, probeOK
}

func (s *watchState) triggerEnvProbeAsync(jasnaRoot, fp, cfgFP, knownVer string, fallbackAct, fallbackLegacy bool, fallbackKeys []string) {
	if s == nil {
		return
	}
	s.envProbeMu.Lock()
	if s.envProbeInflight {
		s.envProbeMu.Unlock()
		return
	}
	s.envProbeInflight = true
	s.envProbeMu.Unlock()

	go func() {
		defer func() {
			s.envProbeMu.Lock()
			s.envProbeInflight = false
			s.envProbeMu.Unlock()
		}()
		verStr, actVal, legacyVal, keyIDs, probeOK := probeJasnaEnvLive(jasnaRoot, fp, knownVer, fallbackAct, fallbackLegacy, fallbackKeys)
		if probeOK {
			s.updateLastEnv(verStr, actVal, legacyVal, keyIDs, cfgFP)
		} else if verStr != "" {
			s.envProbeMu.Lock()
			if s.lastJasnaVersion == "" {
				s.lastJasnaVersion = verStr
			}
			s.envProbeMu.Unlock()
		}
	}()
}

func hasResumeCache(t *TaskStatus, tdir string) bool {
	if t.CompletedItems > 0 || fileExists(filepath.Join(tdir, "infer.done")) {
		return true
	}
	if entries, err := os.ReadDir(tdir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "infer_done_") {
				return true
			}
		}
	}
	wdir := expandHomeTilde(t.WorkDir)
	if wdir == "" {
		wdir = filepath.Join(resolveDefaultWorkDir(""), "jasna-jobs", t.ID, ".jasna-work")
	}
	if dirExists(wdir) {
		found := false
		_ = filepath.WalkDir(wdir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if (d.IsDir() && d.Name() == ".jasna-resume") || (!d.IsDir() && strings.HasPrefix(d.Name(), "infer_done_")) {
				found = true
				return filepath.SkipAll
			}
			return nil
		})
		return found
	}
	return false
}

func isTaskUploadOnly(t TaskStatus) bool {
	stage := strings.ToLower(strings.TrimSpace(t.Stage))
	if stage != "uploading" && !(stage == "retrying" && strings.EqualFold(strings.TrimSpace(t.LastStage), "uploading")) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(t.InputSource), "dir") && len(t.Items) > 0 {
		for _, it := range t.Items {
			switch strings.ToLower(strings.TrimSpace(it.Stage)) {
			case "pending", "downloading", "processing", "scanning", "encoding", "denoising", "upscaling", "exporting":
				return false
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(t.InputSource), "batch") && len(t.Items) > 1 {
		for i, it := range t.Items {
			if i == t.CurrentItemIndex {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(it.Stage)) {
			case "pending", "downloading", "processing", "scanning", "encoding", "denoising", "upscaling", "exporting":
				return false
			}
		}
	}
	return true
}

func isTaskOccupyingComputeSlot(t TaskStatus) bool {
	if !isActiveTaskStage(t.Stage) {
		return false
	}
	return !isTaskUploadOnly(t)
}

func isActiveTaskStage(stage string) bool {
	switch stage {
	case "queued", "downloading", "downloading_weights", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading", "retrying":
		return true
	}
	return false
}

func isTerminalTaskStage(stage string) bool {
	return stage == "succeeded" || stage == "failed" || stage == "cancelled"
}

func cmdOverview(args []string) error {
	var jasnaRoot, workDir string
	maxConc := 3
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--jasna-root":
			if i+1 < len(args) {
				jasnaRoot = args[i+1]
				i++
			}
		case "--work-dir":
			if i+1 < len(args) {
				workDir = args[i+1]
				i++
			}
		case "--max-conc":
			if i+1 < len(args) {
				maxConc, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}
	payload, _ := collectOverviewWithWorkDir(jasnaRoot, workDir, maxConc, nil)
	b, _ := json.Marshal(payload)
	fmt.Println(overviewSentinel + string(b))
	return nil
}

func resolveJasnaEnvStatus(jasnaRoot string, state *watchState) (string, bool) {
	ver, act, _, _ := resolveJasnaEnvStatusFull(jasnaRoot, state)
	return ver, act
}

func resolveJasnaEnvStatusFull(jasnaRoot string, state *watchState) (verStr string, activated bool, legacyActivated bool, keyIDs []string) {
	fp := computeEnvFingerprint(jasnaRoot)
	cfgFP := computeConfigOnlineFingerprint(jasnaRoot)
	var cache envProbeCache
	_ = loadJSON(envProbeCachePath(), &cache)
	age := float64(time.Now().UnixNano())/1e9 - cache.TS
	fpMatch := fpRawMatches(cache.FP, fp)
	cachedVer := parseJasnaVersionOutput(cache.JasnaVersion, "")
	cacheFresh := fpMatch && cachedVer != "" && ((cache.Activated && age < 120) || (!cache.Activated && age < 20))
	if cacheFresh {
		legacy := cache.LegacyActivated
		keys := append([]string(nil), cache.ActivatedKeyIDs...)
		if cache.Activated && !legacy && len(keys) == 0 {
			legacy = true
		}
		if state != nil {
			state.updateLastEnv(cachedVer, cache.Activated, legacy, keys, cfgFP)
		}
		return cachedVer, cache.Activated, legacy, keys
	}

	lastVer, lastAct, lastLegacy, lastKeys, lastCfgFP, hasLast := state.snapshotLastEnv()
	fallbackVer := ""
	if fpMatch && cachedVer != "" {
		fallbackVer = cachedVer
	} else if linkVer := extractVersionFromCurrentLink(jasnaRoot); linkVer != "" {
		fallbackVer = linkVer
	} else if hasLast && lastVer != "" {
		fallbackVer = lastVer
	} else if cachedVer != "" {
		fallbackVer = cachedVer
	}

	fallbackAct := false
	fallbackLegacy := false
	var fallbackKeys []string
	if fpMatch {
		fallbackAct = cache.Activated
		fallbackLegacy = cache.LegacyActivated
		fallbackKeys = append([]string(nil), cache.ActivatedKeyIDs...)
	} else if cfgFP != "" && extractConfigFPFromEnvFP(cache.FP) == cfgFP {
		fallbackAct = cache.Activated
		fallbackLegacy = cache.LegacyActivated
		fallbackKeys = append([]string(nil), cache.ActivatedKeyIDs...)
	} else if hasLast && lastCfgFP == cfgFP {
		fallbackAct = lastAct
		fallbackLegacy = lastLegacy
		fallbackKeys = append([]string(nil), lastKeys...)
	}
	if fallbackAct && !fallbackLegacy && len(fallbackKeys) == 0 {
		fallbackLegacy = true
	}

	knownVer := ""
	if fpMatch && cachedVer != "" {
		knownVer = cachedVer
	}

	if state != nil {
		state.triggerEnvProbeAsync(jasnaRoot, fp, cfgFP, knownVer, fallbackAct, fallbackLegacy, fallbackKeys)
		return fallbackVer, fallbackAct, fallbackLegacy, fallbackKeys
	}

	verStr, actVal, legVal, probedKeys, _ := probeJasnaEnvLive(jasnaRoot, fp, knownVer, fallbackAct, fallbackLegacy, fallbackKeys)
	if verStr == "" {
		verStr = fallbackVer
	}
	return verStr, actVal, legVal, probedKeys
}

func collectOverview(jasnaRoot string, maxConc int, state *watchState) (overviewPayload, bool) {
	return collectOverviewWithWorkDir(jasnaRoot, "", maxConc, state)
}

func collectOverviewWithWorkDir(jasnaRoot, workDir string, maxConc int, state *watchState) (overviewPayload, bool) {
	jasnaRoot = resolveJasnaRoot(jasnaRoot)
	workDir = resolveDefaultWorkDir(workDir)
	maxConc = clampMaxConc(maxConc)

	var gpu *GPUStatus
	var gpus []GPUStatus
	if hasCmd("nvidia-smi") {
		if out, err := exec.Command("nvidia-smi",
			"--query-gpu=index,name,driver_version,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw",
			"--format=csv,noheader,nounits").Output(); err == nil {
			for _, ln := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				parts := strings.Split(ln, ",")
				if len(parts) >= 8 {
					parseF := func(s string) float64 {
						v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
						return v
					}
					idx, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
					item := GPUStatus{
						Index:         idx,
						Name:          strings.TrimSpace(parts[1]),
						DriverVersion: strings.TrimSpace(parts[2]),
						UtilPercent:   parseF(parts[3]),
						MemUsedMB:     parseF(parts[4]),
						MemTotalMB:    parseF(parts[5]),
						TempC:         parseF(parts[6]),
						PowerW:        parseF(parts[7]),
					}
					gpus = append(gpus, item)
				}
			}
			if len(gpus) > 0 {
				first := gpus[0]
				gpu = &first
			}
		}
	}

	staticMeta := state.readStaticHostMetadata()
	osInfo := staticMeta.osInfo
	uname := staticMeta.username
	drvMajor := 0
	if gpu != nil {
		drvMajor = parseDriverMajor(gpu.DriverVersion)
	}
	isColab := staticMeta.isColab

	tmuxSnap := snapshotTmuxSessions(staticMeta.hasTmux)

	var diskFreeGB, diskUsedGB, diskTotalGB float64
	diskTarget := existingWritableAnchor(workDir)
	if diskTarget == "/" && dirExists(jasnaRoot) {
		diskTarget = jasnaRoot
	}
	if totalB, usedB, freeB, err := diskUsageBytes(diskTarget); err == nil {
		if totalB > 0 {
			diskTotalGB = math.Round(float64(totalB)/float64(1024*1024*1024)*10) / 10
			diskUsedGB = math.Round(float64(usedB)/float64(1024*1024*1024)*10) / 10
		}
		if freeB > 0 {
			diskFreeGB = math.Round(float64(freeB)/float64(1024*1024*1024)*10) / 10
		}
	}
	disks := readMountedDisks(diskTarget)

	cpuCores, cpuUsagePct := state.readCPU()
	ramUsedGB, ramTotalGB := readMemoryGB()

	activeSlots := countHeldProcessSlots(jasnaRoot)
	installLockHeld := isInstallLockHeld(jasnaRoot)
	deployRunning := false
	if tmuxSnap.isAlive(deployTmuxName) {
		deployRunning = isTmuxSessionBusy(deployTmuxName)
	}
	installBusy := installLockHeld || deployRunning

	rcPath := findRcloneConfigPath(jasnaRoot)
	var rcRemotes []string
	if rcPath != "" {
		rcRemotes = parseRcloneRemotesFromFile(rcPath)
	}
	env := EnvStatus{
		WorkerReady:           true,
		WorkerVersion:         workerVersion,
		ActiveSlots:           activeSlots,
		OSID:                  osInfo.ID,
		OSPrettyName:          osInfo.PrettyName,
		Arch:                  runtime.GOARCH,
		Username:              uname,
		IsRoot:                staticMeta.isRoot,
		IsColab:               isColab,
		WorkDir:               workDir,
		JasnaRoot:             jasnaRoot,
		DriverMajor:           drvMajor,
		DriverOK:              drvMajor >= 580,
		LibCUDAOK:             staticMeta.hasLibCUDA,
		JasnaInstalled:        isExecFile(filepath.Join(jasnaRoot, "current", "jasna")),
		RcloneInstalled:       resolveRcloneBin(jasnaRoot) != "",
		RcloneConfigured:      rcPath != "",
		RcloneRemotes:         rcRemotes,
		DriveMounted:          isMountPoint("/content/drive") || dirExists("/content/drive/MyDrive"),
		InstallLocked:         installBusy,
		CPUCores:              cpuCores,
		CPUUsagePercent:       cpuUsagePct,
		RAMUsedGB:             ramUsedGB,
		RAMTotalGB:            ramTotalGB,
		DiskUsedGB:            diskUsedGB,
		DiskTotalGB:           diskTotalGB,
		DiskFreeGB:            diskFreeGB,
		Disks:                 disks,
		TmuxReady:             staticMeta.hasTmux,
	}

	if env.JasnaInstalled {
		env.JasnaVersion, env.Activated, env.LegacyActivated, env.ActivatedKeyIDs = resolveJasnaEnvStatusFull(jasnaRoot, state)
	}

	var deploy *DeployStatus
	deployTail := ""
	deployStatusPath := filepath.Join(stateBase, "deploy", "status.json")
	deployLogPath := filepath.Join(stateBase, "deploy", "deploy.log")
	if fileExists(deployStatusPath) {
		if d, reconciled := reconcileDeployStatus(deployStatusPath, deployLogPath, jasnaRoot, deployRunning, installLockHeld, time.Now().UTC()); d != nil {
			if reconciled {
				deployRunning = false
				installBusy = installLockHeld
				env.InstallLocked = installBusy
			}
			tname := d.TmuxSession
			if tname == "" {
				tname = deployTmuxName
			}
			deploy = d
			livePane := ""
			if d.TmuxAlive {
				livePane = tname
			}
			deployTail = buildSmartTailCached(deployLogPath, livePane, state)
		}
	}

	tasks := []TaskStatus{}
	taskTails := map[string]string{}
	runningAnyCnt := 0
	runningComputeCnt := 0
	hasWaiting := false

	stPaths, _ := filepath.Glob(filepath.Join(stateBase, "jasna_*", "status.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(stPaths)))
	for _, stPath := range stPaths {
		var t TaskStatus
		if loadJSON(stPath, &t) != nil {
			continue
		}
		tid := t.ID
		if tid == "" {
			tid = filepath.Base(filepath.Dir(stPath))
			t.ID = tid
		}
		tname := t.TmuxSession
		if tname == "" {
			tname = "cw_" + tid
		}
		alive := tmuxSnap.isAlive(tname)
		t.TmuxAlive = alive
		tdir := filepath.Dir(stPath)
		runnerOK := hasTaskRunner(tdir)
		if !alive && t.Stage == "waiting" {
			if !runnerOK {
				t.Stage = "failed"
				if t.FinishedAt == "" {
					t.FinishedAt = utcNow()
				}
				if t.Error == "" {
					t.Error = "等待任务启动状态丢失，请重新提交任务"
				}
				_ = saveJSONAtomic(stPath, t)
			} else {
				hasWaiting = true
			}
		} else if !alive && isActiveTaskStage(t.Stage) {
			if tmuxAlive(tname) {
				alive = true
				t.TmuxAlive = true
			} else {
				var fresh TaskStatus
				if loadJSON(stPath, &fresh) == nil && fresh.Stage != "" {
					if fresh.ID == "" {
						fresh.ID = tid
					}
					if !isActiveTaskStage(fresh.Stage) {
						t = fresh
						t.TmuxAlive = false
					}
				}
				if isActiveTaskStage(t.Stage) {
					if t.Stage != "" {
						t.LastStage = t.Stage
					}
					t.Stage = "failed"
					if t.FinishedAt == "" {
						t.FinishedAt = utcNow()
					}
					if t.Error == "" {
						t.Error = "后台 tmux 进程意外退出，请检查处理日志"
					}
					_ = saveJSONAtomic(stPath, t)
				}
			}
		}

		if isActiveTaskStage(t.Stage) || (alive && !isTerminalTaskStage(t.Stage)) {
			runningAnyCnt++
		}
		if isTaskOccupyingComputeSlot(t) || (alive && !isTerminalTaskStage(t.Stage) && !isTaskUploadOnly(t)) {
			runningComputeCnt++
		}
		if t.Stage == "waiting" || isActiveTaskStage(t.Stage) || (alive && !isTerminalTaskStage(t.Stage)) {
			var tm TaskManifest
			if loadJSON(filepath.Join(tdir, "manifest.json"), &tm) == nil {
				syncStatusUploadFields(&t, &tm)
			}
		}
		if state != nil && (alive || isActiveTaskStage(t.Stage)) {
			if cachedResume, ok := state.resumeCache[tid]; ok {
				t.HasResumeCache = cachedResume
			} else {
				res := hasResumeCache(&t, tdir)
				state.resumeCache[tid] = res
				t.HasResumeCache = res
			}
		} else {
			res := hasResumeCache(&t, tdir)
			if state != nil {
				state.resumeCache[tid] = res
			}
			t.HasResumeCache = res
		}
		t.Resumable = !alive && (t.Stage == "failed" || t.Stage == "cancelled") && runnerOK
		tasks = append(tasks, t)
		livePaneName := ""
		if alive {
			livePaneName = tname
		}
		taskTails[tid] = buildSmartTailCached(filepath.Join(tdir, "task.log"), livePaneName, state)
	}

	if runningComputeCnt == 0 && hasWaiting && env.ActiveSlots == 0 && !env.InstallLocked {
		var dispatchedTID string
		_ = withQueueLock(func() error {
			dtid, _ := dispatchNextWaitingLocked("", maxConc, jasnaRoot)
			dispatchedTID = dtid
			return nil
		})
		if dispatchedTID != "" {
			dstPath := filepath.Join(stateBase, dispatchedTID, "status.json")
			var dt TaskStatus
			if loadJSON(dstPath, &dt) == nil {
				dtname := dt.TmuxSession
				if dtname == "" {
					dtname = "cw_" + dispatchedTID
				}
				dt.TmuxAlive = tmuxAlive(dtname)
				dt.Resumable = false
				for i := range tasks {
					if tasks[i].ID == dispatchedTID {
						dt.HasResumeCache = tasks[i].HasResumeCache
						tasks[i] = dt
						break
					}
				}
				paneName := ""
				if dt.TmuxAlive {
					paneName = dtname
				}
				taskTails[dispatchedTID] = buildSmartTailCached(filepath.Join(stateBase, dispatchedTID, "task.log"), paneName, state)
			}
		}
	}

	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].CreatedAt > tasks[j].CreatedAt
	})

	if env.JasnaInstalled && !env.Activated {
		for _, t := range tasks {
			if t.TmuxAlive && t.Mode == "run" && strings.HasPrefix(strings.ToLower(t.Model), "ltx") {
				switch t.Stage {
				case "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
					env.Activated = true
				}
			}
			if env.Activated {
				break
			}
		}
	}

	tmuxSessions := []TmuxSessionInfo{}
	for _, sname := range tmuxSnap.order {
		if !strings.HasPrefix(sname, "cw_") {
			continue
		}
		cmdName := tmuxSnap.commands[sname]
		tabID := strings.TrimPrefix(sname, "cw_")
		isJasna := strings.HasPrefix(tabID, "jasna_")
		isDownload := strings.HasPrefix(tabID, "dl_")
		lastLines := ""
		if !isJasna && !isDownload {
			if capTxt := captureTmuxPane(sname, -12); capTxt != "" {
				var nonEmpty []string
				for _, ln := range strings.Split(capTxt, "\n") {
					if t := strings.TrimSpace(ln); t != "" {
						nonEmpty = append(nonEmpty, t)
					}
				}
				if len(nonEmpty) > 3 {
					nonEmpty = nonEmpty[len(nonEmpty)-3:]
				}
				lastLines = strings.Join(nonEmpty, "\n")
			}
		}
		tmuxSessions = append(tmuxSessions, TmuxSessionInfo{
			Name:      sname,
			TabID:     tabID,
			Command:   cmdName,
			IsJasna:   isJasna,
			LastLines: lastLines,
		})
	}

	payload := overviewPayload{
		GPU:          gpu,
		GPUs:         gpus,
		Env:          env,
		Deploy:       deploy,
		DeployTail:   deployTail,
		Tasks:        tasks,
		TaskTails:    taskTails,
		TmuxSessions: tmuxSessions,
	}
	hasActive := runningAnyCnt > 0 || (deploy != nil && deploy.Stage == "deploying") || env.ActiveSlots > 0 || env.InstallLocked
	return payload, hasActive
}
