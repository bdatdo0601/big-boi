package publish

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	"github.com/bdatdo0601/big-boi/internal/render/templates"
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
			"index.html":            []byte("<h1>Hi</h1>"),
			"stale.html":            []byte("old"),
			"images/legacy-pic.jpg": []byte("keep-me"),
			"assets/legacy/PHOTO_UPLOAD/paintball.jpeg": []byte("keep-legacy-gallery"),
			s3SiteManifestKey: manifestBytes,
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

type fakeAppSyncPublisher struct {
	mu       sync.Mutex
	channels []string
	events   []any
}

func (f *fakeAppSyncPublisher) Publish(_ context.Context, channel string, payload any) error {
	f.mu.Lock()
	f.channels = append(f.channels, channel)
	f.events = append(f.events, payload)
	f.mu.Unlock()
	return nil
}

func TestPublishSiteSuppressesBackgroundSyncFleetEventsAndEnrichesTrigger(t *testing.T) {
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

	if _, err := repo.SaveInterestConfig(ctx, model.InterestConfig{
		Title:               "Interest Stream",
		Visibility:          "private",
		MaxItems:            50,
		PollIntervalMinutes: 15,
	}); err != nil {
		t.Fatalf("SaveInterestConfig: %v", err)
	}
	if _, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      "src-example-1",
		Name:    "Example Feed",
		URL:     "https://feed.example.com/rss.xml",
		Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertFeedSource: %v", err)
	}
	if _, err := repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-1",
		SourceID:    "src-example-1",
		SourceName:  "Example Feed",
		GUID:        "item-1",
		Title:       "First Story",
		URL:         "https://example.com/1",
		PublishedAt: "2026-12-10T10:00:00Z",
		FetchedAt:   "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertFeedItem fi-1: %v", err)
	}

	fake := &fakeS3API{objects: map[string][]byte{}}
	s3Client := &AWSS3SyncClient{Client: fake}
	cf := &fakeCF{}
	appSync := &fakeAppSyncPublisher{}
	emitter := &fakeFleetEmitter{}
	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")

	baseCfg := Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     "test-bucket",
		DistributionID: "DIST123",
		S3Sync:         s3Client,
		CloudFront:     cf,
		AppSync:        appSync,
		FleetEmitter:   emitter,
	}

	// 1. Manual publish emits enriched bigboi.public.published with trigger, summary, and changedPaths.
	cfg1 := baseCfg
	cfg1.Trigger = "studio.manual"
	cfg1.Now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outcome1, err := PublishSite(ctx, cfg1)
	if err != nil {
		t.Fatalf("PublishSite #1: %v", err)
	}
	if outcome1.UploadedFiles == 0 || !outcome1.Invalidated || len(cf.paths) != 1 || len(emitter.events) != 1 {
		t.Fatalf("unexpected PublishSite #1 outcome: %+v cf=%+v emitted=%d", outcome1, cf.paths, len(emitter.events))
	}
	ev1 := emitter.events[0]
	if !strings.Contains(ev1.Summary, "studio.manual") {
		t.Fatalf("expected studio.manual in Summary, got %q", ev1.Summary)
	}
	if ev1.Payload["trigger"] != "studio.manual" {
		t.Fatalf("expected payload trigger studio.manual, got %#v", ev1.Payload["trigger"])
	}
	if paths, ok := ev1.Payload["changedPaths"].([]string); !ok || len(paths) == 0 {
		t.Fatalf("expected non-empty payload changedPaths, got %#v", ev1.Payload["changedPaths"])
	}

	// 2. Adding an RSS FeedItem leaves public site untouched (0 uploads, no /interest/* keys).
	if _, err := repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-2",
		SourceID:    "src-example-1",
		SourceName:  "Example Feed",
		GUID:        "item-2",
		Title:       "Second Story",
		URL:         "https://example.com/2",
		PublishedAt: "2026-12-10T11:00:00Z",
		FetchedAt:   "2026-12-10T11:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertFeedItem fi-2: %v", err)
	}
	appSyncBefore := len(appSync.events)
	cfBefore := len(cf.paths)
	emittedBefore := len(emitter.events)

	cfg2 := baseCfg
	cfg2.Trigger = "studio.manual"
	cfg2.Now = time.Date(2026, 12, 10, 12, 15, 0, 0, time.UTC)
	outcome2, err := PublishSite(ctx, cfg2)
	if err != nil {
		t.Fatalf("PublishSite #2 (feed item only): %v", err)
	}
	if outcome2.UploadedFiles != 0 {
		t.Fatalf("expected 0 uploaded files when only RSS feed item changed, got %d (%+v)", outcome2.UploadedFiles, outcome2.Sync.ChangedPaths)
	}
	for key := range fake.objects {
		if strings.HasPrefix(key, "interest/") {
			t.Fatalf("unexpected public interest key written to S3: %s", key)
		}
	}
	if outcome2.Invalidated || len(cf.paths) != cfBefore {
		t.Fatalf("expected no CloudFront invalidation on zero-change publish, invalidated=%t cf=%+v", outcome2.Invalidated, cf.paths)
	}
	if len(appSync.events) != appSyncBefore {
		t.Fatalf("expected 0 new AppSync calls on zero-change publish, got %d", len(appSync.events)-appSyncBefore)
	}
	if len(emitter.events) != emittedBefore {
		t.Fatalf("expected 0 new Fleet events on zero-change publish, got %+v", emitter.events[emittedBefore:])
	}

	// 3. event.stream_upserted uploads and invalidates CloudFront, without re-publishing AppSync or Fleet bigboi.public.published.
	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "pub-evt-999",
		Kind:      "code",
		Source:    "example/repo",
		Title:     "Merged PR #999",
		Public:    true,
		Timestamp: "2026-12-10T11:30:00Z",
	}); err != nil {
		t.Fatalf("UpsertEvent: %v", err)
	}
	appSyncBefore = len(appSync.events)
	cfBefore = len(cf.paths)
	emittedBefore = len(emitter.events)

	cfg3 := baseCfg
	cfg3.Trigger = "event.stream_upserted"
	cfg3.Now = time.Date(2026, 12, 10, 12, 20, 0, 0, time.UTC)
	outcome3, err := PublishSite(ctx, cfg3)
	if err != nil {
		t.Fatalf("PublishSite #3 (event.stream_upserted): %v", err)
	}
	if outcome3.UploadedFiles == 0 || !outcome3.Invalidated || len(cf.paths) != cfBefore+1 {
		t.Fatalf("expected upload and CloudFront invalidation on event.stream_upserted, got %+v cf=%+v", outcome3, cf.paths)
	}
	if len(appSync.events) != appSyncBefore {
		t.Fatalf("expected 0 new AppSync calls on event.stream_upserted, got %d", len(appSync.events)-appSyncBefore)
	}
	if len(emitter.events) != emittedBefore {
		t.Fatalf("expected 0 new Fleet events on event.stream_upserted, got %+v", emitter.events[emittedBefore:])
	}

	// 4. Coalesced event.stream_upserted + post.published DOES invalidate and emit bigboi.public.published.
	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "pub-evt-1000",
		Kind:      "code",
		Source:    "example/repo",
		Title:     "Merged PR #1000",
		Public:    true,
		Timestamp: "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertEvent #1000: %v", err)
	}
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:          "post-mix-1",
		Slug:        "post-mix-1",
		Title:       "Mixed Trigger Post",
		Kind:        "article",
		Source:      "studio",
		Status:      "published",
		Published:   true,
		Body:        "Hello world",
		PublishedAt: "2026-12-10T12:00:00Z",
		UpdatedAt:   "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertPost: %v", err)
	}
	cfBefore = len(cf.paths)
	emittedBefore = len(emitter.events)

	cfg4 := baseCfg
	cfg4.Trigger = "event.stream_upserted,post.published"
	cfg4.Now = time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC)
	outcome4, err := PublishSite(ctx, cfg4)
	if err != nil {
		t.Fatalf("PublishSite #4 (mixed): %v", err)
	}
	if !outcome4.Invalidated || len(cf.paths) != cfBefore+1 {
		t.Fatalf("expected CloudFront invalidation on mixed trigger, got %+v cf=%+v", outcome4, cf.paths)
	}
	if len(emitter.events) != emittedBefore+1 {
		t.Fatalf("expected 1 new Fleet event on mixed trigger, got %d", len(emitter.events)-emittedBefore)
	}
	evMixed := emitter.events[emittedBefore]
	if evMixed.Payload["trigger"] != "event.stream_upserted,post.published" || !strings.Contains(evMixed.Summary, "event.stream_upserted,post.published") {
		t.Fatalf("unexpected mixed trigger Fleet event metadata: summary=%q payload=%+v", evMixed.Summary, evMixed.Payload)
	}
}

func TestSyncLivePublicEventsMatchesBuilderTimestampDeterminism(t *testing.T) {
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

	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range 55 {
		ts := baseTime.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		if _, err := repo.UpsertEvent(ctx, model.Event{
			ID:        fmt.Sprintf("pub-evt-det-%03d", i),
			Kind:      "code",
			Source:    "example/repo",
			Title:     fmt.Sprintf("Deterministic Event %d", i),
			Public:    true,
			Timestamp: ts,
		}); err != nil {
			t.Fatalf("UpsertEvent %d: %v", i, err)
		}
	}

	fake := &fakeS3API{objects: map[string][]byte{}}
	s3Client := &AWSS3SyncClient{Client: fake}
	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")

	outcome1, err := PublishSite(ctx, Config{
		Repo:       repo,
		OutDir:     outDir,
		CacheDir:   cacheDir,
		SiteBucket: "test-bucket",
		S3Sync:     s3Client,
		Now:        time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #1: %v", err)
	}
	if outcome1.UploadedFiles == 0 {
		t.Fatal("expected initial PublishSite to upload files")
	}
	if _, ok := fake.objects["data/events/page-1.json"]; !ok {
		t.Fatal("expected data/events/page-1.json to be uploaded")
	}

	// SyncLivePublicEvents at a later wall-clock time must emit the exact same GeneratedAt as Builder.Build.
	if err := SyncLivePublicEvents(ctx, repo, s3Client, "test-bucket", time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("SyncLivePublicEvents: %v", err)
	}

	outcome2, err := PublishSite(ctx, Config{
		Repo:       repo,
		OutDir:     outDir,
		CacheDir:   cacheDir,
		SiteBucket: "test-bucket",
		S3Sync:     s3Client,
		Now:        time.Date(2026, 12, 10, 15, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #2: %v", err)
	}
	if outcome2.UploadedFiles != 0 {
		t.Fatalf("expected 0 uploaded files after SyncLivePublicEvents with no event changes, got %d (%+v)", outcome2.UploadedFiles, outcome2.Sync.ChangedPaths)
	}
}

func TestSyncLivePublicInterestMatchesBuilderAndSkipsHTMLRerender(t *testing.T) {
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

	if _, err := repo.SaveInterestConfig(ctx, model.InterestConfig{
		Title:               "Public Stream",
		Description:         "Live RSS stream",
		Visibility:          "public",
		MaxItems:            50,
		PollIntervalMinutes: 15,
	}); err != nil {
		t.Fatalf("SaveInterestConfig: %v", err)
	}
	_, _ = repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      "src-live-1",
		Name:    "Live Feed",
		URL:     "https://feed.example.com/rss.xml",
		Enabled: true,
	})
	_, _ = repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-live-1",
		SourceID:    "src-live-1",
		SourceName:  "Live Feed",
		GUID:        "live-1",
		Title:       "First Live Item",
		URL:         "https://example.com/live-1",
		PublishedAt: "2026-12-10T10:00:00Z",
		FetchedAt:   "2026-12-10T10:00:00Z",
	})

	fake := &fakeS3API{objects: map[string][]byte{}}
	s3Client := &AWSS3SyncClient{Client: fake}
	cf := &fakeCF{}
	appSync := &fakeAppSyncPublisher{}
	outDir := filepath.Join(t.TempDir(), "site")
	cacheDir := filepath.Join(t.TempDir(), "cache")

	outcome1, err := PublishSite(ctx, Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     "test-bucket",
		DistributionID: "DIST123",
		S3Sync:         s3Client,
		CloudFront:     cf,
		AppSync:        appSync,
		SiteConfig: templates.SiteConfig{
			PublicOrigin: "https://example.com",
		},
		Now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #1: %v", err)
	}
	if outcome1.UploadedFiles == 0 {
		t.Fatal("expected initial PublishSite to upload files")
	}
	htmlBefore := append([]byte(nil), fake.objects["interest/index.html"]...)
	if len(htmlBefore) == 0 {
		t.Fatal("expected interest/index.html to be uploaded on initial public publish")
	}

	// SyncLivePublicInterest with no new items stays byte-identical to PublishSite.
	if err := SyncLivePublicInterest(ctx, repo, s3Client, "test-bucket", "https://example.com", appSync, time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("SyncLivePublicInterest (unchanged): %v", err)
	}
	outcomeUnchanged, err := PublishSite(ctx, Config{
		Repo:       repo,
		OutDir:     outDir,
		CacheDir:   cacheDir,
		SiteBucket: "test-bucket",
		S3Sync:     s3Client,
		SiteConfig: templates.SiteConfig{
			PublicOrigin: "https://example.com",
		},
		Now: time.Date(2026, 12, 10, 13, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("PublishSite #2: %v", err)
	}
	if outcomeUnchanged.UploadedFiles != 0 {
		t.Fatalf("expected 0 uploaded files after unchanged SyncLivePublicInterest, got %d (%+v)", outcomeUnchanged.UploadedFiles, outcomeUnchanged.Sync.ChangedPaths)
	}

	// New RSS item arrives -> SyncLivePublicInterest updates only rss.xml + feed.json and pushes /public/interest,
	// without modifying interest/index.html or invoking CloudFront invalidation.
	_, _ = repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-live-2",
		SourceID:    "src-live-1",
		SourceName:  "Live Feed",
		GUID:        "live-2",
		Title:       "Second Live Item",
		URL:         "https://example.com/live-2",
		PublishedAt: "2026-12-10T14:00:00Z",
		FetchedAt:   "2026-12-10T14:00:00Z",
	})
	cfBefore := len(cf.paths)
	appSyncBefore := len(appSync.events)
	if err := SyncLivePublicInterest(ctx, repo, s3Client, "test-bucket", "https://example.com", appSync, time.Date(2026, 12, 10, 14, 5, 0, 0, time.UTC)); err != nil {
		t.Fatalf("SyncLivePublicInterest (new item): %v", err)
	}
	if len(cf.paths) != cfBefore {
		t.Fatalf("expected 0 CloudFront invalidations from SyncLivePublicInterest, got %v", cf.paths[cfBefore:])
	}
	if !strings.Contains(string(fake.objects["interest/rss.xml"]), "Second Live Item") {
		t.Fatalf("expected interest/rss.xml to contain Second Live Item")
	}
	if !strings.Contains(string(fake.objects["interest/feed.json"]), "Second Live Item") {
		t.Fatalf("expected interest/feed.json to contain Second Live Item")
	}
	if !bytes.Equal(fake.objects["interest/index.html"], htmlBefore) {
		t.Fatalf("expected interest/index.html to remain completely unchanged on live RSS sync")
	}
	if len(appSync.events) != appSyncBefore+1 || appSync.channels[appSyncBefore] != "/public/interest" {
		t.Fatalf("expected 1 AppSync event on /public/interest, got channels=%+v events=%+v", appSync.channels[appSyncBefore:], appSync.events[appSyncBefore:])
	}
}
