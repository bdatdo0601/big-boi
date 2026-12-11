package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func callMCP(t *testing.T, h http.Handler, body string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode rpc response: %v", err)
	}
	return out
}

func TestMCPToolsAndHITLGuard(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media"))
	h := Handler(Deps{
		Repo:             repo,
		ObsidianPostsDir: tmpDir + "/posts",
		MediaDir:         tmpDir + "/media",
		MediaStore:       mediaStore,
		TypstRunner:      resume.NewCLITypstRunner("typst"),
		PublishConfig: publish.Config{
			OutDir:   tmpDir + "/out",
			CacheDir: tmpDir + "/cache",
		},
	})

	initRes := callMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if initRes["result"] == nil {
		t.Fatalf("expected initialize result, got %+v", initRes)
	}

	listRes := callMCP(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := listRes["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 23 {
		t.Fatalf("expected 23 MCP tools, got %d", len(tools))
	}

	// HITL guard on bigboi_publish_site without confirmPublic=true.
	pubGuard := callMCP(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"bigboi_publish_site","arguments":{"confirmPublic":false}}}`)
	txt := pubGuard["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(txt, `"published":false`) {
		t.Fatalf("expected HITL refusal, got %s", txt)
	}

	// Layer 2: seed ResumeDocument from portfolio.
	seedRes := callMCP(t, h, `{"jsonrpc":"2.0","id":40,"method":"tools/call","params":{"name":"bigboi_seed_resume_document","arguments":{"sectionOrder":["education","work","skills"]}}}`)
	seedTxt := seedRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(seedTxt, `"sec-education"`) {
		t.Fatalf("expected seeded ResumeDocument with sec-education, got %s", seedTxt)
	}
	var seedOut struct {
		Document model.ResumeDocument `json:"document"`
	}
	if err := json.Unmarshal([]byte(seedTxt), &seedOut); err != nil {
		t.Fatalf("decode seed output: %v", err)
	}

	// Upsert variant with full document + compile immediately via Layer 1.
	upsertArgs, _ := json.Marshal(map[string]any{
		"id":       "rv-mcp-doc",
		"name":     "MCP Two-Layer Variant",
		"document": seedOut.Document,
		"compile":  true,
	})
	compileRes := callMCP(t, h, `{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"bigboi_upsert_resume_variant","arguments":`+string(upsertArgs)+`}}`)
	compileTxt := compileRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(compileTxt, `"fitsOnePage": true`) {
		t.Fatalf("expected fitsOnePage telemetry from upsert+compile, got %s", compileTxt)
	}

	// Explicit bigboi_compile_resume_pdf by variantId.
	compRes := callMCP(t, h, `{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"bigboi_compile_resume_pdf","arguments":{"variantId":"rv-mcp-doc"}}}`)
	compTxt := compRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(compTxt, `"sectionHeights"`) {
		t.Fatalf("expected sectionHeights telemetry from bigboi_compile_resume_pdf, got %s", compTxt)
	}

	// Backwards-compatible bigboi_render_resume_pdf alias.
	pdfRes := callMCP(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"bigboi_render_resume_pdf","arguments":{"company":"Anthropic","roleTitle":"Systems Engineer","job_description":"Go SQLite distributed systems"}}}`)
	pdfTxt := pdfRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var pdfOut struct {
		PageCount int    `json:"pageCount"`
		PDFPath   string `json:"pdfPath"`
		PaperSize string `json:"paperSize"`
	}
	if err := json.Unmarshal([]byte(pdfTxt), &pdfOut); err != nil {
		t.Fatalf("decode pdf tool output: %v raw=%s", err, pdfTxt)
	}
	if pdfOut.PageCount != 1 || pdfOut.PaperSize != "us-letter" {
		t.Fatalf("unexpected pdf output: %+v", pdfOut)
	}
	rawPDF, err := os.ReadFile(pdfOut.PDFPath)
	if err != nil || !bytes.HasPrefix(rawPDF, []byte("%PDF-")) {
		t.Fatalf("expected valid PDF at %s, err=%v", pdfOut.PDFPath, err)
	}

	// Event pipeline curation & rules MCP tools.
	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:         "evt-private-1",
		Kind:       "github.release",
		Source:     "example-user/secret-repo",
		Title:      "Private Release v1",
		Public:     false,
		RuleAction: model.EventRuleActionPrivateReview,
		Timestamp:  "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	evListRes := callMCP(t, h, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"bigboi_list_events","arguments":{"publicOnly":false}}}`)
	evListTxt := evListRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(evListTxt, "evt-private-1") {
		t.Fatalf("expected evt-private-1 in list_events, got %s", evListTxt)
	}

	curateRes := callMCP(t, h, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"bigboi_curate_event","arguments":{"id":"evt-private-1","action":"promote"}}}`)
	curateTxt := curateRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(curateTxt, `"public": true`) {
		t.Fatalf("expected promoted public event, got %s", curateTxt)
	}

	ruleUpsertRes := callMCP(t, h, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"bigboi_upsert_event_rule","arguments":{"id":"rule-rss-blog","name":"Publish RSS Blog","source":"rss","typePattern":"rss.*","action":"auto_public"}}}`)
	ruleUpsertTxt := ruleUpsertRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(ruleUpsertTxt, "rule-rss-blog") {
		t.Fatalf("unexpected upsert rule output: %s", ruleUpsertTxt)
	}

	ruleListRes := callMCP(t, h, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"bigboi_list_event_rules","arguments":{}}}`)
	ruleListTxt := ruleListRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(ruleListTxt, "Publish RSS Blog") {
		t.Fatalf("expected rule in list_event_rules, got %s", ruleListTxt)
	}

	ruleDelRes := callMCP(t, h, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"bigboi_delete_event_rule","arguments":{"id":"rule-rss-blog"}}}`)
	ruleDelTxt := ruleDelRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(ruleDelTxt, `"deleted": true`) {
		t.Fatalf("unexpected delete rule output: %s", ruleDelTxt)
	}

	mediaListRes := callMCP(t, h, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"bigboi_list_media","arguments":{"status":"consumed"}}}`)
	mediaListTxt := mediaListRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(mediaListTxt, "Andor") {
		t.Fatalf("expected seeded consumed media in bigboi_list_media, got %s", mediaListTxt)
	}

	// Delete draft post + Obsidian draft file via MCP.
	if err := os.MkdirAll(filepath.Join(tmpDir, "posts"), 0o755); err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(tmpDir, "posts", "mcp-delete-post.mdx")
	if err := os.WriteFile(draftPath, []byte("# Draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:             "post-mcp-del",
		Slug:           "mcp-delete-post",
		Title:          "MCP Delete Post",
		Body:           "hello",
		Source:         "obsidian",
		Status:         "draft",
		Published:      false,
		SourceFilePath: draftPath,
		UpdatedAt:      "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	postDelRes := callMCP(t, h, `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"bigboi_delete_post","arguments":{"idOrSlug":"post-mcp-del"}}}`)
	postDelTxt := postDelRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(postDelTxt, `"deleted": true`) {
		t.Fatalf("unexpected delete post output: %s", postDelTxt)
	}
	if gotPost, err := repo.GetPost(ctx, "post-mcp-del"); err != nil || gotPost != nil {
		t.Fatalf("expected deleted post gone, got %+v err=%v", gotPost, err)
	}
	if _, err := os.Stat(draftPath); !os.IsNotExist(err) {
		t.Fatalf("expected obsidian draft file removed, err=%v", err)
	}

	// Save and delete artifact via MCP.
	storedObj, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryUploads,
		Visibility:  "private",
		SHA256:      "deadbeef",
		Ext:         ".png",
		ContentType: "image/png",
		Data:        []byte("png"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-mcp-del",
		AssetKey:   "asset://art-mcp-del",
		Kind:       "image",
		Title:      "MCP Art",
		URL:        storedObj.PublicURL,
		FilePath:   storedObj.LocalPath,
		StorageKey: storedObj.StorageKey,
		Visibility: "private",
		CreatedAt:  "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	artDelRes := callMCP(t, h, `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"bigboi_delete_artifact","arguments":{"idOrAssetKey":"asset://art-mcp-del"}}}`)
	artDelTxt := artDelRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(artDelTxt, `"deleted": true`) {
		t.Fatalf("unexpected delete artifact output: %s", artDelTxt)
	}
	if gotArt, err := repo.GetArtifactByKey(ctx, "art-mcp-del"); err != nil || gotArt != nil {
		t.Fatalf("expected deleted artifact gone, got %+v err=%v", gotArt, err)
	}
	if _, err := os.Stat(storedObj.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected stored media file removed, err=%v", err)
	}

	// Save reference with URL normalization, deterministic auto-tagging, deduplication, and enrich tool.
	saveRefRes := callMCP(t, h, `{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"bigboi_save_reference","arguments":{"url":"https://go.dev/doc/effective_go?utm_source=rss","title":"Effective Go","source":"discord"}}}`)
	saveRefTxt := saveRefRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(saveRefTxt, `"dev.go"`) || !strings.Contains(saveRefTxt, `"source": "discord"`) {
		t.Fatalf("expected auto-tagged discord reference, got %s", saveRefTxt)
	}

	dupRefRes := callMCP(t, h, `{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"bigboi_save_reference","arguments":{"url":"https://go.dev/doc/effective_go","notes":"Must re-read"}}}`)
	dupRefTxt := dupRefRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(dupRefTxt, `"Must re-read"`) {
		t.Fatalf("expected merged note on duplicate URL save, got %s", dupRefTxt)
	}

	if _, err := repo.UpsertReference(ctx, model.Reference{
		ID:         "ref-mcp-untagged",
		URL:        "https://arxiv.org/abs/2501.00001",
		Title:      "Sample Paper",
		Source:     "studio",
		ReadState:  "unread",
		Visibility: "private",
		CreatedAt:  "2026-12-10T10:00:00Z",
		UpdatedAt:  "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	enrichRes := callMCP(t, h, `{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"bigboi_enrich_references","arguments":{"id":"ref-mcp-untagged"}}}`)
	enrichTxt := enrichRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(enrichTxt, `"updated": true`) || !strings.Contains(enrichTxt, `"paper.research"`) {
		t.Fatalf("expected bigboi_enrich_references to tag paper.research, got %s", enrichTxt)
	}
}

func TestMCPSecurityUnknownToolJSONContentTypeAndSharedArtifactDelete(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media"))
	h := Handler(Deps{
		Repo:         repo,
		MediaDir:     filepath.Join(tmpDir, "media"),
		MediaStore:   mediaStore,
		PublishMutex: &sync.Mutex{},
		PublishConfig: publish.Config{
			OutDir:   filepath.Join(tmpDir, "out"),
			CacheDir: filepath.Join(tmpDir, "cache"),
		},
	})

	// 1. Unknown tool with JSON special characters must return valid JSON.
	badName, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      99,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      `evil"tool","injected":true}`,
			"arguments": map[string]any{},
		},
	})
	res := callMCP(t, h, string(badName))
	contentTxt := res["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var parsedErr map[string]any
	if err := json.Unmarshal([]byte(contentTxt), &parsedErr); err != nil {
		t.Fatalf("expected valid JSON error from unknown tool, got %q err=%v", contentTxt, err)
	}
	if _, injected := parsedErr["injected"]; injected {
		t.Fatalf("JSON injection succeeded: %+v", parsedErr)
	}

	// 2. POST /mcp rejects non-JSON Content-Type with 415.
	reqBadCT := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	reqBadCT.Header.Set("Content-Type", "text/plain")
	recBadCT := httptest.NewRecorder()
	h.ServeHTTP(recBadCT, reqBadCT)
	if recBadCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain on POST /mcp, got %d", recBadCT.Code)
	}

	// 3. Shared-hash artifact deletion keeps blob while sibling still references it.
	storedObj, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryUploads,
		Visibility:  "private",
		SHA256:      "sharedhash123",
		Ext:         ".png",
		ContentType: "image/png",
		Data:        []byte("shared-png"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"art-shared-1", "art-shared-2"} {
		if _, err := repo.SaveArtifact(ctx, model.Artifact{
			ID:         id,
			AssetKey:   "asset://" + id,
			Kind:       "image",
			Title:      id,
			FilePath:   storedObj.LocalPath,
			StorageKey: storedObj.StorageKey,
			Visibility: "private",
			CreatedAt:  "2026-12-11T00:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
	}
	callMCP(t, h, `{"jsonrpc":"2.0","id":100,"method":"tools/call","params":{"name":"bigboi_delete_artifact","arguments":{"idOrAssetKey":"art-shared-1"}}}`)
	if _, err := os.Stat(storedObj.LocalPath); err != nil {
		t.Fatalf("expected shared blob preserved when art-shared-2 still references it, err=%v", err)
	}
	callMCP(t, h, `{"jsonrpc":"2.0","id":101,"method":"tools/call","params":{"name":"bigboi_delete_artifact","arguments":{"idOrAssetKey":"art-shared-2"}}}`)
	if _, err := os.Stat(storedObj.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected shared blob deleted once last reference removed, err=%v", err)
	}
}
