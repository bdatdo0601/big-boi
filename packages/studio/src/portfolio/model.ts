import { MasterPortfolioSchema, type Artifact, type MasterPortfolio } from "../api/schema.js";

export type PortfolioSectionId =
  | "basic"
  | "custom"
  | "work"
  | "projects"
  | "education"
  | "skills"
  | "volunteer"
  | "awards"
  | "interests"
  | "faq"
  | "artifacts";

export interface PortfolioValidationIssue {
  readonly section: PortfolioSectionId;
  readonly path: string;
  readonly message: string;
}

export interface RedactionReport {
  readonly strippedPiiFields: readonly string[];
  readonly hiddenEntriesCount: number;
  readonly strippedEvidenceCount: number;
  readonly hiddenArtifactsCount: number;
  readonly publicEntriesCount: number;
}

export interface PublicPreviewSummary {
  readonly publicPortfolio: MasterPortfolio;
  readonly redaction: RedactionReport;
}

export type EvidenceItem = MasterPortfolio["work"][number]["evidence"][number];

export type WorkItem = MasterPortfolio["work"][number];

export type ProjectItem = MasterPortfolio["projects"][number];

export type EducationItem = MasterPortfolio["education"][number];

export type SkillItem = MasterPortfolio["skills"][number];

export type LanguageItem = MasterPortfolio["languages"][number];

export type VolunteerItem = MasterPortfolio["volunteer"][number];

export type AwardItem = MasterPortfolio["awards"][number];

export type PublicationItem = MasterPortfolio["publications"][number];

export type InterestItem = MasterPortfolio["interests"][number];

export type EndorsementItem = MasterPortfolio["references"][number];

export type FaqItem = MasterPortfolio["faq"][number];

export type ProfileItem = MasterPortfolio["basic"]["profiles"][number];

export type AffiliationItem = MasterPortfolio["custom"]["affiliations"][number];

export type ContactItem = MasterPortfolio["custom"]["contacts"][number];

function sectionFromRootKey(key: string): PortfolioSectionId {
  switch (key) {
    case "basic":
    case "schemaVersion":
    case "updatedAt":
      return "basic";
    case "custom":
      return "custom";
    case "work":
      return "work";
    case "projects":
      return "projects";
    case "education":
      return "education";
    case "skills":
    case "languages":
      return "skills";
    case "volunteer":
      return "volunteer";
    case "awards":
    case "publications":
      return "awards";
    case "interests":
    case "references":
      return "interests";
    case "faq":
      return "faq";
    case "artifacts":
      return "artifacts";
    default:
      return "basic";
  }
}

export function createEmptyPortfolio(): MasterPortfolio {
  return {
    schemaVersion: "2.0.0",
    updatedAt: new Date().toISOString(),
    basic: {
      name: "Your Name",
      label: "Software Engineer",
      email: "hello@example.com",
      phone: "",
      website: "https://example.com",
      summary: "",
      location: {
        address: "",
        postalCode: "",
        city: "",
        countryCode: "US",
        region: "",
      },
      profiles: [],
    },
    work: [],
    volunteer: [],
    education: [],
    awards: [],
    publications: [],
    skills: [],
    languages: [],
    projects: [],
    interests: [],
    references: [],
    custom: {
      affiliations: [],
      bio: [],
      keywordTags: [],
      contacts: [],
    },
    faq: [],
    artifacts: [],
  };
}

export function generateEntryId(prefix: string, existingIds: readonly string[]): string {
  const taken = new Set(existingIds);
  let counter = 1;

  while (taken.has(`${prefix}-${String(counter)}`)) {
    counter += 1;
  }

  return `${prefix}-${String(counter)}`;
}

export function moveItem<T>(items: readonly T[], index: number, delta: -1 | 1): T[] {
  const targetIndex = index + delta;

  if (index < 0 || index >= items.length || targetIndex < 0 || targetIndex >= items.length) {
    return [...items];
  }

  const next = [...items];
  const current = next[index];
  const swapped = next[targetIndex];

  if (current === undefined || swapped === undefined) {
    return next;
  }

  next[index] = swapped;
  next[targetIndex] = current;

  return next;
}

export function replaceItem<T>(items: readonly T[], index: number, nextItem: T): T[] {
  if (index < 0 || index >= items.length) {
    return [...items];
  }

  const next = [...items];
  next[index] = nextItem;

  return next;
}

export function removeItem<T>(items: readonly T[], index: number): T[] {
  if (index < 0 || index >= items.length) {
    return [...items];
  }

  const next: T[] = [];

  for (let i = 0; i < items.length; i += 1) {
    const item = items[i];

    if (i !== index && item !== undefined) {
      next.push(item);
    }
  }

  return next;
}

function optionalTrimmed(value: string | undefined): string | undefined {
  if (value === undefined) {
    return undefined;
  }

  const trimmed = value.trim();

  return trimmed.length > 0 ? trimmed : undefined;
}

function cleanNonEmptyTags(items: readonly string[]): string[] {
  const out: string[] = [];

  for (const raw of items) {
    const trimmed = raw.trim();

    if (trimmed.length > 0) {
      out.push(trimmed);
    }
  }

  return out;
}

function cleanStringLines(items: readonly string[]): string[] {
  const out: string[] = [];

  for (const raw of items) {
    out.push(raw.trim());
  }

  return out;
}

/**
 * Project an Artifact to the strict subset of properties permitted by
 * fleet-plugin/schemas/portfolio.schema.json ($defs/artifact has additionalProperties: false).
 */
export function toPortfolioArtifact(artifact: Artifact): Artifact {
  const out: Artifact = {
    id: artifact.id.trim(),
    assetKey: artifact.assetKey.trim(),
    kind: artifact.kind,
    title: artifact.title.trim(),
    visibility: artifact.visibility,
    createdAt: artifact.createdAt.trim(),
  };

  const caption = optionalTrimmed(artifact.caption);

  if (caption !== undefined) {
    out.caption = caption;
  }

  const alt = optionalTrimmed(artifact.alt);

  if (alt !== undefined) {
    out.alt = alt;
  }

  const url = optionalTrimmed(artifact.url);

  if (url !== undefined) {
    out.url = url;
  }

  const storageKey = optionalTrimmed(artifact.storageKey);

  if (storageKey !== undefined) {
    out.storageKey = storageKey;
  }

  if (artifact.width !== undefined && Number.isInteger(artifact.width) && artifact.width > 0) {
    out.width = artifact.width;
  }

  if (artifact.height !== undefined && Number.isInteger(artifact.height) && artifact.height > 0) {
    out.height = artifact.height;
  }

  return out;
}

function sanitizeArtifacts(items: readonly Artifact[]): Artifact[] {
  const out: Artifact[] = [];

  for (const item of items) {
    out.push(toPortfolioArtifact(item));
  }

  return out;
}

function sanitizeEvidence(items: readonly EvidenceItem[]): EvidenceItem[] {
  const out: EvidenceItem[] = [];

  for (const item of items) {
    const cleaned: EvidenceItem = {
      id: item.id.trim(),
      summary: item.summary.trim(),
      tags: cleanNonEmptyTags(item.tags),
    };

    const metrics = optionalTrimmed(item.metrics);

    if (metrics !== undefined) {
      cleaned.metrics = metrics;
    }

    const sourceNotePath = optionalTrimmed(item.sourceNotePath);

    if (sourceNotePath !== undefined) {
      cleaned.sourceNotePath = sourceNotePath;
    }

    const date = optionalTrimmed(item.date);

    if (date !== undefined) {
      cleaned.date = date;
    }

    out.push(cleaned);
  }

  return out;
}

export function sanitizePortfolioForSave(portfolio: MasterPortfolio): MasterPortfolio {
  const basic: MasterPortfolio["basic"] = {
    name: portfolio.basic.name.trim(),
    label: portfolio.basic.label.trim(),
    email: portfolio.basic.email.trim(),
    phone: portfolio.basic.phone.trim(),
    website: portfolio.basic.website.trim(),
    summary: portfolio.basic.summary.trim(),
    location: {
      address: portfolio.basic.location.address.trim(),
      postalCode: portfolio.basic.location.postalCode.trim(),
      city: portfolio.basic.location.city.trim(),
      countryCode: portfolio.basic.location.countryCode.trim(),
      region: portfolio.basic.location.region.trim(),
    },
    profiles: [],
  };

  const picture = optionalTrimmed(portfolio.basic.picture);

  if (picture !== undefined) {
    basic.picture = picture;
  }

  const pictureAssetKey = optionalTrimmed(portfolio.basic.pictureAssetKey);

  if (pictureAssetKey !== undefined) {
    basic.pictureAssetKey = pictureAssetKey;
  }

  for (const prof of portfolio.basic.profiles) {
    basic.profiles.push({
      network: prof.network.trim(),
      username: prof.username.trim(),
      url: prof.url.trim(),
    });
  }

  const work: WorkItem[] = [];

  for (const entry of portfolio.work) {
    const item: WorkItem = {
      id: entry.id.trim(),
      company: entry.company.trim(),
      position: entry.position.trim(),
      startDate: entry.startDate.trim(),
      endDate: entry.endDate.trim(),
      summary: entry.summary.trim(),
      highlights: cleanStringLines(entry.highlights),
      artifacts: sanitizeArtifacts(entry.artifacts),
      evidence: sanitizeEvidence(entry.evidence),
      tags: cleanNonEmptyTags(entry.tags),
      visibility: entry.visibility,
    };

    const iconAssetKey = optionalTrimmed(entry.iconAssetKey);

    if (iconAssetKey !== undefined) {
      item.iconAssetKey = iconAssetKey;
    }

    const website = optionalTrimmed(entry.website);

    if (website !== undefined) {
      item.website = website;
    }

    work.push(item);
  }

  const volunteer: VolunteerItem[] = [];

  for (const entry of portfolio.volunteer) {
    const item: VolunteerItem = {
      id: entry.id.trim(),
      organization: entry.organization.trim(),
      position: entry.position.trim(),
      startDate: entry.startDate.trim(),
      endDate: entry.endDate.trim(),
      summary: entry.summary.trim(),
      highlights: cleanStringLines(entry.highlights),
      visibility: entry.visibility,
    };

    const website = optionalTrimmed(entry.website);

    if (website !== undefined) {
      item.website = website;
    }

    volunteer.push(item);
  }

  const education: EducationItem[] = [];

  for (const entry of portfolio.education) {
    education.push({
      id: entry.id.trim(),
      institution: entry.institution.trim(),
      area: entry.area.trim(),
      studyType: entry.studyType.trim(),
      startDate: entry.startDate.trim(),
      endDate: entry.endDate.trim(),
      gpa: entry.gpa.trim(),
      minors: cleanNonEmptyTags(entry.minors),
      courses: cleanNonEmptyTags(entry.courses),
      visibility: entry.visibility,
    });
  }

  const awards: AwardItem[] = [];

  for (const entry of portfolio.awards) {
    awards.push({
      id: entry.id.trim(),
      title: entry.title.trim(),
      entity: entry.entity.trim(),
      year: entry.year.trim(),
      snippet: entry.snippet.trim(),
      artifacts: sanitizeArtifacts(entry.artifacts),
      visibility: entry.visibility,
    });
  }

  const publications: PublicationItem[] = [];

  for (const entry of portfolio.publications) {
    const item: PublicationItem = {
      id: entry.id.trim(),
      name: entry.name.trim(),
      visibility: entry.visibility,
    };

    const publisher = optionalTrimmed(entry.publisher);

    if (publisher !== undefined) {
      item.publisher = publisher;
    }

    const releaseDate = optionalTrimmed(entry.releaseDate);

    if (releaseDate !== undefined) {
      item.releaseDate = releaseDate;
    }

    const website = optionalTrimmed(entry.website);

    if (website !== undefined) {
      item.website = website;
    }

    const summary = optionalTrimmed(entry.summary);

    if (summary !== undefined) {
      item.summary = summary;
    }

    publications.push(item);
  }

  const skills: SkillItem[] = [];

  for (const entry of portfolio.skills) {
    skills.push({
      id: entry.id.trim(),
      name: entry.name.trim(),
      level: entry.level.trim(),
      keywords: cleanNonEmptyTags(entry.keywords),
      visibility: entry.visibility,
    });
  }

  const languages: LanguageItem[] = [];

  for (const entry of portfolio.languages) {
    languages.push({
      id: entry.id.trim(),
      language: entry.language.trim(),
      fluency: entry.fluency.trim(),
      visibility: entry.visibility,
    });
  }

  const projects: ProjectItem[] = [];

  for (const entry of portfolio.projects) {
    const item: ProjectItem = {
      id: entry.id.trim(),
      name: entry.name.trim(),
      description: entry.description.trim(),
      highlights: cleanStringLines(entry.highlights),
      keywords: cleanNonEmptyTags(entry.keywords),
      startDate: entry.startDate.trim(),
      endDate: entry.endDate.trim(),
      roles: cleanNonEmptyTags(entry.roles),
      artifacts: sanitizeArtifacts(entry.artifacts),
      evidence: sanitizeEvidence(entry.evidence),
      featured: entry.featured,
      visibility: entry.visibility,
    };

    const url = optionalTrimmed(entry.url);

    if (url !== undefined) {
      item.url = url;
    }

    const entity = optionalTrimmed(entry.entity);

    if (entity !== undefined) {
      item.entity = entity;
    }

    const projectType = optionalTrimmed(entry.type);

    if (projectType !== undefined) {
      item.type = projectType;
    }

    projects.push(item);
  }

  const interests: InterestItem[] = [];

  for (const entry of portfolio.interests) {
    interests.push({
      id: entry.id.trim(),
      name: entry.name.trim(),
      keywords: cleanNonEmptyTags(entry.keywords),
      visibility: entry.visibility,
    });
  }

  const references: EndorsementItem[] = [];

  for (const entry of portfolio.references) {
    const item: EndorsementItem = {
      id: entry.id.trim(),
      name: entry.name.trim(),
      reference: entry.reference.trim(),
      visibility: entry.visibility,
    };

    const title = optionalTrimmed(entry.title);

    if (title !== undefined) {
      item.title = title;
    }

    const company = optionalTrimmed(entry.company);

    if (company !== undefined) {
      item.company = company;
    }

    references.push(item);
  }

  const affiliations: AffiliationItem[] = [];

  for (const aff of portfolio.custom.affiliations) {
    affiliations.push({
      title: aff.title.trim(),
      entity: aff.entity.trim(),
      year: aff.year.trim(),
    });
  }

  const contacts: ContactItem[] = [];

  for (const contact of portfolio.custom.contacts) {
    contacts.push({
      key: contact.key.trim(),
      icon: {
        type: contact.icon.type.trim(),
        value: contact.icon.value.trim(),
      },
      value: contact.value.trim(),
      link: contact.link.trim(),
    });
  }

  const faq: FaqItem[] = [];

  for (const entry of portfolio.faq) {
    faq.push({
      id: entry.id.trim(),
      category: entry.category.trim(),
      question: entry.question.trim(),
      answer: entry.answer.trim(),
      visibility: entry.visibility,
    });
  }

  return {
    schemaVersion: "2.0.0",
    updatedAt:
      portfolio.updatedAt.trim().length > 0 ? portfolio.updatedAt : new Date().toISOString(),
    basic,
    work,
    volunteer,
    education,
    awards,
    publications,
    skills,
    languages,
    projects,
    interests,
    references,
    custom: {
      affiliations,
      bio: cleanStringLines(portfolio.custom.bio),
      keywordTags: cleanNonEmptyTags(portfolio.custom.keywordTags),
      contacts,
    },
    faq,
    artifacts: sanitizeArtifacts(portfolio.artifacts),
  };
}

function sectionForPath(path: readonly (string | number | symbol)[]): PortfolioSectionId {
  const first = path[0];

  if (first === undefined) {
    return "basic";
  }

  return sectionFromRootKey(String(first));
}

function formatIssuePath(path: readonly (string | number | symbol)[]): string {
  if (path.length === 0) {
    return "root";
  }

  const parts: string[] = [];

  for (const segment of path) {
    parts.push(String(segment));
  }

  return parts.join(".");
}

function checkMinLengthTags(
  section: PortfolioSectionId,
  basePath: string,
  tags: readonly string[],
  issues: PortfolioValidationIssue[],
): void {
  for (let i = 0; i < tags.length; i += 1) {
    const tag = tags[i];

    if (tag === undefined || tag.trim().length === 0) {
      issues.push({
        section,
        path: `${basePath}[${String(i)}]`,
        message: "Tag cannot be empty",
      });
    }
  }
}

function checkArtifactsSchema(
  section: PortfolioSectionId,
  basePath: string,
  artifacts: readonly Artifact[],
  issues: PortfolioValidationIssue[],
): void {
  for (let i = 0; i < artifacts.length; i += 1) {
    const art = artifacts[i];

    if (art === undefined) {
      continue;
    }

    if (art.mimeType !== undefined || art.gallery !== undefined) {
      issues.push({
        section,
        path: `${basePath}[${String(i)}]`,
        message: "Embedded artifact contains unsupported registry metadata (mimeType/gallery)",
      });
    }
  }
}

export function validatePortfolio(portfolio: MasterPortfolio): readonly PortfolioValidationIssue[] {
  const issues: PortfolioValidationIssue[] = [];
  const parsed = MasterPortfolioSchema.safeParse(portfolio);

  if (!parsed.success) {
    for (const issue of parsed.error.issues) {
      issues.push({
        section: sectionForPath(issue.path),
        path: formatIssuePath(issue.path),
        message: issue.message,
      });
    }
  }

  checkMinLengthTags("custom", "custom.keywordTags", portfolio.custom.keywordTags, issues);

  for (let i = 0; i < portfolio.work.length; i += 1) {
    const entry = portfolio.work[i];

    if (entry === undefined) {
      continue;
    }

    checkMinLengthTags("work", `work[${String(i)}].tags`, entry.tags, issues);
    checkArtifactsSchema("work", `work[${String(i)}].artifacts`, entry.artifacts, issues);

    for (let j = 0; j < entry.evidence.length; j += 1) {
      const ev = entry.evidence[j];

      if (ev !== undefined) {
        checkMinLengthTags(
          "work",
          `work[${String(i)}].evidence[${String(j)}].tags`,
          ev.tags,
          issues,
        );
      }
    }
  }

  for (let i = 0; i < portfolio.projects.length; i += 1) {
    const entry = portfolio.projects[i];

    if (entry === undefined) {
      continue;
    }

    checkArtifactsSchema("projects", `projects[${String(i)}].artifacts`, entry.artifacts, issues);

    for (let j = 0; j < entry.evidence.length; j += 1) {
      const ev = entry.evidence[j];

      if (ev !== undefined) {
        checkMinLengthTags(
          "projects",
          `projects[${String(i)}].evidence[${String(j)}].tags`,
          ev.tags,
          issues,
        );
      }
    }
  }

  for (let i = 0; i < portfolio.skills.length; i += 1) {
    const entry = portfolio.skills[i];

    if (entry !== undefined) {
      checkMinLengthTags("skills", `skills[${String(i)}].keywords`, entry.keywords, issues);
    }
  }

  for (let i = 0; i < portfolio.awards.length; i += 1) {
    const entry = portfolio.awards[i];

    if (entry !== undefined) {
      checkArtifactsSchema("awards", `awards[${String(i)}].artifacts`, entry.artifacts, issues);
    }
  }

  checkArtifactsSchema("artifacts", "artifacts", portfolio.artifacts, issues);

  return issues;
}

interface FilteredArtifactsResult {
  readonly kept: Artifact[];
  readonly hiddenCount: number;
}

function filterPublicArtifactsWithCounts(artifacts: readonly Artifact[]): FilteredArtifactsResult {
  const kept: Artifact[] = [];
  let hiddenCount = 0;

  for (const art of artifacts) {
    if (art.visibility === "public") {
      kept.push(toPortfolioArtifact(art));
    } else {
      hiddenCount += 1;
    }
  }

  return { kept, hiddenCount };
}

export function buildPublicPreview(portfolio: MasterPortfolio): PublicPreviewSummary {
  const strippedPiiFields: string[] = [];

  if (portfolio.basic.phone.trim().length > 0) {
    strippedPiiFields.push("basic.phone");
  }

  if (portfolio.basic.location.address.trim().length > 0) {
    strippedPiiFields.push("basic.location.address");
  }

  if (portfolio.basic.location.postalCode.trim().length > 0) {
    strippedPiiFields.push("basic.location.postalCode");
  }

  let hiddenEntriesCount = 0;
  let strippedEvidenceCount = 0;
  let hiddenArtifactsCount = 0;
  let publicEntriesCount = 0;

  const work: WorkItem[] = [];

  for (const item of portfolio.work) {
    strippedEvidenceCount += item.evidence.length;

    if (item.visibility !== "public") {
      hiddenEntriesCount += 1;
      hiddenArtifactsCount += item.artifacts.length;
      continue;
    }

    const filteredArt = filterPublicArtifactsWithCounts(item.artifacts);
    hiddenArtifactsCount += filteredArt.hiddenCount;
    publicEntriesCount += 1;

    work.push({
      ...item,
      artifacts: filteredArt.kept,
      evidence: [],
    });
  }

  const volunteer: VolunteerItem[] = [];

  for (const item of portfolio.volunteer) {
    if (item.visibility === "public") {
      volunteer.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const education: EducationItem[] = [];

  for (const item of portfolio.education) {
    if (item.visibility === "public") {
      education.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const awards: AwardItem[] = [];

  for (const item of portfolio.awards) {
    if (item.visibility !== "public") {
      hiddenEntriesCount += 1;
      hiddenArtifactsCount += item.artifacts.length;
      continue;
    }

    const filteredArt = filterPublicArtifactsWithCounts(item.artifacts);
    hiddenArtifactsCount += filteredArt.hiddenCount;
    publicEntriesCount += 1;

    awards.push({
      ...item,
      artifacts: filteredArt.kept,
    });
  }

  const publications: PublicationItem[] = [];

  for (const item of portfolio.publications) {
    if (item.visibility === "public") {
      publications.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const skills: SkillItem[] = [];

  for (const item of portfolio.skills) {
    if (item.visibility === "public") {
      skills.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const languages: LanguageItem[] = [];

  for (const item of portfolio.languages) {
    if (item.visibility === "public") {
      languages.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const projects: ProjectItem[] = [];

  for (const item of portfolio.projects) {
    strippedEvidenceCount += item.evidence.length;

    if (item.visibility !== "public") {
      hiddenEntriesCount += 1;
      hiddenArtifactsCount += item.artifacts.length;
      continue;
    }

    const filteredArt = filterPublicArtifactsWithCounts(item.artifacts);
    hiddenArtifactsCount += filteredArt.hiddenCount;
    publicEntriesCount += 1;

    projects.push({
      ...item,
      artifacts: filteredArt.kept,
      evidence: [],
    });
  }

  const interests: InterestItem[] = [];

  for (const item of portfolio.interests) {
    if (item.visibility === "public") {
      interests.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const references: EndorsementItem[] = [];

  for (const item of portfolio.references) {
    if (item.visibility === "public") {
      references.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const faq: FaqItem[] = [];

  for (const item of portfolio.faq) {
    if (item.visibility === "public") {
      faq.push(item);
      publicEntriesCount += 1;
    } else {
      hiddenEntriesCount += 1;
    }
  }

  const topArtifacts = filterPublicArtifactsWithCounts(portfolio.artifacts);
  hiddenArtifactsCount += topArtifacts.hiddenCount;

  const publicPortfolio: MasterPortfolio = {
    schemaVersion: portfolio.schemaVersion,
    updatedAt: portfolio.updatedAt,
    basic: {
      ...portfolio.basic,
      phone: "",
      location: {
        address: "",
        postalCode: "",
        city: portfolio.basic.location.city,
        countryCode: portfolio.basic.location.countryCode,
        region: portfolio.basic.location.region,
      },
    },
    work,
    volunteer,
    education,
    awards,
    publications,
    skills,
    languages,
    projects,
    interests,
    references,
    custom: portfolio.custom,
    faq,
    artifacts: topArtifacts.kept,
  };

  return {
    publicPortfolio,
    redaction: {
      strippedPiiFields,
      hiddenEntriesCount,
      strippedEvidenceCount,
      hiddenArtifactsCount,
      publicEntriesCount,
    },
  };
}
