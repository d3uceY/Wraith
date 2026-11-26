package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/d3uceY/Wraith/internal/terminal"
)

type execResult struct {
	Command         string `json:"command,omitempty"`
	Shell           string `json:"shell"`
	Cwd             string `json:"cwd"`
	ExitCode        *int   `json:"exit_code"`
	TimedOut        bool   `json:"timed_out"`
	Canceled        bool   `json:"canceled"`
	WaitingForInput bool   `json:"waiting_for_input,omitempty"`
	Prompt          string `json:"prompt,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
	Stdout          string `json:"stdout"`
	StdoutBase64    string `json:"stdout_base64,omitempty"`
	StdoutEncoding  string `json:"stdout_encoding"`
	StdoutBytes     int64  `json:"stdout_total_bytes"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	Stderr          string `json:"stderr"`
	StderrBase64    string `json:"stderr_base64,omitempty"`
	StderrEncoding  string `json:"stderr_encoding"`
	StderrBytes     int64  `json:"stderr_total_bytes"`
	StderrTruncated bool   `json:"stderr_truncated"`
	StdoutFile      string `json:"stdout_file,omitempty"`
	StdoutFileBytes int64  `json:"stdout_file_bytes,omitempty"`
	StderrFile      string `json:"stderr_file,omitempty"`
	StderrFileBytes int64  `json:"stderr_file_bytes,omitempty"`
	StdoutFileError string `json:"stdout_file_error,omitempty"`
	StderrFileError string `json:"stderr_file_error,omitempty"`
}

func (t *Tools) handleExec(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
	format := strings.ToLower(strings.TrimSpace(req.GetString("format", "json")))
	if format != "json" && format != "text" {
		return mcp.NewToolResultError("format must be json or text"), nil
	}
	timeout := req.GetInt("timeout_ms", defaultExecTimeoutMS)
	if timeout < 1 {
		timeout = 1
	}
	if timeout > maxExecTimeoutMS {
		timeout = maxExecTimeoutMS
	}
	maxOut := req.GetInt("max_output_bytes", defaultMaxOutput)
	if maxOut < 1024 {
		maxOut = 1024
	}
	if maxOut > maxOutputRequest {
		maxOut = maxOutputRequest
	}
	inputIdle := req.GetInt("input_idle_ms", defaultInputIdleMS)
	if inputIdle < 0 {
		inputIdle = 0
	}
	if inputIdle > maxInputIdleMS {
		inputIdle = maxInputIdleMS
	}

	res, err := t.manager.Exec(ctx, terminal.ExecOptions{
		Command:    command,
		Script:     script,
		Args:       req.GetStringSlice("args", nil),
		Shell:      req.GetString("shell", "auto"),
		Cwd:        req.GetString("cwd", ""),
		Env:        req.GetStringSlice("env", nil),
		Stdin:      stdin,
		Timeout:    time.Duration(timeout) * time.Millisecond,
		MaxOutput:  maxOut,
		OutputFile: req.GetString("output_file", ""),
		StderrFile: req.GetString("stderr_file", ""),
		InputIdle:  time.Duration(inputIdle) * time.Millisecond,
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if res.Canceled {
		return mcp.NewToolResultError("command canceled because the server is shutting down"), nil
	}

	out := execResult{
		Shell:           res.Shell,
		Cwd:             res.Cwd,
		ExitCode:        res.ExitCode,
		TimedOut:        res.TimedOut,
		Canceled:        res.Canceled,
		WaitingForInput: res.WaitingForInput,
		Prompt:          res.Prompt,
		DurationMS:      res.Duration.Milliseconds(),
		StdoutEncoding:  "utf8",
		StdoutBytes:     res.StdoutTotal,
		StdoutTruncated: res.StdoutFile == "" && res.StdoutTruncated,
		StderrEncoding:  "utf8",
		StderrBytes:     res.StderrTotal,
		StderrTruncated: res.StderrFile == "" && res.StderrTruncated,
		StdoutFile:      res.StdoutFile,
		StdoutFileBytes: res.StdoutFileBytes,
		StderrFile:      res.StderrFile,
		StderrFileBytes: res.StderrFileBytes,
		StdoutFileError: res.StdoutFileErr,
		StderrFileError: res.StderrFileErr,
	}
	if req.GetBool("echo_command", true) {
		out.Command = res.Command
	}
	// A stream written to a file is not repeated in the result: the whole
	// point is to avoid pulling a large result through the tool call.
	if res.StdoutFile == "" {
		out.Stdout, out.StdoutBase64, out.StdoutEncoding = encodeBytes(res.Stdout)
		out.StdoutTruncated = res.StdoutTruncated
	}
	if res.StderrFile == "" {
		out.Stderr, out.StderrBase64, out.StderrEncoding = encodeBytes(res.Stderr)
		out.StderrTruncated = res.StderrTruncated
	}

	if format == "text" {
		return mcp.NewToolResultText(execText(out)), nil
	}
	return mcp.NewToolResultStructured(out, execSummary(out)), nil
}

// execSummary is the human-readable companion to the JSON result.
func execSummary(out execResult) string {
	var b strings.Builder
	if out.Command != "" {
		fmt.Fprintf(&b, "$ %s\n", out.Command)
	}
	if out.WaitingForInput {
		fmt.Fprintf(&b, "waiting for input: %s\n", out.Prompt)
	}
	if out.TimedOut {
		fmt.Fprintf(&b, "timed out after %dms\n", out.DurationMS)
	} else {
		fmt.Fprintf(&b, "exit %d · %dms\n", exitValue(out.ExitCode), out.DurationMS)
	}
	if out.StdoutFile != "" {
		fmt.Fprintf(&b, "\nstdout file: %s (%d bytes)\n", out.StdoutFile, out.StdoutFileBytes)
		if out.StdoutFileError != "" {
			fmt.Fprintf(&b, "stdout file error: %s\n", out.StdoutFileError)
		}
	} else {
		b.WriteString("\nstdout:\n")
		writeSection(&b, out.Stdout, out.StdoutBase64, out.StdoutTruncated)
	}
	if out.StderrFile != "" {
		fmt.Fprintf(&b, "\nstderr file: %s (%d bytes)\n", out.StderrFile, out.StderrFileBytes)
		if out.StderrFileError != "" {
			fmt.Fprintf(&b, "stderr file error: %s\n", out.StderrFileError)
		}
	} else {
		b.WriteString("\nstderr:\n")
		writeSection(&b, out.Stderr, out.StderrBase64, out.StderrTruncated)
	}
	return b.String()
}

// execText renders format=text: stdout verbatim, with notices only when there
// is something the agent could otherwise miss.
func execText(out execResult) string {
	var b strings.Builder
	switch {
	case out.StdoutFile != "":
		fmt.Fprintf(&b, "stdout -> %s (%d bytes)", out.StdoutFile, out.StdoutFileBytes)
		if out.StdoutFileError != "" {
			fmt.Fprintf(&b, " (write error: %s)", out.StdoutFileError)
		}
	case out.StdoutBase64 != "":
		fmt.Fprintf(&b, "<base64 stdout, %d bytes>\n%s", out.StdoutBytes, out.StdoutBase64)
	default:
		b.WriteString(out.Stdout)
	}
	if out.StderrFile != "" {
		addBlock(&b, fmt.Sprintf("stderr -> %s (%d bytes)", out.StderrFile, out.StderrFileBytes))
		if out.StderrFileError != "" {
			addBlock(&b, "stderr file error: "+out.StderrFileError)
		}
	} else if out.StderrBase64 != "" {
		addBlock(&b, fmt.Sprintf("<base64 stderr, %d bytes>\n%s", out.StderrBytes, out.StderrBase64))
	} else if out.Stderr != "" {
		addBlock(&b, "--- stderr ---\n"+out.Stderr)
	}
	if out.WaitingForInput {
		addBlock(&b, "--- waiting for input ---\n"+out.Prompt)
	}
	if out.TimedOut {
		addBlock(&b, fmt.Sprintf("--- timed out after %dms ---", out.DurationMS))
	} else if out.ExitCode == nil || *out.ExitCode != 0 {
		addBlock(&b, fmt.Sprintf("--- exit %d ---", exitValue(out.ExitCode)))
	}
	if b.Len() == 0 {
		return "(no output)"
	}
	return b.String()
}

func addBlock(b *strings.Builder, s string) {
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(s)
	if !strings.HasSuffix(s, "\n") {
		b.WriteByte('\n')
	}
}
