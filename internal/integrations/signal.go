package integrations

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	signalServerName   = "big-boi-signal"
	signalReadToolName = "mcp__big-boi-signal__signal_read_messages"
	signalSendToolName = "mcp__big-boi-signal__signal_send_message"
)

// SignalExecFn runs signal-cli commands (injectable for tests).
type SignalExecFn func(ctx context.Context, bin string, args []string, extraEnv []string) (stdout, stderr string, err error)

// SignalLinkProcess abstracts a running `signal-cli link` process (injectable for tests).
type SignalLinkProcess interface {
	URI() <-chan string
	Wait() error
	Cancel()
}

// SignalLinkStarter starts a `signal-cli link` session.
type SignalLinkStarter func(ctx context.Context, cliPath, configDir, deviceName string) (SignalLinkProcess, error)

// SignalHostStatus summarizes signal-cli availability, daemon state, and linked Signal accounts.
type SignalHostStatus struct {
	Supported      bool     `json:"supported"`
	OS             string   `json:"os"`
	CLIFound       bool     `json:"cliFound"`
	CLIPath        string   `json:"cliPath,omitempty"`
	Version        string   `json:"version,omitempty"`
	ConfigDir      string   `json:"configDir,omitempty"`
	DaemonRunning  bool     `json:"daemonRunning"`
	DaemonMode     string   `json:"daemonMode,omitempty"` // managed | external | none
	DaemonEndpoint string   `json:"daemonEndpoint,omitempty"`
	LinkedAccounts []string `json:"linkedAccounts,omitempty"`
	Reason         string   `json:"reason,omitempty"`
}

// SignalLinkSession tracks an interactive QR device-linking flow for Signal.
type SignalLinkSession struct {
	ID           string `json:"id"`
	Status       string `json:"status"` // pending | linked | error | cancelled
	DeviceName   string `json:"deviceName"`
	AccountID    string `json:"accountId"`
	Label        string `json:"label"`
	LinkURI      string `json:"linkUri,omitempty"`
	QRDataURL    string `json:"qrDataUrl,omitempty"`
	LinkedNumber string `json:"linkedNumber,omitempty"`
	Error        string `json:"error,omitempty"`
	UpdatedAt    string `json:"updatedAt"`
}

// SignalClient manages signal-cli daemon lifecycle, QR linking, SQLite history, SSE stream, and MCP tools.
type SignalClient struct {
	Store       *Store
	History     *SignalHistoryStore
	DataDir     string
	GOOS        string
	HTTPClient  *http.Client
	ExecFn      SignalExecFn
	LinkStarter SignalLinkStarter
	nowFn       func() time.Time

	mu             sync.Mutex
	started        bool
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	daemonEndpoint string
	daemonMode     string
	daemonRunning  bool
	daemonCmd      *exec.Cmd
	reloadCh       chan struct{}

	linkMu       sync.Mutex
	linkSessions map[string]*SignalLinkSession
	linkCancels  map[string]context.CancelFunc
}

// NewSignalClient constructs a SignalClient backed by store and history.
func NewSignalClient(store *Store, history *SignalHistoryStore, dataDir string, httpClient *http.Client) *SignalClient {
	return &SignalClient{
		Store:        store,
		History:      history,
		DataDir:      dataDir,
		GOOS:         runtime.GOOS,
		HTTPClient:   httpClient,
		ExecFn:       defaultSignalExec,
		nowFn:        time.Now,
		reloadCh:     make(chan struct{}, 1),
		linkSessions: make(map[string]*SignalLinkSession),
		linkCancels:  make(map[string]context.CancelFunc),
	}
}

func defaultSignalExec(ctx context.Context, bin string, args []string, extraEnv []string) (string, string, error) {
	runCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, 20*time.Second)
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

func (c *SignalClient) effectiveOS() string {
	if c != nil && strings.TrimSpace(c.GOOS) != "" {
		return strings.ToLower(strings.TrimSpace(c.GOOS))
	}
	return runtime.GOOS
}

func (c *SignalClient) execRunner() SignalExecFn {
	if c != nil && c.ExecFn != nil {
		return c.ExecFn
	}
	return defaultSignalExec
}

func (c *SignalClient) resolveCLIBin() string {
	if c != nil && c.Store != nil {
		if custom := expandHomePath(c.Store.Defaults().SignalCLIBin); custom != "" && fileExists(custom) {
			return custom
		}
	}
	if found, err := exec.LookPath("signal-cli"); err == nil && found != "" {
		return found
	}
	for _, cand := range []string{"/opt/homebrew/bin/signal-cli", "/usr/local/bin/signal-cli", "~/.local/bin/signal-cli"} {
		exp := expandHomePath(cand)
		if fileExists(exp) {
			return exp
		}
	}
	return ""
}

func (c *SignalClient) resolveConfigDir() string {
	if c != nil && c.Store != nil {
		if custom := expandHomePath(c.Store.Defaults().SignalConfigDir); custom != "" {
			return custom
		}
	}
	if c != nil && strings.TrimSpace(c.DataDir) != "" {
		return filepath.Join(c.DataDir, "signal-cli")
	}
	return expandHomePath("~/.local/share/signal-cli")
}

func (c *SignalClient) resolveExternalRPCURL(acct *Account) string {
	if acct != nil {
		if u := strings.TrimSpace(acct.Metadata["rpc_url"]); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	if c != nil && c.Store != nil {
		for _, a := range c.Store.List(ProviderSignal) {
			if a.Enabled {
				if u := strings.TrimSpace(a.Metadata["rpc_url"]); u != "" {
					return strings.TrimRight(u, "/")
				}
			}
		}
		if u := strings.TrimSpace(c.Store.Defaults().SignalRPCURL); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	return ""
}

func (c *SignalClient) currentRPCURL(acct *Account) string {
	if ext := c.resolveExternalRPCURL(acct); ext != "" {
		return ext
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.daemonRunning && c.daemonEndpoint != "" {
		return c.daemonEndpoint
	}
	return ""
}

// Start launches the Signal daemon supervisor and SSE event ingester.
func (c *SignalClient) Start(parent context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	c.mu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.runSupervisor(ctx)
	}()
}

// Reload signals the Signal daemon supervisor to re-evaluate accounts and restart/reconnect if needed.
func (c *SignalClient) Reload() {
	if c == nil {
		return
	}
	select {
	case c.reloadCh <- struct{}{}:
	default:
	}
}

// Close stops the Signal supervisor, managed daemon, and active link processes.
func (c *SignalClient) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.started = false
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	c.stopManagedDaemon()
	c.wg.Wait()

	c.linkMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(c.linkCancels))
	for _, fn := range c.linkCancels {
		cancels = append(cancels, fn)
	}
	c.linkCancels = make(map[string]context.CancelFunc)
	c.linkMu.Unlock()
	for _, fn := range cancels {
		fn()
	}

	if c.History != nil {
		return c.History.Close()
	}
	return nil
}

func (c *SignalClient) runSupervisor(ctx context.Context) {
	for ctx.Err() == nil {
		extURL := c.resolveExternalRPCURL(nil)
		var endpoint string
		mode := "none"

		if extURL != "" {
			endpoint = extURL
			mode = "external"
			c.mu.Lock()
			c.daemonEndpoint = endpoint
			c.daemonMode = mode
			c.daemonRunning = true
			c.mu.Unlock()
		} else if c.shouldStartManagedDaemon(ctx) {
			ep, err := c.startManagedDaemon(ctx)
			if err == nil && ep != "" {
				endpoint = ep
				mode = "managed"
			}
		}

		if endpoint == "" {
			c.mu.Lock()
			c.daemonEndpoint = ""
			c.daemonMode = "none"
			c.daemonRunning = false
			c.mu.Unlock()

			select {
			case <-ctx.Done():
				return
			case <-c.reloadCh:
				continue
			case <-time.After(15 * time.Second):
				continue
			}
		}

		sseCtx, sseCancel := context.WithCancel(ctx)
		doneCh := make(chan struct{})
		go func() {
			defer close(doneCh)
			c.consumeDaemonEventsLoop(sseCtx, endpoint)
		}()

		select {
		case <-ctx.Done():
			sseCancel()
			<-doneCh
			c.stopManagedDaemon()
			return
		case <-c.reloadCh:
			sseCancel()
			<-doneCh
			if mode == "managed" {
				c.stopManagedDaemon()
			}
		case <-doneCh:
			sseCancel()
			if mode == "managed" {
				c.stopManagedDaemon()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}
}

func (c *SignalClient) shouldStartManagedDaemon(ctx context.Context) bool {
	if c.effectiveOS() != "darwin" && c.effectiveOS() != "linux" {
		return false
	}
	cli := c.resolveCLIBin()
	if cli == "" {
		return false
	}
	if c.Store != nil {
		for _, a := range c.Store.List(ProviderSignal) {
			if a.Enabled {
				return true
			}
		}
	}
	accts, err := c.listLinkedAccountsCLI(ctx, cli)
	return err == nil && len(accts) > 0
}

func (c *SignalClient) startManagedDaemon(ctx context.Context) (string, error) {
	cli := c.resolveCLIBin()
	if cli == "" {
		return "", errors.New("signal-cli not found")
	}
	cfgDir := c.resolveConfigDir()
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cmd := exec.CommandContext(ctx, cli, "--config", cfgDir, "daemon", "--http", addr, "--no-receive-stdout")
	if err := cmd.Start(); err != nil {
		return "", err
	}
	endpoint := "http://" + addr

	c.mu.Lock()
	c.daemonCmd = cmd
	c.daemonEndpoint = endpoint
	c.daemonMode = "managed"
	c.daemonRunning = true
	c.mu.Unlock()

	go func() {
		_ = cmd.Wait()
		c.mu.Lock()
		if c.daemonCmd == cmd {
			c.daemonCmd = nil
			c.daemonRunning = false
		}
		c.mu.Unlock()
	}()

	// Wait briefly for the HTTP RPC server to come up.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if _, vErr := c.callRPC(ctx, endpoint, "version", nil); vErr == nil {
			return endpoint, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return endpoint, nil
}

func (c *SignalClient) stopManagedDaemon() {
	c.mu.Lock()
	cmd := c.daemonCmd
	c.daemonCmd = nil
	c.daemonRunning = false
	if c.daemonMode == "managed" {
		c.daemonEndpoint = ""
		c.daemonMode = "none"
	}
	c.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (c *SignalClient) consumeDaemonEventsLoop(ctx context.Context, endpoint string) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := c.consumeDaemonEventsOnce(ctx, endpoint)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (c *SignalClient) consumeDaemonEventsOnce(ctx context.Context, endpoint string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/api/v1/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	httpCli := defaultHTTPClient(c.HTTPClient)
	// Avoid global short timeout for long-lived SSE stream.
	streamClient := &http.Client{Transport: httpCli.Transport}
	resp, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("signal-cli SSE returned HTTP %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2<<20)
	var (
		eventName string
		dataLines []string
	)
	flush := func() {
		if len(dataLines) == 0 {
			eventName = ""
			return
		}
		raw := strings.TrimSpace(strings.Join(dataLines, "\n"))
		evName := strings.TrimSpace(eventName)
		dataLines = nil
		eventName = ""
		if raw == "" || (evName != "" && evName != "receive" && evName != "message") {
			return
		}
		_ = c.ProcessIncomingEnvelope(ctx, "", []byte(raw))
	}
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, val, hasColon := strings.Cut(line, ":")
		if hasColon {
			val = strings.TrimPrefix(val, " ")
		}
		switch field {
		case "event":
			eventName = val
		case "data":
			dataLines = append(dataLines, val)
		}
	}
	if len(dataLines) > 0 && scanner.Err() == nil {
		flush()
	}
	return scanner.Err()
}

// HostStatus probes signal-cli availability, linked accounts, and JSON-RPC daemon health.
func (c *SignalClient) HostStatus(ctx context.Context) SignalHostStatus {
	goos := c.effectiveOS()
	st := SignalHostStatus{
		Supported:  goos == "darwin" || goos == "linux",
		OS:         goos,
		ConfigDir:  c.resolveConfigDir(),
		DaemonMode: "none",
	}
	if !st.Supported {
		st.Reason = fmt.Sprintf("Signal integration is not supported on OS %s", goos)
		return st
	}
	cli := c.resolveCLIBin()
	if cli != "" {
		st.CLIFound = true
		st.CLIPath = cli
	}

	c.mu.Lock()
	ep := c.daemonEndpoint
	mode := c.daemonMode
	running := c.daemonRunning
	c.mu.Unlock()
	if ext := c.resolveExternalRPCURL(nil); ext != "" {
		ep = ext
		mode = "external"
	}

	if ep != "" {
		st.DaemonEndpoint = ep
		st.DaemonMode = cmp.Or(mode, "external")
		if rawVer, err := c.callRPC(ctx, ep, "version", nil); err == nil {
			st.DaemonRunning = true
			var verObj struct {
				Version string `json:"version"`
			}
			if json.Unmarshal(rawVer, &verObj) == nil {
				st.Version = verObj.Version
			}
			if accts, lErr := c.listLinkedAccountsRPC(ctx, ep); lErr == nil {
				st.LinkedAccounts = accts
			}
		} else {
			st.DaemonRunning = running
		}
	}

	if st.CLIFound && st.Version == "" {
		if stdout, _, err := c.execRunner()(ctx, cli, []string{"--version"}, nil); err == nil {
			st.Version = strings.TrimSpace(stdout)
		}
	}
	if st.CLIFound && len(st.LinkedAccounts) == 0 {
		if accts, err := c.listLinkedAccountsCLI(ctx, cli); err == nil {
			st.LinkedAccounts = accts
		}
	}

	if !st.CLIFound && st.DaemonEndpoint == "" {
		st.Reason = "signal-cli binary not found; install signal-cli (e.g. brew install signal-cli) or configure an external rpc_url"
	} else if len(st.LinkedAccounts) == 0 && !st.DaemonRunning {
		st.Reason = "No linked Signal accounts yet; use Link Signal Device (QR) in Studio"
	}
	return st
}

func (c *SignalClient) listLinkedAccountsCLI(ctx context.Context, cli string) ([]string, error) {
	stdout, stderr, err := c.execRunner()(ctx, cli, []string{"--config", c.resolveConfigDir(), "-o", "json", "listAccounts"}, nil)
	if err != nil {
		return nil, fmt.Errorf("signal-cli listAccounts: %s", cmp.Or(strings.TrimSpace(stderr), err.Error()))
	}
	return parseSignalAccountsJSON(stdout), nil
}

func (c *SignalClient) listLinkedAccountsRPC(ctx context.Context, endpoint string) ([]string, error) {
	raw, err := c.callRPC(ctx, endpoint, "listAccounts", nil)
	if err != nil {
		return nil, err
	}
	return parseSignalAccountsJSON(string(raw)), nil
}

func parseSignalAccountsJSON(raw string) []string {
	var arr []struct {
		Number string `json:"number"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &arr); err == nil {
		var out []string
		for _, item := range arr {
			if n := strings.TrimSpace(item.Number); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	var strs []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &strs); err == nil {
		var out []string
		for _, s := range strs {
			if n := strings.TrimSpace(s); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}

type signalRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type signalRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      string          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *SignalClient) callRPC(ctx context.Context, endpoint, method string, params any) (json.RawMessage, error) {
	cleanEP := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if cleanEP == "" {
		return nil, errors.New("signal-cli JSON-RPC endpoint is not running")
	}
	bodyBytes, err := json.Marshal(signalRPCRequest{
		JSONRPC: "2.0",
		ID:      "bb-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cleanEP+"/api/v1/rpc", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("signal-cli RPC HTTP %d: %s", resp.StatusCode, truncatePreview(string(raw), 240))
	}
	var rpcResp signalRPCResponse
	if err := json.Unmarshal(raw, &rpcResp); err != nil {
		return nil, fmt.Errorf("decode signal-cli RPC response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("signal-cli RPC %s: %s", method, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

// StartLink starts a `signal-cli link` QR session and returns the initial pending session with QR code data URL.
func (c *SignalClient) StartLink(ctx context.Context, deviceName, accountID, label string) (SignalLinkSession, error) {
	if c.effectiveOS() != "darwin" && c.effectiveOS() != "linux" {
		return SignalLinkSession{}, fmt.Errorf("signal linking is not supported on OS %s", c.effectiveOS())
	}
	cli := c.resolveCLIBin()
	if cli == "" && c.LinkStarter == nil {
		return SignalLinkSession{}, errors.New("signal-cli binary not found; install signal-cli or set BIGBOI_SIGNAL_CLI_BIN")
	}
	cfgDir := c.resolveConfigDir()
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return SignalLinkSession{}, err
	}
	cleanDevice := cmp.Or(strings.TrimSpace(deviceName), "big-boi")
	cleanID := cmp.Or(strings.TrimSpace(accountID), "personal")
	cleanLabel := cmp.Or(strings.TrimSpace(label), "Signal ("+cleanID+")")

	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	sessID := hex.EncodeToString(rnd[:])

	linkCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	starter := c.LinkStarter
	if starter == nil {
		starter = defaultSignalLinkStarter
	}
	proc, err := starter(linkCtx, cli, cfgDir, cleanDevice)
	if err != nil {
		cancel()
		return SignalLinkSession{}, err
	}

	var uri string
	select {
	case got, ok := <-proc.URI():
		if ok {
			uri = strings.TrimSpace(got)
		}
	case <-ctx.Done():
		cancel()
		proc.Cancel()
		return SignalLinkSession{}, ctx.Err()
	case <-time.After(15 * time.Second):
		cancel()
		proc.Cancel()
		return SignalLinkSession{}, errors.New("timed out waiting for signal-cli link URI")
	}
	if uri == "" {
		cancel()
		proc.Cancel()
		return SignalLinkSession{}, errors.New("signal-cli link did not output a device link URI")
	}

	pngBytes, qErr := qrcode.Encode(uri, qrcode.Medium, 256)
	if qErr != nil {
		cancel()
		proc.Cancel()
		return SignalLinkSession{}, fmt.Errorf("encode QR code: %w", qErr)
	}
	qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	var beforeNums map[string]bool
	if cli != "" {
		if existing, lErr := c.listLinkedAccountsCLI(ctx, cli); lErr == nil {
			beforeNums = make(map[string]bool, len(existing))
			for _, n := range existing {
				beforeNums[n] = true
			}
		}
	}

	sess := &SignalLinkSession{
		ID:         sessID,
		Status:     "pending",
		DeviceName: cleanDevice,
		AccountID:  cleanID,
		Label:      cleanLabel,
		LinkURI:    uri,
		QRDataURL:  qrDataURL,
		UpdatedAt:  c.nowFn().UTC().Format(time.RFC3339),
	}

	c.linkMu.Lock()
	c.linkSessions[sessID] = cloneLinkSession(sess)
	c.linkCancels[sessID] = func() {
		cancel()
		proc.Cancel()
	}
	c.linkMu.Unlock()

	go c.awaitLinkCompletion(linkCtx, sessID, cli, beforeNums, proc)
	return *cloneLinkSession(sess), nil
}

func (c *SignalClient) awaitLinkCompletion(ctx context.Context, sessID, cli string, beforeNums map[string]bool, proc SignalLinkProcess) {
	err := proc.Wait()

	c.linkMu.Lock()
	sess := c.linkSessions[sessID]
	delete(c.linkCancels, sessID)
	if sess == nil {
		c.linkMu.Unlock()
		return
	}
	if sess.Status == "cancelled" {
		c.linkMu.Unlock()
		return
	}
	if err != nil {
		if ctx.Err() != nil {
			sess.Status = "error"
			sess.Error = "Signal link session timed out or was cancelled"
		} else {
			sess.Status = "error"
			sess.Error = err.Error()
		}
		sess.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
		c.linkMu.Unlock()
		return
	}
	acctID := sess.AccountID
	label := sess.Label
	c.linkMu.Unlock()

	var linkedNum string
	if cli != "" {
		if after, lErr := c.listLinkedAccountsCLI(context.Background(), cli); lErr == nil {
			for _, n := range after {
				if !beforeNums[n] {
					linkedNum = n
					break
				}
			}
			if linkedNum == "" && len(after) > 0 {
				linkedNum = after[len(after)-1]
			}
		}
	}

	if c.Store != nil {
		meta := map[string]string{}
		if linkedNum != "" {
			meta["account"] = linkedNum
		}
		_, _ = c.Store.Upsert(Account{
			ID:       acctID,
			Provider: ProviderSignal,
			Label:    label,
			Username: linkedNum,
			Enabled:  true,
			Metadata: meta,
		})
	}
	c.Reload()

	c.linkMu.Lock()
	if cur := c.linkSessions[sessID]; cur != nil && cur.Status != "cancelled" {
		cur.Status = "linked"
		cur.LinkedNumber = linkedNum
		cur.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
	}
	c.linkMu.Unlock()
}

// GetLinkStatus returns the current state of a QR link session.
func (c *SignalClient) GetLinkStatus(id string) (SignalLinkSession, bool) {
	c.linkMu.Lock()
	defer c.linkMu.Unlock()
	s, ok := c.linkSessions[strings.TrimSpace(id)]
	if !ok || s == nil {
		return SignalLinkSession{}, false
	}
	return *cloneLinkSession(s), true
}

// CancelLink aborts an in-progress QR link session.
func (c *SignalClient) CancelLink(id string) (SignalLinkSession, bool) {
	cleanID := strings.TrimSpace(id)
	c.linkMu.Lock()
	s, ok := c.linkSessions[cleanID]
	cancelFn := c.linkCancels[cleanID]
	delete(c.linkCancels, cleanID)
	if ok && s != nil && s.Status == "pending" {
		s.Status = "cancelled"
		s.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
	}
	var copySess SignalLinkSession
	if ok && s != nil {
		copySess = *cloneLinkSession(s)
	}
	c.linkMu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	return copySess, ok
}

type execSignalLinkProcess struct {
	cmd    *exec.Cmd
	uriCh  chan string
	cancel context.CancelFunc
}

func (p *execSignalLinkProcess) URI() <-chan string { return p.uriCh }
func (p *execSignalLinkProcess) Wait() error        { return p.cmd.Wait() }
func (p *execSignalLinkProcess) Cancel() {
	if p.cancel != nil {
		p.cancel()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

func defaultSignalLinkStarter(ctx context.Context, cliPath, configDir, deviceName string) (SignalLinkProcess, error) {
	linkCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(linkCtx, cliPath, "--config", configDir, "link", "-n", deviceName)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	uriCh := make(chan string, 1)
	go func() {
		defer close(uriCh)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "sgnl://") || strings.HasPrefix(line, "tsdevice:") {
				uriCh <- line
				return
			}
		}
	}()
	return &execSignalLinkProcess{cmd: cmd, uriCh: uriCh, cancel: cancel}, nil
}

func cloneLinkSession(in *SignalLinkSession) *SignalLinkSession {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

type signalReceivePayload struct {
	Account  string `json:"account"`
	Envelope struct {
		Source       string `json:"source"`
		SourceNumber string `json:"sourceNumber"`
		SourceUUID   string `json:"sourceUuid"`
		SourceName   string `json:"sourceName"`
		Timestamp    int64  `json:"timestamp"`
		DataMessage  *struct {
			Timestamp int64  `json:"timestamp"`
			Message   string `json:"message"`
			GroupInfo *struct {
				GroupID   string `json:"groupId"`
				GroupName string `json:"groupName"`
				Name      string `json:"name"`
			} `json:"groupInfo"`
			Reaction *struct {
				Emoji               string `json:"emoji"`
				TargetAuthor        string `json:"targetAuthor"`
				TargetAuthorNumber  string `json:"targetAuthorNumber"`
				TargetSentTimestamp int64  `json:"targetSentTimestamp"`
				IsRemove            bool   `json:"isRemove"`
			} `json:"reaction"`
			RemoteDelete *struct {
				TargetSentTimestamp int64 `json:"targetSentTimestamp"`
			} `json:"remoteDelete"`
			Quote *struct {
				ID int64 `json:"id"`
			} `json:"quote"`
		} `json:"dataMessage"`
		SyncMessage *struct {
			SentMessage *struct {
				Destination       string `json:"destination"`
				DestinationNumber string `json:"destinationNumber"`
				DestinationUUID   string `json:"destinationUuid"`
				Timestamp         int64  `json:"timestamp"`
				Message           string `json:"message"`
				GroupInfo         *struct {
					GroupID   string `json:"groupId"`
					GroupName string `json:"groupName"`
					Name      string `json:"name"`
				} `json:"groupInfo"`
				Reaction *struct {
					Emoji               string `json:"emoji"`
					TargetAuthor        string `json:"targetAuthor"`
					TargetAuthorNumber  string `json:"targetAuthorNumber"`
					TargetSentTimestamp int64  `json:"targetSentTimestamp"`
					IsRemove            bool   `json:"isRemove"`
				} `json:"reaction"`
				RemoteDelete *struct {
					TargetSentTimestamp int64 `json:"targetSentTimestamp"`
				} `json:"remoteDelete"`
			} `json:"sentMessage"`
		} `json:"syncMessage"`
	} `json:"envelope"`
}

// ProcessIncomingEnvelope normalizes one signal-cli receive JSON event into SQLite history and the SSE event stream.
func (c *SignalClient) ProcessIncomingEnvelope(ctx context.Context, accountHint string, rawJSON []byte) error {
	if c == nil || c.History == nil {
		return errors.New("signal history store is not initialized")
	}
	var p signalReceivePayload
	if err := json.Unmarshal(rawJSON, &p); err != nil {
		return err
	}
	acctID := c.resolveLocalAccountID(cmp.Or(strings.TrimSpace(accountHint), strings.TrimSpace(p.Account)))
	env := p.Envelope
	sender := cmp.Or(strings.TrimSpace(env.SourceNumber), strings.TrimSpace(env.Source), strings.TrimSpace(env.SourceUUID))
	senderName := cmp.Or(strings.TrimSpace(env.SourceName), sender)

	if dm := env.DataMessage; dm != nil {
		tsMs := cmp.Or(dm.Timestamp, env.Timestamp, c.nowFn().UTC().UnixMilli())
		chatID := sender
		chatName := senderName
		isGroup := false
		if dm.GroupInfo != nil && strings.TrimSpace(dm.GroupInfo.GroupID) != "" {
			chatID = strings.TrimSpace(dm.GroupInfo.GroupID)
			chatName = cmp.Or(strings.TrimSpace(dm.GroupInfo.GroupName), strings.TrimSpace(dm.GroupInfo.Name), chatID)
			isGroup = true
		}
		if chatID == "" {
			return nil
		}
		quoteTS := ""
		if dm.Quote != nil && dm.Quote.ID > 0 {
			quoteTS = strconv.FormatInt(dm.Quote.ID, 10)
		}
		return c.recordSignalEvent(ctx, acctID, chatID, chatName, sender, senderName, false, isGroup, tsMs, quoteTS, dm.Message, dm.Reaction, dm.RemoteDelete)
	}

	if env.SyncMessage != nil && env.SyncMessage.SentMessage != nil {
		sm := env.SyncMessage.SentMessage
		tsMs := cmp.Or(sm.Timestamp, env.Timestamp, c.nowFn().UTC().UnixMilli())
		chatID := cmp.Or(strings.TrimSpace(sm.DestinationNumber), strings.TrimSpace(sm.Destination), strings.TrimSpace(sm.DestinationUUID))
		chatName := chatID
		isGroup := false
		if sm.GroupInfo != nil && strings.TrimSpace(sm.GroupInfo.GroupID) != "" {
			chatID = strings.TrimSpace(sm.GroupInfo.GroupID)
			chatName = cmp.Or(strings.TrimSpace(sm.GroupInfo.GroupName), strings.TrimSpace(sm.GroupInfo.Name), chatID)
			isGroup = true
		}
		if chatID == "" {
			return nil
		}
		return c.recordSignalEvent(ctx, acctID, chatID, chatName, cmp.Or(sender, "me"), "me", true, isGroup, tsMs, "", sm.Message, sm.Reaction, sm.RemoteDelete)
	}
	return nil
}

func (c *SignalClient) recordSignalEvent(
	ctx context.Context,
	acctID, chatID, chatName, sender, senderName string,
	isFromMe, isGroup bool,
	tsMs int64,
	quoteTS string,
	text string,
	reaction *struct {
		Emoji               string `json:"emoji"`
		TargetAuthor        string `json:"targetAuthor"`
		TargetAuthorNumber  string `json:"targetAuthorNumber"`
		TargetSentTimestamp int64  `json:"targetSentTimestamp"`
		IsRemove            bool   `json:"isRemove"`
	},
	remoteDelete *struct {
		TargetSentTimestamp int64 `json:"targetSentTimestamp"`
	},
) error {
	tsStr := strconv.FormatInt(tsMs, 10)
	createdAt := time.UnixMilli(tsMs).UTC().Format(time.RFC3339)

	switch {
	case remoteDelete != nil && remoteDelete.TargetSentTimestamp > 0:
		targetTS := strconv.FormatInt(remoteDelete.TargetSentTimestamp, 10)
		_ = c.History.InsertMessage(ctx, SignalMessage{
			Account:     acctID,
			ChatID:      chatID,
			ChatName:    chatName,
			Sender:      sender,
			IsFromMe:    isFromMe,
			IsGroup:     isGroup,
			TimestampMs: tsMs,
			Timestamp:   createdAt,
			TargetTsMs:  remoteDelete.TargetSentTimestamp,
			Deleted:     true,
		})
		_, _, err := c.History.AppendEvent(ctx, FleetBusEvent{
			Type:      "bigboi.signal.deleted",
			Severity:  "info",
			Source:    "signal:" + acctID,
			Actor:     senderName,
			Subject:   fmt.Sprintf("signal:%s:%s:%s", acctID, chatID, targetTS),
			DedupeKey: fmt.Sprintf("signal:%s:del:%s:%s", acctID, chatID, targetTS),
			Title:     fmt.Sprintf("Signal message deleted in %s", cmp.Or(chatName, chatID)),
			CreatedAt: createdAt,
			Payload: map[string]any{
				"visibility": "private",
				"account":    acctID,
				"conversation": map[string]any{
					"provider":     ProviderSignal,
					"account":      acctID,
					"channel_id":   chatID,
					"channel_name": cmp.Or(chatName, chatID),
					"channel_type": boolChannelType(isGroup),
					"root_id":      targetTS,
					"message_id":   targetTS,
					"signal":       "message_deleted",
					"is_self":      isFromMe,
					"is_dm":        !isGroup,
					"mute_scope":   fmt.Sprintf("signal:%s:%s:*", acctID, chatID),
					"read_tool":    signalReadToolName,
					"send_tool":    signalSendToolName,
				},
			},
		})
		return err

	case reaction != nil && strings.TrimSpace(reaction.Emoji) != "":
		emoji := strings.TrimSpace(reaction.Emoji)
		targetTS := strconv.FormatInt(cmp.Or(reaction.TargetSentTimestamp, tsMs), 10)
		_ = c.History.InsertMessage(ctx, SignalMessage{
			Account:       acctID,
			ChatID:        chatID,
			ChatName:      chatName,
			Sender:        sender,
			IsFromMe:      isFromMe,
			IsGroup:       isGroup,
			TimestampMs:   tsMs,
			Timestamp:     createdAt,
			ReactionEmoji: emoji,
			TargetTsMs:    reaction.TargetSentTimestamp,
		})
		_, _, err := c.History.AppendEvent(ctx, FleetBusEvent{
			Type:      "bigboi.signal.reaction",
			Severity:  "info",
			Source:    "signal:" + acctID,
			Actor:     senderName,
			Subject:   fmt.Sprintf("signal:%s:%s:%s", acctID, chatID, targetTS),
			DedupeKey: fmt.Sprintf("signal:%s:react:%s:%s:%s:%s", acctID, chatID, sender, tsStr, emoji),
			Title:     fmt.Sprintf("Signal reaction %s in %s", emoji, cmp.Or(chatName, chatID)),
			Summary:   fmt.Sprintf("%s reacted %s", cmp.Or(senderName, "someone"), emoji),
			CreatedAt: createdAt,
			Payload: map[string]any{
				"visibility": "private",
				"account":    acctID,
				"emoji":      emoji,
				"conversation": map[string]any{
					"provider":      ProviderSignal,
					"account":       acctID,
					"channel_id":    chatID,
					"channel_name":  cmp.Or(chatName, chatID),
					"channel_type":  boolChannelType(isGroup),
					"root_id":       targetTS,
					"message_id":    targetTS,
					"signal":        "reaction",
					"is_self":       isFromMe,
					"is_dm":         !isGroup,
					"is_resolution": isFromMe && isSignalResolutionEmoji(emoji),
					"reaction":      emoji,
					"mute_scope":    fmt.Sprintf("signal:%s:%s:*", acctID, chatID),
					"read_tool":     signalReadToolName,
					"send_tool":     signalSendToolName,
				},
			},
		})
		return err

	default:
		cleanText := strings.TrimSpace(text)
		if cleanText == "" {
			return nil
		}
		_ = c.History.InsertMessage(ctx, SignalMessage{
			Account:     acctID,
			ChatID:      chatID,
			ChatName:    chatName,
			Sender:      sender,
			IsFromMe:    isFromMe,
			IsGroup:     isGroup,
			TimestampMs: tsMs,
			Timestamp:   createdAt,
			Text:        cleanText,
		})
		signal := "message"
		title := fmt.Sprintf("Signal from %s", cmp.Or(senderName, chatName, chatID))
		if isFromMe {
			signal = "self"
			title = fmt.Sprintf("Signal sent to %s", cmp.Or(chatName, chatID))
		}
		rootID := cmp.Or(quoteTS, tsStr)
		_, _, err := c.History.AppendEvent(ctx, FleetBusEvent{
			Type:      "bigboi.signal.message",
			Severity:  "info",
			Source:    "signal:" + acctID,
			Actor:     cmp.Or(senderName, sender),
			Subject:   fmt.Sprintf("signal:%s:%s:%s", acctID, chatID, tsStr),
			DedupeKey: fmt.Sprintf("signal:%s:msg:%s:%s:%s", acctID, chatID, sender, tsStr),
			Title:     title,
			Summary:   truncatePreview(cleanText, 240),
			CreatedAt: createdAt,
			Payload: map[string]any{
				"visibility": "private",
				"account":    acctID,
				"text":       cleanText,
				"conversation": map[string]any{
					"provider":     ProviderSignal,
					"account":      acctID,
					"channel_id":   chatID,
					"channel_name": cmp.Or(chatName, chatID),
					"channel_type": boolChannelType(isGroup),
					"thread_id":    quoteTS,
					"root_id":      rootID,
					"message_id":   tsStr,
					"signal":       signal,
					"is_self":      isFromMe,
					"is_dm":        !isGroup,
					"mute_scope":   fmt.Sprintf("signal:%s:%s:*", acctID, chatID),
					"read_tool":    signalReadToolName,
					"send_tool":    signalSendToolName,
				},
			},
		})
		return err
	}
}

func (c *SignalClient) resolveLocalAccountID(phoneOrID string) string {
	clean := strings.TrimSpace(phoneOrID)
	if c.Store != nil {
		accts := c.Store.List(ProviderSignal)
		for _, a := range accts {
			if clean != "" && (strings.EqualFold(a.ID, clean) || strings.EqualFold(a.Username, clean) || strings.EqualFold(a.Metadata["account"], clean)) {
				return a.ID
			}
		}
		if len(accts) > 0 {
			for _, a := range accts {
				if a.Default {
					return a.ID
				}
			}
			return accts[0].ID
		}
	}
	return cmp.Or(clean, "default")
}

func (c *SignalClient) resolveAccount(accountID string) (Account, string, error) {
	if c.Store != nil {
		if strings.TrimSpace(accountID) != "" || len(c.Store.List(ProviderSignal)) > 0 {
			acct, err := c.Store.Resolve(ProviderSignal, accountID)
			if err != nil {
				return Account{}, "", err
			}
			return acct, cmp.Or(strings.TrimSpace(acct.Metadata["account"]), strings.TrimSpace(acct.Username)), nil
		}
	}
	return Account{ID: "default", Provider: ProviderSignal, Label: "Signal", Enabled: true}, "", nil
}

// TestAccount checks signal-cli / JSON-RPC daemon health and verifies the account number is linked.
func (c *SignalClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	acct, number, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	ep := c.currentRPCURL(&acct)
	var linked []string
	var version string
	if ep != "" {
		rawVer, rpcErr := c.callRPC(ctx, ep, "version", nil)
		if rpcErr != nil {
			c.Store.UpdateSyncState(ProviderSignal, acct.ID, "", rpcErr.Error())
			return nil, rpcErr
		}
		var verObj struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(rawVer, &verObj) == nil {
			version = verObj.Version
		}
		linked, _ = c.listLinkedAccountsRPC(ctx, ep)
	} else {
		cli := c.resolveCLIBin()
		if cli == "" {
			msg := "signal-cli binary not found and no rpc_url configured"
			c.Store.UpdateSyncState(ProviderSignal, acct.ID, "", msg)
			return nil, errors.New(msg)
		}
		accts, cliErr := c.listLinkedAccountsCLI(ctx, cli)
		if cliErr != nil {
			c.Store.UpdateSyncState(ProviderSignal, acct.ID, "", cliErr.Error())
			return nil, cliErr
		}
		linked = accts
	}

	if number != "" && len(linked) > 0 {
		found := false
		for _, n := range linked {
			if strings.EqualFold(strings.TrimSpace(n), number) {
				found = true
				break
			}
		}
		if !found {
			msg := fmt.Sprintf("Signal number %s is not linked on this host (linked: %v)", number, linked)
			c.Store.UpdateSyncState(ProviderSignal, acct.ID, "", msg)
			return nil, errors.New(msg)
		}
	}

	c.Store.UpdateSyncState(ProviderSignal, acct.ID, "", "")
	return map[string]any{
		"ok":             true,
		"account":        acct.ID,
		"phoneNumber":    number,
		"version":        version,
		"linkedAccounts": linked,
		"daemonEndpoint": ep,
	}, nil
}

// ListChats returns recent Signal chats from local SQLite history, enriched with RPC groups/contacts when online.
func (c *SignalClient) ListChats(ctx context.Context, accountID string, limit int) ([]SignalChat, error) {
	if c.History == nil {
		return nil, errors.New("signal history store is not initialized")
	}
	acct, number, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	if ep := c.currentRPCURL(&acct); ep != "" {
		c.syncChatsFromRPC(ctx, ep, acct.ID, number)
	}
	acctFilter := ""
	if strings.TrimSpace(accountID) != "" {
		acctFilter = acct.ID
	}
	return c.History.ListChats(ctx, acctFilter, limit)
}

func (c *SignalClient) syncChatsFromRPC(ctx context.Context, ep, acctID, number string) {
	params := map[string]any{}
	if number != "" {
		params["account"] = number
	}
	if rawGroups, err := c.callRPC(ctx, ep, "listGroups", params); err == nil {
		var groups []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(rawGroups, &groups) == nil {
			for _, g := range groups {
				if strings.TrimSpace(g.ID) != "" {
					_ = c.History.UpsertChat(ctx, SignalChat{
						Account:     acctID,
						ChatID:      strings.TrimSpace(g.ID),
						DisplayName: cmp.Or(strings.TrimSpace(g.Name), strings.TrimSpace(g.ID)),
						IsGroup:     true,
					})
				}
			}
		}
	}
	if rawContacts, err := c.callRPC(ctx, ep, "listContacts", params); err == nil {
		var contacts []struct {
			Number string `json:"number"`
			Name   string `json:"name"`
		}
		if json.Unmarshal(rawContacts, &contacts) == nil {
			for _, ct := range contacts {
				if strings.TrimSpace(ct.Number) != "" {
					_ = c.History.UpsertChat(ctx, SignalChat{
						Account:     acctID,
						ChatID:      strings.TrimSpace(ct.Number),
						DisplayName: cmp.Or(strings.TrimSpace(ct.Name), strings.TrimSpace(ct.Number)),
						IsGroup:     false,
					})
				}
			}
		}
	}
}

// SendMessage sends a Signal DM or group message via JSON-RPC and records it into local SQLite history.
func (c *SignalClient) SendMessage(ctx context.Context, accountID, recipient, text string) (map[string]any, error) {
	cleanTarget := strings.TrimSpace(recipient)
	cleanText := strings.TrimSpace(text)
	if cleanTarget == "" {
		return nil, errors.New("recipient or chat_id is required")
	}
	if cleanText == "" {
		return nil, errors.New("text is required")
	}
	acct, number, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	ep := c.currentRPCURL(&acct)
	if ep == "" {
		return nil, errors.New("signal JSON-RPC daemon is not running; link a Signal account or configure rpc_url in Studio")
	}

	params := map[string]any{
		"message": cleanText,
	}
	if number != "" {
		params["account"] = number
	}
	isGroup := isSignalGroupID(cleanTarget)
	if isGroup {
		params["groupId"] = cleanTarget
	} else {
		params["recipient"] = []string{cleanTarget}
	}

	rawRes, err := c.callRPC(ctx, ep, "send", params)
	if err != nil {
		return nil, err
	}
	var rpcResult struct {
		Timestamp int64 `json:"timestamp"`
	}
	_ = json.Unmarshal(rawRes, &rpcResult)
	tsMs := cmp.Or(rpcResult.Timestamp, c.nowFn().UTC().UnixMilli())
	if c.History != nil {
		_ = c.History.InsertMessage(ctx, SignalMessage{
			Account:     acct.ID,
			ChatID:      cleanTarget,
			ChatName:    cleanTarget,
			Sender:      cmp.Or(number, "me"),
			IsFromMe:    true,
			IsGroup:     isGroup,
			TimestampMs: tsMs,
			Timestamp:   time.UnixMilli(tsMs).UTC().Format(time.RFC3339),
			Text:        cleanText,
		})
	}
	return map[string]any{
		"sent":      true,
		"account":   acct.ID,
		"recipient": cleanTarget,
		"timestamp": tsMs,
	}, nil
}

// SendReaction sends an emoji reaction on Signal via JSON-RPC.
func (c *SignalClient) SendReaction(ctx context.Context, accountID, recipient, targetAuthor string, targetTimestampMs int64, emoji string, remove bool) (map[string]any, error) {
	cleanTarget := strings.TrimSpace(recipient)
	cleanEmoji := strings.TrimSpace(emoji)
	if cleanTarget == "" || cleanEmoji == "" || targetTimestampMs <= 0 {
		return nil, errors.New("recipient, target_timestamp, and emoji are required")
	}
	acct, number, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	ep := c.currentRPCURL(&acct)
	if ep == "" {
		return nil, errors.New("signal JSON-RPC daemon is not running")
	}
	params := map[string]any{
		"emoji":           cleanEmoji,
		"targetAuthor":    cmp.Or(strings.TrimSpace(targetAuthor), cleanTarget),
		"targetTimestamp": targetTimestampMs,
		"remove":          remove,
	}
	if number != "" {
		params["account"] = number
	}
	if isSignalGroupID(cleanTarget) {
		params["groupId"] = cleanTarget
	} else {
		params["recipient"] = []string{cleanTarget}
	}
	if _, err := c.callRPC(ctx, ep, "sendReaction", params); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":        true,
		"account":   acct.ID,
		"recipient": cleanTarget,
		"emoji":     cleanEmoji,
		"remove":    remove,
	}, nil
}

// StreamHandler serves /internal/stream/signal as a Fleet-compatible SSE stream.
func (c *SignalClient) StreamHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		initialCursor := cmp.Or(strings.TrimSpace(r.URL.Query().Get("cursor")), strings.TrimSpace(r.Header.Get("Last-Event-ID")))
		serveMessagingSSE(
			w,
			r,
			initialCursor,
			func(ctx context.Context, cursor string) ([]StreamEventRecord, string, error) {
				if c.History == nil {
					return nil, "", nil
				}
				afterSeq := int64(0)
				if cursor != "" {
					if parsed, err := strconv.ParseInt(cursor, 10, 64); err == nil && parsed >= 0 {
						afterSeq = parsed
					}
				}
				recs, err := c.History.ListEventsAfter(ctx, afterSeq, 200)
				if err != nil {
					return nil, "", err
				}
				next := ""
				if len(recs) > 0 {
					next = strconv.FormatInt(recs[len(recs)-1].Seq, 10)
				}
				return recs, next, nil
			},
			func() (<-chan struct{}, func()) {
				if c.History == nil {
					ch := make(chan struct{})
					return ch, func() { close(ch) }
				}
				return c.History.SubscribeEvents()
			},
		)
	})
}

// MCPHandler serves the Streamable HTTP MCP endpoint for big-boi-signal (/mcp/signal).
func (c *SignalClient) MCPHandler() http.Handler {
	tools := []mcpToolDefinition{
		{
			Name:        "signal_health",
			Description: "Check signal-cli binary, JSON-RPC daemon health, and linked Signal accounts.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "signal_list_accounts",
			Description: "List configured Signal accounts and daemon status.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "signal_list_chats",
			Description: "List recent Signal DM and group conversations.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
		},
		{
			Name:        "signal_read_messages",
			Description: "Read recent Signal messages from local history for a chat (supports Fleet conversation reconciliation).",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"channel": map[string]any{"type": "string", "description": "Phone number or group ID (alias for chat_id)."},
					"chat_id": map[string]any{"type": "string", "description": "Phone number or group ID."},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
			},
		},
		{
			Name:        "signal_search_messages",
			Description: "Search Signal message history by keyword.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"query":   map[string]any{"type": "string"},
					"chat_id": map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "signal_send_message",
			Description: "Send a Signal message to an E.164 phone number or group ID.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":   map[string]any{"type": "string"},
					"recipient": map[string]any{"type": "string", "description": "E.164 phone number (e.g. +14155551234) or Signal group ID."},
					"chat_id":   map[string]any{"type": "string", "description": "Alias for recipient."},
					"text":      map[string]any{"type": "string"},
				},
				"required": []string{"text"},
			},
		},
		{
			Name:        "signal_send_reaction",
			Description: "React with an emoji to a Signal message.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":          map[string]any{"type": "string"},
					"recipient":        map[string]any{"type": "string"},
					"chat_id":          map[string]any{"type": "string"},
					"target_author":    map[string]any{"type": "string"},
					"target_timestamp": map[string]any{"type": "integer"},
					"emoji":            map[string]any{"type": "string"},
					"remove":           map[string]any{"type": "boolean"},
				},
				"required": []string{"target_timestamp", "emoji"},
			},
		},
	}

	return newMCPHTTPHandler(signalServerName, tools, func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
		switch name {
		case "signal_health":
			return marshalMCPText(c.HostStatus(ctx))
		case "signal_list_accounts":
			return marshalMCPText(map[string]any{
				"hostStatus": c.HostStatus(ctx),
				"accounts":   c.Store.ListPublic(ProviderSignal),
			})
		case "signal_list_chats":
			var args struct {
				Account string `json:"account"`
				Limit   int    `json:"limit"`
			}
			_ = json.Unmarshal(rawArgs, &args)
			chats, err := c.ListChats(ctx, args.Account, args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{"chats": chats})
		case "signal_read_messages":
			var args struct {
				Account string `json:"account"`
				Channel string `json:"channel"`
				ChatID  string `json:"chat_id"`
				Limit   int    `json:"limit"`
			}
			_ = json.Unmarshal(rawArgs, &args)
			if c.History == nil {
				return "signal history store is not initialized", true
			}
			snap, err := c.History.ReadMessages(ctx, args.Account, cmp.Or(args.ChatID, args.Channel), args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(snap)
		case "signal_search_messages":
			var args struct {
				Account string `json:"account"`
				Query   string `json:"query"`
				ChatID  string `json:"chat_id"`
				Limit   int    `json:"limit"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			if c.History == nil {
				return "signal history store is not initialized", true
			}
			msgs, err := c.History.SearchMessages(ctx, args.Account, args.Query, args.ChatID, args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{"messages": msgs})
		case "signal_send_message":
			var args struct {
				Account   string `json:"account"`
				Recipient string `json:"recipient"`
				ChatID    string `json:"chat_id"`
				Text      string `json:"text"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			res, err := c.SendMessage(ctx, args.Account, cmp.Or(args.Recipient, args.ChatID), args.Text)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(res)
		case "signal_send_reaction":
			var args struct {
				Account         string `json:"account"`
				Recipient       string `json:"recipient"`
				ChatID          string `json:"chat_id"`
				TargetAuthor    string `json:"target_author"`
				TargetTimestamp int64  `json:"target_timestamp"`
				Emoji           string `json:"emoji"`
				Remove          bool   `json:"remove"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			res, err := c.SendReaction(ctx, args.Account, cmp.Or(args.Recipient, args.ChatID), args.TargetAuthor, args.TargetTimestamp, args.Emoji, args.Remove)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(res)
		default:
			return "unknown tool: " + name, true
		}
	})
}

func isSignalGroupID(target string) bool {
	clean := strings.TrimSpace(target)
	if clean == "" {
		return false
	}
	if strings.HasPrefix(clean, "+") {
		return false
	}
	return strings.HasPrefix(clean, "group.") || len(clean) >= 24
}

func isSignalResolutionEmoji(emoji string) bool {
	switch strings.TrimSpace(emoji) {
	case "✅", "☑️", "✔️", "👍", "👍🏻", "👍🏼", "👍🏽", "👍🏾", "👍🏿", "👌":
		return true
	default:
		return false
	}
}
