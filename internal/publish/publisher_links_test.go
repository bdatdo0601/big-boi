package publish

import (
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestRawFleetBusEventEffectiveURL(t *testing.T) {
	t.Parallel()
	if got := (RawFleetBusEvent{URL: "https://top.example.com", Links: []FleetEventLink{{Rel: "source", URL: "https://link.example.com"}}}).EffectiveURL(); got != "https://top.example.com" {
		t.Fatalf("expected top-level URL, got %q", got)
	}
	if got := (RawFleetBusEvent{
		Links: []FleetEventLink{
			{Rel: "related", URL: "https://related.example.com"},
			{Rel: "source", URL: "https://source.example.com"},
		},
	}).EffectiveURL(); got != "https://source.example.com" {
		t.Fatalf("expected source link URL, got %q", got)
	}
	if got := (RawFleetBusEvent{Payload: map[string]any{"html_url": "https://payload.example.com"}}).EffectiveURL(); got != "https://payload.example.com" {
		t.Fatalf("expected payload fallback URL, got %q", got)
	}
	_ = model.FleetEventLink{}
}
