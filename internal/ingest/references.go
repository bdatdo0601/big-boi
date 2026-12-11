package ingest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

// SaveReferenceInput describes a reference capture request from Studio, PWA share-target, Discord, or MCP.
type SaveReferenceInput struct {
	URL        string
	Title      string
	Note       string
	Tags       []string
	Category   string
	Visibility string
	Source     string
}

// ReferenceServiceDeps wires repository, scraper, and enricher dependencies.
type ReferenceServiceDeps struct {
	Repo        *store.Repository
	Enricher    ReferenceEnricher
	HTTPClient  *http.Client
	IDGenerator func() string
	Now         func() time.Time
}

// EnrichBatchResult reports batch auto-tagging and re-scrape outcomes.
type EnrichBatchResult struct {
	Processed     int  `json:"processed"`
	Updated       int  `json:"updated"`
	Skipped       int  `json:"skipped"`
	Failed        int  `json:"failed"`
	PublicChanged bool `json:"-"`
}

func defaultRefID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "ref-" + hex.EncodeToString(b[:])
}

func collectExistingRefTags(ctx context.Context, repo *store.Repository) []string {
	refs, err := repo.ListReferences(ctx, "")
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, r := range refs {
		for _, t := range r.Tags {
			if norm := normalizeDotTag(t); norm != "" && !seen[norm] {
				seen[norm] = true
				out = append(out, norm)
			}
		}
	}
	sort.Strings(out)
	return out
}

func sanitizeReferenceSource(src, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "mobile-share", "share-target", "discord", "studio", "assistant", "obsidian", "import":
		return strings.ToLower(strings.TrimSpace(src))
	default:
		return fallback
	}
}

func resolveEnricher(deps ReferenceServiceDeps) ReferenceEnricher {
	if deps.Enricher != nil {
		return deps.Enricher
	}
	return NewReferenceEnricher(EnrichConfig{
		HTTPClient: deps.HTTPClient,
		ZDR:        true,
	})
}

// SaveAndEnrichReference normalizes URLs, deduplicates against existing references,
// scrapes metadata, runs deterministic -> Jev -> LLM enrichment, and persists to Repo.
func SaveAndEnrichReference(
	ctx context.Context,
	deps ReferenceServiceDeps,
	in SaveReferenceInput,
) (model.Reference, bool, error) {
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	nowISO := nowFn().UTC().Format(time.RFC3339)

	idGen := deps.IDGenerator
	if idGen == nil {
		idGen = defaultRefID
	}

	rawURL := strings.TrimSpace(in.URL)
	normURL := NormalizeURL(rawURL)

	var existing *model.Reference
	if normURL != "" {
		found, err := deps.Repo.FindReferenceByURL(ctx, normURL)
		if err != nil {
			return model.Reference{}, false, err
		}
		existing = found
	}

	var meta URLMetadata
	if normURL != "" {
		meta = ResolveURLMetadata(ctx, normURL, deps.HTTPClient)
	}
	canonicalURL := normURL
	if meta.CanonicalURL != "" {
		canonicalURL = meta.CanonicalURL
	}

	existingTags := collectExistingRefTags(ctx, deps.Repo)
	explicitTags := mergeTags(nil, in.Tags, 0)

	var enrichRes EnrichResult
	if canonicalURL != "" || len(explicitTags) == 0 {
		enricher := resolveEnricher(deps)
		var enrichErr error
		enrichRes, enrichErr = enricher.Enrich(ctx, EnrichInput{
			URL:          canonicalURL,
			Title:        strings.TrimSpace(in.Title),
			Description:  meta.Description,
			Notes:        strings.TrimSpace(in.Note),
			Meta:         meta,
			ExistingTags: existingTags,
		})
		if enrichErr != nil {
			log.Printf("reference enrich warning (%s): %v", canonicalURL, enrichErr)
		}
	}

	finalTags := explicitTags
	if len(finalTags) == 0 {
		finalTags = enrichRes.Tags
	}

	title := firstNonEmpty(strings.TrimSpace(in.Title), meta.Title, canonicalURL, "Saved Note")
	description := firstNonEmpty(meta.Description, enrichRes.Description)
	contentKind := firstNonEmpty(enrichRes.ContentKind, meta.ContentKind)

	vis := "private"
	if strings.EqualFold(strings.TrimSpace(in.Visibility), "public") {
		vis = "public"
	}
	source := sanitizeReferenceSource(in.Source, "studio")

	if existing != nil {
		updated := *existing
		if strings.TrimSpace(in.Title) != "" {
			updated.Title = strings.TrimSpace(in.Title)
		} else if updated.Title == "" || updated.Title == updated.URL {
			updated.Title = title
		}
		if updated.URL == "" && canonicalURL != "" {
			updated.URL = canonicalURL
		}
		if note := strings.TrimSpace(in.Note); note != "" {
			if updated.Notes == "" {
				updated.Notes = note
			} else if !strings.Contains(updated.Notes, note) {
				updated.Notes = updated.Notes + "\n" + note
			}
		}
		if updated.Description == "" && description != "" {
			updated.Description = description
		}
		if updated.ImageURL == "" && meta.ImageURL != "" {
			updated.ImageURL = meta.ImageURL
		}
		if updated.FaviconURL == "" && meta.FaviconURL != "" {
			updated.FaviconURL = meta.FaviconURL
		}
		if updated.SiteName == "" && meta.SiteName != "" {
			updated.SiteName = meta.SiteName
		}
		if updated.ContentKind == "" && contentKind != "" {
			updated.ContentKind = contentKind
		}
		if updated.Excerpt == "" && meta.Excerpt != "" {
			updated.Excerpt = meta.Excerpt
		}
		if len(explicitTags) > 0 {
			updated.Tags = mergeTags(updated.Tags, explicitTags, 0)
		} else if len(updated.Tags) == 0 && len(finalTags) > 0 {
			updated.Tags = finalTags
		}
		if updated.Category == "" && strings.TrimSpace(in.Category) != "" {
			updated.Category = strings.TrimSpace(in.Category)
		}
		if vis == "public" {
			updated.Visibility = "public"
		}
		updated.UpdatedAt = nowISO

		saved, err := deps.Repo.UpsertReference(ctx, updated)
		return saved, false, err
	}

	saved, err := deps.Repo.UpsertReference(ctx, model.Reference{
		ID:          idGen(),
		URL:         canonicalURL,
		Title:       title,
		Description: description,
		Notes:       strings.TrimSpace(in.Note),
		ImageURL:    meta.ImageURL,
		FaviconURL:  meta.FaviconURL,
		SiteName:    meta.SiteName,
		ContentKind: contentKind,
		Excerpt:     meta.Excerpt,
		Tags:        finalTags,
		Category:    strings.TrimSpace(in.Category),
		Source:      source,
		ReadState:   "unread",
		Visibility:  vis,
		CreatedAt:   nowISO,
		UpdatedAt:   nowISO,
	})
	return saved, true, err
}

// EnrichExistingReference re-scrapes metadata and applies deterministic/Jev/LLM auto-tagging to an existing reference.
func EnrichExistingReference(
	ctx context.Context,
	deps ReferenceServiceDeps,
	ref model.Reference,
	existingTags []string,
) (model.Reference, bool, error) {
	if strings.TrimSpace(ref.URL) == "" {
		return ref, false, nil
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	normURL := NormalizeURL(ref.URL)
	meta := ResolveURLMetadata(ctx, normURL, deps.HTTPClient)
	if len(existingTags) == 0 {
		existingTags = collectExistingRefTags(ctx, deps.Repo)
	}

	enricher := resolveEnricher(deps)
	enrichRes, enrichErr := enricher.Enrich(ctx, EnrichInput{
		URL:          normURL,
		Title:        ref.Title,
		Description:  ref.Description,
		Notes:        ref.Notes,
		Meta:         meta,
		ExistingTags: existingTags,
	})
	if enrichErr != nil {
		log.Printf("reference re-enrich warning (%s): %v", ref.ID, enrichErr)
	}

	changed := false
	updated := ref
	if updated.Title == "" || updated.Title == updated.URL {
		if meta.Title != "" {
			updated.Title = meta.Title
			changed = true
		}
	}
	if updated.Description == "" {
		if desc := firstNonEmpty(meta.Description, enrichRes.Description); desc != "" {
			updated.Description = desc
			changed = true
		}
	}
	if updated.ImageURL == "" && meta.ImageURL != "" {
		updated.ImageURL = meta.ImageURL
		changed = true
	}
	if updated.FaviconURL == "" && meta.FaviconURL != "" {
		updated.FaviconURL = meta.FaviconURL
		changed = true
	}
	if updated.SiteName == "" && meta.SiteName != "" {
		updated.SiteName = meta.SiteName
		changed = true
	}
	if updated.ContentKind == "" {
		if kind := firstNonEmpty(enrichRes.ContentKind, meta.ContentKind); kind != "" {
			updated.ContentKind = kind
			changed = true
		}
	}
	if updated.Excerpt == "" && meta.Excerpt != "" {
		updated.Excerpt = meta.Excerpt
		changed = true
	}
	if len(updated.Tags) == 0 && len(enrichRes.Tags) > 0 {
		updated.Tags = enrichRes.Tags
		changed = true
	}

	if !changed {
		return ref, false, nil
	}
	updated.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
	saved, err := deps.Repo.UpsertReference(ctx, updated)
	return saved, err == nil, err
}

// EnrichUntaggedReferences backfills scraped metadata and auto-tags for references missing tags or descriptions.
func EnrichUntaggedReferences(
	ctx context.Context,
	deps ReferenceServiceDeps,
	maxItems int,
) (EnrichBatchResult, error) {
	if maxItems <= 0 {
		maxItems = 50
	}
	refs, err := deps.Repo.ListReferences(ctx, "")
	if err != nil {
		return EnrichBatchResult{}, err
	}
	existingTags := collectExistingRefTags(ctx, deps.Repo)

	var candidates []model.Reference
	for _, r := range refs {
		if strings.TrimSpace(r.URL) == "" {
			continue
		}
		if len(r.Tags) == 0 || strings.TrimSpace(r.Description) == "" {
			candidates = append(candidates, r)
		}
		if len(candidates) >= maxItems {
			break
		}
	}

	if len(candidates) == 0 {
		return EnrichBatchResult{}, nil
	}

	workCh := make(chan model.Reference, len(candidates))
	for _, c := range candidates {
		workCh <- c
	}
	close(workCh)

	var (
		mu  sync.Mutex
		res EnrichBatchResult
		wg  sync.WaitGroup
	)
	workers := min(3, len(candidates))
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range workCh {
				if ctx.Err() != nil {
					return
				}
				saved, changed, eErr := EnrichExistingReference(ctx, deps, item, existingTags)
				mu.Lock()
				res.Processed++
				if eErr != nil {
					res.Failed++
				} else if changed {
					res.Updated++
					if saved.Visibility == "public" {
						res.PublicChanged = true
					}
				} else {
					res.Skipped++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return res, nil
}
