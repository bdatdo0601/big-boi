package content

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxPosterBytes      = 10 << 20
	posterUserAgent     = "big-boi/2.0 (media-poster-lookup; +https://github.com/bdatdo0601/big-boi)"
	defaultSteamBaseURL = "https://store.steampowered.com"
)

var (
	trailingYearRe = regexp.MustCompile(`(?i)\s*(?:\(\s*((?:19|20)\d{2})\s*\)|((?:19|20)\d{2}))\s*$`)
	parenSuffixRe  = regexp.MustCompile(`\s*\([^)]*\)\s*`)
	partSuffixRe   = regexp.MustCompile(`(?i)\s+(?:part|pt\.?)\s+(?:\d+|i{1,3}|iv|vi{0,3}|one|two|three)\s*$`)
)

// MediaMetadata holds authoritative catalog metadata and poster URL for a media entry.
type MediaMetadata struct {
	Title     string   `json:"title,omitempty"`
	MediaType string   `json:"mediaType,omitempty"`
	Genres    []string `json:"genres,omitempty"`
	PosterURL string   `json:"posterUrl,omitempty"`
	Source    string   `json:"source,omitempty"`
}

// PosterResult describes the outcome of a poster lookup and caching pass.
type PosterResult struct {
	PosterAssetKey string
	PosterURL      string
	PosterStatus   string
	Genres         []string
}

// PosterOption describes one selectable poster candidate returned by SearchPosters.
type PosterOption struct {
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle,omitempty"`
	Year      string `json:"year,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Source    string `json:"source"`
	ImageURL  string `json:"imageUrl"`
	ThumbURL  string `json:"thumbUrl,omitempty"`
}

// PosterFetcher resolves a cover/poster image for a media title.
type PosterFetcher interface {
	FetchPoster(ctx context.Context, mediaID, title, mediaType string) (PosterResult, error)
}

// PosterSearcher searches multiple poster candidates and applies a chosen image URL.
type PosterSearcher interface {
	SearchPosters(ctx context.Context, query, mediaType string, limit int) ([]PosterOption, error)
	ApplyPosterURL(ctx context.Context, mediaID, title, imageURL string) (PosterResult, error)
}

// HTTPPosterFetcher looks up posters from TMDB (optional) and zero-key public catalogs, caching images in mediaStore.
type HTTPPosterFetcher struct {
	TMDBAPIKey              string
	TMDBBaseURL             string
	TMDBImageBaseURL        string
	TVMazeBaseURL           string
	JikanBaseURL            string
	AniListBaseURL          string
	OpenLibraryBaseURL      string
	OpenLibraryCoverBaseURL string
	ITunesBaseURL           string
	SteamBaseURL            string
	SteamImageBaseURL       string
	WikipediaBaseURL        string
	RAWGAPIKey              string
	RAWGBaseURL             string
	HTTPClient              *http.Client
	MediaStore              media.ObjectStore
	Repo                    *store.Repository
}

// FetchPoster finds a poster image for title/mediaType and caches it in MediaStore when configured.
func (f *HTTPPosterFetcher) FetchPoster(ctx context.Context, mediaID, title, mediaType string) (PosterResult, error) {
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return PosterResult{PosterStatus: "not_found"}, nil
	}

	meta := f.LookupMetadata(ctx, cleanTitle, mediaType)
	if meta.PosterURL == "" {
		return PosterResult{PosterStatus: "not_found", Genres: meta.Genres}, nil
	}

	if f.MediaStore == nil || f.Repo == nil {
		return PosterResult{PosterURL: meta.PosterURL, PosterStatus: "found", Genres: meta.Genres}, nil
	}

	data, mimeType, ext, err := f.downloadImage(ctx, meta.PosterURL)
	if err != nil || len(data) == 0 {
		return PosterResult{PosterURL: meta.PosterURL, PosterStatus: "found", Genres: meta.Genres}, nil
	}

	res, err := storePosterBytes(ctx, f.Repo, f.MediaStore, mediaID, cleanTitle, data, mimeType, ext, "found")
	if err != nil {
		return res, err
	}
	res.Genres = meta.Genres
	return res, nil
}

// ApplyPosterURL validates, downloads, and stores a user-selected poster URL as a manual poster artifact.
func (f *HTTPPosterFetcher) ApplyPosterURL(ctx context.Context, mediaID, title, imageURL string) (PosterResult, error) {
	rawURL := strings.TrimSpace(imageURL)
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return PosterResult{}, fmt.Errorf("invalid poster URL")
	}

	data, mimeType, ext, err := f.downloadImage(ctx, rawURL)
	if err != nil {
		return PosterResult{}, err
	}
	if len(data) == 0 {
		return PosterResult{}, fmt.Errorf("downloaded poster image is empty")
	}

	if f.MediaStore == nil || f.Repo == nil {
		return PosterResult{PosterURL: rawURL, PosterStatus: "manual"}, nil
	}

	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = "Poster"
	}

	return storePosterBytes(ctx, f.Repo, f.MediaStore, mediaID, cleanTitle, data, mimeType, ext, "manual")
}

// StorePosterUpload validates and stores an uploaded raster image file as a manual poster artifact.
func StorePosterUpload(
	ctx context.Context,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	mediaID, title string,
	data []byte,
	filename string,
) (PosterResult, error) {
	if len(data) == 0 {
		return PosterResult{}, fmt.Errorf("poster image is empty")
	}
	if len(data) > maxPosterBytes {
		return PosterResult{}, fmt.Errorf("poster image exceeds 10 MB limit")
	}

	if media.IsHEIC(data, filename, "") {
		norm, err := media.NormalizeImageForWeb(ctx, nil, data, filename, "")
		if err != nil {
			return PosterResult{}, fmt.Errorf("convert HEIC poster image: %w", err)
		}
		data = norm.Data
		filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + norm.Ext
	}

	mimeType := http.DetectContentType(data)
	var ext string
	switch mimeType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	case "image/gif":
		ext = ".gif"
	default:
		return PosterResult{}, fmt.Errorf("unsupported poster image format %q (expected JPEG, PNG, WebP, GIF, or HEIC)", mimeType)
	}

	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		base := filepath.Base(strings.TrimSpace(filename))
		cleanTitle = strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	if cleanTitle == "" {
		cleanTitle = "Poster"
	}

	return storePosterBytes(ctx, repo, mediaStore, mediaID, cleanTitle, data, mimeType, ext, "manual")
}

func storePosterBytes(
	ctx context.Context,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	mediaID, title string,
	data []byte,
	mimeType, ext, status string,
) (PosterResult, error) {
	if mediaStore == nil || repo == nil || len(data) == 0 {
		return PosterResult{PosterStatus: "not_found"}, nil
	}
	var width, height int
	if cfgImg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil {
		if cfgImg.Width > 0 && cfgImg.Height > 0 {
			width = cfgImg.Width
			height = cfgImg.Height
		}
	}
	sha := store.SHA256Hex(string(data))
	stored, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryUploads,
		Visibility:  "public",
		SHA256:      sha,
		Ext:         ext,
		ContentType: mimeType,
		Data:        data,
	})
	if err != nil {
		return PosterResult{}, err
	}
	artID := "media-poster-" + strings.TrimPrefix(mediaID, "media-")
	assetKey := "asset://" + artID
	nowISO := time.Now().UTC().Format(time.RFC3339)
	existing, _ := repo.GetArtifactByKey(ctx, assetKey)
	createdAt := nowISO
	if existing != nil && existing.CreatedAt != "" {
		createdAt = existing.CreatedAt
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         artID,
		AssetKey:   assetKey,
		Kind:       "image",
		Title:      title + " Poster",
		URL:        stored.PublicURL,
		MimeType:   mimeType,
		FilePath:   stored.LocalPath,
		StorageKey: stored.StorageKey,
		SHA256:     "sha256:" + sha,
		Width:      width,
		Height:     height,
		Visibility: "public",
		Gallery:    false,
		CreatedAt:  createdAt,
	}); err != nil {
		return PosterResult{}, err
	}
	return PosterResult{
		PosterAssetKey: assetKey,
		PosterURL:      stored.PublicURL,
		PosterStatus:   status,
	}, nil
}

func (f *HTTPPosterFetcher) client() *http.Client {
	if f.HTTPClient != nil {
		return f.HTTPClient
	}
	return &http.Client{Timeout: 8 * time.Second}
}

type tmdbSearchCandidate struct {
	query string
	year  string
}

func normalizeTMDBKey(raw string) (string, bool) {
	key := strings.TrimSpace(raw)
	if len(key) >= 7 && strings.EqualFold(key[:7], "bearer ") {
		key = strings.TrimSpace(key[7:])
	}
	if key == "" {
		return "", false
	}
	isBearer := strings.Contains(key, ".") || len(key) > 40
	return key, isBearer
}

func stripParenText(title string) string {
	cleaned := parenSuffixRe.ReplaceAllString(title, " ")
	return strings.Join(strings.Fields(cleaned), " ")
}

func buildTitleCandidates(title string) []string {
	clean := strings.TrimSpace(title)
	if clean == "" {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	add := func(s string) {
		s = strings.Join(strings.Fields(s), " ")
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(clean)
	if m := trailingYearRe.FindStringIndex(clean); m != nil {
		add(clean[:m[0]])
	}
	if noParen := stripParenText(clean); noParen != "" && noParen != clean {
		add(noParen)
		if m := trailingYearRe.FindStringIndex(noParen); m != nil {
			add(noParen[:m[0]])
		}
	}
	return out
}

func normalizeGameTitle(s string) string {
	s = strings.ReplaceAll(s, "™", " ")
	s = strings.ReplaceAll(s, "®", " ")
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func scoreGameTitleMatch(query, candidate string) int {
	nq := normalizeGameTitle(query)
	nc := normalizeGameTitle(candidate)
	if nq == "" || nc == "" {
		return 0
	}
	if nq == nc {
		return 100
	}
	if strings.HasPrefix(nc, nq+" ") || strings.HasPrefix(nq, nc+" ") {
		return 85
	}
	if strings.Contains(nc, nq) || strings.Contains(nq, nc) {
		return 70
	}
	qTokens := strings.Fields(nq)
	cTokens := strings.Fields(nc)
	if len(qTokens) == 0 || len(cTokens) == 0 {
		return 0
	}
	cSet := make(map[string]bool, len(cTokens))
	for _, t := range cTokens {
		cSet[t] = true
	}
	matches := 0
	maxLen := 0
	for _, t := range qTokens {
		if cSet[t] {
			matches++
			if len(t) > maxLen {
				maxLen = len(t)
			}
		}
	}
	if matches == len(qTokens) {
		return 60
	}
	if matches*5 >= len(qTokens)*3 && (matches >= 2 || maxLen >= 4) {
		return 40
	}
	return 0
}

var steamAddonKeywords = []string{"soundtrack", "ost", "artbook", "playtest", "demo"}

func hasUnrequestedAddonWord(query, candidate string) bool {
	nq := " " + normalizeGameTitle(query) + " "
	nc := " " + normalizeGameTitle(candidate) + " "
	for _, kw := range steamAddonKeywords {
		if strings.Contains(nc, " "+kw+" ") && !strings.Contains(nq, " "+kw+" ") {
			return true
		}
	}
	return false
}

func buildTMDBSearchQueries(title string) []tmdbSearchCandidate {
	clean := strings.TrimSpace(title)
	if clean == "" {
		return nil
	}
	var candidates []tmdbSearchCandidate
	seen := make(map[tmdbSearchCandidate]bool)
	add := func(q, y string) {
		q = strings.Join(strings.Fields(q), " ")
		if q == "" {
			return
		}
		cand := tmdbSearchCandidate{query: q, year: y}
		if !seen[cand] {
			seen[cand] = true
			candidates = append(candidates, cand)
		}
	}

	add(clean, "")

	if m := trailingYearRe.FindStringSubmatchIndex(clean); len(m) >= 6 {
		year := ""
		if m[2] >= 0 {
			year = clean[m[2]:m[3]]
		} else if m[4] >= 0 {
			year = clean[m[4]:m[5]]
		}
		stripped := strings.TrimSpace(clean[:m[0]])
		if stripped != "" && year != "" {
			add(stripped, year)
			add(stripped, "")
		}
	}

	if noParen := stripParenText(clean); noParen != "" && noParen != clean {
		add(noParen, "")
	}

	for _, base := range []string{clean, stripParenText(clean)} {
		if base == "" {
			continue
		}
		if loc := partSuffixRe.FindStringIndex(base); loc != nil {
			noPart := strings.TrimSpace(base[:loc[0]])
			if noPart != "" {
				add(noPart, "")
			}
		}
	}

	return candidates
}

// LookupMetadata resolves authoritative genres, canonical title, and poster URL from configured catalogs.
func (f *HTTPPosterFetcher) LookupMetadata(ctx context.Context, title, mediaType string) MediaMetadata {
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return MediaMetadata{}
	}
	lowerType := strings.ToLower(strings.TrimSpace(mediaType))
	if key, _ := normalizeTMDBKey(f.TMDBAPIKey); key != "" &&
		(lowerType == "" || lowerType == "media" || lowerType == "movie" || lowerType == "movies" || lowerType == "film" ||
			lowerType == "tv-series" || lowerType == "tv" || lowerType == "series" || lowerType == "anime" || lowerType == "documentary") {
		if m := f.lookupTMDBMeta(ctx, cleanTitle, lowerType); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	}

	switch lowerType {
	case "tv-series", "tv", "series", "show":
		if m := f.lookupTVMazeMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if stripped := stripParenText(cleanTitle); stripped != "" && stripped != cleanTitle {
			if m := f.lookupTVMazeMeta(ctx, stripped); m.PosterURL != "" || len(m.Genres) > 0 {
				return m
			}
		}
		if m := f.lookupJikanMeta(ctx, cleanTitle, "anime"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	case "anime":
		if m := f.lookupAniListMeta(ctx, cleanTitle, "ANIME"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if m := f.lookupJikanMeta(ctx, cleanTitle, "anime"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if m := f.lookupTVMazeMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	case "manga":
		if m := f.lookupAniListMeta(ctx, cleanTitle, "MANGA"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if m := f.lookupJikanMeta(ctx, cleanTitle, "manga"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if m := f.lookupOpenLibraryMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	case "book", "books", "novel":
		if m := f.lookupOpenLibraryMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	case "movie", "movies", "film", "documentary":
		if m := f.lookupITunesMeta(ctx, cleanTitle, "movie"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	case "game", "games", "video-game", "video-games", "videogame", "videogames", "video game", "video games", "gaming":
		if u := f.lookupSteamGame(ctx, cleanTitle); u != "" {
			return MediaMetadata{Title: cleanTitle, PosterURL: u, Source: "steam"}
		}
		if u := f.lookupWikipediaGame(ctx, cleanTitle); u != "" {
			return MediaMetadata{Title: cleanTitle, PosterURL: u, Source: "wikipedia"}
		}
		if m := f.lookupRAWGGameMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	default:
		if m := f.lookupTVMazeMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if m := f.lookupITunesMeta(ctx, cleanTitle, "movie"); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
		if m := f.lookupOpenLibraryMeta(ctx, cleanTitle); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	}
	return MediaMetadata{}
}

var tmdbGenreIDMap = map[int][]string{
	28:    {"Action"},
	12:    {"Adventure"},
	16:    {"Animation"},
	35:    {"Comedy"},
	80:    {"Crime"},
	99:    {"Documentary"},
	18:    {"Drama"},
	10751: {"Family"},
	14:    {"Fantasy"},
	36:    {"History"},
	27:    {"Horror"},
	10402: {"Music"},
	9648:  {"Mystery"},
	10749: {"Romance"},
	878:   {"Sci-Fi"},
	53:    {"Thriller"},
	10752: {"War"},
	37:    {"Western"},
	10759: {"Action", "Adventure"},
	10762: {"Kids"},
	10764: {"Reality"},
	10765: {"Sci-Fi", "Fantasy"},
	10768: {"War", "Politics"},
}

var bookGenreAllowlist = map[string]string{
	"fantasy":         "Fantasy",
	"science fiction": "Sci-Fi",
	"sci-fi":          "Sci-Fi",
	"fiction":         "Fiction",
	"mystery":         "Mystery",
	"thriller":        "Thriller",
	"thrillers":       "Thriller",
	"horror":          "Horror",
	"romance":         "Romance",
	"history":         "History",
	"historical":      "History",
	"biography":       "Biography",
	"autobiography":   "Biography",
	"philosophy":      "Philosophy",
	"science":         "Science",
	"business":        "Business",
	"economics":       "Business",
	"self-help":       "Self-Help",
	"non-fiction":     "Non-Fiction",
	"nonfiction":      "Non-Fiction",
}

func normalizeCatalogGenres(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	add := func(g string) {
		clean := strings.TrimSpace(g)
		if clean == "" {
			return
		}
		lower := strings.ToLower(clean)
		if seen[lower] || len(out) >= 4 {
			return
		}
		seen[lower] = true
		out = append(out, clean)
	}
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		switch strings.ToLower(trimmed) {
		case "":
			continue
		case "science fiction":
			add("Sci-Fi")
		case "sci-fi & fantasy":
			add("Sci-Fi")
			add("Fantasy")
		case "action & adventure":
			add("Action")
			add("Adventure")
		case "war & politics":
			add("War")
			add("Politics")
		default:
			add(trimmed)
		}
	}
	return out
}

func (f *HTTPPosterFetcher) lookupTMDBMeta(ctx context.Context, title, lowerType string) MediaMetadata {
	key, isBearer := normalizeTMDBKey(f.TMDBAPIKey)
	if key == "" {
		return MediaMetadata{}
	}
	base := strings.TrimRight(nonEmpty(f.TMDBBaseURL, "https://api.themoviedb.org/3"), "/")
	imgBase := strings.TrimRight(nonEmpty(f.TMDBImageBaseURL, "https://image.tmdb.org/t/p/w500"), "/")

	kindPath := "multi"
	switch lowerType {
	case "tv-series", "tv", "series", "show", "anime":
		kindPath = "tv"
	case "movie", "movies", "film", "documentary":
		kindPath = "movie"
	}

	candidates := buildTMDBSearchQueries(title)
	if m := f.searchTMDBPathMeta(ctx, base, imgBase, kindPath, key, isBearer, candidates); m.PosterURL != "" || len(m.Genres) > 0 {
		return m
	}
	if kindPath != "multi" {
		var multiCandidates []tmdbSearchCandidate
		seenMulti := make(map[string]bool)
		for _, c := range candidates {
			if !seenMulti[c.query] {
				seenMulti[c.query] = true
				multiCandidates = append(multiCandidates, tmdbSearchCandidate{query: c.query})
			}
		}
		if m := f.searchTMDBPathMeta(ctx, base, imgBase, "multi", key, isBearer, multiCandidates); m.PosterURL != "" || len(m.Genres) > 0 {
			return m
		}
	}
	return MediaMetadata{}
}

func (f *HTTPPosterFetcher) searchTMDBPathMeta(
	ctx context.Context,
	base, imgBase, kindPath, key string,
	isBearer bool,
	candidates []tmdbSearchCandidate,
) MediaMetadata {
	for _, cand := range candidates {
		target := fmt.Sprintf("%s/search/%s?query=%s&include_adult=false&language=en-US&page=1", base, kindPath, url.QueryEscape(cand.query))
		if cand.year != "" {
			switch kindPath {
			case "movie":
				target += "&year=" + url.QueryEscape(cand.year)
			case "tv":
				target += "&first_air_date_year=" + url.QueryEscape(cand.year)
			}
		}
		headers := map[string]string{"Accept": "application/json"}
		if isBearer {
			headers["Authorization"] = "Bearer " + key
		} else {
			target += "&api_key=" + url.QueryEscape(key)
		}

		var out struct {
			Results []struct {
				MediaType  string `json:"media_type"`
				Title      string `json:"title"`
				Name       string `json:"name"`
				PosterPath string `json:"poster_path"`
				GenreIDs   []int  `json:"genre_ids"`
			} `json:"results"`
		}
		if err := f.getJSON(ctx, target, headers, &out); err != nil {
			log.Printf("tmdb poster lookup (%s %q) warning: %v", kindPath, cand.query, err)
			continue
		}
		for _, item := range out.Results {
			if strings.EqualFold(strings.TrimSpace(item.MediaType), "person") {
				continue
			}
			var rawGenres []string
			for _, id := range item.GenreIDs {
				rawGenres = append(rawGenres, tmdbGenreIDMap[id]...)
			}
			genres := normalizeCatalogGenres(rawGenres)
			poster := ""
			if strings.TrimSpace(item.PosterPath) != "" {
				poster = imgBase + item.PosterPath
			}
			if poster != "" || len(genres) > 0 {
				return MediaMetadata{
					Title:     nonEmpty(strings.TrimSpace(item.Title), strings.TrimSpace(item.Name)),
					Genres:    genres,
					PosterURL: poster,
					Source:    "tmdb",
				}
			}
		}
	}
	return MediaMetadata{}
}

func (f *HTTPPosterFetcher) lookupAniListMeta(ctx context.Context, title, mediaType string) MediaMetadata {
	target := strings.TrimRight(nonEmpty(f.AniListBaseURL, "https://graphql.anilist.co"), "/")
	payload := map[string]any{
		"query": "query ($search: String, $type: MediaType) { Media(search: $search, type: $type) { title { english romaji } genres coverImage { extraLarge large } } }",
		"variables": map[string]string{
			"search": title,
			"type":   mediaType,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return MediaMetadata{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(bodyBytes))
	if err != nil {
		return MediaMetadata{}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", posterUserAgent)
	resp, err := f.client().Do(req)
	if err != nil {
		return MediaMetadata{}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return MediaMetadata{}
	}
	var out struct {
		Data struct {
			Media *struct {
				Title struct {
					English string `json:"english"`
					Romaji  string `json:"romaji"`
				} `json:"title"`
				Genres     []string `json:"genres"`
				CoverImage struct {
					ExtraLarge string `json:"extraLarge"`
					Large      string `json:"large"`
				} `json:"coverImage"`
			} `json:"Media"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil || out.Data.Media == nil {
		return MediaMetadata{}
	}
	m := out.Data.Media
	return MediaMetadata{
		Title:     nonEmpty(strings.TrimSpace(m.Title.English), strings.TrimSpace(m.Title.Romaji)),
		Genres:    normalizeCatalogGenres(m.Genres),
		PosterURL: nonEmpty(strings.TrimSpace(m.CoverImage.ExtraLarge), strings.TrimSpace(m.CoverImage.Large)),
		Source:    "anilist",
	}
}

func (f *HTTPPosterFetcher) lookupTVMazeMeta(ctx context.Context, title string) MediaMetadata {
	base := strings.TrimRight(nonEmpty(f.TVMazeBaseURL, "https://api.tvmaze.com"), "/")
	target := fmt.Sprintf("%s/singlesearch/shows?q=%s", base, url.QueryEscape(title))
	var out struct {
		Name   string   `json:"name"`
		Genres []string `json:"genres"`
		Image  *struct {
			Original string `json:"original"`
			Medium   string `json:"medium"`
		} `json:"image"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil {
		return MediaMetadata{}
	}
	poster := ""
	if out.Image != nil {
		poster = nonEmpty(strings.TrimSpace(out.Image.Original), strings.TrimSpace(out.Image.Medium))
	}
	return MediaMetadata{
		Title:     strings.TrimSpace(out.Name),
		Genres:    normalizeCatalogGenres(out.Genres),
		PosterURL: poster,
		Source:    "tvmaze",
	}
}

func (f *HTTPPosterFetcher) lookupJikanMeta(ctx context.Context, title, resource string) MediaMetadata {
	base := strings.TrimRight(nonEmpty(f.JikanBaseURL, "https://api.jikan.moe/v4"), "/")
	target := fmt.Sprintf("%s/%s?q=%s&limit=1", base, resource, url.QueryEscape(title))
	var out struct {
		Data []struct {
			Title        string `json:"title"`
			TitleEnglish string `json:"title_english"`
			Genres       []struct {
				Name string `json:"name"`
			} `json:"genres"`
			Themes []struct {
				Name string `json:"name"`
			} `json:"themes"`
			Images struct {
				JPG struct {
					LargeImageURL string `json:"large_image_url"`
					ImageURL      string `json:"image_url"`
				} `json:"jpg"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Data) == 0 {
		return MediaMetadata{}
	}
	d := out.Data[0]
	var rawGenres []string
	for _, g := range d.Genres {
		rawGenres = append(rawGenres, g.Name)
	}
	if len(rawGenres) == 0 {
		for _, th := range d.Themes {
			rawGenres = append(rawGenres, th.Name)
		}
	}
	return MediaMetadata{
		Title:     nonEmpty(strings.TrimSpace(d.TitleEnglish), strings.TrimSpace(d.Title)),
		Genres:    normalizeCatalogGenres(rawGenres),
		PosterURL: nonEmpty(strings.TrimSpace(d.Images.JPG.LargeImageURL), strings.TrimSpace(d.Images.JPG.ImageURL)),
		Source:    "jikan",
	}
}

func (f *HTTPPosterFetcher) lookupOpenLibraryMeta(ctx context.Context, title string) MediaMetadata {
	base := strings.TrimRight(nonEmpty(f.OpenLibraryBaseURL, "https://openlibrary.org"), "/")
	coverBase := strings.TrimRight(nonEmpty(f.OpenLibraryCoverBaseURL, "https://covers.openlibrary.org"), "/")
	target := fmt.Sprintf("%s/search.json?title=%s&limit=1", base, url.QueryEscape(title))
	var out struct {
		Docs []struct {
			Title   string   `json:"title"`
			CoverI  int      `json:"cover_i"`
			Subject []string `json:"subject"`
		} `json:"docs"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Docs) == 0 {
		return MediaMetadata{}
	}
	doc := out.Docs[0]
	poster := ""
	if doc.CoverI > 0 {
		poster = fmt.Sprintf("%s/b/id/%d-L.jpg", coverBase, doc.CoverI)
	}
	var mappedGenres []string
	for _, subj := range doc.Subject {
		if g, ok := bookGenreAllowlist[strings.ToLower(strings.TrimSpace(subj))]; ok {
			mappedGenres = append(mappedGenres, g)
		}
	}
	return MediaMetadata{
		Title:     strings.TrimSpace(doc.Title),
		Genres:    normalizeCatalogGenres(mappedGenres),
		PosterURL: poster,
		Source:    "openlibrary",
	}
}

func (f *HTTPPosterFetcher) lookupITunesMeta(ctx context.Context, title, mediaKind string) MediaMetadata {
	base := strings.TrimRight(nonEmpty(f.ITunesBaseURL, "https://itunes.apple.com"), "/")
	target := fmt.Sprintf("%s/search?term=%s&media=%s&limit=1", base, url.QueryEscape(title), url.QueryEscape(mediaKind))
	var out struct {
		Results []struct {
			TrackName        string `json:"trackName"`
			PrimaryGenreName string `json:"primaryGenreName"`
			ArtworkURL100    string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Results) == 0 {
		return MediaMetadata{}
	}
	r := out.Results[0]
	poster := strings.TrimSpace(r.ArtworkURL100)
	if poster != "" {
		poster = strings.Replace(poster, "100x100bb", "600x600bb", 1)
	}
	return MediaMetadata{
		Title:     strings.TrimSpace(r.TrackName),
		Genres:    normalizeCatalogGenres([]string{r.PrimaryGenreName}),
		PosterURL: poster,
		Source:    "itunes",
	}
}

func (f *HTTPPosterFetcher) imageURLReachable(ctx context.Context, rawURL string) bool {
	doCheck := func(method string, extraHeaders map[string]string) (int, string, error) {
		req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("User-Agent", posterUserAgent)
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := f.client().Do(req)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
		return resp.StatusCode, ct, nil
	}

	status, ct, err := doCheck(http.MethodHead, nil)
	if err != nil {
		return false
	}
	if status == http.StatusMethodNotAllowed {
		status, ct, err = doCheck(http.MethodGet, map[string]string{"Range": "bytes=0-0"})
		if err != nil {
			return false
		}
	}
	if status < 200 || status >= 300 {
		return false
	}
	return ct == "" || strings.HasPrefix(ct, "image/")
}

func (f *HTTPPosterFetcher) lookupSteamGame(ctx context.Context, title string) string {
	base := strings.TrimRight(nonEmpty(f.SteamBaseURL, defaultSteamBaseURL), "/")
	imgBase := strings.TrimRight(nonEmpty(f.SteamImageBaseURL, "https://shared.fastly.steamstatic.com/store_item_assets/steam/apps"), "/")

	type steamItem struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		ID        int    `json:"id"`
		TinyImage string `json:"tiny_image"`
	}

	for _, q := range buildTitleCandidates(title) {
		target := fmt.Sprintf("%s/api/storesearch/?term=%s&l=english&cc=US", base, url.QueryEscape(q))
		var out struct {
			Items []steamItem `json:"items"`
		}
		if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Items) == 0 {
			continue
		}

		bestIdx := -1
		bestScore := 0
		for i, item := range out.Items {
			if item.ID <= 0 || (item.Type != "" && item.Type != "app") {
				continue
			}
			if hasUnrequestedAddonWord(q, item.Name) {
				continue
			}
			sc := scoreGameTitleMatch(q, item.Name)
			if sc <= 0 {
				continue
			}
			if sc > bestScore || (sc == bestScore && bestIdx >= 0 && len(item.Name) < len(out.Items[bestIdx].Name)) {
				bestScore = sc
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			continue
		}

		chosen := out.Items[bestIdx]
		appPrefix := fmt.Sprintf("%s/%d", imgBase, chosen.ID)
		for _, candidateURL := range []string{
			appPrefix + "/library_600x900_2x.jpg",
			appPrefix + "/library_600x900.jpg",
			appPrefix + "/header.jpg",
		} {
			if f.imageURLReachable(ctx, candidateURL) {
				return candidateURL
			}
		}
		if tiny := strings.TrimSpace(chosen.TinyImage); tiny != "" {
			return tiny
		}
	}
	return ""
}

func isRasterImageURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	pathPart := strings.ToLower(strings.Split(trimmed, "?")[0])
	return !strings.HasSuffix(pathPart, ".svg")
}

func (f *HTTPPosterFetcher) lookupWikipediaGame(ctx context.Context, title string) string {
	base := strings.TrimRight(nonEmpty(f.WikipediaBaseURL, "https://en.wikipedia.org"), "/")

	type wikiPage struct {
		PageID    int    `json:"pageid"`
		Title     string `json:"title"`
		Index     int    `json:"index"`
		Thumbnail *struct {
			Source string `json:"source"`
		} `json:"thumbnail"`
		Original *struct {
			Source string `json:"source"`
		} `json:"original"`
	}

	for _, q := range buildTitleCandidates(title) {
		target := fmt.Sprintf(
			"%s/w/api.php?action=query&generator=search&gsrsearch=%s&gsrlimit=5&prop=pageimages&pilicense=any&piprop=original%%7Cthumbnail&pithumbsize=600&format=json",
			base,
			url.QueryEscape(q+" video game"),
		)
		var out struct {
			Query *struct {
				Pages map[string]wikiPage `json:"pages"`
			} `json:"query"`
		}
		if err := f.getJSON(ctx, target, nil, &out); err != nil || out.Query == nil || len(out.Query.Pages) == 0 {
			continue
		}

		pages := make([]wikiPage, 0, len(out.Query.Pages))
		for _, p := range out.Query.Pages {
			pages = append(pages, p)
		}
		sort.Slice(pages, func(i, j int) bool {
			if pages[i].Index != pages[j].Index {
				return pages[i].Index < pages[j].Index
			}
			return pages[i].PageID < pages[j].PageID
		})

		bestScore := 0
		bestURL := ""
		for _, p := range pages {
			lowerPageTitle := strings.ToLower(strings.TrimSpace(p.Title))
			if strings.HasPrefix(lowerPageTitle, "list of ") || strings.Contains(lowerPageTitle, "(disambiguation)") {
				continue
			}

			coverURL := ""
			if p.Original != nil && isRasterImageURL(p.Original.Source) {
				coverURL = strings.TrimSpace(p.Original.Source)
			} else if p.Thumbnail != nil && isRasterImageURL(p.Thumbnail.Source) {
				coverURL = strings.TrimSpace(p.Thumbnail.Source)
			}
			if coverURL == "" {
				continue
			}

			cleanedTitle := stripParenText(p.Title)
			if cleanedTitle == "" {
				cleanedTitle = p.Title
			}
			sc := scoreGameTitleMatch(q, cleanedTitle)
			if sc <= 0 {
				continue
			}
			if sc > bestScore {
				bestScore = sc
				bestURL = coverURL
			}
		}
		if bestURL != "" {
			return bestURL
		}
	}
	return ""
}

func (f *HTTPPosterFetcher) lookupRAWGGameMeta(ctx context.Context, title string) MediaMetadata {
	key := strings.TrimSpace(f.RAWGAPIKey)
	if key == "" {
		return MediaMetadata{}
	}
	base := strings.TrimRight(nonEmpty(f.RAWGBaseURL, "https://api.rawg.io/api"), "/")
	for _, q := range buildTitleCandidates(title) {
		target := fmt.Sprintf("%s/games?search=%s&page_size=3&key=%s", base, url.QueryEscape(q), url.QueryEscape(key))
		var out struct {
			Results []struct {
				Name            string `json:"name"`
				BackgroundImage string `json:"background_image"`
				Genres          []struct {
					Name string `json:"name"`
				} `json:"genres"`
			} `json:"results"`
		}
		if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Results) == 0 {
			continue
		}
		bestScore := 0
		var best MediaMetadata
		for _, r := range out.Results {
			imgURL := strings.TrimSpace(r.BackgroundImage)
			if imgURL == "" && len(r.Genres) == 0 {
				continue
			}
			sc := scoreGameTitleMatch(q, r.Name)
			if sc > 0 && sc > bestScore {
				bestScore = sc
				var rawGenres []string
				for _, g := range r.Genres {
					rawGenres = append(rawGenres, g.Name)
				}
				best = MediaMetadata{
					Title:     strings.TrimSpace(r.Name),
					Genres:    normalizeCatalogGenres(rawGenres),
					PosterURL: imgURL,
					Source:    "rawg",
				}
			}
		}
		if best.PosterURL != "" || len(best.Genres) > 0 {
			return best
		}
	}
	return MediaMetadata{}
}

func (f *HTTPPosterFetcher) getJSON(ctx context.Context, target string, headers map[string]string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", posterUserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := f.client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(dst)
}

func (f *HTTPPosterFetcher) downloadImage(ctx context.Context, rawURL string) ([]byte, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", "", err
	}
	req.Header.Set("User-Agent", posterUserAgent)
	resp, err := f.client().Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", "", fmt.Errorf("download image HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPosterBytes))
	if err != nil || len(data) == 0 {
		return nil, "", "", err
	}
	ct := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(data)
	}
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", "", fmt.Errorf("unexpected content-type %q", ct)
	}
	ext := strings.ToLower(filepath.Ext(strings.Split(rawURL, "?")[0]))
	switch ct {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	case "image/gif":
		ext = ".gif"
	default:
		if ext == "" || len(ext) > 6 {
			ext = ".jpg"
		}
	}
	return data, ct, ext, nil
}

// SearchPosters queries relevant media catalogs concurrently and returns deduplicated, fuzzy-ranked poster options.
func (f *HTTPPosterFetcher) SearchPosters(ctx context.Context, query, mediaType string, limit int) ([]PosterOption, error) {
	cleanQuery := strings.TrimSpace(query)
	if cleanQuery == "" {
		return []PosterOption{}, nil
	}
	if limit <= 0 {
		limit = 12
	}
	if limit > 24 {
		limit = 24
	}

	searchCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	type searchTask struct {
		run func(context.Context) []PosterOption
	}

	lowerType := strings.ToLower(strings.TrimSpace(mediaType))
	var tasks []searchTask
	addTMDB := func(kind string) {
		if key, _ := normalizeTMDBKey(f.TMDBAPIKey); key != "" {
			tasks = append(tasks, searchTask{run: func(c context.Context) []PosterOption {
				return f.searchTMDBOptions(c, cleanQuery, kind)
			}})
		}
	}

	switch lowerType {
	case "tv-series", "tv", "series", "show":
		addTMDB("tv")
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchTVMazeOptions(c, cleanQuery) }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchAniListOptions(c, cleanQuery, "ANIME") }},
		)
	case "movie", "film", "documentary":
		addTMDB("movie")
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchITunesOptions(c, cleanQuery, "movie") }},
		)
	case "anime":
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchAniListOptions(c, cleanQuery, "ANIME") }},
		)
		addTMDB("tv")
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchJikanOptions(c, cleanQuery, "anime") }},
		)
	case "manga":
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchAniListOptions(c, cleanQuery, "MANGA") }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchJikanOptions(c, cleanQuery, "manga") }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchOpenLibraryOptions(c, cleanQuery) }},
		)
	case "book", "books", "novel":
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchOpenLibraryOptions(c, cleanQuery) }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchITunesOptions(c, cleanQuery, "ebook") }},
		)
	case "game", "games", "video-game", "video-games", "videogame", "videogames", "video game", "video games", "gaming":
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchSteamGameOptions(c, cleanQuery) }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchWikipediaGameOptions(c, cleanQuery) }},
		)
		if strings.TrimSpace(f.RAWGAPIKey) != "" {
			tasks = append(tasks,
				searchTask{run: func(c context.Context) []PosterOption { return f.searchRAWGGameOptions(c, cleanQuery) }},
			)
		}
	default:
		addTMDB("multi")
		tasks = append(tasks,
			searchTask{run: func(c context.Context) []PosterOption { return f.searchTVMazeOptions(c, cleanQuery) }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchITunesOptions(c, cleanQuery, "movie") }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchAniListOptions(c, cleanQuery, "ANIME") }},
			searchTask{run: func(c context.Context) []PosterOption { return f.searchSteamGameOptions(c, cleanQuery) }},
		)
	}

	buckets := make([][]PosterOption, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func(idx int, fn func(context.Context) []PosterOption) {
			defer wg.Done()
			buckets[idx] = fn(searchCtx)
		}(i, task.run)
	}
	wg.Wait()

	type rankedOption struct {
		option   PosterOption
		score    int
		priority int
		order    int
	}

	seenURLs := make(map[string]bool)
	var ranked []rankedOption
	order := 0
	for prio, list := range buckets {
		for _, opt := range list {
			imgURL := strings.TrimSpace(opt.ImageURL)
			if imgURL == "" || seenURLs[imgURL] {
				continue
			}
			seenURLs[imgURL] = true
			opt.ImageURL = imgURL
			if strings.TrimSpace(opt.ThumbURL) == "" {
				opt.ThumbURL = imgURL
			}
			ranked = append(ranked, rankedOption{
				option:   opt,
				score:    scorePosterOptionMatch(cleanQuery, opt.Title, opt.Subtitle),
				priority: prio,
				order:    order,
			})
			order++
		}
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].priority != ranked[j].priority {
			return ranked[i].priority < ranked[j].priority
		}
		return ranked[i].order < ranked[j].order
	})

	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	out := make([]PosterOption, 0, len(ranked))
	for _, r := range ranked {
		out = append(out, r.option)
	}
	return out, nil
}

func extractYear(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 4 {
		return ""
	}
	yr := trimmed[:4]
	for i := 0; i < 4; i++ {
		if yr[i] < '0' || yr[i] > '9' {
			return ""
		}
	}
	return yr
}

func (f *HTTPPosterFetcher) searchTMDBOptions(ctx context.Context, query, kindPath string) []PosterOption {
	key, isBearer := normalizeTMDBKey(f.TMDBAPIKey)
	if key == "" {
		return nil
	}
	base := strings.TrimRight(nonEmpty(f.TMDBBaseURL, "https://api.themoviedb.org/3"), "/")
	imgBase := strings.TrimRight(nonEmpty(f.TMDBImageBaseURL, "https://image.tmdb.org/t/p/w500"), "/")
	thumbBase := strings.Replace(imgBase, "/w500", "/w342", 1)

	candidates := buildTMDBSearchQueries(query)
	if len(candidates) == 0 {
		return nil
	}

	var out []PosterOption
	seen := make(map[string]bool)
	fetchPath := func(kp string, cand tmdbSearchCandidate) {
		target := fmt.Sprintf("%s/search/%s?query=%s&include_adult=false&language=en-US&page=1", base, kp, url.QueryEscape(cand.query))
		if cand.year != "" {
			switch kp {
			case "movie":
				target += "&year=" + url.QueryEscape(cand.year)
			case "tv":
				target += "&first_air_date_year=" + url.QueryEscape(cand.year)
			}
		}
		headers := map[string]string{"Accept": "application/json"}
		if isBearer {
			headers["Authorization"] = "Bearer " + key
		} else {
			target += "&api_key=" + url.QueryEscape(key)
		}

		var resp struct {
			Results []struct {
				Title        string `json:"title"`
				Name         string `json:"name"`
				MediaType    string `json:"media_type"`
				PosterPath   string `json:"poster_path"`
				ReleaseDate  string `json:"release_date"`
				FirstAirDate string `json:"first_air_date"`
			} `json:"results"`
		}
		if err := f.getJSON(ctx, target, headers, &resp); err != nil {
			return
		}
		for _, item := range resp.Results {
			if strings.EqualFold(strings.TrimSpace(item.MediaType), "person") {
				continue
			}
			posterPath := strings.TrimSpace(item.PosterPath)
			title := strings.TrimSpace(nonEmpty(item.Title, item.Name))
			if posterPath == "" || title == "" {
				continue
			}
			imgURL := imgBase + posterPath
			if seen[imgURL] {
				continue
			}
			seen[imgURL] = true
			mt := item.MediaType
			if mt == "" {
				mt = kp
			}
			switch strings.ToLower(mt) {
			case "movie":
				mt = "Movie"
			case "tv":
				mt = "TV-Series"
			}
			out = append(out, PosterOption{
				Title:     title,
				Year:      extractYear(nonEmpty(item.ReleaseDate, item.FirstAirDate)),
				MediaType: mt,
				Source:    "TMDB",
				ImageURL:  imgURL,
				ThumbURL:  thumbBase + posterPath,
			})
			if len(out) >= 8 {
				return
			}
		}
	}

	fetchPath(kindPath, candidates[0])
	if len(out) < 3 && len(candidates) > 1 {
		fetchPath(kindPath, candidates[1])
	}
	if kindPath != "multi" && len(out) < 4 {
		fetchPath("multi", tmdbSearchCandidate{query: candidates[0].query})
	}
	return out
}

func (f *HTTPPosterFetcher) searchTVMazeOptions(ctx context.Context, query string) []PosterOption {
	base := strings.TrimRight(nonEmpty(f.TVMazeBaseURL, "https://api.tvmaze.com"), "/")
	target := fmt.Sprintf("%s/search/shows?q=%s", base, url.QueryEscape(query))
	var resp []struct {
		Show struct {
			Name      string `json:"name"`
			Type      string `json:"type"`
			Premiered string `json:"premiered"`
			Image     *struct {
				Original string `json:"original"`
				Medium   string `json:"medium"`
			} `json:"image"`
		} `json:"show"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil {
		return nil
	}
	out := make([]PosterOption, 0, min(len(resp), 8))
	for _, entry := range resp {
		if entry.Show.Image == nil {
			continue
		}
		imgURL := strings.TrimSpace(nonEmpty(entry.Show.Image.Original, entry.Show.Image.Medium))
		thumbURL := strings.TrimSpace(nonEmpty(entry.Show.Image.Medium, entry.Show.Image.Original))
		if imgURL == "" || strings.TrimSpace(entry.Show.Name) == "" {
			continue
		}
		out = append(out, PosterOption{
			Title:     strings.TrimSpace(entry.Show.Name),
			Subtitle:  strings.TrimSpace(entry.Show.Type),
			Year:      extractYear(entry.Show.Premiered),
			MediaType: "TV-Series",
			Source:    "TVMaze",
			ImageURL:  imgURL,
			ThumbURL:  thumbURL,
		})
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func (f *HTTPPosterFetcher) searchAniListOptions(ctx context.Context, query, anilistType string) []PosterOption {
	target := strings.TrimRight(nonEmpty(f.AniListBaseURL, "https://graphql.anilist.co"), "/")
	payload := map[string]any{
		"query": "query ($search: String, $type: MediaType) { Page(page: 1, perPage: 8) { media(search: $search, type: $type, sort: SEARCH_MATCH) { title { english romaji } seasonYear format coverImage { extraLarge large medium } } } }",
		"variables": map[string]string{
			"search": query,
			"type":   anilistType,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", posterUserAgent)
	resp, err := f.client().Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var parsed struct {
		Data struct {
			Page *struct {
				Media []struct {
					Title struct {
						English string `json:"english"`
						Romaji  string `json:"romaji"`
					} `json:"title"`
					SeasonYear int    `json:"seasonYear"`
					Format     string `json:"format"`
					CoverImage struct {
						ExtraLarge string `json:"extraLarge"`
						Large      string `json:"large"`
						Medium     string `json:"medium"`
					} `json:"coverImage"`
				} `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil || parsed.Data.Page == nil {
		return nil
	}
	mediaType := "Anime"
	if strings.EqualFold(anilistType, "MANGA") {
		mediaType = "Manga"
	}
	out := make([]PosterOption, 0, len(parsed.Data.Page.Media))
	for _, m := range parsed.Data.Page.Media {
		imgURL := strings.TrimSpace(nonEmpty(m.CoverImage.ExtraLarge, m.CoverImage.Large))
		if imgURL == "" {
			imgURL = strings.TrimSpace(m.CoverImage.Medium)
		}
		title := strings.TrimSpace(nonEmpty(m.Title.English, m.Title.Romaji))
		if imgURL == "" || title == "" {
			continue
		}
		subtitle := strings.TrimSpace(m.Format)
		if m.Title.English != "" && m.Title.Romaji != "" && !strings.EqualFold(m.Title.English, m.Title.Romaji) {
			subtitle = strings.TrimSpace(m.Title.Romaji)
		}
		year := ""
		if m.SeasonYear > 0 {
			year = strconv.Itoa(m.SeasonYear)
		}
		thumb := strings.TrimSpace(m.CoverImage.Medium)
		if thumb == "" {
			thumb = strings.TrimSpace(nonEmpty(m.CoverImage.Large, imgURL))
		}
		out = append(out, PosterOption{
			Title:     title,
			Subtitle:  subtitle,
			Year:      year,
			MediaType: mediaType,
			Source:    "AniList",
			ImageURL:  imgURL,
			ThumbURL:  thumb,
		})
	}
	return out
}

func (f *HTTPPosterFetcher) searchJikanOptions(ctx context.Context, query, resource string) []PosterOption {
	base := strings.TrimRight(nonEmpty(f.JikanBaseURL, "https://api.jikan.moe/v4"), "/")
	target := fmt.Sprintf("%s/%s?q=%s&limit=6", base, resource, url.QueryEscape(query))
	var resp struct {
		Data []struct {
			Title        string `json:"title"`
			TitleEnglish string `json:"title_english"`
			Type         string `json:"type"`
			Year         int    `json:"year"`
			Images       struct {
				JPG struct {
					LargeImageURL string `json:"large_image_url"`
					ImageURL      string `json:"image_url"`
				} `json:"jpg"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil {
		return nil
	}
	mediaType := "Anime"
	if resource == "manga" {
		mediaType = "Manga"
	}
	out := make([]PosterOption, 0, len(resp.Data))
	for _, item := range resp.Data {
		imgURL := strings.TrimSpace(nonEmpty(item.Images.JPG.LargeImageURL, item.Images.JPG.ImageURL))
		title := strings.TrimSpace(nonEmpty(item.TitleEnglish, item.Title))
		if imgURL == "" || title == "" {
			continue
		}
		subtitle := strings.TrimSpace(item.Type)
		if item.TitleEnglish != "" && item.Title != "" && !strings.EqualFold(item.TitleEnglish, item.Title) {
			subtitle = strings.TrimSpace(item.Title)
		}
		year := ""
		if item.Year > 0 {
			year = strconv.Itoa(item.Year)
		}
		out = append(out, PosterOption{
			Title:     title,
			Subtitle:  subtitle,
			Year:      year,
			MediaType: mediaType,
			Source:    "Jikan",
			ImageURL:  imgURL,
			ThumbURL:  strings.TrimSpace(nonEmpty(item.Images.JPG.ImageURL, imgURL)),
		})
	}
	return out
}

func (f *HTTPPosterFetcher) searchITunesOptions(ctx context.Context, query, mediaKind string) []PosterOption {
	base := strings.TrimRight(nonEmpty(f.ITunesBaseURL, "https://itunes.apple.com"), "/")
	target := fmt.Sprintf("%s/search?term=%s&media=%s&limit=6", base, url.QueryEscape(query), url.QueryEscape(mediaKind))
	var resp struct {
		Results []struct {
			TrackName        string `json:"trackName"`
			CollectionName   string `json:"collectionName"`
			ArtistName       string `json:"artistName"`
			ReleaseDate      string `json:"releaseDate"`
			PrimaryGenreName string `json:"primaryGenreName"`
			ArtworkURL100    string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil {
		return nil
	}
	mt := "Movie"
	switch mediaKind {
	case "tvShow":
		mt = "TV-Series"
	case "ebook":
		mt = "Book"
	}
	out := make([]PosterOption, 0, len(resp.Results))
	for _, r := range resp.Results {
		u := strings.TrimSpace(r.ArtworkURL100)
		title := strings.TrimSpace(nonEmpty(r.TrackName, r.CollectionName))
		if u == "" || title == "" {
			continue
		}
		out = append(out, PosterOption{
			Title:     title,
			Subtitle:  strings.TrimSpace(nonEmpty(r.ArtistName, r.PrimaryGenreName)),
			Year:      extractYear(r.ReleaseDate),
			MediaType: mt,
			Source:    "iTunes",
			ImageURL:  strings.Replace(u, "100x100bb", "600x600bb", 1),
			ThumbURL:  strings.Replace(u, "100x100bb", "300x300bb", 1),
		})
	}
	return out
}

func (f *HTTPPosterFetcher) searchOpenLibraryOptions(ctx context.Context, query string) []PosterOption {
	base := strings.TrimRight(nonEmpty(f.OpenLibraryBaseURL, "https://openlibrary.org"), "/")
	coverBase := strings.TrimRight(nonEmpty(f.OpenLibraryCoverBaseURL, "https://covers.openlibrary.org"), "/")
	target := fmt.Sprintf("%s/search.json?q=%s&limit=8", base, url.QueryEscape(query))
	var resp struct {
		Docs []struct {
			Title            string   `json:"title"`
			AuthorName       []string `json:"author_name"`
			FirstPublishYear int      `json:"first_publish_year"`
			CoverI           int      `json:"cover_i"`
		} `json:"docs"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil {
		return nil
	}
	out := make([]PosterOption, 0, len(resp.Docs))
	for _, doc := range resp.Docs {
		title := strings.TrimSpace(doc.Title)
		if doc.CoverI <= 0 || title == "" {
			continue
		}
		var authors []string
		for i := 0; i < len(doc.AuthorName) && i < 2; i++ {
			if a := strings.TrimSpace(doc.AuthorName[i]); a != "" {
				authors = append(authors, a)
			}
		}
		year := ""
		if doc.FirstPublishYear > 0 {
			year = strconv.Itoa(doc.FirstPublishYear)
		}
		out = append(out, PosterOption{
			Title:     title,
			Subtitle:  strings.Join(authors, ", "),
			Year:      year,
			MediaType: "Book",
			Source:    "OpenLibrary",
			ImageURL:  fmt.Sprintf("%s/b/id/%d-L.jpg", coverBase, doc.CoverI),
			ThumbURL:  fmt.Sprintf("%s/b/id/%d-M.jpg", coverBase, doc.CoverI),
		})
	}
	return out
}

func (f *HTTPPosterFetcher) searchSteamGameOptions(ctx context.Context, query string) []PosterOption {
	base := strings.TrimRight(nonEmpty(f.SteamBaseURL, defaultSteamBaseURL), "/")
	imgBase := strings.TrimRight(nonEmpty(f.SteamImageBaseURL, "https://shared.fastly.steamstatic.com/store_item_assets/steam/apps"), "/")
	target := fmt.Sprintf("%s/api/storesearch/?term=%s&l=english&cc=US", base, url.QueryEscape(query))

	type steamEntry struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		ID        int    `json:"id"`
		TinyImage string `json:"tiny_image"`
		score     int
	}
	var resp struct {
		Items []steamEntry `json:"items"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil || len(resp.Items) == 0 {
		return nil
	}

	var filtered []steamEntry
	for _, item := range resp.Items {
		if item.ID <= 0 || (item.Type != "" && item.Type != "app") {
			continue
		}
		if hasUnrequestedAddonWord(query, item.Name) {
			continue
		}
		item.score = scoreGameTitleMatch(query, item.Name)
		filtered = append(filtered, item)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return filtered[i].score > filtered[j].score
	})
	if len(filtered) > 5 {
		filtered = filtered[:5]
	}

	out := make([]PosterOption, len(filtered))
	var wg sync.WaitGroup
	for i, item := range filtered {
		wg.Add(1)
		go func(idx int, chosen steamEntry) {
			defer wg.Done()
			appPrefix := fmt.Sprintf("%s/%d", imgBase, chosen.ID)
			imgURL := ""
			for _, candidateURL := range []string{
				appPrefix + "/library_600x900_2x.jpg",
				appPrefix + "/library_600x900.jpg",
				appPrefix + "/header.jpg",
			} {
				if f.imageURLReachable(ctx, candidateURL) {
					imgURL = candidateURL
					break
				}
			}
			if imgURL == "" {
				imgURL = strings.TrimSpace(chosen.TinyImage)
			}
			if imgURL == "" {
				return
			}
			thumb := strings.TrimSpace(chosen.TinyImage)
			if thumb == "" {
				thumb = imgURL
			}
			out[idx] = PosterOption{
				Title:     strings.TrimSpace(chosen.Name),
				MediaType: "Game",
				Source:    "Steam",
				ImageURL:  imgURL,
				ThumbURL:  thumb,
			}
		}(i, item)
	}
	wg.Wait()

	compact := make([]PosterOption, 0, len(out))
	for _, opt := range out {
		if opt.ImageURL != "" {
			compact = append(compact, opt)
		}
	}
	return compact
}

func (f *HTTPPosterFetcher) searchWikipediaGameOptions(ctx context.Context, query string) []PosterOption {
	base := strings.TrimRight(nonEmpty(f.WikipediaBaseURL, "https://en.wikipedia.org"), "/")
	target := fmt.Sprintf(
		"%s/w/api.php?action=query&generator=search&gsrsearch=%s&gsrlimit=6&prop=pageimages&pilicense=any&piprop=original%%7Cthumbnail&pithumbsize=600&format=json",
		base,
		url.QueryEscape(query+" video game"),
	)
	type wikiPage struct {
		PageID    int    `json:"pageid"`
		Title     string `json:"title"`
		Index     int    `json:"index"`
		Thumbnail *struct {
			Source string `json:"source"`
		} `json:"thumbnail"`
		Original *struct {
			Source string `json:"source"`
		} `json:"original"`
	}
	var resp struct {
		Query *struct {
			Pages map[string]wikiPage `json:"pages"`
		} `json:"query"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil || resp.Query == nil || len(resp.Query.Pages) == 0 {
		return nil
	}
	pages := make([]wikiPage, 0, len(resp.Query.Pages))
	for _, p := range resp.Query.Pages {
		pages = append(pages, p)
	}
	sort.Slice(pages, func(i, j int) bool {
		if pages[i].Index != pages[j].Index {
			return pages[i].Index < pages[j].Index
		}
		return pages[i].PageID < pages[j].PageID
	})
	var out []PosterOption
	for _, p := range pages {
		lowerPageTitle := strings.ToLower(strings.TrimSpace(p.Title))
		if strings.HasPrefix(lowerPageTitle, "list of ") || strings.Contains(lowerPageTitle, "(disambiguation)") {
			continue
		}
		var origURL, thumbURL string
		if p.Original != nil && isRasterImageURL(p.Original.Source) {
			origURL = strings.TrimSpace(p.Original.Source)
		}
		if p.Thumbnail != nil && isRasterImageURL(p.Thumbnail.Source) {
			thumbURL = strings.TrimSpace(p.Thumbnail.Source)
		}
		imgURL := nonEmpty(origURL, thumbURL)
		if imgURL == "" {
			continue
		}
		cleanTitle := strings.TrimSpace(nonEmpty(stripParenText(p.Title), p.Title))
		out = append(out, PosterOption{
			Title:     cleanTitle,
			MediaType: "Game",
			Source:    "Wikipedia",
			ImageURL:  imgURL,
			ThumbURL:  nonEmpty(thumbURL, imgURL),
		})
	}
	return out
}

func (f *HTTPPosterFetcher) searchRAWGGameOptions(ctx context.Context, query string) []PosterOption {
	key := strings.TrimSpace(f.RAWGAPIKey)
	if key == "" {
		return nil
	}
	base := strings.TrimRight(nonEmpty(f.RAWGBaseURL, "https://api.rawg.io/api"), "/")
	target := fmt.Sprintf("%s/games?search=%s&page_size=6&key=%s", base, url.QueryEscape(query), url.QueryEscape(key))
	var resp struct {
		Results []struct {
			Name            string `json:"name"`
			Released        string `json:"released"`
			BackgroundImage string `json:"background_image"`
		} `json:"results"`
	}
	if err := f.getJSON(ctx, target, nil, &resp); err != nil {
		return nil
	}
	out := make([]PosterOption, 0, len(resp.Results))
	for _, r := range resp.Results {
		imgURL := strings.TrimSpace(r.BackgroundImage)
		title := strings.TrimSpace(r.Name)
		if imgURL == "" || title == "" {
			continue
		}
		out = append(out, PosterOption{
			Title:     title,
			Year:      extractYear(r.Released),
			MediaType: "Game",
			Source:    "RAWG",
			ImageURL:  imgURL,
			ThumbURL:  imgURL,
		})
	}
	return out
}

func levenshteinDist(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		copy(prev, curr)
	}
	return prev[len(rb)]
}

func fuzzyTitleScore(query, candidate string) int {
	nq := normalizeGameTitle(query)
	nc := normalizeGameTitle(candidate)
	if nq == "" || nc == "" {
		return 0
	}
	if nq == nc {
		return 1000
	}
	if strings.HasPrefix(nc, nq+" ") || strings.HasPrefix(nc, nq) {
		return 850
	}
	if strings.Contains(nc, nq) || strings.Contains(nq, nc) {
		return 700
	}
	qTokens := strings.Fields(nq)
	cTokens := strings.Fields(nc)
	if len(qTokens) == 0 || len(cTokens) == 0 {
		return 0
	}

	totalScore := 0
	matchedTokens := 0
	for _, qt := range qTokens {
		bestTok := 0
		for _, ct := range cTokens {
			switch {
			case qt == ct:
				bestTok = 100
			case strings.HasPrefix(ct, qt) || strings.HasPrefix(qt, ct):
				if bestTok < 85 {
					bestTok = 85
				}
			case strings.Contains(ct, qt) || strings.Contains(qt, ct):
				if bestTok < 70 {
					bestTok = 70
				}
			default:
				maxEdits := 0
				minLen := len(qt)
				if len(ct) < minLen {
					minLen = len(ct)
				}
				if minLen >= 7 {
					maxEdits = 2
				} else if minLen >= 4 {
					maxEdits = 1
				}
				if maxEdits > 0 && levenshteinDist(qt, ct) <= maxEdits {
					if bestTok < 60 {
						bestTok = 60
					}
				}
			}
			if bestTok == 100 {
				break
			}
		}
		if bestTok > 0 {
			matchedTokens++
			totalScore += bestTok
		}
	}
	if matchedTokens == 0 {
		return 0
	}
	if matchedTokens == len(qTokens) {
		return 300 + (totalScore*350)/(len(qTokens)*100)
	}
	if len(qTokens) >= 2 && matchedTokens*4 >= len(qTokens)*3 {
		return 150 + (totalScore*250)/(len(qTokens)*100)
	}
	return (totalScore * 120) / (len(qTokens) * 100)
}

func scorePosterOptionMatch(query, title, subtitle string) int {
	primary := fuzzyTitleScore(query, title)
	if subtitle == "" {
		return primary
	}
	sub := fuzzyTitleScore(query, subtitle) / 2
	if sub > primary {
		return sub
	}
	return primary
}
