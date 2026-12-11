package render

import (
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestMarkdownRendererSanitizesUnsafeHTMLPreservesSafeHTML(t *testing.T) {
	r := NewMarkdownRenderer()

	raw := strings.Join([]string{
		"Paragraph with <br> and <kbd>Ctrl+C</kbd>.",
		"",
		`<details open ontoggle="alert(1)"><summary onclick="alert(2)">Toggle</summary><p>Safe inner text</p></details>`,
		"",
		`<img src="/media/pic.png" alt="safe" onerror="alert(1)">`,
		`<img src="data:image/png;base64,iVBORw0KGgo=" alt="inline-png">`,
		`<img src="data:text/html,<script>alert(1)</script>" alt="bad-data">`,
		`<img src="data:image/svg+xml,<svg onload=alert(1)>" alt="bad-svg-data">`,
		"",
		`<a href="https://example.com" onclick="alert(1)">Safe Link</a>`,
		`<a href="javascript:alert(1)">JS Link</a>`,
		`<a href="JaVaScRiPt:alert(1)">Case JS Link</a>`,
		`<a href="&#106;avascript:alert(1)">Entity JS Link</a>`,
		`<a href="java&#x09;script:alert(1)">Tab JS Link</a>`,
		`<a href="vbscript:msgbox(1)">VBS Link</a>`,
		`<a href="data:text/html,<script>alert(1)</script>">Data HTML Link</a>`,
		"",
		`<script>alert("xss")</script>`,
		`<style>body{display:none}</style>`,
		`<iframe src="https://evil.example/embed"></iframe>`,
		`<object data="https://evil.example/x.swf"></object>`,
		`<embed src="https://evil.example/x.swf">`,
		`<form action="/steal"><input type="text" name="secret"></form>`,
		`<svg onload="alert(1)"><circle cx="5" cy="5" r="4"></circle></svg>`,
		"",
		"```html",
		"<script>console.log('literal code example')</script>",
		"```",
	}, "\n")

	out, err := r.RenderHTML(raw, nil)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}

	// Safe elements & attributes must be preserved.
	for _, want := range []string{
		"<br",
		"<kbd>Ctrl+C</kbd>",
		"<details open=",
		"<summary>Toggle</summary>",
		"Safe inner text",
		`src="/media/pic.png"`,
		`alt="safe"`,
		`src="data:image/png;base64,iVBORw0KGgo="`,
		`href="https://example.com"`,
		"Safe Link",
		"JS Link",
		// Code fence <script> stays safely escaped as text inside code block.
		"&lt;",
		"console",
		"literal code example",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected rendered HTML to contain %q, got:\n%s", want, out)
		}
	}

	// Dangerous tags, event handlers, and unsafe URLs must be stripped.
	for _, unwanted := range []string{
		"<script",
		"<style",
		"<iframe",
		"<object",
		"<embed",
		"<form",
		"<input",
		"<svg",
		"ontoggle",
		"onclick",
		"onerror",
		"javascript:",
		"vbscript:",
		"data:text/html",
		"data:image/svg+xml",
	} {
		if strings.Contains(strings.ToLower(out), unwanted) {
			t.Fatalf("rendered HTML must not contain %q, got:\n%s", unwanted, out)
		}
	}
}

func TestMarkdownRendererProtectsCodeFencesAndInlineSpansFromExpansion(t *testing.T) {
	r := NewMarkdownRenderer()
	docs := []model.Doc{
		{ID: "doc-target", Slug: "guides/target-note", Title: "Target Note", Published: true},
	}
	assets := map[string]string{
		"diagram.png":      "/media/uploads/diagram.png",
		"asset://art-123":  "/media/uploads/art-123.png",
	}

	raw := strings.Join([]string{
		"Live embeds: ![[diagram.png|Arch]] and ![inline](asset://art-123) and [[Target Note]].",
		"",
		"Inline code: `![[diagram.png]]`, `asset://art-123`, `[[Target Note]]`, `` `[[Target Note]]` ``.",
		"",
		"Escaped backtick before link: \\`[[Target Note]].",
		"",
		"```markdown",
		"![[diagram.png]]",
		"asset://art-123",
		"[[Target Note]]",
		"```",
		"",
		"~~~~markdown",
		"```",
		"[[Target Note]]",
		"asset://art-123",
		"```",
		"~~~~",
		"",
		"Unclosed `backtick in first paragraph",
		"",
		"Second paragraph expands [[Target Note]].",
	}, "\n")

	out, err := r.RenderHTMLWithAssets(raw, docs, assets)
	if err != nil {
		t.Fatalf("RenderHTMLWithAssets: %v", err)
	}

	// Live expansions worked.
	if !strings.Contains(out, `<img src="/media/uploads/diagram.png" alt="Arch"`) {
		t.Fatalf("expected live ![[diagram.png]] expansion, got:\n%s", out)
	}
	if !strings.Contains(out, `<img src="/media/uploads/art-123.png" alt="inline"`) {
		t.Fatalf("expected live asset://art-123 expansion, got:\n%s", out)
	}
	if count := strings.Count(out, `href="/docs/guides/target-note"`); count != 3 {
		t.Fatalf("expected exactly 3 live wikilink expansions (paragraph 1, escaped backtick, paragraph after unclosed backtick), got %d in:\n%s", count, out)
	}

	// Code spans and fences kept literal syntax unexpanded.
	for _, literal := range []string{
		"<code>![[diagram.png]]</code>",
		"<code>asset://art-123</code>",
		"<code>[[Target Note]]</code>",
		"<code>`[[Target Note]]`</code>",
		"![[diagram.png]]",
		"asset://art-123",
		"[[Target Note]]",
	} {
		if !strings.Contains(out, literal) {
			t.Fatalf("expected literal %q preserved inside code, got:\n%s", literal, out)
		}
	}
}
