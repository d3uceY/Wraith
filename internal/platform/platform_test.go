package platform

import (
	"runtime"
	"testing"
)

func TestDetect(t *testing.T) {
	p := Detect("")
	if p.OS != runtime.GOOS || p.Arch != runtime.GOARCH {
		t.Fatalf("os/arch = %s/%s", p.OS, p.Arch)
	}
	if p.Name == "" || p.Hostname == "" || p.Home == "" || p.Cwd == "" {
		t.Fatalf("incomplete platform info: %+v", p)
	}
	if p.Shell.Path == "" || p.Shell.Kind == "" {
		t.Fatalf("shell missing: %+v", p.Shell)
	}
	if p.PathSeparator == "" {
		t.Fatal("path separator missing")
	}
	if runtime.GOOS == "windows" && p.LineEnding != "\r\n" {
		t.Fatalf("windows line ending = %q", p.LineEnding)
	}
	if runtime.GOOS != "windows" && p.LineEnding != "\n" {
		t.Fatalf("unix line ending = %q", p.LineEnding)
	}
}

func TestDetectUsesCwd(t *testing.T) {
	dir := t.TempDir()
	p := Detect(dir)
	if p.Cwd != dir {
		t.Fatalf("cwd = %q, want %q", p.Cwd, dir)
	}
}
