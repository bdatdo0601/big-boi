import {
  Blocks,
  Check,
  ExternalLink,
  Plug,
  Plus,
  QrCode,
  RefreshCw,
  Shield,
  Terminal,
  Trash2,
} from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";

import {
  buildGitHubOAuthStartUrl,
  buildGSuiteOAuthStartUrl,
  cancelGMessagesPair,
  cancelSignalDeviceLink,
  deleteIntegrationAccount,
  finishDoorDashCLISignIn,
  getGMessagesPairStatus,
  getSignalDeviceLinkStatus,
  installGSuiteFlightsRuntime,
  patchIntegrationAccount,
  setGSuiteMapsKey,
  startDoorDashCLISignIn,
  startGMessagesPair,
  startSignalDeviceLink,
  testGSuiteMaps,
  testIntegrationAccount,
  upsertIntegrationAccount,
  type UpsertIntegrationAccountInput,
} from "../api/client.js";
import type {
  GMessagesPairSession,
  IntegrationAccount,
  IntegrationProvider,
  SignalLinkSession,
} from "../api/schema.js";
import type { StudioTab } from "../lib/studioRoutes.js";
import { AlertBanner, Badge } from "./ui.js";

export interface IntegrationsViewProps {
  readonly providers: readonly IntegrationProvider[];
  readonly fleetUrl: string;
  readonly onRefresh: () => Promise<void>;
  readonly onNavigateTab: (tab: StudioTab) => void;
  readonly onToast: (message: string) => void;
}

interface AccountDraft {
  readonly id: string;
  readonly label: string;
  readonly email: string;
  readonly username: string;
  readonly apiKey: string;
  readonly webhookSecret: string;
  readonly apiBaseUrl: string;
  readonly dbPath: string;
  readonly ignoreSelf: boolean;
  readonly rpcUrl: string;
  readonly setDefault: boolean;
}

interface DoorDashPendingAuth {
  readonly authorizeUrl: string;
  readonly accountId: string;
  readonly label: string;
}

const EMPTY_DRAFT: AccountDraft = {
  id: "",
  label: "",
  email: "",
  username: "",
  apiKey: "",
  webhookSecret: "",
  apiBaseUrl: "",
  dbPath: "",
  ignoreSelf: false,
  rpcUrl: "",
  setDefault: false,
};

function providerOAuthStartUrl(providerId: string, accountId?: string, label?: string): string {
  if (providerId === "github") {
    return buildGitHubOAuthStartUrl(accountId, label);
  }

  return buildGSuiteOAuthStartUrl(accountId, label);
}

function providerOAuthConnectLabel(providerId: string): string {
  return providerId === "github" ? "Connect with GitHub" : "Connect with Google";
}

function providerOAuthSaveConnectLabel(providerId: string): string {
  return providerId === "github" ? "Save & Connect GitHub" : "Save & Connect Google";
}

function testResultSummary(
  providerId: string,
  result: Awaited<ReturnType<typeof testIntegrationAccount>>,
): string {
  if (!result.ok) {
    return result.error ?? "Connection test failed";
  }

  if (providerId === "github" && result.login) {
    return `Connected to GitHub as @${result.login}.`;
  }

  if (providerId === "gsuite" && result.emailAddress) {
    return `Connected to Google Workspace (${result.emailAddress}).`;
  }

  if (providerId === "doordash") {
    if (result.authSource === "keychain-bridge") {
      return "DoorDash verified via macOS Keychain Bridge (dd-cli).";
    }

    if (result.authSource === "dd-cli") {
      return "DoorDash verified via dd-cli session.";
    }

    if (result.orderCount !== undefined) {
      return `Connected to DoorDash (${String(result.orderCount)} order(s)).`;
    }
  }

  if (providerId === "imessage") {
    const chats = result.chatCount !== undefined ? String(result.chatCount) : "0";
    const msgs = result.messageCount !== undefined ? String(result.messageCount) : "0";
    const baseMsg = `iMessage ready (${chats} chat(s), ${msgs} message(s)).`;

    return result.automationWarning
      ? `${baseMsg} Automation warning: ${result.automationWarning}`
      : baseMsg;
  }

  if (providerId === "signal") {
    const num = result.phoneNumber ?? result.account ?? "default";
    const ver = result.version ? ` via signal-cli ${result.version}` : "";

    return `Signal verified (${num})${ver}.`;
  }

  if (providerId === "gmessages") {
    const acct = result.account ?? "default";
    const chats = result.chatCount !== undefined ? String(result.chatCount) : "0";
    const state = result.connected ? "connected" : "paired";

    return `Google Messages ${state} (${acct}, ${chats} chat(s)).`;
  }

  return "Connection test succeeded.";
}

function buildAccountMetadata(
  providerId: string,
  draft: AccountDraft,
): UpsertIntegrationAccountInput["metadata"] {
  if (providerId === "doordash" && draft.apiBaseUrl.trim().length > 0) {
    return { api_base_url: draft.apiBaseUrl.trim() };
  }

  if (providerId === "imessage") {
    const dbPath = draft.dbPath.trim();

    if (dbPath.length > 0 && draft.ignoreSelf) {
      return { db_path: dbPath, ignore_self: "true" };
    }

    if (dbPath.length > 0) {
      return { db_path: dbPath };
    }

    if (draft.ignoreSelf) {
      return { ignore_self: "true" };
    }
  }

  if (providerId === "signal") {
    const phone = draft.username.trim();
    const rpcUrl = draft.rpcUrl.trim();

    if (phone.length > 0 && rpcUrl.length > 0) {
      return { account: phone, rpc_url: rpcUrl };
    }

    if (phone.length > 0) {
      return { account: phone };
    }

    if (rpcUrl.length > 0) {
      return { rpc_url: rpcUrl };
    }
  }

  return undefined;
}

export function IntegrationsView(props: IntegrationsViewProps) {
  const [openAddProvider, setOpenAddProvider] = useState<string | null>(null);
  const [draft, setDraft] = useState<AccountDraft>(EMPTY_DRAFT);
  const [busyKey, setBusyKey] = useState<string>("");
  const [confirmDeleteKey, setConfirmDeleteKey] = useState<string>("");
  const [localError, setLocalError] = useState<string>("");
  const [refreshing, setRefreshing] = useState<boolean>(false);
  const [ddPendingAuth, setDdPendingAuth] = useState<DoorDashPendingAuth | null>(null);
  const [ddCallbackUrl, setDdCallbackUrl] = useState<string>("");
  const [signalLinkSession, setSignalLinkSession] = useState<SignalLinkSession | null>(null);
  const [gmPairSession, setGmPairSession] = useState<GMessagesPairSession | null>(null);
  const [gmPairOpen, setGmPairOpen] = useState<boolean>(false);
  const [gmAccountIdDraft, setGmAccountIdDraft] = useState<string>("");
  const [gmLabelDraft, setGmLabelDraft] = useState<string>("");
  const [gmCookiesDraft, setGmCookiesDraft] = useState<string>("");
  const [mapsKeyDraft, setMapsKeyDraft] = useState<string>("");
  const { onRefresh, onToast } = props;

  useEffect(() => {
    if (signalLinkSession === null || signalLinkSession.status !== "pending") {
      return undefined;
    }

    const sessionId = signalLinkSession.id;
    let active = true;

    async function pollSession(): Promise<void> {
      try {
        const next = await getSignalDeviceLinkStatus(sessionId);

        if (!active) {
          return;
        }

        setSignalLinkSession(next);

        if (next.status === "linked") {
          await onRefresh();
          onToast(
            next.linkedNumber
              ? `Linked Signal device ${next.linkedNumber}.`
              : "Linked Signal device.",
          );
        } else if (next.status === "error" && next.error) {
          setLocalError(next.error);
        }
      } catch (err) {
        if (active) {
          setLocalError(err instanceof Error ? err.message : "Failed to check Signal link status");
        }
      }
    }

    const timer = globalThis.setInterval(() => {
      void pollSession();
    }, 1500);

    return () => {
      active = false;
      globalThis.clearInterval(timer);
    };
  }, [onRefresh, onToast, signalLinkSession]);

  useEffect(() => {
    if (gmPairSession === null || gmPairSession.status !== "pending") {
      return undefined;
    }

    const sessionId = gmPairSession.id;
    let active = true;

    async function pollPairSession(): Promise<void> {
      try {
        const next = await getGMessagesPairStatus(sessionId);

        if (!active) {
          return;
        }

        setGmPairSession(next);

        if (next.status === "linked") {
          setGmCookiesDraft("");
          setGmPairOpen(false);
          await onRefresh();
          onToast(
            next.email
              ? `Paired Google Messages (${next.email}).`
              : next.phoneId
                ? `Paired Google Messages phone ${next.phoneId}.`
                : "Paired Google Messages phone.",
          );
        } else if (next.status === "error" && next.error) {
          setLocalError(next.error);
        }
      } catch (err) {
        if (active) {
          setLocalError(
            err instanceof Error ? err.message : "Failed to check Google Messages pair status",
          );
        }
      }
    }

    const timer = globalThis.setInterval(() => {
      void pollPairSession();
    }, 1500);

    return () => {
      active = false;
      globalThis.clearInterval(timer);
    };
  }, [gmPairSession, onRefresh, onToast]);

  const domainProviders: IntegrationProvider[] = [];
  const platformProviders: IntegrationProvider[] = [];

  for (const prov of props.providers) {
    if (prov.category === "domain") {
      domainProviders.push(prov);
    } else {
      platformProviders.push(prov);
    }
  }

  function startAdding(providerId: string): void {
    if (openAddProvider === providerId) {
      setOpenAddProvider(null);
      setDraft(EMPTY_DRAFT);

      return;
    }

    setOpenAddProvider(providerId);
    setDraft(EMPTY_DRAFT);
    setLocalError("");
  }

  async function handleRefresh(): Promise<void> {
    setRefreshing(true);
    setLocalError("");

    try {
      await props.onRefresh();
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to refresh integrations");
    } finally {
      setRefreshing(false);
    }
  }

  async function handleAddSubmit(
    event: FormEvent<HTMLFormElement>,
    providerId: string,
  ): Promise<void> {
    event.preventDefault();

    const cleanId = draft.id.trim();

    if (cleanId.length === 0) {
      setLocalError("Account ID is required (for example personal or work).");

      return;
    }

    const key = `add:${providerId}`;

    setBusyKey(key);
    setLocalError("");

    try {
      const metadata = buildAccountMetadata(providerId, draft);

      const payload: UpsertIntegrationAccountInput = {
        id: cleanId,
        label: draft.label.trim() || undefined,
        email: draft.email.trim() || undefined,
        username: draft.username.trim() || undefined,
        apiKey: draft.apiKey.trim() || undefined,
        webhookSecret: draft.webhookSecret.trim() || undefined,
        enabled: true,
        default: draft.setDefault,
        metadata,
      };

      await upsertIntegrationAccount(providerId, payload);
      await props.onRefresh();
      setOpenAddProvider(null);
      setDraft(EMPTY_DRAFT);
      props.onToast(`Saved ${providerId} account "${cleanId}".`);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to save integration account");
    } finally {
      setBusyKey("");
    }
  }

  async function handleStartDoorDashSignIn(accountId?: string, label?: string): Promise<void> {
    setBusyKey("dd-auth-start");
    setLocalError("");

    try {
      const res = await startDoorDashCLISignIn({ accountId, label });

      setDdPendingAuth(res);
      setDdCallbackUrl("");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to start DoorDash sign-in");
    } finally {
      setBusyKey("");
    }
  }

  async function handleFinishDoorDashSignIn(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();

    if (ddPendingAuth === null) {
      return;
    }

    const cleanUrl = ddCallbackUrl.trim();

    if (cleanUrl.length === 0) {
      setLocalError("Paste the callback URL after signing in to DoorDash.");

      return;
    }

    setBusyKey("dd-auth-finish");
    setLocalError("");

    try {
      const saved = await finishDoorDashCLISignIn({
        accountId: ddPendingAuth.accountId,
        label: ddPendingAuth.label,
        callbackUrl: cleanUrl,
      });

      await props.onRefresh();
      setDdPendingAuth(null);
      setDdCallbackUrl("");
      props.onToast(`Connected DoorDash account "${saved.id}" via dd-cli.`);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to complete DoorDash sign-in");
    } finally {
      setBusyKey("");
    }
  }

  async function handleStartSignalLink(accountId?: string, label?: string): Promise<void> {
    setBusyKey("signal-link-start");
    setLocalError("");

    try {
      const sess = await startSignalDeviceLink({
        deviceName: "big-boi",
        accountId,
        label,
      });

      setSignalLinkSession(sess);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to start Signal QR link");
    } finally {
      setBusyKey("");
    }
  }

  async function handleCancelSignalLink(): Promise<void> {
    if (signalLinkSession === null) {
      return;
    }

    setBusyKey("signal-link-cancel");

    try {
      const next = await cancelSignalDeviceLink(signalLinkSession.id);

      setSignalLinkSession(next.status === "cancelled" ? null : next);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to cancel Signal link");
    } finally {
      setBusyKey("");
    }
  }

  async function handleStartGMessagesPair(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();

    const cleanCookies = gmCookiesDraft.trim();

    if (cleanCookies.length === 0) {
      setLocalError("Paste Google Messages cookies or a copied cURL command first.");

      return;
    }

    setBusyKey("gmessages-pair-start");
    setLocalError("");

    try {
      const sess = await startGMessagesPair({
        accountId: gmAccountIdDraft.trim() || undefined,
        label: gmLabelDraft.trim() || undefined,
        cookiesInput: cleanCookies,
      });

      setGmPairSession(sess);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to start Google Messages pairing");
    } finally {
      setBusyKey("");
    }
  }

  async function handleCancelGMessagesPair(): Promise<void> {
    if (gmPairSession === null) {
      return;
    }

    setBusyKey("gmessages-pair-cancel");

    try {
      const next = await cancelGMessagesPair(gmPairSession.id);

      setGmPairSession(next.status === "cancelled" ? null : next);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to cancel Google Messages pair");
    } finally {
      setBusyKey("");
    }
  }

  async function handleSaveMapsKey(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();

    const cleanKey = mapsKeyDraft.trim();

    if (cleanKey.length === 0) {
      setLocalError("Enter a Google Maps API key to save.");

      return;
    }

    setBusyKey("gsuite-maps-save");
    setLocalError("");

    try {
      await setGSuiteMapsKey(cleanKey);
      setMapsKeyDraft("");
      await onRefresh();
      onToast("Saved encrypted Google Maps API key override.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to save Google Maps API key");
    } finally {
      setBusyKey("");
    }
  }

  async function handleClearMapsKey(): Promise<void> {
    setBusyKey("gsuite-maps-clear");
    setLocalError("");

    try {
      await setGSuiteMapsKey("");
      await onRefresh();
      onToast("Cleared Studio Google Maps API key override.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to clear Google Maps API key");
    } finally {
      setBusyKey("");
    }
  }

  async function handleTestMaps(): Promise<void> {
    setBusyKey("gsuite-maps-test");
    setLocalError("");

    try {
      const res = await testGSuiteMaps();

      await onRefresh();

      if (res.ok) {
        onToast(
          `Google Maps connected (${String(res.toolCount ?? 0)} tools via ${res.keySource ?? "key"}).`,
        );
      } else {
        setLocalError(res.error ?? "Google Maps test failed");
      }
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Google Maps test failed");
    } finally {
      setBusyKey("");
    }
  }

  async function handleInstallFlights(): Promise<void> {
    setBusyKey("gsuite-flights-install");
    setLocalError("");

    try {
      const res = await installGSuiteFlightsRuntime();

      await onRefresh();

      if (res.ok) {
        onToast(`Managed fli-mcp runtime ready (${String(res.toolCount ?? 0)} Flights tools).`);
      } else {
        setLocalError(res.error ?? "Failed to install fli-mcp runtime");
      }
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to install fli-mcp runtime");
    } finally {
      setBusyKey("");
    }
  }

  async function handleToggleEnabled(acct: IntegrationAccount): Promise<void> {
    const key = `toggle:${acct.provider}:${acct.id}`;

    setBusyKey(key);
    setLocalError("");

    try {
      await patchIntegrationAccount(acct.provider, acct.id, { enabled: !acct.enabled });
      await props.onRefresh();
      props.onToast(
        `${acct.enabled ? "Disabled" : "Enabled"} ${acct.provider} account "${acct.id}".`,
      );
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to update account status");
    } finally {
      setBusyKey("");
    }
  }

  async function handleSetDefault(acct: IntegrationAccount): Promise<void> {
    const key = `default:${acct.provider}:${acct.id}`;

    setBusyKey(key);
    setLocalError("");

    try {
      await patchIntegrationAccount(acct.provider, acct.id, { default: true, enabled: true });
      await props.onRefresh();
      props.onToast(`Set "${acct.id}" as default for ${acct.provider}.`);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to set default account");
    } finally {
      setBusyKey("");
    }
  }

  async function handleTestAccount(providerId: string, accountId: string): Promise<void> {
    const key = `test:${providerId}:${accountId}`;

    setBusyKey(key);
    setLocalError("");

    try {
      const result = await testIntegrationAccount(providerId, accountId);

      await props.onRefresh();

      if (result.ok) {
        props.onToast(testResultSummary(providerId, result));
      } else {
        setLocalError(testResultSummary(providerId, result));
      }
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Connection test failed");
    } finally {
      setBusyKey("");
    }
  }

  async function handleDeleteAccount(acct: IntegrationAccount): Promise<void> {
    const delKey = `${acct.provider}:${acct.id}`;

    if (confirmDeleteKey !== delKey) {
      setConfirmDeleteKey(delKey);

      return;
    }

    setBusyKey(`del:${delKey}`);
    setLocalError("");

    try {
      await deleteIntegrationAccount(acct.provider, acct.id);
      await props.onRefresh();
      setConfirmDeleteKey("");
      props.onToast(`Removed ${acct.provider} account "${acct.id}".`);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to remove account");
    } finally {
      setBusyKey("");
    }
  }

  const fleetPluginsHref = `${props.fleetUrl.replace(/\/+$/, "")}/#plugins/big-boi`;

  return (
    <div className="space-y-4">
      <section className="rounded-[12px] border border-border bg-surface p-4 shadow-card">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <div className="flex items-center gap-2">
              <Plug className="h-4 w-4 text-accent-text" />
              <h1 className="fn-heading m-0 text-base font-bold text-foreground">
                $ Integrations()
              </h1>
            </div>
            <p className="mt-1 mb-0 text-xs text-muted-foreground">
              Connect personal accounts via Google OAuth, GitHub OAuth, DoorDash CLI, macOS
              iMessage, Signal (`signal-cli`), or Google Messages. Live MCP health and SSE stream
              bindings appear in Fleet.
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => props.onNavigateTab("mcp-skills")}
              className="btn btn-sm"
            >
              <Blocks className="h-3.5 w-3.5" />
              MCP &amp; Skills
            </button>
            <a href={fleetPluginsHref} target="_blank" rel="noreferrer" className="btn btn-sm">
              <ExternalLink className="h-3.5 w-3.5" />
              Fleet Plugin View
            </a>
            <button
              type="button"
              disabled={refreshing}
              onClick={() => void handleRefresh()}
              className="btn btn-sm"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {refreshing ? "Refreshing..." : "Refresh"}
            </button>
          </div>
        </div>
      </section>

      {localError.length > 0 && <AlertBanner variant="danger">{localError}</AlertBanner>}

      <div className="grid grid-cols-1 gap-4">
        {domainProviders.map((prov) => {
          const isAdding = openAddProvider === prov.id;
          const cli = prov.cliStatus;
          const googleExtras = prov.googleExtras;
          const imStatus = prov.imessageStatus;
          const sigStatus = prov.signalStatus;
          const gmStatus = prov.gmessagesStatus;
          const hostBlocked = prov.hostSupported === false;

          return (
            <section
              key={prov.id}
              className="rounded-[12px] border border-border bg-surface p-4 shadow-card"
            >
              <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border pb-3">
                <div className="min-w-0 space-y-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="m-0 text-sm font-bold text-foreground">{prov.name}</h2>
                    <Badge
                      variant={hostBlocked ? "danger" : prov.accounts.length > 0 ? "ok" : "neutral"}
                    >
                      {prov.statusSummary}
                    </Badge>
                  </div>
                  <p className="m-0 text-xs text-muted-foreground">{prov.description}</p>
                  <div className="flex flex-wrap items-center gap-1.5 pt-0.5 font-mono text-[11px]">
                    {prov.mcpServer && (
                      <button
                        type="button"
                        onClick={() => props.onNavigateTab("mcp-skills")}
                        title="Inspect MCP tools in MCP & Skills"
                        className="cursor-pointer border-0 bg-transparent p-0"
                      >
                        <Badge variant="info">MCP: {prov.mcpServer}</Badge>
                      </button>
                    )}
                    {prov.skillName && (
                      <button
                        type="button"
                        onClick={() => props.onNavigateTab("mcp-skills")}
                        title="Inspect skill in MCP & Skills"
                        className="cursor-pointer border-0 bg-transparent p-0"
                      >
                        <Badge variant="neutral">Skill: {prov.skillName}</Badge>
                      </button>
                    )}
                    {prov.eventSource && <Badge variant="neutral">Event: {prov.eventSource}</Badge>}
                    {googleExtras && (
                      <>
                        <Badge variant={googleExtras.mapsConfigured ? "ok" : "neutral"}>
                          {googleExtras.mapsConfigured
                            ? `Google Maps ready (${googleExtras.mapsKeySource === "studio" ? "studio" : "plugin-big-boi"})`
                            : "Google Maps unconfigured"}
                        </Badge>
                        <Badge variant={googleExtras.flightsFound ? "ok" : "neutral"}>
                          {googleExtras.flightsFound
                            ? `Google Flights (${googleExtras.flightsSource ?? "ready"})`
                            : "fli-mcp missing"}
                        </Badge>
                        {googleExtras.pushConfigured && (
                          <Badge variant={(googleExtras.watchActiveCount ?? 0) > 0 ? "ok" : "warn"}>
                            Gmail Push ({googleExtras.watchActiveCount ?? 0} watch)
                          </Badge>
                        )}
                      </>
                    )}
                    {cli && (
                      <>
                        <Badge variant={cli.cliFound ? "ok" : "neutral"}>
                          {cli.cliFound ? "dd-cli ready" : "dd-cli missing"}
                        </Badge>
                        <Badge variant={cli.bridgeConnected ? "ok" : "neutral"}>
                          {cli.bridgeConnected ? "Keychain bridge active" : "Keychain bridge off"}
                        </Badge>
                        <Badge variant={cli.mcpWrapperFound ? "ok" : "neutral"}>
                          {cli.mcpWrapperFound ? "doordash-mcp active" : "doordash-mcp not built"}
                        </Badge>
                      </>
                    )}
                    {imStatus && (
                      <>
                        <Badge variant={imStatus.supported ? "ok" : "danger"}>
                          {imStatus.supported
                            ? `macOS (${imStatus.os})`
                            : `Unsupported (${imStatus.os})`}
                        </Badge>
                        {imStatus.supported && (
                          <>
                            <Badge variant={imStatus.dbReadable ? "ok" : "warn"}>
                              {imStatus.dbReadable
                                ? "chat.db readable"
                                : "Full Disk Access required"}
                            </Badge>
                            <Badge variant={imStatus.messagesAppFound ? "ok" : "neutral"}>
                              {imStatus.messagesAppFound
                                ? "Messages.app ready"
                                : "Messages.app missing"}
                            </Badge>
                          </>
                        )}
                      </>
                    )}
                    {sigStatus && (
                      <>
                        <Badge variant={sigStatus.cliFound ? "ok" : "neutral"}>
                          {sigStatus.cliFound ? "signal-cli ready" : "signal-cli missing"}
                        </Badge>
                        <Badge variant={sigStatus.daemonRunning ? "ok" : "neutral"}>
                          {sigStatus.daemonRunning
                            ? `Daemon active (${sigStatus.daemonMode ?? "rpc"})`
                            : "Daemon idle"}
                        </Badge>
                        <Badge variant={sigStatus.linkedAccounts.length > 0 ? "ok" : "neutral"}>
                          {String(sigStatus.linkedAccounts.length)} linked number(s)
                        </Badge>
                      </>
                    )}
                    {gmStatus && (
                      <>
                        <Badge variant={gmStatus.pairedAccounts.length > 0 ? "ok" : "neutral"}>
                          Paired ({String(gmStatus.pairedAccounts.length)})
                        </Badge>
                        <Badge variant={gmStatus.connectedAccounts.length > 0 ? "ok" : "neutral"}>
                          {gmStatus.connectedAccounts.length > 0
                            ? `Connected (${String(gmStatus.connectedAccounts.length)})`
                            : "Idle"}
                        </Badge>
                        {!gmStatus.phoneResponding && (
                          <Badge variant="warn">Phone not responding</Badge>
                        )}
                      </>
                    )}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-2">
                  {prov.supportsOAuth && prov.oauthConfigured && (
                    <a href={providerOAuthStartUrl(prov.id)} className="btn btn-sm btn-primary">
                      {providerOAuthConnectLabel(prov.id)}
                    </a>
                  )}
                  {prov.id === "doordash" && cli?.cliFound && (
                    <button
                      type="button"
                      disabled={busyKey === "dd-auth-start"}
                      onClick={() => void handleStartDoorDashSignIn()}
                      className="btn btn-sm btn-primary"
                    >
                      <Terminal className="h-3.5 w-3.5" />
                      {busyKey === "dd-auth-start" ? "Starting..." : "Sign in to DoorDash"}
                    </button>
                  )}
                  {prov.id === "signal" && sigStatus?.cliFound && (
                    <button
                      type="button"
                      disabled={busyKey === "signal-link-start"}
                      onClick={() => void handleStartSignalLink()}
                      className="btn btn-sm btn-primary"
                    >
                      <QrCode className="h-3.5 w-3.5" />
                      {busyKey === "signal-link-start" ? "Starting..." : "Link Signal Device (QR)"}
                    </button>
                  )}
                  {prov.id === "gmessages" && (
                    <button
                      type="button"
                      onClick={() => {
                        if (gmPairSession !== null) {
                          setGmPairSession(null);
                          setGmPairOpen(true);
                        } else {
                          setGmPairOpen((prev) => !prev);
                        }
                      }}
                      className="btn btn-sm btn-primary"
                    >
                      <Shield className="h-3.5 w-3.5" />
                      {gmPairOpen && gmPairSession === null
                        ? "Close Pairing"
                        : "Pair Google Messages"}
                    </button>
                  )}
                  {prov.id !== "gmessages" && (
                    <button
                      type="button"
                      disabled={hostBlocked}
                      onClick={() => startAdding(prov.id)}
                      className="btn btn-sm"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      {isAdding ? "Cancel" : "Add Account"}
                    </button>
                  )}
                </div>
              </div>

              {prov.hostReason && (
                <div className="mt-3">
                  <AlertBanner variant={hostBlocked ? "danger" : "warn"}>
                    {prov.hostReason}
                  </AlertBanner>
                </div>
              )}

              {prov.id === "signal" && signalLinkSession !== null && (
                <div className="mt-3 space-y-3 rounded-[10px] border border-border bg-surface-alt p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
                      <QrCode className="h-3.5 w-3.5" />
                      <span>Signal Device Linking ({signalLinkSession.accountId})</span>
                      <Badge
                        variant={
                          signalLinkSession.status === "linked"
                            ? "ok"
                            : signalLinkSession.status === "error"
                              ? "danger"
                              : "info"
                        }
                      >
                        {signalLinkSession.status}
                      </Badge>
                    </div>
                    {signalLinkSession.status === "pending" ? (
                      <button
                        type="button"
                        disabled={busyKey === "signal-link-cancel"}
                        onClick={() => void handleCancelSignalLink()}
                        className="btn btn-sm"
                      >
                        Cancel Linking
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => setSignalLinkSession(null)}
                        className="btn btn-sm"
                      >
                        Dismiss
                      </button>
                    )}
                  </div>

                  {signalLinkSession.status === "pending" && signalLinkSession.qrDataUrl && (
                    <div className="flex flex-wrap items-start gap-4">
                      <img
                        src={signalLinkSession.qrDataUrl}
                        alt="Signal device link QR code"
                        className="h-44 w-44 rounded-[8px] border border-border bg-white p-1.5"
                      />
                      <div className="min-w-[220px] flex-1 space-y-2 text-xs text-muted-foreground">
                        <p className="m-0">
                          Scan this QR code in the Signal mobile app under{" "}
                          <strong>Settings → Linked Devices → Link New Device</strong>.
                        </p>
                        {signalLinkSession.linkUri && (
                          <div className="rounded-[6px] border border-border bg-background px-2 py-1 font-mono text-[11px] break-all text-foreground">
                            {signalLinkSession.linkUri}
                          </div>
                        )}
                      </div>
                    </div>
                  )}

                  {signalLinkSession.status === "linked" && (
                    <div className="text-xs text-foreground">
                      Device linked
                      {signalLinkSession.linkedNumber
                        ? ` as ${signalLinkSession.linkedNumber}`
                        : ""}
                      . Signal SSE event stream and MCP tools are now active.
                    </div>
                  )}

                  {signalLinkSession.error && (
                    <div className="text-xs text-danger-text">{signalLinkSession.error}</div>
                  )}
                </div>
              )}

              {prov.id === "gmessages" && (gmPairOpen || gmPairSession !== null) && (
                <div className="mt-3 space-y-3 rounded-[10px] border border-border bg-surface-alt p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
                      <Shield className="h-3.5 w-3.5" />
                      <span>
                        Google Messages Account Pairing
                        {gmPairSession ? ` (${gmPairSession.accountId})` : ""}
                      </span>
                      {gmPairSession !== null && (
                        <Badge
                          variant={
                            gmPairSession.status === "linked"
                              ? "ok"
                              : gmPairSession.status === "error"
                                ? "danger"
                                : "info"
                          }
                        >
                          {gmPairSession.status}
                        </Badge>
                      )}
                    </div>
                    {gmPairSession?.status === "pending" ? (
                      <button
                        type="button"
                        disabled={busyKey === "gmessages-pair-cancel"}
                        onClick={() => void handleCancelGMessagesPair()}
                        className="btn btn-sm"
                      >
                        Cancel Pairing
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => {
                          setGmPairSession(null);
                          setGmPairOpen(false);
                        }}
                        className="btn btn-sm"
                      >
                        {gmPairSession ? "Dismiss" : "Close"}
                      </button>
                    )}
                  </div>

                  {gmPairSession === null && (
                    <form
                      onSubmit={(e) => void handleStartGMessagesPair(e)}
                      className="space-y-3 text-xs"
                    >
                      <div className="space-y-1 text-muted-foreground">
                        <p className="m-0">
                          Google Messages uses Google Account + emoji confirmation instead of QR
                          codes.
                        </p>
                        <ol className="my-1 ml-4 list-decimal space-y-1">
                          <li>
                            Open{" "}
                            <a
                              href="https://accounts.google.com/AccountChooser?continue=https://messages.google.com/web/config"
                              target="_blank"
                              rel="noreferrer"
                              className="text-accent-text underline"
                            >
                              messages.google.com/web/config
                            </a>{" "}
                            and sign in with the Google account linked on your phone.
                          </li>
                          <li>
                            In browser DevTools → Network tab, right-click the <code>config</code>{" "}
                            request → <strong>Copy → Copy as cURL</strong> (or paste a JSON/header
                            containing <code>SID</code>, <code>HSID</code>, <code>OSID</code>,{" "}
                            <code>SSID</code>, <code>APISID</code>, and <code>SAPISID</code>).
                          </li>
                          <li>Submit below, then tap the shown emoji on your phone.</li>
                        </ol>
                      </div>

                      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        <label className="space-y-1">
                          <span className="block text-[11px] text-muted-foreground">
                            Account ID (optional)
                          </span>
                          <input
                            type="text"
                            value={gmAccountIdDraft}
                            onChange={(e) => setGmAccountIdDraft(e.target.value)}
                            placeholder="personal"
                            className="input input-sm w-full"
                          />
                        </label>
                        <label className="space-y-1">
                          <span className="block text-[11px] text-muted-foreground">
                            Label (optional)
                          </span>
                          <input
                            type="text"
                            value={gmLabelDraft}
                            onChange={(e) => setGmLabelDraft(e.target.value)}
                            placeholder="Personal Android"
                            className="input input-sm w-full"
                          />
                        </label>
                      </div>

                      <label className="block space-y-1">
                        <span className="block text-[11px] text-muted-foreground">
                          Google Cookies (cURL, Cookie header, or JSON)
                        </span>
                        <textarea
                          rows={3}
                          value={gmCookiesDraft}
                          onChange={(e) => setGmCookiesDraft(e.target.value)}
                          placeholder="Paste copied cURL command or Cookie header..."
                          className="input w-full font-mono text-[11px]"
                        />
                      </label>

                      <div className="flex flex-wrap items-center gap-2">
                        <button
                          type="submit"
                          disabled={busyKey === "gmessages-pair-start"}
                          className="btn btn-sm btn-primary"
                        >
                          {busyKey === "gmessages-pair-start"
                            ? "Requesting Emoji..."
                            : "Start Emoji Pairing"}
                        </button>
                      </div>
                    </form>
                  )}

                  {gmPairSession?.status === "pending" && gmPairSession.emoji && (
                    <div className="flex flex-wrap items-center gap-4">
                      <div className="flex h-20 w-20 items-center justify-center rounded-[10px] border border-border bg-white p-2">
                        {gmPairSession.emojiSvgUrl ? (
                          <img
                            src={gmPairSession.emojiSvgUrl}
                            alt={`Verification emoji ${gmPairSession.emoji}`}
                            className="h-14 w-14"
                          />
                        ) : (
                          <span className="text-4xl">{gmPairSession.emoji}</span>
                        )}
                      </div>
                      <div className="min-w-[220px] flex-1 space-y-1.5 text-xs text-muted-foreground">
                        <div className="text-sm font-semibold text-foreground">
                          Tap emoji <span className="text-xl">{gmPairSession.emoji}</span> on your
                          phone
                        </div>
                        {gmPairSession.email && (
                          <p className="m-0">Account: {gmPairSession.email}</p>
                        )}
                        <p className="m-0">
                          Open Google Messages on your Android device and tap the matching emoji to
                          approve this session.
                        </p>
                      </div>
                    </div>
                  )}

                  {gmPairSession?.status === "linked" && (
                    <div className="text-xs text-foreground">
                      Paired Google Messages
                      {gmPairSession.email ? ` (${gmPairSession.email})` : ""}
                      {gmPairSession.phoneId ? ` · Phone ${gmPairSession.phoneId}` : ""}. SSE stream
                      and MCP tools are activating.
                    </div>
                  )}

                  {gmPairSession?.error && (
                    <div className="space-y-2">
                      <div className="text-xs text-danger-text">{gmPairSession.error}</div>
                      <button
                        type="button"
                        onClick={() => {
                          setGmPairSession(null);
                          setGmPairOpen(true);
                        }}
                        className="btn btn-sm"
                      >
                        Try Again
                      </button>
                    </div>
                  )}
                </div>
              )}

              {prov.supportsOAuth && !prov.oauthConfigured && (
                <div className="mt-3 rounded-[8px] border border-border bg-surface-alt px-3 py-2 text-xs text-muted-foreground">
                  Set{" "}
                  <code>
                    {prov.id === "github"
                      ? "github_client_id / github_client_secret"
                      : "google_client_id / google_client_secret"}
                  </code>{" "}
                  via <code>fleet plugin setup big-boi</code> to enable 1-click browser sign-in.
                </div>
              )}

              {prov.id === "gsuite" && googleExtras && (
                <div className="mt-3 space-y-2.5 rounded-[10px] border border-border bg-surface-alt/50 p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="text-xs font-semibold text-foreground">
                      Google Maps & Flights Controls
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <button
                        type="button"
                        disabled={busyKey === "gsuite-maps-test"}
                        onClick={() => void handleTestMaps()}
                        className="btn btn-sm"
                      >
                        <Shield className="h-3 w-3" />
                        {busyKey === "gsuite-maps-test" ? "Testing Maps..." : "Test Maps"}
                      </button>
                      <button
                        type="button"
                        disabled={busyKey === "gsuite-flights-install"}
                        onClick={() => void handleInstallFlights()}
                        className="btn btn-sm"
                      >
                        <Terminal className="h-3 w-3" />
                        {busyKey === "gsuite-flights-install"
                          ? "Installing fli-mcp..."
                          : "Install / Update fli-mcp"}
                      </button>
                    </div>
                  </div>
                  <form
                    onSubmit={(ev) => void handleSaveMapsKey(ev)}
                    className="flex flex-wrap items-center gap-2"
                  >
                    <input
                      type="password"
                      placeholder={
                        googleExtras.mapsStudioOverride
                          ? "Encrypted Studio Maps key active (enter new key to replace)"
                          : "Optional Studio override for Google Maps API key"
                      }
                      value={mapsKeyDraft}
                      onChange={(e) => setMapsKeyDraft(e.target.value)}
                      className="min-w-[260px] flex-1 rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                    />
                    <button
                      type="submit"
                      disabled={busyKey === "gsuite-maps-save"}
                      className="btn btn-sm btn-primary"
                    >
                      {busyKey === "gsuite-maps-save" ? "Saving..." : "Save Maps Key"}
                    </button>
                    {googleExtras.mapsStudioOverride && (
                      <button
                        type="button"
                        disabled={busyKey === "gsuite-maps-clear"}
                        onClick={() => void handleClearMapsKey()}
                        className="btn btn-sm"
                      >
                        {busyKey === "gsuite-maps-clear" ? "Clearing..." : "Clear Override"}
                      </button>
                    )}
                  </form>
                </div>
              )}

              {prov.id === "doordash" && ddPendingAuth !== null && (
                <form
                  onSubmit={(ev) => void handleFinishDoorDashSignIn(ev)}
                  className="mt-3 space-y-3 rounded-[10px] border border-border bg-surface-alt p-3"
                >
                  <div className="text-xs font-semibold text-foreground">
                    DoorDash CLI Sign-In ({ddPendingAuth.accountId})
                  </div>
                  <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                    <span>
                      1. Sign in with DoorDash in a new tab, then copy the final redirect URL.
                    </span>
                    <a
                      href={ddPendingAuth.authorizeUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="btn btn-sm btn-primary"
                    >
                      <ExternalLink className="h-3.5 w-3.5" />
                      Open DoorDash Sign-In
                    </a>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <input
                      type="url"
                      required
                      placeholder="2. Paste redirect callback URL here (https://... or doordash://...)"
                      value={ddCallbackUrl}
                      onChange={(e) => setDdCallbackUrl(e.target.value)}
                      className="min-w-[260px] flex-1 rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                    />
                    <button
                      type="submit"
                      disabled={busyKey === "dd-auth-finish"}
                      className="btn btn-sm btn-primary"
                    >
                      {busyKey === "dd-auth-finish" ? "Completing..." : "Complete Sign-In"}
                    </button>
                    <button
                      type="button"
                      onClick={() => setDdPendingAuth(null)}
                      className="btn btn-sm"
                    >
                      Cancel
                    </button>
                  </div>
                </form>
              )}

              {isAdding && (
                <form
                  onSubmit={(ev) => void handleAddSubmit(ev, prov.id)}
                  className="mt-3 space-y-3 rounded-[10px] border border-border bg-surface-alt p-3"
                >
                  <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                    <label className="space-y-1 text-xs">
                      <span className="font-medium text-foreground">Account ID *</span>
                      <input
                        type="text"
                        required
                        placeholder="personal or work"
                        value={draft.id}
                        onChange={(e) => setDraft({ ...draft, id: e.target.value })}
                        className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                      />
                    </label>
                    <label className="space-y-1 text-xs">
                      <span className="font-medium text-foreground">Label</span>
                      <input
                        type="text"
                        placeholder="Personal Account"
                        value={draft.label}
                        onChange={(e) => setDraft({ ...draft, label: e.target.value })}
                        className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                      />
                    </label>

                    {prov.id === "gsuite" && (
                      <label className="space-y-1 text-xs">
                        <span className="font-medium text-foreground">Email</span>
                        <input
                          type="email"
                          placeholder="dat@gmail.com"
                          value={draft.email}
                          onChange={(e) => setDraft({ ...draft, email: e.target.value })}
                          className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                        />
                      </label>
                    )}

                    {prov.id === "github" && (
                      <label className="space-y-1 text-xs">
                        <span className="font-medium text-foreground">GitHub Username</span>
                        <input
                          type="text"
                          placeholder="octocat"
                          value={draft.username}
                          onChange={(e) => setDraft({ ...draft, username: e.target.value })}
                          className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                        />
                      </label>
                    )}

                    {prov.id === "signal" && (
                      <>
                        <label className="space-y-1 text-xs">
                          <span className="font-medium text-foreground">
                            Signal Phone Number (E.164)
                          </span>
                          <input
                            type="text"
                            placeholder="+14155551234"
                            value={draft.username}
                            onChange={(e) => setDraft({ ...draft, username: e.target.value })}
                            className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                          />
                        </label>
                        <label className="space-y-1 text-xs">
                          <span className="font-medium text-foreground">
                            External JSON-RPC URL (optional)
                          </span>
                          <input
                            type="url"
                            placeholder="http://127.0.0.1:8080"
                            value={draft.rpcUrl}
                            onChange={(e) => setDraft({ ...draft, rpcUrl: e.target.value })}
                            className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                          />
                        </label>
                      </>
                    )}

                    {prov.id === "imessage" && (
                      <>
                        <label className="space-y-1 text-xs">
                          <span className="font-medium text-foreground">
                            chat.db Path (optional)
                          </span>
                          <input
                            type="text"
                            placeholder="~/Library/Messages/chat.db"
                            value={draft.dbPath}
                            onChange={(e) => setDraft({ ...draft, dbPath: e.target.value })}
                            className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                          />
                        </label>
                        <label className="inline-flex items-center gap-2 self-end pb-1.5 text-xs text-foreground">
                          <input
                            type="checkbox"
                            checked={draft.ignoreSelf}
                            onChange={(e) => setDraft({ ...draft, ignoreSelf: e.target.checked })}
                          />
                          Ignore self-sent messages in SSE stream
                        </label>
                      </>
                    )}

                    {(prov.id === "github" || prov.id === "doordash") && (
                      <label className="space-y-1 text-xs">
                        <span className="font-medium text-foreground">
                          {prov.id === "github"
                            ? "Personal Access Token (optional with OAuth)"
                            : "API / Session Token"}
                        </span>
                        <input
                          type="password"
                          placeholder="Stored encrypted on disk"
                          value={draft.apiKey}
                          onChange={(e) => setDraft({ ...draft, apiKey: e.target.value })}
                          className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                        />
                      </label>
                    )}

                    {prov.id === "github" && (
                      <label className="space-y-1 text-xs">
                        <span className="font-medium text-foreground">
                          Webhook Secret (optional)
                        </span>
                        <input
                          type="password"
                          placeholder="HMAC-SHA256 webhook secret"
                          value={draft.webhookSecret}
                          onChange={(e) => setDraft({ ...draft, webhookSecret: e.target.value })}
                          className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                        />
                      </label>
                    )}

                    {prov.id === "doordash" && (
                      <label className="space-y-1 text-xs">
                        <span className="font-medium text-foreground">API Base URL (optional)</span>
                        <input
                          type="url"
                          placeholder="https://api.doordash.com"
                          value={draft.apiBaseUrl}
                          onChange={(e) => setDraft({ ...draft, apiBaseUrl: e.target.value })}
                          className="w-full rounded-[8px] border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                        />
                      </label>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <label className="inline-flex items-center gap-2 text-xs text-foreground">
                      <input
                        type="checkbox"
                        checked={draft.setDefault}
                        onChange={(e) => setDraft({ ...draft, setDefault: e.target.checked })}
                      />
                      Set as default {prov.name} account
                    </label>

                    <div className="flex flex-wrap items-center gap-2">
                      {prov.supportsOAuth && prov.oauthConfigured && draft.id.trim().length > 0 && (
                        <a
                          href={providerOAuthStartUrl(prov.id, draft.id, draft.label)}
                          className="btn btn-sm btn-primary"
                        >
                          {providerOAuthSaveConnectLabel(prov.id)}
                        </a>
                      )}
                      {prov.id === "doordash" && cli?.cliFound && draft.id.trim().length > 0 && (
                        <button
                          type="button"
                          onClick={() =>
                            void handleStartDoorDashSignIn(draft.id.trim(), draft.label.trim())
                          }
                          className="btn btn-sm"
                        >
                          Sign in via dd-cli
                        </button>
                      )}
                      <button
                        type="submit"
                        disabled={busyKey === `add:${prov.id}`}
                        className="btn btn-sm btn-primary"
                      >
                        {busyKey === `add:${prov.id}` ? "Saving..." : "Save Account"}
                      </button>
                    </div>
                  </div>
                </form>
              )}

              <div className="mt-3 space-y-2">
                {prov.accounts.length === 0 ? (
                  <div className="rounded-[8px] border border-dashed border-border px-3 py-3 text-xs text-muted-foreground">
                    No {prov.name} accounts connected yet. Use{" "}
                    {prov.supportsOAuth
                      ? `${providerOAuthConnectLabel(prov.id)} or `
                      : prov.id === "doordash" && cli?.cliFound
                        ? "Sign in to DoorDash, `dd-cli login`, or "
                        : ""}
                    <strong>Add Account</strong> above.
                  </div>
                ) : (
                  prov.accounts.map((acct) => {
                    const delKey = `${acct.provider}:${acct.id}`;
                    const confirmingDelete = confirmDeleteKey === delKey;

                    return (
                      <div
                        key={delKey}
                        className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-border bg-surface-alt/50 px-3 py-2.5"
                      >
                        <div className="min-w-0 space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-mono text-xs font-semibold text-foreground">
                              {acct.label}
                            </span>
                            <span className="font-mono text-[11px] text-muted-foreground">
                              ({acct.id})
                            </span>
                            {acct.default && <Badge variant="info">default</Badge>}
                            <Badge variant={acct.enabled ? "ok" : "neutral"}>
                              {acct.enabled ? "enabled" : "disabled"}
                            </Badge>
                            {acct.connected && <Badge variant="ok">connected</Badge>}
                            {acct.hasToken && <Badge variant="neutral">token</Badge>}
                            {acct.hasWebhookSecret && <Badge variant="neutral">webhook</Badge>}
                            {acct.envManaged && <Badge variant="neutral">auto bridge / env</Badge>}
                          </div>

                          <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
                            {acct.email && <span>Email: {acct.email}</span>}
                            {acct.username && <span>User: @{acct.username}</span>}
                            {acct.lastSyncAt && <span>Last sync: {acct.lastSyncAt}</span>}
                          </div>

                          {acct.lastError && (
                            <div className="text-[11px] text-danger-text">{acct.lastError}</div>
                          )}
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          {prov.supportsOAuth && prov.oauthConfigured && !acct.envManaged && (
                            <a
                              href={providerOAuthStartUrl(prov.id, acct.id, acct.label)}
                              className="btn btn-sm"
                            >
                              {acct.connected ? "Reconnect" : "Authorize"}
                            </a>
                          )}
                          <button
                            type="button"
                            disabled={busyKey === `test:${prov.id}:${acct.id}`}
                            onClick={() => void handleTestAccount(prov.id, acct.id)}
                            className="btn btn-sm"
                          >
                            <Shield className="h-3 w-3" />
                            {busyKey === `test:${prov.id}:${acct.id}` ? "Testing..." : "Test"}
                          </button>

                          {!acct.envManaged && (
                            <>
                              {!acct.default && (
                                <button
                                  type="button"
                                  disabled={busyKey === `default:${delKey}`}
                                  onClick={() => void handleSetDefault(acct)}
                                  className="btn btn-sm"
                                >
                                  <Check className="h-3 w-3" />
                                  Set Default
                                </button>
                              )}
                              <button
                                type="button"
                                disabled={busyKey === `toggle:${delKey}`}
                                onClick={() => void handleToggleEnabled(acct)}
                                className="btn btn-sm"
                              >
                                {acct.enabled ? "Disable" : "Enable"}
                              </button>
                              <button
                                type="button"
                                disabled={busyKey === `del:${delKey}`}
                                onClick={() => void handleDeleteAccount(acct)}
                                className="btn btn-sm btn-danger"
                              >
                                <Trash2 className="h-3 w-3" />
                                {confirmingDelete ? "Confirm Remove" : "Remove"}
                              </button>
                            </>
                          )}
                        </div>
                      </div>
                    );
                  })
                )}
              </div>
            </section>
          );
        })}
      </div>

      {platformProviders.length > 0 && (
        <section className="rounded-[12px] border border-border bg-surface p-4 shadow-card">
          <h2 className="m-0 text-sm font-bold text-foreground">
            Built-In Big Boi Platform Connectors
          </h2>
          <p className="mt-1 mb-3 text-xs text-muted-foreground">
            Existing Big Boi content and social connectors grouped alongside domain accounts.
          </p>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            {platformProviders.map((plat) => (
              <div
                key={plat.id}
                className="flex flex-col justify-between gap-2 rounded-[10px] border border-border bg-surface-alt/40 p-3"
              >
                <div className="space-y-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-foreground">{plat.name}</span>
                    {plat.eventSource && <Badge variant="neutral">{plat.eventSource}</Badge>}
                  </div>
                  <p className="m-0 text-[11px] text-muted-foreground">{plat.description}</p>
                  <div className="font-mono text-[11px] text-foreground">{plat.statusSummary}</div>
                </div>
                {plat.studioTab && (
                  <button
                    type="button"
                    onClick={() =>
                      props.onNavigateTab(plat.studioTab === "vault" ? "vault" : "events")
                    }
                    className="btn btn-sm self-start"
                  >
                    Open {plat.studioTab === "vault" ? "Vault Settings" : "Event Stream"}
                  </button>
                )}
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
