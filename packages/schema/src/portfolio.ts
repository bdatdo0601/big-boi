import { z } from "zod";

import {
  ArtifactSchema,
  AssetKeySchema,
  EvidenceItemSchema,
  IsoDateTimeSchema,
  NonEmptyStringSchema,
  PublicArtifactSchema,
  VisibilitySchema,
  type Artifact,
  type PublicArtifact,
} from "./common.js";

export const LocationSchema = z.object({
  address: z.string(),
  postalCode: z.string(),
  city: z.string(),
  countryCode: z.string(),
  region: z.string(),
});

export type Location = z.infer<typeof LocationSchema>;

export const PublicLocationSchema = LocationSchema.omit({
  address: true,
  postalCode: true,
});

export type PublicLocation = z.infer<typeof PublicLocationSchema>;

export const ProfileSchema = z.object({
  network: NonEmptyStringSchema,
  username: NonEmptyStringSchema,
  url: z.url(),
});

export type Profile = z.infer<typeof ProfileSchema>;

export const BasicInfoSchema = z.object({
  name: NonEmptyStringSchema,
  label: NonEmptyStringSchema,
  picture: z.string().optional(),
  pictureAssetKey: AssetKeySchema.optional(),
  email: z.email(),
  phone: z.string(),
  website: z.url(),
  summary: z.string(),
  location: LocationSchema,
  profiles: z.array(ProfileSchema),
});

export type BasicInfo = z.infer<typeof BasicInfoSchema>;

export const PublicBasicInfoSchema = BasicInfoSchema.omit({
  phone: true,
  location: true,
}).extend({
  location: PublicLocationSchema,
});

export type PublicBasicInfo = z.infer<typeof PublicBasicInfoSchema>;

export const WorkEntrySchema = z.object({
  id: NonEmptyStringSchema,
  company: NonEmptyStringSchema,
  iconAssetKey: AssetKeySchema.optional(),
  position: NonEmptyStringSchema,
  website: z.url().optional(),
  startDate: NonEmptyStringSchema,
  endDate: NonEmptyStringSchema,
  summary: z.string(),
  highlights: z.array(z.string()),
  artifacts: z.array(ArtifactSchema).default([]),
  evidence: z.array(EvidenceItemSchema).default([]),
  tags: z.array(NonEmptyStringSchema).default([]),
  visibility: VisibilitySchema.default("public"),
});

export type WorkEntry = z.infer<typeof WorkEntrySchema>;

export const PublicWorkEntrySchema = WorkEntrySchema.omit({
  evidence: true,
}).extend({
  artifacts: z.array(PublicArtifactSchema),
  visibility: z.literal("public"),
});

export type PublicWorkEntry = z.infer<typeof PublicWorkEntrySchema>;

export const VolunteerEntrySchema = z.object({
  id: NonEmptyStringSchema,
  organization: NonEmptyStringSchema,
  position: NonEmptyStringSchema,
  website: z.url().optional(),
  startDate: NonEmptyStringSchema,
  endDate: NonEmptyStringSchema,
  summary: z.string(),
  highlights: z.array(z.string()),
  visibility: VisibilitySchema.default("public"),
});

export type VolunteerEntry = z.infer<typeof VolunteerEntrySchema>;

export const EducationEntrySchema = z.object({
  id: NonEmptyStringSchema,
  institution: NonEmptyStringSchema,
  area: NonEmptyStringSchema,
  studyType: NonEmptyStringSchema,
  startDate: NonEmptyStringSchema,
  endDate: NonEmptyStringSchema,
  gpa: z.string(),
  minors: z.array(z.string()).default([]),
  courses: z.array(z.string()),
  visibility: VisibilitySchema.default("public"),
});

export type EducationEntry = z.infer<typeof EducationEntrySchema>;

export const AwardEntrySchema = z.object({
  id: NonEmptyStringSchema,
  title: NonEmptyStringSchema,
  entity: NonEmptyStringSchema,
  year: NonEmptyStringSchema,
  snippet: z.string(),
  artifacts: z.array(ArtifactSchema).default([]),
  visibility: VisibilitySchema.default("public"),
});

export type AwardEntry = z.infer<typeof AwardEntrySchema>;

export const PublicAwardEntrySchema = AwardEntrySchema.extend({
  artifacts: z.array(PublicArtifactSchema),
  visibility: z.literal("public"),
});

export type PublicAwardEntry = z.infer<typeof PublicAwardEntrySchema>;

export const PublicationEntrySchema = z.object({
  id: NonEmptyStringSchema,
  name: NonEmptyStringSchema,
  publisher: z.string().optional(),
  releaseDate: z.string().optional(),
  website: z.url().optional(),
  summary: z.string().optional(),
  visibility: VisibilitySchema.default("public"),
});

export type PublicationEntry = z.infer<typeof PublicationEntrySchema>;

export const SkillGroupSchema = z.object({
  id: NonEmptyStringSchema,
  name: NonEmptyStringSchema,
  level: NonEmptyStringSchema,
  keywords: z.array(NonEmptyStringSchema),
  visibility: VisibilitySchema.default("public"),
});

export type SkillGroup = z.infer<typeof SkillGroupSchema>;

export const LanguageEntrySchema = z.object({
  id: NonEmptyStringSchema,
  language: NonEmptyStringSchema,
  fluency: NonEmptyStringSchema,
  visibility: VisibilitySchema.default("public"),
});

export type LanguageEntry = z.infer<typeof LanguageEntrySchema>;

export const ProjectEntrySchema = z.object({
  id: NonEmptyStringSchema,
  name: NonEmptyStringSchema,
  description: NonEmptyStringSchema,
  highlights: z.array(z.string()).default([]),
  keywords: z.array(z.string()).default([]),
  startDate: NonEmptyStringSchema,
  endDate: NonEmptyStringSchema,
  url: z.url().optional(),
  roles: z.array(z.string()).default([]),
  entity: z.string().optional(),
  type: z.string().optional(),
  artifacts: z.array(ArtifactSchema).default([]),
  evidence: z.array(EvidenceItemSchema).default([]),
  featured: z.boolean().default(false),
  visibility: VisibilitySchema.default("public"),
});

export type ProjectEntry = z.infer<typeof ProjectEntrySchema>;

export const PublicProjectEntrySchema = ProjectEntrySchema.omit({
  evidence: true,
}).extend({
  artifacts: z.array(PublicArtifactSchema),
  visibility: z.literal("public"),
});

export type PublicProjectEntry = z.infer<typeof PublicProjectEntrySchema>;

export const InterestEntrySchema = z.object({
  id: NonEmptyStringSchema,
  name: NonEmptyStringSchema,
  keywords: z.array(z.string()),
  visibility: VisibilitySchema.default("public"),
});

export type InterestEntry = z.infer<typeof InterestEntrySchema>;

export const EndorsementEntrySchema = z.object({
  id: NonEmptyStringSchema,
  name: NonEmptyStringSchema,
  reference: NonEmptyStringSchema,
  title: z.string().optional(),
  company: z.string().optional(),
  visibility: VisibilitySchema.default("public"),
});

export type EndorsementEntry = z.infer<typeof EndorsementEntrySchema>;

export const AffiliationSchema = z.object({
  title: NonEmptyStringSchema,
  entity: NonEmptyStringSchema,
  year: NonEmptyStringSchema,
});

export type Affiliation = z.infer<typeof AffiliationSchema>;

export const ContactIconSchema = z.object({
  type: NonEmptyStringSchema,
  value: NonEmptyStringSchema,
});

export type ContactIcon = z.infer<typeof ContactIconSchema>;

export const ContactLinkSchema = z.object({
  key: NonEmptyStringSchema,
  icon: ContactIconSchema,
  value: NonEmptyStringSchema,
  link: NonEmptyStringSchema,
});

export type ContactLink = z.infer<typeof ContactLinkSchema>;

export const CustomPortfolioSchema = z.object({
  affiliations: z.array(AffiliationSchema),
  bio: z.array(z.string()),
  keywordTags: z.array(NonEmptyStringSchema),
  contacts: z.array(ContactLinkSchema),
});

export type CustomPortfolio = z.infer<typeof CustomPortfolioSchema>;

export const FaqEntrySchema = z.object({
  id: NonEmptyStringSchema,
  category: NonEmptyStringSchema,
  question: NonEmptyStringSchema,
  answer: NonEmptyStringSchema,
  visibility: VisibilitySchema.default("public"),
});

export type FaqEntry = z.infer<typeof FaqEntrySchema>;

export const MasterPortfolioSchema = z.object({
  schemaVersion: z.literal("2.0.0").default("2.0.0"),
  updatedAt: IsoDateTimeSchema,
  basic: BasicInfoSchema,
  work: z.array(WorkEntrySchema),
  volunteer: z.array(VolunteerEntrySchema),
  education: z.array(EducationEntrySchema),
  awards: z.array(AwardEntrySchema),
  publications: z.array(PublicationEntrySchema),
  skills: z.array(SkillGroupSchema),
  languages: z.array(LanguageEntrySchema),
  projects: z.array(ProjectEntrySchema),
  interests: z.array(InterestEntrySchema),
  references: z.array(EndorsementEntrySchema),
  custom: CustomPortfolioSchema,
  faq: z.array(FaqEntrySchema).default([]),
  artifacts: z.array(ArtifactSchema).default([]),
});

export type MasterPortfolio = z.infer<typeof MasterPortfolioSchema>;

export const PublicPortfolioSchema = z.object({
  schemaVersion: z.literal("2.0.0"),
  updatedAt: IsoDateTimeSchema,
  basic: PublicBasicInfoSchema,
  work: z.array(PublicWorkEntrySchema),
  volunteer: z.array(VolunteerEntrySchema),
  education: z.array(EducationEntrySchema),
  awards: z.array(PublicAwardEntrySchema),
  publications: z.array(PublicationEntrySchema),
  skills: z.array(SkillGroupSchema),
  languages: z.array(LanguageEntrySchema),
  projects: z.array(PublicProjectEntrySchema),
  interests: z.array(InterestEntrySchema),
  references: z.array(EndorsementEntrySchema),
  custom: CustomPortfolioSchema,
  faq: z.array(FaqEntrySchema),
  artifacts: z.array(PublicArtifactSchema),
});

export type PublicPortfolio = z.infer<typeof PublicPortfolioSchema>;

export const ResumeVersionSchema = z.object({
  id: NonEmptyStringSchema,
  slug: NonEmptyStringSchema,
  targetCompany: z.string().optional(),
  roleTitle: z.string().optional(),
  jdText: z.string().optional(),
  prompt: z.string().optional(),
  isPublicDefault: z.boolean().default(false),
  basePortfolioHash: NonEmptyStringSchema,
  resume: PublicPortfolioSchema,
  pdfAssetKey: AssetKeySchema.optional(),
  pageCount: z.number().int().positive(),
  createdAt: IsoDateTimeSchema,
  updatedAt: IsoDateTimeSchema,
});

export type ResumeVersion = z.infer<typeof ResumeVersionSchema>;

function filterPublicArtifacts(artifacts: readonly Artifact[]): PublicArtifact[] {
  const result: PublicArtifact[] = [];

  for (const artifact of artifacts) {
    if (artifact.visibility === "public") {
      result.push({
        ...artifact,
        visibility: "public",
      });
    }
  }

  return result;
}

function filterPublicByVisibility<T extends { visibility: "private" | "public" }>(
  items: readonly T[],
): T[] {
  const result: T[] = [];

  for (const item of items) {
    if (item.visibility === "public") {
      result.push(item);
    }
  }

  return result;
}

/**
 * Deterministically strips PII (`phone`, `address`, `postalCode`), private entries,
 * private artifacts, and all private `evidence` arrays from a MasterPortfolio.
 */
export function toPublicPortfolio(master: MasterPortfolio): PublicPortfolio {
  const { phone: _phone, location, ...publicBasicRest } = master.basic;
  const { address: _address, postalCode: _postalCode, ...publicLocation } = location;

  const publicWork: PublicWorkEntry[] = [];

  for (const entry of master.work) {
    if (entry.visibility === "public") {
      const { evidence: _evidence, artifacts, ...workRest } = entry;
      publicWork.push({
        ...workRest,
        artifacts: filterPublicArtifacts(artifacts),
        visibility: "public",
      });
    }
  }

  const publicAwards: PublicAwardEntry[] = [];

  for (const award of master.awards) {
    if (award.visibility === "public") {
      publicAwards.push({
        ...award,
        artifacts: filterPublicArtifacts(award.artifacts),
        visibility: "public",
      });
    }
  }

  const publicProjects: PublicProjectEntry[] = [];

  for (const project of master.projects) {
    if (project.visibility === "public") {
      const { evidence: _evidence, artifacts, ...projectRest } = project;
      publicProjects.push({
        ...projectRest,
        artifacts: filterPublicArtifacts(artifacts),
        visibility: "public",
      });
    }
  }

  return {
    schemaVersion: master.schemaVersion,
    updatedAt: master.updatedAt,
    basic: {
      ...publicBasicRest,
      location: publicLocation,
    },
    work: publicWork,
    volunteer: filterPublicByVisibility(master.volunteer),
    education: filterPublicByVisibility(master.education),
    awards: publicAwards,
    publications: filterPublicByVisibility(master.publications),
    skills: filterPublicByVisibility(master.skills),
    languages: filterPublicByVisibility(master.languages),
    projects: publicProjects,
    interests: filterPublicByVisibility(master.interests),
    references: filterPublicByVisibility(master.references),
    custom: master.custom,
    faq: filterPublicByVisibility(master.faq),
    artifacts: filterPublicArtifacts(master.artifacts),
  };
}
