package colab

import (
	"os"
	"path/filepath"
	"testing"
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
