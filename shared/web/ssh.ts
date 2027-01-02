/* SPDX-License-Identifier: BSD-3-Clause */
/* SSH terminal window: xterm.js + AI collaboration panel. */
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import type { Backend, SSHAIConfig, SSHEvent, SSHFileEntry, SSHProfileInfo, SSHSessionReq, NetNode } from "./types.js";
import { renderMarkdown } from "./markdown.js";
import { CUSTOM_AI_PROVIDER_ID, aiProviderOptionsHTML, aiProviderPresetById, matchAIProviderPreset, normalizeAIBaseUrl } from "./ai-presets.js";

function q<T extends HTMLElement>(root: ParentNode, sel: string): T {
  const el = root.querySelector(sel);
  if (!el) throw new Error("SSH UI missing element: " + sel);
  return el as T;
}

function nodeSSHPortFromNode(nd: NetNode | undefined): number {
  if (!nd) return 0;
  for (const raw of nd.capabilities ?? []) {
    const c = String(raw || "").toLowerCase().trim();
    if (c === "remote-ssh") return 2222;
    if (c.startsWith("remote-ssh:")) {
      const p = Number(c.slice("remote-ssh:".length));
      if (Number.isInteger(p) && p > 0 && p <= 65535) return p;
    }
  }
  return 0;
}

function b64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function b64ToText(b64: string): string {
  try {
    return new TextDecoder().decode(b64ToBytes(b64));
  } catch {
    return "";
  }
}

function errText(e: unknown): string {
  return String(e).replace(/^Error:\s*/, "");
}

export async function initSSHWindowRoute(backend: Backend): Promise<void> {
  const params = new URLSearchParams(window.location.search);
  const nid = (params.get("nid") || "").trim();
  const nodeId = (params.get("node") || "").trim();
  let paramName = (params.get("name") || "").trim();
  document.documentElement.classList.add("ssh-route");
  const isWindowsShell = /Windows/i.test(`${navigator.userAgent} ${navigator.platform}`);
  const isMacShell = backend.hasDaemonControl && !isWindowsShell;
  if (backend.hasDaemonControl) {
    document.documentElement.classList.add("wails-desktop");
    document.documentElement.classList.add(isWindowsShell ? "wails-windows" : "wails-macos");
  }
  document.body.classList.add("ssh-route");
  // The browser adapter unhides #app before init(); the standalone SSH window
  // replaces the main console rather than being stacked below it.
  for (const id of ["app", "login-page", "setup-page"]) {
    const el = document.getElementById(id);
    if (el) el.hidden = true;
  }
  const root = document.createElement("div");
  root.className = "ssh-window";
  root.innerHTML = `
    <div class="ssh-main">
      <section class="ssh-terminal-pane">
        <header class="ssh-pane-head ssh-terminal-head">
          <div id="ssh-terminal-title" class="ssh-terminal-title"></div>
          <div class="ssh-terminal-head-actions">
            <span id="ssh-terminal-lock" class="ssh-status warn" hidden>AI 执行中 · 输入已锁定</span>
            <span id="ssh-conn-status" class="ssh-status">准备中</span>
            <button type="button" id="ssh-files-btn" class="btn ghost sm">文件</button>
            <button type="button" id="ssh-reconnect-btn" class="btn ghost sm" hidden>重新连接</button>
          </div>
        </header>
        <div id="ssh-terminal" class="ssh-terminal" aria-label="SSH 终端"></div>
        <div id="ssh-terminal-search" class="ssh-terminal-search" hidden>
          <input id="ssh-search-input" type="text" placeholder="搜索终端…" autocomplete="off" spellcheck="false" />
          <span id="ssh-search-count" class="ssh-search-count"></span>
          <button type="button" id="ssh-search-prev" title="上一个（Shift+Enter）" aria-label="上一个匹配">↑</button>
          <button type="button" id="ssh-search-next" title="下一个（Enter）" aria-label="下一个匹配">↓</button>
          <button type="button" id="ssh-search-close" title="关闭（Esc）" aria-label="关闭搜索">×</button>
        </div>
        <div id="ssh-connect-panel" class="ssh-connect-panel" hidden>
          <div class="ssh-connect-card">
            <h2 id="ssh-connect-title">连接远程 SSH</h2>
            <p id="ssh-connect-hint" class="ssh-muted">登录凭证仅保存在本机，不会上传到协调服务端或 AI 模型。</p>
            <div class="ssh-form-row"><label for="ssh-username">用户名</label><input id="ssh-username" class="form-control" autocomplete="username" /></div>
            <div class="ssh-form-row"><label for="ssh-auth-type">认证方式</label>
              <select id="ssh-auth-type" class="form-control">
                <option value="password">密码</option>
                <option value="key">SSH 私钥</option>
              </select>
            </div>
            <div class="ssh-form-row" id="ssh-password-row"><label for="ssh-password">密码</label><input id="ssh-password" class="form-control" type="password" autocomplete="current-password" /></div>
            <div class="ssh-form-row" id="ssh-key-row" hidden><label for="ssh-key">私钥（PEM/OpenSSH）</label><textarea id="ssh-key" class="form-control" rows="5" spellcheck="false"></textarea></div>
            <div class="ssh-form-row" id="ssh-passphrase-row" hidden><label for="ssh-passphrase">私钥口令（可选）</label><input id="ssh-passphrase" class="form-control" type="password" autocomplete="off" placeholder="加密私钥需要填写" /></div>
            <label class="ssh-check"><input id="ssh-save-profile" type="checkbox" checked /> 记住此设备的连接配置</label>
            <div class="ssh-profile-tools" id="ssh-profile-tools" hidden>
              <button type="button" id="ssh-clear-profile" class="btn ghost sm">清除已保存凭据</button>
              <button type="button" id="ssh-clear-hostkey" class="btn ghost sm">重置主机指纹</button>
            </div>
            <p id="ssh-connect-msg" class="msg"></p>
            <div class="ssh-form-actions">
              <button type="button" id="ssh-connect-submit" class="btn primary sm">连接</button>
              <button type="button" id="ssh-connect-cancel" class="btn ghost sm">取消</button>
            </div>
          </div>
        </div>
        <div id="ssh-hostkey-panel" class="ssh-connect-panel" hidden>
          <div class="ssh-connect-card">
            <h2>首次连接：确认主机密钥</h2>
            <p class="ssh-muted">请确认指纹与目标设备一致；确认后会保存在本机，之后指纹变化将阻止连接。</p>
            <code id="ssh-hostkey-fp" class="ssh-hostkey-fp"></code>
            <p id="ssh-hostkey-msg" class="msg"></p>
            <div class="ssh-form-actions">
              <button type="button" id="ssh-hostkey-trust" class="btn primary sm">信任并继续</button>
              <button type="button" id="ssh-hostkey-cancel" class="btn ghost sm">取消</button>
            </div>
          </div>
        </div>
      </section>
      <div class="ssh-splitter" id="ssh-splitter" role="separator" aria-orientation="vertical" aria-label="拖动调整 AI 面板宽度" title="拖动调整 AI 面板宽度，双击恢复默认" tabindex="0"></div>
      <aside class="ssh-ai-pane" aria-label="AI 协同终端">
        <div class="ssh-ai-head ssh-pane-head">
          <div class="ssh-ai-title"><span class="ssh-ai-dot" id="ssh-ai-dot" title="AI 状态指示：绿色=空闲，黄色=处理中"></span><b>AI 协同</b></div>
          <div class="ssh-ai-actions">
            <button type="button" id="ssh-ai-clear" class="btn ghost sm">清空</button>
            <button type="button" id="ssh-ai-settings-toggle" class="btn ghost sm">设置</button>
            <button type="button" id="ssh-ai-stop" class="btn ghost sm" disabled>停止</button>
          </div>
        </div>
        <div id="ssh-ai-config" class="ssh-ai-config" hidden>
          <div class="ssh-form-row"><label for="ssh-ai-provider">模型厂商</label><select id="ssh-ai-provider" class="form-control">${aiProviderOptionsHTML()}</select></div>
          <p id="ssh-ai-provider-hint" class="ssh-muted ssh-ai-provider-hint"></p>
          <div class="ssh-form-row"><label for="ssh-ai-base">OpenAI 兼容 Base URL</label><input id="ssh-ai-base" class="form-control" type="url" placeholder="https://api.openai.com/v1" /></div>
          <div class="ssh-form-row"><label for="ssh-ai-model">模型</label><input id="ssh-ai-model" class="form-control" type="text" placeholder="deepseek-chat / qwen-turbo / glm-4-flash" /></div>
          <div class="ssh-form-row"><label for="ssh-ai-key">API Key</label><input id="ssh-ai-key" class="form-control" type="password" autocomplete="off" placeholder="本地模型可留空" /></div>
          <div class="ssh-form-row"><label for="ssh-ai-mode">审批策略</label>
            <select id="ssh-ai-mode" class="form-control">
              <option value="smart">智能审批（推荐：仅关键修改/删除确认）</option>
              <option value="always">每条命令都确认</option>
              <option value="auto">会话内自动执行（高风险仍确认）</option>
            </select>
          </div>
          <div class="ssh-form-actions">
            <button type="button" id="ssh-ai-save" class="btn primary sm">保存</button>
            <button type="button" id="ssh-ai-clear-key" class="btn ghost sm">清除密钥</button>
            <span id="ssh-ai-config-msg" class="ssh-muted">密钥加密保存在本机</span>
          </div>
        </div>
        <div id="ssh-ai-messages" class="ssh-ai-messages">
          <div class="ssh-ai-empty" id="ssh-ai-empty">用自然语言告诉 AI 你想做什么。只读检查会自动执行；修改、删除、提交或需要决策时会向你确认，每条命令都会显示用途说明。</div>
        </div>
        <div class="ssh-ai-composer">
          <div class="ssh-ai-input-wrap">
            <textarea id="ssh-ai-input" rows="1" placeholder="例如：帮我看看磁盘占用，并清理超过 30 天的日志（先问我）" disabled></textarea>
            <button type="button" id="ssh-ai-send" class="ssh-ai-send-btn" title="发送（Enter）" aria-label="发送" disabled><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 19V5"/><path d="m5 12 7-7 7 7"/></svg></button>
          </div>
        </div>
      </aside>
    </div>
    <div id="ssh-files-panel" class="ssh-files-panel" hidden>
      <div class="ssh-files-card">
        <div class="ssh-files-card-head">
          <div><b>远程文件</b><span id="ssh-files-home" class="ssh-files-home"></span></div>
          <div class="self-files-actions">
            <button type="button" id="ssh-files-refresh" class="btn ghost sm">刷新</button>
            <button type="button" id="ssh-files-close" class="btn ghost sm">关闭</button>
          </div>
        </div>
        <div class="self-files">
          <div class="self-files-actions">
            <button type="button" id="ssh-files-up" class="btn ghost sm" disabled>上一级</button>
            <button type="button" id="ssh-files-mkdir" class="btn ghost sm">新建文件夹</button>
            <button type="button" id="ssh-files-upload" class="btn ghost sm">上传文件</button>
            <input id="ssh-files-input" type="file" multiple hidden />
          </div>
          <div class="self-files-path" id="ssh-files-path">/</div>
          <div class="self-files-drop" id="ssh-files-drop">拖拽文件到此处上传到当前目录</div>
          <div class="self-files-list" id="ssh-files-list"><div class="self-files-empty">未连接</div></div>
          <div class="ssh-files-progress" id="ssh-files-progress" hidden>
            <div class="ssh-files-progress-track"><div class="ssh-files-progress-bar" id="ssh-files-progress-bar"></div></div>
            <span id="ssh-files-progress-text"></span>
          </div>
          <p class="msg" id="ssh-files-msg"></p>
        </div>
      </div>
      <div class="ssh-files-dialog" id="ssh-files-dialog" hidden>
        <div class="ssh-files-dialog-card">
          <div class="ssh-files-dialog-title" id="ssh-files-dialog-title"></div>
          <div class="ssh-files-dialog-text" id="ssh-files-dialog-text"></div>
          <input id="ssh-files-dialog-input" class="form-control" hidden />
          <div class="ssh-files-dialog-actions">
            <button type="button" id="ssh-files-dialog-cancel" class="btn ghost sm">取消</button>
            <button type="button" id="ssh-files-dialog-ok" class="btn primary sm">确定</button>
          </div>
        </div>
      </div>
    </div>`;
  document.body.appendChild(root);

  let targetDisplayName = paramName || nodeId;
  const mainEl = q<HTMLElement>(root, ".ssh-main");
  const splitterEl = q<HTMLElement>(root, "#ssh-splitter");
  const statusEl = q<HTMLElement>(root, "#ssh-conn-status");
  const terminalLockEl = q<HTMLElement>(root, "#ssh-terminal-lock");
  const terminalTitleEl = q<HTMLElement>(root, "#ssh-terminal-title");
  const terminalEl = q<HTMLElement>(root, "#ssh-terminal");
  const terminalSearchEl = q<HTMLElement>(root, "#ssh-terminal-search");
  const searchInputEl = q<HTMLInputElement>(root, "#ssh-search-input");
  const searchCountEl = q<HTMLElement>(root, "#ssh-search-count");
  const searchPrevBtn = q<HTMLButtonElement>(root, "#ssh-search-prev");
  const searchNextBtn = q<HTMLButtonElement>(root, "#ssh-search-next");
  const searchCloseBtn = q<HTMLButtonElement>(root, "#ssh-search-close");
  const connectPanel = q<HTMLElement>(root, "#ssh-connect-panel");
  const connectTitle = q<HTMLElement>(root, "#ssh-connect-title");
  const connectHint = q<HTMLElement>(root, "#ssh-connect-hint");
  const connectMsg = q<HTMLElement>(root, "#ssh-connect-msg");
  const usernameInput = q<HTMLInputElement>(root, "#ssh-username");
  const authTypeSelect = q<HTMLSelectElement>(root, "#ssh-auth-type");
  const passwordRow = q<HTMLElement>(root, "#ssh-password-row");
  const passwordInput = q<HTMLInputElement>(root, "#ssh-password");
  const keyRow = q<HTMLElement>(root, "#ssh-key-row");
  const keyInput = q<HTMLTextAreaElement>(root, "#ssh-key");
  const passphraseRow = q<HTMLElement>(root, "#ssh-passphrase-row");
  const passphraseInput = q<HTMLInputElement>(root, "#ssh-passphrase");
  const saveProfileInput = q<HTMLInputElement>(root, "#ssh-save-profile");
  const profileTools = q<HTMLElement>(root, "#ssh-profile-tools");
  const clearProfileBtn = q<HTMLButtonElement>(root, "#ssh-clear-profile");
  const clearHostKeyBtn = q<HTMLButtonElement>(root, "#ssh-clear-hostkey");
  const connectSubmit = q<HTMLButtonElement>(root, "#ssh-connect-submit");
  const connectCancel = q<HTMLButtonElement>(root, "#ssh-connect-cancel");
  const hostKeyPanel = q<HTMLElement>(root, "#ssh-hostkey-panel");
  const hostKeyFp = q<HTMLElement>(root, "#ssh-hostkey-fp");
  const hostKeyMsg = q<HTMLElement>(root, "#ssh-hostkey-msg");
  const hostKeyTrust = q<HTMLButtonElement>(root, "#ssh-hostkey-trust");
  const hostKeyCancel = q<HTMLButtonElement>(root, "#ssh-hostkey-cancel");
  const reconnectBtn = q<HTMLButtonElement>(root, "#ssh-reconnect-btn");
  const filesBtn = q<HTMLButtonElement>(root, "#ssh-files-btn");
  const filesPanel = q<HTMLElement>(root, "#ssh-files-panel");
  const filesHomeEl = q<HTMLElement>(root, "#ssh-files-home");
  const filesRefreshBtn = q<HTMLButtonElement>(root, "#ssh-files-refresh");
  const filesCloseBtn = q<HTMLButtonElement>(root, "#ssh-files-close");
  const filesUpBtn = q<HTMLButtonElement>(root, "#ssh-files-up");
  const filesMkdirBtn = q<HTMLButtonElement>(root, "#ssh-files-mkdir");
  const filesUploadBtn = q<HTMLButtonElement>(root, "#ssh-files-upload");
  const filesInputEl = q<HTMLInputElement>(root, "#ssh-files-input");
  const filesPathEl = q<HTMLElement>(root, "#ssh-files-path");
  const filesDropEl = q<HTMLElement>(root, "#ssh-files-drop");
  const filesListEl = q<HTMLElement>(root, "#ssh-files-list");
  const filesProgressEl = q<HTMLElement>(root, "#ssh-files-progress");
  const filesProgressBar = q<HTMLElement>(root, "#ssh-files-progress-bar");
  const filesProgressText = q<HTMLElement>(root, "#ssh-files-progress-text");
  const filesMsgEl = q<HTMLElement>(root, "#ssh-files-msg");
  const filesDialogEl = q<HTMLElement>(root, "#ssh-files-dialog");
  const filesDialogTitle = q<HTMLElement>(root, "#ssh-files-dialog-title");
  const filesDialogText = q<HTMLElement>(root, "#ssh-files-dialog-text");
  const filesDialogInput = q<HTMLInputElement>(root, "#ssh-files-dialog-input");
  const filesDialogCancel = q<HTMLButtonElement>(root, "#ssh-files-dialog-cancel");
  const filesDialogOk = q<HTMLButtonElement>(root, "#ssh-files-dialog-ok");
  const aiConfigPanel = q<HTMLElement>(root, "#ssh-ai-config");
  const aiProviderSelect = q<HTMLSelectElement>(root, "#ssh-ai-provider");
  const aiProviderHint = q<HTMLElement>(root, "#ssh-ai-provider-hint");
  const aiBaseInput = q<HTMLInputElement>(root, "#ssh-ai-base");
  const aiModelInput = q<HTMLInputElement>(root, "#ssh-ai-model");
  const aiKeyInput = q<HTMLInputElement>(root, "#ssh-ai-key");
  const aiModeSelect = q<HTMLSelectElement>(root, "#ssh-ai-mode");
  const aiSaveBtn = q<HTMLButtonElement>(root, "#ssh-ai-save");
  const aiClearKeyBtn = q<HTMLButtonElement>(root, "#ssh-ai-clear-key");
  const aiConfigMsg = q<HTMLElement>(root, "#ssh-ai-config-msg");
  const aiMessages = q<HTMLElement>(root, "#ssh-ai-messages");
  const aiEmpty = q<HTMLElement>(root, "#ssh-ai-empty");
  const aiInput = q<HTMLTextAreaElement>(root, "#ssh-ai-input");
  const aiSend = q<HTMLButtonElement>(root, "#ssh-ai-send");
  const aiStop = q<HTMLButtonElement>(root, "#ssh-ai-stop");
  const aiDot = q<HTMLElement>(root, "#ssh-ai-dot");
  const aiClearBtn = q<HTMLButtonElement>(root, "#ssh-ai-clear");
  const aiSettingsToggle = q<HTMLButtonElement>(root, "#ssh-ai-settings-toggle");
  const terminalMenuEl = document.createElement("div");
  terminalMenuEl.className = "ssh-terminal-menu";
  terminalMenuEl.hidden = true;
  root.appendChild(terminalMenuEl);

  // Submit on Enter only when the IME is not composing. Chinese/Japanese input
  // uses Enter to confirm candidates; Safari/WKWebView may fire the confirming
  // keydown right after compositionend, so keep a short post-composition guard.
  function bindComposerEnter(el: HTMLInputElement | HTMLTextAreaElement, onSubmit: () => void): void {
    let composing = false;
    let clearTimer: number | undefined;
    const clearGuardLater = () => {
      if (clearTimer !== undefined) window.clearTimeout(clearTimer);
      clearTimer = window.setTimeout(() => {
        composing = false;
        clearTimer = undefined;
      }, 50);
    };
    const isComposingEvent = (e: KeyboardEvent): boolean =>
      composing || e.isComposing || e.keyCode === 229 || e.key === "Process";
    el.addEventListener("compositionstart", () => {
      composing = true;
      if (clearTimer !== undefined) {
        window.clearTimeout(clearTimer);
        clearTimer = undefined;
      }
    });
    el.addEventListener("compositionend", clearGuardLater);
    el.addEventListener("blur", () => {
      composing = false;
      if (clearTimer !== undefined) {
        window.clearTimeout(clearTimer);
        clearTimer = undefined;
      }
    });
    el.addEventListener("keydown", (event) => {
      const e = event as KeyboardEvent;
      if (e.key !== "Enter" || e.shiftKey) return;
      if (isComposingEvent(e)) return;
      e.preventDefault();
      onSubmit();
    });
  }

  let targetNode: NetNode | undefined;
  let localTarget = false;
  let localSSHPort = 22;
  let host = "";
  let sshPort = 0;
  let platform = "";
  let sessionId = "";
  let closed = false;
  let manualClose = false;
  let reconnecting = false;
  let reconnectAttempt = 0;
  let reconnectTimer: number | undefined;
  let afterSeq = 0;
  let pollAbort: AbortController | null = null;
  let term: Terminal | null = null;
  let fit: FitAddon | null = null;
  let searchAddon: SearchAddon | null = null;
  let statusFlashTimer: number | undefined;
  let aiConfig: SSHAIConfig = { baseUrl: "", model: "", apiKey: "", approvalMode: "smart", configured: false };
  let savedAIConfig: SSHAIConfig = { baseUrl: "", model: "", apiKey: "", approvalMode: "smart", configured: false };
  let aiKeyTouched = false;
  let aiBusy = false;
  let terminalLocked = false;
  interface AICommandCard {
    card: HTMLElement;
    output: HTMLElement;
    outputWrap: HTMLElement;
    toggleBtn: HTMLButtonElement;
    copyOutputBtn: HTMLButtonElement;
    rerunBtn: HTMLButtonElement;
    status: HTMLElement;
    meta: HTMLElement;
    text: string;
    command: string;
    purpose: string;
  }
  interface AIApprovalCardRef {
    card: HTMLElement;
    purpose: string;
    command: string;
    converted: boolean;
    resolved?: string;
  }
  interface AIQuestionCardRef {
    card: HTMLElement;
    question: string;
    context: string;
    resolved?: string;
  }
  const commandCards = new Map<string, AICommandCard>();
  const approvalCards = new Map<string, AIApprovalCardRef>();
  const questionCards = new Map<string, AIQuestionCardRef>();
  let aiAutoScroll = true;
  let streamingAssistantEl: HTMLElement | null = null;
  let streamingAssistantText = "";
  const terminalOutputQueue: Uint8Array[] = [];
  let terminalOutputBytes = 0;
  let terminalOutputReset = false;
  let pendingCreds: Partial<SSHSessionReq> = {};
  let pendingHostFingerprint = "";

  // Resizable AI panel: CSS grid keeps the terminal flexible and drives the AI
  // pane width through --ssh-ai-width. The preference is local to the browser.
  const AI_WIDTH_KEY = "ssh_ai_pane_width";
  const AI_PANE_MIN = 260;
  const TERMINAL_PANE_MIN = 280;
  const SPLITTER_WIDTH = 1;
  let aiWidthPref = 380;
  try {
    const saved = Number(localStorage.getItem(AI_WIDTH_KEY));
    if (Number.isFinite(saved) && saved > 0) aiWidthPref = saved;
  } catch { /* ignore */ }
  function clampAIWidth(width: number): number {
    const max = Math.max(AI_PANE_MIN, mainEl.clientWidth - TERMINAL_PANE_MIN - SPLITTER_WIDTH);
    return Math.min(Math.max(Math.round(width), AI_PANE_MIN), max);
  }
  function applyAIWidth(width: number, persist = false): void {
    const clamped = clampAIWidth(width);
    aiWidthPref = clamped;
    root.style.setProperty("--ssh-ai-width", `${clamped}px`);
    if (persist) {
      try { localStorage.setItem(AI_WIDTH_KEY, String(clamped)); } catch { /* ignore */ }
    }
  }
  applyAIWidth(aiWidthPref);
  let resizingAI = false;
  const endAIResize = (e?: PointerEvent) => {
    if (!resizingAI) return;
    resizingAI = false;
    splitterEl.classList.remove("dragging");
    document.body.classList.remove("ssh-resizing");
    if (e && typeof e.pointerId === "number") {
      try { splitterEl.releasePointerCapture(e.pointerId); } catch { /* ignore */ }
    }
    try { localStorage.setItem(AI_WIDTH_KEY, String(aiWidthPref)); } catch { /* ignore */ }
  };
  splitterEl.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || window.matchMedia("(max-width: 760px)").matches) return;
    e.preventDefault();
    resizingAI = true;
    splitterEl.classList.add("dragging");
    document.body.classList.add("ssh-resizing");
    try { splitterEl.setPointerCapture(e.pointerId); } catch { /* ignore */ }
  });
  splitterEl.addEventListener("pointermove", (e) => {
    if (!resizingAI) return;
    const rect = mainEl.getBoundingClientRect();
    applyAIWidth(rect.right - e.clientX - SPLITTER_WIDTH / 2);
    try { fit?.fit(); } catch { /* ignore */ }
  });
  splitterEl.addEventListener("pointerup", endAIResize);
  splitterEl.addEventListener("pointercancel", endAIResize);
  splitterEl.addEventListener("lostpointercapture", () => endAIResize());
  splitterEl.addEventListener("dblclick", () => {
    applyAIWidth(380, true);
    try { fit?.fit(); } catch { /* ignore */ }
  });
  splitterEl.addEventListener("keydown", (e) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    const current = parseFloat(getComputedStyle(root).getPropertyValue("--ssh-ai-width")) || aiWidthPref;
    applyAIWidth(current + (e.key === "ArrowLeft" ? 24 : -24), true);
    try { fit?.fit(); } catch { /* ignore */ }
  });
  window.addEventListener("resize", () => {
    applyAIWidth(aiWidthPref);
    try { fit?.fit(); } catch { /* ignore */ }
  });

  // macOS hidden-inset titlebar: report interactive header controls to the
  // native AppKit drag overlay so blank/title space drags the window while
  // buttons stay clickable, and align header content with the traffic lights.
  interface MacDragRect { x: number; y: number; width: number; height: number; }
  let macDragSyncTimer: number | undefined;
  let macDragSyncBusy = false;
  let macDragSyncDirty = false;

  function currentMacHeaderHeight(): number {
    const head = root.querySelector<HTMLElement>(".ssh-pane-head");
    const height = head ? head.getBoundingClientRect().height : 0;
    return Number.isFinite(height) && height > 0 ? height : 44;
  }

  function collectMacDragExclusions(headerHeight: number): MacDragRect[] {
    const rects: MacDragRect[] = [];
    const els = root.querySelectorAll<HTMLElement>(
      ".ssh-pane-head button, .ssh-pane-head a, .ssh-pane-head input, .ssh-pane-head select, .ssh-pane-head textarea, .ssh-pane-head [role='button']",
    );
    for (const el of Array.from(els)) {
      if (el.hidden || el.getClientRects().length === 0) continue;
      const r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) continue;
      if (r.bottom <= 0 || r.top >= headerHeight) continue;
      rects.push({
        x: Math.floor(r.left) - 4,
        y: Math.floor(r.top) - 4,
        width: Math.ceil(r.width) + 8,
        height: Math.ceil(r.height) + 8,
      });
    }
    return rects;
  }

  async function flushMacDragRegions(): Promise<void> {
    if (!isMacShell || !nid || !nodeId) return;
    if (macDragSyncBusy) {
      macDragSyncDirty = true;
      return;
    }
    macDragSyncBusy = true;
    try {
      do {
        macDragSyncDirty = false;
        const headerHeight = currentMacHeaderHeight();
        const rects = collectMacDragExclusions(headerHeight);
        const res = await fetch("/desktop/ssh/drag-regions", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ nid, node: nodeId, height: headerHeight, rects }),
        });
        if (!res.ok) break;
      } while (macDragSyncDirty);
    } catch { /* ignore non-desktop or transient errors */ } finally {
      macDragSyncBusy = false;
    }
  }

  function scheduleMacDragRegions(): void {
    if (!isMacShell) return;
    if (macDragSyncTimer !== undefined) window.clearTimeout(macDragSyncTimer);
    macDragSyncTimer = window.setTimeout(() => {
      macDragSyncTimer = undefined;
      void flushMacDragRegions();
    }, 40);
  }

  async function syncMacTitlebarCenter(): Promise<void> {
    if (!isMacShell || !nid || !nodeId) return;
    try {
      const query = new URLSearchParams({ nid, node: nodeId });
      const res = await fetch(`/desktop/ssh/titlebar?${query.toString()}`, { cache: "no-store" });
      if (!res.ok) return;
      const data = await res.json() as { centerY?: number };
      const centerY = Number(data.centerY);
      if (Number.isFinite(centerY) && centerY >= 12 && centerY <= 36) {
        document.documentElement.style.setProperty("--ssh-titlebar-center", `${centerY.toFixed(2)}px`);
        scheduleMacDragRegions();
      }
    } catch { /* ignore */ }
  }

  function setupMacTitlebarBridge(): void {
    if (!isMacShell) return;
    const headers = Array.from(root.querySelectorAll<HTMLElement>(".ssh-pane-head"));
    window.addEventListener("resize", scheduleMacDragRegions);
    if (typeof ResizeObserver !== "undefined") {
      const ro = new ResizeObserver(scheduleMacDragRegions);
      ro.observe(root);
      for (const header of headers) ro.observe(header);
    }
    if (typeof MutationObserver !== "undefined") {
      const mo = new MutationObserver(scheduleMacDragRegions);
      for (const header of headers) {
        mo.observe(header, { attributes: true, childList: true, subtree: true, attributeFilter: ["hidden", "class", "style"] });
      }
    }
    scheduleMacDragRegions();
    void syncMacTitlebarCenter();
  }
  setupMacTitlebarBridge();

  function setStatus(text: string, cls = ""): void {
    statusEl.textContent = text;
    statusEl.className = "ssh-status" + (cls ? " " + cls : "");
  }

  function updateTerminalTitle(mode: "idle" | "connected" | "disconnected" | "failed" = "idle"): void {
    terminalTitleEl.textContent = "";
    const prefix = document.createElement("span");
    prefix.textContent = mode === "connected" ? "已连接到 " : mode === "disconnected" ? "已断开 · " : mode === "failed" ? "连接失败 · " : "SSH · ";
    const name = document.createElement("b");
    name.textContent = targetDisplayName || host || nodeId;
    terminalTitleEl.appendChild(prefix);
    terminalTitleEl.appendChild(name);
    if (host && sshPort) {
      const addr = document.createElement("span");
      addr.className = "ssh-terminal-addr";
      addr.textContent = ` (${host}:${sshPort})`;
      terminalTitleEl.appendChild(addr);
    }
  }
  updateTerminalTitle("idle");

  function setConnectVisible(visible: boolean, title = "连接远程 SSH", hint = ""): void {
    connectPanel.hidden = !visible;
    if (visible) {
      connectTitle.textContent = title;
      connectHint.textContent = hint || "登录凭证仅保存在本机，不会上传到协调服务端或 AI 模型。";
      connectMsg.textContent = "";
      connectMsg.className = "msg";
      connectSubmit.disabled = false;
      connectSubmit.textContent = "连接";
    }
  }

  function syncAuthFields(): void {
    const useKey = authTypeSelect.value === "key";
    passwordRow.hidden = useKey;
    keyRow.hidden = !useKey;
    passphraseRow.hidden = !useKey;
  }
  authTypeSelect.addEventListener("change", syncAuthFields);
  syncAuthFields();

  function applyProfile(profile: SSHProfileInfo | null): void {
    const savedCreds = !!(profile?.hasPassword || profile?.hasKey);
    const savedHostKey = !!(profile?.hasHostKey && profile?.hostKey);
    profileTools.hidden = !(savedCreds || savedHostKey);
    clearProfileBtn.hidden = !savedCreds;
    clearHostKeyBtn.hidden = !savedHostKey;
    if (!profile) return;
    usernameInput.value = profile.username || "";
    if (profile.authType === "key" || profile.hasKey) authTypeSelect.value = "key";
    else if (profile.hasPassword) authTypeSelect.value = "password";
    syncAuthFields();
    let note = root.querySelector<HTMLElement>("#ssh-profile-note");
    if (savedCreds || savedHostKey) {
      if (!note) {
        note = document.createElement("p");
        note.id = "ssh-profile-note";
        note.className = "ssh-muted";
        connectHint.textContent = "";
        connectHint.appendChild(note);
      }
      note.textContent = "已加密保存该设备的" + (savedCreds ? "登录配置" : "") + (savedCreds && savedHostKey ? "与" : "") + (savedHostKey ? "主机指纹" : "");
    } else if (note) {
      note.remove();
    }
  }

  function connectAvailable(): boolean {
    return !!(backend.openSSHSession && backend.sshEvents && backend.sshInput && backend.sshResize);
  }

  // ── SFTP remote file panel ────────────────────────────────────
  const SFTP_FOLDER_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>';
  const SFTP_FILE_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M14 2H7a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V7Z"/><path d="M14 2v5h5"/></svg>';
  let sftpEntries: SSHFileEntry[] = [];
  let sftpPath = "";
  let sftpParent = "";
  let sftpHome = "";
  let sftpLoading = false;
  let sftpUploading = false;
  let filesDialogResolver: ((value: string | null) => void) | null = null;

  function setFilesMessage(text: string, err = false): void {
    filesMsgEl.className = "msg" + (err ? " err" : "");
    filesMsgEl.textContent = text;
  }

  function formatSFTPBytes(bytes: number): string {
    const n = Number(bytes) || 0;
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
    return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  }

  function formatSFTPTime(sec: number): string {
    if (!sec) return "";
    const d = new Date(sec * 1000);
    if (Number.isNaN(d.getTime())) return "";
    const pad = (v: number) => String(v).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }

  function setFilesProgress(visible: boolean, percent = 0, text = ""): void {
    filesProgressEl.hidden = !visible;
    filesProgressBar.style.width = `${Math.max(0, Math.min(100, percent))}%`;
    filesProgressText.textContent = text;
  }

  function closeFilesDialog(value: string | null): void {
    if (!filesDialogResolver) return;
    const resolve = filesDialogResolver;
    filesDialogResolver = null;
    filesDialogEl.hidden = true;
    resolve(value);
  }

  function openFilesDialog(opts: {
    title: string;
    text?: string;
    input?: boolean;
    initial?: string;
    okText?: string;
    danger?: boolean;
  }): Promise<string | null> {
    return new Promise((resolve) => {
      if (filesDialogResolver) closeFilesDialog(null);
      filesDialogResolver = resolve;
      filesDialogTitle.textContent = opts.title;
      filesDialogText.textContent = opts.text || "";
      filesDialogText.hidden = !opts.text;
      filesDialogInput.hidden = !opts.input;
      filesDialogInput.value = opts.initial || "";
      filesDialogOk.textContent = opts.okText || "确定";
      filesDialogOk.className = opts.danger ? "btn danger sm" : "btn primary sm";
      filesDialogEl.hidden = false;
      if (opts.input) {
        filesDialogInput.focus();
        filesDialogInput.select();
      } else {
        filesDialogOk.focus();
      }
    });
  }

  filesDialogOk.addEventListener("click", () => {
    if (!filesDialogInput.hidden) {
      const value = filesDialogInput.value.trim();
      if (!value) {
        filesDialogInput.focus();
        return;
      }
      closeFilesDialog(value);
    } else {
      closeFilesDialog("");
    }
  });
  filesDialogCancel.addEventListener("click", () => closeFilesDialog(null));
  filesDialogInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      filesDialogOk.click();
    } else if (e.key === "Escape") {
      e.preventDefault();
      closeFilesDialog(null);
    }
  });
  filesDialogEl.addEventListener("mousedown", (e) => {
    if (e.target === filesDialogEl) closeFilesDialog(null);
  });

  function sftpReady(): boolean {
    return !!sessionId && !closed && !sftpLoading && !sftpUploading;
  }

  function updateFilesButtons(): void {
    const connected = !!sessionId && !closed;
    const ready = sftpReady();
    filesUpBtn.disabled = !ready || !sftpParent;
    filesMkdirBtn.disabled = !ready;
    filesUploadBtn.disabled = !ready;
    filesInputEl.disabled = !ready;
    filesRefreshBtn.disabled = !connected || sftpLoading || sftpUploading;
    filesDropEl.classList.toggle("busy", sftpUploading);
  }

  function renderSFTPFiles(): void {
    filesPathEl.textContent = sftpPath || "/";
    filesPathEl.title = sftpPath || "/";
    filesHomeEl.textContent = sftpHome ? `主目录：${sftpHome}` : "";
    filesUpBtn.disabled = !sftpReady() || !sftpParent;
    if (!sessionId || closed) {
      const empty = document.createElement("div");
      empty.className = "self-files-empty";
      empty.textContent = "请先连接 SSH 会话";
      filesListEl.replaceChildren(empty);
      return;
    }
    if (!sftpEntries.length) {
      const empty = document.createElement("div");
      empty.className = "self-files-empty";
      empty.textContent = sftpLoading ? "正在读取目录…" : "此文件夹为空";
      filesListEl.replaceChildren(empty);
      return;
    }
    const rows: HTMLElement[] = [];
    for (const entry of sftpEntries) {
      const row = document.createElement("div");
      row.className = "self-file-row";
      const nameEl: HTMLElement = entry.isDir ? document.createElement("button") : document.createElement("span");
      nameEl.className = "self-file-name" + (entry.isDir ? " self-file-dir" : "");
      if (entry.isDir) (nameEl as HTMLButtonElement).type = "button";
      const icon = document.createElement("span");
      icon.innerHTML = entry.isDir ? SFTP_FOLDER_ICON : SFTP_FILE_ICON;
      icon.style.display = "inline-flex";
      const label = document.createElement("span");
      label.textContent = entry.name + (entry.isSymlink ? " ↗" : "");
      nameEl.appendChild(icon);
      nameEl.appendChild(label);
      if (entry.isDir) {
        nameEl.addEventListener("click", () => { void loadSFTPFiles(entry.path); });
      }
      const meta = document.createElement("span");
      meta.className = "self-file-meta";
      const time = formatSFTPTime(entry.modTime);
      meta.textContent = entry.isDir ? "文件夹" + (time ? " · " + time : "") : formatSFTPBytes(entry.size) + (time ? " · " + time : "");
      meta.title = time;
      const actions = document.createElement("div");
      actions.className = "self-file-actions";
      if (!entry.isDir) {
        const dl = document.createElement("button");
        dl.type = "button";
        dl.textContent = "下载";
        dl.disabled = !sftpReady();
        dl.addEventListener("click", () => { void downloadSFTPEntry(entry); });
        actions.appendChild(dl);
      }
      const renameBtn = document.createElement("button");
      renameBtn.type = "button";
      renameBtn.textContent = "重命名";
      renameBtn.disabled = !sftpReady();
      renameBtn.addEventListener("click", () => { void renameSFTPEntry(entry); });
      actions.appendChild(renameBtn);
      const deleteBtn = document.createElement("button");
      deleteBtn.type = "button";
      deleteBtn.textContent = "删除";
      deleteBtn.disabled = !sftpReady();
      deleteBtn.addEventListener("click", () => { void deleteSFTPEntry(entry); });
      actions.appendChild(deleteBtn);
      row.appendChild(nameEl);
      row.appendChild(meta);
      row.appendChild(actions);
      rows.push(row);
    }
    filesListEl.replaceChildren(...rows);
  }

  async function loadSFTPFiles(targetPath = sftpPath, quiet = false): Promise<void> {
    if (!sessionId || closed) {
      sftpEntries = [];
      sftpParent = "";
      updateFilesButtons();
      renderSFTPFiles();
      if (!quiet) setFilesMessage("请先连接 SSH 会话");
      return;
    }
    if (!backend.sshSFTPList) {
      setFilesMessage("当前版本不支持 SFTP 文件管理", true);
      return;
    }
    if (sftpLoading) return;
    sftpLoading = true;
    updateFilesButtons();
    if (!quiet) setFilesMessage("正在读取目录…");
    if (!sftpEntries.length) renderSFTPFiles();
    try {
      const list = await backend.sshSFTPList({ sessionId, path: targetPath || "" });
      sftpPath = list.path || targetPath || "";
      sftpParent = list.parent || "";
      sftpHome = list.home || "";
      sftpEntries = list.entries || [];
      if (!quiet) setFilesMessage("");
    } catch (e) {
      setFilesMessage("读取目录失败：" + errText(e), true);
    } finally {
      sftpLoading = false;
      updateFilesButtons();
      renderSFTPFiles();
    }
  }

  async function downloadSFTPEntry(entry: SSHFileEntry): Promise<void> {
    if (!sessionId || !backend.sshSFTPDownload) return;
    setFilesMessage(`正在下载 ${entry.name}…`);
    try {
      const blob = await backend.sshSFTPDownload({ sessionId, path: entry.path });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = entry.name;
      document.body.appendChild(a);
      a.click();
      a.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      setFilesMessage(`已下载 ${entry.name}`);
    } catch (e) {
      setFilesMessage("下载失败：" + errText(e), true);
    }
  }

  async function renameSFTPEntry(entry: SSHFileEntry): Promise<void> {
    if (!sessionId || !backend.sshSFTPRename) return;
    const name = await openFilesDialog({
      title: "重命名",
      text: `将「${entry.name}」重命名为：`,
      input: true,
      initial: entry.name,
      okText: "重命名",
    });
    if (!name || name === entry.name) return;
    try {
      await backend.sshSFTPRename({ sessionId, path: entry.path, name });
      await loadSFTPFiles(sftpPath, true);
      setFilesMessage(`已重命名为 ${name}`);
    } catch (e) {
      setFilesMessage("重命名失败：" + errText(e), true);
    }
  }

  async function deleteSFTPEntry(entry: SSHFileEntry): Promise<void> {
    if (!sessionId || !backend.sshSFTPDelete) return;
    const ok = await openFilesDialog({
      title: "删除",
      text: entry.isDir
        ? `确定删除文件夹「${entry.name}」及其内部所有内容吗？`
        : `确定删除文件「${entry.name}」吗？`,
      okText: "删除",
      danger: true,
    });
    if (ok === null) return;
    try {
      await backend.sshSFTPDelete({ sessionId, path: entry.path, recursive: entry.isDir });
      await loadSFTPFiles(sftpPath, true);
      setFilesMessage(`已删除 ${entry.name}`);
    } catch (e) {
      setFilesMessage("删除失败：" + errText(e), true);
    }
  }

  async function uploadSFTPFiles(files: File[]): Promise<void> {
    if (!files.length || sftpUploading) return;
    if (!sessionId || closed) {
      setFilesMessage("请先连接 SSH 会话", true);
      return;
    }
    if (!backend.sshSFTPUpload) {
      setFilesMessage("当前版本不支持 SFTP 上传", true);
      return;
    }
    sftpUploading = true;
    updateFilesButtons();
    renderSFTPFiles();
    let uploaded = 0;
    const errors: string[] = [];
    try {
      for (let i = 0; i < files.length; i++) {
        const file = files[i];
        const existing = sftpEntries.find((e) => e.name === file.name);
        if (existing?.isDir) {
          errors.push(`${file.name}：存在同名文件夹`);
          continue;
        }
        let overwrite = false;
        if (existing) {
          const ok = await openFilesDialog({
            title: "覆盖文件",
            text: `目标目录已存在「${file.name}」，是否覆盖？`,
            okText: "覆盖",
            danger: true,
          });
          if (ok === null) continue;
          overwrite = true;
        }
        setFilesProgress(true, 0, `正在上传 ${i + 1}/${files.length}：${file.name}`);
        try {
          await backend.sshSFTPUpload({
            sessionId,
            dir: sftpPath,
            name: file.name,
            file,
            overwrite,
            onProgress: (loaded, total) => {
              const pct = total > 0 ? Math.round((loaded / total) * 100) : 100;
              setFilesProgress(true, pct, `正在上传 ${i + 1}/${files.length}：${file.name} ${pct}%`);
            },
          });
          uploaded++;
        } catch (e) {
          const msg = errText(e);
          if (msg.includes("已存在") && !overwrite) {
            const ok = await openFilesDialog({
              title: "覆盖文件",
              text: `目标目录已存在「${file.name}」，是否覆盖？`,
              okText: "覆盖",
              danger: true,
            });
            if (ok === null) continue;
            try {
              await backend.sshSFTPUpload({
                sessionId,
                dir: sftpPath,
                name: file.name,
                file,
                overwrite: true,
                onProgress: (loaded, total) => {
                  const pct = total > 0 ? Math.round((loaded / total) * 100) : 100;
                  setFilesProgress(true, pct, `正在上传 ${i + 1}/${files.length}：${file.name} ${pct}%`);
                },
              });
              uploaded++;
            } catch (retryErr) {
              errors.push(`${file.name}：${errText(retryErr)}`);
            }
          } else {
            errors.push(`${file.name}：${msg}`);
          }
        }
      }
    } finally {
      sftpUploading = false;
      filesInputEl.value = "";
      setFilesProgress(false);
      updateFilesButtons();
      await loadSFTPFiles(sftpPath, true);
      if (errors.length) setFilesMessage(`部分上传失败：${errors.join("；")}`, true);
      else if (uploaded) setFilesMessage(`已上传 ${uploaded} 个文件`);
    }
  }

  function setFilesPanelVisible(visible: boolean): void {
    filesPanel.hidden = !visible;
    if (visible) {
      void loadSFTPFiles(sftpPath);
    } else if (filesDialogResolver) {
      closeFilesDialog(null);
    }
  }

  filesBtn.addEventListener("click", () => {
    setFilesPanelVisible(filesPanel.hidden);
  });
  filesCloseBtn.addEventListener("click", () => setFilesPanelVisible(false));
  filesRefreshBtn.addEventListener("click", () => { void loadSFTPFiles(sftpPath); });
  filesUpBtn.addEventListener("click", () => { if (sftpParent) void loadSFTPFiles(sftpParent); });
  filesMkdirBtn.addEventListener("click", async () => {
    if (!sessionId || !backend.sshSFTPMkdir) return;
    const name = await openFilesDialog({
      title: "新建文件夹",
      text: `在 ${sftpPath || "/"} 下创建文件夹：`,
      input: true,
      okText: "创建",
    });
    if (!name) return;
    try {
      await backend.sshSFTPMkdir({ sessionId, path: sftpPath, name });
      await loadSFTPFiles(sftpPath, true);
      setFilesMessage(`已创建文件夹 ${name}`);
    } catch (e) {
      setFilesMessage("新建文件夹失败：" + errText(e), true);
    }
  });
  filesUploadBtn.addEventListener("click", () => filesInputEl.click());
  filesInputEl.addEventListener("change", () => {
    const files = Array.from(filesInputEl.files || []);
    void uploadSFTPFiles(files);
  });
  filesDropEl.addEventListener("dragenter", (e) => { e.preventDefault(); e.stopPropagation(); filesDropEl.classList.add("dragover"); });
  filesDropEl.addEventListener("dragover", (e) => { e.preventDefault(); e.stopPropagation(); filesDropEl.classList.add("dragover"); });
  filesDropEl.addEventListener("dragleave", (e) => { e.stopPropagation(); filesDropEl.classList.remove("dragover"); });
  filesDropEl.addEventListener("drop", (e) => {
    e.preventDefault();
    e.stopPropagation();
    filesDropEl.classList.remove("dragover");
    const files = Array.from(e.dataTransfer?.files || []);
    void uploadSFTPFiles(files);
  });

  function onSSHConnectionChangedForFiles(connected: boolean): void {
    if (!filesPanel.hidden) {
      if (!connected) {
        if (filesDialogResolver) closeFilesDialog(null);
        sftpEntries = [];
        sftpParent = "";
        setFilesMessage("SSH 连接已断开", true);
        updateFilesButtons();
        renderSFTPFiles();
      } else {
        void loadSFTPFiles(sftpPath, true);
      }
    }
  }

  const TERMINAL_FONT_KEY = "ssh_terminal_font_size";
  const DEFAULT_TERMINAL_FONT_SIZE = 13;
  let terminalFontSize = DEFAULT_TERMINAL_FONT_SIZE;
  try {
    const saved = Number(localStorage.getItem(TERMINAL_FONT_KEY));
    if (Number.isFinite(saved)) terminalFontSize = Math.min(20, Math.max(10, Math.round(saved)));
  } catch { /* ignore */ }

  function flashStatus(text: string, cls = "warn"): void {
    const prevText = statusEl.textContent || "";
    const prevClass = statusEl.className;
    setStatus(text, cls);
    if (statusFlashTimer !== undefined) window.clearTimeout(statusFlashTimer);
    statusFlashTimer = window.setTimeout(() => {
      statusFlashTimer = undefined;
      if (statusEl.textContent === text) {
        statusEl.textContent = prevText;
        statusEl.className = prevClass;
      }
    }, 1600);
  }

  async function copyTextToClipboard(text: string): Promise<boolean> {
    if (!text) return false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch { /* fall through */ }
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      ta.style.pointerEvents = "none";
      root.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      ta.remove();
      return ok;
    } catch {
      return false;
    }
  }

  async function readClipboardText(): Promise<string | null> {
    try {
      if (navigator.clipboard?.readText) return await navigator.clipboard.readText();
    } catch { /* ignore */ }
    return null;
  }

  function sendTerminalInput(data: string): void {
    if (!data || !sessionId || closed || terminalLocked || !backend.sshInput) return;
    void backend.sshInput({ sessionId, data }).catch(() => {});
  }

  async function copyTerminalSelection(): Promise<void> {
    const sel = term?.getSelection() || "";
    if (!sel) { flashStatus("没有选中的终端内容"); return; }
    const ok = await copyTextToClipboard(sel);
    if (ok) {
      term?.clearSelection();
      flashStatus("已复制终端内容", "ok");
    } else {
      flashStatus("复制失败：剪贴板不可用");
    }
  }

  async function pasteIntoTerminal(): Promise<void> {
    if (terminalLocked) { flashStatus("AI 执行中，终端输入已锁定"); return; }
    const text = await readClipboardText();
    if (text === null) { flashStatus("粘贴失败：无法读取剪贴板"); return; }
    if (!text) return;
    sendTerminalInput(text);
  }

  function setTerminalFontSize(size: number): void {
    const clamped = Math.min(20, Math.max(10, Math.round(size)));
    terminalFontSize = clamped;
    try { localStorage.setItem(TERMINAL_FONT_KEY, String(clamped)); } catch { /* ignore */ }
    if (term) {
      term.options.fontSize = clamped;
      try { fit?.fit(); } catch { /* ignore */ }
    }
  }
  function adjustTerminalFontSize(delta: number): void {
    setTerminalFontSize(terminalFontSize + delta);
    flashStatus(`终端字号：${terminalFontSize}`, "ok");
  }

  function clearTerminalScreen(): void {
    term?.clear();
    term?.focus();
  }

  const SEARCH_DECORATIONS = {
    matchBackground: "#344763",
    matchBorder: "#5b7fb5",
    matchOverviewRuler: "#5b7fb5",
    activeMatchBackground: "#c9a227",
    activeMatchBorder: "#f5c76b",
    activeMatchColorOverviewRuler: "#f5c76b",
  };
  function runTerminalSearch(backwards = false, incremental = false): void {
    if (!searchAddon || !term) return;
    const query = searchInputEl.value;
    if (!query) {
      searchAddon.clearDecorations();
      searchCountEl.textContent = "";
      return;
    }
    const options = { incremental, decorations: SEARCH_DECORATIONS };
    const found = backwards ? searchAddon.findPrevious(query, options) : searchAddon.findNext(query, options);
    if (!found) searchCountEl.textContent = "0";
  }
  function openTerminalSearch(): void {
    if (!term) return;
    terminalSearchEl.hidden = false;
    searchInputEl.focus();
    searchInputEl.select();
    if (searchInputEl.value.trim()) runTerminalSearch(false, true);
  }
  function closeTerminalSearch(): void {
    if (terminalSearchEl.hidden) return;
    terminalSearchEl.hidden = true;
    searchAddon?.clearDecorations();
    searchCountEl.textContent = "";
    term?.focus();
  }
  searchInputEl.addEventListener("input", () => runTerminalSearch(false, true));
  searchInputEl.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      runTerminalSearch(e.shiftKey);
    } else if (e.key === "Escape") {
      e.preventDefault();
      closeTerminalSearch();
    }
  });
  searchInputEl.addEventListener("blur", () => searchAddon?.clearActiveDecoration());
  for (const btn of [searchPrevBtn, searchNextBtn, searchCloseBtn]) {
    btn.addEventListener("mousedown", (e) => e.preventDefault());
  }
  searchPrevBtn.addEventListener("click", () => { runTerminalSearch(true); searchInputEl.focus(); });
  searchNextBtn.addEventListener("click", () => { runTerminalSearch(false); searchInputEl.focus(); });
  searchCloseBtn.addEventListener("click", () => closeTerminalSearch());

  function hideTerminalMenu(): void {
    terminalMenuEl.hidden = true;
  }
  function buildTerminalMenu(): void {
    terminalMenuEl.innerHTML = "";
    const items: Array<{ action: string; label: string }> = [
      { action: "copy", label: "复制" },
      { action: "paste", label: "粘贴" },
      { action: "selectAll", label: "全选" },
      { action: "search", label: "搜索" },
      { action: "clear", label: "清屏" },
    ];
    for (const item of items) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.dataset.action = item.action;
      btn.textContent = item.label;
      btn.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        hideTerminalMenu();
        switch (item.action) {
          case "copy": void copyTerminalSelection(); break;
          case "paste": void pasteIntoTerminal(); break;
          case "selectAll": term?.selectAll(); break;
          case "search": openTerminalSearch(); break;
          case "clear": clearTerminalScreen(); break;
        }
      });
      terminalMenuEl.appendChild(btn);
    }
  }
  buildTerminalMenu();
  function showTerminalMenu(x: number, y: number): void {
    if (!term) return;
    for (const btn of Array.from(terminalMenuEl.querySelectorAll<HTMLButtonElement>("button"))) {
      const action = btn.dataset.action;
      if (action === "copy") btn.disabled = !term.hasSelection();
      else if (action === "paste") btn.disabled = !sessionId || closed || terminalLocked;
      else if (action === "selectAll" || action === "clear" || action === "search") btn.disabled = false;
    }
    terminalMenuEl.hidden = false;
    const rect = terminalMenuEl.getBoundingClientRect();
    const left = Math.min(Math.max(4, x), Math.max(4, window.innerWidth - rect.width - 4));
    const top = Math.min(Math.max(4, y), Math.max(4, window.innerHeight - rect.height - 4));
    terminalMenuEl.style.left = `${left}px`;
    terminalMenuEl.style.top = `${top}px`;
  }
  terminalEl.addEventListener("contextmenu", (e) => {
    if (!term) return;
    e.preventDefault();
    showTerminalMenu(e.clientX, e.clientY);
  });
  document.addEventListener("mousedown", (e) => {
    if (!terminalMenuEl.hidden && !terminalMenuEl.contains(e.target as Node)) hideTerminalMenu();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      if (!filesDialogEl.hidden) {
        e.preventDefault();
        closeFilesDialog(null);
        return;
      }
      hideTerminalMenu();
      if (!terminalSearchEl.hidden) closeTerminalSearch();
    }
  }, true);
  window.addEventListener("scroll", hideTerminalMenu, true);
  window.addEventListener("blur", hideTerminalMenu);

  function isMacPlatform(): boolean {
    return /Mac|iPhone|iPad|iPod/i.test(`${navigator.platform} ${navigator.userAgent}`);
  }

  function ensureTerminal(): void {
    if (term) return;
    term = new Terminal({
      cursorBlink: true,
      cursorStyle: "bar",
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, 'Liberation Mono', monospace",
      fontSize: terminalFontSize,
      lineHeight: 1.25,
      scrollback: 5000,
      theme: {
        background: "#0b1018",
        foreground: "#d8e1f0",
        cursor: "#7fb4ff",
        selectionBackground: "#2b4d7a",
        black: "#111827",
        red: "#ff6b6b",
        green: "#5fd38d",
        yellow: "#f5c76b",
        blue: "#7fb4ff",
        magenta: "#c792ea",
        cyan: "#67d8ef",
        white: "#d8e1f0",
      },
    });
    fit = new FitAddon();
    searchAddon = new SearchAddon({ highlightLimit: 500 });
    term.loadAddon(fit);
    term.loadAddon(searchAddon);
    searchAddon.onDidChangeResults(({ resultIndex, resultCount }) => {
      if (terminalSearchEl.hidden || !searchInputEl.value.trim()) {
        searchCountEl.textContent = "";
        return;
      }
      if (resultCount <= 0) searchCountEl.textContent = "0";
      else if (resultIndex >= 0) searchCountEl.textContent = `${resultIndex + 1}/${resultCount}`;
      else searchCountEl.textContent = `${resultCount}+`;
    });
    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== "keydown") return true;
      const isMac = isMacPlatform();
      const mod = isMac ? e.metaKey : e.ctrlKey;
      if (!mod || e.altKey) return true;
      const key = e.key.toLowerCase();
      if (key === "f") {
        e.preventDefault();
        openTerminalSearch();
        return false;
      }
      if (key === "+" || key === "=" || e.code === "Equal" || e.code === "NumpadAdd") {
        e.preventDefault();
        adjustTerminalFontSize(1);
        return false;
      }
      if (key === "-" || e.code === "Minus" || e.code === "NumpadSubtract") {
        e.preventDefault();
        adjustTerminalFontSize(-1);
        return false;
      }
      if (key === "0" || e.code === "Digit0" || e.code === "Numpad0") {
        e.preventDefault();
        setTerminalFontSize(DEFAULT_TERMINAL_FONT_SIZE);
        flashStatus(`终端字号：${terminalFontSize}`, "ok");
        return false;
      }
      if (key === "c" && (isMac || e.shiftKey)) {
        e.preventDefault();
        void copyTerminalSelection();
        return false;
      }
      if (key === "v" && (isMac || e.shiftKey)) {
        e.preventDefault();
        void pasteIntoTerminal();
        return false;
      }
      if (key === "a" && (isMac || e.shiftKey)) {
        e.preventDefault();
        term?.selectAll();
        return false;
      }
      if (key === "k" && (isMac || e.shiftKey)) {
        e.preventDefault();
        clearTerminalScreen();
        return false;
      }
      return true;
    });
    term.open(terminalEl);
    try { fit.fit(); } catch { /* ignore */ }
    term.onData((data) => {
      if (sessionId && !closed && !terminalLocked && backend.sshInput) {
        void backend.sshInput({ sessionId, data }).catch(() => {});
      }
    });
    term.onResize((size) => {
      if (sessionId && !closed && backend.sshResize) {
        void backend.sshResize({ sessionId, cols: size.cols, rows: size.rows }).catch(() => {});
      }
    });
    const resize = () => {
      try { fit?.fit(); } catch { /* ignore */ }
    };
    if (typeof ResizeObserver !== "undefined") {
      new ResizeObserver(resize).observe(terminalEl);
    }
    window.addEventListener("resize", resize);
    term.focus();
  }

  function setTerminalLocked(locked: boolean): void {
    terminalLocked = locked;
    terminalLockEl.hidden = !locked;
    root.classList.toggle("ai-terminal-locked", locked);
  }

  function scrollAIToBottom(force = false): void {
    if (force || aiAutoScroll) aiMessages.scrollTop = aiMessages.scrollHeight;
  }
  aiMessages.addEventListener("scroll", () => {
    aiAutoScroll = aiMessages.scrollHeight - aiMessages.scrollTop - aiMessages.clientHeight < 48;
  });

  function setAIState(busy: boolean): void {
    aiBusy = busy;
    const tip = busy ? "AI 正在处理或执行命令" : "AI 空闲，等待输入";
    aiDot.title = "AI 状态指示：" + tip;
    aiDot.classList.toggle("busy", busy);
    aiStop.disabled = !busy;
    aiClearBtn.disabled = !sessionId;
    aiInput.disabled = !sessionId || !aiConfig.configured;
    aiSend.disabled = !sessionId || !aiConfig.configured || busy;
    const rerunEnabled = !!sessionId && !closed && !busy;
    root.querySelectorAll<HTMLButtonElement>(".ssh-ai-rerun-btn").forEach((btn) => { btn.disabled = !rerunEnabled; });
  }

  function updateAIAvailability(): void {
    aiClearBtn.disabled = !sessionId;
    const rerunEnabled = !!sessionId && !closed && !aiBusy;
    root.querySelectorAll<HTMLButtonElement>(".ssh-ai-rerun-btn").forEach((btn) => { btn.disabled = !rerunEnabled; });
    if (!sessionId) {
      aiInput.disabled = true;
      aiSend.disabled = true;
      return;
    }
    aiInput.disabled = !aiConfig.configured;
    aiSend.disabled = !aiConfig.configured || aiBusy;
  }

  function makePurposeEl(purpose: string): HTMLElement {
    const wrap = document.createElement("div");
    wrap.className = "ssh-ai-purpose";
    const label = document.createElement("span");
    label.className = "ssh-ai-purpose-label";
    label.textContent = "目的";
    const text = document.createElement("span");
    text.className = "ssh-ai-purpose-text";
    text.textContent = purpose || "执行命令";
    wrap.appendChild(label);
    wrap.appendChild(text);
    return wrap;
  }

  function addAIMessage(role: "user" | "assistant" | "error" | "system", text: string): HTMLElement {
    aiEmpty.hidden = true;
    const el = document.createElement("div");
    el.className = "ssh-ai-msg ssh-ai-msg-" + role;
    if (role === "assistant") {
      el.classList.add("ssh-ai-msg-markdown");
      renderMarkdown(el, text);
    } else {
      el.textContent = text;
    }
    aiMessages.appendChild(el);
    scrollAIToBottom(role === "user");
    if (role === "assistant") {
      window.requestAnimationFrame(() => scrollAIToBottom());
    }
    return el;
  }

  function appendStreamingAssistantDelta(delta: string): void {
    if (!delta) return;
    if (!streamingAssistantEl) {
      aiEmpty.hidden = true;
      const el = document.createElement("div");
      el.className = "ssh-ai-msg ssh-ai-msg-assistant streaming";
      aiMessages.appendChild(el);
      streamingAssistantEl = el;
      streamingAssistantText = "";
    }
    streamingAssistantText += delta;
    streamingAssistantEl.textContent = streamingAssistantText;
    scrollAIToBottom();
  }

  function finalizeStreamingAssistant(text: string): void {
    if (!streamingAssistantEl) {
      addAIMessage("assistant", text);
      return;
    }
    const el = streamingAssistantEl;
    streamingAssistantEl = null;
    streamingAssistantText = "";
    el.classList.remove("streaming");
    el.classList.add("ssh-ai-msg-markdown");
    renderMarkdown(el, text);
    scrollAIToBottom();
    window.requestAnimationFrame(() => scrollAIToBottom());
  }

  function clearStreamingAssistant(): void {
    if (streamingAssistantEl) streamingAssistantEl.classList.remove("streaming");
    streamingAssistantEl = null;
    streamingAssistantText = "";
  }

  function makeCopyButton(command: string): HTMLButtonElement {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "ssh-ai-copy-btn";
    btn.textContent = "复制命令";
    btn.addEventListener("click", async () => {
      const ok = await copyTextToClipboard(command);
      btn.textContent = ok ? "已复制" : "复制失败";
      window.setTimeout(() => { btn.textContent = "复制命令"; }, 1500);
    });
    return btn;
  }

  function refreshCommandOutput(info: AICommandCard): void {
    info.output.textContent = info.text;
    const hasOutput = info.text.length > 0;
    info.outputWrap.hidden = !hasOutput;
    info.copyOutputBtn.hidden = !hasOutput;
    if (!hasOutput) return;
    if (!info.output.classList.contains("expanded")) {
      info.toggleBtn.hidden = info.output.scrollHeight <= 146;
    } else {
      info.toggleBtn.hidden = false;
    }
    info.toggleBtn.textContent = info.output.classList.contains("expanded") ? "收起输出" : "展开全部";
  }

  function addAICommandCard(id: string, command: string, cwd: string, purpose: string, approvalId = ""): void {
    aiEmpty.hidden = true;
    let card: HTMLElement = document.createElement("div");
    card.className = "ssh-ai-card ssh-ai-command";
    const ref = approvalId ? approvalCards.get(approvalId) : undefined;
    if (ref && !ref.converted) {
      card = ref.card;
      ref.converted = true;
      card.className = "ssh-ai-card ssh-ai-command";
      card.innerHTML = "";
    } else {
      aiMessages.appendChild(card);
    }
    const head = document.createElement("div");
    head.className = "ssh-ai-command-head";
    const purposeEl = document.createElement("div");
    purposeEl.className = "ssh-ai-command-purpose";
    purposeEl.textContent = purpose || "执行命令";
    const status = document.createElement("span");
    status.className = "ssh-ai-command-status";
    status.textContent = "执行中…";
    head.appendChild(purposeEl);
    head.appendChild(status);
    const code = document.createElement("code");
    code.className = "ssh-ai-command-code";
    code.textContent = "$ " + command;
    const meta = document.createElement("div");
    meta.className = "ssh-ai-command-meta";
    const metaText = document.createElement("span");
    metaText.textContent = cwd ? "目录 " + cwd : "";
    meta.appendChild(metaText);
    const cmdActions = document.createElement("div");
    cmdActions.className = "ssh-ai-command-actions";
    cmdActions.appendChild(makeCopyButton(command));
    const copyOutputBtn = document.createElement("button");
    copyOutputBtn.type = "button";
    copyOutputBtn.className = "ssh-ai-copy-btn";
    copyOutputBtn.textContent = "复制输出";
    copyOutputBtn.hidden = true;
    const rerunBtn = document.createElement("button");
    rerunBtn.type = "button";
    rerunBtn.className = "ssh-ai-copy-btn ssh-ai-rerun-btn";
    rerunBtn.textContent = "重新执行";
    rerunBtn.disabled = aiBusy || !sessionId || closed;
    cmdActions.appendChild(copyOutputBtn);
    cmdActions.appendChild(rerunBtn);
    meta.appendChild(cmdActions);
    const outputWrap = document.createElement("div");
    outputWrap.className = "ssh-ai-command-output-wrap";
    const output = document.createElement("pre");
    output.className = "ssh-ai-command-output";
    const toggleBtn = document.createElement("button");
    toggleBtn.type = "button";
    toggleBtn.className = "ssh-ai-output-toggle";
    toggleBtn.textContent = "展开全部";
    toggleBtn.hidden = true;
    toggleBtn.addEventListener("click", () => {
      output.classList.toggle("expanded");
      refreshCommandOutput(info);
    });
    outputWrap.appendChild(output);
    outputWrap.appendChild(toggleBtn);
    outputWrap.hidden = true;
    card.appendChild(head);
    card.appendChild(code);
    card.appendChild(meta);
    card.appendChild(outputWrap);
    const info: AICommandCard = {
      card, output, outputWrap, toggleBtn, copyOutputBtn, rerunBtn, status, meta,
      text: "", command, purpose,
    };
    copyOutputBtn.addEventListener("click", async () => {
      const ok = await copyTextToClipboard(info.text);
      copyOutputBtn.textContent = ok ? "已复制" : "复制失败";
      window.setTimeout(() => { copyOutputBtn.textContent = "复制输出"; }, 1500);
    });
    rerunBtn.addEventListener("click", async () => {
      if (!sessionId || !backend.rerunSSHAICommand) return;
      rerunBtn.disabled = true;
      try {
        await backend.rerunSSHAICommand({ sessionId, command: info.command, purpose: info.purpose });
      } catch (e) {
        rerunBtn.disabled = false;
        addAIMessage("error", "重新执行失败：" + errText(e));
      }
    });
    commandCards.set(id, info);
    scrollAIToBottom();
  }

  function transformApprovalResolved(card: HTMLElement, status: string, command: string, purpose: string): void {
    const approved = status === "approved";
    const labels: Record<string, string> = {
      approved: "已允许执行",
      denied: "已拒绝执行",
      timeout: "审批已超时",
      cancelled: "审批已取消",
    };
    card.className = "ssh-ai-card ssh-ai-record" + (approved ? " record-approved" : " record-denied");
    card.innerHTML = "";
    const head = document.createElement("div");
    head.className = "ssh-ai-record-head";
    const icon = document.createElement("span");
    icon.className = "ssh-ai-record-icon";
    icon.textContent = approved ? "✓" : status === "timeout" ? "⌛" : "✕";
    const title = document.createElement("span");
    title.className = "ssh-ai-record-title";
    title.textContent = labels[status] || "已处理";
    head.appendChild(icon);
    head.appendChild(title);
    const recordPurpose = makePurposeEl(purpose);
    const code = document.createElement("code");
    code.className = "ssh-ai-record-command";
    code.textContent = "$ " + command;
    card.appendChild(head);
    card.appendChild(recordPurpose);
    card.appendChild(code);
    scrollAIToBottom();
  }

  function transformQuestionResolved(card: HTMLElement, question: string, context: string, answer: string): void {
    card.className = "ssh-ai-card ssh-ai-record record-question";
    card.innerHTML = "";
    const head = document.createElement("div");
    head.className = "ssh-ai-record-head";
    const icon = document.createElement("span");
    icon.className = "ssh-ai-record-icon question";
    icon.textContent = "?";
    const title = document.createElement("span");
    title.className = "ssh-ai-record-title";
    title.textContent = "AI 提问";
    head.appendChild(icon);
    head.appendChild(title);
    const q = document.createElement("div");
    q.className = "ssh-ai-decision-question";
    q.textContent = question;
    const a = document.createElement("div");
    a.className = "ssh-ai-record-answer";
    a.textContent = "回答：" + answer;
    card.appendChild(head);
    if (context) {
      const ctx = document.createElement("div");
      ctx.className = "ssh-ai-decision-context";
      ctx.textContent = context;
      card.appendChild(ctx);
    }
    card.appendChild(q);
    card.appendChild(a);
    scrollAIToBottom();
  }

  function addAIDecisionCard(requestId: string, kind: "approval" | "question", data: Record<string, unknown>): void {
    aiEmpty.hidden = true;
    const card = document.createElement("div");
    if (kind === "approval") {
      const purpose = String(data.purpose || "执行命令");
      const command = String(data.command || "");
      card.className = "ssh-ai-card ssh-ai-decision pending";
      const head = document.createElement("div");
      head.className = "ssh-ai-decision-head";
      const title = document.createElement("div");
      title.className = "ssh-ai-decision-title";
      title.textContent = "需要确认";
      const riskEl = document.createElement("span");
      riskEl.className = "ssh-ai-risk-chip";
      riskEl.textContent = String(data.risk || "需要确认");
      head.appendChild(title);
      head.appendChild(riskEl);
      const edit = document.createElement("textarea");
      edit.className = "ssh-ai-decision-command";
      edit.rows = 2;
      edit.value = command;
      const actions = document.createElement("div");
      actions.className = "ssh-ai-decision-actions";
      const approve = document.createElement("button");
      approve.type = "button";
      approve.className = "btn primary sm";
      approve.textContent = "允许执行";
      const deny = document.createElement("button");
      deny.type = "button";
      deny.className = "btn ghost sm";
      deny.textContent = "拒绝";
      actions.appendChild(approve);
      actions.appendChild(deny);
      const errorEl = document.createElement("div");
      errorEl.className = "ssh-ai-decision-result err";
      errorEl.hidden = true;
      card.appendChild(head);
      card.appendChild(makePurposeEl(purpose));
      card.appendChild(edit);
      card.appendChild(actions);
      card.appendChild(errorEl);
      const ref: AIApprovalCardRef = { card, purpose, command, converted: false };
      approvalCards.set(requestId, ref);
      const resolve = async (approved: boolean) => {
        approve.disabled = true;
        deny.disabled = true;
        edit.disabled = true;
        errorEl.hidden = true;
        try {
          await backend.resolveSSHAIDecision?.({
            sessionId,
            requestId,
            decision: approved ? "approve" : "deny",
            command: edit.value.trim(),
          });
          const current = approvalCards.get(requestId);
          if (current && !current.converted && !current.resolved) {
            current.resolved = approved ? "approved" : "denied";
            transformApprovalResolved(current.card, current.resolved, edit.value.trim(), current.purpose);
            if (!approved) current.converted = true;
          }
        } catch (e) {
          approve.disabled = false;
          deny.disabled = false;
          edit.disabled = false;
          errorEl.hidden = false;
          errorEl.textContent = "提交失败：" + errText(e);
        }
      };
      approve.addEventListener("click", () => { void resolve(true); });
      deny.addEventListener("click", () => { void resolve(false); });
    } else {
      const questionText = String(data.question || "");
      const contextText = String(data.context || "");
      questionCards.set(requestId, { card, question: questionText, context: contextText });
      card.className = "ssh-ai-card ssh-ai-question";
      const title = document.createElement("div");
      title.className = "ssh-ai-question-title";
      title.textContent = "AI 想问你";
      card.appendChild(title);
      const question = document.createElement("div");
      question.className = "ssh-ai-decision-question";
      question.textContent = questionText;
      card.appendChild(question);
      if (contextText) {
        const ctx = document.createElement("div");
        ctx.className = "ssh-ai-decision-context";
        ctx.textContent = contextText;
        card.appendChild(ctx);
      }
      const options = Array.isArray(data.options) ? data.options.map(String).filter(Boolean) : [];
      const answerInput = document.createElement("input");
      answerInput.className = "form-control";
      answerInput.placeholder = "或者输入你的决定";
      const actions = document.createElement("div");
      actions.className = "ssh-ai-decision-actions";
      const submit = document.createElement("button");
      submit.type = "button";
      submit.className = "btn primary sm";
      submit.textContent = "回答";
      const errorEl = document.createElement("div");
      errorEl.className = "ssh-ai-decision-result err";
      errorEl.hidden = true;
      actions.appendChild(submit);
      const resolve = async (answer: string) => {
        const text = answer.trim();
        if (!text) return;
        submit.disabled = true;
        for (const b of Array.from(card.querySelectorAll<HTMLButtonElement>("button"))) b.disabled = true;
        answerInput.disabled = true;
        errorEl.hidden = true;
        try {
          await backend.resolveSSHAIDecision?.({ sessionId, requestId, decision: "answer", answer: text });
          const qref = questionCards.get(requestId);
          if (qref && !qref.resolved) {
            qref.resolved = "answered";
            transformQuestionResolved(qref.card, questionText, contextText, text);
          }
        } catch (e) {
          submit.disabled = false;
          for (const b of Array.from(card.querySelectorAll<HTMLButtonElement>("button"))) b.disabled = false;
          answerInput.disabled = false;
          errorEl.hidden = false;
          errorEl.textContent = "提交失败：" + errText(e);
        }
      };
      for (const opt of options) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "btn ghost sm";
        btn.textContent = opt;
        btn.addEventListener("click", () => { void resolve(opt); });
        actions.appendChild(btn);
      }
      card.appendChild(answerInput);
      card.appendChild(actions);
      card.appendChild(errorEl);
      submit.addEventListener("click", () => { void resolve(answerInput.value); });
      bindComposerEnter(answerInput, () => { void resolve(answerInput.value); });
    }
    aiMessages.appendChild(card);
    scrollAIToBottom();
  }

  function clearAIMessagesUI(): void {
    clearStreamingAssistant();
    commandCards.clear();
    approvalCards.clear();
    questionCards.clear();
    aiMessages.replaceChildren(aiEmpty);
    aiEmpty.hidden = false;
    aiAutoScroll = true;
  }

  function applyDecisionResolution(requestId: string, kind: string, status: string, command: string, answer: string): void {
    if (!requestId) return;
    if (kind === "approval") {
      const ref = approvalCards.get(requestId);
      if (!ref || ref.converted || ref.resolved) return;
      ref.resolved = status;
      transformApprovalResolved(ref.card, status, command || ref.command, ref.purpose);
      if (status !== "approved") ref.converted = true;
      return;
    }
    if (kind === "question") {
      const ref = questionCards.get(requestId);
      if (!ref || ref.resolved) return;
      ref.resolved = status;
      const text = status === "answered"
        ? answer
        : status === "timeout" ? "未回答（已超时）" : "未回答（已取消）";
      transformQuestionResolved(ref.card, ref.question, ref.context, text);
    }
  }

  async function flushTerminalOutput(): Promise<void> {
    if (terminalOutputReset) {
      terminalOutputReset = false;
      if (term) term.write("\x1bc\x1b[32m[终端输出过多，已丢弃部分旧输出]\x1b[0m\r\n");
    }
    if (!terminalOutputQueue.length) return;
    const chunks = terminalOutputQueue.splice(0, terminalOutputQueue.length);
    terminalOutputBytes = 0;
    let total = 0;
    for (const c of chunks) total += c.length;
    const merged = new Uint8Array(total);
    let offset = 0;
    for (const c of chunks) {
      merged.set(c, offset);
      offset += c.length;
    }
    if (!term) return;
    await new Promise<void>((resolve) => {
      try {
        term!.write(merged, () => resolve());
      } catch {
        resolve();
      }
    });
  }

  function handleEvent(ev: SSHEvent): void {
    switch (ev.type) {
      case "output":
        if (ev.dataB64) {
          const bytes = b64ToBytes(ev.dataB64);
          terminalOutputQueue.push(bytes);
          terminalOutputBytes += bytes.length;
          if (terminalOutputBytes > 2 * 1024 * 1024) {
            terminalOutputQueue.length = 0;
            terminalOutputBytes = 0;
            terminalOutputReset = true;
          }
        }
        break;
      case "output_reset":
        terminalOutputQueue.length = 0;
        terminalOutputBytes = 0;
        terminalOutputReset = true;
        break;
      case "status": {
        if (ev.data) setStatus(ev.data, ev.data === "已重新连接" ? "ok" : "");
        break;
      }
      case "reconnected": {
        setStatus("已重新连接", "ok");
        updateTerminalTitle("connected");
        reconnectBtn.hidden = true;
        reconnectBtn.textContent = "重新连接";
        updateAIAvailability();
        break;
      }
      case "closed": {
        if (closed) break;
        closed = true;
        const reason = ev.data || "连接已关闭";
        setStatus("已断开", "err");
        if (term) term.writeln("\r\n[SSH 会话已断开：" + reason + "]");
        updateTerminalTitle("disconnected");
        clearStreamingAssistant();
        onSSHConnectionChangedForFiles(false);
        reconnectBtn.hidden = false;
        reconnectBtn.textContent = "重新连接";
        setTerminalLocked(false);
        setAIState(false);
        aiInput.disabled = true;
        aiSend.disabled = true;
        if (!manualClose) scheduleAutoReconnect();
        break;
      }
      case "ai_terminal_lock": {
        try {
          const d = JSON.parse(ev.data || "{}") as { locked?: boolean };
          setTerminalLocked(!!d.locked);
        } catch { /* ignore */ }
        break;
      }
      case "ai_state": {
        try {
          const d = JSON.parse(ev.data || "{}") as { state?: string };
          setAIState(d.state === "busy");
        } catch { /* ignore */ }
        break;
      }
      case "ai_cleared": {
        clearAIMessagesUI();
        setAIState(false);
        break;
      }
      case "ai_message_delta":
        appendStreamingAssistantDelta(ev.data || "");
        break;
      case "ai_message":
        finalizeStreamingAssistant(ev.data || "");
        break;
      case "ai_error":
        clearStreamingAssistant();
        addAIMessage("error", ev.data || "AI 出错");
        break;
      case "ai_command_start": {
        try {
          const d = JSON.parse(ev.data || "{}") as { id?: string; command?: string; cwd?: string; purpose?: string; approvalId?: string };
          const id = String(d.id || "");
          const cmd = String(d.command || "");
          const cwd = String(d.cwd || "");
          const purpose = String(d.purpose || "执行命令");
          const approvalId = String(d.approvalId || "");
          addAICommandCard(id, cmd, cwd, purpose, approvalId);
        } catch { /* ignore */ }
        break;
      }
      case "ai_command_output": {
        const id = ev.data || "";
        const card = commandCards.get(id);
        const text = ev.dataB64 ? b64ToText(ev.dataB64) : "";
        if (card) {
          card.text += text;
          refreshCommandOutput(card);
          scrollAIToBottom();
        }
        break;
      }
      case "ai_command_done": {
        try {
          const d = JSON.parse(ev.data || "{}") as { id?: string; exitCode?: number; durationMs?: number; cwd?: string };
          const card = d.id ? commandCards.get(String(d.id)) : undefined;
          if (card) {
            const code = Number(d.exitCode);
            const ok = code === 0;
            const label = ok ? "完成" : code === -1 ? "已中断" : "退出码 " + d.exitCode;
            card.status.textContent = `${label} · ${d.durationMs ?? 0}ms`;
            card.status.className = "ssh-ai-command-status " + (ok ? "ok" : "err");
            const parts: string[] = [];
            if (d.cwd) parts.push("目录 " + d.cwd);
            parts.push(`${d.durationMs ?? 0}ms`);
            const metaText = card.meta.querySelector("span");
            if (metaText) metaText.textContent = parts.join(" · ");
            refreshCommandOutput(card);
            scrollAIToBottom();
          }
        } catch { /* ignore */ }
        break;
      }
      case "ai_approval_request":
      case "ai_question": {
        try {
          const d = JSON.parse(ev.data || "{}") as Record<string, unknown>;
          addAIDecisionCard(String(d.id || ""), ev.type === "ai_approval_request" ? "approval" : "question", d);
        } catch { /* ignore */ }
        break;
      }
      case "ai_decision_resolved": {
        try {
          const d = JSON.parse(ev.data || "{}") as Record<string, unknown>;
          applyDecisionResolution(
            String(d.id || ""),
            String(d.kind || ""),
            String(d.status || ""),
            String(d.command || ""),
            String(d.answer || ""),
          );
        } catch { /* ignore */ }
        break;
      }
      default:
        break;
    }
  }

  const MAX_AUTO_RECONNECT = 6;
  function clearReconnectTimer(): void {
    if (reconnectTimer !== undefined) {
      window.clearTimeout(reconnectTimer);
      reconnectTimer = undefined;
    }
  }
  function stopAutoReconnect(resetAttempts = true): void {
    clearReconnectTimer();
    reconnecting = false;
    if (resetAttempts) reconnectAttempt = 0;
  }
  function showManualReconnect(): void {
    reconnecting = false;
    reconnectBtn.hidden = false;
    reconnectBtn.textContent = "重新连接";
  }
  function scheduleAutoReconnect(): void {
    if (manualClose || !sessionId) {
      showManualReconnect();
      return;
    }
    if (!backend.reconnectSSHSession) {
      showManualReconnect();
      return;
    }
    if (reconnectAttempt >= MAX_AUTO_RECONNECT) {
      showManualReconnect();
      setStatus("自动重连失败，请手动重连", "err");
      addAIMessage("error", "SSH 自动重连失败，请点击「重新连接」后的表单重新连接。");
      return;
    }
    reconnectAttempt += 1;
    reconnecting = true;
    const delay = Math.min(15000, Math.round(500 * Math.pow(2, reconnectAttempt - 1)));
    setStatus(`已断开 · ${Math.ceil(delay / 1000)} 秒后自动重连（${reconnectAttempt}/${MAX_AUTO_RECONNECT}）`, "warn");
    reconnectBtn.hidden = false;
    reconnectBtn.textContent = "停止重连";
    clearReconnectTimer();
    reconnectTimer = window.setTimeout(() => {
      reconnectTimer = undefined;
      void attemptReconnect();
    }, delay);
  }
  async function attemptReconnect(): Promise<void> {
    if (!sessionId || manualClose || !reconnecting) return;
    try {
      await backend.reconnectSSHSession?.({ sessionId });
      if (!sessionId || manualClose || !reconnecting) return;
      closed = false;
      reconnecting = false;
      reconnectAttempt = 0;
      reconnectBtn.hidden = true;
      reconnectBtn.textContent = "重新连接";
      setStatus("已重新连接", "ok");
      updateTerminalTitle("connected");
      setTerminalLocked(false);
      updateAIAvailability();
      onSSHConnectionChangedForFiles(true);
      if (term) term.writeln("\r\n[已重新连接到 SSH 会话]");
      void pollEvents();
    } catch (e) {
      if (!reconnecting || manualClose) return;
      const msg = errText(e);
      if (msg.includes("SSH 会话不存在") || msg.includes("缺少可重连的登录凭据") || msg.includes("主机密钥")) {
        showManualReconnect();
        setStatus("无法自动重连：" + msg, "err");
        addAIMessage("error", "无法自动重连：" + msg);
        return;
      }
      scheduleAutoReconnect();
    }
  }

  async function pollEvents(): Promise<void> {
    if (!backend.sshEvents) return;
    while (sessionId && !closed) {
      try {
        pollAbort = new AbortController();
        const events = await backend.sshEvents(sessionId, afterSeq, 8, pollAbort.signal);
        for (const ev of events) {
          if (typeof ev.seq === "number" && ev.seq > afterSeq) afterSeq = ev.seq;
          handleEvent(ev);
          if (closed) break;
        }
        await flushTerminalOutput();
        await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
      } catch (e) {
        if (!closed) {
          closed = true;
          setStatus("事件流断开", "err");
          addAIMessage("error", "SSH 事件流断开：" + errText(e));
          reconnectBtn.hidden = false;
          reconnectBtn.textContent = "重新连接";
          setTerminalLocked(false);
          setAIState(false);
          aiInput.disabled = true;
          aiSend.disabled = true;
          if (!manualClose) scheduleAutoReconnect();
        }
        return;
      }
    }
  }

  async function connect(req: Partial<SSHSessionReq>): Promise<void> {
    if (!backend.openSSHSession) return;
    pendingCreds = { ...req };
    connectMsg.className = "msg";
    connectMsg.textContent = "正在连接…";
    connectSubmit.disabled = true;
    connectSubmit.textContent = "连接中…";
    setStatus("正在连接…");
    hostKeyPanel.hidden = true;
    try {
      ensureTerminal();
      const payload: SSHSessionReq = {
        nid,
        nodeId,
        nodeName: targetDisplayName,
        host,
        port: sshPort,
        platform,
        local: localTarget || undefined,
        cols: term?.cols || 100,
        rows: term?.rows || 30,
        ...req,
      };
      const resp = await backend.openSSHSession(payload);
      if (resp.status === "host_key_required") {
        pendingHostFingerprint = resp.fingerprint || "";
        hostKeyFp.textContent = pendingHostFingerprint;
        hostKeyMsg.textContent = "";
        hostKeyMsg.className = "msg";
        hostKeyPanel.hidden = false;
        hostKeyTrust.disabled = false;
        connectSubmit.disabled = false;
        connectSubmit.textContent = "连接";
        setConnectVisible(false);
        setStatus("等待确认主机密钥", "warn");
        return;
      }
      if (resp.status !== "connected" || !resp.sessionId) {
        throw new Error("SSH 连接未建立");
      }
      manualClose = false;
      stopAutoReconnect();
      sessionId = resp.sessionId;
      closed = false;
      afterSeq = 0;
      setTerminalLocked(false);
      reconnectBtn.hidden = true;
      reconnectBtn.textContent = "重新连接";
      setConnectVisible(false);
      setStatus("已连接", "ok");
      updateTerminalTitle("connected");
      connectMsg.textContent = "";
      connectMsg.className = "msg";
      if (term) term.focus();
      updateAIAvailability();
      onSSHConnectionChangedForFiles(true);
      void pollEvents();
    } catch (e) {
      const msg = errText(e);
      connectMsg.className = "msg err";
      connectMsg.textContent = "连接失败：" + msg;
      setStatus("连接失败", "err");
      updateTerminalTitle("failed");
      connectSubmit.disabled = false;
      connectSubmit.textContent = "连接";
      setConnectVisible(true, "连接远程 SSH", "登录凭证仅保存在本机，不会上传到协调服务端或 AI 模型。");
      connectMsg.className = "msg err";
      connectMsg.textContent = "连接失败：" + msg;
      if (msg.includes("请输入 SSH 用户名") || msg.includes("请输入 SSH 密码")) {
        // Keep the form open for first-time credentials.
      }
    }
  }

  connectSubmit.addEventListener("click", () => {
    const username = usernameInput.value.trim();
    const authType = authTypeSelect.value;
    const password = passwordInput.value;
    const privateKey = keyInput.value;
    const passphrase = passphraseInput.value;
    if (!username) {
      connectMsg.className = "msg err";
      connectMsg.textContent = "请输入 SSH 用户名";
      return;
    }
    if (authType === "password" && !password) {
      connectMsg.className = "msg err";
      connectMsg.textContent = "请输入 SSH 密码";
      return;
    }
    if (authType === "key" && !privateKey.trim()) {
      connectMsg.className = "msg err";
      connectMsg.textContent = "请粘贴 SSH 私钥";
      return;
    }
    void connect({
      username,
      authType,
      password: authType === "password" ? password : "",
      privateKey: authType === "key" ? privateKey : "",
      passphrase: authType === "key" ? passphrase : "",
      saveProfile: saveProfileInput.checked,
    });
  });
  connectCancel.addEventListener("click", () => setConnectVisible(false));
  const refreshSSHProfile = async (): Promise<void> => {
    try {
      applyProfile((await backend.sshProfile?.(nid, nodeId)) ?? null);
    } catch { /* ignore */ }
  };
  clearProfileBtn.addEventListener("click", async () => {
    if (!backend.clearSSHProfile) return;
    clearProfileBtn.disabled = true;
    try {
      await backend.clearSSHProfile({ nid, nodeId });
      passwordInput.value = "";
      keyInput.value = "";
      passphraseInput.value = "";
      await refreshSSHProfile();
      connectMsg.className = "msg";
      connectMsg.textContent = "已清除保存的登录凭据";
    } catch (e) {
      connectMsg.className = "msg err";
      connectMsg.textContent = "清除凭据失败：" + errText(e);
    } finally {
      clearProfileBtn.disabled = false;
    }
  });
  clearHostKeyBtn.addEventListener("click", async () => {
    if (!backend.clearSSHHostKey) return;
    clearHostKeyBtn.disabled = true;
    try {
      await backend.clearSSHHostKey({ nid, nodeId });
      await refreshSSHProfile();
      connectMsg.className = "msg";
      connectMsg.textContent = "已重置主机指纹，下次连接需重新确认";
    } catch (e) {
      connectMsg.className = "msg err";
      connectMsg.textContent = "重置主机指纹失败：" + errText(e);
    } finally {
      clearHostKeyBtn.disabled = false;
    }
  });
  hostKeyTrust.addEventListener("click", async () => {
    if (!pendingHostFingerprint) return;
    hostKeyTrust.disabled = true;
    hostKeyMsg.textContent = "正在保存并继续连接…";
    hostKeyMsg.className = "msg";
    try {
      await backend.trustSSHHostKey?.({ nid, nodeId, fingerprint: pendingHostFingerprint });
      hostKeyPanel.hidden = true;
      await connect(pendingCreds);
    } catch (e) {
      hostKeyTrust.disabled = false;
      hostKeyMsg.className = "msg err";
      hostKeyMsg.textContent = "保存主机密钥失败：" + errText(e);
    }
  });
  hostKeyCancel.addEventListener("click", () => {
    hostKeyPanel.hidden = true;
    setConnectVisible(true);
    setStatus("已取消");
  });
  reconnectBtn.addEventListener("click", () => {
    if (reconnecting) {
      stopAutoReconnect();
      reconnectBtn.textContent = "重新连接";
      setStatus("已停止自动重连", "warn");
      return;
    }
    manualClose = true;
    stopAutoReconnect();
    closed = true;
    updateTerminalTitle("idle");
    if (sessionId && backend.closeSSHSession) {
      void backend.closeSSHSession({ sessionId }).catch(() => {});
      sessionId = "";
    }
    reconnectBtn.textContent = "重新连接";
    setConnectVisible(true);
  });
  const closeSessionOnLeave = () => {
    manualClose = true;
    stopAutoReconnect();
    if (pollAbort) pollAbort.abort();
    if (sessionId && backend.closeSSHSession) {
      void backend.closeSSHSession({ sessionId }).catch(() => {});
      sessionId = "";
    }
  };
  window.addEventListener("pagehide", closeSessionOnLeave);
  window.addEventListener("beforeunload", closeSessionOnLeave);

  // AI config/panel setup.
  function syncAIProviderPlaceholders(presetId: string): void {
    const preset = aiProviderPresetById(presetId);
    aiProviderSelect.value = preset.id;
    aiProviderHint.textContent = preset.description;
    aiBaseInput.placeholder = preset.baseUrl || "https://api.openai.com/v1";
    aiModelInput.placeholder = preset.modelPlaceholder;
    aiKeyInput.placeholder = preset.keyPlaceholder;
  }

  function applyAIConfig(cfg: SSHAIConfig): void {
    aiConfig = cfg;
    savedAIConfig = { ...cfg };
    aiKeyTouched = false;
    const preset = matchAIProviderPreset(cfg.baseUrl || "");
    aiProviderSelect.value = preset.id;
    aiBaseInput.value = cfg.baseUrl || "";
    aiModelInput.value = cfg.model || "";
    aiKeyInput.value = "";
    aiKeyInput.type = "password";
    aiModeSelect.value = cfg.approvalMode || "smart";
    syncAIProviderPlaceholders(preset.id);
    if (cfg.hasApiKey || cfg.apiKey) aiKeyInput.placeholder = "已加密保存（留空保持不变）";
    aiConfigMsg.textContent = cfg.configured ? `已配置：${cfg.model}` : "未配置：SSH 终端仍可使用";
    aiConfigMsg.className = "ssh-muted";
    if (!cfg.configured) aiConfigPanel.hidden = false;
    updateAIAvailability();
  }
  aiKeyInput.addEventListener("input", () => { aiKeyTouched = true; });
  aiProviderSelect.addEventListener("change", () => {
    const preset = aiProviderPresetById(aiProviderSelect.value);
    if (preset.id === CUSTOM_AI_PROVIDER_ID) {
      aiBaseInput.value = savedAIConfig.baseUrl || "";
      aiModelInput.value = savedAIConfig.model || "";
    } else {
      if (normalizeAIBaseUrl(aiBaseInput.value) !== normalizeAIBaseUrl(preset.baseUrl)) {
        aiKeyInput.value = "";
        aiKeyTouched = true;
      }
      aiBaseInput.value = preset.baseUrl;
      if (preset.defaultModel) aiModelInput.value = preset.defaultModel;
    }
    syncAIProviderPlaceholders(preset.id);
    if (aiConfig.hasApiKey || aiConfig.apiKey) aiKeyInput.placeholder = "已加密保存（留空保持不变）";
  });
  aiSettingsToggle.addEventListener("click", () => { aiConfigPanel.hidden = !aiConfigPanel.hidden; });
  aiSaveBtn.addEventListener("click", async () => {
    if (!backend.setSSHAIConfig) {
      aiConfigMsg.textContent = "当前版本不支持 AI 配置";
      return;
    }
    aiSaveBtn.disabled = true;
    aiConfigMsg.textContent = "正在保存…";
    try {
      const keyValue = aiKeyInput.value.trim();
      const state = await backend.setSSHAIConfig({
        baseUrl: aiBaseInput.value.trim(),
        model: aiModelInput.value.trim(),
        apiKey: keyValue,
        approvalMode: aiModeSelect.value as "smart" | "always" | "auto",
        preserveApiKey: !keyValue && !aiKeyTouched && !!(aiConfig.hasApiKey || aiConfig.apiKey),
      });
      applyAIConfig(state.ai);
      aiConfigPanel.hidden = true;
      addAIMessage("system", "AI 配置已保存，可以开始对话。");
    } catch (e) {
      aiConfigMsg.className = "ssh-error";
      aiConfigMsg.textContent = "保存失败：" + errText(e);
    } finally {
      aiSaveBtn.disabled = false;
    }
  });
  aiClearKeyBtn.addEventListener("click", async () => {
    if (!backend.setSSHAIConfig) return;
    aiClearKeyBtn.disabled = true;
    aiConfigMsg.textContent = "正在清除密钥…";
    try {
      const state = await backend.setSSHAIConfig({
        baseUrl: aiBaseInput.value.trim(),
        model: aiModelInput.value.trim(),
        apiKey: "",
        approvalMode: aiModeSelect.value as "smart" | "always" | "auto",
        clearApiKey: true,
      });
      applyAIConfig(state.ai);
      aiConfigMsg.className = "ssh-muted";
      aiConfigMsg.textContent = "已清除保存的 API Key";
    } catch (e) {
      aiConfigMsg.className = "ssh-error";
      aiConfigMsg.textContent = "清除失败：" + errText(e);
    } finally {
      aiClearKeyBtn.disabled = false;
    }
  });
  const autoSizeAIInput = () => {
    aiInput.style.height = "auto";
    const next = Math.min(Math.max(aiInput.scrollHeight, 36), 120);
    aiInput.style.height = `${next}px`;
  };
  aiInput.addEventListener("input", autoSizeAIInput);
  const sendAIMessage = async () => {
    const text = aiInput.value.trim();
    if (!text || !sessionId || aiBusy) return;
    if (!aiConfig.configured) {
      aiConfigPanel.hidden = false;
      aiConfigMsg.textContent = "请先配置 AI Provider";
      return;
    }
    if (!backend.sendSSHAIMessage) return;
    aiInput.value = "";
    autoSizeAIInput();
    addAIMessage("user", text);
    aiSend.disabled = true;
    try {
      await backend.sendSSHAIMessage({ sessionId, text });
    } catch (e) {
      addAIMessage("error", "发送失败：" + errText(e));
      if (!aiInput.value.trim()) aiInput.value = text;
      autoSizeAIInput();
      aiInput.focus();
      updateAIAvailability();
    }
  };
  aiSend.addEventListener("click", () => { void sendAIMessage(); });
  bindComposerEnter(aiInput, () => { void sendAIMessage(); });
  aiStop.addEventListener("click", () => {
    if (sessionId && backend.cancelSSHAI) void backend.cancelSSHAI({ sessionId }).catch(() => {});
  });
  aiClearBtn.addEventListener("click", async () => {
    if (!sessionId) {
      clearAIMessagesUI();
      return;
    }
    if (!backend.clearSSHAI) {
      addAIMessage("error", "当前版本不支持清空对话");
      return;
    }
    aiClearBtn.disabled = true;
    try {
      await backend.clearSSHAI({ sessionId });
      clearAIMessagesUI();
      setAIState(false);
    } catch (e) {
      addAIMessage("error", "清空对话失败：" + errText(e));
    } finally {
      aiClearBtn.disabled = !sessionId;
    }
  });

  if (!nid || !nodeId) {
    setStatus("缺少参数", "err");
    setConnectVisible(true, "无法打开 SSH 窗口", "缺少网络或目标设备参数");
    connectSubmit.disabled = true;
    return;
  }
  if (!connectAvailable()) {
    setStatus("当前客户端不支持 SSH", "err");
    setConnectVisible(true, "当前版本不支持 SSH 终端", "请更新客户端后重试");
    connectSubmit.disabled = true;
    return;
  }

  try {
    const cfg = await backend.sshConfig?.();
    if (cfg) {
      applyAIConfig(cfg.ai);
      const lp = Number(cfg.remote?.localPort || 22);
      if (Number.isInteger(lp) && lp > 0 && lp <= 65535) localSSHPort = lp;
    }
  } catch { /* ignore AI config load error */ }

  try {
    const peers = await backend.peers(nid, true);
    const self = peers.self;
    const isSelfTarget = !!(self && self.id === nodeId);
    targetNode = (peers.peers ?? []).find((p) => p.id === nodeId);
    if (!targetNode && isSelfTarget) targetNode = self;
    if (!targetNode) throw new Error("目标设备不在当前成员列表中");
    if (!isSelfTarget && !targetNode.online) throw new Error("目标设备当前离线");
    localTarget = isSelfTarget;
    host = localTarget ? "127.0.0.1" : (targetNode.ip || "");
    sshPort = localTarget ? localSSHPort : nodeSSHPortFromNode(targetNode);
    platform = String(targetNode.platform || "").toLowerCase();
    const displayName = targetNode.deviceName || paramName || nodeId;
    targetDisplayName = displayName;
    document.title = `SSH · ${displayName}`;
    updateTerminalTitle("idle");
    if (!host) throw new Error("目标设备没有可用的 Snet 虚拟 IP");
    if (!sshPort) throw new Error(localTarget ? "本机 SSH 端口无效" : "目标设备未开启远程 SSH 网关");
    setStatus("正在准备连接…");
    let profile: SSHProfileInfo | null = null;
    try {
      profile = (await backend.sshProfile?.(nid, nodeId)) ?? null;
    } catch { /* ignore */ }
    applyProfile(profile);
    const connectHint = localTarget ? "将直接连接本机 sshd；登录凭证仅保存在本机，不会上传到协调服务端或 AI 模型。" : "";
    if (profile && (profile.hasPassword || profile.hasKey)) {
      void connect({});
    } else {
      setConnectVisible(true, localTarget ? `连接本机 ${displayName} 的 SSH` : `连接 ${displayName} 的 SSH`, connectHint);
    }
  } catch (e) {
    setStatus("无法打开 SSH", "err");
    setConnectVisible(true, "无法打开 SSH 窗口", errText(e));
    connectSubmit.disabled = true;
  }
}
