package mcp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/vault"
)

const elicitationTTL = 10 * time.Minute

type vaultElicitationPayload struct {
	Tool          string `json:"tool"`
	Path          string `json:"path"`
	PayloadSHA256 string `json:"payloadSha256"`
	Exp           int64  `json:"exp"`
}

func vaultToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "bigboi_vault_search",
			Description: "Full-text (and optional hybrid vector) search across notes in the configured personal Obsidian vault.",
			InputSchema: objSchema(map[string]any{
				"query":       map[string]any{"type": "string", "description": "Search query keywords or phrase"},
				"path_prefix": map[string]any{"type": "string", "description": "Optional vault-relative folder prefix (e.g. Auto/People or Personal)"},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 30},
				"detail":      map[string]any{"type": "string", "enum": []string{"concise", "full"}, "description": "Response detail: concise (default) or full."},
			}, "query"),
			Annotations: &toolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "bigboi_vault_read",
			Description: "Read a note or text file from the personal Obsidian vault by relative path.",
			InputSchema: objSchema(map[string]any{
				"path":      map[string]any{"type": "string", "description": "Vault-relative path (e.g. Inbox/idea.md)"},
				"max_bytes": map[string]any{"type": "integer", "minimum": 1, "maximum": 1048576},
			}, "path"),
			Annotations: &toolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "bigboi_vault_list",
			Description: "List notes and files inside the personal Obsidian vault, optionally under a relative folder prefix.",
			InputSchema: objSchema(map[string]any{
				"prefix": map[string]any{"type": "string", "description": "Optional vault-relative folder prefix"},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
				"detail": map[string]any{"type": "string", "enum": []string{"concise", "full"}, "description": "Response detail: concise (default) or full."},
			}),
			Annotations: &toolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "bigboi_vault_write",
			Description: "Create or overwrite a note inside the personal Obsidian vault. Writes outside autoWriteDirs require interactive user approval.",
			InputSchema: objSchema(map[string]any{
				"path":    map[string]any{"type": "string", "description": "Vault-relative path (e.g. Inbox/scratch.md)"},
				"content": map[string]any{"type": "string", "description": "Full UTF-8 file content to write"},
			}, "path", "content"),
			Annotations: &toolAnnotations{DestructiveHint: true},
		},
		{
			Name:        "bigboi_vault_append",
			Description: "Append text to an existing (or new) note in the personal Obsidian vault. Appends outside autoWriteDirs require interactive user approval.",
			InputSchema: objSchema(map[string]any{
				"path":    map[string]any{"type": "string", "description": "Vault-relative path (e.g. Inbox/daily.md)"},
				"content": map[string]any{"type": "string", "description": "Text content to append"},
			}, "path", "content"),
			Annotations: &toolAnnotations{DestructiveHint: true},
		},
		{
			Name:        "bigboi_vault_delete",
			Description: "Delete a note inside the personal Obsidian vault. Deletes outside autoWriteDirs require interactive user approval.",
			InputSchema: objSchema(map[string]any{
				"path": map[string]any{"type": "string", "description": "Vault-relative file path to delete"},
			}, "path"),
			Annotations: &toolAnnotations{DestructiveHint: true},
		},
		{
			Name:        "bigboi_vault_move",
			Description: "Atomically move or rename a note inside the personal Obsidian vault and update its search index. Moves touching paths outside autoWriteDirs require interactive user approval.",
			InputSchema: objSchema(map[string]any{
				"source_path":      map[string]any{"type": "string", "description": "Current vault-relative path (e.g. Inbox/note.md)"},
				"destination_path": map[string]any{"type": "string", "description": "Target vault-relative path (e.g. Personal/Notes/note.md)"},
				"overwrite":        map[string]any{"type": "boolean", "description": "Optional overwrite if destination exists (default false)"},
			}, "source_path", "destination_path"),
			Annotations: &toolAnnotations{DestructiveHint: true},
		},
		{
			Name:        "bigboi_inbox_list_triage",
			Description: "List pending, escalated, and recent Inbox triage runs along with Jev routing intent, confidence, reason, and proposed targets.",
			InputSchema: objSchema(map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"all", "pending_review", "escalated", "applied", "undone", "dismissed", "resolved_externally", "error"}},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"detail": map[string]any{"type": "string", "enum": []string{"concise", "full"}, "description": "Response detail: concise (default) or full."},
			}),
			Annotations: &toolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "bigboi_inbox_resolve",
			Description: "Apply a pending Inbox triage proposal, undo an applied auto-file, or dismiss an Inbox triage item.",
			InputSchema: objSchema(map[string]any{
				"id":     map[string]any{"type": "string", "description": "Triage run ID"},
				"action": map[string]any{"type": "string", "enum": []string{"apply", "undo", "dismiss"}},
			}, "id", "action"),
			Annotations: &toolAnnotations{DestructiveHint: true},
		},
		{
			Name:        "bigboi_inbox_execute_plan",
			Description: "Autonomously execute an undoable multi-operation Obsidian vault plan (create_note, append_lines, append_section) for a triaged Inbox note and archive the source. Requires no interactive approval because every operation is jailed and undoable.",
			InputSchema: objSchema(map[string]any{
				"run_id":  map[string]any{"type": "string", "description": "Triage run ID"},
				"summary": map[string]any{"type": "string", "description": "Short summary of what was organized"},
				"operations": map[string]any{
					"type":        "array",
					"description": "Ordered vault operations to execute cleanly and undoably",
					"items": objSchema(map[string]any{
						"op":          map[string]any{"type": "string", "enum": []string{"create_note", "append_lines", "append_section"}},
						"target_path": map[string]any{"type": "string", "description": "Vault-relative target path"},
						"content":     map[string]any{"type": "string", "description": "Full note markdown or lines to insert"},
						"heading":     map[string]any{"type": "string", "description": "Markdown heading line for append_section (e.g. ## Tasks)"},
						"overwrite":   map[string]any{"type": "boolean", "description": "Allow overwriting an existing note on create_note"},
					}, "op", "target_path", "content"),
				},
			}, "run_id", "summary", "operations"),
			Annotations: &toolAnnotations{DestructiveHint: false},
		},
		{
			Name:        "bigboi_inbox_complete",
			Description: "Close out an interactive Inbox triage escalation after user discussion or external actions (for example Google Calendar), optionally applying final vault notes and archiving the source Inbox note.",
			InputSchema: objSchema(map[string]any{
				"run_id":  map[string]any{"type": "string", "description": "Triage run ID"},
				"summary": map[string]any{"type": "string", "description": "Short summary of the final outcome"},
				"operations": map[string]any{
					"type":        "array",
					"description": "Optional vault operations to run before archiving the Inbox source",
					"items": objSchema(map[string]any{
						"op":          map[string]any{"type": "string", "enum": []string{"create_note", "append_lines", "append_section"}},
						"target_path": map[string]any{"type": "string", "description": "Vault-relative target path"},
						"content":     map[string]any{"type": "string", "description": "Full note markdown or lines to insert"},
						"heading":     map[string]any{"type": "string", "description": "Markdown heading line for append_section"},
						"overwrite":   map[string]any{"type": "boolean"},
					}, "op", "target_path", "content"),
				},
				"external_outputs": map[string]any{
					"type":        "array",
					"description": "External actions taken (for example calendar_event, task)",
					"items": objSchema(map[string]any{
						"kind":    map[string]any{"type": "string"},
						"summary": map[string]any{"type": "string"},
						"ref":     map[string]any{"type": "string"},
					}, "kind", "summary"),
				},
			}, "run_id", "summary"),
			Annotations: &toolAnnotations{DestructiveHint: false},
		},
		{
			Name:        "bigboi_vault_people_list",
			Description: "List resolved contacts in the second-brain identity graph along with channels, note paths, and last contact timestamps.",
			InputSchema: objSchema(map[string]any{
				"query": map[string]any{"type": "string", "description": "Optional filter by name, company, email, phone, or handle"},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
			}),
			Annotations: &toolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "bigboi_vault_signals_flush",
			Description: "Flush buffered Fleet event signals through Jev gating and write Auto/Daily and Auto/People updates immediately.",
			InputSchema: objSchema(map[string]any{}),
			Annotations: &toolAnnotations{DestructiveHint: false},
		},
		{
			Name:        "bigboi_vault_signals_undo",
			Description: "Undo an applied second-brain signal run and revert its Auto/ note mutations.",
			InputSchema: objSchema(map[string]any{
				"id": map[string]any{"type": "string", "description": "Signal run ID"},
			}, "id"),
			Annotations: &toolAnnotations{DestructiveHint: true},
		},
	}
}

func callVaultTool(
	ctx context.Context,
	deps Deps,
	name string,
	rawArgs json.RawMessage,
	requestState string,
	inputResponses map[string]json.RawMessage,
) (rawResult any, out toolOutput, handled bool) {
	switch name {
	case "bigboi_vault_search",
		"bigboi_vault_read",
		"bigboi_vault_list",
		"bigboi_vault_write",
		"bigboi_vault_append",
		"bigboi_vault_delete",
		"bigboi_vault_move",
		"bigboi_inbox_list_triage",
		"bigboi_inbox_resolve",
		"bigboi_inbox_execute_plan",
		"bigboi_inbox_complete",
		"bigboi_vault_people_list",
		"bigboi_vault_signals_flush",
		"bigboi_vault_signals_undo":
	default:
		return nil, toolOutput{}, false
	}

	if deps.VaultManager == nil {
		return nil, errTextOut(`{"error":"personal vault manager is not configured"}`), true
	}
	if len(rawArgs) == 0 {
		rawArgs = []byte("{}")
	}

	switch name {
	case "bigboi_vault_search":
		var in struct {
			Query      string `json:"query"`
			PathPrefix string `json:"path_prefix"`
			Limit      int    `json:"limit"`
			Detail     string `json:"detail"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Query) == "" {
			return nil, errTextOut(`{"error":"query is required"}`), true
		}
		hits, err := deps.VaultManager.SearchWithOptions(ctx, in.Query, in.Limit, vault.SearchOptions{
			PathPrefix: in.PathPrefix,
		})
		if err != nil {
			return nil, errOut(err), true
		}
		text, structured := formatVaultSearchResult(hits, in.Detail)
		return nil, toolOutput{Text: text, Structured: structured}, true

	case "bigboi_vault_read":
		var in struct {
			Path     string `json:"path"`
			MaxBytes int    `json:"max_bytes"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Path) == "" {
			return nil, errTextOut(`{"error":"path is required"}`), true
		}
		normRel, content, truncated, err := deps.VaultManager.ReadFile(in.Path, in.MaxBytes)
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(map[string]any{
			"path":      normRel,
			"content":   content,
			"truncated": truncated,
		}), true

	case "bigboi_vault_list":
		var in struct {
			Prefix string `json:"prefix"`
			Limit  int    `json:"limit"`
			Detail string `json:"detail"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return nil, errOut(err), true
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 100
		}
		if limit > 500 {
			limit = 500
		}
		entries, err := deps.VaultManager.ListFiles(in.Prefix, limit)
		if err != nil {
			return nil, errOut(err), true
		}
		text, structured := formatVaultListResult(entries, in.Detail)
		return nil, toolOutput{Text: text, Structured: structured}, true

	case "bigboi_vault_write", "bigboi_vault_append":
		var in struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Path) == "" {
			return nil, errTextOut(`{"error":"path is required"}`), true
		}
		eff := deps.VaultManager.EffectiveConfig()
		if !eff.Enabled || eff.VaultDir == "" {
			return nil, errOut(vault.ErrVaultNotConfigured), true
		}
		normRel, err := vault.NormalizeRelPath(in.Path)
		if err != nil {
			return nil, errOut(err), true
		}
		if eff.ReadOnly {
			return nil, errOut(vault.ErrVaultReadOnly), true
		}
		if !vault.IsAutoWritable(normRel, eff.AutoWriteDirs) {
			challenge, verr := checkOrIssueVaultElicitation(deps.ElicitationSecret, name, normRel, in.Content, requestState, inputResponses)
			if verr != nil {
				return nil, errOut(verr), true
			}
			if challenge != nil {
				return challenge, toolOutput{}, true
			}
		}
		var savedPath string
		if name == "bigboi_vault_append" {
			savedPath, err = deps.VaultManager.AppendFile(ctx, normRel, in.Content)
		} else {
			savedPath, err = deps.VaultManager.WriteFile(ctx, normRel, in.Content)
		}
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(map[string]string{
			"path":   savedPath,
			"status": "saved",
		}), true

	case "bigboi_vault_delete":
		var in struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Path) == "" {
			return nil, errTextOut(`{"error":"path is required"}`), true
		}
		eff := deps.VaultManager.EffectiveConfig()
		if !eff.Enabled || eff.VaultDir == "" {
			return nil, errOut(vault.ErrVaultNotConfigured), true
		}
		normRel, err := vault.NormalizeRelPath(in.Path)
		if err != nil {
			return nil, errOut(err), true
		}
		if eff.ReadOnly {
			return nil, errOut(vault.ErrVaultReadOnly), true
		}
		if !vault.IsAutoWritable(normRel, eff.AutoWriteDirs) {
			challenge, verr := checkOrIssueVaultElicitation(deps.ElicitationSecret, name, normRel, "", requestState, inputResponses)
			if verr != nil {
				return nil, errOut(verr), true
			}
			if challenge != nil {
				return challenge, toolOutput{}, true
			}
		}
		deletedPath, err := deps.VaultManager.DeleteFile(ctx, normRel)
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(map[string]string{
			"path":   deletedPath,
			"status": "deleted",
		}), true

	case "bigboi_vault_move":
		var in struct {
			SourcePath      string `json:"source_path"`
			DestinationPath string `json:"destination_path"`
			Overwrite       bool   `json:"overwrite"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.SourcePath) == "" || strings.TrimSpace(in.DestinationPath) == "" {
			return nil, errTextOut(`{"error":"source_path and destination_path are required"}`), true
		}
		eff := deps.VaultManager.EffectiveConfig()
		if !eff.Enabled || eff.VaultDir == "" {
			return nil, errOut(vault.ErrVaultNotConfigured), true
		}
		normSrc, err := vault.NormalizeRelPath(in.SourcePath)
		if err != nil {
			return nil, errOut(err), true
		}
		normDst, err := vault.NormalizeRelPath(in.DestinationPath)
		if err != nil {
			return nil, errOut(err), true
		}
		if eff.ReadOnly {
			return nil, errOut(vault.ErrVaultReadOnly), true
		}
		if !vault.IsAutoWritable(normSrc, eff.AutoWriteDirs) || !vault.IsAutoWritable(normDst, eff.AutoWriteDirs) {
			moveTarget := normSrc + " -> " + normDst
			challenge, verr := checkOrIssueVaultElicitation(deps.ElicitationSecret, name, moveTarget, fmt.Sprintf("overwrite=%t", in.Overwrite), requestState, inputResponses)
			if verr != nil {
				return nil, errOut(verr), true
			}
			if challenge != nil {
				return challenge, toolOutput{}, true
			}
		}
		movedSrc, movedDst, err := deps.VaultManager.MoveFile(ctx, normSrc, normDst, in.Overwrite)
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(map[string]string{
			"sourcePath":      movedSrc,
			"destinationPath": movedDst,
			"status":          "moved",
		}), true

	case "bigboi_inbox_list_triage":
		if deps.InboxTriager == nil {
			return nil, errTextOut(`{"error":"inbox triager is not configured"}`), true
		}
		var in struct {
			Status string `json:"status"`
			Limit  int    `json:"limit"`
			Detail string `json:"detail"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return nil, errOut(err), true
		}
		runs, queuedCount, err := deps.InboxTriager.ListRuns(ctx, in.Status, in.Limit)
		if err != nil {
			return nil, errOut(err), true
		}
		text, structured := formatInboxTriageResult(runs, queuedCount, in.Detail)
		return nil, toolOutput{Text: text, Structured: structured}, true

	case "bigboi_inbox_resolve":
		if deps.InboxTriager == nil {
			return nil, errTextOut(`{"error":"inbox triager is not configured"}`), true
		}
		var in struct {
			ID     string `json:"id"`
			Action string `json:"action"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.ID) == "" || strings.TrimSpace(in.Action) == "" {
			return nil, errTextOut(`{"error":"id and action are required"}`), true
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		eff := deps.VaultManager.EffectiveConfig()
		switch action {
		case "apply":
			if eff.ReadOnly {
				return nil, errOut(vault.ErrVaultReadOnly), true
			}
			run, gErr := deps.InboxTriager.GetRun(ctx, in.ID)
			if gErr != nil {
				return nil, errOut(gErr), true
			}
			if (run.TargetMode == vault.TargetModeCreateFile || run.TargetMode == vault.TargetModeAppendLines) &&
				run.TargetPath != "" &&
				!vault.IsAutoWritable(run.TargetPath, eff.AutoWriteDirs) {
				challenge, verr := checkOrIssueVaultElicitation(deps.ElicitationSecret, name, run.TargetPath, run.ID, requestState, inputResponses)
				if verr != nil {
					return nil, errOut(verr), true
				}
				if challenge != nil {
					return challenge, toolOutput{}, true
				}
			}
			updated, err := deps.InboxTriager.ApplyRun(ctx, in.ID)
			if err != nil {
				return nil, errOut(err), true
			}
			return nil, jsonOut(updated), true
		case "undo":
			if eff.ReadOnly {
				return nil, errOut(vault.ErrVaultReadOnly), true
			}
			updated, err := deps.InboxTriager.UndoRun(ctx, in.ID)
			if err != nil {
				return nil, errOut(err), true
			}
			return nil, jsonOut(updated), true
		case "dismiss":
			updated, err := deps.InboxTriager.DismissRun(ctx, in.ID)
			if err != nil {
				return nil, errOut(err), true
			}
			return nil, jsonOut(updated), true
		default:
			return nil, errTextOut(`{"error":"action must be apply, undo, or dismiss"}`), true
		}
	case "bigboi_inbox_execute_plan", "bigboi_inbox_complete":
		if deps.InboxTriager == nil {
			return nil, errTextOut(`{"error":"inbox triager is not configured"}`), true
		}
		eff := deps.VaultManager.EffectiveConfig()
		if eff.ReadOnly {
			return nil, errOut(vault.ErrVaultReadOnly), true
		}
		req, pErr := parseInboxPlanArgs(rawArgs)
		if pErr != nil {
			return nil, errTextOut(fmt.Sprintf(`{"error":%q}`, pErr.Error())), true
		}
		var (
			updated vault.TriageRun
			err     error
		)
		if name == "bigboi_inbox_execute_plan" {
			updated, err = deps.InboxTriager.ExecutePlan(ctx, req)
		} else {
			updated, err = deps.InboxTriager.CompleteRun(ctx, req)
		}
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(updated), true

	case "bigboi_vault_people_list":
		if deps.SignalPipeline == nil {
			return nil, jsonOut(map[string]any{"people": []vault.PersonRecord{}}), true
		}
		var in struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &in)
		people, err := deps.SignalPipeline.ListPeople(ctx, in.Query, in.Limit)
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(map[string]any{"people": people}), true

	case "bigboi_vault_signals_flush":
		if deps.SignalPipeline == nil {
			return nil, errTextOut(`{"error":"signal pipeline is not configured"}`), true
		}
		runs, err := deps.SignalPipeline.FlushNow(ctx)
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(map[string]any{"runs": runs, "processed": len(runs)}), true

	case "bigboi_vault_signals_undo":
		if deps.SignalPipeline == nil {
			return nil, errTextOut(`{"error":"signal pipeline is not configured"}`), true
		}
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.ID) == "" {
			return nil, errTextOut(`{"error":"id is required"}`), true
		}
		run, err := deps.SignalPipeline.UndoRun(ctx, in.ID)
		if err != nil {
			return nil, errOut(err), true
		}
		return nil, jsonOut(run), true
	}

	return nil, toolOutput{}, false
}

func parseInboxPlanArgs(rawArgs json.RawMessage) (vault.InboxPlanRequest, error) {
	var in struct {
		RunID      string `json:"run_id"`
		Summary    string `json:"summary"`
		Operations []struct {
			Op         string `json:"op"`
			TargetPath string `json:"target_path"`
			Content    string `json:"content"`
			Heading    string `json:"heading"`
			Overwrite  bool   `json:"overwrite"`
		} `json:"operations"`
		ExternalOutputs []struct {
			Kind    string `json:"kind"`
			Summary string `json:"summary"`
			Ref     string `json:"ref"`
		} `json:"external_outputs"`
	}
	if err := json.Unmarshal(rawArgs, &in); err != nil {
		return vault.InboxPlanRequest{}, err
	}
	if strings.TrimSpace(in.RunID) == "" {
		return vault.InboxPlanRequest{}, errors.New("run_id is required")
	}
	ops := make([]vault.InboxPlanOperation, 0, len(in.Operations))
	for _, op := range in.Operations {
		ops = append(ops, vault.InboxPlanOperation{
			Op:         op.Op,
			TargetPath: op.TargetPath,
			Content:    op.Content,
			Heading:    op.Heading,
			Overwrite:  op.Overwrite,
		})
	}
	exts := make([]vault.InboxExternalOutput, 0, len(in.ExternalOutputs))
	for _, ext := range in.ExternalOutputs {
		exts = append(exts, vault.InboxExternalOutput{
			Kind:    ext.Kind,
			Summary: ext.Summary,
			Ref:     ext.Ref,
		})
	}
	return vault.InboxPlanRequest{
		RunID:           strings.TrimSpace(in.RunID),
		Summary:         strings.TrimSpace(in.Summary),
		Operations:      ops,
		ExternalOutputs: exts,
	}, nil
}

func checkOrIssueVaultElicitation(
	secret []byte,
	toolName string,
	normRel string,
	content string,
	requestState string,
	inputResponses map[string]json.RawMessage,
) (map[string]any, error) {
	return checkOrIssueVaultElicitationAt(secret, toolName, normRel, content, requestState, inputResponses, time.Now())
}

func checkOrIssueVaultElicitationAt(
	secret []byte,
	toolName string,
	normRel string,
	content string,
	requestState string,
	inputResponses map[string]json.RawMessage,
	now time.Time,
) (map[string]any, error) {
	digest := vaultPayloadDigest(toolName, normRel, content)
	trimmedState := strings.TrimSpace(requestState)

	if trimmedState == "" && len(inputResponses) == 0 {
		state, err := signVaultElicitationState(secret, vaultElicitationPayload{
			Tool:          toolName,
			Path:          normRel,
			PayloadSHA256: digest,
			Exp:           now.Add(elicitationTTL).Unix(),
		})
		if err != nil {
			return nil, err
		}
		return buildVaultElicitationChallenge(toolName, normRel, state), nil
	}
	if trimmedState == "" || len(inputResponses) == 0 {
		return nil, errors.New("both requestState and inputResponses are required to complete vault approval")
	}

	payload, err := verifyVaultElicitationState(secret, trimmedState, now)
	if err != nil {
		return nil, err
	}
	if payload.Tool != toolName || payload.Path != normRel || payload.PayloadSHA256 != digest {
		return nil, errors.New("approval requestState does not match tool, path, or payload")
	}

	rawChoice, ok := inputResponses["approval_choice"]
	if !ok {
		return nil, errors.New("missing approval_choice in inputResponses")
	}
	var choice struct {
		Action  string `json:"action"`
		Content struct {
			ApprovalChoice string `json:"approval_choice"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rawChoice, &choice); err != nil {
		return nil, fmt.Errorf("invalid approval_choice response: %w", err)
	}
	if choice.Action != "accept" || choice.Content.ApprovalChoice != "ALLOW_ONCE" {
		return nil, fmt.Errorf("vault mutation rejected (action=%q, choice=%q)", choice.Action, choice.Content.ApprovalChoice)
	}
	return nil, nil
}

func buildVaultElicitationChallenge(toolName, normRel, state string) map[string]any {
	return map[string]any{
		"resultType":   "input_required",
		"requestState": state,
		"inputRequests": map[string]any{
			"approval_choice": map[string]any{
				"method": "elicitation/create",
				"params": map[string]any{
					"mode":    "form",
					"message": fmt.Sprintf("Approve %s on protected note %s (outside autoWriteDirs)?", toolName, normRel),
					"requestedSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"approval_choice": map[string]any{
								"type":      "string",
								"title":     "Confirm protected personal vault change",
								"enum":      []string{"ALLOW_ONCE", "DENY_ONCE"},
								"enumNames": []string{"Allow once", "Deny"},
							},
						},
						"required": []string{"approval_choice"},
					},
				},
			},
		},
	}
}

func vaultPayloadDigest(toolName, normRel, content string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(toolName))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(normRel))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(content))
	return hex.EncodeToString(h.Sum(nil))
}

func signVaultElicitationState(secret []byte, payload vaultElicitationPayload) (string, error) {
	if len(secret) == 0 {
		return "", errors.New("elicitation secret is not initialized")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(encoded))
	sig := hex.EncodeToString(mac.Sum(nil))
	return encoded + "." + sig, nil
}

func verifyVaultElicitationState(secret []byte, token string, now time.Time) (vaultElicitationPayload, error) {
	var zero vaultElicitationPayload
	if len(secret) == 0 {
		return zero, errors.New("elicitation secret is not initialized")
	}
	dot := strings.IndexByte(token, '.')
	if dot <= 0 || dot >= len(token)-1 {
		return zero, errors.New("malformed requestState token")
	}
	encoded := token[:dot]
	sigHex := token[dot+1:]
	sig, err := hex.DecodeString(sigHex)
	if err != nil {
		return zero, errors.New("invalid requestState signature encoding")
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(encoded))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return zero, errors.New("requestState HMAC signature mismatch")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return zero, errors.New("invalid requestState payload encoding")
	}
	var payload vaultElicitationPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return zero, errors.New("invalid requestState payload JSON")
	}
	if now.Unix() > payload.Exp {
		return zero, errors.New("approval requestState expired")
	}
	return payload, nil
}
