package colab

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var historyFileMu sync.Mutex

// ListHistorySessions scans ~/.config/colab-cli/history/*.jsonl and returns summaries sorted by last activity.
func ListHistorySessions(colabConfigDir string) ([]HistorySessionSummary, error) {
	histDir := filepath.Join(colabConfigDir, "history")
	entries, err := os.ReadDir(histDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []HistorySessionSummary{}, nil
		}
		return nil, err
	}

	summaries := make([]HistorySessionSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		sessionName := strings.TrimSuffix(entry.Name(), ".jsonl")
		fullPath := filepath.Join(histDir, entry.Name())
		info, _ := entry.Info()
		events, err := readHistoryFile(fullPath)
		if err != nil {
			continue
		}

		sum := HistorySessionSummary{
			Session:    sessionName,
			EventCount: len(events),
		}
		if info != nil {
			sum.FileSizeBytes = info.Size()
		}
		for i, ev := range events {
			if ts, ok := parseEventTime(ev.Timestamp); ok {
				if i == 0 || sum.FirstEventAt == nil || ts.Before(*sum.FirstEventAt) {
					tCopy := ts
					sum.FirstEventAt = &tCopy
				}
				if sum.LastEventAt == nil || ts.After(*sum.LastEventAt) {
					tCopy := ts
					sum.LastEventAt = &tCopy
				}
			}
			if ev.EventType == "session_created" {
				if acc, ok := ev.Raw["accelerator"].(string); ok {
					sum.Hardware = hardwareLabel(acc)
				}
				if v, ok := ev.Raw["variant"].(string); ok {
					sum.Variant = v
				}
				if ms, ok := ev.Raw["machine_shape"].(string); ok {
					sum.MachineShape = shapeDisplayLabel(ms)
				}
			}
			if ev.EventType == "session_terminated" {
				sum.Terminated = true
			}
		}
		summaries = append(summaries, sum)
	}

	sort.Slice(summaries, func(i, j int) bool {
		ti, tj := summaries[i].LastEventAt, summaries[j].LastEventAt
		if ti != nil && tj != nil && !ti.Equal(*tj) {
			return ti.After(*tj)
		}
		if ti != nil && tj == nil {
			return true
		}
		if ti == nil && tj != nil {
			return false
		}
		return summaries[i].Session < summaries[j].Session
	})

	return summaries, nil
}

// GetSessionHistory loads and optionally filters events for a given session name.
func GetSessionHistory(colabConfigDir, session, eventType, search string, limit int) ([]HistoryEvent, error) {
	if !IsValidSessionName(session) {
		return nil, errors.New("非法的会话名称")
	}
	fullPath := filepath.Join(colabConfigDir, "history", session+".jsonl")
	events, err := readHistoryFile(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []HistoryEvent{}, nil
		}
		return nil, err
	}

	filtered := make([]HistoryEvent, 0, len(events))
	q := strings.ToLower(strings.TrimSpace(search))
	et := strings.TrimSpace(eventType)

	for _, ev := range events {
		if et != "" && ev.EventType != et {
			continue
		}
		if q != "" {
			rawBytes, _ := json.Marshal(ev.Raw)
			if !strings.Contains(strings.ToLower(string(rawBytes)), q) {
				continue
			}
		}
		filtered = append(filtered, ev)
	}

	if limit > 0 && len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	return filtered, nil
}

func readHistoryFile(path string) ([]HistoryEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	events := make([]HistoryEvent, 0)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		ts, _ := raw["timestamp"].(string)
		et, _ := raw["event_type"].(string)
		events = append(events, HistoryEvent{
			Timestamp: ts,
			EventType: et,
			Raw:       raw,
		})
	}
	return events, scanner.Err()
}

func parseEventTime(ts string) (time.Time, bool) {
	if ts == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

type historyCreatedProbe struct {
	Timestamp string `json:"timestamp"`
	EventType string `json:"event_type"`
	Endpoint  string `json:"endpoint"`
}

func findCreatedAtInFile(fullPath, endpoint string) (matched time.Time, matchedOK bool, fallback time.Time, fallbackOK bool) {
	f, err := os.Open(fullPath)
	if err != nil {
		return time.Time{}, false, time.Time{}, false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.Contains(line, `"session_created"`) && !strings.Contains(line, `"session_terminated"`) {
			continue
		}
		var ev historyCreatedProbe
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		switch ev.EventType {
		case "session_created":
			ts, ok := parseEventTime(ev.Timestamp)
			if !ok {
				continue
			}
			if endpoint != "" && ev.Endpoint == endpoint {
				matched = ts
				matchedOK = true
			} else if ev.Endpoint == "" {
				fallback = ts
				fallbackOK = true
			}
		case "session_terminated":
			fallback = time.Time{}
			fallbackOK = false
		}
	}
	return matched, matchedOK, fallback, fallbackOK
}

// FindSessionCreatedAt looks up the latest session_created timestamp for a session/endpoint in colabConfigDir/history.
func FindSessionCreatedAt(colabConfigDir, sessionName, endpoint string) (time.Time, bool) {
	if strings.TrimSpace(colabConfigDir) == "" {
		return time.Time{}, false
	}
	histDir := filepath.Join(colabConfigDir, "history")
	endpoint = strings.TrimSpace(endpoint)
	sessionName = strings.TrimSpace(sessionName)

	var (
		hasNamedFallback bool
		namedFallback    time.Time
		namedPath        string
	)
	if sessionName != "" && IsValidSessionName(sessionName) {
		namedPath = filepath.Join(histDir, sessionName+".jsonl")
		matched, matchedOK, fb, fbOK := findCreatedAtInFile(namedPath, endpoint)
		if matchedOK {
			return matched, true
		}
		if endpoint == "" && fbOK {
			return fb, true
		}
		if fbOK {
			hasNamedFallback = true
			namedFallback = fb
		}
	}

	if endpoint != "" {
		entries, err := os.ReadDir(histDir)
		if err == nil {
			var (
				bestTS time.Time
				bestOK bool
			)
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
					continue
				}
				fullPath := filepath.Join(histDir, entry.Name())
				if fullPath == namedPath {
					continue
				}
				matched, matchedOK, _, _ := findCreatedAtInFile(fullPath, endpoint)
				if matchedOK && (!bestOK || matched.After(bestTS)) {
					bestTS = matched
					bestOK = true
				}
			}
			if bestOK {
				return bestTS, true
			}
		}
	}

	if hasNamedFallback {
		return namedFallback, true
	}
	return time.Time{}, false
}

type sessionCreatedRecord struct {
	Timestamp    string `json:"timestamp"`
	EventType    string `json:"event_type"`
	Endpoint     string `json:"endpoint"`
	Variant      string `json:"variant,omitempty"`
	Accelerator  string `json:"accelerator,omitempty"`
	MachineShape string `json:"machine_shape,omitempty"`
	Source       string `json:"source,omitempty"`
}

// AppendSessionCreatedEvent appends an idempotent session_created record for (sessionName, endpoint)
// under configDir/history/<sessionName>.jsonl when no matching record already exists.
func AppendSessionCreatedEvent(configDir, sessionName, endpoint, variant, accelerator, machineShape string, createdAt time.Time, source string) error {
	configDir = strings.TrimSpace(configDir)
	sessionName = strings.TrimSpace(sessionName)
	endpoint = strings.TrimSpace(endpoint)
	variant = strings.TrimSpace(variant)
	accelerator = strings.TrimSpace(accelerator)
	machineShape = strings.TrimSpace(machineShape)
	source = strings.TrimSpace(source)

	if configDir == "" || sessionName == "" || !IsValidSessionName(sessionName) || endpoint == "" {
		return nil
	}
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	} else {
		createdAt = createdAt.UTC()
	}

	historyFileMu.Lock()
	defer historyFileMu.Unlock()

	histDir := filepath.Join(configDir, "history")
	if err := os.MkdirAll(histDir, 0o700); err != nil {
		return err
	}
	fullPath := filepath.Join(histDir, sessionName+".jsonl")
	if _, matchedOK, _, _ := findCreatedAtInFile(fullPath, endpoint); matchedOK {
		return nil
	}

	rec := sessionCreatedRecord{
		Timestamp:    createdAt.Format(time.RFC3339Nano),
		EventType:    "session_created",
		Endpoint:     endpoint,
		Variant:      variant,
		Accelerator:  accelerator,
		MachineShape: machineShape,
		Source:       source,
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(fullPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(line, '\n'))
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// ReadColabLog returns the tail lines of ~/.config/colab-cli/colab.log.
// It reads backwards from EOF in bounded chunks so large logs remain fast.
func ReadColabLog(colabConfigDir string, maxLines int, search string) ([]string, error) {
	if maxLines <= 0 {
		maxLines = 200
	}
	logPath := filepath.Join(colabConfigDir, "colab.log")
	f, err := os.Open(logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size == 0 {
		return []string{}, nil
	}

	q := strings.ToLower(strings.TrimSpace(search))
	const chunkSize int64 = 256 * 1024
	collected := make([]string, 0, maxLines)
	appendIfMatch := func(raw []byte) {
		if len(raw) > 0 && raw[len(raw)-1] == '\r' {
			raw = raw[:len(raw)-1]
		}
		line := string(raw)
		if q != "" && !strings.Contains(strings.ToLower(line), q) {
			return
		}
		collected = append(collected, line)
	}

	offset := size
	var carry []byte
	firstChunk := true

	for offset > 0 && len(collected) < maxLines {
		readStart := offset - chunkSize
		if readStart < 0 {
			readStart = 0
		}
		readLen := int(offset - readStart)
		chunk := make([]byte, readLen)
		n, readErr := f.ReadAt(chunk, readStart)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, readErr
		}
		chunk = chunk[:n]
		offset = readStart

		buf := chunk
		if len(carry) > 0 {
			buf = make([]byte, len(chunk)+len(carry))
			copy(buf, chunk)
			copy(buf[len(chunk):], carry)
			carry = nil
		}

		end := len(buf)
		if firstChunk {
			firstChunk = false
			if end > 0 && buf[end-1] == '\n' {
				end--
				if offset == 0 && end == 0 && size > 0 {
					appendIfMatch(nil)
					break
				}
			}
		}

		for len(collected) < maxLines {
			idx := bytes.LastIndexByte(buf[:end], '\n')
			if idx < 0 {
				break
			}
			appendIfMatch(buf[idx+1 : end])
			end = idx
		}

		if len(collected) >= maxLines {
			break
		}

		if offset == 0 {
			if end > 0 {
				appendIfMatch(buf[:end])
			} else if size > 0 && len(buf) > 0 && buf[0] == '\n' {
				// Leading empty line when file starts with '\n'
				appendIfMatch(nil)
			}
			break
		}

		if end > 0 {
			carry = make([]byte, end)
			copy(carry, buf[:end])
		} else {
			carry = nil
		}
	}

	for i, j := 0, len(collected)-1; i < j; i, j = i+1, j-1 {
		collected[i], collected[j] = collected[j], collected[i]
	}
	return collected, nil
}
