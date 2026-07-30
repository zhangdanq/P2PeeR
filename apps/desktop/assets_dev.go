//go:build !production

package main

import "embed"

// assets lets ordinary Go tooling compile the desktop package before Vite has
// produced frontend/dist. Wails development uses its Vite dev server instead
// of this placeholder; release builds select assets_production.go, which
// embeds the real, freshly built frontend bundle.
//
// Keeping this tiny fallback outside frontend/dist is deliberate. The dist
// directory is generated and ignored by Git, so requiring it here made a
// newly cloned repository show a false error in main.go.
//go:embed all:assets/placeholder
var assets embed.FS
