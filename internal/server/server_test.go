package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

func TestServerAuthCRUDTailorAndPingCORS(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		ObsidianPostsDir: tmpDir + "/posts",
		MediaDir:         tmpDir + "/media",
		PublicSiteOrigin: "https://example.com",
		TypstRunner:      resume.NewCLITypstRunner("typst"),
		PublishConfig: publish.Config{
			OutDir:   tmpDir + "/out",
			CacheDir: tmpDir + "/cache",
		},
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html><body>Studio</body></html>")},
		},
	})

	// /healthz & /api/ping CORS.
	reqPing := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	reqPing.Header.Set("Origin", "https://example.com")
	recPing := httptest.NewRecorder()
	h.ServeHTTP(recPing, reqPing)
	if recPing.Code != http.StatusOK ||
		recPing.Header().Get("Access-Control-Allow-Private-Network") != "true" ||
		recPing.Header().Get("Access-Control-Allow-Origin") != "https://example.com" {
		t.Fatalf("unexpected ping response: code=%d headers=%+v", recPing.Code, recPing.Header())
	}

	reqPingBad := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	reqPingBad.Header.Set("Origin", "https://evil.org")
	recPingBad := httptest.NewRecorder()
	h.ServeHTTP(recPingBad, reqPingBad)
	if recPingBad.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("expected evil origin rejected from CORS, got %q", recPingBad.Header().Get("Access-Control-Allow-Origin"))
	}

	// Studio SPA served on /.
	recRoot := httptest.NewRecorder()
	h.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK || !strings.Contains(recRoot.Body.String(), "Studio") {
		t.Fatalf("expected Studio HTML on /, got %d %s", recRoot.Code, recRoot.Body.String())
	}

	// Create post via POST /api/posts.
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{"title":"Go Cutover","kind":"article","bodyMdx":"Hello"}`)))
	if recPost.Code != http.StatusCreated {
		t.Fatalf("POST /api/posts failed: %d %s", recPost.Code, recPost.Body.String())
	}

	// Tailor 1-page US Letter resume + fetch PDF + SVG, plus create/compile/delete without JD.
	recCreate := httptest.NewRecorder()
	h.ServeHTTP(recCreate, httptest.NewRequest(http.MethodPost, "/api/resumes", strings.NewReader(`{"name":"Baseline No JD","includePhone":true}`)))
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("POST /api/resumes failed: %d %s", recCreate.Code, recCreate.Body.String())
	}
	var createOut struct {
		Version struct {
			ID       string               `json:"id"`
			Document model.ResumeDocument `json:"document"`
		} `json:"version"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &createOut); err != nil {
		t.Fatal(err)
	}
	if len(createOut.Version.Document.Sections) == 0 {
		t.Fatalf("expected populated sections on POST /api/resumes")
	}

	// Stateless Layer 1 compile preview.
	compilePayload, _ := json.Marshal(map[string]any{"document": createOut.Version.Document})
	recCompile := httptest.NewRecorder()
	h.ServeHTTP(recCompile, httptest.NewRequest(http.MethodPost, "/api/resumes/compile", bytes.NewReader(compilePayload)))
	var compileOut struct {
		Render   model.ResumeRenderMeta `json:"render"`
		SVGPages []string               `json:"svgPages"`
	}
	if err := json.Unmarshal(recCompile.Body.Bytes(), &compileOut); err != nil || recCompile.Code != http.StatusOK || len(compileOut.SVGPages) != 1 || !strings.Contains(compileOut.SVGPages[0], "<svg") {
		t.Fatalf("POST /api/resumes/compile failed: %d err=%v %s", recCompile.Code, err, recCompile.Body.String())
	}

	// Reorder sections via PUT /api/resumes/{id} and fetch SVG.
	reordered := createOut.Version.Document
	if len(reordered.Sections) >= 2 {
		reordered.Sections[0], reordered.Sections[1] = reordered.Sections[1], reordered.Sections[0]
	}
	putPayload, _ := json.Marshal(map[string]any{"document": reordered})
	recReorder := httptest.NewRecorder()
	h.ServeHTTP(recReorder, httptest.NewRequest(http.MethodPut, "/api/resumes/"+createOut.Version.ID, bytes.NewReader(putPayload)))
	if recReorder.Code != http.StatusOK {
		t.Fatalf("PUT reorder failed: %d %s", recReorder.Code, recReorder.Body.String())
	}
	recSVG := httptest.NewRecorder()
	h.ServeHTTP(recSVG, httptest.NewRequest(http.MethodGet, "/api/resumes/"+createOut.Version.ID+"/svg", nil))
	var svgOut struct {
		Pages []string `json:"pages"`
	}
	if err := json.Unmarshal(recSVG.Body.Bytes(), &svgOut); err != nil || recSVG.Code != http.StatusOK || len(svgOut.Pages) != 1 || !strings.Contains(svgOut.Pages[0], "<svg") {
		t.Fatalf("GET /api/resumes/{id}/svg failed: %d err=%v %s", recSVG.Code, err, recSVG.Body.String())
	}

	// Delete variant.
	recDelResume := httptest.NewRecorder()
	h.ServeHTTP(recDelResume, httptest.NewRequest(http.MethodDelete, "/api/resumes/"+createOut.Version.ID, nil))
	if recDelResume.Code != http.StatusOK {
		t.Fatalf("DELETE /api/resumes/{id} failed: %d %s", recDelResume.Code, recDelResume.Body.String())
	}

	// Tailor 1-page US Letter resume + fetch PDF.
	recTailor := httptest.NewRecorder()
	h.ServeHTTP(recTailor, httptest.NewRequest(http.MethodPost, "/api/resumes/tailor", strings.NewReader(`{"company":"Vercel","roleTitle":"Systems","jdText":"Go TypeScript AWS"}`)))
	if recTailor.Code != http.StatusCreated {
		t.Fatalf("POST /api/resumes/tailor failed: %d %s", recTailor.Code, recTailor.Body.String())
	}
	var tailorOut struct {
		Version struct {
			ID        string `json:"id"`
			PageCount int    `json:"pageCount"`
		} `json:"version"`
	}
	if err := json.Unmarshal(recTailor.Body.Bytes(), &tailorOut); err != nil {
		t.Fatal(err)
	}
	if tailorOut.Version.PageCount != 1 {
		t.Fatalf("expected 1 page tailored PDF, got %d", tailorOut.Version.PageCount)
	}

	recPDF := httptest.NewRecorder()
	h.ServeHTTP(recPDF, httptest.NewRequest(http.MethodGet, "/api/resumes/"+tailorOut.Version.ID+"/pdf", nil))
	if recPDF.Code != http.StatusOK || !bytes.HasPrefix(recPDF.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("GET resume PDF failed: code=%d len=%d", recPDF.Code, recPDF.Body.Len())
	}

	// Verify /api/publish builds static site.
	recPub := httptest.NewRecorder()
	h.ServeHTTP(recPub, httptest.NewRequest(http.MethodPost, "/api/publish", nil))
	if recPub.Code != http.StatusOK {
		t.Fatalf("POST /api/publish failed: %d %s", recPub.Code, recPub.Body.String())
	}

	// Upload image artifact to gallery, preview, patch, restore legacy, and delete.
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	var mpBody bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBody)
	_ = mpWriter.WriteField("visibility", "public")
	_ = mpWriter.WriteField("gallery", "true")
	_ = mpWriter.WriteField("caption", "Sunset test")
	fw, err := mpWriter.CreateFormFile("file", "my_memory-pic.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mpWriter.Close()

	reqUpload := httptest.NewRequest(http.MethodPost, "/api/artifacts", &mpBody)
	reqUpload.Header.Set("Content-Type", mpWriter.FormDataContentType())
	recUpload := httptest.NewRecorder()
	h.ServeHTTP(recUpload, reqUpload)
	if recUpload.Code != http.StatusCreated {
		t.Fatalf("POST /api/artifacts failed: %d %s", recUpload.Code, recUpload.Body.String())
	}
	var uploadOut struct {
		Artifact struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Caption  string `json:"caption"`
			FilePath string `json:"filePath"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			Gallery  bool   `json:"gallery"`
		} `json:"artifact"`
	}
	if err := json.Unmarshal(recUpload.Body.Bytes(), &uploadOut); err != nil {
		t.Fatal(err)
	}
	if uploadOut.Artifact.Title != "my memory pic" || !uploadOut.Artifact.Gallery || uploadOut.Artifact.Width != 4 || uploadOut.Artifact.Height != 3 {
		t.Fatalf("unexpected uploaded artifact: %+v", uploadOut.Artifact)
	}

	// GET /api/artifacts/{id}/file serves local file bytes.
	recFile := httptest.NewRecorder()
	h.ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, "/api/artifacts/"+uploadOut.Artifact.ID+"/file", nil))
	if recFile.Code != http.StatusOK || !bytes.Equal(recFile.Body.Bytes(), pngBuf.Bytes()) {
		t.Fatalf("GET artifact file failed: code=%d len=%d", recFile.Code, recFile.Body.Len())
	}

	// PATCH /api/artifacts/{id} updates metadata and moves storageKey from public gallery to private media.
	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/artifacts/"+uploadOut.Artifact.ID, strings.NewReader(`{"title":"Updated Memory","gallery":false,"visibility":"private"}`)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /api/artifacts failed: %d %s", recPatch.Code, recPatch.Body.String())
	}
	var patchOut struct {
		Artifact struct {
			FilePath   string `json:"filePath"`
			StorageKey string `json:"storageKey"`
		} `json:"artifact"`
	}
	if err := json.Unmarshal(recPatch.Body.Bytes(), &patchOut); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(patchOut.Artifact.StorageKey, "private/media/") {
		t.Fatalf("expected storageKey moved to private/media/, got %q", patchOut.Artifact.StorageKey)
	}

	// POST /api/artifacts/gc scans media store cleanly.
	recGC := httptest.NewRecorder()
	h.ServeHTTP(recGC, httptest.NewRequest(http.MethodPost, "/api/artifacts/gc", strings.NewReader(`{"dryRun":true}`)))
	if recGC.Code != http.StatusOK || !strings.Contains(recGC.Body.String(), `"orphanCount":0`) {
		t.Fatalf("POST /api/artifacts/gc failed: %d %s", recGC.Code, recGC.Body.String())
	}

	// POST /api/artifacts/restore-legacy restores all 35 legacy photos and redirects file preview.
	recRestore := httptest.NewRecorder()
	h.ServeHTTP(recRestore, httptest.NewRequest(http.MethodPost, "/api/artifacts/restore-legacy", nil))
	if recRestore.Code != http.StatusOK || !strings.Contains(recRestore.Body.String(), `"restored":35`) {
		t.Fatalf("POST /api/artifacts/restore-legacy failed: %d %s", recRestore.Code, recRestore.Body.String())
	}

	recLegacyFile := httptest.NewRecorder()
	h.ServeHTTP(recLegacyFile, httptest.NewRequest(http.MethodGet, "/api/artifacts/legacy-gal-01/file", nil))
	if recLegacyFile.Code != http.StatusFound || recLegacyFile.Header().Get("Location") != "https://example.com/assets/legacy/PHOTO_UPLOAD/paintball.jpeg" {
		t.Fatalf("expected 302 redirect for legacy photo, got code=%d loc=%q", recLegacyFile.Code, recLegacyFile.Header().Get("Location"))
	}

	// DELETE /api/artifacts/{id} removes both record and moved local file.
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/artifacts/"+uploadOut.Artifact.ID, nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/artifacts failed: %d %s", recDel.Code, recDel.Body.String())
	}
	if _, statErr := os.Stat(patchOut.Artifact.FilePath); !os.IsNotExist(statErr) {
		t.Fatalf("expected deleted file %s to be removed, err=%v", patchOut.Artifact.FilePath, statErr)
	}
}

type fakeServerHEICConverter struct {
	out   []byte
	calls atomic.Int32
}

func (f *fakeServerHEICConverter) ConvertToJPEG(_ context.Context, _ []byte) ([]byte, error) {
	f.calls.Add(1)
	return f.out, nil
}

func TestServerHEICUploadAndLegacyServe(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{R: 220, G: 80, B: 40, A: 255})
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	conv := &fakeServerHEICConverter{out: jpgBuf.Bytes()}
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		MediaDir:      mediaDir,
		HEICConverter: conv,
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html><body>Studio</body></html>")},
		},
	})

	// Minimal ISOBMFF ftypheic header bytes.
	heicBytes := []byte{
		0x00, 0x00, 0x00, 0x18,
		'f', 't', 'y', 'p',
		'h', 'e', 'i', 'c',
		0x00, 0x00, 0x00, 0x00,
		'm', 'i', 'f', '1',
		'h', 'e', 'i', 'c',
	}

	// 1. Upload .HEIC with application/octet-stream content-type -> converted to .jpg + image/jpeg.
	var mpBody bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBody)
	_ = mpWriter.WriteField("visibility", "public")
	_ = mpWriter.WriteField("gallery", "true")
	fw, err := mpWriter.CreateFormFile("file", "IMG_4242.HEIC")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(heicBytes)
	_ = mpWriter.Close()

	reqUpload := httptest.NewRequest(http.MethodPost, "/api/artifacts", &mpBody)
	reqUpload.Header.Set("Content-Type", mpWriter.FormDataContentType())
	recUpload := httptest.NewRecorder()
	h.ServeHTTP(recUpload, reqUpload)
	if recUpload.Code != http.StatusCreated {
		t.Fatalf("POST /api/artifacts HEIC failed: %d %s", recUpload.Code, recUpload.Body.String())
	}
	var uploadOut struct {
		Artifact struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			MimeType   string `json:"mimeType"`
			StorageKey string `json:"storageKey"`
			Width      int    `json:"width"`
			Height     int    `json:"height"`
		} `json:"artifact"`
	}
	if err := json.Unmarshal(recUpload.Body.Bytes(), &uploadOut); err != nil {
		t.Fatal(err)
	}
	if uploadOut.Artifact.Title != "IMG 4242" ||
		uploadOut.Artifact.MimeType != "image/jpeg" ||
		!strings.HasSuffix(uploadOut.Artifact.StorageKey, ".jpg") ||
		uploadOut.Artifact.Width != 4 ||
		uploadOut.Artifact.Height != 3 {
		t.Fatalf("unexpected uploaded HEIC artifact: %+v", uploadOut.Artifact)
	}
	if conv.calls.Load() != 1 {
		t.Fatalf("expected 1 converter call on upload, got %d", conv.calls.Load())
	}

	recFile := httptest.NewRecorder()
	h.ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, "/api/artifacts/"+uploadOut.Artifact.ID+"/file", nil))
	if recFile.Code != http.StatusOK || recFile.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(recFile.Body.Bytes(), jpgBuf.Bytes()) {
		t.Fatalf("GET converted artifact file failed: code=%d ct=%q len=%d", recFile.Code, recFile.Header().Get("Content-Type"), recFile.Body.Len())
	}

	// 2. Pre-existing raw .heic artifact in store is converted on serve and cached in .heic-cache.
	localStore := media.NewLocalObjectStore(mediaDir)
	rawSHA := store.SHA256Hex(string(heicBytes))
	storedRaw, err := localStore.Put(ctx, media.PutInput{
		Category:    media.CategoryGallery,
		Visibility:  "public",
		SHA256:      rawSHA,
		Ext:         ".heic",
		ContentType: "image/heic",
		Data:        heicBytes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-legacy-heic",
		AssetKey:   "asset://art-legacy-heic",
		Kind:       "image",
		Title:      "Legacy HEIC",
		URL:        "/media/gallery/" + rawSHA + ".heic",
		MimeType:   "image/heic",
		FilePath:   storedRaw.LocalPath,
		StorageKey: storedRaw.StorageKey,
		SHA256:     "sha256:" + rawSHA,
		Visibility: "public",
		Gallery:    true,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	recServe1 := httptest.NewRecorder()
	h.ServeHTTP(recServe1, httptest.NewRequest(http.MethodGet, "/api/artifacts/art-legacy-heic/file", nil))
	if recServe1.Code != http.StatusOK || recServe1.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(recServe1.Body.Bytes(), jpgBuf.Bytes()) {
		t.Fatalf("GET legacy HEIC artifact #1 failed: code=%d ct=%q len=%d", recServe1.Code, recServe1.Header().Get("Content-Type"), recServe1.Body.Len())
	}
	if conv.calls.Load() != 2 {
		t.Fatalf("expected converter call #2 on uncached legacy HEIC, got %d", conv.calls.Load())
	}

	// Second request hits .heic-cache without re-running converter.
	recServe2 := httptest.NewRecorder()
	h.ServeHTTP(recServe2, httptest.NewRequest(http.MethodGet, "/api/artifacts/art-legacy-heic/file", nil))
	if recServe2.Code != http.StatusOK || !bytes.Equal(recServe2.Body.Bytes(), jpgBuf.Bytes()) {
		t.Fatalf("GET legacy HEIC artifact #2 failed: code=%d", recServe2.Code)
	}
	if conv.calls.Load() != 2 {
		t.Fatalf("expected cache hit with still 2 converter calls, got %d", conv.calls.Load())
	}
}

type mockServerPosterFetcher struct {
	url  string
	miss *atomic.Bool
}

func (m mockServerPosterFetcher) FetchPoster(_ context.Context, mediaID, _, _ string) (content.PosterResult, error) {
	if m.miss != nil && m.miss.Load() {
		return content.PosterResult{PosterStatus: "not_found"}, nil
	}
	return content.PosterResult{
		PosterAssetKey: "asset://media-poster-" + mediaID,
		PosterURL:      m.url,
		PosterStatus:   "found",
	}, nil
}

func TestVaultDraftGraduationSyncDeleteAndMediaEndpoints(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	tmpDir := t.TempDir()
	draftsDir := filepath.Join(tmpDir, "vault-drafts")
	archiveDir := filepath.Join(tmpDir, "vault-archive")
	mediaVaultDir := filepath.Join(tmpDir, "vault-media")
	if err := os.MkdirAll(draftsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mediaVaultDir, 0o755); err != nil {
		t.Fatal(err)
	}

	draftPath := filepath.Join(draftsDir, "vault-idea.md")
	if err := os.WriteFile(draftPath, []byte("---\ntitle: Vault Idea\n---\nDraft body from Obsidian."), 0o644); err != nil {
		t.Fatal(err)
	}
	mediaNotePath := filepath.Join(mediaVaultDir, "Severance.md")
	if err := os.WriteFile(mediaNotePath, []byte("---\ntags:\n  - TV-Series\n  - Media\nGenre:\n  - Sci-Fi\nEnded: false\nRatings:\nPriority: 90\nAdded Date: 2025-07-15\nConsumed: false\nStarted: true\n---\nGreat premise."), 0o644); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		ObsidianDraftsDir:  draftsDir,
		ObsidianArchiveDir: archiveDir,
		ObsidianMediaDir:   mediaVaultDir,
		MediaDir:           filepath.Join(tmpDir, "media"),
		PosterFetcher:      mockServerPosterFetcher{url: "/media/severance.jpg"},
	})

	// 1. POST /api/posts stores Studio post without creating any file in draftsDir.
	recStudio := httptest.NewRecorder()
	h.ServeHTTP(recStudio, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{"title":"Studio Native","kind":"article","bodyMdx":"In DB only"}`)))
	if recStudio.Code != http.StatusCreated {
		t.Fatalf("POST /api/posts failed: %d %s", recStudio.Code, recStudio.Body.String())
	}
	if _, err := os.Stat(filepath.Join(draftsDir, "studio-native.mdx")); !os.IsNotExist(err) {
		t.Fatalf("studio post must not write a file into Obsidian draftsDir")
	}

	// 2. POST /api/obsidian/sync imports vault draft and Hall of Media note.
	recSync := httptest.NewRecorder()
	h.ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/obsidian/sync", nil))
	if recSync.Code != http.StatusOK || !strings.Contains(recSync.Body.String(), `"synced":1`) {
		t.Fatalf("POST /api/obsidian/sync failed: %d %s", recSync.Code, recSync.Body.String())
	}

	posts, err := repo.ListPosts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var vaultPostID string
	for _, p := range posts {
		if p.Title == "Vault Idea" {
			vaultPostID = p.ID
		}
	}
	if vaultPostID == "" {
		t.Fatalf("expected Vault Idea post synced")
	}

	// 3. Publishing the Obsidian draft graduates it to Big Boi store and moves file to archiveDir.
	recGrad := httptest.NewRecorder()
	h.ServeHTTP(recGrad, httptest.NewRequest(http.MethodPatch, "/api/posts/"+vaultPostID, strings.NewReader(`{"publish":true}`)))
	if recGrad.Code != http.StatusOK {
		t.Fatalf("PATCH publish graduation failed: %d %s", recGrad.Code, recGrad.Body.String())
	}
	if _, err := os.Stat(draftPath); !os.IsNotExist(err) {
		t.Fatalf("expected draft file moved out of draftsDir, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(archiveDir, "vault-idea.md")); err != nil {
		t.Fatalf("expected graduated draft file in archiveDir: %v", err)
	}
	gradPost, err := repo.GetPost(ctx, vaultPostID)
	if err != nil || gradPost == nil || gradPost.SourceFilePath != "" || !gradPost.Published {
		t.Fatalf("expected graduated post owned by Big Boi without SourceFilePath, got %+v err=%v", gradPost, err)
	}

	// 4. DELETE /api/posts/{id} removes post cleanly.
	recDelPost := httptest.NewRecorder()
	h.ServeHTTP(recDelPost, httptest.NewRequest(http.MethodDelete, "/api/posts/"+vaultPostID, nil))
	if recDelPost.Code != http.StatusOK {
		t.Fatalf("DELETE /api/posts failed: %d %s", recDelPost.Code, recDelPost.Body.String())
	}

	// 5. GET / PATCH / POST refresh-poster for Hall of Media.
	recMediaList := httptest.NewRecorder()
	h.ServeHTTP(recMediaList, httptest.NewRequest(http.MethodGet, "/api/media", nil))
	if recMediaList.Code != http.StatusOK || !strings.Contains(recMediaList.Body.String(), "Severance") {
		t.Fatalf("GET /api/media failed: %d %s", recMediaList.Code, recMediaList.Body.String())
	}
	var mediaListOut struct {
		Media []struct {
			ID string `json:"id"`
		} `json:"media"`
	}
	if err := json.Unmarshal(recMediaList.Body.Bytes(), &mediaListOut); err != nil || len(mediaListOut.Media) != 1 {
		t.Fatalf("decode /api/media: %+v err=%v", mediaListOut, err)
	}
	mediaID := mediaListOut.Media[0].ID

	recMediaPatch := httptest.NewRecorder()
	h.ServeHTTP(recMediaPatch, httptest.NewRequest(http.MethodPatch, "/api/media/"+mediaID, strings.NewReader(`{"consumed":true,"rating":"9.3/10","body":"Updated review"}`)))
	if recMediaPatch.Code != http.StatusOK || !strings.Contains(recMediaPatch.Body.String(), `"status":"consumed"`) {
		t.Fatalf("PATCH /api/media failed: %d %s", recMediaPatch.Code, recMediaPatch.Body.String())
	}

	recPoster := httptest.NewRecorder()
	h.ServeHTTP(recPoster, httptest.NewRequest(http.MethodPost, "/api/media/"+mediaID+"/refresh-poster", nil))
	if recPoster.Code != http.StatusOK || !strings.Contains(recPoster.Body.String(), `"posterStatus":"found"`) {
		t.Fatalf("POST /api/media refresh-poster failed: %d %s", recPoster.Code, recPoster.Body.String())
	}

	// 6. PATCH /api/media/{id} with unchanged posterUrl preserves posterAssetKey.
	var refreshedOut struct {
		Media struct {
			PosterAssetKey string `json:"posterAssetKey"`
			PosterURL      string `json:"posterUrl"`
		} `json:"media"`
	}
	if err := json.Unmarshal(recPoster.Body.Bytes(), &refreshedOut); err != nil {
		t.Fatal(err)
	}
	patchKeepPayload, _ := json.Marshal(map[string]any{
		"body":      "Preserved poster asset key",
		"posterUrl": refreshedOut.Media.PosterURL,
	})
	recKeepPoster := httptest.NewRecorder()
	h.ServeHTTP(recKeepPoster, httptest.NewRequest(http.MethodPatch, "/api/media/"+mediaID, bytes.NewReader(patchKeepPayload)))
	if recKeepPoster.Code != http.StatusOK || !strings.Contains(recKeepPoster.Body.String(), refreshedOut.Media.PosterAssetKey) {
		t.Fatalf("expected PATCH /api/media with unchanged posterUrl to keep posterAssetKey, got %d %s", recKeepPoster.Code, recKeepPoster.Body.String())
	}
}

func TestMediaPosterSearchApplyUploadAndCacheHeaders(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 3, 5))
	img.Set(0, 0, color.RGBA{R: 255, G: 80, B: 80, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var srvURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tvmaze/search/shows":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"show":{"name":"Andor","type":"Scripted","premiered":"2022-09-21","image":{"original":"` + srvURL + `/img/andor.png","medium":"` + srvURL + `/img/andor-med.png"}}}]`))
		case "/img/andor.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	srvURL = upstream.URL

	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaDir := filepath.Join(t.TempDir(), "media")
	mediaStore := media.NewLocalObjectStore(mediaDir)

	mr, err := repo.UpsertMediaReview(ctx, model.MediaReview{
		ID:        "media-andor",
		Slug:      "andor",
		Title:     "Andor",
		MediaType: "TV-Series",
		Status:    "started",
		Started:   true,
		UpdatedAt: "2026-12-10T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		MediaDir:   mediaDir,
		MediaStore: mediaStore,
		PosterFetcher: &content.HTTPPosterFetcher{
			TVMazeBaseURL:  upstream.URL + "/tvmaze",
			AniListBaseURL: upstream.URL + "/anilist",
			MediaStore:     mediaStore,
			Repo:           repo,
		},
	})

	// 1. GET /api/media/poster-search validates q and returns options.
	recBadSearch := httptest.NewRecorder()
	h.ServeHTTP(recBadSearch, httptest.NewRequest(http.MethodGet, "/api/media/poster-search", nil))
	if recBadSearch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when q missing, got %d", recBadSearch.Code)
	}

	recSearch := httptest.NewRecorder()
	h.ServeHTTP(recSearch, httptest.NewRequest(http.MethodGet, "/api/media/poster-search?q=Andor&mediaType=TV-Series&limit=6", nil))
	if recSearch.Code != http.StatusOK || !strings.Contains(recSearch.Body.String(), `"source":"TVMaze"`) {
		t.Fatalf("GET /api/media/poster-search failed: %d %s", recSearch.Code, recSearch.Body.String())
	}

	// 2. POST /api/media/{id}/poster with JSON imageUrl caches poster and marks manual.
	applyReq := httptest.NewRequest(http.MethodPost, "/api/media/"+mr.ID+"/poster", strings.NewReader(`{"imageUrl":"`+upstream.URL+`/img/andor.png"}`))
	applyReq.Header.Set("Content-Type", "application/json")
	recApply := httptest.NewRecorder()
	h.ServeHTTP(recApply, applyReq)
	if recApply.Code != http.StatusOK || !strings.Contains(recApply.Body.String(), `"posterStatus":"manual"`) {
		t.Fatalf("POST /api/media/{id}/poster JSON failed: %d %s", recApply.Code, recApply.Body.String())
	}

	// 3. Invalid imageUrl returns 400.
	badApplyReq := httptest.NewRequest(http.MethodPost, "/api/media/"+mr.ID+"/poster", strings.NewReader(`{"imageUrl":"ftp://invalid/img.png"}`))
	badApplyReq.Header.Set("Content-Type", "application/json")
	recBadApply := httptest.NewRecorder()
	h.ServeHTTP(recBadApply, badApplyReq)
	if recBadApply.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid URL scheme, got %d", recBadApply.Code)
	}

	// 4. POST /api/media/{id}/poster with multipart image upload stores poster and serves with no-cache + ETag.
	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)
	fw, err := mw.CreateFormFile("file", "custom-poster.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(pngBytes); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/media/"+mr.ID+"/poster", &bodyBuf)
	uploadReq.Header.Set("Content-Type", mw.FormDataContentType())
	recUpload := httptest.NewRecorder()
	h.ServeHTTP(recUpload, uploadReq)
	if recUpload.Code != http.StatusOK || !strings.Contains(recUpload.Body.String(), `"posterStatus":"manual"`) {
		t.Fatalf("POST /api/media/{id}/poster multipart failed: %d %s", recUpload.Code, recUpload.Body.String())
	}

	recFile := httptest.NewRecorder()
	h.ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, "/api/artifacts/media-poster-andor/file", nil))
	if recFile.Code != http.StatusOK {
		t.Fatalf("GET poster artifact file failed: %d", recFile.Code)
	}
	if cc := recFile.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("expected Cache-Control 'private, no-cache', got %q", cc)
	}
	if etag := recFile.Header().Get("ETag"); etag == "" {
		t.Fatalf("expected non-empty ETag on artifact file response")
	}
}

func TestObsidianSyncRetryMissingPostersRoute(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	tmpDir := t.TempDir()
	mediaVaultDir := filepath.Join(tmpDir, "vault-media")
	if err := os.MkdirAll(mediaVaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mediaNotePath := filepath.Join(mediaVaultDir, "Pulp Fiction.md")
	if err := os.WriteFile(mediaNotePath, []byte("---\ntags:\n  - Movie\n  - Media\nConsumed: true\n---\nClassic."), 0o644); err != nil {
		t.Fatal(err)
	}

	var miss atomic.Bool
	miss.Store(true)
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		ObsidianMediaDir: mediaVaultDir,
		MediaDir:         filepath.Join(tmpDir, "media"),
		PosterFetcher:    mockServerPosterFetcher{url: "/media/pulp-fiction.jpg", miss: &miss},
	})

	// Initial sync marks poster not_found.
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/obsidian/sync", nil))
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), `"postersLoaded":0`) {
		t.Fatalf("initial sync failed: %d %s", rec1.Code, rec1.Body.String())
	}

	miss.Store(false)

	// Retry sync with retryMissingPosters=true populates the poster.
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/obsidian/sync", strings.NewReader(`{"retryMissingPosters":true}`)))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), `"postersLoaded":1`) {
		t.Fatalf("retry sync failed: %d %s", rec2.Code, rec2.Body.String())
	}

	items, err := repo.ListMediaReviews(ctx)
	if err != nil || len(items) != 1 || items[0].PosterStatus != "found" || items[0].PosterURL != "/media/pulp-fiction.jpg" {
		t.Fatalf("expected updated media poster after retry, got %+v err=%v", items, err)
	}
}

type fakeServerResumeAgent struct {
	calls int
}

func (f *fakeServerResumeAgent) Tailor(_ context.Context, req resume.AgentTailorRequest) (resume.AgentTailorResult, error) {
	f.calls++
	doc := resume.PopulateFromPortfolio(req.Master, resume.PopulateOptions{
		IncludePhone:   false,
		IncludePrivate: false,
		IncludeSummary: false,
	})
	doc.Header.Label = "Staff Systems Engineer"
	return resume.AgentTailorResult{
		Document: doc,
		Notes:    "Emphasized " + req.Company + " distributed systems experience.",
		TopicID:  "top-srv-1",
	}, nil
}

func TestServerResumeAgentAndAssistantProxyRoutes(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	// Unconfigured Fleet Assistant returns 503.
	hNoAssistant := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{SessionSecret: "s", DevBypassAuth: true},
	})
	rec503 := httptest.NewRecorder()
	hNoAssistant.ServeHTTP(rec503, httptest.NewRequest(http.MethodGet, "/api/assistant/channels", nil))
	if rec503.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when FleetAssistant is nil, got %d", rec503.Code)
	}

	// Mock Fleet Assistant upstream.
	fleetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/channels":
			_, _ = w.Write([]byte(`{"channels":[{"id":"general","title":"#general","description":"","model":""}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/messages":
			_, _ = w.Write([]byte(`{"channel":"general","topic_id":"","messages":[{"id":1,"channel_id":"general","role":"assistant","content":"Hello from Fleet"}],"queued_count":0}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/messages":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"message":{"id":2,"channel_id":"general","role":"user","content":"hi"},"event":{"id":10}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/channels/general/cancel":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: ready\ndata: {}\n\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fleetSrv.Close()

	faClient := fleetassistant.NewClient(fleetSrv.URL, "admin-tok")
	faClient.PollInterval = 5 * time.Millisecond
	agent := &fakeServerResumeAgent{}

	tmpDir := t.TempDir()
	h := NewHandler(Config{
		Repo:              repo,
		Auth:              auth.Config{SessionSecret: "s", DevBypassAuth: true},
		ObsidianDraftsDir: tmpDir + "/posts",
		MediaDir:          tmpDir + "/media",
		TypstRunner:       resume.NewCLITypstRunner("typst"),
		FleetAssistant:    faClient,
		ResumeAgent:       agent,
		StudioFS:          fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}},
	})

	// POST /api/resumes/tailor invokes agent when prompt/roleTitle supplied without jdText.
	recTailor := httptest.NewRecorder()
	h.ServeHTTP(recTailor, httptest.NewRequest(http.MethodPost, "/api/resumes/tailor", strings.NewReader(`{"company":"Anthropic","roleTitle":"Systems","prompt":"Keep it concise"}`)))
	if recTailor.Code != http.StatusCreated {
		t.Fatalf("POST /api/resumes/tailor failed: %d %s", recTailor.Code, recTailor.Body.String())
	}
	var tailorOut struct {
		UsedAgent bool `json:"usedAgent"`
		Version   struct {
			ID             string `json:"id"`
			PageCount      int    `json:"pageCount"`
			TailoringNotes string `json:"tailoringNotes"`
		} `json:"version"`
	}
	if err := json.Unmarshal(recTailor.Body.Bytes(), &tailorOut); err != nil {
		t.Fatal(err)
	}
	if !tailorOut.UsedAgent || agent.calls != 1 || tailorOut.Version.PageCount != 1 {
		t.Fatalf("expected agent tailoring, got %+v calls=%d", tailorOut, agent.calls)
	}
	if !strings.Contains(tailorOut.Version.TailoringNotes, "Anthropic") {
		t.Fatalf("expected tailoringNotes, got %q", tailorOut.Version.TailoringNotes)
	}

	// PUT without useAgent does not re-call agent.
	recPutNoAgent := httptest.NewRecorder()
	h.ServeHTTP(recPutNoAgent, httptest.NewRequest(http.MethodPut, "/api/resumes/"+tailorOut.Version.ID, strings.NewReader(`{"name":"Manual Edit"}`)))
	if recPutNoAgent.Code != http.StatusOK || agent.calls != 1 {
		t.Fatalf("PUT without useAgent unexpected: code=%d calls=%d", recPutNoAgent.Code, agent.calls)
	}

	// PUT with useAgent=true re-calls agent.
	recPutAgent := httptest.NewRecorder()
	h.ServeHTTP(recPutAgent, httptest.NewRequest(http.MethodPut, "/api/resumes/"+tailorOut.Version.ID, strings.NewReader(`{"useAgent":true}`)))
	if recPutAgent.Code != http.StatusOK || agent.calls != 2 {
		t.Fatalf("PUT with useAgent unexpected: code=%d calls=%d body=%s", recPutAgent.Code, agent.calls, recPutAgent.Body.String())
	}

	// Assistant proxy endpoints.
	recCh := httptest.NewRecorder()
	h.ServeHTTP(recCh, httptest.NewRequest(http.MethodGet, "/api/assistant/channels", nil))
	if recCh.Code != http.StatusOK || !strings.Contains(recCh.Body.String(), `"general"`) {
		t.Fatalf("GET /api/assistant/channels failed: %d %s", recCh.Code, recCh.Body.String())
	}

	recMsgs := httptest.NewRecorder()
	h.ServeHTTP(recMsgs, httptest.NewRequest(http.MethodGet, "/api/assistant/messages?channel=general", nil))
	if recMsgs.Code != http.StatusOK || !strings.Contains(recMsgs.Body.String(), "Hello from Fleet") {
		t.Fatalf("GET /api/assistant/messages failed: %d %s", recMsgs.Code, recMsgs.Body.String())
	}

	recPostMsg := httptest.NewRecorder()
	h.ServeHTTP(recPostMsg, httptest.NewRequest(http.MethodPost, "/api/assistant/messages", strings.NewReader(`{"channel":"general","content":"hi"}`)))
	if recPostMsg.Code != http.StatusAccepted {
		t.Fatalf("POST /api/assistant/messages failed: %d %s", recPostMsg.Code, recPostMsg.Body.String())
	}

	recCancel := httptest.NewRecorder()
	h.ServeHTTP(recCancel, httptest.NewRequest(http.MethodPost, "/api/assistant/channels/general/cancel", strings.NewReader(`{"clear_queued":true}`)))
	if recCancel.Code != http.StatusOK {
		t.Fatalf("POST cancel failed: %d %s", recCancel.Code, recCancel.Body.String())
	}

	recStream := httptest.NewRecorder()
	h.ServeHTTP(recStream, httptest.NewRequest(http.MethodGet, "/api/assistant/stream", nil))
	if recStream.Code != http.StatusOK || !strings.Contains(recStream.Body.String(), "event: ready") {
		t.Fatalf("GET /api/assistant/stream failed: %d %s", recStream.Code, recStream.Body.String())
	}
}

func TestServerAutoPublishTriggersAndLoopGuard(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	if _, err := repo.UpsertMediaReview(ctx, model.MediaReview{
		ID:        "media-dune",
		Slug:      "dune",
		Title:     "Dune",
		MediaType: "Movie",
		Status:    "queued",
	}); err != nil {
		t.Fatal(err)
	}

	broker := NewSSEBroker()
	sseCh, unsub := broker.Subscribe()
	defer unsub()

	var pubCalls atomic.Int32
	publishedCh := make(chan string, 10)
	autoPub := publish.NewAutoPublisher(publish.AutoPublishConfig{
		Enabled:  true,
		Debounce: 40 * time.Millisecond,
		MaxWait:  120 * time.Millisecond,
		PublishFunc: func(_ context.Context, _ publish.Config) (publish.Outcome, error) {
			pubCalls.Add(1)
			return publish.Outcome{UploadedFiles: 2, Invalidated: true}, nil
		},
		OnStateChange: func(status publish.AutoPublishStatus) {
			b, _ := json.Marshal(status)
			broker.Publish("publish.status", string(b))
		},
		OnPublished: func(_ context.Context, outcome publish.Outcome, trigger string) {
			b, _ := json.Marshal(outcome)
			broker.Publish("site.published", string(b))
			publishedCh <- trigger
		},
	})
	autoPub.Start(ctx)
	defer autoPub.Stop()

	h := NewHandler(Config{
		Repo:          repo,
		Auth:          auth.Config{SessionSecret: "test-secret", DevBypassAuth: true},
		SSEBroker:     broker,
		AutoPublisher: autoPub,
	})

	// 1. GET /api/publish/status returns initial idle state.
	recStatus := httptest.NewRecorder()
	h.ServeHTTP(recStatus, httptest.NewRequest(http.MethodGet, "/api/publish/status", nil))
	if recStatus.Code != http.StatusOK || !strings.Contains(recStatus.Body.String(), `"enabled":true`) || !strings.Contains(recStatus.Body.String(), `"state":"idle"`) {
		t.Fatalf("GET /api/publish/status unexpected: code=%d body=%s", recStatus.Code, recStatus.Body.String())
	}

	// 2. Private draft post create & patch must NOT trigger auto-publish.
	recDraft := httptest.NewRecorder()
	h.ServeHTTP(recDraft, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{"title":"Secret Draft","kind":"article","bodyMdx":"Private","publish":false}`)))
	if recDraft.Code != http.StatusCreated {
		t.Fatalf("POST draft failed: %d %s", recDraft.Code, recDraft.Body.String())
	}
	var draftOut struct {
		Post struct {
			Frontmatter struct {
				ID string `json:"id"`
			} `json:"frontmatter"`
		} `json:"post"`
	}
	if err := json.Unmarshal(recDraft.Body.Bytes(), &draftOut); err != nil {
		t.Fatal(err)
	}
	recDraftPatch := httptest.NewRecorder()
	h.ServeHTTP(recDraftPatch, httptest.NewRequest(http.MethodPatch, "/api/posts/"+draftOut.Post.Frontmatter.ID, strings.NewReader(`{"bodyMdx":"Still private","publish":false}`)))
	if recDraftPatch.Code != http.StatusOK {
		t.Fatalf("PATCH draft failed: %d %s", recDraftPatch.Code, recDraftPatch.Body.String())
	}

	// 3. bigboi.public.published webhook event must NOT trigger auto-publish (loop guard).
	recLoop := httptest.NewRecorder()
	reqLoop := httptest.NewRequest(http.MethodPost, "/internal/fleet-events", strings.NewReader(`{"id":99,"type":"bigboi.public.published","source":"plugin:big-boi","title":"Published Big Boi public site","visibility":"public"}`))
	reqLoop.RemoteAddr = "127.0.0.1:12345"
	reqLoop.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(recLoop, reqLoop)
	if recLoop.Code != http.StatusOK {
		t.Fatalf("POST /internal/fleet-events failed: %d %s", recLoop.Code, recLoop.Body.String())
	}

	time.Sleep(100 * time.Millisecond)
	if pubCalls.Load() != 0 {
		t.Fatalf("expected 0 auto-publishes for private drafts / loop event, got %d", pubCalls.Load())
	}

	// 4. Publishing the post triggers debounced auto-publish and emits publish.status + site.published over SSE.
	recPubPost := httptest.NewRecorder()
	h.ServeHTTP(recPubPost, httptest.NewRequest(http.MethodPatch, "/api/posts/"+draftOut.Post.Frontmatter.ID, strings.NewReader(`{"publish":true}`)))
	if recPubPost.Code != http.StatusOK {
		t.Fatalf("PATCH publish failed: %d %s", recPubPost.Code, recPubPost.Body.String())
	}

	select {
	case trig := <-publishedCh:
		if trig != "post.updated" {
			t.Fatalf("expected trigger post.updated, got %q", trig)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-publish after publishing post")
	}

	var sawPublishStatus, sawSitePublished bool
	deadline := time.After(500 * time.Millisecond)
drainSSE:
	for !sawPublishStatus || !sawSitePublished {
		select {
		case ev := <-sseCh:
			if ev.Type == "publish.status" {
				sawPublishStatus = true
			}
			if ev.Type == "site.published" {
				sawSitePublished = true
			}
		case <-deadline:
			break drainSSE
		}
	}
	if !sawPublishStatus || !sawSitePublished {
		t.Fatalf("expected SSE publish.status (%t) and site.published (%t)", sawPublishStatus, sawSitePublished)
	}

	// 5. Editing Hall of Media triggers debounced auto-publish.
	recMedia := httptest.NewRecorder()
	h.ServeHTTP(recMedia, httptest.NewRequest(http.MethodPatch, "/api/media/media-dune", strings.NewReader(`{"consumed":true,"rating":"9/10"}`)))
	if recMedia.Code != http.StatusOK {
		t.Fatalf("PATCH /api/media failed: %d %s", recMedia.Code, recMedia.Body.String())
	}
	select {
	case trig := <-publishedCh:
		if trig != "media.updated" {
			t.Fatalf("expected trigger media.updated, got %q", trig)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-publish after media edit")
	}
}

func TestObsidianAttachmentSyncDraftEditAndPublishPromotion(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "vault")
	draftsDir := filepath.Join(vaultDir, "Drafts")
	archiveDir := filepath.Join(vaultDir, "Archive")
	attDir := filepath.Join(vaultDir, "Attachments")
	obsDir := filepath.Join(vaultDir, ".obsidian")
	for _, dir := range []string{draftsDir, archiveDir, attDir, obsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(obsDir, "app.json"), []byte(`{"attachmentFolderPath":"Attachments"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var imgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 5, 4))
	img.Set(0, 0, color.RGBA{R: 40, G: 180, B: 220, A: 255})
	if err := png.Encode(&imgBuf, img); err != nil {
		t.Fatal(err)
	}
	imgBytes := imgBuf.Bytes()
	sha12 := store.SHA256Hex(string(imgBytes))[:12]
	if err := os.WriteFile(filepath.Join(attDir, "diagram.png"), imgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	draftPath := filepath.Join(draftsDir, "with-diagram.md")
	if err := os.WriteFile(draftPath, []byte("---\ntitle: Draft With Diagram\n---\n\nLook: ![[diagram.png|Architecture]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var pubCalls atomic.Int32
	publishedCh := make(chan string, 4)
	autoPub := publish.NewAutoPublisher(publish.AutoPublishConfig{
		Enabled:  true,
		Debounce: 25 * time.Millisecond,
		MaxWait:  100 * time.Millisecond,
		PublishFunc: func(_ context.Context, _ publish.Config) (publish.Outcome, error) {
			pubCalls.Add(1)
			return publish.Outcome{UploadedFiles: 1}, nil
		},
		OnPublished: func(_ context.Context, _ publish.Outcome, trigger string) {
			publishedCh <- trigger
		},
	})
	autoPub.Start(ctx)
	defer autoPub.Stop()

	h := NewHandler(Config{
		Repo:               repo,
		Auth:               auth.Config{SessionSecret: "test-secret", DevBypassAuth: true},
		ObsidianVaultDir:   vaultDir,
		ObsidianDraftsDir:  draftsDir,
		ObsidianArchiveDir: archiveDir,
		MediaDir:           filepath.Join(tmpDir, "media"),
		AutoPublisher:      autoPub,
	})

	// 1. POST /api/obsidian/sync uploads draft attachment privately, rewrites DB body, and does NOT trigger auto-publish.
	recSync := httptest.NewRecorder()
	h.ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/obsidian/sync", nil))
	if recSync.Code != http.StatusOK || !strings.Contains(recSync.Body.String(), `"attachmentsSynced":1`) {
		t.Fatalf("POST /api/obsidian/sync failed: %d %s", recSync.Code, recSync.Body.String())
	}
	time.Sleep(80 * time.Millisecond)
	if pubCalls.Load() != 0 {
		t.Fatalf("expected 0 auto-publishes for private draft attachment sync, got %d", pubCalls.Load())
	}

	post, err := repo.GetPost(ctx, "draft-with-diagram")
	if err != nil || post == nil {
		t.Fatalf("GetPost failed: %+v err=%v", post, err)
	}
	if !strings.Contains(post.Body, "![Architecture](asset://obs-"+sha12+")") {
		t.Fatalf("expected DB post.Body rewritten to asset://obs-%s, got %q", sha12, post.Body)
	}
	art, err := repo.GetArtifactByKey(ctx, "asset://obs-"+sha12)
	if err != nil || art == nil || art.Visibility != "private" {
		t.Fatalf("expected private artifact before publish, got %+v err=%v", art, err)
	}

	// 2. PATCH /api/posts/{id} draft edit keeps ![[diagram.png|Architecture]] on disk and asset://obs- in DB.
	patchDraftPayload, _ := json.Marshal(map[string]any{
		"bodyMdx": post.Body + "\n\nMore notes.",
		"publish": false,
	})
	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/posts/"+post.ID, bytes.NewReader(patchDraftPayload)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH draft failed: %d %s", recPatch.Code, recPatch.Body.String())
	}
	diskAfterPatch, err := os.ReadFile(draftPath)
	if err != nil || !strings.Contains(string(diskAfterPatch), "![[diagram.png|Architecture]]") || strings.Contains(string(diskAfterPatch), "asset://obs-") {
		t.Fatalf("expected disk draft to preserve ![[...]], got:\n%s (err=%v)", string(diskAfterPatch), err)
	}

	// 3. PATCH /api/posts/{id} publish graduates draft, promotes artifact to public, and triggers auto-publish.
	recPub := httptest.NewRecorder()
	h.ServeHTTP(recPub, httptest.NewRequest(http.MethodPatch, "/api/posts/"+post.ID, strings.NewReader(`{"publish":true}`)))
	if recPub.Code != http.StatusOK {
		t.Fatalf("PATCH publish failed: %d %s", recPub.Code, recPub.Body.String())
	}
	artPub, err := repo.GetArtifactByKey(ctx, "asset://obs-"+sha12)
	if err != nil || artPub == nil || artPub.Visibility != "public" || !strings.HasPrefix(artPub.StorageKey, "public/media/uploads/") {
		t.Fatalf("expected promoted public artifact, got %+v err=%v", artPub, err)
	}
	if _, err := os.Stat(filepath.Join(archiveDir, "with-diagram.md")); err != nil {
		t.Fatalf("expected archived draft file, err=%v", err)
	}
	select {
	case <-publishedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-publish after graduating post")
	}
}

type stubTokenVerifier struct {
	user auth.SessionUser
	err  error
}

func (s stubTokenVerifier) VerifyIDToken(_ context.Context, _ string) (auth.SessionUser, error) {
	return s.user, s.err
}

func TestStudioTabPathsServeSPAFallback(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		StudioFS: fstest.MapFS{
			"index.html":    &fstest.MapFile{Data: []byte("<html><body>Studio SPA</body></html>")},
			"assets/app.js": &fstest.MapFile{Data: []byte("console.log('studio');")},
		},
	})

	tabPaths := []string{
		"/posts",
		"/media",
		"/gallery",
		"/portfolio",
		"/resumes",
		"/references",
		"/events",
		"/interest",
		"/vault",
		"/vault/",
	}
	for _, p := range tabPaths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", p, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("GET %s expected text/html Content-Type, got %q", p, ct)
		}
		if !strings.Contains(rec.Body.String(), "Studio SPA") {
			t.Fatalf("GET %s expected index.html body, got %q", p, rec.Body.String())
		}
	}

	recAsset := httptest.NewRecorder()
	h.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if recAsset.Code != http.StatusOK || !strings.Contains(recAsset.Body.String(), "console.log('studio');") {
		t.Fatalf("GET /assets/app.js unexpected response: code=%d body=%q", recAsset.Code, recAsset.Body.String())
	}
}

func TestAuthLoginPreservesSafeNextPath(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	devHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html></html>")},
		},
	})

	recValid := httptest.NewRecorder()
	devHandler.ServeHTTP(recValid, httptest.NewRequest(http.MethodGet, "/auth/login?next="+url.QueryEscape("/vault"), nil))
	if recValid.Code != http.StatusFound || recValid.Header().Get("Location") != "/vault" {
		t.Fatalf("expected 302 to /vault, got %d %q", recValid.Code, recValid.Header().Get("Location"))
	}

	unsafeTargets := []string{
		"https://evil.com",
		"//evil.com",
		`/\evil.com`,
		"/auth/logout",
		"/api/posts",
	}
	for _, unsafeNext := range unsafeTargets {
		recUnsafe := httptest.NewRecorder()
		devHandler.ServeHTTP(recUnsafe, httptest.NewRequest(http.MethodGet, "/auth/login?next="+url.QueryEscape(unsafeNext), nil))
		if recUnsafe.Code != http.StatusFound || recUnsafe.Header().Get("Location") != "/" {
			t.Fatalf("next=%q expected sanitized redirect to /, got %d %q", unsafeNext, recUnsafe.Code, recUnsafe.Header().Get("Location"))
		}
	}

	oidcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oidc/token" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id_token":"mock-id-token"}`))
	}))
	defer oidcSrv.Close()

	oidcHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			IssuerURL:     oidcSrv.URL,
			ClientID:      "client-123",
			RedirectURI:   "https://bigboi.fleet.datbdo.com/auth/callback",
			SessionSecret: "test-secret",
			HTTPClient:    oidcSrv.Client(),
		},
		TokenVerifier: stubTokenVerifier{
			user: auth.SessionUser{
				Sub:   "user-1",
				Email: "user@example.com",
				Name:  "Sample User",
				Exp:   time.Now().Add(time.Hour).Unix(),
			},
		},
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html></html>")},
		},
	})

	recLogin := httptest.NewRecorder()
	oidcHandler.ServeHTTP(recLogin, httptest.NewRequest(http.MethodGet, "/auth/login?next="+url.QueryEscape("/resumes"), nil))
	if recLogin.Code != http.StatusFound {
		t.Fatalf("expected OIDC login 302, got %d", recLogin.Code)
	}
	loc, err := url.Parse(recLogin.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse authorize redirect: %v", err)
	}
	state := loc.Query().Get("state")
	if state == "" {
		t.Fatal("missing OIDC state in authorize URL")
	}
	cookies := recLogin.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected %s cookie from /auth/login", auth.PKCECookieName)
	}

	cbReq := httptest.NewRequest(http.MethodGet, "/auth/callback?code=code-1&state="+url.QueryEscape(state), nil)
	for _, c := range cookies {
		cbReq.AddCookie(c)
	}
	recCB := httptest.NewRecorder()
	oidcHandler.ServeHTTP(recCB, cbReq)
	if recCB.Code != http.StatusFound || recCB.Header().Get("Location") != "/resumes" {
		t.Fatalf("expected OIDC callback 302 to /resumes, got %d %q", recCB.Code, recCB.Header().Get("Location"))
	}
}

func TestReferencesReworkCORSAndEnrich(t *testing.T) {
	pageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Go Reference</title><meta name="description" content="Helpful Go guide." /><meta name="keywords" content="golang" /></head><body><p>Go reference content.</p></body></html>`))
	}))
	defer pageSrv.Close()

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		PublicSiteOrigin: "https://example.com",
		HTTPClient:       pageSrv.Client(),
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html></html>")},
		},
	})

	// 1. OPTIONS /api/references returns CORS credentials + Private Network Access headers.
	optReq := httptest.NewRequest(http.MethodOptions, "/api/references", nil)
	optReq.Header.Set("Origin", "https://reference.example.com")
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on OPTIONS /api/references, got %d", optRec.Code)
	}
	if optRec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("expected Access-Control-Allow-Credentials=true, got %q", optRec.Header().Get("Access-Control-Allow-Credentials"))
	}
	if optRec.Header().Get("Access-Control-Allow-Origin") != "https://reference.example.com" {
		t.Fatalf("expected reflected origin, got %q", optRec.Header().Get("Access-Control-Allow-Origin"))
	}

	// 2. POST /api/references scrapes metadata, auto-tags, and deduplicates repeat URLs.
	postBody1 := `{"url":"` + pageSrv.URL + `/guide?utm_source=test","source":"share-target"}`
	postReq1 := httptest.NewRequest(http.MethodPost, "/api/references", strings.NewReader(postBody1))
	postReq1.Header.Set("Origin", "https://example.com")
	postRec1 := httptest.NewRecorder()
	h.ServeHTTP(postRec1, postReq1)
	if postRec1.Code != http.StatusCreated {
		t.Fatalf("expected 201 on first POST /api/references, got %d body=%s", postRec1.Code, postRec1.Body.String())
	}
	if postRec1.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("expected CORS credentials on POST /api/references")
	}
	var res1 struct {
		Created   bool                  `json:"created"`
		Reference model.StudioReference `json:"reference"`
	}
	if err := json.Unmarshal(postRec1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("decode first POST response: %v", err)
	}
	if !res1.Created || res1.Reference.Title != "Go Reference" || len(res1.Reference.Tags) == 0 || res1.Reference.Tags[0] != "dev.go" {
		t.Fatalf("unexpected scraped/auto-tagged reference: %+v", res1)
	}

	postBody2 := `{"url":"` + pageSrv.URL + `/guide","note":"Added note","visibility":"public"}`
	postReq2 := httptest.NewRequest(http.MethodPost, "/api/references", strings.NewReader(postBody2))
	postRec2 := httptest.NewRecorder()
	h.ServeHTTP(postRec2, postReq2)
	if postRec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on duplicate URL POST /api/references, got %d body=%s", postRec2.Code, postRec2.Body.String())
	}
	var res2 struct {
		Created   bool                  `json:"created"`
		Reference model.StudioReference `json:"reference"`
	}
	if err := json.Unmarshal(postRec2.Body.Bytes(), &res2); err != nil {
		t.Fatalf("decode duplicate POST response: %v", err)
	}
	if res2.Created || res2.Reference.ID != res1.Reference.ID || res2.Reference.Visibility != "public" || res2.Reference.Note != "Added note" {
		t.Fatalf("expected deduped merged reference, got %+v", res2)
	}

	// 3. Seed an untagged reference and run batch enrich-untagged + per-item enrich + DELETE.
	if _, err := repo.UpsertReference(context.Background(), model.Reference{
		ID:         "ref-untagged-1",
		URL:        pageSrv.URL + "/another",
		Title:      pageSrv.URL + "/another",
		Source:     "studio",
		ReadState:  "unread",
		Visibility: "private",
		CreatedAt:  "2026-12-11T10:00:00Z",
		UpdatedAt:  "2026-12-11T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	batchRec := httptest.NewRecorder()
	h.ServeHTTP(batchRec, httptest.NewRequest(http.MethodPost, "/api/references/enrich-untagged", nil))
	if batchRec.Code != http.StatusOK || !strings.Contains(batchRec.Body.String(), `"updated":1`) {
		t.Fatalf("unexpected enrich-untagged response: code=%d body=%s", batchRec.Code, batchRec.Body.String())
	}

	oneRec := httptest.NewRecorder()
	h.ServeHTTP(oneRec, httptest.NewRequest(http.MethodPost, "/api/references/"+res1.Reference.ID+"/enrich", nil))
	if oneRec.Code != http.StatusOK {
		t.Fatalf("unexpected single enrich response: code=%d body=%s", oneRec.Code, oneRec.Body.String())
	}

	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, httptest.NewRequest(http.MethodDelete, "/api/references/"+res1.Reference.ID, nil))
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE /api/references/{id}, got %d body=%s", delRec.Code, delRec.Body.String())
	}
	gotDeleted, err := repo.GetReference(context.Background(), res1.Reference.ID)
	if err != nil || gotDeleted != nil {
		t.Fatalf("expected deleted reference removed, got %+v err=%v", gotDeleted, err)
	}
}

type nonceCheckingVerifier struct {
	user          auth.SessionUser
	expectedNonce string
}

func (v nonceCheckingVerifier) VerifyIDToken(_ context.Context, _ string) (auth.SessionUser, error) {
	return v.user, nil
}

func (v nonceCheckingVerifier) VerifyIDTokenWithNonce(_ context.Context, _ string, expectedNonce string) (auth.SessionUser, error) {
	if v.expectedNonce != expectedNonce {
		return auth.SessionUser{}, os.ErrPermission
	}
	return v.user, nil
}

func TestRequireLocalOrAuthCSRFAndContentType(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	const secret = "session-secret-0123456789"
	const webhookSecret = "hook-secret-abcdef"
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: secret,
			DevBypassAuth: false,
		},
		IngestWebhookSecret: webhookSecret,
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html></html>")},
		},
	})

	routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"ping"}`},
		{http.MethodPost, "/internal/fleet-events", `{"id":1,"type":"test.ev","source":"test","title":"t"}`},
		{http.MethodPost, "/internal/config-reload", `{}`},
		{http.MethodGet, "/internal/pull/bluesky", ""},
		{http.MethodGet, "/internal/pull/x", ""},
	}

	// 1. Non-loopback without auth is rejected, and forwarding headers negate loopback.
	for _, rt := range routes {
		reqRemote := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		reqRemote.RemoteAddr = "203.0.113.5:5555"
		reqRemote.Header.Set("Content-Type", "application/json")
		recRemote := httptest.NewRecorder()
		h.ServeHTTP(recRemote, reqRemote)
		if recRemote.Code != http.StatusUnauthorized && recRemote.Code != http.StatusForbidden {
			t.Fatalf("%s %s non-loopback expected 401/403, got %d", rt.method, rt.path, recRemote.Code)
		}

		for _, fwdHdr := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded"} {
			reqFwd := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
			reqFwd.RemoteAddr = "127.0.0.1:5555"
			reqFwd.Header.Set("Content-Type", "application/json")
			reqFwd.Header.Set(fwdHdr, "10.0.0.2")
			recFwd := httptest.NewRecorder()
			h.ServeHTTP(recFwd, reqFwd)
			if recFwd.Code != http.StatusUnauthorized && recFwd.Code != http.StatusForbidden {
				t.Fatalf("%s %s with %s expected 401/403, got %d", rt.method, rt.path, fwdHdr, recFwd.Code)
			}
		}

		// Wrong bearer token rejected.
		reqBadTok := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		reqBadTok.RemoteAddr = "203.0.113.5:5555"
		reqBadTok.Header.Set("Content-Type", "application/json")
		reqBadTok.Header.Set("Authorization", "Bearer wrong-secret")
		recBadTok := httptest.NewRecorder()
		h.ServeHTTP(recBadTok, reqBadTok)
		if recBadTok.Code != http.StatusUnauthorized && recBadTok.Code != http.StatusForbidden {
			t.Fatalf("%s %s wrong bearer expected 401/403, got %d", rt.method, rt.path, recBadTok.Code)
		}
	}

	// 2. Direct IPv4/IPv6 loopback, valid Bearer webhook secret, and Pocket ID session cookie succeed.
	for _, remote := range []string{"127.0.0.1:1234", "[::1]:1234"} {
		reqMCP := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		reqMCP.RemoteAddr = remote
		reqMCP.Header.Set("Content-Type", "application/json")
		recMCP := httptest.NewRecorder()
		h.ServeHTTP(recMCP, reqMCP)
		if recMCP.Code != http.StatusOK {
			t.Fatalf("POST /mcp from %s expected 200, got %d %s", remote, recMCP.Code, recMCP.Body.String())
		}
	}

	reqBearer := httptest.NewRequest(http.MethodPost, "/internal/fleet-events", strings.NewReader(`{"id":1,"type":"test.ev","source":"test","title":"t"}`))
	reqBearer.RemoteAddr = "203.0.113.5:5555"
	reqBearer.Header.Set("Content-Type", "application/json")
	reqBearer.Header.Set("Authorization", "Bearer "+webhookSecret)
	recBearer := httptest.NewRecorder()
	h.ServeHTTP(recBearer, reqBearer)
	if recBearer.Code != http.StatusOK {
		t.Fatalf("POST /internal/fleet-events with bearer expected 200, got %d %s", recBearer.Code, recBearer.Body.String())
	}

	signed, err := auth.SignSessionCookie(auth.SessionUser{
		Sub:   "user-1",
		Email: "user@example.com",
		Exp:   time.Now().Add(time.Hour).Unix(),
	}, secret)
	if err != nil {
		t.Fatal(err)
	}
	reqCookie := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	reqCookie.RemoteAddr = "203.0.113.5:5555"
	reqCookie.Header.Set("Content-Type", "application/json")
	reqCookie.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: signed})
	recCookie := httptest.NewRecorder()
	h.ServeHTTP(recCookie, reqCookie)
	if recCookie.Code != http.StatusOK {
		t.Fatalf("POST /mcp with session cookie expected 200, got %d %s", recCookie.Code, recCookie.Body.String())
	}

	// 3. CSRF checks reject cross-origin Origin on /mcp, /internal/fleet-events, /auth/logout, and /api/*.
	csrfTargets := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"ping"}`},
		{http.MethodPost, "/internal/fleet-events", `{"id":1,"type":"t","source":"s","title":"t"}`},
		{http.MethodPost, "/auth/logout", ""},
		{http.MethodPost, "/api/posts", `{"title":"x","bodyMdx":"y"}`},
		{http.MethodPost, "/api/references", `{"url":"https://example.com"}`},
	}
	for _, ct := range csrfTargets {
		reqEvil := httptest.NewRequest(ct.method, ct.path, strings.NewReader(ct.body))
		reqEvil.RemoteAddr = "127.0.0.1:1234"
		reqEvil.Host = "bigboi.fleet.datbdo.com"
		reqEvil.Header.Set("Origin", "https://evil.com")
		reqEvil.Header.Set("Content-Type", "application/json")
		reqEvil.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: signed})
		recEvil := httptest.NewRecorder()
		h.ServeHTTP(recEvil, reqEvil)
		if recEvil.Code != http.StatusForbidden {
			t.Fatalf("%s %s cross-origin evil expected 403, got %d", ct.method, ct.path, recEvil.Code)
		}
	}

	// Same-origin Studio host passes CSRF.
	reqSameOrigin := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	reqSameOrigin.Host = "bigboi.fleet.datbdo.com"
	reqSameOrigin.Header.Set("Origin", "https://bigboi.fleet.datbdo.com")
	recSameOrigin := httptest.NewRecorder()
	h.ServeHTTP(recSameOrigin, reqSameOrigin)
	if recSameOrigin.Code != http.StatusOK {
		t.Fatalf("same-origin logout expected 200, got %d", recSameOrigin.Code)
	}

	// 4. Content-Type enforcement on POST /mcp and POST /internal/fleet-events.
	for _, p := range []string{"/mcp", "/internal/fleet-events"} {
		reqText := httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{}`))
		reqText.RemoteAddr = "127.0.0.1:1234"
		reqText.Header.Set("Content-Type", "text/plain")
		recText := httptest.NewRecorder()
		h.ServeHTTP(recText, reqText)
		if recText.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("POST %s text/plain expected 415, got %d", p, recText.Code)
		}
	}
}

func TestCookieSecurePKCECleanupNonceAllowlistAndMeshCORS(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	oidcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id_token":"mock-id-token"}`))
	}))
	defer oidcSrv.Close()

	// 1. Prod handler sets Secure=true on cookies, verifies nonce, enforces allowlist, and clears PKCE cookie on error.
	prodHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			IssuerURL:     oidcSrv.URL,
			ClientID:      "client-123",
			RedirectURI:   "https://bigboi.fleet.datbdo.com/auth/callback",
			SessionSecret: "prod-secret",
			AllowedEmails: []string{"allowed@example.com"},
			HTTPClient:    oidcSrv.Client(),
		},
		TokenVerifier: nonceCheckingVerifier{
			expectedNonce: "wrong-nonce-never-matches",
			user: auth.SessionUser{
				Sub:   "u1",
				Email: "allowed@example.com",
				Exp:   time.Now().Add(time.Hour).Unix(),
			},
		},
	})

	recLogin := httptest.NewRecorder()
	prodHandler.ServeHTTP(recLogin, httptest.NewRequest(http.MethodGet, "/auth/login?next=/vault", nil))
	if recLogin.Code != http.StatusFound {
		t.Fatalf("login expected 302, got %d", recLogin.Code)
	}
	loc, _ := url.Parse(recLogin.Header().Get("Location"))
	state := loc.Query().Get("state")
	nonce := loc.Query().Get("nonce")
	if state == "" || nonce == "" {
		t.Fatalf("expected both state and nonce in authorize URL: %s", loc.String())
	}
	var pkceCookie *http.Cookie
	for _, c := range recLogin.Result().Cookies() {
		if c.Name == auth.PKCECookieName {
			pkceCookie = c
		}
	}
	if pkceCookie == nil || !pkceCookie.Secure {
		t.Fatalf("expected Secure=true on PKCE cookie in prod, got %+v", pkceCookie)
	}

	// Nonce mismatch returns 401 and clears PKCE cookie.
	cbBadNonce := httptest.NewRequest(http.MethodGet, "/auth/callback?code=c1&state="+url.QueryEscape(state), nil)
	cbBadNonce.AddCookie(pkceCookie)
	recBadNonce := httptest.NewRecorder()
	prodHandler.ServeHTTP(recBadNonce, cbBadNonce)
	if recBadNonce.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on nonce mismatch, got %d", recBadNonce.Code)
	}
	var clearedPKCE bool
	for _, c := range recBadNonce.Result().Cookies() {
		if c.Name == auth.PKCECookieName && c.MaxAge < 0 {
			clearedPKCE = true
		}
	}
	if !clearedPKCE {
		t.Fatal("expected PKCE cookie cleared on callback error")
	}

	// Allowlist rejects disallowed user with 403 even when nonce matches.
	disallowedHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			IssuerURL:     oidcSrv.URL,
			ClientID:      "client-123",
			RedirectURI:   "https://bigboi.fleet.datbdo.com/auth/callback",
			SessionSecret: "prod-secret",
			AllowedEmails: []string{"allowed@example.com"},
			HTTPClient:    oidcSrv.Client(),
		},
		TokenVerifier: nonceCheckingVerifier{
			expectedNonce: nonce,
			user: auth.SessionUser{
				Sub:   "u2",
				Email: "intruder@example.com",
				Exp:   time.Now().Add(time.Hour).Unix(),
			},
		},
	})
	cbDisallowed := httptest.NewRequest(http.MethodGet, "/auth/callback?code=c1&state="+url.QueryEscape(state), nil)
	cbDisallowed.AddCookie(pkceCookie)
	recDisallowed := httptest.NewRecorder()
	disallowedHandler.ServeHTTP(recDisallowed, cbDisallowed)
	if recDisallowed.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed user email, got %d", recDisallowed.Code)
	}

	// Logout cookie in prod has Secure=true.
	recLogout := httptest.NewRecorder()
	prodHandler.ServeHTTP(recLogout, httptest.NewRequest(http.MethodPost, "/auth/logout", nil))
	var logoutCookie *http.Cookie
	for _, c := range recLogout.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			logoutCookie = c
		}
	}
	if logoutCookie == nil || !logoutCookie.Secure {
		t.Fatalf("expected Secure=true on logout cookie in prod, got %+v", logoutCookie)
	}

	// 2. Mesh CORS checks in prod vs dev.
	for _, badOrigin := range []string{
		"https://evil.com",
		"https://evil.com/.datbdo.com",
		"http://datbdo.com",
		"http://localhost:5173",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
		req.Header.Set("Origin", badOrigin)
		rec := httptest.NewRecorder()
		prodHandler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("prod CORS should not allow %q, got %q", badOrigin, got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Private-Network"); got != "" {
			t.Fatalf("prod CORS should not set PNA header for %q", badOrigin)
		}
	}

	devHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{DevBypassAuth: true},
	})
	reqDevLocal := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	reqDevLocal.Header.Set("Origin", "http://localhost:5173")
	recDevLocal := httptest.NewRecorder()
	devHandler.ServeHTTP(recDevLocal, reqDevLocal)
	if recDevLocal.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" ||
		recDevLocal.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatalf("expected dev localhost CORS headers, got %+v", recDevLocal.Header())
	}
}

func TestArtifactUploadDoSXSSSharedHashResumePDFSSEAndPublishLock(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	_ = store.SeedLocalStoreIfEmpty(ctx, repo)

	tmpDir := t.TempDir()
	h := NewHandler(Config{
		Repo:     repo,
		Auth:     auth.Config{DevBypassAuth: true},
		MediaDir: filepath.Join(tmpDir, "media"),
		PublishConfig: publish.Config{
			OutDir:   filepath.Join(tmpDir, "out"),
			CacheDir: filepath.Join(tmpDir, "cache"),
		},
	})

	uploadFile := func(filename, contentType string, content []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(content)
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/artifacts", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if contentType != "" {
			req.Header.Set("X-Client-Hint", contentType)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Oversized upload (>25 MiB) returns 413.
	tooBig := bytes.Repeat([]byte("A"), (25<<20)+1024)
	recBig := uploadFile("big.png", "", tooBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >25 MiB upload, got %d %s", recBig.Code, recBig.Body.String())
	}

	// 2. HTML / JS upload rejected.
	for _, bad := range []struct {
		name string
		data string
	}{
		{"evil.html", "<html><script>alert(1)</script></html>"},
		{"evil.js", "alert(1)"},
		{"spoof.png", "<html><body><script>alert(1)</script></body></html>"},
	} {
		recBad := uploadFile(bad.name, "", []byte(bad.data))
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for dangerous upload %s, got %d %s", bad.name, recBad.Code, recBad.Body.String())
		}
	}

	// 3. SVG upload is served with nosniff + sandbox + attachment.
	recSVG := uploadFile("diagram.svg", "", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="10"/></svg>`))
	if recSVG.Code != http.StatusCreated {
		t.Fatalf("SVG upload failed: %d %s", recSVG.Code, recSVG.Body.String())
	}
	var svgResp struct {
		Artifact model.Artifact `json:"artifact"`
	}
	_ = json.Unmarshal(recSVG.Body.Bytes(), &svgResp)
	recSVGFile := httptest.NewRecorder()
	h.ServeHTTP(recSVGFile, httptest.NewRequest(http.MethodGet, "/api/artifacts/"+svgResp.Artifact.ID+"/file", nil))
	if recSVGFile.Code != http.StatusOK {
		t.Fatalf("GET SVG file failed: %d", recSVGFile.Code)
	}
	if recSVGFile.Header().Get("X-Content-Type-Options") != "nosniff" ||
		recSVGFile.Header().Get("Content-Security-Policy") != "sandbox" ||
		recSVGFile.Header().Get("Content-Disposition") != "attachment" {
		t.Fatalf("missing SVG sandbox headers: %+v", recSVGFile.Header())
	}

	// 4. Shared-hash PNG artifacts: PATCH and DELETE preserve sibling blob.
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()

	rec1 := uploadFile("a.png", "", pngBytes)
	rec2 := uploadFile("b.png", "", pngBytes)
	if rec1.Code != http.StatusCreated || rec2.Code != http.StatusCreated {
		t.Fatalf("PNG uploads failed: %d / %d", rec1.Code, rec2.Code)
	}
	var a1, a2 struct {
		Artifact model.Artifact `json:"artifact"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &a1)
	_ = json.Unmarshal(rec2.Body.Bytes(), &a2)

	// Make a1 public -> a2's private blob must remain intact.
	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/artifacts/"+a1.Artifact.ID, strings.NewReader(`{"visibility":"public"}`)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH shared artifact failed: %d %s", recPatch.Code, recPatch.Body.String())
	}
	recA2File := httptest.NewRecorder()
	h.ServeHTTP(recA2File, httptest.NewRequest(http.MethodGet, "/api/artifacts/"+a2.Artifact.ID+"/file", nil))
	if recA2File.Code != http.StatusOK || recA2File.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected sibling a2 file still readable with nosniff, got %d %+v", recA2File.Code, recA2File.Header())
	}
	if recA2File.Header().Get("Content-Security-Policy") != "" {
		t.Fatalf("expected PNG not to have sandbox CSP, got %q", recA2File.Header().Get("Content-Security-Policy"))
	}

	// Create a third artifact sharing a2's private key and delete one -> blob stays.
	rec3 := uploadFile("c.png", "", pngBytes)
	var a3 struct {
		Artifact model.Artifact `json:"artifact"`
	}
	_ = json.Unmarshal(rec3.Body.Bytes(), &a3)
	recDel2 := httptest.NewRecorder()
	h.ServeHTTP(recDel2, httptest.NewRequest(http.MethodDelete, "/api/artifacts/"+a2.Artifact.ID, nil))
	if recDel2.Code != http.StatusOK {
		t.Fatalf("DELETE a2 failed: %d", recDel2.Code)
	}
	recA3File := httptest.NewRecorder()
	h.ServeHTTP(recA3File, httptest.NewRequest(http.MethodGet, "/api/artifacts/"+a3.Artifact.ID+"/file", nil))
	if recA3File.Code != http.StatusOK {
		t.Fatalf("expected a3 file preserved after deleting sibling a2, got %d", recA3File.Code)
	}

	// 5. Resume PDF Content-Disposition sanitizes malicious Slug.
	if _, err := repo.UpsertResumeVariant(ctx, model.ResumeVariant{
		ID:         "rv-slug-evil",
		Slug:       "bad\"\r\nX-Injected: yes",
		Name:       "Bad Slug",
		Visibility: "private",
		CreatedAt:  "2026-12-11T00:00:00Z",
		UpdatedAt:  "2026-12-11T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	recPDF := httptest.NewRecorder()
	h.ServeHTTP(recPDF, httptest.NewRequest(http.MethodGet, "/api/resumes/rv-slug-evil/pdf", nil))
	if recPDF.Code != http.StatusOK {
		t.Fatalf("GET resume PDF failed: %d %s", recPDF.Code, recPDF.Body.String())
	}
	cd := recPDF.Header().Get("Content-Disposition")
	if strings.ContainsAny(cd, "\r\n") || !strings.HasPrefix(cd, "inline; filename=") {
		t.Fatalf("unsafe Content-Disposition header: %q", cd)
	}

	// 6. SSEBroker double unsubscribe does not panic.
	broker := NewSSEBroker()
	_, unsub := broker.Subscribe()
	unsub()
	unsub()

	// 7. Concurrent POST /api/publish serializes safely under -race.
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recPub := httptest.NewRecorder()
			h.ServeHTTP(recPub, httptest.NewRequest(http.MethodPost, "/api/publish", nil))
			if recPub.Code != http.StatusOK {
				t.Errorf("POST /api/publish failed: %d %s", recPub.Code, recPub.Body.String())
			}
		}()
	}
	wg.Wait()
}

func TestSiteConfigHotUpdatesPingAndCORS(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	tmpDir := t.TempDir()
	cfgStore := vault.NewLocalConfigStore(filepath.Join(tmpDir, "plugin-config.json"))
	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:   cfgStore,
		DataDir: tmpDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		VaultManager:        mgr,
		DataDir:             tmpDir,
		MediaDir:            filepath.Join(tmpDir, "media"),
		DetectedFleetDomain: "fleet.alice.dev",
		StudioURL:           "https://bigboi.fleet.alice.dev",
		FleetUIURL:          "https://fleet.alice.dev",
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html><body>Studio</body></html>")},
		},
	})

	// Initial GET /api/config/site reflects auto-detected Fleet domain and callbacks.
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/config/site", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/config/site failed: %d %s", recGet.Code, recGet.Body.String())
	}
	var getOut struct {
		Effective struct {
			StudioURL string `json:"studioUrl"`
			FleetURL  string `json:"fleetUrl"`
		} `json:"effective"`
		DetectedFleetDomain string `json:"detectedFleetDomain"`
		OAuthCallbacks      struct {
			PocketIDRedirectURI string `json:"pocketIdRedirectUri"`
		} `json:"oauthCallbacks"`
	}
	if err := json.Unmarshal(recGet.Body.Bytes(), &getOut); err != nil {
		t.Fatal(err)
	}
	if getOut.DetectedFleetDomain != "fleet.alice.dev" ||
		getOut.Effective.StudioURL != "https://bigboi.fleet.alice.dev" ||
		getOut.OAuthCallbacks.PocketIDRedirectURI != "https://bigboi.fleet.alice.dev/auth/callback" {
		t.Fatalf("unexpected initial GET /api/config/site: %+v", getOut)
	}

	// PUT /api/config/site updates publicOrigin and CORS without restart.
	body := `{"ownerName":"Alice Example","siteTitle":"Alice Site","publicOrigin":"https://alice.example.com","enableSubdomainRouting":true}`
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, "/api/config/site", strings.NewReader(body)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT /api/config/site failed: %d %s", recPut.Code, recPut.Body.String())
	}

	// /api/ping now allows https://blogs.alice.example.com and returns updated publicOrigin.
	reqPing := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	reqPing.Header.Set("Origin", "https://blogs.alice.example.com")
	recPing := httptest.NewRecorder()
	h.ServeHTTP(recPing, reqPing)
	if recPing.Code != http.StatusOK || recPing.Header().Get("Access-Control-Allow-Origin") != "https://blogs.alice.example.com" {
		t.Fatalf("expected updated CORS origin, got code=%d acao=%q", recPing.Code, recPing.Header().Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(recPing.Body.String(), `"publicOrigin":"https://alice.example.com"`) {
		t.Fatalf("expected publicOrigin in /api/ping, got %s", recPing.Body.String())
	}
	_ = ctx
}
