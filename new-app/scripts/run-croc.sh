#!/usr/bin/env bash
set -euo pipefail
bundle="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ -d "$bundle/media/plugins" ]]; then
  export LD_LIBRARY_PATH="$bundle/media:$bundle/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
  export GST_PLUGIN_PATH="$bundle/media/plugins${GST_PLUGIN_PATH:+:$GST_PLUGIN_PATH}"
fi
exec "$bundle/croc_nearby_app" "$@"
