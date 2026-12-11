package render

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type overrideListStore struct {
	store.Store
	extraPosts []model.Post
}

func (s *overrideListStore) List(ctx context.Context, collection string, opts store.ListOptions) ([]store.Record, error) {
	recs, err := s.Store.List(ctx, collection, opts)
	if err != nil {
		return nil, err
	}
	if collection == store.CollectionPosts {
		for _, p := range s.extraPosts {
			raw, mErr := json.Marshal(p)
			if mErr != nil {
				return nil, mErr
			}
			recs = append(recs, store.Record{
				Collection: store.CollectionPosts,
				ID:         p.ID,
				Data:       raw,
			})
		}
	}
	return recs, nil
}

func TestBuilderRejectsSlugTraversal(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name  string
		setup func(t *testing.T, st store.Store) store.Store
	}{
		{
			name: "post_dotdot",
			setup: func(t *testing.T, st store.Store) store.Store {
				t.Helper()
				return &overrideListStore{
					Store: st,
					extraPosts: []model.Post{{
						ID: "p-bad", Slug: "../escape", Title: "Bad", Kind: "article", Source: "studio",
						Status: "published", Published: true, Body: "hi", UpdatedAt: "2026-12-10T00:00:00Z",
					}},
				}
			},
		},
		{
			name: "post_slash",
			setup: func(t *testing.T, st store.Store) store.Store {
				t.Helper()
				return &overrideListStore{
					Store: st,
					extraPosts: []model.Post{{
						ID: "p-bad", Slug: "nested/post", Title: "Bad", Kind: "article", Source: "studio",
						Status: "published", Published: true, Body: "hi", UpdatedAt: "2026-12-10T00:00:00Z",
					}},
				}
			},
		},
		{
			name: "doc_dotdot",
			setup: func(t *testing.T, st store.Store) store.Store {
				t.Helper()
				repo := store.NewRepository(st)
				if _, err := repo.UpsertDoc(ctx, model.Doc{
					ID: "d-bad", Slug: "v2/../../etc", Title: "Bad Doc", Category: "v2",
					Published: true, Body: "hi", UpdatedAt: "2026-12-10T00:00:00Z",
				}); err != nil {
					t.Fatal(err)
				}
				return st
			},
		},
		{
			name: "doc_backslash",
			setup: func(t *testing.T, st store.Store) store.Store {
				t.Helper()
				repo := store.NewRepository(st)
				if _, err := repo.UpsertDoc(ctx, model.Doc{
					ID: "d-bad", Slug: `v2\evil`, Title: "Bad Doc", Category: "v2",
					Published: true, Body: "hi", UpdatedAt: "2026-12-10T00:00:00Z",
				}); err != nil {
					t.Fatal(err)
				}
				return st
			},
		},
		{
			name: "resume_variant_traversal",
			setup: func(t *testing.T, st store.Store) store.Store {
				t.Helper()
				repo := store.NewRepository(st)
				if _, err := repo.UpsertResumeVariant(ctx, model.ResumeVariant{
					ID: "rv-bad", Slug: "../outside", Name: "Evil", Visibility: "public",
					PDFAssetKey: "asset://missing", UpdatedAt: "2026-12-10T00:00:00Z",
				}); err != nil {
					t.Fatal(err)
				}
				return st
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.OpenLocalStore(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			wrapped := tc.setup(t, st)
			repo := store.NewRepository(wrapped)

			outDir := filepath.Join(t.TempDir(), "site")
			_, buildErr := NewBuilder(repo).Build(ctx, BuildOptions{
				OutDir:   outDir,
				CacheDir: filepath.Join(t.TempDir(), "cache"),
				Now:      time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
			})
			if buildErr == nil {
				t.Fatalf("expected Build to reject invalid slug in case %s", tc.name)
			}
		})
	}
}

func TestBuilderRedactsPrivateFieldsInPublicJSONAndTracksHashedFiles(t *testing.T) {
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
	pdfPath := filepath.Join(tmpDir, "resume.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n%test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID: "art-res-pdf", AssetKey: "asset://resume.pdf", Kind: "pdf", Title: "Resume PDF",
		FilePath: pdfPath, MimeType: "application/pdf", Visibility: "public", CreatedAt: "2026-12-10T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertResumeVariant(ctx, model.ResumeVariant{
		ID: "rv-def", Slug: "default", Name: "Default", Visibility: "public", IsPublicDefault: true,
		PDFAssetKey: "asset://resume.pdf", PageCount: 1, UpdatedAt: "2026-12-10T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:                    "post-1",
		Slug:                  "post-1",
		Title:                 "Public Post",
		Kind:                  "article",
		Source:                "obsidian",
		Status:                "published",
		Published:             true,
		Body:                  "Hello world",
		SourceFilePath:        "/Users/private/Obsidian/Posts/post-1.md",
		SourceEventID:         "internal-evt-99",
		ContentHash:           "sha256:internal-hash",
		HasUnpublishedChanges: true,
		PublishedAt:           "2026-12-10T12:00:00Z",
		UpdatedAt:             "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertDoc(ctx, model.Doc{
		ID:             "doc-1",
		Slug:           "v2/guide",
		Title:          "Public Guide",
		Category:       "v2",
		Published:      true,
		Body:           "Guide body",
		SourceFilePath: "/Users/private/Obsidian/Docs/v2/guide.md",
		ContentHash:    "sha256:doc-internal-hash",
		UpdatedAt:      "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(tmpDir, "out")
	cacheDir := filepath.Join(tmpDir, "cache")
	builder := NewBuilder(repo)

	rep1, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #1: %v", err)
	}

	hasPath := func(paths []string, target string) bool {
		for _, p := range paths {
			if p == target {
				return true
			}
		}
		return false
	}
	if !hasPath(rep1.ChangedPaths, "/resume.pdf") || !hasPath(rep1.ChangedPaths, "/resume/default.pdf") {
		t.Fatalf("expected writeHashedFile to record /resume.pdf and /resume/default.pdf in ChangedPaths, got %v", rep1.ChangedPaths)
	}

	rep2, err := builder.Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: cacheDir,
		Now:      time.Date(2026, 12, 10, 12, 1, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if rep2.RenderedFiles != 0 || len(rep2.ChangedPaths) != 0 {
		t.Fatalf("expected zero rendered files and changed paths on no-op rebuild, got %+v", rep2)
	}

	for _, rel := range []string{"data/posts.json", "data/docs.json"} {
		raw, err := os.ReadFile(filepath.Join(outDir, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		s := string(raw)
		for _, leaked := range []string{
			"/Users/private",
			"sourceFilePath",
			"sourceEventId",
			"contentHash",
			"hasUnpublishedChanges",
		} {
			if strings.Contains(s, leaked) {
				t.Fatalf("%s leaked private field %q:\n%s", rel, leaked, s)
			}
		}
	}

	var decodedPosts []PublicPostEntry
	postsRaw, _ := os.ReadFile(filepath.Join(outDir, "data/posts.json"))
	if err := json.Unmarshal(postsRaw, &decodedPosts); err != nil || len(decodedPosts) == 0 {
		t.Fatalf("unexpected data/posts.json decode: err=%v posts=%+v", err, decodedPosts)
	}
	foundPost1 := false
	for _, dp := range decodedPosts {
		if dp.Slug == "post-1" {
			foundPost1 = true
			break
		}
	}
	if !foundPost1 {
		t.Fatalf("expected post-1 in data/posts.json, got %+v", decodedPosts)
	}
}

func TestUTF8RuneSafeTruncationAndNoDuplicateFontImport(t *testing.T) {
	// Multi-byte UTF-8 title > 22 bytes & > 22 runes in ComputeGraphLayout.
	multiTitle := strings.Repeat("日", 30)
	nodes, _ := templates.ComputeGraphLayout(model.DocGraph{
		Nodes: []model.DocNode{{ID: "n1", Slug: "n1", Title: multiTitle}},
	})
	if len(nodes) != 1 || !utf8.ValidString(nodes[0].Title) || utf8.RuneCountInString(nodes[0].Title) != 22 {
		t.Fatalf("expected valid 22-rune title, got %q (valid=%v runes=%d)", nodes[0].Title, utf8.ValidString(nodes[0].Title), utf8.RuneCountInString(nodes[0].Title))
	}

	// Malformed non-ASCII date fallback must remain valid UTF-8.
	badDate := strings.Repeat("é", 15)
	if got := templates.FormatReadableDate(badDate); !utf8.ValidString(got) || utf8.RuneCountInString(got) != 10 {
		t.Fatalf("FormatReadableDate returned invalid UTF-8 or wrong rune count: %q", got)
	}
	if got := templates.FormatEventDate(badDate); !utf8.ValidString(got) || utf8.RuneCountInString(got) != 10 {
		t.Fatalf("FormatEventDate returned invalid UTF-8 or wrong rune count: %q", got)
	}

	// HomePage companyInitials with multi-byte company name must render valid UTF-8 2-rune initials.
	var buf bytes.Buffer
	pub := model.PublicPortfolio{
		Basic: model.PublicBasicInfo{Name: "Dat Do", Label: "Engineer"},
		Work:  []model.PublicWorkEntry{{Company: "日本語会社", Position: "SWE"}},
	}
	if err := templates.HomePage(pub, model.PublicEventFeed{}, nil, templates.SiteConfig{}).Render(context.Background(), &buf); err != nil {
		t.Fatalf("HomePage render: %v", err)
	}
	htmlStr := buf.String()
	if !utf8.ValidString(htmlStr) || !strings.Contains(htmlStr, "日本") {
		t.Fatalf("expected valid UTF-8 2-rune company initials '日本' in HomePage output")
	}

	// site.css must not duplicate the Google Fonts @import already present in layout.templ.
	cssRaw, err := os.ReadFile(filepath.Join("styles", "site.css"))
	if err != nil {
		t.Fatalf("read styles/site.css: %v", err)
	}
	if strings.Contains(string(cssRaw), "fonts.googleapis.com") {
		t.Fatalf("styles/site.css should not duplicate fonts.googleapis.com @import")
	}
}
