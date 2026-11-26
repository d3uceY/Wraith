package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/d3uceY/Wraith/internal/platform"
	"github.com/d3uceY/Wraith/internal/version"
)

func newInfoCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "info",
		Short: "Show the platform and shell Wraith will use",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p := platform.Detect("")
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetEscapeHTML(false)
				enc.SetIndent("", "  ")
				return enc.Encode(p)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "wraith %s\n\n", version.Version)
			fmt.Fprintf(out, "OS        %s (%s/%s)\n", p.Name, p.OS, p.Arch)
			if p.Version != "" {
				fmt.Fprintf(out, "Version   %s\n", p.Version)
			}
			fmt.Fprintf(out, "Host      %s\n", p.Hostname)
			fmt.Fprintf(out, "User      %s\n", p.User)
			fmt.Fprintf(out, "Home      %s\n", p.Home)
			fmt.Fprintf(out, "Workdir   %s\n", p.Cwd)
			fmt.Fprintf(out, "Shell     %s (%s)\n", p.Shell.Kind, p.Shell.Path)
			if len(p.Shells) > 0 {
				kinds := make([]string, 0, len(p.Shells))
				for _, s := range p.Shells {
					kinds = append(kinds, string(s.Kind))
				}
				fmt.Fprintf(out, "Shells    %s\n", strings.Join(kinds, ", "))
			}
			fmt.Fprintf(out, "Separator %q  newline %q\n", p.PathSeparator, p.LineEnding)
			if p.Terminal != "" {
				fmt.Fprintf(out, "Terminal  %s\n", p.Terminal)
			}
			if p.WSL {
				fmt.Fprintf(out, "WSL       true %s\n", p.WSLDistro)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print machine-readable JSON")
	return cmd
}
