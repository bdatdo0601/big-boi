package model

import (
	"net/url"
	"strings"
)

var trackingQueryParams = map[string]bool{
	"fbclid":  true,
	"gclid":   true,
	"mc_cid":  true,
	"mc_eid":  true,
	"ref_src": true,
	"ref_url": true,
	"si":      true,
	"s":       true,
}

func isYouTubeHost(host string) bool {
	return host == "youtu.be" || host == "youtube.com" || strings.HasSuffix(host, ".youtube.com")
}

// NormalizeReferenceURL canonicalizes a bookmark URL by trimming whitespace,
// lowercasing scheme/host, stripping default ports, removing tracking query params,
// and dropping trailing slashes.
func NormalizeReferenceURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(trimmed, "/")
	}

	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		parsed.Host = host + ":" + port
	} else {
		parsed.Host = host
	}
	parsed.Scheme = scheme

	if parsed.RawQuery != "" {
		q := parsed.Query()
		yt := isYouTubeHost(host)
		for key := range q {
			lowerKey := strings.ToLower(key)
			if strings.HasPrefix(lowerKey, "utm_") || trackingQueryParams[lowerKey] || (lowerKey == "t" && !yt) {
				q.Del(key)
			}
		}
		parsed.RawQuery = q.Encode()
	}

	if parsed.Path == "/" {
		parsed.Path = ""
	} else if len(parsed.Path) > 1 {
		parsed.Path = strings.TrimRight(parsed.Path, "/")
	}
	parsed.RawPath = ""

	return parsed.String()
}
