// Command gen-changelog generates embedded changelog JSON and GitHub Release notes from git history.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/changelog"
)

func main() {
	var (
		repo         = flag.String("repo", "bdatdo0601/big-boi", "GitHub owner/repo slug")
		changelogMD  = flag.String("changelog-md", "CHANGELOG.md", "Path to legacy CHANGELOG.md")
		outPath      = flag.String("out", "internal/render/data/changelogs.json", "Output file path (or - for stdout in --release-notes mode)")
		releaseNotes = flag.Bool("release-notes", false, "Emit Markdown release notes instead of changelogs JSON")
		sinceRef     = flag.String("since", "", "Optional base git ref for --release-notes")
		untilRef     = flag.String("until", "HEAD", "Target git ref for --release-notes")
		versionTag   = flag.String("version", "", "Release tag heading for --release-notes")
	)
	flag.Parse()

	if *releaseNotes {
		if err := runReleaseNotes(*repo, *sinceRef, *untilRef, *versionTag, *outPath); err != nil {
			log.Fatalf("gen-changelog: %v", err)
		}
		return
	}

	entries, err := changelog.GenerateFromRepo(changelog.Options{
		Repo:            *repo,
		ChangelogMDPath: *changelogMD,
		GitDir:          ".",
	})
	if err != nil {
		log.Fatalf("gen-changelog: %v", err)
	}

	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		log.Fatalf("gen-changelog: marshal json: %v", err)
	}
	raw = append(raw, '\n')

	if err := writeOutput(*outPath, raw); err != nil {
		log.Fatalf("gen-changelog: %v", err)
	}
}

func runReleaseNotes(repo, sinceRef, untilRef, versionTag, outPath string) error {
	until := strings.TrimSpace(untilRef)
	if until == "" {
		until = "HEAD"
	}
	since := strings.TrimSpace(sinceRef)

	var commits []changelog.CommitRecord
	var err error
	if since != "" {
		commits, err = changelog.RunGitLog(".", since+".."+until)
	}
	if since == "" || err != nil {
		commits, err = changelog.RunGitLog(".", "-n", "1", until)
		if err != nil {
			commits = nil
		}
	}

	sha := resolveShortSHA(".", until)
	notes := changelog.BuildReleaseNotes(repo, "", commits, versionTag, sha)
	return writeOutput(outPath, []byte(notes))
}

func resolveShortSHA(gitDir, rev string) string {
	cmd := exec.Command("git", "-C", gitDir, "rev-parse", "--short", rev)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return rev
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return rev
	}
	return trimmed
}

func writeOutput(outPath string, data []byte) error {
	if outPath == "-" {
		_, err := os.Stdout.Write(data)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(outPath), err)
	}
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", outPath, err)
	}
	return nil
}
