package vault

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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

const (
	defaultFleetConsumerName    = "big-boi:signals"
	defaultConsumerCatchUpLimit = 100
	defaultConsumerPollInterval = 30 * time.Second
)

// FleetRawEventConsumer consumes Fleet's normalized fleet.event.v1 stream with a durable cursor
// persisted on the Fleet lighthouse (GET/PUT /v1/events/consumers/{name}) and SSE wakeups.
type FleetRawEventConsumer struct {
	FleetAPIURL        string
	AdminToken         string
	TokenFile          string
	ConsumerName       string
	StartFromBeginning bool
	Pipeline           *SignalPipeline
	HTTPClient         *http.Client
	PollInterval       time.Duration
	Logf               func(format string, args ...any)
}

type fleetConsumerBusEvent struct {
	SchemaVersion string            `json:"schema_version"`
	ID            int64             `json:"id"`
	Type          string            `json:"type"`
	Kind          string            `json:"kind"`
	Severity      string            `json:"severity"`
	Source        string            `json:"source"`
	Actor         string            `json:"actor"`
	Subject       string            `json:"subject"`
	DedupeKey     string            `json:"dedupe_key"`
	Title         string            `json:"title"`
	Summary       string            `json:"summary"`
	URL           string            `json:"url"`
	Tags          []string          `json:"tags"`
	Visibility    string            `json:"visibility"`
	OccurredAt    string            `json:"occurred_at"`
	CreatedAt     string            `json:"created_at"`
	Entity        *fleetEventEntity `json:"entity"`
	Payload       map[string]any    `json:"payload"`
}

type fleetEventEntity struct {
	Provider  string `json:"provider"`
	Account   string `json:"account"`
	Repo      string `json:"repo"`
	ChannelID string `json:"channel_id"`
	ThreadID  string `json:"thread_id"`
}

// NewFleetRawEventConsumer constructs a cursor-backed Fleet event consumer for SignalPipeline.
func NewFleetRawEventConsumer(fleetAPIURL, adminToken string, pipeline *SignalPipeline, logf func(string, ...any)) *FleetRawEventConsumer {
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	return &FleetRawEventConsumer{
		FleetAPIURL:  strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/"),
		AdminToken:   strings.TrimSpace(adminToken),
		TokenFile:    tokenFile,
		ConsumerName: defaultFleetConsumerName,
		Pipeline:     pipeline,
		PollInterval: defaultConsumerPollInterval,
		Logf:         logf,
	}
}

func (c *FleetRawEventConsumer) logf(format string, args ...any) {
	if c != nil && c.Logf != nil {
		c.Logf(format, args...)
	}
}

func (c *FleetRawEventConsumer) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (c *FleetRawEventConsumer) adminToken() string {
	if tok := strings.TrimSpace(c.AdminToken); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN")); tok != "" {
		return tok
	}
	if c.TokenFile != "" {
		if b, err := os.ReadFile(c.TokenFile); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func (c *FleetRawEventConsumer) consumerName() string {
	return cmp.Or(strings.TrimSpace(c.ConsumerName), defaultFleetConsumerName)
}

// Run catches up from the durable cursor, watches /v1/events/stream for live events, and polls periodically.
func (c *FleetRawEventConsumer) Run(ctx context.Context) error {
	if c == nil || c.FleetAPIURL == "" || c.Pipeline == nil {
		return nil
	}
	if _, err := c.CatchUpOnce(ctx); err != nil {
		c.logf("fleet event consumer catch-up warning: %v", err)
	}

	interval := c.PollInterval
	if interval <= 0 {
		interval = defaultConsumerPollInterval
	}

	wakeCh := make(chan struct{}, 4)
	go c.watchSSELoop(ctx, wakeCh)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-wakeCh:
			if _, err := c.CatchUpOnce(ctx); err != nil {
				c.logf("fleet event consumer sse catch-up warning: %v", err)
			}
		case <-ticker.C:
			if _, err := c.CatchUpOnce(ctx); err != nil {
				c.logf("fleet event consumer poll warning: %v", err)
			}
		}
	}
}

// CatchUpOnce initializes the cursor if needed and processes new events in ascending ID order.
func (c *FleetRawEventConsumer) CatchUpOnce(ctx context.Context) (int, error) {
	if c == nil || c.FleetAPIURL == "" || c.Pipeline == nil {
		return 0, nil
	}
	cursor, found, err := c.getCursor(ctx)
	if err != nil {
		return 0, err
	}
	if !found && !c.StartFromBeginning {
		latest, lErr := c.fetchLatestEventID(ctx)
		if lErr != nil {
			return 0, lErr
		}
		_ = c.setCursor(ctx, latest)
		return 0, nil
	}

	processed := 0
	for {
		if ctx.Err() != nil {
			return processed, ctx.Err()
		}
		batch, err := c.listEventsAfter(ctx, cursor, defaultConsumerCatchUpLimit)
		if err != nil {
			return processed, err
		}
		if len(batch) == 0 {
			return processed, nil
		}
		maxID := cursor
		for _, ev := range batch {
			if ctx.Err() != nil {
				break
			}
			_, _, _ = c.Pipeline.IngestFleetEvent(ctx, convertFleetBusEvent(ev))
			processed++
			if ev.ID > maxID {
				maxID = ev.ID
			}
		}
		if maxID > cursor {
			if err := c.setCursor(ctx, maxID); err != nil {
				return processed, err
			}
			cursor = maxID
		}
		if len(batch) < defaultConsumerCatchUpLimit {
			return processed, nil
		}
	}
}

func (c *FleetRawEventConsumer) watchSSELoop(ctx context.Context, wakeCh chan<- struct{}) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		gotFrame := c.consumeSSEOnce(ctx, wakeCh)
		if ctx.Err() != nil {
			return
		}
		if gotFrame {
			backoff = 2 * time.Second
		} else {
			backoff = min(backoff*2, 30*time.Second)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *FleetRawEventConsumer) consumeSSEOnce(ctx context.Context, wakeCh chan<- struct{}) bool {
	streamClient := &http.Client{}
	if c.HTTPClient != nil && c.HTTPClient.Transport != nil {
		streamClient.Transport = c.HTTPClient.Transport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.FleetAPIURL+"/v1/events/stream", nil)
	if err != nil {
		return false
	}
	if tok := c.adminToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, c.TokenFile)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := streamClient.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	gotEvent := false
	for scanner.Scan() {
		if ctx.Err() != nil {
			return gotEvent
		}
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if strings.HasPrefix(line, "data:") {
			gotEvent = true
			select {
			case wakeCh <- struct{}{}:
			default:
			}
		}
	}
	return gotEvent
}

func (c *FleetRawEventConsumer) getCursor(ctx context.Context) (int64, bool, error) {
	u := c.FleetAPIURL + "/v1/events/consumers/" + url.PathEscape(c.consumerName())
	var out struct {
		LastEventID int64 `json:"last_event_id"`
		Found       bool  `json:"found"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		return 0, false, err
	}
	return out.LastEventID, out.Found, nil
}

func (c *FleetRawEventConsumer) setCursor(ctx context.Context, lastID int64) error {
	u := c.FleetAPIURL + "/v1/events/consumers/" + url.PathEscape(c.consumerName())
	return c.doJSON(ctx, http.MethodPut, u, map[string]any{"last_event_id": lastID}, nil)
}

func (c *FleetRawEventConsumer) fetchLatestEventID(ctx context.Context) (int64, error) {
	var out struct {
		Events []fleetConsumerBusEvent `json:"events"`
	}
	if err := c.doJSON(ctx, http.MethodGet, c.FleetAPIURL+"/v1/events?limit=1", nil, &out); err != nil {
		return 0, err
	}
	if len(out.Events) == 0 {
		return 0, nil
	}
	return out.Events[0].ID, nil
}

func (c *FleetRawEventConsumer) listEventsAfter(ctx context.Context, afterID int64, limit int) ([]fleetConsumerBusEvent, error) {
	u := c.FleetAPIURL + "/v1/events?after_id=" + strconv.FormatInt(afterID, 10) + "&order=asc&limit=" + strconv.Itoa(limit)
	var out struct {
		Events []fleetConsumerBusEvent `json:"events"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		return nil, err
	}
	return out.Events, nil
}

func (c *FleetRawEventConsumer) doJSON(ctx context.Context, method, targetURL string, reqBody, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok := c.adminToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, c.TokenFile)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("fleet %s %s HTTP %d", method, targetURL, resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
	}
	return nil
}

func convertFleetBusEvent(ev fleetConsumerBusEvent) IncomingSignalEvent {
	var ent *SignalEventEntity
	var repo string
	if ev.Entity != nil {
		ent = &SignalEventEntity{
			Provider:  ev.Entity.Provider,
			Account:   ev.Entity.Account,
			Repo:      ev.Entity.Repo,
			ChannelID: ev.Entity.ChannelID,
			ThreadID:  ev.Entity.ThreadID,
		}
		repo = strings.TrimSpace(ev.Entity.Repo)
	}
	if repo == "" && ev.Payload != nil {
		if r, ok := ev.Payload["repo"].(string); ok {
			repo = strings.TrimSpace(r)
		}
	}
	evURL := strings.TrimSpace(ev.URL)
	if evURL == "" && ev.Payload != nil {
		if u, ok := ev.Payload["url"].(string); ok {
			evURL = strings.TrimSpace(u)
		} else if hu, ok := ev.Payload["html_url"].(string); ok {
			evURL = strings.TrimSpace(hu)
		}
	}
	return IncomingSignalEvent{
		SchemaVersion: ev.SchemaVersion,
		Kind:          ev.Kind,
		Type:          ev.Type,
		Visibility:    ev.Visibility,
		Source:        ev.Source,
		Actor:         ev.Actor,
		Subject:       ev.Subject,
		DedupeKey:     ev.DedupeKey,
		Title:         ev.Title,
		Summary:       ev.Summary,
		Tags:          ev.Tags,
		OccurredAt:    ev.OccurredAt,
		Entity:        ent,
		Payload:       ev.Payload,
		CreatedAt:     ev.CreatedAt,
		URL:           evURL,
		Repo:          repo,
	}
}
