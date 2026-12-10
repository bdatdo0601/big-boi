package fleetassistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAskAndWaitEnsuresChannelWaitsForActiveRunAndReturnsReply(t *testing.T) {
	var (
		mu             sync.Mutex
		ensuredChannel bool
		authHeader     string
		pollCount      int
		messages       []Message
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		authHeader = r.Header.Get("X-Fleet-Admin-Token")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/channels":
			ensuredChannel = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"channel":{"id":"big-boi-resume","title":"#big-boi-resume"}}`))

		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/messages":
			messages = append(messages, Message{
				ID:        10,
				ChannelID: "big-boi-resume",
				TopicID:   "topic-1",
				Role:      "user",
				Content:   "Tailor resume",
			})
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": messages[0],
				"event":   map[string]any{"id": 99},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/messages":
			pollCount++
			var activeRuns []ActiveRun
			switch pollCount {
			case 1:
				activeRuns = []ActiveRun{{EventID: 99, ChannelID: "big-boi-resume", TopicID: "topic-1", Phase: "thinking"}}
			case 2:
				// Partial/active assistant message still running; must wait until active run clears.
				activeRuns = []ActiveRun{{EventID: 99, ChannelID: "big-boi-resume", TopicID: "topic-1", Phase: "tools"}}
				messages = append(messages, Message{
					ID:        11,
					ChannelID: "big-boi-resume",
					TopicID:   "topic-1",
					Role:      "assistant",
					Content:   "Drafting...",
				})
			case 3:
				messages = append(messages, Message{
					ID:        12,
					ChannelID: "big-boi-resume",
					TopicID:   "topic-1",
					Role:      "assistant",
					Content:   "Final tailored plan JSON",
				})
			}
			_ = json.NewEncoder(w).Encode(MessagesResponse{
				Channel:    "big-boi-resume",
				TopicID:    "topic-1",
				Messages:   messages,
				ActiveRuns: activeRuns,
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "secret-token")
	client.PollInterval = 5 * time.Millisecond

	reply, topicID, err := client.AskAndWait(context.Background(), PostMessageRequest{
		Channel:       "big-boi-resume",
		Content:       "Tailor resume",
		ForceNewTopic: true,
	})
	if err != nil {
		t.Fatalf("AskAndWait failed: %v", err)
	}
	if !ensuredChannel {
		t.Fatal("expected EnsureChannel to be called")
	}
	if authHeader != "secret-token" {
		t.Fatalf("unexpected token header: %q", authHeader)
	}
	if topicID != "topic-1" {
		t.Fatalf("expected topic-1, got %q", topicID)
	}
	if reply != "Final tailored plan JSON" {
		t.Fatalf("expected final assistant message, got %q", reply)
	}
}

func TestAskAndWaitCancelsRunOnContextTimeout(t *testing.T) {
	var (
		mu        sync.Mutex
		cancelled bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/messages":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"message":{"id":1,"channel_id":"general","topic_id":"top-cancel","role":"user","content":"hi"},"event":{"id":2}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/messages":
			_, _ = w.Write([]byte(`{"channel":"general","topic_id":"top-cancel","messages":[],"active_runs":[{"event_id":2,"channel_id":"general","topic_id":"top-cancel"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/channels/general/cancel":
			cancelled = true
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "tok")
	client.PollInterval = 5 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	_, _, err := client.AskAndWait(ctx, PostMessageRequest{Channel: "general", Content: "hi"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !cancelled {
		t.Fatal("expected CancelRun to be called on timeout")
	}
}

func TestProxyStreamForwardsSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/assistant/stream" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: ready\ndata: {\"seq\":1}\n\n"))
		_, _ = w.Write([]byte("event: run.started\ndata: {\"run_id\":\"r1\",\"channel_id\":\"general\"}\n\n"))
		_, _ = w.Write([]byte("event: run.ended\ndata: {\"run_id\":\"r1\",\"channel_id\":\"general\",\"data\":{\"status\":\"completed\"}}\n\n"))
		_, _ = w.Write([]byte("event: message.created\ndata: {\"channel_id\":\"general\",\"data\":{\"id\":1}}\n\n"))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "tok")
	req := httptest.NewRequest(http.MethodGet, "/api/assistant/stream", nil)
	rec := httptest.NewRecorder()
	if err := client.ProxyStream(context.Background(), rec, req); err != nil {
		t.Fatalf("ProxyStream failed: %v", err)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"event: ready",
		"event: run.started",
		"event: run.ended",
		"event: message.created",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected SSE body to contain %q, got %q", want, body)
		}
	}
}
