package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildSmartTailCachedMatchesFullScan(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "task.log")

	// Build a log larger than 64KB so headCut > 0 triggers clue scanning.
	var sb strings.Builder
	sb.WriteString("=== [colab_stage:scanning] start\n")
	sb.WriteString("ltx denoising step 1/20\n")
	for i := 0; i < 1500; i++ {
		sb.WriteString("ordinary filler progress line without keyword abcdefghijklmnopqrstuvwxyz0123456789\n")
	}
	sb.WriteString("ltx denoising step 10/20\n")
	if err := os.WriteFile(logPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	state := newWatchState()
	gotCached1 := buildSmartTailCached(logPath, "", state)
	gotFull1 := buildSmartTail(logPath, "")
	if gotCached1 != gotFull1 {
		t.Fatalf("initial cached tail mismatch:\ncached=%q\nfull=%q", gotCached1, gotFull1)
	}

	// Append more lines (both clue and filler) and verify incremental scan stays identical.
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400; i++ {
		_, _ = f.WriteString("more ordinary filler line 0123456789abcdef0123456789abcdef0123456789\n")
	}
	_, _ = f.WriteString("exporting final clip\n")
	for i := 0; i < 900; i++ {
		_, _ = f.WriteString("tail filler line 0123456789abcdef0123456789abcdef0123456789abcdef\n")
	}
	_ = f.Close()

	gotCached2 := buildSmartTailCached(logPath, "", state)
	gotFull2 := buildSmartTail(logPath, "")
	if gotCached2 != gotFull2 {
		t.Fatalf("appended cached tail mismatch:\ncached_len=%d full_len=%d", len(gotCached2), len(gotFull2))
	}

	// Truncate log smaller than 64KB -> cache resets cleanly.
	if err := os.WriteFile(logPath, []byte("short log line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotCached3 := buildSmartTailCached(logPath, "", state)
	gotFull3 := buildSmartTail(logPath, "")
	if gotCached3 != gotFull3 {
		t.Fatalf("truncated cached tail mismatch: got %q, want %q", gotCached3, gotFull3)
	}
}

func TestRunWatchLoopDeduplicatesDownloadsAndStopsOnStdinEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pr, pw := io.Pipe()
	watchStdinClose(cancel, pr)

	var out bytes.Buffer
	var tick atomic.Int32

	done := make(chan error, 1)
	go func() {
		done <- runWatchLoop(
			ctx,
			&out,
			20*time.Millisecond,
			50*time.Millisecond,
			func() (any, bool) {
				n := tick.Add(1)
				if n >= 3 {
					_ = pw.Close()
				}
				return map[string]any{"tick": n}, true
			},
			func() (any, bool) {
				// Return identical downloads slice across ticks -> should only emit once.
				return []DownloadBatchStatus{{ID: "dl_1111aaaa", Stage: "downloading"}}, true
			},
		)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runWatchLoop returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runWatchLoop did not exit on stdin EOF")
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	ovCount := 0
	dlCount := 0
	for _, ln := range lines {
		var frame watchFrame
		if err := json.Unmarshal([]byte(ln), &frame); err != nil {
			t.Fatalf("invalid NDJSON line %q: %v", ln, err)
		}
		switch frame.Type {
		case "overview":
			ovCount++
		case "downloads":
			dlCount++
		}
	}
	if ovCount < 2 {
		t.Fatalf("expected >= 2 overview frames, got %d", ovCount)
	}
	if dlCount != 1 {
		t.Fatalf("expected deduplicated downloads frames = 1, got %d", dlCount)
	}
}

func TestRunLogsWatchLoopEmitsChangesAndDone(t *testing.T) {
	var out bytes.Buffer
	var step atomic.Int32

	err := runLogsWatchLoop(
		context.Background(),
		&out,
		10*time.Millisecond,
		func() (any, bool, bool) {
			n := step.Add(1)
			switch n {
			case 1:
				return map[string]any{"stage": "denoising", "log_text": "line1"}, false, true
			case 2:
				// Identical content -> suppressed
				return map[string]any{"stage": "denoising", "log_text": "line1"}, false, true
			default:
				return map[string]any{"stage": "succeeded", "log_text": "line1\nline2"}, true, true
			}
		},
	)
	if err != nil {
		t.Fatalf("runLogsWatchLoop failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 NDJSON frames (2 logs + 1 done), got %d:\n%s", len(lines), out.String())
	}
	var last watchFrame
	_ = json.Unmarshal([]byte(lines[2]), &last)
	if last.Type != "done" {
		t.Fatalf("expected final frame type=done, got %q", last.Type)
	}
}

func TestBuildSmartTailHandlesHugeCRStreamAndPaneBanner(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "task.log")

	var sb strings.Builder
	sb.WriteString("=== [COLAB_STAGE:processing] ===\n")
	sb.WriteString("LTX 1/4 scan:   0%|          | 220/242964 [00:05<1:12:44, 55.62frame/s]\n")
	// Write > 650KB of CR-only tqdm progress updates (exceeds old bufio.Scanner 512KB limit).
	for frame := 224; frame <= 148064; frame += 16 {
		sb.WriteString(fmt.Sprintf("LTX 1/4 scan:  61%%|██████    | %d/242964 [46:39<33:21, 47.43frame/s]\r", frame))
	}
	if err := os.WriteFile(logPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	state := newWatchState()
	gotCached := buildSmartTailCached(logPath, "", state)
	gotFull := buildSmartTail(logPath, "")
	if gotCached != gotFull {
		t.Fatalf("CR-heavy cached vs full smart tail mismatch")
	}
	if !strings.Contains(gotCached, "=== [COLAB_STAGE:processing] ===") || !strings.Contains(gotCached, "148064/242964") {
		t.Fatalf("expected both stage header clue and latest 148064/242964 update in smart tail, got tail len=%d", len(gotCached))
	}

	// Verify pane replay banner stripping preserves only post-banner pane lines.
	pane := "=== [COLAB_STAGE:processing] ===\nLTX 1/4 scan:  61%|██████    | 148064/242964 [46:39<33:21, 47.43frame/s]\n"
	stripped := stripPaneStageReplayBanner(pane)
	if strings.Contains(stripped, "=== [COLAB_STAGE:processing] ===") || !strings.Contains(stripped, "148064/242964") {
		t.Fatalf("unexpected stripPaneStageReplayBanner output: %q", stripped)
	}
}

func TestReadTailLinesNormalizesCRAndLimitsCount(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "huge.log")

	// Write 1500 \r-only tqdm entries (~110KB) and verify default/200/500/1000 caps cleanly.
	var sb strings.Builder
	for i := 1; i <= 1500; i++ {
		sb.WriteString(fmt.Sprintf("LTX 1/4 scan:  61%%|██████    | %d/242964 [46:39<33:21, 47.43frame/s]\r", i))
	}
	if err := os.WriteFile(logPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		arg  int
		want int
	}{
		{0, 200},
		{200, 200},
		{500, 500},
		{1000, 1000},
		{logTailAll, 1500},
	} {
		out := readTailLines(logPath, tc.arg)
		lines := strings.Split(out, "\n")
		if len(lines) != tc.want {
			t.Fatalf("readTailLines(arg=%d) returned %d lines, want %d", tc.arg, len(lines), tc.want)
		}
		if !strings.Contains(lines[len(lines)-1], "1500/242964") {
			t.Fatalf("expected last line to contain 1500/242964, got %q", lines[len(lines)-1])
		}
		firstExpected := fmt.Sprintf("%d/242964", 1500-tc.want+1)
		if !strings.Contains(lines[0], firstExpected) {
			t.Fatalf("expected first line of %d tail to contain %s, got %q", tc.want, firstExpected, lines[0])
		}
	}

	if got := parseTailArg("all", 200); got != logTailAll {
		t.Fatalf("parseTailArg(all) = %d, want %d", got, logTailAll)
	}
	if got := parseTailArg("-1", 200); got != logTailAll {
		t.Fatalf("parseTailArg(-1) = %d, want %d", got, logTailAll)
	}
}
