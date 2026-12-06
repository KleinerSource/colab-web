package colab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"jasna-studio/internal/config"
)

const (
	defaultCCUInfoURL      = "https://colab.research.google.com/tun/m/ccu-info?authuser=0"
	defaultPublicSubURL    = "https://colaboratory.googleapis.com/v1beta/subscription"
	defaultGAPIUserInfoURL = "https://colab.pa.googleapis.com/v1/user-info?get_ccu_consumption_info=true"
)

type tierEndpoints struct {
	ccuInfoURL      string
	publicSubURL    string
	gapiUserInfoURL string
	oauthTokenURL   string
}

func defaultTierEndpoints() tierEndpoints {
	return tierEndpoints{
		ccuInfoURL:      defaultCCUInfoURL,
		publicSubURL:    defaultPublicSubURL,
		gapiUserInfoURL: defaultGAPIUserInfoURL,
		oauthTokenURL:   defaultOAuthTokenURI,
	}
}

type rawGAPIUserInfoAccelerator struct {
	Variant string   `json:"variant"`
	Models  []string `json:"models"`
}

type rawCCUInfoPayload struct {
	CurrentBalance        *float64 `json:"currentBalance"`
	ConsumptionRateHourly *float64 `json:"consumptionRateHourly"`
	AssignmentsCount      *int     `json:"assignmentsCount"`
	EligibleGPUs          []string `json:"eligibleGpus"`
	IneligibleGPUs        []string `json:"ineligibleGpus"`
	EligibleTPUs          []string `json:"eligibleTpus"`
	IneligibleTPUs        []string `json:"ineligibleTpus"`
	FreeCCUQuotaInfo      any      `json:"freeCcuQuotaInfo"`
}

type rawPublicSubscriptionPayload struct {
	Name string `json:"name"`
	Tier string `json:"tier"`
}

type rawGAPIUserInfoPayload struct {
	SubscriptionTier       string                       `json:"subscriptionTier"`
	PaidComputeUnitsBalance *float64                    `json:"paidComputeUnitsBalance"`
	EligibleAccelerators   []rawGAPIUserInfoAccelerator `json:"eligibleAccelerators"`
	IneligibleAccelerators []rawGAPIUserInfoAccelerator `json:"ineligibleAccelerators"`
	FreeCCUQuotaInfo       any                          `json:"freeCcuQuotaInfo"`
}

type rawTierProbeResult struct {
	HasCCUInfo        bool
	CurrentBalance    float64
	HasFreeQuotaInfo  bool
	EligibleGPUs      []string
	IneligibleGPUs    []string
	EligibleTPUs      []string
	IneligibleTPUs    []string
	PublicTierRaw     string
	GAPITierRaw       string
	GAPIEligible      []rawGAPIUserInfoAccelerator
	GAPIIneligible    []rawGAPIUserInfoAccelerator
	PublicAPIDenied   bool
	GAPIUserInfoDenied bool
}

// stripXSSIPrefix removes Google XSSI guard prefix `)]}'\n` / `)]}'\r\n`.
func stripXSSIPrefix(body []byte) []byte {
	trimmed := bytes.TrimSpace(body)
	for _, prefix := range [][]byte{[]byte(")]}'\r\n"), []byte(")]}'\n"), []byte(")]}'")} {
		if bytes.HasPrefix(trimmed, prefix) {
			return bytes.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

// NormalizeSubscriptionTier normalizes Colab API SubscriptionTier enum or numeric strings.
func NormalizeSubscriptionTier(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "SUBSCRIPTION_TIER_PRO_PLUS", "PRO_PLUS", "SUBSCRIPTION_TIER_ULTRA", "ULTRA", "2":
		return SubscriptionTierProPlus
	case "SUBSCRIPTION_TIER_PRO", "PRO", "1":
		return SubscriptionTierPro
	case "SUBSCRIPTION_TIER_FREE", "SUBSCRIPTION_TIER_NONE", "FREE", "NONE", "0":
		return SubscriptionTierFree
	case "PAID":
		return SubscriptionTierPaid
	default:
		return ""
	}
}

func normalizeAccelerators(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(list))
	out := make([]string, 0, len(list))
	for _, item := range list {
		up := strings.ToUpper(strings.TrimSpace(item))
		if up == "" {
			continue
		}
		if _, ok := seen[up]; ok {
			continue
		}
		seen[up] = struct{}{}
		out = append(out, up)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func hasFlagshipAccelerator(eligGPUs, ineligGPUs []string) bool {
	return containsUpper(eligGPUs, "H100") && !containsUpper(ineligGPUs, "H100")
}

func hasPaidOnlyAccelerator(gpus, tpus []string) bool {
	for _, g := range gpus {
		switch strings.ToUpper(strings.TrimSpace(g)) {
		case "H100", "A100", "G4", "L4", "V100":
			return true
		}
	}
	for _, t := range tpus {
		switch strings.ToUpper(strings.TrimSpace(t)) {
		case "V6E1":
			return true
		}
	}
	return false
}

func extractGAPIAccelerators(items []rawGAPIUserInfoAccelerator) (gpus []string, tpus []string) {
	for _, item := range items {
		v := strings.ToUpper(strings.TrimSpace(item.Variant))
		switch {
		case strings.Contains(v, "GPU"):
			gpus = append(gpus, item.Models...)
		case strings.Contains(v, "TPU"):
			tpus = append(tpus, item.Models...)
		}
	}
	return normalizeAccelerators(gpus), normalizeAccelerators(tpus)
}

func resolveTierFromProbe(probe rawTierProbeResult) AccountTierInfo {
	eligGPUs := normalizeAccelerators(probe.EligibleGPUs)
	ineligGPUs := normalizeAccelerators(probe.IneligibleGPUs)
	eligTPUs := normalizeAccelerators(probe.EligibleTPUs)
	ineligTPUs := normalizeAccelerators(probe.IneligibleTPUs)

	if len(eligGPUs) == 0 && len(eligTPUs) == 0 && len(probe.GAPIEligible) > 0 {
		gGpus, gTpus := extractGAPIAccelerators(probe.GAPIEligible)
		eligGPUs = gGpus
		eligTPUs = gTpus
	}
	if len(ineligGPUs) == 0 && len(ineligTPUs) == 0 && len(probe.GAPIIneligible) > 0 {
		igGpus, igTpus := extractGAPIAccelerators(probe.GAPIIneligible)
		ineligGPUs = igGpus
		ineligTPUs = igTpus
	}

	info := AccountTierInfo{
		EligibleGPUs:   eligGPUs,
		IneligibleGPUs: ineligGPUs,
		EligibleTPUs:   eligTPUs,
		IneligibleTPUs: ineligTPUs,
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
	}

	if norm := NormalizeSubscriptionTier(probe.PublicTierRaw); norm != "" {
		info.SubscriptionTier = norm
		info.SubscriptionTierSource = TierSourcePublicAPI
		return info
	}
	if norm := NormalizeSubscriptionTier(probe.GAPITierRaw); norm != "" {
		info.SubscriptionTier = norm
		info.SubscriptionTierSource = TierSourceGAPI
		return info
	}
	if probe.HasCCUInfo {
		info.SubscriptionTierSource = TierSourceCCUInfo
		switch {
		case hasFlagshipAccelerator(eligGPUs, ineligGPUs):
			info.SubscriptionTier = SubscriptionTierProPlus
		case hasPaidOnlyAccelerator(eligGPUs, eligTPUs) || (probe.CurrentBalance > 0 && containsUpper(ineligGPUs, "H100")):
			info.SubscriptionTier = SubscriptionTierPro
		case probe.CurrentBalance > 0:
			info.SubscriptionTier = SubscriptionTierPaid
		default:
			info.SubscriptionTier = SubscriptionTierFree
		}
		return info
	}
	return info
}

func cloneStringSlice(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func cloneAccountTierInfo(src AccountTierInfo) AccountTierInfo {
	src.EligibleGPUs = cloneStringSlice(src.EligibleGPUs)
	src.IneligibleGPUs = cloneStringSlice(src.IneligibleGPUs)
	src.EligibleTPUs = cloneStringSlice(src.EligibleTPUs)
	src.IneligibleTPUs = cloneStringSlice(src.IneligibleTPUs)
	return src
}

type authorizedUserCreds struct {
	Type           string `json:"type"`
	ClientID       string `json:"client_id"`
	ClientSecret   string `json:"client_secret"`
	RefreshToken   string `json:"refresh_token"`
	QuotaProjectID string `json:"quota_project_id"`
}

func resolveAccountAuthorizedUserCreds(store *config.Store, acc config.AccountProfile) (authorizedUserCreds, bool) {
	candidates := make([]string, 0, 4)
	if acc.AuthType != config.AuthTypeSystemDefault {
		if store != nil {
			if p := strings.TrimSpace(store.ResolveAccountCredentialsPath(acc.ID)); p != "" {
				candidates = append(candidates, p)
			}
		} else if strings.TrimSpace(acc.CredentialsPath) != "" {
			candidates = append(candidates, config.ExpandPath(acc.CredentialsPath))
		}
	} else {
		authMode := "oauth2"
		if store != nil {
			authMode = store.ResolveAccountAuthMode(acc.ID)
		}
		if authMode == "adc" {
			if envCred := strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")); envCred != "" {
				candidates = append(candidates, config.ExpandPath(envCred))
			}
			if runtime.GOOS == "windows" {
				if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
					candidates = append(candidates, filepath.Join(appData, "gcloud", "application_default_credentials.json"))
				}
			}
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				candidates = append(candidates, filepath.Join(home, ".config", "gcloud", "application_default_credentials.json"))
			}
		} else if store != nil {
			cliDir := store.ResolveColabConfigDir()
			if cliDir != "" {
				candidates = append(candidates, filepath.Join(cliDir, "token.json"))
			}
		}
	}

	for _, p := range candidates {
		if p == "" {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var creds authorizedUserCreds
		if json.Unmarshal(raw, &creds) != nil {
			continue
		}
		if strings.TrimSpace(creds.Type) != "" && strings.TrimSpace(creds.Type) != "authorized_user" {
			return authorizedUserCreds{}, false
		}
		if strings.TrimSpace(creds.ClientID) != "" &&
			strings.TrimSpace(creds.ClientSecret) != "" &&
			strings.TrimSpace(creds.RefreshToken) != "" {
			return creds, true
		}
	}
	return authorizedUserCreds{}, false
}

func refreshAccessTokenWithCreds(
	ctx context.Context,
	client *http.Client,
	tokenURL string,
	creds authorizedUserCreds,
) (string, time.Time, error) {
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = defaultOAuthTokenURI
	}
	form := url.Values{}
	form.Set("client_id", creds.ClientID)
	form.Set("client_secret", creds.ClientSecret)
	form.Set("refresh_token", creds.RefreshToken)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return "", time.Time{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", time.Time{}, err
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", time.Time{}, fmt.Errorf("解析刷新令牌响应失败 (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.TrimSpace(parsed.AccessToken) == "" {
		detail := parsed.ErrorDesc
		if detail == "" {
			detail = parsed.Error
		}
		if detail == "" {
			detail = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return "", time.Time{}, fmt.Errorf("刷新 Google 访问令牌失败: %s", detail)
	}
	ttl := time.Duration(parsed.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 55 * time.Minute
	}
	return parsed.AccessToken, time.Now().Add(ttl), nil
}

func doColabJSONGet(
	ctx context.Context,
	client *http.Client,
	targetURL string,
	accessToken string,
	quotaProjectID string,
) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Colab-Client-Agent", "colab-cli")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if strings.TrimSpace(quotaProjectID) != "" {
		if u, uErr := url.Parse(targetURL); uErr == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), "googleapis.com") {
			req.Header.Set("X-Goog-User-Project", strings.TrimSpace(quotaProjectID))
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, stripXSSIPrefix(body), nil
}

func probeColabTierHTTP(
	ctx context.Context,
	client *http.Client,
	ep tierEndpoints,
	accessToken string,
	quotaProjectID string,
	skipOfficial bool,
) (AccountTierInfo, bool, error) {
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	var probe rawTierProbeResult

	if status, body, err := doColabJSONGet(ctx, client, ep.ccuInfoURL, accessToken, ""); err == nil && status >= 200 && status < 300 {
		var ccu rawCCUInfoPayload
		if json.Unmarshal(body, &ccu) == nil {
			probe.HasCCUInfo = true
			if ccu.CurrentBalance != nil {
				probe.CurrentBalance = *ccu.CurrentBalance
			}
			probe.HasFreeQuotaInfo = ccu.FreeCCUQuotaInfo != nil
			probe.EligibleGPUs = ccu.EligibleGPUs
			probe.IneligibleGPUs = ccu.IneligibleGPUs
			probe.EligibleTPUs = ccu.EligibleTPUs
			probe.IneligibleTPUs = ccu.IneligibleTPUs
		}
	} else if err != nil && skipOfficial {
		return AccountTierInfo{}, false, err
	}

	if !skipOfficial {
		if status, body, err := doColabJSONGet(ctx, client, ep.publicSubURL, accessToken, quotaProjectID); err == nil {
			if status >= 200 && status < 300 {
				var sub rawPublicSubscriptionPayload
				if json.Unmarshal(body, &sub) == nil {
					probe.PublicTierRaw = sub.Tier
				}
			} else if status == http.StatusForbidden || status == http.StatusUnauthorized {
				probe.PublicAPIDenied = true
			}
		}

		if NormalizeSubscriptionTier(probe.PublicTierRaw) == "" {
			if status, body, err := doColabJSONGet(ctx, client, ep.gapiUserInfoURL, accessToken, quotaProjectID); err == nil {
				if status >= 200 && status < 300 {
					var ui rawGAPIUserInfoPayload
					if json.Unmarshal(body, &ui) == nil {
						probe.GAPITierRaw = ui.SubscriptionTier
						probe.GAPIEligible = ui.EligibleAccelerators
						probe.GAPIIneligible = ui.IneligibleAccelerators
						if ui.FreeCCUQuotaInfo != nil {
							probe.HasFreeQuotaInfo = true
						}
					}
				} else if status == http.StatusForbidden || status == http.StatusUnauthorized {
					probe.GAPIUserInfoDenied = true
				}
			}
		}
	}

	info := resolveTierFromProbe(probe)
	bothDenied := !skipOfficial && probe.PublicAPIDenied && probe.GAPIUserInfoDenied
	if info.SubscriptionTier == "" && len(info.EligibleGPUs) == 0 && len(info.EligibleTPUs) == 0 {
		return info, bothDenied, errors.New("未能从 Colab 接口获取会员等级或可用加速器信息")
	}
	return info, bothDenied, nil
}

func resolveColabPython(colabBin string) string {
	candidates := make([]string, 0, 8)
	addCandidate := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			candidates = append(candidates, p)
		}
	}

	if strings.TrimSpace(colabBin) != "" {
		resolvedBin := colabBin
		if linkTarget, err := filepath.EvalSymlinks(colabBin); err == nil && linkTarget != "" {
			resolvedBin = linkTarget
		}
		if data, err := os.ReadFile(resolvedBin); err == nil && bytes.HasPrefix(data, []byte("#!")) {
			if nl := bytes.IndexByte(data, '\n'); nl > 2 {
				shebang := strings.TrimSpace(string(data[2:nl]))
				fields := strings.Fields(shebang)
				if len(fields) > 0 {
					if filepath.Base(fields[0]) == "env" && len(fields) > 1 {
						if lp, lpErr := exec.LookPath(fields[1]); lpErr == nil {
							addCandidate(lp)
						}
					} else {
						addCandidate(fields[0])
					}
				}
			}
		}
		binDir := filepath.Dir(resolvedBin)
		if runtime.GOOS == "windows" {
			addCandidate(filepath.Join(binDir, "python.exe"))
			addCandidate(filepath.Join(binDir, "python3.exe"))
		} else {
			addCandidate(filepath.Join(binDir, "python3"))
			addCandidate(filepath.Join(binDir, "python"))
		}
	}

	addUVToolPython := func(root string) {
		if strings.TrimSpace(root) == "" {
			return
		}
		if runtime.GOOS == "windows" {
			addCandidate(filepath.Join(root, "google-colab-cli", "Scripts", "python.exe"))
		} else {
			addCandidate(filepath.Join(root, "google-colab-cli", "bin", "python3"))
			addCandidate(filepath.Join(root, "google-colab-cli", "bin", "python"))
		}
	}
	if uvDir := strings.TrimSpace(os.Getenv("UV_TOOL_DIR")); uvDir != "" {
		addUVToolPython(uvDir)
	}
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			addUVToolPython(filepath.Join(appData, "uv", "tools"))
		}
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			addUVToolPython(filepath.Join(localAppData, "uv", "tools"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		addUVToolPython(filepath.Join(home, ".local", "share", "uv", "tools"))
		addUVToolPython(filepath.Join(home, "Library", "Application Support", "uv", "tools"))
	}

	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

const colabTierPythonHelper = `
import json, os, sys, warnings
from unittest.mock import patch

auth_mode = (sys.argv[1] if len(sys.argv) > 1 else "oauth2").strip().lower()
skip_official = (sys.argv[2] if len(sys.argv) > 2 else "0").strip() == "1"

import google.auth
from google.auth import _cloud_sdk
from google.auth.transport.requests import AuthorizedSession, Request
from google.oauth2.credentials import Credentials
from colab_cli.auth import PUBLIC_SCOPES, _get_token_from_keyring, LEGACY_TOKEN_PATH

creds = None
if auth_mode == "adc":
    with warnings.catch_warnings(), patch.object(_cloud_sdk, "get_project_id", return_value="colab-cli"):
        warnings.filterwarnings("ignore", message=r"Your application has authenticated using end user credentials.*", category=UserWarning)
        creds, _ = google.auth.default(scopes=list(PUBLIC_SCOPES))
    if not creds or not creds.valid:
        if creds and creds.refresh_token:
            creds.refresh(Request())
else:
    token_json = None
    try:
        token_json = _get_token_from_keyring()
    except Exception:
        token_json = None
    if not token_json and os.path.exists(LEGACY_TOKEN_PATH):
        with open(LEGACY_TOKEN_PATH, "r", encoding="utf-8") as f:
            token_json = f.read()
    if not token_json:
        sys.exit(2)
    creds = Credentials.from_authorized_user_info(json.loads(token_json), PUBLIC_SCOPES)
    if not creds.valid:
        if creds.expired and creds.refresh_token:
            creds.refresh(Request())
        else:
            sys.exit(2)

if not creds:
    sys.exit(2)

sess = AuthorizedSession(creds)
headers = {"Accept": "application/json", "X-Colab-Client-Agent": "colab-cli"}

def fetch_json(url):
    try:
        r = sess.get(url, headers=headers, timeout=12)
        text = r.text or ""
        if text.startswith(")]}'\n"):
            text = text[5:]
        elif text.startswith(")]}'\r\n"):
            text = text[6:]
        elif text.startswith(")]}'"):
            text = text[4:]
        data = None
        try:
            data = json.loads(text) if text.strip() else None
        except Exception:
            data = None
        return r.status_code, data
    except Exception:
        return 0, None

ccu_status, ccu_data = fetch_json("https://colab.research.google.com/tun/m/ccu-info?authuser=0")
pub_status, pub_data = (0, None)
gapi_status, gapi_data = (0, None)

if not skip_official:
    pub_status, pub_data = fetch_json("https://colaboratory.googleapis.com/v1beta/subscription")
    pub_tier = (pub_data or {}).get("tier", "") if isinstance(pub_data, dict) else ""
    if not pub_tier or pub_tier == "SUBSCRIPTION_TIER_UNSPECIFIED":
        gapi_status, gapi_data = fetch_json("https://colab.pa.googleapis.com/v1/user-info?get_ccu_consumption_info=true")

out = {
    "ccu_status": ccu_status,
    "ccu": ccu_data if isinstance(ccu_data, dict) else None,
    "pub_status": pub_status,
    "pub_tier": (pub_data or {}).get("tier", "") if isinstance(pub_data, dict) else "",
    "gapi_status": gapi_status,
    "gapi": gapi_data if isinstance(gapi_data, dict) else None,
}
print(json.dumps(out))
`

func (s *Service) probeAccountTierDefault(ctx context.Context, acc config.AccountProfile, skipOfficial bool) (AccountTierInfo, bool, error) {
	if s == nil || s.store == nil {
		return AccountTierInfo{}, false, errors.New("service store unavailable")
	}
	if !s.store.IsColabEnabled() {
		return AccountTierInfo{}, false, errors.New("colab disabled")
	}

	ep := defaultTierEndpoints()
	cache := s.getAccountCache(acc.ID)

	if creds, ok := resolveAccountAuthorizedUserCreds(s.store, acc); ok {
		httpClient, err := s.store.BuildHTTPClientForAccount(acc.ID, 12*time.Second)
		if err != nil {
			httpClient = &http.Client{Timeout: 12 * time.Second}
		}
		tok, exp := cache.getAccessToken()
		if tok == "" || time.Now().Add(2*time.Minute).After(exp) {
			freshTok, freshExp, refErr := refreshAccessTokenWithCreds(ctx, httpClient, ep.oauthTokenURL, creds)
			if refErr == nil && freshTok != "" {
				cache.setAccessToken(freshTok, freshExp)
				tok = freshTok
			}
		}
		if tok != "" {
			return probeColabTierHTTP(ctx, httpClient, ep, tok, creds.QuotaProjectID, skipOfficial)
		}
	}

	colabBin, err := s.store.ResolveColabBin()
	if err != nil {
		return AccountTierInfo{}, false, err
	}
	pyBin := resolveColabPython(colabBin)
	if pyBin == "" {
		return AccountTierInfo{}, false, errors.New("未找到 colab-cli Python 运行环境")
	}

	authMode := s.store.ResolveAccountAuthMode(acc.ID)
	skipFlag := "0"
	if skipOfficial {
		skipFlag = "1"
	}
	cmd := exec.CommandContext(ctx, pyBin, "-", authMode, skipFlag)
	cmd.Env = s.store.BuildSubprocessEnvForAccount(acc.ID)
	cmd.Stdin = strings.NewReader(colabTierPythonHelper)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if runErr := cmd.Run(); runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		return AccountTierInfo{}, false, fmt.Errorf("探测 Colab 会员等级失败: %s", msg)
	}

	var helperOut struct {
		CCUStatus  int                     `json:"ccu_status"`
		CCU        *rawCCUInfoPayload      `json:"ccu"`
		PubStatus  int                     `json:"pub_status"`
		PubTier    string                  `json:"pub_tier"`
		GAPIStatus int                     `json:"gapi_status"`
		GAPI       *rawGAPIUserInfoPayload `json:"gapi"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &helperOut); err != nil {
		return AccountTierInfo{}, false, fmt.Errorf("解析 Colab 会员等级输出失败: %w", err)
	}

	var probe rawTierProbeResult
	if helperOut.CCUStatus >= 200 && helperOut.CCUStatus < 300 && helperOut.CCU != nil {
		probe.HasCCUInfo = true
		if helperOut.CCU.CurrentBalance != nil {
			probe.CurrentBalance = *helperOut.CCU.CurrentBalance
		}
		probe.HasFreeQuotaInfo = helperOut.CCU.FreeCCUQuotaInfo != nil
		probe.EligibleGPUs = helperOut.CCU.EligibleGPUs
		probe.IneligibleGPUs = helperOut.CCU.IneligibleGPUs
		probe.EligibleTPUs = helperOut.CCU.EligibleTPUs
		probe.IneligibleTPUs = helperOut.CCU.IneligibleTPUs
	}
	if helperOut.PubStatus >= 200 && helperOut.PubStatus < 300 {
		probe.PublicTierRaw = helperOut.PubTier
	} else if helperOut.PubStatus == http.StatusForbidden || helperOut.PubStatus == http.StatusUnauthorized {
		probe.PublicAPIDenied = true
	}
	if helperOut.GAPIStatus >= 200 && helperOut.GAPIStatus < 300 && helperOut.GAPI != nil {
		probe.GAPITierRaw = helperOut.GAPI.SubscriptionTier
		probe.GAPIEligible = helperOut.GAPI.EligibleAccelerators
		probe.GAPIIneligible = helperOut.GAPI.IneligibleAccelerators
		if helperOut.GAPI.FreeCCUQuotaInfo != nil {
			probe.HasFreeQuotaInfo = true
		}
	} else if helperOut.GAPIStatus == http.StatusForbidden || helperOut.GAPIStatus == http.StatusUnauthorized {
		probe.GAPIUserInfoDenied = true
	}

	info := resolveTierFromProbe(probe)
	bothDenied := !skipOfficial && probe.PublicAPIDenied && probe.GAPIUserInfoDenied
	if info.SubscriptionTier == "" && len(info.EligibleGPUs) == 0 && len(info.EligibleTPUs) == 0 {
		return info, bothDenied, errors.New("未能获取 Colab 会员等级或可用加速器信息")
	}
	return info, bothDenied, nil
}

// SubscriptionTierDisplayLabelWithSource returns a readable label for a normalized subscription tier and source.
func SubscriptionTierDisplayLabelWithSource(tier, source string) string {
	isInferred := strings.ToLower(strings.TrimSpace(source)) == TierSourceCCUInfo
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case SubscriptionTierProPlus:
		if isInferred {
			return "Pro+ / Ultra"
		}
		return "Colab Pro+"
	case SubscriptionTierPro:
		if isInferred {
			return "Pro / 付费"
		}
		return "Colab Pro"
	case SubscriptionTierPaid:
		return "付费算力"
	case SubscriptionTierFree:
		return "免费版"
	default:
		return "当前账号"
	}
}

// SubscriptionTierDisplayLabel returns a readable Chinese label for a normalized subscription tier.
func SubscriptionTierDisplayLabel(tier string) string {
	return SubscriptionTierDisplayLabelWithSource(tier, "")
}

func containsUpper(list []string, target string) bool {
	want := strings.ToUpper(strings.TrimSpace(target))
	if want == "" {
		return false
	}
	for _, item := range list {
		if strings.ToUpper(strings.TrimSpace(item)) == want {
			return true
		}
	}
	return false
}

func isSingleShapeAccelerator(gpu, tpu string) bool {
	g := strings.ToUpper(strings.TrimSpace(gpu))
	t := strings.ToUpper(strings.TrimSpace(tpu))
	return g == "L4" || t == "V5E1" || t == "V6E1"
}

// ValidateCreateSessionForTier checks whether req is permitted under the account's detected tier and eligible hardware.
// It fails open when tier and hardware eligibility lists are all empty (not yet detected).
func ValidateCreateSessionForTier(req CreateSessionRequest, tier AccountTierInfo) error {
	normTier := strings.ToLower(strings.TrimSpace(tier.SubscriptionTier))
	if normTier == "" &&
		len(tier.EligibleGPUs) == 0 &&
		len(tier.IneligibleGPUs) == 0 &&
		len(tier.EligibleTPUs) == 0 &&
		len(tier.IneligibleTPUs) == 0 {
		return nil
	}

	label := SubscriptionTierDisplayLabelWithSource(normTier, tier.SubscriptionTierSource)
	gpu := strings.ToUpper(strings.TrimSpace(req.GPU))
	tpu := strings.ToUpper(strings.TrimSpace(req.TPU))

	if gpu != "" {
		switch {
		case containsUpper(tier.IneligibleGPUs, gpu):
			if len(tier.EligibleGPUs) > 0 {
				return fmt.Errorf("当前账号等级（%s）不支持创建 %s 设备（可用 GPU：%s）", label, gpu, strings.Join(tier.EligibleGPUs, " / "))
			}
			return fmt.Errorf("当前账号等级（%s）不支持创建 %s 设备", label, gpu)
		case len(tier.EligibleGPUs) > 0 && !containsUpper(tier.EligibleGPUs, gpu):
			return fmt.Errorf("当前账号等级（%s）不支持创建 %s 设备（可用 GPU：%s）", label, gpu, strings.Join(tier.EligibleGPUs, " / "))
		case len(tier.EligibleGPUs) == 0 && normTier == SubscriptionTierFree && gpu != "T4":
			return fmt.Errorf("免费版账号不支持创建 %s 设备，仅支持 CPU 或 T4", gpu)
		}
	}

	if tpu != "" {
		switch {
		case containsUpper(tier.IneligibleTPUs, tpu):
			if len(tier.EligibleTPUs) > 0 {
				return fmt.Errorf("当前账号等级（%s）不支持创建 TPU %s 设备（可用 TPU：%s）", label, tpu, strings.Join(tier.EligibleTPUs, " / "))
			}
			return fmt.Errorf("当前账号等级（%s）不支持创建 TPU %s 设备", label, tpu)
		case len(tier.EligibleTPUs) > 0 && !containsUpper(tier.EligibleTPUs, tpu):
			return fmt.Errorf("当前账号等级（%s）不支持创建 TPU %s 设备（可用 TPU：%s）", label, tpu, strings.Join(tier.EligibleTPUs, " / "))
		case len(tier.EligibleTPUs) == 0 && normTier == SubscriptionTierFree && (tpu == "V6E1" || len(tier.EligibleGPUs) > 0):
			return fmt.Errorf("当前账号等级（%s）不支持创建 TPU %s 设备", label, tpu)
		}
	}

	if req.HighMem && !isSingleShapeAccelerator(gpu, tpu) && normTier == SubscriptionTierFree {
		return errors.New("免费版账号不支持高内存规格 (High-RAM)，请关闭高内存选项或切换至付费 / Colab Pro 账号")
	}
	return nil
}

