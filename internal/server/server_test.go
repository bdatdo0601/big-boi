package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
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
	reqPing.Header.Set("Origin", "https://datbdo.com")
	recPing := httptest.NewRecorder()
	h.ServeHTTP(recPing, reqPing)
	if recPing.Code != http.StatusOK || recPing.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatalf("unexpected ping response: code=%d headers=%+v", recPing.Code, recPing.Header())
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
	if recLegacyFile.Code != http.StatusFound || recLegacyFile.Header().Get("Location") != "https://datbdo.com/assets/legacy/PHOTO_UPLOAD/paintball.jpeg" {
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
