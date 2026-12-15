# Thin wrapper around nixos-rebuild / darwin-rebuild.
# Each machine's hostname equals its flake attribute, so `--flake .`
# picks the right config automatically.

NIX := nix --extra-experimental-features 'nix-command flakes'

.PHONY: switch boot build diff mac update check hardware install

switch: ## Apply this machine's config now
	sudo nixos-rebuild switch --flake .

boot: ## Apply on next boot
	sudo nixos-rebuild boot --flake .

build: ## Build without applying (result -> ./result)
	nixos-rebuild build --flake .

diff: build ## Show what would change vs the running system
	$(NIX) store diff-closures /run/current-system ./result

mac: ## macOS (nix-darwin)
	sudo darwin-rebuild switch --flake .

update: ## Bump all flake inputs (commit flake.lock afterwards)
	$(NIX) flake update

check: ## Validate the whole repo; skips a step when its tool is missing
	bash -n stow.sh
	for f in stow/zsh/.zshrc stow/zsh/.aliases stow/zsh/.utils.sh; do zsh -n $$f || exit 1; done
	git ls-files -z '*.json' | xargs -0 -n1 jq empty
	@command -v claude >/dev/null || { echo "! skip plugin validate: no claude"; exit 0; }; \
	  claude plugin validate stow/claude/.claude/plugins/marco-plugins
	@command -v mise >/dev/null || { echo "! skip factory check: no mise"; exit 0; }; \
	  cd stow/factory/.local/share/factory && mise run check
	@command -v nix >/dev/null || { echo "! skip nix evals and fmt: no nix"; exit 0; }; \
	  $(NIX) flake check --no-build && \
	  $(NIX) eval --raw .#darwinConfigurations.macos.system.drvPath >/dev/null && \
	  $(NIX) fmt -- --check $$(git ls-files '*.nix' ':!:**/hardware-configuration.nix')

install: ## Install the repo's dev dependencies: git hooks and the factory toolchain
	lefthook install
	cd stow/factory/.local/share/factory && mise trust --quiet && mise install

hardware: ## Copy this machine's generated hardware config into hosts/<hostname>
	cp /etc/nixos/hardware-configuration.nix hosts/$$(hostname)/
	git add hosts/$$(hostname)/hardware-configuration.nix
