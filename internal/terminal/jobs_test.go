package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

func waitFor(t *testing.T, d time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func TestJobLifecycle(t *testing.T) {
	sh, command := testJobCommand(t)
	m := newTestManager(t, nil)
	ses, err := m.StartJob(context.Background(), JobOptions{Command: command, Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	if ses.Kind != KindJob {
		t.Fatalf("kind = %q", ses.Kind)
	}
	if m.JobCount() != 1 || m.Count() != 1 {
		t.Fatalf("jobs=%d count=%d", m.JobCount(), m.Count())
	}
	if _, err := m.Get(ses.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetJob(ses.ID); err != nil {
		t.Fatal(err)
	}
	jobs := m.ListJobs()
	if len(jobs) != 1 || jobs[0].Kind != KindJob {
		t.Fatalf("jobs = %+v", jobs)
	}
	all := m.List()
	if len(all) != 1 || all[0].Kind != KindJob {
		t.Fatalf("list = %+v", all)
	}

	if !waitFor(t, 10*time.Second, func() bool {
		return strings.Contains(ses.Tail(10, 8192, 0).Stdout, "job-done")
	}) {
		t.Fatalf("job output missing: %+v", ses.Tail(10, 8192, 0))
	}
	if !ses.Wait(context.Background(), 10*time.Second) {
		t.Fatal("job did not exit")
	}
	info := ses.Info()
	if info.Running {
		t.Fatal("job still running")
	}
	if info.ExitCode == nil || *info.ExitCode != 0 {
		t.Fatalf("exit = %v", info.ExitCode)
	}
	if tail := ses.Tail(1, 8192, 0); tail.Stdout != "job-done" {
		t.Fatalf("last line = %q", tail.Stdout)
	}
	read, err := ses.Read(context.Background(), "both", 0, 0, 0, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(read.Stdout.Data), "job-start") {
		t.Fatalf("read stdout = %q", read.Stdout.Data)
	}
	if read.Running {
		t.Fatal("read reported running after exit")
	}

	if _, err := m.Close(ses.ID, true, 0); err != nil {
		t.Fatal(err)
	}
	if m.JobCount() != 0 {
		t.Fatalf("jobs after close = %d", m.JobCount())
	}
}

func TestJobCancelKeepsOutputReadable(t *testing.T) {
	sh, command := testLongJobCommand(t)
	m := newTestManager(t, nil)
	ses, err := m.StartJob(context.Background(), JobOptions{Command: command, Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	if !waitFor(t, 10*time.Second, func() bool {
		return strings.Contains(ses.Tail(5, 8192, 0).Stdout, "job-ready")
	}) {
		t.Fatalf("job never printed: %+v", ses.Tail(5, 8192, 0))
	}
	info, err := m.CancelJob(ses.ID, true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if info.Running {
		t.Fatal("cancel did not stop the job")
	}
	if m.JobCount() != 1 {
		t.Fatalf("cancelled job should stay readable, jobs = %d", m.JobCount())
	}
	if tail := ses.Tail(5, 8192, 0); !strings.Contains(tail.Stdout, "job-ready") {
		t.Fatalf("tail after cancel = %+v", tail)
	}
	if _, err := m.CancelJob("missing", true, 0); err == nil {
		t.Fatal("expected an unknown job error")
	}
	if _, err := m.Close(ses.ID, true, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetJob(ses.ID); err == nil {
		t.Fatal("closed job is still registered")
	}
}

func TestJobTimeout(t *testing.T) {
	sh, command := testLongJobCommand(t)
	m := newTestManager(t, nil)
	start := time.Now()
	ses, err := m.StartJob(context.Background(), JobOptions{
		Command: command,
		Shell:   sh,
		Timeout: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	if !ses.Wait(context.Background(), 10*time.Second) {
		t.Fatal("job timeout did not stop the process")
	}
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
		t.Fatalf("job exited before its timeout: %s", elapsed)
	}
	if ses.Info().Running {
		t.Fatal("job still running after timeout")
	}
}

func TestJobIsNotIdleSwept(t *testing.T) {
	m := newTestManager(t, func(c *Config) {
		c.IdleTimeout = 10 * time.Millisecond
		c.ExitedTTL = 10 * time.Millisecond
	})
	sh, command := testLongJobCommand(t)
	ses, err := m.StartJob(context.Background(), JobOptions{Command: command, Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	time.Sleep(50 * time.Millisecond)
	m.sweep()
	if m.JobCount() != 1 {
		t.Fatalf("running job was swept: %d", m.JobCount())
	}
	if !ses.Running() {
		t.Fatal("running job was stopped by the sweeper")
	}
}

func TestExitedJobIsSwept(t *testing.T) {
	m := newTestManager(t, func(c *Config) { c.ExitedTTL = 20 * time.Millisecond })
	sh, command := testJobCommand(t)
	ses, err := m.StartJob(context.Background(), JobOptions{Command: command, Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	if !ses.Wait(context.Background(), 10*time.Second) {
		t.Fatal("job did not exit")
	}
	time.Sleep(50 * time.Millisecond)
	m.sweep()
	if m.JobCount() != 0 {
		t.Fatalf("exited job survived the sweep: %d", m.JobCount())
	}
}

func TestJobSharesSessionLimit(t *testing.T) {
	m := newTestManager(t, func(c *Config) { c.MaxSessions = 1 })
	sh, command := testLongJobCommand(t)
	ses, err := m.StartJob(context.Background(), JobOptions{Command: command, Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	if _, err := m.Open(context.Background(), OpenOptions{Shell: sh}); err == nil {
		t.Fatal("expected the session limit to include jobs")
	}
}

func TestJobScript(t *testing.T) {
	sh, body := testScript(t)
	m := newTestManager(t, nil)
	ses, err := m.StartJob(context.Background(), JobOptions{Script: body, Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	if !ses.Wait(context.Background(), 20*time.Second) {
		t.Fatal("script job did not exit")
	}
	read, err := ses.Read(context.Background(), "both", 0, 0, 0, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(read.Stdout.Data), "hello from a script") {
		t.Fatalf("stdout = %q", read.Stdout.Data)
	}
	if !strings.Contains(string(read.Stderr.Data), "script-stderr") {
		t.Fatalf("stderr = %q", read.Stderr.Data)
	}
	if info := ses.Info(); info.ExitCode == nil || *info.ExitCode != 0 {
		t.Fatalf("exit = %v", info.ExitCode)
	}
}

func TestJobStdin(t *testing.T) {
	sh, body := testScriptStdin(t)
	m := newTestManager(t, nil)
	ses, err := m.StartJob(context.Background(), JobOptions{
		Script:     body,
		Shell:      sh,
		Stdin:      []byte("job-in" + string(rune(10))),
		CloseStdin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	if !ses.Wait(context.Background(), 20*time.Second) {
		t.Fatal("stdin job did not exit")
	}
	read, err := ses.Read(context.Background(), "stdout", 0, 0, 0, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(read.Stdout.Data), "script-stdin:job-in") {
		t.Fatalf("stdout = %q", read.Stdout.Data)
	}
}

func TestJobValidation(t *testing.T) {
	m := newTestManager(t, nil)
	if _, err := m.StartJob(context.Background(), JobOptions{}); err == nil {
		t.Fatal("expected a missing command to be rejected")
	}
	if _, err := m.StartJob(context.Background(), JobOptions{Command: "echo hi", Script: "echo hi"}); err == nil {
		t.Fatal("expected a command with a script to be rejected")
	}
	if _, err := m.StartJob(context.Background(), JobOptions{Command: "echo hi", Shell: "not-a-shell"}); err == nil {
		t.Fatal("expected an unknown shell to be rejected")
	}
}
