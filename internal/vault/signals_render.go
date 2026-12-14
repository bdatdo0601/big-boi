package vault

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PersonFrontmatter represents structured identity metadata stored in Auto/People/<Name>.md YAML frontmatter.
type PersonFrontmatter struct {
	Type          string            `json:"type"`
	CanonicalName string            `json:"canonicalName"`
	Aliases       []string          `json:"aliases,omitempty"`
	Emails        []string          `json:"emails,omitempty"`
	Phones        []string          `json:"phones,omitempty"`
	Handles       map[string]string `json:"handles,omitempty"`
	Company       string            `json:"company,omitempty"`
	Channels      []string          `json:"channels,omitempty"`
	LastContact   string            `json:"lastContact,omitempty"`
}

// ParsePersonFrontmatter extracts YAML frontmatter identity fields from a People note.
func ParsePersonFrontmatter(relPath, markdown string) (PersonFrontmatter, bool) {
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	var out PersonFrontmatter
	out.Handles = make(map[string]string)

	if strings.HasPrefix(norm, "---\n") {
		rest := norm[4:]
		endIdx := strings.Index(rest, "\n---\n")
		header := ""
		body := ""
		if endIdx >= 0 {
			header = rest[:endIdx]
			body = rest[endIdx+5:]
		} else if strings.HasSuffix(rest, "\n---") {
			header = strings.TrimSuffix(rest, "\n---")
		}
		if header != "" {
			parsePersonYAMLHeader(header, &out)
		}
		if out.CanonicalName == "" {
			for line := range strings.SplitSeq(body, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "# ") {
					out.CanonicalName = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
					break
				}
			}
		}
	}

	if out.Type != "" && !strings.EqualFold(out.Type, "person") {
		return out, false
	}
	if out.CanonicalName == "" {
		out.CanonicalName = strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
	}
	return out, strings.TrimSpace(out.CanonicalName) != ""
}

func parsePersonYAMLHeader(header string, out *PersonFrontmatter) {
	inHandles := false
	listField := ""
	for _, rawLine := range strings.Split(header, "\n") {
		if strings.TrimSpace(rawLine) == "" || strings.HasPrefix(strings.TrimSpace(rawLine), "#") {
			continue
		}
		if strings.HasPrefix(rawLine, "  ") || strings.HasPrefix(rawLine, "\t") {
			trim := strings.TrimSpace(rawLine)
			if inHandles {
				if idx := strings.IndexByte(trim, ':'); idx > 0 {
					k := strings.ToLower(strings.TrimSpace(trim[:idx]))
					v := trimYAMLQuote(trim[idx+1:])
					if k != "" && v != "" {
						out.Handles[k] = v
					}
				}
				continue
			}
			if listField != "" && strings.HasPrefix(trim, "-") {
				val := trimYAMLQuote(strings.TrimPrefix(trim, "-"))
				if val != "" {
					appendPersonListField(out, listField, val)
				}
				continue
			}
		}
		inHandles = false
		listField = ""
		idx := strings.IndexByte(rawLine, ':')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(rawLine[:idx]))
		valRaw := strings.TrimSpace(rawLine[idx+1:])
		switch key {
		case "type":
			out.Type = strings.ToLower(trimYAMLQuote(valRaw))
		case "name", "canonical_name":
			out.CanonicalName = trimYAMLQuote(valRaw)
		case "company":
			out.Company = strings.TrimSuffix(strings.TrimPrefix(trimYAMLQuote(valRaw), "[["), "]]")
			out.Company = strings.TrimPrefix(out.Company, "Companies/")
		case "last_contact":
			out.LastContact = trimYAMLQuote(valRaw)
		case "handles":
			if valRaw == "" {
				inHandles = true
			}
		case "aliases", "emails", "phones", "channels":
			if valRaw == "" {
				listField = key
			} else if strings.HasPrefix(valRaw, "[") && strings.HasSuffix(valRaw, "]") {
				inner := strings.TrimSuffix(strings.TrimPrefix(valRaw, "["), "]")
				for item := range strings.SplitSeq(inner, ",") {
					if clean := trimYAMLQuote(item); clean != "" {
						appendPersonListField(out, key, clean)
					}
				}
			} else {
				if clean := trimYAMLQuote(valRaw); clean != "" {
					appendPersonListField(out, key, clean)
				}
			}
		}
	}
}

func appendPersonListField(out *PersonFrontmatter, field, val string) {
	switch field {
	case "aliases":
		out.Aliases = appendUniqueFold(out.Aliases, val)
	case "emails":
		out.Emails = appendUniqueFold(out.Emails, val)
	case "phones":
		out.Phones = appendUniqueFold(out.Phones, val)
	case "channels":
		out.Channels = appendUniqueFold(out.Channels, strings.ToLower(val))
	}
}

func trimYAMLQuote(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"'`)
	return strings.TrimSpace(s)
}

func appendUniqueFold(items []string, candidate string) []string {
	c := strings.TrimSpace(candidate)
	if c == "" {
		return items
	}
	for _, it := range items {
		if strings.EqualFold(strings.TrimSpace(it), c) {
			return items
		}
	}
	return append(items, c)
}

func shouldPromotePersonNote(eff EffectiveVaultConfig, person *PersonRecord) bool {
	if person == nil || person.Muted {
		return false
	}
	if person.KnownContact || person.TwoWay {
		return true
	}
	thresh := eff.Signals.PromotionThreshold
	if thresh <= 0 {
		thresh = defaultSignalPromoThreshold
	}
	return person.TouchpointCount >= thresh
}

func buildPersonFrontmatterFromRecord(person PersonRecord, existing string, now time.Time) string {
	var parsed PersonFrontmatter
	if existing != "" {
		parsed, _ = ParsePersonFrontmatter("", existing)
	}
	if parsed.Handles == nil {
		parsed.Handles = make(map[string]string)
	}
	aliases := append([]string(nil), parsed.Aliases...)
	emails := append([]string(nil), parsed.Emails...)
	phones := append([]string(nil), parsed.Phones...)
	channels := append([]string(nil), parsed.Channels...)

	for _, ident := range person.Identities {
		if ident.DisplayName != "" && !strings.EqualFold(ident.DisplayName, person.CanonicalName) && !looksLikeRawPhoneOrID(ident.DisplayName) {
			aliases = appendUniqueFold(aliases, ident.DisplayName)
		}
		switch ident.Channel {
		case "gmail", "calendar", "email":
			emails = appendUniqueFold(emails, ident.Identifier)
		case "imessage", "signal", "gmessages", "phone":
			if strings.Contains(ident.Identifier, "@") {
				emails = appendUniqueFold(emails, ident.Identifier)
			} else {
				phones = appendUniqueFold(phones, ident.Identifier)
			}
		default:
			if ident.Channel != "" && ident.Identifier != "" {
				parsed.Handles[ident.Channel] = ident.Identifier
			}
		}
	}
	for _, ch := range person.Channels {
		channels = appendUniqueFold(channels, strings.ToLower(ch))
	}
	sort.Strings(channels)

	company := strings.TrimSpace(person.Company)
	if company == "" {
		company = strings.TrimSpace(parsed.Company)
	}
	lastDate := now.UTC().Format("2006-01-02")
	if len(person.LastContactAt) >= 10 {
		lastDate = person.LastContactAt[:10]
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("type: person\n")
	fmt.Fprintf(&b, "name: %q\n", person.CanonicalName)
	writeYAMLInlineList(&b, "aliases", aliases)
	writeYAMLInlineList(&b, "emails", emails)
	writeYAMLInlineList(&b, "phones", phones)
	if len(parsed.Handles) > 0 {
		b.WriteString("handles:\n")
		keys := make([]string, 0, len(parsed.Handles))
		for k := range parsed.Handles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "  %s: %q\n", k, parsed.Handles[k])
		}
	}
	if company != "" {
		fmt.Fprintf(&b, "company: \"[[Companies/%s]]\"\n", company)
	}
	writeYAMLInlineList(&b, "channels", channels)
	fmt.Fprintf(&b, "last_contact: %s\n", lastDate)
	b.WriteString("---\n")
	return b.String()
}

func writeYAMLInlineList(b *strings.Builder, key string, items []string) {
	if len(items) == 0 {
		return
	}
	quoted := make([]string, 0, len(items))
	for _, it := range items {
		quoted = append(quoted, fmt.Sprintf("%q", it))
	}
	fmt.Fprintf(b, "%s: [%s]\n", key, strings.Join(quoted, ", "))
}

func renderSignalNoteOps(
	eff EffectiveVaultConfig,
	mgr *Manager,
	cluster SignalCluster,
	ext ExtractedSignal,
	now time.Time,
) (ops []InboxPlanOperation, personNoteRel string, dailyRel string) {
	ts := now.UTC()
	if parsedTS, err := time.Parse(time.RFC3339, cluster.LatestTS); err == nil {
		ts = parsedTS.UTC()
	}
	dayStr := ts.Format("2006-01-02")
	hhmm := ts.Format("15:04")
	dailyRel = path.Join(strings.Trim(eff.Signals.DailySubpath, "/"), dayStr+".md")

	if _, _, _, rErr := mgr.ReadFile(dailyRel, 128); rErr != nil {
		header := fmt.Sprintf("# %s\n\n## Conversations & Activity\n\n## Open Loops\n", dayStr)
		ops = append(ops, InboxPlanOperation{
			Op:         "create_note",
			TargetPath: dailyRel,
			Content:    header,
		})
	}

	promoted := shouldPromotePersonNote(eff, cluster.Person)
	if promoted && cluster.Person != nil {
		fileName := sanitizeObsidianFilename(cluster.Person.CanonicalName) + ".md"
		personNoteRel = path.Join(strings.Trim(eff.Signals.PeopleSubpath, "/"), fileName)
		if cluster.Person.NotePath != "" {
			personNoteRel = cluster.Person.NotePath
		}

		_, existingPersonDoc, _, readErr := mgr.ReadFile(personNoteRel, 2*1024*1024)
		personExists := readErr == nil
		if !personExists {
			fm := buildPersonFrontmatterFromRecord(*cluster.Person, "", ts)
			initial := fmt.Sprintf("%s\n# %s\n\n## Recent Context\n\n## Recent Touchpoints\n", fm, cluster.Person.CanonicalName)
			ops = append(ops, InboxPlanOperation{
				Op:         "create_note",
				TargetPath: personNoteRel,
				Content:    initial,
			})
		}

		var contextLines []string
		for _, fact := range ext.DurableFacts {
			f := strings.TrimSpace(fact)
			if f == "" || (personExists && strings.Contains(existingPersonDoc, f)) {
				continue
			}
			contextLines = append(contextLines, "- "+f)
		}
		for _, loop := range ext.OpenLoops {
			l := strings.TrimSpace(loop)
			if l == "" || (personExists && strings.Contains(existingPersonDoc, l)) {
				continue
			}
			contextLines = append(contextLines, "- Open loop: "+l)
		}
		if len(contextLines) > 0 {
			ops = append(ops, InboxPlanOperation{
				Op:         "append_section",
				TargetPath: personNoteRel,
				Heading:    "## Recent Context",
				Content:    strings.Join(contextLines, "\n"),
			})
		}

		dailyLink := strings.TrimSuffix(dailyRel, ".md")
		tpLine := fmt.Sprintf("- [[%s]] (%s): %s", dailyLink, cluster.Channel, ext.OneLineSummary)
		if !personExists || !strings.Contains(existingPersonDoc, tpLine) {
			ops = append(ops, InboxPlanOperation{
				Op:         "append_section",
				TargetPath: personNoteRel,
				Heading:    "## Recent Touchpoints",
				Content:    tpLine,
			})
		}
	}

	personLabel := ""
	if personNoteRel != "" && cluster.Person != nil {
		personLabel = fmt.Sprintf(" [[%s|%s]]", strings.TrimSuffix(personNoteRel, ".md"), cluster.Person.CanonicalName)
	} else if cluster.Person != nil && cluster.Person.CanonicalName != "" {
		personLabel = " " + cluster.Person.CanonicalName
	}
	dailyEntry := fmt.Sprintf("- %s (%s)%s: %s", hhmm, cluster.Channel, personLabel, ext.OneLineSummary)
	ops = append(ops, InboxPlanOperation{
		Op:         "append_section",
		TargetPath: dailyRel,
		Heading:    "## Conversations & Activity",
		Content:    dailyEntry,
	})

	if len(ext.OpenLoops) > 0 {
		var loopLines []string
		for _, l := range ext.OpenLoops {
			if clean := strings.TrimSpace(l); clean != "" {
				loopLines = append(loopLines, fmt.Sprintf("- [ ]%s %s", personLabel, clean))
			}
		}
		if len(loopLines) > 0 {
			ops = append(ops, InboxPlanOperation{
				Op:         "append_section",
				TargetPath: dailyRel,
				Heading:    "## Open Loops",
				Content:    strings.Join(loopLines, "\n"),
			})
		}
	}
	return ops, personNoteRel, dailyRel
}

func renderAutoIndexMarkdown(eff EffectiveVaultConfig, people []PersonRecord, dailyEntries []FileEntry, now time.Time) string {
	var b strings.Builder
	b.WriteString("# Auto Second Brain Index\n")
	fmt.Fprintf(&b, "_Updated %s UTC._\n\n", now.UTC().Format("2006-01-02 15:04"))

	b.WriteString("## Active People\n")
	writtenPeople := 0
	for _, p := range people {
		if p.NotePath == "" || p.Muted {
			continue
		}
		link := strings.TrimSuffix(p.NotePath, ".md")
		meta := strings.Join(p.Channels, ", ")
		if p.Company != "" {
			meta = p.Company + " · " + meta
		}
		if len(p.LastContactAt) >= 10 {
			meta += " · last " + p.LastContactAt[:10]
		}
		fmt.Fprintf(&b, "- [[%s|%s]] (%s)\n", link, p.CanonicalName, strings.Trim(meta, " ·,"))
		writtenPeople++
		if writtenPeople >= 40 {
			break
		}
	}
	if writtenPeople == 0 {
		b.WriteString("_No promoted people notes yet._\n")
	}

	b.WriteString("\n## Recent Daily Logs\n")
	dailyPrefix := strings.Trim(eff.Signals.DailySubpath, "/") + "/"
	var daily []string
	for _, e := range dailyEntries {
		if strings.HasPrefix(e.Path, dailyPrefix) && strings.HasSuffix(e.Path, ".md") {
			daily = append(daily, strings.TrimSuffix(e.Path, ".md"))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(daily)))
	if len(daily) == 0 {
		b.WriteString("_No daily logs yet._\n")
	} else {
		for i, d := range daily {
			if i >= 14 {
				break
			}
			fmt.Fprintf(&b, "- [[%s]]\n", d)
		}
	}
	return b.String()
}
