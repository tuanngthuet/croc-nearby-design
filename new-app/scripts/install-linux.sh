#!/usr/bin/env bash
set -euo pipefail
app_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bundle="${CROC_BUNDLE_DIR:-$app_root/app/build/linux/x64/release/bundle}"
destination="${CROC_INSTALL_DIR:-$HOME/.local/share/croc-nearby/app}"
test -x "$bundle/croc_nearby_app"
test -f "$bundle/lib/libcroc_engine.so"
mkdir -p "$(dirname "$destination")"
stage="$(mktemp -d "${destination}.stage.XXXXXX")"
trap 'if [[ -n "${stage:-}" && -d "$stage" ]]; then rm -r -- "$stage"; fi' EXIT
cp -a "$bundle/." "$stage/"
# Keep the codec runtime across ordinary updates. Older installations also
# store it beside app/, so recover that runtime when upgrading a bare bundle.
media_runtime="${CROC_MEDIA_DIR:-}"
if [[ -z "$media_runtime" && ! -d "$stage/media/plugins" ]]; then
  if [[ -d "$destination/media/plugins" ]]; then
    media_runtime="$destination/media"
  elif [[ -d "$(dirname "$destination")/media/plugins" ]]; then
    media_runtime="$(dirname "$destination")/media"
  fi
fi
if [[ -n "$media_runtime" ]]; then
  mkdir -p "$stage/media"
  cp -a "$media_runtime/." "$stage/media/"
fi
if [[ ! -f "$stage/run-croc" ]]; then
cat > "$stage/run-croc" <<'LAUNCHER'
#!/usr/bin/env bash
set -euo pipefail
bundle="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ -d "$bundle/media/plugins" ]]; then
  export LD_LIBRARY_PATH="$bundle/media:$bundle/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
  export GST_PLUGIN_PATH="$bundle/media/plugins${GST_PLUGIN_PATH:+:$GST_PLUGIN_PATH}"
fi
exec "$bundle/croc_nearby_app" "$@"
LAUNCHER
fi
chmod +x "$stage/run-croc"
touch "$stage/.croc-installed-bundle"
# Preserve the previous bundle and its mapped libraries during an update.
if [[ -e "$destination" ]]; then
  previous="$(mktemp -d "${destination}.previous.XXXXXX")"
  rmdir "$previous"
  mv -- "$destination" "$previous"
fi
if ! mv -- "$stage" "$destination"; then
  if [[ -n "${previous:-}" ]]; then mv -- "$previous" "$destination"; fi
  exit 1
fi
stage=""
if [[ "$destination" == "$HOME/.local/share/croc-nearby/app" ]]; then
  mkdir -p "$HOME/.local/share/applications"
  cat > "$HOME/.local/share/applications/croc-nearby.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Croc
Comment=Chia sẻ tệp và màn hình với thiết bị đã xác minh
Exec="$destination/run-croc"
Icon=send-to-symbolic
Terminal=false
Categories=Network;FileTransfer;
StartupWMClass=com.tuanngthuet.croc_nearby
DESKTOP
fi
printf 'Installed Croc: %s/run-croc\n' "$destination"
