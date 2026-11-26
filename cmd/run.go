package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func newRunCmd() *cobra.Command {
	var cwd string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "run [flags] -- <command> [args...]",
		Short: "Run a command locally in this terminal",
		Long: "Run a command directly, with this terminal's stdin, stdout and stderr. " +
			"This is the local counterpart to the MCP tools: it is for a person at a shell, " +
			"not for an agent.",
		Example: "  wraith run -- go test ./...\n  wraith run --cwd ./web -- npm run build",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := resolveDir(cwd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			var cancel context.CancelFunc
			if timeout > 0 {
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			child := exec.CommandContext(ctx, args[0], args[1:]...)
			child.Dir = dir
			child.Stdin = cmd.InOrStdin()
			child.Stdout = cmd.OutOrStdout()
			child.Stderr = cmd.ErrOrStderr()
			err = child.Run()
			if err == nil {
				return nil
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("command timed out after %s", timeout)
			}
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code := exit.ExitCode()
				if code <= 0 {
					code = 1
				}
				return &ExitError{Code: code}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "working directory (default: current directory)")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "kill the command after this duration (default: no timeout)")
	return cmd
}

func resolveDir(dir string) (string, error) {
	if dir == "" {
		return os.Getwd()
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if len(dir) == 1 {
			dir = home
		} else {
			dir = filepath.Join(home, dir[2:])
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}
