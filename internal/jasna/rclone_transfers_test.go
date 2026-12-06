package jasna

import (
	"testing"
)

func TestResolveRcloneRenamePaths(t *testing.T) {
	remotes := []string{"gdrive:", "oss:"}

	if _, _, err := ResolveRcloneRenamePaths("gdrive:", "", "renamed", remotes); err == nil {
		t.Fatal("expected error renaming remote root")
	}
	if _, _, err := ResolveRcloneRenamePaths("gdrive:folder", "", "../escape", remotes); err == nil {
		t.Fatal("expected error with slash/dotdot in new_name")
	}
	if _, _, err := ResolveRcloneRenamePaths("gdrive:folder", "gdrive:folder/sub", "", remotes); err == nil {
		t.Fatal("expected error moving directory into itself")
	}

	src, dst, err := ResolveRcloneRenamePaths("gdrive:Jasna/output/demo.mp4", "", "final.mp4", remotes)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if src != "gdrive:Jasna/output/demo.mp4" || dst != "gdrive:Jasna/output/final.mp4" {
		t.Fatalf("unexpected rename paths: %s -> %s", src, dst)
	}

	src2, dst2, err := ResolveRcloneRenamePaths("gdrive:clip.mp4", "", "clip2.mp4", remotes)
	if err != nil {
		t.Fatalf("unexpected root-level rename error: %v", err)
	}
	if src2 != "gdrive:clip.mp4" || dst2 != "gdrive:clip2.mp4" {
		t.Fatalf("unexpected root-level rename paths: %s -> %s", src2, dst2)
	}
}

func TestValidateAndPrepareRcloneTransfer(t *testing.T) {
	remotes := []string{"gdrive:"}

	// Valid local_to_rclone
	req1 := SubmitRcloneTransferRequest{
		Direction: "local_to_rclone",
		Op:        "copy",
		SourceDir: "/content/work",
		DestDir:   "gdrive:Jasna/uploads/",
		Sources: []RcloneTransferSourceInput{
			{Path: "/content/work/a.mp4", IsDir: false},
			{Path: "/content/work/sub", IsDir: true},
		},
	}
	items1, err := ValidateAndPrepareRcloneTransfer(&req1, remotes)
	if err != nil {
		t.Fatalf("expected valid local_to_rclone, got %v", err)
	}
	if req1.DestDir != "gdrive:Jasna/uploads" {
		t.Fatalf("unexpected normalized dest_dir: %q", req1.DestDir)
	}
	if items1[0].DestPath != "gdrive:Jasna/uploads/a.mp4" || items1[1].DestPath != "gdrive:Jasna/uploads/sub" {
		t.Fatalf("unexpected items1: %+v", items1)
	}

	// Valid rclone_to_local
	req2 := SubmitRcloneTransferRequest{
		Direction: "rclone_to_local",
		Op:        "copy",
		DestDir:   "~/downloads/",
		Sources: []RcloneTransferSourceInput{
			{Path: "gdrive:Jasna/out/video.mp4", IsDir: false},
		},
	}
	items2, err := ValidateAndPrepareRcloneTransfer(&req2, remotes)
	if err != nil {
		t.Fatalf("expected valid rclone_to_local, got %v", err)
	}
	if req2.DestDir != "~/downloads" || items2[0].DestPath != "~/downloads/video.mp4" {
		t.Fatalf("unexpected rclone_to_local mapping: dest=%q item=%+v", req2.DestDir, items2[0])
	}

	// Reject moving protected local dir
	reqMoveProtected := SubmitRcloneTransferRequest{
		Direction: "local_to_rclone",
		Op:        "move",
		DestDir:   "gdrive:backup",
		Sources:   []RcloneTransferSourceInput{{Path: "/content", IsDir: true}},
	}
	if _, err := ValidateAndPrepareRcloneTransfer(&reqMoveProtected, remotes); err == nil {
		t.Fatal("expected error moving protected /content directory")
	}

	// Reject moving remote root
	reqMoveRoot := SubmitRcloneTransferRequest{
		Direction: "rclone_to_local",
		Op:        "move",
		DestDir:   "/content/dl",
		Sources:   []RcloneTransferSourceInput{{Path: "gdrive:", IsDir: true}},
	}
	if _, err := ValidateAndPrepareRcloneTransfer(&reqMoveRoot, remotes); err == nil {
		t.Fatal("expected error moving remote root")
	}

	// Reject rclone_to_rclone into self
	reqSelf := SubmitRcloneTransferRequest{
		Direction: "rclone_to_rclone",
		Op:        "copy",
		DestDir:   "gdrive:dir/sub",
		Sources:   []RcloneTransferSourceInput{{Path: "gdrive:dir", IsDir: true}},
	}
	if _, err := ValidateAndPrepareRcloneTransfer(&reqSelf, remotes); err == nil {
		t.Fatal("expected error copying rclone dir into its subdir")
	}

	// Reject local path traversal
	reqTrav := SubmitRcloneTransferRequest{
		Direction: "local_to_rclone",
		DestDir:   "gdrive:dir",
		Sources:   []RcloneTransferSourceInput{{Path: "/content/../etc/passwd", IsDir: false}},
	}
	if _, err := ValidateAndPrepareRcloneTransfer(&reqTrav, remotes); err == nil {
		t.Fatal("expected error on path traversal")
	}
}
