package colab

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryListingAndFiltering(t *testing.T) {
	dir := t.TempDir()
	histDir := filepath.Join(dir, "history")
	if err := os.MkdirAll(histDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsonl := `{"timestamp":"2026-11-30T10:35:53+00:00","event_type":"session_created","accelerator":"T4","variant":"GPU","machine_shape":"HIGH_RAM"}
{"timestamp":"2026-11-30T10:36:10+00:00","event_type":"execution","code":"import torch\nprint(torch.cuda.is_available())"}
{"timestamp":"2026-11-30T10:55:33+00:00","event_type":"session_terminated","reason":"user_requested"}
`
	if err := os.WriteFile(filepath.Join(histDir, "exp1.jsonl"), []byte(jsonl), 0o600); err != nil {
		t.Fatal(err)
	}

	list, err := ListHistorySessions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Session != "exp1" || list[0].Hardware != "T4" || !list[0].Terminated || list[0].EventCount != 3 {
		t.Fatalf("unexpected summary: %+v", list)
	}

	events, err := GetSessionHistory(dir, "exp1", "execution", "torch", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != "execution" {
		t.Fatalf("unexpected filtered events: %+v", events)
	}
}

func TestFindSessionCreatedAt(t *testing.T) {
	dir := t.TempDir()
	histDir := filepath.Join(dir, "history")
	if err := os.MkdirAll(histDir, 0o755); err != nil {
		t.Fatal(err)
	}

	largePayload := strings.Repeat("x", 64*1024)
	g4Content := strings.Join([]string{
		`{"timestamp":"2026-11-29T10:00:00+00:00","event_type":"session_created","endpoint":"ep-old","accelerator":"G4"}`,
		`{"timestamp":"2026-11-29T11:00:00+00:00","event_type":"session_terminated","reason":"pruned"}`,
		`{"timestamp":"2026-11-30T15:27:43.948840+00:00","event_type":"session_created","endpoint":"ep-target","accelerator":"G4"}`,
		`{"timestamp":"2026-11-30T16:00:00+00:00","event_type":"execution","code":"print(1)","outputs":[{"text":"` + largePayload + `"}]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(histDir, "g4-666.jsonl"), []byte(g4Content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Same endpoint recreated later in another named file (or orphan lookup by endpoint).
	orphanContent := `{"timestamp":"2026-12-01T01:02:03+00:00","event_type":"session_created","endpoint":"ep-orphan","accelerator":"L4"}` + "\n"
	if err := os.WriteFile(filepath.Join(histDir, "renamed-device.jsonl"), []byte(orphanContent), 0o600); err != nil {
		t.Fatal(err)
	}

	ts, ok := FindSessionCreatedAt(dir, "g4-666", "ep-target")
	if !ok {
		t.Fatalf("expected to find session_created for ep-target")
	}
	want, _ := time.Parse(time.RFC3339Nano, "2026-11-30T15:27:43.948840+00:00")
	if !ts.Equal(want) {
		t.Fatalf("got %v, want %v", ts, want)
	}

	// Cross-file lookup by endpoint when session name is unknown / orphan.
	tsOrphan, ok := FindSessionCreatedAt(dir, "?", "ep-orphan")
	if !ok {
		t.Fatalf("expected cross-file endpoint lookup to succeed")
	}
	wantOrphan, _ := time.Parse(time.RFC3339, "2026-12-01T01:02:03+00:00")
	if !tsOrphan.Equal(wantOrphan) {
		t.Fatalf("got %v, want %v", tsOrphan, wantOrphan)
	}

	// Missing endpoint should return false.
	if _, ok := FindSessionCreatedAt(dir, "nonexistent", "ep-missing"); ok {
		t.Fatalf("expected missing session to return false")
	}
}

func TestAppendSessionCreatedEvent(t *testing.T) {
	dir := t.TempDir()
	ts := time.Date(2026, 12, 6, 8, 51, 9, 123456000, time.UTC)

	if err := AppendSessionCreatedEvent(dir, "517f47", "gpu-l4-s-ep1", "GPU", "L4", "STANDARD", ts, "reconcile"); err != nil {
		t.Fatalf("AppendSessionCreatedEvent failed: %v", err)
	}
	got, ok := FindSessionCreatedAt(dir, "517f47", "gpu-l4-s-ep1")
	if !ok {
		t.Fatalf("expected appended session_created to be readable")
	}
	if !got.Equal(ts) {
		t.Fatalf("got %v, want %v", got, ts)
	}

	// Second call for the same endpoint must be idempotent and keep original timestamp.
	later := ts.Add(10 * time.Minute)
	if err := AppendSessionCreatedEvent(dir, "517f47", "gpu-l4-s-ep1", "GPU", "L4", "STANDARD", later, "telemetry_uptime"); err != nil {
		t.Fatalf("second AppendSessionCreatedEvent failed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "history", "517f47.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(strings.TrimSpace(string(raw)), "\n") + 1; lines != 1 {
		t.Fatalf("expected idempotent 1 line in history file, got %d:\n%s", lines, string(raw))
	}
	got2, ok := FindSessionCreatedAt(dir, "517f47", "gpu-l4-s-ep1")
	if !ok || !got2.Equal(ts) {
		t.Fatalf("expected original timestamp %v preserved, got %v (ok=%v)", ts, got2, ok)
	}
}
