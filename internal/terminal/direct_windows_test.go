//go:build windows

package terminal

func directEchoCommand() []string { return []string{"cmd", "/c", "echo", "direct-exec"} }
