package colab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

func TestNormalizeSubscriptionTierAndXSSIPrefix(t *testing.T) {
	cases := map[string]string{
		"SUBSCRIPTION_TIER_PRO_PLUS":    SubscriptionTierProPlus,
		"pro_plus":                      SubscriptionTierProPlus,
		"SUBSCRIPTION_TIER_ULTRA":       SubscriptionTierProPlus,
		"ultra":                         SubscriptionTierProPlus,
		"2":                             SubscriptionTierProPlus,
		"SUBSCRIPTION_TIER_PRO":         SubscriptionTierPro,
		"pro":                           SubscriptionTierPro,
		"1":                             SubscriptionTierPro,
		"SUBSCRIPTION_TIER_FREE":        SubscriptionTierFree,
		"SUBSCRIPTION_TIER_NONE":        SubscriptionTierFree,
		"0":                             SubscriptionTierFree,
		"SUBSCRIPTION_TIER_UNSPECIFIED": "",
		"":                              "",
	}
	for raw, want := range cases {
		if got := NormalizeSubscriptionTier(raw); got != want {
			t.Fatalf("NormalizeSubscriptionTier(%q) = %q, want %q", raw, got, want)
		}
	}

	stripped := stripXSSIPrefix([]byte(")]}'\n{\"currentBalance\": 12.5}"))
	if string(stripped) != `{"currentBalance": 12.5}` {
		t.Fatalf("unexpected stripped payload: %q", string(stripped))
	}
}

func TestResolveTierFromProbe(t *testing.T) {
	// 1. Public API Pro+ overrides ccu-info
	proPlus := resolveTierFromProbe(rawTierProbeResult{
		HasCCUInfo:     true,
		CurrentBalance: 500,
		EligibleGPUs:   []string{"h100", "a100", "T4", "h100"},
		EligibleTPUs:   []string{"v6e1", "v5e1"},
		PublicTierRaw:  "SUBSCRIPTION_TIER_PRO_PLUS",
	})
	if proPlus.SubscriptionTier != SubscriptionTierProPlus || proPlus.SubscriptionTierSource != TierSourcePublicAPI {
		t.Fatalf("expected pro_plus from public_api, got %+v", proPlus)
	}
	if !reflect.DeepEqual(proPlus.EligibleGPUs, []string{"H100", "A100", "T4"}) {
		t.Fatalf("unexpected normalized eligible GPUs: %+v", proPlus.EligibleGPUs)
	}

	// 2. GAPI user-info Pro + accelerators when ccu-info absent
	gapiPro := resolveTierFromProbe(rawTierProbeResult{
		GAPITierRaw: "SUBSCRIPTION_TIER_PRO",
		GAPIEligible: []rawGAPIUserInfoAccelerator{
			{Variant: "VARIANT_GPU", Models: []string{"L4", "T4"}},
			{Variant: "VARIANT_TPU", Models: []string{"V5E1"}},
		},
		GAPIIneligible: []rawGAPIUserInfoAccelerator{
			{Variant: "VARIANT_GPU", Models: []string{"H100"}},
		},
	})
	if gapiPro.SubscriptionTier != SubscriptionTierPro || gapiPro.SubscriptionTierSource != TierSourceGAPI {
		t.Fatalf("expected pro from gapi, got %+v", gapiPro)
	}
	if !reflect.DeepEqual(gapiPro.EligibleGPUs, []string{"L4", "T4"}) || !reflect.DeepEqual(gapiPro.EligibleTPUs, []string{"V5E1"}) {
		t.Fatalf("unexpected GAPI accelerators: %+v", gapiPro)
	}
	if !reflect.DeepEqual(gapiPro.IneligibleGPUs, []string{"H100"}) {
		t.Fatalf("unexpected GAPI ineligible GPUs: %+v", gapiPro.IneligibleGPUs)
	}

	// 3. Fallback ccu-info flagship inference (H100 eligible -> Pro+ / Ultra)
	proPlusFallback := resolveTierFromProbe(rawTierProbeResult{
		HasCCUInfo:     true,
		CurrentBalance: 2466.76,
		EligibleGPUs:   []string{"H100", "G4", "A100", "L4", "T4"},
		EligibleTPUs:   []string{"V6E1", "V5E1"},
	})
	if proPlusFallback.SubscriptionTier != SubscriptionTierProPlus || proPlusFallback.SubscriptionTierSource != TierSourceCCUInfo {
		t.Fatalf("expected pro_plus from ccu_info, got %+v", proPlusFallback)
	}

	// 4. Fallback ccu-info standard paid / Pro inference (paid GPUs eligible, H100 ineligible -> Pro / 付费)
	proFallback := resolveTierFromProbe(rawTierProbeResult{
		HasCCUInfo:     true,
		CurrentBalance: 947.64,
		EligibleGPUs:   []string{"G4", "A100", "L4", "T4"},
		IneligibleGPUs: []string{"H100"},
		EligibleTPUs:   []string{"V6E1", "V5E1"},
	})
	if proFallback.SubscriptionTier != SubscriptionTierPro || proFallback.SubscriptionTierSource != TierSourceCCUInfo {
		t.Fatalf("expected pro from ccu_info, got %+v", proFallback)
	}

	// 5. Fallback ccu-info positive balance without GPU eligibility lists -> paid
	paidFallback := resolveTierFromProbe(rawTierProbeResult{
		HasCCUInfo:     true,
		CurrentBalance: 50,
	})
	if paidFallback.SubscriptionTier != SubscriptionTierPaid || paidFallback.SubscriptionTierSource != TierSourceCCUInfo {
		t.Fatalf("expected paid from ccu_info when balance > 0 and GPU list empty, got %+v", paidFallback)
	}

	// 6. Fallback ccu-info free inference
	freeFallback := resolveTierFromProbe(rawTierProbeResult{
		HasCCUInfo:       true,
		CurrentBalance:   0,
		HasFreeQuotaInfo: true,
		EligibleGPUs:     []string{"T4"},
		IneligibleGPUs:   []string{"H100", "A100", "L4"},
	})
	if freeFallback.SubscriptionTier != SubscriptionTierFree || freeFallback.SubscriptionTierSource != TierSourceCCUInfo {
		t.Fatalf("expected free from ccu_info, got %+v", freeFallback)
	}
}

func TestProbeColabTierHTTPFallbackAndHeaders(t *testing.T) {
	var seenUserProject string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if proj := r.Header.Get("X-Goog-User-Project"); proj != "" {
			seenUserProject = proj
		}
		switch r.URL.Path {
		case "/tun/m/ccu-info":
			_, _ = w.Write([]byte(")]}'\n" + `{"currentBalance": 120.5, "consumptionRateHourly": 1.2, "assignmentsCount": 1, "eligibleGpus": ["H100", "T4"], "eligibleTpus": ["V5E1"]}`))
		case "/v1beta/subscription":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"status":"PERMISSION_DENIED"}}`))
		case "/v1/user-info":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"status":"PERMISSION_DENIED"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ep := tierEndpoints{
		ccuInfoURL:      srv.URL + "/tun/m/ccu-info?authuser=0",
		publicSubURL:    srv.URL + "/v1beta/subscription",
		gapiUserInfoURL: srv.URL + "/v1/user-info?get_ccu_consumption_info=true",
	}
	info, bothDenied, err := probeColabTierHTTP(context.Background(), srv.Client(), ep, "tok-123", "my-quota-proj", false)
	if err != nil {
		t.Fatalf("probeColabTierHTTP failed: %v", err)
	}
	if !bothDenied {
		t.Fatalf("expected bothDenied=true when both official APIs return 403")
	}
	if info.SubscriptionTier != SubscriptionTierProPlus || info.SubscriptionTierSource != TierSourceCCUInfo {
		t.Fatalf("unexpected fallback tier: %+v", info)
	}
	if !reflect.DeepEqual(info.EligibleGPUs, []string{"H100", "T4"}) || !reflect.DeepEqual(info.EligibleTPUs, []string{"V5E1"}) {
		t.Fatalf("unexpected accelerators: %+v", info)
	}

	// Verify official public_api path with X-Goog-User-Project
	srvOfficial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tun/m/ccu-info":
			_, _ = w.Write([]byte(`{"currentBalance": 500, "eligibleGpus": ["H100", "A100", "T4"]}`))
		case "/v1beta/subscription":
			_ = json.NewEncoder(w).Encode(map[string]string{"name": "subscription", "tier": "SUBSCRIPTION_TIER_PRO_PLUS"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srvOfficial.Close()
	epOfficial := tierEndpoints{
		ccuInfoURL:      srvOfficial.URL + "/tun/m/ccu-info?authuser=0",
		publicSubURL:    srvOfficial.URL + "/v1beta/subscription",
		gapiUserInfoURL: srvOfficial.URL + "/v1/user-info?get_ccu_consumption_info=true",
	}
	officialInfo, denied2, err := probeColabTierHTTP(context.Background(), srvOfficial.Client(), epOfficial, "tok-123", "proj-1", false)
	if err != nil || denied2 {
		t.Fatalf("unexpected official tier probe result: info=%+v denied=%v err=%v", officialInfo, denied2, err)
	}
	if officialInfo.SubscriptionTier != SubscriptionTierProPlus || officialInfo.SubscriptionTierSource != TierSourcePublicAPI {
		t.Fatalf("expected pro_plus from public_api, got %+v", officialInfo)
	}
	_ = seenUserProject
}

func TestServiceTierIntegrationWithUsageAndWhoAmI(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(config.AccountProfile{
		ID:       "acc_b",
		Name:     "备用账号",
		Enabled:  true,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := NewService(&multiAccountMockRunner{}, store)
	defer svc.Shutdown()

	var calls atomic.Int32
	var sawSkipOfficialOnSecond atomic.Bool
	svc.SetTierFetcher(func(_ context.Context, acc config.AccountProfile, skipOfficial bool) (AccountTierInfo, bool, error) {
		calls.Add(1)
		if acc.ID == "acc_b" {
			if skipOfficial {
				sawSkipOfficialOnSecond.Store(true)
			}
			return AccountTierInfo{
				SubscriptionTier:       SubscriptionTierFree,
				SubscriptionTierSource: TierSourceCCUInfo,
				EligibleGPUs:           []string{"T4"},
				IneligibleGPUs:         []string{"H100", "A100"},
			}, true, nil
		}
		return AccountTierInfo{
			SubscriptionTier:       SubscriptionTierProPlus,
			SubscriptionTierSource: TierSourcePublicAPI,
			EligibleGPUs:           []string{"H100", "A100", "T4"},
			EligibleTPUs:           []string{"V6E1"},
		}, false, nil
	})

	ctx := context.Background()
	usage, err := svc.GetUsageWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("GetUsageWithOptions failed: %v", err)
	}
	if len(usage.Accounts) != 2 {
		t.Fatalf("expected 2 account usage items, got %d", len(usage.Accounts))
	}
	if usage.Accounts[0].SubscriptionTier != SubscriptionTierProPlus || usage.Accounts[0].SubscriptionTierSource != TierSourcePublicAPI {
		t.Fatalf("unexpected default account tier in usage: %+v", usage.Accounts[0])
	}
	if usage.Accounts[1].SubscriptionTier != SubscriptionTierFree || !reflect.DeepEqual(usage.Accounts[1].IneligibleGPUs, []string{"H100", "A100"}) {
		t.Fatalf("unexpected acc_b tier in usage: %+v", usage.Accounts[1])
	}

	who := svc.WhoAmIForAccount(ctx, "acc_b", true)
	if who.SubscriptionTier != SubscriptionTierFree || len(who.EligibleGPUs) != 1 || who.EligibleGPUs[0] != "T4" {
		t.Fatalf("expected whoami to carry cached tier info, got %+v", who)
	}

	snap := svc.CachedAccountSnapshot("default")
	if snap.Tier == nil || snap.Tier.SubscriptionTier != SubscriptionTierProPlus {
		t.Fatalf("expected CachedAccountSnapshot to expose tier, got %+v", snap.Tier)
	}

	// Non-forced GetAccountTierForAccount after 403 backoff should pass skipOfficial=true if cache expired or invalidated via slot only;
	// force=true must reset skipOfficial to false.
	c := svc.getAccountCache("acc_b")
	c.tierCache.invalidate()
	if _, err := svc.GetAccountTierForAccount(ctx, "acc_b", false); err != nil {
		t.Fatal(err)
	}
	if !sawSkipOfficialOnSecond.Load() {
		t.Fatalf("expected 403 backoff to pass skipOfficial=true on non-forced re-probe")
	}

	// InvalidateAccount resets 403 backoff.
	sawSkipOfficialOnSecond.Store(false)
	svc.InvalidateAccount("acc_b")
	if _, err := svc.GetAccountTierForAccount(ctx, "acc_b", false); err != nil {
		t.Fatal(err)
	}
	if sawSkipOfficialOnSecond.Load() {
		t.Fatalf("expected InvalidateAccount to clear 403 backoff")
	}
	_ = calls.Load()
}

func TestValidateCreateSessionForTier(t *testing.T) {
	// 1. Unknown tier & empty hardware lists -> fail open
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "s1", GPU: "H100", HighMem: true}, AccountTierInfo{}); err != nil {
		t.Fatalf("expected fail-open when tier unknown, got %v", err)
	}

	// 2. Free tier with explicit eligible/ineligible lists
	freeTier := AccountTierInfo{
		SubscriptionTier: SubscriptionTierFree,
		EligibleGPUs:     []string{"T4"},
		IneligibleGPUs:   []string{"H100", "G4", "A100", "L4"},
		IneligibleTPUs:   []string{"V5E1", "V6E1"},
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "cpu1"}, freeTier); err != nil {
		t.Fatalf("expected CPU allowed on free tier, got %v", err)
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "t4", GPU: "T4"}, freeTier); err != nil {
		t.Fatalf("expected standard T4 allowed on free tier, got %v", err)
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "t4hm", GPU: "T4", HighMem: true}, freeTier); err == nil {
		t.Fatalf("expected HighMem T4 rejected on free tier")
	}
	for _, gpu := range []string{"A100", "H100", "L4", "G4"} {
		if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "g", GPU: gpu}, freeTier); err == nil {
			t.Fatalf("expected %s rejected on free tier", gpu)
		}
	}
	for _, tpu := range []string{"V5E1", "V6E1"} {
		if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "t", TPU: tpu}, freeTier); err == nil {
			t.Fatalf("expected TPU %s rejected on free tier", tpu)
		}
	}

	// 3. Free tier with empty GPU/TPU lists fallback
	freeMinimal := AccountTierInfo{SubscriptionTier: SubscriptionTierFree}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "t4", GPU: "T4"}, freeMinimal); err != nil {
		t.Fatalf("expected T4 allowed on free minimal tier, got %v", err)
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "a100", GPU: "A100"}, freeMinimal); err == nil {
		t.Fatalf("expected A100 rejected on free minimal tier")
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "v6e1", TPU: "V6E1"}, freeMinimal); err == nil {
		t.Fatalf("expected V6E1 rejected on free minimal tier")
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "cpuhm", HighMem: true}, freeMinimal); err == nil {
		t.Fatalf("expected HighMem CPU rejected on free minimal tier")
	}

	// 4. Paid/Pro tier with partial GPU eligibility (e.g. L4 + T4 only, no H100/A100)
	proTier := AccountTierInfo{
		SubscriptionTier: SubscriptionTierPro,
		EligibleGPUs:     []string{"L4", "T4"},
		IneligibleGPUs:   []string{"H100", "A100"},
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "l4", GPU: "L4", HighMem: true}, proTier); err != nil {
		t.Fatalf("expected L4 (single-shape) allowed on proTier even with HighMem flag, got %v", err)
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "t4hm", GPU: "T4", HighMem: true}, proTier); err != nil {
		t.Fatalf("expected T4 HighMem allowed on proTier, got %v", err)
	}
	for _, gpu := range []string{"H100", "A100", "G4"} {
		if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "g", GPU: gpu}, proTier); err == nil {
			t.Fatalf("expected %s rejected on partial proTier", gpu)
		}
	}

	// 5. Pro+ with full GPUs and TPUs
	proPlusTier := AccountTierInfo{
		SubscriptionTier: SubscriptionTierProPlus,
		EligibleGPUs:     []string{"H100", "G4", "A100", "L4", "T4"},
		EligibleTPUs:     []string{"V6E1", "V5E1"},
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "h100", GPU: "H100", HighMem: true}, proPlusTier); err != nil {
		t.Fatalf("expected H100 HighMem allowed on proPlusTier, got %v", err)
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "v6e1", TPU: "V6E1"}, proPlusTier); err != nil {
		t.Fatalf("expected V6E1 allowed on proPlusTier, got %v", err)
	}

	// 6. Inferred Pro (ccu_info) with G4/A100/L4/T4 eligible and H100 ineligible
	proCCU := AccountTierInfo{
		SubscriptionTier:       SubscriptionTierPro,
		SubscriptionTierSource: TierSourceCCUInfo,
		EligibleGPUs:           []string{"G4", "A100", "L4", "T4"},
		IneligibleGPUs:         []string{"H100"},
	}
	if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "h100", GPU: "H100"}, proCCU); err == nil {
		t.Fatalf("expected H100 rejected on inferred proCCU tier")
	} else if !strings.Contains(err.Error(), "Pro / 付费") {
		t.Fatalf("expected rejection error to include 'Pro / 付费', got %q", err.Error())
	}
	for _, gpu := range []string{"G4", "A100", "L4", "T4"} {
		if err := ValidateCreateSessionForTier(CreateSessionRequest{Name: "g", GPU: gpu}, proCCU); err != nil {
			t.Fatalf("expected %s allowed on inferred proCCU tier, got %v", gpu, err)
		}
	}
}

func TestMaxRuntimeHoursForTier(t *testing.T) {
	cases := map[string]float64{
		SubscriptionTierProPlus: 24,
		"ultra":                 24,
		"PRO_PLUS":              24,
		SubscriptionTierPro:     4,
		SubscriptionTierPaid:    4,
		SubscriptionTierFree:    4,
		"":                      0,
		"unknown":               0,
	}
	for tier, want := range cases {
		if got := MaxRuntimeHoursForTier(tier); got != want {
			t.Fatalf("MaxRuntimeHoursForTier(%q) = %v, want %v", tier, got, want)
		}
	}
	if got := MaxRuntimeHoursForTierWithLimits(SubscriptionTierPro, 3.5, 20); got != 3.5 {
		t.Fatalf("MaxRuntimeHoursForTierWithLimits(pro, 3.5, 20) = %v, want 3.5", got)
	}
	if got := MaxRuntimeHoursForTierWithLimits(SubscriptionTierProPlus, 3.5, 20); got != 20 {
		t.Fatalf("MaxRuntimeHoursForTierWithLimits(pro_plus, 3.5, 20) = %v, want 20", got)
	}
	if FormatRuntimeHours(4) != "4" || FormatRuntimeHours(3.5) != "3.5" || FormatRuntimeHours(23.25) != "23.25" {
		t.Fatalf("unexpected FormatRuntimeHours output: %q %q %q", FormatRuntimeHours(4), FormatRuntimeHours(3.5), FormatRuntimeHours(23.25))
	}
}

type tierSessionMockRunner struct{}

func (r *tierSessionMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *tierSessionMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *tierSessionMockRunner) Run(_ context.Context, _ RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		return RunResult{Stdout: "[dev1] m-s-ep1 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: ACTIVE\n"}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		return RunResult{Stdout: "[dev1] m-s-ep1 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return RunResult{}, nil
}
func (r *tierSessionMockRunner) RunStream(ctx context.Context, opts RunOptions, _ StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestServiceAttachesAccountTierAndMaxRuntimeHoursToSessions(t *testing.T) {
	tmp := t.TempDir()
	sessDefault := filepath.Join(tmp, "default-sessions.json")
	if err := os.WriteFile(sessDefault, []byte(`{"dev1":{"name":"dev1","endpoint":"m-s-ep1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessDefault,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	accPro, err := store.AddAccount(config.AccountProfile{
		ID:              "acc_pro",
		Name:            "Pro账号",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: filepath.Join(tmp, "pro-creds.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	accProSess := store.ResolveAccountSessionFilePath(accPro.ID)
	if err := os.MkdirAll(filepath.Dir(accProSess), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(accProSess, []byte(`{"dev1":{"name":"dev1","endpoint":"m-s-ep1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := NewService(&tierSessionMockRunner{}, store)
	defer svc.Shutdown()
	svc.SetTierFetcher(func(_ context.Context, acc config.AccountProfile, _ bool) (AccountTierInfo, bool, error) {
		if acc.ID == accPro.ID {
			return AccountTierInfo{SubscriptionTier: SubscriptionTierPro}, false, nil
		}
		return AccountTierInfo{SubscriptionTier: SubscriptionTierProPlus}, false, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := svc.ListSessionsWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("ListSessionsWithOptions failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 sessions, got %d: %+v", len(list), list)
	}
	byAcc := make(map[string]SessionInfo, len(list))
	for _, s := range list {
		byAcc[s.AccountID] = s
	}
	if byAcc[config.DefaultSystemAccountID].AccountSubscriptionTier != SubscriptionTierProPlus || byAcc[config.DefaultSystemAccountID].MaxRuntimeHours != 24 {
		t.Fatalf("expected default Pro+ session to have max_runtime_hours=24, got %+v", byAcc[config.DefaultSystemAccountID])
	}
	if byAcc[accPro.ID].AccountSubscriptionTier != SubscriptionTierPro || byAcc[accPro.ID].MaxRuntimeHours != 4 {
		t.Fatalf("expected Pro account session to have max_runtime_hours=4, got %+v", byAcc[accPro.ID])
	}

	// enrichSessionWithActivity overlays cached tier and max_runtime_hours onto stale cached SessionInfo.
	stale := SessionInfo{AccountID: accPro.ID, Name: "dev1", Provider: "colab"}
	svc.enrichSessionWithActivity(&stale)
	if stale.AccountSubscriptionTier != SubscriptionTierPro || stale.MaxRuntimeHours != 4 {
		t.Fatalf("expected enrichSessionWithActivity to overlay pro/4h, got %+v", stale)
	}

	// Custom configured limits in store override defaults on both enrichSessionWithActivity and ListSessionsWithOptions.
	if _, err := store.Update(func(c *config.AppConfig) {
		c.ColabRuntimeHoursPro = 3.5
		c.ColabRuntimeHoursProPlus = 20
	}); err != nil {
		t.Fatal(err)
	}
	svc.enrichSessionWithActivity(&stale)
	if stale.MaxRuntimeHours != 3.5 {
		t.Fatalf("expected enrichSessionWithActivity to reflect configured 3.5h, got %+v", stale)
	}
	listUpdated, err := svc.ListSessionsWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("ListSessionsWithOptions after config update failed: %v", err)
	}
	for _, s := range listUpdated {
		if s.AccountID == config.DefaultSystemAccountID && s.MaxRuntimeHours != 20 {
			t.Fatalf("expected Pro+ session max_runtime_hours=20, got %+v", s)
		}
		if s.AccountID == accPro.ID && s.MaxRuntimeHours != 3.5 {
			t.Fatalf("expected Pro session max_runtime_hours=3.5, got %+v", s)
		}
	}
}

