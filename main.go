// Command wraith is a terminal for AI agents, served over MCP.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/d3uceY/Wraith/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		var exit *cmd.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		fmt.Fprintln(os.Stderr, "wraith:", err)
		os.Exit(1)
	}
}
