package render

import (
	"bytes"
	"math"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/model"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
)

var (
	wikilinkReplacerRe = regexp.MustCompile(`\[\[([^\]|#]+)(?:#([^\]|]+))?(?:\|([^\]]+))?\]\]`)
	obsidianImgEmbedRe = regexp.MustCompile(`!\[\[([^\]|#]+)(?:\|([^\]]+))?\]\]`)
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

// RenderHTMLWithAssets transforms Obsidian image embeds, asset:// URLs, and wikilinks into HTML.
func (r *MarkdownRenderer) RenderHTMLWithAssets(raw string, docs []model.Doc, assetURLs map[string]string) (string, error) {
	slugByKey := content.BuildDocLookup(docs)

	expanded := raw
	if len(assetURLs) > 0 {
		expanded = obsidianImgEmbedRe.ReplaceAllStringFunc(expanded, func(match string) string {
			parts := obsidianImgEmbedRe.FindStringSubmatch(match)
			if len(parts) < 2 {
				return match
			}
			target := strings.TrimSpace(parts[1])
			alt := filepath.Base(target)
			if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
				alt = strings.TrimSpace(parts[2])
			}
			if resolved := resolveAssetMatch(target, assetURLs); resolved != "" {
				return "![" + alt + "](" + resolved + ")"
			}
			return match
		})
		expanded = assetKeyURLRe.ReplaceAllStringFunc(expanded, func(match string) string {
			if resolved, ok := assetURLs[match]; ok && resolved != "" {
				return resolved
			}
			return match
		})
	}

	expanded = replaceWikilinks(expanded, slugByKey)

	var buf bytes.Buffer
	if err := r.md.Convert([]byte(expanded), &buf); err != nil {
		return "", err
	}
	return buf.String(), nil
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
