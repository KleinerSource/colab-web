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
	return s.Save(managedTaskID, "", "", rawLog)
}

// SaveSessionTask normalizes and persists rawLog under the session/remote task archive key.
func (s *TaskLogStore) SaveSessionTask(session, remoteTaskID, rawLog string) (string, bool) {
	return s.Save("", session, remoteTaskID, rawLog)
}

// Save normalizes rawLog once and persists it under a single canonical key
// (preferring managedTaskID over session/remoteTaskID) while removing any duplicate session log.
func (s *TaskLogStore) Save(managedTaskID, session, remoteTaskID, rawLog string) (string, bool) {
	if s == nil {
		return "", false
	}
	cleaned := ClampTailLogText(rawLog, LogTailAll)
	if strings.TrimSpace(cleaned) == "" {
		return "", false
	}
	mk := managedTaskLogKey(managedTaskID)
	sk := sessionTaskLogKey(session, remoteTaskID)
	var targetKey, staleKey string
	switch {
	case mk != "":
		targetKey = mk
		staleKey = sk
	case sk != "":
		targetKey = sk
	default:
		return "", false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.writeKeyLocked(targetKey, cleaned) {
		return "", false
	}
	if staleKey != "" && staleKey != targetKey {
		s.deleteKeyLocked(staleKey)
	}
	s.pruneIfNeededLocked()
	return cleaned, true
}

// PromoteSessionToManaged moves an existing session/remote log archive to the managed task key
// (or removes the session duplicate if the managed archive already exists) and returns its full contents.
func (s *TaskLogStore) PromoteSessionToManaged(managedTaskID, session, remoteTaskID string) (string, bool) {
	if s == nil {
		return "", false
	}
	mk := managedTaskLogKey(managedTaskID)
	sk := sessionTaskLogKey(session, remoteTaskID)
	if mk == "" || sk == "" {
		return "", false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.dir == "" {
		if val, ok := s.mem[mk]; ok {
			s.present[mk] = true
			s.deleteKeyLocked(sk)
			return val, strings.TrimSpace(val) != ""
		}
		if val, ok := s.mem[sk]; ok {
			if strings.TrimSpace(val) == "" {
				s.deleteKeyLocked(sk)
				return "", false
			}
			if s.mem == nil {
				s.mem = make(map[string]string)
			}
			s.mem[mk] = val
			s.present[mk] = true
			s.deleteKeyLocked(sk)
			return val, true
		}
		return "", false
	}

	dst := filepath.Join(s.dir, mk+".log")
	src := filepath.Join(s.dir, sk+".log")
	if s.present[mk] {
		data, err := os.ReadFile(dst)
		if err == nil {
			s.deleteKeyLocked(sk)
			return string(data), strings.TrimSpace(string(data)) != ""
		}
		if errors.Is(err, os.ErrNotExist) {
			delete(s.present, mk)
		} else {
			return "", false
		}
	}

	data, err := os.ReadFile(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			delete(s.present, sk)
		}
		return "", false
	}
	if strings.TrimSpace(string(data)) == "" {
		s.deleteKeyLocked(sk)
		return "", false
	}
	if err := os.Rename(src, dst); err == nil {
		s.present[mk] = true
		delete(s.present, sk)
	} else {
		if !s.writeKeyLocked(mk, string(data)) {
			return "", false
		}
		s.deleteKeyLocked(sk)
	}
	return string(data), true
}

// DeduplicateSessionForManaged ensures at most one archive file (the managed key) exists
// for a managed task paired with (session, remoteTaskID), renaming or deleting the session file.
func (s *TaskLogStore) DeduplicateSessionForManaged(managedTaskID, session, remoteTaskID string) bool {
	if s == nil {
		return false
	}
	mk := managedTaskLogKey(managedTaskID)
	sk := sessionTaskLogKey(session, remoteTaskID)
	if mk == "" || sk == "" || mk == sk {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.present[mk] && s.present[sk] {
		s.deleteKeyLocked(sk)
		return true
	}
	if !s.present[mk] && s.present[sk] {
		if s.dir == "" {
			val, ok := s.mem[sk]
			if !ok {
				delete(s.present, sk)
				return false
			}
			if s.mem == nil {
				s.mem = make(map[string]string)
			}
			s.mem[mk] = val
			s.present[mk] = true
			s.deleteKeyLocked(sk)
			return true
		}
		src := filepath.Join(s.dir, sk+".log")
		dst := filepath.Join(s.dir, mk+".log")
		if err := os.Rename(src, dst); err == nil {
			s.present[mk] = true
			delete(s.present, sk)
			return true
		}
		if _, statErr := os.Stat(dst); statErr == nil {
			s.present[mk] = true
			s.deleteKeyLocked(sk)
			return true
		}
	}
	return false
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
