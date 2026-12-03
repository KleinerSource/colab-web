package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/filesvc"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/transport"
)

func newNodesTestServer(t *testing.T) (*Server, *config.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	runner := colab.NewExecRunner(store)
	pool := sshpool.NewPool(runner, store)
	t.Cleanup(pool.Shutdown)

	exec := transport.NewExecutor(pool, store)
	svc := colab.NewService(runner, store)
	t.Cleanup(svc.Shutdown)

	reg := nodes.NewRegistry(store, svc)
	reg.SetProbeFunc(func(_ context.Context, _ string) (nodes.ProbeSummary, error) {
		return nodes.ProbeSummary{Online: true, OSInfo: "Ubuntu 24.04", Arch: "amd64", GPUCount: 1, GPUNames: []string{"RTX 4090"}}, nil
	})
	t.Cleanup(reg.Shutdown)

	fsvc := filesvc.NewService(svc, exec, reg, store)
	jm := jasna.NewManager(runner, store, nil, nil)
	jm.SetSSHPool(pool)
	jm.SetTransport(exec)
	jm.SetRegistry(reg)
	t.Cleanup(jm.Shutdown)

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		NodeReg:   reg,
		Transport: exec,
		FileSvc:   fsvc,
		Jasna:     jm,
		SSHPool:   pool,
		UIHandler: http.NotFoundHandler(),
	})
	return srv, store
}

func TestNodesHealthAndDisabledColab(t *testing.T) {
	srv, store := newNodesTestServer(t)
	_, _ = store.Update(func(c *config.AppConfig) {
		v := false
		c.ColabEnabled = &v
	})
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if payload["product_name"] != "Jasna Studio" {
		t.Fatalf("expected product_name Jasna Studio, got %v", payload["product_name"])
	}
	if payload["colab_enabled"] != false {
		t.Fatalf("expected colab_enabled=false, got %v", payload["colab_enabled"])
	}
	if payload["local_node_supported"] != (runtime.GOOS == "linux") {
		t.Fatalf("unexpected local_node_supported=%v", payload["local_node_supported"])
	}

	// Usage / whoami stay responsive when colab is disabled.
	recUsage := httptest.NewRecorder()
	h.ServeHTTP(recUsage, httptest.NewRequest(http.MethodGet, "/api/usage", nil))
	if recUsage.Code != http.StatusOK {
		t.Fatalf("usage status=%d body=%s", recUsage.Code, recUsage.Body.String())
	}

	recWho := httptest.NewRecorder()
	h.ServeHTTP(recWho, httptest.NewRequest(http.MethodGet, "/api/whoami", nil))
	if recWho.Code != http.StatusOK {
		t.Fatalf("whoami status=%d body=%s", recWho.Code, recWho.Body.String())
	}
}

func TestSSHNodesCRUDAndRedaction(t *testing.T) {
	srv, store := newNodesTestServer(t)
	_, _ = store.Update(func(c *config.AppConfig) {
		v := false
		c.ColabEnabled = &v
	})
	h := srv.Handler()

	// Create SSH node with password and sudo secrets.
	createBody := `{
		"id": "ubuntu_gpu",
		"name": "Ubuntu 4090",
		"enabled": true,
		"host": "10.0.0.8",
		"port": 22,
		"user": "ubuntu",
		"auth_type": "password",
		"password": "super-secret-password",
		"sudo_enabled": true,
		"sudo_password": "secret-sudo-password",
		"work_dir": "~/jasna-work",
		"jasna_root": "~/jasna-pipeline"
	}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/nodes/ssh", bytes.NewBufferString(createBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create ssh status=%d body=%s", rec.Code, rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("super-secret-password")) || bytes.Contains(rec.Body.Bytes(), []byte("secret-sudo-password")) {
		t.Fatalf("secret leaked in create response: %s", rec.Body.String())
	}

	// Verify /api/nodes includes ssh::ubuntu_gpu.
	recNodes := httptest.NewRecorder()
	h.ServeHTTP(recNodes, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	if recNodes.Code != http.StatusOK {
		t.Fatalf("list nodes status=%d body=%s", recNodes.Code, recNodes.Body.String())
	}
	var nodesResp struct {
		Nodes []colab.SessionInfo `json:"nodes"`
	}
	if err := json.Unmarshal(recNodes.Body.Bytes(), &nodesResp); err != nil {
		t.Fatalf("decode nodes: %v", err)
	}
	if len(nodesResp.Nodes) != 1 || nodesResp.Nodes[0].Key != "ssh::ubuntu_gpu" || nodesResp.Nodes[0].Name != "Ubuntu 4090" {
		t.Fatalf("expected ssh::ubuntu_gpu in /api/nodes, got %+v", nodesResp.Nodes)
	}
	if nodesResp.Nodes[0].Capabilities == nil || nodesResp.Nodes[0].Capabilities.HasRuntimeLimit {
		t.Fatalf("expected ssh node to have HasRuntimeLimit=false, got %+v", nodesResp.Nodes[0].Capabilities)
	}

	// Update SSH node omitting password/sudo_password -> preserves existing secrets.
	updateBody := `{
		"name": "Ubuntu 4090 Updated",
		"enabled": true,
		"host": "10.0.0.9",
		"port": 2222,
		"user": "ubuntu",
		"auth_type": "password",
		"sudo_enabled": true
	}`
	recUp := httptest.NewRecorder()
	h.ServeHTTP(recUp, httptest.NewRequest(http.MethodPut, "/api/nodes/ssh/ubuntu_gpu", bytes.NewBufferString(updateBody)))
	if recUp.Code != http.StatusOK {
		t.Fatalf("update ssh status=%d body=%s", recUp.Code, recUp.Body.String())
	}
	var upResp struct {
		Node config.SSHNodeConfig `json:"node"`
	}
	if err := json.Unmarshal(recUp.Body.Bytes(), &upResp); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	if !upResp.Node.HasPassword || upResp.Node.Password != "" {
		t.Fatalf("expected preserved redacted password, got %+v", upResp.Node)
	}
	if !upResp.Node.SudoEnabled || !upResp.Node.HasSudoPassword || upResp.Node.SudoPassword != "" {
		t.Fatalf("expected preserved redacted sudo_password, got %+v", upResp.Node)
	}

	// Clear sudo_password explicitly while keeping sudo_enabled=true.
	clearSudoBody := `{
		"name": "Ubuntu 4090 Updated",
		"enabled": true,
		"host": "10.0.0.9",
		"port": 2222,
		"user": "ubuntu",
		"auth_type": "password",
		"sudo_enabled": true,
		"clear_sudo_password": true
	}`
	recClear := httptest.NewRecorder()
	h.ServeHTTP(recClear, httptest.NewRequest(http.MethodPut, "/api/nodes/ssh/ubuntu_gpu", bytes.NewBufferString(clearSudoBody)))
	if recClear.Code != http.StatusOK {
		t.Fatalf("clear sudo password status=%d body=%s", recClear.Code, recClear.Body.String())
	}
	var clearResp struct {
		Node config.SSHNodeConfig `json:"node"`
	}
	if err := json.Unmarshal(recClear.Body.Bytes(), &clearResp); err != nil {
		t.Fatalf("decode clear sudo response: %v", err)
	}
	if clearResp.Node.HasSudoPassword {
		t.Fatalf("expected HasSudoPassword=false after clear_sudo_password, got %+v", clearResp.Node)
	}

	// Preflight for disabled/missing node returns 400 clearly.
	recPreMissing := httptest.NewRecorder()
	h.ServeHTTP(recPreMissing, httptest.NewRequest(http.MethodGet, "/api/nodes/ssh::missing_node/jasna/preflight", nil))
	if recPreMissing.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing ssh preflight, got %d body=%s", recPreMissing.Code, recPreMissing.Body.String())
	}

	// Delete SSH node.
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/nodes/ssh/ubuntu_gpu", nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete ssh status=%d body=%s", recDel.Code, recDel.Body.String())
	}
}

func TestLocalNodeConfigEndpoint(t *testing.T) {
	srv, _ := newNodesTestServer(t)
	h := srv.Handler()

	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/nodes/local", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("get local node status=%d body=%s", recGet.Code, recGet.Body.String())
	}

	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, "/api/nodes/local", bytes.NewBufferString(`{
		"enabled": true,
		"name": "Local Workstation",
		"work_dir": "~/jasna-work",
		"jasna_root": "~/jasna-pipeline",
		"max_concurrent": 2
	}`)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("put local node status=%d body=%s", recPut.Code, recPut.Body.String())
	}

	recGet2 := httptest.NewRecorder()
	h.ServeHTTP(recGet2, httptest.NewRequest(http.MethodGet, "/api/nodes/local", nil))
	var out struct {
		Node config.LocalNodeConfig `json:"node"`
	}
	if err := json.Unmarshal(recGet2.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode local node: %v", err)
	}
	if !out.Node.Enabled || out.Node.Name != "Local Workstation" || out.Node.MaxConcurrent != 2 {
		t.Fatalf("unexpected local node persisted state: %+v", out.Node)
	}
}

func TestNonColabNodesRejectDriveMountAndEmitSnapshotWithColab(t *testing.T) {
	srv, store := newNodesTestServer(t)
	h := srv.Handler()

	// Reject drive_mount on SSH node create
	recSSH := httptest.NewRecorder()
	h.ServeHTTP(recSSH, httptest.NewRequest(http.MethodPost, "/api/nodes/ssh", bytes.NewBufferString(`{
		"name": "Bad SSH",
		"enabled": true,
		"host": "10.0.0.2",
		"user": "root",
		"auth_type": "managed_key",
		"jasna_override": {"upload_mode": "drive_mount"}
	}`)))
	if recSSH.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when SSH node sets upload_mode=drive_mount, got %d body=%s", recSSH.Code, recSSH.Body.String())
	}

	// Reject drive_mount on Local node update
	recLocal := httptest.NewRecorder()
	h.ServeHTTP(recLocal, httptest.NewRequest(http.MethodPut, "/api/nodes/local", bytes.NewBufferString(`{
		"enabled": true,
		"name": "Local",
		"jasna_override": {"upload_mode": "drive_mount"}
	}`)))
	if recLocal.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when Local node sets upload_mode=drive_mount, got %d body=%s", recLocal.Code, recLocal.Body.String())
	}

	// Reject interactive /drivemount-guide and /drivemount/start on SSH and Local nodes
	for _, path := range []string{
		"/api/sessions/ssh::n1/drivemount-guide",
		"/api/sessions/ssh::n1/drivemount/start",
		"/api/sessions/ssh::n1/drivemount/confirm",
		"/api/sessions/local::host/drivemount-guide",
		"/api/sessions/local::host/drivemount/start",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{}`)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	// Verify Registry.EmitSnapshotWithColab immediately emits non-orphan Colab sessions alongside SSH nodes without blocking
	colabOn := true
	if _, err := store.Update(func(c *config.AppConfig) {
		c.ColabEnabled = &colabOn
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:       "n1",
		Name:     "SSH 1",
		Enabled:  true,
		Host:     "10.0.0.3",
		User:     "root",
		AuthType: config.SSHAuthManagedKey,
	}); err != nil {
		t.Fatal(err)
	}
	var got []colab.SessionInfo
	srv.nodeReg.SetChangeHook(func(list []colab.SessionInfo) {
		got = append([]colab.SessionInfo(nil), list...)
	})
	srv.nodeReg.EmitSnapshotWithColab([]colab.SessionInfo{
		{Name: "gpu1", Endpoint: "m-s-fresh", Status: "IDLE", IsOrphan: false},
	})
	if len(got) == 0 {
		t.Fatalf("expected EmitSnapshotWithColab to emit sessions")
	}
	foundSSH := false
	foundColab := false
	for _, s := range got {
		if s.Key == "ssh::n1" && s.Provider == "ssh" {
			foundSSH = true
		}
		if s.Name == "gpu1" && !s.IsOrphan {
			foundColab = true
		}
	}
	if !foundSSH || !foundColab {
		t.Fatalf("expected both ssh::n1 and fresh gpu1 in emitted snapshot, got %+v", got)
	}
}
