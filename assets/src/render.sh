#!/bin/sh
# Renders the README graphics with headless Chrome. Needs network access for the fonts.
set -e
cd "$(dirname "$0")"
python3 grid.py
CHROME="${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
PROFILE=$(mktemp -d); trap 'rm -rf "$PROFILE"' EXIT
shot() { "$CHROME" --headless=new --user-data-dir="$PROFILE/$1" --hide-scrollbars --allow-file-access-from-files --default-background-color=00000000 \
  --force-device-scale-factor="$4" --virtual-time-budget=6000 --window-size="$2,$3" --screenshot="$PWD/../$1.png" "file://$PWD/$1.html" >/dev/null 2>&1; }
shot hero 880 520 2 & shot proof 880 "${PROOF_H:-994}" 2 & shot rewind 880 "${REWIND_H:-642}" 2 & shot how 880 "${HOW_H:-359}" 2 & shot social 1280 640 1 & wait
cp logo.svg ../logo.svg
