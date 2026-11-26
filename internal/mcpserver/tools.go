package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	mcpgo "github.com/mark3labs/mcp-go/server"

	"github.com/d3uceY/Wraith/internal/platform"
	"github.com/d3uceY/Wraith/internal/terminal"
)

const (
	defaultExecTimeoutMS = 30000
	maxExecTimeoutMS     = 600000
	defaultMaxOutput     = 131072
	maxOutputRequest     = 1048576
	defaultReadWaitMS    = 10000
	maxReadWaitMS        = 120000
	defaultReadBytes     = 65536
	defaultWriteTimeout  = 5000
	maxWriteTimeout      = 60000
	defaultGraceMS       = 2000
	maxGraceMS           = 30000

	defaultInputIdleMS = 3000
	maxInputIdleMS     = 120000

	defaultTailLines = 20
	maxTailLines     = 2000
	defaultTailBytes = 8192
	maxTailBytes     = 1 << 20
	maxJobWaitMS     = 120000
	maxJobTimeoutMS  = 24 * 60 * 60 * 1000

	defaultFileReadBytes = 512 << 10
	maxFileReadBytes     = 4 << 20
	maxFileWriteBytes    = 8 << 20
)

// Tools is the terminal surface exposed to MCP clients: inspect the host, run
// one command or script, move files, run background jobs, or drive a persistent
// session through stdin/stdout/stderr.
type Tools struct {
	manager *terminal.Manager
	version string
	auth    bool

	mu       sync.RWMutex
	endpoint string
}

func newTools(manager *terminal.Manager, version string, auth bool, endpoint string) *Tools {
	return &Tools{manager: manager, version: version, auth: auth, endpoint: endpoint}
}

func (t *Tools) setEndpoint(endpoint string) {
	t.mu.Lock()
	t.endpoint = endpoint
	t.mu.Unlock()
}

func (t *Tools) currentEndpoint() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.endpoint
}

// Register adds every tool to the MCP server.
func (t *Tools) Register(s *mcpgo.MCPServer) {
	s.AddTool(mcp.NewTool("terminal_info",
		mcp.WithToolTitle("Inspect this machine"),
		mcp.WithDescription("Report the host operating system, architecture, default shell, available shells, working directory and the limits of this wraith server. Call this once before writing commands so you use the right shell syntax and path separator."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleInfo)

	s.AddTool(mcp.NewTool("terminal_exec",
		mcp.WithToolTitle("Run one command"),
		mcp.WithDescription("Run one command or one multi-line script to completion in a shell and return stdout, stderr and the exit code. Use script for bodies with quotes, $ or here-strings: it runs verbatim, with no quoting layer. format=text returns plain text instead of a JSON wrapper, and output_file streams the complete stdout to a file on the host. Set input_idle_ms to return early when the newest output looks like a prompt. A non-zero exit is a result, not a tool error."),
		mcp.WithString("command", mcp.Description("The command line to run. With a shell (the default) it is written exactly as a shell command, including pipes and redirection. Mutually exclusive with script.")),
		mcp.WithString("script", mcp.Description("A script body run verbatim with the chosen shell. Multi-line bodies, quotes, $ and here-strings need no escaping. The body is written to a temporary file and executed; shell=none is rejected. Mutually exclusive with command.")),
		mcp.WithArray("args", mcp.WithStringItems(), mcp.Description("Arguments for command. Only valid when shell is \"none\".")),
		mcp.WithString("shell", mcp.Description("Shell to use. auto uses the machine default, none executes command directly."), mcp.Enum("auto", "none", "pwsh", "powershell", "cmd", "bash", "zsh", "fish", "sh"), mcp.DefaultString("auto")),
		mcp.WithString("cwd", mcp.Description("Working directory. Relative paths resolve against the server workdir; ~ is expanded.")),
		mcp.WithArray("env", mcp.WithStringItems(), mcp.Description("Extra environment variables as KEY=VALUE entries, layered over the server environment.")),
		mcp.WithString("stdin", mcp.Description("Optional text written to stdin before stdin is closed.")),
		mcp.WithString("stdin_base64", mcp.Description("Optional base64-encoded bytes written to stdin. Mutually exclusive with stdin.")),
		mcp.WithString("format", mcp.Description("json returns structured fields plus a short summary. text returns plain text: stdout as-is, with a trailer only for stderr, a failure or a prompt."), mcp.Enum("json", "text"), mcp.DefaultString("json")),
		mcp.WithBoolean("echo_command", mcp.Description("json format only: include the command in the result. text never echoes it."), mcp.DefaultBool(true)),
		mcp.WithString("output_file", mcp.Description("Write the complete stdout to this path on the host instead of returning it. Parent directories are created; the file is never truncated by max_output_bytes.")),
		mcp.WithString("stderr_file", mcp.Description("Write the complete stderr to this path on the host instead of returning it.")),
		mcp.WithInteger("input_idle_ms", mcp.Description("If the newest output looks like a prompt and nothing new arrives for this long, stop the process tree and return waiting_for_input. 0 disables."), mcp.DefaultNumber(defaultInputIdleMS), mcp.Min(0), mcp.Max(maxInputIdleMS)),
		mcp.WithInteger("timeout_ms", mcp.Description("How long to let the command run before killing it."), mcp.DefaultNumber(defaultExecTimeoutMS), mcp.Min(1), mcp.Max(maxExecTimeoutMS)),
		mcp.WithInteger("max_output_bytes", mcp.Description("Per-stream in-memory output budget. The middle is elided when a stream is larger; output_file is unaffected."), mcp.DefaultNumber(defaultMaxOutput), mcp.Min(1024), mcp.Max(maxOutputRequest)),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(true),
	), t.handleExec)

	s.AddTool(mcp.NewTool("file_read",
		mcp.WithToolTitle("Read a file on the host"),
		mcp.WithDescription("Read a file from the machine wraith runs on and return its bytes as UTF-8 text or base64. Use offset and max_bytes to page through large files: pass the returned next_offset back to continue. This is the way to move data between the wraith host and the agent host."),
		mcp.WithString("path", mcp.Required(), mcp.Description("File path. Relative paths resolve against the server workdir; ~ is expanded.")),
		mcp.WithInteger("offset", mcp.Description("Byte offset to start at. Normally the previous next_offset."), mcp.DefaultNumber(0), mcp.Min(0)),
		mcp.WithInteger("max_bytes", mcp.Description("Maximum bytes to return."), mcp.DefaultNumber(defaultFileReadBytes), mcp.Min(1), mcp.Max(maxFileReadBytes)),
		mcp.WithString("encoding", mcp.Description("auto returns text for valid UTF-8 without NUL bytes, otherwise base64. text rejects binary data. base64 always returns base64."), mcp.Enum("auto", "text", "base64"), mcp.DefaultString("auto")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleFileRead)

	s.AddTool(mcp.NewTool("file_write",
		mcp.WithToolTitle("Write a file on the host"),
		mcp.WithDescription("Write a file on the machine wraith runs on from text or base64. Parent directories are created unless create_dirs=false. Use append=true to add to an existing file instead of replacing it. Returns the number of bytes written and the final size."),
		mcp.WithString("path", mcp.Required(), mcp.Description("File path. Relative paths resolve against the server workdir; ~ is expanded.")),
		mcp.WithString("content", mcp.Description("Text content to write. Mutually exclusive with content_base64.")),
		mcp.WithString("content_base64", mcp.Description("Base64 content to write. Mutually exclusive with content.")),
		mcp.WithBoolean("append", mcp.Description("Append instead of truncating."), mcp.DefaultBool(false)),
		mcp.WithBoolean("create_dirs", mcp.Description("Create missing parent directories."), mcp.DefaultBool(true)),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleFileWrite)

	s.AddTool(mcp.NewTool("job_start",
		mcp.WithToolTitle("Start a background job"),
		mcp.WithDescription("Start a command or multi-line script in the background and return a job id immediately. Use job_status for a tail, terminal_read with the job id as session_id for the full output, and job_cancel to stop it. Prefer this over terminal_exec for anything that can take longer than a minute or should not block the agent."),
		mcp.WithString("command", mcp.Description("The command line to run. Mutually exclusive with script.")),
		mcp.WithString("script", mcp.Description("A script body run verbatim with the chosen shell, with no quoting layer. Mutually exclusive with command.")),
		mcp.WithArray("args", mcp.WithStringItems(), mcp.Description("Arguments for command. Only valid when shell is \"none\".")),
		mcp.WithString("shell", mcp.Description("Shell to use. auto uses the machine default, none executes command directly."), mcp.Enum("auto", "none", "pwsh", "powershell", "cmd", "bash", "zsh", "fish", "sh"), mcp.DefaultString("auto")),
		mcp.WithString("cwd", mcp.Description("Working directory. Relative paths resolve against the server workdir; ~ is expanded.")),
		mcp.WithArray("env", mcp.WithStringItems(), mcp.Description("Extra environment variables as KEY=VALUE entries.")),
		mcp.WithString("stdin", mcp.Description("Optional text written to stdin. stdin stays open unless close_stdin=true.")),
		mcp.WithString("stdin_base64", mcp.Description("Optional base64-encoded stdin. Mutually exclusive with stdin.")),
		mcp.WithBoolean("close_stdin", mcp.Description("Close stdin after writing the optional stdin."), mcp.DefaultBool(false)),
		mcp.WithInteger("timeout_ms", mcp.Description("Stop the job after this long. 0 means no limit."), mcp.DefaultNumber(0), mcp.Min(0), mcp.Max(maxJobTimeoutMS)),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(true),
	), t.handleJobStart)

	s.AddTool(mcp.NewTool("job_status",
		mcp.WithToolTitle("Check a background job"),
		mcp.WithDescription("Report whether a job is running, its exit code, duration and the last lines of stdout and stderr. Set wait_ms to block until the job exits or the wait expires. waiting_for_input is true when the newest output looks like a prompt and the job has been quiet; the prompt text is returned too."),
		mcp.WithString("job_id", mcp.Required(), mcp.Description("Job returned by job_start.")),
		mcp.WithInteger("tail_lines", mcp.Description("Lines of stdout and stderr to return. 0 omits the tails."), mcp.DefaultNumber(defaultTailLines), mcp.Min(0), mcp.Max(maxTailLines)),
		mcp.WithInteger("max_bytes", mcp.Description("Maximum bytes read per stream for the tail."), mcp.DefaultNumber(defaultTailBytes), mcp.Min(1), mcp.Max(maxTailBytes)),
		mcp.WithInteger("input_idle_ms", mcp.Description("How long the newest output must be quiet before a prompt line counts as waiting for input. 0 disables the check."), mcp.DefaultNumber(defaultInputIdleMS), mcp.Min(0), mcp.Max(maxInputIdleMS)),
		mcp.WithInteger("wait_ms", mcp.Description("Wait up to this long for the job to exit."), mcp.DefaultNumber(0), mcp.Min(0), mcp.Max(maxJobWaitMS)),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleJobStatus)

	s.AddTool(mcp.NewTool("job_list",
		mcp.WithToolTitle("List background jobs"),
		mcp.WithDescription("List every background job with its id, command, working directory, running state, exit code and output byte counts. Finished jobs stay listed until terminal_close removes them."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleJobList)

	s.AddTool(mcp.NewTool("job_cancel",
		mcp.WithToolTitle("Stop a background job"),
		mcp.WithDescription("Stop a job and its process tree. The job stays readable afterwards (status, exit code, tail) until terminal_close removes it, so read the final output before closing."),
		mcp.WithString("job_id", mcp.Required(), mcp.Description("Job to stop.")),
		mcp.WithBoolean("force", mcp.Description("Kill immediately instead of asking the process to stop."), mcp.DefaultBool(false)),
		mcp.WithInteger("grace_ms", mcp.Description("How long to wait for a graceful stop before killing."), mcp.DefaultNumber(defaultGraceMS), mcp.Min(0), mcp.Max(maxGraceMS)),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleJobCancel)

	s.AddTool(mcp.NewTool("terminal_open",
		mcp.WithToolTitle("Open a persistent terminal"),
		mcp.WithDescription("Start a persistent shell (or a direct command) and return a session id. Use terminal_write to send stdin and terminal_read to collect stdout and stderr. The shell is line-oriented: end a command with a newline. Prefer terminal_exec for one-shot commands because it is simpler and has no session to clean up; call terminal_close when you are done with a session."),
		mcp.WithString("shell", mcp.Description("Which shell to start when command is empty. auto uses the machine default."), mcp.Enum("auto", "pwsh", "powershell", "cmd", "bash", "zsh", "fish", "sh"), mcp.DefaultString("auto")),
		mcp.WithString("command", mcp.Description("Optional executable to start directly instead of a shell. Its stdout/stderr are captured the same way.")),
		mcp.WithArray("args", mcp.WithStringItems(), mcp.Description("Arguments for command when command is set.")),
		mcp.WithString("cwd", mcp.Description("Working directory. Relative paths resolve against the server workdir; ~ is expanded.")),
		mcp.WithArray("env", mcp.WithStringItems(), mcp.Description("Extra environment variables as KEY=VALUE entries.")),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(true),
	), t.handleOpen)

	s.AddTool(mcp.NewTool("terminal_write",
		mcp.WithToolTitle("Write stdin"),
		mcp.WithDescription("Write bytes to a session's stdin. Set newline=true to submit a shell command line; it is added only when data does not already end in a newline. Set close_stdin=true to send EOF after writing. A blocked write closes stdin and returns an error rather than hanging the tool call."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("Session returned by terminal_open.")),
		mcp.WithString("data", mcp.Description("Text to write.")),
		mcp.WithString("data_base64", mcp.Description("Base64 bytes to write. Mutually exclusive with data.")),
		mcp.WithBoolean("newline", mcp.Description("Append a newline if data does not already end with one."), mcp.DefaultBool(false)),
		mcp.WithBoolean("close_stdin", mcp.Description("Close stdin after writing, sending EOF."), mcp.DefaultBool(false)),
		mcp.WithInteger("timeout_ms", mcp.Description("Maximum time to wait for a blocked stdin write."), mcp.DefaultNumber(defaultWriteTimeout), mcp.Min(1), mcp.Max(maxWriteTimeout)),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleWrite)

	s.AddTool(mcp.NewTool("terminal_read",
		mcp.WithToolTitle("Read stdout and stderr"),
		mcp.WithDescription("Read new bytes from a session's stdout and/or stderr. Cursors are absolute byte offsets: pass the stdout_cursor and stderr_cursor from the previous response to receive only new output. When the process has not produced anything, the call long-polls up to wait_ms. Reads never block forever. Exited sessions remain readable until closed, so always do a final read after the process exits."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("Session returned by terminal_open.")),
		mcp.WithString("streams", mcp.Description("Which streams to read."), mcp.Enum("both", "stdout", "stderr"), mcp.DefaultString("both")),
		mcp.WithInteger("stdout_cursor", mcp.Description("Absolute stdout offset already consumed. Usually the previous stdout_cursor."), mcp.DefaultNumber(0), mcp.Min(0)),
		mcp.WithInteger("stderr_cursor", mcp.Description("Absolute stderr offset already consumed. Usually the previous stderr_cursor."), mcp.DefaultNumber(0), mcp.Min(0)),
		mcp.WithInteger("wait_ms", mcp.Description("Long-poll duration when no data is available yet."), mcp.DefaultNumber(defaultReadWaitMS), mcp.Min(0), mcp.Max(maxReadWaitMS)),
		mcp.WithInteger("max_bytes", mcp.Description("Maximum bytes returned per stream."), mcp.DefaultNumber(defaultReadBytes), mcp.Min(1), mcp.Max(maxOutputRequest)),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleRead)

	s.AddTool(mcp.NewTool("terminal_close",
		mcp.WithToolTitle("Close a session"),
		mcp.WithDescription("Close a session, terminating its process tree. By default it asks the process to stop and kills it after grace_ms; force=true kills immediately. Read any final output before closing: the session is removed afterwards."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("Session to close.")),
		mcp.WithBoolean("force", mcp.Description("Kill immediately instead of asking the process to stop."), mcp.DefaultBool(false)),
		mcp.WithInteger("grace_ms", mcp.Description("How long to wait for a graceful stop before killing."), mcp.DefaultNumber(defaultGraceMS), mcp.Min(0), mcp.Max(maxGraceMS)),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleClose)

	s.AddTool(mcp.NewTool("terminal_list",
		mcp.WithToolTitle("List sessions"),
		mcp.WithDescription("List persistent sessions and background jobs with their ids, kinds, commands, working directories, running state, exit codes and current stream cursors. Exited sessions and finished jobs remain listed until terminal_close removes them."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	), t.handleList)
}

type serverInfo struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	Transport    string `json:"transport"`
	Endpoint     string `json:"endpoint"`
	AuthRequired bool   `json:"auth_required"`
	Protocol     string `json:"protocol"`
}

type limitsInfo struct {
	MaxSessions          int   `json:"max_sessions"`
	StreamBufferBytes    int   `json:"stream_buffer_bytes"`
	ExecTimeoutMS        int64 `json:"default_exec_timeout_ms"`
	MaxExecTimeoutMS     int64 `json:"max_exec_timeout_ms"`
	DefaultReadWaitMS    int64 `json:"default_read_wait_ms"`
	MaxReadWaitMS        int64 `json:"max_read_wait_ms"`
	MaxOutputBytes       int   `json:"max_output_bytes"`
	DefaultInputIdleMS   int64 `json:"default_input_idle_ms"`
	MaxInputIdleMS       int64 `json:"max_input_idle_ms"`
	MaxJobWaitMS         int64 `json:"max_job_wait_ms"`
	MaxJobTimeoutMS      int64 `json:"max_job_timeout_ms"`
	DefaultFileReadBytes int   `json:"default_file_read_bytes"`
	MaxFileReadBytes     int   `json:"max_file_read_bytes"`
	MaxFileWriteBytes    int   `json:"max_file_write_bytes"`
}

type infoResult struct {
	Server   serverInfo    `json:"server"`
	Platform platform.Info `json:"platform"`
	Limits   limitsInfo    `json:"limits"`
	Sessions int           `json:"sessions"`
	Jobs     int           `json:"jobs"`
	Workdir  string        `json:"workdir"`
	Guide    string        `json:"guide"`
}

func (t *Tools) handleInfo(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	cfg := t.manager.Config()
	p := platform.Detect(cfg.Workdir)
	res := infoResult{
		Server: serverInfo{
			Name:         "wraith",
			Version:      t.version,
			Transport:    "streamable-http",
			Endpoint:     t.currentEndpoint(),
			AuthRequired: t.auth,
			Protocol:     "MCP",
		},
		Platform: p,
		Limits: limitsInfo{
			MaxSessions:          cfg.MaxSessions,
			StreamBufferBytes:    cfg.BufferBytes,
			ExecTimeoutMS:        cfg.ExecTimeout.Milliseconds(),
			MaxExecTimeoutMS:     maxExecTimeoutMS,
			DefaultReadWaitMS:    defaultReadWaitMS,
			MaxReadWaitMS:        maxReadWaitMS,
			MaxOutputBytes:       maxOutputRequest,
			DefaultInputIdleMS:   defaultInputIdleMS,
			MaxInputIdleMS:       maxInputIdleMS,
			MaxJobWaitMS:         maxJobWaitMS,
			MaxJobTimeoutMS:      maxJobTimeoutMS,
			DefaultFileReadBytes: defaultFileReadBytes,
			MaxFileReadBytes:     maxFileReadBytes,
			MaxFileWriteBytes:    maxFileWriteBytes,
		},
		Sessions: t.manager.SessionCount(),
		Jobs:     t.manager.JobCount(),
		Workdir:  cfg.Workdir,
		Guide: "Use terminal_exec for one-shot commands; format=text returns plain output and output_file writes the full stream to a host file. Use file_read and file_write to move files between hosts. For long work use job_start, then job_status or job_cancel; a job id also works with terminal_read and terminal_close. For interactive work use terminal_open, then terminal_write (newline=true submits a line), then terminal_read with the returned cursors. stdout and stderr are separate streams. Commands run as " +
			p.User + " in " + cfg.Workdir + ".",
	}
	text := fmt.Sprintf("wraith %s on %s (%s/%s)\nshell: %s (%s)\nworkdir: %s\nendpoint: %s\nsessions: %d/%d · jobs: %d\n\n%s",
		t.version, p.Name, p.OS, p.Arch, p.Shell.Kind, p.Shell.Path, cfg.Workdir, res.Server.Endpoint, res.Sessions, cfg.MaxSessions, res.Jobs, res.Guide)
	return mcp.NewToolResultStructured(res, text), nil
}

type openResult struct {
	terminal.SessionInfo
}

func (t *Tools) handleOpen(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ses, err := t.manager.Open(ctx, terminal.OpenOptions{
		Command: req.GetString("command", ""),
		Args:    req.GetStringSlice("args", nil),
		Shell:   req.GetString("shell", "auto"),
		Cwd:     req.GetString("cwd", ""),
		Env:     req.GetStringSlice("env", nil),
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	info := ses.Info()
	out := openResult{SessionInfo: info}
	text := fmt.Sprintf("session %s started: %s (pid %d)\ncwd: %s\nUse terminal_write with newline=true to run a line, then terminal_read with the returned cursors.", info.ID, info.Command, info.PID, info.Dir)
	return mcp.NewToolResultStructured(out, text), nil
}

type writeResult struct {
	SessionID    string `json:"session_id"`
	BytesWritten int    `json:"bytes_written"`
	StdinOpen    bool   `json:"stdin_open"`
}

func (t *Tools) handleWrite(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, errRes := requireString(req, "session_id")
	if errRes != nil {
		return errRes, nil
	}
	data, err := decodeInput(req, "data", "data_base64")
	if errRes := inputError(err); errRes != nil {
		return errRes, nil
	}
	newline := req.GetBool("newline", false)
	closeStdin := req.GetBool("close_stdin", false)
	if len(data) == 0 && !closeStdin {
		return mcp.NewToolResultError("provide data, data_base64, or close_stdin=true"), nil
	}
	if newline && len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) && !bytes.HasSuffix(data, []byte("\r")) {
		data = append(data, '\n')
	}
	timeout := req.GetInt("timeout_ms", defaultWriteTimeout)
	if timeout < 1 {
		timeout = 1
	}
	if timeout > maxWriteTimeout {
		timeout = maxWriteTimeout
	}
	ses, err := t.manager.Get(id)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	writeCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	n, err := ses.Write(writeCtx, data, closeStdin)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	info := ses.Info()
	out := writeResult{SessionID: id, BytesWritten: n, StdinOpen: info.StdinOpen}
	text := fmt.Sprintf("wrote %d bytes to %s stdin; stdin_open=%v", n, id, info.StdinOpen)
	return mcp.NewToolResultStructured(out, text), nil
}

type streamResult struct {
	Text     string `json:"text"`
	Base64   string `json:"base64,omitempty"`
	Encoding string `json:"encoding"`
	Cursor   int64  `json:"cursor"`
	Bytes    int    `json:"bytes"`
	Dropped  int64  `json:"dropped"`
	Total    int64  `json:"total"`
	EOF      bool   `json:"eof"`
	TimedOut bool   `json:"timed_out"`
	Adjusted bool   `json:"cursor_adjusted"`
	Pending  bool   `json:"pending,omitempty"`
}

type readResult struct {
	SessionID string       `json:"session_id"`
	Stdout    streamResult `json:"stdout"`
	Stderr    streamResult `json:"stderr"`
	Running   bool         `json:"running"`
	ExitCode  *int         `json:"exit_code"`
}

func (t *Tools) handleRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, errRes := requireString(req, "session_id")
	if errRes != nil {
		return errRes, nil
	}
	streams := req.GetString("streams", "both")
	switch streams {
	case "both", "stdout", "stderr":
	default:
		return mcp.NewToolResultError("streams must be both, stdout or stderr"), nil
	}
	waitMS := req.GetInt("wait_ms", defaultReadWaitMS)
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > maxReadWaitMS {
		waitMS = maxReadWaitMS
	}
	maxBytes := req.GetInt("max_bytes", defaultReadBytes)
	if maxBytes < 1 {
		maxBytes = 1
	}
	if maxBytes > maxOutputRequest {
		maxBytes = maxOutputRequest
	}
	ses, err := t.manager.Get(id)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Duration(waitMS+5000)*time.Millisecond)
	defer cancel()
	read, err := ses.Read(readCtx, streams, int64(req.GetInt("stdout_cursor", 0)), int64(req.GetInt("stderr_cursor", 0)), time.Duration(waitMS)*time.Millisecond, maxBytes)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	out := readResult{
		SessionID: id,
		Stdout:    toStreamResult(read.Stdout, streams == "stderr"),
		Stderr:    toStreamResult(read.Stderr, streams == "stdout"),
		Running:   read.Running,
		ExitCode:  read.ExitCode,
	}
	var b strings.Builder
	fmt.Fprintf(&b, "session %s · running=%v · exit=%s\n", id, read.Running, exitText(read.ExitCode))
	writeReadSection(&b, "stdout", out.Stdout, read.Stdout)
	writeReadSection(&b, "stderr", out.Stderr, read.Stderr)
	return mcp.NewToolResultStructured(out, b.String()), nil
}

type closeResult struct {
	terminal.SessionInfo
	Closed bool `json:"closed"`
}

func (t *Tools) handleClose(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, errRes := requireString(req, "session_id")
	if errRes != nil {
		return errRes, nil
	}
	grace := req.GetInt("grace_ms", defaultGraceMS)
	if grace < 0 {
		grace = 0
	}
	if grace > maxGraceMS {
		grace = maxGraceMS
	}
	info, err := t.manager.Close(id, req.GetBool("force", false), time.Duration(grace)*time.Millisecond)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	out := closeResult{SessionInfo: info, Closed: true}
	text := fmt.Sprintf("session %s closed (exit %s)", id, exitText(info.ExitCode))
	return mcp.NewToolResultStructured(out, text), nil
}

type listResult struct {
	Sessions []terminal.SessionInfo `json:"sessions"`
}

func (t *Tools) handleList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	sessions := t.manager.List()
	if sessions == nil {
		sessions = make([]terminal.SessionInfo, 0)
	}
	out := listResult{Sessions: sessions}
	if len(sessions) == 0 {
		return mcp.NewToolResultStructured(out, "no sessions"), nil
	}
	var b strings.Builder
	for _, s := range sessions {
		fmt.Fprintf(&b, "%s · %s · %s · pid %d · running=%v · exit=%s · cwd=%s\n", s.ID, s.Kind, s.Command, s.PID, s.Running, exitText(s.ExitCode), s.Dir)
	}
	return mcp.NewToolResultStructured(out, b.String()), nil
}

func requireString(req mcp.CallToolRequest, key string) (string, *mcp.CallToolResult) {
	v := strings.TrimSpace(req.GetString(key, ""))
	if v == "" {
		return "", mcp.NewToolResultError(key + " is required")
	}
	return v, nil
}

func inputError(err error) *mcp.CallToolResult {
	if err == nil {
		return nil
	}
	return mcp.NewToolResultError(err.Error())
}

func decodeInput(req mcp.CallToolRequest, textKey, base64Key string) ([]byte, error) {
	text := req.GetString(textKey, "")
	b64 := req.GetString(base64Key, "")
	if text != "" && b64 != "" {
		return nil, fmt.Errorf("provide %s or %s, not both", textKey, base64Key)
	}
	if b64 != "" {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("%s is not valid base64: %w", base64Key, err)
		}
		return data, nil
	}
	return []byte(text), nil
}

func encodeBytes(b []byte) (text, b64, encoding string) {
	if utf8.Valid(b) && !bytes.ContainsRune(b, 0) {
		return string(b), "", "utf8"
	}
	return "", base64.StdEncoding.EncodeToString(b), "base64"
}

func toStreamResult(r terminal.ReadResult, pendingOnly bool) streamResult {
	text, b64, enc := encodeBytes(r.Data)
	res := streamResult{
		Text:     text,
		Base64:   b64,
		Encoding: enc,
		Cursor:   r.Next,
		Bytes:    len(r.Data),
		Dropped:  r.Dropped,
		Total:    r.Total,
		EOF:      r.EOF,
		TimedOut: r.TimedOut,
		Adjusted: r.Adjusted,
	}
	if pendingOnly {
		res.Text = ""
		res.Base64 = ""
		res.Encoding = "utf8"
		res.Bytes = 0
		res.Pending = r.Total > r.Next
	}
	return res
}

func exitValue(code *int) int {
	if code == nil {
		return -1
	}
	return *code
}

func exitText(code *int) string {
	if code == nil {
		return "running"
	}
	return fmt.Sprint(*code)
}

func writeSection(b *strings.Builder, text, b64 string, truncated bool) {
	if b64 != "" {
		fmt.Fprintf(b, "<base64 output, %d encoded chars>\n", len(b64))
	} else if text == "" {
		b.WriteString("(empty)\n")
	} else {
		b.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			b.WriteByte('\n')
		}
	}
	if truncated {
		b.WriteString("[output truncated by wraith]\n")
	}
}

func writeReadSection(b *strings.Builder, name string, view streamResult, raw terminal.ReadResult) {
	if view.Pending {
		fmt.Fprintf(b, "%s: (not read; cursor %d, total %d)\n", name, view.Cursor, view.Total)
		return
	}
	fmt.Fprintf(b, "%s [cursor %d -> %d] (%d bytes", name, raw.Next-int64(view.Bytes), view.Cursor, view.Bytes)
	if view.Dropped > 0 {
		fmt.Fprintf(b, ", %d dropped", view.Dropped)
	}
	b.WriteString("):\n")
	if view.Base64 != "" {
		fmt.Fprintf(b, "<base64 output, %d encoded chars>\n", len(view.Base64))
		return
	}
	if view.Bytes == 0 {
		if raw.TimedOut {
			b.WriteString("(no new output; wait timed out)\n")
		} else if raw.EOF {
			b.WriteString("(end of stream)\n")
		} else {
			b.WriteString("(no new output)\n")
		}
		return
	}
	b.WriteString(view.Text)
	if !strings.HasSuffix(view.Text, "\n") {
		b.WriteByte('\n')
	}
}

// endpointPath normalises the public MCP path.
func endpointPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return "/mcp"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if p == "/" {
		return "/mcp"
	}
	return p
}
