import { Activity, FolderKey, Inbox, RefreshCw, RotateCw, Save } from "lucide-react";
import { useEffect, useState } from "react";

import { restartVaultSync, resyncVault, updateVaultConfig } from "../api/client.js";
import type {
  InboxTriageConfig,
  VaultConfig,
  VaultConfigResponse,
  VaultEmbeddingsConfig,
  VaultSignalsConfig,
  VaultStatus,
} from "../api/schema.js";
import { AlertBanner, Badge, tabBtnCls } from "./ui.js";
import { VaultInboxTriagePanel, buildDefaultInboxConfig } from "./VaultInboxTriagePanel.js";
import {
  VaultSignalsPanel,
  buildDefaultEmbeddingsConfig,
  buildDefaultSignalsConfig,
} from "./VaultSignalsPanel.js";

export type VaultSettingsSection = "overview" | "inbox" | "signals";

export interface VaultSettingsViewProps {
  readonly state: VaultConfigResponse | null;
  readonly initialSection?: VaultSettingsSection | undefined;
  readonly triageNonce?: number | undefined;
  readonly signalsNonce?: number | undefined;
  readonly onStateChange: (next: VaultConfigResponse) => void;
  readonly onRefresh: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

const SECTION_TABS: readonly {
  readonly id: VaultSettingsSection;
  readonly label: string;
}[] = [
  { id: "overview", label: "Overview & Sync" },
  { id: "inbox", label: "Inbox Triage" },
  { id: "signals", label: "Signals & Search" },
];

function parseAutoWriteDirs(raw: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();

  for (const part of raw.split(/[\n,]/)) {
    const trimmed = part.trim().replace(/^\/+|\/+$/g, "");

    if (trimmed.length === 0 || trimmed === "." || seen.has(trimmed)) {
      continue;
    }

    seen.add(trimmed);
    out.push(trimmed);
  }

  return out;
}

function buildInitialDraft(state: VaultConfigResponse | null): VaultConfig | null {
  if (state === null) {
    return null;
  }

  return {
    ...state.config,
    inbox:
      state.config.inbox ??
      buildDefaultInboxConfig(state.config.draftsSubpath, state.config.mediaSubpath),
    signals: state.config.signals ?? buildDefaultSignalsConfig(),
    embeddings: state.config.embeddings ?? buildDefaultEmbeddingsConfig(),
  };
}

export function VaultSettingsView(props: VaultSettingsViewProps) {
  const [draft, setDraft] = useState<VaultConfig | null>(() => buildInitialDraft(props.state));

  const [autoWriteText, setAutoWriteText] = useState(
    () => props.state?.config.autoWriteDirs.join("\n") ?? "",
  );

  const [activeSection, setActiveSection] = useState<VaultSettingsSection>(
    props.initialSection ?? "overview",
  );

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [localError, setLocalError] = useState("");

  useEffect(() => {
    if (props.state === null) {
      return;
    }

    setDraft(buildInitialDraft(props.state));
    setAutoWriteText(props.state.config.autoWriteDirs.join("\n"));
  }, [props.state]);

  async function handleSave(): Promise<void> {
    if (draft === null) {
      return;
    }

    setBusyAction("save");
    setLocalError("");

    try {
      const rawInbox: InboxTriageConfig =
        draft.inbox ?? buildDefaultInboxConfig(draft.draftsSubpath, draft.mediaSubpath);

      const cleanedCustomRoutes = [];

      for (const route of rawInbox.customRoutes) {
        const name = route.name.trim();
        const target = route.target.trim();
        const description = route.description.trim();

        if (name.length === 0 && target.length === 0 && description.length === 0) {
          continue;
        }

        if (target.length === 0) {
          throw new Error(`Custom folder mapping "${name || description}" requires a target path.`);
        }

        cleanedCustomRoutes.push({
          ...route,
          id: route.id.trim(),
          name,
          target,
          description,
          promptHint: route.promptHint.trim(),
        });
      }

      const inboxPayload: InboxTriageConfig = {
        ...rawInbox,
        customRoutes: cleanedCustomRoutes,
      };

      const signalsPayload: VaultSignalsConfig = draft.signals ?? buildDefaultSignalsConfig();

      const embeddingsPayload: VaultEmbeddingsConfig =
        draft.embeddings ?? buildDefaultEmbeddingsConfig();

      const payload: VaultConfig = {
        ...draft,
        path: draft.path.trim(),
        draftsSubpath: draft.draftsSubpath.trim(),
        archiveSubpath: draft.archiveSubpath.trim(),
        mediaSubpath: draft.mediaSubpath.trim(),
        docsSubpath: draft.docsSubpath.trim(),
        autoWriteDirs: parseAutoWriteDirs(autoWriteText),
        obsidianSync: {
          enabled: draft.obsidianSync.enabled,
          obBin: (draft.obsidianSync.obBin ?? "").trim() || undefined,
        },
        inbox: inboxPayload,
        signals: {
          ...signalsPayload,
          localLlmUrl: (signalsPayload.localLlmUrl ?? "").trim() || undefined,
          localLlmModel: (signalsPayload.localLlmModel ?? "").trim() || undefined,
        },
        embeddings: {
          ...embeddingsPayload,
          baseUrl: embeddingsPayload.baseUrl.trim() || "http://127.0.0.1:11434",
          model: embeddingsPayload.model.trim() || "nomic-embed-text",
        },
      };

      const next = await updateVaultConfig(payload);

      props.onStateChange(next);
      props.onToast("Personal vault configuration saved.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to save vault configuration");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleResync(): Promise<void> {
    setBusyAction("resync");
    setLocalError("");

    try {
      const nextStatus: VaultStatus = await resyncVault();

      if (props.state !== null) {
        props.onStateChange({
          ...props.state,
          effective: nextStatus.effective,
          source: nextStatus.source,
          status: nextStatus,
        });
      }

      props.onToast("Vault content sync and FTS5 index rebuild completed.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to resync vault");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleRestartSync(): Promise<void> {
    setBusyAction("restart-sync");
    setLocalError("");

    try {
      const nextStatus: VaultStatus = await restartVaultSync();

      if (props.state !== null) {
        props.onStateChange({
          ...props.state,
          effective: nextStatus.effective,
          source: nextStatus.source,
          status: nextStatus,
        });
      }

      props.onToast("Restarted Obsidian Sync supervisor.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to restart Obsidian Sync");
    } finally {
      setBusyAction(null);
    }
  }

  const status = props.state?.status ?? null;
  const effective = status?.effective ?? props.state?.effective ?? null;
  const inboxEnabled = draft?.inbox?.enabled ?? false;

  const signalsOrSearchEnabled =
    (draft?.signals?.enabled ?? false) || (draft?.embeddings?.enabled ?? false);

  function sectionIcon(section: VaultSettingsSection) {
    if (section === "inbox") {
      return <Inbox className="h-3.5 w-3.5 shrink-0" />;
    }

    if (section === "signals") {
      return <Activity className="h-3.5 w-3.5 shrink-0" />;
    }

    return <FolderKey className="h-3.5 w-3.5 shrink-0" />;
  }

  return (
    <div className="min-w-0 space-y-4">
      {localError.length > 0 && <AlertBanner variant="danger">{localError}</AlertBanner>}

      {status?.lastError !== undefined && status.lastError.length > 0 && (
        <AlertBanner variant="warn">Vault reload warning: {status.lastError}</AlertBanner>
      )}

      <section className="ui-card min-w-0 space-y-3 p-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <FolderKey className="h-4 w-4 shrink-0 text-accent-text" />
              <h1 className="fn-heading m-0 text-base font-bold text-foreground">
                Personal Obsidian Vault
              </h1>
              <Badge variant={status?.enabled ? "ok" : "neutral"}>
                {status?.enabled ? "Enabled" : "Disabled"}
              </Badge>
              {props.state !== null && (
                <Badge variant="info">
                  Source: {status?.source ?? props.state.source} ({props.state.configSource})
                </Badge>
              )}
              {status !== null && (
                <>
                  <Badge variant="neutral">
                    {String(status.index.fileCount)} notes / {String(status.index.chunkCount)}{" "}
                    chunks
                  </Badge>
                  <Badge
                    variant={status.sync.running ? "ok" : status.sync.enabled ? "warn" : "neutral"}
                  >
                    Sync: {status.sync.running ? "Running" : status.sync.enabled ? "Paused" : "Off"}
                  </Badge>
                </>
              )}
            </div>
            <p className="m-0 text-xs text-muted-foreground">
              Manage vault ownership, Obsidian Sync, Inbox triage rules, and Second-Brain signal
              processing.
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={busyAction !== null || draft === null}
              onClick={() => void handleSave()}
              className="btn btn-primary btn-sm"
            >
              <Save className="h-3.5 w-3.5" />
              {busyAction === "save" ? "Saving..." : "Save Configuration"}
            </button>
            <button
              type="button"
              disabled={busyAction !== null || !(status?.enabled ?? false)}
              onClick={() => void handleResync()}
              className="btn btn-sm"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {busyAction === "resync" ? "Syncing..." : "Resync Vault & Index"}
            </button>
            <button
              type="button"
              disabled={busyAction !== null}
              onClick={() => void props.onRefresh()}
              className="btn btn-sm"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Refresh
            </button>
          </div>
        </div>

        <div
          role="tablist"
          aria-label="Vault settings sections"
          className="flex flex-wrap items-center gap-1.5 border-t border-border pt-3"
        >
          {SECTION_TABS.map((tab) => {
            const isActive = activeSection === tab.id;

            const showOnBadge =
              (tab.id === "inbox" && inboxEnabled) ||
              (tab.id === "signals" && signalsOrSearchEnabled);

            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={isActive}
                onClick={() => setActiveSection(tab.id)}
                className={tabBtnCls(isActive)}
              >
                {sectionIcon(tab.id)}
                <span>{tab.label}</span>
                {showOnBadge && <Badge variant="ok">on</Badge>}
              </button>
            );
          })}
        </div>
      </section>

      {activeSection === "overview" && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
          <section className="ui-card min-w-0 space-y-5 overflow-hidden p-4 lg:col-span-2">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
              <h2 className="text-sm font-semibold text-foreground">
                Personal Obsidian Vault Configuration
              </h2>
              <span className="text-[11px] text-muted-foreground">
                Folders, write scope, and sync supervisor
              </span>
            </div>

            {draft === null ? (
              <p className="text-xs text-muted-foreground">
                Loading personal vault configuration...
              </p>
            ) : (
              <div className="space-y-5">
                <div className="space-y-2.5">
                  <div className="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
                    Ownership &amp; Access
                  </div>
                  <div className="flex flex-wrap items-center gap-x-6 gap-y-2 rounded-lg border border-border bg-surface-alt/30 p-3">
                    <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground">
                      <input
                        type="checkbox"
                        checked={draft.enabled}
                        onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })}
                      />
                      Enable Personal Vault Ownership
                    </label>

                    <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground">
                      <input
                        type="checkbox"
                        checked={draft.readOnly}
                        onChange={(e) => setDraft({ ...draft, readOnly: e.target.checked })}
                      />
                      Read-Only Mode (block all MCP writes/deletes)
                    </label>
                  </div>
                </div>

                <div className="space-y-3">
                  <div className="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
                    Vault Paths &amp; Auto-Write Scope
                  </div>

                  <label className="block min-w-0 space-y-1">
                    <span className="text-xs font-medium text-muted-foreground">Vault Path</span>
                    <input
                      type="text"
                      className="input w-full font-mono text-xs"
                      placeholder="~/Obsidian/Personal"
                      value={draft.path}
                      onChange={(e) => setDraft({ ...draft, path: e.target.value })}
                    />
                  </label>

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <label className="block min-w-0 space-y-1">
                      <span className="text-xs font-medium text-muted-foreground">
                        Drafts Subpath
                      </span>
                      <input
                        type="text"
                        className="input w-full font-mono text-xs"
                        placeholder="Drafts"
                        value={draft.draftsSubpath}
                        onChange={(e) => setDraft({ ...draft, draftsSubpath: e.target.value })}
                      />
                    </label>
                    <label className="block min-w-0 space-y-1">
                      <span className="text-xs font-medium text-muted-foreground">
                        Archive Subpath
                      </span>
                      <input
                        type="text"
                        className="input w-full font-mono text-xs"
                        placeholder="Archive (empty deletes draft on publish)"
                        value={draft.archiveSubpath}
                        onChange={(e) => setDraft({ ...draft, archiveSubpath: e.target.value })}
                      />
                    </label>
                    <label className="block min-w-0 space-y-1">
                      <span className="text-xs font-medium text-muted-foreground">
                        Media Subpath
                      </span>
                      <input
                        type="text"
                        className="input w-full font-mono text-xs"
                        placeholder="Media"
                        value={draft.mediaSubpath}
                        onChange={(e) => setDraft({ ...draft, mediaSubpath: e.target.value })}
                      />
                    </label>
                    <label className="block min-w-0 space-y-1">
                      <span className="text-xs font-medium text-muted-foreground">
                        Docs Subpath
                      </span>
                      <input
                        type="text"
                        className="input w-full font-mono text-xs"
                        placeholder="Docs"
                        value={draft.docsSubpath}
                        onChange={(e) => setDraft({ ...draft, docsSubpath: e.target.value })}
                      />
                    </label>
                  </div>

                  <label className="block min-w-0 space-y-1">
                    <span className="text-xs font-medium text-muted-foreground">
                      Auto-Write Directories (one per line or comma-separated; leave empty to
                      require interactive approval everywhere)
                    </span>
                    <textarea
                      rows={3}
                      className="input w-full font-mono text-xs"
                      placeholder="Inbox"
                      value={autoWriteText}
                      onChange={(e) => setAutoWriteText(e.target.value)}
                    />
                  </label>
                </div>

                <div className="space-y-3 rounded-lg border border-border bg-surface-alt/40 p-3">
                  <div className="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
                    Obsidian Sync
                  </div>

                  <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground">
                    <input
                      type="checkbox"
                      checked={draft.obsidianSync.enabled}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          obsidianSync: { ...draft.obsidianSync, enabled: e.target.checked },
                        })
                      }
                    />
                    Supervise Headless Obsidian Sync (<code>ob sync --continuous</code>)
                  </label>

                  <label className="block min-w-0 space-y-1">
                    <span className="text-xs font-medium text-muted-foreground">
                      Optional <code>ob</code> Binary Override
                    </span>
                    <input
                      type="text"
                      className="input w-full font-mono text-xs"
                      placeholder="/opt/homebrew/bin/ob (auto-detected when empty)"
                      value={draft.obsidianSync.obBin ?? ""}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          obsidianSync: { ...draft.obsidianSync, obBin: e.target.value },
                        })
                      }
                    />
                  </label>
                </div>
              </div>
            )}
          </section>

          <section className="ui-card min-w-0 space-y-4 overflow-hidden p-4">
            <div className="border-b border-border pb-3">
              <h2 className="text-sm font-semibold text-foreground">Runtime Status</h2>
            </div>

            {status === null ? (
              <p className="text-xs text-muted-foreground">Status unavailable.</p>
            ) : (
              <div className="min-w-0 space-y-3 text-xs">
                <div className="space-y-1">
                  <div className="font-medium text-muted-foreground">FTS5 Search Index</div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="info">{String(status.index.fileCount)} notes</Badge>
                    <Badge variant="neutral">{String(status.index.chunkCount)} chunks</Badge>
                  </div>
                  {status.index.lastIndexedAt !== undefined && (
                    <div className="break-all font-mono text-[11px] text-muted-foreground">
                      Last indexed: {status.index.lastIndexedAt}
                    </div>
                  )}
                </div>

                {effective !== null && effective.vaultDir.length > 0 && (
                  <div className="space-y-1">
                    <div className="font-medium text-muted-foreground">Effective Vault Root</div>
                    <div className="break-all font-mono text-[11px] text-foreground">
                      {effective.vaultDir}
                    </div>
                  </div>
                )}

                <div className="space-y-1.5 border-t border-border pt-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-muted-foreground">Obsidian Sync</span>
                    <Badge
                      variant={
                        status.sync.running ? "ok" : status.sync.enabled ? "warn" : "neutral"
                      }
                    >
                      {status.sync.running
                        ? "Running"
                        : status.sync.enabled
                          ? "Not Running"
                          : "Off"}
                    </Badge>
                  </div>
                  <div className="space-y-0.5 text-[11px] text-muted-foreground">
                    <div className="break-all">
                      ob CLI: {status.sync.obFound ? status.sync.obBin : "missing"}
                    </div>
                    <div>.obsidian dir: {status.sync.hasDotObsidian ? "present" : "missing"}</div>
                    <div>Restarts: {String(status.sync.restartCount)}</div>
                    {status.sync.lastError !== undefined && status.sync.lastError.length > 0 && (
                      <div className="break-words text-danger">{status.sync.lastError}</div>
                    )}
                  </div>
                </div>

                <div className="flex flex-wrap gap-2 pt-1">
                  <button
                    type="button"
                    disabled={busyAction !== null || !status.sync.enabled}
                    onClick={() => void handleRestartSync()}
                    className="btn btn-sm"
                  >
                    <RotateCw className="h-3.5 w-3.5" />
                    {busyAction === "restart-sync" ? "Restarting..." : "Restart Sync"}
                  </button>
                </div>

                {status.sync.recentLogs.length > 0 && (
                  <div className="min-w-0 space-y-1 border-t border-border pt-3">
                    <div className="font-medium text-muted-foreground">Recent Sync Logs</div>
                    <pre className="max-h-48 max-w-full overflow-auto rounded bg-muted p-2 font-mono text-[10px] leading-relaxed text-foreground">
                      {status.sync.recentLogs.join("\n")}
                    </pre>
                  </div>
                )}
              </div>
            )}
          </section>
        </div>
      )}

      {activeSection === "inbox" && draft !== null && (
        <VaultInboxTriagePanel
          vaultEnabled={status?.enabled ?? false}
          inbox={draft.inbox ?? buildDefaultInboxConfig(draft.draftsSubpath, draft.mediaSubpath)}
          saving={busyAction === "save"}
          triageNonce={props.triageNonce ?? 0}
          onChange={(nextInbox) => setDraft({ ...draft, inbox: nextInbox })}
          onSave={handleSave}
          onToast={props.onToast}
        />
      )}

      {activeSection === "signals" && draft !== null && (
        <VaultSignalsPanel
          vaultEnabled={status?.enabled ?? false}
          signals={draft.signals ?? buildDefaultSignalsConfig()}
          embeddings={draft.embeddings ?? buildDefaultEmbeddingsConfig()}
          saving={busyAction === "save"}
          signalsNonce={props.signalsNonce ?? 0}
          onSignalsChange={(nextSignals) => setDraft({ ...draft, signals: nextSignals })}
          onEmbeddingsChange={(nextEmbeddings) =>
            setDraft({ ...draft, embeddings: nextEmbeddings })
          }
          onSave={handleSave}
          onToast={props.onToast}
        />
      )}
    </div>
  );
}
