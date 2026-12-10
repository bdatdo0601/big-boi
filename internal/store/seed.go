package store

import (
	"context"

	"github.com/bdatdo0601/big-boi/internal/model"
)

// SeedLocalStoreIfEmpty populates baseline fixtures when running --local on a fresh DB.
func SeedLocalStoreIfEmpty(ctx context.Context, repo *Repository) error {
	existing, _, err := repo.GetPortfolio(ctx)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}

	const now = "2026-12-09T12:00:00Z"

	master := model.MasterPortfolio{
		SchemaVersion: "2.0.0",
		UpdatedAt:     now,
		Basic: model.BasicInfo{
			Name:    "Dat Do",
			Label:   "Software Engineer",
			Email:   "dat.b.do@gmail.com",
			Phone:   "+1-555-0100",
			Website: "https://datbdo.com",
			Summary: "Software engineer focused on distributed backends, developer tooling, cloud infrastructure, and local-first AI workflows.",
			Location: model.Location{
				Address:     "100 Waterfront Way",
				PostalCode:  "07086",
				City:        "Weehawken",
				CountryCode: "US",
				Region:      "New Jersey",
			},
			Profiles: []model.Profile{
				{Network: "GitHub", Username: "bdatdo0601", URL: "https://github.com/bdatdo0601"},
				{Network: "LinkedIn", Username: "datdo", URL: "https://www.linkedin.com/in/datdo"},
			},
		},
		Work: []model.WorkEntry{
			{
				ID:         "work-robinai",
				Company:    "RobinAI",
				Position:   "Sr Backend Engineer",
				Website:    "https://robinai.com",
				StartDate:  "02/2025",
				EndDate:    "Present",
				Summary:    "NYC, New York",
				Highlights: []string{"Building durable extraction pipelines and backend systems", "Designed distributed worker orchestration with sub-second observability"},
				Tags:       []string{"Backend", "TypeScript", "Go", "AI"},
				Visibility: "public",
			},
		},
		Volunteer: []model.VolunteerEntry{},
		Education: []model.EducationEntry{
			{
				ID:          "edu-wit",
				Institution: "Wentworth Institute of Technology",
				Area:        "Computer Science",
				StudyType:   "B.S.",
				StartDate:   "2015-09",
				EndDate:     "2019-05",
				GPA:         "3.8",
				Courses:     []string{"Distributed Systems", "Operating Systems"},
				Visibility:  "public",
			},
		},
		Awards:       []model.AwardEntry{},
		Publications: []model.PublicationEntry{},
		Skills: []model.SkillGroup{
			{
				ID:         "skill-systems",
				Name:       "Backend & Cloud",
				Level:      "Expert",
				Keywords:   []string{"Go", "TypeScript", "AWS CDK", "SQLite", "Typst"},
				Visibility: "public",
			},
		},
		Languages: []model.LanguageEntry{
			{ID: "lang-en", Language: "English", Fluency: "Native", Visibility: "public"},
		},
		Projects: []model.ProjectEntry{
			{
				ID:          "proj-bigboi-v2",
				Name:        "Big Boi v2",
				Description: "Fleet Lighthouse personal studio + zero-DB AWS CDK public site",
				Highlights:  []string{"Incremental Go SSG with templ, goldmark, Swup, and Typst single-page US Letter resumes"},
				Keywords:    []string{"Go", "templ", "AWS CDK", "SQLite", "MCP"},
				StartDate:   "2026-12",
				EndDate:     "Present",
				URL:         "https://github.com/bdatdo0601/big-boi",
				Roles:       []string{"Author"},
				Featured:    true,
				Visibility:  "public",
			},
		},
		Interests:  []model.InterestEntry{},
		References: []model.EndorsementEntry{},
		Custom: model.CustomPortfolio{
			Affiliations: []model.Affiliation{},
			Bio:          []string{"Building distributed systems, local-first tools, and cloud architectures."},
			KeywordTags:  []string{"Go", "AWS CDK", "Fleet", "Local-First", "AI Tooling"},
			Contacts: []model.ContactLink{
				{
					Key:   "github",
					Icon:  model.ContactIcon{Type: "lucide", Value: "github"},
					Value: "@bdatdo0601",
					Link:  "https://github.com/bdatdo0601",
				},
				{
					Key:   "email",
					Icon:  model.ContactIcon{Type: "lucide", Value: "mail"},
					Value: "dat.b.do@gmail.com",
					Link:  "mailto:dat.b.do@gmail.com",
				},
			},
		},
		FAQ: []model.FaqEntry{
			{
				ID:         "faq-stack",
				Category:   "Architecture",
				Question:   "How is this site hosted?",
				Answer:     "Public pages are statically generated in Go (templ + goldmark + Swup) and served from S3 + CloudFront + AppSync Events, while the private second brain runs on Fleet Lighthouse.",
				Visibility: "public",
			},
		},
	}

	hash, err := repo.SavePortfolio(ctx, master)
	if err != nil {
		return err
	}

	pub := model.ToPublicPortfolio(master)
	if _, err := repo.UpsertResumeVariant(ctx, model.ResumeVariant{
		ID:                "rv-default",
		Slug:              "default",
		Name:              "Default Public Resume",
		IsPublicDefault:   true,
		DensityHint:       "auto",
		BasePortfolioHash: hash,
		Resume:            &pub,
		PageCount:         1,
		CreatedAt:         now,
		UpdatedAt:         now,
	}); err != nil {
		return err
	}

	posts := []model.Post{
		{
			ID:          "post-v2-launch",
			Slug:        "rebuilding-big-boi-v2",
			Title:       "Rebuilding Big Boi with Fleet Lighthouse and Zero-DB AWS CDK",
			Kind:        "article",
			Source:      "obsidian",
			Status:      "published",
			Published:   true,
			Summary:     "Moving the private realm onto Fleet Lighthouse while keeping the public realm static, real-time with AppSync Events, and under $1/month.",
			Tags:        []string{"aws", "cdk", "fleet", "go"},
			Body:        "Splitting Big Boi into a single-binary Go Fleet plugin and a zero-database AWS CDK public edge removes DynamoDB tables and Node runtime overhead while making incremental publishing near-instant.\n\n```go\nfunc main() {\n\tfmt.Println(\"Hello Big Boi\")\n}\n```",
			PublishedAt: now,
			UpdatedAt:   now,
		},
		{
			ID:        "post-local-draft",
			Slug:      "incremental-ssg-notes",
			Title:     "Notes on Incremental Go SSG",
			Kind:      "thought",
			Source:    "studio",
			Status:    "draft",
			Published: false,
			Summary:   "Draft thoughts on SHA-256 route hashing and Swup transitions.",
			Tags:      []string{"go", "templ"},
			Body:      "Drafting notes in Big Boi Studio.",
			UpdatedAt: now,
		},
	}
	for _, p := range posts {
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			return err
		}
	}

	docs := []model.Doc{
		{
			ID:        "welcome",
			Slug:      "welcome",
			Title:     "Welcome to Big Boi Docs",
			Category:  "root",
			Tags:      []string{"architecture"},
			Published: true,
			Body:      "This digital garden documents the architecture behind Big Boi v2, [[private-realm-fleet]], and [[public-realm-aws]].",
			UpdatedAt: now,
			Links:     []string{"private-realm-fleet", "public-realm-aws"},
		},
		{
			ID:        "private-realm-fleet",
			Slug:      "architecture/private-realm-fleet",
			Title:     "Private Realm on Fleet Lighthouse",
			Category:  "architecture",
			Tags:      []string{"fleet", "sqlite", "mcp"},
			Published: true,
			Body:      "All private notes, references, brag evidence, and Typst US Letter resumes stay inside the Nebula mesh and push sanitized bundles to [[public-realm-aws]].",
			UpdatedAt: now,
			Links:     []string{"public-realm-aws"},
		},
		{
			ID:        "public-realm-aws",
			Slug:      "architecture/public-realm-aws",
			Title:     "Public Realm on AWS CDK",
			Category:  "architecture",
			Tags:      []string{"aws", "cloudfront", "appsync"},
			Published: true,
			Body:      "Served statically from S3 + CloudFront with AppSync Events for live updates and SQS for off-VPN mobile shares.",
			UpdatedAt: now,
		},
	}
	for _, d := range docs {
		if _, err := repo.UpsertDoc(ctx, d); err != nil {
			return err
		}
	}

	refs := []model.Reference{
		{
			ID:          "ref-seed-1",
			URL:         "https://templ.guide",
			Title:       "templ — Type-safe Go HTML templates",
			Description: "Component-based HTML rendering in Go",
			Notes:       "Core rendering engine for Big Boi public pages",
			Tags:        []string{"go.templ", "web"},
			Category:    "engineering",
			Source:      "studio",
			ReadState:   "unread",
			Visibility:  "public",
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:         "ref-seed-private",
			URL:        "https://typst.app/docs",
			Title:      "Typst Documentation",
			Notes:      "Private bookmark for single-page US Letter packing",
			Tags:       []string{"tools.typst"},
			Category:   "tools",
			Source:     "studio",
			ReadState:  "reading",
			Visibility: "private",
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	}
	for _, ref := range refs {
		if _, err := repo.UpsertReference(ctx, ref); err != nil {
			return err
		}
	}

	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "pub-evt-1",
		Kind:      "blog.published",
		Source:    "obsidian",
		Title:     "Published Rebuilding Big Boi with Fleet Lighthouse and Zero-DB AWS CDK",
		URL:       "https://datbdo.com/blogs/rebuilding-big-boi-v2",
		Tags:      []string{"aws", "fleet"},
		Public:    true,
		Timestamp: now,
	}); err != nil {
		return err
	}

	galleryArtifacts := []model.Artifact{
		{
			ID:         "gal-main",
			AssetKey:   "asset://gal-main",
			Kind:       "image",
			Title:      "Portrait",
			URL:        "/images/main_picture.jpg",
			Visibility: "public",
			Gallery:    true,
			CreatedAt:  now,
		},
		{
			ID:         "gal-cover",
			AssetKey:   "asset://gal-cover",
			Kind:       "image",
			Title:      "Cover Memory",
			URL:        "/images/cover.jpg",
			Visibility: "public",
			Gallery:    true,
			CreatedAt:  now,
		},
	}
	for _, art := range galleryArtifacts {
		if _, err := repo.SaveArtifact(ctx, art); err != nil {
			return err
		}
	}

	prio85 := 85
	prio75 := 75
	rating9 := 9.2
	mediaSeeds := []model.MediaReview{
		{
			ID:          "media-seed-andor",
			Slug:        "andor",
			Title:       "Andor",
			MediaType:   "TV-Series",
			Tags:        []string{"TV-Series", "Media"},
			Genres:      []string{"Sci-Fi", "Thriller"},
			Ended:       true,
			Rating:      "9.2/10",
			RatingValue: &rating9,
			Priority:    &prio85,
			AddedDate:   "2025-07-15",
			Consumed:    true,
			Started:     true,
			Status:      "consumed",
			Body:        "Tight political thriller pacing and lived-in production design.",
			UpdatedAt:   now,
		},
		{
			ID:        "media-seed-frieren",
			Slug:      "frieren",
			Title:     "Frieren: Beyond Journey's End",
			MediaType: "TV-Series",
			Tags:      []string{"TV-Series", "Media"},
			Genres:    []string{"Fantasy"},
			Ended:     false,
			Priority:  &prio75,
			AddedDate: "2025-07-15",
			Consumed:  false,
			Started:   false,
			Status:    "queued",
			UpdatedAt: now,
		},
	}
	for _, mr := range mediaSeeds {
		if _, err := repo.UpsertMediaReview(ctx, mr); err != nil {
			return err
		}
	}

	return nil
}
