package config

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreUpdateUnlocksOnCallbackPanic(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	func() {
		defer func() {
			_ = recover()
		}()
		_, _ = store.Update(func(c *AppConfig) {
			panic("boom inside callback")
		})
	}()

	done := make(chan AppConfig, 1)
	go func() {
		done <- store.Get()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Store.Get deadlocked after panic inside Store.Update callback")
	}
}

func TestBuildHTTPClientForProxyReusesTransportAndSetsIdleTimeout(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}

	c1, err := store.BuildHTTPClientForProxy("http://127.0.0.1:7890", "", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := store.BuildHTTPClientForProxy("http://127.0.0.1:7890", "", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t1, ok1 := c1.Transport.(*http.Transport)
	t2, ok2 := c2.Transport.(*http.Transport)
	if !ok1 || !ok2 {
		t.Fatalf("expected *http.Transport, got %T and %T", c1.Transport, c2.Transport)
	}
	if t1 != t2 {
		t.Fatalf("expected repeated BuildHTTPClientForProxy with same proxy to reuse *http.Transport")
	}
	if t1.IdleConnTimeout <= 0 {
		t.Fatalf("expected positive IdleConnTimeout, got %v", t1.IdleConnTimeout)
	}

	e1, err := store.BuildHTTPClientForProxy("", "", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := store.BuildHTTPClientForProxy("", "", 12*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	et1, _ := e1.Transport.(*http.Transport)
	et2, _ := e2.Transport.(*http.Transport)
	if et1 != et2 {
		t.Fatalf("expected repeated BuildHTTPClientForProxy without proxy to reuse *http.Transport")
	}
	if et1 == t1 {
		t.Fatalf("expected distinct proxies to use distinct pooled *http.Transport")
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Store.Close failed: %v", err)
	}
}
