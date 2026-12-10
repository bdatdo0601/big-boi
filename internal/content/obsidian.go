// Package content syncs Obsidian markdown posts/docs and builds the wikilink graph.
package content

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
	"gopkg.in/yaml.v3"
)

var (
	nonSlugRe        = regexp.MustCompile(`[^a-z0-9]+`)
	wikiLinkRe       = regexp.MustCompile(`\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|[^\]]+)?\]\]`)
	imgEmbedTargetRe = regexp.MustCompile(`!\[\[([^\]|#]+)(?:\|[^\]]+)?\]\]`)
	mdLinkRe         = regexp.MustCompile(`\[[^\]]+\]\(([^)#:\s]+\.mdx?)\)`)
	frontMatter      = "---\n"
)

// Slugify converts arbitrary text into lowercase kebab-case.
func Slugify(value string) string {
	cleaned := nonSlugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(value)), "-")
	cleaned = strings.Trim(cleaned, "-")
	if cleaned == "" {
		return "untitled"
	}
	return cleaned
}

// ParseFrontmatter splits YAML frontmatter from markdown body.
func ParseFrontmatter(raw string) (map[string]any, string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, frontMatter) {
		return map[string]any{}, strings.TrimSpace(normalized), nil
	}
	rest := normalized[len(frontMatter):]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return map[string]any{}, strings.TrimSpace(normalized), nil
	}
	yamlBlock := rest[:idx]
	after := rest[idx+len("\n---"):]
	after = strings.TrimPrefix(after, "\n")

	fm := make(map[string]any)
	if err := yaml.Unmarshal([]byte(yamlBlock), &fm); err != nil {
		return nil, "", fmt.Errorf("parse yaml frontmatter: %w", err)
	}
	if fm == nil {
		fm = make(map[string]any)
	}
	return fm, strings.TrimSpace(after), nil
}

// ParsePostMarkdown parses a Markdown/MDX file into a model.Post plus extra frontmatter fields.
func ParsePostMarkdown(raw, sourceFilePath, fallbackNowISO string) (model.Post, map[string]any, error) {
	if fallbackNowISO == "" {
		fallbackNowISO = time.Now().UTC().Format(time.RFC3339)
	}
	fm, body, err := ParseFrontmatter(raw)
	if err != nil {
		return model.Post{}, nil, err
	}

	base := strings.TrimSuffix(filepath.Base(sourceFilePath), filepath.Ext(sourceFilePath))
	title := stringField(fm, "title", base)
	slug := Slugify(stringField(fm, "slug", title))
	id := stringField(fm, "id", "")
	if id == "" {
		id = "post-" + store.SHA256Hex(sourceFilePath)[:12]
	}

	publish := boolField(fm, "publish", false)
	if _, ok := fm["published"]; ok {
		publish = boolField(fm, "published", publish)
	}
	status := stringField(fm, "status", "")
	if status == "" {
		if publish {
			status = "published"
		} else {
			status = "draft"
		}
	}
	kind := stringField(fm, "kind", "article")
	source := stringField(fm, "source", "obsidian")
	publishedAt := stringField(fm, "publishedAt", "")
	if publishedAt == "" && publish {
		publishedAt = fallbackNowISO
	}
	updatedAt := stringField(fm, "updatedAt", fallbackNowISO)
	giscusEnabled := boolField(fm, "giscusEnabled", true)

	post := model.Post{
		ID:             id,
		Slug:           slug,
		Title:          title,
		Kind:           kind,
		Source:         source,
		Status:         status,
		Published:      publish,
		Summary:        stringField(fm, "summary", ""),
		Tags:           stringSliceField(fm, "tags"),
		Body:           body,
		CoverAssetKey:  stringField(fm, "coverAssetKey", ""),
		MediaAssetKeys: stringSliceField(fm, "mediaAssetKeys"),
		EmbedStatus:    stringField(fm, "embedStatus", ""),
		ExternalURL:    stringField(fm, "externalUrl", ""),
		PublishedAt:    publishedAt,
		UpdatedAt:      updatedAt,
		GiscusEnabled:  giscusEnabled,
		SourceFilePath: sourceFilePath,
	}
	post.ContentHash = store.SHA256Hex(post.Title + "\n" + post.Summary + "\n" + post.Body)

	known := map[string]bool{
		"id": true, "title": true, "slug": true, "kind": true, "source": true,
		"status": true, "publish": true, "published": true, "summary": true,
		"tags": true, "coverAssetKey": true, "mediaAssetKeys": true, "embedStatus": true,
		"externalUrl": true, "publishedAt": true, "updatedAt": true, "giscusEnabled": true,
	}
	extra := make(map[string]any)
	for k, v := range fm {
		if !known[k] {
			extra[k] = v
		}
	}
	return post, extra, nil
}

// SerializePostMarkdown serializes a model.Post to YAML frontmatter + Markdown body.
func SerializePostMarkdown(post model.Post, extra map[string]any) (string, error) {
	fm := make(map[string]any, len(extra)+12)
	for k, v := range extra {
		fm[k] = v
	}
	fm["id"] = post.ID
	fm["title"] = post.Title
	fm["slug"] = post.Slug
	fm["kind"] = nonEmpty(post.Kind, "article")
	fm["source"] = nonEmpty(post.Source, "obsidian")
	fm["status"] = nonEmpty(post.Status, "draft")
	fm["publish"] = post.Published
	if post.Tags != nil {
		fm["tags"] = post.Tags
	} else {
		fm["tags"] = []string{}
	}
	fm["updatedAt"] = post.UpdatedAt
	fm["giscusEnabled"] = post.GiscusEnabled
	if post.Summary != "" {
		fm["summary"] = post.Summary
	}
	if post.CoverAssetKey != "" {
		fm["coverAssetKey"] = post.CoverAssetKey
	}
	if len(post.MediaAssetKeys) > 0 {
		fm["mediaAssetKeys"] = post.MediaAssetKeys
	}
	if post.EmbedStatus != "" {
		fm["embedStatus"] = post.EmbedStatus
	}
	if post.ExternalURL != "" {
		fm["externalUrl"] = post.ExternalURL
	}
	if post.PublishedAt != "" {
		fm["publishedAt"] = post.PublishedAt
	}

	yamlBytes, err := yaml.Marshal(fm)
	if err != nil {
		return "", err
	}
	body := strings.TrimSpace(post.Body)
	if body == "" {
		return "---\n" + string(yamlBytes) + "---\n", nil
	}
	return "---\n" + string(yamlBytes) + "---\n\n" + body + "\n", nil
}

// WritePostAtomically writes a post Markdown file via temp-file + rename and returns its SHA-256 hash.
func WritePostAtomically(filePath string, post model.Post, extra map[string]any) (string, error) {
	content, err := SerializePostMarkdown(post, extra)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return "", err
	}
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	tmp := fmt.Sprintf("%s.%s.tmp", filePath, hex.EncodeToString(suffix[:]))
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filePath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return store.SHA256Hex(content), nil
}

// ExtractDocLinks extracts unique target slugs from [[wikilink]] and relative .md/.mdx links.
func ExtractDocLinks(markdownBody string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(slug string) {
		if slug != "" && !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	for _, m := range wikiLinkRe.FindAllStringSubmatch(markdownBody, -1) {
		if len(m) > 1 {
			add(Slugify(m[1]))
		}
	}
	for _, m := range mdLinkRe.FindAllStringSubmatch(markdownBody, -1) {
		if len(m) > 1 {
			base := strings.TrimSuffix(filepath.Base(m[1]), filepath.Ext(m[1]))
			add(Slugify(base))
		}
	}
	sort.Strings(out)
	return out
}

// CollectMarkdownFiles walks rootDir returning sorted .md/.mdx paths, skipping dotfiles.
func CollectMarkdownFiles(rootDir string) ([]string, error) {
	info, err := os.Stat(rootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	var files []string
	err = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") && path != rootDir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && (strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".mdx")) {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// DraftSyncResult summarizes one Obsidian drafts folder sync pass.
type DraftSyncResult struct {
	Synced  int `json:"synced"`
	Deleted int `json:"deleted"`
	Skipped int `json:"skipped"`
}

// IsPathWithin reports whether targetPath resides inside rootDir.
func IsPathWithin(targetPath, rootDir string) bool {
	if strings.TrimSpace(targetPath) == "" || strings.TrimSpace(rootDir) == "" {
		return false
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		absRoot = filepath.Clean(rootDir)
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		absTarget = filepath.Clean(targetPath)
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// MoveOrDeleteDraftFile removes a graduated draft file or moves it to archiveDir when configured.
func MoveOrDeleteDraftFile(filePath, archiveDir string) error {
	cleanSrc := strings.TrimSpace(filePath)
	if cleanSrc == "" {
		return nil
	}
	if _, err := os.Stat(cleanSrc); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	cleanArchive := strings.TrimSpace(archiveDir)
	if cleanArchive == "" {
		if err := os.Remove(cleanSrc); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(cleanArchive, 0o755); err != nil {
		return err
	}
	base := filepath.Base(cleanSrc)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	dst := filepath.Join(cleanArchive, base)
	if _, err := os.Stat(dst); err == nil {
		var suffix [3]byte
		_, _ = rand.Read(suffix[:])
		dst = filepath.Join(cleanArchive, fmt.Sprintf("%s-%s-%s%s", stem, time.Now().UTC().Format("20060102T150405"), hex.EncodeToString(suffix[:]), ext))
	}
	if err := os.Rename(cleanSrc, dst); err == nil {
		return nil
	}
	raw, err := os.ReadFile(cleanSrc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		return err
	}
	if err := os.Remove(cleanSrc); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SyncObsidianDraftsFolder syncs Markdown files in draftsDir as Obsidian drafts and prunes deleted draft records.
func SyncObsidianDraftsFolder(ctx context.Context, draftsDir string, repo *store.Repository) (DraftSyncResult, error) {
	var res DraftSyncResult
	cleanDir := strings.TrimSpace(draftsDir)
	if cleanDir == "" {
		return res, nil
	}
	info, err := os.Stat(cleanDir)
	if err != nil || !info.IsDir() {
		return res, nil
	}
	files, err := CollectMarkdownFiles(cleanDir)
	if err != nil {
		return res, err
	}

	existingPosts, err := repo.ListPosts(ctx, false)
	if err != nil {
		return res, err
	}
	byPath := make(map[string]*model.Post, len(existingPosts))
	byID := make(map[string]*model.Post, len(existingPosts))
	for i := range existingPosts {
		p := &existingPosts[i]
		byID[p.ID] = p
		if p.SourceFilePath != "" {
			byPath[filepath.Clean(p.SourceFilePath)] = p
		}
	}

	seenPaths := make(map[string]bool, len(files))
	for _, path := range files {
		cleanPath := filepath.Clean(path)
		seenPaths[cleanPath] = true

		raw, rErr := os.ReadFile(cleanPath)
		if rErr != nil {
			return res, rErr
		}
		fm, _, fmErr := ParseFrontmatter(string(raw))
		if fmErr != nil {
			return res, fmErr
		}
		post, _, pErr := ParsePostMarkdown(string(raw), cleanPath, "")
		if pErr != nil {
			return res, pErr
		}
		if stringField(fm, "id", "") == "" {
			relPath, relErr := filepath.Rel(cleanDir, cleanPath)
			if relErr != nil {
				relPath = filepath.Base(cleanPath)
			}
			post.ID = "post-obs-" + store.SHA256Hex(filepath.ToSlash(relPath))[:12]
		}

		// Vault drafts always sync as drafts owned by Obsidian until graduated in Studio.
		post.Source = "obsidian"
		post.Status = "draft"
		post.Published = false
		post.PublishedAt = ""
		post.SourceFilePath = cleanPath
		post.HasUnpublishedChanges = false

		existing := byPath[cleanPath]
		if existing == nil {
			existing = byID[post.ID]
		}
		if existing != nil {
			if existing.Published || existing.Status == "published" {
				res.Skipped++
				continue
			}
			post.ID = existing.ID
			if existing.ContentHash == post.ContentHash &&
				existing.Title == post.Title &&
				existing.Summary == post.Summary &&
				existing.Kind == post.Kind &&
				existing.Slug == post.Slug &&
				existing.Status == "draft" &&
				!existing.Published &&
				filepath.Clean(existing.SourceFilePath) == cleanPath &&
				slices.Equal(existing.Tags, post.Tags) {
				res.Skipped++
				continue
			}
		}

		if _, uErr := repo.UpsertPost(ctx, post); uErr != nil {
			return res, uErr
		}
		res.Synced++
	}

	for _, existing := range existingPosts {
		if existing.Source != "obsidian" || existing.SourceFilePath == "" || existing.Status != "draft" || existing.Published {
			continue
		}
		if !IsPathWithin(existing.SourceFilePath, cleanDir) {
			continue
		}
		if seenPaths[filepath.Clean(existing.SourceFilePath)] {
			continue
		}
		if dErr := repo.DeletePost(ctx, existing.ID); dErr != nil && !errors.Is(dErr, store.ErrNotFound) {
			return res, dErr
		}
		res.Deleted++
	}
	return res, nil
}

// SyncObsidianPostsFolder delegates to SyncObsidianDraftsFolder for callers expecting a post count.
func SyncObsidianPostsFolder(ctx context.Context, postsDir string, repo *store.Repository) (int, error) {
	res, err := SyncObsidianDraftsFolder(ctx, postsDir, repo)
	return res.Synced, err
}

// DocSyncResult summarizes one Obsidian docs folder sync pass.
type DocSyncResult struct {
	Synced  int `json:"synced"`
	Deleted int `json:"deleted"`
	Skipped int `json:"skipped"`
	Total   int `json:"total"`
}

// SyncObsidianDocsFolder syncs Obsidian docs and builds wikilink graph targets.
func SyncObsidianDocsFolder(ctx context.Context, docsDir string, repo *store.Repository, generatedAt string) (int, model.DocGraph, error) {
	res, graph, err := SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, generatedAt)
	return res.Total, graph, err
}

// SyncObsidianDocsFolderWithResult syncs Obsidian docs incrementally, prunes removed docs, and builds wikilink graph targets.
func SyncObsidianDocsFolderWithResult(ctx context.Context, docsDir string, repo *store.Repository, generatedAt string) (DocSyncResult, model.DocGraph, error) {
	var res DocSyncResult
	if generatedAt == "" {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	cleanDir := strings.TrimSpace(docsDir)
	if cleanDir == "" {
		return res, model.DocGraph{}, nil
	}
	info, statErr := os.Stat(cleanDir)
	if statErr != nil || !info.IsDir() {
		return res, model.DocGraph{}, nil
	}
	files, err := CollectMarkdownFiles(cleanDir)
	if err != nil {
		return res, model.DocGraph{}, err
	}

	existingDocs, err := repo.ListDocs(ctx)
	if err != nil {
		return res, model.DocGraph{}, err
	}
	existingByID := make(map[string]model.Doc, len(existingDocs))
	for _, d := range existingDocs {
		existingByID[d.ID] = d
	}

	type staged struct {
		doc       model.Doc
		linkSlugs []string
	}
	items := make([]staged, 0, len(files))
	slugToID := make(map[string]string, len(files)*2)

	for _, fullPath := range files {
		relPath, err := filepath.Rel(cleanDir, fullPath)
		if err != nil {
			relPath = filepath.Base(fullPath)
		}
		relSlash := filepath.ToSlash(relPath)
		section := filepath.ToSlash(filepath.Dir(relPath))
		if section == "." {
			section = "root"
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return res, model.DocGraph{}, err
		}
		fm, body, err := ParseFrontmatter(string(raw))
		if err != nil {
			return res, model.DocGraph{}, err
		}
		baseName := strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath))
		title := stringField(fm, "title", baseName)
		tags := stringSliceField(fm, "tags")
		published := boolField(fm, "published", true)
		slugNoExt := strings.TrimSuffix(relSlash, filepath.Ext(relSlash))
		parts := strings.Split(slugNoExt, "/")
		for i, p := range parts {
			parts[i] = Slugify(p)
		}
		slug := strings.Join(parts, "/")
		id := Slugify(baseName)
		if section != "root" {
			id = Slugify(strings.ReplaceAll(slugNoExt, "/", "-"))
		}
		stat, err := os.Stat(fullPath)
		updated := generatedAt
		if err == nil {
			updated = stat.ModTime().UTC().Format(time.RFC3339)
		}

		slugToID[Slugify(baseName)] = id
		slugToID[id] = id
		slugToID[slug] = id

		items = append(items, staged{
			doc: model.Doc{
				ID:             id,
				Slug:           slug,
				Title:          title,
				Category:       section,
				Tags:           tags,
				Published:      published,
				Body:           body,
				SourceFilePath: relSlash,
				ContentHash:    store.SHA256Hex(string(raw)),
				UpdatedAt:      updated,
			},
			linkSlugs: ExtractDocLinks(body),
		})
	}

	docs := make([]model.Doc, 0, len(items))
	seenIDs := make(map[string]bool, len(items))
	for _, item := range items {
		targets := make([]string, 0, len(item.linkSlugs))
		seenTarget := make(map[string]bool)
		for _, ls := range item.linkSlugs {
			if targetID, ok := slugToID[ls]; ok && targetID != item.doc.ID && !seenTarget[targetID] {
				seenTarget[targetID] = true
				targets = append(targets, targetID)
			}
		}
		item.doc.Links = targets
		seenIDs[item.doc.ID] = true

		if prev, ok := existingByID[item.doc.ID]; ok &&
			prev.ContentHash == item.doc.ContentHash &&
			prev.Title == item.doc.Title &&
			prev.Slug == item.doc.Slug &&
			prev.Category == item.doc.Category &&
			prev.Published == item.doc.Published &&
			prev.SourceFilePath == item.doc.SourceFilePath &&
			slices.Equal(prev.Tags, item.doc.Tags) &&
			slices.Equal(prev.Links, item.doc.Links) {
			res.Skipped++
			docs = append(docs, prev)
			continue
		}

		saved, err := repo.UpsertDoc(ctx, item.doc)
		if err != nil {
			return res, model.DocGraph{}, err
		}
		res.Synced++
		docs = append(docs, saved)
	}

	for id, prev := range existingByID {
		if seenIDs[id] || strings.TrimSpace(prev.SourceFilePath) == "" {
			continue
		}
		if dErr := repo.DeleteDoc(ctx, id); dErr != nil && !errors.Is(dErr, store.ErrNotFound) {
			return res, model.DocGraph{}, dErr
		}
		res.Deleted++
	}

	res.Total = len(docs)
	return res, BuildDocGraph(docs, generatedAt), nil
}

// BuildDocGraph builds nodes and edges from a slice of Docs.
func BuildDocGraph(docs []model.Doc, generatedAt string) model.DocGraph {
	if generatedAt == "" {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	slugToID := make(map[string]string, len(docs)*3)
	nodes := make([]model.DocNode, 0, len(docs))
	for _, d := range docs {
		slugToID[d.ID] = d.ID
		slugToID[d.Slug] = d.ID
		slugToID[Slugify(filepath.Base(d.Slug))] = d.ID
		tags := d.Tags
		if tags == nil {
			tags = []string{}
		}
		nodes = append(nodes, model.DocNode{
			ID:        d.ID,
			Slug:      d.Slug,
			Title:     d.Title,
			Section:   nonEmpty(d.Category, "root"),
			Tags:      tags,
			UpdatedAt: d.UpdatedAt,
		})
	}
	edges := make([]model.DocGraphEdge, 0)
	seen := make(map[string]bool)
	for _, d := range docs {
		candidates := d.Links
		if len(candidates) == 0 {
			candidates = ExtractDocLinks(d.Body)
		}
		for _, target := range candidates {
			targetID, ok := slugToID[target]
			if !ok || targetID == d.ID {
				continue
			}
			key := d.ID + "->" + targetID
			if !seen[key] {
				seen[key] = true
				edges = append(edges, model.DocGraphEdge{Source: d.ID, Target: targetID})
			}
		}
	}
	return model.DocGraph{
		GeneratedAt: generatedAt,
		Nodes:       nodes,
		Edges:       edges,
	}
}

func stringField(m map[string]any, key, fallback string) string {
	val, ok := m[key]
	if !ok || val == nil {
		return fallback
	}
	if s, ok := val.(string); ok {
		s = strings.TrimSpace(s)
		if s != "" {
			return s
		}
	}
	return fallback
}

func boolField(m map[string]any, key string, fallback bool) bool {
	val, ok := m[key]
	if !ok || val == nil {
		return fallback
	}
	if b, ok := val.(bool); ok {
		return b
	}
	return fallback
}

func stringSliceField(m map[string]any, key string) []string {
	val, ok := m[key]
	if !ok || val == nil {
		return []string{}
	}
	items, ok := val.([]any)
	if !ok {
		if ss, ok := val.([]string); ok {
			return ss
		}
		return []string{}
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func nonEmpty(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// SyncObsidianAttachments scans Obsidian posts/docs for ![[image.ext]] embeds and uploads them to mediaStore.
func SyncObsidianAttachments(
	ctx context.Context,
	postsDir, docsDir string,
	repo *store.Repository,
	mediaStore media.ObjectStore,
) (int, error) {
	if mediaStore == nil || repo == nil {
		return 0, nil
	}
	posts, err := repo.ListPosts(ctx, false)
	if err != nil {
		return 0, err
	}
	docs, err := repo.ListDocs(ctx)
	if err != nil {
		return 0, err
	}

	type attachmentRef struct {
		target     string
		sourceFile string
		isPublic   bool
	}
	refsByPath := make(map[string]attachmentRef)
	collect := func(body, sourcePath string, isPublic bool) {
		for _, m := range imgEmbedTargetRe.FindAllStringSubmatch(body, -1) {
			if len(m) < 2 {
				continue
			}
			target := strings.TrimSpace(m[1])
			if !isSupportedImageExt(filepath.Ext(target)) {
				continue
			}
			resolved := findAttachmentFile(target, sourcePath, postsDir, docsDir)
			if resolved == "" {
				continue
			}
			prev, exists := refsByPath[resolved]
			if exists {
				if isPublic {
					prev.isPublic = true
					refsByPath[resolved] = prev
				}
				continue
			}
			refsByPath[resolved] = attachmentRef{
				target:     target,
				sourceFile: sourcePath,
				isPublic:   isPublic,
			}
		}
	}
	for _, p := range posts {
		collect(p.Body, p.SourceFilePath, p.Published)
	}
	for _, d := range docs {
		collect(d.Body, d.SourceFilePath, d.Published)
	}

	if len(refsByPath) == 0 {
		return 0, nil
	}

	paths := make([]string, 0, len(refsByPath))
	for p := range refsByPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	synced := 0
	nowISO := time.Now().UTC().Format(time.RFC3339)
	for _, fp := range paths {
		ref := refsByPath[fp]
		data, rErr := os.ReadFile(fp)
		if rErr != nil || len(data) == 0 {
			continue
		}
		sha := store.SHA256Hex(string(data))
		id := "obs-" + sha[:12]
		assetKey := "asset://" + id
		vis := "private"
		if ref.isPublic {
			vis = "public"
		}
		ext := strings.ToLower(filepath.Ext(fp))
		mimeType := http.DetectContentType(data)
		if ext == ".svg" {
			mimeType = "image/svg+xml"
		}

		existing, _ := repo.GetArtifactByKey(ctx, assetKey)
		if existing != nil && existing.Visibility == vis && existing.StorageKey != "" {
			continue
		}

		var stored media.StoredObject
		if existing != nil && existing.StorageKey != "" {
			newKey := media.BuildKey(media.CategoryUploads, vis, sha, ext, "")
			moved, mErr := mediaStore.Move(ctx, existing.StorageKey, newKey, nonEmpty(existing.MimeType, mimeType))
			if mErr != nil {
				return synced, mErr
			}
			stored = moved
		} else {
			putRes, pErr := mediaStore.Put(ctx, media.PutInput{
				Category:    media.CategoryUploads,
				Visibility:  vis,
				SHA256:      sha,
				Ext:         ext,
				ContentType: mimeType,
				Data:        data,
			})
			if pErr != nil {
				return synced, pErr
			}
			stored = putRes
		}

		createdAt := nowISO
		if existing != nil && existing.CreatedAt != "" {
			createdAt = existing.CreatedAt
		}
		art := model.Artifact{
			ID:         id,
			AssetKey:   assetKey,
			Kind:       "image",
			Title:      filepath.Base(fp),
			URL:        stored.PublicURL,
			MimeType:   mimeType,
			FilePath:   stored.LocalPath,
			StorageKey: stored.StorageKey,
			SHA256:     "sha256:" + sha,
			Visibility: vis,
			CreatedAt:  createdAt,
		}
		if _, sErr := repo.SaveArtifact(ctx, art); sErr != nil {
			return synced, sErr
		}
		synced++
	}
	return synced, nil
}

func isSupportedImageExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg":
		return true
	default:
		return false
	}
}

func findAttachmentFile(target, sourceFilePath, postsDir, docsDir string) string {
	cleanTarget := filepath.FromSlash(strings.TrimSpace(target))
	baseTarget := filepath.Base(cleanTarget)
	var roots []string
	if sourceFilePath != "" {
		dir := filepath.Dir(sourceFilePath)
		roots = append(roots, dir, filepath.Join(dir, "attachments"))
	}
	for _, d := range []string{postsDir, docsDir} {
		if d != "" {
			roots = append(roots, d, filepath.Join(d, "attachments"))
		}
	}
	for _, root := range roots {
		for _, rel := range []string{cleanTarget, baseTarget} {
			if rel == "" || rel == "." {
				continue
			}
			cand := filepath.Join(root, rel)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	return ""
}
