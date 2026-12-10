/* SPDX-License-Identifier: BSD-3-Clause */
/* Lightweight Web UI localization.
 *
 * The UI renders Chinese source strings in place. This layer translates text
 * nodes and common attributes in the DOM (including dynamically rendered
 * views) using a phrase table, so every existing platform WebView gets the
 * same behavior without rewriting 5k lines of template literals.
 */
import { enExact, enPatterns, enPhrases } from "./locales/en.js";
import { twExact, twPatterns, twPhrases, twCharMap } from "./locales/zh-TW.js";

export type Locale = "zh-CN" | "zh-TW" | "en";
export type LocalePreference = "auto" | Locale;

const STORAGE_KEY = "snet.locale";
const HAN = /[\u3400-\u9fff]/;
const ATTRS = ["title", "aria-label", "placeholder", "alt"] as const;

let preference: LocalePreference = "auto";
let locale: Locale = "zh-CN";
let observer: MutationObserver | null = null;
let applying = false;

function readPreference(): LocalePreference {
  try {
    const raw = (localStorage.getItem(STORAGE_KEY) || "").trim();
    if (raw === "auto" || raw === "zh-CN" || raw === "zh-TW" || raw === "en") return raw;
  } catch { /* storage unavailable */ }
  return "auto";
}

function mapSystemLanguage(lang: string): Locale {
  const v = String(lang || "").toLowerCase();
  if (v.startsWith("zh")) {
    if (v.includes("tw") || v.includes("hk") || v.includes("mo") || v.includes("hant")) return "zh-TW";
    return "zh-CN";
  }
  if (v.startsWith("en")) return "en";
  return "zh-CN";
}

export function detectLocale(): Locale {
  const pref = readPreference();
  if (pref !== "auto") return pref;
  const list = (navigator.languages && navigator.languages.length)
    ? navigator.languages
    : [navigator.language || "zh-CN"];
  for (const lang of list) {
    const mapped = mapSystemLanguage(lang);
    // mapSystemLanguage falls back to zh-CN; only accept a real match.
    if (String(lang).toLowerCase().startsWith("zh") || String(lang).toLowerCase().startsWith("en")) {
      return mapped;
    }
  }
  return "zh-CN";
}

export function getLocale(): Locale { return locale; }
export function getLocalePreference(): LocalePreference { return preference; }

export function setLocale(next: LocalePreference): void {
  preference = next;
  try { localStorage.setItem(STORAGE_KEY, next); } catch { /* storage unavailable */ }
  locale = next === "auto" ? detectLocale() : next;
  document.documentElement.lang = locale === "zh-TW" ? "zh-Hant" : locale === "en" ? "en" : "zh-CN";
}

function preserveSpace(src: string, out: string): string {
  const lead = src.match(/^\s*/)?.[0] ?? "";
  const tail = src.match(/\s*$/)?.[0] ?? "";
  return lead + out + tail;
}

function tableFor(l: Locale): { exact: Record<string,string>; patterns: { re: RegExp; to: string }[]; phrases: Record<string,string> } | null {
  if (l === "en") return { exact: enExact, patterns: enPatterns, phrases: enPhrases };
  if (l === "zh-TW") return { exact: twExact, patterns: twPatterns, phrases: twPhrases };
  return null;
}

let phraseKeys: { en: string[]; tw: string[] } | null = null;
function sortedPhraseKeys(l: Locale): string[] {
  if (!phraseKeys) {
    phraseKeys = {
      en: Object.keys(enPhrases).filter((k) => HAN.test(k)).sort((a, b) => b.length - a.length),
      tw: Object.keys(twPhrases).filter((k) => HAN.test(k)).sort((a, b) => b.length - a.length),
    };
  }
  return l === "en" ? phraseKeys.en : phraseKeys.tw;
}

export function translateText(src: string, l: Locale = locale): string {
  if (l === "zh-CN" || !HAN.test(src)) return src;
  const t = tableFor(l);
  if (!t) return src;
  const trimmed = src.trim();
  if (!trimmed) return src;

  const exact = t.exact[trimmed];
  if (exact !== undefined) return preserveSpace(src, exact);

  if (l === "en") {
    const plural = (n: number, one: string, many: string) => (n === 1 ? one : many);
    let m = trimmed.match(/^(\d+) 条$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "route", "routes")}`);
    m = trimmed.match(/^(\d+) 位$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "member", "members")}`);
    m = trimmed.match(/^已映射 (\d+) 个端口$/);
    if (m) return preserveSpace(src, `Mapped ${m[1]} ${plural(Number(m[1]), "port", "ports")}`);
    m = trimmed.match(/^(\d+) 个节点正在通过直连传输，延迟更低。$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "node is", "nodes are")} using a direct path, which has lower latency.`);
    m = trimmed.match(/^(\d+) 分钟前$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "min", "mins")} ago`);
    m = trimmed.match(/^(\d+) 小时前$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "hr", "hrs")} ago`);
    m = trimmed.match(/^(\d+) 秒前$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "sec", "secs")} ago`);
    m = trimmed.match(/^(\d+) 天$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "day", "days")}`);
    m = trimmed.match(/^(\d+) 分钟$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "min", "mins")}`);
    m = trimmed.match(/^(\d+) 小时$/);
    if (m) return preserveSpace(src, `${m[1]} ${plural(Number(m[1]), "hr", "hrs")}`);
  }

  for (const p of t.patterns) {
    if (p.re.test(trimmed)) return preserveSpace(src, trimmed.replace(p.re, p.to));
  }

  // Longest-phrase fallback for dynamic text with embedded names/values.
  const phrases = t.phrases;
  let out = trimmed;
  for (const key of sortedPhraseKeys(l)) {
    if (!out.includes(key)) continue;
    out = out.split(key).join(phrases[key]);
    if (!HAN.test(out)) break;
  }
  if (l === "zh-TW") {
    out = Array.from(out).map((ch) => twCharMap[ch] || ch).join("");
  }
  return preserveSpace(src, out);
}

const SKIP_TAGS = new Set(["SCRIPT", "STYLE", "PRE", "CODE", "TEXTAREA"]);
function skipped(el: Element | null): boolean {
  for (let e = el; e; e = e.parentElement) {
    if (SKIP_TAGS.has(e.tagName)) return true;
    if (e.hasAttribute("data-i18n-ignore")) return true;
  }
  return false;
}

function translateNode(node: Node): void {
  if (node.nodeType === Node.TEXT_NODE) {
    const parent = node.parentElement;
    if (skipped(parent)) return;
    const src = node.nodeValue || "";
    const out = translateText(src);
    if (out !== src) node.nodeValue = out;
    return;
  }
  if (node.nodeType !== Node.ELEMENT_NODE) return;
  const el = node as Element;
  if (SKIP_TAGS.has(el.tagName)) return;
  for (const attr of ATTRS) {
    const v = el.getAttribute(attr);
    if (!v || !HAN.test(v)) continue;
    const out = translateText(v);
    if (out !== v) el.setAttribute(attr, out);
  }
}

function walk(root: Node): void {
  translateNode(root);
  if (root.nodeType === Node.ELEMENT_NODE && SKIP_TAGS.has((root as Element).tagName)) return;
  for (let c = root.firstChild; c; c = c.nextSibling) walk(c);
}

export function applyI18n(root: ParentNode = document): void {
  if (locale === "zh-CN" || applying) return;
  applying = true;
  try {
    walk(root as Node);
    const title = document.title;
    if (title) document.title = translateText(title);
  } finally {
    applying = false;
  }
}

export function initI18n(): void {
  preference = readPreference();
  locale = preference === "auto" ? detectLocale() : preference;
  document.documentElement.lang = locale === "zh-TW" ? "zh-Hant" : locale === "en" ? "en" : "zh-CN";
  applyI18n(document);
  if (observer || locale === "zh-CN") return;
  observer = new MutationObserver((muts) => {
    if (applying) return;
    applying = true;
    try {
      for (const m of muts) {
        if (m.type === "attributes" && m.target) {
          translateNode(m.target);
          continue;
        }
        for (let i = 0; i < m.addedNodes.length; i++) walk(m.addedNodes[i]);
        if (m.type === "characterData" && m.target) translateNode(m.target);
      }
    } finally {
      applying = false;
    }
  });
  observer.observe(document.documentElement, {
    childList: true,
    subtree: true,
    characterData: true,
    attributes: true,
    attributeFilter: [...ATTRS],
  });
}
