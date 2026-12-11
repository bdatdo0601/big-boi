package model

import "strings"

// FilterPublicArtifacts returns only artifacts with visibility == "public".
func FilterPublicArtifacts(artifacts []Artifact) []Artifact {
	out := make([]Artifact, 0, len(artifacts))
	for _, art := range artifacts {
		if art.Visibility == "public" {
			art.FilePath = ""
			out = append(out, art)
		}
	}
	return out
}

// ToPublicPortfolio deterministically strips PII (phone, address, postalCode),
// non-public items, non-public artifacts, and private evidence arrays.
func ToPublicPortfolio(master MasterPortfolio) PublicPortfolio {
	work := make([]PublicWorkEntry, 0, len(master.Work))
	for _, w := range master.Work {
		if w.Visibility != "public" {
			continue
		}
		work = append(work, PublicWorkEntry{
			ID:           w.ID,
			Company:      w.Company,
			IconAssetKey: w.IconAssetKey,
			Position:     w.Position,
			Website:      w.Website,
			StartDate:    w.StartDate,
			EndDate:      w.EndDate,
			Summary:      w.Summary,
			Highlights:   nonNilStrings(w.Highlights),
			Artifacts:    FilterPublicArtifacts(w.Artifacts),
			Tags:         w.Tags,
			Visibility:   "public",
		})
	}

	volunteer := make([]VolunteerEntry, 0, len(master.Volunteer))
	for _, v := range master.Volunteer {
		if v.Visibility == "public" {
			volunteer = append(volunteer, v)
		}
	}

	education := make([]EducationEntry, 0, len(master.Education))
	for _, e := range master.Education {
		if e.Visibility == "public" {
			education = append(education, e)
		}
	}

	awards := make([]AwardEntry, 0, len(master.Awards))
	for _, a := range master.Awards {
		if a.Visibility != "public" {
			continue
		}
		a.Artifacts = FilterPublicArtifacts(a.Artifacts)
		a.Visibility = "public"
		awards = append(awards, a)
	}

	pubs := make([]PublicationEntry, 0, len(master.Publications))
	for _, p := range master.Publications {
		if p.Visibility == "public" {
			pubs = append(pubs, p)
		}
	}

	skills := make([]SkillGroup, 0, len(master.Skills))
	for _, s := range master.Skills {
		if s.Visibility == "public" {
			skills = append(skills, s)
		}
	}

	langs := make([]LanguageEntry, 0, len(master.Languages))
	for _, l := range master.Languages {
		if l.Visibility == "public" {
			langs = append(langs, l)
		}
	}

	projects := make([]PublicProjectEntry, 0, len(master.Projects))
	for _, p := range master.Projects {
		if p.Visibility != "public" {
			continue
		}
		projects = append(projects, PublicProjectEntry{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Highlights:  nonNilStrings(p.Highlights),
			Keywords:    nonNilStrings(p.Keywords),
			StartDate:   p.StartDate,
			EndDate:     p.EndDate,
			URL:         p.URL,
			Roles:       p.Roles,
			Entity:      p.Entity,
			Type:        p.Type,
			Artifacts:   FilterPublicArtifacts(p.Artifacts),
			Featured:    p.Featured,
			Visibility:  "public",
		})
	}

	interests := make([]InterestEntry, 0, len(master.Interests))
	for _, it := range master.Interests {
		if it.Visibility == "public" {
			interests = append(interests, it)
		}
	}

	refs := make([]EndorsementEntry, 0, len(master.References))
	for _, r := range master.References {
		if r.Visibility == "public" {
			refs = append(refs, r)
		}
	}

	faqs := make([]FaqEntry, 0, len(master.FAQ))
	for _, f := range master.FAQ {
		if f.Visibility == "public" {
			faqs = append(faqs, f)
		}
	}

	return PublicPortfolio{
		SchemaVersion: nonEmptyOr(master.SchemaVersion, "2.0.0"),
		UpdatedAt:     master.UpdatedAt,
		Basic: PublicBasicInfo{
			Name:            master.Basic.Name,
			Label:           master.Basic.Label,
			Picture:         master.Basic.Picture,
			PictureAssetKey: master.Basic.PictureAssetKey,
			Email:           master.Basic.Email,
			Website:         master.Basic.Website,
			Summary:         master.Basic.Summary,
			Location: PublicLocation{
				City:        master.Basic.Location.City,
				CountryCode: master.Basic.Location.CountryCode,
				Region:      master.Basic.Location.Region,
			},
			Profiles: nonNilSlice(master.Basic.Profiles),
		},
		Work:         work,
		Volunteer:    volunteer,
		Education:    education,
		Awards:       awards,
		Publications: pubs,
		Skills:       skills,
		Languages:    langs,
		Projects:     projects,
		Interests:    interests,
		References:   refs,
		Custom:       master.Custom,
		FAQ:          faqs,
		Artifacts:    FilterPublicArtifacts(master.Artifacts),
	}
}

// ToPublicReference projects a Reference for public export or returns nil when private.
func ToPublicReference(ref Reference) *PublicReference {
	if ref.Visibility != "public" {
		return nil
	}
	return &PublicReference{
		ID:             ref.ID,
		URL:            ref.URL,
		Title:          ref.Title,
		Description:    ref.Description,
		Note:           ref.Notes,
		ImageURL:       ref.ImageURL,
		FaviconURL:     ref.FaviconURL,
		SiteName:       ref.SiteName,
		ContentKind:    ref.ContentKind,
		MediaAssetKeys: nonNilStrings(ref.MediaAssetKeys),
		Tags:           nonNilStrings(ref.Tags),
		Category:       ref.Category,
		Source:         ref.Source,
		Visibility:     "public",
		CreatedAt:      ref.CreatedAt,
		UpdatedAt:      ref.UpdatedAt,
	}
}

// ToPublicEvent projects an Event for public export or returns nil when private.
func ToPublicEvent(evt Event) *PublicEvent {
	if !evt.Public {
		return nil
	}
	if strings.TrimSpace(evt.DisplayLabel) != "" {
		return &PublicEvent{
			ID:            evt.ID,
			Type:          evt.Kind,
			DisplayLabel:  strings.TrimSpace(evt.DisplayLabel),
			Source:        evt.Source,
			DisplaySource: nonEmptyOr(strings.TrimSpace(evt.DisplaySource), FormatEventSource(evt.Source, evt.Repo)),
			Title:         evt.Title,
			Summary:       evt.Summary,
			Bullets:       evt.Bullets,
			Count:         evt.Count,
			URL:           evt.URL,
			Tags:          nonNilStrings(evt.Tags),
			Timestamp:     evt.Timestamp,
		}
	}
	title, summary, displayLabel, displaySource := FormatPublicEvent(evt)
	return &PublicEvent{
		ID:            evt.ID,
		Type:          evt.Kind,
		DisplayLabel:  displayLabel,
		Source:        evt.Source,
		DisplaySource: displaySource,
		Title:         title,
		Summary:       summary,
		Bullets:       evt.Bullets,
		Count:         evt.Count,
		URL:           evt.URL,
		Tags:          nonNilStrings(evt.Tags),
		Timestamp:     evt.Timestamp,
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilSlice[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func nonEmptyOr(val, fallback string) string {
	if val == "" {
		return fallback
	}
	return val
}
