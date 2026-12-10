// Package migrate imports records from legacy v2 TypeScript bigboi.db into Fleet Plugin Store.
package migrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
	_ "modernc.org/sqlite" // Register sqlite driver for reading legacy bigboi.db.
)

// Summary reports counts of migrated records per collection.
type Summary struct {
	Portfolio      bool `json:"portfolio"`
	Artifacts      int  `json:"artifacts"`
	ResumeVariants int  `json:"resume_variants"`
	Posts          int  `json:"posts"`
	Docs           int  `json:"docs"`
	References     int  `json:"references"`
	Events         int  `json:"events"`
}

// MigrateLegacySQLite reads records from a legacy bigboi.db and upserts them idempotently into target.
func MigrateLegacySQLite(ctx context.Context, legacyDBPath string, target *store.Repository) (Summary, error) {
	if _, err := os.Stat(legacyDBPath); err != nil {
		return Summary{}, fmt.Errorf("legacy db %s: %w", legacyDBPath, err)
	}
	db, err := sql.Open("sqlite", legacyDBPath)
	if err != nil {
		return Summary{}, fmt.Errorf("open legacy db: %w", err)
	}
	defer func() { _ = db.Close() }()

	var sum Summary
	now := time.Now().UTC().Format(time.RFC3339)

	// 1. portfolio_master
	if tableExists(ctx, db, "portfolio_master") {
		var dataJSON string
		if err := db.QueryRowContext(ctx, `SELECT data_json FROM portfolio_master WHERE id = 1`).Scan(&dataJSON); err == nil {
			var mp model.MasterPortfolio
			if err := json.Unmarshal([]byte(dataJSON), &mp); err != nil {
				return sum, fmt.Errorf("decode legacy portfolio: %w", err)
			}
			if _, err := target.SavePortfolio(ctx, mp); err != nil {
				return sum, fmt.Errorf("save migrated portfolio: %w", err)
			}
			sum.Portfolio = true
		}
	}

	// 2. artifacts
	if tableExists(ctx, db, "artifacts") {
		rows, err := db.QueryContext(ctx, `SELECT id, asset_key, kind, title, COALESCE(caption,''), COALESCE(alt,''), COALESCE(url,''), COALESCE(mime_type,''), COALESCE(file_path,''), COALESCE(sha256,''), COALESCE(width,0), COALESCE(height,0), visibility, created_at FROM artifacts`)
		if err != nil {
			return sum, err
		}
		for rows.Next() {
			var a model.Artifact
			if err := rows.Scan(&a.ID, &a.AssetKey, &a.Kind, &a.Title, &a.Caption, &a.Alt, &a.URL, &a.MimeType, &a.FilePath, &a.SHA256, &a.Width, &a.Height, &a.Visibility, &a.CreatedAt); err != nil {
				_ = rows.Close()
				return sum, err
			}
			if _, err := target.SaveArtifact(ctx, a); err != nil {
				_ = rows.Close()
				return sum, fmt.Errorf("save artifact %s: %w", a.ID, err)
			}
			sum.Artifacts++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return sum, err
		}
		_ = rows.Close()
	}

	// 3. resume_versions -> resume_variants
	if tableExists(ctx, db, "resume_versions") {
		rows, err := db.QueryContext(ctx, `SELECT id, slug, COALESCE(target_company,''), COALESCE(role_title,''), COALESCE(jd_text,''), COALESCE(prompt,''), is_public_default, base_portfolio_hash, resume_json, COALESCE(pdf_asset_key,''), page_count, created_at, updated_at FROM resume_versions`)
		if err != nil {
			return sum, err
		}
		for rows.Next() {
			var rv model.ResumeVariant
			var isPub int
			var resumeJSON string
			if err := rows.Scan(&rv.ID, &rv.Slug, &rv.TargetCompany, &rv.RoleTitle, &rv.JobDescription, &rv.Prompt, &isPub, &rv.BasePortfolioHash, &resumeJSON, &rv.PDFAssetKey, &rv.PageCount, &rv.CreatedAt, &rv.UpdatedAt); err != nil {
				_ = rows.Close()
				return sum, err
			}
			rv.IsPublicDefault = isPub != 0
			rv.Name = strings.TrimSpace(strings.TrimSpace(rv.TargetCompany + " " + rv.RoleTitle))
			if rv.Name == "" {
				rv.Name = rv.Slug
			}
			var pub model.PublicPortfolio
			if json.Unmarshal([]byte(resumeJSON), &pub) == nil {
				rv.Resume = &pub
			}
			if _, err := target.UpsertResumeVariant(ctx, rv); err != nil {
				_ = rows.Close()
				return sum, fmt.Errorf("save resume variant %s: %w", rv.ID, err)
			}
			sum.ResumeVariants++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return sum, err
		}
		_ = rows.Close()
	}

	// 4. posts
	if tableExists(ctx, db, "posts") {
		rows, err := db.QueryContext(ctx, `SELECT id, slug, title, kind, source, status, publish, COALESCE(summary,''), tags_json, COALESCE(cover_asset_key,''), COALESCE(external_url,''), COALESCE(published_at,''), updated_at, giscus_enabled, body_mdx, COALESCE(source_file_path,''), content_hash, has_unpublished_changes FROM posts`)
		if err != nil {
			return sum, err
		}
		for rows.Next() {
			var p model.Post
			var pubInt, giscusInt, dirtyInt int
			var tagsJSON string
			if err := rows.Scan(&p.ID, &p.Slug, &p.Title, &p.Kind, &p.Source, &p.Status, &pubInt, &p.Summary, &tagsJSON, &p.CoverAssetKey, &p.ExternalURL, &p.PublishedAt, &p.UpdatedAt, &giscusInt, &p.Body, &p.SourceFilePath, &p.ContentHash, &dirtyInt); err != nil {
				_ = rows.Close()
				return sum, err
			}
			p.Published = pubInt != 0
			p.GiscusEnabled = giscusInt != 0
			p.HasUnpublishedChanges = dirtyInt != 0
			p.Slug = content.Slugify(p.Slug)
			_ = json.Unmarshal([]byte(tagsJSON), &p.Tags)
			if _, err := target.UpsertPost(ctx, p); err != nil {
				_ = rows.Close()
				return sum, fmt.Errorf("save post %s: %w", p.ID, err)
			}
			sum.Posts++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return sum, err
		}
		_ = rows.Close()
	}

	// 5. docs
	if tableExists(ctx, db, "docs") {
		rows, err := db.QueryContext(ctx, `SELECT id, slug, title, section, tags_json, body_mdx, COALESCE(source_file_path,''), content_hash, updated_at FROM docs`)
		if err != nil {
			return sum, err
		}
		for rows.Next() {
			var d model.Doc
			var tagsJSON string
			if err := rows.Scan(&d.ID, &d.Slug, &d.Title, &d.Category, &tagsJSON, &d.Body, &d.SourceFilePath, &d.ContentHash, &d.UpdatedAt); err != nil {
				_ = rows.Close()
				return sum, err
			}
			d.Published = true
			d.Links = content.ExtractDocLinks(d.Body)
			_ = json.Unmarshal([]byte(tagsJSON), &d.Tags)
			if _, err := target.UpsertDoc(ctx, d); err != nil {
				_ = rows.Close()
				return sum, fmt.Errorf("save doc %s: %w", d.ID, err)
			}
			sum.Docs++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return sum, err
		}
		_ = rows.Close()
	}

	// 6. references_table
	if tableExists(ctx, db, "references_table") {
		rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(url,''), title, COALESCE(description,''), COALESCE(note,''), COALESCE(image_url,''), media_asset_keys_json, tags_json, COALESCE(category,''), source, read_state, visibility, created_at, updated_at FROM references_table`)
		if err != nil {
			return sum, err
		}
		for rows.Next() {
			var r model.Reference
			var mediaJSON, tagsJSON string
			if err := rows.Scan(&r.ID, &r.URL, &r.Title, &r.Description, &r.Notes, &r.ImageURL, &mediaJSON, &tagsJSON, &r.Category, &r.Source, &r.ReadState, &r.Visibility, &r.CreatedAt, &r.UpdatedAt); err != nil {
				_ = rows.Close()
				return sum, err
			}
			_ = json.Unmarshal([]byte(mediaJSON), &r.MediaAssetKeys)
			_ = json.Unmarshal([]byte(tagsJSON), &r.Tags)
			if r.UpdatedAt == "" {
				r.UpdatedAt = now
			}
			if _, err := target.UpsertReference(ctx, r); err != nil {
				_ = rows.Close()
				return sum, fmt.Errorf("save reference %s: %w", r.ID, err)
			}
			sum.References++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return sum, err
		}
		_ = rows.Close()
	}

	// 7. public_events
	if tableExists(ctx, db, "public_events") {
		rows, err := db.QueryContext(ctx, `SELECT id, type, source, title, COALESCE(summary,''), COALESCE(url,''), tags_json, timestamp FROM public_events`)
		if err != nil {
			return sum, err
		}
		for rows.Next() {
			var e model.Event
			var tagsJSON string
			if err := rows.Scan(&e.ID, &e.Kind, &e.Source, &e.Title, &e.Summary, &e.URL, &tagsJSON, &e.Timestamp); err != nil {
				_ = rows.Close()
				return sum, err
			}
			e.Public = true
			_ = json.Unmarshal([]byte(tagsJSON), &e.Tags)
			if _, err := target.UpsertEvent(ctx, e); err != nil {
				_ = rows.Close()
				return sum, fmt.Errorf("save event %s: %w", e.ID, err)
			}
			sum.Events++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return sum, err
		}
		_ = rows.Close()
	}

	return sum, nil
}

func tableExists(ctx context.Context, db *sql.DB, name string) bool {
	var found string
	err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&found)
	return err == nil && found == name
}
