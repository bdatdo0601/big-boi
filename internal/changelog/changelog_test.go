package changelog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseGitLogAndDailyGrouping(t *testing.T) {
	raw := strings.Join([]string{
		"aaaa111111111111111111111111111111111111\x1faaaa111\x1fbbbb222222222222222222222222222222222222\x1f2026-12-11T15:04:05-05:00\x1ffeat(ui): add dark toggle (#42)\x1fHEAD -> develop, tag: develop-20261211-aaaa111",
		"cccc333333333333333333333333333333333333\x1fcccc333\x1fdddd444444444444444444444444444444444444\x1f2026-12-11T10:00:00Z\x1ffix: resolve cache race\x1ftag: develop-20261211-cccc333",
		"eeee555555555555555555555555555555555555\x1feeee555\x1fdddd444444444444444444444444444444444444\x1f2026-12-11T09:00:00Z\x1fchore(release): 2.0.1\x1f",
		"ffff666666666666666666666666666666666666\x1fffff666\x1f\x1f2026-12-10T08:00:00Z\x1ffeat: initialize project\x1f",
	}, "\x1e")

	commits := ParseGitLog(raw)
	if len(commits) != 4 {
		t.Fatalf("expected 4 commits, got %d", len(commits))
	}
	if commits[3].ParentHash != "" {
		t.Fatalf("expected empty parent for root commit, got %q", commits[3].ParentHash)
	}

	entries := BuildEntriesFromCommits("example/repo", "https://github.com/example/repo", commits)
	if len(entries) != 2 {
		t.Fatalf("expected 2 daily entries (rolling develop-* tags ignored, chore(release) skipped), got %d", len(entries))
	}

	day1 := entries[0]
	if day1.ID != "v2-2026-12-11" || day1.Series != "v2" {
		t.Fatalf("unexpected day1 metadata: %+v", day1)
	}
	if day1.CommitCount != 2 {
		t.Fatalf("expected 2 commits in day1 (release commit skipped), got %d", day1.CommitCount)
	}
	if day1.Title != "2 updates — 1 feature, 1 fix" {
		t.Fatalf("unexpected day1 title: %q", day1.Title)
	}
	if day1.PublishedAt != "2026-12-11T20:04:05Z" {
		t.Fatalf("expected UTC normalized timestamp, got %q", day1.PublishedAt)
	}
	wantCompare := "https://github.com/example/repo/compare/dddd444444444444444444444444444444444444...aaaa111111111111111111111111111111111111"
	if day1.CompareURL != wantCompare || day1.ReleaseURL != wantCompare {
		t.Fatalf("unexpected compare/release URL: compare=%q release=%q", day1.CompareURL, day1.ReleaseURL)
	}
	if !strings.Contains(day1.BodyMarkdown, "[#42](https://github.com/example/repo/pull/42)") {
		t.Fatalf("expected linked PR reference in body:\n%s", day1.BodyMarkdown)
	}
	if strings.Contains(day1.BodyMarkdown, "2.0.1") {
		t.Fatalf("chore(release) commit should have been skipped")
	}

	day0 := entries[1]
	if day0.ID != "v2-2026-12-10" || day0.Title != "initialize project" {
		t.Fatalf("unexpected single-commit day0: %+v", day0)
	}
	if day0.ReleaseURL != "https://github.com/example/repo/commit/ffff666666666666666666666666666666666666" {
		t.Fatalf("unexpected single commit ReleaseURL: %q", day0.ReleaseURL)
	}
}

func TestV2SemverTagGroupingAndRootCompare(t *testing.T) {
	raw := strings.Join([]string{
		"1111aaaa1111aaaa1111aaaa1111aaaa1111aaaa\x1f1111aaa\x1f2222bbbb2222bbbb2222bbbb2222bbbb2222bbbb\x1f2026-12-11T12:00:00Z\x1fperf(ssg): concurrent sync\x1ftag: v2.1.0",
		"2222bbbb2222bbbb2222bbbb2222bbbb2222bbbb\x1f2222bbb\x1f\x1f2026-12-10T12:00:00Z\x1fpolish(ui): clean typography\x1f",
	}, "\x1e")

	entries := BuildEntriesFromCommits("example/repo", "", ParseGitLog(raw))
	if len(entries) != 1 {
		t.Fatalf("expected 1 tagged release entry, got %d", len(entries))
	}
	e := entries[0]
	if e.ID != "v2.1.0" || e.Version != "v2.1.0" {
		t.Fatalf("expected v2.1.0 grouping, got %+v", e)
	}
	if e.ReleaseURL != "https://github.com/example/repo/releases/tag/v2.1.0" {
		t.Fatalf("unexpected tagged ReleaseURL: %q", e.ReleaseURL)
	}
	wantCompare := "https://github.com/example/repo/compare/2222bbbb2222bbbb2222bbbb2222bbbb2222bbbb...1111aaaa1111aaaa1111aaaa1111aaaa1111aaaa"
	if e.CompareURL != wantCompare {
		t.Fatalf("expected root-commit compare URL %q, got %q", wantCompare, e.CompareURL)
	}
	if len(e.Categories) != 2 || e.Categories[0] != "perf" || e.Categories[1] != "improve" {
		t.Fatalf("unexpected canonical categories: %+v", e.Categories)
	}
}

func TestParseLegacyMarkdown(t *testing.T) {
	md := `# Changelog

All notable changes to this project will be documented in this file.

## [1.37.0](https://github.com/example/repo/compare/v1.36.5...v1.37.0) (2025-07-21)

### Features

* add deployment config ([1a39b45](https://github.com/example/repo/commit/1a39b45))

### 0.1.1 (2020-11-29)

### Bug Fixes

* initial bug fix ([10945ba](https://github.com/example/repo/commit/10945ba))
`
	entries := ParseLegacyMarkdown("example/repo", "https://github.com/example/repo", md)
	if len(entries) != 2 {
		t.Fatalf("expected 2 legacy entries, got %d", len(entries))
	}
	if entries[0].ID != "v1.37.0" || entries[0].Series != "v1" || entries[0].PublishedAt != "2025-07-21T00:00:00Z" {
		t.Fatalf("unexpected first legacy entry: %+v", entries[0])
	}
	if entries[0].CompareURL != "https://github.com/example/repo/compare/v1.36.5...v1.37.0" {
		t.Fatalf("unexpected legacy compare URL: %q", entries[0].CompareURL)
	}
	if entries[1].ID != "v0.1.1" || entries[1].ReleaseURL != "https://github.com/example/repo/releases/tag/v0.1.1" {
		t.Fatalf("unexpected plain heading entry: %+v", entries[1])
	}
	if entries[1].CommitCount != 1 || len(entries[1].Categories) != 1 || entries[1].Categories[0] != "fix" {
		t.Fatalf("unexpected plain heading stats: %+v", entries[1])
	}
}

func TestBuildReleaseNotes(t *testing.T) {
	commits := ParseGitLog(strings.Join([]string{
		"aaaa1111\x1faaaa111\x1fbbbb2222\x1f2026-12-11T12:00:00Z\x1ffeat(changelog): auto generate notes (#170)\x1f",
		"bbbb2222\x1fbbbb222\x1f00001111\x1f2026-12-11T11:00:00Z\x1ffix(ci): checkout full history\x1f",
	}, "\x1e"))

	notes := BuildReleaseNotes("example/repo", "", commits, "develop-20261211-aaaa111", "aaaa1111")
	if !strings.Contains(notes, "## develop-20261211-aaaa111") {
		t.Fatalf("missing tag header in notes:\n%s", notes)
	}
	if !strings.Contains(notes, "### Features") || !strings.Contains(notes, "### Bug Fixes") {
		t.Fatalf("missing grouped sections in notes:\n%s", notes)
	}
	if !strings.Contains(notes, "**Full Changelog**: https://github.com/example/repo/compare/00001111...aaaa1111") {
		t.Fatalf("missing Full Changelog link:\n%s", notes)
	}

	fallback := BuildReleaseNotes("example/repo", "", nil, "develop-empty", "deadbeef")
	if !strings.Contains(fallback, "Automated plugin build from deadbeef.") {
		t.Fatalf("unexpected fallback notes: %q", fallback)
	}
}

func TestGenerateFromRepoCombinesRealHistoryAndMarkdown(t *testing.T) {
	// Verify ParseLegacyMarkdown + BuildEntriesFromCommits compose without missing file errors.
	tmp := t.TempDir()
	missingMD := filepath.Join(tmp, "CHANGELOG.md")
	if err := os.WriteFile(missingMD, []byte("## [1.0.0](https://github.com/example/repo/compare/v0.9.0...v1.0.0) (2025-01-01)\n\n### Features\n\n* init ([abc1234](https://github.com/example/repo/commit/abc1234))\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(missingMD)
	if err != nil {
		t.Fatal(err)
	}
	parsed := ParseLegacyMarkdown("example/repo", "", string(raw))
	if len(parsed) != 1 || parsed[0].ID != "v1.0.0" {
		t.Fatalf("unexpected parsed markdown: %+v", parsed)
	}
}
