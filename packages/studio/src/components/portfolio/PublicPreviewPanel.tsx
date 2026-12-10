import { Eye, EyeOff, Globe, Lock, ShieldCheck } from "lucide-react";

import type { MasterPortfolio } from "../../api/schema.js";
import { buildPublicPreview } from "../../portfolio/model.js";

export interface PublicPreviewPanelProps {
  readonly portfolio: MasterPortfolio;
}

export function PublicPreviewPanel(props: PublicPreviewPanelProps) {
  const { publicPortfolio, redaction } = buildPublicPreview(props.portfolio);

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div className="rounded-lg border border-success/70 bg-card p-3 shadow-sm">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold text-muted-foreground">
            <Eye className="h-3.5 w-3.5 text-success" />
            Public Entries
          </div>
          <p className="mt-1 text-lg font-bold text-foreground">
            {String(redaction.publicEntriesCount)}
          </p>
        </div>

        <div className="rounded-lg border border-border bg-card p-3 shadow-sm">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold text-muted-foreground">
            <EyeOff className="h-3.5 w-3.5 text-primary" />
            Private Entries Hidden
          </div>
          <p className="mt-1 text-lg font-bold text-foreground">
            {String(redaction.hiddenEntriesCount)}
          </p>
        </div>

        <div className="rounded-lg border border-border bg-card p-3 shadow-sm">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold text-muted-foreground">
            <Lock className="h-3.5 w-3.5 text-primary" />
            Evidence Items Stripped
          </div>
          <p className="mt-1 text-lg font-bold text-foreground">
            {String(redaction.strippedEvidenceCount)}
          </p>
        </div>

        <div className="rounded-lg border border-border bg-card p-3 shadow-sm">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold text-muted-foreground">
            <ShieldCheck className="h-3.5 w-3.5 text-success" />
            PII Fields Redacted
          </div>
          <p className="mt-1 text-lg font-bold text-foreground">
            {String(redaction.strippedPiiFields.length)}
          </p>
          {redaction.strippedPiiFields.length > 0 && (
            <p className="mt-0.5 truncate font-mono text-[10px] text-muted-foreground">
              {redaction.strippedPiiFields.join(", ")}
            </p>
          )}
        </div>
      </div>

      <div className="space-y-4 rounded-lg border border-border bg-card p-4 shadow-sm">
        <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border pb-3">
          <div className="space-y-1">
            <div className="flex items-center gap-2">
              <Globe className="h-4 w-4 text-primary" />
              <h3 className="text-base font-bold text-primary">{publicPortfolio.basic.name}</h3>
            </div>
            <p className="text-xs font-semibold text-foreground">{publicPortfolio.basic.label}</p>
            <p className="text-xs text-muted-foreground">
              {publicPortfolio.basic.location.city}
              {publicPortfolio.basic.location.region.length > 0
                ? `, ${publicPortfolio.basic.location.region}`
                : ""}
              {publicPortfolio.basic.location.countryCode.length > 0
                ? ` (${publicPortfolio.basic.location.countryCode})`
                : ""}
              {" · "}
              {publicPortfolio.basic.email}
              {" · "}
              {publicPortfolio.basic.website}
            </p>
          </div>
          <span className="rounded border border-success bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-foreground">
            Sanitized `ToPublicPortfolio` Preview
          </span>
        </div>

        {publicPortfolio.custom.bio.length > 0 ? (
          <div className="space-y-1.5 text-xs text-foreground">
            {publicPortfolio.custom.bio.map((line, idx) => (
              <p key={`bio-${String(idx)}`}>{line}</p>
            ))}
          </div>
        ) : (
          publicPortfolio.basic.summary.length > 0 && (
            <p className="text-xs text-foreground">{publicPortfolio.basic.summary}</p>
          )
        )}

        {publicPortfolio.custom.keywordTags.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {publicPortfolio.custom.keywordTags.map((tag, idx) => (
              <span
                key={`kw-${String(idx)}`}
                className="rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-medium text-popover-foreground"
              >
                {tag}
              </span>
            ))}
          </div>
        )}

        {publicPortfolio.custom.contacts.length > 0 && (
          <div className="flex flex-wrap gap-2">
            {publicPortfolio.custom.contacts.map((contact, idx) => (
              <span
                key={`c-${String(idx)}`}
                className="rounded bg-secondary px-2.5 py-1 text-[11px] font-semibold text-secondary-foreground"
              >
                {contact.key}: {contact.value}
              </span>
            ))}
          </div>
        )}

        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <div className="space-y-2">
            <h4 className="text-xs font-bold text-primary">
              Public Work ({String(publicPortfolio.work.length)})
            </h4>
            {publicPortfolio.work.length === 0 ? (
              <p className="text-xs text-muted-foreground">No public work entries.</p>
            ) : (
              publicPortfolio.work.map((item) => (
                <div
                  key={item.id}
                  className="space-y-1 rounded border border-border bg-background/60 p-2.5 text-xs"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-bold text-foreground">
                      {item.position} @ {item.company}
                    </span>
                    <span className="text-[11px] text-muted-foreground">
                      {item.startDate} – {item.endDate}
                    </span>
                  </div>
                  {item.highlights.length > 0 && (
                    <ul className="list-disc space-y-0.5 pl-4 text-[11px] text-foreground">
                      {item.highlights.map((hl, idx) => (
                        <li key={`hl-${String(idx)}`}>{hl}</li>
                      ))}
                    </ul>
                  )}
                </div>
              ))
            )}
          </div>

          <div className="space-y-2">
            <h4 className="text-xs font-bold text-primary">
              Public Projects ({String(publicPortfolio.projects.length)})
            </h4>
            {publicPortfolio.projects.length === 0 ? (
              <p className="text-xs text-muted-foreground">No public project entries.</p>
            ) : (
              publicPortfolio.projects.map((item) => (
                <div
                  key={item.id}
                  className="space-y-1 rounded border border-border bg-background/60 p-2.5 text-xs"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-bold text-foreground">
                      {item.name}
                      {item.featured ? " ★" : ""}
                    </span>
                    <span className="text-[11px] text-muted-foreground">
                      {item.startDate} – {item.endDate}
                    </span>
                  </div>
                  <p className="text-[11px] text-muted-foreground">{item.description}</p>
                </div>
              ))
            )}
          </div>
        </div>

        <div className="grid grid-cols-1 gap-4 border-t border-border pt-3 lg:grid-cols-3">
          <div className="space-y-1.5">
            <h4 className="text-xs font-bold text-primary">
              Skills ({String(publicPortfolio.skills.length)})
            </h4>
            {publicPortfolio.skills.map((skill) => (
              <div key={skill.id} className="text-[11px] text-foreground">
                <span className="font-semibold">{skill.name}:</span>{" "}
                <span className="text-muted-foreground">{skill.keywords.join(", ")}</span>
              </div>
            ))}
          </div>

          <div className="space-y-1.5">
            <h4 className="text-xs font-bold text-primary">
              Education ({String(publicPortfolio.education.length)})
            </h4>
            {publicPortfolio.education.map((edu) => (
              <div key={edu.id} className="text-[11px] text-foreground">
                <p className="font-semibold">{edu.institution}</p>
                <p className="text-muted-foreground">
                  {edu.studyType} {edu.area}
                </p>
              </div>
            ))}
          </div>

          <div className="space-y-1.5">
            <h4 className="text-xs font-bold text-primary">
              FAQ ({String(publicPortfolio.faq.length)}) &amp; Artifacts (
              {String(publicPortfolio.artifacts.length)})
            </h4>
            <p className="text-[11px] text-muted-foreground">
              {String(publicPortfolio.faq.length)} public FAQ items ·{" "}
              {String(publicPortfolio.artifacts.length)} public portfolio artifacts (
              {String(redaction.hiddenArtifactsCount)} private artifacts omitted).
            </p>
          </div>
        </div>
      </div>
    </div>
  );
}
