package model

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var (
	ghPRTitleRe         = regexp.MustCompile(`(?i)^PR #(\d+)\s+(closed|merged|opened|reopened|updated)\s+\(([^)]+)\)$`)
	ghReleaseTitleRe    = regexp.MustCompile(`(?i)^Release\s+(.+?)(?:\s+(?:published|released|created))?\s+\(([^)]+)\)$`)
	conventionalPfxRe   = regexp.MustCompile(`(?i)^(?:feat|fix|chore|perf|refactor|docs|test|build|ci|style|revert)(?:\([^)]*\))?!?:\s+`)
	mdLinkRe            = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdHeadingOrBulletRe = regexp.MustCompile(`(?m)^(?:#{1,6}\s+|[-*•]\s+)`)
	multiSpaceRe        = regexp.MustCompile(`\s+`)
)

// EffectiveDisplayLabel returns the human-friendly badge label for a PublicEvent.
func (p PublicEvent) EffectiveDisplayLabel() string {
	if s := strings.TrimSpace(p.DisplayLabel); s != "" {
		return s
	}
	return EventTypeDisplayLabel(p.Type)
}

// EffectiveDisplaySource returns the short readable source or repository name for a PublicEvent.
func (p PublicEvent) EffectiveDisplaySource() string {
	if s := strings.TrimSpace(p.DisplaySource); s != "" {
		return s
	}
	return FormatEventSource(p.Source, "")
}

// normalizeGitHubEventKind maps bigboi.github.* kinds/types onto github.* for uniform formatting.
func normalizeGitHubEventKind(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(lower, "bigboi.github.") {
		return strings.TrimPrefix(lower, "bigboi.")
	}
	return lower
}

// EventTypeDisplayLabel maps internal event kinds into readable badges for public feeds.
func EventTypeDisplayLabel(kind string) string {
	raw := strings.TrimSpace(kind)
	lower := normalizeGitHubEventKind(raw)
	switch lower {
	case "github.pr.merged":
		return "Shipped"
	case "github.release", "github.release.published":
		return "Release"
	case "github.push":
		return "Code Update"
	case "thought.posted", "bluesky.post", "x.post", "bigboi.thought.posted", "bigboi.bluesky.posted", "bigboi.x.posted":
		return "Note"
	case "blog.published", "bigboi.post.published":
		return "Blog Post"
	case "doc.updated", "bigboi.doc.published":
		return "Docs"
	case "portfolio.updated", "bigboi.portfolio.updated":
		return "Portfolio"
	case "reference.published", "bigboi.reference.published":
		return "Bookmark"
	}
	switch {
	case strings.HasPrefix(lower, "github.pr."):
		return "Pull Request"
	case strings.HasPrefix(lower, "github.release."):
		return "Release"
	case strings.HasPrefix(lower, "github.issue."):
		return "Issue"
	case strings.HasPrefix(lower, "rss."):
		return "Reading"
	case raw == "":
		return "Update"
	case !strings.Contains(raw, "."):
		return capitalizeWord(raw)
	default:
		parts := strings.FieldsFunc(raw, func(r rune) bool {
			return r == '.' || r == '_' || r == '-'
		})
		for i, part := range parts {
			parts[i] = capitalizeWord(part)
		}
		return strings.Join(parts, " ")
	}
}

// FormatEventSource produces a concise public source label (short repo name or provider name).
func FormatEventSource(rawSource, rawRepo string) string {
	candidate := cmp.Or(strings.TrimSpace(rawRepo), strings.TrimSpace(rawSource))
	if candidate == "" {
		return "Fleet"
	}
	if idx := strings.LastIndex(candidate, "/"); idx >= 0 && idx+1 < len(candidate) {
		return strings.TrimSpace(candidate[idx+1:])
	}
	switch strings.ToLower(candidate) {
	case "bluesky", "pull:bluesky":
		return "Bluesky"
	case "x", "pull:x", "twitter":
		return "X"
	case "github", "github:webhook", "github:notifications":
		return "GitHub"
	case "rss":
		return "RSS"
	case "fleet":
		return "Fleet"
	default:
		return candidate
	}
}

// FormatPublicEvent transforms raw internal Event metadata into visitor-friendly title, summary, label, and source.
func FormatPublicEvent(evt Event) (title, summary, displayLabel, displaySource string) {
	effType := normalizeGitHubEventKind(cmp.Or(strings.TrimSpace(evt.RawType), strings.TrimSpace(evt.Kind)))
	effKind := normalizeGitHubEventKind(evt.Kind)
	displayLabel = EventTypeDisplayLabel(cmp.Or(strings.TrimSpace(evt.Kind), effType))
	displaySource = FormatEventSource(evt.Source, evt.Repo)
	rawTitle := collapseWhitespace(evt.Title)
	rawSummary := strings.TrimSpace(evt.Summary)

	switch {
	case strings.HasPrefix(effType, "github.pr.") || strings.HasPrefix(effKind, "github.pr."):
		if m := ghPRTitleRe.FindStringSubmatch(rawTitle); len(m) == 4 && rawSummary != "" {
			num := m[1]
			verb := strings.ToLower(m[2])
			if effType == "github.pr.merged" || verb == "merged" {
				verb = "Merged"
			} else {
				verb = capitalizeWord(verb)
			}
			headline := cleanPublicHeadline(stripConventionalPrefix(rawSummary))
			if headline != "" {
				title = headline
				summary = fmt.Sprintf("%s PR #%s in %s", verb, num, displaySource)
				return title, summary, displayLabel, displaySource
			}
		}
		title = cleanPublicHeadline(stripConventionalPrefix(rawTitle))
		summary = cleanPublicSummary(rawSummary, title)
		return title, summary, displayLabel, displaySource

	case strings.HasPrefix(effType, "github.release") || strings.HasPrefix(effKind, "github.release"):
		if m := ghReleaseTitleRe.FindStringSubmatch(rawTitle); len(m) == 3 {
			version := collapseWhitespace(m[1])
			if strings.HasPrefix(strings.ToLower(version), strings.ToLower(displaySource)) {
				title = "Released " + version
			} else {
				title = fmt.Sprintf("Released %s %s", displaySource, version)
			}
		} else {
			title = cleanPublicHeadline(rawTitle)
		}
		summary = cleanPublicSummary(rawSummary, title)
		return title, summary, displayLabel, displaySource

	case isThoughtLikeType(effType) || isThoughtLikeType(strings.ToLower(strings.TrimSpace(evt.Kind))):
		cleanTitle := collapseWhitespace(rawTitle)
		cleanSum := cleanPublicSummary(rawSummary, "")
		full := cleanTitle
		if len(cleanSum) > len(cleanTitle) {
			full = cleanSum
		}
		if len(full) <= 160 {
			return full, "", displayLabel, displaySource
		}
		title, rest := splitThoughtHeadline(full)
		return title, truncateAtWord(rest, 220), displayLabel, displaySource

	default:
		title = cleanPublicHeadline(rawTitle)
		if title == "" {
			title = displayLabel
		}
		summary = cleanPublicSummary(rawSummary, title)
		return title, summary, displayLabel, displaySource
	}
}

func isThoughtLikeType(evType string) bool {
	switch evType {
	case "thought.posted", "bluesky.post", "x.post", "bigboi.thought.posted", "bigboi.bluesky.posted", "bigboi.x.posted":
		return true
	default:
		return false
	}
}

func stripConventionalPrefix(s string) string {
	trimmed := strings.TrimSpace(s)
	stripped := conventionalPfxRe.ReplaceAllString(trimmed, "")
	if stripped == "" {
		return trimmed
	}
	runes := []rune(stripped)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func cleanPublicHeadline(raw string) string {
	s := mdLinkRe.ReplaceAllString(raw, "$1")
	s = strings.ReplaceAll(s, "`", "")
	return collapseWhitespace(s)
}

func cleanPublicSummary(raw, headline string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	s := mdLinkRe.ReplaceAllString(raw, "$1")
	s = mdHeadingOrBulletRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "`", "")
	s = collapseWhitespace(s)
	if s == "" || strings.EqualFold(s, strings.TrimSpace(headline)) {
		return ""
	}
	return truncateAtWord(s, 220)
}

func splitThoughtHeadline(full string) (string, string) {
	for i := 0; i < len(full) && i <= 120; i++ {
		if (full[i] == '.' || full[i] == '!' || full[i] == '?') && i >= 20 {
			if i+1 == len(full) || full[i+1] == ' ' {
				return strings.TrimSpace(full[:i+1]), strings.TrimSpace(full[i+1:])
			}
		}
	}
	head := truncateAtWord(full, 120)
	if strings.HasSuffix(head, "...") {
		prefix := strings.TrimSuffix(head, "...")
		if len(full) > len(prefix) {
			return head, "..." + strings.TrimSpace(full[len(prefix):])
		}
	}
	return head, ""
}

func truncateAtWord(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= maxLen {
		return trimmed
	}
	cut := trimmed[:maxLen]
	if idx := strings.LastIndexByte(cut, ' '); idx > maxLen/2 {
		cut = cut[:idx]
	}
	return strings.TrimRight(cut, ".,;:- ") + "..."
}

func collapseWhitespace(s string) string {
	return strings.TrimSpace(multiSpaceRe.ReplaceAllString(s, " "))
}

func capitalizeWord(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
