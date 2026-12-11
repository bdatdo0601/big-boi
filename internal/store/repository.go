package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

const masterPortfolioRecordID = "master"

// KnowledgeHit represents one search result returned to Studio or MCP.
type KnowledgeHit struct {
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
	Title      string `json:"title"`
	Snippet    string `json:"snippet"`
	Score      int    `json:"score"`
}

// Repository provides typed domain CRUD on top of a Store.
type Repository struct {
	store Store
}

// NewRepository wraps a Store with typed collection accessors.
func NewRepository(s Store) *Repository {
	return &Repository{store: s}
}

// Store returns the underlying Store.
func (r *Repository) Store() Store {
	return r.store
}

// SHA256Hex returns the lowercase hex SHA-256 digest of text.
func SHA256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func decodeRecord[T any](rec Record) (T, error) {
	var out T
	if err := json.Unmarshal(rec.Data, &out); err != nil {
		return out, fmt.Errorf("decode %s/%s: %w", rec.Collection, rec.ID, err)
	}
	return out, nil
}

func listAllRecords(ctx context.Context, s Store, collection string, filters map[string]string) ([]Record, error) {
	const pageLimit = 500
	var all []Record
	for offset := 0; ; offset += pageLimit {
		chunk, err := s.List(ctx, collection, ListOptions{
			Filters: filters,
			Limit:   pageLimit,
			Offset:  offset,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, chunk...)
		if len(chunk) < pageLimit {
			break
		}
	}
	return all, nil
}

// GetPortfolio fetches the master portfolio and its SHA-256 content hash, or nil when uninitialized.
func (r *Repository) GetPortfolio(ctx context.Context) (*model.MasterPortfolio, string, error) {
	rec, err := r.store.Get(ctx, CollectionPortfolio, masterPortfolioRecordID)
	if errors.Is(err, ErrNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	p, err := decodeRecord[model.MasterPortfolio](rec)
	if err != nil {
		return nil, "", err
	}
	return &p, SHA256Hex(string(rec.Data)), nil
}

// SavePortfolio persists the master portfolio and returns its SHA-256 content hash.
func (r *Repository) SavePortfolio(ctx context.Context, p model.MasterPortfolio) (string, error) {
	if p.SchemaVersion == "" {
		p.SchemaVersion = "2.0.0"
	}
	rec, err := r.store.Upsert(ctx, CollectionPortfolio, masterPortfolioRecordID, p)
	if err != nil {
		return "", err
	}
	return SHA256Hex(string(rec.Data)), nil
}

// ListPosts lists posts sorted newest-first, optionally filtering to published only.
func (r *Repository) ListPosts(ctx context.Context, publishedOnly bool) ([]model.Post, error) {
	var filters map[string]string
	if publishedOnly {
		filters = map[string]string{"published": "true"}
	}
	recs, err := listAllRecords(ctx, r.store, CollectionPosts, filters)
	if err != nil {
		return nil, err
	}
	out := make([]model.Post, 0, len(recs))
	for _, rec := range recs {
		p, err := decodeRecord[model.Post](rec)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		di := strings.TrimSpace(out[i].PublishedAt)
		if di == "" {
			di = strings.TrimSpace(out[i].UpdatedAt)
		}
		dj := strings.TrimSpace(out[j].PublishedAt)
		if dj == "" {
			dj = strings.TrimSpace(out[j].UpdatedAt)
		}
		if cmp := compareTimestampsDesc(di, dj); cmp != 0 {
			return cmp < 0
		}
		if cmp := compareTimestampsDesc(out[i].UpdatedAt, out[j].UpdatedAt); cmp != 0 {
			return cmp < 0
		}
		if out[i].Slug != out[j].Slug {
			return out[i].Slug < out[j].Slug
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GetPost fetches one post by ID or slug.
func (r *Repository) GetPost(ctx context.Context, idOrSlug string) (*model.Post, error) {
	rec, err := r.store.Get(ctx, CollectionPosts, idOrSlug)
	if err == nil {
		p, decErr := decodeRecord[model.Post](rec)
		if decErr != nil {
			return nil, decErr
		}
		return &p, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	posts, listErr := r.ListPosts(ctx, false)
	if listErr != nil {
		return nil, listErr
	}
	for i := range posts {
		if posts[i].ID == idOrSlug || posts[i].Slug == idOrSlug {
			return &posts[i], nil
		}
	}
	return nil, nil
}

// UpsertPost validates and saves a post record.
func (r *Repository) UpsertPost(ctx context.Context, p model.Post) (model.Post, error) {
	if p.Kind == "" {
		p.Kind = "article"
	}
	if p.Source == "" {
		p.Source = "studio"
	}
	if p.Status == "" {
		if p.Published {
			p.Status = "published"
		} else {
			p.Status = "draft"
		}
	}
	rec, err := r.store.Upsert(ctx, CollectionPosts, p.ID, p)
	if err != nil {
		return model.Post{}, err
	}
	return decodeRecord[model.Post](rec)
}

// DeletePost removes a post record by ID.
func (r *Repository) DeletePost(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionPosts, id)
}

// MarkPostsPublished clears hasUnpublishedChanges on published posts.
func (r *Repository) MarkPostsPublished(ctx context.Context, publishedAt string) error {
	posts, err := r.ListPosts(ctx, true)
	if err != nil {
		return err
	}
	for _, p := range posts {
		if !p.HasUnpublishedChanges && p.PublishedAt != "" {
			continue
		}
		p.HasUnpublishedChanges = false
		if p.PublishedAt == "" {
			p.PublishedAt = publishedAt
		}
		if _, err := r.UpsertPost(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// ListDocs lists all docs sorted by slug.
func (r *Repository) ListDocs(ctx context.Context) ([]model.Doc, error) {
	recs, err := listAllRecords(ctx, r.store, CollectionDocs, nil)
	if err != nil {
		return nil, err
	}
	out := make([]model.Doc, 0, len(recs))
	for _, rec := range recs {
		d, err := decodeRecord[model.Doc](rec)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}

// UpsertDoc saves a doc record using its ID as the store key.
func (r *Repository) UpsertDoc(ctx context.Context, d model.Doc) (model.Doc, error) {
	if d.Category == "" {
		d.Category = "root"
	}
	rec, err := r.store.Upsert(ctx, CollectionDocs, d.ID, d)
	if err != nil {
		return model.Doc{}, err
	}
	return decodeRecord[model.Doc](rec)
}

// DeleteDoc removes one doc record by ID.
func (r *Repository) DeleteDoc(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionDocs, id)
}

// ListResumeVariants returns all resume variants sorted newest-first.
func (r *Repository) ListResumeVariants(ctx context.Context) ([]model.ResumeVariant, error) {
	recs, err := listAllRecords(ctx, r.store, CollectionResumeVariants, nil)
	if err != nil {
		return nil, err
	}
	out := make([]model.ResumeVariant, 0, len(recs))
	for _, rec := range recs {
		rv, err := decodeRecord[model.ResumeVariant](rec)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsPublicDefault != out[j].IsPublicDefault {
			return out[i].IsPublicDefault
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

// GetResumeVariant fetches one resume variant by ID or slug.
func (r *Repository) GetResumeVariant(ctx context.Context, idOrSlug string) (*model.ResumeVariant, error) {
	rec, err := r.store.Get(ctx, CollectionResumeVariants, idOrSlug)
	if err == nil {
		rv, decErr := decodeRecord[model.ResumeVariant](rec)
		if decErr != nil {
			return nil, decErr
		}
		return &rv, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	variants, listErr := r.ListResumeVariants(ctx)
	if listErr != nil {
		return nil, listErr
	}
	for i := range variants {
		if variants[i].ID == idOrSlug || variants[i].Slug == idOrSlug {
			return &variants[i], nil
		}
	}
	return nil, nil
}

// GetPublicDefaultResume returns the variant marked isPublicDefault, or nil.
func (r *Repository) GetPublicDefaultResume(ctx context.Context) (*model.ResumeVariant, error) {
	variants, err := r.ListResumeVariants(ctx)
	if err != nil {
		return nil, err
	}
	for i := range variants {
		if variants[i].IsPublicDefault {
			return &variants[i], nil
		}
	}
	return nil, nil
}

// UpsertResumeVariant saves a resume variant; when IsPublicDefault is true, unpins others.
func (r *Repository) UpsertResumeVariant(ctx context.Context, rv model.ResumeVariant) (model.ResumeVariant, error) {
	if rv.Name == "" {
		rv.Name = rv.Slug
	}
	if rv.IsPublicDefault {
		existing, err := r.ListResumeVariants(ctx)
		if err != nil {
			return model.ResumeVariant{}, err
		}
		for _, prev := range existing {
			if prev.ID != rv.ID && prev.IsPublicDefault {
				prev.IsPublicDefault = false
				if _, uErr := r.store.Upsert(ctx, CollectionResumeVariants, prev.ID, prev); uErr != nil {
					return model.ResumeVariant{}, uErr
				}
			}
		}
	}
	rec, err := r.store.Upsert(ctx, CollectionResumeVariants, rv.ID, rv)
	if err != nil {
		return model.ResumeVariant{}, err
	}
	return decodeRecord[model.ResumeVariant](rec)
}

// DeleteResumeVariant deletes one resume variant by ID.
func (r *Repository) DeleteResumeVariant(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionResumeVariants, id)
}

// ListReferences lists references, optionally filtering by visibility ("public" or "private").
func (r *Repository) ListReferences(ctx context.Context, visibility string) ([]model.Reference, error) {
	var filters map[string]string
	if visibility != "" {
		filters = map[string]string{"visibility": visibility}
	}
	recs, err := listAllRecords(ctx, r.store, CollectionReferences, filters)
	if err != nil {
		return nil, err
	}
	out := make([]model.Reference, 0, len(recs))
	for _, rec := range recs {
		ref, err := decodeRecord[model.Reference](rec)
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

// GetReference fetches a reference by ID.
func (r *Repository) GetReference(ctx context.Context, id string) (*model.Reference, error) {
	rec, err := r.store.Get(ctx, CollectionReferences, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ref, err := decodeRecord[model.Reference](rec)
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// UpsertReference saves a reference and keeps Read synced with ReadState.
func (r *Repository) UpsertReference(ctx context.Context, ref model.Reference) (model.Reference, error) {
	if ref.Source == "" {
		ref.Source = "studio"
	}
	if ref.ReadState == "" {
		ref.ReadState = "unread"
	}
	if ref.Visibility == "" {
		ref.Visibility = "private"
	}
	ref.Read = ref.ReadState == "archived"
	rec, err := r.store.Upsert(ctx, CollectionReferences, ref.ID, ref)
	if err != nil {
		return model.Reference{}, err
	}
	return decodeRecord[model.Reference](rec)
}

// DeleteReference deletes one reference by ID.
func (r *Repository) DeleteReference(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionReferences, id)
}

// FindReferenceByURL scans references and returns the first entry whose normalized URL matches.
func (r *Repository) FindReferenceByURL(ctx context.Context, rawURL string) (*model.Reference, error) {
	target := model.NormalizeReferenceURL(rawURL)
	if target == "" {
		return nil, nil
	}
	refs, err := r.ListReferences(ctx, "")
	if err != nil {
		return nil, err
	}
	for i := range refs {
		if model.NormalizeReferenceURL(refs[i].URL) == target {
			return &refs[i], nil
		}
	}
	return nil, nil
}

// ListEvents returns events sorted newest-first; set publicOnly=true for public feed.
func (r *Repository) ListEvents(ctx context.Context, publicOnly bool) ([]model.Event, error) {
	var filters map[string]string
	if publicOnly {
		filters = map[string]string{"public": "true"}
	}
	recs, err := listAllRecords(ctx, r.store, CollectionEvents, filters)
	if err != nil {
		return nil, err
	}
	out := make([]model.Event, 0, len(recs))
	for _, rec := range recs {
		evt, err := decodeRecord[model.Event](rec)
		if err != nil {
			return nil, err
		}
		out = append(out, evt)
	}
	sort.Slice(out, func(i, j int) bool {
		if cmp := compareTimestampsDesc(out[i].Timestamp, out[j].Timestamp); cmp != 0 {
			return cmp < 0
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func parseFlexibleTimestamp(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, trimmed); err == nil {
			return ts.UTC(), true
		}
	}
	return time.Time{}, false
}

func compareTimestampsDesc(a, b string) int {
	ti, okI := parseFlexibleTimestamp(a)
	tj, okJ := parseFlexibleTimestamp(b)
	switch {
	case okI && okJ:
		if ti.After(tj) {
			return -1
		}
		if ti.Before(tj) {
			return 1
		}
		return 0
	case okI && !okJ:
		return -1
	case !okI && okJ:
		return 1
	default:
		sa := strings.TrimSpace(a)
		sb := strings.TrimSpace(b)
		if sa > sb {
			return -1
		}
		if sa < sb {
			return 1
		}
		return 0
	}
}

// UpsertEvent saves one event record.
func (r *Repository) UpsertEvent(ctx context.Context, evt model.Event) (model.Event, error) {
	rec, err := r.store.Upsert(ctx, CollectionEvents, evt.ID, evt)
	if err != nil {
		return model.Event{}, err
	}
	return decodeRecord[model.Event](rec)
}

// GetEvent fetches one event record by ID.
func (r *Repository) GetEvent(ctx context.Context, id string) (*model.Event, error) {
	rec, err := r.store.Get(ctx, CollectionEvents, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	evt, err := decodeRecord[model.Event](rec)
	if err != nil {
		return nil, err
	}
	return &evt, nil
}

// DeleteEvent deletes one event record by ID.
func (r *Repository) DeleteEvent(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionEvents, id)
}

// ListEventRules lists all event curation rules ordered by priority descending.
func (r *Repository) ListEventRules(ctx context.Context) ([]model.EventRule, error) {
	recs, err := listAllRecords(ctx, r.store, CollectionEventRules, nil)
	if err != nil {
		return nil, err
	}
	out := make([]model.EventRule, 0, len(recs))
	for _, rec := range recs {
		rule, decErr := decodeRecord[model.EventRule](rec)
		if decErr != nil {
			return nil, decErr
		}
		out = append(out, rule)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// UpsertEventRule saves one event rule record.
func (r *Repository) UpsertEventRule(ctx context.Context, rule model.EventRule) (model.EventRule, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(rule.CreatedAt) == "" {
		rule.CreatedAt = now
	}
	rule.UpdatedAt = now
	rec, err := r.store.Upsert(ctx, CollectionEventRules, rule.ID, rule)
	if err != nil {
		return model.EventRule{}, err
	}
	return decodeRecord[model.EventRule](rec)
}

// DeleteEventRule removes an event rule record by ID.
func (r *Repository) DeleteEventRule(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionEventRules, id)
}

// ListArtifacts lists artifacts, optionally filtering by visibility.
func (r *Repository) ListArtifacts(ctx context.Context, visibility string) ([]model.Artifact, error) {
	var filters map[string]string
	if visibility != "" {
		filters = map[string]string{"visibility": visibility}
	}
	recs, err := listAllRecords(ctx, r.store, CollectionArtifacts, filters)
	if err != nil {
		return nil, err
	}
	out := make([]model.Artifact, 0, len(recs))
	for _, rec := range recs {
		art, err := decodeRecord[model.Artifact](rec)
		if err != nil {
			return nil, err
		}
		out = append(out, art)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out, nil
}

// GetArtifactByKey finds an artifact matching asset://<id> or ID.
func (r *Repository) GetArtifactByKey(ctx context.Context, assetKey string) (*model.Artifact, error) {
	raw := strings.TrimSpace(assetKey)
	if raw == "" {
		return nil, nil
	}
	trimmed := strings.TrimPrefix(raw, "asset://")
	if trimmed != "" {
		rec, err := r.store.Get(ctx, CollectionArtifacts, trimmed)
		if err == nil {
			art, decErr := decodeRecord[model.Artifact](rec)
			if decErr != nil {
				return nil, decErr
			}
			return &art, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	all, err := r.ListArtifacts(ctx, "")
	if err != nil {
		return nil, err
	}
	normalizedKey := "asset://" + trimmed
	for i := range all {
		if all[i].AssetKey == raw || all[i].AssetKey == normalizedKey || all[i].ID == raw || all[i].ID == trimmed {
			return &all[i], nil
		}
	}
	return nil, nil
}

// SaveArtifact saves one artifact record.
func (r *Repository) SaveArtifact(ctx context.Context, art model.Artifact) (model.Artifact, error) {
	if art.Visibility == "" {
		art.Visibility = "private"
	}
	rec, err := r.store.Upsert(ctx, CollectionArtifacts, art.ID, art)
	if err != nil {
		return model.Artifact{}, err
	}
	return decodeRecord[model.Artifact](rec)
}

// DeleteArtifact removes one artifact record by ID.
func (r *Repository) DeleteArtifact(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionArtifacts, id)
}

// ListMediaReviews lists all media review items sorted by added date desc, priority desc, title asc.
func (r *Repository) ListMediaReviews(ctx context.Context) ([]model.MediaReview, error) {
	recs, err := listAllRecords(ctx, r.store, CollectionMediaReviews, nil)
	if err != nil {
		return nil, err
	}
	out := make([]model.MediaReview, 0, len(recs))
	for _, rec := range recs {
		mr, decErr := decodeRecord[model.MediaReview](rec)
		if decErr != nil {
			return nil, decErr
		}
		out = append(out, mr)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AddedDate != out[j].AddedDate {
			return out[i].AddedDate > out[j].AddedDate
		}
		pi, pj := 0, 0
		if out[i].Priority != nil {
			pi = *out[i].Priority
		}
		if out[j].Priority != nil {
			pj = *out[j].Priority
		}
		if pi != pj {
			return pi > pj
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
}

// GetMediaReview fetches one media review by ID or slug.
func (r *Repository) GetMediaReview(ctx context.Context, idOrSlug string) (*model.MediaReview, error) {
	rec, err := r.store.Get(ctx, CollectionMediaReviews, idOrSlug)
	if err == nil {
		mr, decErr := decodeRecord[model.MediaReview](rec)
		if decErr != nil {
			return nil, decErr
		}
		return &mr, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	items, listErr := r.ListMediaReviews(ctx)
	if listErr != nil {
		return nil, listErr
	}
	for i := range items {
		if items[i].ID == idOrSlug || items[i].Slug == idOrSlug {
			return &items[i], nil
		}
	}
	return nil, nil
}

// UpsertMediaReview validates and saves a media review record.
func (r *Repository) UpsertMediaReview(ctx context.Context, mr model.MediaReview) (model.MediaReview, error) {
	if mr.MediaType == "" {
		mr.MediaType = "Media"
	}
	if mr.Status == "" {
		switch {
		case mr.Consumed:
			mr.Status = "consumed"
		case mr.Started:
			mr.Status = "started"
		default:
			mr.Status = "queued"
		}
	}
	if strings.TrimSpace(mr.UpdatedAt) == "" {
		mr.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	rec, err := r.store.Upsert(ctx, CollectionMediaReviews, mr.ID, mr)
	if err != nil {
		return model.MediaReview{}, err
	}
	return decodeRecord[model.MediaReview](rec)
}

// DeleteMediaReview removes one media review record by ID.
func (r *Repository) DeleteMediaReview(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionMediaReviews, id)
}

const defaultInterestConfigID = "default"

// GetInterestConfig returns the stored Interest Stream configuration, or defaults when uninitialized.
func (r *Repository) GetInterestConfig(ctx context.Context) (model.InterestConfig, error) {
	rec, err := r.store.Get(ctx, CollectionInterestConfig, defaultInterestConfigID)
	if errors.Is(err, ErrNotFound) {
		return model.DefaultInterestConfig(time.Now().UTC().Format(time.RFC3339)), nil
	}
	if err != nil {
		return model.InterestConfig{}, err
	}
	cfg, err := decodeRecord[model.InterestConfig](rec)
	if err != nil {
		return model.InterestConfig{}, err
	}
	if cfg.ID == "" {
		cfg.ID = defaultInterestConfigID
	}
	if cfg.Title == "" {
		cfg.Title = "Interest Stream"
	}
	if cfg.Visibility == "" {
		cfg.Visibility = "private"
	}
	if cfg.MaxItems < 10 {
		cfg.MaxItems = 50
	} else if cfg.MaxItems > 200 {
		cfg.MaxItems = 200
	}
	if cfg.PollIntervalMinutes < 5 {
		cfg.PollIntervalMinutes = 15
	} else if cfg.PollIntervalMinutes > 1440 {
		cfg.PollIntervalMinutes = 1440
	}
	return cfg, nil
}

// SaveInterestConfig validates and persists the Interest Stream configuration.
func (r *Repository) SaveInterestConfig(ctx context.Context, cfg model.InterestConfig) (model.InterestConfig, error) {
	cfg.ID = defaultInterestConfigID
	if strings.TrimSpace(cfg.Title) == "" {
		cfg.Title = "Interest Stream"
	}
	if cfg.Visibility != "public" {
		cfg.Visibility = "private"
	}
	if cfg.MaxItems < 10 {
		cfg.MaxItems = 10
	} else if cfg.MaxItems > 200 {
		cfg.MaxItems = 200
	}
	if cfg.PollIntervalMinutes < 5 {
		cfg.PollIntervalMinutes = 5
	} else if cfg.PollIntervalMinutes > 1440 {
		cfg.PollIntervalMinutes = 1440
	}
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	rec, err := r.store.Upsert(ctx, CollectionInterestConfig, cfg.ID, cfg)
	if err != nil {
		return model.InterestConfig{}, err
	}
	return decodeRecord[model.InterestConfig](rec)
}

// ListFeedSources returns all configured external RSS/Atom/JSON feed sources sorted by name.
func (r *Repository) ListFeedSources(ctx context.Context) ([]model.FeedSource, error) {
	recs, err := listAllRecords(ctx, r.store, CollectionFeedSources, nil)
	if err != nil {
		return nil, err
	}
	out := make([]model.FeedSource, 0, len(recs))
	for _, rec := range recs {
		src, decErr := decodeRecord[model.FeedSource](rec)
		if decErr != nil {
			return nil, decErr
		}
		out = append(out, src)
	}
	sort.Slice(out, func(i, j int) bool {
		ni := strings.ToLower(out[i].Name)
		nj := strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GetFeedSource fetches one feed source by ID.
func (r *Repository) GetFeedSource(ctx context.Context, id string) (*model.FeedSource, error) {
	rec, err := r.store.Get(ctx, CollectionFeedSources, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	src, err := decodeRecord[model.FeedSource](rec)
	if err != nil {
		return nil, err
	}
	return &src, nil
}

// UpsertFeedSource persists one feed source record.
func (r *Repository) UpsertFeedSource(ctx context.Context, src model.FeedSource) (model.FeedSource, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(src.CreatedAt) == "" {
		src.CreatedAt = now
	}
	src.UpdatedAt = now
	rec, err := r.store.Upsert(ctx, CollectionFeedSources, src.ID, src)
	if err != nil {
		return model.FeedSource{}, err
	}
	return decodeRecord[model.FeedSource](rec)
}

// DeleteFeedSource removes one feed source record by ID.
func (r *Repository) DeleteFeedSource(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionFeedSources, id)
}

// ListFeedItems returns cached feed items sorted newest-first, optionally filtered by sourceID.
func (r *Repository) ListFeedItems(ctx context.Context, sourceID string) ([]model.FeedItem, error) {
	var filters map[string]string
	if strings.TrimSpace(sourceID) != "" {
		filters = map[string]string{"sourceId": strings.TrimSpace(sourceID)}
	}
	recs, err := listAllRecords(ctx, r.store, CollectionFeedItems, filters)
	if err != nil {
		return nil, err
	}
	out := make([]model.FeedItem, 0, len(recs))
	for _, rec := range recs {
		item, decErr := decodeRecord[model.FeedItem](rec)
		if decErr != nil {
			return nil, decErr
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if cmp := compareTimestampsDesc(out[i].PublishedAt, out[j].PublishedAt); cmp != 0 {
			return cmp < 0
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GetFeedItem fetches one cached feed item by ID.
func (r *Repository) GetFeedItem(ctx context.Context, id string) (*model.FeedItem, error) {
	rec, err := r.store.Get(ctx, CollectionFeedItems, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item, err := decodeRecord[model.FeedItem](rec)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// UpsertFeedItem persists one cached feed item record.
func (r *Repository) UpsertFeedItem(ctx context.Context, item model.FeedItem) (model.FeedItem, error) {
	rec, err := r.store.Upsert(ctx, CollectionFeedItems, item.ID, item)
	if err != nil {
		return model.FeedItem{}, err
	}
	return decodeRecord[model.FeedItem](rec)
}

// DeleteFeedItem removes one cached feed item by ID.
func (r *Repository) DeleteFeedItem(ctx context.Context, id string) error {
	return r.store.Delete(ctx, CollectionFeedItems, id)
}

// DeleteFeedItemsBySource removes all cached feed items belonging to sourceID.
func (r *Repository) DeleteFeedItemsBySource(ctx context.Context, sourceID string) error {
	items, err := r.ListFeedItems(ctx, sourceID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if delErr := r.store.Delete(ctx, CollectionFeedItems, item.ID); delErr != nil && !errors.Is(delErr, ErrNotFound) {
			return delErr
		}
	}
	return nil
}

// KnowledgeSearch searches across collections using the underlying FTS5 store.
func (r *Repository) KnowledgeSearch(ctx context.Context, query string, limit int) ([]KnowledgeHit, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return []KnowledgeHit{}, nil
	}
	if limit <= 0 {
		limit = 15
	}
	recs, err := r.store.Search(ctx, SearchOptions{
		Query: trimmed,
		Limit: limit,
	})
	if err != nil {
		return nil, err
	}
	hits := make([]KnowledgeHit, 0, len(recs))
	for idx, rec := range recs {
		var meta struct {
			Title   string `json:"title"`
			Summary string `json:"summary"`
			Notes   string `json:"notes"`
			Body    string `json:"body"`
			Name    string `json:"name"`
		}
		_ = json.Unmarshal(rec.Data, &meta)
		title := meta.Title
		if title == "" {
			title = meta.Name
		}
		if title == "" {
			title = rec.ID
		}
		snippet := meta.Summary
		if snippet == "" {
			snippet = meta.Notes
		}
		if snippet == "" {
			snippet = meta.Body
		}
		if runes := []rune(snippet); len(runes) > 180 {
			snippet = string(runes[:180])
		}
		hits = append(hits, KnowledgeHit{
			EntityType: rec.Collection,
			EntityID:   rec.ID,
			Title:      title,
			Snippet:    snippet,
			Score:      len(recs) - idx,
		})
	}
	return hits, nil
}
