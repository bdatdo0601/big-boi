package integrations

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const fleetEventSchemaVersionV1 = "fleet.event.v1"

// FleetEventEntity captures typed correlation fields matching Fleet's fleet.event.v1 schema.
type FleetEventEntity struct {
	Provider  string `json:"provider,omitempty"`
	Account   string `json:"account,omitempty"`
	Repo      string `json:"repo,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	ThreadID  string `json:"thread_id,omitempty"`
}

// FleetBusEvent matches Fleet's internal/events.Event JSON contract (fleet.event.v1) for SSE stream ingestion.
type FleetBusEvent struct {
	SchemaVersion string            `json:"schema_version,omitempty"`
	Type          string            `json:"type"`
	Kind          string            `json:"kind,omitempty"`
	Severity      string            `json:"severity,omitempty"`
	Source        string            `json:"source,omitempty"`
	Actor         string            `json:"actor,omitempty"`
	Subject       string            `json:"subject,omitempty"`
	ChannelHint   string            `json:"channel_hint,omitempty"`
	DedupeKey     string            `json:"dedupe_key,omitempty"`
	Title         string            `json:"title,omitempty"`
	Summary       string            `json:"summary,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	Visibility    string            `json:"visibility,omitempty"`
	OccurredAt    string            `json:"occurred_at,omitempty"`
	Entity        *FleetEventEntity `json:"entity,omitempty"`
	Payload       map[string]any    `json:"payload,omitempty"`
	CreatedAt     string            `json:"created_at,omitempty"`
}

func normalizeMessagingBusEvent(ev FleetBusEvent, defaultProvider string) FleetBusEvent {
	if strings.TrimSpace(ev.CreatedAt) == "" {
		ev.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if strings.TrimSpace(ev.OccurredAt) == "" {
		ev.OccurredAt = ev.CreatedAt
	}
	if strings.TrimSpace(ev.SchemaVersion) == "" {
		ev.SchemaVersion = fleetEventSchemaVersionV1
	}
	if strings.TrimSpace(ev.Kind) == "" {
		ev.Kind = "conversation"
	}
	if strings.TrimSpace(ev.Visibility) == "" {
		ev.Visibility = "private"
	}
	if ev.Entity == nil && ev.Payload != nil {
		if conv, ok := ev.Payload["conversation"].(map[string]any); ok {
			prov := cmp.Or(payloadString(conv, "provider"), defaultProvider)
			acct := payloadString(conv, "account")
			chID := payloadString(conv, "channel_id")
			thID := cmp.Or(payloadString(conv, "thread_id"), payloadString(conv, "root_id"))
			if prov != "" || acct != "" || chID != "" || thID != "" {
				ev.Entity = &FleetEventEntity{
					Provider:  prov,
					Account:   acct,
					ChannelID: chID,
					ThreadID:  thID,
				}
			}
		}
	}
	return ev
}

func payloadString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// StreamEventRecord pairs a monotonic SSE cursor ID with a FleetBusEvent.
type StreamEventRecord struct {
	Seq   int64
	Event FleetBusEvent
}

// ConversationReadReaction matches Fleet's conversationReadReaction schema.
type ConversationReadReaction struct {
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Users []string `json:"users,omitempty"`
}

// ConversationReadMessage matches Fleet's conversationReadMessage schema.
type ConversationReadMessage struct {
	ChannelID   string                     `json:"channel_id,omitempty"`
	ChannelName string                     `json:"channel_name,omitempty"`
	User        string                     `json:"user,omitempty"`
	AuthorName  string                     `json:"author_name,omitempty"`
	TS          string                     `json:"ts"`
	ThreadTS    string                     `json:"thread_ts,omitempty"`
	Text        string                     `json:"text"`
	Reactions   []ConversationReadReaction `json:"reactions,omitempty"`
}

// ConversationReadSnapshot matches Fleet's conversationReadSnapshot schema consumed by conversation_context.go.
type ConversationReadSnapshot struct {
	Account     string                    `json:"account"`
	ChannelID   string                    `json:"channel_id,omitempty"`
	ChannelName string                    `json:"channel_name,omitempty"`
	ThreadTS    string                    `json:"thread_ts,omitempty"`
	LastRead    string                    `json:"last_read,omitempty"`
	Mode        string                    `json:"mode"`
	Messages    []ConversationReadMessage `json:"messages"`
}

const sseKeepaliveInterval = 25 * time.Second

// serveMessagingSSE streams FleetBusEvents over Server-Sent Events with cursor replay and keepalives.
func serveMessagingSSE(
	w http.ResponseWriter,
	r *http.Request,
	initialCursor string,
	fetchAfter func(ctx context.Context, cursor string) (records []StreamEventRecord, nextCursor string, err error),
	subscribe func() (<-chan struct{}, func()),
) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	wakeCh, unsub := subscribe()
	if unsub != nil {
		defer unsub()
	}

	cursor := strings.TrimSpace(initialCursor)
	sendBatch := func() bool {
		if fetchAfter == nil {
			return true
		}
		records, nextCur, err := fetchAfter(r.Context(), cursor)
		if err != nil {
			return true
		}
		for _, rec := range records {
			b, mErr := json.Marshal(rec.Event)
			if mErr != nil {
				continue
			}
			if _, wErr := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", rec.Seq, b); wErr != nil {
				return false
			}
		}
		if nextCur != "" {
			cursor = nextCur
		}
		flusher.Flush()
		return true
	}

	if !sendBatch() {
		return
	}

	ticker := time.NewTicker(sseKeepaliveInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-wakeCh:
			if !sendBatch() {
				return
			}
		case <-ticker.C:
			if _, wErr := fmt.Fprintf(w, ": keepalive\n\n"); wErr != nil {
				return
			}
			flusher.Flush()
			if !sendBatch() {
				return
			}
		}
	}
}
