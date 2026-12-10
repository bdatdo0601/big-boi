package render

import (
	"path/filepath"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
)

func buildArtifactURLMap(artifacts []model.Artifact) map[string]string {
	out := make(map[string]string, len(artifacts)*2)
	for _, art := range artifacts {
		artURL := strings.TrimSpace(art.URL)
		if artURL == "" && strings.TrimSpace(art.FilePath) != "" {
			artURL = "/assets/" + filepath.Base(art.FilePath)
		}
		if artURL == "" {
			continue
		}
		if key := strings.TrimSpace(art.AssetKey); key != "" {
			out[key] = artURL
			out[strings.TrimPrefix(key, "asset://")] = artURL
		}
		if id := strings.TrimSpace(art.ID); id != "" {
			out[id] = artURL
			out["asset://"+id] = artURL
		}
	}
	return out
}

func mergeAssetURLMaps(base, override map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

func resolvePostMedia(p model.Post, artifactURLByKey map[string]string) ([]string, string) {
	seen := make(map[string]bool)
	mediaURLs := make([]string, 0, len(p.MediaAssetKeys)+1)
	addKey := func(rawKey string) {
		trimmed := strings.TrimSpace(rawKey)
		if trimmed == "" {
			return
		}
		resolved := artifactURLByKey[trimmed]
		if resolved == "" {
			resolved = artifactURLByKey[strings.TrimPrefix(trimmed, "asset://")]
		}
		if resolved == "" && (strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "/")) {
			resolved = trimmed
		}
		if resolved == "" || seen[resolved] {
			return
		}
		seen[resolved] = true
		mediaURLs = append(mediaURLs, resolved)
	}

	addKey(p.CoverAssetKey)
	for _, key := range p.MediaAssetKeys {
		addKey(key)
	}

	thumbURL := templates.ExtractThumbnailURL(p.Body)
	if strings.HasPrefix(thumbURL, "asset://") {
		if resolved := artifactURLByKey[thumbURL]; resolved != "" {
			thumbURL = resolved
		} else if resolved := artifactURLByKey[strings.TrimPrefix(thumbURL, "asset://")]; resolved != "" {
			thumbURL = resolved
		}
	}
	if thumbURL == "" && p.CoverAssetKey != "" {
		if cover := artifactURLByKey[strings.TrimSpace(p.CoverAssetKey)]; cover != "" {
			thumbURL = cover
		} else if cover := artifactURLByKey[strings.TrimPrefix(strings.TrimSpace(p.CoverAssetKey), "asset://")]; cover != "" {
			thumbURL = cover
		}
	}
	if thumbURL == "" {
		for _, candidate := range mediaURLs {
			lower := strings.ToLower(candidate)
			if !strings.HasSuffix(lower, ".mp4") && !strings.HasSuffix(lower, ".webm") && !strings.HasSuffix(lower, ".mov") {
				thumbURL = candidate
				break
			}
		}
	}
	return mediaURLs, thumbURL
}
