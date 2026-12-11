package content

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestObsidianPostRoundTripAndDocsGraph(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	postsDir := filepath.Join(tmpDir, "posts")
	docsDir := filepath.Join(tmpDir, "docs")

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	// Write a post with extra frontmatter.
	rawPost := `---
id: post-obsidian-1
title: Hello Obsidian
slug: hello-obsidian
kind: article
publish: true
tags:
  - go
  - obsidian
customKey: preserve-me
updatedAt: "2026-12-09T12:00:00Z"
---

Body content with **markdown**.
`
	postPath := filepath.Join(postsDir, "hello-obsidian.mdx")
	if err := os.MkdirAll(postsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(postPath, []byte(rawPost), 0o644); err != nil {
		t.Fatal(err)
	}

	syncedPosts, err := SyncObsidianPostsFolder(ctx, postsDir, repo)
	if err != nil || syncedPosts != 1 {
		t.Fatalf("SyncObsidianPostsFolder: count=%d err=%v", syncedPosts, err)
	}
	gotPost, err := repo.GetPost(ctx, "hello-obsidian")
	if err != nil || gotPost == nil || gotPost.Published || gotPost.Status != "draft" || gotPost.Source != "obsidian" || gotPost.Title != "Hello Obsidian" {
		t.Fatalf("GetPost failed: %+v err=%v", gotPost, err)
	}

	// Round-trip atomic write preserving extra frontmatter.
	parsed, extra, err := ParsePostMarkdown(rawPost, postPath, "2026-12-09T12:00:00Z")
	if err != nil {
		t.Fatalf("ParsePostMarkdown: %v", err)
	}
	if extra["customKey"] != "preserve-me" {
		t.Fatalf("expected customKey preserved, got %+v", extra)
	}
	if _, err := WritePostAtomically(postPath, parsed, extra); err != nil {
		t.Fatalf("WritePostAtomically: %v", err)
	}
	reRead, err := os.ReadFile(postPath)
	if err != nil {
		t.Fatal(err)
	}
	_, extra2, err := ParsePostMarkdown(string(reRead), postPath, "2026-12-09T12:00:00Z")
	if err != nil || extra2["customKey"] != "preserve-me" {
		t.Fatalf("round-trip extra frontmatter lost: %+v err=%v", extra2, err)
	}

	// Write interconnected docs with wikilinks.
	if err := os.MkdirAll(filepath.Join(docsDir, "arch"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "welcome.md"), []byte("# Welcome\nSee [[overview]] and [Guide](arch/overview.md)."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "arch", "overview.md"), []byte("---\ntitle: Architecture Overview\ntags: [arch]\n---\nDetails here."), 0o644); err != nil {
		t.Fatal(err)
	}

	docCount, graph, err := SyncObsidianDocsFolder(ctx, docsDir, repo, "2026-12-09T12:00:00Z")
	if err != nil || docCount != 2 || len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatalf("SyncObsidianDocsFolder: count=%d graph=%+v err=%v", docCount, graph, err)
	}

	// Sync Obsidian attachment image referenced by ![[diagram.png]].
	if err := os.MkdirAll(filepath.Join(postsDir, "attachments"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(postsDir, "attachments", "diagram.png"), []byte("png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	postWithImg := `---
id: post-obsidian-img
title: Post With Diagram
slug: post-with-diagram
kind: article
publish: true
updatedAt: "2026-12-09T12:00:00Z"
---

Look at this: ![[diagram.png]]
`
	if err := os.WriteFile(filepath.Join(postsDir, "post-with-diagram.mdx"), []byte(postWithImg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncObsidianPostsFolder(ctx, postsDir, repo); err != nil {
		t.Fatal(err)
	}
	// Mark post-with-diagram published in store before attachment sync so attachment is public.
	if imgPost, gErr := repo.GetPost(ctx, "post-obsidian-img"); gErr != nil || imgPost == nil {
		t.Fatalf("expected post-obsidian-img synced as draft: %+v err=%v", imgPost, gErr)
	} else {
		imgPost.Published = true
		imgPost.Status = "published"
		if _, uErr := repo.UpsertPost(ctx, *imgPost); uErr != nil {
			t.Fatal(uErr)
		}
	}
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media"))
	syncedAtt, err := SyncObsidianAttachments(ctx, postsDir, docsDir, repo, mediaStore)
	if err != nil || syncedAtt != 1 {
		t.Fatalf("SyncObsidianAttachments: count=%d err=%v", syncedAtt, err)
	}
	arts, err := repo.ListArtifacts(ctx, "public")
	if err != nil || len(arts) != 1 || arts[0].Title != "diagram.png" || arts[0].StorageKey == "" {
		t.Fatalf("expected public obsidian attachment artifact, got %+v err=%v", arts, err)
	}
	// Idempotent second run.
	syncedAtt2, err := SyncObsidianAttachments(ctx, postsDir, docsDir, repo, mediaStore)
	if err != nil || syncedAtt2 != 0 {
		t.Fatalf("expected 0 on idempotent SyncObsidianAttachments, got %d err=%v", syncedAtt2, err)
	}
}

func TestObsidianDraftLifecycleDeleteAndArchive(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	draftsDir := filepath.Join(tmpDir, "drafts")
	archiveDir := filepath.Join(tmpDir, "archive")
	if err := os.MkdirAll(draftsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	draftA := filepath.Join(draftsDir, "alpha.md")
	draftB := filepath.Join(draftsDir, "beta.md")
	if err := os.WriteFile(draftA, []byte("---\ntitle: Alpha Draft\n---\nFirst draft body."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(draftB, []byte("---\ntitle: Beta Draft\n---\nSecond draft body."), 0o644); err != nil {
		t.Fatal(err)
	}

	res1, err := SyncObsidianDraftsFolder(ctx, draftsDir, repo)
	if err != nil || res1.Synced != 2 || res1.Deleted != 0 {
		t.Fatalf("initial SyncObsidianDraftsFolder: %+v err=%v", res1, err)
	}

	// Idempotent re-sync skips unchanged drafts.
	res2, err := SyncObsidianDraftsFolder(ctx, draftsDir, repo)
	if err != nil || res2.Synced != 0 || res2.Skipped != 2 {
		t.Fatalf("idempotent SyncObsidianDraftsFolder: %+v err=%v", res2, err)
	}

	// Promote Beta to published (graduated out of Obsidian drafts), then remove both files from disk.
	posts, err := repo.ListPosts(ctx, false)
	if err != nil || len(posts) != 2 {
		t.Fatalf("expected 2 posts, got %d err=%v", len(posts), err)
	}
	for _, p := range posts {
		if p.Title == "Beta Draft" {
			p.Published = true
			p.Status = "published"
			p.PublishedAt = "2026-12-10T12:00:00Z"
			if _, err := repo.UpsertPost(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := os.Remove(draftA); err != nil {
		t.Fatal(err)
	}
	if err := MoveOrDeleteDraftFile(draftB, archiveDir); err != nil {
		t.Fatalf("MoveOrDeleteDraftFile archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(archiveDir, "beta.md")); err != nil {
		t.Fatalf("expected archived draft file in %s: %v", archiveDir, err)
	}

	res3, err := SyncObsidianDraftsFolder(ctx, draftsDir, repo)
	if err != nil || res3.Deleted != 1 {
		t.Fatalf("expected 1 deleted draft on file removal, got %+v err=%v", res3, err)
	}

	remaining, err := repo.ListPosts(ctx, false)
	if err != nil || len(remaining) != 1 || remaining[0].Title != "Beta Draft" || !remaining[0].Published {
		t.Fatalf("expected only published Beta Draft to survive, got %+v err=%v", remaining, err)
	}

	// Missing directory must not delete anything.
	resMissing, err := SyncObsidianDraftsFolder(ctx, filepath.Join(tmpDir, "missing-dir"), repo)
	if err != nil || resMissing.Synced != 0 || resMissing.Deleted != 0 {
		t.Fatalf("expected safe no-op on missing dir, got %+v err=%v", resMissing, err)
	}
}

func TestSyncObsidianDocsFolderIncrementalAndDelete(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	docsDir := filepath.Join(tmpDir, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	docA := filepath.Join(docsDir, "guide.md")
	docB := filepath.Join(docsDir, "notes.md")
	if err := os.WriteFile(docA, []byte("---\ntitle: Guide\n---\nSee [[notes]]."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docB, []byte("---\ntitle: Notes\n---\nInitial notes."), 0o644); err != nil {
		t.Fatal(err)
	}

	res1, graph1, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-10T12:00:00Z")
	if err != nil || res1.Synced != 2 || res1.Skipped != 0 || res1.Deleted != 0 || res1.Total != 2 || len(graph1.Edges) != 1 {
		t.Fatalf("initial SyncObsidianDocsFolderWithResult: res=%+v graph=%+v err=%v", res1, graph1, err)
	}

	// Re-sync unchanged docs should skip both.
	res2, _, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-10T12:01:00Z")
	if err != nil || res2.Synced != 0 || res2.Skipped != 2 || res2.Deleted != 0 || res2.Total != 2 {
		t.Fatalf("idempotent SyncObsidianDocsFolderWithResult: res=%+v err=%v", res2, err)
	}

	// Update notes.md and remove guide.md.
	if err := os.WriteFile(docB, []byte("---\ntitle: Notes\n---\nUpdated notes."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(docA); err != nil {
		t.Fatal(err)
	}

	res3, _, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-10T12:02:00Z")
	if err != nil || res3.Synced != 1 || res3.Skipped != 0 || res3.Deleted != 1 || res3.Total != 1 {
		t.Fatalf("updated/deleted SyncObsidianDocsFolderWithResult: res=%+v err=%v", res3, err)
	}

	docs, err := repo.ListDocs(ctx)
	if err != nil || len(docs) != 1 || docs[0].ID != "notes" {
		t.Fatalf("expected only notes doc remaining, got %+v err=%v", docs, err)
	}

	// Missing directory must not delete existing docs.
	resMissing, _, err := SyncObsidianDocsFolderWithResult(ctx, filepath.Join(tmpDir, "missing-docs"), repo, "2026-12-10T12:03:00Z")
	if err != nil || resMissing.Synced != 0 || resMissing.Deleted != 0 {
		t.Fatalf("expected safe no-op on missing dir, got %+v err=%v", resMissing, err)
	}
	docsAfterMissing, err := repo.ListDocs(ctx)
	if err != nil || len(docsAfterMissing) != 1 {
		t.Fatalf("expected docs preserved on missing dir, got %+v err=%v", docsAfterMissing, err)
	}
}

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, c)
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestObsidianAttachmentEmbedsRewriteDimensionsAndPromotion(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "vault")
	draftsDir := filepath.Join(vaultDir, "Blog", "Drafts")
	docsDir := filepath.Join(vaultDir, "Docs")
	attDir := filepath.Join(vaultDir, "VaultAttachments")
	obsDir := filepath.Join(vaultDir, ".obsidian")

	for _, dir := range []string{draftsDir, docsDir, filepath.Join(draftsDir, "attachments"), attDir, obsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(obsDir, "app.json"), []byte(`{"attachmentFolderPath":"VaultAttachments"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	recDir, topDir := ResolveObsidianAttachmentDirs(vaultDir)
	if recDir != attDir || topDir != "" {
		t.Fatalf("expected recursive=%q top=%q, got rec=%q top=%q", attDir, "", recDir, topDir)
	}

	// Write distinct attachments including a filename collision in two directories, URL-encoded spaces, and a PDF.
	pngA := makeTestPNG(t, 4, 6, color.RGBA{R: 255, A: 255})
	pngB := makeTestPNG(t, 8, 5, color.RGBA{G: 255, A: 255})
	pngFlow := makeTestPNG(t, 3, 3, color.RGBA{B: 255, A: 255})
	pngShared := makeTestPNG(t, 2, 2, color.RGBA{R: 120, G: 120, A: 255})

	if err := os.WriteFile(filepath.Join(draftsDir, "attachments", "diagram.png"), pngA, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "diagram.png"), pngB, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "flow chart.png"), pngFlow, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "spec.pdf"), []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Extras"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Extras", "nested.png"), pngShared, 0o644); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(tmpDir, "secret.png")
	if err := os.WriteFile(outsideFile, pngShared, 0o644); err != nil {
		t.Fatal(err)
	}

	shaA := store.SHA256Hex(string(pngA))[:12]
	shaB := store.SHA256Hex(string(pngB))[:12]
	shaFlow := store.SHA256Hex(string(pngFlow))[:12]
	shaPDF := store.SHA256Hex("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")[:12]
	shaNested := store.SHA256Hex(string(pngShared))[:12]

	draftOnePath := filepath.Join(draftsDir, "post-one.md")
	draftOneDisk := "---\ntitle: Draft One\ncoverAssetKey: \"[[nested.png]]\"\n---\n\n" +
		"Wiki: ![[diagram.png|Arch|400]]\n" +
		"DimOnly: ![[nested.png|500]]\n" +
		"MD: ![Flow Chart](../../VaultAttachments/flow%20chart.png)\n" +
		"PDF: ![[spec.pdf|Design Spec]]\n" +
		"Outside: ![Bad](../../../secret.png)\n\n" +
		"```markdown\n" +
		"![[diagram.png]]\n" +
		"```\n"
	if err := os.WriteFile(draftOnePath, []byte(draftOneDisk), 0o644); err != nil {
		t.Fatal(err)
	}

	draftTwoPath := filepath.Join(draftsDir, "post-two.md")
	draftTwoDisk := "---\ntitle: Draft Two\n---\n\nVault: ![[VaultAttachments/diagram.png]]\n"
	if err := os.WriteFile(draftTwoPath, []byte(draftTwoDisk), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media"))

	if _, err := SyncObsidianDraftsFolder(ctx, draftsDir, repo); err != nil {
		t.Fatal(err)
	}
	opts := AttachmentSyncOptions{VaultRoot: vaultDir, PostsDir: draftsDir, DocsDir: docsDir}
	attRes, err := SyncObsidianAttachmentsWithOptions(ctx, opts, repo, mediaStore)
	if err != nil {
		t.Fatalf("SyncObsidianAttachmentsWithOptions: %v", err)
	}
	if attRes.Uploaded != 5 || attRes.Promoted != 0 || attRes.RewrittenPosts != 2 || attRes.PublicChanged {
		t.Fatalf("unexpected attachment sync result: %+v", attRes)
	}

	// Disk markdown file must remain untouched with ![[...]] syntax.
	rawAfter, err := os.ReadFile(draftOnePath)
	if err != nil || string(rawAfter) != draftOneDisk {
		t.Fatalf("expected disk file unchanged, err=%v", err)
	}

	// DB post body must be rewritten to asset://obs-<sha12> outside fenced code blocks.
	p1, err := repo.GetPost(ctx, "draft-one")
	if err != nil || p1 == nil {
		t.Fatalf("GetPost draft-one failed: %+v err=%v", p1, err)
	}
	if p1.CoverAssetKey != "asset://obs-"+shaNested {
		t.Fatalf("expected rewritten CoverAssetKey asset://obs-%s, got %q", shaNested, p1.CoverAssetKey)
	}
	for _, want := range []string{
		"![Arch](asset://obs-" + shaA + ")",
		"![nested.png](asset://obs-" + shaNested + ")",
		"![Flow Chart](asset://obs-" + shaFlow + ")",
		"[Design Spec](asset://obs-" + shaPDF + ")",
		"![Bad](../../../secret.png)",
		"```markdown\n![[diagram.png]]\n```",
	} {
		if !strings.Contains(p1.Body, want) {
			t.Fatalf("expected p1.Body to contain %q, got:\n%s", want, p1.Body)
		}
	}

	// Filename collision isolation: Draft Two gets shaB, distinct from Draft One's shaA.
	p2, err := repo.GetPost(ctx, "draft-two")
	if err != nil || p2 == nil || !strings.Contains(p2.Body, "asset://obs-"+shaB) || shaA == shaB {
		t.Fatalf("expected isolated shaB (%s != %s) in draft-two, got %+v err=%v", shaB, shaA, p2, err)
	}

	// Draft artifacts must start private with image dimensions.
	artA, err := repo.GetArtifactByKey(ctx, "asset://obs-"+shaA)
	if err != nil || artA == nil || artA.Visibility != "private" || artA.Width != 4 || artA.Height != 6 {
		t.Fatalf("expected private 4x6 image artifact for shaA, got %+v err=%v", artA, err)
	}
	artPDF, err := repo.GetArtifactByKey(ctx, "asset://obs-"+shaPDF)
	if err != nil || artPDF == nil || artPDF.Kind != "pdf" || artPDF.MimeType != "application/pdf" || artPDF.Visibility != "private" {
		t.Fatalf("expected private pdf artifact, got %+v err=%v", artPDF, err)
	}

	// Second pass (draft sync + attachment sync) must be completely idempotent.
	draftRes2, err := SyncObsidianDraftsFolder(ctx, draftsDir, repo)
	if err != nil || draftRes2.Synced != 0 || draftRes2.Skipped != 2 {
		t.Fatalf("expected idempotent draft sync, got %+v err=%v", draftRes2, err)
	}
	attRes2, err := SyncObsidianAttachmentsWithOptions(ctx, opts, repo, mediaStore)
	if err != nil || attRes2 != (AttachmentSyncResult{}) {
		t.Fatalf("expected zero-op idempotent attachment sync, got %+v err=%v", attRes2, err)
	}

	// RestoreObsidianEmbedsForDisk restores ![[...]] / markdown local links when writing back to disk.
	restored := RestoreObsidianEmbedsForDisk(p1.Body, draftOneDisk, draftOnePath, opts)
	if !strings.Contains(restored, "![[diagram.png|Arch|400]]") ||
		!strings.Contains(restored, "![Flow Chart](../../VaultAttachments/flow%20chart.png)") ||
		!strings.Contains(restored, "![[spec.pdf|Design Spec]]") {
		t.Fatalf("expected restored Obsidian embeds, got:\n%s", restored)
	}

	// Publishing Draft One via SyncPostAttachments promotes its artifacts (including shared nested.png).
	p1.Published = true
	p1.Status = "published"
	pubRes, err := SyncPostAttachments(ctx, p1, draftOnePath, opts, repo, mediaStore)
	if err != nil || pubRes.Promoted != 4 || !pubRes.PublicChanged {
		t.Fatalf("expected 4 promoted artifacts on publish, got %+v err=%v", pubRes, err)
	}
	if _, err := repo.UpsertPost(ctx, *p1); err != nil {
		t.Fatal(err)
	}

	// Re-running full attachment sync while Draft Two is still a draft must NEVER demote shared public artifacts.
	attRes3, err := SyncObsidianAttachmentsWithOptions(ctx, opts, repo, mediaStore)
	if err != nil {
		t.Fatalf("SyncObsidianAttachmentsWithOptions #3: %v", err)
	}
	if attRes3.Promoted != 0 || attRes3.Uploaded != 0 {
		t.Fatalf("expected no changes on #3, got %+v", attRes3)
	}
	artNested, _ := repo.GetArtifactByKey(ctx, "asset://obs-"+shaNested)
	if artNested == nil || artNested.Visibility != "public" || !strings.HasPrefix(artNested.StorageKey, "public/media/uploads/") {
		t.Fatalf("expected shared artifact to remain public, got %+v", artNested)
	}
	artB, _ := repo.GetArtifactByKey(ctx, "asset://obs-"+shaB)
	if artB == nil || artB.Visibility != "private" {
		t.Fatalf("expected unreferenced draft-two artifact to remain private, got %+v", artB)
	}
}

func TestResolveObsidianAttachmentDirsRootFallback(t *testing.T) {
	tmpDir := t.TempDir()
	obsDir := filepath.Join(tmpDir, ".obsidian")
	if err := os.MkdirAll(obsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(obsDir, "app.json"), []byte(`{"attachmentFolderPath":"/"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, top := ResolveObsidianAttachmentDirs(tmpDir)
	if rec != "" || top != filepath.Clean(tmpDir) {
		t.Fatalf("expected top-level vault watch for '/', got rec=%q top=%q", rec, top)
	}

	if err := os.WriteFile(filepath.Join(obsDir, "app.json"), []byte(`{"attachmentFolderPath":"./assets"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, top = ResolveObsidianAttachmentDirs(tmpDir)
	if rec != "" || top != "" {
		t.Fatalf("expected note-relative './assets' to return empty dirs, got rec=%q top=%q", rec, top)
	}
}

type fakeObsidianHEICConverter struct {
	out   []byte
	calls int
}

func (f *fakeObsidianHEICConverter) ConvertToJPEG(_ context.Context, _ []byte) ([]byte, error) {
	f.calls++
	return f.out, nil
}

func TestObsidianHEICAttachmentConvertsToJPEGAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "vault")
	draftsDir := filepath.Join(vaultDir, "Blog", "Drafts")
	docsDir := filepath.Join(vaultDir, "Docs")
	attDir := filepath.Join(draftsDir, "attachments")
	for _, dir := range []string{draftsDir, docsDir, attDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 5, 7))
	img.Set(0, 0, color.RGBA{R: 100, G: 180, B: 220, A: 255})
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatal(err)
	}

	heicBytes := []byte{
		0x00, 0x00, 0x00, 0x18,
		'f', 't', 'y', 'p',
		'h', 'e', 'i', 'c',
		0x00, 0x00, 0x00, 0x00,
		'm', 'i', 'f', '1',
		'h', 'e', 'i', 'c',
	}
	rawSHA := store.SHA256Hex(string(heicBytes))[:12]
	if err := os.WriteFile(filepath.Join(attDir, "photo.heic"), heicBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(draftsDir, "heic-note.md")
	draftRaw := `---
id: post-heic-note
title: HEIC Note
slug: heic-note
kind: article
publish: false
updatedAt: "2026-12-10T12:00:00Z"
---

Look: ![[photo.heic]]
`
	if err := os.WriteFile(draftPath, []byte(draftRaw), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media"))

	if _, err := SyncObsidianDraftsFolder(ctx, draftsDir, repo); err != nil {
		t.Fatal(err)
	}

	conv := &fakeObsidianHEICConverter{out: jpgBuf.Bytes()}
	opts := AttachmentSyncOptions{
		VaultRoot:     vaultDir,
		PostsDir:      draftsDir,
		DocsDir:       docsDir,
		HEICConverter: conv,
	}

	res1, err := SyncObsidianAttachmentsWithOptions(ctx, opts, repo, mediaStore)
	if err != nil || res1.Uploaded != 1 || res1.RewrittenPosts != 1 || conv.calls != 1 {
		t.Fatalf("SyncObsidianAttachmentsWithOptions #1 failed: res=%+v calls=%d err=%v", res1, conv.calls, err)
	}

	art, err := repo.GetArtifactByKey(ctx, "asset://obs-"+rawSHA)
	if err != nil || art == nil {
		t.Fatalf("expected artifact for asset://obs-%s, err=%v", rawSHA, err)
	}
	if art.Title != "photo.heic" || art.MimeType != "image/jpeg" || !strings.HasSuffix(art.StorageKey, ".jpg") || art.Width != 5 || art.Height != 7 || art.Visibility != "private" {
		t.Fatalf("unexpected HEIC attachment artifact: %+v", art)
	}

	// Second run must be idempotent without re-converting.
	res2, err := SyncObsidianAttachmentsWithOptions(ctx, opts, repo, mediaStore)
	if err != nil || res2 != (AttachmentSyncResult{}) || conv.calls != 1 {
		t.Fatalf("expected idempotent second run, got res=%+v calls=%d err=%v", res2, conv.calls, err)
	}
}

func TestDocsFolderPrefixedWikilinksAndImageEmbedExclusion(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	docsDir := filepath.Join(tmpDir, "docs")

	for _, dir := range []string{
		docsDir,
		filepath.Join(docsDir, "v1"),
		filepath.Join(docsDir, "v2"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	links := ExtractDocLinks("See [[v1/Welcome|Old Welcome]] and ![[diagram.png]] and [[Overview]].")
	for _, want := range []string{"v1/welcome", "overview"} {
		found := false
		for _, got := range links {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected link %q in ExtractDocLinks output %v", want, links)
		}
	}
	for _, got := range links {
		if strings.Contains(got, "diagram") {
			t.Fatalf("expected ![[diagram.png]] excluded from ExtractDocLinks, got %v", links)
		}
	}

	writeDoc := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(docsDir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeDoc("Overview.md", "---\ntitle: Overview\npublished: true\n---\n\nSee [[v1/Welcome]] and [[v2/Welcome]].\n")
	writeDoc("v1/Welcome.md", "---\ntitle: Welcome v1\npublished: true\n---\n\nLegacy v1 welcome.\n")
	writeDoc("v2/Welcome.md", "---\ntitle: Welcome v2\npublished: true\n---\n\nCurrent v2 welcome.\n")
	writeDoc("v2/Draft.md", "---\ntitle: Hidden Draft\npublish: false\n---\n\nUnpublished note.\n")

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	res, graph, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, "2026-12-11T12:00:00Z")
	if err != nil {
		t.Fatalf("SyncObsidianDocsFolderWithResult: %v", err)
	}
	if res.Total != 4 || len(graph.Edges) != 2 {
		t.Fatalf("expected 4 docs and 2 distinct v1/v2 edges, got res=%+v edges=%+v", res, graph.Edges)
	}

	allDocs, err := repo.ListDocs(ctx)
	if err != nil {
		t.Fatalf("ListDocs: %v", err)
	}
	foundDraft := false
	for _, d := range allDocs {
		if d.ID == "v2-draft" {
			foundDraft = true
			if d.Published {
				t.Fatalf("expected v2-draft with Published=false from publish:false frontmatter, got %+v", d)
			}
		}
	}
	if !foundDraft {
		t.Fatalf("expected v2-draft in ListDocs, got %+v", allDocs)
	}
}

func TestFindAttachmentFileRejectsTraversalAndSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	postsDir := filepath.Join(root, "posts")
	docsDir := filepath.Join(root, "docs")
	outsideDir := filepath.Join(root, "outside")
	for _, d := range []string{postsDir, docsDir, outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(outsideDir, "secret.png")
	if err := os.WriteFile(secret, []byte("secret-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	legit := filepath.Join(postsDir, "ok.png")
	if err := os.WriteFile(legit, []byte("ok-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	symEscape := filepath.Join(postsDir, "escape.png")
	if err := os.Symlink(secret, symEscape); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	sourcePost := filepath.Join(postsDir, "draft.md")
	if got := findAttachmentFile("../../outside/secret.png", sourcePost, postsDir, docsDir); got != "" {
		t.Fatalf("expected ../ traversal blocked, got %q", got)
	}
	if got := findAttachmentFile("escape.png", sourcePost, postsDir, docsDir); got != "" {
		t.Fatalf("expected symlink escape blocked, got %q", got)
	}
	if got := findAttachmentFile("ok.png", sourcePost, postsDir, docsDir); got == "" {
		t.Fatal("expected valid attachment inside postsDir to resolve")
	}
}
