package model

// InterestConfig is stored in the "interest_config" collection (single record ID "default").
type InterestConfig struct {
	ID                    string   `json:"id"`
	Title                 string   `json:"title"`
	Description           string   `json:"description,omitempty"`
	Visibility            string   `json:"visibility"`
	MaxItems              int      `json:"maxItems"`
	PollIntervalMinutes   int      `json:"pollIntervalMinutes"`
	IncludeStoredEvents   bool     `json:"includeStoredEvents"`
	IncludeFleetBusEvents bool     `json:"includeFleetBusEvents"`
	EventTypes            []string `json:"eventTypes,omitempty"`
	EventSources          []string `json:"eventSources,omitempty"`
	IncludePosts          bool     `json:"includePosts"`
	IncludeReferences     bool     `json:"includeReferences"`
	UpdatedAt             string   `json:"updatedAt"`
}

// DefaultInterestConfig returns the initial private-first configuration for the Interest Stream.
func DefaultInterestConfig(nowISO string) InterestConfig {
	return InterestConfig{
		ID:                  "default",
		Title:               "Interest Stream",
		Description:         "Merged RSS feeds and curated plugin activity stream.",
		Visibility:          "private",
		MaxItems:            50,
		PollIntervalMinutes: 15,
		IncludeStoredEvents: true,
		UpdatedAt:           nowISO,
	}
}

// FeedSource is stored in the "feed_sources" collection.
type FeedSource struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	URL             string   `json:"url"`
	Enabled         bool     `json:"enabled"`
	Kind            string   `json:"kind,omitempty"`
	Subreddits      []string `json:"subreddits,omitempty"`
	RedditSort      string   `json:"redditSort,omitempty"`
	RedditTimeframe string   `json:"redditTimeframe,omitempty"`
	RedditLimit     int      `json:"redditLimit,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	ETag            string   `json:"etag,omitempty"`
	LastModified    string   `json:"lastModified,omitempty"`
	LastFetchedAt   string   `json:"lastFetchedAt,omitempty"`
	LastItemCount   int      `json:"lastItemCount,omitempty"`
	LastError       string   `json:"lastError,omitempty"`
	CreatedAt       string   `json:"createdAt"`
	UpdatedAt       string   `json:"updatedAt"`
}

// FeedItem is stored in the "feed_items" collection.
type FeedItem struct {
	ID          string   `json:"id"`
	SourceID    string   `json:"sourceId"`
	SourceName  string   `json:"sourceName"`
	GUID        string   `json:"guid"`
	Title       string   `json:"title"`
	URL         string   `json:"url,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Author      string   `json:"author,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	PublishedAt string   `json:"publishedAt"`
	FetchedAt   string   `json:"fetchedAt"`
	Muted       bool     `json:"muted"`
	Read        bool     `json:"read"`
}

// MergedFeedItem is one unified chronological item emitted in the Interest Stream.
type MergedFeedItem struct {
	ID          string   `json:"id"`
	GUID        string   `json:"guid"`
	Origin      string   `json:"origin"` // "rss" | "event" | "fleet_event" | "post" | "reference"
	Kind        string   `json:"kind"`
	SourceID    string   `json:"sourceId,omitempty"`
	SourceName  string   `json:"sourceName"`
	Title       string   `json:"title"`
	URL         string   `json:"url,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Author      string   `json:"author,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	PublishedAt string   `json:"publishedAt"`
	Read        bool     `json:"read,omitempty"`
	Muted       bool     `json:"muted,omitempty"`
}

// MergedFeedStream holds the merged stream metadata and sorted items.
type MergedFeedStream struct {
	Config      InterestConfig   `json:"config"`
	GeneratedAt string           `json:"generatedAt"`
	Items       []MergedFeedItem `json:"items"`
}
