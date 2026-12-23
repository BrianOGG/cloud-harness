#!/bin/sh
set -eu

repo="BrianOGG/cloud-harness"
install_dir="${CLOUD_HARNESS_INSTALL_DIR:-$HOME/.local/bin}"
install_app=auto
app_only=0

usage() {
  cat <<'EOF'
Install Cloud Harness from the latest GitHub release.

Usage: install.sh [--cli | --app | --app-only] [--dir PATH]

Defaults:
  Linux: install the cloud-harness CLI to ~/.local/bin
  macOS (Apple silicon): install the CLI and Cloud Harness.app

Environment:
  CLOUD_HARNESS_INSTALL_DIR  CLI installation directory
EOF
}

set_install_mode() {
  if [ "$install_app" != auto ]; then
    echo "--cli, --app and --app-only are mutually exclusive" >&2
    exit 2
  fi
  install_app="$1"
  app_only="$2"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --cli) set_install_mode no 0 ;;
    --app) set_install_mode yes 0 ;;
    --app-only) set_install_mode yes 1 ;;
    --dir)
      shift
      [ "$#" -gt 0 ] || { echo "--dir requires a path" >&2; exit 2; }
      install_dir="$1"
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$os" in
  linux) asset_os=linux ;;
  darwin) asset_os=darwin ;;
  *) echo "unsupported operating system: $os" >&2; exit 1 ;;
esac
case "$arch" in
  x86_64|amd64) asset_arch=amd64 ;;
  arm64|aarch64) asset_arch=arm64 ;;
  *) echo "unsupported CPU architecture: $arch" >&2; exit 1 ;;
esac
if [ "$asset_os" = darwin ] && [ "$asset_arch" != arm64 ]; then
  echo "Cloud Harness requires Apple silicon on macOS. Run the installer from a native arm64 shell." >&2
  exit 1
fi
if [ "$asset_os" = linux ]; then
  if [ "$install_app" = yes ]; then
    echo "--app and --app-only are only supported on macOS" >&2
    exit 1
  fi
  install_app=no
fi
if [ "$asset_os" = darwin ] && [ "$install_app" = auto ]; then
  install_app=yes
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
base="${CLOUD_HARNESS_RELEASE_BASE:-https://github.com/$repo/releases/latest/download}"

download() {
  url="$1"
  output="$2"
  echo "Downloading $url"
  curl -fsSL "$url" -o "$output"
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    echo "sha256sum or shasum is required" >&2
    exit 1
  fi
}

verify_asset() {
  file="$1"
  name="$2"
  download "$base/checksums.txt" "$tmp/checksums.txt"
  want="$(awk -v n="$name" '$NF == n { print $1 }' "$tmp/checksums.txt")"
  [ -n "$want" ] || { echo "release checksums do not contain $name" >&2; exit 1; }
  got="$(sha256_file "$file")"
  [ "$got" = "$want" ] || { echo "checksum mismatch for $name" >&2; exit 1; }
}

install_cli() {
  asset="cloud-harness-${asset_os}-${asset_arch}.tar.gz"
  download "$base/$asset" "$tmp/$asset"
  verify_asset "$tmp/$asset" "$asset"
  mkdir -p "$tmp/cli" "$install_dir"
  tar -xzf "$tmp/$asset" -C "$tmp/cli"
  install -m 0755 "$tmp/cli/cloud-harness" "$install_dir/cloud-harness.tmp"
  mv -f "$install_dir/cloud-harness.tmp" "$install_dir/cloud-harness"
  echo "Installed CLI: $install_dir/cloud-harness"
  case ":$PATH:" in
    *":$install_dir:"*) ;;
    *) echo "Add $install_dir to PATH to run cloud-harness from any shell." ;;
  esac
}

install_macos_app() {
  asset="Cloud-Harness-macOS-arm64.zip"
  download "$base/$asset" "$tmp/$asset"
  verify_asset "$tmp/$asset" "$asset"
  mkdir -p "$tmp/app"
  unzip -q "$tmp/$asset" -d "$tmp/app"
  [ -d "$tmp/app/Cloud Harness.app" ] || { echo "app archive is missing Cloud Harness.app" >&2; exit 1; }
  if [ -w /Applications ]; then
    apps_dir=/Applications
  else
    apps_dir="$HOME/Applications"
    mkdir -p "$apps_dir"
  fi
  target="$apps_dir/Cloud Harness.app"
  backup="$apps_dir/.Cloud Harness.app.backup.$$"
  rm -rf "$backup"
  if [ -e "$target" ]; then
    mv "$target" "$backup"
  fi
  if mv "$tmp/app/Cloud Harness.app" "$target"; then
    rm -rf "$backup"
  else
    [ ! -e "$backup" ] || mv "$backup" "$target"
    echo "could not install app to $target" >&2
    exit 1
  fi
  xattr -dr com.apple.quarantine "$target" >/dev/null 2>&1 || true
  echo "Installed app: $target"
}

if [ "$app_only" -eq 0 ]; then
  install_cli
fi
if [ "$install_app" = yes ]; then
  install_macos_app
fi

echo "Run 'cloud-harness update --check' to verify updates later."
