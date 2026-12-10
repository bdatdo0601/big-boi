package publish

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type fakeS3API struct {
	mu      sync.Mutex
	objects map[string][]byte
	puts    []string
	deletes []string
}

func (f *fakeS3API) ListObjectsV2(_ context.Context, _ *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var contents []s3types.Object
	for k, v := range f.objects {
		sum := md5.Sum(v)
		etag := `"` + hex.EncodeToString(sum[:]) + `"`
		contents = append(contents, s3types.Object{
			Key:  aws.String(k),
			ETag: aws.String(etag),
		})
	}
	isTrunc := false
	return &s3.ListObjectsV2Output{Contents: contents, IsTruncated: &isTrunc}, nil
}

func (f *fakeS3API) GetObject(_ context.Context, params *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.mu.Lock()
	data, ok := f.objects[*params.Key]
	f.mu.Unlock()
	if !ok {
		return nil, &s3types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func (f *fakeS3API) PutObject(_ context.Context, params *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	b, _ := io.ReadAll(params.Body)
	f.mu.Lock()
	f.objects[*params.Key] = b
	f.puts = append(f.puts, *params.Key)
	f.mu.Unlock()
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeS3API) DeleteObject(_ context.Context, params *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	f.mu.Lock()
	delete(f.objects, *params.Key)
	f.deletes = append(f.deletes, *params.Key)
	f.mu.Unlock()
	return &s3.DeleteObjectOutput{}, nil
}

type fakeCF struct {
	paths [][]string
}

func (f *fakeCF) Invalidate(_ context.Context, _ string, paths []string) error {
	f.paths = append(f.paths, paths)
	return nil
}

type fakeFleetEmitter struct {
	mu     sync.Mutex
	events []FleetEventEnvelope
}

func (f *fakeFleetEmitter) Emit(_ context.Context, evt FleetEventEnvelope) error {
	f.mu.Lock()
	f.events = append(f.events, evt)
	f.mu.Unlock()
	return nil
}

func TestS3DiffSyncSkipsUnchangedAndDeletesStaleManagedOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>Hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifestBytes, _ := json.Marshal(siteKeysManifest{Keys: []string{"index.html", "stale.html", "assets/legacy/PHOTO_UPLOAD/paintball.jpeg"}})
	fake := &fakeS3API{
		objects: map[string][]byte{
			"index.html":                                 []byte("<h1>Hi</h1>"),
			"stale.html":                                 []byte("old"),
			"images/legacy-pic.jpg":                      []byte("keep-me"),
			"assets/legacy/PHOTO_UPLOAD/paintball.jpeg": []byte("keep-legacy-gallery"),
			s3SiteManifestKey:                            manifestBytes,
		},
	}

	client := &AWSS3SyncClient{Client: fake}
	res, err := client.SyncDirectory(ctx, dir, "bucket")
	if err != nil {
		t.Fatalf("SyncDirectory: %v", err)
	}
	if res.SkippedFiles != 1 || res.UploadedFiles != 1 || res.DeletedFiles != 1 {
		t.Fatalf("unexpected sync counts: %+v", res)
	}
	if _, ok := fake.objects["images/legacy-pic.jpg"]; !ok {
		t.Fatal("legacy unmanaged image was unexpectedly deleted")
	}
	if _, ok := fake.objects["assets/legacy/PHOTO_UPLOAD/paintball.jpeg"]; !ok {
		t.Fatal("legacy gallery image under assets/legacy/ was unexpectedly deleted")
	}
	if _, ok := fake.objects["stale.html"]; ok {
		t.Fatal("stale managed file was not deleted")
	}
}

func TestPublishSiteEndToEnd(t *testing.T) {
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

	fake := &fakeS3API{objects: map[string][]byte{}}
	cf := &fakeCF{}
	emitter := &fakeFleetEmitter{}
	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")

	outcome, err := PublishSite(ctx, Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     "test-bucket",
		DistributionID: "DIST123",
		S3Sync:         &AWSS3SyncClient{Client: fake},
		CloudFront:     cf,
		FleetEmitter:   emitter,
		Now:            time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite: %v", err)
	}
	if outcome.UploadedFiles == 0 || !outcome.Invalidated || len(cf.paths) != 1 || len(emitter.events) != 1 {
		t.Fatalf("unexpected publish outcome: %+v cf=%+v emitted=%d", outcome, cf.paths, len(emitter.events))
	}

	// Second publish with no content changes (only a later timestamp) should upload 0 files and skip invalidation and Fleet emission.
	outcome2, err := PublishSite(ctx, Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     "test-bucket",
		DistributionID: "DIST123",
		S3Sync:         &AWSS3SyncClient{Client: fake},
		CloudFront:     cf,
		FleetEmitter:   emitter,
		Now:            time.Date(2026, 12, 9, 12, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #2: %v", err)
	}
	if outcome2.UploadedFiles != 0 || outcome2.Invalidated || len(cf.paths) != 1 || len(emitter.events) != 1 {
		t.Fatalf("expected zero-upload no-op on PublishSite #2, got %+v cf=%+v emitted=%d", outcome2, cf.paths, len(emitter.events))
	}
}

func TestProjectFleetEventAllowlist(t *testing.T) {
	if got := ProjectFleetEvent(RawFleetBusEvent{ID: 1, Type: "github.pr.merged", Repo: "other/private", Title: "secret"}); got != nil {
		t.Fatalf("expected unconfigured PR event to stay private under strict opt-in, got %+v", got)
	}
	if got := ProjectFleetEvent(RawFleetBusEvent{ID: 2, Type: "github.pr.merged", Repo: "bdatdo0601/big-boi", Title: "Cutover PR"}); got != nil {
		t.Fatalf("expected unmatched PR event without explicit rule to stay private under strict opt-in, got %+v", got)
	}
}

func TestPublishSitePromotesPrivateReferencedArtifacts(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	mediaStore := media.NewLocalObjectStore(filepath.Join(t.TempDir(), "media"))
	rawImg := []byte("fake-png-payload")
	sha := store.SHA256Hex(string(rawImg))
	stored, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryUploads,
		Visibility:  "private",
		SHA256:      sha,
		Ext:         ".png",
		ContentType: "image/png",
		Data:        rawImg,
	})
	if err != nil {
		t.Fatal(err)
	}
	artKey := "asset://obs-" + sha[:12]
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "obs-" + sha[:12],
		AssetKey:   artKey,
		Kind:       "image",
		Title:      "chart.png",
		MimeType:   "image/png",
		FilePath:   stored.LocalPath,
		StorageKey: stored.StorageKey,
		SHA256:     "sha256:" + sha,
		Visibility: "private",
		CreatedAt:  "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:          "post-pub-art",
		Slug:        "post-pub-art",
		Title:       "Published With Private Artifact",
		Kind:        "article",
		Source:      "obsidian",
		Status:      "published",
		Published:   true,
		Body:        "Chart: ![Chart](" + artKey + ")",
		PublishedAt: "2026-12-10T12:00:00Z",
		UpdatedAt:   "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if _, err := PublishSite(ctx, Config{
		Repo:       repo,
		OutDir:     outDir,
		CacheDir:   cacheDir,
		MediaStore: mediaStore,
		Now:        time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("PublishSite: %v", err)
	}

	promotedArt, err := repo.GetArtifactByKey(ctx, artKey)
	if err != nil || promotedArt == nil || promotedArt.Visibility != "public" || !strings.HasPrefix(promotedArt.StorageKey, "public/media/uploads/") {
		t.Fatalf("expected artifact promoted to public by PublishSite, got %+v err=%v", promotedArt, err)
	}

	postHTML, err := os.ReadFile(filepath.Join(outDir, "blogs/post-pub-art/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(postHTML), artKey) || !strings.Contains(string(postHTML), "/assets/"+sha+".png") {
		t.Fatalf("expected promoted asset URL in rendered HTML, got:\n%s", string(postHTML))
	}
}

func TestPublishSiteSkipsInvalidationWhenBuildVersionChangesWithoutOutputDiff(t *testing.T) {
	origBuildVersion := render.BuildVersion
	t.Cleanup(func() {
		render.BuildVersion = origBuildVersion
	})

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

	fake := &fakeS3API{objects: map[string][]byte{}}
	cf := &fakeCF{}
	emitter := &fakeFleetEmitter{}
	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")

	render.BuildVersion = "release-1"
	outcome1, err := PublishSite(ctx, Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     "test-bucket",
		DistributionID: "DIST123",
		S3Sync:         &AWSS3SyncClient{Client: fake},
		CloudFront:     cf,
		FleetEmitter:   emitter,
		Now:            time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #1: %v", err)
	}
	if outcome1.UploadedFiles == 0 || !outcome1.Invalidated || len(cf.paths) != 1 || len(emitter.events) != 1 {
		t.Fatalf("unexpected PublishSite #1 outcome: %+v cf=%+v emitted=%d", outcome1, cf.paths, len(emitter.events))
	}

	render.BuildVersion = "release-2"
	outcome2, err := PublishSite(ctx, Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     "test-bucket",
		DistributionID: "DIST123",
		S3Sync:         &AWSS3SyncClient{Client: fake},
		CloudFront:     cf,
		FleetEmitter:   emitter,
		Now:            time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #2: %v", err)
	}
	if outcome2.Build.RenderedFiles == 0 || outcome2.UploadedFiles != 0 || outcome2.Invalidated || len(cf.paths) != 1 || len(emitter.events) != 1 {
		t.Fatalf("expected re-render without upload or invalidation on PublishSite #2, got %+v cf=%+v emitted=%d", outcome2, cf.paths, len(emitter.events))
	}
}
