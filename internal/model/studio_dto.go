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
	EmbedStatus    string      `json:"embedStatus,omitempty"`
	ExternalURL    string      `json:"externalUrl,omitempty"`
	SocialMeta     *SocialMeta `json:"socialMeta,omitempty"`
	PublishedAt    string      `json:"publishedAt,omitempty"`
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
			SocialMeta:     p.SocialMeta,
			PublishedAt:    p.PublishedAt,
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
	FaviconURL     string   `json:"faviconUrl,omitempty"`
	SiteName       string   `json:"siteName,omitempty"`
	ContentKind    string   `json:"contentKind,omitempty"`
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
		FaviconURL:     r.FaviconURL,
		SiteName:       r.SiteName,
		ContentKind:    r.ContentKind,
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
	ID                string            `json:"id"`
	Slug              string            `json:"slug"`
	Name              string            `json:"name"`
	TargetCompany     string            `json:"targetCompany,omitempty"`
	RoleTitle         string            `json:"roleTitle,omitempty"`
	JDText            string            `json:"jdText,omitempty"`
	Prompt            string            `json:"prompt,omitempty"`
	TailoringNotes    string            `json:"tailoringNotes,omitempty"`
	Visibility        string            `json:"visibility"`
	IsPublicDefault   bool              `json:"isPublicDefault"`
	Document          ResumeDocument    `json:"document"`
	Render            *ResumeRenderMeta `json:"render,omitempty"`
	BasePortfolioHash string            `json:"basePortfolioHash"`
	PDFAssetKey       string            `json:"pdfAssetKey,omitempty"`
	PageCount         int               `json:"pageCount"`
	CreatedAt         string            `json:"createdAt"`
	UpdatedAt         string            `json:"updatedAt"`
}

// ToStudioResumeVersion converts a ResumeVariant + resolved ResumeDocument into Studio's shape.
func (rv ResumeVariant) ToStudioResumeVersion(resolved ResumeDocument) StudioResumeVersion {
	vis := rv.Visibility
	if vis != "public" {
		if rv.IsPublicDefault {
			vis = "public"
		} else {
			vis = "private"
		}
	}
	pages := rv.PageCount
	if rv.Render != nil && rv.Render.PageCount > 0 {
		pages = rv.Render.PageCount
	}
	if pages < 1 {
		pages = 1
	}
	pdfKey := rv.PDFAssetKey
	if pdfKey == "" && rv.Render != nil {
		pdfKey = rv.Render.PDFAssetKey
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
		Visibility:        vis,
		IsPublicDefault:   rv.IsPublicDefault,
		Document:          NormalizeDocument(resolved),
		Render:            rv.Render,
		BasePortfolioHash: nonEmptyOr(rv.BasePortfolioHash, "base"),
		PDFAssetKey:       pdfKey,
		PageCount:         pages,
		CreatedAt:         created,
		UpdatedAt:         rv.UpdatedAt,
	}
}
