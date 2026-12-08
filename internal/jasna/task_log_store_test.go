package jasna

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTaskLogStorePersistenceAndWindowsSafeNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "jasna-task-logs")
	store := NewTaskLogStore(dir)

	var rawSB strings.Builder
	for i := 1; i <= 300; i++ {
		rawSB.WriteString(fmt.Sprintf("\x1b[32mline-%d\x1b[0m\r", i))
	}

	cleaned, ok := store.SaveBoth("mt_12345678", "default::vm-alpha", "jasna_aabbccdd", rawSB.String())
	if !ok || cleaned == "" {
		t.Fatalf("expected SaveBoth to succeed, got ok=%v cleaned=%q", ok, cleaned)
	}
	if !store.HasManaged("mt_12345678") {
		t.Fatalf("expected HasManaged true")
	}
	if !store.HasSessionTask("default::vm-alpha", "jasna_aabbccdd") {
		t.Fatalf("expected HasSessionTask true for default::vm-alpha")
	}
	// Canonical session key equivalence ("g4" == "default::g4")
	store.SaveSessionTask("g4", "jasna_11223344", "hello g4")
	if !store.HasSessionTask("default::g4", "jasna_11223344") {
		t.Fatalf("expected canonical session equivalence for g4 and default::g4")
	}

	// Verify no colon appears in any filename on disk (Windows compatibility)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.Contains(ent.Name(), ":") {
			t.Fatalf("filename must not contain colon: %q", ent.Name())
		}
	}

	// Empty / whitespace-only log is ignored
	if _, saved := store.SaveManaged("mt_empty", "   \r\n\t  "); saved {
		t.Fatalf("expected whitespace-only log not to be saved")
	}
	if store.HasManaged("mt_empty") {
		t.Fatalf("expected mt_empty not present")
	}

	// Reload from disk in a fresh store instance
	reloaded := NewTaskLogStore(dir)
	if !reloaded.HasManaged("mt_12345678") || !reloaded.HasSessionTask("default::vm-alpha", "jasna_aabbccdd") {
		t.Fatalf("expected reloaded store to detect existing log files")
	}

	// Tail clamping & LogTailAll
	tail200, ok200 := reloaded.LoadManaged("mt_12345678", 200)
	if !ok200 || len(strings.Split(tail200, "\n")) != 200 {
		t.Fatalf("expected 200 lines from LoadManaged(200), got ok=%v len=%d", ok200, len(strings.Split(tail200, "\n")))
	}
	allText, okAll := reloaded.LoadSessionTask("default::vm-alpha", "jasna_aabbccdd", LogTailAll)
	if !okAll || len(strings.Split(allText, "\n")) != 300 {
		t.Fatalf("expected 300 lines from LoadSessionTask(LogTailAll), got ok=%v len=%d", okAll, len(strings.Split(allText, "\n")))
	}

	// Delete removes from memory and disk
	reloaded.DeleteManaged("mt_12345678")
	reloaded.DeleteSessionTask("default::vm-alpha", "jasna_aabbccdd")
	if reloaded.HasManaged("mt_12345678") || reloaded.HasSessionTask("default::vm-alpha", "jasna_aabbccdd") {
		t.Fatalf("expected deleted keys to report false")
	}
	if _, ok := reloaded.LoadManaged("mt_12345678", 200); ok {
		t.Fatalf("expected deleted managed log to return false on load")
	}
}

func TestTaskLogStoreEvictionCap(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	store := NewTaskLogStore(dir)
	store.maxFiles = 3

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("mt_%08x", i)
		if _, ok := store.SaveManaged(id, fmt.Sprintf("log-%d", i)); !ok {
			t.Fatalf("save %s failed", id)
		}
		p := filepath.Join(dir, managedTaskLogKey(id)+".log")
		ts := base.Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(p, ts, ts)
	}

	if store.HasManaged("mt_00000001") || store.HasManaged("mt_00000002") {
		t.Fatalf("expected oldest logs mt_00000001 and mt_00000002 to be evicted")
	}
	for i := 3; i <= 5; i++ {
		id := fmt.Sprintf("mt_%08x", i)
		if !store.HasManaged(id) {
			t.Fatalf("expected newer log %s to remain", id)
		}
	}
}
