package server

import (
	"bytes"
	"context"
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
	"path/filepath"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func registerArtifactRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/artifacts", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		arts, err := d.cfg.Repo.ListArtifacts(r.Context(), "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"artifacts": arts})
	}))

	mux.HandleFunc("POST /api/artifacts", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		const maxUploadBodyBytes = 26 << 20
		const maxArtifactFileBytes = 25 << 20
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)
		if err := r.ParseMultipartForm(maxUploadBodyBytes); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "upload exceeds 25 MiB limit"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart form"})
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is required"})
			return
		}
		defer func() { _ = file.Close() }()
		data, err := io.ReadAll(io.LimitReader(file, maxArtifactFileBytes+1))
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "upload exceeds 25 MiB limit"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if len(data) > maxArtifactFileBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file exceeds 25 MiB limit"})
			return
		}
		if len(data) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is empty"})
			return
		}
		if isBlockedUploadExtension(hdr.Filename) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "HTML and JavaScript uploads are not allowed"})
			return
		}

		title := strings.TrimSpace(r.FormValue("title"))
		if title == "" {
			title = deriveTitleFromFilename(hdr.Filename)
		}
		caption := strings.TrimSpace(r.FormValue("caption"))
		alt := strings.TrimSpace(r.FormValue("alt"))
		galleryRaw := strings.TrimSpace(r.FormValue("gallery"))
		inGallery := strings.EqualFold(galleryRaw, "true") || galleryRaw == "1"

		kind := r.FormValue("kind")
		switch kind {
		case "diagram", "video", "pdf", "link":
		default:
			kind = "image"
		}
		vis := "private"
		if r.FormValue("visibility") == "public" {
			vis = "public"
		}

		mimeType, sniffErr := sniffArtifactMimeType(data, hdr.Filename)
		if sniffErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": sniffErr.Error()})
			return
		}
		ext := safeFileExt(hdr.Filename, mimeType)
		if (kind == "image" || kind == "diagram") && isHEICBytesOrSafeFallback(data, hdr.Filename, mimeType) {
			norm, convErr := media.NormalizeImageForWeb(r.Context(), d.heicConverter, data, hdr.Filename, mimeType)
			if convErr != nil {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "Failed to convert HEIC image: " + convErr.Error()})
				return
			}
			data = norm.Data
			mimeType = norm.MimeType
			ext = norm.Ext
		}

		var width, height int
		if cfgImg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil {
			if cfgImg.Width > 0 && cfgImg.Height > 0 {
				width = cfgImg.Width
				height = cfgImg.Height
			}
		}

		id := "art-" + randHex(6)
		sha := store.SHA256Hex(string(data))
		cat := media.CategoryUploads
		if inGallery {
			cat = media.CategoryGallery
		}
		stored, err := d.mediaStore.Put(r.Context(), media.PutInput{
			Category:    cat,
			Visibility:  vis,
			SHA256:      sha,
			Ext:         ext,
			ContentType: mimeType,
			Data:        data,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		saved, err := d.cfg.Repo.SaveArtifact(r.Context(), model.Artifact{
			ID:         id,
			AssetKey:   "asset://" + id,
			Kind:       kind,
			Title:      title,
			Caption:    caption,
			Alt:        alt,
			URL:        stored.PublicURL,
			MimeType:   mimeType,
			FilePath:   stored.LocalPath,
			StorageKey: stored.StorageKey,
			SHA256:     "sha256:" + sha,
			Width:      width,
			Height:     height,
			Visibility: vis,
			Gallery:    inGallery,
			CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		})
		if err != nil {
			if otherKey, _ := hasOtherArtifactUsingBlob(r.Context(), d.cfg.Repo, id, stored.StorageKey, stored.LocalPath); !otherKey {
				_ = d.mediaStore.Delete(r.Context(), stored.StorageKey, stored.LocalPath)
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("artifact.updated", string(b))
		if saved.Visibility == "public" {
			d.schedulePublish("artifact.created")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"artifact": saved})
	}))

	mux.HandleFunc("GET /api/artifacts/{id}/file", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		art, err := d.cfg.Repo.GetArtifactByKey(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if art == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact not found"})
			return
		}
		if art.StorageKey != "" || art.FilePath != "" {
			if data, detectedCT, gErr := d.mediaStore.Get(r.Context(), art.StorageKey, art.FilePath); gErr == nil {
				ct := nonEmpty(art.MimeType, detectedCT)
				etag := art.SHA256
				if media.IsHEIC(data, nonEmpty(art.StorageKey, art.FilePath), ct) {
					var jpegBytes []byte
					var cachePath string
					if d.cfg.MediaDir != "" {
						cachePath = filepath.Join(d.cfg.MediaDir, ".heic-cache", store.SHA256Hex(string(data))+".jpg")
						if cached, cErr := os.ReadFile(cachePath); cErr == nil && len(cached) > 0 {
							jpegBytes = cached
						}
					}
					if len(jpegBytes) == 0 {
						if convBytes, convErr := d.heicConverter.ConvertToJPEG(r.Context(), data); convErr == nil && len(convBytes) > 0 {
							jpegBytes = convBytes
							if cachePath != "" && os.MkdirAll(filepath.Dir(cachePath), 0o755) == nil {
								_ = os.WriteFile(cachePath, jpegBytes, 0o644)
							}
						}
					}
					if len(jpegBytes) > 0 {
						data = jpegBytes
						ct = "image/jpeg"
						if etag != "" {
							etag += "-jpg"
						}
					} else {
						ct = media.DetectContentType(data, nonEmpty(art.StorageKey, art.FilePath), ct)
					}
				}
				w.Header().Set("X-Content-Type-Options", "nosniff")
				if ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				if !isSafeInlineArtifactType(ct) {
					w.Header().Set("Content-Security-Policy", "sandbox")
					w.Header().Set("Content-Disposition", "attachment")
				}
				if etag != "" {
					w.Header().Set("ETag", fmt.Sprintf("%q", etag))
				}
				w.Header().Set("Cache-Control", "private, no-cache")
				_, _ = w.Write(data)
				return
			}
		}
		if strings.HasPrefix(art.URL, "http://") || strings.HasPrefix(art.URL, "https://") {
			http.Redirect(w, r, art.URL, http.StatusFound)
			return
		}
		if strings.HasPrefix(art.URL, "/") {
			if publicOrigin := d.resolvePublicOrigin(); publicOrigin != "" {
				http.Redirect(w, r, publicOrigin+art.URL, http.StatusFound)
				return
			}
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact file not found"})
	}))

	mux.HandleFunc("PATCH /api/artifacts/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetArtifactByKey(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact not found"})
			return
		}
		var patch struct {
			Title      *string `json:"title"`
			Caption    *string `json:"caption"`
			Alt        *string `json:"alt"`
			Visibility *string `json:"visibility"`
			Gallery    *bool   `json:"gallery"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		prevVis := existing.Visibility
		prevGallery := existing.Gallery
		prevStorageKey := existing.StorageKey
		prevURL := existing.URL
		prevFilePath := existing.FilePath
		if patch.Title != nil {
			trimmed := strings.TrimSpace(*patch.Title)
			if trimmed == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title cannot be empty"})
				return
			}
			existing.Title = trimmed
		}
		if patch.Caption != nil {
			existing.Caption = strings.TrimSpace(*patch.Caption)
		}
		if patch.Alt != nil {
			existing.Alt = strings.TrimSpace(*patch.Alt)
		}
		if patch.Visibility != nil {
			switch *patch.Visibility {
			case "public", "private":
				existing.Visibility = *patch.Visibility
			default:
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "visibility must be public or private"})
				return
			}
		}
		if patch.Gallery != nil {
			existing.Gallery = *patch.Gallery
		}
		var movedNewBlob bool
		var copiedNewBlob bool
		if existing.StorageKey != "" && existing.Kind != "pdf" && (existing.Visibility != prevVis || existing.Gallery != prevGallery) {
			cat := media.CategoryForKey(existing.StorageKey, existing.Gallery)
			ext := filepath.Ext(existing.StorageKey)
			sha := strings.TrimPrefix(existing.SHA256, "sha256:")
			if sha == "" {
				sha = strings.TrimSuffix(filepath.Base(existing.StorageKey), ext)
			}
			newKey := media.BuildKey(cat, existing.Visibility, sha, ext, "")
			if newKey != existing.StorageKey {
				sharedOld, _ := hasOtherArtifactUsingBlob(r.Context(), d.cfg.Repo, existing.ID, existing.StorageKey, "")
				if sharedOld {
					raw, _, gErr := d.mediaStore.Get(r.Context(), existing.StorageKey, existing.FilePath)
					if gErr != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": gErr.Error()})
						return
					}
					putObj, pErr := d.mediaStore.Put(r.Context(), media.PutInput{
						Category:    cat,
						Visibility:  existing.Visibility,
						SHA256:      sha,
						Ext:         ext,
						ContentType: existing.MimeType,
						Data:        raw,
					})
					if pErr != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
						return
					}
					existing.StorageKey = putObj.StorageKey
					existing.URL = putObj.PublicURL
					existing.FilePath = putObj.LocalPath
					copiedNewBlob = true
				} else {
					moved, mErr := d.mediaStore.Move(r.Context(), existing.StorageKey, newKey, existing.MimeType)
					if mErr != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": mErr.Error()})
						return
					}
					existing.StorageKey = moved.StorageKey
					existing.URL = moved.PublicURL
					existing.FilePath = moved.LocalPath
					movedNewBlob = true
				}
			}
		}
		saved, err := d.cfg.Repo.SaveArtifact(r.Context(), *existing)
		if err != nil {
			if movedNewBlob {
				_, _ = d.mediaStore.Move(r.Context(), existing.StorageKey, prevStorageKey, existing.MimeType)
			} else if copiedNewBlob {
				if otherNew, _ := hasOtherArtifactUsingBlob(r.Context(), d.cfg.Repo, existing.ID, existing.StorageKey, existing.FilePath); !otherNew {
					_ = d.mediaStore.Delete(r.Context(), existing.StorageKey, existing.FilePath)
				}
			}
			_ = prevURL
			_ = prevFilePath
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("artifact.updated", string(b))
		if prevVis == "public" || saved.Visibility == "public" {
			d.schedulePublish("artifact.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"artifact": saved})
	}))

	mux.HandleFunc("DELETE /api/artifacts/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetArtifactByKey(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact not found"})
			return
		}
		sharedStorageKey, sharedFilePath := hasOtherArtifactUsingBlob(r.Context(), d.cfg.Repo, existing.ID, existing.StorageKey, existing.FilePath)
		if err := d.cfg.Repo.DeleteArtifact(r.Context(), existing.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		delKey := ""
		if !sharedStorageKey {
			delKey = existing.StorageKey
		}
		delPath := ""
		if !sharedFilePath {
			delPath = existing.FilePath
		}
		if delKey != "" || delPath != "" {
			if err := d.mediaStore.Delete(r.Context(), delKey, delPath); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		b, _ := json.Marshal(map[string]string{"id": existing.ID})
		d.broker.Publish("artifact.updated", string(b))
		if existing.Visibility == "public" {
			d.schedulePublish("artifact.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": existing.ID})
	}))

	mux.HandleFunc("POST /api/artifacts/restore-legacy", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		restored, err := store.RestoreLegacyGallery(r.Context(), d.cfg.Repo)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(map[string]int{"restored": restored})
		d.broker.Publish("artifact.updated", string(b))
		if restored > 0 {
			d.schedulePublish("artifact.restored")
		}
		writeJSON(w, http.StatusOK, map[string]any{"restored": restored, "total": len(store.LegacyGalleryPhotos)})
	}))

	mux.HandleFunc("POST /api/artifacts/gc", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			DryRun *bool `json:"dryRun"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
		}
		dryRun := true
		if in.DryRun != nil {
			dryRun = *in.DryRun
		}
		arts, err := d.cfg.Repo.ListArtifacts(r.Context(), "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		refs := make(map[string]bool, len(arts))
		for _, art := range arts {
			if art.StorageKey != "" {
				refs[art.StorageKey] = true
			}
		}
		report, err := d.mediaStore.GC(r.Context(), refs, dryRun)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report})
	}))
}

func deriveTitleFromFilename(filename string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	stem = strings.NewReplacer("_", " ", "-", " ").Replace(stem)
	stem = strings.Join(strings.Fields(stem), " ")
	if stem == "" {
		return "Untitled Image"
	}
	return stem
}

func safeFileExt(filename, mimeType string) string {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
	if len(ext) > 1 && len(ext) <= 10 && ext[0] == '.' && !isBlockedUploadExtension(filename) {
		valid := true
		for _, ch := range ext[1:] {
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
				valid = false
				break
			}
		}
		if valid {
			return ext
		}
	}
	baseMime := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch baseMime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "image/heic", "image/heic-sequence":
		return ".heic"
	case "image/heif", "image/heif-sequence":
		return ".heif"
	case "application/pdf":
		return ".pdf"
	default:
		return ".bin"
	}
}

func isBlockedUploadExtension(filename string) bool {
	switch strings.ToLower(strings.TrimSpace(filepath.Ext(filename))) {
	case ".html", ".htm", ".js", ".mjs":
		return true
	default:
		return false
	}
}

func sniffArtifactMimeType(data []byte, filename string) (string, error) {
	if isBlockedUploadExtension(filename) {
		return "", errors.New("HTML and JavaScript uploads are not allowed")
	}
	detected := http.DetectContentType(data)
	base := strings.ToLower(strings.TrimSpace(strings.Split(detected, ";")[0]))
	switch base {
	case "text/html", "application/javascript", "text/javascript", "application/ecmascript":
		return "", errors.New("HTML and JavaScript uploads are not allowed")
	}
	trimmedBytes := bytes.TrimLeft(data, " \t\r\n")
	if bytes.HasPrefix(trimmedBytes, []byte("%PDF-")) {
		return "application/pdf", nil
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp", nil
	}
	if media.IsHEIC(data, "", "") {
		return media.DetectContentType(data, filename, ""), nil
	}
	if base == "application/octet-stream" {
		switch strings.ToLower(strings.TrimSpace(filepath.Ext(filename))) {
		case ".heic", ".heif", ".hif":
			return media.DetectContentType(data, filename, ""), nil
		}
	}
	if (base == "text/xml" || base == "application/xml" || base == "text/plain") && isLikelySVGBytes(data) {
		return "image/svg+xml", nil
	}
	return base, nil
}

func isLikelySVGBytes(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	lower := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(sample), "\xef\xbb\xbf")))
	if strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html") {
		return false
	}
	return strings.Contains(lower, "<svg")
}

func isHEICBytesOrSafeFallback(data []byte, filename, sniffedMime string) bool {
	if media.IsHEIC(data, "", "") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(sniffedMime), "image/heic") || strings.HasPrefix(strings.ToLower(sniffedMime), "image/heif") {
		return true
	}
	if sniffedMime == "application/octet-stream" && media.IsHEIC(data, filename, "") {
		return true
	}
	return false
}

func isSafeInlineArtifactType(contentType string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch base {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
		return true
	default:
		return false
	}
}

func hasOtherArtifactUsingBlob(ctx context.Context, repo *store.Repository, excludeID, storageKey, filePath string) (sharedKey, sharedPath bool) {
	if repo == nil || (storageKey == "" && filePath == "") {
		return false, false
	}
	arts, err := repo.ListArtifacts(ctx, "")
	if err != nil {
		// Fail safe: avoid deleting potentially shared blobs if listing fails.
		return storageKey != "", filePath != ""
	}
	for _, art := range arts {
		if art.ID == excludeID {
			continue
		}
		if storageKey != "" && art.StorageKey == storageKey {
			sharedKey = true
		}
		if filePath != "" && art.FilePath == filePath {
			sharedPath = true
		}
		if sharedKey && sharedPath {
			break
		}
	}
	return sharedKey, sharedPath
}
