package integrations

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/mcpfmt"
)

// PullResponse matches Fleet's plugin_pull response contract.
type PullResponse struct {
	Cursor string                 `json:"cursor"`
	Events []ingest.FleetPullItem `json:"events"`
}

type mcpToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint,omitempty"`
	DestructiveHint bool `json:"destructiveHint,omitempty"`
}

type mcpToolDefinition struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	InputSchema map[string]any      `json:"inputSchema"`
	Annotations *mcpToolAnnotations `json:"annotations,omitempty"`
}

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func newMCPHTTPHandler(
	serverName string,
	tools []mcpToolDefinition,
	callFn func(ctx context.Context, name string, args json.RawMessage) (string, bool),
) http.Handler {
	return newDynamicMCPHTTPHandler(
		serverName,
		func(context.Context) []mcpToolDefinition { return tools },
		func(ctx context.Context, name string, args json.RawMessage) (any, *mcpRPCError) {
			res, isErr := callFn(ctx, name, args)
			return map[string]any{
				"content": []map[string]any{{"type": "text", "text": res}},
				"isError": isErr,
			}, nil
		},
	)
}

const maxMCPRequestBodyBytes = 32 << 20

func newDynamicMCPHTTPHandler(
	serverName string,
	listFn func(ctx context.Context) []mcpToolDefinition,
	callFn func(ctx context.Context, name string, args json.RawMessage) (any, *mcpRPCError),
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"name":      serverName,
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
			writeMCPJSON(w, http.StatusUnsupportedMediaType, mcpRPCResponse{
				JSONRPC: "2.0",
				Error:   &mcpRPCError{Code: -32700, Message: "Content-Type must be application/json"},
			})
			return
		}
		var req mcpRPCRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMCPRequestBodyBytes)).Decode(&req); err != nil {
			writeMCPJSON(w, http.StatusBadRequest, mcpRPCResponse{
				JSONRPC: "2.0",
				Error:   &mcpRPCError{Code: -32700, Message: "invalid JSON"},
			})
			return
		}
		if strings.HasPrefix(req.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		switch req.Method {
		case "initialize":
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities": map[string]any{
						"tools": map[string]any{},
					},
					"serverInfo": map[string]any{
						"name":    serverName,
						"version": "2.0.0",
					},
				},
			})
		case "ping":
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]any{},
			})
		case "tools/list":
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"tools": listFn(r.Context()),
				},
			})
		case "tools/call":
			var params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &params); err != nil {
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &mcpRPCError{Code: -32602, Message: "invalid tools/call params"},
				})
				return
			}
			res, rpcErr := callFn(r.Context(), params.Name, params.Arguments)
			if rpcErr != nil {
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   rpcErr,
				})
				return
			}
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  res,
			})
		default:
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32601, Message: "method not found: " + req.Method},
			})
		}
	})
}

func writeMCPJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func marshalMCPText(v any) (string, bool) {
	if compact, err := mcpfmt.MarshalCompact(v); err == nil {
		return compact, false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error(), true
	}
	return string(b), false
}

func readCompactResponseError(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, 4096))
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 300 {
		return msg[:300] + "..."
	}
	return msg
}

func defaultHTTPClient(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: 15 * time.Second}
}
