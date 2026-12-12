import {
  Activity,
  Blocks,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Plug,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Wrench,
} from "lucide-react";
import { useMemo, useState } from "react";

import type { FleetHookMCPServer, FleetHookSkill, FleetHooksResponse } from "../api/schema.js";
import type { StudioTab } from "../lib/studioRoutes.js";
import { AlertBanner, Badge, type SemanticVariant } from "./ui.js";

export interface FleetHooksViewProps {
  readonly data: FleetHooksResponse | null;
  readonly fleetUrl: string;
  readonly onRefresh: () => Promise<void>;
  readonly onNavigateTab: (tab: StudioTab) => void;
}

type ServerFilterMode = "all" | "hooked" | "on_demand" | "default";

interface FleetBadgeInfo {
  readonly label: string;
  readonly variant: SemanticVariant;
}

function serverFleetBadge(server: FleetHookMCPServer, fleetReachable: boolean): FleetBadgeInfo {
  if (!fleetReachable) {
    return { label: "Local Only", variant: "neutral" };
  }

  if (!server.fleetHooked) {
    return { label: "Not Hooked", variant: "warn" };
  }

  const state = (server.fleetState ?? "").toLowerCase();

  if (state === "error" || (server.fleetError ?? "").length > 0) {
    return { label: "Fleet Error", variant: "danger" };
  }

  if (state === "connected") {
    return { label: "Connected", variant: "ok" };
  }

  if (state === "dormant") {
    return { label: "On-Demand Ready", variant: "info" };
  }

  if (state === "disabled") {
    return { label: "Disabled", variant: "neutral" };
  }

  return { label: "Hooked", variant: "ok" };
}

function providerTargetTab(providerId: string): StudioTab {
  if (providerId === "vault") {
    return "vault";
  }

  return "integrations";
}

function providerLabel(providerId: string): string {
  switch (providerId) {
    case "gsuite":
      return "Google Workspace";
    case "github":
      return "GitHub";
    case "doordash":
      return "DoorDash";
    case "imessage":
      return "iMessage";
    case "signal":
      return "Signal";
    case "gmessages":
      return "Google Messages";
    case "vault":
      return "Vault";
    default:
      return providerId;
  }
}

function serverMatchesFilter(
  server: FleetHookMCPServer,
  mode: ServerFilterMode,
  needle: string,
): boolean {
  if (mode === "hooked" && !server.fleetHooked) {
    return false;
  }

  if (mode === "on_demand" && server.loadMode !== "on_demand") {
    return false;
  }

  if (mode === "default" && server.loadMode === "on_demand") {
    return false;
  }

  if (needle.length === 0) {
    return true;
  }

  if (
    server.name.toLowerCase().includes(needle) ||
    server.endpointPath.toLowerCase().includes(needle)
  ) {
    return true;
  }

  for (const tool of server.tools) {
    if (
      tool.name.toLowerCase().includes(needle) ||
      (tool.description ?? "").toLowerCase().includes(needle)
    ) {
      return true;
    }
  }

  return false;
}

export function FleetHooksView(props: FleetHooksViewProps) {
  const [refreshing, setRefreshing] = useState(false);
  const [filterMode, setFilterMode] = useState<ServerFilterMode>("all");
  const [searchText, setSearchText] = useState("");
  const [expandedTools, setExpandedTools] = useState<Record<string, boolean>>({});
  const [expandedSkills, setExpandedSkills] = useState<Record<string, boolean>>({});
  const [refreshError, setRefreshError] = useState("");

  const data = props.data;
  const effectiveFleetUrl = (data?.fleet.fleetUrl || props.fleetUrl).replace(/\/+$/, "");
  const fleetPluginsHref = `${effectiveFleetUrl}/#plugins/big-boi`;

  const stats = useMemo(() => {
    if (data === null) {
      return {
        serverCount: 0,
        hookedServers: 0,
        totalTools: 0,
        skillCount: 0,
        hookedSkills: 0,
        eventHookCount: 0,
      };
    }

    let hookedServers = 0;
    let totalTools = 0;

    for (const srv of data.mcpServers) {
      if (srv.fleetHooked) {
        hookedServers += 1;
      }

      totalTools += srv.tools.length;
    }

    let hookedSkills = 0;

    for (const sk of data.skills) {
      if (sk.fleetHooked) {
        hookedSkills += 1;
      }
    }

    const eventHookCount =
      data.eventHooks.streamSources.length +
      data.eventHooks.pullSources.length +
      data.eventHooks.pushSources.length;

    return {
      serverCount: data.mcpServers.length,
      hookedServers,
      totalTools,
      skillCount: data.skills.length,
      hookedSkills,
      eventHookCount,
    };
  }, [data]);

  const filteredServers = useMemo(() => {
    if (data === null) {
      return [];
    }

    const needle = searchText.trim().toLowerCase();
    const out: FleetHookMCPServer[] = [];

    for (const srv of data.mcpServers) {
      if (serverMatchesFilter(srv, filterMode, needle)) {
        out.push(srv);
      }
    }

    return out;
  }, [data, filterMode, searchText]);

  async function handleRefresh(): Promise<void> {
    setRefreshing(true);
    setRefreshError("");

    try {
      await props.onRefresh();
    } catch (err) {
      setRefreshError(err instanceof Error ? err.message : "Failed to load Fleet hooks");
    } finally {
      setRefreshing(false);
    }
  }

  function toggleServerTools(name: string): void {
    setExpandedTools((prev) => ({
      ...prev,
      [name]: !(prev[name] ?? false),
    }));
  }

  function toggleSkillMarkdown(name: string): void {
    setExpandedSkills((prev) => ({
      ...prev,
      [name]: !(prev[name] ?? false),
    }));
  }

  if (data === null) {
    return (
      <section className="ui-card space-y-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Blocks className="h-4 w-4 text-accent-text" />
            <h1 className="fn-heading m-0 text-base font-bold text-foreground">MCP &amp; Skills</h1>
          </div>
          <button
            type="button"
            disabled={refreshing}
            onClick={() => void handleRefresh()}
            className="btn btn-sm"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            {refreshing ? "Loading..." : "Load Hooks"}
          </button>
        </div>
        <p className="m-0 text-xs text-muted-foreground">
          Inspecting Big Boi MCP servers, bundled skills, and Fleet hooks...
        </p>
        {refreshError.length > 0 && <AlertBanner variant="danger">{refreshError}</AlertBanner>}
      </section>
    );
  }

  return (
    <div className="space-y-4">
      <section className="ui-card space-y-4 p-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <Blocks className="h-4 w-4 text-accent-text" />
              <h1 className="fn-heading m-0 text-base font-bold text-foreground">
                MCP &amp; Skills
              </h1>
              <Badge variant={data.fleet.reachable ? "ok" : "warn"}>
                {data.fleet.reachable ? "Fleet Live" : "Local Manifest"}
              </Badge>
              <Badge variant="neutral">v{data.plugin.version}</Badge>
              <Badge variant="neutral">{data.plugin.os}</Badge>
            </div>
            <p className="m-0 text-xs text-muted-foreground">
              Live MCP endpoints, tool schemas, bundled skills, and event stream hooks exposed by{" "}
              <code>{data.plugin.name}</code> to Fleet.
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={refreshing}
              onClick={() => void handleRefresh()}
              className="btn btn-sm"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {refreshing ? "Refreshing..." : "Refresh"}
            </button>
            <button
              type="button"
              onClick={() => props.onNavigateTab("integrations")}
              className="btn btn-sm"
            >
              <Plug className="h-3.5 w-3.5" />
              Integrations Auth
            </button>
            <a
              href={fleetPluginsHref}
              target="_blank"
              rel="noreferrer"
              className="btn btn-sm btn-primary no-underline"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              Open in Fleet
            </a>
          </div>
        </div>

        {refreshError.length > 0 && <AlertBanner variant="danger">{refreshError}</AlertBanner>}

        {!data.fleet.reachable && (
          <AlertBanner variant="warn">
            <span>
              Showing embedded manifest and live local MCP endpoints. Fleet Assistant status is
              unavailable{data.fleet.error ? ` (${data.fleet.error})` : ""}.
            </span>
          </AlertBanner>
        )}

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div className="rounded-[10px] border border-border-subtle bg-surface-alt/55 p-3">
            <div className="text-[11px] font-medium text-muted-foreground">MCP Servers</div>
            <div className="mt-1 flex items-baseline gap-2">
              <span className="text-lg font-bold text-foreground">{String(stats.serverCount)}</span>
              {data.fleet.reachable && (
                <span className="text-[11px] text-ok-text">
                  {String(stats.hookedServers)} hooked
                </span>
              )}
            </div>
          </div>

          <div className="rounded-[10px] border border-border-subtle bg-surface-alt/55 p-3">
            <div className="text-[11px] font-medium text-muted-foreground">Live Tools</div>
            <div className="mt-1 flex items-baseline gap-2">
              <span className="text-lg font-bold text-foreground">{String(stats.totalTools)}</span>
              <span className="text-[11px] text-muted-foreground">discovered</span>
            </div>
          </div>

          <div className="rounded-[10px] border border-border-subtle bg-surface-alt/55 p-3">
            <div className="text-[11px] font-medium text-muted-foreground">Skills</div>
            <div className="mt-1 flex items-baseline gap-2">
              <span className="text-lg font-bold text-foreground">{String(stats.skillCount)}</span>
              {data.fleet.reachable && (
                <span className="text-[11px] text-ok-text">
                  {String(stats.hookedSkills)} synced
                </span>
              )}
            </div>
          </div>

          <div className="rounded-[10px] border border-border-subtle bg-surface-alt/55 p-3">
            <div className="text-[11px] font-medium text-muted-foreground">Event Hooks</div>
            <div className="mt-1 flex items-baseline gap-2">
              <span className="text-lg font-bold text-foreground">
                {String(stats.eventHookCount)}
              </span>
              <span className="text-[11px] text-muted-foreground">
                {String(data.eventHooks.streamSources.length)} SSE /{" "}
                {String(data.eventHooks.pullSources.length)} pull /{" "}
                {String(data.eventHooks.pushSources.length)} push
              </span>
            </div>
          </div>
        </div>
      </section>

      <section className="ui-card space-y-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Wrench className="h-4 w-4 text-accent-text" />
            <h2 className="m-0 text-sm font-semibold text-foreground">MCP Servers &amp; Tools</h2>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <div
              className="flex flex-wrap items-center gap-1"
              role="group"
              aria-label="Filter MCP servers"
            >
              {(
                [
                  { id: "all", label: "All" },
                  { id: "hooked", label: "Hooked" },
                  { id: "on_demand", label: "On-Demand" },
                  { id: "default", label: "Default" },
                ] as const
              ).map((pill) => (
                <button
                  key={pill.id}
                  type="button"
                  aria-pressed={filterMode === pill.id}
                  onClick={() => setFilterMode(pill.id)}
                  className={
                    filterMode === pill.id ? "btn btn-sm btn-primary" : "btn btn-sm btn-ghost"
                  }
                >
                  {pill.label}
                </button>
              ))}
            </div>
            <input
              type="search"
              value={searchText}
              onChange={(event) => setSearchText(event.target.value)}
              placeholder="Filter server or tool..."
              aria-label="Filter MCP server or tool"
              className="w-full rounded-[8px] border border-border bg-surface px-2.5 py-1 text-xs text-foreground outline-none focus:border-accent sm:w-52"
            />
          </div>
        </div>

        {filteredServers.length === 0 ? (
          <p className="m-0 text-xs text-muted-foreground">
            No MCP servers match the active filter.
          </p>
        ) : (
          <div className="space-y-3">
            {filteredServers.map((srv) => {
              const badge = serverFleetBadge(srv, data.fleet.reachable);
              const toolsExpanded = expandedTools[srv.name] ?? false;

              return (
                <article
                  key={srv.name}
                  className="rounded-[10px] border border-border-subtle bg-surface-alt/40 p-3.5"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="m-0 font-mono text-sm font-semibold text-foreground">
                          {srv.name}
                        </h3>
                        <Badge variant={badge.variant}>{badge.label}</Badge>
                        <Badge variant={srv.localReady ? "ok" : "danger"}>
                          {srv.localReady
                            ? `${String(srv.tools.length)} tools`
                            : "Local Probe Failed"}
                        </Badge>
                        {srv.loadMode && (
                          <Badge variant={srv.loadMode === "on_demand" ? "info" : "neutral"}>
                            {srv.loadMode}
                          </Badge>
                        )}
                        {srv.approvalPolicy && (
                          <Badge variant="neutral">policy: {srv.approvalPolicy}</Badge>
                        )}
                        {srv.os.length > 0 && (
                          <Badge variant={srv.hostSupported ? "neutral" : "warn"}>
                            os: {srv.os.join(", ")}
                          </Badge>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                        <code>{srv.endpointPath || srv.manifestUrl}</code>
                        <span>transport: {srv.transport}</span>
                        {srv.exposure && <span>exposure: {srv.exposure}</span>}
                        {srv.tags.length > 0 && <span>tags: {srv.tags.join(", ")}</span>}
                        {srv.fleetHooked && srv.fleetToolCount > 0 && (
                          <span>Fleet tools: {String(srv.fleetToolCount)}</span>
                        )}
                      </div>
                    </div>

                    <button
                      type="button"
                      aria-expanded={toolsExpanded}
                      onClick={() => toggleServerTools(srv.name)}
                      className="btn btn-sm"
                    >
                      {toolsExpanded ? (
                        <ChevronDown className="h-3.5 w-3.5" />
                      ) : (
                        <ChevronRight className="h-3.5 w-3.5" />
                      )}
                      Tools ({String(srv.tools.length)})
                    </button>
                  </div>

                  {(srv.linkedProviders.length > 0 || srv.linkedSkills.length > 0) && (
                    <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
                      {srv.linkedProviders.map((provId) => (
                        <button
                          key={provId}
                          type="button"
                          onClick={() => props.onNavigateTab(providerTargetTab(provId))}
                          className="btn btn-sm"
                        >
                          <Plug className="h-3 w-3" />
                          {providerLabel(provId)}
                        </button>
                      ))}
                      {srv.linkedSkills.map((skillName) => (
                        <Badge key={skillName} variant="info">
                          skill: {skillName}
                        </Badge>
                      ))}
                    </div>
                  )}

                  {srv.localError && (
                    <AlertBanner variant="danger" className="mt-2">
                      Local MCP probe error: {srv.localError}
                    </AlertBanner>
                  )}

                  {srv.fleetError && (
                    <AlertBanner variant="danger" className="mt-2">
                      Fleet MCP error: {srv.fleetError}
                    </AlertBanner>
                  )}

                  {toolsExpanded && (
                    <div className="mt-3 divide-y divide-border-subtle rounded-[8px] border border-border-subtle bg-surface">
                      {srv.tools.length === 0 ? (
                        <div className="p-3 text-xs text-muted-foreground">No tools reported.</div>
                      ) : (
                        srv.tools.map((tool) => (
                          <div
                            key={tool.name}
                            className="flex flex-wrap items-start justify-between gap-2 p-2.5"
                          >
                            <div className="min-w-0 flex-1">
                              <div className="font-mono text-xs font-semibold text-foreground">
                                {tool.name}
                              </div>
                              {tool.description && (
                                <p className="mt-0.5 mb-0 text-[11px] text-muted-foreground">
                                  {tool.description}
                                </p>
                              )}
                            </div>
                            <div className="flex shrink-0 items-center gap-1.5">
                              {tool.readOnly ? (
                                <Badge variant="ok">read-only</Badge>
                              ) : tool.requiresApproval ? (
                                <Badge variant="warn">approval required</Badge>
                              ) : (
                                <Badge variant="neutral">write</Badge>
                              )}
                            </div>
                          </div>
                        ))
                      )}
                    </div>
                  )}
                </article>
              );
            })}
          </div>
        )}
      </section>

      <section className="ui-card space-y-3 p-4">
        <div className="flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-accent-text" />
          <h2 className="m-0 text-sm font-semibold text-foreground">Bundled Skills</h2>
        </div>

        <div className="grid gap-3 md:grid-cols-2">
          {data.skills.map((skill: FleetHookSkill) => {
            const expanded = expandedSkills[skill.name] ?? false;

            return (
              <article
                key={skill.name}
                className="flex flex-col justify-between rounded-[10px] border border-border-subtle bg-surface-alt/40 p-3.5"
              >
                <div className="space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <h3 className="m-0 font-mono text-sm font-semibold text-foreground">
                        {skill.name}
                      </h3>
                      <Badge variant={skill.fleetHooked ? "ok" : "neutral"}>
                        {skill.fleetHooked ? "Synced in Fleet" : "Local Manifest"}
                      </Badge>
                    </div>
                    {skill.exposure && <Badge variant="neutral">{skill.exposure}</Badge>}
                  </div>

                  {skill.description && (
                    <p className="m-0 text-xs text-muted-foreground">{skill.description}</p>
                  )}

                  <div className="flex flex-wrap items-center gap-1.5">
                    {skill.mcpServers.map((srvName) => (
                      <Badge key={srvName} variant="info">
                        mcp: {srvName}
                      </Badge>
                    ))}
                    {skill.fleetSource && (
                      <Badge variant="neutral">source: {skill.fleetSource}</Badge>
                    )}
                  </div>
                </div>

                <div className="mt-3">
                  <button
                    type="button"
                    aria-expanded={expanded}
                    onClick={() => toggleSkillMarkdown(skill.name)}
                    className="btn btn-sm"
                  >
                    {expanded ? (
                      <ChevronDown className="h-3.5 w-3.5" />
                    ) : (
                      <ChevronRight className="h-3.5 w-3.5" />
                    )}
                    {expanded ? "Hide SKILL.md" : "View SKILL.md"}
                  </button>

                  {expanded && (
                    <pre className="mt-2 max-h-64 overflow-auto rounded-[8px] border border-border-subtle bg-surface p-3 font-mono text-[11px] whitespace-pre-wrap text-foreground">
                      {skill.markdown}
                    </pre>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      </section>

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="ui-card space-y-3 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Activity className="h-4 w-4 text-accent-text" />
              <h2 className="m-0 text-sm font-semibold text-foreground">
                Event &amp; Stream Hooks
              </h2>
            </div>
            <Badge variant="neutral">prefix: {data.eventHooks.emitsPrefix || "bigboi."}</Badge>
          </div>

          <div className="space-y-2.5 text-xs">
            <div>
              <div className="mb-1 font-medium text-muted-foreground">Stream Sources (SSE)</div>
              <div className="space-y-1.5">
                {data.eventHooks.streamSources.map((ss) => (
                  <div
                    key={ss.name}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border border-border-subtle bg-surface-alt/40 px-2.5 py-2"
                  >
                    <div className="min-w-0">
                      <span className="font-mono font-semibold text-foreground">{ss.name}</span>
                      <span className="ml-2 text-[11px] text-muted-foreground">{ss.url}</span>
                    </div>
                    <div className="flex items-center gap-1.5">
                      {ss.os.length > 0 && (
                        <Badge variant={ss.hostSupported ? "ok" : "warn"}>
                          os: {ss.os.join(", ")}
                        </Badge>
                      )}
                      <Badge variant="info">sse</Badge>
                    </div>
                  </div>
                ))}
              </div>
            </div>

            <div>
              <div className="mb-1 font-medium text-muted-foreground">Pull &amp; Push Sources</div>
              <div className="space-y-1.5">
                {data.eventHooks.pullSources.map((ps) => (
                  <div
                    key={ps.name}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border border-border-subtle bg-surface-alt/40 px-2.5 py-2"
                  >
                    <div className="min-w-0">
                      <span className="font-mono font-semibold text-foreground">{ps.name}</span>
                      <span className="ml-2 text-[11px] text-muted-foreground">
                        every {String(ps.intervalMinutes)}m
                      </span>
                    </div>
                    <Badge variant="neutral">pull</Badge>
                  </div>
                ))}
                {data.eventHooks.pushSources.map((ps) => (
                  <div
                    key={ps.name}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border border-border-subtle bg-surface-alt/40 px-2.5 py-2"
                  >
                    <div className="min-w-0">
                      <span className="font-mono font-semibold text-foreground">{ps.name}</span>
                      {ps.defaultChannel && (
                        <span className="ml-2 text-[11px] text-muted-foreground">
                          #{ps.defaultChannel}
                        </span>
                      )}
                    </div>
                    <Badge variant="info">{ps.forwardOnly ? "push forward" : "push"}</Badge>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </section>

        <section className="ui-card space-y-3 p-4">
          <div className="flex items-center gap-2">
            <ShieldAlert className="h-4 w-4 text-accent-text" />
            <h2 className="m-0 text-sm font-semibold text-foreground">Host Prerequisites</h2>
          </div>

          <div className="space-y-2">
            {data.prerequisites.map((pr) => (
              <div
                key={pr.id}
                className="rounded-[8px] border border-border-subtle bg-surface-alt/40 p-2.5 text-xs"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-mono font-semibold text-foreground">
                    {pr.name || pr.id}
                  </span>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge variant={pr.hostApplicable ? "ok" : "neutral"}>
                      {pr.hostApplicable ? "applicable" : "inactive on host"}
                    </Badge>
                    {pr.os.length > 0 && <Badge variant="neutral">{pr.os.join(", ")}</Badge>}
                    {pr.optional && <Badge variant="neutral">optional</Badge>}
                  </div>
                </div>
                {pr.description && (
                  <p className="mt-1 mb-0 text-[11px] text-muted-foreground">{pr.description}</p>
                )}
                {pr.help && <p className="mt-1 mb-0 text-[11px] text-text-soft">{pr.help}</p>}
              </div>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
}
