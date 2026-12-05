package jasna

import (
	"path/filepath"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

func TestParseStorageTargetProbeOutput(t *testing.T) {
	stdout := stringsJoinLines(
		"noise line",
		"__STORAGE_TARGET__\tdrive_mount\t/content/drive/MyDrive/Jasna/output\tB1\tdrive 16106127360 1073741824 15032385536 7% /content/drive",
		"__STORAGE_TARGET__\tdrive_mount\t/content/drive/MyDrive/bad\tB1\toverlay 107374182400 10737418240 96636764160 10% /content",
		"__STORAGE_TARGET__\tlocal_dir\t/mnt/my drive/output\tK1\t/dev/sdb1 1048576 262144 786432 25% /mnt/my drive",
	)
	got := parseStorageTargetProbeOutput(stdout)
	if len(got) != 2 {
		t.Fatalf("expected 2 valid storage targets (rejecting /content overlay for drive_mount), got %d: %+v", len(got), got)
	}

	gd, ok := got["drive_mount|/content/drive/MyDrive/Jasna/output"]
	if !ok {
		t.Fatalf("expected drive_mount entry to be parsed: %+v", got)
	}
	if gd.TotalBytes != 16106127360 || gd.UsedBytes != 1073741824 || gd.FreeBytes != 15032385536 || gd.MountPoint != "/content/drive" || gd.Label != "GD 直连" || !gd.HasQuota {
		t.Fatalf("unexpected drive_mount entry: %+v", gd)
	}

	loc, ok := got["local_dir|/mnt/my drive/output"]
	if !ok {
		t.Fatalf("expected local_dir entry with spaces to be parsed: %+v", got)
	}
	if loc.TotalBytes != 1048576*1024 || loc.UsedBytes != 262144*1024 || loc.FreeBytes != 786432*1024 || loc.MountPoint != "/mnt/my drive" || loc.Label != "本地归档" {
		t.Fatalf("unexpected local_dir entry: %+v", loc)
	}
}

func TestCachedStorageTargetsColabOrderingAndDiskFallback(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "local_dir"
		c.Jasna.DriveMountDir = "/content/drive/MyDrive/Jasna/output"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
		c.Jasna.DriveDest = "gdrive:Jasna/output"
		c.Jasna.LocalCopyDir = "/mnt/samsung2tb/output"
		c.SSHNodes = []config.SSHNodeConfig{
			{
				ID:        "s1",
				Name:      "Server 1",
				Host:      "10.0.0.1",
				User:      "root",
				OutputDir: "/mnt/samsung2tb/output",
				JasnaOverride: &config.AccountJasnaOverride{
					UploadMode:   "local_dir",
					LocalCopyDir: "/mnt/samsung2tb/output",
					RcloneConfig: "[gdrive]\ntype = drive\n",
				},
			},
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	canonG4 := rcloneQuotaCacheSessionKey("g4")
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				IsColab:          true,
				RcloneInstalled:  true,
				RcloneConfigured: true,
				DriveMounted:     true,
				Disks: []DiskMountInfo{
					{MountPoint: "/", TotalGB: 100, UsedGB: 20, FreeGB: 80},
					{MountPoint: "/mnt/samsung2tb", TotalGB: 2000, UsedGB: 500, FreeGB: 1500},
				},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.rcloneQuotaCache[canonG4+"|gdrive:"] = rcloneQuotaCacheEntry{
		data: &RcloneQuota{
			Remote:     "gdrive:",
			TotalBytes: 3000,
			UsedBytes:  1000,
			FreeBytes:  2000,
			HasQuota:   true,
		},
		fetchedAt: time.Now(),
	}
	mgr.pathQuotaCache[canonG4+"|drive_mount|/content/drive/MyDrive/Jasna/output"] = pathQuotaCacheEntry{
		data: &StorageTargetCapacity{
			Kind:       "drive_mount",
			Label:      "GD 直连",
			Target:     "/content/drive/MyDrive/Jasna/output",
			MountPoint: "/content/drive",
			TotalBytes: 5000,
			UsedBytes:  1000,
			FreeBytes:  4000,
			HasQuota:   true,
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	targets := mgr.CachedStorageTargets("g4")
	if len(targets) != 3 {
		t.Fatalf("expected all 3 targets on Colab, got %d: %+v", len(targets), targets)
	}
	// Active target (local_dir) must appear first, resolved immediately via longest-prefix disk match.
	if targets[0].Kind != "local_dir" || !targets[0].IsActive || targets[0].MountPoint != "/mnt/samsung2tb" {
		t.Fatalf("expected active local_dir target matched to /mnt/samsung2tb first, got %+v", targets[0])
	}
	if targets[1].Kind != "drive_mount" || targets[2].Kind != "rclone" {
		t.Fatalf("expected drive_mount then rclone after active target, got %+v", targets)
	}

	// SSH node must never include drive_mount even if DriveMountDir exists globally.
	sshKey := "ssh::s1"
	canonSSH := rcloneQuotaCacheSessionKey(sshKey)
	mgr.mu.Lock()
	mgr.overviewCache[sshKey] = overviewCacheEntry{
		data: &DeviceOverview{
			Session:          sshKey,
			Env:              EnvStatus{IsColab: false, RcloneInstalled: true, RcloneConfigured: true, DriveMounted: true},
		},
		fetchedAt: time.Now(),
	}
	mgr.rcloneQuotaCache[canonSSH+"|gdrive:"] = rcloneQuotaCacheEntry{
		data:      &RcloneQuota{Remote: "gdrive:", TotalBytes: 4000, UsedBytes: 500, FreeBytes: 3500, HasQuota: true},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	sshTargets := mgr.CachedStorageTargets(sshKey, []DiskMountInfo{
		{MountPoint: "/", TotalGB: 50, UsedGB: 10, FreeGB: 40},
		{MountPoint: filepath.ToSlash("/mnt/samsung2tb"), TotalGB: 2000, UsedGB: 700, FreeGB: 1300},
	})
	if len(sshTargets) != 2 {
		t.Fatalf("expected 2 targets on SSH (local_dir + rclone, never drive_mount), got %d: %+v", len(sshTargets), sshTargets)
	}
	for _, st := range sshTargets {
		if st.Kind == "drive_mount" {
			t.Fatalf("SSH node must never emit drive_mount: %+v", sshTargets)
		}
	}
}

func TestCachedStorageTargetsIgnoresStaleLocalCopyDirWhenNotLocalDirMode(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "rclone"
		c.Jasna.LocalCopyDir = "~/jasna-archive"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
		c.Jasna.DriveDest = "gdrive:Jasna/output"
		c.SSHNodes = []config.SSHNodeConfig{
			{
				ID:   "s2",
				Name: "Server 2",
				Host: "10.0.0.2",
				User: "root",
				JasnaOverride: &config.AccountJasnaOverride{
					UploadMode:   "none",
					LocalCopyDir: "~/jasna-archive",
				},
			},
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	canonG4 := rcloneQuotaCacheSessionKey("g4")
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				IsColab:          true,
				RcloneInstalled:  true,
				RcloneConfigured: true,
				Disks:            []DiskMountInfo{{MountPoint: "/", TotalGB: 100, UsedGB: 20, FreeGB: 80}},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.rcloneQuotaCache[canonG4+"|gdrive:"] = rcloneQuotaCacheEntry{
		data:      &RcloneQuota{Remote: "gdrive:", TotalBytes: 3000, UsedBytes: 1000, FreeBytes: 2000, HasQuota: true},
		fetchedAt: time.Now(),
	}
	mgr.pathQuotaCache[canonG4+"|local_dir|~/jasna-archive"] = pathQuotaCacheEntry{
		data: &StorageTargetCapacity{
			Kind:       "local_dir",
			Label:      "本地归档",
			Target:     "~/jasna-archive",
			MountPoint: "/",
			TotalBytes: 100,
			UsedBytes:  20,
			FreeBytes:  80,
			HasQuota:   true,
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	targets := mgr.CachedStorageTargets("g4")
	if len(targets) != 1 || targets[0].Kind != "rclone" {
		t.Fatalf("expected only rclone target when upload_mode=rclone (even with stale local_copy_dir), got %+v", targets)
	}

	sshTargets := mgr.CachedStorageTargets("ssh::s2", []DiskMountInfo{{MountPoint: "/", TotalGB: 100, UsedGB: 20, FreeGB: 80}})
	if len(sshTargets) != 0 {
		t.Fatalf("expected 0 upload targets when upload_mode=none on SSH node, got %+v", sshTargets)
	}
}

func TestStorageTargetsSuppressRcloneWhileDeployingWithoutRemoteConf(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.UploadMode = "rclone"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
		c.Jasna.DriveDest = "gdrive:Jasna/output"
	})
	if err != nil {
		t.Fatal(err)
	}

	canonG4 := rcloneQuotaCacheSessionKey("g4")
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Deploy:  &DeployStatus{Stage: "deploying"},
			Env: EnvStatus{
				IsColab:          true,
				RcloneInstalled:  true,
				RcloneConfigured: false,
				InstallLocked:    true,
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.rcloneQuotaCache[canonG4+"|gdrive:"] = rcloneQuotaCacheEntry{
		data:      &RcloneQuota{Remote: "gdrive:", TotalBytes: 3000, UsedBytes: 1000, FreeBytes: 2000, HasQuota: true},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	if mgr.IsRcloneConfiguredForSession("g4") {
		t.Fatal("expected IsRcloneConfiguredForSession to return false while deploying without remote rclone.conf")
	}
	if targets := mgr.CachedStorageTargets("g4"); len(targets) != 0 {
		t.Fatalf("expected zero rclone storage targets while deploying without remote rclone.conf, got %+v", targets)
	}
	if ov := mgr.cachedOverviewClone("g4"); ov != nil && ov.Env.RcloneQuota != nil {
		t.Fatalf("expected overview RcloneQuota suppressed while deploying without remote rclone.conf, got %+v", ov.Env.RcloneQuota)
	}
}

func stringsJoinLines(lines ...string) string {
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}
