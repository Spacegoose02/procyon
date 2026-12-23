#!/usr/bin/env bash
# SGIU Procyon on Proxmox VE. Run this on the Proxmox host as root:
#
#   bash -c "$(curl -fsSL https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/proxmox.sh)"
#
# It creates a Debian LXC container (the default) or a VM, and installs
# Procyon inside it. See docs/PROXMOX.md.
#
# Options:
#   --lxc                  Debian LXC container running Docker (default, light)
#   --vm                   VM booted from the Procyon installer ISO (needed for
#                          Procyon's own VMs, and for a whole GPU via PCI passthrough)
#   --id N                 container or VM ID (default: next free ID)
#   --name NAME            hostname (default: procyon)
#   --cores N              CPU cores (default: 2 for LXC, 4 for VM)
#   --memory MiB           memory (default: 2048 for LXC, 4096 for VM)
#   --disk GiB             root disk size (default: 16 for LXC, 64 for VM)
#   --storage NAME         storage for the disk (default: the first that fits)
#   --bridge NAME          network bridge (default: vmbr0)
#   --gpu intel|amd|nvidia LXC: share the host's GPU with Docker apps in the container
#   --pci 0000:01:00       VM: pass a whole PCI device (GPU) to the VM (IOMMU must be on)
#   --iso PATH|URL         VM: installer ISO (default: the latest release's ISO)
#   --privileged           LXC: privileged container (default: unprivileged)
#   -y, --yes              don't ask before creating
set -euo pipefail

REPO="Spacegoose02/procyon"
INSTALL_URL="https://raw.githubusercontent.com/$REPO/main/scripts/install.sh"

c_ok=$'\e[32m'; c_warn=$'\e[33m'; c_err=$'\e[31m'; c_off=$'\e[0m'
say()  { echo "${c_ok}==>${c_off} $*"; }
warn() { echo "${c_warn}==> $*${c_off}" >&2; }
die()  { echo "${c_err}==> $*${c_off}" >&2; exit 1; }

MODE=lxc ID="" NAME=procyon CORES="" MEMORY="" DISK="" STORAGE="" BRIDGE=vmbr0 GPU="" PCI="" ISO="" PRIVILEGED=0 YES=0
while [ $# -gt 0 ]; do
  case "$1" in
    --lxc) MODE=lxc; shift ;;
    --vm) MODE=vm; shift ;;
    --id) ID="${2:?}"; shift 2 ;;
    --name) NAME="${2:?}"; shift 2 ;;
    --cores) CORES="${2:?}"; shift 2 ;;
    --memory) MEMORY="${2:?}"; shift 2 ;;
    --disk) DISK="${2:?}"; shift 2 ;;
    --storage) STORAGE="${2:?}"; shift 2 ;;
    --bridge) BRIDGE="${2:?}"; shift 2 ;;
    --gpu) GPU="${2:?}"; shift 2 ;;
    --pci) PCI="${2:?}"; shift 2 ;;
    --iso) ISO="${2:?}"; shift 2 ;;
    --privileged) PRIVILEGED=1; shift ;;
    -y|--yes) YES=1; shift ;;
    -h|--help) if [ -f "$0" ]; then sed -n '2,27p' "$0"; else echo "See docs/PROXMOX.md: https://github.com/$REPO/blob/main/docs/PROXMOX.md"; fi; exit 0 ;;
    *) die "Unknown option: $1 (try --help)" ;;
  esac
done

[ "$(id -u)" -eq 0 ] || die "Run this as root on the Proxmox host."
if ! command -v pct >/dev/null || ! command -v qm >/dev/null; then die "pct and qm not found. Run this on a Proxmox VE host."; fi

num() { [[ "$2" =~ ^[0-9]+$ ]] || die "$1 must be a number, got '$2'"; }
[[ "$NAME" =~ ^[A-Za-z0-9][A-Za-z0-9-]{0,62}$ ]] || die "--name: letters, digits and - only"
[[ "$BRIDGE" =~ ^[A-Za-z0-9_.-]+$ ]] || die "--bridge: invalid name"
[ -d "/sys/class/net/$BRIDGE" ] || die "Bridge $BRIDGE doesn't exist. Pick one with --bridge (see: ip -br link)."
case "$GPU" in ""|intel|amd|nvidia) ;; *) die "--gpu: use intel, amd or nvidia" ;; esac
[ -z "$GPU" ] || [ "$MODE" = lxc ] || die "--gpu is for --lxc. For a VM, pass the card with --pci."
[ -z "$PCI" ] || [ "$MODE" = vm ] || die "--pci is for --vm. For a container, share the card with --gpu."
[ -z "$PCI" ] || [[ "$PCI" =~ ^([0-9a-fA-F]{4}:)?[0-9a-fA-F]{2}:[0-9a-fA-F]{2}(\.[0-7])?$ ]] || die "--pci: use an address like 0000:01:00"

if [ "$MODE" = lxc ]; then
  CORES="${CORES:-2}" MEMORY="${MEMORY:-2048}" DISK="${DISK:-16}" CONTENT=rootdir
else
  CORES="${CORES:-4}" MEMORY="${MEMORY:-4096}" DISK="${DISK:-64}" CONTENT=images
fi
num --cores "$CORES"; num --memory "$MEMORY"; num --disk "$DISK"
ID="${ID:-$(pvesh get /cluster/nextid)}"; num --id "$ID"
if pct status "$ID" >/dev/null 2>&1 || qm status "$ID" >/dev/null 2>&1; then die "ID $ID is already in use."; fi

# first_storage CONTENT prints the first active storage that holds CONTENT.
first_storage() { pvesm status -content "$1" 2>/dev/null | awk 'NR>1 && $3=="active" {print $1; exit}'; }
STORAGE="${STORAGE:-$(first_storage "$CONTENT")}"
[ -n "$STORAGE" ] || die "No storage holds $CONTENT. Pick one with --storage."

pve_minor() { pveversion | sed -n 's#^pve-manager/\([0-9]*\)\.\([0-9]*\).*#\1 \2#p'; }

# ---------------------------------------------------------------- summary
echo
say "SGIU Procyon on Proxmox"
echo "    Type:     $([ "$MODE" = lxc ] && echo "LXC container$([ "$PRIVILEGED" = 1 ] && echo ", privileged" || echo ", unprivileged")" || echo "VM")"
echo "    ID:       $ID ($NAME)"
echo "    CPU/RAM:  $CORES cores, $MEMORY MiB"
echo "    Disk:     $DISK GiB on $STORAGE"
echo "    Network:  $BRIDGE (DHCP)"
[ -z "$GPU" ] || echo "    GPU:      $GPU, shared with the container"
[ -z "$PCI" ] || echo "    PCI:      $PCI passed through to the VM"
echo
if [ "$YES" != 1 ]; then
  [ -t 0 ] || exec </dev/tty
  read -r -p "Create it? [Y/n] " ans
  case "${ans:-y}" in y|Y|yes) ;; *) die "Cancelled." ;; esac
fi

# ---------------------------------------------------------------- LXC
lxc_gpu_devices() {
  # Prints one /dev path per line for the chosen GPU.
  case "$GPU" in
    intel|amd)
      [ -d /dev/dri ] || die "/dev/dri is missing on the host, so there's no GPU driver loaded."
      ls /dev/dri/renderD* /dev/dri/card* 2>/dev/null
      [ "$GPU" = amd ] && [ -e /dev/kfd ] && echo /dev/kfd
      ;;
    nvidia)
      if ! nvidia-smi >/dev/null 2>&1; then
        die "The NVIDIA driver isn't working on the host. Install it on Proxmox first (docs/PROXMOX.md)."
      fi
      if command -v nvidia-modprobe >/dev/null; then nvidia-modprobe -u -c=0 || true; fi # creates /dev/nvidia-uvm
      for d in /dev/nvidia0 /dev/nvidia1 /dev/nvidia2 /dev/nvidia3 /dev/nvidiactl /dev/nvidia-uvm /dev/nvidia-uvm-tools /dev/nvidia-modeset /dev/nvidia-caps/nvidia-cap1 /dev/nvidia-caps/nvidia-cap2; do
        [ -e "$d" ] && echo "$d"
      done
      ;;
  esac
  return 0
}

ct_exec() { pct exec "$ID" -- "$@"; }

create_lxc() {
  local tstore tmpl
  tstore="$(first_storage vztmpl)"; [ -n "$tstore" ] || die "No storage holds container templates (vztmpl)."
  say "Finding the newest Debian template"
  pveam update >/dev/null || warn "pveam update failed; using the cached template list"
  tmpl="$(pveam available --section system | awk '{print $2}' | grep -E '^debian-1[3-9]-standard_.*_amd64\.tar\.(zst|gz|xz)$' | sort -V | tail -1)"
  [ -n "$tmpl" ] || tmpl="$(pveam available --section system | awk '{print $2}' | grep -E '^debian-12-standard_.*_amd64\.tar\.(zst|gz|xz)$' | sort -V | tail -1)"
  [ -n "$tmpl" ] || die "No Debian template found in 'pveam available'."
  if ! pveam list "$tstore" | grep -q "$tmpl"; then
    say "Downloading $tmpl"
    pveam download "$tstore" "$tmpl" >/dev/null
  fi

  say "Creating container $ID"
  pct create "$ID" "$tstore:vztmpl/$tmpl" \
    --hostname "$NAME" --cores "$CORES" --memory "$MEMORY" --swap 512 \
    --rootfs "$STORAGE:$DISK" --net0 "name=eth0,bridge=$BRIDGE,ip=dhcp,ip6=auto" \
    --features nesting=1,keyctl=1 --unprivileged "$([ "$PRIVILEGED" = 1 ] && echo 0 || echo 1)" \
    --onboot 1 --ostype debian --description "SGIU Procyon (https://github.com/$REPO)" >/dev/null
  pct start "$ID"

  say "Waiting for the network"
  for _ in $(seq 60); do ct_exec getent hosts deb.debian.org >/dev/null 2>&1 && break; sleep 2; done
  ct_exec getent hosts deb.debian.org >/dev/null 2>&1 || die "The container has no network. Check DHCP on $BRIDGE."

  if [ -n "$GPU" ]; then
    read -r major minor < <(pve_minor)
    if [ "${major:-0}" -lt 8 ] || { [ "$major" -eq 8 ] && [ "${minor:-0}" -lt 2 ]; }; then
      die "Sharing a GPU needs Proxmox VE 8.2 or later (device passthrough). Upgrade Proxmox, or see docs/PROXMOX.md for lxc.mount.entry lines."
    fi
    local render video i=0 args=()
    render="$(ct_exec getent group render | cut -d: -f3)"; render="${render:-0}"
    video="$(ct_exec getent group video | cut -d: -f3)"; video="${video:-0}"
    while read -r dev; do
      case "$dev" in
        /dev/dri/render*|/dev/kfd) args+=("--dev$i" "$dev,gid=$render") ;;
        /dev/dri/card*) args+=("--dev$i" "$dev,gid=$video") ;;
        *) args+=("--dev$i" "$dev") ;;
      esac
      i=$((i + 1))
    done < <(lxc_gpu_devices)
    [ "$i" -gt 0 ] || die "No $GPU device nodes found on the host."
    say "Sharing $i GPU device(s) with the container"
    pct set "$ID" "${args[@]}" >/dev/null
    pct reboot "$ID"
    for _ in $(seq 60); do ct_exec getent hosts deb.debian.org >/dev/null 2>&1 && break; sleep 2; done
  fi

  ct_exec bash -c 'export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y -qq curl ca-certificates gnupg pciutils >/dev/null'

  if [ "$GPU" = nvidia ]; then
    local ver
    ver="$(nvidia-smi --query-gpu=driver_version --format=csv,noheader | head -1 | tr -d ' ')"
    [[ "$ver" =~ ^[0-9.]+$ ]] || die "Couldn't read the host's NVIDIA driver version."
    say "Installing the NVIDIA $ver user-space driver in the container (no kernel module)"
    ct_exec bash -c "set -e; cd /tmp; apt-get install -y -qq kmod xz-utils >/dev/null
      curl -fsSLO https://us.download.nvidia.com/XFree86/Linux-x86_64/$ver/NVIDIA-Linux-x86_64-$ver.run
      sh NVIDIA-Linux-x86_64-$ver.run --no-kernel-module --silent --no-questions --ui=none >/dev/null
      rm -f NVIDIA-Linux-x86_64-$ver.run; nvidia-smi -L"
  fi

  say "Installing Procyon in the container"
  ct_exec bash -c "curl -fsSL '$INSTALL_URL' | bash"

  if [ "$GPU" = nvidia ] && [ "$PRIVILEGED" != 1 ]; then
    # An unprivileged container can't manage device cgroups; Proxmox already
    # allowed the devices.
    # shellcheck disable=SC2016 # expanded inside the container
    ct_exec bash -c 'f=/etc/nvidia-container-runtime/config.toml; [ -f $f ] && sed -i "s/^#\?\s*no-cgroups\s*=.*/no-cgroups = true/" $f && systemctl restart docker' \
      || warn "Couldn't set no-cgroups for the NVIDIA runtime. See docs/PROXMOX.md."
  fi

  local ip code
  ip="$(ct_exec hostname -I | awk '{print $1}')"
  code="$(ct_exec /usr/local/bin/procyon setup-code 2>/dev/null || true)" # empty on releases without setup codes
  echo
  say "Done. Open http://${ip:-<container IP>}/ to set Procyon's password."
  [ -z "$code" ] || echo "    Setup code: $code (to see it again: pct exec $ID -- /usr/local/bin/procyon setup-code)"
  echo "    Console: pct enter $ID"
  echo "    Procyon in a container runs Docker apps. Create VMs in Proxmox itself, or use --vm."
}

# ---------------------------------------------------------------- VM
latest_iso_url() {
  curl -fsSL "https://api.github.com/repos/$REPO/releases?per_page=10" \
    | grep -o '"browser_download_url": *"[^"]*-amd64\.iso"' | head -1 | sed 's/.*"\(https[^"]*\)"/\1/'
}

create_vm() {
  local istore iso_name iso_vol
  istore="$(first_storage iso)"; [ -n "$istore" ] || die "No storage holds ISO images."
  if [ -z "$ISO" ]; then
    say "Looking up the latest Procyon installer ISO"
    ISO="$(latest_iso_url || true)"
    [ -n "$ISO" ] || die "No release has an installer ISO yet. Use --lxc, or pass --iso with a Debian netinst ISO and run the installer by hand."
  fi
  if [[ "$ISO" =~ ^https?:// ]]; then
    iso_name="$(basename "${ISO%%\?*}")"
    [[ "$iso_name" =~ ^[A-Za-z0-9._+-]+\.iso$ ]] || die "--iso: the URL must end in a .iso file name"
    local dir
    dir="$(pvesm path "$istore:iso/$iso_name" 2>/dev/null)" \
      || die "Can't tell where $istore keeps ISOs. Upload the ISO in the Proxmox UI and pass --iso $istore:iso/$iso_name"
    if [ ! -f "$dir" ]; then
      say "Downloading $iso_name"
      curl -fL --progress-bar -o "$dir.part" "$ISO" && mv "$dir.part" "$dir"
    fi
    iso_vol="$istore:iso/$iso_name"
  elif [ -f "$ISO" ]; then
    iso_name="$(basename "$ISO")"
    local dir; dir="$(pvesm path "$istore:iso/$iso_name")"
    [ -f "$dir" ] || cp "$ISO" "$dir"
    iso_vol="$istore:iso/$iso_name"
  else
    iso_vol="$ISO" # already a volume id, like local:iso/x.iso
  fi

  say "Creating VM $ID"
  qm create "$ID" --name "$NAME" --ostype l26 --machine q35 --bios ovmf \
    --cores "$CORES" --cpu host --memory "$MEMORY" --balloon 0 \
    --efidisk0 "$STORAGE:1,efitype=4m,pre-enrolled-keys=0" \
    --scsihw virtio-scsi-single --scsi0 "$STORAGE:$DISK,discard=on,iothread=1,ssd=1" \
    --net0 "virtio,bridge=$BRIDGE" --ide2 "$iso_vol,media=cdrom" \
    --boot "order=scsi0;ide2" --agent enabled=1 --onboot 1 \
    --description "SGIU Procyon (https://github.com/$REPO)" >/dev/null
  if [ -n "$PCI" ]; then
    [ -n "$(ls /sys/kernel/iommu_groups 2>/dev/null)" ] || warn "The IOMMU looks off on this host, so the VM won't start with $PCI. See docs/PROXMOX.md."
    qm set "$ID" --hostpci0 "$PCI,pcie=1" >/dev/null
  fi
  qm start "$ID"
  echo
  say "VM $ID is booting the Procyon installer."
  echo "    Open the Proxmox UI: VM $ID > Console, and answer its few questions (language, keyboard, name, user, disk)."
  echo "    First-boot setup then takes 5 to 10 minutes, and the console shows Procyon's address and setup code when it's done."
  echo "    Nested VMs inside Procyon need nested virtualization (on by default with --cpu host on recent Proxmox)."
}

if [ "$MODE" = lxc ]; then create_lxc; else create_vm; fi
