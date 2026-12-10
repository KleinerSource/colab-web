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
	probeMediaSentinel       = "__COLAB_WEB_JASNA_MEDIA_PROBE__"
	mediaProbeCooldown       = 45 * time.Second
	mediaProbePerTaskTimeout = 60 * time.Second
	mediaProbeConcurrent     = 3
)

// ProbeMediaRequest matches the colab-worker probe-media stdin schema.
type ProbeMediaRequest struct {
	Paths     []string `json:"paths,omitempty"`
	Dir       string   `json:"dir,omitempty"`
	JasnaRoot string   `json:"jasna_root,omitempty"`
}

// MediaProbeItem describes probed size, duration, frame count, FPS, resolution, and bitrate for a single video path.
type MediaProbeItem struct {
	Path             string  `json:"path"`
	FileSizeBytes    int64   `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64 `json:"media_duration_sec,omitempty"`
	FrameCount       int64   `json:"frame_count,omitempty"`
	FPS              float64 `json:"fps,omitempty"`
	VideoWidth       int     `json:"video_width,omitempty"`
	VideoHeight      int     `json:"video_height,omitempty"`
	BitrateBps       int64   `json:"bitrate_bps,omitempty"`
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
        vw = 0
        vh = 0
        br = 0
        try:
            res = subprocess.run(
                [ffprobe_bin, "-v", "error", "-select_streams", "v:0",
                 "-show_entries", "stream=nb_frames,avg_frame_rate,r_frame_rate,duration,width,height,bit_rate:format=duration,bit_rate",
                 "-of", "json", resolved],
                capture_output=True, text=True, timeout=15
            )
            if res.returncode == 0 and res.stdout:
                data = json.loads(res.stdout)
                fmt = data.get("format") or {}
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
                    for d_raw in (s0.get("duration"), fmt.get("duration")):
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
                    try:
                        w_val = int(s0.get("width") or 0)
                        h_val = int(s0.get("height") or 0)
                        if w_val > 0 and h_val > 0:
                            vw, vh = w_val, h_val
                    except Exception:
                        pass
                    for b_raw in (fmt.get("bit_rate"), s0.get("bit_rate")):
                        bs = str(b_raw or "").strip()
                        if bs and bs.upper() != "N/A":
                            try:
                                bv = int(float(bs))
                                if bv > 0:
                                    br = bv
                                    break
                            except Exception:
                                pass
                    if fc <= 0 and dur > 0 and fps > 0:
                        fc = int(round(dur * fps))
                    if dur <= 0 and fc > 0 and fps > 0:
                        dur = float(fc) / fps
        except Exception:
            pass
        if br <= 0 and dur > 0 and item.get("file_size_bytes", 0) > 0:
            try:
                br = int(round(float(item["file_size_bytes"]) * 8.0 / dur))
            except Exception:
                pass
        if dur > 0:
            item["media_duration_sec"] = round(dur, 2)
        if fc > 0:
            item["frame_count"] = fc
        if fps > 0:
            item["fps"] = round(fps, 2)
        if vw > 0 and vh > 0:
            item["video_width"] = vw
            item["video_height"] = vh
        if br > 0:
            item["bitrate_bps"] = br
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

func probeItemsMissingExtendedMeta(items []MediaProbeItem) bool {
	if len(items) == 0 {
		return false
	}
	hasValidFile := false
	for _, it := range items {
		if strings.TrimSpace(it.Error) != "" || it.FileSizeBytes <= 0 {
			continue
		}
		hasValidFile = true
		if (it.VideoWidth > 0 && it.VideoHeight > 0) || it.BitrateBps > 0 {
			return false
		}
	}
	return hasValidFile
}

// ProbeMedia queries a node for video file sizes, durations, frame counts, FPS, resolution, and bitrate.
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

	var workerItems []MediaProbeItem
	res, err := m.execWorker(ctx, session, []string{"probe-media"}, req, 60)
	if err == nil {
		if items, ok := parseProbeMediaStdout(res.Stdout); ok {
			if !probeItemsMissingExtendedMeta(items) {
				return items, nil
			}
			workerItems = items
		}
	}

	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "unknown subcommand") {
		if items, ok := parseProbeMediaStdout(res.Stdout); ok {
			if !probeItemsMissingExtendedMeta(items) {
				return items, nil
			}
			workerItems = items
		} else {
			return nil, err
		}
	}

	// Fallback for nodes running an older colab-worker binary without probe-media or extended metadata fields
	payloadBytes, mErr := json.Marshal(req)
	if mErr != nil {
		if len(workerItems) > 0 {
			return workerItems, nil
		}
		return nil, mErr
	}
	fbCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	stdout, _, shErr := m.execRemoteShell(fbCtx, session, pyFallbackProbeMediaScript, strings.NewReader(string(payloadBytes)))
	if items, ok := parseProbeMediaStdout(stdout); ok {
		for _, it := range items {
			if probeItemHasData(it) {
				return items, nil
			}
		}
		if len(workerItems) == 0 {
			return items, nil
		}
	}
	if len(workerItems) > 0 {
		return workerItems, nil
	}
	if shErr != nil {
		return nil, shErr
	}
	return nil, errors.New("媒体信息探测未返回有效结果")
}

func taskMediaIncomplete(sizeBytes int64, durationSec float64, frameCount int64, fps float64, width int, height int, bitrateBps int64) bool {
	return sizeBytes <= 0 || durationSec <= 0 || frameCount <= 0 || fps <= 0 || width <= 0 || height <= 0 || bitrateBps <= 0
}

func outputMediaIncomplete(om *OutputMediaInfo) bool {
	if om == nil {
		return true
	}
	return taskMediaIncomplete(om.FileSizeBytes, om.MediaDurationSec, om.FrameCount, om.FPS, om.VideoWidth, om.VideoHeight, om.BitrateBps)
}

func probeItemHasData(it MediaProbeItem) bool {
	return it.FileSizeBytes > 0 || it.MediaDurationSec > 0 || it.FrameCount > 0 || it.FPS > 0 || (it.VideoWidth > 0 && it.VideoHeight > 0) || it.BitrateBps > 0
}

func hasProbeablePathPrefix(p string) bool {
	p = strings.TrimSpace(p)
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~/")
}

func mediaProbeItemToOutputMedia(it MediaProbeItem) *OutputMediaInfo {
	if !probeItemHasData(it) {
		return nil
	}
	om := &OutputMediaInfo{
		FileSizeBytes:    it.FileSizeBytes,
		MediaDurationSec: roundMediaFloat2(it.MediaDurationSec),
		FrameCount:       it.FrameCount,
		FPS:              roundMediaFloat2(it.FPS),
		BitrateBps:       it.BitrateBps,
	}
	if it.VideoWidth > 0 && it.VideoHeight > 0 {
		om.VideoWidth = it.VideoWidth
		om.VideoHeight = it.VideoHeight
	}
	return om
}

func shouldProbeSourceMedia(t ManagedTask) bool {
	src := strings.ToLower(strings.TrimSpace(t.InputSource))
	switch src {
	case "shared_path", "remote":
		if isManagedTerminalState(t.State) {
			if t.InputItem == nil || !hasProbeablePathPrefix(t.InputItem.Path) {
				return false
			}
		}
		if taskMediaIncomplete(t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS, t.VideoWidth, t.VideoHeight, t.BitrateBps) {
			return true
		}
		if t.InputItem != nil && taskMediaIncomplete(t.InputItem.FileSizeBytes, t.InputItem.MediaDurationSec, t.InputItem.FrameCount, t.InputItem.FPS, t.InputItem.VideoWidth, t.InputItem.VideoHeight, t.InputItem.BitrateBps) {
			return true
		}
		return false
	case "batch":
		for _, it := range t.InputItems {
			itSrc := strings.ToLower(strings.TrimSpace(it.Source))
			if itSrc == "remote" || itSrc == "shared_path" {
				if isManagedTerminalState(t.State) && !hasProbeablePathPrefix(it.Path) {
					continue
				}
				if taskMediaIncomplete(it.FileSizeBytes, it.MediaDurationSec, it.FrameCount, it.FPS, it.VideoWidth, it.VideoHeight, it.BitrateBps) {
					return true
				}
			}
		}
		return false
	case "dir":
		if !hasProbeablePathPrefix(t.InputDir) {
			return false
		}
		if len(t.Items) == 0 {
			return true
		}
		if taskMediaIncomplete(t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS, t.VideoWidth, t.VideoHeight, t.BitrateBps) {
			return true
		}
		for _, it := range t.Items {
			if taskMediaIncomplete(it.FileSizeBytes, it.MediaDurationSec, it.FrameCount, it.FPS, it.VideoWidth, it.VideoHeight, it.BitrateBps) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func outputProbePathsForManagedTask(t ManagedTask) []string {
	seen := make(map[string]struct{})
	var paths []string
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if !hasProbeablePathPrefix(p) {
			return
		}
		if _, exists := seen[p]; exists {
			return
		}
		seen[p] = struct{}{}
		paths = append(paths, p)
	}
	if len(t.Items) > 0 {
		for _, it := range t.Items {
			if !outputMediaIncomplete(it.OutputMedia) {
				continue
			}
			addPath(it.RemotePath)
			addPath(it.OutputPath)
		}
	}
	if len(paths) == 0 && outputMediaIncomplete(t.OutputMedia) {
		addPath(t.RemotePath)
		addPath(t.OutputPath)
	}
	return paths
}

func shouldProbeManagedTaskMedia(t ManagedTask) bool {
	if isManagedTerminalState(t.State) {
		return false
	}
	return shouldProbeSourceMedia(t)
}

func taskHasDriveSharedPath(t ManagedTask) bool {
	if t.InputItem != nil && strings.HasPrefix(strings.TrimSpace(t.InputItem.Path), "/content/drive/") {
		return true
	}
	if strings.HasPrefix(strings.TrimSpace(t.RemotePath), "/content/drive/") {
		return true
	}
	for _, it := range t.InputItems {
		if strings.HasPrefix(strings.TrimSpace(it.Path), "/content/drive/") {
			return true
		}
	}
	for _, it := range t.Items {
		if strings.HasPrefix(strings.TrimSpace(it.RemotePath), "/content/drive/") {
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

	if taskUsesNodeLocalInput(t) && !strings.HasPrefix(strings.TrimSpace(t.RemotePath), "/content/drive/") {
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

type mediaMetricSnapshot struct {
	FileSizeBytes    int64
	MediaDurationSec float64
	FrameCount       int64
	FPS              float64
	VideoWidth       int
	VideoHeight      int
	BitrateBps       int64
}

func aggregateMediaSnapshots(items []mediaMetricSnapshot, hasMulti bool) (agg mediaMetricSnapshot, mixedFPS bool, mixedRes bool) {
	var totalSize int64
	var totalDuration float64
	var totalFrames int64
	var commonFPS float64
	fpsKnown := false
	fpsUniform := true
	var commonW, commonH int
	resKnown := false
	resUniform := true
	var bitrateWeightedSum, bitrateDurWeight float64
	var bitrateSimpleSum int64
	var bitrateCount int

	for _, it := range items {
		if it.FileSizeBytes > 0 {
			totalSize += it.FileSizeBytes
		}
		if it.MediaDurationSec > 0 {
			totalDuration += it.MediaDurationSec
		}
		if it.FrameCount > 0 {
			totalFrames += it.FrameCount
		}
		if it.FPS > 0 {
			if !fpsKnown {
				commonFPS = it.FPS
				fpsKnown = true
			} else if math.Abs(it.FPS-commonFPS) > 0.01 {
				fpsUniform = false
			}
		}
		if it.VideoWidth > 0 && it.VideoHeight > 0 {
			if !resKnown {
				commonW, commonH = it.VideoWidth, it.VideoHeight
				resKnown = true
			} else if it.VideoWidth != commonW || it.VideoHeight != commonH {
				resUniform = false
			}
		}
		if it.BitrateBps > 0 {
			if it.MediaDurationSec > 0 {
				bitrateWeightedSum += float64(it.BitrateBps) * it.MediaDurationSec
				bitrateDurWeight += it.MediaDurationSec
			}
			bitrateSimpleSum += it.BitrateBps
			bitrateCount++
		}
	}

	agg.FileSizeBytes = totalSize
	if totalDuration > 0 {
		agg.MediaDurationSec = roundMediaFloat2(totalDuration)
	}
	agg.FrameCount = totalFrames
	if fpsKnown && fpsUniform {
		agg.FPS = roundMediaFloat2(commonFPS)
	} else if hasMulti && !fpsUniform {
		mixedFPS = true
	}
	if resKnown && resUniform {
		agg.VideoWidth = commonW
		agg.VideoHeight = commonH
	} else if hasMulti && !resUniform {
		mixedRes = true
	}
	if bitrateDurWeight > 0 {
		agg.BitrateBps = int64(math.Round(bitrateWeightedSum / bitrateDurWeight))
	} else if bitrateCount > 0 {
		agg.BitrateBps = bitrateSimpleSum / int64(bitrateCount)
	} else if totalDuration > 0 && totalSize > 0 {
		agg.BitrateBps = int64(math.Round(float64(totalSize) * 8.0 / totalDuration))
	}
	return agg, mixedFPS, mixedRes
}

func recomputeManagedTaskMediaTotals(t *ManagedTask) {
	if t == nil {
		return
	}
	hasMultiItems := len(t.Items) > 0 || len(t.InputItems) > 0
	var snaps []mediaMetricSnapshot
	if len(t.Items) > 0 {
		snaps = make([]mediaMetricSnapshot, 0, len(t.Items))
		for _, it := range t.Items {
			snaps = append(snaps, mediaMetricSnapshot{
				FileSizeBytes:    it.FileSizeBytes,
				MediaDurationSec: it.MediaDurationSec,
				FrameCount:       it.FrameCount,
				FPS:              it.FPS,
				VideoWidth:       it.VideoWidth,
				VideoHeight:      it.VideoHeight,
				BitrateBps:       it.BitrateBps,
			})
		}
	} else if len(t.InputItems) > 0 {
		snaps = make([]mediaMetricSnapshot, 0, len(t.InputItems))
		for _, it := range t.InputItems {
			snaps = append(snaps, mediaMetricSnapshot{
				FileSizeBytes:    it.FileSizeBytes,
				MediaDurationSec: it.MediaDurationSec,
				FrameCount:       it.FrameCount,
				FPS:              it.FPS,
				VideoWidth:       it.VideoWidth,
				VideoHeight:      it.VideoHeight,
				BitrateBps:       it.BitrateBps,
			})
		}
	} else if t.InputItem != nil {
		snaps = []mediaMetricSnapshot{{
			FileSizeBytes:    t.InputItem.FileSizeBytes,
			MediaDurationSec: t.InputItem.MediaDurationSec,
			FrameCount:       t.InputItem.FrameCount,
			FPS:              t.InputItem.FPS,
			VideoWidth:       t.InputItem.VideoWidth,
			VideoHeight:      t.InputItem.VideoHeight,
			BitrateBps:       t.InputItem.BitrateBps,
		}}
	}

	agg, mixedFPS, mixedRes := aggregateMediaSnapshots(snaps, hasMultiItems)
	if agg.FileSizeBytes > 0 {
		t.FileSizeBytes = agg.FileSizeBytes
	}
	if agg.MediaDurationSec > 0 {
		t.MediaDurationSec = agg.MediaDurationSec
	}
	if agg.FrameCount > 0 {
		t.FrameCount = agg.FrameCount
	}
	if agg.FPS > 0 {
		t.FPS = agg.FPS
	} else if mixedFPS {
		t.FPS = 0
	}
	if agg.VideoWidth > 0 && agg.VideoHeight > 0 {
		t.VideoWidth = agg.VideoWidth
		t.VideoHeight = agg.VideoHeight
	} else if mixedRes {
		t.VideoWidth = 0
		t.VideoHeight = 0
	}
	if agg.BitrateBps > 0 {
		t.BitrateBps = agg.BitrateBps
	}
}

func recomputeManagedTaskOutputMediaTotals(t *ManagedTask) {
	if t == nil || len(t.Items) == 0 {
		return
	}
	snaps := make([]mediaMetricSnapshot, 0, len(t.Items))
	for _, it := range t.Items {
		if it.OutputMedia == nil {
			continue
		}
		snaps = append(snaps, mediaMetricSnapshot{
			FileSizeBytes:    it.OutputMedia.FileSizeBytes,
			MediaDurationSec: it.OutputMedia.MediaDurationSec,
			FrameCount:       it.OutputMedia.FrameCount,
			FPS:              it.OutputMedia.FPS,
			VideoWidth:       it.OutputMedia.VideoWidth,
			VideoHeight:      it.OutputMedia.VideoHeight,
			BitrateBps:       it.OutputMedia.BitrateBps,
		})
	}
	if len(snaps) == 0 {
		return
	}
	agg, mixedFPS, mixedRes := aggregateMediaSnapshots(snaps, len(t.Items) > 1)
	if t.OutputMedia == nil {
		t.OutputMedia = &OutputMediaInfo{}
	}
	if agg.FileSizeBytes > 0 {
		t.OutputMedia.FileSizeBytes = agg.FileSizeBytes
	}
	if agg.MediaDurationSec > 0 {
		t.OutputMedia.MediaDurationSec = agg.MediaDurationSec
	}
	if agg.FrameCount > 0 {
		t.OutputMedia.FrameCount = agg.FrameCount
	}
	if agg.FPS > 0 {
		t.OutputMedia.FPS = agg.FPS
	} else if mixedFPS {
		t.OutputMedia.FPS = 0
	}
	if agg.VideoWidth > 0 && agg.VideoHeight > 0 {
		t.OutputMedia.VideoWidth = agg.VideoWidth
		t.OutputMedia.VideoHeight = agg.VideoHeight
	} else if mixedRes {
		t.OutputMedia.VideoWidth = 0
		t.OutputMedia.VideoHeight = 0
	}
	if agg.BitrateBps > 0 {
		t.OutputMedia.BitrateBps = agg.BitrateBps
	}
}

func applyProbeItemToMediaFields(
	matched MediaProbeItem,
	fileSize *int64,
	durSec *float64,
	frameCount *int64,
	fps *float64,
	width *int,
	height *int,
	bitrateBps *int64,
) bool {
	changed := false
	if matched.FileSizeBytes > 0 && *fileSize <= 0 {
		*fileSize = matched.FileSizeBytes
		changed = true
	}
	if matched.MediaDurationSec > 0 && *durSec <= 0 {
		*durSec = roundMediaFloat2(matched.MediaDurationSec)
		changed = true
	}
	if matched.FrameCount > 0 && *frameCount <= 0 {
		*frameCount = matched.FrameCount
		changed = true
	}
	if matched.FPS > 0 && *fps <= 0 {
		*fps = roundMediaFloat2(matched.FPS)
		changed = true
	}
	if matched.VideoWidth > 0 && matched.VideoHeight > 0 && (*width <= 0 || *height <= 0) {
		*width = matched.VideoWidth
		*height = matched.VideoHeight
		changed = true
	}
	if matched.BitrateBps > 0 && *bitrateBps <= 0 {
		*bitrateBps = matched.BitrateBps
		changed = true
	}
	return changed
}

func applyProbeItemToOutputMedia(dst **OutputMediaInfo, matched MediaProbeItem) bool {
	if !probeItemHasData(matched) {
		return false
	}
	if *dst == nil {
		*dst = &OutputMediaInfo{}
	}
	return applyProbeItemToMediaFields(
		matched,
		&(*dst).FileSizeBytes,
		&(*dst).MediaDurationSec,
		&(*dst).FrameCount,
		&(*dst).FPS,
		&(*dst).VideoWidth,
		&(*dst).VideoHeight,
		&(*dst).BitrateBps,
	)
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
				if applyProbeItemToMediaFields(matched, &t.InputItem.FileSizeBytes, &t.InputItem.MediaDurationSec, &t.InputItem.FrameCount, &t.InputItem.FPS, &t.InputItem.VideoWidth, &t.InputItem.VideoHeight, &t.InputItem.BitrateBps) {
					changed = true
				}
			}
			if applyProbeItemToMediaFields(matched, &t.FileSizeBytes, &t.MediaDurationSec, &t.FrameCount, &t.FPS, &t.VideoWidth, &t.VideoHeight, &t.BitrateBps) {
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
			if applyProbeItemToMediaFields(matched, &t.InputItems[i].FileSizeBytes, &t.InputItems[i].MediaDurationSec, &t.InputItems[i].FrameCount, &t.InputItems[i].FPS, &t.InputItems[i].VideoWidth, &t.InputItems[i].VideoHeight, &t.InputItems[i].BitrateBps) {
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
			if applyProbeItemToMediaFields(matched, &t.Items[i].FileSizeBytes, &t.Items[i].MediaDurationSec, &t.Items[i].FrameCount, &t.Items[i].FPS, &t.Items[i].VideoWidth, &t.Items[i].VideoHeight, &t.Items[i].BitrateBps) {
				changed = true
			}
		}
		prevSize, prevDur, prevFrames, prevFPS, prevW, prevH, prevBR := t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS, t.VideoWidth, t.VideoHeight, t.BitrateBps
		recomputeManagedTaskMediaTotals(t)
		if t.FileSizeBytes != prevSize || t.MediaDurationSec != prevDur || t.FrameCount != prevFrames || t.FPS != prevFPS || t.VideoWidth != prevW || t.VideoHeight != prevH || t.BitrateBps != prevBR {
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
				if applyProbeItemToMediaFields(item, &prev.FileSizeBytes, &prev.MediaDurationSec, &prev.FrameCount, &prev.FPS, &prev.VideoWidth, &prev.VideoHeight, &prev.BitrateBps) {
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
					VideoWidth:       item.VideoWidth,
					VideoHeight:      item.VideoHeight,
					BitrateBps:       item.BitrateBps,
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
		prevSize, prevDur, prevFrames, prevFPS, prevW, prevH, prevBR := t.FileSizeBytes, t.MediaDurationSec, t.FrameCount, t.FPS, t.VideoWidth, t.VideoHeight, t.BitrateBps
		recomputeManagedTaskMediaTotals(t)
		if t.FileSizeBytes != prevSize || t.MediaDurationSec != prevDur || t.FrameCount != prevFrames || t.FPS != prevFPS || t.VideoWidth != prevW || t.VideoHeight != prevH || t.BitrateBps != prevBR {
			changed = true
		}
	}
	return changed
}

func applyOutputProbeResultsToManagedTask(t *ManagedTask, probed []MediaProbeItem) bool {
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

	matchCandidates := func(paths ...string) (MediaProbeItem, bool) {
		for _, p := range paths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if m, ok := byPath[p]; ok {
				return m, true
			}
			if m, ok := byBase[path.Base(p)]; ok {
				return m, true
			}
		}
		return MediaProbeItem{}, false
	}

	changed := false
	if len(t.Items) > 0 {
		for i := range t.Items {
			if m, ok := matchCandidates(t.Items[i].RemotePath, t.Items[i].OutputPath); ok {
				if applyProbeItemToOutputMedia(&t.Items[i].OutputMedia, m) {
					changed = true
				}
			}
		}
		before := t.OutputMedia
		var prevSnap OutputMediaInfo
		if before != nil {
			prevSnap = *before
		}
		recomputeManagedTaskOutputMediaTotals(t)
		if t.OutputMedia != nil && (before == nil || *t.OutputMedia != prevSnap) {
			changed = true
		}
		return changed
	}

	m, ok := matchCandidates(t.RemotePath, t.OutputPath)
	if !ok && len(byPath) == 1 {
		for _, only := range byPath {
			m = only
			ok = true
			break
		}
	}
	if ok && applyProbeItemToOutputMedia(&t.OutputMedia, m) {
		changed = true
	}
	return changed
}

func mergeOutputMediaInfo(dst **OutputMediaInfo, src *OutputMediaInfo) {
	if src == nil {
		return
	}
	hasData := src.FileSizeBytes > 0 || src.MediaDurationSec > 0 || src.FrameCount > 0 || src.FPS > 0 || (src.VideoWidth > 0 && src.VideoHeight > 0) || src.BitrateBps > 0
	if !hasData {
		return
	}
	if *dst == nil {
		*dst = &OutputMediaInfo{}
	}
	if src.FileSizeBytes > 0 {
		(*dst).FileSizeBytes = src.FileSizeBytes
	}
	if src.MediaDurationSec > 0 {
		(*dst).MediaDurationSec = roundMediaFloat2(src.MediaDurationSec)
	}
	if src.FrameCount > 0 {
		(*dst).FrameCount = src.FrameCount
	}
	if src.FPS > 0 {
		(*dst).FPS = roundMediaFloat2(src.FPS)
	}
	if src.VideoWidth > 0 && src.VideoHeight > 0 {
		(*dst).VideoWidth = src.VideoWidth
		(*dst).VideoHeight = src.VideoHeight
	}
	if src.BitrateBps > 0 {
		(*dst).BitrateBps = src.BitrateBps
	}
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
				if (mergedItems[i].VideoWidth <= 0 || mergedItems[i].VideoHeight <= 0) && inp.VideoWidth > 0 && inp.VideoHeight > 0 {
					mergedItems[i].VideoWidth = inp.VideoWidth
					mergedItems[i].VideoHeight = inp.VideoHeight
				}
				if mergedItems[i].BitrateBps <= 0 && inp.BitrateBps > 0 {
					mergedItems[i].BitrateBps = inp.BitrateBps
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
	if rt.VideoWidth > 0 && rt.VideoHeight > 0 {
		t.VideoWidth = rt.VideoWidth
		t.VideoHeight = rt.VideoHeight
	}
	if rt.BitrateBps > 0 {
		t.BitrateBps = rt.BitrateBps
	}
	if rt.OutputMedia != nil {
		mergeOutputMediaInfo(&t.OutputMedia, rt.OutputMedia)
	}
	recomputeManagedTaskMediaTotals(t)
	recomputeManagedTaskOutputMediaTotals(t)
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
		if (t.InputItem.VideoWidth <= 0 || t.InputItem.VideoHeight <= 0) && t.VideoWidth > 0 && t.VideoHeight > 0 {
			t.InputItem.VideoWidth = t.VideoWidth
			t.InputItem.VideoHeight = t.VideoHeight
		}
		if t.InputItem.BitrateBps <= 0 && t.BitrateBps > 0 {
			t.InputItem.BitrateBps = t.BitrateBps
		}
	}
}

func probeFirstValidForNodes(
	ctx context.Context,
	probeFn func(ctx context.Context, session string, paths []string, dir string) ([]MediaProbeItem, error),
	nodeKeys []string,
	paths []string,
	dir string,
) []MediaProbeItem {
	if len(paths) == 0 && strings.TrimSpace(dir) == "" {
		return nil
	}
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
			return items
		}
	}
	return nil
}

func (s *Scheduler) newStopBoundContext(timeout time.Duration) (context.Context, func()) {
	var ctx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), timeout)
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}
	doneCh := make(chan struct{})
	if s.stopCh != nil {
		go func() {
			select {
			case <-s.stopCh:
				cancel()
			case <-doneCh:
			}
		}()
	}
	return ctx, func() {
		close(doneCh)
		cancel()
	}
}

func (s *Scheduler) isMediaProbeReadyLocked(t ManagedTask, now time.Time) bool {
	if s.mediaProbeInFlight[t.ID] {
		return false
	}
	if last, ok := s.mediaProbeLastAttempt[t.ID]; ok && now.Sub(last) < mediaProbeCooldown {
		return false
	}
	return true
}

func (s *Scheduler) probeIncompletePoolMediaAsync() {
	if s == nil || s.poolStore == nil {
		return
	}
	all := s.poolStore.List()
	if len(all) == 0 {
		return
	}
	now := time.Now()
	if s.nowFn != nil {
		now = s.nowFn()
	}

	var candidates []ManagedTask
	s.mu.Lock()
	for _, t := range all {
		if !shouldProbeManagedTaskMedia(t) || !s.isMediaProbeReadyLocked(t, now) {
			continue
		}
		candidates = append(candidates, t)
	}
	s.mu.Unlock()

	if len(candidates) > 0 {
		s.probeMediaForManagedTasksAsync(candidates)
	}
}

// probeCompletedTaskOutputAsync performs a one-shot output media probe when an active task
// transitions to StateSucceeded without complete encoded output metadata (e.g. older worker).
func (s *Scheduler) probeCompletedTaskOutputAsync(t ManagedTask) {
	if s == nil || s.poolStore == nil || t.State != StateSucceeded {
		return
	}
	if len(outputProbePathsForManagedTask(t)) == 0 {
		return
	}
	probeFn := s.probeMediaFn
	if probeFn == nil {
		if s.mgr == nil {
			return
		}
		probeFn = s.mgr.ProbeMedia
	}

	s.mu.Lock()
	if s.mediaProbeInFlight == nil {
		s.mediaProbeInFlight = make(map[string]bool)
	}
	if s.mediaProbeInFlight[t.ID] {
		s.mu.Unlock()
		return
	}
	s.mediaProbeInFlight[t.ID] = true
	s.mu.Unlock()

	taskCopy := cloneManagedTask(t)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.mediaProbeInFlight, taskCopy.ID)
			s.mu.Unlock()
		}()

		ctx, cleanup := s.newStopBoundContext(mediaProbePerTaskTimeout)
		defer cleanup()

		latest, ok := s.poolStore.Get(taskCopy.ID)
		if !ok || latest.State != StateSucceeded {
			return
		}
		outPaths := outputProbePathsForManagedTask(latest)
		if len(outPaths) == 0 {
			return
		}

		candidates := s.EvaluateNodes(ctx)
		nodeKeys := s.selectProbeNodesForTask(latest, candidates)
		if len(nodeKeys) == 0 {
			return
		}

		outProbed := probeFirstValidForNodes(ctx, probeFn, nodeKeys, outPaths, "")
		if len(outProbed) == 0 {
			return
		}

		didUpdate := false
		s.poolStore.UpdateIfExists(latest.ID, func(cur *ManagedTask) bool {
			if applyOutputProbeResultsToManagedTask(cur, outProbed) {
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
		if !shouldProbeManagedTaskMedia(t) || !s.isMediaProbeReadyLocked(t, now) {
			continue
		}
		s.mediaProbeInFlight[t.ID] = true
		queued = append(queued, cloneManagedTask(t))
	}
	s.mu.Unlock()

	if len(queued) == 0 {
		return
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		baseCtx, cleanup := s.newStopBoundContext(0)
		defer cleanup()

		candidates := s.EvaluateNodes(baseCtx)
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
				case <-baseCtx.Done():
					return
				}

				latest, ok := s.poolStore.Get(taskCopy.ID)
				if !ok || !shouldProbeManagedTaskMedia(latest) {
					return
				}

				attemptNow := time.Now()
				if s.nowFn != nil {
					attemptNow = s.nowFn()
				}
				s.mu.Lock()
				s.mediaProbeLastAttempt[taskCopy.ID] = attemptNow
				s.mu.Unlock()

				paths, dir := probeRequestForManagedTask(latest)
				if len(paths) == 0 && strings.TrimSpace(dir) == "" {
					return
				}
				nodeKeys := s.selectProbeNodesForTask(latest, candidates)
				if len(nodeKeys) == 0 {
					return
				}

				taskCtx, taskCancel := context.WithTimeout(baseCtx, mediaProbePerTaskTimeout)
				defer taskCancel()

				probed := probeFirstValidForNodes(taskCtx, probeFn, nodeKeys, paths, dir)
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

// probeStandaloneDirTaskAsync enriches waiting standalone node directory tasks with video sizes, durations, frame counts, FPS, resolution, and bitrate.
func (m *Manager) probeStandaloneDirTaskAsync(session string, task *TaskStatus) {
	if m == nil || m.taskStore == nil || task == nil {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(task.InputSource), "dir") || strings.TrimSpace(task.InputDir) == "" {
		return
	}
	if len(task.Items) > 0 && !taskMediaIncomplete(task.FileSizeBytes, task.MediaDurationSec, task.FrameCount, task.FPS, task.VideoWidth, task.VideoHeight, task.BitrateBps) {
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
					VideoWidth:       it.VideoWidth,
					VideoHeight:      it.VideoHeight,
					BitrateBps:       it.BitrateBps,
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
					applyProbeItemToMediaFields(p, &cur.Items[i].FileSizeBytes, &cur.Items[i].MediaDurationSec, &cur.Items[i].FrameCount, &cur.Items[i].FPS, &cur.Items[i].VideoWidth, &cur.Items[i].VideoHeight, &cur.Items[i].BitrateBps)
				}
			}
		}
		snaps := make([]mediaMetricSnapshot, 0, len(cur.Items))
		for _, it := range cur.Items {
			snaps = append(snaps, mediaMetricSnapshot{
				FileSizeBytes:    it.FileSizeBytes,
				MediaDurationSec: it.MediaDurationSec,
				FrameCount:       it.FrameCount,
				FPS:              it.FPS,
				VideoWidth:       it.VideoWidth,
				VideoHeight:      it.VideoHeight,
				BitrateBps:       it.BitrateBps,
			})
		}
		agg, mixedFPS, mixedRes := aggregateMediaSnapshots(snaps, len(cur.Items) > 1)
		if agg.FileSizeBytes > 0 {
			cur.FileSizeBytes = agg.FileSizeBytes
		}
		if agg.MediaDurationSec > 0 {
			cur.MediaDurationSec = agg.MediaDurationSec
		}
		if agg.FrameCount > 0 {
			cur.FrameCount = agg.FrameCount
		}
		if agg.FPS > 0 {
			cur.FPS = agg.FPS
		} else if mixedFPS {
			cur.FPS = 0
		}
		if agg.VideoWidth > 0 && agg.VideoHeight > 0 {
			cur.VideoWidth = agg.VideoWidth
			cur.VideoHeight = agg.VideoHeight
		} else if mixedRes {
			cur.VideoWidth = 0
			cur.VideoHeight = 0
		}
		if agg.BitrateBps > 0 {
			cur.BitrateBps = agg.BitrateBps
		}
		m.taskStore.Upsert(cur)
	}()
}
