package model

// StudioPostFrontmatter mirrors the Studio UI PostDocument.frontmatter shape.
type StudioPostFrontmatter struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Slug          string   `json:"slug"`
	Kind          string   `json:"kind"`
	Source        string   `json:"source"`
	Status        string   `json:"status"`
	Publish       bool     `json:"publish"`
	Summary       string   `json:"summary,omitempty"`
	Tags           []string `json:"tags"`
	CoverAssetKey  string   `json:"coverAssetKey,omitempty"`
	MediaAssetKeys []string `json:"mediaAssetKeys,omitempty"`
	EmbedStatus    string   `json:"embedStatus,omitempty"`
	ExternalURL    string   `json:"externalUrl,omitempty"`
	PublishedAt   string   `json:"publishedAt,omitempty"`
	UpdatedAt     string   `json:"updatedAt"`
	GiscusEnabled bool     `json:"giscusEnabled"`
	SourceEventID string   `json:"sourceEventId,omitempty"`
}

// StudioPostDocument mirrors Studio's PostDocument JSON payload.
type StudioPostDocument struct {
	Frontmatter           StudioPostFrontmatter `json:"frontmatter"`
	BodyMDX               string                `json:"bodyMdx"`
	SourceFilePath        string                `json:"sourceFilePath,omitempty"`
	ContentHash           string                `json:"contentHash"`
	HasUnpublishedChanges bool                  `json:"hasUnpublishedChanges"`
}

// ToStudioPost converts a store Post into a StudioPostDocument.
func (p Post) ToStudioPost() StudioPostDocument {
	hash := p.ContentHash
	if hash == "" {
		hash = p.UpdatedAt
	}
	return StudioPostDocument{
		Frontmatter: StudioPostFrontmatter{
			ID:            p.ID,
			Title:         p.Title,
			Slug:          p.Slug,
			Kind:          nonEmptyOr(p.Kind, "article"),
			Source:        nonEmptyOr(p.Source, "studio"),
			Status:        nonEmptyOr(p.Status, "draft"),
			Publish:       p.Published,
			Summary:       p.Summary,
			Tags:           nonNilStrings(p.Tags),
			CoverAssetKey:  p.CoverAssetKey,
			MediaAssetKeys: nonNilStrings(p.MediaAssetKeys),
			EmbedStatus:    p.EmbedStatus,
			ExternalURL:    p.ExternalURL,
			PublishedAt:   p.PublishedAt,
			UpdatedAt:     p.UpdatedAt,
			GiscusEnabled: p.GiscusEnabled,
			SourceEventID: p.SourceEventID,
		},
		BodyMDX:               p.Body,
		SourceFilePath:        p.SourceFilePath,
		ContentHash:           hash,
		HasUnpublishedChanges: p.HasUnpublishedChanges,
	}
}

// StudioReference mirrors Studio's Reference JSON payload.
type StudioReference struct {
	ID             string   `json:"id"`
	URL            string   `json:"url,omitempty"`
	Title          string   `json:"title"`
	Description    string   `json:"description,omitempty"`
	Note           string   `json:"note,omitempty"`
	ImageURL       string   `json:"imageUrl,omitempty"`
	MediaAssetKeys []string `json:"mediaAssetKeys"`
	Tags           []string `json:"tags"`
	Category       string   `json:"category,omitempty"`
	Source         string   `json:"source"`
	ReadState      string   `json:"readState"`
	Visibility     string   `json:"visibility"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

// ToStudioReference converts a store Reference into Studio's shape.
func (r Reference) ToStudioReference() StudioReference {
	return StudioReference{
		ID:             r.ID,
		URL:            r.URL,
		Title:          r.Title,
		Description:    r.Description,
		Note:           r.Notes,
		ImageURL:       r.ImageURL,
		MediaAssetKeys: nonNilStrings(r.MediaAssetKeys),
		Tags:           nonNilStrings(r.Tags),
		Category:       r.Category,
		Source:         nonEmptyOr(r.Source, "studio"),
		ReadState:      nonEmptyOr(r.ReadState, "unread"),
		Visibility:     nonEmptyOr(r.Visibility, "private"),
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

// StudioResumeVersion mirrors Studio's ResumeVersion JSON payload.
type StudioResumeVersion struct {
	ID                string           `json:"id"`
	Slug              string           `json:"slug"`
	Name              string           `json:"name"`
	TargetCompany     string           `json:"targetCompany,omitempty"`
	RoleTitle         string           `json:"roleTitle,omitempty"`
	JDText            string           `json:"jdText,omitempty"`
	Prompt            string           `json:"prompt,omitempty"`
	TailoringNotes    string           `json:"tailoringNotes,omitempty"`
	IsPublicDefault   bool             `json:"isPublicDefault"`
	Overrides         *ResumeOverrides `json:"overrides,omitempty"`
	HiddenIDs         []string         `json:"hiddenIds,omitempty"`
	DensityHint       string           `json:"densityHint,omitempty"`
	BasePortfolioHash string           `json:"basePortfolioHash"`
	Resume            PublicPortfolio  `json:"resume"`
	PDFAssetKey       string           `json:"pdfAssetKey,omitempty"`
	PageCount         int              `json:"pageCount"`
	CreatedAt         string           `json:"createdAt"`
	UpdatedAt         string           `json:"updatedAt"`
}

// ToStudioResumeVersion converts a ResumeVariant + resolved PublicPortfolio into Studio's shape.
func (rv ResumeVariant) ToStudioResumeVersion(fallback PublicPortfolio) StudioResumeVersion {
	resolved := fallback
	if rv.Resume != nil {
		resolved = *rv.Resume
	}
	pages := rv.PageCount
	if pages < 1 {
		pages = 1
	}
	created := nonEmptyOr(rv.CreatedAt, rv.UpdatedAt)
	return StudioResumeVersion{
		ID:                rv.ID,
		Slug:              rv.Slug,
		Name:              nonEmptyOr(rv.Name, rv.Slug),
		TargetCompany:     rv.TargetCompany,
		RoleTitle:         rv.RoleTitle,
		JDText:            rv.JobDescription,
		Prompt:            rv.Prompt,
		TailoringNotes:    rv.TailoringNotes,
		IsPublicDefault:   rv.IsPublicDefault,
		Overrides:         rv.Overrides,
		HiddenIDs:         rv.HiddenIDs,
		DensityHint:       nonEmptyOr(rv.DensityHint, "auto"),
		BasePortfolioHash: nonEmptyOr(rv.BasePortfolioHash, "base"),
		Resume:            resolved,
		PDFAssetKey:       rv.PDFAssetKey,
		PageCount:         pages,
		CreatedAt:         created,
		UpdatedAt:         rv.UpdatedAt,
	}
}
