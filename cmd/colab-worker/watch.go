package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type watchFrame struct {
	Type string `json:"type"`
	TS   int64  `json:"ts"`
	Data any    `json:"data"`
}

func clampInt(v, minV, maxV, defV int) int {
	if v <= 0 {
		return defV
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func watchStdinClose(cancel context.CancelFunc, r io.Reader) {
	go func() {
		_, _ = io.Copy(io.Discard, r)
		cancel()
	}()
}

func cmdWatch(args []string) error {
	var jasnaRoot, workDir string
	maxConc := 3
	activeMs := 1000
	idleMs := 3000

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
		case "--active-ms":
			if i+1 < len(args) {
				activeMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		case "--idle-ms":
			if i+1 < len(args) {
				idleMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}

	activeMs = clampInt(activeMs, 500, 10000, 1000)
	idleMs = clampInt(idleMs, 1000, 30000, 3000)
	if idleMs < activeMs {
		idleMs = activeMs
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watchStdinClose(cancel, os.Stdin)

	state := newWatchState()
	return runWatchLoop(
		ctx,
		os.Stdout,
		time.Duration(activeMs)*time.Millisecond,
		time.Duration(idleMs)*time.Millisecond,
		func() (any, bool) {
			return collectOverviewWithWorkDir(jasnaRoot, workDir, maxConc, state)
		},
		func() (any, bool) {
			return collectDownloadBatches()
		},
	)
}

func runWatchLoop(
	ctx context.Context,
	out io.Writer,
	activeInterval time.Duration,
	idleInterval time.Duration,
	fetchOverview func() (any, bool),
	fetchDownloads func() (any, bool),
) error {
	bw := bufio.NewWriterSize(out, 64*1024)
	var prevDownloadsHash [32]byte
	hasSentDownloads := false

	writeFrame := func(kind string, data any) error {
		raw, err := json.Marshal(watchFrame{
			Type: kind,
			TS:   time.Now().Unix(),
			Data: data,
		})
		if err != nil {
			return err
		}
		if _, err := bw.Write(append(raw, '\n')); err != nil {
			return err
		}
		return bw.Flush()
	}

	for {
		if ctx.Err() != nil {
			return nil
		}
		ov, ovActive := fetchOverview()
		if err := writeFrame("overview", ov); err != nil {
			return nil
		}

		dls, dlActive := fetchDownloads()
		if dlBytes, err := json.Marshal(dls); err == nil {
			sum := sha256.Sum256(dlBytes)
			if !hasSentDownloads || sum != prevDownloadsHash {
				if err := writeFrame("downloads", dls); err != nil {
					return nil
				}
				prevDownloadsHash = sum
				hasSentDownloads = true
			}
		}

		interval := idleInterval
		if ovActive || dlActive {
			interval = activeInterval
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func isTerminalLogStage(kind, stage string) bool {
	if kind == "download" {
		switch stage {
		case "succeeded", "partial", "failed", "cancelled":
			return true
		}
		return false
	}
	switch stage {
	case "succeeded", "failed", "cancelled":
		return true
	}
	return false
}

func cmdLogsWatch(args []string) error {
	kind := "task"
	id := ""
	tailLines := 200
	intervalMs := 500

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--kind":
			if i+1 < len(args) {
				kind = strings.TrimSpace(args[i+1])
				i++
			}
		case "--id":
			if i+1 < len(args) {
				id = strings.TrimSpace(args[i+1])
				i++
			}
		case "--tail":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					tailLines = n
				}
				i++
			}
		case "--interval-ms":
			if i+1 < len(args) {
				intervalMs, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
	}

	if kind != "task" && kind != "download" {
		return fmt.Errorf("无效日志类型: %s", kind)
	}
	if kind == "task" && !reWorkerTaskID.MatchString(id) && id != "deploy" {
		return errors.New("无效的任务 ID")
	}
	if kind == "download" && !reWorkerDownloadBatchID.MatchString(id) {
		return errors.New("无效的下载批次 ID")
	}
	intervalMs = clampInt(intervalMs, 300, 5000, 500)
	if tailLines <= 0 || tailLines > 2000 {
		tailLines = 200
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watchStdinClose(cancel, os.Stdin)

	return runLogsWatchLoop(
		ctx,
		os.Stdout,
		time.Duration(intervalMs)*time.Millisecond,
		func() (any, bool, bool) {
			if kind == "download" {
				p, alive, stage := collectDownloadLogs(id, tailLines)
				return p, !alive && isTerminalLogStage("download", stage), true
			}
			p, alive, stage := collectTaskLogs(id, tailLines)
			return p, !alive && isTerminalLogStage("task", stage), true
		},
	)
}

func runLogsWatchLoop(
	ctx context.Context,
	out io.Writer,
	interval time.Duration,
	fetchLogs func() (payload any, terminal bool, ok bool),
) error {
	bw := bufio.NewWriterSize(out, 64*1024)
	var prevHash [32]byte
	sentInitial := false

	writeFrame := func(kind string, data any) error {
		raw, err := json.Marshal(watchFrame{
			Type: kind,
			TS:   time.Now().Unix(),
			Data: data,
		})
		if err != nil {
			return err
		}
		if _, err := bw.Write(append(raw, '\n')); err != nil {
			return err
		}
		return bw.Flush()
	}

	for {
		if ctx.Err() != nil {
			return nil
		}
		payload, terminal, ok := fetchLogs()
		if ok {
			if b, err := json.Marshal(payload); err == nil {
				sum := sha256.Sum256(b)
				if !sentInitial || sum != prevHash {
					if err := writeFrame("logs", payload); err != nil {
						return nil
					}
					prevHash = sum
					sentInitial = true
				}
			}
			if terminal {
				_ = writeFrame("done", payload)
				return nil
			}
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}
