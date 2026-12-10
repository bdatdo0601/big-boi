package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/store"
)

type fakeSQS struct {
	messages []PolledMessage
	deleted  []string
}

func (f *fakeSQS) ReceiveMessages(_ context.Context, _ string, _ int32) ([]PolledMessage, error) {
	return f.messages, nil
}

func (f *fakeSQS) DeleteMessage(_ context.Context, _, receipt string) error {
	f.deleted = append(f.deleted, receipt)
	return nil
}

func TestProcessBatchMobileShare(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>Go Dev</title><meta property="og:description" content="Official Go site"></head></html>`))
	}))
	defer metaSrv.Close()

	sqsClient := &fakeSQS{
		messages: []PolledMessage{
			{
				MessageID:     "m1",
				ReceiptHandle: "rh-1",
				Body:          `{"kind":"mobile-share","id":"share1","receivedAt":"2026-12-09T12:00:00Z","payload":{"url":"` + metaSrv.URL + `","tags":["go"],"visibility":"private","sharedAt":"2026-12-09T12:00:00Z"}}`,
			},
		},
	}

	res, err := ProcessBatch(ctx, WorkerDeps{
		SQS:        sqsClient,
		Repo:       repo,
		MediaDir:   t.TempDir(),
		QueueURL:   "https://sqs.us-east-1.amazonaws.com/123/q",
		HTTPClient: metaSrv.Client(),
		Now:        func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil || res.Processed != 1 || res.Failed != 0 || len(sqsClient.deleted) != 1 {
		t.Fatalf("unexpected ProcessBatch result: %+v deleted=%v err=%v", res, sqsClient.deleted, err)
	}
	got, err := repo.GetReference(ctx, "ref-share1")
	if err != nil || got == nil || got.Title != "Go Dev" || got.Visibility != "private" {
		t.Fatalf("unexpected saved reference: %+v err=%v", got, err)
	}
}
