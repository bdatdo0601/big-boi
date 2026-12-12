package server

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func registerResumeRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/resumes", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		mp, _, _ := d.cfg.Repo.GetPortfolio(r.Context())
		variants, err := d.cfg.Repo.ListResumeVariants(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.StudioResumeVersion, 0, len(variants))
		for _, rv := range variants {
			doc := resume.DocumentFromVariant(mp, rv)
			out = append(out, rv.ToStudioResumeVersion(doc))
		}
		writeJSON(w, http.StatusOK, map[string]any{"resumes": out})
	}))

	mux.HandleFunc("POST /api/resumes", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name            string                `json:"name"`
			TargetCompany   string                `json:"targetCompany"`
			RoleTitle       string                `json:"roleTitle"`
			Visibility      string                `json:"visibility"`
			IsPublicDefault bool                  `json:"isPublicDefault"`
			Document        *model.ResumeDocument `json:"document"`
			SectionOrder    []string              `json:"sectionOrder"`
			IncludePhone    bool                  `json:"includePhone"`
			IncludeSummary  bool                  `json:"includeSummary"`
			IncludePrivate  bool                  `json:"includePrivate"`
			Density         string                `json:"density"`
			FitMode         string                `json:"fitMode"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		mp, baseHash, err := d.cfg.Repo.GetPortfolio(r.Context())
		if err != nil || mp == nil {
			if in.Document == nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Initialize master portfolio or provide a document"})
				return
			}
		}

		nowISO := time.Now().UTC().Format(time.RFC3339)
		id := "rv-" + randHex(6)
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = strings.TrimSpace(in.TargetCompany + " " + in.RoleTitle)
		}
		if name == "" {
			name = "Resume " + id
		}
		vis := normalizeResumeVisibility(in.Visibility, in.IsPublicDefault)
		isPublic := vis == "public" || in.IsPublicDefault

		var doc model.ResumeDocument
		if in.Document != nil {
			doc = model.NormalizeDocument(*in.Document)
		} else {
			doc = resume.PopulateFromPortfolio(*mp, resume.PopulateOptions{
				IncludePhone:   in.IncludePhone && !isPublic,
				IncludePrivate: in.IncludePrivate && !isPublic,
				IncludeSummary: in.IncludeSummary,
				SectionOrder:   in.SectionOrder,
				Density:        in.Density,
				FitMode:        in.FitMode,
			})
		}
		if isPublic {
			doc = model.SanitizeDocumentForPublic(doc)
		}

		compiled, cErr := resume.CompileDocument(r.Context(), doc, d.cfg.TypstRunner)
		if cErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
			return
		}

		variant := model.ResumeVariant{
			ID:                id,
			Slug:              content.Slugify(name + "-" + id),
			Name:              name,
			TargetCompany:     in.TargetCompany,
			RoleTitle:         in.RoleTitle,
			Visibility:        vis,
			IsPublicDefault:   in.IsPublicDefault,
			BasePortfolioHash: baseHash,
			CreatedAt:         nowISO,
			UpdatedAt:         nowISO,
		}
		saved, dto, pErr := persistCompiledResume(r.Context(), d.cfg.Repo, d.mediaStore, variant, doc, compiled, nowISO)
		if pErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
			return
		}
		b, _ := json.Marshal(dto)
		d.broker.Publish("resume.generated", string(b))
		if saved.IsPublicDefault || saved.Visibility == "public" {
			d.schedulePublish("resume.updated")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"version": dto})
	}))

	mux.HandleFunc("POST /api/resumes/compile", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Document model.ResumeDocument `json:"document"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		doc := model.NormalizeDocument(in.Document)
		compiled, err := resume.CompileDocumentWithOptions(r.Context(), doc, resume.CompileOptions{IncludeSVG: true}, d.cfg.TypstRunner)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		svgPages := make([]string, 0, len(compiled.SVGPages))
		for _, p := range compiled.SVGPages {
			svgPages = append(svgPages, string(p))
		}
		meta := model.ResumeRenderMeta{
			PageCount:       compiled.PageCount,
			FitsOnePage:     compiled.FitsOnePage,
			FillPercent:     compiled.FillPercent,
			OverflowPt:      compiled.OverflowPt,
			ResolvedDensity: compiled.Density.Name,
			SectionHeights:  compiled.SectionHeights,
			DocumentHash:    compiled.DocumentHash,
			RenderedAt:      time.Now().UTC().Format(time.RFC3339),
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"render":   meta,
			"svgPages": svgPages,
		})
	}))

	mux.HandleFunc("POST /api/resumes/tailor", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name            string                 `json:"name"`
			JDText          string                 `json:"jdText"`
			JobDescription  string                 `json:"job_description"`
			Company         string                 `json:"company"`
			RoleTitle       string                 `json:"roleTitle"`
			Prompt          string                 `json:"prompt"`
			Visibility      string                 `json:"visibility"`
			IsPublicDefault bool                   `json:"isPublicDefault"`
			DensityHint     string                 `json:"densityHint"`
			HiddenIDs       []string               `json:"hiddenIds"`
			Overrides       *model.ResumeOverrides `json:"overrides"`
			Document        *model.ResumeDocument  `json:"document"`
			UseAgent        *bool                  `json:"useAgent"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		jd := strings.TrimSpace(in.JDText)
		if jd == "" {
			jd = strings.TrimSpace(in.JobDescription)
		}
		if jd == "" && strings.TrimSpace(in.Prompt) == "" && strings.TrimSpace(in.RoleTitle) == "" && strings.TrimSpace(in.Company) == "" && in.Document == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Provide a job description, prompt, company, roleTitle, or document"})
			return
		}
		mp, baseHash, err := d.cfg.Repo.GetPortfolio(r.Context())
		if err != nil || mp == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Initialize master portfolio before tailoring resumes"})
			return
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		id := "rv-" + randHex(6)
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = strings.TrimSpace(in.Company + " " + in.RoleTitle)
		}
		if name == "" {
			name = "Tailored " + id
		}
		vis := normalizeResumeVisibility(in.Visibility, in.IsPublicDefault)
		variant := model.ResumeVariant{
			ID:                id,
			Slug:              content.Slugify(strings.TrimSpace(in.Company + "-" + in.RoleTitle + "-" + id)),
			Name:              name,
			TargetCompany:     in.Company,
			RoleTitle:         in.RoleTitle,
			JobDescription:    jd,
			Prompt:            in.Prompt,
			Visibility:        vis,
			IsPublicDefault:   in.IsPublicDefault,
			Document:          in.Document,
			Overrides:         in.Overrides,
			HiddenIDs:         in.HiddenIDs,
			DensityHint:       in.DensityHint,
			BasePortfolioHash: baseHash,
			CreatedAt:         nowISO,
			UpdatedAt:         nowISO,
		}
		useAgent := d.cfg.ResumeAgent != nil && (in.UseAgent == nil || *in.UseAgent)
		var agent resume.TailorAgent
		packCtx := r.Context()
		if useAgent {
			agent = d.cfg.ResumeAgent
			var cancel context.CancelFunc
			packCtx, cancel = context.WithTimeout(r.Context(), 120*time.Second)
			defer cancel()
		}
		outcome, err := resume.TailorAndCompile(packCtx, *mp, variant, agent, d.cfg.TypstRunner)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		doc := resume.DocumentFromVariant(mp, outcome.Variant)
		saved, dto, pErr := persistCompiledResume(r.Context(), d.cfg.Repo, d.mediaStore, outcome.Variant, doc, outcome.Compiled, nowISO)
		if pErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
			return
		}
		b, _ := json.Marshal(dto)
		d.broker.Publish("resume.generated", string(b))
		if saved.IsPublicDefault || saved.Visibility == "public" {
			d.schedulePublish("resume.default_updated")
		}
		resp := map[string]any{
			"version":   dto,
			"usedAgent": outcome.UsedAgent,
		}
		if outcome.AgentWarning != "" {
			resp["agentWarning"] = outcome.AgentWarning
		}
		writeJSON(w, http.StatusCreated, resp)
	}))

	mux.HandleFunc("PUT /api/resumes/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		wasPublic := existing.IsPublicDefault || existing.Visibility == "public"
		var in struct {
			Name              *string                `json:"name"`
			TargetCompany     *string                `json:"targetCompany"`
			RoleTitle         *string                `json:"roleTitle"`
			JDText            *string                `json:"jdText"`
			Prompt            *string                `json:"prompt"`
			TailoringNotes    *string                `json:"tailoringNotes"`
			Visibility        *string                `json:"visibility"`
			IsPublicDefault   *bool                  `json:"isPublicDefault"`
			DensityHint       *string                `json:"densityHint"`
			HiddenIDs         []string               `json:"hiddenIds"`
			Overrides         *model.ResumeOverrides `json:"overrides"`
			Document          *model.ResumeDocument  `json:"document"`
			SyncFromPortfolio bool                   `json:"syncFromPortfolio"`
			IncludePhone      *bool                  `json:"includePhone"`
			UseAgent          bool                   `json:"useAgent"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
			existing.Name = strings.TrimSpace(*in.Name)
		}
		if in.TargetCompany != nil {
			existing.TargetCompany = *in.TargetCompany
		}
		if in.RoleTitle != nil {
			existing.RoleTitle = *in.RoleTitle
		}
		if in.JDText != nil {
			existing.JobDescription = *in.JDText
		}
		if in.Prompt != nil {
			existing.Prompt = *in.Prompt
		}
		if in.TailoringNotes != nil {
			existing.TailoringNotes = *in.TailoringNotes
		}
		if in.IsPublicDefault != nil {
			existing.IsPublicDefault = *in.IsPublicDefault
		}
		if in.Visibility != nil {
			existing.Visibility = normalizeResumeVisibility(*in.Visibility, existing.IsPublicDefault)
		} else if existing.IsPublicDefault {
			existing.Visibility = "public"
		}
		if in.DensityHint != nil {
			existing.DensityHint = *in.DensityHint
		}
		if in.HiddenIDs != nil {
			existing.HiddenIDs = in.HiddenIDs
		}
		if in.Overrides != nil {
			existing.Overrides = in.Overrides
		}
		if in.Document != nil {
			norm := model.NormalizeDocument(*in.Document)
			existing.Document = &norm
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		existing.UpdatedAt = nowISO

		mp, baseHash, _ := d.cfg.Repo.GetPortfolio(r.Context())
		if baseHash != "" {
			existing.BasePortfolioHash = baseHash
		}
		doc := resume.DocumentFromVariant(mp, *existing)
		isPublic := existing.Visibility == "public" || existing.IsPublicDefault
		if in.SyncFromPortfolio && mp != nil {
			includePhone := !isPublic
			if in.IncludePhone != nil {
				includePhone = *in.IncludePhone && !isPublic
			}
			doc = resume.SyncDocumentFromPortfolio(doc, *mp, includePhone, !isPublic)
			existing.Document = &doc
		}
		if isPublic {
			doc = model.SanitizeDocumentForPublic(doc)
			existing.Document = &doc
		}

		usedAgent := false
		agentWarning := ""
		var compiled resume.CompileResult
		if in.UseAgent && d.cfg.ResumeAgent != nil && mp != nil {
			packCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
			defer cancel()
			outcome, cErr := resume.TailorAndCompile(packCtx, *mp, *existing, d.cfg.ResumeAgent, d.cfg.TypstRunner)
			if cErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
				return
			}
			*existing = outcome.Variant
			doc = resume.DocumentFromVariant(mp, *existing)
			compiled = outcome.Compiled
			usedAgent = outcome.UsedAgent
			agentWarning = outcome.AgentWarning
		} else {
			var cErr error
			compiled, cErr = resume.CompileDocument(r.Context(), doc, d.cfg.TypstRunner)
			if cErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
				return
			}
		}

		saved, dto, pErr := persistCompiledResume(r.Context(), d.cfg.Repo, d.mediaStore, *existing, doc, compiled, nowISO)
		if pErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
			return
		}
		b, _ := json.Marshal(dto)
		d.broker.Publish("resume.generated", string(b))
		if wasPublic || saved.IsPublicDefault || saved.Visibility == "public" {
			d.schedulePublish("resume.default_updated")
		}
		resp := map[string]any{
			"version":   dto,
			"usedAgent": usedAgent,
		}
		if agentWarning != "" {
			resp["agentWarning"] = agentWarning
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("DELETE /api/resumes/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		if err := d.cfg.Repo.DeleteResumeVariant(r.Context(), existing.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing.IsPublicDefault || existing.Visibility == "public" {
			d.schedulePublish("resume.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": existing.ID})
	}))

	mux.HandleFunc("GET /api/resumes/{id}/svg", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rv, err := d.cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil || rv == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		mp, _, _ := d.cfg.Repo.GetPortfolio(r.Context())
		doc := resume.DocumentFromVariant(mp, *rv)
		if rv.Visibility == "public" || rv.IsPublicDefault {
			doc = model.SanitizeDocumentForPublic(doc)
		}
		compiled, cErr := resume.CompileDocumentWithOptions(r.Context(), doc, resume.CompileOptions{IncludeSVG: true}, d.cfg.TypstRunner)
		if cErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
			return
		}
		pages := make([]string, 0, len(compiled.SVGPages))
		for _, p := range compiled.SVGPages {
			pages = append(pages, string(p))
		}
		renderMeta := model.ResumeRenderMeta{
			PDFAssetKey:     rv.PDFAssetKey,
			PageCount:       compiled.PageCount,
			FitsOnePage:     compiled.FitsOnePage,
			FillPercent:     compiled.FillPercent,
			OverflowPt:      compiled.OverflowPt,
			ResolvedDensity: compiled.Density.Name,
			SectionHeights:  compiled.SectionHeights,
			DocumentHash:    compiled.DocumentHash,
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"pages":  pages,
			"render": renderMeta,
		})
	}))

	mux.HandleFunc("GET /api/resumes/{id}/html", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rv, err := d.cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil || rv == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		mp, _, _ := d.cfg.Repo.GetPortfolio(r.Context())
		doc := resume.DocumentFromVariant(mp, *rv)
		if rv.Visibility == "public" || rv.IsPublicDefault {
			doc = model.SanitizeDocumentForPublic(doc)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, resume.RenderDocumentHTML(doc))
	}))

	mux.HandleFunc("GET /api/resumes/{id}/pdf", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rv, err := d.cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil || rv == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume PDF not available"})
			return
		}
		var pdfBytes []byte
		if rv.PDFAssetKey != "" {
			if art, _ := d.cfg.Repo.GetArtifactByKey(r.Context(), rv.PDFAssetKey); art != nil && (art.StorageKey != "" || art.FilePath != "") {
				pdfBytes, _, _ = d.mediaStore.Get(r.Context(), art.StorageKey, art.FilePath)
			}
		}
		if len(pdfBytes) == 0 {
			mp, _, _ := d.cfg.Repo.GetPortfolio(r.Context())
			doc := resume.DocumentFromVariant(mp, *rv)
			if doc.Header.Name == "" && len(doc.Sections) == 0 {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume PDF not available"})
				return
			}
			compiled, cErr := resume.CompileDocument(r.Context(), doc, d.cfg.TypstRunner)
			if cErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
				return
			}
			pdfBytes = compiled.PDFBytes
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{
			"filename": sanitizeContentDispositionSlug(rv.Slug) + ".pdf",
		}))
		_, _ = w.Write(pdfBytes)
	}))
}

func normalizeResumeVisibility(vis string, isPublicDefault bool) string {
	if isPublicDefault || strings.EqualFold(strings.TrimSpace(vis), "public") {
		return "public"
	}
	return "private"
}

func persistCompiledResume(
	ctx context.Context,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	variant model.ResumeVariant,
	doc model.ResumeDocument,
	compiled resume.CompileResult,
	nowISO string,
) (model.ResumeVariant, model.StudioResumeVersion, error) {
	storedPDF, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryResumes,
		Visibility:  "private",
		VariantID:   variant.ID,
		Ext:         ".pdf",
		ContentType: "application/pdf",
		Data:        compiled.PDFBytes,
	})
	if err != nil {
		return model.ResumeVariant{}, model.StudioResumeVersion{}, err
	}
	assetKey := "asset://resume-" + variant.ID + ".pdf"
	artVis := "private"
	if variant.IsPublicDefault || variant.Visibility == "public" {
		artVis = "public"
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "resume-" + variant.ID,
		AssetKey:   assetKey,
		Kind:       "pdf",
		Title:      variant.Name,
		FilePath:   storedPDF.LocalPath,
		StorageKey: storedPDF.StorageKey,
		MimeType:   "application/pdf",
		Visibility: artVis,
		CreatedAt:  nowISO,
	}); err != nil {
		return model.ResumeVariant{}, model.StudioResumeVersion{}, err
	}

	normDoc := model.NormalizeDocument(doc)
	variant.Visibility = normalizeResumeVisibility(variant.Visibility, variant.IsPublicDefault)
	variant.Document = &normDoc
	variant.PDFAssetKey = assetKey
	variant.PageCount = compiled.PageCount
	variant.DensityHint = compiled.Density.Name
	variant.Render = &model.ResumeRenderMeta{
		PDFAssetKey:     assetKey,
		PageCount:       compiled.PageCount,
		FitsOnePage:     compiled.FitsOnePage,
		FillPercent:     compiled.FillPercent,
		OverflowPt:      compiled.OverflowPt,
		ResolvedDensity: compiled.Density.Name,
		SectionHeights:  compiled.SectionHeights,
		DocumentHash:    compiled.DocumentHash,
		RenderedAt:      nowISO,
	}
	variant.UpdatedAt = nowISO

	saved, err := repo.UpsertResumeVariant(ctx, variant)
	if err != nil {
		return model.ResumeVariant{}, model.StudioResumeVersion{}, err
	}
	return saved, saved.ToStudioResumeVersion(normDoc), nil
}

func sanitizeContentDispositionSlug(slug string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(slug) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), ".")
	if clean == "" {
		return "resume"
	}
	return clean
}
