package render

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestBuildRenderedCanvasCoversAllNodeTypesAndSanitizes(t *testing.T) {
	md := NewMarkdownRenderer()
	docs := []model.Doc{
		{
			ID:        "v2-arch",
			Slug:      "v2/architecture",
			Title:     "Architecture",
			Category:  "v2",
			Format:    "markdown",
			Published: true,
			Body:      "# Full Note\n\nComplete **target** body with [[Overview]].",
		},
		{
			ID:        "overview",
			Slug:      "overview",
			Title:     "Overview",
			Category:  "root",
			Format:    "markdown",
			Published: true,
			Body:      "Overview note.",
		},
		{
			ID:        "secret-draft",
			Slug:      "v2/secret-draft",
			Title:     "Secret Draft",
			Category:  "v2",
			Format:    "markdown",
			Published: false,
			Body:      "PRIVATE_CANVAS_BODY",
		},
		{
			ID:        "sub-board",
			Slug:      "v2/sub-board",
			Title:     "Sub Board",
			Category:  "v2",
			Format:    "canvas",
			Published: true,
			Body:      `{"nodes":[{"id":"s1","type":"text","x":0,"y":0,"width":200,"height":100,"text":"Nested"}],"edges":[]}`,
		},
	}

	canvasDoc := model.Doc{
		ID:        "main-board",
		Slug:      "v2/main-board",
		Title:     "Main Board",
		Category:  "v2",
		Format:    "canvas",
		Published: true,
		Body: `{
			"nodes": [
				{"id":"t1","type":"text","x":0,"y":0,"width":260,"height":140,"color":"4","text":"Hello </script><script>alert(1)</script> **world**"},
				{"id":"f-doc","type":"file","x":300,"y":0,"width":320,"height":240,"file":"Vault/Docs/v2/Architecture.md","subpath":"#Full Note"},
				{"id":"f-img","type":"file","x":660,"y":0,"width":240,"height":180,"file":"asset://obs-img1"},
				{"id":"f-canvas","type":"file","x":0,"y":280,"width":260,"height":140,"file":"Sub Board.canvas"},
				{"id":"f-priv","type":"file","x":300,"y":280,"width":260,"height":140,"file":"Vault/Private/Secret Draft.md"},
				{"id":"l-good","type":"link","x":600,"y":280,"width":240,"height":120,"url":"https://www.example.com/guide"},
				{"id":"l-bad","type":"link","x":600,"y":440,"width":240,"height":120,"url":"javascript:alert(1)"},
				{"id":"g1","type":"group","x":-20,"y":-20,"width":940,"height":600,"color":"#22d3ee","label":"System","background":"asset://obs-bg1","backgroundStyle":"repeat"}
			],
			"edges": [
				{"id":"e1","fromNode":"t1","toNode":"f-doc","color":"5","label":"explains"},
				{"id":"e-bad","fromNode":"t1","toNode":"missing-node","label":"skip"}
			]
		}`,
	}
	docs = append(docs, canvasDoc)

	assets := map[string]string{
		"asset://obs-img1": "/media/uploads/img1.png",
		"asset://obs-bg1":  "/media/uploads/bg1.png",
	}

	rc, err := BuildRenderedCanvas(canvasDoc, docs, assets, md, 0)
	if err != nil {
		t.Fatalf("BuildRenderedCanvas: %v", err)
	}
	if len(rc.Nodes) != 8 || len(rc.Edges) != 1 {
		t.Fatalf("expected 8 nodes and 1 valid edge, got %d/%d", len(rc.Nodes), len(rc.Edges))
	}

	byID := make(map[string]RenderedCanvasNode, len(rc.Nodes))
	for _, n := range rc.Nodes {
		byID[n.ID] = n
	}
	if strings.Contains(strings.ToLower(byID["t1"].HTML), "<script") {
		t.Fatalf("expected script stripped from text node HTML, got %s", byID["t1"].HTML)
	}
	if byID["f-doc"].FileKind != "doc" || byID["f-doc"].DocHref != "/docs/v2/architecture#full-note" {
		t.Fatalf("unexpected doc file node: %+v", byID["f-doc"])
	}
	if !strings.Contains(byID["f-doc"].HTML, "Complete <strong>target</strong> body") {
		t.Fatalf("expected full target note HTML in file node, got %s", byID["f-doc"].HTML)
	}
	if byID["f-img"].FileKind != "image" || byID["f-img"].MediaURL != "/media/uploads/img1.png" {
		t.Fatalf("unexpected image file node: %+v", byID["f-img"])
	}
	if byID["f-canvas"].FileKind != "canvas" || !strings.Contains(byID["f-canvas"].HTML, "/docs/v2/sub-board") {
		t.Fatalf("unexpected nested canvas node: %+v", byID["f-canvas"])
	}
	if byID["f-priv"].FileKind != "missing" || strings.Contains(byID["f-priv"].FilePath, "Vault/Private") {
		t.Fatalf("expected unpublished file node sanitized as missing basename, got %+v", byID["f-priv"])
	}
	if byID["l-good"].URL != "https://www.example.com/guide" || byID["l-good"].LinkDomain != "example.com" {
		t.Fatalf("unexpected safe link node: %+v", byID["l-good"])
	}
	if byID["l-bad"].URL != "" {
		t.Fatalf("expected javascript URL rejected, got %+v", byID["l-bad"])
	}
	if byID["g1"].BackgroundURL != "/media/uploads/bg1.png" || byID["g1"].BackgroundStyle != "repeat" {
		t.Fatalf("unexpected group node: %+v", byID["g1"])
	}
	if rc.Edges[0].FromEnd != "none" || rc.Edges[0].ToEnd != "arrow" {
		t.Fatalf("unexpected edge defaults: %+v", rc.Edges[0])
	}

	widget := RenderCanvasWidgetHTML(rc, "standalone")
	if strings.Contains(widget, "</script><script>") {
		t.Fatalf("widget must escape script close tags in JSON payload")
	}
	if strings.Contains(strings.ToLower(widget), "<iframe") {
		t.Fatalf("widget must never emit iframes")
	}
	if strings.Contains(widget, "PRIVATE_CANVAS_BODY") {
		t.Fatalf("widget must never leak unpublished note content")
	}
}

func TestMarkdownEmbedsCanvasWithoutAssetsAndPreventsRecursion(t *testing.T) {
	md := NewMarkdownRenderer()
	docs := []model.Doc{
		{
			ID:        "note-a",
			Slug:      "v2/note-a",
			Title:     "Note A",
			Category:  "v2",
			Format:    "markdown",
			Published: true,
			Body:      "Intro.\n\n![[Board.canvas|Architecture Map|800]]\n\n<script>alert(1)</script>",
		},
		{
			ID:        "board",
			Slug:      "v2/board",
			Title:     "Board",
			Category:  "v2",
			Format:    "canvas",
			Published: true,
			Body:      `{"nodes":[{"id":"n1","type":"file","x":0,"y":0,"width":260,"height":140,"file":"v2/Note A.md"}],"edges":[]}`,
		},
	}

	rendered, err := md.RenderHTMLWithAssets(docs[0].Body, docs, nil)
	if err != nil {
		t.Fatalf("RenderHTMLWithAssets: %v", err)
	}
	if !strings.Contains(rendered, `data-obsidian-canvas`) || !strings.Contains(rendered, `data-canvas-mode="embed"`) {
		t.Fatalf("expected embedded canvas widget HTML, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, `Architecture Map`) {
		t.Fatalf("expected custom alias title in embedded canvas, got:\n%s", rendered)
	}
	if strings.Contains(strings.ToLower(rendered), "<script>alert(1)</script>") {
		t.Fatalf("expected markdown <script> sanitized, got:\n%s", rendered)
	}
	// Inside the embedded canvas's file node (depth 1), Note A's ![[Board.canvas]] must degrade to a link, not recurse infinitely.
	if !strings.Contains(rendered, `/docs/v2/board`) {
		t.Fatalf("expected recursive embed degraded to doc link, got:\n%s", rendered)
	}
}

func TestBuilderBuildsCanvasDocsEmbedsAndInvalidatesIncrementalCache(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	targetDoc := model.Doc{
		ID:        "v2-target",
		Slug:      "v2/target",
		Title:     "Target Note",
		Category:  "v2",
		Format:    "markdown",
		Published: true,
		Body:      "Initial target content.",
		UpdatedAt: "2026-12-14T12:00:00Z",
	}
	canvasDoc := model.Doc{
		ID:             "v2-map",
		Slug:           "v2/map",
		Title:          "Map",
		Category:       "v2",
		Format:         "canvas",
		Published:      true,
		SourceFilePath: "v2/Map.canvas",
		Body:           `{"nodes":[{"id":"n1","type":"file","x":0,"y":0,"width":300,"height":200,"file":"v2/Target.md"},{"id":"n2","type":"text","x":340,"y":0,"width":260,"height":140,"text":"Notes for [[v2/Target]]"}],"edges":[{"id":"e1","fromNode":"n1","toNode":"n2","label":"links"}]}`,
		Links:          []string{"v2-target"},
		UpdatedAt:      "2026-12-14T12:00:00Z",
	}
	guideDoc := model.Doc{
		ID:        "guide",
		Slug:      "guide",
		Title:     "Guide",
		Category:  "root",
		Format:    "markdown",
		Published: true,
		Body:      "See board:\n\n![[Map.canvas]]",
		Links:     []string{"v2-map"},
		UpdatedAt: "2026-12-14T12:00:00Z",
	}
	for _, d := range []model.Doc{targetDoc, canvasDoc, guideDoc} {
		if _, err := repo.UpsertDoc(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)
	cfg := templates.SiteConfig{OwnerName: "Sample User", SiteTitle: "Sample Site"}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	if _, err := builder.Build(ctx, BuildOptions{OutDir: outDir, CacheDir: cacheDir, Config: cfg, Now: now}); err != nil {
		t.Fatalf("initial Build: %v", err)
	}

	canvasHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "docs/v2/map/index.html"))
	if err != nil {
		t.Fatalf("read canvas doc HTML: %v", err)
	}
	canvasHTML := string(canvasHTMLBytes)
	if !strings.Contains(canvasHTML, `data-obsidian-canvas`) || !strings.Contains(canvasHTML, "Initial target content.") {
		t.Fatalf("expected standalone canvas page with rendered target note, got:\n%s", canvasHTML)
	}

	guideHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "docs/guide/index.html"))
	if err != nil {
		t.Fatalf("read guide doc HTML: %v", err)
	}
	if !strings.Contains(string(guideHTMLBytes), `data-canvas-mode="embed"`) {
		t.Fatalf("expected embedded canvas on guide page")
	}

	targetHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "docs/v2/target/index.html"))
	if err != nil {
		t.Fatalf("read target doc HTML: %v", err)
	}
	if strings.Contains(string(targetHTMLBytes), `{"nodes":`) {
		t.Fatalf("backlink excerpt must use plain text, not raw canvas JSON")
	}

	pagesRaw, err := os.ReadFile(filepath.Join(outDir, "data/docs-pages.json"))
	if err != nil {
		t.Fatalf("read docs-pages.json: %v", err)
	}
	var payload DocsPagesPayload
	if err := json.Unmarshal(pagesRaw, &payload); err != nil {
		t.Fatalf("unmarshal docs-pages.json: %v", err)
	}
	foundCanvasFormat := false
	for _, p := range payload.Pages {
		if p.Slug == "v2/map" && p.Format == "canvas" {
			foundCanvasFormat = true
		}
	}
	if !foundCanvasFormat {
		t.Fatalf("expected v2/map with format=canvas in docs-pages.json, got %+v", payload.Pages)
	}

	// Updating targetDoc must invalidate cached docs/v2/map/index.html and docs/guide/index.html via rd.HTML hash!
	targetDoc.Body = "Updated target content v2."
	targetDoc.UpdatedAt = "2026-12-14T12:05:00Z"
	if _, err := repo.UpsertDoc(ctx, targetDoc); err != nil {
		t.Fatal(err)
	}
	if _, err := builder.Build(ctx, BuildOptions{OutDir: outDir, CacheDir: cacheDir, Config: cfg, Now: now.Add(time.Minute)}); err != nil {
		t.Fatalf("incremental Build: %v", err)
	}
	updatedCanvasHTML, err := os.ReadFile(filepath.Join(outDir, "docs/v2/map/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedCanvasHTML), "Updated target content v2.") {
		t.Fatalf("expected incremental rebuild of canvas page when target note changed")
	}
}
