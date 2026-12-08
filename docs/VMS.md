# VMs and GPU passthrough

The **VMs** page runs virtual machines with KVM, the way Unraid's VMs tab does: create a VM from an ISO, start
and stop it, and use its screen in the browser. GPUs and other PCI devices can be passed through to a VM, and
vCPUs can be pinned to host cores.

![VMs](screenshots/28-vms.png)

## Setting up

1. Turn on virtualization in the BIOS: **Intel VT-x** or **AMD-V (SVM)**. For passthrough, also **VT-d** (Intel) or
   **AMD-Vi / IOMMU** (AMD).
2. Open **VMs** and click **Install VM support**. It installs QEMU, libvirt, OVMF (UEFI firmware), swtpm (TPM for
   Windows 11), pciutils and usbutils from Debian, and starts libvirt with its `default` NAT network.
3. Add an install ISO in **ISO library** (download it from a URL, or copy it into the folder with Files or a share).
4. Click **Create VM**.

The page says what's missing: no `/dev/kvm` (VMs still run, in slow software emulation, and passthrough is off),
libvirt not answering, or Procyon running inside a container (see [PROXMOX](PROXMOX.md)).

## Creating a VM

![Create VM](screenshots/30-vm-create.png)

- **Start from** fills in good defaults: Linux (UEFI, 2 vCPUs, 4 GiB, 32 GiB disk, VirtIO), Windows 11 (UEFI with
  Secure Boot, TPM 2.0, 4 vCPUs, 8 GiB, 64 GiB SATA disk, e1000e network, and virtio-win as a second CD if it's in the
  library), Windows 10, or Other (BIOS).
- **Disks** are qcow2 images. Leave the path empty and Procyon creates `<disk folder>/<vm>/vdiskN.qcow2` at the size you
  give. Point a disk at an existing image (`.qcow2`, `.img` or `.raw`) to reuse it; existing images are never changed.
- **Network** cards are one of:
  - **NAT (libvirt)**: libvirt's `default` network. Works everywhere; the VM reaches the internet and the LAN, but the LAN
    can't reach it.
  - **Bridge**: a host bridge such as `br0`. The VM gets its own LAN address and can talk to the host.
  - **Direct (macvtap)**: attaches to a host NIC like Docker's macvlan does. The VM is on the LAN with its own address,
    but can't talk to this server itself (the same limit as macvlan apps, see [NETWORKING](NETWORKING.md)).
- **Firmware**: UEFI (default), UEFI with Secure Boot, or BIOS. libvirt picks the matching OVMF build.
- **Autostart** starts the VM when the server boots.

Changes to a running VM apply the next time it starts. VMs can't be renamed.

## The console

**Console** opens the VM's screen in the browser with [noVNC](https://novnc.com) (vendored under `web/vendor/novnc`).
It has Ctrl+Alt+Del, fit-to-window and full screen buttons; Ctrl+Esc closes it.

![Console](screenshots/29-vm-console.png)

The VNC server listens on `127.0.0.1` only. The browser reaches it through Procyon's authenticated websocket
(`/api/vms/console/<name>`, same-origin checked), so there are no VNC ports to open or protect. If a VM drives a
monitor through a passed-through GPU, you can turn the browser console off.

## GPU and PCI passthrough

![Passthrough](screenshots/31-vm-passthrough.png)

In the VM's **GPU, PCI and USB passthrough** section, tick the devices to give the VM. Ticking a device ticks the rest of
its IOMMU group too (a GPU's HDMI audio, for example), because a group only moves as a whole. A device can belong to
one VM at a time. USB devices are passed by vendor and product ID, and the VM still starts if one is unplugged.

Procyon writes the libvirt `hostdev` entries with `managed='yes'`, so libvirt detaches each device from its host
driver when the VM starts and gives it back when the VM stops. For a GPU it also hides the hypervisor from the guest
(`<kvm><hidden/>` and a Hyper-V vendor ID) and turns memory ballooning off.

### System devices

The **System devices** tab is the equivalent of Unraid's Tools → System Devices.

![System devices](screenshots/33-system-devices.png)

- **IOMMU**: whether it's on. If not, **Turn on IOMMU** writes `/etc/default/grub.d/procyon-iommu.cfg` with
  `intel_iommu=on iommu=pt` (or `amd_iommu=on iommu=pt`) and runs `update-grub`. Reboot afterwards. Servers that don't
  boot with GRUB (systemd-boot, Proxmox with ZFS) need the options added by hand.
- **PCI devices by IOMMU group**, with vendor, ID, the bound driver (`vfio-pci` means ready for a VM) and the VM using it.
- **Boot** checkboxes and **Save boot binding**: vfio-pci claims those devices at the next boot, before the host's own
  driver can (Unraid's "Bind selected to VFIO at boot"). Use it for a GPU the host would otherwise grab (nvidia, amdgpu,
  i915). Procyon writes `/etc/modprobe.d/procyon-vfio.conf` (`options vfio-pci ids=…` and `softdep … pre: vfio-pci`),
  `/etc/modules-load.d/procyon-vfio.conf`, and refreshes the initramfs. Binding is by vendor:device ID, so if two
  identical cards are installed, both must be selected (Procyon refuses otherwise); to pass only one of them, leave it
  to libvirt's detach at VM start instead. Each device's IOMMU group is added automatically.
- **Bind now / Release** hands a device to vfio-pci (or back) right away, without a reboot. It fails if the host is
  using the device, for example a GPU showing the console or used by a container.
- **CPU layout**: cores and their hyper-threads, with the CPUs pinned by VMs highlighted.
- **USB devices**.

At startup, Procyon re-binds the boot list to vfio-pci if modprobe didn't, but only when every listed address still has
the same vendor:device ID, so a configuration backup restored onto other hardware never takes the wrong device.

### Tips for GPU passthrough

- Pass the whole card: video and audio functions (Procyon does this for you).
- The **boot GPU** (the one showing the BIOS and console) is the hardest to pass; use a second GPU or the iGPU for the host
  where you can. If you pass the boot GPU, bind it at boot and expect the host's local console to go dark.
- Windows: install the virtio-win drivers from the second CD after setup, then the GPU driver inside the VM.
- If a VM fails to start with a `vfio` error, check System devices: everything in the device's group must go to the VM,
  and the IOMMU must be on. A group that holds unrelated devices (a chipset slot) needs the card in a CPU-attached slot.
  Procyon doesn't apply the ACS override patch.

## CPU pinning

In **CPU pinning**, click host CPUs to pin the VM's vCPUs to them, one per vCPU (`<vcpupin>`). Pick both threads of a
core together, and leave core 0 for the host. CPUs another VM has pinned are dashed. Unpinned VMs float across all CPUs.

## ISO library

![ISO library](screenshots/32-vm-isos.png)

ISOs live in `/srv/isos` by default. Download one from an http(s) URL (it runs in the background, with progress), get
the virtio-win drivers ISO in one click, or copy files in with [Files](FILES.md) or an SMB share. An ISO a VM uses can't
be deleted. **VM folders** changes the ISO folder and where new disks go (`/srv/vms` by default; on a pool,
`/mnt/user/domains` is a good choice).

## How it works

- `internal/vms`. Like apps, Procyon's own description is the source of truth: `/var/lib/procyon/vms/<name>.json`.
  The libvirt domain XML is rendered from it (`Render`) and loaded with `virsh define`; it's never parsed back.
  **Show libvirt XML** in a VM's menu shows the XML.
- Everything goes through the `virsh` CLI (`qemu:///system`) and `qemu-img`, with argument lists, no SDK. Inputs are
  validated (names, paths outside system folders, PCI addresses, MACs, interface names) before they reach XML or a
  command.
- VMs created outside Procyon (with `virsh` or virt-manager) are listed as **not managed**: start, stop and the console
  work, but they can't be edited here.
- Removing a VM undefines it (with its UEFI variables) and keeps its disk images. The message says where they are.
- VM definitions are part of configuration backups. After restoring onto a fresh install, Procyon defines any VM that
  libvirt doesn't know yet (once VM support is installed and the disk images are back in place).
- arm64 servers get `aarch64` VMs on the `virt` machine with UEFI.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/vms` | status (KVM, libvirt, networks, bridges, NICs) and every VM |
| POST | `/api/vms/vm` | create a VM |
| GET, PUT, DELETE | `/api/vms/vm/{name}` | one VM; replace its settings; remove it (disks kept) |
| POST | `/api/vms/vm/{name}/{action}` | `start`, `shutdown` (ACPI), `stop` (force off), `reboot`, `pause`, `resume` |
| GET | `/api/vms/vm/{name}/xml` | the rendered domain XML |
| GET | `/api/vms/console/{name}` | websocket to the VM's VNC server, for noVNC |
| GET | `/api/vms/devices` | PCI devices by IOMMU group, USB devices, CPU layout, IOMMU state |
| PUT | `/api/vms/devices/boot` | `{"devices":[…]}`: the vfio-pci boot list |
| POST | `/api/vms/devices/{addr}/bind` | `{"vfio":true}` bind now, `false` release |
| POST | `/api/vms/iommu` | add the IOMMU kernel options to GRUB |
| GET, POST | `/api/vms/isos` | list the ISO library; `{"url":…,"name":…}` starts a download |
| DELETE | `/api/vms/isos/{name}` | delete an ISO |
| GET, PUT | `/api/vms/settings` | the disk and ISO folders |
| POST | `/api/vms/install` | install QEMU and libvirt |

## Assistant tools

`vms_list`, `vms_devices` and `vms_isos` are read-only. `vms_create`, `vms_update`, `vms_action`, `vms_remove`,
`vms_iso_download`, `vms_vfio_boot` and `vms_enable_iommu` ask for approval first.

## Testing

`internal/vms` tests use a fake sysfs tree and a fake `virsh`. When `virt-xml-validate` is installed, the rendered XML is
also checked against libvirt's schema. End to end, VMs were created, booted (UEFI, Secure Boot with TPM, NAT and
macvtap networking) and opened in the noVNC console against a real libvirt 10 and QEMU, in software emulation.
**Not yet verified:** passthrough of a real GPU, vfio binding at boot, and `update-grub` on real hardware.
