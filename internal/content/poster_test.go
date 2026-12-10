package content

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestHTTPPosterFetcherCachesTMDBAndFallbacks(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	img.Set(0, 0, color.RGBA{R: 120, G: 200, B: 255, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tmdb/search/movie":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"poster_path":"/dune.png"}]}`))
		case "/tmdb-img/dune.png", "/posters/andor.png", "/posters/dune-book.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/tvmaze/singlesearch/shows":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"image":{"original":"` + srvURL + `/posters/andor.png"}}`))
		case "/openlibrary/search.json":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("title") == "Dune" {
				_, _ = w.Write([]byte(`{"docs":[{"cover_i":4242}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"docs":[]}`))
		case "/ol-covers/b/id/4242-L.jpg":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(filepath.Join(t.TempDir(), "media"))

	// 1. TMDB lookup when API key is configured.
	tmdbFetcher := &HTTPPosterFetcher{
		TMDBAPIKey:       "test-v3-key",
		TMDBBaseURL:      srv.URL + "/tmdb",
		TMDBImageBaseURL: srv.URL + "/tmdb-img",
		MediaStore:       mediaStore,
		Repo:             repo,
	}
	resTMDB, err := tmdbFetcher.FetchPoster(ctx, "media-dune", "Dune", "Movie")
	if err != nil || resTMDB.PosterStatus != "found" || resTMDB.PosterAssetKey != "asset://media-poster-dune" {
		t.Fatalf("unexpected TMDB poster result: %+v err=%v", resTMDB, err)
	}

	// 2. Zero-key TVMaze fallback for TV-Series.
	freeFetcher := &HTTPPosterFetcher{
		TVMazeBaseURL:           srv.URL + "/tvmaze",
		OpenLibraryBaseURL:      srv.URL + "/openlibrary",
		OpenLibraryCoverBaseURL: srv.URL + "/ol-covers",
		ITunesBaseURL:           srv.URL + "/itunes",
		JikanBaseURL:            srv.URL + "/jikan",
		AniListBaseURL:          srv.URL + "/anilist",
		MediaStore:              mediaStore,
		Repo:                    repo,
	}
	resTV, err := freeFetcher.FetchPoster(ctx, "media-andor", "Andor", "TV-Series")
	if err != nil || resTV.PosterStatus != "found" || resTV.PosterAssetKey != "asset://media-poster-andor" {
		t.Fatalf("unexpected TVMaze poster result: %+v err=%v", resTV, err)
	}

	// 3. Zero-key OpenLibrary fallback for Book.
	resBook, err := freeFetcher.FetchPoster(ctx, "media-book1", "Dune", "Book")
	if err != nil || resBook.PosterStatus != "found" || resBook.PosterAssetKey != "asset://media-poster-book1" {
		t.Fatalf("unexpected OpenLibrary poster result: %+v err=%v", resBook, err)
	}

	// 4. Missing match returns not_found cleanly.
	resMiss, err := freeFetcher.FetchPoster(ctx, "media-none", "Unknown Title XYZ", "Manga")
	if err != nil || resMiss.PosterStatus != "not_found" {
		t.Fatalf("expected not_found on miss, got %+v err=%v", resMiss, err)
	}
}

func TestHTTPPosterFetcherTMDBBearerNormalizationQueriesMultiAndAniList(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	img.Set(0, 0, color.RGBA{R: 255, G: 120, B: 80, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var (
		mu          sync.Mutex
		authHeaders []string
		seenPaths   []string
		anilistReqs []string
		srvURL      string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		seenPaths = append(seenPaths, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()

		switch r.URL.Path {
		case "/tmdb/search/movie":
			q := r.URL.Query().Get("query")
			y := r.URL.Query().Get("year")
			w.Header().Set("Content-Type", "application/json")
			if q == "Superman" && y == "2025" {
				_, _ = w.Write([]byte(`{"results":[{"poster_path":"/superman.png"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/tmdb/search/tv":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/tmdb/search/multi":
			q := r.URL.Query().Get("query")
			w.Header().Set("Content-Type", "application/json")
			if q == "Fall-out" {
				_, _ = w.Write([]byte(`{"results":[{"media_type":"person","poster_path":"/ignored.png"},{"media_type":"tv","poster_path":"/fallout.png"}]}`))
				return
			}
			if q == "Wicked" {
				_, _ = w.Write([]byte(`{"results":[{"media_type":"movie","poster_path":"/wicked.png"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/tmdb-img/superman.png", "/tmdb-img/fallout.png", "/tmdb-img/wicked.png", "/anilist-img/toriko.png", "/anilist-img/frieren.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/anilist":
			var body struct {
				Variables struct {
					Search string `json:"search"`
					Type   string `json:"type"`
				} `json:"variables"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			anilistReqs = append(anilistReqs, body.Variables.Type+":"+body.Variables.Search)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if body.Variables.Type == "MANGA" && body.Variables.Search == "Toriko" {
				_, _ = w.Write([]byte(`{"data":{"Media":{"coverImage":{"extraLarge":"` + srvURL + `/anilist-img/toriko.png"}}}}`))
				return
			}
			if body.Variables.Type == "ANIME" && body.Variables.Search == "Frieren" {
				_, _ = w.Write([]byte(`{"data":{"Media":{"coverImage":{"large":"` + srvURL + `/anilist-img/frieren.png"}}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"Media":null}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(filepath.Join(t.TempDir(), "media"))

	// Leading "Bearer " prefix on v4 token must be normalized without doubling.
	tmdbFetcher := &HTTPPosterFetcher{
		TMDBAPIKey:              "Bearer eyJhbGciOiJIUzI1NiJ9.long.jwt.token.for.testing",
		TMDBBaseURL:             srv.URL + "/tmdb",
		TMDBImageBaseURL:        srv.URL + "/tmdb-img",
		TVMazeBaseURL:           srv.URL + "/tvmaze",
		JikanBaseURL:            srv.URL + "/jikan",
		AniListBaseURL:          srv.URL + "/anilist",
		OpenLibraryBaseURL:      srv.URL + "/openlibrary",
		OpenLibraryCoverBaseURL: srv.URL + "/ol-covers",
		ITunesBaseURL:           srv.URL + "/itunes",
		MediaStore:              mediaStore,
		Repo:                    repo,
	}

	// Trailing year extraction ("Superman 2025" -> query=Superman&year=2025).
	resYear, err := tmdbFetcher.FetchPoster(ctx, "media-sup", "Superman 2025", "Movie")
	if err != nil || resYear.PosterStatus != "found" {
		t.Fatalf("expected Superman 2025 found via year extraction, got %+v err=%v", resYear, err)
	}

	// "Wicked part 1" normalized to "Wicked" and resolved via /search/multi fallback.
	resPart, err := tmdbFetcher.FetchPoster(ctx, "media-wicked", "Wicked part 1", "Movie")
	if err != nil || resPart.PosterStatus != "found" {
		t.Fatalf("expected Wicked part 1 found via /search/multi fallback, got %+v err=%v", resPart, err)
	}

	// "Fall-out (TV)" normalized to "Fall-out" and skips person results in /search/multi.
	resParen, err := tmdbFetcher.FetchPoster(ctx, "media-fallout", "Fall-out (TV)", "TV-Series")
	if err != nil || resParen.PosterStatus != "found" {
		t.Fatalf("expected Fall-out (TV) found via stripped /search/multi fallback, got %+v err=%v", resParen, err)
	}

	// AniList GraphQL cover lookup for Manga and Anime (without TMDB interference on Manga, and after TMDB miss on Anime).
	resManga, err := tmdbFetcher.FetchPoster(ctx, "media-toriko", "Toriko", "Manga")
	if err != nil || resManga.PosterStatus != "found" || resManga.PosterAssetKey != "asset://media-poster-toriko" {
		t.Fatalf("expected Toriko found via AniList MANGA, got %+v err=%v", resManga, err)
	}

	resAnime, err := tmdbFetcher.FetchPoster(ctx, "media-frieren", "Frieren", "Anime")
	if err != nil || resAnime.PosterStatus != "found" || resAnime.PosterAssetKey != "asset://media-poster-frieren" {
		t.Fatalf("expected Frieren found via AniList ANIME, got %+v err=%v", resAnime, err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, ah := range authHeaders {
		if ah != "" && ah != "Bearer eyJhbGciOiJIUzI1NiJ9.long.jwt.token.for.testing" {
			t.Fatalf("unexpected Authorization header (Bearer must not double): %q", ah)
		}
	}
	if len(anilistReqs) < 2 {
		t.Fatalf("expected AniList GraphQL calls for Manga and Anime, got %v", anilistReqs)
	}
	if len(seenPaths) == 0 {
		t.Fatalf("expected TMDB requests recorded")
	}
}
