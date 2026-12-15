package app

import (
	"context"
	"fmt"

	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

// chooseSpawner turns the config's spawner ("auto", "rex" or "process") into
// the one a new job stores: "rex" or "process". "auto" takes rex when a rex
// server is already running, and process otherwise, also when rex is not
// installed: it never starts a server. "rex" lets rex start one.
func chooseSpawner(ctx context.Context, want string, exec proc.Runner) (string, error) {
	if want == "process" {
		return "process", nil
	}
	argv := []string{"rex", "whoami", "--json"}
	if want == "auto" {
		argv = append(argv, "--autostart=false")
	}
	r, err := exec.Run(ctx, argv, proc.Opts{})
	if err == nil {
		err = proc.Check(argv, r)
	}
	switch {
	case err == nil:
		return "rex", nil
	case want == "rex":
		return "", &machine.CommandError{Msg: fmt.Sprintf("spawner is %q but rex is not reachable: %s", want, ui.Headline(err.Error()))}
	default:
		return "process", nil
	}
}
