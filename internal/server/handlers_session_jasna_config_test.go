package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/nodes"
)

func TestSessionJasnaConfigEndpoints(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "rclone"
		c.Jasna.UploadSuffix = ".bin"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\ntoken = {\"access_token\":\"SHARED\"}\n"
		c.LocalNode.Enabled = true
		c.LocalNode.Name = "本机工作站"
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = store.AddSSHNode(config.SSHNodeConfig{
		ID:            "gpu_a",
		Name:          "A100 Node",
		Host:          "10.0.0.10",
		Port:          2222,
		User:          "ubuntu",
		AuthType:      config.SSHAuthPassword,
		Password:      "secret-ssh-pass",
		PrivateKeyPEM: "-----BEGIN OPENSSH PRIVATE KEY-----\nSECRET\n-----END OPENSSH PRIVATE KEY-----",
		Enabled:       true,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = store.AddAccount(config.AccountProfile{
		ID:              "acc_work",
		Name:            "Work Colab",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: "/tmp/creds.json",
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &mockRunner{}
	colabSvc := colab.NewService(runner, store)
	nodeReg := nodes.NewRegistry(store, colabSvc)
	jasnaMgr := jasna.NewManager(runner, store, nil, nil)
	jasnaMgr.SetRegistry(nodeReg)
	defer jasnaMgr.Shutdown()

	srv := New(Options{
		Store:    store,
		ColabSvc: colabSvc,
		NodeReg:  nodeReg,
		Jasna:    jasnaMgr,
		EventLog: eventlog.NewStore("", 100),
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := ts.Client()

	// 1. SSH node GET/PUT: full Jasna, path, GPU, upload, suffix, rclone updates; preserves SSH secrets & rejects drive_mount.
	{
		resp, err := client.Get(ts.URL + "/api/sessions/ssh::gpu_a/jasna/config")
		if err != nil {
			t.Fatal(err)
		}
		var got sessionJasnaConfigResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET ssh config status = %d", resp.StatusCode)
		}
		if got.SupportsDriveMount || !got.SupportsGPUIndex || !got.SupportsWorkDir {
			t.Fatalf("unexpected SSH capabilities: %+v", got)
		}
		if got.NodeRcloneConfigSet || got.GlobalRcloneConfigSet || got.RcloneConfigSet {
			t.Fatalf("expected zero rclone inheritance before live probe: %+v", got)
		}

		// Reject drive_mount on SSH node
		badReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/ssh::gpu_a/jasna/config", strings.NewReader(`{"upload_mode":"drive_mount"}`))
		badResp, err := client.Do(badReq)
		if err != nil {
			t.Fatal(err)
		}
		badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 when setting drive_mount on SSH node, got %d", badResp.StatusCode)
		}

		// Reject invalid relative path and root "/"
		badPathReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/ssh::gpu_a/jasna/config", strings.NewReader(`{"jasna_root":"relative/path"}`))
		badPathResp, err := client.Do(badPathReq)
		if err != nil {
			t.Fatal(err)
		}
		badPathResp.Body.Close()
		if badPathResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on relative jasna_root, got %d", badPathResp.StatusCode)
		}

		badRootReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/ssh::gpu_a/jasna/config", strings.NewReader(`{"output_dir":"/"}`))
		badRootResp, err := client.Do(badRootReq)
		if err != nil {
			t.Fatal(err)
		}
		badRootResp.Body.Close()
		if badRootResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on root '/' output_dir, got %d", badRootResp.StatusCode)
		}

		// Valid full update (rclone_config omitted since s.jasna is nil here; verify no persisted/global leakage)
		putBody := `{
			"work_dir": "/srv/work",
			"jasna_root": "/opt/jasna",
			"download_dir": "/data/in",
			"output_dir": "/data/out",
			"release_version": "v2.4.0",
			"max_concurrent": 2,
			"gpu_index": "1",
			"upload_mode": "local_dir",
			"local_copy_dir": "/data/archive",
			"upload_suffix": "",
			"drive_dest": "gd_a100:Jasna/out",
			"drive_mount_dir": "/content/drive/MyDrive/Ignored",
			"drive_chunk_size": "128M",
			"drive_transfers": 8
		}`
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/ssh::gpu_a/jasna/config", strings.NewReader(putBody))
		putResp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var updated sessionJasnaConfigResponse
		if err := json.NewDecoder(putResp.Body).Decode(&updated); err != nil {
			t.Fatal(err)
		}
		putResp.Body.Close()
		if putResp.StatusCode != http.StatusOK {
			t.Fatalf("PUT ssh config status = %d", putResp.StatusCode)
		}
		if updated.NodeRcloneConfigSet || updated.GlobalRcloneConfigSet || updated.Config.DriveMountDir != "" || updated.Effective.DriveMountDir != "" {
			t.Fatalf("unexpected updated SSH response: %+v", updated)
		}
		if !updated.Config.UploadSuffixOverridden || updated.Effective.UploadSuffix != "" {
			t.Fatalf("expected explicit empty upload_suffix override, got %+v", updated)
		}

		// Verify stored SSH node preserves credentials & applies Jasna settings without storing rclone_config
		storedSSH, ok := store.GetSSHNode("gpu_a")
		if !ok {
			t.Fatal("ssh node missing")
		}
		if storedSSH.Password != "secret-ssh-pass" || !strings.Contains(storedSSH.PrivateKeyPEM, "SECRET") || storedSSH.Host != "10.0.0.10" || storedSSH.Port != 2222 {
			t.Fatalf("SSH credentials mutated: %+v", storedSSH)
		}
		effSSH := store.ResolveSSHNodeJasnaConfig("gpu_a")
		if effSSH.JasnaRoot != "/opt/jasna" || effSSH.DownloadDir != "/data/in" || effSSH.OutputDir != "/data/out" ||
			effSSH.ReleaseVersion != "v2.4.0" || effSSH.MaxConcurrent != 2 || effSSH.GPUIndex != "1" ||
			effSSH.UploadMode != "local_dir" || effSSH.LocalCopyDir != "/data/archive" || effSSH.UploadSuffix != "" ||
			effSSH.DriveDest != "gd_a100:Jasna/out" || effSSH.DriveChunkSize != "128M" || effSSH.DriveTransfers != 8 ||
			effSSH.RcloneConfig != "" || effSSH.DriveMountDir != "" {
			t.Fatalf("unexpected ResolveSSHNodeJasnaConfig: %+v", effSSH)
		}
		wd, jr, dl, od := nodeReg.ResolveNodePathsFull("ssh::gpu_a")
		if wd != "/srv/work" || jr != "/opt/jasna" || dl != "/data/in" || od != "/data/out" {
			t.Fatalf("unexpected ResolveNodePathsFull: wd=%q jr=%q dl=%q od=%q", wd, jr, dl, od)
		}

		// Verify global cfg.Jasna remained untouched and holds no persisted rclone_config
		globalCfg := store.GetPersisted().Jasna
		if globalCfg.UploadSuffix != ".bin" || globalCfg.RcloneConfig != "" || globalCfg.JasnaRoot == "/opt/jasna" {
			t.Fatalf("global Jasna config unexpected: %+v", globalCfg)
		}
	}

	// 2. Local node GET/PUT + drive_mount rejection + preserve Enabled/Name
	{
		badReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/local::host/jasna/config", strings.NewReader(`{"upload_mode":"drive_mount"}`))
		badResp, err := client.Do(badReq)
		if err != nil {
			t.Fatal(err)
		}
		badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for drive_mount on local node, got %d", badResp.StatusCode)
		}

		putBody := `{
			"work_dir": "~/local-work",
			"jasna_root": "~/local-jasna",
			"download_dir": "~/local-in",
			"output_dir": "~/local-out",
			"gpu_index": "0",
			"max_concurrent": 3,
			"upload_mode": "rclone",
			"drive_dest": "gd_local:Jasna"
		}`
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/local::host/jasna/config", strings.NewReader(putBody))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var updated sessionJasnaConfigResponse
		if err := json.NewDecoder(resp.Body).Decode(&updated); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT local config status = %d", resp.StatusCode)
		}
		if updated.SupportsDriveMount || !updated.SupportsGPUIndex || !updated.SupportsWorkDir {
			t.Fatalf("unexpected local capabilities: %+v", updated)
		}
		ln := store.GetLocalNode()
		if !ln.Enabled || ln.Name != "本机工作站" || ln.WorkDir != "~/local-work" || ln.GPUIndex != "0" || ln.MaxConcurrent != 3 {
			t.Fatalf("unexpected stored local node: %+v", ln)
		}
	}

	// 3. Colab session-scoped node GET/PUT (allows drive_mount + Jasna/path overrides isolated per Colab device)
	{
		// Pushing rclone_config when upload_mode is not "rclone" must fail 400.
		badModeRcloneReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/acc_work::T4-1/jasna/config", strings.NewReader(`{"upload_mode":"local_dir","rclone_config":"[gdrive]\ntype = drive\ntoken = {\"access_token\":\"LOCAL_SECRET\"}"}`))
		badModeRcloneResp, err := client.Do(badModeRcloneReq)
		if err != nil {
			t.Fatal(err)
		}
		_ = badModeRcloneResp.Body.Close()
		if badModeRcloneResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 when pushing rclone_config with upload_mode=local_dir, got %d", badModeRcloneResp.StatusCode)
		}

		// Pushing rclone_config while node is offline must return 400 instead of persisting it in config.json.
		offlineRcloneReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/acc_work::T4-1/jasna/config", strings.NewReader(`{"upload_mode":"rclone","rclone_config":"[gdrive]\ntype = drive\ntoken = {\"access_token\":\"OFFLINE_SECRET\"}"}`))
		offlineRcloneResp, err := client.Do(offlineRcloneReq)
		if err != nil {
			t.Fatal(err)
		}
		_ = offlineRcloneResp.Body.Close()
		if offlineRcloneResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 when pushing one-shot rclone_config to offline node, got %d", offlineRcloneResp.StatusCode)
		}

		putBody := `{
			"jasna_root": "/content/custom-jasna",
			"download_dir": "/content/custom-in",
			"output_dir": "/content/custom-out",
			"release_version": "v2.5.1",
			"max_concurrent": 2,
			"upload_mode": "drive_mount",
			"drive_mount_dir": "/content/drive/MyDrive/CustomOut",
			"drive_dest": "gdrive:Custom",
			"upload_suffix": ".dat"
		}`
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/acc_work::T4-1/jasna/config", strings.NewReader(putBody))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var updated sessionJasnaConfigResponse
		if err := json.NewDecoder(resp.Body).Decode(&updated); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT colab config status = %d", resp.StatusCode)
		}
		if !updated.SupportsDriveMount || updated.SupportsGPUIndex || updated.SupportsWorkDir || updated.AccountID != "acc_work" {
			t.Fatalf("unexpected colab capabilities/account: %+v", updated)
		}
		if updated.GlobalRcloneConfigSet || updated.NodeRcloneConfigSet {
			t.Fatalf("expected zero stored/global rclone flags without live node overview, got %+v", updated)
		}
		effSession1 := store.ResolveColabSessionJasnaConfig("acc_work", "acc_work::T4-1")
		if effSession1.JasnaRoot != "/content/custom-jasna" || effSession1.DownloadDir != "/content/custom-in" ||
			effSession1.OutputDir != "/content/custom-out" || effSession1.ReleaseVersion != "v2.5.1" ||
			effSession1.MaxConcurrent != 2 || effSession1.UploadMode != "drive_mount" ||
			effSession1.DriveMountDir != "/content/drive/MyDrive/CustomOut" || effSession1.UploadSuffix != ".dat" ||
			effSession1.RcloneConfig != "" {
			t.Fatalf("unexpected ResolveColabSessionJasnaConfig: %+v", effSession1)
		}
		effAcc := store.ResolveAccountJasnaConfig("acc_work")
		if effAcc.RcloneConfig != "" || effAcc.OutputDir == "/content/custom-out" {
			t.Fatalf("expected ResolveAccountJasnaConfig NOT to inherit session override, got %+v", effAcc)
		}
		wd, jr, dl, od := nodeReg.ResolveNodePathsFull("acc_work::T4-1")
		if wd != "/content" || jr != "/content/custom-jasna" || dl != "/content/custom-in" || od != "/content/custom-out" {
			t.Fatalf("unexpected Colab ResolveNodePathsFull: wd=%q jr=%q dl=%q od=%q", wd, jr, dl, od)
		}

		// A new Colab session under the same account must NOT inherit T4-1's rclone_config or custom paths.
		resp2, err := client.Get(ts.URL + "/api/sessions/acc_work::T4-2/jasna/config")
		if err != nil {
			t.Fatal(err)
		}
		var got2 sessionJasnaConfigResponse
		if err := json.NewDecoder(resp2.Body).Decode(&got2); err != nil {
			t.Fatal(err)
		}
		resp2.Body.Close()
		effSession2 := store.ResolveColabSessionJasnaConfig("acc_work", "acc_work::T4-2")
		if got2.NodeRcloneConfigSet || got2.GlobalRcloneConfigSet || got2.Effective.OutputDir == "/content/custom-out" || effSession2.RcloneConfig != "" {
			t.Fatalf("expected new Colab session acc_work::T4-2 not to inherit T4-1 or global rclone config, got resp=%+v eff=%+v", got2, effSession2)
		}
	}

	// 4. Relative subdirs resolve under node work_dir, while traversal subdirs return 400.
	{
		badSubReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/ssh::gpu_a/jasna/config", strings.NewReader(`{"download_dir":"../escape"}`))
		badSubResp, err := client.Do(badSubReq)
		if err != nil {
			t.Fatal(err)
		}
		_ = badSubResp.Body.Close()
		if badSubResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for ../escape download_dir, got %d", badSubResp.StatusCode)
		}

		subReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/sessions/ssh::gpu_a/jasna/config", strings.NewReader(`{
			"work_dir": "/mnt/jasna-work",
			"download_dir": "my-in",
			"output_dir": "my-out",
			"local_copy_dir": "my-archive"
		}`))
		subResp, err := client.Do(subReq)
		if err != nil {
			t.Fatal(err)
		}
		var gotSub sessionJasnaConfigResponse
		if err := json.NewDecoder(subResp.Body).Decode(&gotSub); err != nil {
			t.Fatal(err)
		}
		_ = subResp.Body.Close()
		if subResp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for relative subdirs, got %d", subResp.StatusCode)
		}
		if gotSub.Effective.WorkDir != "/mnt/jasna-work" ||
			gotSub.Effective.DownloadDir != "/mnt/jasna-work/my-in" ||
			gotSub.Effective.OutputDir != "/mnt/jasna-work/my-out" ||
			gotSub.Effective.LocalCopyDir != "/mnt/jasna-work/my-archive" {
			t.Fatalf("unexpected resolved relative subdirs: %+v", gotSub.Effective)
		}
	}
}
