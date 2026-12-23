package integrations

import (
	"cmp"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/publish"
)

const (
	gmailWatchRenewalLead = 24 * time.Hour
	gmailWatchTickEvery   = 6 * time.Hour
	gmailWatchOpTimeout   = 30 * time.Second
	gmailHistoryTimeout   = 8 * time.Second
	gmailHistoryMaxPages  = 5
	gmailDefaultHistoryMx = 25

	googleJWKSCacheTTL          = time.Hour
	googleJWKSRefreshCooldown   = 30 * time.Second
	googleJWTClockSkew          = 60 * time.Second
	gmailMetadataFetchSuffixFmt = "/users/me/messages/%s?format=metadata&metadataHeaders=Subject&metadataHeaders=From&metadataHeaders=To&metadataHeaders=Date&metadataHeaders=Message-ID"
)

// GmailWatchResult summarizes a Gmail users.watch registration response.
type GmailWatchResult struct {
	AccountID  string `json:"accountId"`
	Email      string `json:"email,omitempty"`
	TopicName  string `json:"topicName"`
	HistoryID  string `json:"historyId"`
	Expiration string `json:"expiration"`
}

// GmailWatchStatus reports the outcome of a watch check/renewal for one GSuite account.
type GmailWatchStatus struct {
	AccountID  string `json:"accountId"`
	Email      string `json:"email,omitempty"`
	Action     string `json:"action"` // renewed | valid | skipped | error
	Expiration string `json:"expiration,omitempty"`
	Error      string `json:"error,omitempty"`
}

// GSuiteWebhookResult summarizes one processed Google Cloud Pub/Sub push notification.
type GSuiteWebhookResult struct {
	AccountID string                       `json:"accountId,omitempty"`
	Email     string                       `json:"email,omitempty"`
	HistoryID string                       `json:"historyId,omitempty"`
	Ignored   bool                         `json:"ignored,omitempty"`
	Events    []publish.FleetEventEnvelope `json:"-"`
}

func (c *GSuiteClient) gmailBase() string {
	return strings.TrimRight(cmp.Or(strings.TrimSpace(c.GmailBaseURL), defaultGmailBaseURL), "/")
}

func (c *GSuiteClient) googleJWKSURL() string {
	return cmp.Or(strings.TrimSpace(c.GoogleJWKSURL), defaultGoogleJWKSURL)
}

func (c *GSuiteClient) resolvePubSubTopic(acct *Account) string {
	if acct != nil {
		if t := strings.TrimSpace(acct.Metadata["pubsub_topic"]); t != "" {
			return t
		}
	}
	if c != nil && c.Store != nil {
		return strings.TrimSpace(c.Store.Defaults().GooglePubSubTopic)
	}
	return ""
}

func (c *GSuiteClient) hasWebhookAuthConfigured() bool {
	if c == nil || c.Store == nil {
		return false
	}
	defs := c.Store.Defaults()
	if strings.TrimSpace(defs.GooglePubSubAudience) != "" ||
		strings.TrimSpace(defs.GooglePubSubServiceAccount) != "" ||
		strings.TrimSpace(defs.GSuiteWebhookSecret) != "" {
		return true
	}
	for _, a := range c.Store.List(ProviderGSuite) {
		if a.Enabled && strings.TrimSpace(a.WebhookSecret) != "" {
			return true
		}
	}
	return false
}

func (c *GSuiteClient) pushStatusSummary() (pushConfigured bool, topic string, watchActiveCount int, nextExpiry string) {
	if c == nil || c.Store == nil {
		return false, "", 0, ""
	}
	topic = strings.TrimSpace(c.Store.Defaults().GooglePubSubTopic)
	now := c.now().UTC()
	var earliest time.Time

	for _, acct := range c.Store.List(ProviderGSuite) {
		if !acct.Enabled {
			continue
		}
		if topic == "" {
			topic = strings.TrimSpace(acct.Metadata["pubsub_topic"])
		}
		if acct.AccessToken == "" && acct.RefreshToken == "" {
			continue
		}
		expStr := strings.TrimSpace(acct.Metadata["gmail_watch_expiration"])
		if expStr == "" {
			continue
		}
		expTime, err := time.Parse(time.RFC3339, expStr)
		if err != nil || !expTime.After(now) {
			continue
		}
		watchActiveCount++
		if earliest.IsZero() || expTime.Before(earliest) {
			earliest = expTime
		}
	}

	if !earliest.IsZero() {
		nextExpiry = earliest.UTC().Format(time.RFC3339)
	}
	pushConfigured = topic != "" && c.hasWebhookAuthConfigured()
	return pushConfigured, topic, watchActiveCount, nextExpiry
}

// StartWatchSupervisor starts the background Gmail users.watch renewal loop.
func (c *GSuiteClient) StartWatchSupervisor(parent context.Context) {
	if c == nil {
		return
	}
	c.watchMu.Lock()
	if c.watchStarted {
		c.watchMu.Unlock()
		return
	}
	c.watchStarted = true
	if c.watchReloadCh == nil {
		c.watchReloadCh = make(chan struct{}, 1)
	}
	ctx, cancel := context.WithCancel(parent)
	c.watchCancel = cancel
	c.watchMu.Unlock()

	c.watchWG.Add(1)
	go func() {
		defer c.watchWG.Done()
		c.runWatchSupervisor(ctx)
	}()
}

// ReloadWatches wakes the background Gmail watch supervisor to check and register watches immediately.
func (c *GSuiteClient) ReloadWatches() {
	if c == nil || c.watchReloadCh == nil {
		return
	}
	select {
	case c.watchReloadCh <- struct{}{}:
	default:
	}
}

func (c *GSuiteClient) stopWatchSupervisor() {
	if c == nil {
		return
	}
	c.watchMu.Lock()
	cancel := c.watchCancel
	c.watchCancel = nil
	c.watchStarted = false
	c.watchMu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.watchWG.Wait()
}

func (c *GSuiteClient) runWatchSupervisor(ctx context.Context) {
	runOnce := func() {
		opCtx, cancel := context.WithTimeout(ctx, gmailWatchOpTimeout)
		defer cancel()
		_ = c.EnsureActiveWatches(opCtx)
	}

	runOnce()
	ticker := time.NewTicker(gmailWatchTickEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.watchReloadCh:
			runOnce()
		case <-ticker.C:
			runOnce()
		}
	}
}

// WatchMailbox calls Gmail users.watch to stream INBOX changes to a Google Cloud Pub/Sub topic.
func (c *GSuiteClient) WatchMailbox(ctx context.Context, accountID, topicOverride string) (GmailWatchResult, error) {
	if c == nil || c.Store == nil {
		return GmailWatchResult{}, errors.New("gsuite client is not initialized")
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return GmailWatchResult{}, err
	}
	topic := strings.TrimSpace(topicOverride)
	if topic == "" {
		topic = c.resolvePubSubTopic(&acct)
	}
	if topic == "" {
		return GmailWatchResult{}, errors.New("google pubsub topic is not configured; set BIGBOI_GOOGLE_PUBSUB_TOPIC")
	}

	raw, err := c.doGoogleJSON(ctx, acct, http.MethodPost, c.gmailBase()+"/users/me/watch", map[string]any{
		"topicName": topic,
		"labelIds":  []string{"INBOX"},
	})
	if err != nil {
		_ = c.Store.MergeMetadata(ProviderGSuite, acct.ID, map[string]string{
			"gmail_watch_error": truncatePreview(err.Error(), 240),
		})
		return GmailWatchResult{}, err
	}

	var resp struct {
		HistoryID  json.RawMessage `json:"historyId"`
		Expiration json.RawMessage `json:"expiration"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return GmailWatchResult{}, fmt.Errorf("decode gmail watch response: %w", err)
	}
	histID := parseFlexibleUintString(resp.HistoryID)
	expMs, err := parseFlexibleInt64(resp.Expiration)
	if err != nil || expMs <= 0 {
		expMs = c.now().UTC().Add(7 * 24 * time.Hour).UnixMilli()
	}
	expRFC3339 := time.UnixMilli(expMs).UTC().Format(time.RFC3339)

	updates := map[string]string{
		"gmail_watch_expiration": expRFC3339,
		"gmail_watch_topic":      topic,
		"gmail_watch_error":      "",
	}
	if strings.TrimSpace(acct.Metadata["gmail_history_id"]) == "" && histID != "" {
		updates["gmail_history_id"] = histID
	}
	_ = c.Store.MergeMetadata(ProviderGSuite, acct.ID, updates)

	return GmailWatchResult{
		AccountID:  acct.ID,
		Email:      acct.Email,
		TopicName:  topic,
		HistoryID:  histID,
		Expiration: expRFC3339,
	}, nil
}

// StopWatch stops Gmail push notifications for accountID and clears the stored watch expiration.
func (c *GSuiteClient) StopWatch(ctx context.Context, accountID string) error {
	if c == nil || c.Store == nil {
		return errors.New("gsuite client is not initialized")
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return err
	}
	if _, err := c.doGoogleJSON(ctx, acct, http.MethodPost, c.gmailBase()+"/users/me/stop", struct{}{}); err != nil {
		return err
	}
	return c.Store.MergeMetadata(ProviderGSuite, acct.ID, map[string]string{
		"gmail_watch_expiration": "",
		"gmail_watch_error":      "",
	})
}

// EnsureActiveWatches registers or renews Gmail watches for all enabled OAuth accounts with a configured topic.
func (c *GSuiteClient) EnsureActiveWatches(ctx context.Context) []GmailWatchStatus {
	if c == nil || c.Store == nil {
		return nil
	}
	now := c.now().UTC()
	var results []GmailWatchStatus

	for _, acct := range c.Store.List(ProviderGSuite) {
		if !acct.Enabled || (acct.AccessToken == "" && acct.RefreshToken == "") {
			continue
		}
		topic := c.resolvePubSubTopic(&acct)
		if topic == "" {
			results = append(results, GmailWatchStatus{
				AccountID: acct.ID,
				Email:     acct.Email,
				Action:    "skipped",
			})
			continue
		}
		if !watchNeedsRenewal(acct.Metadata["gmail_watch_expiration"], acct.Metadata["gmail_watch_topic"], topic, now) {
			results = append(results, GmailWatchStatus{
				AccountID:  acct.ID,
				Email:      acct.Email,
				Action:     "valid",
				Expiration: acct.Metadata["gmail_watch_expiration"],
			})
			continue
		}
		res, err := c.WatchMailbox(ctx, acct.ID, topic)
		if err != nil {
			results = append(results, GmailWatchStatus{
				AccountID: acct.ID,
				Email:     acct.Email,
				Action:    "error",
				Error:     err.Error(),
			})
			continue
		}
		results = append(results, GmailWatchStatus{
			AccountID:  acct.ID,
			Email:      acct.Email,
			Action:     "renewed",
			Expiration: res.Expiration,
		})
	}
	return results
}

func watchNeedsRenewal(expStr, activeTopic, desiredTopic string, now time.Time) bool {
	if strings.TrimSpace(activeTopic) != strings.TrimSpace(desiredTopic) {
		return true
	}
	expStr = strings.TrimSpace(expStr)
	if expStr == "" {
		return true
	}
	expTime, err := time.Parse(time.RFC3339, expStr)
	if err != nil {
		return true
	}
	return !expTime.After(now.Add(gmailWatchRenewalLead))
}

func (c *GSuiteClient) fetchProfileHistoryID(ctx context.Context, acct Account) (string, error) {
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, c.gmailBase()+"/users/me/profile", nil)
	if err != nil {
		return "", err
	}
	var prof struct {
		HistoryID json.RawMessage `json:"historyId"`
	}
	if err := json.Unmarshal(raw, &prof); err != nil {
		return "", err
	}
	return parseFlexibleUintString(prof.HistoryID), nil
}

// FetchMessagesSinceHistory lists INBOX message additions since startHistoryID using Gmail users.history.list.
func (c *GSuiteClient) FetchMessagesSinceHistory(
	ctx context.Context,
	acct Account,
	startHistoryID string,
	maxMessages int,
) ([]GmailMessageSummary, string, error) {
	cleanStart := strings.TrimSpace(startHistoryID)
	if cleanStart == "" {
		return nil, "", errors.New("startHistoryId is required")
	}
	if maxMessages <= 0 || maxMessages > 50 {
		maxMessages = gmailDefaultHistoryMx
	}

	gmailBase := c.gmailBase()
	seenIDs := make(map[string]struct{})
	var msgIDs []string
	latestHistoryID := cleanStart
	pageToken := ""

	for range gmailHistoryMaxPages {
		q := url.Values{}
		q.Set("startHistoryId", cleanStart)
		q.Set("historyTypes", "messageAdded")
		q.Set("labelId", "INBOX")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, gmailBase+"/users/me/history?"+q.Encode(), nil)
		if err != nil {
			if isGoogleHTTPStatus(err, http.StatusNotFound) {
				return c.fallbackAfterExpiredHistory(ctx, acct, maxMessages)
			}
			return nil, "", err
		}

		var page struct {
			History []struct {
				ID            json.RawMessage `json:"id"`
				MessagesAdded []struct {
					Message struct {
						ID       string   `json:"id"`
						ThreadID string   `json:"threadId"`
						LabelIDs []string `json:"labelIds"`
					} `json:"message"`
				} `json:"messagesAdded"`
			} `json:"history"`
			HistoryID     json.RawMessage `json:"historyId"`
			NextPageToken string          `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, "", fmt.Errorf("decode gmail history response: %w", err)
		}

		if h := parseFlexibleUintString(page.HistoryID); h != "" && compareHistoryID(h, latestHistoryID) > 0 {
			latestHistoryID = h
		}
		for _, rec := range page.History {
			if h := parseFlexibleUintString(rec.ID); h != "" && compareHistoryID(h, latestHistoryID) > 0 {
				latestHistoryID = h
			}
			for _, added := range rec.MessagesAdded {
				id := strings.TrimSpace(added.Message.ID)
				if id == "" {
					continue
				}
				if len(added.Message.LabelIDs) > 0 && !slices.Contains(added.Message.LabelIDs, "INBOX") {
					continue
				}
				if _, dup := seenIDs[id]; dup {
					continue
				}
				seenIDs[id] = struct{}{}
				msgIDs = append(msgIDs, id)
				if len(msgIDs) >= maxMessages {
					break
				}
			}
			if len(msgIDs) >= maxMessages {
				break
			}
		}
		if page.NextPageToken == "" || len(msgIDs) >= maxMessages {
			break
		}
		pageToken = page.NextPageToken
	}

	out := make([]GmailMessageSummary, 0, len(msgIDs))
	for _, msgID := range msgIDs {
		metaURL := fmt.Sprintf(gmailBase+gmailMetadataFetchSuffixFmt, url.PathEscape(msgID))
		mRaw, mErr := c.doGoogleJSON(ctx, acct, http.MethodGet, metaURL, nil)
		if mErr != nil {
			if isGoogleHTTPStatus(mErr, http.StatusNotFound) {
				continue
			}
			out = append(out, GmailMessageSummary{ID: msgID})
			continue
		}
		summary := decodeGmailSummary(mRaw)
		if len(summary.LabelIDs) > 0 && !slices.Contains(summary.LabelIDs, "INBOX") {
			continue
		}
		out = append(out, summary)
	}
	return out, latestHistoryID, nil
}

func (c *GSuiteClient) fallbackAfterExpiredHistory(
	ctx context.Context,
	acct Account,
	maxMessages int,
) ([]GmailMessageSummary, string, error) {
	profHistory, err := c.fetchProfileHistoryID(ctx, acct)
	if err != nil {
		return nil, "", err
	}
	msgs, err := c.SearchMessages(ctx, acct.ID, "is:unread newer_than:1d", min(maxMessages, 10))
	if err != nil {
		return nil, "", err
	}
	return msgs, profHistory, nil
}

// HandlePubSubWebhook verifies Pub/Sub push authentication, fetches new Gmail messages, and builds Fleet events.
func (c *GSuiteClient) HandlePubSubWebhook(
	ctx context.Context,
	headers http.Header,
	body []byte,
) (GSuiteWebhookResult, error) {
	if c == nil || c.Store == nil {
		return GSuiteWebhookResult{}, errors.New("gsuite client is not initialized")
	}
	if err := c.verifyPubSubAuth(ctx, headers, body); err != nil {
		return GSuiteWebhookResult{}, err
	}

	var envelope struct {
		Message struct {
			Data      string `json:"data"`
			MessageID string `json:"messageId"`
		} `json:"message"`
		Subscription string `json:"subscription"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return GSuiteWebhookResult{}, fmt.Errorf("invalid Pub/Sub webhook JSON: %w", err)
	}
	if strings.TrimSpace(envelope.Message.Data) == "" {
		return GSuiteWebhookResult{}, errors.New("missing Pub/Sub message.data")
	}
	decodedData, err := decodePubSubBase64(envelope.Message.Data)
	if err != nil {
		return GSuiteWebhookResult{}, fmt.Errorf("decode Pub/Sub message.data: %w", err)
	}

	var notif struct {
		EmailAddress string          `json:"emailAddress"`
		HistoryID    json.RawMessage `json:"historyId"`
	}
	if err := json.Unmarshal(decodedData, &notif); err != nil {
		return GSuiteWebhookResult{}, fmt.Errorf("decode Gmail notification JSON: %w", err)
	}
	notifHistoryID := parseFlexibleUintString(notif.HistoryID)
	if notifHistoryID == "" {
		return GSuiteWebhookResult{}, errors.New("missing historyId in Gmail notification")
	}

	acct, found := c.resolveAccountByEmail(notif.EmailAddress)
	if !found {
		return GSuiteWebhookResult{
			Email:     strings.TrimSpace(notif.EmailAddress),
			HistoryID: notifHistoryID,
			Ignored:   true,
		}, nil
	}

	prevHistoryID := strings.TrimSpace(acct.Metadata["gmail_history_id"])
	if prevHistoryID != "" && compareHistoryID(notifHistoryID, prevHistoryID) <= 0 {
		return GSuiteWebhookResult{
			AccountID: acct.ID,
			Email:     acct.Email,
			HistoryID: prevHistoryID,
		}, nil
	}

	syncCtx, cancel := withBoundedTimeout(ctx, gmailHistoryTimeout)
	defer cancel()

	var (
		msgs         []GmailMessageSummary
		newHistoryID string
		fetchErr     error
	)
	if prevHistoryID != "" {
		msgs, newHistoryID, fetchErr = c.FetchMessagesSinceHistory(syncCtx, acct, prevHistoryID, gmailDefaultHistoryMx)
	} else {
		msgs, fetchErr = c.SearchMessages(syncCtx, acct.ID, "is:unread newer_than:1h", 5)
		newHistoryID = notifHistoryID
	}
	if fetchErr != nil {
		c.Store.UpdateSyncState(ProviderGSuite, acct.ID, "", fetchErr.Error())
		return GSuiteWebhookResult{}, fetchErr
	}

	nextHistoryID := maxHistoryID(prevHistoryID, notifHistoryID, newHistoryID)
	_ = c.Store.MergeMetadata(ProviderGSuite, acct.ID, map[string]string{
		"gmail_history_id": nextHistoryID,
	})
	c.Store.UpdateSyncState(ProviderGSuite, acct.ID, nextHistoryID, "")

	events := make([]publish.FleetEventEnvelope, 0, len(msgs))
	for _, m := range msgs {
		events = append(events, c.buildGSuiteEmailEvent(acct, m, nextHistoryID))
	}
	return GSuiteWebhookResult{
		AccountID: acct.ID,
		Email:     acct.Email,
		HistoryID: nextHistoryID,
		Events:    events,
	}, nil
}

func buildAndroidGmailIntentURL(webURL string) string {
	u, err := url.Parse(webURL)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Hostname(), "mail.google.com") {
		return ""
	}
	authorityPathQuery := u.Host + u.EscapedPath()
	if u.RawQuery != "" {
		authorityPathQuery += "?" + u.RawQuery
	}
	return fmt.Sprintf(
		"intent://%s#Intent;scheme=https;package=com.google.android.gm;S.browser_fallback_url=%s;end",
		authorityPathQuery,
		url.QueryEscape(webURL),
	)
}

func buildGSuiteEmailLinks(acct Account, m GmailMessageSummary) (string, []publish.FleetEventLink) {
	targetID := cmp.Or(strings.TrimSpace(m.ThreadID), strings.TrimSpace(m.ID))
	var webURL string
	if targetID != "" {
		escapedTarget := url.PathEscape(targetID)
		if cleanEmail := strings.TrimSpace(acct.Email); cleanEmail != "" {
			q := url.Values{}
			q.Set("authuser", cleanEmail)
			webURL = fmt.Sprintf("https://mail.google.com/mail/?%s#all/%s", q.Encode(), escapedTarget)
		} else {
			webURL = fmt.Sprintf("https://mail.google.com/mail/u/0/#all/%s", escapedTarget)
		}
	}
	appURLs := make(map[string]string)
	if webURL != "" {
		appURLs["ios"] = "googlegmail:///"
		if androidIntent := buildAndroidGmailIntentURL(webURL); androidIntent != "" {
			appURLs["android"] = androidIntent
		}
	}
	if cleanRFC := strings.TrimSpace(m.RFCMessageID); cleanRFC != "" {
		wrapped := "<" + strings.Trim(cleanRFC, "<>") + ">"
		if wrapped != "<>" {
			appURLs["macos"] = "message://" + url.PathEscape(wrapped)
		}
	}
	if len(appURLs) == 0 {
		appURLs = nil
	}
	if webURL == "" && len(appURLs) == 0 {
		return "", nil
	}
	return webURL, []publish.FleetEventLink{{
		Rel:      "source",
		Provider: "gmail",
		Label:    "Gmail",
		URL:      webURL,
		AppURLs:  appURLs,
	}}
}

func (c *GSuiteClient) buildGSuiteEmailEvent(acct Account, m GmailMessageSummary, historyID string) publish.FleetEventEnvelope {
	occurredAt := parseEmailTimestampRFC3339(m.Date, c.now().UTC())
	webURL, links := buildGSuiteEmailLinks(acct, m)
	return publish.FleetEventEnvelope{
		SchemaVersion: publish.FleetEventSchemaVersion,
		Type:          "bigboi.gsuite.email.received",
		Kind:          "custom",
		Source:        "gsuite",
		Actor:         m.From,
		Subject:       fmt.Sprintf("gsuite:email:%s:%s", acct.ID, m.ID),
		Severity:      "info",
		Title:         cmp.Or(m.Subject, "(no subject)"),
		Summary:       m.Snippet,
		URL:           webURL,
		Links:         links,
		Visibility:    "private",
		OccurredAt:    occurredAt,
		Entity: &publish.FleetEventEntity{
			Provider: ProviderGSuite,
			Account:  acct.ID,
			ThreadID: m.ThreadID,
		},
		DedupeKey: fmt.Sprintf("gsuite:email:%s:%s", acct.ID, m.ID),
		Payload: map[string]any{
			"visibility": "private",
			"account":    acct.ID,
			"email":      acct.Email,
			"messageId":  m.ID,
			"threadId":   m.ThreadID,
			"from":       m.From,
			"to":         m.To,
			"date":       m.Date,
			"historyId":  historyID,
			"transport":  "push",
		},
	}
}

func (c *GSuiteClient) resolveAccountByEmail(rawEmail string) (Account, bool) {
	if c == nil || c.Store == nil {
		return Account{}, false
	}
	target := strings.TrimSpace(rawEmail)
	var enabledAccounts []Account
	for _, a := range c.Store.List(ProviderGSuite) {
		if !a.Enabled {
			continue
		}
		enabledAccounts = append(enabledAccounts, a)
		if target != "" && strings.EqualFold(strings.TrimSpace(a.Email), target) {
			return a, true
		}
	}
	if len(enabledAccounts) == 1 && strings.TrimSpace(enabledAccounts[0].Email) == "" {
		return enabledAccounts[0], true
	}
	return Account{}, false
}

func (c *GSuiteClient) verifyPubSubAuth(ctx context.Context, headers http.Header, rawBody []byte) error {
	if c == nil || c.Store == nil {
		return ErrWebhookUnauthorized
	}
	defs := c.Store.Defaults()
	aud := strings.TrimSpace(defs.GooglePubSubAudience)
	saEmail := strings.TrimSpace(defs.GooglePubSubServiceAccount)
	sharedSecrets := c.collectGSuiteWebhookSecrets()

	// Fail closed if neither OIDC constraints nor a shared secret is configured.
	if len(sharedSecrets) == 0 && aud == "" && saEmail == "" {
		return ErrWebhookUnauthorized
	}

	if sigHdr := strings.TrimSpace(headers.Get("X-Fleet-Signature")); sigHdr != "" && len(sharedSecrets) > 0 {
		if verifyHMACSharedSecrets(sigHdr, rawBody, sharedSecrets) {
			return nil
		}
		return ErrWebhookUnauthorized
	}

	authHdr := strings.TrimSpace(headers.Get("Authorization"))
	bearer, hasBearer := cutBearerToken(authHdr)
	if !hasBearer || bearer == "" {
		return ErrWebhookUnauthorized
	}

	for _, sec := range sharedSecrets {
		if subtle.ConstantTimeCompare([]byte(bearer), []byte(sec)) == 1 {
			return nil
		}
	}

	if strings.Count(bearer, ".") == 2 && (aud != "" || saEmail != "") {
		if err := c.verifyGoogleOIDCJWT(ctx, bearer, aud, saEmail); err == nil {
			return nil
		}
	}

	return ErrWebhookUnauthorized
}

func (c *GSuiteClient) collectGSuiteWebhookSecrets() []string {
	var out []string
	seen := make(map[string]bool)
	add := func(raw string) {
		clean := strings.TrimSpace(raw)
		if clean != "" && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	defs := c.Store.Defaults()
	add(defs.GSuiteWebhookSecret)
	for _, a := range c.Store.List(ProviderGSuite) {
		if a.Enabled {
			add(a.WebhookSecret)
		}
	}
	return out
}

func verifyHMACSharedSecrets(sigHeader string, body []byte, secrets []string) bool {
	gotHex := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(sigHeader)), "sha256=")
	gotBytes, err := hex.DecodeString(gotHex)
	if err != nil || len(gotBytes) != sha256.Size {
		return false
	}
	for _, sec := range secrets {
		mac := hmac.New(sha256.New, []byte(sec))
		_, _ = mac.Write(body)
		if hmac.Equal(gotBytes, mac.Sum(nil)) {
			return true
		}
	}
	return false
}

func cutBearerToken(authHeader string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(authHeader), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	return strings.TrimSpace(parts[1]), true
}

func (c *GSuiteClient) verifyGoogleOIDCJWT(ctx context.Context, rawJWT, expectedAud, expectedEmail string) error {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return ErrWebhookUnauthorized
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ErrWebhookUnauthorized
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return ErrWebhookUnauthorized
	}
	if hdr.Alg != "RS256" || strings.TrimSpace(hdr.Kid) == "" {
		return ErrWebhookUnauthorized
	}

	claimBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ErrWebhookUnauthorized
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return ErrWebhookUnauthorized
	}

	pubKey, err := c.lookupGoogleJWK(ctx, hdr.Kid)
	if err != nil || pubKey == nil {
		return ErrWebhookUnauthorized
	}

	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], sigBytes); err != nil {
		return ErrWebhookUnauthorized
	}

	var claims struct {
		Iss           string          `json:"iss"`
		Aud           json.RawMessage `json:"aud"`
		Email         string          `json:"email"`
		EmailVerified bool            `json:"email_verified"`
		Exp           int64           `json:"exp"`
		Nbf           int64           `json:"nbf"`
	}
	if err := json.Unmarshal(claimBytes, &claims); err != nil {
		return ErrWebhookUnauthorized
	}

	if claims.Iss != "https://accounts.google.com" && claims.Iss != "accounts.google.com" {
		return ErrWebhookUnauthorized
	}
	nowUnix := c.now().UTC().Unix()
	if claims.Exp <= 0 || nowUnix > claims.Exp+int64(googleJWTClockSkew.Seconds()) {
		return ErrWebhookUnauthorized
	}
	if claims.Nbf > 0 && nowUnix+int64(googleJWTClockSkew.Seconds()) < claims.Nbf {
		return ErrWebhookUnauthorized
	}
	if expectedAud != "" && !jwtAudienceMatches(claims.Aud, expectedAud) {
		return ErrWebhookUnauthorized
	}
	if expectedEmail != "" {
		if !claims.EmailVerified || !strings.EqualFold(strings.TrimSpace(claims.Email), expectedEmail) {
			return ErrWebhookUnauthorized
		}
	}
	return nil
}

func jwtAudienceMatches(rawAud json.RawMessage, want string) bool {
	var single string
	if json.Unmarshal(rawAud, &single) == nil {
		return strings.TrimSpace(single) == want
	}
	var multi []string
	if json.Unmarshal(rawAud, &multi) == nil {
		for _, a := range multi {
			if strings.TrimSpace(a) == want {
				return true
			}
		}
	}
	return false
}

func (c *GSuiteClient) lookupGoogleJWK(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	now := c.now()
	c.jwksMu.Lock()
	if c.jwksKeys != nil && now.Sub(c.jwksFetchedAt) < googleJWKSCacheTTL {
		if key, ok := c.jwksKeys[kid]; ok {
			c.jwksMu.Unlock()
			return key, nil
		}
		if !c.jwksLastRefreshAttempt.IsZero() && now.Sub(c.jwksLastRefreshAttempt) < googleJWKSRefreshCooldown {
			c.jwksMu.Unlock()
			return nil, errors.New("google jwk not found")
		}
	}
	c.jwksLastRefreshAttempt = now
	c.jwksMu.Unlock()

	keys, err := c.fetchGoogleJWKS(ctx)
	if err != nil {
		return nil, err
	}

	c.jwksMu.Lock()
	c.jwksKeys = keys
	c.jwksFetchedAt = c.now()
	key := keys[kid]
	c.jwksMu.Unlock()
	if key == nil {
		return nil, errors.New("google jwk not found")
	}
	return key, nil
}

func (c *GSuiteClient) fetchGoogleJWKS(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	reqCtx, cancel := withBoundedTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.googleJWKSURL(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("google jwks endpoint returned HTTP %d", resp.StatusCode)
	}

	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, err
	}

	out := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Kty != "RSA" || k.Kid == "" || k.N == "" || k.E == "" {
			continue
		}
		nBytes, nErr := base64.RawURLEncoding.DecodeString(k.N)
		eBytes, eErr := base64.RawURLEncoding.DecodeString(k.E)
		if nErr != nil || eErr != nil || len(nBytes) == 0 || len(eBytes) == 0 {
			continue
		}
		eVal := 0
		for _, b := range eBytes {
			eVal = (eVal << 8) | int(b)
		}
		if eVal < 2 {
			continue
		}
		out[k.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: eVal,
		}
	}
	return out, nil
}

func isGoogleHTTPStatus(err error, statusCode int) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), fmt.Sprintf("returned HTTP %d:", statusCode))
}

func decodePubSubBase64(raw string) ([]byte, error) {
	clean := strings.TrimSpace(raw)
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(clean); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64 payload")
}

func parseFlexibleUintString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var u uint64
	if json.Unmarshal(raw, &u) == nil {
		return strconv.FormatUint(u, 10)
	}
	return ""
}

func parseFlexibleInt64(raw json.RawMessage) (int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, errors.New("empty integer")
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	return 0, fmt.Errorf("invalid integer %s", trimmed)
}

func compareHistoryID(a, b string) int {
	au, aErr := strconv.ParseUint(strings.TrimSpace(a), 10, 64)
	bu, bErr := strconv.ParseUint(strings.TrimSpace(b), 10, 64)
	if aErr == nil && bErr == nil {
		switch {
		case au < bu:
			return -1
		case au > bu:
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
}

func maxHistoryID(candidates ...string) string {
	best := ""
	for _, cand := range candidates {
		clean := strings.TrimSpace(cand)
		if clean == "" {
			continue
		}
		if best == "" || compareHistoryID(clean, best) > 0 {
			best = clean
		}
	}
	return best
}

func withBoundedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

func parseEmailTimestampRFC3339(rawDate string, fallback time.Time) string {
	clean := strings.TrimSpace(rawDate)
	if clean != "" {
		for _, layout := range []string{
			time.RFC3339,
			time.RFC1123Z,
			time.RFC1123,
			time.RFC822Z,
			time.RFC822,
			"Mon, _2 Jan 2006 15:04:05 -0700",
			"Mon, _2 Jan 2006 15:04:05 MST",
		} {
			if t, err := time.Parse(layout, clean); err == nil {
				return t.UTC().Format(time.RFC3339)
			}
		}
	}
	return fallback.UTC().Format(time.RFC3339)
}
