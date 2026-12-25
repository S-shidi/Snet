/* ── Shared UI utilities ────────────────────────────────────────── */
import qrcodeDefault from "qrcode-generator";

const $ = <T extends HTMLElement>(sel: string): T => document.querySelector<T>(sel)!;

/** displayDeviceID shortens a device ID for display without altering the
 * protocol value. Full IDs remain available for copying and API calls. */
export function displayDeviceID(id?: string | null): string {
  const value = String(id ?? "").trim();
  return value.length > 16 ? value.slice(0, 16) : value;
}

export { $ };

export const esc = (s: string): string =>
  s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

export const SPIN = '<span class="spinner"></span>';

/* ── QR Code (local, no external API) ─────────────────────────── */
type QRFactory = (typeNumber: number, errorCorrectionLevel: string) => { addData(data: string): void; make(): void; createSvgTag(opts: { cellSize: number; margin: number; scalable: boolean }): string };
let qrcodeFn: QRFactory | null = (qrcodeDefault as unknown as QRFactory) || null;

export async function loadQR() {
  if (qrcodeFn) return;
  try {
    const mod = await import("qrcode-generator");
    qrcodeFn = (mod.default as unknown as QRFactory) || null;
  } catch {
    // Web build bundles qrcode-generator statically; desktop uses dynamic import
  }
}

export function renderQR(container: HTMLElement, text: string) {
  container.innerHTML = "";
  if (qrcodeFn) {
    // WireGuard configs are dense. L gives fewer modules, and the 4-module
    // quiet zone + crisp edges make screen-to-phone scanning reliable.
    const qr = qrcodeFn(0, "L");
    qr.addData(text);
    qr.make();
    const svg = qr.createSvgTag({ cellSize: 8, margin: 4, scalable: true });
    container.innerHTML = svg;
    const el = container.querySelector("svg");
    if (el) {
      el.setAttribute("shape-rendering", "crispEdges");
      el.setAttribute("style", "width:100%;height:100%;display:block");
    }
  } else {
    // Fallback: show link text
    container.innerHTML = `<p style="color:var(--dim);font-size:12px;text-align:center">${esc(text)}</p>`;
  }
}

/* ── Format bytes ─────────────────────────────────────────────── */
export function fmtBytes(b?: number): string {
  const n = Number(b) || 0;
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n;
  let i = -1;
  do {
    v /= 1024;
    i++;
  } while (v >= 1024 && i < units.length - 1);
  return `${v >= 100 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

/* ── Online count (unified: handshake window) ─────────────────── */
const ONLINE_WINDOW_SEC = 180;
function nowSec(): number {
  return Math.floor(Date.now() / 1000);
}
export function onlineCount(n: { peerStats?: Record<string, { RxBytes?: number; TxBytes?: number; LastHandshakeSec?: number }> }): number {
  const stats = n.peerStats ?? {};
  const now = nowSec();
  return Object.values(stats).filter((p) => p.LastHandshakeSec && now - p.LastHandshakeSec < ONLINE_WINDOW_SEC).length;
}

/* ── Toast ────────────────────────────────────────────────────── */
export function toast(msg: string, kind: "ok" | "err" | "warn" = "ok") {
  const wrap = $("#toast-wrap");
  const el = document.createElement("div");
  el.className = `toast ${kind}`;
  el.textContent = msg;
  wrap.appendChild(el);
  setTimeout(() => {
    el.classList.add("out");
    setTimeout(() => el.remove(), 220);
  }, 2600);
}

/* ── Clipboard ────────────────────────────────────────────────── */
// quiet suppresses the toast, for callers that report the copy themselves.
export async function copyText(text: string, btn?: HTMLElement | null, quiet = false) {
  try {
    await navigator.clipboard.writeText(text);
    if (!quiet) toast("已复制到剪贴板");
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand("copy");
      if (!quiet) toast("已复制到剪贴板");
    } catch {
      toast("复制失败，请手动复制", "err");
    }
    ta.remove();
  }
  if (btn) {
    const old = btn.innerHTML;
    btn.innerHTML = '<span style="color:var(--ok)">已复制</span>';
    setTimeout(() => {
      btn.innerHTML = old;
    }, 1400);
  }
}

/* ── Modal framework ──────────────────────────────────────────── */
const modalRoot = $("#modal-root");
let modalOnClose: (() => void) | null = null;

export type ModalOpts = {
  title: string;
  body: string;
  footer?: string;
  wide?: boolean;
  fullscreen?: boolean;
  className?: string;
  headExtra?: string;
  onBody?: (b: HTMLElement) => void;
  onSave?: (b: HTMLElement) => void;
  onClose?: () => void;
};

export function openModal(opts: ModalOpts) {
  const headInner = `<h3>${esc(opts.title)}</h3>
          <button data-close class="btn icon" title="关闭" aria-label="关闭">✕</button>`;
  const headHTML = opts.headExtra
    ? `<div class="modal-head modal-head-stacked">
          <div class="modal-head-row">${headInner}</div>
          <div class="modal-head-extra">${opts.headExtra}</div>
        </div>`
    : `<div class="modal-head">${headInner}</div>`;
  const footerParts: string[] = [];
  if (opts.footer && opts.footer.trim()) footerParts.push(opts.footer);
  if (opts.onSave) footerParts.push(`<button id="m-save" class="btn">保存</button>`);
  const footHTML = footerParts.length ? `<div class="modal-foot">${footerParts.join("")}</div>` : "";
  modalRoot.innerHTML = `
    <div class="modal-backdrop${opts.fullscreen ? " fullscreen" : ""}">
      <div class="modal${opts.wide ? " wide" : ""}${opts.fullscreen ? " fullscreen" : ""}${opts.className ? " " + opts.className : ""}" role="dialog" aria-modal="true">
        ${headHTML}
        <div class="modal-body">${opts.body}</div>
        ${footHTML}
      </div>
    </div>`;
  modalRoot.hidden = false;
  modalOnClose = opts.onClose ?? null;
  const el = modalRoot.querySelector<HTMLElement>(".modal")!;
  const backdrop = modalRoot.querySelector(".modal-backdrop")!;
  backdrop.addEventListener("mousedown", (e) => {
    if (e.target === backdrop) closeModal();
  });
  modalRoot.querySelectorAll("[data-close]").forEach((b) => b.addEventListener("click", closeModal));
  const saveBtn = modalRoot.querySelector<HTMLButtonElement>("#m-save");
  saveBtn?.addEventListener("click", () => {
    opts.onSave?.(el);
    closeModal();
  });
  try {
    opts.onBody?.(el);
  } catch (err) {
    console.error("modal onBody:", err);
  }
  if (opts.fullscreen) {
    el.tabIndex = -1;
    el.focus({ preventScroll: true });
    return;
  }
  const f = el.querySelector<HTMLElement>("input, select, textarea");
  if (f) setTimeout(() => f.focus(), 30);
}

export function closeModal() {
  const cb = modalOnClose;
  modalOnClose = null;
  modalRoot.hidden = true;
  modalRoot.innerHTML = "";
  cb?.();
}

type DismissHandler = () => void;
const dismissHandlers = new Set<DismissHandler>();

/** Register cleanup for a transient overlay that is not rendered in
 * #modal-root (e.g. a custom prompt or zoomed preview). */
export function registerDismissHandler(handler: DismissHandler): () => void {
  dismissHandlers.add(handler);
  return () => dismissHandlers.delete(handler);
}

/** Dismiss every transient overlay on window hide / close / page leave so a
 * hidden desktop WebView does not restore an old dialog when shown again. */
export function dismissTransientUI() {
  closeModal();
  for (const layer of [...confirmLayers]) layer.done(false);
  for (const handler of [...dismissHandlers]) {
    try { handler(); } catch { /* ignore */ }
  }
  document.querySelectorAll<HTMLElement>("body > .modal-backdrop, .qr-zoom-backdrop").forEach((el) => el.remove());
}

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closeModal();
});

/* ── Confirm dialog ───────────────────────────────────────────── */
// A confirmation is an overlay of its own, not a replacement for the modal
// that asked for it: the join/create/members modals keep their DOM (and the
// closures bound to it) while the user decides. Using openModal here would
// wipe the caller's modal and silently swallow whatever it did next.
type ConfirmLayer = { done: (v: boolean) => void };
const confirmLayers: ConfirmLayer[] = [];

// Intercept Escape before the modal-level handler so only the topmost
// confirmation closes; without this the underlying dialog would vanish too.
document.addEventListener(
  "keydown",
  (e) => {
    if (e.key !== "Escape") return;
    const top = confirmLayers[confirmLayers.length - 1];
    if (!top) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    top.done(false);
  },
  true,
);

export function confirmDialog(title: string, message: string, danger = false): Promise<boolean> {
  return new Promise((resolve) => {
    const backdrop = document.createElement("div");
    backdrop.className = "modal-backdrop";
    backdrop.style.zIndex = "120";
    backdrop.innerHTML = `
      <div class="modal confirm-modal" role="alertdialog" aria-modal="true" aria-label="${esc(title)}">
        <div class="modal-head">
          <h3>${esc(title)}</h3>
          <button type="button" class="btn icon" data-cd-cancel title="关闭">✕</button>
        </div>
        <div class="modal-body"><p class="confirm-msg">${esc(message)}</p></div>
        <div class="modal-foot">
          <button id="cd-no" class="btn ghost" type="button">取消</button>
          <button id="cd-yes" class="${danger ? "btn danger" : "btn"}" type="button">确定</button>
        </div>
      </div>`;
    let settled = false;
    const layer: ConfirmLayer = {
      done: (v: boolean) => {
        if (settled) return;
        settled = true;
        const i = confirmLayers.indexOf(layer);
        if (i >= 0) confirmLayers.splice(i, 1);
        backdrop.remove();
        resolve(v);
      },
    };
    confirmLayers.push(layer);
    backdrop.addEventListener("mousedown", (e) => {
      if (e.target === backdrop) layer.done(false);
    });
    backdrop.querySelectorAll("[data-cd-cancel], #cd-no").forEach((b) =>
      b.addEventListener("click", () => layer.done(false)),
    );
    backdrop.querySelector<HTMLButtonElement>("#cd-yes")!.addEventListener("click", () => layer.done(true));
    document.body.appendChild(backdrop);
    setTimeout(() => backdrop.querySelector<HTMLButtonElement>("#cd-yes")?.focus(), 30);
  });
}

/* ── Tab switching + sliding pill ──────────────────────────────── */
export function initTabs() {
  const tabs = Array.from(document.querySelectorAll<HTMLElement>(".tab"));
  const slider = document.getElementById("tabs-slider") as HTMLElement | null;

  function updateSlider() {
    const active = document.querySelector<HTMLElement>(".tab.active");
    if (!active || !slider) return;
    const bar = active.parentElement as HTMLElement;
    const barRect = bar.getBoundingClientRect();
    const tabRect = active.getBoundingClientRect();
    const left = tabRect.left - barRect.left;
    slider.style.left = `${left}px`;
    slider.style.width = `${tabRect.width}px`;
  }

  tabs.forEach((t) =>
    t.addEventListener("click", () => {
      tabs.forEach((x) => x.classList.toggle("active", x === t));
      const name = t.dataset.tab!;
      document.querySelectorAll(".tab-panel").forEach((p) =>
        p.classList.toggle("active", p.id === `tab-${name}` || p.id === `panel-${name}`),
      );
      updateSlider();
    }),
  );

  // Initial slider position
  requestAnimationFrame(updateSlider);
  window.addEventListener("resize", updateSlider);
}
