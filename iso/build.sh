#!/usr/bin/env bash
# Build the SGIU Procyon installer ISO: the official Debian netinst image
# with Procyon's installer answers (preseed), the Procyon binary and the
# first-boot setup added. Boots on BIOS and UEFI, from USB or CD.
#
#   iso/build.sh --binary dist/procyon-linux-amd64 --out dist/procyon-amd64.iso
#
# Options:
#   --binary PATH         Procyon linux/amd64 binary to put on the ISO (required)
#   --out PATH            output ISO (required)
#   --version TAG         ISO version shown in the boot menu, e.g. iso-v2026.1
#                         (default: the bundled binary's version)
#   --prefer-bundled      first boot installs the bundled binary instead of the
#                         latest Procyon release (the CI test of a PR uses this)
#   --netinst PATH        use this Debian netinst ISO instead of downloading one
#   --extra-preseed PATH  append more answers (the CI install test uses this)
#   --kernel-args ARGS    extra kernel arguments, e.g. console=ttyS0 (testing)
#
# Environment:
#   DEBIAN_CD   folder with the netinst ISO and SHA256SUMS
#               (default: the current Debian stable release)
#   CACHE       where the downloaded netinst is kept (default: iso/.cache)
#
# Needs: xorriso cpio gzip curl sha256sum md5sum (apt install xorriso cpio).
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(dirname "$HERE")"
BIN="" OUT="" VERSION="" NETINST="" EXTRA="" KARGS="" BUNDLED=0
while [ $# -gt 0 ]; do
  case "$1" in
    --binary) BIN="$2"; shift 2 ;;
    --out) OUT="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --netinst) NETINST="$2"; shift 2 ;;
    --extra-preseed) EXTRA="$2"; shift 2 ;;
    --kernel-args) KARGS="$2"; shift 2 ;;
    --prefer-bundled) BUNDLED=1; shift ;;
    -h|--help) sed -n '2,22p' "$0"; exit 0 ;;
    *) echo "unknown option $1" >&2; exit 2 ;;
  esac
done
[ -n "$BIN" ] && [ -n "$OUT" ] || { echo "usage: $0 --binary PATH --out PATH" >&2; exit 2; }
for t in xorriso cpio gzip curl sha256sum md5sum; do
  command -v "$t" >/dev/null || { echo "missing $t (apt install xorriso cpio)" >&2; exit 1; }
done
APPVER="$("$BIN" version 2>/dev/null || echo dev)"
[ -n "$VERSION" ] || VERSION="$APPVER"
case "$VERSION" in *[!A-Za-z0-9._+-]*) echo "bad version $VERSION" >&2; exit 2 ;; esac

say() { echo "==> $*"; }

# --- Debian netinst -----------------------------------------------------
if [ -z "$NETINST" ]; then
  DEBIAN_CD="${DEBIAN_CD:-https://cdimage.debian.org/debian-cd/current/amd64/iso-cd}"
  CACHE="${CACHE:-$HERE/.cache}"
  mkdir -p "$CACHE"
  curl -fsSL "$DEBIAN_CD/SHA256SUMS" -o "$CACHE/SHA256SUMS"
  name="$(grep -oE 'debian-[0-9.]+-amd64-netinst\.iso' "$CACHE/SHA256SUMS" | head -1)"
  [ -n "$name" ] || { echo "no netinst ISO listed in $DEBIAN_CD/SHA256SUMS" >&2; exit 1; }
  NETINST="$CACHE/$name"
  if [ ! -f "$NETINST" ]; then
    say "Downloading $name"
    curl -fSL --retry 3 "$DEBIAN_CD/$name" -o "$NETINST.part"
    mv "$NETINST.part" "$NETINST"
  fi
  say "Verifying $name"
  (cd "$CACHE" && grep " $name\$" SHA256SUMS | sha256sum -c --quiet -) || { rm -f "$NETINST"; echo "checksum mismatch" >&2; exit 1; }
fi
DEBIAN="$(basename "$NETINST" | grep -oE '[0-9]+(\.[0-9]+)*' | head -1 || true)"

W="$(mktemp -d)"; trap 'rm -rf "$W"' EXIT
x() { xorriso -osirrox on -indev "$NETINST" -extract "$1" "$2" 2>/dev/null; }

# --- Answers into the installer's initrd ----------------------------------
# A preseed.cfg at the root of the initrd is read before the first
# question, so even language and keyboard could be answered there.
cat "$HERE/preseed.cfg" > "$W/preseed.cfg"
[ -n "$EXTRA" ] && { echo; echo "### Extra answers from $(basename "$EXTRA")"; cat "$EXTRA"; } >> "$W/preseed.cfg"
for rd in install.amd/initrd.gz install.amd/gtk/initrd.gz; do
  say "Adding answers to $rd"
  mkdir -p "$W/$(dirname "$rd")"
  x "/$rd" "$W/$rd"
  chmod u+w "$W/$rd"
  gunzip "$W/$rd"
  (cd "$W" && echo preseed.cfg | cpio -H newc -o -A -F "$W/${rd%.gz}" 2>/dev/null)
  gzip -9n "$W/${rd%.gz}"
done

# --- Procyon payload --------------------------------------------------------
P="$W/procyon"
mkdir -p "$P"
install -m 0755 "$BIN" "$P/procyon"
install -m 0755 "$ROOT/scripts/install.sh" "$P/install.sh"
install -m 0755 "$HERE/firstboot.sh" "$P/firstboot.sh"
install -m 0644 "$HERE/late.sh" "$HERE/procyon-firstboot.service" "$HERE/setup.issue" "$P/"
echo "$APPVER" > "$P/VERSION"
echo "$VERSION" > "$P/ISO_VERSION"
if [ "$BUNDLED" = 1 ]; then touch "$P/prefer-bundled"; fi

# --- Boot menus (BIOS: isolinux, UEFI: GRUB) --------------------------------
TITLE="SGIU Procyon installer $VERSION (Debian $DEBIAN)"
# Arguments after --- are also given to the installed system.
APPEND="vga=788 $KARGS --- quiet $KARGS"
cat > "$W/isolinux.cfg" <<EOF
default vesamenu.c32
prompt 0
timeout 50
menu title $TITLE
label procyon
  menu label ^Install SGIU Procyon
  menu default
  kernel /install.amd/vmlinuz
  append $APPEND initrd=/install.amd/initrd.gz
label procyon-gui
  menu label Install SGIU Procyon (^graphical installer)
  kernel /install.amd/vmlinuz
  append $APPEND initrd=/install.amd/gtk/initrd.gz
EOF
cat > "$W/grub.cfg" <<EOF
set default=0
set timeout=5
insmod all_video
menuentry 'Install SGIU Procyon (installer $VERSION, Debian $DEBIAN)' {
  linux /install.amd/vmlinuz $APPEND
  initrd /install.amd/initrd.gz
}
menuentry 'Install SGIU Procyon (graphical installer)' {
  linux /install.amd/vmlinuz $APPEND
  initrd /install.amd/gtk/initrd.gz
}
EOF

# --- Checksums the installer can verify ------------------------------------
# Debian lists every file in md5sum.txt (and sha256sum.txt on newer images);
# "Check the CD-ROM for defects" uses them, so update the changed files.
SUMMAPS=()
for sumfile in md5sum.txt sha256sum.txt; do
  x "/$sumfile" "$W/$sumfile" || continue
  [ -f "$W/$sumfile" ] || continue
  chmod u+w "$W/$sumfile"
  tool="${sumfile%.txt}"
  line() { echo "$("$tool" "$1" | cut -d' ' -f1)  ./$2"; }
  {
    grep -vE '  \./(install\.amd/initrd\.gz|install\.amd/gtk/initrd\.gz|isolinux/isolinux\.cfg|boot/grub/grub\.cfg|procyon/.*)$' "$W/$sumfile"
    line "$W/install.amd/initrd.gz" install.amd/initrd.gz
    line "$W/install.amd/gtk/initrd.gz" install.amd/gtk/initrd.gz
    line "$W/isolinux.cfg" isolinux/isolinux.cfg
    line "$W/grub.cfg" boot/grub/grub.cfg
    for f in "$P"/*; do line "$f" "procyon/$(basename "$f")"; done
  } > "$W/$sumfile.new"
  SUMMAPS+=(-map "$W/$sumfile.new" "/$sumfile")
done

# --- Write the ISO, keeping Debian's BIOS, UEFI and USB boot setup ----------
say "Writing $OUT"
mkdir -p "$(dirname "$OUT")"
rm -f "$OUT"
xorriso -indev "$NETINST" -outdev "$OUT" \
  -map "$W/install.amd/initrd.gz" /install.amd/initrd.gz \
  -map "$W/install.amd/gtk/initrd.gz" /install.amd/gtk/initrd.gz \
  -map "$W/isolinux.cfg" /isolinux/isolinux.cfg \
  -map "$W/grub.cfg" /boot/grub/grub.cfg \
  "${SUMMAPS[@]}" \
  -map "$P" /procyon \
  -boot_image any replay >"$W/xorriso.log" 2>&1 || { cat "$W/xorriso.log" >&2; rm -f "$OUT"; exit 1; }
(cd "$(dirname "$OUT")" && sha256sum "$(basename "$OUT")" > "$(basename "$OUT").sha256")
say "Done: $OUT ($(du -h "$OUT" | cut -f1)), installer $VERSION, Debian $DEBIAN, bundled Procyon $APPVER"
