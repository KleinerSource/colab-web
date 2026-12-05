package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/nodes"
)

func TestEnrichSessionsWithRcloneQuotaDoesNotMutateInput(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.Update(func(c *config.AppConfig) {
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
		c.Jasna.DriveDest = "gdrive:Jasna/output"
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	// Seed quota cache via a forced mock rclone-about response on ssh::gpu1 would require ssh node;
	// verify offline / orphan skip behavior plus RcloneConfigured marking and slice non-mutation.
	srv := New(Options{
		Store:    store,
		ColabSvc: colabSvc,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 50),
	})

	input := []colab.SessionInfo{
		{Key: "ssh::gpu1", Name: "GPU-1", Provider: "ssh", Status: "ONLINE"},
		{Key: "ssh::gpu2", Name: "GPU-2", Provider: "ssh", Status: "OFFLINE"},
		{Key: "orphan-1", Name: "Orphan", Status: "IDLE", IsOrphan: true},
	}

	enriched := srv.enrichSessionsWithRcloneQuota(input)
	if len(enriched) != len(input) {
		t.Fatalf("unexpected enriched length %d", len(enriched))
	}
	// Without a live node overview confirming rclone_configured on disk, no node should inherit RcloneConfigured=true.
	if enriched[0].RcloneConfigured {
		t.Fatalf("expected unprobed online node NOT to inherit RcloneConfigured=true from global config")
	}
	if enriched[1].RcloneConfigured {
		t.Fatalf("expected offline node to keep RcloneConfigured=false")
	}
	if enriched[2].RcloneConfigured {
		t.Fatalf("expected orphan session to keep RcloneConfigured=false")
	}
	if input[0].RcloneConfigured {
		t.Fatalf("expected caller slice NOT to be mutated in-place")
	}

	// Ensure /api/nodes HTTP handler responds cleanly.
	req := httptest.NewRequest(http.MethodGet, "/api/nodes", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from GET /api/nodes, got %d", rec.Code)
	}
}
