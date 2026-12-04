package colab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jasna-studio/internal/config"
)

func TestOAuthFlowManagerStartAndExchange(t *testing.T) {
	tmp := t.TempDir()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("code") != "auth-code-123" || r.Form.Get("code_verifier") == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"access_token": "ya29.test-access",
				"refresh_token": "1//test-refresh-token",
				"scope": "openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/colaboratory",
				"token_type": "Bearer",
				"expires_in": 3600
			}`))
		case "/tokeninfo":
			if r.URL.Query().Get("access_token") != "ya29.test-access" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{
				"email": "second@example.com",
				"scope": "email profile openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/colaboratory https://www.googleapis.com/auth/drive.file"
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	oauthCfgPath := filepath.Join(tmp, "oauth_client.json")
	oauthCfgJSON := `{"installed":{"client_id":"cid-1","client_secret":"csec-1","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"` + srv.URL + `/token"}}`
	if err := os.WriteFile(oauthCfgPath, []byte(oauthCfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Update(func(c *config.AppConfig) {
		c.OAuthConfigPath = oauthCfgPath
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewOAuthFlowManager(store)
	mgr.tokenInfoURL = srv.URL + "/tokeninfo"
	mgr.httpClient = srv.Client()

	started, err := mgr.StartFlow("", "")
	if err != nil {
		t.Fatalf("StartFlow failed: %v", err)
	}
	parsedAuth, err := url.Parse(started.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsedAuth.Query().Get("client_id") != "cid-1" || parsedAuth.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected auth url params: %s", started.AuthURL)
	}

	res, err := mgr.ExchangeCode(context.Background(), started.FlowID, "auth-code-123", "", "")
	if err != nil {
		t.Fatalf("ExchangeCode failed: %v", err)
	}
	if res.Email != "second@example.com" || !res.Healthy || len(res.MissingScopes) != 0 {
		t.Fatalf("unexpected exchange result: %+v", res)
	}
	credType, err := ValidateCredentialsJSON(res.CredentialsJSON)
	if err != nil || credType != "authorized_user" {
		t.Fatalf("ValidateCredentialsJSON failed: type=%q err=%v", credType, err)
	}

	var parsedCreds map[string]any
	if err := json.Unmarshal(res.CredentialsJSON, &parsedCreds); err != nil {
		t.Fatal(err)
	}
	if parsedCreds["refresh_token"] != "1//test-refresh-token" || parsedCreds["client_id"] != "cid-1" {
		t.Fatalf("unexpected credentials json: %+v", parsedCreds)
	}
	if _, hasScopes := parsedCreds["scopes"]; hasScopes {
		t.Fatalf("expected authorized_user credentials json to omit scopes, got %+v", parsedCreds["scopes"])
	}

	// Flow is consumed after successful exchange.
	if _, err := mgr.ExchangeCode(context.Background(), started.FlowID, "auth-code-123", "", ""); err == nil {
		t.Fatalf("expected consumed flow to fail on reuse")
	}
}

func TestValidateCredentialsJSONAndWriteFile(t *testing.T) {
	if _, err := ValidateCredentialsJSON([]byte(`{}`)); err == nil {
		t.Fatalf("expected missing type error")
	}
	if _, err := ValidateCredentialsJSON([]byte(`{"type":"authorized_user","client_id":"a"}`)); err == nil {
		t.Fatalf("expected incomplete authorized_user error")
	}
	sa := `{"type":"service_account","client_email":"bot@proj.iam.gserviceaccount.com","private_key":"-----BEGIN PRIVATE KEY-----\nABC\n-----END PRIVATE KEY-----\n"}`
	if kind, err := ValidateCredentialsJSON([]byte(sa)); err != nil || kind != "service_account" {
		t.Fatalf("expected valid service_account, got kind=%q err=%v", kind, err)
	}

	tmp := t.TempDir()
	dst := filepath.Join(tmp, "accounts", "acc_1", "credentials.json")
	if err := WriteCredentialsFile(dst, []byte(sa)); err != nil {
		t.Fatalf("WriteCredentialsFile failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !strings.Contains(string(got), "service_account") {
		t.Fatalf("unexpected written file: err=%v content=%q", err, string(got))
	}
}

func TestSanitizeAuthorizedUserCredentialsFile(t *testing.T) {
	tmp := t.TempDir()

	// 1. authorized_user with scopes -> strips scopes and preserves core fields; second call is a no-op
	auPath := filepath.Join(tmp, "accounts", "acc_1", "credentials.json")
	auWithScopes := `{
  "type": "authorized_user",
  "client_id": "cid-1",
  "client_secret": "csec-1",
  "refresh_token": "1//rtok",
  "scopes": ["email", "profile", "openid"]
}
`
	if err := WriteCredentialsFile(auPath, []byte(auWithScopes)); err != nil {
		t.Fatal(err)
	}
	changed, err := SanitizeAuthorizedUserCredentialsFile(auPath)
	if err != nil || !changed {
		t.Fatalf("expected changed=true err=nil, got changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(auPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, hasScopes := parsed["scopes"]; hasScopes {
		t.Fatalf("expected scopes to be removed, got %+v", parsed)
	}
	if parsed["type"] != "authorized_user" || parsed["client_id"] != "cid-1" || parsed["client_secret"] != "csec-1" || parsed["refresh_token"] != "1//rtok" {
		t.Fatalf("expected core credential fields preserved, got %+v", parsed)
	}
	changed2, err := SanitizeAuthorizedUserCredentialsFile(auPath)
	if err != nil || changed2 {
		t.Fatalf("expected second sanitize call to be no-op, got changed=%v err=%v", changed2, err)
	}

	// 2. service_account -> untouched
	saPath := filepath.Join(tmp, "sa.json")
	saContent := `{"type":"service_account","client_email":"bot@proj.iam.gserviceaccount.com","private_key":"key","scopes":["https://www.googleapis.com/auth/cloud-platform"]}`
	if err := WriteCredentialsFile(saPath, []byte(saContent)); err != nil {
		t.Fatal(err)
	}
	changedSA, err := SanitizeAuthorizedUserCredentialsFile(saPath)
	if err != nil || changedSA {
		t.Fatalf("expected service_account to remain untouched, got changed=%v err=%v", changedSA, err)
	}
	gotSA, err := os.ReadFile(saPath)
	if err != nil || string(gotSA) != saContent {
		t.Fatalf("expected service_account file unchanged, err=%v got=%q", err, string(gotSA))
	}

	// 3. non-existent file -> changed=false, err=nil
	changedMissing, err := SanitizeAuthorizedUserCredentialsFile(filepath.Join(tmp, "missing.json"))
	if err != nil || changedMissing {
		t.Fatalf("expected missing file to return changed=false err=nil, got changed=%v err=%v", changedMissing, err)
	}
}
