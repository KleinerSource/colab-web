package jasna

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxArchivedTaskLogs      = 1200
	maxManagedLogExcerptLine = 30
	maxManagedLogExcerptByte = 3072
)

// TaskLogStore persists full terminal Jasna task logs locally on disk (or in memory when dir is empty)
// so logs remain readable after compute nodes are stopped, reclaimed, deleted, or reset.
type TaskLogStore struct {
	mu       sync.Mutex
	dir      string
	mem      map[string]string
	present  map[string]bool
	maxFiles int
}

// NewTaskLogStore initializes a TaskLogStore backed by dir (or in-memory when dir is empty).
func NewTaskLogStore(dir string) *TaskLogStore {
	s := &TaskLogStore{
		dir:      strings.TrimSpace(dir),
		present:  make(map[string]bool),
		maxFiles: maxArchivedTaskLogs,
	}
	if s.dir == "" {
		s.mem = make(map[string]string)
	} else {
		s.scanExisting()
	}
	return s
}

func (s *TaskLogStore) scanExisting() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".log") {
			continue
		}
		key := strings.TrimSuffix(name, ".log")
		if key != "" {
			s.present[key] = true
		}
	}
}

func sha256HexPrefix(raw string, hexLen int) string {
	sum := sha256.Sum256([]byte(raw))
	h := hex.EncodeToString(sum[:])
	if hexLen > 0 && hexLen < len(h) {
		return h[:hexLen]
	}
	return h
}

func sanitizeLogKeySegment(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	changed := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			changed = true
		}
	}
	clean := b.String()
	if clean == "" || changed || len(clean) > 64 {
		prefix := clean
		if len(prefix) > 48 {
			prefix = prefix[:48]
		}
		h := sha256HexPrefix(raw, 12)
		if prefix == "" {
			return h
		}
		return prefix + "_" + h
	}
	return clean
}

func managedTaskLogKey(managedTaskID string) string {
	seg := sanitizeLogKeySegment(managedTaskID)
	if seg == "" {
		return ""
	}
	return "pool_" + seg
}

func sessionTaskLogKey(session, remoteTaskID string) string {
	canon := canonicalSessionKey(session)
	if canon == "" {
		canon = strings.TrimSpace(session)
	}
	taskSeg := sanitizeLogKeySegment(remoteTaskID)
	if canon == "" || taskSeg == "" {
		return ""
	}
	return "node_" + sha256HexPrefix(canon, 16) + "_" + taskSeg
}

// HasManaged reports whether a local log archive exists for managedTaskID.
func (s *TaskLogStore) HasManaged(managedTaskID string) bool {
	if s == nil {
		return false
	}
	key := managedTaskLogKey(managedTaskID)
	if key == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.present[key]
}

// HasSessionTask reports whether a local log archive exists for (session, remoteTaskID).
func (s *TaskLogStore) HasSessionTask(session, remoteTaskID string) bool {
	if s == nil {
		return false
	}
	key := sessionTaskLogKey(session, remoteTaskID)
	if key == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.present[key]
}

// SaveManaged normalizes and persists rawLog under the managed task archive key.
func (s *TaskLogStore) SaveManaged(managedTaskID, rawLog string) (string, bool) {
	return s.SaveBoth(managedTaskID, "", "", rawLog)
}

// SaveSessionTask normalizes and persists rawLog under the session/remote task archive key.
func (s *TaskLogStore) SaveSessionTask(session, remoteTaskID, rawLog string) (string, bool) {
	return s.SaveBoth("", session, remoteTaskID, rawLog)
}

// SaveBoth normalizes rawLog once and persists it under whichever managed/session keys are non-empty.
// Returns the normalized full log text and whether at least one target key was written.
func (s *TaskLogStore) SaveBoth(managedTaskID, session, remoteTaskID, rawLog string) (string, bool) {
	if s == nil {
		return "", false
	}
	cleaned := ClampTailLogText(rawLog, LogTailAll)
	if strings.TrimSpace(cleaned) == "" {
		return "", false
	}
	var keys []string
	if mk := managedTaskLogKey(managedTaskID); mk != "" {
		keys = append(keys, mk)
	}
	if sk := sessionTaskLogKey(session, remoteTaskID); sk != "" {
		keys = append(keys, sk)
	}
	if len(keys) == 0 {
		return "", false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	saved := false
	for _, key := range keys {
		if s.writeKeyLocked(key, cleaned) {
			saved = true
		}
	}
	if saved {
		s.pruneIfNeededLocked()
	}
	return cleaned, saved
}

func (s *TaskLogStore) writeKeyLocked(key, cleaned string) bool {
	if s.dir == "" {
		if s.mem == nil {
			s.mem = make(map[string]string)
		}
		s.mem[key] = cleaned
		s.present[key] = true
		return true
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return false
	}
	target := filepath.Join(s.dir, key+".log")
	tmpPath := target + ".tmp"
	if err := os.WriteFile(tmpPath, []byte(cleaned), 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return false
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return false
	}
	s.present[key] = true
	return true
}

func (s *TaskLogStore) pruneIfNeededLocked() {
	limit := s.maxFiles
	if limit <= 0 || len(s.present) <= limit {
		return
	}
	if s.dir == "" {
		excess := len(s.present) - limit
		for k := range s.mem {
			if excess <= 0 {
				break
			}
			delete(s.mem, k)
			delete(s.present, k)
			excess--
		}
		return
	}

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	type fileEntry struct {
		key     string
		name    string
		modTime time.Time
	}
	files := make([]fileEntry, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".log") {
			continue
		}
		info, iErr := ent.Info()
		if iErr != nil {
			continue
		}
		files = append(files, fileEntry{
			key:     strings.TrimSuffix(ent.Name(), ".log"),
			name:    ent.Name(),
			modTime: info.ModTime(),
		})
	}
	if len(files) <= limit {
		return
	}
	sort.SliceStable(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.Before(files[j].modTime)
		}
		return files[i].name < files[j].name
	})
	excess := len(files) - limit
	for i := 0; i < excess; i++ {
		_ = os.Remove(filepath.Join(s.dir, files[i].name))
		delete(s.present, files[i].key)
	}
}

// LoadManaged loads the locally persisted log for managedTaskID clamped to tailLines.
func (s *TaskLogStore) LoadManaged(managedTaskID string, tailLines int) (string, bool) {
	return s.loadByKey(managedTaskLogKey(managedTaskID), tailLines)
}

// LoadSessionTask loads the locally persisted log for (session, remoteTaskID) clamped to tailLines.
func (s *TaskLogStore) LoadSessionTask(session, remoteTaskID string, tailLines int) (string, bool) {
	return s.loadByKey(sessionTaskLogKey(session, remoteTaskID), tailLines)
}

func (s *TaskLogStore) loadByKey(key string, tailLines int) (string, bool) {
	if s == nil || key == "" {
		return "", false
	}
	tailLines = NormalizeLogTailLines(tailLines)

	s.mu.Lock()
	defer s.mu.Unlock()

	var raw string
	if s.dir == "" {
		val, ok := s.mem[key]
		if !ok {
			delete(s.present, key)
			return "", false
		}
		raw = val
	} else {
		data, err := os.ReadFile(filepath.Join(s.dir, key+".log"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				delete(s.present, key)
			}
			return "", false
		}
		s.present[key] = true
		raw = string(data)
	}
	clamped := ClampTailLogText(raw, tailLines)
	if strings.TrimSpace(clamped) == "" {
		return "", false
	}
	return clamped, true
}

// DeleteManaged removes any archived log for managedTaskID.
func (s *TaskLogStore) DeleteManaged(managedTaskID string) {
	if s == nil {
		return
	}
	key := managedTaskLogKey(managedTaskID)
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteKeyLocked(key)
}

// DeleteManagedBatch removes archived logs for a slice of managedTaskIDs.
func (s *TaskLogStore) DeleteManagedBatch(ids []string) {
	if s == nil || len(ids) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if key := managedTaskLogKey(id); key != "" {
			s.deleteKeyLocked(key)
		}
	}
}

// DeleteSessionTask removes any archived log for (session, remoteTaskID).
func (s *TaskLogStore) DeleteSessionTask(session, remoteTaskID string) {
	if s == nil {
		return
	}
	key := sessionTaskLogKey(session, remoteTaskID)
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteKeyLocked(key)
}

func (s *TaskLogStore) deleteKeyLocked(key string) {
	delete(s.present, key)
	if s.dir == "" {
		delete(s.mem, key)
		return
	}
	_ = os.Remove(filepath.Join(s.dir, key+".log"))
}

func buildManagedLogExcerpt(fullLog string) string {
	excerpt := ClampTailLogText(fullLog, maxManagedLogExcerptLine)
	if len(excerpt) > maxManagedLogExcerptByte {
		excerpt = excerpt[len(excerpt)-maxManagedLogExcerptByte:]
		if idx := strings.IndexByte(excerpt, '\n'); idx >= 0 {
			excerpt = excerpt[idx+1:]
		}
	}
	return strings.TrimSpace(excerpt)
}
