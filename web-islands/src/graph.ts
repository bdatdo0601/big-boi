import { escapeHtml, queryAllHtml, queryHtml, safeHref } from "./dom.js";
import {
  type JsonRecord,
  type JsonValue,
  getOwnField,
  isJsonArray,
  isJsonRecord,
  isUnknownJsonRecord,
  readRequiredString,
  readStringArrayWithDefault,
  readStringWithDefault,
} from "./validate.js";

export interface DocGraphNode {
  readonly id: string;
  readonly slug: string;
  readonly title: string;
  readonly section: string;
  readonly tags: readonly string[];
  readonly updatedAt: string;
}

export interface DocGraphEdge {
  readonly source: string;
  readonly target: string;
}

export interface DocGraphPayload {
  readonly generatedAt: string;
  readonly nodes: readonly DocGraphNode[];
  readonly edges: readonly DocGraphEdge[];
}

function parseDocGraphNode(value: JsonValue): DocGraphNode | null {
  if (!isJsonRecord(value)) {
    return null;
  }

  const id = readRequiredString(value, "id");
  const slug = readRequiredString(value, "slug");
  const title = readRequiredString(value, "title");
  const section = readStringWithDefault(value, "section", "root");
  const tags = readStringArrayWithDefault(value, "tags");
  const updatedAt = readStringWithDefault(value, "updatedAt", "");

  if (id === null || slug === null || title === null || !section.ok || !tags.ok || !updatedAt.ok) {
    return null;
  }

  return {
    id,
    slug,
    title,
    section: section.value,
    tags: tags.value,
    updatedAt: updatedAt.value,
  };
}

function parseDocGraphEdge(value: JsonValue): DocGraphEdge | null {
  if (!isJsonRecord(value)) {
    return null;
  }

  const source = readRequiredString(value, "source");
  const target = readRequiredString(value, "target");

  if (source === null || target === null) {
    return null;
  }

  return { source, target };
}

export function parseDocGraphPayload(record: JsonRecord): DocGraphPayload | null {
  const generatedAt = readStringWithDefault(record, "generatedAt", "");
  const rawNodes = getOwnField(record, "nodes");
  const rawEdges = getOwnField(record, "edges");

  if (!generatedAt.ok) {
    return null;
  }

  const nodes: DocGraphNode[] = [];

  if (rawNodes !== undefined) {
    if (!isJsonArray(rawNodes)) {
      return null;
    }

    for (const item of rawNodes) {
      const node = parseDocGraphNode(item);

      if (node === null) {
        return null;
      }

      nodes.push(node);
    }
  }

  const edges: DocGraphEdge[] = [];

  if (rawEdges !== undefined) {
    if (!isJsonArray(rawEdges)) {
      return null;
    }

    for (const item of rawEdges) {
      const edge = parseDocGraphEdge(item);

      if (edge === null) {
        return null;
      }

      edges.push(edge);
    }
  }

  return {
    generatedAt: generatedAt.value,
    nodes,
    edges,
  };
}

export interface ForceNode {
  readonly id: string;
  readonly slug: string;
  readonly title: string;
  readonly section: string;
  degree: number;
  x: number;
  y: number;
  vx: number;
  vy: number;
  pinned: boolean;
}

interface GraphPalette {
  surface: string;
  border: string;
  accent: string;
  accentText: string;
  ok: string;
  text: string;
  textMuted: string;
  textSoft: string;
}

let activeGraphController: AbortController | null = null;

export function buildNeighborSet(edges: readonly DocGraphEdge[], centerId: string): Set<string> {
  const neighbors = new Set<string>();

  if (centerId === "") {
    return neighbors;
  }

  neighbors.add(centerId);

  for (const edge of edges) {
    if (edge.source === centerId) {
      neighbors.add(edge.target);
    } else if (edge.target === centerId) {
      neighbors.add(edge.source);
    }
  }

  return neighbors;
}

export function filterLocalSubgraph(payload: DocGraphPayload, centerId: string): DocGraphPayload {
  if (centerId === "") {
    return payload;
  }

  const allowed = buildNeighborSet(payload.edges, centerId);
  const nodes: DocGraphNode[] = [];

  for (const node of payload.nodes) {
    if (allowed.has(node.id)) {
      nodes.push(node);
    }
  }

  const edges: DocGraphEdge[] = [];

  for (const edge of payload.edges) {
    if (allowed.has(edge.source) && allowed.has(edge.target)) {
      edges.push(edge);
    }
  }

  return {
    generatedAt: payload.generatedAt,
    nodes,
    edges,
  };
}

export function stepForceSimulation(
  nodes: ForceNode[],
  edges: readonly DocGraphEdge[],
  repulsion = 2800,
  springLength = 105,
  springStrength = 0.045,
  damping = 0.82,
): number {
  const count = nodes.length;

  if (count === 0) {
    return 0;
  }

  const byId = new Map<string, ForceNode>();

  for (const node of nodes) {
    byId.set(node.id, node);
  }

  for (let i = 0; i < count; i += 1) {
    const a = nodes[i];

    if (a === undefined) {
      continue;
    }

    for (let j = i + 1; j < count; j += 1) {
      const b = nodes[j];

      if (b === undefined) {
        continue;
      }

      let dx = b.x - a.x;
      let dy = b.y - a.y;
      let distSq = dx * dx + dy * dy;

      if (distSq < 16) {
        dx = ((i + j) % 2 === 0 ? 1 : -1) * 2;
        dy = (i % 2 === 0 ? 1 : -1) * 2;
        distSq = dx * dx + dy * dy;
      }

      const dist = Math.sqrt(distSq);
      const force = repulsion / distSq;
      const fx = (dx / dist) * force;
      const fy = (dy / dist) * force;

      if (!a.pinned) {
        a.vx -= fx;
        a.vy -= fy;
      }

      if (!b.pinned) {
        b.vx += fx;
        b.vy += fy;
      }
    }
  }

  for (const edge of edges) {
    const src = byId.get(edge.source);
    const dst = byId.get(edge.target);

    if (src === undefined || dst === undefined || src.id === dst.id) {
      continue;
    }

    const dx = dst.x - src.x;
    const dy = dst.y - src.y;
    const dist = Math.max(Math.sqrt(dx * dx + dy * dy), 1);
    const delta = (dist - springLength) * springStrength;
    const fx = (dx / dist) * delta;
    const fy = (dy / dist) * delta;

    if (!src.pinned) {
      src.vx += fx;
      src.vy += fy;
    }

    if (!dst.pinned) {
      dst.vx -= fx;
      dst.vy -= fy;
    }
  }

  let totalEnergy = 0;

  for (const node of nodes) {
    if (node.pinned) {
      node.vx = 0;
      node.vy = 0;
      continue;
    }

    node.vx = (node.vx - node.x * 0.012) * damping;
    node.vy = (node.vy - node.y * 0.012) * damping;

    const maxSpeed = 16;
    const speed = Math.sqrt(node.vx * node.vx + node.vy * node.vy);

    if (speed > maxSpeed) {
      node.vx = (node.vx / speed) * maxSpeed;
      node.vy = (node.vy / speed) * maxSpeed;
    }

    node.x += node.vx;
    node.y += node.vy;
    totalEnergy += node.vx * node.vx + node.vy * node.vy;
  }

  return totalEnergy / count;
}

function readThemePalette(): GraphPalette {
  const styles = getComputedStyle(document.documentElement);

  const pick = (name: string, fallback: string): string => {
    const val = styles.getPropertyValue(name).trim();

    return val !== "" ? val : fallback;
  };

  return {
    surface: pick("--surface", "#fffdf9"),
    border: pick("--border", "#d3c8b8"),
    accent: pick("--accent", "#0e7c95"),
    accentText: pick("--accent-text", "#0b687e"),
    ok: pick("--ok", "#15803d"),
    text: pick("--text", "#172a31"),
    textMuted: pick("--text-muted", "#425a63"),
    textSoft: pick("--text-soft", "#566d75"),
  };
}

function wireStaticSvgFallback(root: ParentNode, signal: AbortSignal): void {
  const svgs = root.querySelectorAll("[data-doc-graph]");

  for (const svg of svgs) {
    if (!(svg instanceof SVGElement) || svg.dataset["wired"] === "true") {
      continue;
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
      node.addEventListener("mouseenter", () => highlight(id), { signal });
      node.addEventListener("mouseleave", () => highlight(null), { signal });
    }
  }
}

function buildForceNodes(payload: DocGraphPayload): ForceNode[] {
  const degrees = new Map<string, number>();

  for (const edge of payload.edges) {
    degrees.set(edge.source, (degrees.get(edge.source) ?? 0) + 1);
    degrees.set(edge.target, (degrees.get(edge.target) ?? 0) + 1);
  }

  const total = Math.max(payload.nodes.length, 1);
  const radius = Math.min(220, 75 + total * 8);
  const out: ForceNode[] = [];

  for (let i = 0; i < payload.nodes.length; i += 1) {
    const raw = payload.nodes[i];

    if (raw === undefined) {
      continue;
    }

    const angle = (2 * Math.PI * i) / total - Math.PI / 2;
    out.push({
      id: raw.id,
      slug: raw.slug,
      title: raw.title,
      section: raw.section,
      degree: degrees.get(raw.id) ?? 0,
      x: total === 1 ? 0 : Math.cos(angle) * radius,
      y: total === 1 ? 0 : Math.sin(angle) * radius,
      vx: 0,
      vy: 0,
      pinned: false,
    });
  }

  return out;
}

function dispatchDocOpen(slug: string): void {
  const event = new CustomEvent("bigboi:doc-open", {
    bubbles: true,
    cancelable: true,
    detail: { slug },
  });

  const shouldNavigate = document.dispatchEvent(event);

  if (shouldNavigate) {
    const target = safeHref(`/docs/${slug}`);

    if (target === null) {
      return;
    }

    const link = document.createElement("a");
    link.href = target;
    link.style.display = "none";
    document.body.appendChild(link);
    link.click();
    link.remove();
  }
}

function wireInteractiveGraphCard(card: HTMLElement, signal: AbortSignal): void {
  const canvasEl = card.querySelector("[data-doc-graph-canvas]");
  const svgEl = card.querySelector("[data-doc-graph]");
  const dataEl = card.querySelector("[data-doc-graph-data]");
  const tooltipEl = queryHtml("[data-doc-graph-tooltip]", card);
  const countEl = queryHtml("[data-graph-count]", card);

  if (!(canvasEl instanceof HTMLCanvasElement) || dataEl === null) {
    wireStaticSvgFallback(card, signal);

    return;
  }

  let ctx: CanvasRenderingContext2D | null = null;

  try {
    ctx = canvasEl.getContext("2d");
  } catch {
    ctx = null;
  }

  if (ctx === null) {
    wireStaticSvgFallback(card, signal);

    return;
  }

  const rawText = dataEl.textContent ?? "";
  let parsedPayload: DocGraphPayload | null = null;

  try {
    const rawUnknown: unknown = JSON.parse(rawText);

    if (isUnknownJsonRecord(rawUnknown)) {
      parsedPayload = parseDocGraphPayload(rawUnknown);
    }
  } catch {
    parsedPayload = null;
  }

  if (parsedPayload === null) {
    wireStaticSvgFallback(card, signal);

    return;
  }

  const fullPayload = parsedPayload;
  const activeDocId = card.dataset["activeDocId"] ?? "";
  let scopeMode = card.dataset["graphMode"] === "local" && activeDocId !== "" ? "local" : "global";

  if (svgEl instanceof SVGElement) {
    svgEl.classList.add("hidden");
  }

  canvasEl.classList.remove("hidden");

  let palette = readThemePalette();
  let viewNodes: ForceNode[] = [];
  let viewEdges: readonly DocGraphEdge[] = [];
  let zoom = 1;
  let panX = 0;
  let panY = 0;
  let width = 640;
  let height = 320;
  let hoveredId: string | null = null;
  let draggedNode: ForceNode | null = null;
  let isPanning = false;
  let lastPointerX = 0;
  let lastPointerY = 0;
  let movedDistance = 0;
  let rafId = 0;
  let settleTicks = 0;

  const stopRaf = (): void => {
    if (rafId !== 0) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
  };

  signal.addEventListener("abort", stopRaf);

  const resizeCanvas = (): void => {
    const rect = canvasEl.getBoundingClientRect();
    const nextWidth = Math.max(Math.round(rect.width), 320);
    const nextHeight = Math.max(Math.round(rect.height), 260);
    const dpr = Math.min(window.devicePixelRatio || 1, 2);

    width = nextWidth;
    height = nextHeight;
    canvasEl.width = Math.round(nextWidth * dpr);
    canvasEl.height = Math.round(nextHeight * dpr);
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  };

  const fitView = (): void => {
    if (viewNodes.length === 0) {
      zoom = 1;
      panX = 0;
      panY = 0;

      return;
    }

    let minX = Number.POSITIVE_INFINITY;
    let maxX = Number.NEGATIVE_INFINITY;
    let minY = Number.POSITIVE_INFINITY;
    let maxY = Number.NEGATIVE_INFINITY;

    for (const node of viewNodes) {
      if (node.x < minX) {
        minX = node.x;
      }

      if (node.x > maxX) {
        maxX = node.x;
      }

      if (node.y < minY) {
        minY = node.y;
      }

      if (node.y > maxY) {
        maxY = node.y;
      }
    }

    const spanX = Math.max(maxX - minX + 140, 180);
    const spanY = Math.max(maxY - minY + 120, 160);
    zoom = Math.max(0.42, Math.min(1.5, Math.min(width / spanX, height / spanY)));
    panX = -((minX + maxX) / 2);
    panY = -((minY + maxY) / 2);
  };

  const rebuildGraph = (): void => {
    const sub =
      scopeMode === "local" && activeDocId !== ""
        ? filterLocalSubgraph(fullPayload, activeDocId)
        : fullPayload;

    viewNodes = buildForceNodes(sub);
    viewEdges = sub.edges;

    for (let i = 0; i < 48; i += 1) {
      stepForceSimulation(viewNodes, viewEdges);
    }

    fitView();
    settleTicks = 0;

    if (countEl !== null) {
      countEl.textContent = `${String(viewNodes.length)} notes · ${String(viewEdges.length)} links`;
    }
  };

  const worldToScreen = (wx: number, wy: number): [number, number] => [
    width / 2 + (wx + panX) * zoom,
    height / 2 + (wy + panY) * zoom,
  ];

  const screenToWorld = (sx: number, sy: number): [number, number] => [
    (sx - width / 2) / zoom - panX,
    (sy - height / 2) / zoom - panY,
  ];

  const findNodeAt = (sx: number, sy: number): ForceNode | null => {
    const [wx, wy] = screenToWorld(sx, sy);

    for (let i = viewNodes.length - 1; i >= 0; i -= 1) {
      const node = viewNodes[i];

      if (node === undefined) {
        continue;
      }

      const r = (5.5 + Math.min(node.degree, 8) * 1.1) / zoom + 6 / zoom;
      const dx = wx - node.x;
      const dy = wy - node.y;

      if (dx * dx + dy * dy <= r * r) {
        return node;
      }
    }

    return null;
  };

  const drawArrowHead = (
    x1: number,
    y1: number,
    x2: number,
    y2: number,
    nodeRadius: number,
  ): void => {
    const dx = x2 - x1;
    const dy = y2 - y1;
    const len = Math.sqrt(dx * dx + dy * dy);

    if (len < nodeRadius + 8) {
      return;
    }

    const ux = dx / len;
    const uy = dy / len;
    const tipX = x2 - ux * (nodeRadius + 3);
    const tipY = y2 - uy * (nodeRadius + 3);
    const size = 5;

    ctx.beginPath();
    ctx.moveTo(tipX, tipY);
    ctx.lineTo(tipX - ux * size - uy * (size * 0.55), tipY - uy * size + ux * (size * 0.55));
    ctx.lineTo(tipX - ux * size + uy * (size * 0.55), tipY - uy * size - ux * (size * 0.55));
    ctx.closePath();
    ctx.fill();
  };

  const draw = (): void => {
    ctx.clearRect(0, 0, width, height);
    const byId = new Map<string, ForceNode>();

    for (const node of viewNodes) {
      byId.set(node.id, node);
    }

    const focusId = hoveredId ?? (activeDocId !== "" ? activeDocId : null);
    const focusNeighbors = focusId !== null ? buildNeighborSet(viewEdges, focusId) : null;

    for (const edge of viewEdges) {
      const src = byId.get(edge.source);
      const dst = byId.get(edge.target);

      if (src === undefined || dst === undefined) {
        continue;
      }

      const [x1, y1] = worldToScreen(src.x, src.y);
      const [x2, y2] = worldToScreen(dst.x, dst.y);

      const isHighlighted =
        focusId !== null && (edge.source === focusId || edge.target === focusId);

      ctx.strokeStyle = isHighlighted ? palette.accent : palette.border;
      ctx.fillStyle = isHighlighted ? palette.accent : palette.border;
      ctx.globalAlpha = focusId !== null && !isHighlighted ? 0.25 : 0.85;
      ctx.lineWidth = isHighlighted ? 2 : 1.1;

      ctx.beginPath();
      ctx.moveTo(x1, y1);
      ctx.lineTo(x2, y2);
      ctx.stroke();

      const dstRadius = 5.5 + Math.min(dst.degree, 8) * 1.1;
      drawArrowHead(x1, y1, x2, y2, dstRadius);
    }

    ctx.globalAlpha = 1;
    ctx.textAlign = "center";
    ctx.textBaseline = "top";

    for (const node of viewNodes) {
      const [sx, sy] = worldToScreen(node.x, node.y);
      const radius = 5.5 + Math.min(node.degree, 8) * 1.1;
      const isActive = node.id === activeDocId;
      const isHovered = node.id === hoveredId;
      const isNeighbor = focusNeighbors !== null && focusNeighbors.has(node.id);
      const dimmed = focusNeighbors !== null && !isNeighbor;

      ctx.globalAlpha = dimmed ? 0.28 : 1;
      ctx.beginPath();
      ctx.arc(sx, sy, radius, 0, Math.PI * 2);

      if (isHovered || isActive) {
        ctx.fillStyle = palette.accent;
      } else if (node.section.startsWith("v2") || node.section === "root") {
        ctx.fillStyle = palette.ok;
      } else {
        ctx.fillStyle = palette.textMuted;
      }

      ctx.fill();
      ctx.lineWidth = isHovered || isActive ? 2.2 : 1.2;
      ctx.strokeStyle = palette.surface;
      ctx.stroke();

      if (zoom >= 0.65 || isHovered || isActive || isNeighbor || node.degree >= 2) {
        const label = node.title.length > 26 ? `${node.title.slice(0, 24)}…` : node.title;
        ctx.font =
          isHovered || isActive
            ? "600 11px ui-sans-serif, system-ui, sans-serif"
            : "500 10px ui-sans-serif, system-ui, sans-serif";
        ctx.fillStyle = isHovered || isActive ? palette.accentText : palette.text;
        ctx.fillText(label, sx, sy + radius + 4);
      }
    }

    ctx.globalAlpha = 1;
  };

  const updateTooltip = (node: ForceNode | null): void => {
    if (tooltipEl === null) {
      return;
    }

    if (node === null) {
      tooltipEl.classList.add("hidden");

      return;
    }

    tooltipEl.innerHTML = `<div class="font-semibold text-foreground">${escapeHtml(node.title)}</div><div class="font-mono text-[10px] text-muted-foreground">${escapeHtml(node.section)} · ${String(node.degree)} links</div>`;
    tooltipEl.classList.remove("hidden");
  };

  const scheduleTick = (): void => {
    if (rafId !== 0 || signal.aborted) {
      return;
    }

    const tick = (): void => {
      rafId = 0;

      if (signal.aborted) {
        return;
      }

      const energy = stepForceSimulation(viewNodes, viewEdges);
      draw();
      settleTicks += 1;

      if ((energy > 0.025 && settleTicks < 220) || draggedNode !== null) {
        rafId = requestAnimationFrame(tick);
      }
    };

    rafId = requestAnimationFrame(tick);
  };

  resizeCanvas();
  rebuildGraph();
  draw();
  scheduleTick();

  const scopeButtons = queryAllHtml("[data-graph-scope]", card);

  for (const btn of scopeButtons) {
    btn.addEventListener(
      "click",
      () => {
        const nextScope = btn.dataset["graphScope"] === "local" ? "local" : "global";

        if (nextScope === scopeMode) {
          return;
        }

        scopeMode = nextScope;
        card.dataset["graphMode"] = scopeMode;

        for (const candidate of scopeButtons) {
          const isCurrent = (candidate.dataset["graphScope"] ?? "") === scopeMode;
          candidate.setAttribute("aria-pressed", isCurrent ? "true" : "false");
          candidate.className = isCurrent
            ? "cursor-pointer rounded-md bg-card px-2 py-0.5 text-[11px] font-semibold text-foreground shadow-sm"
            : "cursor-pointer rounded-md px-2 py-0.5 text-[11px] font-semibold text-muted-foreground hover:text-foreground";
        }

        rebuildGraph();
        draw();
        scheduleTick();
      },
      { signal },
    );
  }

  for (const zoomBtn of queryAllHtml("[data-graph-zoom]", card)) {
    zoomBtn.addEventListener(
      "click",
      () => {
        const action = zoomBtn.dataset["graphZoom"] ?? "";

        if (action === "in") {
          zoom = Math.min(3, zoom * 1.22);
        } else if (action === "out") {
          zoom = Math.max(0.32, zoom / 1.22);
        } else if (action === "reset") {
          fitView();
        }

        draw();
      },
      { signal },
    );
  }

  canvasEl.addEventListener(
    "pointerdown",
    (ev) => {
      const rect = canvasEl.getBoundingClientRect();
      const sx = ev.clientX - rect.left;
      const sy = ev.clientY - rect.top;

      lastPointerX = sx;
      lastPointerY = sy;
      movedDistance = 0;

      const hit = findNodeAt(sx, sy);

      if (hit !== null) {
        draggedNode = hit;
        hit.pinned = true;
        canvasEl.style.cursor = "grabbing";
        scheduleTick();
      } else {
        isPanning = true;
        canvasEl.style.cursor = "grabbing";
      }
    },
    { signal },
  );

  window.addEventListener(
    "pointermove",
    (ev) => {
      const rect = canvasEl.getBoundingClientRect();
      const sx = ev.clientX - rect.left;
      const sy = ev.clientY - rect.top;

      if (draggedNode !== null) {
        movedDistance += Math.hypot(sx - lastPointerX, sy - lastPointerY);
        const [wx, wy] = screenToWorld(sx, sy);
        draggedNode.x = wx;
        draggedNode.y = wy;
        lastPointerX = sx;
        lastPointerY = sy;
        settleTicks = 0;
        draw();

        return;
      }

      if (isPanning) {
        const dx = sx - lastPointerX;
        const dy = sy - lastPointerY;
        movedDistance += Math.hypot(dx, dy);
        panX += dx / zoom;
        panY += dy / zoom;
        lastPointerX = sx;
        lastPointerY = sy;
        draw();

        return;
      }

      if (sx >= 0 && sx <= rect.width && sy >= 0 && sy <= rect.height) {
        const hit = findNodeAt(sx, sy);
        const nextHover = hit === null ? null : hit.id;

        if (nextHover !== hoveredId) {
          hoveredId = nextHover;
          canvasEl.style.cursor = hit !== null ? "pointer" : "grab";
          updateTooltip(hit);
          draw();
        }
      }
    },
    { signal },
  );

  window.addEventListener(
    "pointerup",
    () => {
      if (draggedNode !== null) {
        const clickedNode = movedDistance < 5 ? draggedNode : null;
        draggedNode.pinned = false;
        draggedNode = null;
        canvasEl.style.cursor = "grab";
        scheduleTick();

        if (clickedNode !== null) {
          dispatchDocOpen(clickedNode.slug);
        }

        return;
      }

      if (isPanning) {
        isPanning = false;
        canvasEl.style.cursor = "grab";
      }
    },
    { signal },
  );

  canvasEl.addEventListener(
    "mouseleave",
    () => {
      if (hoveredId !== null) {
        hoveredId = null;
        updateTooltip(null);
        draw();
      }
    },
    { signal },
  );

  canvasEl.addEventListener(
    "wheel",
    (ev) => {
      ev.preventDefault();
      const rect = canvasEl.getBoundingClientRect();
      const sx = ev.clientX - rect.left;
      const sy = ev.clientY - rect.top;
      const [beforeX, beforeY] = screenToWorld(sx, sy);
      const factor = ev.deltaY < 0 ? 1.12 : 0.89;
      zoom = Math.max(0.32, Math.min(3, zoom * factor));
      const [afterX, afterY] = screenToWorld(sx, sy);
      panX += afterX - beforeX;
      panY += afterY - beforeY;
      draw();
    },
    { passive: false, signal },
  );

  window.addEventListener(
    "resize",
    () => {
      resizeCanvas();
      draw();
    },
    { signal },
  );

  const observer = new MutationObserver(() => {
    palette = readThemePalette();
    draw();
  });

  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["class"],
  });
  signal.addEventListener("abort", () => observer.disconnect());

  card.addEventListener(
    "bigboi:graph-refit",
    () => {
      resizeCanvas();
      fitView();
      draw();
      scheduleTick();
    },
    { signal },
  );
}

export function cleanupGraphIsland(): void {
  if (activeGraphController !== null) {
    activeGraphController.abort();
    activeGraphController = null;
  }
}

export function initGraphIsland(): void {
  cleanupGraphIsland();
  const controller = new AbortController();
  activeGraphController = controller;

  const cards = queryAllHtml("[data-doc-graph-card]");

  if (cards.length === 0) {
    wireStaticSvgFallback(document, controller.signal);

    return;
  }

  for (const card of cards) {
    wireInteractiveGraphCard(card, controller.signal);
  }
}
