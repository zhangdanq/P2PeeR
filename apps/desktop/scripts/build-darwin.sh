#!/usr/bin/env bash
set -euo pipefail

desktop_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo_dir="$(cd "${desktop_dir}/../.." && pwd)"
binary="${desktop_dir}/build/bin/p2peer-desktop"
bundle="${desktop_dir}/build/bin/P2PeeR.app"

cd "${desktop_dir}/frontend"
npm run build

cd "${desktop_dir}"
mkdir -p "$(dirname "${binary}")"
CGO_LDFLAGS="${CGO_LDFLAGS:--framework UniformTypeIdentifiers}" \
  go build -buildvcs=false -trimpath -tags desktop,wv2runtime.download,production \
  -ldflags "-w -s" -o "${binary}"

mkdir -p "${bundle}/Contents/MacOS" "${bundle}/Contents/Resources"
install -m 755 "${binary}" "${bundle}/Contents/MacOS/p2peer-desktop"
install -m 644 "${desktop_dir}/packaging/darwin/Info.plist" "${bundle}/Contents/Info.plist"
install -m 644 "${desktop_dir}/packaging/darwin/iconfile.icns" "${bundle}/Contents/Resources/iconfile.icns"
codesign --force --deep --sign - "${bundle}"

printf 'Built %s from %s\n' "${bundle}" "${repo_dir}"
