//go:build windows

package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestExecScriptUnicode(t *testing.T) {
	m := newTestManager(t, nil)
	body := "Write-Output 'héllo-ps'" + string(rune(10)) + "Write-Output '€uro'" + string(rune(10))
	res, err := m.Exec(context.Background(), ExecOptions{
		Script:  body,
		Shell:   "powershell",
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("exit = %v stderr = %q", res.ExitCode, res.Stderr)
	}
	out := string(res.Stdout)
	if !strings.Contains(out, "héllo-ps") || !strings.Contains(out, "€uro") {
		t.Fatalf("unicode stdout = %q", out)
	}
}

func TestExecCmdScript(t *testing.T) {
	sh, body := testCmdScript(t)
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Script:  body,
		Shell:   sh,
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("exit = %v stderr = %q", res.ExitCode, res.Stderr)
	}
	if !strings.Contains(string(res.Stdout), "script-wraith") {
		t.Fatalf("stdout = %q", res.Stdout)
	}
	if !strings.Contains(string(res.Stderr), "script-err") {
		t.Fatalf("stderr = %q", res.Stderr)
	}
}
