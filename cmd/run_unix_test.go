//go:build !windows

package cmd

func exitCommand() []string { return []string{"sh", "-c", "exit 3"} }
func echoCommand() []string { return []string{"sh", "-c", "printf hello"} }
