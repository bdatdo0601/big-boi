// Package content syncs Obsidian markdown posts/docs and builds the wikilink graph.
package content

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"net/http"
	"net/url"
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
	imgEmbedTargetRe = regexp.MustCompile(`!\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|([^\]]+))?\]\]`)
	mdImgEmbedRe     = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\n]+)\)`)
	mdLinkRe         = regexp.MustCompile(`\[[^\]]+\]\(([^)#:\s]+\.mdx?)\)`)
	assetKeyURLRe    = regexp.MustCompile(`asset://[A-Za-z0-9._-]+`)
	mdAssetRefRe     = regexp.MustCompile(`!?\[[^\]]*\]\((asset://obs-[A-Za-z0-9._-]+)\)`)
	obsidianDimRe    = regexp.MustCompile(`^\d+(?:x\d+)?$`)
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

// NormalizeWikiTargetSlug normalizes a wikilink target (including optional folder slashes) into a slug path.
func NormalizeWikiTargetSlug(target string) string {
	cleaned := strings.Trim(strings.TrimSpace(strings.ReplaceAll(target, "\\", "/")), "/")
	if cleaned == "" {
		return ""
	}
	if !strings.Contains(cleaned, "/") {
		return Slugify(cleaned)
	}
	parts := strings.Split(cleaned, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || trimmed == "." {
			continue
		}
		out = append(out, Slugify(trimmed))
	}
	return strings.Join(out, "/")
}

// ExtractDocLinks extracts unique target slugs from [[wikilink]] and relative .md/.mdx links, ignoring ![[image]] embeds.
func ExtractDocLinks(markdownBody string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(slug string) {
		if slug != "" && !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	for _, idx := range wikiLinkRe.FindAllStringSubmatchIndex(markdownBody, -1) {
		if len(idx) < 4 || idx[2] < 0 || idx[3] < 0 {
			continue
		}
		target := markdownBody[idx[2]:idx[3]]
		if idx[0] > 0 && markdownBody[idx[0]-1] == '!' {
			if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(target)), ".canvas") {
				continue
			}
		}
		add(NormalizeWikiTargetSlug(target))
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
	return collectFilesWithExts(rootDir, ".md", ".mdx")
}

// CollectDocFiles walks rootDir returning sorted .md, .mdx, and .canvas paths, skipping dotfiles.
func CollectDocFiles(rootDir string) ([]string, error) {
	return collectFilesWithExts(rootDir, ".md", ".mdx", ".canvas")
}

func collectFilesWithExts(rootDir string, exts ...string) ([]string, error) {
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
	allowed := make(map[string]bool, len(exts))
	for _, ext := range exts {
		allowed[strings.ToLower(ext)] = true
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
		if !d.IsDir() && allowed[strings.ToLower(filepath.Ext(name))] {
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
	realRoot := resolvePathWithExistingAncestor(absRoot)
	realTarget := resolvePathWithExistingAncestor(absTarget)
	realRel, err := filepath.Rel(realRoot, realTarget)
	if err != nil {
		return false
	}
	return realRel != ".." && !strings.HasPrefix(realRel, ".."+string(filepath.Separator))
}

func resolvePathWithExistingAncestor(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return resolved
	}
	cur := absPath
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return absPath
		}
		tail = append(tail, filepath.Base(cur))
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
		cur = parent
	}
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
	files, err := CollectDocFiles(cleanDir)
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

	var mdFiles, canvasFiles []string
	for _, f := range files {
		if strings.EqualFold(filepath.Ext(f), ".canvas") {
			canvasFiles = append(canvasFiles, f)
		} else {
			mdFiles = append(mdFiles, f)
		}
	}
	orderedFiles := make([]string, 0, len(files))
	orderedFiles = append(orderedFiles, mdFiles...)
	orderedFiles = append(orderedFiles, canvasFiles...)

	type staged struct {
		doc       model.Doc
		linkSlugs []string
	}
	items := make([]staged, 0, len(orderedFiles))
	stagedDocs := make([]model.Doc, 0, len(orderedFiles))
	claimedSlugs := make(map[string]bool, len(orderedFiles))
	claimedIDs := make(map[string]bool, len(orderedFiles))

	for _, fullPath := range orderedFiles {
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
		baseName := strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath))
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

		stat, statErr := os.Stat(fullPath)
		updated := generatedAt
		if statErr == nil {
			updated = stat.ModTime().UTC().Format(time.RFC3339)
		}

		isCanvas := strings.EqualFold(filepath.Ext(fullPath), ".canvas")
		var doc model.Doc
		var linkSlugs []string

		if isCanvas {
			if _, cErr := ParseCanvas(string(raw)); cErr != nil {
				return res, model.DocGraph{}, fmt.Errorf("parse canvas %s: %w", relSlash, cErr)
			}
			if claimedSlugs[slug] {
				slug += "-canvas"
			}
			if claimedIDs[id] {
				id += "-canvas"
			}
			doc = model.Doc{
				ID:             id,
				Slug:           slug,
				Title:          baseName,
				Category:       section,
				Format:         "canvas",
				Tags:           []string{},
				Published:      true,
				Body:           strings.TrimSpace(string(raw)),
				SourceFilePath: relSlash,
				ContentHash:    store.SHA256Hex(string(raw)),
				UpdatedAt:      updated,
			}
			linkSlugs = ExtractCanvasDocLinks(string(raw))
		} else {
			fm, body, fmErr := ParseFrontmatter(string(raw))
			if fmErr != nil {
				return res, model.DocGraph{}, fmErr
			}
			title := stringField(fm, "title", baseName)
			tags := stringSliceField(fm, "tags")
			published := boolField(fm, "published", true)
			if _, hasPublished := fm["published"]; !hasPublished {
				if _, hasPublish := fm["publish"]; hasPublish {
					published = boolField(fm, "publish", true)
				}
			}
			doc = model.Doc{
				ID:             id,
				Slug:           slug,
				Title:          title,
				Category:       section,
				Format:         "markdown",
				Tags:           tags,
				Published:      published,
				Body:           body,
				SourceFilePath: relSlash,
				ContentHash:    store.SHA256Hex(string(raw)),
				UpdatedAt:      updated,
			}
			linkSlugs = ExtractDocLinks(body)
		}

		claimedSlugs[slug] = true
		claimedIDs[id] = true
		stagedDocs = append(stagedDocs, doc)
		items = append(items, staged{
			doc:       doc,
			linkSlugs: linkSlugs,
		})
	}

	slugToID := buildDocLookup(stagedDocs, func(d model.Doc) string { return d.ID })

	docs := make([]model.Doc, 0, len(items))
	seenIDs := make(map[string]bool, len(items))
	for _, item := range items {
		targets := make([]string, 0, len(item.linkSlugs))
		seenTarget := make(map[string]bool)
		for _, ls := range item.linkSlugs {
			if targetID, ok := ResolveDocLookup(slugToID, ls); ok && targetID != item.doc.ID && !seenTarget[targetID] {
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
			prev.Format == item.doc.Format &&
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

// BuildDocLookup builds a two-pass doc lookup map where exact IDs and slugs take precedence over basename fallbacks.
func BuildDocLookup(docs []model.Doc) map[string]string {
	return buildDocLookup(docs, func(d model.Doc) string { return d.Slug })
}

// ResolveDocLookup resolves a raw or normalized doc key against a lookup table built by BuildDocLookup.
func ResolveDocLookup(lookup map[string]string, rawTarget string) (string, bool) {
	cleaned := strings.Trim(strings.TrimSpace(strings.ReplaceAll(rawTarget, "\\", "/")), "/")
	if cleaned == "" {
		return "", false
	}
	cleaned = stripMarkdownExt(cleaned)

	tryResolve := func(candidate string) (string, bool) {
		norm := NormalizeWikiTargetSlug(candidate)
		if norm != "" {
			if v, ok := lookup[norm]; ok {
				return v, true
			}
		}
		flat := Slugify(strings.ReplaceAll(candidate, "/", "-"))
		if flat != "" {
			if v, ok := lookup[flat]; ok {
				return v, true
			}
		}
		if strings.Contains(norm, "/") {
			parts := strings.Split(norm, "/")
			for i := 1; i < len(parts); i++ {
				suffix := strings.Join(parts[i:], "/")
				if suffix != "" {
					if v, ok := lookup[suffix]; ok {
						return v, true
					}
				}
				flatSuffix := Slugify(strings.Join(parts[i:], "-"))
				if flatSuffix != "" {
					if v, ok := lookup[flatSuffix]; ok {
						return v, true
					}
				}
			}
		}
		base := Slugify(filepath.Base(candidate))
		if base != "" {
			if v, ok := lookup[base]; ok {
				return v, true
			}
		}
		return "", false
	}

	if v, ok := tryResolve(cleaned); ok {
		return v, true
	}
	if strings.HasSuffix(strings.ToLower(cleaned), ".canvas") {
		withoutExt := cleaned[:len(cleaned)-len(".canvas")]
		if v, ok := tryResolve(withoutExt); ok {
			return v, true
		}
	}
	return "", false
}

func buildDocLookup(docs []model.Doc, valFn func(model.Doc) string) map[string]string {
	lookup := make(map[string]string, len(docs)*4)
	// Pass 1: exact ID and exact path slug win unconditionally.
	for _, d := range docs {
		val := valFn(d)
		if d.ID != "" {
			lookup[d.ID] = val
		}
		if d.Slug != "" {
			lookup[d.Slug] = val
			if IsCanvasDoc(d) && !strings.HasSuffix(d.Slug, "-canvas") {
				lookup[d.Slug+"-canvas"] = val
			}
		}
		if IsCanvasDoc(d) && d.SourceFilePath != "" {
			srcSlash := filepath.ToSlash(d.SourceFilePath)
			srcNoExt := strings.TrimSuffix(srcSlash, filepath.Ext(srcSlash))
			if norm := NormalizeWikiTargetSlug(srcSlash); norm != "" {
				lookup[norm] = val
			}
			if normNoExt := NormalizeWikiTargetSlug(srcNoExt); normNoExt != "" {
				if _, exists := lookup[normNoExt]; !exists {
					lookup[normNoExt] = val
				}
			}
		}
	}
	// Pass 2: basename fallback (prefer root-level docs if duplicate basenames exist).
	registerBasename := func(d model.Doc) {
		val := valFn(d)
		baseKey := Slugify(filepath.Base(d.Slug))
		if baseKey != "" {
			if _, exists := lookup[baseKey]; !exists {
				lookup[baseKey] = val
			}
			if IsCanvasDoc(d) && !strings.HasSuffix(baseKey, "-canvas") {
				canvasKey := baseKey + "-canvas"
				if _, exists := lookup[canvasKey]; !exists {
					lookup[canvasKey] = val
				}
			}
		}
		if IsCanvasDoc(d) && d.SourceFilePath != "" {
			baseSrc := NormalizeWikiTargetSlug(filepath.Base(filepath.ToSlash(d.SourceFilePath)))
			if baseSrc != "" {
				if _, exists := lookup[baseSrc]; !exists {
					lookup[baseSrc] = val
				}
			}
		}
	}
	for _, d := range docs {
		if strings.TrimSpace(d.Category) == "root" || !strings.Contains(d.Slug, "/") {
			registerBasename(d)
		}
	}
	for _, d := range docs {
		registerBasename(d)
	}
	return lookup
}

// BuildDocGraph builds nodes and edges from a slice of Docs.
func BuildDocGraph(docs []model.Doc, generatedAt string) model.DocGraph {
	if generatedAt == "" {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	slugToID := buildDocLookup(docs, func(d model.Doc) string { return d.ID })
	nodes := make([]model.DocNode, 0, len(docs))
	for _, d := range docs {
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
			targetID, ok := ResolveDocLookup(slugToID, target)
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

// AttachmentSyncOptions configures Obsidian attachment resolution roots.
type AttachmentSyncOptions struct {
	VaultRoot     string
	PostsDir      string
	DocsDir       string
	HEICConverter media.HEICConverter
}

// AttachmentSyncResult summarizes one Obsidian attachment upload, promotion, and rewrite pass.
type AttachmentSyncResult struct {
	Uploaded       int  `json:"uploaded"`
	Promoted       int  `json:"promoted"`
	RewrittenPosts int  `json:"rewrittenPosts"`
	RewrittenDocs  int  `json:"rewrittenDocs"`
	PublicChanged  bool `json:"publicChanged"`
}

// ResolveObsidianAttachmentDirs inspects <vaultRoot>/.obsidian/app.json and returns either a
// recursive attachments directory or a top-level vault directory to watch non-recursively.
func ResolveObsidianAttachmentDirs(vaultRoot string) (recursiveDir, topLevelDir string) {
	trimmed := strings.TrimSpace(vaultRoot)
	if trimmed == "" {
		return "", ""
	}
	cleanVault := filepath.Clean(trimmed)

	if folder, hasKey := readObsidianAttachmentFolder(cleanVault); hasKey {
		switch {
		case folder == "" || folder == "/":
			return "", cleanVault
		case folder == "." || strings.HasPrefix(folder, "./"):
			return "", ""
		default:
			rel := strings.TrimPrefix(filepath.FromSlash(folder), string(filepath.Separator))
			cand := filepath.Clean(filepath.Join(cleanVault, rel))
			if cand == cleanVault {
				return "", cleanVault
			}
			if IsPathWithin(cand, cleanVault) {
				return cand, ""
			}
			return "", cleanVault
		}
	}

	for _, name := range []string{"Attachments", "attachments"} {
		cand := filepath.Join(cleanVault, name)
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			return cand, ""
		}
	}
	return "", cleanVault
}

// ExtractAssetKeys returns sorted unique asset://... keys referenced across texts.
func ExtractAssetKeys(texts ...string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, text := range texts {
		for _, match := range assetKeyURLRe.FindAllString(text, -1) {
			if !seen[match] {
				seen[match] = true
				out = append(out, match)
			}
		}
	}
	sort.Strings(out)
	return out
}

// PromoteReferencedArtifacts moves referenced private artifacts to public visibility.
func PromoteReferencedArtifacts(
	ctx context.Context,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	assetKeys []string,
) (int, error) {
	if repo == nil || mediaStore == nil || len(assetKeys) == 0 {
		return 0, nil
	}
	seen := make(map[string]bool, len(assetKeys))
	promoted := 0
	for _, rawKey := range assetKeys {
		key := strings.TrimSpace(rawKey)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true

		art, err := repo.GetArtifactByKey(ctx, key)
		if err != nil {
			return promoted, err
		}
		if art == nil || art.Visibility == "public" || art.StorageKey == "" {
			continue
		}
		if strings.HasPrefix(art.StorageKey, "private/resumes/") {
			continue
		}

		cat := media.CategoryForKey(art.StorageKey, art.Gallery)
		ext := strings.ToLower(filepath.Ext(art.StorageKey))
		if ext == "" {
			ext = strings.ToLower(filepath.Ext(art.Title))
		}
		if ext == "" {
			ext = extForMIME(art.MimeType)
		}
		sha := strings.TrimPrefix(strings.TrimSpace(art.SHA256), "sha256:")
		if sha == "" {
			base := filepath.Base(art.StorageKey)
			sha = strings.TrimSuffix(base, filepath.Ext(base))
		}
		newKey := media.BuildKey(cat, "public", sha, ext, "")
		moved, mErr := mediaStore.Move(ctx, art.StorageKey, newKey, nonEmpty(art.MimeType, "application/octet-stream"))
		if mErr != nil {
			return promoted, mErr
		}
		art.Visibility = "public"
		art.StorageKey = moved.StorageKey
		art.URL = moved.PublicURL
		art.FilePath = moved.LocalPath
		if _, sErr := repo.SaveArtifact(ctx, *art); sErr != nil {
			return promoted, sErr
		}
		promoted++
	}
	return promoted, nil
}

// PromotePublishedContentArtifacts promotes any private artifacts referenced by published posts or docs.
func PromotePublishedContentArtifacts(
	ctx context.Context,
	repo *store.Repository,
	mediaStore media.ObjectStore,
) (int, error) {
	if repo == nil || mediaStore == nil {
		return 0, nil
	}
	posts, err := repo.ListPosts(ctx, true)
	if err != nil {
		return 0, err
	}
	docs, err := repo.ListDocs(ctx)
	if err != nil {
		return 0, err
	}

	var texts []string
	for _, p := range posts {
		texts = append(texts, p.Body, p.CoverAssetKey)
		texts = append(texts, p.MediaAssetKeys...)
	}
	for _, d := range docs {
		if d.Published {
			texts = append(texts, d.Body)
		}
	}
	return PromoteReferencedArtifacts(ctx, repo, mediaStore, ExtractAssetKeys(texts...))
}

// SyncObsidianAttachments scans Obsidian posts/docs for local attachment embeds and uploads them to mediaStore.
func SyncObsidianAttachments(
	ctx context.Context,
	postsDir, docsDir string,
	repo *store.Repository,
	mediaStore media.ObjectStore,
) (int, error) {
	res, err := SyncObsidianAttachmentsWithOptions(ctx, AttachmentSyncOptions{
		PostsDir: postsDir,
		DocsDir:  docsDir,
	}, repo, mediaStore)
	return res.Uploaded + res.Promoted, err
}

// SyncObsidianAttachmentsWithOptions scans Obsidian posts/docs, uploads/promotes referenced attachments,
// and rewrites DB post/doc bodies to asset://obs-<sha12> without altering disk files or ContentHash.
func SyncObsidianAttachmentsWithOptions(
	ctx context.Context,
	opts AttachmentSyncOptions,
	repo *store.Repository,
	mediaStore media.ObjectStore,
) (AttachmentSyncResult, error) {
	var res AttachmentSyncResult
	if mediaStore == nil || repo == nil {
		return res, nil
	}

	posts, err := repo.ListPosts(ctx, false)
	if err != nil {
		return res, err
	}
	docs, err := repo.ListDocs(ctx)
	if err != nil {
		return res, err
	}

	var pubTexts []string
	for _, p := range posts {
		if p.Published {
			pubTexts = append(pubTexts, p.Body, p.CoverAssetKey)
			pubTexts = append(pubTexts, p.MediaAssetKeys...)
		}
	}
	for _, d := range docs {
		if d.Published {
			pubTexts = append(pubTexts, d.Body)
		}
	}
	publicAssetKeys := make(map[string]bool)
	for _, key := range ExtractAssetKeys(pubTexts...) {
		publicAssetKeys[key] = true
	}

	resolver := newAttachmentResolver(opts)
	stagedByPath := make(map[string]*stagedAttachment)

	for i := range posts {
		p := posts[i]
		sourceBody := p.Body
		sourceCover := p.CoverAssetKey
		if !p.Published && p.SourceFilePath != "" {
			if rawDisk, rErr := os.ReadFile(p.SourceFilePath); rErr == nil {
				if diskPost, _, pErr := ParsePostMarkdown(string(rawDisk), p.SourceFilePath, p.UpdatedAt); pErr == nil &&
					diskPost.ContentHash == p.ContentHash {
					sourceBody = diskPost.Body
					sourceCover = diskPost.CoverAssetKey
				}
			}
		}

		rewrittenBody := rewriteBodyWithResolver(sourceBody, p.SourceFilePath, p.Published, resolver, stagedByPath, publicAssetKeys)
		rewrittenCover := rewriteCoverKeyWithResolver(sourceCover, p.SourceFilePath, p.Published, resolver, stagedByPath, publicAssetKeys)

		if rewrittenBody != p.Body || rewrittenCover != p.CoverAssetKey {
			p.Body = rewrittenBody
			p.CoverAssetKey = rewrittenCover
			if _, uErr := repo.UpsertPost(ctx, p); uErr != nil {
				return res, uErr
			}
			res.RewrittenPosts++
			if p.Published {
				res.PublicChanged = true
			}
		}
	}

	for i := range docs {
		d := docs[i]
		docSourcePath := resolveDocFullPath(opts.DocsDir, d.SourceFilePath)
		if IsCanvasDoc(d) {
			sourceBody := d.Body
			if docSourcePath != "" {
				if rawDisk, rErr := os.ReadFile(docSourcePath); rErr == nil && store.SHA256Hex(string(rawDisk)) == d.ContentHash {
					sourceBody = strings.TrimSpace(string(rawDisk))
				}
			}
			rewrittenBody := RewriteCanvasAttachments(sourceBody, docSourcePath, d.Published, resolver, stagedByPath, publicAssetKeys)
			if rewrittenBody != d.Body {
				d.Body = rewrittenBody
				if _, uErr := repo.UpsertDoc(ctx, d); uErr != nil {
					return res, uErr
				}
				res.RewrittenDocs++
				if d.Published {
					res.PublicChanged = true
				}
			}
			continue
		}

		sourceBody := d.Body
		if docSourcePath != "" {
			if rawDisk, rErr := os.ReadFile(docSourcePath); rErr == nil && store.SHA256Hex(string(rawDisk)) == d.ContentHash {
				if _, diskBody, fErr := ParseFrontmatter(string(rawDisk)); fErr == nil {
					sourceBody = diskBody
				}
			}
		}

		rewrittenBody := rewriteBodyWithResolver(sourceBody, docSourcePath, d.Published, resolver, stagedByPath, publicAssetKeys)
		if rewrittenBody != d.Body {
			d.Body = rewrittenBody
			if _, uErr := repo.UpsertDoc(ctx, d); uErr != nil {
				return res, uErr
			}
			res.RewrittenDocs++
			if d.Published {
				res.PublicChanged = true
			}
		}
	}

	if err := persistStagedAttachments(ctx, stagedByPath, publicAssetKeys, repo, mediaStore, opts.HEICConverter, &res); err != nil {
		return res, err
	}

	promoted, err := PromotePublishedContentArtifacts(ctx, repo, mediaStore)
	if err != nil {
		return res, err
	}
	if promoted > 0 {
		res.Promoted += promoted
		res.PublicChanged = true
	}

	return res, nil
}

// SyncPostAttachments resolves local embeds on a single post, uploads/promotes referenced artifacts,
// and rewrites post.Body / post.CoverAssetKey to asset://obs-<sha12>.
func SyncPostAttachments(
	ctx context.Context,
	post *model.Post,
	sourceFilePath string,
	opts AttachmentSyncOptions,
	repo *store.Repository,
	mediaStore media.ObjectStore,
) (AttachmentSyncResult, error) {
	var res AttachmentSyncResult
	if post == nil || repo == nil || mediaStore == nil {
		return res, nil
	}

	srcPath := strings.TrimSpace(sourceFilePath)
	if srcPath == "" {
		srcPath = strings.TrimSpace(post.SourceFilePath)
	}

	resolver := newAttachmentResolver(opts)
	stagedByPath := make(map[string]*stagedAttachment)
	publicAssetKeys := make(map[string]bool)

	rewrittenBody := rewriteBodyWithResolver(post.Body, srcPath, post.Published, resolver, stagedByPath, publicAssetKeys)
	rewrittenCover := rewriteCoverKeyWithResolver(post.CoverAssetKey, srcPath, post.Published, resolver, stagedByPath, publicAssetKeys)
	if rewrittenBody != post.Body {
		post.Body = rewrittenBody
		res.RewrittenPosts = 1
	}
	if rewrittenCover != post.CoverAssetKey {
		post.CoverAssetKey = rewrittenCover
		res.RewrittenPosts = 1
	}

	if err := persistStagedAttachments(ctx, stagedByPath, publicAssetKeys, repo, mediaStore, opts.HEICConverter, &res); err != nil {
		return res, err
	}

	if post.Published {
		keys := ExtractAssetKeys(append([]string{post.Body, post.CoverAssetKey}, post.MediaAssetKeys...)...)
		promoted, err := PromoteReferencedArtifacts(ctx, repo, mediaStore, keys)
		if err != nil {
			return res, err
		}
		if promoted > 0 {
			res.Promoted += promoted
			res.PublicChanged = true
		}
	}

	return res, nil
}

// RestoreObsidianEmbedsForDisk restores asset://obs-<sha12> links back to Obsidian embeds from prevDiskBody
// so draft markdown files remain previewable inside Obsidian.
func RestoreObsidianEmbedsForDisk(body, prevDiskBody, sourceFilePath string, opts AttachmentSyncOptions) string {
	if strings.TrimSpace(prevDiskBody) == "" || strings.TrimSpace(body) == "" {
		return body
	}
	resolver := newAttachmentResolver(opts)
	embedsByKey := make(map[string]string)

	scanMarkdownOutsideFences(prevDiskBody, func(seg string) {
		for _, match := range findLocalEmbedsInSegment(seg) {
			resolved := resolver.resolve(match.target, sourceFilePath)
			if resolved == "" {
				continue
			}
			data, err := os.ReadFile(resolved)
			if err != nil || len(data) == 0 {
				continue
			}
			sha := store.SHA256Hex(string(data))
			assetKey := "asset://obs-" + sha[:12]
			if _, exists := embedsByKey[assetKey]; !exists {
				embedsByKey[assetKey] = match.raw
			}
		}
	})
	if len(embedsByKey) == 0 {
		return body
	}

	return transformMarkdownOutsideFences(body, func(seg string) string {
		return mdAssetRefRe.ReplaceAllStringFunc(seg, func(full string) string {
			sub := mdAssetRefRe.FindStringSubmatch(full)
			if len(sub) < 2 {
				return full
			}
			if orig, ok := embedsByKey[sub[1]]; ok {
				return orig
			}
			return full
		})
	})
}

type stagedAttachment struct {
	filePath string
	data     []byte
	sha      string
	id       string
	assetKey string
	kind     string
	ext      string
	mimeType string
	width    int
	height   int
	isPublic bool
}

type localEmbedMatch struct {
	start  int
	end    int
	raw    string
	target string
	alt    string
	kind   string
}

func rewriteBodyWithResolver(
	body, sourceFilePath string,
	isPublic bool,
	resolver *attachmentResolver,
	stagedByPath map[string]*stagedAttachment,
	publicAssetKeys map[string]bool,
) string {
	return transformMarkdownOutsideFences(body, func(seg string) string {
		matches := findLocalEmbedsInSegment(seg)
		if len(matches) == 0 {
			return seg
		}
		var b strings.Builder
		cursor := 0
		for _, m := range matches {
			b.WriteString(seg[cursor:m.start])
			att := stageAttachmentFile(m.target, sourceFilePath, isPublic, resolver, stagedByPath, publicAssetKeys)
			if att == nil {
				b.WriteString(m.raw)
			} else if att.kind == "image" {
				b.WriteString("![" + m.alt + "](" + att.assetKey + ")")
			} else {
				b.WriteString("[" + m.alt + "](" + att.assetKey + ")")
			}
			cursor = m.end
		}
		b.WriteString(seg[cursor:])
		return b.String()
	})
}

func rewriteCoverKeyWithResolver(
	coverKey, sourceFilePath string,
	isPublic bool,
	resolver *attachmentResolver,
	stagedByPath map[string]*stagedAttachment,
	publicAssetKeys map[string]bool,
) string {
	target, ok := normalizeCoverTarget(coverKey)
	if !ok {
		return coverKey
	}
	att := stageAttachmentFile(target, sourceFilePath, isPublic, resolver, stagedByPath, publicAssetKeys)
	if att == nil || att.kind != "image" {
		return coverKey
	}
	return att.assetKey
}

func normalizeCoverTarget(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "asset://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	trimmed = strings.TrimPrefix(trimmed, "!")
	if strings.HasPrefix(trimmed, "[[") && strings.HasSuffix(trimmed, "]]") {
		trimmed = strings.TrimSuffix(strings.TrimPrefix(trimmed, "[["), "]]")
		if idx := strings.IndexByte(trimmed, '|'); idx >= 0 {
			trimmed = trimmed[:idx]
		}
		if idx := strings.IndexByte(trimmed, '#'); idx >= 0 {
			trimmed = trimmed[:idx]
		}
	}
	target := cleanLocalTarget(trimmed)
	if target == "" {
		return "", false
	}
	kind, ok := attachmentKindForExt(filepath.Ext(target))
	if !ok || kind != "image" {
		return "", false
	}
	return target, true
}

func stageAttachmentFile(
	target, sourceFilePath string,
	isPublic bool,
	resolver *attachmentResolver,
	stagedByPath map[string]*stagedAttachment,
	publicAssetKeys map[string]bool,
) *stagedAttachment {
	resolved := resolver.resolve(target, sourceFilePath)
	if resolved == "" {
		return nil
	}
	if prev, ok := stagedByPath[resolved]; ok {
		if isPublic {
			prev.isPublic = true
			publicAssetKeys[prev.assetKey] = true
		}
		return prev
	}
	data, err := os.ReadFile(resolved)
	if err != nil || len(data) == 0 {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(resolved))
	kind, ok := attachmentKindForExt(ext)
	if !ok {
		return nil
	}
	sha := store.SHA256Hex(string(data))
	id := "obs-" + sha[:12]
	assetKey := "asset://" + id
	var width, height int
	if kind == "image" {
		width, height = readImageDimensions(data)
	}
	if isPublic {
		publicAssetKeys[assetKey] = true
	}
	att := &stagedAttachment{
		filePath: resolved,
		data:     data,
		sha:      sha,
		id:       id,
		assetKey: assetKey,
		kind:     kind,
		ext:      ext,
		mimeType: detectAttachmentMIME(ext, data),
		width:    width,
		height:   height,
		isPublic: isPublic,
	}
	stagedByPath[resolved] = att
	return att
}

func persistStagedAttachments(
	ctx context.Context,
	stagedByPath map[string]*stagedAttachment,
	publicAssetKeys map[string]bool,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	heicConv media.HEICConverter,
	res *AttachmentSyncResult,
) error {
	if len(stagedByPath) == 0 {
		return nil
	}
	paths := make([]string, 0, len(stagedByPath))
	for p := range stagedByPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	nowISO := time.Now().UTC().Format(time.RFC3339)
	for _, fp := range paths {
		att := stagedByPath[fp]
		wantPublic := att.isPublic || publicAssetKeys[att.assetKey]

		existing, err := repo.GetArtifactByKey(ctx, att.assetKey)
		if err != nil {
			return err
		}
		if existing != nil && existing.StorageKey != "" {
			if existing.Visibility == "public" || !wantPublic {
				continue
			}
			promoteExt := filepath.Ext(existing.StorageKey)
			if promoteExt == "" {
				promoteExt = att.ext
			}
			promoteSHA := strings.TrimPrefix(existing.SHA256, "sha256:")
			if promoteSHA == "" {
				promoteSHA = att.sha
			}
			newKey := media.BuildKey(media.CategoryUploads, "public", promoteSHA, promoteExt, "")
			moved, mErr := mediaStore.Move(ctx, existing.StorageKey, newKey, nonEmpty(existing.MimeType, att.mimeType))
			if mErr != nil {
				return mErr
			}
			existing.Visibility = "public"
			existing.StorageKey = moved.StorageKey
			existing.URL = moved.PublicURL
			existing.FilePath = moved.LocalPath
			if _, sErr := repo.SaveArtifact(ctx, *existing); sErr != nil {
				return sErr
			}
			res.Promoted++
			res.PublicChanged = true
			continue
		}

		data := att.data
		sha := att.sha
		ext := att.ext
		mimeType := att.mimeType
		width := att.width
		height := att.height
		if att.kind == "image" && media.IsHEIC(data, att.filePath, mimeType) {
			norm, convErr := media.NormalizeImageForWeb(ctx, heicConv, data, att.filePath, mimeType)
			if convErr != nil {
				return fmt.Errorf("convert obsidian HEIC attachment %s: %w", filepath.Base(att.filePath), convErr)
			}
			data = norm.Data
			ext = norm.Ext
			mimeType = norm.MimeType
			sha = store.SHA256Hex(string(data))
			width, height = readImageDimensions(data)
		}

		vis := "private"
		if wantPublic {
			vis = "public"
		}
		stored, pErr := mediaStore.Put(ctx, media.PutInput{
			Category:    media.CategoryUploads,
			Visibility:  vis,
			SHA256:      sha,
			Ext:         ext,
			ContentType: mimeType,
			Data:        data,
		})
		if pErr != nil {
			return pErr
		}
		createdAt := nowISO
		if existing != nil && existing.CreatedAt != "" {
			createdAt = existing.CreatedAt
		}
		art := model.Artifact{
			ID:         att.id,
			AssetKey:   att.assetKey,
			Kind:       att.kind,
			Title:      filepath.Base(att.filePath),
			URL:        stored.PublicURL,
			MimeType:   mimeType,
			FilePath:   stored.LocalPath,
			StorageKey: stored.StorageKey,
			SHA256:     "sha256:" + sha,
			Width:      width,
			Height:     height,
			Visibility: vis,
			CreatedAt:  createdAt,
		}
		if _, sErr := repo.SaveArtifact(ctx, art); sErr != nil {
			return sErr
		}
		res.Uploaded++
		if vis == "public" {
			res.PublicChanged = true
		}
	}
	return nil
}

func findLocalEmbedsInSegment(seg string) []localEmbedMatch {
	var matches []localEmbedMatch

	for _, loc := range imgEmbedTargetRe.FindAllStringSubmatchIndex(seg, -1) {
		if len(loc) < 4 {
			continue
		}
		raw := seg[loc[0]:loc[1]]
		target := cleanLocalTarget(seg[loc[2]:loc[3]])
		if target == "" {
			continue
		}
		kind, ok := attachmentKindForExt(filepath.Ext(target))
		if !ok {
			continue
		}
		pipeText := ""
		if len(loc) >= 6 && loc[4] >= 0 && loc[5] >= 0 {
			pipeText = seg[loc[4]:loc[5]]
		}
		matches = append(matches, localEmbedMatch{
			start:  loc[0],
			end:    loc[1],
			raw:    raw,
			target: target,
			alt:    parseObsidianEmbedAlt(target, pipeText),
			kind:   kind,
		})
	}

	for _, loc := range mdImgEmbedRe.FindAllStringSubmatchIndex(seg, -1) {
		if len(loc) < 6 {
			continue
		}
		raw := seg[loc[0]:loc[1]]
		rawAlt := strings.TrimSpace(seg[loc[2]:loc[3]])
		rawDest := seg[loc[4]:loc[5]]
		target := parseMarkdownEmbedTarget(rawDest)
		if target == "" {
			continue
		}
		kind, ok := attachmentKindForExt(filepath.Ext(target))
		if !ok {
			continue
		}
		alt := rawAlt
		if alt == "" {
			alt = filepath.Base(target)
		}
		matches = append(matches, localEmbedMatch{
			start:  loc[0],
			end:    loc[1],
			raw:    raw,
			target: target,
			alt:    alt,
			kind:   kind,
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].start != matches[j].start {
			return matches[i].start < matches[j].start
		}
		return matches[i].end < matches[j].end
	})

	// Drop overlapping matches (if any) keeping earliest.
	filtered := matches[:0]
	lastEnd := -1
	for _, m := range matches {
		if m.start < lastEnd {
			continue
		}
		filtered = append(filtered, m)
		lastEnd = m.end
	}
	return filtered
}

func parseObsidianEmbedAlt(target, pipeText string) string {
	if strings.TrimSpace(pipeText) != "" {
		parts := strings.Split(pipeText, "|")
		var kept []string
		for _, part := range parts {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				kept = append(kept, trimmed)
			}
		}
		if len(kept) > 0 && obsidianDimRe.MatchString(kept[len(kept)-1]) {
			kept = kept[:len(kept)-1]
		}
		if len(kept) > 0 {
			return strings.Join(kept, "|")
		}
	}
	return filepath.Base(target)
}

func parseMarkdownEmbedTarget(rawDest string) string {
	dest := strings.TrimSpace(rawDest)
	if dest == "" {
		return ""
	}
	if strings.HasPrefix(dest, "<") {
		if end := strings.IndexByte(dest, '>'); end > 1 {
			dest = dest[1:end]
		}
	} else {
		for _, quote := range []string{` "`, ` '`} {
			if idx := strings.Index(dest, quote); idx > 0 {
				dest = strings.TrimSpace(dest[:idx])
				break
			}
		}
	}
	lower := strings.ToLower(dest)
	if dest == "" ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "asset://") ||
		strings.HasPrefix(lower, "/media/") ||
		strings.HasPrefix(lower, "/assets/") ||
		strings.HasPrefix(lower, "#") {
		return ""
	}
	if unescaped, err := url.PathUnescape(dest); err == nil {
		dest = unescaped
	}
	if idx := strings.IndexByte(dest, '#'); idx >= 0 {
		dest = dest[:idx]
	}
	return cleanLocalTarget(dest)
}

func cleanLocalTarget(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if unescaped, err := url.PathUnescape(trimmed); err == nil {
		trimmed = unescaped
	}
	return strings.TrimSpace(trimmed)
}

func scanMarkdownOutsideFences(body string, fn func(segment string)) {
	_ = transformMarkdownOutsideFences(body, func(seg string) string {
		fn(seg)
		return seg
	})
}

func transformMarkdownOutsideFences(body string, fn func(segment string) string) string {
	if body == "" {
		return ""
	}
	lines := strings.SplitAfter(body, "\n")
	var (
		out       strings.Builder
		plain     strings.Builder
		inFence   bool
		fenceChar byte
		fenceLen  int
	)
	flushPlain := func() {
		if plain.Len() == 0 {
			return
		}
		out.WriteString(fn(plain.String()))
		plain.Reset()
	}

	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		trimmedNoNL := strings.TrimRight(trimmed, "\r\n")
		if !inFence {
			if fc, fl, ok := parseFenceOpen(trimmedNoNL); ok {
				flushPlain()
				inFence = true
				fenceChar = fc
				fenceLen = fl
				out.WriteString(line)
				continue
			}
			plain.WriteString(line)
			continue
		}

		out.WriteString(line)
		if isFenceClose(trimmedNoNL, fenceChar, fenceLen) {
			inFence = false
			fenceChar = 0
			fenceLen = 0
		}
	}
	flushPlain()
	return out.String()
}

func parseFenceOpen(trimmedLine string) (byte, int, bool) {
	if len(trimmedLine) < 3 {
		return 0, 0, false
	}
	ch := trimmedLine[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	count := 0
	for count < len(trimmedLine) && trimmedLine[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.IndexByte(trimmedLine[count:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, count, true
}

func isFenceClose(trimmedLine string, fenceChar byte, minLen int) bool {
	if len(trimmedLine) < minLen {
		return false
	}
	count := 0
	for count < len(trimmedLine) && trimmedLine[count] == fenceChar {
		count++
	}
	if count < minLen {
		return false
	}
	return strings.TrimSpace(trimmedLine[count:]) == ""
}

func attachmentKindForExt(ext string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg", ".heic", ".heif":
		return "image", true
	case ".mp4", ".webm", ".mov":
		return "video", true
	case ".pdf":
		return "pdf", true
	default:
		return "", false
	}
}

func detectAttachmentMIME(ext string, data []byte) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".svg":
		return "image/svg+xml"
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".pdf":
		return "application/pdf"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	default:
		return http.DetectContentType(data)
	}
}

func extForMIME(mimeType string) string {
	base := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch base {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "image/heic", "image/heic-sequence":
		return ".heic"
	case "image/heif", "image/heif-sequence":
		return ".heif"
	case "application/pdf":
		return ".pdf"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	default:
		return ".bin"
	}
}

func readImageDimensions(data []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func readObsidianAttachmentFolder(vaultRoot string) (string, bool) {
	if strings.TrimSpace(vaultRoot) == "" {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(vaultRoot, ".obsidian", "app.json"))
	if err != nil {
		return "", false
	}
	var cfg struct {
		AttachmentFolderPath *string `json:"attachmentFolderPath"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.AttachmentFolderPath == nil {
		return "", false
	}
	return strings.TrimSpace(*cfg.AttachmentFolderPath), true
}

func findAttachmentFile(target, sourceFilePath, postsDir, docsDir string) string {
	return newAttachmentResolver(AttachmentSyncOptions{
		PostsDir: postsDir,
		DocsDir:  docsDir,
	}).resolve(target, sourceFilePath)
}

func resolveDocFullPath(docsDir, sourceFilePath string) string {
	cleanSource := strings.TrimSpace(sourceFilePath)
	if cleanSource == "" {
		return ""
	}
	if filepath.IsAbs(cleanSource) {
		return filepath.Clean(cleanSource)
	}
	if strings.TrimSpace(docsDir) != "" {
		return filepath.Join(docsDir, filepath.FromSlash(cleanSource))
	}
	return filepath.Clean(cleanSource)
}

type attachmentResolver struct {
	vaultRoot           string
	postsDir            string
	docsDir             string
	appAttachmentFolder string
	allowedRoots        []string
	walked              bool
	byRel               map[string]string
	byBase              map[string]string
}

func newAttachmentResolver(opts AttachmentSyncOptions) *attachmentResolver {
	vaultRoot := cleanOptionalDir(opts.VaultRoot)
	postsDir := cleanOptionalDir(opts.PostsDir)
	docsDir := cleanOptionalDir(opts.DocsDir)

	var allowed []string
	for _, r := range []string{vaultRoot, postsDir, docsDir} {
		if r != "" {
			allowed = append(allowed, r)
		}
	}
	appFolder, _ := readObsidianAttachmentFolder(vaultRoot)
	return &attachmentResolver{
		vaultRoot:           vaultRoot,
		postsDir:            postsDir,
		docsDir:             docsDir,
		appAttachmentFolder: appFolder,
		allowedRoots:        allowed,
	}
}

func (r *attachmentResolver) isAllowedFile(cand string) bool {
	absCand, err := filepath.Abs(cand)
	if err != nil {
		return false
	}
	realCand, err := filepath.EvalSymlinks(absCand)
	if err != nil {
		return false
	}
	info, err := os.Stat(realCand)
	if err != nil || info.IsDir() {
		return false
	}
	if len(r.allowedRoots) == 0 {
		return false
	}
	for _, root := range r.allowedRoots {
		if IsPathWithin(realCand, root) {
			return true
		}
	}
	return false
}

func (r *attachmentResolver) resolve(target, sourceFilePath string) string {
	cleanSlash := strings.TrimSpace(filepath.ToSlash(strings.TrimSpace(target)))
	if cleanSlash == "" || filepath.IsAbs(target) || strings.HasPrefix(cleanSlash, "/") {
		return ""
	}
	cleanTarget := filepath.FromSlash(cleanSlash)
	baseTarget := filepath.Base(cleanTarget)

	var roots []string
	if sourceFilePath != "" {
		srcDir := filepath.Dir(sourceFilePath)
		if !filepath.IsAbs(srcDir) && r.docsDir != "" {
			srcDir = filepath.Join(r.docsDir, srcDir)
		}
		// Direct note-relative check supports ../Attachments/file.png safely via isAllowedFile.
		if direct := filepath.Clean(filepath.Join(srcDir, cleanTarget)); r.isAllowedFile(direct) {
			return direct
		}
		roots = append(roots, srcDir, filepath.Join(srcDir, "attachments"), filepath.Join(srcDir, "Attachments"))
		if strings.HasPrefix(r.appAttachmentFolder, "./") {
			relApp := strings.TrimSpace(strings.TrimPrefix(r.appAttachmentFolder, "./"))
			if relApp != "" {
				roots = append(roots, filepath.Join(srcDir, filepath.FromSlash(relApp)))
			}
		}
	}

	if r.vaultRoot != "" && r.appAttachmentFolder != "" && !strings.HasPrefix(r.appAttachmentFolder, "./") && r.appAttachmentFolder != "/" {
		relApp := strings.TrimPrefix(filepath.FromSlash(r.appAttachmentFolder), string(filepath.Separator))
		if relApp != "" {
			roots = append(roots, filepath.Join(r.vaultRoot, relApp))
		}
	}

	for _, d := range []string{r.postsDir, r.docsDir} {
		if d != "" {
			roots = append(roots, d, filepath.Join(d, "attachments"), filepath.Join(d, "Attachments"))
		}
	}

	if r.vaultRoot != "" {
		roots = append(roots,
			r.vaultRoot,
			filepath.Join(r.vaultRoot, "attachments"),
			filepath.Join(r.vaultRoot, "Attachments"),
			filepath.Join(r.vaultRoot, "assets"),
			filepath.Join(r.vaultRoot, "Assets"),
		)
	}

	for _, root := range roots {
		cand := filepath.Clean(filepath.Join(root, cleanTarget))
		if r.isAllowedFile(cand) {
			return cand
		}
	}

	if r.vaultRoot != "" {
		r.ensureVaultIndex()
		relKey := strings.ToLower(strings.TrimPrefix(filepath.ToSlash(filepath.Clean(cleanTarget)), "./"))
		if found, ok := r.byRel[relKey]; ok && r.isAllowedFile(found) {
			return found
		}
	}

	if baseTarget != "" && baseTarget != "." && baseTarget != cleanTarget {
		for _, root := range roots {
			cand := filepath.Clean(filepath.Join(root, baseTarget))
			if r.isAllowedFile(cand) {
				return cand
			}
		}
	}

	if r.vaultRoot != "" {
		r.ensureVaultIndex()
		baseKey := strings.ToLower(baseTarget)
		if found, ok := r.byBase[baseKey]; ok && r.isAllowedFile(found) {
			return found
		}
	}
	return ""
}

func (r *attachmentResolver) ensureVaultIndex() {
	if r.walked {
		return
	}
	r.walked = true
	r.byRel = make(map[string]string)
	r.byBase = make(map[string]string)
	if r.vaultRoot == "" {
		return
	}
	_ = filepath.WalkDir(r.vaultRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if path != r.vaultRoot && isHiddenDotName(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if _, ok := attachmentKindForExt(filepath.Ext(name)); !ok {
			return nil
		}
		rel, err := filepath.Rel(r.vaultRoot, path)
		if err != nil {
			return nil
		}
		relKey := strings.ToLower(filepath.ToSlash(rel))
		if _, exists := r.byRel[relKey]; !exists {
			r.byRel[relKey] = path
		}
		baseKey := strings.ToLower(name)
		if _, exists := r.byBase[baseKey]; !exists {
			r.byBase[baseKey] = path
		}
		return nil
	})
}
