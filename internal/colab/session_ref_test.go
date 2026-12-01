package colab

import "testing"

func TestSessionRefParseAndFormat(t *testing.T) {
	if got := FormatSessionRef("default", "gpu-1"); got != "gpu-1" {
		t.Fatalf("expected default account to format bare name, got %q", got)
	}
	if got := FormatSessionRef("", "gpu-1"); got != "gpu-1" {
		t.Fatalf("expected empty account to format bare name, got %q", got)
	}
	if got := FormatSessionRef("acc_work", "gpu-1"); got != "acc_work::gpu-1" {
		t.Fatalf("expected qualified session ref, got %q", got)
	}
	if got := FormatOrphanSessionKey("acc_work", "m-s-xyz"); got != "acc_work::?::m-s-xyz" {
		t.Fatalf("unexpected orphan key: %q", got)
	}

	ref, err := ParseSessionRef("gpu-1", "default")
	if err != nil || ref.AccountID != "default" || ref.SessionName != "gpu-1" || ref.StorageKey() != "gpu-1" {
		t.Fatalf("unexpected bare parse: %+v err=%v", ref, err)
	}

	ref2, err := ParseSessionRef("acc_work::gpu-1", "default")
	if err != nil || ref2.AccountID != "acc_work" || ref2.SessionName != "gpu-1" || ref2.StorageKey() != "acc_work::gpu-1" {
		t.Fatalf("unexpected qualified parse: %+v err=%v", ref2, err)
	}

	badInputs := []string{
		"",
		"   ",
		"acc_work::",
		"::gpu-1",
		"../evil::gpu-1",
		"acc_work::../evil",
		"acc_work::-flag",
		"acc_work::a::b",
	}
	for _, raw := range badInputs {
		if _, err := ParseSessionRef(raw, "default"); err == nil {
			t.Fatalf("expected ParseSessionRef(%q) to fail", raw)
		}
	}
}
