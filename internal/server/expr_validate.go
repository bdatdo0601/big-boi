package server

import (
	"errors"
	"strings"

	"github.com/expr-lang/expr"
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
