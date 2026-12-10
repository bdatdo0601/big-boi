import React, { useState } from "react";
import { Check, EyeOff, Plus, RefreshCw, ShieldAlert, Sparkles, Trash2 } from "lucide-react";
import {
  createEventRule,
  deleteCuratedEvent,
  deleteEventRule,
  patchCuratedEvent,
  updateEventRule,
  type UpsertEventRulePayload,
} from "../api/client.js";
import {
  EventRuleActionSchema,
  type CuratedEvent,
  type EventRule,
  type EventRuleAction,
} from "../api/schema.js";

export interface EventCuratorViewProps {
  readonly events: readonly CuratedEvent[];
  readonly rules: readonly EventRule[];
  readonly onEventsChange: (events: CuratedEvent[]) => void;
  readonly onRulesChange: (rules: EventRule[]) => void;
  readonly onRefreshAll: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

interface RuleFormState {
  readonly name: string;
  readonly source: string;
  readonly typePattern: string;
  readonly repo: string;
  readonly action: EventRuleAction;
  readonly allowPrivate: boolean;
  readonly publicKind: string;
  readonly priority: string;
  readonly tags: string;
}

const INITIAL_RULE_FORM: RuleFormState = {
  name: "",
  source: "",
  typePattern: "github.release.*",
  repo: "",
  action: "auto_public",
  allowPrivate: false,
  publicKind: "",
  priority: "50",
  tags: "",
};

function actionBadgeClass(action: EventRuleAction): string {
  switch (action) {
    case "auto_public":
      return "bg-emerald-50 text-emerald-700 border-emerald-200";
    case "private_review":
      return "bg-amber-50 text-amber-800 border-amber-200";
    case "ignore":
      return "bg-slate-100 text-slate-600 border-slate-200";
  }
}

function formatRuleMatchers(rule: EventRule): string {
  const matchers: string[] = [];

  if (rule.typePattern) {
    matchers.push(`type=${rule.typePattern}`);
  }

  if (rule.source) {
    matchers.push(`src=${rule.source}`);
  }

  if (rule.repo) {
    matchers.push(`repo=${rule.repo}`);
  }

  if (rule.allowPrivate) {
    matchers.push("allowPrivate");
  }

  return matchers.join(" ") || "*";
}

export function EventCuratorView(props: EventCuratorViewProps): React.ReactElement {
  const { events, rules, onEventsChange, onRulesChange, onRefreshAll, onToast } = props;
  const [busyId, setBusyId] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [ruleForm, setRuleForm] = useState<RuleFormState>(INITIAL_RULE_FORM);
  const [creatingRule, setCreatingRule] = useState(false);

  const pendingEvents: CuratedEvent[] = [];
  const publicEvents: CuratedEvent[] = [];

  for (const ev of events) {
    if (ev.public) {
      publicEvents.push(ev);
    } else {
      pendingEvents.push(ev);
    }
  }

  async function handleRefresh(): Promise<void> {
    setRefreshing(true);

    try {
      await onRefreshAll();
    } finally {
      setRefreshing(false);
    }
  }

  async function handleTogglePublic(ev: CuratedEvent, makePublic: boolean): Promise<void> {
    setBusyId(ev.id);

    try {
      const res = await patchCuratedEvent(ev.id, { public: makePublic });
      const next: CuratedEvent[] = [];

      for (const item of events) {
        next.push(item.id === ev.id ? res.event : item);
      }

      onEventsChange(next);

      if (makePublic) {
        onToast(
          res.livePublished
            ? `Promoted "${ev.title}" and pushed live to AppSync.`
            : `Promoted "${ev.title}" to public event feed.`,
        );
      } else {
        onToast(`Moved "${ev.title}" back to Private Review.`);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to update event visibility.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleDeleteEvent(ev: CuratedEvent): Promise<void> {
    setBusyId(ev.id);

    try {
      await deleteCuratedEvent(ev.id);
      const next: CuratedEvent[] = [];

      for (const item of events) {
        if (item.id !== ev.id) {
          next.push(item);
        }
      }

      onEventsChange(next);
      onToast(`Dismissed "${ev.title}".`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to delete event.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleCreateRule(e: React.FormEvent): Promise<void> {
    e.preventDefault();
    const trimmedName = ruleForm.name.trim();

    if (!trimmedName) {
      onToast("Rule name is required.");

      return;
    }

    setCreatingRule(true);

    try {
      const parsedPriority = Number.parseInt(ruleForm.priority, 10);
      const parsedTags: string[] = [];

      for (const part of ruleForm.tags.split(",")) {
        const cleaned = part.trim();

        if (cleaned) {
          parsedTags.push(cleaned);
        }
      }

      const payload: UpsertEventRulePayload = {
        name: trimmedName,
        enabled: true,
        priority: Number.isFinite(parsedPriority) ? parsedPriority : 50,
        typePattern: ruleForm.typePattern.trim() || undefined,
        source: ruleForm.source.trim() || undefined,
        repo: ruleForm.repo.trim() || undefined,
        allowPrivate: ruleForm.allowPrivate,
        action: ruleForm.action,
        publicKind: ruleForm.publicKind.trim() || undefined,
        tags: parsedTags.length > 0 ? parsedTags : undefined,
      };

      const created = await createEventRule(payload);

      onRulesChange([created, ...rules]);
      setRuleForm(INITIAL_RULE_FORM);
      onToast(`Saved rule "${created.name}".`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to create event rule.");
    } finally {
      setCreatingRule(false);
    }
  }

  async function handleToggleRuleEnabled(rule: EventRule): Promise<void> {
    setBusyId(rule.id);

    try {
      const updated = await updateEventRule(rule.id, { enabled: !rule.enabled });
      const next: EventRule[] = [];

      for (const r of rules) {
        next.push(r.id === rule.id ? updated : r);
      }

      onRulesChange(next);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to update rule.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleDeleteRule(rule: EventRule): Promise<void> {
    setBusyId(rule.id);

    try {
      await deleteEventRule(rule.id);
      const next: EventRule[] = [];

      for (const r of rules) {
        if (r.id !== rule.id) {
          next.push(r);
        }
      }

      onRulesChange(next);
      onToast(`Deleted rule "${rule.name}".`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to delete rule.");
    } finally {
      setBusyId(null);
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-slate-900">Event Pipeline Curator</h2>
          <p className="text-sm text-slate-500">
            Review private Fleet events before publishing, inspect live public events, and manage
            deterministic projection rules.
          </p>
        </div>
        <button
          type="button"
          onClick={() => void handleRefresh()}
          disabled={refreshing}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50"
        >
          <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
          Refresh
        </button>
      </div>

      <div className="grid gap-6 lg:grid-cols-2">
        <section className="rounded-xl border border-amber-200 bg-white p-5 shadow-xs">
          <div className="mb-4 flex items-center justify-between">
            <div className="flex items-center gap-2">
              <ShieldAlert className="h-4 w-4 text-amber-600" />
              <h3 className="text-sm font-semibold text-slate-900">Pending Private Review</h3>
            </div>
            <span className="rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-medium text-amber-800">
              {String(pendingEvents.length)}
            </span>
          </div>

          {pendingEvents.length === 0 ? (
            <p className="rounded-lg border border-dashed border-slate-200 p-4 text-sm text-slate-500">
              No events waiting for private review.
            </p>
          ) : (
            <div className="space-y-3">
              {pendingEvents.map((ev) => (
                <div key={ev.id} className="rounded-lg border border-slate-200 p-3">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5 text-xs text-slate-500">
                        <span className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-slate-700">
                          {ev.rawType || ev.kind}
                        </span>
                        <span>{ev.repo || ev.source}</span>
                        <span>{ev.timestamp}</span>
                      </div>
                      <h4 className="mt-1 truncate text-sm font-medium text-slate-900">
                        {ev.title}
                      </h4>
                      {ev.summary ? (
                        <p className="mt-0.5 text-xs text-slate-600">{ev.summary}</p>
                      ) : null}
                    </div>
                  </div>
                  <div className="mt-3 flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      disabled={busyId === ev.id}
                      onClick={() => void handleTogglePublic(ev, true)}
                      className="inline-flex items-center gap-1 rounded-md bg-emerald-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-emerald-700 disabled:opacity-50"
                    >
                      <Check className="h-3.5 w-3.5" />
                      Promote Public
                    </button>
                    <button
                      type="button"
                      disabled={busyId === ev.id}
                      onClick={() => void handleDeleteEvent(ev)}
                      className="inline-flex items-center gap-1 rounded-md border border-slate-300 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      Dismiss
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs">
          <div className="mb-4 flex items-center justify-between">
            <div className="flex items-center gap-2">
              <Sparkles className="h-4 w-4 text-emerald-600" />
              <h3 className="text-sm font-semibold text-slate-900">Public Event Feed</h3>
            </div>
            <span className="rounded-full bg-emerald-100 px-2.5 py-0.5 text-xs font-medium text-emerald-800">
              {String(publicEvents.length)}
            </span>
          </div>

          {publicEvents.length === 0 ? (
            <p className="rounded-lg border border-dashed border-slate-200 p-4 text-sm text-slate-500">
              No public events projected yet.
            </p>
          ) : (
            <div className="space-y-3">
              {publicEvents.map((ev) => (
                <div key={ev.id} className="rounded-lg border border-slate-200 p-3">
                  <div className="flex flex-wrap items-center gap-1.5 text-xs text-slate-500">
                    <span className="rounded bg-emerald-50 px-1.5 py-0.5 font-mono text-emerald-700">
                      {ev.kind}
                    </span>
                    <span>{ev.source}</span>
                    <span>{ev.timestamp}</span>
                  </div>
                  <h4 className="mt-1 text-sm font-medium text-slate-900">{ev.title}</h4>
                  {ev.summary ? (
                    <p className="mt-0.5 text-xs text-slate-600">{ev.summary}</p>
                  ) : null}
                  <div className="mt-3 flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      disabled={busyId === ev.id}
                      onClick={() => void handleTogglePublic(ev, false)}
                      className="inline-flex items-center gap-1 rounded-md border border-slate-300 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50"
                    >
                      <EyeOff className="h-3.5 w-3.5" />
                      Demote to Private
                    </button>
                    <button
                      type="button"
                      disabled={busyId === ev.id}
                      onClick={() => void handleDeleteEvent(ev)}
                      className="inline-flex items-center gap-1 rounded-md border border-rose-200 px-2.5 py-1 text-xs font-medium text-rose-700 hover:bg-rose-50 disabled:opacity-50"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      Remove
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>
      </div>

      <section className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs">
        <div className="mb-4">
          <h3 className="text-sm font-semibold text-slate-900">Event Routing Rules</h3>
          <p className="text-xs text-slate-500">
            Rules evaluate highest priority first. Private repositories fail closed to Private
            Review unless Allow Private is checked.
          </p>
        </div>

        <form
          onSubmit={(e) => void handleCreateRule(e)}
          className="mb-6 grid gap-3 rounded-lg border border-slate-200 bg-slate-50 p-4 md:grid-cols-4"
        >
          <input
            type="text"
            placeholder="Rule name (e.g. Auto Bluesky)"
            value={ruleForm.name}
            onChange={(e) => setRuleForm({ ...ruleForm, name: e.target.value })}
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          />
          <select
            value={ruleForm.action}
            onChange={(e) =>
              setRuleForm({ ...ruleForm, action: EventRuleActionSchema.parse(e.target.value) })
            }
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          >
            <option value="auto_public">auto_public</option>
            <option value="private_review">private_review</option>
            <option value="ignore">ignore</option>
          </select>
          <input
            type="text"
            placeholder="Type pattern (e.g. bluesky.*)"
            value={ruleForm.typePattern}
            onChange={(e) => setRuleForm({ ...ruleForm, typePattern: e.target.value })}
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          />
          <input
            type="text"
            placeholder="Repo (optional, owner/name)"
            value={ruleForm.repo}
            onChange={(e) => setRuleForm({ ...ruleForm, repo: e.target.value })}
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          />
          <input
            type="text"
            placeholder="Source (optional, e.g. github)"
            value={ruleForm.source}
            onChange={(e) => setRuleForm({ ...ruleForm, source: e.target.value })}
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          />
          <input
            type="text"
            placeholder="Public kind override"
            value={ruleForm.publicKind}
            onChange={(e) => setRuleForm({ ...ruleForm, publicKind: e.target.value })}
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          />
          <input
            type="number"
            placeholder="Priority"
            value={ruleForm.priority}
            onChange={(e) => setRuleForm({ ...ruleForm, priority: e.target.value })}
            className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
          />
          <div className="flex items-center justify-between gap-2">
            <label className="inline-flex items-center gap-1.5 text-xs text-slate-700">
              <input
                type="checkbox"
                checked={ruleForm.allowPrivate}
                onChange={(e) => setRuleForm({ ...ruleForm, allowPrivate: e.target.checked })}
              />
              Allow private repo
            </label>
            <button
              type="submit"
              disabled={creatingRule}
              className="inline-flex items-center gap-1 rounded-md bg-slate-900 px-3 py-1.5 text-xs font-medium text-white hover:bg-slate-800 disabled:opacity-50"
            >
              <Plus className="h-3.5 w-3.5" />
              Add Rule
            </button>
          </div>
        </form>

        {rules.length === 0 ? (
          <p className="text-sm text-slate-500">
            No custom event rules configured; built-in allowlist defaults apply.
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="border-b border-slate-200 text-xs uppercase text-slate-500">
                <tr>
                  <th className="py-2 pr-3">Rule</th>
                  <th className="py-2 pr-3">Action</th>
                  <th className="py-2 pr-3">Matchers</th>
                  <th className="py-2 pr-3">Priority</th>
                  <th className="py-2 pr-3">Status</th>
                  <th className="py-2 text-right">Manage</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {rules.map((rule) => (
                  <tr key={rule.id}>
                    <td className="py-2.5 pr-3 font-medium text-slate-900">{rule.name}</td>
                    <td className="py-2.5 pr-3">
                      <span
                        className={`inline-block rounded-full border px-2 py-0.5 text-xs font-medium ${actionBadgeClass(rule.action)}`}
                      >
                        {rule.action}
                      </span>
                    </td>
                    <td className="py-2.5 pr-3 font-mono text-xs text-slate-600">
                      {formatRuleMatchers(rule)}
                    </td>
                    <td className="py-2.5 pr-3 text-xs text-slate-600">
                      {String(rule.priority ?? 0)}
                    </td>
                    <td className="py-2.5 pr-3">
                      <button
                        type="button"
                        disabled={busyId === rule.id}
                        onClick={() => void handleToggleRuleEnabled(rule)}
                        className={`rounded-md px-2 py-0.5 text-xs font-medium ${
                          rule.enabled
                            ? "bg-emerald-50 text-emerald-700"
                            : "bg-slate-100 text-slate-500"
                        }`}
                      >
                        {rule.enabled ? "Enabled" : "Paused"}
                      </button>
                    </td>
                    <td className="py-2.5 text-right">
                      <button
                        type="button"
                        disabled={busyId === rule.id}
                        onClick={() => void handleDeleteRule(rule)}
                        className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-rose-700 hover:bg-rose-50 disabled:opacity-50"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                        Delete
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
