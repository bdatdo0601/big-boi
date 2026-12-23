package fleethttp

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestAttachLoopbackEdgeHeadersEnvAndSchemes(t *testing.T) {
	t.Setenv("FLEET_EDGE_TOKEN", "edge-secret-1")
	t.Setenv("FLEET_EDGE_TOKEN_FILE", "")
	t.Setenv("FLEET_ADMIN_TOKEN_FILE", "")

	for _, target := range []string{
		"http://127.0.0.1:7443/v1/plugins/big-boi/store/posts",
		"http://localhost:54321/v1/overview",
		"http://[::1]:7443/v1/auth/jwks",
	} {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", target, err)
		}
		AttachLoopbackEdgeHeaders(req, "")
		if got := req.Header.Get(HeaderEdgeToken); got != "edge-secret-1" {
			t.Fatalf("target %q: expected %s=edge-secret-1, got %q", target, HeaderEdgeToken, got)
		}
		if got := req.Header.Get(HeaderClientIP); got != LoopbackClientIP {
			t.Fatalf("target %q: expected %s=%s, got %q", target, HeaderClientIP, LoopbackClientIP, got)
		}
	}

	for _, target := range []string{
		"https://fleet.example.com/v1/plugins/big-boi/store/posts",
		"https://127.0.0.1:7443/v1/plugins/big-boi/store/posts",
		"http://10.213.0.1:7443/v1/overview",
	} {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", target, err)
		}
		AttachLoopbackEdgeHeaders(req, "")
		if got := req.Header.Get(HeaderEdgeToken); got != "" {
			t.Fatalf("target %q: expected empty %s, got %q", target, HeaderEdgeToken, got)
		}
		if got := req.Header.Get(HeaderClientIP); got != "" {
			t.Fatalf("target %q: expected empty %s, got %q", target, HeaderClientIP, got)
		}
	}
}

func TestResolveEdgeTokenFilePriorityAndDefaultPortGuard(t *testing.T) {
	homeDir := t.TempDir()
	fleetDir := filepath.Join(homeDir, ".fleet")
	if err := os.MkdirAll(fleetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fleetDir, "edge.token"), []byte("home-edge-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("SUDO_USER", "")
	t.Setenv("FLEET_EDGE_TOKEN", "")
	t.Setenv("FLEET_EDGE_TOKEN_FILE", "")
	t.Setenv("FLEET_ADMIN_TOKEN_FILE", "")

	// Default port 7443 reads ~/.fleet/edge.token.
	if got := ResolveEdgeToken("http://127.0.0.1:7443/v1/plugins/big-boi/store/posts", ""); got != "home-edge-tok" {
		t.Fatalf("expected home-edge-tok on port 7443, got %q", got)
	}

	// Ephemeral loopback port does not inherit ~/.fleet/edge.token.
	if got := ResolveEdgeToken("http://127.0.0.1:54321/v1/plugins/big-boi/store/posts", filepath.Join(fleetDir, "admin.token")); got != "" {
		t.Fatalf("expected empty token on ephemeral port, got %q", got)
	}

	// Explicit FLEET_ADMIN_TOKEN_FILE allows sibling edge.token on any loopback port.
	customDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(customDir, "edge.token"), []byte("sibling-edge-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLEET_ADMIN_TOKEN_FILE", filepath.Join(customDir, "admin.token"))
	if got := ResolveEdgeToken("http://127.0.0.1:54321/v1/plugins/big-boi/store/posts", ""); got != "sibling-edge-tok" {
		t.Fatalf("expected sibling-edge-tok from FLEET_ADMIN_TOKEN_FILE dir, got %q", got)
	}

	// Explicit FLEET_EDGE_TOKEN_FILE takes precedence over sibling token.
	explicitFile := filepath.Join(t.TempDir(), "custom.edge.token")
	if err := os.WriteFile(explicitFile, []byte("explicit-file-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLEET_EDGE_TOKEN_FILE", explicitFile)
	if got := ResolveEdgeToken("http://127.0.0.1:54321/v1/plugins/big-boi/store/posts", ""); got != "explicit-file-tok" {
		t.Fatalf("expected explicit-file-tok from FLEET_EDGE_TOKEN_FILE, got %q", got)
	}
}

func TestAttachLoopbackEdgeHeadersPreservesExisting(t *testing.T) {
	t.Setenv("FLEET_EDGE_TOKEN", "env-tok")
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:7443/v1/overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(HeaderEdgeToken, "caller-tok")
	req.Header.Set(HeaderClientIP, "10.213.0.2")
	AttachLoopbackEdgeHeaders(req, "")
	if got := req.Header.Get(HeaderEdgeToken); got != "caller-tok" {
		t.Fatalf("expected caller-tok preserved, got %q", got)
	}
	if got := req.Header.Get(HeaderClientIP); got != "10.213.0.2" {
		t.Fatalf("expected 10.213.0.2 preserved, got %q", got)
	}
}
