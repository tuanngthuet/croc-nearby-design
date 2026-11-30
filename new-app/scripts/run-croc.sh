#!/usr/bin/env bash
set -euo pipefail
bundle="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
runtime="$bundle/runtime"
if [[ -d "$runtime/lib" ]]; then
  export CROC_BUNDLED_RUNTIME=1
  export CROC_HOST_XDG_DATA_DIRS="${XDG_DATA_DIRS-}"
  export GST_PLUGIN_PATH="$runtime/plugins"
  export GST_PLUGIN_SYSTEM_PATH="$runtime/plugins"
  export GST_PLUGIN_SCANNER="$runtime/bin/gst-plugin-scanner"
  cache="${XDG_CACHE_HOME:-$HOME/.cache}/croc/runtime"
  mkdir -p "$cache"
  export GST_REGISTRY="$cache/gstreamer-registry.bin"
  export GDK_PIXBUF_MODULEDIR="$runtime/pixbuf-loaders"
  export GDK_PIXBUF_MODULE_FILE="$cache/pixbuf-loaders.cache"
  "$runtime/bin/gdk-pixbuf-query-loaders" "$runtime/pixbuf-loaders/"*.so > "$GDK_PIXBUF_MODULE_FILE"
  export GIO_MODULE_DIR="$runtime/lib/gio/modules"
  export GTK_PATH="$runtime/lib/gtk-3.0"
  export GSETTINGS_SCHEMA_DIR="$runtime/share/glib-2.0/schemas"
  export FONTCONFIG_PATH="$runtime/etc/fonts"
  export FONTCONFIG_FILE="$runtime/etc/fonts/fonts.conf"
  export SPA_PLUGIN_DIR="$runtime/lib/spa-0.2"
  export PIPEWIRE_MODULE_DIR="$runtime/lib/pipewire-0.3"
  export PIPEWIRE_CONFIG_DIR="$runtime/share/pipewire"
  export XDG_DATA_DIRS="$runtime/share:${XDG_DATA_DIRS:-/usr/local/share:/usr/share}"
  if [[ "${1-}" == '--check-runtime' ]]; then
    for element in appsrc appsink videoconvert videoscale x264enc h264parse avdec_h264 ximagesrc pipewiresrc; do
      "$runtime/bin/gst-inspect-1.0" "$element" > /dev/null || { echo "Missing runtime element: $element" >&2; exit 1; }
    done
    "$runtime/bin/gst-launch-1.0" -q videotestsrc num-buffers=6 ! video/x-raw,width=160,height=120,framerate=10/1 ! videoconvert ! x264enc tune=zerolatency ! h264parse ! avdec_h264 ! fakesink
    echo 'Bundled GTK/GStreamer runtime and H.264 codecs are ready.'
    exit 0
  fi
elif [[ -d "$bundle/media/plugins" ]]; then
  export LD_LIBRARY_PATH="$bundle/media:$bundle/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
  export GST_PLUGIN_PATH="$bundle/media/plugins${GST_PLUGIN_PATH:+:$GST_PLUGIN_PATH}"
fi
exec "$bundle/croc_nearby_app" "$@"
