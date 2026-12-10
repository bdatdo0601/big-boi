package resume

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func makePortfolioFixture(workCount, bulletsPerWork, projectCount int) model.MasterPortfolio {
	var work []model.WorkEntry
	for i := range workCount {
		var bullets []string
		for j := range bulletsPerWork {
			bullets = append(bullets, fmt.Sprintf("Engineered distributed service %d-%d reducing tail latency by %d%% across multi-region clusters with deterministic telemetry.", i, j, (j+1)*7))
		}
		work = append(work, model.WorkEntry{
			ID:         fmt.Sprintf("work-%d", i),
			Company:    fmt.Sprintf("Acme Cloud %d", i),
			Position:   "Senior Backend Engineer",
			StartDate:  "2022-01",
			EndDate:    "Present",
			Summary:    "New York, NY",
			Highlights: bullets,
			Visibility: "public",
		})
	}
	var projects []model.ProjectEntry
	for i := range projectCount {
		projects = append(projects, model.ProjectEntry{
			ID:          fmt.Sprintf("proj-%d", i),
			Name:        fmt.Sprintf("Open Tooling %d", i),
			Description: "Built deterministic Go + SQLite + Typst workflow tooling for local-first developer productivity.",
			Highlights:  []string{"Achieved sub-20ms incremental rebuild latency with SHA-256 route dependency graphs."},
			Keywords:    []string{"Go", "SQLite", "Typst"},
			StartDate:   "2025-01",
			EndDate:     "Present",
			Featured:    i == 0,
			Visibility:  "public",
		})
	}
	return model.MasterPortfolio{
		SchemaVersion: "2.0.0",
		UpdatedAt:     "2026-12-09T12:00:00Z",
		Basic: model.BasicInfo{
			Name:    "Sample User",
			Label:   "Software Engineer",
			Email:   "user@example.com",
			Phone:   "555-SECRET",
			Website: "https://example.com",
			Summary: "Systems engineer focused on distributed backends, cloud infrastructure, and local-first developer tooling.",
			Location: model.Location{
				Address:     "123 Private St",
				PostalCode:  "90210",
				City:        "Springfield",
				CountryCode: "US",
				Region:      "IL",
			},
			Profiles: []model.Profile{
				{Network: "GitHub", Username: "example-user", URL: "https://github.com/example-user"},
			},
		},
		Work: work,
		Education: []model.EducationEntry{
			{
				ID:          "edu-1",
				Institution: "Example University",
				Area:        "Computer Science",
				StudyType:   "B.S.",
				StartDate:   "2015-09",
				EndDate:     "2019-05",
				GPA:         "3.8",
				Courses:     []string{"Distributed Systems"},
				Visibility:  "public",
			},
		},
		Skills: []model.SkillGroup{
			{ID: "sk-1", Name: "Languages", Level: "Expert", Keywords: []string{"Go", "TypeScript", "SQL", "Rust"}, Visibility: "public"},
			{ID: "sk-2", Name: "Infrastructure", Level: "Expert", Keywords: []string{"AWS CDK", "S3", "CloudFront", "SQLite"}, Visibility: "public"},
		},
		Projects: projects,
		Custom: model.CustomPortfolio{
			Affiliations: []model.Affiliation{},
			Bio:          []string{},
			KeywordTags:  []string{},
			Contacts:     []model.ContactLink{},
		},
	}
}

func TestMergeVariantStripsHiddenAndAppliesOverrides(t *testing.T) {
	master := makePortfolioFixture(2, 2, 2)
	variant := model.ResumeVariant{
		ID:        "rv-1",
		Slug:      "systems",
		Name:      "Systems Focus",
		HiddenIDs: []string{"work-1", "proj-1"},
		Overrides: &model.ResumeOverrides{
			Label:          "Staff Systems Engineer",
			Summary:        "Tailored summary",
			WorkHighlights: map[string][]string{"work-0": {"Custom bullet 1"}},
		},
	}
	merged := MergeVariant(master, variant)
	if merged.Basic.Label != "Staff Systems Engineer" || merged.Basic.Summary != "Tailored summary" {
		t.Fatalf("overrides not applied: %+v", merged.Basic)
	}
	if len(merged.Work) != 1 || merged.Work[0].Highlights[0] != "Custom bullet 1" {
		t.Fatalf("unexpected work after merge: %+v", merged.Work)
	}
	if len(merged.Projects) != 1 || merged.Projects[0].ID != "proj-0" {
		t.Fatalf("unexpected projects after merge: %+v", merged.Projects)
	}
}

func TestPackSinglePageUSLetterRealTypstFixtures(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Fatalf("typst CLI must be installed for US Letter packing tests: %v", err)
	}

	ctx := context.Background()
	runner := NewCLITypstRunner("typst")

	cases := []struct {
		name     string
		work     int
		bullets  int
		projects int
	}{
		{name: "light", work: 1, bullets: 2, projects: 1},
		{name: "medium", work: 3, bullets: 3, projects: 3},
		{name: "dense", work: 5, bullets: 5, projects: 5},
		{name: "extreme", work: 7, bullets: 6, projects: 6},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			master := makePortfolioFixture(tc.work, tc.bullets, tc.projects)
			pub := model.ToPublicPortfolio(master)
			res, err := PackSinglePageUSLetter(ctx, pub, "auto", runner)
			if err != nil {
				t.Fatalf("PackSinglePageUSLetter(%s): %v", tc.name, err)
			}
			if res.PageCount != 1 {
				t.Fatalf("%s expected 1 page, got %d", tc.name, res.PageCount)
			}
			if !bytes.HasPrefix(res.PDFBytes, []byte("%PDF-")) {
				t.Fatalf("%s invalid PDF header", tc.name)
			}
			// US Letter dimensions in PDF points: 8.5in x 11in = 612 x 792 pt.
			rawPDF := string(res.PDFBytes)
			if !strings.Contains(rawPDF, "612") || !strings.Contains(rawPDF, "792") {
				t.Fatalf("%s expected US Letter MediaBox (612 x 792), not found in PDF", tc.name)
			}
		})
	}
}

func TestCountPDFPagesRealTypst(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Fatalf("typst CLI must be installed for page count tests: %v", err)
	}
	tmpDir := t.TempDir()
	for _, expected := range []int{1, 2, 3} {
		var body strings.Builder
		body.WriteString(`#set page(paper: "us-letter")` + "\n")
		for p := 1; p <= expected; p++ {
			if p > 1 {
				body.WriteString("#pagebreak()\n")
			}
			fmt.Fprintf(&body, "Page %d\n", p)
		}
		typPath := filepath.Join(tmpDir, fmt.Sprintf("p%d.typ", expected))
		pdfPath := filepath.Join(tmpDir, fmt.Sprintf("p%d.pdf", expected))
		if err := os.WriteFile(typPath, []byte(body.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("typst", "compile", typPath, pdfPath).CombinedOutput(); err != nil {
			t.Fatalf("typst compile (%d pages): %v (%s)", expected, err, string(out))
		}
		raw, err := os.ReadFile(pdfPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := CountPDFPages(raw); got != expected {
			t.Fatalf("CountPDFPages(%d pages) = %d, want %d", expected, got, expected)
		}
	}
}

func TestResolveTypstBin(t *testing.T) {
	const custom = "/custom/bin/typst"
	if got := ResolveTypstBin(custom); got != custom {
		t.Fatalf("ResolveTypstBin(%q) = %q, want %q", custom, got, custom)
	}
	resolved := ResolveTypstBin("")
	if resolved == "" {
		t.Fatal("expected non-empty resolved typst path")
	}
	if _, err := exec.LookPath(resolved); err != nil {
		t.Fatalf("expected resolved typst %q to be executable: %v", resolved, err)
	}
}
