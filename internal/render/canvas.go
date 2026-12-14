package render

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/model"
)

var (
	canvasHexColorRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	canvasPlainTagRe = regexp.MustCompile(`<[^>]+>`)
)

// RenderedCanvas is the sanitized build-time payload consumed by the client canvas island.
type RenderedCanvas struct {
	Title string               `json:"title"`
	Slug  string               `json:"slug"`
	Nodes []RenderedCanvasNode `json:"nodes"`
	Edges []RenderedCanvasEdge `json:"edges"`
}

// RenderedCanvasNode is one pre-rendered node inside a RenderedCanvas.
type RenderedCanvasNode struct {
	ID              string  `json:"id"`
	Type            string  `json:"type"`
	X               float64 `json:"x"`
	Y               float64 `json:"y"`
	Width           float64 `json:"width"`
	Height          float64 `json:"height"`
	Color           string  `json:"color,omitempty"`
	HTML            string  `json:"html,omitempty"`
	Label           string  `json:"label,omitempty"`
	FileKind        string  `json:"fileKind,omitempty"`
	FilePath        string  `json:"filePath,omitempty"`
	DocSlug         string  `json:"docSlug,omitempty"`
	DocHref         string  `json:"docHref,omitempty"`
	Subpath         string  `json:"subpath,omitempty"`
	MediaURL        string  `json:"mediaUrl,omitempty"`
	BackgroundURL   string  `json:"backgroundUrl,omitempty"`
	BackgroundStyle string  `json:"backgroundStyle,omitempty"`
	URL             string  `json:"url,omitempty"`
	LinkDomain      string  `json:"linkDomain,omitempty"`
}

// RenderedCanvasEdge is one directional edge inside a RenderedCanvas.
type RenderedCanvasEdge struct {
	ID       string `json:"id"`
	FromNode string `json:"fromNode"`
	FromSide string `json:"fromSide,omitempty"`
	FromEnd  string `json:"fromEnd,omitempty"`
	ToNode   string `json:"toNode"`
	ToSide   string `json:"toSide,omitempty"`
	ToEnd    string `json:"toEnd,omitempty"`
	Color    string `json:"color,omitempty"`
	Label    string `json:"label,omitempty"`
}

// BuildRenderedCanvas converts a JSON Canvas doc into a pre-rendered, sanitized RenderedCanvas payload.
func BuildRenderedCanvas(
	doc model.Doc,
	docs []model.Doc,
	assetURLs map[string]string,
	md *MarkdownRenderer,
	depth int,
) (RenderedCanvas, error) {
	parsed, err := content.ParseCanvas(doc.Body)
	if err != nil {
		return RenderedCanvas{}, err
	}
	if md == nil {
		md = NewMarkdownRenderer()
	}

	publishedDocs := make([]model.Doc, 0, len(docs))
	docBySlug := make(map[string]model.Doc, len(docs))
	for _, d := range docs {
		if !d.Published {
			continue
		}
		publishedDocs = append(publishedDocs, d)
		docBySlug[d.Slug] = d
	}
	docLookup := content.BuildDocLookup(publishedDocs)

	nodes := make([]RenderedCanvasNode, 0, len(parsed.Nodes))
	nodeIDs := make(map[string]bool, len(parsed.Nodes))

	for _, rawNode := range parsed.Nodes {
		nodeID := strings.TrimSpace(rawNode.ID)
		if nodeID == "" {
			continue
		}
		nodeType := strings.ToLower(strings.TrimSpace(rawNode.Type))
		out := RenderedCanvasNode{
			ID:     nodeID,
			Type:   nodeType,
			X:      rawNode.X,
			Y:      rawNode.Y,
			Width:  rawNode.Width,
			Height: rawNode.Height,
			Color:  sanitizeCanvasColor(rawNode.Color),
		}

		switch nodeType {
		case "text":
			renderedHTML, rErr := md.renderHTMLWithAssetsAndDepth(rawNode.Text, publishedDocs, assetURLs, depth+1)
			if rErr != nil {
				return RenderedCanvas{}, fmt.Errorf("render canvas text node %s: %w", nodeID, rErr)
			}
			out.HTML = renderedHTML

		case "file":
			rawFile := strings.TrimSpace(rawNode.File)
			if mediaURL := resolveCanvasMediaURL(rawFile, assetURLs); mediaURL != "" {
				if isVideoMediaFile(rawFile) || isVideoMediaFile(mediaURL) {
					out.FileKind = "video"
				} else {
					out.FileKind = "image"
				}
				out.MediaURL = mediaURL
				out.Label = filepath.Base(strings.ReplaceAll(rawFile, "\\", "/"))
			} else if targetSlug, ok := content.ResolveDocLookup(docLookup, rawFile); ok {
				if targetDoc, found := docBySlug[targetSlug]; found {
					out.DocSlug = targetDoc.Slug
					out.Label = targetDoc.Title
					out.Subpath = strings.TrimSpace(rawNode.Subpath)
					out.DocHref = "/docs/" + targetDoc.Slug
					if strings.HasPrefix(out.Subpath, "#") {
						anchor := content.Slugify(strings.TrimPrefix(out.Subpath, "#"))
						if anchor != "" {
							out.DocHref += "#" + anchor
						}
					}
					if content.IsCanvasDoc(targetDoc) {
						out.FileKind = "canvas"
						summary := summarizeCanvasDoc(targetDoc)
						out.HTML = fmt.Sprintf(
							`<p class="text-xs text-muted-foreground">%s</p><p class="mt-2"><a href="%s" data-doc-link-slug="%s" class="font-semibold text-primary">Open %s ↗</a></p>`,
							html.EscapeString(summary),
							html.EscapeString(out.DocHref),
							html.EscapeString(targetDoc.Slug),
							html.EscapeString(targetDoc.Title),
						)
					} else {
						out.FileKind = "doc"
						renderedHTML, rErr := md.renderHTMLWithAssetsAndDepth(targetDoc.Body, publishedDocs, assetURLs, depth+1)
						if rErr != nil {
							return RenderedCanvas{}, fmt.Errorf("render canvas file node %s (%s): %w", nodeID, targetDoc.Slug, rErr)
						}
						out.HTML = renderedHTML
					}
				}
			}
			if out.FileKind == "" {
				base := filepath.Base(strings.ReplaceAll(rawFile, "\\", "/"))
				if base == "." || base == "/" {
					base = ""
				}
				out.FileKind = "missing"
				out.Label = base
				out.FilePath = base
			}

		case "link":
			if safeURL, domain := sanitizeCanvasHTTPURL(rawNode.URL); safeURL != "" {
				out.URL = safeURL
				out.LinkDomain = domain
			}

		case "group":
			out.Label = strings.TrimSpace(rawNode.Label)
			if bg := strings.TrimSpace(rawNode.Background); bg != "" {
				if bgURL := resolveCanvasMediaURL(bg, assetURLs); bgURL != "" {
					out.BackgroundURL = bgURL
				}
			}
			out.BackgroundStyle = normalizeCanvasBgStyle(rawNode.BackgroundStyle)
		}

		nodeIDs[nodeID] = true
		nodes = append(nodes, out)
	}

	edges := make([]RenderedCanvasEdge, 0, len(parsed.Edges))
	for _, rawEdge := range parsed.Edges {
		edgeID := strings.TrimSpace(rawEdge.ID)
		fromNode := strings.TrimSpace(rawEdge.FromNode)
		toNode := strings.TrimSpace(rawEdge.ToNode)
		if edgeID == "" || !nodeIDs[fromNode] || !nodeIDs[toNode] {
			continue
		}
		fromEnd := normalizeCanvasEdgeEnd(rawEdge.FromEnd, "none")
		toEnd := normalizeCanvasEdgeEnd(rawEdge.ToEnd, "arrow")
		edges = append(edges, RenderedCanvasEdge{
			ID:       edgeID,
			FromNode: fromNode,
			FromSide: normalizeCanvasSide(rawEdge.FromSide),
			FromEnd:  fromEnd,
			ToNode:   toNode,
			ToSide:   normalizeCanvasSide(rawEdge.ToSide),
			ToEnd:    toEnd,
			Color:    sanitizeCanvasColor(rawEdge.Color),
			Label:    strings.TrimSpace(rawEdge.Label),
		})
	}

	return RenderedCanvas{
		Title: doc.Title,
		Slug:  doc.Slug,
		Nodes: nodes,
		Edges: edges,
	}, nil
}

// RenderCanvasWidgetHTML formats a RenderedCanvas into an interactive widget shell with fallback HTML and JSON payload.
func RenderCanvasWidgetHTML(rc RenderedCanvas, mode string) string {
	if mode != "embed" {
		mode = "standalone"
	}
	payloadBytes, err := json.Marshal(rc)
	if err != nil {
		payloadBytes = []byte(`{"title":"","slug":"","nodes":[],"edges":[]}`)
	}

	var openLinkHTML string
	if mode == "embed" && rc.Slug != "" {
		openLinkHTML = fmt.Sprintf(
			`<a href="/docs/%s" data-doc-link-slug="%s" class="btn btn-sm px-2.5 py-0.5 text-[11px]">Open canvas ↗</a>`,
			html.EscapeString(rc.Slug),
			html.EscapeString(rc.Slug),
		)
	}

	fallbackHTML := buildCanvasFallbackHTML(rc)
	countLabel := fmt.Sprintf("%d nodes · %d edges", len(rc.Nodes), len(rc.Edges))

	var b strings.Builder
	b.Grow(len(payloadBytes) + len(fallbackHTML) + 1024)
	fmt.Fprintf(
		&b,
		`<div class="obsidian-canvas-card ui-card" data-obsidian-canvas data-canvas-mode="%s" data-canvas-slug="%s" data-canvas-title="%s">`,
		html.EscapeString(mode),
		html.EscapeString(rc.Slug),
		html.EscapeString(rc.Title),
	)
	b.WriteString(`<div class="obsidian-canvas-toolbar">`)
	b.WriteString(`<div class="flex min-w-0 items-center gap-2">`)
	fmt.Fprintf(&b, `<span class="truncate text-xs font-semibold text-foreground">%s</span>`, html.EscapeString(rc.Title))
	fmt.Fprintf(&b, `<span class="badge badge-neutral shrink-0">%s</span>`, html.EscapeString(countLabel))
	if openLinkHTML != "" {
		b.WriteString(openLinkHTML)
	}
	b.WriteString(`</div>`)
	b.WriteString(`<div class="flex flex-wrap items-center gap-1.5">`)
	b.WriteString(`<button type="button" data-canvas-zoom="out" aria-label="Zoom out canvas" class="btn btn-sm px-2 py-0.5 font-mono">-</button>`)
	b.WriteString(`<button type="button" data-canvas-zoom="reset" data-canvas-zoom-label aria-label="Reset canvas zoom to 100%" class="btn btn-sm min-w-[3.25rem] px-2 py-0.5 font-mono text-[11px]">100%</button>`)
	b.WriteString(`<button type="button" data-canvas-zoom="in" aria-label="Zoom in canvas" class="btn btn-sm px-2 py-0.5 font-mono">+</button>`)
	b.WriteString(`<button type="button" data-canvas-fit aria-label="Fit canvas to view" class="btn btn-sm px-2 py-0.5 text-[11px]">Fit</button>`)
	b.WriteString(`<button type="button" data-canvas-fullscreen aria-pressed="false" aria-label="Toggle canvas fullscreen" class="btn btn-sm px-2 py-0.5 text-[11px]">Fullscreen</button>`)
	b.WriteString(`</div></div>`)
	b.WriteString(`<div class="obsidian-canvas-viewport" data-canvas-viewport>`)
	b.WriteString(`<div class="obsidian-canvas-stage" data-canvas-stage></div>`)
	b.WriteString(`<div class="obsidian-canvas-hint">Drag to pan · Ctrl/⌘+scroll to zoom</div>`)
	b.WriteString(`<div data-canvas-fallback class="obsidian-canvas-fallback">`)
	b.WriteString(fallbackHTML)
	b.WriteString(`</div>`)
	b.WriteString(`</div>`)
	b.WriteString(`<script type="application/json" data-obsidian-canvas-data>`)
	b.Write(payloadBytes)
	b.WriteString(`</script></div>`)
	return b.String()
}

func buildCanvasFallbackHTML(rc RenderedCanvas) string {
	if len(rc.Nodes) == 0 {
		return `<p class="text-xs text-muted-foreground">Empty canvas.</p>`
	}
	var b strings.Builder
	b.WriteString(`<ul class="space-y-2 text-xs text-foreground">`)
	for _, n := range rc.Nodes {
		switch n.Type {
		case "group":
			if n.Label != "" {
				fmt.Fprintf(&b, `<li><strong>Group:</strong> %s</li>`, html.EscapeString(n.Label))
			}
		case "text":
			snippet := summarizePlainText(n.HTML, 180)
			if snippet != "" {
				fmt.Fprintf(&b, `<li>%s</li>`, html.EscapeString(snippet))
			}
		case "file":
			switch n.FileKind {
			case "doc", "canvas":
				fmt.Fprintf(
					&b,
					`<li><a href="%s" data-doc-link-slug="%s" class="font-semibold text-primary underline">%s</a></li>`,
					html.EscapeString(n.DocHref),
					html.EscapeString(n.DocSlug),
					html.EscapeString(n.Label),
				)
			case "image", "video":
				if n.Label != "" {
					fmt.Fprintf(&b, `<li>Media: %s</li>`, html.EscapeString(n.Label))
				}
			default:
				if n.Label != "" {
					fmt.Fprintf(&b, `<li>Note: %s</li>`, html.EscapeString(n.Label))
				}
			}
		case "link":
			if n.URL != "" {
				label := n.LinkDomain
				if label == "" {
					label = n.URL
				}
				fmt.Fprintf(
					&b,
					`<li><a href="%s" target="_blank" rel="noopener noreferrer" class="font-semibold text-primary underline">%s</a></li>`,
					html.EscapeString(n.URL),
					html.EscapeString(label),
				)
			}
		}
	}
	b.WriteString(`</ul>`)
	return b.String()
}

func summarizePlainText(rawHTML string, maxRunes int) string {
	plain := canvasPlainTagRe.ReplaceAllString(rawHTML, " ")
	plain = html.UnescapeString(plain)
	plain = strings.Join(strings.Fields(plain), " ")
	runes := []rune(plain)
	if len(runes) <= maxRunes {
		return plain
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func summarizeCanvasDoc(doc model.Doc) string {
	parsed, err := content.ParseCanvas(doc.Body)
	if err != nil {
		return "Obsidian Canvas"
	}
	return fmt.Sprintf("Obsidian Canvas (%d nodes · %d edges)", len(parsed.Nodes), len(parsed.Edges))
}

func resolveCanvasMediaURL(rawTarget string, assetURLs map[string]string) string {
	if rawTarget == "" || len(assetURLs) == 0 {
		return ""
	}
	if u, ok := assetURLs[rawTarget]; ok && u != "" {
		return u
	}
	trimmed := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rawTarget), "\\", "/"), "/")
	if resolved := resolveAssetMatch(trimmed, assetURLs); resolved != "" {
		return resolved
	}
	return ""
}

func isVideoMediaFile(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(lower, '?'); idx >= 0 {
		lower = lower[:idx]
	}
	return strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".webm") || strings.HasSuffix(lower, ".mov")
}

func sanitizeCanvasColor(raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch trimmed {
	case "1", "2", "3", "4", "5", "6":
		return trimmed
	}
	if canvasHexColorRe.MatchString(trimmed) {
		return trimmed
	}
	return ""
}

func sanitizeCanvasHTTPURL(raw string) (safeURL, domain string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return "", ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	return u.String(), host
}

func normalizeCanvasSide(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "top", "right", "bottom", "left":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func normalizeCanvasEdgeEnd(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "arrow":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return fallback
	}
}

func normalizeCanvasBgStyle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cover", "ratio", "repeat":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "cover"
	}
}
