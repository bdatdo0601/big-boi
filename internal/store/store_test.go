package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestLocalStoreCRUDValidationFilterAndFTS(t *testing.T) {
	ctx := context.Background()
	st, err := OpenLocalStore(":memory:")
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Invalid post (bad slug) fails schema validation.
	_, err = st.Upsert(ctx, CollectionPosts, "bad-post", model.Post{
		ID:        "bad-post",
		Slug:      "INVALID SLUG!",
		Title:     "Bad",
		Kind:      "article",
		Source:    "studio",
		Status:    "draft",
		Body:      "hello",
		UpdatedAt: "2026-12-09T12:00:00Z",
	})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for bad slug, got %v", err)
	}

	repo := NewRepository(st)
	if err := SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatalf("SeedLocalStoreIfEmpty: %v", err)
	}

	// Verify idempotent seed.
	if err := SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatalf("second SeedLocalStoreIfEmpty: %v", err)
	}

	pubPosts, err := repo.ListPosts(ctx, true)
	if err != nil || len(pubPosts) != 1 || pubPosts[0].Slug != "rebuilding-big-boi-v2" {
		t.Fatalf("unexpected published posts: %+v err=%v", pubPosts, err)
	}
	allPosts, err := repo.ListPosts(ctx, false)
	if err != nil || len(allPosts) != 2 {
		t.Fatalf("expected 2 total posts, got %d err=%v", len(allPosts), err)
	}

	// Filter by array membership (tags).
	goTagged, err := st.List(ctx, CollectionPosts, ListOptions{
		Filters: map[string]string{"tags": "go"},
	})
	if err != nil || len(goTagged) != 2 {
		t.Fatalf("expected 2 go-tagged posts, got %d err=%v", len(goTagged), err)
	}

	// FTS5 search across collections.
	hits, err := repo.KnowledgeSearch(ctx, "Typst", 10)
	if err != nil || len(hits) == 0 {
		t.Fatalf("expected FTS search hits for Typst, got %+v err=%v", hits, err)
	}

	// Delete check.
	if err := st.Delete(ctx, CollectionPosts, "post-local-draft"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Get(ctx, CollectionPosts, "post-local-draft"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestFleetStoreHTTPClient(t *testing.T) {
	ctx := context.Background()
	var gotToken string
	var gotMethod string
	var gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Fleet-Admin-Token")
		gotMethod = r.Method
		gotPath = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/plugins/big-boi/store/collections":
			_, _ = w.Write([]byte(`{"plugin":"big-boi","collections":[{"name":"posts","schema":"schemas/post.schema.json","count":1}]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/plugins/big-boi/store/posts/p1":
			var doc map[string]any
			_ = json.NewDecoder(r.Body).Decode(&doc)
			raw, _ := json.Marshal(doc)
			_ = json.NewEncoder(w).Encode(Record{Collection: "posts", ID: "p1", Data: raw, CreatedAt: "2026-12-09T12:00:00Z", UpdatedAt: "2026-12-09T12:00:00Z"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/plugins/big-boi/store/search"):
			_, _ = w.Write([]byte(`{"records":[{"collection":"posts","id":"p1","data":{"id":"p1","title":"Hello"},"created_at":"2026-12-09T12:00:00Z","updated_at":"2026-12-09T12:00:00Z"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	fs := NewFleetStore(srv.URL, "big-boi", "secret-tok")
	cols, err := fs.Collections(ctx)
	if err != nil || len(cols) != 1 || gotToken != "secret-tok" {
		t.Fatalf("Collections failed: cols=%+v err=%v token=%q", cols, err, gotToken)
	}

	rec, err := fs.Upsert(ctx, CollectionPosts, "p1", map[string]any{"id": "p1", "title": "Hello"})
	if err != nil || rec.ID != "p1" || gotMethod != http.MethodPut {
		t.Fatalf("Upsert failed: rec=%+v err=%v method=%s", rec, err, gotMethod)
	}

	hits, err := fs.Search(ctx, SearchOptions{Query: "Hello", Limit: 5})
	if err != nil || len(hits) != 1 || !strings.Contains(gotPath, "q=Hello") {
		t.Fatalf("Search failed: hits=%+v err=%v path=%s", hits, err, gotPath)
	}
}

func TestLegacyGalleryImportRestoreAndDeleteArtifact(t *testing.T) {
	ctx := context.Background()
	st, err := OpenLocalStore(":memory:")
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	defer func() { _ = st.Close() }()
	repo := NewRepository(st)

	// Empty store imports all 35 legacy photos.
	imported, err := EnsureLegacyGalleryImported(ctx, repo)
	if err != nil {
		t.Fatalf("EnsureLegacyGalleryImported: %v", err)
	}
	if imported != len(LegacyGalleryPhotos) || imported != 35 {
		t.Fatalf("expected 35 legacy gallery imports, got %d", imported)
	}

	arts, err := repo.ListArtifacts(ctx, "public")
	if err != nil || len(arts) != 35 {
		t.Fatalf("expected 35 public artifacts, got %d err=%v", len(arts), err)
	}
	if arts[0].Title != LegacyGalleryPhotos[0].Key || arts[0].URL != LegacyGalleryPhotos[0].URL {
		t.Fatalf("expected first legacy photo %+v, got %+v", LegacyGalleryPhotos[0], arts[0])
	}

	// Second EnsureLegacyGalleryImported does nothing when gallery already has items.
	imported2, err := EnsureLegacyGalleryImported(ctx, repo)
	if err != nil || imported2 != 0 {
		t.Fatalf("expected 0 on second EnsureLegacyGalleryImported, got %d err=%v", imported2, err)
	}

	// Delete one artifact and verify EnsureLegacyGalleryImported stays at 0 (does not resurrect deleted items),
	// while RestoreLegacyGallery restores only the missing one idempotently.
	if err := repo.DeleteArtifact(ctx, "legacy-gal-02"); err != nil {
		t.Fatalf("DeleteArtifact: %v", err)
	}
	if got, err := repo.GetArtifactByKey(ctx, "legacy-gal-02"); err != nil || got != nil {
		t.Fatalf("expected deleted artifact gone, got %+v err=%v", got, err)
	}

	imported3, err := EnsureLegacyGalleryImported(ctx, repo)
	if err != nil || imported3 != 0 {
		t.Fatalf("expected EnsureLegacyGalleryImported to skip when gallery non-empty, got %d err=%v", imported3, err)
	}

	restored, err := RestoreLegacyGallery(ctx, repo)
	if err != nil || restored != 1 {
		t.Fatalf("expected RestoreLegacyGallery to restore 1 missing item, got %d err=%v", restored, err)
	}

	restored2, err := RestoreLegacyGallery(ctx, repo)
	if err != nil || restored2 != 0 {
		t.Fatalf("expected idempotent RestoreLegacyGallery (0), got %d err=%v", restored2, err)
	}
}
