package jasna

import (
	"net"
	"net/url"
	"path"
	"strings"
)

func isManagedTaskActiveForDedupe(st ManagedTaskState) bool {
	return st == StatePending || st == StatePaused || st == StateDispatching || st == StateRunning
}

func normalizeDedupeURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return trimmed
	}
	scheme := strings.ToLower(u.Scheme)
	u.Scheme = scheme

	hostOnly := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(hostOnly, port)
	} else if strings.Contains(hostOnly, ":") {
		u.Host = "[" + hostOnly + "]"
	} else {
		u.Host = hostOnly
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func normalizeDedupePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	clean := path.Clean(s)
	if clean == "" || clean == "." {
		return ""
	}
	return clean
}

func normalizeDedupeRclonePath(raw string) string {
	s := strings.TrimSpace(raw)
	idx := strings.Index(s, ":")
	if idx <= 0 {
		return ""
	}
	remote := strings.ToLower(strings.TrimSpace(s[:idx]))
	sub := strings.ReplaceAll(strings.TrimSpace(s[idx+1:]), "\\", "/")
	sub = strings.TrimLeft(sub, "/")
	if sub != "" {
		sub = path.Clean(sub)
		if sub == "." {
			sub = ""
		}
	}
	if remote == "" || sub == "" {
		return ""
	}
	return remote + ":" + sub
}

func dedupeKeyForInputItem(item TaskInputItem) (key, rawInput string) {
	switch strings.ToLower(strings.TrimSpace(item.Source)) {
	case "url":
		rawInput = strings.TrimSpace(item.URL)
		if u := normalizeDedupeURL(rawInput); u != "" {
			return "url:" + u, rawInput
		}
	case "rclone":
		rawInput = strings.TrimSpace(item.RclonePath)
		if rp := normalizeDedupeRclonePath(rawInput); rp != "" {
			return "rclone:" + rp, rawInput
		}
	default:
		rawInput = strings.TrimSpace(item.Path)
		if p := normalizeDedupePath(rawInput); p != "" {
			return "path:" + p, rawInput
		}
	}
	return "", rawInput
}

func dedupeKeyForDir(dir string) (key, rawInput string) {
	rawInput = strings.TrimSpace(dir)
	if d := normalizeDedupePath(rawInput); d != "" {
		return "dir:" + d, rawInput
	}
	return "", rawInput
}

func activeDedupeReason(st ManagedTaskState) string {
	switch st {
	case StateRunning, StateDispatching:
		return "节点正在运行相同任务"
	case StatePending, StatePaused:
		return "等待队列中已存在相同任务"
	default:
		return "已存在相同任务"
	}
}

func activeDedupeRank(st ManagedTaskState) int {
	switch st {
	case StateRunning:
		return 3
	case StateDispatching:
		return 2
	case StatePending, StatePaused:
		return 1
	default:
		return 0
	}
}

type dedupeMatchInfo struct {
	TaskID string
	State  ManagedTaskState
}

type activeTaskDedupeIndex struct {
	keys map[string]dedupeMatchInfo
}

func (idx *activeTaskDedupeIndex) add(key string, taskID string, state ManagedTaskState) {
	if key == "" {
		return
	}
	if existing, ok := idx.keys[key]; ok {
		if activeDedupeRank(state) <= activeDedupeRank(existing.State) {
			return
		}
	}
	idx.keys[key] = dedupeMatchInfo{
		TaskID: taskID,
		State:  state,
	}
}

func (idx *activeTaskDedupeIndex) match(key string) (dedupeMatchInfo, bool) {
	if idx == nil || key == "" {
		return dedupeMatchInfo{}, false
	}
	m, ok := idx.keys[key]
	return m, ok
}

func buildActiveTaskDedupeIndex(tasks []ManagedTask) *activeTaskDedupeIndex {
	idx := &activeTaskDedupeIndex{
		keys: make(map[string]dedupeMatchInfo),
	}
	for _, t := range tasks {
		if !isManagedTaskActiveForDedupe(t.State) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.InputSource), "dir") {
			if k, _ := dedupeKeyForDir(t.InputDir); k != "" {
				idx.add(k, t.ID, t.State)
			}
			for _, sub := range t.Items {
				if isTerminalStage(strings.ToLower(strings.TrimSpace(sub.Stage))) {
					continue
				}
				if p := normalizeDedupePath(sub.InputPath); p != "" {
					idx.add("path:"+p, t.ID, t.State)
				}
			}
			continue
		}
		if len(t.InputItems) > 0 {
			hasAlignedStatus := len(t.Items) == len(t.InputItems)
			for i, item := range t.InputItems {
				if hasAlignedStatus && isTerminalStage(strings.ToLower(strings.TrimSpace(t.Items[i].Stage))) {
					continue
				}
				if k, _ := dedupeKeyForInputItem(item); k != "" {
					idx.add(k, t.ID, t.State)
				}
			}
			continue
		}
		if t.InputItem != nil {
			if k, _ := dedupeKeyForInputItem(*t.InputItem); k != "" {
				idx.add(k, t.ID, t.State)
			}
			continue
		}
		for _, sub := range t.Items {
			if isTerminalStage(strings.ToLower(strings.TrimSpace(sub.Stage))) {
				continue
			}
			if p := normalizeDedupePath(sub.InputPath); p != "" {
				idx.add("path:"+p, t.ID, t.State)
			}
		}
	}
	return idx
}

func displayNameForInputItem(item TaskInputItem, rawInput string) string {
	fileName, stem := DeriveInputItemName(item)
	if strings.TrimSpace(fileName) != "" {
		return strings.TrimSpace(fileName)
	}
	if strings.TrimSpace(stem) != "" {
		return strings.TrimSpace(stem)
	}
	return rawInput
}

func filterDuplicatePublishRequest(req *PublishTasksRequest, existing []ManagedTask) (skipped []SkippedDuplicateItem, skipDir bool) {
	if req == nil {
		return nil, false
	}
	idx := buildActiveTaskDedupeIndex(existing)

	if req.InputSource == "dir" {
		key, rawInput := dedupeKeyForDir(req.InputDir)
		if m, ok := idx.match(key); ok {
			name := path.Base(normalizeDedupePath(rawInput))
			if name == "" || name == "." || name == "/" {
				name = rawInput
			}
			return []SkippedDuplicateItem{
				{
					Name:           name,
					Source:         "dir",
					Input:          rawInput,
					Reason:         activeDedupeReason(m.State),
					ExistingTaskID: m.TaskID,
					ExistingState:  string(m.State),
				},
			}, true
		}
		return nil, false
	}

	if len(req.Inputs) == 0 {
		return nil, false
	}
	kept := make([]TaskInputItem, 0, len(req.Inputs))
	seenInReq := make(map[string]struct{}, len(req.Inputs))

	for _, item := range req.Inputs {
		key, rawInput := dedupeKeyForInputItem(item)
		src := strings.ToLower(strings.TrimSpace(item.Source))
		if src == "" {
			src = strings.ToLower(strings.TrimSpace(req.InputSource))
		}
		name := displayNameForInputItem(item, rawInput)

		if m, ok := idx.match(key); ok {
			skipped = append(skipped, SkippedDuplicateItem{
				Name:           name,
				Source:         src,
				Input:          rawInput,
				Reason:         activeDedupeReason(m.State),
				ExistingTaskID: m.TaskID,
				ExistingState:  string(m.State),
			})
			continue
		}
		if key != "" {
			if _, dup := seenInReq[key]; dup {
				skipped = append(skipped, SkippedDuplicateItem{
					Name:          name,
					Source:        src,
					Input:         rawInput,
					Reason:        "本次提交内重复",
					ExistingState: "duplicate_in_request",
				})
				continue
			}
			seenInReq[key] = struct{}{}
		}
		kept = append(kept, item)
	}
	req.Inputs = kept
	return skipped, false
}
