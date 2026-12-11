// Package web embeds the built app, so the server is a single binary.
package web

import "embed"

// Dist is the output of `npm run build`. The .gitkeep in it lets the server
// compile before the app has been built.
//
//go:embed all:dist
var Dist embed.FS
