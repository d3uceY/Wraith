//go:build windows

package cmd

func exitCommand() []string { return []string{"cmd", "/c", "exit", "3"} }
func echoCommand() []string { return []string{"cmd", "/c", "echo", "hello"} }
