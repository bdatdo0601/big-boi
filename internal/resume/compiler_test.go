package resume

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func sampleResumeDoc() model.ResumeDocument {
	showIcons := true
	return model.ResumeDocument{
		SchemaVersion: "1.0.0",
		Header: model.ResumeHeader{
			Name:     "Sample User",
			Email:    "user@example.com",
			Phone:    "555-0100",
			Location: "Springfield, IL",
			Links: []model.ResumeLink{
				{Kind: "github", Label: "sampleuser", URL: "https://github.com/sampleuser"},
				{Kind: "website", Label: "example.com", URL: "https://example.com"},
			},
		},
		Layout: model.ResumeLayout{
			Paper:           "us-letter",
			Density:         "auto",
			FitMode:         "auto_density",
			ShowHeaderIcons: &showIcons,
		},
		Sections: []model.ResumeSection{
			{
				ID:      "sec-skills",
				Kind:    "key_value",
				Title:   "Competencies",
				Visible: true,
				KeyValues: []model.ResumeKeyValueItem{
					{ID: "sk-1", SourceRef: "portfolio:skill:sk-1", Label: "Languages", Values: []string{"Go", "TypeScript", "SQL", "C++"}},
					{ID: "sk-2", Label: "Language", Values: []string{"English"}},
				},
			},
			{
				ID:      "sec-work",
				Kind:    "entries",
				Title:   "Experience",
				Visible: true,
				Entries: []model.ResumeEntryItem{
					{
						ID:        "w-1",
						SourceRef: "portfolio:work:w-1",
						Title:     "Staff Systems Engineer",
						Subtitle:  "Acme Corp",
						DateRange: "2023 - Present",
						Bullets: []string{
							"Cut p99 latency by 45% ($120k/yr savings) using Go & C++ workers.",
							"Built @event pipeline handling 10k req/s with 99.99% availability.",
						},
					},
					{
						ID:        "w-custom",
						Title:     "Independent Systems Advisor",
						Subtitle:  "Self-Employed",
						DateRange: "2022 - 2023",
						Bullets:   []string{"Designed deterministic PDF build pipeline."},
					},
				},
			},
			{
				ID:      "sec-projects",
				Kind:    "entries",
				Title:   "Research & Side Projects",
				Visible: true,
				Entries: []model.ResumeEntryItem{
					{
						ID:        "p-1",
						SourceRef: "portfolio:project:p-1",
						Title:     "TinyKV",
						Subtitle:  "Open Source",
						DateRange: "2024 - Present",
						Summary:   "Embedded Raft key-value engine in Go.",
					},
				},
			},
			{
				ID:      "sec-edu",
				Kind:    "education",
				Title:   "Education",
				Visible: true,
				Education: []model.ResumeEducationItem{
					{
						ID:          "e-1",
						SourceRef:   "portfolio:education:e-1",
						Institution: "State University",
						StudyType:   "B.S.",
						Area:        "Computer Science",
						DateRange:   "2018 - 2022",
						GPA:         "3.9",
						Minors:      []string{"Applied Math"},
					},
				},
			},
			{
				ID:      "sec-awards",
				Kind:    "compact_list",
				Title:   "Awards & Affiliations",
				Visible: true,
				CompactItems: []model.ResumeCompactItem{
					{ID: "a-1", Title: "Systems Hackathon", Entity: "State Tech", Detail: "1st Place", Date: "2022"},
				},
			},
			{
				ID:      "sec-notes",
				Kind:    "text",
				Title:   "Summary",
				Visible: false,
				Body:    "Hidden section should not render.",
			},
		},
	}
}

func TestCompileDocumentDeterministicAndTelemetry(t *testing.T) {
	ctx := context.Background()
	runner := NewCLITypstRunner("typst")
	doc := sampleResumeDoc()

	res1, err := CompileDocumentWithOptions(ctx, doc, CompileOptions{IncludeSVG: true}, runner)
	if err != nil {
		t.Fatalf("compile 1 failed: %v", err)
	}
	res2, err := CompileDocumentWithOptions(ctx, doc, CompileOptions{IncludeSVG: true}, runner)
	if err != nil {
		t.Fatalf("compile 2 failed: %v", err)
	}

	if !res1.FitsOnePage || res1.PageCount != 1 {
		t.Fatalf("expected 1 page fit, got fits=%v pages=%d overflow=%.1f", res1.FitsOnePage, res1.PageCount, res1.OverflowPt)
	}
	if !bytes.HasPrefix(res1.PDFBytes, []byte("%PDF-")) {
		t.Fatalf("expected valid PDF header")
	}
	if len(res1.SVGPages) != 1 || !strings.Contains(string(res1.SVGPages[0]), "<svg") {
		t.Fatalf("expected 1 SVG preview page, got %d", len(res1.SVGPages))
	}
	if res1.DocumentHash != res2.DocumentHash {
		t.Fatalf("expected deterministic DocumentHash: %s vs %s", res1.DocumentHash, res2.DocumentHash)
	}
	if res1.FillPercent <= 0 || res1.FillPercent >= 100 {
		t.Fatalf("expected realistic fillPercent in (0,100), got %.1f", res1.FillPercent)
	}
	if len(res1.SectionHeights) != 5 {
		t.Fatalf("expected 5 visible section metrics, got %d (%+v)", len(res1.SectionHeights), res1.SectionHeights)
	}
	if res1.SectionHeights[0].ID != "sec-skills" || res1.SectionHeights[4].ID != "sec-awards" {
		t.Fatalf("unexpected section metric order: %+v", res1.SectionHeights)
	}

	// Reorder Education to the front and ensure SectionHeights reflects the exact order.
	reordered := model.CloneResumeDocument(doc)
	reordered.Sections = []model.ResumeSection{
		reordered.Sections[3], // Education first
		reordered.Sections[1], // Experience
		reordered.Sections[0], // Competencies
	}
	resReordered, err := CompileDocument(ctx, reordered, runner)
	if err != nil {
		t.Fatalf("compile reordered failed: %v", err)
	}
	if len(resReordered.SectionHeights) != 3 || resReordered.SectionHeights[0].ID != "sec-edu" {
		t.Fatalf("expected Education first in SectionHeights, got %+v", resReordered.SectionHeights)
	}
}

func TestCompileDocumentHeaderIconsToggle(t *testing.T) {
	ctx := context.Background()
	runner := NewCLITypstRunner("typst")

	docNoIcons := sampleResumeDoc()
	f := false
	docNoIcons.Layout.ShowHeaderIcons = &f

	resNoIcons, err := CompileDocumentWithOptions(ctx, docNoIcons, CompileOptions{IncludeSVG: true}, runner)
	if err != nil {
		t.Fatalf("compile without icons failed: %v", err)
	}
	if !resNoIcons.FitsOnePage || len(resNoIcons.SVGPages) != 1 {
		t.Fatalf("expected 1-page SVG without icons")
	}
}

func TestCompileDocumentAutoDensityNeverDeletesContentAndReportsOverflow(t *testing.T) {
	ctx := context.Background()
	runner := NewCLITypstRunner("typst")

	// Build a heavy document that forces tightening and eventually overflows 1 page under any font.
	doc := sampleResumeDoc()
	var manyEntries []model.ResumeEntryItem
	for i := range 24 {
		manyEntries = append(manyEntries, model.ResumeEntryItem{
			ID:        string(rune('a' + i)),
			Title:     "Principal Distributed Systems Engineer",
			Subtitle:  "Enterprise Platform Systems Inc.",
			DateRange: "2020 - 2026",
			Bullets: []string{
				"Architected multi-region consensus replication clusters across 24 availability zones with sub-10ms failover SLA.",
				"Led migration of 180 stateful microservices from legacy monoliths into isolated Kubernetes control planes.",
				"Reduced cloud compute spend by 38% via custom Go autoscalers, flamegraph profiling, and zero-copy RPC framing.",
				"Established automated canary verification, chaos injection drills, and SLO burn-rate alerting across production clusters.",
			},
		})
	}
	doc.Sections[1].Entries = manyEntries

	res, err := CompileDocument(ctx, doc, runner)
	if err != nil {
		t.Fatalf("compile heavy doc failed: %v", err)
	}
	if res.FitsOnePage || res.PageCount < 2 {
		t.Fatalf("expected overflow multi-page result, got fits=%v pages=%d", res.FitsOnePage, res.PageCount)
	}
	if res.Density.Name != "tight" {
		t.Fatalf("expected auto_density to walk down to tight, got %q", res.Density.Name)
	}
	if res.OverflowPt <= 0 {
		t.Fatalf("expected positive OverflowPt, got %.1f", res.OverflowPt)
	}
	if len(doc.Sections[1].Entries) != 24 {
		t.Fatalf("expected input document entries untouched, got %d", len(doc.Sections[1].Entries))
	}
}

func TestCompileDocumentStrictModeRespectsRequestedDensity(t *testing.T) {
	ctx := context.Background()
	runner := NewCLITypstRunner("typst")

	doc := sampleResumeDoc()
	doc.Layout.FitMode = "strict"
	doc.Layout.Density = "comfortable"
	// Make it long enough to overflow comfortable density, and verify exact density stays comfortable.
	for i := range 18 {
		doc.Sections[1].Entries = append(doc.Sections[1].Entries, model.ResumeEntryItem{
			ID:        string(rune('k' + i)),
			Title:     "Senior Software Engineer",
			Subtitle:  "Platform Co",
			DateRange: "2021 - 2024",
			Bullets: []string{
				"Designed reliable distributed queues and monitoring pipelines across regional clusters.",
				"Implemented high-throughput storage indexing with deterministic compaction and zero downtime.",
			},
		})
	}

	res, err := CompileDocument(ctx, doc, runner)
	if err != nil {
		t.Fatalf("strict compile failed: %v", err)
	}
	if res.Density.Name != "comfortable" {
		t.Fatalf("expected strict mode to keep comfortable density, got %q", res.Density.Name)
	}
	if res.FitsOnePage {
		t.Fatalf("expected strict mode with 11 roles to report overflow")
	}
}

func TestRenderDocumentHTMLFollowsSectionOrder(t *testing.T) {
	doc := sampleResumeDoc()
	// Swap Education before Competencies
	doc.Sections = []model.ResumeSection{doc.Sections[3], doc.Sections[0]}
	out := RenderDocumentHTML(doc)
	eduIdx := strings.Index(out, "<h2>EDUCATION</h2>")
	compIdx := strings.Index(out, "<h2>COMPETENCIES</h2>")
	if eduIdx < 0 || compIdx < 0 || eduIdx > compIdx {
		t.Fatalf("expected EDUCATION before COMPETENCIES in HTML, eduIdx=%d compIdx=%d", eduIdx, compIdx)
	}
	if !strings.Contains(out, "SAMPLE USER") {
		t.Fatalf("expected uppercased candidate name in HTML")
	}
}

func TestRenderDocumentHTMLSanitizesLinkSchemes(t *testing.T) {
	doc := sampleResumeDoc()
	doc.Header.Email = "user@example.com"
	doc.Header.Links = []model.ResumeLink{
		{Kind: "github", Label: "GitHub", URL: "https://github.com/sampleuser"},
		{Kind: "website", Label: "EvilJS", URL: "javascript:alert(1)"},
		{Kind: "website", Label: "EvilData", URL: "data:text/html,<script>alert(1)</script>"},
	}
	out := RenderDocumentHTML(doc)
	if !strings.Contains(out, `href="https://github.com/sampleuser"`) {
		t.Fatalf("expected https link preserved, got %s", out)
	}
	if !strings.Contains(out, `href="mailto:user@example.com"`) {
		t.Fatalf("expected mailto link preserved, got %s", out)
	}
	if strings.Contains(out, "javascript:") || strings.Contains(out, "data:text/html") {
		t.Fatalf("expected unsafe URL schemes stripped from href, got %s", out)
	}
	if !strings.Contains(out, "EvilJS") {
		t.Fatalf("expected label text preserved without href")
	}
}
