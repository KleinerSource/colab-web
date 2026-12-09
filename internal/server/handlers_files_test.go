package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/filesvc"
)

type downloadMockSSH struct {
	openReadFn func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error)
}

func (m *downloadMockSSH) Exec(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	return "", "", nil
}

func (m *downloadMockSSH) OpenReadStream(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
	return m.openReadFn(ctx, session, remotePath)
}

func (m *downloadMockSSH) OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error {
	return nil
}

type scriptStep struct {
	data []byte
	err  error
}

type scriptedReadCloser struct {
	steps    []scriptStep
	idx      int
	released bool
}

func (s *scriptedReadCloser) Read(p []byte) (int, error) {
	if s.idx >= len(s.steps) {
		return 0, io.EOF
	}
	step := s.steps[s.idx]
	s.idx++
	n := copy(p, step.data)
	return n, step.err
}

func (s *scriptedReadCloser) Close() error {
	return nil
}

func newDownloadTestServer(t *testing.T, openReadFn func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error)) (*httptest.Server, *eventlog.Store) {
	t.Helper()
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	rawSessions := `{
  "dev1": {
    "name": "dev1",
    "endpoint": "m-s-123",
    "variant": "GPU",
    "accelerator": "T4"
  }
}`
	if err := os.WriteFile(sessFile, []byte(rawSessions), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := colab.NewService(&mockRunner{}, store)
	svc.SetSSHExecutor(&downloadMockSSH{openReadFn: openReadFn})
	evtLog := eventlog.NewStore("", 50)
	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		EventLog:  evtLog,
		UIHandler: http.NotFoundHandler(),
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, evtLog
}

func TestHandleDownloadFileGrowingLog(t *testing.T) {
	payload := bytes.Repeat([]byte("2026-12-06 INFO worker tick\n"), 150) // 4200 bytes > stat size 16
	released := false
	ts, _ := newDownloadTestServer(t, func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
		return 16, io.NopCloser(bytes.NewReader(payload)), func() { released = true }, nil
	})

	resp, err := ts.Client().Get(ts.URL + "/api/sessions/dev1/files/download?path=/content/train.log")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		t.Fatalf("expected no Content-Length for chunked stream, got %q", cl)
	}
	if xSize := resp.Header.Get("X-File-Size"); xSize != "16" {
		t.Fatalf("expected X-File-Size=16, got %q", xSize)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("expected %d bytes matching payload, got %d bytes", len(payload), len(got))
	}
	if !released {
		t.Fatal("expected release callback to be called")
	}
}

func TestHandleDownloadFileShrinkingRotatedLog(t *testing.T) {
	payload := []byte("rotated-new-log-line\n")
	ts, _ := newDownloadTestServer(t, func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
		return 8192, io.NopCloser(bytes.NewReader(payload)), func() {}, nil
	})

	resp, err := ts.Client().Get(ts.URL + "/api/sessions/dev1/files/download?path=/content/app.log")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		t.Fatalf("expected no Content-Length, got %q", cl)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("expected %q, got %q", string(payload), string(got))
	}
}

func TestHandleDownloadFileZeroStatNonEmpty(t *testing.T) {
	payload := []byte("Linux version 6.8.0 (virtual proc file)\n")
	ts, _ := newDownloadTestServer(t, func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
		return 0, io.NopCloser(bytes.NewReader(payload)), func() {}, nil
	})

	resp, err := ts.Client().Get(ts.URL + "/api/sessions/dev1/files/download?path=/proc/version")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("expected %q, got %q", string(payload), string(got))
	}
}

func TestHandleDownloadFileEmptyFile(t *testing.T) {
	ts, _ := newDownloadTestServer(t, func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
		return 0, io.NopCloser(strings.NewReader("")), func() {}, nil
	})

	resp, err := ts.Client().Get(ts.URL + "/api/sessions/dev1/files/download?path=/content/empty.log")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 bytes, got %d", len(got))
	}
}

func TestHandleDownloadFileFirstReadError(t *testing.T) {
	ts, evtLog := newDownloadTestServer(t, func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
		rc := &scriptedReadCloser{
			steps: []scriptStep{
				{err: errors.New("cat: /content/secret.log: Permission denied")},
			},
		}
		return 1024, rc, func() {}, nil
	})

	resp, err := ts.Client().Get(ts.URL + "/api/sessions/dev1/files/download?path=/content/secret.log")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on pre-read error, got %d", resp.StatusCode)
	}
	var payload map[string]string
	if decErr := json.NewDecoder(resp.Body).Decode(&payload); decErr != nil {
		t.Fatalf("expected JSON error response: %v", decErr)
	}
	if !strings.Contains(payload["error"], "Permission denied") {
		t.Fatalf("unexpected error payload: %+v", payload)
	}
	if evtLog.LatestSeq() != 0 {
		t.Fatalf("expected no panic event recorded, got seq=%d", evtLog.LatestSeq())
	}
}

func TestHandleDownloadFileMidStreamErrorAbortsConnection(t *testing.T) {
	ts, evtLog := newDownloadTestServer(t, func(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
		rc := &scriptedReadCloser{
			steps: []scriptStep{
				{data: []byte("first-log-line\n"), err: nil},
				{err: errors.New("ssh stream broke mid-transfer")},
			},
		}
		return 1024, rc, func() {}, nil
	})

	resp, err := ts.Client().Get(ts.URL + "/api/sessions/dev1/files/download?path=/content/live.log")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK before mid-stream abort, got %d", resp.StatusCode)
	}
	_, readErr := io.ReadAll(resp.Body)
	if readErr == nil {
		t.Fatal("expected client read error when server aborts mid-stream with ErrAbortHandler, got clean EOF")
	}
	if evtLog.LatestSeq() != 0 {
		t.Fatalf("expected recoveryMiddleware to pass through ErrAbortHandler without logging panic, got seq=%d", evtLog.LatestSeq())
	}
}

func TestHandleDownloadDirectoryAsZip(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	targetDir := filepath.Join(tmp, "my_folder")
	nestedDir := filepath.Join(targetDir, "nested")
	emptySubDir := filepath.Join(targetDir, "empty_sub")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(emptySubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedFile := filepath.Join(nestedDir, "notes.txt")
	if err := os.WriteFile(nestedFile, []byte("hello folder zip"), 0o644); err != nil {
		t.Fatal(err)
	}

	colabSvc := colab.NewService(&mockRunner{}, store)
	fsvc := filesvc.NewService(colabSvc, nil, nil, store)
	srv := New(Options{
		Store:     store,
		ColabSvc:  colabSvc,
		FileSvc:   fsvc,
		EventLog:  eventlog.NewStore("", 50),
		UIHandler: http.NotFoundHandler(),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	reqURL := ts.URL + "/api/sessions/" + url.PathEscape("local::host") + "/files/download?path=" + url.QueryEscape(targetDir) + "&archive=zip"
	resp, err := ts.Client().Get(reqURL)
	if err != nil {
		t.Fatalf("GET archive=zip failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(bodyBytes))
	}
	if gotCT := resp.Header.Get("Content-Type"); gotCT != "application/zip" {
		t.Fatalf("expected Content-Type application/zip, got %q", gotCT)
	}
	if gotCD := resp.Header.Get("Content-Disposition"); !strings.Contains(gotCD, "my_folder.zip") {
		t.Fatalf("expected Content-Disposition to contain my_folder.zip, got %q", gotCD)
	}

	rawZip, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read zip body: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		t.Fatalf("invalid zip payload: %v", err)
	}

	seenFile := false
	seenEmptyDir := false
	for _, f := range zr.File {
		switch f.Name {
		case "my_folder/nested/notes.txt":
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open zip entry: %v", err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			if string(b) != "hello folder zip" {
				t.Fatalf("unexpected zip file content: %q", string(b))
			}
			seenFile = true
		case "my_folder/empty_sub/":
			seenEmptyDir = true
		}
	}
	if !seenFile || !seenEmptyDir {
		t.Fatalf("missing expected entries (seenFile=%v, seenEmptyDir=%v)", seenFile, seenEmptyDir)
	}
}
