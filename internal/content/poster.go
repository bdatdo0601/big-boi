package content

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const maxPosterBytes = 10 << 20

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
	OpenLibraryBaseURL      string
	OpenLibraryCoverBaseURL string
	ITunesBaseURL           string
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

func (f *HTTPPosterFetcher) lookupPosterURL(ctx context.Context, title, mediaType string) string {
	lowerType := strings.ToLower(strings.TrimSpace(mediaType))
	if strings.TrimSpace(f.TMDBAPIKey) != "" &&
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
		if u := f.lookupJikan(ctx, title, "anime"); u != "" {
			return u
		}
	case "anime":
		if u := f.lookupJikan(ctx, title, "anime"); u != "" {
			return u
		}
		if u := f.lookupTVMaze(ctx, title); u != "" {
			return u
		}
	case "manga":
		if u := f.lookupJikan(ctx, title, "manga"); u != "" {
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
	key := strings.TrimSpace(f.TMDBAPIKey)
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

	target := fmt.Sprintf("%s/search/%s?query=%s&include_adult=false&language=en-US&page=1", base, kindPath, url.QueryEscape(title))
	headers := map[string]string{"Accept": "application/json"}
	if strings.Contains(key, ".") || len(key) > 40 {
		headers["Authorization"] = "Bearer " + key
	} else {
		target += "&api_key=" + url.QueryEscape(key)
	}

	var out struct {
		Results []struct {
			PosterPath string `json:"poster_path"`
		} `json:"results"`
	}
	if err := f.getJSON(ctx, target, headers, &out); err != nil {
		return ""
	}
	for _, item := range out.Results {
		if strings.TrimSpace(item.PosterPath) != "" {
			return imgBase + item.PosterPath
		}
	}
	return ""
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

func (f *HTTPPosterFetcher) getJSON(ctx context.Context, target string, headers map[string]string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "big-boi/2.0 (media-poster-lookup)")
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
	req.Header.Set("User-Agent", "big-boi/2.0 (media-poster-fetch)")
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
