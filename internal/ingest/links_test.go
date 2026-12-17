package ingest

import (
	"testing"
	"time"
)

func TestBlueskyAndXPullItemsIncludeLinks(t *testing.T) {
	t.Parallel()
	ts := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	var post bskyPostView
	post.URI = "at://did:plc:abc123/app.bsky.feed.post/3kxyz"
	post.Author.Handle = "sampleuser.bsky.social"
	post.Record.Text = "Hello Fleet links"

	bskyItem := toFleetPullItem(post, "sampleuser.bsky.social", ts)
	wantBsky := "https://bsky.app/profile/sampleuser.bsky.social/post/3kxyz"
	if bskyItem.URL != wantBsky || len(bskyItem.Links) != 1 || bskyItem.Links[0].URL != wantBsky || bskyItem.Links[0].Provider != "bluesky" {
		t.Fatalf("unexpected Bluesky pull item links: url=%q links=%+v", bskyItem.URL, bskyItem.Links)
	}

	xItem := toXFleetPullItem(xTweet{ID: "1234567890", Text: "Shipped external links"}, "sampleuser", nil)
	wantX := "https://x.com/sampleuser/status/1234567890"
	if xItem.URL != wantX || len(xItem.Links) != 1 || xItem.Links[0].URL != wantX || xItem.Links[0].Provider != "x" {
		t.Fatalf("unexpected X pull item links: url=%q links=%+v", xItem.URL, xItem.Links)
	}
}
