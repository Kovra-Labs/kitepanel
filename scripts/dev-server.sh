#!/usr/bin/env bash
# Local test server: KitePanel built from this checkout, installed with scripts/install.sh into an
# Ubuntu 24.04 container that runs systemd. Everything works as on a VPS (nginx, PHP, MySQL, Docker,
# website users, cron, terminal, files) without touching this machine.
#
#   scripts/dev-server.sh up       build, start the container and install (first time)
#   scripts/dev-server.sh update   reinstall the last build (data is kept); `make dev-server-update` builds the current code first
#   scripts/dev-server.sh info     panel address and first login
#   scripts/dev-server.sh shell    root shell in the server
#   scripts/dev-server.sh logs     follow the panel and agent logs
#   scripts/dev-server.sh stop|start   pause / resume (data is kept)
#   scripts/dev-server.sh down     delete the server and all its data
#
# Ports on 127.0.0.1 (env overrides): panel KP_DEV_PANEL=34000, websites KP_DEV_HTTP=8080 and
# KP_DEV_HTTPS=8443, database tools KP_DEV_TOOLS=8888.
# Needs Docker. The container is --privileged (systemd and Docker inside it): for local testing only.
set -euo pipefail

NAME="${KP_DEV_NAME:-kitepanel-dev}"
IMAGE="kitepanel-dev-server:24.04"
PANEL="${KP_DEV_PANEL:-34000}"
HTTP="${KP_DEV_HTTP:-8080}"
HTTPS="${KP_DEV_HTTPS:-8443}"
TOOLS="${KP_DEV_TOOLS:-8888}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# sudo often has no Go in its PATH: the machine name tells the same.
ARCH="$(go env GOARCH 2>/dev/null || uname -m | sed 's/^x86_64$/amd64/; s/^aarch64$/arm64/')"
TARBALL="$ROOT/dist-dev/kitepanel_linux_$ARCH.tar.gz"

say() { printf '\033[1;35m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }
exists() { docker container inspect "$NAME" >/dev/null 2>&1; }
running() { [ "$(docker container inspect -f '{{.State.Running}}' "$NAME" 2>/dev/null)" = true ]; }

command -v docker >/dev/null || die "Docker is required"

wait_systemd() {
  for _ in $(seq 1 60); do
    state="$(docker exec "$NAME" systemctl is-system-running 2>/dev/null || true)"
    case "$state" in running|degraded) return 0 ;; esac
    sleep 1
  done
  die "systemd did not start in the container (state: ${state:-unknown})"
}

install_panel() {
  [ -f "$TARBALL" ] || die "no build at $TARBALL: run make dev-server"
  docker cp "$TARBALL" "$NAME:/root/kitepanel.tar.gz"
  docker cp "$ROOT/scripts/install.sh" "$NAME:/root/install.sh"
  docker exec -e KITEPANEL_TARBALL=/root/kitepanel.tar.gz -e KITEPANEL_PORT=34000 "$NAME" bash /root/install.sh >/dev/null
  # install.sh only starts services that are not running yet: load the new binaries.
  docker exec "$NAME" systemctl restart kitepanel
  docker exec "$NAME" sh -c 'systemctl restart kite-agent 2>/dev/null || true'
}

info() {
  running || die "the dev server is not running: scripts/dev-server.sh up"
  entry="$(docker exec "$NAME" sh -c "sed -n 's/^entrance: //p' /var/lib/kitepanel/initial-credentials 2>/dev/null" || true)"
  user="$(docker exec "$NAME" sh -c "sed -n 's/^username: //p' /var/lib/kitepanel/initial-credentials 2>/dev/null" || true)"
  pass="$(docker exec "$NAME" sh -c "sed -n 's/^password: //p' /var/lib/kitepanel/initial-credentials 2>/dev/null" || true)"
  echo "  =================================================================="
  echo "  Panel:     https://localhost:$PANEL$entry   (self-signed certificate)"
  if [ -n "$user" ]; then
    echo "  Username:  $user"
    echo "  Password:  $pass"
  else
    echo "  Login:     the account you created (first login details were removed)"
  fi
  echo "  Websites:  http://<domain>:$HTTP  https://<domain>:$HTTPS"
  echo "             add '127.0.0.1 <domain>' to /etc/hosts, e.g. 127.0.0.1 test.local"
  echo "  Shell:     scripts/dev-server.sh shell"
  echo "  =================================================================="
}

case "${1:-}" in
  up)
    if exists; then
      running || docker start "$NAME" >/dev/null
      wait_systemd
      say "Installing the current build"
      install_panel
      info
      exit 0
    fi
    say "Building the server image"
    docker build -q -t "$IMAGE" "$ROOT/deploy/dev-server" >/dev/null
    say "Starting $NAME"
    # Separate volumes keep Docker-in-Docker off overlay-on-overlay and survive 'update'.
    docker run -d --name "$NAME" --hostname kitepanel-dev --privileged --cgroupns=private \
      --tmpfs /run --tmpfs /run/lock \
      -v "$NAME-docker:/var/lib/docker" \
      -p "127.0.0.1:$PANEL:34000" -p "127.0.0.1:$HTTP:80" -p "127.0.0.1:$HTTPS:443" -p "127.0.0.1:$TOOLS:888" \
      "$IMAGE" >/dev/null
    wait_systemd
    say "Installing KitePanel (first time: a minute)"
    install_panel
    info
    ;;
  update)
    running || die "the dev server is not running: scripts/dev-server.sh up"
    say "Installing the current build"
    install_panel
    docker exec "$NAME" /opt/kitepanel/panel/kitepanel version 2>/dev/null | sed 's/^/  version: /' || true
    ;;
  info) info ;;
  shell) running || die "not running"; docker exec -it "$NAME" bash ;;
  logs) running || die "not running"; docker exec -it "$NAME" journalctl -f -u kitepanel -u kite-agent ;;
  stop) docker stop "$NAME" >/dev/null && say "stopped (data kept): scripts/dev-server.sh start" ;;
  start) docker start "$NAME" >/dev/null && wait_systemd && info ;;
  down)
    exists || { say "nothing to delete"; exit 0; }
    docker rm -f "$NAME" >/dev/null
    docker volume rm "$NAME-docker" >/dev/null 2>&1 || true
    say "deleted $NAME and its data"
    ;;
  *) sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
