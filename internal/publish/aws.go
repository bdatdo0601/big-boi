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
		prevManaged = c.loadPreviousManagedKeys(ctx, bucketName)
	}()
	prepWG.Wait()
	if listErr != nil {
		return SiteSyncResult{}, listErr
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
		if strings.HasPrefix(key, ".") {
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

	type syncTask struct {
		isDelete bool
		key      string
	}
	totalTasks := len(toUpload) + len(toDelete)
	if totalTasks > 0 {
		taskCh := make(chan syncTask, totalTasks)
		for _, k := range toUpload {
			taskCh <- syncTask{key: k}
		}
		for _, k := range toDelete {
			taskCh <- syncTask{isDelete: true, key: k}
		}
		close(taskCh)

		workCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		var (
			mu       sync.Mutex
			firstErr error
			wg       sync.WaitGroup
		)
		workers := min(s3SyncConcurrency, totalTasks)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for task := range taskCh {
					if workCtx.Err() != nil {
						return
					}
					if !task.isDelete {
						body := localFiles[task.key]
						if _, putErr := c.Client.PutObject(workCtx, &s3.PutObjectInput{
							Bucket:       aws.String(bucketName),
							Key:          aws.String(task.key),
							Body:         bytes.NewReader(body),
							ContentType:  aws.String(inferContentType(task.key)),
							CacheControl: aws.String(inferCacheControl(task.key)),
						}); putErr != nil {
							mu.Lock()
							if firstErr == nil {
								firstErr = fmt.Errorf("put s3://%s/%s: %w", bucketName, task.key, putErr)
								cancel()
							}
							mu.Unlock()
							return
						}
						mu.Lock()
						res.UploadedFiles++
						res.ChangedPaths = append(res.ChangedPaths, "/"+strings.TrimSuffix(task.key, "index.html"))
						mu.Unlock()
					} else {
						if _, delErr := c.Client.DeleteObject(workCtx, &s3.DeleteObjectInput{
							Bucket: aws.String(bucketName),
							Key:    aws.String(task.key),
						}); delErr != nil {
							mu.Lock()
							if firstErr == nil {
								firstErr = fmt.Errorf("delete stale s3://%s/%s: %w", bucketName, task.key, delErr)
								cancel()
							}
							mu.Unlock()
							return
						}
						mu.Lock()
						res.DeletedFiles++
						res.ChangedPaths = append(res.ChangedPaths, "/"+strings.TrimSuffix(task.key, "index.html"))
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return res, firstErr
		}
		sort.Strings(res.ChangedPaths)
	}

	if res.UploadedFiles > 0 || res.DeletedFiles > 0 {
		manifestBytes, _ := json.Marshal(siteKeysManifest{Keys: keys})
		_, _ = c.Client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:       aws.String(bucketName),
			Key:          aws.String(s3SiteManifestKey),
			Body:         bytes.NewReader(manifestBytes),
			ContentType:  aws.String("application/json"),
			CacheControl: aws.String("no-store"),
		})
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

func (c *AWSS3SyncClient) loadPreviousManagedKeys(ctx context.Context, bucket string) map[string]bool {
	out, err := c.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(s3SiteManifestKey),
	})
	if err != nil {
		return map[string]bool{}
	}
	defer func() { _ = out.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(out.Body, 4<<20))
	if err != nil {
		return map[string]bool{}
	}
	var m siteKeysManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return map[string]bool{}
	}
	res := make(map[string]bool, len(m.Keys))
	for _, k := range m.Keys {
		res[k] = true
	}
	return res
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
	body := map[string]any{
		"channel": channel,
		"events":  []string{marshalCompact(payload)},
	}
	raw, _ := json.Marshal(body)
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

// Emit sends evt to Fleet's /v1/events endpoint.
func (e *HTTPFleetEventEmitter) Emit(ctx context.Context, evt FleetEventEnvelope) error {
	if e.FleetAPIURL == "" {
		return nil
	}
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
		return fmt.Errorf("fleet event emit HTTP %d", resp.StatusCode)
	}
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
	return "public, max-age=60"
}
