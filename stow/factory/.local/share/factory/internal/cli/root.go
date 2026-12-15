// Package cli holds the cobra commands: parse flags, call the app, print.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

// ErrReported means the error was already printed: exit 1 without printing.
var ErrReported = errors.New("reported")

// Execute runs the CLI and returns the process exit code.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	root := newRoot(stdout, stderr)
	root.SetArgs(args)
	if err := root.ExecuteContext(ctx); err != nil {
		if !errors.Is(err, ErrReported) {
			_, _ = fmt.Fprintln(stderr, ui.PaintTo(stderr, ui.Red, "factory: "+err.Error()))
		}
		return 1
	}
	return 0
}

func newRoot(stdout, stderr io.Writer) *cobra.Command {
	// Help lists the commands in the order they are used, not A to Z.
	cobra.EnableCommandSorting = false
	root := &cobra.Command{
		Use:           "factory",
		Short:         "Turn a feature request into a reviewed pull request",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().String("repo", "", "the repo to work on (default: the current one)")
	root.AddCommand(
		newNewCmd(), newAnswerCmd(), newStatusCmd(), newLogsCmd(), newApproveCmd(), newFeedbackCmd(),
		newUnblockCmd(), newAttachCmd(), newSpawnCmd(), newRunCmd(), newDiscardCmd(), newDashboardCmd(), newTailCmd(),
	)
	return root
}
