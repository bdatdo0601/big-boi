package vault

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	legacyLaunchAgentLabel = "io.github.bdatdo0601.fleet.obsidian-sync.personal.plist"
	syncLogRingCapacity    = 100
	syncMinBackoff         = 2 * time.Second
	syncMaxBackoff         = 60 * time.Second
	syncStopGrace          = 5 * time.Second
)

// SyncStatus describes runtime state of the `ob sync --continuous` supervisor.
type SyncStatus struct {
	Enabled                   bool     `json:"enabled"`
	Running                   bool     `json:"running"`
	OBBin                     string   `json:"obBin,omitempty"`
	OBFound                   bool     `json:"obFound"`
	HasDotObsidian            bool     `json:"hasDotObsidian"`
	LegacyLaunchAgentDetected bool     `json:"legacyLaunchAgentDetected"`
	LastError                 string   `json:"lastError,omitempty"`
	RestartCount              int      `json:"restartCount"`
	LastStartedAt             string   `json:"lastStartedAt,omitempty"`
	RecentLogs                []string `json:"recentLogs,omitempty"`
}

// FindOBBinary locates the Obsidian CLI `ob` binary from override or common install locations.
func FindOBBinary(override string) string {
	if raw := strings.TrimSpace(override); raw != "" {
		expanded := ExpandHome(raw)
		if info, err := os.Stat(expanded); err == nil && !info.IsDir() {
			return expanded
		}
		return ""
	}
	if p, err := exec.LookPath("ob"); err == nil && p != "" {
		return p
	}
	candidates := []string{
		"/opt/homebrew/bin/ob",
		"/usr/local/bin/ob",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "share", "pnpm", "bin", "ob"),
			filepath.Join(home, ".local", "bin", "ob"),
		)
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// HasLegacyFleetPersonalSync detects Fleet's deprecated personal Obsidian Sync LaunchAgent plist.
func HasLegacyFleetPersonalSync() bool {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return false
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", legacyLaunchAgentLabel)
	_, statErr := os.Stat(plist)
	return statErr == nil
}

// SyncSupervisor supervises `<ob> sync --continuous` for the configured personal vault.
type SyncSupervisor struct {
	mu           sync.Mutex
	enabled      bool
	vaultDir     string
	obBinInput   string
	resolvedBin  string
	running      bool
	lastErr      string
	restartCount int
	lastStarted  string
	logs         []string
	onChange     func()

	loopCancel context.CancelFunc
	loopDone   chan struct{}
	childCmd   *exec.Cmd
}

// NewSyncSupervisor constructs a SyncSupervisor.
func NewSyncSupervisor(onChange func()) *SyncSupervisor {
	return &SyncSupervisor{onChange: onChange}
}

// Configure updates desired supervisor settings and starts/restarts/stops the child loop as needed.
func (s *SyncSupervisor) Configure(enabled bool, vaultDir, obBin string) {
	s.mu.Lock()
	changed := s.enabled != enabled || s.vaultDir != vaultDir || s.obBinInput != obBin
	s.enabled = enabled
	s.vaultDir = vaultDir
	s.obBinInput = obBin
	s.resolvedBin = FindOBBinary(obBin)
	hasRunningLoop := s.loopCancel != nil
	s.mu.Unlock()

	if !enabled || strings.TrimSpace(vaultDir) == "" {
		s.Stop()
		s.notifyChange()
		return
	}
	if changed || !hasRunningLoop {
		s.Restart()
		return
	}
	s.notifyChange()
}

// Restart stops any running `ob sync` child process and starts a fresh supervisor loop if enabled.
func (s *SyncSupervisor) Restart() {
	s.Stop()

	s.mu.Lock()
	enabled := s.enabled
	vaultDir := s.vaultDir
	obBinInput := s.obBinInput
	resolved := FindOBBinary(obBinInput)
	s.resolvedBin = resolved
	hasDotObsidian := hasDir(filepath.Join(vaultDir, ".obsidian"))

	if !enabled || strings.TrimSpace(vaultDir) == "" {
		s.lastErr = ""
		s.mu.Unlock()
		s.notifyChange()
		return
	}
	if !hasDotObsidian {
		s.lastErr = "vault directory does not contain .obsidian"
		s.mu.Unlock()
		s.notifyChange()
		return
	}
	if resolved == "" {
		s.lastErr = "ob binary not found"
		s.mu.Unlock()
		s.notifyChange()
		return
	}
	if HasLegacyFleetPersonalSync() {
		s.appendLogLocked("warning: legacy Fleet LaunchAgent " + legacyLaunchAgentLabel + " is present; avoid duplicate sync")
	}
	s.lastErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.loopCancel = cancel
	s.loopDone = done
	s.mu.Unlock()

	go s.runLoop(ctx, done, resolved, vaultDir)
	s.notifyChange()
}

// Stop terminates the supervised `ob sync` loop and waits for process exit.
func (s *SyncSupervisor) Stop() {
	s.mu.Lock()
	cancel := s.loopCancel
	done := s.loopDone
	cmd := s.childCmd
	s.loopCancel = nil
	s.loopDone = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
	if done != nil {
		<-done
	}
}

// Status returns a snapshot of the supervisor state.
func (s *SyncSupervisor) Status() SyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	logs := make([]string, len(s.logs))
	copy(logs, s.logs)
	resolved := FindOBBinary(s.obBinInput)
	s.resolvedBin = resolved
	return SyncStatus{
		Enabled:                   s.enabled,
		Running:                   s.running,
		OBBin:                     resolved,
		OBFound:                   resolved != "",
		HasDotObsidian:            s.vaultDir != "" && hasDir(filepath.Join(s.vaultDir, ".obsidian")),
		LegacyLaunchAgentDetected: HasLegacyFleetPersonalSync(),
		LastError:                 s.lastErr,
		RestartCount:              s.restartCount,
		LastStartedAt:             s.lastStarted,
		RecentLogs:                logs,
	}
}

func (s *SyncSupervisor) runLoop(ctx context.Context, done chan struct{}, obBin, vaultDir string) {
	defer close(done)
	backoff := syncMinBackoff
	firstAttempt := true

	for {
		if ctx.Err() != nil {
			return
		}
		if !hasDir(filepath.Join(vaultDir, ".obsidian")) {
			s.setError("vault directory does not contain .obsidian")
			return
		}

		if !firstAttempt {
			s.mu.Lock()
			s.restartCount++
			s.mu.Unlock()
			s.notifyChange()
		}
		firstAttempt = false

		startedAt := time.Now()
		exitErr := s.runOnce(ctx, obBin, vaultDir)
		if ctx.Err() != nil {
			return
		}
		if time.Since(startedAt) > 30*time.Second {
			backoff = syncMinBackoff
		}
		errText := "ob sync exited unexpectedly"
		if exitErr != nil {
			errText = fmt.Sprintf("ob sync exited: %v", exitErr)
		}
		s.appendLog(errText)
		s.setError(errText)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > syncMaxBackoff {
			backoff = syncMaxBackoff
		}
	}
}

func (s *SyncSupervisor) runOnce(ctx context.Context, obBin, vaultDir string) error {
	cmd := exec.Command(obBin, "sync", "--continuous")
	cmd.Dir = vaultDir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	s.mu.Lock()
	s.childCmd = cmd
	s.running = true
	s.lastErr = ""
	s.lastStarted = time.Now().UTC().Format(time.RFC3339)
	s.appendLogLocked(fmt.Sprintf("started %s sync --continuous in %s", obBin, vaultDir))
	s.mu.Unlock()
	s.notifyChange()

	var wg sync.WaitGroup
	wg.Add(2)
	go s.streamOutput(&wg, stdout)
	go s.streamOutput(&wg, stderr)

	waitCh := make(chan error, 1)
	go func() {
		wg.Wait()
		waitCh <- cmd.Wait()
	}()

	var exitErr error
	select {
	case exitErr = <-waitCh:
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case exitErr = <-waitCh:
		case <-time.After(syncStopGrace):
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			exitErr = <-waitCh
		}
	}

	s.mu.Lock()
	if s.childCmd == cmd {
		s.childCmd = nil
	}
	s.running = false
	s.mu.Unlock()
	s.notifyChange()
	return exitErr
}

func (s *SyncSupervisor) streamOutput(wg *sync.WaitGroup, r io.Reader) {
	defer wg.Done()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			s.appendLog(line)
		}
	}
}

func (s *SyncSupervisor) appendLog(line string) {
	s.mu.Lock()
	s.appendLogLocked(line)
	s.mu.Unlock()
}

func (s *SyncSupervisor) appendLogLocked(line string) {
	entry := time.Now().UTC().Format("15:04:05") + " " + line
	s.logs = append(s.logs, entry)
	if len(s.logs) > syncLogRingCapacity {
		s.logs = s.logs[len(s.logs)-syncLogRingCapacity:]
	}
}

func (s *SyncSupervisor) setError(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
	s.notifyChange()
}

func (s *SyncSupervisor) notifyChange() {
	if s.onChange != nil {
		s.onChange()
	}
}

func hasDir(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
