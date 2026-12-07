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
	"os/exec"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/config"
)

const defaultColabAPIBase = "https://colab.research.google.com"

// ErrOrphanValidation marks user-input or naming-conflict validation errors during orphan operations.
var ErrOrphanValidation = errors.New("orphan validation error")

type colabRuntimeProxyInfo struct {
	Token                 string `json:"token"`
	TokenExpiresInSeconds int64  `json:"tokenExpiresInSeconds"`
	URL                   string `json:"url"`
}

type colabAssignment struct {
	Endpoint         string                 `json:"endpoint"`
	Accelerator      string                 `json:"accelerator"`
	Variant          any                    `json:"variant"`
	MachineShape     any                    `json:"machineShape"`
	RuntimeProxyInfo *colabRuntimeProxyInfo `json:"runtimeProxyInfo"`
}

func (s *Service) resolveOrphanAPIBases() (colabBase string, tokenURL string) {
	colabBase = defaultColabAPIBase
	tokenURL = defaultOAuthTokenURI
	if s != nil {
		if strings.TrimSpace(s.colabAPIBase) != "" {
			colabBase = strings.TrimRight(strings.TrimSpace(s.colabAPIBase), "/")
		}
		if strings.TrimSpace(s.oauthTokenURL) != "" {
			tokenURL = strings.TrimSpace(s.oauthTokenURL)
		}
	}
	return colabBase, tokenURL
}

func normalizeAssignmentVariant(raw any) string {
	switch v := raw.(type) {
	case string:
		switch strings.ToUpper(strings.TrimSpace(v)) {
		case "1", "GPU", "VARIANT_GPU":
			return "GPU"
		case "2", "TPU", "VARIANT_TPU":
			return "TPU"
		case "0", "DEFAULT", "VARIANT_UNSPECIFIED", "":
			return "DEFAULT"
		default:
			return strings.ToUpper(strings.TrimSpace(v))
		}
	case float64:
		switch int(v) {
		case 1:
			return "GPU"
		case 2:
			return "TPU"
		default:
			return "DEFAULT"
		}
	case int:
		switch v {
		case 1:
			return "GPU"
		case 2:
			return "TPU"
		default:
			return "DEFAULT"
		}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			switch n {
			case 1:
				return "GPU"
			case 2:
				return "TPU"
			}
		}
		return "DEFAULT"
	default:
		return "DEFAULT"
	}
}

func normalizeAssignmentMachineShape(raw any) string {
	switch v := raw.(type) {
	case string:
		switch strings.ToUpper(strings.TrimSpace(v)) {
		case "1", "HIGH_RAM", "HIGHMEM", "HIGH-MEM", "SHAPE_HIGHMEM":
			return "HIGH_RAM"
		case "0", "STANDARD", "SHAPE_STANDARD", "":
			return "STANDARD"
		default:
			return strings.ToUpper(strings.TrimSpace(v))
		}
	case float64:
		if int(v) == 1 {
			return "HIGH_RAM"
		}
		return "STANDARD"
	case int:
		if v == 1 {
			return "HIGH_RAM"
		}
		return "STANDARD"
	case json.Number:
		if n, err := v.Int64(); err == nil && n == 1 {
			return "HIGH_RAM"
		}
		return "STANDARD"
	default:
		return "STANDARD"
	}
}

func normalizeAssignmentAccelerator(raw string) string {
	up := strings.ToUpper(strings.TrimSpace(raw))
	if up == "" || up == "NONE" || up == "CPU" {
		return "NONE"
	}
	return up
}

func listAssignmentsHTTP(ctx context.Context, client *http.Client, baseURL, accessToken string) ([]colabAssignment, int, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	target := strings.TrimRight(baseURL, "/") + "/tun/m/assignments?authuser=0"
	status, body, err := doColabJSONGet(ctx, client, target, accessToken, "")
	if err != nil {
		return nil, status, err
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", status)
		}
		return nil, status, fmt.Errorf("查询 Colab 分配列表失败 (%d): %s", status, msg)
	}
	var payload struct {
		Assignments []colabAssignment `json:"assignments"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, status, fmt.Errorf("解析 Colab 分配列表失败: %w", err)
	}
	return payload.Assignments, status, nil
}

func unassignEndpointHTTP(ctx context.Context, client *http.Client, baseURL, accessToken, endpoint string) (int, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	base := strings.TrimRight(baseURL, "/")
	epEscaped := url.PathEscape(strings.TrimSpace(endpoint))
	target := base + "/tun/m/unassign/" + epEscaped + "?authuser=0"

	status, body, err := doColabJSONGet(ctx, client, target, accessToken, "")
	if err != nil {
		return status, err
	}
	if status == http.StatusNotFound || status == http.StatusGone {
		return status, nil
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", status)
		}
		return status, fmt.Errorf("获取释放令牌失败 (%d): %s", status, msg)
	}

	var xsrf struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &xsrf); err != nil {
		return status, fmt.Errorf("解析释放 XSRF 令牌失败: %w", err)
	}
	xsrfToken := strings.TrimSpace(xsrf.Token)
	if xsrfToken == "" {
		return status, errors.New("Colab 服务端返回了空的 XSRF 释放令牌")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Colab-Client-Agent", "colab-cli")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("X-Goog-Colab-Token", xsrfToken)

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	postBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return resp.StatusCode, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(stripXSSIPrefix(postBody)))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return resp.StatusCode, fmt.Errorf("释放孤立实例失败 (%d): %s", resp.StatusCode, msg)
	}
	return resp.StatusCode, nil
}

const colabOrphanPythonHelper = `
import json, os, sys, warnings
from urllib.parse import quote
from unittest.mock import patch

auth_mode = (sys.argv[1] if len(sys.argv) > 1 else "oauth2").strip().lower()
action = (sys.argv[2] if len(sys.argv) > 2 else "").strip().lower()
endpoint = (sys.argv[3] if len(sys.argv) > 3 else "").strip()
base_url = (sys.argv[4] if len(sys.argv) > 4 else "https://colab.research.google.com").strip().rstrip("/")

import google.auth
from google.auth import _cloud_sdk
from google.auth.transport.requests import AuthorizedSession, Request
from google.oauth2.credentials import Credentials
from colab_cli.auth import PUBLIC_SCOPES, _get_token_from_keyring, LEGACY_TOKEN_PATH

def strip_xssi(text):
    text = text or ""
    if text.startswith(")]}'\r\n"):
        return text[6:]
    if text.startswith(")]}'\n"):
        return text[5:]
    if text.startswith(")]}'"):
        return text[4:]
    return text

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

if action == "list_assignments":
    r = sess.get(f"{base_url}/tun/m/assignments?authuser=0", headers=headers, timeout=15)
    body = strip_xssi(r.text).strip()
    if r.status_code < 200 or r.status_code >= 300:
        sys.stderr.write(f"HTTP {r.status_code}: {body}")
        sys.exit(1)
    data = json.loads(body) if body else {}
    print(json.dumps({"assignments": data.get("assignments") or []}))
elif action == "unassign":
    if not endpoint:
        sys.stderr.write("missing endpoint")
        sys.exit(2)
    url = f"{base_url}/tun/m/unassign/{quote(endpoint, safe='')}?authuser=0"
    r1 = sess.get(url, headers=headers, timeout=15)
    if r1.status_code in (404, 410):
        print(json.dumps({"ok": True, "status": r1.status_code}))
        sys.exit(0)
    b1 = strip_xssi(r1.text).strip()
    if r1.status_code < 200 or r1.status_code >= 300:
        sys.stderr.write(f"GET HTTP {r1.status_code}: {b1}")
        sys.exit(1)
    xsrf = (json.loads(b1) if b1 else {}).get("token", "")
    if not xsrf:
        sys.stderr.write("missing xsrf token")
        sys.exit(1)
    post_headers = dict(headers)
    post_headers["X-Goog-Colab-Token"] = xsrf
    r2 = sess.post(url, headers=post_headers, timeout=15)
    if r2.status_code in (404, 410) or (200 <= r2.status_code < 300):
        print(json.dumps({"ok": True, "status": r2.status_code}))
        sys.exit(0)
    sys.stderr.write(f"POST HTTP {r2.status_code}: {strip_xssi(r2.text).strip()}")
    sys.exit(1)
else:
    sys.stderr.write(f"unknown action: {action}")
    sys.exit(2)
`

func (s *Service) runOrphanPythonAction(ctx context.Context, acc config.AccountProfile, action, endpoint string) ([]byte, error) {
	if s == nil || s.store == nil {
		return nil, errors.New("service store unavailable")
	}
	colabBin, err := s.store.ResolveColabBin()
	if err != nil {
		return nil, err
	}
	pyBin := resolveColabPython(colabBin)
	if pyBin == "" {
		return nil, errors.New("未找到 colab-cli Python 运行环境")
	}
	baseURL, _ := s.resolveOrphanAPIBases()
	authMode := s.store.ResolveAccountAuthMode(acc.ID)
	cmd := exec.CommandContext(ctx, pyBin, "-", authMode, action, endpoint, baseURL)
	cmd.Env = s.store.BuildSubprocessEnvForAccount(acc.ID)
	cmd.Stdin = strings.NewReader(colabOrphanPythonHelper)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if runErr := cmd.Run(); runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		return nil, fmt.Errorf("执行 Colab 孤立会话操作失败: %s", msg)
	}
	return stdout.Bytes(), nil
}

func (s *Service) getAuthorizedHTTPClientAndToken(ctx context.Context, acc config.AccountProfile) (*http.Client, string, authorizedUserCreds, bool, error) {
	creds, ok := resolveAccountAuthorizedUserCreds(s.store, acc)
	if !ok {
		return nil, "", authorizedUserCreds{}, false, nil
	}
	_, tokenURL := s.resolveOrphanAPIBases()
	cache := s.getAccountCache(acc.ID)
	var httpClient *http.Client
	if s.store != nil {
		if c, err := s.store.BuildHTTPClientForAccount(acc.ID, 15*time.Second); err == nil && c != nil {
			httpClient = c
		}
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	tok, exp := cache.getAccessToken()
	if tok == "" || time.Now().Add(2*time.Minute).After(exp) {
		freshTok, freshExp, err := refreshAccessTokenWithCreds(ctx, httpClient, tokenURL, creds)
		if err != nil {
			return httpClient, "", creds, true, err
		}
		cache.setAccessToken(freshTok, freshExp)
		tok = freshTok
	}
	return httpClient, tok, creds, true, nil
}

func (s *Service) fetchAccountAssignments(ctx context.Context, acc config.AccountProfile) ([]colabAssignment, error) {
	if s == nil || s.store == nil {
		return nil, errors.New("service store unavailable")
	}
	if !s.store.IsColabEnabled() {
		return nil, errors.New("Colab 功能未启用")
	}

	baseURL, tokenURL := s.resolveOrphanAPIBases()
	cache := s.getAccountCache(acc.ID)
	httpClient, tok, creds, hasFileCreds, err := s.getAuthorizedHTTPClientAndToken(ctx, acc)
	if hasFileCreds {
		if err != nil {
			return nil, err
		}
		list, status, listErr := listAssignmentsHTTP(ctx, httpClient, baseURL, tok)
		if status == http.StatusUnauthorized {
			cache.setAccessToken("", time.Time{})
			freshTok, freshExp, refErr := refreshAccessTokenWithCreds(ctx, httpClient, tokenURL, creds)
			if refErr == nil && freshTok != "" {
				cache.setAccessToken(freshTok, freshExp)
				list, _, listErr = listAssignmentsHTTP(ctx, httpClient, baseURL, freshTok)
			}
		}
		return list, listErr
	}

	raw, err := s.runOrphanPythonAction(ctx, acc, "list_assignments", "")
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Assignments []colabAssignment `json:"assignments"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析 Colab 分配列表失败: %w", err)
	}
	return parsed.Assignments, nil
}

func (s *Service) unassignAccountEndpoint(ctx context.Context, acc config.AccountProfile, endpoint string) error {
	if s == nil || s.store == nil {
		return errors.New("service store unavailable")
	}
	if !s.store.IsColabEnabled() {
		return errors.New("Colab 功能未启用")
	}

	baseURL, tokenURL := s.resolveOrphanAPIBases()
	cache := s.getAccountCache(acc.ID)
	httpClient, tok, creds, hasFileCreds, err := s.getAuthorizedHTTPClientAndToken(ctx, acc)
	if hasFileCreds {
		if err != nil {
			return err
		}
		status, unassignErr := unassignEndpointHTTP(ctx, httpClient, baseURL, tok, endpoint)
		if status == http.StatusUnauthorized {
			cache.setAccessToken("", time.Time{})
			freshTok, freshExp, refErr := refreshAccessTokenWithCreds(ctx, httpClient, tokenURL, creds)
			if refErr == nil && freshTok != "" {
				cache.setAccessToken(freshTok, freshExp)
				_, unassignErr = unassignEndpointHTTP(ctx, httpClient, baseURL, freshTok, endpoint)
			}
		}
		return unassignErr
	}

	_, err = s.runOrphanPythonAction(ctx, acc, "unassign", endpoint)
	return err
}

func generateAdoptedSessionName(a colabAssignment, existing map[string]localSessionState) string {
	accNorm := normalizeAssignmentAccelerator(a.Accelerator)
	prefix := "cpu"
	if accNorm != "" && accNorm != "NONE" {
		prefix = strings.ToLower(accNorm)
	}
	prefix = sanitizeNameToken(prefix)
	if prefix == "" {
		prefix = "colab"
	}

	epClean := sanitizeNameToken(strings.ToLower(strings.TrimSpace(a.Endpoint)))
	suffix := epClean
	if len(suffix) > 6 {
		suffix = suffix[len(suffix)-6:]
	}
	base := prefix
	if suffix != "" {
		base = prefix + "-" + suffix
	}
	if len(base) > 56 {
		base = base[:56]
	}
	if !IsValidSessionName(base) {
		base = "colab-node"
	}

	candidate := base
	for i := 2; ; i++ {
		if _, exists := existing[candidate]; !exists && IsValidSessionName(candidate) {
			return candidate
		}
		next := fmt.Sprintf("%s-%d", base, i)
		if len(next) > 64 {
			next = fmt.Sprintf("%s-%d", base[:56], i)
		}
		candidate = next
	}
}

func sanitizeNameToken(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

var provisionReconcileMu sync.Mutex

// SnapshotAccountAssignmentEndpoints captures the account's currently active server-side assignment endpoints.
func (s *Service) SnapshotAccountAssignmentEndpoints(ctx context.Context, accountID string) (map[string]struct{}, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	acc := s.resolveAccount(accountID)
	assignments, err := s.fetchAccountAssignments(ctx, acc)
	if err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(assignments))
	for _, a := range assignments {
		if ep := strings.TrimSpace(a.Endpoint); ep != "" {
			out[ep] = struct{}{}
		}
	}
	return out, nil
}

// ReconcileProvisionedSession checks whether a provisioning request actually succeeded on Google Colab
// (producing a server-side assignment not in baselineEndpoints and absent from local sessions.json),
// and automatically adopts it into the account's local sessions.json so callers do not keep retrying into HTTP 412.
func (s *Service) ReconcileProvisionedSession(
	ctx context.Context,
	req CreateSessionRequest,
	baselineEndpoints map[string]struct{},
	preferredName string,
) (*SessionInfo, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.store == nil || !s.store.IsColabEnabled() {
		return nil, false, nil
	}

	acc := s.resolveAccount(req.AccountID)
	sessionsPath := s.resolveSessionFilePath(acc.ID)
	if strings.TrimSpace(sessionsPath) == "" {
		return nil, false, errors.New("未配置账号本地 sessions.json 路径")
	}

	wantVariant := "DEFAULT"
	wantAcc := "NONE"
	if tpu := strings.TrimSpace(req.TPU); tpu != "" {
		wantVariant = "TPU"
		wantAcc = normalizeAssignmentAccelerator(tpu)
	} else if gpu := strings.TrimSpace(req.GPU); gpu != "" {
		wantVariant = "GPU"
		wantAcc = normalizeAssignmentAccelerator(gpu)
	}
	wantShape := "STANDARD"
	if req.HighMem && wantAcc != "L4" && wantAcc != "V5E1" && wantAcc != "V6E1" {
		wantShape = "HIGH_RAM"
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}

	var (
		finalName   string
		ep          string
		normVariant string
		normAcc     string
		normShape   string
		expiresAt   *time.Time
		adopted     bool
	)
	if err := func() error {
		provisionReconcileMu.Lock()
		defer provisionReconcileMu.Unlock()

		assignments, err := s.fetchAccountAssignments(ctx, acc)
		if err != nil {
			return err
		}

		localMap, _ := loadLocalSessions(sessionsPath)
		localEndpoints := make(map[string]struct{}, len(localMap))
		for name, st := range localMap {
			if e := strings.TrimSpace(st.Endpoint); e != "" && name != "" && name != "?" {
				localEndpoints[e] = struct{}{}
			}
		}

		var chosen *colabAssignment
		for i := range assignments {
			a := &assignments[i]
			e := strings.TrimSpace(a.Endpoint)
			if !IsValidEndpoint(e) {
				continue
			}
			if _, inBaseline := baselineEndpoints[e]; inBaseline {
				continue
			}
			if _, alreadyManaged := localEndpoints[e]; alreadyManaged {
				continue
			}
			if normalizeAssignmentVariant(a.Variant) != wantVariant || normalizeAssignmentAccelerator(a.Accelerator) != wantAcc {
				continue
			}
			if normalizeAssignmentMachineShape(a.MachineShape) == wantShape {
				chosen = a
				break
			}
			if chosen == nil {
				chosen = a
			}
		}
		if chosen == nil {
			return nil
		}

		ep = strings.TrimSpace(chosen.Endpoint)
		for _, cand := range []string{strings.TrimSpace(req.Name), strings.TrimSpace(preferredName)} {
			if cand == "" || cand == "?" || !IsValidSessionName(cand) {
				continue
			}
			if existing, used := localMap[cand]; !used || strings.TrimSpace(existing.Endpoint) == ep {
				finalName = cand
				break
			}
		}
		if finalName == "" {
			finalName = generateAdoptedSessionName(*chosen, localMap)
		}

		proxyToken := ""
		proxyURL := ""
		if chosen.RuntimeProxyInfo != nil {
			proxyToken = strings.TrimSpace(chosen.RuntimeProxyInfo.Token)
			proxyURL = strings.TrimSpace(chosen.RuntimeProxyInfo.URL)
			if chosen.RuntimeProxyInfo.TokenExpiresInSeconds > 0 {
				t := time.Now().UTC().Add(time.Duration(chosen.RuntimeProxyInfo.TokenExpiresInSeconds) * time.Second)
				expiresAt = &t
			}
		}

		normAcc = normalizeAssignmentAccelerator(chosen.Accelerator)
		normVariant = normalizeAssignmentVariant(chosen.Variant)
		normShape = normalizeAssignmentMachineShape(chosen.MachineShape)

		state := localSessionState{
			Name:           finalName,
			Token:          proxyToken,
			URL:            proxyURL,
			Endpoint:       ep,
			TokenExpiresAt: expiresAt,
			Variant:        normVariant,
			Accelerator:    normAcc,
			MachineShape:   normShape,
		}

		if err := upsertLocalSession(sessionsPath, state); err != nil {
			return fmt.Errorf("写入本地 sessions.json 失败: %w", err)
		}
		adopted = true
		return nil
	}(); err != nil {
		return nil, false, err
	}
	if !adopted {
		return nil, false, nil
	}

	s.recordSessionCreatedAt(acc.ID, finalName, ep, normVariant, normAcc, normShape, time.Now().UTC(), "reconcile")
	s.InvalidateSessionsForAccount(acc.ID)

	baseURL, _ := s.resolveOrphanAPIBases()
	proHours, _ := s.configuredRuntimeHours()
	accTier, accMaxHours := s.resolveAccountTierAndRuntimeHours(acc.ID)
	if accMaxHours <= 0 {
		accMaxHours = proHours
	}
	key := FormatSessionRef(acc.ID, finalName)
	info := &SessionInfo{
		Key:                     key,
		Provider:                "colab",
		WorkDir:                 "/content",
		Capabilities:            DefaultCapabilitiesForProvider("colab"),
		AccountID:               acc.ID,
		AccountName:             acc.Name,
		AccountEmail:            acc.Email,
		AccountColor:            acc.Color,
		AccountSubscriptionTier: accTier,
		MaxRuntimeHours:         accMaxHours,
		Name:                    finalName,
		Endpoint:       ep,
		Hardware:       hardwareLabel(normAcc),
		Accelerator:    normAcc,
		Shape:          shapeDisplayLabel(normShape),
		Variant:        normVariant,
		Status:         "IDLE",
		TokenExpiresAt: expiresAt,
		CreatedAt:      s.resolveSessionCreatedAt(acc.ID, finalName, ep),
		IsOrphan:       false,
		ConnectURL:     BuildConnectURL(baseURL, ep),
	}
	return info, true, nil
}

// AdoptOrphanSession writes an existing server-side orphan Colab runtime into the account's local sessions.json
// so it becomes a managed first-class Colab node that can be configured, monitored, used, and stopped.
func (s *Service) AdoptOrphanSession(ctx context.Context, accountID, endpoint, desiredName string) (*SessionInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ep := strings.TrimSpace(endpoint)
	if !IsValidEndpoint(ep) {
		return nil, fmt.Errorf("%w: 无效的孤立设备 Endpoint %q", ErrOrphanValidation, endpoint)
	}

	desired := strings.TrimSpace(desiredName)
	if desired != "" && (desired == "?" || !IsValidSessionName(desired)) {
		return nil, fmt.Errorf("%w: 无效的设备名称 %q（仅支持字母数字开头，可含 ._- 且不超过 64 字符）", ErrOrphanValidation, desiredName)
	}

	acc := s.resolveAccount(accountID)
	sessionsPath := s.resolveSessionFilePath(acc.ID)
	if strings.TrimSpace(sessionsPath) == "" {
		return nil, errors.New("未配置账号本地 sessions.json 路径")
	}

	localMap, _ := loadLocalSessions(sessionsPath)
	existingNameForEndpoint := ""
	var existingStateForEndpoint localSessionState
	for name, st := range localMap {
		if strings.TrimSpace(st.Endpoint) == ep && name != "" && name != "?" {
			existingNameForEndpoint = name
			existingStateForEndpoint = st
			break
		}
	}

	if desired != "" {
		if existing, exists := localMap[desired]; exists && strings.TrimSpace(existing.Endpoint) != ep {
			return nil, fmt.Errorf("%w: 会话名称 %q 已被其他设备 (%s) 占用", ErrOrphanValidation, desired, existing.Endpoint)
		}
	}

	assignments, err := s.fetchAccountAssignments(ctx, acc)
	if err != nil {
		return nil, err
	}

	var matched *colabAssignment
	for i := range assignments {
		if strings.TrimSpace(assignments[i].Endpoint) == ep {
			matched = &assignments[i]
			break
		}
	}
	if matched == nil {
		s.InvalidateSessionsForAccount(acc.ID)
		return nil, fmt.Errorf("%w: 服务端未找到孤立设备 %s（可能已被回收或释放）", ErrOrphanValidation, ep)
	}

	finalName := desired
	if finalName == "" {
		if existingNameForEndpoint != "" {
			finalName = existingNameForEndpoint
		} else {
			finalName = generateAdoptedSessionName(*matched, localMap)
		}
	}

	proxyToken := ""
	proxyURL := ""
	var expiresAt *time.Time
	if matched.RuntimeProxyInfo != nil {
		proxyToken = strings.TrimSpace(matched.RuntimeProxyInfo.Token)
		proxyURL = strings.TrimSpace(matched.RuntimeProxyInfo.URL)
		if matched.RuntimeProxyInfo.TokenExpiresInSeconds > 0 {
			t := time.Now().UTC().Add(time.Duration(matched.RuntimeProxyInfo.TokenExpiresInSeconds) * time.Second)
			expiresAt = &t
		}
	}
	if proxyToken == "" && existingStateForEndpoint.Token != "" {
		proxyToken = existingStateForEndpoint.Token
	}
	if proxyURL == "" && existingStateForEndpoint.URL != "" {
		proxyURL = existingStateForEndpoint.URL
	}
	if expiresAt == nil && existingStateForEndpoint.TokenExpiresAt != nil {
		expiresAt = existingStateForEndpoint.TokenExpiresAt
	}

	normAcc := normalizeAssignmentAccelerator(matched.Accelerator)
	normVariant := normalizeAssignmentVariant(matched.Variant)
	normShape := normalizeAssignmentMachineShape(matched.MachineShape)

	state := localSessionState{
		Name:           finalName,
		Token:          proxyToken,
		URL:            proxyURL,
		Endpoint:       ep,
		TokenExpiresAt: expiresAt,
		Variant:        normVariant,
		Accelerator:    normAcc,
		MachineShape:   normShape,
		KernelID:       existingStateForEndpoint.KernelID,
		SessionID:      existingStateForEndpoint.SessionID,
		LastExecution:  existingStateForEndpoint.LastExecution,
		Running:        existingStateForEndpoint.Running,
	}

	if err := upsertLocalSession(sessionsPath, state); err != nil {
		return nil, fmt.Errorf("写入本地 sessions.json 失败: %w", err)
	}
	s.InvalidateSessionsForAccount(acc.ID)

	if refreshed, listErr := s.ListSessionsForAccount(ctx, acc.ID, true); listErr == nil {
		for i := range refreshed {
			item := &refreshed[i]
			if !item.IsOrphan && (item.Name == finalName || strings.TrimSpace(item.Endpoint) == ep) {
				return item, nil
			}
		}
	}

	baseURL, _ := s.resolveOrphanAPIBases()
	proHours, _ := s.configuredRuntimeHours()
	accTier, accMaxHours := s.resolveAccountTierAndRuntimeHours(acc.ID)
	if accMaxHours <= 0 {
		accMaxHours = proHours
	}
	key := FormatSessionRef(acc.ID, finalName)
	fallback := &SessionInfo{
		Key:                     key,
		Provider:                "colab",
		WorkDir:                 "/content",
		Capabilities:            DefaultCapabilitiesForProvider("colab"),
		AccountID:               acc.ID,
		AccountName:             acc.Name,
		AccountEmail:            acc.Email,
		AccountColor:            acc.Color,
		AccountSubscriptionTier: accTier,
		MaxRuntimeHours:         accMaxHours,
		Name:                    finalName,
		Endpoint:       ep,
		Hardware:       hardwareLabel(normAcc),
		Accelerator:    normAcc,
		Shape:          shapeDisplayLabel(normShape),
		Variant:        normVariant,
		Status:         "IDLE",
		Running:        state.Running,
		KernelID:       state.KernelID,
		SessionID:      state.SessionID,
		TokenExpiresAt: expiresAt,
		CreatedAt:      s.resolveSessionCreatedAt(acc.ID, finalName, ep),
		IsOrphan:       false,
		ConnectURL:     BuildConnectURL(baseURL, ep),
	}
	return fallback, nil
}

// StopOrphanSession terminates a server-side orphan Colab runtime via Google Colab's unassign API
// and removes any stale local session entries referencing that endpoint.
func (s *Service) StopOrphanSession(ctx context.Context, accountID, endpoint string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ep := strings.TrimSpace(endpoint)
	if !IsValidEndpoint(ep) {
		return "", fmt.Errorf("%w: 无效的孤立设备 Endpoint %q", ErrOrphanValidation, endpoint)
	}

	acc := s.resolveAccount(accountID)
	if err := s.unassignAccountEndpoint(ctx, acc, ep); err != nil {
		return "", err
	}
	if sessionsPath := s.resolveSessionFilePath(acc.ID); strings.TrimSpace(sessionsPath) != "" {
		_, _ = deleteLocalSessionByEndpoint(sessionsPath, ep)
	}
	s.InvalidateSessionsForAccount(acc.ID)
	return fmt.Sprintf("已释放孤立会话 %s", ep), nil
}
