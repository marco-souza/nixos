mcd() {
  mkdir "$1"
  cd "$1" || exit
}

# kill by name
ak() {
  pkill -9 -ix "$1"
}

# Workon (rex)
workon() {
  destination="$PWD/$1"

  if [ ! -d "$destination" ]; then
    # Do not exists, set up a new project
    mkdir "$destination"

    # set up git
    cd "$destination" && git init && cd - || exit
  fi

  mise trust "$destination"

  rex window new "$(basename "$destination")" -c "$destination"
}

# Git
mug() {
  gl && gco "$1" && gl && gco - && gm -Xours "$1"
}

rug() {
  gl && gco "$1" && gl && gco - && grb "$1"
}

# Homelab functions
lab() {
  ssh marco@"${1:-homelab}"
}

# rex new session
# @params/2 marco ./w/my/project
rns() {
  local session_id

  session_id=$(rex session new "$1" -c "$2" --window "${3:-zsh}" -- "${3:-zsh}") || return
  rex window focus 1 -s "$session_id"
}
