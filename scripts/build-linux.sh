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

# Include a portable launcher and a user-local installer in release archives.
cp "$app_root/scripts/run-croc.sh" "$bundle/run-croc"
cp "$app_root/scripts/install-linux.sh" "$bundle/support/install-linux.sh"
cp "$app_root/scripts/install-bundle-linux.sh" "$bundle/install.sh"
cp "$app_root/RELEASE_LINUX.md" "$bundle/README.md"
chmod +x "$bundle/run-croc" "$bundle/install.sh" "$bundle/support/install-linux.sh"

if [[ "${CROC_BUNDLE_RUNTIME:-0}" == "1" ]]; then
  python3 "$app_root/scripts/bundle-linux-runtime.py" "$bundle"
  "$bundle/run-croc" --check-runtime
fi
