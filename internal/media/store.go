// Package media implements content-addressed S3 and local object storage for Big Boi assets.
package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Category constants for partitioned media keys.
const (
	CategoryGallery = "gallery"
	CategoryUploads = "uploads"
	CategoryResumes = "resumes"
)

// PutInput describes an object to store in the media bucket or local media dir.
type PutInput struct {
	Category    string
	Visibility  string
	SHA256      string
	Ext         string
	ContentType string
	VariantID   string
	Data        []byte
}

// StoredObject describes the resulting object key and delivery location.
type StoredObject struct {
	StorageKey string
	PublicURL  string
	LocalPath  string
}

// GCReport summarizes an orphan media scan or cleanup run.
type GCReport struct {
	Scanned      int      `json:"scanned"`
	OrphanCount  int      `json:"orphanCount"`
	CleanedCount int      `json:"cleanedCount"`
	DryRun       bool     `json:"dryRun"`
	OrphanKeys   []string `json:"orphanKeys"`
}

// ObjectStore abstracts S3-backed and local-disk media storage.
type ObjectStore interface {
	Put(ctx context.Context, in PutInput) (StoredObject, error)
	Move(ctx context.Context, oldKey, newKey, contentType string) (StoredObject, error)
	Get(ctx context.Context, storageKey, fallbackFilePath string) ([]byte, string, error)
	Delete(ctx context.Context, storageKey, fallbackFilePath string) error
	GC(ctx context.Context, referencedKeys map[string]bool, dryRun bool) (GCReport, error)
}

// S3API abstracts the S3 operations used by S3ObjectStore.
type S3API interface {
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	CopyObject(ctx context.Context, params *s3.CopyObjectInput, optFns ...func(*s3.Options)) (*s3.CopyObjectOutput, error)
	DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	PutObjectTagging(ctx context.Context, params *s3.PutObjectTaggingInput, optFns ...func(*s3.Options)) (*s3.PutObjectTaggingOutput, error)
}

// BuildKey returns the canonical partitioned storage key for a media object.
func BuildKey(category, visibility, sha256Hex, ext, variantID string) string {
	cleanExt := strings.ToLower(strings.TrimSpace(ext))
	if cleanExt == "" {
		cleanExt = ".bin"
	} else if !strings.HasPrefix(cleanExt, ".") {
		cleanExt = "." + cleanExt
	}

	if category == CategoryResumes {
		vid := sanitizeSegment(variantID)
		if vid == "" {
			vid = "resume"
		}
		return "private/resumes/" + vid + ".pdf"
	}

	cleanSHA := strings.TrimPrefix(strings.TrimSpace(sha256Hex), "sha256:")
	cleanSHA = sanitizeSegment(cleanSHA)
	if cleanSHA == "" {
		cleanSHA = "object"
	}

	if visibility == "public" {
		if category == CategoryGallery {
			return "public/media/gallery/" + cleanSHA + cleanExt
		}
		return "public/media/uploads/" + cleanSHA + cleanExt
	}
	return "private/media/" + cleanSHA + cleanExt
}

// PublicURLForKey returns the CloudFront /media/... URL for public keys, or "" for private keys.
func PublicURLForKey(storageKey string) string {
	if strings.HasPrefix(storageKey, "public/media/") {
		return "/" + strings.TrimPrefix(storageKey, "public/")
	}
	return ""
}

// CategoryForKey determines the media category from an existing storageKey and gallery flag.
func CategoryForKey(storageKey string, gallery bool) string {
	if strings.HasPrefix(storageKey, "private/resumes/") {
		return CategoryResumes
	}
	if gallery {
		return CategoryGallery
	}
	return CategoryUploads
}

func sanitizeSegment(v string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(v) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), ".")
}

func cacheControlForKey(key string) string {
	if strings.HasPrefix(key, "public/") {
		return "public, max-age=31536000, immutable"
	}
	return "private, no-store"
}

func detectContentType(data []byte, fallback string) string {
	if strings.TrimSpace(fallback) != "" && fallback != "application/octet-stream" {
		return fallback
	}
	return http.DetectContentType(data)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func encodeCopySource(bucket, key string) string {
	parts := strings.Split(strings.TrimPrefix(key, "/"), "/")
	escaped := make([]string, 0, len(parts))
	for _, p := range parts {
		escaped = append(escaped, url.PathEscape(p))
	}
	return url.PathEscape(bucket) + "/" + strings.Join(escaped, "/")
}

func pathWithinDir(baseDir, targetPath string) (string, bool) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(targetPath) == "" {
		return "", false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", false
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", false
	}
	realBase := resolvePathWithExistingAncestor(absBase)
	realTarget := resolvePathWithExistingAncestor(absTarget)
	realRel, err := filepath.Rel(realBase, realTarget)
	if err != nil || realRel == "." || realRel == ".." || strings.HasPrefix(realRel, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return realTarget, true
}

func resolvePathWithExistingAncestor(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return resolved
	}
	cur := absPath
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return absPath
		}
		tail = append(tail, filepath.Base(cur))
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
		cur = parent
	}
}

func writeFileAtomically(dstPath string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".bigboi-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func keyFilePath(baseDir, storageKey string) (string, bool) {
	if baseDir == "" || strings.TrimSpace(storageKey) == "" {
		return "", false
	}
	candidate := filepath.Join(baseDir, filepath.FromSlash(strings.TrimPrefix(storageKey, "/")))
	return pathWithinDir(baseDir, candidate)
}

// S3ObjectStore stores objects in a dedicated S3 media bucket with an optional local read-through cache.
type S3ObjectStore struct {
	Client   S3API
	Bucket   string
	CacheDir string
}

// NewS3ObjectStore constructs an S3ObjectStore for region and bucket.
func NewS3ObjectStore(ctx context.Context, region, bucket, cacheDir string) (*S3ObjectStore, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &S3ObjectStore{
		Client:   s3.NewFromConfig(cfg),
		Bucket:   bucket,
		CacheDir: cacheDir,
	}, nil
}

// Put uploads bytes to S3 and warms the local cache best-effort.
func (s *S3ObjectStore) Put(ctx context.Context, in PutInput) (StoredObject, error) {
	if s.Client == nil || s.Bucket == "" {
		return StoredObject{}, errors.New("s3 media store not configured")
	}
	sha := in.SHA256
	if strings.TrimPrefix(sha, "sha256:") == "" {
		sha = sha256Hex(in.Data)
	}
	key := BuildKey(in.Category, in.Visibility, sha, in.Ext, in.VariantID)
	ct := detectContentType(in.Data, in.ContentType)

	if _, err := s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:       aws.String(s.Bucket),
		Key:          aws.String(key),
		Body:         bytes.NewReader(in.Data),
		ContentType:  aws.String(ct),
		CacheControl: aws.String(cacheControlForKey(key)),
	}); err != nil {
		return StoredObject{}, fmt.Errorf("put s3://%s/%s: %w", s.Bucket, key, err)
	}

	if cp, ok := keyFilePath(s.CacheDir, key); ok {
		_ = writeFileAtomically(cp, in.Data, 0o644)
	}

	return StoredObject{
		StorageKey: key,
		PublicURL:  PublicURLForKey(key),
	}, nil
}

// Move copies an object to newKey with updated cache headers and removes oldKey.
func (s *S3ObjectStore) Move(ctx context.Context, oldKey, newKey, contentType string) (StoredObject, error) {
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return StoredObject{
			StorageKey: newKey,
			PublicURL:  PublicURLForKey(newKey),
		}, nil
	}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}

	if _, err := s.Client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:            aws.String(s.Bucket),
		Key:               aws.String(newKey),
		CopySource:        aws.String(encodeCopySource(s.Bucket, oldKey)),
		MetadataDirective: s3types.MetadataDirectiveReplace,
		ContentType:       aws.String(ct),
		CacheControl:      aws.String(cacheControlForKey(newKey)),
	}); err != nil {
		return StoredObject{}, fmt.Errorf("copy s3://%s/%s -> %s: %w", s.Bucket, oldKey, newKey, err)
	}

	if _, err := s.Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(oldKey),
	}); err != nil {
		return StoredObject{}, fmt.Errorf("delete old s3://%s/%s: %w", s.Bucket, oldKey, err)
	}

	if oldCache, okOld := keyFilePath(s.CacheDir, oldKey); okOld {
		if data, rErr := os.ReadFile(oldCache); rErr == nil {
			if newCache, okNew := keyFilePath(s.CacheDir, newKey); okNew {
				_ = writeFileAtomically(newCache, data, 0o644)
			}
			_ = os.Remove(oldCache)
		}
	}

	return StoredObject{
		StorageKey: newKey,
		PublicURL:  PublicURLForKey(newKey),
	}, nil
}

// Get reads object bytes from local cache, fallbackFilePath, or S3.
func (s *S3ObjectStore) Get(ctx context.Context, storageKey, fallbackFilePath string) ([]byte, string, error) {
	if cp, ok := keyFilePath(s.CacheDir, storageKey); ok {
		if raw, err := os.ReadFile(cp); err == nil {
			return raw, DetectContentType(raw, storageKey, ""), nil
		}
	}
	if cleanPath, ok := pathWithinDir(s.CacheDir, fallbackFilePath); ok {
		if raw, err := os.ReadFile(cleanPath); err == nil {
			return raw, DetectContentType(raw, nonEmpty(storageKey, cleanPath), ""), nil
		}
	}
	if storageKey == "" {
		return nil, "", os.ErrNotExist
	}

	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(storageKey),
	})
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = out.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(out.Body, 50<<20))
	if err != nil {
		return nil, "", err
	}
	ct := ""
	if out.ContentType != nil {
		ct = *out.ContentType
	}
	ct = DetectContentType(raw, storageKey, ct)

	if cp, ok := keyFilePath(s.CacheDir, storageKey); ok {
		_ = writeFileAtomically(cp, raw, 0o644)
	}
	return raw, ct, nil
}

// Delete removes the object from S3 and cleans any local cached copies inside CacheDir.
func (s *S3ObjectStore) Delete(ctx context.Context, storageKey, fallbackFilePath string) error {
	if storageKey != "" {
		if _, err := s.Client.DeleteObject(ctx, &s3.DeleteObjectInput{
			Bucket: aws.String(s.Bucket),
			Key:    aws.String(storageKey),
		}); err != nil {
			return fmt.Errorf("delete s3://%s/%s: %w", s.Bucket, storageKey, err)
		}
		if cp, ok := keyFilePath(s.CacheDir, storageKey); ok {
			_ = os.Remove(cp)
		}
	}
	if cleanPath, ok := pathWithinDir(s.CacheDir, fallbackFilePath); ok {
		_ = os.Remove(cleanPath)
	}
	return nil
}

// GC scans public/media/ and private/ prefixes in S3 and tags unreferenced objects with status=deleted when !dryRun.
func (s *S3ObjectStore) GC(ctx context.Context, referencedKeys map[string]bool, dryRun bool) (GCReport, error) {
	report := GCReport{
		DryRun:     dryRun,
		OrphanKeys: []string{},
	}
	prefixes := []string{"public/media/", "private/"}
	for _, prefix := range prefixes {
		var token *string
		for {
			out, err := s.Client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
				Bucket:            aws.String(s.Bucket),
				Prefix:            aws.String(prefix),
				ContinuationToken: token,
			})
			if err != nil {
				return report, fmt.Errorf("list s3://%s/%s: %w", s.Bucket, prefix, err)
			}
			for _, obj := range out.Contents {
				if obj.Key == nil {
					continue
				}
				key := *obj.Key
				report.Scanned++
				if referencedKeys[key] {
					continue
				}
				report.OrphanCount++
				report.OrphanKeys = append(report.OrphanKeys, key)
				if !dryRun {
					if _, tErr := s.Client.PutObjectTagging(ctx, &s3.PutObjectTaggingInput{
						Bucket: aws.String(s.Bucket),
						Key:    aws.String(key),
						Tagging: &s3types.Tagging{
							TagSet: []s3types.Tag{{
								Key:   aws.String("status"),
								Value: aws.String("deleted"),
							}},
						},
					}); tErr != nil {
						return report, fmt.Errorf("tag orphan s3://%s/%s: %w", s.Bucket, key, tErr)
					}
					report.CleanedCount++
				}
			}
			if out.IsTruncated == nil || !*out.IsTruncated {
				break
			}
			token = out.NextContinuationToken
		}
	}
	sort.Strings(report.OrphanKeys)
	return report, nil
}

// LocalObjectStore persists partitioned objects under BaseDir for --local mode and tests.
type LocalObjectStore struct {
	BaseDir string
}

// NewLocalObjectStore constructs a local disk ObjectStore rooted at baseDir.
func NewLocalObjectStore(baseDir string) *LocalObjectStore {
	return &LocalObjectStore{BaseDir: baseDir}
}

// Put writes object bytes under BaseDir using the canonical partitioned key.
func (l *LocalObjectStore) Put(_ context.Context, in PutInput) (StoredObject, error) {
	sha := in.SHA256
	if strings.TrimPrefix(sha, "sha256:") == "" {
		sha = sha256Hex(in.Data)
	}
	key := BuildKey(in.Category, in.Visibility, sha, in.Ext, in.VariantID)
	fullPath, ok := keyFilePath(l.BaseDir, key)
	if !ok {
		return StoredObject{}, fmt.Errorf("invalid local object path for key %q", key)
	}
	if err := writeFileAtomically(fullPath, in.Data, 0o644); err != nil {
		return StoredObject{}, err
	}
	return StoredObject{
		StorageKey: key,
		PublicURL:  "",
		LocalPath:  fullPath,
	}, nil
}

// Move moves a local object from oldKey to newKey within BaseDir.
func (l *LocalObjectStore) Move(_ context.Context, oldKey, newKey, _ string) (StoredObject, error) {
	if oldKey == "" || newKey == "" || oldKey == newKey {
		lp, _ := keyFilePath(l.BaseDir, newKey)
		return StoredObject{StorageKey: newKey, LocalPath: lp}, nil
	}
	oldPath, okOld := keyFilePath(l.BaseDir, oldKey)
	newPath, okNew := keyFilePath(l.BaseDir, newKey)
	if !okOld || !okNew {
		return StoredObject{}, fmt.Errorf("invalid local move path %q -> %q", oldKey, newKey)
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		return StoredObject{}, err
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		data, rErr := os.ReadFile(oldPath)
		if rErr != nil {
			return StoredObject{}, rErr
		}
		if wErr := writeFileAtomically(newPath, data, 0o644); wErr != nil {
			return StoredObject{}, wErr
		}
		_ = os.Remove(oldPath)
	}
	return StoredObject{
		StorageKey: newKey,
		PublicURL:  "",
		LocalPath:  newPath,
	}, nil
}

// Get reads object bytes from storageKey under BaseDir or fallbackFilePath.
func (l *LocalObjectStore) Get(_ context.Context, storageKey, fallbackFilePath string) ([]byte, string, error) {
	if fp, ok := keyFilePath(l.BaseDir, storageKey); ok {
		if raw, err := os.ReadFile(fp); err == nil {
			return raw, DetectContentType(raw, storageKey, ""), nil
		}
	}
	if cleanPath, ok := pathWithinDir(l.BaseDir, fallbackFilePath); ok {
		if raw, err := os.ReadFile(cleanPath); err == nil {
			return raw, DetectContentType(raw, cleanPath, ""), nil
		}
	}
	return nil, "", os.ErrNotExist
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

// Delete removes any local files for storageKey or fallbackFilePath inside BaseDir.
func (l *LocalObjectStore) Delete(_ context.Context, storageKey, fallbackFilePath string) error {
	if fp, ok := keyFilePath(l.BaseDir, storageKey); ok {
		if err := os.Remove(fp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if cleanPath, ok := pathWithinDir(l.BaseDir, fallbackFilePath); ok {
		if err := os.Remove(cleanPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// GC walks public/media/ and private/ inside BaseDir and deletes unreferenced files when !dryRun.
func (l *LocalObjectStore) GC(_ context.Context, referencedKeys map[string]bool, dryRun bool) (GCReport, error) {
	report := GCReport{
		DryRun:     dryRun,
		OrphanKeys: []string{},
	}
	roots := []string{"public/media", "private"}
	for _, sub := range roots {
		rootDir := filepath.Join(l.BaseDir, filepath.FromSlash(sub))
		if _, err := os.Stat(rootDir); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			rel, rErr := filepath.Rel(l.BaseDir, p)
			if rErr != nil {
				return rErr
			}
			key := filepath.ToSlash(rel)
			report.Scanned++
			if referencedKeys[key] {
				return nil
			}
			report.OrphanCount++
			report.OrphanKeys = append(report.OrphanKeys, key)
			if !dryRun {
				if remErr := os.Remove(p); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
					return remErr
				}
				report.CleanedCount++
			}
			return nil
		}); err != nil {
			return report, err
		}
	}
	sort.Strings(report.OrphanKeys)
	return report, nil
}
