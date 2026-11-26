package shell

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	info := Detect()
	if info.Path == "" {
		t.Fatal("detected shell has no path")
	}
	if info.Kind == "" || info.Kind == KindNone {
		t.Fatalf("unexpected kind %q", info.Kind)
	}
	if len(info.ExecArgs) == 0 {
		t.Fatal("detected shell has no exec args")
	}
	if runtime.GOOS == "windows" {
		switch info.Kind {
		case KindPwsh, KindPowerShell, KindCmd, KindBash, KindSh:
		default:
			t.Fatalf("unexpected Windows shell kind %q", info.Kind)
		}
	}
	if _, err := os.Stat(info.Path); err != nil {
		t.Logf("shell %s is not stat-able: %v", info.Path, err)
	}
}

func TestExecArgv(t *testing.T) {
	s := Info{Kind: KindBash, Path: "/bin/bash", ExecArgs: []string{"-c"}}
	path, args := s.ExecArgv("echo hi")
	if path != "/bin/bash" {
		t.Fatalf("path = %q", path)
	}
	if len(args) != 2 || args[0] != "-c" || args[1] != "echo hi" {
		t.Fatalf("argv = %#v", args)
	}
}

func TestSessionArgvPowerShell(t *testing.T) {
	s := Info{Kind: KindPwsh, Path: "pwsh", SessionArgs: []string{"-NoLogo", "-Command", "-"}}
	path, args := s.SessionArgv()
	if path != "pwsh" || strings.Join(args, " ") != "-NoLogo -Command -" {
		t.Fatalf("session argv = %s %#v", path, args)
	}
}

func TestResolve(t *testing.T) {
	if got, err := Resolve("none"); err != nil || got.Kind != KindNone {
		t.Fatalf("none = %+v, %v", got, err)
	}
	if _, err := Resolve("wraith-no-such-shell"); err == nil {
		t.Fatal("expected an error for an unknown shell")
	}
	auto, err := Resolve("auto")
	if err != nil || auto.Path == "" {
		t.Fatalf("auto = %+v, %v", auto, err)
	}
}

func TestAvailable(t *testing.T) {
	available := Available()
	if len(available) == 0 {
		t.Fatal("no shells found")
	}
	for _, s := range available {
		if s.Path == "" || s.Kind == KindNone {
			t.Fatalf("bad available shell %+v", s)
		}
	}
}
