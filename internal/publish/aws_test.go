package publish

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type failingS3API struct {
	*fakeS3API
	mu            sync.Mutex
	getErr        error
	rawManifest   []byte
	putErrForKey  map[string]error
	delErrForKey  map[string]error
	putOrder      []string
	deleteOrder   []string
}

func (f *failingS3API) GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.mu.Lock()
	getErr := f.getErr
	rawManifest := f.rawManifest
	f.mu.Unlock()
	if *params.Key == s3SiteManifestKey {
		if getErr != nil {
			return nil, getErr
		}
		if rawManifest != nil {
			return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(string(rawManifest)))}, nil
		}
	}
	return f.fakeS3API.GetObject(ctx, params, optFns...)
}

func (f *failingS3API) PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	key := *params.Key
	f.mu.Lock()
	f.putOrder = append(f.putOrder, key)
	putErr := f.putErrForKey[key]
	f.mu.Unlock()
	if putErr != nil {
		return nil, putErr
	}
	return f.fakeS3API.PutObject(ctx, params, optFns...)
}

func (f *failingS3API) DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	key := *params.Key
	f.mu.Lock()
	f.deleteOrder = append(f.deleteOrder, key)
	delErr := f.delErrForKey[key]
	f.mu.Unlock()
	if delErr != nil {
		return nil, delErr
	}
	return f.fakeS3API.DeleteObject(ctx, params, optFns...)
}

func TestS3SyncInvalidationPathsAndDotfilesInSubdirs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("root"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "blogs", "hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blogs", "hello", "index.html"), []byte("post"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blogs", "hello", ".DS_Store"), []byte("subjunk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "site.abc.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	fake := &fakeS3API{objects: map[string][]byte{}}
	res, err := (&AWSS3SyncClient{Client: fake}).SyncDirectory(ctx, dir, "bucket")
	if err != nil {
		t.Fatalf("SyncDirectory: %v", err)
	}
	if res.UploadedFiles != 3 {
		t.Fatalf("expected 3 uploaded files (skipping dotfiles), got %d (%v)", res.UploadedFiles, fake.puts)
	}
	for _, k := range []string{".DS_Store", "blogs/hello/.DS_Store"} {
		if _, ok := fake.objects[k]; ok {
			t.Fatalf("dotfile %q must not be uploaded", k)
		}
	}
	wantPaths := []string{"/", "/assets/site.abc.css", "/blogs/hello/", "/blogs/hello/index.html", "/index.html"}
	if !slices.Equal(res.ChangedPaths, wantPaths) {
		t.Fatalf("ChangedPaths = %v, want %v", res.ChangedPaths, wantPaths)
	}
}

func TestS3SyncUploadBeforeDeleteAndAggregatesErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.html"), []byte("a"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.html"), []byte("b"), 0o644)

	manifestBytes, _ := json.Marshal(siteKeysManifest{Keys: []string{"stale-1.html", "stale-2.html"}})

	// Upload failure must abort before any DeleteObject, aggregate all put errors, and preserve manifest.
	t.Run("upload_failure_skips_deletes_and_joins_errors", func(t *testing.T) {
		api := &failingS3API{
			fakeS3API: &fakeS3API{
				objects: map[string][]byte{
					"stale-1.html":    []byte("old1"),
					"stale-2.html":    []byte("old2"),
					s3SiteManifestKey: slices.Clone(manifestBytes),
				},
			},
			putErrForKey: map[string]error{
				"a.html": errors.New("boom-a"),
				"b.html": errors.New("boom-b"),
			},
		}
		_, err := (&AWSS3SyncClient{Client: api}).SyncDirectory(ctx, dir, "bucket")
		if err == nil {
			t.Fatal("expected upload error")
		}
		if !strings.Contains(err.Error(), "boom-a") || !strings.Contains(err.Error(), "boom-b") {
			t.Fatalf("expected errors.Join to include both upload errors, got: %v", err)
		}
		if len(api.deleteOrder) != 0 {
			t.Fatalf("expected 0 deletes when upload fails, got %v", api.deleteOrder)
		}
		if !slices.Equal(api.objects[s3SiteManifestKey], manifestBytes) {
			t.Fatalf("manifest was mutated despite upload failure")
		}
	})

	// Delete failure must aggregate delete errors and preserve manifest.
	t.Run("delete_failure_joins_errors_and_preserves_manifest", func(t *testing.T) {
		api := &failingS3API{
			fakeS3API: &fakeS3API{
				objects: map[string][]byte{
					"stale-1.html":    []byte("old1"),
					"stale-2.html":    []byte("old2"),
					s3SiteManifestKey: slices.Clone(manifestBytes),
				},
			},
			delErrForKey: map[string]error{
				"stale-1.html": errors.New("del-boom-1"),
				"stale-2.html": errors.New("del-boom-2"),
			},
		}
		_, err := (&AWSS3SyncClient{Client: api}).SyncDirectory(ctx, dir, "bucket")
		if err == nil {
			t.Fatal("expected delete error")
		}
		if !strings.Contains(err.Error(), "del-boom-1") || !strings.Contains(err.Error(), "del-boom-2") {
			t.Fatalf("expected errors.Join to include both delete errors, got: %v", err)
		}
		if !slices.Equal(api.objects[s3SiteManifestKey], manifestBytes) {
			t.Fatalf("manifest was mutated despite delete failure")
		}
	})
}

func TestS3SyncManifestLoadAndWriteErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("hi"), 0o644)

	t.Run("transient_get_error_aborts", func(t *testing.T) {
		api := &failingS3API{
			fakeS3API: &fakeS3API{objects: map[string][]byte{"stale.html": []byte("old")}},
			getErr:    errors.New("s3 503 slow down"),
		}
		_, err := (&AWSS3SyncClient{Client: api}).SyncDirectory(ctx, dir, "bucket")
		if err == nil || !strings.Contains(err.Error(), "load site manifest") {
			t.Fatalf("expected manifest load error, got %v", err)
		}
		if len(api.deleteOrder) != 0 || len(api.putOrder) != 0 {
			t.Fatalf("expected no uploads or deletes on manifest load failure")
		}
	})

	t.Run("corrupt_manifest_json_aborts", func(t *testing.T) {
		api := &failingS3API{
			fakeS3API:   &fakeS3API{objects: map[string][]byte{"stale.html": []byte("old")}},
			rawManifest: []byte("{corrupt-json"),
		}
		_, err := (&AWSS3SyncClient{Client: api}).SyncDirectory(ctx, dir, "bucket")
		if err == nil || !strings.Contains(err.Error(), "load site manifest") {
			t.Fatalf("expected corrupt manifest error, got %v", err)
		}
	})

	t.Run("manifest_put_error_returned", func(t *testing.T) {
		api := &failingS3API{
			fakeS3API:    &fakeS3API{objects: map[string][]byte{}},
			putErrForKey: map[string]error{s3SiteManifestKey: errors.New("manifest write denied")},
		}
		_, err := (&AWSS3SyncClient{Client: api}).SyncDirectory(ctx, dir, "bucket")
		if err == nil || !strings.Contains(err.Error(), "manifest write denied") {
			t.Fatalf("expected manifest write error, got %v", err)
		}
	})
}

func TestHTTPPublishersKeepAliveAndErrorBodies(t *testing.T) {
	ctx := context.Background()

	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/event":
			if r.Header.Get("Authorization") == "" && r.Header.Get("x-api-key") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("missing auth"))
				return
			}
			if r.Header.Get("x-force-fail") == "1" {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("appsync upstream bad gateway"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"successful":[{"index":0}]}`))
		case "/v1/events":
			if r.Header.Get("X-Fleet-Admin-Token") != "secret-tok" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("invalid admin token"))
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	client := srv.Client()

	// AppSync: 2xx drains body for keep-alive reuse (SigV4 + APIKey).
	pub := &HTTPAppSyncPublisher{
		HTTPDNS:     srv.URL,
		Region:      "us-east-1",
		Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider("AKIA", "SECRET", "")),
		HTTPClient:  client,
		Now:         func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) },
	}
	if err := pub.Publish(ctx, "/public/events", map[string]string{"hello": "world"}); err != nil {
		t.Fatalf("AppSync SigV4 Publish #1: %v", err)
	}
	if err := pub.Publish(ctx, "/public/events", map[string]string{"hello": "again"}); err != nil {
		t.Fatalf("AppSync SigV4 Publish #2: %v", err)
	}

	// Fleet emitter: 2xx drains body and reuses connection; non-2xx includes response body.
	emitter := &HTTPFleetEventEmitter{
		FleetAPIURL: srv.URL,
		AdminToken:  "secret-tok",
		HTTPClient:  client,
	}
	if err := emitter.Emit(ctx, FleetEventEnvelope{Type: "bigboi.public.published", Title: "Published"}); err != nil {
		t.Fatalf("Fleet Emit 2xx: %v", err)
	}
	if got := conns.Load(); got != 1 {
		t.Fatalf("expected 1 reused TCP connection across drained 2xx calls, got %d", got)
	}

	badEmitter := &HTTPFleetEventEmitter{
		FleetAPIURL: srv.URL,
		AdminToken:  "wrong-tok",
		HTTPClient:  client,
	}
	err := badEmitter.Emit(ctx, FleetEventEnvelope{Type: "bigboi.public.published"})
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "invalid admin token") {
		t.Fatalf("expected HTTP 403 error with truncated body, got: %v", err)
	}

	badAppSync := &HTTPAppSyncPublisher{
		HTTPDNS:    srv.URL,
		HTTPClient: client,
	}
	if err := badAppSync.Publish(ctx, "/public/events", map[string]string{"a": "b"}); err == nil {
		t.Fatal("expected error when credentials and APIKey are missing")
	}
	apiKeyPub := &HTTPAppSyncPublisher{
		HTTPDNS:    srv.URL,
		APIKey:     "test-api-key",
		HTTPClient: client,
	}
	if err := apiKeyPub.Publish(ctx, "/public/events", map[string]string{"a": "b"}); err != nil {
		t.Fatalf("AppSync APIKey Publish: %v", err)
	}

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("appsync upstream bad gateway"))
	}))
	defer failSrv.Close()
	failAppSync := &HTTPAppSyncPublisher{
		HTTPDNS:    failSrv.URL,
		APIKey:     "test-api-key",
		HTTPClient: failSrv.Client(),
	}
	if err := failAppSync.Publish(ctx, "/public/events", map[string]string{"a": "b"}); err == nil ||
		!strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "appsync upstream bad gateway") {
		t.Fatalf("expected AppSync HTTP 502 error with truncated body, got: %v", err)
	}
}

func TestPublishSiteDoesNotMarkPostsPublishedWhenS3Fails(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:                    "p-unpub",
		Slug:                  "p-unpub",
		Title:                 "Pending Change",
		Kind:                  "article",
		Source:                "studio",
		Status:                "published",
		Published:             true,
		HasUnpublishedChanges: true,
		Body:                  "Body",
		UpdatedAt:             "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	api := &failingS3API{
		fakeS3API:    &fakeS3API{objects: map[string][]byte{}},
		putErrForKey: map[string]error{"index.html": errors.New("s3 upload failed")},
	}
	_, err = PublishSite(ctx, Config{
		Repo:       repo,
		OutDir:     filepath.Join(t.TempDir(), "site"),
		CacheDir:   filepath.Join(t.TempDir(), "cache"),
		SiteBucket: "test-bucket",
		S3Sync:     &AWSS3SyncClient{Client: api},
		Now:        time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	})
	if err == nil {
		t.Fatal("expected PublishSite to fail when S3 sync fails")
	}

	post, getErr := repo.GetPost(ctx, "p-unpub")
	if getErr != nil || post == nil || !post.HasUnpublishedChanges {
		t.Fatalf("expected HasUnpublishedChanges to remain true after S3 sync failure, got %+v err=%v", post, getErr)
	}
}

func TestHTTPFleetEventEmitterNormalizesFleetEventV1(t *testing.T) {
	t.Parallel()
	var got FleetEventEnvelope
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	em := NewHTTPFleetEventEmitter(srv.URL, "tok")
	err := em.Emit(context.Background(), FleetEventEnvelope{
		Type:      "bigboi.github.workflow_run",
		Source:    "github",
		Subject:   "bdatdo0601/fleet",
		Severity:  "warn",
		Title:     "CI failed",
		DedupeKey: "ci-1",
		Payload:   map[string]any{"repo_private": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != FleetEventSchemaVersion || got.Kind != "ci" || got.Visibility != "private" || got.OccurredAt == "" {
		t.Fatalf("expected normalized fleet.event.v1 envelope, got %+v", got)
	}
}
