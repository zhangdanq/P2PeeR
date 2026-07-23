#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
tools_dir="${P2PEER_MOBILE_TOOLS_DIR:-$repo_root/.tools/gomobile}"
x_mobile_version="v0.0.0-20240604190613-2782386b8afd"

cd "$repo_root"

mkdir -p "$tools_dir/bin"
GOBIN="$tools_dir/bin" go install "golang.org/x/mobile/cmd/gomobile@$x_mobile_version"
GOBIN="$tools_dir/bin" go install "golang.org/x/mobile/cmd/gobind@$x_mobile_version"
export PATH="$tools_dir/bin:$PATH"

case "${1:-ios}" in
  ios)
    if ! xcodebuild -version >/dev/null 2>&1; then
      echo "Full Xcode is required to build the iOS XCFramework." >&2
      exit 1
    fi
    mkdir -p "$repo_root/packages/p2peer_core_bridge/ios/p2peer_core_bridge/Frameworks"
    "$tools_dir/bin/gomobile" bind \
      -target=ios \
      -o "$repo_root/packages/p2peer_core_bridge/ios/p2peer_core_bridge/Frameworks/Mobilecore.xcframework" \
      ./core/mobilecore
    ;;
  android)
    mkdir -p "$repo_root/packages/p2peer_core_bridge/android/libs"
    "$tools_dir/bin/gomobile" bind \
      -target=android \
      -javapkg=com.p2peer.core \
      -o "$repo_root/packages/p2peer_core_bridge/android/libs/mobilecore.aar" \
      ./core/mobilecore
    ;;
  *)
    echo "usage: $0 [ios|android]" >&2
    exit 2
    ;;
esac
