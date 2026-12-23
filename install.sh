#!/bin/sh
# Installs the latest Guardrope release into ~/.local/bin.
# GUARDROPE_BIN sets the folder; GUARDROPE_URL sets where releases are downloaded from.
set -eu

main() {
  bin="${GUARDROPE_BIN:-$HOME/.local/bin}"
  url="${GUARDROPE_URL:-https://github.com/amragaey/guardrope/releases/latest/download}"

  case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; *) fail "Guardrope runs on macOS and Linux only." ;; esac
  case "$(uname -m)" in arm64 | aarch64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) fail "No build for $(uname -m)." ;; esac
  command -v git >/dev/null || fail "Guardrope needs git."

  file="guardrope-$os-$arch"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL -o "$tmp/$file" "$url/$file" || fail "Couldn't download $url/$file"
  curl -fsSL -o "$tmp/checksums.txt" "$url/checksums.txt" || fail "Couldn't download the checksums."
  want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
  got=$( (sha256sum "$tmp/$file" 2>/dev/null || shasum -a 256 "$tmp/$file") | awk '{ print $1 }')
  [ -n "$want" ] && [ "$want" = "$got" ] || fail "The download doesn't match its checksum. Nothing was installed."

  mkdir -p "$bin"
  chmod +x "$tmp/$file"
  mv -f "$tmp/$file" "$bin/guardrope"
  echo "Installed $("$bin/guardrope" version) to $bin/guardrope"
  case ":$PATH:" in
    *":$bin:"*) echo "Next, in your project: guardrope install" ;;
    *) echo "$bin isn't on your PATH. Next, in your project: $bin/guardrope install" ;;
  esac
}

fail() {
  echo "guardrope: $1" >&2
  exit 1
}

main
