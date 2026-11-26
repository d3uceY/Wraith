// Package shell discovers the interactive shell available on this machine and
// turns a command line into the argv the operating system should execute.
package shell

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Kind names a shell family. The zero value is not valid; use Detect or
// Resolve to obtain a usable shell.
type Kind string

const (
	KindAuto       Kind = "auto"
	KindNone       Kind = "none"
	KindPwsh       Kind = "pwsh"
	KindPowerShell Kind = "powershell"
	KindCmd        Kind = "cmd"
	KindBash       Kind = "bash"
	KindZsh        Kind = "zsh"
	KindFish       Kind = "fish"
	KindSh         Kind = "sh"
)

// Info describes a shell without starting it.
type Info struct {
	Kind        Kind     `json:"kind"`
	Path        string   `json:"path"`
	ExecArgs    []string `json:"exec_args"`
	SessionArgs []string `json:"session_args"`
}

// ExecArgv returns the executable and arguments that run command as a script.
func (s Info) ExecArgv(command string) (string, []string) {
	if s.Kind == KindNone {
		return command, nil
	}
	args := make([]string, 0, len(s.ExecArgs)+1)
	args = append(args, s.ExecArgs...)
	args = append(args, command)
	return s.Path, args
}

// SessionArgv returns the executable and arguments for a persistent shell that
// reads commands from stdin.
func (s Info) SessionArgv() (string, []string) {
	return s.Path, append([]string(nil), s.SessionArgs...)
}

// ScriptExt is the file extension for a script body handed to this shell. cmd
// needs .cmd to treat the file as a batch file; PowerShell needs .ps1.
func (s Info) ScriptExt() string {
	switch s.Kind {
	case KindPwsh, KindPowerShell:
		return ".ps1"
	case KindCmd:
		return ".cmd"
	case KindFish:
		return ".fish"
	default:
		return ".sh"
	}
}

// ScriptArgv returns the executable and arguments that run a script file
// verbatim, with no quoting layer between the caller and the shell.
func (s Info) ScriptArgv(path string) (string, []string) {
	switch s.Kind {
	case KindPwsh, KindPowerShell:
		return s.Path, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-File", path}
	case KindCmd:
		return s.Path, []string{"/D", "/S", "/C", path}
	default:
		return s.Path, []string{path}
	}
}

// Detect picks the best shell for this machine: PowerShell (pwsh, then Windows
// PowerShell), then cmd.exe on Windows; $SHELL, then bash, zsh, fish, sh on
// Unix-like systems.
func Detect() Info {
	if runtime.GOOS == "windows" {
		return detectWindows()
	}
	return detectUnix()
}

func detectWindows() Info {
	for _, name := range []string{"pwsh", "powershell"} {
		if p, err := exec.LookPath(name); err == nil {
			return newInfo(p)
		}
	}
	if p := os.Getenv("COMSPEC"); p != "" {
		if info, err := fileInfo(p); err == nil {
			return info
		}
	}
	if p, err := exec.LookPath("cmd"); err == nil {
		return newInfo(p)
	}
	// cmd.exe is present on every supported Windows version even if PATH has
	// been mangled; fall back to its canonical location.
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return newInfo(filepath.Join(root, "System32", "cmd.exe"))
}

func detectUnix() Info {
	if s := os.Getenv("SHELL"); s != "" {
		if info, err := fileInfo(s); err == nil {
			return info
		}
	}
	for _, name := range []string{"bash", "zsh", "fish", "sh"} {
		if p, err := exec.LookPath(name); err == nil {
			return newInfo(p)
		}
	}
	return newInfo("/bin/sh")
}

func fileInfo(path string) (Info, error) {
	if strings.ContainsAny(path, "/\\") {
		st, err := os.Stat(path)
		if err != nil {
			return Info{}, err
		}
		if st.IsDir() {
			return Info{}, fmt.Errorf("%s is a directory", path)
		}
		return newInfo(path), nil
	}
	p, err := exec.LookPath(path)
	if err != nil {
		return Info{}, err
	}
	return newInfo(p), nil
}

func newInfo(path string) Info {
	kind := kindOf(path)
	info := Info{Kind: kind, Path: path}
	switch kind {
	case KindPwsh, KindPowerShell:
		info.ExecArgs = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}
		info.SessionArgs = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "-"}
	case KindCmd:
		info.ExecArgs = []string{"/D", "/S", "/C"}
		info.SessionArgs = []string{"/D", "/Q"}
	default:
		info.ExecArgs = []string{"-c"}
		info.SessionArgs = nil
	}
	return info
}

func kindOf(path string) Kind {
	base := strings.ToLower(filepath.Base(path))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	switch base {
	case "pwsh":
		return KindPwsh
	case "powershell":
		return KindPowerShell
	case "cmd":
		return KindCmd
	case "bash":
		return KindBash
	case "zsh":
		return KindZsh
	case "fish":
		return KindFish
	case "sh", "dash", "ash", "ksh":
		return Kind(base)
	default:
		return Kind(base)
	}
}

// Resolve returns a shell by name. "auto" detects the platform default, "none"
// means "execute the command directly", and any other name is looked up on
// PATH (or used as a path when it contains a separator).
func Resolve(name string) (Info, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "", "auto":
		return Detect(), nil
	case "none":
		return Info{Kind: KindNone}, nil
	case "cmd":
		if p := os.Getenv("COMSPEC"); p != "" {
			if info, err := fileInfo(p); err == nil {
				return info, nil
			}
		}
	case "powershell":
		if p, err := exec.LookPath("powershell"); err == nil {
			return newInfo(p), nil
		}
	}

	if p, err := exec.LookPath(n); err == nil {
		return newInfo(p), nil
	}
	if strings.ContainsAny(n, "/\\") {
		if info, err := fileInfo(n); err == nil {
			return info, nil
		}
	}
	return Info{}, fmt.Errorf("shell %q is not available on %s; use one of: %s", name, runtime.GOOS, strings.Join(AvailableNames(), ", "))
}

// Available returns the shells that can actually be started on this machine.
func Available() []Info {
	out := make([]Info, 0, 4)
	seen := make(map[string]bool)
	for _, name := range AvailableNames() {
		info, err := Resolve(name)
		if err != nil || info.Kind == KindNone || info.Path == "" {
			continue
		}
		key := strings.ToLower(info.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, info)
	}
	return out
}

// AvailableNames lists shell names checked by Available, in preference order.
func AvailableNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"pwsh", "powershell", "cmd", "bash", "zsh", "sh", "fish"}
	}
	return []string{"bash", "zsh", "fish", "sh", "pwsh", "powershell"}
}
