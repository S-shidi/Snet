/* SPDX-License-Identifier: BSD-3-Clause */
/* Floating overlay scrollbar: native scrollbars are hidden in CSS so they
 * never reserve layout width; this module draws a thin thumb while the user
 * scrolls and fades it out after scrolling stops. */

type ScrollMetrics = {
  el: HTMLElement | null;
  top: number;
  left: number;
  width: number;
  height: number;
  scrollTop: number;
  scrollLeft: number;
  scrollHeight: number;
  scrollWidth: number;
  clientHeight: number;
  clientWidth: number;
};

function documentScrollMetrics(): ScrollMetrics | null {
  const el = (document.scrollingElement || document.documentElement) as HTMLElement | null;
  if (!el) return null;
  const scrollHeight = Math.max(el.scrollHeight, document.documentElement.scrollHeight || 0);
  const scrollWidth = Math.max(el.scrollWidth, document.documentElement.scrollWidth || 0);
  return {
    el,
    top: 0,
    left: 0,
    width: window.innerWidth,
    height: window.innerHeight,
    scrollTop: el.scrollTop || window.scrollY || 0,
    scrollLeft: el.scrollLeft || window.scrollX || 0,
    scrollHeight,
    scrollWidth,
    clientHeight: window.innerHeight,
    clientWidth: window.innerWidth,
  };
}

function elementScrollMetrics(el: HTMLElement): ScrollMetrics {
  const rect = el.getBoundingClientRect();
  return {
    el,
    top: rect.top,
    left: rect.left,
    width: rect.width,
    height: rect.height,
    scrollTop: el.scrollTop,
    scrollLeft: el.scrollLeft,
    scrollHeight: el.scrollHeight,
    scrollWidth: el.scrollWidth,
    clientHeight: el.clientHeight,
    clientWidth: el.clientWidth,
  };
}

function metricsForTarget(target: EventTarget | null): ScrollMetrics | null {
  if (target === window || target === document) return documentScrollMetrics();
  if (!(target instanceof HTMLElement)) return null;
  if (target === document.documentElement || target === document.body) return documentScrollMetrics();
  if (!target.isConnected) return null;
  // Horizontal tab strips hide their scrollbar by design; scrolling them
  // should not draw the global floating scrollbar overlay.
  if (target.matches(".detail-main-tabs, .acl-tabs, .config-tabs, .settings-tabs, .network-tabs")) {
    return null;
  }
  const style = window.getComputedStyle(target);
  const overflowY = style.overflowY;
  const overflowX = style.overflowX;
  const canY = (overflowY === "auto" || overflowY === "scroll" || overflowY === "overlay") &&
    target.scrollHeight > target.clientHeight + 1;
  const canX = (overflowX === "auto" || overflowX === "scroll" || overflowX === "overlay") &&
    target.scrollWidth > target.clientWidth + 1;
  if (!canY && !canX) return null;
  return elementScrollMetrics(target);
}

export function initFloatingScrollbars(): void {
  if (document.getElementById("floating-scrollbar-layer")) return;
  const layer = document.createElement("div");
  layer.id = "floating-scrollbar-layer";
  layer.setAttribute("aria-hidden", "true");
  const vThumb = document.createElement("div");
  vThumb.className = "floating-scrollbar-thumb vertical";
  const hThumb = document.createElement("div");
  hThumb.className = "floating-scrollbar-thumb horizontal";
  layer.append(vThumb, hThumb);
  document.body.appendChild(layer);

  let hideTimer: number | null = null;
  let raf = 0;
  let pendingTarget: EventTarget | null = null;

  const hide = () => {
    vThumb.classList.remove("visible");
    hThumb.classList.remove("visible");
  };

  const scheduleHide = () => {
    if (hideTimer !== null) window.clearTimeout(hideTimer);
    hideTimer = window.setTimeout(() => {
      hideTimer = null;
      hide();
    }, 800);
  };

  const update = (target: EventTarget | null) => {
    const m = metricsForTarget(target);
    if (!m) {
      hide();
      return;
    }
    let any = false;
    const canY = m.scrollHeight > m.clientHeight + 1 && m.height > 0;
    const canX = m.scrollWidth > m.clientWidth + 1 && m.width > 0;
    if (canY) {
      const trackHeight = Math.max(0, m.height - 8);
      const ratio = Math.min(1, Math.max(0.05, m.clientHeight / m.scrollHeight));
      const thumbHeight = Math.max(28, Math.min(trackHeight, trackHeight * ratio));
      const maxScroll = Math.max(1, m.scrollHeight - m.clientHeight);
      const maxOffset = Math.max(0, trackHeight - thumbHeight);
      const offset = Math.min(1, Math.max(0, m.scrollTop / maxScroll)) * maxOffset;
      const left = Math.min(window.innerWidth - 9, Math.max(0, m.left + m.width - 9));
      vThumb.style.height = `${thumbHeight}px`;
      vThumb.style.left = `${left}px`;
      vThumb.style.transform = `translate3d(0, ${m.top + 4 + offset}px, 0)`;
      vThumb.classList.add("visible");
      any = true;
    } else {
      vThumb.classList.remove("visible");
    }
    if (canX) {
      const trackWidth = Math.max(0, m.width - 8);
      const ratio = Math.min(1, Math.max(0.05, m.clientWidth / m.scrollWidth));
      const thumbWidth = Math.max(30, Math.min(trackWidth, trackWidth * ratio));
      const maxScroll = Math.max(1, m.scrollWidth - m.clientWidth);
      const maxOffset = Math.max(0, trackWidth - thumbWidth);
      const offset = Math.min(1, Math.max(0, m.scrollLeft / maxScroll)) * maxOffset;
      const top = Math.min(window.innerHeight - 9, Math.max(0, m.top + m.height - 9));
      hThumb.style.width = `${thumbWidth}px`;
      hThumb.style.top = `${top}px`;
      hThumb.style.transform = `translate3d(${m.left + 4 + offset}px, 0, 0)`;
      hThumb.classList.add("visible");
      any = true;
    } else {
      hThumb.classList.remove("visible");
    }
    if (any) scheduleHide();
  };

  document.addEventListener("scroll", (event) => {
    pendingTarget = event.target;
    if (raf) return;
    raf = window.requestAnimationFrame(() => {
      raf = 0;
      update(pendingTarget);
    });
  }, { capture: true, passive: true });

  window.addEventListener("resize", hide, { passive: true });
  window.addEventListener("blur", hide, { passive: true });
}
