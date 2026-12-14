package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestFleetRawEventConsumerCursorInitAndCatchUp(t *testing.T) {
	t.Parallel()
	mgr, store, _ := setupTestSignalsEnv(t, VaultSignalsConfig{
		Enabled:         true,
		AllowedPrefixes: []string{"bigboi.imessage.", "bigboi.signal."},
	})
	pipe := NewSignalPipeline(SignalPipelineOptions{
		Manager: mgr,
		Store:   store,
		Now:     func() time.Time { return time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC) },
	})

	var (
		mu          sync.Mutex
		cursorSet   bool
		cursorVal   int64
		busEvents   = []fleetConsumerBusEvent{
			{
				SchemaVersion: "fleet.event.v1",
				ID:            10,
				Type:          "bigboi.imessage.message",
				Kind:          "conversation",
				Visibility:    "private",
				Source:        "plugin:big-boi:imessage",
				Actor:         "+15550101234",
				Title:         "Message from Alice",
				Summary:       "Dinner at 7pm?",
				Entity: &fleetEventEntity{
					Provider:  "imessage",
					Account:   "default",
					ChannelID: "+15550101234",
					ThreadID:  "thread-alice",
				},
				Payload: map[string]any{"author_name": "Alice Sample"},
			},
			{
				SchemaVersion: "fleet.event.v1",
				ID:            11,
				Type:          "bigboi.signal.message",
				Kind:          "conversation",
				Visibility:    "private",
				Source:        "plugin:big-boi:signal",
				Actor:         "+15550105678",
				Title:         "Message from Bob",
				Summary:       "Pushed the PR",
				Payload:       map[string]any{"sender": "+15550105678", "sender_name": "Bob Sample", "thread_id": "thread-bob"},
			},
		}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Fleet-Admin-Token") != "tok-123" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()

		switch r.URL.Path {
		case "/v1/events/consumers/big-boi:signals":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"consumer":      "big-boi:signals",
					"last_event_id": cursorVal,
					"found":         cursorSet,
				})
				return
			}
			if r.Method == http.MethodPut {
				var req struct {
					LastEventID int64 `json:"last_event_id"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if !cursorSet || req.LastEventID > cursorVal {
					cursorVal = req.LastEventID
					cursorSet = true
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "last_event_id": cursorVal})
				return
			}
		case "/v1/events":
			q := r.URL.Query()
			if q.Get("after_id") == "" && q.Get("limit") == "1" {
				last := busEvents[len(busEvents)-1]
				_ = json.NewEncoder(w).Encode(map[string]any{"events": []fleetConsumerBusEvent{last}})
				return
			}
			var after int64
			_, _ = fmt.Sscanf(q.Get("after_id"), "%d", &after)
			var filtered []fleetConsumerBusEvent
			for _, ev := range busEvents {
				if ev.ID > after {
					filtered = append(filtered, ev)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"events": filtered})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// 1. First boot (!StartFromBeginning) initializes cursor at latest event ID without replaying backlog.
	consumerInit := NewFleetRawEventConsumer(srv.URL, "tok-123", pipe, nil)
	n, err := consumerInit.CatchUpOnce(context.Background())
	if err != nil || n != 0 {
		t.Fatalf("expected 0 processed on initial cursor anchor, got n=%d err=%v", n, err)
	}
	mu.Lock()
	if !cursorSet || cursorVal != 11 {
		mu.Unlock()
		t.Fatalf("expected initial cursor anchored at 11, got set=%v val=%d", cursorSet, cursorVal)
	}
	// Reset cursor to 0 to verify incremental catch-up + SignalPipeline ingestion.
	cursorSet = true
	cursorVal = 0
	mu.Unlock()

	n, err = consumerInit.CatchUpOnce(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("expected 2 events ingested on catch-up, got n=%d err=%v", n, err)
	}
	mu.Lock()
	if cursorVal != 11 {
		mu.Unlock()
		t.Fatalf("expected cursor advanced to 11, got %d", cursorVal)
	}
	mu.Unlock()

	stats, err := store.Stats(context.Background())
	if err != nil || stats.BufferedSignals != 2 {
		t.Fatalf("expected 2 buffered signals in SignalsStore, got %+v err=%v", stats, err)
	}

	// Second CatchUpOnce with no new events is a no-op.
	n2, err := consumerInit.CatchUpOnce(context.Background())
	if err != nil || n2 != 0 {
		t.Fatalf("expected 0 events on empty catch-up, got n=%d err=%v", n2, err)
	}
}

func TestFleetRawEventConsumerSSEWakeup(t *testing.T) {
	t.Parallel()
	mgr, store, _ := setupTestSignalsEnv(t, VaultSignalsConfig{
		Enabled:         true,
		AllowedPrefixes: []string{"bigboi.imessage."},
	})
	pipe := NewSignalPipeline(SignalPipelineOptions{
		Manager: mgr,
		Store:   store,
		Now:     func() time.Time { return time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC) },
	})

	var (
		mu        sync.Mutex
		cursorVal int64 = 1
		evList          = []fleetConsumerBusEvent{
			{
				SchemaVersion: "fleet.event.v1",
				ID:            2,
				Type:          "bigboi.imessage.message",
				Kind:          "conversation",
				Visibility:    "private",
				Source:        "plugin:big-boi:imessage",
				Actor:         "+15550109999",
				Title:         "Wakeup msg",
				Summary:       "Check this",
				Entity:        &fleetEventEntity{Provider: "imessage", ChannelID: "+15550109999", ThreadID: "t-wake"},
			},
		}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/events/consumers/big-boi:signals":
			mu.Lock()
			defer mu.Unlock()
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{"last_event_id": cursorVal, "found": true})
				return
			}
			var req struct {
				LastEventID int64 `json:"last_event_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.LastEventID > cursorVal {
				cursorVal = req.LastEventID
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "last_event_id": cursorVal})
		case "/v1/events":
			mu.Lock()
			defer mu.Unlock()
			var after int64
			_, _ = fmt.Sscanf(r.URL.Query().Get("after_id"), "%d", &after)
			var out []fleetConsumerBusEvent
			for _, ev := range evList {
				if ev.ID > after {
					out = append(out, ev)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"events": out})
		case "/v1/events/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "id: 2\nevent: event\ndata: {\"id\":2}\n\n")
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			<-r.Context().Done()
		}
	}))
	defer srv.Close()

	consumer := NewFleetRawEventConsumer(srv.URL, "tok", pipe, nil)
	consumer.PollInterval = time.Hour

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = consumer.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := store.Stats(context.Background()); err == nil && st.BufferedSignals >= 1 {
			mu.Lock()
			cur := cursorVal
			mu.Unlock()
			if cur >= 2 {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for SSE wakeup to advance cursor and ingest signal")
}
