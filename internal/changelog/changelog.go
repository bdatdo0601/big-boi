// Package changelog generates structured release changelog entries from git history and legacy CHANGELOG.md.
package changelog

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

const (
	defaultRepo    = "bdatdo0601/big-boi"
	defaultBaseURL = "https://github.com/bdatdo0601/big-boi"
)

// CommitRecord represents one parsed git commit from git log output.
type CommitRecord struct {
	Hash       string
	ShortHash  string
	ParentHash string
	Timestamp  string
	Subject    string
	Refs       string
}

// Options configures changelog generation from a repository checkout.
type Options struct {
	Repo            string
	BaseURL         string
	ChangelogMDPath string
	GitDir          string
}

type parsedCommit struct {
	record      CommitRecord
	category    string
	scope       string
	description string
	skip        bool
	v2Tag       string
	utcDate     string
	utcRFC3339  string
}

type commitGroup struct {
	id         string
	version    string
	releaseURL string
	commits    []parsedCommit
}

var (
	conventionalRe   = regexp.MustCompile(`^(feat|fix|perf|refactor|docs|style|test|chore|build|ci|revert|polish)(?:\(([^)]+)\))?(!)?:\s*(.+)$`)
	prRefRe          = regexp.MustCompile(`\(#(\d+)\)`)
	v2SemverTagRe    = regexp.MustCompile(`tag:\s*(v2\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`)
	legacyLinkedRe   = regexp.MustCompile(`^#{2,3}\s+\[([^\]]+)\]\(([^)]+)\)\s+\((\d{4}-\d{2}-\d{2})\)\s*$`)
	legacyPlainRe    = regexp.MustCompile(`^#{2,3}\s+(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)\s+\((\d{4}-\d{2}-\d{2})\)\s*$`)
	legacySectionRe  = regexp.MustCompile(`^###\s+(.+?)\s*$`)
	canonicalOrder   = []string{"feat", "fix", "perf", "improve", "chore"}
	categoryHeadings = map[string]string{
		"feat":    "Features",
		"fix":     "Bug Fixes",
		"perf":    "Performance",
		"improve": "Improvements",
		"chore":   "Maintenance",
	}
	categorySingular = map[string]string{
		"feat":    "feature",
		"fix":     "fix",
		"perf":    "perf",
		"improve": "improvement",
		"chore":   "maintenance",
	}
	categoryPlural = map[string]string{
		"feat":    "features",
		"fix":     "fixes",
		"perf":    "perf updates",
		"improve": "improvements",
		"chore":   "maintenance updates",
	}
)

// GitLogFormat is the git --format argument expected by ParseGitLog.
const GitLogFormat = "%H%x1f%h%x1f%P%x1f%cI%x1f%s%x1f%D%x1e"

// ParseGitLog parses NUL/ASCII-delimited git log records produced with GitLogFormat.
func ParseGitLog(raw string) []CommitRecord {
	var out []CommitRecord
	for _, rec := range strings.Split(raw, "\x1e") {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		fields := strings.Split(rec, "\x1f")
		if len(fields) < 5 {
			continue
		}
		parent := ""
		if pFields := strings.Fields(strings.TrimSpace(fields[2])); len(pFields) > 0 {
			parent = pFields[0]
		}
		refs := ""
		if len(fields) >= 6 {
			refs = strings.TrimSpace(fields[5])
		}
		out = append(out, CommitRecord{
			Hash:       strings.TrimSpace(fields[0]),
			ShortHash:  strings.TrimSpace(fields[1]),
			ParentHash: parent,
			Timestamp:  strings.TrimSpace(fields[3]),
			Subject:    strings.TrimSpace(fields[4]),
			Refs:       refs,
		})
	}
	return out
}

// RunGitLog executes git log in gitDir (for example "HEAD" or "v1..HEAD" or "-n 1 <rev>").
func RunGitLog(gitDir string, args ...string) ([]CommitRecord, error) {
	cmdArgs := []string{"-C", gitDir, "log", "--no-merges", "--format=" + GitLogFormat}
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git log %v: %w", args, err)
	}
	return ParseGitLog(string(out)), nil
}

// GenerateFromRepo builds merged v2 git history and legacy v1 CHANGELOG.md entries.
func GenerateFromRepo(opts Options) ([]model.ChangelogEntry, error) {
	repo, baseURL := normalizeRepoAndBaseURL(opts.Repo, opts.BaseURL)
	gitDir := strings.TrimSpace(opts.GitDir)
	if gitDir == "" {
		gitDir = "."
	}

	commits, err := RunGitLog(gitDir, "HEAD")
	if err != nil {
		return nil, err
	}
	v2Entries := BuildEntriesFromCommits(repo, baseURL, commits)

	var v1Entries []model.ChangelogEntry
	mdPath := strings.TrimSpace(opts.ChangelogMDPath)
	if mdPath == "" {
		mdPath = filepath.Join(gitDir, "CHANGELOG.md")
	}
	if rawMD, readErr := os.ReadFile(mdPath); readErr == nil {
		v1Entries = ParseLegacyMarkdown(repo, baseURL, string(rawMD))
	} else if !os.IsNotExist(readErr) {
		return nil, fmt.Errorf("read %s: %w", mdPath, readErr)
	}

	out := make([]model.ChangelogEntry, 0, len(v2Entries)+len(v1Entries))
	seen := make(map[string]bool, len(v2Entries)+len(v1Entries))
	for _, entry := range v2Entries {
		if seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		out = append(out, entry)
	}
	for _, entry := range v1Entries {
		if seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		out = append(out, entry)
	}
	return out, nil
}

// BuildEntriesFromCommits groups v2 git commits by semver tag or UTC date into ChangelogEntry items.
func BuildEntriesFromCommits(repo, baseURL string, commits []CommitRecord) []model.ChangelogEntry {
	repo, baseURL = normalizeRepoAndBaseURL(repo, baseURL)
	if len(commits) == 0 {
		return nil
	}

	var groups []*commitGroup
	groupByKey := make(map[string]*commitGroup)
	activeTag := ""

	for _, rec := range commits {
		parsed := parseCommit(rec)
		if parsed.v2Tag != "" {
			activeTag = parsed.v2Tag
		}
		if parsed.skip {
			continue
		}

		groupKey := "date:" + parsed.utcDate
		if activeTag != "" {
			groupKey = "tag:" + activeTag
		}
		grp, ok := groupByKey[groupKey]
		if !ok {
			grp = &commitGroup{}
			if activeTag != "" {
				grp.id = activeTag
				grp.version = activeTag
				grp.releaseURL = baseURL + "/releases/tag/" + activeTag
			} else {
				grp.id = "v2-" + parsed.utcDate
				grp.version = "v2 · " + parsed.utcDate
			}
			groupByKey[groupKey] = grp
			groups = append(groups, grp)
		}
		grp.commits = append(grp.commits, parsed)
	}

	out := make([]model.ChangelogEntry, 0, len(groups))
	for _, grp := range groups {
		if len(grp.commits) == 0 {
			continue
		}
		newest := grp.commits[0]
		oldest := grp.commits[len(grp.commits)-1]

		compareURL := ""
		releaseURL := grp.releaseURL
		if len(grp.commits) == 1 {
			if releaseURL == "" {
				releaseURL = baseURL + "/commit/" + newest.record.Hash
			}
		} else {
			baseRef := oldest.record.ParentHash
			if baseRef == "" {
				baseRef = oldest.record.Hash
			}
			if baseRef != newest.record.Hash {
				compareURL = baseURL + "/compare/" + baseRef + "..." + newest.record.Hash
			}
			if releaseURL == "" {
				releaseURL = compareURL
				if releaseURL == "" {
					releaseURL = baseURL + "/commit/" + newest.record.Hash
				}
			}
		}

		body, cats := formatGroupedMarkdown(baseURL, grp.commits)
		title := summarizeGroupTitle(grp.commits, cats)

		out = append(out, model.ChangelogEntry{
			ID:           grp.id,
			Repo:         repo,
			Series:       "v2",
			Version:      grp.version,
			Title:        title,
			BodyMarkdown: body,
			ReleaseURL:   releaseURL,
			CompareURL:   compareURL,
			PublishedAt:  newest.utcRFC3339,
			Categories:   cats,
			CommitCount:  len(grp.commits),
		})
	}
	return out
}

// BuildReleaseNotes formats Markdown release notes for a GitHub Release from a commit range.
func BuildReleaseNotes(repo, baseURL string, commits []CommitRecord, versionTag, commitSHA string) string {
	_, baseURL = normalizeRepoAndBaseURL(repo, baseURL)
	var included []parsedCommit
	for _, rec := range commits {
		p := parseCommit(rec)
		if p.skip {
			continue
		}
		included = append(included, p)
	}
	if len(included) == 0 {
		sha := strings.TrimSpace(commitSHA)
		if sha == "" {
			sha = "HEAD"
		}
		return fmt.Sprintf("Automated plugin build from %s.\n", sha)
	}

	body, _ := formatGroupedMarkdown(baseURL, included)
	var b strings.Builder
	if tag := strings.TrimSpace(versionTag); tag != "" {
		b.WriteString("## ")
		b.WriteString(tag)
		b.WriteString("\n\n")
	}
	b.WriteString(body)

	newest := included[0]
	oldest := included[len(included)-1]
	baseRef := oldest.record.ParentHash
	if baseRef != "" && baseRef != newest.record.Hash {
		b.WriteString("\n\n**Full Changelog**: ")
		b.WriteString(baseURL)
		b.WriteString("/compare/")
		b.WriteString(baseRef)
		b.WriteString("...")
		b.WriteString(newest.record.Hash)
	}
	b.WriteByte('\n')
	return b.String()
}

// ParseLegacyMarkdown parses a standard-version CHANGELOG.md into v1 ChangelogEntry items.
func ParseLegacyMarkdown(repo, baseURL, content string) []model.ChangelogEntry {
	repo, baseURL = normalizeRepoAndBaseURL(repo, baseURL)
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	type rawSection struct {
		version    string
		date       string
		releaseURL string
		compareURL string
		bodyLines  []string
	}

	var sections []*rawSection
	var cur *rawSection

	for _, line := range lines {
		if m := legacyLinkedRe.FindStringSubmatch(line); m != nil {
			ver := strings.TrimPrefix(strings.TrimSpace(m[1]), "v")
			link := strings.TrimSpace(m[2])
			cur = &rawSection{
				version:    ver,
				date:       strings.TrimSpace(m[3]),
				releaseURL: link,
				compareURL: link,
			}
			sections = append(sections, cur)
			continue
		}
		if m := legacyPlainRe.FindStringSubmatch(line); m != nil {
			ver := strings.TrimPrefix(strings.TrimSpace(m[1]), "v")
			cur = &rawSection{
				version:    ver,
				date:       strings.TrimSpace(m[2]),
				releaseURL: baseURL + "/releases/tag/v" + ver,
			}
			sections = append(sections, cur)
			continue
		}
		if cur != nil {
			cur.bodyLines = append(cur.bodyLines, line)
		}
	}

	out := make([]model.ChangelogEntry, 0, len(sections))
	for _, sec := range sections {
		body := strings.TrimSpace(strings.Join(sec.bodyLines, "\n"))
		cats, count := analyzeLegacyBody(body)
		verLabel := "v" + sec.version
		out = append(out, model.ChangelogEntry{
			ID:           verLabel,
			Repo:         repo,
			Series:       "v1",
			Version:      verLabel,
			Title:        "Release " + verLabel,
			BodyMarkdown: body,
			ReleaseURL:   sec.releaseURL,
			CompareURL:   sec.compareURL,
			PublishedAt:  sec.date + "T00:00:00Z",
			Categories:   cats,
			CommitCount:  count,
		})
	}
	return out
}

func normalizeRepoAndBaseURL(repo, baseURL string) (string, string) {
	r := strings.TrimSpace(repo)
	if r == "" {
		r = defaultRepo
	}
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" {
		u = "https://github.com/" + r
	}
	return r, u
}

func parseCommit(rec CommitRecord) parsedCommit {
	utcTS, utcDate := parseUTCTimestamp(rec.Timestamp)
	v2Tag := ""
	if m := v2SemverTagRe.FindStringSubmatch(rec.Refs); m != nil {
		v2Tag = strings.TrimSpace(m[1])
	}

	subject := strings.TrimSpace(rec.Subject)
	category := "chore"
	scope := ""
	desc := subject
	skip := false

	if m := conventionalRe.FindStringSubmatch(subject); m != nil {
		ctype := strings.ToLower(m[1])
		scope = strings.TrimSpace(m[2])
		desc = strings.TrimSpace(m[4])
		if ctype == "chore" && strings.EqualFold(scope, "release") {
			skip = true
		}
		switch ctype {
		case "feat":
			category = "feat"
		case "fix", "revert":
			category = "fix"
		case "perf":
			category = "perf"
		case "refactor", "style", "polish":
			category = "improve"
		default:
			category = "chore"
		}
	}

	return parsedCommit{
		record:      rec,
		category:    category,
		scope:       scope,
		description: desc,
		skip:        skip,
		v2Tag:       v2Tag,
		utcDate:     utcDate,
		utcRFC3339:  utcTS,
	}
}

func parseUTCTimestamp(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		u := t.UTC()
		return u.Format(time.RFC3339), u.Format("2006-01-02")
	}
	if len(s) >= 10 {
		return s, s[:10]
	}
	return s, "1970-01-01"
}

func formatGroupedMarkdown(baseURL string, commits []parsedCommit) (string, []string) {
	byCat := make(map[string][]string)
	for _, c := range commits {
		desc := prRefRe.ReplaceAllString(c.description, "([#$1]("+baseURL+"/pull/$1))")
		short := c.record.ShortHash
		if short == "" && len(c.record.Hash) >= 7 {
			short = c.record.Hash[:7]
		}
		commitLink := fmt.Sprintf("([%s](%s/commit/%s))", short, baseURL, c.record.Hash)
		var bullet string
		if c.scope != "" {
			bullet = fmt.Sprintf("* **%s:** %s %s", c.scope, desc, commitLink)
		} else {
			bullet = fmt.Sprintf("* %s %s", desc, commitLink)
		}
		byCat[c.category] = append(byCat[c.category], bullet)
	}

	var sections []string
	var cats []string
	for _, cat := range canonicalOrder {
		bullets := byCat[cat]
		if len(bullets) == 0 {
			continue
		}
		cats = append(cats, cat)
		heading := categoryHeadings[cat]
		sections = append(sections, "### "+heading+"\n\n"+strings.Join(bullets, "\n"))
	}
	return strings.Join(sections, "\n\n"), cats
}

func summarizeGroupTitle(commits []parsedCommit, cats []string) string {
	if len(commits) == 1 {
		return commits[0].description
	}
	counts := make(map[string]int, len(cats))
	for _, c := range commits {
		counts[c.category]++
	}
	var parts []string
	for _, cat := range cats {
		n := counts[cat]
		if n == 0 {
			continue
		}
		label := categoryPlural[cat]
		if n == 1 {
			label = categorySingular[cat]
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, label))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d updates", len(commits))
	}
	return fmt.Sprintf("%d updates — %s", len(commits), strings.Join(parts, ", "))
}

func analyzeLegacyBody(body string) ([]string, int) {
	seenCat := make(map[string]bool)
	count := 0
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "- ") {
			count++
			continue
		}
		if m := legacySectionRe.FindStringSubmatch(trimmed); m != nil {
			cat := mapLegacySectionHeading(m[1])
			if cat != "" {
				seenCat[cat] = true
			}
		}
	}
	var cats []string
	for _, cat := range canonicalOrder {
		if seenCat[cat] {
			cats = append(cats, cat)
		}
	}
	if len(cats) == 0 && count > 0 {
		cats = append(cats, "chore")
	}
	return cats, count
}

func mapLegacySectionHeading(heading string) string {
	h := strings.ToLower(strings.TrimSpace(heading))
	switch {
	case strings.Contains(h, "feature"):
		return "feat"
	case strings.Contains(h, "fix") || strings.Contains(h, "revert"):
		return "fix"
	case strings.Contains(h, "performance"):
		return "perf"
	case strings.Contains(h, "refactor") || strings.Contains(h, "style"):
		return "improve"
	case h != "":
		return "chore"
	default:
		return ""
	}
}

// CanonicalCategories returns a copy of the ordered changelog category keys.
func CanonicalCategories() []string {
	return slices.Clone(canonicalOrder)
}
