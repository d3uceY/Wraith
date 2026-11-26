// Package version carries the build identity of the wraith binary.
//
// The values are overridden at release time with -ldflags; the defaults make a
// local "go build" honest rather than pretending to be a release.
package version

import (
	"fmt"
	"runtime"
)

var (
	// Version is the semantic version of this build.
	Version = "dev"
	// Commit is the git commit the binary was built from.
	Commit = "none"
	// Date is the UTC build date.
	Date = "unknown"
)

// Info is the JSON-friendly form of the build identity.
type Info struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Date     string `json:"date"`
	Go       string `json:"go"`
	Platform string `json:"platform"`
}

// Get returns this build's identity.
func Get() Info {
	return Info{
		Name:     "wraith",
		Version:  Version,
		Commit:   Commit,
		Date:     Date,
		Go:       runtime.Version(),
		Platform: runtime.GOOS + "/" + runtime.GOARCH,
	}
}

// String renders the short one-line version users see in "wraith version".
func String() string {
	return fmt.Sprintf("%s %s (commit %s, built %s, %s)", "wraith", Version, Commit, Date, runtime.Version())
}
