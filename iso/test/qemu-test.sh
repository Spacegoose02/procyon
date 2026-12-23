#!/usr/bin/env bash
# Install an ISO built with iso/test/autoinstall.cfg into a QEMU VM, boot the
# installed system, and check that first-boot setup brings Procyon up with
# Docker, that setup and login work, and that a config backup downloads.
#
#   iso/test/qemu-test.sh procyon-test.iso [bios|uefi]
#
# Needs qemu-system-x86, qemu-utils, curl, and ovmf for uefi. Uses KVM when
# /dev/kvm is usable (GitHub's Linux runners have it).
set -euo pipefail
ISO="$(realpath "$1")"; MODE="${2:-bios}"
OUT="${OUT:-$PWD/qemu-$MODE}"
mkdir -p "$OUT"; cd "$OUT"
say() { echo "==> [$MODE] $*"; }

accel=(-machine q35 -cpu max)
if [ -w /dev/kvm ]; then accel=(-machine q35,accel=kvm -cpu host); else say "no KVM, this will be slow"; fi
fw=()
if [ "$MODE" = uefi ]; then
  code="" vars=""
  for f in /usr/share/OVMF/OVMF_CODE_4M.fd /usr/share/OVMF/OVMF_CODE.fd; do [ -f "$f" ] && { code=$f; break; }; done
  for f in /usr/share/OVMF/OVMF_VARS_4M.fd /usr/share/OVMF/OVMF_VARS.fd; do [ -f "$f" ] && { vars=$f; break; }; done
  [ -n "$code" ] && [ -n "$vars" ] || { echo "OVMF not found (apt install ovmf)" >&2; exit 1; }
  cp "$vars" vars.fd
  fw=(-drive "if=pflash,format=raw,readonly=on,file=$code" -drive "if=pflash,format=raw,file=$PWD/vars.fd")
fi
common=("${accel[@]}" -m 3072 -smp 2 "${fw[@]}" -drive file=disk.qcow2,if=virtio,format=qcow2 -display none -no-reboot)

rm -f disk.qcow2; qemu-img create -q -f qcow2 disk.qcow2 24G

say "Installing (log: $OUT/install.log)"
start=$(date +%s)
qemu-system-x86_64 "${common[@]}" -cdrom "$ISO" -boot order=d \
  -netdev user,id=n0 -device virtio-net-pci,netdev=n0 -serial "file:install.log" &
qpid=$!
# The installer runs inside GNU screen on the serial port. clean() strips the
# terminal codes and screen's clock bar, so the text only grows while the
# install moves on; when it stops growing, a question is waiting.
clean() { sed -e 's/\x1b\[[0-9;?]*[A-Za-z]//g' -e 's/\x1b[()][A-Z0-9]//g' install.log 2>/dev/null \
  | tr -cd '[:print:]\n' | sed -E 's/\[ *\(1\*installer\) *2 shell *3 shell *4- log *\]\[ *[A-Za-z]{3} [0-9]{2} *[0-9:]+ *\]//g'; }
last=0 still=0
for i in $(seq 1 60); do
  kill -0 "$qpid" 2>/dev/null || break
  sleep 60
  size=$(clean | wc -c)
  if [ "$size" = "$last" ]; then still=$((still + 1)); else still=0; fi
  last=$size
  say "install, minute $i: $(clean | tail -c 200 | tr '\n' ' ')"
  [ "$still" -ge 10 ] && break
done
if kill -0 "$qpid" 2>/dev/null; then
  kill "$qpid"; say "install stopped making progress; the installer's screen was:"
  clean | tail -c 5000; echo; exit 1
fi
wait "$qpid" || { say "QEMU failed"; tail -c 4000 install.log; exit 1; }
say "Installed in $(( ($(date +%s) - start) / 60 )) min"

say "Booting the installed system (log: $OUT/boot.log)"
qemu-system-x86_64 "${common[@]}" -boot order=c \
  -netdev user,id=n0,hostfwd=tcp:127.0.0.1:18080-:80,hostfwd=tcp:127.0.0.1:12222-:22 \
  -device virtio-net-pci,netdev=n0 -serial "file:boot.log" -daemonize -pidfile qemu.pid
trap 'kill "$(cat qemu.pid)" 2>/dev/null || true' EXIT

URL=http://127.0.0.1:18080
ok=""
for i in $(seq 1 180); do   # first boot installs Docker: allow 30 minutes
  if st=$(curl -fsS --max-time 5 "$URL/api/status" 2>/dev/null); then ok=1; break; fi
  sleep 10
done
[ -n "$ok" ] || { say "Procyon never answered"; tail -c 6000 boot.log; exit 1; }
say "status: $st"
echo "$st" | grep -q '"needsSetup":true' || { say "expected a fresh server"; exit 1; }
# Docker may come up a moment after Procyon on first boot.
for i in $(seq 1 30); do echo "$st" | grep -q '"docker":true' && break; sleep 5; st=$(curl -fsS "$URL/api/status"); done
echo "$st" | grep -q '"docker":true' || { say "Docker isn't available"; exit 1; }

# Setup needs the one-time code, which first boot prints on the console (the
# latest release may be older than setup codes).
code=""
if echo "$st" | grep -q '"setupCode":true'; then
  for i in $(seq 1 60); do
    code=$(tr -d '\r' < boot.log | grep -aoE 'Setup code: [A-Z2-9]{4}-[A-Z2-9]{4}' | tail -1 | cut -d' ' -f3) || true
    [ -n "$code" ] && break
    sleep 5
  done
  [ -n "$code" ] || { say "the console never showed the setup code"; tail -c 6000 boot.log; exit 1; }
  for i in $(seq 1 24); do grep -aq "Procyon setup code: $code" boot.log && break; sleep 5; done
  grep -aq "Procyon setup code: $code" boot.log || { say "the login prompt doesn't show the setup code"; exit 1; }
  refused=$(curl -s -o /dev/null -w '%{http_code}' -H 'X-Procyon: 1' -d '{"password":"procyon-test-pw"}' "$URL/api/setup")
  [ "$refused" = 403 ] || { say "setup without the code answered $refused, expected 403"; exit 1; }
fi
jar="$OUT/cookies"
curl -fsS -c "$jar" -H 'X-Procyon: 1' -H 'Content-Type: application/json' -d '{"password":"procyon-test-pw","setupCode":"'"$code"'"}' "$URL/api/setup" >/dev/null
curl -fsS -b "$jar" "$URL/api/apps" >/dev/null
if echo "$st" | grep -q configbackup.js; then
  curl -fsS -b "$jar" -o backup.tar.gz "$URL/api/configbackup/download"
  tar -tzf backup.tar.gz | tee backup.list | grep -qx manifest.json || { say "backup has no manifest"; exit 1; }
  grep -qx data/config.json backup.list || { say "backup has no config.json"; exit 1; }
else
  say "note: this Procyon has no config backup yet, skipped that check"
fi
nc -z -w 5 127.0.0.1 12222 || { say "SSH isn't listening"; exit 1; }
grep -q 'Setup finished' boot.log || say "note: 'Setup finished' not seen on the serial console yet"
say "PASS: installed, first boot set up Procyon and Docker, setup, login and config backup work, SSH is up"
