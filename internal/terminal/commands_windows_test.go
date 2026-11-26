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

func testPromptCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `[Console]::Error.WriteLine("Enter passphrase for key '/tmp/id_rsa':"); Start-Sleep -Seconds 30`
}

func testSlowNotPromptCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `Write-Output "Building project:"; Start-Sleep -Milliseconds 1200; Write-Output "done-building"`
}

func testLargeOutputCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `1..4000 | ForEach-Object { "line-$_-" + ("x" * 40) }`
}

func testBothStreamsCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `Write-Output "out-file"; [Console]::Error.WriteLine("err-file")`
}

func testJobCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `Write-Output "job-start"; Start-Sleep -Milliseconds 300; Write-Output "job-done"`
}

func testLongJobCommand(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `Write-Output "job-ready"; Start-Sleep -Seconds 30`
}

func testScript(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	body := `$greeting = 'hello from a script'
Write-Output $greeting
Write-Output 'dollar stays: $notavar'
[Console]::Error.WriteLine('script-stderr')
`
	return "powershell", body
}

func testScriptStdin(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("powershell is not available")
	}
	return "powershell", `$data = [Console]::In.ReadToEnd(); Write-Output ('script-stdin:' + $data.Trim())`
}

func testCmdScript(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("cmd"); err != nil {
		t.Skip("cmd is not available")
	}
	crlf := string(rune(13)) + string(rune(10))
	body := "@echo off" + crlf +
		"set NAME=wraith" + crlf +
		"echo script-%NAME%" + crlf +
		"echo script-err 1>&2" + crlf
	return "cmd", body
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
