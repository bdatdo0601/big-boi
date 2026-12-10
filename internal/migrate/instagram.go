package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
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

// InstagramImportOptions configures importing an Instagram export bundle into Big Boi.
type InstagramImportOptions struct {
	Repo             *store.Repository
	BundleDir        string
	MediaDir         string
	ObsidianPostsDir string
	EmbedStatus      string
	DefaultPublished *bool
	DryRun           bool
}

// InstagramImportSummary counts imported Instagram posts and media artifacts.
type InstagramImportSummary struct {
	PostsImported     int `json:"postsImported"`
	ArtifactsImported int `json:"artifactsImported"`
	DryRun            bool `json:"dryRun"`
}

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

	embedStatus := strings.TrimSpace(opts.EmbedStatus)
	if embedStatus == "" {
		embedStatus = "deactivated"
	}

	mediaDestDir := strings.TrimSpace(opts.MediaDir)
	if mediaDestDir == "" && !opts.DryRun {
		mediaDestDir = filepath.Join(bundleRoot, "imported-media")
	}
	if !opts.DryRun && mediaDestDir != "" {
		if err := os.MkdirAll(filepath.Join(mediaDestDir, "instagram"), 0o755); err != nil {
			return InstagramImportSummary{}, err
		}
	}

	var summary InstagramImportSummary
	summary.DryRun = opts.DryRun
	nowISO := time.Now().UTC().Format(time.RFC3339)

	for i, item := range manifest.Posts {
		postID := sanitizeInstagramID(item.ID, i)
		published := true
		if item.Published != nil {
			published = *item.Published
		}
		if opts.DefaultPublished != nil {
			published = *opts.DefaultPublished
		}
		visibility := "private"
		status := "draft"
		if published {
			visibility = "public"
			status = "published"
		}

		mediaKeys := make([]string, 0, len(item.MediaFiles))
		coverKey := ""

		for mIdx, media := range item.MediaFiles {
			relClean := filepath.Clean(strings.TrimPrefix(media.RelativePath, "/"))
			if relClean == "." || strings.HasPrefix(relClean, "..") || filepath.IsAbs(relClean) {
				return InstagramImportSummary{}, fmt.Errorf("invalid media relativePath %q", media.RelativePath)
			}
			srcPath := filepath.Join(bundleRoot, relClean)
			if _, statErr := os.Stat(srcPath); statErr != nil {
				return InstagramImportSummary{}, fmt.Errorf("missing media asset %s: %w", srcPath, statErr)
			}

			artID := fmt.Sprintf("art-%s-%d", postID, mIdx+1)
			assetKey := "asset://" + artID
			kind := media.Kind
			if kind != "video" {
				kind = "image"
			}
			destPath := filepath.Join(mediaDestDir, "instagram", filepath.Base(srcPath))
			if !opts.DryRun {
				if cErr := copyFileLocal(srcPath, destPath); cErr != nil {
					return InstagramImportSummary{}, cErr
				}
				artTitle := strings.TrimSpace(media.Title)
				if artTitle == "" {
					artTitle = strings.TrimSpace(item.Title)
				}
				if artTitle == "" {
					artTitle = artID
				}
				if _, sErr := opts.Repo.SaveArtifact(ctx, model.Artifact{
					ID:         artID,
					AssetKey:   assetKey,
					Kind:       kind,
					Title:      artTitle,
					FilePath:   destPath,
					Visibility: visibility,
					CreatedAt:  nonEmptyStr(item.Timestamp, nowISO),
				}); sErr != nil {
					return InstagramImportSummary{}, sErr
				}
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

		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = "Instagram Snapshot " + postID
		}
		slug := content.Slugify(postID + "-" + title)
		if len(slug) > 80 {
			slug = strings.Trim(slug[:80], "-")
		}
		if slug == "" {
			slug = postID
		}

		postEmbedStatus := strings.TrimSpace(item.EmbedStatus)
		if postEmbedStatus == "" {
			postEmbedStatus = embedStatus
		}
		pubAt := ""
		if published {
			pubAt = nonEmptyStr(item.Timestamp, nowISO)
		}
		tags := item.Tags
		if len(tags) == 0 {
			tags = []string{"instagram", "archive"}
		}

		body := strings.TrimSpace(item.Caption)
		if body == "" {
			body = title
		}

		post := model.Post{
			ID:                    "post-" + postID,
			Slug:                  slug,
			Title:                 title,
			Kind:                  "thought",
			Source:                "instagram",
			Status:                status,
			Published:             published,
			Summary:               truncateStr(body, 220),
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
		if !opts.DryRun {
			if strings.TrimSpace(opts.ObsidianPostsDir) != "" {
				filePath := filepath.Join(opts.ObsidianPostsDir, slug+".mdx")
				post.SourceFilePath = filePath
				if hash, wErr := content.WritePostAtomically(filePath, post, nil); wErr == nil {
					post.ContentHash = hash
				} else {
					return InstagramImportSummary{}, wErr
				}
			}
			if _, uErr := opts.Repo.UpsertPost(ctx, post); uErr != nil {
				return InstagramImportSummary{}, uErr
			}
		}
		summary.PostsImported++
	}

	return summary, nil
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

func copyFileLocal(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func nonEmptyStr(v, fallback string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return fallback
}

func truncateStr(v string, max int) string {
	trimmed := strings.TrimSpace(v)
	if len(trimmed) <= max {
		return trimmed
	}
	return strings.TrimSpace(trimmed[:max-3]) + "..."
}
