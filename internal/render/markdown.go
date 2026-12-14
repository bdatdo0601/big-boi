package render

import (
	"bytes"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/model"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	wikilinkReplacerRe = regexp.MustCompile(`\[\[([^\]|#]+)(?:#([^\]|]+))?(?:\|([^\]]+))?\]\]`)
	obsidianImgEmbedRe = regexp.MustCompile(`!\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|([^\]]+))?\]\]`)
	obsidianEmbedDimRe = regexp.MustCompile(`^\d+(?:x\d+)?$`)
	assetKeyURLRe      = regexp.MustCompile(`asset://[A-Za-z0-9._-]+`)
)

// MarkdownRenderer converts Markdown/MDX + Obsidian wikilinks into syntax-highlighted HTML.
type MarkdownRenderer struct {
	md goldmark.Markdown
}

// NewMarkdownRenderer creates a configured goldmark renderer with GFM and Chroma.
func NewMarkdownRenderer() *MarkdownRenderer {
	md := goldmark.New(
		goldmark.WithExtensions(
			extension.GFM,
			highlighting.NewHighlighting(
				highlighting.WithStyle("dracula"),
				highlighting.WithFormatOptions(
					chromahtml.WithClasses(false),
				),
			),
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
		),
		goldmark.WithRendererOptions(
			html.WithUnsafe(),
		),
	)
	return &MarkdownRenderer{md: md}
}

// RenderHTML transforms wikilinks and renders Markdown to HTML.
func (r *MarkdownRenderer) RenderHTML(raw string, docs []model.Doc) (string, error) {
	return r.RenderHTMLWithAssets(raw, docs, nil)
}

// RenderHTMLWithAssets transforms Obsidian image/canvas embeds, asset:// URLs, and wikilinks into HTML
// while protecting fenced/inline code spans and sanitizing unsafe HTML.
func (r *MarkdownRenderer) RenderHTMLWithAssets(raw string, docs []model.Doc, assetURLs map[string]string) (string, error) {
	return r.renderHTMLWithAssetsAndDepth(raw, docs, assetURLs, 0)
}

func (r *MarkdownRenderer) renderHTMLWithAssetsAndDepth(raw string, docs []model.Doc, assetURLs map[string]string, depth int) (string, error) {
	slugByKey := content.BuildDocLookup(docs)
	publishedDocs := make([]model.Doc, 0, len(docs))
	canvasDocs := make([]model.Doc, 0)
	canvasBySlug := make(map[string]model.Doc)
	for _, d := range docs {
		if !d.Published {
			continue
		}
		publishedDocs = append(publishedDocs, d)
		if content.IsCanvasDoc(d) {
			canvasDocs = append(canvasDocs, d)
			canvasBySlug[d.Slug] = d
		}
	}
	canvasLookup := content.BuildDocLookup(canvasDocs)
	var canvasWidgets []string

	segments := splitMarkdownCodeSegments(raw)
	var expandedBuf strings.Builder
	expandedBuf.Grow(len(raw))
	for _, seg := range segments {
		if seg.isCode {
			expandedBuf.WriteString(seg.text)
			continue
		}
		chunk := seg.text
		if len(assetURLs) > 0 || len(canvasDocs) > 0 {
			chunk = obsidianImgEmbedRe.ReplaceAllStringFunc(chunk, func(match string) string {
				parts := obsidianImgEmbedRe.FindStringSubmatch(match)
				if len(parts) < 2 {
					return match
				}
				target := strings.TrimSpace(parts[1])
				pipeText := ""
				if len(parts) > 2 {
					pipeText = strings.TrimSpace(parts[2])
				}

				if len(canvasDocs) > 0 {
					isCanvasTarget := strings.HasSuffix(strings.ToLower(target), ".canvas")
					if targetSlug, ok := content.ResolveDocLookup(canvasLookup, target); ok {
						if targetDoc, found := canvasBySlug[targetSlug]; found && (isCanvasTarget || resolveAssetMatch(target, assetURLs) == "") {
							if depth == 0 {
								rc, cErr := BuildRenderedCanvas(targetDoc, publishedDocs, assetURLs, r, depth+1)
								if cErr == nil {
									rc.Title = parseCanvasEmbedTitle(rc.Title, pipeText)
									idx := len(canvasWidgets)
									canvasWidgets = append(canvasWidgets, RenderCanvasWidgetHTML(rc, "embed"))
									return fmt.Sprintf("\n\n<div data-obsidian-canvas-placeholder=\"%d\"></div>\n\n", idx)
								}
							} else {
								label := parseCanvasEmbedTitle(targetDoc.Title, pipeText)
								return "[" + label + "](/docs/" + targetDoc.Slug + ")"
							}
						}
					}
				}

				if len(assetURLs) > 0 {
					alt := filepath.Base(target)
					if pipeText != "" {
						alt = pipeText
					}
					if resolved := resolveAssetMatch(target, assetURLs); resolved != "" {
						return "![" + alt + "](" + resolved + ")"
					}
				}
				return match
			})
		}
		if len(assetURLs) > 0 {
			chunk = assetKeyURLRe.ReplaceAllStringFunc(chunk, func(match string) string {
				if resolved, ok := assetURLs[match]; ok && resolved != "" {
					return resolved
				}
				return match
			})
		}
		chunk = replaceWikilinks(chunk, slugByKey)
		expandedBuf.WriteString(chunk)
	}

	var buf bytes.Buffer
	if err := r.md.Convert([]byte(expandedBuf.String()), &buf); err != nil {
		return "", err
	}
	sanitized, err := sanitizeRenderedHTML(buf.String())
	if err != nil {
		return "", err
	}
	for i, widget := range canvasWidgets {
		placeholder := fmt.Sprintf(`<div data-obsidian-canvas-placeholder="%d"></div>`, i)
		sanitized = strings.Replace(sanitized, placeholder, widget, 1)
	}
	return sanitized, nil
}

func parseCanvasEmbedTitle(defaultTitle, pipeText string) string {
	trimmed := strings.TrimSpace(pipeText)
	if trimmed == "" {
		return defaultTitle
	}
	parts := strings.Split(trimmed, "|")
	var kept []string
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if clean != "" {
			kept = append(kept, clean)
		}
	}
	if len(kept) > 0 && obsidianEmbedDimRe.MatchString(kept[len(kept)-1]) {
		kept = kept[:len(kept)-1]
	}
	if len(kept) > 0 {
		return strings.Join(kept, "|")
	}
	return defaultTitle
}

type mdSegment struct {
	text   string
	isCode bool
}

// splitMarkdownCodeSegments splits raw markdown into protected code segments (fenced code blocks
// and inline backtick code spans) and expandable non-code segments.
func splitMarkdownCodeSegments(raw string) []mdSegment {
	if raw == "" {
		return nil
	}
	var out []mdSegment
	var nonCode strings.Builder
	flushNonCode := func() {
		if nonCode.Len() > 0 {
			out = append(out, splitInlineCodeSpans(nonCode.String())...)
			nonCode.Reset()
		}
	}

	var (
		inFence   bool
		fenceChar byte
		fenceLen  int
		fenceBuf  strings.Builder
	)

	pos := 0
	for pos < len(raw) {
		lineEnd := strings.IndexByte(raw[pos:], '\n')
		var lineWithNL string
		if lineEnd < 0 {
			lineWithNL = raw[pos:]
			pos = len(raw)
		} else {
			lineWithNL = raw[pos : pos+lineEnd+1]
			pos += lineEnd + 1
		}
		line := strings.TrimRight(lineWithNL, "\r\n")

		if !inFence {
			if ch, n, ok := parseOpeningFence(line); ok {
				flushNonCode()
				inFence = true
				fenceChar = ch
				fenceLen = n
				fenceBuf.WriteString(lineWithNL)
				continue
			}
			nonCode.WriteString(lineWithNL)
			continue
		}

		fenceBuf.WriteString(lineWithNL)
		if isClosingFence(line, fenceChar, fenceLen) {
			out = append(out, mdSegment{text: fenceBuf.String(), isCode: true})
			fenceBuf.Reset()
			inFence = false
			fenceChar = 0
			fenceLen = 0
		}
	}

	if inFence && fenceBuf.Len() > 0 {
		out = append(out, mdSegment{text: fenceBuf.String(), isCode: true})
	}
	flushNonCode()
	return out
}

func parseOpeningFence(line string) (byte, int, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	// CommonMark: backtick fence info string cannot contain backticks.
	if ch == '`' && strings.IndexByte(trimmed[n:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, n, true
}

func isClosingFence(line string, fenceChar byte, minLen int) bool {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < minLen || trimmed[0] != fenceChar {
		return false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == fenceChar {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.Trim(trimmed[n:], " \t") == ""
}

func splitInlineCodeSpans(text string) []mdSegment {
	if text == "" || !strings.ContainsRune(text, '`') {
		if text == "" {
			return nil
		}
		return []mdSegment{{text: text, isCode: false}}
	}
	var out []mdSegment
	appendNonCode := func(s string) {
		if s == "" {
			return
		}
		if len(out) > 0 && !out[len(out)-1].isCode {
			out[len(out)-1].text += s
			return
		}
		out = append(out, mdSegment{text: s, isCode: false})
	}

	i := 0
	last := 0
	for i < len(text) {
		if text[i] != '`' {
			i++
			continue
		}
		// Count preceding backslashes; an odd number escapes the opening backtick.
		bs := 0
		for j := i - 1; j >= 0 && text[j] == '\\'; j-- {
			bs++
		}
		runEnd := i
		for runEnd < len(text) && text[runEnd] == '`' {
			runEnd++
		}
		runLen := runEnd - i
		if bs%2 == 1 {
			i = runEnd
			continue
		}
		closeEnd, ok := findClosingBacktickRun(text, runEnd, runLen)
		if !ok {
			i = runEnd
			continue
		}
		appendNonCode(text[last:i])
		out = append(out, mdSegment{text: text[i:closeEnd], isCode: true})
		last = closeEnd
		i = closeEnd
	}
	appendNonCode(text[last:])
	return out
}

func findClosingBacktickRun(text string, start, targetLen int) (int, bool) {
	i := start
	for i < len(text) {
		if text[i] == '\n' {
			// Stop at a blank line (paragraph boundary).
			j := i + 1
			for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r') {
				j++
			}
			if j < len(text) && text[j] == '\n' {
				return 0, false
			}
			i++
			continue
		}
		if text[i] != '`' {
			i++
			continue
		}
		end := i
		for end < len(text) && text[end] == '`' {
			end++
		}
		if end-i == targetLen {
			return end, true
		}
		i = end
	}
	return 0, false
}

var blockedHTMLElements = map[string]bool{
	"script":    true,
	"style":     true,
	"iframe":    true,
	"object":    true,
	"embed":     true,
	"form":      true,
	"input":     true,
	"textarea":  true,
	"select":    true,
	"button":    true,
	"meta":      true,
	"link":      true,
	"base":      true,
	"svg":       true,
	"math":      true,
	"noscript":  true,
	"template":  true,
	"applet":    true,
	"frame":     true,
	"frameset":  true,
	"plaintext": true,
	"xmp":       true,
}

var urlBearingAttrs = map[string]bool{
	"href":       true,
	"src":        true,
	"xlink:href": true,
	"action":     true,
	"poster":     true,
	"data":       true,
	"cite":       true,
	"background": true,
}

var cssCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)

func sanitizeRenderedHTML(rawHTML string) (string, error) {
	ctxNode := &xhtml.Node{
		Type:     xhtml.ElementNode,
		DataAtom: atom.Body,
		Data:     "body",
	}
	nodes, err := xhtml.ParseFragment(strings.NewReader(rawHTML), ctxNode)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	for _, n := range nodes {
		if sanitizeHTMLNode(n) {
			if err := xhtml.Render(&out, n); err != nil {
				return "", err
			}
		}
	}
	return out.String(), nil
}

func sanitizeHTMLNode(n *xhtml.Node) bool {
	if n == nil {
		return false
	}
	if n.Type == xhtml.ElementNode {
		tag := strings.ToLower(strings.TrimSpace(n.Data))
		if blockedHTMLElements[tag] {
			return false
		}
		if len(n.Attr) > 0 {
			filtered := n.Attr[:0]
			for _, attr := range n.Attr {
				key := strings.ToLower(strings.TrimSpace(attr.Key))
				if strings.HasPrefix(key, "on") || key == "srcdoc" || key == "formaction" {
					continue
				}
				if key == "style" && isUnsafeCSSStyle(attr.Val) {
					continue
				}
				if key == "srcset" && !isSafeSrcSet(attr.Val) {
					continue
				}
				if urlBearingAttrs[key] && !isSafeURLAttr(key, attr.Val) {
					continue
				}
				filtered = append(filtered, attr)
			}
			n.Attr = filtered
		}
	}

	for child := n.FirstChild; child != nil; {
		next := child.NextSibling
		if !sanitizeHTMLNode(child) {
			n.RemoveChild(child)
		}
		child = next
	}
	return true
}

func isUnsafeCSSStyle(val string) bool {
	cleaned := cssCommentRe.ReplaceAllString(val, "")
	cleaned = strings.ReplaceAll(cleaned, "\\", "")
	cleaned = stripControlAndWhitespace(cleaned)
	lower := strings.ToLower(cleaned)
	for _, needle := range []string{"expression(", "javascript:", "vbscript:", "behavior:", "-moz-binding", "url("} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func isSafeSrcSet(val string) bool {
	for _, entry := range strings.Split(val, ",") {
		fields := strings.Fields(strings.TrimSpace(entry))
		if len(fields) == 0 {
			continue
		}
		if !isSafeURLAttr("src", fields[0]) {
			return false
		}
	}
	return true
}

func isSafeURLAttr(attrName, raw string) bool {
	normalized := stripControlAndWhitespace(raw)
	if normalized == "" {
		return true
	}
	lower := strings.ToLower(normalized)
	colon := strings.IndexByte(lower, ':')
	if colon < 0 {
		return true
	}
	// A colon after '/', '?', or '#' belongs to path/query/fragment, not a URL scheme.
	if sep := strings.IndexAny(lower, "/?#"); sep >= 0 && sep < colon {
		return true
	}
	scheme := lower[:colon]
	switch scheme {
	case "http", "https", "mailto", "tel":
		return true
	case "javascript", "vbscript":
		return false
	case "data":
		if attrName != "src" && attrName != "poster" {
			return false
		}
		for _, safePrefix := range []string{
			"data:image/png;",
			"data:image/png,",
			"data:image/jpeg;",
			"data:image/jpeg,",
			"data:image/jpg;",
			"data:image/jpg,",
			"data:image/gif;",
			"data:image/gif,",
			"data:image/webp;",
			"data:image/webp,",
			"data:image/avif;",
			"data:image/avif,",
		} {
			if strings.HasPrefix(lower, safePrefix) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func stripControlAndWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r <= 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func replaceWikilinks(text string, slugByKey map[string]string) string {
	matches := wikilinkReplacerRe.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var out strings.Builder
	out.Grow(len(text))
	last := 0
	for _, idx := range matches {
		if len(idx) < 8 || idx[0] < 0 || idx[1] < 0 {
			continue
		}
		// Skip ![[image.png]] embeds that were not resolved to an asset URL.
		if idx[0] > 0 && text[idx[0]-1] == '!' {
			continue
		}
		out.WriteString(text[last:idx[0]])
		target := strings.TrimSpace(text[idx[2]:idx[3]])
		anchor := ""
		if idx[4] >= 0 && idx[5] >= 0 {
			if rawAnchor := strings.TrimSpace(text[idx[4]:idx[5]]); rawAnchor != "" {
				anchor = "#" + content.Slugify(rawAnchor)
			}
		}
		label := target
		if strings.Contains(target, "/") {
			label = filepath.Base(target)
		}
		if idx[6] >= 0 && idx[7] >= 0 {
			if rawAlias := strings.TrimSpace(text[idx[6]:idx[7]]); rawAlias != "" {
				label = rawAlias
			}
		}
		resolvedSlug := content.NormalizeWikiTargetSlug(target)
		if resolvedSlug == "" {
			resolvedSlug = content.Slugify(target)
		}
		if s, ok := content.ResolveDocLookup(slugByKey, target); ok {
			resolvedSlug = s
		}
		out.WriteString("[" + label + "](/docs/" + resolvedSlug + anchor + ")")
		last = idx[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

// WordCount returns the number of whitespace-separated words in markdown text.
func WordCount(raw string) int {
	return len(strings.Fields(raw))
}

// ReadingTimeMinutes returns estimated reading minutes (220 wpm, minimum 1).
func ReadingTimeMinutes(raw string) int {
	words := WordCount(raw)
	if words == 0 {
		return 1
	}
	mins := int(math.Ceil(float64(words) / 220.0))
	if mins < 1 {
		return 1
	}
	return mins
}

func resolveAssetMatch(target string, assetURLs map[string]string) string {
	candidates := []string{
		target,
		strings.ToLower(target),
		filepath.Base(target),
		strings.ToLower(filepath.Base(target)),
		content.Slugify(target),
		content.Slugify(filepath.Base(target)),
	}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if u, ok := assetURLs[cand]; ok && u != "" {
			return u
		}
	}
	return ""
}
