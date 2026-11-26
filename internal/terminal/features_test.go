package terminal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLastPromptLine(t *testing.T) {
	ansi := string(rune(27))
	cases := []struct {
		line string
		want bool
	}{
		{"Enter passphrase for key '/home/x/.ssh/id_rsa':", true},
		{"Password: ", true},
		{"Username:", true},
		{"PIN:  ", true},
		{"Enter the destination folder: ", true},
		{"Continue? [y/n] ", true},
		{"Are you sure you want to remove it? ", true},
		{"Press any key to continue . . .", true},
		{"Do you want to run this script? [Y] Yes [N] No [A] Yes to All", true},
		{ansi + "[33mPassword:" + ansi + "[0m ", true},
		{"Building project:", false},
		{"compiled 42 files in 1.2s", false},
		{"line-3999-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", false},
		{"", false},
	}
	for _, tc := range cases {
		if _, got := lastPromptLine([]byte(tc.line)); got != tc.want {
			t.Errorf("lastPromptLine(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
	if _, ok := lastPromptLine([]byte(strings.Repeat("x", 400) + " Password:")); ok {
		t.Error("a 400-rune line must not be treated as a prompt")
	}
}

func TestLastLineAndLastLines(t *testing.T) {
	if got := lastLine([]byte(`one
two
three`)); got != "three" {
		t.Fatalf("lastLine = %q", got)
	}
	cr := string(rune(13))
	if got := lastLine([]byte("progress 10%" + cr + "progress 90% ")); got != "progress 90% " {
		t.Fatalf("lastLine with CR = %q", got)
	}
	if got := lastLines([]byte(`a
b
c
`), 2); got != `b
c` {
		t.Fatalf("lastLines = %q", got)
	}
	crlf := string(rune(13)) + string(rune(10))
	if got := lastLines([]byte("a"+crlf+"b"+crlf), 1); got != "b" {
		t.Fatalf("lastLines CRLF = %q", got)
	}
	if got := lastLines([]byte("only"), 5); got != "only" {
		t.Fatalf("lastLines short = %q", got)
	}
}

func TestExecDetectsPrompt(t *testing.T) {
	sh, command := testPromptCommand(t)
	m := newTestManager(t, nil)
	start := time.Now()
	res, err := m.Exec(context.Background(), ExecOptions{
		Command:   command,
		Shell:     sh,
		Timeout:   20 * time.Second,
		InputIdle: 400 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.WaitingForInput {
		t.Fatalf("prompt was not detected: stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}
	if !strings.Contains(res.Prompt, "passphrase") {
		t.Fatalf("prompt = %q", res.Prompt)
	}
	if res.TimedOut {
		t.Fatal("prompt detection reported a timeout")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("prompt detection took %s", elapsed)
	}
}

func TestExecPromptDetectionDisabled(t *testing.T) {
	sh, command := testPromptCommand(t)
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Command: command,
		Shell:   sh,
		Timeout: 1500 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.WaitingForInput {
		t.Fatal("prompt detection must be off when InputIdle is zero")
	}
	if !res.TimedOut {
		t.Fatalf("expected a timeout, got %+v", res)
	}
}

func TestExecSlowCommandIsNotAPrompt(t *testing.T) {
	sh, command := testSlowNotPromptCommand(t)
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Command:   command,
		Shell:     sh,
		Timeout:   20 * time.Second,
		InputIdle: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.WaitingForInput {
		t.Fatalf("quiet-but-busy command was mistaken for a prompt: %q", res.Stdout)
	}
	if res.TimedOut || res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("command did not finish: exit=%v timedOut=%v", res.ExitCode, res.TimedOut)
	}
	if !strings.Contains(string(res.Stdout), "done-building") {
		t.Fatalf("stdout = %q", res.Stdout)
	}
}

func TestExecScript(t *testing.T) {
	sh, body := testScript(t)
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
		t.Fatalf("exit = %v, stderr = %q", res.ExitCode, res.Stderr)
	}
	out := string(res.Stdout)
	if !strings.Contains(out, "hello from a script") || !strings.Contains(out, "dollar stays: $notavar") {
		t.Fatalf("stdout = %q", out)
	}
	if !strings.Contains(string(res.Stderr), "script-stderr") {
		t.Fatalf("stderr = %q", res.Stderr)
	}
	if !strings.Contains(res.Command, "script (") {
		t.Fatalf("script display = %q", res.Command)
	}
}

func TestExecScriptAuto(t *testing.T) {
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Script: `echo script-auto
`,
		Shell:   "auto",
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "script-auto") {
		t.Fatalf("auto script = %+v stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}

func TestExecScriptStdin(t *testing.T) {
	sh, body := testScriptStdin(t)
	m := newTestManager(t, nil)
	res, err := m.Exec(context.Background(), ExecOptions{
		Script:  body,
		Shell:   sh,
		Stdin:   []byte("hello-script" + string(rune(10))),
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Stdout), "script-stdin:hello-script") {
		t.Fatalf("stdout = %q stderr = %q", res.Stdout, res.Stderr)
	}
}

func TestExecScriptValidation(t *testing.T) {
	m := newTestManager(t, nil)
	if _, err := m.Exec(context.Background(), ExecOptions{Script: "echo hi", Command: "echo hi"}); err == nil {
		t.Fatal("expected script plus command to be rejected")
	}
	if _, err := m.Exec(context.Background(), ExecOptions{Script: "echo hi", Shell: "none"}); err == nil {
		t.Fatal("expected script with shell=none to be rejected")
	}
	if _, err := m.Exec(context.Background(), ExecOptions{Script: "echo hi", Args: []string{"x"}}); err == nil {
		t.Fatal("expected args with a script to be rejected")
	}
}

func TestExecWritesFullOutputToFile(t *testing.T) {
	sh, command := testLargeOutputCommand(t)
	m := newTestManager(t, nil)
	dir := t.TempDir()
	target := filepath.Join(dir, "nested", "out.txt")
	res, err := m.Exec(context.Background(), ExecOptions{
		Command:    command,
		Shell:      sh,
		Timeout:    60 * time.Second,
		MaxOutput:  4096,
		OutputFile: target,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.StdoutFile != target {
		t.Fatalf("stdout file = %q, want %q", res.StdoutFile, target)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(data)) != res.StdoutTotal {
		t.Fatalf("file has %d bytes, reported %d", len(data), res.StdoutTotal)
	}
	if res.StdoutFileBytes != int64(len(data)) {
		t.Fatalf("file bytes = %d, file len = %d", res.StdoutFileBytes, len(data))
	}
	if res.StdoutTotal < 100_000 {
		t.Fatalf("expected large output, got %d bytes", res.StdoutTotal)
	}
	if !strings.Contains(string(data), "line-4000-") || !strings.Contains(string(data), "line-1-") {
		t.Fatalf("file content is incomplete")
	}
	if !res.StdoutTruncated {
		t.Fatal("the in-memory capture should be truncated at max_output_bytes")
	}
}

func TestExecWritesStderrFile(t *testing.T) {
	sh, command := testBothStreamsCommand(t)
	m := newTestManager(t, nil)
	dir := t.TempDir()
	outFile := filepath.Join(dir, "out.txt")
	errFile := filepath.Join(dir, "err.txt")
	res, err := m.Exec(context.Background(), ExecOptions{
		Command:    command,
		Shell:      sh,
		Timeout:    20 * time.Second,
		OutputFile: outFile,
		StderrFile: errFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	errOut, err := os.ReadFile(errFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "out-file") {
		t.Fatalf("stdout file = %q", out)
	}
	if !strings.Contains(string(errOut), "err-file") {
		t.Fatalf("stderr file = %q", errOut)
	}
	if string(res.Stderr) == "" {
		t.Fatal("captured stderr should still be available to the caller")
	}
}

func TestExecOutputFileValidation(t *testing.T) {
	m := newTestManager(t, nil)
	dir := t.TempDir()
	if _, err := m.Exec(context.Background(), ExecOptions{Command: "echo hi", OutputFile: dir}); err == nil {
		t.Fatal("expected a directory output_file to be rejected")
	}
	same := filepath.Join(dir, "same.txt")
	if _, err := m.Exec(context.Background(), ExecOptions{Command: "echo hi", OutputFile: same, StderrFile: same}); err == nil {
		t.Fatal("expected identical output_file and stderr_file to be rejected")
	}
}

func TestExecOutputFileRelativeToCwd(t *testing.T) {
	m := newTestManager(t, nil)
	dir := t.TempDir()
	res, err := m.Exec(context.Background(), ExecOptions{
		Command:    "echo relative-out",
		Cwd:        dir,
		OutputFile: filepath.Join("sub", "out.txt"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "sub", "out.txt")
	if res.StdoutFile != want {
		t.Fatalf("stdout file = %q, want %q", res.StdoutFile, want)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "relative-out") {
		t.Fatalf("file = %q", data)
	}
}

func TestExecOutputFileSurvivesStartFailure(t *testing.T) {
	m := newTestManager(t, nil)
	target := filepath.Join(t.TempDir(), "keep.txt")
	if err := os.WriteFile(target, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := m.Exec(context.Background(), ExecOptions{
		Command:    "wraith-no-such-binary",
		Shell:      "none",
		OutputFile: target,
	})
	if err == nil {
		t.Fatal("expected a start failure")
	}
	data, readErr := os.ReadFile(target)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != "keep me" {
		t.Fatalf("output file was truncated by a command that never started: %q", data)
	}
}

func TestResolvePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ResolvePath("~/wraith-note.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(home, "wraith-note.txt") {
		t.Fatalf("home path = %q", got)
	}
	base := t.TempDir()
	got, err = ResolvePath(filepath.Join("sub", "x.txt"), base)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(base, "sub", "x.txt") {
		t.Fatalf("relative path = %q", got)
	}
	if _, err := ResolvePath("", base); err == nil {
		t.Fatal("expected an empty path to be rejected")
	}
}
func TestSessionTailDetectsPrompt(t *testing.T) {
	sh, command := testPromptCommand(t)
	m := newTestManager(t, nil)
	ses, err := m.Open(context.Background(), OpenOptions{Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ses.ID, true, 0)
	if _, err := ses.Write(context.Background(), []byte(command+string(rune(10))), false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var tail TailResult
	for time.Now().Before(deadline) {
		tail = ses.Tail(5, 8192, 300*time.Millisecond)
		if tail.WaitingForInput && strings.Contains(tail.Prompt, "passphrase") {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("session prompt not detected: %+v stderr=%q", tail, tail.Stderr)
}
