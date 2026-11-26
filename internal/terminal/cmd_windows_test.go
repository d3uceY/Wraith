//go:build windows

package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestCmdSession(t *testing.T) {
	m := newTestManager(t, nil)
	ses, err := m.Open(context.Background(), OpenOptions{Shell: "cmd"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	if _, err := ses.Write(context.Background(), []byte("echo cmd-session\n"), false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var out string
	var cursor int64
	for time.Now().Before(deadline) {
		read, err := ses.Read(context.Background(), "stdout", cursor, 0, 100*time.Millisecond, 4096)
		if err != nil {
			t.Fatal(err)
		}
		out += string(read.Stdout.Data)
		cursor = read.Stdout.Next
		if strings.Contains(out, "cmd-session") {
			break
		}
	}
	if !strings.Contains(out, "cmd-session") {
		t.Fatalf("cmd session output = %q", out)
	}
}
func TestExecCmdShell(t *testing.T) {
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{Command: "echo cmd-exec", Shell: "cmd", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Stdout), "cmd-exec") {
		t.Fatalf("cmd stdout = %q stderr = %q", res.Stdout, res.Stderr)
	}
}
