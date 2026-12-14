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

func TestHTTPPosterFetcherGameCoversSteamWikipediaAndRAWG(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	img.Set(0, 0, color.RGBA{R: 90, G: 180, B: 140, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var (
		mu          sync.Mutex
		wikiSawAny  bool
		userAgents  []string
		srvURL      string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		userAgents = append(userAgents, r.Header.Get("User-Agent"))
		mu.Unlock()

		switch r.URL.Path {
		case "/steam/api/storesearch/":
			term := r.URL.Query().Get("term")
			w.Header().Set("Content-Type", "application/json")
			switch term {
			case "Sample Souls":
				_, _ = w.Write([]byte(`{"items":[{"type":"app","name":"Sample Souls Soundtrack","id":99999},{"type":"app","name":"Sample Souls","id":1001,"tiny_image":"` + srvURL + `/steam-img/1001/tiny.jpg"}]}`))
			case "Sample Tactics":
				_, _ = w.Write([]byte(`{"items":[{"type":"app","name":"Sample Tactics","id":1002,"tiny_image":"` + srvURL + `/steam-img/1002/tiny.jpg"}]}`))
			case "Sample Quest":
				// Unrelated title must be rejected so Wikipedia fallback runs.
				_, _ = w.Write([]byte(`{"items":[{"type":"app","name":"Completely Different Racing","id":1003}]}`))
			default:
				_, _ = w.Write([]byte(`{"items":[]}`))
			}
		case "/steam-img/1001/library_600x900_2x.jpg":
			w.Header().Set("Content-Type", "image/png")
			if r.Method != http.MethodHead {
				_, _ = w.Write(pngBytes)
			}
		case "/steam-img/1002/library_600x900_2x.jpg":
			http.NotFound(w, r)
		case "/steam-img/1002/library_600x900.jpg":
			w.Header().Set("Content-Type", "image/png")
			if r.Method != http.MethodHead {
				_, _ = w.Write(pngBytes)
			}
		case "/wiki/w/api.php":
			if r.URL.Query().Get("pilicense") == "any" {
				mu.Lock()
				wikiSawAny = true
				mu.Unlock()
			}
			gsr := r.URL.Query().Get("gsrsearch")
			w.Header().Set("Content-Type", "application/json")
			if gsr == "Sample Quest video game" {
				_, _ = w.Write([]byte(`{"query":{"pages":{"1":{"pageid":1,"index":1,"title":"List of Sample Quest games","original":{"source":"` + srvURL + `/wiki-img/ignored.png"}},"2":{"pageid":2,"index":2,"title":"Sample Quest (video game)","original":{"source":"` + srvURL + `/wiki-img/logo.svg"},"thumbnail":{"source":"` + srvURL + `/wiki-img/sample-quest-thumb.png"}},"3":{"pageid":3,"index":3,"title":"Sample Quest 2","original":{"source":"` + srvURL + `/wiki-img/other.png"}}}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"query":{"pages":{}}}`))
		case "/wiki-img/sample-quest-thumb.png", "/rawg-img/indie-odyssey.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/rawg/games":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("search") == "Indie Odyssey" && r.URL.Query().Get("key") == "rawg-test-key" {
				_, _ = w.Write([]byte(`{"results":[{"name":"Indie Odyssey","background_image":"` + srvURL + `/rawg-img/indie-odyssey.png"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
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

	fetcher := &HTTPPosterFetcher{
		SteamBaseURL:      srv.URL + "/steam",
		SteamImageBaseURL: srv.URL + "/steam-img",
		WikipediaBaseURL:  srv.URL + "/wiki",
		RAWGAPIKey:        "rawg-test-key",
		RAWGBaseURL:       srv.URL + "/rawg",
		MediaStore:        mediaStore,
		Repo:              repo,
	}

	// 1. Steam resolves 2:3 box art (skipping soundtrack add-on).
	resSteam, err := fetcher.FetchPoster(ctx, "media-souls", "Sample Souls", "Game")
	if err != nil || resSteam.PosterStatus != "found" || resSteam.PosterAssetKey != "asset://media-poster-souls" {
		t.Fatalf("expected Sample Souls Steam cover, got %+v err=%v", resSteam, err)
	}

	// 2. Steam falls back from 2x 404 to 600x900.jpg.
	resSteamFallback, err := fetcher.FetchPoster(ctx, "media-tactics", "Sample Tactics", "Video-Game")
	if err != nil || resSteamFallback.PosterStatus != "found" || resSteamFallback.PosterAssetKey != "asset://media-poster-tactics" {
		t.Fatalf("expected Sample Tactics Steam 600x900 cover, got %+v err=%v", resSteamFallback, err)
	}

	// 3. Steam rejects unrelated match; Wikipedia pilicense=any resolves thumbnail (skipping List of... and .svg original).
	resWiki, err := fetcher.FetchPoster(ctx, "media-quest", "Sample Quest", "Game")
	if err != nil || resWiki.PosterStatus != "found" || resWiki.PosterAssetKey != "asset://media-poster-quest" {
		t.Fatalf("expected Sample Quest Wikipedia cover, got %+v err=%v", resWiki, err)
	}

	// 4. Optional RAWG fallback when both Steam and Wikipedia miss.
	resRAWG, err := fetcher.FetchPoster(ctx, "media-indie", "Indie Odyssey", "Game")
	if err != nil || resRAWG.PosterStatus != "found" || resRAWG.PosterAssetKey != "asset://media-poster-indie" {
		t.Fatalf("expected Indie Odyssey RAWG cover, got %+v err=%v", resRAWG, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !wikiSawAny {
		t.Fatalf("expected Wikipedia lookup to pass pilicense=any")
	}
	if len(userAgents) == 0 {
		t.Fatalf("expected requests with User-Agent header")
	}
}

func TestSearchPostersMultiCatalogDedupFuzzyRankAndErrorTolerance(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 6))
	img.Set(0, 0, color.RGBA{R: 50, G: 100, B: 200, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tmdb/search/tv":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[
				{"name":"Sample Show: Brotherhood","first_air_date":"2009-04-05","poster_path":"/ssb.jpg"},
				{"name":"Sample Show","first_air_date":"2020-01-01","poster_path":"/ss.jpg"}
			]}`))
		case "/tvmaze/search/shows":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				{"show":{"name":"Sample Show (TVMaze)","type":"Scripted","premiered":"2020-01-01","image":{"original":"` + srvURL + `/tmdb-img/ss.jpg","medium":"` + srvURL + `/tmdb-img/ss-med.jpg"}}},
				{"show":{"name":"Sample Show","type":"Animation","premiered":"2021-06-01","image":{"original":"` + srvURL + `/posters/tvmaze-ss.png","medium":"` + srvURL + `/posters/tvmaze-ss-med.png"}}}
			]`))
		case "/anilist":
			http.Error(w, "anilist unavailable", http.StatusInternalServerError)
		case "/openlibrary/search.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"docs":[{"title":"Sample Book","author_name":["Author One"],"first_publish_year":2018,"cover_i":9911}]}`))
		case "/steam/api/storesearch/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[{"type":"app","name":"Sample Game","id":777,"tiny_image":"` + srvURL + `/steam-img/777/tiny.jpg"}]}`))
		case "/steam-img/777/library_600x900_2x.jpg":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/posters/manual.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/posters/not-image.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("not an image"))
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

	fetcher := &HTTPPosterFetcher{
		TMDBAPIKey:              "tmdb-key",
		TMDBBaseURL:             srv.URL + "/tmdb",
		TMDBImageBaseURL:        srv.URL + "/tmdb-img",
		TVMazeBaseURL:           srv.URL + "/tvmaze",
		JikanBaseURL:            srv.URL + "/jikan",
		AniListBaseURL:          srv.URL + "/anilist",
		OpenLibraryBaseURL:      srv.URL + "/openlibrary",
		OpenLibraryCoverBaseURL: srv.URL + "/ol-covers",
		ITunesBaseURL:           srv.URL + "/itunes",
		SteamBaseURL:            srv.URL + "/steam",
		SteamImageBaseURL:       srv.URL + "/steam-img",
		WikipediaBaseURL:        srv.URL + "/wikipedia",
		MediaStore:              mediaStore,
		Repo:                    repo,
	}

	// Empty query returns empty slice without error.
	emptyOpts, err := fetcher.SearchPosters(ctx, "   ", "TV-Series", 10)
	if err != nil || len(emptyOpts) != 0 {
		t.Fatalf("expected empty options for blank query, got %+v err=%v", emptyOpts, err)
	}

	// TV-Series query hits TMDB + TVMaze, tolerates AniList 500, deduplicates /ss.jpg, and ranks exact match first.
	tvOpts, err := fetcher.SearchPosters(ctx, "Sample Show", "TV-Series", 12)
	if err != nil {
		t.Fatalf("SearchPosters TV-Series failed: %v", err)
	}
	if len(tvOpts) != 3 {
		t.Fatalf("expected 3 deduplicated TV options, got %d: %+v", len(tvOpts), tvOpts)
	}
	if tvOpts[0].Title != "Sample Show" || tvOpts[0].Source != "TMDB" || tvOpts[0].Year != "2020" {
		t.Fatalf("expected exact TMDB match first, got %+v", tvOpts[0])
	}

	// Book search returns OpenLibrary option.
	bookOpts, err := fetcher.SearchPosters(ctx, "Sample Book", "Book", 5)
	if err != nil || len(bookOpts) != 1 || bookOpts[0].Source != "OpenLibrary" || bookOpts[0].Subtitle != "Author One" {
		t.Fatalf("unexpected Book search options: %+v err=%v", bookOpts, err)
	}

	// Game search returns Steam option.
	gameOpts, err := fetcher.SearchPosters(ctx, "Sample Game", "Game", 5)
	if err != nil || len(gameOpts) != 1 || gameOpts[0].Source != "Steam" {
		t.Fatalf("unexpected Game search options: %+v err=%v", gameOpts, err)
	}

	// ApplyPosterURL caches remote image as manual artifact with decoded dimensions.
	applied, err := fetcher.ApplyPosterURL(ctx, "media-show-1", "Sample Show", srv.URL+"/posters/manual.png")
	if err != nil || applied.PosterStatus != "manual" || applied.PosterAssetKey != "asset://media-poster-show-1" {
		t.Fatalf("ApplyPosterURL failed: %+v err=%v", applied, err)
	}
	art, err := repo.GetArtifactByKey(ctx, applied.PosterAssetKey)
	if err != nil || art == nil || art.Width != 4 || art.Height != 6 {
		t.Fatalf("expected decoded dimensions 4x6 on poster artifact, got %+v err=%v", art, err)
	}

	// ApplyPosterURL rejects bad scheme and non-image content.
	if _, err := fetcher.ApplyPosterURL(ctx, "media-show-1", "Sample Show", "ftp://example.com/a.png"); err == nil {
		t.Fatalf("expected error for invalid URL scheme")
	}
	if _, err := fetcher.ApplyPosterURL(ctx, "media-show-1", "Sample Show", srv.URL+"/posters/not-image.txt"); err == nil {
		t.Fatalf("expected error for non-image URL")
	}

	// StorePosterUpload stores PNG bytes with manual status and rejects invalid bytes.
	uploaded, err := StorePosterUpload(ctx, repo, mediaStore, "media-show-2", "Sample Show 2", pngBytes, "poster.png")
	if err != nil || uploaded.PosterStatus != "manual" || uploaded.PosterAssetKey != "asset://media-poster-show-2" {
		t.Fatalf("StorePosterUpload failed: %+v err=%v", uploaded, err)
	}
	if _, err := StorePosterUpload(ctx, repo, mediaStore, "media-show-2", "Sample Show 2", nil, "empty.png"); err == nil {
		t.Fatalf("expected error for empty upload")
	}
	if _, err := StorePosterUpload(ctx, repo, mediaStore, "media-show-2", "Sample Show 2", []byte("<svg></svg>"), "bad.svg"); err == nil {
		t.Fatalf("expected error for SVG upload")
	}
}

func TestHTTPPosterFetcherLookupMetadataGenres(t *testing.T) {
	t.Parallel()
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/anilist":
			var req struct {
				Variables struct {
					Search string `json:"search"`
					Type   string `json:"type"`
				} `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Variables.Type == "MANGA" && req.Variables.Search == "Action Manga" {
				_, _ = w.Write([]byte(`{"data":{"Media":{"title":{"english":"Action Manga","romaji":"Akushon"},"genres":["Action","Adventure","Sci-Fi"],"coverImage":{"extraLarge":"` + srvURL + `/img/manga.jpg"}}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"Media":null}}`))
		case "/jikan/manga":
			_, _ = w.Write([]byte(`{"data":[{"title":"Fallback Manga","genres":[{"name":"Action"},{"name":"Comedy"}],"images":{"jpg":{"large_image_url":"` + srvURL + `/img/jikan.jpg"}}}]}`))
		case "/tmdb/search/movie":
			_, _ = w.Write([]byte(`{"results":[{"title":"Sample Movie","poster_path":"/m.jpg","genre_ids":[28,878]}]}`))
		case "/tvmaze/singlesearch/shows":
			_, _ = w.Write([]byte(`{"name":"Sample Show","genres":["Drama","Science-Fiction"],"image":{"original":"` + srvURL + `/img/tv.jpg"}}`))
		case "/openlibrary/search.json":
			_, _ = w.Write([]byte(`{"docs":[{"title":"Sample Book","cover_i":101,"subject":["Fiction","Science Fiction","Juvenile audience","Fantasy"]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	fetcher := &HTTPPosterFetcher{
		TMDBAPIKey:              "test-key",
		TMDBBaseURL:             srv.URL + "/tmdb",
		TMDBImageBaseURL:        srv.URL + "/tmdb-img",
		AniListBaseURL:          srv.URL + "/anilist",
		JikanBaseURL:            srv.URL + "/jikan",
		TVMazeBaseURL:           srv.URL + "/tvmaze",
		OpenLibraryBaseURL:      srv.URL + "/openlibrary",
		OpenLibraryCoverBaseURL: srv.URL + "/ol-covers",
	}
	ctx := context.Background()

	// 1. AniList manga returns Action/Adventure/Sci-Fi.
	mangaMeta := fetcher.LookupMetadata(ctx, "Action Manga", "Manga")
	if mangaMeta.Source != "anilist" || len(mangaMeta.Genres) != 3 || mangaMeta.Genres[0] != "Action" || mangaMeta.Genres[1] != "Adventure" {
		t.Fatalf("unexpected AniList manga metadata: %+v", mangaMeta)
	}

	// 2. Jikan manga fallback returns Action/Comedy.
	jikanMeta := fetcher.LookupMetadata(ctx, "Fallback Manga", "Manga")
	if jikanMeta.Source != "jikan" || len(jikanMeta.Genres) != 2 || jikanMeta.Genres[0] != "Action" || jikanMeta.Genres[1] != "Comedy" {
		t.Fatalf("unexpected Jikan manga metadata: %+v", jikanMeta)
	}

	// 3. Plural "Movies" mediaType hits TMDB movie endpoint and normalizes genre_ids [28, 878] -> [Action, Sci-Fi].
	movieMeta := fetcher.LookupMetadata(ctx, "Sample Movie", "Movies")
	if movieMeta.Source != "tmdb" || len(movieMeta.Genres) != 2 || movieMeta.Genres[0] != "Action" || movieMeta.Genres[1] != "Sci-Fi" {
		t.Fatalf("unexpected TMDB movie metadata: %+v", movieMeta)
	}

	// 4. OpenLibrary filters arbitrary subjects down to allowlisted book genres.
	bookMeta := fetcher.LookupMetadata(ctx, "Sample Book", "Books")
	if bookMeta.Source != "openlibrary" || len(bookMeta.Genres) != 3 || bookMeta.Genres[1] != "Sci-Fi" {
		t.Fatalf("unexpected OpenLibrary book metadata: %+v", bookMeta)
	}
}
