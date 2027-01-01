/* SPDX-License-Identifier: BSD-3-Clause */
/* Small, safe Markdown renderer for AI assistant messages.
 * Everything is built with DOM APIs and textContent; model output is never
 * injected as raw HTML. */

function safeHref(raw: string): string {
  try {
    const u = new URL(raw, window.location.href);
    if (u.protocol === "http:" || u.protocol === "https:" || u.protocol === "mailto:") {
      return u.href;
    }
  } catch { /* ignore malformed URL */ }
  return "";
}

const INLINE_PATTERN = "(`[^`\\n]+`)|(\\[[^\\]]+\\]\\([^)\\s]+\\))|(\\*\\*[^*]+\\*\\*)|(__[^_]+__)|(~~[^~]+~~)|(\\*[^*\\n]+\\*)";

function appendInline(parent: HTMLElement, text: string, depth = 0): void {
  if (depth > 16) {
    parent.appendChild(document.createTextNode(text));
    return;
  }
  let last = 0;
  let m: RegExpExecArray | null;
  const re = new RegExp(INLINE_PATTERN, "g");
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) {
      parent.appendChild(document.createTextNode(text.slice(last, m.index)));
    }
    const token = m[0];
    if (token.startsWith("`")) {
      const code = document.createElement("code");
      code.className = "ssh-ai-md-inline-code";
      code.textContent = token.slice(1, -1);
      parent.appendChild(code);
    } else if (token.startsWith("[")) {
      const link = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(token);
      if (link) {
        const href = safeHref(link[2]);
        if (href) {
          const a = document.createElement("a");
          a.className = "ssh-ai-md-link";
          a.href = href;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          appendInline(a, link[1], depth + 1);
          parent.appendChild(a);
        } else {
          parent.appendChild(document.createTextNode(token));
        }
      } else {
        parent.appendChild(document.createTextNode(token));
      }
    } else if (token.startsWith("**") || token.startsWith("__")) {
      const strong = document.createElement("strong");
      appendInline(strong, token.slice(2, -2), depth + 1);
      parent.appendChild(strong);
    } else if (token.startsWith("~~")) {
      const del = document.createElement("del");
      appendInline(del, token.slice(2, -2), depth + 1);
      parent.appendChild(del);
    } else if (token.startsWith("*")) {
      const em = document.createElement("em");
      appendInline(em, token.slice(1, -1), depth + 1);
      parent.appendChild(em);
    } else {
      parent.appendChild(document.createTextNode(token));
    }
    last = m.index + token.length;
  }
  if (last < text.length) {
    parent.appendChild(document.createTextNode(text.slice(last)));
  }
}

function splitTableRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|")) s = s.slice(0, -1);
  const cells: string[] = [];
  let cur = "";
  let inCode = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (ch === "\\" && i + 1 < s.length && s[i + 1] === "|") {
      cur += "|";
      i++;
      continue;
    }
    if (ch === "`") inCode = !inCode;
    if (ch === "|" && !inCode) {
      cells.push(cur.trim());
      cur = "";
      continue;
    }
    cur += ch;
  }
  cells.push(cur.trim());
  return cells;
}

function isTableSeparator(line: string): boolean {
  if (!line.includes("|")) return false;
  const cells = splitTableRow(line);
  if (cells.length === 0) return false;
  return cells.every((cell) => /^:?-{2,}:?$/.test(cell.trim()));
}

const HEADING_RE = /^(#{1,6})\s+(.+?)\s*#*\s*$/;
const HR_RE = /^\s*([-*_])(?:\s*\1){2,}\s*$/;
const UL_RE = /^\s*[-*+]\s+(.+)$/;
const OL_RE = /^\s*\d+[.)]\s+(.+)$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
const FENCE_RE = /^\s*```(.*)$/;

export function renderMarkdown(el: HTMLElement, text: string): void {
  el.textContent = "";
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];

    if (line.trim() === "") {
      i++;
      continue;
    }

    const fence = FENCE_RE.exec(line);
    if (fence) {
      i++;
      const codeLines: string[] = [];
      while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      const pre = document.createElement("pre");
      pre.className = "ssh-ai-md-code";
      const code = document.createElement("code");
      code.textContent = codeLines.join("\n");
      pre.appendChild(code);
      el.appendChild(pre);
      continue;
    }

    const heading = HEADING_RE.exec(line);
    if (heading) {
      const level = Math.min(6, heading[1].length);
      const h = document.createElement(`h${level}`);
      h.className = `ssh-ai-md-h ssh-ai-md-h${level}`;
      appendInline(h, heading[2]);
      el.appendChild(h);
      i++;
      continue;
    }

    if (HR_RE.test(line)) {
      const hr = document.createElement("hr");
      hr.className = "ssh-ai-md-hr";
      el.appendChild(hr);
      i++;
      continue;
    }

    if (line.includes("|") && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim() !== "" && lines[i].includes("|")) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      const wrap = document.createElement("div");
      wrap.className = "ssh-ai-md-table-wrap";
      const table = document.createElement("table");
      table.className = "ssh-ai-md-table";
      const thead = document.createElement("thead");
      const headRow = document.createElement("tr");
      for (const cell of headers) {
        const th = document.createElement("th");
        appendInline(th, cell);
        headRow.appendChild(th);
      }
      thead.appendChild(headRow);
      table.appendChild(thead);
      if (rows.length > 0) {
        const tbody = document.createElement("tbody");
        for (const row of rows) {
          const tr = document.createElement("tr");
          const width = Math.max(headers.length, row.length);
          for (let c = 0; c < width; c++) {
            const td = document.createElement("td");
            appendInline(td, row[c] || "");
            tr.appendChild(td);
          }
          tbody.appendChild(tr);
        }
        table.appendChild(tbody);
      }
      wrap.appendChild(table);
      el.appendChild(wrap);
      continue;
    }

    if (UL_RE.test(line) || OL_RE.test(line)) {
      const ordered = OL_RE.test(line);
      const list = document.createElement(ordered ? "ol" : "ul");
      list.className = "ssh-ai-md-list";
      const itemRe = ordered ? OL_RE : UL_RE;
      while (i < lines.length) {
        const item = itemRe.exec(lines[i]);
        if (!item) break;
        const li = document.createElement("li");
        appendInline(li, item[1]);
        list.appendChild(li);
        i++;
      }
      el.appendChild(list);
      continue;
    }

    if (QUOTE_RE.test(line)) {
      const block = document.createElement("blockquote");
      block.className = "ssh-ai-md-blockquote";
      const quoteLines: string[] = [];
      while (i < lines.length) {
        const q = QUOTE_RE.exec(lines[i]);
        if (!q) break;
        quoteLines.push(q[1]);
        i++;
      }
      for (let q = 0; q < quoteLines.length; q++) {
        const p = document.createElement("div");
        p.className = "ssh-ai-md-p";
        appendInline(p, quoteLines[q]);
        block.appendChild(p);
      }
      el.appendChild(block);
      continue;
    }

    // Paragraph: collect until blank line or another block construct.
    const paraLines: string[] = [];
    while (i < lines.length) {
      const cur = lines[i];
      if (cur.trim() === "") break;
      if (paraLines.length > 0) {
        if (FENCE_RE.test(cur) || HEADING_RE.test(cur) || HR_RE.test(cur) ||
            UL_RE.test(cur) || OL_RE.test(cur) || QUOTE_RE.test(cur) ||
            (cur.includes("|") && i + 1 < lines.length && isTableSeparator(lines[i + 1]))) {
          break;
        }
      }
      paraLines.push(cur);
      i++;
    }
    const p = document.createElement("p");
    p.className = "ssh-ai-md-p";
    for (let l = 0; l < paraLines.length; l++) {
      if (l > 0) p.appendChild(document.createElement("br"));
      appendInline(p, paraLines[l]);
    }
    el.appendChild(p);
  }
}
