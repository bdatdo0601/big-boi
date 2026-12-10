package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestBuildDeactivatedInstagramFallbackRendersLocalAssetsAndSkipsIframe(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	mediaDir := t.TempDir()
	imgPath := filepath.Join(mediaDir, "ig-photo-1.jpg")
	if err := os.WriteFile(imgPath, []byte("fake-jpeg-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-ig-1",
		AssetKey:   "asset://art-ig-1",
		Kind:       "image",
		Title:      "Instagram Archive Photo",
		FilePath:   imgPath,
		Visibility: "public",
		CreatedAt:  "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:             "post-ig-deactivated",
		Slug:           "ig-deactivated-snapshot",
		Title:          "Archived IG Snapshot",
		Kind:           "thought",
		Source:         "instagram",
		Status:         "published",
		Published:      true,
		ExternalURL:    "https://www.instagram.com/p/Cabc12345/",
		CoverAssetKey:  "asset://art-ig-1",
		MediaAssetKeys: []string{"asset://art-ig-1"},
		EmbedStatus:    "deactivated",
		Body:           "Throwing it back to an archived post.",
		PublishedAt:    "2026-12-10T10:00:00Z",
		UpdatedAt:      "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	postHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "ig-deactivated-snapshot", "index.html"))
	if err != nil {
		t.Fatalf("expected rendered post html: %v", err)
	}
	postHTML := string(postHTMLBytes)
	if strings.Contains(postHTML, "instagram.com/p/Cabc12345/embed") {
		t.Fatalf("deactivated Instagram post must not render broken iframe embed")
	}
	if !strings.Contains(postHTML, "/assets/ig-photo-1.jpg") {
		t.Fatalf("expected local asset fallback image in post HTML, got:\n%s", postHTML)
	}
	if !strings.Contains(postHTML, "Archived Instagram snapshot") {
		t.Fatalf("expected archived fallback notice in post HTML")
	}

	feedHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatalf("expected rendered blogs/index.html: %v", err)
	}
	feedHTML := string(feedHTMLBytes)
	if strings.Contains(feedHTML, "instagram.com/p/Cabc12345/embed") {
		t.Fatalf("deactivated Instagram post must not render broken iframe in feed")
	}
	if !strings.Contains(feedHTML, "/assets/ig-photo-1.jpg") {
		t.Fatalf("expected local asset fallback in blogs/index.html")
	}
}
