package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// FleetBusEvent matches Fleet's internal/events.Event JSON contract for SSE stream ingestion.
type FleetBusEvent struct {
	Type        string         `json:"type"`
	Severity    string         `json:"severity,omitempty"`
	Source      string         `json:"source,omitempty"`
	Actor       string         `json:"actor,omitempty"`
	Subject     string         `json:"subject,omitempty"`
	ChannelHint string         `json:"channel_hint,omitempty"`
	DedupeKey   string         `json:"dedupe_key,omitempty"`
	Title       string         `json:"title,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
	CreatedAt   string         `json:"created_at,omitempty"`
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
