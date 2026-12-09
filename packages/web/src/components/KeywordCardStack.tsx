import { ChevronLeft, ChevronRight } from "lucide-react";
import { useState } from "react";

export interface KeywordCardStackProps {
  readonly keywords: readonly string[];
}

export function KeywordCardStack(props: KeywordCardStackProps) {
  const items = props.keywords.length > 0 ? props.keywords : ["Software Engineer", "Builder"];
  const [index, setIndex] = useState(0);

  function goNext(): void {
    setIndex((prev) => (prev + 1) % items.length);
  }

  function goPrev(): void {
    setIndex((prev) => (prev - 1 + items.length) % items.length);
  }

  const currentKeyword = items[index] ?? items[0] ?? "Builder";

  return (
    <div className="mx-auto mt-10 flex w-full max-w-[360px] flex-col items-center">
      <div className="relative h-[144px] w-full">
        <div
          aria-hidden="true"
          className="absolute inset-x-3 top-3 h-[132px] rotate-2 rounded-[24px] border-2 border-border bg-popover/70 shadow-md"
        />
        <div
          aria-hidden="true"
          className="absolute inset-x-1.5 top-1.5 h-[136px] -rotate-1 rounded-[24px] border-2 border-border bg-popover/85 shadow-md"
        />
        <button
          type="button"
          onClick={goNext}
          className="relative z-10 flex h-[140px] w-full cursor-pointer items-center justify-center rounded-[24px] px-5 text-center transition-transform hover:-translate-y-0.5 active:translate-y-0"
          style={{
            backgroundImage:
              "linear-gradient(to bottom, var(--popover-foreground) 0.5px, transparent 0.3px), linear-gradient(var(--popover) 42px, var(--popover-foreground) 0.5px)",
            backgroundSize: "28px 28px, 28px 28px",
            backgroundPosition: "0 0, 0 1px",
            boxShadow: "0 2px 6px rgba(0, 0, 0, 0.35)",
            border: "2.5px solid var(--accent-foreground)",
          }}
        >
          <span
            className="text-3xl font-bold text-input"
            style={{ fontFamily: "'Kalam', cursive" }}
          >
            {currentKeyword}
          </span>
        </button>
      </div>

      <div className="mt-3 flex items-center gap-3 text-xs text-muted-foreground">
        <button
          type="button"
          onClick={goPrev}
          aria-label="Previous note card"
          className="cursor-pointer rounded-full border border-border bg-popover p-1 text-popover-foreground hover:border-primary"
        >
          <ChevronLeft className="h-3.5 w-3.5" />
        </button>
        <span>
          {String(index + 1)} / {String(items.length)} · click card
        </span>
        <button
          type="button"
          onClick={goNext}
          aria-label="Next note card"
          className="cursor-pointer rounded-full border border-border bg-popover p-1 text-popover-foreground hover:border-primary"
        >
          <ChevronRight className="h-3.5 w-3.5" />
        </button>
      </div>
    </div>
  );
}
