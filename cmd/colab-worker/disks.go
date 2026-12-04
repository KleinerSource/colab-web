package main

import (
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

// DiskMountInfo describes one mounted storage volume reported in EnvStatus.
type DiskMountInfo struct {
	MountPoint string  `json:"mount_point"`
	Device     string  `json:"device,omitempty"`
	FSType     string  `json:"fs_type,omitempty"`
	UsedGB     float64 `json:"used_gb"`
	TotalGB    float64 `json:"total_gb"`
	FreeGB     float64 `json:"free_gb"`
	IsPrimary  bool    `json:"is_primary,omitempty"`
}

type procMountEntry struct {
	Device     string
	MountPoint string
	FSType     string
}

var ignoredMountFSTypes = map[string]struct{}{
	"proc":               {},
	"sysfs":              {},
	"tmpfs":              {},
	"devtmpfs":           {},
	"devpts":             {},
	"cgroup":             {},
	"cgroup2":            {},
	"pstore":             {},
	"securityfs":         {},
	"debugfs":            {},
	"tracefs":            {},
	"configfs":           {},
	"fusectl":            {},
	"mqueue":             {},
	"hugetlbfs":          {},
	"autofs":             {},
	"rpc_pipefs":         {},
	"nfsd":               {},
	"binfmt_misc":        {},
	"bpf":                {},
	"nsfs":               {},
	"efivarfs":           {},
	"squashfs":           {},
	"iso9660":            {},
	"udf":                {},
	"ramfs":              {},
	"swap":               {},
	"fuse.lxcfs":         {},
	"fuse.gvfsd-fuse":    {},
	"fuse.portal":        {},
	"fuse.snapfuse":      {},
	"fuse.vmware-vmblock": {},
}

var acceptedStorageFSTypes = map[string]struct{}{
	"ext2":       {},
	"ext3":       {},
	"ext4":       {},
	"xfs":        {},
	"btrfs":      {},
	"zfs":        {},
	"f2fs":       {},
	"jfs":        {},
	"reiserfs":   {},
	"bcachefs":   {},
	"ntfs":       {},
	"ntfs3":      {},
	"fuseblk":    {},
	"exfat":      {},
	"vfat":       {},
	"nfs":        {},
	"nfs4":       {},
	"cifs":       {},
	"smb3":       {},
	"fuse.sshfs": {},
	"ceph":       {},
	"glusterfs":  {},
	"lustre":     {},
	"virtiofs":   {},
	"9p":         {},
}

func unescapeProcMountField(raw string) string {
	if !strings.Contains(raw, `\`) {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+3 < len(raw) {
			oct := raw[i+1 : i+4]
			if v, err := strconv.ParseUint(oct, 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(raw[i])
	}
	return b.String()
}

func parseProcMounts(raw string) []procMountEntry {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]procMountEntry, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		fields := strings.Fields(ln)
		if len(fields) < 3 {
			continue
		}
		mp := path.Clean(unescapeProcMountField(fields[1]))
		if mp == "." {
			continue
		}
		out = append(out, procMountEntry{
			Device:     unescapeProcMountField(fields[0]),
			MountPoint: mp,
			FSType:     strings.ToLower(strings.TrimSpace(fields[2])),
		})
	}
	return out
}

func isPathPrefix(base, target string) bool {
	base = path.Clean(base)
	target = path.Clean(target)
	if base == "/" {
		return strings.HasPrefix(target, "/")
	}
	return target == base || strings.HasPrefix(target, base+"/")
}

func isIgnoredMountPath(mp string) bool {
	mp = path.Clean(mp)
	exact := map[string]struct{}{
		"/boot":            {},
		"/snap":            {},
		"/proc":            {},
		"/sys":             {},
		"/dev":             {},
		"/run":             {},
		"/etc/hosts":       {},
		"/etc/hostname":    {},
		"/etc/resolv.conf": {},
	}
	if _, ok := exact[mp]; ok {
		return true
	}
	prefixes := []string{
		"/boot/",
		"/snap/",
		"/proc/",
		"/sys/",
		"/dev/",
		"/run/",
		"/var/lib/docker/",
		"/var/lib/containerd/",
		"/var/lib/kubelet/",
		"/var/lib/snapd/",
		"/var/snap/",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(mp, p) {
			return true
		}
	}
	return false
}

func isIgnoredBlockDevice(dev string) bool {
	prefixes := []string{
		"/dev/loop",
		"/dev/ram",
		"/dev/zram",
		"/dev/sr",
		"/dev/cdrom",
		"/dev/fd",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(dev, p) {
			return true
		}
	}
	return false
}

func isStorageMount(entry procMountEntry, primaryMountHint string) bool {
	mp := path.Clean(entry.MountPoint)
	hint := ""
	if strings.TrimSpace(primaryMountHint) != "" {
		hint = path.Clean(primaryMountHint)
	}
	matchesHint := hint != "" && mp == hint

	if _, ignored := ignoredMountFSTypes[entry.FSType]; ignored {
		return false
	}
	if entry.FSType == "overlay" && mp != "/" && mp != "/content" && !matchesHint {
		return false
	}
	if isIgnoredBlockDevice(entry.Device) {
		return false
	}
	if !matchesHint && isIgnoredMountPath(mp) {
		return false
	}
	if strings.HasPrefix(entry.Device, "/dev/") {
		return true
	}
	if _, accepted := acceptedStorageFSTypes[entry.FSType]; accepted {
		return true
	}
	return mp == "/" || mp == "/content" || matchesHint
}

func roundGB1(bytes uint64) float64 {
	return math.Round(float64(bytes)/float64(1024*1024*1024)*10) / 10
}

func preferCandidateMount(cand, existing string, primaryTarget string) bool {
	if existing == "" {
		return true
	}
	if cand == "/" && existing != "/" {
		return true
	}
	if existing == "/" && cand != "/" {
		return false
	}
	candCovers := isPathPrefix(cand, primaryTarget)
	existCovers := isPathPrefix(existing, primaryTarget)
	if candCovers != existCovers {
		return candCovers
	}
	if len(cand) != len(existing) {
		return len(cand) < len(existing)
	}
	return cand < existing
}

func collectDiskMounts(
	entries []procMountEntry,
	primaryTarget string,
	statDevFn func(string) (uint64, bool),
	canonDevFn func(string) string,
	statfsFn func(string) (total, used, free uint64, err error),
) []DiskMountInfo {
	target := path.Clean(strings.TrimSpace(primaryTarget))
	if target == "." || target == "" {
		target = "/"
	}

	var primaryDev uint64
	var hasPrimaryDev bool
	if statDevFn != nil {
		primaryDev, hasPrimaryDev = statDevFn(target)
	}

	bestHint := ""
	bestHintLen := -1
	for _, e := range entries {
		if isPathPrefix(e.MountPoint, target) && len(e.MountPoint) > bestHintLen {
			bestHint = e.MountPoint
			bestHintLen = len(e.MountPoint)
		}
	}

	type diskCandidate struct {
		info  DiskMountInfo
		devID uint64
	}
	dedup := make(map[string]diskCandidate)
	const minDiskBytes uint64 = 100 * 1024 * 1024

	for _, e := range entries {
		if !isStorageMount(e, bestHint) {
			continue
		}
		if statfsFn == nil {
			continue
		}
		totalB, usedB, freeB, err := statfsFn(e.MountPoint)
		if err != nil || totalB == 0 {
			continue
		}
		var devID uint64
		var hasDev bool
		if statDevFn != nil {
			devID, hasDev = statDevFn(e.MountPoint)
		}
		isPrimaryMatch := (hasPrimaryDev && hasDev && devID == primaryDev) || (bestHint != "" && e.MountPoint == bestHint)
		if totalB < minDiskBytes && !isPrimaryMatch {
			continue
		}

		canonDev := e.Device
		if strings.HasPrefix(e.Device, "/dev/") && canonDevFn != nil {
			if resolved := strings.TrimSpace(canonDevFn(e.Device)); resolved != "" {
				canonDev = resolved
			}
		}

		var dedupKey string
		switch {
		case strings.HasPrefix(canonDev, "/dev/"):
			dedupKey = "dev:" + canonDev
		case hasDev && devID != 0:
			dedupKey = "st_dev:" + strconv.FormatUint(devID, 10)
		default:
			dedupKey = "mp:" + e.Device + "@" + e.MountPoint
		}

		candInfo := DiskMountInfo{
			MountPoint: e.MountPoint,
			Device:     e.Device,
			FSType:     e.FSType,
			UsedGB:     roundGB1(usedB),
			TotalGB:    roundGB1(totalB),
			FreeGB:     roundGB1(freeB),
		}
		if prev, exists := dedup[dedupKey]; !exists || preferCandidateMount(e.MountPoint, prev.info.MountPoint, target) {
			dedup[dedupKey] = diskCandidate{
				info:  candInfo,
				devID: devID,
			}
		}
	}

	disks := make([]DiskMountInfo, 0, len(dedup)+1)
	for _, c := range dedup {
		disks = append(disks, c.info)
	}

	// Mark primary disk: prefer matching st_dev, then longest path prefix of primaryTarget.
	primaryIdx := -1
	if hasPrimaryDev {
		for i := range disks {
			if devID, ok := statDevFn(disks[i].MountPoint); ok && devID == primaryDev {
				primaryIdx = i
				break
			}
		}
	}
	if primaryIdx < 0 {
		bestPrefixLen := -1
		for i := range disks {
			if isPathPrefix(disks[i].MountPoint, target) && len(disks[i].MountPoint) > bestPrefixLen {
				bestPrefixLen = len(disks[i].MountPoint)
				primaryIdx = i
			}
		}
	}

	if primaryIdx >= 0 {
		disks[primaryIdx].IsPrimary = true
	} else if statfsFn != nil {
		if totalB, usedB, freeB, err := statfsFn(target); err == nil && totalB > 0 {
			disks = append(disks, DiskMountInfo{
				MountPoint: target,
				UsedGB:     roundGB1(usedB),
				TotalGB:    roundGB1(totalB),
				FreeGB:     roundGB1(freeB),
				IsPrimary:  true,
			})
		}
	}

	sort.Slice(disks, func(i, j int) bool {
		if disks[i].IsPrimary != disks[j].IsPrimary {
			return disks[i].IsPrimary
		}
		if (disks[i].MountPoint == "/") != (disks[j].MountPoint == "/") {
			return disks[i].MountPoint == "/"
		}
		return disks[i].MountPoint < disks[j].MountPoint
	})
	return disks
}
