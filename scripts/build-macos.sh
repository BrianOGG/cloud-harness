#!/usr/bin/env bash
set -euo pipefail

if [[ "$(uname -s)" != Darwin ]]; then
  echo "Build the macOS application on a Mac with Xcode Command Line Tools and Go." >&2
  exit 1
fi
root="$(cd "$(dirname "$0")/.." && pwd)"
out="${1:-$root/bin/macos}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT
app="$staging/Cloud Harness.app"
mkdir -p "$app/Contents/"{MacOS,Helpers,Resources}
cp "$root/desktop/macos/Info.plist" "$app/Contents/Info.plist"
cp "$root/desktop/macos/CloudHarness.icns" "$app/Contents/Resources/"

version="${CLOUD_HARNESS_VERSION:-0.0.1}"
commit="${CLOUD_HARNESS_COMMIT:-$(git -C "$root" rev-parse --short=12 HEAD 2>/dev/null || echo local)}"
build_version="$version+$commit"
plutil -replace CFBundleShortVersionString -string "$version" "$app/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$version" "$app/Contents/Info.plist"

# The native SwiftUI workspace uses Observation and inspector APIs from macOS 14.
minimum="$(plutil -extract LSMinimumSystemVersion raw "$app/Contents/Info.plist")"
archive="Cloud-Harness-macOS-arm64.zip"

build_slice() (
  local arch="$1" goarch="$2" dest="$3"
  mkdir -p "$dest/Helpers" "$dest/MacOS"
  cd "$root"
  GOOS=darwin GOARCH="$goarch" CGO_ENABLED=0 go build -tags "${CLOUD_HARNESS_BUILD_TAGS:-}" -trimpath \
    -ldflags="-s -w -X main.version=$build_version" \
    -o "$dest/Helpers/cloud-harness" ./cmd/cloud-harness
  xcrun swiftc -O -target "$arch-apple-macosx$minimum" \
    desktop/macos/*.swift desktop/macos/Native/*.swift desktop/macos/Native/*/*.swift \
    -framework AppKit -framework SwiftUI -framework WebKit -framework Security -o "$dest/MacOS/CloudHarness"

  for binary in "$dest/MacOS/CloudHarness" "$dest/Helpers/cloud-harness"; do
    if ! xcrun vtool -show-build "$binary" | awk -v max="$minimum" '
      function version(s, n) { split(s, n, "."); return n[1] * 65536 + n[2] * 256 + n[3] }
      $1 == "minos" { found = 1; if (version($2) > version(max)) high = 1 }
      END { exit (!found || high) }'; then
      echo "$binary does not declare support for macOS $minimum" >&2
      exit 1
    fi
  done
)

identity="${CLOUD_HARNESS_SIGN_IDENTITY:--}"
sign_args=(--force --sign "$identity")
if [[ "$identity" != "-" ]]; then
  sign_args+=(--options runtime --timestamp)
fi
notary_profile="${CLOUD_HARNESS_NOTARY_PROFILE:-}"
package_app() {
  local bundle="$1" zip="$2"
  codesign "${sign_args[@]}" "$bundle/Contents/Helpers/cloud-harness"
  codesign "${sign_args[@]}" "$bundle"
  codesign --verify --strict --deep "$bundle"
  ditto -c -k --keepParent "$bundle" "$zip"
  if [[ "$identity" != "-" && -n "$notary_profile" ]]; then
    xcrun notarytool submit "$zip" --keychain-profile "$notary_profile" --wait
    xcrun stapler staple "$bundle"
    rm -f "$zip"
    ditto -c -k --keepParent "$bundle" "$zip"
  fi
}

dmg="${archive%.zip}.dmg"
make_dmg() {
  rm -f "$staging/$dmg"
  hdiutil create -quiet -volname "Cloud Harness" -srcfolder "$app" -ov -format UDZO "$staging/$dmg"
  if [[ "$identity" != "-" ]]; then
    codesign --force --sign "$identity" --timestamp "$staging/$dmg"
  fi
}

build_slice arm64 arm64 "$app/Contents"
# Old updaters request the same ZIP on both architectures. Reuse the arm64
# binaries and combine the slices before signing either app.
if [[ "${CLOUD_HARNESS_LEGACY_OTA:-0}" == "1" ]]; then
  legacy_app="$staging/legacy/Cloud Harness.app"
  legacy_archive="Cloud-Harness-macOS-universal.zip"
  build_slice x86_64 amd64 "$staging/intel"
  mkdir -p "$staging/legacy"
  ditto "$app" "$legacy_app"
  for binary in MacOS/CloudHarness Helpers/cloud-harness; do
    lipo -create "$app/Contents/$binary" "$staging/intel/$binary" -output "$legacy_app/Contents/$binary"
    lipo "$legacy_app/Contents/$binary" -verify_arch arm64 x86_64
  done
  package_app "$legacy_app" "$staging/$legacy_archive"
  mv -f "$staging/$legacy_archive" "$out/$legacy_archive"
fi

package_app "$app" "$staging/$archive"
make_dmg
if [[ "$identity" != "-" && -n "$notary_profile" ]]; then
  xcrun notarytool submit "$staging/$dmg" --keychain-profile "$notary_profile" --wait
  xcrun stapler staple "$staging/$dmg"
elif [[ "$identity" != "-" ]]; then
  echo "CLOUD_HARNESS_NOTARY_PROFILE is not set; built a signed but unnotarized DMG." >&2
else
  echo "CLOUD_HARNESS_SIGN_IDENTITY is not set; built an ad-hoc signed development DMG." >&2
fi

ditto "$app" "$out/Cloud Harness.app"
mv -f "$staging/$archive" "$out/$archive"
mv -f "$staging/$dmg" "$out/$dmg"
printf 'Application: %s\nArchive: %s\nDMG: %s\n' "$out/Cloud Harness.app" "$out/$archive" "$out/$dmg"
