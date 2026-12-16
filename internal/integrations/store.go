// Package integrations manages multi-account credentials, OAuth flows, MCP servers,
// and Fleet event adapters for GSuite, GitHub, DoorDash, iMessage, Signal, and Google Messages inside Big Boi.
package integrations

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// ProviderGSuite manages Google Workspace (Gmail + Calendar) OAuth accounts.
	ProviderGSuite = "gsuite"
	// ProviderGitHub manages GitHub personal access tokens and webhook secrets.
	ProviderGitHub = "github"
	// ProviderDoorDash manages DoorDash account tokens / MCP endpoints.
	ProviderDoorDash = "doordash"
	// ProviderIMessage manages local macOS Messages (chat.db + AppleScript) integration.
	ProviderIMessage = "imessage"
	// ProviderSignal manages Signal (signal-cli JSON-RPC + SQLite history) integration.
	ProviderSignal = "signal"
	// ProviderGMessages manages Google Messages (libgm long-polling + SQLite history) integration.
	ProviderGMessages = "gmessages"

	encryptedPrefix = "enc:v1:"
)

var validAccountIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._@-]{0,63}$`)

// EnvDefaults provides environment-level fallback credentials and OAuth settings.
type EnvDefaults struct {
	GoogleClientID             string
	GoogleClientSecret         string
	GoogleRedirectURI          string
	GooglePubSubTopic          string
	GooglePubSubAudience       string
	GooglePubSubServiceAccount string
	GSuiteWebhookSecret        string
	GoogleMapsAPIKey           string
	GoogleMapsMCPURL           string
	GoogleFlightsMCPBin        string
	GitHubClientID       string
	GitHubClientSecret   string
	GitHubRedirectURI    string
	GitHubToken          string
	GitHubWebhookSecret  string
	GitHubUsername       string
	DoorDashToken        string
	DoorDashMCPURL       string
	DoorDashCLIBin       string
	DoorDashBridgeSocket string
	DoorDashMCPEntry     string
	DoorDashTokenFile    string
	IMessageDBPath       string
	IMessageCLIBin       string
	SignalCLIBin         string
	SignalConfigDir      string
	SignalRPCURL         string
	SignalRPCSocket      string
	SignalAccount        string
	FleetAPIURL          string
}

// Account represents one connected external account under an integration provider.
type Account struct {
	ID             string            `json:"id"`
	Provider       string            `json:"provider"`
	Label          string            `json:"label,omitempty"`
	Email          string            `json:"email,omitempty"`
	Username       string            `json:"username,omitempty"`
	Enabled        bool              `json:"enabled"`
	Default        bool              `json:"default,omitempty"`
	Scopes         []string          `json:"scopes,omitempty"`
	AccessToken    string            `json:"accessToken,omitempty"`
	RefreshToken   string            `json:"refreshToken,omitempty"`
	TokenExpiry    string            `json:"tokenExpiry,omitempty"`
	APIKey         string            `json:"apiKey,omitempty"`
	WebhookSecret  string            `json:"webhookSecret,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
	LastSyncAt     string            `json:"lastSyncAt,omitempty"`
	LastSyncCursor string            `json:"lastSyncCursor,omitempty"`
	LastError      string            `json:"lastError,omitempty"`
	CreatedAt      string            `json:"createdAt,omitempty"`
	UpdatedAt      string            `json:"updatedAt,omitempty"`
	EnvManaged     bool              `json:"-"`
}

// PublicAccount is the secret-redacted projection of Account safe for Studio API responses and MCP listings.
type PublicAccount struct {
	ID               string            `json:"id"`
	Provider         string            `json:"provider"`
	Label            string            `json:"label"`
	Email            string            `json:"email,omitempty"`
	Username         string            `json:"username,omitempty"`
	Enabled          bool              `json:"enabled"`
	Default          bool              `json:"default"`
	Scopes           []string          `json:"scopes,omitempty"`
	HasToken         bool              `json:"hasToken"`
	HasRefreshToken  bool              `json:"hasRefreshToken"`
	HasWebhookSecret bool              `json:"hasWebhookSecret"`
	Connected        bool              `json:"connected"`
	EnvManaged       bool              `json:"envManaged"`
	TokenExpiry      string            `json:"tokenExpiry,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	LastSyncAt       string            `json:"lastSyncAt,omitempty"`
	LastSyncCursor   string            `json:"lastSyncCursor,omitempty"`
	LastError        string            `json:"lastError,omitempty"`
	CreatedAt        string            `json:"createdAt,omitempty"`
	UpdatedAt        string            `json:"updatedAt,omitempty"`
}

// AccountPatch updates editable fields of an existing integration account.
type AccountPatch struct {
	Label         *string
	Email         *string
	Username      *string
	Enabled       *bool
	Default       *bool
	APIKey        *string
	WebhookSecret *string
	Metadata      map[string]string
}

type persistedFile struct {
	Version          int       `json:"version"`
	GoogleMapsAPIKey string    `json:"googleMapsApiKey,omitempty"`
	Accounts         []Account `json:"accounts"`
}

// Store persists multi-account integration credentials atomically on disk with optional AES-GCM encryption.
type Store struct {
	mu               sync.RWMutex
	path             string
	key              []byte
	defaults         EnvDefaults
	googleMapsAPIKey string
	accounts         []Account
	nowFn            func() time.Time
}

// IsSupportedProvider reports whether provider is one of gsuite, github, doordash, imessage, signal, or gmessages.
func IsSupportedProvider(provider string) bool {
	switch NormalizeProvider(provider) {
	case ProviderGSuite, ProviderGitHub, ProviderDoorDash, ProviderIMessage, ProviderSignal, ProviderGMessages:
		return true
	default:
		return false
	}
}

// NormalizeProvider canonicalizes a provider slug.
func NormalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

// IsValidAccountID validates an account identifier slug or email handle.
func IsValidAccountID(id string) bool {
	return validAccountIDRe.MatchString(strings.TrimSpace(id))
}

// NewStore initializes a Store backed by dataDir/integrations.json when dataDir is non-empty.
func NewStore(dataDir, sessionSecret string, defaults EnvDefaults) *Store {
	var filePath string
	if cleanDir := strings.TrimSpace(dataDir); cleanDir != "" {
		filePath = filepath.Join(cleanDir, "integrations.json")
	}
	var key []byte
	if strings.TrimSpace(sessionSecret) != "" {
		sum := sha256.Sum256([]byte("big-boi:integrations:v1:" + sessionSecret))
		key = sum[:]
	}
	s := &Store{
		path:     filePath,
		key:      key,
		defaults: defaults,
		nowFn:    time.Now,
	}
	s.loadFromDisk()
	return s
}

// Defaults returns a copy of the configured environment fallback settings.
func (s *Store) Defaults() EnvDefaults {
	if s == nil {
		return EnvDefaults{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.defaults
}

// DataDir returns the directory backing integrations.json, or empty for in-memory stores.
func (s *Store) DataDir() string {
	if s == nil || s.path == "" {
		return ""
	}
	return filepath.Dir(s.path)
}

// GoogleMapsAPIKey returns the active Google Maps API key and its source ("studio", "env", or "").
func (s *Store) GoogleMapsAPIKey() (string, string) {
	if s == nil {
		return "", ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if k := strings.TrimSpace(s.googleMapsAPIKey); k != "" {
		return k, "studio"
	}
	if k := strings.TrimSpace(s.defaults.GoogleMapsAPIKey); k != "" {
		return k, "env"
	}
	return "", ""
}

// HasStudioGoogleMapsAPIKey reports whether an encrypted Studio override is stored for Google Maps.
func (s *Store) HasStudioGoogleMapsAPIKey() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return strings.TrimSpace(s.googleMapsAPIKey) != ""
}

// SetGoogleMapsAPIKey stores (or clears when empty) the encrypted Studio override for Google Maps.
func (s *Store) SetGoogleMapsAPIKey(apiKey string) error {
	if s == nil {
		return errors.New("integrations store is not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.googleMapsAPIKey
	s.googleMapsAPIKey = strings.TrimSpace(apiKey)
	if err := s.saveLocked(); err != nil {
		s.googleMapsAPIKey = prev
		return err
	}
	return nil
}

// List returns persisted accounts (plus an env-managed "default" fallback if no persisted account exists).
func (s *Store) List(provider string) []Account {
	if s == nil {
		return nil
	}
	prov := NormalizeProvider(provider)
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []Account
	for _, acct := range s.accounts {
		if prov == "" || acct.Provider == prov {
			out = append(out, cloneAccount(acct))
		}
	}
	if prov != "" && len(out) == 0 {
		if fallback, ok := s.envFallbackAccountLocked(prov); ok {
			out = append(out, fallback)
		}
	}
	if prov == "" {
		seenProv := map[string]bool{}
		for _, acct := range out {
			seenProv[acct.Provider] = true
		}
		for _, candidate := range []string{ProviderGSuite, ProviderGitHub, ProviderDoorDash, ProviderIMessage, ProviderSignal, ProviderGMessages} {
			if !seenProv[candidate] {
				if fallback, ok := s.envFallbackAccountLocked(candidate); ok {
					out = append(out, fallback)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		if out[i].Default != out[j].Default {
			return out[i].Default
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ListPublic returns redacted PublicAccount projections for provider (or all providers if empty).
func (s *Store) ListPublic(provider string) []PublicAccount {
	accts := s.List(provider)
	out := make([]PublicAccount, 0, len(accts))
	for _, a := range accts {
		out = append(out, a.Public())
	}
	return out
}

// Get fetches one account by provider and id (including env-managed fallback).
func (s *Store) Get(provider, id string) (Account, bool) {
	if s == nil {
		return Account{}, false
	}
	prov := NormalizeProvider(provider)
	wantID := strings.TrimSpace(id)
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, a := range s.accounts {
		if a.Provider == prov && a.ID == wantID {
			return cloneAccount(a), true
		}
	}
	if wantID == "default" && !s.hasPersistedProviderLocked(prov) {
		if fallback, ok := s.envFallbackAccountLocked(prov); ok {
			return fallback, true
		}
	}
	return Account{}, false
}

// Resolve picks the requested accountID or the provider's default/first enabled account.
func (s *Store) Resolve(provider, accountID string) (Account, error) {
	if s == nil {
		return Account{}, errors.New("integrations store is not initialized")
	}
	prov := NormalizeProvider(provider)
	if !IsSupportedProvider(prov) {
		return Account{}, fmt.Errorf("unsupported provider %q", provider)
	}
	wantID := strings.TrimSpace(accountID)
	accts := s.List(prov)
	if len(accts) == 0 {
		return Account{}, fmt.Errorf("no %s account configured; add one in Studio -> Integrations", prov)
	}
	if wantID != "" {
		for _, a := range accts {
			if a.ID == wantID {
				if !a.Enabled {
					return Account{}, fmt.Errorf("%s account %q is disabled", prov, wantID)
				}
				return a, nil
			}
		}
		return Account{}, fmt.Errorf("%s account %q not found", prov, wantID)
	}
	for _, a := range accts {
		if a.Enabled && a.Default {
			return a, nil
		}
	}
	for _, a := range accts {
		if a.Enabled {
			return a, nil
		}
	}
	return Account{}, fmt.Errorf("all %s accounts are disabled", prov)
}

// Upsert inserts or updates an account and persists to disk.
// Blank secret strings in acct preserve previously stored secrets on update.
func (s *Store) Upsert(acct Account) (Account, error) {
	if s == nil {
		return Account{}, errors.New("integrations store is not initialized")
	}
	prov := NormalizeProvider(acct.Provider)
	if !IsSupportedProvider(prov) {
		return Account{}, fmt.Errorf("unsupported provider %q", acct.Provider)
	}
	id := strings.TrimSpace(acct.ID)
	if !IsValidAccountID(id) {
		return Account{}, fmt.Errorf("invalid account id %q", acct.ID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC().Format(time.RFC3339)
	acct.Provider = prov
	acct.ID = id
	acct.Label = strings.TrimSpace(acct.Label)
	acct.Email = strings.TrimSpace(acct.Email)
	acct.Username = strings.TrimPrefix(strings.TrimSpace(acct.Username), "@")
	acct.EnvManaged = false

	idx := -1
	for i := range s.accounts {
		if s.accounts[i].Provider == prov && s.accounts[i].ID == id {
			idx = i
			break
		}
	}

	if idx >= 0 {
		prev := s.accounts[idx]
		if acct.AccessToken == "" {
			acct.AccessToken = prev.AccessToken
		}
		if acct.RefreshToken == "" {
			acct.RefreshToken = prev.RefreshToken
		}
		if acct.TokenExpiry == "" {
			acct.TokenExpiry = prev.TokenExpiry
		}
		if len(acct.Scopes) == 0 {
			acct.Scopes = prev.Scopes
		}
		if acct.APIKey == "" {
			acct.APIKey = prev.APIKey
		}
		if acct.WebhookSecret == "" {
			acct.WebhookSecret = prev.WebhookSecret
		}
		if acct.Metadata == nil && prev.Metadata != nil {
			acct.Metadata = cloneMap(prev.Metadata)
		}
		if acct.LastSyncAt == "" {
			acct.LastSyncAt = prev.LastSyncAt
		}
		if acct.LastSyncCursor == "" {
			acct.LastSyncCursor = prev.LastSyncCursor
		}
		acct.CreatedAt = prev.CreatedAt
		if acct.CreatedAt == "" {
			acct.CreatedAt = now
		}
	} else {
		acct.CreatedAt = now
		if !s.hasPersistedProviderLocked(prov) {
			acct.Default = true
		}
	}
	if acct.Label == "" {
		if acct.Email != "" {
			acct.Label = acct.Email
		} else if acct.Username != "" {
			acct.Label = "@" + acct.Username
		} else {
			acct.Label = id
		}
	}
	acct.UpdatedAt = now
	acct.Metadata = cloneMap(acct.Metadata)

	if acct.Default {
		for i := range s.accounts {
			if s.accounts[i].Provider == prov && s.accounts[i].ID != id {
				s.accounts[i].Default = false
			}
		}
	}

	if idx >= 0 {
		s.accounts[idx] = cloneAccount(acct)
	} else {
		s.accounts = append(s.accounts, cloneAccount(acct))
	}

	if err := s.saveLocked(); err != nil {
		return Account{}, err
	}
	return cloneAccount(acct), nil
}

// Patch updates editable fields of an existing account.
func (s *Store) Patch(provider, id string, patch AccountPatch) (Account, error) {
	if s == nil {
		return Account{}, errors.New("integrations store is not initialized")
	}
	prov := NormalizeProvider(provider)
	wantID := strings.TrimSpace(id)

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.accounts {
		if s.accounts[i].Provider == prov && s.accounts[i].ID == wantID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Account{}, fmt.Errorf("%s account %q not found", prov, wantID)
	}

	acct := cloneAccount(s.accounts[idx])
	if patch.Label != nil {
		acct.Label = strings.TrimSpace(*patch.Label)
	}
	if patch.Email != nil {
		acct.Email = strings.TrimSpace(*patch.Email)
	}
	if patch.Username != nil {
		acct.Username = strings.TrimPrefix(strings.TrimSpace(*patch.Username), "@")
	}
	if patch.Enabled != nil {
		acct.Enabled = *patch.Enabled
	}
	if patch.Default != nil {
		acct.Default = *patch.Default
	}
	if patch.APIKey != nil {
		acct.APIKey = strings.TrimSpace(*patch.APIKey)
	}
	if patch.WebhookSecret != nil {
		acct.WebhookSecret = strings.TrimSpace(*patch.WebhookSecret)
	}
	if patch.Metadata != nil {
		acct.Metadata = cloneMap(patch.Metadata)
	}
	acct.UpdatedAt = s.nowFn().UTC().Format(time.RFC3339)

	if acct.Default {
		for i := range s.accounts {
			if s.accounts[i].Provider == prov && s.accounts[i].ID != wantID {
				s.accounts[i].Default = false
			}
		}
	}
	s.accounts[idx] = cloneAccount(acct)
	if err := s.saveLocked(); err != nil {
		return Account{}, err
	}
	return acct, nil
}

// MergeMetadata merges key/value updates into an existing account's metadata map without clobbering unrelated keys.
// Empty values delete the corresponding metadata key.
func (s *Store) MergeMetadata(provider, id string, updates map[string]string) error {
	if s == nil {
		return errors.New("integrations store is not initialized")
	}
	if len(updates) == 0 {
		return nil
	}
	prov := NormalizeProvider(provider)
	wantID := strings.TrimSpace(id)

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.accounts {
		if s.accounts[i].Provider == prov && s.accounts[i].ID == wantID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%s account %q not found", prov, wantID)
	}

	meta := cloneMap(s.accounts[idx].Metadata)
	if meta == nil {
		meta = make(map[string]string, len(updates))
	}
	for k, v := range updates {
		cleanKey := strings.TrimSpace(k)
		if cleanKey == "" {
			continue
		}
		cleanVal := strings.TrimSpace(v)
		if cleanVal == "" {
			delete(meta, cleanKey)
		} else {
			meta[cleanKey] = cleanVal
		}
	}
	s.accounts[idx].Metadata = meta
	s.accounts[idx].UpdatedAt = s.nowFn().UTC().Format(time.RFC3339)
	return s.saveLocked()
}

// Delete removes one persisted account by provider and id.
func (s *Store) Delete(provider, id string) (bool, error) {
	if s == nil {
		return false, errors.New("integrations store is not initialized")
	}
	prov := NormalizeProvider(provider)
	wantID := strings.TrimSpace(id)

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.accounts {
		if s.accounts[i].Provider == prov && s.accounts[i].ID == wantID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	wasDefault := s.accounts[idx].Default
	s.accounts = append(s.accounts[:idx], s.accounts[idx+1:]...)
	if wasDefault {
		for i := range s.accounts {
			if s.accounts[i].Provider == prov && s.accounts[i].Enabled {
				s.accounts[i].Default = true
				break
			}
		}
	}
	if err := s.saveLocked(); err != nil {
		return false, err
	}
	return true, nil
}

// UpdateSyncState records the latest pull/sync cursor, timestamp, and optional error for an account.
func (s *Store) UpdateSyncState(provider, id, cursor, lastErr string) {
	if s == nil {
		return
	}
	prov := NormalizeProvider(provider)
	wantID := strings.TrimSpace(id)

	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.accounts {
		if s.accounts[i].Provider == prov && s.accounts[i].ID == wantID {
			s.accounts[i].LastSyncAt = s.nowFn().UTC().Format(time.RFC3339)
			if cursor != "" {
				s.accounts[i].LastSyncCursor = cursor
			}
			s.accounts[i].LastError = strings.TrimSpace(lastErr)
			_ = s.saveLocked()
			return
		}
	}
}

// Public returns a secret-redacted projection of Account.
func (a Account) Public() PublicAccount {
	hasToken := a.AccessToken != "" || a.APIKey != ""
	hasRefresh := a.RefreshToken != ""
	hasWebhook := a.WebhookSecret != ""
	connected := hasToken || hasRefresh
	if a.Provider == ProviderGitHub && hasWebhook {
		connected = true
	}
	if a.Provider == ProviderDoorDash && strings.TrimSpace(a.Metadata["mcp_url"]) != "" {
		connected = true
	}
	if a.Provider == ProviderIMessage {
		connected = a.Enabled
	}
	if a.Provider == ProviderSignal {
		if strings.TrimSpace(a.Username) != "" ||
			strings.TrimSpace(a.Metadata["account"]) != "" ||
			strings.TrimSpace(a.Metadata["rpc_url"]) != "" {
			connected = true
		}
	}
	label := strings.TrimSpace(a.Label)
	if label == "" {
		label = a.ID
	}
	return PublicAccount{
		ID:               a.ID,
		Provider:         a.Provider,
		Label:            label,
		Email:            a.Email,
		Username:         a.Username,
		Enabled:          a.Enabled,
		Default:          a.Default,
		Scopes:           append([]string(nil), a.Scopes...),
		HasToken:         hasToken,
		HasRefreshToken:  hasRefresh,
		HasWebhookSecret: hasWebhook,
		Connected:        connected,
		EnvManaged:       a.EnvManaged,
		TokenExpiry:      a.TokenExpiry,
		Metadata:         cloneMap(a.Metadata),
		LastSyncAt:       a.LastSyncAt,
		LastSyncCursor:   a.LastSyncCursor,
		LastError:        a.LastError,
		CreatedAt:        a.CreatedAt,
		UpdatedAt:        a.UpdatedAt,
	}
}

func (s *Store) hasPersistedProviderLocked(prov string) bool {
	for _, a := range s.accounts {
		if a.Provider == prov {
			return true
		}
	}
	return false
}

func (s *Store) envFallbackAccountLocked(prov string) (Account, bool) {
	switch prov {
	case ProviderGitHub:
		tok := strings.TrimSpace(s.defaults.GitHubToken)
		sec := strings.TrimSpace(s.defaults.GitHubWebhookSecret)
		if tok == "" && sec == "" {
			return Account{}, false
		}
		user := strings.TrimPrefix(strings.TrimSpace(s.defaults.GitHubUsername), "@")
		label := "Environment (GitHub)"
		if user != "" {
			label = "@" + user + " (env)"
		}
		return Account{
			ID:            "default",
			Provider:      ProviderGitHub,
			Label:         label,
			Username:      user,
			Enabled:       true,
			Default:       true,
			APIKey:        tok,
			WebhookSecret: sec,
			EnvManaged:    true,
		}, true
	case ProviderDoorDash:
		tok := strings.TrimSpace(s.defaults.DoorDashToken)
		mcpURL := strings.TrimSpace(s.defaults.DoorDashMCPURL)
		if tok == "" && mcpURL == "" {
			return Account{}, false
		}
		meta := map[string]string{}
		if mcpURL != "" {
			meta["mcp_url"] = mcpURL
		}
		return Account{
			ID:         "default",
			Provider:   ProviderDoorDash,
			Label:      "Environment (DoorDash)",
			Enabled:    true,
			Default:    true,
			APIKey:     tok,
			Metadata:   meta,
			EnvManaged: true,
		}, true
	case ProviderSignal:
		num := strings.TrimSpace(s.defaults.SignalAccount)
		rpcURL := strings.TrimSpace(s.defaults.SignalRPCURL)
		if num == "" && rpcURL == "" {
			return Account{}, false
		}
		meta := map[string]string{}
		if num != "" {
			meta["account"] = num
		}
		if rpcURL != "" {
			meta["rpc_url"] = rpcURL
		}
		label := "Environment (Signal)"
		if num != "" {
			label = num + " (env)"
		}
		return Account{
			ID:         "default",
			Provider:   ProviderSignal,
			Label:      label,
			Username:   num,
			Enabled:    true,
			Default:    true,
			Metadata:   meta,
			EnvManaged: true,
		}, true
	default:
		return Account{}, false
	}
}

func (s *Store) loadFromDisk() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file persistedFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return
	}
	var loaded []Account
	for _, a := range file.Accounts {
		a.Provider = NormalizeProvider(a.Provider)
		a.AccessToken = s.decryptField(a.AccessToken)
		a.RefreshToken = s.decryptField(a.RefreshToken)
		a.APIKey = s.decryptField(a.APIKey)
		a.WebhookSecret = s.decryptField(a.WebhookSecret)
		loaded = append(loaded, a)
	}
	s.googleMapsAPIKey = strings.TrimSpace(s.decryptField(file.GoogleMapsAPIKey))
	s.accounts = loaded
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create integrations dir: %w", err)
	}
	encMapsKey, err := s.encryptField(s.googleMapsAPIKey)
	if err != nil {
		return err
	}
	file := persistedFile{
		Version:          1,
		GoogleMapsAPIKey: encMapsKey,
		Accounts:         make([]Account, 0, len(s.accounts)),
	}
	for _, a := range s.accounts {
		enc := cloneAccount(a)
		var err error
		if enc.AccessToken, err = s.encryptField(enc.AccessToken); err != nil {
			return err
		}
		if enc.RefreshToken, err = s.encryptField(enc.RefreshToken); err != nil {
			return err
		}
		if enc.APIKey, err = s.encryptField(enc.APIKey); err != nil {
			return err
		}
		if enc.WebhookSecret, err = s.encryptField(enc.WebhookSecret); err != nil {
			return err
		}
		file.Accounts = append(file.Accounts, enc)
	}
	encoded, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("encode integrations file: %w", err)
	}
	encoded = append(encoded, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return fmt.Errorf("write integrations temp file: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename integrations file: %w", err)
	}
	return nil
}

func (s *Store) encryptField(plaintext string) (string, error) {
	if plaintext == "" || len(s.key) != 32 {
		return plaintext, nil
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", fmt.Errorf("init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("init gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encryptedPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

func (s *Store) decryptField(stored string) string {
	if !strings.HasPrefix(stored, encryptedPrefix) || len(s.key) != 32 {
		return stored
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, encryptedPrefix))
	if err != nil {
		return ""
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ""
	}
	if len(raw) < gcm.NonceSize() {
		return ""
	}
	nonce := raw[:gcm.NonceSize()]
	ciphertext := raw[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return ""
	}
	return string(pt)
}

func cloneAccount(a Account) Account {
	a.Scopes = append([]string(nil), a.Scopes...)
	a.Metadata = cloneMap(a.Metadata)
	return a
}

func cloneMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
