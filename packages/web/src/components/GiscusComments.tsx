import { useEffect, useRef } from "react";

export interface GiscusCommentsProps {
  readonly repo?: string;
  readonly repoId?: string;
  readonly category?: string;
  readonly categoryId?: string;
  readonly term: string;
}

export function GiscusComments(props: GiscusCommentsProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const repo = props.repo ?? "";
  const repoId = props.repoId ?? "";
  const category = props.category ?? "General";
  const categoryId = props.categoryId ?? "";

  useEffect(() => {
    const container = containerRef.current;

    if (container === null || repo.length === 0 || repoId.length === 0 || categoryId.length === 0) {
      return;
    }

    container.replaceChildren();
    const script = document.createElement("script");
    script.src = "https://giscus.app/client.js";
    script.async = true;
    script.crossOrigin = "anonymous";
    script.setAttribute("data-repo", repo);
    script.setAttribute("data-repo-id", repoId);
    script.setAttribute("data-category", category);
    script.setAttribute("data-category-id", categoryId);
    script.setAttribute("data-mapping", "specific");
    script.setAttribute("data-term", props.term);
    script.setAttribute("data-reactions-enabled", "1");
    script.setAttribute("data-emit-metadata", "0");
    script.setAttribute("data-theme", "preferred_color_scheme");
    container.appendChild(script);
  }, [repo, repoId, category, categoryId, props.term]);

  if (repo.length === 0 || repoId.length === 0 || categoryId.length === 0) {
    return (
      <div className="rounded-lg border border-border bg-popover p-4 text-xs text-popover-foreground">
        Giscus comments enabled for this post (configure <code>PUBLIC_GISCUS_REPO</code>,{" "}
        <code>PUBLIC_GISCUS_REPO_ID</code>, and <code>PUBLIC_GISCUS_CATEGORY_ID</code> to connect
        GitHub Discussions).
      </div>
    );
  }

  return <div ref={containerRef} className="mt-8" />;
}
