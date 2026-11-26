// Package platform reports where wraith is running: the operating system, the
// host, the default shell and the paths an agent needs to write commands for
// this machine.
package platform

import (
	"bufio"
	"os"
	"os/user"
	"runtime"
	"strings"

	"github.com/d3uceY/Wraith/internal/shell"
)

// Info is a stable, JSON-friendly description of the host.
type Info struct {
	OS                string       `json:"os"`
	Arch              string       `json:"arch"`
	Name              string       `json:"name"`
	Version           string       `json:"version,omitempty"`
	Kernel            string       `json:"kernel,omitempty"`
	Hostname          string       `json:"hostname"`
	User              string       `json:"user"`
	Home              string       `json:"home"`
	Cwd               string       `json:"cwd"`
	TempDir           string       `json:"temp_dir"`
	PathSeparator     string       `json:"path_separator"`
	PathListSeparator string       `json:"path_list_separator"`
	LineEnding        string       `json:"line_ending"`
	Shell             shell.Info   `json:"shell"`
	Shells            []shell.Info `json:"shells"`
	WSL               bool         `json:"wsl"`
	WSLDistro         string       `json:"wsl_distro,omitempty"`
	Terminal          string       `json:"terminal,omitempty"`
}

// Detect collects the host description. If cwd is empty the process working
// directory is used.
func Detect(cwd string) Info {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	host, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	if home == "" {
		home = os.Getenv("HOME")
		if home == "" {
			home = os.Getenv("USERPROFILE")
		}
	}

	name, ver, kernel := osRelease()
	info := Info{
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		Name:              name,
		Version:           ver,
		Kernel:            kernel,
		Hostname:          host,
		User:              username(),
		Home:              home,
		Cwd:               cwd,
		TempDir:           os.TempDir(),
		PathSeparator:     string(os.PathSeparator),
		PathListSeparator: string(os.PathListSeparator),
		LineEnding:        "\n",
		Shell:             shell.Detect(),
		Shells:            shell.Available(),
	}
	if runtime.GOOS == "windows" {
		info.LineEnding = "\r\n"
	}
	if runtime.GOOS == "linux" {
		info.WSL, info.WSLDistro = detectWSL()
	}
	info.Terminal = detectTerminal()
	return info
}

func username() string {
	if u, err := user.Current(); err == nil {
		if u.Username != "" {
			return u.Username
		}
	}
	for _, key := range []string{"USER", "USERNAME", "LOGNAME"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	return ""
}

func detectWSL() (bool, string) {
	if d := os.Getenv("WSL_DISTRO_NAME"); d != "" {
		return true, d
	}
	if d := os.Getenv("WSL_INTEROP"); d != "" {
		// WSL_INTEROP is set inside WSL, but does not name the distro.
		if name := os.Getenv("WSL_DISTRO_NAME"); name != "" {
			return true, name
		}
		return true, ""
	}
	for _, path := range []string{"/proc/sys/kernel/osrelease", "/proc/version"} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 4096), 64*1024)
		if sc.Scan() && strings.Contains(strings.ToLower(sc.Text()), "microsoft") {
			f.Close()
			return true, ""
		}
		f.Close()
	}
	return false, ""
}

func detectTerminal() string {
	switch {
	case os.Getenv("WT_SESSION") != "":
		return "Windows Terminal"
	case os.Getenv("TERM_PROGRAM") != "":
		return os.Getenv("TERM_PROGRAM")
	case os.Getenv("TERM") != "":
		return os.Getenv("TERM")
	default:
		return ""
	}
}
