package publish

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultAutoPublishDebounce = 10 * time.Second
	defaultAutoPublishMaxWait  = 30 * time.Second
	maxPendingReasons          = 8
	scheduledPublishTimeout    = 5 * time.Minute
)

// AutoPublishStatus captures the live debounced auto-publish coordinator state.
type AutoPublishStatus struct {
	Enabled           bool     `json:"enabled"`
	State             string   `json:"state"` // "idle" | "scheduled" | "publishing" | "error"
	DebounceMs        int64    `json:"debounceMs"`
	ScheduledAt       string   `json:"scheduledAt,omitempty"`
	PendingReasons    []string `json:"pendingReasons,omitempty"`
	LastPublishedAt   string   `json:"lastPublishedAt,omitempty"`
	LastTrigger       string   `json:"lastTrigger,omitempty"`
	LastUploadedFiles int      `json:"lastUploadedFiles"`
	LastInvalidated   bool     `json:"lastInvalidated"`
	LastError         string   `json:"lastError,omitempty"`
}

// AutoPublishConfig configures an AutoPublisher instance.
type AutoPublishConfig struct {
	BaseConfig    Config
	Enabled       bool
	Debounce      time.Duration
	MaxWait       time.Duration
	PublishFunc   func(ctx context.Context, cfg Config) (Outcome, error)
	OnStateChange func(status AutoPublishStatus)
	OnPublished   func(ctx context.Context, outcome Outcome, trigger string)
	OnError       func(err error, trigger string)
}

// AutoPublisher serializes site publishes and coalesces rapid public-content mutations via debounce + max-wait.
type AutoPublisher struct {
	cfg       AutoPublishConfig
	publishFn func(ctx context.Context, cfg Config) (Outcome, error)
	wakeCh    chan struct{}

	runMu sync.Mutex

	stateMu           sync.Mutex
	started           bool
	stopCancel        context.CancelFunc
	doneCh            chan struct{}
	state             string
	dirty             bool
	publishing        bool
	firstDirtyAt      time.Time
	scheduledAt       time.Time
	pendingReasons    []string
	lastPublishedAt   string
	lastTrigger       string
	lastUploadedFiles int
	lastInvalidated   bool
	lastError         string
}

// NewAutoPublisher creates a debounced AutoPublisher coordinator.
func NewAutoPublisher(cfg AutoPublishConfig) *AutoPublisher {
	if cfg.Debounce <= 0 {
		cfg.Debounce = defaultAutoPublishDebounce
	}
	if cfg.MaxWait < 0 {
		cfg.MaxWait = 0
	} else if cfg.MaxWait == 0 {
		cfg.MaxWait = defaultAutoPublishMaxWait
	}
	if cfg.MaxWait > 0 && cfg.MaxWait < cfg.Debounce {
		cfg.MaxWait = cfg.Debounce
	}
	pubFn := cfg.PublishFunc
	if pubFn == nil {
		pubFn = PublishSite
	}
	return &AutoPublisher{
		cfg:       cfg,
		publishFn: pubFn,
		wakeCh:    make(chan struct{}, 1),
		state:     "idle",
	}
}

// Start runs the background debounce loop until ctx is cancelled or Stop is called.
func (a *AutoPublisher) Start(ctx context.Context) {
	a.stateMu.Lock()
	if a.started {
		a.stateMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	doneCh := make(chan struct{})
	a.started = true
	a.stopCancel = cancel
	a.doneCh = doneCh
	a.stateMu.Unlock()

	go func() {
		defer close(doneCh)
		a.loop(runCtx)
	}()
}

// Stop terminates the background debounce loop and waits for any in-flight scheduled publish to finish.
func (a *AutoPublisher) Stop() {
	a.stateMu.Lock()
	if !a.started {
		a.stateMu.Unlock()
		return
	}
	cancel := a.stopCancel
	doneCh := a.doneCh
	a.started = false
	a.stopCancel = nil
	a.doneCh = nil
	a.stateMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if doneCh != nil {
		<-doneCh
	}
}

// Schedule marks public content dirty and schedules a debounced publish when Enabled is true.
func (a *AutoPublisher) Schedule(reason string) {
	if !a.cfg.Enabled {
		return
	}
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		trimmed = "change"
	}

	now := time.Now().UTC()

	a.stateMu.Lock()
	if !a.dirty {
		a.dirty = true
		a.firstDirtyAt = now
	}
	if !slices.Contains(a.pendingReasons, trimmed) && len(a.pendingReasons) < maxPendingReasons {
		a.pendingReasons = append(a.pendingReasons, trimmed)
	}
	if a.publishing {
		a.stateMu.Unlock()
		return
	}
	a.scheduledAt = a.computeTargetTime(now)
	a.state = "scheduled"
	status := a.statusLocked()
	a.stateMu.Unlock()

	a.signalWake()
	a.notifyState(status)
}

// PublishNow cancels any pending timer and executes a serialized publish immediately.
func (a *AutoPublisher) PublishNow(ctx context.Context, reason string) (Outcome, error) {
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		trimmed = "manual"
	}
	outcome, _, err := a.runPublish(ctx, trimmed, false)
	return outcome, err
}

// Status returns a snapshot of the current AutoPublisher status.
func (a *AutoPublisher) Status() AutoPublishStatus {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return a.statusLocked()
}

func (a *AutoPublisher) loop(ctx context.Context) {
	timer := time.NewTimer(time.Hour)
	stopTimer(timer)
	defer timer.Stop()

	for {
		a.stateMu.Lock()
		hasSchedule := a.dirty && !a.publishing && !a.scheduledAt.IsZero()
		scheduledAt := a.scheduledAt
		a.stateMu.Unlock()

		stopTimer(timer)
		var timerCh <-chan time.Time
		if hasSchedule {
			wait := time.Until(scheduledAt)
			if wait < 0 {
				wait = 0
			}
			timer.Reset(wait)
			timerCh = timer.C
		}

		select {
		case <-ctx.Done():
			return
		case <-a.wakeCh:
		case <-timerCh:
			pubCtx, cancel := context.WithTimeout(ctx, scheduledPublishTimeout)
			_, _, _ = a.runPublish(pubCtx, "auto", true)
			cancel()
		}
	}
}

func (a *AutoPublisher) runPublish(ctx context.Context, reason string, onlyIfDue bool) (Outcome, bool, error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()

	now := time.Now().UTC()

	a.stateMu.Lock()
	if onlyIfDue {
		if !a.dirty || a.scheduledAt.IsZero() || now.Before(a.scheduledAt) {
			a.stateMu.Unlock()
			return Outcome{}, false, nil
		}
	}
	trigger := reason
	if len(a.pendingReasons) > 0 && onlyIfDue {
		trigger = strings.Join(a.pendingReasons, ",")
	}
	a.dirty = false
	a.firstDirtyAt = time.Time{}
	a.scheduledAt = time.Time{}
	a.pendingReasons = nil
	a.publishing = true
	a.state = "publishing"
	a.lastError = ""
	startStatus := a.statusLocked()
	cfg := a.cfg.BaseConfig
	cfg.Trigger = trigger
	a.stateMu.Unlock()

	a.notifyState(startStatus)

	outcome, err := a.publishFn(ctx, cfg)
	doneAt := time.Now().UTC()

	a.stateMu.Lock()
	a.publishing = false
	a.lastTrigger = trigger
	if err != nil {
		a.lastError = err.Error()
		if a.dirty {
			a.scheduledAt = a.computeTargetTime(doneAt)
			a.state = "scheduled"
		} else {
			a.state = "error"
		}
	} else {
		a.lastPublishedAt = doneAt.Format(time.RFC3339)
		a.lastUploadedFiles = outcome.UploadedFiles
		a.lastInvalidated = outcome.Invalidated
		a.lastError = ""
		if a.dirty {
			a.scheduledAt = a.computeTargetTime(doneAt)
			a.state = "scheduled"
		} else {
			a.state = "idle"
		}
	}
	needsWake := a.dirty && a.state == "scheduled"
	endStatus := a.statusLocked()
	a.stateMu.Unlock()

	if err != nil {
		if a.cfg.OnError != nil {
			a.cfg.OnError(err, trigger)
		}
	} else if a.cfg.OnPublished != nil {
		a.cfg.OnPublished(ctx, outcome, trigger)
	}
	if needsWake {
		a.signalWake()
	}
	a.notifyState(endStatus)
	return outcome, true, err
}

func (a *AutoPublisher) computeTargetTime(now time.Time) time.Time {
	target := now.Add(a.cfg.Debounce)
	if a.cfg.MaxWait > 0 && !a.firstDirtyAt.IsZero() {
		capTime := a.firstDirtyAt.Add(a.cfg.MaxWait)
		if target.After(capTime) {
			target = capTime
		}
	}
	return target
}

func (a *AutoPublisher) statusLocked() AutoPublishStatus {
	var scheduledAtStr string
	if !a.scheduledAt.IsZero() {
		scheduledAtStr = a.scheduledAt.UTC().Format(time.RFC3339)
	}
	var reasons []string
	if len(a.pendingReasons) > 0 {
		reasons = slices.Clone(a.pendingReasons)
	}
	return AutoPublishStatus{
		Enabled:           a.cfg.Enabled,
		State:             a.state,
		DebounceMs:        a.cfg.Debounce.Milliseconds(),
		ScheduledAt:       scheduledAtStr,
		PendingReasons:    reasons,
		LastPublishedAt:   a.lastPublishedAt,
		LastTrigger:       a.lastTrigger,
		LastUploadedFiles: a.lastUploadedFiles,
		LastInvalidated:   a.lastInvalidated,
		LastError:         a.lastError,
	}
}

func (a *AutoPublisher) signalWake() {
	select {
	case a.wakeCh <- struct{}{}:
	default:
	}
}

func (a *AutoPublisher) notifyState(status AutoPublishStatus) {
	if a.cfg.OnStateChange != nil {
		a.cfg.OnStateChange(status)
	}
}

func stopTimer(timer *time.Timer) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}
