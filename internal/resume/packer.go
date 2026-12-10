// Package resume implements Typst single-page US Letter resume compilation and auto-packing.
package resume

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/model"
)

//go:embed templates/resume.typ
var templateFS embed.FS

// DensitySpec controls Typst typography and whitespace parameters for 1-page packing.
type DensitySpec struct {
	FontSize   float64 `json:"font_size"`
	Leading    float64 `json:"leading"`
	SectionGap float64 `json:"section_gap"`
	EntryGap   float64 `json:"entry_gap"`
	MarginX    float64 `json:"margin_x"`
	MarginY    float64 `json:"margin_y"`
}

// CompiledResult holds the fitted single-page US Letter PDF and final PublicPortfolio.
type CompiledResult struct {
	PDFBytes     []byte
	PageCount    int
	FittedResume model.PublicPortfolio
	Density      DensitySpec
}

// TypstRunner compiles a Typst template with a JSON input path to a PDF file.
type TypstRunner interface {
	Compile(ctx context.Context, inputJSONPath, outputPDFPath, templatePath string) ([]byte, error)
}

// CLITypstRunner invokes the local `typst` binary.
type CLITypstRunner struct {
	Bin string
}

// NewCLITypstRunner returns a CLITypstRunner using typstBin (defaults to "typst").
func NewCLITypstRunner(typstBin string) *CLITypstRunner {
	bin := strings.TrimSpace(typstBin)
	if bin == "" {
		bin = "typst"
	}
	return &CLITypstRunner{Bin: bin}
}

// ResolveTypstBin locates the typst executable across bundled runtime, $PATH, and standard install paths.
func ResolveTypstBin(preferred string) string {
	trimmed := strings.TrimSpace(preferred)
	if trimmed != "" && trimmed != "typst" {
		return trimmed
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		cand := filepath.Join(filepath.Dir(exe), "typst")
		if info, sErr := os.Stat(cand); sErr == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand
		}
	}
	if p, err := exec.LookPath("typst"); err == nil {
		return p
	}
	candidates := []string{
		"/opt/homebrew/bin/typst",
		"/usr/local/bin/typst",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".cargo", "bin", "typst"),
			filepath.Join(home, ".local", "bin", "typst"),
		)
	}
	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand
		}
	}
	return "typst"
}

// Compile executes `typst compile` on templatePath with `--input data=<inputJSONPath>`.
func (r *CLITypstRunner) Compile(ctx context.Context, inputJSONPath, outputPDFPath, templatePath string) ([]byte, error) {
	// Typst resolves `--input data=...` inside template via json(sys.inputs.at("data")).
	// Relative paths inside json(...) are resolved relative to the template directory unless absolute,
	// or relative to the template when copied into the same temp dir.
	relOrName := filepath.Base(inputJSONPath)
	if filepath.Dir(inputJSONPath) != filepath.Dir(templatePath) {
		relOrName = inputJSONPath
	}
	bin := ResolveTypstBin(r.Bin)
	cmd := exec.CommandContext(ctx, bin, "compile", "--input", "data="+relOrName, templatePath, outputPDFPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("typst compile: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return os.ReadFile(outputPDFPath)
}

var (
	pdfPageLeafRe   = regexp.MustCompile(`/Type\s*/Page\b`)
	pdfPagesCountRe = regexp.MustCompile(`/Type\s*/Pages\b[^>]{0,256}?/Count\s+(\d+)`)
	nonWordRe       = regexp.MustCompile(`[^a-z0-9+#.-]+`)
)

// CountPDFPages counts PDF /Type /Page leaf objects, falling back to /Type /Pages /Count.
func CountPDFPages(pdfBytes []byte) int {
	raw := string(pdfBytes)
	if leaves := len(pdfPageLeafRe.FindAllStringIndex(raw, -1)); leaves > 0 {
		return leaves
	}
	maxCount := 0
	for _, match := range pdfPagesCountRe.FindAllStringSubmatch(raw, -1) {
		if len(match) < 2 {
			continue
		}
		if n, err := strconv.Atoi(match[1]); err == nil && n > maxCount {
			maxCount = n
		}
	}
	if maxCount > 0 {
		return maxCount
	}
	return 1
}

// densityLadder runs from comfortable (10.2pt) down to dense (8.8pt).
var densityLadder = []DensitySpec{
	{FontSize: 10.2, Leading: 0.60, SectionGap: 6.0, EntryGap: 3.0, MarginX: 0.55, MarginY: 0.50},
	{FontSize: 9.8, Leading: 0.57, SectionGap: 5.5, EntryGap: 2.5, MarginX: 0.52, MarginY: 0.47},
	{FontSize: 9.4, Leading: 0.54, SectionGap: 5.0, EntryGap: 2.0, MarginX: 0.48, MarginY: 0.44},
	{FontSize: 9.1, Leading: 0.51, SectionGap: 4.5, EntryGap: 1.8, MarginX: 0.45, MarginY: 0.41},
	{FontSize: 8.8, Leading: 0.48, SectionGap: 4.0, EntryGap: 1.5, MarginX: 0.42, MarginY: 0.38},
}

func startIndexForHint(hint string) int {
	switch strings.ToLower(strings.TrimSpace(hint)) {
	case "comfortable":
		return 0
	case "balanced":
		return 1
	case "compact":
		return 3
	default:
		return 0
	}
}

// MergeVariant applies hidden_ids, overrides, and JD keyword ranking onto a MasterPortfolio.
func MergeVariant(master model.MasterPortfolio, variant model.ResumeVariant) model.PublicPortfolio {
	pub := model.ToPublicPortfolio(master)
	hidden := make(map[string]bool, len(variant.HiddenIDs))
	for _, id := range variant.HiddenIDs {
		hidden[id] = true
	}

	jdKeywords := extractKeywords(variant.JobDescription + " " + variant.Prompt)

	if variant.Overrides != nil {
		if variant.Overrides.Label != "" {
			pub.Basic.Label = variant.Overrides.Label
		}
		if variant.Overrides.Summary != "" {
			pub.Basic.Summary = variant.Overrides.Summary
		}
	}

	workOut := make([]model.PublicWorkEntry, 0, len(pub.Work))
	for _, w := range pub.Work {
		if hidden[w.ID] {
			continue
		}
		if variant.Overrides != nil && len(variant.Overrides.WorkHighlights[w.ID]) > 0 {
			w.Highlights = append([]string(nil), variant.Overrides.WorkHighlights[w.ID]...)
		} else if len(jdKeywords) > 0 && len(w.Highlights) > 0 {
			w.Highlights = rankStringsByKeywords(w.Highlights, w.Company+" "+w.Position, jdKeywords, 4)
		}
		workOut = append(workOut, w)
	}
	if variant.Overrides != nil && len(variant.Overrides.WorkOrder) > 0 {
		workOut = orderByIDs(workOut, variant.Overrides.WorkOrder, func(w model.PublicWorkEntry) string { return w.ID })
	}
	pub.Work = workOut

	projOut := make([]model.PublicProjectEntry, 0, len(pub.Projects))
	for _, p := range pub.Projects {
		if hidden[p.ID] {
			continue
		}
		if variant.Overrides != nil && len(variant.Overrides.ProjectHighlights[p.ID]) > 0 {
			p.Highlights = append([]string(nil), variant.Overrides.ProjectHighlights[p.ID]...)
		}
		projOut = append(projOut, p)
	}
	if variant.Overrides != nil && len(variant.Overrides.ProjectOrder) > 0 {
		projOut = orderByIDs(projOut, variant.Overrides.ProjectOrder, func(p model.PublicProjectEntry) string { return p.ID })
	} else if len(jdKeywords) > 0 {
		sort.SliceStable(projOut, func(i, j int) bool {
			si := scoreOverlap(projOut[i].Name+" "+projOut[i].Description+" "+strings.Join(projOut[i].Keywords, " "), jdKeywords)
			if projOut[i].Featured {
				si++
			}
			sj := scoreOverlap(projOut[j].Name+" "+projOut[j].Description+" "+strings.Join(projOut[j].Keywords, " "), jdKeywords)
			if projOut[j].Featured {
				sj++
			}
			return si > sj
		})
	}
	pub.Projects = projOut

	skillOut := make([]model.SkillGroup, 0, len(pub.Skills))
	for _, s := range pub.Skills {
		if !hidden[s.ID] {
			skillOut = append(skillOut, s)
		}
	}
	if variant.Overrides != nil && len(variant.Overrides.SkillOrder) > 0 {
		skillOut = orderByIDs(skillOut, variant.Overrides.SkillOrder, func(s model.SkillGroup) string { return s.ID })
	} else if len(jdKeywords) > 0 {
		sort.SliceStable(skillOut, func(i, j int) bool {
			return scoreOverlap(skillOut[i].Name+" "+strings.Join(skillOut[i].Keywords, " "), jdKeywords) >
				scoreOverlap(skillOut[j].Name+" "+strings.Join(skillOut[j].Keywords, " "), jdKeywords)
		})
	}
	pub.Skills = skillOut

	eduOut := make([]model.EducationEntry, 0, len(pub.Education))
	for _, e := range pub.Education {
		if !hidden[e.ID] {
			eduOut = append(eduOut, e)
		}
	}
	pub.Education = eduOut

	awardOut := make([]model.AwardEntry, 0, len(pub.Awards))
	for _, a := range pub.Awards {
		if !hidden[a.ID] {
			awardOut = append(awardOut, a)
		}
	}
	pub.Awards = awardOut

	return pub
}

func compileResumeAttempt(
	ctx context.Context,
	tmpDir, tmplPath string,
	r model.PublicPortfolio,
	d DensitySpec,
	runner TypstRunner,
) ([]byte, int, error) {
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	nonce := hex.EncodeToString(rnd[:])
	jsonPath := filepath.Join(tmpDir, "resume-"+nonce+".json")
	pdfPath := filepath.Join(tmpDir, "resume-"+nonce+".pdf")
	payload := struct {
		Resume  model.PublicPortfolio `json:"resume"`
		Density DensitySpec           `json:"density"`
	}{Resume: r, Density: d}
	raw, mErr := json.Marshal(payload)
	if mErr != nil {
		return nil, 0, mErr
	}
	if wErr := os.WriteFile(jsonPath, raw, 0o644); wErr != nil {
		return nil, 0, wErr
	}
	pdfBytes, cErr := runner.Compile(ctx, jsonPath, pdfPath, tmplPath)
	if cErr != nil {
		return nil, 0, cErr
	}
	return pdfBytes, CountPDFPages(pdfBytes), nil
}

func prepareTypstWorkspace() (string, string, error) {
	tmplBytes, err := templateFS.ReadFile("templates/resume.typ")
	if err != nil {
		return "", "", fmt.Errorf("read embedded resume.typ: %w", err)
	}
	tmpDir, err := os.MkdirTemp("", "bigboi-typst-*")
	if err != nil {
		return "", "", err
	}
	tmplPath := filepath.Join(tmpDir, "resume.typ")
	if err := os.WriteFile(tmplPath, tmplBytes, 0o644); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", err
	}
	return tmpDir, tmplPath, nil
}

func tryDensityLadderInDir(
	ctx context.Context,
	tmpDir, tmplPath string,
	resume model.PublicPortfolio,
	densityHint string,
	runner TypstRunner,
) (CompiledResult, error) {
	startIdx := startIndexForHint(densityHint)
	ladder := densityLadder[startIdx:]

	// Step 1: Try the most comfortable density in range.
	pdf0, pages0, err := compileResumeAttempt(ctx, tmpDir, tmplPath, resume, ladder[0], runner)
	if err != nil {
		return CompiledResult{}, err
	}
	if pages0 <= 1 {
		return CompiledResult{PDFBytes: pdf0, PageCount: 1, FittedResume: resume, Density: ladder[0]}, nil
	}

	// Step 2: Binary search density ladder for the most comfortable 1-page density.
	if len(ladder) > 1 {
		lo, hi := 1, len(ladder)-1
		bestIdx := -1
		var bestPDF []byte
		var tightestPDF []byte
		tightestPages := pages0
		for lo <= hi {
			mid := (lo + hi) / 2
			pdf, pages, cErr := compileResumeAttempt(ctx, tmpDir, tmplPath, resume, ladder[mid], runner)
			if cErr != nil {
				return CompiledResult{}, cErr
			}
			if mid == len(ladder)-1 {
				tightestPDF = pdf
				tightestPages = pages
			}
			if pages <= 1 {
				bestIdx = mid
				bestPDF = pdf
				hi = mid - 1
			} else {
				lo = mid + 1
			}
		}
		if bestIdx >= 0 {
			return CompiledResult{PDFBytes: bestPDF, PageCount: 1, FittedResume: resume, Density: ladder[bestIdx]}, nil
		}
		if tightestPDF != nil {
			return CompiledResult{PDFBytes: tightestPDF, PageCount: tightestPages, FittedResume: resume, Density: ladder[len(ladder)-1]}, nil
		}
	}

	return CompiledResult{PDFBytes: pdf0, PageCount: pages0, FittedResume: resume, Density: ladder[0]}, nil
}

// TryDensityLadder compiles resume across the Typst density ladder without content truncation.
func TryDensityLadder(
	ctx context.Context,
	resume model.PublicPortfolio,
	densityHint string,
	runner TypstRunner,
) (CompiledResult, error) {
	if runner == nil {
		runner = NewCLITypstRunner("")
	}
	tmpDir, tmplPath, err := prepareTypstWorkspace()
	if err != nil {
		return CompiledResult{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	return tryDensityLadderInDir(ctx, tmpDir, tmplPath, resume, densityHint, runner)
}

// PackSinglePageUSLetter compiles resume to a single US Letter PDF via iterative density search and trimming.
func PackSinglePageUSLetter(
	ctx context.Context,
	resume model.PublicPortfolio,
	densityHint string,
	runner TypstRunner,
) (CompiledResult, error) {
	if runner == nil {
		runner = NewCLITypstRunner("")
	}
	tmpDir, tmplPath, err := prepareTypstWorkspace()
	if err != nil {
		return CompiledResult{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	ladderRes, err := tryDensityLadderInDir(ctx, tmpDir, tmplPath, resume, densityHint, runner)
	if err != nil {
		return CompiledResult{}, err
	}
	if ladderRes.PageCount <= 1 {
		return ladderRes, nil
	}

	// Step 3: At tightest density, progressively trim lowest-priority bullets/entries until 1 page.
	tightest := ladderRes.Density
	current := clonePublicPortfolio(resume)
	lastPDF := ladderRes.PDFBytes
	lastPages := ladderRes.PageCount
	for range 64 {
		next, changed := trimResumeOneStep(current)
		if !changed {
			break
		}
		current = next
		pdf, pages, cErr := compileResumeAttempt(ctx, tmpDir, tmplPath, current, tightest, runner)
		if cErr != nil {
			return CompiledResult{}, cErr
		}
		lastPDF = pdf
		lastPages = pages
		if pages <= 1 {
			return CompiledResult{PDFBytes: pdf, PageCount: 1, FittedResume: current, Density: tightest}, nil
		}
	}

	return CompiledResult{PDFBytes: lastPDF, PageCount: lastPages, FittedResume: current, Density: tightest}, nil
}

func trimResumeOneStep(r model.PublicPortfolio) (model.PublicPortfolio, bool) {
	if trimLongestHighlight(&r.Work, 2) {
		return r, true
	}
	if trimLongestProjectHighlight(&r.Projects, 0) {
		return r, true
	}
	if len(r.Awards) > 0 {
		r.Awards = copyNonNilSlice(r.Awards[:len(r.Awards)-1])
		return r, true
	}
	if len(r.Custom.Affiliations) > 0 {
		r.Custom.Affiliations = copyNonNilSlice(r.Custom.Affiliations[:len(r.Custom.Affiliations)-1])
		return r, true
	}
	if len(r.Projects) > 1 {
		r.Projects = copyNonNilSlice(r.Projects[:len(r.Projects)-1])
		return r, true
	}
	if len(r.Basic.Summary) > 0 {
		r.Basic.Summary = ""
		return r, true
	}
	if trimLongestHighlight(&r.Work, 1) {
		return r, true
	}
	if len(r.Projects) > 0 {
		r.Projects = copyNonNilSlice(r.Projects[:len(r.Projects)-1])
		return r, true
	}
	if len(r.Work) > 1 {
		r.Work = copyNonNilSlice(r.Work[:len(r.Work)-1])
		return r, true
	}
	if len(r.Skills) > 1 {
		r.Skills = copyNonNilSlice(r.Skills[:len(r.Skills)-1])
		return r, true
	}
	return r, false
}

func copyNonNilSlice[T any](in []T) []T {
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func trimLongestHighlight(work *[]model.PublicWorkEntry, minKeep int) bool {
	maxIdx := -1
	maxLen := minKeep
	for i, w := range *work {
		if len(w.Highlights) > maxLen {
			maxLen = len(w.Highlights)
			maxIdx = i
		}
	}
	if maxIdx < 0 {
		return false
	}
	workCopy := copyNonNilSlice(*work)
	h := workCopy[maxIdx].Highlights
	workCopy[maxIdx].Highlights = copyNonNilSlice(h[:len(h)-1])
	*work = workCopy
	return true
}

func trimLongestProjectHighlight(projects *[]model.PublicProjectEntry, minKeep int) bool {
	maxIdx := -1
	maxLen := minKeep
	for i, p := range *projects {
		if len(p.Highlights) > maxLen {
			maxLen = len(p.Highlights)
			maxIdx = i
		}
	}
	if maxIdx < 0 {
		return false
	}
	projCopy := copyNonNilSlice(*projects)
	h := projCopy[maxIdx].Highlights
	projCopy[maxIdx].Highlights = copyNonNilSlice(h[:len(h)-1])
	*projects = projCopy
	return true
}

func clonePublicPortfolio(in model.PublicPortfolio) model.PublicPortfolio {
	out := in
	out.Work = copyNonNilSlice(in.Work)
	for i := range out.Work {
		out.Work[i].Highlights = copyNonNilSlice(in.Work[i].Highlights)
	}
	out.Projects = copyNonNilSlice(in.Projects)
	for i := range out.Projects {
		out.Projects[i].Highlights = copyNonNilSlice(in.Projects[i].Highlights)
	}
	out.Skills = copyNonNilSlice(in.Skills)
	out.Awards = copyNonNilSlice(in.Awards)
	out.Education = copyNonNilSlice(in.Education)
	out.Custom.Affiliations = copyNonNilSlice(in.Custom.Affiliations)
	return out
}

// RenderResumeHTML generates print-ready US Letter HTML matching the Typst layout.
func RenderResumeHTML(resume model.PublicPortfolio) string {
	var profiles []string
	for _, p := range resume.Basic.Profiles {
		profiles = append(profiles, fmt.Sprintf(`<a href="%s">%s: %s</a>`, html.EscapeString(p.URL), html.EscapeString(p.Network), html.EscapeString(p.Username)))
	}

	var workBuf strings.Builder
	for _, w := range resume.Work {
		var bullets strings.Builder
		for _, h := range w.Highlights {
			bullets.WriteString("<li>" + html.EscapeString(h) + "</li>")
		}
		summaryHTML := ""
		if w.Summary != "" {
			summaryHTML = `<p class="summary">` + html.EscapeString(w.Summary) + `</p>`
		}
		fmt.Fprintf(&workBuf, `<article class="entry"><div class="row"><strong>%s</strong> — %s<span>%s – %s</span></div>%s<ul>%s</ul></article>`,
			html.EscapeString(w.Position), html.EscapeString(w.Company), html.EscapeString(w.StartDate), html.EscapeString(w.EndDate), summaryHTML, bullets.String())
	}

	var projBuf strings.Builder
	for _, p := range resume.Projects {
		var bullets strings.Builder
		for _, h := range p.Highlights {
			bullets.WriteString("<li>" + html.EscapeString(h) + "</li>")
		}
		fmt.Fprintf(&projBuf, `<article class="entry"><div class="row"><strong>%s</strong><span>%s – %s</span></div><p>%s</p><ul>%s</ul></article>`,
			html.EscapeString(p.Name), html.EscapeString(p.StartDate), html.EscapeString(p.EndDate), html.EscapeString(p.Description), bullets.String())
	}

	var skillBuf strings.Builder
	for _, s := range resume.Skills {
		fmt.Fprintf(&skillBuf, `<div><strong>%s:</strong> %s</div>`, html.EscapeString(s.Name), html.EscapeString(strings.Join(s.Keywords, ", ")))
	}

	var eduBuf strings.Builder
	for _, e := range resume.Education {
		fmt.Fprintf(&eduBuf, `<div class="row"><span><strong>%s in %s</strong> — %s (GPA: %s)</span><span>%s – %s</span></div>`,
			html.EscapeString(e.StudyType), html.EscapeString(e.Area), html.EscapeString(e.Institution), html.EscapeString(e.GPA), html.EscapeString(e.StartDate), html.EscapeString(e.EndDate))
	}

	summarySection := ""
	if resume.Basic.Summary != "" {
		summarySection = `<section><h2>Summary</h2><p>` + html.EscapeString(resume.Basic.Summary) + `</p></section>`
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<title>%s — US Letter Resume</title>
<style>
  @page { size: letter; margin: 0.45in; }
  body { font-family: system-ui, -apple-system, sans-serif; font-size: 10pt; color: #0f172a; max-width: 8.5in; margin: 0 auto; padding: 0.45in; }
  header { text-align: center; margin-bottom: 10px; }
  h1 { margin: 0; font-size: 17pt; }
  h2 { font-size: 10pt; text-transform: uppercase; letter-spacing: 0.05em; border-bottom: 1px solid #cbd5e1; margin: 10px 0 5px; padding-bottom: 2px; }
  .row { display: flex; justify-content: space-between; gap: 8px; }
  .summary { margin: 2px 0; color: #475569; font-style: italic; font-size: 9pt; }
  ul { margin: 3px 0 5px 18px; padding: 0; }
  li { margin: 2px 0; }
</style>
</head>
<body>
  <header>
    <h1>%s</h1>
    <div>%s</div>
    <div>%s, %s · %s · %s</div>
  </header>
  %s
  <section><h2>Experience</h2>%s</section>
  <section><h2>Projects</h2>%s</section>
  <section><h2>Skills</h2>%s</section>
  <section><h2>Education</h2>%s</section>
</body>
</html>`,
		html.EscapeString(resume.Basic.Name),
		html.EscapeString(resume.Basic.Name),
		html.EscapeString(resume.Basic.Label),
		html.EscapeString(resume.Basic.Location.City),
		html.EscapeString(resume.Basic.Location.Region),
		html.EscapeString(resume.Basic.Email),
		strings.Join(profiles, " · "),
		summarySection,
		workBuf.String(),
		projBuf.String(),
		skillBuf.String(),
		eduBuf.String(),
	)
}

func extractKeywords(text string) map[string]bool {
	stop := map[string]bool{
		"with": true, "that": true, "this": true, "from": true, "have": true,
		"will": true, "your": true, "about": true, "into": true, "their": true,
		"using": true, "work": true, "team": true, "years": true, "experience": true,
	}
	out := make(map[string]bool)
	for _, tok := range nonWordRe.Split(strings.ToLower(text), -1) {
		if len(tok) >= 3 && !stop[tok] {
			out[tok] = true
		}
	}
	return out
}

func scoreOverlap(text string, jd map[string]bool) int {
	if len(jd) == 0 {
		return 0
	}
	score := 0
	for tok := range extractKeywords(text) {
		if jd[tok] {
			score++
		}
	}
	return score
}

func rankStringsByKeywords(items []string, prefix string, jd map[string]bool, limit int) []string {
	type ranked struct {
		val   string
		idx   int
		score int
	}
	list := make([]ranked, len(items))
	for i, it := range items {
		list[i] = ranked{val: it, idx: i, score: scoreOverlap(prefix+" "+it, jd)}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].idx < list[j].idx
	})
	n := min(len(list), limit)
	out := make([]string, n)
	for i := range n {
		out[i] = list[i].val
	}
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
