package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jasna-studio/internal/eventlog"
)

func TestLogsReadStateAPIAndSSEBroadcast(t *testing.T) {
	evtStore := eventlog.NewStore(filepath.Join(t.TempDir(), "event-logs.json"), 50)
	defer evtStore.Shutdown()

	evtStore.Add(eventlog.Entry{Level: eventlog.LevelInfo, Category: eventlog.CategorySystem, Title: "log-1"})
	evtStore.Add(eventlog.Entry{Level: eventlog.LevelSuccess, Category: eventlog.CategoryDevice, Title: "log-2"})

	srv := New(Options{
		EventLog:  evtStore,
		UIHandler: http.NotFoundHandler(),
	})

	// 1. Initial GET /api/logs returns last_read_seq = 0 and latest_seq = 2.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/logs?limit=20", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/logs status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listRes eventlog.QueryResult
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatal(err)
	}
	if listRes.LastReadSeq != 0 || listRes.LatestSeq != 2 {
		t.Fatalf("unexpected initial log cursors: last_read=%d latest=%d", listRes.LastReadSeq, listRes.LatestSeq)
	}

	// 2. Connect SSE stream and verify initial logs_snapshot includes last_read_seq = 0.
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/events/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	type sseMsg struct {
		event string
		data  string
	}
	msgCh := make(chan sseMsg, 32)
	go func() {
		var curEvent string
		var curData strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if curEvent != "" || curData.Len() > 0 {
					msgCh <- sseMsg{event: curEvent, data: curData.String()}
					curEvent = ""
					curData.Reset()
				}
				continue
			}
			if strings.HasPrefix(line, "event:") {
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				curData.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
	}()

	waitEvent := func(target string) sseMsg {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case msg := <-msgCh:
				if msg.event == target {
					return msg
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE event %q", target)
			}
		}
	}

	snapMsg := waitEvent("logs_snapshot")
	var snap eventlog.QueryResult
	if err := json.Unmarshal([]byte(snapMsg.data), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.LastReadSeq != 0 || snap.LatestSeq != 2 {
		t.Fatalf("unexpected logs_snapshot cursors: %+v", snap)
	}

	// 3. POST /api/logs/read with explicit seq = 1 advances cursor and emits logs_read.
	postResp, err := http.Post(ts.URL+"/api/logs/read", "application/json", strings.NewReader(`{"seq":1}`))
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/logs/read status=%d", postResp.StatusCode)
	}

	readEvt := waitEvent("logs_read")
	var readPayload struct {
		LastReadSeq int64 `json:"last_read_seq"`
		LatestSeq   int64 `json:"latest_seq"`
	}
	if err := json.Unmarshal([]byte(readEvt.data), &readPayload); err != nil {
		t.Fatal(err)
	}
	if readPayload.LastReadSeq != 1 || readPayload.LatestSeq != 2 {
		t.Fatalf("unexpected logs_read SSE payload: %+v", readPayload)
	}

	// 4. POST /api/logs/read with empty body marks up to latest seq = 2.
	postEmptyResp, err := http.Post(ts.URL+"/api/logs/read", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var markAllBody struct {
		LastReadSeq int64 `json:"last_read_seq"`
		LatestSeq   int64 `json:"latest_seq"`
	}
	if err := json.NewDecoder(postEmptyResp.Body).Decode(&markAllBody); err != nil {
		postEmptyResp.Body.Close()
		t.Fatal(err)
	}
	postEmptyResp.Body.Close()
	if markAllBody.LastReadSeq != 2 || markAllBody.LatestSeq != 2 {
		t.Fatalf("expected mark all read to return 2/2, got %+v", markAllBody)
	}
	readEvt2 := waitEvent("logs_read")
	if err := json.Unmarshal([]byte(readEvt2.data), &readPayload); err != nil {
		t.Fatal(err)
	}
	if readPayload.LastReadSeq != 2 {
		t.Fatalf("expected logs_read SSE seq=2, got %+v", readPayload)
	}

	// 5. Add log-3 then DELETE /api/logs updates last_read_seq in response and SSE logs_cleared.
	evtStore.Add(eventlog.Entry{Level: eventlog.LevelWarning, Category: eventlog.CategoryAlert, Title: "log-3"})
	reqDel, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/logs", nil)
	delResp, err := http.DefaultClient.Do(reqDel)
	if err != nil {
		t.Fatal(err)
	}
	var clearRes struct {
		Deleted     int   `json:"deleted"`
		Remaining   int   `json:"remaining"`
		LatestSeq   int64 `json:"latest_seq"`
		LastReadSeq int64 `json:"last_read_seq"`
	}
	if err := json.NewDecoder(delResp.Body).Decode(&clearRes); err != nil {
		delResp.Body.Close()
		t.Fatal(err)
	}
	delResp.Body.Close()
	if clearRes.Deleted != 3 || clearRes.Remaining != 0 || clearRes.LatestSeq != 3 || clearRes.LastReadSeq != 3 {
		t.Fatalf("unexpected DELETE /api/logs response: %+v", clearRes)
	}
	clearedEvt := waitEvent("logs_cleared")
	var clearedPayload struct {
		LatestSeq   int64 `json:"latest_seq"`
		LastReadSeq int64 `json:"last_read_seq"`
	}
	if err := json.Unmarshal([]byte(clearedEvt.data), &clearedPayload); err != nil {
		t.Fatal(err)
	}
	if clearedPayload.LatestSeq != 3 || clearedPayload.LastReadSeq != 3 {
		t.Fatalf("unexpected logs_cleared SSE payload: %+v", clearedPayload)
	}
}

func TestLogsSingleEntryReadAPIAndSSE(t *testing.T) {
	evtStore := eventlog.NewStore(filepath.Join(t.TempDir(), "single-read-api.json"), 50)
	defer evtStore.Shutdown()

	evtStore.Add(eventlog.Entry{Level: eventlog.LevelInfo, Category: eventlog.CategoryJasna, Action: "jasna.task_cancelled", Title: "已取消任务"})
	evtStore.Add(eventlog.Entry{Level: eventlog.LevelSuccess, Category: eventlog.CategoryDevice, Title: "创建成功"})

	srv := New(Options{
		EventLog:  evtStore,
		UIHandler: http.NotFoundHandler(),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Mark only seq=2 as read (`single: true`).
	resp, err := http.Post(ts.URL+"/api/logs/read", "application/json", strings.NewReader(`{"seq":2,"single":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var res1 struct {
		LastReadSeq int64   `json:"last_read_seq"`
		LatestSeq   int64   `json:"latest_seq"`
		ReadSeqs    []int64 `json:"read_seqs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res1); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if res1.LastReadSeq != 0 || res1.LatestSeq != 2 || len(res1.ReadSeqs) != 1 || res1.ReadSeqs[0] != 2 {
		t.Fatalf("unexpected single read response #1: %+v", res1)
	}

	// 2. Mark seq=1 (`single: true`) -> compacts into last_read_seq=2, read_seqs=[].
	resp2, err := http.Post(ts.URL+"/api/logs/read", "application/json", strings.NewReader(`{"seq":1,"single":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var res2 struct {
		LastReadSeq int64   `json:"last_read_seq"`
		LatestSeq   int64   `json:"latest_seq"`
		ReadSeqs    []int64 `json:"read_seqs"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&res2); err != nil {
		resp2.Body.Close()
		t.Fatal(err)
	}
	resp2.Body.Close()
	if res2.LastReadSeq != 2 || res2.LatestSeq != 2 || len(res2.ReadSeqs) != 0 {
		t.Fatalf("unexpected single read compaction response #2: %+v", res2)
	}
}
