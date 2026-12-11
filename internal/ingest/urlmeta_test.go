package ingest

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "  HTTPS://Example.COM:443/docs/intro/?utm_source=x&utm_medium=social&fbclid=123&page=2 ",
			want: "https://example.com/docs/intro?page=2",
		},
		{
			in:   "https://example.com/",
			want: "https://example.com",
		},
		{
			in:   "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=42&si=abc123",
			want: "https://www.youtube.com/watch?t=42&v=dQw4w9WgXcQ",
		},
		{
			in:   "https://example.com/post?t=999&ref_src=twsrc",
			want: "https://example.com/post",
		},
	}

	for _, tc := range cases {
		got := NormalizeURL(tc.in)
		if got != tc.want {
			t.Fatalf("NormalizeURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExtractHTMLMetadataWithURL(t *testing.T) {
	htmlBody := `<!doctype html>
<html>
<head>
  <title>Noisy Site Name — Cool Article</title>
  <meta property="og:title" content="Cool Article" />
  <meta name="description" content="Concise summary of Cool Article." />
  <meta property="og:site_name" content="Example Engineering" />
  <meta property="og:image" content="/assets/cover.png" />
  <meta name="keywords" content="Go, WebAssembly, Performance" />
  <meta property="article:tag" content="Systems" />
  <link rel="canonical" href="https://example.com/blog/cool-article?utm_source=rss" />
  <link rel="icon" href="/icons/favicon-32.png" />
  <script type="application/ld+json">{"@type":"TechArticle","keywords":["Compiler","Go"]}</script>
</head>
<body>
  <nav>Home About Contact</nav>
  <main><p>Hello world from the article body. It has real substance.</p></main>
  <script>console.log("ignored");</script>
</body>
</html>`

	meta := ExtractHTMLMetadataWithURL(htmlBody, "https://example.com/blog/cool-article")
	if meta.Title != "Cool Article" {
		t.Fatalf("expected og:title, got %q", meta.Title)
	}
	if meta.Description != "Concise summary of Cool Article." {
		t.Fatalf("unexpected description: %q", meta.Description)
	}
	if meta.SiteName != "Example Engineering" {
		t.Fatalf("unexpected siteName: %q", meta.SiteName)
	}
	if meta.ImageURL != "https://example.com/assets/cover.png" {
		t.Fatalf("expected resolved imageURL, got %q", meta.ImageURL)
	}
	if meta.FaviconURL != "https://example.com/icons/favicon-32.png" {
		t.Fatalf("expected resolved faviconURL, got %q", meta.FaviconURL)
	}
	if meta.CanonicalURL != "https://example.com/blog/cool-article" {
		t.Fatalf("expected stripped canonical URL, got %q", meta.CanonicalURL)
	}
	if meta.ContentKind != "article" {
		t.Fatalf("expected contentKind=article from JSON-LD, got %q", meta.ContentKind)
	}
	if !strings.Contains(meta.Excerpt, "Hello world from the article body.") {
		t.Fatalf("expected excerpt to contain article body, got %q", meta.Excerpt)
	}
	if strings.Contains(meta.Excerpt, "console.log") || strings.Contains(meta.Excerpt, "Home About Contact") {
		t.Fatalf("expected script/nav stripped from excerpt, got %q", meta.Excerpt)
	}
	if len(meta.Keywords) < 4 {
		t.Fatalf("expected combined keywords from meta + JSON-LD, got %+v", meta.Keywords)
	}
}

func TestResolveURLMetadataAdapters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sample/tool":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"full_name":"sample/tool","description":"Fast Go CLI","html_url":"https://github.com/sample/tool","language":"Go","topics":["cli","devtools"]}`))
		case "/oembed":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"title":"Systems Talk","author_name":"Sample Speaker","thumbnail_url":"https://i.ytimg.com/vi/abc/hqdefault.jpg"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prevGH := githubAPIBaseURL
	prevYT := youtubeOEmbedURL
	githubAPIBaseURL = srv.URL
	youtubeOEmbedURL = srv.URL + "/oembed"
	defer func() {
		githubAPIBaseURL = prevGH
		youtubeOEmbedURL = prevYT
	}()

	ghMeta := ResolveURLMetadata(context.Background(), "https://github.com/sample/tool?utm_source=hn", srv.Client())
	if ghMeta.Title != "sample/tool" || ghMeta.ContentKind != "repo" || ghMeta.SiteName != "GitHub" {
		t.Fatalf("unexpected GitHub metadata: %+v", ghMeta)
	}
	if len(ghMeta.Keywords) != 3 {
		t.Fatalf("expected language + 2 topics, got %+v", ghMeta.Keywords)
	}

	ytMeta := ResolveURLMetadata(context.Background(), "https://www.youtube.com/watch?v=abc123&si=track", srv.Client())
	if ytMeta.Title != "Systems Talk" || ytMeta.ContentKind != "video" || ytMeta.SiteName != "YouTube" {
		t.Fatalf("unexpected YouTube metadata: %+v", ytMeta)
	}
	if ytMeta.Description != "Video by Sample Speaker" {
		t.Fatalf("unexpected YouTube description: %q", ytMeta.Description)
	}
}

func TestURLMetaSSRFProtectionAndImageSchemeValidation(t *testing.T) {
	// Blocked IP ranges.
	blocked := []string{
		"127.0.0.1",
		"::1",
		"10.0.0.1",
		"172.16.5.4",
		"192.168.1.1",
		"fc00::1",
		"169.254.169.254",
		"fe80::1",
		"100.64.0.1",
		"0.0.0.0",
		"224.0.0.1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil || !isBlockedSSRFIP(ip) {
			t.Fatalf("expected %s to be blocked by SSRF IP check", raw)
		}
	}
	if ip := net.ParseIP("93.184.216.34"); !isBlockedSSRFIP(ip) == false {
		t.Fatalf("expected public IP 93.184.216.34 to be allowed")
	}

	// Default client refuses loopback httptest server.
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<title>Internal Secret</title>`))
	}))
	defer localSrv.Close()

	meta := ResolveURLMetadata(context.Background(), localSrv.URL, nil)
	if meta.Title != "" {
		t.Fatalf("expected SSRF default client to block loopback fetch, got title=%q", meta.Title)
	}

	// Redirect to loopback or file:// is blocked by CheckRedirect on safe client.
	safeClient := newSafeURLMetaHTTPClient()
	reqRedirectLoopback, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/secret", nil)
	if err := safeClient.CheckRedirect(reqRedirectLoopback, []*http.Request{reqRedirectLoopback}); err == nil {
		t.Fatal("expected CheckRedirect to block redirect to loopback IP")
	}
	reqRedirectFile, _ := http.NewRequest(http.MethodGet, "file:///etc/passwd", nil)
	if err := safeClient.CheckRedirect(reqRedirectFile, []*http.Request{reqRedirectFile}); err == nil {
		t.Fatal("expected CheckRedirect to block redirect to file://")
	}

	// og:image / twitter:image reject non-http(s) schemes.
	unsafeHTML := `<html><head>
		<meta property="og:image" content="javascript:alert(1)" />
		<meta name="twitter:image" content="data:image/svg+xml,<svg/>" />
	</head></html>`
	unsafeMeta := ExtractHTMLMetadataWithURL(unsafeHTML, "https://example.com/post")
	if unsafeMeta.ImageURL != "" {
		t.Fatalf("expected javascript:/data: image URLs rejected, got %q", unsafeMeta.ImageURL)
	}
}
