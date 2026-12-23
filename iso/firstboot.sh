#!/usr/bin/env bash
# SGIU Procyon first-boot setup, run once by procyon-firstboot.service on a
# system installed from the Procyon ISO.
#
#  1. Wait for the internet.
#  2. Run Procyon's normal installer for the latest Procyon release
#     (installs Docker, Samba and the procyon service). The ISO is versioned
#     separately and may be a few releases behind, so first boot fetches the
#     newest; if GitHub can't be reached it installs the binary on the ISO.
#  3. NVIDIA card and no driver: install Debian's NVIDIA driver, reboot,
#     then re-run the installer so it adds nvidia-container-toolkit.
#  4. Print the web address and the setup code, then disable itself.
#
# Settings in /etc/default/procyon-firstboot (optional):
#   PROCYON_NVIDIA=0   don't install the NVIDIA driver
#   PROCYON_FIRSTBOOT_SOURCE=bundled   install the Procyon on the ISO, not the latest
# Progress: journalctl -fu procyon-firstboot (also on the screen).
set -uo pipefail

DIR=/opt/procyon-setup
STATE=/var/lib/procyon-setup
LOG=/var/log/procyon-firstboot.log
ISSUE=/etc/issue.d/procyon.issue
mkdir -p "$STATE"
touch "$LOG"; chmod 600 "$LOG" # it will hold the setup code
exec > >(tee -a "$LOG") 2>&1

say() { echo "==> [procyon setup] $*"; }
fail() { say "$*"; say "Will retry in 30 seconds. Log: $LOG"; exit 1; }

# Wait for apt/dpkg locks instead of failing on them.
mkdir -p /etc/apt/apt.conf.d
echo 'DPkg::Lock::Timeout "600";' > /etc/apt/apt.conf.d/90procyon-firstboot
trap 'rm -f /etc/apt/apt.conf.d/90procyon-firstboot' EXIT

say "SGIU Procyon installer $(cat "$DIR/ISO_VERSION" 2>/dev/null) first-boot setup"

# --- 1. Network ---------------------------------------------------------
for i in $(seq 1 60); do
  curl -fsS -o /dev/null --max-time 10 https://deb.debian.org/debian/ && break
  [ "$i" = 1 ] && say "Waiting for the internet (check the network cable)…"
  sleep 5
done
curl -fsS -o /dev/null --max-time 10 https://deb.debian.org/debian/ || fail "No internet connection."

# --- 2. Procyon ---------------------------------------------------------
REPO=Spacegoose02/procyon
# fetch_latest downloads the newest release's install.sh and checks it
# against that release's checksums.txt.
fetch_latest() {
  local d="$STATE/latest"
  rm -rf "$d"; mkdir -p "$d"
  curl -fsSL --max-time 60 "https://github.com/$REPO/releases/latest/download/install.sh" -o "$d/install.sh" &&
  curl -fsSL --max-time 60 "https://github.com/$REPO/releases/latest/download/checksums.txt" -o "$d/checksums.txt" &&
  (cd "$d" && grep ' install.sh$' checksums.txt | sha256sum -c --quiet -)
}
run_installer() {
  if [ ! -f "$DIR/prefer-bundled" ] && [ "${PROCYON_FIRSTBOOT_SOURCE:-latest}" != bundled ] && fetch_latest; then
    say "Installing the latest Procyon release"
    bash "$STATE/latest/install.sh" && return 0
    say "The latest release didn't install; using Procyon $(cat "$DIR/VERSION") from the ISO instead"
  fi
  bash "$DIR/install.sh" --binary "$DIR/procyon"
}
if [ ! -f "$STATE/installed" ]; then
  say "Installing Docker, Samba and Procyon"
  run_installer || fail "The Procyon installer failed."
  touch "$STATE/installed"
fi

# --- 3. NVIDIA ----------------------------------------------------------
secure_boot() {
  local f
  f=$(ls /sys/firmware/efi/efivars/SecureBoot-* 2>/dev/null | head -1)
  [ -n "$f" ] && [ "$(od -An -t u1 "$f" 2>/dev/null | awk '{print $NF}')" = "1" ]
}
has_nvidia() { lspci -n 2>/dev/null | grep -Eq ' 03(00|02): 10de:'; }

if has_nvidia && [ "${PROCYON_NVIDIA:-auto}" != "0" ]; then
  if command -v nvidia-smi >/dev/null && nvidia-smi >/dev/null 2>&1; then
    if ! command -v nvidia-ctk >/dev/null; then
      say "NVIDIA driver is working, adding GPU support for containers"
      run_installer || fail "Adding NVIDIA container support failed."
    fi
  elif [ ! -f "$STATE/nvidia-tried" ]; then
    if secure_boot; then
      say "NVIDIA card found, but Secure Boot is on, so the driver isn't installed automatically."
      say "Turn Secure Boot off in the firmware, then: sudo apt install nvidia-driver linux-headers-amd64,"
      say "reboot, and re-run the Procyon installer."
      touch "$STATE/nvidia-tried"
    else
      say "NVIDIA card found, installing Debian's NVIDIA driver (this takes a while)"
      touch "$STATE/nvidia-tried"
      export DEBIAN_FRONTEND=noninteractive
      if apt-get install -y -qq "linux-headers-$(uname -r)" linux-headers-amd64 nvidia-driver firmware-misc-nonfree; then
        say "NVIDIA driver installed. Rebooting to load it; setup continues afterwards."
        sleep 3
        systemctl reboot
        exit 0
      fi
      say "Installing the NVIDIA driver failed. Procyon works without it; see $LOG."
    fi
  fi
fi

# --- 4. Done ------------------------------------------------------------
listen=$(sed -n 's/^PROCYON_LISTEN=//p' /etc/procyon/procyon.env 2>/dev/null | tail -1)
port=${listen##*:}
addr='\4'; [ -n "$port" ] && [ "$port" != "80" ] && addr="\\4:$port"
cat > "$ISSUE" <<ISSUE
SGIU Procyon \v
Open http://$addr in a browser on another computer to manage this server.

ISSUE
ip=$(ip -4 route get 1.1.1.1 2>/dev/null | grep -oP 'src \K[0-9.]+' || hostname -I | cut -d' ' -f1)
url="http://$ip"; [ -n "$port" ] && [ "$port" != "80" ] && url="$url:$port"
touch "$STATE/done"
systemctl disable procyon-firstboot.service >/dev/null 2>&1 || true
say "Setup finished. Open $url in a browser to create your admin password,"
say "or restore a configuration backup from another Procyon server."
# The first screen asks for this one-time code. Procyon also puts it above the
# login prompt until the password is set. Older releases have no code.
code=$(/usr/local/bin/procyon setup-code 2>/dev/null || true)
[ -z "$code" ] || say "Setup code: $code"
# Refresh the login banner on the first console if nobody is logged in there.
if ! who | grep -q ' tty1 '; then systemctl restart getty@tty1.service >/dev/null 2>&1 || true; fi
exit 0
