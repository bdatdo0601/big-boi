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

	if len(p.MediaAssetKeys) > 0 {
		for _, key := range p.MediaAssetKeys {
			addKey(key)
		}
	} else {
		addKey(p.CoverAssetKey)
	}
	if len(mediaURLs) == 0 {
		switch strings.ToLower(strings.TrimSpace(p.Source)) {
		case "bluesky", "x", "twitter":
			for _, imgURL := range templates.ExtractImageURLs(p.Body) {
				addKey(imgURL)
			}
		}
	}

	resolveKey := func(raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		if resolved := artifactURLByKey[trimmed]; resolved != "" {
			return resolved
		}
		if resolved := artifactURLByKey[strings.TrimPrefix(trimmed, "asset://")]; resolved != "" {
			return resolved
		}
		return ""
	}

	isVideoURL := func(raw string) bool {
		lower := strings.ToLower(strings.TrimSpace(raw))
		if idx := strings.IndexByte(lower, '?'); idx >= 0 {
			lower = lower[:idx]
		}
		return strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".webm") || strings.HasSuffix(lower, ".mov")
	}

	thumbURL := resolveKey(p.CoverAssetKey)
	if isVideoURL(thumbURL) {
		thumbURL = ""
	}
	if thumbURL == "" {
		extracted := templates.ExtractThumbnailURL(p.Body)
		if strings.HasPrefix(extracted, "asset://") {
			extracted = resolveKey(extracted)
		}
		if !isVideoURL(extracted) {
			thumbURL = extracted
		}
	}
	if thumbURL == "" {
		for _, candidate := range mediaURLs {
			if !isVideoURL(candidate) {
				thumbURL = candidate
				break
			}
		}
	}
	return mediaURLs, thumbURL
}
