package jasna

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"colab-web/internal/config"
)

func TestResolveDownloadItems(t *testing.T) {
	req := SubmitDownloadRequest{
		TargetDir: "/content/custom-videos/",
		URLs: []string{
			"https://cdn.example.com/clip.mp4?token=1",
			"https://cdn2.example.com/clip.mp4?token=2",
			"https://cdn3.example.com/raw/file?id=99 | my-named-clip.mkv",
			"https://cdn4.example.com/v/clip.mp4",
			"# comment line ignored",
			"",
		},
		Concurrency: 9,
	}

	items, err := ResolveDownloadItems(&req)
	if err != nil {
		t.Fatalf("expected valid batch request, got %v", err)
	}
	if req.TargetDir != "/content/custom-videos" {
		t.Fatalf("expected cleaned target_dir /content/custom-videos, got %q", req.TargetDir)
	}
	if req.Concurrency != 4 {
		t.Fatalf("expected clamped concurrency 4, got %d", req.Concurrency)
	}
	if len(items) != 4 {
		t.Fatalf("expected 4 resolved items, got %d", len(items))
	}

	wantPaths := []string{
		"/content/custom-videos/clip.mp4",
		"/content/custom-videos/clip_2.mp4",
		"/content/custom-videos/my-named-clip.mkv",
		"/content/custom-videos/clip_3.mp4",
	}
	for i, want := range wantPaths {
		if items[i].OutputPath != want {
			t.Fatalf("item %d output_path = %q, want %q", i, items[i].OutputPath, want)
		}
	}

	// Default concurrency when omitted
	reqDefault := SubmitDownloadRequest{
		TargetDir: "",
		Items:     []DownloadItemInput{{URL: "http://example.com/one.mp4"}},
	}
	if _, err := ResolveDownloadItems(&reqDefault); err != nil {
		t.Fatalf("expected default target_dir/concurrency request to pass, got %v", err)
	}
	if reqDefault.TargetDir != "/content/jasna-inputs" || reqDefault.Concurrency != 2 {
		t.Fatalf("unexpected defaults: dir=%q conc=%d", reqDefault.TargetDir, reqDefault.Concurrency)
	}

	// Invalid cases
	tooMany := make([]string, 0, maxDownloadBatchURLs+1)
	for i := 0; i <= maxDownloadBatchURLs; i++ {
		tooMany = append(tooMany, "https://example.com/v.mp4")
	}
	invalid := []struct {
		name string
		req  SubmitDownloadRequest
	}{
		{"empty urls", SubmitDownloadRequest{TargetDir: "/content/v"}},
		{"too many urls", SubmitDownloadRequest{TargetDir: "/content/v", URLs: tooMany}},
		{"ftp rejected", SubmitDownloadRequest{TargetDir: "/content/v", URLs: []string{"ftp://example.com/a.mp4"}}},
		{"url whitespace", SubmitDownloadRequest{TargetDir: "/content/v", URLs: []string{"https://example.com/a b.mp4"}}},
		{"relative target_dir", SubmitDownloadRequest{TargetDir: "content/v", URLs: []string{"https://example.com/a.mp4"}}},
		{"dotdot traversal", SubmitDownloadRequest{TargetDir: "/content/../etc", URLs: []string{"https://example.com/a.mp4"}}},
	}
	for _, tc := range invalid {
		r := tc.req
		if _, err := ResolveDownloadItems(&r); err == nil {
			t.Fatalf("case %s: expected error, got nil", tc.name)
		}
	}
}

func TestDownloadScriptSkipProbeAndSync(t *testing.T) {
	embedded, err := ReadAsset("download.sh")
	if err != nil {
		t.Fatalf("failed reading embedded download.sh: %v", err)
	}
	if strings.Contains(embedded, "\r") {
		t.Fatalf("embedded download.sh contains CR bytes")
	}
	if !strings.Contains(embedded, "--skip-probe") {
		t.Fatalf("expected embedded download.sh to support --skip-probe")
	}

	standalonePath := filepath.Join("..", "..", "scripts", "jasna-colab", "download.sh")
	rawStandalone, err := os.ReadFile(standalonePath)
	if err != nil {
		t.Fatalf("failed reading %s: %v", standalonePath, err)
	}
	if strings.Contains(string(rawStandalone), "\r") {
		t.Fatalf("%s contains CR bytes", standalonePath)
	}
	if string(rawStandalone) != embedded {
		t.Fatalf("standalone %s diverged from embedded internal/jasna/assets/download.sh", standalonePath)
	}
}

func TestSubmitDownloadBatchRequiresOnlineSession(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := &spyRunner{}
	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	if _, err := mgr.SubmitDownloadBatch(context.Background(), "missing-g4", SubmitDownloadRequest{
		TargetDir: "/content/downloads",
		URLs:      []string{"https://example.com/clip.mp4"},
	}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session SubmitDownloadBatch to fail cleanly, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls for missing session, got %v", runner.calls)
	}
}
