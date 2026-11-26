package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/d3uceY/Wraith/internal/terminal"
)

type jobListResult struct {
	Jobs []terminal.SessionInfo `json:"jobs"`
}

type jobResult struct {
	JobID        string    `json:"job_id"`
	Kind         string    `json:"kind"`
	Command      string    `json:"command"`
	Shell        string    `json:"shell"`
	Cwd          string    `json:"cwd"`
	PID          int       `json:"pid"`
	StartedAt    time.Time `json:"started_at"`
	Running      bool      `json:"running"`
	StdoutCursor int64     `json:"stdout_cursor"`
	StderrCursor int64     `json:"stderr_cursor"`
	TimeoutMS    int64     `json:"timeout_ms,omitempty"`
}

type jobStatusResult struct {
	JobID           string     `json:"job_id"`
	Command         string     `json:"command"`
	Shell           string     `json:"shell"`
	Cwd             string     `json:"cwd"`
	Running         bool       `json:"running"`
	ExitCode        *int       `json:"exit_code"`
	StartedAt       time.Time  `json:"started_at"`
	ExitedAt        *time.Time `json:"exited_at,omitempty"`
	DurationMS      int64      `json:"duration_ms"`
	StdoutBytes     int64      `json:"stdout_bytes"`
	StderrBytes     int64      `json:"stderr_bytes"`
	StdoutCursor    int64      `json:"stdout_cursor"`
	StderrCursor    int64      `json:"stderr_cursor"`
	StdoutTail      string     `json:"stdout_tail"`
	StderrTail      string     `json:"stderr_tail"`
	StdoutTruncated bool       `json:"stdout_tail_truncated,omitempty"`
	StderrTruncated bool       `json:"stderr_tail_truncated,omitempty"`
	IdleMS          int64      `json:"idle_ms"`
	WaitingForInput bool       `json:"waiting_for_input"`
	Prompt          string     `json:"prompt,omitempty"`
	StdinOpen       bool       `json:"stdin_open"`
}

func (t *Tools) handleJobStart(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	command := strings.TrimSpace(req.GetString("command", ""))
	script := req.GetString("script", "")
	hasScript := strings.TrimSpace(script) != ""
	switch {
	case command == "" && !hasScript:
		return mcp.NewToolResultError("provide command or script"), nil
	case command != "" && hasScript:
		return mcp.NewToolResultError("provide command or script, not both"), nil
	}
	stdin, err := decodeInput(req, "stdin", "stdin_base64")
	if errRes := inputError(err); errRes != nil {
		return errRes, nil
	}
	timeout := req.GetInt("timeout_ms", 0)
	if timeout < 0 {
		timeout = 0
	}
	if timeout > maxJobTimeoutMS {
		timeout = maxJobTimeoutMS
	}
	ses, err := t.manager.StartJob(ctx, terminal.JobOptions{
		Command:    command,
		Script:     script,
		Args:       req.GetStringSlice("args", nil),
		Shell:      req.GetString("shell", "auto"),
		Cwd:        req.GetString("cwd", ""),
		Env:        req.GetStringSlice("env", nil),
		Stdin:      stdin,
		CloseStdin: req.GetBool("close_stdin", false),
		Timeout:    time.Duration(timeout) * time.Millisecond,
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	info := ses.Info()
	out := jobResult{
		JobID:        info.ID,
		Kind:         info.Kind,
		Command:      info.Command,
		Shell:        info.Shell,
		Cwd:          info.Dir,
		PID:          info.PID,
		StartedAt:    info.Started,
		Running:      info.Running,
		StdoutCursor: info.StdoutCursor,
		StderrCursor: info.StderrCursor,
		TimeoutMS:    int64(timeout),
	}
	text := fmt.Sprintf("job %s started: %s (pid %d, cwd %s)\nPoll with job_status, read full output with terminal_read (session_id=%s), stop with job_cancel.",
		info.ID, info.Command, info.PID, info.Dir, info.ID)
	return mcp.NewToolResultStructured(out, text), nil
}

func (t *Tools) handleJobStatus(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, errRes := requireString(req, "job_id")
	if errRes != nil {
		return errRes, nil
	}
	ses, err := t.manager.GetJob(id)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	waitMS := req.GetInt("wait_ms", 0)
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > maxJobWaitMS {
		waitMS = maxJobWaitMS
	}
	if waitMS > 0 && ses.Running() {
		ses.Wait(ctx, time.Duration(waitMS)*time.Millisecond)
	}
	tailLines := clampInt(req.GetInt("tail_lines", defaultTailLines), 0, maxTailLines)
	maxBytes := clampInt(req.GetInt("max_bytes", defaultTailBytes), 1, maxTailBytes)
	inputIdle := clampInt(req.GetInt("input_idle_ms", defaultInputIdleMS), 0, maxInputIdleMS)

	out := jobStatus(ses, tailLines, maxBytes, inputIdle)
	return mcp.NewToolResultStructured(out, jobStatusText(out, tailLines)), nil
}

func (t *Tools) handleJobList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	jobs := t.manager.ListJobs()
	if jobs == nil {
		jobs = make([]terminal.SessionInfo, 0)
	}
	out := jobListResult{Jobs: jobs}
	if len(jobs) == 0 {
		return mcp.NewToolResultStructured(out, "no jobs"), nil
	}
	var b strings.Builder
	for _, job := range jobs {
		fmt.Fprintf(&b, "%s · %s · pid %d · running=%v · exit=%s · cwd=%s\n",
			job.ID, job.Command, job.PID, job.Running, exitText(job.ExitCode), job.Dir)
	}
	return mcp.NewToolResultStructured(out, b.String()), nil
}

func (t *Tools) handleJobCancel(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, errRes := requireString(req, "job_id")
	if errRes != nil {
		return errRes, nil
	}
	grace := clampInt(req.GetInt("grace_ms", defaultGraceMS), 0, maxGraceMS)
	info, err := t.manager.CancelJob(id, req.GetBool("force", false), time.Duration(grace)*time.Millisecond)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ses, err := t.manager.GetJob(id)
	if err != nil {
		text := fmt.Sprintf("job %s stopped (exit %s)", id, exitText(info.ExitCode))
		return mcp.NewToolResultText(text), nil
	}
	out := jobStatus(ses, defaultTailLines, defaultTailBytes, defaultInputIdleMS)
	text := fmt.Sprintf("job %s stopped (exit %s)\n%s", id, exitText(out.ExitCode), jobStatusTailText(out))
	return mcp.NewToolResultStructured(out, text), nil
}

func jobStatus(ses *terminal.Session, tailLines, maxBytes, inputIdleMS int) jobStatusResult {
	info := ses.Info()
	tail := ses.Tail(tailLines, maxBytes, time.Duration(inputIdleMS)*time.Millisecond)
	duration := time.Since(info.Started)
	if info.ExitedAt != nil {
		duration = info.ExitedAt.Sub(info.Started)
	}
	return jobStatusResult{
		JobID:           info.ID,
		Command:         info.Command,
		Shell:           info.Shell,
		Cwd:             info.Dir,
		Running:         info.Running,
		ExitCode:        info.ExitCode,
		StartedAt:       info.Started,
		ExitedAt:        info.ExitedAt,
		DurationMS:      duration.Milliseconds(),
		StdoutBytes:     info.StdoutBytes,
		StderrBytes:     info.StderrBytes,
		StdoutCursor:    info.StdoutCursor,
		StderrCursor:    info.StderrCursor,
		StdoutTail:      tail.Stdout,
		StderrTail:      tail.Stderr,
		StdoutTruncated: tail.StdoutTruncated,
		StderrTruncated: tail.StderrTruncated,
		IdleMS:          tail.IdleMS,
		WaitingForInput: tail.WaitingForInput,
		Prompt:          tail.Prompt,
		StdinOpen:       info.StdinOpen,
	}
}

func jobStatusText(out jobStatusResult, tailLines int) string {
	head := fmt.Sprintf("job %s · running=%v · exit=%s · %dms · stdout %dB · stderr %dB",
		out.JobID, out.Running, exitText(out.ExitCode), out.DurationMS, out.StdoutBytes, out.StderrBytes)
	if out.WaitingForInput {
		head += "\nwaiting for input: " + out.Prompt
	}
	if tailLines == 0 {
		return head
	}
	return head + "\n" + jobStatusTailText(out)
}

func jobStatusTailText(out jobStatusResult) string {
	var b strings.Builder
	b.WriteString("stdout (tail):\n")
	if out.StdoutTail == "" {
		b.WriteString("(no output)\n")
	} else {
		b.WriteString(out.StdoutTail)
		b.WriteString("\n")
	}
	b.WriteString("stderr (tail):\n")
	if out.StderrTail == "" {
		b.WriteString("(no output)")
	} else {
		b.WriteString(out.StderrTail)
	}
	return b.String()
}

func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
