package content

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestParseCanvasAndExtractLinks(t *testing.T) {
	if _, err := ParseCanvas(`not json`); err == nil {
		t.Fatal("expected error for invalid canvas JSON")
	}
	if _, err := ParseCanvas(`[]`); err == nil {
		t.Fatal("expected error for array JSON")
	}
	empty, err := ParseCanvas(`{}`)
	if err != nil {
		t.Fatalf("ParseCanvas empty object: %v", err)
	}
	if len(empty.Nodes) != 0 || len(empty.Edges) != 0 {
		t.Fatalf("expected empty canvas, got %+v", empty)
	}

	raw := `{
		"nodes": [
			{"id":"n1","type":"file","x":0,"y":0,"width":300,"height":200,"file":"Vault/Docs/v2/Architecture.md"},
			{"id":"n2","type":"file","x":350,"y":0,"width":280,"height":180,"file":"diagrams/flow.png"},
			{"id":"n3","type":"text","x":0,"y":240,"width":300,"height":160,"text":"See [[Overview]] and ![[Board.canvas]] and ![[pic.jpg]]."},
			{"id":"n4","type":"file","x":350,"y":240,"width":280,"height":160,"file":"asset://obs-abc123"},
			{"id":"n5","type":"link","x":700,"y":0,"width":240,"height":120,"url":"https://example.com"},
			{"id":"g1","type":"group","x":-20,"y":-20,"width":800,"height":500,"label":"Core System"}
		],
		"edges": [
			{"id":"e1","fromNode":"n1","toNode":"n3","label":"reads"}
		]
	}`

	doc, err := ParseCanvas(raw)
	if err != nil {
		t.Fatalf("ParseCanvas valid: %v", err)
	}
	if len(doc.Nodes) != 6 || len(doc.Edges) != 1 {
		t.Fatalf("unexpected node/edge counts: %d/%d", len(doc.Nodes), len(doc.Edges))
	}

	links := ExtractCanvasDocLinks(raw)
	want := []string{"board-canvas", "overview", "vault/docs/v2/architecture"}
	if !slices.Equal(links, want) {
		t.Fatalf("ExtractCanvasDocLinks = %v, want %v", links, want)
	}

	plain := ExtractCanvasPlainText(raw)
	for _, snippet := range []string{"Architecture", "Core System", "https://example.com", "reads"} {
		if !strings.Contains(plain, snippet) {
			t.Fatalf("expected plain text to contain %q, got %q", snippet, plain)
		}
	}
}

func TestSyncObsidianDocsFolderIncludesCanvasAndDisambiguates(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	docsDir := filepath.Join(tmpDir, "docs")
	v2Dir := filepath.Join(docsDir, "v2")
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	// Same basename architecture.md and architecture.canvas should disambiguate cleanly.
	mdPath := filepath.Join(v2Dir, "Architecture.md")
	canvasSamePath := filepath.Join(v2Dir, "Architecture.canvas")
	canvasStandalonePath := filepath.Join(v2Dir, "System Map.canvas")
	overviewPath := filepath.Join(docsDir, "Overview.md")

	if err := os.WriteFile(overviewPath, []byte("---\ntitle: Overview\n---\nEmbed board:\n\n![[System Map.canvas]]\n\nAnd link [[v2/Architecture]]."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mdPath, []byte("---\ntitle: Architecture\n---\nCore pipeline."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canvasSamePath, []byte(`{"nodes":[{"id":"n1","type":"file","x":0,"y":0,"width":280,"height":160,"file":"Docs/v2/Architecture.md"}],"edges":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canvasStandalonePath, []byte(`{"nodes":[{"id":"n1","type":"file","x":0,"y":0,"width":280,"height":160,"file":"Overview.md"},{"id":"n2","type":"text","x":320,"y":0,"width":280,"height":160,"text":"Links [[v2/Architecture.canvas]]"}],"edges":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	res1, graph1, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-14T12:00:00Z")
	if err != nil {
		t.Fatalf("SyncObsidianDocsFolderWithResult: %v", err)
	}
	if res1.Synced != 4 || res1.Total != 4 {
		t.Fatalf("expected 4 synced docs, got %+v", res1)
	}

	allDocs, err := repo.ListDocs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bySlug := make(map[string]string, len(allDocs))
	for _, d := range allDocs {
		bySlug[d.Slug] = d.Format
		if !d.Published {
			t.Fatalf("expected doc %s to be published by default", d.Slug)
		}
	}
	if bySlug["v2/architecture"] != "markdown" {
		t.Fatalf("expected v2/architecture to remain markdown, got %+v", bySlug)
	}
	if bySlug["v2/architecture-canvas"] != "canvas" {
		t.Fatalf("expected v2/architecture-canvas to disambiguate canvas, got %+v", bySlug)
	}
	if bySlug["v2/system-map"] != "canvas" {
		t.Fatalf("expected v2/system-map to be canvas, got %+v", bySlug)
	}

	edgeSet := make(map[string]bool, len(graph1.Edges))
	for _, e := range graph1.Edges {
		edgeSet[e.Source+"->"+e.Target] = true
	}
	if !edgeSet["overview->v2-system-map"] {
		t.Fatalf("expected ![[System Map.canvas]] edge from overview, got edges %+v", graph1.Edges)
	}
	if !edgeSet["v2-architecture-canvas->v2-architecture"] {
		t.Fatalf("expected canvas file node edge to markdown doc, got edges %+v", graph1.Edges)
	}
	if !edgeSet["v2-system-map->v2-architecture-canvas"] {
		t.Fatalf("expected canvas text wikilink edge to disambiguated canvas, got edges %+v", graph1.Edges)
	}

	// Second pass should skip all unchanged files.
	res2, _, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-14T12:01:00Z")
	if err != nil || res2.Synced != 0 || res2.Skipped != 4 {
		t.Fatalf("expected idempotent skip of all 4 docs, got %+v err=%v", res2, err)
	}

	// Removing a .canvas file prunes it on resync.
	if err := os.Remove(canvasSamePath); err != nil {
		t.Fatal(err)
	}
	res3, _, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-14T12:02:00Z")
	if err != nil || res3.Deleted != 1 || res3.Total != 3 {
		t.Fatalf("expected deleted=1 total=3, got %+v err=%v", res3, err)
	}
}

func TestSyncObsidianCanvasAttachmentsRewritesAndPromotes(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "vault")
	docsDir := filepath.Join(vaultDir, "Docs")
	attDir := filepath.Join(vaultDir, "Attachments")
	mediaOutDir := filepath.Join(tmpDir, "media-store")
	for _, dir := range []string{docsDir, attDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	nodeImgPath := filepath.Join(attDir, "diagram.png")
	groupBgPath := filepath.Join(attDir, "grid.png")
	textImgPath := filepath.Join(attDir, "inline.png")
	if err := os.WriteFile(nodeImgPath, makeTestPNG(t, 8, 8, color.RGBA{R: 10, G: 120, B: 200, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(groupBgPath, makeTestPNG(t, 4, 4, color.RGBA{R: 40, G: 180, B: 80, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(textImgPath, makeTestPNG(t, 6, 6, color.RGBA{R: 220, G: 90, B: 40, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}

	canvasPath := filepath.Join(docsDir, "Board.canvas")
	canvasJSON := `{
		"nodes": [
			{"id":"f1","type":"file","x":0,"y":0,"width":300,"height":200,"file":"Attachments/diagram.png"},
			{"id":"g1","type":"group","x":-20,"y":-20,"width":500,"height":400,"label":"Zone","background":"Attachments/grid.png","backgroundStyle":"cover"},
			{"id":"t1","type":"text","x":340,"y":0,"width":280,"height":180,"text":"![[inline.png]]"}
		],
		"edges": []
	}`
	if err := os.WriteFile(canvasPath, []byte(canvasJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(mediaOutDir)

	if _, _, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-14T12:00:00Z"); err != nil {
		t.Fatalf("SyncObsidianDocsFolderWithResult: %v", err)
	}
	attRes, err := SyncObsidianAttachmentsWithOptions(ctx, AttachmentSyncOptions{
		VaultRoot: vaultDir,
		DocsDir:   docsDir,
	}, repo, mediaStore)
	if err != nil {
		t.Fatalf("SyncObsidianAttachmentsWithOptions: %v", err)
	}
	if attRes.Uploaded != 3 || attRes.RewrittenDocs != 1 || !attRes.PublicChanged {
		t.Fatalf("unexpected attachment sync result: %+v", attRes)
	}

	docs, err := repo.ListDocs(ctx)
	if err != nil || len(docs) != 1 {
		t.Fatalf("ListDocs: %+v err=%v", docs, err)
	}
	parsed, err := ParseCanvas(docs[0].Body)
	if err != nil {
		t.Fatalf("ParseCanvas rewritten: %v", err)
	}
	if !strings.HasPrefix(parsed.Nodes[0].File, "asset://obs-") {
		t.Fatalf("expected rewritten file asset key, got %q", parsed.Nodes[0].File)
	}
	if !strings.HasPrefix(parsed.Nodes[1].Background, "asset://obs-") {
		t.Fatalf("expected rewritten group background asset key, got %q", parsed.Nodes[1].Background)
	}
	if !strings.Contains(parsed.Nodes[2].Text, "asset://obs-") {
		t.Fatalf("expected rewritten text node embed asset key, got %q", parsed.Nodes[2].Text)
	}

	arts, err := repo.ListArtifacts(ctx, "public")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 3 {
		t.Fatalf("expected 3 public artifacts, got %d", len(arts))
	}
}

func TestVaultWatcherDetectsCanvasChangesInDocsDir(t *testing.T) {
	tmpDir := t.TempDir()
	docsDir := filepath.Join(tmpDir, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	gotBatchCh := make(chan VaultChangeSet, 5)
	w, err := NewVaultWatcher(VaultWatcherConfig{
		DocsDir:          docsDir,
		Debounce:         50 * time.Millisecond,
		FallbackInterval: -1,
		OnSync: func(_ context.Context, changes VaultChangeSet) {
			gotBatchCh <- changes
		},
	})
	if err != nil {
		t.Fatalf("NewVaultWatcher: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Run(ctx) }()

	time.Sleep(30 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(docsDir, "board.canvas"), []byte(`{"nodes":[],"edges":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case b := <-gotBatchCh:
		if !b.Docs {
			t.Fatalf("expected Docs=true for .canvas change, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for .canvas watcher event")
	}
}
