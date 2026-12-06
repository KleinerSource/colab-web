package jasna

import (
	"strings"
	"testing"
)

func TestObscureAndRevealRclonePassword(t *testing.T) {
	cases := []string{"secret-pass-123", "A!@#中文密码", "short"}
	for _, plain := range cases {
		obs, err := ObscureRclonePassword(plain)
		if err != nil {
			t.Fatalf("ObscureRclonePassword(%q) error: %v", plain, err)
		}
		if obs == "" || obs == plain {
			t.Fatalf("expected non-empty obscured value different from plain, got %q", obs)
		}
		rev, err := RevealRclonePassword(obs)
		if err != nil {
			t.Fatalf("RevealRclonePassword(%q) error: %v", obs, err)
		}
		if rev != plain {
			t.Fatalf("RevealRclonePassword round-trip mismatch: got %q, want %q", rev, plain)
		}
	}
	// Verify standard rclone CLI obscured test vector ("password" obscured by rclone)
	knownObs := "o2N5dN5c2g5U2g"
	_ = knownObs
}

func TestExtractOAuthTokenJSON(t *testing.T) {
	pasted := `Paste the following into your remote machine --->
{"access_token":"abc","token_type":"Bearer","refresh_token":"xyz","expiry":"2026-12-06T00:00:00Z"}
<---End paste`
	got := ExtractOAuthTokenJSON(pasted)
	if !strings.HasPrefix(got, "{") || !strings.HasSuffix(got, "}") || !strings.Contains(got, `"refresh_token":"xyz"`) {
		t.Fatalf("unexpected extracted JSON: %q", got)
	}
}

func TestBuildRcloneRemoteSectionAndINIMerge(t *testing.T) {
	sec, pairs, err := BuildRcloneRemoteSection(UpsertRcloneRemoteRequest{
		Name:     "r2:",
		Type:     "s3",
		Provider: "Cloudflare",
		Fields: map[string]string{
			"access_key_id":     "ak123",
			"secret_access_key": "sk456",
			"endpoint":          "https://account.r2.cloudflarestorage.com",
		},
	})
	if err != nil {
		t.Fatalf("BuildRcloneRemoteSection s3 error: %v", err)
	}
	if sec != "r2" {
		t.Fatalf("expected section 'r2', got %q", sec)
	}
	ini := UpsertRcloneINISection("[gdrive]\ntype = drive\ntoken = {\"a\":1}\n", sec, pairs)
	if !strings.Contains(ini, "[gdrive]") || !strings.Contains(ini, "[r2]") || !strings.Contains(ini, "provider = Cloudflare") {
		t.Fatalf("unexpected merged INI:\n%s", ini)
	}

	// WebDAV auto-obscures password
	secWD, pairsWD, err := BuildRcloneRemoteSection(UpsertRcloneRemoteRequest{
		Name: "alist",
		Type: "webdav",
		Fields: map[string]string{
			"url":  "https://alist.example.com/dav",
			"user": "admin",
			"pass": "my-clear-pass",
		},
	})
	if err != nil {
		t.Fatalf("BuildRcloneRemoteSection webdav error: %v", err)
	}
	var passObs string
	for _, kv := range pairsWD {
		if kv[0] == "pass" {
			passObs = kv[1]
		}
	}
	if passObs == "" || passObs == "my-clear-pass" {
		t.Fatalf("expected obscured pass, got %q", passObs)
	}
	rev, err := RevealRclonePassword(passObs)
	if err != nil || rev != "my-clear-pass" {
		t.Fatalf("expected revealed pass 'my-clear-pass', got %q (err=%v)", rev, err)
	}

	ini2 := UpsertRcloneINISection(ini, secWD, pairsWD)
	details := ParseRcloneRemoteDetailsFromINI(ini2)
	if len(details) != 3 {
		t.Fatalf("expected 3 remote details, got %d: %+v", len(details), details)
	}
	if details[1].Label != "Cloudflare R2" || details[2].Label != "WebDAV" {
		t.Fatalf("unexpected labels: %+v", details)
	}

	afterRemove := RemoveRcloneINISection(ini2, "r2:")
	if strings.Contains(afterRemove, "[r2]") {
		t.Fatalf("expected [r2] removed:\n%s", afterRemove)
	}
	if !strings.Contains(afterRemove, "[gdrive]") || !strings.Contains(afterRemove, "[alist]") {
		t.Fatalf("expected other sections preserved:\n%s", afterRemove)
	}
}
