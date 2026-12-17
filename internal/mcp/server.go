// Package mcp implements the Streamable HTTP MCP server for Big Boi.
package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/mcpfmt"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

// Deps supplies dependencies for Big Boi MCP tool execution.
type Deps struct {
	Repo              *store.Repository
	VaultManager      *vault.Manager
	InboxTriager      *vault.InboxTriager
	SignalPipeline    *vault.SignalPipeline
	ElicitationSecret []byte
	ObsidianVaultDir  string
	ObsidianPostsDir  string
	MediaDir          string
	MediaStore        media.ObjectStore
	PublishConfig     publish.Config
	AutoPublisher     *publish.AutoPublisher
	PublishMutex      *sync.Mutex
	FleetEmitter      publish.FleetEventEmitter
	TypstRunner       resume.TypstRunner
	ReferenceEnricher ingest.ReferenceEnricher
	HTTPClient        *http.Client
	OnStudioEvent     func(eventType, dataJSON string)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint,omitempty"`
	DestructiveHint bool `json:"destructiveHint,omitempty"`
}

type toolDefinition struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

// Handler returns an http.Handler serving Streamable HTTP JSON-RPC 2.0 MCP requests at /mcp.
func Handler(deps Deps) http.Handler {
	if len(deps.ElicitationSecret) == 0 {
		secret := make([]byte, 32)
		_, _ = rand.Read(secret)
		deps.ElicitationSecret = secret
	}
	if deps.PublishMutex == nil {
		deps.PublishMutex = &sync.Mutex{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{
				"name":      "big-boi",
				"version":   "2.0.0",
				"transport": "streamable-http",
			})
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || !strings.EqualFold(mt, "application/json") {
			writeJSON(w, http.StatusUnsupportedMediaType, rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "Content-Type must be application/json"},
			})
			return
		}
		var req rpcRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "invalid JSON"},
			})
			return
		}

		// JSON-RPC notifications have no ID.
		if strings.HasPrefix(req.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		switch req.Method {
		case "initialize":
			writeJSON(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities": map[string]any{
						"tools": map[string]any{},
					},
					"serverInfo": map[string]any{
						"name":    "big-boi",
						"version": "2.0.0",
					},
				},
			})
		case "ping":
			writeJSON(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]any{},
			})
		case "tools/list":
			writeJSON(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"tools": toolCatalog(deps),
				},
			})
		case "tools/call":
			var params struct {
				Name           string                     `json:"name"`
				Arguments      json.RawMessage            `json:"arguments"`
				RequestState   string                     `json:"requestState"`
				InputResponses map[string]json.RawMessage `json:"inputResponses"`
			}
			if err := json.Unmarshal(req.Params, &params); err != nil {
				writeJSON(w, http.StatusOK, rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &rpcError{Code: -32602, Message: "invalid tools/call params"},
				})
				return
			}
			if rawResult, out, handled := callVaultTool(r.Context(), deps, params.Name, params.Arguments, params.RequestState, params.InputResponses); handled {
				if rawResult != nil {
					writeJSON(w, http.StatusOK, rpcResponse{
						JSONRPC: "2.0",
						ID:      req.ID,
						Result:  rawResult,
					})
					return
				}
				writeJSON(w, http.StatusOK, rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result:  mcpfmt.ToolResult(out.Text, out.Structured, out.IsError),
				})
				return
			}
			out := callTool(r.Context(), deps, params.Name, params.Arguments)
			writeJSON(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  mcpfmt.ToolResult(out.Text, out.Structured, out.IsError),
			})
		default:
			writeJSON(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
			})
		}
	})
}

func toolCatalog(deps Deps) []toolDefinition {
	tools := []toolDefinition{
		{
			Name:        "bigboi_search",
			Description: "Full-text search across Big Boi posts, docs, references, resume variants, and artifacts.",
			InputSchema: objSchema(map[string]any{
				"query": map[string]any{"type": "string"},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
			}, "query"),
		},
		{
			Name:        "bigboi_list_posts",
			Description: "List blog posts and thoughts, optionally filtering to published only.",
			InputSchema: objSchema(map[string]any{
				"publishedOnly": map[string]any{"type": "boolean"},
				"limit":         map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"detail":        map[string]any{"type": "string", "enum": []string{"concise", "full"}},
			}),
		},
		{
			Name:        "bigboi_get_post",
			Description: "Fetch one post by ID or slug.",
			InputSchema: objSchema(map[string]any{
				"idOrSlug": map[string]any{"type": "string"},
			}, "idOrSlug"),
		},
		{
			Name:        "bigboi_upsert_post",
			Description: "Create or update a blog post/thought in Studio store (defaults to published=false draft).",
			InputSchema: objSchema(map[string]any{
				"id":        map[string]any{"type": "string"},
				"title":     map[string]any{"type": "string"},
				"slug":      map[string]any{"type": "string"},
				"kind":      map[string]any{"type": "string", "enum": []string{"article", "thought"}},
				"summary":   map[string]any{"type": "string"},
				"tags":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"body":      map[string]any{"type": "string"},
				"published": map[string]any{"type": "boolean"},
			}, "title", "body"),
		},
		{
			Name:        "bigboi_delete_post",
			Description: "Delete a blog post or thought by ID or slug (and remove its ungraduated Obsidian draft file if present).",
			InputSchema: objSchema(map[string]any{
				"idOrSlug": map[string]any{"type": "string"},
			}, "idOrSlug"),
		},
		{
			Name:        "bigboi_delete_artifact",
			Description: "Delete an artifact record by ID or asset:// key and remove its stored media object.",
			InputSchema: objSchema(map[string]any{
				"idOrAssetKey": map[string]any{"type": "string"},
			}, "idOrAssetKey"),
		},
		{
			Name:        "bigboi_list_references",
			Description: "List saved references/bookmarks, optionally filtered by visibility.",
			InputSchema: objSchema(map[string]any{
				"visibility": map[string]any{"type": "string", "enum": []string{"private", "public"}},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"detail":     map[string]any{"type": "string", "enum": []string{"concise", "full"}},
			}),
		},
		{
			Name:        "bigboi_save_reference",
			Description: "Save a URL or note to Big Boi references (private by default) with automatic metadata scraping, deduplication, and Jev auto-tagging.",
			InputSchema: objSchema(map[string]any{
				"url":        map[string]any{"type": "string"},
				"title":      map[string]any{"type": "string"},
				"notes":      map[string]any{"type": "string"},
				"category":   map[string]any{"type": "string"},
				"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"visibility": map[string]any{"type": "string", "enum": []string{"private", "public"}},
				"source":     map[string]any{"type": "string", "enum": []string{"assistant", "discord", "share-target", "studio", "obsidian", "import"}},
			}),
		},
		{
			Name:        "bigboi_enrich_references",
			Description: "Re-scrape URL metadata and auto-tag one reference by ID or batch-enrich untagged references.",
			InputSchema: objSchema(map[string]any{
				"id":           map[string]any{"type": "string"},
				"untaggedOnly": map[string]any{"type": "boolean"},
			}),
		},
		{
			Name:        "bigboi_get_portfolio",
			Description: "Read the master portfolio JSON (optionally narrowed by section or detail=summary).",
			InputSchema: objSchema(map[string]any{
				"section": map[string]any{"type": "string", "enum": []string{"basic", "work", "volunteer", "education", "awards", "publications", "skills", "languages", "projects", "interests", "references", "custom", "faq", "artifacts"}},
				"detail":  map[string]any{"type": "string", "enum": []string{"full", "summary"}},
			}),
		},
		{
			Name:        "bigboi_upsert_portfolio",
			Description: "Update master portfolio JSON or append private evidence to a work/project entry.",
			InputSchema: objSchema(map[string]any{
				"portfolioJson": map[string]any{"type": "string"},
				"appendEvidence": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"targetType": map[string]any{"type": "string", "enum": []string{"work", "project"}},
						"targetId":   map[string]any{"type": "string"},
						"evidence":   map[string]any{"type": "object"},
					},
				},
			}),
		},
		{
			Name:        "bigboi_list_resume_variants",
			Description: "List saved tailored US Letter resume variants.",
			InputSchema: objSchema(map[string]any{
				"detail": map[string]any{"type": "string", "enum": []string{"concise", "full"}},
			}),
		},
		{
			Name:        "bigboi_seed_resume_document",
			Description: "Layer 2 helper: deterministically project MasterPortfolio into a baseline compact v1 ResumeDocument.",
			InputSchema: objSchema(map[string]any{
				"sectionOrder":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"includePhone":   map[string]any{"type": "boolean"},
				"includeSummary": map[string]any{"type": "boolean"},
				"includePrivate": map[string]any{"type": "boolean"},
				"density":        map[string]any{"type": "string", "enum": []string{"auto", "comfortable", "balanced", "compact", "tight"}},
				"fitMode":        map[string]any{"type": "string", "enum": []string{"auto_density", "strict"}},
			}),
		},
		{
			Name:        "bigboi_upsert_resume_variant",
			Description: "Create or update a resume variant with a complete ResumeDocument, metadata, visibility, and optional immediate Layer 1 compilation.",
			InputSchema: objSchema(map[string]any{
				"id":              map[string]any{"type": "string"},
				"slug":            map[string]any{"type": "string"},
				"name":            map[string]any{"type": "string"},
				"targetCompany":   map[string]any{"type": "string"},
				"roleTitle":       map[string]any{"type": "string"},
				"job_description": map[string]any{"type": "string"},
				"prompt":          map[string]any{"type": "string"},
				"tailoringNotes":  map[string]any{"type": "string"},
				"visibility":      map[string]any{"type": "string", "enum": []string{"private", "public"}},
				"isPublicDefault": map[string]any{"type": "boolean"},
				"document":        map[string]any{"type": "object"},
				"compile":         map[string]any{"type": "boolean"},
				"hidden_ids":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"density_hint":    map[string]any{"type": "string", "enum": []string{"auto", "comfortable", "balanced", "compact", "tight"}},
				"overrides":       map[string]any{"type": "object"},
			}, "name"),
		},
		{
			Name:        "bigboi_compile_resume_pdf",
			Description: "Layer 1 deterministic Typst compiler: compiles a ResumeDocument (or variantId) to a US Letter PDF and returns exact pageCount, fitsOnePage, fillPercent, overflowPt, and sectionHeights.",
			InputSchema: objSchema(map[string]any{
				"variantId":       map[string]any{"type": "string"},
				"document":        map[string]any{"type": "object"},
				"company":         map[string]any{"type": "string"},
				"roleTitle":       map[string]any{"type": "string"},
				"job_description": map[string]any{"type": "string"},
				"prompt":          map[string]any{"type": "string"},
				"density_hint":    map[string]any{"type": "string", "enum": []string{"auto", "comfortable", "balanced", "compact", "tight"}},
				"visibility":      map[string]any{"type": "string", "enum": []string{"private", "public"}},
				"isPublicDefault": map[string]any{"type": "boolean"},
			}),
		},
		{
			Name:        "bigboi_render_resume_pdf",
			Description: "Alias for bigboi_compile_resume_pdf: compiles a resume variant or document into US Letter Typst PDF with telemetry.",
			InputSchema: objSchema(map[string]any{
				"variantId":       map[string]any{"type": "string"},
				"document":        map[string]any{"type": "object"},
				"company":         map[string]any{"type": "string"},
				"roleTitle":       map[string]any{"type": "string"},
				"job_description": map[string]any{"type": "string"},
				"prompt":          map[string]any{"type": "string"},
				"density_hint":    map[string]any{"type": "string", "enum": []string{"auto", "comfortable", "balanced", "compact", "tight"}},
				"visibility":      map[string]any{"type": "string", "enum": []string{"private", "public"}},
				"isPublicDefault": map[string]any{"type": "boolean"},
			}),
		},
		{
			Name:        "bigboi_publish_site",
			Description: "Build incremental Go SSG output and publish to S3 + CloudFront + AppSync Events. Requires confirmPublic=true.",
			InputSchema: objSchema(map[string]any{
				"confirmPublic": map[string]any{"type": "boolean"},
			}, "confirmPublic"),
		},
		{
			Name:        "bigboi_list_events",
			Description: "List Big Boi projected events (both public events and items awaiting private review).",
			InputSchema: objSchema(map[string]any{
				"publicOnly": map[string]any{"type": "boolean"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"detail":     map[string]any{"type": "string", "enum": []string{"concise", "full"}},
			}),
		},
		{
			Name:        "bigboi_curate_event",
			Description: "Promote a private-review event to public (publishes live via AppSync), demote it, edit its fields, or dismiss/delete it.",
			InputSchema: objSchema(map[string]any{
				"id":      map[string]any{"type": "string"},
				"action":  map[string]any{"type": "string", "enum": []string{"promote", "demote", "delete", "update"}},
				"public":  map[string]any{"type": "boolean"},
				"title":   map[string]any{"type": "string"},
				"summary": map[string]any{"type": "string"},
				"kind":    map[string]any{"type": "string"},
				"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, "id"),
		},
		{
			Name:        "bigboi_list_event_rules",
			Description: "List Fleet -> Big Boi event projection curation rules.",
			InputSchema: objSchema(map[string]any{}),
		},
		{
			Name:        "bigboi_upsert_event_rule",
			Description: "Create or update an event curation rule (auto_public, private_review, or ignore).",
			InputSchema: objSchema(map[string]any{
				"id":               map[string]any{"type": "string"},
				"name":             map[string]any{"type": "string"},
				"enabled":          map[string]any{"type": "boolean"},
				"matchMode":        map[string]any{"type": "string", "enum": []string{"glob", "regex"}},
				"source":           map[string]any{"type": "string"},
				"typePattern":      map[string]any{"type": "string"},
				"repo":             map[string]any{"type": "string"},
				"titlePattern":     map[string]any{"type": "string"},
				"action":           map[string]any{"type": "string", "enum": []string{"auto_public", "private_review", "ignore"}},
				"allowPrivate":     map[string]any{"type": "boolean"},
				"publicKind":       map[string]any{"type": "string"},
				"promoteToThought": map[string]any{"type": "boolean"},
				"priority":         map[string]any{"type": "integer"},
				"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, "name", "action"),
		},
		{
			Name:        "bigboi_delete_event_rule",
			Description: "Delete an event curation rule by ID.",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "string"},
			}, "id"),
		},
		{
			Name:        "bigboi_list_media",
			Description: "List Hall of Media reviews and watchlist items, optionally filtered by status or mediaType.",
			InputSchema: objSchema(map[string]any{
				"status":    map[string]any{"type": "string", "enum": []string{"queued", "started", "consumed"}},
				"mediaType": map[string]any{"type": "string"},
				"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"detail":    map[string]any{"type": "string", "enum": []string{"concise", "full"}},
			}),
		},
	}
	if deps.VaultManager != nil {
		tools = append(tools, vaultToolDefinitions()...)
	}
	return tools
}

func callTool(ctx context.Context, deps Deps, name string, rawArgs json.RawMessage) toolOutput {
	if len(rawArgs) == 0 {
		rawArgs = []byte("{}")
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)

	switch name {
	case "bigboi_search":
		var in struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Query) == "" {
			return errTextOut(`{"error":"query is required"}`)
		}
		hits, err := deps.Repo.KnowledgeSearch(ctx, in.Query, in.Limit)
		if err != nil {
			return errOut(err)
		}
		return jsonOut(map[string]any{"hits": hits})

	case "bigboi_list_posts":
		var in struct {
			PublishedOnly bool   `json:"publishedOnly"`
			Limit         int    `json:"limit"`
			Detail        string `json:"detail"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		posts, err := deps.Repo.ListPosts(ctx, in.PublishedOnly)
		if err != nil {
			return errOut(err)
		}
		return formatPostsResult(posts, in.Limit, in.Detail)

	case "bigboi_get_post":
		var in struct {
			IDOrSlug string `json:"idOrSlug"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || in.IDOrSlug == "" {
			return errTextOut(`{"error":"idOrSlug is required"}`)
		}
		p, err := deps.Repo.GetPost(ctx, in.IDOrSlug)
		if err != nil {
			return errOut(err)
		}
		if p == nil {
			return errTextOut(`{"error":"post not found"}`)
		}
		return jsonOut(p)

	case "bigboi_upsert_post":
		var in struct {
			ID        string   `json:"id"`
			Title     string   `json:"title"`
			Slug      string   `json:"slug"`
			Kind      string   `json:"kind"`
			Summary   string   `json:"summary"`
			Tags      []string `json:"tags"`
			Body      string   `json:"body"`
			Published bool     `json:"published"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Title) == "" {
			return errTextOut(`{"error":"title is required"}`)
		}
		id := in.ID
		if id == "" {
			id = "post-" + randHex(6)
		}
		var wasPublished bool
		if existing, gErr := deps.Repo.GetPost(ctx, id); gErr == nil && existing != nil {
			wasPublished = existing.Published
		}
		slug := content.Slugify(in.Slug)
		if in.Slug == "" {
			slug = content.Slugify(in.Title)
		}
		kind := in.Kind
		if kind == "" {
			kind = "article"
		}
		status := "draft"
		pubAt := ""
		if in.Published {
			status = "published"
			pubAt = nowISO
		}
		post := model.Post{
			ID:                    id,
			Slug:                  slug,
			Title:                 in.Title,
			Kind:                  kind,
			Source:                "studio",
			Status:                status,
			Published:             in.Published,
			Summary:               in.Summary,
			Tags:                  in.Tags,
			Body:                  in.Body,
			PublishedAt:           pubAt,
			UpdatedAt:             nowISO,
			GiscusEnabled:         true,
			HasUnpublishedChanges: true,
		}
		saved, err := deps.Repo.UpsertPost(ctx, post)
		if err != nil {
			return errOut(err)
		}
		if saved.Published {
			keys := content.ExtractAssetKeys(append([]string{saved.Body, saved.CoverAssetKey}, saved.MediaAssetKeys...)...)
			if promoted, pErr := content.PromoteReferencedArtifacts(ctx, deps.Repo, deps.MediaStore, keys); pErr == nil && promoted > 0 {
				emitStudio(deps, "artifact.updated", map[string]int{"promoted": promoted})
			}
		}
		emitStudio(deps, "post.updated", saved.ToStudioPost())
		if wasPublished || saved.Published {
			scheduleAutoPublish(deps, "mcp.post_updated")
		}
		return formatPostUpsertAck(saved)

	case "bigboi_delete_post":
		var in struct {
			IDOrSlug string `json:"idOrSlug"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.IDOrSlug) == "" {
			return errTextOut(`{"error":"idOrSlug is required"}`)
		}
		existing, err := deps.Repo.GetPost(ctx, strings.TrimSpace(in.IDOrSlug))
		if err != nil {
			return errOut(err)
		}
		if existing == nil {
			return errTextOut(`{"error":"post not found"}`)
		}
		if err := deps.Repo.DeletePost(ctx, existing.ID); err != nil {
			return errOut(err)
		}
		if !existing.Published && strings.TrimSpace(existing.SourceFilePath) != "" {
			if err := content.MoveOrDeleteDraftFile(existing.SourceFilePath, ""); err != nil {
				return errOut(err)
			}
		}
		emitStudio(deps, "post.deleted", map[string]any{"id": existing.ID})
		if existing.Published {
			scheduleAutoPublish(deps, "mcp.post_deleted")
		}
		return jsonOut(map[string]any{"deleted": true, "id": existing.ID})

	case "bigboi_delete_artifact":
		var in struct {
			IDOrAssetKey string `json:"idOrAssetKey"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.IDOrAssetKey) == "" {
			return errTextOut(`{"error":"idOrAssetKey is required"}`)
		}
		existing, err := deps.Repo.GetArtifactByKey(ctx, strings.TrimSpace(in.IDOrAssetKey))
		if err != nil {
			return errOut(err)
		}
		if existing == nil {
			return errTextOut(`{"error":"artifact not found"}`)
		}
		sharedKey, sharedPath := hasOtherArtifactUsingBlob(ctx, deps.Repo, existing.ID, existing.StorageKey, existing.FilePath)
		if err := deps.Repo.DeleteArtifact(ctx, existing.ID); err != nil {
			return errOut(err)
		}
		if deps.MediaStore != nil {
			delKey := ""
			if !sharedKey {
				delKey = existing.StorageKey
			}
			delPath := ""
			if !sharedPath {
				delPath = existing.FilePath
			}
			if delKey != "" || delPath != "" {
				if err := deps.MediaStore.Delete(ctx, delKey, delPath); err != nil {
					return errOut(err)
				}
			}
		}
		emitStudio(deps, "artifact.updated", map[string]any{"id": existing.ID, "deleted": true})
		if existing.Visibility == "public" {
			scheduleAutoPublish(deps, "mcp.artifact_deleted")
		}
		return jsonOut(map[string]any{"deleted": true, "id": existing.ID})

	case "bigboi_list_references":
		var in struct {
			Visibility string `json:"visibility"`
			Limit      int    `json:"limit"`
			Detail     string `json:"detail"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		refs, err := deps.Repo.ListReferences(ctx, in.Visibility)
		if err != nil {
			return errOut(err)
		}
		return formatReferencesResult(refs, in.Limit, in.Detail)

	case "bigboi_save_reference":
		var in struct {
			URL        string   `json:"url"`
			Title      string   `json:"title"`
			Notes      string   `json:"notes"`
			Category   string   `json:"category"`
			Tags       []string `json:"tags"`
			Visibility string   `json:"visibility"`
			Source     string   `json:"source"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errOut(err)
		}
		src := strings.TrimSpace(in.Source)
		if src == "" {
			src = "assistant"
		}
		ref, _, err := ingest.SaveAndEnrichReference(ctx, ingest.ReferenceServiceDeps{
			Repo:       deps.Repo,
			Enricher:   deps.ReferenceEnricher,
			HTTPClient: deps.HTTPClient,
		}, ingest.SaveReferenceInput{
			URL:        in.URL,
			Title:      in.Title,
			Note:       in.Notes,
			Tags:       in.Tags,
			Category:   in.Category,
			Visibility: in.Visibility,
			Source:     src,
		})
		if err != nil {
			return errOut(err)
		}
		emitStudio(deps, "reference.saved", ref.ToStudioReference())
		if ref.Visibility == "public" {
			scheduleAutoPublish(deps, "mcp.reference_published")
		}
		return jsonOut(ref)

	case "bigboi_enrich_references":
		var in struct {
			ID           string `json:"id"`
			UntaggedOnly bool   `json:"untaggedOnly"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		refDeps := ingest.ReferenceServiceDeps{
			Repo:       deps.Repo,
			Enricher:   deps.ReferenceEnricher,
			HTTPClient: deps.HTTPClient,
		}
		if id := strings.TrimSpace(in.ID); id != "" {
			existing, err := deps.Repo.GetReference(ctx, id)
			if err != nil {
				return errOut(err)
			}
			if existing == nil {
				return errOut(fmt.Errorf("reference %q not found", id))
			}
			saved, updated, err := ingest.EnrichExistingReference(ctx, refDeps, *existing, nil)
			if err != nil {
				return errOut(err)
			}
			if updated {
				emitStudio(deps, "reference.saved", saved.ToStudioReference())
				if saved.Visibility == "public" {
					scheduleAutoPublish(deps, "mcp.reference_enriched")
				}
			}
			return jsonOut(map[string]any{"reference": saved, "updated": updated})
		}
		batchRes, err := ingest.EnrichUntaggedReferences(ctx, refDeps, 50)
		if err != nil {
			return errOut(err)
		}
		if batchRes.Updated > 0 {
			emitStudio(deps, "reference.enriched", batchRes)
			if batchRes.PublicChanged {
				scheduleAutoPublish(deps, "mcp.reference_enriched")
			}
		}
		return jsonOut(batchRes)

	case "bigboi_get_portfolio":
		var in struct {
			Section string `json:"section"`
			Detail  string `json:"detail"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		mp, hash, err := deps.Repo.GetPortfolio(ctx)
		if err != nil {
			return errOut(err)
		}
		if mp == nil {
			return toolOutput{Text: `{"portfolio":null,"message":"No master portfolio initialized yet"}`}
		}
		return formatPortfolioResult(mp, hash, in.Section, in.Detail)

	case "bigboi_upsert_portfolio":
		var in struct {
			PortfolioJSON  string `json:"portfolioJson"`
			AppendEvidence *struct {
				TargetType string             `json:"targetType"`
				TargetID   string             `json:"targetId"`
				Evidence   model.EvidenceItem `json:"evidence"`
			} `json:"appendEvidence"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errOut(err)
		}
		if in.PortfolioJSON != "" {
			var mp model.MasterPortfolio
			if err := json.Unmarshal([]byte(in.PortfolioJSON), &mp); err != nil {
				return errOut(err)
			}
			mp.UpdatedAt = nowISO
			hash, err := deps.Repo.SavePortfolio(ctx, mp)
			if err != nil {
				return errOut(err)
			}
			if deps.FleetEmitter != nil {
				if emitErr := deps.FleetEmitter.Emit(ctx, publish.FleetEventEnvelope{
					Type:      "bigboi.portfolio.updated",
					Source:    "plugin:big-boi",
					Subject:   "portfolio/master",
					Severity:  "info",
					Title:     "Updated master portfolio",
					Summary:   "Master portfolio updated via MCP",
					DedupeKey: fmt.Sprintf("portfolio:%s:%s", hash, nowISO),
					Payload:   map[string]any{"visibility": "public", "contentHash": hash},
				}); emitErr != nil {
					log.Printf("emit portfolio.updated (mcp) warning: %v", emitErr)
				}
			}
			emitStudio(deps, "portfolio.updated", map[string]string{"contentHash": hash})
			scheduleAutoPublish(deps, "mcp.portfolio_updated")
			return jsonOut(map[string]any{"updated": true, "contentHash": hash})
		}
		if in.AppendEvidence != nil {
			mp, _, err := deps.Repo.GetPortfolio(ctx)
			if err != nil || mp == nil {
				return errTextOut(`{"updated":false,"reason":"No master portfolio initialized"}`)
			}
			switch in.AppendEvidence.TargetType {
			case "work":
				for i := range mp.Work {
					if mp.Work[i].ID == in.AppendEvidence.TargetID {
						mp.Work[i].Evidence = append(mp.Work[i].Evidence, in.AppendEvidence.Evidence)
					}
				}
			case "project":
				for i := range mp.Projects {
					if mp.Projects[i].ID == in.AppendEvidence.TargetID {
						mp.Projects[i].Evidence = append(mp.Projects[i].Evidence, in.AppendEvidence.Evidence)
					}
				}
			}
			mp.UpdatedAt = nowISO
			hash, err := deps.Repo.SavePortfolio(ctx, *mp)
			if err != nil {
				return errOut(err)
			}
			emitStudio(deps, "portfolio.updated", map[string]string{"contentHash": hash})
			return jsonOut(map[string]any{"updated": true, "contentHash": hash})
		}
		return errTextOut(`{"updated":false,"reason":"Provide portfolioJson or appendEvidence"}`)

	case "bigboi_list_resume_variants":
		var in struct {
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		variants, err := deps.Repo.ListResumeVariants(ctx)
		if err != nil {
			return errOut(err)
		}
		return formatResumeVariantsResult(variants, in.Detail)

	case "bigboi_seed_resume_document":
		var in struct {
			SectionOrder   []string `json:"sectionOrder"`
			IncludePhone   bool     `json:"includePhone"`
			IncludeSummary bool     `json:"includeSummary"`
			IncludePrivate bool     `json:"includePrivate"`
			Density        string   `json:"density"`
			FitMode        string   `json:"fitMode"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		mp, baseHash, err := deps.Repo.GetPortfolio(ctx)
		if err != nil || mp == nil {
			return errTextOut(`{"error":"Master portfolio not initialized"}`)
		}
		doc := resume.PopulateFromPortfolio(*mp, resume.PopulateOptions{
			SectionOrder:   in.SectionOrder,
			IncludePhone:   in.IncludePhone,
			IncludeSummary: in.IncludeSummary,
			IncludePrivate: in.IncludePrivate,
			Density:        in.Density,
			FitMode:        in.FitMode,
		})
		return jsonOut(map[string]any{
			"document":          doc,
			"basePortfolioHash": baseHash,
		})

	case "bigboi_upsert_resume_variant":
		var in struct {
			model.ResumeVariant
			Compile bool `json:"compile"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errOut(err)
		}
		rv := in.ResumeVariant
		if rv.ID == "" {
			rv.ID = "rv-" + randHex(6)
		}
		var wasPublic bool
		if existing, gErr := deps.Repo.GetResumeVariant(ctx, rv.ID); gErr == nil && existing != nil {
			wasPublic = existing.IsPublicDefault || existing.Visibility == "public"
			if rv.CreatedAt == "" {
				rv.CreatedAt = existing.CreatedAt
			}
			if rv.Slug == "" {
				rv.Slug = existing.Slug
			}
		}
		if rv.Slug == "" {
			rv.Slug = content.Slugify(rv.Name)
		}
		if rv.CreatedAt == "" {
			rv.CreatedAt = nowISO
		}
		if rv.IsPublicDefault || strings.EqualFold(rv.Visibility, "public") {
			rv.Visibility = "public"
		} else {
			rv.Visibility = "private"
		}
		if rv.Document != nil {
			norm := model.NormalizeDocument(*rv.Document)
			if rv.Visibility == "public" || rv.IsPublicDefault {
				norm = model.SanitizeDocumentForPublic(norm)
			}
			rv.Document = &norm
		}
		rv.UpdatedAt = nowISO

		if in.Compile && rv.Document != nil {
			return compileAndSaveMCPVariant(ctx, deps, rv, *rv.Document, nowISO)
		}

		saved, err := deps.Repo.UpsertResumeVariant(ctx, rv)
		if err != nil {
			return errOut(err)
		}
		if wasPublic || saved.IsPublicDefault || saved.Visibility == "public" {
			scheduleAutoPublish(deps, "mcp.resume_updated")
		}
		return formatResumeVariantUpsertAck(saved)

	case "bigboi_compile_resume_pdf", "bigboi_render_resume_pdf":
		var in struct {
			VariantID       string                `json:"variantId"`
			Document        *model.ResumeDocument `json:"document"`
			Company         string                `json:"company"`
			RoleTitle       string                `json:"roleTitle"`
			JobDescription  string                `json:"job_description"`
			Prompt          string                `json:"prompt"`
			DensityHint     string                `json:"density_hint"`
			Visibility      string                `json:"visibility"`
			IsPublicDefault bool                  `json:"isPublicDefault"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errOut(err)
		}
		mp, baseHash, err := deps.Repo.GetPortfolio(ctx)
		if err != nil {
			return errOut(err)
		}
		if mp == nil && in.Document == nil {
			return errTextOut(`{"error":"Master portfolio not initialized"}`)
		}
		var variant model.ResumeVariant
		if in.VariantID != "" {
			existing, gErr := deps.Repo.GetResumeVariant(ctx, in.VariantID)
			if gErr != nil {
				return errOut(gErr)
			}
			if existing == nil {
				return errTextOut(`{"error":"resume variant not found"}`)
			}
			variant = *existing
		} else {
			id := "rv-" + randHex(6)
			name := strings.TrimSpace(in.Company + " " + in.RoleTitle)
			if name == "" && in.Document != nil && in.Document.Header.Name != "" {
				name = in.Document.Header.Name + " Resume"
			}
			if name == "" {
				name = "Resume " + id
			}
			vis := "private"
			if in.IsPublicDefault || strings.EqualFold(in.Visibility, "public") {
				vis = "public"
			}
			variant = model.ResumeVariant{
				ID:              id,
				Slug:            content.Slugify(name + "-" + id),
				Name:            name,
				TargetCompany:   in.Company,
				RoleTitle:       in.RoleTitle,
				JobDescription:  in.JobDescription,
				Prompt:          in.Prompt,
				Visibility:      vis,
				IsPublicDefault: in.IsPublicDefault,
				DensityHint:     in.DensityHint,
				CreatedAt:       nowISO,
			}
		}
		if in.JobDescription != "" {
			variant.JobDescription = in.JobDescription
		}
		if in.DensityHint != "" {
			variant.DensityHint = in.DensityHint
		}
		if in.Document != nil {
			norm := model.NormalizeDocument(*in.Document)
			variant.Document = &norm
		}
		if baseHash != "" {
			variant.BasePortfolioHash = baseHash
		}
		doc := resume.DocumentFromVariant(mp, variant)
		if variant.DensityHint != "" && variant.Document == nil {
			doc.Layout.Density = variant.DensityHint
		}
		if variant.Visibility == "public" || variant.IsPublicDefault {
			doc = model.SanitizeDocumentForPublic(doc)
		}
		return compileAndSaveMCPVariant(ctx, deps, variant, doc, nowISO)

	case "bigboi_publish_site":
		var in struct {
			ConfirmPublic bool `json:"confirmPublic"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		if !in.ConfirmPublic {
			return toolOutput{Text: `{"published":false,"reason":"Explicit confirmPublic: true is required before publishing publicly."}`}
		}
		if deps.AutoPublisher != nil {
			outcome, err := deps.AutoPublisher.PublishNow(ctx, "mcp.publish")
			if err != nil {
				return errOut(err)
			}
			return jsonOut(outcome)
		}
		pubCfg := deps.PublishConfig
		pubCfg.Repo = deps.Repo
		pubCfg.Trigger = "mcp.publish"
		if pubCfg.FleetEmitter == nil {
			pubCfg.FleetEmitter = deps.FleetEmitter
		}
		deps.PublishMutex.Lock()
		outcome, err := publish.PublishSite(ctx, pubCfg)
		deps.PublishMutex.Unlock()
		if err != nil {
			return errOut(err)
		}
		emitStudio(deps, "site.published", outcome)
		return jsonOut(outcome)

	case "bigboi_list_events":
		var in struct {
			PublicOnly bool   `json:"publicOnly"`
			Limit      int    `json:"limit"`
			Detail     string `json:"detail"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		evts, err := deps.Repo.ListEvents(ctx, in.PublicOnly)
		if err != nil {
			return errOut(err)
		}
		return formatEventsResult(evts, in.Limit, in.Detail)

	case "bigboi_curate_event":
		var in struct {
			ID      string   `json:"id"`
			Action  string   `json:"action"`
			Public  *bool    `json:"public"`
			Title   *string  `json:"title"`
			Summary *string  `json:"summary"`
			Kind    *string  `json:"kind"`
			Tags    []string `json:"tags"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.ID) == "" {
			return errTextOut(`{"error":"id is required"}`)
		}
		id := strings.TrimSpace(in.ID)
		if strings.ToLower(strings.TrimSpace(in.Action)) == "delete" {
			existing, _ := deps.Repo.GetEvent(ctx, id)
			if err := deps.Repo.DeleteEvent(ctx, id); err != nil {
				return errOut(err)
			}
			emitStudio(deps, "event.deleted", map[string]string{"id": id})
			if existing != nil && existing.Public {
				scheduleAutoPublish(deps, "mcp.event_deleted")
			}
			return jsonOut(map[string]any{"deleted": true, "id": id})
		}
		existing, err := deps.Repo.GetEvent(ctx, id)
		if err != nil {
			return errOut(err)
		}
		if existing == nil {
			return errTextOut(`{"error":"event not found"}`)
		}
		wasPublic := existing.Public
		switch strings.ToLower(strings.TrimSpace(in.Action)) {
		case "promote":
			existing.Public = true
			existing.RuleAction = model.EventRuleActionAutoPublic
		case "demote":
			existing.Public = false
			existing.RuleAction = model.EventRuleActionPrivateReview
		}
		if in.Public != nil {
			existing.Public = *in.Public
			if *in.Public {
				existing.RuleAction = model.EventRuleActionAutoPublic
			} else {
				existing.RuleAction = model.EventRuleActionPrivateReview
			}
		}
		if in.Title != nil {
			existing.Title = strings.TrimSpace(*in.Title)
		}
		if in.Summary != nil {
			existing.Summary = strings.TrimSpace(*in.Summary)
		}
		if in.Kind != nil {
			existing.Kind = strings.TrimSpace(*in.Kind)
		}
		if in.Tags != nil {
			existing.Tags = in.Tags
		}
		saved, err := deps.Repo.UpsertEvent(ctx, *existing)
		if err != nil {
			return errOut(err)
		}
		emitStudio(deps, "event.projected", saved)
		if wasPublic || saved.Public {
			scheduleAutoPublish(deps, "mcp.event_curated")
		}
		livePublished := false
		if saved.Public && deps.PublishConfig.AppSync != nil {
			if pe := model.ToPublicEvent(saved); pe != nil {
				pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				err := deps.PublishConfig.AppSync.Publish(pubCtx, "/public/events", map[string]any{
					"kind":  "public.event",
					"event": *pe,
				})
				cancel()
				livePublished = err == nil
			}
		}
		return jsonOut(map[string]any{"event": saved, "livePublished": livePublished})

	case "bigboi_list_event_rules":
		rules, err := deps.Repo.ListEventRules(ctx)
		if err != nil {
			return errOut(err)
		}
		return jsonOut(rules)

	case "bigboi_upsert_event_rule":
		var in struct {
			ID               string   `json:"id"`
			Name             string   `json:"name"`
			Enabled          *bool    `json:"enabled"`
			MatchMode        string   `json:"matchMode"`
			Source           string   `json:"source"`
			TypePattern      string   `json:"typePattern"`
			Repo             string   `json:"repo"`
			TitlePattern     string   `json:"titlePattern"`
			Action           string   `json:"action"`
			AllowPrivate     bool     `json:"allowPrivate"`
			PublicKind       string   `json:"publicKind"`
			PromoteToThought bool     `json:"promoteToThought"`
			Priority         int      `json:"priority"`
			Tags             []string `json:"tags"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errTextOut(`{"error":"invalid arguments"}`)
		}
		enabled := true
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		ruleID := strings.TrimSpace(in.ID)
		if ruleID == "" {
			ruleID = "rule-" + randHex(6)
		}
		rule := model.EventRule{
			ID:               ruleID,
			Name:             strings.TrimSpace(in.Name),
			Enabled:          enabled,
			MatchMode:        strings.ToLower(strings.TrimSpace(in.MatchMode)),
			Source:           strings.TrimSpace(in.Source),
			TypePattern:      strings.TrimSpace(in.TypePattern),
			Repo:             strings.TrimSpace(in.Repo),
			TitlePattern:     strings.TrimSpace(in.TitlePattern),
			Action:           strings.TrimSpace(in.Action),
			AllowPrivate:     in.AllowPrivate,
			PublicKind:       strings.TrimSpace(in.PublicKind),
			PromoteToThought: in.PromoteToThought,
			Priority:         in.Priority,
			Tags:             in.Tags,
		}
		if err := publish.ValidateEventRule(rule); err != nil {
			return errOut(err)
		}
		saved, err := deps.Repo.UpsertEventRule(ctx, rule)
		if err != nil {
			return errOut(err)
		}
		return jsonOut(saved)

	case "bigboi_delete_event_rule":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.ID) == "" {
			return errTextOut(`{"error":"id is required"}`)
		}
		id := strings.TrimSpace(in.ID)
		if err := deps.Repo.DeleteEventRule(ctx, id); err != nil {
			return errOut(err)
		}
		return jsonOut(map[string]any{"deleted": true, "id": id})

	case "bigboi_list_media":
		var in struct {
			Status    string `json:"status"`
			MediaType string `json:"mediaType"`
			Limit     int    `json:"limit"`
			Detail    string `json:"detail"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		items, err := deps.Repo.ListMediaReviews(ctx)
		if err != nil {
			return errOut(err)
		}
		filtered := make([]model.MediaReview, 0, len(items))
		for _, item := range items {
			if in.Status != "" && !strings.EqualFold(item.Status, strings.TrimSpace(in.Status)) {
				continue
			}
			if in.MediaType != "" && !strings.EqualFold(item.MediaType, strings.TrimSpace(in.MediaType)) {
				continue
			}
			filtered = append(filtered, item)
		}
		return formatMediaResult(filtered, in.Limit, in.Detail)

	default:
		return errOut(fmt.Errorf("unknown tool: %s", name))
	}
}

func hasOtherArtifactUsingBlob(ctx context.Context, repo *store.Repository, excludeID, storageKey, filePath string) (sharedKey, sharedPath bool) {
	if repo == nil || (storageKey == "" && filePath == "") {
		return false, false
	}
	arts, err := repo.ListArtifacts(ctx, "")
	if err != nil {
		return storageKey != "", filePath != ""
	}
	for _, art := range arts {
		if art.ID == excludeID {
			continue
		}
		if storageKey != "" && art.StorageKey == storageKey {
			sharedKey = true
		}
		if filePath != "" && art.FilePath == filePath {
			sharedPath = true
		}
		if sharedKey && sharedPath {
			break
		}
	}
	return sharedKey, sharedPath
}

func objSchema(props map[string]any, required ...string) map[string]any {
	out := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func emitStudio(deps Deps, eventType string, payload any) {
	if deps.OnStudioEvent == nil {
		return
	}
	b, _ := json.Marshal(payload)
	deps.OnStudioEvent(eventType, string(b))
}

func scheduleAutoPublish(deps Deps, reason string) {
	if deps.AutoPublisher != nil {
		deps.AutoPublisher.Schedule(reason)
	}
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func errJSON(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func compileAndSaveMCPVariant(
	ctx context.Context,
	deps Deps,
	variant model.ResumeVariant,
	doc model.ResumeDocument,
	nowISO string,
) toolOutput {
	compiled, err := resume.CompileDocument(ctx, doc, deps.TypstRunner)
	if err != nil {
		return errOut(err)
	}
	var (
		pdfPath    string
		storageKey string
	)
	if deps.MediaStore != nil {
		stored, sErr := deps.MediaStore.Put(ctx, media.PutInput{
			Category:    media.CategoryResumes,
			Visibility:  "private",
			VariantID:   variant.ID,
			Ext:         ".pdf",
			ContentType: "application/pdf",
			Data:        compiled.PDFBytes,
		})
		if sErr != nil {
			return errOut(sErr)
		}
		storageKey = stored.StorageKey
		pdfPath = stored.LocalPath
	} else {
		if err := os.MkdirAll(deps.MediaDir, 0o755); err != nil {
			return errOut(err)
		}
		pdfPath = filepath.Join(deps.MediaDir, "resume-"+variant.ID+".pdf")
		if err := os.WriteFile(pdfPath, compiled.PDFBytes, 0o644); err != nil {
			return errOut(err)
		}
	}
	assetKey := "asset://resume-" + variant.ID + ".pdf"
	vis := "private"
	if variant.IsPublicDefault || variant.Visibility == "public" {
		vis = "public"
	}
	if _, err := deps.Repo.SaveArtifact(ctx, model.Artifact{
		ID:         "resume-" + variant.ID,
		AssetKey:   assetKey,
		Kind:       "pdf",
		Title:      variant.Name,
		FilePath:   pdfPath,
		StorageKey: storageKey,
		MimeType:   "application/pdf",
		Visibility: vis,
		CreatedAt:  nowISO,
	}); err != nil {
		return errOut(err)
	}
	normDoc := model.NormalizeDocument(doc)
	variant.Visibility = vis
	variant.Document = &normDoc
	variant.PDFAssetKey = assetKey
	variant.PageCount = compiled.PageCount
	variant.DensityHint = compiled.Density.Name
	variant.Render = &model.ResumeRenderMeta{
		PDFAssetKey:     assetKey,
		PageCount:       compiled.PageCount,
		FitsOnePage:     compiled.FitsOnePage,
		FillPercent:     compiled.FillPercent,
		OverflowPt:      compiled.OverflowPt,
		ResolvedDensity: compiled.Density.Name,
		SectionHeights:  compiled.SectionHeights,
		DocumentHash:    compiled.DocumentHash,
		RenderedAt:      nowISO,
	}
	variant.UpdatedAt = nowISO

	saved, err := deps.Repo.UpsertResumeVariant(ctx, variant)
	if err != nil {
		return errOut(err)
	}
	emitStudio(deps, "resume.generated", saved.ToStudioResumeVersion(normDoc))
	if saved.IsPublicDefault || saved.Visibility == "public" {
		scheduleAutoPublish(deps, "mcp.resume_rendered")
	}
	return jsonOut(map[string]any{
		"id":              saved.ID,
		"slug":            saved.Slug,
		"pdfPath":         pdfPath,
		"assetKey":        assetKey,
		"paperSize":       "us-letter",
		"pageCount":       compiled.PageCount,
		"fitsOnePage":     compiled.FitsOnePage,
		"fillPercent":     compiled.FillPercent,
		"overflowPt":      compiled.OverflowPt,
		"resolvedDensity": compiled.Density.Name,
		"sectionHeights":  compiled.SectionHeights,
	})
}
