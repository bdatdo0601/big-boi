// Package schemas embeds the plugin's Draft 2020-12 JSON Schema files.
package schemas

import "embed"

// FS holds all JSON Schema files under fleet-plugin/schemas.
//
//go:embed *.schema.json
var FS embed.FS
