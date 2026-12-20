package interest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func openTestRepo(t *testing.T) *store.Repository {
	t.Helper()
	ls, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatalf("open local store: %v", err)
	}
	t.Cleanup(func() { _ = ls.Close() })
	return store.NewRepository(ls)
}

func TestParseFeedFormatsAndSanitization(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	t.Run("RSS 2.0", func(t *testing.T) {
		raw := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>Go Weekly</title>
    <item>
      <title>Go 1.27 &amp; Fast Builds</title>
      <link>https://example.com/go?id=42&amp;utm_source=rss&amp;fbclid=abc</link>
      <guid>go-127</guid>
      <pubDate>Fri, 11 Dec 2026 10:00:00 +0000</pubDate>
      <dc:creator>Gopher</dc:creator>
      <category>golang</category>
      <description><![CDATA[<p>Hello <b>world</b> &amp; friends!</p><script>evil()</script>]]></description>
    </item>
  </channel>
</rss>`
		parsed, err := ParseFeed([]byte(raw), "https://example.com/feed.xml", now)
		if err != nil {
			t.Fatalf("parse rss: %v", err)
		}
		if parsed.Title != "Go Weekly" || len(parsed.Items) != 1 {
			t.Fatalf("unexpected parsed rss: %+v", parsed)
		}
		it := parsed.Items[0]
		if it.Title != "Go 1.27 & Fast Builds" {
			t.Fatalf("unexpected title: %q", it.Title)
		}
		if it.URL != "https://example.com/go?id=42" {
			t.Fatalf("expected UTM stripped URL, got %q", it.URL)
		}
		if strings.Contains(it.Summary, "<") || strings.Contains(it.Summary, "evil") {
			t.Fatalf("expected sanitized summary, got %q", it.Summary)
		}
		if !strings.Contains(it.Summary, "Hello world & friends!") {
			t.Fatalf("unexpected summary: %q", it.Summary)
		}
		if it.Author != "Gopher" || it.PublishedAt != "2026-12-11T10:00:00Z" {
			t.Fatalf("unexpected author/date: %+v", it)
		}
	})

	t.Run("Atom 1.0", func(t *testing.T) {
		raw := `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>TRMNL Changelog</title>
  <entry>
    <id>tag:trmnl,2026:1</id>
    <title>New Firmware</title>
    <link rel="self" href="https://usetrmnl.com/feed.atom"/>
    <link rel="alternate" href="/blog/fw?utm_medium=feed"/>
    <published>2026-12-11T09:30:00Z</published>
    <summary type="html">&lt;div&gt;Battery &lt;em&gt;life&lt;/em&gt; improved.&lt;/div&gt;</summary>
    <author><name>Ryan</name></author>
    <category term="hardware"/>
  </entry>
</feed>`
		parsed, err := ParseFeed([]byte(raw), "https://usetrmnl.com/feed.atom", now)
		if err != nil {
			t.Fatalf("parse atom: %v", err)
		}
		if len(parsed.Items) != 1 {
			t.Fatalf("expected 1 atom item, got %d", len(parsed.Items))
		}
		it := parsed.Items[0]
		if it.URL != "https://usetrmnl.com/blog/fw" {
			t.Fatalf("expected resolved canonical URL, got %q", it.URL)
		}
		if it.Summary != "Battery life improved." {
			t.Fatalf("unexpected atom summary: %q", it.Summary)
		}
		if it.Author != "Ryan" || len(it.Tags) != 1 || it.Tags[0] != "hardware" {
			t.Fatalf("unexpected atom metadata: %+v", it)
		}
	})

	t.Run("JSON Feed 1.1", func(t *testing.T) {
		raw := `{
			"version": "https://jsonfeed.org/version/1.1",
			"title": "Daring Feed",
			"items": [{
				"id": "jf-1",
				"url": "https://daring.example/post?utm_campaign=x",
				"title": "Short Post",
				"content_html": "<p>Clean text</p>",
				"date_published": "2026-12-11T08:00:00Z",
				"authors": [{"name": "John"}],
				"tags": ["apple", "Apple"]
			}]
		}`
		parsed, err := ParseFeed([]byte(raw), "https://daring.example/feed.json", now)
		if err != nil {
			t.Fatalf("parse json feed: %v", err)
		}
		if len(parsed.Items) != 1 {
			t.Fatalf("expected 1 json item, got %d", len(parsed.Items))
		}
		it := parsed.Items[0]
		if it.URL != "https://daring.example/post" || it.Summary != "Clean text" || len(it.Tags) != 1 {
			t.Fatalf("unexpected json feed item: %+v", it)
		}
	})
}

func TestValidateFeedURL(t *testing.T) {
	if err := ValidateFeedURL("https://news.ycombinator.com/rss", false); err != nil {
		t.Fatalf("expected valid public URL, got %v", err)
	}
	for _, bad := range []string{
		"",
		"ftp://example.com/rss",
		"http://localhost:8080/rss",
		"http://127.0.0.1/rss",
		"http://192.168.1.10/rss",
		"http://10.0.0.5/rss",
		"http://mybox.local/rss",
	} {
		if err := ValidateFeedURL(bad, false); err == nil {
			t.Fatalf("expected ValidateFeedURL(%q, false) to fail", bad)
		}
	}
	if err := ValidateFeedURL("http://127.0.0.1:8080/rss", true); err != nil {
		t.Fatalf("expected AllowPrivateHosts=true to permit loopback, got %v", err)
	}
}

func TestPollerConditionalGetAndPreservesFlags(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepo(t)

	var mu sync.Mutex
	mode := "initial"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curMode := mode
		mu.Unlock()
		if curMode == "304" {
			if r.Header.Get("If-None-Match") != `"v1"` {
				t.Errorf("expected If-None-Match header, got %q", r.Header.Get("If-None-Match"))
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if curMode == "error" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Fri, 11 Dec 2026 10:00:00 GMT")
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0"><channel><title>Test</title>
  <item><guid>g1</guid><title>Item 1</title><link>https://a.test/1</link><pubDate>Fri, 11 Dec 2026 10:00:00 +0000</pubDate></item>
  <item><guid>g2</guid><title>Item 2</title><link>https://a.test/2</link><pubDate>Fri, 11 Dec 2026 09:00:00 +0000</pubDate></item>
</channel></rss>`))
	}))
	defer srv.Close()

	src, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      DeterministicSourceID(srv.URL),
		Name:    "Test Feed",
		URL:     srv.URL,
		Enabled: true,
		Tags:    []string{"tech"},
	})
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	poller := &Poller{
		Repo:              repo,
		AllowPrivateHosts: true,
		Now:               func() time.Time { return time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC) },
	}
	res1, err := poller.PollSource(ctx, src)
	if err != nil {
		t.Fatalf("poll initial: %v", err)
	}
	if res1.Upserted != 2 || res1.NotModified {
		t.Fatalf("unexpected initial poll result: %+v", res1)
	}

	// Mute item 1 and mark item 2 read.
	id1 := DeterministicItemID(src.ID, "g1")
	it1, _ := repo.GetFeedItem(ctx, id1)
	it1.Muted = true
	it1.Read = true
	if _, err := repo.UpsertFeedItem(ctx, *it1); err != nil {
		t.Fatalf("mute item: %v", err)
	}

	// Poll again with 200 OK -> unchanged items are skipped, muted/read flags survive.
	updatedSrc, _ := repo.GetFeedSource(ctx, src.ID)
	resRepeat, err := poller.PollSource(ctx, *updatedSrc)
	if err != nil {
		t.Fatalf("poll repeat: %v", err)
	}
	if resRepeat.Upserted != 0 || resRepeat.Added != 0 || resRepeat.Updated != 0 || resRepeat.Unchanged != 2 {
		t.Fatalf("expected unchanged repeat poll (0 upserted, 2 unchanged), got %+v", resRepeat)
	}
	it1After, _ := repo.GetFeedItem(ctx, id1)
	if !it1After.Muted || !it1After.Read {
		t.Fatalf("expected muted/read flags preserved, got %+v", it1After)
	}

	// Poll with 304 Not Modified.
	mu.Lock()
	mode = "304"
	mu.Unlock()
	res304, err := poller.PollSource(ctx, *updatedSrc)
	if err != nil || !res304.NotModified {
		t.Fatalf("expected 304 not modified, got res=%+v err=%v", res304, err)
	}

	// Poll with HTTP 502 error -> persisted in source.LastError.
	mu.Lock()
	mode = "error"
	mu.Unlock()
	if _, err := poller.PollSource(ctx, *updatedSrc); err == nil {
		t.Fatal("expected error on 502")
	}
	errSrc, _ := repo.GetFeedSource(ctx, src.ID)
	if !strings.Contains(errSrc.LastError, "502") {
		t.Fatalf("expected LastError to mention 502, got %q", errSrc.LastError)
	}
}

type fakeFleetFetcher struct {
	items []FleetBusEventItem
}

func (f fakeFleetFetcher) ListFleetEvents(_ context.Context, _ int) ([]FleetBusEventItem, error) {
	return f.items, nil
}

func TestBuildMergedStream(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepo(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	_, err := repo.SaveInterestConfig(ctx, model.InterestConfig{
		Title:                 "Sample Stream",
		Visibility:            "private",
		MaxItems:              50,
		PollIntervalMinutes:   15,
		IncludeStoredEvents:   true,
		IncludeFleetBusEvents: true,
		IncludePosts:          true,
		IncludeReferences:     true,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}

	src, _ := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      "src-hn",
		Name:    "HN",
		URL:     "https://hn.example/rss",
		Enabled: true,
	})
	_, _ = repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-visible",
		SourceID:    src.ID,
		SourceName:  "HN",
		GUID:        "hn-1",
		Title:       "Visible RSS Story",
		URL:         "https://hn.example/1?utm_source=hn",
		Summary:     "Interesting read",
		PublishedAt: "2026-12-11T11:30:00Z",
		FetchedAt:   "2026-12-11T11:35:00Z",
	})
	_, _ = repo.UpsertFeedItem(ctx, model.FeedItem{
		ID:          "fi-muted",
		SourceID:    src.ID,
		SourceName:  "HN",
		GUID:        "hn-2",
		Title:       "Muted Story",
		PublishedAt: "2026-12-11T11:45:00Z",
		FetchedAt:   "2026-12-11T11:45:00Z",
		Muted:       true,
	})

	_, _ = repo.UpsertEvent(ctx, model.Event{
		ID:           "evt-priv",
		Kind:         "code",
		Source:       "GitHub",
		Title:        "Private Repo PR",
		Public:       false,
		FleetEventID: 101,
		Timestamp:    "2026-12-11T11:40:00Z",
	})
	_, _ = repo.UpsertEvent(ctx, model.Event{
		ID:         "evt-dismissed",
		Kind:       "code",
		Source:     "GitHub",
		Title:      "Dismissed Event",
		Public:     true,
		RuleAction: "dismissed",
		Timestamp:  "2026-12-11T11:50:00Z",
	})
	_, _ = repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-pub",
		Kind:      "release",
		Source:    "GitHub",
		Title:     "Public Release",
		Public:    true,
		Timestamp: "2026-12-11T11:20:00Z",
	})

	_, _ = repo.UpsertPost(ctx, model.Post{
		ID:          "p-1",
		Slug:        "hello-world",
		Title:       "Hello World Post",
		Published:   true,
		PublishedAt: "2026-12-11T10:00:00Z",
		UpdatedAt:   "2026-12-11T10:00:00Z",
		Body:        "Body text",
	})

	_, _ = repo.UpsertReference(ctx, model.Reference{
		ID:         "ref-priv",
		Title:      "Private Ref",
		URL:        "https://priv.example",
		Visibility: "private",
		CreatedAt:  "2026-12-11T09:00:00Z",
		UpdatedAt:  "2026-12-11T09:00:00Z",
	})

	fetcher := fakeFleetFetcher{
		items: []FleetBusEventItem{
			{ID: 101, Type: "github.pr.merged", Source: "fleet", Title: "Duplicate 101", CreatedAt: "2026-12-11T11:40:00Z"},
			{ID: 102, Type: "agent.finished", Source: "fleet", Title: "Agent Run Done", CreatedAt: "2026-12-11T11:55:00Z"},
			{ID: 103, Type: EventTypeInterestSynced, Source: "plugin:big-boi", Title: "RSS [HN]: Visible RSS Story", CreatedAt: "2026-12-11T11:56:00Z"},
		},
	}

	privStream, err := BuildMergedStream(ctx, repo, BuildOptions{
		FleetFetcher: fetcher,
		Now:          now,
	})
	if err != nil {
		t.Fatalf("build private merged stream: %v", err)
	}
	if len(privStream.Items) != 6 {
		t.Fatalf("expected 6 merged items in private mode (RSS + priv evt + pub evt + fleet 102 + post + priv ref), got %d: %+v", len(privStream.Items), privStream.Items)
	}
	if privStream.Items[0].ID != "fleet-102" {
		t.Fatalf("expected newest item fleet-102 first, got %s", privStream.Items[0].ID)
	}

	pubStream, err := BuildMergedStream(ctx, repo, BuildOptions{
		ForcePublicOnly: true,
		FeedBaseURL:     "https://example.com",
		FleetFetcher:    fetcher,
		Now:             now,
	})
	if err != nil {
		t.Fatalf("build public merged stream: %v", err)
	}
	if len(pubStream.Items) != 3 {
		t.Fatalf("expected 3 merged items in public mode (RSS + pub evt + post), got %d: %+v", len(pubStream.Items), pubStream.Items)
	}
	for _, it := range pubStream.Items {
		if it.ID == "evt-evt-priv" || it.ID == "fleet-102" || it.ID == "ref-ref-priv" {
			t.Fatalf("private item %s leaked into public stream", it.ID)
		}
	}

	rssBytes, err := RenderRSSXML(pubStream, "https://example.com/interest/rss.xml", 2)
	if err != nil {
		t.Fatalf("RenderRSSXML: %v", err)
	}
	rssText := string(rssBytes)
	if !strings.Contains(rssText, `<atom:link href="https://example.com/interest/rss.xml"`) ||
		!strings.Contains(rssText, "Visible RSS Story") ||
		strings.Contains(rssText, "Private Repo PR") {
		t.Fatalf("unexpected RSS XML output:\n%s", rssText)
	}

	jsonBytes, err := RenderJSONFeed(pubStream, "https://example.com/interest/feed.json", 2)
	if err != nil {
		t.Fatalf("RenderJSONFeed: %v", err)
	}
	jsonText := string(jsonBytes)
	if !strings.Contains(jsonText, `"version": "https://jsonfeed.org/version/1.1"`) ||
		!strings.Contains(jsonText, `"count": 2`) ||
		!strings.Contains(jsonText, "Visible RSS Story") {
		t.Fatalf("unexpected JSON Feed output:\n%s", jsonText)
	}
}

func TestPollerDiffingAndBatchedSyncEvents(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepo(t)

	var (
		mu         sync.Mutex
		feed1Title = "Dateless Story"
		feed2Items = `<item><guid>b1</guid><title>Beta First</title><link>https://b.test/1</link><pubDate>Fri, 11 Dec 2026 09:30:00 +0000</pubDate></item>`
	)
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		title := feed1Title
		mu.Unlock()
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0"><channel><title>Alpha</title>
  <item><guid>a1</guid><title>` + title + `</title><link>https://a.test/1</link><description>Alpha summary</description></item>
  <item><guid>a2</guid><title>Dated Story</title><link>https://a.test/2</link><pubDate>Fri, 11 Dec 2026 10:00:00 +0000</pubDate></item>
</channel></rss>`))
	}))
	defer srv1.Close()

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		items := feed2Items
		mu.Unlock()
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0"><channel><title>Beta</title>` + items + `</channel></rss>`))
	}))
	defer srv2.Close()

	src1, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      DeterministicSourceID(srv1.URL),
		Name:    "Alpha Feed",
		URL:     srv1.URL,
		Enabled: true,
		Tags:    []string{"go"},
	})
	if err != nil {
		t.Fatalf("upsert src1: %v", err)
	}

	now := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	var emitted []SyncedEvent
	poller := &Poller{
		Repo:              repo,
		AllowPrivateHosts: true,
		Now:               func() time.Time { return now },
		OnSynced: func(_ context.Context, evt SyncedEvent) error {
			emitted = append(emitted, evt)
			return nil
		},
	}

	// 1. Initial PollSource with 2 items emits 1 batched event.
	res1, err := poller.PollSource(ctx, src1)
	if err != nil {
		t.Fatalf("poll src1 initial: %v", err)
	}
	if res1.Added != 2 || res1.Updated != 0 || res1.Unchanged != 0 || res1.Upserted != 2 {
		t.Fatalf("unexpected initial poll result: %+v", res1)
	}
	if len(emitted) != 1 {
		t.Fatalf("expected 1 emitted event after initial poll, got %d", len(emitted))
	}
	if emitted[0].Subject != "interest:source:"+src1.ID {
		t.Fatalf("expected single-source subject %q, got %q", "interest:source:"+src1.ID, emitted[0].Subject)
	}
	if emitted[0].Title != "RSS [Alpha Feed]: 2 new items" {
		t.Fatalf("unexpected single-source multi-item title: %q", emitted[0].Title)
	}

	// 2. Mute item a1, advance clock, and poll identical feed (including dateless a1) -> 0 upserts, 0 emitted events.
	idA1 := DeterministicItemID(src1.ID, "a1")
	itA1, _ := repo.GetFeedItem(ctx, idA1)
	itA1.Muted = true
	if _, err := repo.UpsertFeedItem(ctx, *itA1); err != nil {
		t.Fatalf("mute a1: %v", err)
	}

	now = now.Add(30 * time.Minute)
	emitted = nil
	res2, err := poller.PollSource(ctx, src1)
	if err != nil {
		t.Fatalf("poll src1 unchanged: %v", err)
	}
	if res2.Added != 0 || res2.Updated != 0 || res2.Unchanged != 2 || res2.Upserted != 0 {
		t.Fatalf("expected unchanged dateless poll (0 upserted, 2 unchanged), got %+v", res2)
	}
	if len(emitted) != 0 {
		t.Fatalf("expected 0 emitted events on unchanged repeat poll, got %+v", emitted)
	}

	// 3. Modify a1 title only -> Updated=1, Unchanged=1, emits 1 updated event while keeping Muted=true.
	mu.Lock()
	feed1Title = "Dateless Story Revised"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	emitted = nil
	res3, err := poller.PollSource(ctx, src1)
	if err != nil {
		t.Fatalf("poll src1 updated: %v", err)
	}
	if res3.Added != 0 || res3.Updated != 1 || res3.Unchanged != 1 || res3.Upserted != 1 {
		t.Fatalf("expected 1 updated and 1 unchanged, got %+v", res3)
	}
	if len(emitted) != 1 {
		t.Fatalf("expected 1 emitted event on update, got %d", len(emitted))
	}
	if emitted[0].Title != "RSS [Alpha Feed] (updated): Dateless Story Revised" {
		t.Fatalf("unexpected single-item update title: %q", emitted[0].Title)
	}
	if !strings.Contains(emitted[0].Summary, "Alpha summary") || !strings.Contains(emitted[0].Summary, "https://a.test/1") {
		t.Fatalf("expected item summary and URL in event summary, got %q", emitted[0].Summary)
	}
	itA1After, _ := repo.GetFeedItem(ctx, idA1)
	if !itA1After.Muted {
		t.Fatal("expected muted flag preserved after item update")
	}

	// 4. Add second source and update first source simultaneously -> PollAll emits ONE combined batched event.
	src2, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      DeterministicSourceID(srv2.URL),
		Name:    "Beta Feed",
		URL:     srv2.URL,
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("upsert src2: %v", err)
	}
	mu.Lock()
	feed1Title = "Dateless Story V3"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	emitted = nil

	batchRes, err := poller.PollAll(ctx)
	if err != nil {
		t.Fatalf("poll all: %v", err)
	}
	if !batchRes.Changed || batchRes.SourcesPolled != 2 {
		t.Fatalf("unexpected batch result: %+v", batchRes)
	}
	if len(emitted) != 1 {
		t.Fatalf("expected exactly 1 combined event from PollAll, got %d (%+v)", len(emitted), emitted)
	}
	evt := emitted[0]
	if evt.Type != EventTypeInterestSynced || evt.Subject != "interest:rss" {
		t.Fatalf("unexpected batched event type/subject: %+v", evt)
	}
	if !strings.HasPrefix(evt.DedupeKey, EventTypeInterestSynced+":") {
		t.Fatalf("unexpected dedupeKey: %q", evt.DedupeKey)
	}
	if !strings.Contains(evt.Title, "1 new, 1 updated items across 2 feeds") {
		t.Fatalf("unexpected multi-source title: %q", evt.Title)
	}
	if !strings.Contains(evt.Summary, "[Beta Feed] Beta First") || !strings.Contains(evt.Summary, "[Alpha Feed] Dateless Story V3 [updated]") {
		t.Fatalf("expected bulleted multi-source summary, got %q", evt.Summary)
	}
	if evt.Payload["newCount"] != 1 || evt.Payload["updatedCount"] != 1 || evt.Payload["sourcesWithUpdates"] != 2 {
		t.Fatalf("unexpected payload counts: %+v", evt.Payload)
	}
	if sourcesList, ok := evt.Payload["sources"].([]map[string]any); !ok || len(sourcesList) != 2 {
		t.Fatalf("unexpected payload sources: %#v", evt.Payload["sources"])
	}
	if itemsList, ok := evt.Payload["items"].([]map[string]any); !ok || len(itemsList) != 2 {
		t.Fatalf("unexpected payload items: %#v", evt.Payload["items"])
	}

	// 5. Repeat PollAll with no changes emits 0 events and Changed=false.
	emitted = nil
	batchUnchanged, err := poller.PollAll(ctx)
	if err != nil {
		t.Fatalf("poll all unchanged: %v", err)
	}
	if batchUnchanged.Changed || len(emitted) != 0 {
		t.Fatalf("expected unchanged PollAll with 0 events, got changed=%v emitted=%d", batchUnchanged.Changed, len(emitted))
	}

	// 6. Single new item on a fresh source formats as "RSS [<SourceName>]: <Title>".
	_ = repo.DeleteFeedSource(ctx, src1.ID)
	_ = repo.DeleteFeedItemsBySource(ctx, src1.ID)
	_ = repo.DeleteFeedItemsBySource(ctx, src2.ID)
	emitted = nil
	resSingle, err := poller.PollSource(ctx, src2)
	if err != nil || resSingle.Added != 1 {
		t.Fatalf("poll single new item: res=%+v err=%v", resSingle, err)
	}
	if len(emitted) != 1 || emitted[0].Title != "RSS [Beta Feed]: Beta First" || emitted[0].Subject != "interest:source:"+src2.ID {
		t.Fatalf("unexpected single new item event: %+v", emitted)
	}
}

type countingStore struct {
	store.Store
	mu      sync.Mutex
	upserts map[string]int
}

func newCountingStore(inner store.Store) *countingStore {
	return &countingStore{
		Store:   inner,
		upserts: make(map[string]int),
	}
}

func (c *countingStore) Upsert(ctx context.Context, collection, id string, doc any) (store.Record, error) {
	c.mu.Lock()
	c.upserts[collection]++
	c.mu.Unlock()
	return c.Store.Upsert(ctx, collection, id, doc)
}

func (c *countingStore) upsertCount(collection string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.upserts[collection]
}

func (c *countingStore) resetCounts() {
	c.mu.Lock()
	clear(c.upserts)
	c.mu.Unlock()
}

func TestPollerSkipsUnchangedFeedSourceUpserts(t *testing.T) {
	ctx := context.Background()
	ls, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatalf("open local store: %v", err)
	}
	defer func() { _ = ls.Close() }()
	cs := newCountingStore(ls)
	repo := store.NewRepository(cs)

	var (
		mu   sync.Mutex
		mode = "ok"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cur := mode
		mu.Unlock()
		switch cur {
		case "304":
			w.WriteHeader(http.StatusNotModified)
			return
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Fri, 11 Dec 2026 10:00:00 GMT")
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0"><channel><title>Steady Feed</title>
  <item><guid>s1</guid><title>Steady Item</title><link>https://steady.test/1</link><pubDate>Fri, 11 Dec 2026 10:00:00 +0000</pubDate></item>
</channel></rss>`))
	}))
	defer srv.Close()

	src, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      DeterministicSourceID(srv.URL),
		Name:    "Steady Feed",
		URL:     srv.URL,
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	poller := &Poller{
		Repo:              repo,
		AllowPrivateHosts: true,
		Now:               func() time.Time { return now },
	}

	// 1. Initial 200 OK writes feed_sources once and feed_items once.
	cs.resetCounts()
	if _, err := poller.PollSource(ctx, src); err != nil {
		t.Fatalf("initial poll: %v", err)
	}
	if cs.upsertCount(store.CollectionFeedSources) != 1 || cs.upsertCount(store.CollectionFeedItems) != 1 {
		t.Fatalf("expected 1 feed_sources and 1 feed_items upsert on initial 200, got sources=%d items=%d",
			cs.upsertCount(store.CollectionFeedSources), cs.upsertCount(store.CollectionFeedItems))
	}
	if gotTS := poller.LastFetchedAt(src.ID); gotTS != "2026-12-12T10:00:00Z" {
		t.Fatalf("LastFetchedAt() = %q, want 2026-12-12T10:00:00Z", gotTS)
	}

	// 2. Subsequent 304 Not Modified writes 0 feed_sources and 0 feed_items while updating in-memory timestamp.
	mu.Lock()
	mode = "304"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	cs.resetCounts()
	storedSrc, _ := repo.GetFeedSource(ctx, src.ID)
	res304, err := poller.PollSource(ctx, *storedSrc)
	if err != nil || !res304.NotModified {
		t.Fatalf("expected 304 not modified, got res=%+v err=%v", res304, err)
	}
	if cs.upsertCount(store.CollectionFeedSources) != 0 || cs.upsertCount(store.CollectionFeedItems) != 0 {
		t.Fatalf("expected 0 store upserts on 304, got sources=%d items=%d",
			cs.upsertCount(store.CollectionFeedSources), cs.upsertCount(store.CollectionFeedItems))
	}
	if gotTS := poller.LastFetchedAt(src.ID); gotTS != "2026-12-12T10:15:00Z" {
		t.Fatalf("LastFetchedAt() after 304 = %q, want 2026-12-12T10:15:00Z", gotTS)
	}
	overlaid := poller.OverlayLastFetched([]model.FeedSource{*storedSrc})
	if overlaid[0].LastFetchedAt != "2026-12-12T10:15:00Z" || storedSrc.LastFetchedAt != "2026-12-12T10:00:00Z" {
		t.Fatalf("expected OverlayLastFetched to apply in-memory timestamp without mutating stored copy, got overlaid=%q stored=%q",
			overlaid[0].LastFetchedAt, storedSrc.LastFetchedAt)
	}

	// 3. Subsequent 200 OK with unchanged headers/content writes 0 feed_sources and 0 feed_items.
	mu.Lock()
	mode = "ok"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	cs.resetCounts()
	if _, err := poller.PollSource(ctx, *storedSrc); err != nil {
		t.Fatalf("repeat 200 poll: %v", err)
	}
	if cs.upsertCount(store.CollectionFeedSources) != 0 || cs.upsertCount(store.CollectionFeedItems) != 0 {
		t.Fatalf("expected 0 store upserts on unchanged 200, got sources=%d items=%d",
			cs.upsertCount(store.CollectionFeedSources), cs.upsertCount(store.CollectionFeedItems))
	}
	if gotTS := poller.LastFetchedAt(src.ID); gotTS != "2026-12-12T10:30:00Z" {
		t.Fatalf("LastFetchedAt() after unchanged 200 = %q, want 2026-12-12T10:30:00Z", gotTS)
	}

	// 4. First HTTP 500 error writes feed_sources once; repeated identical HTTP 500 writes 0 feed_sources.
	mu.Lock()
	mode = "500"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	cs.resetCounts()
	if _, err := poller.PollSource(ctx, *storedSrc); err == nil {
		t.Fatal("expected error on first 500")
	}
	if cs.upsertCount(store.CollectionFeedSources) != 1 {
		t.Fatalf("expected 1 feed_sources upsert on new error, got %d", cs.upsertCount(store.CollectionFeedSources))
	}
	errSrc, _ := repo.GetFeedSource(ctx, src.ID)
	if !strings.Contains(errSrc.LastError, "500") {
		t.Fatalf("expected persisted LastError with 500, got %q", errSrc.LastError)
	}

	now = now.Add(15 * time.Minute)
	cs.resetCounts()
	if _, err := poller.PollSource(ctx, *errSrc); err == nil {
		t.Fatal("expected error on repeated 500")
	}
	if cs.upsertCount(store.CollectionFeedSources) != 0 {
		t.Fatalf("expected 0 feed_sources upserts on repeated identical error, got %d", cs.upsertCount(store.CollectionFeedSources))
	}
	if gotTS := poller.LastFetchedAt(src.ID); gotTS != "2026-12-12T11:00:00Z" {
		t.Fatalf("LastFetchedAt() after repeated 500 = %q, want 2026-12-12T11:00:00Z", gotTS)
	}

	// 5. Recovery 304 clears LastError with 1 feed_sources upsert.
	mu.Lock()
	mode = "304"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	cs.resetCounts()
	resRecover, err := poller.PollSource(ctx, *errSrc)
	if err != nil || !resRecover.NotModified {
		t.Fatalf("expected 304 recovery, got res=%+v err=%v", resRecover, err)
	}
	if cs.upsertCount(store.CollectionFeedSources) != 1 {
		t.Fatalf("expected 1 feed_sources upsert to clear LastError, got %d", cs.upsertCount(store.CollectionFeedSources))
	}
	clearedSrc, _ := repo.GetFeedSource(ctx, src.ID)
	if clearedSrc.LastError != "" || clearedSrc.LastFetchedAt != "2026-12-12T11:15:00Z" {
		t.Fatalf("expected cleared LastError and updated LastFetchedAt, got %+v", clearedSrc)
	}
}

func TestPollerIgnoresVolatileSummaryScoreChurn(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepo(t)

	var (
		mu          sync.Mutex
		itemTitle   = "Interesting Systems Essay"
		itemSummary = "Article URL: https://example.com/story Comments URL: https://news.example.com/item?id=1 Points: 101 # Comments: 89"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		title := itemTitle
		desc := itemSummary
		mu.Unlock()
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Example Link Feed</title>
  <item>
    <guid>story-1</guid>
    <title>` + title + `</title>
    <link>https://example.com/story</link>
    <description>` + desc + `</description>
    <pubDate>Thu, 17 Dec 2026 10:00:00 +0000</pubDate>
  </item>
</channel></rss>`))
	}))
	defer srv.Close()

	src, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:      DeterministicSourceID(srv.URL),
		Name:    "Example Link Feed",
		URL:     srv.URL,
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertFeedSource: %v", err)
	}

	now := time.Date(2026, 12, 17, 10, 5, 0, 0, time.UTC)
	var emitted []SyncedEvent
	poller := &Poller{
		Repo:              repo,
		AllowPrivateHosts: true,
		Now:               func() time.Time { return now },
		OnSynced: func(_ context.Context, evt SyncedEvent) error {
			emitted = append(emitted, evt)
			return nil
		},
	}

	// 1. Initial poll adds 1 item and emits 1 event.
	res1, err := poller.PollSource(ctx, src)
	if err != nil {
		t.Fatalf("PollSource #1: %v", err)
	}
	if res1.Added != 1 || res1.Updated != 0 || res1.Upserted != 1 {
		t.Fatalf("expected Added=1 on initial poll, got %+v", res1)
	}
	if len(emitted) != 1 {
		t.Fatalf("expected 1 emitted event on initial poll, got %d", len(emitted))
	}

	// 2. Only Points/Comments counts change -> ignored as unchanged with 0 emitted events.
	mu.Lock()
	itemSummary = "Article URL: https://example.com/story Comments URL: https://news.example.com/item?id=1 Points: 250 # Comments: 190"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	emitted = nil

	res2, err := poller.PollSource(ctx, src)
	if err != nil {
		t.Fatalf("PollSource #2: %v", err)
	}
	if res2.Added != 0 || res2.Updated != 0 || res2.Unchanged != 1 || res2.Upserted != 0 {
		t.Fatalf("expected volatile score/comment change to be ignored, got %+v", res2)
	}
	if len(emitted) != 0 {
		t.Fatalf("expected 0 emitted events for volatile score/comment churn, got %+v", emitted)
	}

	// 3. Meaningful non-stats text change still registers as Updated=1 and emits 1 event.
	mu.Lock()
	itemSummary = "Article URL: https://example.com/story Revised note Comments URL: https://news.example.com/item?id=1 Points: 250 # Comments: 190"
	mu.Unlock()
	now = now.Add(15 * time.Minute)
	emitted = nil

	res3, err := poller.PollSource(ctx, src)
	if err != nil {
		t.Fatalf("PollSource #3: %v", err)
	}
	if res3.Added != 0 || res3.Updated != 1 || res3.Upserted != 1 {
		t.Fatalf("expected Updated=1 on non-stats summary change, got %+v", res3)
	}
	if len(emitted) != 1 {
		t.Fatalf("expected 1 emitted event on meaningful update, got %d", len(emitted))
	}
}
