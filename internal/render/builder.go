package render

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const templateEpochVersion = "v2.go.13"

// BuildVersion is optionally stamped at build time via -ldflags
// "-X github.com/bdatdo0601/big-boi/internal/render.BuildVersion=<tag>".
var BuildVersion = ""

func effectiveTemplateEpoch() string {
	if v := strings.TrimSpace(BuildVersion); v != "" {
		return templateEpochVersion + "+" + v
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		var rev, modified string
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
		if rev != "" {
			if len(rev) > 12 {
				rev = rev[:12]
			}
			if modified == "true" {
				rev += "-dirty"
			}
			return templateEpochVersion + "+" + rev
		}
	}
	return templateEpochVersion
}

// BuildOptions configures one incremental SSG build run.
type BuildOptions struct {
	OutDir        string
	CacheDir      string
	Config        templates.SiteConfig
	Changelogs    []model.ChangelogEntry
	TypstRunner   resume.TypstRunner
	MediaStore    media.ObjectStore
	HEICConverter media.HEICConverter
	Now           time.Time
}

// BuildReport summarizes what an incremental build wrote or skipped.
type BuildReport struct {
	OutDir        string   `json:"outDir"`
	TotalRoutes   int      `json:"totalRoutes"`
	RenderedFiles int      `json:"renderedFiles"`
	SkippedFiles  int      `json:"skippedFiles"`
	RemovedFiles  int      `json:"removedFiles"`
	ChangedPaths  []string `json:"changedPaths"`
	DurationMs    int64    `json:"durationMs"`
}

// DocsPageEntry is one pre-rendered documentation note in /data/docs-pages.json.
type DocsPageEntry struct {
	ID                 string                 `json:"id"`
	Slug               string                 `json:"slug"`
	Title              string                 `json:"title"`
	Category           string                 `json:"category"`
	Format             string                 `json:"format,omitempty"`
	Tags               []string               `json:"tags"`
	UpdatedAt          string                 `json:"updatedAt"`
	ReadingTimeMinutes int                    `json:"readingTimeMinutes"`
	HTML               string                 `json:"html"`
	OutgoingLinks      []templates.DocLinkRef `json:"outgoingLinks"`
	Backlinks          []templates.DocLinkRef `json:"backlinks"`
}

// DocsPagesPayload is emitted to /data/docs-pages.json for instant docs search and Stack View.
type DocsPagesPayload struct {
	GeneratedAt string          `json:"generatedAt"`
	Pages       []DocsPageEntry `json:"pages"`
}

// SearchIndexEntry is emitted to /data/search-index.json for static search.
type SearchIndexEntry struct {
	Type    string   `json:"type"`
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	URL     string   `json:"url"`
	Summary string   `json:"summary,omitempty"`
	Tags    []string `json:"tags,omitempty"`
}

// PublicPostEntry is the sanitized public DTO emitted to /data/posts.json.
type PublicPostEntry struct {
	ID             string            `json:"id"`
	Slug           string            `json:"slug"`
	Title          string            `json:"title"`
	Kind           string            `json:"kind"`
	Source         string            `json:"source"`
	Status         string            `json:"status"`
	Published      bool              `json:"published"`
	Summary        string            `json:"summary,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	Body           string            `json:"body"`
	CoverAssetKey  string            `json:"coverAssetKey,omitempty"`
	MediaAssetKeys []string          `json:"mediaAssetKeys,omitempty"`
	EmbedStatus    string            `json:"embedStatus,omitempty"`
	ExternalURL    string            `json:"externalUrl,omitempty"`
	SocialMeta     *model.SocialMeta `json:"socialMeta,omitempty"`
	PublishedAt    string            `json:"publishedAt,omitempty"`
	UpdatedAt      string            `json:"updatedAt"`
	GiscusEnabled  bool              `json:"giscusEnabled"`
}

// PublicDocEntry is the sanitized public DTO emitted to /data/docs.json.
type PublicDocEntry struct {
	ID        string   `json:"id"`
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Category  string   `json:"category"`
	Format    string   `json:"format,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Published bool     `json:"published"`
	Body      string   `json:"body"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
	Links     []string `json:"links,omitempty"`
}

type buildManifest struct {
	Version string            `json:"version"`
	Hashes  map[string]string `json:"hashes"`
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title         string    `xml:"title"`
	Link          string    `xml:"link"`
	Description   string    `xml:"description"`
	LastBuildDate string    `xml:"lastBuildDate"`
	Items         []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Description string `xml:"description"`
}

// Builder executes incremental content-addressed static site builds.
type Builder struct {
	repo *store.Repository
	md   *MarkdownRenderer
}

// NewBuilder constructs a static site Builder backed by repo.
func NewBuilder(repo *store.Repository) *Builder {
	return &Builder{
		repo: repo,
		md:   NewMarkdownRenderer(),
	}
}

// Build incrementally renders changed routes and data files to opts.OutDir.
func (b *Builder) Build(ctx context.Context, opts BuildOptions) (BuildReport, error) {
	started := time.Now()
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowISO := now.UTC().Format(time.RFC3339)

	outDir := filepath.Clean(opts.OutDir)
	cacheDir := opts.CacheDir
	if cacheDir == "" {
		cacheDir = filepath.Join(outDir, ".bigboi-cache")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return BuildReport{}, err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return BuildReport{}, err
	}

	epoch := effectiveTemplateEpoch()
	prevManifest := loadBuildManifest(filepath.Join(cacheDir, "manifest.json"))
	nextManifest := buildManifest{
		Version: epoch,
		Hashes:  make(map[string]string),
	}

	master, _, err := b.repo.GetPortfolio(ctx)
	if err != nil {
		return BuildReport{}, err
	}
	var publicPortfolio model.PublicPortfolio
	if master != nil {
		publicPortfolio = model.ToPublicPortfolio(*master)
	} else {
		publicPortfolio = emptyPublicPortfolio(nowISO)
	}

	siteCfg := resolveEffectiveSiteConfig(opts.Config, publicPortfolio)

	posts, err := b.repo.ListPosts(ctx, true)
	if err != nil {
		return BuildReport{}, err
	}
	for _, p := range posts {
		if err := validateSingleSegmentSlug(p.Slug); err != nil {
			return BuildReport{}, fmt.Errorf("invalid post slug %q: %w", p.Slug, err)
		}
	}
	allDocs, err := b.repo.ListDocs(ctx)
	if err != nil {
		return BuildReport{}, err
	}
	docs := make([]model.Doc, 0, len(allDocs))
	for _, d := range allDocs {
		if d.Published {
			if err := validateNestedSlug(d.Slug); err != nil {
				return BuildReport{}, fmt.Errorf("invalid doc slug %q: %w", d.Slug, err)
			}
			docs = append(docs, d)
		}
	}
	sort.Slice(docs, func(i, j int) bool {
		ri := templates.DocCategoryRank(docs[i].Slug)
		rj := templates.DocCategoryRank(docs[j].Slug)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(docs[i].Slug) < strings.ToLower(docs[j].Slug)
	})
	refs, err := b.repo.ListReferences(ctx, "public")
	if err != nil {
		return BuildReport{}, err
	}
	publicRefs := make([]model.PublicReference, 0, len(refs))
	for _, r := range refs {
		if pr := model.ToPublicReference(r); pr != nil {
			publicRefs = append(publicRefs, *pr)
		}
	}
	evts, err := b.repo.ListEvents(ctx, true)
	if err != nil {
		return BuildReport{}, err
	}
	publicEvents := make([]model.PublicEvent, 0, len(evts))
	for _, e := range evts {
		if pe := model.ToPublicEvent(e); pe != nil {
			publicEvents = append(publicEvents, *pe)
		}
	}
	artifacts, err := b.repo.ListArtifacts(ctx, "public")
	if err != nil {
		return BuildReport{}, err
	}

	heicConv := opts.HEICConverter
	if heicConv == nil {
		heicConv = media.DefaultHEICConverter()
	}
	convertedAssets := make(map[string][]byte)
	convertedArtifactIDs := make(map[string]bool)
	for i, art := range artifacts {
		if art.Kind != "image" {
			continue
		}
		nameHint := art.StorageKey
		if nameHint == "" {
			nameHint = art.FilePath
		}
		if nameHint == "" {
			nameHint = art.URL
		}
		if !media.IsHEIC(nil, nameHint, art.MimeType) {
			continue
		}
		raw, rErr := readArtifactBytes(ctx, opts.MediaStore, art)
		if rErr != nil || len(raw) == 0 {
			continue
		}
		srcHash := sha256HexBytes(raw)
		heicCachePath := filepath.Join(cacheDir, "heic", srcHash+".jpg")
		var jpegBytes []byte
		if cached, cErr := os.ReadFile(heicCachePath); cErr == nil && len(cached) > 0 {
			jpegBytes = cached
		} else if convBytes, convErr := heicConv.ConvertToJPEG(ctx, raw); convErr == nil && len(convBytes) > 0 {
			jpegBytes = convBytes
			if os.MkdirAll(filepath.Dir(heicCachePath), 0o755) == nil {
				_ = os.WriteFile(heicCachePath, jpegBytes, 0o644)
			}
		}
		if len(jpegBytes) == 0 {
			continue
		}
		rel := "assets/heic-" + srcHash[:16] + ".jpg"
		convertedAssets[rel] = jpegBytes
		convertedArtifactIDs[art.ID] = true
		artifacts[i].URL = "/" + rel
		artifacts[i].MimeType = "image/jpeg"
	}

	artifactURLByKey := buildArtifactURLMap(artifacts)
	rewritePortfolioHEICArtifacts(&publicPortfolio, artifactURLByKey, convertedArtifactIDs)
	mergePortfolioRegistryAssets(&publicPortfolio, artifacts, artifactURLByKey)

	galleryPhotos := make([]model.GalleryPhoto, 0)
	publicAssetURLs := make(map[string]string, len(artifacts)*4)
	for _, art := range artifacts {
		imgURL := art.URL
		if imgURL == "" && art.FilePath != "" {
			imgURL = "/assets/" + filepath.Base(art.FilePath)
		}
		if imgURL != "" {
			publicAssetURLs[art.AssetKey] = imgURL
			publicAssetURLs[art.ID] = imgURL
			if art.Title != "" {
				publicAssetURLs[art.Title] = imgURL
				publicAssetURLs[strings.ToLower(art.Title)] = imgURL
				publicAssetURLs[content.Slugify(art.Title)] = imgURL
			}
			if art.FilePath != "" {
				base := filepath.Base(art.FilePath)
				publicAssetURLs[base] = imgURL
				publicAssetURLs[strings.ToLower(base)] = imgURL
			}
		}
		if art.Gallery {
			if imgURL == "" {
				continue
			}
			galleryPhotos = append(galleryPhotos, model.GalleryPhoto{Key: art.Title, URL: imgURL})
		}
	}

	defaultResumeVariant, err := b.repo.GetPublicDefaultResume(ctx)
	if err != nil {
		return BuildReport{}, err
	}
	var resumeDoc model.ResumeDocument
	if defaultResumeVariant != nil {
		resumeDoc = model.SanitizeDocumentForPublic(resume.DocumentFromVariant(master, *defaultResumeVariant))
	} else if master != nil {
		resumeDoc = resume.PopulateFromPortfolio(*master, resume.PopulateOptions{
			IncludePhone:   false,
			IncludePrivate: false,
			IncludeSummary: false,
		})
	} else {
		resumeDoc = model.NormalizeDocument(model.ResumeDocument{
			Header: model.ResumeHeader{Name: publicPortfolio.Basic.Name},
		})
	}

	variants, err := b.repo.ListResumeVariants(ctx)
	if err != nil {
		return BuildReport{}, err
	}
	for _, rv := range variants {
		if rv.Visibility == "public" || rv.IsPublicDefault {
			if err := validateSingleSegmentSlug(rv.Slug); err != nil {
				return BuildReport{}, fmt.Errorf("invalid resume variant slug %q: %w", rv.Slug, err)
			}
		}
	}

	renderedPosts := make([]templates.RenderedPost, 0, len(posts))
	for _, p := range posts {
		htmlStr, rErr := b.md.RenderHTMLWithAssets(p.Body, docs, publicAssetURLs)
		if rErr != nil {
			return BuildReport{}, fmt.Errorf("render post %s: %w", p.Slug, rErr)
		}
		pubAt := p.PublishedAt
		if pubAt == "" {
			pubAt = p.UpdatedAt
		}
		mediaURLs, thumbURL := resolvePostMedia(p, mergeAssetURLMaps(artifactURLByKey, publicAssetURLs))
		renderedPosts = append(renderedPosts, templates.RenderedPost{
			Post:               p,
			HTML:               htmlStr,
			WordCount:          WordCount(p.Body),
			ReadingTimeMinutes: ReadingTimeMinutes(p.Body),
			FormattedDate:      templates.FormatReadableDate(pubAt),
			ThumbnailURL:       thumbURL,
			MediaURLs:          mediaURLs,
			IGShortcode:        templates.ExtractInstagramShortcode(p.ExternalURL),
			CanonicalURL:       canonicalBlogURL(siteCfg, p.Slug),
		})
	}

	docsTS := latestDocTimestamp(docs, "2026-01-01T00:00:00Z")
	graph := content.BuildDocGraph(docs, docsTS)
	docTree := templates.BuildDocTree(docs)
	docByID := make(map[string]model.Doc, len(docs))
	for _, d := range docs {
		docByID[d.ID] = d
	}
	outgoingByID := make(map[string][]templates.DocLinkRef, len(docs))
	backlinksByID := make(map[string][]templates.DocLinkRef, len(docs))
	seenOut := make(map[string]bool)
	seenBack := make(map[string]bool)
	for _, e := range graph.Edges {
		srcDoc, okSrc := docByID[e.Source]
		dstDoc, okDst := docByID[e.Target]
		if !okSrc || !okDst || srcDoc.ID == dstDoc.ID {
			continue
		}
		edgeKey := srcDoc.ID + "->" + dstDoc.ID
		if !seenOut[edgeKey] {
			seenOut[edgeKey] = true
			outgoingByID[srcDoc.ID] = append(outgoingByID[srcDoc.ID], templates.DocLinkRef{
				ID:       dstDoc.ID,
				Slug:     dstDoc.Slug,
				Title:    dstDoc.Title,
				Category: dstDoc.Category,
			})
		}
		if !seenBack[edgeKey] {
			seenBack[edgeKey] = true
			excerptSource := srcDoc.Body
			if content.IsCanvasDoc(srcDoc) {
				excerptSource = content.ExtractCanvasPlainText(srcDoc.Body)
			}
			backlinksByID[dstDoc.ID] = append(backlinksByID[dstDoc.ID], templates.DocLinkRef{
				ID:       srcDoc.ID,
				Slug:     srcDoc.Slug,
				Title:    srcDoc.Title,
				Category: srcDoc.Category,
				Excerpt:  templates.ExtractMentionExcerpt(excerptSource, dstDoc.Title, dstDoc.Slug),
			})
		}
	}
	for id, refs := range outgoingByID {
		sort.Slice(refs, func(i, j int) bool {
			return strings.ToLower(refs[i].Title) < strings.ToLower(refs[j].Title)
		})
		outgoingByID[id] = refs
	}
	for id, refs := range backlinksByID {
		sort.Slice(refs, func(i, j int) bool {
			return strings.ToLower(refs[i].Title) < strings.ToLower(refs[j].Title)
		})
		backlinksByID[id] = refs
	}

	renderedDocs := make([]templates.RenderedDoc, 0, len(docs))
	docsPages := make([]DocsPageEntry, 0, len(docs))
	for _, d := range docs {
		var htmlStr string
		var readMins int
		if content.IsCanvasDoc(d) {
			rc, cErr := BuildRenderedCanvas(d, docs, publicAssetURLs, b.md, 0)
			if cErr != nil {
				return BuildReport{}, fmt.Errorf("render canvas doc %s: %w", d.Slug, cErr)
			}
			htmlStr = RenderCanvasWidgetHTML(rc, "standalone")
			readMins = ReadingTimeMinutes(content.ExtractCanvasPlainText(d.Body))
		} else {
			var rErr error
			htmlStr, rErr = b.md.RenderHTMLWithAssets(d.Body, docs, publicAssetURLs)
			if rErr != nil {
				return BuildReport{}, fmt.Errorf("render doc %s: %w", d.Slug, rErr)
			}
			readMins = ReadingTimeMinutes(d.Body)
		}
		outLinks := outgoingByID[d.ID]
		if outLinks == nil {
			outLinks = []templates.DocLinkRef{}
		}
		backLinks := backlinksByID[d.ID]
		if backLinks == nil {
			backLinks = []templates.DocLinkRef{}
		}
		tags := d.Tags
		if tags == nil {
			tags = []string{}
		}
		format := "markdown"
		if content.IsCanvasDoc(d) {
			format = "canvas"
		}
		renderedDocs = append(renderedDocs, templates.RenderedDoc{
			Doc:                d,
			HTML:               htmlStr,
			OutgoingLinks:      outLinks,
			Backlinks:          backLinks,
			ReadingTimeMinutes: readMins,
		})
		docsPages = append(docsPages, DocsPageEntry{
			ID:                 d.ID,
			Slug:               d.Slug,
			Title:              d.Title,
			Category:           d.Category,
			Format:             format,
			Tags:               tags,
			UpdatedAt:          d.UpdatedAt,
			ReadingTimeMinutes: readMins,
			HTML:               htmlStr,
			OutgoingLinks:      outLinks,
			Backlinks:          backLinks,
		})
	}

	mediaItems, err := b.repo.ListMediaReviews(ctx)
	if err != nil {
		return BuildReport{}, err
	}
	resolvedAssetMap := mergeAssetURLMaps(artifactURLByKey, publicAssetURLs)
	renderedMedia := make([]templates.RenderedMediaReview, 0, len(mediaItems))
	publicMedia := make([]model.MediaReview, 0, len(mediaItems))
	for _, mr := range mediaItems {
		if content.IsMediaDashboardNote(mr) {
			continue
		}
		posterURL := strings.TrimSpace(mr.PosterURL)
		if mr.PosterAssetKey != "" {
			if resolved := resolvedAssetMap[mr.PosterAssetKey]; resolved != "" {
				posterURL = resolved
			}
		}
		htmlStr := ""
		if strings.TrimSpace(mr.Body) != "" {
			renderedBody, rErr := b.md.RenderHTMLWithAssets(mr.Body, docs, publicAssetURLs)
			if rErr != nil {
				return BuildReport{}, fmt.Errorf("render media %s: %w", mr.Slug, rErr)
			}
			htmlStr = renderedBody
		}
		renderedMedia = append(renderedMedia, templates.RenderedMediaReview{
			Review:    mr,
			PosterURL: posterURL,
			HTML:      htmlStr,
		})
		pubMR := mr
		pubMR.PosterURL = posterURL
		pubMR.SourceFilePath = ""
		publicMedia = append(publicMedia, pubMR)
	}

	eventsTS := latestEventTimestamp(publicEvents, "2026-01-01T00:00:00Z")
	const eventPageSize = 50
	firstPageCount := min(len(publicEvents), eventPageSize)
	firstFeed := model.PublicEventFeed{
		GeneratedAt: eventsTS,
		Events:      publicEvents[:firstPageCount],
		TotalCount:  len(publicEvents),
		Page:        0,
		PageSize:    eventPageSize,
		HasMore:     len(publicEvents) > eventPageSize,
	}
	if firstFeed.HasMore {
		firstFeed.NextPageURL = "/data/events/page-1.json"
	}

	changelogs := opts.Changelogs
	if len(changelogs) == 0 {
		changelogs = loadEmbeddedChangelogs()
	}
	renderedChangelogs := make([]templates.RenderedChangelog, 0, len(changelogs))
	for _, entry := range changelogs {
		htmlStr, rErr := b.md.RenderHTML(entry.BodyMarkdown, nil)
		if rErr != nil {
			return BuildReport{}, fmt.Errorf("render changelog %s: %w", entry.ID, rErr)
		}
		renderedChangelogs = append(renderedChangelogs, templates.RenderedChangelog{
			Entry:         entry,
			HTML:          htmlStr,
			FormattedDate: templates.FormatReadableDate(entry.PublishedAt),
		})
	}

	var report BuildReport
	report.OutDir = outDir

	hasResumePDF := false
	if defaultResumeVariant != nil && defaultResumeVariant.PDFAssetKey != "" {
		if art, aErr := b.repo.GetArtifactByKey(ctx, defaultResumeVariant.PDFAssetKey); aErr == nil && art != nil {
			if rawPDF, rErr := readArtifactBytes(ctx, opts.MediaStore, *art); rErr == nil && len(rawPDF) > 0 {
				hasResumePDF = true
				if err := writeHashedFile(outDir, "resume.pdf", rawPDF, prevManifest, &nextManifest, &report); err != nil {
					return report, err
				}
			}
		}
	}
	if !hasResumePDF && opts.TypstRunner != nil && resumeDoc.Header.Name != "" {
		resumeInputHash := sha256HexBytes([]byte(epoch + "|" + resume.HashDocument(resumeDoc)))
		resumePDFPath := filepath.Join(outDir, "resume.pdf")
		if prevManifest.Version == epoch &&
			prevManifest.Hashes["resume.pdf:input"] == resumeInputHash &&
			prevManifest.Hashes["resume.pdf"] != "" {
			if _, statErr := os.Stat(resumePDFPath); statErr == nil {
				hasResumePDF = true
				nextManifest.Hashes["resume.pdf"] = prevManifest.Hashes["resume.pdf"]
				nextManifest.Hashes["resume.pdf:input"] = resumeInputHash
				report.TotalRoutes++
				report.SkippedFiles++
			}
		}
		if !hasResumePDF {
			compiled, cErr := resume.CompileDocument(ctx, resumeDoc, opts.TypstRunner)
			if cErr != nil {
				if errors.Is(cErr, exec.ErrNotFound) || errors.Is(cErr, os.ErrNotExist) {
					log.Printf("skipping /resume.pdf generation: %v", cErr)
				} else {
					return report, fmt.Errorf("compile default resume pdf: %w", cErr)
				}
			} else if len(compiled.PDFBytes) > 0 {
				hasResumePDF = true
				if err := writeHashedFile(outDir, "resume.pdf", compiled.PDFBytes, prevManifest, &nextManifest, &report); err != nil {
					return report, err
				}
				nextManifest.Hashes["resume.pdf:input"] = resumeInputHash
			}
		}
	}

	for _, rv := range variants {
		if rv.PDFAssetKey == "" {
			continue
		}
		if rv.Visibility != "public" && !rv.IsPublicDefault {
			continue
		}
		if art, aErr := b.repo.GetArtifactByKey(ctx, rv.PDFAssetKey); aErr == nil && art != nil {
			if rawPDF, rErr := readArtifactBytes(ctx, opts.MediaStore, *art); rErr == nil && len(rawPDF) > 0 {
				rel := filepath.ToSlash(filepath.Join("resume", rv.Slug+".pdf"))
				if err := writeHashedFile(outDir, rel, rawPDF, prevManifest, &nextManifest, &report); err != nil {
					return report, err
				}
			}
		}
	}

	recordWrite := func(relPath string, data []byte, hashInput string) error {
		report.TotalRoutes++
		written, wErr := writeRouteHashed(outDir, relPath, data, hashInput, prevManifest, &nextManifest)
		if wErr != nil {
			return wErr
		}
		if written {
			report.RenderedFiles++
			report.ChangedPaths = append(report.ChangedPaths, "/"+strings.TrimSuffix(relPath, "index.html"))
		} else {
			report.SkippedFiles++
		}
		return nil
	}

	renderTemplRoute := func(relPath string, hashParts any, comp templ.Component) error {
		hashInput := epoch + "|" + mustJSON(hashParts)
		sum := sha256HexBytes([]byte(hashInput))
		if prevManifest.Version == epoch && prevManifest.Hashes[relPath] == sum {
			if _, statErr := os.Stat(filepath.Join(outDir, filepath.FromSlash(relPath))); statErr == nil {
				nextManifest.Hashes[relPath] = sum
				report.TotalRoutes++
				report.SkippedFiles++
				return nil
			}
		}
		var buf bytes.Buffer
		if err := comp.Render(ctx, &buf); err != nil {
			return fmt.Errorf("render %s: %w", relPath, err)
		}
		return recordWrite(relPath, buf.Bytes(), hashInput)
	}

	siteCSSRel, siteCSSBytes, err := fingerprintedAsset(AssetsFS, "assets/site.css", "site", ".css")
	if err != nil {
		return BuildReport{}, fmt.Errorf("read embedded site.css: %w", err)
	}
	appJSRel, appJSBytes, err := fingerprintedAsset(AssetsFS, "assets/app.js", "app", ".js")
	if err != nil {
		return BuildReport{}, fmt.Errorf("read embedded app.js: %w", err)
	}
	interestCfg, err := b.repo.GetInterestConfig(ctx)
	if err != nil {
		return BuildReport{}, err
	}

	siteCfg.InterestPublic = interestCfg.Visibility == "public"
	if siteCfg.SiteCSSPath == "" {
		siteCfg.SiteCSSPath = "/" + siteCSSRel
	}
	if siteCfg.AppJSPath == "" {
		siteCfg.AppJSPath = "/" + appJSRel
	}
	if siteCfg.BuildVersion == "" && len(changelogs) > 0 {
		siteCfg.BuildVersion = changelogs[0].Version
	}

	// HTML routes (directory index paths matching CloudFront router.js).
	if err := renderTemplRoute("index.html", []any{publicPortfolio, firstFeed, galleryPhotos, siteCfg},
		templates.HomePage(publicPortfolio, firstFeed, galleryPhotos, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("blogs/index.html", []any{posts, publicAssetURLs, siteCfg},
		templates.BlogsPage(renderedPosts, siteCfg)); err != nil {
		return report, err
	}
	for _, rp := range renderedPosts {
		rel := "blogs/" + rp.Post.Slug + "/index.html"
		if err := renderTemplRoute(rel, []any{rp.Post, publicAssetURLs, siteCfg}, templates.BlogPostPage(rp, siteCfg)); err != nil {
			return report, err
		}
	}
	if err := renderTemplRoute("docs/index.html", []any{docs, docTree, graph, siteCfg},
		templates.DocsIndexPage(docs, docTree, graph, siteCfg)); err != nil {
		return report, err
	}
	for _, rd := range renderedDocs {
		rel := "docs/" + rd.Doc.Slug + "/index.html"
		if err := renderTemplRoute(rel, []any{rd.Doc, rd.HTML, rd.OutgoingLinks, rd.Backlinks, docTree, publicAssetURLs, graph, siteCfg}, templates.DocDetailPage(rd, docTree, graph, siteCfg)); err != nil {
			return report, err
		}
	}
	if err := renderTemplRoute("changelogs/index.html", []any{changelogs, siteCfg},
		templates.ChangelogsPage(renderedChangelogs, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("reference/index.html", []any{publicRefs, siteCfg},
		templates.ReferencesPage(publicRefs, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("hall-of-media/index.html", []any{publicMedia, siteCfg},
		templates.MediaPage(renderedMedia, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("resume/index.html", []any{resumeDoc, hasResumePDF, siteCfg},
		templates.ResumePage(resumeDoc, hasResumePDF, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("faq/index.html", []any{publicPortfolio.FAQ, siteCfg},
		templates.FAQPage(templates.GroupFaqs(publicPortfolio.FAQ), siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("privacy/index.html", []any{publicPortfolio.Basic, siteCfg},
		templates.PrivacyPage(publicPortfolio, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("terms/index.html", []any{publicPortfolio.Basic, siteCfg},
		templates.TermsPage(publicPortfolio, siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("share-target/index.html", siteCfg,
		templates.ShareTargetPage(siteCfg)); err != nil {
		return report, err
	}
	if err := renderTemplRoute("404.html", siteCfg, templates.NotFoundPage(siteCfg)); err != nil {
		return report, err
	}

	// RSS XML.
	postsTime := latestPostTime(posts, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	rssBytes, err := buildRSSXML(posts, postsTime, siteCfg)
	if err != nil {
		return report, err
	}
	if err := recordWrite("rss.xml", rssBytes, string(rssBytes)); err != nil {
		return report, err
	}

	// Optional public Interest Stream (only emitted when visibility == "public").
	if interestCfg.Visibility == "public" {
		fallbackTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		feedBase := strings.TrimRight(strings.TrimSpace(siteCfg.PublicOrigin), "/")
		stream, sErr := interest.BuildMergedStream(ctx, b.repo, interest.BuildOptions{
			ForcePublicOnly: true,
			FeedBaseURL:     feedBase,
			Now:             fallbackTime,
		})
		if sErr != nil {
			return report, sErr
		}
		detTime := latestInterestStreamTime(stream, fallbackTime)
		stream.GeneratedAt = detTime.UTC().Format(time.RFC3339)
		interestRSSURL := "/interest/rss.xml"
		interestJSONURL := "/interest/feed.json"
		if feedBase != "" {
			interestRSSURL = feedBase + interestRSSURL
			interestJSONURL = feedBase + interestJSONURL
		}
		interestRSS, rErr := interest.RenderRSSXML(stream, interestRSSURL, 0)
		if rErr != nil {
			return report, rErr
		}
		if err := recordWrite("interest/rss.xml", interestRSS, string(interestRSS)); err != nil {
			return report, err
		}
		interestJSON, jErr := interest.RenderJSONFeed(stream, interestJSONURL, 0)
		if jErr != nil {
			return report, jErr
		}
		if err := recordWrite("interest/feed.json", interestJSON, string(interestJSON)); err != nil {
			return report, err
		}
		if err := renderTemplRoute("interest/index.html", []any{stream, siteCfg}, templates.InterestPage(stream, siteCfg)); err != nil {
			return report, err
		}
	}

	// JSON data endpoints.
	searchIndex := buildSearchIndex(posts, docs, publicRefs, publicMedia)
	jsonFiles := map[string]any{
		"manifest.json":           buildWebManifest(siteCfg),
		"data/portfolio.json":     publicPortfolio,
		"data/resume.json":        resumeDoc,
		"data/posts.json":         toPublicPosts(posts),
		"data/docs.json":          toPublicDocs(docs),
		"data/docs-pages.json":    DocsPagesPayload{GeneratedAt: docsTS, Pages: docsPages},
		"data/graph.json":         graph,
		"data/references.json":    publicRefs,
		"data/media.json":         publicMedia,
		"data/gallery.json":       galleryPhotos,
		"data/changelogs.json":    changelogs,
		"data/search-index.json":  searchIndex,
		"data/events/latest.json": firstFeed,
	}
	for page := 1; page*eventPageSize < len(publicEvents); page++ {
		start := page * eventPageSize
		end := min(start+eventPageSize, len(publicEvents))
		hasMore := end < len(publicEvents)
		pf := model.PublicEventFeed{
			GeneratedAt: eventsTS,
			Events:      publicEvents[start:end],
			TotalCount:  len(publicEvents),
			Page:        page,
			PageSize:    eventPageSize,
			HasMore:     hasMore,
		}
		if hasMore {
			pf.NextPageURL = fmt.Sprintf("/data/events/page-%d.json", page+1)
		}
		jsonFiles[fmt.Sprintf("data/events/page-%d.json", page)] = pf
	}

	for rel, payload := range jsonFiles {
		raw, mErr := json.MarshalIndent(payload, "", "  ")
		if mErr != nil {
			return report, mErr
		}
		raw = append(raw, '\n')
		if err := recordWrite(rel, raw, string(raw)); err != nil {
			return report, err
		}
	}

	// Embedded static files and compiled assets.
	if err := copyEmbeddedFS(StaticFS, "static", "", outDir, prevManifest, &nextManifest, &report); err != nil {
		return report, err
	}
	if err := copyEmbeddedFS(AssetsFS, "assets", "assets", outDir, prevManifest, &nextManifest, &report); err != nil {
		return report, err
	}
	if err := recordWrite(siteCSSRel, siteCSSBytes, sha256HexBytes(siteCSSBytes)); err != nil {
		return report, err
	}
	if err := recordWrite(appJSRel, appJSBytes, sha256HexBytes(appJSBytes)); err != nil {
		return report, err
	}

	if len(convertedAssets) > 0 {
		relKeys := make([]string, 0, len(convertedAssets))
		for rel := range convertedAssets {
			relKeys = append(relKeys, rel)
		}
		sort.Strings(relKeys)
		for _, rel := range relKeys {
			jpegBytes := convertedAssets[rel]
			if err := recordWrite(rel, jpegBytes, sha256HexBytes(jpegBytes)); err != nil {
				return report, err
			}
		}
	}

	// Public local-only disk artifacts -> assets/<basename>.
	// S3-backed media artifacts carry a /media/... URL served directly by CloudFront.
	for _, art := range artifacts {
		if convertedArtifactIDs[art.ID] || art.FilePath == "" || art.URL != "" {
			continue
		}
		raw, rErr := os.ReadFile(art.FilePath)
		if rErr != nil {
			continue
		}
		base := filepath.Base(art.FilePath)
		if base == "" || base == "." || base == ".." || base == "/" {
			continue
		}
		rel := "assets/" + base
		if err := recordWrite(rel, raw, sha256HexBytes(raw)); err != nil {
			return report, err
		}
	}

	// Clean up stale files previously built by us that are no longer emitted.
	for oldRel := range prevManifest.Hashes {
		if strings.Contains(oldRel, ":") {
			continue
		}
		if _, keep := nextManifest.Hashes[oldRel]; !keep {
			_ = os.Remove(filepath.Join(outDir, filepath.FromSlash(oldRel)))
			report.RemovedFiles++
		}
	}

	if err := saveBuildManifest(filepath.Join(cacheDir, "manifest.json"), nextManifest); err != nil {
		return report, err
	}
	report.DurationMs = time.Since(started).Milliseconds()
	return report, nil
}

func fingerprintedAsset(fsys fs.FS, srcPath, prefix, ext string) (string, []byte, error) {
	raw, err := fs.ReadFile(fsys, srcPath)
	if err != nil {
		return "", nil, err
	}
	sum := sha256HexBytes(raw)
	rel := fmt.Sprintf("assets/%s.%s%s", prefix, sum[:12], ext)
	return rel, raw, nil
}

func copyEmbeddedFS(
	fsys fs.FS,
	srcRoot string,
	dstPrefix string,
	outDir string,
	prev buildManifest,
	next *buildManifest,
	report *BuildReport,
) error {
	return fs.WalkDir(fsys, srcRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(path, srcRoot+"/")
		if strings.HasPrefix(rel, ".") || filepath.Base(rel) == ".gitkeep" {
			return nil
		}
		if dstPrefix != "" {
			rel = dstPrefix + "/" + rel
		}
		raw, rErr := fs.ReadFile(fsys, path)
		if rErr != nil {
			return rErr
		}
		report.TotalRoutes++
		written, wErr := writeRouteHashed(outDir, rel, raw, sha256HexBytes(raw), prev, next)
		if wErr != nil {
			return wErr
		}
		if written {
			report.RenderedFiles++
			report.ChangedPaths = append(report.ChangedPaths, "/"+rel)
		} else {
			report.SkippedFiles++
		}
		return nil
	})
}

func writeHashedFile(outDir, relPath string, data []byte, prev buildManifest, next *buildManifest, report *BuildReport) error {
	if report != nil {
		report.TotalRoutes++
	}
	written, err := writeRouteHashed(outDir, relPath, data, sha256HexBytes(data), prev, next)
	if err != nil {
		return err
	}
	if report != nil {
		if written {
			report.RenderedFiles++
			report.ChangedPaths = append(report.ChangedPaths, "/"+strings.TrimPrefix(relPath, "/"))
		} else {
			report.SkippedFiles++
		}
	}
	return nil
}

func writeRouteHashed(
	outDir, relPath string,
	data []byte,
	hashInput string,
	prev buildManifest,
	next *buildManifest,
) (bool, error) {
	target, err := resolveSafeOutPath(outDir, relPath)
	if err != nil {
		return false, err
	}
	sum := sha256HexBytes([]byte(hashInput))
	next.Hashes[relPath] = sum
	if prev.Hashes[relPath] == sum {
		if _, err := os.Stat(target); err == nil {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func validateSingleSegmentSlug(slug string) error {
	if slug == "" || strings.TrimSpace(slug) != slug {
		return errors.New("slug must be non-empty without leading/trailing whitespace")
	}
	if slug == "." || strings.Contains(slug, "..") || strings.ContainsAny(slug, `/\`) || strings.ContainsRune(slug, 0) {
		return errors.New("slug contains disallowed path characters")
	}
	return nil
}

func validateNestedSlug(slug string) error {
	if slug == "" || strings.TrimSpace(slug) != slug {
		return errors.New("slug must be non-empty without leading/trailing whitespace")
	}
	if strings.HasPrefix(slug, "/") || strings.HasSuffix(slug, "/") ||
		strings.Contains(slug, "..") || strings.ContainsRune(slug, '\\') || strings.ContainsRune(slug, 0) {
		return errors.New("slug contains disallowed path traversal or separator")
	}
	for _, seg := range strings.Split(slug, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("slug contains empty or relative path segment")
		}
	}
	return nil
}

func resolveSafeOutPath(outDir, relPath string) (string, error) {
	cleanOut := filepath.Clean(outDir)
	target := filepath.Clean(filepath.Join(cleanOut, filepath.FromSlash(relPath)))
	rel, err := filepath.Rel(cleanOut, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("output path %q escapes outDir", relPath)
	}
	return target, nil
}

func toPublicPosts(posts []model.Post) []PublicPostEntry {
	out := make([]PublicPostEntry, 0, len(posts))
	for _, p := range posts {
		out = append(out, PublicPostEntry{
			ID:             p.ID,
			Slug:           p.Slug,
			Title:          p.Title,
			Kind:           p.Kind,
			Source:         p.Source,
			Status:         p.Status,
			Published:      p.Published,
			Summary:        p.Summary,
			Tags:           p.Tags,
			Body:           p.Body,
			CoverAssetKey:  p.CoverAssetKey,
			MediaAssetKeys: p.MediaAssetKeys,
			EmbedStatus:    p.EmbedStatus,
			ExternalURL:    p.ExternalURL,
			SocialMeta:     p.SocialMeta,
			PublishedAt:    p.PublishedAt,
			UpdatedAt:      p.UpdatedAt,
			GiscusEnabled:  p.GiscusEnabled,
		})
	}
	return out
}

func toPublicDocs(docs []model.Doc) []PublicDocEntry {
	out := make([]PublicDocEntry, 0, len(docs))
	for _, d := range docs {
		format := "markdown"
		if content.IsCanvasDoc(d) {
			format = "canvas"
		}
		out = append(out, PublicDocEntry{
			ID:        d.ID,
			Slug:      d.Slug,
			Title:     d.Title,
			Category:  d.Category,
			Format:    format,
			Tags:      d.Tags,
			Published: d.Published,
			Body:      d.Body,
			UpdatedAt: d.UpdatedAt,
			Links:     d.Links,
		})
	}
	return out
}

func loadBuildManifest(path string) buildManifest {
	raw, err := os.ReadFile(path)
	if err != nil {
		return buildManifest{Hashes: make(map[string]string)}
	}
	var m buildManifest
	if err := json.Unmarshal(raw, &m); err != nil || m.Hashes == nil {
		return buildManifest{Hashes: make(map[string]string)}
	}
	return m
}

func saveBuildManifest(path string, m buildManifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func readArtifactBytes(ctx context.Context, mediaStore media.ObjectStore, art model.Artifact) ([]byte, error) {
	if mediaStore != nil && (art.StorageKey != "" || art.FilePath != "") {
		raw, _, err := mediaStore.Get(ctx, art.StorageKey, art.FilePath)
		if err == nil && len(raw) > 0 {
			return raw, nil
		}
	}
	if art.FilePath != "" {
		return os.ReadFile(art.FilePath)
	}
	return nil, os.ErrNotExist
}

func rewriteArtifactSliceForWeb(items []model.Artifact, urlByKey map[string]string, convertedIDs map[string]bool) {
	for i := range items {
		a := &items[i]
		resolved := urlByKey[a.AssetKey]
		if resolved == "" {
			resolved = urlByKey[a.ID]
		}
		if resolved == "" {
			continue
		}
		wasHEIC := convertedIDs[a.ID] || media.IsHEIC(nil, a.URL, a.MimeType) || media.IsHEIC(nil, a.StorageKey, a.MimeType)
		if a.URL == "" || wasHEIC {
			a.URL = resolved
			if wasHEIC {
				a.MimeType = "image/jpeg"
			}
		}
	}
}

func rewritePortfolioHEICArtifacts(pub *model.PublicPortfolio, urlByKey map[string]string, convertedIDs map[string]bool) {
	if pub == nil {
		return
	}
	rewriteArtifactSliceForWeb(pub.Artifacts, urlByKey, convertedIDs)
	for i := range pub.Work {
		rewriteArtifactSliceForWeb(pub.Work[i].Artifacts, urlByKey, convertedIDs)
	}
	for i := range pub.Projects {
		rewriteArtifactSliceForWeb(pub.Projects[i].Artifacts, urlByKey, convertedIDs)
	}
	for i := range pub.Awards {
		rewriteArtifactSliceForWeb(pub.Awards[i].Artifacts, urlByKey, convertedIDs)
	}
}

func mergePortfolioRegistryAssets(pub *model.PublicPortfolio, registry []model.Artifact, urlByKey map[string]string) {
	if pub == nil {
		return
	}
	byKey := make(map[string]model.Artifact, len(registry)*2)
	for _, art := range registry {
		if key := strings.TrimSpace(art.AssetKey); key != "" {
			byKey[key] = art
			byKey[strings.TrimPrefix(key, "asset://")] = art
		}
		if id := strings.TrimSpace(art.ID); id != "" {
			byKey[id] = art
			byKey["asset://"+id] = art
		}
	}
	existingIdx := make(map[string]int, len(pub.Artifacts)*2)
	for i, art := range pub.Artifacts {
		if key := strings.TrimSpace(art.AssetKey); key != "" {
			existingIdx[key] = i
			existingIdx[strings.TrimPrefix(key, "asset://")] = i
		}
		if id := strings.TrimSpace(art.ID); id != "" {
			existingIdx[id] = i
			existingIdx["asset://"+id] = i
		}
	}

	resolveAndAttach := func(rawKey string) {
		trimmed := strings.TrimSpace(rawKey)
		if trimmed == "" {
			return
		}
		noPrefix := strings.TrimPrefix(trimmed, "asset://")
		resolvedURL := urlByKey[trimmed]
		if resolvedURL == "" {
			resolvedURL = urlByKey[noPrefix]
		}
		if idx, ok := existingIdx[trimmed]; ok {
			if pub.Artifacts[idx].URL == "" && resolvedURL != "" {
				pub.Artifacts[idx].URL = resolvedURL
			}
			return
		}
		if idx, ok := existingIdx[noPrefix]; ok {
			if pub.Artifacts[idx].URL == "" && resolvedURL != "" {
				pub.Artifacts[idx].URL = resolvedURL
			}
			return
		}
		art, ok := byKey[trimmed]
		if !ok {
			art, ok = byKey[noPrefix]
		}
		if !ok {
			if resolvedURL == "" {
				return
			}
			art = model.Artifact{
				ID:         noPrefix,
				AssetKey:   trimmed,
				Kind:       "image",
				Visibility: "public",
			}
		}
		if resolvedURL != "" {
			art.URL = resolvedURL
		}
		art.FilePath = ""
		if art.URL == "" {
			return
		}
		idx := len(pub.Artifacts)
		pub.Artifacts = append(pub.Artifacts, art)
		if key := strings.TrimSpace(art.AssetKey); key != "" {
			existingIdx[key] = idx
			existingIdx[strings.TrimPrefix(key, "asset://")] = idx
		}
		if id := strings.TrimSpace(art.ID); id != "" {
			existingIdx[id] = idx
			existingIdx["asset://"+id] = idx
		}
	}

	resolveAndAttach(pub.Basic.PictureAssetKey)
	if strings.HasPrefix(strings.TrimSpace(pub.Basic.Picture), "asset://") {
		resolveAndAttach(pub.Basic.Picture)
	}
	for _, w := range pub.Work {
		resolveAndAttach(w.IconAssetKey)
	}
}

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func latestTimestamp(fallback string, candidates ...string) string {
	var bestTime time.Time
	hasBest := false
	for _, c := range candidates {
		s := strings.TrimSpace(c)
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			if !hasBest || t.After(bestTime) {
				bestTime = t.UTC()
				hasBest = true
			}
		}
	}
	if hasBest {
		return bestTime.Format(time.RFC3339)
	}
	return fallback
}

func latestDocTimestamp(docs []model.Doc, fallback string) string {
	vals := make([]string, 0, len(docs))
	for _, d := range docs {
		if d.Published {
			vals = append(vals, d.UpdatedAt)
		}
	}
	return latestTimestamp(fallback, vals...)
}

func latestEventTimestamp(evts []model.PublicEvent, fallback string) string {
	vals := make([]string, 0, len(evts))
	for _, e := range evts {
		vals = append(vals, e.Timestamp)
	}
	return latestTimestamp(fallback, vals...)
}

func latestInterestStreamTime(stream model.MergedFeedStream, fallback time.Time) time.Time {
	vals := make([]string, 0, len(stream.Items)+1)
	if stream.Config.UpdatedAt != "" {
		vals = append(vals, stream.Config.UpdatedAt)
	}
	for _, it := range stream.Items {
		if it.PublishedAt != "" {
			vals = append(vals, it.PublishedAt)
		}
	}
	ts := latestTimestamp("", vals...)
	if ts == "" {
		return fallback
	}
	parsed, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return fallback
	}
	return parsed.UTC()
}

func latestPostTime(posts []model.Post, fallback time.Time) time.Time {
	vals := make([]string, 0, len(posts)*2)
	for _, p := range posts {
		if p.PublishedAt != "" {
			vals = append(vals, p.PublishedAt)
		}
		if p.UpdatedAt != "" {
			vals = append(vals, p.UpdatedAt)
		}
	}
	ts := latestTimestamp("", vals...)
	if ts == "" {
		return fallback
	}
	parsed, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return fallback
	}
	return parsed.UTC()
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func resolveEffectiveSiteConfig(base templates.SiteConfig, pub model.PublicPortfolio) templates.SiteConfig {
	out := base
	if strings.TrimSpace(out.OwnerName) == "" {
		if name := strings.TrimSpace(pub.Basic.Name); name != "" {
			out.OwnerName = name
		} else {
			out.OwnerName = "Big Boi"
		}
	}
	if strings.TrimSpace(out.SiteTitle) == "" {
		out.SiteTitle = out.OwnerName
	}
	if strings.TrimSpace(out.SiteDescription) == "" {
		out.SiteDescription = strings.TrimSpace(pub.Basic.Summary)
	}
	out.PublicOrigin = strings.TrimRight(strings.TrimSpace(out.PublicOrigin), "/")
	if out.PublicOrigin == "" {
		if site := strings.TrimRight(strings.TrimSpace(pub.Basic.Website), "/"); strings.HasPrefix(site, "http://") || strings.HasPrefix(site, "https://") {
			out.PublicOrigin = site
		}
	}
	return out
}

func siteHostFromOrigin(origin string) string {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}

func canonicalBlogURL(cfg templates.SiteConfig, slug string) string {
	if cfg.SubdomainRouting {
		if host := siteHostFromOrigin(cfg.PublicOrigin); host != "" {
			return "https://blogs." + host + "/" + slug
		}
	}
	if origin := strings.TrimRight(strings.TrimSpace(cfg.PublicOrigin), "/"); origin != "" {
		return origin + "/blogs/" + slug
	}
	return "/blogs/" + slug
}

func buildWebManifest(cfg templates.SiteConfig) map[string]any {
	brand := templates.SiteBrandName(cfg)
	return map[string]any{
		"id":               "/",
		"name":             brand,
		"short_name":       brand,
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": "#0E161C",
		"theme_color":      "#0E7C95",
		"icons": []map[string]any{
			{
				"src":     "/images/icon-192.png",
				"sizes":   "192x192",
				"type":    "image/png",
				"purpose": "any maskable",
			},
			{
				"src":     "/images/icon-512.png",
				"sizes":   "512x512",
				"type":    "image/png",
				"purpose": "any maskable",
			},
		},
		"share_target": map[string]any{
			"action": "/share-target",
			"method": "GET",
			"params": map[string]string{
				"title": "title",
				"text":  "text",
				"url":   "url",
			},
		},
	}
}

func buildRSSXML(posts []model.Post, now time.Time, cfg templates.SiteConfig) ([]byte, error) {
	baseOrigin := strings.TrimRight(strings.TrimSpace(cfg.PublicOrigin), "/")
	brand := templates.SiteBrandName(cfg)
	owner := templates.SiteOwnerName(cfg)
	feedDesc := strings.TrimSpace(cfg.SiteDescription)
	if feedDesc == "" {
		feedDesc = "Articles, thoughts, and engineering notes from " + owner + "."
	}
	feedLink := baseOrigin
	if feedLink == "" {
		feedLink = "/"
	}

	items := make([]rssItem, 0, len(posts))
	for _, p := range posts {
		pubStr := p.PublishedAt
		if pubStr == "" {
			pubStr = p.UpdatedAt
		}
		t, err := time.Parse(time.RFC3339, pubStr)
		if err != nil {
			t = now
		}
		link := "/blogs/" + p.Slug
		if baseOrigin != "" {
			link = baseOrigin + link
		}
		desc := p.Summary
		if desc == "" {
			desc = p.Title
		}
		items = append(items, rssItem{
			Title:       p.Title,
			Link:        link,
			GUID:        link,
			PubDate:     t.UTC().Format(time.RFC1123Z),
			Description: desc,
		})
	}
	feed := rssFeed{
		Version: "2.0",
		Channel: rssChannel{
			Title:         brand,
			Link:          feedLink,
			Description:   feedDesc,
			LastBuildDate: now.UTC().Format(time.RFC1123Z),
			Items:         items,
		},
	}
	body, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), body...), nil
}

func buildSearchIndex(posts []model.Post, docs []model.Doc, refs []model.PublicReference, mediaItems []model.MediaReview) []SearchIndexEntry {
	out := make([]SearchIndexEntry, 0, len(posts)+len(docs)+len(refs)+len(mediaItems))
	for _, p := range posts {
		out = append(out, SearchIndexEntry{
			Type:    "post",
			ID:      p.ID,
			Title:   p.Title,
			URL:     "/blogs/" + p.Slug,
			Summary: p.Summary,
			Tags:    p.Tags,
		})
	}
	for _, d := range docs {
		if !d.Published {
			continue
		}
		out = append(out, SearchIndexEntry{
			Type:  "doc",
			ID:    d.ID,
			Title: d.Title,
			URL:   "/docs/" + d.Slug,
			Tags:  d.Tags,
		})
	}
	for _, r := range refs {
		out = append(out, SearchIndexEntry{
			Type:    "reference",
			ID:      r.ID,
			Title:   r.Title,
			URL:     "/reference",
			Summary: r.Description,
			Tags:    r.Tags,
		})
	}
	for _, m := range mediaItems {
		out = append(out, SearchIndexEntry{
			Type:    "media",
			ID:      m.ID,
			Title:   m.Title,
			URL:     "/hall-of-media",
			Summary: m.MediaType,
			Tags:    m.Genres,
		})
	}
	return out
}

func emptyPublicPortfolio(nowISO string) model.PublicPortfolio {
	return model.PublicPortfolio{
		SchemaVersion: "2.0.0",
		UpdatedAt:     nowISO,
		Basic: model.PublicBasicInfo{
			Name:     "Big Boi",
			Label:    "Software Engineer",
			Email:    "",
			Website:  "https://example.com",
			Profiles: []model.Profile{},
		},
		Work:         []model.PublicWorkEntry{},
		Volunteer:    []model.VolunteerEntry{},
		Education:    []model.EducationEntry{},
		Awards:       []model.AwardEntry{},
		Publications: []model.PublicationEntry{},
		Skills:       []model.SkillGroup{},
		Languages:    []model.LanguageEntry{},
		Projects:     []model.PublicProjectEntry{},
		Interests:    []model.InterestEntry{},
		References:   []model.EndorsementEntry{},
		Custom: model.CustomPortfolio{
			Affiliations: []model.Affiliation{},
			Bio:          []string{},
			KeywordTags:  []string{},
			Contacts:     []model.ContactLink{},
		},
		FAQ:       []model.FaqEntry{},
		Artifacts: []model.Artifact{},
	}
}

func loadEmbeddedChangelogs() []model.ChangelogEntry {
	if len(EmbeddedChangelogsJSON) > 0 {
		var entries []model.ChangelogEntry
		if err := json.Unmarshal(EmbeddedChangelogsJSON, &entries); err == nil && len(entries) > 0 {
			return entries
		}
	}
	return []model.ChangelogEntry{
		{
			ID:           "v2.0.0",
			Repo:         "bdatdo0601/big-boi",
			Series:       "v2",
			Version:      "v2.0.0",
			Title:        "Big Boi v2 Go + templ + Typst Cutover",
			BodyMarkdown: "Single Go binary with Fleet Plugin Store, incremental Go SSG, Swup transitions, and 1-page US Letter Typst resumes.",
			ReleaseURL:   "https://github.com/bdatdo0601/big-boi/releases",
			PublishedAt:  "2026-12-09T12:00:00Z",
			Categories:   []string{"feat"},
			CommitCount:  1,
		},
	}
}
