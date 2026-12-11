// Package render implements the incremental Go SSG with templ, goldmark, Swup, and Tailwind assets.
package render

import "embed"

// StaticFS embeds static public assets (images, manifest.json, robots.txt, sw.js).
//
//go:embed all:static
var StaticFS embed.FS

// AssetsFS embeds compiled JS islands (app.js) and Tailwind site CSS (site.css).
//
//go:embed all:assets
var AssetsFS embed.FS

// EmbeddedChangelogsJSON embeds the generated release changelog entries.
//
//go:embed data/changelogs.json
var EmbeddedChangelogsJSON []byte
