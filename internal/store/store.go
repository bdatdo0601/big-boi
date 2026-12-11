// Package store implements Fleet Plugin Store and local standalone SQLite persistence.
package store

import (
	"context"
	"encoding/json"
	"errors"
)

const (
	CollectionPosts          = "posts"
	CollectionDocs           = "docs"
	CollectionPortfolio      = "portfolio"
	CollectionResumeVariants = "resume_variants"
	CollectionReferences     = "references"
	CollectionEvents         = "events"
	CollectionEventRules     = "event_rules"
	CollectionArtifacts      = "artifacts"
	CollectionMediaReviews   = "media_reviews"
	CollectionInterestConfig = "interest_config"
	CollectionFeedSources    = "feed_sources"
	CollectionFeedItems      = "feed_items"
)

var (
	// ErrNotFound is returned when a record or collection does not exist.
	ErrNotFound = errors.New("record not found")
	// ErrValidation is returned when a document fails JSON Schema validation.
	ErrValidation = errors.New("schema validation failed")
)

// Record represents a raw document returned by the plugin store.
type Record struct {
	Collection string          `json:"collection"`
	ID         string          `json:"id"`
	Data       json.RawMessage `json:"data"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  string          `json:"updated_at"`
}

// CollectionInfo describes a declared collection and record count.
type CollectionInfo struct {
	Name         string   `json:"name"`
	Schema       string   `json:"schema"`
	SearchFields []string `json:"search_fields,omitempty"`
	FilterFields []string `json:"filter_fields,omitempty"`
	Count        int      `json:"count"`
}

// ListOptions configures filtered collection queries.
type ListOptions struct {
	Filters map[string]string
	Limit   int
	Offset  int
}

// SearchOptions configures FTS5 search queries.
type SearchOptions struct {
	Collection string
	Query      string
	Limit      int
}

// Store abstracts Fleet Plugin Store HTTP API and LocalStore SQLite persistence.
type Store interface {
	Collections(ctx context.Context) ([]CollectionInfo, error)
	List(ctx context.Context, collection string, opts ListOptions) ([]Record, error)
	Get(ctx context.Context, collection, id string) (Record, error)
	Upsert(ctx context.Context, collection, id string, doc any) (Record, error)
	Delete(ctx context.Context, collection, id string) error
	Search(ctx context.Context, opts SearchOptions) ([]Record, error)
	Close() error
}
