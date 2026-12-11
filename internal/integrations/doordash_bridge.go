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
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DoorDashExecFn runs an external CLI binary (injected in tests).
type DoorDashExecFn func(ctx context.Context, bin string, args []string, extraEnv []string) (stdout, stderr string, err error)

// DoorDashCLIStatus describes detected local dd-cli, Keychain bridge socket, and doordash-mcp wrapper state.
type DoorDashCLIStatus struct {
	CLIFound        bool   `json:"cliFound"`
	CLIPath         string `json:"cliPath,omitempty"`
	BridgeConnected bool   `json:"bridgeConnected"`
	BridgeSocket    string `json:"bridgeSocket,omitempty"`
	MCPWrapperFound bool   `json:"mcpWrapperFound"`
	MCPWrapperPath  string `json:"mcpWrapperPath,omitempty"`
}

// DoorDashAuthStartResult holds the URL returned by `dd-cli export-token --start`.
type DoorDashAuthStartResult struct {
	AuthorizeURL string `json:"authorizeUrl"`
	AccountID    string `json:"accountId"`
	Label        string `json:"label"`
}

func defaultDoorDashExec(ctx context.Context, bin string, args []string, extraEnv []string) (string, string, error) {
	runCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(runCtx, bin, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

func expandHomePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if trimmed == "~" {
				return home
			}
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func (c *DoorDashClient) resolveDDCLIBin() string {
	if c != nil && c.Store != nil {
		if custom := expandHomePath(c.Store.Defaults().DoorDashCLIBin); custom != "" {
			if fileExists(custom) {
				return custom
			}
		}
	}
	if found, err := exec.LookPath("dd-cli"); err == nil && found != "" {
		return found
	}
	for _, candidate := range []string{"~/.local/bin/dd-cli", "/opt/homebrew/bin/dd-cli", "/usr/local/bin/dd-cli"} {
		expanded := expandHomePath(candidate)
		if fileExists(expanded) {
			return expanded
		}
	}
	return ""
}

func (c *DoorDashClient) resolveBridgeSocket() string {
	if c != nil && c.Store != nil {
		if custom := expandHomePath(c.Store.Defaults().DoorDashBridgeSocket); custom != "" {
			return custom
		}
	}
	return expandHomePath("~/.doordash-mcp/bridge.sock")
}

func (c *DoorDashClient) resolveMCPWrapperEntry() string {
	if c != nil && c.Store != nil {
		if custom := expandHomePath(c.Store.Defaults().DoorDashMCPEntry); custom != "" {
			if fileExists(custom) {
				return custom
			}
			return ""
		}
	}
	defaultPath := expandHomePath("~/workspace/doordash-mcp/dist/index.js")
	if fileExists(defaultPath) {
		return defaultPath
	}
	return ""
}

func (c *DoorDashClient) resolveTokenFile() string {
	if c != nil && c.Store != nil {
		if custom := expandHomePath(c.Store.Defaults().DoorDashTokenFile); custom != "" {
			return custom
		}
	}
	return expandHomePath("~/.doordash-mcp/token")
}

func newUnixSocketHTTPClient(sockPath string, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", sockPath)
			},
		},
	}
}

func checkBridgeHealth(ctx context.Context, sockPath string) bool {
	if sockPath == "" {
		return false
	}
	info, err := os.Stat(sockPath)
	if err != nil || (info.Mode()&os.ModeSocket == 0 && info.Mode().IsRegular()) {
		return false
	}
	client := newUnixSocketHTTPClient(sockPath, time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func execViaBridge(ctx context.Context, sockPath string, args []string, envToken string) (map[string]any, error) {
	bodyBytes, err := json.Marshal(map[string]any{
		"args":      args,
		"envToken":  envToken,
		"timeoutMs": 15000,
	})
	if err != nil {
		return nil, err
	}
	client := newUnixSocketHTTPClient(sockPath, 15*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/exec", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("doordash bridge request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var parsed struct {
		OK      bool   `json:"ok"`
		Stdout  string `json:"stdout"`
		Stderr  string `json:"stderr"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode bridge response (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !parsed.OK {
		detail := cmp.Or(strings.TrimSpace(parsed.Error), strings.TrimSpace(parsed.Message), strings.TrimSpace(parsed.Stderr))
		return nil, fmt.Errorf("dd-cli bridge auth check failed: %s", cmp.Or(detail, "unknown error"))
	}
	var statusPayload map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(parsed.Stdout)), &statusPayload) != nil {
		statusPayload = map[string]any{"raw": strings.TrimSpace(parsed.Stdout)}
	}
	return statusPayload, nil
}

// CLIStatus inspects local dd-cli, Keychain bridge socket, and doordash-mcp wrapper availability.
func (c *DoorDashClient) CLIStatus(ctx context.Context) DoorDashCLIStatus {
	cliPath := c.resolveDDCLIBin()
	sockPath := c.resolveBridgeSocket()
	bridgeOK := checkBridgeHealth(ctx, sockPath)
	wrapperPath := c.resolveMCPWrapperEntry()

	out := DoorDashCLIStatus{
		CLIFound:        cliPath != "",
		CLIPath:         cliPath,
		BridgeConnected: bridgeOK,
		MCPWrapperFound: wrapperPath != "",
		MCPWrapperPath:  wrapperPath,
	}
	if bridgeOK || sockPath != "" {
		out.BridgeSocket = sockPath
	}
	return out
}

// StartCLISignIn launches `dd-cli --json-output export-token --start` to obtain an interactive DoorDash sign-in URL.
func (c *DoorDashClient) StartCLISignIn(ctx context.Context, accountID, label string) (DoorDashAuthStartResult, error) {
	cliPath := c.resolveDDCLIBin()
	if cliPath == "" {
		return DoorDashAuthStartResult{}, errors.New("dd-cli binary not found on lighthouse; install dd-cli or set BIGBOI_DD_CLI_BIN")
	}
	execFn := c.execRunner()
	stdout, stderr, err := execFn(ctx, cliPath, []string{"--json-output", "export-token", "--start"}, nil)
	if err != nil {
		return DoorDashAuthStartResult{}, fmt.Errorf("dd-cli sign-in start failed: %s", cmp.Or(strings.TrimSpace(stderr), err.Error()))
	}
	authURL := extractDoorDashAuthURL(stdout, stderr)
	if authURL == "" {
		return DoorDashAuthStartResult{}, errors.New("dd-cli did not return a sign-in URL")
	}
	cleanID := cmp.Or(strings.TrimSpace(accountID), "personal")
	cleanLabel := cmp.Or(strings.TrimSpace(label), "DoorDash ("+cleanID+")")
	return DoorDashAuthStartResult{
		AuthorizeURL: authURL,
		AccountID:    cleanID,
		Label:        cleanLabel,
	}, nil
}

// FinishCLISignIn completes `dd-cli --json-output export-token --finish <callbackURL>` and saves the encrypted account.
func (c *DoorDashClient) FinishCLISignIn(ctx context.Context, accountID, label, callbackURL string) (Account, error) {
	if c == nil || c.Store == nil {
		return Account{}, errors.New("doordash client is not initialized")
	}
	cleanCB := strings.TrimSpace(callbackURL)
	if cleanCB == "" || (!strings.HasPrefix(cleanCB, "https://") && !strings.HasPrefix(cleanCB, "http://") && !strings.HasPrefix(cleanCB, "doordash://")) {
		return Account{}, errors.New("callbackUrl must be the full http://, https://, or doordash:// callback URL")
	}
	cliPath := c.resolveDDCLIBin()
	if cliPath == "" {
		return Account{}, errors.New("dd-cli binary not found on lighthouse")
	}
	execFn := c.execRunner()
	stdout, stderr, err := execFn(ctx, cliPath, []string{"--json-output", "export-token", "--finish", cleanCB}, nil)
	if err != nil {
		return Account{}, fmt.Errorf("dd-cli sign-in completion failed: %s", cmp.Or(strings.TrimSpace(stderr), err.Error()))
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &parsed); err != nil {
		return Account{}, fmt.Errorf("parse dd-cli token output: %w", err)
	}
	tok := strings.TrimSpace(parsed.AccessToken)
	if tok == "" {
		return Account{}, errors.New("dd-cli did not return an access_token")
	}

	cleanID := cmp.Or(strings.TrimSpace(accountID), "personal")
	cleanLabel := cmp.Or(strings.TrimSpace(label), "DoorDash ("+cleanID+")")
	saved, err := c.Store.Upsert(Account{
		ID:          cleanID,
		Provider:    ProviderDoorDash,
		Label:       cleanLabel,
		Enabled:     true,
		APIKey:      tok,
		TokenExpiry: strings.TrimSpace(parsed.ExpiresAt),
	})
	if err != nil {
		return Account{}, err
	}
	if saved.Default {
		if tokFile := c.resolveTokenFile(); tokFile != "" {
			if dirErr := os.MkdirAll(filepath.Dir(tokFile), 0o700); dirErr == nil {
				tmp := tokFile + ".tmp"
				if wErr := os.WriteFile(tmp, []byte(tok+"\n"), 0o600); wErr == nil {
					_ = os.Rename(tmp, tokFile)
				}
			}
		}
	}
	return saved, nil
}

func extractDoorDashAuthURL(stdout, stderr string) string {
	var obj map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(stdout)), &obj) == nil {
		for _, k := range []string{"authorizeUrl", "authorize_url", "auth_url", "login_url", "verification_uri", "url"} {
			if u, _ := obj[k].(string); strings.HasPrefix(strings.TrimSpace(u), "https://") || strings.HasPrefix(strings.TrimSpace(u), "http://") {
				return strings.TrimSpace(u)
			}
		}
	}
	for _, field := range strings.Fields(stdout + " " + stderr) {
		trimmed := strings.Trim(field, `"',()<>`)
		if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
			return trimmed
		}
	}
	return ""
}

// Close stops any active child doordash-mcp stdio proxy cleanly.
func (c *DoorDashClient) Close() error {
	if c == nil || c.stdioProxy == nil {
		return nil
	}
	return c.stdioProxy.close()
}

type doorDashStdioProxy struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
	nextID  atomic.Int64
}

func (p *doorDashStdioProxy) closeLocked() error {
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
		p.cmd = nil
	}
	p.scanner = nil
	return nil
}

func (p *doorDashStdioProxy) close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closeLocked()
}

func (p *doorDashStdioProxy) ensureStartedLocked(wrapperPath string, extraEnv []string) error {
	if p.cmd != nil && p.stdin != nil && p.scanner != nil {
		return nil
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		return errors.New("node runtime is required for doordash-mcp wrapper")
	}
	cmd := exec.Command(nodeBin, wrapperPath)
	cmd.Env = append(os.Environ(), extraEnv...)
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
		return fmt.Errorf("start doordash-mcp wrapper: %w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	p.cmd = cmd
	p.stdin = stdin
	p.scanner = scanner

	if _, err := p.exchangeLocked("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "big-boi", "version": "2.0.0"},
	}); err != nil {
		_ = p.closeLocked()
		return fmt.Errorf("initialize doordash-mcp: %w", err)
	}
	_ = p.notifyLocked("notifications/initialized", map[string]any{})
	return nil
}

func (p *doorDashStdioProxy) notifyLocked(method string, params any) error {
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

func (p *doorDashStdioProxy) exchangeLocked(method string, params any) (json.RawMessage, error) {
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
	for p.scanner.Scan() {
		line := bytes.TrimSpace(p.scanner.Bytes())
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
			return nil, fmt.Errorf("doordash-mcp error (%d): %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
	if err := p.scanner.Err(); err != nil {
		return nil, err
	}
	return nil, io.EOF
}

func (p *doorDashStdioProxy) call(wrapperPath string, extraEnv []string, method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.ensureStartedLocked(wrapperPath, extraEnv); err != nil {
		return nil, err
	}
	res, err := p.exchangeLocked(method, params)
	if err != nil {
		_ = p.closeLocked()
		if sErr := p.ensureStartedLocked(wrapperPath, extraEnv); sErr != nil {
			return nil, err
		}
		return p.exchangeLocked(method, params)
	}
	return res, nil
}
