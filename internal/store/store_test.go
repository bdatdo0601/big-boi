package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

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

func TestFleetStoreStrictLoopbackEdgeToken(t *testing.T) {
	const (
		wantAdmin = "admin-tok"
		wantEdge  = "edge-proxy-tok"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Fleet-Edge-Token") != wantEdge || r.Header.Get("X-Fleet-Client-IP") != "127.0.0.1" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"direct loopback access requires edge proxy token"}`))
			return
		}
		if r.Header.Get("X-Fleet-Admin-Token") != wantAdmin {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"missing or invalid admin token"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"records":[{"collection":"posts","id":"p1","data":{"id":"p1","title":"Strict"},"created_at":"2026-12-23T12:00:00Z","updated_at":"2026-12-23T12:00:00Z"}]}`))
	}))
	defer srv.Close()

	// Without edge token, strict Fleet server rejects direct loopback calls with 403.
	t.Setenv("FLEET_EDGE_TOKEN", "")
	t.Setenv("FLEET_EDGE_TOKEN_FILE", "")
	t.Setenv("FLEET_ADMIN_TOKEN_FILE", "")
	fsNoEdge := NewFleetStore(srv.URL, "big-boi", wantAdmin)
	if _, err := fsNoEdge.List(context.Background(), CollectionPosts, ListOptions{}); err == nil || !strings.Contains(err.Error(), "direct loopback access requires edge proxy token") {
		t.Fatalf("expected 403 loopback edge token error, got %v", err)
	}

	// With FLEET_EDGE_TOKEN set, FleetStore attaches X-Fleet-Edge-Token and X-Fleet-Client-IP.
	t.Setenv("FLEET_EDGE_TOKEN", wantEdge)
	fsWithEdge := NewFleetStore(srv.URL, "big-boi", wantAdmin)
	recs, err := fsWithEdge.List(context.Background(), CollectionPosts, ListOptions{})
	if err != nil || len(recs) != 1 || recs[0].ID != "p1" {
		t.Fatalf("expected strict loopback list to succeed, got recs=%+v err=%v", recs, err)
	}
}

func TestSaveListAndDeleteArtifact(t *testing.T) {
	ctx := context.Background()
	st, err := OpenLocalStore(":memory:")
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	defer func() { _ = st.Close() }()
	repo := NewRepository(st)

	first := model.Artifact{
		ID:         "art-gal-01",
		AssetKey:   "asset://art-gal-01",
		Kind:       "image",
		Title:      "First Photo",
		URL:        "/media/gallery/first.jpg",
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  "2026-12-09T12:00:00Z",
	}
	second := model.Artifact{
		ID:         "art-gal-02",
		AssetKey:   "asset://art-gal-02",
		Kind:       "image",
		Title:      "Second Photo",
		URL:        "/media/gallery/second.jpg",
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  "2026-12-09T11:59:59Z",
	}
	if _, err := repo.SaveArtifact(ctx, first); err != nil {
		t.Fatalf("SaveArtifact first: %v", err)
	}
	if _, err := repo.SaveArtifact(ctx, second); err != nil {
		t.Fatalf("SaveArtifact second: %v", err)
	}

	arts, err := repo.ListArtifacts(ctx, "public")
	if err != nil || len(arts) != 2 {
		t.Fatalf("expected 2 public artifacts, got %d err=%v", len(arts), err)
	}
	if arts[0].Title != first.Title || arts[0].URL != first.URL {
		t.Fatalf("expected first photo %+v, got %+v", first, arts[0])
	}

	if err := repo.DeleteArtifact(ctx, "art-gal-02"); err != nil {
		t.Fatalf("DeleteArtifact: %v", err)
	}
	if got, err := repo.GetArtifactByKey(ctx, "art-gal-02"); err != nil || got != nil {
		t.Fatalf("expected deleted artifact gone, got %+v err=%v", got, err)
	}
	remaining, err := repo.ListArtifacts(ctx, "public")
	if err != nil || len(remaining) != 1 || remaining[0].ID != "art-gal-01" {
		t.Fatalf("expected 1 remaining artifact, got %+v err=%v", remaining, err)
	}
}

func TestRepositoryReverseChronologicalSortingAcrossFormats(t *testing.T) {
	ctx := context.Background()
	st, err := OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := NewRepository(st)

	posts := []model.Post{
		{
			ID: "p-est", Slug: "p-est", Title: "EST Post", Kind: "article", Source: "manual",
			Status: "published", Published: true, Body: "b",
			// 2026-12-10T18:00:00Z
			PublishedAt: "2026-12-10T13:00:00-05:00", UpdatedAt: "2026-12-10T18:00:00Z",
		},
		{
			ID: "p-utc", Slug: "p-utc", Title: "UTC Post", Kind: "thought", Source: "x",
			Status: "published", Published: true, Body: "b",
			// 2026-12-10T19:00:00Z (newer than EST despite smaller hour if compared as strings)
			PublishedAt: "2026-12-10T19:00:00+00:00", UpdatedAt: "2026-12-10T19:00:00Z",
		},
		{
			ID: "p-date-only", Slug: "p-date-only", Title: "Date Only", Kind: "thought", Source: "instagram",
			Status: "published", Published: true, Body: "b",
			PublishedAt: "2025-12-01", UpdatedAt: "2026-12-11T00:00:00Z",
		},
		{
			ID: "p-draft", Slug: "p-draft", Title: "Draft", Kind: "article", Source: "obsidian",
			Status: "draft", Published: false, Body: "b",
			UpdatedAt: "2026-12-11T01:00:00Z",
		},
	}
	for _, p := range posts {
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	gotPosts, err := repo.ListPosts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	wantPostOrder := []string{"p-draft", "p-utc", "p-est", "p-date-only"}
	if len(gotPosts) != len(wantPostOrder) {
		t.Fatalf("expected %d posts, got %d", len(wantPostOrder), len(gotPosts))
	}
	for i, wantID := range wantPostOrder {
		if gotPosts[i].ID != wantID {
			t.Fatalf("ListPosts[%d].ID = %q, want %q (all=%+v)", i, gotPosts[i].ID, wantID, gotPosts)
		}
	}

	events := []model.Event{
		{ID: "e-est", Kind: "post", Source: "x", Title: "EST", Public: true, Timestamp: "2026-12-10T14:00:00-05:00"}, // 19:00Z
		{ID: "e-z", Kind: "post", Source: "x", Title: "Z", Public: true, Timestamp: "2026-12-10T20:00:00Z"},
		{ID: "e-old", Kind: "post", Source: "x", Title: "Old", Public: true, Timestamp: "2023-04-01T12:29:14Z"},
	}
	for _, ev := range events {
		if _, err := repo.UpsertEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	gotEvents, err := repo.ListEvents(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	wantEvtOrder := []string{"e-z", "e-est", "e-old"}
	for i, wantID := range wantEvtOrder {
		if gotEvents[i].ID != wantID {
			t.Fatalf("ListEvents[%d].ID = %q, want %q", i, gotEvents[i].ID, wantID)
		}
	}
}

func TestPortfolioArtifactSchemaUTF8SnippetAndGetArtifactByKey(t *testing.T) {
	ctx := context.Background()
	st, err := OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := NewRepository(st)
	if err := SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	// Portfolio schema accepts Artifact with mimeType, filePath, sha256, and gallery.
	mp, _, err := repo.GetPortfolio(ctx)
	if err != nil || mp == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	mp.Artifacts = append(mp.Artifacts, model.Artifact{
		ID:         "art-schema-1",
		AssetKey:   "asset://art-schema-1",
		Kind:       "image",
		Title:      "Schema Artifact",
		MimeType:   "image/png",
		FilePath:   "/tmp/schema.png",
		StorageKey: "public/media/gallery/abc.png",
		SHA256:     "sha256:abc",
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  "2026-12-11T00:00:00Z",
	})
	if _, err := repo.SavePortfolio(ctx, *mp); err != nil {
		t.Fatalf("SavePortfolio with full Artifact fields failed: %v", err)
	}

	// KnowledgeSearch truncates >180-rune UTF-8 strings without splitting multi-byte runes.
	longUTF8 := strings.Repeat("🚀", 200)
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:        "post-utf8-1",
		Slug:      "post-utf8-1",
		Title:     "Unicode Rocket Test",
		Kind:      "article",
		Source:    "studio",
		Status:    "draft",
		Summary:   longUTF8,
		Body:      "Unicode Rocket Test body",
		UpdatedAt: "2026-12-11T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	hits, err := repo.KnowledgeSearch(ctx, "Rocket", 10)
	if err != nil || len(hits) == 0 {
		t.Fatalf("KnowledgeSearch failed: hits=%+v err=%v", hits, err)
	}
	var foundUTF8 bool
	for _, h := range hits {
		if h.EntityID == "post-utf8-1" {
			foundUTF8 = true
			if !utf8.ValidString(h.Snippet) {
				t.Fatalf("snippet contains invalid UTF-8: %q", h.Snippet)
			}
			if gotRunes := len([]rune(h.Snippet)); gotRunes != 180 {
				t.Fatalf("expected 180 runes in truncated snippet, got %d", gotRunes)
			}
		}
	}
	if !foundUTF8 {
		t.Fatalf("expected post-utf8-1 in search hits: %+v", hits)
	}

	// GetArtifactByKey matches normalized asset:// and ID forms.
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "resume-rv-99",
		AssetKey:   "asset://resume-rv-99.pdf",
		Kind:       "pdf",
		Title:      "Resume PDF",
		Visibility: "private",
		CreatedAt:  "2026-12-11T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	for _, lookup := range []string{"resume-rv-99", " asset://resume-rv-99 ", "asset://resume-rv-99.pdf", "resume-rv-99.pdf"} {
		got, gErr := repo.GetArtifactByKey(ctx, lookup)
		if gErr != nil || got == nil || got.ID != "resume-rv-99" {
			t.Fatalf("GetArtifactByKey(%q) = %+v err=%v", lookup, got, gErr)
		}
	}
}
