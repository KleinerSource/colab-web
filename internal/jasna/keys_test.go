package jasna

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

func TestJasnaKeyStoreCRUDAndPersistence(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "jasna_keys.json")
	ks := NewJasnaKeyStore(storePath)

	rec1, err := ks.Add(CreateJasnaKeyInput{
		Name:        "Main Key 1",
		LicenseCode: "JASNA-AAAA-BBBB-CCCC-1111",
		Notes:       "primary pool",
	})
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if !IsValidJasnaKeyID(rec1.ID) {
		t.Fatalf("expected valid key id, got %q", rec1.ID)
	}
	if masked := MaskLicenseCode(rec1.LicenseCode); masked != "JASN****1111" {
		t.Fatalf("MaskLicenseCode = %q, want JASN****1111", masked)
	}

	// Duplicate license code must be rejected even with surrounding whitespace
	if _, err := ks.Add(CreateJasnaKeyInput{
		Name:        "Dup",
		LicenseCode: "  JASNA-AAAA-BBBB-CCCC-1111  ",
	}); err == nil {
		t.Fatalf("expected duplicate license code to be rejected")
	}

	// Batch import skips duplicates and empty rows
	batchRes, err := ks.AddBatch([]CreateJasnaKeyInput{
		{Name: "Main Key 1 Dup", LicenseCode: "JASNA-AAAA-BBBB-CCCC-1111"},
		{Name: "Empty", LicenseCode: "   "},
		{Name: "Main Key 2", LicenseCode: "JASNA-DDDD-EEEE-FFFF-2222"},
	})
	if err != nil {
		t.Fatalf("AddBatch failed: %v", err)
	}
	if len(batchRes) != 3 || batchRes[0].Status != "duplicate" || batchRes[1].Status != "invalid" || batchRes[2].Status != "created" {
		t.Fatalf("unexpected AddBatch results: %+v", batchRes)
	}

	// Verify file permissions on Unix (and existence/reload everywhere)
	if info, err := os.Stat(storePath); err != nil {
		t.Fatalf("stat jasna_keys.json failed: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("jasna_keys.json mode = %o, want 0600", info.Mode().Perm())
	}

	// Reload from disk
	ks2 := NewJasnaKeyStore(storePath)
	list := ks2.List()
	if len(list) != 2 || list[0].Name != "Main Key 1" || list[1].Name != "Main Key 2" {
		t.Fatalf("reloaded keys mismatch: %+v", list)
	}

	// Update + Delete
	disabled := false
	upd, err := ks2.Update(rec1.ID, UpdateJasnaKeyInput{Enabled: &disabled})
	if err != nil || upd.Enabled {
		t.Fatalf("Update disable failed: upd=%+v err=%v", upd, err)
	}
	if err := ks2.Delete(rec1.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if len(ks2.List()) != 1 {
		t.Fatalf("expected 1 key remaining after delete, got %d", len(ks2.List()))
	}
}

func TestConfigDoesNotStoreKeysAndMaxConcurrentUpTo24(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	store, err := config.NewStore(cfgPath, config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.Update(func(c *config.AppConfig) {
		c.Jasna.MaxConcurrent = 12
		c.Jasna.LicenseCode = "SHOULD-NOT-PERSIST"
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Jasna.MaxConcurrent; got != 12 {
		t.Fatalf("expected MaxConcurrent=12, got %d", got)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SHOULD-NOT-PERSIST") {
		t.Fatalf("config.json must never persist plaintext license_code")
	}

	_, _ = store.Update(func(c *config.AppConfig) {
		c.Jasna.MaxConcurrent = 99
	})
	if got := store.Get().Jasna.MaxConcurrent; got != config.MaxNodeConcurrent {
		t.Fatalf("expected MaxConcurrent clamped to %d, got %d", config.MaxNodeConcurrent, got)
	}
}

func TestSchedulerPerKey3DevicesAndMultiKeyExpansion(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Scenario A + B + C:
	// - Node1, Node2, Node3: 1 GPU each
	// - NodeMulti: 8 GPUs, MaxConcurrent=8, bound to Key1 + Key2 -> should get up to 6 slots (3 on Key1 + 3 on Key2)
	// - Node4: 1 GPU, also bound to Key1 -> blocked by Key1's 3-device limit when Key1 is already active on 3 other nodes
	for _, n := range []config.SSHNodeConfig{
		{ID: "n1", Name: "N1", Host: "10.0.1.1", User: "root", Enabled: true, MaxConcurrent: 3},
		{ID: "n2", Name: "N2", Host: "10.0.1.2", User: "root", Enabled: true, MaxConcurrent: 3},
		{ID: "n3", Name: "N3", Host: "10.0.1.3", User: "root", Enabled: true, MaxConcurrent: 3},
		{ID: "n4", Name: "N4", Host: "10.0.1.4", User: "root", Enabled: true, MaxConcurrent: 3},
		{ID: "nmulti", Name: "Multi-8GPU", Host: "10.0.1.5", User: "root", Enabled: true, MaxConcurrent: 8},
	} {
		if _, err := store.AddSSHNode(n); err != nil {
			t.Fatal(err)
		}
	}

	reg := nodes.NewRegistry(store, nil)
	nowSec := time.Now().Unix()
	for _, id := range []string{"n1", "n2", "n3", "n4"} {
		reg.UpdateProbeCache("ssh::"+id, nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: nowSec})
	}
	gpu8 := make([]string, 8)
	gpu8Status := make([]GPUStatus, 8)
	for i := 0; i < 8; i++ {
		gpu8[i] = "RTX 4090"
		gpu8Status[i] = GPUStatus{Index: i, Name: "RTX 4090", UtilPercent: 0, MemUsedMB: 200, MemTotalMB: 24576}
	}
	reg.UpdateProbeCache("ssh::nmulti", nodes.ProbeSummary{Online: true, GPUNames: gpu8, GPUCount: 8, ProbedAtSec: nowSec})

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	ks := mgr.GetKeyStore()
	k1, err := ks.Add(CreateJasnaKeyInput{Name: "Key-1", LicenseCode: "KEY-ONE-1111"})
	if err != nil {
		t.Fatal(err)
	}
	k2, err := ks.Add(CreateJasnaKeyInput{Name: "Key-2", LicenseCode: "KEY-TWO-2222"})
	if err != nil {
		t.Fatal(err)
	}

	// Test Scenario A: n1, n2, n3 share k1; n1 running 2, n2 running 1 => k1 has 3/3 active processes globally!
	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n1",
			GPUs:    []GPUStatus{{Index: 0, Name: "L4", MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{k1.ID},
				WorkerReady: true, WorkerVersion: "2.7.0", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100,
			},
			Tasks: []TaskStatus{
				{ID: "jasna_a1", Mode: "run", Stage: "processing", KeyID: k1.ID, TmuxAlive: true},
				{ID: "jasna_a2", Mode: "run", Stage: "processing", KeyID: k1.ID, TmuxAlive: true},
			},
		},
	}
	mgr.overviewCache["ssh::n2"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n2",
			GPUs:    []GPUStatus{{Index: 0, Name: "L4", MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{k1.ID},
				WorkerReady: true, WorkerVersion: "2.7.0", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100,
			},
			Tasks: []TaskStatus{
				{ID: "jasna_b1", Mode: "run", Stage: "encoding", KeyID: k1.ID, TmuxAlive: true},
			},
		},
	}
	mgr.overviewCache["ssh::n3"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n3",
			GPUs:    []GPUStatus{{Index: 0, Name: "L4", MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{k1.ID},
				WorkerReady: true, WorkerVersion: "2.7.0", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100,
			},
		},
	}
	// n4 also has k1 cached, so k1 has 4 nodes in ActivatedKeyIDs, OR let's test n4 blocked by proc cap first
	mgr.overviewCache["ssh::n4"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session: "ssh::n4",
			GPUs:    []GPUStatus{{Index: 0, Name: "L4", MemTotalMB: 24576}},
			Env: EnvStatus{
				JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{k1.ID},
				WorkerReady: true, WorkerVersion: "2.7.0", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100,
			},
		},
	}
	// nmulti has BOTH k1 and k2 activated -> k1 is full (0 slots), k2 has 3 slots free!
	mgr.overviewCache["ssh::nmulti"] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data: &DeviceOverview{
			Session:       "ssh::nmulti",
			MaxConcurrent: 8,
			GPUs:          gpu8Status,
			Env: EnvStatus{
				JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{k1.ID, k2.ID},
				WorkerReady: true, WorkerVersion: "2.7.0", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 200,
			},
		},
	}
	mgr.mu.Unlock()

	cands := mgr.EvaluateNodeReadiness(context.Background())
	cmap := make(map[string]NodeScheduleCandidate, len(cands))
	for _, c := range cands {
		cmap[c.NodeKey] = c
	}

	// n3 is idle locally, yet k1 is at 3/3 global processes -> n3 FreeSlots must be 0 with KeyBlockedReason!
	if cmap["ssh::n3"].FreeSlots != 0 || !strings.Contains(cmap["ssh::n3"].KeyBlockedReason, "3/3") {
		t.Fatalf("expected ssh::n3 blocked by key 3/3 process cap, got FreeSlots=%d KeyBlockedReason=%q",
			cmap["ssh::n3"].FreeSlots, cmap["ssh::n3"].KeyBlockedReason)
	}
	// nmulti has k1 (0 free) + k2 (3 free) -> FreeSlots must be 3 (capped by k2's 3-slot limit, even with 8 GPUs)!
	if cmap["ssh::nmulti"].FreeSlots != 3 {
		t.Fatalf("expected ssh::nmulti FreeSlots=3 (0 from k1 + 3 from k2), got %d (reasons=%v)",
			cmap["ssh::nmulti"].FreeSlots, cmap["ssh::nmulti"].IneligibleReasons)
	}

	// Now free k1 completely (0 running) and remove k1 from n3/n4, leaving k1 on n1, n2, nmulti (3 devices),
	// and k2 ONLY on nmulti -> nmulti must now have 6 FreeSlots (3 from k1 + 3 from k2)!
	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"].data.Tasks = nil
	mgr.overviewCache["ssh::n2"].data.Tasks = nil
	mgr.overviewCache["ssh::n3"].data.Env.ActivatedKeyIDs = nil
	mgr.overviewCache["ssh::n3"].data.Env.Activated = false
	mgr.overviewCache["ssh::n4"].data.Env.ActivatedKeyIDs = nil
	mgr.overviewCache["ssh::n4"].data.Env.Activated = false
	mgr.mu.Unlock()

	cands2 := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range cands2 {
		if c.NodeKey == "ssh::nmulti" {
			if c.FreeSlots != 6 {
				t.Fatalf("expected multi-GPU node with 2 keys to have 6 FreeSlots, got %d (reasons=%v)", c.FreeSlots, c.IneligibleReasons)
			}
		}
	}

	// Verify KeyPoolSnapshot summary
	snap := mgr.GetKeyPoolSnapshot()
	if snap.Summary.EnabledKeys != 2 || snap.Summary.TotalProcessCapacity != 6 || snap.Summary.TotalDeviceCapacity != 6 {
		t.Fatalf("unexpected key pool summary: %+v", snap.Summary)
	}

	// Verify Scenario D: slot-level 15-minute cooldown lease occupancy across multi-key node!
	// 1 residual cooldown lease on k1 (max 3) leaves 2/3 on k1 + 3/3 on k2 = 5 FreeSlots.
	mgr.scheduler.recordKeyNodeCooldownLease(k1.ID, "ssh::nmulti", "t1", time.Now().Add(-1*time.Minute), "模拟 k1 冷却 1")
	cands3 := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range cands3 {
		if c.NodeKey == "ssh::nmulti" {
			if c.FreeSlots != 5 || !c.EligibleForRun {
				t.Fatalf("expected nmulti to keep 5 FreeSlots (2 from k1 + 3 from k2) with 1 k1 cooldown slot, got FreeSlots=%d Eligible=%v Reasons=%v",
					c.FreeSlots, c.EligibleForRun, c.IneligibleReasons)
			}
		}
	}

	// Fill remaining 2 slots on k1 with distinct crashed task leases -> k1 is 3/3 full, nmulti keeps 3 FreeSlots via k2.
	mgr.scheduler.recordKeyNodeCooldownLease(k1.ID, "ssh::nmulti", "t2", time.Now().Add(-40*time.Second), "模拟 k1 冷却 2")
	mgr.scheduler.recordKeyNodeCooldownLease(k1.ID, "ssh::nmulti", "t3", time.Now().Add(-20*time.Second), "模拟 k1 冷却 3")
	cands3Full := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range cands3Full {
		if c.NodeKey == "ssh::nmulti" {
			if c.FreeSlots != 3 || !c.EligibleForRun {
				t.Fatalf("expected nmulti to keep 3 FreeSlots via k2 once k1 has 3 cooldown slots, got FreeSlots=%d Eligible=%v Reasons=%v",
					c.FreeSlots, c.EligibleForRun, c.IneligibleReasons)
			}
		}
	}

	// Verify k1 cooldown lease persists in KeyPoolSnapshot even if node goes offline / Colab deleted
	ks.RecordCooldownLease(k1.ID, "colab::default::ephemeral", "Colab-T4", "t_colab1", time.Now().Add(-2*time.Minute), jasnaLicenseCooldown, "Colab 回收")
	snapAfterColabDel := mgr.GetKeyPoolSnapshot()
	var k1St JasnaKeyStatus
	for _, k := range snapAfterColabDel.Keys {
		if k.ID == k1.ID {
			k1St = k
			break
		}
	}
	foundCoolingColab := false
	for _, u := range k1St.Nodes {
		if u.NodeKey == "colab::default::ephemeral" && u.CooldownUntil != "" && u.CooldownSlots == 1 {
			foundCoolingColab = true
		}
	}
	if !foundCoolingColab {
		t.Fatalf("expected deleted Colab cooldown lease (CooldownSlots=1) to remain visible in KeyPoolSnapshot, got %+v", k1St.Nodes)
	}
	if k1St.CooldownSlots < 4 || k1St.ActiveProcesses < k1St.CooldownSlots || k1St.FreeProcessSlots != 0 {
		t.Fatalf("expected k1 CooldownSlots >= 4 and FreeProcessSlots=0, got %+v", k1St)
	}
}

func TestSchedulerDispatchRespectsKey3ProcessLimitInSameCycle(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// 4 nodes all sharing 1 single key (e.g. 2 procs running or 4 tasks submitted for 1 key)
	// Wait: 3 nodes sharing 1 key; enqueue 5 pending tasks -> at most 3 may dispatch in the same cycle!
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("node%d", i)
		if _, err := store.AddSSHNode(config.SSHNodeConfig{
			ID: id, Name: id, Host: fmt.Sprintf("10.0.2.%d", i), User: "root", Enabled: true, MaxConcurrent: 3,
		}); err != nil {
			t.Fatal(err)
		}
	}
	reg := nodes.NewRegistry(store, nil)
	nowSec := time.Now().Unix()
	for i := 1; i <= 3; i++ {
		reg.UpdateProbeCache(fmt.Sprintf("ssh::node%d", i), nodes.ProbeSummary{
			Online: true, GPUNames: []string{"RTX 4090", "RTX 4090"}, GPUCount: 2, ProbedAtSec: nowSec,
		})
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	k1, err := mgr.GetKeyStore().Add(CreateJasnaKeyInput{Name: "Single-Key", LicenseCode: "KEY-CYCLE-3333"})
	if err != nil {
		t.Fatal(err)
	}

	mgr.mu.Lock()
	for i := 1; i <= 3; i++ {
		sk := fmt.Sprintf("ssh::node%d", i)
		mgr.overviewCache[sk] = overviewCacheEntry{
			fetchedAt: time.Now(),
			data: &DeviceOverview{
				Session: sk,
				GPUs: []GPUStatus{
					{Index: 0, Name: "RTX 4090", MemTotalMB: 24576},
					{Index: 1, Name: "RTX 4090", MemTotalMB: 24576},
				},
				Env: EnvStatus{
					JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{k1.ID},
					WorkerReady: true, WorkerVersion: "2.7.0", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100,
				},
			},
		}
	}
	mgr.mu.Unlock()

	// Publish 5 tasks: total GPU capacity across 3x2GPU nodes is 6, BUT key capacity is strictly 3!
	autoUpFalse := false
	resp, err := mgr.scheduler.PublishTasks(context.Background(), PublishTasksRequest{
		InputSource: "url",
		URLs: []string{
			"https://example.com/1.mp4",
			"https://example.com/2.mp4",
			"https://example.com/3.mp4",
			"https://example.com/4.mp4",
			"https://example.com/5.mp4",
		},
		Mode:       "run",
		Model:      "ltx-undistilled",
		AutoUpload: &autoUpFalse,
		Dispatch:   DispatchPolicy{Mode: DispatchModeAuto},
	})
	if err != nil {
		t.Fatalf("PublishTasks failed: %v", err)
	}
	if len(resp.Tasks) != 5 {
		t.Fatalf("expected 5 tasks, got %d", len(resp.Tasks))
	}

	// PublishTasks synchronously executes a single dispatch cycle. Wait for launched goroutines to settle.
	mgr.scheduler.wg.Wait()

	dispatched := 0
	pending := 0
	for _, mt := range mgr.poolStore.List() {
		if mt.State == StateDispatching || mt.State == StateRunning {
			dispatched++
			if mt.AssignedKeyID != k1.ID {
				t.Fatalf("expected AssignedKeyID=%s, got %q", k1.ID, mt.AssignedKeyID)
			}
		} else if mt.State == StatePending {
			pending++
		}
	}
	// Note: executeDispatch runs async and may mark failed->retrying if spyRunner fails,
	// so check total tasks no longer pending (dispatched+retrying <= 3) and pending >= 2!
	nonPending := len(mgr.poolStore.List()) - pending
	if nonPending > 3 || pending < 2 {
		t.Fatalf("expected at most 3 tasks dispatched under 1 key (6 GPUs available!), got nonPending=%d pending=%d (dispatched=%d)",
			nonPending, pending, dispatched)
	}
}

func TestAllocateKeysForNodesBalancedAndQuotaCap(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var nodeKeys []string
	for i := 1; i <= 7; i++ {
		id := fmt.Sprintf("n%d", i)
		if _, err := store.AddSSHNode(config.SSHNodeConfig{
			ID: id, Name: fmt.Sprintf("Node-%d", i), Host: fmt.Sprintf("10.0.3.%d", i), User: "root", Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		nodeKeys = append(nodeKeys, "ssh::"+id)
	}
	reg := nodes.NewRegistry(store, nil)
	nowSec := time.Now().Unix()
	for _, nk := range nodeKeys {
		reg.UpdateProbeCache(nk, nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: nowSec})
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	k1, _ := mgr.GetKeyStore().Add(CreateJasnaKeyInput{Name: "K1", LicenseCode: "BATCH-KEY-1111"})
	k2, _ := mgr.GetKeyStore().Add(CreateJasnaKeyInput{Name: "K2", LicenseCode: "BATCH-KEY-2222"})

	// 7 nodes, 2 keys -> balanced 4 + 3 (same key can activate > 3 devices)
	plan := mgr.AllocateKeysForNodes(nodeKeys, nil, false)
	if len(plan) != 7 {
		t.Fatalf("expected 7 plan items, got %d", len(plan))
	}

	counts := map[string]int{}
	skipped := 0
	for _, item := range plan {
		if item.Action == "activate" {
			counts[item.KeyID]++
		} else if item.Action == "skip_quota_exceeded" {
			skipped++
		}
	}
	if counts[k1.ID]+counts[k2.ID] != 7 || counts[k1.ID] < 3 || counts[k2.ID] < 3 || skipped != 0 {
		t.Fatalf("expected balanced 4+3 across 7 nodes with 0 skipped, got counts=%v skipped=%d plan=%+v", counts, skipped, plan)
	}

	// Ensure BatchActivateNodes DryRun returns sanitized info without plaintext license codes
	dryResp, err := mgr.BatchActivateNodes(context.Background(), BatchActivateKeysRequest{
		Nodes:  nodeKeys,
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("BatchActivateNodes DryRun failed: %v", err)
	}
	rawJSON, _ := json.Marshal(dryResp)
	if strings.Contains(string(rawJSON), "BATCH-KEY-1111") || strings.Contains(string(rawJSON), "BATCH-KEY-2222") {
		t.Fatalf("BatchActivateNodes response leaked plaintext license code!")
	}
	if dryResp.Activated != 7 || dryResp.Skipped != 0 {
		t.Fatalf("expected dryResp Activated=7 Skipped=0, got %+v", dryResp)
	}
}

func TestManualKeyRemainingQuotaEnforcementAndScheduler(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for i := 1; i <= 2; i++ {
		if _, err := store.AddSSHNode(config.SSHNodeConfig{
			ID:      fmt.Sprintf("node%d", i),
			Name:    fmt.Sprintf("Node-%d", i),
			Host:    fmt.Sprintf("10.0.4.%d", i),
			User:    "root",
			Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	reg := nodes.NewRegistry(store, nil)
	nowSec := time.Now().Unix()
	for _, nk := range []string{"ssh::node1", "ssh::node2"} {
		reg.UpdateProbeCache(nk, nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: nowSec})
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	ks := mgr.GetKeyStore()
	// Out-of-range max_slots must fail
	badNeg := -1
	badHigh := 4
	if _, err := ks.Add(CreateJasnaKeyInput{Name: "BadNeg", LicenseCode: "BAD-NEG-1", MaxSlots: &badNeg}); err == nil {
		t.Fatalf("expected error for max_slots=-1")
	}
	if _, err := ks.Add(CreateJasnaKeyInput{Name: "BadHigh", LicenseCode: "BAD-HIGH-1", MaxSlots: &badHigh}); err == nil {
		t.Fatalf("expected error for max_slots=4")
	}

	// Create key with 1 remaining slot (2 external devices already activated)
	oneSlot := 1
	k1, err := ks.Add(CreateJasnaKeyInput{
		Name:        "ExternalUsed-Key",
		LicenseCode: "EXT-USED-1111",
		MaxSlots:    &oneSlot,
	})
	if err != nil {
		t.Fatalf("Add key failed: %v", err)
	}
	if k1.EffectiveMaxSlots() != 1 || k1.ExternalUsedSlots != 2 {
		t.Fatalf("expected EffectiveMaxSlots=1 ExternalUsedSlots=2, got %d / %d", k1.EffectiveMaxSlots(), k1.ExternalUsedSlots)
	}

	snap := mgr.GetKeyPoolSnapshot()
	if snap.Summary.TotalProcessCapacity != 1 || snap.Summary.FreeProcessSlots != 1 || snap.Summary.TotalDeviceCapacity != 1 {
		t.Fatalf("unexpected capacity summary for 1-slot key: %+v", snap.Summary)
	}
	if snap.Keys[0].MaxSlots != 1 || snap.Keys[0].ExternalUsedSlots != 2 {
		t.Fatalf("unexpected key status slots: %+v", snap.Keys[0])
	}

	// AllocateKeysForNodes can activate both node1 and node2 onto the 1-slot key (devices are unlimited; concurrency is capped at 1)
	plan := mgr.AllocateKeysForNodes([]string{"ssh::node1", "ssh::node2"}, nil, false)
	if len(plan) != 2 || plan[0].Action != "activate" || plan[1].Action != "activate" {
		t.Fatalf("expected both nodes to activate onto 1-slot key, got %+v", plan)
	}

	// Bind k1 to BOTH node1 and node2, run 1 task on node1 -> blocks both node1 AND node2 because MaxSlots=1 globally!
	ks.RecordActivation(k1.ID, "ssh::node1", "Node-1", time.Now())
	ks.RecordActivation(k1.ID, "ssh::node2", "Node-2", time.Now())
	ov1 := &DeviceOverview{
		Session: "ssh::node1",
		GPU:     &GPUStatus{Name: "L4"},
		Env: EnvStatus{
			JasnaInstalled:  true,
			Activated:       true,
			ActivatedKeyIDs: []string{k1.ID},
			DiskFreeGB:      100,
			TmuxReady:       true,
		},
		MaxConcurrent: 3,
		Tasks: []TaskStatus{
			{ID: "jasna_10000001", Stage: "encoding", Mode: "run", KeyID: k1.ID, KeyName: k1.Name},
		},
	}
	ov2 := &DeviceOverview{
		Session: "ssh::node2",
		GPU:     &GPUStatus{Name: "L4"},
		Env: EnvStatus{
			JasnaInstalled:  true,
			Activated:       true,
			ActivatedKeyIDs: []string{k1.ID},
			DiskFreeGB:      100,
			TmuxReady:       true,
		},
		MaxConcurrent: 3,
	}
	mgr.SeedOverviewForTest("ssh::node1", ov1)
	mgr.SeedOverviewForTest("ssh::node2", ov2)

	ev := mgr.scheduler.EvaluateNodes(context.Background())
	var cand1, cand2 *NodeScheduleCandidate
	for i := range ev {
		if ev[i].NodeKey == "ssh::node1" {
			cand1 = &ev[i]
		} else if ev[i].NodeKey == "ssh::node2" {
			cand2 = &ev[i]
		}
	}
	if cand1 == nil || cand1.FreeSlots != 0 || !strings.Contains(cand1.KeyBlockedReason, "1/1") {
		t.Fatalf("expected ssh::node1 blocked at 1/1 for 1-slot key, got %+v", cand1)
	}
	if cand2 == nil || cand2.FreeSlots != 0 || !strings.Contains(cand2.KeyBlockedReason, "1/1") {
		t.Fatalf("expected idle ssh::node2 ALSO blocked at 1/1 while node1 uses the 1 slot, got %+v", cand2)
	}

	// Update key to 0 slots -> status becomes full, AllocateKeysForNodes skips it, and idle node is blocked
	ov1.Tasks = nil
	mgr.SeedOverviewForTest("ssh::node1", ov1)
	zeroSlot := 0
	if _, err := ks.Update(k1.ID, UpdateJasnaKeyInput{MaxSlots: &zeroSlot}); err != nil {
		t.Fatalf("Update max_slots=0 failed: %v", err)
	}
	planZero := mgr.AllocateKeysForNodes([]string{"ssh::node1"}, nil, true)
	if len(planZero) != 1 || planZero[0].Action != "skip_quota_exceeded" {
		t.Fatalf("expected 0-slot key skipped in AllocateKeysForNodes, got %+v", planZero)
	}
	snapAfterZero := mgr.GetKeyPoolSnapshot()
	if snapAfterZero.Keys[0].Status != "full" || snapAfterZero.Keys[0].MaxSlots != 0 || snapAfterZero.Keys[0].ExternalUsedSlots != 3 {
		t.Fatalf("expected full 0-slot key status, got %+v", snapAfterZero.Keys[0])
	}
	evZero := mgr.scheduler.EvaluateNodes(context.Background())
	for _, c := range evZero {
		if c.NodeKey == "ssh::node1" {
			if c.FreeSlots != 0 || !strings.Contains(c.KeyBlockedReason, "可用名额为 0") {
				t.Fatalf("expected 0-slot block reason, got %+v", c)
			}
		}
	}
}

func TestNodeTaskCountDrivesKeyUsageWithoutWorkerKeyID(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, id := range []string{"a", "b", "c"} {
		if _, err := store.AddSSHNode(config.SSHNodeConfig{
			ID: id, Name: "Node-" + strings.ToUpper(id), Host: "10.2.0." + id, User: "root", Enabled: true, MaxConcurrent: 4,
		}); err != nil {
			t.Fatal(err)
		}
	}

	reg := nodes.NewRegistry(store, nil)
	nowSec := time.Now().Unix()
	for _, id := range []string{"a", "b", "c"} {
		reg.UpdateProbeCache("ssh::"+id, nodes.ProbeSummary{Online: true, GPUNames: []string{"L4"}, GPUCount: 1, ProbedAtSec: nowSec})
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	ks := mgr.GetKeyStore()
	k1, err := ks.Add(CreateJasnaKeyInput{Name: "Shared-Key", LicenseCode: "KEY-SHARED-9999"})
	if err != nil {
		t.Fatal(err)
	}

	// Bind k1 on all 3 nodes purely on server side; worker overviews report standard Activated=true without any ActivatedKeyIDs or task KeyIDs.
	for _, id := range []string{"a", "b", "c"} {
		ks.SetNodeBinding(k1.ID, "ssh::"+id, "Node-"+strings.ToUpper(id), time.Now())
	}

	mgr.SeedOverviewForTest("ssh::a", &DeviceOverview{
		Session: "ssh::a",
		GPUs:    []GPUStatus{{Index: 0, Name: "L4"}},
		Env:     EnvStatus{JasnaInstalled: true, Activated: true, LegacyActivated: true, WorkerReady: true, WorkerVersion: "2.7.1", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100, TmuxReady: true},
		Tasks: []TaskStatus{
			{ID: "jasna_a1", Mode: "run", Stage: "processing", TmuxAlive: true},
		},
		MaxConcurrent: 4,
	})
	mgr.SeedOverviewForTest("ssh::b", &DeviceOverview{
		Session: "ssh::b",
		GPUs:    []GPUStatus{{Index: 0, Name: "L4"}},
		Env:     EnvStatus{JasnaInstalled: true, Activated: true, LegacyActivated: true, WorkerReady: true, WorkerVersion: "2.7.1", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100, TmuxReady: true},
		Tasks: []TaskStatus{
			{ID: "jasna_b1", Mode: "run", Stage: "encoding", TmuxAlive: true},
			{ID: "jasna_b2", Mode: "run", Stage: "downloading", TmuxAlive: true},
		},
		MaxConcurrent: 4,
	})
	// Node c is running a trial task (should NOT occupy a license slot) and 0 run tasks.
	mgr.SeedOverviewForTest("ssh::c", &DeviceOverview{
		Session: "ssh::c",
		GPUs:    []GPUStatus{{Index: 0, Name: "L4"}},
		Env:     EnvStatus{JasnaInstalled: true, Activated: true, LegacyActivated: true, WorkerReady: true, WorkerVersion: "2.7.1", RcloneInstalled: true, RcloneConfigured: true, DiskFreeGB: 100, TmuxReady: true},
		Tasks: []TaskStatus{
			{ID: "jasna_c_trial", Mode: "trial", Stage: "processing", TmuxAlive: true},
		},
		MaxConcurrent: 4,
	})

	snap := mgr.GetKeyPoolSnapshot()
	if len(snap.Keys) != 1 || snap.Keys[0].ActiveProcesses != 3 || snap.Keys[0].FreeProcessSlots != 0 || snap.Keys[0].ActiveDevices != 3 {
		t.Fatalf("expected 3 active run processes (ignoring trial) and 3 active devices from server-side bindings, got %+v", snap.Keys)
	}

	ev := mgr.scheduler.EvaluateNodes(context.Background())
	var candC *NodeScheduleCandidate
	for i := range ev {
		if ev[i].NodeKey == "ssh::c" {
			candC = &ev[i]
		}
	}
	if candC == nil || candC.LegacyActivated || candC.FreeSlots != 0 || !strings.Contains(candC.KeyBlockedReason, "3/3") {
		t.Fatalf("expected ssh::c governed by bound key (LegacyActivated=false) and blocked at 3/3 parallel slots, got %+v", candC)
	}

	if _, _, subErr := mgr.resolveKeyForDirectSubmit("ssh::c", "", ""); subErr == nil {
		t.Fatalf("expected resolveKeyForDirectSubmit on ssh::c to reject when shared key is full")
	}

	// Verify SetNodeBinding replaces previous key binding on the same node exclusively.
	k2, err := ks.Add(CreateJasnaKeyInput{Name: "Second-Key", LicenseCode: "KEY-SECOND-8888"})
	if err != nil {
		t.Fatal(err)
	}
	ks.SetNodeBinding(k2.ID, "ssh::c", "Node-C", time.Now())
	if gotIDs := ks.KeyIDsForNode("ssh::c"); len(gotIDs) != 1 || gotIDs[0] != k2.ID {
		t.Fatalf("expected exclusive binding [%s] on ssh::c, got %v", k2.ID, gotIDs)
	}
}

func TestActivateDoesNotSendKeyMetadataAndRedactsSecret(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reCmd := regexp.MustCompile(`(?m)^_cmd = json\.loads\((.+)\)$`)
	reIn := regexp.MustCompile(`(?m)^_in = base64\.b64decode\("([^"]*)"\)$`)

	var spyMu sync.Mutex
	var lastSubcmd string
	var lastPayload map[string]any
	var failActivate atomic.Bool
	secretCode := "JASNA-TOPSECRET-9876"

	runner := &spyRunner{
		onRun: func(_ []string, script string) (colab.RunResult, error) {
			if strings.Contains(script, workerReadySentinel) {
				return colab.RunResult{Stdout: workerReadySentinel + "\n"}, nil
			}
			var subcmd string
			if mCmd := reCmd.FindStringSubmatch(script); len(mCmd) == 2 {
				unquoted, uErr := strconv.Unquote(mCmd[1])
				if uErr != nil {
					unquoted = mCmd[1]
				}
				var cmdSlice []string
				_ = json.Unmarshal([]byte(unquoted), &cmdSlice)
				if len(cmdSlice) >= 2 {
					subcmd = cmdSlice[len(cmdSlice)-1]
				}
			}
			var payload map[string]any
			if mIn := reIn.FindStringSubmatch(script); len(mIn) == 2 {
				if raw, decErr := base64.StdEncoding.DecodeString(mIn[1]); decErr == nil {
					var obj map[string]any
					if json.Unmarshal(raw, &obj) == nil {
						payload = obj
					}
				}
			}
			if subcmd != "" && subcmd != "overview" {
				spyMu.Lock()
				lastSubcmd = subcmd
				if payload != nil {
					lastPayload = payload
				}
				spyMu.Unlock()
			}
			if subcmd == "activate" && failActivate.Load() {
				return colab.RunResult{Stdout: "activation failed for key " + secretCode}, errors.New("exit status 1")
			}
			if subcmd == "task-submit" {
				return colab.RunResult{Stdout: submitSentinel + "{\"id\":\"jasna_12345678\",\"stage\":\"waiting\"}\n"}, nil
			}
			return colab.RunResult{Stdout: "Jasna activated OK: " + secretCode}, nil
		},
	}

	mgr := NewManager(runner, store, nil, nil)
	defer mgr.Shutdown()

	ks := mgr.GetKeyStore()
	rec, err := ks.Add(CreateJasnaKeyInput{Name: "Secret-Key", LicenseCode: secretCode})
	if err != nil {
		t.Fatal(err)
	}

	actRes, err := mgr.ActivateOnlineWithOptions(context.Background(), "default::g4", ActivateNodeRequest{KeyID: rec.ID})
	if err != nil {
		t.Fatalf("ActivateOnlineWithOptions failed: %v", err)
	}
	spyMu.Lock()
	gotSubcmd := lastSubcmd
	gotPayload := lastPayload
	spyMu.Unlock()
	if gotSubcmd != "activate" {
		t.Fatalf("expected activate subcommand, got %q", gotSubcmd)
	}
	if _, hasKeyID := gotPayload["key_id"]; hasKeyID {
		t.Fatalf("activate payload must NOT send key_id to node: %+v", gotPayload)
	}
	if _, hasFP := gotPayload["code_fingerprint"]; hasFP {
		t.Fatalf("activate payload must NOT send code_fingerprint to node: %+v", gotPayload)
	}
	if gotCode, _ := gotPayload["license_code"].(string); gotCode != secretCode {
		t.Fatalf("expected license_code in activate payload")
	}
	if strings.Contains(actRes.Output, secretCode) {
		t.Fatalf("expected secretCode redacted from activation output, got %q", actRes.Output)
	}

	// Error output containing plaintext key must also be redacted.
	failActivate.Store(true)
	_, failErr := mgr.ActivateOnlineWithOptions(context.Background(), "default::g4", ActivateNodeRequest{KeyID: rec.ID})
	if failErr == nil || strings.Contains(failErr.Error(), secretCode) {
		t.Fatalf("expected redacted error on failed activation, got %v", failErr)
	}

	// Verify SubmitTask does not embed key_id or key_name in worker task manifest.
	failActivate.Store(false)
	mgr.SeedOverviewForTest("default::g4", &DeviceOverview{
		Session: "default::g4",
		Env:     EnvStatus{JasnaInstalled: true, Activated: true, LegacyActivated: true, WorkerReady: true, TmuxReady: true},
	})
	if _, subErr := mgr.SubmitTask(context.Background(), "default::g4", SubmitTaskRequest{
		Mode:        "run",
		InputSource: "remote",
		InputPath:   "/content/demo.mp4",
		Model:       "ltx-undistilled",
	}); subErr != nil {
		t.Fatalf("SubmitTask failed: %v", subErr)
	}
	spyMu.Lock()
	gotSubcmd = lastSubcmd
	gotPayload = lastPayload
	spyMu.Unlock()
	if gotSubcmd != "task-submit" {
		t.Fatalf("expected task-submit subcommand, got %q", gotSubcmd)
	}
	manifestMap, ok := gotPayload["manifest"].(map[string]any)
	if !ok {
		t.Fatalf("expected manifest object in task-submit payload, got %+v", gotPayload)
	}
	if _, hasKeyID := manifestMap["key_id"]; hasKeyID {
		t.Fatalf("worker submit manifest must NOT contain key_id: %+v", manifestMap)
	}
	if _, hasKeyName := manifestMap["key_name"]; hasKeyName {
		t.Fatalf("worker submit manifest must NOT contain key_name: %+v", manifestMap)
	}
}

func TestColabReleaseAutoCleansKeyBindings(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-g4"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID: "n1", Name: "SSH-N1", Host: "10.3.0.1", User: "root", Enabled: true, MaxConcurrent: 2,
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	var sseCount atomic.Int32
	mgr.SetKeysChangeHook(func(_ JasnaKeysSnapshot) {
		sseCount.Add(1)
	})

	ks := mgr.GetKeyStore()
	k1, err := ks.Add(CreateJasnaKeyInput{Name: "Colab-Clean-Key", LicenseCode: "KEY-CLEAN-1234"})
	if err != nil {
		t.Fatal(err)
	}

	// 1a. Explicit idle Colab release via InvalidateSession deletes binding row completely, preserves SSH binding.
	ks.SetNodeBinding(k1.ID, "default::g4_idle", "g4_idle", time.Now())
	ks.SetNodeBinding(k1.ID, "ssh::n1", "SSH-N1", time.Now())
	mgr.InvalidateSession("default::g4_idle")

	if gotColab := ks.KeyIDsForNode("default::g4_idle"); len(gotColab) != 0 {
		t.Fatalf("expected default::g4_idle key binding cleaned on InvalidateSession, got %v", gotColab)
	}
	for _, b := range ks.ListBindings() {
		if canonicalSessionKey(b.NodeKey) == canonicalSessionKey("default::g4_idle") {
			t.Fatalf("expected idle Colab binding row deleted completely for default::g4_idle, got %+v", b)
		}
	}
	if gotSSH := ks.KeyIDsForNode("ssh::n1"); len(gotSSH) != 1 || gotSSH[0] != k1.ID {
		t.Fatalf("expected ssh::n1 key binding preserved, got %v", gotSSH)
	}
	if sseCount.Load() == 0 {
		t.Fatalf("expected SSE keys change hook to fire on Colab key cleanup")
	}

	// 1b. Colab release WITH active 15m residual cooldown clears ActivatedAt while preserving unexpired CooldownLeases idempotently.
	ks.SetNodeBinding(k1.ID, "default::g4", "g4", time.Now())
	mgr.scheduler.recordKeyNodeCooldownLease(k1.ID, "default::g4", "jasna_colab_cd1", time.Now().Add(-1*time.Minute), "模拟冷却")

	mgr.InvalidateSession("default::g4")

	if gotColab := ks.KeyIDsForNode("default::g4"); len(gotColab) != 0 {
		t.Fatalf("expected default::g4 active binding cleared on InvalidateSession, got %v", gotColab)
	}
	foundPreservedLease := false
	for _, b := range ks.ListBindings() {
		if canonicalSessionKey(b.NodeKey) == canonicalSessionKey("default::g4") {
			if b.ActivatedAt != "" {
				t.Fatalf("expected ActivatedAt cleared while preserving cooldown lease, got %+v", b)
			}
			if len(b.CooldownLeases) != 1 || b.CooldownLeases[0].TaskID != "jasna_colab_cd1" {
				t.Fatalf("expected 1 preserved cooldown lease jasna_colab_cd1, got %+v", b.CooldownLeases)
			}
			foundPreservedLease = true
		}
	}
	if !foundPreservedLease {
		t.Fatalf("expected unexpired cooldown lease row preserved for released Colab default::g4")
	}
	if secondChanged := mgr.CleanupReleasedColabKeyBindings("default::g4"); secondChanged {
		t.Fatalf("expected repeated CleanupReleasedColabKeyBindings to be idempotent and return false")
	}

	// 2. Unreadable/corrupted sessions.json must NOT spuriously wipe Colab bindings during pollOnlineSessions.
	ks.SetNodeBinding(k1.ID, "default::g4", "g4", time.Now())
	if err := os.WriteFile(sessFile, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.pollOnlineSessions()
	if gotColab := ks.KeyIDsForNode("default::g4"); len(gotColab) != 1 {
		t.Fatalf("expected default::g4 binding preserved when sessions.json is unreadable, got %v", gotColab)
	}

	// 3. External Colab reclaim (clean empty sessions.json even with no cached overview) auto-cleans active Colab binding.
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeSSE := sseCount.Load()
	mgr.pollOnlineSessions()
	if gotColab := ks.KeyIDsForNode("default::g4"); len(gotColab) != 0 {
		t.Fatalf("expected default::g4 binding auto-cleaned after pollOnlineSessions sees empty sessions.json, got %v", gotColab)
	}
	if sseCount.Load() <= beforeSSE {
		t.Fatalf("expected SSE hook to fire after pollOnlineSessions pruned Colab key binding")
	}
	if gotSSH := ks.KeyIDsForNode("ssh::n1"); len(gotSSH) != 1 {
		t.Fatalf("expected ssh::n1 binding still preserved after Colab reclaim, got %v", gotSSH)
	}
}

func TestKeyPoolSnapshotCooldownSlotCountingAndDeduplication(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID: "ncd", Name: "SSH-CD", Host: "10.9.0.1", User: "root", Enabled: true, MaxConcurrent: 4,
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	defer mgr.Shutdown()

	ks := mgr.GetKeyStore()
	k1, err := ks.Add(CreateJasnaKeyInput{Name: "Cooldown-Dedup-Key", LicenseCode: "KEY-DEDUP-1234"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ks.SetNodeBinding(k1.ID, "ssh::ncd", "SSH-CD", now)

	// Record the SAME crashed task jasna_dup1 (Jasna started 2m ago before failing 1m ago) in KeyStore + Scheduler + ov.Tasks.
	started2mAgo := now.Add(-2 * time.Minute)
	stopped1mAgo := now.Add(-1 * time.Minute)
	mgr.scheduler.recordKeyNodeCooldownLease(k1.ID, "ssh::ncd", "jasna_dup1", started2mAgo, "crash 1")

	mgr.mu.Lock()
	mgr.overviewCache["ssh::ncd"] = overviewCacheEntry{
		fetchedAt: now,
		data: &DeviceOverview{
			Session:       "ssh::ncd",
			MaxConcurrent: 4,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, WorkerVersion: MinWorkerVersionForMultiKey, DiskFreeGB: 100},
			Tasks: []TaskStatus{
				{
					ID:             "jasna_dup1",
					KeyID:          k1.ID,
					Mode:           "run",
					Stage:          "failed",
					LastStage:      "denoising",
					JasnaStartedAt: started2mAgo.Format(time.RFC3339),
					FinishedAt:     stopped1mAgo.Format(time.RFC3339),
				},
			},
		},
	}
	mgr.mu.Unlock()

	snap1 := mgr.GetKeyPoolSnapshotAt(now)
	var st1 JasnaKeyStatus
	for _, k := range snap1.Keys {
		if k.ID == k1.ID {
			st1 = k
			break
		}
	}
	if st1.CooldownSlots != 1 || st1.ActiveProcesses != 1 || st1.FreeProcessSlots != 2 || st1.Status != "cooldown" {
		t.Fatalf("expected 3 sources for jasna_dup1 deduplicated to 1 CooldownSlot (1/3 used, status=cooldown), got %+v", st1)
	}

	// Add: (a) second crashed task (jasna_dup2, Jasna started 1m ago),
	// (b) failed task jasna_over15 (Jasna started 20m ago, stopped 30s ago -> already >=15m, NOT cooling!),
	// (c) 1 live running task, and (d) 1 cleanly succeeded task -> 2 cooldown + 1 running = 3/3 full!
	started1mAgo := now.Add(-1 * time.Minute)
	stopped30sAgo := now.Add(-30 * time.Second)
	mgr.mu.Lock()
	mgr.overviewCache["ssh::ncd"].data.Tasks = append(mgr.overviewCache["ssh::ncd"].data.Tasks,
		TaskStatus{
			ID:             "jasna_dup2",
			KeyID:          k1.ID,
			Mode:           "run",
			Stage:          "cancelled",
			LastStage:      "encoding",
			JasnaStartedAt: started1mAgo.Format(time.RFC3339),
			FinishedAt:     stopped30sAgo.Format(time.RFC3339),
		},
		TaskStatus{
			ID:             "jasna_over15",
			KeyID:          k1.ID,
			Mode:           "run",
			Stage:          "failed",
			LastStage:      "denoising",
			JasnaStartedAt: now.Add(-20 * time.Minute).Format(time.RFC3339),
			FinishedAt:     stopped30sAgo.Format(time.RFC3339),
		},
		TaskStatus{
			ID:             "jasna_live",
			KeyID:          k1.ID,
			Mode:           "run",
			Stage:          "denoising",
			TmuxAlive:      true,
			JasnaStartedAt: stopped30sAgo.Format(time.RFC3339),
		},
		TaskStatus{
			ID:             "jasna_ok",
			KeyID:          k1.ID,
			Mode:           "run",
			Stage:          "succeeded",
			JasnaStartedAt: now.Add(-3 * time.Minute).Format(time.RFC3339),
			FinishedAt:     stopped30sAgo.Format(time.RFC3339),
		},
	)
	mgr.mu.Unlock()

	snap2 := mgr.GetKeyPoolSnapshotAt(now)
	var st2 JasnaKeyStatus
	for _, k := range snap2.Keys {
		if k.ID == k1.ID {
			st2 = k
			break
		}
	}
	if st2.CooldownSlots != 2 || st2.ActiveProcesses != 3 || st2.FreeProcessSlots != 0 || st2.Status != "full" {
		t.Fatalf("expected 2 cooldown + 1 running = 3/3 full (ignoring >=15m failed & succeeded tasks), got %+v", st2)
	}
	wantEarliest := started2mAgo.Add(jasnaLicenseCooldown).UTC().Format(time.RFC3339)
	if st2.CooldownUntil != wantEarliest {
		t.Fatalf("expected key earliest CooldownUntil = %q, got %q", wantEarliest, st2.CooldownUntil)
	}
}

func TestRuntimeLicenseLimitProtectsUnregisteredKeyAcrossAllNodes(t *testing.T) {
	if !IsJasnaLicenseLimitError("Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes.") {
		t.Fatalf("expected official three devices error to match IsJasnaLicenseLimitError")
	}
	if formatted := ExtractFailureReasonFromLog("in use on 3 devices. wait 15 minutes"); !strings.Contains(formatted, "触发 3 设备 / 15 分钟并发限制") {
		t.Fatalf("unexpected ExtractFailureReasonFromLog output: %q", formatted)
	}

	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, id := range []string{"n1", "n2"} {
		if _, err := store.AddSSHNode(config.SSHNodeConfig{
			ID: id, Name: "SSH-" + strings.ToUpper(id), Host: "10.8.0." + id[1:], User: "root", Enabled: true, MaxConcurrent: 2,
		}); err != nil {
			t.Fatal(err)
		}
	}
	reg := nodes.NewRegistry(store, nil)
	nowSec := time.Now().Unix()
	for _, id := range []string{"n1", "n2"} {
		reg.UpdateProbeCache("ssh::"+id, nodes.ProbeSummary{Online: true, GPUNames: []string{"RTX 4090"}, GPUCount: 1, ProbedAtSec: nowSec})
	}

	mgr := NewManager(&spyRunner{}, store, nil, nil)
	mgr.SetRegistry(reg)
	defer mgr.Shutdown()

	ks := mgr.GetKeyStore()
	// jsn1 has MaxSlots=3 (0 external registered), bound to BOTH n1 and n2. jsn2 is healthy on n2 only.
	jsn1, err := ks.Add(CreateJasnaKeyInput{Name: "JSN1", LicenseCode: "KEY-LIMIT-1111"})
	if err != nil {
		t.Fatal(err)
	}
	jsn2, err := ks.Add(CreateJasnaKeyInput{Name: "JSN2", LicenseCode: "KEY-HEALTHY-2222"})
	if err != nil {
		t.Fatal(err)
	}
	ks.SetNodeBinding(jsn1.ID, "ssh::n1", "SSH-N1", time.Now())
	ks.RecordActivation(jsn1.ID, "ssh::n2", "SSH-N2", time.Now())

	now := time.Now().UTC()
	started2mAgo := now.Add(-2 * time.Minute).Format(time.RFC3339)

	mgr.mu.Lock()
	mgr.overviewCache["ssh::n1"] = overviewCacheEntry{
		fetchedAt: now,
		data: &DeviceOverview{
			Session:       "ssh::n1",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{jsn1.ID}, WorkerVersion: MinWorkerVersionForMultiKey, DiskFreeGB: 100},
		},
	}
	mgr.overviewCache["ssh::n2"] = overviewCacheEntry{
		fetchedAt: now,
		data: &DeviceOverview{
			Session:       "ssh::n2",
			MaxConcurrent: 1,
			GPUs:          []GPUStatus{{Index: 0, Name: "RTX 4090", MemTotalMB: 24576}},
			Env:           EnvStatus{JasnaInstalled: true, Activated: true, ActivatedKeyIDs: []string{jsn1.ID}, WorkerVersion: MinWorkerVersionForMultiKey, DiskFreeGB: 100},
		},
	}
	mgr.mu.Unlock()

	mgr.poolStore.AddBatch([]ManagedTask{
		{
			ID:               "mt_hit_limit",
			Title:            "hit-limit.mp4",
			InputSource:      "url",
			InputItem:        &TaskInputItem{Source: "url", URL: "https://cdn.example.com/hit.mp4"},
			Spec:             TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:         DispatchPolicy{Mode: DispatchModePinned, TargetNode: "ssh::n1", MaxRetries: 3},
			State:            StateRunning,
			QueueOrder:       1,
			AssignedNode:     "ssh::n1",
			AssignedNodeName: "SSH-N1",
			AssignedKeyID:    jsn1.ID,
			RemoteTaskID:     "jasna_hit1",
			Stage:            "processing",
			StartedAt:        started2mAgo,
			JasnaStartedAt:   started2mAgo,
			CreatedAt:        started2mAgo,
			UpdatedAt:        started2mAgo,
		},
		{
			ID:          "mt_should_not_use_jsn1",
			Title:       "wait-on-jsn1.mp4",
			InputSource: "url",
			InputItem:   &TaskInputItem{Source: "url", URL: "https://cdn.example.com/wait_jsn1.mp4"},
			Spec:        TaskSpec{Mode: "run", Model: "ltx-undistilled", UploadMode: "none"},
			Dispatch:    DispatchPolicy{Mode: DispatchModeAuto, AllowAutoReassign: true, MaxRetries: 3},
			State:       StatePending,
			QueueOrder:  2,
			CreatedAt:   started2mAgo,
			UpdatedAt:   started2mAgo,
		},
	})

	// Simulate Worker reporting Worker-side retrying after hitting unregistered 3-device limit on ssh::n1.
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Tasks: []TaskStatus{{
			ID:             "jasna_hit1",
			PoolTaskID:     "mt_hit_limit",
			KeyID:          jsn1.ID,
			Mode:           "run",
			Stage:          "retrying",
			Error:          "触发 Jasna 3 设备 / 15 分钟授权限制（可能在其他未登记设备使用）: Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes.",
			ProgressText:   "触发 3 设备 / 15 分钟授权限制，保留当前设备并等待 15m 后原地自动重试（第 1 次）",
			TmuxAlive:      true,
			StartedAt:      started2mAgo,
			JasnaStartedAt: started2mAgo,
			UpdatedAt:      now.Format(time.RFC3339),
		}},
	})

	// 1. KeyPoolSnapshot must immediately show JSN1 blocked (LimitBlockedUntil != "", FreeProcessSlots == 0)
	snap1 := mgr.GetKeyPoolSnapshot()
	var st1 JasnaKeyStatus
	for _, k := range snap1.Keys {
		if k.ID == jsn1.ID {
			st1 = k
			break
		}
	}
	if st1.LimitBlockedUntil == "" || st1.FreeProcessSlots != 0 {
		t.Fatalf("expected JSN1 LimitBlockedUntil set and FreeProcessSlots=0, got %+v", st1)
	}

	// 2. Idle ssh::n2 (sharing JSN1) MUST also be blocked even though ssh::n2 has no failing tasks of its own!
	candsBlocked := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range candsBlocked {
		if c.NodeKey == "ssh::n2" {
			if c.EligibleForRun || c.LicenseCooldownUntil == "" || c.FreeSlots != 0 {
				t.Fatalf("expected idle ssh::n2 sharing JSN1 to be blocked for 15m, got eligible=%v cd=%q free=%d reasons=%v",
					c.EligibleForRun, c.LicenseCooldownUntil, c.FreeSlots, c.IneligibleReasons)
			}
		}
	}

	// 3. Dispatch cycle must NOT launch mt_should_not_use_jsn1 onto ssh::n2 while JSN1 is blocked.
	mgr.scheduler.runDispatchCycle()
	mgr.scheduler.wg.Wait()
	waitTask, _ := mgr.GetManagedTask("mt_should_not_use_jsn1")
	if waitTask.State != StatePending {
		t.Fatalf("expected mt_should_not_use_jsn1 to stay Pending while JSN1 is limit-blocked, got state=%s", waitTask.State)
	}

	// 4. Subsequent poll with newer UpdatedAt (while Worker sleeps) must NOT push LimitBlockedUntil forward.
	firstBlockedUntil := st1.LimitBlockedUntil
	mgr.scheduler.SyncNodeOverview("ssh::n1", &DeviceOverview{
		Session: "ssh::n1",
		Tasks: []TaskStatus{{
			ID:             "jasna_hit1",
			PoolTaskID:     "mt_hit_limit",
			KeyID:          jsn1.ID,
			Mode:           "run",
			Stage:          "retrying",
			Error:          "触发 Jasna 3 设备 / 15 分钟授权限制（可能在其他未登记设备使用）: Error: Your license is in use on three devices. Close Jasna on another device, or wait 15 minutes.",
			ProgressText:   "触发 3 设备 / 15 分钟授权限制，保留当前设备并等待 14m55s 后原地自动重试（第 1 次）",
			TmuxAlive:      true,
			StartedAt:      started2mAgo,
			JasnaStartedAt: started2mAgo,
			UpdatedAt:      now.Add(5 * time.Second).Format(time.RFC3339),
		}},
	})
	snapRepeat := mgr.GetKeyPoolSnapshot()
	for _, k := range snapRepeat.Keys {
		if k.ID == jsn1.ID && k.LimitBlockedUntil != firstBlockedUntil {
			t.Fatalf("expected repeated poll during Worker sleep NOT to push LimitBlockedUntil forward (%q -> %q)", firstBlockedUntil, k.LimitBlockedUntil)
		}
	}

	// 5. Adding healthy Key JSN2 onto ssh::n2 must still allow dispatching onto ssh::n2 via JSN2!
	ks.RecordActivation(jsn2.ID, "ssh::n2", "SSH-N2", time.Now())
	candsWithHealthyKey := mgr.EvaluateNodeReadiness(context.Background())
	for _, c := range candsWithHealthyKey {
		if c.NodeKey == "ssh::n2" {
			if !c.EligibleForRun || c.FreeSlots == 0 {
				t.Fatalf("expected ssh::n2 to recover eligibility via healthy JSN2, got %+v", c)
			}
		}
	}
	chosenKid, _, okPick, pickErr := mgr.scheduler.pickBestKeyForNode(NodeScheduleCandidate{
		NodeKey:         "ssh::n2",
		Activated:       true,
		ActivatedKeyIDs: []string{jsn1.ID, jsn2.ID},
	}, ManagedTask{Spec: TaskSpec{Mode: "run"}}, mgr.scheduler.buildCurrentGlobalKeyUsage(time.Now().UTC()), time.Now().UTC())
	if !okPick || chosenKid != jsn2.ID {
		t.Fatalf("expected pickBestKeyForNode to skip limit-blocked JSN1 and pick JSN2, got kid=%q ok=%v err=%q", chosenKid, okPick, pickErr)
	}

	// 6. Clear limit block (simulating 15m expiry) -> JSN1 becomes available again!
	mgr.scheduler.clearKeyLimitBlock(jsn1.ID)
	snapCleared := mgr.GetKeyPoolSnapshot()
	for _, k := range snapCleared.Keys {
		if k.ID == jsn1.ID && (k.LimitBlockedUntil != "" || k.FreeProcessSlots == 0) {
			t.Fatalf("expected JSN1 restored after 15m protection expiry, got %+v", k)
		}
	}
}
