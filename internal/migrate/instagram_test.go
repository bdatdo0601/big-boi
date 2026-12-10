package migrate

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestImportInstagramBundleCreatesDeactivatedPostsAndArtifacts(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	bundleDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bundleDir, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "media", "photo1.jpg"), []byte("jpeg-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "manifest.json"), []byte(`{
		"generatedAt": "2026-12-10T10:00:00Z",
		"handle": "exampleuser",
		"posts": [
			{
				"id": "ig-1001",
				"title": "Coffee & Type Systems",
				"caption": "Morning espresso before deploying the new event pipeline.",
				"timestamp": "2026-12-01T08:00:00Z",
				"published": true,
				"embedStatus": "deactivated",
				"externalUrl": "https://www.instagram.com/p/Cabc123/",
				"mediaFiles": [
					{
						"relativePath": "media/photo1.jpg",
						"kind": "image",
						"title": "Coffee shot"
					}
				]
			}
		]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	mediaDest := t.TempDir()
	postsDir := t.TempDir()

	summary, err := ImportInstagramBundle(ctx, InstagramImportOptions{
		Repo:             repo,
		BundleDir:        bundleDir,
		MediaDir:         mediaDest,
		ObsidianPostsDir: postsDir,
	})
	if err != nil {
		t.Fatalf("ImportInstagramBundle failed: %v", err)
	}
	if summary.PostsImported != 1 || summary.ArtifactsImported != 1 {
		t.Fatalf("unexpected import summary: %+v", summary)
	}

	post, err := repo.GetPost(ctx, "post-ig-1001")
	if err != nil || post == nil {
		t.Fatalf("expected imported post, got %+v err=%v", post, err)
	}
	if post.EmbedStatus != "deactivated" || len(post.MediaAssetKeys) != 1 || post.CoverAssetKey != "asset://art-ig-1001-1" {
		t.Fatalf("unexpected imported post metadata: %+v", post)
	}
	if _, err := os.Stat(filepath.Join(mediaDest, "instagram", "photo1.jpg")); err != nil {
		t.Fatalf("expected copied media file: %v", err)
	}
	art, err := repo.GetArtifactByKey(ctx, "asset://art-ig-1001-1")
	if err != nil || art == nil || art.Visibility != "public" {
		t.Fatalf("expected public artifact, got %+v err=%v", art, err)
	}
}
