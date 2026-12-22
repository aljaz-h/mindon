#!/bin/sh
# Mindon agent installer.
#
#   curl -fsSL https://YOUR-HUB/install.sh | sudo sh -s -- --hub https://YOUR-HUB --token mdn_...
#
# Uses Docker when it is available, otherwise installs the static binary with
# a systemd service. Options:
#   --hub URL        hub address (required)
#   --token TOKEN    one-time enrollment token from "Add server" (required)
#   --insecure       allow a hub without HTTPS
#   --binary         install the binary even if Docker is present
#   --disk-health    read the disks' own health data (SMART): gives the agent
#                    raw access to the disks
#   --version VER    agent release to install (default: latest)
set -eu

HUB=""
TOKEN=""
INSECURE="false"
FORCE_BINARY="false"
DISK_HEALTH="false"
VERSION="latest"
IMAGE="ghcr.io/aljaz-h/mindon-agent"
RELEASES="https://github.com/aljaz-h/mindon/releases"

say() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --hub) HUB="${2:-}"; shift 2 ;;
    --token) TOKEN="${2:-}"; shift 2 ;;
    --insecure) INSECURE="true"; shift ;;
    --binary) FORCE_BINARY="true"; shift ;;
    --disk-health) DISK_HEALTH="true"; shift ;;
    --version) VERSION="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

[ -n "$HUB" ] || die "--hub is required"
[ -n "$TOKEN" ] || die "--token is required"
[ "$(id -u)" = "0" ] || die "run as root (pipe into 'sudo sh')"
[ "$(uname -s)" = "Linux" ] || die "only Linux is supported by this script"

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  armv7l|armv7|armhf) ARCH="armv7" ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

install_docker() {
  say "Docker found: starting the agent container"
  TAG="$VERSION"
  EXTRA=""
  if [ "$DISK_HEALTH" = "true" ]; then
    EXTRA="-e DISK_HEALTH=true --cap-add SYS_RAWIO --cap-add SYS_ADMIN"
    for dev in /dev/sd[a-z] /dev/nvme[0-9] /dev/nvme[0-9]n1; do
      [ -e "$dev" ] && EXTRA="$EXTRA --device $dev"
    done
  fi
  if command -v nvidia-smi >/dev/null 2>&1 && [ "$ARCH" != "armv7" ]; then
    if docker info --format '{{json .Runtimes}}' 2>/dev/null | grep -q nvidia; then
      say "NVIDIA GPU found: using the image that can read it"
      TAG="$TAG-nvidia"
      EXTRA="$EXTRA --gpus all"
    else
      say "NVIDIA GPU found, but Docker has no NVIDIA Container Toolkit: install it and run this again to see the GPU"
    fi
  fi
  docker rm -f mindon-agent >/dev/null 2>&1 || true
  # shellcheck disable=SC2086 # EXTRA is a list of options
  docker run -d --name mindon-agent --restart unless-stopped --network host \
    -v /var/run/docker.sock:/var/run/docker.sock:ro \
    -v /proc:/host/proc:ro -v /sys:/host/sys:ro \
    -v mindon-agent:/var/lib/mindon-agent \
    -e HUB_URL="$HUB" -e TOKEN="$TOKEN" -e INSECURE="$INSECURE" \
    $EXTRA "$IMAGE:$TAG" >/dev/null
  say "Agent running. It appears in Mindon within a few seconds."
}

install_binary() {
  command -v systemctl >/dev/null 2>&1 || die "systemd not found; run the agent binary manually instead"
  if [ "$VERSION" = "latest" ]; then
    URL="$RELEASES/latest/download/mindon-agent_linux_$ARCH"
  else
    URL="$RELEASES/download/$VERSION/mindon-agent_linux_$ARCH"
  fi
  say "Downloading $URL"
  TMP="$(mktemp)"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$TMP" "$URL"
  else
    wget -qO "$TMP" "$URL"
  fi
  install -m 0755 "$TMP" /usr/local/bin/mindon-agent
  rm -f "$TMP"

  say "Creating the systemd service"
  umask 077
  cat > /etc/systemd/system/mindon-agent.service <<UNIT
[Unit]
Description=Mindon agent
After=network-online.target
Wants=network-online.target

[Service]
Environment=HUB_URL=$HUB
Environment=TOKEN=$TOKEN
Environment=INSECURE=$INSECURE
Environment=DISK_HEALTH=$DISK_HEALTH
ExecStart=/usr/local/bin/mindon-agent
StateDirectory=mindon-agent
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
  chmod 0600 /etc/systemd/system/mindon-agent.service
  systemctl daemon-reload
  systemctl enable --now mindon-agent
  say "Agent running. It appears in Mindon within a few seconds."
}

if [ "$FORCE_BINARY" = "false" ] && command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  install_docker
else
  install_binary
fi
