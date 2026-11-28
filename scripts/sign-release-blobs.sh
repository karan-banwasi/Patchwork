#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -eq 0 ]; then
  echo "Usage: $0 <artifact> [<artifact>...]" >&2
  exit 1
fi

for target in "$@"; do
  if [ ! -f "$target" ]; then
    echo "Error: Target artifact '$target' does not exist." >&2
    exit 1
  fi
done

COSIGN_CMD="${COSIGN_CMD:-cosign}"
if ! command -v "$COSIGN_CMD" >/dev/null 2>&1; then
  echo "Error: Cosign binary '$COSIGN_CMD' is not available on PATH." >&2
  exit 1
fi

for target in "$@"; do
  bundle="${target}.sigstore.json"
  rm -f "$bundle"
  echo "Signing release artifact '${target}' -> '${bundle}' via Sigstore Cosign..."
  "$COSIGN_CMD" sign-blob --yes --bundle "$bundle" "$target"
  if [ ! -s "$bundle" ]; then
    echo "Error: Cosign did not produce a non-empty bundle at '${bundle}'." >&2
    exit 1
  fi
done
