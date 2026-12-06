package sshpool

import (
	"strings"
	"testing"
)

func TestReadStreamStatOutputParser(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantDir     bool
		wantRegular bool
		wantSize    int64
		wantRead    bool
		wantErr     bool
	}{
		{
			name:        "regular file readable",
			raw:         "regular file|12345|R\n",
			wantRegular: true,
			wantSize:    12345,
			wantRead:    true,
		},
		{
			name:        "regular file permission denied",
			raw:         "regular file|99|N\n",
			wantRegular: true,
			wantSize:    99,
			wantRead:    false,
		},
		{
			name:        "regular empty file readable",
			raw:         "regular empty file|0|R\n",
			wantRegular: true,
			wantSize:    0,
			wantRead:    true,
		},
		{
			name:     "directory",
			raw:      "directory|4096|R\n",
			wantDir:  true,
			wantSize: 4096,
			wantRead: true,
		},
		{
			name:        "legacy two-field output",
			raw:         "regular file|512",
			wantRegular: true,
			wantSize:    512,
			wantRead:    true,
		},
		{
			name:    "invalid output",
			raw:     "malformed",
			wantErr: true,
		},
		{
			name:    "non-numeric size",
			raw:     "regular file|abc|R",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isDir, isReg, size, readable, err := parseReadStreamStatOutput(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if isDir != tc.wantDir || isReg != tc.wantRegular || size != tc.wantSize || readable != tc.wantRead {
				t.Fatalf("got (dir=%v, reg=%v, size=%d, read=%v), want (dir=%v, reg=%v, size=%d, read=%v)",
					isDir, isReg, size, readable, tc.wantDir, tc.wantRegular, tc.wantSize, tc.wantRead)
			}
		})
	}
}

func TestReadStreamCommandBuilder(t *testing.T) {
	cmdReg := buildReadStreamCommand("/var/log/jasna worker.log", true, 4096)
	if !strings.HasPrefix(cmdReg, "head -c 4096 < ") || !strings.Contains(cmdReg, "'/var/log/jasna worker.log'") {
		t.Fatalf("expected bounded head -c command for non-empty regular file, got %q", cmdReg)
	}

	cmdEmpty := buildReadStreamCommand("/var/log/empty.log", true, 0)
	if cmdEmpty != "cat < '/var/log/empty.log'" {
		t.Fatalf("expected cat for empty regular file, got %q", cmdEmpty)
	}

	cmdProc := buildReadStreamCommand("/proc/cpuinfo", false, 0)
	if cmdProc != "cat < '/proc/cpuinfo'" {
		t.Fatalf("expected cat for virtual/non-regular file, got %q", cmdProc)
	}

	cmdDash := buildReadStreamCommand("/tmp/-n.log", true, 128)
	if cmdDash != "head -c 128 < '/tmp/-n.log'" {
		t.Fatalf("expected stdin redirection for leading-dash filename, got %q", cmdDash)
	}
}
