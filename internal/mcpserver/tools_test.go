package mcpserver

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/d3uceY/Wraith/internal/terminal"
)

func newTestTools(t *testing.T) *Tools {
	t.Helper()
	m, err := terminal.NewManager(terminal.Config{Workdir: t.TempDir(), MaxSessions: 2, BufferBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.CloseAll(true) })
	return newTools(m, "test", false, "http://127.0.0.1:7799/mcp")
}

func call(handler func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) (*mcp.CallToolResult, error) {
	return handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "test", Arguments: args}})
}

func TestToolsInfo(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleInfo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("info error: %v", res.Content)
	}
	info, ok := res.StructuredContent.(infoResult)
	if !ok {
		t.Fatalf("structured type = %T", res.StructuredContent)
	}
	if info.Platform.OS == "" || info.Server.Endpoint == "" || info.Guide == "" || info.Workdir == "" {
		t.Fatalf("incomplete info: %+v", info)
	}
	if info.Limits.DefaultFileReadBytes == 0 || info.Limits.MaxFileReadBytes == 0 ||
		info.Limits.DefaultInputIdleMS == 0 || info.Limits.MaxJobTimeoutMS == 0 {
		t.Fatalf("missing limits: %+v", info.Limits)
	}
}

func TestToolsExecAndValidation(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleExec, map[string]any{"command": "echo tool-exec"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("exec error: %v", textContent(res))
	}
	out := res.StructuredContent.(execResult)
	if out.ExitCode == nil || *out.ExitCode != 0 || !strings.Contains(out.Stdout, "tool-exec") {
		t.Fatalf("exec = %+v", out)
	}

	res, err = call(tools.handleExec, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected missing command to be a tool error")
	}

	res, err = call(tools.handleExec, map[string]any{"command": "echo hi", "stdin": "a", "stdin_base64": "YQ=="})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected both stdin forms to be rejected")
	}

	res, err = call(tools.handleExec, map[string]any{"command": "echo hi", "shell": "not-a-shell"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected an unknown shell to be rejected")
	}
}

func TestToolsOpenWriteReadClose(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleOpen, map[string]any{"shell": "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("open error: %v", textContent(res))
	}
	opened := res.StructuredContent.(openResult)
	id := opened.ID
	if id == "" {
		t.Fatal("missing session id")
	}
	res, err = call(tools.handleWrite, map[string]any{"session_id": id, "data": "echo tools-e2e", "newline": true})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("write error: %v", textContent(res))
	}

	var sessionOut string
	var outCur, errCur int64
	for i := 0; i < 20; i++ {
		res, err = call(tools.handleRead, map[string]any{
			"session_id":    id,
			"stdout_cursor": outCur,
			"stderr_cursor": errCur,
			"wait_ms":       250,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError {
			t.Fatalf("read error: %v", textContent(res))
		}
		read := res.StructuredContent.(readResult)
		sessionOut += read.Stdout.Text
		outCur = read.Stdout.Cursor
		errCur = read.Stderr.Cursor
		if strings.Contains(sessionOut, "tools-e2e") {
			break
		}
	}
	if !strings.Contains(sessionOut, "tools-e2e") {
		t.Fatalf("session output = %q", sessionOut)
	}

	res, err = call(tools.handleList, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || len(res.StructuredContent.(listResult).Sessions) != 1 {
		t.Fatalf("list = %+v", res.StructuredContent)
	}

	res, err = call(tools.handleClose, map[string]any{"session_id": id, "force": true})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("close error: %v", textContent(res))
	}
	if !res.StructuredContent.(closeResult).Closed {
		t.Fatal("close did not report closed")
	}

	res, err = call(tools.handleRead, map[string]any{"session_id": id})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected reading a closed session to fail")
	}
}

func TestToolsWriteValidation(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleWrite, map[string]any{"session_id": "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected unknown session error")
	}
	res, err = call(tools.handleWrite, map[string]any{"session_id": "missing", "data": "x", "data_base64": "eA=="})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected both data forms to be rejected")
	}
}

func TestToolsLimitsAndShells(t *testing.T) {
	m, err := terminal.NewManager(terminal.Config{Workdir: t.TempDir(), MaxSessions: 1, BufferBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.CloseAll(true) })
	tools := newTools(m, "test", true, "http://127.0.0.1:1/mcp")

	res, _ := call(tools.handleExec, map[string]any{"command": "echo hi", "timeout_ms": -5, "max_output_bytes": 1})
	if res.IsError {
		t.Fatalf("clamped limits failed: %v", textContent(res))
	}
	if tools.currentEndpoint() == "" {
		t.Fatal("endpoint missing")
	}
	_ = slog.New(slog.NewTextHandler(io.Discard, nil))
}
