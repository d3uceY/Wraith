//go:build !windows

package terminal

import (
	"os/exec"
	"testing"
)

func needSh(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
}

func testStderrCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'wraith-stderr\n' >&2`
}

func testStdinCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", "cat"
}

func testTimeoutCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", "sleep 5"
}

func testSessionBothStreams(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'session-out\n'; printf 'session-err\n' >&2`
}
