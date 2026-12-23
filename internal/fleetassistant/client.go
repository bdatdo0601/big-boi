// Package fleetassistant provides an HTTP and SSE client for Fleet's /v1/assistant endpoints.
package fleetassistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/fleethttp"
)

const defaultPollInterval = 750 * time.Millisecond

// Channel describes a Fleet Assistant conversation channel.
type Channel struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Model          string `json:"model"`
	AttentionCount int    `json:"attention_count,omitempty"`
}

// Message represents a Fleet Assistant user or assistant message.
type Message struct {
	ID        int64  `json:"id"`
	ChannelID string `json:"channel_id"`
	TopicID   string `json:"topic_id,omitempty"`
	ReplyToID int64  `json:"reply_to_id,omitempty"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	Model     string `json:"model,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// ActiveRun describes an in-flight Fleet Assistant run.
type ActiveRun struct {
	RunID     string `json:"run_id,omitempty"`
	EventID   int64  `json:"event_id"`
	ChannelID string `json:"channel_id"`
	TopicID   string `json:"topic_id,omitempty"`
	Phase     string `json:"phase,omitempty"`
	ToolName  string `json:"tool_name,omitempty"`
	Round     int    `json:"round,omitempty"`
	MaxRounds int    `json:"max_rounds,omitempty"`
}

// MessagesResponse holds the response from GET /v1/assistant/messages.
type MessagesResponse struct {
	Channel     string      `json:"channel"`
	TopicID     string      `json:"topic_id"`
	Messages    []Message   `json:"messages"`
	ActiveRun   *ActiveRun  `json:"active_run,omitempty"`
	ActiveRuns  []ActiveRun `json:"active_runs,omitempty"`
	QueuedCount int         `json:"queued_count"`
}

// ClientContext passes caller UI context into Fleet Assistant.
type ClientContext struct {
	Device   string `json:"device,omitempty"`
	Plugin   string `json:"plugin,omitempty"`
	View     string `json:"view,omitempty"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
	EntityID string `json:"entity_id,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

// PostMessageRequest submits a prompt to Fleet Assistant.
type PostMessageRequest struct {
	Channel       string         `json:"channel"`
	Content       string         `json:"content"`
	Model         string         `json:"model,omitempty"`
	TopicID       string         `json:"topic_id,omitempty"`
	ForceNewTopic bool           `json:"force_new_topic,omitempty"`
	AutoApprove   bool           `json:"auto_approve,omitempty"`
	ClientContext *ClientContext `json:"client_context,omitempty"`
}

// PostMessageResponse holds the response from POST /v1/assistant/messages.
type PostMessageResponse struct {
	Message Message `json:"message"`
	Event   struct {
		ID int64 `json:"id"`
	} `json:"event"`
}

// Client calls Fleet Assistant's HTTP and SSE APIs over the local or Nebula mesh endpoint.
type Client struct {
	baseURL      string
	adminToken   string
	tokenFile    string
	HTTPClient   *http.Client
	StreamClient *http.Client
	PollInterval time.Duration
}

// NewClient constructs a Fleet Assistant client targeting fleetAPIURL.
func NewClient(fleetAPIURL, adminToken string) *Client {
	base := strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/")
	if base == "" {
		base = "http://127.0.0.1:7443"
	}
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	return &Client{
		baseURL:      base,
		adminToken:   strings.TrimSpace(adminToken),
		tokenFile:    tokenFile,
		HTTPClient:   &http.Client{Timeout: 30 * time.Second},
		StreamClient: &http.Client{Timeout: 0},
		PollInterval: defaultPollInterval,
	}
}

func (c *Client) resolveAdminToken() string {
	if c.adminToken != "" {
		return c.adminToken
	}
	if env := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN")); env != "" {
		return env
	}
	if c.tokenFile != "" {
		if raw, err := os.ReadFile(c.tokenFile); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok
			}
		}
	}
	return ""
}

func (c *Client) applyHeaders(req *http.Request, hasJSONBody bool) {
	if hasJSONBody {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok := c.resolveAdminToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, c.tokenFile)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) streamClient() *http.Client {
	if c.StreamClient != nil {
		return c.StreamClient
	}
	return &http.Client{Timeout: 0}
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	c.applyHeaders(req, reqBody != nil)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeFleetError(resp.StatusCode, respBytes)
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode fleet assistant response: %w", err)
		}
	}
	return nil
}

func decodeFleetError(status int, body []byte) error {
	var errResp struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &errResp)
	msg := strings.TrimSpace(errResp.Error)
	if msg == "" {
		msg = strings.TrimSpace(errResp.Message)
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}
	return fmt.Errorf("fleet assistant HTTP %d: %s", status, msg)
}

// ListChannels fetches all configured Fleet Assistant channels.
func (c *Client) ListChannels(ctx context.Context) ([]Channel, error) {
	var out struct {
		Channels []Channel `json:"channels"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/assistant/channels", nil, &out); err != nil {
		return nil, err
	}
	if out.Channels == nil {
		out.Channels = []Channel{}
	}
	return out.Channels, nil
}

// EnsureChannel creates or updates a Fleet Assistant channel idempotently.
func (c *Client) EnsureChannel(ctx context.Context, id, title, description string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errors.New("channel id is required")
	}
	payload := map[string]string{
		"id":          cleanID,
		"title":       title,
		"description": description,
	}
	return c.doJSON(ctx, http.MethodPost, "/v1/assistant/channels", payload, nil)
}

// GetMessages retrieves messages and active run state for a channel and optional topic.
func (c *Client) GetMessages(ctx context.Context, channel, topicID string, limit int) (*MessagesResponse, error) {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "general"
	}
	q := url.Values{}
	q.Set("channel", ch)
	if tid := strings.TrimSpace(topicID); tid != "" {
		q.Set("topic_id", tid)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out MessagesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/assistant/messages?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if out.Messages == nil {
		out.Messages = []Message{}
	}
	if out.ActiveRuns == nil {
		out.ActiveRuns = []ActiveRun{}
	}
	return &out, nil
}

// PostMessage submits a message to Fleet Assistant and returns the queued message + event ID.
func (c *Client) PostMessage(ctx context.Context, req PostMessageRequest) (*PostMessageResponse, error) {
	if strings.TrimSpace(req.Channel) == "" {
		req.Channel = "general"
	}
	var out PostMessageResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/assistant/messages", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CancelRun cancels an active run in a Fleet Assistant channel/topic.
func (c *Client) CancelRun(ctx context.Context, channel, topicID string, clearQueued bool) error {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "general"
	}
	payload := map[string]any{
		"topic_id":     strings.TrimSpace(topicID),
		"clear_queued": clearQueued,
	}
	return c.doJSON(ctx, http.MethodPost, "/v1/assistant/channels/"+url.PathEscape(ch)+"/cancel", payload, nil)
}

// AskAndWait sends a prompt to Fleet Assistant and polls until the assistant completes its reply.
func (c *Client) AskAndWait(ctx context.Context, req PostMessageRequest) (string, string, error) {
	ch := strings.TrimSpace(req.Channel)
	if ch == "" {
		ch = "general"
	}
	req.Channel = ch
	if ch != "general" {
		if err := c.EnsureChannel(ctx, ch, "#"+ch, "Big Boi resume tailoring workspace"); err != nil {
			return "", "", err
		}
	}

	posted, err := c.PostMessage(ctx, req)
	if err != nil {
		return "", "", err
	}
	sentID := posted.Message.ID
	topicID := strings.TrimSpace(posted.Message.TopicID)
	if topicID == "" {
		topicID = strings.TrimSpace(req.TopicID)
	}

	pollInterval := c.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		res, gErr := c.GetMessages(ctx, ch, topicID, 50)
		if gErr == nil && res != nil {
			if reply, ok := completedReply(res, sentID, topicID); ok {
				return reply, topicID, nil
			}
		}

		select {
		case <-ctx.Done():
			cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = c.CancelRun(cancelCtx, ch, topicID, true)
			cancel()
			return "", topicID, ctx.Err()
		case <-ticker.C:
		}
	}
}

func completedReply(res *MessagesResponse, sentID int64, topicID string) (string, bool) {
	if isRunActive(res, topicID) {
		return "", false
	}
	var bestID int64
	var bestContent string
	for _, msg := range res.Messages {
		if msg.Role != "assistant" || msg.ID <= sentID || strings.TrimSpace(msg.Content) == "" {
			continue
		}
		if topicID != "" && msg.TopicID != "" && msg.TopicID != topicID {
			continue
		}
		if msg.ID > bestID {
			bestID = msg.ID
			bestContent = msg.Content
		}
	}
	if bestID > 0 {
		return bestContent, true
	}
	return "", false
}

func isRunActive(res *MessagesResponse, topicID string) bool {
	if topicID != "" {
		for _, run := range res.ActiveRuns {
			if run.TopicID == topicID {
				return true
			}
		}
		if res.ActiveRun != nil && res.ActiveRun.TopicID == topicID {
			return true
		}
		return false
	}
	return res.ActiveRun != nil || len(res.ActiveRuns) > 0
}

// ProxyJSON forwards an authenticated JSON HTTP request to Fleet and returns the raw status and body.
func (c *Client) ProxyJSON(ctx context.Context, method, reqPath string, body []byte) (int, []byte, error) {
	var bodyReader io.Reader
	hasBody := len(body) > 0
	if hasBody {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+reqPath, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	c.applyHeaders(req, hasBody)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBytes, nil
}

// MCPStatus mirrors Fleet's GET /v1/assistant/mcp status entry.
type MCPStatus struct {
	Name            string   `json:"name"`
	Transport       string   `json:"transport,omitempty"`
	LoadMode        string   `json:"load_mode,omitempty"`
	Enabled         bool     `json:"enabled"`
	Connected       bool     `json:"connected,omitempty"`
	Dormant         bool     `json:"dormant,omitempty"`
	Status          string   `json:"status,omitempty"`
	ToolCount       int      `json:"tool_count"`
	Tools           []string `json:"tools,omitempty"`
	Error           string   `json:"error,omitempty"`
	OAuthEnabled    bool     `json:"oauth_enabled,omitempty"`
	OAuthAuthorized bool     `json:"oauth_authorized,omitempty"`
}

// SkillSummary mirrors Fleet's GET /v1/assistant/skills skill entry.
type SkillSummary struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Source      string   `json:"source,omitempty"`
	PluginName  string   `json:"plugin_name,omitempty"`
	MCPServers  []string `json:"mcp_servers,omitempty"`
	Exposure    string   `json:"exposure,omitempty"`
}

// ListMCPStatuses fetches live MCP server statuses from Fleet (/v1/assistant/mcp).
func (c *Client) ListMCPStatuses(ctx context.Context) ([]MCPStatus, error) {
	var out struct {
		Statuses []MCPStatus `json:"statuses"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/assistant/mcp", nil, &out); err != nil {
		return nil, err
	}
	return out.Statuses, nil
}

// ListSkills fetches registered skills from Fleet (/v1/assistant/skills).
func (c *Client) ListSkills(ctx context.Context) ([]SkillSummary, error) {
	var out struct {
		Skills []SkillSummary `json:"skills"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/assistant/skills", nil, &out); err != nil {
		return nil, err
	}
	return out.Skills, nil
}

// AssistantStatus fetches Fleet's GET /v1/assistant/status diagnostic snapshot.
func (c *Client) AssistantStatus(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/v1/assistant/status", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// TriggerPullSource triggers a named assistant pull source immediately on Fleet.
func (c *Client) TriggerPullSource(ctx context.Context, name string) (map[string]any, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return nil, errors.New("pull source name is required")
	}
	var out map[string]any
	reqPath := "/v1/assistant/pull-sources/" + url.PathEscape(clean) + "/trigger"
	if err := c.doJSON(ctx, http.MethodPost, reqPath, map[string]any{}, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// ProxyStream forwards Fleet's /v1/assistant/stream SSE endpoint to an HTTP response writer.
func (c *Client) ProxyStream(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/assistant/stream", nil)
	if err != nil {
		return err
	}
	c.applyHeaders(req, false)
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.streamClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return decodeFleetError(resp.StatusCode, body)
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	reader := bufio.NewReader(resp.Body)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if _, wErr := w.Write(line); wErr != nil {
				return wErr
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) || errors.Is(readErr, context.Canceled) || r.Context().Err() != nil {
				return nil
			}
			return readErr
		}
	}
}
