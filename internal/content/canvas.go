package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/model"
)

// CanvasDocument represents an Obsidian JSON Canvas 1.0 document.
type CanvasDocument struct {
	Nodes []CanvasNode `json:"nodes,omitempty"`
	Edges []CanvasEdge `json:"edges,omitempty"`
}

// CanvasNode represents a single node inside a JSON Canvas document.
type CanvasNode struct {
	ID              string  `json:"id"`
	Type            string  `json:"type"`
	X               float64 `json:"x"`
	Y               float64 `json:"y"`
	Width           float64 `json:"width"`
	Height          float64 `json:"height"`
	Color           string  `json:"color,omitempty"`
	Text            string  `json:"text,omitempty"`
	File            string  `json:"file,omitempty"`
	Subpath         string  `json:"subpath,omitempty"`
	URL             string  `json:"url,omitempty"`
	Label           string  `json:"label,omitempty"`
	Background      string  `json:"background,omitempty"`
	BackgroundStyle string  `json:"backgroundStyle,omitempty"`
}

// CanvasEdge represents a directional edge between two CanvasNode items.
type CanvasEdge struct {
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

// IsCanvasDoc reports whether d is an Obsidian Canvas document.
func IsCanvasDoc(d model.Doc) bool {
	return strings.EqualFold(strings.TrimSpace(d.Format), "canvas") ||
		strings.HasSuffix(strings.ToLower(strings.TrimSpace(d.SourceFilePath)), ".canvas")
}

// ParseCanvas parses a JSON Canvas 1.0 payload.
func ParseCanvas(raw string) (CanvasDocument, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return CanvasDocument{}, errors.New("parse canvas: expected JSON object")
	}
	var doc CanvasDocument
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return CanvasDocument{}, fmt.Errorf("parse canvas: %w", err)
	}
	return doc, nil
}

// ExtractCanvasDocLinks extracts unique documentation target slugs from a JSON Canvas payload.
func ExtractCanvasDocLinks(raw string) []string {
	doc, err := ParseCanvas(raw)
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(slug string) {
		if slug != "" && !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}

	for _, node := range doc.Nodes {
		switch strings.ToLower(strings.TrimSpace(node.Type)) {
		case "file":
			target := strings.TrimSpace(node.File)
			if target == "" {
				continue
			}
			lower := strings.ToLower(target)
			if strings.HasPrefix(lower, "asset://") ||
				strings.HasPrefix(lower, "http://") ||
				strings.HasPrefix(lower, "https://") {
				continue
			}
			if _, isAtt := attachmentKindForExt(filepath.Ext(target)); isAtt {
				continue
			}
			target = stripMarkdownExt(target)
			add(NormalizeWikiTargetSlug(target))
		case "text":
			for _, slug := range ExtractDocLinks(node.Text) {
				add(slug)
			}
		}
	}

	sort.Strings(out)
	return out
}

// ExtractCanvasPlainText collects human-readable text from a JSON Canvas document.
func ExtractCanvasPlainText(raw string) string {
	doc, err := ParseCanvas(raw)
	if err != nil {
		return ""
	}
	var parts []string
	appendNonEmpty := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	for _, node := range doc.Nodes {
		switch strings.ToLower(strings.TrimSpace(node.Type)) {
		case "text":
			appendNonEmpty(node.Text)
		case "group":
			appendNonEmpty(node.Label)
		case "file":
			base := filepath.Base(strings.TrimSpace(strings.ReplaceAll(node.File, "\\", "/")))
			if base != "" && base != "." && base != "/" {
				ext := filepath.Ext(base)
				appendNonEmpty(strings.TrimSuffix(base, ext))
			}
		case "link":
			appendNonEmpty(node.URL)
		}
	}
	for _, edge := range doc.Edges {
		appendNonEmpty(edge.Label)
	}
	return strings.Join(parts, "\n")
}

// RewriteCanvasAttachments stages local media referenced inside a canvas and rewrites paths to asset://obs-... keys.
func RewriteCanvasAttachments(
	raw, sourceFilePath string,
	isPublic bool,
	resolver *attachmentResolver,
	stagedByPath map[string]*stagedAttachment,
	publicAssetKeys map[string]bool,
) string {
	doc, err := ParseCanvas(raw)
	if err != nil {
		return raw
	}
	changed := false

	for i := range doc.Nodes {
		node := &doc.Nodes[i]
		switch strings.ToLower(strings.TrimSpace(node.Type)) {
		case "text":
			rewritten := rewriteBodyWithResolver(node.Text, sourceFilePath, isPublic, resolver, stagedByPath, publicAssetKeys)
			if rewritten != node.Text {
				node.Text = rewritten
				changed = true
			}
		case "file":
			target := strings.TrimSpace(node.File)
			if target == "" {
				continue
			}
			lower := strings.ToLower(target)
			if strings.HasPrefix(lower, "asset://") ||
				strings.HasPrefix(lower, "http://") ||
				strings.HasPrefix(lower, "https://") {
				continue
			}
			if _, ok := attachmentKindForExt(filepath.Ext(target)); !ok {
				continue
			}
			att := stageAttachmentFile(cleanLocalTarget(target), sourceFilePath, isPublic, resolver, stagedByPath, publicAssetKeys)
			if att != nil && att.assetKey != node.File {
				node.File = att.assetKey
				changed = true
			}
		case "group":
			bg := strings.TrimSpace(node.Background)
			if bg == "" {
				continue
			}
			lower := strings.ToLower(bg)
			if strings.HasPrefix(lower, "asset://") ||
				strings.HasPrefix(lower, "http://") ||
				strings.HasPrefix(lower, "https://") {
				continue
			}
			if kind, ok := attachmentKindForExt(filepath.Ext(bg)); !ok || kind != "image" {
				continue
			}
			att := stageAttachmentFile(cleanLocalTarget(bg), sourceFilePath, isPublic, resolver, stagedByPath, publicAssetKeys)
			if att != nil && att.assetKey != node.Background {
				node.Background = att.assetKey
				changed = true
			}
		}
	}

	if !changed {
		return raw
	}
	marshaled, mErr := json.Marshal(doc)
	if mErr != nil {
		return raw
	}
	return string(marshaled)
}

func stripMarkdownExt(target string) string {
	lower := strings.ToLower(target)
	if strings.HasSuffix(lower, ".mdx") {
		return target[:len(target)-4]
	}
	if strings.HasSuffix(lower, ".md") {
		return target[:len(target)-3]
	}
	return target
}
