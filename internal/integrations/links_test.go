package integrations

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestGSuiteEmailEventEmitsWebAndMailLinks(t *testing.T) {
	t.Parallel()
	gs := &GSuiteClient{}
	acct := Account{
		ID:       "work",
		Provider: ProviderGSuite,
		Email:    "user@example.com",
	}
	msg := GmailMessageSummary{
		ID:           "gm-100",
		ThreadID:     "thr-100",
		RFCMessageID: "<cab-123@example.com>",
		From:         "Sample User <user@example.com>",
		Subject:      "Quarterly roadmap",
		Snippet:      "Please review",
	}

	ev := gs.buildGSuiteEmailEvent(acct, msg, "999")
	wantWeb := "https://mail.google.com/mail/?authuser=user%40example.com#all/thr-100"
	if ev.URL != wantWeb {
		t.Fatalf("expected URL %q, got %q", wantWeb, ev.URL)
	}
	if strings.Contains(ev.URL, "/mail/u/user@example.com") {
		t.Fatalf("expected Gmail URL not to use email in /mail/u/ path segment, got %q", ev.URL)
	}
	if len(ev.Links) != 1 {
		t.Fatalf("expected 1 Gmail link, got %+v", ev.Links)
	}
	if ev.Links[0].Provider != "gmail" || ev.Links[0].URL != wantWeb {
		t.Fatalf("unexpected Gmail link: %+v", ev.Links[0])
	}
	wantMail := "message://%3Ccab-123@example.com%3E"
	if ev.Links[0].AppURLs["macos"] != wantMail {
		t.Fatalf("expected Apple Mail macOS link %q, got %+v", wantMail, ev.Links[0].AppURLs)
	}
	if ev.Links[0].AppURLs["ios"] != "googlegmail:///" {
		t.Fatalf("expected iOS Gmail link %q, got %+v", "googlegmail:///", ev.Links[0].AppURLs)
	}
	wantAndroid := "intent://mail.google.com/mail/?authuser=user%40example.com#Intent;scheme=https;package=com.google.android.gm;S.browser_fallback_url=" + url.QueryEscape(wantWeb) + ";end"
	if got := ev.Links[0].AppURLs["android"]; got != wantAndroid || strings.Count(got, "#") != 1 {
		t.Fatalf("expected Android Gmail intent link %q, got %q", wantAndroid, got)
	}

	plusAcct := Account{
		ID:       "work-plus",
		Provider: ProviderGSuite,
		Email:    "user+work@example.com",
	}
	plusEv := gs.buildGSuiteEmailEvent(plusAcct, msg, "1000")
	wantPlusWeb := "https://mail.google.com/mail/?authuser=user%2Bwork%40example.com#all/thr-100"
	wantPlusAndroid := "intent://mail.google.com/mail/?authuser=user%2Bwork%40example.com#Intent;scheme=https;package=com.google.android.gm;S.browser_fallback_url=" + url.QueryEscape(wantPlusWeb) + ";end"
	if plusEv.URL != wantPlusWeb || len(plusEv.Links) != 1 || plusEv.Links[0].URL != wantPlusWeb {
		t.Fatalf("expected plus-addressed URL %q, got url=%q links=%+v", wantPlusWeb, plusEv.URL, plusEv.Links)
	}
	if plusEv.Links[0].AppURLs["ios"] != "googlegmail:///" || plusEv.Links[0].AppURLs["android"] != wantPlusAndroid {
		t.Fatalf("unexpected plus-addressed mobile app links: %+v", plusEv.Links[0].AppURLs)
	}

	fallbackAcct := Account{
		ID:       "default",
		Provider: ProviderGSuite,
	}
	fallbackMsg := GmailMessageSummary{
		ID: "gm-100",
	}
	fallbackEv := gs.buildGSuiteEmailEvent(fallbackAcct, fallbackMsg, "1001")
	wantFallbackWeb := "https://mail.google.com/mail/u/0/#all/gm-100"
	wantFallbackAndroid := "intent://mail.google.com/mail/u/0/#Intent;scheme=https;package=com.google.android.gm;S.browser_fallback_url=" + url.QueryEscape(wantFallbackWeb) + ";end"
	if fallbackEv.URL != wantFallbackWeb || len(fallbackEv.Links) != 1 || fallbackEv.Links[0].URL != wantFallbackWeb {
		t.Fatalf("expected empty-email fallback URL %q, got url=%q links=%+v", wantFallbackWeb, fallbackEv.URL, fallbackEv.Links)
	}
	if fallbackEv.Links[0].AppURLs["ios"] != "googlegmail:///" || fallbackEv.Links[0].AppURLs["android"] != wantFallbackAndroid {
		t.Fatalf("unexpected empty-email mobile app links: %+v", fallbackEv.Links[0].AppURLs)
	}
	if _, hasMacOS := fallbackEv.Links[0].AppURLs["macos"]; hasMacOS {
		t.Fatalf("expected no macos link without RFCMessageID, got %+v", fallbackEv.Links[0].AppURLs)
	}
}

func TestGitHubWebhookEmitsURLAndLinks(t *testing.T) {
	t.Parallel()
	secret := "test-webhook-secret"
	store := NewStore(t.TempDir(), "test-secret", EnvDefaults{GitHubWebhookSecret: secret})
	gh := &GitHubClient{Store: store}

	body := []byte(`{
		"action": "opened",
		"repository": {"full_name": "org/repo", "private": false, "html_url": "https://github.com/org/repo"},
		"sender": {"login": "sampleuser"},
		"pull_request": {"number": 155, "title": "Add links", "html_url": "https://github.com/org/repo/pull/155"}
	}`)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	hdrs := http.Header{}
	hdrs.Set("X-GitHub-Event", "pull_request")
	hdrs.Set("X-GitHub-Delivery", "deliv-1")
	hdrs.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))

	ev, _, err := gh.ParseAndVerifyWebhook(hdrs, body)
	if err != nil {
		t.Fatalf("ParseAndVerifyWebhook failed: %v", err)
	}
	if ev.URL != "https://github.com/org/repo/pull/155" {
		t.Fatalf("unexpected webhook URL %q", ev.URL)
	}
	if len(ev.Links) != 2 {
		t.Fatalf("expected 2 GitHub links, got %+v", ev.Links)
	}
	if ev.Links[0].Label != "PR #155" || ev.Links[1].URL != "https://github.com/org/repo" {
		t.Fatalf("unexpected GitHub links: %+v", ev.Links)
	}
}

func TestMessagingEventLinkBuildersAndNormalization(t *testing.T) {
	t.Parallel()
	imLinks := buildIMessageEventLinks(false, "+15550100100", "iMessage;-;+15550100100")
	if len(imLinks) != 1 || imLinks[0].AppURLs["macos"] != "imessage://+15550100100" || imLinks[0].AppURLs["ios"] != "sms://+15550100100" {
		t.Fatalf("unexpected iMessage links: %+v", imLinks)
	}
	if strings.Contains(imLinks[0].AppURLs["ios"], "body=") {
		t.Fatalf("sms app link must never include body param: %+v", imLinks[0])
	}
	if grp := buildIMessageEventLinks(true, "+15550100100", "chat123"); len(grp) != 0 {
		t.Fatalf("expected no 1:1 links for group iMessage chat, got %+v", grp)
	}

	sigLinks := buildSignalEventLinks(false, "+15550100100", "+15550100100")
	if len(sigLinks) != 1 || sigLinks[0].AppURLs["default"] != "sgnl://signal.me/#p/+15550100100" {
		t.Fatalf("unexpected Signal links: %+v", sigLinks)
	}
	if uuidLinks := buildSignalEventLinks(false, "uuid-1234", "me"); len(uuidLinks) != 0 {
		t.Fatalf("expected no Signal deep link without E.164 phone, got %+v", uuidLinks)
	}

	gmURL, gmLinks := buildGMessagesEventLinks("conv-42")
	if gmURL != "https://messages.google.com/web/conversations/conv-42" || len(gmLinks) != 1 {
		t.Fatalf("unexpected Google Messages links: url=%q links=%+v", gmURL, gmLinks)
	}

	norm := normalizeMessagingBusEvent(FleetBusEvent{
		Type:  "bigboi.gmessages.message",
		Links: gmLinks,
	}, ProviderGMessages)
	if norm.URL != gmURL {
		t.Fatalf("expected normalizeMessagingBusEvent to backfill URL %q, got %q", gmURL, norm.URL)
	}
}
