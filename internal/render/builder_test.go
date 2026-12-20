package render

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestIncrementalSSGBuilder(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)

	rep1, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	if rep1.RenderedFiles == 0 || rep1.SkippedFiles != 0 {
		t.Fatalf("expected initial build to render all routes, got %+v", rep1)
	}

	// Verify key routes and wikilinks + RSS + search index.
	homeHTML, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil || !strings.Contains(string(homeHTML), `id="swup"`) {
		t.Fatalf("missing swup container in home HTML: err=%v", err)
	}
	docHTML, err := os.ReadFile(filepath.Join(outDir, "docs/welcome/index.html"))
	if err != nil || !strings.Contains(string(docHTML), `/docs/architecture/private-realm-fleet`) {
		t.Fatalf("expected wikilink resolved in welcome doc, err=%v html=%s", err, string(docHTML))
	}
	rssBytes, err := os.ReadFile(filepath.Join(outDir, "rss.xml"))
	if err != nil || !strings.Contains(string(rssBytes), "<rss version=\"2.0\">") {
		t.Fatalf("invalid rss.xml: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "data/search-index.json")); err != nil {
		t.Fatalf("missing search-index.json: %v", err)
	}

	// Second build with no changes should skip all routes.
	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if rep2.RenderedFiles != 0 || rep2.SkippedFiles == 0 {
		t.Fatalf("expected incremental no-op on Build #2, got %+v", rep2)
	}

	// Updating one post only dirties post/blogs/rss/search routes.
	p, err := repo.GetPost(ctx, "post-v2-launch")
	if err != nil || p == nil {
		t.Fatalf("GetPost: %v", err)
	}
	p.Title = "Updated Title"
	if _, err := repo.UpsertPost(ctx, *p); err != nil {
		t.Fatal(err)
	}

	rep3, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #3: %v", err)
	}
	if rep3.RenderedFiles == 0 || rep3.RenderedFiles >= rep1.TotalRoutes {
		t.Fatalf("expected partial incremental rebuild, got %+v", rep3)
	}

	// Add a private post and ensure it is NOT rendered publicly.
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:        "post-priv",
		Slug:      "secret-draft",
		Title:     "Secret Draft",
		Kind:      "thought",
		Source:    "studio",
		Status:    "draft",
		Published: false,
		Body:      "Private",
		UpdatedAt: "2026-12-09T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "blogs/secret-draft/index.html")); !os.IsNotExist(err) {
		t.Fatalf("unpublished draft should not be emitted publicly")
	}
}

func TestBuilderEmitsResumePDFWithTypst(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)

	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:      outDir,
		CacheDir:    cacheDir,
		TypstRunner: resume.NewCLITypstRunner("typst"),
		Now:         time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build with Typst: %v", err)
	}

	pdfBytes, err := os.ReadFile(filepath.Join(outDir, "resume.pdf"))
	if err != nil {
		t.Fatalf("expected outDir/resume.pdf: %v", err)
	}
	if !strings.HasPrefix(string(pdfBytes), "%PDF-") {
		t.Fatalf("expected valid PDF header, got %q", string(pdfBytes[:min(len(pdfBytes), 16)]))
	}

	resumeHTML, err := os.ReadFile(filepath.Join(outDir, "resume/index.html"))
	if err != nil {
		t.Fatalf("expected outDir/resume/index.html: %v", err)
	}
	if !strings.Contains(string(resumeHTML), `href="/resume.pdf"`) {
		t.Fatalf("expected resume HTML to link /resume.pdf")
	}
}

type missingTypstRunner struct{}

func (missingTypstRunner) Compile(_ context.Context, _, _, _ string) ([]byte, error) {
	return nil, fmt.Errorf("typst compile: %w", exec.ErrNotFound)
}

func TestBuilderSkipsResumePDFWhenTypstMissing(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)

	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:      outDir,
		CacheDir:    cacheDir,
		TypstRunner: missingTypstRunner{},
		Now:         time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("expected Build to succeed when typst is missing, got: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "resume.pdf")); !os.IsNotExist(err) {
		t.Fatalf("expected no resume.pdf when typst is missing, err=%v", err)
	}
}

type countingTypstRunner struct {
	inner resume.TypstRunner
	calls int
}

func (c *countingTypstRunner) Compile(ctx context.Context, inputJSONPath, outputPDFPath, templatePath string) ([]byte, error) {
	c.calls++
	return c.inner.Compile(ctx, inputJSONPath, outputPDFPath, templatePath)
}

func TestBuilderCachesResumePDFAndDeterministicNoOpAcrossNow(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)
	runner := &countingTypstRunner{inner: resume.NewCLITypstRunner("typst")}

	t1 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:      outDir,
		CacheDir:    cacheDir,
		TypstRunner: runner,
		Now:         t1,
	}); err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	if runner.calls != 1 {
		t.Fatalf("expected 1 Typst compile on first build, got %d", runner.calls)
	}

	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:      outDir,
		CacheDir:    cacheDir,
		TypstRunner: runner,
		Now:         t1.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if runner.calls != 1 {
		t.Fatalf("expected cached resume.pdf on second build (1 compile total), got %d", runner.calls)
	}
	if rep2.RenderedFiles != 0 {
		t.Fatalf("expected zero re-rendered files when only Now advanced, got %+v", rep2)
	}
	if _, err := os.Stat(filepath.Join(outDir, "resume.pdf")); err != nil {
		t.Fatalf("expected outDir/resume.pdf to remain present: %v", err)
	}
}

func TestBuilderSkipsPrivateVariantPDFsAndRespectsSectionOrder(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	privPDF := filepath.Join(tmpDir, "private.pdf")
	pubPDF := filepath.Join(tmpDir, "public.pdf")
	_ = os.WriteFile(privPDF, []byte("%PDF-1.4\n%private\n"), 0o644)
	_ = os.WriteFile(pubPDF, []byte("%PDF-1.4\n%public\n"), 0o644)

	_, _ = repo.SaveArtifact(ctx, model.Artifact{
		ID: "resume-priv", AssetKey: "asset://resume-priv.pdf", Kind: "pdf", Title: "Private",
		FilePath: privPDF, MimeType: "application/pdf", Visibility: "private", CreatedAt: "2026-12-10T00:00:00Z",
	})
	_, _ = repo.SaveArtifact(ctx, model.Artifact{
		ID: "resume-pub", AssetKey: "asset://resume-pub.pdf", Kind: "pdf", Title: "Public",
		FilePath: pubPDF, MimeType: "application/pdf", Visibility: "public", CreatedAt: "2026-12-10T00:00:00Z",
	})

	_, _ = repo.UpsertResumeVariant(ctx, model.ResumeVariant{
		ID: "rv-priv", Slug: "secret-company", Name: "Secret Company", Visibility: "private",
		PDFAssetKey: "asset://resume-priv.pdf", PageCount: 1, UpdatedAt: "2026-12-10T00:00:00Z",
	})
	_, _ = repo.UpsertResumeVariant(ctx, model.ResumeVariant{
		ID: "rv-pub", Slug: "public-custom", Name: "Public Custom", Visibility: "public",
		IsPublicDefault: true, PDFAssetKey: "asset://resume-pub.pdf", PageCount: 1,
		Document: &model.ResumeDocument{
			SchemaVersion: "1.0.0",
			Header:        model.ResumeHeader{Name: "Sample User", Email: "user@example.com", Phone: "555-LEAK"},
			Layout:        model.ResumeLayout{Paper: "us-letter"},
			Sections: []model.ResumeSection{
				{ID: "sec-edu", Kind: "education", Title: "Education", Visible: true, Education: []model.ResumeEducationItem{{Institution: "State U", StudyType: "B.S.", Area: "CS"}}},
				{ID: "sec-work", Kind: "entries", Title: "Experience", Visible: true, Entries: []model.ResumeEntryItem{{Title: "Engineer", Subtitle: "Acme"}}},
			},
		},
		UpdatedAt: "2026-12-10T00:00:00Z",
	})

	outDir := filepath.Join(tmpDir, "site")
	builder := NewBuilder(repo)
	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(tmpDir, "cache"),
		Now:      time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "resume/secret-company.pdf")); !os.IsNotExist(err) {
		t.Fatalf("private variant PDF should NOT be exported publicly, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "resume/public-custom.pdf")); err != nil {
		t.Fatalf("expected public variant PDF exported: %v", err)
	}

	resumeHTML, err := os.ReadFile(filepath.Join(outDir, "resume/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(resumeHTML)
	if strings.Contains(htmlStr, "555-LEAK") {
		t.Fatalf("phone leaked into public /resume/index.html")
	}
	eduPos := strings.Index(htmlStr, ">EDUCATION<")
	expPos := strings.Index(htmlStr, ">EXPERIENCE<")
	if eduPos < 0 || expPos < 0 || eduPos > expPos {
		t.Fatalf("expected EDUCATION before EXPERIENCE in /resume/index.html, edu=%d exp=%d", eduPos, expPos)
	}
}

func TestBuilderEmitsGalleryJSONAndUploadedAndURLPhotos(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "gal-url-01",
		AssetKey:   "asset://gal-url-01",
		Kind:       "image",
		Title:      "Sample Photo",
		URL:        "/media/gallery/sample.jpg",
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  "2026-12-09T11:59:00Z",
	}); err != nil {
		t.Fatalf("SaveArtifact url gallery: %v", err)
	}

	mediaDir := t.TempDir()
	uploadedFile := filepath.Join(mediaDir, "art-custom1.png")
	if err := os.WriteFile(uploadedFile, []byte("fake-png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-custom1",
		AssetKey:   "asset://art-custom1",
		Kind:       "image",
		Title:      "Custom Studio Photo",
		FilePath:   uploadedFile,
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  "2026-12-09T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	homeHTML := string(homeBytes)
	if !strings.Contains(homeHTML, "/assets/art-custom1.png") {
		t.Fatalf("expected uploaded photo URL in index.html")
	}
	if !strings.Contains(homeHTML, "/media/gallery/sample.jpg") {
		t.Fatalf("expected URL-backed photo URL in index.html")
	}

	galleryJSON, err := os.ReadFile(filepath.Join(outDir, "data/gallery.json"))
	if err != nil {
		t.Fatalf("expected data/gallery.json: %v", err)
	}
	if !strings.Contains(string(galleryJSON), "/assets/art-custom1.png") ||
		!strings.Contains(string(galleryJSON), "/media/gallery/sample.jpg") {
		t.Fatalf("unexpected gallery.json contents: %s", string(galleryJSON))
	}

	if _, err := os.Stat(filepath.Join(outDir, "assets/art-custom1.png")); err != nil {
		t.Fatalf("expected uploaded image copied to assets/art-custom1.png: %v", err)
	}
}

func TestBuilderResolvesAssetAndObsidianMarkdownImagesAndSkipsS3AssetCopy(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	mediaDir := t.TempDir()
	cachedFile := filepath.Join(mediaDir, "public/media/uploads/abc123.png")
	if err := os.MkdirAll(filepath.Dir(cachedFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachedFile, []byte("png-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-blog1",
		AssetKey:   "asset://art-blog1",
		Kind:       "image",
		Title:      "diagram.png",
		URL:        "/media/uploads/abc123.png",
		FilePath:   cachedFile,
		StorageKey: "public/media/uploads/abc123.png",
		Visibility: "public",
		CreatedAt:  "2026-12-09T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:          "post-img-1",
		Slug:        "post-img-1",
		Title:       "Image Embed Post",
		Kind:        "article",
		Source:      "studio",
		Status:      "published",
		Published:   true,
		Body:        "Direct: ![Hero](asset://art-blog1)\n\nObsidian: ![[diagram.png|Arch]]",
		PublishedAt: "2026-12-09T12:00:00Z",
		UpdatedAt:   "2026-12-09T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	postHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "blogs/post-img-1/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	postHTML := string(postHTMLBytes)
	if !strings.Contains(postHTML, `src="/media/uploads/abc123.png"`) {
		t.Fatalf("expected asset:// and ![[diagram.png]] resolved to /media/uploads/abc123.png, got %s", postHTML)
	}
	if strings.Contains(postHTML, "asset://art-blog1") || strings.Contains(postHTML, "![[diagram.png") {
		t.Fatalf("unresolved asset reference in rendered post HTML")
	}
	if _, err := os.Stat(filepath.Join(outDir, "assets/abc123.png")); !os.IsNotExist(err) {
		t.Fatalf("expected S3 /media/... artifact not copied to outDir/assets/, err=%v", err)
	}
}

func TestBuilderEmitsHallOfMediaPageAndData(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "media-poster-andor",
		AssetKey:   "asset://media-poster-andor",
		Kind:       "image",
		Title:      "Andor Poster",
		URL:        "/media/uploads/andor-poster.jpg",
		Visibility: "public",
		CreatedAt:  "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	prio := 85
	ratingVal := 9.2
	if _, err := repo.UpsertMediaReview(ctx, model.MediaReview{
		ID:             "media-seed-andor",
		Slug:           "andor",
		Title:          "Andor",
		MediaType:      "TV-Series",
		Genres:         []string{"Sci-Fi", "Thriller"},
		Ended:          true,
		Rating:         "9.2/10",
		RatingValue:    &ratingVal,
		Priority:       &prio,
		AddedDate:      "2025-07-15",
		Consumed:       true,
		Started:        true,
		Status:         "consumed",
		Body:           "Tight **political thriller** pacing.",
		PosterAssetKey: "asset://media-poster-andor",
		PosterStatus:   "found",
		UpdatedAt:      "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	mediaHTML, err := os.ReadFile(filepath.Join(outDir, "hall-of-media/index.html"))
	if err != nil {
		t.Fatalf("missing hall-of-media/index.html: %v", err)
	}
	htmlStr := string(mediaHTML)
	if !strings.Contains(htmlStr, "Hall of Media") ||
		!strings.Contains(htmlStr, "Andor") ||
		!strings.Contains(htmlStr, "/media/uploads/andor-poster.jpg") ||
		!strings.Contains(htmlStr, "<strong>political thriller</strong>") {
		t.Fatalf("unexpected hall-of-media HTML: %s", htmlStr)
	}

	mediaJSON, err := os.ReadFile(filepath.Join(outDir, "data/media.json"))
	if err != nil || !strings.Contains(string(mediaJSON), `"posterUrl": "/media/uploads/andor-poster.jpg"`) {
		t.Fatalf("unexpected data/media.json: err=%v body=%s", err, string(mediaJSON))
	}
}

func TestBuilderInvalidatesCacheOnBuildVersionChange(t *testing.T) {
	origBuildVersion := BuildVersion
	t.Cleanup(func() {
		BuildVersion = origBuildVersion
	})

	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)

	BuildVersion = "release-1"
	rep1, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	if rep1.RenderedFiles == 0 {
		t.Fatalf("expected RenderedFiles > 0 on initial build, got %+v", rep1)
	}

	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 10, 12, 1, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if rep2.RenderedFiles != 0 {
		t.Fatalf("expected RenderedFiles == 0 with same BuildVersion, got %+v", rep2)
	}

	BuildVersion = "release-2"
	rep3, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 10, 12, 2, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #3: %v", err)
	}
	if rep3.RenderedFiles == 0 {
		t.Fatalf("expected RenderedFiles > 0 after BuildVersion change, got %+v", rep3)
	}
}

type countingHEICConverter struct {
	out   []byte
	calls atomic.Int32
}

func (c *countingHEICConverter) ConvertToJPEG(_ context.Context, _ []byte) ([]byte, error) {
	c.calls.Add(1)
	return c.out, nil
}

func TestBuilderTranscodesPublicHEICGalleryAndPortfolioArtifacts(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	img.Set(0, 0, color.RGBA{R: 120, G: 200, B: 80, A: 255})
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
	srcHash := sha256HexBytes(heicBytes)
	expectedRel := "assets/heic-" + srcHash[:16] + ".jpg"
	expectedURL := "/" + expectedRel

	mediaDir := t.TempDir()
	mediaStore := media.NewLocalObjectStore(mediaDir)
	storedHeic, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryGallery,
		Visibility:  "public",
		SHA256:      "old",
		Ext:         ".heic",
		ContentType: "image/heic",
		Data:        heicBytes,
	})
	if err != nil {
		t.Fatal(err)
	}

	heicArt := model.Artifact{
		ID:         "art-heic-1",
		AssetKey:   "asset://art-heic-1",
		Kind:       "image",
		Title:      "HEIC Gallery Photo",
		URL:        "/media/gallery/old.heic",
		MimeType:   "image/heic",
		FilePath:   storedHeic.LocalPath,
		StorageKey: "public/media/gallery/old.heic",
		SHA256:     "sha256:" + srcHash,
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  "2026-12-10T12:00:00Z",
	}
	// Ensure mediaStore.Get resolves StorageKey "public/media/gallery/old.heic".
	if err := os.MkdirAll(filepath.Join(mediaDir, "public/media/gallery"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "public/media/gallery/old.heic"), heicBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveArtifact(ctx, heicArt); err != nil {
		t.Fatal(err)
	}

	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}
	mp, _, err := repo.GetPortfolio(ctx)
	if err != nil || mp == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	mp.Artifacts = append(mp.Artifacts, model.Artifact{
		ID:         heicArt.ID,
		AssetKey:   heicArt.AssetKey,
		Kind:       heicArt.Kind,
		Title:      heicArt.Title,
		URL:        heicArt.URL,
		StorageKey: heicArt.StorageKey,
		Visibility: heicArt.Visibility,
		CreatedAt:  heicArt.CreatedAt,
	})
	if _, err := repo.SavePortfolio(ctx, *mp); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	conv := &countingHEICConverter{out: jpgBuf.Bytes()}
	builder := NewBuilder(repo)

	rep1, err := builder.Build(ctx, BuildOptions{
		OutDir:        outDir,
		CacheDir:      cacheDir,
		MediaStore:    mediaStore,
		HEICConverter: conv,
		Now:           time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	if rep1.RenderedFiles == 0 || conv.calls.Load() != 1 {
		t.Fatalf("expected initial build with 1 HEIC conversion, got rep=%+v calls=%d", rep1, conv.calls.Load())
	}

	outAsset, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(expectedRel)))
	if err != nil || !bytes.Equal(outAsset, jpgBuf.Bytes()) {
		t.Fatalf("expected transcoded JPEG at %s: err=%v len=%d", expectedRel, err, len(outAsset))
	}

	for _, relPath := range []string{"index.html", "data/gallery.json"} {
		raw, rErr := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(relPath)))
		if rErr != nil {
			t.Fatalf("read %s: %v", relPath, rErr)
		}
		text := string(raw)
		if !strings.Contains(text, expectedURL) {
			t.Fatalf("expected %s in %s, got %s", expectedURL, relPath, text)
		}
		if strings.Contains(text, ".heic") {
			t.Fatalf("unexpected raw .heic URL in %s: %s", relPath, text)
		}
	}
	portfolioJSON, rErr := os.ReadFile(filepath.Join(outDir, "data/portfolio.json"))
	if rErr != nil {
		t.Fatalf("read data/portfolio.json: %v", rErr)
	}
	if !strings.Contains(string(portfolioJSON), expectedURL) || strings.Contains(string(portfolioJSON), `"/media/gallery/old.heic"`) {
		t.Fatalf("unexpected artifacts in data/portfolio.json: %s", string(portfolioJSON))
	}
	if _, err := os.Stat(filepath.Join(outDir, "portfolio", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("expected portfolio/index.html not to be emitted, err=%v", err)
	}

	// Second build should use cached HEIC conversion and be an incremental no-op.
	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:        outDir,
		CacheDir:      cacheDir,
		MediaStore:    mediaStore,
		HEICConverter: conv,
		Now:           time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if rep2.RenderedFiles != 0 || conv.calls.Load() != 1 {
		t.Fatalf("expected incremental no-op with 1 total HEIC call, got rep=%+v calls=%d", rep2, conv.calls.Load())
	}
}

func TestBuilderRendersEmbeddedChangelogsAndBuildVersion(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)

	rep1, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Config: templates.SiteConfig{
			BuildVersion: "develop-20261211000000-abc1234",
		},
		Now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	if rep1.RenderedFiles == 0 {
		t.Fatalf("expected initial build to render files")
	}

	changelogsHTML, err := os.ReadFile(filepath.Join(outDir, "changelogs/index.html"))
	if err != nil {
		t.Fatalf("read changelogs/index.html: %v", err)
	}
	htmlStr := string(changelogsHTML)
	if !strings.Contains(htmlStr, "<ul>") || !strings.Contains(htmlStr, `<a href="https://github.com/bdatdo0601/big-boi/`) {
		t.Fatalf("expected rendered markdown HTML and GitHub links on /changelogs, got:\n%s", htmlStr)
	}
	if !strings.Contains(htmlStr, "Legacy v1 Archive") || !strings.Contains(htmlStr, "v1.37.0") {
		t.Fatalf("expected collapsible Legacy v1 Archive with v1.37.0 on /changelogs")
	}
	if !strings.Contains(htmlStr, "v2 · abc1234") {
		t.Fatalf("expected formatted BuildVersion in sidebar footer")
	}

	changelogsJSON, err := os.ReadFile(filepath.Join(outDir, "data/changelogs.json"))
	if err != nil {
		t.Fatalf("read data/changelogs.json: %v", err)
	}
	var parsed []model.ChangelogEntry
	if err := json.Unmarshal(changelogsJSON, &parsed); err != nil {
		t.Fatalf("unmarshal data/changelogs.json: %v", err)
	}
	if len(parsed) < 10 {
		t.Fatalf("expected multiple changelog entries in data/changelogs.json, got %d", len(parsed))
	}

	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Config: templates.SiteConfig{
			BuildVersion: "develop-20261211000000-abc1234",
		},
		Now: time.Date(2026, 12, 11, 12, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if rep2.RenderedFiles != 0 {
		t.Fatalf("expected incremental no-op on Build #2, got %+v", rep2)
	}
}

func TestBuilderNeverEmitsPublicInterestFiles(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	_, _ = repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-secret",
		Kind:      "code",
		Source:    "GitHub",
		Title:     "Top Secret Private Event",
		Public:    false,
		Timestamp: "2026-12-11T10:00:00Z",
	})
	_, _ = repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-open",
		Kind:      "release",
		Source:    "GitHub",
		Title:     "Public Release v2.1",
		Public:    true,
		Timestamp: "2026-12-11T11:00:00Z",
	})
	_, _ = repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      "src-example-1",
		Name:    "Example Feed",
		URL:     "https://feed.example.com/rss.xml",
		Enabled: true,
	})
	_, _ = repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-1",
		SourceID:    "src-example-1",
		SourceName:  "Example Feed",
		GUID:        "item-1",
		Title:       "Studio Only Feed Item",
		URL:         "https://example.com/item-1",
		PublishedAt: "2026-12-11T11:30:00Z",
		FetchedAt:   "2026-12-11T11:30:00Z",
	})

	savedCfg, err := repo.SaveInterestConfig(ctx, model.InterestConfig{
		Title:               "Interest",
		Visibility:          "private",
		MaxItems:            50,
		PollIntervalMinutes: 15,
		IncludeStoredEvents: true,
	})
	if err != nil {
		t.Fatalf("save interest config: %v", err)
	}
	if savedCfg.Visibility != "private" {
		t.Fatalf("expected private visibility, got %q", savedCfg.Visibility)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	builder := NewBuilder(repo)

	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build (private): %v", err)
	}
	for _, rel := range []string{"interest/rss.xml", "interest/feed.json", "interest/index.html"} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to not exist when private, err=%v", rel, err)
		}
	}
	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	if strings.Contains(string(homeBytes), `href="/interest"`) || strings.Contains(string(homeBytes), "/interest/rss.xml") {
		t.Fatalf("expected index.html to omit /interest links when private")
	}

	// Switch visibility to public: builds static shell + initial RSS/JSON feeds without private items.
	if _, err := repo.SaveInterestConfig(ctx, model.InterestConfig{
		Title:               "Interest",
		Description:         "Curated public stream",
		Visibility:          "public",
		MaxItems:            50,
		PollIntervalMinutes: 15,
		IncludeStoredEvents: true,
	}); err != nil {
		t.Fatalf("save public interest config: %v", err)
	}
	if _, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build (public): %v", err)
	}
	for _, rel := range []string{"interest/rss.xml", "interest/feed.json", "interest/index.html"} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("expected %s to exist when public: %v", rel, err)
		}
	}
	rssBytes, _ := os.ReadFile(filepath.Join(outDir, "interest/rss.xml"))
	if !strings.Contains(string(rssBytes), "Studio Only Feed Item") || !strings.Contains(string(rssBytes), "Public Release v2.1") || strings.Contains(string(rssBytes), "Top Secret Private Event") {
		t.Fatalf("unexpected public interest/rss.xml contents:\n%s", string(rssBytes))
	}
	pageBytes, _ := os.ReadFile(filepath.Join(outDir, "interest/index.html"))
	if !strings.Contains(string(pageBytes), `data-interest-feed-url="/interest/feed.json"`) || strings.Contains(string(pageBytes), "Studio Only Feed Item") {
		t.Fatalf("expected interest/index.html to be a static hydration shell without baked feed items")
	}

	// Adding a new RSS item updates only interest/rss.xml + interest/feed.json, NOT interest/index.html.
	_, _ = repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-2",
		SourceID:    "src-example-1",
		SourceName:  "Example Feed",
		GUID:        "item-2",
		Title:       "Brand New Feed Item",
		URL:         "https://example.com/item-2",
		PublishedAt: "2026-12-11T11:45:00Z",
		FetchedAt:   "2026-12-11T11:45:00Z",
	})
	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 11, 12, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #2 (public after new item): %v", err)
	}
	for _, changed := range rep2.ChangedPaths {
		if changed == "interest/index.html" {
			t.Fatalf("expected interest/index.html to NOT be rerendered when new RSS item arrives; changed=%v", rep2.ChangedPaths)
		}
	}
	if len(rep2.ChangedPaths) != 2 {
		t.Fatalf("expected only interest/rss.xml and interest/feed.json to change, got %v", rep2.ChangedPaths)
	}
}

func TestBuilderDocsFilteringBacklinksTreeAndPagesJSON(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	docsToSeed := []model.Doc{
		{
			ID:        "overview",
			Slug:      "overview",
			Title:     "Big Boi Documentation",
			Category:  "root",
			Published: true,
			Body:      "Start with [[v2/Architecture]] or [[v1/Welcome]]. Also ![[missing-diagram.png]].",
			Links:     []string{"v2-architecture", "v1-welcome"},
			UpdatedAt: "2026-12-11T12:00:00Z",
		},
		{
			ID:        "v2-architecture",
			Slug:      "v2/architecture",
			Title:     "Big Boi v2 Architecture",
			Category:  "v2",
			Published: true,
			Body:      "Current Go SSG and Fleet plugin architecture. Back to [[overview]].",
			Links:     []string{"overview"},
			UpdatedAt: "2026-12-11T12:00:00Z",
		},
		{
			ID:        "v1-welcome",
			Slug:      "v1/welcome",
			Title:     "Welcome",
			Category:  "v1",
			Published: true,
			Body:      "Legacy v1 docs preserved for reference.",
			UpdatedAt: "2025-05-29T00:45:05Z",
		},
		{
			ID:        "v2-secret-draft",
			Slug:      "v2/secret-draft",
			Title:     "Unpublished Secret Draft",
			Category:  "v2",
			Published: false,
			Body:      "Must never leak to public site or [[overview]].",
			Links:     []string{"overview"},
			UpdatedAt: "2026-12-11T12:00:00Z",
		},
	}
	for _, d := range docsToSeed {
		if _, err := repo.UpsertDoc(ctx, d); err != nil {
			t.Fatalf("UpsertDoc %s: %v", d.ID, err)
		}
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "docs/v2/secret-draft/index.html")); !os.IsNotExist(err) {
		t.Fatalf("unpublished doc should not be rendered to disk, err=%v", err)
	}

	for _, rel := range []string{"docs/index.html", "data/docs.json", "data/graph.json", "data/search-index.json", "data/docs-pages.json"} {
		raw, err := os.ReadFile(filepath.Join(outDir, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if strings.Contains(string(raw), "Unpublished Secret Draft") || strings.Contains(string(raw), "v2-secret-draft") {
			t.Fatalf("unpublished doc leaked into %s", rel)
		}
	}

	overviewHTML, err := os.ReadFile(filepath.Join(outDir, "docs/overview/index.html"))
	if err != nil {
		t.Fatalf("read overview html: %v", err)
	}
	ovStr := string(overviewHTML)
	if !strings.Contains(ovStr, `href="/docs/v2/architecture"`) || !strings.Contains(ovStr, `href="/docs/v1/welcome"`) {
		t.Fatalf("expected resolved v2 and v1 wikilinks in overview html")
	}
	if strings.Contains(ovStr, `/docs/missing-diagram-png`) {
		t.Fatalf("unresolved ![[missing-diagram.png]] must not be converted into a /docs/ link")
	}
	if !strings.Contains(ovStr, "Big Boi v2 Architecture") || !strings.Contains(ovStr, "Backlinks") {
		t.Fatalf("expected backlink section and tree rendered in overview html")
	}

	v1HTML, err := os.ReadFile(filepath.Join(outDir, "docs/v1/welcome/index.html"))
	if err != nil {
		t.Fatalf("read v1 html: %v", err)
	}
	if !strings.Contains(string(v1HTML), "Legacy v1 Archive") {
		t.Fatalf("expected Legacy v1 Archive callout in v1 doc page")
	}

	pagesRaw, err := os.ReadFile(filepath.Join(outDir, "data/docs-pages.json"))
	if err != nil {
		t.Fatalf("read data/docs-pages.json: %v", err)
	}
	var payload DocsPagesPayload
	if err := json.Unmarshal(pagesRaw, &payload); err != nil {
		t.Fatalf("unmarshal docs-pages.json: %v", err)
	}
	if len(payload.Pages) != 3 {
		t.Fatalf("expected 3 published pages in docs-pages.json, got %d", len(payload.Pages))
	}
}

func TestBuilderEmitsPrivacyAndTermsPages(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}
	master, _, err := repo.GetPortfolio(ctx)
	if err != nil || master == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	master.Basic.Email = "user@example.com"
	if _, err := repo.SavePortfolio(ctx, *master); err != nil {
		t.Fatalf("SavePortfolio: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	privacyBytes, err := os.ReadFile(filepath.Join(outDir, "privacy/index.html"))
	if err != nil {
		t.Fatalf("read privacy/index.html: %v", err)
	}
	privacyHTML := string(privacyBytes)
	for _, want := range []string{
		"Privacy Policy",
		"self-hosted",
		"Google API Services User Data Policy",
		"Limited Use",
		"gmail.modify",
		"calendar",
		`href="/terms"`,
		`href="mailto:user@example.com"`,
	} {
		if !strings.Contains(privacyHTML, want) {
			t.Fatalf("privacy/index.html missing %q", want)
		}
	}

	termsBytes, err := os.ReadFile(filepath.Join(outDir, "terms/index.html"))
	if err != nil {
		t.Fatalf("read terms/index.html: %v", err)
	}
	termsHTML := string(termsBytes)
	for _, want := range []string{
		"Terms of Service",
		"self-hosted",
		"as is",
		`href="/privacy"`,
		`href="mailto:user@example.com"`,
	} {
		if !strings.Contains(termsHTML, want) {
			t.Fatalf("terms/index.html missing %q", want)
		}
	}

	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	homeHTML := string(homeBytes)
	if !strings.Contains(homeHTML, `href="/privacy"`) || !strings.Contains(homeHTML, `href="/terms"`) {
		t.Fatalf("index.html missing footer links to /privacy and /terms")
	}
}

func TestBuilderResolvesPortfolioAvatarAndIconsFromGlobalRegistry(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "avatar-1",
		AssetKey:   "asset://avatar-1",
		Kind:       "image",
		Title:      "Avatar",
		URL:        "/media/uploads/avatar-1.jpg",
		Visibility: "public",
		CreatedAt:  "2026-12-13T00:00:00Z",
	}); err != nil {
		t.Fatalf("SaveArtifact avatar: %v", err)
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "work-icon-1",
		AssetKey:   "asset://work-icon-1",
		Kind:       "image",
		Title:      "Company Logo",
		URL:        "/media/uploads/work-icon-1.png",
		Visibility: "public",
		CreatedAt:  "2026-12-13T00:00:00Z",
	}); err != nil {
		t.Fatalf("SaveArtifact work icon: %v", err)
	}

	master, _, err := repo.GetPortfolio(ctx)
	if err != nil || master == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	master.Basic.Picture = "https://stale.example.invalid/old.jpg"
	master.Basic.PictureAssetKey = "asset://avatar-1"
	master.Artifacts = nil
	master.Work = []model.WorkEntry{
		{
			ID:           "work-1",
			Company:      "Acme Lab",
			IconAssetKey: "asset://work-icon-1",
			Position:     "Engineer",
			StartDate:    "2024-01",
			EndDate:      "Present",
			Highlights:   []string{},
			Visibility:   "public",
		},
	}
	if _, err := repo.SavePortfolio(ctx, *master); err != nil {
		t.Fatalf("SavePortfolio: %v", err)
	}

	outDir1 := filepath.Join(t.TempDir(), "site-1")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir1,
		CacheDir: filepath.Join(t.TempDir(), "cache-1"),
		Now:      time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build 1: %v", err)
	}

	home1Bytes, err := os.ReadFile(filepath.Join(outDir1, "index.html"))
	if err != nil {
		t.Fatalf("read site-1 index.html: %v", err)
	}
	home1 := string(home1Bytes)
	if !strings.Contains(home1, `src="/media/uploads/avatar-1.jpg"`) {
		t.Fatalf("expected global registry PictureAssetKey in hero img, got:\n%s", home1)
	}
	if strings.Contains(home1, "stale.example.invalid") {
		t.Fatalf("expected PictureAssetKey to override stale Picture URL")
	}
	if !strings.Contains(home1, `src="/media/uploads/work-icon-1.png"`) {
		t.Fatalf("expected global registry work IconAssetKey in index.html")
	}

	master.Basic.PictureAssetKey = ""
	master.Basic.Picture = "asset://avatar-1"
	if _, err := repo.SavePortfolio(ctx, *master); err != nil {
		t.Fatalf("SavePortfolio picture asset:// fallback: %v", err)
	}

	outDir2 := filepath.Join(t.TempDir(), "site-2")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir2,
		CacheDir: filepath.Join(t.TempDir(), "cache-2"),
		Now:      time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Build 2: %v", err)
	}

	home2Bytes, err := os.ReadFile(filepath.Join(outDir2, "index.html"))
	if err != nil {
		t.Fatalf("read site-2 index.html: %v", err)
	}
	if !strings.Contains(string(home2Bytes), `src="/media/uploads/avatar-1.jpg"`) {
		t.Fatalf("expected asset:// in Basic.Picture to resolve from global registry")
	}
}
