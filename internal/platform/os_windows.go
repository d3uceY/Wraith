//go:build windows

package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func osRelease() (name, version, kernel string) {
	v := windows.RtlGetVersion()
	version = fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	name = "Windows"
	if v.MajorVersion == 10 {
		if v.BuildNumber >= 22000 {
			name = "Windows 11"
		} else {
			name = "Windows 10"
		}
	} else if v.MajorVersion > 10 {
		name = fmt.Sprintf("Windows %d", v.MajorVersion)
	}
	return name, version, "windows"
}
