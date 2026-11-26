// Package cmd contains the wraith command line.
package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// ExitError asks main to exit with a child process's status without printing
// another error over the child's own output.
type ExitError struct{ Code int }

func (e *ExitError) Error() string {
	return fmt.Sprintf("command exited with status %d", e.Code)
}

// Execute runs the root command.
func Execute() error {
	return newRootCmd().Execute()
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "wraith",
		Short: "A terminal for AI agents, served over MCP",
		Long: "Wraith gives an agent a real terminal on this machine.\n\n" +
			"It speaks MCP over streamable HTTP (there is no legacy SSE endpoint), runs commands " +
			"with the user's permissions, and keeps stdout and stderr separate. The same binary " +
			"runs in the foreground or lives in the system tray.",
		Example: "  wraith serve\n" +
			"  wraith serve --tray\n" +
			"  wraith tray --workdir ~/code/project\n" +
			"  wraith run -- go test ./...\n" +
			"  wraith info --json",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	root.AddCommand(
		newServeCmd(),
		newTrayCmd(),
		newRunCmd(),
		newInfoCmd(),
		newVersionCmd(),
	)
	return root
}
