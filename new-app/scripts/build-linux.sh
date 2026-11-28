#!/usr/bin/env bash
set -euo pipefail

app_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python3 "$app_root/scripts/embed-firebase.py"
build_directory="$app_root/app/build/croc-engine"
mkdir -p "$build_directory"
library="$build_directory/libcroc_engine.so"

(
  cd "$app_root/bridge"
  CGO_ENABLED=1 go build -trimpath -buildmode=c-shared \
    -ldflags='-s -w -extldflags=-Wl,-soname,libcroc_engine.so' -o "$library" .
)
(
  cd "$app_root/app"
  flutter pub get --enforce-lockfile
  CROC_ENGINE_LIBRARY="$library" flutter build linux --release
)

bundle="$app_root/app/build/linux/x64/release/bundle"
mkdir -p "$bundle/support/p2p-name"
cp "$app_root/native/linux-p2p-name/helper.py" "$app_root/native/linux-p2p-name/"*.service "$app_root/native/linux-p2p-name/"*.conf "$bundle/support/p2p-name/"
cp "$app_root/scripts/install-linux-p2p-helper.sh" "$bundle/setup-wifi-direct.sh"
chmod +x "$bundle/setup-wifi-direct.sh"
