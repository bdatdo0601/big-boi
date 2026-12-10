package model

import (
	"fmt"
	"strings"
)

// ResumeLink represents one contact link or handle in the resume header.
type ResumeLink struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
}

// ResumeHeader holds the compact top header block for a ResumeDocument.
type ResumeHeader struct {
	Name     string       `json:"name"`
	Label    string       `json:"label,omitempty"`
	Email    string       `json:"email,omitempty"`
	Phone    string       `json:"phone,omitempty"`
	Location string       `json:"location,omitempty"`
	Links    []ResumeLink `json:"links,omitempty"`
}

// ResumeLayout controls deterministic Layer 1 page geometry and density fitting.
type ResumeLayout struct {
	Paper           string `json:"paper,omitempty"`
	Density         string `json:"density,omitempty"`
	FitMode         string `json:"fitMode,omitempty"`
	ShowHeaderIcons *bool  `json:"showHeaderIcons,omitempty"`
}

// ResumeKeyValueItem represents one labeled row in a key_value section (e.g. Competencies).
type ResumeKeyValueItem struct {
	ID        string   `json:"id,omitempty"`
	SourceRef string   `json:"sourceRef,omitempty"`
	Label     string   `json:"label"`
	Values    []string `json:"values"`
}

// ResumeEntryItem represents one item in an entries section (e.g. Experience, Projects).
type ResumeEntryItem struct {
	ID        string   `json:"id,omitempty"`
	SourceRef string   `json:"sourceRef,omitempty"`
	Title     string   `json:"title"`
	Subtitle  string   `json:"subtitle,omitempty"`
	Location  string   `json:"location,omitempty"`
	DateRange string   `json:"dateRange,omitempty"`
	URL       string   `json:"url,omitempty"`
	Summary   string   `json:"summary,omitempty"`
	Bullets   []string `json:"bullets,omitempty"`
}

// ResumeEducationItem represents one academic entry in an education section.
type ResumeEducationItem struct {
	ID          string   `json:"id,omitempty"`
	SourceRef   string   `json:"sourceRef,omitempty"`
	Institution string   `json:"institution"`
	StudyType   string   `json:"studyType,omitempty"`
	Area        string   `json:"area,omitempty"`
	DateRange   string   `json:"dateRange,omitempty"`
	GPA         string   `json:"gpa,omitempty"`
	Minors      []string `json:"minors,omitempty"`
	Courses     []string `json:"courses,omitempty"`
}

// ResumeCompactItem represents one single-line entry in a compact_list section (e.g. Awards).
type ResumeCompactItem struct {
	ID        string `json:"id,omitempty"`
	SourceRef string `json:"sourceRef,omitempty"`
	Title     string `json:"title"`
	Entity    string `json:"entity,omitempty"`
	Date      string `json:"date,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// ResumeSection represents one ordered section in a ResumeDocument.
type ResumeSection struct {
	ID           string                `json:"id"`
	Kind         string                `json:"kind"`
	Title        string                `json:"title"`
	Visible      bool                  `json:"visible"`
	Body         string                `json:"body,omitempty"`
	KeyValues    []ResumeKeyValueItem  `json:"keyValues,omitempty"`
	Entries      []ResumeEntryItem     `json:"entries,omitempty"`
	Education    []ResumeEducationItem `json:"education,omitempty"`
	CompactItems []ResumeCompactItem   `json:"compactItems,omitempty"`
}

// ResumeDocument is the canonical Layer 1 <-> Layer 2 contract for resume compilation.
type ResumeDocument struct {
	SchemaVersion string          `json:"schemaVersion"`
	Header        ResumeHeader    `json:"header"`
	Layout        ResumeLayout    `json:"layout"`
	Sections      []ResumeSection `json:"sections"`
}

// ResumeSectionMetric captures measured height and page span for one compiled section.
type ResumeSectionMetric struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	HeightPt  float64 `json:"heightPt"`
	StartPage int     `json:"startPage"`
	EndPage   int     `json:"endPage"`
}

// ResumeRenderMeta holds Layer 1 compilation telemetry for a ResumeVariant.
type ResumeRenderMeta struct {
	PDFAssetKey     string                `json:"pdfAssetKey,omitempty"`
	PageCount       int                   `json:"pageCount,omitempty"`
	FitsOnePage     bool                  `json:"fitsOnePage"`
	FillPercent     float64               `json:"fillPercent,omitempty"`
	OverflowPt      float64               `json:"overflowPt,omitempty"`
	ResolvedDensity string                `json:"resolvedDensity,omitempty"`
	SectionHeights  []ResumeSectionMetric `json:"sectionHeights,omitempty"`
	DocumentHash    string                `json:"documentHash,omitempty"`
	RenderedAt      string                `json:"renderedAt,omitempty"`
}

// NormalizeDocument ensures defaults and non-nil slices on a ResumeDocument without mutating content semantics.
func NormalizeDocument(doc ResumeDocument) ResumeDocument {
	out := CloneResumeDocument(doc)
	if strings.TrimSpace(out.SchemaVersion) == "" {
		out.SchemaVersion = "1.0.0"
	}
	if strings.TrimSpace(out.Layout.Paper) == "" {
		out.Layout.Paper = "us-letter"
	}
	switch strings.ToLower(strings.TrimSpace(out.Layout.Density)) {
	case "auto", "comfortable", "balanced", "compact", "tight":
		out.Layout.Density = strings.ToLower(strings.TrimSpace(out.Layout.Density))
	default:
		out.Layout.Density = "auto"
	}
	switch strings.ToLower(strings.TrimSpace(out.Layout.FitMode)) {
	case "auto_density", "strict":
		out.Layout.FitMode = strings.ToLower(strings.TrimSpace(out.Layout.FitMode))
	default:
		out.Layout.FitMode = "auto_density"
	}
	if out.Layout.ShowHeaderIcons == nil {
		t := true
		out.Layout.ShowHeaderIcons = &t
	}
	if out.Header.Links == nil {
		out.Header.Links = []ResumeLink{}
	}
	for i := range out.Header.Links {
		k := strings.ToLower(strings.TrimSpace(out.Header.Links[i].Kind))
		switch k {
		case "email", "github", "linkedin", "website", "phone", "location", "link":
			out.Header.Links[i].Kind = k
		default:
			out.Header.Links[i].Kind = "link"
		}
	}
	if out.Sections == nil {
		out.Sections = []ResumeSection{}
	}
	for i := range out.Sections {
		if strings.TrimSpace(out.Sections[i].ID) == "" {
			out.Sections[i].ID = fmt.Sprintf("sec-%d", i+1)
		}
		if out.Sections[i].KeyValues != nil {
			for j := range out.Sections[i].KeyValues {
				if out.Sections[i].KeyValues[j].Values == nil {
					out.Sections[i].KeyValues[j].Values = []string{}
				}
			}
		}
		if out.Sections[i].Entries != nil {
			for j := range out.Sections[i].Entries {
				if out.Sections[i].Entries[j].Bullets == nil {
					out.Sections[i].Entries[j].Bullets = []string{}
				}
			}
		}
		if out.Sections[i].Education != nil {
			for j := range out.Sections[i].Education {
				if out.Sections[i].Education[j].Minors == nil {
					out.Sections[i].Education[j].Minors = []string{}
				}
				if out.Sections[i].Education[j].Courses == nil {
					out.Sections[i].Education[j].Courses = []string{}
				}
			}
		}
	}
	return out
}

// SanitizeDocumentForPublic returns a deep copy with private contact fields (phone) removed.
func SanitizeDocumentForPublic(doc ResumeDocument) ResumeDocument {
	out := CloneResumeDocument(doc)
	out.Header.Phone = ""
	if len(out.Header.Links) > 0 {
		filtered := make([]ResumeLink, 0, len(out.Header.Links))
		for _, link := range out.Header.Links {
			if strings.EqualFold(strings.TrimSpace(link.Kind), "phone") {
				continue
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(link.URL)), "tel:") {
				continue
			}
			filtered = append(filtered, link)
		}
		out.Header.Links = filtered
	}
	return out
}

// CloneResumeDocument deep-copies a ResumeDocument.
func CloneResumeDocument(in ResumeDocument) ResumeDocument {
	out := in
	if in.Layout.ShowHeaderIcons != nil {
		v := *in.Layout.ShowHeaderIcons
		out.Layout.ShowHeaderIcons = &v
	}
	if in.Header.Links != nil {
		out.Header.Links = make([]ResumeLink, len(in.Header.Links))
		copy(out.Header.Links, in.Header.Links)
	}
	if in.Sections != nil {
		out.Sections = make([]ResumeSection, len(in.Sections))
		for i, sec := range in.Sections {
			s := sec
			if sec.KeyValues != nil {
				s.KeyValues = make([]ResumeKeyValueItem, len(sec.KeyValues))
				for j, kv := range sec.KeyValues {
					kvCopy := kv
					if kv.Values != nil {
						kvCopy.Values = nonNilStrings(append([]string(nil), kv.Values...))
					}
					s.KeyValues[j] = kvCopy
				}
			}
			if sec.Entries != nil {
				s.Entries = make([]ResumeEntryItem, len(sec.Entries))
				for j, ent := range sec.Entries {
					entCopy := ent
					if ent.Bullets != nil {
						entCopy.Bullets = nonNilStrings(append([]string(nil), ent.Bullets...))
					}
					s.Entries[j] = entCopy
				}
			}
			if sec.Education != nil {
				s.Education = make([]ResumeEducationItem, len(sec.Education))
				for j, ed := range sec.Education {
					edCopy := ed
					if ed.Minors != nil {
						edCopy.Minors = nonNilStrings(append([]string(nil), ed.Minors...))
					}
					if ed.Courses != nil {
						edCopy.Courses = nonNilStrings(append([]string(nil), ed.Courses...))
					}
					s.Education[j] = edCopy
				}
			}
			if sec.CompactItems != nil {
				s.CompactItems = make([]ResumeCompactItem, len(sec.CompactItems))
				copy(s.CompactItems, sec.CompactItems)
			}
			out.Sections[i] = s
		}
	}
	return out
}
