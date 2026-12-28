#!/usr/bin/env bash
# Build a deterministic content-only .wpplugin bundle from plugins/<id>/manifest.json.
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "Usage: $0 <manifest.json> [out.wpplugin]" >&2
  exit 2
fi

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
exec python3 "$SCRIPT_DIR/pack_bundle.py" "$@"
