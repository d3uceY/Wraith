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
	menu := systray.NewMenu()
	menu.Add(fmt.Sprintf("Wraith %s", opts.Version), noop).SetDisabled(true)
	menu.Add(truncate("MCP: "+opts.Endpoint, 72), noop).SetDisabled(true)
	auth := "none (local only)"
	if opts.Auth {
		auth = "bearer token"
	}
	menu.Add("Auth: "+auth, noop).SetDisabled(true)
	menu.Add("Workdir: "+truncate(opts.Workdir, 60), noop).SetDisabled(true)
	sessions.item = menu.Add("Sessions: 0", noop)
	if sessions.item != nil {
		sessions.item.SetDisabled(true)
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

	t.SetTooltip(fmt.Sprintf("Wraith %s — %s", opts.Version, opts.Endpoint)).
		SetMenu(menu)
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

	if opts.SessionCount != nil {
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stopWatch:
					return
				case <-ticker.C:
					if sessions.item != nil {
						sessions.item.SetLabel(fmt.Sprintf("Sessions: %d", opts.SessionCount()))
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

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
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
