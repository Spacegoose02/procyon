#!/usr/bin/env bash
# SGIU Procyon installer and upgrader.
#
# First install and every upgrade use the same command:
#   curl -fsSL https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/install.sh | sudo bash
#
# Options (environment variables or flags):
#   PROCYON_VERSION=v0.1.0     install a specific release instead of the latest
#   PROCYON_PORT=80            web UI port (if taken, the first free one from 8080 up is used)
#   PROCYON_GITHUB_TOKEN=...   only needed while the GitHub repo is private
#   PROCYON_SAMBA=0            skip installing Samba (SMB file sharing)
#   PROCYON_BACKUPS=0          skip installing restic and rclone (Backups)
#   --binary /path/to/procyon  install a locally built binary (no download)
#   --uninstall                remove the service and binary; keeps your data and apps
set -euo pipefail

REPO="Spacegoose02/procyon"
BIN="/usr/local/bin/procyon"
ENV_FILE="/etc/procyon/procyon.env"
UNIT="/etc/systemd/system/procyon.service"
DATA="/var/lib/procyon"

c_ok=$'\e[32m'; c_warn=$'\e[33m'; c_err=$'\e[31m'; c_dim=$'\e[2m'; c_off=$'\e[0m'
say()  { echo "${c_ok}==>${c_off} $*"; }
warn() { echo "${c_warn}==> $*${c_off}" >&2; }
die()  { echo "${c_err}==> $*${c_off}" >&2; exit 1; }

LOCAL_BIN=""
UNINSTALL=0
while [ $# -gt 0 ]; do
  case "$1" in
    --binary) LOCAL_BIN="${2:?--binary needs a path}"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    *) die "Unknown option: $1" ;;
  esac
done

[ "$(id -u)" -eq 0 ] || die "Please run as root (e.g. with sudo)."

if [ "$UNINSTALL" -eq 1 ]; then
  systemctl disable --now procyon 2>/dev/null || true
  rm -f "$UNIT" "$BIN" "$BIN.old" /run/issue.d/procyon-setup.issue
  systemctl daemon-reload
  say "Procyon removed. Your apps keep running; data is still in $DATA and /etc/procyon."
  exit 0
fi

# --- OS check -----------------------------------------------------------
[ -r /etc/os-release ] || die "Can't detect the OS. Procyon supports Debian 12+ and Ubuntu 22.04+."
# shellcheck disable=SC1091
. /etc/os-release
case "${ID:-} ${ID_LIKE:-}" in
  *debian*|*ubuntu*) ;;
  *) die "Unsupported OS '${PRETTY_NAME:-unknown}'. Procyon supports Debian 12+ and Ubuntu 22.04+." ;;
esac
command -v systemctl >/dev/null || die "systemd is required."

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "Unsupported CPU architecture $(uname -m)." ;;
esac

export DEBIAN_FRONTEND=noninteractive
say "Installing base packages"
apt-get update -qq
apt-get install -y -qq ca-certificates curl gnupg iproute2 pciutils openssh-client >/dev/null
# Disk health and data-disk formatting (Storage page), and ACLs for App data access.
# No recommends: smartmontools
# would otherwise pull in a mail server.
apt-get install -y -qq --no-install-recommends smartmontools xfsprogs rsync acl >/dev/null
# The disk pool (mergerfs) and parity (SnapRAID). Optional: older releases may lack
# snapraid, and the Pool tab can install them later.
apt-get install -y -qq --no-install-recommends mergerfs snapraid >/dev/null 2>&1 || true

# --- Docker -------------------------------------------------------------
install_docker_repo() {
  local distro="$ID"
  [ "$distro" = "ubuntu" ] || [ "$distro" = "debian" ] || distro="debian"
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/$distro/gpg" -o /etc/apt/keyrings/docker.asc
  chmod a+r /etc/apt/keyrings/docker.asc
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/$distro ${VERSION_CODENAME:?} stable" \
    > /etc/apt/sources.list.d/docker.list
  apt-get update -qq
}

if ! command -v docker >/dev/null; then
  say "Installing Docker Engine from docker.com"
  install_docker_repo
  apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin >/dev/null
elif ! docker compose version >/dev/null 2>&1; then
  say "Docker found, adding the compose plugin"
  apt-get install -y -qq docker-compose-plugin >/dev/null 2>&1 || {
    install_docker_repo; apt-get install -y -qq docker-compose-plugin >/dev/null; }
else
  say "Docker already installed ($(docker --version | cut -d, -f1))"
fi
systemctl enable --now docker >/dev/null

# --- NVIDIA container toolkit (only if an NVIDIA driver is present) -------
if command -v nvidia-smi >/dev/null && nvidia-smi >/dev/null 2>&1; then
  if ! command -v nvidia-ctk >/dev/null; then
    say "NVIDIA GPU detected, installing nvidia-container-toolkit"
    curl -fsSL https://nvidia.github.io/libnvidia-container/gpgkey \
      | gpg --dearmor --yes -o /usr/share/keyrings/nvidia-container-toolkit-keyring.gpg
    curl -fsSL https://nvidia.github.io/libnvidia-container/stable/deb/nvidia-container-toolkit.list \
      | sed 's#deb https://#deb [signed-by=/usr/share/keyrings/nvidia-container-toolkit-keyring.gpg] https://#g' \
      > /etc/apt/sources.list.d/nvidia-container-toolkit.list
    apt-get update -qq
    apt-get install -y -qq nvidia-container-toolkit >/dev/null
    nvidia-ctk runtime configure --runtime=docker >/dev/null
    systemctl restart docker
  fi
elif lspci 2>/dev/null | grep -qi nvidia; then
  warn "NVIDIA card found but no driver. Install the NVIDIA driver, then re-run this script to enable GPU containers."
fi

# --- Samba (SMB shares, managed on the Shares page) -----------------------
# Procyon writes /etc/samba/procyon.conf and smb.conf includes it. The rest
# of smb.conf is left alone, so re-running this is safe.
SMB_CONF=/etc/samba/smb.conf
SMB_INCLUDE=/etc/samba/procyon.conf
if [ "${PROCYON_SAMBA:-1}" != "0" ]; then
  if ! command -v smbd >/dev/null; then
    say "Installing Samba for SMB file sharing"
    apt-get install -y -qq samba >/dev/null
  fi
  # Windows network discovery (shows the server under Network). Optional.
  if ! command -v wsdd >/dev/null && ! command -v wsdd2 >/dev/null; then
    apt-get install -y -qq wsdd >/dev/null 2>&1 || apt-get install -y -qq wsdd2 >/dev/null 2>&1 || true
  fi
  mkdir -p /etc/samba
  [ -f "$SMB_CONF" ] || printf '[global]\n   workgroup = WORKGROUP\n   server role = standalone server\n' > "$SMB_CONF"
  [ -f "$SMB_INCLUDE" ] || printf '# Generated by SGIU Procyon. Manage shares in the web UI (Shares page).\n' > "$SMB_INCLUDE"
  if ! grep -qE "^[[:space:]]*include[[:space:]]*=[[:space:]]*$SMB_INCLUDE[[:space:]]*\$" "$SMB_CONF"; then
    printf '\n# Added by SGIU Procyon. Shares are managed in the web UI.\ninclude = %s\n' "$SMB_INCLUDE" >> "$SMB_CONF"
  fi
  systemctl enable --now smbd >/dev/null 2>&1 || warn "Couldn't start Samba (smbd). See: journalctl -u smbd -n 50"
  for svc in wsdd wsdd2; do
    systemctl list-unit-files "$svc.service" >/dev/null 2>&1 && systemctl enable --now "$svc" >/dev/null 2>&1 || true
  done
fi

# --- Network shares from other machines (Storage > Network shares) ------
# SMB and NFS clients for mounting a NAS or PC under /mnt/remotes. Optional:
# the page offers to install them if this fails. Skip with PROCYON_NETMOUNTS=0.
if [ "${PROCYON_NETMOUNTS:-1}" != "0" ]; then
  if [ ! -x /usr/sbin/mount.cifs ] && [ ! -x /sbin/mount.cifs ] || ! command -v smbclient >/dev/null || ! command -v showmount >/dev/null; then
    say "Installing SMB and NFS clients for network shares"
    apt-get install -y -qq --no-install-recommends cifs-utils nfs-common smbclient >/dev/null 2>&1 \
      || warn "Couldn't install cifs-utils, nfs-common and smbclient. Storage > Network shares can install them later."
  fi
fi

# --- Backups (restic + rclone, managed on the Backups page) --------------
# restic does encrypted, deduplicated backups; rclone reaches SMB shares and
# cloud storage. Both are plain Debian/Ubuntu packages, so re-running is safe.
if [ "${PROCYON_BACKUPS:-1}" != "0" ]; then
  if ! command -v restic >/dev/null || ! command -v rclone >/dev/null; then
    say "Installing restic and rclone for backups"
    apt-get install -y -qq restic rclone >/dev/null || warn "Couldn't install restic/rclone. Backups need them: sudo apt install restic rclone"
  fi
fi

# --- Settings -----------------------------------------------------------
mkdir -p /etc/procyon "$DATA"
chmod 700 /etc/procyon
# Keep existing settings on upgrade; values passed on this run win.
U_LISTEN="${PROCYON_LISTEN:-}"; U_DATA="${PROCYON_DATA:-}"; U_APPDATA="${PROCYON_APPDATA:-}"; U_TOKEN="${PROCYON_GITHUB_TOKEN:-}"
if [ -f "$ENV_FILE" ]; then
  # shellcheck disable=SC1090
  . "$ENV_FILE"
fi
[ -n "$U_DATA" ] && PROCYON_DATA="$U_DATA"
[ -n "$U_APPDATA" ] && PROCYON_APPDATA="$U_APPDATA"
[ -n "$U_TOKEN" ] && PROCYON_GITHUB_TOKEN="$U_TOKEN"
if [ -n "$U_LISTEN" ]; then PROCYON_LISTEN="$U_LISTEN"
elif [ -n "${PROCYON_PORT:-}" ]; then PROCYON_LISTEN=""; fi
TOKEN="${PROCYON_GITHUB_TOKEN:-}"

port_in_use() { ss -ltnH "sport = :$1" 2>/dev/null | grep -q . ; }
# First free port: the one asked for, then 8080, then 8081-8099, then 18080-18099.
pick_port() {
  local p
  for p in "$@" 8080 $(seq 8081 8099) $(seq 18080 18099); do
    port_in_use "$p" || { echo "$p"; return 0; }
  done
  return 1
}
if [ -z "${PROCYON_LISTEN:-}" ]; then
  PORT="${PROCYON_PORT:-80}"
  case "$PORT" in ''|*[!0-9]*) die "PROCYON_PORT must be a number, got '$PORT'." ;; esac
  if port_in_use "$PORT" && ! systemctl is-active --quiet procyon; then
    WANTED="$PORT"
    PORT="$(pick_port "$PORT")" || die "No free port found between 8080 and 18099. Re-run with PROCYON_PORT=<free port>."
    warn "Port $WANTED is already in use (CasaOS or another web server?). Using port $PORT instead."
  fi
  PROCYON_LISTEN=":$PORT"
fi

umask 077
cat > "$ENV_FILE" <<ENV
# SGIU Procyon settings. Re-run the installer after editing, or: systemctl restart procyon
PROCYON_LISTEN=${PROCYON_LISTEN}
PROCYON_DATA=${PROCYON_DATA:-$DATA}
PROCYON_APPDATA=${PROCYON_APPDATA:-/srv/appdata}
ENV
[ -n "$TOKEN" ] && echo "PROCYON_GITHUB_TOKEN=$TOKEN" >> "$ENV_FILE"
umask 022

# --- Binary -------------------------------------------------------------
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
if [ -n "$LOCAL_BIN" ]; then
  say "Installing local binary $LOCAL_BIN"
  install -m 0755 "$LOCAL_BIN" "$TMP/procyon"
else
  auth=(); [ -n "$TOKEN" ] && auth=(-H "Authorization: Bearer $TOKEN")
  api="https://api.github.com/repos/$REPO/releases"
  if [ -n "${PROCYON_VERSION:-}" ]; then api="$api/tags/$PROCYON_VERSION"; else api="$api/latest"; fi
  say "Finding release"
  curl -fsSL "${auth[@]}" -H "Accept: application/vnd.github+json" "$api" -o "$TMP/release.json" \
    || die "Couldn't reach GitHub releases. If the repo is private, set PROCYON_GITHUB_TOKEN."
  TAG="$(grep -m1 '"tag_name"' "$TMP/release.json" | sed -E 's/.*"tag_name": *"([^"]+)".*/\1/')"
  # Pull the API URL for a named asset out of the release JSON (no jq needed).
  asset_url() {
    tr -d '\n' < "$TMP/release.json" | grep -oE '"url": *"[^"]+/releases/assets/[0-9]+"[^}]*"name": *"'"$1"'"' \
      | head -1 | sed -E 's/^"url": *"([^"]+)".*/\1/'
  }
  BIN_URL="$(asset_url "procyon-linux-$ARCH")"; SUM_URL="$(asset_url checksums.txt)"
  [ -n "$BIN_URL" ] && [ -n "$SUM_URL" ] || die "Release $TAG has no procyon-linux-$ARCH build."
  say "Downloading Procyon $TAG ($ARCH)"
  curl -fsSL "${auth[@]}" -H "Accept: application/octet-stream" "$BIN_URL" -o "$TMP/procyon"
  curl -fsSL "${auth[@]}" -H "Accept: application/octet-stream" "$SUM_URL" -o "$TMP/checksums.txt"
  want="$(grep " procyon-linux-$ARCH\$" "$TMP/checksums.txt" | cut -d' ' -f1)"
  got="$(sha256sum "$TMP/procyon" | cut -d' ' -f1)"
  [ -n "$want" ] && [ "$want" = "$got" ] || die "Checksum mismatch, refusing to install."
  chmod 0755 "$TMP/procyon"
fi
"$TMP/procyon" version >/dev/null || die "Downloaded binary doesn't run on this machine."
[ -f "$BIN" ] && cp -f "$BIN" "$BIN.old"
install -m 0755 "$TMP/procyon" "$BIN"

# --- Service ------------------------------------------------------------
cat > "$UNIT" <<UNIT
[Unit]
Description=SGIU Procyon home server
After=network-online.target docker.service
Wants=network-online.target
Requires=docker.service

[Service]
EnvironmentFile=$ENV_FILE
ExecStart=$BIN serve
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable procyon >/dev/null 2>&1
systemctl restart procyon

sleep 2
systemctl is-active --quiet procyon || die "Procyon failed to start. See: journalctl -u procyon -n 50"
IP="$(ip -4 route get 1.1.1.1 2>/dev/null | grep -oP 'src \K[0-9.]+' || hostname -I | cut -d' ' -f1)"
PORT="${PROCYON_LISTEN##*:}"
URL="http://$IP"; [ "$PORT" = "80" ] || URL="$URL:$PORT"
echo
say "SGIU Procyon $("$BIN" version) is running."
# Until the admin password is set, the first screen asks for this one-time code.
# It's empty on a server that is already set up (and on releases without codes).
CODE="$("$BIN" setup-code -data "${PROCYON_DATA:-$DATA}" 2>/dev/null || true)"
if [ -n "$CODE" ]; then
  echo "    Open ${URL} and enter this setup code to finish setup:"
  echo
  echo "        Setup code: ${CODE}"
  echo
  echo "    ${c_dim}To see the code again: sudo procyon setup-code${c_off}"
else
  echo "    Open ${URL}"
fi
echo "    ${c_dim}Upgrade later from Settings > Updates, or re-run this command.${c_off}"
