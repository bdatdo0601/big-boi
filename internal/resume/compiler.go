// Package resume implements two-layer US Letter resume building:
// Layer 1 compiles a canonical ResumeDocument into a deterministic PDF/SVG with exact layout telemetry;
// Layer 2 populates and tailors ResumeDocument instances from MasterPortfolio or an AI assistant.
package resume

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/model"
)

//go:embed templates/resume.typ templates/fonts/*.ttf
var templateFS embed.FS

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
	fontEntries, err := fs.ReadDir(templateFS, "templates/fonts")
	if err == nil && len(fontEntries) > 0 {
		fontsDir := filepath.Join(tmpDir, "fonts")
		if mkErr := os.MkdirAll(fontsDir, 0o755); mkErr != nil {
			_ = os.RemoveAll(tmpDir)
			return "", "", mkErr
		}
		for _, entry := range fontEntries {
			if entry.IsDir() {
				continue
			}
			fontBytes, rErr := templateFS.ReadFile(filepath.ToSlash(filepath.Join("templates/fonts", entry.Name())))
			if rErr != nil {
				_ = os.RemoveAll(tmpDir)
				return "", "", rErr
			}
			if wErr := os.WriteFile(filepath.Join(fontsDir, entry.Name()), fontBytes, 0o644); wErr != nil {
				_ = os.RemoveAll(tmpDir)
				return "", "", wErr
			}
		}
	}
	return tmpDir, tmplPath, nil
}

// TemplateVersion versions the Typst layout for content-addressed caching.
const TemplateVersion = "v3.typst.2"

// DensitySpec controls Typst typography and whitespace parameters for compact US Letter output.
type DensitySpec struct {
	Name       string  `json:"name"`
	FontSize   float64 `json:"font_size"`
	Leading    float64 `json:"leading"`
	SectionGap float64 `json:"section_gap"`
	EntryGap   float64 `json:"entry_gap"`
	MarginX    float64 `json:"margin_x"`
	MarginY    float64 `json:"margin_y"`
}

// LayoutMarker captures one `<resume-metric>` metadata node returned by `typst eval`.
type LayoutMarker struct {
	Kind      string  `json:"kind"`
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Pages     int     `json:"pages"`
	Page      int     `json:"page"`
	YPt       float64 `json:"y_pt"`
	PageHPt   float64 `json:"page_h_pt"`
	MarginYPt float64 `json:"margin_y_pt"`
}

// CompileOptions configures Layer 1 compilation outputs.
type CompileOptions struct {
	IncludeSVG bool
}

// CompileResult holds the compiled PDF, optional SVG preview pages, and exact page-fit telemetry.
type CompileResult struct {
	PDFBytes       []byte
	SVGPages       [][]byte
	PageCount      int
	FitsOnePage    bool
	FillPercent    float64
	OverflowPt     float64
	Density        DensitySpec
	SectionHeights []model.ResumeSectionMetric
	DocumentHash   string
}

// TypstRunner compiles a Typst template with a JSON input path to a PDF file.
type TypstRunner interface {
	Compile(ctx context.Context, inputJSONPath, outputPDFPath, templatePath string) ([]byte, error)
}

// TypstQueryRunner optionally evaluates `<resume-metric>` telemetry from a Typst template.
type TypstQueryRunner interface {
	QueryMetrics(ctx context.Context, inputJSONPath, templatePath string) ([]LayoutMarker, error)
}

// TypstSVGRunner optionally compiles per-page SVG previews from a Typst template.
type TypstSVGRunner interface {
	CompileSVG(ctx context.Context, inputJSONPath, outputDir, templatePath string) ([][]byte, error)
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

func resolveTypstDataArg(inputJSONPath, templatePath string) string {
	if filepath.Dir(inputJSONPath) == filepath.Dir(templatePath) {
		return filepath.Base(inputJSONPath)
	}
	return inputJSONPath
}

func resolveTypstFontArgs(templatePath string) []string {
	fontsDir := filepath.Join(filepath.Dir(templatePath), "fonts")
	if info, err := os.Stat(fontsDir); err == nil && info.IsDir() {
		return []string{"--font-path", fontsDir}
	}
	return nil
}

// Compile executes `typst compile` on templatePath with `--input data=<inputJSONPath>`.
func (r *CLITypstRunner) Compile(ctx context.Context, inputJSONPath, outputPDFPath, templatePath string) ([]byte, error) {
	relOrName := resolveTypstDataArg(inputJSONPath, templatePath)
	bin := ResolveTypstBin(r.Bin)
	args := []string{"compile"}
	args = append(args, resolveTypstFontArgs(templatePath)...)
	args = append(args, "--input", "data="+relOrName, templatePath, outputPDFPath)
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("typst compile: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return os.ReadFile(outputPDFPath)
}

// QueryMetrics runs `typst eval` (falling back to `typst query` on older Typst binaries)
// to inspect `<resume-metric>` layout markers.
func (r *CLITypstRunner) QueryMetrics(ctx context.Context, inputJSONPath, templatePath string) ([]LayoutMarker, error) {
	relOrName := resolveTypstDataArg(inputJSONPath, templatePath)
	bin := ResolveTypstBin(r.Bin)
	fontArgs := resolveTypstFontArgs(templatePath)

	evalArgs := make([]string, 0, len(fontArgs)+6)
	evalArgs = append(evalArgs, "eval")
	evalArgs = append(evalArgs, fontArgs...)
	evalArgs = append(evalArgs, "--input", "data="+relOrName, "--in", templatePath, "query(<resume-metric>).map(it => it.value)")
	evalCmd := exec.CommandContext(ctx, bin, evalArgs...)
	var evalOut, evalErr bytes.Buffer
	evalCmd.Stdout = &evalOut
	evalCmd.Stderr = &evalErr
	if err := evalCmd.Run(); err == nil {
		var markers []LayoutMarker
		if decErr := json.Unmarshal(evalOut.Bytes(), &markers); decErr == nil {
			return markers, nil
		} else {
			evalErr.WriteString(" (decode: " + decErr.Error() + ")")
		}
	} else {
		evalErr.WriteString(" (" + err.Error() + ")")
	}

	queryArgs := make([]string, 0, len(fontArgs)+7)
	queryArgs = append(queryArgs, "query")
	queryArgs = append(queryArgs, fontArgs...)
	queryArgs = append(queryArgs, "--input", "data="+relOrName, "--field", "value", templatePath, "<resume-metric>")
	queryCmd := exec.CommandContext(ctx, bin, queryArgs...)
	var queryOut, queryErr bytes.Buffer
	queryCmd.Stdout = &queryOut
	queryCmd.Stderr = &queryErr
	if err := queryCmd.Run(); err != nil {
		return nil, fmt.Errorf("typst metrics failed: eval=[%s], query=[%w (%s)]", strings.TrimSpace(evalErr.String()), err, strings.TrimSpace(queryErr.String()))
	}
	var markers []LayoutMarker
	if err := json.Unmarshal(queryOut.Bytes(), &markers); err != nil {
		return nil, fmt.Errorf("decode typst query metrics: %w", err)
	}
	return markers, nil
}

// CompileSVG renders per-page SVG files for exact preview in Studio.
func (r *CLITypstRunner) CompileSVG(ctx context.Context, inputJSONPath, outputDir, templatePath string) ([][]byte, error) {
	relOrName := resolveTypstDataArg(inputJSONPath, templatePath)
	bin := ResolveTypstBin(r.Bin)
	pattern := filepath.Join(outputDir, "page-{p}.svg")
	args := []string{"compile", "--format", "svg"}
	args = append(args, resolveTypstFontArgs(templatePath)...)
	args = append(args, "--input", "data="+relOrName, templatePath, pattern)
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("typst compile svg: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	matches, err := filepath.Glob(filepath.Join(outputDir, "page-*.svg"))
	if err != nil {
		return nil, err
	}
	sort.Slice(matches, func(i, j int) bool {
		return extractPageNum(matches[i]) < extractPageNum(matches[j])
	})
	pages := make([][]byte, 0, len(matches))
	for _, p := range matches {
		b, rErr := os.ReadFile(p)
		if rErr != nil {
			return nil, rErr
		}
		pages = append(pages, b)
	}
	return pages, nil
}

func extractPageNum(path string) int {
	base := strings.TrimSuffix(filepath.Base(path), ".svg")
	base = strings.TrimPrefix(base, "page-")
	n, _ := strconv.Atoi(base)
	return n
}

var (
	pdfPageLeafRe   = regexp.MustCompile(`/Type\s*/Page\b`)
	pdfPagesCountRe = regexp.MustCompile(`/Type\s*/Pages\b[^>]{0,256}?/Count\s+(\d+)`)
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

// densityLadder defines the clean v1-inspired compact typography progression (never deletes content).
var densityLadder = []DensitySpec{
	{Name: "comfortable", FontSize: 9.8, Leading: 0.45, SectionGap: 4.5, EntryGap: 2.5, MarginX: 0.38, MarginY: 0.34},
	{Name: "balanced", FontSize: 9.4, Leading: 0.42, SectionGap: 3.5, EntryGap: 2.0, MarginX: 0.32, MarginY: 0.28},
	{Name: "compact", FontSize: 9.0, Leading: 0.38, SectionGap: 2.8, EntryGap: 1.5, MarginX: 0.26, MarginY: 0.23},
	{Name: "tight", FontSize: 8.5, Leading: 0.35, SectionGap: 2.2, EntryGap: 1.2, MarginX: 0.22, MarginY: 0.20},
}

func densityIndexForName(name string, defaultIdx int) int {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "comfortable":
		return 0
	case "balanced":
		return 1
	case "compact":
		return 2
	case "tight":
		return 3
	default:
		return defaultIdx
	}
}

// HashDocument computes a deterministic SHA-256 hash of TemplateVersion and normalized ResumeDocument.
func HashDocument(doc model.ResumeDocument) string {
	norm := model.NormalizeDocument(doc)
	raw, _ := json.Marshal(norm)
	sum := sha256.Sum256([]byte(TemplateVersion + "|" + string(raw)))
	return hex.EncodeToString(sum[:])
}

// CompileDocument deterministically compiles doc to a US Letter PDF without mutating content.
func CompileDocument(ctx context.Context, doc model.ResumeDocument, runner TypstRunner) (CompileResult, error) {
	return CompileDocumentWithOptions(ctx, doc, CompileOptions{}, runner)
}

// CompileDocumentWithOptions compiles doc to PDF (and optional SVGs) with layout telemetry.
func CompileDocumentWithOptions(
	ctx context.Context,
	doc model.ResumeDocument,
	opts CompileOptions,
	runner TypstRunner,
) (CompileResult, error) {
	if runner == nil {
		runner = NewCLITypstRunner("")
	}
	norm := model.NormalizeDocument(doc)
	docHash := HashDocument(norm)

	tmpDir, tmplPath, err := prepareTypstWorkspace()
	if err != nil {
		return CompileResult{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if norm.Layout.FitMode == "strict" {
		idx := densityIndexForName(norm.Layout.Density, 1) // default "balanced"
		return compileAttemptWithTelemetry(ctx, tmpDir, tmplPath, norm, densityLadder[idx], docHash, opts.IncludeSVG, runner)
	}

	// auto_density: search only the readable typography/spacing ladder, never dropping content.
	startIdx := densityIndexForName(norm.Layout.Density, 0) // default "comfortable"
	ladder := densityLadder[startIdx:]

	first, err := compileAttemptWithTelemetry(ctx, tmpDir, tmplPath, norm, ladder[0], docHash, false, runner)
	if err != nil {
		return CompileResult{}, err
	}
	if first.FitsOnePage {
		if opts.IncludeSVG {
			if err := attachSVG(ctx, tmpDir, tmplPath, norm, ladder[0], &first, runner); err != nil {
				return CompileResult{}, err
			}
		}
		return first, nil
	}

	if len(ladder) > 1 {
		lo, hi := 1, len(ladder)-1
		bestIdx := -1
		var bestRes CompileResult
		var tightestRes CompileResult
		hasTightest := false

		for lo <= hi {
			mid := (lo + hi) / 2
			res, cErr := compileAttemptWithTelemetry(ctx, tmpDir, tmplPath, norm, ladder[mid], docHash, false, runner)
			if cErr != nil {
				return CompileResult{}, cErr
			}
			if mid == len(ladder)-1 {
				tightestRes = res
				hasTightest = true
			}
			if res.FitsOnePage {
				bestIdx = mid
				bestRes = res
				hi = mid - 1
			} else {
				lo = mid + 1
			}
		}

		if bestIdx >= 0 {
			if opts.IncludeSVG {
				if err := attachSVG(ctx, tmpDir, tmplPath, norm, ladder[bestIdx], &bestRes, runner); err != nil {
					return CompileResult{}, err
				}
			}
			return bestRes, nil
		}
		if hasTightest {
			if opts.IncludeSVG {
				if err := attachSVG(ctx, tmpDir, tmplPath, norm, ladder[len(ladder)-1], &tightestRes, runner); err != nil {
					return CompileResult{}, err
				}
			}
			return tightestRes, nil
		}
	}

	if opts.IncludeSVG {
		if err := attachSVG(ctx, tmpDir, tmplPath, norm, ladder[0], &first, runner); err != nil {
			return CompileResult{}, err
		}
	}
	return first, nil
}

func writeTypstPayload(tmpDir string, doc model.ResumeDocument, d DensitySpec) (string, string, error) {
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	nonce := hex.EncodeToString(rnd[:])
	jsonPath := filepath.Join(tmpDir, "resume-"+nonce+".json")
	pdfPath := filepath.Join(tmpDir, "resume-"+nonce+".pdf")
	payload := struct {
		Doc     model.ResumeDocument `json:"doc"`
		Density DensitySpec          `json:"density"`
	}{Doc: doc, Density: d}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(jsonPath, raw, 0o644); err != nil {
		return "", "", err
	}
	return jsonPath, pdfPath, nil
}

func compileAttemptWithTelemetry(
	ctx context.Context,
	tmpDir, tmplPath string,
	doc model.ResumeDocument,
	d DensitySpec,
	docHash string,
	includeSVG bool,
	runner TypstRunner,
) (CompileResult, error) {
	jsonPath, pdfPath, err := writeTypstPayload(tmpDir, doc, d)
	if err != nil {
		return CompileResult{}, err
	}
	pdfBytes, err := runner.Compile(ctx, jsonPath, pdfPath, tmplPath)
	if err != nil {
		return CompileResult{}, err
	}

	res := CompileResult{
		PDFBytes:     pdfBytes,
		PageCount:    CountPDFPages(pdfBytes),
		Density:      d,
		DocumentHash: docHash,
	}
	res.FitsOnePage = res.PageCount <= 1

	if qr, ok := runner.(TypstQueryRunner); ok {
		if markers, qErr := qr.QueryMetrics(ctx, jsonPath, tmplPath); qErr == nil && len(markers) > 0 {
			applyLayoutMarkers(&res, markers, d)
		}
	}
	if includeSVG {
		if err := attachSVGForJSON(ctx, tmpDir, tmplPath, jsonPath, &res, runner); err != nil {
			return CompileResult{}, err
		}
	}
	return res, nil
}

func attachSVG(
	ctx context.Context,
	tmpDir, tmplPath string,
	doc model.ResumeDocument,
	d DensitySpec,
	res *CompileResult,
	runner TypstRunner,
) error {
	if _, ok := runner.(TypstSVGRunner); !ok {
		return nil
	}
	jsonPath, _, err := writeTypstPayload(tmpDir, doc, d)
	if err != nil {
		return err
	}
	return attachSVGForJSON(ctx, tmpDir, tmplPath, jsonPath, res, runner)
}

func attachSVGForJSON(
	ctx context.Context,
	tmpDir, tmplPath, jsonPath string,
	res *CompileResult,
	runner TypstRunner,
) error {
	sr, ok := runner.(TypstSVGRunner)
	if !ok {
		return nil
	}
	svgDir, err := os.MkdirTemp(tmpDir, "svg-*")
	if err != nil {
		return err
	}
	pages, err := sr.CompileSVG(ctx, jsonPath, svgDir, tmplPath)
	if err != nil {
		return err
	}
	res.SVGPages = pages
	return nil
}

func applyLayoutMarkers(res *CompileResult, markers []LayoutMarker, d DensitySpec) {
	var docEnd *LayoutMarker
	starts := make(map[string]LayoutMarker)
	order := make([]string, 0, len(markers))
	var metrics []model.ResumeSectionMetric

	for i := range markers {
		m := markers[i]
		switch m.Kind {
		case "doc_end":
			cp := m
			docEnd = &cp
		case "section_start":
			starts[m.ID] = m
			order = append(order, m.ID)
		}
	}

	pageH := 792.0
	marginY := d.MarginY * 72.0
	if docEnd != nil {
		if docEnd.PageHPt > 0 {
			pageH = docEnd.PageHPt
		}
		if docEnd.MarginYPt > 0 {
			marginY = docEnd.MarginYPt
		}
		if docEnd.Pages > 0 {
			res.PageCount = docEnd.Pages
		}
	}
	usableH := pageH - 2*marginY
	if usableH <= 0 {
		usableH = 792.0 - 40.0
	}

	contentY := func(page int, yPt float64) float64 {
		if page < 1 {
			page = 1
		}
		return float64(page-1)*usableH + math.Max(0, yPt-marginY)
	}

	ends := make(map[string]LayoutMarker)
	for _, m := range markers {
		if m.Kind == "section_end" {
			ends[m.ID] = m
		}
	}

	for _, id := range order {
		st, okS := starts[id]
		en, okE := ends[id]
		if !okS || !okE {
			continue
		}
		h := math.Max(0, contentY(en.Page, en.YPt)-contentY(st.Page, st.YPt))
		metrics = append(metrics, model.ResumeSectionMetric{
			ID:        st.ID,
			Title:     st.Title,
			HeightPt:  round1(h),
			StartPage: max(1, st.Page),
			EndPage:   max(1, en.Page),
		})
	}
	res.SectionHeights = metrics

	if docEnd != nil {
		usedH := contentY(docEnd.Page, docEnd.YPt)
		fill := (usedH / usableH) * 100.0
		if fill < 0 {
			fill = 0
		}
		if fill > 999 {
			fill = 999
		}
		res.FillPercent = round1(fill)
		if res.PageCount > 1 {
			res.OverflowPt = round1(math.Max(1, usedH-usableH))
		} else {
			res.OverflowPt = 0
		}
	}
	res.FitsOnePage = res.PageCount <= 1
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

// RenderDocumentHTML generates print-ready US Letter HTML matching the compact v1 Typst layout.
func RenderDocumentHTML(doc model.ResumeDocument) string {
	norm := model.NormalizeDocument(doc)
	var contacts []string
	if norm.Header.Email != "" {
		if safeMail := sanitizeResumeHref("mailto:" + norm.Header.Email); safeMail != "" {
			contacts = append(contacts, fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(safeMail), html.EscapeString(norm.Header.Email)))
		} else {
			contacts = append(contacts, html.EscapeString(norm.Header.Email))
		}
	}
	for _, link := range norm.Header.Links {
		if link.Label == "" {
			continue
		}
		if link.Kind == "email" && link.Label == norm.Header.Email {
			continue
		}
		if link.Kind == "phone" && link.Label == norm.Header.Phone {
			continue
		}
		if link.Kind == "location" && link.Label == norm.Header.Location {
			continue
		}
		if safeURL := sanitizeResumeHref(link.URL); safeURL != "" {
			contacts = append(contacts, fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(safeURL), html.EscapeString(link.Label)))
		} else {
			contacts = append(contacts, html.EscapeString(link.Label))
		}
	}
	if norm.Header.Phone != "" {
		contacts = append(contacts, html.EscapeString(norm.Header.Phone))
	}
	if norm.Header.Location != "" {
		contacts = append(contacts, html.EscapeString(norm.Header.Location))
	}

	var sectionsBuf strings.Builder
	for _, sec := range norm.Sections {
		if !sec.Visible {
			continue
		}
		var body strings.Builder
		switch sec.Kind {
		case "text":
			if strings.TrimSpace(sec.Body) == "" {
				continue
			}
			body.WriteString("<p>" + html.EscapeString(sec.Body) + "</p>")
		case "key_value":
			if len(sec.KeyValues) == 0 {
				continue
			}
			body.WriteString(`<table><tbody>`)
			for _, kv := range sec.KeyValues {
				fmt.Fprintf(&body, `<tr><th>%s:</th><td>%s</td></tr>`, html.EscapeString(kv.Label), html.EscapeString(strings.Join(kv.Values, ", ")))
			}
			body.WriteString(`</tbody></table>`)
		case "entries":
			if len(sec.Entries) == 0 {
				continue
			}
			for _, ent := range sec.Entries {
				left := "<strong>" + html.EscapeString(ent.Title) + "</strong>"
				if ent.Subtitle != "" {
					left += " | " + html.EscapeString(ent.Subtitle)
				}
				if ent.Location != "" {
					left += " | " + html.EscapeString(ent.Location)
				}
				fmt.Fprintf(&body, `<article class="entry"><div class="row"><span>%s</span><span class="date">%s</span></div>`, left, html.EscapeString(ent.DateRange))
				if ent.Summary != "" {
					body.WriteString(`<p>` + html.EscapeString(ent.Summary) + `</p>`)
				}
				if len(ent.Bullets) > 0 {
					body.WriteString("<ul>")
					for _, b := range ent.Bullets {
						body.WriteString("<li>" + html.EscapeString(b) + "</li>")
					}
					body.WriteString("</ul>")
				}
				body.WriteString("</article>")
			}
		case "education":
			if len(sec.Education) == 0 {
				continue
			}
			for _, ed := range sec.Education {
				deg := ed.Area
				if ed.StudyType != "" && ed.Area != "" {
					deg = ed.StudyType + ": " + ed.Area
				} else if ed.StudyType != "" {
					deg = ed.StudyType
				}
				fmt.Fprintf(&body, `<article class="entry"><div class="row"><span><strong>%s</strong> | %s</span><span class="date">%s</span></div>`,
					html.EscapeString(deg), html.EscapeString(ed.Institution), html.EscapeString(ed.DateRange))
				if len(ed.Minors) > 0 || ed.GPA != "" {
					minors := ""
					if len(ed.Minors) > 0 {
						minors = "Minors: " + strings.Join(ed.Minors, " & ")
					}
					gpa := ""
					if ed.GPA != "" {
						gpa = "GPA: " + ed.GPA
					}
					fmt.Fprintf(&body, `<div class="row meta"><span>%s</span><span>%s</span></div>`, html.EscapeString(minors), html.EscapeString(gpa))
				}
				if len(ed.Courses) > 0 {
					fmt.Fprintf(&body, `<p><strong>Coursework:</strong> %s</p>`, html.EscapeString(strings.Join(ed.Courses, ", ")))
				}
				body.WriteString("</article>")
			}
		case "compact_list":
			if len(sec.CompactItems) == 0 {
				continue
			}
			for _, item := range sec.CompactItems {
				left := "<strong>" + html.EscapeString(item.Title) + "</strong>"
				if item.Entity != "" {
					left += " | " + html.EscapeString(item.Entity)
				}
				var right []string
				if item.Detail != "" {
					right = append(right, html.EscapeString(item.Detail))
				}
				if item.Date != "" {
					right = append(right, `<span class="date">`+html.EscapeString(item.Date)+`</span>`)
				}
				fmt.Fprintf(&body, `<div class="row"><span>%s</span><span>%s</span></div>`, left, strings.Join(right, " | "))
			}
		default:
			continue
		}
		fmt.Fprintf(&sectionsBuf, `<section><h2>%s</h2>%s</section>`, html.EscapeString(strings.ToUpper(sec.Title)), body.String())
	}

	labelHTML := ""
	if norm.Header.Label != "" {
		labelHTML = `<div class="subtitle">` + html.EscapeString(norm.Header.Label) + `</div>`
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<title>%s — US Letter Resume</title>
<style>
  @page { size: letter portrait; margin: 0.3in; }
  body { font-family: "Lato", "Helvetica Neue", Arial, sans-serif; font-size: 9.4pt; line-height: 1.25; color: #000; background: #fff; max-width: 8.5in; margin: 0 auto; padding: 0.3in; }
  a { color: #000; text-decoration: none; }
  header { text-align: center; margin-bottom: 4px; }
  h1 { margin: 0; font-size: 16.5pt; font-weight: 800; letter-spacing: 0.01em; }
  .subtitle { font-size: 9.5pt; margin-top: 1px; }
  .contacts { font-size: 8.6pt; margin-top: 2px; }
  h2 { font-size: 9.8pt; font-weight: 700; text-align: center; border-bottom: 1.5px solid #000; margin: 6px 0 3px; padding-bottom: 1px; letter-spacing: 0.03em; }
  table { width: 100%%; border-collapse: collapse; font-size: 9pt; }
  th { width: 20%%; text-align: left; vertical-align: top; padding-right: 6px; white-space: nowrap; }
  td { width: 80%%; vertical-align: top; }
  .entry { margin-bottom: 3px; }
  .row { display: flex; justify-content: space-between; align-items: baseline; gap: 8px; }
  .date, .meta { font-style: italic; font-size: 8.8pt; white-space: nowrap; }
  .meta { white-space: normal; }
  p { margin: 1px 0; font-size: 9pt; }
  ul { margin: 1px 0 2px 15px; padding: 0; }
  li { margin: 1px 0; font-size: 9pt; }
</style>
</head>
<body>
  <header>
    <h1>%s</h1>
    %s
    <div class="contacts">%s</div>
  </header>
  %s
</body>
</html>`,
		html.EscapeString(norm.Header.Name),
		html.EscapeString(strings.ToUpper(norm.Header.Name)),
		labelHTML,
		strings.Join(contacts, " | "),
		sectionsBuf.String(),
	)
}

func sanitizeResumeHref(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if strings.TrimSpace(u.Host) == "" {
			return ""
		}
		return u.String()
	case "mailto":
		if strings.TrimSpace(u.Opaque) == "" && strings.TrimSpace(u.Path) == "" {
			return ""
		}
		return u.String()
	default:
		return ""
	}
}
