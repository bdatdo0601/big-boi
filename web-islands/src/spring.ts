import { escapeHtml, queryAllHtml, queryHtml, readAnimationEnabled } from "./dom.js";

function deterministicTilt(index: number): number {
  const seed = ((index * 7 + 3) % 19) - 9;

  return seed * 0.9;
}

function clampDrag(value: number): number {
  return Math.max(-500, Math.min(500, value));
}

function springReset(
  el: HTMLElement,
  initialX: number,
  initialY: number,
  buildStyle: (x: number, y: number) => string,
): void {
  let x = initialX;
  let y = initialY;
  let vx = 0;
  let vy = 0;
  const stiffness = 0.18;
  const damping = 0.72;

  const tick = (): void => {
    vx = (vx - x * stiffness) * damping;
    vy = (vy - y * stiffness) * damping;
    x += vx;
    y += vy;
    el.style.transform = buildStyle(x, y);

    if (Math.abs(x) < 0.4 && Math.abs(y) < 0.4 && Math.abs(vx) < 0.2 && Math.abs(vy) < 0.2) {
      el.style.transform = buildStyle(0, 0);

      return;
    }

    window.requestAnimationFrame(tick);
  };

  window.requestAnimationFrame(tick);
}

function wireDraggableAvatar(avatar: HTMLElement): void {
  if (avatar.dataset["wired"] === "true") {
    return;
  }

  avatar.dataset["wired"] = "true";
  let active = false;
  let startX = 0;
  let startY = 0;
  let curX = 0;
  let curY = 0;

  avatar.addEventListener("pointerdown", (e) => {
    active = true;
    startX = e.clientX;
    startY = e.clientY;
    avatar.setPointerCapture(e.pointerId);
  });

  avatar.addEventListener("pointermove", (e) => {
    if (!active || !readAnimationEnabled()) {
      return;
    }

    curX = clampDrag(e.clientX - startX);
    curY = clampDrag(e.clientY - startY);
    avatar.style.transform = `translate3d(${String(curX)}px, ${String(curY)}px, 0)`;
  });

  const release = (): void => {
    if (!active) {
      return;
    }

    active = false;
    springReset(avatar, curX, curY, (x, y) => `translate3d(${String(x)}px, ${String(y)}px, 0)`);
    curX = 0;
    curY = 0;
  };

  avatar.addEventListener("pointerup", release);
  avatar.addEventListener("pointercancel", release);
}

function wireKeywordCardStack(stack: HTMLElement): void {
  if (stack.dataset["wired"] === "true") {
    return;
  }

  stack.dataset["wired"] = "true";
  const wrappers = queryAllHtml("[data-card-wrapper]", stack);
  const gone = new Set<number>();

  const resetAll = (): void => {
    gone.clear();

    for (const [idx, wrapper] of wrappers.entries()) {
      const card = queryHtml("[data-card-face]", wrapper);
      const tilt = deterministicTilt(idx);
      wrapper.style.transform = `translate3d(0px, ${String(idx * -4)}px, 0)`;

      if (card !== null) {
        card.style.pointerEvents = "auto";
        card.dataset["flipped"] = "false";
        card.style.transform = `perspective(1500px) rotateX(30deg) rotateY(${String(tilt / 10)}deg) rotateZ(${String(tilt)}deg) scale(1)`;
      }
    }
  };

  resetAll();

  for (const [idx, wrapper] of wrappers.entries()) {
    const card = queryHtml("[data-card-face]", wrapper);

    if (card === null) {
      continue;
    }

    let active = false;
    let startX = 0;
    let dx = 0;

    card.addEventListener("pointerdown", (e) => {
      active = true;
      startX = e.clientX;
      dx = 0;
      card.setPointerCapture(e.pointerId);
    });

    card.addEventListener("pointermove", (e) => {
      if (!active) {
        return;
      }

      dx = e.clientX - startX;
      const tilt = deterministicTilt(idx) + dx / 30;
      wrapper.style.transform = `translate3d(${String(dx)}px, ${String(idx * -4)}px, 0)`;
      card.style.transform = `perspective(1500px) rotateX(30deg) rotateY(${String(tilt / 10)}deg) rotateZ(${String(tilt)}deg) scale(1.06)`;
    });

    const endDrag = (): void => {
      if (!active) {
        return;
      }

      active = false;

      if (Math.abs(dx) < 8) {
        const flipped = card.dataset["flipped"] === "true";
        card.dataset["flipped"] = flipped ? "false" : "true";
        const tilt = deterministicTilt(idx);
        const rotY = flipped ? tilt / 10 : 180;
        wrapper.style.transform = `translate3d(0px, ${String(idx * -4)}px, 0)`;
        card.style.transform = `perspective(1500px) rotateX(20deg) rotateY(${String(rotY)}deg) rotateZ(${String(tilt)}deg) scale(1)`;

        return;
      }

      const dir = dx < 0 ? -1 : 1;
      const flyDist = window.innerWidth + 320;
      gone.add(idx);
      wrapper.style.transform = `translate3d(${String(flyDist * dir)}px, ${String(idx * -4)}px, 0)`;
      card.style.pointerEvents = "none";

      if (gone.size >= wrappers.length) {
        window.setTimeout(resetAll, 280);
      }
    };

    card.addEventListener("pointerup", endDrag);
    card.addEventListener("pointercancel", endDrag);
  }
}

function wirePhotoGallery(root: HTMLElement): void {
  if (root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  const items = queryAllHtml("[data-gallery-item]", root);

  if (items.length === 0) {
    return;
  }

  const lightbox = queryHtml("#gallery-lightbox");
  const lightboxImg = lightbox?.querySelector("img");
  const lightboxCaption = queryHtml("#gallery-lightbox-caption");
  let activeIndex = 0;

  const openAt = (idx: number): void => {
    activeIndex = (idx + items.length) % items.length;
    const item = items[activeIndex];

    if (item === undefined || lightbox === null || !(lightboxImg instanceof HTMLImageElement)) {
      return;
    }

    const src = item.dataset["photoUrl"] ?? "";
    const key = item.dataset["photoKey"] ?? "";
    lightboxImg.src = src;
    lightboxImg.alt = key;

    if (lightboxCaption !== null) {
      lightboxCaption.textContent = `${key} (${String(activeIndex + 1)} / ${String(items.length)})`;
    }

    lightbox.classList.remove("hidden");
    lightbox.classList.add("flex");
  };

  const closeLightbox = (): void => {
    if (lightbox !== null) {
      lightbox.classList.add("hidden");
      lightbox.classList.remove("flex");
    }
  };

  let lastColCount = 0;

  const relayoutMasonry = (): void => {
    const colCount = window.innerWidth < 640 ? 1 : window.innerWidth < 1024 ? 2 : 3;

    if (colCount === lastColCount) {
      return;
    }

    lastColCount = colCount;
    const grid = queryHtml("[data-gallery-columns]", root);

    if (grid === null) {
      return;
    }

    grid.className = "flex w-full items-start gap-5";
    const cols: HTMLElement[] = [];

    for (let i = 0; i < colCount; i += 1) {
      const col = document.createElement("div");
      col.className = "flex min-w-0 flex-1 flex-col gap-5";
      cols.push(col);
    }

    for (const [idx, item] of items.entries()) {
      const bucket = cols[idx % colCount];

      if (bucket !== undefined) {
        bucket.appendChild(item);
      }
    }

    grid.replaceChildren(...cols);
  };

  relayoutMasonry();

  const onResize = (): void => {
    if (!root.isConnected) {
      window.removeEventListener("resize", onResize);

      return;
    }

    relayoutMasonry();
  };

  window.addEventListener("resize", onResize);

  for (const [idx, item] of items.entries()) {
    let active = false;
    let startX = 0;
    let startY = 0;
    let dx = 0;
    let dy = 0;

    item.addEventListener("pointerdown", (e) => {
      active = true;
      startX = e.clientX;
      startY = e.clientY;
      dx = 0;
      dy = 0;
      item.setPointerCapture(e.pointerId);
    });

    item.addEventListener("pointermove", (e) => {
      if (!active || !readAnimationEnabled()) {
        return;
      }

      dx = clampDrag(e.clientX - startX);
      dy = clampDrag(e.clientY - startY);
      item.style.zIndex = "40";
      item.style.transform = `translate3d(${String(dx)}px, ${String(dy)}px, 0)`;
    });

    const endDrag = (): void => {
      if (!active) {
        return;
      }

      active = false;
      item.style.zIndex = "1";

      if (Math.abs(dx) < 6 && Math.abs(dy) < 6) {
        openAt(idx);

        return;
      }

      springReset(item, dx, dy, (x, y) => `translate3d(${String(x)}px, ${String(y)}px, 0)`);
    };

    item.addEventListener("pointerup", endDrag);
    item.addEventListener("pointercancel", endDrag);
  }

  if (lightbox !== null) {
    lightbox.addEventListener("click", (e) => {
      if (e.target === lightbox) {
        closeLightbox();
      }
    });

    queryHtml("[data-lightbox-close]", lightbox)?.addEventListener("click", closeLightbox);
    queryHtml("[data-lightbox-prev]", lightbox)?.addEventListener("click", () => {
      openAt(activeIndex - 1);
    });
    queryHtml("[data-lightbox-next]", lightbox)?.addEventListener("click", () => {
      openAt(activeIndex + 1);
    });

    const onKeyDown = (e: KeyboardEvent): void => {
      if (!root.isConnected) {
        window.removeEventListener("keydown", onKeyDown);

        return;
      }

      if (lightbox.classList.contains("hidden")) {
        return;
      }

      if (e.key === "Escape") {
        closeLightbox();
      } else if (e.key === "ArrowLeft") {
        openAt(activeIndex - 1);
      } else if (e.key === "ArrowRight") {
        openAt(activeIndex + 1);
      }
    };

    window.addEventListener("keydown", onKeyDown);
  }
}

export function initHomePhysics(): void {
  const avatar = queryHtml("[data-hero-avatar]");

  if (avatar !== null) {
    wireDraggableAvatar(avatar);
  }

  const stack = queryHtml("[data-keyword-stack]");

  if (stack !== null) {
    wireKeywordCardStack(stack);
  }

  const gallery = queryHtml("[data-photo-gallery]");

  if (gallery !== null) {
    wirePhotoGallery(gallery);
  }
}

export function renderSafeBadge(label: string): string {
  return `<span class="rounded-full bg-secondary px-2.5 py-0.5 text-xs font-semibold text-secondary-foreground">${escapeHtml(label)}</span>`;
}
