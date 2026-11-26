//go:build !windows && !linux && !darwin

package platform

import "runtime"

func osRelease() (name, version, kernel string) {
	return runtime.GOOS, "", runtime.GOOS
}
