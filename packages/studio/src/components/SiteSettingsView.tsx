import { Check, Copy, Globe, RefreshCw, Save } from "lucide-react";
import { useEffect, useState } from "react";

import { updateSiteConfig } from "../api/client.js";
import type { SiteConfig, SiteConfigResponse } from "../api/schema.js";
import { AlertBanner, Badge } from "./ui.js";

export interface SiteSettingsViewProps {
  readonly state: SiteConfigResponse | null;
  readonly onStateChange: (next: SiteConfigResponse) => void;
  readonly onRefresh: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

function parseAllowedOrigins(raw: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();

  for (const part of raw.split(/[\n,]/)) {
    const trimmed = part.trim().replace(/\/+$/, "");

    if (trimmed.length === 0 || seen.has(trimmed)) {
      continue;
    }

    seen.add(trimmed);
    out.push(trimmed);
  }

  return out;
}

interface CopyRowProps {
  readonly label: string;
  readonly value: string;
  readonly copiedKey: string;
  readonly rowKey: string;
  readonly onCopy: (key: string, val: string) => void;
}

function CopyRow(props: CopyRowProps) {
  const isCopied = props.copiedKey === props.rowKey;
  const hasValue = props.value.length > 0;

  return (
    <div className="flex items-center justify-between gap-2 rounded border border-border bg-background/60 px-2.5 py-1.5 text-xs">
      <div className="min-w-0">
        <div className="text-[11px] font-medium text-muted-foreground">{props.label}</div>
        <div className="truncate font-mono text-[11px] text-foreground">
          {hasValue ? props.value : "(not configured)"}
        </div>
      </div>
      {hasValue && (
        <button
          type="button"
          onClick={() => props.onCopy(props.rowKey, props.value)}
          className="btn btn-sm shrink-0 px-2 py-1"
          aria-label={`Copy ${props.label}`}
        >
          {isCopied ? <Check className="h-3 w-3 text-success" /> : <Copy className="h-3 w-3" />}
        </button>
      )}
    </div>
  );
}

export function SiteSettingsView(props: SiteSettingsViewProps) {
  const [draft, setDraft] = useState<SiteConfig | null>(null);
  const [allowedOriginsText, setAllowedOriginsText] = useState("");
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [localError, setLocalError] = useState("");
  const [copiedKey, setCopiedKey] = useState("");

  useEffect(() => {
    if (props.state === null) {
      return;
    }

    setDraft(props.state.config);
    setAllowedOriginsText(props.state.config.allowedOrigins.join("\n"));
  }, [props.state]);

  function handleCopy(key: string, value: string): void {
    void navigator.clipboard.writeText(value).then(() => {
      setCopiedKey(key);
      window.setTimeout(() => {
        setCopiedKey((prev) => (prev === key ? "" : prev));
      }, 1500);
    });
  }

  async function handleSave(): Promise<void> {
    if (draft === null) {
      return;
    }

    setBusyAction("save");
    setLocalError("");

    try {
      const payload: SiteConfig = {
        ownerName: draft.ownerName.trim(),
        siteTitle: draft.siteTitle.trim(),
        siteDescription: draft.siteDescription.trim(),
        publicOrigin: draft.publicOrigin.trim().replace(/\/+$/, ""),
        enableSubdomainRouting: draft.enableSubdomainRouting,
        changelogRepo: draft.changelogRepo.trim(),
        studioUrl: draft.studioUrl.trim().replace(/\/+$/, ""),
        fleetUrl: draft.fleetUrl.trim().replace(/\/+$/, ""),
        allowedOrigins: parseAllowedOrigins(allowedOriginsText),
      };

      const next = await updateSiteConfig(payload);

      props.onStateChange(next);
      props.onToast("Site branding and domain settings saved.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to save site configuration");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleRefresh(): Promise<void> {
    setBusyAction("refresh");
    setLocalError("");

    try {
      await props.onRefresh();
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to reload site configuration");
    } finally {
      setBusyAction(null);
    }
  }

  const effective = props.state?.effective ?? null;
  const callbacks = props.state?.oauthCallbacks ?? null;
  const detectedFleetDomain = props.state?.detectedFleetDomain ?? "";

  return (
    <div className="space-y-4">
      {localError.length > 0 && <AlertBanner variant="danger">{localError}</AlertBanner>}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <section className="card space-y-4 p-4 lg:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
            <div className="flex items-center gap-2">
              <Globe className="h-4 w-4 text-accent-text" />
              <h2 className="text-sm font-semibold text-foreground">
                Public Site Identity &amp; Mesh Routing
              </h2>
            </div>
            <div className="flex items-center gap-2">
              {props.state !== null && (
                <Badge variant="info">Config: {props.state.configSource}</Badge>
              )}
              {detectedFleetDomain.length > 0 && (
                <Badge variant="ok">Mesh: {detectedFleetDomain}</Badge>
              )}
            </div>
          </div>

          {draft === null ? (
            <p className="text-xs text-muted-foreground">Loading site configuration...</p>
          ) : (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="block space-y-1">
                  <span className="text-xs font-medium text-muted-foreground">Owner Name</span>
                  <input
                    type="text"
                    className="input w-full text-xs"
                    placeholder="Alex Rivera"
                    value={draft.ownerName}
                    onChange={(e) => setDraft({ ...draft, ownerName: e.target.value })}
                  />
                </label>

                <label className="block space-y-1">
                  <span className="text-xs font-medium text-muted-foreground">Site Title</span>
                  <input
                    type="text"
                    className="input w-full text-xs"
                    placeholder="alexrivera.dev"
                    value={draft.siteTitle}
                    onChange={(e) => setDraft({ ...draft, siteTitle: e.target.value })}
                  />
                </label>
              </div>

              <label className="block space-y-1">
                <span className="text-xs font-medium text-muted-foreground">Site Description</span>
                <input
                  type="text"
                  className="input w-full text-xs"
                  placeholder="Personal writing, docs, references, and live engineering stream"
                  value={draft.siteDescription}
                  onChange={(e) => setDraft({ ...draft, siteDescription: e.target.value })}
                />
              </label>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="block space-y-1">
                  <span className="text-xs font-medium text-muted-foreground">
                    Public Site Origin
                  </span>
                  <input
                    type="url"
                    className="input w-full font-mono text-xs"
                    placeholder="https://example.com"
                    value={draft.publicOrigin}
                    onChange={(e) => setDraft({ ...draft, publicOrigin: e.target.value })}
                  />
                </label>

                <label className="block space-y-1">
                  <span className="text-xs font-medium text-muted-foreground">
                    Changelog GitHub Repo (owner/repo)
                  </span>
                  <input
                    type="text"
                    className="input w-full font-mono text-xs"
                    placeholder="owner/repo"
                    value={draft.changelogRepo}
                    onChange={(e) => setDraft({ ...draft, changelogRepo: e.target.value })}
                  />
                </label>
              </div>

              <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground">
                <input
                  type="checkbox"
                  checked={draft.enableSubdomainRouting}
                  onChange={(e) => setDraft({ ...draft, enableSubdomainRouting: e.target.checked })}
                />
                Enable Subdomain Routing (<code>blogs.&lt;domain&gt;</code>,{" "}
                <code>docs.&lt;domain&gt;</code>, <code>reference.&lt;domain&gt;</code>)
              </label>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="block space-y-1">
                  <span className="text-xs font-medium text-muted-foreground">
                    Studio URL Override
                  </span>
                  <input
                    type="url"
                    className="input w-full font-mono text-xs"
                    placeholder="https://bigboi.fleet.example.com"
                    value={draft.studioUrl}
                    onChange={(e) => setDraft({ ...draft, studioUrl: e.target.value })}
                  />
                </label>

                <label className="block space-y-1">
                  <span className="text-xs font-medium text-muted-foreground">
                    Fleet UI URL Override
                  </span>
                  <input
                    type="url"
                    className="input w-full font-mono text-xs"
                    placeholder="https://fleet.example.com"
                    value={draft.fleetUrl}
                    onChange={(e) => setDraft({ ...draft, fleetUrl: e.target.value })}
                  />
                </label>
              </div>

              <label className="block space-y-1">
                <span className="text-xs font-medium text-muted-foreground">
                  Extra CORS Allowed Origins (one per line)
                </span>
                <textarea
                  rows={3}
                  className="input w-full font-mono text-xs"
                  placeholder="https://example.com"
                  value={allowedOriginsText}
                  onChange={(e) => setAllowedOriginsText(e.target.value)}
                />
              </label>

              <div className="flex flex-wrap items-center gap-2 pt-1">
                <button
                  type="button"
                  disabled={busyAction !== null}
                  onClick={() => void handleSave()}
                  className="btn btn-sm btn-primary"
                >
                  <Save className="h-3.5 w-3.5" />
                  {busyAction === "save" ? "Saving..." : "Save Site Settings"}
                </button>
                <button
                  type="button"
                  disabled={busyAction !== null}
                  onClick={() => void handleRefresh()}
                  className="btn btn-sm"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  Reload
                </button>
              </div>
            </div>
          )}
        </section>

        <aside className="card space-y-3 p-4">
          <h3 className="border-b border-border pb-2 text-sm font-semibold text-foreground">
            Detected Mesh &amp; OAuth URLs
          </h3>

          {effective === null || callbacks === null ? (
            <p className="text-xs text-muted-foreground">Waiting for server metadata...</p>
          ) : (
            <div className="space-y-2">
              <CopyRow
                label="Effective Studio URL"
                value={effective.studioUrl}
                rowKey="studioUrl"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
              <CopyRow
                label="Effective Fleet URL"
                value={effective.fleetUrl}
                rowKey="fleetUrl"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
              <CopyRow
                label="Mesh Ping Endpoint"
                value={effective.pingUrl}
                rowKey="pingUrl"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
              <CopyRow
                label="Pocket ID Redirect URI"
                value={callbacks.pocketIdRedirectUri}
                rowKey="pocketIdRedirectUri"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
              <CopyRow
                label="Google OAuth Callback"
                value={callbacks.googleRedirectUri}
                rowKey="googleRedirectUri"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
              <CopyRow
                label="GitHub OAuth Callback"
                value={callbacks.githubRedirectUri}
                rowKey="githubRedirectUri"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
              <CopyRow
                label="X OAuth Callback"
                value={callbacks.xRedirectUri}
                rowKey="xRedirectUri"
                copiedKey={copiedKey}
                onCopy={handleCopy}
              />
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}
