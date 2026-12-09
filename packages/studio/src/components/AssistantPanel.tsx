import { ExternalLink, MessageSquare, X } from "lucide-react";

export interface AssistantPanelProps {
  readonly open: boolean;
  readonly fleetUrl: string;
  readonly onClose: () => void;
}

export function AssistantPanel(props: AssistantPanelProps) {
  if (!props.open) {
    return null;
  }

  return (
    <aside className="fixed inset-y-0 right-0 z-40 flex w-full max-w-lg flex-col border-l border-slate-800 bg-slate-950 shadow-2xl sm:w-[32rem]">
      <header className="flex items-center justify-between border-b border-slate-800 px-4 py-3">
        <div className="flex items-center gap-2 text-sm font-semibold text-slate-100">
          <MessageSquare className="h-4 w-4 text-emerald-400" />
          <span>Fleet Always-On Assistant</span>
        </div>
        <div className="flex items-center gap-2">
          <a
            href={props.fleetUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 rounded border border-slate-700 px-2 py-1 text-xs text-slate-300 hover:bg-slate-800"
          >
            <span>Open</span>
            <ExternalLink className="h-3 w-3" />
          </a>
          <button
            type="button"
            onClick={props.onClose}
            className="rounded p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-100"
            aria-label="Close Fleet Assistant panel"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </header>
      <iframe
        title="Fleet Assistant"
        src={props.fleetUrl}
        allow="clipboard-read; clipboard-write"
        className="h-full w-full flex-1 border-0 bg-slate-900"
      />
    </aside>
  );
}
