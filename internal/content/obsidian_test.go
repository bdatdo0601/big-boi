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
	if err != nil || gotPost == nil || !gotPost.Published || gotPost.Title != "Hello Obsidian" {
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
