// Package fleetplugin embeds the Big Boi Fleet plugin manifest and skill bundles for Studio introspection.
package fleetplugin

import "embed"

// FS embeds manifest.json and all bundled SKILL.md files.
//
//go:embed manifest.json skills/*/SKILL.md
var FS embed.FS
