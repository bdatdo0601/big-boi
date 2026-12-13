import { escapeHtml, queryHtml, safeHttpUrl } from "./dom.js";
import { uiIconSvg } from "./icons.js";
import {
  type JsonRecord,
  getOwnField,
  isJsonRecord,
  isString,
  isUnknownJsonArray,
  isUnknownJsonRecord,
  readNonEmptyString,
  readOptionalString,
  readRequiredString,
  readStringArrayWithDefault,
  readStringWithDefault,
} from "./validate.js";

const PENDING_SHARES_KEY = "bigboi:pendingShares";

export interface PendingShareItem {
  readonly id: string;
  readonly url?: string | undefined;
  readonly title?: string | undefined;
  readonly note?: string | undefined;
  readonly tags: readonly string[];
  readonly visibility: "private" | "public";
  readonly createdAt: string;
}

interface SaveRefResponse {
  readonly reference: {
    readonly id: string;
    readonly title: string;
    readonly tags: readonly string[];
    readonly visibility: string;
  };
}

let activeShareController: AbortController | null = null;

export function parsePendingShareItem(record: JsonRecord): PendingShareItem | null {
  const id = readNonEmptyString(record, "id");
  const createdAt = readNonEmptyString(record, "createdAt");

  if (id === null || createdAt === null) {
    return null;
  }

  const url = readOptionalString(record, "url");
  const title = readOptionalString(record, "title");
  const note = readOptionalString(record, "note");
  const tags = readStringArrayWithDefault(record, "tags");
  const rawVisibility = getOwnField(record, "visibility");

  if (!url.ok || !title.ok || !note.ok || !tags.ok) {
    return null;
  }

  let visibility: "private" | "public" = "private";

  if (rawVisibility !== undefined) {
    if (!isString(rawVisibility) || (rawVisibility !== "private" && rawVisibility !== "public")) {
      return null;
    }

    visibility = rawVisibility;
  }

  return {
    id,
    url: url.value,
    title: title.value,
    note: note.value,
    tags: tags.value,
    visibility,
    createdAt,
  };
}

function parseSaveRefResponse(record: JsonRecord): SaveRefResponse | null {
  const rawRef = getOwnField(record, "reference");

  if (!isJsonRecord(rawRef)) {
    return null;
  }

  const id = readRequiredString(rawRef, "id");
  const title = readRequiredString(rawRef, "title");
  const tags = readStringArrayWithDefault(rawRef, "tags");
  const visibility = readStringWithDefault(rawRef, "visibility", "private");

  if (id === null || title === null || !tags.ok || !visibility.ok) {
    return null;
  }

  return {
    reference: {
      id,
      title,
      tags: tags.value,
      visibility: visibility.value,
    },
  };
}

export interface ExtractedShareFields {
  readonly url: string;
  readonly title: string;
  readonly text: string;
}

export function extractShareFields(params: URLSearchParams): ExtractedShareFields {
  let url = (params.get("url") ?? "").trim();
  const title = (params.get("title") ?? "").trim();
  let text = (params.get("text") ?? "").trim();

  if (url.length === 0 && text.length > 0) {
    const match = /https?:\/\/[^\s<>"]+/.exec(text);

    if (match !== null) {
      const candidate = match[0].replace(/[.,;:!?)]+$/, "");

      if (candidate.length > 0) {
        url = candidate;
        text = `${text.slice(0, match.index)} ${text.slice(match.index + match[0].length)}`
          .replace(/\s+/g, " ")
          .trim();
      }
    }
  }

  return { url, title, text };
}

export function readPendingShares(): PendingShareItem[] {
  try {
    const raw = window.localStorage.getItem(PENDING_SHARES_KEY);

    if (raw === null || raw.length === 0) {
      return [];
    }

    const parsedJson: unknown = JSON.parse(raw);

    if (!isUnknownJsonArray(parsedJson)) {
      return [];
    }

    const items: PendingShareItem[] = [];

    for (const entry of parsedJson) {
      if (!isJsonRecord(entry)) {
        return [];
      }

      const parsed = parsePendingShareItem(entry);

      if (parsed === null) {
        return [];
      }

      items.push(parsed);
    }

    return items;
  } catch {
    return [];
  }
}

function writePendingShares(items: readonly PendingShareItem[]): void {
  try {
    if (items.length === 0) {
      window.localStorage.removeItem(PENDING_SHARES_KEY);
    } else {
      window.localStorage.setItem(PENDING_SHARES_KEY, JSON.stringify(items));
    }
  } catch {
    // Ignore storage error.
  }
}

export function enqueuePendingShare(input: {
  readonly url?: string | undefined;
  readonly title?: string | undefined;
  readonly note?: string | undefined;
  readonly tags: readonly string[];
  readonly visibility: "private" | "public";
}): PendingShareItem {
  const existing = readPendingShares();

  const item: PendingShareItem = {
    id: `pending-${String(Date.now())}-${Math.random().toString(36).slice(2, 8)}`,
    url: input.url,
    title: input.title,
    note: input.note,
    tags: [...input.tags],
    visibility: input.visibility,
    createdAt: new Date().toISOString(),
  };

  writePendingShares([item, ...existing]);

  return item;
}

export function removePendingShare(id: string): void {
  const next = readPendingShares().filter((item) => item.id !== id);
  writePendingShares(next);
}

type PostShareResult =
  | { readonly ok: true; readonly title: string; readonly tags: readonly string[] }
  | {
      readonly ok: false;
      readonly reason: "unauthorized" | "network" | "error";
      readonly status?: number;
    };

async function postReferenceToStudio(
  studioUrl: string,
  payload: {
    readonly url?: string | undefined;
    readonly title?: string | undefined;
    readonly note?: string | undefined;
    readonly tags: readonly string[];
    readonly visibility: "private" | "public";
    readonly source: string;
  },
): Promise<PostShareResult> {
  const safeStudio = safeHttpUrl(studioUrl);

  if (safeStudio === null) {
    return { ok: false, reason: "error", status: 400 };
  }

  const endpoint = `${safeStudio.replace(/\/+$/, "")}/api/references`;

  try {
    const res = await fetch(endpoint, {
      method: "POST",
      mode: "cors",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(payload),
    });

    if (res.status === 401 || res.status === 403) {
      return { ok: false, reason: "unauthorized", status: res.status };
    }

    if (!res.ok) {
      return { ok: false, reason: "error", status: res.status };
    }

    const decoded: unknown = await res.json();
    const parsed = isUnknownJsonRecord(decoded) ? parseSaveRefResponse(decoded) : null;

    if (parsed === null) {
      return { ok: true, title: payload.title ?? payload.url ?? "Saved Note", tags: payload.tags };
    }

    return {
      ok: true,
      title: parsed.reference.title,
      tags: parsed.reference.tags,
    };
  } catch {
    return { ok: false, reason: "network" };
  }
}

let activeFlushPromise: Promise<{
  readonly synced: number;
  readonly remaining: number;
  readonly unauthorized: boolean;
}> | null = null;

export function flushPendingShares(studioUrl: string): Promise<{
  readonly synced: number;
  readonly remaining: number;
  readonly unauthorized: boolean;
}> {
  if (activeFlushPromise !== null) {
    return activeFlushPromise;
  }

  activeFlushPromise = (async () => {
    const items = readPendingShares();

    if (items.length === 0) {
      return { synced: 0, remaining: 0, unauthorized: false };
    }

    let synced = 0;
    let unauthorized = false;

    for (const item of items) {
      const res = await postReferenceToStudio(studioUrl, {
        url: item.url,
        title: item.title,
        note: item.note,
        tags: item.tags,
        visibility: item.visibility,
        source: "share-target",
      });

      if (res.ok) {
        removePendingShare(item.id);
        synced += 1;
        continue;
      }

      if (res.reason === "unauthorized") {
        unauthorized = true;
      }

      break;
    }

    return {
      synced,
      remaining: readPendingShares().length,
      unauthorized,
    };
  })().finally(() => {
    activeFlushPromise = null;
  });

  return activeFlushPromise;
}

export function cleanupShareAndComments(): void {
  if (activeShareController !== null) {
    activeShareController.abort();
    activeShareController = null;
  }
}

export function initShareAndComments(): void {
  cleanupShareAndComments();
  const controller = new AbortController();
  activeShareController = controller;
  const { signal } = controller;

  const form = queryHtml("[data-share-form]");

  if (form instanceof HTMLFormElement && form.dataset["wired"] !== "true") {
    form.dataset["wired"] = "true";
    signal.addEventListener(
      "abort",
      () => {
        delete form.dataset["wired"];
      },
      { once: true },
    );
    const rawStudioUrl = form.dataset["studioUrl"] ?? "";
    const studioUrl = safeHttpUrl(rawStudioUrl);
    const rawPingUrl = form.dataset["pingUrl"] ?? "";
    const pingUrl = safeHttpUrl(rawPingUrl);
    const params = new URLSearchParams(window.location.search);
    const extracted = extractShareFields(params);

    const urlInput = form.querySelector('input[name="url"]');
    const titleInput = form.querySelector('input[name="title"]');
    const textInput = form.querySelector('textarea[name="text"]');
    const tagsInput = form.querySelector('input[name="tags"]');
    const visInput = form.querySelector('input[name="visibility"]');
    const submitBtn = form.querySelector('button[type="submit"]');
    const visToggle = queryHtml("[data-vis-toggle]", form);
    const visLabel = queryHtml("[data-vis-label]", form);
    const connBadge = queryHtml("[data-share-conn]", form);
    const statusEl = queryHtml("[data-share-status]", form);
    const loginPrompt = queryHtml("[data-share-login-prompt]", form);
    const outboxWrap = queryHtml("[data-share-outbox]");
    const outboxList = queryHtml("[data-share-outbox-list]");
    const syncNowBtn = queryHtml("[data-share-sync-now]");
    let submitting = false;

    if (urlInput instanceof HTMLInputElement) {
      urlInput.value = extracted.url;
    }

    if (titleInput instanceof HTMLInputElement) {
      titleInput.value = extracted.title;
    }

    if (textInput instanceof HTMLTextAreaElement) {
      textInput.value = extracted.text;
    }

    const setVisibility = (vis: "private" | "public"): void => {
      if (visInput instanceof HTMLInputElement) {
        visInput.value = vis;
      }

      if (visLabel !== null) {
        visLabel.textContent = vis === "public" ? "Public" : "Private";
      }

      if (visToggle !== null) {
        visToggle.setAttribute("aria-pressed", vis === "public" ? "true" : "false");
        visToggle.className =
          vis === "public"
            ? "inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border border-primary bg-primary px-3 py-2 text-xs font-semibold text-primary-foreground transition-colors"
            : "inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border border-border-subtle bg-surface px-3 py-2 text-xs font-semibold text-foreground transition-colors hover:border-primary";
      }
    };

    const setStatus = (msg: string, tone: "ok" | "warn" | "error"): void => {
      if (statusEl === null) {
        return;
      }

      statusEl.textContent = msg;

      const toneCls =
        tone === "ok"
          ? "border-success/40 bg-success/10 text-foreground"
          : tone === "warn"
            ? "border-primary/40 bg-primary/10 text-foreground"
            : "border-destructive/40 bg-destructive/10 text-destructive";

      statusEl.className = `rounded-lg border px-3 py-2 text-xs font-medium ${toneCls}`;
    };

    const renderOutbox = (): void => {
      if (outboxWrap === null || outboxList === null) {
        return;
      }

      const items = readPendingShares();
      outboxWrap.classList.toggle("hidden", items.length === 0);

      if (items.length === 0) {
        outboxList.innerHTML = "";

        return;
      }

      const rows: string[] = [];

      for (const item of items) {
        const label = escapeHtml(item.title ?? item.url ?? item.note ?? "Pending item");

        const meta = escapeHtml(
          `${item.visibility} · ${item.createdAt.slice(0, 16).replace("T", " ")}`,
        );

        rows.push(
          `<div class="flex items-center justify-between gap-2 py-2 text-xs"><div class="min-w-0 flex-1"><p class="truncate font-medium text-foreground">${label}</p><p class="text-[11px] text-muted-foreground">${meta}</p></div><button type="button" data-share-drop-pending="${escapeHtml(item.id)}" aria-label="Remove queued share" class="cursor-pointer rounded px-2 py-1 text-[11px] text-muted-foreground hover:text-destructive">Remove</button></div>`,
        );
      }

      outboxList.innerHTML = rows.join("");
    };

    const updateConnBadge = (online: boolean): void => {
      if (connBadge === null) {
        return;
      }

      connBadge.innerHTML = online
        ? `<span class="h-2 w-2 rounded-full bg-success"></span><span>Connected to Nebula</span>`
        : `<span class="h-2 w-2 rounded-full bg-amber-500"></span><span>Off VPN · Local Outbox</span>`;
    };

    visToggle?.addEventListener(
      "click",
      () => {
        const next =
          visInput instanceof HTMLInputElement && visInput.value === "public"
            ? "private"
            : "public";

        setVisibility(next);
      },
      { signal },
    );

    outboxList?.addEventListener(
      "click",
      (e) => {
        const target = e.target;

        if (!(target instanceof Element)) {
          return;
        }

        const dropBtn = target.closest("[data-share-drop-pending]");

        if (dropBtn instanceof HTMLElement) {
          const id = dropBtn.dataset["shareDropPending"] ?? "";

          if (id.length > 0) {
            removePendingShare(id);
            renderOutbox();
          }
        }
      },
      { signal },
    );

    const runSyncNow = async (): Promise<void> => {
      if (studioUrl === null) {
        setStatus("Studio URL is not configured on this page.", "warn");

        return;
      }

      const res = await flushPendingShares(studioUrl);

      if (signal.aborted) {
        return;
      }

      renderOutbox();

      if (res.unauthorized && loginPrompt !== null) {
        loginPrompt.classList.remove("hidden");
        loginPrompt.classList.add("flex");
      }

      if (res.synced > 0) {
        setStatus(`Synced ${String(res.synced)} queued reference(s) to Lighthouse.`, "ok");
      }
    };

    syncNowBtn?.addEventListener(
      "click",
      () => {
        void runSyncNow();
      },
      { signal },
    );

    renderOutbox();

    if (pingUrl !== null) {
      const probeCtrl = new AbortController();

      const abortProbe = (): void => {
        probeCtrl.abort();
      };

      signal.addEventListener("abort", abortProbe, { once: true });

      const probeTimeoutId = window.setTimeout(abortProbe, 1500);

      fetch(pingUrl, {
        signal: probeCtrl.signal,
        mode: "cors",
        credentials: "omit",
        cache: "no-store",
      })
        .then((res) => {
          if (signal.aborted) {
            return;
          }

          const online = res.ok;
          updateConnBadge(online);

          if (online && readPendingShares().length > 0) {
            void runSyncNow();
          }
        })
        .catch(() => {
          if (!signal.aborted) {
            updateConnBadge(false);
          }
        })
        .finally(() => {
          window.clearTimeout(probeTimeoutId);
          signal.removeEventListener("abort", abortProbe);
        });
    } else {
      updateConnBadge(false);
    }

    form.addEventListener(
      "submit",
      (e) => {
        e.preventDefault();

        if (submitting) {
          return;
        }

        const rawTags = tagsInput instanceof HTMLInputElement ? tagsInput.value : "";
        const tags: string[] = [];

        for (const part of rawTags.split(",")) {
          const trimmed = part.trim();

          if (trimmed.length > 0) {
            tags.push(trimmed);
          }
        }

        const visibility: "private" | "public" =
          visInput instanceof HTMLInputElement && visInput.value === "public"
            ? "public"
            : "private";

        const url =
          urlInput instanceof HTMLInputElement && urlInput.value.trim().length > 0
            ? urlInput.value.trim()
            : undefined;

        const title =
          titleInput instanceof HTMLInputElement && titleInput.value.trim().length > 0
            ? titleInput.value.trim()
            : undefined;

        const note =
          textInput instanceof HTMLTextAreaElement && textInput.value.trim().length > 0
            ? textInput.value.trim()
            : undefined;

        if (url === undefined && note === undefined && title === undefined) {
          setStatus("Enter a URL or note first.", "error");

          return;
        }

        if (studioUrl === null) {
          setStatus("Studio URL is not configured on this site.", "error");

          return;
        }

        submitting = true;

        if (submitBtn instanceof HTMLButtonElement) {
          submitBtn.disabled = true;
        }

        void postReferenceToStudio(studioUrl, {
          url,
          title,
          note,
          tags,
          visibility,
          source: "share-target",
        })
          .then((result) => {
            if (signal.aborted) {
              return;
            }

            if (result.ok) {
              updateConnBadge(true);
              loginPrompt?.classList.add("hidden");

              const tagSuffix =
                result.tags.length > 0 ? ` · ${result.tags.map((t) => `#${t}`).join(" ")}` : "";

              setStatus(`Saved: ${result.title}${tagSuffix}`, "ok");

              if (urlInput instanceof HTMLInputElement) {
                urlInput.value = "";
              }

              if (titleInput instanceof HTMLInputElement) {
                titleInput.value = "";
              }

              if (textInput instanceof HTMLTextAreaElement) {
                textInput.value = "";
              }

              if (tagsInput instanceof HTMLInputElement) {
                tagsInput.value = "";
              }

              setVisibility("private");

              return;
            }

            enqueuePendingShare({ url, title, note, tags, visibility });
            renderOutbox();

            if (result.reason === "unauthorized") {
              updateConnBadge(true);
              loginPrompt?.classList.remove("hidden");
              loginPrompt?.classList.add("flex");
              setStatus("Saved to device outbox — sign in to Studio to sync.", "warn");
            } else if (result.reason === "network") {
              updateConnBadge(false);
              setStatus(
                "Saved on this device — will auto-sync on Nebula (or drop in Discord #references for instant off-VPN save).",
                "warn",
              );
            } else {
              setStatus(
                `Saved to outbox (Studio returned ${String(result.status ?? 500)}).`,
                "error",
              );
            }
          })
          .finally(() => {
            submitting = false;

            if (submitBtn instanceof HTMLButtonElement) {
              submitBtn.disabled = false;
            }
          });
      },
      { signal },
    );
  }

  const copyShareBtn = queryHtml("[data-share-copy]");

  if (copyShareBtn !== null && copyShareBtn.dataset["wired"] !== "true") {
    copyShareBtn.dataset["wired"] = "true";
    signal.addEventListener(
      "abort",
      () => {
        delete copyShareBtn.dataset["wired"];
      },
      { once: true },
    );

    copyShareBtn.addEventListener(
      "click",
      () => {
        const shareUrl = copyShareBtn.dataset["shareUrl"] || window.location.href;

        if (navigator.clipboard === undefined) {
          return;
        }

        void navigator.clipboard.writeText(shareUrl).then(() => {
          if (!copyShareBtn.isConnected || signal.aborted) {
            return;
          }

          const prevHtml = copyShareBtn.innerHTML;
          copyShareBtn.innerHTML = `${uiIconSvg("check", "h-3.5 w-3.5 shrink-0 text-success")}<span class="text-success">Copied</span>`;

          const timerId = window.setTimeout(() => {
            if (copyShareBtn.isConnected && !signal.aborted) {
              copyShareBtn.innerHTML = prevHtml;
            }
          }, 1800);

          signal.addEventListener("abort", () => window.clearTimeout(timerId), { once: true });
        });
      },
      { signal },
    );
  }

  const nativeShareBtn = queryHtml("[data-share-native]");

  if (
    nativeShareBtn !== null &&
    nativeShareBtn.dataset["wired"] !== "true" &&
    navigator.share !== undefined
  ) {
    nativeShareBtn.dataset["wired"] = "true";
    signal.addEventListener(
      "abort",
      () => {
        delete nativeShareBtn.dataset["wired"];
      },
      { once: true },
    );
    nativeShareBtn.classList.remove("hidden");
    nativeShareBtn.classList.add("inline-flex");

    nativeShareBtn.addEventListener(
      "click",
      () => {
        const shareUrl = nativeShareBtn.dataset["shareUrl"] || window.location.href;
        const shareTitle = nativeShareBtn.dataset["shareTitle"] || document.title;

        void navigator.share({ title: shareTitle, url: shareUrl }).catch((err: Error) => {
          console.debug("Native share dismissed", err.message);
        });
      },
      { signal },
    );
  }

  const giscus = queryHtml("[data-giscus-mount]");

  if (giscus !== null && giscus.dataset["wired"] !== "true") {
    giscus.dataset["wired"] = "true";
    const repo = giscus.dataset["repo"] ?? "";
    const repoId = giscus.dataset["repoId"] ?? "";
    const categoryId = giscus.dataset["categoryId"] ?? "";

    if (repo.length === 0 || repoId.length === 0 || categoryId.length === 0) {
      return;
    }

    const script = document.createElement("script");
    script.src = "https://giscus.app/client.js";
    script.async = true;
    script.crossOrigin = "anonymous";
    script.setAttribute("data-repo", repo);
    script.setAttribute("data-repo-id", repoId);
    script.setAttribute("data-category", giscus.dataset["category"] ?? "General");
    script.setAttribute("data-category-id", categoryId);
    script.setAttribute("data-mapping", "specific");
    script.setAttribute("data-term", giscus.dataset["term"] ?? "");
    script.setAttribute("data-reactions-enabled", "1");
    script.setAttribute("data-emit-metadata", "0");
    script.setAttribute("data-theme", "preferred_color_scheme");
    giscus.replaceChildren(script);
  }
}
