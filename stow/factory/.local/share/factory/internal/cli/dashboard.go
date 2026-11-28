package cli

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/marco-souza/nixos/stow/factory/internal/dashboard"
)

func newDashboardCmd() *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:   "dashboard [--port <n>]",
		Short: "Serve the dashboard on localhost",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, err := repoOf(cmd)
			if err != nil {
				return err
			}
			d, err := depsFor(repo, false)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(ctxOf(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return dashboard.Serve(ctx, repo, port, d)
		},
	}
	cmd.Flags().IntVar(&port, "port", 8000, "port to listen on (0 picks a free one)")
	return cmd
}
