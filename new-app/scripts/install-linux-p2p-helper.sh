#!/usr/bin/env bash
set -euo pipefail
if [[ $EUID -ne 0 ]]; then
  echo 'Run this installer with administrator privileges.' >&2
  exit 1
fi
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source_dir="$script_dir/../native/linux-p2p-name"
if [[ ! -f "$source_dir/helper.py" ]]; then source_dir="$script_dir/support/p2p-name"; fi
test -f "$source_dir/helper.py"
python3 -c 'import dbus; from gi.repository import GLib'
install -Dm755 "$source_dir/helper.py" /usr/libexec/croc-p2p-name
install -Dm644 "$source_dir/io.github.tuanngthuet.Croc.P2PName.conf" /etc/dbus-1/system.d/io.github.tuanngthuet.Croc.P2PName.conf
install -Dm644 "$source_dir/io.github.tuanngthuet.Croc.P2PName.service" /usr/share/dbus-1/system-services/io.github.tuanngthuet.Croc.P2PName.service
install -Dm644 "$source_dir/croc-p2p-name.service" /etc/systemd/system/croc-p2p-name.service
systemctl daemon-reload
busctl --system call org.freedesktop.DBus /org/freedesktop/DBus org.freedesktop.DBus ReloadConfig
echo 'Installed the limited Croc P2P name helper; no radio/network services were restarted.'
