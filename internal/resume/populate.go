package resume

import (
	"fmt"
	"sort"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/model"
)

// DefaultSectionOrder matches the compact v1 resume section sequence.
var DefaultSectionOrder = []string{"skills", "work", "projects", "education", "awards"}

// PopulateOptions controls deterministic projection from MasterPortfolio to ResumeDocument.
type PopulateOptions struct {
	IncludePhone    bool
	IncludePrivate  bool
	IncludeSummary  bool
	SectionOrder    []string
	MaxWork         int
	MaxProjects     int
	Density         string
	FitMode         string
	ShowHeaderIcons *bool
}

// PopulateFromPortfolio deterministically projects MasterPortfolio into a v1-style ResumeDocument.
func PopulateFromPortfolio(master model.MasterPortfolio, opts PopulateOptions) model.ResumeDocument {
	order := opts.SectionOrder
	if len(order) == 0 {
		order = DefaultSectionOrder
	}

	locParts := make([]string, 0, 2)
	if c := strings.TrimSpace(master.Basic.Location.City); c != "" {
		locParts = append(locParts, c)
	}
	if r := strings.TrimSpace(master.Basic.Location.Region); r != "" {
		locParts = append(locParts, r)
	}

	links := make([]model.ResumeLink, 0, len(master.Basic.Profiles)+1)
	for _, p := range master.Basic.Profiles {
		net := strings.ToLower(strings.TrimSpace(p.Network))
		kind := "link"
		switch {
		case strings.Contains(net, "github"):
			kind = "github"
		case strings.Contains(net, "linkedin"):
			kind = "linkedin"
		}
		lbl := strings.TrimSpace(p.Username)
		if lbl == "" {
			lbl = cleanHostPath(p.URL)
		}
		if lbl != "" || p.URL != "" {
			links = append(links, model.ResumeLink{
				Kind:  kind,
				Label: lbl,
				URL:   strings.TrimSpace(p.URL),
			})
		}
	}
	if site := strings.TrimSpace(master.Basic.Website); site != "" {
		links = append(links, model.ResumeLink{
			Kind:  "website",
			Label: cleanHostPath(site),
			URL:   site,
		})
	}

	phone := ""
	if opts.IncludePhone {
		phone = strings.TrimSpace(master.Basic.Phone)
	}

	sections := make([]model.ResumeSection, 0, len(order))
	seen := make(map[string]bool, len(order))
	for _, key := range order {
		normKey := strings.ToLower(strings.TrimSpace(key))
		if normKey == "" || seen[normKey] {
			continue
		}
		seen[normKey] = true
		switch normKey {
		case "summary":
			if opts.IncludeSummary && strings.TrimSpace(master.Basic.Summary) != "" {
				sections = append(sections, model.ResumeSection{
					ID:      "sec-summary",
					Kind:    "text",
					Title:   "Summary",
					Visible: true,
					Body:    strings.TrimSpace(master.Basic.Summary),
				})
			}
		case "skills", "competencies":
			sec := buildSkillsSection(master, opts.IncludePrivate)
			if len(sec.KeyValues) > 0 {
				sections = append(sections, sec)
			}
		case "work", "experience":
			sec := buildWorkSection(master.Work, opts.IncludePrivate, opts.MaxWork)
			if len(sec.Entries) > 0 {
				sections = append(sections, sec)
			}
		case "projects":
			sec := buildProjectsSection(master.Projects, opts.IncludePrivate, opts.MaxProjects)
			if len(sec.Entries) > 0 {
				sections = append(sections, sec)
			}
		case "education":
			sec := buildEducationSection(master.Education, opts.IncludePrivate)
			if len(sec.Education) > 0 {
				sections = append(sections, sec)
			}
		case "awards":
			sec := buildAwardsSection(master.Awards, master.Custom.Affiliations, opts.IncludePrivate)
			if len(sec.CompactItems) > 0 {
				sections = append(sections, sec)
			}
		case "volunteer":
			sec := buildVolunteerSection(master.Volunteer, opts.IncludePrivate)
			if len(sec.Entries) > 0 {
				sections = append(sections, sec)
			}
		case "publications":
			sec := buildPublicationsSection(master.Publications, opts.IncludePrivate)
			if len(sec.CompactItems) > 0 {
				sections = append(sections, sec)
			}
		}
	}

	return model.NormalizeDocument(model.ResumeDocument{
		SchemaVersion: "1.0.0",
		Header: model.ResumeHeader{
			Name:     strings.TrimSpace(master.Basic.Name),
			Email:    strings.TrimSpace(master.Basic.Email),
			Phone:    phone,
			Location: strings.Join(locParts, ", "),
			Links:    links,
		},
		Layout: model.ResumeLayout{
			Paper:           "us-letter",
			Density:         opts.Density,
			FitMode:         opts.FitMode,
			ShowHeaderIcons: opts.ShowHeaderIcons,
		},
		Sections: sections,
	})
}

func buildSkillsSection(master model.MasterPortfolio, includePrivate bool) model.ResumeSection {
	kvs := make([]model.ResumeKeyValueItem, 0, len(master.Skills)+1)
	for _, s := range master.Skills {
		if !includePrivate && s.Visibility == "private" {
			continue
		}
		kvs = append(kvs, model.ResumeKeyValueItem{
			ID:        s.ID,
			SourceRef: "portfolio:skill:" + s.ID,
			Label:     s.Name,
			Values:    copyNonNilSlice(s.Keywords),
		})
	}
	var langs []string
	for _, l := range master.Languages {
		if !includePrivate && l.Visibility == "private" {
			continue
		}
		if strings.TrimSpace(l.Language) != "" {
			langs = append(langs, strings.TrimSpace(l.Language))
		}
	}
	if len(langs) > 0 {
		kvs = append(kvs, model.ResumeKeyValueItem{
			ID:        "languages",
			SourceRef: "portfolio:languages",
			Label:     "Language",
			Values:    langs,
		})
	}
	return model.ResumeSection{
		ID:        "sec-skills",
		Kind:      "key_value",
		Title:     "Competencies",
		Visible:   true,
		KeyValues: kvs,
	}
}

func buildWorkSection(work []model.WorkEntry, includePrivate bool, maxItems int) model.ResumeSection {
	entries := make([]model.ResumeEntryItem, 0, len(work))
	for _, w := range work {
		if !includePrivate && w.Visibility == "private" {
			continue
		}
		summary := ""
		if len(w.Highlights) == 0 {
			summary = strings.TrimSpace(w.Summary)
		}
		entries = append(entries, model.ResumeEntryItem{
			ID:        w.ID,
			SourceRef: "portfolio:work:" + w.ID,
			Title:     w.Position,
			Subtitle:  w.Company,
			DateRange: joinDateRange(w.StartDate, w.EndDate),
			URL:       w.Website,
			Summary:   summary,
			Bullets:   copyNonNilSlice(w.Highlights),
		})
		if maxItems > 0 && len(entries) >= maxItems {
			break
		}
	}
	return model.ResumeSection{
		ID:      "sec-work",
		Kind:    "entries",
		Title:   "Experience",
		Visible: true,
		Entries: entries,
	}
}

func buildProjectsSection(projects []model.ProjectEntry, includePrivate bool, maxItems int) model.ResumeSection {
	entries := make([]model.ResumeEntryItem, 0, len(projects))
	for _, p := range projects {
		if !includePrivate && p.Visibility == "private" {
			continue
		}
		entries = append(entries, model.ResumeEntryItem{
			ID:        p.ID,
			SourceRef: "portfolio:project:" + p.ID,
			Title:     p.Name,
			Subtitle:  p.Entity,
			DateRange: joinDateRange(p.StartDate, p.EndDate),
			URL:       p.URL,
			Summary:   p.Description,
			Bullets:   copyNonNilSlice(p.Highlights),
		})
		if maxItems > 0 && len(entries) >= maxItems {
			break
		}
	}
	return model.ResumeSection{
		ID:      "sec-projects",
		Kind:    "entries",
		Title:   "Research & Side Projects",
		Visible: true,
		Entries: entries,
	}
}

func buildEducationSection(eds []model.EducationEntry, includePrivate bool) model.ResumeSection {
	out := make([]model.ResumeEducationItem, 0, len(eds))
	for _, e := range eds {
		if !includePrivate && e.Visibility == "private" {
			continue
		}
		out = append(out, model.ResumeEducationItem{
			ID:          e.ID,
			SourceRef:   "portfolio:education:" + e.ID,
			Institution: e.Institution,
			StudyType:   e.StudyType,
			Area:        e.Area,
			DateRange:   joinDateRange(e.StartDate, e.EndDate),
			GPA:         e.GPA,
			Minors:      copyNonNilSlice(e.Minors),
			Courses:     copyNonNilSlice(e.Courses),
		})
	}
	return model.ResumeSection{
		ID:        "sec-education",
		Kind:      "education",
		Title:     "Education",
		Visible:   true,
		Education: out,
	}
}

func buildAwardsSection(awards []model.AwardEntry, affiliations []model.Affiliation, includePrivate bool) model.ResumeSection {
	items := make([]model.ResumeCompactItem, 0, len(awards)+len(affiliations))
	for _, a := range awards {
		if !includePrivate && a.Visibility == "private" {
			continue
		}
		items = append(items, model.ResumeCompactItem{
			ID:        a.ID,
			SourceRef: "portfolio:award:" + a.ID,
			Title:     a.Title,
			Entity:    a.Entity,
			Detail:    a.Snippet,
			Date:      a.Year,
		})
	}
	for i, af := range affiliations {
		items = append(items, model.ResumeCompactItem{
			ID:        fmt.Sprintf("aff-%d", i+1),
			SourceRef: fmt.Sprintf("portfolio:affiliation:%d", i),
			Title:     af.Title,
			Entity:    af.Entity,
			Date:      af.Year,
		})
	}
	return model.ResumeSection{
		ID:           "sec-awards",
		Kind:         "compact_list",
		Title:        "Awards & Affiliations",
		Visible:      true,
		CompactItems: items,
	}
}

func buildVolunteerSection(vols []model.VolunteerEntry, includePrivate bool) model.ResumeSection {
	entries := make([]model.ResumeEntryItem, 0, len(vols))
	for _, v := range vols {
		if !includePrivate && v.Visibility == "private" {
			continue
		}
		summary := ""
		if len(v.Highlights) == 0 {
			summary = v.Summary
		}
		entries = append(entries, model.ResumeEntryItem{
			ID:        v.ID,
			SourceRef: "portfolio:volunteer:" + v.ID,
			Title:     v.Position,
			Subtitle:  v.Organization,
			DateRange: joinDateRange(v.StartDate, v.EndDate),
			URL:       v.Website,
			Summary:   summary,
			Bullets:   copyNonNilSlice(v.Highlights),
		})
	}
	return model.ResumeSection{
		ID:      "sec-volunteer",
		Kind:    "entries",
		Title:   "Volunteer",
		Visible: true,
		Entries: entries,
	}
}

func buildPublicationsSection(pubs []model.PublicationEntry, includePrivate bool) model.ResumeSection {
	items := make([]model.ResumeCompactItem, 0, len(pubs))
	for _, p := range pubs {
		if !includePrivate && p.Visibility == "private" {
			continue
		}
		items = append(items, model.ResumeCompactItem{
			ID:        p.ID,
			SourceRef: "portfolio:publication:" + p.ID,
			Title:     p.Name,
			Entity:    p.Publisher,
			Detail:    p.Summary,
			Date:      p.ReleaseDate,
		})
	}
	return model.ResumeSection{
		ID:           "sec-publications",
		Kind:         "compact_list",
		Title:        "Publications",
		Visible:      true,
		CompactItems: items,
	}
}

// DocumentFromVariant resolves a ResumeDocument from rv.Document or migrates legacy rv.Resume / Overrides / HiddenIDs.
func DocumentFromVariant(master *model.MasterPortfolio, rv model.ResumeVariant) model.ResumeDocument {
	if rv.Document != nil {
		return model.NormalizeDocument(*rv.Document)
	}

	var base model.MasterPortfolio
	if rv.Resume != nil {
		base = masterFromPublicPortfolio(*rv.Resume)
	} else if master != nil {
		base = *master
	}

	hidden := make(map[string]bool, len(rv.HiddenIDs))
	for _, id := range rv.HiddenIDs {
		hidden[id] = true
	}

	if rv.Overrides != nil {
		if rv.Overrides.Label != "" {
			base.Basic.Label = rv.Overrides.Label
		}
		if rv.Overrides.Summary != "" {
			base.Basic.Summary = rv.Overrides.Summary
		}
	}

	work := make([]model.WorkEntry, 0, len(base.Work))
	for _, w := range base.Work {
		if hidden[w.ID] {
			continue
		}
		if rv.Overrides != nil && len(rv.Overrides.WorkHighlights[w.ID]) > 0 {
			w.Highlights = copyNonNilSlice(rv.Overrides.WorkHighlights[w.ID])
		}
		work = append(work, w)
	}
	if rv.Overrides != nil && len(rv.Overrides.WorkOrder) > 0 {
		work = orderByIDs(work, rv.Overrides.WorkOrder, func(w model.WorkEntry) string { return w.ID })
	}
	base.Work = work

	projects := make([]model.ProjectEntry, 0, len(base.Projects))
	for _, p := range base.Projects {
		if hidden[p.ID] {
			continue
		}
		if rv.Overrides != nil && len(rv.Overrides.ProjectHighlights[p.ID]) > 0 {
			p.Highlights = copyNonNilSlice(rv.Overrides.ProjectHighlights[p.ID])
		}
		projects = append(projects, p)
	}
	if rv.Overrides != nil && len(rv.Overrides.ProjectOrder) > 0 {
		projects = orderByIDs(projects, rv.Overrides.ProjectOrder, func(p model.ProjectEntry) string { return p.ID })
	}
	base.Projects = projects

	skills := make([]model.SkillGroup, 0, len(base.Skills))
	for _, s := range base.Skills {
		if !hidden[s.ID] {
			skills = append(skills, s)
		}
	}
	if rv.Overrides != nil && len(rv.Overrides.SkillOrder) > 0 {
		skills = orderByIDs(skills, rv.Overrides.SkillOrder, func(s model.SkillGroup) string { return s.ID })
	}
	base.Skills = skills

	eds := make([]model.EducationEntry, 0, len(base.Education))
	for _, e := range base.Education {
		if !hidden[e.ID] {
			eds = append(eds, e)
		}
	}
	base.Education = eds

	awards := make([]model.AwardEntry, 0, len(base.Awards))
	for _, a := range base.Awards {
		if !hidden[a.ID] {
			awards = append(awards, a)
		}
	}
	base.Awards = awards

	includeSummary := rv.Overrides != nil && strings.TrimSpace(rv.Overrides.Summary) != ""
	doc := PopulateFromPortfolio(base, PopulateOptions{
		IncludePhone:   rv.Visibility == "private" && !rv.IsPublicDefault,
		IncludePrivate: rv.Visibility == "private" && !rv.IsPublicDefault,
		IncludeSummary: includeSummary,
		Density:        rv.DensityHint,
	})
	if rv.Overrides != nil && strings.TrimSpace(rv.Overrides.Label) != "" {
		doc.Header.Label = strings.TrimSpace(rv.Overrides.Label)
	}
	return doc
}

// SyncDocumentFromPortfolio refreshes header and portfolio-linked items (`sourceRef`) while preserving section order and custom edits.
func SyncDocumentFromPortfolio(doc model.ResumeDocument, master model.MasterPortfolio, includePhone, includePrivate bool) model.ResumeDocument {
	fresh := PopulateFromPortfolio(master, PopulateOptions{
		IncludePhone:    includePhone,
		IncludePrivate:  includePrivate,
		IncludeSummary:  false,
		Density:         doc.Layout.Density,
		FitMode:         doc.Layout.FitMode,
		ShowHeaderIcons: doc.Layout.ShowHeaderIcons,
	})

	kvByRef := make(map[string]model.ResumeKeyValueItem)
	entryByRef := make(map[string]model.ResumeEntryItem)
	eduByRef := make(map[string]model.ResumeEducationItem)
	compactByRef := make(map[string]model.ResumeCompactItem)

	for _, s := range fresh.Sections {
		for _, kv := range s.KeyValues {
			if kv.SourceRef != "" {
				kvByRef[kv.SourceRef] = kv
			}
		}
		for _, ent := range s.Entries {
			if ent.SourceRef != "" {
				entryByRef[ent.SourceRef] = ent
			}
		}
		for _, ed := range s.Education {
			if ed.SourceRef != "" {
				eduByRef[ed.SourceRef] = ed
			}
		}
		for _, ci := range s.CompactItems {
			if ci.SourceRef != "" {
				compactByRef[ci.SourceRef] = ci
			}
		}
	}

	out := model.CloneResumeDocument(doc)
	out.Header.Name = fresh.Header.Name
	out.Header.Email = fresh.Header.Email
	out.Header.Location = fresh.Header.Location
	if includePhone {
		out.Header.Phone = fresh.Header.Phone
	} else {
		out.Header.Phone = ""
	}
	if len(fresh.Header.Links) > 0 {
		out.Header.Links = fresh.Header.Links
	}

	for i := range out.Sections {
		sec := &out.Sections[i]
		for j := range sec.KeyValues {
			if repl, ok := kvByRef[sec.KeyValues[j].SourceRef]; ok {
				sec.KeyValues[j] = repl
			}
		}
		for j := range sec.Entries {
			if repl, ok := entryByRef[sec.Entries[j].SourceRef]; ok {
				sec.Entries[j] = repl
			}
		}
		for j := range sec.Education {
			if repl, ok := eduByRef[sec.Education[j].SourceRef]; ok {
				sec.Education[j] = repl
			}
		}
		for j := range sec.CompactItems {
			if repl, ok := compactByRef[sec.CompactItems[j].SourceRef]; ok {
				sec.CompactItems[j] = repl
			}
		}
	}
	return model.NormalizeDocument(out)
}

func masterFromPublicPortfolio(pub model.PublicPortfolio) model.MasterPortfolio {
	work := make([]model.WorkEntry, 0, len(pub.Work))
	for _, w := range pub.Work {
		work = append(work, model.WorkEntry{
			ID:           w.ID,
			Company:      w.Company,
			IconAssetKey: w.IconAssetKey,
			Position:     w.Position,
			Website:      w.Website,
			StartDate:    w.StartDate,
			EndDate:      w.EndDate,
			Summary:      w.Summary,
			Highlights:   copyNonNilSlice(w.Highlights),
			Tags:         w.Tags,
			Visibility:   w.Visibility,
		})
	}
	projects := make([]model.ProjectEntry, 0, len(pub.Projects))
	for _, p := range pub.Projects {
		projects = append(projects, model.ProjectEntry{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Highlights:  copyNonNilSlice(p.Highlights),
			Keywords:    copyNonNilSlice(p.Keywords),
			StartDate:   p.StartDate,
			EndDate:     p.EndDate,
			URL:         p.URL,
			Roles:       p.Roles,
			Entity:      p.Entity,
			Type:        p.Type,
			Featured:    p.Featured,
			Visibility:  p.Visibility,
		})
	}
	return model.MasterPortfolio{
		SchemaVersion: pub.SchemaVersion,
		UpdatedAt:     pub.UpdatedAt,
		Basic: model.BasicInfo{
			Name:     pub.Basic.Name,
			Label:    pub.Basic.Label,
			Email:    pub.Basic.Email,
			Website:  pub.Basic.Website,
			Summary:  pub.Basic.Summary,
			Location: model.Location{City: pub.Basic.Location.City, CountryCode: pub.Basic.Location.CountryCode, Region: pub.Basic.Location.Region},
			Profiles: pub.Basic.Profiles,
		},
		Work:         work,
		Volunteer:    pub.Volunteer,
		Education:    pub.Education,
		Awards:       pub.Awards,
		Publications: pub.Publications,
		Skills:       pub.Skills,
		Languages:    pub.Languages,
		Projects:     projects,
		Custom:       pub.Custom,
	}
}

func joinDateRange(start, end string) string {
	s := strings.TrimSpace(start)
	e := strings.TrimSpace(end)
	switch {
	case s != "" && e != "":
		return s + " - " + e
	case s != "":
		return s
	default:
		return e
	}
}

func cleanHostPath(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimSuffix(s, "/")
	return s
}

func copyNonNilSlice[T any](in []T) []T {
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func orderByIDs[T any](items []T, order []string, idFn func(T) string) []T {
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	out := append([]T(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, oki := rank[idFn(out[i])]
		rj, okj := rank[idFn(out[j])]
		if oki && okj {
			return ri < rj
		}
		return oki && !okj
	})
	return out
}
