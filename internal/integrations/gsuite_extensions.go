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
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultGoogleMapsMCPURL = "https://mapstools.googleapis.com/mcp"
	gsuiteToolsSuccessTTL   = 5 * time.Minute
	gsuiteToolsErrorTTL     = 15 * time.Second
	gsuiteKeySuccessTTL     = 10 * time.Minute
	gsuiteKeyErrorTTL       = 60 * time.Second
	gsuiteUpstreamTimeout   = 10 * time.Second
	gsuiteMaxHTTPRespBytes  = 4 << 20
)

// OPReadFn resolves a 1Password op:// reference (injected in tests).
type OPReadFn func(ctx context.Context, ref string) (string, error)

// GSuiteExtrasStatus describes Google Maps MCP and Google Flights (fli-mcp) availability inside big-boi-gsuite.
type GSuiteExtrasStatus struct {
	MapsConfigured bool   `json:"mapsConfigured"`
	MapsMCPURL     string `json:"mapsMcpUrl,omitempty"`
	MapsKeySource  string `json:"mapsKeySource,omitempty"` // "env" | "op" | ""
	FlightsFound   bool   `json:"flightsFound"`
	FlightsBinPath string `json:"flightsBinPath,omitempty"`
}

// Close shuts down any active Google Flights stdio child process.
func (c *GSuiteClient) Close() error {
	if c == nil || c.flightsProxy == nil {
		return nil
	}
	return c.flightsProxy.close()
}

// ExtrasStatus inspects Google Maps API key/URL availability and fli-mcp binary detection.
func (c *GSuiteClient) ExtrasStatus(ctx context.Context) GSuiteExtrasStatus {
	mapsURL := c.resolveMapsMCPURL()
	key, src, err := c.resolveMapsAPIKey(ctx)
	flightsBin := c.resolveFlightsMCPBin()
	return GSuiteExtrasStatus{
		MapsConfigured: err == nil && key != "" && mapsURL != "",
		MapsMCPURL:     mapsURL,
		MapsKeySource:  src,
		FlightsFound:   flightsBin != "",
		FlightsBinPath: flightsBin,
	}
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

func (c *GSuiteClient) resolveMapsOPRef() string {
	if c == nil || c.Store == nil {
		return ""
	}
	ref := strings.TrimSpace(c.Store.Defaults().GoogleMapsOPRef)
	if ref == "" || strings.EqualFold(ref, "none") || strings.EqualFold(ref, "disabled") {
		return ""
	}
	return ref
}

func (c *GSuiteClient) resolveMapsAPIKey(ctx context.Context) (key string, source string, err error) {
	if c == nil {
		return "", "", errors.New("gsuite client is not initialized")
	}
	if c.Store != nil {
		if envKey := strings.TrimSpace(c.Store.Defaults().GoogleMapsAPIKey); envKey != "" {
			return envKey, "env", nil
		}
	}
	opRef := c.resolveMapsOPRef()
	if opRef == "" {
		return "", "", errors.New("google maps API key is not configured")
	}
	if c.mapsProxy == nil {
		c.mapsProxy = &googleMapsHTTPProxy{}
	}
	readFn := c.OPReadFn
	if readFn == nil {
		readFn = defaultOPRead
	}
	return c.mapsProxy.getOrResolveKey(ctx, opRef, readFn, c.now())
}

func (c *GSuiteClient) resolveFlightsMCPBin() string {
	if c == nil {
		return ""
	}
	if c.Store != nil {
		custom := strings.TrimSpace(c.Store.Defaults().GoogleFlightsMCPBin)
		if strings.EqualFold(custom, "none") || strings.EqualFold(custom, "disabled") {
			return ""
		}
		if custom != "" {
			expanded := expandHomePath(custom)
			if fileExists(expanded) {
				return expanded
			}
			return ""
		}
	}
	if c.DisableDefaultFlightsLookup {
		return ""
	}
	if found, err := exec.LookPath("fli-mcp"); err == nil && found != "" {
		return found
	}
	for _, candidate := range []string{"~/.local/bin/fli-mcp", "/opt/homebrew/bin/fli-mcp", "/usr/local/bin/fli-mcp"} {
		expanded := expandHomePath(candidate)
		if fileExists(expanded) {
			return expanded
		}
	}
	return ""
}

func (c *GSuiteClient) now() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func defaultOPRead(ctx context.Context, ref string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", errors.New("1Password reference is empty")
	}
	opBin := ""
	if found, err := exec.LookPath("op"); err == nil && found != "" {
		opBin = found
	} else {
		for _, candidate := range []string{"/opt/homebrew/bin/op", "/usr/local/bin/op"} {
			if fileExists(candidate) {
				opBin = candidate
				break
			}
		}
	}
	if opBin == "" {
		return "", errors.New("1Password CLI (op) not found")
	}

	runCtx, cancel := context.WithTimeout(ctx, gsuiteUpstreamTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, opBin, "read", "--no-newline", ref)
	env := os.Environ()
	if strings.TrimSpace(os.Getenv("OP_SERVICE_ACCOUNT_TOKEN")) == "" {
		tokPath := expandHomePath("~/.fleet/op-service-account.token")
		if raw, err := os.ReadFile(tokPath); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				env = append(env, "OP_SERVICE_ACCOUNT_TOKEN="+tok)
			}
		}
	}
	cmd.Env = env

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("op read failed: %s", msg)
	}
	val := strings.TrimSpace(outBuf.String())
	if val == "" {
		return "", errors.New("op read returned empty secret")
	}
	return val, nil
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
		txt, isErr := c.callMCPTool(ctx, name, rawArgs)
		return mcpTextResult(txt, isErr), nil
	}

	target := c.lookupProxiedToolSource(ctx, name)
	switch target {
	case "maps":
		mapsURL := c.resolveMapsMCPURL()
		apiKey, _, err := c.resolveMapsAPIKey(ctx)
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
			return mcpTextResult("fli-mcp binary not found; install fli-mcp or set BIGBOI_GOOGLE_FLIGHTS_MCP_BIN", true), nil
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
	apiKey, _, err := c.resolveMapsAPIKey(ctx)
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
	mu           sync.Mutex
	sessionID    string
	sessionURL   string
	nextID       atomic.Int64
	cachedKey    string
	cachedKeyRef string
	cachedKeyErr error
	keyExpiresAt time.Time

	cacheMu        sync.RWMutex
	tools          []mcpToolDefinition
	toolNames      map[string]bool
	toolsExpiresAt time.Time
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

func (p *googleMapsHTTPProxy) getOrResolveKey(ctx context.Context, opRef string, readFn OPReadFn, now time.Time) (string, string, error) {
	p.mu.Lock()
	if p.cachedKeyRef == opRef && now.Before(p.keyExpiresAt) {
		k, e := p.cachedKey, p.cachedKeyErr
		p.mu.Unlock()
		if e != nil {
			return "", "", e
		}
		return k, "op", nil
	}
	p.mu.Unlock()

	k, err := readFn(ctx, opRef)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cachedKeyRef = opRef
	if err != nil {
		p.cachedKey = ""
		p.cachedKeyErr = err
		p.keyExpiresAt = now.Add(gsuiteKeyErrorTTL)
		return "", "", err
	}
	p.cachedKey = k
	p.cachedKeyErr = nil
	p.keyExpiresAt = now.Add(gsuiteKeySuccessTTL)
	return k, "op", nil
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
