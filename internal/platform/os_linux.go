//go:build linux

package platform

import (
	"bufio"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func osRelease() (name, version, kernel string) {
	var pretty, nameValue, versionValue string
	if f, err := os.Open("/etc/os-release"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			key, value, ok := strings.Cut(sc.Text(), "=")
			if !ok {
				continue
			}
			value = strings.Trim(value, `"'`)
			switch key {
			case "PRETTY_NAME":
				pretty = value
			case "NAME":
				nameValue = value
			case "VERSION_ID":
				versionValue = value
			}
		}
		f.Close()
	}
	name = pretty
	if name == "" {
		name = nameValue
	}
	if name == "" {
		name = "Linux"
	}
	var u unix.Utsname
	if err := unix.Uname(&u); err == nil {
		kernel = cString(u.Release[:])
	}
	return name, versionValue, kernel
}

func cString(b []byte) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		out = append(out, c)
	}
	return string(out)
}
