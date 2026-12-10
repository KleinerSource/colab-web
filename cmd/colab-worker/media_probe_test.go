package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseFFprobeMediaMetaJSON(t *testing.T) {
	t.Run("explicit nb_frames and duration", func(t *testing.T) {
		raw := []byte(`{
			"streams": [{
				"nb_frames": "107892",
				"avg_frame_rate": "30000/1001",
				"r_frame_rate": "30000/1001",
				"duration": "3600.00"
			}],
			"format": {"duration": "3600.00"}
		}`)
		fc, dur, fps := parseFFprobeMediaMetaJSON(raw)
		if fc != 107892 || dur != 3600 || fps != 29.97 {
			t.Fatalf("unexpected parse result: fc=%d dur=%.2f fps=%.2f", fc, dur, fps)
		}
	})

	t.Run("missing nb_frames falls back to format duration and r_frame_rate", func(t *testing.T) {
		raw := []byte(`{
			"streams": [{
				"nb_frames": "N/A",
				"avg_frame_rate": "0/0",
				"r_frame_rate": "60000/1001",
				"duration": "N/A"
			}],
			"format": {"duration": "10.01"}
		}`)
		fc, dur, fps := parseFFprobeMediaMetaJSON(raw)
		if fc != 600 || dur != 10.01 || fps != 59.94 {
			t.Fatalf("unexpected fallback result: fc=%d dur=%.2f fps=%.2f", fc, dur, fps)
		}
	})

	t.Run("missing duration derives duration from nb_frames and fps", func(t *testing.T) {
		raw := []byte(`{
			"streams": [{
				"nb_frames": "2400",
				"avg_frame_rate": "24/1"
			}]
		}`)
		fc, dur, fps := parseFFprobeMediaMetaJSON(raw)
		if fc != 2400 || dur != 100 || fps != 24 {
			t.Fatalf("unexpected derived duration: fc=%d dur=%.2f fps=%.2f", fc, dur, fps)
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
			return MediaProbeItem{Path: p, FileSizeBytes: 1024, MediaDurationSec: 120.5, FrameCount: 2892, FPS: 24}
		case mkvPath:
			return MediaProbeItem{Path: p, FileSizeBytes: 2048, MediaDurationSec: 60.0, FrameCount: 1440, FPS: 24}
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
	if st.Items[0].FileSizeBytes != 1024 || st.Items[0].MediaDurationSec != 120.5 || st.Items[0].FrameCount != 2892 || st.Items[0].FPS != 24 {
		t.Fatalf("unexpected item[0] media info: %+v", st.Items[0])
	}
	if st.FileSizeBytes != 3072 || st.MediaDurationSec != 180.5 || st.FrameCount != 4332 || st.FPS != 24 {
		t.Fatalf("unexpected task aggregate media info: size=%d dur=%.2f frames=%d fps=%.2f",
			st.FileSizeBytes, st.MediaDurationSec, st.FrameCount, st.FPS)
	}
}
