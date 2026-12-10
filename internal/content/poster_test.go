package content

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
			_, _ = w.Write([]byte(`{"docs":[{"cover_i":4242}]}`))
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
