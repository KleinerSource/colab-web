package colab

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSessionsOutput(t *testing.T) {
	raw := `
[gpu-a100] m-s-abc123 | Hardware: A100 | Shape: High-RAM | Variant: GPU
[?] m-s-orphan9 | Hardware: CPU | Shape: Standard | Variant: DEFAULT
`
	got := ParseSessionsOutput(raw)
	if len(got) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(got))
	}
	if got[0].Name != "gpu-a100" || got[0].Hardware != "A100" || got[0].IsOrphan {
		t.Fatalf("unexpected first session: %+v", got[0])
	}
	if got[1].Name != "?" || !got[1].IsOrphan || got[1].Accelerator != "NONE" {
		t.Fatalf("unexpected orphan session: %+v", got[1])
	}
	if got[1].ConnectURL == "" {
		t.Fatalf("expected ConnectURL even for orphan session")
	}
}

func TestParseStatusOutput(t *testing.T) {
	raw := `
[dev1] m-s-111 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: BUSY (train.py)
  Last Execution: train.py | Cell: Train Loop at 2026-11-30T10:00:00Z
[dev2] m-s-222 | Hardware: CPU | Shape: Standard | Variant: DEFAULT | Status: IDLE
`
	got := ParseStatusOutput(raw)
	if len(got) != 2 {
		t.Fatalf("expected 2 status rows, got %d", len(got))
	}
	if got[0].Status != "BUSY" || got[0].Running != "train.py" {
		t.Fatalf("expected BUSY (train.py), got %+v", got[0])
	}
	if got[0].LastExecution == nil || got[0].LastExecution.Cell != "Train Loop" || got[0].LastExecution.File != "train.py" {
		t.Fatalf("unexpected LastExecution: %+v", got[0].LastExecution)
	}
	if got[1].Status != "IDLE" {
		t.Fatalf("expected IDLE, got %s", got[1].Status)
	}
}

func TestParseUsageOutput(t *testing.T) {
	raw := `Current balance: 45.50 compute units
Usage rate: 2.50/hr
Active assignments: 1`
	u, err := ParseUsageOutput(raw, 50.0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if u.Balance != 45.50 || u.UsageRateHourly != 2.50 || u.ActiveAssignments != 1 || !u.LowBalanceAlert {
		t.Fatalf("unexpected usage: %+v", u)
	}
	if u.EstimatedHoursRemaining == nil || *u.EstimatedHoursRemaining < 18.1 || *u.EstimatedHoursRemaining > 18.3 {
		t.Fatalf("unexpected estimated hours: %v", u.EstimatedHoursRemaining)
	}
}

func TestParseWhoAmIOutput(t *testing.T) {
	raw := `Auth provider: adc
Email:         user@example.com
Audience:      12345.apps.googleusercontent.com
Expires in:    54m
Scopes:
  - openid
  - https://www.googleapis.com/auth/cloud-platform
  - https://www.googleapis.com/auth/userinfo.email
`
	info := ParseWhoAmIOutput(raw)
	if info.Healthy {
		t.Fatalf("expected unhealthy due to missing colaboratory scope")
	}
	if len(info.MissingScopes) != 1 || info.MissingScopes[0] != "https://www.googleapis.com/auth/colaboratory" {
		t.Fatalf("unexpected missing scopes: %+v", info.MissingScopes)
	}
	if info.Email != "user@example.com" {
		t.Fatalf("unexpected email: %s", info.Email)
	}
}

func TestParseLSOutputAndURL(t *testing.T) {
	entries := ParseLSOutput("content", "sample_data/\ntrain.py\n")
	if len(entries) != 2 || !entries[0].IsDir || entries[0].Path != "/content/sample_data" || entries[1].IsDir {
		t.Fatalf("unexpected ls entries: %+v", entries)
	}

	u := BuildConnectURL("https://colab.research.google.com/", "m-s-xyz")
	want := "https://colab.research.google.com/notebooks/empty.ipynb?dbu=%2Ftun%2Fm%2Fm-s-xyz#datalabBackendUrl=https://colab.research.google.com/tun/m/m-s-xyz"
	if u != want {
		t.Fatalf("got %q, want %q", u, want)
	}
}

func TestTranslateErrorAndRetryable(t *testing.T) {
	hint := TranslateError("503 Service Unavailable", "", 1)
	if !strings.Contains(hint, "503 Service Unavailable") {
		t.Fatalf("expected 503 hint, got %q", hint)
	}

	retryableErr := &CLIError{Stderr: "HTTP 503 Service Unavailable", Hint: hint, Err: errors.New("503")}
	if !IsRetryableProvisionError(retryableErr) {
		t.Fatalf("503 should be retryable")
	}

	fatalErr := &CLIError{Stderr: "HTTP 401 invalid_token", Hint: TranslateError("401 invalid_token", "", 1), Err: errors.New("401")}
	if IsRetryableProvisionError(fatalErr) {
		t.Fatalf("401 invalid_token should NOT be retryable")
	}

	wsProxyHint := TranslateError("websocket._exceptions.WebSocketProxyException: failed CONNECT via proxy status: 502", "", 1)
	if !strings.Contains(wsProxyHint, "WebSocket 代理隧道握手失败") {
		t.Fatalf("expected WebSocketProxyException hint, got %q", wsProxyHint)
	}

	wsClosedHint := TranslateError("WebSocketConnectionClosedException: Connection is already closed.", "", 1)
	if !strings.Contains(wsClosedHint, "WebSocket 通道连接中断") {
		t.Fatalf("expected WebSocketConnectionClosedException hint, got %q", wsClosedHint)
	}

	ssh403Hint := TranslateError("[colab] Forbidden (HTTP 403): the server refused this request; the runtime-proxy token may lack permission for this action.", "", 1)
	if !strings.Contains(ssh403Hint, "runtime-proxy token 无 SSH 权限") || strings.Contains(ssh403Hint, "身份凭据无效") {
		t.Fatalf("expected /colab/ssh 403 hint without auth scope misattribution, got %q", ssh403Hint)
	}

	ssh401Hint := TranslateError("[colab] Authentication failed (HTTP 401): the runtime-proxy token is invalid.", "", 1)
	if !strings.Contains(ssh401Hint, "runtime-proxy token 已过期") || strings.Contains(ssh401Hint, "身份凭据无效") {
		t.Fatalf("expected /colab/ssh 401 hint without auth scope misattribution, got %q", ssh401Hint)
	}

	ssh404Hint := TranslateError("[colab] Endpoint not found (HTTP 404): this runtime does not expose the /colab/ssh endpoint.", "", 1)
	if !strings.Contains(ssh404Hint, "未开启 SSH 端点") {
		t.Fatalf("expected /colab/ssh 404 hint, got %q", ssh404Hint)
	}
}

func TestIsRetryableProvisionErrorScopeWarning(t *testing.T) {
	// 1. Benign google-auth warning line paired with transient 503 should remain retryable
	warnAnd503 := &CLIError{
		Stderr: "Not all requested scopes were granted by the authorization server, missing scopes profile, email.\nHTTP 503 Service Unavailable",
		Hint:   TranslateError("HTTP 503 Service Unavailable", "", 1),
		Err:    errors.New("503"),
	}
	if !IsRetryableProvisionError(warnAnd503) {
		t.Fatalf("benign scope warning + 503 should be retryable")
	}

	// 2. Real RefreshError mentioning missing scopes should NOT be retryable
	refreshErr := &CLIError{
		Stderr: "google.auth.exceptions.RefreshError: Not all requested scopes were granted by the authorization server, missing scopes profile, email.",
		Err:    errors.New("refresh error"),
	}
	if IsRetryableProvisionError(refreshErr) {
		t.Fatalf("RefreshError with missing scopes should NOT be retryable")
	}

	// 3. Missing ADC credentials should NOT be retryable
	noADCErr := &CLIError{
		Stderr: "No valid default credentials found.",
		Err:    errors.New("exit 1"),
	}
	if IsRetryableProvisionError(noADCErr) {
		t.Fatalf("No valid default credentials found should NOT be retryable")
	}

	// 4. Standalone missing scope error should NOT be retryable
	standaloneMissingScope := &CLIError{
		Stderr: "missing scope: colaboratory",
		Err:    errors.New("missing scope"),
	}
	if IsRetryableProvisionError(standaloneMissingScope) {
		t.Fatalf("standalone missing scope error should NOT be retryable")
	}
}

func TestIsRetryableProvisionError412StopsRetrying(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{
			name: "precondition failed without literal 412",
			err: &CLIError{
				Stderr: "[colab] Allocation refused (precondition failed).\nThis can mean too many active sessions, or a temporary usage or capacity limit for the requested runtime.",
				Hint:   TranslateError("[colab] Allocation refused (precondition failed).", "", 1),
				Err:    errors.New("exit 1"),
			},
		},
		{
			name: "literal HTTP 412",
			err: &CLIError{
				Stderr: "HTTP 412 Precondition Failed",
				Hint:   TranslateError("HTTP 412 Precondition Failed", "", 1),
				Err:    errors.New("412"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !IsProvisionQuotaLimitError(tc.err) {
				t.Fatalf("expected IsProvisionQuotaLimitError == true for %q", tc.name)
			}
			if IsRetryableProvisionError(tc.err) {
				t.Fatalf("expected IsRetryableProvisionError == false for %q", tc.name)
			}
		})
	}

	if IsProvisionQuotaLimitError(&CLIError{Stderr: "HTTP 503 Service Unavailable", Err: errors.New("503")}) {
		t.Fatalf("503 should not be classified as 412 quota limit")
	}
	if !IsRetryableProvisionError(&CLIError{Stderr: "HTTP 502 Bad Gateway", Err: errors.New("502")}) {
		t.Fatalf("502 should remain retryable")
	}
}
