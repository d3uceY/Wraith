//go:build darwin

package platform

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func osRelease() (name, version, kernel string) {
	name = "macOS"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output(); err == nil {
		version = strings.TrimSpace(string(out))
	}
	var u unix.Utsname
	if err := unix.Uname(&u); err == nil {
		rel := make([]byte, 0, len(u.Release))
		for _, c := range u.Release {
			if c == 0 {
				break
			}
			rel = append(rel, c)
		}
		kernel = string(rel)
	}
	return name, version, kernel
}
