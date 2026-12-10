package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseFFprobeMediaMetaJSON(t *testing.T) {
	t.Run("explicit nb_frames, duration, resolution, and format bitrate", func(t *testing.T) {
		raw := []byte(`{
			"streams": [{
				"nb_frames": "107892",
				"avg_frame_rate": "30000/1001",
				"r_frame_rate": "30000/1001",
				"duration": "3600.00",
				"width": 1920,
				"height": 1080,
				"bit_rate": "2400000"
			}],
			"format": {"duration": "3600.00", "bit_rate": "2540000"}
		}`)
		meta := parseFFprobeMediaMetaJSON(raw)
		if meta.FrameCount != 107892 || meta.DurationSec != 3600 || meta.FPS != 29.97 ||
			meta.Width != 1920 || meta.Height != 1080 || meta.BitrateBps != 2540000 {
			t.Fatalf("unexpected parse result: %+v", meta)
		}
	})

	t.Run("missing nb_frames falls back to format duration, stream bitrate and r_frame_rate", func(t *testing.T) {
		raw := []byte(`{
			"streams": [{
				"nb_frames": "N/A",
				"avg_frame_rate": "0/0",
				"r_frame_rate": "60000/1001",
				"duration": "N/A",
				"width": 3840,
				"height": 2160,
				"bit_rate": "12000000"
			}],
			"format": {"duration": "10.01"}
		}`)
		meta := parseFFprobeMediaMetaJSON(raw)
		if meta.FrameCount != 600 || meta.DurationSec != 10.01 || meta.FPS != 59.94 ||
			meta.Width != 3840 || meta.Height != 2160 || meta.BitrateBps != 12000000 {
			t.Fatalf("unexpected fallback result: %+v", meta)
		}
	})

	t.Run("missing duration derives duration from nb_frames and fps", func(t *testing.T) {
		raw := []byte(`{
			"streams": [{
				"nb_frames": "2400",
				"avg_frame_rate": "24/1"
			}]
		}`)
		meta := parseFFprobeMediaMetaJSON(raw)
		if meta.FrameCount != 2400 || meta.DurationSec != 100 || meta.FPS != 24 {
			t.Fatalf("unexpected derived duration: %+v", meta)
		}
	})
}

func TestCollectProbeTargetsAndScanDirItemsMediaMeta(t *testing.T) {
	tmp := t.TempDir()
	inDir := filepath.Join(tmp, "inputs")
	outDir := filepath.Join(tmp, "outputs")
	if err := os.MkdirAll(inDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	mp4Path := filepath.Join(inDir, "a_clip.mp4")
	mkvPath := filepath.Join(inDir, "b_clip.mkv")
	txtPath := filepath.Join(inDir, "notes.txt")
	for _, p := range []string{mp4Path, mkvPath, txtPath} {
		if err := os.WriteFile(p, []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	targets, err := collectProbeTargetPaths(ProbeMediaRequest{Dir: inDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0] != mp4Path || targets[1] != mkvPath {
		t.Fatalf("unexpected targets: %+v", targets)
	}

	origProbe := probeVideoMediaFn
	probeVideoMediaFn = func(_ context.Context, p, _ string) MediaProbeItem {
		switch p {
		case mp4Path:
			return MediaProbeItem{Path: p, FileSizeBytes: 15000000, MediaDurationSec: 120.0, FrameCount: 2880, FPS: 24, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 1000000}
		case mkvPath:
			return MediaProbeItem{Path: p, FileSizeBytes: 15000000, MediaDurationSec: 60.0, FrameCount: 1440, FPS: 24, VideoWidth: 1920, VideoHeight: 1080, BitrateBps: 2000000}
		default:
			return MediaProbeItem{Path: p}
		}
	}
	defer func() { probeVideoMediaFn = origProbe }()

	st := &TaskStatus{
		ID:          "task_dir_probe",
		InputSource: "dir",
		InputDir:    inDir,
		Stage:       "processing",
	}
	stPath := filepath.Join(tmp, "status.json")
	scanDirItems(st, inDir, outDir, "{original}_out.mp4", "mp4", stPath)

	if st.TotalItems != 2 || len(st.Items) != 2 {
		t.Fatalf("expected 2 scanned items, got total=%d len=%d", st.TotalItems, len(st.Items))
	}
	if st.Items[0].FileSizeBytes != 15000000 || st.Items[0].VideoWidth != 1920 || st.Items[0].VideoHeight != 1080 || st.Items[0].BitrateBps != 1000000 {
		t.Fatalf("unexpected item[0] media info: %+v", st.Items[0])
	}
	wantBitrate := int64(1333333)
	if st.FileSizeBytes != 30000000 || st.MediaDurationSec != 180.0 || st.FrameCount != 4320 || st.FPS != 24 ||
		st.VideoWidth != 1920 || st.VideoHeight != 1080 || st.BitrateBps != wantBitrate {
		t.Fatalf("unexpected task aggregate media info: %+v", st)
	}

	// OutputMediaInfo conversion and aggregation
	outMP4 := filepath.Join(outDir, "a_clip_out.mp4")
	if err := os.WriteFile(outMP4, []byte("encoded"), 0o644); err != nil {
		t.Fatal(err)
	}
	st.Items[0].OutputMedia = mediaProbeItemToOutputMedia(MediaProbeItem{
		Path: outMP4, FileSizeBytes: 24000000, MediaDurationSec: 120.0, FrameCount: 2880, FPS: 24, VideoWidth: 3840, VideoHeight: 2160, BitrateBps: 1600000,
	})
	st.Items[1].OutputMedia = mediaProbeItemToOutputMedia(MediaProbeItem{
		Path: filepath.Join(outDir, "b_clip_out.mp4"), FileSizeBytes: 24000000, MediaDurationSec: 60.0, FrameCount: 1440, FPS: 24, VideoWidth: 3840, VideoHeight: 2160, BitrateBps: 3200000,
	})
	aggregateTaskOutputMediaTotals(st)
	if st.OutputMedia == nil || st.OutputMedia.FileSizeBytes != 48000000 || st.OutputMedia.VideoWidth != 3840 || st.OutputMedia.VideoHeight != 2160 {
		t.Fatalf("unexpected aggregated OutputMedia: %+v", st.OutputMedia)
	}
}
