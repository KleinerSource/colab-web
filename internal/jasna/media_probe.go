package jasna

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	probeMediaSentinel   = "__COLAB_WEB_JASNA_MEDIA_PROBE__"
	mediaProbeCooldown   = 45 * time.Second
	mediaProbeTimeout    = 90 * time.Second
	mediaProbeConcurrent = 2
)

// ProbeMediaRequest matches the colab-worker probe-media stdin schema.
type ProbeMediaRequest struct {
	Paths     []string `json:"paths,omitempty"`
	Dir       string   `json:"dir,omitempty"`
	JasnaRoot string   `json:"jasna_root,omitempty"`
}

// MediaProbeItem describes probed size, duration, frame count, and FPS for a single video path.
type MediaProbeItem struct {
	Path             string  `json:"path"`
	FileSizeBytes    int64   `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64 `json:"media_duration_sec,omitempty"`
	FrameCount       int64   `json:"frame_count,omitempty"`
	FPS              float64 `json:"fps,omitempty"`
	Error            string  `json:"error,omitempty"`
}

// ProbeMediaResponse wraps the worker probe-media stdout JSON payload.
type ProbeMediaResponse struct {
	Items []MediaProbeItem `json:"items"`
}

func roundMediaFloat2(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

const pyFallbackProbeMediaScript = `python3 - <<'__COLAB_PROBE_PY__'
import json, math, os, shutil, subprocess, sys

SENTINEL = "__COLAB_WEB_JASNA_MEDIA_PROBE__"
VIDEO_EXTS = {".mp4", ".mkv", ".mov", ".avi", ".webm", ".m4v", ".ts", ".flv", ".wmv"}

raw = sys.stdin.read() or "{}"
req = json.loads(raw)

targets = []
seen = set()
def add_target(p):
    p = (p or "").strip()
    if not p or p in seen:
        return
    seen.add(p)
    targets.append(p)

for p in (req.get("paths") or []):
    add_target(p)

dir_path = (req.get("dir") or "").strip()
if dir_path:
    resolved_dir = os.path.expanduser(dir_path)
    if os.path.isdir(resolved_dir):
        files = []
        for name in os.listdir(resolved_dir):
            full = os.path.join(resolved_dir, name)
            if os.path.isfile(full) and os.path.splitext(name)[1].lower() in VIDEO_EXTS:
                files.append(full)
        files.sort()
        for f in files:
            add_target(f)

jasna_root = (req.get("jasna_root") or "").strip()
ffprobe_bin = shutil.which("ffprobe")
if not ffprobe_bin:
    for cand in [
        "/usr/bin/ffprobe",
        "/usr/local/bin/ffprobe",
        os.path.join(jasna_root, "current", "tools", "ffprobe") if jasna_root else "",
        os.path.join(jasna_root, "ffprobe") if jasna_root else "",
    ]:
        if cand and os.path.isfile(cand):
            ffprobe_bin = cand
            break

def parse_fps(raw_fps):
    s = (raw_fps or "").strip()
    if not s or s.upper() == "N/A":
        return 0.0
    if "/" in s:
        a, b = s.split("/", 1)
        try:
            num = float(a)
            den = float(b)
            if den <= 0:
                return 0.0
            fps = num / den
            return fps if 0 < fps <= 1000 else 0.0
        except Exception:
            return 0.0
    try:
        fps = float(s)
        return fps if 0 < fps <= 1000 else 0.0
    except Exception:
        return 0.0

items = []
for p in targets:
    item = {"path": p}
    resolved = os.path.expanduser(p)
    try:
        st = os.stat(resolved)
        if not os.path.isfile(resolved):
            item["error"] = "not a file"
            items.append(item)
            continue
        item["file_size_bytes"] = int(st.st_size)
    except Exception as exc:
        item["error"] = str(exc)
        items.append(item)
        continue

    if ffprobe_bin:
        fc = 0
        dur = 0.0
        fps = 0.0
        try:
            res = subprocess.run(
                [ffprobe_bin, "-v", "error", "-select_streams", "v:0",
                 "-show_entries", "stream=nb_frames,avg_frame_rate,r_frame_rate,duration:format=duration",
                 "-of", "json", resolved],
                capture_output=True, text=True, timeout=15
            )
            if res.returncode == 0 and res.stdout:
                data = json.loads(res.stdout)
                streams = data.get("streams") or []
                if streams:
                    s0 = streams[0]
                    nb = str(s0.get("nb_frames") or "").strip()
                    if nb and nb.upper() != "N/A":
                        try:
                            n = int(nb)
                            if n > 0:
                                fc = n
                        except Exception:
                            pass
                    for d_raw in (s0.get("duration"), (data.get("format") or {}).get("duration")):
                        ds = str(d_raw or "").strip()
                        if ds and ds.upper() != "N/A":
                            try:
                                dv = float(ds)
                                if dv > 0 and math.isfinite(dv):
                                    dur = dv
                                    break
                            except Exception:
                                pass
                    fps = parse_fps(s0.get("avg_frame_rate")) or parse_fps(s0.get("r_frame_rate"))
                    if fc <= 0 and dur > 0 and fps > 0:
                        fc = int(round(dur * fps))
                    if dur <= 0 and fc > 0 and fps > 0:
                        dur = float(fc) / fps
        except Exception:
            pass
        if dur > 0:
            item["media_duration_sec"] = round(dur, 2)
        if fc > 0:
            item["frame_count"] = fc
        if fps > 0:
            item["fps"] = round(fps, 2)
    items.append(item)

print(SENTINEL + json.dumps({"items": items}, ensure_ascii=False))
__COLAB_PROBE_PY__`

func parseProbeMediaStdout(stdout string) ([]MediaProbeItem, bool) {
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, probeMediaSentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(probeMediaSentinel):])
			var resp ProbeMediaResponse
			if err := json.Unmarshal([]byte(raw), &resp); err == nil {
				return resp.Items, true
			}
		}
	}
	return nil, false
}

// ProbeMedia queries a node for video file sizes, durations, frame counts, and FPS.
func (m *Manager) ProbeMedia(ctx context.Context, session string, paths []string, dir string) ([]MediaProbeItem, error) {
	if m == nil {
		return nil, errors.New("manager unavailable")
	}
	if strings.TrimSpace(session) == "" {
		return nil, errors.New("missing node session")
	}
	cfg := m.sessionJasnaConfig(session)
	req := ProbeMediaRequest{
		Paths:     paths,
		Dir:       strings.TrimSpace(dir),
		JasnaRoot: cfg.JasnaRoot,
	}

	res, err := m.execWorker(ctx, session, []string{"probe-media"}, req, 60)
	if err == nil {
		if items, ok := parseProbeMediaStdout(res.Stdout); ok {
			return items, nil
		}
	}

	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "unknown subcommand") {
		if items, ok := parseProbeMediaStdout(res.Stdout); ok {
			return items, nil
		}
		return nil, err
	}

	// Fallback for nodes still running an older colab-worker binary without probe-media
	payloadBytes, mErr := json.Marshal(req)
	if mErr != nil {
		return nil, mErr
	}
	fbCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	stdout, _, shErr := m.execRemoteShell(fbCtx, session, pyFallbackProbeMediaScript, strings.NewReader(string(payloadBytes)))
	if items, ok := parseProbeMediaStdout(stdout); ok {
		return items, nil
	}
	if shErr != nil {
		return nil, shErr
	}
	return nil, errors.New("媒体信息探测未返回有效结果")
}

func taskMediaIncomplete(sizeBytes int64, durationSec float64, frameCount int64, fps float64) bool {
	return sizeBytes <= 0 || durationSec <= 0 || frameCount <= 0 || fps <= 0
}

func probeItemHasData(it MediaProbeItem) bool {
	return it.FileSizeBytes > 0 || it.MediaDurationSec > 0 || it.FrameCount > 0 || it.FPS > 0
}

func shouldProbeManagedTaskMedia(t ManagedTask) bool {
	if isManagedTerminalState(t.State) {
		return false
	}
	src := strings.ToLower(strings.TrimSpace(t.InputSource))
	switch src {
	case "shared_path", "remote":
		if taskMediaIncomplete(t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS) {
			return true
		}
		if t.InputItem != nil && taskMediaIncomplete(t.InputItem.FileSizeBytes, t.InputItem.MediaDurationSec, t.InputItem.FrameCount, t.InputItem.FPS) {
			return true
		}
		return false
	case "batch":
		for _, it := range t.InputItems {
			itSrc := strings.ToLower(strings.TrimSpace(it.Source))
			if itSrc == "remote" || itSrc == "shared_path" {
				if taskMediaIncomplete(it.FileSizeBytes, it.MediaDurationSec, it.FrameCount, it.FPS) {
					return true
				}
			}
		}
		return false
	case "dir":
		if strings.TrimSpace(t.InputDir) == "" {
			return false
		}
		if len(t.Items) == 0 {
			return true
		}
		if t.FileSizeBytes <= 0 || t.MediaDurationSec <= 0 || t.FrameCount <= 0 {
			return true
		}
		for _, it := range t.Items {
			if taskMediaIncomplete(it.FileSizeBytes, it.MediaDurationSec, it.FrameCount, it.FPS) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func taskHasDriveSharedPath(t ManagedTask) bool {
	if t.InputItem != nil && strings.HasPrefix(strings.TrimSpace(t.InputItem.Path), "/content/drive/") {
		return true
	}
	for _, it := range t.InputItems {
		if strings.HasPrefix(strings.TrimSpace(it.Path), "/content/drive/") {
			return true
		}
	}
	return false
}

func (s *Scheduler) selectProbeNodesForTask(t ManagedTask, candidates []NodeScheduleCandidate) []string {
	nodeByCanon := make(map[string]NodeScheduleCandidate, len(candidates))
	for _, c := range candidates {
		if canon := canonicalSessionKey(c.NodeKey); canon != "" {
			nodeByCanon[canon] = c
		}
	}
	isUsable := func(key string) (NodeScheduleCandidate, bool) {
		canon := canonicalSessionKey(key)
		if canon == "" {
			return NodeScheduleCandidate{}, false
		}
		c, ok := nodeByCanon[canon]
		if !ok || !c.Online || c.DeployBusy {
			return NodeScheduleCandidate{}, false
		}
		return c, true
	}

	seen := make(map[string]struct{})
	var out []string
	addNode := func(key string) {
		c, ok := isUsable(key)
		if !ok {
			return
		}
		canon := canonicalSessionKey(c.NodeKey)
		if _, dup := seen[canon]; dup {
			return
		}
		seen[canon] = struct{}{}
		out = append(out, c.NodeKey)
	}

	if taskUsesNodeLocalInput(t) {
		if t.AssignedNode != "" {
			addNode(t.AssignedNode)
		}
		if t.Dispatch.TargetNode != "" {
			addNode(t.Dispatch.TargetNode)
		}
		return out
	}

	if t.AssignedNode != "" {
		addNode(t.AssignedNode)
	}
	if t.Dispatch.Mode == DispatchModePinned && t.Dispatch.TargetNode != "" {
		addNode(t.Dispatch.TargetNode)
	}
	for _, cn := range t.Dispatch.CandidateNodes {
		addNode(cn)
	}

	onlineSorted := append([]NodeScheduleCandidate(nil), candidates...)
	preferDrive := taskHasDriveSharedPath(t)
	sort.SliceStable(onlineSorted, func(i, j int) bool {
		if preferDrive && onlineSorted[i].DriveMounted != onlineSorted[j].DriveMounted {
			return onlineSorted[i].DriveMounted
		}
		return onlineSorted[i].Score > onlineSorted[j].Score
	})
	for _, c := range onlineSorted {
		addNode(c.NodeKey)
	}
	return out
}

func probeRequestForManagedTask(t ManagedTask) (paths []string, dir string) {
	src := strings.ToLower(strings.TrimSpace(t.InputSource))
	switch src {
	case "shared_path", "remote":
		if t.InputItem != nil && strings.TrimSpace(t.InputItem.Path) != "" {
			return []string{strings.TrimSpace(t.InputItem.Path)}, ""
		}
		return nil, ""
	case "batch":
		for _, it := range t.InputItems {
			itSrc := strings.ToLower(strings.TrimSpace(it.Source))
			if (itSrc == "remote" || itSrc == "shared_path") && strings.TrimSpace(it.Path) != "" {
				paths = append(paths, strings.TrimSpace(it.Path))
			}
		}
		return paths, ""
	case "dir":
		return nil, strings.TrimSpace(t.InputDir)
	default:
		return nil, ""
	}
}

func recomputeManagedTaskMediaTotals(t *ManagedTask) {
	if t == nil {
		return
	}
	var totalSize int64
	var totalDuration float64
	var totalFrames int64
	var commonFPS float64
	fpsKnown := false
	fpsUniform := true
	hasMultiItems := len(t.Items) > 0 || len(t.InputItems) > 0

	accumulate := func(sizeBytes int64, durSec float64, frames int64, fps float64) {
		if sizeBytes > 0 {
			totalSize += sizeBytes
		}
		if durSec > 0 {
			totalDuration += durSec
		}
		if frames > 0 {
			totalFrames += frames
		}
		if fps > 0 {
			if !fpsKnown {
				commonFPS = fps
				fpsKnown = true
			} else if math.Abs(fps-commonFPS) > 0.01 {
				fpsUniform = false
			}
		}
	}

	if len(t.Items) > 0 {
		for _, it := range t.Items {
			accumulate(it.FileSizeBytes, it.MediaDurationSec, it.FrameCount, it.FPS)
		}
	} else if len(t.InputItems) > 0 {
		for _, it := range t.InputItems {
			accumulate(it.FileSizeBytes, it.MediaDurationSec, it.FrameCount, it.FPS)
		}
	} else if t.InputItem != nil {
		accumulate(t.InputItem.FileSizeBytes, t.InputItem.MediaDurationSec, t.InputItem.FrameCount, t.InputItem.FPS)
	}

	if totalSize > 0 {
		t.FileSizeBytes = totalSize
	}
	if totalDuration > 0 {
		t.MediaDurationSec = roundMediaFloat2(totalDuration)
	}
	if totalFrames > 0 {
		t.FrameCount = totalFrames
	}
	if fpsKnown && fpsUniform {
		t.FPS = roundMediaFloat2(commonFPS)
	} else if hasMultiItems && !fpsUniform {
		t.FPS = 0
	}
}

func applyProbeResultsToManagedTask(t *ManagedTask, probed []MediaProbeItem) bool {
	if t == nil || len(probed) == 0 {
		return false
	}
	byPath := make(map[string]MediaProbeItem, len(probed))
	byBase := make(map[string]MediaProbeItem, len(probed))
	for _, it := range probed {
		cleanP := strings.TrimSpace(it.Path)
		if cleanP == "" || !probeItemHasData(it) {
			continue
		}
		byPath[cleanP] = it
		byBase[path.Base(cleanP)] = it
	}
	if len(byPath) == 0 {
		return false
	}

	changed := false
	src := strings.ToLower(strings.TrimSpace(t.InputSource))
	switch src {
	case "shared_path", "remote":
		var matched MediaProbeItem
		var ok bool
		if t.InputItem != nil {
			p := strings.TrimSpace(t.InputItem.Path)
			matched, ok = byPath[p]
			if !ok {
				matched, ok = byBase[path.Base(p)]
			}
		}
		if !ok {
			matched = probed[0]
			ok = probeItemHasData(matched)
		}
		if ok {
			if t.InputItem != nil {
				if matched.FileSizeBytes > 0 && t.InputItem.FileSizeBytes <= 0 {
					t.InputItem.FileSizeBytes = matched.FileSizeBytes
					changed = true
				}
				if matched.MediaDurationSec > 0 && t.InputItem.MediaDurationSec <= 0 {
					t.InputItem.MediaDurationSec = roundMediaFloat2(matched.MediaDurationSec)
					changed = true
				}
				if matched.FrameCount > 0 && t.InputItem.FrameCount <= 0 {
					t.InputItem.FrameCount = matched.FrameCount
					changed = true
				}
				if matched.FPS > 0 && t.InputItem.FPS <= 0 {
					t.InputItem.FPS = roundMediaFloat2(matched.FPS)
					changed = true
				}
			}
			if matched.FileSizeBytes > 0 && t.FileSizeBytes <= 0 {
				t.FileSizeBytes = matched.FileSizeBytes
				changed = true
			}
			if matched.MediaDurationSec > 0 && t.MediaDurationSec <= 0 {
				t.MediaDurationSec = roundMediaFloat2(matched.MediaDurationSec)
				changed = true
			}
			if matched.FrameCount > 0 && t.FrameCount <= 0 {
				t.FrameCount = matched.FrameCount
				changed = true
			}
			if matched.FPS > 0 && t.FPS <= 0 {
				t.FPS = roundMediaFloat2(matched.FPS)
				changed = true
			}
		}

	case "batch":
		for i := range t.InputItems {
			p := strings.TrimSpace(t.InputItems[i].Path)
			if p == "" {
				continue
			}
			matched, ok := byPath[p]
			if !ok {
				matched, ok = byBase[path.Base(p)]
			}
			if !ok {
				continue
			}
			if matched.FileSizeBytes > 0 && t.InputItems[i].FileSizeBytes <= 0 {
				t.InputItems[i].FileSizeBytes = matched.FileSizeBytes
				changed = true
			}
			if matched.MediaDurationSec > 0 && t.InputItems[i].MediaDurationSec <= 0 {
				t.InputItems[i].MediaDurationSec = roundMediaFloat2(matched.MediaDurationSec)
				changed = true
			}
			if matched.FrameCount > 0 && t.InputItems[i].FrameCount <= 0 {
				t.InputItems[i].FrameCount = matched.FrameCount
				changed = true
			}
			if matched.FPS > 0 && t.InputItems[i].FPS <= 0 {
				t.InputItems[i].FPS = roundMediaFloat2(matched.FPS)
				changed = true
			}
		}
		for i := range t.Items {
			p := strings.TrimSpace(t.Items[i].InputPath)
			if p == "" {
				continue
			}
			matched, ok := byPath[p]
			if !ok {
				matched, ok = byBase[path.Base(p)]
			}
			if !ok {
				continue
			}
			if matched.FileSizeBytes > 0 && t.Items[i].FileSizeBytes <= 0 {
				t.Items[i].FileSizeBytes = matched.FileSizeBytes
				changed = true
			}
			if matched.MediaDurationSec > 0 && t.Items[i].MediaDurationSec <= 0 {
				t.Items[i].MediaDurationSec = roundMediaFloat2(matched.MediaDurationSec)
				changed = true
			}
			if matched.FrameCount > 0 && t.Items[i].FrameCount <= 0 {
				t.Items[i].FrameCount = matched.FrameCount
				changed = true
			}
			if matched.FPS > 0 && t.Items[i].FPS <= 0 {
				t.Items[i].FPS = roundMediaFloat2(matched.FPS)
				changed = true
			}
		}
		prevSize, prevDur, prevFrames, prevFPS := t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS
		recomputeManagedTaskMediaTotals(t)
		if t.FileSizeBytes != prevSize || t.MediaDurationSec != prevDur || t.FrameCount != prevFrames || t.FPS != prevFPS {
			changed = true
		}

	case "dir":
		// Keep t.InputItems untouched for dir tasks so execution/dedupe treats it as a directory scan.
		existingByPath := make(map[string]TaskItemStatus, len(t.Items))
		for _, it := range t.Items {
			if k := strings.TrimSpace(it.InputPath); k != "" {
				existingByPath[k] = it
			}
		}
		nextItems := make([]TaskItemStatus, 0, len(probed))
		for idx, item := range probed {
			cleanP := strings.TrimSpace(item.Path)
			if cleanP == "" {
				continue
			}
			if prev, ok := existingByPath[cleanP]; ok {
				prev.Index = idx
				if prev.FileSizeBytes <= 0 && item.FileSizeBytes > 0 {
					prev.FileSizeBytes = item.FileSizeBytes
					changed = true
				}
				if prev.MediaDurationSec <= 0 && item.MediaDurationSec > 0 {
					prev.MediaDurationSec = roundMediaFloat2(item.MediaDurationSec)
					changed = true
				}
				if prev.FrameCount <= 0 && item.FrameCount > 0 {
					prev.FrameCount = item.FrameCount
					changed = true
				}
				if prev.FPS <= 0 && item.FPS > 0 {
					prev.FPS = roundMediaFloat2(item.FPS)
					changed = true
				}
				nextItems = append(nextItems, prev)
			} else {
				nextItems = append(nextItems, TaskItemStatus{
					Index:            idx,
					InputPath:        cleanP,
					FileSizeBytes:    item.FileSizeBytes,
					MediaDurationSec: roundMediaFloat2(item.MediaDurationSec),
					FrameCount:       item.FrameCount,
					FPS:              roundMediaFloat2(item.FPS),
					Stage:            "pending",
					Progress:         0,
				})
				changed = true
			}
		}
		if len(nextItems) > 0 && (len(t.Items) == 0 || changed || len(nextItems) != len(t.Items)) {
			t.Items = nextItems
			if t.TotalItems == 0 || len(nextItems) > t.TotalItems {
				t.TotalItems = len(nextItems)
			}
			changed = true
		}
		prevSize, prevDur, prevFrames, prevFPS := t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS
		recomputeManagedTaskMediaTotals(t)
		if t.FileSizeBytes != prevSize || t.MediaDurationSec != prevDur || t.FrameCount != prevFrames || t.FPS != prevFPS {
			changed = true
		}
	}
	return changed
}

func mergeTaskMediaMetadata(t *ManagedTask, rt TaskStatus) {
	if t == nil {
		return
	}
	if rt.TotalItems > 0 {
		t.TotalItems = rt.TotalItems
		t.CompletedItems = rt.CompletedItems
		t.FailedItems = rt.FailedItems
	} else if t.InputSource != "dir" || len(t.Items) == 0 {
		t.CompletedItems = rt.CompletedItems
		t.FailedItems = rt.FailedItems
	}
	t.CurrentItemIndex = rt.CurrentItemIndex
	t.CurrentItemName = rt.CurrentItemName

	if len(rt.Items) > 0 {
		mergedItems := backfillTaskItemsMedia(t.Items, rt.Items)
		// Also backfill from InputItems (e.g. batch tasks probed while queued)
		if len(t.InputItems) > 0 {
			byPath := make(map[string]TaskInputItem, len(t.InputItems))
			for _, inp := range t.InputItems {
				if k := strings.TrimSpace(inp.Path); k != "" {
					byPath[k] = inp
				}
			}
			for i := range mergedItems {
				var inp TaskInputItem
				var ok bool
				if k := strings.TrimSpace(mergedItems[i].InputPath); k != "" {
					inp, ok = byPath[k]
				}
				if !ok && i < len(t.InputItems) {
					inp = t.InputItems[i]
					ok = true
				}
				if !ok {
					continue
				}
				if mergedItems[i].FileSizeBytes <= 0 && inp.FileSizeBytes > 0 {
					mergedItems[i].FileSizeBytes = inp.FileSizeBytes
				}
				if mergedItems[i].MediaDurationSec <= 0 && inp.MediaDurationSec > 0 {
					mergedItems[i].MediaDurationSec = inp.MediaDurationSec
				}
				if mergedItems[i].FrameCount <= 0 && inp.FrameCount > 0 {
					mergedItems[i].FrameCount = inp.FrameCount
				}
				if mergedItems[i].FPS <= 0 && inp.FPS > 0 {
					mergedItems[i].FPS = inp.FPS
				}
			}
		}
		t.Items = mergedItems
	}

	if rt.FileSizeBytes > 0 {
		t.FileSizeBytes = rt.FileSizeBytes
	}
	if rt.MediaDurationSec > 0 {
		t.MediaDurationSec = roundMediaFloat2(rt.MediaDurationSec)
	}
	if rt.FrameCount > 0 {
		t.FrameCount = rt.FrameCount
	}
	if rt.FPS > 0 {
		t.FPS = roundMediaFloat2(rt.FPS)
	}
	recomputeManagedTaskMediaTotals(t)
	if t.InputItem != nil {
		if t.InputItem.FileSizeBytes <= 0 && t.FileSizeBytes > 0 {
			t.InputItem.FileSizeBytes = t.FileSizeBytes
		}
		if t.InputItem.MediaDurationSec <= 0 && t.MediaDurationSec > 0 {
			t.InputItem.MediaDurationSec = t.MediaDurationSec
		}
		if t.InputItem.FrameCount <= 0 && t.FrameCount > 0 {
			t.InputItem.FrameCount = t.FrameCount
		}
		if t.InputItem.FPS <= 0 && t.FPS > 0 {
			t.InputItem.FPS = t.FPS
		}
	}
}

func (s *Scheduler) probeMediaForManagedTasksAsync(tasks []ManagedTask) {
	if s == nil || s.poolStore == nil || len(tasks) == 0 {
		return
	}
	probeFn := s.probeMediaFn
	if probeFn == nil {
		if s.mgr == nil {
			return
		}
		probeFn = s.mgr.ProbeMedia
	}

	now := time.Now()
	if s.nowFn != nil {
		now = s.nowFn()
	}

	var queued []ManagedTask
	s.mu.Lock()
	if s.mediaProbeInFlight == nil {
		s.mediaProbeInFlight = make(map[string]bool)
	}
	if s.mediaProbeLastAttempt == nil {
		s.mediaProbeLastAttempt = make(map[string]time.Time)
	}
	for _, t := range tasks {
		if !shouldProbeManagedTaskMedia(t) {
			continue
		}
		if s.mediaProbeInFlight[t.ID] {
			continue
		}
		if last, ok := s.mediaProbeLastAttempt[t.ID]; ok && now.Sub(last) < mediaProbeCooldown {
			continue
		}
		s.mediaProbeInFlight[t.ID] = true
		s.mediaProbeLastAttempt[t.ID] = now
		queued = append(queued, cloneManagedTask(t))
	}
	s.mu.Unlock()

	if len(queued) == 0 {
		return
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), mediaProbeTimeout)
		defer cancel()

		candidates := s.EvaluateNodes(ctx)
		sem := make(chan struct{}, mediaProbeConcurrent)
		var wg sync.WaitGroup

		for _, t := range queued {
			taskCopy := t
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					s.mu.Lock()
					delete(s.mediaProbeInFlight, taskCopy.ID)
					s.mu.Unlock()
				}()

				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}

				latest, ok := s.poolStore.Get(taskCopy.ID)
				if !ok || !shouldProbeManagedTaskMedia(latest) {
					return
				}
				paths, dir := probeRequestForManagedTask(latest)
				if len(paths) == 0 && dir == "" {
					return
				}

				nodeKeys := s.selectProbeNodesForTask(latest, candidates)
				if len(nodeKeys) == 0 {
					return
				}

				var probed []MediaProbeItem
				for _, nk := range nodeKeys {
					items, err := probeFn(ctx, nk, paths, dir)
					if err != nil || len(items) == 0 {
						continue
					}
					anyValid := false
					for _, it := range items {
						if probeItemHasData(it) {
							anyValid = true
							break
						}
					}
					if anyValid || len(paths) == 0 {
						probed = items
						break
					}
				}
				if len(probed) == 0 {
					return
				}

				didUpdate := false
				s.poolStore.UpdateIfExists(latest.ID, func(cur *ManagedTask) bool {
					if applyProbeResultsToManagedTask(cur, probed) {
						didUpdate = true
						return true
					}
					return false
				})
				if didUpdate {
					s.emitSnapshot(true)
				}
			}()
		}
		wg.Wait()
	}()
}

// probeStandaloneDirTaskAsync enriches waiting standalone node directory tasks with video sizes, durations, frame counts, and FPS.
func (m *Manager) probeStandaloneDirTaskAsync(session string, task *TaskStatus) {
	if m == nil || m.taskStore == nil || task == nil {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(task.InputSource), "dir") || strings.TrimSpace(task.InputDir) == "" {
		return
	}
	if len(task.Items) > 0 && task.FileSizeBytes > 0 && task.MediaDurationSec > 0 && task.FrameCount > 0 {
		return
	}
	taskID := task.ID
	inDir := task.InputDir
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		items, err := m.ProbeMedia(ctx, session, nil, inDir)
		if err != nil || len(items) == 0 {
			return
		}
		cur, ok := m.taskStore.Get(session, taskID)
		if !ok {
			return
		}
		if len(cur.Items) == 0 {
			cur.Items = make([]TaskItemStatus, 0, len(items))
			for idx, it := range items {
				cur.Items = append(cur.Items, TaskItemStatus{
					Index:            idx,
					InputPath:        it.Path,
					FileSizeBytes:    it.FileSizeBytes,
					MediaDurationSec: roundMediaFloat2(it.MediaDurationSec),
					FrameCount:       it.FrameCount,
					FPS:              roundMediaFloat2(it.FPS),
					Stage:            "pending",
				})
			}
			cur.TotalItems = len(cur.Items)
		} else {
			byPath := make(map[string]MediaProbeItem, len(items))
			for _, it := range items {
				byPath[strings.TrimSpace(it.Path)] = it
			}
			for i := range cur.Items {
				if p, exists := byPath[strings.TrimSpace(cur.Items[i].InputPath)]; exists {
					if cur.Items[i].FileSizeBytes <= 0 && p.FileSizeBytes > 0 {
						cur.Items[i].FileSizeBytes = p.FileSizeBytes
					}
					if cur.Items[i].MediaDurationSec <= 0 && p.MediaDurationSec > 0 {
						cur.Items[i].MediaDurationSec = roundMediaFloat2(p.MediaDurationSec)
					}
					if cur.Items[i].FrameCount <= 0 && p.FrameCount > 0 {
						cur.Items[i].FrameCount = p.FrameCount
					}
					if cur.Items[i].FPS <= 0 && p.FPS > 0 {
						cur.Items[i].FPS = roundMediaFloat2(p.FPS)
					}
				}
			}
		}
		var totalSize, totalFrames int64
		var totalDuration, commonFPS float64
		fpsKnown := false
		fpsUniform := true
		for _, it := range cur.Items {
			totalSize += it.FileSizeBytes
			totalDuration += it.MediaDurationSec
			totalFrames += it.FrameCount
			if it.FPS > 0 {
				if !fpsKnown {
					commonFPS = it.FPS
					fpsKnown = true
				} else if math.Abs(it.FPS-commonFPS) > 0.01 {
					fpsUniform = false
				}
			}
		}
		if totalSize > 0 {
			cur.FileSizeBytes = totalSize
		}
		if totalDuration > 0 {
			cur.MediaDurationSec = roundMediaFloat2(totalDuration)
		}
		if totalFrames > 0 {
			cur.FrameCount = totalFrames
		}
		if fpsKnown && fpsUniform {
			cur.FPS = roundMediaFloat2(commonFPS)
		} else if !fpsUniform {
			cur.FPS = 0
		}
		m.taskStore.Upsert(cur)
	}()
}
