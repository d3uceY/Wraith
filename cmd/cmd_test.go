package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := newRootCmd()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errBuf.String(), err
}

func TestVersionCommand(t *testing.T) {
	out, _, err := execute(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "wraith") {
		t.Fatalf("version output = %q", out)
	}
}

func TestVersionJSON(t *testing.T) {
	out, _, err := execute(t, "version", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if got["name"] != "wraith" {
		t.Fatalf("json = %#v", got)
	}
}

func TestVersionShort(t *testing.T) {
	out, _, err := execute(t, "version", "--short")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "commit") || len(strings.Fields(out)) != 1 {
		t.Fatalf("short output = %q", out)
	}
}

func TestInfoJSON(t *testing.T) {
	out, _, err := execute(t, "info", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if got["os"] == "" || got["shell"] == nil {
		t.Fatalf("info = %#v", got)
	}
}

func TestRootHelp(t *testing.T) {
	out, _, err := execute(t)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Usage:") || !strings.Contains(out, "serve") {
		t.Fatalf("help = %q", out)
	}
}

func TestRunExitCode(t *testing.T) {
	args := append([]string{"run", "--"}, exitCommand()...)
	_, _, err := execute(t, args...)
	if err == nil {
		t.Fatal("expected a non-zero exit")
	}
	var exit *ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("error type = %T: %v", err, err)
	}
	if exit.Code != 3 {
		t.Fatalf("exit code = %d", exit.Code)
	}
}

func TestRunOutput(t *testing.T) {
	args := append([]string{"run", "--"}, echoCommand()...)
	out, _, err := execute(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hello") {
		t.Fatalf("output = %q", out)
	}
}

func TestRunBadCwd(t *testing.T) {
	args := append([]string{"run", "--cwd", "definitely-not-real", "--"}, echoCommand()...)
	if _, _, err := execute(t, args...); err == nil {
		t.Fatal("expected a missing cwd error")
	}
}

func TestStatusURL(t *testing.T) {
	if got := statusURL("http://127.0.0.1:7799/mcp", "/mcp"); got != "http://127.0.0.1:7799/" {
		t.Fatalf("statusURL = %q", got)
	}
}

func TestOnOff(t *testing.T) {
	if onOff(true) != "on" || onOff(false) != "off" {
		t.Fatal("onOff is wrong")
	}
}

func TestNewLogger(t *testing.T) {
	if _, err := newLogger("debug"); err != nil {
		t.Fatal(err)
	}
	if _, err := newLogger("loud"); err == nil {
		t.Fatal("expected an invalid level error")
	}
}

func TestResolveDir(t *testing.T) {
	dir := t.TempDir()
	got, err := resolveDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != dir {
		t.Fatalf("resolveDir = %q", got)
	}
}
