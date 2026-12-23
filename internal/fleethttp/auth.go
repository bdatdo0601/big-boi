// Package fleethttp provides shared HTTP authentication headers for Fleet API clients.
package fleethttp

import (
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

const (
	// HeaderAdminToken authenticates admin requests to Fleet's HTTP API.
	HeaderAdminToken = "X-Fleet-Admin-Token"
	// HeaderEdgeToken authenticates loopback requests to Fleet when strict loopback mode is enabled.
	HeaderEdgeToken = "X-Fleet-Edge-Token"
	// HeaderClientIP carries the verified client IP alongside HeaderEdgeToken.
	HeaderClientIP = "X-Fleet-Client-IP"
	// LoopbackClientIP is the client IP stamped on local loopback requests.
	LoopbackClientIP = "127.0.0.1"
	// DefaultLoopbackPort is Fleet's default loopback API port.
	DefaultLoopbackPort = "7443"
	// DefaultEdgeDir is the root-owned Fleet edge state directory on the lighthouse.
	DefaultEdgeDir = "/etc/fleet/edge"
)

// AttachLoopbackEdgeHeaders attaches X-Fleet-Edge-Token and X-Fleet-Client-IP on plaintext
// loopback requests when a local Fleet edge token is available.
func AttachLoopbackEdgeHeaders(req *http.Request, adminTokenFile string) {
	if req == nil || req.URL == nil {
		return
	}
	if strings.TrimSpace(req.Header.Get(HeaderEdgeToken)) != "" {
		return
	}
	tok := ResolveEdgeToken(req.URL.String(), adminTokenFile)
	if tok == "" {
		return
	}
	req.Header.Set(HeaderEdgeToken, tok)
	if strings.TrimSpace(req.Header.Get(HeaderClientIP)) == "" {
		req.Header.Set(HeaderClientIP, LoopbackClientIP)
	}
}

// ResolveEdgeToken returns the local Fleet edge proxy token for plaintext loopback URLs.
// Host-default token files (/etc/fleet/edge/edge.token and ~/.fleet/edge.token) are only
// consulted for Fleet's default loopback port (7443) so ephemeral test servers never inherit
// host tokens unless FLEET_EDGE_TOKEN, FLEET_EDGE_TOKEN_FILE, or an explicit admin token file
// is configured.
func ResolveEdgeToken(targetURL, adminTokenFile string) string {
	port, ok := plaintextLoopbackPort(targetURL)
	if !ok {
		return ""
	}
	if tok := strings.TrimSpace(os.Getenv("FLEET_EDGE_TOKEN")); tok != "" {
		return tok
	}
	if edgeFile := strings.TrimSpace(os.Getenv("FLEET_EDGE_TOKEN_FILE")); edgeFile != "" {
		return readTrimmedToken(edgeFile)
	}

	var candidates []string
	if envAdminFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE")); envAdminFile != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(envAdminFile), "edge.token"))
	}
	if cleanAdmin := strings.TrimSpace(adminTokenFile); cleanAdmin != "" && cleanAdmin != defaultAdminTokenPath() {
		candidates = append(candidates, filepath.Join(filepath.Dir(cleanAdmin), "edge.token"))
	}
	if port == DefaultLoopbackPort {
		candidates = append(candidates, filepath.Join(DefaultEdgeDir, "edge.token"))
		if def := defaultEdgeTokenPath(); def != "" {
			candidates = append(candidates, def)
		}
		if sudoUser := strings.TrimSpace(os.Getenv("SUDO_USER")); sudoUser != "" && sudoUser != "root" {
			if u, err := user.Lookup(sudoUser); err == nil && strings.TrimSpace(u.HomeDir) != "" {
				candidates = append(candidates, filepath.Join(u.HomeDir, ".fleet", "edge.token"))
			}
		}
	}

	for _, path := range candidates {
		if tok := readTrimmedToken(path); tok != "" {
			return tok
		}
	}
	return ""
}

func plaintextLoopbackPort(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
	default:
		return "", false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	isLoopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if addr, aErr := netip.ParseAddr(host); aErr == nil && addr.Unmap().IsLoopback() {
		isLoopback = true
	}
	if !isLoopback {
		return "", false
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return port, true
}

func defaultAdminTokenPath() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".fleet", "admin.token")
}

func defaultEdgeTokenPath() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".fleet", "edge.token")
}

func readTrimmedToken(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
