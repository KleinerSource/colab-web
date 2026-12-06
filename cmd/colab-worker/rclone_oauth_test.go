package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildRcloneAuthorizeArgs(t *testing.T) {
	// 1. Default without custom credentials or scope/hostname
	a1 := buildRcloneAuthorizeArgs("drive", "", "", "", "")
	if len(a1) != 3 || a1[0] != "authorize" || a1[1] != "drive" || a1[2] != "--auth-no-open-browser" {
		t.Fatalf("unexpected default args: %+v", a1)
	}

	// 2. Custom client_id + client_secret only -> 3 positional args before flag
	a2 := buildRcloneAuthorizeArgs("onedrive", "cid_1", "csec_2", "", "")
	if len(a2) != 5 || a2[1] != "onedrive" || a2[2] != "cid_1" || a2[3] != "csec_2" || a2[4] != "--auth-no-open-browser" {
		t.Fatalf("unexpected client credential args: %+v", a2)
	}

	// 3. Scope / hostname + optional client_id -> base64 JSON config arg
	a3 := buildRcloneAuthorizeArgs("drive", "cid_x", "csec_y", "drive.readonly", "")
	if len(a3) != 4 || a3[1] != "drive" || a3[3] != "--auth-no-open-browser" {
		t.Fatalf("unexpected base64 json args: %+v", a3)
	}
	decoded, err := base64.RawStdEncoding.DecodeString(a3[2])
	if err != nil {
		t.Fatalf("failed to decode base64 config: %v", err)
	}
	var cfg map[string]string
	if err := json.Unmarshal(decoded, &cfg); err != nil {
		t.Fatalf("failed to unmarshal config json: %v", err)
	}
	if cfg["scope"] != "drive.readonly" || cfg["client_id"] != "cid_x" || cfg["client_secret"] != "csec_y" {
		t.Fatalf("unexpected decoded config json: %+v", cfg)
	}
}

func TestParseOAuthCallbackInput(t *testing.T) {
	q1, err := parseOAuthCallbackInput("http://127.0.0.1:53682/?code=4%2F0AbC&state=st_123&scope=drive", "st_123")
	if err != nil {
		t.Fatalf("unexpected err for full URL: %v", err)
	}
	if !strings.Contains(q1, "code=4%2F0AbC") || !strings.Contains(q1, "state=st_123") {
		t.Fatalf("unexpected query for full URL: %s", q1)
	}

	q2, err := parseOAuthCallbackInput("?code=xyz999", "fallback_st")
	if err != nil {
		t.Fatalf("unexpected err for query string: %v", err)
	}
	if !strings.Contains(q2, "code=xyz999") || !strings.Contains(q2, "state=fallback_st") {
		t.Fatalf("unexpected query for query string: %s", q2)
	}

	q3, err := parseOAuthCallbackInput("raw_code_only", "st_raw")
	if err != nil {
		t.Fatalf("unexpected err for raw code: %v", err)
	}
	if !strings.Contains(q3, "code=raw_code_only") || !strings.Contains(q3, "state=st_raw") {
		t.Fatalf("unexpected query for raw code: %s", q3)
	}

	if _, err := parseOAuthCallbackInput("http://127.0.0.1:53682/?error=access_denied&error_description=User%20cancelled", "st"); err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("expected access_denied error, got %v", err)
	}
}

func TestExtractOAuthTokenFromAuthorizeOutput(t *testing.T) {
	raw := `2026/12/06 10:00:00 NOTICE: Waiting for code...
Paste the following into your remote machine --->
{
  "access_token": "ya29.test",
  "token_type": "Bearer",
  "refresh_token": "1//test",
  "expiry": "2026-12-06T11:00:00Z"
}
<---End paste`

	tok := extractOAuthTokenFromAuthorizeOutput(raw)
	if tok == "" || strings.Contains(tok, "\n") || !strings.Contains(tok, `"access_token":"ya29.test"`) {
		t.Fatalf("unexpected extracted token: %q", tok)
	}

	rawLine := "info\n{\"access_token\":\"abc\",\"refresh_token\":\"def\"}\n"
	tokLine := extractOAuthTokenFromAuthorizeOutput(rawLine)
	if !strings.Contains(tokLine, `"access_token":"abc"`) {
		t.Fatalf("unexpected line-extracted token: %q", tokLine)
	}

	// Base64-encoded rclone authorize config envelope (with scope passed as base64 config)
	innerToken := `{"access_token":"ya29.b64","token_type":"Bearer","refresh_token":"1//b64","expiry":"2026-12-06T12:00:00Z"}`
	envelopeBytes, _ := json.Marshal(map[string]string{
		"client_id":     "",
		"client_secret": "",
		"token":         innerToken,
	})
	stdB64 := base64.StdEncoding.EncodeToString(envelopeBytes)
	rawB64 := base64.RawStdEncoding.EncodeToString(envelopeBytes)

	for _, enc := range []string{stdB64, rawB64} {
		outWithMarkers := "2026/12/06 03:29:44 NOTICE: Got code\nPaste the following into your remote machine --->\n" + enc + "\n<---End paste\n"
		got := extractOAuthTokenFromAuthorizeOutput(outWithMarkers)
		if !strings.Contains(got, `"access_token":"ya29.b64"`) || !strings.Contains(got, `"refresh_token":"1//b64"`) {
			t.Fatalf("failed to extract token from base64 envelope (%s): got %q", enc, got)
		}
	}

	// Base64 envelope without <---End paste (trailing newline only) and wrapped across lines
	wrapped := stdB64[:24] + "\n" + stdB64[24:]
	noEndMarker := "Paste the following into your remote machine --->\n" + wrapped + "\n"
	if got := extractOAuthTokenFromAuthorizeOutput(noEndMarker); !strings.Contains(got, `"access_token":"ya29.b64"`) {
		t.Fatalf("failed to extract wrapped base64 envelope without end marker: got %q", got)
	}

	// Direct base64-encoded token JSON and plain JSON envelope
	directB64 := base64.StdEncoding.EncodeToString([]byte(innerToken))
	if got := extractOAuthTokenFromAuthorizeOutput("Paste the following into your remote machine --->\n" + directB64 + "\n<---End paste"); !strings.Contains(got, `"access_token":"ya29.b64"`) {
		t.Fatalf("failed to extract direct base64 token: got %q", got)
	}
	if got := extractOAuthTokenFromAuthorizeOutput(string(envelopeBytes)); !strings.Contains(got, `"access_token":"ya29.b64"`) {
		t.Fatalf("failed to extract plain JSON envelope token: got %q", got)
	}
}

func TestFetchLocalAuthRedirectURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://accounts.google.com/o/oauth2/auth?client_id=123&state=abc", http.StatusFound)
	}))
	defer srv.Close()

	got, err := fetchLocalAuthRedirectURL(srv.URL + "/auth?state=abc")
	if err != nil {
		t.Fatalf("fetchLocalAuthRedirectURL failed: %v", err)
	}
	if got != "https://accounts.google.com/o/oauth2/auth?client_id=123&state=abc" {
		t.Fatalf("unexpected redirect URL: %q", got)
	}
}
