package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJoinRclonePath(t *testing.T) {
	cases := []struct {
		dir  string
		name string
		want string
	}{
		{"gdrive:", "video.mp4", "gdrive:video.mp4"},
		{"gdrive:/", "video.mp4", "gdrive:video.mp4"},
		{"gdrive:Jasna/output", "clip.mp4", "gdrive:Jasna/output/clip.mp4"},
		{"gdrive:Jasna/output/", "/clip.mp4/", "gdrive:Jasna/output/clip.mp4"},
	}
	for _, tc := range cases {
		if got := joinRclonePath(tc.dir, tc.name); got != tc.want {
			t.Fatalf("joinRclonePath(%q, %q) = %q, want %q", tc.dir, tc.name, got, tc.want)
		}
	}
}

func TestParseRcloneTransferStatsLine(t *testing.T) {
	line := "2026/12/06 00:10:00 NOTICE: Transferred:   128.5 MiB / 512 MiB, 25%, 18.2 MiB/s, ETA 21s"
	st := parseRcloneTransferStatsLine(line)
	if !st.Matched || !st.HasPct || st.Pct != 25 {
		t.Fatalf("unexpected stats parse: %+v", st)
	}
	if st.Transferred != "128.5 MiB / 512 MiB" {
		t.Fatalf("unexpected Transferred: %q", st.Transferred)
	}
	if st.Speed != "18.2 MiB/s" {
		t.Fatalf("unexpected Speed: %q", st.Speed)
	}
	if st.ETA != "21s" {
		t.Fatalf("unexpected ETA: %q", st.ETA)
	}
}

func TestValidateRcloneRenamePaths(t *testing.T) {
	if _, _, err := validateRcloneRenamePaths("gdrive:", "gdrive:new"); err == nil {
		t.Fatal("expected error renaming remote root")
	}
	if _, _, err := validateRcloneRenamePaths("gdrive:folder", "gdrive:"); err == nil {
		t.Fatal("expected error overwriting remote root")
	}
	if _, _, err := validateRcloneRenamePaths("gdrive:folder", "gdrive:folder/sub"); err == nil {
		t.Fatal("expected error moving directory into itself")
	}
	src, dst, err := validateRcloneRenamePaths("gdrive:a/b.mp4", "gdrive:a/c.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if src != "gdrive:a/b.mp4" || dst != "gdrive:a/c.mp4" {
		t.Fatalf("unexpected src/dst: %s -> %s", src, dst)
	}
}

func TestPrepareAndValidateTransferManifest(t *testing.T) {
	tmpDir := t.TempDir()
	localFile := filepath.Join(tmpDir, "demo.mp4")
	if err := os.WriteFile(localFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := RcloneTransferManifest{
		JobID:     "xfer_1234abcd",
		Direction: "local_to_rclone",
		Op:        "copy",
		SourceDir: tmpDir,
		DestDir:   "gdrive:Jasna/uploads/",
		Items: []RcloneTransferItem{
			{SourcePath: localFile},
		},
	}
	st := RcloneTransferJob{}
	if err := prepareAndValidateTransferManifest(&m, &st); err != nil {
		t.Fatalf("prepareAndValidateTransferManifest failed: %v", err)
	}
	if m.Items[0].Name != "demo.mp4" || m.Items[0].DestPath != "gdrive:Jasna/uploads/demo.mp4" {
		t.Fatalf("unexpected item mapping: %+v", m.Items[0])
	}
	if m.Items[0].SizeBytes != 5 || m.Items[0].IsDir {
		t.Fatalf("unexpected stat metadata: %+v", m.Items[0])
	}

	// Self-copy check on rclone_to_rclone
	m2 := RcloneTransferManifest{
		JobID:     "xfer_1234abcd",
		Direction: "rclone_to_rclone",
		Op:        "move",
		DestDir:   "gdrive:dir/sub",
		Items:     []RcloneTransferItem{{SourcePath: "gdrive:dir"}},
	}
	if err := prepareAndValidateTransferManifest(&m2, &RcloneTransferJob{}); err == nil {
		t.Fatal("expected error for rclone_to_rclone moving dir into subdir")
	}
}

func TestRecomputeTransferJob(t *testing.T) {
	job := RcloneTransferJob{
		Items: []RcloneTransferItem{
			{Stage: "succeeded", Progress: 100},
			{Stage: "running", Progress: 50},
			{Stage: "failed", Progress: 10},
			{Stage: "pending", Progress: 0},
		},
	}
	recomputeTransferJob(&job)
	if job.Total != 4 || job.Completed != 1 || job.Failed != 1 {
		t.Fatalf("unexpected counts: %+v", job)
	}
	if job.Progress != 40 {
		t.Fatalf("expected Progress 40, got %v", job.Progress)
	}
}

func TestParseRcloneRemoteDetailsFromINI(t *testing.T) {
	ini := `
[gdrive]
type = drive
scope = drive

[od]
type = onedrive

[r2]
type = s3
provider = Cloudflare

[nc]
type = webdav
vendor = nextcloud

[nas]
type = sftp
host = 192.168.1.10

[pp]
type = pikpak
`
	dets := parseRcloneRemoteDetailsFromINI(ini)
	if len(dets) != 6 {
		t.Fatalf("expected 6 remote details, got %d: %+v", len(dets), dets)
	}
	want := []struct {
		name  string
		rtype string
		label string
	}{
		{"gdrive:", "drive", "Google Drive"},
		{"od:", "onedrive", "OneDrive"},
		{"r2:", "s3", "Cloudflare R2"},
		{"nc:", "webdav", "Nextcloud (WebDAV)"},
		{"nas:", "sftp", "SFTP"},
		{"pp:", "pikpak", "PikPak"},
	}
	for i, w := range want {
		if dets[i].Name != w.name || dets[i].Type != w.rtype || dets[i].Label != w.label {
			t.Fatalf("detail %d = %+v, want name=%q type=%q label=%q", i, dets[i], w.name, w.rtype, w.label)
		}
	}
}

func TestRcloneChunkFlags(t *testing.T) {
	if got := rcloneChunkFlags("drive", "64M"); len(got) != 2 || got[0] != "--drive-chunk-size" || got[1] != "64M" {
		t.Fatalf("unexpected drive flags: %v", got)
	}
	if got := rcloneChunkFlags("s3", "64M"); len(got) != 2 || got[0] != "--s3-chunk-size" {
		t.Fatalf("unexpected s3 flags: %v", got)
	}
	if got := rcloneChunkFlags("onedrive", "64M"); len(got) != 2 || got[0] != "--onedrive-chunk-size" {
		t.Fatalf("unexpected onedrive flags: %v", got)
	}
	if got := rcloneChunkFlags("webdav", "64M"); got != nil {
		t.Fatalf("expected nil chunk flags for webdav, got %v", got)
	}
	if got := rcloneChunkFlags("sftp", "64M"); got != nil {
		t.Fatalf("expected nil chunk flags for sftp, got %v", got)
	}
}

func TestVerifyRemoteFileHashes(t *testing.T) {
	md5Hex := "d41d8cd98f00b204e9800998ecf8427e"
	sha1Hex := "da39a3ee5e6b4b0d3255bfef95601890afd80709"
	sha256Hex := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

	if alg, err := verifyRemoteFileHashes(map[string]string{"MD5": md5Hex}, md5Hex, sha1Hex, sha256Hex); err != nil || alg != "MD5" {
		t.Fatalf("expected MD5 match, got alg=%q err=%v", alg, err)
	}
	if _, err := verifyRemoteFileHashes(map[string]string{"MD5": "00000000000000000000000000000000"}, md5Hex, sha1Hex, sha256Hex); err == nil {
		t.Fatal("expected MD5 mismatch error")
	}
	if alg, err := verifyRemoteFileHashes(map[string]string{"sha1": sha1Hex}, md5Hex, sha1Hex, sha256Hex); err != nil || alg != "SHA1" {
		t.Fatalf("expected SHA1 match, got alg=%q err=%v", alg, err)
	}
	if _, err := verifyRemoteFileHashes(map[string]string{"SHA-1": "0000000000000000000000000000000000000000"}, md5Hex, sha1Hex, sha256Hex); err == nil {
		t.Fatal("expected SHA1 mismatch error")
	}
	if alg, err := verifyRemoteFileHashes(map[string]string{"SHA-256": sha256Hex}, md5Hex, sha1Hex, sha256Hex); err != nil || alg != "SHA256" {
		t.Fatalf("expected SHA256 match, got alg=%q err=%v", alg, err)
	}
	// S3 multipart ETag or WebDAV without standard hash must pass size-only verification
	if alg, err := verifyRemoteFileHashes(map[string]string{"MD5": "abcdef-2"}, md5Hex, sha1Hex, sha256Hex); err != nil || alg != "" {
		t.Fatalf("expected multipart ETag fallback to size-only OK, got alg=%q err=%v", alg, err)
	}
	if alg, err := verifyRemoteFileHashes(nil, md5Hex, sha1Hex, sha256Hex); err != nil || alg != "" {
		t.Fatalf("expected empty hashes fallback to size-only OK, got alg=%q err=%v", alg, err)
	}
}
