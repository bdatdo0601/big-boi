package resume

import (
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func sampleMasterPortfolio() model.MasterPortfolio {
	return model.MasterPortfolio{
		SchemaVersion: "2.0.0",
		UpdatedAt:     "2026-12-10T00:00:00Z",
		Basic: model.BasicInfo{
			Name:    "Sample User",
			Label:   "Staff Software Engineer",
			Email:   "user@example.com",
			Phone:   "555-0199",
			Website: "https://example.com",
			Summary: "Systems builder.",
			Location: model.Location{
				Address:     "123 Private Way",
				PostalCode:  "90210",
				City:        "Springfield",
				CountryCode: "US",
				Region:      "IL",
			},
			Profiles: []model.Profile{
				{Network: "GitHub", Username: "sampleuser", URL: "https://github.com/sampleuser"},
			},
		},
		Skills: []model.SkillGroup{
			{ID: "sk-1", Name: "Languages", Level: "Expert", Keywords: []string{"Go", "TypeScript"}, Visibility: "public"},
			{ID: "sk-priv", Name: "Internal", Level: "Expert", Keywords: []string{"SecretTool"}, Visibility: "private"},
		},
		Languages: []model.LanguageEntry{
			{ID: "lang-1", Language: "English", Fluency: "Native", Visibility: "public"},
		},
		Work: []model.WorkEntry{
			{
				ID:         "work-1",
				Company:    "Acme Cloud",
				Position:   "Staff Engineer",
				StartDate:  "2023",
				EndDate:    "Present",
				Highlights: []string{"Built distributed router", "Cut tail latency 40%"},
				Visibility: "public",
			},
			{
				ID:         "work-priv",
				Company:    "Stealth Labs",
				Position:   "Founder",
				StartDate:  "2022",
				EndDate:    "2023",
				Highlights: []string{"Confidential work"},
				Visibility: "private",
			},
		},
		Projects: []model.ProjectEntry{
			{
				ID:          "proj-1",
				Name:        "TinyKV",
				Entity:      "OSS",
				Description: "Compact storage engine.",
				StartDate:   "2024",
				EndDate:     "Present",
				Visibility:  "public",
			},
		},
		Education: []model.EducationEntry{
			{
				ID:          "edu-1",
				Institution: "State University",
				Area:        "Computer Science",
				StudyType:   "B.S.",
				StartDate:   "2018",
				EndDate:     "2022",
				GPA:         "3.9",
				Minors:      []string{"Applied Mathematics"},
				Visibility:  "public",
			},
		},
		Awards: []model.AwardEntry{
			{ID: "aw-1", Title: "Dean's List", Entity: "State U", Year: "2022", Snippet: "Top 5%", Visibility: "public"},
		},
		Custom: model.CustomPortfolio{
			Affiliations: []model.Affiliation{
				{Title: "Member", Entity: "ACM", Year: "2024"},
			},
		},
	}
}

func TestPopulateFromPortfolioV1OrderAndPrivacy(t *testing.T) {
	master := sampleMasterPortfolio()

	pubDoc := PopulateFromPortfolio(master, PopulateOptions{
		IncludePhone:   false,
		IncludePrivate: false,
		IncludeSummary: false,
	})
	if pubDoc.Header.Phone != "" {
		t.Fatalf("expected phone omitted when IncludePhone=false, got %q", pubDoc.Header.Phone)
	}
	if pubDoc.Header.Label != "" {
		t.Fatalf("expected label omitted by default for compact v1 header, got %q", pubDoc.Header.Label)
	}
	if len(pubDoc.Sections) != 5 {
		t.Fatalf("expected 5 sections in v1 order, got %d", len(pubDoc.Sections))
	}
	wantTitles := []string{"Competencies", "Experience", "Research & Side Projects", "Education", "Awards & Affiliations"}
	for i, w := range wantTitles {
		if pubDoc.Sections[i].Title != w {
			t.Fatalf("section %d title = %q, want %q", i, pubDoc.Sections[i].Title, w)
		}
	}
	if len(pubDoc.Sections[0].KeyValues) != 2 || pubDoc.Sections[0].KeyValues[1].Label != "Language" {
		t.Fatalf("expected Language folded into Competencies, got %+v", pubDoc.Sections[0].KeyValues)
	}
	if len(pubDoc.Sections[1].Entries) != 1 || pubDoc.Sections[1].Entries[0].SourceRef != "portfolio:work:work-1" {
		t.Fatalf("expected only public work entry with sourceRef, got %+v", pubDoc.Sections[1].Entries)
	}

	privDoc := PopulateFromPortfolio(master, PopulateOptions{
		IncludePhone:   true,
		IncludePrivate: true,
		IncludeSummary: true,
		SectionOrder:   []string{"summary", "education", "work"},
	})
	if privDoc.Header.Phone != "555-0199" {
		t.Fatalf("expected phone included for private doc, got %q", privDoc.Header.Phone)
	}
	if len(privDoc.Sections) != 3 || privDoc.Sections[0].Kind != "text" || privDoc.Sections[1].ID != "sec-education" {
		t.Fatalf("unexpected custom SectionOrder result: %+v", privDoc.Sections)
	}
	if len(privDoc.Sections[2].Entries) != 2 {
		t.Fatalf("expected private work included when IncludePrivate=true, got %d", len(privDoc.Sections[2].Entries))
	}
}

func TestDocumentFromVariantMigratesLegacyAndSyncs(t *testing.T) {
	master := sampleMasterPortfolio()
	legacy := model.ResumeVariant{
		ID:        "rv-legacy",
		Slug:      "legacy",
		Name:      "Legacy Variant",
		HiddenIDs: []string{"proj-1"},
		Overrides: &model.ResumeOverrides{
			WorkHighlights: map[string][]string{
				"work-1": {"Legacy custom bullet"},
			},
		},
	}

	doc := DocumentFromVariant(&master, legacy)
	for _, s := range doc.Sections {
		if s.ID == "sec-projects" && len(s.Entries) > 0 {
			t.Fatalf("expected hidden proj-1 omitted during legacy migration")
		}
		if s.ID == "sec-work" {
			if len(s.Entries) != 1 || len(s.Entries[0].Bullets) != 1 || s.Entries[0].Bullets[0] != "Legacy custom bullet" {
				t.Fatalf("expected legacy workHighlights preserved, got %+v", s.Entries)
			}
			// Append custom assistant entry (no SourceRef) and test SyncDocumentFromPortfolio preserves it.
			s.Entries = append(s.Entries, model.ResumeEntryItem{
				ID:      "custom-1",
				Title:   "Custom Assistant Role",
				Bullets: []string{"Keep me on sync"},
			})
			doc.Sections[1] = s
		}
	}

	synced := SyncDocumentFromPortfolio(doc, master, false, false)
	if len(synced.Sections[1].Entries) != 2 {
		t.Fatalf("expected synced work to retain 2 entries (1 synced + 1 custom), got %d", len(synced.Sections[1].Entries))
	}
	if synced.Sections[1].Entries[0].Bullets[0] != "Built distributed router" {
		t.Fatalf("expected portfolio-linked entry refreshed, got %+v", synced.Sections[1].Entries[0])
	}
	if synced.Sections[1].Entries[1].Title != "Custom Assistant Role" {
		t.Fatalf("expected custom entry untouched, got %+v", synced.Sections[1].Entries[1])
	}
}
