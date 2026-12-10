package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToPublicPortfolioStripsPIIAndPrivateItems(t *testing.T) {
	master := MasterPortfolio{
		SchemaVersion: "2.0.0",
		UpdatedAt:     "2026-12-09T12:00:00Z",
		Basic: BasicInfo{
			Name:    "Sample User",
			Label:   "Engineer",
			Email:   "user@example.com",
			Phone:   "555-0199-SECRET",
			Website: "https://example.com",
			Summary: "Systems engineer",
			Location: Location{
				Address:     "123 Secret Lane",
				PostalCode:  "90210",
				City:        "Springfield",
				CountryCode: "US",
				Region:      "IL",
			},
			Profiles: []Profile{{Network: "GitHub", Username: "example-user", URL: "https://github.com/example-user"}},
		},
		Work: []WorkEntry{
			{
				ID:         "work-pub",
				Company:    "PublicCo",
				Position:   "Staff",
				StartDate:  "2024",
				EndDate:    "Present",
				Highlights: []string{"Built X"},
				Evidence:   []EvidenceItem{{ID: "ev-1", Summary: "INTERNAL SECRET METRIC"}},
				Artifacts: []Artifact{
					{ID: "a-pub", AssetKey: "asset://pub", Kind: "image", Title: "Pub", Visibility: "public", CreatedAt: "2026-12-09T00:00:00Z"},
					{ID: "a-priv", AssetKey: "asset://priv", Kind: "image", Title: "Priv", Visibility: "private", CreatedAt: "2026-12-09T00:00:00Z"},
				},
				Visibility: "public",
			},
			{
				ID:         "work-priv",
				Company:    "SecretCo",
				Position:   "Stealth",
				StartDate:  "2023",
				EndDate:    "2024",
				Visibility: "private",
			},
		},
		Projects: []ProjectEntry{
			{
				ID:          "proj-pub",
				Name:        "OpenProj",
				Description: "Public project",
				StartDate:   "2025",
				EndDate:     "Present",
				Evidence:    []EvidenceItem{{ID: "ev-2", Summary: "PRIVATE BRAG"}},
				Visibility:  "public",
			},
			{
				ID:          "proj-priv",
				Name:        "HiddenProj",
				Description: "Private",
				StartDate:   "2025",
				EndDate:     "2025",
				Visibility:  "private",
			},
		},
		FAQ: []FaqEntry{
			{ID: "f1", Category: "General", Question: "Q?", Answer: "A.", Visibility: "public"},
			{ID: "f2", Category: "General", Question: "Secret?", Answer: "SECRET_FAQ", Visibility: "private"},
		},
		Artifacts: []Artifact{
			{ID: "g-pub", AssetKey: "asset://g1", Kind: "image", Title: "Gallery Pub", FilePath: "/secret/disk/path.jpg", Visibility: "public", CreatedAt: "2026-12-09T00:00:00Z"},
			{ID: "g-priv", AssetKey: "asset://g2", Kind: "image", Title: "Gallery Priv", Visibility: "private", CreatedAt: "2026-12-09T00:00:00Z"},
		},
	}

	pub := ToPublicPortfolio(master)
	raw, err := json.Marshal(pub)
	if err != nil {
		t.Fatalf("marshal public portfolio: %v", err)
	}
	s := string(raw)
	for _, forbidden := range []string{
		"555-0199-SECRET",
		"123 Secret Lane",
		"90210",
		"INTERNAL SECRET METRIC",
		"SecretCo",
		"PRIVATE BRAG",
		"HiddenProj",
		"SECRET_FAQ",
		"asset://priv",
		"asset://g2",
		"/secret/disk/path.jpg",
	} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("public portfolio leaked %q: %s", forbidden, s)
		}
	}
	if len(pub.Work) != 1 || len(pub.Work[0].Artifacts) != 1 {
		t.Fatalf("unexpected work/artifacts counts: %+v", pub.Work)
	}
	if len(pub.Projects) != 1 || len(pub.FAQ) != 1 || len(pub.Artifacts) != 1 {
		t.Fatalf("unexpected filtered counts: projects=%d faq=%d artifacts=%d", len(pub.Projects), len(pub.FAQ), len(pub.Artifacts))
	}
}

func TestToPublicReferenceRedactsPrivate(t *testing.T) {
	priv := Reference{ID: "r1", Title: "Secret Note", Source: "studio", ReadState: "unread", Visibility: "private"}
	if got := ToPublicReference(priv); got != nil {
		t.Fatalf("expected nil for private reference, got %+v", got)
	}
	pub := Reference{ID: "r2", Title: "Public Link", Notes: "Nice", Source: "studio", ReadState: "reading", Visibility: "public"}
	got := ToPublicReference(pub)
	if got == nil || got.Title != "Public Link" || got.Note != "Nice" {
		t.Fatalf("unexpected public reference projection: %+v", got)
	}
}
