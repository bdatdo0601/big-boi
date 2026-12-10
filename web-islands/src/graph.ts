import { queryHtml } from "./dom.js";

export function initGraphIsland(): void {
  const svg = queryHtml("[data-doc-graph]");

  if (svg === null || svg.dataset["wired"] === "true") {
    return;
  }

  svg.dataset["wired"] = "true";
  const nodes = svg.querySelectorAll("[data-graph-node]");
  const edges = svg.querySelectorAll("[data-graph-edge]");

  const highlight = (activeId: string | null): void => {
    for (const edge of edges) {
      if (!(edge instanceof SVGLineElement)) {
        continue;
      }

      const src = edge.dataset["source"] ?? "";
      const dst = edge.dataset["target"] ?? "";
      const hit = activeId !== null && (src === activeId || dst === activeId);
      edge.setAttribute("stroke", hit ? "var(--primary)" : "var(--border)");
      edge.setAttribute("stroke-width", hit ? "2.2" : "1.2");
    }
  };

  for (const node of nodes) {
    if (!(node instanceof SVGGElement)) {
      continue;
    }

    const id = node.dataset["graphNode"] ?? "";
    node.addEventListener("mouseenter", () => highlight(id));
    node.addEventListener("mouseleave", () => highlight(null));
  }
}
