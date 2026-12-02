package eventlog

import (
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
