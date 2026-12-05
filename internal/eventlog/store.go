package eventlog

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxEntries = 1000
	maxDetailRunes    = 2000
	maxQueryLimit     = 500
	defaultQueryLimit = 100
)

// Level represents the severity/outcome of a log entry.
type Level string

const (
	LevelSuccess Level = "success"
	LevelError   Level = "error"
	LevelWarning Level = "warning"
	LevelInfo    Level = "info"
)

// Category classifies the domain of a log entry.
type Category string

const (
	CategoryDevice   Category = "device"
	CategoryJasna    Category = "jasna"
	CategoryDownload Category = "download"
	CategoryJob      Category = "job"
	CategoryFile     Category = "file"
	CategoryAccount  Category = "account"
	CategoryAlert    Category = "alert"
	CategoryTelegram Category = "telegram"
	CategorySystem   Category = "system"
)

// Entry represents a single persisted activity or event log item.
type Entry struct {
	ID           string    `json:"id"`
	Seq          int64     `json:"seq"`
	Timestamp    time.Time `json:"timestamp"`
	Level        Level     `json:"level"`
	Category     Category  `json:"category"`
	Action       string    `json:"action,omitempty"`
	Title        string    `json:"title"`
	Detail       string    `json:"detail,omitempty"`
	AccountID    string    `json:"account_id,omitempty"`
	AccountName  string    `json:"account_name,omitempty"`
	AccountColor string    `json:"account_color,omitempty"`
	Session      string    `json:"session,omitempty"`
	SessionName  string    `json:"session_name,omitempty"`
	TargetID     string    `json:"target_id,omitempty"`
	TargetTab    string    `json:"target_tab,omitempty"`
}

// LevelCounts holds entry counts broken down by level within the current non-level filters.
type LevelCounts struct {
	All     int `json:"all"`
	Success int `json:"success"`
	Error   int `json:"error"`
	Warning int `json:"warning"`
	Info    int `json:"info"`
}

// QueryFilter specifies criteria for querying or clearing log entries.
type QueryFilter struct {
	Level     Level
	Category  Category
	AccountID string
	Session   string
	Q         string
	BeforeSeq int64
	Limit     int
}

// QueryResult is the response envelope for querying logs.
type QueryResult struct {
	Entries     []Entry     `json:"entries"`
	Total       int         `json:"total"`
	HasMore     bool        `json:"has_more"`
	LatestSeq   int64       `json:"latest_seq"`
	LastReadSeq int64       `json:"last_read_seq"`
	ReadSeqs    []int64     `json:"read_seqs"`
	Counts      LevelCounts `json:"counts"`
}

type persistedFile struct {
	Version     int     `json:"version"`
	NextSeq     int64   `json:"next_seq"`
	LastReadSeq int64   `json:"last_read_seq,omitempty"`
	ReadSeqs    []int64 `json:"read_seqs,omitempty"`
	Entries     []Entry `json:"entries"`
}

// Store provides thread-safe ring-buffered, atomically persisted event logs.
type Store struct {
	mu          sync.RWMutex
	saveMu      sync.Mutex
	path        string
	maxEntries  int
	nextSeq     int64
	lastReadSeq int64
	readSeqs    map[int64]struct{}
	stateRev    uint64
	entries     []Entry // stored chronologically (oldest first, newest last)
	dirty       bool
	lastBytes   []byte

	onAdd   func(Entry)
	onClear func()
	onRead  func(int64, []int64)

	saveCh   chan struct{}
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once
}

// NewStore creates a Store backed by filePath (or in-memory if filePath is empty).
func NewStore(filePath string, maxEntries int) *Store {
	if maxEntries <= 0 {
		maxEntries = defaultMaxEntries
	}
	s := &Store{
		path:       strings.TrimSpace(filePath),
		maxEntries: maxEntries,
		nextSeq:    1,
		readSeqs:   make(map[int64]struct{}),
		entries:    make([]Entry, 0, min(maxEntries, 128)),
		saveCh:     make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
	}
	s.load()
	if s.path != "" {
		go s.saveLoop()
	} else {
		close(s.doneCh)
	}
	return s
}

// SetHooks registers optional callbacks invoked outside internal locks on add or clear.
func (s *Store) SetHooks(onAdd func(Entry), onClear func()) {
	s.mu.Lock()
	s.onAdd = onAdd
	s.onClear = onClear
	s.mu.Unlock()
}

// SetReadHook registers an optional callback invoked outside internal locks when read state advances.
func (s *Store) SetReadHook(onRead func(int64, []int64)) {
	s.mu.Lock()
	s.onRead = onRead
	s.mu.Unlock()
}

// Add normalizes, appends, persists, and broadcasts a new log entry.
func (s *Store) Add(entry Entry) Entry {
	entry.Level = normalizeLevel(entry.Level)
	entry.Category = normalizeCategory(entry.Category)
	entry.Action = strings.TrimSpace(entry.Action)
	entry.Title = strings.TrimSpace(entry.Title)
	if entry.Title == "" {
		entry.Title = string(entry.Category)
	}
	entry.Detail = truncateRunes(strings.TrimSpace(entry.Detail), maxDetailRunes)
	entry.AccountID = strings.TrimSpace(entry.AccountID)
	entry.AccountName = strings.TrimSpace(entry.AccountName)
	entry.AccountColor = strings.TrimSpace(entry.AccountColor)
	entry.Session = strings.TrimSpace(entry.Session)
	entry.SessionName = strings.TrimSpace(entry.SessionName)
	entry.TargetID = strings.TrimSpace(entry.TargetID)
	entry.TargetTab = strings.TrimSpace(entry.TargetTab)
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}

	s.mu.Lock()
	seq := s.nextSeq
	if seq <= 0 {
		seq = 1
	}
	s.nextSeq = seq + 1
	entry.Seq = seq
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = fmt.Sprintf("evt_%d_%s", seq, randomHex4())
	}
	s.entries = append(s.entries, entry)
	if len(s.entries) > s.maxEntries {
		drop := len(s.entries) - s.maxEntries
		copy(s.entries, s.entries[drop:])
		s.entries = s.entries[:s.maxEntries]
		s.compactReadStateLocked()
	}
	s.stateRev++
	s.dirty = true
	hook := s.onAdd
	s.mu.Unlock()

	s.triggerSave()
	if hook != nil {
		hook(entry)
	}
	return entry
}

// LatestSeq returns the highest assigned sequence number currently recorded (or 0 if never added).
func (s *Store) LatestSeq() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.entries) > 0 {
		return s.entries[len(s.entries)-1].Seq
	}
	if s.nextSeq > 1 {
		return s.nextSeq - 1
	}
	return 0
}

// LastReadSeq returns the persisted global read cursor sequence number.
func (s *Store) LastReadSeq() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastReadSeq
}

// ReadSeqs returns the sorted list of individually marked-read sequence numbers above LastReadSeq.
func (s *Store) ReadSeqs() []int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sortedReadSeqsLocked()
}

func (s *Store) sortedReadSeqsLocked() []int64 {
	if len(s.readSeqs) == 0 {
		return []int64{}
	}
	out := make([]int64, 0, len(s.readSeqs))
	for seq := range s.readSeqs {
		out = append(out, seq)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (s *Store) hasEntrySeqLocked(seq int64) bool {
	for _, e := range s.entries {
		if e.Seq == seq {
			return true
		}
	}
	return false
}

func (s *Store) compactReadStateLocked() {
	if len(s.readSeqs) == 0 {
		return
	}
	existing := make(map[int64]struct{}, len(s.entries))
	for _, e := range s.entries {
		existing[e.Seq] = struct{}{}
	}
	for seq := range s.readSeqs {
		if seq <= s.lastReadSeq {
			delete(s.readSeqs, seq)
			continue
		}
		if _, ok := existing[seq]; !ok {
			delete(s.readSeqs, seq)
		}
	}
	for _, e := range s.entries {
		if e.Seq <= s.lastReadSeq {
			continue
		}
		if _, ok := s.readSeqs[e.Seq]; ok {
			s.lastReadSeq = e.Seq
			delete(s.readSeqs, e.Seq)
		} else {
			break
		}
	}
}

// MarkRead advances the global read cursor monotonically up to seq (or the latest sequence if seq <= 0).
func (s *Store) MarkRead(seq int64) (lastReadSeq int64, latestSeq int64, readSeqs []int64) {
	s.mu.Lock()
	if len(s.entries) > 0 {
		latestSeq = s.entries[len(s.entries)-1].Seq
	} else if s.nextSeq > 1 {
		latestSeq = s.nextSeq - 1
	}
	maxSeq := latestSeq
	if s.nextSeq > 1 && s.nextSeq-1 > maxSeq {
		maxSeq = s.nextSeq - 1
	}
	target := seq
	if target <= 0 {
		target = maxSeq
	}
	if target > maxSeq {
		target = maxSeq
	}
	changed := false
	if target > s.lastReadSeq {
		s.lastReadSeq = target
		s.compactReadStateLocked()
		s.stateRev++
		s.dirty = true
		changed = true
	}
	readSeq := s.lastReadSeq
	readSeqs = s.sortedReadSeqsLocked()
	hook := s.onRead
	s.mu.Unlock()

	if changed {
		_ = s.Flush()
		if hook != nil {
			hook(readSeq, readSeqs)
		}
	}
	return readSeq, latestSeq, readSeqs
}

// MarkEntryRead marks a single log entry sequence number as read, advancing LastReadSeq when contiguous.
func (s *Store) MarkEntryRead(seq int64) (lastReadSeq int64, latestSeq int64, readSeqs []int64) {
	s.mu.Lock()
	if len(s.entries) > 0 {
		latestSeq = s.entries[len(s.entries)-1].Seq
	} else if s.nextSeq > 1 {
		latestSeq = s.nextSeq - 1
	}
	changed := false
	if seq > s.lastReadSeq && seq <= latestSeq && s.hasEntrySeqLocked(seq) {
		if _, exists := s.readSeqs[seq]; !exists {
			s.readSeqs[seq] = struct{}{}
			s.compactReadStateLocked()
			s.stateRev++
			s.dirty = true
			changed = true
		}
	}
	lastReadSeq = s.lastReadSeq
	readSeqs = s.sortedReadSeqsLocked()
	hook := s.onRead
	s.mu.Unlock()

	if changed {
		_ = s.Flush()
		if hook != nil {
			hook(lastReadSeq, readSeqs)
		}
	}
	return lastReadSeq, latestSeq, readSeqs
}

// Query returns newest-first filtered entries along with summary level counts.
func (s *Store) Query(filter QueryFilter) QueryResult {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	} else if limit > maxQueryLimit {
		limit = maxQueryLimit
	}

	lvl := normalizeOptionalLevel(filter.Level)
	cat := Category(strings.ToLower(strings.TrimSpace(string(filter.Category))))
	acc := strings.ToLower(strings.TrimSpace(filter.AccountID))
	sess := strings.TrimSpace(filter.Session)
	q := strings.ToLower(strings.TrimSpace(filter.Q))

	s.mu.RLock()
	snapshot := make([]Entry, len(s.entries))
	copy(snapshot, s.entries)
	var latestSeq int64
	if len(s.entries) > 0 {
		latestSeq = s.entries[len(s.entries)-1].Seq
	} else if s.nextSeq > 1 {
		latestSeq = s.nextSeq - 1
	}
	lastReadSeq := s.lastReadSeq
	readSeqs := s.sortedReadSeqsLocked()
	s.mu.RUnlock()

	var counts LevelCounts
	total := 0
	out := make([]Entry, 0, min(limit, len(snapshot)))
	hasMore := false

	for i := len(snapshot) - 1; i >= 0; i-- {
		e := snapshot[i]
		if !matchesNonLevel(e, cat, acc, sess, q) {
			continue
		}
		counts.All++
		switch e.Level {
		case LevelSuccess:
			counts.Success++
		case LevelError:
			counts.Error++
		case LevelWarning:
			counts.Warning++
		default:
			counts.Info++
		}

		if lvl != "" && e.Level != lvl {
			continue
		}
		total++

		if filter.BeforeSeq > 0 && e.Seq >= filter.BeforeSeq {
			continue
		}
		if len(out) < limit {
			out = append(out, e)
		} else {
			hasMore = true
		}
	}

	return QueryResult{
		Entries:     out,
		Total:       total,
		HasMore:     hasMore,
		LatestSeq:   latestSeq,
		LastReadSeq: lastReadSeq,
		ReadSeqs:    readSeqs,
		Counts:      counts,
	}
}

// Clear removes all entries matching filter (or all entries if filter is empty),
// preserving nextSeq so browser read cursors remain valid.
func (s *Store) Clear(filter QueryFilter) (deleted int, remaining int) {
	lvl := normalizeOptionalLevel(filter.Level)
	cat := Category(strings.ToLower(strings.TrimSpace(string(filter.Category))))
	acc := strings.ToLower(strings.TrimSpace(filter.AccountID))
	sess := strings.TrimSpace(filter.Session)
	q := strings.ToLower(strings.TrimSpace(filter.Q))
	clearAll := lvl == "" && cat == "" && acc == "" && sess == "" && q == ""

	s.mu.Lock()
	if clearAll {
		deleted = len(s.entries)
		s.entries = s.entries[:0]
		remaining = 0
	} else {
		kept := make([]Entry, 0, len(s.entries))
		for _, e := range s.entries {
			matches := matchesNonLevel(e, cat, acc, sess, q) && (lvl == "" || e.Level == lvl)
			if matches {
				deleted++
			} else {
				kept = append(kept, e)
			}
		}
		s.entries = kept
		remaining = len(kept)
	}
	if remaining == 0 {
		var maxSeq int64
		if s.nextSeq > 1 {
			maxSeq = s.nextSeq - 1
		}
		if len(s.readSeqs) > 0 {
			s.readSeqs = make(map[int64]struct{})
			s.dirty = true
		}
		if maxSeq > s.lastReadSeq {
			s.lastReadSeq = maxSeq
			s.dirty = true
		}
	} else if deleted > 0 {
		s.compactReadStateLocked()
	}
	if deleted > 0 || s.dirty {
		s.stateRev++
		s.dirty = true
	}
	needFlush := s.dirty
	hook := s.onClear
	s.mu.Unlock()

	if needFlush {
		_ = s.Flush()
	}
	if deleted > 0 && hook != nil {
		hook()
	}
	return deleted, remaining
}

// Flush synchronously writes any pending changes to disk.
func (s *Store) Flush() error {
	if s.path == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.RLock()
	dirty := s.dirty
	if !dirty {
		s.mu.RUnlock()
		return nil
	}
	snapshot := make([]Entry, len(s.entries))
	copy(snapshot, s.entries)
	nextSeq := s.nextSeq
	lastReadSeq := s.lastReadSeq
	readSeqs := s.sortedReadSeqsLocked()
	rev := s.stateRev
	lastBytes := s.lastBytes
	s.mu.RUnlock()

	payload, err := json.MarshalIndent(persistedFile{
		Version:     1,
		NextSeq:     nextSeq,
		LastReadSeq: lastReadSeq,
		ReadSeqs:    readSeqs,
		Entries:     snapshot,
	}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	if bytes.Equal(payload, lastBytes) {
		s.mu.Lock()
		s.dirty = false
		s.mu.Unlock()
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		if err2 := os.WriteFile(s.path, payload, 0o600); err2 != nil {
			return err2
		}
	} else if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		if err2 := os.WriteFile(s.path, payload, 0o600); err2 != nil {
			return err2
		}
	}

	s.mu.Lock()
	s.lastBytes = payload
	// Only clear dirty if no newer entries or read state updates arrived after our snapshot.
	if s.stateRev == rev {
		s.dirty = false
	}
	s.mu.Unlock()
	return nil
}

// Shutdown stops the background saver and flushes any pending entries to disk.
func (s *Store) Shutdown() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		<-s.doneCh
		_ = s.Flush()
	})
}

func (s *Store) saveLoop() {
	defer close(s.doneCh)
	for {
		select {
		case <-s.stopCh:
			return
		case <-s.saveCh:
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-s.stopCh:
				timer.Stop()
				return
			case <-timer.C:
			}
			_ = s.Flush()
		}
	}
}

func (s *Store) triggerSave() {
	if s.path == "" {
		return
	}
	select {
	case s.saveCh <- struct{}{}:
	default:
	}
}

func (s *Store) load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		return
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return
	}
	var parsed persistedFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return
	}
	var maxSeq int64
	loaded := make([]Entry, 0, len(parsed.Entries))
	mutated := false
	for _, e := range parsed.Entries {
		if e.Action == "system.started" {
			if e.Seq > maxSeq {
				maxSeq = e.Seq
			}
			mutated = true
			continue
		}
		if (e.Action == "jasna.task_cancelled" || e.Action == "download.cancelled") && e.Level == LevelWarning {
			e.Level = LevelInfo
			mutated = true
		}
		e.Level = normalizeLevel(e.Level)
		e.Category = normalizeCategory(e.Category)
		if e.Seq <= 0 {
			maxSeq++
			e.Seq = maxSeq
		} else if e.Seq > maxSeq {
			maxSeq = e.Seq
		}
		if e.ID == "" {
			e.ID = fmt.Sprintf("evt_%d_%s", e.Seq, randomHex4())
		}
		loaded = append(loaded, e)
	}
	if len(loaded) > s.maxEntries {
		loaded = loaded[len(loaded)-s.maxEntries:]
	}
	nextSeq := parsed.NextSeq
	if nextSeq <= maxSeq {
		nextSeq = maxSeq + 1
	}
	if nextSeq <= 0 {
		nextSeq = 1
	}
	lastRead := parsed.LastReadSeq
	if lastRead < 0 {
		lastRead = 0
	}
	if nextSeq > 1 && lastRead > nextSeq-1 {
		lastRead = nextSeq - 1
	}
	s.entries = loaded
	s.nextSeq = nextSeq
	s.lastReadSeq = lastRead
	s.readSeqs = make(map[int64]struct{}, len(parsed.ReadSeqs))
	for _, seq := range parsed.ReadSeqs {
		if seq > s.lastReadSeq {
			s.readSeqs[seq] = struct{}{}
		} else {
			mutated = true
		}
	}
	s.compactReadStateLocked()
	if mutated || s.lastReadSeq != parsed.LastReadSeq || len(s.readSeqs) != len(parsed.ReadSeqs) {
		s.dirty = true
	} else {
		s.lastBytes = data
	}
}

func matchesNonLevel(e Entry, cat Category, acc, sess, q string) bool {
	if cat != "" && e.Category != cat {
		return false
	}
	if acc != "" && acc != "all" {
		if strings.ToLower(e.AccountID) != acc {
			return false
		}
	}
	if sess != "" {
		if e.Session != sess && e.SessionName != sess {
			return false
		}
	}
	if q != "" {
		if !strings.Contains(strings.ToLower(e.Title), q) &&
			!strings.Contains(strings.ToLower(e.Detail), q) &&
			!strings.Contains(strings.ToLower(e.SessionName), q) &&
			!strings.Contains(strings.ToLower(e.Session), q) &&
			!strings.Contains(strings.ToLower(e.AccountName), q) &&
			!strings.Contains(strings.ToLower(e.Action), q) {
			return false
		}
	}
	return true
}

func normalizeLevel(l Level) Level {
	switch strings.ToLower(strings.TrimSpace(string(l))) {
	case string(LevelSuccess):
		return LevelSuccess
	case string(LevelError):
		return LevelError
	case string(LevelWarning):
		return LevelWarning
	default:
		return LevelInfo
	}
}

func normalizeOptionalLevel(l Level) Level {
	s := strings.ToLower(strings.TrimSpace(string(l)))
	if s == "" || s == "all" {
		return ""
	}
	return normalizeLevel(Level(s))
}

func normalizeCategory(c Category) Category {
	s := strings.ToLower(strings.TrimSpace(string(c)))
	if s == "" {
		return CategorySystem
	}
	return Category(s)
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

func randomHex4() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// FormatPlainText formats log entries into a human-readable line-based export format.
func FormatPlainText(entries []Entry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	for _, e := range entries {
		ts := e.Timestamp.Local().Format("2006-01-02 15:04:05")
		lvl := strings.ToUpper(string(e.Level))
		cat := string(e.Category)

		var scopeParts []string
		if e.AccountName != "" {
			scopeParts = append(scopeParts, e.AccountName)
		} else if e.AccountID != "" {
			scopeParts = append(scopeParts, e.AccountID)
		}
		if e.SessionName != "" {
			scopeParts = append(scopeParts, e.SessionName)
		} else if e.Session != "" {
			scopeParts = append(scopeParts, e.Session)
		}

		scope := ""
		if len(scopeParts) > 0 {
			scope = " [" + strings.Join(scopeParts, "/") + "]"
		}
		fmt.Fprintf(&b, "[%s] [%s] [%s]%s %s", ts, lvl, cat, scope, e.Title)
		if e.Detail != "" {
			cleanDetail := strings.ReplaceAll(strings.TrimSpace(e.Detail), "\r\n", "\n")
			cleanDetail = strings.ReplaceAll(cleanDetail, "\n", " | ")
			fmt.Fprintf(&b, " — %s", cleanDetail)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
