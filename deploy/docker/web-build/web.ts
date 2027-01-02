/* ── Web adapter: fetch HTTP → shared UI ────────────────────────
 * Thin adapter: provides Backend + auth flow, delegates UI to shared/ui.ts.
 */
import type { Backend, DaemonStatus, DesktopDaemonStatus, UpdateCheckResp, UpgradeProgress, GatewayInfo, WireGuardExport, WireGuardConfigResp, NetInfoDetail, PeersResp, CreateResp, JoinResp, RelayRoute, InviteLinkResp, RotateInviteResp, InviteInfo, IngressRoute, CreateIngressReq, NetworkCreationPolicy, NetworkService, ServiceProbeTarget, ServiceProbeResp, ScreenShareStateResp, ScreenShareStartResp, ScreenShareICEResp, ScreenShareJoinResp, ScreenShareEvent, ScreenShareSignalReq, ScreenShareRequest, ScreenShareRequestsResp, FileTransfer, FileTransferListResp, FileTransferStateResp, FileTransferConfig, SSHConfigState, SSHAIConfig, SSHProfileInfo, SSHSessionReq, SSHSessionResp, SSHEvent, SSHFileList, SelfFileList, NotificationSettings, NotificationItem, NotificationEvent, NotificationSnapshot, AuditEvent, ACLState, ACLGroup, ACLPolicy } from "../../../shared/web/types.js";
import { init, showFirstRunGate } from "../../../shared/web/ui.js";
import { LEGAL_VERSION, writeLocalLegalAcceptance, clearLocalLegalAcceptance } from "../../../shared/web/legal.js";
import { initI18n } from "../../../shared/web/i18n.js";

const NS = "/ctl";
const AUTH_NS = "/ctl/auth";
let authToken: string | null = localStorage.getItem("snet_token") || null;

/* ── fetch helpers ────────────────────────────────────────────── */
function requestTimeoutMs(path: string, method = "GET"): number {
  if (path === "/status" || path.startsWith("/status?")) return 4500;
  if (path === "/create" || path === "/join" || path === "/inspect-invite" ||
      path === "/create-policy" || path === "/verify-create-code" ||
      path.startsWith("/upgrade/")) return 60000;
  if (path.startsWith("/screen-share/events")) return 15000;
  if (path.startsWith("/notifications/events")) return 16000;
  if (path.startsWith("/ssh/events")) return 19000;
  if (path === "/ssh/session") return 30000;
  if (path.startsWith("/ssh/sftp/upload") || path.startsWith("/ssh/sftp/download")) return 0;
  if (path.startsWith("/ssh/sftp")) return 30000;
  if (path.startsWith("/screen-share")) return 15000;
  if (path === "/file-transfers/stage") return 0;
  // Hashing local files for offer metadata can take a while for large files.
  if (path === "/file-transfers/offer") return 0;
  if (path.startsWith("/file-transfers")) return 15000;
  if (method === "GET" &&
      (path.startsWith("/netinfo") || path.startsWith("/peers") ||
       path.startsWith("/ingress") || path.startsWith("/services") ||
       path.startsWith("/gateways") || path.startsWith("/check-update"))) {
    return 3500;
  }
  if (method === "GET") return 6000;
  if (path === "/diagnostics/upload") return 30000;
  return 15000;
}

async function abortableFetch(url: string, init: RequestInit, timeoutMs: number): Promise<Response> {
  const controller = new AbortController();
  const external = init.signal;
  const onExternalAbort = () => controller.abort();
  if (external) {
    if (external.aborted) controller.abort();
    else external.addEventListener("abort", onExternalAbort, { once: true });
  }
  const timer = timeoutMs > 0 ? setTimeout(() => controller.abort(), timeoutMs) : null;
  try {
    return await fetch(url, { ...init, signal: controller.signal });
  } catch (e) {
    if (controller.signal.aborted) {
      throw new Error(external?.aborted ? "请求已取消" : "请求超时");
    }
    throw e;
  } finally {
    if (timer !== null) clearTimeout(timer);
    external?.removeEventListener("abort", onExternalAbort);
  }
}

async function api(path: string, opts?: RequestInit): Promise<any> {
  const headers: Record<string, string> = { ...((opts?.headers as Record<string, string>) || {}) };
  if (authToken) headers["Authorization"] = "Bearer " + authToken;
  const res = await abortableFetch(NS + path, { ...opts, headers }, requestTimeoutMs(path, opts?.method || "GET"));
  const text = await res.text();
  if (!res.ok) {
    if (res.status === 401) {
      authToken = null;
      localStorage.removeItem("snet_token");
      // Wails desktop must never fall back to the browser login/setup flow.
      if (!isWailsDesktop()) showPage("login-page");
    }
    let msg = "HTTP " + res.status;
    try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch {}
    throw new Error(msg);
  }
  if (!text) return null;
  return JSON.parse(text);
}

async function authApi(path: string, opts?: RequestInit): Promise<any> {
  const headers: Record<string, string> = (opts?.headers as Record<string, string>) || {};
  if (authToken) headers["Authorization"] = "Bearer " + authToken;
  if (opts?.body && !headers["Content-Type"]) headers["Content-Type"] = "application/json";
  const res = await abortableFetch(AUTH_NS + path, { ...opts, headers }, 6000);
  const text = await res.text();
  if (!res.ok) {
    let msg = "HTTP " + res.status;
    try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch {}
    throw new Error(msg);
  }
  if (!text) return null;
  return JSON.parse(text);
}

function jsonPost(path: string, body: Record<string, unknown>): RequestInit {
  return { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
}

/* ── Auth flow ────────────────────────────────────────────────── */
async function checkAuth(): Promise<"no_password" | "needs_login" | "authenticated"> {
  try {
    const resp = await authApi("/check");
    if (!resp.hasPassword) return "no_password";
    if (resp.authenticated) return "authenticated";
    return "needs_login";
  } catch {
    return "needs_login";
  }
}

async function doLogin(password: string, remember: boolean): Promise<void> {
  const resp = await authApi("/login", { method: "POST", body: JSON.stringify({ password, remember }) });
  authToken = resp.token;
  localStorage.setItem("snet_token", authToken!);
}

async function doLogout(): Promise<void> {
  try { await authApi("/logout", { method: "POST" }); } catch {}
  authToken = null;
  localStorage.removeItem("snet_token");
}

async function doSetPassword(current: string, newPass: string): Promise<void> {
  await authApi("/password", { method: "POST", body: JSON.stringify({ current, new: newPass }) });
}

/* ── Wails detection ──────────────────────────────────────────── */
function isWailsDesktop(): boolean {
  const loc = typeof window !== "undefined" ? window.location : null;
  return typeof (window as any).runtime !== "undefined" ||
    typeof (window as any)._wails !== "undefined" ||
    typeof (window as any).wails !== "undefined" ||
    typeof (window as any).go !== "undefined" ||
    (!!loc && (loc.protocol === "wails:" || loc.hostname === "wails.localhost"));
}

function isAndroidWebView(): boolean {
  return (globalThis as any).__SNET_ANDROID__ === true;
}

/* ── Page routing ─────────────────────────────────────────────── */
function showPage(id: string) {
  for (const p of ["app", "login-page", "setup-page"]) {
    const el = document.getElementById(p);
    if (el) el.hidden = (p !== id);
  }
  document.body.classList.toggle("app-active", id === "app");
}

/* ── Backend implementation ───────────────────────────────────── */
const backend: Backend = {
  hasDaemonControl: false,

  async changePassword(current: string, next: string): Promise<void> {
    await doSetPassword(current, next);
  },

  async status(): Promise<DaemonStatus | null> {
    try { return await api("/status"); } catch { return null; }
  },

  async notificationRequests(): Promise<NotificationSnapshot> {
    return api("/notifications/requests");
  },
  async notificationEvents(after: number, wait = 6, signal?: AbortSignal): Promise<NotificationEvent[]> {
    return api("/notifications/events?after=" + encodeURIComponent(String(after)) + "&wait=" + encodeURIComponent(String(wait)), { signal });
  },
  async notificationAction(params: { id: string; action: string }): Promise<void> {
    await api("/notifications/action", jsonPost("/notifications/action", { id: params.id, action: params.action }));
  },
  async notificationSettings(): Promise<NotificationSettings> {
    return api("/notifications/settings");
  },
  async setNotificationSettings(patch: Partial<NotificationSettings>): Promise<NotificationSettings> {
    return api("/notifications/settings", jsonPost("/notifications/settings", patch as Record<string, unknown>));
  },
  async notificationTest(): Promise<void> {
    await api("/notifications/test", { method: "POST" });
  },

  async acceptLegal(version: string, platform: string): Promise<void> {
    await api("/legal/accept", jsonPost("/legal/accept", { version, platform }));
  },

  async create(params: { server: string; port: number; name: string; subnet: string; approvalRequired: boolean; createCode?: string; description?: string; tags?: string[]; visibility?: string; dnsLabel?: string; dnsEnabled?: boolean }): Promise<CreateResp> {
    const r = await api("/create", jsonPost("/create", {
      server: params.server,
      name: params.name, subnet: params.subnet, port: params.port,
      approvalRequired: params.approvalRequired,
      createCode: params.createCode ?? "",
      dnsLabel: params.dnsLabel ?? "",
      dnsEnabled: !!params.dnsEnabled,
    }));
    // The daemon builds the link so the encrypted coordination-server
    // reference is identical to the one used by invite/rotate flows.
    return { ...r, link: r.link || "" };
  },

  async createPolicy(params: { server: string }): Promise<NetworkCreationPolicy> {
    return api("/create-policy", jsonPost("/create-policy", { server: params.server }));
  },
  async verifyCreateCode(params: { server: string; code: string }): Promise<void> {
    await api("/verify-create-code", jsonPost("/verify-create-code", params));
  },

  async inspectInvite(link: string): Promise<InviteInfo> {
    return api("/inspect-invite", jsonPost("/inspect-invite", { link }));
  },

  async join(params: { port: number; link: string }): Promise<JoinResp> {
    return api("/join", jsonPost("/join", {
      link: params.link, port: params.port,
    }));
  },

  async rejoin(nid: string): Promise<void> { await api("/rejoin", jsonPost("/rejoin", { nid })); },
  async leave(nid: string): Promise<void> { await api("/leave", jsonPost("/leave", { nid })); },
  async remove(nid: string): Promise<void> { await api("/remove", jsonPost("/remove", { nid })); },
  async deleteNet(nid: string): Promise<void> { await api("/delete", jsonPost("/delete", { nid })); },

  async netinfo(nid: string, fresh?: boolean): Promise<NetInfoDetail> { return api("/netinfo?nid=" + encodeURIComponent(nid) + (fresh ? "&fresh=1" : "")); },
  async acl(nid: string): Promise<ACLState> { return api("/acl?nid=" + encodeURIComponent(nid)); },
  async setACLMode(params: { nid: string; mode: string }): Promise<void> { await api("/acl/mode", jsonPost("/acl/mode", params)); },
  async createACLGroup(params: { nid: string; name: string; description?: string }): Promise<ACLGroup> { return api("/acl/groups", jsonPost("/acl/groups", params)); },
  async updateACLGroup(params: { nid: string; groupId: string; name?: string; description?: string }): Promise<ACLGroup> { return api("/acl/groups", { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify(params) }); },
  async deleteACLGroup(params: { nid: string; groupId: string }): Promise<void> { await api("/acl/groups?nid=" + encodeURIComponent(params.nid) + "&gid=" + encodeURIComponent(params.groupId), { method: "DELETE" }); },
  async setACLGroupMembers(params: { nid: string; groupId: string; nodeIds: string[] }): Promise<void> { await api("/acl/groups/members", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(params) }); },
  async setNodeGroups(params: { nid: string; nodeId: string; groupIds: string[] }): Promise<void> { await api("/acl/node-groups", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(params) }); },
  async createACLPolicy(params: { nid: string; name: string; action: string; sourceGroupIds: string[]; destinationGroupIds: string[]; enabled?: boolean }): Promise<ACLPolicy> { return api("/acl/policies", jsonPost("/acl/policies", params)); },
  async deleteACLPolicy(params: { nid: string; policyId: string }): Promise<void> { await api("/acl/policies?nid=" + encodeURIComponent(params.nid) + "&pid=" + encodeURIComponent(params.policyId), { method: "DELETE" }); },
  async updateACLPolicy(params: { nid: string; policyId: string; enabled?: boolean; name?: string; action?: string; sourceGroupIds?: string[]; destinationGroupIds?: string[] }): Promise<ACLPolicy> { return api("/acl/policies", { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify(params) }); },
  async audit(nid: string, params?: { limit?: number; before?: number; action?: string; actor?: string; result?: string }): Promise<AuditEvent[]> {
    const q = new URLSearchParams({ nid });
    if (params?.limit) q.set("limit", String(params.limit));
    if (params?.before) q.set("before", String(params.before));
    if (params?.action) q.set("action", params.action);
    if (params?.actor) q.set("actor", params.actor);
    if (params?.result) q.set("result", params.result);
    return api("/audit?" + q.toString());
  },
  async auditExport(nid: string, format: "csv" | "jsonl", params?: { before?: number; action?: string; actor?: string; result?: string }): Promise<string> {
    const q = new URLSearchParams({ nid, format });
    if (params?.before) q.set("before", String(params.before));
    if (params?.action) q.set("action", params.action);
    if (params?.actor) q.set("actor", params.actor);
    if (params?.result) q.set("result", params.result);
    const headers: Record<string, string> = {};
    if (authToken) headers["Authorization"] = "Bearer " + authToken;
    const res = await abortableFetch(NS + "/audit/export?" + q.toString(), { headers }, 15000);
    const text = await res.text();
    if (!res.ok) throw new Error("HTTP " + res.status + (text ? " " + text : ""));
    return text;
  },
  async peers(nid: string, fresh?: boolean): Promise<PeersResp> { return api("/peers?nid=" + encodeURIComponent(nid) + (fresh ? "&fresh=1" : "")); },

  async gateways(nid: string): Promise<GatewayInfo[]> {
    return api("/gateways?nid=" + encodeURIComponent(nid));
  },

  async wireguardConfig(nid: string, gatewayNodeID: string): Promise<WireGuardConfigResp> {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (authToken) headers.Authorization = "Bearer " + authToken;
    const res = await abortableFetch(NS + "/wireguard-config", {
      method: "POST",
      headers,
      body: JSON.stringify({ nid, gatewayNodeID }),
    }, 15000);
    const text = await res.text();
    if (!res.ok) {
      let msg = "HTTP " + res.status;
      try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch {}
      throw new Error(msg);
    }
    return JSON.parse(text) as WireGuardConfigResp;
  },

  async wireguardExports(nid: string): Promise<WireGuardExport[]> {
    return api("/wireguard-exports?nid=" + encodeURIComponent(nid));
  },

  async updateSettings(params: { nid: string; name: string; subnet: string; approvalRequired: boolean | null; dnsLabel?: string; dnsEnabled?: boolean | null }): Promise<void> {
    await api("/settings", jsonPost("/settings", {
      nid: params.nid, name: params.name, subnet: params.subnet, approvalRequired: params.approvalRequired,
      dnsLabel: params.dnsLabel ?? "", dnsEnabled: params.dnsEnabled ?? null,
    }));
  },

  async fileTransfers(nid: string): Promise<FileTransferListResp> {
    return api("/file-transfers?nid=" + encodeURIComponent(nid));
  },
  async fileTransferGet(nid: string, id: string): Promise<FileTransferStateResp> {
    return api("/file-transfers/state?nid=" + encodeURIComponent(nid) + "&id=" + encodeURIComponent(id));
  },
  async stageFileTransferFiles(files: File[]): Promise<{ paths: string[] }> {
    const fd = new FormData();
    for (const file of files) fd.append("files", file, file.name);
    const headers: Record<string, string> = {};
    if (authToken) headers.Authorization = "Bearer " + authToken;
    const res = await abortableFetch(NS + "/file-transfers/stage", { method: "POST", headers, body: fd }, 0);
    const text = await res.text();
    if (!res.ok) {
      if (res.status === 401) {
        authToken = null;
        localStorage.removeItem("snet_token");
        if (!isWailsDesktop()) showPage("login-page");
      }
      let msg = "HTTP " + res.status;
      try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch {}
      throw new Error(msg);
    }
    return JSON.parse(text || "{}");
  },
  async offerFileTransfer(params: { nid: string; targetNodeId: string; paths: string[]; sessionId?: string }): Promise<FileTransfer> {
    return api("/file-transfers/offer", jsonPost("/file-transfers/offer", params));
  },
  async acceptFileTransfer(params: { nid: string; transferId: string }): Promise<FileTransfer> {
    return api("/file-transfers/accept", jsonPost("/file-transfers/accept", params));
  },
  async declineFileTransfer(params: { nid: string; transferId: string }): Promise<void> {
    await api("/file-transfers/decline", jsonPost("/file-transfers/decline", params));
  },
  async cancelFileTransfer(params: { nid: string; transferId: string }): Promise<void> {
    await api("/file-transfers/cancel", jsonPost("/file-transfers/cancel", params));
  },
  async deleteFileTransfer(params: { nid: string; transferId: string }): Promise<void> {
    await api("/file-transfers/delete", jsonPost("/file-transfers/delete", params));
  },
  async clearFileTransfers(params: { nid: string }): Promise<{ cleared?: number }> {
    return api("/file-transfers/clear", jsonPost("/file-transfers/clear", params));
  },
  async sendFileTransfer(params: { nid: string; transferId: string }): Promise<FileTransfer> {
    return api("/file-transfers/send", jsonPost("/file-transfers/send", params));
  },
  async retryFileTransfer(params: { nid: string; transferId: string }): Promise<FileTransfer> {
    return api("/file-transfers/retry", jsonPost("/file-transfers/retry", params));
  },
  async fileTransferSessionHeartbeat(params: { nid: string; transferId: string }): Promise<void> {
    await api("/file-transfers/session/heartbeat", jsonPost("/file-transfers/session/heartbeat", params));
  },
  async fileTransferSessionClose(params: { nid: string; transferId: string }): Promise<void> {
    await api("/file-transfers/session/close", jsonPost("/file-transfers/session/close", params));
  },
  async fileTransferConfig(): Promise<FileTransferConfig> {
    return api("/file-transfers/config");
  },
  async sshConfig(): Promise<SSHConfigState> {
    return api("/ssh/config");
  },
  async setRemoteSSHConfig(params: { enabled: boolean; localPort: number; gatewayPort: number }): Promise<SSHConfigState> {
    return api("/ssh/config", jsonPost("/ssh/config", params));
  },
  async setSSHAIConfig(cfg: SSHAIConfig): Promise<SSHConfigState> {
    return api("/ssh/ai/config", jsonPost("/ssh/ai/config", cfg));
  },
  async sshProfile(nid: string, nodeId: string): Promise<SSHProfileInfo> {
    return api("/ssh/profile?nid=" + encodeURIComponent(nid) + "&nodeId=" + encodeURIComponent(nodeId));
  },
  async trustSSHHostKey(params: { nid: string; nodeId: string; fingerprint: string }): Promise<void> {
    await api("/ssh/hostkey/trust", jsonPost("/ssh/hostkey/trust", params));
  },
  async clearSSHProfile(params: { nid: string; nodeId: string }): Promise<void> {
    await api("/ssh/profile/clear", jsonPost("/ssh/profile/clear", params));
  },
  async clearSSHHostKey(params: { nid: string; nodeId: string }): Promise<void> {
    await api("/ssh/hostkey/clear", jsonPost("/ssh/hostkey/clear", params));
  },
  async sshSFTPList(params: { sessionId: string; path?: string }): Promise<SSHFileList> {
    const q = new URLSearchParams({ sessionId: params.sessionId });
    if (params.path) q.set("path", params.path);
    return api("/ssh/sftp/list?" + q.toString());
  },
  async sshSFTPMkdir(params: { sessionId: string; path: string; name: string }): Promise<void> {
    await api("/ssh/sftp/mkdir", jsonPost("/ssh/sftp/mkdir", params));
  },
  async sshSFTPRename(params: { sessionId: string; path: string; name: string }): Promise<void> {
    await api("/ssh/sftp/rename", jsonPost("/ssh/sftp/rename", params));
  },
  async sshSFTPDelete(params: { sessionId: string; path: string; recursive?: boolean }): Promise<void> {
    await api("/ssh/sftp/delete", jsonPost("/ssh/sftp/delete", params));
  },
  async sshSFTPUpload(params: {
    sessionId: string;
    dir: string;
    name: string;
    file: File;
    overwrite?: boolean;
    onProgress?: (loaded: number, total: number) => void;
  }): Promise<void> {
    const q = new URLSearchParams({ sessionId: params.sessionId, dir: params.dir, name: params.name });
    if (params.overwrite) q.set("overwrite", "1");
    await new Promise<void>((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open("POST", NS + "/ssh/sftp/upload?" + q.toString());
      if (authToken) xhr.setRequestHeader("Authorization", "Bearer " + authToken);
      xhr.setRequestHeader("Content-Type", "application/octet-stream");
      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && params.onProgress) params.onProgress(ev.loaded, ev.total);
      };
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          resolve();
          return;
        }
        let msg = "HTTP " + xhr.status;
        try {
          const j = JSON.parse(xhr.responseText);
          if (j.error) msg = j.error;
        } catch {
          if (xhr.responseText) msg = xhr.responseText;
        }
        reject(new Error(msg));
      };
      xhr.onerror = () => reject(new Error("上传失败"));
      xhr.onabort = () => reject(new Error("上传已取消"));
      xhr.send(params.file);
    });
  },
  async sshSFTPDownload(params: { sessionId: string; path: string }): Promise<Blob> {
    const headers: Record<string, string> = {};
    if (authToken) headers.Authorization = "Bearer " + authToken;
    const res = await abortableFetch(
      NS + "/ssh/sftp/download?sessionId=" + encodeURIComponent(params.sessionId) + "&path=" + encodeURIComponent(params.path),
      { headers },
      0,
    );
    if (!res.ok) {
      const text = await res.text();
      let msg = "HTTP " + res.status;
      try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch { if (text) msg = text; }
      throw new Error(msg);
    }
    return await res.blob();
  },
  async openSSHSession(params: SSHSessionReq): Promise<SSHSessionResp> {
    return api("/ssh/session", jsonPost("/ssh/session", params));
  },
  async reconnectSSHSession(params: { sessionId: string }): Promise<void> {
    await api("/ssh/reconnect", jsonPost("/ssh/reconnect", params));
  },
  async sshEvents(sessionId: string, after: number, wait = 6, signal?: AbortSignal): Promise<SSHEvent[]> {
    const path = "/ssh/events?sessionId=" + encodeURIComponent(sessionId) + "&after=" + encodeURIComponent(String(after)) + "&wait=" + encodeURIComponent(String(wait));
    return api(path, { signal });
  },
  async sshInput(params: { sessionId: string; data: string }): Promise<void> {
    await api("/ssh/input", jsonPost("/ssh/input", params));
  },
  async sshResize(params: { sessionId: string; cols: number; rows: number }): Promise<void> {
    await api("/ssh/resize", jsonPost("/ssh/resize", params));
  },
  async closeSSHSession(params: { sessionId: string }): Promise<void> {
    await api("/ssh/close", jsonPost("/ssh/close", params));
  },
  async sendSSHAIMessage(params: { sessionId: string; text: string }): Promise<void> {
    await api("/ssh/ai/message", jsonPost("/ssh/ai/message", params));
  },
  async resolveSSHAIDecision(params: { sessionId: string; requestId: string; decision: string; command?: string; answer?: string }): Promise<void> {
    await api("/ssh/ai/decision", jsonPost("/ssh/ai/decision", params));
  },
  async cancelSSHAI(params: { sessionId: string }): Promise<void> {
    await api("/ssh/ai/cancel", jsonPost("/ssh/ai/cancel", params));
  },
  async clearSSHAI(params: { sessionId: string }): Promise<void> {
    await api("/ssh/ai/clear", jsonPost("/ssh/ai/clear", params));
  },
  async rerunSSHAICommand(params: { sessionId: string; command: string; purpose?: string; timeoutSec?: number }): Promise<void> {
    await api("/ssh/ai/rerun", jsonPost("/ssh/ai/rerun", params));
  },
  async selfFilesList(path: string): Promise<SelfFileList> {
    return api("/self-files?path=" + encodeURIComponent(path || ""));
  },
  async selfFilesUpload(path: string, files: File[]): Promise<{ path: string; uploaded: string[] }> {
    const fd = new FormData();
    for (const f of files) fd.append("files", f, f.name);
    const headers: Record<string, string> = {};
    if (authToken) headers.Authorization = "Bearer " + authToken;
    const res = await abortableFetch(NS + "/self-files/upload?path=" + encodeURIComponent(path || ""), { method: "POST", headers, body: fd }, 0);
    const text = await res.text();
    if (!res.ok) {
      let msg = "HTTP " + res.status;
      try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch { if (text) msg = text; }
      throw new Error(msg);
    }
    return text ? JSON.parse(text) : { path, uploaded: [] };
  },
  async selfFilesDownload(path: string): Promise<Blob> {
    const headers: Record<string, string> = {};
    if (authToken) headers.Authorization = "Bearer " + authToken;
    const res = await abortableFetch(NS + "/self-files/download?path=" + encodeURIComponent(path || ""), { headers }, 0);
    if (!res.ok) {
      const text = await res.text();
      let msg = "HTTP " + res.status;
      try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch { if (text) msg = text; }
      throw new Error(msg);
    }
    return await res.blob();
  },
  async selfFilesMkdir(path: string, name: string): Promise<void> {
    await api("/self-files/mkdir", jsonPost("/self-files/mkdir", { path, name }));
  },
  async selfFilesRename(path: string, name: string): Promise<void> {
    await api("/self-files/rename", jsonPost("/self-files/rename", { path, name }));
  },
  async selfFilesDelete(path: string): Promise<void> {
    await api("/self-files/delete", jsonPost("/self-files/delete", { path }));
  },
  async openSshWindow(params: { nid: string; nodeId: string; name?: string }): Promise<void> {
    if (isAndroidWebView()) {
      const bridge = (globalThis as any).SnetAndroid;
      if (bridge && typeof bridge.openSshWindow === "function") {
        bridge.openSshWindow(params.nid, params.nodeId, params.name || "");
        return;
      }
      throw new Error("当前 Android 客户端暂不支持独立 SSH 窗口，请使用桌面端或 Web 端");
    }
    if (isWailsDesktop()) {
      const res = await fetch("/desktop/ssh/open", jsonPost("/desktop/ssh/open", params));
      if (!res.ok) throw new Error((await res.text()) || "无法打开 SSH 窗口");
      return;
    }
    const url = "/?window=ssh&nid=" + encodeURIComponent(params.nid) + "&node=" + encodeURIComponent(params.nodeId) + (params.name ? "&name=" + encodeURIComponent(params.name) : "");
    const win = window.open(url, "_blank", "popup=yes,width=1200,height=820");
    if (!win) throw new Error("浏览器拦截了新窗口，请允许弹出窗口后重试");
    try { win.focus(); } catch { /* ignore */ }
  },
  async setFileTransferConfig(dir: string): Promise<FileTransferConfig> {
    return api("/file-transfers/config", jsonPost("/file-transfers/config", { dir }));
  },
  async openFileTransferDir(params: { nid: string; transferId: string }): Promise<void> {
    await api("/file-transfers/open-dir", jsonPost("/file-transfers/open-dir", params));
  },
  async pickFileTransferPaths(): Promise<string[] | null> {
    if (!isWailsDesktop()) return null;
    const res = await fetch("/desktop/file-transfer/pick-files", { method: "POST" });
    const text = await res.text();
    if (!res.ok) throw new Error(text || ("选择文件失败: HTTP " + res.status));
    try { return (JSON.parse(text)?.paths ?? []) as string[]; } catch { return []; }
  },
  async pickFileTransferDir(): Promise<string | null> {
    if (!isWailsDesktop()) return null;
    const res = await fetch("/desktop/file-transfer/pick-dir", { method: "POST" });
    const text = await res.text();
    if (!res.ok) throw new Error(text || ("选择保存目录失败: HTTP " + res.status));
    try { return String(JSON.parse(text)?.dir ?? ""); } catch { return ""; }
  },
  async screenShareState(nid: string): Promise<ScreenShareStateResp> {
    return api("/screen-share?nid=" + encodeURIComponent(nid));
  },
  async screenShareStart(nid: string, requireApproval = false): Promise<ScreenShareStartResp> {
    return api("/screen-share/start", jsonPost("/screen-share/start", { nid, requireApproval: !!requireApproval }));
  },
  async screenShareStop(nid: string): Promise<void> {
    await api("/screen-share/stop", jsonPost("/screen-share/stop", { nid }));
  },
  async screenShareHeartbeat(nid: string): Promise<void> {
    await api("/screen-share/heartbeat", jsonPost("/screen-share/heartbeat", { nid }));
  },
  async screenShareICE(nid: string): Promise<ScreenShareICEResp> {
    return api("/screen-share/ice?nid=" + encodeURIComponent(nid));
  },
  async screenShareJoin(nid: string): Promise<ScreenShareJoinResp> {
    return api("/screen-share/join", jsonPost("/screen-share/join", { nid }));
  },
  async screenShareLeave(params: { nid: string; nodeId?: string }): Promise<void> {
    await api("/screen-share/leave", { ...jsonPost("/screen-share/leave", params), keepalive: true });
  },
  async screenShareRequests(nid: string): Promise<ScreenShareRequestsResp> {
    return api("/screen-share/requests?nid=" + encodeURIComponent(nid));
  },
  async createScreenShareRequest(params: { nid: string; targetNodeId: string }): Promise<ScreenShareRequest> {
    return api("/screen-share/requests", jsonPost("/screen-share/requests", params));
  },
  async approveScreenShareRequest(params: { nid: string; requestId: string }): Promise<ScreenShareStartResp> {
    if (isAndroidWebView()) {
      const bridge = (globalThis as any).SnetAndroid;
      if (bridge && typeof bridge.approveScreenShareRequest === "function") {
        bridge.approveScreenShareRequest(params.nid, params.requestId);
        return {} as ScreenShareStartResp;
      }
    }
    return api("/screen-share/requests/approve", jsonPost("/screen-share/requests/approve", params));
  },
  async denyScreenShareRequest(params: { nid: string; requestId: string }): Promise<void> {
    await api("/screen-share/requests/deny", jsonPost("/screen-share/requests/deny", params));
  },
  async cancelScreenShareRequest(params: { nid: string; requestId: string }): Promise<void> {
    await api("/screen-share/requests/cancel", jsonPost("/screen-share/requests/cancel", params));
  },
  async screenShareApproveViewer(params: { nid: string; nodeId: string }): Promise<void> {
    await api("/screen-share/approve-viewer", jsonPost("/screen-share/approve-viewer", params));
  },
  async screenShareDenyViewer(params: { nid: string; nodeId: string }): Promise<void> {
    await api("/screen-share/deny-viewer", jsonPost("/screen-share/deny-viewer", params));
  },
  async openScreenShareViewer(params: { nid: string; nodeId: string }): Promise<void> {
    if (isAndroidWebView()) {
      const bridge = (globalThis as any).SnetAndroid;
      if (bridge && typeof bridge.openScreenShareViewer === "function") {
        bridge.openScreenShareViewer(params.nid, params.nodeId);
        return;
      }
      throw new Error("当前 Android 客户端不支持独立观看窗口，请更新客户端");
    }
    if (isWailsDesktop()) {
      const res = await fetch("/desktop/screen-share/open", jsonPost("/desktop/screen-share/open", params));
      if (!res.ok) throw new Error((await res.text()) || "无法打开观看窗口");
      return;
    }
    const url = "/?viewer=screen-share&nid=" + encodeURIComponent(params.nid) + "&sharer=" + encodeURIComponent(params.nodeId);
    const viewer = window.open(url, "_blank", "popup=yes,width=1100,height=820");
    if (!viewer) throw new Error("浏览器拦截了新窗口，请允许弹出窗口后重试");
    try { viewer.focus(); } catch { /* ignore */ }
  },
  async closeScreenShareViewer(): Promise<void> {
    if (isAndroidWebView()) {
      const bridge = (globalThis as any).SnetAndroid;
      if (bridge && typeof bridge.closeScreenShareViewer === "function") {
        bridge.closeScreenShareViewer();
        return;
      }
    }
    if (isWailsDesktop()) {
      try { await fetch("/desktop/screen-share/close", { method: "POST" }); } catch { /* ignore */ }
      return;
    }
    try { window.close(); } catch { /* ignore */ }
  },
  async screenShareSignal(params: ScreenShareSignalReq): Promise<void> {
    await api("/screen-share/signal", jsonPost("/screen-share/signal", params));
  },
  async screenShareEvents(nid: string, after: number, wait = 6, signal?: AbortSignal): Promise<ScreenShareEvent[]> {
    const path = "/screen-share/events?nid=" + encodeURIComponent(nid) + "&after=" + encodeURIComponent(String(after)) + "&wait=" + encodeURIComponent(String(wait));
    return api(path, { signal });
  },
  async enableHub(nid: string): Promise<void> {
    await api("/hub", jsonPost("/hub", { nid, enabled: true }));
  },

  async disableHub(nid: string): Promise<void> {
    await api("/hub", jsonPost("/hub", { nid, enabled: false }));
  },

  async setNATMapping(enabled: boolean): Promise<void> {
    await api("/nat", jsonPost("/nat", { enabled }));
  },

  async getServerIP(): Promise<string> {
    const r = await api("/server-ip");
    return (r && r.ip) || "";
  },

  async setServerIP(ip: string): Promise<void> {
    await api("/server-ip", jsonPost("/server-ip", { ip }));
  },

  async setDefaultServer(server: string): Promise<void> {
    await api("/default-server", jsonPost("/default-server", { server }));
  },

  async setLanguage(language: string): Promise<void> {
    await api("/language", jsonPost("/language", { language }));
  },

  async setRole(params: { nid: string; nodeId: string; role: string }): Promise<void> {
    await api("/role", jsonPost("/role", { nid: params.nid, nodeId: params.nodeId, role: params.role }));
  },

  async ingressRoutes(nid: string, includeDisabled = false): Promise<IngressRoute[]> {
    return api("/ingress?nid=" + encodeURIComponent(nid) + (includeDisabled ? "&all=1" : ""));
  },

  async createIngress(params: CreateIngressReq & { nid: string }): Promise<IngressRoute> {
    return api("/ingress", jsonPost("/ingress", params));
  },

  async updateIngress(params: { nid: string; routeId: string; targetKind?: "device" | "ip"; targetNodeId?: string; targetIp?: string; name?: string; enabled?: boolean; domain?: string; scheme?: string; port?: number; authMode?: string; authUser?: string; authPassword?: string; authPin?: string; allowIps?: string[]; allowMethods?: string[]; denyPaths?: string[]; allowedUsers?: string[]; allowedGroups?: string[] }): Promise<IngressRoute> {
    return api("/ingress", {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(params),
    });
  },

  async deleteIngress(params: { nid: string; routeId: string }): Promise<void> {
    await api("/ingress?nid=" + encodeURIComponent(params.nid) + "&routeId=" + encodeURIComponent(params.routeId), { method: "DELETE" });
  },

  async setIngressAllowed(params: { nid: string; nodeId: string; allow: boolean }): Promise<void> {
    await api("/ingress-allow", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ nid: params.nid, allow: params.allow }),
    });
  },

  async setRouteIngressAllowed(params: { nid: string; cidr: string; allow: boolean }): Promise<void> {
    await api("/route-ingress", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ nid: params.nid, cidr: params.cidr, allow: params.allow }),
    });
  },

  async setIngressMappingConsent(params: { nid: string; routeId: string; allow: boolean }): Promise<void> {
    await api("/ingress-consent", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ nid: params.nid, routeId: params.routeId, allow: params.allow }),
    });
  },

  async services(nid: string): Promise<NetworkService[]> {
    return api("/services?nid=" + encodeURIComponent(nid));
  },

  async setServices(params: { nid: string; services: NetworkService[] }): Promise<NetworkService[]> {
    return api("/services", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(params),
    });
  },

  async probeServices(params: { targets: ServiceProbeTarget[]; force?: boolean; signal?: AbortSignal }): Promise<ServiceProbeResp> {
    const { signal, ...body } = params;
    return api("/services/probe", { ...jsonPost("/services/probe", body), signal });
  },

  async openExternal(url: string): Promise<boolean> {
    const u = String(url || "").trim();
    if (!/^https?:\/\//i.test(u)) return false;
    if (isAndroidWebView()) {
      const bridge = (globalThis as any).SnetAndroid;
      if (!bridge || typeof bridge.openExternal !== "function") return false;
      try { return !!bridge.openExternal(u); } catch { return false; }
    }
    if (isWailsDesktop()) {
      try {
        const res = await fetch("/desktop/open-url", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ url: u }),
        });
        return res.ok;
      } catch {
        return false;
      }
    }
    try {
      const w = window.open(u, "_blank", "noopener,noreferrer");
      return w !== null;
    } catch {
      return false;
    }
  },

  async setRouteEnabled(params: { nid: string; cidr: string; enabled: boolean }): Promise<void> {
    await api("/route-enabled", jsonPost("/route-enabled", params));
  },

  async setRoutes(params: { nid: string; routes: RelayRoute[] }): Promise<void> {
    await api("/routes", jsonPost("/routes", { nid: params.nid, routes: params.routes }));
  },

  async setRelayOptions(params: { allowRelay: boolean; useRelay?: boolean }): Promise<void> {
    await api("/relay", jsonPost("/relay", { allowRelay: params.allowRelay, useRelay: params.useRelay ?? true }));
  },

  async setLANNAT(params: { nid: string; enabled: boolean }): Promise<void> {
    await api("/lan-nat", jsonPost("/lan-nat", params));
  },

  async renameDevice(name: string): Promise<void> {
    await api("/rename-device", jsonPost("/rename-device", { name }));
  },

  async renameNodeDevice(params: { nid: string; nodeId: string; name: string }): Promise<void> {
    await api("/rename-node-device", jsonPost("/rename-node-device", params));
  },

  async setNodeIP(params: { nid: string; nodeId: string; ip: string }): Promise<void> {
    await api("/set-node-ip", jsonPost("/set-node-ip", params));
  },

  async kick(params: { nid: string; nodeId: string }): Promise<void> {
    await api("/kick", jsonPost("/kick", { nid: params.nid, nodeId: params.nodeId }));
  },

  async approve(params: { nid: string; pendingId: string }): Promise<void> {
    await api("/approve", jsonPost("/approve", { nid: params.nid, pendingId: params.pendingId }));
  },

  async deny(params: { nid: string; pendingId: string }): Promise<void> {
    await api("/deny", jsonPost("/deny", { nid: params.nid, pendingId: params.pendingId }));
  },

  async cancelPending(pendingId: string): Promise<void> {
    await api("/cancel-pending", jsonPost("/cancel-pending", { pendingId }));
  },

  async inviteLink(nid: string): Promise<InviteLinkResp> {
    return api("/invite?nid=" + encodeURIComponent(nid));
  },

  async rotateInvite(nid: string): Promise<RotateInviteResp> {
    return api("/rotate-invite", jsonPost("/rotate-invite", { nid }));
  },

  async probe(nid: string, target: string): Promise<{ loss: number; avgRtt: number; sent?: number; received?: number; method?: string }> {
    return api("/probe", jsonPost("/probe", { nid, target }));
  },

  async poke(target: string): Promise<void> {
    await api("/poke", jsonPost("/poke", { target }));
  },

  async logs(): Promise<string> {
    const headers: Record<string, string> = {};
    if (authToken) headers["Authorization"] = "Bearer " + authToken;
    const res = await fetch(NS + "/logs", { headers });
    if (!res.ok) throw new Error(await res.text() || ("HTTP " + res.status));
    return res.text();
  },

  async saveLog(text: string): Promise<string> {
    if (isAndroidWebView()) {
      // Android WebView does not have a usable browser download directory.
      // Use the native MediaStore/document-save bridge and show its real path.
      const bridge = (globalThis as any).SnetAndroid;
      if (!bridge || typeof bridge.saveDiagnosticLog !== "function") {
        throw new Error("当前 Android 客户端不支持保存诊断日志");
      }
      const saved = bridge.saveDiagnosticLog(text);
      if (!saved) throw new Error("保存诊断日志失败");
      return typeof saved === "string" ? String(saved) : "下载/Snet/snet-diagnostic.log";
    }
    if (!isWailsDesktop()) {
      // Docker/browser web: hand the log to the browser as a file download.
      const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = "snet-diagnostic.log";
      a.click();
      URL.revokeObjectURL(url);
      return "浏览器下载目录（snet-diagnostic.log）";
    }
    const res = await fetch("/desktop/save-log", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text }),
    });
    const body = await res.text();
    if (!res.ok) throw new Error(body || ("保存日志失败: HTTP " + res.status));
    try {
      return String(JSON.parse(body)?.path || "");
    } catch {
      return "";
    }
  },

  async uploadDiagnostics(params: { nid?: string; reason?: string }): Promise<{ id: string; networkId?: string; server?: string; receivedAt?: number }> {
    return api("/diagnostics/upload", jsonPost("/diagnostics/upload", {
      nid: params.nid || "",
      reason: params.reason || "",
      platform: isAndroidWebView() ? "android" : "web",
      osVersion: typeof navigator !== "undefined" ? navigator.userAgent : "",
    }));
  },

  async ensureDaemon(): Promise<void> {
    if (!isWailsDesktop()) {
      throw new Error("Web 版无法管理后台服务，请手动启动 snetd");
    }
    const res = await fetch("/desktop/start", { method: "POST" });
    if (!res.ok) {
      const text = await res.text();
      throw new Error(text || ("启动服务失败: HTTP " + res.status));
    }
  },

  async daemonStatus(): Promise<DesktopDaemonStatus> {
    const res = await fetch("/desktop/status", { cache: "no-store" });
    if (!res.ok) throw new Error(await res.text() || ("HTTP " + res.status));
    return await res.json() as DesktopDaemonStatus;
  },

  async checkUpdate(platform?: string): Promise<UpdateCheckResp> {
    const q = platform ? ("?platform=" + encodeURIComponent(platform)) : "";
    return api("/check-update" + q);
  },

  async startDesktopUpgrade(params: { version: string; assetUrl?: string }): Promise<UpgradeProgress> {
    if (!isWailsDesktop()) {
      throw new Error("当前环境不支持桌面端自升级");
    }
    const res = await fetch("/desktop/upgrade", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(params),
    });
    if (!res.ok) {
      const text = await res.text();
      throw new Error(text || ("启动升级失败: HTTP " + res.status));
    }
    return await res.json() as UpgradeProgress;
  },

  async desktopUpgradeStatus(): Promise<UpgradeProgress> {
    const res = await fetch("/desktop/upgrade-status", { cache: "no-store" });
    if (!res.ok) throw new Error(await res.text() || ("HTTP " + res.status));
    return await res.json() as UpgradeProgress;
  },

  async startFirmwareUpgrade(params: { version?: string; assetUrl?: string; sha256?: string; sha256Url?: string }): Promise<UpgradeProgress> {
    return api("/upgrade/apply", jsonPost("/upgrade/apply", params));
  },

  async firmwareUpgradeStatus(): Promise<UpgradeProgress> {
    // Use a direct fetch: during the snetd restart the web session is gone and
    // a 401 must not send this page to the login screen while progress is
    // still being polled.
    const headers: Record<string, string> = {};
    if (authToken) headers["Authorization"] = "Bearer " + authToken;
    const res = await fetch(NS + "/upgrade/progress", { cache: "no-store", headers });
    if (res.status === 401) throw new Error("restarting");
    const text = await res.text();
    if (!res.ok) throw new Error(text || ("HTTP " + res.status));
    return JSON.parse(text) as UpgradeProgress;
  },

  async firmwareUpgradeResult(): Promise<UpgradeProgress> {
    const headers: Record<string, string> = {};
    if (authToken) headers["Authorization"] = "Bearer " + authToken;
    const res = await fetch(NS + "/upgrade/result", { cache: "no-store", headers });
    const text = await res.text();
    if (!res.ok) throw new Error(text || ("HTTP " + res.status));
    return JSON.parse(text) as UpgradeProgress;
  },

  async uploadFirmwareUpgrade(file: File, sha256: string): Promise<UpgradeProgress> {
    const fd = new FormData();
    fd.append("file", file);
    fd.append("sha256", sha256);
    const headers: Record<string, string> = {};
    if (authToken) headers["Authorization"] = "Bearer " + authToken;
    const res = await fetch(NS + "/upgrade/upload", { method: "POST", headers, body: fd });
    const text = await res.text();
    if (!res.ok) {
      if (res.status === 401) {
        authToken = null;
        localStorage.removeItem("snet_token");
        showPage("login-page");
      }
      let msg = "HTTP " + res.status;
      try { const j = JSON.parse(text); if (j.error) msg = j.error; } catch { if (text) msg = text; }
      throw new Error(msg);
    }
    return JSON.parse(text) as UpgradeProgress;
  },
};

// Android QR scanning is provided by MainActivity through a Promise bridge.
if (isAndroidWebView()) {
  backend.scanQR = () => new Promise<string>((resolve, reject) => {
    const bridge = (globalThis as any).SnetAndroid;
    if (!bridge || typeof bridge.startScan !== "function") {
      reject(new Error("当前环境不支持扫码"));
      return;
    }
    (globalThis as any).__snetScanResolve = resolve;
    (globalThis as any).__snetScanReject = reject;
    bridge.startScan();
  });
}

/* ── Bootstrap ────────────────────────────────────────────────── */
function startApp() {
  showPage("app");
  const android = isAndroidWebView();
  if (android) {
    document.documentElement.classList.add("wails-android");
  }
  if (isWailsDesktop() || android) {
    if (isWailsDesktop()) {
      document.documentElement.classList.add("wails-desktop");
      backend.hasDaemonControl = true;
    }
    // Desktop and Android are trusted local shells. Their native layer injects
    // the ctl-token; do not expose the browser login/logout flow.
    authToken = null;
    try {
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const key = localStorage.key(i);
        if (key && (key === "snet_token" || key.startsWith("snet."))) {
          localStorage.removeItem(key);
        }
      }
    } catch { /* localStorage may be unavailable in some webviews */ }
    const logout = document.getElementById("btn-logout");
    if (logout) logout.style.display = "none";
    document.querySelectorAll<HTMLElement>('[data-action="logout"]').forEach((el) => {
      el.style.display = "none";
    });
  }
  init(backend);
}

async function routeAfterAuth() {
  startApp();
}

document.addEventListener("DOMContentLoaded", () => {
  initI18n();
  // Login form
  const loginSubmit = document.getElementById("login-submit");
  if (loginSubmit) loginSubmit.addEventListener("click", async (event) => {
    event.preventDefault();
    const pw = (document.getElementById("login-password") as HTMLInputElement)?.value;
    const remember = (document.getElementById("login-remember") as HTMLInputElement)?.checked ?? true;
    const result = document.getElementById("login-result")!;
    if (!pw) { result.className = "msg"; result.textContent = "请输入密码"; return; }
    (loginSubmit as HTMLButtonElement).disabled = true;
    result.className = "msg"; result.textContent = "正在登录…";
    try {
      await doLogin(pw, remember);
      await routeAfterAuth();
    } catch (e) {
      result.className = "msg"; result.textContent = "登录失败: " + e;
      (loginSubmit as HTMLButtonElement).disabled = false;
    }
  });
  document.getElementById("login-password")?.addEventListener("keydown", (e) => { if (e.key === "Enter") loginSubmit?.click(); });

  // Setup form
  const setupSubmit = document.getElementById("setup-submit");
  if (setupSubmit) setupSubmit.addEventListener("click", async (event) => {
    event.preventDefault();
    const pw = (document.getElementById("setup-password") as HTMLInputElement)?.value;
    const pw2 = (document.getElementById("setup-password2") as HTMLInputElement)?.value;
    const result = document.getElementById("setup-result")!;
    if (!pw || pw.length < 8) { result.className = "msg"; result.textContent = "密码至少需要 8 个字符"; return; }
    if (pw !== pw2) { result.className = "msg"; result.textContent = "两次输入不一致"; return; }
    (setupSubmit as HTMLButtonElement).disabled = true;
    result.className = "msg"; result.textContent = "正在设置…";
    try {
      await doSetPassword("", pw);
      await doLogin(pw, true);
      writeLocalLegalAcceptance(isWailsDesktop() ? "desktop" : isAndroidWebView() ? "android" : "web");
      await routeAfterAuth();
    } catch (e) {
      result.className = "msg"; result.textContent = "设置失败: " + e;
      (setupSubmit as HTMLButtonElement).disabled = false;
    }
  });
  document.getElementById("setup-password2")?.addEventListener("keydown", (e) => { if (e.key === "Enter") setupSubmit?.click(); });

  // Password visibility toggles
  document.querySelectorAll(".toggle-pw").forEach((btn) => {
    btn.addEventListener("click", () => {
      const input = document.getElementById((btn as HTMLElement).dataset.target!);
      if (!input) return;
      const show = (input as HTMLInputElement).type === "password";
      (input as HTMLInputElement).type = show ? "text" : "password";
      btn.innerHTML = show
        ? '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" width="16" height="16"><path d="M17.94 17.94A10.07 10.07 0 0112 20c-7 0-11-8-11-8a18.45 18.45 0 015.06-5.94M9.9 4.24A9.12 9.12 0 0112 4c7 0 11 8 11 8a18.5 18.5 0 01-2.16 3.19m-6.72-1.07a3 3 0 11-4.24-4.24"/><line x1="1" y1="1" x2="23" y2="23"/></svg>'
        : '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" width="16" height="16"><path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"/><circle cx="12" cy="12" r="3"/></svg>';
    });
  });

  // Logout (listen for shared UI event)
  window.addEventListener("snet-logout", async () => {
    await doLogout();
    showPage("login-page");
  });
  document.getElementById("btn-logout")?.addEventListener("click", async () => {
    await doLogout();
    showPage("login-page");
  });

  // Initial auth check. Wails desktop and the Android WebView are trusted
  // local shells and must not show the browser setup/login pages.
  if (isWailsDesktop() || isAndroidWebView()) {
    startApp();
    return;
  }
  (async () => {
    const authState = await checkAuth();
    if (authState === "no_password") {
      showPage("");
      // A fresh daemon must drive first-run state. Stale browser preferences
      // from an earlier test deployment must not skip the agreement or password step.
      const freshStatus = await backend.status().catch(() => null);
      const skipLegal = freshStatus?.legalAcceptedVersion === LEGAL_VERSION;
      if (!skipLegal) clearLocalLegalAcceptance();
      showFirstRunGate(async (password) => {
        await doSetPassword("", password);
        await doLogin(password, true);
        writeLocalLegalAcceptance(isWailsDesktop() ? "desktop" : isAndroidWebView() ? "android" : "web");
        await routeAfterAuth();
      }, skipLegal);
      return;
    }
    if (authState === "needs_login") { showPage("login-page"); return; }
    await routeAfterAuth();
  })();
});
