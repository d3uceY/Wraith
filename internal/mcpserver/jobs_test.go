package mcpserver

import (
	"strings"
	"testing"
	"time"
)

func waitForJobExit(t *testing.T, tools *Tools, id string, timeout time.Duration) jobStatusResult {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var status jobStatusResult
	for time.Now().Before(deadline) {
		res, err := call(tools.handleJobStatus, map[string]any{
			"job_id":     id,
			"wait_ms":    1000,
			"tail_lines": 5,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError {
			t.Fatalf("status: %s", textContent(res))
		}
		status = res.StructuredContent.(jobStatusResult)
		if !status.Running {
			return status
		}
	}
	t.Fatalf("job %s did not finish: %+v", id, status)
	return status
}

func TestJobToolsLifecycle(t *testing.T) {
	tools := newTestTools(t)
	sh, command := testJobCommand()
	res, err := call(tools.handleJobStart, map[string]any{"command": command, "shell": sh})
	if err != nil || res.IsError {
		t.Fatalf("start: %v %v", err, textContent(res))
	}
	started := res.StructuredContent.(jobResult)
	if started.JobID == "" || started.Kind != "job" || started.PID == 0 || !started.Running {
		t.Fatalf("start = %+v", started)
	}
	if !strings.Contains(textContent(res), started.JobID) {
		t.Fatalf("start text = %q", textContent(res))
	}

	status := waitForJobExit(t, tools, started.JobID, 15*time.Second)
	if status.ExitCode == nil || *status.ExitCode != 0 {
		t.Fatalf("exit = %v", status.ExitCode)
	}
	if !strings.Contains(status.StdoutTail, "job-end") || !strings.Contains(status.StdoutTail, "job-out") {
		t.Fatalf("stdout tail = %q", status.StdoutTail)
	}
	if status.StdoutBytes == 0 || status.StderrBytes != 0 {
		t.Fatalf("byte counts = %d/%d", status.StdoutBytes, status.StderrBytes)
	}

	res, err = call(tools.handleJobList, nil)
	if err != nil || res.IsError {
		t.Fatalf("list: %v %v", err, textContent(res))
	}
	list := res.StructuredContent.(jobListResult)
	if len(list.Jobs) != 1 || list.Jobs[0].ID != started.JobID || list.Jobs[0].Running {
		t.Fatalf("jobs = %+v", list.Jobs)
	}

	// terminal_list sees jobs and marks their kind.
	res, err = call(tools.handleList, nil)
	if err != nil || res.IsError {
		t.Fatalf("list sessions: %v %v", err, textContent(res))
	}
	sessions := res.StructuredContent.(listResult).Sessions
	if len(sessions) != 1 || sessions[0].ID != started.JobID || sessions[0].Kind != "job" {
		t.Fatalf("terminal_list jobs = %+v", sessions)
	}

	// A job id is a session id for read and close.
	res, err = call(tools.handleRead, map[string]any{"session_id": started.JobID, "wait_ms": 0})
	if err != nil || res.IsError {
		t.Fatalf("read job: %v %v", err, textContent(res))
	}
	out := res.StructuredContent.(readResult)
	if !strings.Contains(out.Stdout.Text, "job-end") {
		t.Fatalf("job read = %+v", out.Stdout)
	}

	res, err = call(tools.handleClose, map[string]any{"session_id": started.JobID, "force": true})
	if err != nil || res.IsError {
		t.Fatalf("close job: %v %v", err, textContent(res))
	}
	res, err = call(tools.handleJobList, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(res.StructuredContent.(jobListResult).Jobs); got != 0 {
		t.Fatalf("jobs after close = %d", got)
	}
}

func TestJobToolsCancel(t *testing.T) {
	tools := newTestTools(t)
	sh, command := testLongJobCommand()
	res, err := call(tools.handleJobStart, map[string]any{"command": command, "shell": sh})
	if err != nil || res.IsError {
		t.Fatalf("start: %v %v", err, textContent(res))
	}
	started := res.StructuredContent.(jobResult)

	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err = call(tools.handleJobStatus, map[string]any{"job_id": started.JobID, "tail_lines": 5})
		if err != nil || res.IsError {
			t.Fatalf("status: %v %v", err, textContent(res))
		}
		if strings.Contains(res.StructuredContent.(jobStatusResult).StdoutTail, "job-ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job never produced output")
		}
		time.Sleep(100 * time.Millisecond)
	}

	res, err = call(tools.handleJobCancel, map[string]any{"job_id": started.JobID, "force": true})
	if err != nil || res.IsError {
		t.Fatalf("cancel: %v %v", err, textContent(res))
	}
	cancelled := res.StructuredContent.(jobStatusResult)
	if cancelled.Running {
		t.Fatal("job still running after cancel")
	}
	if !strings.Contains(cancelled.StdoutTail, "job-ready") {
		t.Fatalf("final tail = %q", cancelled.StdoutTail)
	}

	res, err = call(tools.handleJobList, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(res.StructuredContent.(jobListResult).Jobs); got != 1 {
		t.Fatalf("cancelled job should stay readable, jobs = %d", got)
	}
	if _, err := call(tools.handleClose, map[string]any{"session_id": started.JobID, "force": true}); err != nil {
		t.Fatal(err)
	}
}

func TestJobToolsStatusTailLines(t *testing.T) {
	tools := newTestTools(t)
	sh, command := testJobCommand()
	res, err := call(tools.handleJobStart, map[string]any{"command": command, "shell": sh})
	if err != nil || res.IsError {
		t.Fatalf("start: %v %v", err, textContent(res))
	}
	started := res.StructuredContent.(jobResult)
	status := waitForJobExit(t, tools, started.JobID, 15*time.Second)
	if status.StdoutTail == "" {
		t.Fatal("missing default tail")
	}
	res, err = call(tools.handleJobStatus, map[string]any{"job_id": started.JobID, "tail_lines": 0})
	if err != nil || res.IsError {
		t.Fatalf("status: %v %v", err, textContent(res))
	}
	if got := res.StructuredContent.(jobStatusResult).StdoutTail; got != "" {
		t.Fatalf("tail with tail_lines=0 = %q", got)
	}
	if _, err := call(tools.handleClose, map[string]any{"session_id": started.JobID, "force": true}); err != nil {
		t.Fatal(err)
	}
}

func TestJobToolsScript(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleJobStart, map[string]any{"script": "echo job-script", "shell": "auto"})
	if err != nil || res.IsError {
		t.Fatalf("start: %v %v", err, textContent(res))
	}
	started := res.StructuredContent.(jobResult)
	status := waitForJobExit(t, tools, started.JobID, 15*time.Second)
	if !strings.Contains(status.StdoutTail, "job-script") {
		t.Fatalf("stdout tail = %q stderr = %q", status.StdoutTail, status.StderrTail)
	}
	if _, err := call(tools.handleClose, map[string]any{"session_id": started.JobID, "force": true}); err != nil {
		t.Fatal(err)
	}
}

func TestJobToolsWaitingForInput(t *testing.T) {
	tools := newTestTools(t)
	sh, command := testPromptJobCommand()
	res, err := call(tools.handleJobStart, map[string]any{"command": command, "shell": sh})
	if err != nil || res.IsError {
		t.Fatalf("start: %v %v", err, textContent(res))
	}
	started := res.StructuredContent.(jobResult)
	defer call(tools.handleClose, map[string]any{"session_id": started.JobID, "force": true})

	deadline := time.Now().Add(10 * time.Second)
	var status jobStatusResult
	for time.Now().Before(deadline) {
		res, err = call(tools.handleJobStatus, map[string]any{
			"job_id":        started.JobID,
			"input_idle_ms": 300,
			"tail_lines":    5,
		})
		if err != nil || res.IsError {
			t.Fatalf("status: %v %v", err, textContent(res))
		}
		status = res.StructuredContent.(jobStatusResult)
		if status.WaitingForInput {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !status.WaitingForInput {
		t.Fatalf("job prompt not detected: %+v", status)
	}
	if !strings.Contains(status.Prompt, "Password") {
		t.Fatalf("prompt = %q", status.Prompt)
	}
	if !status.Running {
		t.Fatal("the job should still be running while it waits for input")
	}
}
func TestJobToolsValidation(t *testing.T) {
	tools := newTestTools(t)
	cases := []map[string]any{
		{},
		{"command": "echo hi", "script": "echo hi"},
		{"command": "echo hi", "stdin": "a", "stdin_base64": "YQ=="},
		{"command": "echo hi", "shell": "not-a-shell"},
	}
	for _, args := range cases {
		res, err := call(tools.handleJobStart, args)
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("expected a tool error for %v", args)
		}
	}
	res, err := call(tools.handleJobStatus, map[string]any{"job_id": "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected an unknown job status to fail")
	}
	res, err = call(tools.handleJobCancel, map[string]any{"job_id": "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected an unknown job cancel to fail")
	}
	res, err = call(tools.handleJobStart, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	_ = res
}
