package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type fakeMediaS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	caches  map[string]string
	tags    map[string]string
}

func newFakeMediaS3() *fakeMediaS3 {
	return &fakeMediaS3{
		objects: make(map[string][]byte),
		types:   make(map[string]string),
		caches:  make(map[string]string),
		tags:    make(map[string]string),
	}
}

func (f *fakeMediaS3) ListObjectsV2(_ context.Context, params *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := aws.ToString(params.Prefix)
	var contents []s3types.Object
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) {
			contents = append(contents, s3types.Object{Key: aws.String(k)})
		}
	}
	isTrunc := false
	return &s3.ListObjectsV2Output{Contents: contents, IsTruncated: &isTrunc}, nil
}

func (f *fakeMediaS3) GetObject(_ context.Context, params *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.mu.Lock()
	data, ok := f.objects[*params.Key]
	ct := f.types[*params.Key]
	f.mu.Unlock()
	if !ok {
		return nil, os.ErrNotExist
	}
	return &s3.GetObjectOutput{
		Body:        io.NopCloser(bytes.NewReader(data)),
		ContentType: aws.String(ct),
	}, nil
}

func (f *fakeMediaS3) PutObject(_ context.Context, params *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	raw, _ := io.ReadAll(params.Body)
	f.mu.Lock()
	f.objects[*params.Key] = raw
	f.types[*params.Key] = aws.ToString(params.ContentType)
	f.caches[*params.Key] = aws.ToString(params.CacheControl)
	f.mu.Unlock()
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeMediaS3) CopyObject(_ context.Context, params *s3.CopyObjectInput, _ ...func(*s3.Options)) (*s3.CopyObjectOutput, error) {
	src := aws.ToString(params.CopySource)
	idx := strings.Index(src, "/")
	if idx < 0 {
		return nil, errors.New("bad CopySource")
	}
	oldKey := src[idx+1:]
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.objects[oldKey]
	if !ok {
		return nil, os.ErrNotExist
	}
	f.objects[*params.Key] = append([]byte(nil), data...)
	f.types[*params.Key] = aws.ToString(params.ContentType)
	f.caches[*params.Key] = aws.ToString(params.CacheControl)
	return &s3.CopyObjectOutput{}, nil
}

func (f *fakeMediaS3) DeleteObject(_ context.Context, params *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	f.mu.Lock()
	delete(f.objects, *params.Key)
	delete(f.types, *params.Key)
	delete(f.caches, *params.Key)
	f.mu.Unlock()
	return &s3.DeleteObjectOutput{}, nil
}

func (f *fakeMediaS3) PutObjectTagging(_ context.Context, params *s3.PutObjectTaggingInput, _ ...func(*s3.Options)) (*s3.PutObjectTaggingOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if params.Tagging != nil {
		for _, tag := range params.Tagging.TagSet {
			f.tags[*params.Key] = aws.ToString(tag.Key) + "=" + aws.ToString(tag.Value)
		}
	}
	return &s3.PutObjectTaggingOutput{}, nil
}

func TestBuildKeyAndPublicURL(t *testing.T) {
	if got := BuildKey(CategoryGallery, "public", "sha256:abc123", ".jpg", ""); got != "public/media/gallery/abc123.jpg" {
		t.Fatalf("unexpected gallery key: %s", got)
	}
	if got := BuildKey(CategoryUploads, "public", "abc123", ".png", ""); got != "public/media/uploads/abc123.png" {
		t.Fatalf("unexpected uploads key: %s", got)
	}
	if got := BuildKey(CategoryGallery, "private", "abc123", ".jpg", ""); got != "private/media/abc123.jpg" {
		t.Fatalf("unexpected private key: %s", got)
	}
	if got := BuildKey(CategoryResumes, "private", "", ".pdf", "rv-123"); got != "private/resumes/rv-123.pdf" {
		t.Fatalf("unexpected resume key: %s", got)
	}
	if got := PublicURLForKey("public/media/gallery/abc123.jpg"); got != "/media/gallery/abc123.jpg" {
		t.Fatalf("unexpected public URL: %s", got)
	}
	if got := PublicURLForKey("private/media/abc123.jpg"); got != "" {
		t.Fatalf("expected empty public URL for private key, got %s", got)
	}
}

func TestS3ObjectStoreLifecycleAndGC(t *testing.T) {
	ctx := context.Background()
	fake := newFakeMediaS3()
	cacheDir := t.TempDir()
	store := &S3ObjectStore{
		Client:   fake,
		Bucket:   "big-media-test",
		CacheDir: cacheDir,
	}

	data := []byte("hello-image-bytes")
	stored, err := store.Put(ctx, PutInput{
		Category:    CategoryGallery,
		Visibility:  "public",
		SHA256:      "sha256:deadbeef",
		Ext:         ".png",
		ContentType: "image/png",
		Data:        data,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if stored.StorageKey != "public/media/gallery/deadbeef.png" || stored.PublicURL != "/media/gallery/deadbeef.png" {
		t.Fatalf("unexpected stored object: %+v", stored)
	}
	if fake.caches[stored.StorageKey] != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected cache-control: %q", fake.caches[stored.StorageKey])
	}

	// Remove local cache to verify S3 fetch repopulates cache.
	_ = os.RemoveAll(cacheDir)
	gotBytes, _, err := store.Get(ctx, stored.StorageKey, "")
	if err != nil || !bytes.Equal(gotBytes, data) {
		t.Fatalf("Get from S3 failed: err=%v len=%d", err, len(gotBytes))
	}
	if _, statErr := os.Stat(filepath.Join(cacheDir, filepath.FromSlash(stored.StorageKey))); statErr != nil {
		t.Fatalf("expected cache repopulated: %v", statErr)
	}

	// Move from public gallery to private media.
	privateKey := BuildKey(CategoryGallery, "private", "deadbeef", ".png", "")
	moved, err := store.Move(ctx, stored.StorageKey, privateKey, "image/png")
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if moved.StorageKey != privateKey || moved.PublicURL != "" {
		t.Fatalf("unexpected moved object: %+v", moved)
	}
	if _, ok := fake.objects[stored.StorageKey]; ok {
		t.Fatalf("expected old key deleted after Move")
	}
	if fake.caches[privateKey] != "private, no-store" {
		t.Fatalf("unexpected private cache-control: %q", fake.caches[privateKey])
	}

	// Add an orphan object and run GC dryRun then actual tag.
	fake.objects["public/media/uploads/orphan.jpg"] = []byte("orphan")
	dry, err := store.GC(ctx, map[string]bool{privateKey: true}, true)
	if err != nil || dry.OrphanCount != 1 || dry.CleanedCount != 0 {
		t.Fatalf("unexpected dryRun GC report: %+v err=%v", dry, err)
	}
	cleaned, err := store.GC(ctx, map[string]bool{privateKey: true}, false)
	if err != nil || cleaned.OrphanCount != 1 || cleaned.CleanedCount != 1 {
		t.Fatalf("unexpected non-dryRun GC report: %+v err=%v", cleaned, err)
	}
	if fake.tags["public/media/uploads/orphan.jpg"] != "status=deleted" {
		t.Fatalf("expected orphan tagged status=deleted, got %q", fake.tags["public/media/uploads/orphan.jpg"])
	}

	if err := store.Delete(ctx, privateKey, ""); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := fake.objects[privateKey]; ok {
		t.Fatalf("expected object deleted from S3")
	}
}

func TestLocalObjectStoreLifecycleAndGC(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()
	store := NewLocalObjectStore(baseDir)

	stored, err := store.Put(ctx, PutInput{
		Category:   CategoryUploads,
		Visibility: "public",
		SHA256:     "abc123",
		Ext:        ".jpg",
		Data:       []byte("local-img"),
	})
	if err != nil {
		t.Fatalf("Local Put: %v", err)
	}
	if stored.LocalPath == "" || stored.StorageKey != "public/media/uploads/abc123.jpg" {
		t.Fatalf("unexpected local stored: %+v", stored)
	}

	privateKey := BuildKey(CategoryUploads, "private", "abc123", ".jpg", "")
	moved, err := store.Move(ctx, stored.StorageKey, privateKey, "image/jpeg")
	if err != nil {
		t.Fatalf("Local Move: %v", err)
	}
	if _, err := os.Stat(moved.LocalPath); err != nil {
		t.Fatalf("expected moved file on disk: %v", err)
	}

	orphanPath := filepath.Join(baseDir, "public/media/uploads/orphan.jpg")
	_ = os.MkdirAll(filepath.Dir(orphanPath), 0o755)
	_ = os.WriteFile(orphanPath, []byte("orphan"), 0o644)

	rep, err := store.GC(ctx, map[string]bool{moved.StorageKey: true}, false)
	if err != nil || rep.OrphanCount != 1 || rep.CleanedCount != 1 {
		t.Fatalf("unexpected local GC report: %+v err=%v", rep, err)
	}
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatalf("expected local orphan deleted, err=%v", err)
	}

	if err := store.Delete(ctx, moved.StorageKey, moved.LocalPath); err != nil {
		t.Fatalf("Local Delete: %v", err)
	}
	if _, err := os.Stat(moved.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected deleted file gone, err=%v", err)
	}
}

func TestObjectStoreFallbackPathTraversalAndSymlinkBlocked(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	storeDir := filepath.Join(root, "media")
	outsideDir := filepath.Join(root, "outside")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlink inside storeDir pointing outside storeDir.
	symlinkInside := filepath.Join(storeDir, "escape.txt")
	if err := os.Symlink(secretFile, symlinkInside); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	// Valid fallback file inside storeDir.
	insideFile := filepath.Join(storeDir, "legit.png")
	if err := os.WriteFile(insideFile, []byte("png-ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	localStore := NewLocalObjectStore(storeDir)
	if _, _, err := localStore.Get(ctx, "", secretFile); err == nil {
		t.Fatal("expected LocalObjectStore.Get to reject fallbackFilePath outside BaseDir")
	}
	if _, _, err := localStore.Get(ctx, "", filepath.Join(storeDir, "..", "outside", "secret.txt")); err == nil {
		t.Fatal("expected LocalObjectStore.Get to reject .. traversal")
	}
	if _, _, err := localStore.Get(ctx, "", symlinkInside); err == nil {
		t.Fatal("expected LocalObjectStore.Get to reject symlink escaping BaseDir")
	}
	if raw, _, err := localStore.Get(ctx, "", insideFile); err != nil || string(raw) != "png-ok" {
		t.Fatalf("expected LocalObjectStore.Get inside BaseDir to succeed, got %q err=%v", string(raw), err)
	}

	s3Store := &S3ObjectStore{
		Client:   newFakeMediaS3(),
		Bucket:   "test-bucket",
		CacheDir: storeDir,
	}
	if _, _, err := s3Store.Get(ctx, "", secretFile); err == nil {
		t.Fatal("expected S3ObjectStore.Get to reject fallbackFilePath outside CacheDir")
	}
	if _, _, err := s3Store.Get(ctx, "", symlinkInside); err == nil {
		t.Fatal("expected S3ObjectStore.Get to reject symlink escaping CacheDir")
	}
	if raw, _, err := s3Store.Get(ctx, "", insideFile); err != nil || string(raw) != "png-ok" {
		t.Fatalf("expected S3ObjectStore.Get inside CacheDir to succeed, got %q err=%v", string(raw), err)
	}
}
