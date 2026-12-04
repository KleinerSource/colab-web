package main

import (
	"errors"
	"testing"
)

func TestCollectDiskMountsMultiDiskDedupeAndSorting(t *testing.T) {
	rawMounts := `
sysfs /sys sysfs rw,nosuid,nodev,noexec,relatime 0 0
proc /proc proc rw,nosuid,nodev,noexec,relatime 0 0
tmpfs /run tmpfs rw,nosuid,nodev,noexec,relatime 0 0
/dev/nvme0n1p2 / ext4 rw,relatime 0 0
/dev/nvme0n1p1 /boot/efi vfat rw,relatime 0 0
/dev/loop0 /snap/core22/1380 squashfs ro,nodev,relatime 0 0
/dev/nvme1n1 /mnt/nvme1 ext4 rw,relatime 0 0
/dev/nvme2n1 /mnt/nvme2 xfs rw,relatime 0 0
/dev/nvme2n1 /mnt/nvme2/bind-copy xfs rw,relatime 0 0
/dev/nvme3n1 /mnt/btrfs-sub1 btrfs rw,subvol=/@data 0 0
/dev/nvme3n1 /mnt/btrfs-sub2 btrfs rw,subvol=/@cache 0 0
overlay /var/lib/docker/overlay2/abc/merged overlay rw,relatime 0 0
192.168.1.10:/exports/models /mnt/nas nfs4 rw,relatime 0 0
/dev/sda1 /mnt/tiny ext4 rw,relatime 0 0
/dev/nvme0n1p2 /var/lib/kubelet/pods/1/volumes ext4 rw,relatime 0 0
`

	entries := parseProcMounts(rawMounts)

	const GiB = uint64(1024 * 1024 * 1024)
	sizes := map[string][3]uint64{
		"/":                  {200 * GiB, 80 * GiB, 110 * GiB},
		"/boot/efi":          {1 * GiB, 100 * 1024 * 1024, 900 * 1024 * 1024},
		"/mnt/nvme1":         {1000 * GiB, 250 * GiB, 750 * GiB},
		"/mnt/nvme2":         {2000 * GiB, 500 * GiB, 1500 * GiB},
		"/mnt/nvme2/bind-copy": {2000 * GiB, 500 * GiB, 1500 * GiB},
		"/mnt/btrfs-sub1":    {500 * GiB, 100 * GiB, 400 * GiB},
		"/mnt/btrfs-sub2":    {500 * GiB, 100 * GiB, 400 * GiB},
		"/mnt/nas":           {4000 * GiB, 1200 * GiB, 2800 * GiB},
		"/mnt/tiny":          {50 * 1024 * 1024, 10 * 1024 * 1024, 40 * 1024 * 1024},
	}
	devs := map[string]uint64{
		"/":                    10,
		"/mnt/nvme2/pw/jasna-work": 30,
		"/mnt/nvme1":           20,
		"/mnt/nvme2":           30,
		"/mnt/nvme2/bind-copy": 30,
		"/mnt/btrfs-sub1":      40,
		"/mnt/btrfs-sub2":      40,
		"/mnt/nas":             50,
		"/mnt/tiny":            60,
	}

	statDev := func(p string) (uint64, bool) {
		v, ok := devs[p]
		return v, ok
	}
	canonDev := func(d string) string { return d }
	statfs := func(p string) (uint64, uint64, uint64, error) {
		s, ok := sizes[p]
		if !ok {
			return 0, 0, 0, errors.New("not mounted")
		}
		return s[0], s[1], s[2], nil
	}

	disks := collectDiskMounts(entries, "/mnt/nvme2/pw/jasna-work", statDev, canonDev, statfs)
	if len(disks) != 5 {
		t.Fatalf("expected 5 deduplicated storage disks, got %d: %+v", len(disks), disks)
	}

	// Primary disk (/mnt/nvme2) should come first, followed by "/" then alphabetical mount points.
	wantOrder := []string{"/mnt/nvme2", "/", "/mnt/btrfs-sub1", "/mnt/nas", "/mnt/nvme1"}
	for i, wantMP := range wantOrder {
		if disks[i].MountPoint != wantMP {
			t.Fatalf("disk[%d].MountPoint = %q, want %q (all=%+v)", i, disks[i].MountPoint, wantMP, disks)
		}
	}
	if !disks[0].IsPrimary || disks[0].TotalGB != 2000 || disks[0].FreeGB != 1500 {
		t.Fatalf("expected /mnt/nvme2 to be primary 2000GB disk, got %+v", disks[0])
	}
	if disks[1].IsPrimary {
		t.Fatalf("expected only one primary disk, got %+v", disks[1])
	}
}

func TestCollectDiskMountsFallbackAndEscapedSpaces(t *testing.T) {
	rawMounts := `/dev/sda1 /mnt/My\040Drive ext4 rw 0 0`
	entries := parseProcMounts(rawMounts)
	if len(entries) != 1 || entries[0].MountPoint != "/mnt/My Drive" {
		t.Fatalf("unexpected unescaped mount entries: %+v", entries)
	}

	const GiB = uint64(1024 * 1024 * 1024)
	disks := collectDiskMounts(
		entries,
		"/custom/work",
		func(p string) (uint64, bool) {
			if p == "/custom/work" {
				return 99, true
			}
			return 11, true
		},
		func(d string) string { return d },
		func(p string) (uint64, uint64, uint64, error) {
			if p == "/custom/work" {
				return 300 * GiB, 100 * GiB, 200 * GiB, nil
			}
			return 500 * GiB, 50 * GiB, 450 * GiB, nil
		},
	)
	if len(disks) != 2 {
		t.Fatalf("expected fallback primary + /mnt/My Drive, got %+v", disks)
	}
	if disks[0].MountPoint != "/custom/work" || !disks[0].IsPrimary {
		t.Fatalf("expected fallback /custom/work to be primary, got %+v", disks[0])
	}
}
