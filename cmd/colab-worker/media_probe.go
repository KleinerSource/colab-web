package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const probeMediaSentinel = "__COLAB_WEB_JASNA_MEDIA_PROBE__"

type ProbeMediaRequest struct {
	Paths     []string `json:"paths,omitempty"`
	Dir       string   `json:"dir,omitempty"`
	JasnaRoot string   `json:"jasna_root,omitempty"`
}

type MediaProbeItem struct {
	Path             string  `json:"path"`
	FileSizeBytes    int64   `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64 `json:"media_duration_sec,omitempty"`
	FrameCount       int64   `json:"frame_count,omitempty"`
	FPS              float64 `json:"fps,omitempty"`
	Error            string  `json:"error,omitempty"`
}

type ProbeMediaResponse struct {
	Items []MediaProbeItem `json:"items"`
}

var probeVideoMediaFn = probeVideoMediaFile

func resolveFFprobeBinary(jasnaRoot string) string {
	if p, err := exec.LookPath("ffprobe"); err == nil && strings.TrimSpace(p) != "" {
		return p
	}
	candidates := []string{
		"/usr/bin/ffprobe",
		"/usr/local/bin/ffprobe",
	}
	if root := resolveJasnaRoot(jasnaRoot); root != "" {
		candidates = append(candidates,
			filepath.Join(root, "current", "tools", "ffprobe"),
			filepath.Join(root, "tools", "ffprobe"),
			filepath.Join(root, "ffprobe"),
		)
	}
	for _, c := range candidates {
		if fileExists(c) {
			return c
		}
	}
	return ""
}

func parseRationalFPS(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "N/A") {
		return 0
	}
	if numStr, denStr, ok := strings.Cut(s, "/"); ok {
		num, err1 := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
		den, err2 := strconv.ParseFloat(strings.TrimSpace(denStr), 64)
		if err1 != nil || err2 != nil || den <= 0 {
			return 0
		}
		fps := num / den
		if fps <= 0 || fps > 1000 || math.IsNaN(fps) || math.IsInf(fps, 0) {
			return 0
		}
		return fps
	}
	fps, err := strconv.ParseFloat(s, 64)
	if err != nil || fps <= 0 || fps > 1000 || math.IsNaN(fps) || math.IsInf(fps, 0) {
		return 0
	}
	return fps
}

type ffprobeJSONPayload struct {
	Streams []struct {
		NbFrames     string `json:"nb_frames"`
		AvgFrameRate string `json:"avg_frame_rate"`
		RFrameRate   string `json:"r_frame_rate"`
		Duration     string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

func round2(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func parseFFprobeMediaMetaJSON(data []byte) (frameCount int64, durationSec float64, fps float64) {
	var parsed ffprobeJSONPayload
	if err := json.Unmarshal(data, &parsed); err != nil {
		return 0, 0, 0
	}
	if len(parsed.Streams) == 0 {
		return 0, 0, 0
	}
	st := parsed.Streams[0]
	if rawFrames := strings.TrimSpace(st.NbFrames); rawFrames != "" && !strings.EqualFold(rawFrames, "N/A") {
		if n, err := strconv.ParseInt(rawFrames, 10, 64); err == nil && n > 0 {
			frameCount = n
		}
	}

	rawDuration := 0.0
	if rawDur := strings.TrimSpace(st.Duration); rawDur != "" && !strings.EqualFold(rawDur, "N/A") {
		if d, err := strconv.ParseFloat(rawDur, 64); err == nil && d > 0 && !math.IsNaN(d) && !math.IsInf(d, 0) {
			rawDuration = d
		}
	}
	if rawDuration <= 0 {
		if rawDur := strings.TrimSpace(parsed.Format.Duration); rawDur != "" && !strings.EqualFold(rawDur, "N/A") {
			if d, err := strconv.ParseFloat(rawDur, 64); err == nil && d > 0 && !math.IsNaN(d) && !math.IsInf(d, 0) {
				rawDuration = d
			}
		}
	}

	rawFPS := parseRationalFPS(st.AvgFrameRate)
	if rawFPS <= 0 {
		rawFPS = parseRationalFPS(st.RFrameRate)
	}

	if frameCount <= 0 && rawDuration > 0 && rawFPS > 0 {
		if est := int64(math.Round(rawDuration * rawFPS)); est > 0 {
			frameCount = est
		}
	}
	if rawDuration <= 0 && frameCount > 0 && rawFPS > 0 {
		rawDuration = float64(frameCount) / rawFPS
	}

	return frameCount, round2(rawDuration), round2(rawFPS)
}

func probeVideoMediaFile(ctx context.Context, filePath, jasnaRoot string) MediaProbeItem {
	trimmed := strings.TrimSpace(filePath)
	item := MediaProbeItem{Path: trimmed}
	if trimmed == "" {
		item.Error = "文件路径为空"
		return item
	}
	resolved := expandHomeTilde(trimmed)
	st, err := os.Stat(resolved)
	if err != nil {
		item.Error = err.Error()
		return item
	}
	if st.IsDir() {
		item.Error = "目标路径是目录"
		return item
	}
	item.FileSizeBytes = st.Size()

	ffprobeBin := resolveFFprobeBinary(jasnaRoot)
	if ffprobeBin == "" {
		return item
	}

	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(
		probeCtx,
		ffprobeBin,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=nb_frames,avg_frame_rate,r_frame_rate,duration:format=duration",
		"-of", "json",
		resolved,
	).Output()
	if err == nil {
		fc, dur, fps := parseFFprobeMediaMetaJSON(out)
		item.FrameCount = fc
		item.MediaDurationSec = dur
		item.FPS = fps
	}
	return item
}

func collectProbeTargetPaths(req ProbeMediaRequest) ([]string, error) {
	seen := make(map[string]struct{})
	var targets []string
	addTarget := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		targets = append(targets, p)
	}

	for _, p := range req.Paths {
		addTarget(p)
	}

	if dirRaw := strings.TrimSpace(req.Dir); dirRaw != "" {
		resolvedDir := expandHomeTilde(dirRaw)
		entries, err := os.ReadDir(resolvedDir)
		if err != nil {
			return targets, err
		}
		var files []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if videoExts[strings.ToLower(filepath.Ext(e.Name()))] {
				files = append(files, filepath.Join(resolvedDir, e.Name()))
			}
		}
		sort.Strings(files)
		for _, f := range files {
			addTarget(f)
		}
	}
	return targets, nil
}

func probeMediaPathsConcurrent(ctx context.Context, paths []string, jasnaRoot string) []MediaProbeItem {
	results := make([]MediaProbeItem, len(paths))
	if len(paths) == 0 {
		return results
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		go func(idx int, target string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = MediaProbeItem{Path: target, Error: ctx.Err().Error()}
				return
			}
			results[idx] = probeVideoMediaFn(ctx, target, jasnaRoot)
		}(i, p)
	}
	wg.Wait()
	return results
}

func cmdProbeMedia() error {
	var req ProbeMediaRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return fmt.Errorf("解析媒体探测请求失败: %w", err)
	}
	targets, dirErr := collectProbeTargetPaths(req)
	if len(targets) == 0 && dirErr != nil {
		return dirErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	items := probeMediaPathsConcurrent(ctx, targets, req.JasnaRoot)
	b, _ := json.Marshal(ProbeMediaResponse{Items: items})
	fmt.Println(probeMediaSentinel + string(b))
	return nil
}

func aggregateTaskMediaTotals(st *TaskStatus) {
	if st == nil || len(st.Items) == 0 {
		return
	}
	var totalSize int64
	var totalDuration float64
	var totalFrames int64
	var commonFPS float64
	fpsKnown := false
	fpsUniform := true
	for _, it := range st.Items {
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
	}
	if totalSize > 0 {
		st.FileSizeBytes = totalSize
	}
	if totalDuration > 0 {
		st.MediaDurationSec = round2(totalDuration)
	}
	if totalFrames > 0 {
		st.FrameCount = totalFrames
	}
	if fpsKnown && fpsUniform {
		st.FPS = commonFPS
	} else if !fpsUniform {
		st.FPS = 0
	}
}

func itemNeedsMediaProbe(it TaskItemStatus) bool {
	return it.FileSizeBytes <= 0 || it.MediaDurationSec <= 0 || it.FrameCount <= 0 || it.FPS <= 0
}

func populateTaskMediaInfo(ctx context.Context, st *TaskStatus, jasnaRoot string) {
	if st == nil {
		return
	}
	if len(st.Items) > 0 {
		var toProbe []string
		idxByPath := make(map[string][]int)
		for i := range st.Items {
			if !itemNeedsMediaProbe(st.Items[i]) {
				continue
			}
			p := strings.TrimSpace(st.Items[i].InputPath)
			if p == "" || !fileExists(expandHomeTilde(p)) {
				continue
			}
			if _, ok := idxByPath[p]; !ok {
				toProbe = append(toProbe, p)
			}
			idxByPath[p] = append(idxByPath[p], i)
		}
		if len(toProbe) > 0 {
			res := probeMediaPathsConcurrent(ctx, toProbe, jasnaRoot)
			for _, item := range res {
				for _, idx := range idxByPath[item.Path] {
					if st.Items[idx].FileSizeBytes <= 0 && item.FileSizeBytes > 0 {
						st.Items[idx].FileSizeBytes = item.FileSizeBytes
					}
					if st.Items[idx].MediaDurationSec <= 0 && item.MediaDurationSec > 0 {
						st.Items[idx].MediaDurationSec = item.MediaDurationSec
					}
					if st.Items[idx].FrameCount <= 0 && item.FrameCount > 0 {
						st.Items[idx].FrameCount = item.FrameCount
					}
					if st.Items[idx].FPS <= 0 && item.FPS > 0 {
						st.Items[idx].FPS = item.FPS
					}
				}
			}
		}
		aggregateTaskMediaTotals(st)
		return
	}

	if st.FileSizeBytes > 0 && st.MediaDurationSec > 0 && st.FrameCount > 0 && st.FPS > 0 {
		return
	}
	inPath := strings.TrimSpace(st.InputPath)
	if inPath == "" || !fileExists(expandHomeTilde(inPath)) {
		return
	}
	probed := probeVideoMediaFn(ctx, inPath, jasnaRoot)
	if st.FileSizeBytes <= 0 && probed.FileSizeBytes > 0 {
		st.FileSizeBytes = probed.FileSizeBytes
	}
	if st.MediaDurationSec <= 0 && probed.MediaDurationSec > 0 {
		st.MediaDurationSec = probed.MediaDurationSec
	}
	if st.FrameCount <= 0 && probed.FrameCount > 0 {
		st.FrameCount = probed.FrameCount
	}
	if st.FPS <= 0 && probed.FPS > 0 {
		st.FPS = probed.FPS
	}
}
