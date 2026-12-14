package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"
)

// StreamEventEnv mirrors Fleet's events.StreamEventEnv fields so rule and mute
// expressions can be compiled and type-checked identically on the Big Boi side.
type StreamEventEnv struct {
	ID          int64          `expr:"id"`
	Type        string         `expr:"type"`
	Source      string         `expr:"source"`
	Severity    string         `expr:"severity"`
	Actor       string         `expr:"actor"`
	Subject     string         `expr:"subject"`
	Channel     string         `expr:"channel"`
	Repo        string         `expr:"repo"`
	RepoShort   string         `expr:"repo_short"`
	RepoPrivate bool           `expr:"repo_private"`
	Branch      string         `expr:"branch"`
	Session     string         `expr:"session"`
	Device      string         `expr:"device"`
	Harness     string         `expr:"harness"`
	State       string         `expr:"state"`
	OldState    string         `expr:"old_state"`
	CloseReason string         `expr:"close_reason"`
	Title       string         `expr:"title"`
	Summary     string         `expr:"summary"`
	URL         string         `expr:"url"`
	Text        string         `expr:"text"`
	Visibility  string         `expr:"visibility"`
	Tags        []string       `expr:"tags"`
	Payload     map[string]any `expr:"payload"`
	PRNumber    string         `expr:"pr_number"`
	PRTitle     string         `expr:"pr_title"`
	CreatedAt   string         `expr:"created_at"`
}

// ValidateStreamExpr compiles and type-checks a boolean expr-lang filter or mute expression.
func ValidateStreamExpr(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("expression must not be empty")
	}
	_, err := expr.Compile(trimmed, expr.Env(StreamEventEnv{}), expr.AsBool())
	return err
}

func streamExprValidationHint(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "invalid char escape"):
		return "Use backticks (`...`) instead of single quotes for regexes containing backslashes (e.g. actor matches `(?i)\\[bot\\]`)."
	case strings.Contains(msg, "unknown name"):
		return "Available fields: type, source, repo, repo_short, repo_private, actor, title, summary, tags, payload."
	default:
		return ""
	}
}

type streamConfigSnapshot struct {
	ExcludePrivate *bool                `json:"exclude_private,omitempty"`
	Sources        []string             `json:"sources,omitempty"`
	Rules          []streamRuleSnapshot `json:"rules"`
	Mutes          []streamMuteSnapshot `json:"mutes,omitempty"`
}

type streamRuleSnapshot struct {
	ID           string `json:"id"`
	Enabled      *bool  `json:"enabled,omitempty"`
	Priority     int    `json:"priority,omitempty"`
	Action       string `json:"action"`
	Expr         string `json:"expr"`
	AllowPrivate bool   `json:"allow_private,omitempty"`
}

type streamMuteSnapshot struct {
	ID    string `json:"id"`
	Expr  string `json:"expr"`
	Until string `json:"until,omitempty"`
}

type compiledLocalRule struct {
	rule streamRuleSnapshot
	prog *vm.Program
}

type compiledLocalMute struct {
	prog     *vm.Program
	hasUntil bool
	until    time.Time
}

// CompiledLocalStream evaluates stored Big Boi events against a Fleet stream config snapshot.
type CompiledLocalStream struct {
	excludePrivate bool
	sources        []string
	rules          []compiledLocalRule
	mutes          []compiledLocalMute
}

// CompileLocalStreamConfig compiles a raw Fleet stream config map/struct for local reconciliation.
func CompileLocalStreamConfig(rawConfig any) (*CompiledLocalStream, error) {
	if rawConfig == nil {
		return nil, nil
	}
	rawBytes, err := json.Marshal(rawConfig)
	if err != nil {
		return nil, err
	}
	var snap streamConfigSnapshot
	if err := json.Unmarshal(rawBytes, &snap); err != nil {
		return nil, err
	}
	excludePrivate := true
	if snap.ExcludePrivate != nil {
		excludePrivate = *snap.ExcludePrivate
	}

	rules := make([]compiledLocalRule, 0, len(snap.Rules))
	for _, r := range snap.Rules {
		if r.Enabled != nil && !*r.Enabled {
			continue
		}
		prog, cErr := expr.Compile(strings.TrimSpace(r.Expr), expr.Env(StreamEventEnv{}), expr.AsBool())
		if cErr != nil {
			continue
		}
		r.Action = strings.ToLower(strings.TrimSpace(r.Action))
		rules = append(rules, compiledLocalRule{rule: r, prog: prog})
	}
	sort.SliceStable(rules, func(i, j int) bool {
		if rules[i].rule.Priority != rules[j].rule.Priority {
			return rules[i].rule.Priority > rules[j].rule.Priority
		}
		return rules[i].rule.ID < rules[j].rule.ID
	})

	mutes := make([]compiledLocalMute, 0, len(snap.Mutes))
	for _, m := range snap.Mutes {
		prog, cErr := expr.Compile(strings.TrimSpace(m.Expr), expr.Env(StreamEventEnv{}), expr.AsBool())
		if cErr != nil {
			continue
		}
		cm := compiledLocalMute{prog: prog}
		if cleanUntil := strings.TrimSpace(m.Until); cleanUntil != "" {
			if parsed, tErr := time.Parse(time.RFC3339, cleanUntil); tErr == nil {
				cm.hasUntil = true
				cm.until = parsed
			}
		}
		mutes = append(mutes, cm)
	}

	return &CompiledLocalStream{
		excludePrivate: excludePrivate,
		sources:        snap.Sources,
		rules:          rules,
		mutes:          mutes,
	}, nil
}

// MatchesEvent reports whether ev satisfies the stream config's sources, mutes, allow rules, and privacy filter.
func (c *CompiledLocalStream) MatchesEvent(ev model.Event, now time.Time) bool {
	if c == nil {
		return true
	}
	evType := cmp.Or(strings.TrimSpace(ev.RawType), strings.TrimSpace(ev.Kind))
	if len(c.sources) > 0 {
		if !matchesStreamWildcardPatterns(evType, c.sources) && !matchesStreamWildcardPatterns(ev.Source, c.sources) {
			return false
		}
	}
	repoShort := ev.Repo
	if idx := strings.LastIndex(ev.Repo, "/"); idx >= 0 && idx+1 < len(ev.Repo) {
		repoShort = ev.Repo[idx+1:]
	}
	text := strings.TrimSpace(ev.Title)
	if sum := strings.TrimSpace(ev.Summary); sum != "" {
		text += "\n" + sum
	}
	env := StreamEventEnv{
		ID:          ev.FleetEventID,
		Type:        evType,
		Source:      strings.TrimSpace(ev.Source),
		Severity:    "info",
		Actor:       strings.TrimSpace(ev.Actor),
		Subject:     strings.TrimSpace(ev.Subject),
		Repo:        strings.TrimSpace(ev.Repo),
		RepoShort:   strings.TrimSpace(repoShort),
		RepoPrivate: ev.RepoPrivate,
		Title:       strings.TrimSpace(ev.Title),
		Summary:     strings.TrimSpace(ev.Summary),
		URL:         strings.TrimSpace(ev.URL),
		Text:        text,
		Tags:        ev.Tags,
		Payload:     map[string]any{},
		CreatedAt:   strings.TrimSpace(ev.Timestamp),
	}
	for _, m := range c.mutes {
		if m.hasUntil && !now.Before(m.until) {
			continue
		}
		if out, err := expr.Run(m.prog, env); err == nil {
			if matched, ok := out.(bool); ok && matched {
				return false
			}
		}
	}
	for _, r := range c.rules {
		out, err := expr.Run(r.prog, env)
		if err != nil {
			continue
		}
		matched, ok := out.(bool)
		if !ok || !matched {
			continue
		}
		if r.rule.Action != "allow" {
			return false
		}
		if c.excludePrivate && env.RepoPrivate && !r.rule.AllowPrivate {
			return false
		}
		return true
	}
	return false
}

func matchesStreamWildcardPatterns(value string, patterns []string) bool {
	norm := strings.ToLower(strings.TrimSpace(value))
	if norm == "" {
		return false
	}
	for _, raw := range patterns {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		if pat == "*" {
			return true
		}
		if prefix, hasStar := strings.CutSuffix(pat, "*"); hasStar {
			if strings.HasPrefix(norm, prefix) {
				return true
			}
			continue
		}
		if norm == pat {
			return true
		}
	}
	return false
}
