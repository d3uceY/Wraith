package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecTextFormat(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleExec, map[string]any{"command": "echo text-mode", "format": "text"})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("text format returned structured content: %#v", res.StructuredContent)
	}
	text := textContent(res)
	if !strings.Contains(text, "text-mode") {
		t.Fatalf("text = %q", text)
	}
	if strings.Contains(text, "$ echo") || strings.Contains(text, "stdout:") {
		t.Fatalf("text format leaked JSON-style scaffolding: %q", text)
	}
}

func TestExecTextFormatFailure(t *testing.T) {
	sh, command := testFailCommand()
	tools := newTestTools(t)
	res, err := call(tools.handleExec, map[string]any{"command": command, "shell": sh, "format": "text"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("a non-zero exit must not be a tool error: %s", textContent(res))
	}
	text := textContent(res)
	if !strings.Contains(text, "out-before-fail") || !strings.Contains(text, "--- exit 7 ---") {
		t.Fatalf("text = %q", text)
	}
}

func TestExecTextFormatStderr(t *testing.T) {
	sh, command := testBothStreamsCommand()
	tools := newTestTools(t)
	res, err := call(tools.handleExec, map[string]any{"command": command, "shell": sh, "format": "text"})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	text := textContent(res)
	if !strings.Contains(text, "out-tool") || !strings.Contains(text, "--- stderr ---") || !strings.Contains(text, "err-tool") {
		t.Fatalf("text = %q", text)
	}
}

func TestExecEchoCommand(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleExec, map[string]any{"command": "echo no-echo", "echo_command": false})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	out := res.StructuredContent.(execResult)
	if out.Command != "" {
		t.Fatalf("command = %q", out.Command)
	}
	if strings.Contains(textContent(res), "$ echo no-echo") {
		t.Fatalf("summary echoed the command: %q", textContent(res))
	}

	res, err = call(tools.handleExec, map[string]any{"command": "echo with-echo"})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	out = res.StructuredContent.(execResult)
	if out.Command == "" || !strings.Contains(textContent(res), "$ echo with-echo") {
		t.Fatalf("command echo is missing: %+v / %q", out, textContent(res))
	}
}

func TestExecScriptTool(t *testing.T) {
	tools := newTestTools(t)
	res, err := call(tools.handleExec, map[string]any{"script": "echo script-tool", "shell": "auto"})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	out := res.StructuredContent.(execResult)
	if !strings.Contains(out.Command, "script (") {
		t.Fatalf("display = %q", out.Command)
	}
	if !strings.Contains(out.Stdout, "script-tool") {
		t.Fatalf("stdout = %q stderr = %q", out.Stdout, out.Stderr)
	}
}

func TestExecArgumentValidation(t *testing.T) {
	tools := newTestTools(t)
	cases := []map[string]any{
		{},
		{"command": "echo hi", "script": "echo hi"},
		{"command": "echo hi", "format": "xml"},
		{"command": "echo hi", "stdin": "a", "stdin_base64": "YQ=="},
	}
	for _, args := range cases {
		res, err := call(tools.handleExec, args)
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("expected a tool error for %v", args)
		}
	}
}

func TestExecOutputFileJSON(t *testing.T) {
	tools := newTestTools(t)
	target := filepath.Join(t.TempDir(), "out.txt")
	res, err := call(tools.handleExec, map[string]any{
		"command":     "echo json-file-out",
		"output_file": target,
	})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	out := res.StructuredContent.(execResult)
	if out.Stdout != "" || out.StdoutBase64 != "" {
		t.Fatalf("stdout was inlined despite output_file: %+v", out)
	}
	if out.StdoutFile != target || out.StdoutFileBytes == 0 {
		t.Fatalf("file fields = %+v", out)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "json-file-out") {
		t.Fatalf("file = %q", data)
	}
	if strings.Contains(textContent(res), "\nstdout:\n") {
		t.Fatalf("summary inlined the file output: %q", textContent(res))
	}
}

func TestExecOutputFileNotTruncated(t *testing.T) {
	sh, command := testLargeOutputCommand()
	tools := newTestTools(t)
	target := filepath.Join(t.TempDir(), "large.txt")
	res, err := call(tools.handleExec, map[string]any{
		"command":          command,
		"shell":            sh,
		"output_file":      target,
		"max_output_bytes": 1024,
		"timeout_ms":       60000,
	})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	out := res.StructuredContent.(execResult)
	if out.StdoutTruncated {
		t.Fatal("stdout_truncated must be false when the complete stream went to output_file")
	}
	if out.Stdout != "" {
		t.Fatalf("stdout was inlined: %q", out.Stdout)
	}
	if out.StdoutFileBytes < 100_000 || out.StdoutFileBytes != out.StdoutBytes {
		t.Fatalf("file bytes = %d, total = %d", out.StdoutFileBytes, out.StdoutBytes)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != out.StdoutFileBytes {
		t.Fatalf("file size = %d, reported %d", info.Size(), out.StdoutFileBytes)
	}
}
func TestExecOutputFileSamePathRejected(t *testing.T) {
	tools := newTestTools(t)
	target := filepath.Join(t.TempDir(), "same.txt")
	res, err := call(tools.handleExec, map[string]any{
		"command":     "echo hi",
		"output_file": target,
		"stderr_file": target,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected identical output files to be rejected")
	}
}
