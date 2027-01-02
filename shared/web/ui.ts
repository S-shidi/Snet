/* SPDX-License-Identifier: BSD-3-Clause */
/* ── Shared UI logic for SNET client ──────────────────────────────
 * This module is the single source of truth for the client UI.
 * Platform adapters (Desktop/Web/Android) provide a Backend implementation
 * and call init() to wire everything up.
 */
import { type Backend, type DaemonStatus, type UpgradeProgress, type GatewayInfo, type WireGuardExport, type NetInfoDetail, type PeersResp, type CreateResp, type JoinResp, type PeerDirect, type NetInfo, type NetNode, type RelayRoute, type IngressRoute, type CreateIngressReq, type NetworkCreationPolicy, type NetworkService, type ICEServer, type ScreenShareInfo, type ScreenShareEvent, type ScreenShareRequest, type ScreenShareRequestsResp, type FileTransfer, type FileTransferListResp, type FileTransferConfig, type SSHConfigState, type SSHAIConfig, type SelfFileList, type NotificationSettings, type NotificationItem, type NotificationEvent, type NotificationSnapshot, type AuditEvent, type ACLState, type ACLGroup, type ACLPolicy } from "./types.js";
import { initSSHWindowRoute } from "./ssh.js";
import { CUSTOM_AI_PROVIDER_ID, aiProviderOptionsHTML, aiProviderPresetById, matchAIProviderPreset, normalizeAIBaseUrl } from "./ai-presets.js";
import { $, esc, SPIN, fmtBytes, onlineCount, toast, copyText, renderQR, loadQR, openModal, closeModal, confirmDialog, initTabs, displayDeviceID, registerDismissHandler, dismissTransientUI } from "./utils.js";
import { domainRouteCheck, routeCheck, subnetCheck, subnetWidgetHTML, subnetWidgetInit } from "./subnet.js";
import { getLocalePreference, setLocale } from "./i18n.js";
import { initFloatingScrollbars } from "./scrollbar.js";
import { LEGAL_VERSION, LEGAL_TITLE, legalHTML, readLocalLegalAcceptance, writeLocalLegalAcceptance, hasCurrentLegalAcceptance, clearLocalLegalAcceptance } from "./legal.js";

// Optional hook: a platform adapter (Android WebView) can call refresh from
// native code after a background daemon op completes, to reconcile the
// optimistic switch quickly instead of waiting for the next poll.
(globalThis as any).snetRefresh = () => refresh();

type LatestReleaseInfo = {
  version: string;
  url: string;
  publishedAt?: string;
  assets: {
    darwin: string;
    windows: string;
    android: string;
  };
  // Ordered download candidates (Aliyun mirrors first, GitHub last).
  assetUrls?: {
    darwin: string[];
    windows: string[];
    android: string[];
  };
  // SHA-256 of the stable installer per platform, when the manifest provides it.
  sha256?: {
    darwin?: string;
    windows?: string;
    android?: string;
  };
};

let backend: Backend;
let status: DaemonStatus | null = null;
let latestRelease: LatestReleaseInfo | null = null;
let updateCheckPromise: Promise<void> | null = null;
let updateCheckDone = false;
let currentUpgradeState: UpgradeProgress = { state: "idle", downloaded: 0, total: 0, percent: 0 };
let desktopUpgradeTimer: number | null = null;
let firmwareUpgradeTimer: number | null = null;

/* ── Settings (localStorage) ──────────────────────────────────── */
const SETTINGS_KEY = "snet.settings";
const DEFAULT_SETTINGS = { wgport: 51820 };
type Settings = typeof DEFAULT_SETTINGS;

function loadSettings(): Settings {
  let wgport = DEFAULT_SETTINGS.wgport;
  try {
    const raw = JSON.parse(localStorage.getItem(SETTINGS_KEY) || "{}");
    const parsed = Number(raw?.wgport);
    if (Number.isFinite(parsed) && parsed > 0) wgport = parsed;
  } catch {
    wgport = DEFAULT_SETTINGS.wgport;
  }
  const s = { wgport };
  // Only the local WireGuard port lives here; the default coordination server
  // is stored in the daemon config so all client surfaces share it.
  try { localStorage.setItem(SETTINGS_KEY, JSON.stringify(s)); } catch { /* storage unavailable */ }
  return s;
}

function compareClientVersions(a: string, b: string): number {
  const norm = (v: string) => v.replace(/^v/i, "").split(/[.-]/).map((x) => Number(x) || 0);
  const av = norm(a), bv = norm(b);
  for (let i = 0; i < Math.max(av.length, bv.length); i++) {
    if ((av[i] || 0) !== (bv[i] || 0)) return (av[i] || 0) > (bv[i] || 0) ? 1 : -1;
  }
  return 0;
}

const STABLE_BASES = [
  "https://dl.snet.ink/stable",
  "https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable",
];
const GITHUB_RELEASE_BASE = "https://github.com/S-shidi/Snet/releases/download";

type PlatformKey = "darwin" | "windows" | "android";
type StableFileInfo = { file?: string; sha256?: string; size?: number };

function currentPlatformKey(): PlatformKey {
  if (isAndroidClient()) return "android";
  if (isWailsWindows()) return "windows";
  return "darwin";
}

function manifestPlatformAssets(version: string, files?: Record<string, StableFileInfo>): {
  assets: LatestReleaseInfo["assets"];
  assetUrls: NonNullable<LatestReleaseInfo["assetUrls"]>;
  sha256: NonNullable<LatestReleaseInfo["sha256"]>;
} {
  const names: Record<PlatformKey, string> = {
    darwin: String(files?.macOS?.file || ""),
    windows: String(files?.Windows?.file || ""),
    android: String(files?.Android?.file || ""),
  };
  const ghBase = `${GITHUB_RELEASE_BASE}/v${version}`;
  const github: Record<PlatformKey, string> = {
    darwin: `${ghBase}/Snet-v${version}-mac.dmg`,
    windows: `${ghBase}/Snet-Setup-v${version}.exe`,
    android: `${ghBase}/Snet-v${version}-android.apk`,
  };
  const assetUrls: NonNullable<LatestReleaseInfo["assetUrls"]> = { darwin: [], windows: [], android: [] };
  for (const key of ["darwin", "windows", "android"] as PlatformKey[]) {
    const list: string[] = [];
    if (names[key]) {
      for (const base of STABLE_BASES) list.push(`${base}/${names[key]}`);
    }
    if (github[key]) list.push(github[key]);
    assetUrls[key] = list;
  }
  return {
    assets: {
      darwin: assetUrls.darwin[0] || github.darwin,
      windows: assetUrls.windows[0] || github.windows,
      android: assetUrls.android[0] || github.android,
    },
    assetUrls,
    sha256: {
      darwin: String(files?.macOS?.sha256 || ""),
      windows: String(files?.Windows?.sha256 || ""),
      android: String(files?.Android?.sha256 || ""),
    },
  };
}

async function fetchStableManifest(): Promise<LatestReleaseInfo | null> {
  for (const base of STABLE_BASES) {
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => ctrl.abort(), 5000);
    try {
      const res = await fetch(`${base}/version.json`, { signal: ctrl.signal, cache: "no-store" });
      if (!res.ok) continue;
      const manifest = await res.json() as {
        version?: string;
        tag?: string;
        files?: Record<string, StableFileInfo>;
      };
      const version = String(manifest.version || manifest.tag || "").trim().replace(/^v/i, "");
      if (!version) continue;
      const built = manifestPlatformAssets(version, manifest.files);
      return {
        version,
        url: "https://github.com/S-shidi/Snet/releases/latest",
        assets: built.assets,
        assetUrls: built.assetUrls,
        sha256: built.sha256,
      };
    } catch {
      // Try the next mirror.
    } finally {
      window.clearTimeout(timer);
    }
  }
  return null;
}

function parseReleaseAssets(version: string, rawAssets?: Array<{ name?: string; browser_download_url?: string }>): LatestReleaseInfo["assets"] {
  const base = `https://github.com/S-shidi/Snet/releases/download/v${version}`;
  const out = {
    darwin: "",
    windows: "",
    android: "",
  };
  for (const a of rawAssets ?? []) {
    const name = String(a?.name || "").trim();
    const dl = String(a?.browser_download_url || "").trim();
    if (!name || !dl) continue;
    const lower = name.toLowerCase();
    if (lower.endsWith(".dmg")) {
      out.darwin = dl;
    } else if (lower.endsWith(".apk")) {
      out.android = dl;
    } else if (lower.startsWith("snet-setup-") && lower.endsWith(".exe")) {
      out.windows = dl;
    } else if (lower.endsWith("-win-setup.zip") && !out.windows) {
      out.windows = dl;
    }
  }
  if (!out.darwin) out.darwin = `${base}/Snet-v${version}-mac.dmg`;
  if (!out.windows) out.windows = `${base}/Snet-Setup-v${version}.exe`;
  if (!out.android) out.android = `${base}/Snet-v${version}-android.apk`;
  return out;
}

async function fetchLatestRelease(): Promise<LatestReleaseInfo | null> {
  // 1. Local daemon: server-side fetch, avoids browser CORS restrictions.
  if (!isAndroidClient() && backend?.checkUpdate) {
    try {
      const resp = await backend.checkUpdate();
      const version = String(resp?.latestVersion || "").trim().replace(/^v/i, "");
      if (version) {
        const ghBase = `${GITHUB_RELEASE_BASE}/v${version}`;
        const assets = {
          darwin: resp.assets?.darwin || `${ghBase}/Snet-v${version}-mac.dmg`,
          windows: resp.assets?.windows || `${ghBase}/Snet-Setup-v${version}.exe`,
          android: resp.assets?.android || `${ghBase}/Snet-v${version}-android.apk`,
        };
        const key = currentPlatformKey();
        const urls = Array.isArray(resp.assetUrls) && resp.assetUrls.length ? resp.assetUrls : [];
        const assetUrls: NonNullable<LatestReleaseInfo["assetUrls"]> = {
          darwin: [assets.darwin],
          windows: [assets.windows],
          android: [assets.android],
        };
        assetUrls[key] = urls.length ? urls : [assets[key]];
        const sha256: NonNullable<LatestReleaseInfo["sha256"]> = { darwin: "", windows: "", android: "" };
        sha256[key] = String(resp.sha256 || "");
        return {
          version,
          url: String(resp.releaseUrl || "https://github.com/S-shidi/Snet/releases/latest"),
          publishedAt: resp.publishedAt,
          assets,
          assetUrls,
          sha256,
        };
      }
    } catch {
      // Fall through to the public manifests.
    }
  }

  // 2. Aliyun stable manifest (needs CORS on the bucket/CDN for browser fetch).
  const stable = await fetchStableManifest();
  if (stable) return stable;

  // 3. GitHub Releases API (with ghproxy fallback).
  const urls = [
    "https://api.github.com/repos/S-shidi/Snet/releases/latest",
    "https://ghproxy.net/https://api.github.com/repos/S-shidi/Snet/releases/latest",
  ];
  for (const url of urls) {
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => ctrl.abort(), 5000);
    try {
      const res = await fetch(url, { signal: ctrl.signal, headers: { Accept: "application/vnd.github+json" } });
      if (!res.ok) continue;
      const rel = await res.json() as {
        tag_name?: string;
        html_url?: string;
        published_at?: string;
        assets?: Array<{ name?: string; browser_download_url?: string }>;
      };
      const version = String(rel.tag_name || "").trim().replace(/^v/i, "");
      if (!version) continue;
      return {
        version,
        url: String(rel.html_url || "https://github.com/S-shidi/Snet/releases/latest"),
        publishedAt: rel.published_at,
        assets: parseReleaseAssets(version, rel.assets),
      };
    } catch {
      // Try the fallback mirror.
    } finally {
      window.clearTimeout(timer);
    }
  }
  return null;
}

function hasNewClientVersion(): boolean {
  if (!latestRelease || !status?.version) return false;
  return compareClientVersions(status.version, latestRelease.version) < 0;
}

function isFirmwareClient(): boolean {
  return status?.platform === "openwrt" && status?.upgradeSupported === true;
}

function canSelfUpgradeClient(): boolean {
  if (isAndroidClient()) return true;
  if (backend?.hasDaemonControl) return true;
  if (isFirmwareClient() && backend?.startFirmwareUpgrade) return true;
  return false;
}

function isDockerOrWebClient(): boolean {
  return !isAndroidClient() && !backend?.hasDaemonControl;
}

function legalPlatform(): string {
  if (isAndroidClient()) return "android";
  if (backend?.hasDaemonControl) return "desktop";
  return "web";
}

export function openLegalModal(): void {
  openModal({
    title: LEGAL_TITLE,
    body: legalHTML(),
    wide: true,
    footer: '<button data-close class="btn ghost">关闭</button>',
  });
}

function daemonHasCurrentLegal(): boolean {
  return status?.legalAcceptedVersion === LEGAL_VERSION;
}

function localHasCurrentLegal(): boolean {
  return hasCurrentLegalAcceptance(readLocalLegalAcceptance());
}

function hasAnyCurrentLegal(): boolean {
  return daemonHasCurrentLegal() || localHasCurrentLegal();
}

function syncLegalAcceptance(): void {
  if (daemonHasCurrentLegal()) {
    clearLocalLegalAcceptance();
    return;
  }
  if (!localHasCurrentLegal() || !backend?.acceptLegal) return;
  void backend.acceptLegal(LEGAL_VERSION, legalPlatform()).catch(() => {});
}

function markLegalAccepted(): void {
  writeLocalLegalAcceptance(legalPlatform());
  if (backend?.acceptLegal) void backend.acceptLegal(LEGAL_VERSION, legalPlatform()).catch(() => {});
}

function currentPlatformAssetUrl(): string {
  if (!latestRelease) return "https://github.com/S-shidi/Snet/releases/latest";
  if (isAndroidClient()) return latestRelease.assets.android;
  if (isWailsWindows()) return latestRelease.assets.windows;
  if (backend?.hasDaemonControl) return latestRelease.assets.darwin;
  return latestRelease.url;
}

function currentPlatformAssetUrls(): string[] {
  const urls = latestRelease?.assetUrls?.[currentPlatformKey()];
  if (urls && urls.length) return urls;
  const single = currentPlatformAssetUrl();
  return single ? [single] : [];
}

function currentPlatformSha256(): string {
  return latestRelease?.sha256?.[currentPlatformKey()] || "";
}

function renderUpdateBanner(): void {
  const banner = $("#update-banner") as HTMLElement | null;
  const link = $("#update-banner-link") as HTMLAnchorElement | null;
  const version = $("#update-banner-version") as HTMLElement | null;
  if (!banner || !link || !version || !latestRelease || !hasNewClientVersion()) {
    if (banner) banner.hidden = true;
    return;
  }
  link.href = latestRelease.url;
  version.textContent = `v${latestRelease.version}`;
  banner.hidden = false;
}

function renderAboutUpdateState(root?: ParentNode | null): void {
  const scope = root || document;
  const el = scope.querySelector<HTMLElement>("#about-update");
  const upgradeBtn = scope.querySelector<HTMLButtonElement>("#btn-do-upgrade");
  const dockerBox = scope.querySelector<HTMLElement>("#about-docker-upgrade");
  const dockerVer = scope.querySelector<HTMLElement>("#docker-new-ver");
  const releaseLink = scope.querySelector<HTMLAnchorElement>("#about-release-link");
  const manualLink = scope.querySelector<HTMLAnchorElement>("#upgrade-manual-link");

  if (releaseLink && latestRelease?.url) releaseLink.href = latestRelease.url;
  if (manualLink && latestRelease?.url) manualLink.href = latestRelease.url;

  if (!el) return;
  if (!latestRelease) {
    el.className = "about-update";
    el.textContent = updateCheckDone ? "无法检查更新" : "正在检查更新…";
    if (upgradeBtn) upgradeBtn.hidden = true;
    if (dockerBox) dockerBox.hidden = true;
    return;
  }
  const hasNew = hasNewClientVersion();
  el.className = hasNew ? "about-update new" : "about-update ok";
  el.textContent = hasNew ? `发现新版本 v${latestRelease.version}` : "已是最新版本";

  const upgrading = currentUpgradeState.state === "downloading" ||
    currentUpgradeState.state === "verifying" ||
    currentUpgradeState.state === "installing" ||
    currentUpgradeState.state === "restarting";

  if (upgradeBtn) {
    if (hasNew && canSelfUpgradeClient()) {
      upgradeBtn.hidden = false;
      upgradeBtn.disabled = upgrading;
      upgradeBtn.textContent = upgrading ? "正在升级…" : `立即升级 v${latestRelease.version}`;
    } else {
      upgradeBtn.hidden = true;
    }
  }

  if (dockerBox) {
    if (hasNew && isDockerOrWebClient() && !canSelfUpgradeClient()) {
      dockerBox.hidden = false;
      if (dockerVer) dockerVer.textContent = `v${latestRelease.version}`;
    } else {
      dockerBox.hidden = true;
    }
  }

  renderUpgradeProgressBox(scope);
}

function renderUpgradeProgressBox(root?: ParentNode | null): void {
  const scope = root || document;
  const box = scope.querySelector<HTMLElement>("#about-upgrade-progress");
  if (!box) return;
  const st = currentUpgradeState;
  if (st.state === "idle") {
    box.hidden = true;
    return;
  }
  box.hidden = false;

  const msgEl = scope.querySelector<HTMLElement>("#upgrade-progress-msg");
  const pctEl = scope.querySelector<HTMLElement>("#upgrade-progress-pct");
  const fillEl = scope.querySelector<HTMLElement>("#upgrade-progress-fill");
  const metaEl = scope.querySelector<HTMLElement>("#upgrade-progress-meta");
  const errBox = scope.querySelector<HTMLElement>("#upgrade-error-box");
  const errLog = scope.querySelector<HTMLElement>("#upgrade-error-log");

  const pct = Math.max(0, Math.min(100, Math.round(st.percent || 0)));
  const okState = st.state === "restarting" || st.state === "success";
  if (pctEl) pctEl.textContent = st.state === "error" ? "失败" : st.state === "success" ? "完成" : `${pct}%`;
  if (fillEl) {
    fillEl.style.width = `${st.state === "error" || st.state === "success" ? 100 : pct}%`;
    fillEl.className = `upgrade-progress-fill ${st.state === "error" ? "is-error" : okState ? "is-ok" : ""}`;
  }
  if (msgEl) {
    msgEl.className = `upgrade-progress-msg ${st.state === "error" ? "err" : okState ? "ok" : ""}`;
    msgEl.textContent = st.message || (
      st.state === "downloading" ? "正在下载更新包…" :
      st.state === "verifying" ? "正在校验安装包…" :
      st.state === "installing" ? "正在安装更新…" :
      st.state === "restarting" ? "升级完成，即将重启" :
      st.state === "success" ? "升级成功" :
      st.state === "error" ? "升级失败" : "准备升级…"
    );
  }
  if (metaEl) {
    if (st.total > 0 && st.downloaded >= 0) {
      metaEl.textContent = `${fmtBytes(st.downloaded)} / ${fmtBytes(st.total)}`;
      metaEl.hidden = false;
    } else if (st.downloaded > 0) {
      metaEl.textContent = `已下载 ${fmtBytes(st.downloaded)}`;
      metaEl.hidden = false;
    } else {
      metaEl.textContent = "";
      metaEl.hidden = true;
    }
  }
  if (errBox && errLog) {
    if (st.state === "error") {
      errBox.hidden = false;
      errLog.textContent = st.error || st.message || "下载或覆盖安装失败";
    } else {
      errBox.hidden = true;
      errLog.textContent = "";
    }
  }
}

function applyUpgradeProgress(next: UpgradeProgress): void {
  currentUpgradeState = next;
  renderAboutUpdateState(document);
}

function startDesktopUpgradePolling(): void {
  if (desktopUpgradeTimer !== null) {
    window.clearInterval(desktopUpgradeTimer);
    desktopUpgradeTimer = null;
  }
  desktopUpgradeTimer = window.setInterval(async () => {
    if (!backend.desktopUpgradeStatus) return;
    try {
      const st = await backend.desktopUpgradeStatus();
      applyUpgradeProgress(st);
      if (st.state === "error") {
        toast(st.error || "升级失败，请在设置中手动下载安装", "err");
        if (desktopUpgradeTimer !== null) {
          window.clearInterval(desktopUpgradeTimer);
          desktopUpgradeTimer = null;
        }
      } else if (st.state === "idle") {
        if (desktopUpgradeTimer !== null) {
          window.clearInterval(desktopUpgradeTimer);
          desktopUpgradeTimer = null;
        }
      } else if (st.state === "restarting") {
        toast("升级完成，即将重启");
      }
    } catch {
      // During app restart the webview proxy briefly disconnects; keep the
      // "restarting" state on screen if we already reached it.
      if (currentUpgradeState.state === "installing" || currentUpgradeState.state === "restarting") {
        applyUpgradeProgress({
          ...currentUpgradeState,
          state: "restarting",
          percent: 100,
          message: "升级完成，即将重启…",
        });
      }
    }
  }, 250);
}

function stopFirmwareUpgradePolling(): void {
  if (firmwareUpgradeTimer !== null) {
    window.clearInterval(firmwareUpgradeTimer);
    firmwareUpgradeTimer = null;
  }
}

function finishFirmwareUpgrade(st: UpgradeProgress, targetVer: string): void {
  stopFirmwareUpgradePolling();
  const version = st.version || targetVer;
  applyUpgradeProgress({
    ...st,
    state: "success",
    version,
    downloaded: st.downloaded || 0,
    total: st.total || 0,
    percent: 100,
    message: `已升级到 v${version}`,
    error: undefined,
  });
  try { localStorage.setItem("snet_upgrade_target", version); } catch { /* ignore */ }
  toast(`已升级到 v${version}，请重新登录`);
  window.setTimeout(() => window.location.reload(), 1500);
}

function startFirmwareUpgradePolling(targetVer: string): void {
  stopFirmwareUpgradePolling();
  const started = Date.now();

  const finishFromResult = async (): Promise<boolean> => {
    if (!backend.firmwareUpgradeResult) return false;
    try {
      const res = await backend.firmwareUpgradeResult();
      if (res.state === "success") {
        finishFirmwareUpgrade(res, targetVer);
        return true;
      }
      if (res.state === "error") {
        stopFirmwareUpgradePolling();
        applyUpgradeProgress(res);
        toast(res.error || "升级失败，已回滚到原版本", "err");
        return true;
      }
    } catch {
      // Keep polling; the device may still be restarting.
    }
    return false;
  };

  const tick = async () => {
    if (!backend.firmwareUpgradeStatus) return;
    try {
      const st = await backend.firmwareUpgradeStatus();
      if (st.state === "success") {
        finishFirmwareUpgrade(st, targetVer);
        return;
      }
      if (st.state === "error") {
        stopFirmwareUpgradePolling();
        applyUpgradeProgress(st);
        toast(st.error || "升级失败，已回滚到原版本", "err");
        return;
      }
      if (st.state === "idle" && Date.now() - started > 3000) {
        if (await finishFromResult()) return;
      }
      applyUpgradeProgress(st);
    } catch {
      // A restart drops the web session (sessions live in snetd memory) and
      // briefly disconnects the page. Read the result file, which stays
      // readable without a session.
      applyUpgradeProgress({
        ...currentUpgradeState,
        state: "restarting",
        percent: 100,
        message: "服务正在重启…",
      });
      if (await finishFromResult()) return;
      if (Date.now() - started > 5*60*1000) {
        stopFirmwareUpgradePolling();
        toast("升级状态未知，请刷新页面查看版本", "err");
      }
    }
  };

  firmwareUpgradeTimer = window.setInterval(() => { void tick(); }, 1000);
  void tick();
}

async function triggerClientUpgrade(): Promise<void> {
  if (!latestRelease || !hasNewClientVersion()) {
    toast("当前已是最新版本");
    return;
  }
  const targetVer = latestRelease.version;
  if (isDockerOrWebClient() && !canSelfUpgradeClient()) {
    renderAboutUpdateState(document);
    return;
  }

  // Start directly: the upgrade button is already an explicit confirmation,
  // and a nested confirm dialog would replace the settings modal that hosts
  // the progress box, leaving the user with no status while the upgrade runs.
  toast("正在后台下载更新，请保持 Snet 运行");

  const assetUrl = currentPlatformAssetUrl();
  const assetUrls = currentPlatformAssetUrls();
  const sha256 = currentPlatformSha256();
  if (isAndroidClient()) {
    const bridge = (globalThis as any).SnetAndroid;
    if (!bridge || typeof bridge.downloadAndInstallApk !== "function") {
      applyUpgradeProgress({
        state: "error",
        version: targetVer,
        downloaded: 0,
        total: 0,
        percent: 0,
        message: "当前 Android 客户端版本不支持应用内下载，请手动下载安装",
        error: "SnetAndroid.downloadAndInstallApk 未绑定",
      });
      return;
    }
    (globalThis as any).__snetOnUpgradeProgress = (p: any) => {
      applyUpgradeProgress({
        state: p?.state || "downloading",
        version: targetVer,
        message: p?.message || "",
        downloaded: Number(p?.downloaded) || 0,
        total: Number(p?.total) || 0,
        percent: Number(p?.percent) || 0,
        error: p?.error ? String(p.error) : undefined,
      });
    };
    applyUpgradeProgress({
      state: "downloading",
      version: targetVer,
      downloaded: 0,
      total: 0,
      percent: 0,
      message: "正在连接下载服务器…",
    });
    try {
      bridge.downloadAndInstallApk(assetUrl, JSON.stringify(assetUrls), sha256);
    } catch (e) {
      applyUpgradeProgress({
        state: "error",
        version: targetVer,
        downloaded: 0,
        total: 0,
        percent: 0,
        message: `启动 APK 下载失败: ${e}`,
        error: String(e),
      });
    }
    return;
  }

  if (backend.hasDaemonControl && backend.startDesktopUpgrade) {
    applyUpgradeProgress({
      state: "downloading",
      version: targetVer,
      downloaded: 0,
      total: 0,
      percent: 0,
      message: "正在启动升级任务…",
    });
    try {
      const st = await backend.startDesktopUpgrade({ version: targetVer, assetUrl, assetUrls, sha256 });
      applyUpgradeProgress(st);
      startDesktopUpgradePolling();
    } catch (e) {
      applyUpgradeProgress({
        state: "error",
        version: targetVer,
        downloaded: 0,
        total: 0,
        percent: 0,
        message: `启动升级失败: ${e}`,
        error: String(e),
      });
    }
    return;
  }

  if (isFirmwareClient() && backend.startFirmwareUpgrade) {
    applyUpgradeProgress({
      state: "downloading",
      version: targetVer,
      downloaded: 0,
      total: 0,
      percent: 0,
      message: "正在启动固件升级…",
    });
    try {
      const st = await backend.startFirmwareUpgrade({ version: targetVer });
      applyUpgradeProgress(st);
      startFirmwareUpgradePolling(targetVer);
    } catch (e) {
      applyUpgradeProgress({
        state: "error",
        version: targetVer,
        downloaded: 0,
        total: 0,
        percent: 0,
        message: `启动固件升级失败: ${e}`,
        error: String(e),
      });
    }
  }
}

function checkForUpdatesOnce(force = false): Promise<void> {
  if (!status?.version) return Promise.resolve();
  if (!force && updateCheckPromise) return updateCheckPromise;
  updateCheckPromise = (async () => {
    const rel = await fetchLatestRelease();
    if (rel || !latestRelease) {
      latestRelease = rel;
    }
    updateCheckDone = true;
    renderUpdateBanner();
    renderAboutUpdateState(document);
  })();
  return updateCheckPromise;
}

/* ── Refresh ──────────────────────────────────────────────────── */
let refreshing = false;
let refreshAgain = false;
let optionalRefreshing = false;
let optionalRefreshForce = false;
let lastAndroidNetSig = "";
// Initial boot is intentionally blocking: the shell stays hidden behind the
// explicit startup overlay until local status and the first network snapshot
// are both available. Background enrichment starts only after appReady.
let appReady = false;
let bootPromise: Promise<void> | null = null;
let startupTitle = "正在启动 Snet";
let startupText = "正在连接后台服务，请稍候…";
function sleep(ms: number) { return new Promise<void>((resolve) => window.setTimeout(resolve, ms)); }
function showStartupState(title: string, text: string) {
  startupTitle = title;
  startupText = text;
  const t = $("#startup-title");
  const x = $("#startup-text");
  if (t) t.textContent = title;
  if (x) x.textContent = text;
  const box = $("#startup-state");
  if (box) box.hidden = false;
  document.body.classList.add("app-booting");
}

// Android needs a new VpnService.Builder when the set of joined networks (or
// their assigned IP/subnet) changes. The native shell exposes this callback;
// other platforms simply have no SnetAndroid object.
function syncAndroidVpnState() {
  const bridge = (globalThis as any).SnetAndroid;
  if (!bridge || typeof bridge.setVpnActive !== "function") return;
  // A transient status failure must not tear down a working VPN.
  if (!status) return;
  const active = (status.networks ?? []).some((n) => n.active && n.serverState !== "gone");
  try {
    bridge.setVpnActive(active);
  } catch {
    // Ignore a stale WebView bridge; the next status refresh retries.
  }
}

function isAndroidClient(): boolean {
  return !!(globalThis as any).SnetAndroid;
}

async function confirmAndroidSingleNetwork(action: string, nextNid = ""): Promise<boolean> {
  if (!isAndroidClient() || !status) return true;
  const current = (status.networks ?? []).find(
    (n) => n.active && n.serverState !== "gone" && n.networkId !== nextNid,
  );
  if (!current) return true;
  return confirmDialog(
    "切换网络",
    `Android 当前仅支持一个网络同时在线。${action}会断开「${current.name || current.networkId}」，是否继续？`,
    true,
  );
}

function notifyAndroidNetworkConfig() {
  const bridge = (globalThis as any).SnetAndroid;
  if (!bridge || typeof bridge.onNetworksChanged !== "function") return;
  const sig = (status?.networks ?? [])
    .map((n) => `${n.networkId}:${n.ip || ""}:${n.subnet || ""}:${n.active ? 1 : 0}:${(n.peerSubnets ?? []).slice().sort().join(",")}`)
    .sort()
    .join("|");
  if (!sig || sig === lastAndroidNetSig) return;
  lastAndroidNetSig = sig;
  try {
    bridge.onNetworksChanged();
  } catch {
    // The WebView can outlive the Activity bridge; status polling continues.
  }
}
let desktopDaemon = { running: false, starting: false, error: "" };
let desktopPollTimer: number | undefined;
let detailNid: string | null = null;
let detailPendingId: string | null = null;
let detailMoreOpen = false;
let lastDetailHTML = "";
let lastNetHTML = "";
let lastEmptyHTML = "";
let lastTabsHTML = "";
async function refreshAfterDeviceChange() {
  // Bypass peer/owner cache TTLs so a route, rename or IP change is visible
  // immediately instead of waiting for the next background poll.
  await refresh(true);
}

function applyStatusMeta(): void {
  try {
    const target = localStorage.getItem("snet_upgrade_target");
    if (target && status?.version && compareClientVersions(status.version, target) >= 0) {
      localStorage.removeItem("snet_upgrade_target");
      toast(`已升级到 v${status.version}`);
    }
  } catch {
    // localStorage is unavailable in some embedded views.
  }
  const notice = status?.notice;
  if (notice?.text) {
    let seen = "";
    try {
      seen = localStorage.getItem("snet-notice") || "";
    } catch {
      // localStorage is unavailable in some embedded views.
    }
    if (seen !== notice.text) {
      try {
        localStorage.setItem("snet-notice", notice.text);
      } catch {
        // Ignore; the toast still shows on this refresh.
      }
      toast(notice.text);
    }
  }
}

async function fetchStatus(): Promise<DaemonStatus | null> {
  try {
    const next = await withTimeout(backend.status(), 5000, "状态加载超时");
    // backend.status() returns null on transport errors; keep the last known
    // snapshot instead of re-showing the initial boot screen.
    if (next) status = next;
  } catch {
    // Keep the last known snapshot on a transient poll timeout.
  }
  applyStatusMeta();
  return status;
}

function renderAll(): void {
  renderHeader();
  renderNetworks();
  renderNetworkDetail();
  renderStatus();
  maybeShowOnboarding();
  notifyAndroidNetworkConfig();
  syncAndroidVpnState();
}

async function loadInitialNetworkData(): Promise<void> {
  if (!status) return;
  await Promise.all([
    refreshOwnerInfo(true),
    refreshPeerSubnets(true),
    refreshWireGuardExports(true),
    refreshIngressInfo(true),
    refreshServicesInfo(true),
  ]);
}

async function bootApp(): Promise<void> {
  if (appReady) return;
  if (bootPromise) return bootPromise;
  bootPromise = (async () => {
    showStartupState("正在启动 Snet", "正在连接后台服务，请稍候…");
    const startedAt = Date.now();
    while (true) {
      await fetchStatus();
      if (status) {
        renderHeader();
        if (status.starting) {
          showStartupState("正在启动 Snet", "后台服务正在恢复网络连接，请稍候…");
          await sleep(250);
          continue;
        }
        break;
      }
      showStartupState(
        desktopDaemon.error ? "后台服务启动失败" : "正在启动 Snet",
        desktopDaemon.error
          ? "请点击右上角“重试”，或打开设置导出诊断日志。"
          : "正在连接后台服务，请稍候…",
      );
      // Keep polling, but back off slightly if the local daemon never comes up
      // so the page does not hammer the loopback socket.
      await sleep(Date.now() - startedAt > 5000 ? 800 : 250);
    }
    // Never hold the whole UI behind remote network/member/ingress calls: a
    // slow or unreachable coordination server must not delay first paint.
    appReady = true;
    document.body.classList.remove("app-booting");
    renderAll();
    refreshScreenShareRequests();
    refreshFileTransfers();
    window.setInterval(() => { if (!document.hidden) refreshScreenShareRequests(); }, 2000);
    window.setInterval(() => { if (!document.hidden) refreshFileTransfers(); }, 1500);
    startBackgroundRefresh(true);
    void checkForUpdatesOnce();
    flushPendingInviteDeepLink();
  })().finally(() => {
    bootPromise = null;
  });
  return bootPromise;
}

async function refreshReady(): Promise<void> {
  if (refreshing) {
    refreshAgain = true;
    return;
  }
  refreshing = true;
  do {
    refreshAgain = false;
    await fetchStatus();
    renderHeader();
    renderNetworks();
    renderNetworkDetail();
    renderStatus();
    maybeShowOnboarding();
    notifyAndroidNetworkConfig();
    syncAndroidVpnState();
    void checkForUpdatesOnce();
    if (status) {
      startBackgroundRefresh();
      void refreshFileTransfers();
    }
  } while (refreshAgain);
  refreshing = false;
}

async function refresh(force = false): Promise<void> {
  if (!appReady) {
    await bootApp();
    return;
  }
  if (!force) {
    await refreshReady();
    return;
  }
  // Explicit refresh / reconnect / post-edit path: redraw from local status
  // immediately and refresh remote enrichments in the background. Waiting on
  // an unreachable server here used to freeze dialogs and route toggles.
  lastOwnerFetch = 0;
  lastPeerSubnetsFetch = 0;
  lastIngressFetch = 0;
  lastServicesFetch = 0;
  await fetchStatus();
  if (!appReady || !status) return;
  lastDetailHTML = "";
  renderHeader();
  renderNetworks();
  renderNetworkDetail();
  renderStatus();
  maybeShowOnboarding();
  notifyAndroidNetworkConfig();
  syncAndroidVpnState();
  startBackgroundRefresh(true);
  void refreshFileTransfers();
  void checkForUpdatesOnce();
}

function startBackgroundRefresh(force = false): void {
  if (!appReady) return;
  if (optionalRefreshing) {
    if (force) optionalRefreshForce = true;
    return;
  }
  optionalRefreshing = true;
  optionalRefreshForce = false;
  void Promise.all([
    refreshOwnerInfo(force),
    refreshPeerSubnets(force),
    refreshWireGuardExports(force),
    refreshIngressInfo(force),
    refreshServicesInfo(force),
  ]).then(() => {
    if (!appReady || !status) return;
    renderHeader();
    renderNetworks();
    renderNetworkDetail();
    renderStatus();
    if (force && detailNid) scheduleStartupServiceProbe(detailNid);
  }).catch(() => {
    // Enrichment is best-effort; cached data stays on screen.
  }).finally(() => {
    optionalRefreshing = false;
    if (optionalRefreshForce) {
      optionalRefreshForce = false;
      startBackgroundRefresh(true);
    }
  });
}

/* ── Owner info cache ─────────────────────────────────────────── */
const ownerInfo: Record<string, NetInfoDetail> = {};
const ingressInfo: Record<string, IngressRoute[]> = {};
const ingressAllowBusy = new Set<string>();
const servicesInfo: Record<string, NetworkService[]> = {};
let lastServicesFetch = 0;
type ServiceProbeCacheEntry = { at: number; pending: boolean; ok: boolean; code?: string; error?: string };
const serviceProbeCache: Record<string, ServiceProbeCacheEntry> = {};
const serviceProbeInflight = new Set<string>();
const serviceProbeControllers = new Set<AbortController>();

/* ── Card-level expand/collapse (persisted per card type) ─────── */
const CARD_COLLAPSE_PREFIX = "snet.detail.card.";
const CARD_CHEVRON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="16" height="16" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>';

function isCardCollapsed(card: string): boolean {
  try { return localStorage.getItem(`${CARD_COLLAPSE_PREFIX}${card}.collapsed`) === "1"; } catch { return false; }
}

function setCardCollapsed(card: string, collapsed: boolean): void {
  try { localStorage.setItem(`${CARD_COLLAPSE_PREFIX}${card}.collapsed`, collapsed ? "1" : "0"); } catch { /* storage unavailable */ }
}

type DetailLayoutMode = "tabs" | "cards";
type DetailMainTabKey = "members" | "ingress" | "services" | "routes";
const DETAIL_LAYOUT_KEY = "snet.detail.layout";
const DETAIL_TAB_PREFIX = "snet.detail.tab.";
const DETAIL_MAIN_TABS: DetailMainTabKey[] = ["members", "ingress", "services", "routes"];

function getDetailLayoutMode(): DetailLayoutMode {
  try { return localStorage.getItem(DETAIL_LAYOUT_KEY) === "cards" ? "cards" : "tabs"; } catch { return "tabs"; }
}

function setDetailLayoutMode(mode: DetailLayoutMode): void {
  try { localStorage.setItem(DETAIL_LAYOUT_KEY, mode); } catch { /* storage unavailable */ }
}

function getDetailMainTab(nid: string): DetailMainTabKey {
  try {
    const v = localStorage.getItem(DETAIL_TAB_PREFIX + nid) || "";
    return DETAIL_MAIN_TABS.includes(v as DetailMainTabKey) ? v as DetailMainTabKey : "members";
  } catch { return "members"; }
}

function setDetailMainTab(nid: string, tab: DetailMainTabKey): void {
  try { localStorage.setItem(DETAIL_TAB_PREFIX + nid, tab); } catch { /* storage unavailable */ }
}

function cardSectionAttrs(card: string): string {
  // Tab layout shows one card at a time and has no collapse affordance; always
  // render expanded so a card previously collapsed in flat layout cannot hide.
  const collapsed = getDetailLayoutMode() !== "tabs" && isCardCollapsed(card);
  return `data-card="${card}" data-collapsed="${collapsed ? "1" : "0"}"`;
}

function cardHeadAttrs(card: string): string {
  return `data-card-head="${card}"`;
}

function cardCollapseBtn(card: string): string {
  const collapsed = isCardCollapsed(card);
  const label = collapsed ? "展开" : "收起";
  return `<button type="button" class="card-collapse-btn" aria-expanded="${!collapsed}" aria-controls="card-body-${card}" title="${label}" aria-label="${label}">${CARD_CHEVRON}</button>`;
}

function cardBodyWrap(card: string, inner: string): string {
  return `<div class="card-body" id="card-body-${card}">${inner}</div>`;
}

const DETAIL_CARD_ICONS: Record<string, string> = {
  ingress: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.6 3.8 5.6 3.8 9S14.5 18.4 12 21M12 3c-2.5 2.6-3.8 5.6-3.8 9s1.3 6.4 3.8 9"/></svg>',
  services: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M13 2 4.5 13.2H11L10 22l8.8-11.5H12L13 2Z"/></svg>',
  subnet: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="5" cy="18" r="2.4"/><circle cx="19" cy="6" r="2.4"/><path d="M7.4 18h5.2a3 3 0 0 0 3-3v-3.5a3 3 0 0 0-3-3H9.8"/><path d="m11.8 6.5 2 2-2 2"/></svg>',
  members: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="9" cy="8" r="3.2"/><path d="M3.5 20a5.5 5.5 0 0 1 11 0"/><circle cx="17.2" cy="9.3" r="2.5"/><path d="M16 14.7a4.6 4.6 0 0 1 4.8 4.6"/></svg>',
};

function detailCardIcon(card: string): string {
  const svg = DETAIL_CARD_ICONS[card];
  return svg ? `<span class="detail-card-icon" aria-hidden="true">${svg}</span>` : "";
}

function cardHeadRight(actions: string, card: string): string {
  return `<div class="card-head-right">${actions}${cardCollapseBtn(card)}</div>`;
}

// One card shell for every network-detail section: identical header height,
// centering, collapse affordance and action placement.
function detailCardHTML(opts: {
  card: string;
  title: string;
  hint?: string;
  actions?: string;
  body: string;
  className?: string;
}): string {
  const icon = detailCardIcon(opts.card);
  const hint = opts.hint
    ? (DETAIL_CARD_ICONS[opts.card]
      ? `<span class="detail-count-tag">${esc(opts.hint)}</span>`
      : `<span class="hint">${esc(opts.hint)}</span>`)
    : "";
  const noActionsClass = opts.actions ? "" : " detail-card-no-actions";
  return `<section class="detail-card${noActionsClass}${opts.className ? " " + opts.className : ""}" ${cardSectionAttrs(opts.card)} aria-label="${esc(opts.title)}">
    <div class="detail-card-head" ${cardHeadAttrs(opts.card)}>
      <div class="detail-card-title">${icon}<h3>${esc(opts.title)}</h3>${hint}</div>
      ${cardHeadRight(opts.actions || "", opts.card)}
    </div>
    ${cardBodyWrap(opts.card, opts.body)}
  </section>`;
}

async function openExternalUrl(url: string): Promise<boolean> {
  if (!url) return false;
  if (backend.openExternal) {
    try { return await backend.openExternal(url); } catch { return false; }
  }
  try {
    const w = window.open(url, "_blank", "noopener");
    return w !== null;
  } catch {
    return false;
  }
}
// WireGuard exports are stored by the local daemon (never the coordination
// server) and fetched here so each generated device card can reopen its
// config/QR after a page refresh.
const wgExports: Record<string, Record<string, WireGuardExport>> = {};
let lastOwnerFetch = 0;

type BackoffState = { failures: number; until: number };
const ownerBackoff = new Map<string, BackoffState>();
const peerBackoff = new Map<string, BackoffState>();
const ingressBackoff = new Map<string, BackoffState>();
const servicesBackoff = new Map<string, BackoffState>();
const wgExportBackoff = new Map<string, BackoffState>();
const refreshFlights = new Map<string, Promise<unknown>>();

function singleFlight<T>(key: string, fn: () => Promise<T>, force = false): Promise<T> {
  const existing = refreshFlights.get(key) as Promise<T> | undefined;
  if (existing && !force) return existing;
  const p = fn().finally(() => {
    if (refreshFlights.get(key) === p) refreshFlights.delete(key);
  });
  refreshFlights.set(key, p);
  return p;
}

function backoffRemaining(map: Map<string, BackoffState>, key: string, force: boolean): number {
  if (force) return 0;
  const b = map.get(key);
  return b && b.until > Date.now() ? b.until - Date.now() : 0;
}

function noteRefreshFailure(map: Map<string, BackoffState>, key: string): void {
  const prev = map.get(key);
  const failures = Math.min((prev?.failures ?? 0) + 1, 5);
  map.set(key, { failures, until: Date.now() + Math.min(30000, 1000 * 2 ** failures) });
}

function noteRefreshSuccess(map: Map<string, BackoffState>, key: string): void {
  map.delete(key);
}

async function refreshOwnerInfo(force = false) {
  const now = Date.now();
  if (!force && now - lastOwnerFetch < 4000) return;
  lastOwnerFetch = now;
  if (!status) return;
  // Refresh network info for every live membership: members also use it for
  // the target-route card and active/pending route state. Previously only
  // owner networks refreshed here, leaving member detail stale until restart.
  const nets = (status.networks ?? []).filter((n) => n.serverState !== "gone");
  await Promise.all(
    nets.map(async (n) => {
      if (backoffRemaining(ownerBackoff, n.networkId, force) > 0) return;
      try {
        const info = await singleFlight(`owner:${n.networkId}`, () =>
          withTimeout(backend.netinfo(n.networkId, true), 3000, "网络详情加载超时"), force);
        ownerInfo[n.networkId] = info;
        noteRefreshSuccess(ownerBackoff, n.networkId);
      } catch {
        noteRefreshFailure(ownerBackoff, n.networkId);
        // Keep the last successful snapshot on a transient timeout; a cold
        // boot simply renders without owner enrichment until the next retry.
      }
    }),
  );
}

/* ── Peer advertised subnets (any member) ─────────────────────── */
// Full peer snapshots are kept for the path monitor so it can show names,
// virtual IPs and direct-path details without issuing another request.
const peerDetails: Record<string, PeersResp> = {};
const peerErrors: Record<string, string> = {};
// Member online counts come from the coordination server's LastSeen window
// (the same source the Android client uses). WireGuard handshake age only
// proves recent data-plane traffic, so an idle-but-connected member would
// otherwise be miscounted as offline.
const peerSummary: Record<string, { online: number; total: number }> = {};
let lastPeerSubnetsFetch = 0;

function withTimeout<T>(p: Promise<T>, ms: number, message: string): Promise<T> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(message)), ms);
    p.then(
      (value) => { clearTimeout(timer); resolve(value); },
      (err) => { clearTimeout(timer); reject(err); },
    );
  });
}

async function refreshPeerSubnets(force = false) {
  const now = Date.now();
  if (!force && now - lastPeerSubnetsFetch < 5000) return;
  lastPeerSubnetsFetch = now;
  if (!status) return;
  await Promise.all(
    (status.networks ?? []).map(async (n) => {
      if (backoffRemaining(peerBackoff, n.networkId, force) > 0) return;
      try {
        const r = await singleFlight(`peers:${n.networkId}`, () =>
          withTimeout(backend.peers(n.networkId, force), 3000, "成员信息加载超时"), force);
        peerDetails[n.networkId] = r;
        delete peerErrors[n.networkId];
        noteRefreshSuccess(peerBackoff, n.networkId);
        const list = r.peers ?? [];
        const selfOnline = r.self ? !!r.self.online : false;
        peerSummary[n.networkId] = {
          online: list.filter((p) => p.online).length + (selfOnline ? 1 : 0),
          total: list.length + 1,
        };
      } catch (e) {
        noteRefreshFailure(peerBackoff, n.networkId);
        // A slow/unreachable coordination request is often transient. Keep the
        // last successful snapshot instead of flashing a fatal error and
        // blanking the member cards.
        if (!peerDetails[n.networkId]) {
          delete peerSummary[n.networkId];
          peerErrors[n.networkId] = "该网络已失效或加载失败";
        }
      }
    }),
  );
}

/* ── Header ───────────────────────────────────────────────────── */
/* ── Header ───────────────────────────────────────────────────── */
function isWailsWindows(): boolean {
  return backend.hasDaemonControl && /Windows/i.test(`${navigator.userAgent} ${navigator.platform}`);
}

function renderHeader() {
  refreshNativeScreenShareState();
  const dot = $("#daemon-state") as HTMLElement;
  const ver = $("#app-version") as HTMLElement | null;
  if (ver) {
    const v = status?.version;
    if (v) {
      ver.textContent = /^v/i.test(v) ? v : "v" + v;
      ver.hidden = false;
    } else {
      ver.hidden = true;
    }
  }
  if (!dot) return;
  if (backend.hasDaemonControl) {
    const btn = $("#header-svc-btn") as HTMLButtonElement;
    if (isWailsWindows()) {
      const err = desktopDaemon.error;
      dot.className = status ? (status.starting ? "live-dot" : "live-dot ok") : err ? "live-dot err" : "live-dot";
      dot.textContent = status ? (status.starting ? "启动中…" : "运行中") : err ? "服务启动失败" : "正在连接服务…";
      if (btn) {
        btn.hidden = !err;
        btn.disabled = false;
        if (err) {
          btn.textContent = "重试";
          btn.title = err;
          btn.onclick = () => void retryDesktopDaemon();
        }
      }
      return;
    }
    if (status) {
      dot.className = status.starting ? "live-dot" : "live-dot ok";
      dot.textContent = status.starting ? "启动中…" : "运行中";
    } else {
      dot.className = "live-dot err";
      dot.textContent = "未运行";
    }
    if (btn) {
      btn.hidden = !!status;
      btn.disabled = false;
      if (!status) {
        btn.textContent = "启动";
        btn.title = "启动系统后台守护进程（可能弹出管理员密码框）";
        btn.onclick = () => void ensureDaemon();
      }
    }
  } else {
    // Web mode: always show running
    dot.className = "live-dot ok";
    dot.textContent = "snetd";
  }
}

/* ── Network cards ────────────────────────────────────────────── */
function netCard(n: { networkId: string; name?: string; ip?: string; subnet?: string; interface?: string; active?: boolean; owner?: boolean; serverState?: string; error?: string; state?: string; peerStats?: Record<string, { RxBytes?: number; TxBytes?: number; LastHandshakeSec?: number }>; visibility?: string; description?: string; tags?: string[]; role?: string }): string {
  const gone = n.serverState === "gone";
  const linked = !!n.interface;
  const hasErr = !!n.error && !gone;
  const state = gone ? "已删除" : hasErr ? "异常" : linked ? "已链接" : n.active ? "未就绪" : "未链接";
  const cls = gone ? "gone" : hasErr ? "err" : linked ? "ok" : n.active ? "warn" : "off";
  const peers = n.peerStats ?? {};
  const total = Object.keys(peers).length;
  const detail = n.owner ? ownerInfo[n.networkId] : undefined;
  const summary = peerSummary[n.networkId];
  const memberTotal = detail ? detail.nodes?.length ?? total + 1 : summary?.total ?? total + 1;
  const memberOnline = detail
    ? (detail.nodes ?? []).filter((nd) => nd.online).length
    : summary?.online ?? onlineCount(n) + (linked ? 1 : 0);
  const pendingCount = detail?.pendingCount ?? detail?.pending?.length ?? 0;
  const sharePill = (n.visibility === "shareable") ? `<span class="pill share" title="可被社区发现">shareable</span>` : "";
  const memberLine = gone
    ? `<span class="muted">已失效</span>`
    : memberTotal <= 1
      ? `<span class="muted">暂无其他成员</span>`
      : `<button type="button" data-act="members" class="meta-link">成员 <b>${memberOnline}/${memberTotal}</b> 在线</button>`;
  const tx = Object.values(peers).reduce((a, p) => a + (p.TxBytes ?? 0), 0);
  const rx = Object.values(peers).reduce((a, p) => a + (p.RxBytes ?? 0), 0);
  const pendingPill = !gone && pendingCount > 0 ? `<button class="pill pending" data-act="show-pending" title="点击查看待批准请求">待批准 (${pendingCount})</button>` : "";
  const notifyPending = !gone ? pendingNotificationCount(n.networkId) : 0;
  const notifyPill = notifyPending > 0 ? `<span class="pill warn notify-pending-pill" title="文件互传、远程屏幕或网络审批待处理请求">待处理 (${notifyPending})</span>` : "";
  const err = gone ? `<p class="msg">${esc(n.error || "该网络已在服务端被删除")}</p>` : n.error ? `<p class="msg">${esc(n.error)}</p>` : "";
  return `
  <div class="net" data-nid="${esc(n.networkId)}" data-owner="${n.owner ? "1" : "0"}" ${gone ? 'data-gone="1"' : ""}>
    <div class="net-row">
      <div class="net-main">
        <div class="net-name">${esc(n.name || n.networkId)} ${sharePill} ${pendingPill} ${notifyPill}</div>
        <div class="net-meta">
          <span>IP <code>${esc(n.ip ?? "-")}</code></span>
          <span>网段 <code>${esc(n.subnet ?? "-")}</code></span>
        </div>
        <div class="net-stats">${memberLine}<span>收 <b>${fmtBytes(rx)}</b></span><span>发 <b>${fmtBytes(tx)}</b></span></div>
      </div>
      <div class="net-side">
        <span class="pill ${cls}">${state}</span>
        <div class="net-menu-wrap">
          <button class="net-more" data-act="more" title="更多操作" aria-haspopup="menu">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="5" r="1.8"/><circle cx="12" cy="12" r="1.8"/><circle cx="12" cy="19" r="1.8"/></svg>
          </button>
        </div>
        <label class="switch" title="${gone ? "该网络已删除" : linked ? "断开该网络" : "连接该网络"}">
          <input type="checkbox" data-act="toggle" ${n.active ? "checked" : ""} ${gone ? "disabled" : ""} />
          <span class="slider"></span>
        </label>
      </div>
    </div>
    ${err}
  </div>`;
}

/* ── Network card "more" menu ─────────────────────────────────── */
function buildNetMenu(nid: string, isOwner: boolean, gone: boolean): HTMLElement {
  const card = document.querySelector<HTMLElement>(`.net[data-nid="${CSS.escape(nid)}"]`);
  const wrap = card?.querySelector('.net-menu-wrap');
  if (!wrap) return document.createElement('div');
  wrap.querySelector('.net-menu')?.remove();
  const menu = document.createElement('div');
  menu.className = 'net-menu';
  menu.setAttribute('role', 'menu');
  const iconMembers = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M23 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg>';
  const iconInvite = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M16 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="8.5" cy="7" r="4"/><line x1="20" y1="8" x2="20" y2="14"/><line x1="23" y1="11" x2="17" y2="11"/></svg>';
  const iconSettings = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-2 2 2 2 0 0 1-2-2v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1-2-2 2 2 0 0 1 2-2h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 2-2 2 2 0 0 1 2 2v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 2 2 2 2 0 0 1-2 2h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>';
  const iconSubnets = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="2" y="2" width="20" height="8" rx="2" ry="2"/><rect x="2" y="14" width="20" height="8" rx="2" ry="2"/><line x1="6" y1="6" x2="6.01" y2="6"/><line x1="6" y1="18" x2="6.01" y2="18"/></svg>';
  const iconInfo = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><line x1="12" y1="16" x2="12" y2="12"/><line x1="12" y1="8" x2="12.01" y2="8"/></svg>';
  const iconTrash = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="3 6 5 6 21 6"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/></svg>';
  const iconExit = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><polyline points="16 17 21 12 16 7"/><line x1="21" y1="12" x2="9" y2="12"/></svg>';
  if (gone) {
    // The network is gone on the server; only allow the user to drop the
    // local record. Server-side ops are blocked by the action guard.
    menu.innerHTML = `
      <button type="button" data-act="delete" data-nid="${esc(nid)}" class="danger">${iconTrash} 删除本地记录</button>`;
  } else if (isOwner) {
    menu.innerHTML = `
      <button type="button" data-act="info" data-nid="${esc(nid)}">${iconInfo} 详情</button>
      <button type="button" data-act="members" data-nid="${esc(nid)}">${iconMembers} 查看成员</button>
      <button type="button" data-act="invite" data-nid="${esc(nid)}">${iconInvite} 邀请</button>
      <button type="button" data-act="settings" data-nid="${esc(nid)}">${iconSettings} 设置</button>
      <button type="button" data-act="subnets" data-nid="${esc(nid)}">${iconSubnets} 目标路由</button>
      <hr/>
      <button type="button" data-act="delete" data-nid="${esc(nid)}" class="danger">${iconTrash} 删除网络</button>`;
  } else {
    menu.innerHTML = `
      <button type="button" data-act="subnets" data-nid="${esc(nid)}">${iconSubnets} 目标路由</button>
      <button type="button" data-act="members" data-nid="${esc(nid)}">${iconMembers} 查看成员</button>
      <hr/>
      <button type="button" data-act="remove" data-nid="${esc(nid)}" class="danger">${iconExit} 退出网络</button>`;
  }
  wrap.appendChild(menu);
  const mr = menu.getBoundingClientRect();
  const btnEl = wrap.querySelector('.net-more');
  const btnTop = btnEl ? btnEl.getBoundingClientRect().top : 0;
  if (mr.bottom > window.innerHeight - 8 && mr.height < btnTop - 8) {
    menu.classList.add('up');
  }
  return menu;
}

function closeNetMenus() {
  document.querySelectorAll('.net-menu').forEach(m => m.remove());
  document.querySelectorAll('.net-more.open').forEach(b => b.classList.remove('open'));
}

function toggleNetMenu(btn: HTMLButtonElement, nid: string, gone: boolean) {
  const wrap = btn.closest('.net-menu-wrap');
  const isOpen = !!wrap?.querySelector('.net-menu');
  closeNetMenus();
  if (isOpen) return;
  btn.classList.add('open');
  const card = btn.closest<HTMLElement>('.net');
  const isOwner = card?.dataset.owner === "1";
  buildNetMenu(nid, isOwner, gone);
}

const NETWORK_ORDER_KEY = "snet.networkOrder";
let networkTabOrder: string[] = readNetworkTabOrder();

function readNetworkTabOrder(): string[] {
  try {
    const raw = JSON.parse(localStorage.getItem(NETWORK_ORDER_KEY) || "[]");
    if (!Array.isArray(raw)) return [];
    const out: string[] = [];
    for (const v of raw) {
      const id = String(v || "").trim();
      if (id && !out.includes(id)) out.push(id);
    }
    return out;
  } catch {
    return [];
  }
}

function saveNetworkTabOrder(ids: string[]): void {
  const clean: string[] = [];
  for (const raw of ids) {
    const id = String(raw || "").trim();
    if (id && !clean.includes(id)) clean.push(id);
  }
  networkTabOrder = clean;
  try { localStorage.setItem(NETWORK_ORDER_KEY, JSON.stringify(clean)); } catch { /* storage unavailable */ }
}

function defaultNetworkCompare(a: NetInfo, b: NetInfo): number {
  // Networks created by this device lead by default; joined networks follow.
  // Within each group keep the existing join-time order.
  const ao = a.owner ? 0 : 1;
  const bo = b.owner ? 0 : 1;
  if (ao !== bo) return ao - bo;
  const ta = a.joinedAt || "";
  const tb = b.joinedAt || "";
  if (ta && tb) return ta.localeCompare(tb);
  if (ta) return -1;
  if (tb) return 1;
  return (a.networkId || "").localeCompare(b.networkId || "");
}

function sortedNetworks(): NetInfo[] {
  const custom = new Map<string, number>();
  networkTabOrder.forEach((id, idx) => custom.set(id, idx));
  return [...(status?.networks ?? [])].sort((a, b) => {
    const ai = custom.get(a.networkId);
    const bi = custom.get(b.networkId);
    if (ai !== undefined && bi !== undefined) return ai - bi;
    if (ai !== undefined) return -1;
    if (bi !== undefined) return 1;
    return defaultNetworkCompare(a, b);
  });
}

const ICON_CROWN = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="m3 7 4.4 3.7L12 4l4.6 6.7L21 7l-2.1 11H5.1L3 7Z"/><path d="M5 20h14" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>';
const ICON_INVITE = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M19 8v6"/><path d="M16 11h6"/></svg>';
const ICON_CONFIG = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>';
const ICON_EDIT = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>';
const ICON_INFO = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 11v5"/><path d="M12 8h.01"/></svg>';
const ICON_ACL = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M12 3 4.5 6v5.2c0 4.4 3 8.2 7.5 9.8 4.5-1.6 7.5-5.4 7.5-9.8V6L12 3Z"/><rect x="9" y="10" width="6" height="5" rx="1"/><path d="M10.5 10V8.8a1.5 1.5 0 0 1 3 0V10"/></svg>';
const ICON_AUDIT = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><rect x="5" y="4" width="14" height="17" rx="2"/><path d="M9 4V2h6v2"/><path d="M8.5 10h7"/><path d="M8.5 14h7"/><path d="M8.5 18h4"/><circle cx="17.5" cy="17.5" r="3.2" fill="var(--bg2)"/><path d="M17.5 16v1.8l1 0.8"/></svg>';
const ICON_WG = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M12 3 5 6v5c0 4.4 2.9 8.4 7 10 4.1-1.6 7-5.6 7-10V6l-7-3Z"/><circle cx="12" cy="11" r="2"/><path d="M12 13v3"/></svg>';
const ICON_TRANSFER = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M4 7h14"/><path d="m15 4 3 3-3 3"/><path d="M20 17H6"/><path d="m9 14-3 3 3 3"/></svg>';
const ICON_FILE_TRANSFER = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M14 2H7a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V7Z"/><path d="M14 2v5h5"/><path d="M9 13h6"/><path d="M9 17h4"/></svg>';
const ICON_SSH = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3"/><path d="m12 15 5 0"/></svg>';
const ICON_HUB = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M17.5 19a4.5 4.5 0 0 0 .5-8.97A6.5 6.5 0 0 0 5.2 12.2 3.5 3.5 0 0 0 6.5 19h11Z"/></svg>';
const ICON_DNS = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a14 14 0 0 1 0 18"/><path d="M12 3a14 14 0 0 0 0 18"/></svg>';
const ICON_LAN = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><rect x="9" y="3" width="6" height="5" rx="1"/><rect x="3" y="16" width="6" height="5" rx="1"/><rect x="15" y="16" width="6" height="5" rx="1"/><path d="M12 8v4"/><path d="M6 16v-2h12v2"/></svg>';
const ICON_SCREEN = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/><path d="m10 8 5 2.5-5 2.5Z"/></svg>';
const ICON_LEAVE = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M10 17l5-5-5-5"/><path d="M15 12H3"/><path d="M21 3v18"/></svg>';
const ICON_DELETE = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="m6 6 1 15h10l1-15"/><path d="M10 11v6"/><path d="M14 11v6"/></svg>';

function networkTabStatus(n: NetInfo): { cls: string; label: string } {
  if (n.state === "error") {
    return { cls: "err", label: n.error ? `异常：${n.error}` : "异常" };
  }
  if (!n.active) return { cls: "off", label: "已断开" };
  if (!n.interface) return { cls: "warn", label: "启动中" };
  const stats = Object.values(n.peerStats ?? {});
  const hasTraffic = stats.some((s) => (s.RxBytes ?? 0) > 0 || (s.TxBytes ?? 0) > 0);
  const pathReady = !!n.relayPath?.ready ||
    (n.relayPath?.directReady ?? 0) > 0 ||
    (n.relayPath?.relayReady ?? 0) > 0 ||
    hasTraffic;
  if (!pathReady) return { cls: "warn", label: "已连接，正在建立路径" };
  return { cls: "ok", label: "已连接" };
}

function renderNetworkTabs(nets: NetInfo[]) {
  const tabs = $("#network-tabs");
  if (!tabs) return;
  if (networkTabDrag?.active) return;
  const pending = status?.pendingJoins ?? [];
  const html = nets.filter((n) => n.serverState !== "gone").map((n) => {
    const active = n.networkId === detailNid ? " active" : "";
    const state = networkTabStatus(n);
    const owner = n.owner ? " owner" : "";
    const crown = n.owner
      ? `<span class="network-owner-mark" title="我创建的网络" aria-label="我创建的网络">${ICON_CROWN}</span>`
      : "";
    const name = n.name || n.networkId;
    const pendingRequests = pendingNotificationCount(n.networkId);
    const badge = pendingRequests > 0 ? `<span class="network-tab-badge" aria-label="${pendingRequests} 个待处理请求">${pendingRequests > 99 ? "99+" : pendingRequests}</span>` : "";
    const title = `${n.owner ? `我创建的网络 · ` : ""}${state.label}${pendingRequests > 0 ? ` · ${pendingRequests} 个待处理请求` : ""} · ${name}`;
    return `<button type="button" class="network-tab${owner}${active}" data-nid="${esc(n.networkId)}" title="${esc(title)}"><span class="network-dot ${state.cls}"></span>${crown}${esc(name)}${badge}</button>`;
  }).join("") + pending.map((p) => {
    const active = p.pendingId === detailPendingId ? " active" : "";
    const dot = p.error ? "err" : "warn";
    const title = p.error ? `等待审批 · ${p.error}` : `等待批准 · ${p.networkId}`;
    return `<button type="button" class="network-tab pending${active}" data-pid="${esc(p.pendingId)}" title="${esc(title)}"><span class="network-dot ${dot}"></span>${esc(p.networkId)}</button>`;
  }).join("") + '<button type="button" class="network-tab-add" id="btn-add-network" title="创建或加入网络">+</button>';
  if (html !== lastTabsHTML) {
    tabs.innerHTML = html;
    lastTabsHTML = html;
  }
}

type NetworkTabDragState = {
  pointerId: number;
  nid: string;
  startX: number;
  startY: number;
  active: boolean;
};
let networkTabDrag: NetworkTabDragState | null = null;
let suppressNetworkTabClickUntil = 0;

function bindNetworkTabDrag(): void {
  const tabs = $("#network-tabs");
  if (!tabs) return;
  const realTabs = () => Array.from(tabs.querySelectorAll<HTMLElement>(".network-tab[data-nid]"));
  tabs.addEventListener("pointerdown", (e) => {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    const target = e.target as HTMLElement;
    if (target.closest("#btn-add-network") || target.closest("[data-pid]")) return;
    const tab = target.closest<HTMLElement>(".network-tab[data-nid]");
    const nid = tab?.dataset.nid || "";
    if (!tab || !nid) return;
    networkTabDrag = { pointerId: e.pointerId, nid, startX: e.clientX, startY: e.clientY, active: false };
  });
  window.addEventListener("pointermove", (e) => {
    const drag = networkTabDrag;
    if (!drag || e.pointerId !== drag.pointerId) return;
    if (!drag.active) {
      if (Math.hypot(e.clientX - drag.startX, e.clientY - drag.startY) < 6) return;
      drag.active = true;
      const dragged = realTabs().find((el) => el.dataset.nid === drag.nid);
      dragged?.classList.add("dragging");
      document.body.classList.add("network-tab-dragging");
    }
    e.preventDefault();
    const dragged = realTabs().find((el) => el.dataset.nid === drag.nid);
    if (!dragged) return;
    const others = realTabs().filter((el) => el !== dragged);
    let beforeEl: HTMLElement | null = null;
    for (const el of others) {
      const rect = el.getBoundingClientRect();
      if (e.clientX < rect.left + rect.width / 2) {
        beforeEl = el;
        break;
      }
    }
    const fixedAnchor = tabs.querySelector<HTMLElement>(".network-tab.pending, .network-tab-add");
    if (beforeEl) tabs.insertBefore(dragged, beforeEl);
    else if (fixedAnchor) tabs.insertBefore(dragged, fixedAnchor);
    else tabs.appendChild(dragged);
    saveNetworkTabOrder(realTabs().map((el) => el.dataset.nid || "").filter(Boolean));
    lastTabsHTML = "";
  }, { passive: false });
  const finish = (e: PointerEvent) => {
    const drag = networkTabDrag;
    if (!drag || e.pointerId !== drag.pointerId) return;
    networkTabDrag = null;
    document.body.classList.remove("network-tab-dragging");
    if (!drag.active) return;
    suppressNetworkTabClickUntil = Date.now() + 300;
    const dragged = realTabs().find((el) => el.dataset.nid === drag.nid);
    dragged?.classList.remove("dragging");
    saveNetworkTabOrder(realTabs().map((el) => el.dataset.nid || "").filter(Boolean));
    lastTabsHTML = "";
    renderNetworkTabs(sortedNetworks().filter((n) => n.serverState !== "gone"));
  };
  window.addEventListener("pointerup", finish);
  window.addEventListener("pointercancel", finish);
}

function openNetworkChooser() {
  openModal({
    title: "添加网络",
    body: `<div class="network-choice">
      <button type="button" class="network-choice-card" id="choice-create">
        <span class="choice-icon">+</span>
        <b>创建新网络</b>
        <small>创建一个新的默认网络并邀请设备加入（每台设备在每个协调服务器上可创建一个）</small>
      </button>
      <button type="button" class="network-choice-card" id="choice-join">
        <span class="choice-icon">→</span>
        <b>加入网络</b>
        <small>粘贴邀请链接加入已有网络</small>
      </button>
    </div>`,
    footer: `<button data-close class="btn ghost">取消</button>`,
    onBody: (body) => {
      body.querySelector("#choice-create")?.addEventListener("click", () => {
        closeModal();
        openCreateModal();
      });
      body.querySelector("#choice-join")?.addEventListener("click", () => {
        closeModal();
        openJoinModal();
      });
    },
  });
}

function renderNetworks() {
  const nets = sortedNetworks().filter((n) => n.serverState !== "gone");
  const pending = status?.pendingJoins ?? [];
  const hasContent = !!status && (nets.length > 0 || pending.length > 0);
  // The boot overlay belongs to initial startup only; background status
  // refreshes must never flash "正在加载网络" while the app is running.
  const booting = !appReady;
  const empty = $("#empty-state");
  const startup = $("#startup-state");
  const main = $("#app-main");
  if (empty) empty.hidden = booting || hasContent;
  if (startup) startup.hidden = !booting;
  if (main) main.hidden = booting || !hasContent;
  document.body.classList.toggle("empty-mode", booting || !hasContent);
  document.body.classList.toggle("app-booting", booting);
  const networkTabs = $("#network-tabs");
  if (networkTabs) networkTabs.hidden = booting || !hasContent;
  if (booting) {
    const title = $("#startup-title");
    const text = $("#startup-text");
    if (title && text) {
      if (desktopDaemon.error && !status) {
        title.textContent = "后台服务启动失败";
        text.textContent = "请点击右上角“重试”，或打开设置导出诊断日志。";
      } else {
        title.textContent = startupTitle;
        text.textContent = startupText;
      }
    }
  }

  if (!hasContent) {
    detailNid = null;
    detailPendingId = null;
    renderNetworkTabs(nets);
    return;
  }
  if (detailPendingId && !pending.some((p) => p.pendingId === detailPendingId)) {
    detailPendingId = null;
  }
  if (detailNid && !nets.some((n) => n.networkId === detailNid && n.serverState !== "gone")) {
    detailNid = null;
  }
  if (!detailNid && !detailPendingId) {
    const activeNet = nets.find((n) => n.active === true) ?? nets.find((n) => n.serverState !== "gone");
    detailNid = activeNet?.networkId ?? null;
    if (!detailNid && pending.length) detailPendingId = pending[0].pendingId;
  }
  renderNetworkTabs(nets);
}

/* ── Network card events (delegation) ─────────────────────────── */
function bindNetListEvents() {
  const netList = $("#net-list");
  if (!netList) return;

  netList.addEventListener("click", async (e) => {
    const target = e.target as HTMLElement;
    // Handle "more" button
    const moreBtn = target.closest<HTMLButtonElement>(".net-more");
    if (moreBtn) {
      e.stopPropagation();
      const card = moreBtn.closest<HTMLElement>(".net");
      if (card) toggleNetMenu(moreBtn, card.dataset.nid!, card.dataset.gone === "1");
      return;
    }
    // Handle menu item clicks
    const menuBtn = target.closest<HTMLButtonElement>(".net-menu button[data-act]");
    if (menuBtn) {
      e.stopPropagation();
      const nid = menuBtn.dataset.nid || menuBtn.closest<HTMLElement>(".net")?.dataset.nid;
      const pid = menuBtn.closest<HTMLElement>(".net")?.dataset.pid;
      closeNetMenus();
      if (!nid) return;
      const act = menuBtn.dataset.act!;
      if (act === "cancel-pending") {
        if (!(await confirmDialog("取消加入请求", "取消等待批准？", true))) return;
        try {
          await backend.cancelPending(pid!);
          toast("已取消加入请求");
        } catch (err) {
          toast(String(err), "err");
        }
        await refresh();
        return;
      }
      if (act === "show-pending") {
        await showPending(nid);
        return;
      }
      await onAction(act, nid, menuBtn);
      return;
    }
    // Handle card actions (pending cancel, members shortcut, etc.).
    const actEl = target.closest<HTMLElement>("[data-act]");
    if (actEl) {
      const card = actEl.closest<HTMLElement>(".net");
      if (!card) return;
      const act = actEl.dataset.act!;
      if (act === "cancel-pending") {
        if (!(await confirmDialog("取消加入请求", "取消等待批准？", true))) return;
        try {
          await backend.cancelPending(card.dataset.pid!);
          toast("已取消加入请求");
        } catch (err) {
          toast(String(err), "err");
        }
        await refresh();
        return;
      }
      if (act === "show-pending") {
        await showPending(card.dataset.nid!);
        return;
      }
      if (act === "members") {
        await onAction("members", card.dataset.nid!, actEl as HTMLButtonElement);
        return;
      }
      await onAction(act, card.dataset.nid!, actEl as HTMLButtonElement);
      return;
    }

    // Clicking the card background opens the in-panel network detail view.
    const card = target.closest<HTMLElement>(".net");
    if (!card || card.classList.contains("pending") || card.dataset.gone === "1") return;
    if (target.closest("button, a, input, select, label, .switch, .net-menu, .net-more")) return;
    await openNetworkDetail(card.dataset.nid!);
  });

  // Close menus on outside click
  document.addEventListener("click", (e) => {
    if (!(e.target as HTMLElement).closest('.net-menu') && !(e.target as HTMLElement).closest('.net-more')) {
      closeNetMenus();
    }
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === 'Escape') closeNetMenus();
  });

  netList.addEventListener("change", async (e) => {
    const input = e.target as HTMLInputElement;
    if (input.dataset.act !== "toggle") return;
    const card = input.closest<HTMLElement>(".net");
    if (!card) return;
    await onToggle(card, input.checked);
  });
}

function parseCidrRange(cidr: string): { start: number; end: number } | null {
  const m = cidr.trim().match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/);
  if (!m) return null;
  const oct = [m[1], m[2], m[3], m[4]].map(Number);
  if (oct.some((o) => o < 0 || o > 255)) return null;
  const p = Number(m[5]);
  if (p < 0 || p > 32) return null;
  const ip = ((oct[0] << 24) | (oct[1] << 16) | (oct[2] << 8) | oct[3]) >>> 0;
  const mask = p === 0 ? 0 : (~0 << (32 - p)) >>> 0;
  const start = (ip & mask) >>> 0;
  return { start, end: start + 2 ** (32 - p) - 1 };
}

function subnetsOverlap(a: string, b: string): boolean {
  const ra = parseCidrRange(a);
  const rb = parseCidrRange(b);
  if (!ra || !rb) return false;
  return ra.start <= rb.end && rb.start <= ra.end;
}

async function confirmSubnetSwitch(nid: string, label: string): Promise<boolean> {
  const target = status?.networks?.find((n) => n.networkId === nid);
  const conflicts = (status?.networks ?? []).filter((n) =>
    n.networkId !== nid && n.active && target?.subnet && n.subnet && subnetsOverlap(target.subnet, n.subnet));
  if (!conflicts.length) return true;
  const names = conflicts.map((n) => n.name || n.networkId).join("、");
  const ok = await confirmDialog(
    "网段冲突",
    `「${label}」与本机已连接的网络（${names}）网段重叠。继续将先断开这些网络，是否切换？`,
    true,
  );
  if (!ok) return false;
  for (const c of conflicts) {
    try {
      await backend.leave(c.networkId);
    } catch (err) {
      toast(`断开「${c.name || c.networkId}」失败: ${err}`, "err");
    }
  }
  return true;
}

async function onToggle(card: HTMLElement, checked: boolean) {
  if (!appReady) return;
  const nid = card.dataset.nid!;
  const input = card.querySelector<HTMLInputElement>('input[data-act="toggle"]')!;
  if (card.dataset.gone === "1") {
    input.checked = false;
    toast("该网络已从服务端删除");
    return;
  }
  if (checked) {
    const label = status?.networks?.find((n) => n.networkId === nid)?.name || nid;
    if (!(await confirmAndroidSingleNetwork(`连接「${label}」`, nid))) {
      input.checked = false;
      return;
    }
    if (!(await confirmSubnetSwitch(nid, label))) {
      input.checked = false;
      return;
    }
  } else {
    const label = status?.networks?.find((n) => n.networkId === nid)?.name || nid;
    if (!(await confirmDialog("关闭网络", `关闭「${label}」将断开该网络连接，确定继续？`, true))) {
      input.checked = true;
      return;
    }
  }
  input.disabled = true;
  card.classList.add("busy");
  // Flip the switch optimistically so the UI responds instantly; the real
  // state is reconciled by refresh() once the background op finishes (or
  // reverts below on failure).
  input.checked = checked;
  try {
    if (checked) await backend.rejoin(nid);
    else await backend.leave(nid);
    toast(checked ? `已连接 ${nid}` : `已断开 ${nid}`);
  } catch (e) {
    input.checked = !checked;
    toast(String(e), "err");
  } finally {
    input.disabled = false;
    card.classList.remove("busy");
    await refresh();
  }
}

let actionBusy = false;
async function onAction(act: string, nid: string, btn: HTMLButtonElement) {
  if (!appReady || actionBusy) return;
  actionBusy = true;
  const origText = btn.textContent;
  btn.disabled = true;
  const setPending = (t: string) => { btn.innerHTML = `${SPIN} ${t}`; };
  try {
    // Block all ops except "delete" / "remove" for a network that has been
    // deleted from the server.
    if (act !== "delete" && act !== "remove") {
      const net = (status?.networks ?? []).find((n) => n.networkId === nid);
      if (net?.serverState === "gone") {
        toast("该网络已从服务端删除，仅可删除本地记录");
        return;
      }
    }
    switch (act) {
      case "info": {
        setPending("查询中…");
        await openNetworkDetailModal(nid);
        break;
      }
      case "members": { setPending("查询中…"); await showMembers(nid); break; }
      case "settings": { await openNetworkSettings(nid); break; }
      case "subnets": { await openSubnetRouteModal(nid); break; }
      case "invite": { setPending("生成中…"); await openInviteModal(nid); break; }
      case "delete": {
        if (!(await confirmDialog("删除网络", "删除将断开所有成员并释放网段，不可恢复。确定？", true))) return;
        setPending("删除中…");
        const r = await ctlOrClean(nid, "删除网络", () => backend.deleteNet(nid));
        if (r === null) break;
        toast("网络已删除");
        break;
      }
      case "remove": {
        if (!(await confirmDialog("退出网络", "退出后需重新扫码加入。继续？", true))) return;
        setPending("退出中…");
        await backend.remove(nid);
        toast("已退出网络");
        break;
      }
    }
  } catch (e) {
    toast(String(e), "err");
  } finally {
    actionBusy = false;
    btn.disabled = false;
    btn.textContent = origText;
    await refresh();
  }
}

async function ctlOrClean<T>(nid: string, label: string, fn: () => Promise<T>): Promise<T | null> {
  try {
    return await fn();
  } catch (e: any) {
    if (String(e).includes("该网络在服务端已不存在")) {
      const ok = await confirmDialog(`${label}失败`, "该网络在服务端已不存在，是否清理本地配置？", true);
      if (ok) {
        await backend.remove(nid);
        toast("本地网络配置已清理");
        await refresh();
      }
      return null;
    }
    throw e;
  }
}

/* ── Network settings modal ───────────────────────────────────── */
type ACLModalTab = "overview" | "groups" | "policies";
let aclModalNid = "";
let aclModalTab: ACLModalTab = "overview";
let aclModalState: ACLState | null = null;
let aclModalPeers: PeersResp | undefined;

function aclNodeGroupIDs(nd: NetNode): string[] {
  const ids = (nd as unknown as { groupIds?: string[] }).groupIds;
  return Array.isArray(ids) ? ids : [];
}

function aclGroupName(groups: ACLGroup[], id: string): string {
  if (id === "all") return "全部成员";
  return groups.find((g) => g.id === id)?.name || id;
}

function aclCheckedValues(root: HTMLElement, attr: string, ownerId?: string): string[] {
  const sel = ownerId ? `[${attr}="${CSS.escape(ownerId)}"]:checked` : `[${attr}]:checked`;
  return Array.from(root.querySelectorAll<HTMLInputElement>(sel)).map((el) => el.value);
}

function aclGroupChecks(groups: ACLGroup[], selected: string[], attr: string, ownerId?: string): string {
  const owner = ownerId ? `="${esc(ownerId)}"` : "";
  const items = [{ id: "all", name: "全部成员" }, ...groups.map((g) => ({ id: g.id, name: g.name }))];
  if (!items.length) return '<span class="hint">暂无分组</span>';
  return `<div class="acl-check-list">${items.map((g) => `<label class="acl-check-chip"><input type="checkbox" ${attr}${owner} value="${esc(g.id)}" ${selected.includes(g.id) ? "checked" : ""}/><span>${esc(g.name)}</span></label>`).join("")}</div>`;
}

function aclNodeDisplayName(nd: NetNode): string {
  return nd.deviceName?.trim() || displayDeviceID(nd.deviceId) || nd.id;
}

function aclMemberChecks(nodes: NetNode[], selected: string[], attr: string, ownerId?: string): string {
  const owner = ownerId ? `="${esc(ownerId)}"` : "";
  if (!nodes.length) return '<span class="hint">暂无成员</span>';
  return `<div class="acl-check-list">${nodes.map((nd) => `<label class="acl-check-chip"><input type="checkbox" ${attr}${owner} value="${esc(nd.id)}" ${selected.includes(nd.id) ? "checked" : ""}/><span>${esc(aclNodeDisplayName(nd))}${nd.ip ? ` <span class="hint mono">${esc(nd.ip)}</span>` : ""}</span></label>`).join("")}</div>`;
}

function aclPairKey(ids: string[]): string {
  return [...ids].map((v) => v.trim()).filter(Boolean).sort().join(",");
}

function aclPairMatches(a: string[], b: string[], c: string[], d: string[]): boolean {
  const ak = aclPairKey(a), bk = aclPairKey(b), ck = aclPairKey(c), dk = aclPairKey(d);
  return (ak === ck && bk === dk) || (ak === dk && bk === ck);
}

function aclPolicyHasOpposite(policies: ACLPolicy[], src: string[], dst: string[], action: string, ignoreId = ""): boolean {
  return policies.some((q) => q.id !== ignoreId && q.enabled && q.action !== action && aclPairMatches(src, dst, q.sourceGroupIds || [], q.destinationGroupIds || []));
}

async function refreshACLModalState(): Promise<void> {
  const nid = aclModalNid;
  if (!nid || !backend.acl) return;
  try {
    const [state, peers] = await Promise.all([
      backend.acl(nid),
      backend.peers ? backend.peers(nid).catch(() => undefined) : Promise.resolve(undefined),
    ]);
    if (aclModalNid !== nid) return;
    aclModalState = state;
    aclModalPeers = peers;
    renderACLModalRoot();
  } catch (err) {
    toast(String(err), "err");
  }
}

function aclModalNodes(): NetNode[] {
  const list = aclModalPeers?.self ? [aclModalPeers.self, ...(aclModalPeers.peers || [])] : (aclModalPeers?.peers || []);
  return list.filter((n) => !n.isHub);
}

async function saveACLGroupMembers(nid: string, groupId: string, nodeIds: string[]): Promise<void> {
  if (backend.setACLGroupMembers) {
    await backend.setACLGroupMembers({ nid, groupId, nodeIds });
    return;
  }
  // Fallback for older daemons: update memberships node by node.
  const wanted = new Set(nodeIds);
  for (const nd of aclModalNodes()) {
    const cur = aclNodeGroupIDs(nd).filter((id) => id !== groupId);
    if (wanted.has(nd.id)) cur.push(groupId);
    await backend.setNodeGroups!({ nid, nodeId: nd.id, groupIds: cur });
  }
}

function renderACLModalRoot(): void {
  const root = document.getElementById("acl-modal-root");
  if (!root || !aclModalState) return;
  const scroller = root.closest(".modal-body") as HTMLElement | null;
  const scrollTop = scroller?.scrollTop ?? 0;
  const state = aclModalState;
  const groups = state.groups || [];
  const policies = state.policies || [];
  const nodes = aclModalNodes();
  const restricted = state.mode === "restricted";
  const allowPolicies = policies.filter((p) => p.enabled && p.action === "allow").length;
  const denyPolicies = policies.filter((p) => p.enabled && p.action === "deny").length;

  const tabs: Array<{ id: ACLModalTab; label: string; count?: number }> = [
    { id: "overview", label: "概览" },
    { id: "groups", label: "分组", count: groups.length },
    { id: "policies", label: "访问规则", count: policies.length },
  ];
  const tabBar = `<nav class="acl-tabs" role="tablist" aria-label="访问控制配置">${tabs.map((t) => `<button type="button" class="acl-tab${aclModalTab === t.id ? " active" : ""}" role="tab" aria-selected="${aclModalTab === t.id ? "true" : "false"}" data-acl-tab="${t.id}">${esc(t.label)}${t.count !== undefined ? `<span class="acl-tab-count">${t.count}</span>` : ""}</button>`).join("")}</nav>`;

  let panel = "";
  if (aclModalTab === "overview") {
    panel = `<div class="acl-panel-stack">
      <div class="acl-callout">
        <p>访问控制决定网络成员之间哪些设备可以互相访问，不影响公网访问的入口认证设置。</p>
      </div>
      <div class="acl-mode-grid">
        <button type="button" class="acl-mode-card${!restricted ? " active" : ""}" data-acl-mode-set="open">
          <span class="acl-mode-card-head">全员互通 <span class="pill ${!restricted ? "ok" : ""}">${!restricted ? "当前" : ""}</span></span>
          <span class="acl-mode-card-desc">成员之间全部可互通；访问规则不生效。</span>
        </button>
        <button type="button" class="acl-mode-card${restricted ? " active" : ""}" data-acl-mode-set="restricted">
          <span class="acl-mode-card-head">受限模式 <span class="pill ${restricted ? "warn" : ""}">${restricted ? "当前" : ""}</span></span>
          <span class="acl-mode-card-desc">默认拒绝，仅允许规则放行；拒绝优先于允许。</span>
        </button>
      </div>
      <div class="acl-summary-card">
        <div><b>${nodes.length} 位</b><span>网络成员</span></div>
        <div><b>${groups.length}</b><span>分组</span></div>
        <div><b>${policies.length}</b><span>访问规则</span></div>
        <div><b>${allowPolicies} / ${denyPolicies}</b><span>允许 / 拒绝</span></div>
      </div>
      ${restricted && allowPolicies === 0 ? `<div class="acl-callout warn"><b>受限模式下暂无允许规则</b><p>除创建者/管理员与中继 HUB 的系统通信外，成员之间将互相不可访问。</p></div>` : ""}
      <div class="acl-overview-links">
        <button type="button" class="btn ghost sm" data-acl-tab="groups">管理分组</button>
        <button type="button" class="btn ghost sm" data-acl-tab="policies">管理访问规则</button>
      </div>
      <details class="acl-details acl-learn-more"><summary>规则说明</summary><ul>
        <li>策略双向生效：允许「开发 ↔ 测试」表示两者互相可访问。</li>
        <li>仅在受限模式下规则生效；全员互通模式下规则暂不生效。</li>
        <li>同一对分组同时命中允许和拒绝时，拒绝优先，最终不能访问。</li>
        <li>「全部成员」代表网络内所有成员；创建者、管理员和中继 HUB 的系统通信始终保留。</li>
      </ul></details>
    </div>`;
  } else if (aclModalTab === "groups") {
    const groupRows = groups.map((g) => {
      const members = nodes.filter((n) => aclNodeGroupIDs(n).includes(g.id));
      const memberNames = members.map(aclNodeDisplayName);
      return `<div class="acl-group-row" data-acl-group-row="${esc(g.id)}">
        <div class="acl-row-main">
          <div class="acl-row-title">${esc(g.name)} <span class="pill">${members.length} 位成员</span></div>
          <div class="acl-row-desc">${esc(g.description || "未填写描述")}</div>
          <div class="acl-group-members">${memberNames.length ? `成员：${esc(memberNames.join("、"))}` : "暂无成员"}</div>
          <details class="acl-details"><summary>编辑分组</summary>
            <div class="acl-edit-panel">
              <div class="acl-form-grid two">
                <input class="form-control" data-acl-group-name="${esc(g.id)}" type="text" maxlength="64" value="${esc(g.name)}" placeholder="分组名称"/>
                <input class="form-control" data-acl-group-desc="${esc(g.id)}" type="text" maxlength="200" value="${esc(g.description || "")}" placeholder="分组描述（可选）"/>
              </div>
              <div class="acl-form-field"><label>成员（点击展开勾选）</label>
                <details class="acl-member-picker"><summary>选择成员（已选 ${members.length} 位）</summary>${aclMemberChecks(nodes, members.map((m) => m.id), "data-acl-group-member", g.id)}</details>
              </div>
              <div class="acl-inline-actions"><button type="button" class="btn sm" data-acl-group-save="${esc(g.id)}">保存分组</button></div>
            </div>
          </details>
        </div>
        <div class="acl-row-actions"><button type="button" class="btn danger ghost sm" data-acl-group-del="${esc(g.id)}">删除</button></div>
      </div>`;
    }).join("") || `<div class="acl-empty"><b>还没有分组</b><p>创建一个分组，例如「访客」「运维」「开发」，并在创建时勾选成员。</p></div>`;
    panel = `<div class="acl-panel-stack">
      <details class="acl-create-details"><summary>+ 新建分组</summary>
        <div class="acl-create-card">
          <div class="acl-form-grid two">
            <input id="acl-group-name" class="form-control" type="text" maxlength="64" placeholder="分组名称，例如 访客"/>
            <input id="acl-group-desc" class="form-control" type="text" maxlength="200" placeholder="分组描述（可选）"/>
          </div>
          <div class="acl-form-field"><label>成员（点击展开勾选）</label>
            <details class="acl-member-picker"><summary>选择成员</summary>${aclMemberChecks(nodes, [], "data-acl-new-group-member")}</details>
          </div>
          <div class="acl-inline-actions"><button type="button" class="btn sm" id="acl-group-add">创建分组</button></div>
        </div>
      </details>
      <section class="acl-section">
        <div class="acl-section-head"><h3>分组列表</h3><span class="hint">${groups.length} 个</span></div>
        <div class="acl-list">${groupRows}</div>
      </section>
    </div>`;
  } else {
    const policyRows = policies.map((p) => {
      const srcNames = (p.sourceGroupIds || []).map((id) => aclGroupName(groups, id)).join("、") || "未选择";
      const dstNames = (p.destinationGroupIds || []).map((id) => aclGroupName(groups, id)).join("、") || "未选择";
      const actionText = p.action === "deny" ? "拒绝" : "允许";
      const conflict = restricted && p.enabled && aclPolicyHasOpposite(policies, p.sourceGroupIds || [], p.destinationGroupIds || [], p.action, p.id);
      const statePill = !p.enabled
        ? '<span class="pill">已停用</span>'
        : !restricted
          ? '<span class="pill">未生效</span>'
          : "";
      return `<div class="acl-policy-card${p.enabled ? "" : " disabled"}" data-acl-policy-row="${esc(p.id)}">
        <div class="acl-policy-main">
          <div class="acl-policy-title">
            <label class="switch acl-policy-switch" title="${p.enabled ? "点击停用" : "点击启用"}"><input type="checkbox" data-acl-policy-toggle="${esc(p.id)}" ${p.enabled ? "checked" : ""}/><span class="slider"></span></label>
            <span class="pill ${p.action === "deny" ? "err" : "ok"}">${actionText}</span>
            <b>${esc(p.name)}</b>
            ${statePill}
            ${conflict ? '<span class="pill warn">拒绝优先</span>' : ""}
          </div>
          <div class="acl-rule-line"><span class="acl-rule-action ${p.action === "deny" ? "deny" : "allow"}">${actionText}</span><span class="acl-rule-group">${esc(srcNames)}</span><span class="acl-rule-arrow">↔</span><span class="acl-rule-group">${esc(dstNames)}</span><span class="hint">之间互通</span></div>
          ${conflict ? '<div class="acl-policy-result err">最终结果：不能访问（拒绝规则优先）</div>' : ""}
          <details class="acl-details"><summary>编辑规则</summary>
            <div class="acl-edit-panel">
              <div class="acl-form-grid two">
                <input class="form-control" data-acl-edit-name="${esc(p.id)}" type="text" maxlength="64" value="${esc(p.name)}" placeholder="规则名称"/>
                <select class="form-control" data-acl-edit-action="${esc(p.id)}"><option value="allow" ${p.action === "allow" ? "selected" : ""}>允许访问</option><option value="deny" ${p.action === "deny" ? "selected" : ""}>拒绝访问</option></select>
              </div>
              <div class="acl-form-field"><label>源分组</label>${aclGroupChecks(groups, p.sourceGroupIds || [], "data-acl-edit-src", p.id)}</div>
              <div class="acl-form-field"><label>目标分组</label>${aclGroupChecks(groups, p.destinationGroupIds || [], "data-acl-edit-dst", p.id)}</div>
              <div class="acl-inline-actions"><button type="button" class="btn sm" data-acl-policy-save="${esc(p.id)}">保存规则</button></div>
            </div>
          </details>
        </div>
        <div class="acl-row-actions"><button type="button" class="btn danger ghost sm" data-acl-policy-del="${esc(p.id)}">删除</button></div>
      </div>`;
    }).join("") || `<div class="acl-empty"><b>还没有访问规则</b><p>${restricted ? "当前是受限模式，没有允许规则时成员之间默认不可互通。" : "切换到受限模式后，在此添加允许或拒绝规则。"}</p></div>`;
    panel = `<div class="acl-panel-stack">
      ${!restricted
        ? `<div class="acl-callout warn acl-rules-inactive"><b>当前为全员互通模式</b><p>访问规则暂不生效；切换到受限模式后规则才生效。</p><button type="button" class="btn ghost sm" data-acl-tab="overview">去切换模式</button></div>`
        : `<div class="acl-rules-note">策略双向生效；同一对分组同时命中允许和拒绝时，<b>拒绝优先</b>（最终不能访问）。</div>`}
      <div class="acl-preset-row">
        <span class="hint">模板：</span>
        <button type="button" class="btn ghost sm" data-acl-preset="allow-all">允许全部互通</button>
        <button type="button" class="btn ghost sm" data-acl-preset="deny-all">拒绝全部互通</button>
        <button type="button" class="btn ghost sm" data-acl-preset="restricted">启用受限模式</button>
      </div>
      <section class="acl-section">
        <div class="acl-section-head"><h3>添加访问规则</h3></div>
        <div class="acl-create-card">
          <div class="acl-form-grid two">
            <input id="acl-policy-name" class="form-control" type="text" maxlength="64" placeholder="规则名称，例如 允许运维访问开发"/>
            <select id="acl-policy-action" class="form-control"><option value="allow">允许访问</option><option value="deny">拒绝访问</option></select>
          </div>
          <div class="acl-form-field"><label>源分组</label>${aclGroupChecks(groups, ["all"], "data-acl-new-src")}</div>
          <div class="acl-form-field"><label>目标分组</label>${aclGroupChecks(groups, ["all"], "data-acl-new-dst")}</div>
          <div class="acl-inline-actions"><button type="button" class="btn sm" id="acl-policy-add">添加规则</button><span class="hint">双向生效</span></div>
        </div>
      </section>
      <section class="acl-section">
        <div class="acl-section-head"><h3>规则列表</h3><span class="hint">${policies.length} 条</span></div>
        <div class="acl-list">${policyRows}</div>
      </section>
    </div>`;
  }
  root.innerHTML = `<div class="acl-modal">${tabBar}<div class="acl-panel" role="tabpanel">${panel}</div></div>`;
  if (scroller) scroller.scrollTop = scrollTop;
}

async function setACLModeFromUI(mode: string): Promise<void> {
  if (!aclModalState) return;
  if (mode === aclModalState.mode) return;
  if (mode === "restricted") {
    const allow = (aclModalState.policies || []).filter((p) => p.enabled && p.action === "allow").length;
    if (allow === 0) {
      const ok = await confirmDialog("启用受限模式", "当前没有任何允许规则，启用后除创建者/管理员与中继 HUB 的系统通信外，成员之间将互相不可访问。确定继续吗？", true);
      if (!ok) { renderACLModalRoot(); return; }
    }
  }
  try {
    await backend.setACLMode!({ nid: aclModalNid, mode });
    toast(mode === "restricted" ? "已切换为受限模式" : "已切换为全员互通模式");
    await refreshACLModalState();
    void refresh();
  } catch (err) {
    toast(String(err), "err");
    await refreshACLModalState();
  }
}

function bindACLModalEvents(modal: HTMLElement): void {
  modal.addEventListener("click", async (e) => {
    const target = e.target as HTMLElement;
    if (target.closest("[data-close]")) return;
    const tabBtn = target.closest<HTMLButtonElement>("[data-acl-tab]");
    if (tabBtn) {
      aclModalTab = (tabBtn.dataset.aclTab as ACLModalTab) || "overview";
      renderACLModalRoot();
      return;
    }
    const modeBtn = target.closest<HTMLButtonElement>("[data-acl-mode-set]");
    if (modeBtn) { await setACLModeFromUI(modeBtn.dataset.aclModeSet || "open"); return; }
    if (target.closest("#acl-group-add")) {
      const nameEl = modal.querySelector<HTMLInputElement>("#acl-group-name");
      const descEl = modal.querySelector<HTMLInputElement>("#acl-group-desc");
      const name = nameEl?.value.trim() || "";
      if (!name) { toast("请输入分组名称", "err"); nameEl?.focus(); return; }
      const memberIds = aclCheckedValues(modal, "data-acl-new-group-member");
      try {
        const created = await backend.createACLGroup!({ nid: aclModalNid, name, description: descEl?.value.trim() || "" });
        if (memberIds.length) await saveACLGroupMembers(aclModalNid, created.id, memberIds);
        toast("分组已创建");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); await refreshACLModalState(); }
      return;
    }
    const groupSave = target.closest<HTMLButtonElement>("[data-acl-group-save]");
    if (groupSave) {
      const id = groupSave.dataset.aclGroupSave || "";
      const nameEl = modal.querySelector<HTMLInputElement>(`[data-acl-group-name="${CSS.escape(id)}"]`);
      const descEl = modal.querySelector<HTMLInputElement>(`[data-acl-group-desc="${CSS.escape(id)}"]`);
      if (!id || !nameEl?.value.trim()) { toast("请输入分组名称", "err"); return; }
      if (!backend.updateACLGroup) { toast("当前客户端不支持编辑分组，请更新客户端", "err"); return; }
      const memberIds = aclCheckedValues(modal, "data-acl-group-member", id);
      try {
        await backend.updateACLGroup({ nid: aclModalNid, groupId: id, name: nameEl.value.trim(), description: descEl?.value.trim() || "" });
        await saveACLGroupMembers(aclModalNid, id, memberIds);
        toast("分组已更新");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); await refreshACLModalState(); }
      return;
    }
    const groupDel = target.closest<HTMLButtonElement>("[data-acl-group-del]");
    if (groupDel) {
      const id = groupDel.dataset.aclGroupDel || "";
      const g = (aclModalState?.groups || []).find((x) => x.id === id);
      const ok = await confirmDialog("删除分组", `确定删除分组「${g?.name || id}」？被规则引用的分组无法删除。`, true);
      if (!ok) return;
      try {
        await backend.deleteACLGroup!({ nid: aclModalNid, groupId: id });
        toast("分组已删除");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); }
      return;
    }
    if (target.closest("#acl-policy-add")) {
      const nameEl = modal.querySelector<HTMLInputElement>("#acl-policy-name");
      const actionEl = modal.querySelector<HTMLSelectElement>("#acl-policy-action");
      const name = nameEl?.value.trim() || "";
      const src = aclCheckedValues(modal, "data-acl-new-src");
      const dst = aclCheckedValues(modal, "data-acl-new-dst");
      const action = actionEl?.value || "allow";
      if (!name) { toast("请输入规则名称", "err"); nameEl?.focus(); return; }
      if (!src.length || !dst.length) { toast("请至少选择一个源分组和一个目标分组", "err"); return; }
      if (aclModalState?.mode === "restricted" && aclPolicyHasOpposite(aclModalState.policies || [], src, dst, action)) {
        const ok = await confirmDialog("规则冲突提示", "已存在相同分组组合的相反规则；拒绝优先，保存后该组合最终为不能访问。确定继续吗？", true);
        if (!ok) return;
      }
      try {
        await backend.createACLPolicy!({ nid: aclModalNid, name, action, sourceGroupIds: src, destinationGroupIds: dst, enabled: true });
        toast("访问规则已添加");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); }
      return;
    }
    const policySave = target.closest<HTMLButtonElement>("[data-acl-policy-save]");
    if (policySave) {
      const id = policySave.dataset.aclPolicySave || "";
      const nameEl = modal.querySelector<HTMLInputElement>(`[data-acl-edit-name="${CSS.escape(id)}"]`);
      const actionEl = modal.querySelector<HTMLSelectElement>(`[data-acl-edit-action="${CSS.escape(id)}"]`);
      const src = aclCheckedValues(modal, "data-acl-edit-src", id);
      const dst = aclCheckedValues(modal, "data-acl-edit-dst", id);
      const action = actionEl?.value || "allow";
      if (!nameEl?.value.trim()) { toast("请输入规则名称", "err"); nameEl?.focus(); return; }
      if (!src.length || !dst.length) { toast("请至少选择一个源分组和一个目标分组", "err"); return; }
      if (aclModalState?.mode === "restricted" && aclPolicyHasOpposite(aclModalState.policies || [], src, dst, action, id)) {
        const ok = await confirmDialog("规则冲突提示", "已存在相同分组组合的相反规则；拒绝优先，保存后该组合最终为不能访问。确定继续吗？", true);
        if (!ok) return;
      }
      try {
        await backend.updateACLPolicy!({ nid: aclModalNid, policyId: id, name: nameEl.value.trim(), action, sourceGroupIds: src, destinationGroupIds: dst });
        toast("访问规则已更新");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); }
      return;
    }
    const policyDel = target.closest<HTMLButtonElement>("[data-acl-policy-del]");
    if (policyDel) {
      const id = policyDel.dataset.aclPolicyDel || "";
      const p = (aclModalState?.policies || []).find((x) => x.id === id);
      const ok = await confirmDialog("删除访问规则", `确定删除规则「${p?.name || id}」？`, true);
      if (!ok) return;
      try {
        await backend.deleteACLPolicy!({ nid: aclModalNid, policyId: id });
        toast("访问规则已删除");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); }
      return;
    }
    const preset = target.closest<HTMLButtonElement>("[data-acl-preset]");
    if (preset) {
      const kind = preset.dataset.aclPreset || "";
      if (kind === "restricted") { await setACLModeFromUI("restricted"); return; }
      if (!aclModalState || aclModalState.mode !== "restricted") {
        toast("请先切换到受限模式，规则才会生效", "err");
        aclModalTab = "overview";
        renderACLModalRoot();
        return;
      }
      const action = kind === "deny-all" ? "deny" : "allow";
      const name = kind === "deny-all" ? "拒绝全部成员互通" : "允许全部成员互通";
      const ok = await confirmDialog("添加模板规则", `确定添加「${name}」规则？${kind === "deny-all" ? "除创建者/管理员/中继 HUB 系统通信外，成员之间将被拒绝互通。" : "成员之间将允许全部互通。"}`, true);
      if (!ok) return;
      try {
        await backend.createACLPolicy!({ nid: aclModalNid, name, action, sourceGroupIds: ["all"], destinationGroupIds: ["all"], enabled: true });
        toast("模板规则已添加");
        await refreshACLModalState();
      } catch (err) { toast(String(err), "err"); }
      return;
    }
  });
  modal.addEventListener("change", async (e) => {
    const target = e.target as HTMLInputElement;
    if (target.dataset.aclPolicyToggle) {
      const id = target.dataset.aclPolicyToggle;
      try {
        await backend.updateACLPolicy!({ nid: aclModalNid, policyId: id, enabled: target.checked });
        if (aclModalState) {
          const p = (aclModalState.policies || []).find((x) => x.id === id);
          if (p) p.enabled = target.checked;
        }
        toast(target.checked ? "规则已启用" : "规则已停用");
        renderACLModalRoot();
        void refresh();
      } catch (err) { toast(String(err), "err"); await refreshACLModalState(); }
    }
  });
}

async function openACLModal(nid: string) {
  if (!backend.acl) { toast("当前客户端不支持访问控制，请更新客户端", "err"); return; }
  let state: ACLState;
  let peers: PeersResp | undefined;
  try {
    [state, peers] = await Promise.all([
      backend.acl(nid),
      backend.peers ? backend.peers(nid).catch(() => undefined) : Promise.resolve(undefined),
    ]);
  } catch (err) {
    toast(String(err), "err");
    return;
  }
  aclModalNid = nid;
  aclModalTab = "overview";
  aclModalState = state;
  aclModalPeers = peers;
  openModal({
    title: "访问控制",
    wide: true,
    className: "acl-modal-wrap",
    body: `<div id="acl-modal-root"></div>`,
    footer: `<button data-close class="btn ghost">关闭</button>`,
    onBody: (modal) => {
      bindACLModalEvents(modal);
      renderACLModalRoot();
    },
    onClose: () => {
      if (aclModalNid === nid) {
        aclModalNid = "";
        aclModalState = null;
        aclModalPeers = undefined;
      }
    },
  });
}

function auditActionLabel(action: string): string {
  const map: Record<string, string> = {
    "network.create": "创建网络",
    "network.join": "加入网络",
    "network.approve": "批准加入",
    "network.deny": "拒绝加入",
    "network.kick": "移除成员",
    "network.role": "调整角色",
    "network.transfer": "移交网络",
    "network.delete": "删除网络",
    "network.settings": "修改网络设置",
    "network.leave": "退出网络",
    "network.claim": "认领网络",
    "ingress.create": "创建公网访问",
    "ingress.update": "修改公网访问",
    "ingress.delete": "删除公网访问",
    "ingress.allow": "修改公网访问授权",
    "hub.enable": "启用中继HUB",
    "network.audit.export": "导出审计日志",
  };
  return map[action] || action || "-";
}

function downloadAuditText(nid: string, format: "csv" | "jsonl", text: string) {
  const blob = new Blob([text], { type: format === "csv" ? "text/csv;charset=utf-8" : "application/x-ndjson;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `snet-audit-${nid}.${format}`;
  a.click();
  URL.revokeObjectURL(url);
}

function openAuditModal(nid: string) {
  if (!backend.audit) {
    toast("当前客户端不支持审计日志", "err");
    return;
  }
  openModal({
    title: "操作审计",
    wide: true,
    body: `<div id="audit-modal-body"><p class="hint">正在加载审计日志…</p></div>`,
    footer: `<button data-close class="btn ghost">关闭</button><button id="audit-export-csv" class="btn">导出 CSV</button><button id="audit-export-jsonl" class="btn">导出 JSONL</button>`,
    onBody: (body) => {
      const host = body.querySelector<HTMLElement>("#audit-modal-body")!;
      const render = (entries: AuditEvent[]) => {
        if (!entries.length) {
          host.innerHTML = `<p class="hint">暂无审计记录</p>`;
          return;
        }
        const rows = entries.map((e) => {
          const time = e.time ? new Date(e.time * 1000).toLocaleString() : "-";
          const target = e.deviceName || e.deviceId || e.nodeId || "-";
          return `<tr><td class="mono" style="white-space:nowrap">${esc(time)}</td><td>${esc(auditActionLabel(e.action))}</td><td>${esc(e.actor || "device")}${e.actorRole ? ` / ${esc(e.actorRole)}` : ""}</td><td>${esc(target)}</td><td>${esc(e.result || "-")}</td><td>${esc(e.detail || "-")}</td></tr>`;
        }).join("");
        host.innerHTML = `<div class="tbl-wrap"><table><thead><tr><th>时间</th><th>操作</th><th>执行者</th><th>对象</th><th>结果</th><th>详情</th></tr></thead><tbody>${rows}</tbody></table></div>`;
      };
      void backend.audit!(nid, { limit: 200 }).then(render).catch((err) => {
        host.innerHTML = `<p class="hint">${esc(String(err).replace(/^Error:\s*/, ""))}</p>`;
      });
      const exportBtn = (format: "csv" | "jsonl") => {
        const btn = body.querySelector<HTMLButtonElement>(format === "csv" ? "#audit-export-csv" : "#audit-export-jsonl");
        if (!btn || !backend.auditExport) return;
        btn.addEventListener("click", async () => {
          btn.disabled = true;
          try {
            const text = await backend.auditExport!(nid, format);
            downloadAuditText(nid, format, text);
          } catch (err) {
            toast(String(err), "err");
          } finally {
            btn.disabled = false;
          }
        });
      };
      exportBtn("csv");
      exportBtn("jsonl");
    },
  });
}

async function openNetworkSettings(nid: string) {
  let detail: NetInfoDetail | undefined = ownerInfo[nid];
  if (!detail) {
    try {
      detail = await backend.netinfo(nid);
      ownerInfo[nid] = detail;
    } catch (e) {
      toast(`获取网络信息失败: ${e}`, "err");
      return;
    }
  }
  const curName = detail.name || "";
  const curSubnet = detail.subnet || "";
  openModal({
    title: `网络设置 · ${nid}`,
    body: `<div class="network-form">
      <div class="form-stack">
        <div class="form-field"><label for="s-name">网络名称</label><input id="s-name" class="form-control" type="text" value="${esc(curName)}" placeholder="留空保持不变" maxlength="64" /></div>
        <div class="form-field"><label>虚拟网段</label>${subnetWidgetHTML({ id: "s-subnet", value: curSubnet, placeholder: "留空保持不变", chips: false })}</div>
      </div>
      <div class="settings-row form-switch-row">
        <div class="settings-row-main"><div class="settings-row-title">新成员加入需创建者批准</div><div class="settings-row-desc">开启后，成员加入请求会出现在待审批列表。</div></div>
        <label class="switch"><input id="s-approval" type="checkbox" ${detail.approvalRequired ? "checked" : ""} /><span class="slider"></span></label>
      </div>
      <p class="msg" id="s-warn" hidden>修改网段会重新分配所有成员 IP，已加入的 SNET 客户端会自动重连；但手机等外部 WireGuard 设备需手动重新导入新配置。</p>
      <p class="msg" id="s-result"></p>
    </div>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="m-submit" class="btn">保存</button>`,
    onBody: (body) => {
      const subnetWrap = body.querySelector<HTMLElement>(".subnet-wrap")!;
      const subnetWidget = subnetWidgetInit(subnetWrap);
      const warn = body.querySelector<HTMLElement>("#s-warn")!;
      const syncWarn = () => {
        warn.hidden = subnetWidget.get() === "" || subnetWidget.get() === curSubnet;
      };
      subnetWrap.addEventListener("input", syncWarn);
      subnetWrap.addEventListener("change", syncWarn);
      body.querySelector("#m-submit")!.addEventListener("click", async () => {
        const name = (body.querySelector("#s-name") as HTMLInputElement).value.trim();
        const chk = subnetWidget.check();
        if (!chk.ok) {
          body.querySelector<HTMLElement>("#s-result")!.className = "msg";
          body.querySelector<HTMLElement>("#s-result")!.textContent = `网段无效：${chk.error}`;
          return;
        }
        const subnet = chk.value;
        const approval = (body.querySelector("#s-approval") as HTMLInputElement).checked;
        const result = body.querySelector<HTMLElement>("#s-result")!;
        const submit = body.querySelector<HTMLButtonElement>("#m-submit")!;
        const origText = submit.textContent;
        submit.disabled = true;
        result.className = "msg";
        result.textContent = "保存中…";
        try {
          const r = await ctlOrClean(nid, "保存设置", async () => {
            await backend.updateSettings({
              nid,
              name,
              subnet: subnet !== curSubnet ? subnet : "",
              approvalRequired: approval !== !!detail!.approvalRequired ? approval : null,
            });
            return true;
          });
          if (r === null) return;
          result.className = "msg ok";
          result.textContent = "已保存";
          await refreshOwnerInfo(true);
          toast("网络设置已保存");
          closeModal();
        } catch (e) {
          result.className = "msg";
          result.textContent = `保存失败: ${e}`;
          submit.disabled = false;
          submit.textContent = origText;
        }
      });
    },
  });
}

/* ── Subnet route modal ───────────────────────────────────────── */
function relayRouteKey(r: RelayRoute): string {
  return r.domain ? `domain:${r.domain}` : r.cidr;
}

function centerTabsNav(nav: HTMLElement | null | undefined): void {
  if (!nav) return;
  const active = nav.querySelector<HTMLElement>(".active, [aria-selected=\"true\"]");
  if (!active) return;
  const left = active.offsetLeft - Math.max(0, (nav.clientWidth - active.offsetWidth) / 2);
  const reduce = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  nav.scrollTo({ left: Math.max(0, left), behavior: reduce ? "auto" : "smooth" });
}

function initConfigTabs(root: HTMLElement, initial = "form"): (tab: string) => void {
  const buttons = Array.from(root.querySelectorAll<HTMLButtonElement>("[data-config-tab]"));
  const panels = Array.from(root.querySelectorAll<HTMLElement>("[data-config-panel]"));
  const nav = root.querySelector<HTMLElement>(".config-tabs");
  const setTab = (tab: string) => {
    for (const btn of buttons) {
      const active = btn.dataset.configTab === tab;
      btn.classList.toggle("active", active);
      btn.setAttribute("aria-selected", active ? "true" : "false");
    }
    for (const panel of panels) panel.hidden = panel.dataset.configPanel !== tab;
  };
  root.addEventListener("click", (e) => {
    const btn = (e.target as HTMLElement).closest<HTMLButtonElement>("[data-config-tab]");
    if (!btn || !root.contains(btn)) return;
    const tab = btn.dataset.configTab || "";
    if (!tab) return;
    e.preventDefault();
    e.stopPropagation();
    setTab(tab);
    centerTabsNav(nav);
  });
  setTab(initial);
  window.requestAnimationFrame(() => centerTabsNav(nav));
  return setTab;
}

async function openSubnetRouteModal(nid: string) {
  const st = status ?? await backend.status();
  const net = (st?.networks ?? []).find((n) => n.networkId === nid);
  const canManage = !!net && canManageNetwork(net);

  let routes: RelayRoute[] = [];
  let nodes: NetNode[] = [];
  let allowHub = true;
  if (canManage) {
    let info: NetInfoDetail | undefined = ownerInfo[nid];
    if (!info) {
      try {
        info = await backend.netinfo(nid);
        ownerInfo[nid] = info;
      } catch {
        /* fall back to the peer snapshot below */
      }
    }
    if (info) {
      routes = info.routes ?? [];
      nodes = (info.nodes ?? []) as unknown as NetNode[];
      allowHub = info.plan?.allowHubRoute !== false;
    }
  }
  let selfID = net?.networkId ? (peerDetails[nid]?.self?.id ?? "") : "";
  if (!canManage) {
    try {
      const r = await backend.peers(nid, true);
      routes = r.routes ?? [];
      nodes = [...(r.peers ?? []), ...(r.self ? [r.self] : [])];
      selfID = r.self?.id ?? selfID;
    } catch { /* fall back to the cached peer snapshot */ }
  }
  if (!nodes.length) {
    const r = peerDetails[nid];
    nodes = r ? [...(r.peers ?? []), ...(r.self ? [r.self] : [])] : [];
  }
  if (!routes.length) routes = peerDetails[nid]?.routes ?? [];
  const targets = nodes.filter((n) => n.id && (allowHub || !n.isHub));

  const nodeDisplayName = (node: NetNode): string => {
    const isSelf = (!!selfID && node.id === selfID) || (!!net?.ip && node.ip === net.ip) || (!!node.deviceId && node.deviceId === status?.deviceId);
    return (isSelf ? localDeviceName() : "") || node.deviceName?.trim() || displayDeviceID(node.deviceId) || node.id.slice(0, 8);
  };
  const renderRows = (list: RelayRoute[]) => {
    if (!list.length) {
      return `<div class="route-empty">暂无目标路由</div>`;
    }
    return list
      .map((rt) => {
        const node = nodes.find((n) => n.id === rt.targetNodeId);
        const targetName = node ? nodeDisplayName(node) : rt.targetNodeId.slice(0, 8);
        const routeTarget = rt.domain || rt.cidr;
        const key = relayRouteKey(rt);
        return `<div class="route-card">
          <div class="route-card-main">
            <div class="route-card-field route-card-node">
              <span class="route-card-label">目标节点</span>
              <strong class="route-target-name" title="${esc(targetName)}">${esc(targetName)}</strong>
            </div>
            <div class="route-card-field route-card-route">
              <span class="route-card-label">路由目标</span>
              <code class="route-cidr" title="${esc(routeTarget)}">${esc(routeTarget)}</code>
            </div>
          </div>
          ${canManage ? `<div class="route-card-foot">
            <div class="route-actions">
              <button type="button" class="btn ghost sm icon-btn" data-edit-route="${esc(rt.targetNodeId)}|${esc(key)}" title="编辑该路由" aria-label="编辑该路由">${ICON_EDIT}</button>
              <button type="button" class="btn danger ghost sm icon-btn" data-del-route="${esc(rt.targetNodeId)}|${esc(key)}" title="删除该路由" aria-label="删除该路由">${ICON_DELETE}</button>
            </div>
          </div>` : ""}
        </div>`;
      })
      .join("");
  };

  const ownerSection = canManage
    ? `<div class="config-tabs-wrap">
        <nav class="config-tabs" role="tablist" aria-label="目标路由配置">
          <button type="button" class="config-tab active" role="tab" aria-selected="true" data-config-tab="form">配置路由</button>
          <button type="button" class="config-tab" role="tab" aria-selected="false" data-config-tab="list">已配置路由 <span class="config-tab-count" id="sr-tab-count">${routes.length}</span></button>
        </nav>
        <div class="config-tab-panel" data-config-panel="form" role="tabpanel">
        <div class="route-config">
        <p class="hint">IP/网段用于访问目标设备所在局域网或指定公网地址；域名/网址由目标设备解析公网 IPv4/IPv6 并作为出口转发。域名只按解析出的 IP 路由，不按 URL 路径分流。</p>
        ${allowHub ? "" : '<p class="hint">当前套餐不允许新增中继HUB路由；已有路由保留，删除后不可重新添加。</p>'}
        <div class="route-form">
          <div class="route-field route-field-node">
            <label for="sr-target">目标节点</label>
            <select id="sr-target" class="form-control" ${targets.length ? "" : "disabled"}>
              ${targets.length
                ? targets
                    .map((n) => {
                      const relay = n.allowRelay ? "（网关已开启）" : n.relayError ? "（网关不可用）" : "（未开启网关）";
                      const who = n.id === selfID ? "本机" : "";
                      const targetName = n.id === selfID && localDeviceName() ? localDeviceName() : deviceLabelText(n);
                      return `<option value="${esc(n.id)}">${esc(who ? who + " · " : "")}${esc(targetName)} · ${esc(n.ip || "-")}${esc(relay)}</option>`;
                    })
                    .join("")
                : `<option value="">（无可选节点）</option>`}
            </select>
          </div>
          <div class="route-field route-field-kind">
            <label for="sr-kind">类型</label>
            <select id="sr-kind" class="form-control">
              <option value="cidr">IP / 网段</option>
              <option value="domain">域名 / 网址</option>
            </select>
          </div>
          <div class="route-field route-field-cidr">
            <label for="sr-cidr" id="sr-cidr-label">目标 IP / 网段</label>
            <input type="text" id="sr-cidr" class="form-control" placeholder="例如: 192.168.50.0/24 或 1.1.1.1" autocomplete="off" spellcheck="false" />
          </div>
          <div class="route-field route-field-include" id="sr-include-wrap" hidden>
            <label class="route-check" for="sr-include-subdomains">
              <input type="checkbox" id="sr-include-subdomains" />
              <span>
                <strong>包含子域名</strong>
                <small>匹配根域及所有级子域；目标设备按实际访问域名动态解析并转发</small>
              </span>
            </label>
          </div>
          <div class="route-form-actions">
            <button id="sr-route-cancel" class="btn ghost" type="button" hidden>取消编辑</button>
            <button id="sr-route-add" class="btn route-add-btn" type="button" ${targets.length ? "" : "disabled"}><span class="route-add-plus">+</span> 添加目标路由</button>
          </div>
        </div>
        <p class="msg" id="sr-route-result"></p>
        </div>
        </div>
        <div class="config-tab-panel" data-config-panel="list" role="tabpanel" hidden>
          <div class="route-config">
            <div class="route-list" id="sr-route-rows">${renderRows(routes)}</div>
          </div>
        </div>
      </div>`
    : `<div class="route-config">
        <div class="route-list" id="sr-route-rows">${renderRows(routes)}</div>
        <p class="hint">只有承载该子网路由的网关设备可以开启“允许公网访问”，其他成员只读。</p>
      </div>`;

  openModal({
    title: `目标路由 · ${nid}`,
    wide: true,
    className: "route-modal",
    body: ownerSection,
    footer: `<button data-close class="btn ghost">关闭</button>`,
    onBody: (body) => {
      const setConfigTab = initConfigTabs(body);
      const tabCountEl = body.querySelector<HTMLElement>("#sr-tab-count");
      const rowsEl = body.querySelector<HTMLElement>("#sr-route-rows");
      const targetEl = body.querySelector<HTMLSelectElement>("#sr-target");
      const kindEl = body.querySelector<HTMLSelectElement>("#sr-kind");
      const cidrEl = body.querySelector<HTMLInputElement>("#sr-cidr");
      const labelEl = body.querySelector<HTMLElement>("#sr-cidr-label");
      const includeWrap = body.querySelector<HTMLElement>("#sr-include-wrap");
      const includeEl = body.querySelector<HTMLInputElement>("#sr-include-subdomains");
      const addBtn = body.querySelector<HTMLButtonElement>("#sr-route-add");
      const cancelBtn = body.querySelector<HTMLButtonElement>("#sr-route-cancel");
      const routeResult = body.querySelector<HTMLElement>("#sr-route-result");
      let draft: RelayRoute[] = routes.map((r) => ({ ...r }));
      let editingKey = "";
      const addBtnHTML = addBtn ? addBtn.innerHTML : "";

      const rerender = () => {
        if (rowsEl) rowsEl.innerHTML = renderRows(draft);
        if (tabCountEl) tabCountEl.textContent = String(draft.length);
      };
      const syncInputKind = () => {
        if (!kindEl || !cidrEl) return;
        const domain = kindEl.value === "domain";
        if (labelEl) labelEl.textContent = domain ? "目标域名 / 网址" : "目标 IP / 网段";
        if (includeWrap) includeWrap.hidden = !domain;
        if (!domain && includeEl) includeEl.checked = false;
        cidrEl.placeholder = domain ? "例如: example.com 或 https://example.com/path" : "例如: 192.168.50.0/24 或 1.1.1.1";
      };
      const resetEditing = () => {
        editingKey = "";
        if (addBtn) addBtn.innerHTML = addBtnHTML;
        if (cancelBtn) cancelBtn.hidden = true;
      };
      const setEditing = (rt: RelayRoute) => {
        editingKey = `${rt.targetNodeId}|${relayRouteKey(rt)}`;
        if (kindEl) kindEl.value = rt.domain ? "domain" : "cidr";
        syncInputKind();
        if (targetEl) {
          if (!Array.from(targetEl.options).some((o) => o.value === rt.targetNodeId)) {
            const nd = nodes.find((n) => n.id === rt.targetNodeId);
            const opt = document.createElement("option");
            opt.value = rt.targetNodeId;
            opt.textContent = nd ? deviceLabelText(nd) : rt.targetNodeId;
            targetEl.appendChild(opt);
          }
          targetEl.value = rt.targetNodeId;
        }
        if (cidrEl) cidrEl.value = rt.domain ? rt.domain : rt.cidr;
        if (includeEl) includeEl.checked = rt.domain ? !!rt.includeSubdomains : false;
        if (addBtn) addBtn.innerHTML = "更新目标路由";
        if (cancelBtn) cancelBtn.hidden = false;
        if (routeResult) {
          routeResult.className = "msg";
          routeResult.textContent = "正在编辑已有目标路由，修改后点击“更新目标路由”";
        }
      };

      const syncFromServer = async () => {
        const info = await backend.netinfo(nid, true);
        ownerInfo[nid] = info;
        routes = info.routes ?? [];
        nodes = (info.nodes ?? []) as unknown as NetNode[];
        draft = routes.map((r) => ({ ...r }));
        rerender();
      };

      const reloadRouteConsent = async () => {
        if (canManage) {
          await syncFromServer();
          return;
        }
        const r = await backend.peers(nid, true);
        routes = r.routes ?? [];
        nodes = [...(r.peers ?? []), ...(r.self ? [r.self] : [])];
        selfID = r.self?.id ?? selfID;
        draft = routes.map((x) => ({ ...x }));
        rerender();
      };

      body.addEventListener("change", async (e) => {
        const input = e.target as HTMLInputElement;
        if (!input.matches("[data-route-ingress]") || typeof backend.setRouteIngressAllowed !== "function") return;
        const allow = input.checked;
        input.disabled = true;
        try {
          await backend.setRouteIngressAllowed({ nid, cidr: input.dataset.routeIngress || "", allow });
          toast(allow ? "已允许该子网路由的公网访问" : "已关闭该子网路由的公网访问");
          await reloadRouteConsent();
        } catch (err) {
          input.checked = !allow;
          input.disabled = false;
          toast(String(err), "err");
        }
      });

      const persist = async (list: RelayRoute[], okText: string): Promise<boolean> => {
        if (!addBtn) return false;
        if (typeof backend.setRoutes !== "function") {
          if (routeResult) { routeResult.className = "msg err"; routeResult.textContent = "当前客户端不支持目标路由，请更新客户端"; }
          return false;
        }
        addBtn.disabled = true;
        if (routeResult) { routeResult.className = "msg"; routeResult.textContent = "保存中…"; }
        try {
          const r = await ctlOrClean(nid, "目标路由", async () => {
            await backend.setRoutes({
              nid,
              routes: list.map((x) => ({
                targetNodeId: x.targetNodeId,
                cidr: x.domain ? "" : x.cidr,
                domain: x.domain ?? "",
                includeSubdomains: x.domain ? !!x.includeSubdomains : false,
                status: x.status ?? "pending",
              })),
            });
            return true;
          });
          if (r === null) return false;
          await syncFromServer();
          if (routeResult) { routeResult.className = "msg ok"; routeResult.textContent = okText; }
          toast("目标路由已更新");
          return true;
        } catch (e) {
          if (routeResult) { routeResult.className = "msg"; routeResult.textContent = `保存失败: ${e}`; }
          return false;
        } finally {
          addBtn.disabled = targets.length === 0;
        }
      };

      if (rowsEl && targetEl && kindEl && cidrEl && addBtn) {
        syncInputKind();
        kindEl.addEventListener("change", () => {
          syncInputKind();
          cidrEl.value = "";
        });
        const addRoute = async () => {
          const target = targetEl.value;
          if (!target) { if (routeResult) routeResult.textContent = "请选择目标节点"; return; }
          const raw = cidrEl.value.trim();
          if (!raw) { if (routeResult) routeResult.textContent = kindEl.value === "domain" ? "请输入域名或网址" : "请输入目标 IP 或网段"; return; }
          let nextRoute: RelayRoute;
          if (kindEl.value === "domain") {
            const chk = domainRouteCheck(raw);
            if (!chk.ok) {
              if (routeResult) { routeResult.className = "msg"; routeResult.textContent = `无效: ${chk.error}`; }
              return;
            }
            nextRoute = { targetNodeId: target, cidr: "", domain: chk.value, includeSubdomains: !!includeEl?.checked, status: "pending" };
            const editIndex = editingKey ? draft.findIndex((r) => `${r.targetNodeId}|${relayRouteKey(r)}` === editingKey) : -1;
            if (draft.some((r, i) => i !== editIndex && r.domain?.toLowerCase() === chk.value)) {
              if (routeResult) { routeResult.className = "msg"; routeResult.textContent = "该域名已有目标路由；请点击编辑，按需勾选“包含子域名”后保存"; }
              return;
            }
            const next = editIndex >= 0
              ? draft.map((r, i) => i === editIndex ? { ...r, ...nextRoute } : r)
              : [...draft, nextRoute];
            if (await persist(next, editIndex >= 0 ? "目标路由已更新" : "目标路由已添加，等待目标设备解析确认")) {
              resetEditing();
              cidrEl.value = "";
              if (includeEl) includeEl.checked = false;
              setConfigTab("list");
            }
            return;
          }
          const chk = routeCheck(raw);
          if (!chk.ok) {
            if (routeResult) { routeResult.className = "msg"; routeResult.textContent = `无效: ${chk.error}`; }
            return;
          }
          const cidr = chk.value;
          const editIndex = editingKey ? draft.findIndex((r) => `${r.targetNodeId}|${relayRouteKey(r)}` === editingKey) : -1;
          if (draft.some((r, i) => i !== editIndex && !r.domain && r.cidr === cidr)) {
            if (routeResult) { routeResult.className = "msg"; routeResult.textContent = "该网段已被其他节点委派，不可重复添加"; }
            return;
          }
          const existingSame = editIndex >= 0 && !draft[editIndex].domain && draft[editIndex].cidr === cidr;
          if (!existingSame && chk.scope === "public" && !cidr.endsWith("/32")) {
            const ok = await confirmDialog(
              "委派公网网段",
              `目标网段 ${cidr} 属于公网地址段。仅当目标设备所在局域网实际使用该网段时才能保证访问正确，否则可能影响成员访问其他公网地址。确定继续？`,
              true,
            );
            if (!ok) return;
          }
          nextRoute = { targetNodeId: target, cidr, domain: "", status: "pending" };
          const next = editIndex >= 0
            ? draft.map((r, i) => i === editIndex ? { ...r, ...nextRoute } : r)
            : [...draft, nextRoute];
          if (await persist(next, editIndex >= 0 ? "目标路由已更新" : "目标路由已添加，等待目标设备确认")) {
            resetEditing();
            cidrEl.value = "";
            setConfigTab("list");
          }
        };

        addBtn.addEventListener("click", () => void addRoute());
        cancelBtn?.addEventListener("click", () => {
          resetEditing();
          cidrEl.value = "";
          if (includeEl) includeEl.checked = false;
          if (routeResult) { routeResult.className = "msg"; routeResult.textContent = ""; }
          cidrEl.focus();
        });
        cidrEl.addEventListener("keydown", (e) => {
          if (e.key === "Enter") { e.preventDefault(); void addRoute(); }
        });
        rowsEl.addEventListener("click", async (e) => {
          const target = e.target as HTMLElement;
          const editBtn = target.closest<HTMLButtonElement>("[data-edit-route]");
          if (editBtn) {
            const [nodeId, ...rest] = (editBtn.dataset.editRoute ?? "").split("|");
            const key = rest.join("|");
            const rt = draft.find((r) => r.targetNodeId === nodeId && relayRouteKey(r) === key);
            if (rt) {
              setEditing(rt);
              setConfigTab("form");
              if (cidrEl) cidrEl.focus();
            }
            return;
          }
          const btn = target.closest<HTMLButtonElement>("[data-del-route]");
          if (!btn) return;
          const [nodeId, ...rest] = (btn.dataset.delRoute ?? "").split("|");
          const key = rest.join("|");
          const next = draft.filter((r) => !(r.targetNodeId === nodeId && relayRouteKey(r) === key));
          if (next.length === draft.length) return;
          if (editingKey === `${nodeId}|${key}`) resetEditing();
          await persist(next, "目标路由已删除");
        });
      }
    },
  });
}

/* ── Invite modal ─────────────────────────────────────────────── */
async function openInviteModal(nid: string, known?: { link: string; name?: string }) {
  let info: { link: string; name?: string } | null = known ?? null;
  if (!info) {
    // Never fail silently: a missing invite link has to tell the user why.
    try {
      info = await inviteInfo(nid);
    } catch (e) {
      const msg = String(e).replace(/^Error:\s*/, "") || "未知错误";
      toast(/404/.test(msg) ? `获取邀请链接失败: ${msg}（客户端版本过旧，请更新镜像）` : `获取邀请链接失败: ${msg}`, "err");
      return;
    }
    if (!info) return;
  }
  const name = info.name || "";
  let link = info.link;
  openModal({
    title: name ? `邀请加入 · ${name}` : "邀请加入",
    wide: true,
    body: `
      <div class="invite-layout">
        <div class="invite-qr-side">
          <div class="qr invite-qr" id="qr"></div>
          <p class="hint">扫描二维码加入</p>
        </div>
        <div class="invite-info">
          <p class="hint invite-lede">把邀请链接发给对方，对方在「加入网络」里粘贴即可加入。</p>
          <div class="invite-link-box">
            <code class="invite-link" id="m-link">${esc(link)}</code>
          </div>
          <button type="button" class="btn invite-copy" id="m-copy">复制邀请链接</button>
          <p class="hint invite-note">链接可随时重置：重置后旧链接立即失效，已加入的成员不受影响。</p>
        </div>
      </div>`,
    footer: `<button data-close class="btn ghost">关闭</button><button type="button" class="btn danger ghost" id="m-reset">重置邀请链接</button>`,
    onBody: (body) => {
      renderQR(body.querySelector<HTMLElement>("#qr")!, link);
      body.querySelector("#m-copy")?.addEventListener("click", async (e) => {
        await copyText(link, e.currentTarget as HTMLButtonElement);
      });
      const linkEl = body.querySelector<HTMLElement>("#m-link");
      const resetBtn = body.querySelector<HTMLButtonElement>("#m-reset");
      let resetArmed = false;
      let resetTimer = 0;
      resetBtn?.addEventListener("click", async () => {
        if (!resetArmed) {
          resetArmed = true;
          resetBtn.textContent = "再次点击确认重置";
          resetBtn.classList.add("danger");
          resetTimer = window.setTimeout(() => {
            resetArmed = false;
            resetBtn.textContent = "重置邀请链接";
            resetBtn.classList.remove("danger");
          }, 3500);
          return;
        }
        resetArmed = false;
        window.clearTimeout(resetTimer);
        resetBtn.disabled = true;
        resetBtn.textContent = "重置中…";
        try {
          const fresh = await backend.rotateInvite(nid);
          link = fresh.link;
          if (linkEl) linkEl.textContent = link;
          const qr = body.querySelector<HTMLElement>("#qr");
          if (qr) renderQR(qr, link);
          toast("新邀请链接已生成");
          await refresh();
        } catch (e) {
          toast(`重置失败: ${e}`, "err");
        } finally {
          resetBtn.disabled = false;
          resetBtn.textContent = "重置邀请链接";
          resetBtn.classList.remove("danger");
        }
      });
    },
  });
}

/* ── Rotate the invite link ───────────────────────────────────── */
// Replaces the pairing code behind the invite link, so every link shared
// before the rotation stops working. The new link is copied right away.
async function rotateInviteLink(nid: string): Promise<{ link: string; name?: string } | null> {
  if (!(await confirmDialog("重置邀请链接", "重置后，旧的邀请链接将立即失效，确定要重置吗？", true))) return null;
  try {
    const r = await ctlOrClean(nid, "重置邀请链接", () => backend.rotateInvite(nid));
    if (r === null) return null;
    await copyText(r.link, null, true);
    toast("新链接已生成并复制");
    await refresh();
    return { link: r.link, name: r.name };
  } catch (e) {
    toast(`重置失败: ${e}`, "err");
    return null;
  }
}

/* ── Pending approval modal ───────────────────────────────────── */
async function showPending(nid: string) {
  try {
    const r = await backend.netinfo(nid);
    ownerInfo[nid] = r;
    const pending = r.pending ?? [];
    if (!pending.length) {
      openModal({ title: `待批准请求 · ${nid}`, body: `<p class="muted">暂无待批准请求</p>` });
      return;
    }
    const rows = pending.map((p) => {
      return `<tr>
        <td><code>${p.deviceId ? esc(displayDeviceID(p.deviceId)) : "-"}</code></td>
        <td><code>${esc(p.publicKey.slice(0, 12))}…</code></td>
        <td><span class="pill warn">待批准</span></td>
        <td>
          <button data-pend="${esc(p.id)}" class="btn sm" style="background:var(--ok)">批准</button>
          <button data-pend="${esc(p.id)}" class="btn danger sm">拒绝</button>
        </td>
      </tr>`;
    }).join("");
    openModal({
      title: `待批准请求 · ${nid}`,
      body: `<table class="members"><thead><tr><th>设备</th><th>公钥</th><th>状态</th><th>操作</th></tr></thead><tbody>${rows}</tbody></table>`,
    });
    const modal = $("#modal-body");
    if (modal) {
      modal.addEventListener("click", async (e) => {
        const btn = (e.target as HTMLElement).closest<HTMLButtonElement>("[data-pend]");
        if (!btn) return;
        const pid = btn.dataset.pend!;
        const isDeny = btn.classList.contains("danger");
        if (isDeny) {
          if (!(await confirmDialog("拒绝加入", "确定拒绝该设备的加入请求？", true))) return;
        }
        try {
          if (isDeny) await backend.deny({ nid, pendingId: pid });
          else await backend.approve({ nid, pendingId: pid });
          toast(isDeny ? "已拒绝" : "已批准");
          await refresh();
          await showPending(nid);
        } catch (err) {
          toast(String(err), "err");
        }
      });
    }
  } catch (e) {
    toast(String(e), "err");
  }
}

/* ── Members modal ────────────────────────────────────────────── */
function roleLabel(role: string): string {
  const r = String(role || "").trim().toLowerCase();
  if (r === "owner") return "创建者";
  if (r === "admin") return "管理员";
  return "成员";
}

/* ── Members modal ────────────────────────────────────────────── */
// deviceLabel renders "设备名称 (短ID)"; falls back to whichever part is present.
function deviceLabel(nd: { deviceName?: string; deviceId?: string; isHub?: boolean }): string {
  if (nd.isHub) return "中继HUB";
  const name = nd.deviceName?.trim();
  const id = displayDeviceID(nd.deviceId);
  if (name && id) return `${esc(name)} <span class="muted mono">(${esc(id)})</span>`;
  if (name) return esc(name);
  if (id) return `<span class="muted mono">${esc(id)}</span>`;
  return "-";
}

function deviceLabelText(nd: { deviceName?: string; deviceId?: string; isHub?: boolean }): string {
  if (nd.isHub) return "中继HUB";
  const name = nd.deviceName?.trim();
  const id = displayDeviceID(nd.deviceId);
  if (name && id) return `${name} (${id})`;
  if (name) return name;
  if (id) return id;
  return "-";
}

// localDeviceName is the effective name shown in Settings. It is the
// authoritative name for the "本设备" row: a rename is saved locally even if
// one coordination server still has an older device-registry name.
function localDeviceName(): string {
  return (status?.deviceName || "").trim();
}

function selfAwareDeviceName(nd: { deviceName?: string; deviceId?: string; id?: string }, isSelf: boolean): string {
  if (isSelf) {
    const local = localDeviceName();
    if (local) return local;
  }
  return nd.deviceName?.trim() || displayDeviceID(nd.deviceId) || nd.id || "";
}

function nodeRouteCell(routes: RelayRoute[] | undefined, nodeID: string): string {
  // Only the route delegated to this exact node may be shown on its row.
  // Never borrow another gateway's CIDR and never show a pending route as if
  // it were already usable.
  const mine = (routes ?? []).filter((r) => r.targetNodeId === nodeID && r.status === "active");
  if (!mine.length) return '<span class="muted">-</span>';
  return mine
    .map((r) => {
      const target = r.domain || r.cidr;
      return `<span class="pill ok subnet-route" title="${esc(target)}">${esc(target)}</span>`;
    })
    .join(" ");
}

async function showMembers(nid: string) {
  const mine = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (mine?.serverState === "gone") {
    toast("该网络已删除，无法查看成员");
    return;
  }
  const myIp = mine?.ip;
  if (mine?.owner) {
    // Prefer the last good snapshot so opening members is instant on a slow
    // link. The background refresh and manual refresh update it; daemon-side
    // caching covers a cold UI cache.
    let r = ownerInfo[nid];
    if (!r) {
      r = await withTimeout(backend.netinfo(nid), 3000, "成员信息加载超时");
      ownerInfo[nid] = r;
    }
    const rows = onlineFirst((r.nodes ?? []).filter((nd) => !nd.isHub), (nd) => nd.ip === myIp || !!nd.online).map((nd) => {
      const online = nd.online ? '<span class="pill ok">在线</span>' : '<span class="pill off">离线</span>';
      const isSelf = nd.ip === myIp || nd.deviceId === (status?.deviceId ?? "");
      const kick = nd.ip === myIp ? `<span class="muted">自己</span>` : `<button data-node="${esc(nd.id)}" class="btn danger ghost sm">踢出</button>`;
      const role = String(nd.role || (isSelf && mine?.owner ? "owner" : "member")).trim().toLowerCase();
      const roleCtl = isSelf || role === "owner"
        ? `<span class="pill role-${esc(role)}">${roleLabel(role)}</span>`
        : `<select data-role="${esc(nd.id)}" data-cur="${esc(role)}" class="role-select">
             <option value="member" ${role === "member" ? "selected" : ""}>成员</option>
             <option value="admin" ${role === "admin" ? "selected" : ""}>管理员</option>
             <option value="owner" ${role === "owner" ? "selected" : ""}>创建者（转交所有权）</option>
           </select>`;
      const routeCell = nodeRouteCell(r.routes, nd.id);
      return `<tr><td class="mono">${esc(nd.ip)}</td><td>${deviceLabel(nd)}</td><td>${online}</td><td>${roleCtl}</td><td>${routeCell}</td><td>${kick}</td></tr>`;
    }).join("");
    const pendingRows = (r.pending ?? []).map((p) => {
      return `<tr><td colspan="2"><span class="muted">设备</span> <code>${p.deviceId ? esc(displayDeviceID(p.deviceId)) : "-"}</code><span class="muted"> 公钥</span> <code>${esc(p.publicKey.slice(0, 12))}…</code></td><td><span class="pill warn">待批准</span></td><td>-</td><td><button data-pend="${esc(p.id)}" class="btn sm" style="background:var(--ok)">批准</button> <button data-pend="${esc(p.id)}" class="btn danger sm">拒绝</button></td></tr>`;
    }).join("");
    const pendingSection = pendingRows
      ? `<div class="pending-block"><h4>待批准加入请求</h4><div class="tbl-wrap"><table class="members"><tbody>${pendingRows}</tbody></table></div></div>`
      : "";
    openModal({
      title: `成员 · ${nid}`,
      wide: true,
      body: `<div class="tbl-wrap"><table class="members"><thead><tr><th>IP</th><th>设备</th><th>状态</th><th>角色</th><th>目标路由</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>${pendingSection}`,
      onBody: (b) => {
        b.querySelectorAll<HTMLElement>("[data-node]").forEach((k) =>
          k.addEventListener("click", async () => {
            if (!(await confirmDialog("踢出成员", "踢出该成员？该设备将立即断开。", true))) return;
            const btn = k as HTMLButtonElement;
            const orig = btn.textContent;
            btn.disabled = true;
            btn.textContent = "踢出中…";
            try {
              const r = await ctlOrClean(nid, "踢出成员", () => backend.kick({ nid, nodeId: k.dataset.node! }));
              if (r === null) return;
              toast("已踢出");
              closeModal();
            } catch (e) {
              toast(String(e), "err");
              btn.disabled = false;
              btn.textContent = orig;
            }
            await refresh();
          }),
        );
        b.querySelectorAll<HTMLSelectElement>("[data-role]").forEach((sel) =>
          sel.addEventListener("change", async () => {
            const newRole = sel.value as string;
            const msg = newRole === "owner"
              ? "转交网络所有权给该成员？原创建者将变为普通成员。"
              : `将该成员设为「${roleLabel(newRole)}」？`;
            if (!(await confirmDialog("修改角色", msg, true))) {
              sel.value = sel.dataset.cur!;
              return;
            }
            const origVal = sel.value;
            sel.disabled = true;
            try {
              const r = await ctlOrClean(nid, "修改角色", () =>
                backend.setRole!({ nid, nodeId: sel.dataset.role!, role: sel.value }));
              if (r === null) { sel.disabled = false; sel.value = sel.dataset.cur!; return; }
              sel.dataset.cur = origVal;
              toast("角色已更新");
            } catch (e) {
              toast(String(e), "err");
              sel.value = sel.dataset.cur!;
            }
            sel.disabled = false;
            await refresh();
          }),
        );
        b.querySelectorAll<HTMLElement>("[data-pend]").forEach((k) => {
          const deny = k.classList.contains("danger");
          k.addEventListener("click", async () => {
            const pid = k.dataset.pend!;
            if (!(await confirmDialog(deny ? "拒绝加入请求" : "批准加入请求", deny ? "拒绝后该设备无法加入。继续？" : "批准后该设备立即加入网络。继续？", deny))) return;
            const btn = k as HTMLButtonElement;
            const orig = btn.textContent;
            btn.disabled = true;
            btn.textContent = deny ? "拒绝中…" : "批准中…";
            try {
              if (deny) await backend.deny({ nid, pendingId: pid });
              else await backend.approve({ nid, pendingId: pid });
              toast(deny ? "已拒绝" : "已批准");
              closeModal();
            } catch (e) {
              toast(String(e), "err");
              btn.disabled = false;
              btn.textContent = orig;
            }
            await refresh();
          });
        });
      },
    });
    return;
  }
  // Non-owner: read-only peers view. Render cached data immediately when
  // available instead of waiting for two upstream round-trips.
  let r = peerDetails[nid];
  let info = ownerInfo[nid];
  const missing: Promise<void>[] = [];
  if (!r) missing.push(withTimeout(backend.peers(nid), 3000, "成员信息加载超时").then((v) => { r = v; peerDetails[nid] = v; }));
  if (!info) missing.push(withTimeout(backend.netinfo(nid), 3000, "成员信息加载超时").then((v) => { info = v; ownerInfo[nid] = v; }));
  if (missing.length) await Promise.all(missing);
  if (!r || !info) {
    toast("成员信息加载失败，请稍后重试", "err");
    return;
  }
  const all = onlineFirst((r.self ? [r.self, ...(r.peers ?? [])] : (r.peers ?? [])).filter((nd) => !nd.isHub), (nd) => nd.ip === myIp || !!nd.online);
  const rows = all.map((nd) => {
    const isSelf = nd.ip === myIp;
    const online = nd.online ? '<span class="pill ok">在线</span>' : '<span class="pill off">离线</span>';
    const routeCell = nodeRouteCell(info.routes ?? r.routes, nd.id);
    return `<tr><td class="mono">${esc(nd.ip)}</td><td>${deviceLabel(nd)}</td><td>${online}</td><td>${routeCell}</td><td>${isSelf ? `<span class="muted">自己</span>` : ""}</td></tr>`;
  }).join("");
  openModal({
    title: `成员 · ${nid}`,
    wide: true,
    body: `<p class="hint">成员列表（只读，本机非创建者）</p><div class="tbl-wrap"><table class="members"><thead><tr><th>IP</th><th>设备</th><th>状态</th><th>目标路由</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>`,
  });
}

/* ── Network ownership transfer ──────────────────────────────── */
async function openTransferModal(nid: string) {
  const mine = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (!mine) return;
  if (mine.serverState === "gone") {
    toast("该网络已删除，无法移交", "err");
    return;
  }
  if (!mine.owner) {
    toast("只有创建者可以移交网络", "err");
    return;
  }
  if (!backend.setRole) {
    toast("当前平台不支持移交网络", "err");
    return;
  }
  const selfIP = mine.ip;
  const selfDevice = status?.deviceId;
  const filterTargets = (nodes: ReadonlyArray<Partial<NetNode>> | undefined): NetNode[] =>
    ((nodes ?? []) as NetNode[]).filter((nd) =>
      !!nd.deviceId &&
      // WireGuard-app clients (deviceId "wg-*") are not real Snet peers and
      // cannot take over ownership.
      !nd.deviceId.startsWith("wg-") &&
      !nd.isHub &&
      nd.ip !== selfIP &&
      nd.deviceId !== selfDevice &&
      String(nd.role || "").toLowerCase() !== "owner");
  const buildOptions = (targets: NetNode[]): string =>
    targets
      .map((nd) => `<option value="${esc(nd.id)}">${esc(deviceLabelText(nd))} · ${esc(nd.ip)}${nd.online ? "" : "（离线）"}</option>`)
      .join("");

  const cachedNodes = (ownerInfo[nid]?.nodes as unknown as NetNode[] | undefined) ?? peerDetails[nid]?.peers;
  const initialTargets = filterTargets(cachedNodes);
  const initialOptions = initialTargets.length
    ? buildOptions(initialTargets)
    : `<option value="">正在加载可移交设备…</option>`;

  // Open the modal immediately using cached member data so clicking "移交网络"
  // responds on the same frame; refresh from the server in the background.
  openModal({
    title: "移交网络",
    body: `<p class="hint">选择接收「创建者」身份的设备，移交后本设备变为普通成员。</p>
      <div class="form-field">
        <label for="transfer-target">目标设备</label>
        <select id="transfer-target" class="form-control" ${initialTargets.length ? "" : "disabled"}>${initialOptions}</select>
      </div>
      <p class="msg" id="transfer-result"></p>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="transfer-submit" class="btn" ${initialTargets.length ? "" : "disabled"}>确认移交</button>`,
    onBody: (body) => {
      body.querySelector("[data-close]")?.addEventListener("click", closeModal);
      const sel = body.querySelector<HTMLSelectElement>("#transfer-target")!;
      const result = body.querySelector<HTMLElement>("#transfer-result")!;
      const submit = body.querySelector<HTMLButtonElement>("#transfer-submit")!;
      let submitting = false;

      void backend.netinfo(nid).then((detail) => {
        ownerInfo[nid] = detail;
        if (submitting || !body.isConnected) return;
        const freshTargets = filterTargets(detail.nodes as unknown as NetNode[] | undefined);
        if (!freshTargets.length) {
          sel.innerHTML = `<option value="">暂无可接收创建者身份的设备</option>`;
          sel.disabled = true;
          submit.disabled = true;
          result.className = "msg err";
          result.textContent = "网内没有可接收创建者身份的设备";
          return;
        }
        const prev = sel.value;
        sel.innerHTML = buildOptions(freshTargets);
        if (prev && freshTargets.some((nd) => nd.id === prev)) {
          sel.value = prev;
        }
        sel.disabled = false;
        submit.disabled = false;
      }).catch((err) => {
        if (submitting || !body.isConnected || initialTargets.length) return;
        sel.innerHTML = `<option value="">加载失败</option>`;
        result.className = "msg err";
        result.textContent = `获取成员列表失败: ${String(err).replace(/^Error:\s*/, "")}`;
      });

      submit.addEventListener("click", async () => {
        if (!sel.value) return;
        submitting = true;
        submit.disabled = true;
        sel.disabled = true;
        result.className = "msg";
        result.textContent = "移交中…";
        try {
          await backend.setRole!({ nid, nodeId: sel.value, role: "owner" });
          closeModal();
          toast("已移交网络创建者身份");
          // Ownership changed: drop the cached owner/member snapshots so the
          // detail view re-renders as a member immediately instead of waiting
          // for the background poll throttle to expire.
          delete ownerInfo[nid];
          delete peerDetails[nid];
          delete peerSummary[nid];
          delete peerErrors[nid];
          lastOwnerFetch = 0;
          lastPeerSubnetsFetch = 0;
          await refresh();
        } catch (err) {
          submitting = false;
          result.className = "msg err";
          result.textContent = `移交失败: ${String(err).replace(/^Error:\s*/, "").replace(/^server \d+:\s*/, "")}`;
          sel.disabled = false;
          submit.disabled = false;
        }
      });
    },
  });
}

/* ── Public ingress ──────────────────────────────────────────── */
const INGRESS_WAITING_DEVICE = "等待设备允许公网访问";
const INGRESS_WAITING_ROUTE = "等待网关允许公网访问此路由";

function ingressStatusLabel(status?: string): string {
  switch (status) {
    case "active": return "已生效";
    case "error": return "失败";
    case "pending": return "等待生效";
    default: return "等待生效";
  }
}

function ingressStatusClass(status?: string): string {
  return status === "active" ? "ok" : status === "error" ? "err" : "warn";
}

function hubNodeFor(nid: string): NetNode | undefined {
  const n = (status?.networks ?? []).find((x) => x.networkId === nid);
  const info = ownerInfo[nid];
  const hubID = info?.hubNodeId || n?.hubNodeId || "";
  return (info?.nodes ?? []).find((nd) => (hubID && nd.id === hubID) || nd.isHub) as NetNode | undefined;
}

async function promptEnableHub(nid: string, reason: string): Promise<void> {
  const n = (status?.networks ?? []).find((x) => x.networkId === nid);
  if (!n?.owner || !backend.enableHub) return;
  let enabled = n.useHubNode ?? ownerInfo[nid]?.useHubNode;
  if (enabled === undefined) {
    try {
      const info = await backend.netinfo(nid);
      ownerInfo[nid] = info;
      enabled = info.useHubNode;
    } catch {
      // If the server is unreachable, leave it to the action that follows.
    }
  }
  if (enabled) return;
  const ok = await confirmDialog("启用中继HUB", `${reason}需要中继HUB。是否现在启用？`);
  if (!ok) return;
  try {
    await backend.enableHub(nid);
    await refreshAfterDeviceChange();
    toast("中继HUB已启用", "ok");
  } catch (e) {
    toast(`启用中继HUB失败: ${e}`, "err");
  }
}

async function openNetworkFeatureModal(nid: string, kind: string) {
  const net = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (!net) return;
  let detail = ownerInfo[nid];
  if ((kind === "hub" || kind === "dns") && !detail) {
    try {
      detail = await backend.netinfo(nid);
      ownerInfo[nid] = detail;
    } catch {
      // Fall back to the local status snapshot when the server is unreachable.
    }
  }
  refreshNativeScreenShareState();
  const peer = peerDetails[nid];
  const nativeShareHere = isAndroidClient() && nativeScreenShareState.available && nativeScreenShareState.running && nativeScreenShareState.nid === nid;
  const selfShare = nativeShareHere || !!(peer?.self && peer?.screenShare && peer.screenShare.sharerNodeId === peer.self.id);
  const activeApproval = nativeShareHere ? nativeScreenShareState.requireApproval : !!peer?.screenShare?.requireApproval;
  const current = kind === "hub"
    ? !!(detail?.useHubNode ?? net.useHubNode)
    : kind === "dns"
      ? !!(net.dnsDomain || detail?.dnsEnabled || detail?.dnsDomain)
      : kind === "my-screen-share"
        ? selfShare
        : !!net.lanNat;
  const meta = kind === "hub"
    ? {
        title: "中继HUB",
        icon: ICON_HUB,
        desc: "由协调服务提供的公网中继节点，用于公网访问、WireGuard 出口和 .snet DNS。",
        switchTitle: "启用中继HUB",
        switchDesc: "关闭后，依赖 Hub 的公网访问和 .snet 域名解析会停止。",
      }
    : kind === "dns"
      ? {
          title: ".snet 域名",
          icon: ICON_DNS,
          desc: "为网络成员分配 <设备名>.<子域>.snet 域名，并通过中继HUB提供 DNS 解析。",
          switchTitle: "启用 .snet 域名",
          switchDesc: "启用时会自动开启中继HUB；当前套餐不允许 Hub 路由时可能失败。",
        }
      : kind === "my-screen-share"
        ? {
            title: "共享我的屏幕",
            icon: ICON_SCREEN,
            desc: "将本机 Android 屏幕共享给网络成员；首期仅画面、不含音频，不录制、不支持远程控制。",
            switchTitle: "开启屏幕共享",
            switchDesc: "开启后其他成员会在成员列表看到观看入口；切到桌面或其他 App 会继续共享，锁屏/熄屏自动停止。",
          }
        : {
            title: "LAN NAT",
            icon: ICON_LAN,
            desc: "把本机作为本地局域网的 NAT 出口，让未安装 Snet 的设备通过本机访问当前网络的委派路由。",
            switchTitle: "启用 LAN NAT",
            switchDesc: "按 LAN 接口转发并 NAT；macOS 使用 PF，Linux/OpenWrt 使用 iptables/fw4，需要本机管理员权限。",
          };
  const dnsLabel = String(detail?.dnsLabel || "");
  openModal({
    title: meta.title,
    body: `<div class="feature-modal">
      <div class="feature-modal-head">
        <div class="feature-modal-icon">${meta.icon}</div>
        <div><b>${meta.title}</b><p>${meta.desc}</p></div>
      </div>
      <div class="settings-row feature-switch-row">
        <div class="settings-row-main">
          <div class="settings-row-title">${meta.switchTitle}</div>
          <div class="settings-row-desc">${meta.switchDesc}</div>
        </div>
        <label class="switch"><input id="feature-enabled" type="checkbox" ${current ? "checked" : ""} /><span class="slider"></span></label>
      </div>
      ${kind === "dns" ? `<div class="feature-field" id="feature-dns-field" ${current ? "" : "hidden"}>
        <label for="feature-dns-label">.snet 子域</label>
        <div class="snet-domain-input">
          <input id="feature-dns-label" class="form-control" type="text" value="${esc(dnsLabel)}" placeholder="留空自动生成" maxlength="63" />
          <span>.snet</span>
        </div>
        <p class="hint">成员域名格式：<code>&lt;设备名&gt;.&lt;子域&gt;.snet</code>；留空时由服务端自动生成。</p>
      </div>` : ""}
      ${kind === "my-screen-share" ? `<div class="settings-row feature-switch-row" id="feature-approval-field">
          <div class="settings-row-main">
            <div class="settings-row-title">观看需要审批</div>
            <div class="settings-row-desc">开启后所有观看者（包括 Owner）都需本机同意；同一轮共享内已同意的观看者重新进入观看窗口免重复审批。</div>
          </div>
          <label class="switch"><input id="feature-require-approval" type="checkbox" ${current ? (activeApproval ? "checked" : "") : ""} ${current ? "disabled" : ""} /><span class="slider"></span></label>
      </div>${current ? `<p class="hint feature-approval-hint">共享进行中，如需更改审批方式请先停止共享再重新开启。</p>` : ""}` : ""}
      ${kind === "lan-nat" ? `<div class="feature-field">
        <p class="hint">仅转发当前网络已生效的委派路由：<code>${esc((net.lanNatRoutes ?? []).join(", ") || "正在等待委派路由")}</code></p>
        <p class="hint">开启后，局域网设备可将网关指向本机 LAN IP，仅用于访问上述委派子网；不会提供互联网全局出口。请只在可信局域网中开启。</p>
      </div>` : ""}
      <p class="msg feature-status ${current ? "ok" : ""}" id="feature-status">${current ? "当前已开启" : "当前未开启"}</p>
      <p class="msg" id="feature-result"></p>
    </div>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="feature-save" class="btn">保存</button>`,
    onBody: (body) => {
      const input = body.querySelector<HTMLInputElement>("#feature-enabled")!;
      const field = body.querySelector<HTMLElement>("#feature-dns-field");
      const approvalField = body.querySelector<HTMLElement>("#feature-approval-field");
      const approvalInput = body.querySelector<HTMLInputElement>("#feature-require-approval");
      const status = body.querySelector<HTMLElement>("#feature-status")!;
      const result = body.querySelector<HTMLElement>("#feature-result")!;
      const save = body.querySelector<HTMLButtonElement>("#feature-save")!;
      const sync = () => {
        if (field) field.hidden = !input.checked;
        if (approvalField && !current) approvalField.hidden = !input.checked;
        status.className = `msg feature-status ${input.checked ? "ok" : ""}`;
        status.textContent = current ? (input.checked ? "当前已开启" : "保存后关闭") : (input.checked ? "保存后开启" : "当前未开启");
      };
      input.addEventListener("change", sync);
      sync();
      save.addEventListener("click", async () => {
        const want = input.checked;
        const label = (body.querySelector<HTMLInputElement>("#feature-dns-label")?.value || "").trim();
        save.disabled = true;
        result.className = "msg";
        result.textContent = "保存中…";
        try {
          if (kind === "hub") {
            if (want) await backend.enableHub?.(nid);
            else await backend.disableHub?.(nid);
          } else if (kind === "dns") {
            await backend.updateSettings({ nid, name: "", subnet: "", approvalRequired: null, dnsLabel: label || undefined, dnsEnabled: want });
          } else if (kind === "my-screen-share") {
            if (want && current) {
              closeModal();
              return;
            }
            const approval = approvalInput?.checked ?? false;
            const bridge = (window as any).SnetAndroid;
            if (want) {
              if (isAndroidClient() && bridge && typeof bridge.startScreenShare === "function") {
                bridge.startScreenShare(nid, approval);
              } else {
                await backend.screenShareStart?.(nid, approval);
              }
              closeModal();
              toast(approval ? "请在系统弹窗中允许录屏；其他成员观看需经本机同意" : "请在系统弹窗中允许录屏");
              window.setTimeout(() => { void refresh(true); }, 1200);
              return;
            }
            if (isAndroidClient() && bridge && typeof bridge.stopScreenShare === "function") {
              bridge.stopScreenShare();
            } else {
              await backend.screenShareStop?.(nid);
            }
            closeModal();
            toast("已停止屏幕共享");
            window.setTimeout(() => { void refresh(true); }, 600);
            return;
          } else {
            await backend.setLANNAT?.({ nid, enabled: want });
          }
          closeModal();
          toast(`${meta.title}${want ? "已开启" : "已关闭"}`, want ? "ok" : undefined);
          await refreshAfterDeviceChange();
        } catch (e) {
          result.className = "msg err";
          result.textContent = `保存失败: ${String(e).replace(/^Error:\s*/, "")}`;
          save.disabled = false;
        }
      });
    },
  });
}

const PUBLIC_SUFFIXES = new Set([
  "eu.org", "co.uk", "org.uk", "me.uk", "ac.uk", "gov.uk",
  "com.cn", "net.cn", "org.cn", "gov.cn",
  "com.au", "net.au", "org.au", "co.nz", "co.jp", "ne.jp", "or.jp",
  "com.br", "com.hk", "com.tw", "co.kr", "com.sg",
]);

function coordinationDomainSuffix(serverUrl: string): string {
  let host = "";
  try { host = new URL(serverUrl).hostname.toLowerCase().replace(/\.$/, ""); } catch { return ""; }
  if (!host || /^[0-9.]+$/.test(host) || host.includes(":")) return "";
  const labels = host.split(".");
  if (labels.length <= 2) return host;
  const parent = labels.slice(1).join(".");
  // If stripping one label leaves a public suffix, the server host itself is
  // the registrable domain (e.g. uizhi.eu.org), so keep the whole host.
  return PUBLIC_SUFFIXES.has(parent) ? host : parent;
}

function ingressDomainIsCoordination(domain: string, serverUrl: string): boolean {
  const d = domain.trim().toLowerCase().replace(/\.$/, "");
  const suffix = coordinationDomainSuffix(serverUrl);
  return !!suffix && (d === suffix || d.endsWith("." + suffix));
}

function ingressDefaultName(domain: string): string {
  const d = domain.trim().toLowerCase().replace(/\.+$/, "");
  const i = d.indexOf(".");
  return i > 0 ? d.slice(0, i) : d;
}

async function openIngressModal(nid: string, initialTab: "form" | "list" = "form") {
  const mine = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (!mine) return;
  if (!canManageNetwork(mine)) {
    toast("只有网络所有者或管理员可以管理公网访问", "err");
    return;
  }
  if (!backend.ingressRoutes || !backend.createIngress || !backend.deleteIngress) {
    toast("当前平台不支持公网访问", "err");
    return;
  }
  let routes: IngressRoute[] = [];
  let peers: PeersResp | undefined;
  let detail: NetInfoDetail | undefined;
  try {
    const [loadedRoutes, loadedPeers, loadedDetail] = await Promise.all([
      withTimeout(backend.ingressRoutes(nid, true), 3000, "公网访问加载超时"),
      withTimeout(backend.peers(nid), 3000, "成员信息加载超时").catch(() => undefined),
      backend.netinfo ? withTimeout(backend.netinfo(nid), 3000, "网络详情加载超时").catch(() => undefined) : Promise.resolve(undefined),
    ]);
    routes = loadedRoutes;
    peers = loadedPeers;
    detail = loadedDetail;
    if (detail) ownerInfo[nid] = detail;
  } catch (err) {
    toast(String(err), "err");
    return;
  }
  ingressInfo[nid] = routes;

  let publicHost = "";
  try { publicHost = new URL(mine.snetServUrl || "").hostname; } catch { publicHost = ""; }
  const hubOn = !!(ownerInfo[nid]?.useHubNode ?? mine.useHubNode);
  const nodes: NetNode[] = peers?.self ? [peers.self, ...(peers.peers ?? [])] : (peers?.peers ?? []);
  const nodeByID = new Map(nodes.map((n) => [n.id, n]));
  const targets = nodes.filter((n) => !n.isHub);
  const netRoutes = ((detail ?? ownerInfo[nid])?.routes ?? []) as RelayRoute[];
  const customRoutes = netRoutes.filter((rt) =>
    !rt.domain && !!rt.cidr && !!rt.targetNodeId && !nodeByID.get(rt.targetNodeId)?.isHub);
  const nodeLabel = (nodeId: string): string => {
    const nd = nodeByID.get(nodeId);
    return nd ? (nd.deviceName || displayDeviceID(nd.deviceId) || nd.ip || nodeId) : nodeId;
  };
  const targetOptions = targets.map((n) =>
    `<option value="${esc(n.id)}">${esc(n.deviceName || displayDeviceID(n.deviceId) || n.id)} · ${esc(n.ip)}</option>`).join("");
  const authOptions = [
    ["none", "不启用", "直接开放入口"],
    ["basic", "用户名密码", "HTTP Basic 认证"],
    ["pin", "访问码 PIN", "输入访问码进入"],
    ["oidc", "OIDC / SSO", "使用身份提供商登录"],
  ].map(([value, title, desc]) => `<label class="ingress-auth-option">
      <input type="radio" name="ingress-auth-mode" value="${value}" ${value === "none" ? "checked" : ""} />
      <span class="ingress-auth-option-body"><strong>${title}</strong><small>${desc}</small></span>
    </label>`).join("");

  const authLabel = (mode?: string): string => {
    switch (mode) {
      case "basic": return "用户名密码";
      case "pin": return "访问码 PIN";
      case "oidc": return "OIDC / SSO";
      default: return "无入口认证";
    }
  };

  const renderIngressList = (): string => {
    if (!routes.length) {
      return `<div class="ingress-empty">
        <div class="ingress-empty-icon">↗</div>
        <strong>还没有公网访问映射</strong>
        <p>把 NAS 面板、Web 服务或局域网里的子网主机映射到一个域名，Snet 会处理证书与 HTTPS。</p>
        <button type="button" class="btn sm" data-ingress-new="1">新建映射</button>
      </div>`;
    }
    return routes.map((r) => {
      const target = nodeByID.get(r.targetNodeId);
      const targetHost = r.targetIp || target?.ip || "目标设备";
      const targetName = r.targetIp
        ? `子网路由 ${r.targetIp}`
        : (target ? (target.deviceName || displayDeviceID(target.deviceId) || target.ip) : (r.targetNodeId || "未知目标"));
      const targetMeta = r.targetIp
        ? `网关 ${nodeLabel(r.targetGatewayNodeId || "")} · ${r.targetRouteCidr || "未知网段"}`
        : (r.targetDeviceId || target?.ip || "");
      const chips = [authLabel(r.authMode)];
      if (r.allowIps?.length) chips.push(`IP 白名单 ${r.allowIps.length}`);
      if (r.allowMethods?.length) chips.push(`方法 ${r.allowMethods.join(" / ")}`);
      if (r.denyPaths?.length) chips.push(`禁止路径 ${r.denyPaths.length}`);
      if (r.authMode === "oidc" && r.allowedUsers?.length) chips.push(`用户 ${r.allowedUsers.length}`);
      if (r.authMode === "oidc" && r.allowedGroups?.length) chips.push(`分组 ${r.allowedGroups.length}`);
      const statusClass = ingressStatusClass(r.status);
      const errClass = r.status === "error" ? "err" : "warn";
      const title = r.name || ingressDefaultName(r.domain);
      return `<article class="ingress-card${r.enabled ? "" : " is-disabled"}">
        <div class="ingress-card-head">
          <div class="ingress-card-title">
            <span class="ingress-card-icon" aria-hidden="true">↗</span>
            <div class="ingress-card-heading">
              <div class="ingress-card-name">${esc(title)} <span class="pill ${statusClass}">${esc(ingressStatusLabel(r.status))}</span></div>
              <div class="ingress-card-domain">${esc(r.domain)}</div>
            </div>
          </div>
          <label class="switch ingress-card-switch" title="${r.enabled ? "停用映射" : "启用映射"}">
            <input type="checkbox" data-ingress-enabled="${esc(r.id)}" ${r.enabled ? "checked" : ""} aria-label="${r.enabled ? "停用映射" : "启用映射"}" />
            <span class="slider"></span>
          </label>
        </div>
        <div class="ingress-card-flow">
          <code class="ingress-card-url">https://${esc(r.domain)}</code>
          <span class="ingress-card-arrow" aria-hidden="true">→</span>
          <code>${esc(r.scheme)}://${esc(targetHost)}:${r.port}</code>
        </div>
        <div class="ingress-card-target"><span>${esc(targetName)}</span>${targetMeta ? `<small>${esc(targetMeta)}</small>` : ""}</div>
        <div class="ingress-card-chips">${chips.map((chip) => `<span class="ingress-chip">${esc(chip)}</span>`).join("")}</div>
        ${r.lastError ? `<div class="ingress-card-error ${errClass}" role="status"><span class="ingress-card-error-mark">!</span><span>${esc(r.lastError)}</span></div>` : ""}
        <div class="ingress-card-actions">
          <button type="button" class="btn ghost sm" data-ingress-edit="${esc(r.id)}">编辑</button>
          <button type="button" class="btn danger ghost sm" data-ingress-delete="${esc(r.id)}">删除</button>
        </div>
      </article>`;
    }).join("");
  };

  const body = `
    <div class="ingress-modal-intro">
      <div>
        <strong>把网络里的服务安全地开放到公网</strong>
        <p>填写访问域名和上游服务，目标授权后 Snet 会自动签发证书并启用 HTTPS。</p>
      </div>
      <button type="button" class="btn ghost sm ingress-help-btn" id="ingress-help-toggle" aria-expanded="false" aria-controls="ingress-help-panel">配置说明</button>
    </div>
    <div class="ingress-help-panel" id="ingress-help-panel" hidden>
      <div class="ingress-help-steps">
        <div><span>1</span><b>解析域名</b><small>把域名指向协调服务器，等待 DNS 生效。</small></div>
        <div><span>2</span><b>目标授权</b><small>目标设备允许公网访问；子网路由 IP 由网关设备允许该路由的公网访问。</small></div>
        <div><span>3</span><b>自动启用 HTTPS</b><small>映射生效后自动申请证书并开放访问。</small></div>
      </div>
      <p class="ingress-help-note"><b>注意：</b>入口认证不能替代上游应用自身的登录；IP 白名单限制的是公网访客，不是目标 IP。</p>
    </div>
    ${hubOn ? "" : `<div class="service-warning" role="note">
      <div><b>公网访问暂不可用</b><br />当前中继 HUB 未开启。你可以先配置公网访问映射，开启中继 HUB 后会自动生效。</div>
      <button type="button" class="btn ghost sm" id="ingress-enable-hub">开启</button>
    </div>`}
    <div class="config-tabs-wrap ingress-config">
      <nav class="config-tabs" role="tablist" aria-label="公网访问配置">
        <button type="button" class="config-tab${initialTab === "form" ? " active" : ""}" role="tab" aria-selected="${initialTab === "form" ? "true" : "false"}" data-config-tab="form">新建映射</button>
        <button type="button" class="config-tab${initialTab === "list" ? " active" : ""}" role="tab" aria-selected="${initialTab === "list" ? "true" : "false"}" data-config-tab="list">已配置映射 <span class="config-tab-count" id="ingress-tab-count">${routes.length}</span></button>
      </nav>
      <div class="config-tab-panel" data-config-panel="form" role="tabpanel"${initialTab === "list" ? " hidden" : ""}>
        <form class="ingress-form" id="ingress-form" novalidate>
          <div class="ingress-edit-banner" id="ingress-edit-banner" hidden>
            <span>正在编辑 <strong id="ingress-edit-name"></strong></span>
            <button type="button" class="btn ghost sm" id="ingress-cancel-edit">取消编辑</button>
          </div>
          <section class="ingress-section">
            <div class="ingress-section-head"><span class="ingress-step">1</span><div><h4>访问入口</h4><p>公网访客通过这个域名访问你的服务。</p></div></div>
            <div class="ingress-grid ingress-grid-entry">
              <div class="ingress-field" data-field="domain">
                <label for="ingress-domain">域名</label>
                <input id="ingress-domain" class="form-control" type="text" placeholder="例如 camera.example.com" autocomplete="off" spellcheck="false" />
                <div class="ingress-field-error" data-field-error="domain"></div>
              </div>
              <div class="ingress-field" data-field="name">
                <label for="ingress-name">显示名称 <span class="ingress-optional">可选</span></label>
                <input id="ingress-name" class="form-control" type="text" maxlength="64" placeholder="默认取域名前缀" autocomplete="off" />
              </div>
            </div>
            <div class="ingress-preview">
              <span>公网地址</span>
              <code id="ingress-public-url">保存后生成公网访问地址</code>
            </div>
            <p class="ingress-inline-help">将域名解析到协调服务器${publicHost ? `：CNAME 指向 <code>${esc(publicHost)}</code>，或 A/AAAA 记录指向服务器公网 IP` : "公网 IP"}。
              ${publicHost ? `<button type="button" class="ingress-link-btn" id="ingress-copy-dns" data-copy-dns="${esc(publicHost)}">复制 CNAME 目标</button>` : ""}</p>
          </section>

          <section class="ingress-section">
            <div class="ingress-section-head"><span class="ingress-step">2</span><div><h4>上游服务</h4><p>选择服务所在的设备，或填写已委派子网路由内的 IP。</p></div></div>
            <div class="ingress-mode-switch" role="group" aria-label="目标类型">
              <button type="button" class="ingress-mode-btn active" data-target-mode="device" aria-pressed="true">网络设备</button>
              <button type="button" class="ingress-mode-btn" data-target-mode="ip" aria-pressed="false">子网路由 IP</button>
            </div>
            <div class="ingress-target-panel" id="ingress-target-device-panel">
              <div class="ingress-field" data-field="target-device">
                <label for="ingress-target">目标设备</label>
                <select id="ingress-target" class="form-control" ${targets.length ? "" : "disabled"}>
                  ${targetOptions || '<option value="">网络内暂无可配置设备</option>'}
                </select>
                <div class="ingress-field-error" data-field-error="target-device"></div>
              </div>
            </div>
            <div class="ingress-target-panel" id="ingress-target-ip-panel" hidden>
              <div class="ingress-field" data-field="target-ip">
                <label for="ingress-target-ip">子网路由 IP</label>
                <input id="ingress-target-ip" class="form-control" type="text" placeholder="例如 192.168.50.10" autocomplete="off" spellcheck="false" />
                <div class="ingress-field-error" data-field-error="target-ip"></div>
              </div>
              <div class="ingress-route-match" id="ingress-target-ip-hint"></div>
            </div>
            <div class="ingress-grid ingress-grid-service">
              <div class="ingress-field ingress-field-scheme" data-field="scheme">
                <label for="ingress-scheme">上游协议</label>
                <select id="ingress-scheme" class="form-control"><option value="http">HTTP</option><option value="https">HTTPS</option></select>
              </div>
              <div class="ingress-field ingress-field-port" data-field="port">
                <label for="ingress-port">端口</label>
                <input id="ingress-port" class="form-control" type="number" min="1" max="65535" value="8080" />
                <div class="ingress-field-error" data-field-error="port"></div>
              </div>
            </div>
            <div class="ingress-preview">
              <span>上游地址</span>
              <code id="ingress-upstream-preview">填写目标后生成上游地址</code>
            </div>
          </section>

          <section class="ingress-section">
            <div class="ingress-section-head"><span class="ingress-step">3</span><div><h4>访问保护</h4><p>按需给公网入口增加一层身份验证和访问限制。</p></div></div>
            <div class="ingress-auth-options" role="radiogroup" aria-label="入口认证方式">${authOptions}</div>
            <div class="ingress-auth-fields" id="ingress-auth-fields" hidden>
              <div class="ingress-grid ingress-grid-auth">
                <div class="ingress-field" id="ingress-auth-user-field" data-field="auth-user">
                  <label for="ingress-auth-user">认证用户名</label>
                  <input id="ingress-auth-user" class="form-control" type="text" placeholder="例如 alice" autocomplete="off" spellcheck="false" />
                  <div class="ingress-field-error" data-field-error="auth-user"></div>
                </div>
                <div class="ingress-field" id="ingress-auth-pass-field" data-field="auth-pass">
                  <label for="ingress-auth-pass">认证密码</label>
                  <input id="ingress-auth-pass" class="form-control" type="password" placeholder="至少 8 位；编辑时留空保持不变" autocomplete="new-password" />
                  <div class="ingress-field-error" data-field-error="auth-pass"></div>
                </div>
                <div class="ingress-field" id="ingress-auth-pin-field" data-field="auth-pin">
                  <label for="ingress-auth-pin">访问码 PIN</label>
                  <input id="ingress-auth-pin" class="form-control" type="password" inputmode="numeric" maxlength="8" placeholder="6–8 位数字；编辑时留空保持不变" autocomplete="new-password" />
                  <div class="ingress-field-error" data-field-error="auth-pin"></div>
                </div>
                <div class="ingress-field" id="ingress-auth-allowed-users-field" data-field="auth-users">
                  <label for="ingress-allowed-users">允许的用户名 <span class="ingress-optional">可选，逗号或换行分隔</span></label>
                  <input id="ingress-allowed-users" class="form-control" type="text" placeholder="例如 alice@example.com,bob@example.com" autocomplete="off" spellcheck="false" />
                </div>
                <div class="ingress-field" id="ingress-auth-allowed-groups-field" data-field="auth-groups">
                  <label for="ingress-allowed-groups">允许的分组 <span class="ingress-optional">可选，逗号或换行分隔</span></label>
                  <input id="ingress-allowed-groups" class="form-control" type="text" placeholder="例如 snet-users,ops" autocomplete="off" spellcheck="false" />
                </div>
              </div>
              <p class="ingress-inline-help" id="ingress-auth-help"></p>
            </div>
            <details class="ingress-advanced" id="ingress-advanced">
              <summary><span>高级访问限制</span><span class="ingress-advanced-state" id="ingress-advanced-count">未设置</span></summary>
              <div class="ingress-advanced-body">
                <div class="ingress-field">
                  <label for="ingress-allow-ips">IP 白名单 <span class="ingress-optional">可选，每行一个 IP 或 CIDR</span></label>
                  <textarea id="ingress-allow-ips" class="form-control" rows="2" placeholder="例如 203.0.113.10&#10;203.0.113.0/24" spellcheck="false"></textarea>
                  <p class="ingress-inline-help">限制哪些公网访客可以访问入口；这里填访问者 IP，不是目标设备或子网路由 IP。</p>
                </div>
                <div class="ingress-grid ingress-grid-advanced">
                  <div class="ingress-field">
                    <label for="ingress-allow-methods">允许的 HTTP 方法 <span class="ingress-optional">留空不限制</span></label>
                    <input id="ingress-allow-methods" class="form-control" type="text" placeholder="例如 GET,POST" autocomplete="off" spellcheck="false" />
                  </div>
                  <div class="ingress-field">
                    <label for="ingress-deny-paths">禁止路径 <span class="ingress-optional">逗号或换行分隔</span></label>
                    <input id="ingress-deny-paths" class="form-control" type="text" placeholder="例如 /admin/*,/api/internal/*" autocomplete="off" spellcheck="false" />
                  </div>
                </div>
              </div>
            </details>
            <p class="ingress-security-note">入口认证只保护公网入口，不能替代上游应用自身的登录和安全策略。</p>
          </section>
          <div class="ingress-form-actions">
            <span class="ingress-foot-msg" id="ingress-msg" role="alert"></span>
            <button type="button" class="btn" id="ingress-save">添加映射</button>
          </div>
        </form>
      </div>
      <div class="config-tab-panel" data-config-panel="list" role="tabpanel"${initialTab === "form" ? " hidden" : ""}>
        <div class="ingress-list-head"><p>已配置的公网映射。停用后会保留配置，再次启用即可恢复。</p></div>
        <div class="ingress-cards" id="ingress-list">${renderIngressList()}</div>
      </div>
    </div>`;

  openModal({
    title: "公网访问",
    wide: true,
    className: "ingress-modal",
    body,
    footer: `<button type="button" data-close class="btn ghost">关闭</button>`,
    onBody: (root) => {
      const setConfigTab = initConfigTabs(root, initialTab);
      const bodyEl = root.querySelector<HTMLElement>(".modal-body");
      const form = root.querySelector<HTMLFormElement>("#ingress-form")!;
      const saveBtn = root.querySelector<HTMLButtonElement>("#ingress-save")!;
      const msg = root.querySelector<HTMLElement>("#ingress-msg")!;
      const listEl = root.querySelector<HTMLElement>("#ingress-list")!;
      const tabCount = root.querySelector<HTMLElement>("#ingress-tab-count")!;
      const domain = root.querySelector<HTMLInputElement>("#ingress-domain")!;
      const nameInput = root.querySelector<HTMLInputElement>("#ingress-name")!;
      const target = root.querySelector<HTMLSelectElement>("#ingress-target")!;
      const targetIP = root.querySelector<HTMLInputElement>("#ingress-target-ip")!;
      const scheme = root.querySelector<HTMLSelectElement>("#ingress-scheme")!;
      const port = root.querySelector<HTMLInputElement>("#ingress-port")!;
      const devicePanel = root.querySelector<HTMLElement>("#ingress-target-device-panel")!;
      const ipPanel = root.querySelector<HTMLElement>("#ingress-target-ip-panel")!;
      const routeMatch = root.querySelector<HTMLElement>("#ingress-target-ip-hint")!;
      const publicURL = root.querySelector<HTMLElement>("#ingress-public-url")!;
      const upstreamPreview = root.querySelector<HTMLElement>("#ingress-upstream-preview")!;
      const authFields = root.querySelector<HTMLElement>("#ingress-auth-fields")!;
      const authHelp = root.querySelector<HTMLElement>("#ingress-auth-help")!;
      const authUserField = root.querySelector<HTMLElement>("#ingress-auth-user-field")!;
      const authPassField = root.querySelector<HTMLElement>("#ingress-auth-pass-field")!;
      const authPinField = root.querySelector<HTMLElement>("#ingress-auth-pin-field")!;
      const authUsersField = root.querySelector<HTMLElement>("#ingress-auth-allowed-users-field")!;
      const authGroupsField = root.querySelector<HTMLElement>("#ingress-auth-allowed-groups-field")!;
      const authUser = root.querySelector<HTMLInputElement>("#ingress-auth-user")!;
      const authPass = root.querySelector<HTMLInputElement>("#ingress-auth-pass")!;
      const authPin = root.querySelector<HTMLInputElement>("#ingress-auth-pin")!;
      const allowIps = root.querySelector<HTMLTextAreaElement>("#ingress-allow-ips")!;
      const allowMethods = root.querySelector<HTMLInputElement>("#ingress-allow-methods")!;
      const denyPaths = root.querySelector<HTMLInputElement>("#ingress-deny-paths")!;
      const allowedUsers = root.querySelector<HTMLInputElement>("#ingress-allowed-users")!;
      const allowedGroups = root.querySelector<HTMLInputElement>("#ingress-allowed-groups")!;
      const advanced = root.querySelector<HTMLDetailsElement>("#ingress-advanced")!;
      const advancedCount = root.querySelector<HTMLElement>("#ingress-advanced-count")!;
      const editBanner = root.querySelector<HTMLElement>("#ingress-edit-banner")!;
      const editName = root.querySelector<HTMLElement>("#ingress-edit-name")!;
      const modeButtons = Array.from(root.querySelectorAll<HTMLButtonElement>("[data-target-mode]"));
      const authRadios = () => Array.from(root.querySelectorAll<HTMLInputElement>('input[name="ingress-auth-mode"]'));
      let targetMode: "device" | "ip" = "device";
      let editingId = "";
      let editingAuthMode = "none";
      let editingAuthUser = "";
      let nameTouched = false;

      const setMsg = (text: string, kind: "" | "ok" | "err" = "") => {
        msg.className = `ingress-foot-msg${kind ? " " + kind : ""}`;
        msg.textContent = text;
      };
      const setFieldError = (key: string, text = "") => {
        const field = root.querySelector<HTMLElement>(`[data-field="${key}"]`);
        if (!field) return;
        field.classList.toggle("invalid", !!text);
        const err = field.querySelector<HTMLElement>("[data-field-error]");
        if (err) err.textContent = text;
      };
      const currentAuthMode = (): string => authRadios().find((r) => r.checked)?.value || "none";
      const selectAuthMode = (mode: string) => {
        authRadios().forEach((r) => { r.checked = r.value === mode; });
      };

      const updatePublicPreview = () => {
        const d = domain.value.trim().toLowerCase().replace(/\.+$/, "");
        publicURL.textContent = d ? `https://${d}` : "保存后生成公网访问地址";
      };
      const updateUpstreamPreview = () => {
        const host = targetMode === "ip"
          ? targetIP.value.trim()
          : (nodeByID.get(target.value)?.ip || "");
        const p = port.value.trim();
        upstreamPreview.textContent = host
          ? `${scheme.value}://${host}${p ? ":" + p : ""}`
          : "填写目标后生成上游地址";
      };
      const renderCustomMatch = () => {
        routeMatch.className = "ingress-route-match";
        const ip = targetIP.value.trim();
        if (!ip) {
          routeMatch.innerHTML = "填写 IP 后，会在这里显示匹配的网段、网关和授权状态。";
          return;
        }
        if (ipv4ToInt(ip) === null) {
          routeMatch.classList.add("is-err");
          routeMatch.innerHTML = "请输入单个 IPv4 地址，不要填写 CIDR 或端口。";
          return;
        }
        const rt = customRoutes.find((candidate) => ipInCIDR(ip, candidate.cidr));
        if (!rt) {
          routeMatch.classList.add("is-err");
          routeMatch.innerHTML = "未找到覆盖该 IP 的子网路由，请先在「目标路由」中添加并启用。";
          return;
        }
        const gwName = nodeLabel(rt.targetNodeId);
        const routeOK = rt.status === "active";
        const consentOK = rt.allowIngress === true;
        const ok = routeOK && consentOK;
        routeMatch.classList.add(ok ? "is-ok" : "is-warn");
        const next = ok
          ? "路由已生效且网关已授权，保存后由公网入口转发。"
          : !routeOK
            ? "路由尚未生效，请先让网关设备开启出口网关。"
            : `等待网关「${gwName}」在目标路由中开启“允许公网访问”。`;
        routeMatch.innerHTML = `<div class="ingress-route-match-grid">
            <div><span>匹配网段</span><code>${esc(rt.cidr)}</code></div>
            <div><span>网关设备</span><strong>${esc(gwName)}</strong></div>
            <div><span>路由状态</span><span class="pill ${routeOK ? "ok" : "warn"}">${routeOK ? "已生效" : "未生效"}</span></div>
            <div><span>网关授权</span><span class="pill ${consentOK ? "ok" : "warn"}">${consentOK ? "已允许" : "未允许"}</span></div>
          </div><p>${esc(next)}</p>`;
      };
      const syncTargetMode = () => {
        devicePanel.hidden = targetMode !== "device";
        ipPanel.hidden = targetMode !== "ip";
        modeButtons.forEach((btn) => {
          const on = btn.dataset.targetMode === targetMode;
          btn.classList.toggle("active", on);
          btn.setAttribute("aria-pressed", on ? "true" : "false");
        });
        if (targetMode === "ip") renderCustomMatch();
        updateUpstreamPreview();
      };
      const syncAuthFields = () => {
        const mode = currentAuthMode();
        authFields.hidden = mode === "none";
        authUserField.hidden = mode !== "basic";
        authPassField.hidden = mode !== "basic";
        authPinField.hidden = mode !== "pin";
        authUsersField.hidden = mode !== "oidc";
        authGroupsField.hidden = mode !== "oidc";
        authHelp.textContent = mode === "basic"
          ? "访客打开入口时需先输入用户名和密码；编辑时密码留空表示保持不变。"
          : mode === "pin"
            ? "访客需要输入 6–8 位访问码；编辑时访问码留空表示保持不变。"
            : mode === "oidc"
              ? "访客通过 OIDC / SSO 登录。用户名或分组留空表示不限制该项，两项都填时匹配任意一项即可。"
              : "";
      };
      const updateAdvanced = () => {
        const count = [allowIps.value.trim(), allowMethods.value.trim(), denyPaths.value.trim()].filter(Boolean).length;
        advancedCount.textContent = count ? `已设置 ${count} 项` : "未设置";
        advancedCount.classList.toggle("is-set", count > 0);
      };

      root.querySelector<HTMLButtonElement>("#ingress-help-toggle")?.addEventListener("click", (e) => {
        const panel = root.querySelector<HTMLElement>("#ingress-help-panel")!;
        const btn = e.currentTarget as HTMLButtonElement;
        const open = panel.hidden;
        panel.hidden = !open;
        btn.setAttribute("aria-expanded", open ? "true" : "false");
        btn.textContent = open ? "收起说明" : "配置说明";
      });
      root.querySelector<HTMLButtonElement>("#ingress-copy-dns")?.addEventListener("click", async (e) => {
        const btn = e.currentTarget as HTMLButtonElement;
        await copyText(btn.dataset.copyDns || "", btn);
      });
      const warningEl = root.querySelector<HTMLElement>(".service-warning");
      root.querySelector<HTMLButtonElement>("#ingress-enable-hub")?.addEventListener("click", async (e) => {
        const btn = e.currentTarget as HTMLButtonElement;
        btn.disabled = true;
        try {
          await backend.enableHub?.(nid);
          await refreshAfterDeviceChange();
          warningEl?.remove();
          toast("中继HUB已开启", "ok");
        } catch (err) {
          toast(`开启中继HUB失败：${String(err).replace(/^Error:\s*/, "")}`, "err");
          btn.disabled = false;
        }
      });

      modeButtons.forEach((btn) => btn.addEventListener("click", () => {
        targetMode = btn.dataset.targetMode === "ip" ? "ip" : "device";
        setFieldError("target-device");
        setFieldError("target-ip");
        syncTargetMode();
      }));
      authRadios().forEach((radio) => radio.addEventListener("change", () => {
        setFieldError("auth-user"); setFieldError("auth-pass"); setFieldError("auth-pin");
        syncAuthFields();
      }));
      domain.addEventListener("input", () => { setFieldError("domain"); updatePublicPreview(); });
      domain.addEventListener("blur", () => {
        domain.value = domain.value.trim().toLowerCase();
        updatePublicPreview();
      });
      nameInput.addEventListener("input", () => { nameTouched = true; });
      target.addEventListener("change", () => { setFieldError("target-device"); updateUpstreamPreview(); });
      targetIP.addEventListener("input", () => { setFieldError("target-ip"); renderCustomMatch(); updateUpstreamPreview(); });
      scheme.addEventListener("change", updateUpstreamPreview);
      port.addEventListener("input", () => { setFieldError("port"); updateUpstreamPreview(); });
      [allowIps, allowMethods, denyPaths].forEach((el) => el.addEventListener("input", updateAdvanced));

      const resetForm = () => {
        editingId = "";
        editingAuthMode = "none";
        editingAuthUser = "";
        nameTouched = false;
        targetMode = "device";
        domain.value = "";
        nameInput.value = "";
        target.value = target.options.length ? target.options[0].value : "";
        targetIP.value = "";
        scheme.value = "http";
        port.value = "8080";
        selectAuthMode("none");
        authUser.value = "";
        authPass.value = "";
        authPin.value = "";
        allowedUsers.value = "";
        allowedGroups.value = "";
        allowIps.value = "";
        allowMethods.value = "";
        denyPaths.value = "";
        advanced.open = false;
        editBanner.hidden = true;
        saveBtn.textContent = "添加映射";
        ["domain", "name", "target-device", "target-ip", "port", "auth-user", "auth-pass", "auth-pin"].forEach((key) => setFieldError(key));
        setMsg("");
        syncTargetMode();
        syncAuthFields();
        updateAdvanced();
        updatePublicPreview();
      };

      const loadForEdit = (route: IngressRoute) => {
        const r = route;
        editingId = r.id;
        editingAuthMode = r.authMode === "basic" ? "basic" : r.authMode === "pin" ? "pin" : r.authMode === "oidc" ? "oidc" : "none";
        editingAuthUser = r.authUser || "";
        targetMode = r.targetIp ? "ip" : "device";
        domain.value = r.domain;
        nameInput.value = r.name || ingressDefaultName(r.domain);
        nameTouched = true;
        scheme.value = r.scheme === "https" ? "https" : "http";
        port.value = String(r.port);
        targetIP.value = r.targetIp || "";
        if (r.targetIp) {
          // The pinned route may have been removed; keep the IP visible so the
          // user can see why the mapping is in an error state and reselect it.
        } else if (r.targetNodeId) {
          if (!Array.from(target.options).some((o) => o.value === r.targetNodeId)) {
            const opt = document.createElement("option");
            opt.value = r.targetNodeId;
            opt.textContent = nodeLabel(r.targetNodeId);
            target.appendChild(opt);
          }
          target.value = r.targetNodeId;
        }
        selectAuthMode(r.authMode === "basic" ? "basic" : r.authMode === "pin" ? "pin" : r.authMode === "oidc" ? "oidc" : "none");
        authUser.value = r.authUser || "";
        authPass.value = "";
        authPin.value = "";
        allowedUsers.value = (r.allowedUsers || []).join(",");
        allowedGroups.value = (r.allowedGroups || []).join(",");
        allowIps.value = (r.allowIps || []).join("\n");
        allowMethods.value = (r.allowMethods || []).join(",");
        denyPaths.value = (r.denyPaths || []).join(",");
        editName.textContent = r.name || r.domain;
        editBanner.hidden = false;
        saveBtn.textContent = "保存修改";
        advanced.open = !!(allowIps.value.trim() || allowMethods.value.trim() || denyPaths.value.trim());
        ["domain", "name", "target-device", "target-ip", "port", "auth-user", "auth-pass", "auth-pin"].forEach((key) => setFieldError(key));
        setMsg("");
        syncTargetMode();
        syncAuthFields();
        updateAdvanced();
        updatePublicPreview();
        setConfigTab("form");
        bodyEl?.scrollTo({ top: 0, behavior: "smooth" });
        domain.focus({ preventScroll: true });
      };

      root.querySelector<HTMLButtonElement>("#ingress-cancel-edit")?.addEventListener("click", () => {
        resetForm();
        toast("已取消编辑");
      });

      const validateForm = (): HTMLElement | null => {
        let first: HTMLElement | null = null;
        const fail = (key: string, text: string, el: HTMLElement) => {
          setFieldError(key, text);
          if (!first) first = el;
        };
        ["domain", "target-device", "target-ip", "port", "auth-user", "auth-pass", "auth-pin"].forEach((key) => setFieldError(key));
        const d = domain.value.trim().toLowerCase();
        const labels = d.split(".");
        const validDomain = labels.length >= 2 && d.length <= 253 && labels.every((l) => l.length > 0 && l.length <= 63 && /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(l));
        if (!d) fail("domain", "请输入域名", domain);
        else if (!validDomain) fail("domain", "域名格式无效，例如 camera.example.com", domain);
        else if (ingressDomainIsCoordination(d, mine.snetServUrl || "")) fail("domain", "不能使用协调服务器域名或其子域名", domain);
        if (targetMode === "device") {
          if (!target.value) fail("target-device", "请选择目标设备", target);
        } else {
          const ip = targetIP.value.trim();
          if (!ip) fail("target-ip", "请输入子网路由 IP", targetIP);
          else if (ipv4ToInt(ip) === null) fail("target-ip", "请输入单个 IPv4 地址", targetIP);
          else if (!customRoutes.some((rt) => ipInCIDR(ip, rt.cidr))) fail("target-ip", "该 IP 不在任何已配置的子网路由内", targetIP);
        }
        const p = Number(port.value);
        if (!Number.isInteger(p) || p < 1 || p > 65535) fail("port", "端口需在 1–65535", port);
        const auth = currentAuthMode();
        if (auth === "basic") {
          const user = authUser.value.trim();
          if (!user) fail("auth-user", "请输入认证用户名", authUser);
          const keepPassword = !!editingId && editingAuthMode === "basic" && user === editingAuthUser;
          if (!keepPassword && !authPass.value) fail("auth-pass", "请设置认证密码", authPass);
          else if (authPass.value && authPass.value.length < 8) fail("auth-pass", "认证密码至少 8 位", authPass);
        } else if (auth === "pin") {
          const keepPin = !!editingId && editingAuthMode === "pin";
          if (!keepPin && !authPin.value) fail("auth-pin", "请设置 6–8 位访问码", authPin);
          else if (authPin.value && !/^[0-9]{6,8}$/.test(authPin.value)) fail("auth-pin", "访问码需为 6–8 位数字", authPin);
        }
        return first;
      };

      const save = async () => {
        const invalid = validateForm();
        if (invalid) {
          setMsg("请先修正标出的字段", "err");
          invalid.focus();
          return;
        }
        const targetPayload: { targetKind: "device" | "ip"; targetNodeId?: string; targetIp?: string } = targetMode === "ip"
          ? { targetKind: "ip", targetIp: targetIP.value.trim() }
          : { targetKind: "device", targetNodeId: target.value };
        const routeName = nameTouched ? nameInput.value.trim() : "";
        const authPayload = {
          authMode: currentAuthMode(), authUser: authUser.value.trim(), authPassword: authPass.value,
          authPin: authPin.value,
          allowIps: allowIps.value.split(/[\n,]+/).map((v) => v.trim()).filter(Boolean),
          allowMethods: allowMethods.value.split(/[, ]+/).map((v) => v.trim().toUpperCase()).filter(Boolean),
          denyPaths: denyPaths.value.split(/[,\n]+/).map((v) => v.trim()).filter(Boolean),
          allowedUsers: allowedUsers.value.split(/[,\n]+/).map((v) => v.trim()).filter(Boolean),
          allowedGroups: allowedGroups.value.split(/[,\n]+/).map((v) => v.trim()).filter(Boolean),
        };
        const editing = !!editingId;
        saveBtn.disabled = true;
        saveBtn.textContent = editing ? "保存中…" : "添加中…";
        setMsg("");
        try {
          if (editing) {
            await backend.updateIngress!({
              nid, routeId: editingId, ...targetPayload, name: routeName || nameInput.value.trim(),
              domain: domain.value.trim(), scheme: scheme.value, port: Number(port.value),
              ...authPayload,
            });
          } else {
            await backend.createIngress!({
              nid, ...targetPayload, name: routeName,
              domain: domain.value.trim(), scheme: scheme.value, port: Number(port.value),
              ...authPayload,
            });
          }
          await refreshIngressInfo(true);
          await refreshPeerSubnets(true);
          await refreshOwnerInfo(true);
          renderNetworkDetail();
          routes = await backend.ingressRoutes!(nid, true);
          ingressInfo[nid] = routes;
          listEl.innerHTML = renderIngressList();
          tabCount.textContent = String(routes.length);
          toast(editing ? "公网访问已更新" : "已添加公网访问");
          resetForm();
          setConfigTab("list");
        } catch (err) {
          setMsg(String(err).replace(/^Error:\s*/, ""), "err");
        } finally {
          saveBtn.disabled = false;
          if (!editingId) saveBtn.textContent = "添加映射";
          else saveBtn.textContent = "保存修改";
        }
      };
      form.addEventListener("submit", (e) => { e.preventDefault(); void save(); });
      saveBtn.addEventListener("click", () => void save());

      root.addEventListener("click", async (e) => {
        const targetEl = e.target as HTMLElement;
        if (targetEl.closest<HTMLButtonElement>("[data-ingress-new]")) {
          resetForm();
          setConfigTab("form");
          domain.focus();
          return;
        }
        const editBtn = targetEl.closest<HTMLButtonElement>("[data-ingress-edit]");
        if (editBtn) {
          const route = routes.find((r) => r.id === editBtn.dataset.ingressEdit);
          if (route) loadForEdit(route);
          return;
        }
        const delBtn = targetEl.closest<HTMLButtonElement>("[data-ingress-delete]");
        if (!delBtn) return;
        const id = delBtn.dataset.ingressDelete || "";
        if (!id || !(await confirmDialog("删除映射", "确认删除这条公网访问映射？", true))) return;
        delBtn.disabled = true;
        try {
          await backend.deleteIngress!({ nid, routeId: id });
          toast("已删除");
          await refreshIngressInfo(true);
          // The server revokes the target device's ingress consent when its
          // last mapping is gone; refresh snapshots so hidden switches update.
          await refreshPeerSubnets(true);
          await refreshOwnerInfo(true);
          renderNetworkDetail();
          routes = await backend.ingressRoutes!(nid, true);
          ingressInfo[nid] = routes;
          listEl.innerHTML = renderIngressList();
          tabCount.textContent = String(routes.length);
          if (editingId === id) resetForm();
        } catch (err) {
          toast(String(err), "err");
          delBtn.disabled = false;
        }
      });
      root.addEventListener("change", async (e) => {
        const input = e.target as HTMLInputElement;
        if (!input.matches("[data-ingress-enabled]")) return;
        const id = input.dataset.ingressEnabled || "";
        const route = routes.find((r) => r.id === id);
        if (!route) return;
        const want = input.checked;
        input.disabled = true;
        try {
          await backend.updateIngress!({ nid, routeId: id, enabled: want });
          route.enabled = want;
          toast(want ? "映射已启用" : "映射已停用");
          await refreshIngressInfo(true);
          renderNetworkDetail();
          routes = await backend.ingressRoutes!(nid, true);
          ingressInfo[nid] = routes;
          listEl.innerHTML = renderIngressList();
          tabCount.textContent = String(routes.length);
        } catch (err) {
          input.checked = !want;
          input.disabled = false;
          toast(String(err), "err");
        }
      });
      updatePublicPreview();
      updateUpstreamPreview();
      syncTargetMode();
      syncAuthFields();
      updateAdvanced();
    },
  });
}
function sanitizeServiceLabel(raw: string): string {
  return raw.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 63).replace(/-+$/g, "");
}

async function ensureSnetForServices(nid: string): Promise<boolean> {
  const net = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (!net) return false;
  if (isDnsReadyForServices(net, peerDetails[nid])) return true;
  const ok = await confirmDialog("开启 .snet 域名", "快捷服务需要 .snet 域名解析，是否开启中继 HUB 与 .snet 域名？");
  if (!ok) return false;
  try {
    await backend.updateSettings({ nid, name: "", subnet: "", approvalRequired: null, dnsEnabled: true });
    // The server may take a moment to publish the generated .snet label and
    // Hub DNS address. Poll briefly so the first click can continue straight
    // into the services form instead of asking the user to click again.
    for (let i = 0; i < 6; i++) {
      await refresh();
      await refreshOwnerInfo(true).catch(() => {});
      const updated = (status?.networks ?? []).find((n) => n.networkId === nid);
      try {
        const p = await backend.peers(nid);
        peerDetails[nid] = p;
        if (updated && isDnsReadyForServices(updated, p)) return true;
      } catch {
        // Keep polling; the daemon may still be applying the new settings.
      }
      await sleep(300);
    }
    toast("已保存，但 .snet 域名尚未生效，请稍后重试", "err");
    return false;
  } catch (e) {
    toast(`开启 .snet 域名失败: ${String(e).replace(/^Error:\s*/, "")}`, "err");
    return false;
  }
}

function serviceTargetNodes(nid: string): NetNode[] {
  const r = peerDetails[nid];
  const hubId = String(ownerInfo[nid]?.hubNodeId || "");
  const seen = new Set<string>();
  const out: NetNode[] = [];
  const add = (nd: Partial<NetNode> | undefined, isSelf = false) => {
    const id = String(nd?.id || "").trim();
    const ip = String(nd?.ip || "").trim();
    if (!id || !ip || nd?.isHub || (hubId && id === hubId) || seen.has(id)) return;
    seen.add(id);
    const copy = { ...(nd as NetNode) };
    if (isSelf) copy.deviceName = selfAwareDeviceName(copy, true) || copy.deviceName;
    out.push(copy);
  };
  if (r?.self) add(r.self, true);
  for (const nd of r?.peers ?? []) add(nd);
  for (const nd of ownerInfo[nid]?.nodes ?? []) add(nd as NetNode);
  return out;
}

function serviceTargetDisplay(nid: string, svc: NetworkService, nodes: NetNode[], selfId: string): string {
  if (!svc.targetNodeId) return svc.targetIp || "-";
  const node = nodes.find((nd) => nd.id === svc.targetNodeId);
  if (!node) return `设备已移除${svc.targetIp ? ` · ${svc.targetIp}` : ""}`;
  const name = selfAwareDeviceName(node, !!selfId && node.id === selfId) || displayDeviceID(node.deviceId) || node.id;
  return `${name} · ${svc.targetIp || node.ip}`;
}

function openServicesFlow(nid: string) {
  if (!backend.services || !backend.setServices) {
    toast("当前版本不支持快捷服务，请更新客户端", "err");
    return;
  }
  openServicesModal(nid);
}

function openServicesModal(nid: string) {
  const net = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (!net) return;
  const dnsReady = isDnsReadyForServices(net, peerDetails[nid]);
  const dnsUnreachable = !!net.dnsDomain && net.dnsReachable === false;
  const peerSelfId = String(peerDetails[nid]?.self?.id || "");
  const targetNodes = serviceTargetNodes(nid);
  const targetOpts = targetNodes.map((nd) => {
    const name = selfAwareDeviceName(nd, !!peerSelfId && nd.id === peerSelfId) || displayDeviceID(nd.deviceId) || nd.id;
    return `<option value="${esc(nd.id)}">${esc(name)} · ${esc(nd.ip)}</option>`;
  }).join("");
  let domain = networkDnsDomain(net, peerDetails[nid]) || (ownerInfo[nid]?.dnsLabel ? `${ownerInfo[nid]!.dnsLabel}.snet` : "");
  let suffix = domain || "snet";
  const warning = dnsUnreachable
    ? `<div class="service-warning" role="note">
      <div><b>域名解析暂不可用</b><br />中继 HUB DNS 不可达${net.dnsError ? `：${esc(net.dnsError)}` : ""}。*.${esc(net.dnsDomain || "snet")} 暂时无法解析，已保存的快捷服务可以先用目标 IP 访问；DNS 恢复后会自动生效。</div>
    </div>`
    : dnsReady ? "" : `<div class="service-warning" role="note">
      <div><b>快捷服务暂不可用</b><br />当前中继 HUB 或 .snet 域名未开启。你可以先保存配置，开启后会自动生效。</div>
      <button type="button" class="btn ghost sm" id="svc-enable-snet">开启</button>
    </div>`;
  let draft: NetworkService[] = (servicesInfo[nid] ?? []).map((s) => ({ ...s }));
  let editingLabel = "";
  const body = `${warning}<div class="config-tabs-wrap">
      <nav class="config-tabs" role="tablist" aria-label="快捷服务配置">
        <button type="button" class="config-tab active" role="tab" aria-selected="true" data-config-tab="form">配置服务</button>
        <button type="button" class="config-tab" role="tab" aria-selected="false" data-config-tab="list">已配置服务 <span class="config-tab-count" id="svc-tab-count">${draft.length}</span></button>
      </nav>
      <div class="config-tab-panel" data-config-panel="form" role="tabpanel">
    <div class="settings-card">
      <div class="settings-editor">
        <div class="services-form-grid">
          <div class="form-field">
            <label for="svc-name">服务名称</label>
            <input id="svc-name" class="form-control" type="text" maxlength="64" placeholder="例如 NAS 管理" autocomplete="off" />
          </div>
          <div class="form-field">
            <label for="svc-label">子域名</label>
            <div class="snet-domain-input">
              <input id="svc-label" class="form-control" type="text" maxlength="63" placeholder="例如 nas" autocomplete="off" spellcheck="false" />
              <span>.${esc(suffix)}</span>
            </div>
          </div>
          <div class="form-field svc-target-field">
            <label for="svc-target">目标设备或IP</label>
            <select id="svc-target" class="form-control">
              <option value="">手动输入 IP</option>
              ${targetOpts}
            </select>
            <input id="svc-ip" class="form-control" type="text" placeholder="例如 10.7.8.111" autocomplete="off" spellcheck="false" />
          </div>
          <div class="form-field">
            <label for="svc-scheme">协议</label>
            <select id="svc-scheme" class="form-control"><option value="http">HTTP</option><option value="https">HTTPS</option></select>
          </div>
          <div class="form-field">
            <label for="svc-port">端口</label>
            <input id="svc-port" class="form-control" type="number" min="1" max="65535" placeholder="留空默认 80/443" />
          </div>
        </div>
        <p class="hint">目标设备或 IP 必须在本网络虚拟网段或已配置的目标路由内；选择设备时会跟随设备当前虚拟 IP；路由未生效时服务会标记为“不可用”。</p>
        <p class="hint" id="svc-preview">填写子域名后显示访问地址</p>
        <div class="settings-actions"><button type="button" class="btn sm" id="svc-add">添加到列表</button><span class="msg" id="svc-msg" style="margin:0"></span></div>
      </div>
    </div>
      </div>
      <div class="config-tab-panel" data-config-panel="list" role="tabpanel" hidden>
    <div class="settings-card">
      <div class="settings-group-head" style="padding:12px 16px 6px"><h3>已配置</h3><span class="hint" id="svc-count"></span></div>
      <div id="svc-list"></div>
    </div>
      </div>
    </div>`;
  openModal({
    title: "快捷服务",
    wide: true,
    body,
    footer: `<button data-close class="btn ghost">关闭</button><button id="svc-save" class="btn">保存</button>`,
    onBody: (root) => {
      const setConfigTab = initConfigTabs(root);
      const tabCountEl = root.querySelector<HTMLElement>("#svc-tab-count");
      const nameEl = root.querySelector<HTMLInputElement>("#svc-name")!;
      const labelEl = root.querySelector<HTMLInputElement>("#svc-label")!;
      const targetSelect = root.querySelector<HTMLSelectElement>("#svc-target")!;
      const ipEl = root.querySelector<HTMLInputElement>("#svc-ip")!;
      const portEl = root.querySelector<HTMLInputElement>("#svc-port")!;
      const schemeEl = root.querySelector<HTMLSelectElement>("#svc-scheme")!;
      const previewEl = root.querySelector<HTMLElement>("#svc-preview")!;
      const msgEl = root.querySelector<HTMLElement>("#svc-msg")!;
      const countEl = root.querySelector<HTMLElement>("#svc-count")!;
      const listEl = root.querySelector<HTMLElement>("#svc-list")!;
      const addBtn = root.querySelector<HTMLButtonElement>("#svc-add")!;
      const saveBtn = root.querySelector<HTMLButtonElement>("#svc-save")!;
      const currentNet = () => (status?.networks ?? []).find((n) => n.networkId === nid) || net;
      const syncTargetInput = () => {
        const manual = !targetSelect.value;
        ipEl.hidden = !manual;
        ipEl.style.display = manual ? "" : "none";
      };
      let labelTouched = false;

      const updatePreview = () => {
        const label = sanitizeServiceLabel(labelEl.value);
        const scheme = schemeEl.value === "https" ? "https" : "http";
        const port = Number(portEl.value) || 0;
        const defaultPort = scheme === "https" ? 443 : 80;
        const host = label ? `${label}.${suffix}` : `*.${suffix}`;
        previewEl.textContent = label
          ? `访问地址：${scheme}://${host}${port > 0 && port !== defaultPort ? `:${port}` : ""}`
          : `填写子域名后显示访问地址（后缀 .${suffix}）`;
        addBtn.textContent = editingLabel ? "更新到列表" : "添加到列表";
      };

      const renderList = () => {
        countEl.textContent = `${draft.length} 个`;
        if (tabCountEl) tabCountEl.textContent = String(draft.length);
        listEl.innerHTML = draft.length ? draft.map((svc) => {
          const url = serviceUrl(currentNet(), svc, peerDetails[nid]) || `${svc.label}.${domain}`;
          const port = svc.port ? `:${svc.port}` : "";
          const targetLabel = serviceTargetDisplay(nid, svc, targetNodes, peerSelfId);
          return `<div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">${esc(svc.name)} <span class="hint">${esc(svc.label)}.${esc(domain)}</span></div>
              <div class="settings-row-desc">${esc(targetLabel)}${esc(port)} · ${svc.scheme === "https" ? "HTTPS" : "HTTP"} · ${esc(url)}</div>
            </div>
            <div class="settings-row-actions">
              <button type="button" class="btn ghost sm icon-btn" data-svc-edit="${esc(svc.label)}" title="编辑" aria-label="编辑">${ICON_EDIT}</button>
              <button type="button" class="btn danger ghost sm icon-btn" data-svc-delete="${esc(svc.label)}" title="删除" aria-label="删除">${ICON_DELETE}</button>
            </div>
          </div>`;
        }).join("") : '<div class="settings-row"><div class="settings-row-main"><div class="settings-row-desc">暂无快捷服务</div></div></div>';
      };

      nameEl.addEventListener("input", () => {
        if (!labelTouched) {
          labelEl.value = sanitizeServiceLabel(nameEl.value);
          updatePreview();
        }
      });
      labelEl.addEventListener("input", () => { labelTouched = true; updatePreview(); });
      portEl.addEventListener("input", updatePreview);
      schemeEl.addEventListener("change", updatePreview);
      targetSelect.addEventListener("change", () => {
        syncTargetInput();
        if (!targetSelect.value) ipEl.focus();
      });

      listEl.addEventListener("click", (e) => {
        const t = e.target as HTMLElement;
        const editBtn = t.closest<HTMLButtonElement>("[data-svc-edit]");
        if (editBtn) {
          const svc = draft.find((s) => s.label === editBtn.dataset.svcEdit);
          if (!svc) return;
          nameEl.value = svc.name;
          labelEl.value = svc.label;
          if (svc.targetNodeId && !targetNodes.some((nd) => nd.id === svc.targetNodeId) && !targetSelect.querySelector(`option[value="${CSS.escape(svc.targetNodeId)}"]`)) {
            const opt = document.createElement("option");
            opt.value = svc.targetNodeId;
            opt.textContent = `已移除设备 · ${svc.targetIp || svc.targetNodeId}`;
            targetSelect.appendChild(opt);
          }
          targetSelect.value = svc.targetNodeId || "";
          ipEl.value = svc.targetIp;
          syncTargetInput();
          portEl.value = svc.port ? String(svc.port) : "";
          schemeEl.value = svc.scheme === "https" ? "https" : "http";
          editingLabel = svc.label;
          labelTouched = true;
          msgEl.textContent = "";
          updatePreview();
          setConfigTab("form");
          nameEl.focus();
          return;
        }
        const delBtn = t.closest<HTMLButtonElement>("[data-svc-delete]");
        if (delBtn) {
          const label = delBtn.dataset.svcDelete || "";
          draft = draft.filter((s) => s.label !== label);
          if (editingLabel === label) editingLabel = "";
          renderList();
          updatePreview();
        }
      });

      addBtn.addEventListener("click", () => {
        const name = nameEl.value.trim();
        const label = sanitizeServiceLabel(labelEl.value);
        const targetNodeId = targetSelect.value;
        const selectedNode = targetNodeId ? targetNodes.find((nd) => nd.id === targetNodeId) : undefined;
        const targetIp = targetNodeId ? String(selectedNode?.ip || "").trim() : ipEl.value.trim();
        const portRaw = portEl.value.trim();
        const port = portRaw ? Number(portRaw) : 0;
        const scheme = schemeEl.value === "https" ? "https" : "http";
        msgEl.className = "msg";
        if (!name) { msgEl.textContent = "请输入服务名称"; return; }
        if (!label) { msgEl.textContent = "请输入子域名"; return; }
        if (targetNodeId) {
          if (!selectedNode || ipv4ToInt(targetIp) === null) { msgEl.textContent = "请选择目标设备"; return; }
        } else if (ipv4ToInt(targetIp) === null) {
          msgEl.textContent = "请输入有效的 IPv4 地址";
          return;
        }
        if (portRaw && (!Number.isInteger(port) || port < 1 || port > 65535)) { msgEl.textContent = "端口必须在 1-65535 之间，或留空"; return; }
        if (["hub","localhost","www","api","dns","gateway","mail","snet"].includes(label)) { msgEl.textContent = `子域名 ${label} 为保留名称`; return; }
        const idx = editingLabel ? draft.findIndex((s) => s.label === editingLabel) : -1;
        if (draft.some((s, i) => i !== idx && s.label === label)) { msgEl.textContent = `子域名 ${label} 已存在`; return; }
        const svc: NetworkService = { name, label, targetIp, port: port || 0, scheme };
        if (targetNodeId) svc.targetNodeId = targetNodeId;
        if (idx >= 0) draft[idx] = svc; else draft.push(svc);
        editingLabel = "";
        nameEl.value = ""; labelEl.value = ""; ipEl.value = ""; portEl.value = "";
        targetSelect.value = "";
        syncTargetInput();
        labelTouched = false;
        msgEl.textContent = "";
        renderList();
        updatePreview();
        setConfigTab("list");
      });

      saveBtn.addEventListener("click", async () => {
        msgEl.className = "msg";
        if (nameEl.value.trim() || ipEl.value.trim() || targetSelect.value) {
          msgEl.textContent = "表单中还有未添加的内容，请先点击“添加到列表”";
          return;
        }
        saveBtn.disabled = true;
        msgEl.textContent = "保存中…";
        try {
          const saved = await backend.setServices!({ nid, services: draft });
          servicesInfo[nid] = saved || [];
          closeModal();
          toast("快捷服务已保存，DNS 生效约需 30 秒", "ok");
          renderNetworkDetail();
          void refreshServicesInfo(true).then(() => {
            renderNetworkDetail();
            if (detailNid === nid) scheduleServiceProbe(nid, true);
          }).catch(() => {});
        } catch (e) {
          msgEl.className = "msg err";
          msgEl.textContent = `保存失败: ${String(e).replace(/^Error:\s*/, "")}`;
          saveBtn.disabled = false;
        }
      });

      const warningEl = root.querySelector<HTMLElement>(".service-warning");
      root.querySelector<HTMLButtonElement>("#svc-enable-snet")?.addEventListener("click", async (e) => {
        const btn = e.currentTarget as HTMLButtonElement;
        btn.disabled = true;
        if (await ensureSnetForServices(nid)) {
          const updated = currentNet();
          domain = networkDnsDomain(updated, peerDetails[nid]) || (ownerInfo[nid]?.dnsLabel ? `${ownerInfo[nid]!.dnsLabel}.snet` : "");
          suffix = domain || "snet";
          const suffixEl = root.querySelector<HTMLElement>(".snet-domain-input > span");
          if (suffixEl) suffixEl.textContent = `.${suffix}`;
          warningEl?.remove();
          toast("中继HUB与 .snet 域名已开启", "ok");
          renderList();
          updatePreview();
        } else {
          btn.disabled = false;
        }
      });

      syncTargetInput();
      renderList();
      updatePreview();
    },
  });
}

/* ── Create modal ─────────────────────────────────────────────── */
function suggestedCreateSubnet(): string {
  const used = new Set(
    (status?.networks ?? [])
      .map((n) => String(n.subnet || "").trim())
      .filter(Boolean),
  );
  for (let i = 0; i < 255; i++) {
    const cidr = `10.88.${i}.0/24`;
    if (!used.has(cidr)) return cidr;
  }
  return "10.88.0.0/24";
}

function promptCreateCode(server: string, opts: { title?: string; confirmText?: string; hint?: string; errorText?: string } = {}): Promise<string | null> {
  const title = opts.title || "输入创建验证码";
  const confirmText = opts.confirmText || "验证并创建";
  const hint = opts.hint || "验证码由协调服务器管理员提供。";
  return new Promise((resolve) => {
    const backdrop = document.createElement("div");
    backdrop.className = "modal-backdrop";
    backdrop.style.zIndex = "120";
    backdrop.innerHTML = `
      <div class="modal" role="dialog" aria-modal="true" aria-labelledby="m-code-title">
        <div class="modal-head">
          <h3 id="m-code-title">${esc(title)}</h3>
          <button type="button" class="btn icon" data-code-cancel title="关闭">✕</button>
        </div>
        <div class="modal-body">
          <p class="hint">服务器 <code>${esc(server)}</code> ${esc(hint)}</p>
          <div class="form-field">
            <label for="m-code-prompt">创建验证码</label>
            <input id="m-code-prompt" class="form-control" type="text" autocomplete="off" spellcheck="false" />
          </div>
          <p class="msg" id="m-code-error">${esc(opts.errorText || "")}</p>
        </div>
        <div class="modal-foot">
          <button type="button" class="btn ghost" data-code-cancel>取消</button>
          <button type="button" class="btn" id="m-code-confirm">${esc(confirmText)}</button>
        </div>
      </div>`;
    let settled = false;
    let unregisterDismiss = () => {};
    const done = (value: string | null) => {
      if (settled) return;
      settled = true;
      unregisterDismiss();
      backdrop.remove();
      resolve(value);
    };
    unregisterDismiss = registerDismissHandler(() => done(null));
    const input = backdrop.querySelector<HTMLInputElement>("#m-code-prompt")!;
    const error = backdrop.querySelector<HTMLElement>("#m-code-error")!;
    const submit = () => {
      const code = input.value.trim();
      if (!code) {
        error.textContent = "请输入创建验证码";
        input.focus();
        return;
      }
      done(code);
    };
    backdrop.querySelectorAll("[data-code-cancel]").forEach((btn) => {
      btn.addEventListener("click", () => done(null));
    });
    backdrop.addEventListener("click", (e) => {
      if (e.target === backdrop) done(null);
    });
    backdrop.querySelector<HTMLButtonElement>("#m-code-confirm")!.addEventListener("click", submit);
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        submit();
      } else if (e.key === "Escape") {
        e.preventDefault();
        done(null);
      }
    });
    document.body.appendChild(backdrop);
    setTimeout(() => input.focus(), 30);
  });
}

function openCreateModal() {
  const s = loadSettings();
  const defaultServer = String(status?.defaultServer || "").trim();
  openModal({
    title: "创建网络",
    body: `<div class="network-form">
      <div class="form-field">
        <label for="m-name">网络名称</label>
        <input id="m-name" class="form-control" type="text" placeholder="例如：家庭网络" maxlength="64" autofocus />
      </div>
      <div class="form-field">
        <label>虚拟网段</label>
        ${subnetWidgetHTML({ id: "m-subnet", value: suggestedCreateSubnet(), placeholder: "如 10.88.1.0/24", emptyHint: "", chips: false })}
      </div>
      <details class="form-advanced">
        <summary>高级配置</summary>
        <div class="form-field">
          <div class="form-label-row">
            <label for="m-server">协调服务器</label>
            <a class="settings-link" href="https://github.com/S-shidi/Snet/blob/master/docs/server-deployment.md" target="_blank" rel="noopener noreferrer">如何创建协调服务器？</a>
          </div>
          <input id="m-server" class="form-control" type="url" value="${esc(defaultServer)}" placeholder="例如 https://snet.example.com:8090" autocomplete="off" />
          <p class="hint" id="m-policy-note"></p>
        </div>
        <div class="form-toggle-row">
          <div><div class="form-toggle-desc">成员加入需审批</div></div>
          <label class="switch"><input id="m-approval" type="checkbox" /><span class="slider"></span></label>
        </div>
      </details>
      <p class="msg" id="m-result"></p>
    </div>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="m-submit" class="btn">创建网络</button>`,
    onBody: (body) => {
      const submit = body.querySelector<HTMLButtonElement>("#m-submit")!;
      const result = body.querySelector<HTMLElement>("#m-result")!;
      const nameInput = body.querySelector<HTMLInputElement>("#m-name")!;
      const serverInput = body.querySelector<HTMLInputElement>("#m-server");
      const policyNote = body.querySelector<HTMLElement>("#m-policy-note");
      const subnetWidget = subnetWidgetInit(body.querySelector<HTMLElement>(".subnet-wrap")!);
      let policy: NetworkCreationPolicy | null = null;
      let policyServer = "";
      let policySeq = 0;
      let policyTimer: ReturnType<typeof setTimeout> | null = null;

      const setPolicyNote = (text: string, kind: "hint" | "warn" | "error" = "hint") => {
        if (!policyNote) return;
        policyNote.textContent = text;
        policyNote.className = kind === "error" ? "msg err" : kind === "warn" ? "msg warn" : "hint";
      };
      const applyPolicy = () => {
        if (!policy) return;
        if (policy.mode === "disabled") {
          setPolicyNote("该服务器未开放创建网络，请联系管理员获取邀请链接。", "error");
          submit.disabled = true;
          return;
        }
        submit.disabled = false;
        if (policy.mode === "code") {
          setPolicyNote(policy.savedCode ? "该服务器要求验证码，已记住验证码，创建时自动使用。" : "该服务器要求验证码，点击创建后会弹出输入框。", "warn");
        } else {
          setPolicyNote("");
        }
      };

      const refreshPolicy = async () => {
        const server = serverInput?.value.trim() || "";
        if (!server) {
          policy = null;
          policyServer = "";
          setPolicyNote("请填写协调服务器地址");
          submit.disabled = false;
          return;
        }
        const seq = ++policySeq;
        try {
          const next = await backend.createPolicy({ server });
          if (seq !== policySeq) return;
          policy = next;
          policyServer = server;
          applyPolicy();
        } catch (err) {
          if (seq !== policySeq) return;
          policy = null;
          policyServer = "";
          setPolicyNote("无法读取服务器创建策略，仍可尝试创建。", "error");
          submit.disabled = false;
        }
      };

      serverInput?.addEventListener("input", () => {
        if (policyTimer) clearTimeout(policyTimer);
        policyTimer = setTimeout(() => void refreshPolicy(), 400);
      });

      nameInput.focus();
      if (defaultServer) void refreshPolicy();
      else setPolicyNote("请填写协调服务器地址");
      submit.addEventListener("click", async () => {
        submit.disabled = true;
        submit.innerHTML = `${SPIN} 创建中…`;
        result.className = "msg";
        result.textContent = "";
        try {
          const name = (body.querySelector("#m-name") as HTMLInputElement).value.trim();
          const chk = subnetWidget.check();
          if (!chk.ok) throw new Error(`网段无效：${chk.error}`);
          const subnet = chk.value;
          const server = serverInput?.value.trim() || "";
          if (!name) throw new Error("请输入网络名称");
          if (!server) throw new Error("请填写协调服务器地址，或先在设置中配置默认协调服务器");
          if (policyServer !== server || !policy) await refreshPolicy();
          if (policy?.mode === "disabled") throw new Error("该服务器未开放创建网络，请联系管理员获取邀请链接");
          let createCode = "";
          if (policy?.mode === "code" && !policy.savedCode) {
            const entered = await promptCreateCode(server);
            if (entered === null) {
              submit.disabled = false;
              submit.innerHTML = "创建网络";
              return;
            }
            createCode = entered;
          }
          if (!(await confirmAndroidSingleNetwork("创建新网络"))) {
            submit.disabled = false;
            submit.innerHTML = "创建网络";
            return;
          }
          const approvalRequired = (body.querySelector("#m-approval") as HTMLInputElement)?.checked ?? false;
          const r: CreateResp = await backend.create({ server, port: s.wgport, name, subnet, approvalRequired, createCode });
          const modalEl = body;
          const mBody = modalEl.querySelector<HTMLElement>(".modal-body")!;
          const mFoot = modalEl.querySelector<HTMLElement>(".modal-foot")!;
          mBody.innerHTML = `
            <div class="create-ok">
              <div class="create-ok-main">
                <div class="create-ok-head"><span class="create-ok-icon">✓</span><div><b>网络创建成功</b><p>把邀请链接发给其他设备，扫码或粘贴即可加入。</p></div></div>
                <div class="invite-link-box">
                  <span class="invite-link-label">邀请链接</span>
                  <code class="invite-link">${esc(r.link)}</code>
                </div>
                <p class="hint">链接长期有效，建议只分享给信任的设备。</p>
              </div>
              <div class="create-ok-qr">
                <div class="qr" id="qr"></div>
                <p class="hint">扫码加入</p>
              </div>
            </div>`;
          renderQR(mBody.querySelector<HTMLElement>("#qr")!, r.link);
          detailNid = r.networkId;
          mFoot.innerHTML = `<button id="m-copy" class="btn">复制邀请链接</button><button id="m-close" class="btn ghost">关闭</button>`;
          mFoot.querySelector<HTMLButtonElement>("#m-copy")!.addEventListener("click", async (e) => {
            await copyText(r.link, e.currentTarget as HTMLButtonElement);
          });
          mFoot.querySelector<HTMLButtonElement>("#m-close")!.addEventListener("click", closeModal);
          await refresh();
        } catch (e) {
          result.className = "msg";
          result.textContent = `创建失败: ${e}`;
          submit.disabled = false;
          submit.innerHTML = "创建网络";
          void refreshPolicy();
        }
      });
    },
  });
}

/* ── Join modal ───────────────────────────────────────────────── */
function joinErrorMessage(err: unknown, server = ""): string {
  const msg = String(err || "").trim();
  const status = msg.match(/\b(404|401|403|409|429)\b/);
  if (status) {
    switch (status[1]) {
      case "404": return "网络不存在或已被删除";
      case "401":
      case "403": return "配对码不正确或已过期";
      case "409": return "该设备已在网络内，请勿重复加入";
      case "429": return "请求太频繁，请稍后再试";
    }
  }
  if (/\b502\b/.test(msg) || /snetd unavailable|bad gateway/i.test(msg)) {
    return "本地后台服务暂时不可用，请稍后重试";
  }
  if (/timeout|deadline|unreachable|connection refused|network is unreachable|i\/o timeout/i.test(msg)) {
    return `服务端 ${server || "SnetServ"} 不可达，请检查网络或服务器状态`;
  }
  return msg || "加入失败，请稍后重试";
}

function openJoinModal(initialLink = "", autoJoin = false) {
  const s = loadSettings();
  openModal({
    title: "加入网络",
    body: `<div class="join-compact">
      <label class="join-field-label" for="m-link">邀请链接</label>
      <div class="join-link-box">
        <input class="join-link-input" id="m-link" type="text" spellcheck="false" autocomplete="off"
               placeholder="粘贴 snet:// 邀请链接..." />
        ${backend.scanQR ? '<button id="m-scan" class="btn ghost" type="button" title="扫描二维码加入">扫码</button>' : ""}
      </div>
      <p class="hint join-tip">向网络创建者索取邀请链接，粘贴后点击「加入」。</p>
      <p class="msg" id="m-result"></p>
    </div>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="m-submit" class="btn join-submit">加入</button>`,
    onBody: (body) => {
      const submit = body.querySelector<HTMLButtonElement>("#m-submit")!;
      const result = body.querySelector<HTMLElement>("#m-result")!;
      const linkInput = body.querySelector<HTMLInputElement>("#m-link")!;
      const scanBtn = body.querySelector<HTMLButtonElement>("#m-scan");

      // The join button only makes sense with a link in the field.
      const syncSubmit = () => { submit.disabled = !linkInput.value.trim(); };
      linkInput.addEventListener("input", syncSubmit);
      if (initialLink) linkInput.value = initialLink;
      syncSubmit();

      // People copy the invite link right before pasting it, so offer the
      // clipboard content once the field gets the focus.
      let pasteTried = false;
      linkInput.addEventListener("focus", async () => {
        if (pasteTried || linkInput.value.trim()) return;
        pasteTried = true;
        try {
          if (!navigator.clipboard?.readText) return;
          const text = (await navigator.clipboard.readText()).trim();
          if (!text || !/^snet:\/\//i.test(text)) return;
          linkInput.value = text;
          syncSubmit();
          toast("已粘贴剪贴板中的邀请链接");
        } catch { /* clipboard read not permitted */ }
      });

      scanBtn?.addEventListener("click", async () => {
        if (!backend.scanQR) return;
        scanBtn.disabled = true;
        scanBtn.textContent = "扫描中…";
        try {
          const text = (await backend.scanQR()).trim();
          if (!/^snet:\/\/join\?/i.test(text)) {
            toast("不是有效的加入邀请链接", "err");
            return;
          }
          linkInput.value = text;
          syncSubmit();
          toast("已读取邀请链接，正在加入…");
          // Scanning is the confirmation: join immediately instead of making
          // the user tap the join button again.
          submit.click();
        } catch (e) {
          toast(String(e), "err");
        } finally {
          scanBtn.disabled = false;
          scanBtn.textContent = "扫码";
        }
      });

      submit.addEventListener("click", async () => {
        submit.disabled = true;
        submit.innerHTML = `${SPIN} 加入中…`;
        result.className = "msg";
        result.textContent = "";
        try {
          const link = linkInput.value.trim();
          if (!link) throw new Error("请粘贴邀请链接");
          let inviteNID = "";
          try { inviteNID = new URL(link).searchParams.get("nid") || ""; } catch { /* backend validates */ }
          if (inviteNID && (status?.networks ?? []).some((n) => n.networkId === inviteNID && n.serverState !== "gone")) {
            throw new Error("该设备已加入此网络，请勿重复加入");
          }
          if (inviteNID && (status?.pendingJoins ?? []).some((p) => p.networkId === inviteNID && p.status !== "denied")) {
            throw new Error("已向该网络发起申请，请勿重复请求！");
          }
          if (!(await confirmAndroidSingleNetwork("加入新网络"))) {
            submit.disabled = false;
            submit.innerHTML = "加入";
            return;
          }
          const r: JoinResp = await backend.join({ port: s.wgport, link });
          result.className = "msg ok";
          if (r.status === "pending") {
            result.innerHTML = `<p>已提交加入请求，等待网络创建者批准。</p><p class="hint">批准后本机会自动加入并连接；也可在上方「待批准 · 加入请求」卡片中取消。</p>`;
          } else {
            result.textContent = `已加入，分配的地址为 ${r.ip ?? "-"}`;
            if (r.networkId) detailNid = r.networkId;
          }
          if (r.status === "pending" && r.pendingId) {
            detailPendingId = r.pendingId;
            detailNid = null;
            toast("加入请求已提交，等待网络创建者批准");
          }
          await refresh();
          closeModal();
        } catch (e) {
          result.className = "msg";
          result.textContent = joinErrorMessage(e);
          submit.innerHTML = "加入";
          syncSubmit();
        }
      });
      if (initialLink && autoJoin) {
        window.setTimeout(() => {
          if (submit.isConnected && !submit.disabled) submit.click();
        }, 150);
      }
    },
  });
}

let pendingInviteDeepLink = "";

function openInviteDeepLink(link: unknown): boolean {
  const value = String(link || "").trim();
  if (!/^snet:\/\/join\?/i.test(value)) return false;
  if (!appReady) {
    pendingInviteDeepLink = value;
    return true;
  }
  openJoinModal(value, true);
  return true;
}

function flushPendingInviteDeepLink(): void {
  if (!pendingInviteDeepLink || !appReady) return;
  const link = pendingInviteDeepLink;
  pendingInviteDeepLink = "";
  openJoinModal(link, true);
}

/* ── App settings modal ───────────────────────────────────────── */
function natErrorLabel(raw: string): string {
  const msg = String(raw || "");
  if (msg.includes("no upnp igd service discovered") && (msg.includes("nat-pmp") || msg.includes("pcp"))) {
    return "路由器未启用 UPnP / NAT-PMP / PCP，自动端口映射不可用";
  }
  return msg;
}

function natViaLabel(via: string): string {
  if (via === "upnp") return "UPnP";
  if (via === "natpmp") return "NAT-PMP";
  if (via === "pcp") return "PCP";
  return via;
}

function openChangePasswordModal() {
  if (!isDockerOrWebClient() || !backend.changePassword) return;
  openModal({
    title: "修改登录密码",
    body: `<div class="form-stack">
      <div class="form-field"><label for="pw-current">当前密码</label><input id="pw-current" type="password" class="form-control" autocomplete="current-password" /></div>
      <div class="form-field"><label for="pw-new">新密码</label><input id="pw-new" type="password" class="form-control" autocomplete="new-password" /></div>
      <div class="form-field"><label for="pw-confirm">确认新密码</label><input id="pw-confirm" type="password" class="form-control" autocomplete="new-password" /></div>
      <p class="msg" id="pw-msg"></p>
    </div>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="pw-save" class="btn">保存</button>`,
    onBody: (body) => {
      const msg = body.querySelector<HTMLElement>("#pw-msg")!;
      const save = body.querySelector<HTMLButtonElement>("#pw-save")!;
      save.addEventListener("click", async () => {
        const cur = (body.querySelector<HTMLInputElement>("#pw-current")!).value;
        const next = (body.querySelector<HTMLInputElement>("#pw-new")!).value;
        const confirm = (body.querySelector<HTMLInputElement>("#pw-confirm")!).value;
        if (!next) { msg.className = "msg err"; msg.textContent = "新密码不能为空"; return; }
        if (next !== confirm) { msg.className = "msg err"; msg.textContent = "两次输入的新密码不一致"; return; }
        save.disabled = true;
        msg.className = "msg"; msg.textContent = "保存中…";
        try {
          await backend.changePassword!(cur, next);
          toast("登录密码已更新", "ok");
          closeModal();
        } catch (e) {
          msg.className = "msg err"; msg.textContent = String(e).replace(/^Error:\s*/, "");
          save.disabled = false;
        }
      });
    },
  });
}

function initSettingsNavigation(modal: HTMLElement, initial?: { tab?: string; sectionId?: string }): void {
  const scroller = modal.querySelector<HTMLElement>(".modal-body");
  const nav = modal.querySelector<HTMLElement>("#settings-tabs");
  const shell = modal.querySelector<HTMLElement>(".settings-shell");
  if (!scroller || !nav || !shell) return;
  const sections = Array.from(shell.querySelectorAll<HTMLElement>("[data-settings-tab]"));
  const groups: Array<{ id: string; label: string; sections: HTMLElement[] }> = [];
  for (const section of sections) {
    const id = String(section.dataset.settingsTab || "").trim();
    if (!id) continue;
    const label = String(section.dataset.settingsLabel || id).trim();
    let group = groups.find((item) => item.id === id);
    if (!group) {
      group = { id, label, sections: [] };
      groups.push(group);
    }
    group.sections.push(section);
  }
  if (!groups.length) return;
  nav.setAttribute("aria-orientation", "horizontal");
  nav.innerHTML = groups.map((group, index) => {
    const controls = group.sections.map((section) => section.id).filter(Boolean).join(" ");
    return `<button type="button" class="settings-tab" id="settings-tab-${esc(group.id)}" role="tab" aria-selected="${index === 0 ? "true" : "false"}"${controls ? ` aria-controls="${esc(controls)}"` : ""} tabindex="${index === 0 ? "0" : "-1"}" data-settings-target="${esc(group.id)}">${esc(group.label)}</button>`;
  }).join("");
  const buttons = Array.from(nav.querySelectorAll<HTMLButtonElement>(".settings-tab"));
  const reduceMotion = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  let activeId = groups[0].id;
  let lockUntil = 0;
  let raf = 0;

  const scrollTabIntoView = (btn: HTMLButtonElement) => {
    const left = btn.offsetLeft - Math.max(0, (nav.clientWidth - btn.offsetWidth) / 2);
    nav.scrollTo({ left: Math.max(0, left), behavior: reduceMotion ? "auto" : "smooth" });
  };

  const setActive = (id: string, opts?: { scrollTab?: boolean; focusTab?: boolean }) => {
    activeId = id;
    for (const btn of buttons) {
      const active = btn.dataset.settingsTarget === id;
      btn.setAttribute("aria-selected", active ? "true" : "false");
      btn.tabIndex = active ? 0 : -1;
      if (active && opts?.scrollTab) scrollTabIntoView(btn);
      if (active && opts?.focusTab) btn.focus({ preventScroll: true });
    }
  };

  const sectionTop = (el: HTMLElement): number => {
    const scrollerRect = scroller.getBoundingClientRect();
    const elRect = el.getBoundingClientRect();
    return elRect.top - scrollerRect.top + scroller.scrollTop;
  };

  const updateActiveFromScroll = () => {
    const probe = scroller.scrollTop + Math.min(72, Math.max(24, scroller.clientHeight * 0.18));
    let current = groups[0].id;
    for (const group of groups) {
      const first = group.sections[0];
      if (!first) continue;
      if (sectionTop(first) <= probe + 2) current = group.id;
      else break;
    }
    if (scroller.scrollTop > 0 && scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 2) {
      current = groups[groups.length - 1].id;
    }
    if (current !== activeId) setActive(current, { scrollTab: true });
  };

  const select = (id: string) => {
    const group = groups.find((item) => item.id === id);
    if (!group || !group.sections[0]) return;
    setActive(id, { scrollTab: true });
    lockUntil = Date.now() + (reduceMotion ? 60 : 720);
    const top = Math.max(0, sectionTop(group.sections[0]) - 16);
    scroller.scrollTo({ top, behavior: reduceMotion ? "auto" : "smooth" });
  };

  for (const btn of buttons) {
    btn.addEventListener("click", () => select(btn.dataset.settingsTarget || ""));
  }
  nav.addEventListener("keydown", (e) => {
    const active = document.activeElement as HTMLElement | null;
    const index = active ? buttons.indexOf(active as HTMLButtonElement) : -1;
    if (index < 0) return;
    let next = index;
    if (e.key === "ArrowRight") next = (index + 1) % buttons.length;
    else if (e.key === "ArrowLeft") next = (index - 1 + buttons.length) % buttons.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = buttons.length - 1;
    else return;
    e.preventDefault();
    const btn = buttons[next];
    btn.focus({ preventScroll: true });
    select(btn.dataset.settingsTarget || "");
  });
  scroller.addEventListener("scroll", () => {
    if (Date.now() < lockUntil || raf) return;
    raf = window.requestAnimationFrame(() => {
      raf = 0;
      if (Date.now() >= lockUntil) updateActiveFromScroll();
    });
  }, { passive: true });
  const initialSection = initial?.sectionId ? sections.find((section) => section.id === initial.sectionId) : undefined;
  const initialGroup = (initial?.tab ? groups.find((group) => group.id === initial.tab) : undefined)
    || (initialSection ? groups.find((group) => group.sections.includes(initialSection)) : undefined);
  if (initialGroup) {
    setActive(initialGroup.id, { scrollTab: true });
    lockUntil = Date.now() + (reduceMotion ? 80 : 900);
    const targetSection = initialSection || initialGroup.sections[0];
    if (targetSection) {
      const top = Math.max(0, sectionTop(targetSection) - 16);
      if (reduceMotion) scroller.scrollTop = top;
      else scroller.scrollTo({ top, behavior: "smooth" });
      lockUntil = Date.now() + (reduceMotion ? 80 : 900);
      if (initial?.sectionId) {
        targetSection.classList.remove("settings-target-flash");
        void targetSection.offsetWidth;
        targetSection.classList.add("settings-target-flash");
        window.setTimeout(() => targetSection.classList.remove("settings-target-flash"), 1900);
      }
    }
    return;
  }
  setActive(activeId);
}

function isDesktopNativeClient(): boolean {
  return backend.hasDaemonControl && !isAndroidClient();
}

type NotificationSettingsState = NotificationSettings;
const defaultNotificationSettings: NotificationSettingsState = {
  enabled: true, fileTransfer: true, screenShare: true, networkApproval: true,
  results: true, onlyWhenAway: true, sound: true,
};
let notificationSettingsState: NotificationSettingsState = { ...defaultNotificationSettings };
let browserNotifySeq = 0;
let browserNotifyFeedStarted = false;
const browserNotifications = new Map<string, Notification>();

function notificationSettingsHTML(): string {
  const row = (id: string, key: keyof NotificationSettings, title: string, desc: string) => `<div class="settings-row">
      <div class="settings-row-main"><div class="settings-row-title">${title}</div><div class="settings-row-desc">${desc}</div></div>
      <label class="switch"><input id="${id}" data-notify-setting="${key}" type="checkbox" ${notificationSettingsState[key] ? "checked" : ""} /><span class="slider"></span></label>
    </div>`;
  const browserContext = !isAndroidClient() && !isDesktopNativeClient();
  const hasBrowserNotify = typeof window !== "undefined" && "Notification" in window;
  const canBrowserNotify = browserContext && hasBrowserNotify;
  const androidBridge = isAndroidClient() ? (globalThis as any).SnetAndroid : null;
  const canOpenAndroidNotifySettings = isAndroidClient() && androidBridge && typeof androidBridge.openNotificationSettings === "function";
  const permissionDesc = !browserContext
    ? "系统通知权限由操作系统管理"
    : hasBrowserNotify
      ? "浏览器通知需要手动授权"
      : "当前浏览器环境不支持系统通知（需要 HTTPS 或 localhost）";
  return `<section class="settings-group" id="settings-notifications" data-settings-tab="general" data-settings-label="通用">
    <div class="settings-group-head"><h3>通知</h3><span>文件互传、远程屏幕与网络审批</span></div>
    <div class="settings-card">
      ${row("s-notify-enabled", "enabled", "系统通知", "在窗口隐藏、最小化或应用切到后台时提醒新请求")}
      ${row("s-notify-file-transfer", "fileTransfer", "文件互传", "收到发送文件请求时提醒")}
      ${row("s-notify-screen-share", "screenShare", "远程屏幕", "收到查看屏幕或观看共享请求时提醒")}
      ${row("s-notify-network-approval", "networkApproval", "网络审批", "收到加入网络审批请求时提醒")}
      ${row("s-notify-results", "results", "处理结果与完成提醒", "文件传输完成/失败、审批结果等状态提醒")}
      ${row("s-notify-only-away", "onlyWhenAway", "仅离开应用时通知", "前台正在查看应用时只使用应用内横幅")}
      ${row("s-notify-sound", "sound", "提示音", "系统通知使用默认提示音")}
      <div class="settings-row">
        <div class="settings-row-main">
          <div class="settings-row-title">通知权限与测试</div>
          <div class="settings-row-desc" id="s-notify-permission-state">${permissionDesc}</div>
        </div>
        <div class="settings-row-actions">
          ${canBrowserNotify ? `<button id="s-notify-permission" class="btn ghost sm" type="button">启用浏览器通知</button>` : canOpenAndroidNotifySettings ? `<button id="s-notify-permission" class="btn ghost sm" type="button">系统通知设置</button>` : ""}
          ${backend.notificationTest ? `<button id="s-notify-test" class="btn ghost sm" type="button">测试通知</button>` : ""}
        </div>
      </div>
    </div>
  </section>`;
}

async function loadNotificationSettingsInto(root?: ParentNode): Promise<void> {
  if (backend.notificationSettings) {
    try {
      notificationSettingsState = await backend.notificationSettings();
    } catch { /* keep last known */ }
  }
  const scope = root ?? document;
  scope.querySelectorAll<HTMLInputElement>("[data-notify-setting]").forEach((el) => {
    const key = el.dataset.notifySetting as keyof NotificationSettings;
    if (key in notificationSettingsState) el.checked = !!notificationSettingsState[key];
  });
  updateNotificationPermissionText(scope);
}

function updateNotificationPermissionText(scope: ParentNode = document): void {
  const el = scope.querySelector<HTMLElement>("#s-notify-permission-state");
  if (!el) return;
  const browserContext = !isAndroidClient() && !isDesktopNativeClient();
  if (!browserContext) return;
  if (typeof window === "undefined" || !("Notification" in window)) {
    el.textContent = "当前浏览器环境不支持系统通知（需要 HTTPS 或 localhost）";
    return;
  }
  const perm = Notification.permission;
  el.textContent = perm === "granted" ? "浏览器通知已授权" : perm === "denied" ? "浏览器通知已被拒绝，请在浏览器站点设置中允许" : "浏览器通知需要手动授权";
}

function bindNotificationSettingsEvents(root: HTMLElement): void {
  root.querySelectorAll<HTMLInputElement>("[data-notify-setting]").forEach((input) => {
    input.addEventListener("change", async () => {
      const key = input.dataset.notifySetting as keyof NotificationSettings;
      const prev = notificationSettingsState[key];
      const patch: Partial<NotificationSettings> = { [key]: input.checked };
      notificationSettingsState = { ...notificationSettingsState, [key]: input.checked };
      if (!backend.setNotificationSettings) return;
      try {
        notificationSettingsState = await backend.setNotificationSettings(patch);
        if (!notificationSettingsState.sound) browserNotifications.forEach((n) => n.close());
      } catch (e) {
        notificationSettingsState = { ...notificationSettingsState, [key]: prev };
        input.checked = prev;
        toast(`保存通知设置失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
      }
    });
  });
  root.querySelector<HTMLButtonElement>("#s-notify-permission")?.addEventListener("click", async () => {
    if (isAndroidClient()) {
      try { (globalThis as any).SnetAndroid?.openNotificationSettings?.(); } catch { /* ignore */ }
      return;
    }
    if (typeof window === "undefined" || !("Notification" in window)) return;
    try {
      await Notification.requestPermission();
    } catch { /* ignore */ }
    updateNotificationPermissionText(root);
  });
  root.querySelector<HTMLButtonElement>("#s-notify-test")?.addEventListener("click", async (e) => {
    const btn = e.currentTarget as HTMLButtonElement;
    btn.disabled = true;
    try {
      if (backend.notificationTest) await backend.notificationTest();
      toast("已发送测试通知");
    } catch (err) {
      toast(`发送测试通知失败：${String(err).replace(/^Error:\s*/, "")}`, "err");
    } finally {
      btn.disabled = false;
    }
  });
}

function notificationCategoryAllowed(settings: NotificationSettings, item: NotificationItem): boolean {
  if (!settings.enabled) return false;
  if (item.kind === "notification-test") return true;
  const isResult = item.kind.endsWith("-result");
  if (isResult && !settings.results) return false;
  if (item.kind.startsWith("file-transfer")) return settings.fileTransfer;
  if (item.kind.startsWith("screen-share")) return settings.screenShare;
  if (item.kind.startsWith("network-approval")) return settings.networkApproval;
  return true;
}

function showBrowserNotification(item: NotificationItem, forceForeground = false): void {
  if (isAndroidClient() || isDesktopNativeClient()) return;
  if (typeof window === "undefined" || !("Notification" in window)) return;
  if (Notification.permission !== "granted") return;
  if (!notificationCategoryAllowed(notificationSettingsState, item)) return;
  if (item.kind !== "notification-test" && notificationSettingsState.onlyWhenAway && !document.hidden && document.hasFocus()) return;
  if (item.kind === "notification-test" && !forceForeground && notificationSettingsState.onlyWhenAway && !document.hidden && document.hasFocus()) return;
  try {
    browserNotifications.get(item.id)?.close();
    const n = new Notification(item.title || "Snet", {
      body: item.body || "",
      tag: item.id,
      silent: !notificationSettingsState.sound,
    });
    n.onclick = () => {
      try { window.focus(); } catch { /* ignore */ }
      n.close();
      browserNotifications.delete(item.id);
      void focusNotificationItem(item);
    };
    n.onclose = () => { browserNotifications.delete(item.id); };
    browserNotifications.set(item.id, n);
  } catch { /* browser may reject notifications in this context */ }
}

function startNotificationFeed(): void {
  if (browserNotifyFeedStarted || isAndroidClient() || isDesktopNativeClient()) return;
  if (!backend.notificationRequests || !backend.notificationEvents) return;
  browserNotifyFeedStarted = true;
  void (async () => {
    try {
      const snap = await backend.notificationRequests!();
      browserNotifySeq = Number(snap.seq) || 0;
      if (snap.settings) notificationSettingsState = snap.settings;
    } catch { /* start from seq 0 if snapshot fails */ }
    const run = async () => {
      let failures = 0;
      while (true) {
        const controller = new AbortController();
        try {
          const events = await backend.notificationEvents!(browserNotifySeq, 6, controller.signal) || [];
          failures = 0;
          for (const ev of events) {
            if (ev.seq > browserNotifySeq) browserNotifySeq = ev.seq;
            if (ev.type === "resolved") {
              const n = browserNotifications.get(ev.item.id);
              if (n) {
                n.close();
                browserNotifications.delete(ev.item.id);
              }
              continue;
            }
            if (ev.type === "added") {
              const test = ev.item.kind === "notification-test";
              showBrowserNotification(ev.item, test);
            }
          }
        } catch (err) {
          if ((err as Error)?.name === "AbortError") return;
          failures++;
          try {
            const snap = await backend.notificationRequests!();
            const seq = Number(snap?.seq) || 0;
            if (seq < browserNotifySeq) browserNotifySeq = seq;
            if (snap?.settings) notificationSettingsState = snap.settings;
          } catch { /* daemon may still be restarting */ }
          await sleep(Math.min(5000, 800 * failures));
        }
      }
    };
    void run();
  })();
}

let activeNotificationItems: NotificationItem[] = [];
let notificationSnapshotPolling = false;
let notificationSnapshotKnown = new Set<string>();
let notificationSnapshotInitialized = false;

function pendingNotificationCount(nid: string): number {
  return activeNotificationItems.filter((item) => item.state === "pending" && item.nid === nid && item.kind !== "notification-test").length;
}

function pendingNotificationSignature(): string {
  return activeNotificationItems.map((item) => `${item.kind}:${item.nid}:${item.requestId || item.transferId || item.id}`).join("|");
}

function refreshNotificationSnapshot(): void {
  if (!backend.notificationRequests || notificationSnapshotPolling) return;
  notificationSnapshotPolling = true;
  void backend.notificationRequests().then((snap) => {
    const next = (snap?.active ?? []).filter((item) => item.state === "pending");
    const before = pendingNotificationSignature();
    activeNotificationItems = next;
    const changed = before !== pendingNotificationSignature();
    if (snap?.settings) notificationSettingsState = snap.settings;
    if (Number(snap?.seq) < browserNotifySeq) browserNotifySeq = Number(snap?.seq) || 0;
    if (!notificationSnapshotInitialized) {
      notificationSnapshotInitialized = true;
      notificationSnapshotKnown = new Set(next.map((item) => item.id));
    } else {
      for (const item of next) {
        if (notificationSnapshotKnown.has(item.id)) continue;
        notificationSnapshotKnown.add(item.id);
        if (item.kind === "file-transfer-request" || item.kind === "notification-test") continue;
        if (!document.hidden && document.hasFocus() && detailNid !== item.nid) {
          toast(`${item.title}：${item.body}`, "warn");
        }
      }
      for (const id of Array.from(notificationSnapshotKnown)) {
        if (!next.some((item) => item.id === id)) notificationSnapshotKnown.delete(id);
      }
    }
    if (changed && appReady) {
      renderNetworks();
      if (detailNid) renderNetworkDetail();
    }
  }).catch(() => { /* daemon may still be starting */ }).finally(() => {
    notificationSnapshotPolling = false;
  });
}

function startNotificationSnapshotPoll(): void {
  if (!backend.notificationRequests) return;
  void refreshNotificationSnapshot();
  window.setInterval(() => {
    if (!document.hidden) void refreshNotificationSnapshot();
  }, 2000);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) void refreshNotificationSnapshot();
  });
}

function locateNotificationRequest(item: NotificationItem, attempt = 0): void {
  const nid = String(item?.nid || "").trim();
  const requestId = String(item?.requestId || item?.transferId || "").trim();
  if (!nid || !requestId) return;
  const selector = `[data-notify-nid="${CSS.escape(nid)}"][data-notify-request="${CSS.escape(requestId)}"]`;
  const target = document.querySelector<HTMLElement>(selector);
  if (target) {
    target.scrollIntoView({ block: "center", behavior: "smooth" });
    target.classList.add("notification-focus");
    window.setTimeout(() => target.classList.remove("notification-focus"), 4000);
    return;
  }
  if (attempt < 20) window.setTimeout(() => locateNotificationRequest(item, attempt + 1), 150);
}

async function focusNotificationItem(item: NotificationItem, action = ""): Promise<void> {
  const nid = String(item?.nid || "").trim();
  if (!nid) return;
  let net = (status?.networks ?? []).find((n) => n.networkId === nid);
  if (!net) {
    await refresh(true);
    net = (status?.networks ?? []).find((n) => n.networkId === nid);
  }
  if (!net) {
    const pid = String(item.requestId || "").trim();
    if (pid && (status?.pendingJoins ?? []).some((p) => p.pendingId === pid)) {
      openPendingDetail(pid);
      return;
    }
    if (item.state === "result" || item.kind.endsWith("-result")) return;
    toast("对应网络已不存在", "err");
    return;
  }
  try {
    await openNetworkDetail(nid);
    if (item.kind === "file-transfer-result") {
      openFileTransferCenterModal(nid);
    } else {
      void refreshFileTransfersForNid(nid);
      refreshScreenShareRequests();
      if (item.kind === "network-approval") void refreshOwnerInfo(true);
      renderNetworkDetail();
      locateNotificationRequest(item);
    }
    if (item.kind === "screen-share-request" && (action === "approve" || action === "approve-screen-request")) {
      await approveIncomingScreenShareRequest(nid, String(item.requestId || ""));
    }
  } catch { /* ignore navigation failure */ }
  void refreshNotificationSnapshot();
}

function installNotificationOpenBridge(): void {
  const open = (payload: unknown) => {
    if (!payload || typeof payload !== "object") return;
    const raw = payload as { item?: NotificationItem; data?: NotificationItem; kind?: string; nid?: string; action?: string };
    const item = (raw.item || raw.data || raw) as NotificationItem;
    if (item && item.nid) void focusNotificationItem(item, String(raw.action || ""));
  };
  window.addEventListener("snet-notification-open", (ev) => {
    open((ev as CustomEvent).detail);
  });
  (globalThis as any).snetOpenNotification = open;
  (globalThis as any).snetOpenInvite = (link: unknown) => openInviteDeepLink(link);
  const wailsRuntime = (globalThis as unknown as { wails?: { Events?: { On?: (name: string, cb: (ev: unknown) => void) => void } } }).wails;
  if (wailsRuntime?.Events && typeof wailsRuntime.Events.On === "function") {
    try { wailsRuntime.Events.On("snet-notification-open", (ev: unknown) => open(ev)); } catch { /* ignore */ }
  }
}

let settingsSavedAIConfig: SSHAIConfig = { baseUrl: "", model: "", apiKey: "", approvalMode: "smart", configured: false };

function syncSettingsAIProvider(body: HTMLElement, presetId: string): void {
  const preset = aiProviderPresetById(presetId);
  setValSafe(body, "#s-ai-provider", preset.id);
  const hint = body.querySelector<HTMLElement>("#s-ai-provider-hint");
  if (hint) hint.textContent = preset.description;
  const base = body.querySelector<HTMLInputElement>("#s-ai-base-url");
  const model = body.querySelector<HTMLInputElement>("#s-ai-model");
  const key = body.querySelector<HTMLInputElement>("#s-ai-key");
  if (base) base.placeholder = preset.baseUrl || "https://api.openai.com/v1";
  if (model) model.placeholder = preset.modelPlaceholder;
  if (key) key.placeholder = preset.keyPlaceholder;
}

function setValSafe(body: ParentNode, sel: string, v: string): void {
  const el = body.querySelector<HTMLInputElement | HTMLSelectElement>(sel);
  if (el) el.value = v;
}

function applySSHConfigToSettings(body: HTMLElement, cfg: SSHConfigState): void {
  const setVal = (sel: string, v: string) => {
    const el = body.querySelector<HTMLInputElement | HTMLSelectElement>(sel);
    if (el) el.value = v;
  };
  const setCheck = (sel: string, v: boolean) => {
    const el = body.querySelector<HTMLInputElement>(sel);
    if (el) el.checked = v;
  };
  setCheck("#s-ssh-enabled", !!cfg.remote?.enabled);
  setVal("#s-ssh-local-port", String(cfg.remote?.localPort || 22));
  setVal("#s-ssh-gateway-port", String(cfg.remote?.gatewayPort || 2222));
  const aiCfg = cfg.ai || { baseUrl: "", model: "", apiKey: "", approvalMode: "smart", configured: false };
  settingsSavedAIConfig = { ...aiCfg };
  const providerPreset = matchAIProviderPreset(aiCfg.baseUrl || "");
  setVal("#s-ai-provider", providerPreset.id);
  setVal("#s-ai-base-url", String(aiCfg.baseUrl || ""));
  setVal("#s-ai-model", String(aiCfg.model || ""));
  const keyInput = body.querySelector<HTMLInputElement>("#s-ai-key");
  if (keyInput) {
    keyInput.value = "";
    keyInput.dataset.touched = "";
    keyInput.type = "password";
  }
  setVal("#s-ai-mode", aiCfg.approvalMode || "smart");
  syncSettingsAIProvider(body, providerPreset.id);
  if (keyInput && (aiCfg.hasApiKey || aiCfg.apiKey)) keyInput.placeholder = "已加密保存（留空保持不变）";
  const remoteState = body.querySelector<HTMLElement>("#s-ssh-remote-state");
  const remoteFix = body.querySelector<HTMLElement>("#s-ssh-remote-fix");
  const remoteHint = body.querySelector<HTMLElement>("#s-ssh-remote-hint");
  const remoteCmdRow = body.querySelector<HTMLElement>("#s-ssh-remote-cmd-row");
  const remoteCmd = body.querySelector<HTMLElement>("#s-ssh-remote-cmd");
  const setRemoteFix = (hint: string, command: string) => {
    if (remoteFix) remoteFix.hidden = !hint && !command;
    if (remoteHint) remoteHint.textContent = hint;
    if (remoteCmdRow) remoteCmdRow.hidden = !command;
    if (remoteCmd) remoteCmd.textContent = command;
  };
  if (remoteState) {
    const err = String(cfg.remote?.error || "");
    if (err) {
      remoteState.className = "settings-row-desc err";
      remoteState.textContent = err;
      setRemoteFix(String(cfg.remote?.errorHint || ""), String(cfg.remote?.errorCommand || ""));
    } else if (cfg.remote?.enabled && cfg.remote?.running) {
      remoteState.className = "settings-row-desc ok";
      remoteState.textContent = `运行中：成员连接 Snet 网关端口 ${cfg.remote.activePort || cfg.remote.gatewayPort}`;
      setRemoteFix("", "");
    } else if (cfg.remote?.enabled) {
      remoteState.className = "settings-row-desc";
      remoteState.textContent = "已启用，等待网关启动";
      setRemoteFix("", "");
    } else {
      remoteState.className = "settings-row-desc";
      remoteState.textContent = "已关闭";
      setRemoteFix("", "");
    }
  }
  const aiState = body.querySelector<HTMLElement>("#s-ai-state");
  if (aiState) {
    const ok = !!cfg.ai?.configured;
    aiState.className = `settings-row-desc ${ok ? "ok" : ""}`;
    aiState.textContent = ok ? `已配置：${cfg.ai.model}（${cfg.ai.approvalMode || "smart"}）` : "未配置：SSH 终端仍可使用，AI 协同区需要先配置";
  }
}

async function loadSSHConfigSettings(body: HTMLElement): Promise<void> {
  if (!backend.sshConfig) return;
  try {
    applySSHConfigToSettings(body, await backend.sshConfig());
  } catch (e) {
    const remoteState = body.querySelector<HTMLElement>("#s-ssh-remote-state");
    if (remoteState) {
      remoteState.className = "settings-row-desc err";
      remoteState.textContent = `加载失败：${String(e).replace(/^Error:\s*/, "")}`;
    }
  }
}

function bindSSHConfigSettingsEvents(body: HTMLElement): void {
  const remoteSave = body.querySelector<HTMLButtonElement>("#s-ssh-remote-save");
  const remoteRecheck = body.querySelector<HTMLButtonElement>("#s-ssh-remote-recheck");
  const runRemoteSSH = async (recheck: boolean) => {
    if (!backend.setRemoteSSHConfig) return;
    const enabled = !!body.querySelector<HTMLInputElement>("#s-ssh-enabled")?.checked;
    const localPort = Number(body.querySelector<HTMLInputElement>("#s-ssh-local-port")?.value || 22);
    const gatewayPort = Number(body.querySelector<HTMLInputElement>("#s-ssh-gateway-port")?.value || 2222);
    if (remoteSave) remoteSave.disabled = true;
    if (remoteRecheck) remoteRecheck.disabled = true;
    const stateEl = body.querySelector<HTMLElement>("#s-ssh-remote-state");
    if (stateEl) {
      stateEl.className = "settings-row-desc";
      stateEl.textContent = recheck ? "正在重新检测本机 SSH 服务…" : "正在保存…";
    }
    try {
      const cfg = await backend.setRemoteSSHConfig({ enabled, localPort, gatewayPort });
      applySSHConfigToSettings(body, cfg);
      toast(cfg.remote?.running ? "远程 SSH 网关已开启" : enabled ? (recheck ? "重新检测完成，SSH 网关仍未启动" : "已保存，但 SSH 网关未启动") : "已关闭远程 SSH");
    } catch (e) {
      if (stateEl) {
        stateEl.className = "settings-row-desc err";
        stateEl.textContent = `${recheck ? "重新检测" : "保存"}失败：${String(e).replace(/^Error:\s*/, "")}`;
      }
    } finally {
      if (remoteSave) remoteSave.disabled = false;
      if (remoteRecheck) remoteRecheck.disabled = false;
    }
  };
  remoteSave?.addEventListener("click", () => { void runRemoteSSH(false); });
  remoteRecheck?.addEventListener("click", () => { void runRemoteSSH(true); });
  const aiKeyEl = body.querySelector<HTMLInputElement>("#s-ai-key");
  aiKeyEl?.addEventListener("input", () => { if (aiKeyEl) aiKeyEl.dataset.touched = "1"; });
  const aiProviderSel = body.querySelector<HTMLSelectElement>("#s-ai-provider");
  aiProviderSel?.addEventListener("change", () => {
    const preset = aiProviderPresetById(aiProviderSel.value);
    const base = body.querySelector<HTMLInputElement>("#s-ai-base-url");
    const model = body.querySelector<HTMLInputElement>("#s-ai-model");
    const key = body.querySelector<HTMLInputElement>("#s-ai-key");
    if (!base || !model || !key) return;
    if (preset.id === CUSTOM_AI_PROVIDER_ID) {
      base.value = settingsSavedAIConfig.baseUrl || "";
      model.value = settingsSavedAIConfig.model || "";
    } else {
      if (normalizeAIBaseUrl(base.value) !== normalizeAIBaseUrl(preset.baseUrl)) {
        key.value = "";
        key.dataset.touched = "1";
      }
      base.value = preset.baseUrl;
      if (preset.defaultModel) model.value = preset.defaultModel;
    }
    syncSettingsAIProvider(body, preset.id);
    if (settingsSavedAIConfig.hasApiKey || settingsSavedAIConfig.apiKey) key.placeholder = "已加密保存（留空保持不变）";
  });
  const remoteCopyBtn = body.querySelector<HTMLButtonElement>("#s-ssh-remote-copy");
  remoteCopyBtn?.addEventListener("click", () => {
    const cmd = body.querySelector<HTMLElement>("#s-ssh-remote-cmd")?.textContent || "";
    if (cmd) void copyText(cmd, remoteCopyBtn);
  });
  const aiSave = body.querySelector<HTMLButtonElement>("#s-ai-save");
  const aiClearKey = body.querySelector<HTMLButtonElement>("#s-ai-clear-key");
  const saveAISettings = async (clearKey: boolean) => {
    if (!backend.setSSHAIConfig) return;
    const keyInput = body.querySelector<HTMLInputElement>("#s-ai-key");
    const keyValue = String(keyInput?.value || "").trim();
    const preserve = !clearKey && !keyValue && !keyInput?.dataset.touched && !!(settingsSavedAIConfig.hasApiKey || settingsSavedAIConfig.apiKey);
    const cfg: SSHAIConfig = {
      baseUrl: String(body.querySelector<HTMLInputElement>("#s-ai-base-url")?.value || "").trim(),
      model: String(body.querySelector<HTMLInputElement>("#s-ai-model")?.value || "").trim(),
      apiKey: clearKey ? "" : keyValue,
      approvalMode: String(body.querySelector<HTMLSelectElement>("#s-ai-mode")?.value || "smart") as "smart" | "always" | "auto",
      preserveApiKey: preserve,
      clearApiKey: clearKey,
    };
    if (aiSave) aiSave.disabled = true;
    if (aiClearKey) aiClearKey.disabled = true;
    const stateEl = body.querySelector<HTMLElement>("#s-ai-state");
    if (stateEl) {
      stateEl.className = "settings-row-desc";
      stateEl.textContent = clearKey ? "正在清除密钥…" : "正在保存…";
    }
    try {
      const state = await backend.setSSHAIConfig(cfg);
      applySSHConfigToSettings(body, state);
      toast(clearKey ? "AI API Key 已清除" : "AI 协同配置已保存");
    } catch (e) {
      if (stateEl) {
        stateEl.className = "settings-row-desc err";
        stateEl.textContent = `${clearKey ? "清除" : "保存"}失败：${String(e).replace(/^Error:\s*/, "")}`;
      }
    } finally {
      if (aiSave) aiSave.disabled = false;
      if (aiClearKey) aiClearKey.disabled = false;
    }
  };
  aiSave?.addEventListener("click", () => { void saveAISettings(false); });
  aiClearKey?.addEventListener("click", () => { void saveAISettings(true); });
}

function openSettingsModal(opts?: { tab?: string; sectionId?: string }) {
  const nat = status?.natMapping;
  const natEnabled = nat?.enabled !== false;
  const natLines = (nat?.mappings ?? []).map(m =>
    `UDP ${m.port} → ${m.externalIp}:${m.externalPort} · ${natViaLabel(m.via)}`
  );
  const natErr = nat?.errors?.[0];
  // Whether this device may act as a relay gateway. Delegated routes are
  // controlled per CIDR from the network detail view.
  const relayGatewaySupported = status?.relayGatewaySupported !== false;
  const allowRelay = relayGatewaySupported && status?.allowRelay === true;
  const relayErr = status?.relayError || "";
  const legalAccepted = status?.legalAcceptedVersion === LEGAL_VERSION;
  const legalDate = status?.legalAcceptedAt
    ? new Date(status.legalAcceptedAt * 1000).toLocaleDateString()
    : "";
  const legalStateText = legalAccepted
    ? `已同意 V1.0${legalDate ? `（${legalDate}）` : ""}`
    : "尚未同意或协议已更新";
  openModal({
    title: "设置",
    fullscreen: true,
    headExtra: `<nav id="settings-tabs" class="settings-tabs" role="tablist" aria-label="设置分类"></nav>`,
    body: `<div class="settings-content"><div class="settings-shell">
      <section class="settings-profile" id="settings-profile" data-settings-tab="general" data-settings-label="通用">
        <div class="settings-profile-main">
          <div class="settings-avatar" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="12" rx="2.2"/><path d="M2 20h20"/><path d="M8 16h8"/></svg>
          </div>
          <div class="settings-profile-copy">
            <div class="settings-device-name-row">
              <h2 class="settings-device-name" id="s-device-name">${esc(status?.deviceName || "未设置")}</h2>
              <button type="button" id="s-rename-device" class="btn ghost sm">重命名</button>
            </div>
            <div class="settings-device-id-row">
              <code class="settings-device-id" id="s-device-id" role="button" tabindex="0" title="点击复制设备 ID" aria-label="点击复制设备 ID">${esc(status?.deviceId ? displayDeviceID(status.deviceId) : "-")}</code>
            </div>
          </div>
        </div>
      </section>

      <section class="settings-group" id="settings-appearance" data-settings-tab="general" data-settings-label="通用">
        <div class="settings-group-head"><h3>外观</h3><span>语言与网络详情布局</span></div>
        <div class="settings-card">
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">界面语言</div>
              <div class="settings-row-desc">更改后页面会重新加载</div>
            </div>
            <select id="s-language" class="form-control" style="width:170px;min-width:170px;max-width:100%">
              <option value="auto">跟随系统</option>
              <option value="zh-CN" data-i18n-ignore>简体中文</option>
              <option value="zh-TW" data-i18n-ignore>繁體中文</option>
              <option value="en" data-i18n-ignore>English</option>
            </select>
          </div>
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">网络详情布局</div>
              <div class="settings-row-desc">可随时切换网络详情的展示方式</div>
            </div>
            <select id="s-detail-layout" class="form-control" style="width:170px;min-width:170px;max-width:100%">
              <option value="tabs">Tab 分组</option>
              <option value="cards">卡片平铺</option>
            </select>
          </div>
        </div>
      </section>

      <section class="settings-group" id="settings-connection" data-settings-tab="general" data-settings-label="通用">
        <div class="settings-group-head"><h3>连接</h3><span>端口映射与默认服务器</span></div>
        <div class="settings-card">
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">自动端口映射</div>
              <div class="settings-row-desc">通过 UPnP / NAT-PMP / PCP 让对端直连，默认开启</div>
            </div>
            <label class="switch">
              <input id="s-nat" type="checkbox" ${natEnabled ? "checked" : ""} ${!status ? "disabled" : ""} />
              <span class="slider"></span>
            </label>
          </div>
          <p class="settings-note ${natErr && !natLines.length ? "err" : ""}" id="s-nat-state">${!status ? "后台服务未运行" : !natEnabled ? "已关闭" : natLines.length ? `已映射 ${natLines.length} 个端口` : natErr ? "自动端口映射不可用" : "正在等待路由器分配映射…"}</p>
          <div class="settings-note muted settings-nat-list" id="s-nat-list">${natLines.map(esc).join("<br>")}${natErr ? `<div class="err">端口 ${natErr.port}: ${esc(natErrorLabel(natErr.error))}</div>` : ""}</div>
          <div class="settings-server-config">
            <div class="settings-group-head">
              <h3>协调服务器</h3>
              <a class="settings-link" href="https://github.com/S-shidi/Snet/blob/master/docs/server-deployment.md" target="_blank" rel="noopener noreferrer">如何创建协调服务器？</a>
            </div>
            <div class="settings-server-input-row">
              <input id="s-default-server" class="form-control" type="url" value="${esc(status?.defaultServer || "")}" placeholder="例如 https://snet.example.com:8090" autocomplete="off" aria-label="协调服务器地址" ${!status ? "disabled" : ""} />
              <button id="s-default-server-save" type="button" class="btn ghost sm" ${!status ? "disabled" : ""}>保存</button>
            </div>
            <p class="msg" id="s-default-server-msg"></p>
          </div>
        </div>
      </section>

      ${backend.sshConfig ? `<section class="settings-group" id="settings-ssh" data-settings-tab="ssh" data-settings-label="SSH 与 AI">
        <div class="settings-group-head"><h3>远程 SSH</h3><span>允许网络成员通过 Snet 网关连接本机 sshd</span></div>
        <div class="settings-card">
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">允许远程 SSH</div>
              <div class="settings-row-desc">仅转发来自当前 Snet 网络成员的连接；默认关闭</div>
            </div>
            <label class="switch"><input id="s-ssh-enabled" type="checkbox" /><span class="slider"></span></label>
          </div>
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">本机 sshd 端口</div>
              <div class="settings-row-desc">网关连接 127.0.0.1 上的这个端口</div>
            </div>
            <input id="s-ssh-local-port" class="form-control" type="number" min="1" max="65535" value="22" style="width:120px" />
          </div>
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">Snet 网关端口</div>
              <div class="settings-row-desc">成员通过该端口访问本机 SSH，建议保持 2222</div>
            </div>
            <input id="s-ssh-gateway-port" class="form-control" type="number" min="1" max="65535" value="2222" style="width:120px" />
          </div>
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">网关状态</div>
              <div class="settings-row-desc" id="s-ssh-remote-state" style="word-break:break-word">正在加载…</div>
              <div class="ssh-remote-fix" id="s-ssh-remote-fix" hidden>
                <div class="settings-row-desc" id="s-ssh-remote-hint"></div>
                <div class="ssh-remote-cmd-row" id="s-ssh-remote-cmd-row" hidden>
                  <code class="ssh-remote-cmd" id="s-ssh-remote-cmd"></code>
                  <button type="button" id="s-ssh-remote-copy" class="btn ghost sm">复制命令</button>
                </div>
              </div>
            </div>
            <div class="ssh-settings-actions">
              <button id="s-ssh-remote-save" type="button" class="btn ghost sm">保存</button>
              <button id="s-ssh-remote-recheck" type="button" class="btn ghost sm">重新检测</button>
            </div>
          </div>
        </div>
        <div class="settings-group-head" style="margin-top:18px"><h3>AI 协同助手</h3><span>OpenAI 兼容接口，密钥仅保存在本机</span></div>
        <div class="settings-card">
          <div class="settings-row">
            <div class="settings-row-main"><div class="settings-row-title">模型厂商</div><div class="settings-row-desc" id="s-ai-provider-hint">预置国内常见厂商，也可保留当前自定义配置</div></div>
            <select id="s-ai-provider" class="form-control" style="width:240px;max-width:100%">${aiProviderOptionsHTML()}</select>
          </div>
          <div class="settings-row">
            <div class="settings-row-main"><div class="settings-row-title">Base URL</div><div class="settings-row-desc">OpenAI Chat Completions 兼容地址，可手动修改</div></div>
            <input id="s-ai-base-url" class="form-control" type="url" placeholder="https://api.openai.com/v1" style="width:280px;max-width:100%" />
          </div>
          <div class="settings-row">
            <div class="settings-row-main"><div class="settings-row-title">模型</div><div class="settings-row-desc">必须支持 tool calling；推荐低成本非推理模型（deepseek-chat / qwen-turbo / GLM Flash 等）</div></div>
            <input id="s-ai-model" class="form-control" type="text" placeholder="deepseek-chat / qwen-turbo / glm-4-flash" style="width:220px;max-width:100%" />
          </div>
          <div class="settings-row">
            <div class="settings-row-main"><div class="settings-row-title">API Key</div><div class="settings-row-desc">本地模型可留空，密钥仅保存在本机</div></div>
            <input id="s-ai-key" class="form-control" type="password" autocomplete="off" style="width:240px;max-width:100%" />
          </div>
          <div class="settings-row">
            <div class="settings-row-main"><div class="settings-row-title">命令审批策略</div><div class="settings-row-desc">智能模式会自动执行只读命令，写操作和高风险命令需确认</div></div>
            <select id="s-ai-mode" class="form-control" style="width:180px;max-width:100%">
              <option value="smart">智能审批</option>
              <option value="always">每条命令都确认</option>
              <option value="auto">会话内自动执行</option>
            </select>
          </div>
          <div class="settings-row">
            <div class="settings-row-main"><div class="settings-row-title">AI 配置</div><div class="settings-row-desc" id="s-ai-state">正在加载…</div></div>
            <div class="ssh-settings-actions">
              <button id="s-ai-clear-key" type="button" class="btn ghost sm">清除密钥</button>
              <button id="s-ai-save" type="button" class="btn ghost sm">保存</button>
            </div>
          </div>
        </div>
      </section>` : ""}

      ${backend.notificationRequests || backend.notificationSettings ? notificationSettingsHTML() : ""}

      ${backend.fileTransferConfig ? `<section class="settings-group" id="ft-settings-group" data-settings-tab="file-transfer" data-settings-label="文件互传">
        <div class="settings-group-head"><h3>文件互传</h3><span>接收文件与拖拽发送</span></div>
        <div class="settings-card settings-file-transfer" id="ft-config-section">${fileTransferConfigHTML()}</div>
      </section>` : ""}

      <section class="settings-group" id="settings-relay" data-settings-tab="relay" data-settings-label="中继">
        <div class="settings-group-head"><h3>中继</h3><span>本机网关</span></div>
        <div class="settings-card">
          ${relayGatewaySupported
            ? `<div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">允许本设备作为目标路由出口网关</div>
              <div class="settings-row-desc">为其他成员解析域名并转发目标路由流量，需要 IP 转发与 NAT 权限</div>
            </div>
            <label class="switch">
              <input id="s-allow-relay" type="checkbox" ${allowRelay ? "checked" : ""} ${!status ? "disabled" : ""} />
              <span class="slider"></span>
            </label>
          </div>
          <p class="settings-note ${relayErr ? "err" : allowRelay ? "ok" : ""}" id="s-allow-relay-state">${relayErr ? esc(relayErr) : allowRelay ? "已开启，等待目标节点确认路由" : "已关闭"}</p>`
            : '<p class="settings-note settings-note-center muted">当前系统不支持作为目标路由出口网关；仍可使用网络内其他节点提供的中继路由。</p>'}
        </div>
      </section>

      <section class="settings-group" id="settings-system" data-settings-tab="system" data-settings-label="系统">
        <div class="settings-group-head"><h3>系统</h3><span>运行状态与诊断</span></div>
        <div class="settings-card">
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">诊断日志</div>
              <div class="settings-row-desc">导出或上传最近的 daemon/VPN 日志用于排查</div>
            </div>
            <button id="s-logs" class="btn ghost sm" type="button">导出</button>
            <button id="s-upload-logs" class="btn ghost sm" type="button">上传给管理员</button>
          </div>
          <div class="settings-row" id="s-daemon-row">
            <div class="settings-row-main">
              <div class="settings-row-title">后台服务</div>
              <div class="settings-row-desc">snetd 守护进程</div>
            </div>
            ${backend.hasDaemonControl ? (status ? '<span class="live-dot ok">运行中</span>' : isWailsWindows() ? `<span class="live-dot ${desktopDaemon.error ? "err" : ""}">${desktopDaemon.error ? "启动失败，请点击右上角重试" : "正在连接服务…"}</span>` : '<button id="s-start-daemon" class="btn ghost sm">启动</button>') : '<span class="live-dot ok">snetd</span>'}
          </div>
          ${isDockerOrWebClient() && backend.changePassword ? `<div class="settings-row" id="s-password-row">
            <div class="settings-row-main">
              <div class="settings-row-title">登录密码</div>
              <div class="settings-row-desc">修改 Web 控制台的登录密码</div>
            </div>
            <button id="s-change-password" class="btn ghost sm" type="button">修改</button>
          </div>` : ""}
        </div>
      </section>

      <section class="settings-group" id="settings-advanced" data-settings-tab="system" data-settings-label="系统">
        <details class="settings-advanced">
          <summary>高级：原始状态 JSON</summary>
          <pre class="settings-json">${esc(JSON.stringify(status ?? {}, null, 2))}</pre>
        </details>
      </section>

      <section class="settings-group" id="settings-about" data-settings-tab="about-update" data-settings-label="关于与更新">
        <div class="settings-group-head"><h3>关于</h3><span>Snet</span></div>
        <div class="settings-card settings-about">
          <div class="about-community">
            <div class="about-community-copy">
              <p class="about-intro">Snet构建独属于你的私域网络，无论身在何处，轻松直连你的家庭与公司网络，让你的网络更安全更隐私</p>
              <div class="about-meta">
                <span>官网 <a href="https://snet.ink" target="_blank" rel="noopener noreferrer">snet.ink ↗</a></span>
                <span>QQ 频道 <b>pd86741279</b></span>
              </div>
            </div>
            <figure class="about-qq">
              <img src="qq-channel.jpg" alt="Snet 社区 QQ 频道二维码" loading="lazy" />
              <figcaption class="about-qq-caption">使用QQ扫码加入产品讨论</figcaption>
            </figure>
          </div>
        </div>
      </section>

      <section class="settings-group" id="settings-update" data-settings-tab="about-update" data-settings-label="关于与更新">
        <div class="settings-group-head"><h3>更新</h3><span>版本与升级</span></div>
        <div class="settings-card settings-update">
          <div class="about-version">
            <div class="about-version-main">
              <span>当前版本：<code id="about-version">v${esc(status?.version || "-")}</code></span>
              <span class="about-update">许可证：BSD-3-Clause</span>
            </div>
            <a id="about-release-link" href="https://github.com/S-shidi/Snet/releases/latest" target="_blank" rel="noopener noreferrer">GitHub Releases ↗</a>
          </div>
          <div class="settings-update-status">
            <span class="about-update" id="about-update">正在检查更新…</span>
            <div class="settings-row-actions">
              <button type="button" id="btn-check-update" class="btn ghost sm">检查更新</button>
              <button type="button" id="btn-do-upgrade" class="btn primary sm" hidden>立即升级</button>
            </div>
          </div>

          <div class="upgrade-docker-box" id="about-docker-upgrade" hidden>
            <div class="upgrade-docker-title">🚀 发现新版本 <span id="docker-new-ver">v-</span>！</div>
            <div class="upgrade-docker-desc">请在你的宿主机执行以下命令完成升级：</div>
            <div class="upgrade-docker-cmd-row">
              <code class="upgrade-docker-cmd" id="docker-upgrade-cmd">docker compose pull &amp;&amp; docker compose up -d</code>
              <button type="button" id="btn-copy-docker-cmd" class="btn primary sm">复制命令</button>
            </div>
          </div>

          <div class="upgrade-progress-box" id="about-upgrade-progress" hidden>
            <div class="upgrade-progress-head">
              <span class="upgrade-progress-msg" id="upgrade-progress-msg">正在准备升级…</span>
              <span class="upgrade-progress-pct" id="upgrade-progress-pct">0%</span>
            </div>
            <div class="upgrade-progress-track">
              <div class="upgrade-progress-fill" id="upgrade-progress-fill" style="width:0%"></div>
            </div>
            <div class="upgrade-progress-meta" id="upgrade-progress-meta" hidden></div>
            <div class="upgrade-error-box" id="upgrade-error-box" hidden>
              <pre class="upgrade-error-log" id="upgrade-error-log"></pre>
              <div class="upgrade-error-help">
                升级失败，请前往 <a id="upgrade-manual-link" href="https://github.com/S-shidi/Snet/releases/latest" target="_blank" rel="noopener noreferrer">GitHub Releases 页面手动下载 ↗</a>
              </div>
            </div>
          </div>

          ${isFirmwareClient() ? `<details class="settings-firmware-update" id="fw-upgrade-manual">
            <summary>手动上传升级包</summary>
            <div class="settings-manual-body">
              <p class="settings-note">自动检查失败时使用。选择官方发布页的 <code>*-wankecloud-overlay.tar.gz</code>，并填写 SHA-256；也可直接填写升级包地址。</p>
              <div class="settings-server-input-row">
                <input id="fw-file" class="form-control" type="file" accept=".tar.gz,.tgz,application/gzip" />
              </div>
              <div class="settings-server-input-row">
                <input id="fw-sha" class="form-control" type="text" placeholder="SHA-256（必填）" autocomplete="off" />
              </div>
              <div class="settings-server-input-row">
                <input id="fw-url" class="form-control" type="url" placeholder="或填写升级包地址（可选）" autocomplete="off" />
              </div>
              <div class="settings-server-input-row">
                <button id="fw-apply" type="button" class="btn primary sm">上传并升级</button>
              </div>
              <p class="msg" id="fw-msg"></p>
            </div>
          </details>` : ""}
        </div>
      </section>

      <section class="settings-group" id="settings-legal" data-settings-tab="about-update" data-settings-label="关于与更新">
        <div class="settings-group-head"><h3>法律与隐私</h3><span>协议与数据说明</span></div>
        <div class="settings-card">
          <div class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-title">用户使用与隐私协议</div>
              <div class="settings-row-desc">${esc(legalStateText)}</div>
            </div>
            <button type="button" id="s-legal-view" class="btn ghost sm">查看</button>
          </div>
        </div>
      </section>

      <p class="msg" id="s-msg"></p>
    </div></div>`,
    onBody: (body) => {
      initSettingsNavigation(body, opts);
      if (body.querySelector("#settings-notifications")) {
        bindNotificationSettingsEvents(body);
        void loadNotificationSettingsInto(body);
      }
      const msg = body.querySelector<HTMLElement>("#s-msg")!;
      renderAboutUpdateState(body);
      void checkForUpdatesOnce().then(() => renderAboutUpdateState(body));
      if (backend.fileTransferConfig) {
        bindFileTransferConfigEvents(body);
        void loadFileTransferConfig();
      }
      if (backend.sshConfig) {
        bindSSHConfigSettingsEvents(body);
        void loadSSHConfigSettings(body);
      }

      const checkBtn = body.querySelector<HTMLButtonElement>("#btn-check-update");
      checkBtn?.addEventListener("click", async () => {
        checkBtn.disabled = true;
        checkBtn.innerHTML = `${SPIN} 检查中…`;
        const updateEl = body.querySelector<HTMLElement>("#about-update");
        if (updateEl) {
          updateEl.className = "about-update";
          updateEl.textContent = "正在检查更新…";
        }
        try {
          await checkForUpdatesOnce(true);
          renderAboutUpdateState(body);
          if (!latestRelease) {
            toast("无法连接更新服务器，请稍后重试", "err");
          } else if (hasNewClientVersion()) {
            toast(canSelfUpgradeClient()
              ? `发现新版本 v${latestRelease.version}，可点击「立即升级」`
              : `发现新版本 v${latestRelease.version}，请按下方命令升级`);
          } else {
            toast(`当前已是最新版本 (v${status?.version || latestRelease.version})`);
          }
        } finally {
          checkBtn.disabled = false;
          checkBtn.textContent = "检查更新";
        }
      });

      const upgradeBtn = body.querySelector<HTMLButtonElement>("#btn-do-upgrade");
      upgradeBtn?.addEventListener("click", async () => {
        await triggerClientUpgrade();
      });

      const copyDockerBtn = body.querySelector<HTMLButtonElement>("#btn-copy-docker-cmd");
      copyDockerBtn?.addEventListener("click", async (e) => {
        await copyText("docker compose pull && docker compose up -d", e.currentTarget as HTMLButtonElement);
      });

      const fwApply = body.querySelector<HTMLButtonElement>("#fw-apply");
      fwApply?.addEventListener("click", async () => {
        const fileInput = body.querySelector<HTMLInputElement>("#fw-file");
        const shaInput = body.querySelector<HTMLInputElement>("#fw-sha");
        const urlInput = body.querySelector<HTMLInputElement>("#fw-url");
        const fwMsg = body.querySelector<HTMLElement>("#fw-msg");
        const setMsg = (text: string, cls = "") => {
          if (fwMsg) {
            fwMsg.className = cls ? `msg ${cls}` : "msg";
            fwMsg.textContent = text;
          }
        };
        const sha = (shaInput?.value || "").trim();
        const url = (urlInput?.value || "").trim();
        const file = fileInput?.files?.[0];
        if (sha.length !== 64) {
          setMsg("请填写 64 位 SHA-256 校验值", "err");
          return;
        }
        fwApply.disabled = true;
        setMsg("正在启动升级…");
        try {
          let st: UpgradeProgress;
          if (url) {
            if (!backend.startFirmwareUpgrade) throw new Error("当前环境不支持固件升级");
            st = await backend.startFirmwareUpgrade({ assetUrl: url, sha256: sha });
          } else {
            if (!file) throw new Error("请选择升级包文件");
            if (!backend.uploadFirmwareUpgrade) throw new Error("当前环境不支持上传升级");
            st = await backend.uploadFirmwareUpgrade(file, sha);
          }
          applyUpgradeProgress(st);
          startFirmwareUpgradePolling(st.version || "");
          setMsg("升级已启动");
        } catch (e) {
          setMsg(String(e), "err");
        } finally {
          fwApply.disabled = false;
        }
      });
      body.querySelector("#s-legal-view")?.addEventListener("click", () => openLegalModal());
      const deviceIdEl = body.querySelector<HTMLElement>("#s-device-id");
      const copyDeviceID = async () => {
        if (!status?.deviceId) return;
        await copyText(status.deviceId, deviceIdEl);
      };
      deviceIdEl?.addEventListener("click", () => { void copyDeviceID(); });
      deviceIdEl?.addEventListener("keydown", (e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          void copyDeviceID();
        }
      });
      body.querySelector("#s-rename-device")?.addEventListener("click", () => {
        openRenameDeviceModal(status?.deviceName || "");
      });

      const natInput = body.querySelector<HTMLInputElement>("#s-nat");
      const natState = body.querySelector<HTMLElement>("#s-nat-state");
      natInput?.addEventListener("change", async () => {
        if (!natState) return;
        const enabled = natInput.checked;
        natInput.disabled = true;
        natState.className = "settings-note";
        natState.textContent = enabled ? "正在开启…" : "正在关闭…";
        try {
          await backend.setNATMapping(enabled);
          await refresh();
          natState.className = "settings-note ok";
          natState.textContent = enabled ? "已开启自动端口映射" : "已关闭自动端口映射";
          toast(natState.textContent);
        } catch (e) {
          natInput.checked = !enabled;
          natState.className = "settings-note err";
          natState.textContent = `保存失败: ${e}`;
        } finally {
          natInput.disabled = false;
        }
      });

      // Per-route switches replace the old device-wide "use relay gateways"
      // switch. This control remains only for acting as a relay gateway.
      const allowRelayInput = body.querySelector<HTMLInputElement>("#s-allow-relay");
      const allowRelayState = body.querySelector<HTMLElement>("#s-allow-relay-state");

      const saveAllowRelay = async () => {
        const wantAllow = allowRelayInput?.checked ?? false;
        if (allowRelayState) {
          allowRelayState.className = "settings-note";
          allowRelayState.textContent = wantAllow ? "正在开启中继网关…" : "正在关闭中继网关…";
        }
        if (allowRelayInput) allowRelayInput.disabled = true;
        try {
          await backend.setRelayOptions({ allowRelay: wantAllow });
          await refresh();
          if (allowRelayState) {
            allowRelayState.className = "settings-note ok";
            allowRelayState.textContent = wantAllow ? "已开启中继网关" : "已关闭中继网关";
          }
          toast("中继网关设置已保存");
        } catch (e) {
          if (allowRelayInput) allowRelayInput.checked = !wantAllow;
          if (allowRelayState) {
            allowRelayState.className = "settings-note";
            allowRelayState.textContent = `保存失败: ${e}`;
          }
        } finally {
          if (allowRelayInput) allowRelayInput.disabled = false;
        }
      };
      allowRelayInput?.addEventListener("change", () => { void saveAllowRelay(); });

      body.querySelector("#s-logs")?.addEventListener("click", async (e) => {        const btn = e.currentTarget as HTMLButtonElement;
        btn.disabled = true;
        try {
          const text = await backend.logs();
          if (!text || !text.trim()) {
            throw new Error("未读取到 daemon 日志，请确认后台服务正在运行且已产生日志");
          }
          // Desktop shells write the file themselves so the UI can show the
          // exact path; Android WebView hands it to the share sheet, which does
          // not save <a download> blobs.
          const bridge = (globalThis as any).SnetAndroid;
          if (backend.saveLog) {
            const path = await backend.saveLog(text);
            toast(path
              ? (path.includes("系统选择") ? "请在弹出的窗口中选择诊断日志保存位置" : `诊断日志已保存到 ${path}`)
              : "诊断日志已保存");
          } else if (bridge && typeof bridge.saveDiagnosticLog === "function") {
            const saved = bridge.saveDiagnosticLog(text);
            if (!saved) throw new Error("保存失败");
            toast(typeof saved === "string" && saved ? `诊断日志已保存到 ${saved}` : "诊断日志已保存");
          } else {
            const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
            const url = URL.createObjectURL(blob);
            const a = document.createElement("a");
            a.href = url;
            a.download = "snet-diagnostic.log";
            a.click();
            URL.revokeObjectURL(url);
            toast("诊断日志已导出到浏览器下载目录（snet-diagnostic.log）");
          }
        } catch (err) {
          toast(`导出日志失败: ${err}`, "err");
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector("#s-upload-logs")?.addEventListener("click", async (e) => {
        const btn = e.currentTarget as HTMLButtonElement;
        if (!backend.uploadDiagnostics) {
          toast("当前客户端不支持上传诊断日志", "err");
          return;
        }
        const ok = await confirmDialog(
          "上传诊断日志",
          "将当前 daemon/VPN 诊断日志发送到所加入网络的协调服务器，供管理员排查问题。日志会尽量隐藏令牌、密码和邀请链接，但可能包含设备/网络 ID、版本与连接错误信息。",
        );
        if (!ok) return;
        btn.disabled = true;
        try {
          const res = await backend.uploadDiagnostics({ reason: "用户主动上传" });
          const where = res.networkId ? `（网络 ${res.networkId}）` : "";
          toast(`诊断日志已上传${where}，报告 ID：${res.id}`);
        } catch (err) {
          toast(`上传诊断日志失败: ${err}`, "err");
        } finally {
          btn.disabled = false;
        }
      });

      const langSelect = body.querySelector<HTMLSelectElement>("#s-language");
      if (langSelect) {
        langSelect.value = getLocalePreference();
        langSelect.addEventListener("change", async () => {
          const next = langSelect.value as "auto" | "zh-CN" | "zh-TW" | "en";
          setLocale(next);
          try {
            await Promise.race([
              backend.setLanguage?.(next),
              new Promise((resolve) => setTimeout(resolve, 1500)),
            ]);
          } catch { /* keep the local preference */ }
          const android = (globalThis as any).SnetAndroid;
          try { android?.setLanguage?.(next); } catch { /* native bridge unavailable */ }
          location.reload();
        });
      }

      const detailLayoutSelect = body.querySelector<HTMLSelectElement>("#s-detail-layout");
      if (detailLayoutSelect) {
        detailLayoutSelect.value = getDetailLayoutMode();
        detailLayoutSelect.addEventListener("change", () => {
          const next = detailLayoutSelect.value === "cards" ? "cards" : "tabs";
          setDetailLayoutMode(next);
          if (next === "tabs") {
            for (const card of ["ingress", "services", "subnet", "members"]) setCardCollapsed(card, false);
          }
          lastDetailHTML = "";
          if (detailNid) renderNetworkDetail();
          toast(next === "tabs" ? "已切换为 Tab 分组布局" : "已恢复卡片平铺布局");
        });
      }

      body.querySelector("#s-change-password")?.addEventListener("click", () => {
        openChangePasswordModal();
      });

      if (backend.setDefaultServer) {
        const input = body.querySelector<HTMLInputElement>("#s-default-server");
        const state = body.querySelector<HTMLElement>("#s-default-server-msg");
        const setState = (text: string, kind: "" | "ok" | "warn" | "err" = "") => {
          if (!state) return;
          state.textContent = text;
          state.className = kind ? `msg ${kind}` : "msg";
        };
        input?.addEventListener("input", () => setState(""));
        body.querySelector<HTMLButtonElement>("#s-default-server-save")?.addEventListener("click", async (e) => {
          const btn = e.currentTarget as HTMLButtonElement;
          const server = input?.value.trim() ?? "";
          btn.disabled = true;
          setState("");
          try {
            if (!server) {
              await backend.setDefaultServer!("");
              setState("已清除默认协调服务器", "ok");
              toast("已清除默认协调服务器", "ok");
              await refresh();
              return;
            }
            let policy: NetworkCreationPolicy;
            try {
              policy = await backend.createPolicy({ server });
            } catch (err) {
              setState(`无法连接协调服务器：${String(err).replace(/^Error:\s*/, "")}`, "err");
              return;
            }
            if (policy.mode === "disabled") {
              setState("该服务器未开放创建网络权限", "err");
              return;
            }
            let needsCode = false;
            if (policy.mode === "code") {
              needsCode = true;
              let errorText = "";
              for (;;) {
                const code = await promptCreateCode(server, {
                  title: "验证创建验证码",
                  confirmText: "验证",
                  hint: "要求创建验证码；请输入管理员提供的验证码。",
                  errorText,
                });
                if (code === null) {
                  setState("未验证验证码，默认协调服务器未保存", "warn");
                  return;
                }
                try {
                  await backend.verifyCreateCode({ server, code });
                  break;
                } catch {
                  errorText = "验证码无效，请重新输入";
                }
              }
            }
            await backend.setDefaultServer!(server);
            setState(needsCode ? "默认协调服务器已保存，验证码已记住" : "默认协调服务器已保存", "ok");
            toast("默认协调服务器已保存", "ok");
            await refresh();
          } catch (err) {
            setState(`保存失败：${String(err).replace(/^Error:\s*/, "")}`, "err");
          } finally {
            btn.disabled = false;
          }
        });
      }

      body.querySelector("#s-start-daemon")?.addEventListener("click", async () => {
        msg.className = "msg";
        msg.textContent = "正在启动…";
        try {
          await backend.ensureDaemon();
          msg.className = "msg ok";
          msg.textContent = "后台服务已就绪";
          await refresh();
          const row = body.querySelector("#s-daemon-row");
          if (row) row.innerHTML = '<span class="live-dot ok">后台服务: 运行中</span>';
        } catch (e) {
          msg.className = "msg"; msg.textContent = String(e);
        }
      });
    },
  });
}

/* ── Status tab ───────────────────────────────────────────────── */
/* ── Path monitor ─────────────────────────────────────────────── */
function fmtSpeed(bytesPerSec?: number): string {
  const n = Math.max(0, bytesPerSec || 0);
  if (n < 1024) return `${n.toFixed(0)} B/s`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB/s`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB/s`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(1)} GB/s`;
}

function fmtAgo(sec?: number): string {
  if (typeof sec !== "number" || sec < 0) return "未知";
  if (sec < 2) return "刚刚";
  if (sec < 60) return `${sec} 秒前`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`;
  return `${Math.floor(sec / 3600)} 小时前`;
}

function directKindLabel(pd?: PeerDirect): string {
  const kind = (pd?.kind || "").toLowerCase();
  if (kind === "lan") return "LAN";
  if (kind === "ipv6") return "IPv6";
  if (kind === "public") return "Public";
  const addr = pd?.addr || pd?.lan || pd?.ipv6 || pd?.public || "";
  if (addr.includes(":")) return "IPv6";
  if (/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(addr)) return "LAN";
  return addr ? "Public" : "";
}

function effectivePath(pd: PeerDirect | undefined, relayReady: boolean): string {
  const path = pd?.path || "relay";
  if ((path === "discovering" || path === "probing") && relayReady) {
    const last = pd?.lastRecvSec;
    // A direct probe that has produced no peer traffic for the daemon's
    // 30s fallback window is stale; relay is the path actually in use.
    if (typeof last === "number" && last > 30) return "relay";
  }
  return path;
}

function pathBadge(pd: PeerDirect | undefined, relayReady: boolean): string {
  const path = effectivePath(pd, relayReady);
  if (path === "direct") {
    const kind = directKindLabel(pd);
    return `<span class="path-badge direct">直连${kind ? ` · ${esc(kind)}` : ""}</span>`;
  }
  if (path === "probing") return `<span class="path-badge probing">${pd?.probeReady ? "验证直连中" : "打洞中"}</span>`;
  if (path === "discovering") return `<span class="path-badge discovering">发现中</span>`;
  if (path === "relay") return `<span class="path-badge relay">中继</span>`;
  return `<span class="path-badge unknown">未知</span>`;
}

function pathAddr(pd?: PeerDirect): string {
  return pd?.addr || pd?.public || pd?.ipv6 || pd?.lan || "-";
}

function pathPeerRow(p: NetNode, pd: PeerDirect | undefined, relayReady: boolean): string {
  const last = typeof pd?.lastRecvSec === "number"
    ? `最后活跃 ${fmtAgo(pd.lastRecvSec)}`
    : "暂无活跃记录";
  return `<div class="path-peer">
    <div class="path-peer-main">
      <div class="path-peer-name">${deviceLabel(p)}</div>
      <div class="path-peer-meta">
        <span>虚拟 IP <code>${esc(p.ip || "-")}</code></span>
        <span>ID <code>${esc(p.id.slice(0, 8))}</code></span>
      </div>
    </div>
    <div class="path-peer-side">
      ${pathBadge(pd, relayReady)}
      <code class="path-peer-addr">${esc(pathAddr(pd))}</code>
      <span class="path-peer-last">${esc(last)}</span>
    </div>
  </div>`;
}

function isPrivateIPv4(ip: string): boolean {
  const s = String(ip || "").trim().replace(/^::ffff:/i, "");
  return /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(s);
}

function isLocalSubnetAddress(ip: string): boolean {
  const host = ip.trim().replace(/^::ffff:/i, "").split(":")[0];
  const probe = ipv4ToInt(host);
  if (probe === null) return false;
  for (const n of status?.networks ?? []) {
    for (const cidr of n.relayPath?.localSubnets ?? []) {
      const [base, bitsRaw] = String(cidr).trim().split("/");
      const baseInt = ipv4ToInt(base);
      const bits = bitsRaw === undefined ? 32 : Number(bitsRaw);
      if (baseInt === null || !Number.isInteger(bits) || bits < 0 || bits > 32) continue;
      const mask = bits === 0 ? 0 : (bits === 32 ? 0xffffffff : ((0xffffffff << (32 - bits)) >>> 0));
      if (((probe & mask) >>> 0) === ((baseInt & mask) >>> 0)) return true;
    }
  }
  return false;
}

function isPublicEndpoint4(ep?: string): boolean {
  const s = String(ep || "").trim();
  if (!s) return false;
  return !isPrivateIPv4(s) && !isLocalSubnetAddress(s) && !/^(127\.|169\.254\.|0\.)/.test(s);
}

function hasCGNAT(): boolean {
  return (status?.natMapping?.mappings ?? []).some((m) => isPrivateIPv4(m.externalIp));
}

function pathMonitorHTML(n: NetInfo, r?: PeersResp, includeHead = true): { html: string; direct: number; relay: number; probing: number } {
  const self = r?.self;
  const selfIp = n.ip || self?.ip || "-";
  const nat = n.relayPath?.natType || self?.natType || "unknown";
  const directMap: Record<string, PeerDirect> = n.relayPath?.peerDirect ?? {};
  const relayReady = (n.relayPath?.relayReady ?? 0) > 0;
  const peers = r?.peers ?? [];
  let direct = 0;
  let relay = 0;
  let probing = 0;
  for (const p of peers) {
    const path = effectivePath(directMap[p.id], relayReady);
    if (path === "direct") direct++;
    else if (path === "relay") relay++;
    else probing++;
  }
  const p2p = direct > 0
    ? `<div class="path-p2p-banner"><span class="path-p2p-icon">↯</span><div><b>当前已建立 P2P 直连</b><span>${direct} 个节点正在通过直连传输，延迟更低。</span></div></div>`
    : "";
  const peerHTML = !r
    ? `<div class="path-empty">${peerErrors[n.networkId] ? "该网络已失效或加载失败" : "正在获取成员信息…"}</div>`
    : peers.length
      ? peers.map((p) => pathPeerRow(p, directMap[p.id], relayReady)).join("")
      : `<div class="path-empty">当前网络暂无其他节点。分享邀请链接或授权码即可组网。</div>`;
  const headHTML = includeHead
    ? `<div class="path-net-head">
        <div>
          <div class="path-net-name">${esc(n.name || n.networkId)}</div>
          <div class="path-net-id">${esc(n.networkId)}</div>
        </div>
        ${direct > 0 ? `<span class="path-p2p-pill">P2P ${direct}</span>` : ""}
      </div>`
    : "";
  const cgnatHTML = hasCGNAT()
    ? `<div class="path-cgnat-banner"><span class="path-cgnat-icon">!</span><div><b>检测到您的网络处于运营商多层 NAT（CGNAT）下</b><span>P2P 直连受限，已自动为您分配中继节点保证连通性。</span></div></div>`
    : "";
  return {
    html: `<div class="path-net">
      ${headHTML}
      ${cgnatHTML}
      <div class="path-self">
        <div class="path-self-row">
          <span class="path-label">本机 TUN IP</span>
          <code class="path-ip">${esc(selfIp)}</code>
          <span class="path-nat">NAT 类型 <b>${esc(nat)}</b></span>
        </div>
      </div>
      ${p2p}
      <div class="path-peers">${peerHTML}</div>
    </div>`,
    direct,
    relay,
    probing,
  };
}

function cgnatCompactHTML(): string {
  if (!hasCGNAT()) return "";
  return `<details class="cgnat-compact" data-detail-keep-open="cgnat">
    <summary><span class="cgnat-mark">!</span><span class="cgnat-text">检测到运营商多层 NAT（CGNAT），已启用中继保障连通</span><svg class="warn-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" width="14" height="14" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg></summary>
    <p>P2P 直连受限，客户端已自动选择中继路径；如需直连，请检查路由器 NAT 类型或 IPv6 连通性。</p>
  </details>`;
}

function memberPathBadge(n: NetInfo, nd: NetNode, isSelf: boolean): string {
  if (isSelf) return '<span class="pill off">本机</span>';
  const directMap: Record<string, PeerDirect> = n.relayPath?.peerDirect ?? {};
  const relayReady = (n.relayPath?.relayReady ?? 0) > 0;
  return pathBadge(directMap[nd.id], relayReady);
}

/* ── Network detail view ──────────────────────────────────────── */
function networkRole(n: NetInfo): string {
  // The live peer snapshot reflects ownership transfers immediately. The
  // local status owner flag can be stale until Info() reconciles it, so use
  // the fresh member-safe role first when available.
  const self = peerDetails[n.networkId]?.self;
  const liveRole = String(self?.role || "").trim().toLowerCase();
  if (liveRole) return liveRole === "owner" || liveRole === "admin" ? liveRole : "member";
  if (n.owner) return "owner";
  const role = String(n.role || "member").trim().toLowerCase();
  return role === "owner" || role === "admin" ? role : "member";
}

function canManageNetwork(n: NetInfo): boolean {
  const r = networkRole(n);
  return r === "owner" || r === "admin";
}

function isNetworkOwner(n: NetInfo): boolean {
  return networkRole(n) === "owner";
}

function lastActiveLabel(pd: PeerDirect | undefined, online: boolean): string {
  const sec = pd?.lastRecvSec;
  if (typeof sec !== "number" || sec < 0) return "暂无活跃记录";
  if (!online && sec < 2) return "最后活跃 1 秒前";
  return `最后活跃 ${fmtAgo(sec)}`;
}

function pendingBannersHTML(nid: string, pending: NetInfoDetail["pending"]): string {
  if (!pending?.length) return "";
  // A device can retry while an older request is still pending. Keep only the
  // newest request per device so the owner sees one row per physical device.
  const latest = new Map<string, NonNullable<NetInfoDetail["pending"]>[number]>();
  for (const p of pending) {
    const key = p.deviceId || p.publicKey || p.id;
    const cur = latest.get(key);
    if (!cur || String(p.createdAt || "") > String(cur.createdAt || "")) latest.set(key, p);
  }
  return [...latest.values()].map((p) => {
    const label = p.deviceName || displayDeviceID(p.deviceId) || p.publicKey.slice(0, 12);
    return `<div class="pending-request-banner" data-notify-nid="${esc(nid)}" data-notify-request="${esc(p.id)}" data-notify-kind="network-approval">
      <span class="pending-request-mark">!</span>
      <span class="pending-request-text"><b>${esc(label)}</b> 请求加入网络，等待你的批准</span>
      <span class="pending-request-actions">
        <button type="button" class="btn ghost sm" data-pending-deny="${esc(p.id)}" data-pending-nid="${esc(nid)}">拒绝</button>
        <button type="button" class="btn sm" data-pending-approve="${esc(p.id)}" data-pending-nid="${esc(nid)}">批准</button>
      </span>
    </div>`;
  }).join("");
}


function subnetRouteSummaryHTML(n: NetInfo, r: PeersResp | undefined, routes: RelayRoute[] | undefined): string {
  const canManage = canManageNetwork(n);
  const configured = routes ?? [];
  const list = canManage ? configured : configured.filter((rt) => rt.status === "active");
  if (!list.length && !canManage) return "";

  const nodes = new Map<string, NetNode>();
  if (r?.self) nodes.set(r.self.id, r.self);
  for (const nd of r?.peers ?? []) nodes.set(nd.id, nd);
  for (const nd of ownerInfo[n.networkId]?.nodes ?? []) {
    if (!nodes.has(nd.id)) nodes.set(nd.id, nd as NetNode);
  }

  const directMap: Record<string, PeerDirect> = n.relayPath?.peerDirect ?? {};
  const relayReady = (n.relayPath?.relayReady ?? 0) > 0;
  const connected = n.active === true && n.serverState !== "gone";
  const arrow = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 12h15"/><path d="m13 6 6 6-6 6"/></svg>';
  const cross = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg>';

  const rows = list.map((rt) => {
    const nd = nodes.get(rt.targetNodeId);
    const isSelf = !!r?.self?.id && rt.targetNodeId === r.self.id;
    const online = connected && (isSelf || !!nd?.online);
    let state: "direct" | "relay" | "no-relay" | "offline" | "disabled" | "self" | "local-conflict" | "pending" | "error";
    let label: string;

    if (rt.enabled === false) {
      state = "disabled";
      label = "已关闭路由";
    } else if (rt.localState === "self") {
      state = "self";
      label = rt.localReason || "本机即该网段网关，无需安装隧道路由";
    } else if (rt.localState === "local-conflict" || rt.localState === "local-conflict-forced") {
      state = "local-conflict";
      label = rt.localReason || "与本地局域网冲突，已跳过";
    } else if (rt.status === "error") {
      state = "error";
      label = rt.lastError || "路由配置异常";
    } else if (!online) {
      state = "offline";
      label = connected ? "节点离线" : "当前网络未连接";
    } else if (!nd) {
      state = "offline";
      label = "节点信息不可用";
    } else if (!nd.allowRelay || nd.relayError) {
      state = "no-relay";
      label = nd.relayError ? `中继网关不可用：${nd.relayError}` : "节点未允许成为中继网关";
    } else if (rt.status === "pending") {
      state = "pending";
      label = rt.lastError || "等待目标设备确认路由";
    } else {
      const path = effectivePath(directMap[rt.targetNodeId], relayReady);
      if (path === "direct") {
        state = "direct";
        label = "与节点直连路由";
      } else if (path === "relay") {
        state = "relay";
        label = "与节点中继路由";
      } else {
        state = "relay";
        label = directMap[rt.targetNodeId]?.probeReady ? "正在验证直连，当前使用中继" : "正在尝试直连，当前使用中继";
      }
    }

    const targetIsSelf = !!r?.self?.id && rt.targetNodeId === r.self.id;
    const nodeName = nd ? (selfAwareDeviceName(nd, targetIsSelf) || (nd.id || rt.targetNodeId).slice(0, 8)) : rt.targetNodeId.slice(0, 8);
    const nodeTitle = nd ? (selfAwareDeviceName(nd, targetIsSelf) || nd.id || rt.targetNodeId) : rt.targetNodeId;
    const icon = state === "direct" || state === "relay" || state === "self" || state === "local-conflict" ? arrow : cross;
    const localSkipped = state === "self" || state === "local-conflict";
    const inactive = rt.enabled === false || localSkipped || state === "offline" || state === "no-relay";
    return `<div class="subnet-route-row${inactive ? " inactive" : ""}">
      <span class="subnet-route-node" title="${esc(nodeTitle)}">${esc(nodeName)}</span>
      <span class="subnet-route-state ${state}" role="img" aria-label="${esc(label)}" title="${esc(label)}">${icon}</span>
      <code class="subnet-route-cidr" title="${esc(rt.domain || rt.cidr)}">${esc(rt.domain || rt.cidr)}</code>
      <label class="switch subnet-route-switch" title="${localSkipped ? esc(label) : "启用 / 停用该路由"}">
        <input type="checkbox" aria-label="启用路由 ${esc(rt.domain ? `域名 ${rt.domain}` : rt.cidr)}" data-route-toggle="1" data-route-nid="${esc(n.networkId)}" data-route-cidr="${esc(relayRouteKey(rt))}" ${rt.enabled !== false ? "checked" : ""} ${state === "self" ? "disabled" : ""} />
        <span class="slider"></span>
      </label>
    </div>`;
  }).join("");

  const config = canManage
    ? `<button type="button" class="btn ghost sm detail-action-label" data-subnet-route-config title="管理目标路由" aria-label="管理目标路由">${ICON_CONFIG}<span>配置</span></button>`
    : "";
  const emptyText = canManage ? "暂未配置任何目标路由，请点击右上角按钮配置" : "暂无已生效目标路由";
  const actions = config ? `<div class="detail-head-actions">${config}</div>` : "";
  return detailCardHTML({
    card: "subnet",
    title: "目标路由",
    hint: `${list.length} 条`,
    actions,
    body: `<div class="subnet-route-list">${rows || `<div class="subnet-route-empty">${emptyText}</div>`}</div>`,
  });
}


function onlineFirst<T>(list: T[], isOnline: (item: T) => boolean): T[] {
  return list
    .map((item, index) => ({ item, index }))
    .sort((a, b) => {
      const aOnline = isOnline(a.item) ? 0 : 1;
      const bOnline = isOnline(b.item) ? 0 : 1;
      return aOnline - bOnline || a.index - b.index;
    })
    .map((entry) => entry.item);
}

function sortMemberList(list: NetNode[], self: NetNode | undefined, connected: boolean): NetNode[] {
  const isSelf = (nd: NetNode) => !!self && nd.id === self.id;
  const isOnline = (nd: NetNode) => isSelf(nd) || (connected && !!nd.online);
  return list.slice().sort((a, b) => {
    const aSelf = isSelf(a) ? 0 : 1;
    const bSelf = isSelf(b) ? 0 : 1;
    if (aSelf !== bSelf) return aSelf - bSelf;
    const aOnline = isOnline(a) ? 0 : 1;
    const bOnline = isOnline(b) ? 0 : 1;
    if (aOnline !== bOnline) return aOnline - bOnline;
    return String(a.id).localeCompare(String(b.id));
  });
}

function screenShareButtonsHTML(_n: NetInfo, _r: PeersResp | undefined, _nd: NetNode, _isSelf: boolean): string {
  return "";
}

type NativeScreenSharePending = { nodeId: string; deviceName?: string };
type NativeScreenShareViewer = { nodeId: string; deviceName?: string };
type NativeScreenShareState = {
  available: boolean;
  running: boolean;
  nid: string;
  requireApproval: boolean;
  pending: NativeScreenSharePending[];
  viewers: NativeScreenShareViewer[];
};

let nativeScreenShareState: NativeScreenShareState = {
  available: false,
  running: false,
  nid: "",
  requireApproval: false,
  pending: [],
  viewers: [],
};
let screenShareClosingNid = "";
let screenShareHideNid = "";
let screenShareHideUntil = 0;
let screenShareRequestsByNid: Record<string, ScreenShareRequestsResp> = {};
let screenShareRequestPolling = false;
const screenShareRequestSeq: Record<string, number> = {};
const screenShareRequestProcessing = new Map<string, number>();
const SCREEN_SHARE_REQUEST_PROCESSING_TTL = 60_000;

function requestProcessingKey(nid: string, requestId: string): string {
  return `${nid}|${requestId}`;
}

function markScreenShareRequestProcessing(nid: string, requestId: string): void {
  screenShareRequestProcessing.set(requestProcessingKey(nid, requestId), Date.now());
}

function clearScreenShareRequestProcessing(nid: string, requestId?: string): void {
  if (requestId) {
    screenShareRequestProcessing.delete(requestProcessingKey(nid, requestId));
    return;
  }
  const prefix = `${nid}|`;
  for (const key of Array.from(screenShareRequestProcessing.keys())) {
    if (key.startsWith(prefix)) screenShareRequestProcessing.delete(key);
  }
}

function isScreenShareRequestProcessing(nid: string, requestId: string): boolean {
  const key = requestProcessingKey(nid, requestId);
  const at = screenShareRequestProcessing.get(key);
  if (at === undefined) return false;
  if (Date.now() - at > SCREEN_SHARE_REQUEST_PROCESSING_TTL) {
    screenShareRequestProcessing.delete(key);
    return false;
  }
  return true;
}

function removeIncomingScreenShareRequest(nid: string, requestId: string): void {
  const cur = screenShareRequestsByNid[nid];
  if (cur) {
    screenShareRequestsByNid[nid] = { ...cur, incoming: (cur.incoming ?? []).filter((r) => r.id !== requestId) };
  }
}

function refreshScreenShareRequests(): void {
  if (!backend.screenShareRequests || !status) return;
  const nets = (status.networks ?? []).filter((n) => n.active !== false && n.serverState !== "gone");
  if (!nets.length) return;
  if (screenShareRequestPolling) return;
  screenShareRequestPolling = true;
  void Promise.all(nets.map(async (net) => {
    const seq = (screenShareRequestSeq[net.networkId] || 0) + 1;
    screenShareRequestSeq[net.networkId] = seq;
    try {
      const resp = await backend.screenShareRequests!(net.networkId);
      if (screenShareRequestSeq[net.networkId] !== seq) return;
      const incoming = (resp.incoming ?? []).filter((r) => !isScreenShareRequestProcessing(net.networkId, r.id));
      // Once the target no longer reports an incoming request, the approval
      // (or denial/cancel) reached the server; release its local processing
      // guard so a later retry can show the request again if needed.
      const incomingIds = new Set((resp.incoming ?? []).map((r) => r.id));
      for (const key of Array.from(screenShareRequestProcessing.keys())) {
        if (!key.startsWith(`${net.networkId}|`)) continue;
        const reqId = key.slice(net.networkId.length + 1);
        if (!incomingIds.has(reqId)) screenShareRequestProcessing.delete(key);
      }
      const before = JSON.stringify(screenShareRequestsByNid[net.networkId] ?? null);
      const next: ScreenShareRequestsResp = { ...resp, incoming };
      screenShareRequestsByNid[net.networkId] = next;
      if (JSON.stringify(next) !== before && detailNid === net.networkId) {
        renderNetworkDetail();
      }
    } catch { /* transient daemon/network error */ }
  })).finally(() => { screenShareRequestPolling = false; });
}

async function approveIncomingScreenShareRequest(nid: string, requestId: string, approveRequestEl?: HTMLButtonElement | null): Promise<void> {
  if (!nid || !requestId) return;
  if (approveRequestEl) approveRequestEl.disabled = true;
  markScreenShareRequestProcessing(nid, requestId);
  removeIncomingScreenShareRequest(nid, requestId);
  if (detailNid === nid) renderNetworkDetail();
  try {
    await backend.approveScreenShareRequest?.({ nid, requestId });
    toast("已同意查看屏幕请求");
    if (detailNid === nid) renderNetworkDetail();
  } catch (e) {
    clearScreenShareRequestProcessing(nid, requestId);
    refreshScreenShareRequests();
    toast(`同意失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
  }
}

function screenShareRequestBannerHTML(nid: string): string {
  const incoming = (screenShareRequestsByNid[nid]?.incoming ?? [])
    .filter((req) => !isScreenShareRequestProcessing(nid, req.id));
  if (!incoming.length) return "";
  return incoming.map((req) => `<div class="pending-request-banner screen-share-request-banner" data-notify-nid="${esc(nid)}" data-notify-request="${esc(req.id)}" data-notify-kind="screen-share-request">
    <span class="pending-request-mark">!</span>
    <span class="pending-request-text"><b>${esc(req.requesterName || req.requesterNodeId)}</b> 请求查看你的屏幕</span>
    <span class="pending-request-actions">
      <button type="button" class="btn ghost sm" data-share-request-deny="${esc(req.id)}" data-share-request-nid="${esc(nid)}">拒绝</button>
      ${isAndroidClient() ? `<button type="button" class="btn sm" data-share-request-approve="${esc(req.id)}" data-share-request-nid="${esc(nid)}">同意</button>` : `<span class="hint">此设备暂不支持共享屏幕</span>`}
    </span>
  </div>`).join("");
}

function refreshNativeScreenShareState(): boolean {
  const before = JSON.stringify(nativeScreenShareState);
  const prev = nativeScreenShareState;
  const bridge = (globalThis as any).SnetAndroid;
  if (!isAndroidClient() || !bridge || typeof bridge.getScreenShareState !== "function") {
    nativeScreenShareState = { available: false, running: false, nid: "", requireApproval: false, pending: [], viewers: [] };
    return JSON.stringify(nativeScreenShareState) !== before;
  }
  try {
    const raw = bridge.getScreenShareState();
    const obj = typeof raw === "string" ? JSON.parse(raw) : raw;
    const pending: NativeScreenSharePending[] = [];
    if (Array.isArray(obj?.pending)) {
      for (const item of obj.pending) {
        const nodeId = String(item?.nodeId || item?.viewerId || "").trim();
        if (!nodeId) continue;
        pending.push({ nodeId, deviceName: String(item?.deviceName || "") });
      }
    }
    const viewers: NativeScreenShareViewer[] = [];
    if (Array.isArray(obj?.viewers)) {
      for (const item of obj.viewers) {
        const nodeId = String(item?.nodeId || item?.viewerId || "").trim();
        if (!nodeId) continue;
        viewers.push({ nodeId, deviceName: String(item?.deviceName || "") });
      }
    }
    const next: NativeScreenShareState = {
      available: true,
      running: !!obj?.running,
      nid: String(obj?.nid || ""),
      requireApproval: !!obj?.requireApproval,
      pending,
      viewers,
    };
    if (next.running) {
      if (screenShareHideNid && screenShareHideNid === next.nid) screenShareHideNid = "";
      if (!prev.running && screenShareClosingNid && screenShareClosingNid === next.nid) screenShareClosingNid = "";
    } else if (prev.running && prev.nid) {
      // Transition to stopped: keep a short local suppression so stale peers
      // snapshots cannot make the banner reappear while the stop propagates.
      screenShareHideNid = prev.nid;
      screenShareHideUntil = Date.now() + 8000;
      if (screenShareClosingNid === prev.nid) screenShareClosingNid = "";
    }
    nativeScreenShareState = next;
    return JSON.stringify(next) !== before;
  } catch {
    nativeScreenShareState = { available: false, running: false, nid: "", requireApproval: false, pending: [], viewers: [] };
    return JSON.stringify(nativeScreenShareState) !== before;
  }
}

function activeLocalScreenShare(): { nid: string; networkName: string; deviceName: string } | null {
  if (isAndroidClient() && nativeScreenShareState.available && nativeScreenShareState.running && nativeScreenShareState.nid) {
    const nid = nativeScreenShareState.nid;
    const net = (status?.networks ?? []).find((n) => n.networkId === nid);
    const peer = peerDetails[nid];
    const deviceName = peer?.screenShare?.sharerName || (peer?.self ? (selfAwareDeviceName(peer.self, true) || localDeviceName()) : localDeviceName()) || "本机";
    return { nid, networkName: net?.name || nid, deviceName };
  }
  for (const net of status?.networks ?? []) {
    const r = peerDetails[net.networkId];
    const share = r?.screenShare;
    const selfId = r?.self?.id || "";
    if (share && selfId && share.sharerNodeId === selfId) {
      return { nid: net.networkId, networkName: net.name || net.networkId, deviceName: share.sharerName || localDeviceName() || "本机" };
    }
  }
  return null;
}

function pendingScreenShareApproval(): { nid: string; pending: NativeScreenSharePending[] } | null {
  if (isAndroidClient() && nativeScreenShareState.available && nativeScreenShareState.running && nativeScreenShareState.nid) {
    return { nid: nativeScreenShareState.nid, pending: nativeScreenShareState.pending };
  }
  for (const net of status?.networks ?? []) {
    const r = peerDetails[net.networkId];
    const share = r?.screenShare;
    const selfId = r?.self?.id || "";
    if (!share || !selfId || share.sharerNodeId !== selfId) continue;
    const pending = (share.pendingViewers ?? []).map((p) => ({ nodeId: p.nodeId, deviceName: p.deviceName || "" }));
    if (pending.length) return { nid: net.networkId, pending };
  }
  return null;
}

function screenShareApprovalBannerHTML(nid: string, r: PeersResp | undefined): string {
  const data = pendingScreenShareApproval();
  if (!data || data.nid !== nid || !data.pending.length) return "";
  return data.pending.map((p) => {
    const label = p.deviceName || p.nodeId;
    return `<div class="pending-request-banner screen-share-approval-banner" data-notify-nid="${esc(nid)}" data-notify-request="${esc(p.nodeId)}" data-notify-kind="screen-share-viewer">
      <span class="pending-request-mark">!</span>
      <span class="pending-request-text"><b>${esc(label)}</b> 请求观看你的屏幕，等待你的批准</span>
      <span class="pending-request-actions">
        <button type="button" class="btn ghost sm" data-share-deny="${esc(nid)}" data-viewer-node="${esc(p.nodeId)}">拒绝</button>
        <button type="button" class="btn sm" data-share-approve="${esc(nid)}" data-viewer-node="${esc(p.nodeId)}">同意</button>
      </span>
    </div>`;
  }).join("");
}

function screenShareActiveBannerHTML(nid: string, n: NetInfo, r: PeersResp | undefined): string {
  if (!isAndroidClient()) return "";
  if (screenShareClosingNid === nid) {
    return `<div class="pending-request-banner screen-share-active-banner is-closing">
      <span class="pending-request-mark screen-share-active-mark">●</span>
      <span class="pending-request-text">正在关闭屏幕共享…</span>
      <span class="pending-request-actions">
        <button type="button" class="btn sm" disabled>关闭中…</button>
      </span>
    </div>`;
  }
  if (screenShareHideNid === nid) {
    if (Date.now() < screenShareHideUntil) return "";
    screenShareHideNid = "";
  }
  const active = activeLocalScreenShare();
  if (!active || active.nid !== nid) return "";
  const netName = n.name || active.networkName || nid;
  let viewers: NativeScreenShareViewer[] = [];
  if (nativeScreenShareState.available && nativeScreenShareState.running && nativeScreenShareState.nid === nid) {
    viewers = nativeScreenShareState.viewers;
  } else if (r?.screenShare) {
    viewers = (r.screenShare.viewers ?? []).map((v) => ({ nodeId: v.nodeId, deviceName: v.deviceName || "" }));
  }
  const viewerNames = viewers.map((v) => v.deviceName || v.nodeId).filter(Boolean);
  const watchingText = viewerNames.length
    ? ` · 当前观看 ${viewerNames.length} 人：${viewerNames.join("、")}`
    : " · 暂无成员观看";
  return `<div class="pending-request-banner screen-share-active-banner">
    <span class="pending-request-mark screen-share-active-mark">●</span>
    <span class="pending-request-text">正在共享屏幕：<b>${esc(active.deviceName)}</b>${netName ? ` · ${esc(netName)}` : ""}${esc(watchingText)}</span>
    <span class="pending-request-actions">
      <button type="button" class="btn sm" data-stop-share="${esc(nid)}" data-share-self="1">立即停止</button>
    </span>
  </div>`;
}

function handleNativeScreenShareEvent(payload?: unknown): void {
  let ev: any = payload;
  if (typeof payload === "string") {
    try { ev = JSON.parse(payload); } catch { ev = null; }
  }
  refreshNativeScreenShareState();
  if (ev?.kind === "start-failed" && ev.reason) {
    clearScreenShareRequestProcessing(ev.nid || detailNid || "");
    refreshScreenShareRequests();
    toast(String(ev.reason), "err");
  }
  if (ev?.kind === "request-approval-cancelled" || ev?.kind === "request-approval-failed") {
    clearScreenShareRequestProcessing(String(ev.nid || detailNid || ""), String(ev.requestId || ""));
    refreshScreenShareRequests();
    if (ev.reason) toast(String(ev.reason), "err");
  }
  if (ev?.kind === "request-approved") {
    refreshScreenShareRequests();
  }
  if (detailNid) renderNetworkDetail();
}
(globalThis as any).snetOnScreenShareEvent = handleNativeScreenShareEvent;

/* ── Peer-to-peer file transfer ─────────────────────────────── */
const fileTransferListsByNid: Record<string, FileTransferListResp> = {};
const fileTransferSeq: Record<string, number> = {};
const fileTransferBaseline = new Set<string>();
const fileTransferKnownPending = new Set<string>();
const fileTransferAutoSendTried = new Set<string>();
const fileTransferAutoSendAt: Record<string, number> = {};
const fileTransferAutoSendNotified = new Set<string>();
const fileTransferActionBusy = new Set<string>();
let fileTransferPolling = false;
let fileTransferCenterNid: string | null = null;
let fileTransferConfigState: FileTransferConfig | null = null;
let lastFileTransferCenterListHTML = "";

type FileTransferCompletion = {
  nid: string;
  incoming: boolean;
  peerNodeId: string;
  sessionId: string;
  transfers: FileTransfer[];
  current: FileTransfer | null;
};
const fileTransferCompletions = new Map<string, FileTransferCompletion>();
const fileTransferDismissedTransfers = new Set<string>();
const fileTransferContinueBusy = new Set<string>();
const fileTransferOpenDirBusy = new Set<string>();

function fileTransferCompletionKey(nid: string, incoming: boolean, peerNodeId: string): string {
  return `${nid}|${incoming ? "in" : "out"}|${peerNodeId}`;
}

function fileTransferTransferKey(nid: string, id: string): string {
  return `${nid}|${id}`;
}

function fileTransferPeerId(tr: FileTransfer, incoming: boolean): string {
  return incoming ? tr.senderNodeId : tr.receiverNodeId;
}

function fileTransferSavedLocation(tr: FileTransfer): string {
  const dir = String(tr.saveDir || "").trim();
  if (dir) return dir;
  return String((tr.localPaths ?? []).find((p) => !!String(p || "").trim()) || "").trim();
}

function fileTransferLatestCompleted(session: FileTransferCompletion): FileTransfer | null {
  return session.transfers.length ? session.transfers[session.transfers.length - 1] : null;
}

function fileTransferTerminalStatus(status: string): boolean {
  return status === "failed" || status === "declined" || status === "cancelled" || status === "expired";
}

function fileTransferRecordTerminalStatus(status: string): boolean {
  return status === "completed" || fileTransferTerminalStatus(status);
}

function fileTransferTerminalReason(tr: FileTransfer): string {
  const parts: string[] = [];
  for (const raw of [tr.error, tr.reason]) {
    const text = String(raw || "").trim();
    if (text && !parts.includes(text)) parts.push(text);
  }
  return parts.join(" · ");
}

function fileTransferSessionFiles(session: FileTransferCompletion): Array<{ name: string; size: number }> {
  const out: Array<{ name: string; size: number }> = [];
  for (const tr of session.transfers) {
    for (const f of tr.files ?? []) out.push({ name: f.name, size: f.size });
  }
  if (session.current) {
    for (const f of session.current.files ?? []) out.push({ name: f.name, size: f.size });
  }
  return out;
}

function fileTransferHeartbeatById(nid: string, transferId: string): void {
  if (!backend.fileTransferSessionHeartbeat || !nid || !transferId) return;
  void backend.fileTransferSessionHeartbeat({ nid, transferId }).catch(() => {});
}

function heartbeatFileTransferSession(session: FileTransferCompletion): void {
  if (!session.incoming) return;
  const id = session.current?.id || fileTransferLatestCompleted(session)?.id || "";
  fileTransferHeartbeatById(session.nid, id);
}

async function heartbeatFileTransferSessions(): Promise<void> {
  for (const session of fileTransferCompletions.values()) {
    if (!session.incoming) continue;
    const id = session.current?.id || fileTransferLatestCompleted(session)?.id || "";
    if (!id || !backend.fileTransferSessionHeartbeat) continue;
    try { await backend.fileTransferSessionHeartbeat({ nid: session.nid, transferId: id }); } catch { /* best effort */ }
  }
}

function updateFileTransferCompletion(nid: string, tr: FileTransfer, incoming: boolean): boolean {
  if (!tr.id) return false;
  if (fileTransferDismissedTransfers.has(fileTransferTransferKey(nid, tr.id))) return false;
  const peerNodeId = fileTransferPeerId(tr, incoming);
  if (!peerNodeId) return false;
  const key = fileTransferCompletionKey(nid, incoming, peerNodeId);
  const existing = fileTransferCompletions.get(key);
  const explicitSession = String(tr.sessionId || "").trim();
  const sameSession = !!existing && (
    (explicitSession !== "" && explicitSession === existing.sessionId) ||
    (!!existing.current && existing.current.id === tr.id) ||
    existing.transfers.some((item) => item.id === tr.id)
  );

  if (tr.status === "completed") {
    const copy: FileTransfer = { ...tr };
    if (existing && sameSession) {
      const idx = existing.transfers.findIndex((item) => item.id === tr.id);
      let changed = false;
      if (idx >= 0) {
        if (JSON.stringify(existing.transfers[idx]) !== JSON.stringify(copy)) {
          existing.transfers[idx] = copy;
          changed = true;
        }
      } else {
        existing.transfers.push(copy);
        changed = true;
      }
      if (existing.current && existing.current.id === tr.id) {
        existing.current = null;
        changed = true;
      }
      if (changed && incoming) fileTransferHeartbeatById(nid, tr.id);
      return changed;
    }
    const sessionId = explicitSession || tr.id;
    fileTransferCompletions.set(key, {
      nid,
      incoming,
      peerNodeId,
      sessionId,
      transfers: [copy],
      current: null,
    });
    if (incoming) fileTransferHeartbeatById(nid, tr.id);
    return true;
  }

  if (tr.status === "pending" || tr.status === "accepted" || tr.status === "transferring") {
    if (!existing || !sameSession) return false;
    if (incoming && tr.status === "pending") return false;
    const copy: FileTransfer = { ...tr };
    if (existing.current && JSON.stringify(existing.current) === JSON.stringify(copy)) return false;
    existing.current = copy;
    if (incoming && tr.status !== "pending") fileTransferHeartbeatById(nid, tr.id);
    return true;
  }

  if (tr.status === "failed" || tr.status === "declined" || tr.status === "cancelled" || tr.status === "expired") {
    const copy: FileTransfer = { ...tr };
    const matchesExisting = !!existing && (
      (!!existing.current && existing.current.id === tr.id) ||
      (explicitSession !== "" && explicitSession === existing.sessionId)
    );
    if (existing && matchesExisting) {
      if (existing.current && JSON.stringify(existing.current) === JSON.stringify(copy)) return false;
      existing.current = copy;
      return true;
    }
    const sessionId = explicitSession || tr.id;
    const keepCompleted = existing && explicitSession !== "" && existing.sessionId === sessionId ? existing.transfers : [];
    fileTransferCompletions.set(key, {
      nid,
      incoming,
      peerNodeId,
      sessionId,
      transfers: keepCompleted,
      current: copy,
    });
    return true;
  }
  return false;
}

function fileTransferTransferInOpenSession(nid: string, tr: FileTransfer, incoming: boolean): boolean {
  const session = fileTransferCompletions.get(fileTransferCompletionKey(nid, incoming, fileTransferPeerId(tr, incoming)));
  if (!session) return false;
  if (session.current && session.current.id === tr.id) return true;
  if (session.transfers.some((item) => item.id === tr.id)) return true;
  const explicitSession = String(tr.sessionId || "").trim();
  return explicitSession !== "" && explicitSession === session.sessionId &&
    (tr.status === "pending" || tr.status === "accepted" || tr.status === "transferring");
}

function closeFileTransferSession(key: string): void {
  const session = key ? fileTransferCompletions.get(key) : undefined;
  if (!session) return;
  for (const tr of session.transfers) fileTransferDismissedTransfers.add(fileTransferTransferKey(session.nid, tr.id));
  if (session.current) {
    fileTransferDismissedTransfers.add(fileTransferTransferKey(session.nid, session.current.id));
    for (const tr of session.transfers) fileTransferDismissedTransfers.add(fileTransferTransferKey(session.nid, tr.id));
  }
  const lastId = session.current?.id || fileTransferLatestCompleted(session)?.id || "";
  fileTransferCompletions.delete(key);
  if (backend.fileTransferSessionClose && lastId) {
    void backend.fileTransferSessionClose({ nid: session.nid, transferId: lastId }).catch(() => {});
  }
  syncFileTransferViews(session.nid);
}

function fileTransferCanOpenDirNow(): boolean {
  return !isAndroidClient() && fileTransferConfigState?.canOpenDir === true && !!backend.openFileTransferDir;
}

function fileTransferErrText(err: unknown): string {
  return String(err).replace(/^Error:\s*/, "");
}

function fileTransferNodeDisplayName(nid: string, nodeId: string): string {
  const r = peerDetails[nid];
  const self = r?.self;
  if (self && self.id === nodeId) {
    return selfAwareDeviceName(self, true) || localDeviceName() || nodeId;
  }
  const peer = r?.peers?.find((p) => p.id === nodeId);
  if (peer) {
    return selfAwareDeviceName(peer, false) || displayDeviceID(peer.deviceId) || nodeId;
  }
  const ownerNode = (ownerInfo[nid]?.nodes ?? []).find((nd) => nd.id === nodeId);
  if (ownerNode) {
    return ownerNode.deviceName || displayDeviceID(ownerNode.deviceId) || nodeId;
  }
  return nodeId;
}

function fileTransferBusyKey(nid: string, id: string, action: string): string {
  return `${nid}|${id}|${action}`;
}

function fileTransferStatusLabel(status: string, incoming: boolean): string {
  switch (status) {
    case "pending": return incoming ? "等待你接受" : "等待对方接受";
    case "accepted": return incoming ? "已接受，等待对方发送" : "对方已接受，准备发送";
    case "transferring": return incoming ? "正在接收" : "正在发送";
    case "completed": return "已完成";
    case "declined": return "已拒绝";
    case "cancelled": return "已取消";
    case "expired": return "已超时";
    case "failed": return "传输失败";
    default: return status;
  }
}

function fileTransferStatusPill(status: string): string {
  switch (status) {
    case "pending": return "warn";
    case "accepted":
    case "transferring": return "accent";
    case "completed": return "ok";
    case "failed": return "err";
    default: return "off";
  }
}

const fileTransferProgressSamples = new Map<string, { bytes: number; at: number }>();

function fileTransferAnnotateProgress(nid: string, tr: FileTransfer): FileTransfer {
  const copy: FileTransfer = { ...tr };
  const key = `${nid}|${tr.id}`;
  const active = tr.status === "transferring" || tr.status === "accepted";
  const done = Math.max(0, Number(tr.bytesDone) || 0);
  const total = Math.max(0, Number(tr.totalBytes) || 0);
  if (!active) {
    fileTransferProgressSamples.delete(key);
    delete copy.speedBps;
    delete copy.etaSeconds;
    return copy;
  }
  const now = Date.now();
  const prev = fileTransferProgressSamples.get(key);
  if (!prev) {
    fileTransferProgressSamples.set(key, { bytes: done, at: now });
    return copy;
  }
  const elapsed = now - prev.at;
  if (elapsed >= 400) {
    if (done > prev.bytes) {
      const bps = (done - prev.bytes) * 1000 / elapsed;
      if (bps > 0) {
        copy.speedBps = bps;
        if (tr.status === "transferring" && total > done) copy.etaSeconds = (total - done) / bps;
      }
    }
    if (done !== prev.bytes || elapsed >= 3000) fileTransferProgressSamples.set(key, { bytes: done, at: now });
  }
  return copy;
}

function fmtFileTransferEta(seconds?: number): string {
  const s = Number(seconds);
  if (!Number.isFinite(s) || s < 0) return "";
  if (s < 1) return "即将完成";
  if (s < 60) return `约 ${Math.ceil(s)} 秒`;
  if (s < 3600) return `约 ${Math.floor(s / 60)} 分 ${Math.ceil(s % 60)} 秒`;
  return `约 ${Math.floor(s / 3600)} 小时 ${Math.floor((s % 3600) / 60)} 分`;
}

function fileTransferProgressHTML(tr: FileTransfer): string {
  const total = Math.max(0, Number(tr.totalBytes) || 0);
  const done = Math.max(0, Number(tr.bytesDone) || 0);
  const active = tr.status === "transferring" || tr.status === "accepted" || tr.status === "completed" || (tr.status === "failed" && done > 0);
  if (!active) return "";
  const pct = total > 0 ? Math.min(100, Math.max(0, Math.round((done / total) * 100))) : (tr.status === "completed" ? 100 : 0);
  const retrying = !!tr.retrying && tr.status === "transferring";
  let label = "传输中";
  if (tr.status === "completed") label = tr.resumedFrom && tr.resumedFrom > 0 ? "传输完成（已恢复传输）" : "传输完成";
  else if (tr.status === "failed") label = tr.retryable ? "传输中断，可重试" : "传输中断";
  else if (tr.status === "accepted") label = "等待开始传输";
  else if (retrying) label = `正在重试（第 ${Math.max(1, Number(tr.retryCount) || 1)} 次）`;
  else if (tr.currentFile) label = "";
  const labelHTML = label
    ? esc(label)
    : `正在传输：<b data-i18n-ignore>${esc(tr.currentFile || "")}</b>`;
  const notes: string[] = [];
  if (retrying) {
    const waitMs = Number(tr.retryInMs) || 0;
    notes.push(waitMs > 0 ? `连接中断，${Math.max(1, Math.ceil(waitMs / 1000))} 秒后自动重试` : "连接中断，正在自动重试");
  } else if (tr.status === "transferring" && tr.resumedFrom && tr.resumedFrom > 0) {
    notes.push(`已恢复传输（从 ${fmtBytes(tr.resumedFrom)} 处继续）`);
  }
  if (tr.status === "failed" && tr.retryable && (Number(tr.retryCount) || 0) > 0) {
    notes.push(`已自动重试 ${Number(tr.retryCount)} 次`);
  }
  const speedParts: string[] = [];
  if (tr.status === "transferring" && tr.speedBps && tr.speedBps > 0) {
    speedParts.push(fmtSpeed(tr.speedBps));
    if (tr.etaSeconds && tr.etaSeconds > 0) {
      const eta = fmtFileTransferEta(tr.etaSeconds);
      if (eta) speedParts.push(`剩余 ${eta}`);
    }
  }
  const noteHTML = notes.length
    ? `<div class="file-transfer-progress-note">${notes.map((n) => `<span>${esc(n)}</span>`).join(" · ")}</div>`
    : "";
  return `<div class="file-transfer-progress${retrying ? " retrying" : ""}">
      <div class="file-transfer-progress-meta">
        <span class="file-transfer-progress-label">${labelHTML}</span>
        <span class="file-transfer-progress-bytes">${fmtBytes(done)} / ${fmtBytes(total)}${total > 0 ? ` · ${pct}%` : ""}${speedParts.length ? ` · ${esc(speedParts.join(" · "))}` : ""}</span>
      </div>
      <div class="file-transfer-progress-track" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${pct}"><span style="width:${pct}%"></span></div>
      ${noteHTML}
    </div>`;
}

function fileTransferFilesHTML(tr: FileTransfer): string {
  const files = tr.files ?? [];
  const max = 5;
  const items = files.slice(0, max).map((f) =>
    `<li><span class="ft-file-name" data-i18n-ignore title="${esc(f.name)}">${esc(f.name)}</span><span class="ft-file-size">${fmtBytes(f.size)}</span></li>`).join("");
  const more = files.length > max
    ? `<li class="ft-file-more">还有 ${files.length - max} 个文件</li>`
    : "";
  return items + more;
}

function fileTransferFilesBriefHTML(tr: FileTransfer): string {
  return fileTransferFilesBriefFromList(tr.files ?? []);
}

function fileTransferFilesBriefFromList(files: Array<{ name: string; size: number }>): string {
  if (!files.length) return "0 个文件";
  const first = `<span data-i18n-ignore>${esc(files[0].name)}</span>`;
  if (files.length === 1) return first;
  return `${first} 等 ${files.length} 个文件`;
}

function fileTransferSessionFilesHTML(session: FileTransferCompletion): string {
  const files = fileTransferSessionFiles(session);
  if (!files.length) return "";
  const max = 5;
  const items = files.slice(0, max).map((f) =>
    `<li><span class="ft-file-name" data-i18n-ignore title="${esc(f.name)}">${esc(f.name)}</span><span class="ft-file-size">${fmtBytes(f.size)}</span></li>`).join("");
  const more = files.length > max
    ? `<li class="ft-file-more">还有 ${files.length - max} 个文件</li>`
    : "";
  return `<ul class="file-transfer-files file-transfer-session-files">${items}${more}</ul>`;
}

function fileTransferItemActionsHTML(nid: string, tr: FileTransfer, incoming: boolean): string {
  const id = esc(tr.id);
  const n = esc(nid);
  const delBtn = fileTransferRecordTerminalStatus(tr.status)
    ? `<button type="button" class="btn danger ghost sm" data-ft-delete="${id}" data-ft-nid="${n}">删除记录</button>`
    : "";
  if (incoming) {
    if (tr.status === "pending") {
      return `<div class="file-transfer-item-actions">
          <button type="button" class="btn ghost sm" data-ft-decline="${id}" data-ft-nid="${n}">拒绝</button>
          <button type="button" class="btn sm" data-ft-accept="${id}" data-ft-nid="${n}">接受</button>
        </div>`;
    }
    if (tr.status === "accepted" || tr.status === "transferring") {
      return `<div class="file-transfer-item-actions"><button type="button" class="btn danger ghost sm" data-ft-cancel="${id}" data-ft-nid="${n}">取消传输</button></div>`;
    }
    return delBtn ? `<div class="file-transfer-item-actions">${delBtn}</div>` : "";
  }
  if (tr.status === "pending" || tr.status === "accepted" || tr.status === "transferring") {
    return `<div class="file-transfer-item-actions"><button type="button" class="btn danger ghost sm" data-ft-cancel="${id}" data-ft-nid="${n}">取消传输</button></div>`;
  }
  const retryBtn = tr.status === "failed" && tr.retryable
    ? `<button type="button" class="btn sm" data-ft-retry="${id}" data-ft-nid="${n}">重试</button>`
    : "";
  return retryBtn || delBtn ? `<div class="file-transfer-item-actions">${retryBtn}${delBtn}</div>` : "";
}

function fileTransferItemHTML(nid: string, tr: FileTransfer, incoming: boolean): string {
  const peerName = incoming ? (tr.senderName || tr.senderNodeId) : (tr.receiverName || tr.receiverNodeId);
  const statusLabel = fileTransferStatusLabel(tr.status, incoming);
  const reason = tr.error || tr.reason || "";
  const retryMeta = (Number(tr.retryCount) || 0) > 0
    ? `<div class="file-transfer-progress-note"><span>已自动重试 ${Number(tr.retryCount)} 次${tr.resumedFrom && tr.resumedFrom > 0 ? ` · 恢复位置 ${fmtBytes(tr.resumedFrom)}` : ""}</span></div>`
    : "";
  const reasonHTML = reason
    ? `<div class="file-transfer-reason${tr.status === "failed" ? " err" : ""}"><span data-i18n-ignore>${esc(reason)}</span></div>`
    : "";
  const destPaths = incoming ? (tr.localPaths ?? []) : [];
  const pathsHTML = destPaths.length
    ? `<div class="file-transfer-paths"><span>已保存到：</span>${destPaths.map((p) => `<code>${esc(p)}</code>`).join("")}</div>`
    : "";
  const saveHTML = incoming && tr.saveDir
    ? `<div class="file-transfer-save-dir"><span>保存目录：</span><code>${esc(tr.saveDir)}</code></div>`
    : "";
  return `<div class="file-transfer-item status-${esc(tr.status)}">
      <div class="file-transfer-item-head">
        <div class="file-transfer-item-title"><span>${incoming ? "接收" : "发送"}</span><span class="file-transfer-item-peer">${incoming ? "来自" : "发送给"} <b data-i18n-ignore>${esc(peerName)}</b></span></div>
        <span class="pill ${fileTransferStatusPill(tr.status)}">${esc(statusLabel)}</span>
      </div>
      <ul class="file-transfer-files">${fileTransferFilesHTML(tr)}</ul>
      ${fileTransferProgressHTML(tr)}
      ${retryMeta}
      ${saveHTML}
      ${reasonHTML}
      ${pathsHTML}
      ${fileTransferItemActionsHTML(nid, tr, incoming)}
    </div>`;
}

function fileTransferListHTML(nid: string): string {
  const resp = fileTransferListsByNid[nid];
  if (!resp) return `<p class="hint file-transfer-empty">正在加载传输记录…</p>`;
  const rows: Array<{ tr: FileTransfer; incoming: boolean }> = [];
  for (const tr of resp.incoming ?? []) rows.push({ tr, incoming: true });
  for (const tr of resp.outgoing ?? []) rows.push({ tr, incoming: false });
  rows.sort((a, b) => (b.tr.createdAt - a.tr.createdAt) || (b.tr.id > a.tr.id ? 1 : -1));
  if (!rows.length) return `<p class="hint file-transfer-empty">暂无文件传输记录</p>`;
  return `<div class="file-transfer-list">${rows.map(({ tr, incoming }) => fileTransferItemHTML(nid, tr, incoming)).join("")}</div>`;
}

function fileTransferRequestBannerHTML(nid: string): string {
  if (!backend.fileTransfers) return "";
  const incoming = (fileTransferListsByNid[nid]?.incoming ?? []).filter((tr) => tr.status === "pending");
  if (!incoming.length) return "";
  return incoming.map((tr) => `<div class="pending-request-banner file-transfer-card file-transfer-request-banner" data-notify-nid="${esc(nid)}" data-notify-request="${esc(tr.id)}" data-notify-kind="file-transfer-request">
      <div class="file-transfer-banner-top">
        <span class="pending-request-mark">⇄</span>
        <span class="pending-request-text"><b data-i18n-ignore>${esc(tr.senderName || tr.senderNodeId)}</b> 请求向你发送文件：${fileTransferFilesBriefHTML(tr)}（${fmtBytes(tr.totalBytes)}）</span>
      </div>
      <div class="file-transfer-banner-actions">
        <button type="button" class="btn ghost sm" data-ft-decline="${esc(tr.id)}" data-ft-nid="${esc(nid)}">拒绝</button>
        <button type="button" class="btn sm" data-ft-accept="${esc(tr.id)}" data-ft-nid="${esc(nid)}">接受</button>
      </div>
    </div>`).join("");
}

function fileTransferActiveBannerHTML(nid: string): string {
  if (!backend.fileTransfers) return "";
  const resp = fileTransferListsByNid[nid];
  if (!resp) return "";
  const rows: string[] = [];
  const cancelBtn = (id: string) =>
    `<button type="button" class="btn danger ghost sm" data-ft-cancel="${esc(id)}" data-ft-nid="${esc(nid)}">取消传输</button>`;
  for (const tr of resp.outgoing ?? []) {
    if (tr.status !== "pending" && tr.status !== "accepted" && tr.status !== "transferring") continue;
    if (fileTransferTransferInOpenSession(nid, tr, false)) continue;
    const name = tr.receiverName || tr.receiverNodeId;
    let text = "正在发送";
    if (tr.status === "pending") text = `等待对方接受文件传输请求：${name}`;
    else if (tr.status === "accepted") text = `对方已接受，正在准备发送给 ${name}`;
    else text = `正在发送给 ${name}`;
    rows.push(`<div class="pending-request-banner file-transfer-card file-transfer-active-banner">
        <div class="file-transfer-banner-top">
          <span class="pending-request-mark">⇄</span>
          <span class="file-transfer-banner-main">
            <span class="pending-request-text">${esc(text)}</span>
            ${fileTransferProgressHTML(tr)}
          </span>
        </div>
        <div class="file-transfer-banner-actions">${cancelBtn(tr.id)}</div>
      </div>`);
  }
  for (const tr of resp.incoming ?? []) {
    if (tr.status !== "accepted" && tr.status !== "transferring") continue;
    if (fileTransferTransferInOpenSession(nid, tr, true)) continue;
    const name = tr.senderName || tr.senderNodeId;
    const text = tr.status === "accepted"
      ? `已接受来自 ${name} 的文件传输，等待对方发送`
      : `正在接收来自 ${name} 的文件`;
    rows.push(`<div class="pending-request-banner file-transfer-card file-transfer-active-banner">
        <div class="file-transfer-banner-top">
          <span class="pending-request-mark">⇄</span>
          <span class="file-transfer-banner-main">
            <span class="pending-request-text">${esc(text)}</span>
            ${fileTransferProgressHTML(tr)}
          </span>
        </div>
        <div class="file-transfer-banner-actions">${cancelBtn(tr.id)}</div>
      </div>`);
  }
  return rows.join("");
}

function fileTransferCompletionBannerHTML(nid: string): string {
  if (!backend.fileTransfers) return "";
  const entries = Array.from(fileTransferCompletions.values())
    .filter((item) => item.nid === nid)
    .sort((a, b) => {
      const at = a.current?.createdAt ?? fileTransferLatestCompleted(a)?.createdAt ?? 0;
      const bt = b.current?.createdAt ?? fileTransferLatestCompleted(b)?.createdAt ?? 0;
      return bt - at;
    });
  if (!entries.length) return "";
  return entries.map((session) => {
    const key = fileTransferCompletionKey(nid, session.incoming, session.peerNodeId);
    const latest = session.current || fileTransferLatestCompleted(session);
    if (!latest) return "";
    const peerName = session.incoming
      ? (latest.senderName || fileTransferNodeDisplayName(nid, session.peerNodeId) || session.peerNodeId)
      : (latest.receiverName || fileTransferNodeDisplayName(nid, session.peerNodeId) || session.peerNodeId);
    const files = fileTransferSessionFiles(session);
    const filesHTML = fileTransferSessionFilesHTML(session);
    const closeBtn = `<button type="button" class="btn ghost sm" data-ft-done-close="1" data-ft-done-key="${esc(key)}">关闭</button>`;
    const cancelBtn = session.current
      ? `<button type="button" class="btn danger ghost sm" data-ft-cancel="${esc(session.current.id)}" data-ft-nid="${esc(nid)}">取消传输</button>`
      : "";

    if (session.current && fileTransferTerminalStatus(session.current.status)) {
      const tr = session.current;
      const isFailed = tr.status === "failed";
      const statusLabel = fileTransferStatusLabel(tr.status, session.incoming);
      const reason = fileTransferTerminalReason(tr);
      const savedTransfer = fileTransferLatestCompleted(session);
      const location = savedTransfer ? fileTransferSavedLocation(savedTransfer) : "";
      const canOpen = session.incoming && savedTransfer && location && fileTransferCanOpenDirNow();
      const opening = fileTransferOpenDirBusy.has(key);
      const canContinue = !session.incoming && session.transfers.length > 0;
      const busyKey = `${nid}|${session.peerNodeId}`;
      const busy = fileTransferContinueBusy.has(busyKey);
      const terminalClass = isFailed ? "file-transfer-terminal-failed" : "file-transfer-terminal-cancelled";
      const terminalAttrs = canContinue
        ? ` data-ft-drop-zone="1" data-ft-drop-nid="${esc(nid)}" data-ft-drop-node="${esc(session.peerNodeId)}" data-ft-drop-key="${esc(key)}"`
        : "";
      return `<div class="pending-request-banner file-transfer-card file-transfer-completion-banner${canContinue ? " file-transfer-completion-outgoing" : ""} ${terminalClass}${busy ? " is-busy" : ""}"${terminalAttrs}>
          <div class="file-transfer-banner-top">
            <span class="pending-request-mark">${isFailed ? "!" : "×"}</span>
            <span class="file-transfer-banner-main">
              <span class="pending-request-text"><span>${esc(statusLabel)}</span> · <b data-i18n-ignore>${esc(peerName)}</b> · ${fileTransferFilesBriefFromList(files)}</span>
              ${filesHTML}
              ${fileTransferProgressHTML(tr)}
              ${!session.incoming && (Number(tr.retryCount) || 0) > 0 ? `<div class="file-transfer-progress-note"><span>已自动重试 ${Number(tr.retryCount)} 次${tr.resumedFrom && tr.resumedFrom > 0 ? ` · 恢复位置 ${fmtBytes(tr.resumedFrom)}` : ""}</span></div>` : ""}
              ${reason ? `<div class="file-transfer-reason${isFailed ? " err" : ""}"><span data-i18n-ignore>${esc(reason)}</span></div>` : ""}
              ${location && session.incoming ? `<div class="file-transfer-paths file-transfer-completion-paths"><span>已保存到：</span><code title="${esc(location)}">${esc(location)}</code></div>` : ""}
            </span>
          </div>
          <div class="file-transfer-banner-actions">
            ${canContinue ? `<button type="button" class="btn sm" data-ft-continue="${esc(session.peerNodeId)}" data-ft-nid="${esc(nid)}" data-ft-done-key="${esc(key)}" ${busy ? "disabled" : ""}>${busy ? `${SPIN} <span>正在准备文件…</span>` : "<span>继续发送</span>"}</button>` : ""}
            ${!session.incoming && tr.status === "failed" && tr.retryable ? `<button type="button" class="btn sm" data-ft-retry="${esc(tr.id)}" data-ft-nid="${esc(nid)}">重试</button>` : ""}
            ${canOpen ? `<button type="button" class="btn sm" data-ft-open-dir="1" data-ft-done-key="${esc(key)}" ${opening ? "disabled" : ""}>${opening ? `${SPIN} <span>正在打开文件夹…</span>` : "<span>打开文件夹</span>"}</button>` : ""}
            ${location && session.incoming ? `<button type="button" class="btn ghost sm" data-ft-copy-path="1" data-ft-done-key="${esc(key)}">复制路径</button>` : ""}
            ${closeBtn}
          </div>
        </div>`;
    }

    if (session.incoming) {
      if (session.current) {
        const tr = session.current;
        let text = "正在接收来自 " + peerName + " 的文件";
        if (tr.status === "accepted") text = "已接受来自 " + peerName + " 的文件传输，等待对方发送";
        return `<div class="pending-request-banner file-transfer-card file-transfer-active-banner file-transfer-completion-banner file-transfer-completion-incoming">
            <div class="file-transfer-banner-top">
              <span class="pending-request-mark">⇄</span>
              <span class="file-transfer-banner-main">
                <span class="pending-request-text">${esc(text)}</span>
                <span class="file-transfer-completion-meta">${fileTransferFilesBriefFromList(files)}</span>
                ${filesHTML}
                ${fileTransferProgressHTML(tr)}
              </span>
            </div>
            <div class="file-transfer-banner-actions">${cancelBtn}</div>
          </div>`;
      }
      const savedTransfer = fileTransferLatestCompleted(session);
      const location = savedTransfer ? fileTransferSavedLocation(savedTransfer) : "";
      const canOpen = fileTransferCanOpenDirNow();
      const opening = fileTransferOpenDirBusy.has(key);
      return `<div class="pending-request-banner file-transfer-card file-transfer-active-banner file-transfer-completion-banner file-transfer-completion-incoming${opening ? " is-busy" : ""}">
          <div class="file-transfer-banner-top">
            <span class="pending-request-mark">✓</span>
            <span class="file-transfer-banner-main">
              <span class="pending-request-text"><span>接收完成</span> · <b data-i18n-ignore>${esc(peerName)}</b> · ${fileTransferFilesBriefFromList(files)}</span>
              ${filesHTML}
              ${location ? `<div class="file-transfer-paths file-transfer-completion-paths"><span>已保存到：</span><code title="${esc(location)}">${esc(location)}</code></div>` : ""}
            </span>
          </div>
          <div class="file-transfer-banner-actions">
            ${canOpen && savedTransfer ? `<button type="button" class="btn sm" data-ft-open-dir="1" data-ft-done-key="${esc(key)}" ${opening ? "disabled" : ""}>${opening ? `${SPIN} <span>正在打开文件夹…</span>` : "<span>打开文件夹</span>"}</button>` : ""}
            ${location ? `<button type="button" class="btn ghost sm" data-ft-copy-path="1" data-ft-done-key="${esc(key)}">复制路径</button>` : ""}
            ${closeBtn}
          </div>
        </div>`;
    }

    const busyKey = `${nid}|${session.peerNodeId}`;
    const busy = fileTransferContinueBusy.has(busyKey);
    if (session.current) {
      const tr = session.current;
      let text = "正在发送给 " + peerName;
      if (tr.status === "pending") text = "等待对方接受文件传输请求：" + peerName;
      else if (tr.status === "accepted") text = "对方已接受，正在准备发送给 " + peerName;
      return `<div class="pending-request-banner file-transfer-card file-transfer-active-banner file-transfer-completion-banner file-transfer-completion-outgoing">
          <div class="file-transfer-banner-top">
            <span class="pending-request-mark">⇄</span>
            <span class="file-transfer-banner-main">
              <span class="pending-request-text">${esc(text)}</span>
              <span class="file-transfer-completion-meta">${fileTransferFilesBriefFromList(files)}</span>
              ${filesHTML}
              ${fileTransferProgressHTML(tr)}
            </span>
          </div>
          <div class="file-transfer-banner-actions">${cancelBtn}</div>
        </div>`;
    }
    const totalBytes = session.transfers.reduce((sum, item) => sum + (Number(item.totalBytes) || 0), 0);
    return `<div class="pending-request-banner file-transfer-card file-transfer-active-banner file-transfer-completion-banner file-transfer-completion-outgoing${busy ? " is-busy" : ""}" data-ft-drop-zone="1" data-ft-drop-nid="${esc(nid)}" data-ft-drop-node="${esc(session.peerNodeId)}" data-ft-drop-key="${esc(key)}">
        <div class="file-transfer-banner-top">
          <span class="pending-request-mark">✓</span>
          <span class="file-transfer-banner-main">
            <span class="pending-request-text"><span>发送成功</span> · <b data-i18n-ignore>${esc(peerName)}</b> · ${fileTransferFilesBriefFromList(files)}</span>
            ${filesHTML}
            <span class="file-transfer-completion-meta"><span>${busy ? "正在准备文件…" : "拖入文件到此处可继续发送"}</span>${totalBytes ? ` · ${fmtBytes(totalBytes)}` : ""}</span>
          </span>
        </div>
        <div class="file-transfer-banner-actions">
          <button type="button" class="btn sm" data-ft-continue="${esc(session.peerNodeId)}" data-ft-nid="${esc(nid)}" data-ft-done-key="${esc(key)}" ${busy ? "disabled" : ""}>${busy ? `${SPIN} <span>正在准备文件…</span>` : "<span>继续发送</span>"}</button>
          ${closeBtn}
        </div>
      </div>`;
  }).join("");
}

function fileTransferConfigHTML(): string {
  if (!backend.fileTransferConfig) return "";
  const cfg = fileTransferConfigState;
  // Show only an explicit custom path; leave the input blank when the
  // platform default is active so saving an empty value resets it.
  const dir = cfg?.custom ? (cfg.dir || "") : "";
  const hint = cfg ? (cfg.custom ? "使用自定义保存目录" : "使用默认保存目录") : "正在读取保存目录…";
  return `<div class="file-transfer-config">
      <div class="file-transfer-config-title">接收文件的保存目录</div>
      <div class="file-transfer-config-row">
        <input id="ft-save-dir-input" class="form-control" type="text" value="${esc(dir)}" placeholder="${esc(cfg?.defaultDir || "留空使用默认目录")}" autocomplete="off" />
      </div>
      <div class="file-transfer-config-actions">
        ${backend.pickFileTransferDir ? `<button type="button" class="btn ghost sm" id="ft-save-dir-pick">选择文件夹</button>` : ""}
        <button type="button" class="btn sm" id="ft-save-dir-save">保存目录</button>
        <span class="hint">${esc(hint)}</span>
      </div>
      ${cfg?.defaultDir ? `<p class="settings-note muted">默认目录：<code>${esc(cfg.defaultDir)}</code></p>` : ""}
    </div>`;
}

function renderFileTransferConfigSection(): void {
  const section = document.getElementById("ft-config-section");
  if (!section) return;
  const active = document.activeElement as HTMLElement | null;
  if (active && active.id === "ft-save-dir-input" && section.contains(active)) return;
  section.innerHTML = fileTransferConfigHTML();
}

function renderFileTransferCenterList(): void {
  if (!fileTransferCenterNid) return;
  const box = document.getElementById("ft-center-list");
  if (!box) return;
  const html = fileTransferListHTML(fileTransferCenterNid);
  if (html === lastFileTransferCenterListHTML) return;
  lastFileTransferCenterListHTML = html;
  box.innerHTML = html;
}

async function loadFileTransferConfig(): Promise<void> {
  if (!backend.fileTransferConfig) return;
  try {
    fileTransferConfigState = await backend.fileTransferConfig();
    renderFileTransferConfigSection();
    if (detailNid) renderNetworkDetail();
  } catch { /* best effort */ }
}

function syncFileTransferViews(nid: string): void {
  if (fileTransferCenterNid === nid) renderFileTransferCenterList();
  if (detailNid === nid) renderNetworkDetail();
}

function replaceFileTransferInCache(nid: string, tr: FileTransfer, incomingHint?: boolean): void {
  const cur = fileTransferListsByNid[nid] ?? { incoming: [], outgoing: [] };
  const incoming = incomingHint === true || ((incomingHint === undefined) && (cur.incoming ?? []).some((item) => item.id === tr.id));
  const annotated = fileTransferAnnotateProgress(nid, tr);
  const update = (list?: FileTransfer[]) => (list ?? []).map((item) => item.id === tr.id ? { ...item, ...annotated } : item);
  fileTransferListsByNid[nid] = { incoming: update(cur.incoming), outgoing: update(cur.outgoing) };
  updateFileTransferCompletion(nid, annotated, incoming);
  syncFileTransferViews(nid);
}

function addFileTransferToCache(nid: string, tr: FileTransfer): void {
  const annotated = fileTransferAnnotateProgress(nid, tr);
  const cur = fileTransferListsByNid[nid] ?? { incoming: [], outgoing: [] };
  fileTransferListsByNid[nid] = {
    incoming: cur.incoming ?? [],
    outgoing: [annotated, ...(cur.outgoing ?? []).filter((item) => item.id !== tr.id)],
  };
  updateFileTransferCompletion(nid, annotated, false);
  syncFileTransferViews(nid);
}

function markFileTransferStatusInCache(nid: string, id: string, status: string): void {
  const cur = fileTransferListsByNid[nid];
  if (!cur) return;
  const update = (list?: FileTransfer[]) => (list ?? []).map((item) => item.id === id ? { ...item, status } : item);
  fileTransferListsByNid[nid] = { incoming: update(cur.incoming), outgoing: update(cur.outgoing) };
  syncFileTransferViews(nid);
}

function applyFileTransferListResponse(nid: string, resp: FileTransferListResp): void {
  const incomingList = (resp.incoming ?? []).map((tr) => fileTransferAnnotateProgress(nid, tr));
  const outgoingList = (resp.outgoing ?? []).map((tr) => fileTransferAnnotateProgress(nid, tr));
  const next: FileTransferListResp = { incoming: incomingList, outgoing: outgoingList };
  const before = JSON.stringify(fileTransferListsByNid[nid] ?? null);
  fileTransferListsByNid[nid] = next;
  const firstForNid = !fileTransferBaseline.has(nid);
  const pending = incomingList.filter((tr) => tr.status === "pending");
  if (firstForNid) {
    fileTransferBaseline.add(nid);
    for (const tr of pending) fileTransferKnownPending.add(`${nid}|${tr.id}`);
  } else {
    for (const tr of pending) {
      const key = `${nid}|${tr.id}`;
      if (!fileTransferKnownPending.has(key)) {
        fileTransferKnownPending.add(key);
        toast("收到新的文件传输请求", "warn");
      }
    }
    const pendingKeys = new Set(pending.map((tr) => `${nid}|${tr.id}`));
    for (const key of Array.from(fileTransferKnownPending)) {
      if (key.startsWith(nid + "|") && !pendingKeys.has(key)) fileTransferKnownPending.delete(key);
    }
  }
  // Track completion banners in memory so they survive the server's short
  // terminal-record retention. On a fresh page load, pre-existing terminal
  // records are not restored; only transfers completed during this session
  // are shown.
  const ordered: Array<{ tr: FileTransfer; incoming: boolean }> = [];
  for (const tr of incomingList) ordered.push({ tr, incoming: true });
  for (const tr of outgoingList) ordered.push({ tr, incoming: false });
  ordered.sort((a, b) => (a.tr.createdAt - b.tr.createdAt) || (a.tr.id > b.tr.id ? 1 : -1));
  let completionChanged = false;
  for (const { tr, incoming } of ordered) {
    if (firstForNid && tr.status === "completed") continue;
    if (updateFileTransferCompletion(nid, tr, incoming)) completionChanged = true;
  }
  for (const tr of outgoingList) {
    if (tr.status === "accepted") void autoSendAcceptedFileTransfer(nid, tr);
  }
  const listChanged = JSON.stringify(next) !== before;
  if (fileTransferCenterNid === nid) renderFileTransferCenterList();
  if ((listChanged || completionChanged) && detailNid === nid) renderNetworkDetail();
}

function refreshFileTransfers(): void {
  if (!backend.fileTransfers || !status) return;
  const nets = (status.networks ?? []).filter((n) => n.active !== false && n.serverState !== "gone");
  if (!nets.length || fileTransferPolling) return;
  fileTransferPolling = true;
  void Promise.all(nets.map(async (net) => {
    const nid = net.networkId;
    const seq = (fileTransferSeq[nid] || 0) + 1;
    fileTransferSeq[nid] = seq;
    try {
      const resp = await backend.fileTransfers!(nid);
      if (fileTransferSeq[nid] !== seq) return;
      applyFileTransferListResponse(nid, resp);
    } catch { /* transient daemon/network error */ }
  })).finally(() => { fileTransferPolling = false; });
}

async function refreshFileTransfersForNid(nid: string): Promise<void> {
  if (!backend.fileTransfers || !status || !nid) return;
  const seq = (fileTransferSeq[nid] || 0) + 1;
  fileTransferSeq[nid] = seq;
  try {
    const resp = await backend.fileTransfers(nid);
    if (fileTransferSeq[nid] !== seq) return;
    applyFileTransferListResponse(nid, resp);
  } catch { /* transient */ }
}

async function autoSendAcceptedFileTransfer(nid: string, tr: FileTransfer): Promise<void> {
  if (!backend.sendFileTransfer) return;
  const key = `${nid}|${tr.id}`;
  if (fileTransferAutoSendTried.has(key)) return;
  const now = Date.now();
  if (now - (fileTransferAutoSendAt[key] || 0) < 5000) return;
  fileTransferAutoSendAt[key] = now;
  fileTransferAutoSendTried.add(key);
  try {
    const updated = await backend.sendFileTransfer({ nid, transferId: tr.id });
    if (updated) replaceFileTransferInCache(nid, updated, false);
    void refreshFileTransfersForNid(nid);
  } catch (err) {
    fileTransferAutoSendTried.delete(key);
    if (!fileTransferAutoSendNotified.has(key)) {
      fileTransferAutoSendNotified.add(key);
      toast(`开始发送失败：${fileTransferErrText(err)}`, "err");
    }
  }
}

async function acceptFileTransferFromUI(nid: string, id: string, btn?: HTMLButtonElement | null): Promise<void> {
  if (!backend.acceptFileTransfer) return;
  const key = fileTransferBusyKey(nid, id, "accept");
  if (fileTransferActionBusy.has(key)) return;
  fileTransferActionBusy.add(key);
  if (btn) btn.disabled = true;
  try {
    const updated = await backend.acceptFileTransfer({ nid, transferId: id });
    if (updated) replaceFileTransferInCache(nid, updated, true);
    toast("已接受文件传输，等待对方发送");
    await refreshFileTransfersForNid(nid);
  } catch (err) {
    toast(`接受失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferActionBusy.delete(key);
    if (btn) btn.disabled = false;
    syncFileTransferViews(nid);
  }
}

async function declineFileTransferFromUI(nid: string, id: string, btn?: HTMLButtonElement | null): Promise<void> {
  if (!backend.declineFileTransfer) return;
  const key = fileTransferBusyKey(nid, id, "decline");
  if (fileTransferActionBusy.has(key)) return;
  fileTransferActionBusy.add(key);
  if (btn) btn.disabled = true;
  try {
    await backend.declineFileTransfer({ nid, transferId: id });
    markFileTransferStatusInCache(nid, id, "declined");
    toast("已拒绝文件传输");
    await refreshFileTransfersForNid(nid);
  } catch (err) {
    toast(`拒绝失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferActionBusy.delete(key);
    if (btn) btn.disabled = false;
    syncFileTransferViews(nid);
  }
}

async function cancelFileTransferFromUI(nid: string, id: string, btn?: HTMLButtonElement | null): Promise<void> {
  if (!backend.cancelFileTransfer) return;
  const key = fileTransferBusyKey(nid, id, "cancel");
  if (fileTransferActionBusy.has(key)) return;
  if (!(await confirmDialog("取消文件传输", "确定取消这次文件传输？", true))) return;
  fileTransferActionBusy.add(key);
  if (btn) btn.disabled = true;
  try {
    await backend.cancelFileTransfer({ nid, transferId: id });
    markFileTransferStatusInCache(nid, id, "cancelled");
    toast("已取消文件传输");
    await refreshFileTransfersForNid(nid);
  } catch (err) {
    toast(`取消失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferActionBusy.delete(key);
    if (btn) btn.disabled = false;
    syncFileTransferViews(nid);
  }
}

function removeFileTransferFromCache(nid: string, id: string): void {
  const cur = fileTransferListsByNid[nid];
  if (!cur) return;
  const drop = (list?: FileTransfer[]) => (list ?? []).filter((item) => item.id !== id);
  fileTransferListsByNid[nid] = { incoming: drop(cur.incoming), outgoing: drop(cur.outgoing) };
  syncFileTransferViews(nid);
}

async function deleteFileTransferFromUI(nid: string, id: string, btn?: HTMLButtonElement | null): Promise<void> {
  if (!backend.deleteFileTransfer) {
    toast("当前客户端不支持删除互传记录，请更新客户端", "err");
    return;
  }
  const key = fileTransferBusyKey(nid, id, "delete");
  if (fileTransferActionBusy.has(key)) return;
  if (!(await confirmDialog("删除传输记录", "确定删除这条文件传输记录？仅影响你自己看到的记录，不影响对方记录。", true))) return;
  fileTransferActionBusy.add(key);
  if (btn) btn.disabled = true;
  try {
    await backend.deleteFileTransfer({ nid, transferId: id });
    removeFileTransferFromCache(nid, id);
    toast("传输记录已删除");
    await refreshFileTransfersForNid(nid);
  } catch (err) {
    toast(`删除失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferActionBusy.delete(key);
    if (btn) btn.disabled = false;
    syncFileTransferViews(nid);
  }
}

async function clearFileTransfersFromUI(nid: string, btn?: HTMLButtonElement | null): Promise<void> {
  if (!backend.clearFileTransfers) {
    toast("当前客户端不支持清理互传记录，请更新客户端", "err");
    return;
  }
  const key = fileTransferBusyKey(nid, "*", "clear");
  if (fileTransferActionBusy.has(key)) return;
  if (!(await confirmDialog("清理传输记录", "确定清理所有已结束的文件传输记录？仅影响你自己看到的记录，不影响对方记录。", true))) return;
  fileTransferActionBusy.add(key);
  if (btn) btn.disabled = true;
  try {
    const resp = await backend.clearFileTransfers({ nid });
    const cur = fileTransferListsByNid[nid];
    if (cur) {
      const keep = (list?: FileTransfer[]) => (list ?? []).filter((item) => !fileTransferRecordTerminalStatus(item.status));
      fileTransferListsByNid[nid] = { incoming: keep(cur.incoming), outgoing: keep(cur.outgoing) };
      syncFileTransferViews(nid);
    }
    const cleared = Number(resp?.cleared ?? 0);
    toast(cleared > 0 ? `已清理 ${cleared} 条传输记录` : "没有可清理的传输记录");
    await refreshFileTransfersForNid(nid);
  } catch (err) {
    toast(`清理失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferActionBusy.delete(key);
    if (btn) btn.disabled = false;
    syncFileTransferViews(nid);
  }
}

async function retryFileTransferFromUI(nid: string, id: string, btn?: HTMLButtonElement | null): Promise<void> {
  if (!backend.retryFileTransfer) {
    toast("当前客户端不支持手动重试，请更新客户端", "err");
    return;
  }
  const key = fileTransferBusyKey(nid, id, "retry");
  if (fileTransferActionBusy.has(key)) return;
  fileTransferActionBusy.add(key);
  if (btn) btn.disabled = true;
  try {
    const updated = await backend.retryFileTransfer({ nid, transferId: id });
    // Allow auto-send again once the receiver accepts the retried request.
    fileTransferAutoSendTried.delete(`${nid}|${id}`);
    fileTransferAutoSendNotified.delete(`${nid}|${id}`);
    fileTransferAutoSendAt[`${nid}|${id}`] = 0;
    if (updated) replaceFileTransferInCache(nid, updated, false);
    toast("已重新发起文件传输请求，等待接收方接受");
    await refreshFileTransfersForNid(nid);
  } catch (err) {
    toast(`重试失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferActionBusy.delete(key);
    if (btn) btn.disabled = false;
    syncFileTransferViews(nid);
  }
}

async function offerFileTransferWithPaths(nid: string, targetNodeId: string, paths: string[], sessionId?: string): Promise<FileTransfer> {
  if (!backend.offerFileTransfer) throw new Error("当前客户端不支持文件互传，请更新客户端");
  if (!paths.length) throw new Error("请先选择文件");
  const params: { nid: string; targetNodeId: string; paths: string[]; sessionId?: string } = { nid, targetNodeId, paths };
  const sid = String(sessionId || "").trim();
  if (sid) params.sessionId = sid;
  const offer = await backend.offerFileTransfer(params);
  if (offer) addFileTransferToCache(nid, offer);
  toast(sid ? "正在通过当前传输通道发送文件" : "文件发送请求已发出，等待对方接受");
  void refreshFileTransfersForNid(nid);
  return offer;
}

async function stageAndOfferFileTransfer(nid: string, targetNodeId: string, files: File[], sessionId?: string): Promise<FileTransfer> {
  if (!backend.stageFileTransferFiles || !backend.offerFileTransfer) {
    throw new Error("当前客户端不支持文件互传，请更新客户端");
  }
  if (!files.length) throw new Error("请先选择文件");
  if (files.length > 64) throw new Error("一次最多发送 64 个文件");
  const staged = await backend.stageFileTransferFiles(files);
  const paths = staged?.paths ?? [];
  if (!paths.length) throw new Error("没有收到文件");
  return offerFileTransferWithPaths(nid, targetNodeId, paths, sessionId);
}

async function continueFileTransferFromDrop(nid: string, targetNodeId: string, files: File[], sessionId?: string): Promise<void> {
  if (!files.length) return;
  if (files.length > 64) {
    toast("一次最多发送 64 个文件", "err");
    return;
  }
  const busyKey = `${nid}|${targetNodeId}`;
  if (fileTransferContinueBusy.has(busyKey)) return;
  fileTransferContinueBusy.add(busyKey);
  syncFileTransferViews(nid);
  try {
    await stageAndOfferFileTransfer(nid, targetNodeId, files, sessionId);
  } catch (err) {
    toast(`继续发送失败：${fileTransferErrText(err)}`, "err");
  } finally {
    fileTransferContinueBusy.delete(busyKey);
    syncFileTransferViews(nid);
  }
}

function selfFileJoin(base: string, name: string): string {
  return base ? base + "/" + name : name;
}

function selfFileParent(path: string): string {
  const parts = path.split("/").filter(Boolean);
  parts.pop();
  return parts.join("/");
}

function openSelfFileManager(initialPath = ""): void {
  if (!backend.selfFilesList || !backend.selfFilesUpload || !backend.selfFilesDownload || !backend.selfFilesMkdir || !backend.selfFilesRename || !backend.selfFilesDelete) {
    toast("当前客户端不支持本机文件管理，请更新客户端", "err");
    return;
  }
  const folderIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>';
  const fileIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M14 2H7a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V7Z"/><path d="M14 2v5h5"/></svg>';
  let curPath = initialPath;
  let list: SelfFileList | null = null;
  let editorMode: "" | "mkdir" | "rename" = "";
  let renamePath = "";
  openModal({
    title: "本机共享文件",
    wide: true,
    className: "self-files-modal",
    body: `<div class="self-files">
      <div class="self-files-head">
        <div class="self-files-root">共享目录：<code id="sf-root">加载中…</code></div>
        <div class="self-files-actions">
          <button type="button" class="btn ghost sm" id="sf-up" disabled>上级</button>
          <button type="button" class="btn ghost sm" id="sf-refresh">刷新</button>
          <button type="button" class="btn ghost sm" id="sf-mkdir">新建文件夹</button>
          <button type="button" class="btn ghost sm" id="sf-upload">上传文件</button>
          <input id="sf-input" type="file" multiple hidden />
        </div>
      </div>
      <div class="self-files-path" id="sf-path">/</div>
      <div class="self-files-editor" id="sf-editor" hidden>
        <input id="sf-editor-input" class="form-control" placeholder="输入名称" />
        <button type="button" class="btn primary sm" id="sf-editor-ok">确定</button>
        <button type="button" class="btn ghost sm" id="sf-editor-cancel">取消</button>
      </div>
      <div class="self-files-drop" id="sf-drop">拖拽文件到此处上传到当前目录</div>
      <div class="self-files-list" id="sf-list">加载中…</div>
      <p class="msg" id="sf-msg"></p>
    </div>`,
    footer: `<button type="button" data-close class="btn ghost">关闭</button>`,
    onBody: (modal) => {
      const rootEl = modal.querySelector<HTMLElement>("#sf-root")!;
      const pathEl = modal.querySelector<HTMLElement>("#sf-path")!;
      const listEl = modal.querySelector<HTMLElement>("#sf-list")!;
      const msgEl = modal.querySelector<HTMLElement>("#sf-msg")!;
      const upBtn = modal.querySelector<HTMLButtonElement>("#sf-up")!;
      const refreshBtn = modal.querySelector<HTMLButtonElement>("#sf-refresh")!;
      const mkdirBtn = modal.querySelector<HTMLButtonElement>("#sf-mkdir")!;
      const uploadBtn = modal.querySelector<HTMLButtonElement>("#sf-upload")!;
      const input = modal.querySelector<HTMLInputElement>("#sf-input")!;
      const dropEl = modal.querySelector<HTMLElement>("#sf-drop")!;
      const editorEl = modal.querySelector<HTMLElement>("#sf-editor")!;
      const editorInput = modal.querySelector<HTMLInputElement>("#sf-editor-input")!;
      const editorOk = modal.querySelector<HTMLButtonElement>("#sf-editor-ok")!;
      const editorCancel = modal.querySelector<HTMLButtonElement>("#sf-editor-cancel")!;
      const setMsg = (text: string, err = false) => {
        msgEl.className = "msg" + (err ? " err" : "");
        msgEl.textContent = text;
      };
      const hideEditor = () => {
        editorMode = "";
        renamePath = "";
        editorEl.hidden = true;
      };
      const showEditor = (mode: "mkdir" | "rename", initial: string) => {
        editorMode = mode;
        editorInput.value = initial;
        editorEl.hidden = false;
        editorInput.focus();
        editorInput.select();
      };
      const render = () => {
        if (!list || !modal.isConnected) return;
        rootEl.textContent = list.root;
        pathEl.textContent = "/" + curPath;
        upBtn.disabled = !curPath;
        if (!list.entries.length) {
          listEl.innerHTML = `<div class="self-files-empty">此文件夹为空</div>`;
          return;
        }
        listEl.innerHTML = list.entries.map((entry) => {
          const full = selfFileJoin(curPath, entry.name);
          const nameHtml = entry.isDir
            ? `<button type="button" class="self-file-name self-file-dir" data-sf-open="${esc(full)}">${folderIcon}<span>${esc(entry.name)}</span></button>`
            : `<span class="self-file-name">${fileIcon}<span>${esc(entry.name)}</span></span>`;
          return `<div class="self-file-row">
            ${nameHtml}
            <span class="self-file-meta">${entry.isDir ? "文件夹" : fmtBytes(entry.size)}</span>
            <div class="self-file-actions">
              ${entry.isDir ? "" : `<button type="button" data-sf-download="${esc(full)}" data-sf-name="${esc(entry.name)}">下载</button>`}
              <button type="button" data-sf-rename="${esc(full)}" data-sf-name="${esc(entry.name)}">重命名</button>
              <button type="button" data-sf-delete="${esc(full)}" data-sf-name="${esc(entry.name)}">删除</button>
            </div>
          </div>`;
        }).join("");
      };
      const load = async (clearMsg = true) => {
        if (clearMsg) setMsg("");
        try {
          list = await backend.selfFilesList!(curPath);
          curPath = list.path || "";
          render();
        } catch (e) {
          if (!modal.isConnected) return;
          listEl.innerHTML = `<div class="self-files-empty">加载失败：${esc(String(e).replace(/^Error:\s*/, ""))}</div>`;
        }
      };
      const uploadFiles = async (files: File[]) => {
        if (!files.length) return;
        setMsg(`正在上传 ${files.length} 个文件…`);
        dropEl.classList.add("busy");
        try {
          const res = await backend.selfFilesUpload!(curPath, files);
          setMsg(`已上传 ${res.uploaded.length} 个文件`);
          await load(false);
        } catch (e) {
          setMsg("上传失败：" + String(e).replace(/^Error:\s*/, ""), true);
        } finally {
          dropEl.classList.remove("busy");
          input.value = "";
        }
      };
      upBtn.addEventListener("click", () => {
        if (!curPath) return;
        curPath = selfFileParent(curPath);
        hideEditor();
        void load();
      });
      refreshBtn.addEventListener("click", () => { void load(); });
      mkdirBtn.addEventListener("click", () => showEditor("mkdir", "新建文件夹"));
      uploadBtn.addEventListener("click", () => input.click());
      input.addEventListener("change", () => { void uploadFiles(Array.from(input.files || [])); });
      dropEl.addEventListener("dragover", (e) => { e.preventDefault(); dropEl.classList.add("dragover"); });
      dropEl.addEventListener("dragleave", () => dropEl.classList.remove("dragover"));
      dropEl.addEventListener("drop", (e) => {
        e.preventDefault();
        dropEl.classList.remove("dragover");
        const files = Array.from(e.dataTransfer?.files || []);
        void uploadFiles(files);
      });
      editorCancel.addEventListener("click", hideEditor);
      editorOk.addEventListener("click", async () => {
        const name = editorInput.value.trim();
        if (!name) { setMsg("请输入名称", true); return; }
        editorOk.disabled = true;
        try {
          if (editorMode === "mkdir") {
            await backend.selfFilesMkdir!(curPath, name);
          } else if (editorMode === "rename") {
            await backend.selfFilesRename!(renamePath, name);
          }
          hideEditor();
          await load();
        } catch (e) {
          setMsg("操作失败：" + String(e).replace(/^Error:\s*/, ""), true);
        } finally {
          editorOk.disabled = false;
        }
      });
      editorInput.addEventListener("keydown", (e) => {
        if (e.key === "Enter") { e.preventDefault(); editorOk.click(); }
        if (e.key === "Escape") { e.preventDefault(); hideEditor(); }
      });
      listEl.addEventListener("click", async (e) => {
        const target = e.target as HTMLElement;
        const openEl = target.closest<HTMLButtonElement>("[data-sf-open]");
        if (openEl) {
          curPath = openEl.dataset.sfOpen || "";
          hideEditor();
          void load();
          return;
        }
        const downloadEl = target.closest<HTMLButtonElement>("[data-sf-download]");
        if (downloadEl) {
          const full = downloadEl.dataset.sfDownload || "";
          const name = downloadEl.dataset.sfName || "download";
          downloadEl.disabled = true;
          try {
            const blob = await backend.selfFilesDownload!(full);
            const url = URL.createObjectURL(blob);
            const a = document.createElement("a");
            a.href = url;
            a.download = name;
            document.body.appendChild(a);
            a.click();
            a.remove();
            window.setTimeout(() => URL.revokeObjectURL(url), 1000);
          } catch (err) {
            setMsg("下载失败：" + String(err).replace(/^Error:\s*/, ""), true);
          } finally {
            downloadEl.disabled = false;
          }
          return;
        }
        const renameEl = target.closest<HTMLButtonElement>("[data-sf-rename]");
        if (renameEl) {
          renamePath = renameEl.dataset.sfRename || "";
          showEditor("rename", renameEl.dataset.sfName || "");
          return;
        }
        const deleteEl = target.closest<HTMLButtonElement>("[data-sf-delete]");
        if (deleteEl) {
          const full = deleteEl.dataset.sfDelete || "";
          const name = deleteEl.dataset.sfName || full;
          if (!(await confirmDialog("删除文件", `确定删除「${name}」吗？文件夹将连同内部内容一起删除。`, true))) return;
          try {
            await backend.selfFilesDelete!(full);
            await load();
          } catch (err) {
            setMsg("删除失败：" + String(err).replace(/^Error:\s*/, ""), true);
          }
        }
      });
      void load();
    },
    onClose: () => { /* uploads/downloads finish on their own promises */ },
  });
}

function openFileTransferSendModal(nid: string, targetNodeId: string, sessionId?: string): void {
  if (!backend.offerFileTransfer || !backend.stageFileTransferFiles) {
    toast("当前客户端不支持文件互传，请更新客户端", "err");
    return;
  }
  const sendSessionId = String(sessionId || "").trim();
  const targetName = fileTransferNodeDisplayName(nid, targetNodeId);
  type PickedItem = { kind: "file"; file: File } | { kind: "path"; path: string };
  const maxFiles = 64;
  const pickedItems: PickedItem[] = [];
  const pickIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 16V4"/><path d="m7 9 5-5 5 5"/><path d="M4 16v3a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-3"/></svg>';
  const targetIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="12" rx="2.2"/><path d="M2 20h20"/><path d="M8 16h8"/></svg>';
  const fileIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><path d="M14 2v6h6"/></svg>';
  const folderIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>';
  const emptyIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 16V4"/><path d="m7 9 5-5 5 5"/><path d="M4 16v3a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-3"/></svg>';
  openModal({
    title: "发送文件",
    className: "file-transfer-send-modal",
    body: `<div class="file-transfer-send">
        <div class="file-transfer-target">
          <span class="ft-target-icon" aria-hidden="true">${targetIcon}</span>
          <span class="ft-target-copy"><span class="ft-target-label">发送给</span><b data-i18n-ignore>${esc(targetName)}</b></span>
        </div>
        <input id="ft-file-input" type="file" multiple hidden />
        <div id="ft-drop-zone" class="file-transfer-dropzone" role="button" tabindex="0" aria-label="拖拽文件到这里，或点击选择文件">
          <span class="ft-dropzone-icon" aria-hidden="true">${pickIcon}</span>
          <span class="ft-dropzone-copy">
            <span class="ft-dropzone-title">拖拽文件到这里，或点击选择文件</span>
            <span class="ft-dropzone-sub">支持多选 · 最多 64 个文件</span>
          </span>
        </div>
        <div class="ft-selected-panel">
          <div class="ft-selected-head">
            <span class="ft-selected-summary" id="ft-selected-summary">尚未选择文件</span>
            <span class="ft-selected-actions">
              <span class="hint" id="ft-selected-hint">点击选择或拖入文件</span>
              <button type="button" class="btn ghost sm ft-clear-btn" id="ft-clear-btn" hidden>清空</button>
            </span>
          </div>
          <div id="ft-selected" class="file-transfer-selected"></div>
        </div>
        <p class="msg" id="ft-offer-msg"></p>
      </div>`,
    footer: `<button data-close class="btn ghost" type="button">取消</button><button id="ft-offer-send" class="btn" type="button">发送</button>`,
    onBody: (modal) => {
      const sendArea = modal.querySelector<HTMLElement>(".file-transfer-send")!;
      const clearBtn = modal.querySelector<HTMLButtonElement>("#ft-clear-btn")!;
      const input = modal.querySelector<HTMLInputElement>("#ft-file-input")!;
      const dropZone = modal.querySelector<HTMLElement>("#ft-drop-zone")!;
      const selected = modal.querySelector<HTMLElement>("#ft-selected")!;
      const selectedSummary = modal.querySelector<HTMLElement>("#ft-selected-summary")!;
      const selectedHint = modal.querySelector<HTMLElement>("#ft-selected-hint")!;
      const msg = modal.querySelector<HTMLElement>("#ft-offer-msg")!;
      const sendBtn = modal.querySelector<HTMLButtonElement>("#ft-offer-send")!;

      const pathBase = (p: string) => p.split(/[\\/]/).filter(Boolean).pop() || p;
      const removeBtn = (i: number) =>
        `<button type="button" class="ft-picked-remove" data-ft-remove="${i}" title="移除" aria-label="移除">✕</button>`;
      const pickedKey = (item: PickedItem): string => item.kind === "file"
        ? `file:${item.file.name}:${item.file.size}:${item.file.lastModified}`
        : `path:${item.path}`;
      const renderSelected = () => {
        if (!pickedItems.length) {
          selectedSummary.textContent = "尚未选择文件";
          selectedHint.textContent = "点击选择或拖入文件";
          clearBtn.hidden = true;
          sendBtn.innerHTML = "<span>发送</span>";
          selected.innerHTML = `<div class="ft-selected-empty">${emptyIcon}<span>尚未选择文件</span></div>`;
          return;
        }
        const totalFileBytes = pickedItems.reduce((sum, item) => sum + (item.kind === "file" ? item.file.size : 0), 0);
        selectedSummary.textContent = `已选择 ${pickedItems.length} 个文件${totalFileBytes > 0 ? ` · 共 ${fmtBytes(totalFileBytes)}` : ""}`;
        selectedHint.textContent = "可继续选择或拖入文件";
        clearBtn.hidden = false;
        sendBtn.innerHTML = `<span>发送</span><span class="ft-send-count">${pickedItems.length}</span>`;
        selected.innerHTML = `<ul class="ft-picked-list">${pickedItems.map((item, i) => {
          if (item.kind === "file") {
            return `<li class="ft-picked-item"><span class="ft-picked-kind" aria-hidden="true">${fileIcon}</span><span class="ft-picked-copy"><span class="ft-picked-name" data-i18n-ignore title="${esc(item.file.name)}">${esc(item.file.name)}</span><span class="ft-picked-sub">${fmtBytes(item.file.size)}</span></span>${removeBtn(i)}</li>`;
          }
          return `<li class="ft-picked-item"><span class="ft-picked-kind" aria-hidden="true">${folderIcon}</span><span class="ft-picked-copy"><span class="ft-picked-name" data-i18n-ignore title="${esc(item.path)}">${esc(pathBase(item.path))}</span><span class="ft-picked-sub" data-i18n-ignore title="${esc(item.path)}">${esc(item.path)}</span></span>${removeBtn(i)}</li>`;
        }).join("")}</ul>`;
      };
      const appendPicked = (items: PickedItem[]) => {
        if (!items.length) return;
        msg.className = "msg";
        msg.textContent = "";
        const seen = new Set(pickedItems.map(pickedKey));
        let overflow = false;
        for (const item of items) {
          if (pickedItems.length >= maxFiles) {
            overflow = true;
            break;
          }
          const key = pickedKey(item);
          if (seen.has(key)) continue;
          seen.add(key);
          pickedItems.push(item);
        }
        if (overflow) {
          msg.className = "msg err";
          msg.textContent = "一次最多发送 64 个文件";
        }
        renderSelected();
      };
      const appendPickedFiles = (files: File[]) => {
        appendPicked(files.map((file): PickedItem => ({ kind: "file", file })));
      };
      const appendPickedPaths = (paths: string[]) => {
        appendPicked(paths.map((p) => p.trim()).filter(Boolean).map((path): PickedItem => ({ kind: "path", path })));
      };
      const pickFiles = async () => {
        msg.className = "msg";
        msg.textContent = "";
        try {
          const native = backend.pickFileTransferPaths ? await backend.pickFileTransferPaths() : null;
          if (native !== null) {
            if (native.length) appendPickedPaths(native);
          } else {
            input.click();
          }
        } catch (err) {
          msg.className = "msg err";
          msg.textContent = `选择文件失败：${fileTransferErrText(err)}`;
        }
      };
      const dragHasFiles = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes("Files");

      dropZone.addEventListener("click", (e) => {
        if ((e.target as HTMLElement).closest("[data-ft-remove]")) return;
        void pickFiles();
      });
      dropZone.addEventListener("keydown", (e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          void pickFiles();
        }
      });
      sendArea.addEventListener("dragenter", (e) => {
        if (!dragHasFiles(e)) return;
        e.preventDefault();
        dropZone.classList.add("drag-over");
      });
      sendArea.addEventListener("dragover", (e) => {
        if (!dragHasFiles(e)) return;
        e.preventDefault();
        if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
        dropZone.classList.add("drag-over");
      });
      sendArea.addEventListener("dragleave", (e) => {
        const related = e.relatedTarget as Node | null;
        if (!related || !sendArea.contains(related)) dropZone.classList.remove("drag-over");
      });
      sendArea.addEventListener("drop", (e) => {
        const files = Array.from(e.dataTransfer?.files ?? []);
        if (!files.length && !dragHasFiles(e)) return;
        e.preventDefault();
        e.stopPropagation();
        dropZone.classList.remove("drag-over");
        appendPickedFiles(files);
      });

      input.addEventListener("change", () => {
        const files = Array.from(input.files ?? []);
        input.value = "";
        appendPickedFiles(files);
      });

      clearBtn.addEventListener("click", () => {
        pickedItems.length = 0;
        msg.className = "msg";
        msg.textContent = "";
        renderSelected();
      });

      selected.addEventListener("click", (e) => {
        const btn = (e.target as HTMLElement).closest<HTMLButtonElement>("[data-ft-remove]");
        if (!btn) return;
        const idx = Number(btn.dataset.ftRemove);
        if (!Number.isFinite(idx) || idx < 0 || idx >= pickedItems.length) return;
        pickedItems.splice(idx, 1);
        renderSelected();
      });

      sendBtn.addEventListener("click", async () => {
        msg.className = "msg";
        msg.textContent = "";
        if (!pickedItems.length) {
          msg.className = "msg err";
          msg.textContent = "请先选择文件";
          return;
        }
        sendBtn.disabled = true;
        try {
          const files = pickedItems.filter((item): item is { kind: "file"; file: File } => item.kind === "file").map((item) => item.file);
          let stagedPaths: string[] = [];
          if (files.length) {
            msg.textContent = "正在准备文件…";
            const staged = await backend.stageFileTransferFiles!(files);
            stagedPaths = staged?.paths ?? [];
            if (!stagedPaths.length) throw new Error("没有收到文件");
          }
          const orderedPaths: string[] = [];
          let stagedIdx = 0;
          for (const item of pickedItems) {
            if (item.kind === "file") {
              const stagedPath = stagedPaths[stagedIdx++];
              if (stagedPath) orderedPaths.push(stagedPath);
            } else {
              orderedPaths.push(item.path);
            }
          }
          await offerFileTransferWithPaths(nid, targetNodeId, orderedPaths, sendSessionId);
          closeModal();
        } catch (err) {
          msg.className = "msg err";
          msg.textContent = fileTransferErrText(err);
          sendBtn.disabled = false;
        }
      });

      renderSelected();
    },
  });
}

function bindFileTransferConfigEvents(root: HTMLElement): void {
  root.addEventListener("click", async (e) => {
    const target = e.target as HTMLElement;
    const pickDir = target.closest<HTMLButtonElement>("#ft-save-dir-pick");
    if (pickDir) {
      if (!backend.pickFileTransferDir) return;
      pickDir.disabled = true;
      try {
        const dir = await backend.pickFileTransferDir();
        if (dir) {
          const input = root.querySelector<HTMLInputElement>("#ft-save-dir-input");
          if (input) {
            input.value = dir;
            input.focus();
          }
        } else if (dir === null) {
          toast("请直接在输入框中填写后台服务的保存目录", "warn");
        }
      } catch (err) {
        toast(`选择保存目录失败：${fileTransferErrText(err)}`, "err");
      } finally {
        pickDir.disabled = false;
      }
      return;
    }
    const saveDir = target.closest<HTMLButtonElement>("#ft-save-dir-save");
    if (saveDir) {
      if (!backend.setFileTransferConfig) return;
      const input = root.querySelector<HTMLInputElement>("#ft-save-dir-input");
      if (!input) return;
      const dir = input.value.trim();
      saveDir.disabled = true;
      try {
        const cfg = await backend.setFileTransferConfig(dir);
        fileTransferConfigState = cfg;
        renderFileTransferConfigSection();
        if (detailNid) renderNetworkDetail();
        toast("保存目录已更新");
      } catch (err) {
        toast(`保存目录设置失败：${fileTransferErrText(err)}`, "err");
        saveDir.disabled = false;
      }
      return;
    }
  });
  root.addEventListener("keydown", (e) => {
    const target = e.target as HTMLElement;
    if (target.id !== "ft-save-dir-input" || e.key !== "Enter") return;
    e.preventDefault();
    root.querySelector<HTMLButtonElement>("#ft-save-dir-save")?.click();
  });
}

function bindFileTransferCenterEvents(modal: HTMLElement): void {
  modal.addEventListener("click", async (e) => {
    const target = e.target as HTMLElement;
    const accept = target.closest<HTMLButtonElement>("[data-ft-accept]");
    if (accept) {
      const nid = accept.dataset.ftNid || fileTransferCenterNid || "";
      const id = accept.dataset.ftAccept || "";
      if (nid && id) await acceptFileTransferFromUI(nid, id, accept);
      return;
    }
    const decline = target.closest<HTMLButtonElement>("[data-ft-decline]");
    if (decline) {
      const nid = decline.dataset.ftNid || fileTransferCenterNid || "";
      const id = decline.dataset.ftDecline || "";
      if (nid && id) await declineFileTransferFromUI(nid, id, decline);
      return;
    }
    const cancel = target.closest<HTMLButtonElement>("[data-ft-cancel]");
    if (cancel) {
      const nid = cancel.dataset.ftNid || fileTransferCenterNid || "";
      const id = cancel.dataset.ftCancel || "";
      if (nid && id) await cancelFileTransferFromUI(nid, id, cancel);
      return;
    }
    const retry = target.closest<HTMLButtonElement>("[data-ft-retry]");
    if (retry) {
      const nid = retry.dataset.ftNid || fileTransferCenterNid || "";
      const id = retry.dataset.ftRetry || "";
      if (nid && id) await retryFileTransferFromUI(nid, id, retry);
      return;
    }
    const del = target.closest<HTMLButtonElement>("[data-ft-delete]");
    if (del) {
      const nid = del.dataset.ftNid || fileTransferCenterNid || "";
      const id = del.dataset.ftDelete || "";
      if (nid && id) await deleteFileTransferFromUI(nid, id, del);
      return;
    }
    const clear = target.closest<HTMLButtonElement>("[data-ft-clear]");
    if (clear) {
      const nid = clear.dataset.ftNid || fileTransferCenterNid || "";
      if (nid) await clearFileTransfersFromUI(nid, clear);
      return;
    }
    if (target.closest("#ft-center-refresh")) {
      const nid = fileTransferCenterNid;
      if (nid) await refreshFileTransfersForNid(nid);
      return;
    }
  });
}

function openFileTransferCenterModal(nid: string): void {
  if (!backend.fileTransfers) {
    toast("当前客户端不支持文件互传，请更新客户端", "err");
    return;
  }
  const net = (status?.networks ?? []).find((n) => n.networkId === nid);
  fileTransferCenterNid = nid;
  lastFileTransferCenterListHTML = "";
  openModal({
    title: "文件互传记录",
    wide: true,
    className: "file-transfer-modal",
    body: `<div class="file-transfer-center">
        <div class="file-transfer-center-network" data-i18n-ignore>${esc(net?.name || nid)}</div>
        <div id="ft-center-list">${fileTransferListHTML(nid)}</div>
      </div>`,
    footer: `${backend.clearFileTransfers ? `<button type="button" class="btn danger ghost" data-ft-clear="1" data-ft-nid="${esc(nid)}">清理已结束记录</button>` : ""}<button type="button" id="ft-center-refresh" class="btn ghost">刷新</button><button data-close class="btn" type="button">关闭</button>`,
    onBody: (modal) => {
      bindFileTransferCenterEvents(modal);
      void refreshFileTransfersForNid(nid);
    },
    onClose: () => {
      if (fileTransferCenterNid === nid) fileTransferCenterNid = null;
      lastFileTransferCenterListHTML = "";
    },
  });
}

type ScreenViewerState = {
  nid: string;
  nodeId: string;
  root: HTMLElement;
  video: HTMLVideoElement;
  statusEl: HTMLElement;
  titleEl: HTMLElement;
  countEl: HTMLElement;
  placeholder: HTMLElement;
  fullscreenButton: HTMLButtonElement;
  fullscreenLabel: HTMLElement;
  fullscreen: boolean;
  pc: RTCPeerConnection | null;
  abort: AbortController | null;
  pollPromise: Promise<void> | null;
  after: number;
  closed: boolean;
  ended: boolean;
  requested: boolean;
  pending: boolean;
  requestId: string;
  requestPending: boolean;
  connecting: boolean;
  remoteSet: boolean;
  pendingCandidates: RTCIceCandidateInit[];
  iceServers: RTCIceServer[];
  qualityTimer: number | null;
};

let screenViewer: ScreenViewerState | null = null;

function normalizeIceServers(raw: ICEServer[] | undefined): RTCIceServer[] {
  return (raw ?? []).map((s) => ({
    urls: s.urls,
    username: s.username,
    credential: s.credential,
  })).filter((s) => !!s.urls && (!Array.isArray(s.urls) || s.urls.length > 0));
}

function screenShareSignal(nid: string, kind: string, payload: unknown, to?: string): Promise<void> {
  if (!backend.screenShareSignal) return Promise.resolve();
  return backend.screenShareSignal({
    nid,
    to,
    kind,
    payload: typeof payload === "string" ? payload : JSON.stringify(payload),
  });
}

function setScreenViewerStatus(st: ScreenViewerState, text: string): void {
  st.statusEl.textContent = text;
}

function updateScreenViewerCount(st: ScreenViewerState, viewers: number, max = 4): void {
  st.countEl.textContent = `${viewers}/${max} 观看`;
}

function androidViewerBridge(): any {
  const bridge = (globalThis as any).SnetAndroid;
  if (bridge && typeof bridge.setViewerFullscreen === "function") return bridge;
  return null;
}

function wailsViewerWindow(): any {
  const w = (globalThis as any).wails;
  if (w && w.Window && typeof w.Window.Fullscreen === "function" && typeof w.Window.UnFullscreen === "function") return w.Window;
  return null;
}

function browserViewerFullscreenActive(root: HTMLElement): boolean {
  const el = document.fullscreenElement || (document as any).webkitFullscreenElement || null;
  return el === root;
}

async function desktopViewerFullscreenGet(): Promise<boolean | null> {
  if (!backend.hasDaemonControl) return null;
  try {
    const res = await fetch("/desktop/screen-share/fullscreen", { cache: "no-store" });
    if (!res.ok) return null;
    const data = await res.json() as { fullscreen?: boolean };
    return typeof data.fullscreen === "boolean" ? data.fullscreen : null;
  } catch {
    return null;
  }
}

async function desktopViewerFullscreenSet(enabled: boolean): Promise<boolean | null> {
  if (!backend.hasDaemonControl) return null;
  try {
    const res = await fetch("/desktop/screen-share/fullscreen", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    });
    if (!res.ok) return null;
    const data = await res.json() as { fullscreen?: boolean };
    return typeof data.fullscreen === "boolean" ? data.fullscreen : enabled;
  } catch {
    return null;
  }
}

function updateScreenViewerFullscreenUI(st: ScreenViewerState): void {
  const active = st.fullscreen;
  st.root.classList.toggle("is-viewer-fullscreen", active);
  st.fullscreenButton.dataset.fullscreen = active ? "1" : "0";
  st.fullscreenLabel.textContent = active ? "退出全屏" : "全屏";
  const label = active ? "退出全屏查看" : "全屏查看";
  st.fullscreenButton.title = label;
  st.fullscreenButton.setAttribute("aria-label", label);
}

async function syncScreenViewerFullscreen(st: ScreenViewerState): Promise<void> {
  if (st.closed) return;
  let active = false;
  const bridge = androidViewerBridge();
  const wailsWindow = wailsViewerWindow();
  if (bridge) {
    try {
      active = typeof bridge.isViewerFullscreen === "function" ? !!bridge.isViewerFullscreen() : st.fullscreen;
    } catch {
      active = st.fullscreen;
    }
  } else {
    const desktopState = await desktopViewerFullscreenGet();
    if (desktopState !== null) {
      active = desktopState;
    } else if (wailsWindow) {
      try {
        active = !!(await wailsWindow.IsFullscreen());
      } catch {
        active = st.fullscreen;
      }
    } else {
      active = browserViewerFullscreenActive(st.root);
    }
  }
  if (st.closed) return;
  st.fullscreen = active;
  updateScreenViewerFullscreenUI(st);
}

async function toggleScreenViewerFullscreen(st: ScreenViewerState): Promise<void> {
  if (st.closed) return;
  const bridge = androidViewerBridge();
  if (bridge) {
    let current = st.fullscreen;
    try {
      if (typeof bridge.isViewerFullscreen === "function") current = !!bridge.isViewerFullscreen();
    } catch { /* ignore bridge read failure */ }
    const next = !current;
    try {
      const result = bridge.setViewerFullscreen(next);
      st.fullscreen = result === undefined ? next : !!result;
    } catch {
      st.fullscreen = current;
      setScreenViewerStatus(st, "无法切换全屏");
    }
    updateScreenViewerFullscreenUI(st);
    return;
  }
  if (backend.hasDaemonControl) {
    const next = !st.fullscreen;
    const desktopState = await desktopViewerFullscreenSet(next);
    if (desktopState !== null) {
      if (st.closed) return;
      st.fullscreen = desktopState;
      updateScreenViewerFullscreenUI(st);
      window.setTimeout(() => { if (!st.closed) void syncScreenViewerFullscreen(st); }, 700);
      return;
    }
  }
  const wailsWindow = wailsViewerWindow();
  if (wailsWindow) {
    try {
      const active = !!(await wailsWindow.IsFullscreen());
      if (active) await wailsWindow.UnFullscreen();
      else await wailsWindow.Fullscreen();
      if (st.closed) return;
      st.fullscreen = !active;
      updateScreenViewerFullscreenUI(st);
      window.setTimeout(() => { if (!st.closed) void syncScreenViewerFullscreen(st); }, 700);
    } catch {
      setScreenViewerStatus(st, "无法切换全屏");
    }
    return;
  }
  try {
    if (browserViewerFullscreenActive(st.root)) {
      const exit = document.exitFullscreen || (document as any).webkitExitFullscreen;
      if (exit) await exit.call(document);
    } else {
      const request = (st.root as any).requestFullscreen || (st.root as any).webkitRequestFullscreen;
      if (!request) {
        setScreenViewerStatus(st, "当前环境不支持全屏查看");
        return;
      }
      await request.call(st.root);
    }
  } catch {
    setScreenViewerStatus(st, "无法切换全屏");
  }
  await syncScreenViewerFullscreen(st);
}

function stopScreenViewerMedia(st: ScreenViewerState): void {
  if (st.pc) {
    try {
      st.pc.onicecandidate = null;
      st.pc.ontrack = null;
      st.pc.onconnectionstatechange = null;
      st.pc.close();
    } catch { /* ignore */ }
    st.pc = null;
  }
  try { st.video.pause(); st.video.srcObject = null; } catch { /* ignore */ }
}

async function leaveScreenViewer(st: ScreenViewerState): Promise<void> {
  if (st.requestPending && st.requestId) {
    st.requestPending = false;
    try { await backend.cancelScreenShareRequest?.({ nid: st.nid, requestId: st.requestId }); } catch { /* ignore */ }
  }
  if (!st.requested) return;
  st.requested = false;
  try { await backend.screenShareLeave?.({ nid: st.nid }); } catch { /* ignore */ }
}

async function returnFromScreenViewer(st: ScreenViewerState): Promise<void> {
  if (st.closed) return;
  st.closed = true;
  st.abort?.abort();
  if (st.qualityTimer !== null) window.clearInterval(st.qualityTimer);
  stopScreenViewerMedia(st);
  await leaveScreenViewer(st);
  try {
    await backend.closeScreenShareViewer?.();
  } catch { /* ignore */ }
  // A browser tab opened by window.open may still need an explicit close.
  window.setTimeout(() => { try { window.close(); } catch { /* ignore */ } }, 80);
}

function createScreenViewerOverlay(): HTMLElement {
  const root = document.createElement("div");
  root.className = "screen-viewer-overlay screen-viewer-page";
  root.setAttribute("role", "dialog");
  root.setAttribute("aria-label", "屏幕共享观看窗口");
  root.innerHTML = `<div class="screen-viewer-bar">
      <div class="screen-viewer-title" data-screen-title>屏幕共享</div>
      <span class="screen-viewer-status" data-screen-status>请求加入观看…</span>
      <span class="pill accent screen-viewer-count" data-screen-count></span>
    </div>
    <button type="button" class="screen-viewer-fullscreen" data-screen-fullscreen data-fullscreen="0" aria-label="全屏查看" title="全屏查看">
      <svg class="screen-viewer-fullscreen-enter" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3H5a2 2 0 0 0-2 2v3"/><path d="M21 8V5a2 2 0 0 0-2-2h-3"/><path d="M3 16v3a2 2 0 0 0 2 2h3"/><path d="M16 21h3a2 2 0 0 0 2-2v-3"/></svg>
      <svg class="screen-viewer-fullscreen-exit" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3v3a2 2 0 0 1-2 2H3"/><path d="M21 8h-3a2 2 0 0 0-2-2V3"/><path d="M3 16h3a2 2 0 0 1 2 2v3"/><path d="M16 21v-3a2 2 0 0 1 2-2h3"/></svg>
      <span data-screen-fullscreen-label>全屏</span>
    </button>
    <div class="screen-viewer-stage">
      <video class="screen-viewer-video" playsinline autoplay muted controlslist="nodownload" disablepictureinpicture></video>
      <div class="screen-viewer-placeholder" data-screen-placeholder>正在等待屏幕画面…</div>
    </div>`;
  return root;
}

async function refreshScreenViewerQuality(st: ScreenViewerState): Promise<void> {
  if (st.closed || st.ended || !st.pc) return;
  try {
    const stats = await st.pc.getStats();
    let selectedPairId = "";
    stats.forEach((report) => {
      const r = report as unknown as Record<string, unknown>;
      if (r.type === "transport" && r.selectedCandidatePairId) selectedPairId = String(r.selectedCandidatePairId);
    });
    let relay = false;
    stats.forEach((report) => {
      const r = report as unknown as Record<string, unknown>;
      if (r.type !== "candidate-pair") return;
      const id = String(r.id || "");
      if (selectedPairId ? id !== selectedPairId : !(r.nominated && r.state === "succeeded")) return;
      const localId = String(r.localCandidateId || "");
      const remoteId = String(r.remoteCandidateId || "");
      stats.forEach((other) => {
        const o = other as unknown as Record<string, unknown>;
        if ((String(o.id || "") === localId || String(o.id || "") === remoteId) && o.candidateType === "relay") relay = true;
      });
    });
    if (st.pc?.connectionState === "connected") {
      setScreenViewerStatus(st, relay ? "已连接 · 中继" : "已连接 · 直连");
    }
  } catch { /* stats are best-effort */ }
}

async function flushViewerCandidates(st: ScreenViewerState): Promise<void> {
  if (!st.pc || !st.remoteSet) return;
  const pending = st.pendingCandidates.splice(0);
  for (const cand of pending) {
    try { await st.pc.addIceCandidate(cand); } catch { /* ignore stale candidate */ }
  }
}

async function sendViewerOffer(st: ScreenViewerState): Promise<void> {
  if (st.closed || !st.pc) return;
  const offer = await st.pc.createOffer({ offerToReceiveVideo: true, offerToReceiveAudio: false });
  await st.pc.setLocalDescription(offer);
  await screenShareSignal(st.nid, "offer", { type: offer.type, sdp: offer.sdp });
}

async function connectScreenViewerPeer(st: ScreenViewerState, rawIce: ICEServer[] | undefined): Promise<void> {
  if (st.closed) return;
  st.connecting = true;
  stopScreenViewerMedia(st);
  st.remoteSet = false;
  st.pendingCandidates = [];
  st.iceServers = normalizeIceServers(rawIce);
  const pc = new RTCPeerConnection({ iceServers: st.iceServers, bundlePolicy: "max-bundle" });
  st.pc = pc;
  st.video.muted = true;
  st.video.autoplay = true;
  st.video.playsInline = true;
  try {
    pc.addTransceiver("video", { direction: "recvonly" });
  } catch { /* older WebView: createOffer fallback */ }
  pc.onicecandidate = (ev) => {
    if (ev.candidate) {
      void screenShareSignal(st.nid, "candidate", ev.candidate.toJSON()).catch(() => {});
    }
  };
  pc.ontrack = (ev) => {
    const stream = ev.streams?.[0] ?? new MediaStream([ev.track]);
    st.video.srcObject = stream;
    st.placeholder.hidden = false;
    st.placeholder.textContent = "正在等待视频画面…";
    void st.video.play().catch(() => {});
    setScreenViewerStatus(st, "视频已到达，正在建立媒体连接…");
  };
  pc.onconnectionstatechange = () => {
    if (st.closed || st.pc !== pc) return;
    const state = pc.connectionState;
    if (state === "connected") {
      st.connecting = false;
      void refreshScreenViewerQuality(st);
    } else if (state === "connecting" || state === "new") {
      setScreenViewerStatus(st, "正在连接（直连优先）…");
    } else if (state === "disconnected") {
      setScreenViewerStatus(st, "连接中断，正在恢复…");
    } else if (state === "failed") {
      st.connecting = false;
      setScreenViewerStatus(st, "媒体连接失败，请关闭后重试");
    }
  };
  try {
    await sendViewerOffer(st);
    setScreenViewerStatus(st, "正在连接（直连优先，必要时自动回退中继）…");
  } catch (e) {
    st.connecting = false;
    setScreenViewerStatus(st, `建立连接失败：${String(e).replace(/^Error:\s*/, "")}`);
  }
}

async function resumeApprovedViewer(st: ScreenViewerState): Promise<void> {
  if (st.closed || st.ended || st.connecting) return;
  try {
    const join = await backend.screenShareJoin!(st.nid);
    if (st.closed || st.ended) return;
    st.titleEl.textContent = `${join.session.sharerName || st.nodeId || "成员"} 的屏幕共享`;
    updateScreenViewerCount(st, join.session.viewerCount, join.session.maxViewers || 4);
    if (join.status === "pending") {
      st.pending = true;
      setScreenViewerStatus(st, "等待对方同意观看…");
      return;
    }
    st.pending = false;
    await connectScreenViewerPeer(st, join.iceServers);
  } catch (e) {
    st.connecting = false;
    setScreenViewerStatus(st, `建立连接失败：${String(e).replace(/^Error:\s*/, "")}`);
  }
}

async function handleScreenViewerEvent(st: ScreenViewerState, ev: ScreenShareEvent): Promise<void> {
  if (st.closed) return;
  if (ev.seq > st.after) st.after = ev.seq;
  if (ev.kind === "ended") {
    st.ended = true;
    st.abort?.abort();
    stopScreenViewerMedia(st);
    setScreenViewerStatus(st, "屏幕共享已结束");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "屏幕共享已结束";
    return;
  }
  if (ev.kind === "kicked") {
    st.ended = true;
    st.abort?.abort();
    stopScreenViewerMedia(st);
    setScreenViewerStatus(st, "你已被创建者移出观看");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "已被移出观看";
    return;
  }
  if (ev.kind === "denied") {
    st.ended = true;
    st.abort?.abort();
    setScreenViewerStatus(st, "目标设备拒绝了观看请求");
    st.placeholder.hidden = false;
    st.placeholder.textContent = ev.reason || "目标设备拒绝了观看请求";
    return;
  }
  if (ev.kind === "expired") {
    st.ended = true;
    st.abort?.abort();
    setScreenViewerStatus(st, "等待审批已超时");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "等待审批超时，请返回后重新请求观看";
    return;
  }
  if (ev.kind === "approved" && st.pending) {
    setScreenViewerStatus(st, "目标设备已同意，正在建立连接…");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "目标设备已同意，正在建立连接…";
    void resumeApprovedViewer(st);
    return;
  }
  if (ev.kind !== "signal" || !st.pc) return;
  if (ev.signalKind === "answer" && ev.payload) {
    try {
      const answer = JSON.parse(ev.payload) as RTCSessionDescriptionInit;
      if (st.pc.signalingState === "have-local-offer") {
        await st.pc.setRemoteDescription(answer);
        st.remoteSet = true;
        await flushViewerCandidates(st);
      }
    } catch {
      setScreenViewerStatus(st, "协商失败，正在重试…");
    }
    return;
  }
  if (ev.signalKind === "candidate" && ev.payload) {
    try {
      const cand = JSON.parse(ev.payload) as RTCIceCandidateInit;
      if (st.remoteSet && st.pc) {
        await st.pc.addIceCandidate(cand);
      } else {
        st.pendingCandidates.push(cand);
      }
    } catch { /* ignore malformed candidate */ }
  }
}

async function pollScreenViewerEvents(st: ScreenViewerState): Promise<void> {
  if (!backend.screenShareEvents) return;
  let failures = 0;
  while (!st.closed && !st.ended) {
    let events: ScreenShareEvent[] = [];
    try {
      events = (await backend.screenShareEvents(st.nid, st.after, 6, st.abort?.signal)) || [];
      failures = 0;
    } catch (e) {
      if (st.closed || st.ended) return;
      if (st.abort?.signal.aborted) return;
      failures++;
      if (failures <= 2) setScreenViewerStatus(st, st.pending ? "等待审批中，信令重连中…" : "信令连接中断，重试中…");
      await sleep(Math.min(5000, 800 * failures));
      continue;
    }
    for (const ev of events) {
      if (st.closed || st.ended) return;
      await handleScreenViewerEvent(st, ev);
    }
  }
}

async function beginScreenViewerJoin(st: ScreenViewerState): Promise<void> {
  setScreenViewerStatus(st, "请求加入观看…");
  st.placeholder.hidden = false;
  st.placeholder.textContent = "正在请求加入观看…";
  let join: Awaited<ReturnType<NonNullable<Backend["screenShareJoin"]>>>;
  try {
    join = await backend.screenShareJoin!(st.nid);
  } catch (e) {
    const msg = String(e).replace(/^Error:\s*/, "");
    setScreenViewerStatus(st, `加入失败：${msg}`);
    st.placeholder.textContent = `无法观看该屏幕共享：${msg}`;
    return;
  }
  if (st.closed) {
    try { await backend.screenShareLeave?.({ nid: st.nid }); } catch { /* ignore */ }
    return;
  }
  st.requested = true;
  st.titleEl.textContent = `${join.session.sharerName || st.nodeId || "成员"} 的屏幕共享`;
  updateScreenViewerCount(st, join.session.viewerCount, join.session.maxViewers || 4);
  if (!st.abort) {
    st.abort = new AbortController();
    st.pollPromise = pollScreenViewerEvents(st);
  }
  if (join.status === "pending") {
    st.pending = true;
    setScreenViewerStatus(st, "等待目标设备同意观看…");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "等待目标设备同意观看…";
    return;
  }
  st.pending = false;
  st.placeholder.textContent = "目标设备已同意，正在建立连接…";
  await connectScreenViewerPeer(st, join.iceServers);
  if (!st.closed && !st.ended) {
    st.qualityTimer = window.setInterval(() => { void refreshScreenViewerQuality(st); }, 2500);
  }
}

function showScreenViewerRequestTerminal(st: ScreenViewerState, status: string, reason?: string): void {
  st.requestPending = false;
  st.ended = true;
  st.abort?.abort();
  stopScreenViewerMedia(st);
  let text = "目标设备拒绝了查看请求";
  if (status === "expired") text = "等待目标设备同意超时";
  else if (status === "cancelled") text = "查看请求已取消";
  else if (status === "failed") text = reason || "目标设备无法开启屏幕共享";
  else if (reason) text = reason;
  setScreenViewerStatus(st, text);
  st.placeholder.hidden = false;
  st.placeholder.textContent = text;
}

async function pollScreenViewerRequest(st: ScreenViewerState): Promise<void> {
  if (!backend.screenShareRequests || !st.requestId) return;
  let failures = 0;
  while (!st.closed && !st.ended && st.requestPending) {
    await sleep(1500);
    if (st.closed || st.ended || !st.requestPending) return;
    let resp: ScreenShareRequestsResp | undefined;
    try {
      resp = await backend.screenShareRequests(st.nid);
      failures = 0;
    } catch {
      failures++;
      if (failures <= 2) setScreenViewerStatus(st, "等待目标设备同意中，请求状态重试中…");
      continue;
    }
    const req = (resp?.outgoing ?? []).find((r) => r.id === st.requestId);
    if (!req) {
      showScreenViewerRequestTerminal(st, "expired");
      return;
    }
    if (req.status === "approved") {
      st.requestPending = false;
      st.requested = true;
      st.titleEl.textContent = `${req.targetName || st.nodeId || "成员"} 的屏幕共享`;
      setScreenViewerStatus(st, "目标设备已同意，正在建立连接…");
      st.placeholder.hidden = false;
      st.placeholder.textContent = "目标设备已同意，正在建立连接…";
      await beginScreenViewerJoin(st);
      return;
    }
    if (req.status !== "pending") {
      showScreenViewerRequestTerminal(st, req.status, req.reason);
      return;
    }
  }
}

async function startScreenViewerSession(st: ScreenViewerState): Promise<void> {
  if (st.closed) return;
  if (!backend.screenShareJoin || !backend.screenShareSignal || !backend.screenShareEvents) {
    setScreenViewerStatus(st, "当前版本不支持观看屏幕共享");
    st.placeholder.textContent = "当前版本不支持观看屏幕共享，请更新客户端";
    return;
  }
  if (typeof RTCPeerConnection === "undefined") {
    setScreenViewerStatus(st, "当前 WebView 不支持 WebRTC");
    st.placeholder.textContent = "当前 WebView 不支持 WebRTC，请更新系统 WebView";
    return;
  }
  // The new flow always opens the viewer window first and asks the target
  // Android member for approval inside this window.
  if (backend.createScreenShareRequest && backend.screenShareRequests) {
    setScreenViewerStatus(st, "正在发起查看请求…");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "正在发起查看请求…";
    let req: ScreenShareRequest;
    try {
      req = await backend.createScreenShareRequest({ nid: st.nid, targetNodeId: st.nodeId });
    } catch (e) {
      const msg = String(e).replace(/^Error:\s*/, "");
      setScreenViewerStatus(st, `请求失败：${msg}`);
      st.placeholder.textContent = `无法发起查看请求：${msg}`;
      return;
    }
    if (st.closed) {
      try { await backend.cancelScreenShareRequest?.({ nid: st.nid, requestId: req.id }); } catch { /* ignore */ }
      return;
    }
    st.requestId = req.id;
    if (req.status === "approved") {
      st.requested = true;
      st.titleEl.textContent = `${req.targetName || st.nodeId || "成员"} 的屏幕共享`;
      await beginScreenViewerJoin(st);
      return;
    }
    if (req.status !== "pending") {
      showScreenViewerRequestTerminal(st, req.status, req.reason);
      return;
    }
    st.requestPending = true;
    st.titleEl.textContent = `${req.targetName || st.nodeId || "成员"} 的屏幕共享`;
    setScreenViewerStatus(st, "等待目标设备同意观看…");
    st.placeholder.hidden = false;
    st.placeholder.textContent = "等待目标设备同意观看…";
    void pollScreenViewerRequest(st);
    return;
  }
  await beginScreenViewerJoin(st);
}

function initScreenShareViewerRoute(): void {
  const query = new URLSearchParams(window.location.search);
  const nid = (query.get("nid") || "").trim();
  const nodeId = (query.get("sharer") || "").trim();
  document.documentElement.classList.add("screen-viewer-route");
  if (backend.hasDaemonControl) {
    document.documentElement.classList.add("wails-desktop", isWailsWindows() ? "wails-windows" : "wails-macos");
  } else if (isAndroidClient()) {
    document.documentElement.classList.add("wails-android");
  }
  document.body.classList.add("screen-viewer-route");
  const root = createScreenViewerOverlay();
  document.body.appendChild(root);
  const video = root.querySelector<HTMLVideoElement>(".screen-viewer-video")!;
  const statusEl = root.querySelector<HTMLElement>("[data-screen-status]")!;
  const titleEl = root.querySelector<HTMLElement>("[data-screen-title]")!;
  const countEl = root.querySelector<HTMLElement>("[data-screen-count]")!;
  const placeholder = root.querySelector<HTMLElement>("[data-screen-placeholder]")!;
  const fullscreenButton = root.querySelector<HTMLButtonElement>("[data-screen-fullscreen]")!;
  const fullscreenLabel = root.querySelector<HTMLElement>("[data-screen-fullscreen-label]")!;
  const st: ScreenViewerState = {
    nid, nodeId, root, video, statusEl, titleEl, countEl, placeholder, fullscreenButton, fullscreenLabel, fullscreen: false,
    pc: null, abort: null, pollPromise: null, after: 0, closed: false, ended: false,
    requested: false, pending: false, requestId: "", requestPending: false, connecting: false, remoteSet: false,
    pendingCandidates: [], iceServers: [], qualityTimer: null,
  };
  screenViewer = st;
  updateScreenViewerFullscreenUI(st);
  fullscreenButton.addEventListener("click", () => { void toggleScreenViewerFullscreen(st); });
  const onFullscreenChange = () => { if (!st.closed) void syncScreenViewerFullscreen(st); };
  document.addEventListener("fullscreenchange", onFullscreenChange);
  document.addEventListener("webkitfullscreenchange", onFullscreenChange);
  window.addEventListener("resize", () => { if (!st.closed) void syncScreenViewerFullscreen(st); });
  window.addEventListener("focus", () => { if (!st.closed) void syncScreenViewerFullscreen(st); });
  const hidePlaceholderOnFrame = () => { if (!st.closed && !st.ended) st.placeholder.hidden = true; };
  video.addEventListener("playing", hidePlaceholderOnFrame);
  video.addEventListener("loadeddata", hidePlaceholderOnFrame);
  window.addEventListener("pagehide", () => {
    if (st.closed) return;
    st.closed = true;
    st.abort?.abort();
    void leaveScreenViewer(st);
  });
  if (!nid) {
    setScreenViewerStatus(st, "缺少共享参数");
    placeholder.textContent = "无法打开观看窗口：缺少网络参数";
    return;
  }
  void startScreenViewerSession(st);
}

async function openSSHWindowFor(nid: string, nodeId: string, name = ""): Promise<void> {
  if (!backend.openSshWindow) {
    toast("当前版本不支持 SSH 终端窗口，请更新客户端", "err");
    return;
  }
  try {
    await backend.openSshWindow({ nid, nodeId, name });
  } catch (e) {
    toast(`打开 SSH 窗口失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
  }
}

async function openScreenShareViewerWindow(nid: string, nodeId: string): Promise<void> {
  if (!backend.openScreenShareViewer) {
    toast("当前版本不支持独立观看窗口，请更新客户端", "err");
    return;
  }
  try {
    await backend.openScreenShareViewer({ nid, nodeId });
  } catch (e) {
    toast(`打开观看窗口失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
  }
}

async function stopScreenShareFromUI(nid: string, self: boolean): Promise<void> {
  const bridge = (window as any).SnetAndroid;
  try {
    if (self && isAndroidClient() && bridge && typeof bridge.stopScreenShare === "function") {
      screenShareClosingNid = nid;
      screenShareHideNid = "";
      if (detailNid) renderNetworkDetail();
      bridge.stopScreenShare();
      window.setTimeout(() => {
        refreshNativeScreenShareState();
        if (detailNid) renderNetworkDetail();
      }, 600);
      return;
    } else if (backend.screenShareStop) {
      await backend.screenShareStop(nid);
      toast("已停止屏幕共享");
      await refresh(true);
    } else {
      toast("当前版本不支持停止屏幕共享", "err");
    }
  } catch (e) {
    toast(`停止屏幕共享失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
  }
}

async function decideScreenShareViewerFromUI(nid: string, nodeId: string, approve: boolean): Promise<void> {
  try {
    if (approve) await backend.screenShareApproveViewer?.({ nid, nodeId });
    else await backend.screenShareDenyViewer?.({ nid, nodeId });
    nativeScreenShareState.pending = nativeScreenShareState.pending.filter((p) => p.nodeId !== nodeId);
    if (detailNid) renderNetworkDetail();
    toast(approve ? "已同意观看" : "已拒绝观看");
    await refresh(true);
  } catch (e) {
    toast(`${approve ? "同意" : "拒绝"}失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
  }
}

async function kickScreenShareViewerFromUI(nid: string, nodeId: string): Promise<void> {
  if (!backend.screenShareLeave) return;
  if (!(await confirmDialog("移出观看者", "确定将该观看者移出当前屏幕共享？", true))) return;
  try {
    await backend.screenShareLeave({ nid, nodeId });
    toast("已移出观看者");
    await refresh(true);
  } catch (e) {
    toast(`移出失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
  }
}

function memberSummaryHTML(n: NetInfo, r: PeersResp | undefined, selfRole: string): string {
  if (!r) return detailCardHTML({ card: "members", title: "成员", hint: "加载中…", body: `<p class="hint member-empty">${peerErrors[n.networkId] ? "该网络已失效或加载失败" : "正在获取成员信息…"}</p>` });
  const self = r.self;
  const connected = n.active === true && n.serverState !== "gone";
  const list = sortMemberList(self ? [self, ...(r.peers ?? [])] : (r.peers ?? []), self, connected)
    .filter((nd) => !nd.isHub);
  if (!list.length) return detailCardHTML({ card: "members", title: "成员", hint: "0 位", body: `<p class="hint member-empty">暂无其他成员</p>` });

  const directMap: Record<string, PeerDirect> = n.relayPath?.peerDirect ?? {};
  const relayReady = (n.relayPath?.relayReady ?? 0) > 0;
  const arrow = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 12h15"/><path d="m13 6 6 6-6 6"/></svg>';
  const cross = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg>';

  const rows = list.map((nd) => {
    const isSelf = !!self && nd.id === self.id;
    const online = connected && !!nd.online;
    const pd = directMap[nd.id];
    let state: "self" | "direct" | "relay" | "offline";
    let label: string;

    if (isSelf) {
      state = "self";
      label = "当前设备";
    } else if (!online) {
      state = "offline";
      label = connected ? "节点离线" : "当前网络未连接";
    } else {
      const path = effectivePath(pd, relayReady);
      if (path === "direct") {
        state = "direct";
        const kind = directKindLabel(pd);
        label = `在线 · 与节点直连${kind ? `（${kind}）` : ""}`;
      } else if (path === "relay") {
        state = "relay";
        label = "在线 · 与节点中继";
      } else {
        state = "relay";
        label = pd?.probeReady ? "在线 · 正在验证直连，当前使用中继" : "在线 · 正在尝试直连，当前使用中继";
      }
    }

    const role = String(isSelf ? selfRole : (nd.role || "member")).trim().toLowerCase();
    const crown = role === "owner" && !nd.isHub
      ? `<span class="network-owner-mark" title="我创建的网络" aria-label="我创建的网络">${ICON_CROWN}</span>`
      : "";
    const name = nd.isHub ? "中继HUB" : (selfAwareDeviceName(nd, isSelf) || (nd.id || "").slice(0, 8));
    const fqdn = nd.dnsName && n.dnsDomain ? `${nd.dnsName}.${n.dnsDomain}` : "";
    const dnsUrl = fqdn ? `http://${fqdn}` : "";
    const icon = state === "offline" ? cross : arrow;
    const stateHTML = isSelf
      ? `<span class="member-summary-self" role="status" title="当前设备">本设备</span>`
      : `<span class="member-summary-state ${state}" role="img" aria-label="${esc(label)}" title="${esc(label)}">${icon}</span>`;
    const dotOnline = isSelf ? connected : online;
    const nodeDot = `<span class="status-dot ${dotOnline ? "ok" : "off"}" title="${dotOnline ? "在线" : "离线"}"></span>`;
    const shareButtons = connected ? screenShareButtonsHTML(n, r, nd, isSelf) : "";
    return `<div class="member-summary-row${isSelf ? " self" : ""}${online ? "" : " offline"}${fqdn ? " has-dns" : ""}">
      <span class="member-summary-name" title="${esc(name)}"><span class="member-summary-name-text">${nodeDot}${crown}${esc(name)}</span></span>
      ${stateHTML}
      <div class="member-summary-right">
        ${shareButtons}
        <button type="button" class="member-summary-ip-btn" data-copy-ip="${esc(nd.ip || "")}" title="${nd.ip ? "点击复制虚拟 IP" : "无虚拟 IP"}" ${nd.ip ? "" : "disabled"}><code class="member-summary-ip">${esc(nd.ip || "-")}</code></button>
        ${fqdn ? `<button type="button" class="member-summary-dns" data-copy-dns="${esc(dnsUrl)}" title="点击复制 ${esc(dnsUrl)}">${esc(fqdn)}</button>` : ""}
      </div>
    </div>`;
  }).join("");

  return detailCardHTML({ card: "members", title: "成员", hint: `${list.length} 位`, body: `<div class="member-summary-list">${rows}</div>` });
}

function ingressSummaryHTML(n: NetInfo, routes: IngressRoute[] | undefined, canManage: boolean, self?: NetNode): string {
  const allRoutes = routes ?? [];
  // Disabled mappings remain in the management dialog but are withdrawn from
  // every member-facing public access card until re-enabled.
  const list = allRoutes.filter((r) => r.enabled !== false);
  // Configured mappings are visible to every network member; only owners and
  // admins get the configuration button. Target devices and route gateways
  // get a per-mapping consent switch in place of the state icon.
  if (!canManage && !list.length) return "";
  const nodes = new Map<string, NetNode>();
  if (peerDetails[n.networkId]?.self) nodes.set(peerDetails[n.networkId]!.self!.id, peerDetails[n.networkId]!.self!);
  for (const nd of peerDetails[n.networkId]?.peers ?? []) nodes.set(nd.id, nd);
  for (const nd of ownerInfo[n.networkId]?.nodes ?? []) {
    if (!nodes.has(nd.id)) nodes.set(nd.id, nd as NetNode);
  }
  const arrow = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 12h15"/><path d="m13 6 6 6-6 6"/></svg>';
  const cross = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg>';
  const rows = list.map((r) => {
    const displayName = r.name || ingressDefaultName(r.domain);
    const allowed = r.allowIngress === true;
    const waiting = !allowed;
    const active = !waiting && r.status === "active";
    const failed = !waiting && r.status === "error";
    const pending = !waiting && !active && !failed;
    const state = waiting || pending ? "checking" : active ? "direct" : "offline";
    const label = waiting
      ? (r.targetIp ? INGRESS_WAITING_ROUTE : INGRESS_WAITING_DEVICE)
      : active ? "已生效" : failed ? (r.lastError || "配置失败") : "等待生效";
    const deviceOwner = !!self && !r.targetIp && r.targetNodeId === self.id;
    const routeOwner = !!self && !!r.targetIp && r.targetGatewayNodeId === self.id;
    const canConsent = (deviceOwner || routeOwner) && typeof backend.setIngressMappingConsent === "function";
    const busyKey = `${n.networkId}/mapping/${r.id}`;
    const busy = ingressAllowBusy.has(busyKey);
    const switchTitle = `允许公网访问 ${displayName}（${r.domain}）：${allowed ? "已开启" : "已关闭"} · ${label}`;
    const control = canConsent
      ? `<span class="subnet-route-state ingress-switch-cell"><label class="switch ingress-consent-switch" title="${esc(switchTitle)}"><input type="checkbox" data-ingress-mapping-allow-toggle="1" data-ingress-mapping-allow-nid="${esc(n.networkId)}" data-ingress-mapping-allow-id="${esc(r.id)}" ${allowed ? "checked" : ""} ${busy ? "disabled" : ""} aria-label="允许公网访问 ${esc(displayName)}，当前${allowed ? "已开启" : "已关闭"}" /><span class="slider"></span></label></span>`
      : `<span class="subnet-route-state ${state}" role="img" aria-label="${esc(label)}" title="${esc(label)}">${waiting || pending ? "…" : failed ? cross : arrow}</span>`;
    return `<div class="subnet-route-row ingress-route-row${active ? "" : " inactive"}">
      <span class="subnet-route-node" title="${esc(displayName)}">${esc(displayName)}</span>
      ${control}
      <button type="button" class="subnet-route-cidr ingress-route-url service-url" data-open-service="https://${esc(r.domain)}" title="打开 https://${esc(r.domain)}">https://${esc(r.domain)}</button>
      <button type="button" class="service-copy" data-copy-ingress-url="https://${esc(r.domain)}" title="复制公网地址" aria-label="复制公网地址"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" width="13" height="13" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button>
    </div>`;
  }).join("");
  const config = canManage
    ? `<button type="button" class="btn ghost sm detail-action-label" data-ingress-config title="管理公网访问" aria-label="管理公网访问">${ICON_CONFIG}<span>配置</span></button>`
    : "";
  const empty = routes === undefined ? "加载中…" : (allRoutes.length ? "暂无已启用的公网访问映射" : "暂未配置公网访问，点击右上角配置");
  const actions = config ? `<div class="ingress-head-actions detail-head-actions">${config}</div>` : "";
  return detailCardHTML({
    card: "ingress",
    title: "公网访问",
    hint: `${list.length} 条`,
    actions,
    body: `<div class="subnet-route-list">${rows || `<div class="subnet-route-empty">${empty}</div>`}</div>`,
  });
}

function ipv4ToInt(raw: string): number | null {
  const parts = raw.trim().split(".");
  if (parts.length !== 4) return null;
  let n = 0;
  for (const p of parts) {
    const v = Number(p);
    if (!Number.isInteger(v) || v < 0 || v > 255) return null;
    n = n * 256 + v;
  }
  return n >>> 0;
}

function ipInCIDR(ip: string, cidr: string): boolean {
  const [base, bitsRaw] = cidr.trim().split("/");
  const baseInt = ipv4ToInt(base);
  const ipInt = ipv4ToInt(ip);
  if (baseInt === null || ipInt === null) return false;
  const bits = bitsRaw === undefined ? 32 : Number(bitsRaw);
  if (!Number.isInteger(bits) || bits < 0 || bits > 32) return false;
  const mask = bits === 0 ? 0 : (bits === 32 ? 0xffffffff : ((0xffffffff << (32 - bits)) >>> 0));
  return ((ipInt & mask) >>> 0) === ((baseInt & mask) >>> 0);
}

function networkDnsDomain(n: NetInfo | undefined, r?: PeersResp | undefined): string {
  const nid = n?.networkId || "";
  const owner = nid ? ownerInfo[nid] : undefined;
  const fromOwner = String(owner?.dnsDomain || (owner?.dnsLabel ? `${owner.dnsLabel}.snet` : "") || "").trim();
  return String(n?.dnsDomain || r?.dnsDomain || fromOwner || "").trim();
}

function isDnsReadyForServices(n: NetInfo, r?: PeersResp | undefined): boolean {
  // The peer snapshot is authoritative while present: the server only returns
  // dnsDomain when .snet is enabled and dnsIp when both .snet and the Hub are
  // active. Local status and cached owner detail can lag behind a toggle.
  if (r) {
    return !!String(r.dnsDomain || "").trim() && !!String(r.dnsIp || "").trim();
  }
  const detail = ownerInfo[n.networkId];
  if (detail) {
    if (detail.useHubNode === false || !detail.dnsEnabled) return false;
    const domain = String(detail.dnsDomain || (detail.dnsLabel ? `${detail.dnsLabel}.snet` : "")).trim();
    return !!domain && !!String(detail.dnsIp || "").trim();
  }
  return !!networkDnsDomain(n) && !!String(n.dnsIp || "").trim();
}

function serviceDomain(n: NetInfo, svc: NetworkService, r?: PeersResp | undefined): string {
  const domain = networkDnsDomain(n, r);
  return svc.domain || (domain ? `${svc.label}.${domain}` : "");
}

function serviceUrl(n: NetInfo, svc: NetworkService, r?: PeersResp | undefined): string {
  const host = serviceDomain(n, svc, r);
  if (!host) return "";
  const scheme = svc.scheme === "https" ? "https" : "http";
  const port = Number(svc.port) || 0;
  const defaultPort = scheme === "https" ? 443 : 80;
  return `${scheme}://${host}${port > 0 && port !== defaultPort ? `:${port}` : ""}`;
}

type ServiceReachState = "direct" | "relay" | "self" | "checking" | "offline" | "no-relay" | "pending" | "error" | "unreachable" | "disabled" | "local-conflict";

type ServiceProbeTargetInfo = { ip: string; port: number; key: string };

type ServiceStatus = {
  ok: boolean;
  state: ServiceReachState;
  label: string;
  reason: string;
};

function servicePort(svc: NetworkService): number {
  const port = Number(svc.port) || 0;
  if (port > 0) return port;
  return svc.scheme === "https" ? 443 : 80;
}

function serviceProbeKey(nid: string, ip: string, port: number): string {
  return `${nid}|${ip}|${port}`;
}

function serviceCIDRBits(cidr: string): number {
  const bits = Number(String(cidr || "").split("/")[1]);
  return Number.isInteger(bits) ? bits : -1;
}

function serviceProbeReason(code?: string, raw?: string): string {
  switch (String(code || "")) {
    case "refused": return "端口未监听（连接被拒绝）";
    case "timeout": return "连接超时";
    case "unreachable": return "网络不可达";
    case "invalid": return "目标地址或端口无效";
    case "request_failed": return "探测请求失败";
    default: return String(raw || "").trim() || "连接失败";
  }
}

type ServiceTopology = ServiceStatus & { reachable: boolean; ip: string; port: number; settled: boolean };

function serviceTopologyStatus(n: NetInfo, r: PeersResp | undefined, routes: RelayRoute[] | undefined, svc: NetworkService): ServiceTopology {
  const ip = String(svc.targetIp || "").trim();
  const port = servicePort(svc);
  const fail = (state: ServiceReachState, label: string, reason: string): ServiceTopology =>
    ({ ok: false, state, label, reason, reachable: false, ip, port, settled: true });

  if (!isDnsReadyForServices(n, r)) return fail("unreachable", "不可用", "中继 HUB 或 .snet 域名未开启");
  const connected = n.active === true && n.serverState !== "gone";
  if (!connected) return fail("unreachable", "不可用", "当前网络未连接");

  const nodes = new Map<string, NetNode>();
  if (r?.self) nodes.set(r.self.id, r.self);
  for (const nd of r?.peers ?? []) nodes.set(nd.id, nd);
  for (const nd of ownerInfo[n.networkId]?.nodes ?? []) {
    if (!nodes.has(nd.id)) nodes.set(nd.id, nd as NetNode);
  }

  let targetNode: NetNode | undefined;
  let route: RelayRoute | undefined;
  const targetNodeId = String(svc.targetNodeId || "").trim();
  if (targetNodeId) {
    targetNode = nodes.get(targetNodeId);
    if (!targetNode) return fail("offline", "不可达", "目标设备不存在或已移除");
  } else {
    if (!ip) return fail("unreachable", "不可达", "目标地址或端口无效");
    if (n.subnet && ipInCIDR(ip, n.subnet)) {
      targetNode = [...nodes.values()].find((nd) => nd.ip === ip);
      if (!targetNode) return fail("offline", "不可达", "目标设备不存在或离线");
    } else {
      const matches = (routes ?? []).filter((rt) => rt.cidr && ipInCIDR(ip, rt.cidr));
      matches.sort((a, b) => serviceCIDRBits(b.cidr) - serviceCIDRBits(a.cidr));
      route = matches[0];
      if (!route) return fail("unreachable", "不可达", "目标地址不在本网络或目标路由内");
      if (route.enabled === false) return fail("disabled", "不可达", "目标路由已关闭");
      if (route.status === "error") return fail("error", "不可达", route.lastError || "目标路由配置异常");
      if (route.status === "pending") return fail("pending", "未生效", route.lastError || "目标路由尚未生效");
      if (route.localState === "local-conflict" || route.localState === "local-conflict-forced") {
        return fail("local-conflict", "不可达", route.localReason || "与本地局域网冲突，已跳过");
      }
      targetNode = nodes.get(route.targetNodeId);
      if (!targetNode) return fail("offline", "不可达", "目标路由网关离线");
    }
  }

  const selfId = r?.self?.id || "";
  const isSelf = !!selfId && targetNode.id === selfId;
  if (!isSelf && !targetNode.online) return fail("offline", "不可达", "目标设备离线");
  if (route) {
    if (!targetNode.allowRelay || targetNode.relayError) {
      return fail("no-relay", "不可达", targetNode.relayError ? `目标路由网关不可用：${targetNode.relayError}` : "目标路由网关未允许中继");
    }
    if (route.localState === "self") {
      return { ok: true, state: "direct", label: "可用", reason: "", reachable: true, ip, port, settled: true };
    }
  }
  if (isSelf) return { ok: true, state: "direct", label: "可用", reason: "", reachable: true, ip, port, settled: true };

  const directMap: Record<string, PeerDirect> = n.relayPath?.peerDirect ?? {};
  const relayReady = (n.relayPath?.relayReady ?? 0) > 0;
  const relayV2 = n.relayPath?.mode === "relay-v2";
  const pd = directMap[targetNode.id];
  const path = effectivePath(pd, relayReady);
  const settled = !relayV2 || (!!pd && (path === "direct" || path === "relay"));
  if (path === "direct") return { ok: true, state: "direct", label: "可用", reason: "", reachable: true, ip, port, settled };
  if (path === "relay") return { ok: true, state: "relay", label: "可用（中继）", reason: "目标设备经中继", reachable: true, ip, port, settled };
  return {
    ok: true,
    state: "relay",
    label: "可用（中继）",
    reason: pd?.probeReady ? "正在验证直连，当前经中继" : "正在验证直连，当前经中继",
    reachable: true,
    ip,
    port,
    settled,
  };
}

function serviceRoutesForNetwork(n: NetInfo): RelayRoute[] {
  const r = peerDetails[n.networkId];
  return canManageNetwork(n)
    ? (ownerInfo[n.networkId]?.routes ?? r?.routes ?? [])
    : (r?.routes ?? ownerInfo[n.networkId]?.routes ?? []);
}

function serviceStatus(n: NetInfo, r: PeersResp | undefined, routes: RelayRoute[] | undefined, svc: NetworkService): ServiceStatus {
  if (n.dnsDomain && n.dnsReachable === false) {
    return {
      ok: false,
      state: "error",
      label: "DNS 不可达",
      reason: n.dnsError ? `中继 HUB DNS 不可达：${n.dnsError}；可改用目标 IP 访问` : "中继 HUB DNS 不可达；可改用目标 IP 访问",
    };
  }
  const topo = serviceTopologyStatus(n, r, routes, svc);
  if (!topo.reachable) return { ok: false, state: topo.state, label: topo.label, reason: topo.reason };
  if (!backend.probeServices) {
    return { ok: true, state: topo.state, label: topo.label, reason: topo.reason };
  }
  const key = serviceProbeKey(n.networkId, topo.ip, topo.port);
  const cached = serviceProbeCache[key];
  const fromCache = (entry: ServiceProbeCacheEntry): ServiceStatus => entry.ok
    ? { ok: true, state: topo.state, label: topo.label, reason: topo.reason }
    : { ok: false, state: "unreachable", label: "不可达", reason: serviceProbeReason(entry.code, entry.error) };
  if (!cached) {
    return { ok: false, state: "checking", label: "待检测", reason: "尚未检测服务端口" };
  }
  if (cached.pending) {
    return {
      ok: false,
      state: "checking",
      label: cached.at > 0 ? "检测中" : "待检测",
      reason: cached.at > 0 ? "正在重新检测服务端口" : "正在检测服务端口",
    };
  }
  return fromCache(cached);
}

function serviceProbeTargetsForNetwork(nid: string): ServiceProbeTargetInfo[] {
  const n = (status?.networks ?? []).find((x) => x.networkId === nid);
  if (!n || n.serverState === "gone") return [];
  const r = peerDetails[nid];
  const routes = serviceRoutesForNetwork(n);
  const targets: ServiceProbeTargetInfo[] = [];
  for (const svc of servicesInfo[nid] ?? []) {
    const topo = serviceTopologyStatus(n, r, routes, svc);
    if (!topo.reachable || !topo.ip || topo.port <= 0) continue;
    targets.push({ ip: topo.ip, port: topo.port, key: serviceProbeKey(nid, topo.ip, topo.port) });
  }
  return targets;
}

function cancelServiceProbes(): void {
  for (const controller of serviceProbeControllers) {
    controller.abort();
  }
  serviceProbeControllers.clear();
}

function queueServiceProbes(nid: string, targets: ServiceProbeTargetInfo[], force = false): void {
  if (!backend.probeServices || !targets.length) return;
  const unique = new Map<string, ServiceProbeTargetInfo>();
  for (const target of targets) {
    if (target.ip && target.port > 0) unique.set(target.key, target);
  }
  if (!unique.size) return;
  const request: Array<{ ip: string; port: number }> = [];
  const queuedKeys: string[] = [];
  for (const target of unique.values()) {
    const cached = serviceProbeCache[target.key];
    if (serviceProbeInflight.has(target.key)) continue;
    if (cached?.pending) continue;
    if (!force && cached) continue;
    serviceProbeCache[target.key] = {
      at: cached?.at ?? 0,
      pending: true,
      ok: cached?.ok ?? false,
      code: cached?.code,
      error: cached?.error,
    };
    serviceProbeInflight.add(target.key);
    queuedKeys.push(target.key);
    request.push({ ip: target.ip, port: target.port });
  }
  if (!request.length) return;
  const controller = new AbortController();
  serviceProbeControllers.add(controller);
  void backend.probeServices({ targets: request, force, signal: controller.signal }).then((resp) => {
    if (controller.signal.aborted) return;
    const resultMap = new Map<string, { ok?: boolean; code?: string; error?: string }>();
    for (const result of resp?.results ?? []) {
      resultMap.set(`${String(result.ip || "").trim()}|${Number(result.port) || 0}`, result);
    }
    const at = Date.now();
    for (const target of unique.values()) {
      if (!queuedKeys.includes(target.key)) continue;
      const result = resultMap.get(`${target.ip}|${target.port}`);
      serviceProbeCache[target.key] = {
        at,
        pending: false,
        ok: !!result?.ok,
        code: result?.ok ? "" : (result?.code || "failed"),
        error: result?.ok ? "" : (result?.error || ""),
      };
    }
  }).catch((err) => {
    if (controller.signal.aborted || (err && (err as Error).name === "AbortError")) {
      for (const key of queuedKeys) {
        const cur = serviceProbeCache[key];
        if (cur?.pending) {
          if (cur.at > 0) serviceProbeCache[key] = { ...cur, pending: false };
          else delete serviceProbeCache[key];
        }
      }
      return;
    }
    const at = Date.now();
    for (const key of queuedKeys) {
      serviceProbeCache[key] = { at, pending: false, ok: false, code: "request_failed", error: String(err) };
    }
  }).finally(() => {
    serviceProbeControllers.delete(controller);
    for (const key of queuedKeys) serviceProbeInflight.delete(key);
    if (detailNid === nid) renderNetworkDetail();
  });
}

function probeNetworkServices(nid: string, force = true): void {
  if (!backend.probeServices || !nid || document.hidden) return;
  const card = document.querySelector<HTMLElement>('[data-card="services"]');
  if (card && card.dataset.collapsed === "1") return;
  const targets = serviceProbeTargetsForNetwork(nid);
  if (!targets.length) return;
  queueServiceProbes(nid, targets, force);
}

// PathManager reports relay fallback after ~30s; allow one polling cycle on
// top so a relay-only peer is not probed while still marked discovering/probing.
const SERVICE_PROBE_MAX_WAIT_MS = 40000;
const SERVICE_PROBE_RETRY_MS = 500;
type ServiceProbeRequest = { force: boolean; startedAt: number; notBefore: number; timer: number | null };
const serviceProbeRequests = new Map<string, ServiceProbeRequest>();

function clearServiceProbeSchedule(nid?: string): void {
  if (nid) {
    const req = serviceProbeRequests.get(nid);
    if (req?.timer) window.clearTimeout(req.timer);
    serviceProbeRequests.delete(nid);
    return;
  }
  for (const req of serviceProbeRequests.values()) {
    if (req.timer) window.clearTimeout(req.timer);
  }
  serviceProbeRequests.clear();
}

// Probe only after member data is available and every reachable service
// target has a settled direct/relay path. Running while the path is still
// discovering/probing caches a premature unreachable result that survives
// until the next manual refresh.
function serviceProbeTargetsSettled(nid: string): boolean {
  const n = (status?.networks ?? []).find((x) => x.networkId === nid);
  if (!n || n.serverState === "gone") return true;
  const r = peerDetails[nid];
  if (!r) return false;
  const services = servicesInfo[nid];
  if (!services?.length) return true;
  const routes = serviceRoutesForNetwork(n);
  for (const svc of services) {
    const topo = serviceTopologyStatus(n, r, routes, svc);
    if (topo.reachable && !topo.settled) return false;
  }
  return true;
}

function scheduleServiceProbe(nid: string, force = true, delayMs = 0): void {
  if (!backend.probeServices || !nid) return;
  const existing = serviceProbeRequests.get(nid);
  if (existing) {
    existing.force = existing.force || force;
    if (delayMs > 0) existing.notBefore = Math.max(existing.notBefore, Date.now() + delayMs);
    return;
  }
  const now = Date.now();
  const req: ServiceProbeRequest = {
    force,
    startedAt: now,
    notBefore: now + Math.max(0, delayMs),
    timer: null,
  };
  serviceProbeRequests.set(nid, req);
  const check = () => {
    const cur = serviceProbeRequests.get(nid);
    if (!cur) return;
    cur.timer = null;
    if (detailNid !== nid) {
      serviceProbeRequests.delete(nid);
      return;
    }
    const t = Date.now();
    if (document.hidden) {
      cur.timer = window.setTimeout(check, 1000);
      return;
    }
    if (t < cur.notBefore) {
      cur.timer = window.setTimeout(check, Math.min(1000, cur.notBefore - t));
      return;
    }
    if (!serviceProbeTargetsSettled(nid) && t - cur.startedAt < SERVICE_PROBE_MAX_WAIT_MS) {
      cur.timer = window.setTimeout(check, SERVICE_PROBE_RETRY_MS);
      return;
    }
    const forceNow = cur.force;
    serviceProbeRequests.delete(nid);
    probeNetworkServices(nid, forceNow);
  };
  req.timer = window.setTimeout(check, Math.max(0, delayMs));
}

function scheduleStartupServiceProbe(nid: string): void {
  if (!nid) return;
  const delay = isAndroidClient() ? 1500 : 250;
  scheduleServiceProbe(nid, true, delay);
}

function serviceSummaryHTML(n: NetInfo, services: NetworkService[] | undefined, canManage: boolean, r: PeersResp | undefined, routes: RelayRoute[] | undefined): string {
  const list = services ?? [];
  const dnsReady = isDnsReadyForServices(n, r);
  const dnsUnreachable = !!n.dnsDomain && n.dnsReachable === false;
  if (!canManage && !list.length) return "";
  const copyIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" width="13" height="13" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg>';
  const arrow = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 12h15"/><path d="m13 6 6 6-6 6"/></svg>';
  const cross = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg>';
  const unavailable = list.length > 0 && !dnsReady && !dnsUnreachable;
  const rowStates = list.map((svc) => ({ svc, st: serviceStatus(n, r, routes, svc) }));
  const rows = rowStates.map(({ svc, st }) => {
    const url = serviceUrl(n, svc, r);
    const host = serviceDomain(n, svc, r) || svc.label;
    const display = url || host;
    const state = st.state;
    const pendingState = st.state === "checking" || st.state === "pending";
    const icon = st.ok ? arrow : pendingState ? "…" : cross;
    const label = st.label;
    const stateTitle = st.ok
      ? (st.state === "relay" ? `可用（中继）：${st.reason || "目标设备经中继"}` : "可用：服务目标可达")
      : (st.reason ? `${st.label}：${st.reason}` : st.label);
    return `<div class="subnet-route-row service-row${st.ok ? "" : " service-row-unreachable"}">
      <span class="service-name-cell" title="${esc(svc.name)}"><span class="subnet-route-node service-name">${esc(svc.name)}</span></span>
      <span class="subnet-route-state ${state} has-tooltip" role="img" aria-label="${esc(stateTitle)}" title="${esc(stateTitle)}">${icon}</span>
      <button type="button" class="subnet-route-cidr service-url" data-open-service="${esc(url)}" title="${esc(display)}">${esc(display)}</button>
      <button type="button" class="service-copy" data-copy-service-url="${esc(url)}" title="复制地址" aria-label="复制地址">${copyIcon}</button>
    </div>`;
  }).join("");
  const config = canManage
    ? `<button type="button" class="btn ghost sm detail-action-label" data-services-config title="管理快捷服务" aria-label="管理快捷服务">${ICON_CONFIG}<span>配置</span></button>`
    : "";
  let empty = "";
  if (services === undefined) empty = "加载中…";
  else if (canManage) empty = dnsReady ? "暂未配置快捷服务，点击右上角配置" : "暂未配置快捷服务，点击右上角配置（开启中继 HUB 与 .snet 域名后生效）";

  const notice = dnsUnreachable
    ? `<details class="cgnat-compact service-dns-banner" role="note" data-detail-keep-open="service-dns">
        <summary><span class="cgnat-mark">!</span><span class="cgnat-text">中继 HUB DNS 不可达，*.${esc(n.dnsDomain || "snet")} 暂时无法解析</span><svg class="warn-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" width="14" height="14" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg></summary>
        <p>虚拟 IP、目标 IP 直连和已建立的隧道不受影响，使用 IP 仍可访问。${n.dnsError ? `原因：${esc(n.dnsError)}。` : ""}DNS 恢复后会自动重新解析。</p>
      </details>`
    : unavailable
      ? `<div class="service-unavailable-note" role="note"><span class="ingress-exposure-mark">!</span><span>快捷服务暂不可用：所依赖的中继 HUB 或 .snet 域名未开启。开启后将自动恢复。</span></div>`
      : "";
  const bodyRows = rows;
  const actions = config ? `<div class="detail-head-actions">${config}</div>` : "";
  return detailCardHTML({
    card: "services",
    title: "快捷服务",
    hint: `${list.length} 个`,
    actions,
    body: `${notice}<div class="subnet-route-list">${bodyRows || `<div class="subnet-route-empty">${empty}</div>`}</div>`,
  });
}

function nodeHasScreenShareCapability(nd: NetNode): boolean {
  const caps = nd.capabilities ?? [];
  return caps.some((c) => String(c).toLowerCase() === "screen-share") || String(nd.platform || "").toLowerCase() === "android";
}

function nodeHasFileTransferCapability(nd: NetNode): boolean {
  const caps = nd.capabilities ?? [];
  return caps.some((c) => String(c).toLowerCase() === "file-transfer");
}

function nodeSSHPort(nd: NetNode): number {
  const caps = nd.capabilities ?? [];
  for (const raw of caps) {
    const c = String(raw || "").toLowerCase().trim();
    if (c === "remote-ssh") return 2222;
    if (c.startsWith("remote-ssh:")) {
      const p = Number(c.slice("remote-ssh:".length));
      if (Number.isInteger(p) && p > 0 && p <= 65535) return p;
    }
  }
  return 0;
}

type MemberView = {
  nd: NetNode;
  isSelf: boolean;
  online: boolean;
  state: "self" | "direct" | "relay" | "offline";
  label: string;
  pathHTML: string;
  crown: string;
  statusDot: string;
  shownDeviceName: string;
  deviceName: string;
  hubName: string;
  public4: string;
  public6: string;
  showPublic6: boolean;
  last: string;
  fqdn: string;
  dnsUrl: string;
  wgExport?: WireGuardExport;
  canScreenShare: boolean;
  canFileTransfer: boolean;
  canSelfFiles: boolean;
  canSSH: boolean;
  canRename: boolean;
  canEditIP: boolean;
  canTest: boolean;
  canKick: boolean;
};

function memberViewFor(n: NetInfo, r: PeersResp, canManage: boolean, selfRole: string, nd: NetNode): MemberView {
  const self = r.self;
  const connected = n.active === true && n.serverState !== "gone";
  const isSelf = nd.ip === n.ip || (!!self && nd.id === self.id);
  const online = connected && !!nd.online;
  const directMap: Record<string, PeerDirect> = n.relayPath?.peerDirect ?? {};
  const relayReady = (n.relayPath?.relayReady ?? 0) > 0;
  const pd = directMap[nd.id];
  const cardArrow = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 12h15"/><path d="m13 6 6 6-6 6"/></svg>';
  const cardCross = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg>';
  let state: "self" | "direct" | "relay" | "offline";
  let label: string;
  if (isSelf) {
    state = "self"; label = "当前设备";
  } else if (!online) {
    state = "offline"; label = connected ? "节点离线" : "当前网络未连接";
  } else {
    const p = effectivePath(pd, relayReady);
    if (p === "direct") { state = "direct"; const kind = directKindLabel(pd); label = `在线 · 与节点直连${kind ? `（${kind}）` : ""}`; }
    else if (p === "relay") { state = "relay"; label = "在线 · 与节点中继"; }
    else { state = "relay"; label = pd?.probeReady ? "在线 · 正在验证直连，当前使用中继" : "在线 · 正在尝试直连，当前使用中继"; }
  }
  const pathHTML = isSelf
    ? '<span class="member-summary-self" role="status" title="当前设备">本设备</span>'
    : `<span class="member-summary-state ${state}" role="img" aria-label="${esc(label)}" title="${esc(label)}">${state === "offline" ? cardCross : cardArrow}</span>`;
  const role = String(isSelf ? selfRole : (nd.role || "member")).trim().toLowerCase();
  const crown = role === "owner" && !nd.isHub
    ? `<span class="network-owner-mark" title="我创建的网络" aria-label="我创建的网络">${ICON_CROWN}</span>`
    : "";
  const dotOnline = isSelf ? connected : online;
  const statusDot = `<span class="status-dot ${dotOnline ? "ok" : "off"}" title="${dotOnline ? "在线" : "离线"}"></span>`;
  const shownDeviceName = selfAwareDeviceName(nd, isSelf);
  const deviceName = shownDeviceName || displayDeviceID(nd.deviceId);
  const nameHTML = deviceName ? (shownDeviceName ? esc(deviceName) : `<span class="muted mono">${esc(deviceName)}</span>`) : "-";
  const hubName = nd.isHub
    ? `<span class="hub-name">${statusDot}<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="14" height="14"><path d="M17.5 19a4.5 4.5 0 0 0 .5-8.97A6.5 6.5 0 0 0 5.2 12.2 3.5 3.5 0 0 0 6.5 19h11Z"/></svg> 中继HUB</span>`
    : `${statusDot}${crown}${nameHTML}`;
  const selfPublic = n.relayPath?.publicIP || nd.publicIPv4 || (isPublicEndpoint4(nd.endpoint) ? nd.endpoint : "");
  const peerPublic = [nd.publicIPv4, pd?.public, pd?.addr, pd?.lan, nd.endpoint].find(isPublicEndpoint4) || "";
  const public4 = isSelf
    ? (selfPublic || "未检测到公网地址")
    : (peerPublic || "未检测到公网地址");
  const selfV6 = nd.publicIPv6 || nd.endpointV6 || "";
  const public6 = isSelf ? (selfV6 || "未检测到IPv6信息") : (pd?.ipv6 || nd.endpointV6 || "-");
  const showPublic6 = isSelf ? true : public6 !== "-" && public6 !== public4;
  const last = isSelf
    ? (connected ? "当前设备" : "已断开")
    : (connected ? lastActiveLabel(pd, online) : "未连接");
  const fqdn = nd.dnsName && n.dnsDomain ? `${nd.dnsName}.${n.dnsDomain}` : "";
  const dnsUrl = fqdn ? `http://${fqdn}` : "";
  const wgExport = canManage && nd.deviceId?.startsWith("wg-") ? wgExports[n.networkId]?.[nd.id] : undefined;
  return {
    nd, isSelf, online, state, label, pathHTML, crown, statusDot, shownDeviceName, deviceName, hubName,
    public4, public6, showPublic6, last, fqdn, dnsUrl, wgExport,
    canScreenShare: !isSelf && connected && online && nodeHasScreenShareCapability(nd),
    canFileTransfer: !isSelf && connected && online && !!backend.offerFileTransfer && nodeHasFileTransferCapability(nd),
    canSelfFiles: isSelf && !isAndroidClient() && !!backend.selfFilesList && !!backend.selfFilesUpload && !!backend.selfFilesDownload,
    canSSH: !isAndroidClient() && !!backend.openSshWindow && (isSelf || (connected && online && nodeSSHPort(nd) > 0)),
    canRename: !nd.isHub && (canManage || isSelf),
    canEditIP: canManage && !nd.isHub,
    canTest: !isSelf && canManage,
    canKick: !isSelf && canManage,
  };
}

function memberRowHTML(n: NetInfo, vm: MemberView): string {
  const nd = vm.nd;
  const fullName = vm.shownDeviceName || vm.deviceName || "成员";
  const fileBtn = vm.canSelfFiles
    ? `<button type="button" class="member-card-action-btn member-card-file-btn" data-self-files-open="1" data-self-files-nid="${esc(n.networkId)}" title="本机共享文件" aria-label="打开本机共享文件">${ICON_FILE_TRANSFER}</button>`
    : vm.canFileTransfer
    ? `<button type="button" class="member-card-action-btn member-card-file-btn" data-file-send="${esc(nd.id)}" data-file-send-nid="${esc(n.networkId)}" title="发送文件" aria-label="向 ${esc(fullName)} 发送文件">${ICON_FILE_TRANSFER}</button>`
    : "";
  const screenBtn = vm.canScreenShare
    ? `<button type="button" class="member-card-action-btn member-card-screen-btn" data-view-screen="${esc(nd.id)}" data-view-nid="${esc(n.networkId)}" title="查看屏幕" aria-label="请求查看 ${esc(fullName)} 的屏幕">${ICON_SCREEN}</button>`
    : "";
  const sshBtn = vm.canSSH
    ? `<button type="button" class="member-card-action-btn member-card-ssh-btn" data-ssh-open="${esc(nd.id)}" data-ssh-nid="${esc(n.networkId)}" data-ssh-name="${esc(fullName)}" title="SSH 终端" aria-label="打开 ${esc(fullName)} 的 SSH 终端">${ICON_SSH}</button>`
    : "";
  return `<article class="member-card${vm.isSelf ? " self" : ""}${vm.online ? "" : " offline"}" data-member-id="${esc(nd.id)}">
      <div class="member-card-head">
        <div class="member-card-name">
          <button type="button" class="member-name-btn" data-member-info="${esc(nd.id)}" data-member-nid="${esc(n.networkId)}" title="查看成员信息：${esc(fullName)}" aria-label="查看 ${esc(fullName)} 的成员信息">
            <span class="member-name-text">${vm.hubName}</span>
          </button>
        </div>
        <div class="member-card-status">${vm.pathHTML}</div>
        <div class="member-card-right">
          ${fileBtn}${screenBtn}${sshBtn}
          <button type="button" class="member-card-ip-btn" data-copy-ip="${esc(nd.ip || "")}" title="${nd.ip ? "点击复制虚拟 IP" : "无虚拟 IP"}" ${nd.ip ? "" : "disabled"}><code class="member-card-ip">${esc(nd.ip || "-")}</code></button>
        </div>
      </div>
    </article>`;
}

function memberInfoCopyRow(label: string, value: string, copyAttr: string, copyValue: string, disabled = false): string {
  const copyIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" width="13" height="13" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg>';
  return `<div class="member-info-row">
      <span class="member-info-label">${esc(label)}</span>
      <button type="button" class="member-device-id member-info-copy" ${copyAttr}="${esc(copyValue)}" title="${disabled ? `无${esc(label)}` : `点击复制${esc(label)}`}" ${disabled ? "disabled" : ""}>
        <code>${esc(value || "-")}</code>${copyIcon}
      </button>
    </div>`;
}

function memberInfoActionsHTML(n: NetInfo, vm: MemberView): string {
  const nd = vm.nd;
  const buttons: string[] = [];
  if (vm.canSelfFiles) {
    buttons.push(`<button type="button" class="btn ghost sm member-interact-btn" data-self-files-open="1" data-self-files-nid="${esc(n.networkId)}" title="浏览和管理本机共享目录">
      ${ICON_FILE_TRANSFER}<span>本机文件</span>
    </button>`);
  }
  if (vm.canFileTransfer) {
    buttons.push(`<button type="button" class="btn ghost sm member-interact-btn" data-file-send="${esc(nd.id)}" data-file-send-nid="${esc(n.networkId)}" title="向该成员发送文件">
      ${ICON_FILE_TRANSFER}<span>发送文件</span>
    </button>`);
  }
  if (vm.canScreenShare) {
    buttons.push(`<button type="button" class="btn ghost sm member-interact-btn" data-view-screen="${esc(nd.id)}" data-view-nid="${esc(n.networkId)}" title="请求查看该成员的屏幕">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" width="14" height="14" aria-hidden="true"><rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8M12 17v4"/></svg>
      <span>查看屏幕</span>
    </button>`);
  }
  if (vm.canSSH) {
    const sshName = vm.shownDeviceName || vm.deviceName || "成员";
    buttons.push(`<button type="button" class="btn ghost sm member-interact-btn" data-ssh-open="${esc(nd.id)}" data-ssh-nid="${esc(n.networkId)}" data-ssh-name="${esc(sshName)}" title="打开 SSH 与 AI 终端窗口">
      ${ICON_SSH}<span>SSH 终端</span>
    </button>`);
  }
  if (vm.canRename) {
    const renameAttrs = vm.isSelf
      ? `data-detail-rename="${esc(localDeviceName() || nd.deviceName || "")}"`
      : `data-detail-rename-node="${esc(nd.id)}" data-rename-name="${esc(nd.deviceName || "")}" data-rename-nid="${esc(n.networkId)}"`;
    buttons.push(`<button type="button" class="btn ghost sm" ${renameAttrs}>重命名设备</button>`);
  }
  if (vm.canEditIP) {
    buttons.push(`<button type="button" class="btn ghost sm" data-detail-edit-ip="${esc(nd.id)}" data-edit-ip-nid="${esc(n.networkId)}" data-current-ip="${esc(nd.ip || "")}" title="修改虚拟 IP">修改 IP</button>`);
  }
  if (vm.canTest) {
    buttons.push(`<button type="button" class="btn ghost sm" data-detail-ping="${esc(nd.id)}" data-ping-nid="${esc(n.networkId)}" data-ping-target="${esc(nd.ip || "")}" title="测试与该设备的连接响应速度与丢包">测试连接</button>`);
  }
  if (vm.wgExport) {
    buttons.push(`<button type="button" class="btn ghost sm" data-wg-config="${esc(nd.id)}" data-wg-name="${esc(nd.deviceName || "WireGuard 客户端")}">查看 WireGuard 配置</button>`);
  }
  if (vm.canKick) {
    buttons.push(`<button type="button" class="btn danger ghost sm member-info-danger" data-detail-kick="${esc(nd.id)}" ${nd.isHub ? 'data-hub="1"' : ""}>${nd.isHub ? "移除" : "踢出"}</button>`);
  }
  if (!buttons.length) return "";
  return `<div class="member-info-section">
      <div class="member-info-section-title">操作</div>
      <div class="member-info-actions">${buttons.join("")}</div>
    </div>`;
}

function memberInfoHTML(n: NetInfo, r: PeersResp, canManage: boolean, selfRole: string, nd: NetNode): string {
  const vm = memberViewFor(n, r, canManage, selfRole, nd);
  const publicLines = canManage && !nd.isHub
    ? `<div class="member-info-row"><span class="member-info-label">公网 IP</span><span class="member-info-value"><code class="member-endpoint">${esc(vm.public4)}</code>${vm.showPublic6 ? `<code class="member-endpoint member-endpoint-v6">${esc(vm.public6)}</code>` : ""}</span></div>`
    : "";
  const hubRole = nd.isHub
    ? `<div class="member-hub-role">
        <b>官方 WireGuard Hub（公网访问数据面）</b>
        <p>为处于 NAT 或防火墙后的设备提供稳定的公网接入点。</p>
        <ul>
          <li>公网访问（域名 → 设备 SNET IP:port）经 Hub 的 WireGuard 接口转发到目标设备。</li>
          <li>只转发端到端加密的 WireGuard 流量，不解析业务内容，也不保存流量。</li>
          <li>由协调服务自动加入网络；移除后公网访问会停止，重新创建公网映射会自动恢复。</li>
        </ul>
        <p class="member-hub-meta">节点 ID <code>${esc(nd.id || "-")}</code> · 虚拟 IP <code>${esc(nd.ip || "-")}</code></p>
      </div>`
    : "";
  return `<div class="member-info">
    <div class="member-info-head">
      <div class="member-info-title"><span class="member-name-text">${vm.hubName}</span></div>
      <div class="member-info-state">${vm.pathHTML}</div>
    </div>
    <div class="member-info-section">
      <div class="member-info-section-title">连接信息</div>
      ${memberInfoCopyRow("虚拟 IP", nd.ip || "-", "data-copy-ip", nd.ip || "", !nd.ip)}
      <div class="member-info-row"><span class="member-info-label">状态</span><span class="member-info-value">${esc(vm.label)}</span></div>
      <div class="member-info-row"><span class="member-info-label">最后活跃</span><span class="member-info-value">${esc(vm.last)}</span></div>
      ${publicLines}
    </div>
    <div class="member-info-section">
      <div class="member-info-section-title">设备标识</div>
      ${memberInfoCopyRow("设备 ID", nd.deviceId ? displayDeviceID(nd.deviceId) : "-", "data-copy-device-id", nd.deviceId || "", !nd.deviceId)}
      ${memberInfoCopyRow("节点 ID", nd.id || "-", "data-copy-node-id", nd.id || "", !nd.id)}
      ${vm.fqdn ? memberInfoCopyRow("域名", vm.fqdn, "data-copy-dns", vm.dnsUrl) : ""}
      ${hubRole}
    </div>
    ${memberInfoRoleSection(n, vm, selfRole, nd)}
    ${memberInfoActionsHTML(n, vm)}
  </div>`;
}

function memberInfoRoleSection(n: NetInfo, vm: MemberView, selfRole: string, nd: NetNode): string {
  const role = String(vm.isSelf ? selfRole : (nd.role || "member")).trim().toLowerCase();
  const canAssign = selfRole === "owner" && !vm.isSelf && !nd.isHub && role !== "owner";
  if (!canAssign) {
    if (nd.isHub) return "";
    return `<div class="member-info-section">
      <div class="member-info-section-title">角色权限</div>
      <div class="member-info-row"><span class="member-info-label">网络角色</span><span class="member-info-value">${esc(roleLabel(role))}</span></div>
    </div>`;
  }
  const ownerDisabled = !nd.deviceId || nd.deviceId.startsWith("wg-");
  return `<div class="member-info-section">
    <div class="member-info-section-title">角色权限</div>
    <div class="member-info-row">
      <span class="member-info-label">网络角色</span>
      <select class="role-select" data-member-role="${esc(nd.id)}" data-cur="${esc(role)}" data-nid="${esc(n.networkId)}">
        <option value="member" ${role === "member" ? "selected" : ""}>成员</option>
        <option value="admin" ${role === "admin" ? "selected" : ""}>管理员</option>
        <option value="owner" ${role === "owner" ? "selected" : ""} ${ownerDisabled ? "disabled" : ""}>创建者（转交所有权）</option>
      </select>
    </div>
  </div>`;
}

async function kickMemberFromUI(nid: string, nodeId: string, isHub: boolean, btn?: HTMLButtonElement): Promise<boolean> {
  const title = isHub ? "移除中继HUB" : "移除成员";
  const message = isHub
    ? "移除中继HUB后，公网访问将停止，通过该中继HUB接入的第三方设备将断开连接。确定吗？"
    : "移除该成员？该设备将立即断开。";
  if (!(await confirmDialog(title, message, true))) return false;
  const original = btn?.textContent ?? "";
  if (btn) {
    btn.disabled = true;
    btn.textContent = "移除中…";
  }
  try {
    const r = await ctlOrClean(nid, "移除成员", () => backend.kick({ nid, nodeId }));
    if (r === null) return false;
    toast("已移除成员");
    delete peerDetails[nid];
    await refreshPeerSubnets(true);
    await refresh();
    return true;
  } catch (err) {
    toast(String(err), "err");
    if (btn) {
      btn.disabled = false;
      btn.textContent = original;
    }
    return false;
  }
}

function bindMemberInfoActions(body: HTMLElement, nid: string, nodeId: string): void {
  body.addEventListener("click", async (e) => {
    const target = e.target as HTMLElement;
    const copyIP = target.closest<HTMLButtonElement>("[data-copy-ip]");
    if (copyIP) {
      const ip = copyIP.dataset.copyIp || "";
      if (ip) await copyText(ip, copyIP);
      return;
    }
    const copyDevice = target.closest<HTMLButtonElement>("[data-copy-device-id]");
    if (copyDevice) {
      const id = copyDevice.dataset.copyDeviceId || "";
      if (id) await copyText(id, copyDevice);
      return;
    }
    const copyNode = target.closest<HTMLButtonElement>("[data-copy-node-id]");
    if (copyNode) {
      const id = copyNode.dataset.copyNodeId || "";
      if (id) await copyText(id, copyNode);
      return;
    }
    const copyDns = target.closest<HTMLButtonElement>("[data-copy-dns]");
    if (copyDns) {
      const dns = copyDns.dataset.copyDns || "";
      if (dns) await copyText(dns, copyDns);
      return;
    }
    const selfFilesBtn = target.closest<HTMLButtonElement>("[data-self-files-open]");
    if (selfFilesBtn) {
      closeModal();
      openSelfFileManager();
      return;
    }
    const sendFile = target.closest<HTMLButtonElement>("[data-file-send]");
    if (sendFile) {
      const targetNid = sendFile.dataset.fileSendNid || nid;
      const targetNodeId = sendFile.dataset.fileSend || nodeId;
      closeModal();
      openFileTransferSendModal(targetNid, targetNodeId);
      return;
    }
    const viewScreen = target.closest<HTMLButtonElement>("[data-view-screen]");
    if (viewScreen) {
      closeModal();
      void openScreenShareViewerWindow(nid, nodeId);
      return;
    }
    const sshOpen = target.closest<HTMLButtonElement>("[data-ssh-open]");
    if (sshOpen) {
      closeModal();
      void openSSHWindowFor(sshOpen.dataset.sshNid || nid, sshOpen.dataset.sshOpen || nodeId, sshOpen.dataset.sshName || "");
      return;
    }
    const rename = target.closest<HTMLButtonElement>("[data-detail-rename]");
    if (rename) {
      openRenameDeviceModal(rename.dataset.detailRename || "");
      return;
    }
    const renameNode = target.closest<HTMLButtonElement>("[data-detail-rename-node]");
    if (renameNode) {
      openRenameDeviceModal(renameNode.dataset.renameName || "", {
        nid: renameNode.dataset.renameNid || nid,
        nodeId: renameNode.dataset.detailRenameNode || nodeId,
      });
      return;
    }
    const editIP = target.closest<HTMLButtonElement>("[data-detail-edit-ip]");
    if (editIP) {
      openEditIPModal(editIP.dataset.editIpNid || nid, editIP.dataset.detailEditIp || nodeId, editIP.dataset.currentIp || "");
      return;
    }
    const ping = target.closest<HTMLButtonElement>("[data-detail-ping]");
    if (ping) {
      await runPeerTest(ping);
      return;
    }
    const wg = target.closest<HTMLButtonElement>("[data-wg-config]");
    if (wg) {
      openWireGuardConfigModal(nid, wg.dataset.wgConfig || nodeId, undefined, wg.dataset.wgName || "");
      return;
    }
    const kick = target.closest<HTMLButtonElement>("[data-detail-kick]");
    if (kick) {
      const removed = await kickMemberFromUI(nid, nodeId, kick.dataset.hub === "1", kick);
      if (removed) closeModal();
      return;
    }
  });
  body.addEventListener("change", async (e) => {
    const sel = (e.target as HTMLElement).closest<HTMLSelectElement>("[data-member-role]");
    if (!sel) return;
    const newRole = sel.value;
    const oldRole = sel.dataset.cur || "member";
    if (newRole === oldRole) return;
    const targetNid = sel.dataset.nid || nid;
    const targetNode = sel.dataset.memberRole || nodeId;
    if (!backend.setRole) {
      sel.value = oldRole;
      toast("当前平台不支持修改角色", "err");
      return;
    }
    const msg = newRole === "owner"
      ? "转交网络所有权给该成员？原创建者将变为普通成员。"
      : `将该成员设为「${roleLabel(newRole)}」？`;
    if (!(await confirmDialog("修改角色", msg, true))) {
      sel.value = oldRole;
      return;
    }
    sel.disabled = true;
    try {
      const r = await ctlOrClean(targetNid, "修改角色", () => backend.setRole!({ nid: targetNid, nodeId: targetNode, role: newRole }));
      if (r === null) { sel.disabled = false; sel.value = oldRole; return; }
      toast("角色已更新");
      closeModal();
      await refresh();
    } catch (err) {
      toast(String(err), "err");
      sel.disabled = false;
      sel.value = oldRole;
    }
  });
}

function openMemberInfoModal(nid: string, nodeId: string): void {
  const n = (status?.networks ?? []).find((x) => x.networkId === nid);
  const r = peerDetails[nid];
  if (!n || !r) {
    toast("成员信息暂不可用，请稍后重试", "err");
    return;
  }
  const self = r.self;
  const nd = self && self.id === nodeId ? self : (r.peers ?? []).find((p) => p.id === nodeId);
  if (!nd) {
    toast("该成员已不在当前网络中", "err");
    return;
  }
  const canManage = canManageNetwork(n);
  const selfRole = networkRole(n);
  openModal({
    title: "成员信息",
    className: "member-info-modal",
    body: memberInfoHTML(n, r, canManage, selfRole, nd),
    footer: '<button data-close class="btn ghost">关闭</button>',
    onBody: (body) => bindMemberInfoActions(body, nid, nodeId),
  });
}

function memberCardsHTML(n: NetInfo, r: PeersResp | undefined, canManage: boolean, selfRole: string): string {
  const invite = canManage
    ? `<button type="button" class="btn ghost sm detail-action-label" data-detail-act="invite" title="邀请成员" aria-label="邀请成员">${ICON_INVITE}<span>邀请</span></button>`
    : "";
  const actions = invite ? `<div class="detail-head-actions">${invite}</div>` : "";
  if (!r) return detailCardHTML({ card: "members", title: "成员", hint: "加载中…", actions, body: `<p class="hint member-empty">${peerErrors[n.networkId] ? "该网络已失效或加载失败" : "正在获取成员信息…"}</p>`, className: "member-section" });
  const self = r.self;

  // A stopped network has no live tunnel, so peer snapshots from before the
  // disconnect must not keep rendering "online"/"relay" labels.
  const connected = n.active === true && n.serverState !== "gone";
  const list = sortMemberList(self ? [self, ...(r.peers ?? [])] : (r.peers ?? []), self, connected)
    .filter((nd) => !nd.isHub);
  if (!list.length) return detailCardHTML({ card: "members", title: "成员", hint: "0 位", actions, body: `<p class="hint member-empty">暂无成员信息</p>`, className: "member-section" });
  const cards = list.map((nd) => memberRowHTML(n, memberViewFor(n, r, canManage, selfRole, nd))).join("");
  return detailCardHTML({ card: "members", title: "成员", hint: `${list.length} 位`, actions, body: `<div class="member-grid">${cards}</div>`, className: "member-section" });
}

function openRenameDeviceModal(current: string, target?: { nid: string; nodeId: string }) {
  openModal({
    title: "重命名设备",
    body: `<div class="row"><label>设备名称</label><input id="rename-device-name" type="text" maxlength="64" value="${esc(current)}" placeholder="例如：办公室 Mac" autocomplete="off" /></div>
      <p class="hint">名称会同步到所有已加入网络的成员列表。</p>
      <p class="msg" id="rename-device-result"></p>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="rename-device-save" class="btn">保存</button>`,
    onBody: (body) => {
      const input = body.querySelector<HTMLInputElement>("#rename-device-name")!;
      const result = body.querySelector<HTMLElement>("#rename-device-result")!;
      const btn = body.querySelector<HTMLButtonElement>("#rename-device-save")!;
      const save = async () => {
        const name = input.value.trim();
        if (!name) { result.textContent = "设备名称不能为空"; return; }
        btn.disabled = true;
        result.className = "msg";
        result.textContent = "保存中…";
        try {
          if (target) await backend.renameNodeDevice({ nid: target.nid, nodeId: target.nodeId, name });
          else await backend.renameDevice(name);
          toast("设备名称已更新");
          closeModal();
          await refreshAfterDeviceChange();
        } catch (e) {
          result.className = "msg";
          result.textContent = `保存失败: ${e}`;
          btn.disabled = false;
        }
      };
      btn.addEventListener("click", () => void save());
      input.addEventListener("keydown", (e) => { if (e.key === "Enter") void save(); });
      setTimeout(() => input.focus(), 30);
    },
  });
}

function openEditIPModal(nid: string, nodeId: string, current: string) {
  const net = (status?.networks ?? []).find((n) => n.networkId === nid) ?? ownerInfo[nid];
  const subnet = net?.subnet || "";
  const parts = subnet.split("/");
  const prefix = Number(parts[1]);
  const base = (parts[0] || "").split(".").map((v) => Number(v));
  if (parts.length !== 2 || !Number.isInteger(prefix) || prefix < 8 || prefix > 24 || base.length !== 4 || base.some((v) => !Number.isInteger(v))) {
    openModal({
      title: "修改虚拟 IP",
      body: `<p class="msg">无法读取当前网络网段，已禁止编辑虚拟 IP。</p>`,
      footer: `<button data-close class="btn ghost">关闭</button>`,
    });
    return;
  }
  const currentParts = current.split(".").map((v) => Number(v));
  const maskOctet = (i: number): number => {
    const bits = prefix - i * 8;
    if (bits >= 8) return 255;
    if (bits <= 0) return 0;
    return (0xff << (8 - bits)) & 0xff;
  };
  const octets = [0, 1, 2, 3].map((i) => {
    const mask = maskOctet(i);
    const fixed = base[i] & mask;
    let min = fixed;
    let max = fixed + (255 - mask);
    // The last octet cannot be the network or broadcast address.
    if (i === 3) { min = Math.max(min, 1); max = Math.min(max, 254); }
    const initial = Number.isInteger(currentParts[i]) && currentParts[i] >= min && currentParts[i] <= max
      ? currentParts[i]
      : (mask === 255 ? base[i] : min);
    return { mask, min, max, initial };
  });
  const segment = (i: number) => {
    if (octets[i].mask === 255) {
      return `<span class="ip-locked" title="由网络网段固定">${octets[i].initial}</span>`;
    }
    return `<input class="ip-octet" inputmode="numeric" pattern="[0-9]*" maxlength="3" value="${octets[i].initial}" data-index="${i}" data-min="${octets[i].min}" data-max="${octets[i].max}" aria-label="IP 第 ${i + 1} 段（${octets[i].min}-${octets[i].max}）" />`;
  };
  openModal({
    title: "修改虚拟 IP",
    body: `<div class="ip-edit-row">
        <label>虚拟 IP</label>
        <div class="ip-segmented">${segment(0)}<span>.</span>${segment(1)}<span>.</span>${segment(2)}<span>.</span>${segment(3)}</div>
      </div>
      <p class="hint">当前网段 <code>${esc(subnet)}</code>：灰色段由网段固定，只能编辑高亮数字段。</p>
      <p class="hint">IP 必须位于该网段内，且不能与其他成员重复。</p>
      <p class="msg" id="edit-node-ip-result"></p>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="edit-node-ip-save" class="btn">保存</button>`,
    onBody: (body) => {
      const inputs = Array.from(body.querySelectorAll<HTMLInputElement>(".ip-octet"));
      const result = body.querySelector<HTMLElement>("#edit-node-ip-result")!;
      const btn = body.querySelector<HTMLButtonElement>("#edit-node-ip-save")!;

      const normalize = (input: HTMLInputElement) => {
        input.value = input.value.replace(/\D/g, "").slice(0, 3);
      };
      inputs.forEach((input, idx) => {
        input.addEventListener("input", () => {
          normalize(input);
          if (input.value.length >= 3 && idx < inputs.length - 1) inputs[idx + 1].focus();
        });
        input.addEventListener("keydown", (e) => {
          if (e.key === ".") {
            e.preventDefault();
            if (idx < inputs.length - 1) inputs[idx + 1].focus();
          } else if (e.key === "Backspace" && input.value === "" && idx > 0) {
            e.preventDefault();
            inputs[idx - 1].focus();
          } else if (e.key === "ArrowLeft" && input.selectionStart === 0 && idx > 0) {
            inputs[idx - 1].focus();
          } else if (e.key === "ArrowRight" && input.selectionStart === input.value.length && idx < inputs.length - 1) {
            inputs[idx + 1].focus();
          }
        });
        input.addEventListener("paste", (e) => {
          const text = (e.clipboardData?.getData("text") || "").trim();
          const pasted = text.split(".").map((v) => Number(v));
          if (!/^\d{1,3}(\.\d{1,3}){3}$/.test(text) || pasted.some((v) => v > 255)) return;
          e.preventDefault();
          for (const input of inputs) {
            const idx = Number(input.dataset.index);
            input.value = String(pasted[idx] ?? "");
          }
          inputs[inputs.length - 1]?.focus();
        });
      });

      const readIP = (): string => {
        const values = octets.map((o, i) => {
          const input = body.querySelector<HTMLInputElement>(`.ip-octet[data-index="${i}"]`);
          if (!input) return o.mask === 255 ? o.initial : o.min;
          const n = Number(input.value.trim());
          if (input.value.trim() === "" || !Number.isInteger(n)) throw new Error("请填写完整的 IPv4 地址");
          if (n < o.min || n > o.max) {
            throw new Error(`第 ${i + 1} 段必须在 ${o.min}–${o.max} 之间`);
          }
          return n;
        });
        return values.join(".");
      };

      const save = async () => {
        try {
          const ip = readIP();
          btn.disabled = true;
          result.className = "msg"; result.textContent = "保存中…";
          try {
            await backend.setNodeIP({ nid, nodeId, ip });
            toast("虚拟 IP 已更新");
            closeModal();
            await refreshAfterDeviceChange();
          } catch (e) {
            result.className = "msg"; result.textContent = `保存失败: ${String(e).replace(/^Error:\s*/, "").replace(/^server \d+:\s*/, "")}`;
            btn.disabled = false;
          }
        } catch (e) {
          result.className = "msg"; result.textContent = String(e);
        }
      };
      btn.addEventListener("click", () => void save());
      const first = inputs[0];
      if (first) setTimeout(() => first.focus(), 30);
    },
  });
}


function showTestResultModal(text: string, cls: string) {
  const title = cls === "ok" ? "连接正常" : cls === "warn" ? "连接一般" : "连接异常";
  openModal({
    title: "测试结果",
    body: `<div class="ping-modal ${esc(cls)}"><span class="ping-modal-icon">${cls === "ok" ? "✓" : "!"}</span><div><div class="ping-modal-title">${title}</div><div class="ping-modal-text">${esc(text)}</div></div></div>`,
    footer: `<button data-close class="btn ghost">关闭</button>`,
  });
}

async function refreshAfterPeerTest(): Promise<void> {
  await refreshPeerSubnets(true);
  renderNetworks();
  renderNetworkDetail();
}

async function runPeerTest(btn: HTMLButtonElement) {
  const target = btn.dataset.pingTarget || "";
  const nid = btn.dataset.pingNid || detailNid || "";
  if (!target) {
    showTestResultModal("测试失败：无 IP", "err");
    return;
  }
  if (!nid) {
    showTestResultModal("测试失败：未找到网络", "err");
    return;
  }
  // A connection test is also an explicit cache refresh: the coordination
  // server or daemon may have just marked the peer offline or demoted a
  // stale direct path.
  if (isAndroidClient()) {
    await refreshAfterPeerTest();
  }
  if (isAndroidClient()) {
    // Android's VpnService disallows the daemon app from using the VPN, so
    // virtual-IP UDP/ICMP probes cannot leave the tunnel. Use the live peer
    // path state instead of reporting a misleading 100% loss.
    const nodeID = btn.dataset.detailPing || "";
    const peers = peerDetails[nid];
    const node = peers?.peers?.find((p) => p.id === nodeID) || (peers?.self?.id === nodeID ? peers.self : undefined);
    const net = status?.networks?.find((n) => n.networkId === nid);
    if (!net || net.active !== true || net.serverState === "gone") {
      showTestResultModal("测试失败：网络未连接", "err");
      return;
    }
    if (!node) {
      showTestResultModal("测试失败：未找到成员", "err");
      return;
    }
    const name = node.deviceName?.trim() || displayDeviceID(node.deviceId) || node.id;
    if (!node.online) {
      showTestResultModal(`设备「${name}」当前离线，无法测试。`, "err");
      return;
    }
    const relayReady = (net.relayPath?.relayReady ?? 0) > 0;
    const path = effectivePath(net.relayPath?.peerDirect?.[node.id], relayReady);
    const pathLabel = path === "direct" ? "直连" : path === "relay" ? "中继" : "正在发现路径";
    showTestResultModal(`设备「${name}」在线，当前路径：${pathLabel}。\nAndroid 端暂不支持虚拟网 RTT 探测，已用当前隧道路径判定。`, path === "direct" ? "ok" : "warn");
    return;
  }
  const original = btn.innerHTML;
  btn.disabled = true;
  btn.innerHTML = `${SPIN} 测试中…`;
  try {
    const r = await backend.probe(nid, target);
    const loss = Math.max(0, Number(r.loss) || 0);
    const avg = Math.max(0, Number(r.avgRtt) || 0);
    const cls = loss >= 50 || avg >= 200 ? "err" : loss > 0 || avg >= 80 ? "warn" : "ok";
    const rtt = avg > 0 ? `${avg.toFixed(0)} ms` : "无响应";
    const net = status?.networks?.find((n) => n.networkId === nid);
    const nodeID = btn.dataset.detailPing || "";
    const pd = net?.relayPath?.peerDirect?.[nodeID];
    const relayReady = (net?.relayPath?.relayReady ?? 0) > 0;
    const path = effectivePath(pd, relayReady);
    const pathLabel = path === "direct" ? `直连（${directKindLabel(pd) || "未知"}）` : path === "relay" ? "中继" : "正在发现路径";
    const hint = loss >= 100
      ? (path === "relay" ? "\n中继不可达：目标可能离线，或中继服务器/链路当前不可用。" : "\n目标不可达：请检查目标设备是否在线及路由。")
      : "";
    showTestResultModal(`当前路径：${pathLabel}\n响应速度：${rtt}\n丢包：${loss.toFixed(0)}%${hint}`, cls);
  } catch (e) {
    const msg = String(e).replace(/^Error:\s*/, "") || "未知错误";
    showTestResultModal(`测试失败：${msg}`, "err");
  } finally {
    btn.disabled = false;
    btn.innerHTML = original;
    await refreshAfterPeerTest().catch(() => {});
  }
}

/* ── Invite link helpers ───────────────────────────────────────── */
// The invite link is the only artifact a member ever needs. When the server
// can no longer rebuild it (it stores the pairing code hashed only, so a
// restart loses the plaintext), a fresh link is issued instead.
async function inviteInfo(nid: string): Promise<{ link: string; name?: string } | null> {
  const r = await ctlOrClean(nid, "邀请加入", async () => {
    try {
      return await backend.inviteLink(nid);
    } catch (e) {
      if (!String(e).includes("失效")) throw e;
      const fresh = await backend.rotateInvite(nid);
      toast("原邀请链接已失效，已生成新链接", "warn");
      return fresh;
    }
  });
  if (r === null) return null;
  return { link: r.link, name: r.name };
}

async function leaveNetworkFromDetail(nid: string) {
  if (!(await confirmDialog("退出网络", "退出后将断开该网络并移除本地网络配置，确定继续？", true))) return;
  try {
    const r = await ctlOrClean(nid, "退出网络", () => backend.remove(nid));
    if (r === null) return;
    toast("已退出网络");
    closeNetworkDetail();
    await refresh();
  } catch (e) {
    toast(String(e), "err");
  }
}

async function openNetworkDetailModal(nid: string) {
  const formatSafe = (r: NetInfoDetail) =>
    JSON.stringify({ ...r, pairingCode: r.pairingCode ? "***" : "" }, null, 2);
  const cached = ownerInfo[nid];
  openModal({
    title: "网络详情",
    wide: true,
    body: `<pre class="json" id="net-detail-json">${cached ? esc(formatSafe(cached)) : "正在加载网络详情…"}</pre>`,
    footer: `<button data-close class="btn ghost">关闭</button>`,
    onBody: (body) => {
      const pre = body.querySelector<HTMLElement>("#net-detail-json");
      void withTimeout(backend.netinfo(nid), 3000, "网络详情加载超时").then((r) => {
        ownerInfo[nid] = r;
        if (pre && body.isConnected) pre.textContent = formatSafe(r);
      }).catch((e) => {
        if (!cached) {
          if (pre && body.isConnected) pre.textContent = `获取网络详情失败: ${e}`;
          toast(`获取网络详情失败: ${e}`, "err");
        }
      });
    },
  });
}

async function deleteNetworkFromDetail(nid: string, btn: HTMLButtonElement) {
  if (!(await confirmDialog("删除网络", "删除将断开所有成员并释放网段，不可恢复。确定？", true))) return;
  const orig = btn.textContent;
  btn.disabled = true;
  btn.textContent = "删除中…";
  try {
    const r = await ctlOrClean(nid, "删除网络", () => backend.deleteNet(nid));
    if (r === null) return;
    toast("网络已删除");
    closeNetworkDetail();
    await refresh();
  } catch (e) {
    toast(String(e), "err");
    btn.disabled = false;
    btn.textContent = orig;
  }
}

let lastIngressFetch = 0;

async function refreshIngressInfo(force = false): Promise<void> {
  if (!backend.ingressRoutes) return;
  const now = Date.now();
  if (!force && now - lastIngressFetch < 10000) return;
  lastIngressFetch = now;
  const nets = (status?.networks ?? []).filter((n) => n.serverState !== "gone");
  await Promise.all(nets.map(async (n) => {
    if (backoffRemaining(ingressBackoff, n.networkId, force) > 0) return;
    try {
      ingressInfo[n.networkId] = await singleFlight(`ingress:${n.networkId}`, () =>
        withTimeout(backend.ingressRoutes!(n.networkId), 3000, "公网访问加载超时"));
      noteRefreshSuccess(ingressBackoff, n.networkId);
    } catch {
      noteRefreshFailure(ingressBackoff, n.networkId);
      // Keep the last known list; retry after a bounded backoff.
    }
  }));
}

async function refreshServicesInfo(force = false): Promise<void> {
  if (!backend.services) return;
  const now = Date.now();
  if (!force && now - lastServicesFetch < 10000) return;
  lastServicesFetch = now;
  const nets = (status?.networks ?? []).filter((n) => n.serverState !== "gone");
  await Promise.all(nets.map(async (n) => {
    if (backoffRemaining(servicesBackoff, n.networkId, force) > 0) return;
    try {
      servicesInfo[n.networkId] = await singleFlight(`services:${n.networkId}`, () =>
        withTimeout(backend.services!(n.networkId), 3000, "快捷服务加载超时"));
      noteRefreshSuccess(servicesBackoff, n.networkId);
    } catch {
      noteRefreshFailure(servicesBackoff, n.networkId);
      // Keep the last known list; retry after a bounded backoff.
    }
  }));
}

async function refreshWireGuardExports(force = false): Promise<void> {
  if (!force && !status) return;
  const ownerNets = (status?.networks ?? []).filter((n) => n.owner);
  await Promise.all(ownerNets.map(async (n) => {
    if (backoffRemaining(wgExportBackoff, n.networkId, force) > 0) return;
    try {
      const items = await singleFlight(`wgx:${n.networkId}`, () =>
        withTimeout(backend.wireguardExports(n.networkId), 3000, "WireGuard 配置加载超时"));
      const m: Record<string, WireGuardExport> = {};
      for (const e of items) m[e.nodeId] = e;
      wgExports[n.networkId] = m;
      noteRefreshSuccess(wgExportBackoff, n.networkId);
    } catch {
      noteRefreshFailure(wgExportBackoff, n.networkId);
      // Keep the last successful map; the configuration lives in the daemon
      // and will be retried after a bounded backoff.
    }
  }));
}

function wireGuardConfigHTML(exp: WireGuardExport, name: string): string {
  const created = exp.createdAt ? new Date(exp.createdAt).toLocaleString() : "-";
  return `<div class="wg-config-view">
    <div class="wg-config-meta">
      <div><span>设备</span><b>${esc(name || "WireGuard 客户端")}</b></div>
      <div><span>网关</span><b>${esc(exp.gatewayName || exp.gatewayNodeId || "-")}</b></div>
      <div><span>生成时间</span><b>${esc(created)}</b></div>
    </div>
    <div class="wg-export-result">
      <div class="wg-export-qr"><div class="qr wg-config-qr" id="wg-qr" title="点击放大二维码"></div><p class="hint">在 WireGuard App 内扫码导入，点击二维码可放大</p></div>
      <div class="wg-export-text">
        <textarea id="wg-config" readonly spellcheck="false"></textarea>
      </div>
    </div>
  </div>`;
}

function openWireGuardConfigModal(nid: string, nodeID: string, exp?: WireGuardExport, name = "") {
  const found = exp ?? wgExports[nid]?.[nodeID];
  if (!found) {
    toast("该设备的 WireGuard 配置不在本机缓存中", "err");
    return;
  }
  openModal({
    title: `WireGuard 配置 · ${name || "设备"}`,
    wide: true,
    body: wireGuardConfigHTML(found, name),
    footer: `<button data-close class="btn ghost">关闭</button><button id="wg-copy-foot" class="btn">复制配置</button>`,
    onBody: (body) => {
      const cfg = found.config;
      const area = body.querySelector<HTMLTextAreaElement>("#wg-config")!;
      area.value = cfg;
      renderQR(body.querySelector<HTMLElement>("#wg-qr")!, cfg);
      const copy = async (btn: HTMLButtonElement) => { await copyText(cfg, btn); };
      const zoom = () => {
        const overlay = document.createElement("div");
        overlay.className = "qr-zoom-backdrop";
        overlay.innerHTML = '<div class="qr-zoom-panel"><button type="button" class="qr-zoom-close" aria-label="关闭">×</button><div class="qr" id="wg-qr-zoom-canvas"></div></div>';
        let unregisterDismiss = () => {};
        const close = () => {
          unregisterDismiss();
          overlay.remove();
        };
        unregisterDismiss = registerDismissHandler(close);
        document.body.appendChild(overlay);
        renderQR(overlay.querySelector<HTMLElement>("#wg-qr-zoom-canvas")!, cfg);
        overlay.addEventListener("click", (e) => { if (e.target === overlay) close(); });
        overlay.querySelector<HTMLButtonElement>(".qr-zoom-close")?.addEventListener("click", close);
      };
      body.querySelector<HTMLElement>("#wg-qr")?.addEventListener("click", zoom);
      body.querySelector<HTMLButtonElement>("#wg-copy-foot")?.addEventListener("click", (e) => void copy(e.currentTarget as HTMLButtonElement));
    },
  });
}

function wireGuardExportName(nid: string, exp: WireGuardExport): string {
  const nodes = ownerInfo[nid]?.nodes ?? peerDetails[nid]?.peers ?? [];
  return nodes.find((n) => n.id === exp.nodeId)?.deviceName || "WireGuard 客户端";
}

async function openWireGuardExportModal(nid: string) {
  const mine = (status?.networks ?? []).find((x) => x.networkId === nid);
  if (mine?.owner) await promptEnableHub(nid, "生成 WireGuard 配置");
  let gateways: GatewayInfo[] = [];
  try {
    gateways = await backend.gateways(nid);
  } catch (e) {
    toast(`加载网关失败: ${e}`, "err");
    return;
  }
  if (!gateways.length) {
    toast("当前没有可用的 WireGuard 网关", "err");
    return;
  }
  const options = gateways.map((g) => {
    const suffix = g.isHub && !g.joined ? " [未加入，选择后自动接入]" : "";
    return `<option value="${esc(g.id)}">${esc(g.name)}${suffix}</option>`;
  }).join("");
  const preferred = gateways.find((g) => g.isHub && g.canBeGateway) ?? gateways.find((g) => g.isHub) ?? gateways[0];
  openModal({
    title: "生成 WireGuard 配置",
    wide: true,
    body: `<div class="form-stack">
        <div class="form-field">
          <label for="wg-gateway">出口网关</label>
          <select id="wg-gateway" class="form-control">${options}</select>
        </div>
        <p class="hint">配置将通过该节点的公网入口接入网络，选择官方Hub未开启时将会自动开启。</p>
        <p class="msg" id="wg-gateway-state"></p>
      </div>`,
    footer: `<button data-close class="btn ghost">取消</button><button id="wg-generate" class="btn" disabled>生成配置</button>`,
    onBody: (body) => {
      const select = body.querySelector<HTMLSelectElement>("#wg-gateway")!;
      const state = body.querySelector<HTMLElement>("#wg-gateway-state")!;
      const generate = body.querySelector<HTMLButtonElement>("#wg-generate")!;
      select.value = preferred.id;
      const update = () => {
        const g = gateways.find((x) => x.id === select.value);
        if (!g) {
          state.className = "msg";
          state.textContent = "";
          generate.disabled = true;
          return;
        }
        state.className = g.canBeGateway ? "msg ok" : "msg err";
        state.textContent = g.canBeGateway ? "✓ 该节点具备公网入口，可以生成配置。" : `✗ 无法生成：${g.reason || "该节点不可用"}`;
        generate.disabled = !g.canBeGateway;
      };
      select.addEventListener("change", update);
      update();
      generate.addEventListener("click", async () => {
        generate.disabled = true;
        generate.innerHTML = `${SPIN} 生成中…`;
        try {
          const g = gateways.find((x) => x.id === select.value);
          const resp = await backend.wireguardConfig(nid, select.value);
          const exp: WireGuardExport = {
            nodeId: resp.nodeId,
            networkId: nid,
            gatewayNodeId: select.value,
            gatewayName: g?.name || "",
            config: resp.config,
            createdAt: new Date().toISOString(),
          };
          if (!wgExports[nid]) wgExports[nid] = {};
          wgExports[nid][resp.nodeId] = exp;
          closeModal();
          void refresh();
          openWireGuardConfigModal(nid, resp.nodeId, exp, "WireGuard 客户端");
        } catch (e) {
          generate.disabled = false;
          generate.textContent = "生成配置";
          state.className = "msg err";
          state.textContent = `生成失败：${e}`;
        }
      });
    },
  });
}

function planTimeLabel(ts?: number): string {
  const sec = Number(ts) || 0;
  if (!sec) return "长期有效";
  const d = new Date(sec * 1000);
  if (Number.isNaN(d.getTime())) return "-";
  const p = (v: number) => String(v).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function planRemainingLabel(ts?: number): string {
  const sec = Number(ts) || 0;
  if (!sec) return "长期有效";
  const left = sec - Math.floor(Date.now() / 1000);
  if (left <= 0) return "已到期，等待服务端回退";
  const days = Math.floor(left / 86400);
  if (days >= 1) return `剩余 ${days} 天`;
  const hours = Math.floor(left / 3600);
  if (hours >= 1) return `剩余 ${hours} 小时`;
  return `剩余 ${Math.max(1, Math.floor(left / 60))} 分钟`;
}

function planUsagePair(used: number | undefined, limit: number): string {
  const hasUsed = typeof used === "number" && Number.isFinite(used);
  if (limit > 0) return `${hasUsed ? used : 0} / ${limit}`;
  return hasUsed ? `${used} / 不限` : "不限";
}

function planMetricHTML(label: string, used: number | undefined, limit: number, valueText: string): string {
  const n = typeof used === "number" && Number.isFinite(used) ? Math.max(0, used) : 0;
  const pct = limit > 0 ? Math.min(100, Math.round((n / limit) * 100)) : 0;
  const hot = limit > 0 && pct >= 80;
  return `<div class="plan-metric">
    <div class="plan-metric-head"><span>${label}</span><b>${esc(valueText)}</b></div>
    ${limit > 0
      ? `<div class="plan-meter${hot ? " hot" : ""}"><i style="width:${pct}%"></i></div>`
      : `<div class="plan-meter unlimited"><i></i></div>`}
  </div>`;
}

function planTextHTML(label: string, valueText: string): string {
  return `<div class="plan-metric">
    <div class="plan-metric-head"><span>${label}</span><b>${esc(valueText)}</b></div>
  </div>`;
}

function planFlagHTML(label: string, allowed: boolean, hint: string): string {
  return `<div class="plan-metric plan-flag ${allowed ? "allowed" : "denied"}">
    <div class="plan-metric-head"><span>${label}</span><b class="plan-flag-value">${allowed ? "允许" : "禁止"}</b></div>
    <div class="plan-flag-hint">${esc(hint)}</div>
  </div>`;
}

async function openPlanDetail(nid: string) {
  let info: NetInfoDetail | undefined = ownerInfo[nid];
  if (!info?.plan) {
    try {
      info = await withTimeout(backend.netinfo(nid), 5000, "套餐信息加载超时");
    } catch (e) {
      toast(`获取套餐信息失败: ${e}`, "err");
      return;
    }
  }
  const plan = info?.plan;
  if (!plan) {
    toast("当前服务端未返回套餐信息", "err");
    return;
  }
  const usage = info?.usage;
  const expiresAt = Number(info?.planExpiresAt) || 0;
  const relayLimit = plan.relayQuotaBytes > 0 ? fmtBytes(plan.relayQuotaBytes) : "不限";
  const relayText = usage ? `${fmtBytes(usage.relayBytes)} / ${relayLimit}` : relayLimit;
  // Old servers omit allowHubRoute; treat absence as allowed so an upgraded
  // client keeps showing Hub routes exactly as the server still permits.
  const allowHub = plan.allowHubRoute !== false;
  openModal({
    title: "网络套餐",
    body: `<div class="plan-detail">
      <div class="plan-detail-head">
        <div class="plan-detail-title">
          <b>${esc(plan.name || plan.id)}</b>
          <span class="pill ${plan.isDefault ? "ok" : "accent"}">${plan.isDefault ? "默认套餐" : "当前套餐"}</span>
        </div>
        <code class="plan-detail-id">#${esc(plan.id)}</code>
      </div>
      ${plan.description ? `<p class="plan-detail-desc">${esc(plan.description)}</p>` : ""}
      <div class="plan-detail-expiry">
        <div><span>有效期</span><b>${esc(planTimeLabel(expiresAt))}</b></div>
        <small>${esc(planRemainingLabel(expiresAt))}</small>
      </div>
      <div class="plan-metric-grid">
        ${planMetricHTML("目标路由", usage?.routes, plan.maxRoutes, planUsagePair(usage?.routes, plan.maxRoutes))}
        ${planMetricHTML("加入设备", usage?.devices, plan.maxDevices, planUsagePair(usage?.devices, plan.maxDevices))}
        ${planMetricHTML("公网访问", usage?.ingress, plan.maxIngress, planUsagePair(usage?.ingress, plan.maxIngress))}
        ${planMetricHTML("中继流量（本月）", usage?.relayBytes, plan.relayQuotaBytes, relayText)}
        ${planTextHTML("可创建网络", plan.maxNetworksPerDevice && plan.maxNetworksPerDevice > 0 ? `${plan.maxNetworksPerDevice} 个 / 设备` : "不限")}
        ${planFlagHTML("中继HUB路由", allowHub, allowHub ? "允许把中继HUB作为目标路由目标。" : "只阻止新增中继HUB路由，已有路由保留。")}
      </div>
      <p class="plan-detail-note">达到上限后会保留已有资源，但新增设备、路由或公网访问会被拒绝。套餐到期后自动回退到默认套餐。</p>
    </div>`,
    footer: '<button data-close class="btn ghost">关闭</button>',
  });
}

function detailFeatureRow(kind: string, label: string, on: boolean, icon: string, title?: string): string {
  return `<button type="button" class="detail-more-feature" data-detail-act="${kind}"${title ? ` title="${esc(title)}"` : ""}>
    <span class="detail-more-label">${icon}<span>${label}</span></span>
    <span class="detail-more-state ${on ? "on" : ""}">${on ? "已开启" : "未开启"}</span>
  </button>`;
}

function networkDetailHTML(n: NetInfo): string {
  const r = peerDetails[n.networkId];
  const self = r?.self;
  const role = networkRole(n);
  const canManage = canManageNetwork(n);
  const isOwner = role === "owner";
  const selfIp = n.ip || self?.ip || "-";
  const nat = n.relayPath?.natType || self?.natType || "unknown";
  // Members read live peer routes first: /peers is refreshed every 5s and
  // carries active delegated/domain prefixes. Using a stale ownerInfo cache
  // first kept the route card frozen until an app restart.
  const routes = canManage
    ? (ownerInfo[n.networkId]?.routes ?? r?.routes ?? [])
    : (r?.routes ?? ownerInfo[n.networkId]?.routes ?? []);
  const iconMore = '<svg viewBox="0 0 24 24" fill="currentColor" width="15" height="15"><circle cx="12" cy="5" r="1.7"/><circle cx="12" cy="12" r="1.7"/><circle cx="12" cy="19" r="1.7"/></svg>';
  const snetServUrl = String(n.snetServUrl || "").trim();
  const snetServLabel = (() => {
    try { return new URL(snetServUrl).host; } catch { return snetServUrl; }
  })();
  const planName = String(n.planName || "").trim();
  const planBadge = planName
    ? `<button type="button" class="pill custom-snet-serv custom-plan" data-plan-badge="1" title="网络套餐：${esc(planName)}${n.planExpiresAt ? `，${esc(planTimeLabel(n.planExpiresAt))} 到期` : ""}" aria-label="查看网络套餐">${esc(planName)}</button>`
    : "";
  const ownerDetail = ownerInfo[n.networkId];
  const nativeShareHere = isAndroidClient() && nativeScreenShareState.available && nativeScreenShareState.running && nativeScreenShareState.nid === n.networkId;
  const selfShareActive = nativeShareHere || !!(self && r?.screenShare && r.screenShare.sharerNodeId === self.id);
  const hubOn = !!(ownerDetail?.useHubNode ?? n.useHubNode);
  const dnsOn = !!(n.dnsDomain || ownerDetail?.dnsEnabled || ownerDetail?.dnsDomain);
  const dnsUnreachable = !!n.dnsDomain && n.dnsReachable === false;
  const dnsBadge = n.dnsDomain
    ? `<span class="pill custom-snet-serv custom-dns${dnsUnreachable ? " err" : ""}" title="${dnsUnreachable ? `中继 HUB DNS 不可达${n.dnsError ? `：${esc(n.dnsError)}` : ""}` : `成员域名后缀：${esc(n.dnsDomain)}`}">${esc(n.dnsDomain)}${dnsUnreachable ? " · DNS 不可达" : ""}</span>`
    : "";
  const serverBadge = snetServUrl
    ? `<span class="pill custom-snet-serv" title="协调服务：${esc(snetServUrl)}">${esc(snetServLabel)}</span>`
    : "";
  const badges = planBadge || dnsBadge || serverBadge
    ? `<div class="detail-badges">${planBadge}${dnsBadge}${serverBadge}</div>`
    : "";
  const more = `<div class="detail-more">
    <button type="button" class="btn ghost sm detail-action-label" id="detail-more-btn" title="更多" aria-label="更多">${iconMore}<span>更多</span></button>
    <div class="detail-more-menu" id="detail-more-menu" ${detailMoreOpen ? "" : "hidden"}>
      <button type="button" data-detail-act="detail">${ICON_INFO}<span>网络详情</span></button>
      ${isOwner ? `<button type="button" data-detail-act="wg-export">${ICON_WG}<span>生成 WireGuard 配置</span></button>` : ""}
      ${canManage ? `<button type="button" data-detail-act="settings">${ICON_CONFIG}<span>编辑网络</span></button>` : ""}
      ${canManage ? `<button type="button" data-detail-act="acl">${ICON_ACL}<span>访问控制</span></button>` : ""}
      ${canManage ? `<button type="button" data-detail-act="audit">${ICON_AUDIT}<span>操作审计</span></button>` : ""}
      ${isOwner ? `<button type="button" data-detail-act="transfer">${ICON_TRANSFER}<span>移交网络</span></button>` : ""}
      ${backend.fileTransfers ? `<button type="button" data-detail-act="file-transfer">${ICON_FILE_TRANSFER}<span>文件互传记录</span></button>` : ""}
      ${canManage ? detailFeatureRow("hub", "中继HUB", hubOn, ICON_HUB) : ""}
      ${canManage ? detailFeatureRow("dns", ".snet 域名", dnsOn, ICON_DNS) : ""}
      ${status?.lanNatSupported && backend.setLANNAT ? detailFeatureRow("lan-nat", "LAN NAT", !!n.lanNat, ICON_LAN, n.lanNatError) : ""}
      ${isOwner ? "" : `<button type="button" data-detail-act="leave">${ICON_LEAVE}<span>退出网络</span></button>`}
      ${isOwner ? `<button type="button" class="danger" data-detail-act="delete">${ICON_DELETE}<span>删除网络</span></button>` : ""}
    </div>
  </div>`;
  const ingressCard = backend.ingressRoutes ? ingressSummaryHTML(n, ingressInfo[n.networkId], canManage, self) : "";
  const serviceCard = backend.services ? serviceSummaryHTML(n, servicesInfo[n.networkId], canManage, r, routes) : "";
  const routesCard = subnetRouteSummaryHTML(n, r, routes);
  const membersCard = memberCardsHTML(n, r, canManage, role);
  const ingressList = ingressInfo[n.networkId] ?? [];
  const serviceList = servicesInfo[n.networkId] ?? [];
  const memberCount = r ? (r.self ? 1 : 0) + (r.peers ?? []).filter((p) => !p.isHub).length : 0;
  const routeCount = (canManage ? (routes ?? []) : (routes ?? []).filter((rt) => rt.status === "active")).length;
  // Tab order follows the main workflow: members, target routes, services,
  // then public ingress.
  const detailCards: Array<{ key: DetailMainTabKey; label: string; iconCard: string; html: string; count: number; hasContent: boolean }> = [
    { key: "members", label: "成员", iconCard: "members", html: membersCard, count: memberCount, hasContent: true },
    { key: "routes", label: "目标路由", iconCard: "subnet", html: routesCard, count: routeCount, hasContent: routeCount > 0 },
    { key: "services", label: "快捷服务", iconCard: "services", html: serviceCard, count: serviceList.length, hasContent: serviceList.length > 0 },
    { key: "ingress", label: "公网访问", iconCard: "ingress", html: ingressCard, count: ingressList.length, hasContent: ingressList.length > 0 },
  ];
  // Members without management rights only get tabs for cards that actually
  // have content; if only one remains, render it directly without a tab bar.
  const visibleTabs = detailCards.filter((c) => c.html && (canManage || c.hasContent));
  let mainCardsHTML = [ingressCard, serviceCard, routesCard, membersCard].filter(Boolean).join("");
  if (getDetailLayoutMode() === "tabs") {
    if (visibleTabs.length > 1) {
      let active = getDetailMainTab(n.networkId);
      if (!visibleTabs.some((c) => c.key === active)) active = visibleTabs[0].key;
      const tabBar = visibleTabs.map((c) => `<button type="button" class="detail-main-tab${c.key === active ? " active" : ""}" role="tab" aria-selected="${c.key === active ? "true" : "false"}" data-detail-main-tab="${c.key}">${detailCardIcon(c.iconCard)}<span>${esc(c.label)}</span><span class="detail-main-tab-count">${c.count}</span></button>`).join("");
      const activeCard = visibleTabs.find((c) => c.key === active) || visibleTabs[0];
      mainCardsHTML = `<div class="detail-main-tabs-wrap"><nav class="detail-main-tabs" role="tablist" aria-label="网络详情分区">${tabBar}</nav><div class="detail-main-tab-panel" role="tabpanel" data-detail-tab-panel="${active}">${activeCard.html}</div></div>`;
    } else if (visibleTabs.length === 1) {
      // Single-card tab layout has no tab bar, but keeps a flat header with
      // the card title and count above its list.
      mainCardsHTML = `<div class="detail-main-tabs-single" role="tabpanel" data-detail-tab-panel="${visibleTabs[0].key}">${visibleTabs[0].html}</div>`;
    }
  }
  return `<div class="net-detail-head">
    <div class="detail-heading">
      <div class="detail-title-row">
        <div class="detail-title-main">
          <div class="detail-title">${esc(n.name || n.networkId)}</div>
          ${badges}
        </div>
        <div class="detail-head-actions">
          ${more}
          <label class="switch detail-conn-switch" title="连接 / 断开" aria-label="连接 / 断开">
            <input id="detail-net-toggle" type="checkbox" ${n.active ? "checked" : ""} ${n.serverState === "gone" ? "disabled" : ""} />
            <span class="slider"></span>
          </label>
        </div>
      </div>
      <div class="detail-meta-line">
        <span class="detail-net-id"><code>${esc(n.networkId)}</code></span>
        <span>↑ ${fmtSpeed(status?.txSpeed)} · ↓ ${fmtSpeed(status?.rxSpeed)}</span>
        <span>NAT ${esc(nat)}</span>
      </div>
    </div>
  </div>
  ${fileTransferRequestBannerHTML(n.networkId)}
  ${fileTransferActiveBannerHTML(n.networkId)}
  ${fileTransferCompletionBannerHTML(n.networkId)}
  ${screenShareActiveBannerHTML(n.networkId, n, r)}
  ${screenShareRequestBannerHTML(n.networkId)}
  ${screenShareApprovalBannerHTML(n.networkId, r)}
  ${canManage ? pendingBannersHTML(n.networkId, ownerInfo[n.networkId]?.pending) : ""}
  ${cgnatCompactHTML()}
  ${mainCardsHTML}`;
}

function pendingDetailHTML(p: NonNullable<DaemonStatus["pendingJoins"]>[number]): string {
  return `<div class="pending-state-card">
    <div class="pending-state-icon">…</div>
    <div class="pending-state-main">
      <div class="pending-state-title">加入请求待审批</div>
      <p>已向网络创建者提交加入请求。批准后本机将自动加入网络并建立连接。</p>
      ${p.error ? `<p class="msg">${esc(p.error)}</p>` : ""}
      <div class="pending-state-meta"><span>网络</span><code>${esc(p.networkId)}</code><span>状态</span><span class="pill ${p.error ? "err" : "warn"}">${p.error ? "服务器不可达" : "等待批准"}</span></div>
      <div class="pending-state-actions">
        <button type="button" class="btn danger ghost sm" data-detail-act="cancel-pending">取消加入请求</button>
      </div>
    </div>
  </div>`;
}

function renderNetworkDetail() {
  refreshNativeScreenShareState();
  const box = $("#net-detail");
  if (!box) return;
  if (detailPendingId) {
    const p = (status?.pendingJoins ?? []).find((x) => x.pendingId === detailPendingId);
    if (!p) {
      box.hidden = true;
      return;
    }
    const html = pendingDetailHTML(p);
    box.hidden = false;
    if (html !== lastDetailHTML) {
      box.innerHTML = html;
      lastDetailHTML = html;
    }
    return;
  }
  if (!detailNid) {
    box.hidden = true;
    return;
  }
  if (!status) {
    const html = `<div class="net-detail-head">
      <div class="detail-heading"><div class="detail-title">网络详情</div></div>
    </div><p class="muted">后台服务未运行，无法读取网络详情</p>`;
    box.hidden = false;
    if (html !== lastDetailHTML) {
      box.innerHTML = html;
      lastDetailHTML = html;
    }
    return;
  }
  const n = (status.networks ?? []).find((x) => x.networkId === detailNid);
  if (!n) {
    closeNetworkDetail();
    return;
  }
  const html = networkDetailHTML(n);
  box.hidden = false;
  if (html !== lastDetailHTML) {
    // Preserve the horizontal tab scroll position and any expanded help
    // banners across periodic refreshes; rebuilding the detail DOM otherwise
    // resets scrollLeft and collapses <details> elements every few seconds.
    const oldNav = box.querySelector<HTMLElement>(".detail-main-tabs");
    const savedScrollLeft = oldNav ? oldNav.scrollLeft : null;
    const sameDetail = box.dataset.detailNid === detailNid;
    const keepOpen = new Set<string>();
    if (sameDetail) {
      box.querySelectorAll<HTMLDetailsElement>("details[data-detail-keep-open][open]").forEach((d) => {
        const key = d.dataset.detailKeepOpen || "";
        if (key) keepOpen.add(key);
      });
    }
    box.innerHTML = html;
    box.dataset.detailNid = detailNid;
    lastDetailHTML = html;
    if (sameDetail && keepOpen.size) {
      box.querySelectorAll<HTMLDetailsElement>("details[data-detail-keep-open]").forEach((d) => {
        if (keepOpen.has(d.dataset.detailKeepOpen || "")) d.open = true;
      });
    }
    const newNav = box.querySelector<HTMLElement>(".detail-main-tabs");
    if (newNav && savedScrollLeft !== null) {
      newNav.scrollLeft = savedScrollLeft;
      window.requestAnimationFrame(() => {
        if (newNav.isConnected) newNav.scrollLeft = savedScrollLeft;
      });
    }
  }
}

async function openNetworkDetail(nid: string) {
  const n = (status?.networks ?? []).find((x) => x.networkId === nid);
  if (!n || n.serverState === "gone") return;
  if (detailNid && detailNid !== nid) clearServiceProbeSchedule(detailNid);
  detailPendingId = null;
  detailNid = nid;
  detailMoreOpen = false;
  lastDetailHTML = "";
  renderNetworkTabs(sortedNetworks());
  const detail = $("#net-detail");
  if (detail) detail.hidden = false;
  renderNetworkDetail();
  window.requestAnimationFrame(() => centerTabsNav(document.querySelector<HTMLElement>(".detail-main-tabs")));
  try {
    const [peers, info, services] = await Promise.all([
      withTimeout(backend.peers(nid), 3000, "成员信息加载超时"),
      withTimeout(backend.netinfo(nid), 3000, "网络详情加载超时"),
      backend.services ? withTimeout(backend.services(nid), 3000, "快捷服务加载超时").catch(() => undefined) : Promise.resolve(undefined),
    ]);
    peerDetails[nid] = peers;
    ownerInfo[nid] = info;
    if (services) servicesInfo[nid] = services;
    delete peerErrors[nid];
    renderNetworkDetail();
    if (detailNid === nid) scheduleStartupServiceProbe(nid);
    void refreshFileTransfersForNid(nid);
  } catch {
    peerErrors[nid] = "该网络已失效或加载失败";
    renderNetworkDetail();
  }
}

function openPendingDetail(pid: string) {
  const p = (status?.pendingJoins ?? []).find((x) => x.pendingId === pid);
  if (!p) return;
  detailNid = null;
  detailPendingId = pid;
  detailMoreOpen = false;
  lastDetailHTML = "";
  renderNetworkTabs(sortedNetworks());
  renderNetworkDetail();
}

function closeNetworkDetail() {
  if (detailNid) clearServiceProbeSchedule(detailNid);
  detailNid = null;
  detailPendingId = null;
  detailMoreOpen = false;
  lastDetailHTML = "";
  const detail = $("#net-detail");
  if (detail) {
    detail.hidden = true;
    detail.innerHTML = "";
  }
  renderNetworks();
}

function applyRouteEnabledToCaches(nid: string, cidr: string, enabled: boolean) {
  for (const routes of [peerDetails[nid]?.routes, ownerInfo[nid]?.routes]) {
    const route = routes?.find((r) => relayRouteKey(r) === cidr);
    if (route) route.enabled = enabled;
  }
}

function bindNetworkDetailEvents() {
  const detail = $("#net-detail");
  if (!detail) return;
  detail.addEventListener("click", async (e) => {
    const target = e.target as HTMLElement;
    const mainTabBtn = target.closest<HTMLButtonElement>("[data-detail-main-tab]");
    if (mainTabBtn && detailNid) {
      const key = mainTabBtn.dataset.detailMainTab as DetailMainTabKey;
      if (DETAIL_MAIN_TABS.includes(key)) {
        setDetailMainTab(detailNid, key);
        lastDetailHTML = "";
        renderNetworkDetail();
        window.requestAnimationFrame(() => centerTabsNav(document.querySelector<HTMLElement>(".detail-main-tabs")));
      }
      return;
    }
    const collapseBtn = target.closest<HTMLButtonElement>(".card-collapse-btn");
    const cardHead = target.closest<HTMLElement>("[data-card-head]");
    if (collapseBtn || (cardHead && !cardHead.closest(".detail-main-tab-panel, .detail-main-tabs-single") && !target.closest("button, input, label, a, select, .switch"))) {
      const card = (collapseBtn || cardHead)?.closest<HTMLElement>("[data-card]");
      if (card) {
        const key = card.dataset.card || "";
        const next = card.dataset.collapsed !== "1";
        card.dataset.collapsed = next ? "1" : "0";
        setCardCollapsed(key, next);
        const btn = card.querySelector<HTMLButtonElement>(".card-collapse-btn");
        if (btn) {
          btn.setAttribute("aria-expanded", String(!next));
          const label = next ? "展开" : "收起";
          btn.title = label;
          btn.setAttribute("aria-label", label);
        }
        if (key === "services" && !next && detailNid) {
          const nid = detailNid;
          window.setTimeout(() => { if (detailNid === nid) scheduleServiceProbe(nid, true); }, 0);
        }
        return;
      }
    }
    const servicesConfig = target.closest<HTMLButtonElement>("[data-services-config]");
    if (servicesConfig && detailNid) {
      void openServicesFlow(detailNid);
      return;
    }
    const openServiceBtn = target.closest<HTMLButtonElement>("[data-open-service]");
    if (openServiceBtn) {
      const url = openServiceBtn.dataset.openService || "";
      if (url) {
        const ok = await openExternalUrl(url);
        if (!ok) {
          await copyText(url, null, true);
          toast("当前客户端无法直接打开，已复制地址");
        }
      }
      return;
    }
    const copyServiceBtn = target.closest<HTMLButtonElement>("[data-copy-service-url]");
    if (copyServiceBtn) {
      const url = copyServiceBtn.dataset.copyServiceUrl || "";
      if (url) await copyText(url);
      return;
    }
    const subnetConfig = target.closest<HTMLButtonElement>("[data-subnet-route-config]");
    if (subnetConfig && detailNid) {
      void openSubnetRouteModal(detailNid);
      return;
    }
    const ingressConfig = target.closest<HTMLButtonElement>("[data-ingress-config]");
    if (ingressConfig && detailNid) {
      void openIngressModal(detailNid);
      return;
    }
    const planBadge = target.closest<HTMLButtonElement>("[data-plan-badge]");
    if (planBadge && detailNid) {
      void openPlanDetail(detailNid);
      return;
    }
    const moreBtn = target.closest<HTMLButtonElement>("#detail-more-btn");
    if (moreBtn) {
      e.stopPropagation();
      const menu = document.getElementById("detail-more-menu");
      if (menu) {
        menu.hidden = !menu.hidden;
        detailMoreOpen = !menu.hidden;
      }
      return;
    }
    const moreAction = target.closest<HTMLElement>(".detail-more-menu [data-detail-act]");
    if (moreAction) {
      const menu = document.getElementById("detail-more-menu");
      if (menu) menu.hidden = true;
      detailMoreOpen = false;
    }
    if (moreAction && detailNid) {
      const act = moreAction.dataset.detailAct;
      if (act === "transfer") {
        void openTransferModal(detailNid);
        return;
      }
      if (act === "file-transfer") {
        openFileTransferCenterModal(detailNid);
        return;
      }
      if (act === "ingress") {
        void openIngressModal(detailNid);
        return;
      }
    }
    const pendingCancel = target.closest<HTMLElement>('[data-detail-act="cancel-pending"]');
    if (pendingCancel && detailPendingId) {
      const pid = detailPendingId;
      if (!(await confirmDialog("取消加入请求", "确定取消等待批准？", true))) return;
      try {
        await backend.cancelPending(pid);
        toast("已取消加入请求");
        detailPendingId = null;
        await refresh();
      } catch (err) {
        toast(String(err), "err");
      }
      return;
    }
    const pendingAction = target.closest<HTMLButtonElement>("[data-pending-approve], [data-pending-deny]");
    if (pendingAction && detailNid) {
      const pid = pendingAction.dataset.pendingApprove || pendingAction.dataset.pendingDeny || "";
      const nid = pendingAction.dataset.pendingNid || detailNid;
      const deny = !!pendingAction.dataset.pendingDeny;
      if (!pid) return;
      const original = pendingAction.innerHTML;
      pendingAction.disabled = true;
      pendingAction.innerHTML = `${SPIN} ${deny ? "拒绝中…" : "批准中…"}`;
      try {
        if (deny) await backend.deny({ nid, pendingId: pid });
        else await backend.approve({ nid, pendingId: pid });
        toast(deny ? "已拒绝加入请求" : "已批准加入");
        // Bypass the peer/owner caches so the new member card and the removed
        // pending banner update together.
        await refreshAfterDeviceChange();
      } catch (e) {
        toast(String(e), "err");
        pendingAction.disabled = false;
        pendingAction.innerHTML = original;
      }
      return;
    }
    const memberInfoEl = target.closest<HTMLButtonElement>("[data-member-info]");
    if (memberInfoEl) {
      const nid = memberInfoEl.dataset.memberNid || detailNid || "";
      const nodeId = memberInfoEl.dataset.memberInfo || "";
      if (nid && nodeId) openMemberInfoModal(nid, nodeId);
      return;
    }
    const fileTransferCenterEl = target.closest<HTMLButtonElement>("[data-file-transfer-center]");
    if (fileTransferCenterEl) {
      const nid = fileTransferCenterEl.dataset.fileTransferCenter || detailNid || "";
      if (nid) openFileTransferCenterModal(nid);
      return;
    }
    const selfFilesDetailEl = target.closest<HTMLButtonElement>("[data-self-files-open]");
    if (selfFilesDetailEl) {
      closeModal();
      openSelfFileManager();
      return;
    }
    const sendFileEl = target.closest<HTMLButtonElement>("[data-file-send]");
    if (sendFileEl) {
      const nid = sendFileEl.dataset.fileSendNid || detailNid || "";
      const nodeId = sendFileEl.dataset.fileSend || "";
      if (nid && nodeId) openFileTransferSendModal(nid, nodeId);
      return;
    }
    const ftAcceptEl = target.closest<HTMLButtonElement>("[data-ft-accept]");
    if (ftAcceptEl) {
      const nid = ftAcceptEl.dataset.ftNid || detailNid || "";
      const id = ftAcceptEl.dataset.ftAccept || "";
      if (nid && id) void acceptFileTransferFromUI(nid, id, ftAcceptEl);
      return;
    }
    const ftDeclineEl = target.closest<HTMLButtonElement>("[data-ft-decline]");
    if (ftDeclineEl) {
      const nid = ftDeclineEl.dataset.ftNid || detailNid || "";
      const id = ftDeclineEl.dataset.ftDecline || "";
      if (nid && id) void declineFileTransferFromUI(nid, id, ftDeclineEl);
      return;
    }
    const ftCancelEl = target.closest<HTMLButtonElement>("[data-ft-cancel]");
    if (ftCancelEl) {
      const nid = ftCancelEl.dataset.ftNid || detailNid || "";
      const id = ftCancelEl.dataset.ftCancel || "";
      if (nid && id) void cancelFileTransferFromUI(nid, id, ftCancelEl);
      return;
    }
    const ftRetryEl = target.closest<HTMLButtonElement>("[data-ft-retry]");
    if (ftRetryEl) {
      const nid = ftRetryEl.dataset.ftNid || detailNid || "";
      const id = ftRetryEl.dataset.ftRetry || "";
      if (nid && id) void retryFileTransferFromUI(nid, id, ftRetryEl);
      return;
    }
    const ftDeleteEl = target.closest<HTMLButtonElement>("[data-ft-delete]");
    if (ftDeleteEl) {
      const nid = ftDeleteEl.dataset.ftNid || detailNid || "";
      const id = ftDeleteEl.dataset.ftDelete || "";
      if (nid && id) void deleteFileTransferFromUI(nid, id, ftDeleteEl);
      return;
    }
    const ftClearEl = target.closest<HTMLButtonElement>("[data-ft-clear]");
    if (ftClearEl) {
      const nid = ftClearEl.dataset.ftNid || fileTransferCenterNid || detailNid || "";
      if (nid) void clearFileTransfersFromUI(nid, ftClearEl);
      return;
    }
    const ftContinueEl = target.closest<HTMLButtonElement>("[data-ft-continue]");
    if (ftContinueEl) {
      const nid = ftContinueEl.dataset.ftNid || detailNid || "";
      const nodeId = ftContinueEl.dataset.ftContinue || "";
      const done = fileTransferCompletions.get(ftContinueEl.dataset.ftDoneKey || "");
      if (nid && nodeId) openFileTransferSendModal(nid, nodeId, done?.sessionId || "");
      return;
    }
    const ftDoneCloseEl = target.closest<HTMLButtonElement>("[data-ft-done-close]");
    if (ftDoneCloseEl) {
      closeFileTransferSession(ftDoneCloseEl.dataset.ftDoneKey || "");
      return;
    }
    const ftCopyPathEl = target.closest<HTMLButtonElement>("[data-ft-copy-path]");
    if (ftCopyPathEl) {
      const done = fileTransferCompletions.get(ftCopyPathEl.dataset.ftDoneKey || "");
      const savedTransfer = done ? fileTransferLatestCompleted(done) : null;
      const location = savedTransfer ? fileTransferSavedLocation(savedTransfer) : "";
      if (location) await copyText(location, ftCopyPathEl);
      return;
    }
    const ftOpenDirEl = target.closest<HTMLButtonElement>("[data-ft-open-dir]");
    if (ftOpenDirEl) {
      const key = ftOpenDirEl.dataset.ftDoneKey || "";
      const done = key ? fileTransferCompletions.get(key) : undefined;
      const savedTransfer = done ? fileTransferLatestCompleted(done) : null;
      if (!done || !done.incoming || !savedTransfer || !backend.openFileTransferDir) return;
      if (fileTransferOpenDirBusy.has(key)) return;
      fileTransferOpenDirBusy.add(key);
      if (detailNid === done.nid) renderNetworkDetail();
      try {
        await backend.openFileTransferDir({ nid: done.nid, transferId: savedTransfer.id });
        toast("已打开文件夹");
      } catch (err) {
        toast(`无法打开文件夹：${fileTransferErrText(err)}`, "err");
      } finally {
        fileTransferOpenDirBusy.delete(key);
        if (detailNid === done.nid) renderNetworkDetail();
      }
      return;
    }
    const viewScreenEl = target.closest<HTMLButtonElement>("[data-view-screen]");
    if (viewScreenEl) {
      const nid = viewScreenEl.dataset.viewNid || detailNid || "";
      const nodeId = viewScreenEl.dataset.viewScreen || "";
      if (nid && nodeId) void openScreenShareViewerWindow(nid, nodeId);
      return;
    }
    const sshOpenEl = target.closest<HTMLButtonElement>("[data-ssh-open]");
    if (sshOpenEl) {
      const nid = sshOpenEl.dataset.sshNid || detailNid || "";
      const nodeId = sshOpenEl.dataset.sshOpen || "";
      if (nid && nodeId) void openSSHWindowFor(nid, nodeId, sshOpenEl.dataset.sshName || "");
      return;
    }
    const approveRequestEl = target.closest<HTMLButtonElement>("[data-share-request-approve]");
    if (approveRequestEl) {
      const nid = approveRequestEl.dataset.shareRequestNid || detailNid || "";
      const requestId = approveRequestEl.dataset.shareRequestApprove || "";
      if (nid && requestId) await approveIncomingScreenShareRequest(nid, requestId, approveRequestEl);
      return;
    }
    const denyRequestEl = target.closest<HTMLButtonElement>("[data-share-request-deny]");
    if (denyRequestEl) {
      const nid = denyRequestEl.dataset.shareRequestNid || detailNid || "";
      const requestId = denyRequestEl.dataset.shareRequestDeny || "";
      if (nid && requestId) {
        denyRequestEl.disabled = true;
        markScreenShareRequestProcessing(nid, requestId);
        removeIncomingScreenShareRequest(nid, requestId);
        detailNid && renderNetworkDetail();
        try {
          await backend.denyScreenShareRequest?.({ nid, requestId });
          toast("已拒绝查看屏幕请求");
          refreshScreenShareRequests();
        } catch (e) {
          clearScreenShareRequestProcessing(nid, requestId);
          refreshScreenShareRequests();
          toast(`拒绝失败：${String(e).replace(/^Error:\s*/, "")}`, "err");
        }
      }
      return;
    }
    const shareApproveEl = target.closest<HTMLButtonElement>("[data-share-approve]");
    if (shareApproveEl) {
      const nid = shareApproveEl.dataset.shareApprove || detailNid || "";
      const nodeId = shareApproveEl.dataset.viewerNode || "";
      if (nid && nodeId) void decideScreenShareViewerFromUI(nid, nodeId, true);
      return;
    }
    const shareDenyEl = target.closest<HTMLButtonElement>("[data-share-deny]");
    if (shareDenyEl) {
      const nid = shareDenyEl.dataset.shareDeny || detailNid || "";
      const nodeId = shareDenyEl.dataset.viewerNode || "";
      if (nid && nodeId) void decideScreenShareViewerFromUI(nid, nodeId, false);
      return;
    }
    const stopShareEl = target.closest<HTMLButtonElement>("[data-stop-share]");
    if (stopShareEl) {
      const nid = stopShareEl.dataset.stopShare || detailNid || "";
      if (nid) void stopScreenShareFromUI(nid, stopShareEl.dataset.shareSelf === "1");
      return;
    }
    const kickViewerEl = target.closest<HTMLButtonElement>("[data-kick-viewer]");
    if (kickViewerEl) {
      const nid = kickViewerEl.dataset.kickViewer || detailNid || "";
      const nodeId = kickViewerEl.dataset.viewerNode || "";
      if (nid && nodeId) void kickScreenShareViewerFromUI(nid, nodeId);
      return;
    }
    const copyIPEl = target.closest<HTMLButtonElement>("[data-copy-ip]");
    if (copyIPEl) {
      const ip = copyIPEl.dataset.copyIp || "";
      if (ip) await copyText(ip, copyIPEl);
      return;
    }
    const copyIngressEl = target.closest<HTMLButtonElement>("[data-copy-ingress-url]");
    if (copyIngressEl) {
      const url = copyIngressEl.dataset.copyIngressUrl || "";
      if (url) await copyText(url, copyIngressEl);
      return;
    }
    const copyDeviceEl = target.closest<HTMLButtonElement>("[data-copy-device-id]");
    if (copyDeviceEl) {
      const id = copyDeviceEl.dataset.copyDeviceId || "";
      if (id) await copyText(id, copyDeviceEl);
      return;
    }
    const copyNodeEl = target.closest<HTMLButtonElement>("[data-copy-node-id]");
    if (copyNodeEl) {
      const id = copyNodeEl.dataset.copyNodeId || "";
      if (id) await copyText(id, copyNodeEl);
      return;
    }
    const copyDNSEl = target.closest<HTMLButtonElement>("[data-copy-dns]");
    if (copyDNSEl) {
      const dns = copyDNSEl.dataset.copyDns || "";
      if (dns) await copyText(dns, copyDNSEl);
      return;
    }
    const pingEl = target.closest<HTMLButtonElement>("[data-detail-ping]");
    if (pingEl) {
      await runPeerTest(pingEl);
      return;
    }
    const renameEl = target.closest<HTMLButtonElement>("[data-detail-rename]");
    if (renameEl) {
      openRenameDeviceModal(renameEl.dataset.detailRename || "");
      return;
    }
    const renameNodeEl = target.closest<HTMLButtonElement>("[data-detail-rename-node]");
    if (renameNodeEl) {
      openRenameDeviceModal(renameNodeEl.dataset.renameName || "", {
        nid: renameNodeEl.dataset.renameNid || detailNid || "",
        nodeId: renameNodeEl.dataset.detailRenameNode || "",
      });
      return;
    }
    const editIPEl = target.closest<HTMLButtonElement>("[data-detail-edit-ip]");
    if (editIPEl) {
      openEditIPModal(editIPEl.dataset.editIpNid || detailNid || "", editIPEl.dataset.detailEditIp || "", editIPEl.dataset.currentIp || "");
      return;
    }
    const wgBtn = (e.target as HTMLElement).closest<HTMLButtonElement>("[data-wg-config]");
    if (wgBtn && detailNid) {
      openWireGuardConfigModal(detailNid, wgBtn.dataset.wgConfig || "", undefined, wgBtn.dataset.wgName || "");
      return;
    }
    const el = (e.target as HTMLElement).closest<HTMLElement>("[data-detail-act], [data-detail-kick]");
    if (!el || !detailNid) return;
    const nid = detailNid;
    if (el.dataset.detailKick) {
      await kickMemberFromUI(nid, el.dataset.detailKick, el.dataset.hub === "1", el as HTMLButtonElement);
      return;
    }
    // Every action reports its own failure: a rejected promise here would
    // leave the user with a button that does nothing.
    try {
      switch (el.dataset.detailAct) {
        case "detail": await openNetworkDetailModal(nid); break;
        case "wg-export": await openWireGuardExportModal(nid); break;
        case "invite": await openInviteModal(nid); break;
        case "settings": await openNetworkSettings(nid); break;
        case "audit": openAuditModal(nid); break;
        case "acl": await openACLModal(nid); break;
        case "file-transfer": openFileTransferCenterModal(nid); break;
        case "hub": await openNetworkFeatureModal(nid, "hub"); break;
        case "dns": await openNetworkFeatureModal(nid, "dns"); break;
        case "my-screen-share": await openNetworkFeatureModal(nid, "my-screen-share"); break;
        case "lan-nat": await openNetworkFeatureModal(nid, "lan-nat"); break;
        case "subnets": await openSubnetRouteModal(nid); break;
        case "rotate-invite": await rotateInviteLink(nid); break;
        case "leave": await leaveNetworkFromDetail(nid); break;
        case "delete": await deleteNetworkFromDetail(nid, el as HTMLButtonElement); break;
      }
    } catch (err) {
      toast(String(err), "err");
    }
  });
  const detailDragHasFiles = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes("Files");
  detail.addEventListener("dragover", (e) => {
    const zone = (e.target as HTMLElement).closest<HTMLElement>("[data-ft-drop-zone]");
    if (!zone || !detailDragHasFiles(e) || !backend.stageFileTransferFiles || !backend.offerFileTransfer) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
    zone.classList.add("drag-over");
  });
  detail.addEventListener("dragleave", (e) => {
    const zone = (e.target as HTMLElement).closest<HTMLElement>("[data-ft-drop-zone]");
    if (!zone) return;
    const related = e.relatedTarget as Node | null;
    if (!related || !zone.contains(related)) zone.classList.remove("drag-over");
  });
  detail.addEventListener("drop", (e) => {
    const zone = (e.target as HTMLElement).closest<HTMLElement>("[data-ft-drop-zone]");
    const files = Array.from(e.dataTransfer?.files ?? []);
    if (!zone || (!files.length && !detailDragHasFiles(e)) || !backend.stageFileTransferFiles || !backend.offerFileTransfer) return;
    e.preventDefault();
    zone.classList.remove("drag-over");
    const nid = zone.dataset.ftDropNid || "";
    const nodeId = zone.dataset.ftDropNode || "";
    const done = fileTransferCompletions.get(zone.dataset.ftDropKey || "");
    if (nid && nodeId && files.length) void continueFileTransferFromDrop(nid, nodeId, files, done?.sessionId || "");
  });
  document.addEventListener("click", (e) => {
    if (!(e.target as HTMLElement).closest(".detail-more")) {
      const menu = document.getElementById("detail-more-menu");
      if (menu) menu.hidden = true;
      detailMoreOpen = false;
    }
  });
  detail.addEventListener("change", async (e) => {
    const input = e.target as HTMLInputElement;
    if (input.dataset.ingressMappingAllowToggle === "1") {
      const nid = input.dataset.ingressMappingAllowNid || detailNid || "";
      const routeId = input.dataset.ingressMappingAllowId || "";
      const row = (ingressInfo[nid] ?? []).find((r) => r.id === routeId);
      if (!nid || !routeId || !row || !backend.setIngressMappingConsent) {
        input.checked = !input.checked;
        return;
      }
      const key = `${nid}/mapping/${routeId}`;
      if (ingressAllowBusy.has(key)) {
        input.checked = !input.checked;
        return;
      }
      const allow = input.checked;
      const prev = { allowIngress: row.allowIngress, status: row.status, lastError: row.lastError };
      ingressAllowBusy.add(key);
      row.allowIngress = allow;
      row.status = "pending";
      row.lastError = allow ? "" : (row.targetIp ? INGRESS_WAITING_ROUTE : INGRESS_WAITING_DEVICE);
      renderNetworkDetail();
      toast(allow ? "已允许该映射的公网访问" : "已关闭该映射的公网访问");
      try {
        await backend.setIngressMappingConsent({ nid, routeId, allow });
        ingressAllowBusy.delete(key);
        renderNetworkDetail();
        void Promise.all([
          refreshIngressInfo(true),
          refreshPeerSubnets(true),
          refreshOwnerInfo(true),
        ]).then(() => renderNetworkDetail()).catch(() => renderNetworkDetail());
      } catch (err) {
        ingressAllowBusy.delete(key);
        row.allowIngress = prev.allowIngress;
        row.status = prev.status;
        row.lastError = prev.lastError;
        renderNetworkDetail();
        toast(String(err), "err");
      }
      return;
    }
    if (input.dataset.ingressAllowToggle === "1") {
      const nid = input.dataset.ingressAllowNid || detailNid || "";
      const nodeId = input.dataset.ingressAllowNode || "";
      if (!nid || !nodeId || !backend.setIngressAllowed) {
        input.checked = !input.checked;
        return;
      }
      const key = `${nid}/${nodeId}`;
      if (ingressAllowBusy.has(key)) {
        input.checked = !input.checked;
        return;
      }
      const allow = input.checked;
      const pd = peerDetails[nid];
      const selfNode = pd?.self && pd.self.id === nodeId ? pd.self : undefined;
      const peerNode = pd?.peers?.find((p) => p.id === nodeId);
      const prevSelf = selfNode?.allowIngress;
      const prevPeer = peerNode?.allowIngress;
      const prevRoutes = (ingressInfo[nid] ?? []).map((r) => ({ id: r.id, status: r.status, lastError: r.lastError }));
      const applyLocal = (value: boolean) => {
        if (selfNode) selfNode.allowIngress = value;
        if (peerNode) peerNode.allowIngress = value;
        for (const r of ingressInfo[nid] ?? []) {
          if (r.targetNodeId !== nodeId) continue;
          r.status = "pending";
          r.lastError = value ? "" : INGRESS_WAITING_DEVICE;
        }
      };
      const restoreLocal = () => {
        if (selfNode) selfNode.allowIngress = prevSelf;
        if (peerNode) peerNode.allowIngress = prevPeer;
        for (const r of ingressInfo[nid] ?? []) {
          const prev = prevRoutes.find((x) => x.id === r.id);
          if (prev) { r.status = prev.status; r.lastError = prev.lastError; }
        }
      };
      // Optimistic update: the switch and the route list move immediately;
      // only the per-device API call is awaited. A full refresh runs in the
      // background so it can never block or revert the visible state.
      ingressAllowBusy.add(key);
      applyLocal(allow);
      renderNetworkDetail();
      toast(allow ? "已允许公网访问" : "已关闭公网访问");
      try {
        await backend.setIngressAllowed({ nid, nodeId, allow });
        ingressAllowBusy.delete(key);
        renderNetworkDetail();
        void refreshIngressInfo(true).then(() => renderNetworkDetail()).catch(() => {});
        void refreshPeerSubnets(true).then(() => renderNetworkDetail()).catch(() => {});
      } catch (err) {
        ingressAllowBusy.delete(key);
        restoreLocal();
        renderNetworkDetail();
        toast(String(err), "err");
      }
      return;
    }
    if (input.dataset.ingressRouteAllowToggle === "1") {
      const nid = input.dataset.ingressRouteAllowNid || detailNid || "";
      const cidr = input.dataset.ingressRouteAllowCidr || "";
      if (!nid || !cidr || !backend.setRouteIngressAllowed) {
        input.checked = !input.checked;
        return;
      }
      const selfId = peerDetails[nid]?.self?.id || "";
      const key = `${nid}/route/${cidr}`;
      if (ingressAllowBusy.has(key)) {
        input.checked = !input.checked;
        return;
      }
      const allow = input.checked;
      const routeRefs: RelayRoute[] = [];
      for (const rt of [...(peerDetails[nid]?.routes ?? []), ...(ownerInfo[nid]?.routes ?? [])]) {
        if (!rt.domain && rt.cidr === cidr && (!selfId || rt.targetNodeId === selfId)) routeRefs.push(rt);
      }
      const prevAllows = routeRefs.map((rt) => rt.allowIngress);
      const prevIngress = (ingressInfo[nid] ?? []).map((r) => ({ id: r.id, status: r.status, lastError: r.lastError }));
      const applyLocal = (value: boolean) => {
        for (const rt of routeRefs) rt.allowIngress = value;
        for (const r of ingressInfo[nid] ?? []) {
          if (!r.targetIp || r.targetRouteCidr !== cidr || (selfId && r.targetGatewayNodeId !== selfId)) continue;
          r.status = "pending";
          r.lastError = value ? "" : INGRESS_WAITING_ROUTE;
        }
      };
      const restoreLocal = () => {
        routeRefs.forEach((rt, i) => { rt.allowIngress = prevAllows[i]; });
        for (const r of ingressInfo[nid] ?? []) {
          const prev = prevIngress.find((x) => x.id === r.id);
          if (prev) { r.status = prev.status; r.lastError = prev.lastError; }
        }
      };
      ingressAllowBusy.add(key);
      applyLocal(allow);
      renderNetworkDetail();
      toast(allow ? "已允许该子网路由的公网访问" : "已关闭该子网路由的公网访问");
      try {
        await backend.setRouteIngressAllowed({ nid, cidr, allow });
        ingressAllowBusy.delete(key);
        renderNetworkDetail();
        void Promise.all([
          refreshIngressInfo(true),
          refreshPeerSubnets(true),
          refreshOwnerInfo(true),
        ]).then(() => renderNetworkDetail()).catch(() => renderNetworkDetail());
      } catch (err) {
        ingressAllowBusy.delete(key);
        restoreLocal();
        renderNetworkDetail();
        toast(String(err), "err");
      }
      return;
    }
    if (input.dataset.routeToggle === "1") {
      const nid = input.dataset.routeNid || detailNid || "";
      const cidr = input.dataset.routeCidr || "";
      if (!nid || !cidr) return;
      const enabled = input.checked;
      const prevEnabled = !enabled;
      applyRouteEnabledToCaches(nid, cidr, enabled);
      renderNetworkDetail();
      try {
        await backend.setRouteEnabled({ nid, cidr, enabled });
        toast(enabled ? "目标路由已启用" : "目标路由已关闭");
        // Enrichment runs in the background with single-flight/backoff; it
        // never blocks the toggle or the rest of the UI.
        void refreshAfterDeviceChange();
      } catch (err) {
        applyRouteEnabledToCaches(nid, cidr, prevEnabled);
        renderNetworkDetail();
        toast(String(err), "err");
      }
      return;
    }
    if (input.id !== "detail-net-toggle" || !detailNid) return;
    if (input.checked) {
      const label = status?.networks?.find((n) => n.networkId === detailNid)?.name || detailNid;
      if (!(await confirmAndroidSingleNetwork(`连接「${label}」`, detailNid))) {
        input.checked = false;
        return;
      }
      if (!(await confirmSubnetSwitch(detailNid, label))) {
        input.checked = false;
        return;
      }
    } else {
      const label = status?.networks?.find((n) => n.networkId === detailNid)?.name || detailNid;
      if (!(await confirmDialog("关闭网络", `关闭「${label}」将断开该网络连接，确定继续？`, true))) {
        input.checked = true;
        return;
      }
    }
    input.disabled = true;
    try {
      const r = await ctlOrClean(detailNid, input.checked ? "连接网络" : "断开网络",
        () => input.checked ? backend.rejoin(detailNid!) : backend.leave(detailNid!));
      if (r === null) return;
      toast(input.checked ? "已连接" : "已断开");
      await refresh(true);
    } catch (err) {
      toast(String(err), "err");
      input.checked = !input.checked;
    } finally {
      input.disabled = false;
    }
  });
}

function renderStatus() {
  const deviceId = $("#device-id");
  const svcWgport = $("#svc-wgport");
  const svcNat = $("#svc-nat");
  const statusJson = $("#status-json");
  if (!status) {
    if (deviceId) deviceId.textContent = "-";
    if (svcWgport) svcWgport.textContent = "-";
    if (svcNat) svcNat.textContent = "-";
    if (statusJson) statusJson.textContent = "(未连接后台服务)";
    return;
  }
  if (deviceId) deviceId.textContent = status.deviceId ? displayDeviceID(status.deviceId) : "-";
  const emptyDeviceId = $("#empty-device-id");
  if (emptyDeviceId) emptyDeviceId.textContent = status.deviceId ? displayDeviceID(status.deviceId) : "-";
  if (svcWgport) svcWgport.textContent = String(status.wgPort ?? "-");
  const nets = status.networks ?? [];
  if (svcNat) {
    const types = [...new Set(nets.map((n) => n.relayPath?.natType).filter(Boolean))];
    svcNat.textContent = types.length ? types.join(" / ") : "未知";
  }
  if (statusJson) {
    statusJson.textContent = JSON.stringify(status, null, 2);
  }
}

/* ── Desktop daemon supervisor ────────────────────────────────── */
async function pollDesktopDaemon(): Promise<void> {
  if (!isWailsWindows() || !backend.daemonStatus) return;
  if (desktopPollTimer !== undefined) {
    window.clearTimeout(desktopPollTimer);
    desktopPollTimer = undefined;
  }
  try {
    const st = await backend.daemonStatus();
    desktopDaemon = { running: !!st.running, starting: !!st.starting, error: st.error || "" };
    renderHeader();
    if (!status) renderNetworks();
    if (st.running) {
      await refresh();
      return;
    }
    if (st.error) return;
    desktopPollTimer = window.setTimeout(() => void pollDesktopDaemon(), 1000);
  } catch {
    desktopPollTimer = window.setTimeout(() => void pollDesktopDaemon(), 1500);
  }
}

async function retryDesktopDaemon(): Promise<void> {
  if (!isWailsWindows()) return;
  desktopDaemon = { running: false, starting: true, error: "" };
  renderHeader();
  if (!status) renderNetworks();
  try {
    await backend.ensureDaemon();
  } catch {
    // /desktop/status carries the actionable error.
  }
  await pollDesktopDaemon();
}

function startDesktopDaemonWatch(): void {
  if (!isWailsWindows()) return;
  void pollDesktopDaemon();
}

/* ── Ensure daemon ────────────────────────────────────────────── */
async function ensureDaemon() {
  const btn = $("#header-svc-btn") as HTMLButtonElement;
  if (btn) { btn.disabled = true; btn.textContent = "正在初始化系统服务…"; }
  try {
    await backend.ensureDaemon();
    toast("后台服务已就绪");
  } catch (e) {
    toast(String(e), "err");
  } finally {
    if (btn) btn.disabled = false;
    await refresh();
  }
}

/* ── First-run onboarding ─────────────────────────────────────── */
let onboardingBound = false;
let firstRunPasswordHandler: ((password: string) => Promise<void>) | null = null;

function hideOnboarding(): void {
  const ov = $("#onboarding") as HTMLElement | null;
  if (ov) ov.hidden = true;
}

function canShowFirstRunPassword(): boolean {
  // Only the browser/Docker Web console requires a login password. Wails
  // desktop and Android use a trusted local ctl-token proxy and must not be
  // prompted to set one during first-run onboarding.
  return isDockerOrWebClient() && firstRunPasswordHandler !== null;
}

function syncOnboardingMiddleHeight(): void {
  const middle = document.querySelector<HTMLElement>("#onboarding .onb-middle");
  if (!middle) return;
  const steps = Array.from(document.querySelectorAll<HTMLElement>("#onboarding .onb-step"));
  if (!steps.length) return;
  const hidden = steps.map((el) => el.hidden);
  steps.forEach((el) => { el.hidden = false; el.style.visibility = "hidden"; });
  const max = Math.max(...steps.map((el) => el.scrollHeight));
  steps.forEach((el, i) => { el.hidden = hidden[i]; el.style.visibility = ""; });
  if (max > 0) middle.style.height = `${max}px`;
}

function bindOnboarding(): void {
  if (onboardingBound) return;
  onboardingBound = true;
  window.addEventListener("resize", syncOnboardingMiddleHeight);
  $("#onb-legal-link")?.addEventListener("click", (e) => {
    e.preventDefault();
    openLegalModal();
  });
  const agree = $("#onb-agree") as HTMLInputElement | null;
  const agreeBtn = $("#onb-agree-btn") as HTMLButtonElement | null;
  const legalMsg = $("#onb-legal-msg") as HTMLElement | null;
  const syncAgreeState = () => {
    if (agreeBtn) agreeBtn.disabled = !agree?.checked;
  };
  agree?.addEventListener("change", syncAgreeState);
  syncAgreeState();
  agreeBtn?.addEventListener("click", () => {
    if (!agree?.checked) {
      if (legalMsg) { legalMsg.className = "msg err"; legalMsg.textContent = "请先阅读并勾选同意协议"; }
      return;
    }
    if (legalMsg) { legalMsg.className = "msg"; legalMsg.textContent = ""; }
    markLegalAccepted();
    if (canShowFirstRunPassword()) {
      showOnboardingStep("password");
      return;
    }
    maybeShowOnboarding();
  });
  $("#onb-decline")?.addEventListener("click", (e) => {
    e.preventDefault();
    toast("如不同意协议，请停止使用并卸载本软件", "err");
  });
  const pw = $("#onb-password") as HTMLInputElement | null;
  const pw2 = $("#onb-password2") as HTMLInputElement | null;
  const pwBtn = $("#onb-password-submit") as HTMLButtonElement | null;
  const pwMsg = $("#onb-password-msg") as HTMLElement | null;
  const submitPassword = async () => {
    if (!firstRunPasswordHandler || !pw || !pw2) return;
    if (pw.value.length < 8) {
      if (pwMsg) { pwMsg.className = "msg err"; pwMsg.textContent = "密码至少需要 8 个字符"; }
      return;
    }
    if (pw.value !== pw2.value) {
      if (pwMsg) { pwMsg.className = "msg err"; pwMsg.textContent = "两次输入不一致"; }
      return;
    }
    if (pwMsg) { pwMsg.className = "msg"; pwMsg.textContent = "正在设置…"; }
    if (pwBtn) pwBtn.disabled = true;
    try {
      await firstRunPasswordHandler(pw.value);
      firstRunPasswordHandler = null;
      if (status) status.webPasswordSet = true;
      if (pw) pw.value = "";
      if (pw2) pw2.value = "";
      hideOnboarding();
    } catch (err) {
      if (pwMsg) { pwMsg.className = "msg err"; pwMsg.textContent = `设置失败: ${String(err)}`; }
    } finally {
      if (pwBtn) pwBtn.disabled = false;
    }
  };
  pwBtn?.addEventListener("click", () => { void submitPassword(); });
  pw2?.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); void submitPassword(); } });
  document.querySelectorAll<HTMLButtonElement>("[data-onb-eye]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const input = document.getElementById(btn.dataset.onbEye || "") as HTMLInputElement | null;
      if (!input) return;
      const show = input.type === "password";
      input.type = show ? "text" : "password";
      btn.textContent = show ? "隐藏" : "显示";
      btn.setAttribute("aria-label", show ? "隐藏密码" : "显示密码");
    });
  });
}

function showOnboardingStep(step: "legal" | "password"): void {
  const ov = $("#onboarding") as HTMLElement | null;
  const legalStep = $("#onb-legal-step") as HTMLElement | null;
  const passwordStep = $("#onb-password-step") as HTMLElement | null;
  const legalActions = $("#onb-legal-actions") as HTMLElement | null;
  const passwordActions = $("#onb-password-actions") as HTMLElement | null;
  const card = $("#onb-card") as HTMLElement | null;
  if (!ov) return;
  if (card) card.dataset.step = step;
  syncOnboardingMiddleHeight();
  if (legalStep) legalStep.hidden = step !== "legal";
  if (passwordStep) passwordStep.hidden = step !== "password";
  if (legalActions) legalActions.hidden = step !== "legal";
  if (passwordActions) passwordActions.hidden = step !== "password";
  ov.hidden = false;
}

export function showFirstRunGate(
  onSetPassword: (password: string) => Promise<void>,
  skipLegal = false,
): void {
  const ov = $("#onboarding") as HTMLElement | null;
  if (!ov) return;
  bindOnboarding();
  firstRunPasswordHandler = onSetPassword;
  if (!skipLegal) {
    const agree = $("#onb-agree") as HTMLInputElement | null;
    const agreeBtn = $("#onb-agree-btn") as HTMLButtonElement | null;
    const legalMsg = $("#onb-legal-msg") as HTMLElement | null;
    if (agree) agree.checked = false;
    if (agreeBtn) agreeBtn.disabled = true;
    if (legalMsg) { legalMsg.className = "msg"; legalMsg.textContent = ""; }
  }
  showOnboardingStep(skipLegal ? "password" : "legal");
}

function maybeShowOnboarding(): void {
  const ov = $("#onboarding") as HTMLElement | null;
  if (!ov) return;
  if (!appReady) {
    ov.hidden = true;
    return;
  }
  bindOnboarding();
  if (!hasAnyCurrentLegal()) {
    // A transient daemon restart must not look like a fresh install and
    // re-open the agreement. Wait for authoritative status first.
    if (!status) {
      ov.hidden = true;
      return;
    }
    showOnboardingStep("legal");
    return;
  }
  syncLegalAcceptance();
  if (!status) {
    ov.hidden = true;
    return;
  }
  // The Web console's first-run gate supplies this handler. Desktop and
  // Android never receive it, even if their daemon has no Web password set.
  if (isDockerOrWebClient() && status.webPasswordSet === false && canShowFirstRunPassword()) {
    showOnboardingStep("password");
    return;
  }
  ov.hidden = true;
}

/* ── Event bindings ───────────────────────────────────────────── */
function bindEvents() {
  window.addEventListener("dragover", (e) => {
    const dt = e.dataTransfer;
    if (dt && Array.from(dt.types ?? []).includes("Files")) e.preventDefault();
  });
  window.addEventListener("drop", (e) => {
    const dt = e.dataTransfer;
    if (dt && (Array.from(dt.types ?? []).includes("Files") || (dt.files?.length ?? 0) > 0)) e.preventDefault();
  });
  $("#btn-info")?.addEventListener("click", () => openSettingsModal());
  $("#update-banner-link")?.addEventListener("click", async (e) => {
    e.preventDefault();
    if (!latestRelease) {
      try { await checkForUpdatesOnce(true); } catch { /* ignore */ }
    }
    openSettingsModal({ tab: "about-update", sectionId: "settings-update" });
    if (!latestRelease || !hasNewClientVersion()) return;
    // Desktop and Android can self-upgrade: start immediately while the
    // settings modal shows the progress panel. Docker/Web/firmware land on
    // the update section so the user sees the command or manual action.
    if ((isAndroidClient() || !!backend.hasDaemonControl) && canSelfUpgradeClient()) {
      await triggerClientUpgrade();
    }
  });
  $("#empty-create")?.addEventListener("click", openCreateModal);
  $("#empty-join")?.addEventListener("click", () => openJoinModal());
  bindNetworkTabDrag();
  $("#network-tabs")?.addEventListener("click", (e) => {
    if (Date.now() < suppressNetworkTabClickUntil) return;
    const target = e.target as HTMLElement;
    if (target.closest("#btn-add-network")) {
      openNetworkChooser();
      return;
    }
    const pendingTab = target.closest<HTMLElement>("[data-pid]");
    if (pendingTab?.dataset.pid) {
      openPendingDetail(pendingTab.dataset.pid);
      return;
    }
    const tab = target.closest<HTMLElement>("[data-nid]");
    if (tab?.dataset.nid) void openNetworkDetail(tab.dataset.nid);
  });
  $("#btn-create")?.addEventListener("click", openCreateModal);
  $("#btn-join")?.addEventListener("click", () => openJoinModal());
  $("#btn-refresh")?.addEventListener("click", async () => { await refresh(true); toast("已刷新"); });
  $("#btn-leave-all")?.addEventListener("click", async () => {
    try {
      await backend.leave("");
      toast("已停止全部网络");
    } catch (e) {
      toast(String(e), "err");
    }
    await refresh();
  });

  // Mobile header dropdown
  const btnMore = $("#btn-more") as HTMLButtonElement | null;
  const dropdown = $("#header-dropdown") as HTMLElement | null;
  if (btnMore && dropdown) {
    btnMore.addEventListener("click", (e) => {
      e.stopPropagation();
      dropdown.hidden = !dropdown.hidden;
    });
    document.addEventListener("click", () => { dropdown.hidden = true; });
    dropdown.querySelectorAll<HTMLElement>("[data-action]").forEach((item) => {
      item.addEventListener("click", () => {
        dropdown.hidden = true;
        const action = item.dataset.action;
        if (action === "refresh") void refresh(true);
        else if (action === "info") openSettingsModal();
        else if (action === "logout") { /* logout handled in adapter */ window.dispatchEvent(new Event("snet-logout")); }
      });
    });
  }
}

/* ── Init ─────────────────────────────────────────────────────── */
export async function init(b: Backend) {
  backend = b;
  const viewerParams = new URLSearchParams(window.location.search);
  if (viewerParams.get("window") === "ssh") {
    initSSHWindowRoute(b);
    return;
  }
  if (viewerParams.get("viewer") === "screen-share") {
    initScreenShareViewerRoute();
    return;
  }
  initFloatingScrollbars();
  await loadQR();
  initTabs();
  bindNetListEvents();
  bindNetworkDetailEvents();
  bindEvents();
  if (backend.fileTransferConfig) void loadFileTransferConfig();
  if (backend.fileTransferSessionHeartbeat) {
    setInterval(() => { void heartbeatFileTransferSessions(); }, 15000);
  }
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) cancelServiceProbes();
  });
  installNotificationOpenBridge();
  startNotificationFeed();
  startNotificationSnapshotPoll();
  void loadNotificationSettingsInto();
  const dismissOnWindowLeave = () => dismissTransientUI();
  window.addEventListener("pagehide", dismissOnWindowLeave);
  window.addEventListener("beforeunload", dismissOnWindowLeave);
  window.addEventListener("snet-window-hidden", dismissOnWindowLeave);
  const wailsRuntime = (globalThis as unknown as { wails?: { Events?: { On?: (name: string, cb: () => void) => void } } }).wails;
  if (wailsRuntime?.Events && typeof wailsRuntime.Events.On === "function") {
    try { wailsRuntime.Events.On("snet-window-hidden", dismissOnWindowLeave); } catch { /* ignore */ }
  }
  // Hide logout button on Desktop/Android (not needed without login)
  if (backend.hasDaemonControl) {
    document.documentElement.classList.add("wails-desktop", isWailsWindows() ? "wails-windows" : "wails-macos");
    const lo = $("#btn-logout") as HTMLElement | null;
    if (lo) lo.style.display = "none";
    document.querySelectorAll<HTMLElement>("[data-action=\"logout\"]").forEach((el) => { el.style.display = "none"; });
  }
  startDesktopDaemonWatch();
  if (isAndroidClient()) {
    refreshNativeScreenShareState();
    setInterval(() => {
      if (document.hidden) return;
      if (refreshNativeScreenShareState() && detailNid) renderNetworkDetail();
    }, 1500);
  }
  showStartupState("正在启动 Snet", "正在连接后台服务，请稍候…");
  renderNetworks();
  void refresh();
  setInterval(() => {
    if (!document.hidden && !refreshing) void refresh();
  }, 5000);
}
