#!/usr/bin/env bash
# Renders docs/diagrams/*.svg to PNGs in the repository root at 2x with
# headless Chrome. Run from anywhere; needs google-chrome and Noto fonts.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
chrome="${CHROME:-google-chrome}"

for svg in "${root}"/docs/diagrams/*.svg; do
  name="$(basename "${svg}" .svg)"
  read -r width height < <(sed -n 's/.*<svg[^>]* width="\([0-9]*\)" height="\([0-9]*\)".*/\1 \2/p' "${svg}" | head -n 1)
  "${chrome}" --headless=new --disable-gpu --hide-scrollbars \
    --force-device-scale-factor=2 --window-size="${width},${height}" \
    --screenshot="${root}/${name}.png" "file://${svg}" 2>/dev/null
  echo "${name}.png ${width}x${height} @2x"
done
