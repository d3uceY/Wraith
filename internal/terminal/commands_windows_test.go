//go:build windows

package terminal

import (
	"os/exec"
	"testing"
)

func testStderrCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `[Console]::Error.WriteLine("wraith-stderr")`
}

func testStdinCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `$input | ForEach-Object { "got:" + $_ }`
}

func testTimeoutCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", "Start-Sleep -Seconds 5"
}

func testSessionBothStreams(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		if _, err := exec.LookPath("pwsh"); err != nil {
			t.Skip("PowerShell is not available")
		}
		return "pwsh", `Write-Output "session-out"; [Console]::Error.WriteLine("session-err")`
	}
	return "powershell", `Write-Output "session-out"; [Console]::Error.WriteLine("session-err")`
}
