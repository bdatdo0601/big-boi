import { escapeHtml, queryAllHtml, queryHtml, safeHref, safeHttpUrl, safeMediaUrl } from "./dom.js";
import {
  type JsonRecord,
  type JsonValue,
  getOwnField,
  isJsonArray,
  isJsonRecord,
  isNumber,
  isUnknownJsonRecord,
  readNumberWithDefault,
  readRequiredString,
  readStringWithDefault,
} from "./validate.js";

const SVG_NS = "http://www.w3.org/2000/svg";
const MIN_ZOOM = 0.15;
const MAX_ZOOM = 2.5;
const FIT_MAX_ZOOM = 1.25;

export type CanvasSide = "top" | "right" | "bottom" | "left";

export interface ObsidianCanvasNode {
  readonly id: string;
  readonly type: string;
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
  readonly color: string;
  readonly html: string;
  readonly label: string;
  readonly fileKind: string;
  readonly filePath: string;
  readonly docSlug: string;
  readonly docHref: string;
  readonly subpath: string;
  readonly mediaUrl: string;
  readonly backgroundUrl: string;
  readonly backgroundStyle: string;
  readonly url: string;
  readonly linkDomain: string;
}

export interface ObsidianCanvasEdge {
  readonly id: string;
  readonly fromNode: string;
  readonly fromSide: CanvasSide | "";
  readonly fromEnd: "none" | "arrow";
  readonly toNode: string;
  readonly toSide: CanvasSide | "";
  readonly toEnd: "none" | "arrow";
  readonly color: string;
  readonly label: string;
}

export interface ObsidianCanvasPayload {
  readonly title: string;
  readonly slug: string;
  readonly nodes: readonly ObsidianCanvasNode[];
  readonly edges: readonly ObsidianCanvasEdge[];
}

export interface CanvasBounds {
  readonly minX: number;
  readonly minY: number;
  readonly maxX: number;
  readonly maxY: number;
  readonly width: number;
  readonly height: number;
}

export interface CanvasTransform {
  readonly panX: number;
  readonly panY: number;
  readonly zoom: number;
}

export interface CanvasPoint {
  readonly x: number;
  readonly y: number;
}

export interface CanvasEdgeGeometry {
  readonly pathD: string;
  readonly labelX: number;
  readonly labelY: number;
  readonly fromTip: CanvasPoint;
  readonly fromControl: CanvasPoint;
  readonly toTip: CanvasPoint;
  readonly toControl: CanvasPoint;
}

export interface CanvasColorStyle {
  readonly stroke: string;
  readonly isPreset: boolean;
}

const activeCanvasControllers = new Map<HTMLElement, AbortController>();

function parseCanvasSide(raw: string): CanvasSide | "" {
  switch (raw) {
    case "top":
    case "right":
    case "bottom":
    case "left":
      return raw;
    default:
      return "";
  }
}

function parseCanvasEdgeEnd(raw: string, fallback: "none" | "arrow"): "none" | "arrow" {
  if (raw === "none" || raw === "arrow") {
    return raw;
  }

  return fallback;
}

function parseCanvasNode(value: JsonValue): ObsidianCanvasNode | null {
  if (!isJsonRecord(value)) {
    return null;
  }

  const id = readRequiredString(value, "id");
  const type = readRequiredString(value, "type");
  const rawX = getOwnField(value, "x");
  const rawY = getOwnField(value, "y");

  if (id === null || type === null || !isNumber(rawX) || !isNumber(rawY)) {
    return null;
  }

  const width = readNumberWithDefault(value, "width", 260);
  const height = readNumberWithDefault(value, "height", 140);
  const color = readStringWithDefault(value, "color", "");
  const html = readStringWithDefault(value, "html", "");
  const label = readStringWithDefault(value, "label", "");
  const fileKind = readStringWithDefault(value, "fileKind", "");
  const filePath = readStringWithDefault(value, "filePath", "");
  const docSlug = readStringWithDefault(value, "docSlug", "");
  const docHref = readStringWithDefault(value, "docHref", "");
  const subpath = readStringWithDefault(value, "subpath", "");
  const mediaUrl = readStringWithDefault(value, "mediaUrl", "");
  const backgroundUrl = readStringWithDefault(value, "backgroundUrl", "");
  const backgroundStyle = readStringWithDefault(value, "backgroundStyle", "cover");
  const url = readStringWithDefault(value, "url", "");
  const linkDomain = readStringWithDefault(value, "linkDomain", "");

  if (
    !width.ok ||
    !height.ok ||
    !color.ok ||
    !html.ok ||
    !label.ok ||
    !fileKind.ok ||
    !filePath.ok ||
    !docSlug.ok ||
    !docHref.ok ||
    !subpath.ok ||
    !mediaUrl.ok ||
    !backgroundUrl.ok ||
    !backgroundStyle.ok ||
    !url.ok ||
    !linkDomain.ok
  ) {
    return null;
  }

  return {
    id,
    type,
    x: rawX,
    y: rawY,
    width: width.value,
    height: height.value,
    color: color.value,
    html: html.value,
    label: label.value,
    fileKind: fileKind.value,
    filePath: filePath.value,
    docSlug: docSlug.value,
    docHref: docHref.value,
    subpath: subpath.value,
    mediaUrl: mediaUrl.value,
    backgroundUrl: backgroundUrl.value,
    backgroundStyle: backgroundStyle.value,
    url: url.value,
    linkDomain: linkDomain.value,
  };
}

function parseCanvasEdge(value: JsonValue): ObsidianCanvasEdge | null {
  if (!isJsonRecord(value)) {
    return null;
  }

  const id = readRequiredString(value, "id");
  const fromNode = readRequiredString(value, "fromNode");
  const toNode = readRequiredString(value, "toNode");
  const fromSide = readStringWithDefault(value, "fromSide", "");
  const fromEnd = readStringWithDefault(value, "fromEnd", "none");
  const toSide = readStringWithDefault(value, "toSide", "");
  const toEnd = readStringWithDefault(value, "toEnd", "arrow");
  const color = readStringWithDefault(value, "color", "");
  const label = readStringWithDefault(value, "label", "");

  if (
    id === null ||
    fromNode === null ||
    toNode === null ||
    !fromSide.ok ||
    !fromEnd.ok ||
    !toSide.ok ||
    !toEnd.ok ||
    !color.ok ||
    !label.ok
  ) {
    return null;
  }

  return {
    id,
    fromNode,
    fromSide: parseCanvasSide(fromSide.value),
    fromEnd: parseCanvasEdgeEnd(fromEnd.value, "none"),
    toNode,
    toSide: parseCanvasSide(toSide.value),
    toEnd: parseCanvasEdgeEnd(toEnd.value, "arrow"),
    color: color.value,
    label: label.value,
  };
}

export function parseCanvasPayload(record: JsonRecord): ObsidianCanvasPayload | null {
  const title = readStringWithDefault(record, "title", "");
  const slug = readStringWithDefault(record, "slug", "");
  const rawNodes = getOwnField(record, "nodes");
  const rawEdges = getOwnField(record, "edges");

  if (!title.ok || !slug.ok) {
    return null;
  }

  const nodes: ObsidianCanvasNode[] = [];

  if (rawNodes !== undefined) {
    if (!isJsonArray(rawNodes)) {
      return null;
    }

    for (const item of rawNodes) {
      const node = parseCanvasNode(item);

      if (node === null) {
        return null;
      }

      nodes.push(node);
    }
  }

  const edges: ObsidianCanvasEdge[] = [];

  if (rawEdges !== undefined) {
    if (!isJsonArray(rawEdges)) {
      return null;
    }

    for (const item of rawEdges) {
      const edge = parseCanvasEdge(item);

      if (edge === null) {
        return null;
      }

      edges.push(edge);
    }
  }

  return {
    title: title.value,
    slug: slug.value,
    nodes,
    edges,
  };
}

export function resolveCanvasColor(raw: string): CanvasColorStyle | null {
  const trimmed = raw.trim();

  switch (trimmed) {
    case "1":
      return { stroke: "var(--canvas-c1)", isPreset: true };
    case "2":
      return { stroke: "var(--canvas-c2)", isPreset: true };
    case "3":
      return { stroke: "var(--canvas-c3)", isPreset: true };
    case "4":
      return { stroke: "var(--canvas-c4)", isPreset: true };
    case "5":
      return { stroke: "var(--canvas-c5)", isPreset: true };
    case "6":
      return { stroke: "var(--canvas-c6)", isPreset: true };
    default:
      break;
  }

  if (/^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/.test(trimmed)) {
    return { stroke: trimmed, isPreset: false };
  }

  return null;
}

export function computeCanvasBounds(nodes: readonly ObsidianCanvasNode[]): CanvasBounds | null {
  if (nodes.length === 0) {
    return null;
  }

  let minX = Number.POSITIVE_INFINITY;
  let minY = Number.POSITIVE_INFINITY;
  let maxX = Number.NEGATIVE_INFINITY;
  let maxY = Number.NEGATIVE_INFINITY;

  for (const node of nodes) {
    const w = Math.max(node.width, 40);
    const h = Math.max(node.height, 30);
    const topPad = node.type === "group" && node.label !== "" ? 28 : 0;

    if (node.x < minX) {
      minX = node.x;
    }

    if (node.y - topPad < minY) {
      minY = node.y - topPad;
    }

    if (node.x + w > maxX) {
      maxX = node.x + w;
    }

    if (node.y + h > maxY) {
      maxY = node.y + h;
    }
  }

  return {
    minX,
    minY,
    maxX,
    maxY,
    width: Math.max(maxX - minX, 1),
    height: Math.max(maxY - minY, 1),
  };
}

export function computeFitTransform(
  bounds: CanvasBounds,
  viewportWidth: number,
  viewportHeight: number,
  padding = 36,
): CanvasTransform {
  const safeW = Math.max(viewportWidth - padding * 2, 120);
  const safeH = Math.max(viewportHeight - padding * 2, 120);
  const rawZoom = Math.min(safeW / Math.max(bounds.width, 1), safeH / Math.max(bounds.height, 1));
  const zoom = Math.max(MIN_ZOOM, Math.min(FIT_MAX_ZOOM, rawZoom));
  const panX = (viewportWidth - bounds.width * zoom) / 2 - bounds.minX * zoom;
  const panY = (viewportHeight - bounds.height * zoom) / 2 - bounds.minY * zoom;

  return { panX, panY, zoom };
}

export function resolveAutoEdgeSides(
  fromNode: ObsidianCanvasNode,
  toNode: ObsidianCanvasNode,
): { readonly fromSide: CanvasSide; readonly toSide: CanvasSide } {
  const fromCx = fromNode.x + fromNode.width / 2;
  const fromCy = fromNode.y + fromNode.height / 2;
  const toCx = toNode.x + toNode.width / 2;
  const toCy = toNode.y + toNode.height / 2;
  const dx = toCx - fromCx;
  const dy = toCy - fromCy;

  if (Math.abs(dx) >= Math.abs(dy)) {
    return dx >= 0 ? { fromSide: "right", toSide: "left" } : { fromSide: "left", toSide: "right" };
  }

  return dy >= 0 ? { fromSide: "bottom", toSide: "top" } : { fromSide: "top", toSide: "bottom" };
}

export function resolveEdgeAnchor(node: ObsidianCanvasNode, side: CanvasSide): CanvasPoint {
  switch (side) {
    case "top":
      return { x: node.x + node.width / 2, y: node.y };
    case "right":
      return { x: node.x + node.width, y: node.y + node.height / 2 };
    case "bottom":
      return { x: node.x + node.width / 2, y: node.y + node.height };
    case "left":
      return { x: node.x, y: node.y + node.height / 2 };
  }
}

function offsetSidePoint(pt: CanvasPoint, side: CanvasSide, offset: number): CanvasPoint {
  switch (side) {
    case "top":
      return { x: pt.x, y: pt.y - offset };
    case "right":
      return { x: pt.x + offset, y: pt.y };
    case "bottom":
      return { x: pt.x, y: pt.y + offset };
    case "left":
      return { x: pt.x - offset, y: pt.y };
  }
}

export function computeEdgeBezier(
  fromPt: CanvasPoint,
  fromSide: CanvasSide,
  toPt: CanvasPoint,
  toSide: CanvasSide,
): CanvasEdgeGeometry {
  const dist = Math.hypot(toPt.x - fromPt.x, toPt.y - fromPt.y);
  const offset = Math.max(40, Math.min(160, dist * 0.42));
  const c1 = offsetSidePoint(fromPt, fromSide, offset);
  const c2 = offsetSidePoint(toPt, toSide, offset);
  const pathD = `M ${String(fromPt.x)} ${String(fromPt.y)} C ${String(c1.x)} ${String(c1.y)}, ${String(c2.x)} ${String(c2.y)}, ${String(toPt.x)} ${String(toPt.y)}`;
  const labelX = 0.125 * fromPt.x + 0.375 * c1.x + 0.375 * c2.x + 0.125 * toPt.x;
  const labelY = 0.125 * fromPt.y + 0.375 * c1.y + 0.375 * c2.y + 0.125 * toPt.y;

  return {
    pathD,
    labelX,
    labelY,
    fromTip: fromPt,
    fromControl: c1,
    toTip: toPt,
    toControl: c2,
  };
}

export function computeArrowPolygon(tip: CanvasPoint, fromRef: CanvasPoint, size = 8): string {
  const dx = tip.x - fromRef.x;
  const dy = tip.y - fromRef.y;
  const len = Math.hypot(dx, dy);

  if (len < 0.001) {
    return "";
  }

  const ux = dx / len;
  const uy = dy / len;
  const bx = tip.x - ux * size;
  const by = tip.y - uy * size;
  const halfW = size * 0.45;
  const p1x = bx - uy * halfW;
  const p1y = by + ux * halfW;
  const p2x = bx + uy * halfW;
  const p2y = by - ux * halfW;

  return `${String(tip.x)},${String(tip.y)} ${String(p1x)},${String(p1y)} ${String(p2x)},${String(p2y)}`;
}

function buildGroupNodeElement(node: ObsidianCanvasNode): HTMLElement {
  const el = document.createElement("div");
  el.className = "obsidian-canvas-node-group";
  el.dataset["canvasNodeId"] = node.id;
  el.style.left = `${String(node.x)}px`;
  el.style.top = `${String(node.y)}px`;
  el.style.width = `${String(node.width)}px`;
  el.style.height = `${String(node.height)}px`;

  const colorStyle = resolveCanvasColor(node.color);

  if (colorStyle !== null) {
    el.style.setProperty("--node-accent", colorStyle.stroke);
  }

  const bgUrl = safeMediaUrl(node.backgroundUrl);

  if (bgUrl !== null) {
    el.style.backgroundImage = `url("${bgUrl.replaceAll('"', '\\"')}")`;
    el.style.backgroundPosition = "center";

    if (node.backgroundStyle === "repeat") {
      el.style.backgroundRepeat = "repeat";
      el.style.backgroundSize = "auto";
    } else if (node.backgroundStyle === "ratio") {
      el.style.backgroundRepeat = "no-repeat";
      el.style.backgroundSize = "contain";
    } else {
      el.style.backgroundRepeat = "no-repeat";
      el.style.backgroundSize = "cover";
    }
  }

  if (node.label !== "") {
    const labelEl = document.createElement("div");
    labelEl.className = "obsidian-canvas-group-label";
    labelEl.textContent = node.label;
    el.appendChild(labelEl);
  }

  return el;
}

function buildContentNodeElement(node: ObsidianCanvasNode): HTMLElement {
  const el = document.createElement("article");
  el.className = "obsidian-canvas-node";
  el.dataset["canvasNodeId"] = node.id;
  el.dataset["canvasNodeType"] = node.type;
  el.style.left = `${String(node.x)}px`;
  el.style.top = `${String(node.y)}px`;
  el.style.width = `${String(node.width)}px`;
  el.style.height = `${String(node.height)}px`;

  const colorStyle = resolveCanvasColor(node.color);

  if (colorStyle !== null) {
    el.style.setProperty("--node-accent", colorStyle.stroke);
    el.dataset["nodeColored"] = "true";
  }

  if (node.type === "text") {
    const body = document.createElement("div");
    body.className = "obsidian-canvas-node-body prose-content obsidian-canvas-prose";
    body.innerHTML = node.html;
    el.appendChild(body);

    return el;
  }

  if (node.type === "file") {
    if (node.fileKind === "image") {
      const safeSrc = safeMediaUrl(node.mediaUrl);

      if (safeSrc !== null) {
        const img = document.createElement("img");
        img.src = safeSrc;
        img.alt = node.label;
        img.loading = "lazy";
        img.className = "obsidian-canvas-media";
        el.appendChild(img);

        return el;
      }
    }

    if (node.fileKind === "video") {
      const safeSrc = safeMediaUrl(node.mediaUrl);

      if (safeSrc !== null) {
        const video = document.createElement("video");
        video.src = safeSrc;
        video.controls = true;
        video.preload = "metadata";
        video.className = "obsidian-canvas-media";
        el.appendChild(video);

        return el;
      }
    }

    if (node.fileKind === "doc" || node.fileKind === "canvas") {
      const header = document.createElement("header");
      header.className = "obsidian-canvas-node-header";

      const titleWrap = document.createElement("div");
      titleWrap.className = "flex min-w-0 items-center gap-1.5";

      const titleSpan = document.createElement("span");
      titleSpan.className = "truncate font-semibold text-foreground";
      titleSpan.textContent = node.label;
      titleWrap.appendChild(titleSpan);

      if (node.fileKind === "canvas") {
        const badge = document.createElement("span");
        badge.className = "badge badge-info shrink-0 px-1.5 py-0 text-[9px]";
        badge.textContent = "canvas";
        titleWrap.appendChild(badge);
      } else if (node.subpath !== "") {
        const subpathBadge = document.createElement("span");
        subpathBadge.className = "badge badge-neutral shrink-0 px-1.5 py-0 text-[9px]";
        subpathBadge.textContent = node.subpath;
        titleWrap.appendChild(subpathBadge);
      }

      header.appendChild(titleWrap);

      const href = safeHref(node.docHref);

      if (href !== null) {
        const link = document.createElement("a");
        link.href = href;

        if (node.docSlug !== "") {
          link.dataset["docLinkSlug"] = node.docSlug;
        }

        link.className = "shrink-0 font-semibold text-primary hover:underline";
        link.textContent = node.fileKind === "canvas" ? "Open canvas ↗" : "Open ↗";
        header.appendChild(link);
      }

      el.appendChild(header);

      const body = document.createElement("div");
      body.className = "obsidian-canvas-node-body prose-content obsidian-canvas-prose";
      body.innerHTML = node.html;
      el.appendChild(body);

      return el;
    }

    const missing = document.createElement("div");
    missing.className = "obsidian-canvas-node-body flex items-center justify-center text-center";
    missing.innerHTML = `<p class="text-xs text-muted-foreground">Unlinked note: <strong>${escapeHtml(node.label || "Unknown")}</strong></p>`;
    el.appendChild(missing);

    return el;
  }

  if (node.type === "link") {
    const safeUrl = safeHttpUrl(node.url);

    if (safeUrl !== null) {
      const anchor = document.createElement("a");
      anchor.href = safeUrl;
      anchor.target = "_blank";
      anchor.rel = "noopener noreferrer";
      anchor.className = "obsidian-canvas-link-card";

      const top = document.createElement("div");
      top.className = "flex items-center justify-between gap-2";

      const domainBadge = document.createElement("span");
      domainBadge.className = "badge badge-neutral font-mono text-[10px]";
      domainBadge.textContent = node.linkDomain !== "" ? node.linkDomain : "external link";
      top.appendChild(domainBadge);

      const extMark = document.createElement("span");
      extMark.className = "text-xs font-semibold text-primary";
      extMark.textContent = "↗";
      top.appendChild(extMark);

      const urlEl = document.createElement("p");
      urlEl.className = "truncate font-mono text-xs text-muted-foreground";
      urlEl.textContent = safeUrl;

      anchor.appendChild(top);
      anchor.appendChild(urlEl);
      el.appendChild(anchor);

      return el;
    }
  }

  const fallback = document.createElement("div");
  fallback.className = "obsidian-canvas-node-body text-xs text-muted-foreground";
  fallback.textContent = node.label !== "" ? node.label : node.type;
  el.appendChild(fallback);

  return el;
}

function renderStageContent(stage: HTMLElement, payload: ObsidianCanvasPayload): void {
  stage.replaceChildren();
  const nodesById = new Map<string, ObsidianCanvasNode>();

  for (const node of payload.nodes) {
    nodesById.set(node.id, node);

    if (node.type === "group") {
      stage.appendChild(buildGroupNodeElement(node));
    }
  }

  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("class", "obsidian-canvas-edge-layer");
  svg.setAttribute("aria-hidden", "true");
  stage.appendChild(svg);

  const labelEls: HTMLElement[] = [];

  for (const edge of payload.edges) {
    const fromNode = nodesById.get(edge.fromNode);
    const toNode = nodesById.get(edge.toNode);

    if (fromNode === undefined || toNode === undefined) {
      continue;
    }

    const autoSides = resolveAutoEdgeSides(fromNode, toNode);
    const fromSide = edge.fromSide !== "" ? edge.fromSide : autoSides.fromSide;
    const toSide = edge.toSide !== "" ? edge.toSide : autoSides.toSide;
    const fromPt = resolveEdgeAnchor(fromNode, fromSide);
    const toPt = resolveEdgeAnchor(toNode, toSide);
    const geom = computeEdgeBezier(fromPt, fromSide, toPt, toSide);
    const colorStyle = resolveCanvasColor(edge.color);
    const stroke = colorStyle !== null ? colorStyle.stroke : "var(--border-strong)";

    const path = document.createElementNS(SVG_NS, "path");
    path.setAttribute("d", geom.pathD);
    path.setAttribute("fill", "none");
    path.setAttribute("stroke", stroke);
    path.setAttribute("stroke-width", "2");
    path.setAttribute("stroke-linecap", "round");
    svg.appendChild(path);

    if (edge.toEnd === "arrow") {
      const pts = computeArrowPolygon(geom.toTip, geom.toControl);

      if (pts !== "") {
        const arrow = document.createElementNS(SVG_NS, "polygon");
        arrow.setAttribute("points", pts);
        arrow.setAttribute("fill", stroke);
        svg.appendChild(arrow);
      }
    }

    if (edge.fromEnd === "arrow") {
      const pts = computeArrowPolygon(geom.fromTip, geom.fromControl);

      if (pts !== "") {
        const arrow = document.createElementNS(SVG_NS, "polygon");
        arrow.setAttribute("points", pts);
        arrow.setAttribute("fill", stroke);
        svg.appendChild(arrow);
      }
    }

    if (edge.label !== "") {
      const labelEl = document.createElement("div");
      labelEl.className = "obsidian-canvas-edge-label";
      labelEl.style.left = `${String(geom.labelX)}px`;
      labelEl.style.top = `${String(geom.labelY)}px`;
      labelEl.textContent = edge.label;
      labelEls.push(labelEl);
    }
  }

  for (const node of payload.nodes) {
    if (node.type !== "group") {
      stage.appendChild(buildContentNodeElement(node));
    }
  }

  for (const labelEl of labelEls) {
    stage.appendChild(labelEl);
  }
}

function isPanBlockedTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) {
    return false;
  }

  if (target.closest("a, button, input, textarea, select, video, audio, summary") !== null) {
    return true;
  }

  const body = target.closest(".obsidian-canvas-node-body");

  if (body instanceof HTMLElement && body.scrollHeight > body.clientHeight + 2) {
    return true;
  }

  return false;
}

function findScrollableBody(target: EventTarget | null): HTMLElement | null {
  if (!(target instanceof Element)) {
    return null;
  }

  const body = target.closest(".obsidian-canvas-node-body");

  if (body instanceof HTMLElement && body.scrollHeight > body.clientHeight + 2) {
    return body;
  }

  return null;
}

function wireCanvasCard(card: HTMLElement): void {
  if (activeCanvasControllers.has(card)) {
    return;
  }

  const viewport = queryHtml("[data-canvas-viewport]", card);
  const stage = queryHtml("[data-canvas-stage]", card);
  const dataEl = card.querySelector("[data-obsidian-canvas-data]");

  if (viewport === null || stage === null || dataEl === null) {
    return;
  }

  let parsedPayload: ObsidianCanvasPayload | null = null;

  try {
    const rawUnknown: unknown = JSON.parse(dataEl.textContent ?? "");

    if (isUnknownJsonRecord(rawUnknown)) {
      parsedPayload = parseCanvasPayload(rawUnknown);
    }
  } catch {
    parsedPayload = null;
  }

  if (parsedPayload === null) {
    return;
  }

  const controller = new AbortController();
  activeCanvasControllers.set(card, controller);
  const { signal } = controller;

  const fallbackEl = queryHtml("[data-canvas-fallback]", card);

  if (fallbackEl !== null) {
    fallbackEl.classList.add("hidden");
  }

  renderStageContent(stage, parsedPayload);

  const zoomLabelBtn = queryHtml("[data-canvas-zoom-label]", card);
  const zoomButtons = queryAllHtml("[data-canvas-zoom]", card);
  const fitBtn = queryHtml("[data-canvas-fit]", card);
  const fullscreenBtn = queryHtml("[data-canvas-fullscreen]", card);

  const bounds = computeCanvasBounds(parsedPayload.nodes);
  let panX = 0;
  let panY = 0;
  let zoom = 1;
  let userMoved = false;
  let isFullscreen = false;

  const applyTransform = (): void => {
    stage.style.transform = `translate3d(${String(panX)}px, ${String(panY)}px, 0) scale(${String(zoom)})`;

    const gridStep = Math.max(8, 24 * zoom);
    viewport.style.backgroundSize = `${String(gridStep)}px ${String(gridStep)}px`;
    viewport.style.backgroundPosition = `${String(panX)}px ${String(panY)}px`;

    if (zoomLabelBtn !== null) {
      zoomLabelBtn.textContent = `${String(Math.round(zoom * 100))}%`;
    }
  };

  const fitView = (): void => {
    const rect = viewport.getBoundingClientRect();
    const vw = rect.width > 0 ? rect.width : 640;
    const vh = rect.height > 0 ? rect.height : 420;

    if (bounds === null) {
      panX = vw / 2;
      panY = vh / 2;
      zoom = 1;
      applyTransform();

      return;
    }

    const fit = computeFitTransform(bounds, vw, vh);
    panX = fit.panX;
    panY = fit.panY;
    zoom = fit.zoom;
    applyTransform();
  };

  const zoomAroundPoint = (nextZoom: number, vx: number, vy: number): void => {
    const clamped = Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, nextZoom));
    const ratio = clamped / zoom;
    panX = vx - (vx - panX) * ratio;
    panY = vy - (vy - panY) * ratio;
    zoom = clamped;
    userMoved = true;
    applyTransform();
  };

  const resetZoomCentered = (): void => {
    const rect = viewport.getBoundingClientRect();
    const vw = rect.width > 0 ? rect.width : 640;
    const vh = rect.height > 0 ? rect.height : 420;

    if (bounds === null) {
      zoom = 1;
      panX = vw / 2;
      panY = vh / 2;
    } else {
      zoom = 1;
      panX = vw / 2 - (bounds.minX + bounds.width / 2);
      panY = vh / 2 - (bounds.minY + bounds.height / 2);
    }

    userMoved = true;
    applyTransform();
  };

  fitView();

  const resizeObserver = new ResizeObserver(() => {
    if (!signal.aborted && !userMoved) {
      fitView();
    }
  });

  resizeObserver.observe(viewport);
  signal.addEventListener("abort", () => {
    resizeObserver.disconnect();
  });

  const activePointers = new Map<number, CanvasPoint>();
  let isPanning = false;
  let lastX = 0;
  let lastY = 0;
  let lastPinchDist = 0;

  viewport.addEventListener(
    "pointerdown",
    (ev) => {
      if (ev.pointerType === "mouse" && ev.button !== 0) {
        return;
      }

      if (activePointers.size === 0 && isPanBlockedTarget(ev.target)) {
        return;
      }

      activePointers.set(ev.pointerId, { x: ev.clientX, y: ev.clientY });

      if (activePointers.size === 1) {
        isPanning = true;
        lastX = ev.clientX;
        lastY = ev.clientY;
        viewport.classList.add("is-panning");
        viewport.setPointerCapture(ev.pointerId);
      } else if (activePointers.size === 2) {
        isPanning = false;
        viewport.classList.remove("is-panning");
        const pts = [...activePointers.values()];
        const a = pts[0];
        const b = pts[1];

        if (a !== undefined && b !== undefined) {
          lastPinchDist = Math.hypot(b.x - a.x, b.y - a.y);
        }
      }
    },
    { signal },
  );

  viewport.addEventListener(
    "pointermove",
    (ev) => {
      if (!activePointers.has(ev.pointerId)) {
        return;
      }

      activePointers.set(ev.pointerId, { x: ev.clientX, y: ev.clientY });

      if (activePointers.size === 2) {
        const pts = [...activePointers.values()];
        const a = pts[0];
        const b = pts[1];

        if (a !== undefined && b !== undefined && lastPinchDist > 0) {
          const dist = Math.hypot(b.x - a.x, b.y - a.y);
          const rect = viewport.getBoundingClientRect();
          const midX = (a.x + b.x) / 2 - rect.left;
          const midY = (a.y + b.y) / 2 - rect.top;
          zoomAroundPoint(zoom * (dist / lastPinchDist), midX, midY);
          lastPinchDist = dist;
        }

        return;
      }

      if (!isPanning) {
        return;
      }

      const dx = ev.clientX - lastX;
      const dy = ev.clientY - lastY;
      lastX = ev.clientX;
      lastY = ev.clientY;

      if (Math.abs(dx) > 0 || Math.abs(dy) > 0) {
        panX += dx;
        panY += dy;
        userMoved = true;
        applyTransform();
      }
    },
    { signal },
  );

  const releasePointer = (ev: PointerEvent): void => {
    activePointers.delete(ev.pointerId);

    if (activePointers.size < 2) {
      lastPinchDist = 0;
    }

    if (activePointers.size === 0) {
      isPanning = false;
      viewport.classList.remove("is-panning");
    }
  };

  viewport.addEventListener("pointerup", releasePointer, { signal });
  viewport.addEventListener("pointercancel", releasePointer, { signal });

  viewport.addEventListener(
    "wheel",
    (ev) => {
      const wantsZoom = ev.ctrlKey || ev.metaKey;

      if (!wantsZoom && !isFullscreen) {
        return;
      }

      if (!wantsZoom && isFullscreen) {
        const body = findScrollableBody(ev.target);

        if (body !== null) {
          return;
        }
      }

      ev.preventDefault();
      const rect = viewport.getBoundingClientRect();
      const vx = ev.clientX - rect.left;
      const vy = ev.clientY - rect.top;
      const factor = ev.deltaY < 0 ? 1.12 : 0.89;
      zoomAroundPoint(zoom * factor, vx, vy);
    },
    { signal, passive: false },
  );

  for (const btn of zoomButtons) {
    btn.addEventListener(
      "click",
      () => {
        const action = btn.dataset["canvasZoom"] ?? "";

        if (action === "reset") {
          resetZoomCentered();

          return;
        }

        const rect = viewport.getBoundingClientRect();
        const cx = rect.width > 0 ? rect.width / 2 : 320;
        const cy = rect.height > 0 ? rect.height / 2 : 210;
        const factor = action === "in" ? 1.25 : 0.8;
        zoomAroundPoint(zoom * factor, cx, cy);
      },
      { signal },
    );
  }

  if (fitBtn !== null) {
    fitBtn.addEventListener(
      "click",
      () => {
        userMoved = false;
        fitView();
      },
      { signal },
    );
  }

  const setFullscreen = (next: boolean): void => {
    isFullscreen = next;
    card.classList.toggle("is-fullscreen", next);
    document.body.classList.toggle("overflow-hidden", next);

    if (fullscreenBtn !== null) {
      fullscreenBtn.setAttribute("aria-pressed", next ? "true" : "false");
      fullscreenBtn.textContent = next ? "Exit Fullscreen" : "Fullscreen";
    }

    if (!userMoved) {
      fitView();
    }
  };

  signal.addEventListener("abort", () => {
    if (isFullscreen) {
      document.body.classList.remove("overflow-hidden");
    }
  });

  if (fullscreenBtn !== null) {
    fullscreenBtn.addEventListener(
      "click",
      () => {
        setFullscreen(!isFullscreen);
      },
      { signal },
    );
  }

  document.addEventListener(
    "keydown",
    (ev) => {
      if (ev.key === "Escape" && isFullscreen) {
        ev.preventDefault();
        setFullscreen(false);
      }
    },
    { signal },
  );
}

export function cleanupCanvasIslands(): void {
  for (const controller of activeCanvasControllers.values()) {
    controller.abort();
  }

  activeCanvasControllers.clear();
}

export function initCanvasIslands(root: ParentNode = document): void {
  for (const [card, controller] of activeCanvasControllers.entries()) {
    if (!card.isConnected) {
      controller.abort();
      activeCanvasControllers.delete(card);
    }
  }

  const cards = queryAllHtml("[data-obsidian-canvas]", root);

  for (const card of cards) {
    wireCanvasCard(card);
  }
}
