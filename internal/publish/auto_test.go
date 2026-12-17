package publish

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutoPublisherCoalescesAndFlushesOnMaxWait(t *testing.T) {
	var (
		mu             sync.Mutex
		calls          int
		triggers       []string
		configTriggers []string
	)
	publishedCh := make(chan string, 10)

	ap := NewAutoPublisher(AutoPublishConfig{
		Enabled:  true,
		Debounce: 60 * time.Millisecond,
		MaxWait:  130 * time.Millisecond,
		PublishFunc: func(_ context.Context, cfg Config) (Outcome, error) {
			mu.Lock()
			calls++
			configTriggers = append(configTriggers, cfg.Trigger)
			mu.Unlock()
			return Outcome{UploadedFiles: 2, Invalidated: true}, nil
		},
		OnPublished: func(_ context.Context, _ Outcome, trigger string) {
			mu.Lock()
			triggers = append(triggers, trigger)
			mu.Unlock()
			publishedCh <- trigger
		},
	})
	ap.Start(context.Background())
	defer ap.Stop()

	// Rapid burst should coalesce into 1 publish.
	ap.Schedule("post.updated")
	time.Sleep(20 * time.Millisecond)
	ap.Schedule("media.updated")
	time.Sleep(20 * time.Millisecond)
	ap.Schedule("post.updated")

	select {
	case trig := <-publishedCh:
		if trig != "post.updated,media.updated" {
			t.Fatalf("unexpected coalesced trigger %q", trig)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for debounced publish")
	}

	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	if calls != 1 {
		t.Fatalf("expected 1 coalesced publish, got %d", calls)
	}
	if len(configTriggers) != 1 || configTriggers[0] != "post.updated,media.updated" {
		t.Fatalf("expected PublishFunc to receive coalesced Trigger, got %v", configTriggers)
	}
	mu.Unlock()

	// Continuous edits longer than MaxWait should still flush by MaxWait.
	for range 8 {
		ap.Schedule("continuous.edit")
		time.Sleep(25 * time.Millisecond)
	}
	select {
	case <-publishedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected MaxWait to force publish during continuous edits")
	}
}

func TestAutoPublisherReschedulesDirtyEditsDuringPublish(t *testing.T) {
	startedFirst := make(chan struct{})
	releaseFirst := make(chan struct{})
	doneCh := make(chan int, 5)
	var count atomic.Int32

	ap := NewAutoPublisher(AutoPublishConfig{
		Enabled:  true,
		Debounce: 40 * time.Millisecond,
		MaxWait:  200 * time.Millisecond,
		PublishFunc: func(_ context.Context, _ Config) (Outcome, error) {
			n := int(count.Add(1))
			if n == 1 {
				close(startedFirst)
				<-releaseFirst
			}
			doneCh <- n
			return Outcome{UploadedFiles: 1}, nil
		},
	})
	ap.Start(context.Background())
	defer ap.Stop()

	ap.Schedule("first")
	<-startedFirst

	// Edit arrives mid-flight while publish #1 is running.
	ap.Schedule("midflight")
	close(releaseFirst)

	var got []int
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case n := <-doneCh:
			got = append(got, n)
		case <-deadline:
			t.Fatalf("expected 2 serialized publishes, got %v", got)
		}
	}
	if got[0] != 1 || got[1] != 2 {
		t.Fatalf("expected sequential [1 2], got %v", got)
	}
}

func TestAutoPublisherManualPublishCancelsTimerAndHandlesErrors(t *testing.T) {
	var (
		calls          atomic.Int32
		failRun        atomic.Bool
		mu             sync.Mutex
		configTriggers []string
	)
	ap := NewAutoPublisher(AutoPublishConfig{
		Enabled:  true,
		Debounce: 250 * time.Millisecond,
		MaxWait:  500 * time.Millisecond,
		PublishFunc: func(_ context.Context, cfg Config) (Outcome, error) {
			calls.Add(1)
			mu.Lock()
			configTriggers = append(configTriggers, cfg.Trigger)
			mu.Unlock()
			if failRun.Load() {
				return Outcome{}, errors.New("boom")
			}
			return Outcome{UploadedFiles: 3, Invalidated: true}, nil
		},
	})
	ap.Start(context.Background())
	defer ap.Stop()

	ap.Schedule("pending")
	if st := ap.Status(); st.State != "scheduled" {
		t.Fatalf("expected scheduled state, got %+v", st)
	}

	out, err := ap.PublishNow(context.Background(), "studio.manual")
	if err != nil || out.UploadedFiles != 3 {
		t.Fatalf("PublishNow failed: out=%+v err=%v", out, err)
	}

	// Waiting past the original debounce must NOT double-publish.
	time.Sleep(320 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("expected 1 total publish after PublishNow cancelled timer, got %d", calls.Load())
	}
	mu.Lock()
	if len(configTriggers) != 1 || configTriggers[0] != "studio.manual" {
		mu.Unlock()
		t.Fatalf("expected PublishNow to pass Trigger=studio.manual, got %v", configTriggers)
	}
	mu.Unlock()

	// Error transitions state to error, and subsequent success clears it back to idle.
	failRun.Store(true)
	if _, err := ap.PublishNow(context.Background(), "fail.test"); err == nil {
		t.Fatal("expected error on failing publish")
	}
	if st := ap.Status(); st.State != "error" || st.LastError == "" {
		t.Fatalf("expected error state, got %+v", st)
	}

	failRun.Store(false)
	if _, err := ap.PublishNow(context.Background(), "recover.test"); err != nil {
		t.Fatalf("expected recovery publish to succeed: %v", err)
	}
	if st := ap.Status(); st.State != "idle" || st.LastError != "" {
		t.Fatalf("expected idle state after recovery, got %+v", st)
	}
}

func TestAutoPublisherDisabledSkipsScheduleButAllowsManual(t *testing.T) {
	var calls atomic.Int32
	ap := NewAutoPublisher(AutoPublishConfig{
		Enabled:  false,
		Debounce: 20 * time.Millisecond,
		PublishFunc: func(_ context.Context, _ Config) (Outcome, error) {
			calls.Add(1)
			return Outcome{UploadedFiles: 1}, nil
		},
	})
	ap.Start(context.Background())
	defer ap.Stop()

	ap.Schedule("ignored")
	time.Sleep(60 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 calls when disabled, got %d", calls.Load())
	}

	if _, err := ap.PublishNow(context.Background(), "manual"); err != nil {
		t.Fatalf("PublishNow while disabled failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 manual publish, got %d", calls.Load())
	}
}
