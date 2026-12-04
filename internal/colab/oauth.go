package colab

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/config"
)

const (
	// RemoteRedirectURI matches google-colab-cli's registered remote copy-paste redirect URI.
	RemoteRedirectURI = "https://sdk.cloud.google.com/applicationdefaultauthcode.html"

	defaultOAuthAuthURI  = "https://accounts.google.com/o/oauth2/auth"
	defaultOAuthTokenURI = "https://oauth2.googleapis.com/token"
	defaultTokenInfoURL  = "https://oauth2.googleapis.com/tokeninfo"

	// Public client credentials bundled with google-colab-cli 0.8.0.
	defaultPublicClientID     = "764086051850-6qr4p6gpi6hn506pt8ejuq83di341hur.apps.googleusercontent.com"
	defaultPublicClientSecret = "d-FL95Q19q7MQmFpd7hHD0Ty"
)

// PublicScopes matches google-colab-cli's PUBLIC_SCOPES for full Colab + Drive access.
var PublicScopes = []string{
	"openid",
	"https://www.googleapis.com/auth/userinfo.profile",
	"https://www.googleapis.com/auth/userinfo.email",
	"https://www.googleapis.com/auth/cloud-platform",
	"https://www.googleapis.com/auth/colaboratory",
	"https://www.googleapis.com/auth/drive.file",
}

type oauthClientConfig struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AuthURI      string `json:"auth_uri"`
	TokenURI     string `json:"token_uri"`
}

// OAuthStartResult contains the generated Google authorization URL and transient flow ID.
type OAuthStartResult struct {
	FlowID      string    `json:"flow_id"`
	AuthURL     string    `json:"auth_url"`
	RedirectURI string    `json:"redirect_uri"`
	Scopes      []string  `json:"scopes"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// OAuthExchangeResult contains the authorized_user credentials JSON and token diagnostics.
type OAuthExchangeResult struct {
	Email           string   `json:"email"`
	Scopes          []string `json:"scopes"`
	MissingScopes   []string `json:"missing_scopes"`
	Healthy         bool     `json:"healthy"`
	CredentialsJSON []byte   `json:"-"`
}

type pendingOAuthFlow struct {
	client       oauthClientConfig
	codeVerifier string
	state        string
	httpProxy    string
	httpsProxy   string
	expiresAt    time.Time
}

// OAuthFlowManager orchestrates browser copy-paste PKCE OAuth2 flows for adding/re-authorizing Colab accounts.
type OAuthFlowManager struct {
	store        *config.Store
	tokenInfoURL string
	httpClient   *http.Client // optional test override

	mu    sync.Mutex
	flows map[string]pendingOAuthFlow
}

// NewOAuthFlowManager creates an OAuthFlowManager backed by config.Store.
func NewOAuthFlowManager(store *config.Store) *OAuthFlowManager {
	return &OAuthFlowManager{
		store:        store,
		tokenInfoURL: defaultTokenInfoURL,
		flows:        make(map[string]pendingOAuthFlow),
	}
}

func (m *OAuthFlowManager) loadClientConfig() (oauthClientConfig, error) {
	def := oauthClientConfig{
		ClientID:     defaultPublicClientID,
		ClientSecret: defaultPublicClientSecret,
		AuthURI:      defaultOAuthAuthURI,
		TokenURI:     defaultOAuthTokenURI,
	}
	if m.store == nil {
		return def, nil
	}
	cfgPath := strings.TrimSpace(m.store.Get().OAuthConfigPath)
	if cfgPath == "" {
		return def, nil
	}
	expanded := config.ExpandPath(cfgPath)
	data, err := os.ReadFile(expanded)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil
		}
		return oauthClientConfig{}, fmt.Errorf("读取 OAuth 客户端配置失败: %w", err)
	}
	var wrapper struct {
		Installed *oauthClientConfig `json:"installed"`
		Web       *oauthClientConfig `json:"web"`
		ClientID  string             `json:"client_id"`
		Secret    string             `json:"client_secret"`
		AuthURI   string             `json:"auth_uri"`
		TokenURI  string             `json:"token_uri"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return oauthClientConfig{}, fmt.Errorf("解析 OAuth 客户端配置 JSON 失败: %w", err)
	}
	var chosen oauthClientConfig
	switch {
	case wrapper.Installed != nil && wrapper.Installed.ClientID != "":
		chosen = *wrapper.Installed
	case wrapper.Web != nil && wrapper.Web.ClientID != "":
		chosen = *wrapper.Web
	case wrapper.ClientID != "":
		chosen = oauthClientConfig{
			ClientID:     wrapper.ClientID,
			ClientSecret: wrapper.Secret,
			AuthURI:      wrapper.AuthURI,
			TokenURI:     wrapper.TokenURI,
		}
	default:
		return def, nil
	}
	if chosen.AuthURI == "" {
		chosen.AuthURI = defaultOAuthAuthURI
	}
	if chosen.TokenURI == "" {
		chosen.TokenURI = defaultOAuthTokenURI
	}
	return chosen, nil
}

func randomTokenBytes(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomHexID(prefix string, nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b)
}

// StartFlow creates a PKCE OAuth2 authorization URL using the remote copy-paste redirect URI.
func (m *OAuthFlowManager) StartFlow(httpProxy, httpsProxy string) (OAuthStartResult, error) {
	if err := config.ValidateProxyURL(httpProxy); err != nil {
		return OAuthStartResult{}, fmt.Errorf("HTTP 代理无效: %w", err)
	}
	if err := config.ValidateProxyURL(httpsProxy); err != nil {
		return OAuthStartResult{}, fmt.Errorf("HTTPS 代理无效: %w", err)
	}
	clientCfg, err := m.loadClientConfig()
	if err != nil {
		return OAuthStartResult{}, err
	}

	verifier, err := randomTokenBytes(48)
	if err != nil {
		return OAuthStartResult{}, err
	}
	stateStr, err := randomTokenBytes(24)
	if err != nil {
		return OAuthStartResult{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	flowID := randomHexID("oauth_", 8)
	expiresAt := time.Now().Add(15 * time.Minute)

	m.mu.Lock()
	now := time.Now()
	for k, v := range m.flows {
		if now.After(v.expiresAt) {
			delete(m.flows, k)
		}
	}
	m.flows[flowID] = pendingOAuthFlow{
		client:       clientCfg,
		codeVerifier: verifier,
		state:        stateStr,
		httpProxy:    strings.TrimSpace(httpProxy),
		httpsProxy:   strings.TrimSpace(httpsProxy),
		expiresAt:    expiresAt,
	}
	m.mu.Unlock()

	authURL, err := url.Parse(clientCfg.AuthURI)
	if err != nil {
		return OAuthStartResult{}, fmt.Errorf("OAuth 授权地址无效: %w", err)
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientCfg.ClientID)
	q.Set("redirect_uri", RemoteRedirectURI)
	q.Set("scope", strings.Join(PublicScopes, " "))
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("token_usage", "remote")
	q.Set("state", stateStr)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	scopesCopy := make([]string, len(PublicScopes))
	copy(scopesCopy, PublicScopes)
	return OAuthStartResult{
		FlowID:      flowID,
		AuthURL:     authURL.String(),
		RedirectURI: RemoteRedirectURI,
		Scopes:      scopesCopy,
		ExpiresAt:   expiresAt,
	}, nil
}

// ExchangeCode exchanges the pasted Google authorization code for a refresh_token and inspects identity/scopes.
func (m *OAuthFlowManager) ExchangeCode(
	ctx context.Context,
	flowID string,
	rawCode string,
	httpProxyOverride string,
	httpsProxyOverride string,
) (OAuthExchangeResult, error) {
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return OAuthExchangeResult{}, errors.New("授权码不能为空")
	}

	m.mu.Lock()
	flow, ok := m.flows[strings.TrimSpace(flowID)]
	if ok && time.Now().After(flow.expiresAt) {
		delete(m.flows, strings.TrimSpace(flowID))
		ok = false
	}
	m.mu.Unlock()
	if !ok {
		return OAuthExchangeResult{}, errors.New("授权会话不存在或已过期，请重新生成授权链接")
	}

	httpProxy := strings.TrimSpace(httpProxyOverride)
	httpsProxy := strings.TrimSpace(httpsProxyOverride)
	if httpProxy == "" {
		httpProxy = flow.httpProxy
	}
	if httpsProxy == "" {
		httpsProxy = flow.httpsProxy
	}
	if httpProxy == "" && httpsProxy == "" && m.store != nil {
		cfg := m.store.Get()
		httpProxy = cfg.HTTPProxy
		httpsProxy = cfg.HTTPSProxy
	}

	client := m.httpClient
	if client == nil {
		if m.store != nil {
			var err error
			client, err = m.store.BuildHTTPClientForProxy(httpProxy, httpsProxy, 20*time.Second)
			if err != nil {
				return OAuthExchangeResult{}, err
			}
		} else {
			client = &http.Client{Timeout: 20 * time.Second}
		}
	}

	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", flow.client.ClientID)
	if flow.client.ClientSecret != "" {
		form.Set("client_secret", flow.client.ClientSecret)
	}
	form.Set("redirect_uri", RemoteRedirectURI)
	form.Set("grant_type", "authorization_code")
	form.Set("code_verifier", flow.codeVerifier)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, flow.client.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return OAuthExchangeResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return OAuthExchangeResult{}, fmt.Errorf("请求 Google Token 接口失败（若处于受限网络请检查代理配置）: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return OAuthExchangeResult{}, err
	}

	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return OAuthExchangeResult{}, fmt.Errorf("解析 Google Token 响应失败 (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || tokenResp.Error != "" {
		detail := tokenResp.ErrorDesc
		if detail == "" {
			detail = tokenResp.Error
		}
		if detail == "" {
			detail = strings.TrimSpace(string(body))
		}
		return OAuthExchangeResult{}, fmt.Errorf("授权码换取令牌失败 (HTTP %d): %s", resp.StatusCode, detail)
	}
	if strings.TrimSpace(tokenResp.RefreshToken) == "" {
		return OAuthExchangeResult{}, errors.New("Google 未返回 refresh_token，请确认在授权页勾选全部权限后重新生成链接授权")
	}

	// Consume flow once token exchange succeeded.
	m.mu.Lock()
	delete(m.flows, strings.TrimSpace(flowID))
	m.mu.Unlock()

	scopes := strings.Fields(tokenResp.Scope)
	email := ""
	if tokenResp.AccessToken != "" {
		if infoEmail, infoScopes, infoErr := m.fetchTokenInfo(ctx, client, tokenResp.AccessToken); infoErr == nil {
			if infoEmail != "" {
				email = infoEmail
			}
			if len(infoScopes) > 0 {
				scopes = infoScopes
			}
		}
	}
	if len(scopes) == 0 {
		scopes = append([]string(nil), PublicScopes...)
	} else {
		sort.Strings(scopes)
	}

	missing := computeMissingScopes(scopes)
	// Omit "scopes" from authorized_user ADC credentials to match standard gcloud ADC format.
	// Google /tokeninfo appends OIDC aliases ("email", "profile") that /token refresh does not echo back,
	// which causes google-auth to log "missing scopes profile, email" or raise RefreshError.
	credPayload := map[string]any{
		"type":          "authorized_user",
		"client_id":     flow.client.ClientID,
		"client_secret": flow.client.ClientSecret,
		"refresh_token": tokenResp.RefreshToken,
	}
	credJSON, err := json.MarshalIndent(credPayload, "", "  ")
	if err != nil {
		return OAuthExchangeResult{}, err
	}
	credJSON = append(credJSON, '\n')

	return OAuthExchangeResult{
		Email:           email,
		Scopes:          scopes,
		MissingScopes:   missing,
		Healthy:         len(missing) == 0,
		CredentialsJSON: credJSON,
	}, nil
}

func (m *OAuthFlowManager) fetchTokenInfo(ctx context.Context, client *http.Client, accessToken string) (string, []string, error) {
	base := m.tokenInfoURL
	if base == "" {
		base = defaultTokenInfoURL
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", nil, err
	}
	q := u.Query()
	q.Set("access_token", accessToken)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, fmt.Errorf("tokeninfo HTTP %d", resp.StatusCode)
	}
	var info struct {
		Email string `json:"email"`
		Scope string `json:"scope"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(info.Email), strings.Fields(info.Scope), nil
}

func computeMissingScopes(scopes []string) []string {
	have := make(map[string]struct{}, len(scopes))
	for _, s := range scopes {
		have[s] = struct{}{}
	}
	var missing []string
	for _, req := range RequiredColabScopes {
		if _, ok := have[req]; !ok {
			missing = append(missing, req)
		}
	}
	return missing
}

// ValidateCredentialsJSON checks whether raw bytes form a valid Google ADC or Service Account JSON credential.
func ValidateCredentialsJSON(raw []byte) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", errors.New("凭据 JSON 内容不能为空")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return "", fmt.Errorf("凭据不是有效的 JSON: %w", err)
	}
	credType, _ := obj["type"].(string)
	credType = strings.TrimSpace(credType)
	switch credType {
	case "authorized_user":
		cid, _ := obj["client_id"].(string)
		csec, _ := obj["client_secret"].(string)
		rtok, _ := obj["refresh_token"].(string)
		if strings.TrimSpace(cid) == "" || strings.TrimSpace(csec) == "" || strings.TrimSpace(rtok) == "" {
			return "", errors.New("authorized_user 凭据缺少 client_id、client_secret 或 refresh_token")
		}
		return credType, nil
	case "service_account":
		email, _ := obj["client_email"].(string)
		pkey, _ := obj["private_key"].(string)
		if strings.TrimSpace(email) == "" || strings.TrimSpace(pkey) == "" {
			return "", errors.New("service_account 凭据缺少 client_email 或 private_key")
		}
		return credType, nil
	case "external_account", "external_account_authorized_user", "impersonated_service_account":
		return credType, nil
	default:
		if credType == "" {
			return "", errors.New("凭据 JSON 缺少 type 字段（应为 authorized_user 或 service_account）")
		}
		return "", fmt.Errorf("不支持的 Google 凭据类型: %q", credType)
	}
}

// WriteCredentialsFile atomically writes a credential JSON file with 0600 permissions inside a 0700 directory.
func WriteCredentialsFile(targetPath string, raw []byte) error {
	clean := config.ExpandPath(targetPath)
	if strings.TrimSpace(clean) == "" {
		return errors.New("凭据文件路径不能为空")
	}
	dir := filepath.Dir(clean)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".creds-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, clean); err != nil {
		return err
	}
	cleanup = false
	_ = os.Chmod(clean, 0o600)
	return nil
}

// SanitizeAuthorizedUserCredentialsFile strips any "scopes" field from an existing authorized_user
// credentials JSON file so google-auth ADC refresh does not fail or warn on OIDC scope aliases.
func SanitizeAuthorizedUserCredentialsFile(targetPath string) (bool, error) {
	clean := config.ExpandPath(targetPath)
	if strings.TrimSpace(clean) == "" {
		return false, nil
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false, err
	}
	credType, _ := obj["type"].(string)
	if strings.TrimSpace(credType) != "authorized_user" {
		return false, nil
	}
	if _, hasScopes := obj["scopes"]; !hasScopes {
		return false, nil
	}
	delete(obj, "scopes")
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return false, err
	}
	out = append(out, '\n')
	if err := WriteCredentialsFile(clean, out); err != nil {
		return false, err
	}
	return true, nil
}
