package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

func newTestManager(t *testing.T, tweak func(*Config)) *Manager {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Workdir = t.TempDir()
	cfg.ExecTimeout = 10 * time.Second
	if tweak != nil {
		tweak(&cfg)
	}
	m, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.CloseAll(true) })
	return m
}

func TestExecEcho(t *testing.T) {
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{Command: "echo wraith-exec", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("exit = %v", res.ExitCode)
	}
	if !strings.Contains(string(res.Stdout), "wraith-exec") {
		t.Fatalf("stdout = %q stderr = %q", res.Stdout, res.Stderr)
	}
}

func TestExecStderrSeparate(t *testing.T) {
	sh, command := testStderrCommand(t)
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{Command: command, Shell: sh, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Stderr), "wraith-stderr") {
		t.Fatalf("stderr = %q, stdout = %q", res.Stderr, res.Stdout)
	}
	if strings.Contains(string(res.Stdout), "wraith-stderr") {
		t.Fatalf("stderr leaked into stdout: %q", res.Stdout)
	}
}

func TestExecStdin(t *testing.T) {
	sh, command := testStdinCommand(t)
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Command: command,
		Shell:   sh,
		Stdin:   []byte("hello-from-stdin\n"),
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Stdout), "hello-from-stdin") {
		t.Fatalf("stdin not echoed, stdout = %q stderr = %q", res.Stdout, res.Stderr)
	}
}

func TestExecExitCode(t *testing.T) {
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{Command: "exit 7", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 7 {
		t.Fatalf("exit = %v", res.ExitCode)
	}
}

func TestExecTimeout(t *testing.T) {
	sh, command := testTimeoutCommand(t)
	m := newTestManager(t, nil)
	start := time.Now()
	res, err := m.Exec(context.Background(), ExecOptions{Command: command, Shell: sh, Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Fatalf("expected timeout, got %+v", res)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("timeout took too long: %v", time.Since(start))
	}
}

func TestExecInvalidCwd(t *testing.T) {
	m := newTestManager(t, nil)
	if _, err := m.Exec(context.Background(), ExecOptions{Command: "echo hi", Cwd: "definitely-not-a-real-directory"}); err == nil {
		t.Fatal("expected an error for a missing cwd")
	}
}

func TestExecDirect(t *testing.T) {
	parts := directEchoCommand()
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Command: parts[0],
		Args:    parts[1:],
		Shell:   "none",
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "direct-exec") {
		t.Fatalf("direct exec = %+v stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}

func TestOpenDirect(t *testing.T) {
	parts := directEchoCommand()
	m := newTestManager(t, nil)
	ses, err := m.Open(context.Background(), OpenOptions{Command: parts[0], Args: parts[1:]})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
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
		if strings.Contains(out, "direct-exec") || read.Stdout.EOF {
			break
		}
	}
	if !strings.Contains(out, "direct-exec") {
		t.Fatalf("direct open output = %q", out)
	}
}

func TestExecRejectsArgsWithShell(t *testing.T) {
	m := newTestManager(t, nil)
	if _, err := m.Exec(context.Background(), ExecOptions{Command: "echo hi", Args: []string{"x"}}); err == nil {
		t.Fatal("expected args with a shell to be rejected")
	}
}

func TestOpenRejectsArgsWithoutCommand(t *testing.T) {
	m := newTestManager(t, nil)
	if _, err := m.Open(context.Background(), OpenOptions{Args: []string{"x"}}); err == nil {
		t.Fatal("expected args without a command to be rejected")
	}
}

func TestSessionWriteAndReadBothStreams(t *testing.T) {
	sh, command := testSessionBothStreams(t)
	m := newTestManager(t, nil)
	ses, err := m.Open(context.Background(), OpenOptions{Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)

	if _, err := ses.Write(context.Background(), []byte(command+"\n"), false); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(10 * time.Second)
	var stdout, stderr string
	var outCur, errCur int64
	for time.Now().Before(deadline) {
		read, err := ses.Read(context.Background(), "both", outCur, errCur, 250*time.Millisecond, 64*1024)
		if err != nil {
			t.Fatal(err)
		}
		stdout += string(read.Stdout.Data)
		stderr += string(read.Stderr.Data)
		outCur = read.Stdout.Next
		errCur = read.Stderr.Next
		if strings.Contains(stdout, "session-out") && strings.Contains(stderr, "session-err") {
			break
		}
	}
	if !strings.Contains(stdout, "session-out") {
		t.Fatalf("stdout missing: %q (stderr %q)", stdout, stderr)
	}
	if !strings.Contains(stderr, "session-err") {
		t.Fatalf("stderr missing: %q (stdout %q)", stderr, stdout)
	}
}

func TestSweepClosesIdleSession(t *testing.T) {
	m := newTestManager(t, func(c *Config) {
		c.IdleTimeout = 10 * time.Millisecond
		c.ExitedTTL = 10 * time.Millisecond
	})
	sh, _ := testSessionBothStreams(t)
	if _, err := m.Open(context.Background(), OpenOptions{Shell: sh}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	m.sweep()
	if got := m.Count(); got != 0 {
		t.Fatalf("idle session survived sweep: %d", got)
	}
}

func TestSessionLimit(t *testing.T) {
	m := newTestManager(t, func(c *Config) { c.MaxSessions = 1 })
	sh, _ := testSessionBothStreams(t)
	first, err := m.Open(context.Background(), OpenOptions{Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open(context.Background(), OpenOptions{Shell: sh}); err == nil {
		t.Fatal("expected the second open to hit the session limit")
	}
	m.Close(first.ID, true, 0)
}

func TestSessionCloseAll(t *testing.T) {
	m := newTestManager(t, nil)
	sh, _ := testSessionBothStreams(t)
	if _, err := m.Open(context.Background(), OpenOptions{Shell: sh}); err != nil {
		t.Fatal(err)
	}
	m.CloseAll(true)
	if got := m.Count(); got != 0 {
		t.Fatalf("count after CloseAll = %d", got)
	}
}

func TestListAndGet(t *testing.T) {
	m := newTestManager(t, nil)
	sh, _ := testSessionBothStreams(t)
	ses, err := m.Open(context.Background(), OpenOptions{Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	list := m.List()
	if len(list) != 1 || list[0].ID != ses.ID || !list[0].Running {
		t.Fatalf("list = %+v", list)
	}
	if _, err := m.Get(ses.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("nope"); err == nil {
		t.Fatal("expected unknown session error")
	}
}
