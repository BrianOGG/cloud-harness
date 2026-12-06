#!/usr/bin/env bash
# Builds the iOS app and runs its unit tests on an available iPhone simulator.
set -euo pipefail

cd "$(dirname "$0")/../ios"
device="${IOS_SIMULATOR_ID:-$(xcrun simctl list devices available | sed -nE 's/^ +iPhone[^(]*\(([0-9A-F-]{36})\).*/\1/p' | head -1)}"
if [ -z "$device" ]; then
  echo "no available iPhone simulator" >&2
  exit 1
fi
xcodebuild test \
  -project CloudHarness.xcodeproj \
  -scheme CloudHarness \
  -destination "platform=iOS Simulator,id=$device" \
  -derivedDataPath "${IOS_DERIVED_DATA:-build}" \
  CODE_SIGNING_ALLOWED=NO
