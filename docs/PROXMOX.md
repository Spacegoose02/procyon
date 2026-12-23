# Procyon on Proxmox VE

Procyon runs well on Proxmox, either in a light **LXC container** or in a **VM**. `scripts/proxmox.sh` creates either
one and installs Procyon inside it. Run it on the Proxmox host as root:

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/proxmox.sh)"
```

It shows what it will create and asks before doing it. For a container it ends with Procyon's address and the one-time
[setup code](SECURITY.md#the-setup-code) for the first screen (`pct exec <id> -- /usr/local/bin/procyon setup-code` prints it
again). For a VM, both are on the VM's console when first boot is done.

## LXC or VM?

| | LXC container (default) | VM (`--vm`) |
|---|---|---|
| Overhead | Very small, shares the host kernel | A full VM |
| Docker apps | Yes | Yes |
| GPU for Docker apps | Shared with the host (`--gpu intel\|amd\|nvidia`) | The whole card, passed through (`--pci`) |
| Procyon's own VMs page | No (create VMs in Proxmox instead) | Yes, with nested virtualization |
| Storage page (formatting disks, pool, parity) | Not inside a container; manage disks in Proxmox and pass folders in | Yes, with disks passed to the VM |
| Install | Fully automatic | Boots the Procyon ISO; answer its few questions in the Proxmox console |

For a Docker app server next to other Proxmox guests, the container is the best fit. For an Unraid-style box that also
runs its own VMs or manages its own disks, use a VM.

## Options

```text
--lxc | --vm            container (default) or VM
--id N                  ID (default: next free)
--name NAME             hostname (default: procyon)
--cores N --memory MiB --disk GiB
--storage NAME          disk storage (default: the first that fits)
--bridge NAME           network bridge (default: vmbr0)
--gpu intel|amd|nvidia  LXC: share the host GPU with Docker apps
--pci 0000:01:00        VM: pass a whole PCI device (GPU) through
--iso PATH|URL          VM: installer ISO (default: the latest release's procyon-<version>-amd64.iso)
--privileged            LXC: privileged container (default: unprivileged)
-y                      don't ask
```

Examples:

```bash
# Container with the Intel iGPU shared, for Jellyfin or Plex hardware transcoding
bash -c "$(curl -fsSL …/proxmox.sh)" proxmox.sh --gpu intel

# VM with 8 cores, 16 GiB and an NVIDIA card passed through
bash -c "$(curl -fsSL …/proxmox.sh)" proxmox.sh --vm --cores 8 --memory 16384 --pci 0000:01:00
```

## What the container gets

- The newest Debian standard template (13 when Proxmox offers it, else 12), unprivileged, with `nesting=1,keyctl=1`
  (Docker needs both), DHCP on the bridge, started at boot.
- Procyon's normal `install.sh`, so it upgrades the same way as any install (Settings → Updates).
- Procyon detects it's in a container. The VMs page says to create VMs in Proxmox.

### Sharing a GPU with Docker apps in the container

Needs Proxmox VE 8.2 or later (device passthrough in `pct`).

- **Intel or AMD** (`--gpu intel` or `--gpu amd`): the script passes `/dev/dri/card*` and `/dev/dri/renderD*` (and
  `/dev/kfd` for AMD ROCm) with `dev0:`, `dev1:` entries, owned by the container's `video` and `render` groups. Apps
  then use the **Intel/AMD** option in Procyon's GPU picker, exactly like on bare metal.
- **NVIDIA** (`--gpu nvidia`): install the NVIDIA driver on the Proxmox host first, and check that `nvidia-smi` works
  there. The script then:
  1. passes `/dev/nvidia0`, `/dev/nvidiactl`, `/dev/nvidia-uvm`, `/dev/nvidia-uvm-tools`, `/dev/nvidia-modeset` and
     `/dev/nvidia-caps/*` into the container,
  2. installs the **same driver version** inside it without the kernel module
     (`NVIDIA-Linux-x86_64-<version>.run --no-kernel-module`), from download.nvidia.com,
  3. runs Procyon's installer, which adds `nvidia-container-toolkit` because `nvidia-smi` works,
  4. sets `no-cgroups = true` in `/etc/nvidia-container-runtime/config.toml` (an unprivileged container can't manage
     device cgroups; Proxmox already allows the devices) and restarts Docker.

  After a host driver upgrade, the driver inside the container must match again. Re-run step 2 in the container
  (`pct enter <id>`) with the new version.

On older Proxmox, add the devices by hand in `/etc/pve/lxc/<id>.conf`, for example:

```text
lxc.cgroup2.devices.allow: c 226:* rwm
lxc.mount.entry: /dev/dri dev/dri none bind,optional,create=dir
```

## What the VM gets

- q35, OVMF (UEFI, Secure Boot keys not enrolled, so the ISO can install the NVIDIA driver), `cpu: host`, VirtIO SCSI
  disk with discard, VirtIO network, the QEMU guest agent, started at boot.
- The Procyon installer ISO from the latest release that has one, downloaded to your ISO storage. Open the VM's console
  in the Proxmox UI, answer the installer's questions (language, keyboard, name, user, disk), and first boot finishes
  the setup (see [ISO](ISO.md)).
- `--pci` adds `hostpci0: <address>,pcie=1`. Use the address without the function (`0000:01:00`) to pass all
  functions of the card (video and audio).

### PCI passthrough on the Proxmox host

Passing a card to the Procyon VM needs the IOMMU on in Proxmox:

1. BIOS: VT-d (Intel) or AMD-Vi/IOMMU (AMD).
2. Kernel options: Intel needs `intel_iommu=on` (on by default since Proxmox VE 8 with kernel 6.8); add `iommu=pt` for
   speed. GRUB: edit `GRUB_CMDLINE_LINUX_DEFAULT` in `/etc/default/grub` and run `update-grub`. systemd-boot (ZFS root):
   edit `/etc/kernel/cmdline` and run `proxmox-boot-tool refresh`.
3. Reboot, then check `ls /sys/kernel/iommu_groups`.

See the Proxmox wiki's PCI(e) passthrough page for vfio binding on the host and troubleshooting.

### Procyon's own VMs inside the Procyon VM

Procyon's VMs page works inside the VM when nested virtualization is on. With `cpu: host` it is on by default on
current Proxmox for Intel (`kvm_intel nested=1`) and AMD (`kvm_amd nested=1`); check with
`cat /sys/module/kvm_intel/parameters/nested` on the host. Nested VMs are slower than VMs on Proxmox itself, so heavy
VMs are better created in Proxmox directly.

## Testing

The script passes `bash -n` and shellcheck, and was dry-run against stub `pct`, `qm`, `pvesm`, `pveam` and `pvesh`
commands for the LXC (Intel and NVIDIA) and VM paths. **Not yet verified on a real Proxmox host.**
