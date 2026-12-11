package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExtractTweetIDAndToken(t *testing.T) {
	cases := []struct {
		rawURL string
		wantID string
	}{
		{"https://x.com/datbacdo/status/1579127649900761088", "1579127649900761088"},
		{"https://twitter.com/datbacdo/status/1485379958029668354?s=20", "1485379958029668354"},
		{"https://mobile.twitter.com/i/web/status/1463884024607244298", "1463884024607244298"},
		{"https://www.x.com/user/status/999/photo/1", "999"},
		{"https://bsky.app/profile/user/post/3abc", ""},
		{"https://x.com/datbacdo/status/notanumber", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := ExtractTweetID(tc.rawURL); got != tc.wantID {
			t.Fatalf("ExtractTweetID(%q) = %q, want %q", tc.rawURL, got, tc.wantID)
		}
	}

	tok1 := ComputeSyndicationToken("1579127649900761088")
	tok2 := ComputeSyndicationToken("1579127649900761088")
	if tok1 == "" || tok1 != tok2 {
		t.Fatalf("expected deterministic non-empty syndication token, got %q / %q", tok1, tok2)
	}
}

func TestFetchXPostImages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tweet-result" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("token") == "" {
			t.Fatalf("expected non-empty token query param")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("id") {
		case "1001":
			_, _ = w.Write([]byte(`{
				"__typename": "Tweet",
				"mediaDetails": [
					{"type": "photo", "media_url_https": "https://pbs.twimg.com/media/one.jpg"},
					{"type": "video", "media_url_https": "https://pbs.twimg.com/media/thumb.jpg"},
					{"type": "photo", "media_url_https": "https://pbs.twimg.com/media/two.jpg"}
				],
				"photos": [
					{"url": "https://pbs.twimg.com/media/one.jpg"},
					{"url": "https://pbs.twimg.com/media/three.jpg"}
				]
			}`))
		case "1002":
			_, _ = w.Write([]byte(`{
				"__typename": "Tweet",
				"photos": [{"url": "https://pbs.twimg.com/media/fallback.jpg"}]
			}`))
		case "1003":
			_, _ = w.Write([]byte(`{"__typename": "TweetTombstone"}`))
		case "1004":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	cfg := XPullConfig{BaseURL: srv.URL, HTTPClient: srv.Client()}

	imgs, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1001")
	if err != nil {
		t.Fatalf("FetchXPostImages(1001) failed: %v", err)
	}
	if len(imgs) != 3 || imgs[0] != "https://pbs.twimg.com/media/one.jpg" || imgs[1] != "https://pbs.twimg.com/media/two.jpg" || imgs[2] != "https://pbs.twimg.com/media/three.jpg" {
		t.Fatalf("unexpected deduplicated X images: %+v", imgs)
	}

	fallbackImgs, err := FetchXPostImages(context.Background(), cfg, "https://twitter.com/datbacdo/status/1002")
	if err != nil || len(fallbackImgs) != 1 || fallbackImgs[0] != "https://pbs.twimg.com/media/fallback.jpg" {
		t.Fatalf("unexpected photos fallback: %+v err=%v", fallbackImgs, err)
	}

	tombstone, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1003")
	if err != nil || len(tombstone) != 0 {
		t.Fatalf("expected empty for tombstone, got %+v err=%v", tombstone, err)
	}

	notFound, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1004")
	if err != nil || notFound != nil {
		t.Fatalf("expected nil, nil for 404, got %+v err=%v", notFound, err)
	}

	if _, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1005"); err == nil {
		t.Fatalf("expected error on HTTP 500")
	}
}
