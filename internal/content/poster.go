package content

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxPosterBytes      = 10 << 20
	posterUserAgent     = "big-boi/2.0 (media-poster-lookup; https://datbdo.com)"
	defaultSteamBaseURL = "https://store.steampowered.com"
)

var (
	trailingYearRe = regexp.MustCompile(`(?i)\s*(?:\(\s*((?:19|20)\d{2})\s*\)|((?:19|20)\d{2}))\s*$`)
	parenSuffixRe  = regexp.MustCompile(`\s*\([^)]*\)\s*`)
	partSuffixRe   = regexp.MustCompile(`(?i)\s+(?:part|pt\.?)\s+(?:\d+|i{1,3}|iv|vi{0,3}|one|two|three)\s*$`)
)

// PosterResult describes the outcome of a poster lookup and caching pass.
type PosterResult struct {
	PosterAssetKey string
	PosterURL      string
	PosterStatus   string
}

// PosterFetcher resolves a cover/poster image for a media title.
type PosterFetcher interface {
	FetchPoster(ctx context.Context, mediaID, title, mediaType string) (PosterResult, error)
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

	remoteURL := f.lookupPosterURL(ctx, cleanTitle, mediaType)
	if remoteURL == "" {
		return PosterResult{PosterStatus: "not_found"}, nil
	}

	if f.MediaStore == nil || f.Repo == nil {
		return PosterResult{PosterURL: remoteURL, PosterStatus: "found"}, nil
	}

	data, mimeType, ext, err := f.downloadImage(ctx, remoteURL)
	if err != nil || len(data) == 0 {
		return PosterResult{PosterURL: remoteURL, PosterStatus: "found"}, nil
	}

	return storePosterBytes(ctx, f.Repo, f.MediaStore, mediaID, cleanTitle, data, mimeType, ext, "found")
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

func (f *HTTPPosterFetcher) lookupPosterURL(ctx context.Context, title, mediaType string) string {
	lowerType := strings.ToLower(strings.TrimSpace(mediaType))
	if key, _ := normalizeTMDBKey(f.TMDBAPIKey); key != "" &&
		(lowerType == "" || lowerType == "media" || lowerType == "movie" || lowerType == "film" ||
			lowerType == "tv-series" || lowerType == "tv" || lowerType == "series" || lowerType == "anime" || lowerType == "documentary") {
		if u := f.lookupTMDB(ctx, title, lowerType); u != "" {
			return u
		}
	}

	switch lowerType {
	case "tv-series", "tv", "series", "show":
		if u := f.lookupTVMaze(ctx, title); u != "" {
			return u
		}
		if stripped := stripParenText(title); stripped != "" && stripped != title {
			if u := f.lookupTVMaze(ctx, stripped); u != "" {
				return u
			}
		}
		if u := f.lookupJikan(ctx, title, "anime"); u != "" {
			return u
		}
	case "anime":
		if u := f.lookupAniList(ctx, title, "ANIME"); u != "" {
			return u
		}
		if u := f.lookupJikan(ctx, title, "anime"); u != "" {
			return u
		}
		if u := f.lookupTVMaze(ctx, title); u != "" {
			return u
		}
	case "manga":
		if u := f.lookupAniList(ctx, title, "MANGA"); u != "" {
			return u
		}
		if u := f.lookupJikan(ctx, title, "manga"); u != "" {
			return u
		}
		if u := f.lookupOpenLibrary(ctx, title); u != "" {
			return u
		}
	case "book", "books", "novel":
		if u := f.lookupOpenLibrary(ctx, title); u != "" {
			return u
		}
	case "movie", "film", "documentary":
		if u := f.lookupITunes(ctx, title, "movie"); u != "" {
			return u
		}
	case "game", "games", "video-game", "video-games", "videogame", "videogames", "video game", "video games", "gaming":
		if u := f.lookupSteamGame(ctx, title); u != "" {
			return u
		}
		if u := f.lookupWikipediaGame(ctx, title); u != "" {
			return u
		}
		if u := f.lookupRAWGGame(ctx, title); u != "" {
			return u
		}
	default:
		if u := f.lookupTVMaze(ctx, title); u != "" {
			return u
		}
		if u := f.lookupITunes(ctx, title, "movie"); u != "" {
			return u
		}
		if u := f.lookupOpenLibrary(ctx, title); u != "" {
			return u
		}
	}
	return ""
}

func (f *HTTPPosterFetcher) lookupTMDB(ctx context.Context, title, lowerType string) string {
	key, isBearer := normalizeTMDBKey(f.TMDBAPIKey)
	if key == "" {
		return ""
	}
	base := strings.TrimRight(nonEmpty(f.TMDBBaseURL, "https://api.themoviedb.org/3"), "/")
	imgBase := strings.TrimRight(nonEmpty(f.TMDBImageBaseURL, "https://image.tmdb.org/t/p/w500"), "/")

	kindPath := "multi"
	switch lowerType {
	case "tv-series", "tv", "series", "show", "anime":
		kindPath = "tv"
	case "movie", "film", "documentary":
		kindPath = "movie"
	}

	candidates := buildTMDBSearchQueries(title)
	if u := f.searchTMDBPath(ctx, base, imgBase, kindPath, key, isBearer, candidates); u != "" {
		return u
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
		if u := f.searchTMDBPath(ctx, base, imgBase, "multi", key, isBearer, multiCandidates); u != "" {
			return u
		}
	}
	return ""
}

func (f *HTTPPosterFetcher) searchTMDBPath(
	ctx context.Context,
	base, imgBase, kindPath, key string,
	isBearer bool,
	candidates []tmdbSearchCandidate,
) string {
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
				PosterPath string `json:"poster_path"`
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
			if strings.TrimSpace(item.PosterPath) != "" {
				return imgBase + item.PosterPath
			}
		}
	}
	return ""
}

func (f *HTTPPosterFetcher) lookupAniList(ctx context.Context, title, mediaType string) string {
	target := strings.TrimRight(nonEmpty(f.AniListBaseURL, "https://graphql.anilist.co"), "/")
	payload := map[string]any{
		"query": "query ($search: String, $type: MediaType) { Media(search: $search, type: $type) { coverImage { extraLarge large } } }",
		"variables": map[string]string{
			"search": title,
			"type":   mediaType,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(bodyBytes))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", posterUserAgent)
	resp, err := f.client().Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	var out struct {
		Data struct {
			Media *struct {
				CoverImage struct {
					ExtraLarge string `json:"extraLarge"`
					Large      string `json:"large"`
				} `json:"coverImage"`
			} `json:"Media"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil || out.Data.Media == nil {
		return ""
	}
	if u := strings.TrimSpace(out.Data.Media.CoverImage.ExtraLarge); u != "" {
		return u
	}
	return strings.TrimSpace(out.Data.Media.CoverImage.Large)
}

func (f *HTTPPosterFetcher) lookupTVMaze(ctx context.Context, title string) string {
	base := strings.TrimRight(nonEmpty(f.TVMazeBaseURL, "https://api.tvmaze.com"), "/")
	target := fmt.Sprintf("%s/singlesearch/shows?q=%s", base, url.QueryEscape(title))
	var out struct {
		Image *struct {
			Original string `json:"original"`
			Medium   string `json:"medium"`
		} `json:"image"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || out.Image == nil {
		return ""
	}
	if strings.TrimSpace(out.Image.Original) != "" {
		return out.Image.Original
	}
	return strings.TrimSpace(out.Image.Medium)
}

func (f *HTTPPosterFetcher) lookupJikan(ctx context.Context, title, resource string) string {
	base := strings.TrimRight(nonEmpty(f.JikanBaseURL, "https://api.jikan.moe/v4"), "/")
	target := fmt.Sprintf("%s/%s?q=%s&limit=1", base, resource, url.QueryEscape(title))
	var out struct {
		Data []struct {
			Images struct {
				JPG struct {
					LargeImageURL string `json:"large_image_url"`
					ImageURL      string `json:"image_url"`
				} `json:"jpg"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Data) == 0 {
		return ""
	}
	if u := strings.TrimSpace(out.Data[0].Images.JPG.LargeImageURL); u != "" {
		return u
	}
	return strings.TrimSpace(out.Data[0].Images.JPG.ImageURL)
}

func (f *HTTPPosterFetcher) lookupOpenLibrary(ctx context.Context, title string) string {
	base := strings.TrimRight(nonEmpty(f.OpenLibraryBaseURL, "https://openlibrary.org"), "/")
	coverBase := strings.TrimRight(nonEmpty(f.OpenLibraryCoverBaseURL, "https://covers.openlibrary.org"), "/")
	target := fmt.Sprintf("%s/search.json?title=%s&limit=1", base, url.QueryEscape(title))
	var out struct {
		Docs []struct {
			CoverI int `json:"cover_i"`
		} `json:"docs"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Docs) == 0 || out.Docs[0].CoverI <= 0 {
		return ""
	}
	return fmt.Sprintf("%s/b/id/%d-L.jpg", coverBase, out.Docs[0].CoverI)
}

func (f *HTTPPosterFetcher) lookupITunes(ctx context.Context, title, mediaKind string) string {
	base := strings.TrimRight(nonEmpty(f.ITunesBaseURL, "https://itunes.apple.com"), "/")
	target := fmt.Sprintf("%s/search?term=%s&media=%s&limit=1", base, url.QueryEscape(title), url.QueryEscape(mediaKind))
	var out struct {
		Results []struct {
			ArtworkURL100 string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Results) == 0 {
		return ""
	}
	u := strings.TrimSpace(out.Results[0].ArtworkURL100)
	if u == "" {
		return ""
	}
	return strings.Replace(u, "100x100bb", "600x600bb", 1)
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

func (f *HTTPPosterFetcher) lookupRAWGGame(ctx context.Context, title string) string {
	key := strings.TrimSpace(f.RAWGAPIKey)
	if key == "" {
		return ""
	}
	base := strings.TrimRight(nonEmpty(f.RAWGBaseURL, "https://api.rawg.io/api"), "/")
	for _, q := range buildTitleCandidates(title) {
		target := fmt.Sprintf("%s/games?search=%s&page_size=3&key=%s", base, url.QueryEscape(q), url.QueryEscape(key))
		var out struct {
			Results []struct {
				Name            string `json:"name"`
				BackgroundImage string `json:"background_image"`
			} `json:"results"`
		}
		if err := f.getJSON(ctx, target, nil, &out); err != nil || len(out.Results) == 0 {
			continue
		}
		bestScore := 0
		bestURL := ""
		for _, r := range out.Results {
			imgURL := strings.TrimSpace(r.BackgroundImage)
			if imgURL == "" {
				continue
			}
			sc := scoreGameTitleMatch(q, r.Name)
			if sc > 0 && sc > bestScore {
				bestScore = sc
				bestURL = imgURL
			}
		}
		if bestURL != "" {
			return bestURL
		}
	}
	return ""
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
