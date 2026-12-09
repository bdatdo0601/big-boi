import { ExternalLink, MessageSquare, ShieldCheck, X } from "lucide-react";
import { useEffect, useState } from "react";
import { z } from "zod";

const MeshPingSchema = z.object({
  ok: z.boolean(),
  mesh: z.boolean().optional(),
  studioUrl: z.string().optional(),
  fleetUrl: z.string().optional(),
});

export interface FleetMeshBannerProps {
  readonly pingUrl?: string;
  readonly defaultFleetUrl?: string;
  readonly defaultStudioUrl?: string;
}

export function FleetMeshBanner(props: FleetMeshBannerProps) {
  const pingUrl = props.pingUrl ?? "https://bigboi.fleet.datbdo.com/api/ping";
  const [meshDetected, setMeshDetected] = useState(false);

  const [studioUrl, setStudioUrl] = useState(
    props.defaultStudioUrl ?? "https://bigboi.fleet.datbdo.com",
  );

  const [fleetUrl, setFleetUrl] = useState(props.defaultFleetUrl ?? "https://fleet.datbdo.com");
  const [iframeOpen, setIframeOpen] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 1400);

    fetch(pingUrl, { signal: controller.signal, mode: "cors" })
      .then(async (response) => {
        if (!response.ok) {
          return;
        }

        const parsed = MeshPingSchema.safeParse(await response.json());

        if (parsed.success && parsed.data.ok) {
          setMeshDetected(true);

          if (parsed.data.studioUrl !== undefined) {
            setStudioUrl(parsed.data.studioUrl);
          }

          if (parsed.data.fleetUrl !== undefined) {
            setFleetUrl(parsed.data.fleetUrl);
          }
        }
      })
      .catch((error: Error) => {
        console.debug("Nebula mesh probe inactive", error.message);
      })
      .finally(() => {
        clearTimeout(timeout);
      });

    return () => {
      clearTimeout(timeout);
      controller.abort();
    };
  }, [pingUrl]);

  if (!meshDetected) {
    return null;
  }

  return (
    <>
      <div className="no-print flex items-center gap-2 rounded-full border border-emerald-700/60 bg-emerald-950/70 px-3 py-1 text-xs text-emerald-200">
        <ShieldCheck className="h-3.5 w-3.5 text-emerald-400" />
        <span className="hidden sm:inline">Nebula Connected</span>
        <a href={studioUrl} className="font-medium underline hover:text-white">
          Studio
        </a>
        <span>·</span>
        <button
          type="button"
          onClick={() => setIframeOpen(true)}
          className="inline-flex items-center gap-1 font-medium underline hover:text-white"
        >
          <MessageSquare className="h-3 w-3" />
          Assistant
        </button>
      </div>

      {iframeOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-end bg-black/60">
          <div className="flex h-full w-full max-w-lg flex-col border-l border-slate-800 bg-slate-950">
            <div className="flex items-center justify-between border-b border-slate-800 px-4 py-3">
              <span className="text-sm font-semibold text-slate-100">Fleet Assistant</span>
              <div className="flex items-center gap-2">
                <a
                  href={fleetUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1 rounded border border-slate-700 px-2 py-1 text-xs text-slate-300"
                >
                  Open Tab
                  <ExternalLink className="h-3 w-3" />
                </a>
                <button
                  type="button"
                  onClick={() => setIframeOpen(false)}
                  className="rounded p-1 text-slate-400 hover:bg-slate-800"
                  aria-label="Close Fleet Assistant"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
            </div>
            <iframe title="Fleet Assistant" src={fleetUrl} className="flex-1 bg-slate-900" />
          </div>
        </div>
      )}
    </>
  );
}
