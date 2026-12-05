package eventlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreRingBufferAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "event-logs.json")
	s := NewStore(path, 5)

	for i := 1; i <= 8; i++ {
		s.Add(Entry{
			Level:     LevelInfo,
			Category:  CategorySystem,
			Title:     "event",
			Detail:    string(rune('0' + i)),
			Timestamp: time.Now().Add(time.Duration(i) * time.Second),
		})
	}
	s.Add(Entry{
		Level:    LevelInfo,
		Category: CategorySystem,
		Action:   "system.started",
		Title:    "Colab Web 控制台已启动 (v0.5.0)",
	})
	s.Shutdown()

	reloaded := NewStore(path, 5)
	defer reloaded.Shutdown()

	res := reloaded.Query(QueryFilter{Limit: 10})
	if len(res.Entries) != 4 {
		t.Fatalf("expected 4 retained entries (with legacy system.started stripped), got %d", len(res.Entries))
	}
	for _, e := range res.Entries {
		if e.Action == "system.started" {
			t.Fatalf("expected legacy system.started entry to be stripped on load")
		}
	}
	// Newest first: seq 8..5
	if res.Entries[0].Seq != 8 || res.Entries[3].Seq != 5 {
		t.Fatalf("unexpected seq order: first=%d last=%d", res.Entries[0].Seq, res.Entries[3].Seq)
	}
	if res.LatestSeq != 8 {
		t.Fatalf("expected LatestSeq=8, got %d", res.LatestSeq)
	}

	next := reloaded.Add(Entry{Level: LevelSuccess, Category: CategoryDevice, Title: "after reload"})
	if next.Seq != 10 {
		t.Fatalf("expected monotonic Seq=10 after reload, got %d", next.Seq)
	}
}

func TestStoreQueryFilteringCountsAndPagination(t *testing.T) {
	s := NewStore("", 50)
	defer s.Shutdown()

	s.Add(Entry{Level: LevelSuccess, Category: CategoryDevice, AccountID: "acc1", Session: "acc1::dev1", SessionName: "dev1", Title: "创建成功"})
	s.Add(Entry{Level: LevelError, Category: CategoryJasna, AccountID: "acc1", Session: "acc1::dev1", SessionName: "dev1", Title: "推理失败", Detail: "OOM CUDA error"})
	s.Add(Entry{Level: LevelWarning, Category: CategoryAlert, AccountID: "acc2", Title: "余额预警"})
	s.Add(Entry{Level: LevelError, Category: CategoryDownload, AccountID: "acc1", Session: "acc1::dev2", SessionName: "dev2", Title: "下载失败", Detail: "404 Not Found"})
	s.Add(Entry{Level: LevelInfo, Category: CategorySystem, Title: "系统启动"})

	// Non-level filter (account=acc1) should report accurate level counts across acc1
	errOnly := s.Query(QueryFilter{AccountID: "acc1", Level: LevelError, Limit: 1})
	if errOnly.Counts.All != 3 || errOnly.Counts.Success != 1 || errOnly.Counts.Error != 2 {
		t.Fatalf("unexpected acc1 counts: %+v", errOnly.Counts)
	}
	if errOnly.Total != 2 || !errOnly.HasMore || len(errOnly.Entries) != 1 {
		t.Fatalf("expected total=2, hasMore=true, len=1; got total=%d hasMore=%v len=%d", errOnly.Total, errOnly.HasMore, len(errOnly.Entries))
	}
	if errOnly.Entries[0].Seq != 4 {
		t.Fatalf("expected newest error seq=4, got %d", errOnly.Entries[0].Seq)
	}

	page2 := s.Query(QueryFilter{AccountID: "acc1", Level: LevelError, BeforeSeq: errOnly.Entries[0].Seq, Limit: 1})
	if page2.HasMore || len(page2.Entries) != 1 || page2.Entries[0].Seq != 2 {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// Keyword search in detail
	searchRes := s.Query(QueryFilter{Q: "cuda"})
	if len(searchRes.Entries) != 1 || searchRes.Entries[0].Category != CategoryJasna {
		t.Fatalf("expected CUDA search hit, got %+v", searchRes.Entries)
	}
}

func TestStoreClearPreservesNextSeqAndHooks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs.json")
	s := NewStore(path, 20)
	defer s.Shutdown()

	var addedCount, clearedCount int
	var mu sync.Mutex
	s.SetHooks(
		func(e Entry) {
			mu.Lock()
			addedCount++
			mu.Unlock()
		},
		func() {
			mu.Lock()
			clearedCount++
			mu.Unlock()
		},
	)

	s.Add(Entry{Level: LevelSuccess, Category: CategoryFile, Title: "上传成功"})
	e2 := s.Add(Entry{Level: LevelError, Category: CategoryFile, Title: "上传失败"})

	deleted, remaining := s.Clear(QueryFilter{Level: LevelSuccess})
	if deleted != 1 || remaining != 1 {
		t.Fatalf("expected deleted=1 remaining=1, got %d / %d", deleted, remaining)
	}

	deleted, remaining = s.Clear(QueryFilter{})
	if deleted != 1 || remaining != 0 {
		t.Fatalf("expected full clear deleted=1 remaining=0, got %d / %d", deleted, remaining)
	}

	e3 := s.Add(Entry{Level: LevelInfo, Category: CategorySystem, Title: "新日志"})
	if e3.Seq != e2.Seq+1 {
		t.Fatalf("expected Seq to remain monotonic after clear (%d), got %d", e2.Seq+1, e3.Seq)
	}

	mu.Lock()
	defer mu.Unlock()
	if addedCount != 3 || clearedCount != 2 {
		t.Fatalf("unexpected hook counts: added=%d cleared=%d", addedCount, clearedCount)
	}
}

func TestStoreConcurrencyAndFormatPlainText(t *testing.T) {
	s := NewStore("", 100)
	defer s.Shutdown()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				s.Add(Entry{
					Level:    LevelInfo,
					Category: CategoryJob,
					Title:    "concurrent",
					Detail:   strings.Repeat("x", maxDetailRunes+100),
				})
				_ = s.Query(QueryFilter{Limit: 10})
			}
		}()
	}
	wg.Wait()

	res := s.Query(QueryFilter{Limit: 500})
	if res.LatestSeq != 200 {
		t.Fatalf("expected LatestSeq=200, got %d", res.LatestSeq)
	}
	if len(res.Entries) != 100 {
		t.Fatalf("expected 100 capped entries, got %d", len(res.Entries))
	}
	if len([]rune(res.Entries[0].Detail)) != maxDetailRunes+3 {
		t.Fatalf("expected truncated detail length %d, got %d", maxDetailRunes+3, len([]rune(res.Entries[0].Detail)))
	}

	txt := FormatPlainText([]Entry{{
		Timestamp:   time.Date(2026, 12, 2, 8, 0, 0, 0, time.Local),
		Level:       LevelError,
		Category:    CategoryJasna,
		AccountName: "主账号",
		SessionName: "g4",
		Title:       "任务失败",
		Detail:      "line1\nline2",
	}})
	if !strings.Contains(txt, "[ERROR] [jasna] [主账号/g4] 任务失败 — line1 | line2") {
		t.Fatalf("unexpected plain text export: %q", txt)
	}
}

func TestStoreMarkReadPersistenceAndClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "read-cursor.json")
	s := NewStore(path, 20)

	var hookSeqs []int64
	var mu sync.Mutex
	s.SetReadHook(func(seq int64, _ []int64) {
		mu.Lock()
		hookSeqs = append(hookSeqs, seq)
		mu.Unlock()
	})

	s.Add(Entry{Level: LevelInfo, Category: CategorySystem, Title: "one"})
	s.Add(Entry{Level: LevelInfo, Category: CategorySystem, Title: "two"})
	s.Add(Entry{Level: LevelInfo, Category: CategorySystem, Title: "three"})

	if got := s.LastReadSeq(); got != 0 {
		t.Fatalf("expected initial LastReadSeq=0, got %d", got)
	}

	readSeq, latestSeq, _ := s.MarkRead(2)
	if readSeq != 2 || latestSeq != 3 {
		t.Fatalf("expected readSeq=2 latestSeq=3, got %d / %d", readSeq, latestSeq)
	}

	// Lower seq must be ignored monotonically without triggering hook again.
	readSeq, _, _ = s.MarkRead(1)
	if readSeq != 2 {
		t.Fatalf("expected monotonic LastReadSeq=2, got %d", readSeq)
	}

	// seq <= 0 marks up to latestSeq, and oversized seq clamps to latestSeq.
	readSeq, _, _ = s.MarkRead(999)
	if readSeq != 3 {
		t.Fatalf("expected clamped LastReadSeq=3, got %d", readSeq)
	}
	s.Add(Entry{Level: LevelSuccess, Category: CategoryDevice, Title: "four"})
	readSeq, latestSeq, _ = s.MarkRead(0)
	if readSeq != 4 || latestSeq != 4 {
		t.Fatalf("expected MarkRead(0) to advance to 4/4, got %d / %d", readSeq, latestSeq)
	}

	s.Shutdown()

	reloaded := NewStore(path, 20)
	defer reloaded.Shutdown()
	if got := reloaded.LastReadSeq(); got != 4 {
		t.Fatalf("expected persisted LastReadSeq=4 across restart, got %d", got)
	}
	qRes := reloaded.Query(QueryFilter{Limit: 10})
	if qRes.LastReadSeq != 4 || qRes.LatestSeq != 4 {
		t.Fatalf("unexpected Query result read/latest: %d / %d", qRes.LastReadSeq, qRes.LatestSeq)
	}

	reloaded.Add(Entry{Level: LevelWarning, Category: CategoryAlert, Title: "five"})
	deleted, remaining := reloaded.Clear(QueryFilter{})
	if deleted != 5 || remaining != 0 {
		t.Fatalf("expected full clear 5/0, got %d / %d", deleted, remaining)
	}
	if got := reloaded.LastReadSeq(); got != 5 {
		t.Fatalf("expected full clear to advance LastReadSeq=5, got %d", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hookSeqs) != 3 || hookSeqs[0] != 2 || hookSeqs[1] != 3 || hookSeqs[2] != 4 {
		t.Fatalf("unexpected read hook calls: %v", hookSeqs)
	}
}

func TestStoreMarkEntryReadAndLegacyCancelNormalization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "single-read.json")
	s := NewStore(path, 20)

	s.Add(Entry{Level: LevelInfo, Category: CategorySystem, Title: "one"})
	s.Add(Entry{Level: LevelWarning, Category: CategoryJasna, Action: "jasna.task_cancelled", Title: "已取消任务 · clip.mp4"})
	s.Add(Entry{Level: LevelError, Category: CategoryJasna, Title: "failed"})

	// Mark seq=2 individually: LastReadSeq stays 0 and ReadSeqs == [2].
	lastRead, latest, readSeqs := s.MarkEntryRead(2)
	if lastRead != 0 || latest != 3 || len(readSeqs) != 1 || readSeqs[0] != 2 {
		t.Fatalf("unexpected state after MarkEntryRead(2): lastRead=%d latest=%d readSeqs=%v", lastRead, latest, readSeqs)
	}

	// Mark seq=3 individually: ReadSeqs == [2, 3].
	lastRead, _, readSeqs = s.MarkEntryRead(3)
	if lastRead != 0 || len(readSeqs) != 2 || readSeqs[0] != 2 || readSeqs[1] != 3 {
		t.Fatalf("unexpected state after MarkEntryRead(3): lastRead=%d readSeqs=%v", lastRead, readSeqs)
	}

	// Persist and reload; verify ReadSeqs survives restart and legacy cancelled warning normalizes to info.
	s.Shutdown()

	// Also simulate a legacy persisted warning entry for download.cancelled.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pf persistedFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		t.Fatal(err)
	}
	pf.Entries = append(pf.Entries, Entry{
		ID:       "evt_4_deadbeef",
		Seq:      4,
		Level:    LevelWarning,
		Category: CategoryDownload,
		Action:   "download.cancelled",
		Title:    "已取消批量下载 (dl_1)",
	})
	pf.NextSeq = 5
	updated, err := json.MarshalIndent(pf, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		t.Fatal(err)
	}

	reloaded := NewStore(path, 20)
	defer reloaded.Shutdown()

	qRes := reloaded.Query(QueryFilter{Limit: 10})
	if qRes.LastReadSeq != 0 || len(qRes.ReadSeqs) != 2 || qRes.ReadSeqs[0] != 2 || qRes.ReadSeqs[1] != 3 {
		t.Fatalf("unexpected reloaded read state: lastRead=%d readSeqs=%v", qRes.LastReadSeq, qRes.ReadSeqs)
	}
	for _, e := range qRes.Entries {
		if e.Action == "download.cancelled" && e.Level != LevelInfo {
			t.Fatalf("expected legacy download.cancelled to normalize to info, got %s", e.Level)
		}
	}

	// Marking seq=1 should compact contiguous read entries 1,2,3 into LastReadSeq=3 with empty ReadSeqs.
	lastRead, _, readSeqs = reloaded.MarkEntryRead(1)
	if lastRead != 3 || len(readSeqs) != 0 {
		t.Fatalf("expected compaction to lastRead=3 readSeqs=[], got %d / %v", lastRead, readSeqs)
	}
}
