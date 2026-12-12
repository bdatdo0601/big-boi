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
			Description: "Full-text search across notes in the configured personal Obsidian vault.",
			InputSchema: objSchema(map[string]any{
				"query":  map[string]any{"type": "string", "description": "Search query keywords or phrase"},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 30},
				"detail": map[string]any{"type": "string", "enum": []string{"concise", "full"}, "description": "Response detail: concise (default) or full."},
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
		"bigboi_vault_delete":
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
			Query  string `json:"query"`
			Limit  int    `json:"limit"`
			Detail string `json:"detail"`
		}
		if err := json.Unmarshal(rawArgs, &in); err != nil || strings.TrimSpace(in.Query) == "" {
			return nil, errTextOut(`{"error":"query is required"}`), true
		}
		hits, err := deps.VaultManager.Search(ctx, in.Query, in.Limit)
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
	}

	return nil, toolOutput{}, false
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
