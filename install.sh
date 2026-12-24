#!/bin/sh
# Installs pumasi on the machine you work at (macOS or Linux), or updates it:
#   ~/.local/share/pumasi/bin   the program, with the builds your hosts fetch from it
#   ~/.local/bin/pumasi         a link to it
# It starts nothing. PUMASI_VERSION=v0.1.0 picks a version.
set -eu

main() {
  base=${PUMASI_RELEASES:-https://github.com/midagedev/pumasi/releases}
  case "$(uname -s)/$(uname -m)" in
    Darwin/arm64) build=darwin-arm64 ;;
    Darwin/x86_64) build=darwin-amd64 ;;
    Linux/x86_64) build=linux-amd64 ;;
    Linux/aarch64 | Linux/arm64) build=linux-arm64 ;;
    *)
      echo "pumasi: no build for $(uname -s)/$(uname -m); macOS and Linux on x86_64 or arm64 only (on Windows, inside WSL)" >&2
      exit 1
      ;;
  esac
  command -v git > /dev/null 2>&1 || {
    echo "pumasi: git is needed" >&2
    exit 1
  }
  if [ -n "${PUMASI_VERSION:-}" ]; then from=$base/download/$PUMASI_VERSION; else from=$base/latest/download; fi
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  echo "fetching $from/pumasi.tar.gz"
  curl -fsSL "$from/pumasi.tar.gz" -o "$tmp/pumasi.tar.gz"
  curl -fsSL "$from/pumasi.tar.gz.sha256" -o "$tmp/sum"
  if command -v sha256sum > /dev/null 2>&1; then
    got=$(sha256sum "$tmp/pumasi.tar.gz" | cut -d' ' -f1)
  else
    got=$(shasum -a 256 "$tmp/pumasi.tar.gz" | cut -d' ' -f1)
  fi
  if [ "$got" != "$(cut -d' ' -f1 < "$tmp/sum")" ]; then
    echo "pumasi: the download does not match its checksum" >&2
    exit 1
  fi
  mkdir "$tmp/new"
  tar -xzf "$tmp/pumasi.tar.gz" -C "$tmp/new"
  bin=${PUMASI_BIN:-$HOME/.local/share/pumasi/bin}
  mkdir -p "$bin" "$HOME/.local/bin"
  cp "$tmp/new/pumasi-$build" "$tmp/new/pumasi"
  for f in "$tmp"/new/pumasi*; do # each at once: a hub that runs keeps the file it has open
    cp "$f" "$bin/.new"
    chmod 755 "$bin/.new"
    mv -f "$bin/.new" "$bin/${f##*/}"
  done
  ln -sf "$bin/pumasi" "$HOME/.local/bin/pumasi"
  "$bin/pumasi" skill update
  echo "installed $("$bin/pumasi" version)"
  case ":$PATH:" in
    *":$HOME/.local/bin:"*) ;;
    *) echo "$HOME/.local/bin is not on your PATH; add it, or call $HOME/.local/bin/pumasi" ;;
  esac
  echo "next: pumasi service install   (again after an update, to restart the hub)"
}

main "$@"
