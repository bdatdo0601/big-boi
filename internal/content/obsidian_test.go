package content

import (
	"context"
	"os"
	"path/filepath"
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
