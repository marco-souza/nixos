package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/marco-souza/nixos/stow/factory/internal/app"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
)

func newSpawnCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "spawn <role> [--] <task…>",
		Short:   "Run a subagent from inside a factory agent; prints its answer",
		Example: `  factory spawn helper -- "Where are requests rate limited today?"`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The run script of every factory agent exports these.
			repo, id, window := os.Getenv("FACTORY_REPO"), os.Getenv("FACTORY_JOB"), os.Getenv("FACTORY_WINDOW")
			if repo == "" || id == "" || window == "" {
				return &machine.CommandError{Msg: "factory spawn runs inside a factory agent"}
			}
			d, err := depsFor(repo, false)
			if err != nil {
				return err
			}
			text, err := app.Spawn(ctxOf(cmd), repo, id, window, args[0], strings.Join(args[1:], " "), d)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
}
