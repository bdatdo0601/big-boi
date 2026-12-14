// Package model defines domain types, public projections, and Studio DTOs for Big Boi.
package model

// SocialLinkCard stores an embedded external link preview card from X or Bluesky.
type SocialLinkCard struct {
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Domain      string `json:"domain,omitempty"`
	ImageURL    string `json:"imageUrl,omitempty"`
}

// SocialQuote stores an embedded quoted post/tweet from X or Bluesky.
type SocialQuote struct {
	AuthorName   string `json:"authorName,omitempty"`
	AuthorHandle string `json:"authorHandle,omitempty"`
	Text         string `json:"text,omitempty"`
	URL          string `json:"url,omitempty"`
	CreatedAt    string `json:"createdAt,omitempty"`
}

// SocialMeta stores engagement reactions and rich platform details fetched from X or Bluesky.
type SocialMeta struct {
	AuthorName      string          `json:"authorName,omitempty"`
	AuthorHandle    string          `json:"authorHandle,omitempty"`
	AuthorAvatarURL string          `json:"authorAvatarUrl,omitempty"`
	Verified        bool            `json:"verified,omitempty"`
	Likes           int             `json:"likes,omitempty"`
	Reposts         int             `json:"reposts,omitempty"`
	Replies         int             `json:"replies,omitempty"`
	Quotes          int             `json:"quotes,omitempty"`
	Bookmarks       int             `json:"bookmarks,omitempty"`
	Views           int             `json:"views,omitempty"`
	Language        string          `json:"language,omitempty"`
	Edited          bool            `json:"edited,omitempty"`
	MediaAlts       []string        `json:"mediaAlts,omitempty"`
	LinkCard        *SocialLinkCard `json:"linkCard,omitempty"`
	Quote           *SocialQuote    `json:"quote,omitempty"`
	SyncedAt        string          `json:"syncedAt,omitempty"`
}

// Post is stored in the Fleet Plugin Store "posts" collection.
type Post struct {
	ID                    string      `json:"id"`
	Slug                  string      `json:"slug"`
	Title                 string      `json:"title"`
	Kind                  string      `json:"kind"`
	Source                string      `json:"source"`
	Status                string      `json:"status"`
	Published             bool        `json:"published"`
	Summary               string      `json:"summary,omitempty"`
	Tags                  []string    `json:"tags,omitempty"`
	Body                  string      `json:"body"`
	CoverAssetKey         string      `json:"coverAssetKey,omitempty"`
	MediaAssetKeys        []string    `json:"mediaAssetKeys,omitempty"`
	EmbedStatus           string      `json:"embedStatus,omitempty"`
	ExternalURL           string      `json:"externalUrl,omitempty"`
	SocialMeta            *SocialMeta `json:"socialMeta,omitempty"`
	PublishedAt           string      `json:"publishedAt,omitempty"`
	UpdatedAt             string      `json:"updatedAt"`
	GiscusEnabled         bool        `json:"giscusEnabled"`
	SourceFilePath        string      `json:"sourceFilePath,omitempty"`
	SourceEventID         string      `json:"sourceEventId,omitempty"`
	ContentHash           string      `json:"contentHash,omitempty"`
	HasUnpublishedChanges bool        `json:"hasUnpublishedChanges"`
}

// Doc is stored in the Fleet Plugin Store "docs" collection.
type Doc struct {
	ID             string   `json:"id"`
	Slug           string   `json:"slug"`
	Title          string   `json:"title"`
	Category       string   `json:"category"`
	Format         string   `json:"format,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Published      bool     `json:"published"`
	Body           string   `json:"body"`
	SourceFilePath string   `json:"sourceFilePath,omitempty"`
	ContentHash    string   `json:"contentHash,omitempty"`
	UpdatedAt      string   `json:"updatedAt,omitempty"`
	Links          []string `json:"links,omitempty"`
}

// Artifact is stored in the "artifacts" collection and embedded in portfolio entries.
type Artifact struct {
	ID         string `json:"id"`
	AssetKey   string `json:"assetKey"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	Caption    string `json:"caption,omitempty"`
	Alt        string `json:"alt,omitempty"`
	URL        string `json:"url,omitempty"`
	MimeType   string `json:"mimeType,omitempty"`
	FilePath   string `json:"filePath,omitempty"`
	StorageKey string `json:"storageKey,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	Visibility string `json:"visibility"`
	Gallery    bool   `json:"gallery,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// EvidenceItem records private brag evidence on a work or project entry.
type EvidenceItem struct {
	ID             string   `json:"id"`
	Summary        string   `json:"summary"`
	Metrics        string   `json:"metrics,omitempty"`
	SourceNotePath string   `json:"sourceNotePath,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Date           string   `json:"date,omitempty"`
}

// Location holds private and public address fields.
type Location struct {
	Address     string `json:"address"`
	PostalCode  string `json:"postalCode"`
	City        string `json:"city"`
	CountryCode string `json:"countryCode"`
	Region      string `json:"region"`
}

// PublicLocation omits private street address and postal code.
type PublicLocation struct {
	City        string `json:"city"`
	CountryCode string `json:"countryCode"`
	Region      string `json:"region"`
}

// Profile represents a social or developer profile link.
type Profile struct {
	Network  string `json:"network"`
	Username string `json:"username"`
	URL      string `json:"url"`
}

// BasicInfo holds private personal contact details and profiles.
type BasicInfo struct {
	Name            string    `json:"name"`
	Label           string    `json:"label"`
	Picture         string    `json:"picture,omitempty"`
	PictureAssetKey string    `json:"pictureAssetKey,omitempty"`
	Email           string    `json:"email"`
	Phone           string    `json:"phone"`
	Website         string    `json:"website"`
	Summary         string    `json:"summary"`
	Location        Location  `json:"location"`
	Profiles        []Profile `json:"profiles"`
}

// PublicBasicInfo omits phone and private address fields.
type PublicBasicInfo struct {
	Name            string         `json:"name"`
	Label           string         `json:"label"`
	Picture         string         `json:"picture,omitempty"`
	PictureAssetKey string         `json:"pictureAssetKey,omitempty"`
	Email           string         `json:"email"`
	Website         string         `json:"website"`
	Summary         string         `json:"summary"`
	Location        PublicLocation `json:"location"`
	Profiles        []Profile      `json:"profiles"`
}

// WorkEntry represents an employment entry in MasterPortfolio.
type WorkEntry struct {
	ID           string         `json:"id"`
	Company      string         `json:"company"`
	IconAssetKey string         `json:"iconAssetKey,omitempty"`
	Position     string         `json:"position"`
	Website      string         `json:"website,omitempty"`
	StartDate    string         `json:"startDate"`
	EndDate      string         `json:"endDate"`
	Summary      string         `json:"summary"`
	Highlights   []string       `json:"highlights"`
	Artifacts    []Artifact     `json:"artifacts,omitempty"`
	Evidence     []EvidenceItem `json:"evidence,omitempty"`
	Tags         []string       `json:"tags,omitempty"`
	Visibility   string         `json:"visibility"`
}

// PublicWorkEntry omits private evidence and non-public artifacts.
type PublicWorkEntry struct {
	ID           string     `json:"id"`
	Company      string     `json:"company"`
	IconAssetKey string     `json:"iconAssetKey,omitempty"`
	Position     string     `json:"position"`
	Website      string     `json:"website,omitempty"`
	StartDate    string     `json:"startDate"`
	EndDate      string     `json:"endDate"`
	Summary      string     `json:"summary"`
	Highlights   []string   `json:"highlights"`
	Artifacts    []Artifact `json:"artifacts"`
	Tags         []string   `json:"tags,omitempty"`
	Visibility   string     `json:"visibility"`
}

// VolunteerEntry represents a volunteer position.
type VolunteerEntry struct {
	ID           string   `json:"id"`
	Organization string   `json:"organization"`
	Position     string   `json:"position"`
	Website      string   `json:"website,omitempty"`
	StartDate    string   `json:"startDate"`
	EndDate      string   `json:"endDate"`
	Summary      string   `json:"summary"`
	Highlights   []string `json:"highlights"`
	Visibility   string   `json:"visibility"`
}

// EducationEntry represents an academic degree or program.
type EducationEntry struct {
	ID          string   `json:"id"`
	Institution string   `json:"institution"`
	Area        string   `json:"area"`
	StudyType   string   `json:"studyType"`
	StartDate   string   `json:"startDate"`
	EndDate     string   `json:"endDate"`
	GPA         string   `json:"gpa"`
	Minors      []string `json:"minors,omitempty"`
	Courses     []string `json:"courses"`
	Visibility  string   `json:"visibility"`
}

// AwardEntry represents an honor or award.
type AwardEntry struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Entity     string     `json:"entity"`
	Year       string     `json:"year"`
	Snippet    string     `json:"snippet"`
	Artifacts  []Artifact `json:"artifacts,omitempty"`
	Visibility string     `json:"visibility"`
}

// PublicationEntry represents a paper or publication.
type PublicationEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Publisher   string `json:"publisher,omitempty"`
	ReleaseDate string `json:"releaseDate,omitempty"`
	Website     string `json:"website,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Visibility  string `json:"visibility"`
}

// SkillGroup represents a skill category and keywords.
type SkillGroup struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Level      string   `json:"level"`
	Keywords   []string `json:"keywords"`
	Visibility string   `json:"visibility"`
}

// LanguageEntry represents spoken language fluency.
type LanguageEntry struct {
	ID         string `json:"id"`
	Language   string `json:"language"`
	Fluency    string `json:"fluency"`
	Visibility string `json:"visibility"`
}

// ProjectEntry represents a portfolio project.
type ProjectEntry struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Highlights  []string       `json:"highlights,omitempty"`
	Keywords    []string       `json:"keywords,omitempty"`
	StartDate   string         `json:"startDate"`
	EndDate     string         `json:"endDate"`
	URL         string         `json:"url,omitempty"`
	Roles       []string       `json:"roles,omitempty"`
	Entity      string         `json:"entity,omitempty"`
	Type        string         `json:"type,omitempty"`
	Artifacts   []Artifact     `json:"artifacts,omitempty"`
	Evidence    []EvidenceItem `json:"evidence,omitempty"`
	Featured    bool           `json:"featured,omitempty"`
	Visibility  string         `json:"visibility"`
}

// PublicProjectEntry omits private evidence and non-public artifacts.
type PublicProjectEntry struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Highlights  []string   `json:"highlights"`
	Keywords    []string   `json:"keywords"`
	StartDate   string     `json:"startDate"`
	EndDate     string     `json:"endDate"`
	URL         string     `json:"url,omitempty"`
	Roles       []string   `json:"roles,omitempty"`
	Entity      string     `json:"entity,omitempty"`
	Type        string     `json:"type,omitempty"`
	Artifacts   []Artifact `json:"artifacts"`
	Featured    bool       `json:"featured,omitempty"`
	Visibility  string     `json:"visibility"`
}

// InterestEntry represents a personal interest group.
type InterestEntry struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Keywords   []string `json:"keywords"`
	Visibility string   `json:"visibility"`
}

// EndorsementEntry represents a personal/professional endorsement.
type EndorsementEntry struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Reference  string `json:"reference"`
	Title      string `json:"title,omitempty"`
	Company    string `json:"company,omitempty"`
	Visibility string `json:"visibility"`
}

// Affiliation represents an organization membership.
type Affiliation struct {
	Title  string `json:"title"`
	Entity string `json:"entity"`
	Year   string `json:"year"`
}

// ContactIcon defines an icon descriptor for a contact link.
type ContactIcon struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// ContactLink represents a public contact button.
type ContactLink struct {
	Key   string      `json:"key"`
	Icon  ContactIcon `json:"icon"`
	Value string      `json:"value"`
	Link  string      `json:"link"`
}

// CustomPortfolio stores site-specific home and resume fields.
type CustomPortfolio struct {
	Affiliations []Affiliation `json:"affiliations"`
	Bio          []string      `json:"bio"`
	KeywordTags  []string      `json:"keywordTags"`
	Contacts     []ContactLink `json:"contacts"`
}

// FaqEntry represents one FAQ item.
type FaqEntry struct {
	ID         string `json:"id"`
	Category   string `json:"category"`
	Question   string `json:"question"`
	Answer     string `json:"answer"`
	Visibility string `json:"visibility"`
}

// MasterPortfolio is the single private+public portfolio document stored in "portfolio/master".
type MasterPortfolio struct {
	SchemaVersion string             `json:"schemaVersion"`
	UpdatedAt     string             `json:"updatedAt"`
	Basic         BasicInfo          `json:"basic"`
	Work          []WorkEntry        `json:"work"`
	Volunteer     []VolunteerEntry   `json:"volunteer"`
	Education     []EducationEntry   `json:"education"`
	Awards        []AwardEntry       `json:"awards"`
	Publications  []PublicationEntry `json:"publications"`
	Skills        []SkillGroup       `json:"skills"`
	Languages     []LanguageEntry    `json:"languages"`
	Projects      []ProjectEntry     `json:"projects"`
	Interests     []InterestEntry    `json:"interests"`
	References    []EndorsementEntry `json:"references"`
	Custom        CustomPortfolio    `json:"custom"`
	FAQ           []FaqEntry         `json:"faq,omitempty"`
	Artifacts     []Artifact         `json:"artifacts,omitempty"`
}

// PublicPortfolio is the PII-stripped portfolio safe for public static builds.
type PublicPortfolio struct {
	SchemaVersion string               `json:"schemaVersion"`
	UpdatedAt     string               `json:"updatedAt"`
	Basic         PublicBasicInfo      `json:"basic"`
	Work          []PublicWorkEntry    `json:"work"`
	Volunteer     []VolunteerEntry     `json:"volunteer"`
	Education     []EducationEntry     `json:"education"`
	Awards        []AwardEntry         `json:"awards"`
	Publications  []PublicationEntry   `json:"publications"`
	Skills        []SkillGroup         `json:"skills"`
	Languages     []LanguageEntry      `json:"languages"`
	Projects      []PublicProjectEntry `json:"projects"`
	Interests     []InterestEntry      `json:"interests"`
	References    []EndorsementEntry   `json:"references"`
	Custom        CustomPortfolio      `json:"custom"`
	FAQ           []FaqEntry           `json:"faq"`
	Artifacts     []Artifact           `json:"artifacts"`
}

// ResumeOverrides defines tailored overrides applied on top of MasterPortfolio.
type ResumeOverrides struct {
	Label             string              `json:"label,omitempty"`
	Summary           string              `json:"summary,omitempty"`
	WorkOrder         []string            `json:"workOrder,omitempty"`
	WorkHighlights    map[string][]string `json:"workHighlights,omitempty"`
	ProjectOrder      []string            `json:"projectOrder,omitempty"`
	ProjectHighlights map[string][]string `json:"projectHighlights,omitempty"`
	SkillOrder        []string            `json:"skillOrder,omitempty"`
}

// ResumeVariant is stored in the "resume_variants" collection.
type ResumeVariant struct {
	ID                string            `json:"id"`
	Slug              string            `json:"slug"`
	Name              string            `json:"name"`
	TargetCompany     string            `json:"targetCompany,omitempty"`
	RoleTitle         string            `json:"roleTitle,omitempty"`
	JobDescription    string            `json:"job_description,omitempty"`
	Prompt            string            `json:"prompt,omitempty"`
	TailoringNotes    string            `json:"tailoringNotes,omitempty"`
	Visibility        string            `json:"visibility,omitempty"`
	IsPublicDefault   bool              `json:"isPublicDefault"`
	Document          *ResumeDocument   `json:"document,omitempty"`
	Render            *ResumeRenderMeta `json:"render,omitempty"`
	Overrides         *ResumeOverrides  `json:"overrides,omitempty"`
	HiddenIDs         []string          `json:"hidden_ids,omitempty"`
	DensityHint       string            `json:"density_hint,omitempty"`
	BasePortfolioHash string            `json:"basePortfolioHash,omitempty"`
	Resume            *PublicPortfolio  `json:"resume,omitempty"`
	PDFAssetKey       string            `json:"pdfAssetKey,omitempty"`
	PageCount         int               `json:"pageCount,omitempty"`
	CreatedAt         string            `json:"createdAt,omitempty"`
	UpdatedAt         string            `json:"updated_at"`
}

// Reference is stored in the "references" collection.
type Reference struct {
	ID             string   `json:"id"`
	URL            string   `json:"url,omitempty"`
	Title          string   `json:"title"`
	Description    string   `json:"description,omitempty"`
	Notes          string   `json:"notes,omitempty"`
	ImageURL       string   `json:"imageUrl,omitempty"`
	FaviconURL     string   `json:"faviconUrl,omitempty"`
	SiteName       string   `json:"siteName,omitempty"`
	ContentKind    string   `json:"contentKind,omitempty"`
	Excerpt        string   `json:"excerpt,omitempty"`
	MediaAssetKeys []string `json:"mediaAssetKeys,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Category       string   `json:"category,omitempty"`
	Source         string   `json:"source"`
	Read           bool     `json:"read"`
	ReadState      string   `json:"readState"`
	Visibility     string   `json:"visibility"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

// PublicReference is the sanitized public projection of a Reference.
type PublicReference struct {
	ID             string   `json:"id"`
	URL            string   `json:"url,omitempty"`
	Title          string   `json:"title"`
	Description    string   `json:"description,omitempty"`
	Note           string   `json:"note,omitempty"`
	ImageURL       string   `json:"imageUrl,omitempty"`
	FaviconURL     string   `json:"faviconUrl,omitempty"`
	SiteName       string   `json:"siteName,omitempty"`
	ContentKind    string   `json:"contentKind,omitempty"`
	MediaAssetKeys []string `json:"mediaAssetKeys"`
	Tags           []string `json:"tags"`
	Category       string   `json:"category,omitempty"`
	Source         string   `json:"source"`
	Visibility     string   `json:"visibility"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

// Event is stored in the "events" collection.
type Event struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	RawType        string   `json:"rawType,omitempty"`
	DisplayLabel   string   `json:"displayLabel,omitempty"`
	DisplaySource  string   `json:"displaySource,omitempty"`
	Source         string   `json:"source"`
	Repo           string   `json:"repo,omitempty"`
	RepoPrivate    bool     `json:"repoPrivate,omitempty"`
	Actor          string   `json:"actor,omitempty"`
	Subject        string   `json:"subject,omitempty"`
	Title          string   `json:"title"`
	Summary        string   `json:"summary,omitempty"`
	Bullets        []string `json:"bullets,omitempty"`
	Count          int      `json:"count,omitempty"`
	URL            string   `json:"url,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Public         bool     `json:"public"`
	RuleAction     string   `json:"ruleAction,omitempty"`
	RuleID         string   `json:"ruleId,omitempty"`
	FleetEventID   int64    `json:"fleetEventId,omitempty"`
	PromotedPostID string   `json:"promotedPostId,omitempty"`
	Timestamp      string   `json:"timestamp"`
}

// EventRuleAction constants control deterministic event pipeline curation.
const (
	EventRuleActionAutoPublic    = "auto_public"
	EventRuleActionPrivateReview = "private_review"
	EventRuleActionIgnore        = "ignore"
	EventRuleActionManualPublic  = "manual_public"
	EventRuleActionDismissed     = "dismissed"
)

// EventRuleMatchMode constants control glob vs regex matching in EventRule filters.
const (
	EventRuleMatchModeGlob  = "glob"
	EventRuleMatchModeRegex = "regex"
)

// EventRule is stored in the "event_rules" collection.
type EventRule struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Priority     int      `json:"priority,omitempty"`
	MatchMode    string   `json:"matchMode,omitempty"`
	TypePattern  string   `json:"typePattern,omitempty"`
	Source       string   `json:"source,omitempty"`
	Repo         string   `json:"repo,omitempty"`
	TitlePattern string   `json:"titlePattern,omitempty"`
	AllowPrivate bool     `json:"allowPrivate,omitempty"`
	Action           string   `json:"action"`
	PublicKind       string   `json:"publicKind,omitempty"`
	PromoteToThought bool     `json:"promoteToThought,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
}

// PublicEvent matches the public /data/events JSON feed shape.
type PublicEvent struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	DisplayLabel  string   `json:"displayLabel,omitempty"`
	Source        string   `json:"source"`
	DisplaySource string   `json:"displaySource,omitempty"`
	Title         string   `json:"title"`
	Summary       string   `json:"summary,omitempty"`
	Bullets       []string `json:"bullets,omitempty"`
	Count         int      `json:"count,omitempty"`
	URL           string   `json:"url,omitempty"`
	Tags          []string `json:"tags"`
	Timestamp     string   `json:"timestamp"`
}

// PublicEventFeed represents a paginated public event feed file.
type PublicEventFeed struct {
	GeneratedAt string        `json:"generatedAt"`
	Events      []PublicEvent `json:"events"`
	TotalCount  int           `json:"totalCount"`
	Page        int           `json:"page"`
	PageSize    int           `json:"pageSize"`
	HasMore     bool          `json:"hasMore"`
	NextPageURL string        `json:"nextPageUrl,omitempty"`
}

// DocNode describes a documentation note in the wikilink graph.
type DocNode struct {
	ID        string   `json:"id"`
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Section   string   `json:"section"`
	Tags      []string `json:"tags"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}

// DocGraphEdge links two doc node IDs.
type DocGraphEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// DocGraph holds all doc nodes and wikilink edges.
type DocGraph struct {
	GeneratedAt string         `json:"generatedAt"`
	Nodes       []DocNode      `json:"nodes"`
	Edges       []DocGraphEdge `json:"edges"`
}

// ChangelogEntry represents a release changelog entry.
type ChangelogEntry struct {
	ID           string   `json:"id"`
	Repo         string   `json:"repo"`
	Series       string   `json:"series,omitempty"`
	Version      string   `json:"version"`
	Title        string   `json:"title"`
	BodyMarkdown string   `json:"bodyMarkdown"`
	ReleaseURL   string   `json:"releaseUrl"`
	CompareURL   string   `json:"compareUrl,omitempty"`
	PublishedAt  string   `json:"publishedAt"`
	Categories   []string `json:"categories,omitempty"`
	CommitCount  int      `json:"commitCount,omitempty"`
}

// GalleryPhoto represents one image displayed in the home masonry gallery.
type GalleryPhoto struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

// MediaReview is stored in the "media_reviews" collection (Hall of Media).
type MediaReview struct {
	ID             string   `json:"id"`
	Slug           string   `json:"slug"`
	Title          string   `json:"title"`
	MediaType      string   `json:"mediaType"`
	Tags           []string `json:"tags,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	Ended          bool     `json:"ended,omitempty"`
	Rating         string   `json:"rating,omitempty"`
	RatingValue    *float64 `json:"ratingValue,omitempty"`
	Priority       *int     `json:"priority,omitempty"`
	AddedDate      string   `json:"addedDate,omitempty"`
	Consumed       bool     `json:"consumed"`
	Started        bool     `json:"started"`
	Status         string   `json:"status"`
	Body           string   `json:"body,omitempty"`
	PosterURL      string   `json:"posterUrl,omitempty"`
	PosterAssetKey string   `json:"posterAssetKey,omitempty"`
	PosterStatus   string   `json:"posterStatus,omitempty"`
	SourceFilePath string   `json:"sourceFilePath,omitempty"`
	ContentHash    string   `json:"contentHash,omitempty"`
	UpdatedAt      string   `json:"updatedAt"`
}
