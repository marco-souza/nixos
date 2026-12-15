mcd() {
  mkdir "$1"
  cd "$1" || exit
}

# kill
tid() {
  pgrep -axi "$1" | grep -v 0:00.00 | awk '{ print $1 }' | uniq
}

ak() {
  id=$(tid "$1")
  kill -9 "$id"
}

# Workon (rex)
workon() {
  destination=$1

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

# rex work on
rwo() {
  rex window new --focus -c "$1" -- "${2:-zsh}"
}

# rex new session
# @params/2 marco ./w/my/project
rns() {
  local session_id

  session_id=$(rex session new "$1" -c "$2" --window "${3:-zsh}" -- "${3:-zsh}") || return
  rex window focus 1 -s "$session_id"
}
