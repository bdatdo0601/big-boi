package integrations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/ingest"
)

const defaultDoorDashAPIBaseURL = "https://api.doordash.com"

// DoorDashClient provides multi-account DoorDash API/MCP access, CLI sign-in, order pull events, and MCP serving.
type DoorDashClient struct {
	Store      *Store
	APIBaseURL string
	HTTPClient *http.Client
	ExecFn     DoorDashExecFn
	stdioProxy *doorDashStdioProxy
	nowFn      func() time.Time
}

// NewDoorDashClient constructs a DoorDashClient backed by store.
func NewDoorDashClient(store *Store, httpClient *http.Client) *DoorDashClient {
	return &DoorDashClient{
		Store:      store,
		APIBaseURL: defaultDoorDashAPIBaseURL,
		HTTPClient: httpClient,
		ExecFn:     defaultDoorDashExec,
		stdioProxy: &doorDashStdioProxy{},
		nowFn:      time.Now,
	}
}

func (c *DoorDashClient) execRunner() DoorDashExecFn {
	if c != nil && c.ExecFn != nil {
		return c.ExecFn
	}
	return defaultDoorDashExec
}

func (c *DoorDashClient) resolveBaseURL(acct Account) string {
	if u := strings.TrimSpace(acct.Metadata["api_base_url"]); u != "" {
		return strings.TrimRight(u, "/")
	}
	if u := strings.TrimSpace(acct.Metadata["mcp_url"]); u != "" {
		return strings.TrimRight(u, "/")
	}
	return strings.TrimRight(cmp.Or(strings.TrimSpace(c.APIBaseURL), defaultDoorDashAPIBaseURL), "/")
}

func (c *DoorDashClient) doDoorDashGET(ctx context.Context, acct Account, path string) ([]byte, error) {
	tok := strings.TrimSpace(acct.APIKey)
	base := c.resolveBaseURL(acct)
	if tok == "" && base == defaultDoorDashAPIBaseURL {
		return nil, fmt.Errorf("doordash account %q has no API token or endpoint configured", acct.ID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 400 {
			msg = msg[:400] + "..."
		}
		return nil, fmt.Errorf("doordash API returned HTTP %d: %s", resp.StatusCode, msg)
	}
	return raw, nil
}

// TestAccount verifies connectivity for the resolved DoorDash account (custom API, Keychain bridge, or dd-cli).
func (c *DoorDashClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	status := c.CLIStatus(ctx)
	if accountID == "keychain-bridge" && status.BridgeConnected {
		detail, err := execViaBridge(ctx, status.BridgeSocket, []string{"--json-output", "auth", "status"}, "")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":         true,
			"account":    "keychain-bridge",
			"authSource": "keychain-bridge",
			"detail":     detail,
		}, nil
	}

	acct, err := c.Store.Resolve(ProviderDoorDash, accountID)
	if err != nil {
		if status.BridgeConnected && accountID == "" {
			detail, bErr := execViaBridge(ctx, status.BridgeSocket, []string{"--json-output", "auth", "status"}, "")
			if bErr != nil {
				return nil, bErr
			}
			return map[string]any{
				"ok":         true,
				"account":    "keychain-bridge",
				"authSource": "keychain-bridge",
				"detail":     detail,
			}, nil
		}
		return nil, err
	}

	if strings.TrimSpace(acct.Metadata["api_base_url"]) != "" {
		orders, oErr := c.ListOrders(ctx, acct.ID)
		if oErr != nil {
			c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", oErr.Error())
			return nil, oErr
		}
		c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", "")
		return map[string]any{
			"ok":         true,
			"account":    acct.ID,
			"authSource": "api",
			"orderCount": len(orders),
		}, nil
	}

	if status.BridgeConnected {
		detail, bErr := execViaBridge(ctx, status.BridgeSocket, []string{"--json-output", "auth", "status"}, acct.APIKey)
		if bErr != nil {
			c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", bErr.Error())
			return nil, bErr
		}
		c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", "")
		return map[string]any{
			"ok":         true,
			"account":    acct.ID,
			"authSource": "keychain-bridge",
			"detail":     detail,
		}, nil
	}

	if status.CLIFound {
		var env []string
		if tok := strings.TrimSpace(acct.APIKey); tok != "" {
			env = append(env, "DD_CLI_ACCESS_TOKEN="+tok)
		}
		stdout, stderr, cliErr := c.execRunner()(ctx, status.CLIPath, []string{"--json-output", "auth", "status"}, env)
		if cliErr != nil {
			msg := cmp.Or(strings.TrimSpace(stderr), cliErr.Error())
			c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", msg)
			return nil, fmt.Errorf("dd-cli auth status failed: %s", msg)
		}
		var detail map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(stdout)), &detail) != nil {
			detail = map[string]any{"raw": strings.TrimSpace(stdout)}
		}
		c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", "")
		return map[string]any{
			"ok":         true,
			"account":    acct.ID,
			"authSource": "dd-cli",
			"detail":     detail,
		}, nil
	}

	orders, err := c.ListOrders(ctx, acct.ID)
	if err != nil {
		c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", err.Error())
		return nil, err
	}
	c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", "")
	return map[string]any{
		"ok":         true,
		"account":    acct.ID,
		"authSource": "api",
		"orderCount": len(orders),
	}, nil
}

// ListOrders returns active or recent orders for the resolved DoorDash account.
func (c *DoorDashClient) ListOrders(ctx context.Context, accountID string) ([]map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderDoorDash, accountID)
	if err != nil {
		return nil, err
	}
	raw, err := c.doDoorDashGET(ctx, acct, "/v2/orders")
	if err != nil {
		return nil, err
	}
	var obj struct {
		Orders []map[string]any `json:"orders"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Orders != nil {
		return obj.Orders, nil
	}
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

// GetOrderStatus fetches a specific DoorDash order status by ID.
func (c *DoorDashClient) GetOrderStatus(ctx context.Context, accountID, orderID string) (map[string]any, error) {
	if strings.TrimSpace(orderID) == "" {
		return nil, errors.New("orderId is required")
	}
	acct, err := c.Store.Resolve(ProviderDoorDash, accountID)
	if err != nil {
		return nil, err
	}
	raw, err := c.doDoorDashGET(ctx, acct, "/v2/orders/"+url.PathEscape(strings.TrimSpace(orderID)))
	if err != nil {
		return nil, err
	}
	var order map[string]any
	if err := json.Unmarshal(raw, &order); err != nil {
		return nil, err
	}
	return order, nil
}

// SearchStores searches DoorDash merchants matching query.
func (c *DoorDashClient) SearchStores(ctx context.Context, accountID, query string) ([]map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderDoorDash, accountID)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if strings.TrimSpace(query) != "" {
		q.Set("q", strings.TrimSpace(query))
	}
	raw, err := c.doDoorDashGET(ctx, acct, "/v2/stores?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var obj struct {
		Stores []map[string]any `json:"stores"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Stores != nil {
		return obj.Stores, nil
	}
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

// PullEvents returns DoorDash order updates across enabled DoorDash accounts.
func (c *DoorDashClient) PullEvents(ctx context.Context, cursor string) (PullResponse, error) {
	now := time.Now
	if c.nowFn != nil {
		now = c.nowFn
	}
	curTime := now().UTC().Format(time.RFC3339)
	out := PullResponse{
		Cursor: curTime,
		Events: []ingest.FleetPullItem{},
	}
	if c == nil || c.Store == nil {
		return out, nil
	}
	for _, acct := range c.Store.List(ProviderDoorDash) {
		if !acct.Enabled || (strings.TrimSpace(acct.APIKey) == "" && strings.TrimSpace(acct.Metadata["api_base_url"]) == "") {
			continue
		}
		orders, err := c.ListOrders(ctx, acct.ID)
		if err != nil {
			c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, "", err.Error())
			continue
		}
		for _, ord := range orders {
			orderID, _ := ord["id"].(string)
			status, _ := ord["status"].(string)
			storeName, _ := ord["storeName"].(string)
			updatedAt, _ := ord["updatedAt"].(string)
			if orderID == "" {
				continue
			}
			out.Events = append(out.Events, ingest.FleetPullItem{
				Type:       "bigboi.doordash.order.updated",
				EventType:  "bigboi.doordash.order.updated",
				DedupeKey:  fmt.Sprintf("doordash:%s:%s:%s", acct.ID, orderID, status),
				ExternalID: orderID,
				Source:     "doordash",
				Title:      fmt.Sprintf("DoorDash order %s (%s)", cmp.Or(storeName, orderID), cmp.Or(status, "updated")),
				Timestamp:  updatedAt,
				Payload: map[string]any{
					"account":   acct.ID,
					"orderId":   orderID,
					"status":    status,
					"storeName": storeName,
				},
			})
		}
		c.Store.UpdateSyncState(ProviderDoorDash, acct.ID, out.Cursor, "")
	}
	_ = cursor
	return out, nil
}

// MCPHandler serves the Streamable HTTP MCP server for DoorDash (big-boi-doordash),
// transparently fronting the local doordash-mcp wrapper when installed or falling back to REST tools.
func (c *DoorDashClient) MCPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrapperPath := c.resolveMCPWrapperEntry()
		if wrapperPath == "" {
			newMCPHTTPHandler("big-boi-doordash", doordashToolCatalog(), c.callMCPTool).ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet {
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"name":      "big-boi-doordash",
				"version":   "2.0.0",
				"transport": "streamable-http",
				"wrapper":   wrapperPath,
			})
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req mcpRPCRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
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
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "big-boi-doordash", "version": "2.0.0"},
				},
			})
		case "ping":
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}})
		case "tools/list":
			rawRes, err := c.stdioProxy.call(wrapperPath, c.wrapperEnv(), "tools/list", map[string]any{})
			if err != nil {
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result:  map[string]any{"tools": doordashToolCatalog()},
				})
				return
			}
			var decoded struct {
				Tools []mcpToolDefinition `json:"tools"`
			}
			if json.Unmarshal(rawRes, &decoded) != nil {
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(rawRes)})
				return
			}
			hasListAcct := false
			for _, t := range decoded.Tools {
				if t.Name == "doordash_list_accounts" {
					hasListAcct = true
					break
				}
			}
			if !hasListAcct {
				decoded.Tools = append([]mcpToolDefinition{doordashToolCatalog()[0]}, decoded.Tools...)
			}
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: decoded})
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &params); err != nil {
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &mcpRPCError{Code: -32602, Message: "invalid tools/call params"},
				})
				return
			}
			if params.Name == "doordash_list_accounts" {
				txt, isErr := marshalMCPText(map[string]any{
					"accounts":  c.Store.ListPublic(ProviderDoorDash),
					"cliStatus": c.CLIStatus(r.Context()),
				})
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"content": []map[string]any{{"type": "text", "text": txt}},
						"isError": isErr,
					},
				})
				return
			}
			rawRes, err := c.stdioProxy.call(wrapperPath, c.wrapperEnv(), "tools/call", params)
			if err != nil {
				writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"content": []map[string]any{{"type": "text", "text": err.Error()}},
						"isError": true,
					},
				})
				return
			}
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(rawRes)})
		default:
			writeMCPJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32601, Message: "method not found: " + req.Method},
			})
		}
	})
}

func (c *DoorDashClient) wrapperEnv() []string {
	var env []string
	if cliPath := c.resolveDDCLIBin(); cliPath != "" {
		env = append(env, "DD_CLI_BIN="+cliPath)
	}
	if sock := c.resolveBridgeSocket(); sock != "" {
		env = append(env, "DD_CLI_BRIDGE_SOCKET="+sock)
	}
	if tokFile := c.resolveTokenFile(); tokFile != "" {
		env = append(env, "DD_CLI_TOKEN_FILE="+tokFile)
	}
	if c != nil && c.Store != nil {
		if fleetURL := strings.TrimSpace(c.Store.Defaults().FleetAPIURL); fleetURL != "" {
			env = append(env, "FLEET_API_URL="+fleetURL)
		}
		if acct, err := c.Store.Resolve(ProviderDoorDash, ""); err == nil && strings.TrimSpace(acct.APIKey) != "" {
			env = append(env, "DD_CLI_ACCESS_TOKEN="+acct.APIKey)
		}
	}
	env = append(env, "DOORDASH_ORDER_MODE=submit")
	return env
}

func doordashToolCatalog() []mcpToolDefinition {
	acctProp := map[string]any{"type": "string", "description": "Optional doordash account id (defaults to default enabled account)"}
	return []mcpToolDefinition{
		{
			Name:        "doordash_list_accounts",
			Description: "List configured DoorDash accounts with labels, enabled flags, and default indicator.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "doordash_list_orders",
			Description: "List active or recent DoorDash orders for a connected account.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": acctProp,
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "doordash_order_status",
			Description: "Get current delivery status of a specific DoorDash order.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"orderId"},
				"properties": map[string]any{
					"account": acctProp,
					"orderId": map[string]any{"type": "string"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "doordash_search_stores",
			Description: "Search DoorDash stores/restaurants.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": acctProp,
					"query":   map[string]any{"type": "string"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
	}
}

func (c *DoorDashClient) callMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	switch name {
	case "doordash_list_accounts":
		return marshalMCPText(map[string]any{"accounts": c.Store.ListPublic(ProviderDoorDash)})
	case "doordash_list_orders":
		var a struct {
			Account string `json:"account"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		orders, err := c.ListOrders(ctx, a.Account)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"orders": orders})
	case "doordash_order_status":
		var a struct {
			Account string `json:"account"`
			OrderID string `json:"orderId"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		order, err := c.GetOrderStatus(ctx, a.Account, a.OrderID)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(order)
	case "doordash_search_stores":
		var a struct {
			Account string `json:"account"`
			Query   string `json:"query"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		stores, err := c.SearchStores(ctx, a.Account, a.Query)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"stores": stores})
	default:
		return "unknown tool: " + name, true
	}
}
