import { ExternalLink, MessageSquare, Send, Square, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { z } from "zod";

import {
  cancelAssistantRun,
  getAssistantMessages,
  listAssistantChannels,
  sendAssistantMessage,
} from "../api/client.js";
import type { AssistantActiveRun, AssistantChannel, AssistantMessage } from "../api/schema.js";
import {
  ASSISTANT_MESSAGE_EVENTS,
  ASSISTANT_RUN_LIFECYCLE_EVENTS,
  ASSISTANT_TERMINAL_EVENTS,
  applyAssistantRunEvent,
  eventMatchesChannel,
  formatActiveRunStatus,
  parseAssistantStreamEvent,
} from "../lib/assistantStream.js";
import { safeHttpUrl } from "../lib/safeUrl.js";

export interface StudioEmbedContext {
  readonly plugin: "big-boi";
  readonly view: string;
  readonly title: string;
  readonly url: string;
  readonly entity_id?: string | undefined;
  readonly summary?: string | undefined;
}

export interface AssistantPanelProps {
  readonly open: boolean;
  readonly fleetUrl: string;
  readonly embedContext: StudioEmbedContext;
  readonly embedded?: boolean | undefined;
  readonly channel?: string | undefined;
  readonly onChannelChange?: ((channel: string) => void) | undefined;
  readonly refreshNonce?: number | undefined;
  readonly onClose: () => void;
}

function buildContextPrefix(ctx: StudioEmbedContext): string {
  const parts = [`plugin=${ctx.plugin}`, `view=${ctx.view}`, `title=${ctx.title}`];

  if (ctx.entity_id !== undefined && ctx.entity_id.length > 0) {
    parts.push(`entity_id=${ctx.entity_id}`);
  }

  return `[Context: ${parts.join(" | ")}]\n\n`;
}

export function AssistantPanel(props: AssistantPanelProps) {
  const { onChannelChange, onClose } = props;
  const [channels, setChannels] = useState<AssistantChannel[]>([]);
  const [localChannel, setLocalChannel] = useState("general");
  const channel = props.channel ?? localChannel;

  const setChannel = useCallback(
    (next: string) => {
      setLocalChannel(next);
      onChannelChange?.(next);
    },
    [onChannelChange],
  );

  const [messages, setMessages] = useState<AssistantMessage[]>([]);
  const [activeRun, setActiveRun] = useState<AssistantActiveRun | null>(null);
  const [draft, setDraft] = useState("");
  const [includeContext, setIncludeContext] = useState(true);
  const [sending, setSending] = useState(false);
  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const scrollEndRef = useRef<HTMLDivElement | null>(null);
  const feedRequestSeqRef = useRef(0);

  const loadFeed = useCallback(async (targetChannel: string) => {
    const seq = ++feedRequestSeqRef.current;
    setLoading(true);

    try {
      const feed = await getAssistantMessages(targetChannel, 50);

      if (seq !== feedRequestSeqRef.current) {
        return;
      }

      const sorted = [...feed.messages].sort((a, b) => a.id - b.id);
      setMessages(sorted);
      setActiveRun(feed.active_run ?? feed.active_runs[0] ?? null);
      setErrorMsg("");
    } catch (error) {
      if (seq === feedRequestSeqRef.current) {
        setErrorMsg(error instanceof Error ? error.message : String(error));
      }
    } finally {
      if (seq === feedRequestSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  const loadChannels = useCallback(async () => {
    try {
      const list = await listAssistantChannels();
      setChannels(list);
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    }
  }, []);

  useEffect(() => {
    if (!props.open) {
      return;
    }

    void loadChannels();
  }, [props.open, loadChannels]);

  useEffect(() => {
    if (!props.open) {
      return;
    }

    setActiveRun(null);
    void loadFeed(channel);

    const source = new EventSource("/api/assistant/stream");
    let refreshTimer: ReturnType<typeof setTimeout> | null = null;
    let hasSeenReady = false;

    const clearPendingRefresh = () => {
      if (refreshTimer !== null) {
        clearTimeout(refreshTimer);
        refreshTimer = null;
      }
    };

    const scheduleFeedRefresh = (immediate: boolean) => {
      if (immediate) {
        clearPendingRefresh();
        void loadFeed(channel);

        return;
      }

      if (refreshTimer !== null) {
        return;
      }

      refreshTimer = setTimeout(() => {
        refreshTimer = null;
        void loadFeed(channel);
      }, 150);
    };

    const readEventPayload = (event: Event) => {
      if (!(event instanceof MessageEvent)) {
        return null;
      }

      const dataStr = z.string().safeParse(event.data);

      if (!dataStr.success) {
        return null;
      }

      return parseAssistantStreamEvent(dataStr.data);
    };

    const handleStreamEvent = (eventType: string, event: Event, refreshFeed: boolean) => {
      const parsed = readEventPayload(event);

      if (!eventMatchesChannel(parsed, channel)) {
        return;
      }

      setActiveRun((prev) => applyAssistantRunEvent(prev, eventType, parsed, channel));

      if (refreshFeed) {
        scheduleFeedRefresh(ASSISTANT_TERMINAL_EVENTS.has(eventType));
      }
    };

    source.addEventListener("ready", () => {
      if (hasSeenReady) {
        scheduleFeedRefresh(true);
        void loadChannels();
      }

      hasSeenReady = true;
    });

    for (const eventType of ASSISTANT_RUN_LIFECYCLE_EVENTS) {
      source.addEventListener(eventType, (event) => {
        handleStreamEvent(eventType, event, true);
      });
    }

    for (const eventType of ASSISTANT_MESSAGE_EVENTS) {
      source.addEventListener(eventType, (event) => {
        handleStreamEvent(eventType, event, true);
      });
    }

    source.addEventListener("run.delta", (event) => {
      handleStreamEvent("run.delta", event, false);
    });

    source.addEventListener("channels_updated", () => {
      void loadChannels();
    });
    source.onerror = () => {
      // Keep polling/refreshing quietly on transient SSE disconnect; HTTP errors surface in loadFeed.
    };

    return () => {
      clearPendingRefresh();
      source.close();
    };
  }, [props.open, channel, props.refreshNonce, loadFeed, loadChannels]);

  const hasActiveRun = activeRun !== null;

  useEffect(() => {
    if (!props.open || !hasActiveRun) {
      return;
    }

    const timer = setInterval(() => {
      void loadFeed(channel);
    }, 3000);

    return () => clearInterval(timer);
  }, [props.open, hasActiveRun, channel, loadFeed]);

  useEffect(() => {
    scrollEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages.length, activeRun]);

  useEffect(() => {
    if (!props.open || props.embedded === true) {
      return;
    }

    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        onClose();
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [props.open, props.embedded, onClose]);

  async function handleSend() {
    const trimmed = draft.trim();

    if (trimmed.length === 0 || sending) {
      return;
    }

    setSending(true);
    setErrorMsg("");

    try {
      const content = includeContext
        ? `${buildContextPrefix(props.embedContext)}${trimmed}`
        : trimmed;

      await sendAssistantMessage({
        channel,
        content,
        clientContext: props.embedContext,
      });
      setDraft("");
      await loadFeed(channel);
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setSending(false);
    }
  }

  async function handleCancel() {
    try {
      await cancelAssistantRun(channel);
      await loadFeed(channel);
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    }
  }

  if (!props.open) {
    return null;
  }

  const safeFleetUrl = safeHttpUrl(props.fleetUrl);

  const containerClass =
    props.embedded === true
      ? "flex h-screen w-full flex-col bg-background text-foreground"
      : "fixed inset-y-0 right-0 z-40 flex w-full max-w-lg flex-col border-l border-border bg-background text-foreground shadow-2xl sm:w-[32rem]";

  return (
    <aside
      role={props.embedded === true ? undefined : "dialog"}
      aria-modal={props.embedded === true ? undefined : true}
      aria-label="Fleet Assistant"
      className={containerClass}
    >
      <header className="flex items-center justify-between gap-2 border-b border-border bg-muted px-4 py-3">
        <div className="flex min-w-0 items-center gap-2 text-sm font-semibold text-primary">
          <MessageSquare className="h-4 w-4 shrink-0" />
          <span className="truncate">Fleet Assistant</span>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <select
            aria-label="Assistant channel"
            value={channel}
            onChange={(e) => setChannel(e.target.value)}
            className="max-w-[9rem] rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
          >
            {channels.length === 0 && <option value="general">#general</option>}
            {channels.map((ch) => (
              <option key={ch.id} value={ch.id}>
                {ch.title || `#${ch.id}`}
              </option>
            ))}
          </select>
          {safeFleetUrl !== null && (
            <a
              href={safeFleetUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground hover:border-primary"
            >
              <span>Open</span>
              <ExternalLink className="h-3 w-3" />
            </a>
          )}
          {props.embedded !== true && (
            <button
              type="button"
              onClick={props.onClose}
              className="rounded p-1 text-muted-foreground hover:bg-popover hover:text-primary"
              aria-label="Close Fleet Assistant panel"
            >
              <X className="h-4 w-4" />
            </button>
          )}
        </div>
      </header>

      <div className="flex items-center justify-between gap-2 border-b border-border bg-popover/60 px-4 py-1.5 text-[11px] text-muted-foreground">
        <span className="truncate" title={props.embedContext.title}>
          View: <strong className="text-foreground">{props.embedContext.title}</strong>
        </span>
        <label className="flex shrink-0 items-center gap-1 text-foreground">
          <input
            type="checkbox"
            checked={includeContext}
            onChange={(e) => setIncludeContext(e.target.checked)}
          />
          Include context
        </label>
      </div>

      {errorMsg.length > 0 && <div className="alert alert-danger mx-4 mt-2">{errorMsg}</div>}

      <div className="flex-1 space-y-3 overflow-y-auto p-4">
        {loading && messages.length === 0 && (
          <p className="text-xs text-muted-foreground">Loading Fleet Assistant history...</p>
        )}
        {!loading && messages.length === 0 && (
          <p className="text-xs text-muted-foreground">
            Ask Fleet Assistant about this page, your portfolio, or resume tailoring.
          </p>
        )}
        {messages.map((msg) => (
          <div
            key={msg.id}
            className={`rounded-lg border px-3 py-2 text-xs ${
              msg.role === "user"
                ? "ml-6 border-primary/40 bg-popover text-popover-foreground"
                : "mr-4 border-border bg-card text-foreground"
            }`}
          >
            <div className="mb-1 flex items-center justify-between text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
              <span>{msg.role === "user" ? "You" : "Fleet Assistant"}</span>
              {msg.model !== undefined && msg.model.length > 0 && <span>{msg.model}</span>}
            </div>
            <p className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">
              {msg.content}
            </p>
          </div>
        ))}
        {activeRun !== null && (
          <div className="flex items-center justify-between rounded-lg border border-border bg-popover px-3 py-2 text-xs text-muted-foreground">
            <span>{formatActiveRunStatus(activeRun)}</span>
            <button
              type="button"
              onClick={() => void handleCancel()}
              className="btn btn-sm btn-danger"
            >
              <Square className="h-3 w-3" />
              Stop
            </button>
          </div>
        )}
        <div ref={scrollEndRef} />
      </div>

      <form
        onSubmit={(e) => {
          e.preventDefault();
          void handleSend();
        }}
        className="flex items-end gap-2 border-t border-border bg-muted/60 p-3"
      >
        <textarea
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              void handleSend();
            }
          }}
          rows={2}
          placeholder={`Message #${channel}...`}
          className="min-w-0 flex-1 resize-none rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
        />
        <button
          type="submit"
          disabled={sending || draft.trim().length === 0}
          className="inline-flex shrink-0 items-center gap-1 rounded bg-primary px-3 py-2 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
        >
          <Send className="h-3.5 w-3.5" />
          Send
        </button>
      </form>
    </aside>
  );
}
