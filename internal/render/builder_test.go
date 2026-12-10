package render

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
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
