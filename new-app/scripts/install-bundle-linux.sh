#!/usr/bin/env bash
set -euo pipefail
bundle="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CROC_BUNDLE_DIR="$bundle" bash "$bundle/support/install-linux.sh"
