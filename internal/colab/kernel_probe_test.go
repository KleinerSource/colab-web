package colab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

func TestParseJupyterKernelsPayload(t *testing.T) {
	t.Run("array with busy and idle prefers busy and sums connections", func(t *testing.T) {
		body := []byte(`[
			{"id":"k-idle","name":"python3","execution_state":"idle","last_activity":"2026-12-06T14:50:00Z","connections":1},
			{"id":"k-busy","name":"python3","execution_state":"busy","last_activity":"2026-12-06T14:40:00.123456Z","connections":2}
		]`)
		probe, err := parseJupyterKernelsPayload(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !probe.OK || probe.Status != ColabKernelStatusBusy {
			t.Fatalf("expected OK & BUSY, got %+v", probe)
		}
		if probe.KernelID != "k-busy" {
			t.Fatalf("expected k-busy, got %q", probe.KernelID)
		}
		if probe.Connections != 3 {
			t.Fatalf("expected 3 connections, got %d", probe.Connections)
		}
		if probe.LastActivity == nil || probe.LastActivity.UTC().Format(time.RFC3339) != "2026-12-06T14:40:00Z" {
			t.Fatalf("unexpected last activity: %v", probe.LastActivity)
		}
	})

	t.Run("single object compatibility", func(t *testing.T) {
		body := []byte(`{"id":"k-single","name":"python3","execution_state":"idle","last_activity":"2026-12-06T14:39:19.265765Z","connections":1}`)
		probe, err := parseJupyterKernelsPayload(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !probe.OK || probe.Status != ColabKernelStatusIdle || probe.KernelID != "k-single" || probe.Connections != 1 {
			t.Fatalf("unexpected probe: %+v", probe)
		}
	})

	t.Run("starting state", func(t *testing.T) {
		body := []byte(`[{"id":"k-start","name":"python3","execution_state":"starting","last_activity":"2026-12-06T14:39:19Z","connections":0}]`)
		probe, err := parseJupyterKernelsPayload(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !probe.OK || probe.Status != ColabKernelStatusStarting || probe.KernelID != "k-start" {
			t.Fatalf("unexpected starting probe: %+v", probe)
		}
	})

	t.Run("empty array returns NO_KERNEL", func(t *testing.T) {
		probe, err := parseJupyterKernelsPayload([]byte(`[]`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !probe.OK || probe.Status != ColabKernelStatusNoKernel {
			t.Fatalf("expected NO_KERNEL, got %+v", probe)
		}
	})

	t.Run("invalid JSON or non-kernel object returns error", func(t *testing.T) {
		if _, err := parseJupyterKernelsPayload([]byte(`not json`)); err == nil {
			t.Fatal("expected error for invalid json")
		}
		if _, err := parseJupyterKernelsPayload([]byte(`{"error":"unauthorized"}`)); err == nil {
			t.Fatal("expected error for non-kernel json object")
		}
	})
}

func TestServiceRuntimeKernelProbeIntegration(t *testing.T) {
	var (
		statusCode  atomic.Int32
		kernelState atomic.Value
		gotToken    atomic.Value
		gotAgent    atomic.Value
	)
	statusCode.Store(http.StatusOK)
	kernelState.Store("idle")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/kernels" {
			http.NotFound(w, r)
			return
		}
		gotToken.Store(r.Header.Get("X-Colab-Runtime-Proxy-Token"))
		gotAgent.Store(r.Header.Get("X-Colab-Client-Agent"))
		code := int(statusCode.Load())
		if code != http.StatusOK {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"denied"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"kernel-abc-123","name":"python3","execution_state":"` + kernelState.Load().(string) + `","last_activity":"2026-12-06T14:39:19.265765Z","connections":1}]`))
	}))
	defer srv.Close()

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	sessionsJSON, err := json.Marshal(map[string]any{
		"g4": map[string]any{
			"name":        "g4",
			"endpoint":    "m-s-abc123",
			"accelerator": "T4",
			"variant":     "GPU",
			"url":         srv.URL,
			"token":       "secret-proxy-token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessFile, sessionsJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &stopTrackRunner{}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	var localBusy atomic.Bool
	localBusy.Store(true)
	svc.SetActivityProvider(func(sessionKey string) (bool, string) {
		if sessionKey == "g4" && localBusy.Load() {
			return true, "Jasna 任务"
		}
		return false, ""
	})

	ctx := context.Background()

	// Scenario 1: /api/kernels returns idle + activityProvider returns "Jasna 任务"
	list, err := svc.ListSessionsWithOptions(ctx, true)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSessionsWithOptions failed: err=%v list=%+v", err, list)
	}
	s1 := list[0]
	if gotToken.Load() != "secret-proxy-token" || gotAgent.Load() != "colab-cli" {
		t.Fatalf("unexpected probe headers: token=%v agent=%v", gotToken.Load(), gotAgent.Load())
	}
	if s1.Status != "BUSY" || s1.Running != "Jasna 任务" {
		t.Fatalf("expected Status=BUSY Running='Jasna 任务', got Status=%q Running=%q", s1.Status, s1.Running)
	}
	if s1.ColabKernelStatus != ColabKernelStatusIdle || s1.ColabStatusSource != ColabStatusSourceRuntimeAPI {
		t.Fatalf("expected ColabKernelStatus=IDLE source=runtime_api, got status=%q source=%q", s1.ColabKernelStatus, s1.ColabStatusSource)
	}
	if s1.KernelID != "kernel-abc-123" || s1.ColabKernelConnections != 1 || s1.ColabKernelLastActivity == nil {
		t.Fatalf("expected kernel metadata backfilled, got KernelID=%q conn=%d last=%v", s1.KernelID, s1.ColabKernelConnections, s1.ColabKernelLastActivity)
	}

	// Scenario 2: /api/kernels returns busy, local CLI says IDLE, activityProvider says false
	localBusy.Store(false)
	kernelState.Store("busy")
	st, err := svc.GetSessionStatus(ctx, "g4")
	if err != nil {
		t.Fatalf("GetSessionStatus failed: %v", err)
	}
	if st.Status != "BUSY" || st.Running != "Colab Kernel" {
		t.Fatalf("expected Status=BUSY Running='Colab Kernel', got Status=%q Running=%q", st.Status, st.Running)
	}
	if st.ColabKernelStatus != ColabKernelStatusBusy || st.ColabStatusSource != ColabStatusSourceRuntimeAPI {
		t.Fatalf("expected ColabKernelStatus=BUSY source=runtime_api, got status=%q source=%q", st.ColabKernelStatus, st.ColabStatusSource)
	}
	stopped, errs, err := svc.StopIdleSessions(ctx, "")
	if err != nil || len(errs) != 0 || len(stopped) != 0 || runner.stopCalls.Load() != 0 {
		t.Fatalf("expected StopIdleSessions to skip kernel-busy session, got stopped=%v errs=%v err=%v stopCalls=%d", stopped, errs, err, runner.stopCalls.Load())
	}

	// Scenario 3: /api/kernels returns HTTP 401/500 -> graceful fallback to cli_local
	statusCode.Store(http.StatusUnauthorized)
	listFallback, err := svc.ListSessionsWithOptions(ctx, true)
	if err != nil || len(listFallback) != 1 {
		t.Fatalf("expected ListSessionsWithOptions to succeed on 401 fallback, got err=%v list=%+v", err, listFallback)
	}
	if listFallback[0].ColabStatusSource != ColabStatusSourceCLILocal || listFallback[0].ColabKernelStatus != ColabKernelStatusIdle {
		t.Fatalf("expected fallback cli_local IDLE, got source=%q kernel=%q", listFallback[0].ColabStatusSource, listFallback[0].ColabKernelStatus)
	}
}
