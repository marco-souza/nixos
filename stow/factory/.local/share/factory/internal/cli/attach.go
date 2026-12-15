package cli

import (
	"github.com/spf13/cobra"

	"github.com/marco-souza/nixos/stow/factory/internal/app"
	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

func newAttachCmd() *cobra.Command {
	var tty bool
	cmd := &cobra.Command{
		Use:     "attach <id> [<window>] [--tty]",
		Short:   "Take over an agent's session (default: the latest, not a subagent); quit to hand it back",
		Example: "  factory attach " + example + " builder-general-2",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			repo, err := repoOf(cmd)
			if err != nil {
				return err
			}
			d, err := depsFor(repo, false)
			if err != nil {
				return err
			}
			d.Log = func(line string) { cmd.Println(line) }
			window := ""
			if len(args) == 2 {
				window = args[1]
			}
			res, err := app.Attach(ctxOf(cmd), repo, args[0], window, d, tty)
			if err != nil {
				return err
			}
			switch {
			case res.Settled:
				cmd.Println(app.Ok("settled " + res.Window + ": job resumes"))
			case res.Problem != "":
				// `!` marks a line the relaying agent must pass on.
				cmd.Println(ui.Paint(ui.Yellow, "! "+res.Window+" still fails: "+res.Problem))
			default:
				cmd.Println(app.Ok("detached from " + res.Window))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&tty, "tty", false, "open the session in this terminal, even when the job runs in rex")
	return cmd
}
