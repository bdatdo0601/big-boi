package integrations

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultGoogleMapsMCPURL     = "https://mapstools.googleapis.com/mcp"
	gsuiteToolsSuccessTTL       = 5 * time.Minute
	gsuiteToolsErrorTTL         = 15 * time.Second
	gsuiteUpstreamTimeout       = 10 * time.Second
	gsuiteFlightsInstallTimeout = 3 * time.Minute
	gsuiteMaxHTTPRespBytes      = 4 << 20
)

// RuntimeInstallFn provisions a Python virtual environment containing fli-mcp (injected in tests).
type RuntimeInstallFn func(ctx context.Context, venvDir string) error

// GSuiteExtrasStatus describes Google Maps MCP, Google Flights (fli-mcp), and Gmail push availability inside big-boi-gsuite.
type GSuiteExtrasStatus struct {
	MapsConfigured     bool   `json:"mapsConfigured"`
	MapsMCPURL         string `json:"mapsMcpUrl,omitempty"`
	MapsKeySource      string `json:"mapsKeySource,omitempty"` // "studio" | "env" | ""
	MapsStudioOverride bool   `json:"mapsStudioOverride"`
	FlightsFound       bool   `json:"flightsFound"`
	FlightsBinPath     string `json:"flightsBinPath,omitempty"`
	FlightsSource      string `json:"flightsSource,omitempty"` // "managed" | "env" | "host" | ""
	FlightsManagedDir  string `json:"flightsManagedDir,omitempty"`
	PushConfigured     bool   `json:"pushConfigured"`
	PubSubTopic        string `json:"pubsubTopic,omitempty"`
	WatchActiveCount   int    `json:"watchActiveCount"`
	NextWatchExpiry    string `json:"nextWatchExpiry,omitempty"`
}

// Close shuts down the Gmail watch supervisor and any active Google Flights stdio child process.
func (c *GSuiteClient) Close() error {
	if c == nil {
		return nil
	}
	c.stopWatchSupervisor()
	if c.flightsProxy == nil {
		return nil
	}
	return c.flightsProxy.close()
}

// ExtrasStatus inspects Google Maps API key/URL availability, fli-mcp runtime detection, and Gmail push watch state.
func (c *GSuiteClient) ExtrasStatus(_ context.Context) GSuiteExtrasStatus {
	mapsURL := c.resolveMapsMCPURL()
	key, keySource, err := c.resolveMapsAPIKey()
	flightsBin, flightsSource := c.resolveFlightsMCPBinWithSource()
	pushCfg, topic, activeWatches, nextExpiry := c.pushStatusSummary()
	return GSuiteExtrasStatus{
		MapsConfigured:     err == nil && key != "" && mapsURL != "",
		MapsMCPURL:         mapsURL,
		MapsKeySource:      keySource,
		MapsStudioOverride: c != nil && c.Store != nil && c.Store.HasStudioGoogleMapsAPIKey(),
		FlightsFound:       flightsBin != "",
		FlightsBinPath:     flightsBin,
		FlightsSource:      flightsSource,
		FlightsManagedDir:  c.managedFlightsVenvDir(),
		PushConfigured:     pushCfg,
		PubSubTopic:        topic,
		WatchActiveCount:   activeWatches,
		NextWatchExpiry:    nextExpiry,
	}
}

// ResetMapsCache clears cached Maps MCP session and tool discovery state so updated credentials take effect immediately.
func (c *GSuiteClient) ResetMapsCache() {
	if c == nil || c.mapsProxy == nil {
		return
	}
	c.mapsProxy.reset()
}

// TestMaps verifies Google Maps MCP connectivity using the currently active API key.
func (c *GSuiteClient) TestMaps(ctx context.Context) (map[string]any, error) {
	if c == nil {
		return nil, errors.New("gsuite client is not initialized")
	}
	c.ResetMapsCache()
	mapsURL := c.resolveMapsMCPURL()
	apiKey, keySource, err := c.resolveMapsAPIKey()
	if err != nil {
		return nil, err
	}
	tools, err := c.mapsProxy.listTools(ctx, defaultHTTPClient(c.HTTPClient), mapsURL, apiKey)
	if err != nil {
		return nil, errors.New(scrubSecret(err.Error(), apiKey))
	}
	c.mapsProxy.storeTools(tools, c.now())
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		if t.Name != "" {
			names = append(names, t.Name)
		}
	}
	return map[string]any{
		"ok":        true,
		"keySource": keySource,
		"mcpUrl":    mapsURL,
		"toolCount": len(names),
		"tools":     names,
	}, nil
}

func (c *GSuiteClient) resolveMapsMCPURL() string {
	if c != nil {
		if c.Store != nil {
			if u := strings.TrimSpace(c.Store.Defaults().GoogleMapsMCPURL); u != "" {
				return u
			}
		}
		if u := strings.TrimSpace(c.MapsMCPURL); u != "" {
			return u
		}
	}
	return defaultGoogleMapsMCPURL
}

func (c *GSuiteClient) resolveMapsAPIKey() (key string, source string, err error) {
	if c == nil || c.Store == nil {
		return "", "", errors.New("gsuite client is not initialized")
	}
	k, src := c.Store.GoogleMapsAPIKey()
	if k == "" {
		return "", "", errors.New("google maps API key is not configured; set BIGBOI_GOOGLE_MAPS_API_KEY in plugin-big-boi or save one in Studio -> Integrations")
	}
	return k, src, nil
}

func (c *GSuiteClient) managedFlightsVenvDir() string {
	if c == nil || c.Store == nil {
		return ""
	}
	dataDir := strings.TrimSpace(c.Store.DataDir())
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "runtimes", "fli-mcp")
}

func (c *GSuiteClient) managedFlightsBinPath() string {
	venvDir := c.managedFlightsVenvDir()
	if venvDir == "" {
		return ""
	}
	return filepath.Join(venvDir, "bin", "fli-mcp")
}

func (c *GSuiteClient) resolveFlightsMCPBin() string {
	binPath, _ := c.resolveFlightsMCPBinWithSource()
	return binPath
}

func (c *GSuiteClient) resolveFlightsMCPBinWithSource() (string, string) {
	if c == nil {
		return "", ""
	}
	if c.Store != nil {
		custom := strings.TrimSpace(c.Store.Defaults().GoogleFlightsMCPBin)
		if strings.EqualFold(custom, "none") || strings.EqualFold(custom, "disabled") {
			return "", ""
		}
		if custom != "" {
			expanded := expandHomePath(custom)
			if fileExists(expanded) {
				return expanded, "env"
			}
			return "", ""
		}
	}
	if managedBin := c.managedFlightsBinPath(); managedBin != "" && fileExists(managedBin) {
		return managedBin, "managed"
	}
	if c.DisableDefaultFlightsLookup {
		return "", ""
	}
	if found, err := exec.LookPath("fli-mcp"); err == nil && found != "" {
		return found, "host"
	}
	for _, candidate := range []string{"~/.local/bin/fli-mcp", "/opt/homebrew/bin/fli-mcp", "/usr/local/bin/fli-mcp"} {
		expanded := expandHomePath(candidate)
		if fileExists(expanded) {
			return expanded, "host"
		}
	}
	return "", ""
}

// InstallFlightsRuntime installs or upgrades flights[mcp] into Big Boi's managed ${DATA_DIR}/runtimes/fli-mcp venv and refreshes tool discovery.
func (c *GSuiteClient) InstallFlightsRuntime(ctx context.Context) (GSuiteExtrasStatus, []string, error) {
	if c == nil {
		return GSuiteExtrasStatus{}, nil, errors.New("gsuite client is not initialized")
	}
	venvDir := c.managedFlightsVenvDir()
	if venvDir == "" {
		return c.ExtrasStatus(ctx), nil, errors.New("cannot install managed fli-mcp runtime without a persistent Big Boi data directory")
	}

	c.flightsInstallMu.Lock()
	defer c.flightsInstallMu.Unlock()

	if c.flightsProxy != nil {
		_ = c.flightsProxy.close()
		c.flightsProxy.clearCache()
	}

	installFn := c.RuntimeInstallFn
	if installFn == nil {
		installFn = defaultInstallFlightsRuntime
	}
	if err := installFn(ctx, venvDir); err != nil {
		return c.ExtrasStatus(ctx), nil, err
	}

	subCtx, cancel := context.WithTimeout(ctx, gsuiteUpstreamTimeout)
	defer cancel()
	tools := c.discoverFlightsTools(subCtx, true)
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		if t.Name != "" {
			names = append(names, t.Name)
		}
	}
	if len(names) == 0 {
		return c.ExtrasStatus(ctx), nil, errors.New("installed fli-mcp runtime, but failed to discover tools from fli-mcp")
	}
	return c.ExtrasStatus(ctx), names, nil
}

// EnsureFlightsRuntime provisions Big Boi's managed fli-mcp venv if it does not yet exist and no explicit override/disable flag is set.
func (c *GSuiteClient) EnsureFlightsRuntime(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.Store != nil && strings.TrimSpace(c.Store.Defaults().GoogleFlightsMCPBin) != "" {
		return nil
	}
	managedBin := c.managedFlightsBinPath()
	if managedBin == "" || fileExists(managedBin) {
		return nil
	}
	_, _, err := c.InstallFlightsRuntime(ctx)
	return err
}

func defaultInstallFlightsRuntime(ctx context.Context, venvDir string) error {
	runCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, gsuiteFlightsInstallTimeout)
		defer cancel()
	}

	pyBin := resolveFlightsPython3()
	if pyBin == "" {
		return errors.New("python3 is required to install Big Boi's managed fli-mcp runtime")
	}
	if err := os.MkdirAll(filepath.Dir(venvDir), 0o755); err != nil {
		return fmt.Errorf("create runtimes dir: %w", err)
	}

	env := augmentedFlightsEnv()
	if uvBin := resolveUVBin(); uvBin != "" {
		if err := runFlightInstallCmd(runCtx, env, uvBin, "venv", "--clear", "--python", pyBin, venvDir); err != nil {
			return fmt.Errorf("uv venv failed: %w", err)
		}
		venvPy := filepath.Join(venvDir, "bin", "python")
		if err := runFlightInstallCmd(runCtx, env, uvBin, "pip", "install", "--python", venvPy, "--upgrade", "flights[mcp]"); err != nil {
			return fmt.Errorf("uv pip install flights[mcp] failed: %w", err)
		}
	} else {
		if err := runFlightInstallCmd(runCtx, env, pyBin, "-m", "venv", "--clear", venvDir); err != nil {
			return fmt.Errorf("python3 -m venv failed: %w", err)
		}
		venvPip := filepath.Join(venvDir, "bin", "pip")
		if err := runFlightInstallCmd(runCtx, env, venvPip, "install", "--upgrade", "flights[mcp]"); err != nil {
			return fmt.Errorf("pip install flights[mcp] failed: %w", err)
		}
	}

	targetBin := filepath.Join(venvDir, "bin", "fli-mcp")
	if !fileExists(targetBin) {
		return fmt.Errorf("fli-mcp binary was not created at %s", targetBin)
	}
	return nil
}

func resolveFlightsPython3() string {
	for _, candidate := range []string{"/opt/homebrew/bin/python3", "/usr/local/bin/python3"} {
		if fileExists(candidate) {
			return candidate
		}
	}
	if found, err := exec.LookPath("python3"); err == nil && found != "" {
		return found
	}
	return ""
}

func resolveUVBin() string {
	for _, candidate := range []string{"~/.local/bin/uv", "/opt/homebrew/bin/uv", "/usr/local/bin/uv"} {
		expanded := expandHomePath(candidate)
		if fileExists(expanded) {
			return expanded
		}
	}
	if found, err := exec.LookPath("uv"); err == nil && found != "" {
		return found
	}
	return ""
}

func runFlightInstallCmd(ctx context.Context, env []string, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		detail := cmp.Or(strings.TrimSpace(errBuf.String()), strings.TrimSpace(outBuf.String()), err.Error())
		if len(detail) > 600 {
			detail = detail[len(detail)-600:]
		}
		return errors.New(detail)
	}
	return nil
}

func (c *GSuiteClient) now() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *GSuiteClient) listMCPTools(ctx context.Context) []mcpToolDefinition {
	core := gsuiteToolCatalog()
	coreNames := make(map[string]bool, len(core))
	for _, t := range core {
		coreNames[t.Name] = true
	}

	var (
		mapsTools    []mcpToolDefinition
		flightsTools []mcpToolDefinition
		wg           sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		subCtx, cancel := context.WithTimeout(ctx, gsuiteUpstreamTimeout)
		defer cancel()
		mapsTools = c.discoverMapsTools(subCtx, false)
	}()
	go func() {
		defer wg.Done()
		subCtx, cancel := context.WithTimeout(ctx, gsuiteUpstreamTimeout)
		defer cancel()
		flightsTools = c.discoverFlightsTools(subCtx, false)
	}()
	wg.Wait()

	merged := make([]mcpToolDefinition, 0, len(core)+len(mapsTools)+len(flightsTools))
	merged = append(merged, core...)

	seen := make(map[string]bool, len(coreNames)+len(mapsTools)+len(flightsTools))
	for k := range coreNames {
		seen[k] = true
	}
	appendFiltered := func(src []mcpToolDefinition) {
		for _, t := range src {
			if t.Name == "" || seen[t.Name] {
				continue
			}
			seen[t.Name] = true
			merged = append(merged, normalizeReadOnlyTool(t))
		}
	}
	appendFiltered(mapsTools)
	appendFiltered(flightsTools)
	return merged
}

func normalizeReadOnlyTool(t mcpToolDefinition) mcpToolDefinition {
	if t.Annotations == nil {
		t.Annotations = &mcpToolAnnotations{ReadOnlyHint: true}
	} else if !t.Annotations.ReadOnlyHint && !t.Annotations.DestructiveHint {
		cp := *t.Annotations
		cp.ReadOnlyHint = true
		t.Annotations = &cp
	}
	return t
}

func (c *GSuiteClient) dispatchMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, *mcpRPCError) {
	if isCoreGSuiteTool(name) {
		if name == "gsuite_list_accounts" {
			txt, isErr := marshalMCPText(map[string]any{
				"accounts": c.Store.ListPublic(ProviderGSuite),
				"extras":   c.ExtrasStatus(ctx),
			})
			return mcpTextResult(txt, isErr), nil
		}
		if name == "gsuite_get_attachment" {
			return c.callGetAttachmentMCP(ctx, rawArgs), nil
		}
		txt, isErr := c.callMCPTool(ctx, name, rawArgs)
		return mcpTextResult(txt, isErr), nil
	}

	target := c.lookupProxiedToolSource(ctx, name)
	switch target {
	case "maps":
		mapsURL := c.resolveMapsMCPURL()
		apiKey, _, err := c.resolveMapsAPIKey()
		if err != nil {
			return mcpTextResult(err.Error(), true), nil
		}
		var args any = map[string]any{}
		if trimmed := bytes.TrimSpace(rawArgs); len(trimmed) > 0 {
			args = json.RawMessage(trimmed)
		}
		rawRes, err := c.mapsProxy.callTool(ctx, defaultHTTPClient(c.HTTPClient), mapsURL, apiKey, name, args)
		if err != nil {
			return mcpTextResult(scrubSecret(err.Error(), apiKey), true), nil
		}
		return json.RawMessage(rawRes), nil
	case "flights":
		binPath := c.resolveFlightsMCPBin()
		if binPath == "" {
			return mcpTextResult("fli-mcp runtime not found; install via Studio -> Integrations or set BIGBOI_GOOGLE_FLIGHTS_MCP_BIN", true), nil
		}
		var args any = map[string]any{}
		if trimmed := bytes.TrimSpace(rawArgs); len(trimmed) > 0 {
			args = json.RawMessage(trimmed)
		}
		rawRes, err := c.flightsProxy.call(ctx, binPath, "tools/call", map[string]any{
			"name":      name,
			"arguments": args,
		})
		if err != nil {
			return mcpTextResult(err.Error(), true), nil
		}
		return json.RawMessage(rawRes), nil
	default:
		return mcpTextResult("unknown tool: "+name, true), nil
	}
}

func isCoreGSuiteTool(name string) bool {
	for _, t := range gsuiteToolCatalog() {
		if t.Name == name {
			return true
		}
	}
	return false
}

func mcpTextResult(txt string, isErr bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": txt}},
		"isError": isErr,
	}
}

func (c *GSuiteClient) lookupProxiedToolSource(ctx context.Context, name string) string {
	if c.mapsProxy != nil && c.mapsProxy.hasTool(name) {
		return "maps"
	}
	if c.flightsProxy != nil && c.flightsProxy.hasTool(name) {
		return "flights"
	}
	// Ensure discovery has run at least once if cache is empty/expired.
	_ = c.listMCPTools(ctx)
	if c.mapsProxy != nil && c.mapsProxy.hasTool(name) {
		return "maps"
	}
	if c.flightsProxy != nil && c.flightsProxy.hasTool(name) {
		return "flights"
	}
	return ""
}

func (c *GSuiteClient) discoverMapsTools(ctx context.Context, force bool) []mcpToolDefinition {
	if c == nil || c.mapsProxy == nil {
		return nil
	}
	now := c.now()
	if !force {
		if cached, ok := c.mapsProxy.cachedTools(now); ok {
			return cached
		}
	}
	mapsURL := c.resolveMapsMCPURL()
	apiKey, _, err := c.resolveMapsAPIKey()
	if err != nil || mapsURL == "" || apiKey == "" {
		c.mapsProxy.storeToolsError(now)
		return nil
	}
	tools, err := c.mapsProxy.listTools(ctx, defaultHTTPClient(c.HTTPClient), mapsURL, apiKey)
	if err != nil {
		c.mapsProxy.storeToolsError(now)
		return nil
	}
	c.mapsProxy.storeTools(tools, now)
	return tools
}

func (c *GSuiteClient) discoverFlightsTools(ctx context.Context, force bool) []mcpToolDefinition {
	if c == nil || c.flightsProxy == nil {
		return nil
	}
	now := c.now()
	if !force {
		if cached, ok := c.flightsProxy.cachedTools(now); ok {
			return cached
		}
	}
	binPath := c.resolveFlightsMCPBin()
	if binPath == "" {
		c.flightsProxy.storeToolsError(now)
		return nil
	}
	rawRes, err := c.flightsProxy.call(ctx, binPath, "tools/list", map[string]any{})
	if err != nil {
		c.flightsProxy.storeToolsError(now)
		return nil
	}
	var decoded struct {
		Tools []mcpToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(rawRes, &decoded); err != nil {
		c.flightsProxy.storeToolsError(now)
		return nil
	}
	c.flightsProxy.storeTools(decoded.Tools, now)
	return decoded.Tools
}

type googleMapsHTTPProxy struct {
	mu         sync.Mutex
	sessionID  string
	sessionURL string
	nextID     atomic.Int64

	cacheMu        sync.RWMutex
	tools          []mcpToolDefinition
	toolNames      map[string]bool
	toolsExpiresAt time.Time
}

func (p *googleMapsHTTPProxy) reset() {
	p.mu.Lock()
	p.sessionID = ""
	p.sessionURL = ""
	p.mu.Unlock()

	p.cacheMu.Lock()
	p.tools = nil
	p.toolNames = nil
	p.toolsExpiresAt = time.Time{}
	p.cacheMu.Unlock()
}

func (p *googleMapsHTTPProxy) cachedTools(now time.Time) ([]mcpToolDefinition, bool) {
	p.cacheMu.RLock()
	defer p.cacheMu.RUnlock()
	if !p.toolsExpiresAt.IsZero() && now.Before(p.toolsExpiresAt) {
		cp := make([]mcpToolDefinition, len(p.tools))
		copy(cp, p.tools)
		return cp, true
	}
	return nil, false
}

func (p *googleMapsHTTPProxy) storeTools(tools []mcpToolDefinition, now time.Time) {
	names := make(map[string]bool, len(tools))
	cp := make([]mcpToolDefinition, 0, len(tools))
	for _, t := range tools {
		if t.Name == "" {
			continue
		}
		names[t.Name] = true
		cp = append(cp, normalizeReadOnlyTool(t))
	}
	p.cacheMu.Lock()
	p.tools = cp
	p.toolNames = names
	p.toolsExpiresAt = now.Add(gsuiteToolsSuccessTTL)
	p.cacheMu.Unlock()
}

func (p *googleMapsHTTPProxy) storeToolsError(now time.Time) {
	p.cacheMu.Lock()
	if p.toolsExpiresAt.IsZero() || now.After(p.toolsExpiresAt) {
		p.toolsExpiresAt = now.Add(gsuiteToolsErrorTTL)
	}
	p.cacheMu.Unlock()
}

func (p *googleMapsHTTPProxy) hasTool(name string) bool {
	p.cacheMu.RLock()
	defer p.cacheMu.RUnlock()
	return p.toolNames[name]
}

func (p *googleMapsHTTPProxy) listTools(ctx context.Context, httpClient *http.Client, endpoint, apiKey string) ([]mcpToolDefinition, error) {
	rawRes, err := p.call(ctx, httpClient, endpoint, apiKey, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Tools []mcpToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(rawRes, &decoded); err != nil {
		return nil, fmt.Errorf("decode google-maps tools/list: %w", err)
	}
	return decoded.Tools, nil
}

func (p *googleMapsHTTPProxy) callTool(ctx context.Context, httpClient *http.Client, endpoint, apiKey, name string, args any) (json.RawMessage, error) {
	return p.call(ctx, httpClient, endpoint, apiKey, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
}

func (p *googleMapsHTTPProxy) call(ctx context.Context, httpClient *http.Client, endpoint, apiKey, method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.sessionURL != endpoint {
		p.sessionID = ""
		p.sessionURL = endpoint
	}
	if p.sessionID == "" {
		if err := p.initializeLocked(ctx, httpClient, endpoint, apiKey); err != nil {
			return nil, err
		}
	}
	res, status, err := p.exchangeLocked(ctx, httpClient, endpoint, apiKey, method, params, true)
	if err != nil && (status == http.StatusNotFound || status == http.StatusBadRequest) && p.sessionID != "" {
		p.sessionID = ""
		if initErr := p.initializeLocked(ctx, httpClient, endpoint, apiKey); initErr != nil {
			return nil, err
		}
		res, _, err = p.exchangeLocked(ctx, httpClient, endpoint, apiKey, method, params, true)
	}
	return res, err
}

func (p *googleMapsHTTPProxy) initializeLocked(ctx context.Context, httpClient *http.Client, endpoint, apiKey string) error {
	_, _, err := p.exchangeLocked(ctx, httpClient, endpoint, apiKey, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "big-boi", "version": "2.0.0"},
	}, true)
	if err != nil {
		return fmt.Errorf("initialize google-maps MCP: %w", err)
	}
	_, _, _ = p.exchangeLocked(ctx, httpClient, endpoint, apiKey, "notifications/initialized", map[string]any{}, false)
	return nil
}

func (p *googleMapsHTTPProxy) exchangeLocked(
	ctx context.Context,
	httpClient *http.Client,
	endpoint, apiKey, method string,
	params any,
	wantID bool,
) (json.RawMessage, int, error) {
	var id int64
	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	if wantID {
		id = p.nextID.Add(1)
		payload["id"] = id
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, 0, errors.New(scrubSecret(err.Error(), apiKey))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-03-26")
	if apiKey != "" {
		req.Header.Set("X-Goog-Api-Key", apiKey)
	}
	if p.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", p.sessionID)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, errors.New(scrubSecret(err.Error(), apiKey))
	}
	defer func() { _ = resp.Body.Close() }()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		p.sessionID = sid
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, gsuiteMaxHTTPRespBytes))
	if err != nil {
		return nil, resp.StatusCode, errors.New(scrubSecret(err.Error(), apiKey))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return nil, resp.StatusCode, errors.New(scrubSecret(fmt.Sprintf("google-maps MCP HTTP %d: %s", resp.StatusCode, msg), apiKey))
	}
	if !wantID {
		return nil, resp.StatusCode, nil
	}

	rpcBytes := body
	if mt, _, mErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); mErr == nil && strings.EqualFold(mt, "text/event-stream") {
		extracted, sErr := extractSSEJSONRPC(body, id)
		if sErr != nil {
			return nil, resp.StatusCode, errors.New(scrubSecret(sErr.Error(), apiKey))
		}
		rpcBytes = extracted
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *mcpRPCError    `json:"error"`
	}
	if err := json.Unmarshal(rpcBytes, &rpcResp); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("decode google-maps MCP response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, resp.StatusCode, errors.New(scrubSecret(fmt.Sprintf("google-maps MCP error (%d): %s", rpcResp.Error.Code, rpcResp.Error.Message), apiKey))
	}
	return rpcResp.Result, resp.StatusCode, nil
}

func extractSSEJSONRPC(body []byte, wantID int64) ([]byte, error) {
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64*1024), gsuiteMaxHTTPRespBytes)
	var dataLines []string
	checkBlock := func() ([]byte, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		joined := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = nil
		if joined == "" || joined == "[DONE]" {
			return nil, false
		}
		var probe struct {
			ID *int64 `json:"id"`
		}
		if json.Unmarshal([]byte(joined), &probe) == nil && probe.ID != nil && *probe.ID == wantID {
			return []byte(joined), true
		}
		return nil, false
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if matched, ok := checkBlock(); ok {
				return matched, nil
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimSpace(rest))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read MCP SSE stream: %w", err)
	}
	if matched, ok := checkBlock(); ok {
		return matched, nil
	}
	return nil, errors.New("no matching JSON-RPC response in SSE stream")
}

func scrubSecret(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[REDACTED]")
}

type googleFlightsStdioProxy struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	binPath string
	stdin   io.WriteCloser
	scanner *bufio.Scanner
	nextID  atomic.Int64

	cacheMu        sync.RWMutex
	tools          []mcpToolDefinition
	toolNames      map[string]bool
	toolsExpiresAt time.Time
}

func (p *googleFlightsStdioProxy) clearCache() {
	p.cacheMu.Lock()
	p.tools = nil
	p.toolNames = nil
	p.toolsExpiresAt = time.Time{}
	p.cacheMu.Unlock()
}

func (p *googleFlightsStdioProxy) cachedTools(now time.Time) ([]mcpToolDefinition, bool) {
	p.cacheMu.RLock()
	defer p.cacheMu.RUnlock()
	if !p.toolsExpiresAt.IsZero() && now.Before(p.toolsExpiresAt) {
		cp := make([]mcpToolDefinition, len(p.tools))
		copy(cp, p.tools)
		return cp, true
	}
	return nil, false
}

func (p *googleFlightsStdioProxy) storeTools(tools []mcpToolDefinition, now time.Time) {
	names := make(map[string]bool, len(tools))
	cp := make([]mcpToolDefinition, 0, len(tools))
	for _, t := range tools {
		if t.Name == "" {
			continue
		}
		names[t.Name] = true
		cp = append(cp, normalizeReadOnlyTool(t))
	}
	p.cacheMu.Lock()
	p.tools = cp
	p.toolNames = names
	p.toolsExpiresAt = now.Add(gsuiteToolsSuccessTTL)
	p.cacheMu.Unlock()
}

func (p *googleFlightsStdioProxy) storeToolsError(now time.Time) {
	p.cacheMu.Lock()
	if p.toolsExpiresAt.IsZero() || now.After(p.toolsExpiresAt) {
		p.toolsExpiresAt = now.Add(gsuiteToolsErrorTTL)
	}
	p.cacheMu.Unlock()
}

func (p *googleFlightsStdioProxy) hasTool(name string) bool {
	p.cacheMu.RLock()
	defer p.cacheMu.RUnlock()
	return p.toolNames[name]
}

func (p *googleFlightsStdioProxy) closeLocked() error {
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
		p.cmd = nil
	}
	p.binPath = ""
	p.scanner = nil
	return nil
}

func (p *googleFlightsStdioProxy) close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closeLocked()
}

func (p *googleFlightsStdioProxy) ensureStartedLocked(ctx context.Context, binPath string) error {
	if p.cmd != nil && p.stdin != nil && p.scanner != nil && p.binPath == binPath {
		return nil
	}
	_ = p.closeLocked()

	cmd := exec.Command(binPath)
	cmd.Env = augmentedFlightsEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start fli-mcp: %w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	p.cmd = cmd
	p.binPath = binPath
	p.stdin = stdin
	p.scanner = scanner

	if _, err := p.exchangeLocked(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "big-boi", "version": "2.0.0"},
	}); err != nil {
		_ = p.closeLocked()
		return fmt.Errorf("initialize fli-mcp: %w", err)
	}
	_ = p.notifyLocked("notifications/initialized", map[string]any{})
	return nil
}

func augmentedFlightsEnv() []string {
	env := os.Environ()
	extraDirs := []string{
		expandHomePath("~/.local/bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
	}
	curPath := os.Getenv("PATH")
	var missing []string
	for _, d := range extraDirs {
		if d == "" {
			continue
		}
		if !strings.Contains(curPath, d) {
			missing = append(missing, d)
		}
	}
	if len(missing) == 0 {
		return env
	}
	newPath := strings.Join(missing, string(os.PathListSeparator))
	if curPath != "" {
		newPath += string(os.PathListSeparator) + curPath
	}
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			out = append(out, "PATH="+newPath)
			replaced = true
		} else {
			out = append(out, kv)
		}
	}
	if !replaced {
		out = append(out, "PATH="+newPath)
	}
	return out
}

func (p *googleFlightsStdioProxy) notifyLocked(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *googleFlightsStdioProxy) exchangeLocked(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := p.nextID.Add(1)
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := p.stdin.Write(append(b, '\n')); err != nil {
		return nil, err
	}

	type scanResult struct {
		res json.RawMessage
		err error
	}
	ch := make(chan scanResult, 1)
	scanner := p.scanner
	go func() {
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var resp struct {
				ID     *int64          `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *mcpRPCError    `json:"error"`
			}
			if json.Unmarshal(line, &resp) != nil || resp.ID == nil || *resp.ID != id {
				continue
			}
			if resp.Error != nil {
				ch <- scanResult{err: fmt.Errorf("fli-mcp error (%d): %s", resp.Error.Code, resp.Error.Message)}
				return
			}
			ch <- scanResult{res: resp.Result}
			return
		}
		if sErr := scanner.Err(); sErr != nil {
			ch <- scanResult{err: sErr}
			return
		}
		ch <- scanResult{err: io.EOF}
	}()

	select {
	case <-ctx.Done():
		_ = p.closeLocked()
		<-ch
		return nil, cmp.Or(ctx.Err(), context.DeadlineExceeded)
	case r := <-ch:
		return r.res, r.err
	}
}

func (p *googleFlightsStdioProxy) call(ctx context.Context, binPath, method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.ensureStartedLocked(ctx, binPath); err != nil {
		return nil, err
	}
	res, err := p.exchangeLocked(ctx, method, params)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		_ = p.closeLocked()
		if sErr := p.ensureStartedLocked(ctx, binPath); sErr != nil {
			return nil, err
		}
		return p.exchangeLocked(ctx, method, params)
	}
	return res, nil
}
