package migrate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

// InstagramExportManifest matches scripts/export-instagram.mjs manifest.json output.
type InstagramExportManifest struct {
	GeneratedAt string                `json:"generatedAt"`
	Handle      string                `json:"handle"`
	Posts       []InstagramExportPost `json:"posts"`
}

// InstagramExportPost describes one exported Instagram post and its local media files.
type InstagramExportPost struct {
	ID          string                 `json:"id"`
	Handle      string                 `json:"handle,omitempty"`
	Title       string                 `json:"title"`
	Caption     string                 `json:"caption"`
	Timestamp   string                 `json:"timestamp"`
	Published   *bool                  `json:"published,omitempty"`
	EmbedStatus string                 `json:"embedStatus,omitempty"`
	ExternalURL string                 `json:"externalUrl,omitempty"`
	Tags        []string               `json:"tags,omitempty"`
	MediaFiles  []InstagramExportMedia `json:"mediaFiles"`
}

// InstagramExportMedia describes one copied local image or video asset.
type InstagramExportMedia struct {
	RelativePath string `json:"relativePath"`
	Kind         string `json:"kind"`
	Title        string `json:"title,omitempty"`
}

// InstagramImportOptions configures importing an Instagram export bundle or zip archive into Big Boi.
type InstagramImportOptions struct {
	Repo                *store.Repository
	BundleDir           string
	ZipPath             string
	MediaDir            string
	MediaStore          media.ObjectStore
	ObsidianPostsDir    string
	EmbedStatus         string
	DefaultPublished    *bool
	IncludeReels        bool
	ExtractVideoPosters bool
	DryRun              bool
}

// InstagramImportSummary counts imported Instagram posts, reels, media artifacts, and generated video posters.
type InstagramImportSummary struct {
	PostsImported     int  `json:"postsImported"`
	FeedPostsImported int  `json:"feedPostsImported,omitempty"`
	ReelsImported     int  `json:"reelsImported,omitempty"`
	ArtifactsImported int  `json:"artifactsImported"`
	PostersGenerated  int  `json:"postersGenerated,omitempty"`
	DryRun            bool `json:"dryRun"`
}

type igRawPostEntry struct {
	Title             string           `json:"title"`
	CreationTimestamp int64            `json:"creation_timestamp"`
	Media             []igRawMediaItem `json:"media"`
	IsReel            bool             `json:"-"`
}

type igRawMediaItem struct {
	URI               string `json:"uri"`
	CreationTimestamp int64  `json:"creation_timestamp"`
	Title             string `json:"title"`
}

type igReelsEnvelope struct {
	Media []igRawPostEntry `json:"ig_reels_media"`
}

var (
	igPostsPartRe = regexp.MustCompile(`^your_instagram_activity/media/posts_(\d+)\.json$`)
	igHashtagRe   = regexp.MustCompile(`(?i)#([a-z0-9][a-z0-9_-]{0,30})`)
)

// ImportInstagramBundle imports a local Instagram export manifest and media assets into Big Boi storage.
func ImportInstagramBundle(ctx context.Context, opts InstagramImportOptions) (InstagramImportSummary, error) {
	if opts.Repo == nil && !opts.DryRun {
		return InstagramImportSummary{}, errors.New("repository is required unless --dry-run is set")
	}
	bundleRoot, err := filepath.Abs(strings.TrimSpace(opts.BundleDir))
	if err != nil || strings.TrimSpace(opts.BundleDir) == "" {
		return InstagramImportSummary{}, errors.New("--bundle directory is required")
	}
	manifestPath := filepath.Join(bundleRoot, "manifest.json")
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		return InstagramImportSummary{}, fmt.Errorf("read %s: %w", manifestPath, err)
	}
	var manifest InstagramExportManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return InstagramImportSummary{}, fmt.Errorf("decode %s: %w", manifestPath, err)
	}

	embedStatus := nonEmptyStr(opts.EmbedStatus, "deactivated")
	mediaDestDir, err := prepareLocalMediaDir(opts, filepath.Join(bundleRoot, "imported-media"))
	if err != nil {
		return InstagramImportSummary{}, err
	}

	var summary InstagramImportSummary
	summary.DryRun = opts.DryRun
	nowISO := time.Now().UTC().Format(time.RFC3339)

	for i, item := range manifest.Posts {
		postID := sanitizeInstagramID(item.ID, i)
		published := resolvePublishedFlag(item.Published, opts.DefaultPublished)
		visibility, status := visibilityAndStatus(published)

		mediaKeys := make([]string, 0, len(item.MediaFiles))
		coverKey := ""

		for mIdx, mediaItem := range item.MediaFiles {
			relClean := filepath.Clean(strings.TrimPrefix(mediaItem.RelativePath, "/"))
			if relClean == "." || strings.HasPrefix(relClean, "..") || filepath.IsAbs(relClean) {
				return InstagramImportSummary{}, fmt.Errorf("invalid media relativePath %q", mediaItem.RelativePath)
			}
			srcPath := filepath.Join(bundleRoot, relClean)
			data, rErr := os.ReadFile(srcPath)
			if rErr != nil {
				return InstagramImportSummary{}, fmt.Errorf("missing media asset %s: %w", srcPath, rErr)
			}

			artID := fmt.Sprintf("art-%s-%d", postID, mIdx+1)
			kind := mediaItem.Kind
			if kind != "video" {
				kind = "image"
			}
			ext := strings.ToLower(filepath.Ext(srcPath))
			mimeType := detectMediaMimeType(ext, data)
			artTitle := nonEmptyStr(mediaItem.Title, nonEmptyStr(item.Title, artID))
			sha := store.SHA256Hex(string(data))

			assetKey, sErr := storeMediaArtifact(ctx, opts, mediaDestDir, storeMediaInput{
				ArtifactID:    artID,
				Kind:          kind,
				Title:         artTitle,
				Ext:           ext,
				MimeType:      mimeType,
				SHA256:        sha,
				Data:          data,
				LocalFilename: filepath.Base(srcPath),
				Visibility:    visibility,
				CreatedAt:     nonEmptyStr(item.Timestamp, nowISO),
			})
			if sErr != nil {
				return InstagramImportSummary{}, sErr
			}
			if coverKey == "" && kind == "image" {
				coverKey = assetKey
			}
			mediaKeys = append(mediaKeys, assetKey)
			summary.ArtifactsImported++
		}
		if coverKey == "" && len(mediaKeys) > 0 {
			coverKey = mediaKeys[0]
		}

		title := nonEmptyStr(item.Title, "Instagram Snapshot "+postID)
		slug := content.Slugify(postID + "-" + title)
		if len(slug) > 80 {
			slug = strings.Trim(slug[:80], "-")
		}
		if slug == "" {
			slug = postID
		}

		postEmbedStatus := nonEmptyStr(item.EmbedStatus, embedStatus)
		pubAt := ""
		if published {
			pubAt = nonEmptyStr(item.Timestamp, nowISO)
		}
		tags := item.Tags
		if len(tags) == 0 {
			tags = []string{"instagram", "archive"}
		}

		body := nonEmptyStr(item.Caption, title)

		post := model.Post{
			ID:                    "post-" + postID,
			Slug:                  slug,
			Title:                 title,
			Kind:                  "thought",
			Source:                "instagram",
			Status:                status,
			Published:             published,
			Summary:               truncateRunes(body, 220),
			Tags:                  tags,
			CoverAssetKey:         coverKey,
			MediaAssetKeys:        mediaKeys,
			EmbedStatus:           postEmbedStatus,
			ExternalURL:           strings.TrimSpace(item.ExternalURL),
			Body:                  body,
			PublishedAt:           pubAt,
			UpdatedAt:             nowISO,
			GiscusEnabled:         true,
			HasUnpublishedChanges: true,
		}
		if err := persistImportedPost(ctx, opts, &post); err != nil {
			return InstagramImportSummary{}, err
		}
		summary.PostsImported++
	}

	return summary, nil
}

// ImportInstagramZip imports feed posts and optional reels directly from a Meta Instagram .zip export.
func ImportInstagramZip(ctx context.Context, opts InstagramImportOptions) (InstagramImportSummary, error) {
	if opts.Repo == nil && !opts.DryRun {
		return InstagramImportSummary{}, errors.New("repository is required unless --dry-run is set")
	}
	zipPath := strings.TrimSpace(opts.ZipPath)
	if zipPath == "" {
		return InstagramImportSummary{}, errors.New("--zip path is required")
	}
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return InstagramImportSummary{}, fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer func() { _ = reader.Close() }()

	zipIndex := make(map[string]*zip.File, len(reader.File))
	for _, f := range reader.File {
		norm := strings.TrimPrefix(filepath.ToSlash(f.Name), "/")
		zipIndex[norm] = f
	}

	entries, err := loadInstagramZipEntries(zipIndex, opts.IncludeReels)
	if err != nil {
		return InstagramImportSummary{}, err
	}

	embedStatus := nonEmptyStr(opts.EmbedStatus, "deactivated")
	published := resolvePublishedFlag(nil, opts.DefaultPublished)
	visibility, status := visibilityAndStatus(published)

	mediaDestDir := ""
	if opts.MediaStore == nil {
		mediaDestDir, err = prepareLocalMediaDir(opts, "")
		if err != nil {
			return InstagramImportSummary{}, err
		}
	}

	var summary InstagramImportSummary
	summary.DryRun = opts.DryRun
	nowTime := time.Now().UTC()
	nowISO := nowTime.Format(time.RFC3339)

	for _, entry := range entries {
		caption := strings.TrimSpace(decodeMetaText(entry.Title))
		if caption == "" && len(entry.Media) > 0 {
			caption = strings.TrimSpace(decodeMetaText(entry.Media[0].Title))
		}
		if len(entry.Media) == 0 && caption == "" {
			continue
		}

		tsUnix := entry.CreationTimestamp
		if tsUnix <= 0 && len(entry.Media) > 0 {
			tsUnix = entry.Media[0].CreationTimestamp
		}
		tsTime := nowTime
		if tsUnix > 0 {
			tsTime = time.Unix(tsUnix, 0).UTC()
		}
		isoDate := tsTime.Format(time.RFC3339)

		firstURI := ""
		if len(entry.Media) > 0 {
			firstURI = strings.TrimPrefix(filepath.ToSlash(entry.Media[0].URI), "/")
		}
		shortHash := store.SHA256Hex(fmt.Sprintf("%d|%s|%t", tsUnix, firstURI, entry.IsReel))[:8]
		postID := fmt.Sprintf("ig-%d-%s", tsUnix, shortHash)
		if entry.IsReel {
			postID = fmt.Sprintf("ig-reel-%d-%s", tsUnix, shortHash)
		}

		title := deriveInstagramTitle(caption, tsTime, entry.IsReel)
		tags := extractInstagramTags(caption, entry.IsReel)
		slug := buildInstagramSlug(title, shortHash, postID)

		mediaKeys := make([]string, 0, len(entry.Media))
		mediaKinds := make([]string, 0, len(entry.Media))
		mediaSHAs := make([]string, 0, len(entry.Media))
		var firstVideoData []byte

		for _, m := range entry.Media {
			normURI := strings.TrimPrefix(filepath.ToSlash(m.URI), "/")
			if normURI == "" {
				continue
			}
			zf, ok := zipIndex[normURI]
			if !ok {
				return InstagramImportSummary{}, fmt.Errorf("missing media %q in zip archive", normURI)
			}
			data, rErr := readZipFileBytes(zf)
			if rErr != nil {
				return InstagramImportSummary{}, fmt.Errorf("read %q from zip: %w", normURI, rErr)
			}
			sha := store.SHA256Hex(string(data))
			ext := strings.ToLower(filepath.Ext(normURI))
			kind := mediaKindForExt(ext)
			mimeType := detectMediaMimeType(ext, data)

			artID := "art-ig-" + sha[:12]
			artTitle := nonEmptyStr(strings.TrimSpace(decodeMetaText(m.Title)), title)
			assetKey, sErr := storeMediaArtifact(ctx, opts, mediaDestDir, storeMediaInput{
				ArtifactID:    artID,
				Kind:          kind,
				Title:         artTitle,
				Ext:           ext,
				MimeType:      mimeType,
				SHA256:        sha,
				Data:          data,
				LocalFilename: sha[:12] + ext,
				Visibility:    visibility,
				CreatedAt:     isoDate,
			})
			if sErr != nil {
				return InstagramImportSummary{}, sErr
			}
			if kind == "video" && len(mediaKeys) == 0 {
				firstVideoData = data
			}
			mediaKeys = append(mediaKeys, assetKey)
			mediaKinds = append(mediaKinds, kind)
			mediaSHAs = append(mediaSHAs, sha)
			summary.ArtifactsImported++
		}

		coverKey := ""
		if len(mediaKeys) > 0 {
			if mediaKinds[0] == "image" {
				coverKey = mediaKeys[0]
			} else if mediaKinds[0] == "video" {
				if opts.ExtractVideoPosters && !opts.DryRun && len(firstVideoData) > 0 {
					if posterBytes, pErr := extractVideoPosterJPEG(ctx, firstVideoData); pErr == nil && len(posterBytes) > 0 {
						posterArtID := "art-ig-poster-" + mediaSHAs[0][:12]
						posterSHA := store.SHA256Hex(string(posterBytes))
						posterKey, sErr := storeMediaArtifact(ctx, opts, mediaDestDir, storeMediaInput{
							ArtifactID:    posterArtID,
							Kind:          "image",
							Title:         title + " (Poster)",
							Ext:           ".jpg",
							MimeType:      "image/jpeg",
							SHA256:        posterSHA,
							Data:          posterBytes,
							LocalFilename: "poster-" + mediaSHAs[0][:12] + ".jpg",
							Visibility:    visibility,
							CreatedAt:     isoDate,
						})
						if sErr != nil {
							return InstagramImportSummary{}, sErr
						}
						coverKey = posterKey
						summary.PostersGenerated++
					}
				}
				if coverKey == "" {
					for idx, k := range mediaKinds {
						if k == "image" {
							coverKey = mediaKeys[idx]
							break
						}
					}
				}
				if coverKey == "" {
					coverKey = mediaKeys[0]
				}
			}
		}

		summaryText := ""
		if caption != "" && caption != title {
			summaryText = truncateRunes(caption, 220)
		}
		pubAt := ""
		if published {
			pubAt = isoDate
		}

		post := model.Post{
			ID:                    "post-" + postID,
			Slug:                  slug,
			Title:                 title,
			Kind:                  "thought",
			Source:                "instagram",
			Status:                status,
			Published:             published,
			Summary:               summaryText,
			Tags:                  tags,
			CoverAssetKey:         coverKey,
			MediaAssetKeys:        mediaKeys,
			EmbedStatus:           embedStatus,
			Body:                  caption,
			PublishedAt:           pubAt,
			UpdatedAt:             nowISO,
			GiscusEnabled:         false,
			HasUnpublishedChanges: true,
		}
		if err := persistImportedPost(ctx, opts, &post); err != nil {
			return InstagramImportSummary{}, err
		}
		summary.PostsImported++
		if entry.IsReel {
			summary.ReelsImported++
		} else {
			summary.FeedPostsImported++
		}
	}

	return summary, nil
}

type storeMediaInput struct {
	ArtifactID    string
	Kind          string
	Title         string
	Ext           string
	MimeType      string
	SHA256        string
	Data          []byte
	LocalFilename string
	Visibility    string
	CreatedAt     string
}

func storeMediaArtifact(
	ctx context.Context,
	opts InstagramImportOptions,
	mediaDestDir string,
	in storeMediaInput,
) (string, error) {
	assetKey := "asset://" + in.ArtifactID
	if opts.DryRun {
		return assetKey, nil
	}

	var width, height int
	if in.Kind == "image" {
		if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(in.Data)); decErr == nil {
			if cfg.Width > 0 && cfg.Height > 0 {
				width = cfg.Width
				height = cfg.Height
			}
		}
	}

	var publicURL, localPath, storageKey string
	if opts.MediaStore != nil {
		stored, err := opts.MediaStore.Put(ctx, media.PutInput{
			Category:    media.CategoryUploads,
			Visibility:  in.Visibility,
			SHA256:      in.SHA256,
			Ext:         in.Ext,
			ContentType: in.MimeType,
			Data:        in.Data,
		})
		if err != nil {
			return "", fmt.Errorf("store media %s: %w", in.ArtifactID, err)
		}
		publicURL = stored.PublicURL
		localPath = stored.LocalPath
		storageKey = stored.StorageKey
	} else {
		destPath := filepath.Join(mediaDestDir, "instagram", in.LocalFilename)
		if err := os.WriteFile(destPath, in.Data, 0o644); err != nil {
			return "", fmt.Errorf("write local media %s: %w", destPath, err)
		}
		localPath = destPath
	}

	if _, err := opts.Repo.SaveArtifact(ctx, model.Artifact{
		ID:         in.ArtifactID,
		AssetKey:   assetKey,
		Kind:       in.Kind,
		Title:      in.Title,
		URL:        publicURL,
		MimeType:   in.MimeType,
		FilePath:   localPath,
		StorageKey: storageKey,
		SHA256:     "sha256:" + in.SHA256,
		Width:      width,
		Height:     height,
		Visibility: in.Visibility,
		CreatedAt:  in.CreatedAt,
	}); err != nil {
		return "", fmt.Errorf("save artifact %s: %w", in.ArtifactID, err)
	}
	return assetKey, nil
}

func persistImportedPost(ctx context.Context, opts InstagramImportOptions, post *model.Post) error {
	if opts.DryRun {
		return nil
	}
	if strings.TrimSpace(opts.ObsidianPostsDir) != "" {
		filePath := filepath.Join(opts.ObsidianPostsDir, post.Slug+".mdx")
		post.SourceFilePath = filePath
		hash, err := content.WritePostAtomically(filePath, *post, nil)
		if err != nil {
			return err
		}
		post.ContentHash = hash
	}
	if _, err := opts.Repo.UpsertPost(ctx, *post); err != nil {
		return err
	}
	return nil
}

func loadInstagramZipEntries(zipIndex map[string]*zip.File, includeReels bool) ([]igRawPostEntry, error) {
	type partFile struct {
		num  int
		name string
	}
	var postParts []partFile
	for name := range zipIndex {
		if m := igPostsPartRe.FindStringSubmatch(name); len(m) == 2 {
			num, _ := strconv.Atoi(m[1])
			postParts = append(postParts, partFile{num: num, name: name})
		}
	}
	sort.Slice(postParts, func(i, j int) bool {
		if postParts[i].num != postParts[j].num {
			return postParts[i].num < postParts[j].num
		}
		return postParts[i].name < postParts[j].name
	})

	var postFiles []string
	for _, p := range postParts {
		postFiles = append(postFiles, p.name)
	}
	if len(postFiles) == 0 {
		if _, ok := zipIndex["your_instagram_activity/media/posts.json"]; ok {
			postFiles = append(postFiles, "your_instagram_activity/media/posts.json")
		}
	}
	if len(postFiles) == 0 {
		return nil, errors.New("no posts JSON found under your_instagram_activity/media/ in zip")
	}

	var entries []igRawPostEntry
	for _, name := range postFiles {
		raw, err := readZipFileBytes(zipIndex[name])
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		var batch []igRawPostEntry
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, fmt.Errorf("decode %s: %w", name, err)
		}
		entries = append(entries, batch...)
	}

	if includeReels {
		if zf, ok := zipIndex["your_instagram_activity/media/reels.json"]; ok {
			raw, err := readZipFileBytes(zf)
			if err != nil {
				return nil, fmt.Errorf("read reels.json: %w", err)
			}
			var env igReelsEnvelope
			if err := json.Unmarshal(raw, &env); err != nil {
				return nil, fmt.Errorf("decode reels.json: %w", err)
			}
			for _, r := range env.Media {
				r.IsReel = true
				entries = append(entries, r)
			}
		}
	}

	return entries, nil
}

func readZipFileBytes(zf *zip.File) ([]byte, error) {
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

func prepareLocalMediaDir(opts InstagramImportOptions, fallback string) (string, error) {
	mediaDestDir := strings.TrimSpace(opts.MediaDir)
	if mediaDestDir == "" && !opts.DryRun {
		mediaDestDir = fallback
	}
	if !opts.DryRun && opts.MediaStore == nil && mediaDestDir != "" {
		if err := os.MkdirAll(filepath.Join(mediaDestDir, "instagram"), 0o755); err != nil {
			return "", err
		}
	}
	return mediaDestDir, nil
}

func resolvePublishedFlag(itemPublished, override *bool) bool {
	published := true
	if itemPublished != nil {
		published = *itemPublished
	}
	if override != nil {
		published = *override
	}
	return published
}

func visibilityAndStatus(published bool) (string, string) {
	if published {
		return "public", "published"
	}
	return "private", "draft"
}

func mediaKindForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp4", ".mov", ".webm":
		return "video"
	default:
		return "image"
	}
}

func detectMediaMimeType(ext string, data []byte) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	default:
		return http.DetectContentType(data)
	}
}

func decodeMetaText(raw string) string {
	if raw == "" {
		return ""
	}
	hasHigh := false
	bytesBuf := make([]byte, 0, len(raw))
	for _, r := range raw {
		if r > 0xFF {
			return raw
		}
		if r >= 0x80 {
			hasHigh = true
		}
		bytesBuf = append(bytesBuf, byte(r))
	}
	if !hasHigh || !utf8.Valid(bytesBuf) {
		return raw
	}
	return string(bytesBuf)
}

func extractInstagramTags(caption string, isReel bool) []string {
	tags := []string{"instagram"}
	seen := map[string]bool{"instagram": true}
	if isReel {
		tags = append(tags, "reel")
		seen["reel"] = true
	}
	for _, match := range igHashtagRe.FindAllStringSubmatch(caption, -1) {
		if len(match) < 2 {
			continue
		}
		tag := strings.ToLower(strings.TrimSpace(match[1]))
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		tags = append(tags, tag)
		if len(tags) >= 12 {
			break
		}
	}
	return tags
}

func deriveInstagramTitle(caption string, ts time.Time, isReel bool) string {
	for _, rawLine := range strings.Split(strings.ReplaceAll(caption, "\r\n", "\n"), "\n") {
		collapsed := strings.Join(strings.Fields(rawLine), " ")
		if collapsed != "" {
			return truncateWordsRunes(collapsed, 80)
		}
	}
	if isReel {
		return "Instagram Reel — " + ts.Format("Jan 2, 2006")
	}
	return "Instagram Moment — " + ts.Format("Jan 2, 2006")
}

func buildInstagramSlug(title, shortHash, fallbackID string) string {
	base := content.Slugify(title)
	if base == "" {
		base = fallbackID
	}
	suffix := "-" + shortHash
	maxBaseLen := 80 - len(suffix)
	if maxBaseLen < 8 {
		maxBaseLen = 8
	}
	if len(base) > maxBaseLen {
		base = strings.Trim(base[:maxBaseLen], "-")
	}
	slug := strings.Trim(base+suffix, "-")
	if slug == "" {
		return fallbackID
	}
	return slug
}

func extractVideoPosterJPEG(ctx context.Context, videoBytes []byte) ([]byte, error) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "bigboi-ig-poster-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	videoPath := filepath.Join(tmpDir, "input.mp4")
	posterPath := filepath.Join(tmpDir, "poster.jpg")
	if err := os.WriteFile(videoPath, videoBytes, 0o600); err != nil {
		return nil, err
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		cmdCtx,
		ffmpegPath,
		"-y",
		"-loglevel", "error",
		"-i", videoPath,
		"-frames:v", "1",
		"-vf", "scale='min(1080,iw)':-2",
		"-q:v", "4",
		posterPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg poster: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(posterPath)
}

func sanitizeInstagramID(raw string, idx int) string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if cleaned == "" {
		return fmt.Sprintf("ig-%d", idx+1)
	}
	var b strings.Builder
	for _, r := range cleaned {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		sum := sha256.Sum256([]byte(raw))
		return "ig-" + hex.EncodeToString(sum[:4])
	}
	if !strings.HasPrefix(out, "ig-") {
		out = "ig-" + out
	}
	return out
}

func nonEmptyStr(v, fallback string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return fallback
}

func truncateRunes(v string, maxRunes int) string {
	trimmed := strings.TrimSpace(v)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return strings.TrimSpace(string(runes[:maxRunes-3])) + "..."
}

func truncateWordsRunes(v string, maxRunes int) string {
	trimmed := strings.TrimSpace(v)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	limit := maxRunes - 3
	cut := limit
	for cut > 0 && !unicode.IsSpace(runes[cut]) {
		cut--
	}
	if cut < limit/2 {
		cut = limit
	}
	return strings.TrimSpace(string(runes[:cut])) + "..."
}
