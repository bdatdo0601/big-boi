package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestMCPCompactResponsesAndProjections(t *testing.T) {
	t.Parallel()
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

	_, vm, _ := setupVaultMCP(t, []string{"Inbox"}, false)

	h := Handler(Deps{
		Repo:         repo,
		VaultManager: vm,
	})

	call := func(id int, name string, args map[string]any) (string, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": args},
		})
		res := callMCP(t, h, string(b))
		result := res["result"].(map[string]any)
		if isErr, _ := result["isError"].(bool); isErr {
			t.Fatalf("tool %s error: %+v", name, result)
		}
		txt := result["content"].([]any)[0].(map[string]any)["text"].(string)
		if strings.Contains(txt, "\n  ") {
			t.Fatalf("expected non-indented output for %s, got %q", name, txt)
		}
		sc, _ := result["structuredContent"].(map[string]any)
		return txt, sc
	}

	// 1. Upsert post returns compact ack without echoing body; list_posts concise omits body; detail="full" includes body.
	upPostTxt, _ := call(1, "bigboi_upsert_post", map[string]any{
		"id":    "post-compact-1",
		"title": "Compact Post",
		"body":  "SECRET_LONG_BODY_MARKER",
	})
	if strings.Contains(upPostTxt, "SECRET_LONG_BODY_MARKER") || !strings.Contains(upPostTxt, `"bodyBytes":23`) {
		t.Fatalf("expected compact ack without body echo, got %q", upPostTxt)
	}

	listPostsTxt, listPostsSC := call(2, "bigboi_list_posts", map[string]any{})
	if strings.Contains(listPostsTxt, "SECRET_LONG_BODY_MARKER") || !strings.Contains(listPostsTxt, "post-compact-1 | ") {
		t.Fatalf("expected concise list_posts text without body, got %q", listPostsTxt)
	}
	if listPostsSC == nil || len(listPostsSC["posts"].([]any)) == 0 {
		t.Fatalf("expected structuredContent on concise list_posts, got %+v", listPostsSC)
	}
	fullPostsTxt, _ := call(3, "bigboi_list_posts", map[string]any{"detail": "full"})
	if !strings.Contains(fullPostsTxt, "SECRET_LONG_BODY_MARKER") {
		t.Fatalf("expected detail=full list_posts to include body, got %q", fullPostsTxt)
	}

	// 2. Upsert resume variant returns compact ack without document echo; list_resume_variants concise omits document/JD.
	upVarTxt, _ := call(4, "bigboi_upsert_resume_variant", map[string]any{
		"id":              "rv-compact-1",
		"name":            "Compact Variant",
		"job_description": "SECRET_LONG_JD_MARKER",
		"prompt":          "SECRET_PROMPT_MARKER",
	})
	if strings.Contains(upVarTxt, "SECRET_LONG_JD_MARKER") || !strings.Contains(upVarTxt, `"hasDocument":false`) {
		t.Fatalf("expected compact variant ack without JD/prompt echo, got %q", upVarTxt)
	}

	listVarsTxt, listVarsSC := call(5, "bigboi_list_resume_variants", map[string]any{})
	if strings.Contains(listVarsTxt, "SECRET_LONG_JD_MARKER") || !strings.Contains(listVarsTxt, "rv-compact-1 | Compact Variant") {
		t.Fatalf("expected concise list_resume_variants text, got %q", listVarsTxt)
	}
	if listVarsSC == nil || len(listVarsSC["variants"].([]any)) == 0 {
		t.Fatalf("expected structuredContent on concise list_resume_variants, got %+v", listVarsSC)
	}
	fullVarsTxt, _ := call(6, "bigboi_list_resume_variants", map[string]any{"detail": "full"})
	if !strings.Contains(fullVarsTxt, "SECRET_LONG_JD_MARKER") {
		t.Fatalf("expected detail=full list_resume_variants to include JD, got %q", fullVarsTxt)
	}

	// 3. list_references defaults to limit=25 and omits notes/description in concise mode.
	for i := range 30 {
		if _, err := repo.UpsertReference(ctx, model.Reference{
			ID:          fmt.Sprintf("ref-compact-%02d", i),
			Title:       fmt.Sprintf("Ref %02d", i),
			Notes:       "SECRET_REF_NOTES",
			Description: "SECRET_REF_DESC",
			Source:      "studio",
			ReadState:   "unread",
			Visibility:  "private",
			CreatedAt:   "2026-12-12T10:00:00Z",
			UpdatedAt:   "2026-12-12T10:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
	}
	listRefsTxt, listRefsSC := call(7, "bigboi_list_references", map[string]any{})
	if !strings.HasPrefix(listRefsTxt, "references=25/") || strings.Contains(listRefsTxt, "SECRET_REF_NOTES") {
		t.Fatalf("expected concise default limit=25 without notes, got %q", listRefsTxt)
	}
	if len(listRefsSC["references"].([]any)) != 25 {
		t.Fatalf("expected 25 references in structuredContent, got %d", len(listRefsSC["references"].([]any)))
	}
	fullRefsTxt, _ := call(8, "bigboi_list_references", map[string]any{"limit": 5, "detail": "full"})
	if !strings.Contains(fullRefsTxt, "SECRET_REF_NOTES") {
		t.Fatalf("expected detail=full list_references to include notes, got %q", fullRefsTxt)
	}

	// 4. get_portfolio supports detail=summary and section=work.
	portSumTxt, _ := call(9, "bigboi_get_portfolio", map[string]any{"detail": "summary"})
	if !strings.Contains(portSumTxt, `"counts":`) || !strings.Contains(portSumTxt, `"evidenceCount":`) {
		t.Fatalf("expected portfolio summary counts, got %q", portSumTxt)
	}
	portWorkTxt, _ := call(10, "bigboi_get_portfolio", map[string]any{"section": "work"})
	if !strings.Contains(portWorkTxt, `"section":"work"`) || strings.Contains(portWorkTxt, `"education":`) {
		t.Fatalf("expected only work section, got %q", portWorkTxt)
	}

	// 5. vault_list and vault_search emit concise lines + structuredContent.
	vListTxt, vListSC := call(11, "bigboi_vault_list", map[string]any{})
	if !strings.HasPrefix(vListTxt, "entries=") || !strings.Contains(vListTxt, "Projects/plan.md") {
		t.Fatalf("expected concise vault_list text, got %q", vListTxt)
	}
	if vListSC == nil || len(vListSC["entries"].([]any)) == 0 {
		t.Fatalf("expected structuredContent on vault_list, got %+v", vListSC)
	}
	vSearchTxt, vSearchSC := call(12, "bigboi_vault_search", map[string]any{"query": "Secret Plan"})
	if !strings.HasPrefix(vSearchTxt, "hits=") || !strings.Contains(vSearchTxt, "Projects/plan.md") {
		t.Fatalf("expected concise vault_search text, got %q", vSearchTxt)
	}
	if vSearchSC == nil || len(vSearchSC["hits"].([]any)) == 0 {
		t.Fatalf("expected structuredContent on vault_search, got %+v", vSearchSC)
	}
}
