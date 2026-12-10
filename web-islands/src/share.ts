import { queryHtml } from "./dom.js";
import { uiIconSvg } from "./icons.js";

const TOKEN_STORAGE_KEY = "bigboi_ingest_device_token";

export function initShareAndComments(): void {
  const form = queryHtml("[data-share-form]");

  if (form instanceof HTMLFormElement && form.dataset["wired"] !== "true") {
    form.dataset["wired"] = "true";
    const params = new URLSearchParams(window.location.search);
    const urlInput = form.querySelector('input[name="url"]');
    const titleInput = form.querySelector('input[name="title"]');
    const textInput = form.querySelector('textarea[name="text"]');
    const tagsInput = form.querySelector('input[name="tags"]');
    const visSelect = form.querySelector('select[name="visibility"]');
    const tokenInput = form.querySelector('input[name="deviceToken"]');
    const statusEl = queryHtml("[data-share-status]", form);

    if (urlInput instanceof HTMLInputElement) {
      urlInput.value = params.get("url") ?? "";
    }

    if (titleInput instanceof HTMLInputElement) {
      titleInput.value = params.get("title") ?? "";
    }

    if (textInput instanceof HTMLTextAreaElement) {
      textInput.value = params.get("text") ?? "";
    }

    if (tokenInput instanceof HTMLInputElement) {
      try {
        tokenInput.value = window.localStorage.getItem(TOKEN_STORAGE_KEY) ?? "";
      } catch {
        // Ignore storage error.
      }
    }

    form.addEventListener("submit", (e) => {
      e.preventDefault();

      const token = tokenInput instanceof HTMLInputElement ? tokenInput.value.trim() : "";

      if (token.length > 0) {
        try {
          window.localStorage.setItem(TOKEN_STORAGE_KEY, token);
        } catch {
          // Ignore storage error.
        }
      }

      const rawTags = tagsInput instanceof HTMLInputElement ? tagsInput.value : "";
      const tags: string[] = [];

      for (const part of rawTags.split(",")) {
        const trimmed = part.trim();

        if (trimmed.length > 0) {
          tags.push(trimmed);
        }
      }

      const body = {
        url:
          urlInput instanceof HTMLInputElement && urlInput.value.trim().length > 0
            ? urlInput.value.trim()
            : undefined,
        title:
          titleInput instanceof HTMLInputElement && titleInput.value.trim().length > 0
            ? titleInput.value.trim()
            : undefined,
        text:
          textInput instanceof HTMLTextAreaElement && textInput.value.trim().length > 0
            ? textInput.value.trim()
            : undefined,
        tags,
        visibility:
          visSelect instanceof HTMLSelectElement && visSelect.value === "public"
            ? "public"
            : "private",
        sharedAt: new Date().toISOString(),
      };

      fetch("/api/ingest/share", {
        method: "POST",
        headers: {
          "content-type": "application/json",
          authorization: `Bearer ${token}`,
        },
        body: JSON.stringify(body),
      })
        .then((res) => {
          if (statusEl !== null) {
            statusEl.textContent = res.ok
              ? "Queued for Lighthouse processing!"
              : `Share failed (${String(res.status)}): check your device token.`;
            statusEl.classList.remove("hidden");
          }
        })
        .catch(() => {
          if (statusEl !== null) {
            statusEl.textContent = "Share request failed";
            statusEl.classList.remove("hidden");
          }
        });
    });
  }

  const copyShareBtn = queryHtml("[data-share-copy]");

  if (copyShareBtn !== null && copyShareBtn.dataset["wired"] !== "true") {
    copyShareBtn.dataset["wired"] = "true";

    copyShareBtn.addEventListener("click", () => {
      const shareUrl = copyShareBtn.dataset["shareUrl"] || window.location.href;

      if (navigator.clipboard === undefined) {
        return;
      }

      void navigator.clipboard.writeText(shareUrl).then(() => {
        const prevHtml = copyShareBtn.innerHTML;
        copyShareBtn.innerHTML = `${uiIconSvg("check", "h-3.5 w-3.5 shrink-0 text-success")}<span class="text-success">Copied</span>`;

        window.setTimeout(() => {
          copyShareBtn.innerHTML = prevHtml;
        }, 1800);
      });
    });
  }

  const nativeShareBtn = queryHtml("[data-share-native]");

  if (
    nativeShareBtn !== null &&
    nativeShareBtn.dataset["wired"] !== "true" &&
    navigator.share !== undefined
  ) {
    nativeShareBtn.dataset["wired"] = "true";
    nativeShareBtn.classList.remove("hidden");
    nativeShareBtn.classList.add("inline-flex");

    nativeShareBtn.addEventListener("click", () => {
      const shareUrl = nativeShareBtn.dataset["shareUrl"] || window.location.href;
      const shareTitle = nativeShareBtn.dataset["shareTitle"] || document.title;

      void navigator.share({ title: shareTitle, url: shareUrl }).catch((err: Error) => {
        console.debug("Native share dismissed", err.message);
      });
    });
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
