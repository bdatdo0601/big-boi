package interest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	// PrivateFeedRSSKey is the private backup S3 object key for the merged RSS 2.0 feed.
	PrivateFeedRSSKey = "private-feeds/interest/rss.xml"
	// PrivateFeedJSONKey is the private backup S3 object key for the merged JSON Feed 1.1.
	PrivateFeedJSONKey = "private-feeds/interest/feed.json"
	defaultSyncDebounce = time.Second
)

// ObjectPutter uploads single small feed objects to S3.
type ObjectPutter interface {
	PutObject(ctx context.Context, bucketName, key, contentType, cacheControl string, data []byte) error
}

// PrivateFeedSyncer debounces and uploads merged RSS/JSON feeds to the private backup S3 bucket.
type PrivateFeedSyncer struct {
	repo         *store.Repository
	putter       ObjectPutter
	bucket       string
	fleetFetcher FleetEventsFetcher
	feedBaseURL  string
	debounce     time.Duration
	nowFn        func() time.Time

	syncMu     sync.Mutex
	lastHashes map[string]string

	timerMu sync.Mutex
	timer   *time.Timer
}

// SyncResult reports which private feed objects were uploaded during SyncNow.
type SyncResult struct {
	ItemCount    int  `json:"itemCount"`
	UploadedRSS  bool `json:"uploadedRss"`
	UploadedJSON bool `json:"uploadedJson"`
}

// NewPrivateFeedSyncer creates a PrivateFeedSyncer targeting bucket. Returns nil if putter or bucket is unconfigured.
func NewPrivateFeedSyncer(
	repo *store.Repository,
	putter ObjectPutter,
	bucket string,
	fleetFetcher FleetEventsFetcher,
	feedBaseURL string,
) *PrivateFeedSyncer {
	cleanBucket := strings.TrimSpace(bucket)
	if repo == nil || putter == nil || cleanBucket == "" || cleanBucket == "UNCONFIGURED" {
		return nil
	}
	return &PrivateFeedSyncer{
		repo:         repo,
		putter:       putter,
		bucket:       cleanBucket,
		fleetFetcher: fleetFetcher,
		feedBaseURL:  feedBaseURL,
		debounce:     defaultSyncDebounce,
		nowFn:        func() time.Time { return time.Now().UTC() },
		lastHashes:   make(map[string]string),
	}
}

// Schedule triggers a debounced private feed sync to S3.
func (s *PrivateFeedSyncer) Schedule() {
	if s == nil {
		return
	}
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(s.debounce, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = s.SyncNow(ctx)
	})
}

// SyncNow builds the merged feed stream and uploads changed RSS/JSON objects to the private backup bucket.
func (s *PrivateFeedSyncer) SyncNow(ctx context.Context) (SyncResult, error) {
	if s == nil {
		return SyncResult{}, nil
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	now := s.nowFn()
	stream, err := BuildMergedStream(ctx, s.repo, BuildOptions{
		ForcePublicOnly: false,
		FeedBaseURL:     s.feedBaseURL,
		FleetFetcher:    s.fleetFetcher,
		Now:             now,
	})
	if err != nil {
		return SyncResult{}, err
	}

	baseOrigin := strings.TrimRight(firstNonEmpty(s.feedBaseURL, "https://datbdo.com"), "/")
	rssBytes, err := RenderRSSXML(stream, baseOrigin+"/api/interest/rss.xml", 0)
	if err != nil {
		return SyncResult{}, err
	}
	jsonBytes, err := RenderJSONFeed(stream, baseOrigin+"/api/interest/feed.json", 0)
	if err != nil {
		return SyncResult{}, err
	}

	res := SyncResult{ItemCount: len(stream.Items)}

	rssHash := contentHashExcludingBuildDate(rssBytes)
	if s.lastHashes[PrivateFeedRSSKey] != rssHash {
		if err := s.putter.PutObject(
			ctx,
			s.bucket,
			PrivateFeedRSSKey,
			"application/rss+xml; charset=utf-8",
			"private, no-store",
			rssBytes,
		); err != nil {
			return res, err
		}
		s.lastHashes[PrivateFeedRSSKey] = rssHash
		res.UploadedRSS = true
	}

	jsonHash := contentHashExcludingGeneratedAt(jsonBytes)
	if s.lastHashes[PrivateFeedJSONKey] != jsonHash {
		if err := s.putter.PutObject(
			ctx,
			s.bucket,
			PrivateFeedJSONKey,
			"application/feed+json; charset=utf-8",
			"private, no-store",
			jsonBytes,
		); err != nil {
			return res, err
		}
		s.lastHashes[PrivateFeedJSONKey] = jsonHash
		res.UploadedJSON = true
	}

	return res, nil
}

func contentHashExcludingBuildDate(rss []byte) string {
	text := string(rss)
	if start := strings.Index(text, "<lastBuildDate>"); start >= 0 {
		if end := strings.Index(text[start:], "</lastBuildDate>"); end >= 0 {
			text = text[:start] + text[start+end+len("</lastBuildDate>"):]
		}
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func contentHashExcludingGeneratedAt(rawJSON []byte) string {
	lines := strings.Split(string(rawJSON), "\n")
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, `"generated_at":`) {
			continue
		}
		filtered = append(filtered, line)
	}
	sum := sha256.Sum256([]byte(strings.Join(filtered, "\n")))
	return hex.EncodeToString(sum[:])
}
