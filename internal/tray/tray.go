// Package tray puts Wraith in the system notification area. It is optional:
// serve without the tray when running on a headless machine.
package tray

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gogpu/systray"
)

// Options configures the tray icon and menu.
type Options struct {
	Version      string
	Endpoint     string
	StatusURL    string
	Workdir      string
	Auth         bool
	SessionCount func() int
	JobCount     func() int
	OnQuit       func()
	OnReady      func()
	// Stop asks the tray to remove itself when the server is shutting down.
	Stop <-chan struct{}
}

// Run creates the icon and blocks in the platform message loop. It returns
// when the icon is removed, or with an error when no notification area is
// available.
func Run(opts Options) error {
	t := systray.New()
	t.SetAppName("Wraith")
	setIcon(t)

	noop := func() {}
	sessions := menuItem{}
	jobs := menuItem{}
	menu := systray.NewMenu()
	menu.Add(fmt.Sprintf("Wraith %s", opts.Version), noop).SetDisabled(true)
	menu.Add(truncate("MCP: "+opts.Endpoint, 72), noop).SetDisabled(true)
	auth := "none (local only)"
	if opts.Auth {
		auth = "bearer token"
	}
	menu.Add("Auth: "+auth, noop).SetDisabled(true)
	menu.Add("Workdir: "+truncate(opts.Workdir, 60), noop).SetDisabled(true)
	initial := 0
	if opts.SessionCount != nil {
		initial = opts.SessionCount()
	}
	initialJobs := 0
	if opts.JobCount != nil {
		initialJobs = opts.JobCount()
	}
	sessions.item = menu.Add(fmt.Sprintf("Sessions: %d", initial), noop)
	if sessions.item != nil {
		sessions.item.SetDisabled(true)
	}
	jobs.item = menu.Add(fmt.Sprintf("Jobs: %d", initialJobs), noop)
	if jobs.item != nil {
		jobs.item.SetDisabled(true)
	}
	menu.AddSeparator()
	menu.Add("Copy MCP endpoint", func() {
		if err := copyText(opts.Endpoint); err != nil {
			t.ShowNotification("Wraith", "Could not copy the endpoint: "+err.Error())
			return
		}
		t.ShowNotification("Wraith", "MCP endpoint copied to the clipboard")
	})
	menu.Add("Open status page", func() {
		go func() {
			if err := openURL(opts.StatusURL); err != nil {
				t.ShowNotification("Wraith", "Could not open the status page: "+err.Error())
			}
		}()
	})
	menu.AddSeparator()

	quitOnce := sync.Once{}
	quit := func() {
		quitOnce.Do(func() {
			t.Remove()
			if opts.OnQuit != nil {
				opts.OnQuit()
			}
		})
	}
	menu.Add("Quit Wraith", quit)

	tooltip := tooltipText(opts.Version, opts.Endpoint, initial, initialJobs)
	t.SetTooltip(tooltip).SetMenu(menu)
	t.OnClick(func() {
		go func() { _ = openURL(opts.StatusURL) }()
	})
	t.Show()
	if opts.OnReady != nil {
		opts.OnReady()
	}

	stopWatch := make(chan struct{})
	defer close(stopWatch)
	if opts.Stop != nil {
		go func() {
			select {
			case <-opts.Stop:
				quit()
			case <-stopWatch:
			}
		}()
	}

	if opts.SessionCount != nil || opts.JobCount != nil {
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			sessionLabel := fmt.Sprintf("Sessions: %d", initial)
			jobLabel := fmt.Sprintf("Jobs: %d", initialJobs)
			for {
				select {
				case <-stopWatch:
					return
				case <-ticker.C:
					count := initial
					if opts.SessionCount != nil {
						count = opts.SessionCount()
					}
					if next := fmt.Sprintf("Sessions: %d", count); next != sessionLabel {
						if sessions.item != nil {
							sessions.item.SetLabel(next)
						}
						sessionLabel = next
					}
					jobCount := initialJobs
					if opts.JobCount != nil {
						jobCount = opts.JobCount()
					}
					if next := fmt.Sprintf("Jobs: %d", jobCount); next != jobLabel {
						if jobs.item != nil {
							jobs.item.SetLabel(next)
						}
						jobLabel = next
					}
					if next := tooltipText(opts.Version, opts.Endpoint, count, jobCount); next != tooltip {
						t.SetTooltip(next)
						tooltip = next
					}
				}
			}
		}()
	}

	return t.Run()
}

type menuItem struct {
	item *systray.MenuItem
}

// maxTooltipRunes stays under the 127 UTF-16 units Windows keeps for szTip.
const maxTooltipRunes = 120

// tooltipText is the hover label. It is never empty, so hovering the icon
// always says what the process is and how many terminals it is serving.
func tooltipText(version, endpoint string, sessions, jobs int) string {
	v := strings.TrimSpace(version)
	if v == "" {
		v = "dev"
	}
	count := fmt.Sprintf("%d sessions", sessions)
	if sessions == 1 {
		count = "1 session"
	}
	if jobs > 0 {
		if jobs == 1 {
			count += " · 1 job"
		} else {
			count += fmt.Sprintf(" · %d jobs", jobs)
		}
	}
	ep := strings.TrimSpace(endpoint)
	switch {
	case ep == "":
		ep = "no endpoint"
	default:
		ep = strings.TrimPrefix(ep, "http://")
		ep = strings.TrimPrefix(ep, "https://")
		ep = strings.TrimSuffix(ep, "/")
	}
	return truncate(fmt.Sprintf("Wraith %s — %s — %s", v, count, ep), maxTooltipRunes)
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}

func openURL(url string) error {
	if strings.TrimSpace(url) == "" {
		return fmt.Errorf("no URL configured")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func copyText(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("clip.exe")
	case "darwin":
		cmd = exec.Command("pbcopy")
	default:
		switch {
		case commandExists("wl-copy"):
			cmd = exec.Command("wl-copy")
		case commandExists("xclip"):
			cmd = exec.Command("xclip", "-selection", "clipboard")
		case commandExists("xsel"):
			cmd = exec.Command("xsel", "--clipboard", "--input")
		default:
			return fmt.Errorf("no clipboard command found (install wl-clipboard, xclip or xsel)")
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if _, err := stdin.Write([]byte(text)); err != nil {
		_ = cmd.Process.Kill()
		return err
	}
	_ = stdin.Close()
	return cmd.Wait()
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
