package main

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

type procSnapshot struct {
	PID   int
	PPID  int
	State byte
	Parts []string
}

func pathBaseAny(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	return path.Base(p)
}

func parseProcStatMeta(raw string) (state byte, ppid int, ok bool) {
	rp := strings.LastIndex(raw, ")")
	if rp < 0 || rp+2 >= len(raw) {
		return 0, 0, false
	}
	fields := strings.Fields(raw[rp+2:])
	if len(fields) < 2 || len(fields[0]) == 0 {
		return 0, 0, false
	}
	p, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, false
	}
	return fields[0][0], p, true
}

func unwrapEnvCommand(parts []string) []string {
	if len(parts) == 0 || pathBaseAny(parts[0]) != "env" {
		return parts
	}
	i := 1
	for i < len(parts) {
		arg := parts[i]
		if arg == "" {
			i++
			continue
		}
		if arg == "--" {
			i++
			break
		}
		if strings.HasPrefix(arg, "-") {
			switch arg {
			case "-u", "--unset", "-C", "--chdir", "-S", "--split-string":
				i += 2
			default:
				i++
			}
			continue
		}
		if strings.Contains(arg, "=") && !strings.HasPrefix(arg, "/") && !strings.HasPrefix(arg, ".") {
			i++
			continue
		}
		break
	}
	if i < len(parts) {
		return parts[i:]
	}
	return parts
}

func isReadOnlyJasnaProbeArgs(args []string) bool {
	if len(args) == 0 {
		return false
	}
	hasProbeFlag := false
	for _, raw := range args {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		switch a {
		case "-i", "--input", "-o", "--output", "--online", "--license-code",
			"--restoration-model-name", "--working-directory", "--ltx-trial",
			"run", "trial":
			return false
		}
		for _, prefix := range []string{
			"--input=", "--output=", "--license-code=",
			"--restoration-model-name=", "--working-directory=",
		} {
			if strings.HasPrefix(a, prefix) {
				return false
			}
		}
		switch a {
		case "--version", "-v", "-V", "--activation-status", "--help", "-h", "version", "help", "status":
			hasProbeFlag = true
		}
	}
	return hasProbeFlag
}

func isReadOnlyWorkerCommand(parts []string) bool {
	exe := unwrapEnvCommand(parts)
	if len(exe) < 2 {
		return false
	}
	base := pathBaseAny(exe[0])
	if !strings.Contains(base, "colab-worker") {
		return false
	}
	switch exe[1] {
	case "watch", "overview", "logs-watch", "version", "deploy-start", "upgrade-worker":
		return true
	default:
		return false
	}
}

func isReadOnlyJasnaShArgs(args []string) bool {
	if len(args) == 0 {
		return false
	}
	hasQuery := false
	for _, raw := range args {
		a := strings.TrimSpace(raw)
		switch a {
		case "run", "trial", "install", "activate":
			return false
		case "status", "-h", "--help":
			hasQuery = true
		}
	}
	return hasQuery
}

func detectRunningJasnaFromSnapshots(procs map[int]procSnapshot, selfPID, selfPPID int) []string {
	if len(procs) == 0 {
		return nil
	}

	excludedAncestors := make(map[int]bool)
	for _, start := range []int{selfPID, selfPPID} {
		cur := start
		for hops := 0; hops < 32 && cur > 1; hops++ {
			if excludedAncestors[cur] {
				break
			}
			excludedAncestors[cur] = true
			snap, ok := procs[cur]
			if !ok || snap.PPID <= 1 {
				break
			}
			cur = snap.PPID
		}
	}

	isProbeOrProbeDescendant := func(pid int) bool {
		seen := make(map[int]bool)
		cur := pid
		for hops := 0; hops < 32 && cur > 1; hops++ {
			if seen[cur] {
				break
			}
			seen[cur] = true
			snap, ok := procs[cur]
			if !ok {
				break
			}
			if isReadOnlyWorkerCommand(snap.Parts) {
				return true
			}
			exe := unwrapEnvCommand(snap.Parts)
			if len(exe) > 0 && pathBaseAny(exe[0]) == "jasna" && isReadOnlyJasnaProbeArgs(exe[1:]) {
				return true
			}
			if snap.PPID <= 1 {
				break
			}
			cur = snap.PPID
		}
		return false
	}

	pids := make([]int, 0, len(procs))
	for pid := range procs {
		pids = append(pids, pid)
	}
	sort.Ints(pids)

	knownScripts := map[string]bool{
		"jasna.sh":           true,
		"run_task.sh":        true,
		"run_batch_queue.py": true,
		"run_download.py":    true,
		"run_deploy.sh":      true,
	}

	isInterpreter := func(base string) bool {
		switch base {
		case "sh", "bash", "dash", "zsh", "ash", "python", "python3":
			return true
		default:
			return strings.HasPrefix(base, "python3.")
		}
	}

	seenLabels := make(map[string]struct{})
	var out []string
	add := func(label string) {
		if _, ok := seenLabels[label]; !ok {
			seenLabels[label] = struct{}{}
			out = append(out, label)
		}
	}

	for _, pid := range pids {
		p := procs[pid]
		if p.PID <= 0 || excludedAncestors[p.PID] {
			continue
		}
		if p.State == 'Z' || p.State == 'X' || p.State == 'x' {
			continue
		}
		if len(p.Parts) == 0 {
			continue
		}
		exeParts := unwrapEnvCommand(p.Parts)
		if len(exeParts) == 0 {
			continue
		}
		exeBase := pathBaseAny(exeParts[0])
		if exeBase == "tmux" || strings.HasPrefix(exeBase, "tmux:") {
			continue
		}
		if isProbeOrProbeDescendant(p.PID) {
			continue
		}

		switch {
		case exeBase == "jasna":
			if isReadOnlyJasnaProbeArgs(exeParts[1:]) {
				continue
			}
			add(fmt.Sprintf("pid:%d(jasna)", p.PID))
		case strings.Contains(exeBase, "colab-worker") && len(exeParts) > 1:
			sub := exeParts[1]
			if sub == "task-run" || sub == "deploy-run" || sub == "download-run" || sub == "retry-upload-run" {
				add(fmt.Sprintf("pid:%d(colab-worker:%s)", p.PID, sub))
			}
		case knownScripts[exeBase]:
			if exeBase == "jasna.sh" && isReadOnlyJasnaShArgs(exeParts[1:]) {
				continue
			}
			add(fmt.Sprintf("pid:%d(%s)", p.PID, exeBase))
		case isInterpreter(exeBase):
			for idx, tok := range exeParts[1:] {
				baseTok := pathBaseAny(tok)
				if knownScripts[baseTok] {
					if baseTok == "jasna.sh" && isReadOnlyJasnaShArgs(exeParts[1+idx+1:]) {
						break
					}
					add(fmt.Sprintf("pid:%d(%s)", p.PID, baseTok))
					break
				}
			}
		}
	}
	return out
}
