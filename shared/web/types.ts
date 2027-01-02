/* ── Shared types for SNET client UI ────────────────────────────── */

export type PeerStats = { RxBytes?: number; TxBytes?: number; LastHandshakeSec?: number };
export type PeerDirect = {
  path?: string;
  kind?: string;
  addr?: string;
  lan?: string;
  ipv6?: string;
  public?: string;
  lastRecvSec?: number;
  probeReady?: boolean;
  confirmed?: boolean;
  lastDataSec?: number;
};
export type RelayPath = {
  mode?: string;
  relay?: string;
  ready?: boolean;
  natType?: string;
  publicIP?: string;
  localSubnets?: string[];
  directReady?: number;
  directPeers?: number;
  relayReady?: number;
  relayCandidates?: number;
  peerDirect?: Record<string, PeerDirect>;
};
export type NetworkPlan = {
  id: string;
  name: string;
  description?: string;
  maxRoutes: number;
  maxDevices: number;
  maxIngress: number;
  relayQuotaBytes: number;
  maxNetworksPerDevice?: number;
  /** Whether the official relay Hub may be used as a delegated route target. */
  allowHubRoute?: boolean;
  isDefault?: boolean;
  enabled?: boolean;
};

export type PlanUsage = {
  routes: number;
  devices: number;
  ingress: number;
  relayBytes: number;
  periodStart: number;
};

export type NetInfo = {
  networkId: string;
  name?: string;
  ip?: string;
  subnet?: string;
  port?: number;
  active?: boolean;
  owner?: boolean;
  error?: string;
  state?: string;
  interface?: string;
  peerStats?: Record<string, PeerStats>;
  /** CIDRs advertised by peers and routed through this network. */
  peerSubnets?: string[];
  joinedAt?: string;
  description?: string;
  tags?: string[];
  visibility?: string;
  role?: string;
  serverState?: string;
  /** Coordination server bound to this network. */
  snetServUrl?: string;
  /** Stable identity of the coordination server. */
  snetServId?: string;
  /** Effective network plan for display; limits/usage are fetched on click. */
  planId?: string;
  planName?: string;
  planExpiresAt?: number;
  dnsDomain?: string;
  dnsIp?: string;
  /** Runtime Hub DNS probe result for configured .snet zones. */
  dnsReachable?: boolean;
  dnsError?: string;
  dnsCheckedAt?: number;
  dnsProbePending?: boolean;
  /** Local LAN NAT is enabled for this network. */
  lanNat?: boolean;
  lanNatError?: string;
  lanNatRoutes?: string[];
  relayPath?: RelayPath;
  hubNodeId?: string;
  useHubNode?: boolean;
};
export type InviteInfo = { networkId: string; name?: string; server: string };
export type PendingJoin = {
  pendingId: string;
  networkId: string;
  createdAt?: string;
  status?: string;
  error?: string;
};
export type NatMappingInfo = {
  port: number;
  externalIp: string;
  externalPort: number;
  via: string;
  lease?: number;
};
export type NatErrorInfo = { port: number; error: string; lastTry?: string };
export type NatStatus = { enabled: boolean; mappings: NatMappingInfo[]; errors: NatErrorInfo[] };

/** A delegated relay route: the owner assigns a CIDR to a node that acts as
 *  the gateway for it. "pending" until the target node confirms. */
export type RelayRoute = {
  targetNodeId: string;
  cidr: string;
  /** Normalized hostname for a domain/URL target route. */
  domain?: string;
  /** Route the domain itself and all subdomains (target resolves on demand). */
  includeSubdomains?: boolean;
  resolvedIpv4?: string[];
  resolvedIpv6?: string[];
  ipv4Status?: "pending" | "active" | "error" | "unavailable";
  ipv6Status?: "pending" | "active" | "error" | "unavailable";
  lastResolvedAt?: number;
  lastError?: string;
  status?: "pending" | "active" | "error";
  /** Gateway-granted permission for public ingress to hosts in this CIDR. */
  allowIngress?: boolean;
  /** Client-local preference; missing means enabled. */
  enabled?: boolean;
  /** Why an active route is not installed on this client. */
  /** Deprecated: "local-conflict-forced" is accepted from older daemons. */
  localState?: "self" | "local-conflict" | "local-conflict-forced";
  /** User-facing explanation for localState. */
  localReason?: string;
};

export type DaemonStatus = {
  deviceId?: string;
  deviceName?: string;
  /** User-configured coordination server for new networks (empty when unset) */
  defaultServer?: string;
  /** Shared UI language preference: auto, zh-CN, zh-TW or en */
  language?: string;
  /** Version of the user/privacy agreement accepted on this device. */
  legalAcceptedVersion?: string;
  /** Unix seconds when the agreement was accepted. */
  legalAcceptedAt?: number;
  /** Platform that recorded the acceptance (web/desktop/android). */
  legalAcceptedPlatform?: string;
  /** Whether a local web/control password hash has been configured. */
  webPasswordSet?: boolean;
  wgPort?: number;
  rxSpeed?: number;
  txSpeed?: number;
  version?: string;
  platform?: string;
  target?: string;
  updateKind?: string;
  upgradeSupported?: boolean;
  starting?: boolean;
  lanNatSupported?: boolean;
  lanNatPending?: boolean;
  networks?: NetInfo[];
  pendingJoins?: PendingJoin[];
  natMapping?: NatStatus;
  /** Whether this device may act as a relay gateway for the network. */
  allowRelay?: boolean;
  /** Whether the current platform supports the delegated relay gateway. */
  relayGatewaySupported?: boolean;
  /** Whether this host can act as a target-route egress gateway. */
  routeEgressSupported?: boolean;
  /** Whether this device honours the network's delegated relay routes. */
  useRelay?: boolean;
  /** Why the local relay gateway setup failed (empty when healthy). */
  relayError?: string;
  /** One-shot message when a joined network was removed server-side. */
  notice?: { seq?: number; text?: string };
};
export type AuditEvent = {
  time: number;
  action: string;
  networkId?: string;
  networkName?: string;
  nodeId?: string;
  deviceId?: string;
  deviceName?: string;
  actor?: string;
  actorType?: string;
  actorRole?: string;
  remoteIp?: string;
  result?: string;
  detail?: string;
  requestId?: string;
};

export type NetInfoDetail = {
  id?: string;
  networkId?: string;
  name?: string;
  subnet?: string;
  approvalRequired?: boolean;
  pendingCount?: number;
  nodeCount?: number;
  pairingCode?: string;
  description?: string;
  tags?: string[];
  visibility?: string;
  snetServUrl?: string;
  snetServId?: string;
  dnsLabel?: string;
  dnsEnabled?: boolean;
  dnsDomain?: string;
  dnsIp?: string;
  planId?: string;
  planName?: string;
  planExpiresAt?: number;
  plan?: NetworkPlan;
  usage?: PlanUsage;
  hubNodeId?: string;
  useHubNode?: boolean;
  routes?: RelayRoute[];
  pending?: Array<{ id: string; publicKey: string; deviceId?: string; createdAt?: string; deviceName?: string }>;
  nodes?: Array<{ id: string; ip: string; deviceId?: string; deviceName?: string; dnsName?: string; online?: boolean; role?: string; publicKey?: string; allowRelay?: boolean; relayError?: string; allowIngress?: boolean; isHub?: boolean }>;
};
export type IngressRoute = {
  id: string;
  networkId: string;
  targetNodeId: string;
  targetDeviceId?: string;
  targetIp?: string;
  targetGatewayNodeId?: string;
  targetRouteCidr?: string;
  /** Effective per-mapping public ingress consent. */
  allowIngress?: boolean;
  name?: string;
  domain: string;
  scheme: string;
  port: number;
  enabled: boolean;
  status?: string;
  lastError?: string;
  authMode?: string;
  authUser?: string;
  allowIps?: string[];
  allowMethods?: string[];
  denyPaths?: string[];
  allowedUsers?: string[];
  allowedGroups?: string[];
  createdAt?: number;
  updatedAt?: number;
};
export type CreateIngressReq = { targetKind?: "device" | "ip"; targetNodeId?: string; targetIp?: string; name?: string; domain: string; scheme?: string; port: number; authMode?: string; authUser?: string; authPassword?: string; authPin?: string; allowIps?: string[]; allowMethods?: string[]; denyPaths?: string[]; allowedUsers?: string[]; allowedGroups?: string[] };
export type IngressAuthPatch = { authMode?: string; authUser?: string; authPassword?: string; authPin?: string; allowIps?: string[] };
export type ACLGroup = { id: string; networkId: string; name: string; description?: string; createdAt?: number; updatedAt?: number };
export type ACLPolicy = { id: string; networkId: string; name: string; enabled: boolean; action: string; sourceGroupIds: string[]; destinationGroupIds: string[]; createdAt?: number; updatedAt?: number };
export type ACLState = { mode: string; version?: number; groups: ACLGroup[]; policies: ACLPolicy[] };
export type NetworkService = { name: string; label: string; targetIp: string; targetNodeId?: string; port?: number; scheme?: "http" | "https"; domain?: string };
export type ServiceProbeTarget = { ip: string; port: number };
export type ServiceProbeResult = { ip: string; port: number; ok: boolean; code?: string; error?: string };
export type ServiceProbeResp = { results?: ServiceProbeResult[] };
export type IngressEdgeRoute = { id: string; domain: string; upstream: string; scheme: string; port: number };

export type NetNode = { id: string; ip: string; publicKey?: string; deviceId?: string; deviceName?: string; platform?: string; capabilities?: string[]; dnsName?: string; online?: boolean; role?: string; natType?: string; allowRelay?: boolean; relayError?: string; endpoint?: string; endpointV6?: string; publicIPv4?: string; publicIPv6?: string; isHub?: boolean; allowIngress?: boolean };
export type GatewayInfo = { id: string; name: string; canBeGateway: boolean; reason?: string; joined: boolean; online?: boolean; isHub?: boolean };
export type WireGuardExport = { nodeId: string; networkId: string; gatewayNodeId?: string; gatewayName?: string; config: string; createdAt: string };
export type WireGuardConfigResp = { nodeId: string; config: string };
export type PeersResp = {
  peers?: NetNode[];
  self?: NetNode;
  subnet?: string;
  approvalRequired?: boolean;
  routes?: RelayRoute[];
  dnsDomain?: string;
  dnsIp?: string;
  dnsError?: string;
  screenShare?: ScreenShareInfo;
};

export type ICEServer = { urls: string | string[]; username?: string; credential?: string };
export type ScreenShareViewer = { nodeId: string; deviceName?: string; joinedAt: number };
export type ScreenShareInfo = {
  id: string;
  networkId: string;
  sharerNodeId: string;
  sharerName?: string;
  startedAt: number;
  viewerCount: number;
  maxViewers: number;
  requireApproval?: boolean;
  viewers?: ScreenShareViewer[];
  pendingViewers?: ScreenShareViewer[];
};
export type ScreenShareStateResp = { disabled?: boolean; share?: ScreenShareInfo };
export type ScreenShareStartResp = { session: ScreenShareInfo; iceServers?: ICEServer[]; iceTtl?: number };
export type ScreenShareJoinResp = { status?: string; session: ScreenShareInfo; iceServers?: ICEServer[]; iceTtl?: number };
export type ScreenShareICEResp = { iceServers?: ICEServer[]; iceTtl?: number };
export type ScreenShareEvent = {
  seq: number;
  kind: string;
  viewerId?: string;
  deviceName?: string;
  signalKind?: string;
  payload?: string;
  reason?: string;
};
export type ScreenShareSignalReq = { nid: string; to?: string; kind: string; payload: string };
export type ScreenShareRequest = {
  id: string;
  networkId: string;
  targetNodeId: string;
  targetName?: string;
  requesterNodeId: string;
  requesterName?: string;
  createdAt: number;
  expiresAt: number;
  status: string;
  reason?: string;
};
export type ScreenShareRequestsResp = { incoming?: ScreenShareRequest[]; outgoing?: ScreenShareRequest[] };
export type FileTransferFile = { name: string; size: number; mime?: string; sha256?: string };
export type FileTransfer = {
  id: string;
  networkId: string;
  sessionId?: string;
  protocolVersion?: number;
  senderNodeId: string;
  senderName?: string;
  receiverNodeId: string;
  receiverName?: string;
  files: FileTransferFile[];
  totalBytes: number;
  status: string;
  reason?: string;
  createdAt: number;
  updatedAt: number;
  expiresAt: number;
  port?: number;
  token?: string;
  bytesDone?: number;
  currentFile?: string;
  localPaths?: string[];
  saveDir?: string;
  error?: string;
  retrying?: boolean;
  retryCount?: number;
  retryInMs?: number;
  resumeOffset?: number;
  resumedFrom?: number;
  retryable?: boolean;
  /** UI-only progress estimates derived while polling. */
  speedBps?: number;
  etaSeconds?: number;
};
export type FileTransferListResp = { incoming?: FileTransfer[]; outgoing?: FileTransfer[] };
export type FileTransferStateResp = { transfer?: FileTransfer };
export type FileTransferConfig = { dir: string; custom?: boolean; defaultDir?: string; canOpenDir?: boolean; maxFileBytes?: number; maxTotalBytes?: number; minFreeBytes?: number };

/** Remote SSH / AI terminal types. */
export type SSHRemoteConfig = {
  enabled: boolean;
  localPort: number;
  gatewayPort: number;
  running?: boolean;
  activePort?: number;
  error?: string;
  errorHint?: string;
  errorCommand?: string;
};
export type SSHAIConfig = {
  baseUrl: string;
  model: string;
  apiKey: string;
  approvalMode: "smart" | "always" | "auto";
  configured?: boolean;
  hasApiKey?: boolean;
  preserveApiKey?: boolean;
  clearApiKey?: boolean;
};
export type SSHConfigState = { remote: SSHRemoteConfig; ai: SSHAIConfig };
export type SSHProfileInfo = {
  username?: string;
  authType?: string;
  hasPassword?: boolean;
  hasKey?: boolean;
  hasPassphrase?: boolean;
  hasHostKey?: boolean;
  hostKey?: string;
};
export type SSHSessionReq = {
  nid: string;
  nodeId: string;
  nodeName?: string;
  host: string;
  port?: number;
  platform?: string;
  username?: string;
  password?: string;
  privateKey?: string;
  passphrase?: string;
  authType?: string;
  cols?: number;
  rows?: number;
  saveProfile?: boolean;
  clearProfile?: boolean;
  local?: boolean;
};
export type SelfFileEntry = { name: string; isDir: boolean; size: number; modTime: number };
export type SSHFileEntry = {
  name: string;
  path: string;
  isDir: boolean;
  isSymlink: boolean;
  size: number;
  modTime: number;
};
export type SSHFileList = {
  path: string;
  parent: string;
  home: string;
  entries: SSHFileEntry[];
};
export type SelfFileList = { root: string; path: string; entries: SelfFileEntry[] };
export type SSHSessionResp = {
  sessionId?: string;
  status: "connected" | "host_key_required" | "closed";
  fingerprint?: string;
  host?: string;
  port?: number;
};
export type SSHEvent = {
  seq: number;
  type: string;
  data?: string;
  dataB64?: string;
};

export type CreateResp = { networkId: string; ip: string; pairingCode: string; link: string };

/** Public network-creation policy fetched before showing the create form. */
export type NetworkCreationPolicy = {
  mode: "open" | "code" | "disabled";
  codeRequired: boolean;
  codeSet?: boolean;
  updatedAt?: number;
  /** True when a verified code is remembered locally for this policy version. */
  savedCode?: boolean;
};  
export type JoinResp = { ip?: string; networkId?: string; status?: string; pendingId?: string };
/** The current invite link of a network. The pairing code behind it is never
 *  exposed: the link is the only thing a member needs to join. */
export type InviteLinkResp = { networkId: string; name?: string; link: string };
/** The result of rotating the invite link: the previous link is dead, the
 *  returned one replaces it. */
export type RotateInviteResp = { networkId: string; name?: string; pairingCode?: string; link: string };
export type ShareMeta = { description?: string; tags?: string[]; visibility?: string };
/** Desktop daemon supervisor state (Windows Wails only). */
export type DesktopDaemonStatus = { running: boolean; starting: boolean; error?: string };

export type UpdateCheckResp = {
  currentVersion?: string;
  latestVersion: string;
  hasUpdate: boolean;
  upgradeSupported?: boolean;
  platform?: string;
  releaseUrl: string;
  publishedAt?: string;
  releaseNotes?: string;
  assetName?: string;
  assetUrl?: string;
  assetUrls?: string[];
  sha256?: string;
  sha256Url?: string;
  assets?: Record<string, string>;
};

export type UpgradeProgress = {
  state: "idle" | "downloading" | "verifying" | "installing" | "restarting" | "ready" | "success" | "error";
  version?: string;
  message?: string;
  downloaded: number;
  total: number;
  percent: number;
  error?: string;
};


export type NotificationSettings = {
  enabled: boolean;
  fileTransfer: boolean;
  screenShare: boolean;
  networkApproval: boolean;
  results: boolean;
  onlyWhenAway: boolean;
  sound: boolean;
};
export type NotificationItem = {
  id: string;
  kind: string;
  state: "pending" | "result" | "resolved";
  nid: string;
  networkName?: string;
  peerId?: string;
  peerName?: string;
  requestId?: string;
  transferId?: string;
  fileCount?: number;
  totalBytes?: number;
  fileNames?: string[];
  outcome?: string;
  reason?: string;
  createdAt?: number;
  expiresAt?: number;
  title: string;
  body: string;
  actions?: string[];
};
export type NotificationEvent = { seq: number; type: "added" | "resolved"; item: NotificationItem };
export type NotificationSnapshot = {
  seq: number;
  active: NotificationItem[];
  recent: NotificationItem[];
  settings: NotificationSettings;
};

/* ── Backend interface: platform adapters implement this ──────── */
export interface Backend {
  /** Get daemon status (returns null on failure) */
  status(): Promise<DaemonStatus | null>;
  /** Actionable request/result notifications across networks */
  notificationRequests?(): Promise<NotificationSnapshot>;
  notificationEvents?(after: number, wait?: number, signal?: AbortSignal): Promise<NotificationEvent[]>;
  notificationAction?(params: { id: string; action: string }): Promise<void>;
  notificationSettings?(): Promise<NotificationSettings>;
  setNotificationSettings?(patch: Partial<NotificationSettings>): Promise<NotificationSettings>;
  notificationTest?(): Promise<void>;
  /** Record acceptance of the user/privacy agreement in the local daemon. */
  acceptLegal?(version: string, platform: string): Promise<void>;
  /** Public ingress routes for a network (owner only) */
  ingressRoutes?(nid: string, includeDisabled?: boolean): Promise<IngressRoute[]>;
  /** Create a public ingress route (owner only) */
  createIngress?(params: CreateIngressReq & { nid: string }): Promise<IngressRoute>;
  /** Update/delete a public ingress route (owner only) */
  updateIngress?(params: { nid: string; routeId: string; targetKind?: "device" | "ip"; targetNodeId?: string; targetIp?: string; name?: string; enabled?: boolean; domain?: string; scheme?: string; port?: number; authMode?: string; authUser?: string; authPassword?: string; authPin?: string; allowIps?: string[]; allowMethods?: string[]; denyPaths?: string[]; allowedUsers?: string[]; allowedGroups?: string[] }): Promise<IngressRoute>;
  deleteIngress?(params: { nid: string; routeId: string }): Promise<void>;
  /** Permit/deny public ingress for this device (device only) */
  setIngressAllowed?(params: { nid: string; nodeId: string; allow: boolean }): Promise<void>;
  /** Permit/deny public ingress for hosts inside a CIDR route (gateway only) */
  setRouteIngressAllowed?(params: { nid: string; cidr: string; allow: boolean }): Promise<void>;
  /** Permit/deny one specific public ingress mapping (target device or gateway only) */
  setIngressMappingConsent?(params: { nid: string; routeId: string; allow: boolean }): Promise<void>;
  /** Quick-access services for a network (all members) */
  services?(nid: string): Promise<NetworkService[]>;
  /** Replace quick-access services (owner only) */
  setServices?(params: { nid: string; services: NetworkService[] }): Promise<NetworkService[]>;
  /** Probe quick-service TCP targets over the local tunnel */
  probeServices?(params: { targets: ServiceProbeTarget[]; force?: boolean; signal?: AbortSignal }): Promise<ServiceProbeResp>;
  /** Open a URL in the system browser; resolves false when unsupported/blocked */
  openExternal?(url: string): Promise<boolean>;

  /** Create a network */
  create(params: { server: string; port: number; name: string; subnet: string; approvalRequired: boolean; createCode?: string; description?: string; tags?: string[]; visibility?: string; dnsLabel?: string; dnsEnabled?: boolean }): Promise<CreateResp>;
  /** Fetch the target server's public network-creation policy. */
  createPolicy(params: { server: string }): Promise<NetworkCreationPolicy>;
  /** Validate a creation code without creating a network. */
  verifyCreateCode(params: { server: string; code: string }): Promise<void>;
  /** Inspect an invite without joining: decrypts the bound SnetServ. */
  inspectInvite(link: string): Promise<InviteInfo>;
  /** Join a network */
  join(params: { port: number; link: string }): Promise<JoinResp>;
  /** Rejoin (connect) a network */
  rejoin(nid: string): Promise<void>;
  /** Leave (disconnect) a network */
  leave(nid: string): Promise<void>;
  /** Remove network config from device */
  remove(nid: string): Promise<void>;
  /** Delete network from server (owner only) */
  deleteNet(nid: string): Promise<void>;
  /** Get network info (owner detail) */
  netinfo(nid: string, fresh?: boolean): Promise<NetInfoDetail>;
  /** Group ACL state and management (owner/admin only). */
  acl?(nid: string): Promise<ACLState>;
  setACLMode?(params: { nid: string; mode: string }): Promise<void>;
  createACLGroup?(params: { nid: string; name: string; description?: string }): Promise<ACLGroup>;
  updateACLGroup?(params: { nid: string; groupId: string; name?: string; description?: string }): Promise<ACLGroup>;
  deleteACLGroup?(params: { nid: string; groupId: string }): Promise<void>;
  setACLGroupMembers?(params: { nid: string; groupId: string; nodeIds: string[] }): Promise<void>;
  setNodeGroups?(params: { nid: string; nodeId: string; groupIds: string[] }): Promise<void>;
  createACLPolicy?(params: { nid: string; name: string; action: string; sourceGroupIds: string[]; destinationGroupIds: string[]; enabled?: boolean }): Promise<ACLPolicy>;
  deleteACLPolicy?(params: { nid: string; policyId: string }): Promise<void>;
  updateACLPolicy?(params: { nid: string; policyId: string; enabled?: boolean; name?: string; action?: string; sourceGroupIds?: string[]; destinationGroupIds?: string[] }): Promise<ACLPolicy>;
  /** Fetch the network audit log (owner/admin only). */
  audit?(nid: string, params?: { limit?: number; before?: number; action?: string; actor?: string; result?: string }): Promise<AuditEvent[]>;
  /** Export the network audit log as CSV or JSONL (owner/admin only). */
  auditExport?(nid: string, format: "csv" | "jsonl", params?: { before?: number; action?: string; actor?: string; result?: string }): Promise<string>;
  /** Get peers for a network */
  peers(nid: string, fresh?: boolean): Promise<PeersResp>;
  /** List WireGuard gateway candidates (owner only) */
  gateways(nid: string): Promise<GatewayInfo[]>;
  /** Export a standard WireGuard config through a gateway (owner only) */
  wireguardConfig(nid: string, gatewayNodeID: string): Promise<WireGuardConfigResp>;
  /** Locally saved WireGuard exports for a network */
  wireguardExports(nid: string): Promise<WireGuardExport[]>;
  /** Update network settings (owner only) */
  updateSettings(params: { nid: string; name: string; subnet: string; approvalRequired: boolean | null; dnsLabel?: string; dnsEnabled?: boolean | null }): Promise<void>;
  /** Peer-to-peer file transfer over the WireGuard tunnel. */
  fileTransfers?(nid: string): Promise<FileTransferListResp>;
  fileTransferGet?(nid: string, id: string): Promise<FileTransferStateResp>;
  stageFileTransferFiles?(files: File[]): Promise<{ paths: string[] }>;
  offerFileTransfer?(params: { nid: string; targetNodeId: string; paths: string[]; sessionId?: string }): Promise<FileTransfer>;
  acceptFileTransfer?(params: { nid: string; transferId: string }): Promise<FileTransfer>;
  declineFileTransfer?(params: { nid: string; transferId: string }): Promise<void>;
  cancelFileTransfer?(params: { nid: string; transferId: string }): Promise<void>;
  deleteFileTransfer?(params: { nid: string; transferId: string }): Promise<void>;
  clearFileTransfers?(params: { nid: string }): Promise<{ cleared?: number }>;
  sendFileTransfer?(params: { nid: string; transferId: string }): Promise<FileTransfer>;
  retryFileTransfer?(params: { nid: string; transferId: string }): Promise<FileTransfer>;
  fileTransferSessionHeartbeat?(params: { nid: string; transferId: string }): Promise<void>;
  fileTransferSessionClose?(params: { nid: string; transferId: string }): Promise<void>;
  fileTransferConfig?(): Promise<FileTransferConfig>;
  setFileTransferConfig?(dir: string): Promise<FileTransferConfig>;
  openFileTransferDir?(params: { nid: string; transferId: string }): Promise<void>;
  pickFileTransferPaths?(): Promise<string[] | null>;
  pickFileTransferDir?(): Promise<string | null>;
  /** Remote SSH gateway configuration and AI assistant (SSH window). */
  sshConfig?(): Promise<SSHConfigState>;
  setRemoteSSHConfig?(params: { enabled: boolean; localPort: number; gatewayPort: number }): Promise<SSHConfigState>;
  setSSHAIConfig?(cfg: SSHAIConfig): Promise<SSHConfigState>;
  sshProfile?(nid: string, nodeId: string): Promise<SSHProfileInfo>;
  trustSSHHostKey?(params: { nid: string; nodeId: string; fingerprint: string }): Promise<void>;
  clearSSHProfile?(params: { nid: string; nodeId: string }): Promise<void>;
  clearSSHHostKey?(params: { nid: string; nodeId: string }): Promise<void>;
  sshSFTPList?(params: { sessionId: string; path?: string }): Promise<SSHFileList>;
  sshSFTPMkdir?(params: { sessionId: string; path: string; name: string }): Promise<void>;
  sshSFTPRename?(params: { sessionId: string; path: string; name: string }): Promise<void>;
  sshSFTPDelete?(params: { sessionId: string; path: string; recursive?: boolean }): Promise<void>;
  sshSFTPUpload?(params: {
    sessionId: string;
    dir: string;
    name: string;
    file: File;
    overwrite?: boolean;
    onProgress?: (loaded: number, total: number) => void;
  }): Promise<void>;
  sshSFTPDownload?(params: { sessionId: string; path: string }): Promise<Blob>;
  openSSHSession?(params: SSHSessionReq): Promise<SSHSessionResp>;
  reconnectSSHSession?(params: { sessionId: string }): Promise<void>;
  sshEvents?(sessionId: string, after: number, wait?: number, signal?: AbortSignal): Promise<SSHEvent[]>;
  sshInput?(params: { sessionId: string; data: string }): Promise<void>;
  sshResize?(params: { sessionId: string; cols: number; rows: number }): Promise<void>;
  closeSSHSession?(params: { sessionId: string }): Promise<void>;
  sendSSHAIMessage?(params: { sessionId: string; text: string }): Promise<void>;
  resolveSSHAIDecision?(params: { sessionId: string; requestId: string; decision: string; command?: string; answer?: string }): Promise<void>;
  cancelSSHAI?(params: { sessionId: string }): Promise<void>;
  clearSSHAI?(params: { sessionId: string }): Promise<void>;
  rerunSSHAICommand?(params: { sessionId: string; command: string; purpose?: string; timeoutSec?: number }): Promise<void>;
  openSshWindow?(params: { nid: string; nodeId: string; name?: string }): Promise<void>;
  /** Shared-directory file manager for the local device. */
  selfFilesList?(path: string): Promise<SelfFileList>;
  selfFilesUpload?(path: string, files: File[]): Promise<{ path: string; uploaded: string[] }>;
  selfFilesDownload?(path: string): Promise<Blob>;
  selfFilesMkdir?(path: string, name: string): Promise<void>;
  selfFilesRename?(path: string, name: string): Promise<void>;
  selfFilesDelete?(path: string): Promise<void>;
  /** Android screen sharing (ephemeral WebRTC mesh, max 4 viewers). */
  screenShareState?(nid: string): Promise<ScreenShareStateResp>;
  screenShareStart?(nid: string, requireApproval?: boolean): Promise<ScreenShareStartResp>;
  screenShareStop?(nid: string): Promise<void>;
  screenShareHeartbeat?(nid: string): Promise<void>;
  screenShareICE?(nid: string): Promise<ScreenShareICEResp>;
  screenShareJoin?(nid: string): Promise<ScreenShareJoinResp>;
  screenShareLeave?(params: { nid: string; nodeId?: string }): Promise<void>;
  screenShareRequests?(nid: string): Promise<ScreenShareRequestsResp>;
  createScreenShareRequest?(params: { nid: string; targetNodeId: string }): Promise<ScreenShareRequest>;
  approveScreenShareRequest?(params: { nid: string; requestId: string }): Promise<ScreenShareStartResp>;
  denyScreenShareRequest?(params: { nid: string; requestId: string }): Promise<void>;
  cancelScreenShareRequest?(params: { nid: string; requestId: string }): Promise<void>;
  screenShareApproveViewer?(params: { nid: string; nodeId: string }): Promise<void>;
  screenShareDenyViewer?(params: { nid: string; nodeId: string }): Promise<void>;
  openScreenShareViewer?(params: { nid: string; nodeId: string }): Promise<void>;
  closeScreenShareViewer?(): Promise<void>;
  screenShareSignal?(params: ScreenShareSignalReq): Promise<void>;
  screenShareEvents?(nid: string, after: number, wait?: number, signal?: AbortSignal): Promise<ScreenShareEvent[]>;
  /** Enable or disable automatic inbound NAT mapping for this device */
  setNATMapping(enabled: boolean): Promise<void>;
  /** Pin the official server's dial IP (empty clears); optional per backend */
  getServerIP?(): Promise<string>;
  setServerIP?(ip: string): Promise<void>;
  /** Set the default coordination server for new networks (empty clears) */
  setDefaultServer?(server: string): Promise<void>;
  /** Persist the UI language preference for native shells */
  setLanguage?(language: string): Promise<void>;
  /** Set a peer node's role (owner only) */
  setRole?(params: { nid: string; nodeId: string; role: string }): Promise<void>;
  /** Set whether this device acts as a relay gateway. */
  setRelayOptions(params: { allowRelay: boolean; useRelay?: boolean }): Promise<void>;
  /** Enable/disable local LAN NAT for one network. */
  setLANNAT?(params: { nid: string; enabled: boolean }): Promise<void>;
  /** Enable or disable one delegated CIDR on this device. */
  setRouteEnabled(params: { nid: string; cidr: string; enabled: boolean }): Promise<void>;
  /** Rename this device on every joined network. */
  renameDevice(name: string): Promise<void>;
  /** Rename another device in a network (owner only). */
  renameNodeDevice(params: { nid: string; nodeId: string; name: string }): Promise<void>;
  /** Change another device's virtual IP (owner only). */
  setNodeIP(params: { nid: string; nodeId: string; ip: string }): Promise<void>;
  /** Replace the network's delegated relay routes (owner only) */
  setRoutes(params: { nid: string; routes: RelayRoute[] }): Promise<void>;
  /** Kick a node from a network */
  kick(params: { nid: string; nodeId: string }): Promise<void>;
  /** Approve a pending join request */
  approve(params: { nid: string; pendingId: string }): Promise<void>;
  /** Deny a pending join request */
  deny(params: { nid: string; pendingId: string }): Promise<void>;
  /** Cancel a pending join request */
  cancelPending(pendingId: string): Promise<void>;
  /** Get the current invite link of a network (owner only) */
  inviteLink(nid: string): Promise<InviteLinkResp>;
  /** Rotate the invite link of a network (owner only); old links stop working */
  rotateInvite(nid: string): Promise<RotateInviteResp>;
  /** Detect local subnets */
  /** Test a peer over the tunnel and return loss percentage and average RTT */
  probe(nid: string, target: string): Promise<{ loss: number; avgRtt: number; sent?: number; received?: number; method?: string }>;
  /** Send a short UDP probe through the tunnel to wake a peer */
  poke(target: string): Promise<void>;
  /** Fetch recent daemon diagnostic logs */
  logs(): Promise<string>;
  /** Save diagnostic logs to the local filesystem and return the path */
  saveLog?(text: string): Promise<string>;
  /** Upload diagnostic logs to the current coordination server */
  uploadDiagnostics?(params: { nid?: string; reason?: string }): Promise<{ id: string; networkId?: string; server?: string; receivedAt?: number }>;
  /** Ensure daemon is running (Desktop only, Web returns error) */
  ensureDaemon(): Promise<void>;
  /** Desktop supervisor state (Windows Wails only) */
  daemonStatus?(): Promise<DesktopDaemonStatus>;
  /** Check for client updates via the local daemon */
  checkUpdate?(platform?: string): Promise<UpdateCheckResp>;
  /** Start desktop one-click self-upgrade (macOS / Windows Wails) */
  startDesktopUpgrade?(params: { version: string; assetUrl?: string; assetUrls?: string[]; sha256?: string }): Promise<UpgradeProgress>;
  /** Poll desktop self-upgrade progress (macOS / Windows Wails) */
  desktopUpgradeStatus?(): Promise<UpgradeProgress>;
  /** Start a firmware (OpenWrt hardware) overlay upgrade */
  startFirmwareUpgrade?(params: { version?: string; assetUrl?: string; sha256?: string; sha256Url?: string }): Promise<UpgradeProgress>;
  /** Poll firmware upgrade progress */
  firmwareUpgradeStatus?(): Promise<UpgradeProgress>;
  /** Read the persisted firmware upgrade result (available after restart) */
  firmwareUpgradeResult?(): Promise<UpgradeProgress>;
  /** Upload a firmware overlay package and start the upgrade */
  uploadFirmwareUpgrade?(file: File, sha256: string, version?: string): Promise<UpgradeProgress>;
  /** Scan a QR code and return the decoded text (Android native only) */
  scanQR?(): Promise<string>;
  /** Whether the backend supports daemon lifecycle management */
  hasDaemonControl: boolean;
  /** Change the web login password (Docker web client only) */
  changePassword?(current: string, next: string): Promise<void>;
  /** Enable the official relay Hub for a network (owner only) */
  enableHub?(nid: string): Promise<void>;
  /** Disable the official relay Hub for a network (owner only) */
  disableHub?(nid: string): Promise<void>;
}
