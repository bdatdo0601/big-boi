import { ArrowDown, ArrowUp, Lock, Plus, Star, Trash2, Upload } from "lucide-react";
import { useRef, useState } from "react";

import {
  artifactFileUrl,
  deleteArtifact,
  deriveImageTitle,
  IMAGE_FILE_ACCEPT,
  isHeicFile,
  uploadArtifact,
} from "../../api/client.js";
import type { Artifact, MasterPortfolio } from "../../api/schema.js";
import {
  generateEntryId,
  moveItem,
  removeItem,
  replaceItem,
  toPortfolioArtifact,
  type AffiliationItem,
  type AwardItem,
  type ContactItem,
  type EducationItem,
  type EndorsementItem,
  type FaqItem,
  type InterestItem,
  type LanguageItem,
  type ProfileItem,
  type ProjectItem,
  type PublicationItem,
  type SkillItem,
  type VolunteerItem,
  type WorkItem,
} from "../../portfolio/model.js";
import {
  ArtifactKeyPicker,
  EmbeddedArtifactsEditor,
  EntryCard,
  EvidenceListEditor,
  FieldShell,
  INPUT_CLASS,
  StringListEditor,
  TEXTAREA_CLASS,
  TagListInput,
  VisibilityPill,
} from "./FieldControls.js";

export interface SectionEditorProps {
  readonly portfolio: MasterPortfolio;
  readonly registryArtifacts: readonly Artifact[];
  readonly onChange: (next: MasterPortfolio) => void;
  readonly onRefresh: () => Promise<void>;
}

function isEntryExpanded(expandedIds: readonly string[] | null, id: string, idx: number): boolean {
  if (expandedIds === null) {
    return idx === 0;
  }

  return expandedIds.includes(id);
}

function toggleExpandedEntry(
  expandedIds: readonly string[] | null,
  id: string,
  firstId: string | undefined,
): string[] {
  const base = expandedIds === null ? (firstId !== undefined ? [firstId] : []) : expandedIds;

  if (base.includes(id)) {
    const out: string[] = [];

    for (const item of base) {
      if (item !== id) {
        out.push(item);
      }
    }

    return out;
  }

  return [...base, id];
}

function addExpandedEntry(expandedIds: readonly string[] | null, id: string): string[] {
  if (expandedIds === null) {
    return [id];
  }

  return expandedIds.includes(id) ? [...expandedIds] : [...expandedIds, id];
}

export function BasicSection(props: SectionEditorProps) {
  const { basic } = props.portfolio;

  function updateBasic(patch: Partial<MasterPortfolio["basic"]>): void {
    props.onChange({
      ...props.portfolio,
      basic: { ...basic, ...patch },
    });
  }

  function updateLocation(patch: Partial<MasterPortfolio["basic"]["location"]>): void {
    updateBasic({
      location: { ...basic.location, ...patch },
    });
  }

  function addProfile(): void {
    const next: ProfileItem = {
      network: "GitHub",
      username: "",
      url: "https://",
    };

    updateBasic({ profiles: [...basic.profiles, next] });
  }

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div>
          <h3 className="text-sm font-bold text-primary">Identity &amp; Headline</h3>
          <p className="text-xs text-muted-foreground">
            Core personal profile fields used across the homepage, resume header, and metadata.
          </p>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FieldShell label="Full Name" required>
            <input
              value={basic.name}
              onChange={(e) => updateBasic({ name: e.target.value })}
              placeholder="Your Name"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Role / Label" required>
            <input
              value={basic.label}
              onChange={(e) => updateBasic({ label: e.target.value })}
              placeholder="Software Engineer"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Email" required>
            <input
              value={basic.email}
              onChange={(e) => updateBasic({ email: e.target.value })}
              placeholder="hello@example.com"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Website" required>
            <input
              value={basic.website}
              onChange={(e) => updateBasic({ website: e.target.value })}
              placeholder="https://example.com"
              className={INPUT_CLASS}
            />
          </FieldShell>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FieldShell
            label="Avatar Asset Key"
            hint="Preferred asset:// key from Artifacts Registry"
          >
            <ArtifactKeyPicker
              value={basic.pictureAssetKey ?? ""}
              onChange={(next) => updateBasic({ pictureAssetKey: next })}
              registryArtifacts={props.registryArtifacts}
            />
          </FieldShell>
          <FieldShell label="Fallback Picture URL" hint="Optional external or relative image URL">
            <input
              value={basic.picture ?? ""}
              onChange={(e) => updateBasic({ picture: e.target.value })}
              placeholder="https://example.com/avatar.jpg"
              className={INPUT_CLASS}
            />
          </FieldShell>
        </div>

        <FieldShell label="Executive Summary">
          <textarea
            value={basic.summary}
            rows={3}
            onChange={(e) => updateBasic({ summary: e.target.value })}
            placeholder="Concise summary shown on the resume and profile card..."
            className={TEXTAREA_CLASS}
          />
        </FieldShell>
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div>
          <h3 className="text-sm font-bold text-primary">Contact &amp; Location</h3>
          <p className="text-xs text-muted-foreground">
            Phone, street address, and postal code stay private in Studio and US Letter resumes.
          </p>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FieldShell label="Phone" privatePii>
            <input
              value={basic.phone}
              onChange={(e) => updateBasic({ phone: e.target.value })}
              placeholder="+1-555-0100"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Street Address" privatePii>
            <input
              value={basic.location.address}
              onChange={(e) => updateLocation({ address: e.target.value })}
              placeholder="123 Main St"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Postal Code" privatePii>
            <input
              value={basic.location.postalCode}
              onChange={(e) => updateLocation({ postalCode: e.target.value })}
              placeholder="10001"
              className={INPUT_CLASS}
            />
          </FieldShell>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FieldShell label="City">
            <input
              value={basic.location.city}
              onChange={(e) => updateLocation({ city: e.target.value })}
              placeholder="City"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Region / State">
            <input
              value={basic.location.region}
              onChange={(e) => updateLocation({ region: e.target.value })}
              placeholder="State / Region"
              className={INPUT_CLASS}
            />
          </FieldShell>
          <FieldShell label="Country Code">
            <input
              value={basic.location.countryCode}
              onChange={(e) => updateLocation({ countryCode: e.target.value })}
              placeholder="US"
              className={INPUT_CLASS}
            />
          </FieldShell>
        </div>
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Social Profiles ({String(basic.profiles.length)})
            </h3>
            <p className="text-xs text-muted-foreground">
              Links shown on the background card and resume header.
            </p>
          </div>
          <button
            type="button"
            onClick={addProfile}
            className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Profile
          </button>
        </div>

        {basic.profiles.length === 0 ? (
          <p className="text-xs text-muted-foreground">No profiles added yet.</p>
        ) : (
          <div className="space-y-2">
            {basic.profiles.map((prof, idx) => (
              <div
                key={`prof-${String(idx)}`}
                className="grid grid-cols-1 gap-2 rounded border border-border bg-background/60 p-2.5 sm:grid-cols-12 sm:items-end"
              >
                <div className="sm:col-span-3">
                  <FieldShell label="Network" required>
                    <input
                      value={prof.network}
                      onChange={(e) =>
                        updateBasic({
                          profiles: replaceItem(basic.profiles, idx, {
                            ...prof,
                            network: e.target.value,
                          }),
                        })
                      }
                      placeholder="GitHub"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="sm:col-span-3">
                  <FieldShell label="Username" required>
                    <input
                      value={prof.username}
                      onChange={(e) =>
                        updateBasic({
                          profiles: replaceItem(basic.profiles, idx, {
                            ...prof,
                            username: e.target.value,
                          }),
                        })
                      }
                      placeholder="username"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="sm:col-span-5">
                  <FieldShell label="URL" required>
                    <input
                      value={prof.url}
                      onChange={(e) =>
                        updateBasic({
                          profiles: replaceItem(basic.profiles, idx, {
                            ...prof,
                            url: e.target.value,
                          }),
                        })
                      }
                      placeholder="https://github.com/..."
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="flex items-center justify-end gap-1 sm:col-span-1">
                  <button
                    type="button"
                    disabled={idx === 0}
                    aria-label="Move profile up"
                    onClick={() => updateBasic({ profiles: moveItem(basic.profiles, idx, -1) })}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary disabled:opacity-30"
                  >
                    <ArrowUp className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    disabled={idx === basic.profiles.length - 1}
                    aria-label="Move profile down"
                    onClick={() => updateBasic({ profiles: moveItem(basic.profiles, idx, 1) })}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary disabled:opacity-30"
                  >
                    <ArrowDown className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    aria-label="Delete profile"
                    onClick={() => updateBasic({ profiles: removeItem(basic.profiles, idx) })}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-destructive hover:text-destructive"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

export function CustomSection(props: SectionEditorProps) {
  const { custom } = props.portfolio;

  function updateCustom(patch: Partial<MasterPortfolio["custom"]>): void {
    props.onChange({
      ...props.portfolio,
      custom: { ...custom, ...patch },
    });
  }

  function addContact(): void {
    const next: ContactItem = {
      key: "github",
      icon: { type: "lucide", value: "github" },
      value: "",
      link: "https://",
    };

    updateCustom({ contacts: [...custom.contacts, next] });
  }

  function addAffiliation(): void {
    const next: AffiliationItem = {
      title: "",
      entity: "",
      year: String(new Date().getFullYear()),
    };

    updateCustom({ affiliations: [...custom.affiliations, next] });
  }

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div>
          <h3 className="text-sm font-bold text-primary">Homepage Welcome Bio &amp; Hero Tags</h3>
          <p className="text-xs text-muted-foreground">
            Bio paragraphs render inside the &quot;Hello There!&quot; card; keyword tags populate
            the hero card stack.
          </p>
        </div>

        <FieldShell label="Bio Paragraphs">
          <StringListEditor
            items={custom.bio}
            onChange={(bio) => updateCustom({ bio })}
            addLabel="Add Bio Paragraph"
            placeholder="Write a welcome paragraph..."
            multiline
          />
        </FieldShell>

        <FieldShell label="Hero Keyword Tags">
          <TagListInput
            tags={custom.keywordTags}
            onChange={(keywordTags) => updateCustom({ keywordTags })}
            placeholder="Add hero tag (e.g. Go, AWS CDK, Distributed Systems)..."
          />
        </FieldShell>
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Contact Buttons ({String(custom.contacts.length)})
            </h3>
            <p className="text-xs text-muted-foreground">
              Interactive buttons rendered in the &quot;Contact Me!&quot; profile card.
            </p>
          </div>
          <button
            type="button"
            onClick={addContact}
            className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Contact
          </button>
        </div>

        {custom.contacts.length === 0 ? (
          <p className="text-xs text-muted-foreground">No contact buttons configured.</p>
        ) : (
          <div className="space-y-2">
            {custom.contacts.map((contact, idx) => (
              <div
                key={`contact-${String(idx)}`}
                className="space-y-2 rounded border border-border bg-background/60 p-3"
              >
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-12">
                  <div className="sm:col-span-2">
                    <FieldShell label="Key" required>
                      <input
                        value={contact.key}
                        onChange={(e) =>
                          updateCustom({
                            contacts: replaceItem(custom.contacts, idx, {
                              ...contact,
                              key: e.target.value,
                            }),
                          })
                        }
                        placeholder="github"
                        className={INPUT_CLASS}
                      />
                    </FieldShell>
                  </div>
                  <div className="sm:col-span-3">
                    <FieldShell label="Display Value" required>
                      <input
                        value={contact.value}
                        onChange={(e) =>
                          updateCustom({
                            contacts: replaceItem(custom.contacts, idx, {
                              ...contact,
                              value: e.target.value,
                            }),
                          })
                        }
                        placeholder="@username"
                        className={INPUT_CLASS}
                      />
                    </FieldShell>
                  </div>
                  <div className="sm:col-span-4">
                    <FieldShell label="Link URL" required>
                      <input
                        value={contact.link}
                        onChange={(e) =>
                          updateCustom({
                            contacts: replaceItem(custom.contacts, idx, {
                              ...contact,
                              link: e.target.value,
                            }),
                          })
                        }
                        placeholder="https://github.com/username"
                        className={INPUT_CLASS}
                      />
                    </FieldShell>
                  </div>
                  <div className="sm:col-span-3">
                    <FieldShell label="Icon (type / value)" required>
                      <div className="grid grid-cols-2 gap-1.5">
                        <input
                          value={contact.icon.type}
                          onChange={(e) =>
                            updateCustom({
                              contacts: replaceItem(custom.contacts, idx, {
                                ...contact,
                                icon: { ...contact.icon, type: e.target.value },
                              }),
                            })
                          }
                          placeholder="lucide"
                          className={INPUT_CLASS}
                        />
                        <input
                          value={contact.icon.value}
                          onChange={(e) =>
                            updateCustom({
                              contacts: replaceItem(custom.contacts, idx, {
                                ...contact,
                                icon: { ...contact.icon, value: e.target.value },
                              }),
                            })
                          }
                          placeholder="mail"
                          className={INPUT_CLASS}
                        />
                      </div>
                    </FieldShell>
                  </div>
                </div>
                <div className="flex justify-end gap-1">
                  <button
                    type="button"
                    disabled={idx === 0}
                    aria-label="Move contact up"
                    onClick={() => updateCustom({ contacts: moveItem(custom.contacts, idx, -1) })}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary disabled:opacity-30"
                  >
                    <ArrowUp className="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    disabled={idx === custom.contacts.length - 1}
                    aria-label="Move contact down"
                    onClick={() => updateCustom({ contacts: moveItem(custom.contacts, idx, 1) })}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary disabled:opacity-30"
                  >
                    <ArrowDown className="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    aria-label="Remove contact"
                    onClick={() => updateCustom({ contacts: removeItem(custom.contacts, idx) })}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-destructive hover:text-destructive"
                  >
                    <Trash2 className="h-3 w-3" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Affiliations ({String(custom.affiliations.length)})
            </h3>
            <p className="text-xs text-muted-foreground">
              Memberships, fellowships, or community affiliations.
            </p>
          </div>
          <button
            type="button"
            onClick={addAffiliation}
            className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Affiliation
          </button>
        </div>

        {custom.affiliations.length === 0 ? (
          <p className="text-xs text-muted-foreground">No affiliations listed.</p>
        ) : (
          <div className="space-y-2">
            {custom.affiliations.map((aff, idx) => (
              <div
                key={`aff-${String(idx)}`}
                className="grid grid-cols-1 gap-2 rounded border border-border bg-background/60 p-2.5 sm:grid-cols-12 sm:items-end"
              >
                <div className="sm:col-span-5">
                  <FieldShell label="Title / Role" required>
                    <input
                      value={aff.title}
                      onChange={(e) =>
                        updateCustom({
                          affiliations: replaceItem(custom.affiliations, idx, {
                            ...aff,
                            title: e.target.value,
                          }),
                        })
                      }
                      placeholder="Member"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="sm:col-span-4">
                  <FieldShell label="Organization / Entity" required>
                    <input
                      value={aff.entity}
                      onChange={(e) =>
                        updateCustom({
                          affiliations: replaceItem(custom.affiliations, idx, {
                            ...aff,
                            entity: e.target.value,
                          }),
                        })
                      }
                      placeholder="ACM"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="sm:col-span-2">
                  <FieldShell label="Year" required>
                    <input
                      value={aff.year}
                      onChange={(e) =>
                        updateCustom({
                          affiliations: replaceItem(custom.affiliations, idx, {
                            ...aff,
                            year: e.target.value,
                          }),
                        })
                      }
                      placeholder="2026"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="flex items-center justify-end gap-1 sm:col-span-1">
                  <button
                    type="button"
                    aria-label="Remove affiliation"
                    onClick={() =>
                      updateCustom({ affiliations: removeItem(custom.affiliations, idx) })
                    }
                    className="rounded border border-border bg-popover p-1.5 text-muted-foreground hover:border-destructive hover:text-destructive"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

export function WorkSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { work } = props.portfolio;

  function setWork(next: WorkItem[]): void {
    props.onChange({ ...props.portfolio, work: next });
  }

  function handleAdd(): void {
    const existingIds: string[] = [];

    for (const item of work) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("work", existingIds);

    const created: WorkItem = {
      id,
      company: "New Company",
      position: "Software Engineer",
      startDate: "2026-01",
      endDate: "Present",
      summary: "",
      highlights: [],
      artifacts: [],
      evidence: [],
      tags: [],
      visibility: "public",
    };

    setWork([created, ...work]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-primary">
            Work Experience ({String(work.length)})
          </h3>
          <p className="text-xs text-muted-foreground">
            Public roles, bullet highlights, attached artifacts, and private brag evidence.
          </p>
        </div>
        <button
          type="button"
          onClick={handleAdd}
          className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
        >
          <Plus className="h-3.5 w-3.5" />
          Add Role
        </button>
      </div>

      {work.length === 0 ? (
        <p className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
          No work entries yet. Click &quot;Add Role&quot; to create one.
        </p>
      ) : (
        <div className="space-y-2.5">
          {work.map((entry, idx) => {
            const isExpanded = isEntryExpanded(expanded, entry.id, idx);

            return (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.company.trim().length > 0 ? entry.company : "(Untitled Company)"}
                subtitle={entry.position}
                dateRange={`${entry.startDate} – ${entry.endDate}`}
                expanded={isExpanded}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, work[0]?.id))
                }
                onMoveUp={idx > 0 ? () => setWork(moveItem(work, idx, -1)) : undefined}
                onMoveDown={
                  idx < work.length - 1 ? () => setWork(moveItem(work, idx, 1)) : undefined
                }
                onDelete={() => setWork(removeItem(work, idx))}
                badges={
                  <>
                    {entry.evidence.length > 0 && (
                      <span className="inline-flex items-center gap-1 rounded border border-border bg-card px-1.5 py-0.5 text-[10px] text-muted-foreground">
                        <Lock className="h-2.5 w-2.5" />
                        {String(entry.evidence.length)} evidence
                      </span>
                    )}
                    <VisibilityPill
                      value={entry.visibility}
                      onChange={(visibility) =>
                        setWork(replaceItem(work, idx, { ...entry, visibility }))
                      }
                    />
                  </>
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Company" required>
                    <input
                      value={entry.company}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, company: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Position" required>
                    <input
                      value={entry.position}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, position: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Start Date" required>
                    <input
                      value={entry.startDate}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, startDate: e.target.value }))
                      }
                      placeholder="YYYY-MM or MM/YYYY"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="End Date" required>
                    <input
                      value={entry.endDate}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, endDate: e.target.value }))
                      }
                      placeholder="Present or YYYY-MM"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Company Website">
                    <input
                      value={entry.website ?? ""}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, website: e.target.value }))
                      }
                      placeholder="https://..."
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entry ID" required>
                    <input
                      value={entry.id}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, id: e.target.value }))
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Summary / Location">
                    <input
                      value={entry.summary}
                      onChange={(e) =>
                        setWork(replaceItem(work, idx, { ...entry, summary: e.target.value }))
                      }
                      placeholder="City, State or Remote"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Company Icon Asset Key">
                    <ArtifactKeyPicker
                      value={entry.iconAssetKey ?? ""}
                      onChange={(iconAssetKey) =>
                        setWork(replaceItem(work, idx, { ...entry, iconAssetKey }))
                      }
                      registryArtifacts={props.registryArtifacts}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Highlights (Resume & Public Timeline Bullets)">
                  <StringListEditor
                    items={entry.highlights}
                    onChange={(highlights) =>
                      setWork(replaceItem(work, idx, { ...entry, highlights }))
                    }
                    addLabel="Add Highlight"
                    placeholder="Designed distributed worker orchestration..."
                    multiline
                  />
                </FieldShell>

                <FieldShell label="Skills / Stack Tags">
                  <TagListInput
                    tags={entry.tags}
                    onChange={(tags) => setWork(replaceItem(work, idx, { ...entry, tags }))}
                  />
                </FieldShell>

                <EmbeddedArtifactsEditor
                  artifacts={entry.artifacts}
                  registryArtifacts={props.registryArtifacts}
                  onChange={(artifacts) => setWork(replaceItem(work, idx, { ...entry, artifacts }))}
                />

                <EvidenceListEditor
                  evidence={entry.evidence}
                  onChange={(evidence) => setWork(replaceItem(work, idx, { ...entry, evidence }))}
                />
              </EntryCard>
            );
          })}
        </div>
      )}
    </div>
  );
}

export function ProjectsSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { projects } = props.portfolio;

  function setProjects(next: ProjectItem[]): void {
    props.onChange({ ...props.portfolio, projects: next });
  }

  function handleAdd(): void {
    const existingIds: string[] = [];

    for (const item of projects) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("proj", existingIds);

    const created: ProjectItem = {
      id,
      name: "New Project",
      description: "Project summary",
      highlights: [],
      keywords: [],
      startDate: "2026-01",
      endDate: "Present",
      roles: [],
      artifacts: [],
      evidence: [],
      featured: false,
      visibility: "public",
    };

    setProjects([created, ...projects]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-primary">Projects ({String(projects.length)})</h3>
          <p className="text-xs text-muted-foreground">
            Featured projects appear prominently on the homepage and resume sections.
          </p>
        </div>
        <button
          type="button"
          onClick={handleAdd}
          className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
        >
          <Plus className="h-3.5 w-3.5" />
          Add Project
        </button>
      </div>

      {projects.length === 0 ? (
        <p className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
          No projects yet. Click &quot;Add Project&quot; to create one.
        </p>
      ) : (
        <div className="space-y-2.5">
          {projects.map((entry, idx) => {
            const isExpanded = isEntryExpanded(expanded, entry.id, idx);

            return (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.name.trim().length > 0 ? entry.name : "(Untitled Project)"}
                subtitle={entry.entity ?? entry.type}
                dateRange={`${entry.startDate} – ${entry.endDate}`}
                expanded={isExpanded}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, projects[0]?.id))
                }
                onMoveUp={idx > 0 ? () => setProjects(moveItem(projects, idx, -1)) : undefined}
                onMoveDown={
                  idx < projects.length - 1
                    ? () => setProjects(moveItem(projects, idx, 1))
                    : undefined
                }
                onDelete={() => setProjects(removeItem(projects, idx))}
                badges={
                  <>
                    <button
                      type="button"
                      onClick={() =>
                        setProjects(
                          replaceItem(projects, idx, { ...entry, featured: !entry.featured }),
                        )
                      }
                      className={`inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-semibold ${
                        entry.featured
                          ? "border-primary bg-primary/15 text-primary"
                          : "border-border bg-card text-muted-foreground hover:border-primary"
                      }`}
                    >
                      <Star className="h-2.5 w-2.5" />
                      {entry.featured ? "Featured" : "Feature"}
                    </button>
                    <VisibilityPill
                      value={entry.visibility}
                      onChange={(visibility) =>
                        setProjects(replaceItem(projects, idx, { ...entry, visibility }))
                      }
                    />
                  </>
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Project Name" required>
                    <input
                      value={entry.name}
                      onChange={(e) =>
                        setProjects(replaceItem(projects, idx, { ...entry, name: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Project URL">
                    <input
                      value={entry.url ?? ""}
                      onChange={(e) =>
                        setProjects(replaceItem(projects, idx, { ...entry, url: e.target.value }))
                      }
                      placeholder="https://github.com/..."
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Start Date" required>
                    <input
                      value={entry.startDate}
                      onChange={(e) =>
                        setProjects(
                          replaceItem(projects, idx, { ...entry, startDate: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="End Date" required>
                    <input
                      value={entry.endDate}
                      onChange={(e) =>
                        setProjects(
                          replaceItem(projects, idx, { ...entry, endDate: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entity / Org">
                    <input
                      value={entry.entity ?? ""}
                      onChange={(e) =>
                        setProjects(
                          replaceItem(projects, idx, { ...entry, entity: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <div className="grid grid-cols-2 gap-2">
                    <FieldShell label="Type">
                      <input
                        value={entry.type ?? ""}
                        onChange={(e) =>
                          setProjects(
                            replaceItem(projects, idx, { ...entry, type: e.target.value }),
                          )
                        }
                        placeholder="application"
                        className={INPUT_CLASS}
                      />
                    </FieldShell>
                    <FieldShell label="Entry ID" required>
                      <input
                        value={entry.id}
                        onChange={(e) =>
                          setProjects(replaceItem(projects, idx, { ...entry, id: e.target.value }))
                        }
                        className={`${INPUT_CLASS} font-mono`}
                      />
                    </FieldShell>
                  </div>
                </div>

                <FieldShell label="Description" required>
                  <textarea
                    value={entry.description}
                    rows={2}
                    onChange={(e) =>
                      setProjects(
                        replaceItem(projects, idx, { ...entry, description: e.target.value }),
                      )
                    }
                    className={TEXTAREA_CLASS}
                  />
                </FieldShell>

                <FieldShell label="Highlights">
                  <StringListEditor
                    items={entry.highlights}
                    onChange={(highlights) =>
                      setProjects(replaceItem(projects, idx, { ...entry, highlights }))
                    }
                    addLabel="Add Highlight"
                    multiline
                  />
                </FieldShell>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Keywords">
                    <TagListInput
                      tags={entry.keywords}
                      onChange={(keywords) =>
                        setProjects(replaceItem(projects, idx, { ...entry, keywords }))
                      }
                    />
                  </FieldShell>
                  <FieldShell label="Roles">
                    <TagListInput
                      tags={entry.roles}
                      onChange={(roles) =>
                        setProjects(replaceItem(projects, idx, { ...entry, roles }))
                      }
                      placeholder="e.g. Author, Maintainer..."
                    />
                  </FieldShell>
                </div>

                <EmbeddedArtifactsEditor
                  artifacts={entry.artifacts}
                  registryArtifacts={props.registryArtifacts}
                  onChange={(artifacts) =>
                    setProjects(replaceItem(projects, idx, { ...entry, artifacts }))
                  }
                />

                <EvidenceListEditor
                  evidence={entry.evidence}
                  onChange={(evidence) =>
                    setProjects(replaceItem(projects, idx, { ...entry, evidence }))
                  }
                />
              </EntryCard>
            );
          })}
        </div>
      )}
    </div>
  );
}

export function EducationSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { education } = props.portfolio;

  function setEducation(next: EducationItem[]): void {
    props.onChange({ ...props.portfolio, education: next });
  }

  function handleAdd(): void {
    const existingIds: string[] = [];

    for (const item of education) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("edu", existingIds);

    const created: EducationItem = {
      id,
      institution: "University",
      area: "Computer Science",
      studyType: "B.S.",
      startDate: "2020-09",
      endDate: "2024-05",
      gpa: "",
      minors: [],
      courses: [],
      visibility: "public",
    };

    setEducation([created, ...education]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-primary">Education ({String(education.length)})</h3>
          <p className="text-xs text-muted-foreground">
            Degrees, majors, minors, GPA, and selected coursework.
          </p>
        </div>
        <button
          type="button"
          onClick={handleAdd}
          className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
        >
          <Plus className="h-3.5 w-3.5" />
          Add Education
        </button>
      </div>

      {education.length === 0 ? (
        <p className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
          No education entries yet.
        </p>
      ) : (
        <div className="space-y-2.5">
          {education.map((entry, idx) => {
            const isExpanded = isEntryExpanded(expanded, entry.id, idx);

            return (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.institution}
                subtitle={`${entry.studyType} · ${entry.area}`}
                dateRange={`${entry.startDate} – ${entry.endDate}`}
                expanded={isExpanded}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, education[0]?.id))
                }
                onMoveUp={idx > 0 ? () => setEducation(moveItem(education, idx, -1)) : undefined}
                onMoveDown={
                  idx < education.length - 1
                    ? () => setEducation(moveItem(education, idx, 1))
                    : undefined
                }
                onDelete={() => setEducation(removeItem(education, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setEducation(replaceItem(education, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Institution" required>
                    <input
                      value={entry.institution}
                      onChange={(e) =>
                        setEducation(
                          replaceItem(education, idx, { ...entry, institution: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Area / Major" required>
                    <input
                      value={entry.area}
                      onChange={(e) =>
                        setEducation(
                          replaceItem(education, idx, { ...entry, area: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Study Type / Degree" required>
                    <input
                      value={entry.studyType}
                      onChange={(e) =>
                        setEducation(
                          replaceItem(education, idx, { ...entry, studyType: e.target.value }),
                        )
                      }
                      placeholder="B.S."
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="GPA">
                    <input
                      value={entry.gpa}
                      onChange={(e) =>
                        setEducation(replaceItem(education, idx, { ...entry, gpa: e.target.value }))
                      }
                      placeholder="3.8"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Start Date" required>
                    <input
                      value={entry.startDate}
                      onChange={(e) =>
                        setEducation(
                          replaceItem(education, idx, { ...entry, startDate: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="End Date" required>
                    <input
                      value={entry.endDate}
                      onChange={(e) =>
                        setEducation(
                          replaceItem(education, idx, { ...entry, endDate: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Minors">
                    <TagListInput
                      tags={entry.minors}
                      onChange={(minors) =>
                        setEducation(replaceItem(education, idx, { ...entry, minors }))
                      }
                    />
                  </FieldShell>
                  <FieldShell label="Courses">
                    <TagListInput
                      tags={entry.courses}
                      onChange={(courses) =>
                        setEducation(replaceItem(education, idx, { ...entry, courses }))
                      }
                    />
                  </FieldShell>
                </div>
              </EntryCard>
            );
          })}
        </div>
      )}
    </div>
  );
}

export function SkillsLanguagesSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { skills, languages } = props.portfolio;

  function setSkills(next: SkillItem[]): void {
    props.onChange({ ...props.portfolio, skills: next });
  }

  function setLanguages(next: LanguageItem[]): void {
    props.onChange({ ...props.portfolio, languages: next });
  }

  function handleAddSkill(): void {
    const existingIds: string[] = [];

    for (const item of skills) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("skill", existingIds);

    const created: SkillItem = {
      id,
      name: "New Skill Group",
      level: "Proficient",
      keywords: [],
      visibility: "public",
    };

    setSkills([...skills, created]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  function handleAddLanguage(): void {
    const existingIds: string[] = [];

    for (const item of languages) {
      existingIds.push(item.id);
    }

    const created: LanguageItem = {
      id: generateEntryId("lang", existingIds),
      language: "English",
      fluency: "Native",
      visibility: "public",
    };

    setLanguages([...languages, created]);
  }

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Skill Groups ({String(skills.length)})
            </h3>
            <p className="text-xs text-muted-foreground">
              Categorized technical skills and keyword chips.
            </p>
          </div>
          <button
            type="button"
            onClick={handleAddSkill}
            className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Skill Group
          </button>
        </div>

        {skills.length === 0 ? (
          <p className="text-xs text-muted-foreground">No skill groups added yet.</p>
        ) : (
          <div className="space-y-2.5">
            {skills.map((entry, idx) => {
              const isExpanded = isEntryExpanded(expanded, entry.id, idx);

              return (
                <EntryCard
                  key={`${entry.id}-${String(idx)}`}
                  title={entry.name}
                  subtitle={`${entry.level} · ${String(entry.keywords.length)} keywords`}
                  expanded={isExpanded}
                  onToggleExpand={() =>
                    setExpanded((prev) => toggleExpandedEntry(prev, entry.id, skills[0]?.id))
                  }
                  onMoveUp={idx > 0 ? () => setSkills(moveItem(skills, idx, -1)) : undefined}
                  onMoveDown={
                    idx < skills.length - 1 ? () => setSkills(moveItem(skills, idx, 1)) : undefined
                  }
                  onDelete={() => setSkills(removeItem(skills, idx))}
                  badges={
                    <VisibilityPill
                      value={entry.visibility}
                      onChange={(visibility) =>
                        setSkills(replaceItem(skills, idx, { ...entry, visibility }))
                      }
                    />
                  }
                >
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <FieldShell label="Category Name" required>
                      <input
                        value={entry.name}
                        onChange={(e) =>
                          setSkills(replaceItem(skills, idx, { ...entry, name: e.target.value }))
                        }
                        className={INPUT_CLASS}
                      />
                    </FieldShell>
                    <FieldShell label="Proficiency Level" required>
                      <input
                        value={entry.level}
                        onChange={(e) =>
                          setSkills(replaceItem(skills, idx, { ...entry, level: e.target.value }))
                        }
                        placeholder="Expert"
                        className={INPUT_CLASS}
                      />
                    </FieldShell>
                    <FieldShell label="Entry ID" required>
                      <input
                        value={entry.id}
                        onChange={(e) =>
                          setSkills(replaceItem(skills, idx, { ...entry, id: e.target.value }))
                        }
                        className={`${INPUT_CLASS} font-mono`}
                      />
                    </FieldShell>
                  </div>

                  <FieldShell label="Keywords">
                    <TagListInput
                      tags={entry.keywords}
                      onChange={(keywords) =>
                        setSkills(replaceItem(skills, idx, { ...entry, keywords }))
                      }
                    />
                  </FieldShell>
                </EntryCard>
              );
            })}
          </div>
        )}
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Languages ({String(languages.length)})
            </h3>
            <p className="text-xs text-muted-foreground">Spoken languages and fluency.</p>
          </div>
          <button
            type="button"
            onClick={handleAddLanguage}
            className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Language
          </button>
        </div>

        {languages.length === 0 ? (
          <p className="text-xs text-muted-foreground">No languages added yet.</p>
        ) : (
          <div className="space-y-2">
            {languages.map((lang, idx) => (
              <div
                key={`${lang.id}-${String(idx)}`}
                className="grid grid-cols-1 gap-2 rounded border border-border bg-background/60 p-2.5 sm:grid-cols-12 sm:items-end"
              >
                <div className="sm:col-span-4">
                  <FieldShell label="Language" required>
                    <input
                      value={lang.language}
                      onChange={(e) =>
                        setLanguages(
                          replaceItem(languages, idx, { ...lang, language: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="sm:col-span-3">
                  <FieldShell label="Fluency" required>
                    <input
                      value={lang.fluency}
                      onChange={(e) =>
                        setLanguages(
                          replaceItem(languages, idx, { ...lang, fluency: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>
                <div className="sm:col-span-2">
                  <FieldShell label="ID" required>
                    <input
                      value={lang.id}
                      onChange={(e) =>
                        setLanguages(replaceItem(languages, idx, { ...lang, id: e.target.value }))
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                </div>
                <div className="flex items-center justify-end gap-1.5 sm:col-span-3">
                  <VisibilityPill
                    value={lang.visibility}
                    onChange={(visibility) =>
                      setLanguages(replaceItem(languages, idx, { ...lang, visibility }))
                    }
                  />
                  <button
                    type="button"
                    aria-label={`Delete ${lang.language}`}
                    onClick={() => setLanguages(removeItem(languages, idx))}
                    className="rounded border border-border bg-popover p-1.5 text-muted-foreground hover:border-destructive hover:text-destructive"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

export function VolunteerSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { volunteer } = props.portfolio;

  function setVolunteer(next: VolunteerItem[]): void {
    props.onChange({ ...props.portfolio, volunteer: next });
  }

  function handleAdd(): void {
    const existingIds: string[] = [];

    for (const item of volunteer) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("vol", existingIds);

    const created: VolunteerItem = {
      id,
      organization: "Community Organization",
      position: "Volunteer",
      startDate: "2026-01",
      endDate: "Present",
      summary: "",
      highlights: [],
      visibility: "public",
    };

    setVolunteer([created, ...volunteer]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-primary">
            Volunteering ({String(volunteer.length)})
          </h3>
          <p className="text-xs text-muted-foreground">
            Open-source, mentorship, and community leadership entries.
          </p>
        </div>
        <button
          type="button"
          onClick={handleAdd}
          className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
        >
          <Plus className="h-3.5 w-3.5" />
          Add Volunteer Entry
        </button>
      </div>

      {volunteer.length === 0 ? (
        <p className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
          No volunteer entries yet.
        </p>
      ) : (
        <div className="space-y-2.5">
          {volunteer.map((entry, idx) => {
            const isExpanded = isEntryExpanded(expanded, entry.id, idx);

            return (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.organization}
                subtitle={entry.position}
                dateRange={`${entry.startDate} – ${entry.endDate}`}
                expanded={isExpanded}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, volunteer[0]?.id))
                }
                onMoveUp={idx > 0 ? () => setVolunteer(moveItem(volunteer, idx, -1)) : undefined}
                onMoveDown={
                  idx < volunteer.length - 1
                    ? () => setVolunteer(moveItem(volunteer, idx, 1))
                    : undefined
                }
                onDelete={() => setVolunteer(removeItem(volunteer, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setVolunteer(replaceItem(volunteer, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Organization" required>
                    <input
                      value={entry.organization}
                      onChange={(e) =>
                        setVolunteer(
                          replaceItem(volunteer, idx, { ...entry, organization: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Position" required>
                    <input
                      value={entry.position}
                      onChange={(e) =>
                        setVolunteer(
                          replaceItem(volunteer, idx, { ...entry, position: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Start Date" required>
                    <input
                      value={entry.startDate}
                      onChange={(e) =>
                        setVolunteer(
                          replaceItem(volunteer, idx, { ...entry, startDate: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="End Date" required>
                    <input
                      value={entry.endDate}
                      onChange={(e) =>
                        setVolunteer(
                          replaceItem(volunteer, idx, { ...entry, endDate: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Website">
                    <input
                      value={entry.website ?? ""}
                      onChange={(e) =>
                        setVolunteer(
                          replaceItem(volunteer, idx, { ...entry, website: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entry ID" required>
                    <input
                      value={entry.id}
                      onChange={(e) =>
                        setVolunteer(replaceItem(volunteer, idx, { ...entry, id: e.target.value }))
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Summary">
                  <textarea
                    value={entry.summary}
                    rows={2}
                    onChange={(e) =>
                      setVolunteer(
                        replaceItem(volunteer, idx, { ...entry, summary: e.target.value }),
                      )
                    }
                    className={TEXTAREA_CLASS}
                  />
                </FieldShell>

                <FieldShell label="Highlights">
                  <StringListEditor
                    items={entry.highlights}
                    onChange={(highlights) =>
                      setVolunteer(replaceItem(volunteer, idx, { ...entry, highlights }))
                    }
                    addLabel="Add Highlight"
                    multiline
                  />
                </FieldShell>
              </EntryCard>
            );
          })}
        </div>
      )}
    </div>
  );
}

export function AwardsPublicationsSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { awards, publications } = props.portfolio;

  function setAwards(next: AwardItem[]): void {
    props.onChange({ ...props.portfolio, awards: next });
  }

  function setPublications(next: PublicationItem[]): void {
    props.onChange({ ...props.portfolio, publications: next });
  }

  function handleAddAward(): void {
    const existingIds: string[] = [];

    for (const item of awards) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("award", existingIds);

    const created: AwardItem = {
      id,
      title: "New Award",
      entity: "Awarding Body",
      year: String(new Date().getFullYear()),
      snippet: "",
      artifacts: [],
      visibility: "public",
    };

    setAwards([created, ...awards]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  function handleAddPublication(): void {
    const existingIds: string[] = [];

    for (const item of publications) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("pub", existingIds);

    const created: PublicationItem = {
      id,
      name: "New Publication",
      visibility: "public",
    };

    setPublications([created, ...publications]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">Awards ({String(awards.length)})</h3>
            <p className="text-xs text-muted-foreground">Honors, prizes, and certifications.</p>
          </div>
          <button
            type="button"
            onClick={handleAddAward}
            className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Award
          </button>
        </div>

        {awards.length === 0 ? (
          <p className="text-xs text-muted-foreground">No awards added yet.</p>
        ) : (
          <div className="space-y-2.5">
            {awards.map((entry, idx) => (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.title}
                subtitle={entry.entity}
                dateRange={entry.year}
                expanded={expanded !== null && expanded.includes(entry.id)}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, undefined))
                }
                onMoveUp={idx > 0 ? () => setAwards(moveItem(awards, idx, -1)) : undefined}
                onMoveDown={
                  idx < awards.length - 1 ? () => setAwards(moveItem(awards, idx, 1)) : undefined
                }
                onDelete={() => setAwards(removeItem(awards, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setAwards(replaceItem(awards, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Title" required>
                    <input
                      value={entry.title}
                      onChange={(e) =>
                        setAwards(replaceItem(awards, idx, { ...entry, title: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entity" required>
                    <input
                      value={entry.entity}
                      onChange={(e) =>
                        setAwards(replaceItem(awards, idx, { ...entry, entity: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Year" required>
                    <input
                      value={entry.year}
                      onChange={(e) =>
                        setAwards(replaceItem(awards, idx, { ...entry, year: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entry ID" required>
                    <input
                      value={entry.id}
                      onChange={(e) =>
                        setAwards(replaceItem(awards, idx, { ...entry, id: e.target.value }))
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Snippet">
                  <textarea
                    value={entry.snippet}
                    rows={2}
                    onChange={(e) =>
                      setAwards(replaceItem(awards, idx, { ...entry, snippet: e.target.value }))
                    }
                    className={TEXTAREA_CLASS}
                  />
                </FieldShell>

                <EmbeddedArtifactsEditor
                  artifacts={entry.artifacts}
                  registryArtifacts={props.registryArtifacts}
                  onChange={(artifacts) =>
                    setAwards(replaceItem(awards, idx, { ...entry, artifacts }))
                  }
                />
              </EntryCard>
            ))}
          </div>
        )}
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Publications ({String(publications.length)})
            </h3>
            <p className="text-xs text-muted-foreground">Papers, talks, and published articles.</p>
          </div>
          <button
            type="button"
            onClick={handleAddPublication}
            className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Publication
          </button>
        </div>

        {publications.length === 0 ? (
          <p className="text-xs text-muted-foreground">No publications added yet.</p>
        ) : (
          <div className="space-y-2.5">
            {publications.map((entry, idx) => (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.name}
                subtitle={entry.publisher}
                dateRange={entry.releaseDate}
                expanded={expanded !== null && expanded.includes(entry.id)}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, undefined))
                }
                onMoveUp={
                  idx > 0 ? () => setPublications(moveItem(publications, idx, -1)) : undefined
                }
                onMoveDown={
                  idx < publications.length - 1
                    ? () => setPublications(moveItem(publications, idx, 1))
                    : undefined
                }
                onDelete={() => setPublications(removeItem(publications, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setPublications(replaceItem(publications, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Title / Name" required>
                    <input
                      value={entry.name}
                      onChange={(e) =>
                        setPublications(
                          replaceItem(publications, idx, { ...entry, name: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Publisher">
                    <input
                      value={entry.publisher ?? ""}
                      onChange={(e) =>
                        setPublications(
                          replaceItem(publications, idx, { ...entry, publisher: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Release Date">
                    <input
                      value={entry.releaseDate ?? ""}
                      onChange={(e) =>
                        setPublications(
                          replaceItem(publications, idx, {
                            ...entry,
                            releaseDate: e.target.value,
                          }),
                        )
                      }
                      placeholder="YYYY-MM-DD"
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Website">
                    <input
                      value={entry.website ?? ""}
                      onChange={(e) =>
                        setPublications(
                          replaceItem(publications, idx, { ...entry, website: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Summary">
                  <textarea
                    value={entry.summary ?? ""}
                    rows={2}
                    onChange={(e) =>
                      setPublications(
                        replaceItem(publications, idx, { ...entry, summary: e.target.value }),
                      )
                    }
                    className={TEXTAREA_CLASS}
                  />
                </FieldShell>
              </EntryCard>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

export function InterestsReferencesSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { interests, references } = props.portfolio;

  function setInterests(next: InterestItem[]): void {
    props.onChange({ ...props.portfolio, interests: next });
  }

  function setReferences(next: EndorsementItem[]): void {
    props.onChange({ ...props.portfolio, references: next });
  }

  function handleAddInterest(): void {
    const existingIds: string[] = [];

    for (const item of interests) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("int", existingIds);

    const created: InterestItem = {
      id,
      name: "New Interest",
      keywords: [],
      visibility: "public",
    };

    setInterests([...interests, created]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  function handleAddReference(): void {
    const existingIds: string[] = [];

    for (const item of references) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("endorse", existingIds);

    const created: EndorsementItem = {
      id,
      name: "Colleague Name",
      reference: "Endorsement quote...",
      visibility: "public",
    };

    setReferences([...references, created]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Interests ({String(interests.length)})
            </h3>
            <p className="text-xs text-muted-foreground">Personal topics and hobbies.</p>
          </div>
          <button
            type="button"
            onClick={handleAddInterest}
            className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Interest
          </button>
        </div>

        {interests.length === 0 ? (
          <p className="text-xs text-muted-foreground">No interests added yet.</p>
        ) : (
          <div className="space-y-2.5">
            {interests.map((entry, idx) => (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.name}
                subtitle={`${String(entry.keywords.length)} keywords`}
                expanded={expanded !== null && expanded.includes(entry.id)}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, undefined))
                }
                onMoveUp={idx > 0 ? () => setInterests(moveItem(interests, idx, -1)) : undefined}
                onMoveDown={
                  idx < interests.length - 1
                    ? () => setInterests(moveItem(interests, idx, 1))
                    : undefined
                }
                onDelete={() => setInterests(removeItem(interests, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setInterests(replaceItem(interests, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Name" required>
                    <input
                      value={entry.name}
                      onChange={(e) =>
                        setInterests(
                          replaceItem(interests, idx, { ...entry, name: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entry ID" required>
                    <input
                      value={entry.id}
                      onChange={(e) =>
                        setInterests(replaceItem(interests, idx, { ...entry, id: e.target.value }))
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Keywords">
                  <TagListInput
                    tags={entry.keywords}
                    onChange={(keywords) =>
                      setInterests(replaceItem(interests, idx, { ...entry, keywords }))
                    }
                  />
                </FieldShell>
              </EntryCard>
            ))}
          </div>
        )}
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-bold text-primary">
              Endorsements / References ({String(references.length)})
            </h3>
            <p className="text-xs text-muted-foreground">
              Testimonials from peers, managers, and collaborators.
            </p>
          </div>
          <button
            type="button"
            onClick={handleAddReference}
            className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            Add Endorsement
          </button>
        </div>

        {references.length === 0 ? (
          <p className="text-xs text-muted-foreground">No endorsements added yet.</p>
        ) : (
          <div className="space-y-2.5">
            {references.map((entry, idx) => (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.name}
                subtitle={[entry.title, entry.company].filter(Boolean).join(" · ")}
                expanded={expanded !== null && expanded.includes(entry.id)}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, undefined))
                }
                onMoveUp={idx > 0 ? () => setReferences(moveItem(references, idx, -1)) : undefined}
                onMoveDown={
                  idx < references.length - 1
                    ? () => setReferences(moveItem(references, idx, 1))
                    : undefined
                }
                onDelete={() => setReferences(removeItem(references, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setReferences(replaceItem(references, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Author Name" required>
                    <input
                      value={entry.name}
                      onChange={(e) =>
                        setReferences(
                          replaceItem(references, idx, { ...entry, name: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entry ID" required>
                    <input
                      value={entry.id}
                      onChange={(e) =>
                        setReferences(
                          replaceItem(references, idx, { ...entry, id: e.target.value }),
                        )
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                  <FieldShell label="Role / Title">
                    <input
                      value={entry.title ?? ""}
                      onChange={(e) =>
                        setReferences(
                          replaceItem(references, idx, { ...entry, title: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Company">
                    <input
                      value={entry.company ?? ""}
                      onChange={(e) =>
                        setReferences(
                          replaceItem(references, idx, { ...entry, company: e.target.value }),
                        )
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Endorsement Quote" required>
                  <textarea
                    value={entry.reference}
                    rows={3}
                    onChange={(e) =>
                      setReferences(
                        replaceItem(references, idx, { ...entry, reference: e.target.value }),
                      )
                    }
                    className={TEXTAREA_CLASS}
                  />
                </FieldShell>
              </EntryCard>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

export function FaqSection(props: SectionEditorProps) {
  const [expanded, setExpanded] = useState<string[] | null>(null);
  const { faq } = props.portfolio;

  function setFaq(next: FaqItem[]): void {
    props.onChange({ ...props.portfolio, faq: next });
  }

  function handleAdd(): void {
    const existingIds: string[] = [];

    for (const item of faq) {
      existingIds.push(item.id);
    }

    const id = generateEntryId("faq", existingIds);

    const created: FaqItem = {
      id,
      category: "General",
      question: "New Question",
      answer: "Answer...",
      visibility: "public",
    };

    setFaq([...faq, created]);
    setExpanded((prev) => addExpandedEntry(prev, id));
  }

  return (
    <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-primary">FAQ ({String(faq.length)})</h3>
          <p className="text-xs text-muted-foreground">
            Questions grouped by category on the public `/faq` page.
          </p>
        </div>
        <button
          type="button"
          onClick={handleAdd}
          className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
        >
          <Plus className="h-3.5 w-3.5" />
          Add FAQ
        </button>
      </div>

      {faq.length === 0 ? (
        <p className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
          No FAQ items yet.
        </p>
      ) : (
        <div className="space-y-2.5">
          {faq.map((entry, idx) => {
            const isExpanded = isEntryExpanded(expanded, entry.id, idx);

            return (
              <EntryCard
                key={`${entry.id}-${String(idx)}`}
                title={entry.question}
                subtitle={entry.category}
                expanded={isExpanded}
                onToggleExpand={() =>
                  setExpanded((prev) => toggleExpandedEntry(prev, entry.id, faq[0]?.id))
                }
                onMoveUp={idx > 0 ? () => setFaq(moveItem(faq, idx, -1)) : undefined}
                onMoveDown={idx < faq.length - 1 ? () => setFaq(moveItem(faq, idx, 1)) : undefined}
                onDelete={() => setFaq(removeItem(faq, idx))}
                badges={
                  <VisibilityPill
                    value={entry.visibility}
                    onChange={(visibility) =>
                      setFaq(replaceItem(faq, idx, { ...entry, visibility }))
                    }
                  />
                }
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FieldShell label="Category" required>
                    <input
                      value={entry.category}
                      onChange={(e) =>
                        setFaq(replaceItem(faq, idx, { ...entry, category: e.target.value }))
                      }
                      className={INPUT_CLASS}
                    />
                  </FieldShell>
                  <FieldShell label="Entry ID" required>
                    <input
                      value={entry.id}
                      onChange={(e) =>
                        setFaq(replaceItem(faq, idx, { ...entry, id: e.target.value }))
                      }
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </FieldShell>
                </div>

                <FieldShell label="Question" required>
                  <input
                    value={entry.question}
                    onChange={(e) =>
                      setFaq(replaceItem(faq, idx, { ...entry, question: e.target.value }))
                    }
                    className={INPUT_CLASS}
                  />
                </FieldShell>

                <FieldShell label="Answer" required>
                  <textarea
                    value={entry.answer}
                    rows={3}
                    onChange={(e) =>
                      setFaq(replaceItem(faq, idx, { ...entry, answer: e.target.value }))
                    }
                    className={TEXTAREA_CLASS}
                  />
                </FieldShell>
              </EntryCard>
            );
          })}
        </div>
      )}
    </div>
  );
}

export function ArtifactsSection(props: SectionEditorProps) {
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [artifactTitle, setArtifactTitle] = useState("");
  const [artifactVisibility, setArtifactVisibility] = useState<"private" | "public">("private");
  const [artifactGallery, setArtifactGallery] = useState(false);
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const [uploadStatus, setUploadStatus] = useState("");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [deletingArtifactId, setDeletingArtifactId] = useState<string | null>(null);

  async function handleUploadArtifact(): Promise<void> {
    if (selectedFile === null || uploading) {
      return;
    }

    const title =
      artifactTitle.trim().length > 0 ? artifactTitle.trim() : deriveImageTitle(selectedFile.name);

    setUploading(true);
    setUploadStatus("");

    try {
      await uploadArtifact({
        title,
        kind: "image",
        visibility: artifactVisibility,
        gallery: artifactGallery,
        file: selectedFile,
      });
      setArtifactTitle("");
      setSelectedFile(null);

      if (fileInputRef.current !== null) {
        fileInputRef.current.value = "";
      }

      await props.onRefresh();
      setUploadStatus(`Uploaded artifact "${title}"`);
    } catch (error) {
      setUploadStatus(error instanceof Error ? error.message : "Failed uploading artifact");
    } finally {
      setUploading(false);
    }
  }

  async function handleDeleteArtifact(art: Artifact): Promise<void> {
    setDeletingArtifactId(art.id);

    try {
      await deleteArtifact(art.id);
      setConfirmDeleteId(null);
      await props.onRefresh();
      setUploadStatus(`Deleted artifact "${art.title}"`);
    } catch (error) {
      setUploadStatus(error instanceof Error ? error.message : "Failed deleting artifact");
    } finally {
      setDeletingArtifactId(null);
    }
  }

  function attachToPortfolio(art: Artifact): void {
    const exists = props.portfolio.artifacts.some(
      (existing) => existing.id === art.id || existing.assetKey === art.assetKey,
    );

    if (exists) {
      return;
    }

    props.onChange({
      ...props.portfolio,
      artifacts: [...props.portfolio.artifacts, toPortfolioArtifact(art)],
    });
  }

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div>
          <h3 className="text-sm font-bold text-primary">
            Portfolio-Level Artifacts ({String(props.portfolio.artifacts.length)})
          </h3>
          <p className="text-xs text-muted-foreground">
            Embedded directly in MasterPortfolio (`portfolio.artifacts`). Registry metadata is
            projected automatically to schema-valid fields on save.
          </p>
        </div>

        <EmbeddedArtifactsEditor
          artifacts={props.portfolio.artifacts}
          registryArtifacts={props.registryArtifacts}
          onChange={(artifacts) => props.onChange({ ...props.portfolio, artifacts })}
          label="Master Portfolio Artifacts"
        />
      </div>

      <div className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div>
          <h3 className="text-sm font-bold text-primary">
            Artifacts Registry ({String(props.registryArtifacts.length)})
          </h3>
          <p className="text-xs text-muted-foreground">
            Upload images to the unified `asset://` object store, then attach them to Work,
            Projects, Awards, or Portfolio.
          </p>
        </div>

        <div className="space-y-2 rounded border border-border bg-popover/50 p-3">
          <input
            value={artifactTitle}
            onChange={(e) => setArtifactTitle(e.target.value)}
            placeholder="Artifact title (optional)"
            className={INPUT_CLASS}
          />
          <div className="flex flex-wrap items-center gap-2">
            <select
              value={artifactVisibility}
              onChange={(e) =>
                setArtifactVisibility(e.target.value === "public" ? "public" : "private")
              }
              className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
            >
              <option value="private">Private</option>
              <option value="public">Public</option>
            </select>
            <input
              ref={fileInputRef}
              type="file"
              accept={IMAGE_FILE_ACCEPT}
              onChange={(e) => setSelectedFile(e.target.files?.[0] ?? null)}
              className="min-w-0 flex-1 text-xs text-foreground"
            />
          </div>
          {selectedFile !== null && isHeicFile(selectedFile.name, selectedFile.type) && (
            <p className="text-[11px] text-muted-foreground">
              HEIC image will be converted to JPEG on upload.
            </p>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label className="flex items-center gap-2 text-xs text-foreground">
              <input
                type="checkbox"
                checked={artifactGallery}
                onChange={(e) => setArtifactGallery(e.target.checked)}
              />
              <span>Show in homepage gallery</span>
            </label>
            <button
              type="button"
              disabled={selectedFile === null || uploading}
              onClick={() => {
                void handleUploadArtifact();
              }}
              className="inline-flex items-center gap-1 rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Upload className="h-3.5 w-3.5" />
              {uploading ? "Uploading..." : "Upload Artifact"}
            </button>
          </div>
          {uploadStatus.length > 0 && (
            <p className="break-words rounded border border-border bg-card px-2.5 py-1 text-xs text-foreground [overflow-wrap:anywhere]">
              {uploadStatus}
            </p>
          )}
        </div>

        <div className="max-h-96 space-y-2 overflow-y-auto overflow-x-hidden">
          {props.registryArtifacts.length === 0 ? (
            <p className="rounded border border-border bg-popover/40 p-4 text-center text-xs text-muted-foreground">
              No artifacts uploaded yet.
            </p>
          ) : (
            props.registryArtifacts.map((art) => {
              const attached = props.portfolio.artifacts.some(
                (existing) => existing.id === art.id || existing.assetKey === art.assetKey,
              );

              const isConfirmingDelete = confirmDeleteId === art.id;
              const isDeleting = deletingArtifactId === art.id;

              return (
                <div
                  key={art.id}
                  className="flex min-w-0 items-center justify-between gap-2 overflow-hidden rounded border border-border bg-background/60 px-3 py-2 text-xs"
                >
                  {art.kind === "image" && (
                    <img
                      src={artifactFileUrl(art.id)}
                      alt={art.alt ?? art.title}
                      loading="lazy"
                      className="h-10 w-10 shrink-0 rounded border border-border object-cover"
                    />
                  )}
                  <div className="min-w-0 flex-1">
                    <p className="break-words font-semibold text-foreground [overflow-wrap:anywhere]">
                      {art.title}
                    </p>
                    <p
                      title={art.assetKey}
                      className="truncate font-mono text-[11px] text-muted-foreground"
                    >
                      {art.assetKey}
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    {art.gallery === true && (
                      <span className="rounded bg-primary/20 px-1.5 py-0.5 text-[10px] font-semibold text-primary">
                        gallery
                      </span>
                    )}
                    <span className="rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] text-popover-foreground">
                      {art.visibility}
                    </span>
                    <button
                      type="button"
                      disabled={attached}
                      onClick={() => attachToPortfolio(art)}
                      className="rounded border border-border bg-popover px-2 py-1 text-[10px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-45"
                    >
                      {attached ? "Attached" : "+ Portfolio"}
                    </button>
                    {isConfirmingDelete ? (
                      <div className="flex items-center gap-1">
                        <button
                          type="button"
                          disabled={isDeleting}
                          onClick={() => {
                            void handleDeleteArtifact(art);
                          }}
                          className="rounded bg-destructive px-2 py-1 text-[11px] font-semibold text-destructive-foreground disabled:opacity-50"
                        >
                          Delete
                        </button>
                        <button
                          type="button"
                          onClick={() => setConfirmDeleteId(null)}
                          className="rounded border border-border bg-popover px-1.5 py-1 text-[11px]"
                        >
                          No
                        </button>
                      </div>
                    ) : (
                      <button
                        type="button"
                        aria-label={`Delete ${art.title}`}
                        onClick={() => setConfirmDeleteId(art.id)}
                        className="rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                      >
                        <Trash2 className="h-3 w-3" />
                      </button>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
