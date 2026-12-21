#!/bin/sh
set -eu

DATA_DIR="${CADENCE_DATA_DIR:-/data}"

# When started as root (e.g. fresh PaaS/Docker volumes mounted owned by root:root),
# initialize persistent subdirectories, ensure cadence (10001:10001) owns them,
# and immediately drop privileges before exec'ing Cadence so the server and all
# coding agent subprocesses run strictly non-root.
if [ "$(id -u)" = "0" ]; then
  mkdir -p \
    "$DATA_DIR/repos" \
    "$DATA_DIR/tools" \
    "$DATA_DIR/mise/config" \
    "$DATA_DIR/mise/state" \
    "$DATA_DIR/mise/shims" \
    "$DATA_DIR/go" \
    "$DATA_DIR/cache/mise" \
    "$DATA_DIR/cache/go-build" \
    "$DATA_DIR/cache/go-mod" \
    "$DATA_DIR/cache/cargo" \
    "$DATA_DIR/cache/rustup" \
    "$DATA_DIR/cache/uv" \
    "$DATA_DIR/cache/npm" \
    "$DATA_DIR/cache/gemini"

  chown cadence:cadence "$DATA_DIR"
  find "$DATA_DIR" -mindepth 1 -maxdepth 2 ! -name 'lost+found' \( ! -user cadence -o ! -group cadence \) \
    -exec chown -R cadence:cadence {} + 2>/dev/null || chown -R cadence:cadence "$DATA_DIR"

  # Persist Gemini CLI session state on /data so --resume survives container restarts.
  if [ ! -e /home/cadence/.gemini ]; then
    ln -s "$DATA_DIR/cache/gemini" /home/cadence/.gemini
    chown -h cadence:cadence /home/cadence/.gemini
  fi

  export HOME="/home/cadence"
  export USER="cadence"
  exec setpriv --reuid=10001 --regid=10001 --init-groups -- /usr/local/bin/cadence "$@"
fi

exec /usr/local/bin/cadence "$@"
