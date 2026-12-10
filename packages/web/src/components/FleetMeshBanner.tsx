import { ExternalLink, MessageSquare, ShieldCheck, X } from "lucide-react";
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { z } from "zod";

const MeshPingSchema = z.object({
  ok: z.boolean(),
  mesh: z.boolean().optional(),
  studioUrl: z.string().optional(),
  fleetUrl: z.string().optional(),
});

interface CachedMeshProbe {
  readonly meshDetected: boolean;
  readonly studioUrl: string;
  readonly fleetUrl: string;
}

const probeResultCache = new Map<string, CachedMeshProbe>();
const inflightProbeCache = new Map<string, Promise<CachedMeshProbe | null>>();

function probeMeshOnce(
  pingUrl: string,
  defaultStudioUrl: string,
  defaultFleetUrl: string,
): Promise<CachedMeshProbe | null> {
  const existingResult = probeResultCache.get(pingUrl);

  if (existingResult !== undefined) {
    return Promise.resolve(existingResult);
  }

  const inflight = inflightProbeCache.get(pingUrl);

  if (inflight !== undefined) {
    return inflight;
  }

  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 5000);

  const request = fetch(pingUrl, {
    signal: controller.signal,
    mode: "cors",
    credentials: "omit",
    cache: "no-store",
  })
    .then(async (response): Promise<CachedMeshProbe | null> => {
      if (!response.ok) {
        return null;
      }

      const parsed = MeshPingSchema.safeParse(await response.json());

      if (!parsed.success || !parsed.data.ok) {
        return null;
      }

      const result: CachedMeshProbe = {
        meshDetected: true,
        studioUrl: parsed.data.studioUrl ?? defaultStudioUrl,
        fleetUrl: parsed.data.fleetUrl ?? defaultFleetUrl,
      };

      probeResultCache.set(pingUrl, result);

      return result;
    })
    .catch((error: Error) => {
      console.debug("Nebula mesh probe inactive", error.message);

      return null;
    })
    .finally(() => {
      clearTimeout(timeout);
      inflightProbeCache.delete(pingUrl);
    });

  inflightProbeCache.set(pingUrl, request);

  return request;
}

export interface FleetMeshBannerProps {
  readonly pingUrl?: string;
  readonly defaultFleetUrl?: string;
  readonly defaultStudioUrl?: string;
}

export function FleetMeshBanner(props: FleetMeshBannerProps) {
  const pingUrl = props.pingUrl ?? "https://bigboi.fleet.datbdo.com/api/ping";
  const defaultStudioUrl = props.defaultStudioUrl ?? "https://bigboi.fleet.datbdo.com";
  const defaultFleetUrl = props.defaultFleetUrl ?? "https://fleet.datbdo.com";

  const initialCached = probeResultCache.get(pingUrl);

  const [meshDetected, setMeshDetected] = useState(initialCached?.meshDetected ?? false);
  const [studioUrl, setStudioUrl] = useState(initialCached?.studioUrl ?? defaultStudioUrl);
  const [fleetUrl, setFleetUrl] = useState(initialCached?.fleetUrl ?? defaultFleetUrl);
  const [iframeOpen, setIframeOpen] = useState(false);

  useEffect(() => {
    let active = true;

    void probeMeshOnce(pingUrl, defaultStudioUrl, defaultFleetUrl).then((result) => {
      if (!active || result === null) {
        return;
      }

      setMeshDetected(result.meshDetected);
      setStudioUrl(result.studioUrl);
      setFleetUrl(result.fleetUrl);
    });

    return () => {
      active = false;
    };
  }, [pingUrl, defaultStudioUrl, defaultFleetUrl]);

  useEffect(() => {
    if (!iframeOpen) {
      return;
    }

    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        setIframeOpen(false);
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [iframeOpen]);

  if (!meshDetected) {
    return null;
  }

  const drawer =
    iframeOpen && typeof document !== "undefined"
      ? createPortal(
          <div
            onClick={() => setIframeOpen(false)}
            className="no-print fixed inset-0 z-50 flex items-center justify-end bg-black/60"
          >
            <div
              onClick={(event) => event.stopPropagation()}
              className="flex h-full w-full max-w-lg flex-col border-l border-border bg-background shadow-2xl sm:w-[32rem]"
            >
              <div className="flex items-center justify-between border-b border-border bg-muted px-4 py-3">
                <span className="text-sm font-semibold text-primary">Fleet Assistant</span>
                <div className="flex items-center gap-2">
                  <a
                    href={fleetUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground hover:border-primary"
                  >
                    Open Tab
                    <ExternalLink className="h-3 w-3" />
                  </a>
                  <button
                    type="button"
                    onClick={() => setIframeOpen(false)}
                    className="cursor-pointer rounded p-1 text-muted-foreground hover:bg-popover"
                    aria-label="Close Fleet Assistant"
                  >
                    <X className="h-4 w-4" />
                  </button>
                </div>
              </div>
              <iframe
                title="Fleet Assistant"
                src={fleetUrl}
                allow="clipboard-read; clipboard-write"
                className="flex-1 border-0 bg-card"
              />
            </div>
          </div>,
          document.body,
        )
      : null;

  return (
    <>
      <div className="no-print flex items-center gap-2 rounded-full border border-border bg-popover px-3 py-1 text-xs text-popover-foreground shadow-sm">
        <ShieldCheck className="h-3.5 w-3.5 text-success" />
        <span className="hidden sm:inline">Nebula Connected</span>
        <a href={studioUrl} className="font-semibold text-primary underline hover:opacity-80">
          Studio
        </a>
        <span>·</span>
        <button
          type="button"
          onClick={() => setIframeOpen(true)}
          className="inline-flex cursor-pointer items-center gap-1 font-semibold text-primary underline hover:opacity-80"
        >
          <MessageSquare className="h-3 w-3" />
          Assistant
        </button>
      </div>

      {drawer}
    </>
  );
}
