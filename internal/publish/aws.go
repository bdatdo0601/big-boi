package publish

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/bdatdo0601/big-boi/internal/fleethttp"
)

const (
	s3SiteManifestKey = ".bigboi-site-manifest.json"
	s3SyncConcurrency = 10
)

// S3API abstracts S3 operations needed for diff sync.
type S3API interface {
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
}

// AWSS3SyncClient diffs local MD5 hashes against remote S3 ETags and uploads only changed keys.
type AWSS3SyncClient struct {
	Client S3API
}

// NewAWSS3SyncClient initializes an S3 diff-sync client for region.
func NewAWSS3SyncClient(ctx context.Context, region string) (*AWSS3SyncClient, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &AWSS3SyncClient{Client: s3.NewFromConfig(cfg)}, nil
}

type siteKeysManifest struct {
	Keys []string `json:"keys"`
}

// SyncDirectory compares local built files against S3 ETags, uploads modified/new files,
// and deletes stale keys previously managed by Big Boi (preserving unmanaged legacy assets).
func (c *AWSS3SyncClient) SyncDirectory(ctx context.Context, localDir, bucketName string) (SiteSyncResult, error) {
	root := filepath.Clean(localDir)
	remoteETags := make(map[string]string)

	var (
		listErr     error
		manifestErr error
		prevManaged map[string]bool
		prepWG      sync.WaitGroup
	)
	prepWG.Add(2)
	go func() {
		defer prepWG.Done()
		var token *string
		for {
			out, err := c.Client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
				Bucket:            aws.String(bucketName),
				ContinuationToken: token,
			})
			if err != nil {
				listErr = err
				return
			}
			for _, obj := range out.Contents {
				if obj.Key != nil && obj.ETag != nil {
					remoteETags[*obj.Key] = strings.Trim(*obj.ETag, `"`)
				}
			}
			if out.IsTruncated == nil || !*out.IsTruncated {
				return
			}
			token = out.NextContinuationToken
		}
	}()
	go func() {
		defer prepWG.Done()
		prevManaged, manifestErr = c.loadPreviousManagedKeys(ctx, bucketName)
	}()
	prepWG.Wait()
	if listErr != nil {
		return SiteSyncResult{}, listErr
	}
	if manifestErr != nil {
		return SiteSyncResult{}, fmt.Errorf("load site manifest: %w", manifestErr)
	}

	localFiles := make(map[string][]byte)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rErr := filepath.Rel(root, path)
		if rErr != nil {
			return rErr
		}
		key := filepath.ToSlash(rel)
		if hasHiddenSegment(key) {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		localFiles[key] = raw
		return nil
	})
	if err != nil {
		return SiteSyncResult{}, err
	}

	keys := make([]string, 0, len(localFiles))
	for k := range localFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var res SiteSyncResult
	var toUpload []string
	for _, key := range keys {
		body := localFiles[key]
		sum := md5.Sum(body)
		localMD5 := hex.EncodeToString(sum[:])
		if remoteETags[key] == localMD5 {
			res.SkippedFiles++
			continue
		}
		toUpload = append(toUpload, key)
	}

	var toDelete []string
	for oldKey := range prevManaged {
		if _, keep := localFiles[oldKey]; keep || oldKey == s3SiteManifestKey {
			continue
		}
		// Never delete unmanaged legacy gallery media under /images/ or /assets/legacy/.
		if strings.HasPrefix(oldKey, "images/") || strings.HasPrefix(oldKey, "assets/legacy/") {
			continue
		}
		toDelete = append(toDelete, oldKey)
	}
	sort.Strings(toDelete)

	var (
		mu         sync.Mutex
		changedSet = make(map[string]bool)
	)

	// Phase 1: Uploads. Never delete stale keys if any upload fails.
	if len(toUpload) > 0 {
		uploadCh := make(chan string, len(toUpload))
		for _, k := range toUpload {
			uploadCh <- k
		}
		close(uploadCh)

		var (
			uploadErrs []error
			wg         sync.WaitGroup
		)
		workers := min(s3SyncConcurrency, len(toUpload))
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for key := range uploadCh {
					if ctx.Err() != nil {
						mu.Lock()
						uploadErrs = append(uploadErrs, fmt.Errorf("put s3://%s/%s: %w", bucketName, key, ctx.Err()))
						mu.Unlock()
						return
					}
					body := localFiles[key]
					if _, putErr := c.Client.PutObject(ctx, &s3.PutObjectInput{
						Bucket:       aws.String(bucketName),
						Key:          aws.String(key),
						Body:         bytes.NewReader(body),
						ContentType:  aws.String(inferContentType(key)),
						CacheControl: aws.String(inferCacheControl(key)),
					}); putErr != nil {
						mu.Lock()
						uploadErrs = append(uploadErrs, fmt.Errorf("put s3://%s/%s: %w", bucketName, key, putErr))
						mu.Unlock()
						continue
					}
					mu.Lock()
					res.UploadedFiles++
					recordChangedPathsForKey(changedSet, key)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if len(uploadErrs) > 0 {
			res.ChangedPaths = sortedKeys(changedSet)
			return res, errors.Join(uploadErrs...)
		}
	}

	// Phase 2: Stale managed key deletions (only after all uploads succeed).
	if len(toDelete) > 0 {
		deleteCh := make(chan string, len(toDelete))
		for _, k := range toDelete {
			deleteCh <- k
		}
		close(deleteCh)

		var (
			deleteErrs []error
			wg         sync.WaitGroup
		)
		workers := min(s3SyncConcurrency, len(toDelete))
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for key := range deleteCh {
					if ctx.Err() != nil {
						mu.Lock()
						deleteErrs = append(deleteErrs, fmt.Errorf("delete stale s3://%s/%s: %w", bucketName, key, ctx.Err()))
						mu.Unlock()
						return
					}
					if _, delErr := c.Client.DeleteObject(ctx, &s3.DeleteObjectInput{
						Bucket: aws.String(bucketName),
						Key:    aws.String(key),
					}); delErr != nil {
						mu.Lock()
						deleteErrs = append(deleteErrs, fmt.Errorf("delete stale s3://%s/%s: %w", bucketName, key, delErr))
						mu.Unlock()
						continue
					}
					mu.Lock()
					res.DeletedFiles++
					recordChangedPathsForKey(changedSet, key)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if len(deleteErrs) > 0 {
			res.ChangedPaths = sortedKeys(changedSet)
			return res, errors.Join(deleteErrs...)
		}
	}

	res.ChangedPaths = sortedKeys(changedSet)

	if res.UploadedFiles > 0 || res.DeletedFiles > 0 {
		manifestBytes, mErr := json.Marshal(siteKeysManifest{Keys: keys})
		if mErr != nil {
			return res, fmt.Errorf("marshal site manifest: %w", mErr)
		}
		if _, pErr := c.Client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:       aws.String(bucketName),
			Key:          aws.String(s3SiteManifestKey),
			Body:         bytes.NewReader(manifestBytes),
			ContentType:  aws.String("application/json"),
			CacheControl: aws.String("no-store"),
		}); pErr != nil {
			return res, fmt.Errorf("put site manifest s3://%s/%s: %w", bucketName, s3SiteManifestKey, pErr)
		}
	}

	return res, nil
}

// PutObject uploads one live JSON or asset payload directly to S3 with explicit Content-Type and Cache-Control.
func (c *AWSS3SyncClient) PutObject(ctx context.Context, bucketName, key, contentType, cacheControl string, data []byte) error {
	if c == nil || c.Client == nil || strings.TrimSpace(bucketName) == "" || bucketName == "UNCONFIGURED" {
		return nil
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = inferContentType(key)
	}
	if strings.TrimSpace(cacheControl) == "" {
		cacheControl = inferCacheControl(key)
	}
	_, err := c.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:       aws.String(bucketName),
		Key:          aws.String(key),
		Body:         bytes.NewReader(data),
		ContentType:  aws.String(contentType),
		CacheControl: aws.String(cacheControl),
	})
	return err
}

func hasHiddenSegment(key string) bool {
	for _, seg := range strings.Split(key, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func recordChangedPathsForKey(changedSet map[string]bool, key string) {
	if key == "index.html" {
		changedSet["/"] = true
		changedSet["/index.html"] = true
		return
	}
	if strings.HasSuffix(key, "/index.html") {
		changedSet["/"+strings.TrimSuffix(key, "index.html")] = true
		changedSet["/"+key] = true
		return
	}
	changedSet["/"+key] = true
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isS3NotFoundError(err error) bool {
	if err == nil {
		return false
	}
	var nsk *s3types.NoSuchKey
	if errors.As(err, &nsk) {
		return true
	}
	var apiErr interface{ ErrorCode() string }
	if errors.As(err, &apiErr) {
		code := apiErr.ErrorCode()
		if code == "NoSuchKey" || code == "NotFound" {
			return true
		}
	}
	var respErr interface{ HTTPStatusCode() int }
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
		return true
	}
	return false
}

func (c *AWSS3SyncClient) loadPreviousManagedKeys(ctx context.Context, bucket string) (map[string]bool, error) {
	out, err := c.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(s3SiteManifestKey),
	})
	if err != nil {
		if isS3NotFoundError(err) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	defer func() { _ = out.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(out.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var m siteKeysManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	res := make(map[string]bool, len(m.Keys))
	for _, k := range m.Keys {
		res[k] = true
	}
	return res, nil
}

// AWSCloudFrontInvalidator creates CloudFront invalidation batches.
type AWSCloudFrontInvalidator struct {
	client *cloudfront.Client
}

// NewAWSCloudFrontInvalidator creates a CloudFront invalidator for region.
func NewAWSCloudFrontInvalidator(ctx context.Context, region string) (*AWSCloudFrontInvalidator, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &AWSCloudFrontInvalidator{client: cloudfront.NewFromConfig(cfg)}, nil
}

// Invalidate submits a CloudFront invalidation batch for paths.
func (c *AWSCloudFrontInvalidator) Invalidate(ctx context.Context, distributionID string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	qty := int32(len(paths))
	_, err := c.client.CreateInvalidation(ctx, &cloudfront.CreateInvalidationInput{
		DistributionId: aws.String(distributionID),
		InvalidationBatch: &cftypes.InvalidationBatch{
			CallerReference: aws.String(fmt.Sprintf("big-boi-%d", time.Now().UnixNano())),
			Paths: &cftypes.Paths{
				Quantity: &qty,
				Items:    paths,
			},
		},
	})
	return err
}

// HTTPAppSyncPublisher sends live events to AppSync Events HTTP endpoint using IAM SigV4 (or API key fallback).
type HTTPAppSyncPublisher struct {
	HTTPDNS     string
	Region      string
	Credentials aws.CredentialsProvider
	APIKey      string
	HTTPClient  *http.Client
	Now         func() time.Time
}

// NewAWSAppSyncPublisher initializes an IAM SigV4-authenticated AppSync Events publisher.
func NewAWSAppSyncPublisher(ctx context.Context, httpDNS, region string) (*HTTPAppSyncPublisher, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &HTTPAppSyncPublisher{
		HTTPDNS:     httpDNS,
		Region:      cfg.Region,
		Credentials: cfg.Credentials,
		HTTPClient:  &http.Client{Timeout: 10 * time.Second},
	}, nil
}

// Publish sends one JSON event to an AppSync Events channel.
func (p *HTTPAppSyncPublisher) Publish(ctx context.Context, channel string, payload any) error {
	if p.HTTPDNS == "" || p.HTTPDNS == "UNCONFIGURED" {
		return errors.New("appsync endpoint not configured")
	}
	if p.Credentials == nil && p.APIKey == "" {
		return errors.New("appsync IAM credentials or API key not configured")
	}
	base := strings.TrimRight(p.HTTPDNS, "/")
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal appsync payload: %w", err)
	}
	body := map[string]any{
		"channel": channel,
		"events":  []string{string(payloadJSON)},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal appsync request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/event", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if p.Credentials != nil {
		creds, cErr := p.Credentials.Retrieve(ctx)
		if cErr != nil {
			return fmt.Errorf("retrieve AWS credentials for appsync: %w", cErr)
		}
		sum := sha256.Sum256(raw)
		payloadHash := hex.EncodeToString(sum[:])
		region := p.Region
		if region == "" {
			region = "us-east-1"
		}
		nowFn := p.Now
		if nowFn == nil {
			nowFn = func() time.Time { return time.Now().UTC() }
		}
		if sErr := v4.NewSigner().SignHTTP(ctx, creds, req, payloadHash, "appsync", region, nowFn()); sErr != nil {
			return fmt.Errorf("sign appsync request: %w", sErr)
		}
	} else {
		req.Header.Set("x-api-key", p.APIKey)
	}
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("appsync HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return nil
}

// HTTPFleetEventEmitter posts events to Fleet's /v1/events endpoint.
type HTTPFleetEventEmitter struct {
	FleetAPIURL string
	AdminToken  string
	TokenFile   string
	HTTPClient  *http.Client
}

// NewHTTPFleetEventEmitter creates a Fleet event emitter.
func NewHTTPFleetEventEmitter(fleetAPIURL, adminToken string) *HTTPFleetEventEmitter {
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	return &HTTPFleetEventEmitter{
		FleetAPIURL: strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/"),
		AdminToken:  strings.TrimSpace(adminToken),
		TokenFile:   tokenFile,
		HTTPClient:  &http.Client{Timeout: 10 * time.Second},
	}
}

// Emit normalizes evt to fleet.event.v1 defaults and sends it to Fleet's /v1/events endpoint.
func (e *HTTPFleetEventEmitter) Emit(ctx context.Context, evt FleetEventEnvelope) error {
	if e.FleetAPIURL == "" {
		return nil
	}
	evt = normalizeFleetEventEnvelope(evt)
	raw, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.FleetAPIURL+"/v1/events", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	tok := e.AdminToken
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN"))
	}
	if tok == "" && e.TokenFile != "" {
		if b, rErr := os.ReadFile(e.TokenFile); rErr == nil {
			tok = strings.TrimSpace(string(b))
		}
	}
	if tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, e.TokenFile)
	client := e.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(errBody))
		if msg != "" {
			return fmt.Errorf("fleet event emit HTTP %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("fleet event emit HTTP %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return nil
}

func inferContentType(key string) string {
	lowerKey := strings.ToLower(key)
	if strings.HasSuffix(lowerKey, "rss.xml") {
		return "application/rss+xml; charset=utf-8"
	}
	if strings.HasSuffix(lowerKey, "feed.json") {
		return "application/feed+json; charset=utf-8"
	}
	switch strings.ToLower(filepath.Ext(key)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".xml":
		return "application/xml; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".avif":
		return "image/avif"
	case ".gif":
		return "image/gif"
	case ".ico":
		return "image/x-icon"
	case ".pdf":
		return "application/pdf"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

func inferCacheControl(key string) string {
	if strings.HasPrefix(key, "assets/") || strings.HasPrefix(key, "images/") {
		return "public, max-age=31536000, immutable"
	}
	if key == "interest/rss.xml" || key == "interest/feed.json" {
		return "public, max-age=0, s-maxage=30, must-revalidate"
	}
	if strings.HasPrefix(key, "data/events/page-") && strings.HasSuffix(key, ".json") {
		return "public, max-age=0, s-maxage=5, must-revalidate"
	}
	return "public, max-age=60"
}

func normalizeFleetEventEnvelope(evt FleetEventEnvelope) FleetEventEnvelope {
	if strings.TrimSpace(evt.SchemaVersion) == "" {
		evt.SchemaVersion = FleetEventSchemaVersion
	}
	if strings.TrimSpace(evt.OccurredAt) == "" {
		evt.OccurredAt = time.Now().UTC().Format(time.RFC3339)
	}
	lowerType := strings.ToLower(strings.TrimSpace(evt.Type))
	if strings.TrimSpace(evt.Kind) == "" {
		switch {
		case strings.HasPrefix(lowerType, "bigboi.github.ci.") || strings.HasPrefix(lowerType, "bigboi.github.workflow_") || strings.HasPrefix(lowerType, "bigboi.github.check_"):
			evt.Kind = "ci"
		case strings.HasPrefix(lowerType, "bigboi.github.") || strings.HasPrefix(lowerType, "github."):
			evt.Kind = "vcs"
		case strings.HasPrefix(lowerType, "bigboi.imessage.") || strings.HasPrefix(lowerType, "bigboi.signal.") || strings.HasPrefix(lowerType, "bigboi.gmessages.") || strings.HasPrefix(lowerType, "slack."):
			evt.Kind = "conversation"
		default:
			evt.Kind = "custom"
		}
	}
	if strings.TrimSpace(evt.Visibility) == "" {
		if evt.Payload != nil {
			if priv, ok := evt.Payload["repo_private"].(bool); ok && priv {
				evt.Visibility = "private"
			} else if vis, ok := evt.Payload["visibility"].(string); ok && strings.TrimSpace(vis) != "" {
				evt.Visibility = strings.ToLower(strings.TrimSpace(vis))
			}
		}
		if evt.Visibility == "" && (strings.HasPrefix(lowerType, "bigboi.public.") || lowerType == "bigboi.post.published" || lowerType == "bigboi.doc.published") {
			evt.Visibility = "public"
		}
	}
	return evt
}
