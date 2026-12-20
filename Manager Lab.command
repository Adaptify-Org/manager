#!/bin/sh
set -eu
cd "$(dirname "$0")"
# Finder may omit a version manager's Node installation from PATH.
if ! command -v node >/dev/null; then
  for dir in /opt/homebrew/bin /usr/local/bin "$HOME"/.nvm/versions/node/v*/bin; do
    if [ -x "$dir/node" ]; then PATH="$dir:$PATH"; fi
  done
  export PATH
fi
exec ./lab view
