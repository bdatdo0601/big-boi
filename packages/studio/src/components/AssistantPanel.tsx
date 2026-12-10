import { ExternalLink, MessageSquare, X } from "lucide-react";
import { useCallback, useEffect, useRef } from "react";
import { z } from "zod";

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
  readonly onClose: () => void;
}

const EmbedReadySchema = z.object({
  type: z.literal("fleet:embed-ready"),
});

function isAllowedFleetOrigin(origin: string, fleetUrl: string): boolean {
  try {
    const parsed = new URL(origin);
    const fleetOrigin = new URL(fleetUrl).origin;

    if (origin === fleetOrigin) {
      return true;
    }

    if (parsed.protocol === "https:") {
      return parsed.hostname === "datbdo.com" || parsed.hostname.endsWith(".datbdo.com");
    }

    if (parsed.protocol === "http:") {
      return parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1";
    }
  } catch {
    return false;
  }

  return false;
}

export function AssistantPanel(props: AssistantPanelProps) {
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const widgetUrl = `${props.fleetUrl.replace(/\/+$/, "")}/assistant-widget`;

  const postContext = useCallback(() => {
    const frame = iframeRef.current;

    if (!props.open || frame === null || frame.contentWindow === null) {
      return;
    }

    let targetOrigin = "*";

    try {
      targetOrigin = new URL(props.fleetUrl).origin;
    } catch {
      targetOrigin = "*";
    }

    frame.contentWindow.postMessage(
      {
        type: "fleet:embed-context",
        context: props.embedContext,
      },
      targetOrigin,
    );
  }, [props.open, props.fleetUrl, props.embedContext]);

  useEffect(() => {
    postContext();
  }, [postContext]);

  useEffect(() => {
    if (!props.open) {
      return;
    }

    const onMessage = (event: MessageEvent): void => {
      if (!isAllowedFleetOrigin(event.origin, props.fleetUrl)) {
        return;
      }

      const parsed = EmbedReadySchema.safeParse(event.data);

      if (parsed.success) {
        postContext();
      }
    };

    window.addEventListener("message", onMessage);

    return () => {
      window.removeEventListener("message", onMessage);
    };
  }, [props.open, props.fleetUrl, postContext]);

  if (!props.open) {
    return null;
  }

  return (
    <aside className="fixed inset-y-0 right-0 z-40 flex w-full max-w-lg flex-col border-l border-border bg-background shadow-2xl sm:w-[32rem]">
      <header className="flex items-center justify-between border-b border-border bg-muted px-4 py-3">
        <div className="flex items-center gap-2 text-sm font-semibold text-primary">
          <MessageSquare className="h-4 w-4" />
          <span>Fleet Always-On Assistant</span>
        </div>
        <div className="flex items-center gap-2">
          <a
            href={props.fleetUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground hover:border-primary"
          >
            <span>Open</span>
            <ExternalLink className="h-3 w-3" />
          </a>
          <button
            type="button"
            onClick={props.onClose}
            className="rounded p-1 text-muted-foreground hover:bg-popover hover:text-primary"
            aria-label="Close Fleet Assistant panel"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </header>
      <iframe
        ref={iframeRef}
        title="Fleet Assistant"
        src={widgetUrl}
        onLoad={postContext}
        allow="clipboard-read; clipboard-write"
        className="h-full w-full flex-1 border-0 bg-card"
      />
    </aside>
  );
}
