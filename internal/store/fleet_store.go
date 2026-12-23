package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/fleethttp"
)

const fleetTokenCacheTTL = 30 * time.Second

// FleetStore persists documents via Fleet's /v1/plugins/{name}/store HTTP API.
type FleetStore struct {
	baseURL       string
	pluginName    string
	adminToken    string
	tokenFile     string
	httpClient    *http.Client
	tokenMu       sync.RWMutex
	cachedToken   string
	tokenLoadedAt time.Time
}

// NewFleetStore creates a Fleet Plugin Store client.
func NewFleetStore(fleetAPIURL, pluginName, adminToken string) *FleetStore {
	base := strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/")
	if base == "" {
		base = "http://127.0.0.1:7443"
	}
	name := strings.TrimSpace(pluginName)
	if name == "" {
		name = "big-boi"
	}
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	transport := &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}
	return &FleetStore{
		baseURL:    base,
		pluginName: name,
		adminToken: strings.TrimSpace(adminToken),
		tokenFile:  tokenFile,
		httpClient: &http.Client{
			Timeout:   15 * time.Second,
			Transport: transport,
		},
	}
}

func (f *FleetStore) resolveAdminToken() string {
	if f.adminToken != "" {
		return f.adminToken
	}
	if env := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN")); env != "" {
		return env
	}
	if f.tokenFile == "" {
		return ""
	}
	f.tokenMu.RLock()
	if f.cachedToken != "" && time.Since(f.tokenLoadedAt) < fleetTokenCacheTTL {
		tok := f.cachedToken
		f.tokenMu.RUnlock()
		return tok
	}
	f.tokenMu.RUnlock()

	f.tokenMu.Lock()
	defer f.tokenMu.Unlock()
	if f.cachedToken != "" && time.Since(f.tokenLoadedAt) < fleetTokenCacheTTL {
		return f.cachedToken
	}
	if raw, err := os.ReadFile(f.tokenFile); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			f.cachedToken = tok
			f.tokenLoadedAt = time.Now()
			return tok
		}
	}
	return ""
}

func (f *FleetStore) endpoint(pathSuffix string) string {
	return fmt.Sprintf("%s/v1/plugins/%s/store%s", f.baseURL, url.PathEscape(f.pluginName), pathSuffix)
}

func (f *FleetStore) doRequest(ctx context.Context, method, targetURL string, body any) (int, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok := f.resolveAdminToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, f.tokenFile)
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBody, nil
}

func decodeAPIError(status int, body []byte) error {
	var errResp struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &errResp)
	msg := strings.TrimSpace(errResp.Error)
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}
	switch status {
	case http.StatusNotFound:
		if msg == "" {
			return ErrNotFound
		}
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	case http.StatusBadRequest:
		if strings.Contains(strings.ToLower(msg), "schema") {
			return fmt.Errorf("%w: %s", ErrValidation, msg)
		}
		return fmt.Errorf("fleet store bad request (%d): %s", status, msg)
	default:
		return fmt.Errorf("fleet store HTTP %d: %s", status, msg)
	}
}

// Collections lists collections declared on Fleet for this plugin.
func (f *FleetStore) Collections(ctx context.Context) ([]CollectionInfo, error) {
	status, body, err := f.doRequest(ctx, http.MethodGet, f.endpoint("/collections"), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, decodeAPIError(status, body)
	}
	var out struct {
		Collections []CollectionInfo `json:"collections"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Collections, nil
}

// List returns records in a collection matching optional filters.
func (f *FleetStore) List(ctx context.Context, collection string, opts ListOptions) ([]Record, error) {
	u, err := url.Parse(f.endpoint("/" + url.PathEscape(collection)))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}
	keys := make([]string, 0, len(opts.Filters))
	for k := range opts.Filters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		q.Set("filter."+k, opts.Filters[k])
	}
	u.RawQuery = q.Encode()

	status, body, err := f.doRequest(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, decodeAPIError(status, body)
	}
	var out struct {
		Records []Record `json:"records"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Records, nil
}

// Get fetches one record by collection and ID.
func (f *FleetStore) Get(ctx context.Context, collection, id string) (Record, error) {
	target := f.endpoint("/" + url.PathEscape(collection) + "/" + url.PathEscape(id))
	status, body, err := f.doRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Record{}, err
	}
	if status != http.StatusOK {
		return Record{}, decodeAPIError(status, body)
	}
	var rec Record
	if err := json.Unmarshal(body, &rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// Upsert validates and persists a document in Fleet Plugin Store.
func (f *FleetStore) Upsert(ctx context.Context, collection, id string, doc any) (Record, error) {
	target := f.endpoint("/" + url.PathEscape(collection) + "/" + url.PathEscape(id))
	status, body, err := f.doRequest(ctx, http.MethodPut, target, doc)
	if err != nil {
		return Record{}, err
	}
	if status != http.StatusOK {
		return Record{}, decodeAPIError(status, body)
	}
	var rec Record
	if err := json.Unmarshal(body, &rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// Delete removes one record from Fleet Plugin Store.
func (f *FleetStore) Delete(ctx context.Context, collection, id string) error {
	target := f.endpoint("/" + url.PathEscape(collection) + "/" + url.PathEscape(id))
	status, body, err := f.doRequest(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return decodeAPIError(status, body)
	}
	return nil
}

// Search performs FTS5 search across one or all collections.
func (f *FleetStore) Search(ctx context.Context, opts SearchOptions) ([]Record, error) {
	u, err := url.Parse(f.endpoint("/search"))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", opts.Query)
	if opts.Collection != "" {
		q.Set("collection", opts.Collection)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	u.RawQuery = q.Encode()

	status, body, err := f.doRequest(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, decodeAPIError(status, body)
	}
	var out struct {
		Records []Record `json:"records"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Records, nil
}

// Close satisfies Store.
func (f *FleetStore) Close() error {
	return nil
}
