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

// DoorDashClient provides multi-account DoorDash API/MCP access, order pull events, and MCP serving.
type DoorDashClient struct {
	Store      *Store
	APIBaseURL string
	HTTPClient *http.Client
	nowFn      func() time.Time
}

// NewDoorDashClient constructs a DoorDashClient backed by store.
func NewDoorDashClient(store *Store, httpClient *http.Client) *DoorDashClient {
	return &DoorDashClient{
		Store:      store,
		APIBaseURL: defaultDoorDashAPIBaseURL,
		HTTPClient: httpClient,
		nowFn:      time.Now,
	}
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

// TestAccount verifies connectivity for the resolved DoorDash account.
func (c *DoorDashClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderDoorDash, accountID)
	if err != nil {
		return nil, err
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

// MCPHandler serves the Streamable HTTP MCP server for DoorDash (big-boi-doordash).
func (c *DoorDashClient) MCPHandler() http.Handler {
	return newMCPHTTPHandler("big-boi-doordash", doordashToolCatalog(), c.callMCPTool)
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
