package server

import (
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestSiteEmittersPopulateExternalLinks(t *testing.T) {
	t.Parallel()
	spy := &spyFleetEmitter{}
	post := model.Post{
		ID:          "post-1",
		Slug:        "external-links",
		Kind:        "post",
		Title:       "External Links",
		Published:   true,
		ContentHash: "abc123",
	}

	emitPublishedPostEvent(t.Context(), spy, "https://example.com", post)
	emitPublishedPostEvent(t.Context(), spy, "", post)
	emitReferenceEvent(t.Context(), spy, model.Reference{
		ID:        "ref-1",
		Title:     "Spec",
		URL:       "https://docs.example.com/spec",
		UpdatedAt: "2026-12-17T10:00:00Z",
	}, "bigboi.reference.saved")

	if len(spy.events) != 3 {
		t.Fatalf("expected 3 emitted events, got %d", len(spy.events))
	}
	if spy.events[0].URL != "https://example.com/blogs/external-links" || len(spy.events[0].Links) != 1 {
		t.Fatalf("expected full https post URL and links, got url=%q links=%+v", spy.events[0].URL, spy.events[0].Links)
	}
	if spy.events[1].URL != "" || len(spy.events[1].Links) != 0 {
		t.Fatalf("expected empty top-level URL when origin missing, got url=%q links=%+v", spy.events[1].URL, spy.events[1].Links)
	}
	if spy.events[2].URL != "https://docs.example.com/spec" || len(spy.events[2].Links) != 1 || spy.events[2].Links[0].Label != "docs.example.com" {
		t.Fatalf("unexpected reference event links: url=%q links=%+v", spy.events[2].URL, spy.events[2].Links)
	}
}
