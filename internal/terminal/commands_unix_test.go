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

func testPromptCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf "Enter passphrase for key '/tmp/id_rsa': " >&2; sleep 30`
}

func testSlowNotPromptCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'Building project:\n'; sleep 1.2; printf 'done-building\n'`
}

func testLargeOutputCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `i=0; while [ $i -lt 4000 ]; do printf 'line-%s-%s\n' "$i" "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"; i=$((i+1)); done`
}

func testBothStreamsCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'out-file\n'; printf 'err-file\n' >&2`
}

func testJobCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'job-start\n'; sleep 0.3; printf 'job-done\n'`
}

func testLongJobCommand(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'job-ready\n'; sleep 30`
}

func testScript(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	body := `name=wraith
printf 'script-%s\n' "$name"
printf 'dollar stays: %s\n' '$notavar'
printf 'script-stderr\n' >&2
`
	return "sh", body
}

func testScriptStdin(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `while read -r line; do echo "script-stdin:$line"; done`
}

func testSessionBothStreams(t *testing.T) (string, string) {
	t.Helper()
	needSh(t)
	return "sh", `printf 'session-out\n'; printf 'session-err\n' >&2`
}
