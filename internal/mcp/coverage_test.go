package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func callMCPTool(t *testing.T, h http.Handler, id int, name string, args any) (string, bool) {
	t.Helper()
	argsJSON, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": json.RawMessage(argsJSON),
		},
	}
	bodyBytes, _ := json.Marshal(payload)
	res := callMCP(t, h, string(bodyBytes))
	resultMap, ok := res["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected result map for %s, got %+v", name, res)
	}
	contentSlice, ok := resultMap["content"].([]any)
	if !ok || len(contentSlice) == 0 {
		t.Fatalf("expected content slice for %s, got %+v", name, resultMap)
	}
	text := contentSlice[0].(map[string]any)["text"].(string)
	isErr, _ := resultMap["isError"].(bool)
	return text, isErr
}

func TestMCPProtocolMethodsAndUninitializedErrors(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	h := Handler(Deps{Repo: repo})

	// GET /mcp returns server metadata
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if recGet.Code != http.StatusOK || !strings.Contains(recGet.Body.String(), `"streamable-http"`) {
		t.Fatalf("GET /mcp failed: %d %s", recGet.Code, recGet.Body.String())
	}

	// PUT /mcp -> 405
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, "/mcp", nil))
	if recPut.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on PUT /mcp, got %d", recPut.Code)
	}

	// Invalid JSON body -> 400
	reqBad := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{bad"))
	reqBad.Header.Set("Content-Type", "application/json")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid JSON, got %d", recBad.Code)
	}

	// Notification -> 202
	reqNotif := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	reqNotif.Header.Set("Content-Type", "application/json")
	recNotif := httptest.NewRecorder()
	h.ServeHTTP(recNotif, reqNotif)
	if recNotif.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on notification, got %d", recNotif.Code)
	}

	// ping
	pingRes := callMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if pingRes["result"] == nil {
		t.Fatalf("expected ping result, got %+v", pingRes)
	}

	// unknown method -> -32601
	unkRes := callMCP(t, h, `{"jsonrpc":"2.0","id":2,"method":"unknown/method"}`)
	errObj, ok := unkRes["error"].(map[string]any)
	if !ok || int(errObj["code"].(float64)) != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", unkRes)
	}

	// tools/call with invalid params -> -32602
	badParams := callMCP(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":"not-an-object"}`)
	errObj2, ok := badParams["error"].(map[string]any)
	if !ok || int(errObj2["code"].(float64)) != -32602 {
		t.Fatalf("expected -32602 for invalid tools/call params, got %+v", badParams)
	}

	// Uninitialized portfolio error branches
	if txt, isErr := callMCPTool(t, h, 4, "bigboi_get_portfolio", map[string]any{}); isErr || !strings.Contains(txt, `"portfolio":null`) {
		t.Fatalf("expected null portfolio message, got isErr=%v txt=%s", isErr, txt)
	}
	if _, isErr := callMCPTool(t, h, 5, "bigboi_seed_resume_document", map[string]any{}); !isErr {
		t.Fatalf("expected error from bigboi_seed_resume_document without portfolio")
	}
	if _, isErr := callMCPTool(t, h, 6, "bigboi_compile_resume_pdf", map[string]any{}); !isErr {
		t.Fatalf("expected error from bigboi_compile_resume_pdf without portfolio or document")
	}
	if _, isErr := callMCPTool(t, h, 7, "bigboi_upsert_portfolio", map[string]any{
		"appendEvidence": map[string]any{
			"targetType": "work",
			"targetId":   "w1",
			"evidence":   map[string]any{"title": "E1"},
		},
	}); !isErr {
		t.Fatalf("expected error appending evidence without portfolio")
	}
}

func TestMCPAllRemainingToolsAndErrorPaths(t *testing.T) {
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
	var events []string
	h := Handler(Deps{
		Repo:             repo,
		ObsidianPostsDir: filepath.Join(tmpDir, "posts"),
		MediaDir:         filepath.Join(tmpDir, "media"),
		MediaStore:       mediaStore,
		TypstRunner:      resume.NewCLITypstRunner("typst"),
		PublishConfig: publish.Config{
			OutDir:   filepath.Join(tmpDir, "out"),
			CacheDir: filepath.Join(tmpDir, "cache"),
		},
		OnStudioEvent: func(eventType, _ string) {
			events = append(events, eventType)
		},
	})

	// 1. Posts: upsert, list, get, search, delete + errors
	if _, isErr := callMCPTool(t, h, 10, "bigboi_search", map[string]any{"query": "  "}); !isErr {
		t.Fatalf("expected error on empty bigboi_search query")
	}
	if _, isErr := callMCPTool(t, h, 11, "bigboi_get_post", map[string]any{}); !isErr {
		t.Fatalf("expected error on missing idOrSlug")
	}
	if _, isErr := callMCPTool(t, h, 12, "bigboi_get_post", map[string]any{"idOrSlug": "does-not-exist"}); !isErr {
		t.Fatalf("expected error on missing post")
	}
	if _, isErr := callMCPTool(t, h, 13, "bigboi_upsert_post", map[string]any{"title": "  "}); !isErr {
		t.Fatalf("expected error on empty post title")
	}

	upsertPostTxt, isErr := callMCPTool(t, h, 14, "bigboi_upsert_post", map[string]any{
		"id":        "post-mcp-1",
		"title":     "MCP Coverage Post",
		"summary":   "Testing MCP post lifecycle",
		"body":      "UniqueSearchToken42 content body",
		"published": true,
	})
	if isErr || !strings.Contains(upsertPostTxt, "post-mcp-1") {
		t.Fatalf("bigboi_upsert_post failed: isErr=%v %s", isErr, upsertPostTxt)
	}
	if listTxt, isErr := callMCPTool(t, h, 15, "bigboi_list_posts", map[string]any{"publishedOnly": true}); isErr || !strings.Contains(listTxt, "post-mcp-1") {
		t.Fatalf("bigboi_list_posts failed: isErr=%v %s", isErr, listTxt)
	}
	if getTxt, isErr := callMCPTool(t, h, 16, "bigboi_get_post", map[string]any{"idOrSlug": "post-mcp-1"}); isErr || !strings.Contains(getTxt, "MCP Coverage Post") {
		t.Fatalf("bigboi_get_post failed: isErr=%v %s", isErr, getTxt)
	}
	if searchTxt, isErr := callMCPTool(t, h, 17, "bigboi_search", map[string]any{"query": "UniqueSearchToken42", "limit": 5}); isErr || !strings.Contains(searchTxt, "MCP Coverage Post") {
		t.Fatalf("bigboi_search failed: isErr=%v %s", isErr, searchTxt)
	}
	if _, isErr := callMCPTool(t, h, 18, "bigboi_delete_post", map[string]any{"idOrSlug": "missing"}); !isErr {
		t.Fatalf("expected error deleting missing post")
	}
	if delTxt, isErr := callMCPTool(t, h, 19, "bigboi_delete_post", map[string]any{"idOrSlug": "post-mcp-1"}); isErr || !strings.Contains(delTxt, `"deleted":true`) {
		t.Fatalf("bigboi_delete_post failed: isErr=%v %s", isErr, delTxt)
	}

	// 2. Artifact delete error branches
	if _, isErr := callMCPTool(t, h, 20, "bigboi_delete_artifact", map[string]any{}); !isErr {
		t.Fatalf("expected error on empty idOrAssetKey")
	}
	if _, isErr := callMCPTool(t, h, 21, "bigboi_delete_artifact", map[string]any{"idOrAssetKey": "missing"}); !isErr {
		t.Fatalf("expected error on missing artifact")
	}

	// 3. References: save, list, enrich by ID & batch + error branches
	saveRefTxt, isErr := callMCPTool(t, h, 22, "bigboi_save_reference", map[string]any{
		"title":      "Sample Note Ref",
		"notes":      "Reference body",
		"tags":       []string{"architecture"},
		"visibility": "public",
	})
	if isErr {
		t.Fatalf("bigboi_save_reference failed: %s", saveRefTxt)
	}
	var savedRef model.Reference
	if err := json.Unmarshal([]byte(saveRefTxt), &savedRef); err != nil {
		t.Fatal(err)
	}
	if listRefsTxt, isErr := callMCPTool(t, h, 23, "bigboi_list_references", map[string]any{"visibility": "public"}); isErr || !strings.Contains(listRefsTxt, savedRef.ID) {
		t.Fatalf("bigboi_list_references failed: isErr=%v %s", isErr, listRefsTxt)
	}
	if _, isErr := callMCPTool(t, h, 24, "bigboi_enrich_references", map[string]any{"id": "missing"}); !isErr {
		t.Fatalf("expected error enriching missing reference")
	}
	if enrichOneTxt, isErr := callMCPTool(t, h, 25, "bigboi_enrich_references", map[string]any{"id": savedRef.ID}); isErr || !strings.Contains(enrichOneTxt, savedRef.ID) {
		t.Fatalf("bigboi_enrich_references by id failed: isErr=%v %s", isErr, enrichOneTxt)
	}
	if _, isErr := callMCPTool(t, h, 26, "bigboi_enrich_references", map[string]any{"untaggedOnly": true}); isErr {
		t.Fatalf("bigboi_enrich_references batch failed unexpectedly")
	}

	// 4. Portfolio: get, upsert full JSON + appendEvidence + error branches
	getPortTxt, isErr := callMCPTool(t, h, 27, "bigboi_get_portfolio", map[string]any{})
	if isErr || !strings.Contains(getPortTxt, `"portfolio"`) {
		t.Fatalf("bigboi_get_portfolio failed: isErr=%v %s", isErr, getPortTxt)
	}
	var portResp struct {
		Portfolio model.MasterPortfolio `json:"portfolio"`
	}
	if err := json.Unmarshal([]byte(getPortTxt), &portResp); err != nil {
		t.Fatal(err)
	}
	portResp.Portfolio.Basic.Name = "Sample User"
	portResp.Portfolio.Basic.Email = "user@example.com"
	if len(portResp.Portfolio.Work) == 0 {
		portResp.Portfolio.Work = []model.WorkEntry{{ID: "work-sample", Company: "Example Corp", Position: "Engineer"}}
	}
	if len(portResp.Portfolio.Projects) == 0 {
		portResp.Portfolio.Projects = []model.ProjectEntry{{ID: "proj-sample", Name: "Sample Project"}}
	}
	portBytes, _ := json.Marshal(portResp.Portfolio)
	if upTxt, isErr := callMCPTool(t, h, 28, "bigboi_upsert_portfolio", map[string]any{"portfolioJson": string(portBytes)}); isErr || !strings.Contains(upTxt, `"updated":true`) {
		t.Fatalf("bigboi_upsert_portfolio json failed: isErr=%v %s", isErr, upTxt)
	}
	if appTxt, isErr := callMCPTool(t, h, 29, "bigboi_upsert_portfolio", map[string]any{
		"appendEvidence": map[string]any{
			"targetType": "work",
			"targetId":   portResp.Portfolio.Work[0].ID,
			"evidence":   map[string]any{"id": "ev-sample-1", "title": "Sample Brag", "summary": "Delivered measurable impact."},
		},
	}); isErr || !strings.Contains(appTxt, `"updated":true`) {
		t.Fatalf("bigboi_upsert_portfolio appendEvidence failed: isErr=%v %s", isErr, appTxt)
	}
	if _, isErr := callMCPTool(t, h, 30, "bigboi_upsert_portfolio", map[string]any{}); !isErr {
		t.Fatalf("expected error when neither portfolioJson nor appendEvidence provided")
	}

	// 5. Resumes: list, upsert (without compile), render alias + not found
	if _, isErr := callMCPTool(t, h, 31, "bigboi_upsert_resume_variant", map[string]any{
		"id":         "rv-mcp-draft",
		"name":       "MCP Draft Variant",
		"visibility": "private",
	}); isErr {
		t.Fatalf("bigboi_upsert_resume_variant failed")
	}
	if listVarsTxt, isErr := callMCPTool(t, h, 32, "bigboi_list_resume_variants", map[string]any{}); isErr || !strings.Contains(listVarsTxt, "rv-mcp-draft") {
		t.Fatalf("bigboi_list_resume_variants failed: isErr=%v %s", isErr, listVarsTxt)
	}
	if _, isErr := callMCPTool(t, h, 33, "bigboi_render_resume_pdf", map[string]any{"variantId": "missing"}); !isErr {
		t.Fatalf("expected error for missing variantId")
	}
	if renderTxt, isErr := callMCPTool(t, h, 34, "bigboi_render_resume_pdf", map[string]any{"variantId": "rv-mcp-draft"}); isErr || !strings.Contains(renderTxt, `"pageCount"`) {
		t.Fatalf("bigboi_render_resume_pdf failed: isErr=%v %s", isErr, renderTxt)
	}

	// 6. Events & Event Rules: list, curate (promote/demote/update/delete), rules CRUD
	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-mcp-1",
		Kind:      "github.push",
		Source:    "github",
		Title:     "Sample Commit",
		Public:    false,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if evListTxt, isErr := callMCPTool(t, h, 35, "bigboi_list_events", map[string]any{"publicOnly": false}); isErr || !strings.Contains(evListTxt, "evt-mcp-1") {
		t.Fatalf("bigboi_list_events failed: isErr=%v %s", isErr, evListTxt)
	}
	if _, isErr := callMCPTool(t, h, 36, "bigboi_curate_event", map[string]any{}); !isErr {
		t.Fatalf("expected error on empty curate id")
	}
	if _, isErr := callMCPTool(t, h, 37, "bigboi_curate_event", map[string]any{"id": "missing", "action": "promote"}); !isErr {
		t.Fatalf("expected error on missing curate event")
	}
	if curTxt, isErr := callMCPTool(t, h, 38, "bigboi_curate_event", map[string]any{
		"id":      "evt-mcp-1",
		"action":  "promote",
		"title":   "Updated Sample Commit",
		"summary": "Summary",
		"kind":    "code",
		"tags":    []string{"go"},
	}); isErr || !strings.Contains(curTxt, `"public":true`) {
		t.Fatalf("bigboi_curate_event promote failed: isErr=%v %s", isErr, curTxt)
	}
	if delEvTxt, isErr := callMCPTool(t, h, 39, "bigboi_curate_event", map[string]any{"id": "evt-mcp-1", "action": "delete"}); isErr || !strings.Contains(delEvTxt, `"deleted":true`) {
		t.Fatalf("bigboi_curate_event delete failed: isErr=%v %s", isErr, delEvTxt)
	}

	if _, isErr := callMCPTool(t, h, 40, "bigboi_upsert_event_rule", map[string]any{
		"name":   "Bad Rule",
		"action": "invalid_action",
	}); !isErr {
		t.Fatalf("expected validation error for invalid event rule action")
	}
	if ruleTxt, isErr := callMCPTool(t, h, 41, "bigboi_upsert_event_rule", map[string]any{
		"id":     "rule-mcp-1",
		"name":   "Allow Sample",
		"source": "github",
		"action": "auto_public",
	}); isErr || !strings.Contains(ruleTxt, "rule-mcp-1") {
		t.Fatalf("bigboi_upsert_event_rule failed: isErr=%v %s", isErr, ruleTxt)
	}
	if rulesListTxt, isErr := callMCPTool(t, h, 42, "bigboi_list_event_rules", map[string]any{}); isErr || !strings.Contains(rulesListTxt, "rule-mcp-1") {
		t.Fatalf("bigboi_list_event_rules failed: isErr=%v %s", isErr, rulesListTxt)
	}
	if _, isErr := callMCPTool(t, h, 43, "bigboi_delete_event_rule", map[string]any{}); !isErr {
		t.Fatalf("expected error on missing rule id")
	}
	if delRuleTxt, isErr := callMCPTool(t, h, 44, "bigboi_delete_event_rule", map[string]any{"id": "rule-mcp-1"}); isErr || !strings.Contains(delRuleTxt, `"deleted":true`) {
		t.Fatalf("bigboi_delete_event_rule failed: isErr=%v %s", isErr, delRuleTxt)
	}

	// 7. Media list with filters
	if _, err := repo.UpsertMediaReview(ctx, model.MediaReview{
		ID:        "med-mcp-1",
		Slug:      "sample-book",
		Title:     "Sample Book",
		MediaType: "book",
		Status:    "consumed",
		Consumed:  true,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if medTxt, isErr := callMCPTool(t, h, 45, "bigboi_list_media", map[string]any{"status": "consumed", "mediaType": "book"}); isErr || !strings.Contains(medTxt, "Sample Book") {
		t.Fatalf("bigboi_list_media failed: isErr=%v %s", isErr, medTxt)
	}
	if medMissTxt, isErr := callMCPTool(t, h, 46, "bigboi_list_media", map[string]any{"status": "queued"}); isErr || strings.Contains(medMissTxt, "Sample Book") {
		t.Fatalf("expected Sample Book filtered out by status=queued, got isErr=%v %s", isErr, medMissTxt)
	}

	if len(events) == 0 {
		t.Fatalf("expected studio events to be emitted")
	}
}

type spyMCPFleetEmitter struct {
	events []publish.FleetEventEnvelope
}

func (s *spyMCPFleetEmitter) Emit(_ context.Context, evt publish.FleetEventEnvelope) error {
	s.events = append(s.events, evt)
	return nil
}

func TestMCPUpsertPortfolioEmitsFleetEvent(t *testing.T) {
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
	mp, _, err := repo.GetPortfolio(ctx)
	if err != nil || mp == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	mp.Basic.Name = "Sample User"
	mp.Basic.Email = "user@example.com"
	portBytes, err := json.Marshal(mp)
	if err != nil {
		t.Fatal(err)
	}
	emitter := &spyMCPFleetEmitter{}

	h := Handler(Deps{
		Repo:         repo,
		FleetEmitter: emitter,
	})

	txt, isErr := callMCPTool(t, h, 1, "bigboi_upsert_portfolio", map[string]any{"portfolioJson": string(portBytes)})
	if isErr || !strings.Contains(txt, `"updated":true`) {
		t.Fatalf("bigboi_upsert_portfolio failed: isErr=%v %s", isErr, txt)
	}
	if len(emitter.events) != 1 || emitter.events[0].Type != "bigboi.portfolio.updated" || !strings.HasPrefix(emitter.events[0].DedupeKey, "portfolio:") {
		t.Fatalf("expected bigboi.portfolio.updated emission from MCP upsert, got %+v", emitter.events)
	}
}
