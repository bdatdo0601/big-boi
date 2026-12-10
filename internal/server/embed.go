// Package server exposes Big Boi Studio HTTP APIs, Pocket ID auth, SSE, MCP, and embedded SPA.
package server

import "embed"

// StudioDistFS embeds the compiled React Studio SPA (packages/studio/dist).
//
//go:embed all:studiodist
var StudioDistFS embed.FS
