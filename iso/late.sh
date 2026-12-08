#!/bin/sh
# Runs at the end of the Debian installer (busybox sh). Copies Procyon from
# the install medium onto the new system and enables the first-boot setup.
set -e
T=/target
S=/cdrom/procyon
mkdir -p "$T/opt/procyon-setup" "$T/etc/issue.d"
for f in procyon install.sh firstboot.sh VERSION ISO_VERSION prefer-bundled; do
  if [ -f "$S/$f" ]; then cp "$S/$f" "$T/opt/procyon-setup/$f"; fi
done
chmod 0755 "$T/opt/procyon-setup/procyon" "$T/opt/procyon-setup/install.sh" "$T/opt/procyon-setup/firstboot.sh"
cp "$S/procyon-firstboot.service" "$T/etc/systemd/system/procyon-firstboot.service"
cp "$S/setup.issue" "$T/etc/issue.d/procyon.issue"
in-target systemctl enable procyon-firstboot.service
