package integrations

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func signTestRS256JWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrBytes, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": kid,
	})
	if err != nil {
		t.Fatal(err)
	}
	claimBytes, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(claimBytes)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func serveTestJWKS(t *testing.T, kid string, pub *rsa.PublicKey) *httptest.Server {
	t.Helper()
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": kid,
				"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(eBytes),
			}},
		})
	}))
}

func makePubSubEnvelope(t *testing.T, email string, historyID any) []byte {
	t.Helper()
	inner, err := json.Marshal(map[string]any{
		"emailAddress": email,
		"historyId":    historyID,
	})
	if err != nil {
		t.Fatal(err)
	}
	outer, err := json.Marshal(map[string]any{
		"message": map[string]any{
			"data":      base64.StdEncoding.EncodeToString(inner),
			"messageId": "ps-msg-1",
		},
		"subscription": "projects/demo-project/subscriptions/gmail-push",
	})
	if err != nil {
		t.Fatal(err)
	}
	return outer
}

func TestGSuitePubSubOIDCVerificationAndDeltaSync(t *testing.T) {
	t.Parallel()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwksSrv := serveTestJWKS(t, "test-kid-1", &priv.PublicKey)
	defer jwksSrv.Close()

	var (
		historyCalls atomic.Int32
		watchCalls   atomic.Int32
	)
	gmailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/users/me/watch":
			watchCalls.Add(1)
			_, _ = w.Write([]byte(`{"historyId":"100","expiration":"1893456000000"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/users/me/history":
			historyCalls.Add(1)
			if got := r.URL.Query().Get("startHistoryId"); got != "100" {
				t.Fatalf("expected startHistoryId=100, got %q", got)
			}
			_, _ = w.Write([]byte(`{
				"history": [
					{
						"id": "105",
						"messagesAdded": [
							{"message": {"id": "msg-inbox-1", "threadId": "thr-1", "labelIds": ["INBOX", "UNREAD"]}},
							{"message": {"id": "msg-sent-1", "threadId": "thr-2", "labelIds": ["SENT"]}}
						]
					}
				],
				"historyId": "110"
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/users/me/messages/msg-inbox-1":
			_, _ = w.Write([]byte(`{
				"id": "msg-inbox-1",
				"threadId": "thr-1",
				"labelIds": ["INBOX", "UNREAD"],
				"snippet": "Hello from push",
				"payload": {
					"headers": [
						{"name": "From", "value": "sender@example.com"},
						{"name": "To", "value": "user@example.com"},
						{"name": "Subject", "value": "Push Email"},
						{"name": "Date", "value": "Tue, 15 Dec 2026 12:00:00 +0000"}
					]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gmailSrv.Close()

	now := time.Date(2026, 12, 15, 19, 0, 0, 0, time.UTC)
	st := NewStore(t.TempDir(), "gsuite-push-secret", EnvDefaults{
		GooglePubSubTopic:          "projects/demo-project/topics/gmail-push",
		GooglePubSubAudience:       "https://inbox.fleet.example.com/in/tok/gsuite",
		GooglePubSubServiceAccount: "pubsub-push@demo-project.iam.gserviceaccount.com",
	})
	_, err = st.Upsert(Account{
		ID:          "personal",
		Provider:    ProviderGSuite,
		Email:       "user@example.com",
		Enabled:     true,
		AccessToken: "access-tok",
	})
	if err != nil {
		t.Fatal(err)
	}

	cli := NewGSuiteClient(st, "gsuite-push-secret", gmailSrv.Client())
	cli.GmailBaseURL = gmailSrv.URL
	cli.GoogleJWKSURL = jwksSrv.URL
	cli.nowFn = func() time.Time { return now }

	// 1. Register watch and verify baseline history_id & topic metadata are saved.
	watchRes, err := cli.WatchMailbox(t.Context(), "personal", "")
	if err != nil {
		t.Fatalf("WatchMailbox failed: %v", err)
	}
	if watchRes.HistoryID != "100" || watchCalls.Load() != 1 {
		t.Fatalf("unexpected WatchMailbox result: %+v calls=%d", watchRes, watchCalls.Load())
	}

	// Renewing watch with existing history_id must NOT overwrite gmail_history_id.
	_ = st.MergeMetadata(ProviderGSuite, "personal", map[string]string{
		"gmail_watch_expiration": now.Add(2 * time.Hour).Format(time.RFC3339),
	})
	statuses := cli.EnsureActiveWatches(t.Context())
	if len(statuses) != 1 || statuses[0].Action != "renewed" {
		t.Fatalf("expected watch renewal, got %+v", statuses)
	}

	body := makePubSubEnvelope(t, "user@example.com", 110)

	// 2. Reject wrong audience, wrong SA email, expired exp, and tampered token.
	badCases := []struct {
		name   string
		claims map[string]any
		tamper bool
	}{
		{
			name: "wrong_aud",
			claims: map[string]any{
				"iss":            "https://accounts.google.com",
				"aud":            "https://wrong.example.com",
				"email":          "pubsub-push@demo-project.iam.gserviceaccount.com",
				"email_verified": true,
				"exp":            now.Add(5 * time.Minute).Unix(),
			},
		},
		{
			name: "wrong_email",
			claims: map[string]any{
				"iss":            "https://accounts.google.com",
				"aud":            "https://inbox.fleet.example.com/in/tok/gsuite",
				"email":          "attacker@example.com",
				"email_verified": true,
				"exp":            now.Add(5 * time.Minute).Unix(),
			},
		},
		{
			name: "expired_jwt",
			claims: map[string]any{
				"iss":            "https://accounts.google.com",
				"aud":            "https://inbox.fleet.example.com/in/tok/gsuite",
				"email":          "pubsub-push@demo-project.iam.gserviceaccount.com",
				"email_verified": true,
				"exp":            now.Add(-5 * time.Minute).Unix(),
			},
		},
		{
			name: "tampered_sig",
			claims: map[string]any{
				"iss":            "https://accounts.google.com",
				"aud":            "https://inbox.fleet.example.com/in/tok/gsuite",
				"email":          "pubsub-push@demo-project.iam.gserviceaccount.com",
				"email_verified": true,
				"exp":            now.Add(5 * time.Minute).Unix(),
			},
			tamper: true,
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			tok := signTestRS256JWT(t, priv, "test-kid-1", tc.claims)
			if tc.tamper {
				tok += "tamper"
			}
			hdr := http.Header{"Authorization": []string{"Bearer " + tok}}
			_, wErr := cli.HandlePubSubWebhook(t.Context(), hdr, body)
			if !errors.Is(wErr, ErrWebhookUnauthorized) {
				t.Fatalf("expected ErrWebhookUnauthorized for %s, got %v", tc.name, wErr)
			}
		})
	}

	// 3. Valid OIDC JWT succeeds, fetches history, skips SENT message, emits private event.
	validTok := signTestRS256JWT(t, priv, "test-kid-1", map[string]any{
		"iss":            "https://accounts.google.com",
		"aud":            "https://inbox.fleet.example.com/in/tok/gsuite",
		"email":          "pubsub-push@demo-project.iam.gserviceaccount.com",
		"email_verified": true,
		"exp":            now.Add(5 * time.Minute).Unix(),
	})
	res, err := cli.HandlePubSubWebhook(t.Context(), http.Header{"Authorization": []string{"Bearer " + validTok}}, body)
	if err != nil {
		t.Fatalf("HandlePubSubWebhook valid OIDC failed: %v", err)
	}
	if res.AccountID != "personal" || res.HistoryID != "110" || len(res.Events) != 1 {
		t.Fatalf("unexpected webhook result: %+v", res)
	}
	ev := res.Events[0]
	if ev.Type != "bigboi.gsuite.email.received" || ev.Visibility != "private" || ev.Title != "Push Email" {
		t.Fatalf("unexpected event envelope: %+v", ev)
	}
	if ev.DedupeKey != "gsuite:email:personal:msg-inbox-1" || ev.Payload["transport"] != "push" {
		t.Fatalf("unexpected event dedupe/payload: %+v", ev)
	}

	// 4. Duplicate/older historyId is a clean no-op without calling Gmail history API again.
	dupBody := makePubSubEnvelope(t, "user@example.com", "105")
	dupRes, err := cli.HandlePubSubWebhook(t.Context(), http.Header{"Authorization": []string{"Bearer " + validTok}}, dupBody)
	if err != nil {
		t.Fatalf("duplicate history webhook failed: %v", err)
	}
	if len(dupRes.Events) != 0 || historyCalls.Load() != 1 {
		t.Fatalf("expected duplicate historyId to be ignored, events=%d historyCalls=%d", len(dupRes.Events), historyCalls.Load())
	}

	// 5. Unknown emailAddress is cleanly ignored.
	unkBody := makePubSubEnvelope(t, "other@example.com", "999")
	unkRes, err := cli.HandlePubSubWebhook(t.Context(), http.Header{"Authorization": []string{"Bearer " + validTok}}, unkBody)
	if err != nil || !unkRes.Ignored || len(unkRes.Events) != 0 {
		t.Fatalf("expected unknown email ignored, got res=%+v err=%v", unkRes, err)
	}
}

func TestGSuitePubSubSharedSecretFailClosedAnd404Fallback(t *testing.T) {
	t.Parallel()

	// Fail closed when no shared secret and no OIDC audience/SA are configured.
	unconfiguredStore := NewStore(t.TempDir(), "s", EnvDefaults{})
	unconfiguredCli := NewGSuiteClient(unconfiguredStore, "s", nil)
	_, err := unconfiguredCli.HandlePubSubWebhook(context.Background(), http.Header{"Authorization": []string{"Bearer anything"}}, makePubSubEnvelope(t, "user@example.com", "50"))
	if !errors.Is(err, ErrWebhookUnauthorized) {
		t.Fatalf("expected ErrWebhookUnauthorized when unconfigured, got %v", err)
	}

	// Shared secret (X-Fleet-Signature & Bearer) + HTTP 404 stale historyId fallback.
	gmailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/users/me/history":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Start history id too old"}}`))
		case "/users/me/profile":
			_, _ = w.Write([]byte(`{"emailAddress":"user@example.com","historyId":"500"}`))
		case "/users/me/messages":
			_, _ = w.Write([]byte(`{"messages":[{"id":"fallback-msg-1","threadId":"thr-fb"}]}`))
		case "/users/me/messages/fallback-msg-1":
			_, _ = w.Write([]byte(`{"id":"fallback-msg-1","threadId":"thr-fb","snippet":"Fallback snippet","payload":{"headers":[{"name":"Subject","value":"Recovered Mail"},{"name":"From","value":"sender@example.com"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gmailSrv.Close()

	st := NewStore(t.TempDir(), "s", EnvDefaults{
		GSuiteWebhookSecret: "shared-gsuite-secret",
	})
	_, err = st.Upsert(Account{
		ID:          "personal",
		Provider:    ProviderGSuite,
		Email:       "user@example.com",
		Enabled:     true,
		AccessToken: "access-tok",
		Metadata: map[string]string{
			"gmail_history_id": "10",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cli := NewGSuiteClient(st, "s", gmailSrv.Client())
	cli.GmailBaseURL = gmailSrv.URL

	body := makePubSubEnvelope(t, "user@example.com", "200")
	mac := hmac.New(sha256.New, []byte("shared-gsuite-secret"))
	_, _ = mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	// Wrong secret rejected.
	_, err = cli.HandlePubSubWebhook(t.Context(), http.Header{"Authorization": []string{"Bearer wrong-secret"}}, body)
	if !errors.Is(err, ErrWebhookUnauthorized) {
		t.Fatalf("expected ErrWebhookUnauthorized on wrong bearer secret, got %v", err)
	}

	// Valid HMAC X-Fleet-Signature succeeds and runs 404 fallback.
	res, err := cli.HandlePubSubWebhook(t.Context(), http.Header{"X-Fleet-Signature": []string{sig}}, body)
	if err != nil {
		t.Fatalf("expected HMAC webhook success, got %v", err)
	}
	if res.HistoryID != "500" || len(res.Events) != 1 || res.Events[0].Title != "Recovered Mail" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}

	// Also check Bearer shared secret auth and ExtrasStatus reporting.
	_ = st.MergeMetadata(ProviderGSuite, "personal", map[string]string{
		"pubsub_topic":           "projects/demo-project/topics/gmail-push",
		"gmail_watch_expiration": time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339),
	})
	extras := cli.ExtrasStatus(t.Context())
	if !extras.PushConfigured || extras.WatchActiveCount != 1 || !strings.Contains(extras.PubSubTopic, "gmail-push") {
		t.Fatalf("unexpected ExtrasStatus push fields: %+v", extras)
	}

	_, err = cli.HandlePubSubWebhook(t.Context(), http.Header{"Authorization": []string{"Bearer shared-gsuite-secret"}}, makePubSubEnvelope(t, "user@example.com", "501"))
	if err != nil {
		t.Fatalf("expected Bearer shared secret auth to succeed, got %v", err)
	}
}
