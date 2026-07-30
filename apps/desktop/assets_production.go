//go:build production

package main

import "embed"

// assets is the release-only frontend bundle. apps/desktop/scripts/build-darwin.sh
// runs `npm run build` before passing the production build tag, so this pattern
// fails early if a release is attempted without its generated web assets.
//go:embed all:frontend/dist
var assets embed.FS
