import {
  Activity,
  GitMerge,
  Play,
  RefreshCw,
  RotateCcw,
  Users,
  Volume2,
  VolumeX,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";

import {
  flushVaultSignals,
  getVaultSignalsStatus,
  listVaultPeople,
  listVaultSignalRuns,
  mergeVaultPeople,
  muteVaultPerson,
  undoVaultSignalRun,
} from "../api/client.js";
import type {
  PersonRecord,
  SignalRun,
  SignalsStatusResponse,
  VaultEmbeddingsConfig,
  VaultSignalsConfig,
} from "../api/schema.js";
import { AlertBanner, Badge, type SemanticVariant } from "./ui.js";

export interface VaultSignalsPanelProps {
  readonly vaultEnabled: boolean;
  readonly signals: VaultSignalsConfig;
  readonly embeddings: VaultEmbeddingsConfig;
  readonly saving: boolean;
  readonly signalsNonce: number;
  readonly onSignalsChange: (next: VaultSignalsConfig) => void;
  readonly onEmbeddingsChange: (next: VaultEmbeddingsConfig) => void;
  readonly onSave: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

export function buildDefaultSignalsConfig(): VaultSignalsConfig {
  return {
    enabled: false,
    autoSubpath: "Auto",
    dailySubpath: "Auto/Daily",
    peopleSubpath: "Auto/People",
    batchIntervalMinutes: 30,
    coalesceWindowSeconds: 300,
    promotionThreshold: 2,
    allowedPrefixes: [
      "bigboi.imessage.",
      "bigboi.signal.",
      "bigboi.gmessages.",
      "bigboi.gsuite.",
      "bigboi.github.",
      "slack.",
    ],
    mutedSenders: [],
    jevModel: "typesafe/jev-1.14",
    extractModel: "google/gemini-2.5-flash-lite",
    localLlmUrl: "",
    localLlmModel: "",
  };
}

export function buildDefaultEmbeddingsConfig(): VaultEmbeddingsConfig {
  return {
    enabled: false,
    baseUrl: "http://127.0.0.1:11434",
    model: "nomic-embed-text",
  };
}

function signalStatusVariant(status: string): SemanticVariant {
  switch (status) {
    case "applied":
      return "ok";
    case "handoff":
      return "info";
    case "error":
      return "danger";
    case "undone":
    case "ignored":
      return "neutral";
    default:
      return "warn";
  }
}

function parseLineList(raw: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();

  for (const part of raw.split(/[\n,]/)) {
    const trimmed = part.trim();

    if (trimmed.length === 0 || seen.has(trimmed)) {
      continue;
    }

    seen.add(trimmed);
    out.push(trimmed);
  }

  return out;
}

export function VaultSignalsPanel(props: VaultSignalsPanelProps) {
  const [statusResp, setStatusResp] = useState<SignalsStatusResponse | null>(null);
  const [runs, setRuns] = useState<SignalRun[]>([]);
  const [people, setPeople] = useState<PersonRecord[]>([]);
  const [mergeSourceId, setMergeSourceId] = useState<string | null>(null);
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [panelError, setPanelError] = useState("");

  const [prefixesText, setPrefixesText] = useState(
    (props.signals.allowedPrefixes ?? []).join("\n"),
  );

  const [mutedText, setMutedText] = useState(props.signals.mutedSenders.join("\n"));

  useEffect(() => {
    setPrefixesText((props.signals.allowedPrefixes ?? []).join("\n"));
    setMutedText(props.signals.mutedSenders.join("\n"));
  }, [props.signals]);

  const refreshData = useCallback(async () => {
    try {
      const [st, runList, peopleList] = await Promise.all([
        getVaultSignalsStatus(),
        listVaultSignalRuns("all"),
        listVaultPeople(),
      ]);

      setStatusResp(st);
      setRuns(runList);
      setPeople(peopleList);
      setPanelError("");
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Failed to load vault signal activity");
    }
  }, []);

  useEffect(() => {
    void refreshData();
  }, [refreshData, props.signalsNonce]);

  async function handleFlush(): Promise<void> {
    setBusyAction("flush");
    setPanelError("");

    try {
      const flushed = await flushVaultSignals();

      await refreshData();
      props.onToast(`Flushed ${String(flushed.length)} signal cluster(s) into Auto/.`);
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Failed to flush signals");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleUndo(id: string): Promise<void> {
    setBusyAction(`undo:${id}`);
    setPanelError("");

    try {
      await undoVaultSignalRun(id);
      await refreshData();
      props.onToast("Reverted signal update from Auto/ notes.");
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Failed to undo signal run");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleMuteToggle(person: PersonRecord): Promise<void> {
    setBusyAction(`mute:${person.id}`);
    setPanelError("");

    try {
      await muteVaultPerson(person.id, !person.muted);
      await refreshData();
      props.onToast(
        person.muted
          ? `Unmuted ${person.canonicalName}.`
          : `Muted ${person.canonicalName} from Auto/ updates.`,
      );
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Failed to update mute flag");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleMergeInto(keepId: string): Promise<void> {
    if (mergeSourceId === null || mergeSourceId === keepId) {
      setMergeSourceId(null);

      return;
    }

    setBusyAction(`merge:${keepId}`);
    setPanelError("");

    try {
      const merged = await mergeVaultPeople(keepId, mergeSourceId);

      setMergeSourceId(null);
      await refreshData();
      props.onToast(`Merged duplicate contact into ${merged.canonicalName}.`);
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Failed to merge contacts");
    } finally {
      setBusyAction(null);
    }
  }

  const stats = statusResp?.stats ?? null;

  return (
    <div className="min-w-0 space-y-4">
      <section className="ui-card min-w-0 space-y-4 overflow-hidden p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex min-w-0 items-center gap-2">
            <Activity className="h-4 w-4 shrink-0 text-accent-text" />
            <h2 className="text-sm font-semibold text-foreground">
              Second-Brain Signals, People &amp; Hybrid Search
            </h2>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {stats !== null && (
              <>
                <Badge variant="info">{String(stats.bufferedSignals)} buffered</Badge>
                <Badge variant="ok">{String(stats.peopleCount)} people</Badge>
                <Badge variant="neutral">{String(stats.promotedPeopleCount)} dossiers</Badge>
              </>
            )}
            <button
              type="button"
              disabled={busyAction !== null || !props.vaultEnabled}
              onClick={() => void handleFlush()}
              className="btn btn-primary btn-sm"
            >
              <Play className="h-3.5 w-3.5" />
              {busyAction === "flush" ? "Flushing..." : "Flush Signals Now"}
            </button>
            <button
              type="button"
              disabled={busyAction !== null}
              onClick={() => void refreshData()}
              className="btn btn-sm"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Refresh
            </button>
          </div>
        </div>

        {panelError.length > 0 && <AlertBanner variant="danger">{panelError}</AlertBanner>}

        <div className="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2">
          <div className="min-w-0 space-y-3 rounded-lg border border-border bg-surface-alt/40 p-3">
            <div className="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
              Signal Pipeline (Auto/)
            </div>

            <label className="flex cursor-pointer items-center gap-2 text-xs font-semibold text-foreground">
              <input
                type="checkbox"
                checked={props.signals.enabled}
                onChange={(e) =>
                  props.onSignalsChange({ ...props.signals, enabled: e.target.checked })
                }
              />
              Enable Fleet Event Signal Pipeline (<code>Auto/</code>)
            </label>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">Auto Root</span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  value={props.signals.autoSubpath}
                  onChange={(e) =>
                    props.onSignalsChange({ ...props.signals, autoSubpath: e.target.value })
                  }
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">Daily Subpath</span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  value={props.signals.dailySubpath}
                  onChange={(e) =>
                    props.onSignalsChange({ ...props.signals, dailySubpath: e.target.value })
                  }
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  People Subpath
                </span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  value={props.signals.peopleSubpath}
                  onChange={(e) =>
                    props.onSignalsChange({ ...props.signals, peopleSubpath: e.target.value })
                  }
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">Batch (min)</span>
                <input
                  type="number"
                  min={1}
                  max={1440}
                  className="input w-full text-xs"
                  value={props.signals.batchIntervalMinutes}
                  onChange={(e) =>
                    props.onSignalsChange({
                      ...props.signals,
                      batchIntervalMinutes: Number(e.target.value) || 30,
                    })
                  }
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Coalesce (sec)
                </span>
                <input
                  type="number"
                  min={15}
                  max={3600}
                  className="input w-full text-xs"
                  value={props.signals.coalesceWindowSeconds}
                  onChange={(e) =>
                    props.onSignalsChange({
                      ...props.signals,
                      coalesceWindowSeconds: Number(e.target.value) || 300,
                    })
                  }
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Promote Threshold
                </span>
                <input
                  type="number"
                  min={1}
                  max={20}
                  className="input w-full text-xs"
                  value={props.signals.promotionThreshold}
                  onChange={(e) =>
                    props.onSignalsChange({
                      ...props.signals,
                      promotionThreshold: Number(e.target.value) || 2,
                    })
                  }
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Allowed Event Prefixes
                </span>
                <textarea
                  rows={3}
                  className="input w-full font-mono text-[11px]"
                  value={prefixesText}
                  onChange={(e) => {
                    setPrefixesText(e.target.value);
                    props.onSignalsChange({
                      ...props.signals,
                      allowedPrefixes: parseLineList(e.target.value),
                    });
                  }}
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">Muted Senders</span>
                <textarea
                  rows={3}
                  className="input w-full font-mono text-[11px]"
                  placeholder="noreply@example.com"
                  value={mutedText}
                  onChange={(e) => {
                    setMutedText(e.target.value);
                    props.onSignalsChange({
                      ...props.signals,
                      mutedSenders: parseLineList(e.target.value),
                    });
                  }}
                />
              </label>
            </div>
          </div>

          <div className="min-w-0 space-y-3 rounded-lg border border-border bg-surface-alt/40 p-3">
            <div className="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
              Hybrid Vector Search &amp; Local Extractor
            </div>

            <label className="flex cursor-pointer items-center gap-2 text-xs font-semibold text-foreground">
              <input
                type="checkbox"
                checked={props.embeddings.enabled}
                onChange={(e) =>
                  props.onEmbeddingsChange({ ...props.embeddings, enabled: e.target.checked })
                }
              />
              Enable Hybrid Vector Search (FTS5 + Ollama Embeddings)
            </label>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Ollama Base URL
                </span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  value={props.embeddings.baseUrl}
                  onChange={(e) =>
                    props.onEmbeddingsChange({ ...props.embeddings, baseUrl: e.target.value })
                  }
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Embedding Model
                </span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  value={props.embeddings.model}
                  onChange={(e) =>
                    props.onEmbeddingsChange({ ...props.embeddings, model: e.target.value })
                  }
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Local Extractor LLM URL (optional)
                </span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  placeholder="http://127.0.0.1:11434/v1"
                  value={props.signals.localLlmUrl ?? ""}
                  onChange={(e) =>
                    props.onSignalsChange({ ...props.signals, localLlmUrl: e.target.value })
                  }
                />
              </label>
              <label className="block min-w-0 space-y-1">
                <span className="text-[11px] font-medium text-muted-foreground">
                  Local Extractor Model (optional)
                </span>
                <input
                  type="text"
                  className="input w-full font-mono text-xs"
                  placeholder="qwen3:8b"
                  value={props.signals.localLlmModel ?? ""}
                  onChange={(e) =>
                    props.onSignalsChange({ ...props.signals, localLlmModel: e.target.value })
                  }
                />
              </label>
            </div>

            <div className="pt-1">
              <button
                type="button"
                disabled={props.saving}
                onClick={() => void props.onSave()}
                className="btn btn-primary btn-sm"
              >
                {props.saving ? "Saving..." : "Save Signal & Search Settings"}
              </button>
            </div>
          </div>
        </div>
      </section>

      <div className="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2">
        <section className="ui-card min-w-0 space-y-3 overflow-hidden p-4">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-2.5">
            <div className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
              <Users className="h-3.5 w-3.5 shrink-0 text-accent-text" />
              Resolved People ({String(people.length)})
            </div>
            {mergeSourceId !== null && (
              <button type="button" onClick={() => setMergeSourceId(null)} className="btn btn-xs">
                Cancel Merge
              </button>
            )}
          </div>
          {people.length === 0 ? (
            <p className="text-xs text-muted-foreground">No contacts resolved yet.</p>
          ) : (
            <div className="max-h-72 space-y-2 overflow-y-auto overflow-x-hidden pr-1">
              {people.map((person) => (
                <div
                  key={person.id}
                  className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border p-2.5 text-xs"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-1.5 font-medium text-foreground">
                      <span className="break-words">{person.canonicalName}</span>
                      {person.muted && <Badge variant="neutral">muted</Badge>}
                      {person.notePath !== undefined && person.notePath.length > 0 && (
                        <Badge variant="ok">dossier</Badge>
                      )}
                    </div>
                    <div className="break-words text-[11px] text-muted-foreground">
                      {person.channels.join(", ")} · {String(person.touchpointCount)} touchpoint(s)
                      {person.company !== undefined && person.company.length > 0
                        ? ` · ${person.company}`
                        : ""}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {mergeSourceId === null ? (
                      <button
                        type="button"
                        disabled={busyAction !== null}
                        onClick={() => setMergeSourceId(person.id)}
                        className="btn btn-xs"
                        title="Select as duplicate to merge into another contact"
                      >
                        <GitMerge className="h-3 w-3" />
                        Merge
                      </button>
                    ) : mergeSourceId === person.id ? (
                      <Badge variant="warn">Merging...</Badge>
                    ) : (
                      <button
                        type="button"
                        disabled={busyAction !== null}
                        onClick={() => void handleMergeInto(person.id)}
                        className="btn btn-primary btn-xs"
                      >
                        Merge Here
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={busyAction !== null}
                      onClick={() => void handleMuteToggle(person)}
                      className="btn btn-xs"
                    >
                      {person.muted ? (
                        <>
                          <Volume2 className="h-3 w-3" />
                          Unmute
                        </>
                      ) : (
                        <>
                          <VolumeX className="h-3 w-3" />
                          Mute
                        </>
                      )}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="ui-card min-w-0 space-y-3 overflow-hidden p-4">
          <div className="border-b border-border pb-2.5 text-xs font-semibold text-foreground">
            Recent Signal Runs ({String(runs.length)})
          </div>
          {runs.length === 0 ? (
            <p className="text-xs text-muted-foreground">No signal runs processed yet.</p>
          ) : (
            <div className="max-h-72 space-y-2 overflow-y-auto overflow-x-hidden pr-1">
              {runs.map((run) => (
                <div
                  key={run.id}
                  className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border p-2.5 text-xs"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant={signalStatusVariant(run.status)}>{run.status}</Badge>
                      {run.jevAction !== undefined && run.jevAction.length > 0 && (
                        <Badge variant="info">{run.jevAction}</Badge>
                      )}
                      <span className="truncate font-medium text-foreground">
                        {run.summary ?? run.clusterKey}
                      </span>
                    </div>
                    {run.targets.length > 0 && (
                      <div className="break-all font-mono text-[11px] text-muted-foreground">
                        {run.targets.join(", ")}
                      </div>
                    )}
                  </div>
                  {run.status === "applied" && (
                    <button
                      type="button"
                      disabled={busyAction !== null}
                      onClick={() => void handleUndo(run.id)}
                      className="btn btn-xs shrink-0"
                    >
                      <RotateCcw className="h-3 w-3" />
                      Undo
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
