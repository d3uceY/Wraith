//go:build !windows

package terminal

func directEchoCommand() []string { return []string{"sh", "-c", "printf direct-exec"} }
