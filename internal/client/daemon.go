package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/buildinfo"
	"github.com/S-shidi/snet/shared/constants"
	"github.com/S-shidi/snet/shared/protocol"
	"golang.org/x/net/publicsuffix"
)

// Buffer pools for frequently allocated byte slices to reduce GC pressure.
var (
	// smallBufPool for small UDP responses (512 bytes)
	smallBufPool = sync.Pool{
		New: func() interface{} {
			return make([]byte, 512)
		},
	}

	// largeBufPool for large UDP responses (65535 bytes)
	largeBufPool = sync.Pool{
		New: func() interface{} {
			return make([]byte, 65535)
		},
	}
)

// getSmallBuf retrieves a small buffer from the pool.
func getSmallBuf() []byte {
	return smallBufPool.Get().([]byte)
}

// putSmallBuf returns a small buffer to the pool.
func putSmallBuf(b []byte) {
	// Reset buffer (optional but recommended)
	smallBufPool.Put(b)
}

// getLargeBuf retrieves a large buffer from the pool.
func getLargeBuf() []byte {
	return largeBufPool.Get().([]byte)
}

// putLargeBuf returns a large buffer to the pool.
func putLargeBuf(b []byte) {
	largeBufPool.Put(b)
}

// netGoneErr is returned when the server reports 404 for a network operation,
// indicating the network no longer exists on the server.
var netGoneErr = errors.New("该网络在服务端已不存在")

// shareOpt carries optional community-sharing metadata (description, tags,
// visibility) for network create/settings operations. description and
// visibility are pointers so "nil = leave unchanged" works for updates.
type shareOpt struct {
	description  *string
	tags         []string
	visibility   *string
	allowOverlap bool
	createCode   *string
	dnsLabel     *string
	dnsEnabled   *bool
}

// ShareOpt builds a shareOpt for Create/UpdateSettings. Nil description or
// visibility means "leave unchanged"; an empty-string pointer clears the value.
func ShareOpt(description *string, tags []string, visibility *string) shareOpt {
	return shareOpt{description: description, tags: tags, visibility: visibility}
}

// AllowOverlapOpt lets a create request opt into a subnet that overlaps an
// existing network. Combine it with ShareOpt; Create merges all options.
func AllowOverlapOpt(allow bool) shareOpt {
	return shareOpt{allowOverlap: allow}
}

// CreateCodeOpt supplies the server's network-creation verification code.
func CreateCodeOpt(code string) shareOpt {
	return shareOpt{createCode: &code}
}

// DNSLabelOpt requests a custom <label>.snet subdomain for a new network.
func DNSLabelOpt(label string) shareOpt {
	return shareOpt{dnsLabel: &label}
}

// DNSEnabledOpt toggles .snet publication. Enabling also requires the Hub;
// the server turns it on automatically.
func DNSEnabledOpt(enabled bool) shareOpt {
	return shareOpt{dnsEnabled: &enabled}
}

// CreatePolicyResult is the client-facing policy response. SavedCode means a
// verified code is remembered locally for the same policy version, so the UI
// does not need to prompt again.
type CreatePolicyResult struct {
	protocol.NetworkCreationPolicy
	SavedCode bool `json:"savedCode,omitempty"`
}

// wrapNetGone converts only an explicit server "not found" 404 into netGoneErr.
// A bare 404 from an older server missing a newly added route means the server
// is outdated, not that the network was deleted.
func wrapNetGone(err error) error {
	var se *httpStatusErr
	if errors.As(err, &se) && se.code == 404 {
		msg := strings.ToLower(strings.TrimSpace(se.msg))
		if msg == "not found" || msg == "network not found" {
			return netGoneErr
		}
		if msg == "" || strings.Contains(msg, "404 page not found") {
			return errors.New("当前服务端不支持该功能，请升级服务端版本")
		}
	}
	return err
}

// retryInterval is the base interval between tunnel re-creation attempts for
// a network whose initial bring-up failed (e.g. insufficient privileges to
// create a TUN device). The actual delay grows exponentially with each
// consecutive failure up to retryIntervalMax, so a server outage or
// permission fix pending a user action does not flood the log every 30s.
const (
	retryInterval    = 30 * time.Second
	retryIntervalMax = 30 * time.Minute
)

// nextRetryDelay returns the wait before the next attempt, doubling the
// previous wait up to retryIntervalMax. Consecutive successes reset the
// counter.
func nextRetryDelay(attempts int) time.Duration {
	if attempts < 0 {
		attempts = 0
	}
	d := retryInterval
	for i := 0; i < attempts; i++ {
		d *= 2
		if d >= retryIntervalMax {
			return retryIntervalMax
		}
	}
	return d
}

// directGraceSec is how long the daemon tries a peer's direct endpoint
// (LAN/LocalEndpoint) before falling back to the network relay endpoint.
const directGraceSec = 45

// directRetrySec is how long the daemon stays on the relay endpoint for a
// peer before re-attempting a direct path.
const directRetrySec = 180

// directLockStaleSec is how long a locked direct path may go without a fresh
// WireGuard handshake before the lock is discarded and the path falls back to
// the relay. WireGuard rekeys roughly every 120s on a live session, so a lock
// idle for this long means the direct path is gone (NAT re-bound, CGNAT hole
// closed). Without this, one lucky one-shot direct handshake locks a peer
// onto a dead endpoint forever.
const directLockStaleSec = 240

// candProbeSec is how long the daemon stays on one direct-endpoint candidate
// before rotating to the next. Behind a symmetric NAT the observed public port
// is usually off by a small delta per destination, so probing a small window
// of candidate ports (buildCandidates) raises the direct-hit rate.
const candProbeSec = 4

// qualityIntervalSec is how often the per-network health watchdog samples the
// data plane (handshake age + byte deltas) to detect a silently dead relay
// path.
const qualityIntervalSec = 10

// qualityDeadBatches is how many consecutive watchdog samples a peer's relay
// path may look dead (no traffic and a stale handshake) before the watchdog
// forces a relay re-evaluation / direct retry. The first dead sample starts a
// window; the path trips once (qualityDeadBatches-1) further samples pass with
// no liveness. At 3 batches x 10s that is a 30s tolerance, long enough to
// absorb a quiet lull yet short enough to rescue a peer from a relay that just
// died.
const qualityDeadBatches = 3

// qualityHandshakeStaleSec is how old a peer's last handshake may be before
// the watchdog counts a zero-traffic sample as "dead". WireGuard rekeys a
// live session roughly every 120s, so anything beyond that with no traffic is
// genuinely quiet.
const qualityHandshakeStaleSec = directLockStaleSec

// directDeadMinBytes is the minimum TX delta in one watchdog interval before
// a direct path with zero RX is treated as one-way. Keepalive-only traffic is
// below this threshold, so an idle peer is not mistaken for a broken path.
const directDeadMinBytes = 512

// parallelProbes is the number of candidates to probe concurrently in a batch.
// With parallelProbes=5 and 17 total candidates, the worst-case handshake time
// drops from 68s (sequential) to ~20s (3 batches). Higher values increase
// success probability at the cost of more simultaneous UDP flows.
const parallelProbes = 5

// observedRefreshSec throttles how often the daemon asks the relay for the
// live peer-mapping list. Each refresh restarts the direct candidate window
// with the peers' current NAT-observed endpoints first (highest hit rate).
const observedRefreshSec = 8

// relaySelectSec is how often the daemon re-measures latency to every relay
// candidate and re-selects the best one for the data plane. Selection keeps
// the current relay when it is within tolerance of the best, so a healthy
// session is not flapped by noise; a dead primary falls back to the next
// candidate within this window.
const relaySelectSec = 30

// netRuntime holds the live tunnel + control loops for one joined network.
type netRuntime struct {
	tun *Tunnel
	// path is the relay-first PathManager when the server advertises Relay
	// v2. It owns loopback shims and stable WireGuard endpoints; when nil the
	// legacy direct-first resolver remains in use.
	path *PathManager
	// peerDirect tracks the endpoint strategy per peer ("direct" vs
	// "relay") so the daemon can attempt direct paths and fall back to the
	// relay when a direct handshake does not complete in time.
	peerDirect map[string]*peerDirect
	// peerIDs maps a WireGuard public key to its node ID, so the quality
	// watchdog can find the peerDirect state (keyed by node ID) for a stats
	// entry (keyed by public key).
	peerIDs map[string]string
	// quality tracks the observed data-plane liveness per peer, fed by the
	// per-network qualityLoop watchdog. It does not drive the direct/relay
	// state machine directly — the state machine already reacts to handshake
	// staleness — but it detects a silently dead relay path (no traffic, no
	// fresh handshake) and forces the relay to be re-evaluated or a direct
	// retry to begin, so a dead relay does not hold the peer hostage until a
	// scheduled re-probe happens.
	quality map[string]*peerQuality
	// deadSince tracks when a peer's relay path started being observed dead
	// (unix seconds); zero means currently live/unknown.
	deadSince map[string]int64
	// probe echoes tunnel probe packets from other members so the UI can
	// measure latency and loss without depending on ICMP.
	probe *probeResponder
	// dnsSrv is the local Snet DNS endpoint for suffix-domain target routes.
	dnsSrv     *suffixDNSServer
	dnsErr     string
	dnsAttempt time.Time
}

// shutdown tears down the path manager (if any) and the WireGuard tunnel.
func (rt *netRuntime) shutdown() {
	if rt.dnsSrv != nil {
		rt.dnsSrv.Close()
		rt.dnsSrv = nil
	}
	if rt.probe != nil {
		rt.probe.Close()
		rt.probe = nil
	}
	if rt.path != nil {
		rt.path.Close()
		rt.path = nil
	}
	if rt.tun != nil {
		rt.tun.Close()
	}
}

// peerSeenMark is the WireGuard data-plane activity last reported for one
// peer. Comparing the whole snapshot avoids re-reporting an unchanged handshake
// timestamp that is still inside the freshness window.
type peerSeenMark struct {
	lastHandshake int64
	rxBytes       int64
	txBytes       int64
}

// peerQuality is the per-peer data-plane liveness snapshot produced by the
// quality watchdog loop. Active is whether traffic is flowing or the handshake
// is fresh; HandshakeAge is seconds since the last handshake; RxRate/TxRate
// are per-interval byte deltas (bytes per qualityIntervalSec).
type peerQuality struct {
	Active       bool
	HandshakeAge int64
	RxRate       int64
	TxRate       int64
}

// peerDirect records the endpoint strategy for a single peer.
type peerDirect struct {
	mode      string // "direct" or "relay"
	dirSince  int64  // unix seconds when the current direct attempt started
	lastDir   string // direct endpoint last attempted
	badDirect string // lastDir that proved one-way; do not retry until it changes
	relay     string // network relay endpoint, for telemetry
	tried     bool   // a direct attempt has at least one real candidate set

	// Candidates for the current direct attempt: when the observed public
	// endpoint does not complete a handshake, the daemon rotates through a
	// small window of nearby ports. Can be empty (LAN peers etc.) meaning
	// "do not probe".
	cands     []string
	candIdx   int
	candStart int64 // unix second the current candidate attempt began
	baseHS    int64 // peer handshake second observed when probing started
	locked    bool  // a handshake succeeded on the current candidate; stop probing

	// Parallel probing: probe multiple candidates concurrently to reduce
	// handshake latency on symmetric NATs where the correct port may be
	// far down the candidate list.
	parallelIdx int // current parallel batch start index
}

// Daemon coordinates the local tunnels and the coordination server for any
// number of networks against a single server.
type Daemon struct {
	mu   sync.RWMutex
	cfg  *Config
	nets map[string]*netRuntime
	// pendingRuns tracks the poll goroutines of pending join requests.
	pendingRuns map[string]chan struct{}
	// apiManager owns one reusable HTTP client per coordination server so
	// TCP/TLS connections are reused without a global-server fallback.
	apiManager *APIManager
	// ctx/cancel scope the Daemon's lifetime; cancelling ctx aborts all
	// in-flight HTTP requests made through apiManager.
	ctx    context.Context
	cancel context.CancelFunc
	// configPath is where Save persists state; empty falls back to the user
	// config dir. Explicit path keeps daemons running without $HOME
	// (e.g. launchd) functional.
	configPath string
	// fileTransfers owns active local file-transfer listeners and progress.
	fileTransfers *fileTransferManager
	// notify tracks actionable requests and short-lived results for native
	// notifications across desktop, Android and Web clients.
	notify *notificationCenter
	// sshGateway exposes the local sshd to active Snet peers when enabled.
	sshGateway *sshGateway
	// sshSessions owns active remote SSH terminal and AI sessions.
	sshSessions *sshSessionManager
	// serviceProbeMu guards short-lived quick-service TCP reachability probes.
	serviceProbeMu    sync.Mutex
	serviceProbeCache map[string]serviceProbeCacheEntry
	// logFilePath is the daemon log file selected by the process (for example
	// the Windows service daemon.log or -log-file). /ctl/logs tails this path
	// before falling back to legacy names and the in-memory ring.
	logFilePath string
	// relayEP caches each network's selected relay endpoint (learned from
	// PeersState and chosen from the candidates by measured latency), so
	// probeLoop can reuse it for relay-whoami hole punching.
	relayEP map[string]string
	// relayCands caches each network's advertised relay candidate list
	// (RelayEndpoints; falls back to a single [RelayEndpoint]).
	relayCands map[string][]string
	// relayRTT caches the last measured RTT per candidate ("relay|ep" -> ms),
	// so selection can stay put when the current relay stays within tolerance.
	relayRTT map[string]int64
	// relaySelAt records the last relay selection time per network (unix ms);
	// selection is throttled to relaySelectSec.
	relaySelAt map[string]int64
	// obsList caches the last good relay peer-mapping list per network; the
	// candidates are re-resolved into per-peer candidate windows.
	obsList map[string][]string
	// obsAt records the last relay group refresh per network (unix seconds).
	obsAt map[string]int64
	// peerSeenAt throttles data-plane LastSeen reports per network.
	peerSeenAt map[string]int64
	// peerSeenMarks records the last reported WireGuard handshake/counter
	// snapshot per network and peer. Only changed activity is reported so a
	// disconnected peer's stale handshake stops refreshing its server LastSeen.
	peerSeenMarks map[string]map[string]peerSeenMark
	// selfPub records the last observed public IP per network, used to
	// exclude our own mapping from the relay peer-mapping list.
	selfPub map[string]string
	// endV6 caches the last advertised global-IPv6 endpoint per network so
	// probeLoop only re-advertises on change.
	endV6 map[string]string
	// directPub caches the last advertised Relay v2 direct endpoints/NAT type
	// per network ("v4|v6|nat") to avoid rewriting unchanged node state.
	directPub map[string]string
	// directPubPending/directPubAt debounce endpoint changes so a phone
	// flapping between Wi-Fi and cellular does not publish every flip.
	directPubPending map[string]string
	directPubAt      map[string]time.Time
	// directPubSelfAt throttles self-healing republishes when the server's
	// view of our direct endpoint is missing or stale while our local cache
	// still matches.
	directPubSelfAt map[string]time.Time
	// deviceIDFile is the on-disk stable device identity; empty disables it
	// (used in tests / read-only environments).
	deviceIDFile string
	// deviceIDFresh is true when this process just generated a new identity
	// and has not yet confirmed with the server that it is unused. It drives
	// the collision check before the first network operation.
	deviceIDFresh bool
	// syncMu serializes membership recovery so startup and an explicit
	// refresh cannot rotate node tokens concurrently.
	syncMu sync.Mutex
	// provisionMu serializes create/join provisioning without holding d.mu
	// across their coordination-server round trips.
	provisionMu sync.Mutex
	// syncKick throttles background membership resyncs triggered by auth/token
	// errors from poll loops.
	syncKick map[string]time.Time
	// netErrs records the last tunnel bring-up failure per network so the
	// status API can explain why an active-looking network has no tunnel.
	netErrs map[string]string
	// lanNATErrs records the last LAN NAT setup failure per network.
	lanNATErrs map[string]string
	// lanNATRoutes caches the active delegated routes exposed to the local
	// LAN per network. It is refreshed by the peer poll loop.
	lanNATRoutes map[string][]string
	// lanNATKey is the last successfully applied rule signature.
	lanNATKey string
	// lanNATSeq orders asynchronous PF applies; only the newest plan may
	// publish its result. PF commands can block for seconds on macOS and must
	// never run while d.mu is held.
	lanNATSeq        uint64
	lanNATApplyMu    sync.Mutex
	lanNATPendingKey string
	lanNATClean      bool
	// relayGateway* mirror the LAN NAT workers: relay gateway PF setup must
	// not block daemon status, network tabs, or member detail requests.
	relayGatewaySeq        uint64
	relayGatewayApplyMu    sync.Mutex
	relayGatewayPendingKey string
	relayGatewayKey        string
	relayGatewaySubnets    []string
	relayGatewayClean      bool
	// relayGatewayRoutes caches the active delegated CIDRs served by this
	// node (target route gateway role), per network, so macOS PF can resolve
	// the real egress interface for each destination.
	relayGatewayRoutes map[string][]string
	// relayErr records why the local relay gateway setup failed (empty when
	// the gateway is healthy or not enabled). It is reported to the
	// coordination server so delegated routes stay pending with a reason.
	relayErr string
	// relayServed caches the subnets this node currently forwards as the
	// network's relay gateway, per node ID, so the log only reports a
	// change and not every poll.
	relayServed map[string]string
	// serverState records the server-side existence of each joined network.
	// Values: pointer to "ok"   = network exists on server
	//         pointer to "gone" = network no longer exists (deleted by owner)
	//         nil               = unknown (not yet probed)
	serverState map[string]*string
	// retryPending tracks networks whose tunnel creation failed; a background
	// loop retries them so transient failures (or a late privilege fix, e.g.
	// installing the root LaunchDaemon) self-heal without a daemon restart.
	retryPending map[string]struct{}
	// retryAttempts tracks how many consecutive failed retry attempts per
	// network, used to compute an exponential backoff. Cleared when a retry
	// succeeds or the network is left/removed.
	retryAttempts map[string]int
	// retryStop signals the background retry loop to exit.
	retryStop chan struct{}
	// routeWake wakes poll loops to reapply routes after a per-route toggle.
	routeWake chan struct{}
	// routeSkipLogged remembers the last logged LAN-conflict set per network so
	// the poll loop only reports a change, not every two seconds.
	routeSkipLogged map[string]string
	// routeEgressMu protects the target-gateway domain resolver cache and
	// applied nft-table signatures.
	routeEgressMu      sync.Mutex
	routeEgressDNS     map[string]*routeEgressDNSCache
	routeEgressApplied map[string]routeEgressApplied
	routeEgressReports map[string]*routeEgressReportState
	routeEgressDynamic map[string]map[string]map[string]int64 // nid -> rule domain -> prefix -> expiry
	routeEgressApplyMu sync.Mutex
	// hubDNSProbeMu protects the per-network Hub DNS reachability cache.
	hubDNSProbeMu      sync.Mutex
	hubDNSProbes       map[string]*hubDNSProbeResult
	hubDNSProbeRunning map[string]bool
	// suffixRoutes caches active domain-suffix targets per network.
	suffixRoutes    map[string][]suffixRouteTarget
	suffixRoutesSig map[string]string
	suffixDNSLogMu  sync.Mutex
	suffixDNSLogAt  map[string]time.Time
	// learnedRoutePrefixes are host prefixes learned from target DNS answers,
	// merged into WireGuard routes before the DNS answer is returned.
	learnedRoutePrefixes map[string]map[string]map[string]int64 // nid -> targetID|domain -> prefix -> expiry
	plannedBasePeers     map[string][]protocol.Node
	routeApplyFallback   map[string]string
	// routePrefixConflicts records, per network, prefixes skipped because
	// another active local network already owns their OS route.
	routePrefixConflicts map[string]map[string]string
	// sameLANPeers caches, per network, target nodes that share this client's
	// physical LAN. It is refreshed by the poll loop's route planner.
	sameLANPeers map[string]map[string]bool
	// peerSnapshots/infoSnapshots hold the last successful member and network
	// detail responses so control requests remain instant across slow links.
	peerSnapshots map[string]peerSnapshot
	infoSnapshots map[string]infoSnapshot
	// androidTunFD holds the TUN file descriptor from VpnService on Android.
	// When non-zero, bringUp uses NewTunnelFromFD instead of NewTunnel.
	androidTunFD int
	// singleActiveNetwork is true on Android: one VpnService TUN cannot host
	// multiple independent WireGuard devices safely.
	singleActiveNetwork bool
	// hostnameCache caches the machine hostname for device registration.
	hostnameCache string
	// dnsWantedSig/dnsPendingSig/dnsAppliedSig track desired vs applied
	// split-DNS settings. The worker applies them outside d.mu so a slow
	// PowerShell/networksetup call never blocks Status or network toggles.
	dnsWantedSig       string
	dnsPendingSig      string
	dnsAppliedSig      string
	dnsPendingSettings []dnsSetting
	dnsWorkerRunning   bool
	// keyRotationStop signals the periodic key-rotation goroutine to exit.
	keyRotationStop chan struct{}
	// keyRotating guards against concurrent rotations (loop tick vs manual
	// trigger). Guarded by d.mu.
	keyRotating bool
	// nat manages automatic inbound port mappings for active network ports.
	nat *natManager
	// started is true once Start has restored persisted state and launched
	// the background loops. Later Start calls (Android VPN restarts) only
	// re-bring-up active tunnels instead of duplicating loops.
	started bool
	// starting is true while the initial local network bring-up is running.
	// Control API status requests stay available during this phase so the UI
	// can show a precise startup state instead of timing out.
	starting bool
	// endpointPubRunning single-flights asynchronous local-endpoint reports.
	endpointPubMu      sync.Mutex
	endpointPubRunning map[string]bool
	// relayCapabilityRunning/pending coalesce gateway capability reports so a
	// slow server does not accumulate one 30-second request burst per caller.
	relayCapabilityMu      sync.Mutex
	relayCapabilityRunning bool
	relayCapabilityPending bool

	// Last aggregate counters used to derive real-time speeds for /ctl/status.
	lastStatusAt time.Time
	lastStatusRx uint64
	lastStatusTx uint64
	// noticeSeq/notice carry a one-shot message to the UI when the server no
	// longer knows a joined network (deleted by owner or admin). Status exposes
	// it so the desktop/mobile UI can tell the user why the network vanished.
	noticeSeq int64
	notice    string
}

func NewDaemonAt(cfg *Config, configPath string) *Daemon {
	ctx, cancel := context.WithCancel(context.Background())
	sp := make(map[string]string)
	for nid, nc := range cfg.Networks {
		if nc.PublicIP != "" {
			sp[nid] = nc.PublicIP
		}
	}
	d := &Daemon{
		cfg:                  cfg,
		fileTransfers:        newFileTransferManager(),
		notify:               newNotificationCenter(),
		configPath:           configPath,
		apiManager:           NewAPIManager(ctx),
		nets:                 make(map[string]*netRuntime),
		pendingRuns:          make(map[string]chan struct{}),
		netErrs:              make(map[string]string),
		lanNATErrs:           make(map[string]string),
		lanNATRoutes:         make(map[string][]string),
		relayServed:          make(map[string]string),
		relayGatewayRoutes:   make(map[string][]string),
		retryPending:         make(map[string]struct{}),
		retryAttempts:        make(map[string]int),
		routeWake:            make(chan struct{}),
		routePrefixConflicts: make(map[string]map[string]string),
		suffixRoutes:         make(map[string][]suffixRouteTarget),
		suffixRoutesSig:      make(map[string]string),
		peerSnapshots:        make(map[string]peerSnapshot),
		infoSnapshots:        make(map[string]infoSnapshot),
		learnedRoutePrefixes: make(map[string]map[string]map[string]int64),
		plannedBasePeers:     make(map[string][]protocol.Node),
		routeApplyFallback:   make(map[string]string),
		relayEP:              make(map[string]string),
		relayCands:           make(map[string][]string),
		relayRTT:             make(map[string]int64),
		relaySelAt:           make(map[string]int64),
		obsList:              make(map[string][]string),
		obsAt:                make(map[string]int64),
		peerSeenAt:           make(map[string]int64),
		peerSeenMarks:        make(map[string]map[string]peerSeenMark),
		selfPub:              sp,
		endV6:                make(map[string]string),
		directPub:            make(map[string]string),
		directPubPending:     make(map[string]string),
		directPubAt:          make(map[string]time.Time),
		directPubSelfAt:      make(map[string]time.Time),
		nat:                  newNatManager(cfg, ctx),
		syncKick:             make(map[string]time.Time),
		endpointPubRunning:   make(map[string]bool),
		deviceIDFile:         DefaultDeviceIDFile,
		ctx:                  ctx,
		cancel:               cancel,
	}
	d.sshGateway = newSSHGateway(d)
	d.sshSessions = newSSHSessionManager(d)
	return d
}

// SetDeviceIDFile overrides the on-disk device identity path.
func (d *Daemon) SetDeviceIDFile(path string) {
	d.deviceIDFile = path
}

// SetLogFilePath records the daemon log file used by /ctl/logs exports.
func (d *Daemon) SetLogFilePath(path string) {
	d.mu.Lock()
	d.logFilePath = strings.TrimSpace(path)
	d.mu.Unlock()
}

// SetAndroidTunFD stores the TUN file descriptor from VpnService so bringUp
// can use NewTunnelFromFD instead of trying to create a TUN device directly.
// If running under Android with no fd, tunnel creation returns a clean
// "VPN TUN 未就绪" error and the retry loop waits for the fd. When the fd is
// (re)provided, any pending networks are brought up immediately rather than
// waiting for the next retry tick.
func (d *Daemon) SetAndroidTunFD(fd int) {
	d.mu.Lock()
	oldFD := d.androidTunFD
	d.androidTunFD = fd
	d.singleActiveNetwork = true
	if fd != oldFD {
		if changed := d.enforceSingleActiveLocked(""); changed {
			if err := d.save(); err != nil {
				log.Printf("save single active network: %v", err)
			}
		}
	}
	// Android replaces the TUN fd whenever VpnService is rebuilt to add new
	// network addresses/routes. Swap the WireGuard device onto the new fd but
	// keep the path manager (and its direct sockets) alive: recreating them
	// changes the CGNAT mapping and invalidates every peer's cached endpoint.
	if fd != oldFD {
		switch {
		case fd == 0:
			d.stopAllNetworksLocked()
		case d.started:
			d.swapAndroidTunLocked(fd)
			// If an earlier attempt ran before the VPN service supplied an fd,
			// there may be no tunnel in d.nets to swap. Bring those networks up
			// now instead of waiting for a retry timer.
			d.bringUpAllLocked()
		}
	}
	d.mu.Unlock()
}

// swapAndroidTunLocked rebuilds each network's WireGuard device on a new TUN fd
// while preserving the relay-v2 PathManager and its direct sockets. Caller must
// hold d.mu.
func (d *Daemon) swapAndroidTunLocked(fd int) {
	for nid, rt := range d.nets {
		nc := d.cfg.Networks[nid]
		if nc == nil || rt.tun == nil {
			continue
		}
		old := rt.tun
		old.mu.Lock()
		oldPeers := make([]protocol.Node, 0, len(old.peers))
		for _, peer := range old.peers {
			oldPeers = append(oldPeers, peer)
		}
		oldSubnet := old.subnet
		old.mu.Unlock()
		rt.tun = nil
		old.Close()
		t, err := createTunnelForPlatform(fd, d.cfg.PrivateKey, nc.IP, nc.Port, protocol.DefaultMTU, nid)
		if err != nil {
			log.Printf("android tun swap %s: %v; rebuilding", nid, err)
			rt.shutdown()
			delete(d.nets, nid)
			if e := d.bringUp(nid); e != nil {
				log.Printf("android tun swap %s: bring up: %v", nid, e)
			}
			continue
		}
		rt.tun = t
		if len(oldPeers) > 0 {
			if err := t.ApplyPeers(oldPeers, oldSubnet, ""); err != nil {
				log.Printf("android tun swap %s: reapply peers: %v", nid, err)
			}
		}
		log.Printf("android tun swapped for %s (direct path preserved)", nid)
	}
}

// enforceSingleActiveLocked deactivates every active network except keep.
// An empty keep chooses the most recently joined active network. Android's
// single VpnService TUN cannot safely back multiple WireGuard devices.
// Caller must hold d.mu.
func (d *Daemon) enforceSingleActiveLocked(keep string) bool {
	if !d.singleActiveNetwork {
		return false
	}
	if keep == "" {
		for nid, nc := range d.cfg.Networks {
			if nc == nil || !nc.Active {
				continue
			}
			if keep == "" || nc.JoinedAt > d.cfg.Networks[keep].JoinedAt {
				keep = nid
			}
		}
	}
	changed := false
	for nid, nc := range d.cfg.Networks {
		if nid == keep || nc == nil || !nc.Active {
			continue
		}
		d.leaveLocked(nid)
		changed = true
	}
	return changed
}

// bringUpAllLocked brings up tunnels for all active networks that do not yet
// have a live tunnel. Caller must hold d.mu.
func (d *Daemon) bringUpAllLocked() {
	for nid, nc := range d.cfg.Networks {
		if nc.Active && d.nets[nid] == nil {
			if err := d.bringUp(nid); err != nil {
				log.Printf("bring up %s on TUN ready: %v", nid, err)
			}
		}
	}
}

func (d *Daemon) save() error {
	if d.configPath != "" {
		return d.cfg.SaveAt(d.configPath)
	}
	return d.cfg.Save()
}

// SaveConfig persists the current daemon configuration to disk.
func (d *Daemon) SaveConfig() error {
	return d.save()
}

// AcceptLegal records the user's acceptance of a specific agreement version.
// The timestamp is generated locally; callers cannot backdate it.
func (d *Daemon) AcceptLegal(version, platform string) error {
	version = strings.TrimSpace(version)
	platform = strings.TrimSpace(platform)
	if version == "" {
		return fmt.Errorf("协议版本不能为空")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg.LegalAcceptedVersion = version
	d.cfg.LegalAcceptedAt = time.Now().Unix()
	d.cfg.LegalAcceptedPlatform = platform
	return d.save()
}

// DefaultServerIP returns the pinned dial IP for the official coordination
// server (empty when unset).
func (d *Daemon) DefaultServerIP() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg.DefaultServerIP
}

// SetDefaultServerIP pins the dial address of the official server to ip (or
// clears it with an empty string). The URL hostname is kept for TLS; only the
// TCP destination changes, so the control plane can run without DNS.
func (d *Daemon) SetDefaultServerIP(ip string) error {
	ip = strings.TrimSpace(ip)
	if ip != "" && net.ParseIP(ip) == nil {
		return fmt.Errorf("无效的 IP 地址")
	}
	d.mu.Lock()
	prev := d.cfg.DefaultServerIP
	d.cfg.DefaultServerIP = ip
	setServerDialIP(constants.DefaultServer, ip)
	err := d.save()
	if err != nil {
		d.cfg.DefaultServerIP = prev
		setServerDialIP(constants.DefaultServer, prev)
	}
	d.mu.Unlock()
	return err
}

// DefaultServerURL returns the user-configured coordination server used for
// new networks when the create request leaves the address empty.
func (d *Daemon) DefaultServerURL() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg.DefaultServerURL
}

// SetDefaultServerURL persists the default coordination server for new
// networks. An empty string clears it, which makes the create form require an
// explicit address instead of falling back to any bundled server.
func (d *Daemon) SetDefaultServerURL(server string) error {
	server = strings.TrimSpace(server)
	if server != "" {
		u, err := url.Parse(server)
		// A bare host:port is parsed as a scheme by net/url; retry with an
		// explicit https prefix before rejecting it.
		if err != nil || u.Host == "" {
			server = "https://" + server
			u, err = url.Parse(server)
		}
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("无效的协调服务器地址")
		}
		server = strings.TrimRight(server, "/")
	}
	d.mu.Lock()
	prev := d.cfg.DefaultServerURL
	d.cfg.DefaultServerURL = server
	err := d.save()
	if err != nil {
		d.cfg.DefaultServerURL = prev
	}
	d.mu.Unlock()
	return err
}

// Language returns the shared UI language preference (auto/zh-CN/zh-TW/en).
func (d *Daemon) Language() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg.Language
}

// SetLanguage persists the UI language preference so native shells can follow
// the Web UI setting.
func (d *Daemon) SetLanguage(lang string) error {
	switch lang {
	case "auto", "zh-CN", "zh-TW", "en":
	default:
		return fmt.Errorf("无效的语言")
	}
	d.mu.Lock()
	prev := d.cfg.Language
	d.cfg.Language = lang
	err := d.save()
	if err != nil {
		d.cfg.Language = prev
	}
	d.mu.Unlock()
	return err
}

// SetNATMapping enables or disables automatic inbound port mapping and
// persists the choice. Disabling immediately tears down established rules.
func (d *Daemon) SetNATMapping(enabled bool) error {
	d.mu.Lock()
	prev := d.cfg.NATMapping
	v := enabled
	d.cfg.NATMapping = &v
	err := d.save()
	if err != nil {
		d.cfg.NATMapping = prev
	}
	d.mu.Unlock()
	if err == nil {
		d.nat.setEnabled(enabled)
	}
	return err
}

// Config returns the daemon's current configuration. The caller must not
// modify the returned pointer; it is a snapshot taken under the lock.
func (d *Daemon) Config() *Config {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg
}

// serverForNetworkLocked returns the coordination server bound to nid.
// Legacy records without a binding use the official default.
func (d *Daemon) serverForNetworkLocked(nid string) (string, error) {
	nc := d.cfg.Networks[nid]
	if nc == nil {
		return "", fmt.Errorf("网络 %s 未找到", nid)
	}
	return serverForConfig(nc), nil
}

// serverForConfig resolves a network's server. Legacy records without a
// binding use the official default, never a configurable global default.
func serverForConfig(nc *NetworkCfg) string {
	if nc != nil && strings.TrimSpace(nc.SnetServURL) != "" {
		return normalizeServer(nc.SnetServURL)
	}
	return constants.DefaultServer
}

func (d *Daemon) serverForConfigLocked(nc *NetworkCfg) string {
	return serverForConfig(nc)
}

// apiForNetworkLocked returns the API client and resolved server for nid.
func (d *Daemon) apiForNetworkLocked(nid string) (*apiClient, string, error) {
	server, err := d.serverForNetworkLocked(nid)
	if err != nil {
		return nil, "", err
	}
	if nc := d.cfg.Networks[nid]; nc != nil {
		setServerDialIP(server, nc.SnetServIP)
	}
	if d.apiManager != nil {
		return d.apiManager.Get(server), server, nil
	}
	return newAPIClient(server, d.ctx), server, nil
}

// apiForServerLocked returns an API client for an explicitly resolved server.
// An empty address is an error; there is no global-server fallback here.
func (d *Daemon) apiForServerLocked(server string) (*apiClient, error) {
	server = normalizeServer(strings.TrimSpace(server))
	if server == "" {
		return nil, fmt.Errorf("API 请求缺少 SnetServ 地址")
	}
	if d.apiManager != nil {
		return d.apiManager.Get(server), nil
	}
	return newAPIClient(server, d.ctx), nil
}

// networkAPISnapshot captures everything a control operation needs from a
// network so its remote HTTP call can run without holding d.mu. A slow or
// unreachable coordination server must never stall Status or other controls.
type networkAPISnapshot struct {
	api      *apiClient
	server   string
	token    string
	nodeID   string
	deviceID string
	owner    bool
}

func (d *Daemon) networkAPISnapshot(nid string) (networkAPISnapshot, error) {
	return d.networkAPISnapshotContext(nil, nid)
}

func (d *Daemon) networkAPISnapshotContext(ctx context.Context, nid string) (networkAPISnapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		return networkAPISnapshot{}, fmt.Errorf("网络 %s 未找到", nid)
	}
	api, server, err := d.apiForNetworkLocked(nid)
	if err != nil {
		return networkAPISnapshot{}, err
	}
	if ctx != nil {
		api = api.withContext(ctx)
	}
	return networkAPISnapshot{
		api:      api,
		server:   server,
		token:    nc.Token,
		nodeID:   nc.NodeID,
		deviceID: d.cfg.DeviceID,
		owner:    nc.Owner,
	}, nil
}

// networkTokenCurrentLocked reports whether nid still exists with the token
// used for a remote call. Remote results are discarded when the network was
// removed, re-joined or had its token rotated while the call was in flight.
// Caller must hold d.mu.
func (d *Daemon) networkTokenCurrentLocked(nid, token string) bool {
	nc := d.cfg.Networks[nid]
	return nc != nil && nc.Token == token
}

func (d *Daemon) publicKeyLocked() string {
	return pubKeyB64FromPrivHex(d.cfg.PrivateKey)
}

// hostnameLocked returns the hostname assuming the caller already holds d.mu.
func (d *Daemon) hostnameLocked() string {
	if d.cfg.DeviceName != "" {
		return d.cfg.DeviceName
	}
	if d.hostnameCache != "" {
		return d.hostnameCache
	}
	h, _ := os.Hostname()
	d.hostnameCache = h
	return h
}

// SetHostname overrides the display name reported during device registration
// and binding. Intended for embedders (e.g. Android passes Build.MODEL since
// os.Hostname is generic there). Call before Start or any network activity.
func (d *Daemon) SetHostname(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hostnameCache = strings.TrimSpace(name)
}

// ensureKeys guarantees a private key and device ID exist. Server selection
// belongs to the network being attached, not to the daemon as a whole.
func (d *Daemon) ensureKeys(port int) error {
	if port != 0 {
		d.cfg.WireguardPort = port
	}
	if d.cfg.PrivateKey == "" {
		// Try to load the private key from the persistent device ID file
		// first (survives app reinstalls). Falls back to generating a new one.
		if _, persisted, err := LoadDeviceKeypair(d.deviceIDFile); err == nil && persisted != "" {
			d.cfg.PrivateKey = persisted
		} else {
			priv, _, err := GenerateKeyPair()
			if err != nil {
				return err
			}
			d.cfg.PrivateKey = b64ToHex(priv)
		}
		if err := d.save(); err != nil {
			return err
		}
	}
	if err := d.ensureDeviceIdentityLocked(); err != nil {
		return err
	}
	return nil
}

// ensureDeviceIdentityLocked makes the on-disk identity file and the in-memory
// config agree, without ever silently deriving an identity from hardware.
// The device.id file is authoritative when present; a config value is adopted
// only when the file is missing, and then written back immediately.
func (d *Daemon) ensureDeviceIdentityLocked() error {
	changed := false
	if d.deviceIDFile != "" {
		storedID, storedKey, storedToken, err := LoadDeviceIdentity(d.deviceIDFile)
		if err != nil {
			return err
		}
		if storedID != "" && validDeviceID(storedID) {
			if d.cfg.DeviceID != storedID {
				d.cfg.DeviceID = storedID
				changed = true
			}
			if d.cfg.PrivateKey == "" && storedKey != "" {
				d.cfg.PrivateKey = storedKey
				changed = true
			}
			if d.cfg.RecoveryToken == "" && storedToken != "" {
				d.cfg.RecoveryToken = storedToken
				changed = true
			}
		}
	}
	if d.cfg.DeviceID == "" {
		id, created, err := loadOrCreateDeviceID(d.deviceIDFile, "")
		if err != nil {
			return err
		}
		d.cfg.DeviceID = id
		d.deviceIDFresh = d.deviceIDFresh || created
		changed = true
	} else if !validDeviceID(d.cfg.DeviceID) {
		return fmt.Errorf("invalid persisted device id %q", d.cfg.DeviceID)
	}
	if changed {
		if err := d.save(); err != nil {
			return err
		}
	}
	// Always rewrite the full identity (id + key + recovery token) so the
	// identity survives even if a previous version wrote only the id line.
	if d.deviceIDFile != "" {
		if err := SaveDeviceKeypair(d.deviceIDFile, d.cfg.DeviceID, d.cfg.PrivateKey, d.cfg.RecoveryToken); err != nil {
			return err
		}
	}
	return nil
}

// startKeyRotationLocked starts the daily key-rotation scheduler when it is
// not already running. Caller must hold d.mu.
func (d *Daemon) startKeyRotationLocked() {
	if d.keyRotationStop != nil {
		return
	}
	stop := make(chan struct{})
	d.keyRotationStop = stop
	go d.keyRotationLoop(stop)
}

// keyRotationLoop checks once a day whether the WireGuard keypair is due for
// rotation and rotates it when so. The anchor (LastKeyRotatedAt) persists, so
// restarting the daemon does not reset the schedule.
func (d *Daemon) keyRotationLoop(stop chan struct{}) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		d.mu.Lock()
		days := d.cfg.KeyRotationDays
		last := d.cfg.LastKeyRotatedAt
		hasKey := d.cfg.PrivateKey != ""
		d.mu.Unlock()
		if !hasKey || days <= 0 {
			continue
		}
		if last == 0 {
			// First daemon run with rotation enabled: anchor the schedule now
			// so an existing (possibly long-lived) key is not rotated
			// immediately on upgrade.
			d.mu.Lock()
			if d.cfg.LastKeyRotatedAt == 0 {
				d.cfg.LastKeyRotatedAt = time.Now().Unix()
				_ = d.save()
			}
			d.mu.Unlock()
			continue
		}
		due := time.Now().Unix()-last >= int64(days)*24*3600
		if !due {
			continue
		}
		if err := d.RotateKeys(); err != nil {
			log.Printf("key rotation: %v", err)
		}
	}
}

// RotateKeys rotates the daemon's WireGuard keypair and pushes the new public
// key to every active network's coordination server before switching the local
// key, so tunnels are rebuilt on the new identity. Rotation is atomic: if any
// network rejects the new key (stale token, unreachable server, incompatible
// version), the local key is left unchanged and the error is returned, so no
// network is ever broken by a half-applied rotation.
func (d *Daemon) RotateKeys() error {
	d.mu.Lock()
	if d.keyRotating {
		d.mu.Unlock()
		return fmt.Errorf("key rotation already in progress")
	}
	d.keyRotating = true
	type target struct {
		nid, nodeID, token, name, server string
	}
	var targets []target
	for nid, nc := range d.cfg.Networks {
		if nc.Active && nc.Token != "" {
			targets = append(targets, target{
				nid: nid, nodeID: nc.NodeID, token: nc.Token, name: nc.Name,
				server: d.serverForConfigLocked(nc),
			})
		}
	}
	deviceID := d.cfg.DeviceID
	oldPub := d.publicKeyLocked()
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		d.keyRotating = false
		d.mu.Unlock()
	}()

	priv, pub, err := GenerateKeyPair()
	if err != nil {
		return fmt.Errorf("generate keypair: %w", err)
	}
	newPrivHex := b64ToHex(priv)

	updated := make([]target, 0, len(targets))
	for _, t := range targets {
		api, err := d.apiForServerLocked(t.server)
		if err != nil {
			return fmt.Errorf("rotate %s (%s): %w", t.nid, t.name, err)
		}
		if err := api.UpdateNodePublicKeyByToken(t.nid, t.nodeID, t.token, pub); err != nil {
			// Best-effort rollback of servers already updated so the device
			// keeps one consistent public key across every server.
			for i := len(updated) - 1; i >= 0; i-- {
				prev := updated[i]
				rbAPI, rbErr := d.apiForServerLocked(prev.server)
				if rbErr != nil {
					log.Printf("key rotation rollback %s: %v", prev.nid, rbErr)
					continue
				}
				if rbErr := rbAPI.UpdateNodePublicKeyByToken(prev.nid, prev.nodeID, prev.token, oldPub); rbErr != nil {
					log.Printf("key rotation rollback %s on %s: %v", prev.nid, prev.server, rbErr)
				}
			}
			return fmt.Errorf("rotate %s (%s) on %s: %w", t.nid, t.name, t.server, err)
		}
		updated = append(updated, t)
		log.Printf("key rotation: network %s (%s) on %s now advertises the new public key", t.nid, t.name, t.server)
	}

	now := time.Now().Unix()
	d.mu.Lock()
	d.cfg.PrivateKey = newPrivHex
	d.cfg.LastKeyRotatedAt = now
	if d.deviceIDFile != "" {
		_ = SaveDeviceKeypair(d.deviceIDFile, deviceID, newPrivHex, d.cfg.RecoveryToken)
	}
	if err := d.save(); err != nil {
		d.mu.Unlock()
		return fmt.Errorf("save rotated key: %w", err)
	}
	// Rebuild tunnels so wireguard-go starts using the new keypair. Networking
	// glitches during this window self-heal via keepalives and the poll loop.
	for nid, nc := range d.cfg.Networks {
		if nc.Active {
			if err := d.bringUp(nid); err != nil {
				log.Printf("key rotation: rebuild %s: %v", nid, err)
			}
		}
	}
	d.mu.Unlock()
	log.Printf("key rotation: new WireGuard keypair active (%d network(s) updated)", len(targets))
	return nil
}

func normalizeServer(s string) string {
	if s == "" {
		return s
	}
	if u, err := url.Parse(s); err == nil && u.Scheme == "" {
		s = "https://" + s
	}
	return strings.TrimRight(s, "/")
}

// NormalizeServer is the exported form of normalizeServer, used by external
// binding layers to compare a caller-supplied address against the fixed one.
func NormalizeServer(s string) string { return normalizeServer(s) }

// CreatePolicy resolves the target coordination server (falling back to the
// configured default) and returns its public network-creation policy.
func (d *Daemon) CreatePolicy(serverAddr string) (CreatePolicyResult, error) {
	d.mu.Lock()
	serverAddr = normalizeServer(strings.TrimSpace(serverAddr))
	if serverAddr == "" {
		serverAddr = normalizeServer(strings.TrimSpace(d.cfg.DefaultServerURL))
	}
	if serverAddr == "" {
		d.mu.Unlock()
		return CreatePolicyResult{}, errors.New("未配置默认协调服务器，请先在设置中填写")
	}
	api, err := d.apiForServerLocked(serverAddr)
	d.mu.Unlock()
	if err != nil {
		return CreatePolicyResult{}, err
	}
	policy, err := api.NetworkCreationPolicy()
	if err != nil {
		return CreatePolicyResult{}, err
	}
	out := CreatePolicyResult{NetworkCreationPolicy: policy}
	if policy.Mode == protocol.NetworkCreationCode {
		d.mu.RLock()
		saved, ok := d.cfg.SavedCreateCode(serverAddr)
		d.mu.RUnlock()
		out.SavedCode = ok && saved.Code != "" && saved.UpdatedAt == policy.UpdatedAt
	}
	return out, nil
}

// VerifyCreateCode validates a network-creation code against the target
// coordination server (falling back to the configured default server).
func (d *Daemon) VerifyCreateCode(serverAddr, code string) error {
	code = strings.TrimSpace(code)
	d.mu.Lock()
	serverAddr = normalizeServer(strings.TrimSpace(serverAddr))
	if serverAddr == "" {
		serverAddr = normalizeServer(strings.TrimSpace(d.cfg.DefaultServerURL))
	}
	if serverAddr == "" {
		d.mu.Unlock()
		return errors.New("未配置默认协调服务器，请先在设置中填写")
	}
	api, err := d.apiForServerLocked(serverAddr)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := api.VerifyCreateCode(code); err != nil {
		return err
	}
	// Remember the verified code together with the server's policy version so
	// creation can skip the prompt until the code is rotated.
	if policy, perr := api.NetworkCreationPolicy(); perr == nil && policy.Mode == protocol.NetworkCreationCode {
		d.mu.Lock()
		if d.cfg.SetSavedCreateCode(serverAddr, code, policy.UpdatedAt) {
			if err := d.save(); err != nil {
				log.Printf("save remembered create code %s: %v", serverAddr, err)
			}
		}
		d.mu.Unlock()
	}
	return nil
}

// Create makes a new network on the server and joins this node as owner.
// Optional share metadata (description, tags, visibility) may be passed via
// the variadic shareOpt, keeping existing callers source-compatible.
func (d *Daemon) Create(serverAddr string, port int, name, subnet string, approvalRequired bool, opts ...shareOpt) (protocol.CreateNetworkResp, error) {
	d.provisionMu.Lock()
	defer d.provisionMu.Unlock()

	var so shareOpt
	for _, o := range opts {
		if o.description != nil {
			so.description = o.description
		}
		if o.tags != nil {
			so.tags = o.tags
		}
		if o.visibility != nil {
			so.visibility = o.visibility
		}
		if o.allowOverlap {
			so.allowOverlap = true
		}
		if o.createCode != nil {
			so.createCode = o.createCode
		}
		if o.dnsLabel != nil {
			so.dnsLabel = o.dnsLabel
		}
		if o.dnsEnabled != nil {
			so.dnsEnabled = o.dnsEnabled
		}
	}

	d.mu.Lock()
	serverAddr = normalizeServer(strings.TrimSpace(serverAddr))
	if serverAddr == "" {
		serverAddr = normalizeServer(strings.TrimSpace(d.cfg.DefaultServerURL))
	}
	if serverAddr == "" {
		d.mu.Unlock()
		return protocol.CreateNetworkResp{}, errors.New("未配置默认协调服务器，请先在设置中填写")
	}
	if err := d.ensureKeys(port); err != nil {
		d.mu.Unlock()
		return protocol.CreateNetworkResp{}, err
	}
	api, err := d.apiForServerLocked(serverAddr)
	d.mu.Unlock()
	if err != nil {
		return protocol.CreateNetworkResp{}, err
	}
	if err := d.ensureDeviceIDUnique(api); err != nil {
		return protocol.CreateNetworkResp{}, err
	}
	// Reject an explicitly chosen subnet that collides with this machine's real
	// LAN before creating the network on the server (avoids an orphan network
	// that attach would refuse to bring up).
	if subnet != "" {
		if err := checkLANConflict(subnet); err != nil {
			return protocol.CreateNetworkResp{}, err
		}
	}
	desc, vis := "", ""
	if so.description != nil {
		desc = *so.description
	}
	if so.visibility != nil {
		vis = *so.visibility
	}
	createCode := ""
	if so.createCode != nil {
		createCode = strings.TrimSpace(*so.createCode)
	}
	policy, policyErr := api.NetworkCreationPolicy()
	usedSaved := false
	if policyErr == nil && policy.Mode == protocol.NetworkCreationCode && createCode == "" {
		d.mu.Lock()
		saved, ok := d.cfg.SavedCreateCode(serverAddr)
		d.mu.Unlock()
		if ok && saved.Code != "" && saved.UpdatedAt == policy.UpdatedAt {
			createCode = saved.Code
			usedSaved = true
		} else {
			return protocol.CreateNetworkResp{}, errors.New("该服务器要求创建验证码，请重新输入")
		}
	}
	dnsLabel := ""
	if so.dnsLabel != nil {
		dnsLabel = *so.dnsLabel
	}
	dnsEnabled := so.dnsEnabled != nil && *so.dnsEnabled
	d.mu.Lock()
	publicKey := d.publicKeyLocked()
	deviceID := d.cfg.DeviceID
	d.mu.Unlock()
	resp, err := api.CreateNetwork(publicKey, deviceID, name, subnet, approvalRequired, desc, so.tags, vis, so.allowOverlap, createCode, dnsLabel, dnsEnabled)
	if err != nil {
		var se *httpStatusErr
		if usedSaved && errors.As(err, &se) && se.code == http.StatusUnauthorized {
			d.mu.Lock()
			if d.cfg.ClearSavedCreateCode(serverAddr) {
				_ = d.save()
			}
			d.mu.Unlock()
		}
		return resp, err
	}
	if policyErr == nil && policy.Mode == protocol.NetworkCreationCode && createCode != "" {
		d.mu.Lock()
		if d.cfg.SetSavedCreateCode(serverAddr, createCode, policy.UpdatedAt) {
			if err := d.save(); err != nil {
				log.Printf("save remembered create code %s: %v", serverAddr, err)
			}
		}
		d.mu.Unlock()
	}
	d.mu.Lock()
	if err := d.attachWithIdentity(resp.NetworkID, name, resp.NodeID, resp.IP, resp.Token, resp.PairingCode, resp.Subnet, true, serverAddr, resp.SnetServID); err != nil {
		d.mu.Unlock()
		return resp, err
	}
	resp.Link = d.inviteLinkLocked(resp.NetworkID, resp.PairingCode, name)
	d.mu.Unlock()
	// Post-create reconciliation and relay-capability reporting can block on
	// the coordination server. Do them after the HTTP response has had time to
	// flush, otherwise a slow server makes the client's create request appear
	// to time out even though the network was created.
	go d.finishCreateAsync(resp.NetworkID)
	return resp, nil
}

// finishCreateAsync performs the non-critical server reconciliation after a
// network has been created locally. It intentionally runs outside the create
// request's critical path.
func (d *Daemon) finishCreateAsync(nid string) {
	time.Sleep(100 * time.Millisecond)
	d.mu.Lock()
	exists := d.cfg.Networks[nid] != nil
	d.mu.Unlock()
	if !exists {
		return
	}
	d.reconcileOwnershipAsync(nid)
	d.publishRelayCapabilityAsync()
}

// Join joins an existing network by nid + pairing code.
func (d *Daemon) Join(serverAddr string, port int, nid, code string) (protocol.JoinResp, error) {
	d.provisionMu.Lock()
	defer d.provisionMu.Unlock()

	d.mu.Lock()
	if strings.TrimSpace(serverAddr) == "" {
		serverAddr = constants.DefaultServer
	} else {
		serverAddr = normalizeServer(serverAddr)
	}
	if err := d.ensureKeys(port); err != nil {
		d.mu.Unlock()
		return protocol.JoinResp{}, err
	}
	api, err := d.apiForServerLocked(serverAddr)
	d.mu.Unlock()
	if err != nil {
		return protocol.JoinResp{}, err
	}
	if err := d.ensureDeviceIDUnique(api); err != nil {
		return protocol.JoinResp{}, err
	}
	d.mu.Lock()
	publicKey := d.publicKeyLocked()
	deviceID := d.cfg.DeviceID
	d.mu.Unlock()
	resp, err := api.Join(nid, code, publicKey, deviceID)
	if err != nil {
		return resp, err
	}
	if resp.Status == "pending" {
		d.mu.Lock()
		defer d.mu.Unlock()
		if _, ok := d.cfg.Networks[resp.NetworkID]; ok {
			return resp, fmt.Errorf("本机已加入网络 %s", resp.NetworkID)
		}
		return resp, d.registerPendingLocked(resp, serverAddr)
	}
	d.mu.Lock()
	if _, ok := d.cfg.Networks[resp.NetworkID]; ok {
		d.mu.Unlock()
		return resp, fmt.Errorf("本机已加入网络 %s", resp.NetworkID)
	}
	err = d.attachWithIdentity(resp.NetworkID, resp.Name, resp.NodeID, resp.IP, resp.Token, "", resp.Subnet, false, serverAddr, resp.SnetServID)
	d.mu.Unlock()
	if err != nil {
		return resp, err
	}
	d.reconcileOwnershipAsync(resp.NetworkID)
	// Tell the server whether this device can act as a relay gateway, so a
	// route delegated to it can become active.
	d.publishRelayCapabilityAsync()
	return resp, nil
}

func (d *Daemon) registerPendingLocked(resp protocol.JoinResp, snetServURL ...string) error {
	if d.cfg.PendingJoins == nil {
		d.cfg.PendingJoins = map[string]*PendingJoin{}
	}
	pj := &PendingJoin{
		PendingID: resp.PendingID,
		NetworkID: resp.NetworkID,
		Name:      resp.Name,
		Code:      "",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Status:    "pending",
	}
	if len(snetServURL) > 0 {
		pj.SnetServURL = normalizeServer(snetServURL[0])
	}
	d.cfg.PendingJoins[resp.PendingID] = pj
	if err := d.save(); err != nil {
		return err
	}
	d.startPendingLoopLocked(resp.PendingID)
	return nil
}

func (d *Daemon) startPendingLoopLocked(pendingID string) {
	if _, ok := d.pendingRuns[pendingID]; ok {
		return
	}
	stop := make(chan struct{})
	d.pendingRuns[pendingID] = stop
	go d.pendingLoop(pendingID, stop)
}

// pendingPollInterval controls how often a pending join is re-checked.
var pendingPollInterval = 3 * time.Second

// pendingLoop polls an awaiting-approval join until it is approved (then
// joins), denied, or expires. It also resumes after daemon restarts.
func (d *Daemon) pendingLoop(pendingID string, stop chan struct{}) {
	ticker := time.NewTicker(pendingPollInterval)
	defer ticker.Stop()
	timeoutStreak := 0
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		d.mu.Lock()
		pj := d.cfg.PendingJoins[pendingID]
		if pj == nil {
			delete(d.pendingRuns, pendingID)
			d.mu.Unlock()
			return
		}
		server := pj.SnetServURL
		if strings.TrimSpace(server) == "" {
			server = constants.DefaultServer
		}
		api, apiErr := d.apiForServerLocked(server)
		d.mu.Unlock()
		if apiErr != nil {
			log.Printf("pending %s: %v", pendingID, apiErr)
			continue
		}

		// Poll without holding d.mu so a slow server never stalls the UI.
		status, err := api.PendingJoinStatus(pendingID)
		if err != nil {
			log.Printf("pending %s: %v", pendingID, err)
			if isTimeoutError(err) {
				timeoutStreak++
				if timeoutStreak >= 3 {
					d.mu.Lock()
					if cur := d.cfg.PendingJoins[pendingID]; cur != nil && cur.Err == "" {
						name := cur.Name
						if name == "" {
							name = cur.NetworkID
						}
						cur.Err = fmt.Sprintf("等待审批的网络「%s」所在的服务器 %s 不可达，请检查网络或联系网络创建者。", name, server)
						_ = d.save()
					}
					d.mu.Unlock()
				}
			} else {
				timeoutStreak = 0
			}
			continue
		}
		timeoutStreak = 0

		d.mu.Lock()
		if d.cfg.PendingJoins[pendingID] == nil {
			d.mu.Unlock()
			return
		}
		if cur := d.cfg.PendingJoins[pendingID]; strings.HasPrefix(cur.Err, "等待审批的网络") {
			cur.Err = ""
			_ = d.save()
		}
		switch status.Status {
		case "approved":
			err := d.attachWithIdentity(status.NetworkID, pj.Name, status.NodeID, status.IP, status.Token, pj.Code, status.Subnet, false, pj.SnetServURL, status.SnetServID)
			if err != nil {
				log.Printf("join approved %s: %v", pendingID, err)
				d.mu.Unlock()
				return
			}
			delete(d.cfg.PendingJoins, pendingID)
			delete(d.pendingRuns, pendingID)
			_ = d.save()
			d.mu.Unlock()
			name := pj.Name
			if name == "" {
				name = status.Name
			}
			d.emitNetworkJoinResult(status.NetworkID, name, pendingID, "approved", "")
			d.reconcileOwnershipAsync(status.NetworkID)
			// Report the relay gateway capability for the newly joined network.
			d.publishRelayCapabilityAsync()
			log.Printf("pending %s approved, joined %s", pendingID, status.NetworkID)
			return
		case "denied":
			pj.Status = "denied"
			pj.Err = "创建者已拒绝加入请求"
			_ = d.save()
			d.mu.Unlock()
			d.emitNetworkJoinResult(pj.NetworkID, pj.Name, pendingID, "denied", pj.Err)
			log.Printf("pending %s denied", pendingID)
			return
		case "gone":
			delete(d.cfg.PendingJoins, pendingID)
			delete(d.pendingRuns, pendingID)
			pj.Status = "denied"
			pj.Err = "加入请求已过期"
			_ = d.save()
			d.mu.Unlock()
			d.emitNetworkJoinResult(pj.NetworkID, pj.Name, pendingID, "expired", pj.Err)
			return
		}
		d.mu.Unlock()
	}
}

// CancelPending stops waiting for approval and drops the pending request.
func (d *Daemon) CancelPending(pendingID string) error {
	d.mu.Lock()
	pj := d.cfg.PendingJoins[pendingID]
	if pj == nil {
		d.mu.Unlock()
		return fmt.Errorf("待批准请求 %s 未找到", pendingID)
	}
	server := pj.SnetServURL
	if strings.TrimSpace(server) == "" {
		server = constants.DefaultServer
	}
	deviceID := d.cfg.DeviceID
	api, apiErr := d.apiForServerLocked(server)
	d.mu.Unlock()
	if apiErr != nil {
		return fmt.Errorf("取消加入请求失败: %w", apiErr)
	}
	if err := api.CancelPending(pendingID, deviceID); err != nil {
		var se *httpStatusErr
		// 404 means the server already removed/approved it; local cleanup can
		// still proceed. Any other error must be surfaced so the user can retry.
		if !errors.As(err, &se) || (se.code != 404 && se.code != 401) {
			return fmt.Errorf("取消加入请求失败: %w", err)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg.PendingJoins[pendingID] == nil {
		return nil
	}
	if stop := d.pendingRuns[pendingID]; stop != nil {
		close(stop)
		delete(d.pendingRuns, pendingID)
	}
	delete(d.cfg.PendingJoins, pendingID)
	return d.save()
}

// attach stores a joined network and brings it up.
func (d *Daemon) attach(nid, name, nodeID, ip, token, pairingCode, subnet string, owner bool, snetServURL ...string) error {
	if len(snetServURL) > 0 {
		return d.attachWithIdentity(nid, name, nodeID, ip, token, pairingCode, subnet, owner, snetServURL[0], "")
	}
	return d.attachWithIdentity(nid, name, nodeID, ip, token, pairingCode, subnet, owner, "", "")
}

func (d *Daemon) attachWithIdentity(nid, name, nodeID, ip, token, pairingCode, subnet string, owner bool, snetServURL, snetServID string) error {
	if subnet == "" {
		subnet = defaultSubnet
	}
	if err := checkLANConflict(subnet); err != nil {
		return err
	}
	// Duplicate virtual subnets are allowed across networks on the server.
	// On this device only one of a conflicting pair may be active: like
	// Android's single-network rule, attaching a conflicting network switches
	// to it and deactivates the network it collides with.
	if !d.singleActiveNetwork {
		for other, oc := range d.cfg.Networks {
			if other == nid || !oc.Active || !subnetsOverlap(subnet, oc.Subnet) {
				continue
			}
			if rt := d.nets[other]; rt != nil {
				rt.shutdown()
				delete(d.nets, other)
			}
			oc.Active = false
			d.netErrs[other] = fmt.Sprintf("网段 %s 与新启用网络冲突，已自动停用", oc.Subnet)
			log.Printf("network %s: subnet %s conflicts with new network %s; deactivated", other, oc.Subnet, nid)
		}
	}
	if d.cfg.Networks == nil {
		d.cfg.Networks = map[string]*NetworkCfg{}
	}
	nc := &NetworkCfg{
		Name:        name,
		NodeID:      nodeID,
		IP:          ip,
		Token:       token,
		PairingCode: pairingCode,
		Subnet:      subnet,
		Port:        0,
		Active:      true,
		Owner:       owner,
		JoinedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if strings.TrimSpace(snetServURL) != "" {
		nc.SnetServURL = normalizeServer(snetServURL)
	}
	if strings.TrimSpace(snetServID) != "" {
		nc.SnetServID = strings.TrimSpace(snetServID)
	}
	if existing, ok := d.cfg.Networks[nid]; ok && existing.Name != "" && name == "" {
		nc.Name = existing.Name
	}
	d.cfg.Networks[nid] = nc
	if d.singleActiveNetwork {
		d.enforceSingleActiveLocked(nid)
	}
	if err := d.save(); err != nil {
		return err
	}
	if d.cfg.RelayAllowed() {
		d.applyRelayGatewayLocked()
	}
	if err := d.bringUp(nid); err != nil {
		log.Printf("bring up %s: %v", nid, err)
	}
	return nil
}

// reconcileOwnership migrates legacy networks: registers this device, binds
// its own node, and claims ownerless networks. Errors are non-fatal.
func (d *Daemon) reconcileOwnership(nid string) {
	nc := d.cfg.Networks[nid]
	if nc == nil {
		return
	}
	api, _, err := d.apiForNetworkLocked(nid)
	if err != nil {
		return
	}
	if err := api.RegisterDeviceWithCapabilities(d.cfg.DeviceID, d.publicKeyLocked(), d.hostnameLocked(), d.capabilities()); err != nil {
		log.Printf("register device: %v", err)
	}
	if err := api.SetNodeDevice(nid, nc.NodeID, nc.Token, d.cfg.DeviceID); err != nil {
		log.Printf("bind node device: %v", err)
	}
	if err := api.ClaimNetwork(nid, nc.Token, d.cfg.DeviceID); err == nil {
		nc.Owner = true
		if err := d.save(); err != nil {
			log.Printf("save owner flag: %v", err)
		}
	}
	server := d.serverForConfigLocked(nc)
	if (d.cfg.RecoveryTokens == nil || d.cfg.RecoveryTokens[server] == "") && nc.Token != "" {
		d.ensureRecoveryTokenLocked(nc)
	}
}

// ensureRecoveryTokenLocked obtains the device-scoped recovery token using a
// node token this device already holds, then persists it in both the config
// and device.id so it survives local config loss. Errors are non-fatal.
func (d *Daemon) ensureRecoveryTokenLocked(nc *NetworkCfg) {
	if nc == nil || nc.Token == "" || d.cfg.DeviceID == "" {
		return
	}
	server := d.serverForConfigLocked(nc)
	if d.cfg.RecoveryTokens != nil && d.cfg.RecoveryTokens[server] != "" {
		return
	}
	api, err := d.apiForServerLocked(server)
	if err != nil {
		log.Printf("ensure recovery token: %v", err)
		return
	}
	token, err := api.EnsureRecoveryToken(d.cfg.DeviceID, nc.Token)
	if err != nil {
		log.Printf("ensure recovery token: %v", err)
		return
	}
	if token == "" {
		return
	}
	if d.cfg.RecoveryTokens == nil {
		d.cfg.RecoveryTokens = make(map[string]string)
	}
	d.cfg.RecoveryTokens[server] = token
	if d.cfg.RecoveryToken == "" {
		d.cfg.RecoveryToken = token
		if err := SaveDeviceKeypair(d.deviceIDFile, d.cfg.DeviceID, d.cfg.PrivateKey, token); err != nil {
			log.Printf("ensure recovery token: persist: %v", err)
		}
	}
	if err := d.save(); err != nil {
		log.Printf("ensure recovery token: save config: %v", err)
	}
}

// ensureDeviceIDUnique verifies with the server that a freshly generated
// identity is unused. A 400 collision response triggers regeneration and a
// retry; every other error is returned to the caller so a network is never
// created under an unverified fresh identity. The HTTP call runs without d.mu.
func (d *Daemon) ensureDeviceIDUnique(api *apiClient) error {
	d.mu.Lock()
	fresh := d.deviceIDFresh
	deviceID := d.cfg.DeviceID
	d.mu.Unlock()
	if !fresh || deviceID == "" {
		return nil
	}
	for attempt := 0; attempt < 8; attempt++ {
		d.mu.Lock()
		if !d.deviceIDFresh {
			d.mu.Unlock()
			return nil
		}
		deviceID = d.cfg.DeviceID
		pub := d.publicKeyLocked()
		hostname := d.hostnameLocked()
		d.mu.Unlock()
		err := api.RegisterDeviceFreshWithCapabilities(deviceID, pub, hostname, d.capabilities())
		if err == nil {
			d.mu.Lock()
			if d.cfg.DeviceID == deviceID {
				d.deviceIDFresh = false
			}
			d.mu.Unlock()
			return nil
		}
		var se *httpStatusErr
		if !errors.As(err, &se) || se.code != http.StatusBadRequest || !strings.Contains(se.msg, "deviceId") {
			return err
		}
		id, genErr := deviceIDGen()
		if genErr != nil {
			return genErr
		}
		if !validDeviceID(id) {
			continue
		}
		d.mu.Lock()
		if d.cfg.DeviceID != deviceID {
			d.mu.Unlock()
			continue
		}
		d.cfg.DeviceID = id
		var saveErr error
		if d.deviceIDFile != "" {
			if err := SaveDeviceKeypair(d.deviceIDFile, id, d.cfg.PrivateKey, d.cfg.RecoveryToken); err != nil {
				saveErr = err
			}
		}
		if saveErr == nil {
			saveErr = d.save()
		}
		d.mu.Unlock()
		if saveErr != nil {
			return saveErr
		}
	}
	return fmt.Errorf("could not allocate a unique device id")
}

// Start resumes from persisted state (tunnels + poll loops) for every active
// network, then reconciles device ownership for legacy networks.
func (d *Daemon) Start() error {
	d.mu.Lock()
	if d.started {
		// Android reuses the daemon across VPN restarts. Restore tunnels for
		// the new TUN fd (if any) without launching duplicate background loops.
		d.bringUpAllLocked()
		d.mu.Unlock()
		return nil
	}

	// Local-only initialization: identity, keys, config, dial pinning. All
	// server I/O and tunnel bring-up happen after Start returns, so the ctl
	// API can listen immediately even when the coordination server is slow.
	if err := d.ensureDeviceIdentityLocked(); err != nil {
		d.mu.Unlock()
		return err
	}
	if d.cfg.PrivateKey == "" {
		priv, _, err := GenerateKeyPair()
		if err != nil {
			d.mu.Unlock()
			return err
		}
		d.cfg.PrivateKey = b64ToHex(priv)
		if d.deviceIDFile != "" {
			if err := SaveDeviceKeypair(d.deviceIDFile, d.cfg.DeviceID, d.cfg.PrivateKey, d.cfg.RecoveryToken); err != nil {
				d.mu.Unlock()
				return err
			}
		}
		if err := d.save(); err != nil {
			d.mu.Unlock()
			return err
		}
	}
	// Seed server dial pinning so the control plane can run without DNS. The
	// explicit DefaultServerIP overrides the official server's dial address;
	// per-network SnetServIP does the same for other servers. The URL hostname
	// stays intact for TLS SNI and certificate verification.
	if d.cfg.DefaultServerIP != "" {
		setServerDialIP(constants.DefaultServer, d.cfg.DefaultServerIP)
	}
	for _, nc := range d.cfg.Networks {
		if nc.SnetServIP != "" {
			setServerDialIP(serverForConfig(nc), nc.SnetServIP)
		}
	}
	d.started = true
	d.starting = true
	d.mu.Unlock()

	d.applySSHGateway()
	startPlatformFileTransferFirewall()
	go d.fileTransferMaintenanceLoop()
	go d.notificationLoop()
	go d.startNetworks()
	return nil
}

// startNetworks performs the local tunnel/routing startup off the ctl request
// path. Every coordination-server call is scheduled asynchronously and never
// runs while d.mu is held.
func (d *Daemon) startNetworks() {
	startedAt := time.Now()
	cleanupLegacyPersistentRoutes()
	d.mu.Lock()
	d.applyRelayGatewayLocked()
	d.applyLANNATLocked()
	active := make([]string, 0, len(d.cfg.Networks))
	inactive := make([]string, 0, len(d.cfg.Networks))
	for nid, nc := range d.cfg.Networks {
		if nc == nil {
			continue
		}
		if nc.Active {
			active = append(active, nid)
		} else {
			inactive = append(inactive, nid)
		}
	}
	sort.Strings(active)
	sort.Strings(inactive)
	pending := make([]string, 0, len(d.cfg.PendingJoins))
	for pid := range d.cfg.PendingJoins {
		pending = append(pending, pid)
	}
	sort.Strings(pending)
	d.mu.Unlock()

	for _, nid := range active {
		d.mu.Lock()
		nc := d.cfg.Networks[nid]
		if nc == nil || !nc.Active {
			d.mu.Unlock()
			continue
		}
		if d.nets[nid] == nil {
			if err := d.bringUp(nid); err != nil {
				log.Printf("start network %s: %v", nid, err)
			}
		}
		d.mu.Unlock()
	}
	for _, pid := range pending {
		d.mu.Lock()
		d.startPendingLoopLocked(pid)
		d.mu.Unlock()
	}

	d.mu.Lock()
	if d.cfg.KeyRotationDays > 0 {
		d.startKeyRotationLocked()
	}
	d.nat.start()
	d.starting = false
	d.mu.Unlock()

	go d.relayCapabilityHeartbeat()
	// Reconcile membership/token state first, then run token-dependent server
	// work. Running ping/ownership probes concurrently with token sync caused
	// live networks to look deleted when an old token raced a rotation.
	go func() {
		if err := d.SyncNetworks(); err != nil {
			log.Printf("startup sync networks: %v", err)
		}
		d.reconcileFileTransfersOnStartup(active)
		for _, nid := range active {
			d.reconcileOwnershipAsync(nid)
			d.publishLocalEndpointAsync(nid)
		}
		for _, nid := range inactive {
			d.ensureRecoveryTokenAsync(nid)
		}
		d.pingAllServerStates()
		d.publishDeviceNameAsync()
		d.publishRelayCapabilityAsync()
	}()
	log.Printf("snetd startup: local networks ready in %s (%d active)", time.Since(startedAt).Round(time.Millisecond), len(active))
}

// reconcileOwnershipAsync is the off-lock startup version of reconcileOwnership.
func (d *Daemon) reconcileOwnershipAsync(nid string) {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return
	}
	api, _, err := d.apiForNetworkLocked(nid)
	deviceID := d.cfg.DeviceID
	pub := d.publicKeyLocked()
	hostname := d.hostnameLocked()
	nodeID, token := nc.NodeID, nc.Token
	d.mu.Unlock()
	if err != nil {
		log.Printf("reconcile ownership %s: %v", nid, err)
		return
	}
	if err := api.RegisterDeviceWithCapabilities(deviceID, pub, hostname, d.capabilities()); err != nil {
		log.Printf("register device: %v", err)
	}
	if err := api.SetNodeDevice(nid, nodeID, token, deviceID); err != nil {
		log.Printf("bind node device: %v", err)
	}
	if err := api.ClaimNetwork(nid, token, deviceID); err == nil {
		d.mu.Lock()
		if cur := d.cfg.Networks[nid]; cur != nil && cur.Token == token && !cur.Owner {
			cur.Owner = true
			if saveErr := d.save(); saveErr != nil {
				log.Printf("save owner flag: %v", saveErr)
			}
		}
		d.mu.Unlock()
	}
	d.ensureRecoveryTokenAsync(nid)
}

// ensureRecoveryTokenAsync obtains a recovery token without holding d.mu
// across the network request.
func (d *Daemon) ensureRecoveryTokenAsync(nid string) {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil || nc.Token == "" || d.cfg.DeviceID == "" {
		d.mu.Unlock()
		return
	}
	server := d.serverForConfigLocked(nc)
	if d.cfg.RecoveryTokens != nil && d.cfg.RecoveryTokens[server] != "" {
		d.mu.Unlock()
		return
	}
	api, err := d.apiForServerLocked(server)
	deviceID, token := d.cfg.DeviceID, nc.Token
	d.mu.Unlock()
	if err != nil {
		log.Printf("ensure recovery token: %v", err)
		return
	}
	recovery, err := api.EnsureRecoveryToken(deviceID, token)
	if err != nil {
		log.Printf("ensure recovery token: %v", err)
		return
	}
	if recovery == "" {
		return
	}
	d.mu.Lock()
	if d.cfg.RecoveryTokens == nil {
		d.cfg.RecoveryTokens = make(map[string]string)
	}
	d.cfg.RecoveryTokens[server] = recovery
	first := d.cfg.RecoveryToken == ""
	if first {
		d.cfg.RecoveryToken = recovery
	}
	deviceKey := d.cfg.PrivateKey
	if first && d.deviceIDFile != "" {
		if err := SaveDeviceKeypair(d.deviceIDFile, deviceID, deviceKey, recovery); err != nil {
			log.Printf("ensure recovery token: persist: %v", err)
		}
	}
	if err := d.save(); err != nil {
		log.Printf("ensure recovery token: save config: %v", err)
	}
	d.mu.Unlock()
}

// SyncNetworks fetches this device's historical memberships from the server
// and reconstructs the local config. It is used after a reinstall where the
// device identity survived but the local config (networks/tokens) was lost.
// A successful response is authoritative: memberships the server no longer
// returns are removed locally. Errors are logged by the caller and never
// delete local state.
func (d *Daemon) SyncNetworks() error {
	d.syncMu.Lock()
	defer d.syncMu.Unlock()

	d.mu.Lock()
	deviceID := d.cfg.DeviceID
	localBefore := make(map[string]struct{}, len(d.cfg.Networks))
	groups := make(map[string][]string)
	localServers := make(map[string]string)
	tokens := make(map[string]string, len(d.cfg.RecoveryTokens)+1)
	for server, token := range d.cfg.RecoveryTokens {
		tokens[normalizeServer(server)] = token
	}
	if d.cfg.RecoveryToken != "" {
		if _, ok := tokens[constants.DefaultServer]; !ok {
			tokens[constants.DefaultServer] = d.cfg.RecoveryToken
		}
	}
	for nid, nc := range d.cfg.Networks {
		localBefore[nid] = struct{}{}
		server := d.serverForConfigLocked(nc)
		localServers[nid] = server
		groups[server] = append(groups[server], nid)
	}
	// Every server with a recovery token must be synced, even when other
	// local networks still exist. Otherwise losing one network on server A
	// is permanent as long as a network on server B remains in config.
	for server := range tokens {
		if _, ok := groups[server]; !ok {
			groups[server] = nil
		}
	}
	d.mu.Unlock()
	if deviceID == "" {
		return nil
	}

	type syncResult struct {
		server  string
		details []protocol.DeviceNetworkDetail
	}
	results := make([]syncResult, 0, len(groups))
	syncOK := make(map[string]bool, len(groups))
	for server, known := range groups {
		recoveryToken := tokens[server]
		if recoveryToken == "" {
			continue
		}
		api, err := d.apiForServerLocked(server)
		if err != nil {
			log.Printf("sync networks: %v", err)
			continue
		}
		knownCopy := append([]string(nil), known...)
		details, err := api.DeviceNetworks(deviceID, recoveryToken, knownCopy)
		if err != nil {
			// One stale recovery token must not prevent other servers from
			// restoring their memberships. A failed fetch is NOT proof that
			// local networks on this server are gone; keep them untouched.
			log.Printf("sync networks: fetch device networks from %s: %v", server, err)
			continue
		}
		syncOK[server] = true
		d.mu.Lock()
		pub := d.publicKeyLocked()
		hostname := d.hostnameLocked()
		d.mu.Unlock()
		if err := api.RegisterDeviceWithCapabilities(deviceID, pub, hostname, d.capabilities()); err != nil {
			log.Printf("sync networks: register device on %s: %v", server, err)
		}
		results = append(results, syncResult{server: server, details: details})
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.cfg.Networks == nil {
		d.cfg.Networks = map[string]*NetworkCfg{}
	}
	pub := d.publicKeyLocked()
	synced, updated := 0, false
	seen := make(map[string]struct{})
	var removeCandidates []struct {
		nid, server, token, nodeID string
	}
	type syncOp struct {
		kind, server, nid, nodeID, token string
	}
	var postOps []syncOp

	for _, result := range results {
		for _, detail := range result.details {
			nid := detail.Network.ID
			if nid == "" {
				continue
			}
			seen[nid] = struct{}{}
			targetServer := result.server
			if canonical := normalizeServer(strings.TrimSpace(detail.SnetServURL)); canonical != "" {
				targetServer = canonical
			}
			detail.SnetServURL = targetServer
			if targetServer != result.server {
				if d.cfg.RecoveryTokens != nil {
					for key, token := range d.cfg.RecoveryTokens {
						if normalizeServer(key) != result.server {
							continue
						}
						if token != "" && d.cfg.RecoveryTokens[targetServer] == "" {
							d.cfg.RecoveryTokens[targetServer] = token
						}
						delete(d.cfg.RecoveryTokens, key)
						updated = true
					}
				}
				if result.server == constants.DefaultServer && d.cfg.RecoveryToken != "" {
					if d.cfg.RecoveryTokens == nil {
						d.cfg.RecoveryTokens = make(map[string]string)
					}
					if d.cfg.RecoveryTokens[targetServer] == "" {
						d.cfg.RecoveryTokens[targetServer] = d.cfg.RecoveryToken
					}
					updated = true
				}
			}

			if existing := d.cfg.Networks[nid]; existing != nil {
				if normalizeServer(existing.SnetServURL) != targetServer {
					existing.SnetServURL = targetServer
					existing.SnetServIP = ""
					updated = true
					if d.serverState != nil {
						delete(d.serverState, nid)
					}
				}
				if detail.SnetServID != "" && existing.SnetServID != detail.SnetServID {
					existing.SnetServID = detail.SnetServID
					updated = true
				}
				if existing.PlanID != detail.PlanID || existing.PlanName != detail.PlanName || existing.PlanExpiresAt != detail.PlanExpiresAt {
					existing.PlanID = detail.PlanID
					existing.PlanName = detail.PlanName
					existing.PlanExpiresAt = detail.PlanExpiresAt
					updated = true
				}
				if detail.Token != "" && existing.Token != detail.Token {
					existing.Token = detail.Token
					updated = true
					if d.serverState != nil {
						delete(d.serverState, nid)
					}
					if rt := d.nets[nid]; rt != nil && rt.path != nil {
						rt.path.SetToken(existing.Token)
					}
				}
				if existing.Owner != detail.Owner {
					existing.Owner = detail.Owner
					updated = true
					if d.serverState != nil {
						delete(d.serverState, nid)
					}
				}
				tok := detail.Token
				if tok == "" {
					tok = existing.Token
				}
				if detail.PublicKey != "" && detail.PublicKey != pub && tok != "" {
					postOps = append(postOps, syncOp{kind: "pubkey", server: result.server, nid: nid, nodeID: detail.NodeID, token: tok})
				}
				continue
			}

			if detail.PublicKey != "" && detail.PublicKey != pub && detail.Token != "" {
				postOps = append(postOps, syncOp{kind: "pubkey", server: result.server, nid: nid, nodeID: detail.NodeID, token: detail.Token})
			}
			active := true
			for other, oc := range d.cfg.Networks {
				if other != nid && subnetsOverlap(detail.Subnet, oc.Subnet) {
					log.Printf("sync networks: subnet %s overlaps with %s (%s), restoring %s inactive", detail.Subnet, other, oc.Subnet, nid)
					active = false
					break
				}
			}
			nc := &NetworkCfg{
				Name:          detail.Name,
				NodeID:        detail.NodeID,
				IP:            detail.IP,
				Token:         detail.Token,
				Subnet:        detail.Subnet,
				Port:          0,
				Active:        active,
				Owner:         detail.Owner,
				JoinedAt:      time.Now().UTC().Format(time.RFC3339),
				SnetServURL:   targetServer,
				SnetServID:    detail.SnetServID,
				PlanID:        detail.PlanID,
				PlanName:      detail.PlanName,
				PlanExpiresAt: detail.PlanExpiresAt,
			}
			d.cfg.Networks[nid] = nc
			postOps = append(postOps, syncOp{kind: "setnode", server: result.server, nid: nid, nodeID: detail.NodeID, token: detail.Token})
			if detail.Owner {
				postOps = append(postOps, syncOp{kind: "claim", server: result.server, nid: nid, nodeID: detail.NodeID, token: detail.Token})
			}
			synced++
		}
	}

	for nid, nc := range d.cfg.Networks {
		if _, ok := seen[nid]; ok {
			continue
		}
		if _, existed := localBefore[nid]; !existed {
			continue
		}
		server := localServers[nid]
		if server == "" {
			server = constants.DefaultServer
		}
		if !syncOK[server] {
			// Fetch failed or no recovery token for this server: keep local
			// state. Only an authoritative DeviceNetworks answer may remove it.
			continue
		}
		removeCandidates = append(removeCandidates, struct {
			nid, server, token, nodeID string
		}{nid: nid, server: server, token: nc.Token, nodeID: nc.NodeID})
	}

	// Network mutations and probes must run without d.mu so a slow server
	// cannot stall /ctl/status while startup sync is in flight.
	d.mu.Unlock()
	for _, op := range postOps {
		api, err := d.apiForServerLocked(op.server)
		if err != nil {
			log.Printf("sync networks: %v", err)
			continue
		}
		switch op.kind {
		case "pubkey":
			if err := api.UpdateNodePublicKeyByToken(op.nid, op.nodeID, op.token, pub); err != nil {
				log.Printf("sync networks: update public key %s on %s: %v", op.nid, op.server, err)
			}
		case "setnode":
			if err := api.SetNodeDevice(op.nid, op.nodeID, op.token, deviceID); err != nil {
				log.Printf("sync networks: bind node device %s on %s: %v", op.nid, op.server, err)
			}
		case "claim":
			if err := api.ClaimNetwork(op.nid, op.token, deviceID); err != nil {
				log.Printf("sync networks: claim %s on %s: %v", op.nid, op.server, err)
			}
		}
	}
	removed := 0
	for _, candidate := range removeCandidates {
		d.mu.Lock()
		cur := d.cfg.Networks[candidate.nid]
		if cur == nil || cur.Token != candidate.token {
			d.mu.Unlock()
			continue
		}
		if curServer := d.serverForConfigLocked(cur); curServer != candidate.server {
			d.mu.Unlock()
			continue
		}
		log.Printf("sync networks: removing local network %s absent from device sync on %s", candidate.nid, candidate.server)
		d.leaveLocked(candidate.nid)
		delete(d.cfg.Networks, candidate.nid)
		if d.serverState != nil {
			delete(d.serverState, candidate.nid)
		}
		removed++
		d.mu.Unlock()
	}
	d.mu.Lock()

	if synced > 0 || updated || removed > 0 {
		if err := d.save(); err != nil {
			log.Printf("sync networks: save: %v", err)
		}
	}
	for nid, nc := range d.cfg.Networks {
		if nc.Active && d.nets[nid] == nil {
			if err := d.bringUp(nid); err != nil {
				log.Printf("sync networks: bring up %s: %v", nid, err)
			}
		}
	}
	if synced > 0 {
		log.Printf("sync networks: restored %d network(s)", synced)
	}
	return nil
}

// stopAllNetworksLocked closes every live tunnel while keeping the configured
// networks and their Active intent. Caller must hold d.mu.
func (d *Daemon) stopAllNetworksLocked() {
	for nid, rt := range d.nets {
		rt.shutdown()
		delete(d.nets, nid)
	}
	d.refreshOpenWRTInputRulesLocked()
}

// BringUpActive brings up tunnels for all active networks. Used on Android
// when the TUN fd becomes available after the daemon was already created.
func (d *Daemon) BringUpActive() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for nid, nc := range d.cfg.Networks {
		if nc.Active && d.nets[nid] == nil {
			if err := d.bringUp(nid); err != nil {
				log.Printf("bring up active %s: %v", nid, err)
			}
		}
	}
}

func (d *Daemon) bringUp(nid string) error {
	nc := d.cfg.Networks[nid]
	if nc == nil {
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	// Clean up routes from the old tunnel before closing it.
	if rt := d.nets[nid]; rt != nil {
		rt.shutdown()
		delete(d.nets, nid)
	}
	// Duplicate virtual subnets are allowed on the server, but this device
	// must not run two overlapping networks at once (the OS routes would
	// collide). Android's single-active rule already covers the global case.
	if !d.singleActiveNetwork {
		for other, oc := range d.cfg.Networks {
			if other == nid || !oc.Active || d.nets[other] == nil {
				continue
			}
			if subnetsOverlap(nc.Subnet, oc.Subnet) {
				err := fmt.Errorf("网段 %s 与在线网络 %s（%s）冲突，已暂停", nc.Subnet, other, oc.Subnet)
				d.netErrs[nid] = err.Error()
				return err
			}
		}
	}
	// A persisted port can collide with another network's reserved port or
	// with a non-Snet process. Re-pick instead of failing every retry on the
	// same stale port; each network needs its own local WireGuard UDP socket.
	if nc.Port == 0 || d.portOwnedByOtherLocked(nid, nc.Port) || !portFree(nc.Port) {
		oldPort := nc.Port
		p, err := d.pickPortLocked(nid)
		if err != nil {
			d.netErrs[nid] = err.Error()
			d.scheduleRetryLocked(nid)
			return fmt.Errorf("pick port: %w", err)
		}
		nc.Port = p
		if oldPort != 0 {
			d.nat.unclaim(oldPort)
			d.nat.unclaimDirect(oldPort)
		}
		if err := d.save(); err != nil {
			log.Printf("save port %d for %s: %v", p, nid, err)
		}
	}
	var t *Tunnel
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		t, err = createTunnelForPlatform(d.androidTunFD, d.cfg.PrivateKey, nc.IP, nc.Port, protocol.DefaultMTU, nid)
		if err == nil {
			break
		}
		if !isPortInUseError(err) {
			break
		}
		// Another process raced us for the port after the preflight check.
		// Never retry the same port: Windows may report it free to a plain
		// IPv4 probe while the WireGuard dual-stack bind still fails.
		oldPort := nc.Port
		p, pickErr := d.pickPortLocked(nid, oldPort)
		if pickErr != nil {
			break
		}
		nc.Port = p
		d.nat.unclaim(oldPort)
		d.nat.unclaimDirect(oldPort)
		if saveErr := d.save(); saveErr != nil {
			log.Printf("save port %d for %s: %v", p, nid, saveErr)
		}
	}
	if err != nil {
		d.netErrs[nid] = err.Error()
		d.scheduleRetryLocked(nid)
		return fmt.Errorf("tunnel: %w", err)
	}
	delete(d.netErrs, nid)
	rt := &netRuntime{
		tun:        t,
		peerDirect: make(map[string]*peerDirect),
		peerIDs:    make(map[string]string),
	}
	rt.probe = startProbeResponder(nc.IP)
	d.nets[nid] = rt
	d.refreshOpenWRTInputRulesLocked()

	// Advertise the LAN/NAT-internal endpoint in the background; a slow
	// coordination server must never block tunnel creation or /ctl/status.
	d.publishLocalEndpointAsync(nid)
	go d.pollLoop(nid)
	go d.probeLoop(nid)
	go d.qualityLoop(nid)
	if err := d.nat.claim(nc.Port, d.serverForConfigLocked(nc)); err != nil {
		log.Printf("NAT claim %s: %v", nid, err)
	}
	d.nat.claimDirect(nc.Port)
	return nil
}

// publishLocalEndpointAsync advertises the local LAN endpoint for a network
// without holding d.mu across the HTTP call. Only one publish per network is
// in flight; the periodic probe loop still republishes after public NAT state
// changes.
func (d *Daemon) publishLocalEndpointAsync(nid string) {
	d.endpointPubMu.Lock()
	if d.endpointPubRunning == nil {
		d.endpointPubRunning = make(map[string]bool)
	}
	if d.endpointPubRunning[nid] {
		d.endpointPubMu.Unlock()
		return
	}
	d.endpointPubRunning[nid] = true
	d.endpointPubMu.Unlock()
	go func() {
		defer func() {
			d.endpointPubMu.Lock()
			delete(d.endpointPubRunning, nid)
			d.endpointPubMu.Unlock()
		}()
		d.mu.Lock()
		nc := d.cfg.Networks[nid]
		if nc == nil {
			d.mu.Unlock()
			return
		}
		port := nc.Port
		nodeID, token := nc.NodeID, nc.Token
		endpoint, err := d.localEndpointForNetworkLocked(nid, port)
		api, _, apiErr := d.apiForNetworkLocked(nid)
		d.mu.Unlock()
		if err != nil {
			log.Printf("endpoint detect failed: %v", err)
			return
		}
		if apiErr != nil {
			log.Printf("set endpoint: %v", apiErr)
			return
		}
		if err := api.SetEndpointFor(nid, nodeID, token, endpoint, endpoint, false); err != nil {
			log.Printf("set endpoint: %v", err)
		}
	}()
}

// noteApplyErrLocked records the result of applying peers/routes for a network.
// A route conflict is surfaced as a stable, user-facing error instead of the
// raw "File exists" text. Caller must hold d.mu.
func (d *Daemon) noteApplyErrLocked(nid string, err error) {
	if err == nil {
		delete(d.netErrs, nid)
		return
	}
	if errors.Is(err, ErrRouteConflict) {
		d.netErrs[nid] = "路由安装失败，可能与本机其他网络冲突"
		return
	}
	d.netErrs[nid] = err.Error()
}

// scheduleRetryLocked marks a network for background re-bring-up after its
// tunnel failed to come up, starting the retry loop if it is not running.
func (d *Daemon) scheduleRetryLocked(nid string) {
	if d.retryPending == nil {
		d.retryPending = make(map[string]struct{})
	}
	if d.retryAttempts == nil {
		d.retryAttempts = make(map[string]int)
	}
	d.retryPending[nid] = struct{}{}
	if d.retryStop == nil {
		stop := make(chan struct{})
		d.retryStop = stop
		go d.retryLoop(stop)
	}
}

// retryLoop re-attempts tunnel creation for failed networks until they come up
// or are left/removed. The wait between attempts grows exponentially per
// network (capped at retryIntervalMax) so a long server outage does not
// flood logs. The loop stops itself once nothing remains to retry.
func (d *Daemon) retryLoop(stop chan struct{}) {
	for {
		d.mu.Lock()
		// Find the soonest next attempt time across pending networks.
		var nextDelay time.Duration
		hasPending := false
		for nid := range d.retryPending {
			delay := nextRetryDelay(d.retryAttempts[nid])
			if !hasPending || delay < nextDelay {
				nextDelay = delay
				hasPending = true
			}
		}
		if !hasPending {
			// No pending networks: exit. Only close d.retryStop if we are
			// still the registered loop (the stop channel is still set).
			if d.retryStop != nil {
				close(d.retryStop)
				d.retryStop = nil
			}
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()

		timer := time.NewTimer(nextDelay)
		select {
		case <-timer.C:
		case <-stop:
			timer.Stop()
			return
		}

		d.mu.Lock()
		for nid := range d.retryPending {
			nc := d.cfg.Networks[nid]
			if nc == nil || !nc.Active || d.nets[nid] != nil {
				delete(d.retryPending, nid)
				delete(d.retryAttempts, nid)
				continue
			}
			if err := d.bringUp(nid); err != nil {
				d.retryAttempts[nid]++
				log.Printf("retry bring up %s (attempt %d): %v", nid, d.retryAttempts[nid], err)
			} else {
				delete(d.retryPending, nid)
				delete(d.retryAttempts, nid)
			}
		}
		d.mu.Unlock()
	}
}

// pickPortLocked finds a free UDP port, preferring the configured base.
//
// The scan covers several contiguous 64-port bands so a client that is
// co-located with the coordination server can still find a port even when the
// server's relay pool (usually DefaultWGPort..DefaultWGPort+64, bound by the
// relay) fully occupies the first band. Falling through to later bands keeps
// the client's WireGuard port disjoint from the server's relay ports.
func (d *Daemon) pickPortLocked(nid string, exclude ...int) (int, error) {
	blocked := make(map[int]struct{}, len(exclude))
	for _, p := range exclude {
		blocked[p] = struct{}{}
	}
	base := d.cfg.WireguardPort
	if base == 0 {
		base = protocol.DefaultWGPort
	}
	const band = 64
	const bands = 4
	for b := 0; b < bands; b++ {
		start := base + b*band
		for p := start; p < start+band; p++ {
			if _, skip := blocked[p]; skip {
				continue
			}
			if d.portOwnedByOtherLocked(nid, p) {
				continue
			}
			if portFree(p) {
				return p, nil
			}
		}
	}
	return 0, fmt.Errorf("no free UDP port in range %d-%d", base, base+bands*band-1)
}

func (d *Daemon) portOwnedByOtherLocked(nid string, port int) bool {
	if port == 0 {
		return false
	}
	for other, nc := range d.cfg.Networks {
		if other != nid && nc != nil && nc.Port == port {
			return true
		}
	}
	return false
}

func isPortInUseError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "address already in use") ||
		strings.Contains(s, "only one usage of each socket address")
}

func (d *Daemon) localEndpointForNetworkLocked(nid string, port int) (string, error) {
	server, err := d.serverForNetworkLocked(nid)
	if err != nil {
		return "", err
	}
	return d.localEndpointForServerLocked(server, port)
}

func (d *Daemon) localEndpointForServerLocked(serverAddr string, port int) (string, error) {
	serverAddr = normalizeServer(strings.TrimSpace(serverAddr))
	if serverAddr == "" {
		return "", fmt.Errorf("本地端点缺少 SnetServ 地址")
	}
	ip := strings.TrimSpace(os.Getenv("SNET_LOCAL_IP"))
	if ip != "" {
		// Container deployments publish the WireGuard port on the host, so the
		// container's own interface address is unreachable from LAN peers.
		// SNET_LOCAL_IP advertises the host's LAN address while keeping the
		// runtime-selected port, which the compose port range maps 1:1.
		if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() && !addr.IsLoopback() && !addr.IsUnspecified() {
			return net.JoinHostPort(addr.String(), fmt.Sprint(port)), nil
		}
		log.Printf("ignoring invalid SNET_LOCAL_IP %q", ip)
	}
	ip, err := LocalIPForServer(serverAddr)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(ip, fmt.Sprint(port)), nil
}

// resolvePeerEndpoints picks, per peer, the endpoint to use. With relay
// enabled, a peer whose LocalEndpoint shares our LAN subnet is tried directly
// first and falls back to the network relay endpoint when no WireGuard
// handshake completes within directGraceSec; peers stay on the relay until
// directRetrySec elapses, then retry the direct path. Without relay the
// peer's self-advertised public endpoint is used as before.
//
// Behind a symmetric NAT the public port observed by the probe often differs
// from the port the peer's WireGuard socket actually uses toward us; while in
// direct mode the daemon therefore rotates through a small window of nearby
// candidate ports (buildCandidates) until a handshake completes, improving the
// direct-hit rate before falling back to the relay.
// Caller must hold no lock; the reply is a fresh slice.
func (d *Daemon) resolvePeerEndpoints(nid string, rt *netRuntime, st protocol.PeersResp, localSubs []string, observed []string) []protocol.Node {
	out := make([]protocol.Node, len(st.Peers))
	copy(out, st.Peers)
	var stats map[string]PeerStats
	if rt != nil && rt.tun != nil {
		stats, _ = rt.tun.Stats()
	}
	now := time.Now().Unix()
	// The relay reports our own mapping along with the peers'; exclude the
	// public IP we last advertised so we never punch at ourselves.
	excludeHost := d.selfPub[nid]
	// Resolved relay host ("" when none): a handshake whose sender matches it
	// is relay-delivered and must not lock a "direct" candidate.
	relayHostNorm := ""
	if st.RelayEndpoint != "" {
		if h, _, err := net.SplitHostPort(resolveEndpoint(st.RelayEndpoint)); err == nil {
			relayHostNorm = hostNorm(h)
		}
	}
	for i := range out {
		p := &out[i]
		if rt != nil && p.PublicKey != "" {
			if rt.peerIDs == nil {
				rt.peerIDs = make(map[string]string)
			}
			rt.peerIDs[p.PublicKey] = p.ID
		}
		// The embedded Hub is the data-plane gateway for WireGuard-only
		// clients. It must always be reached at its own advertised endpoint,
		// never the relay: sending Hub traffic to the relay leaves the Hub
		// peer without a handshake, so the Hub can never forward traffic back
		// to this device. Keep its endpoint fixed and skip direct/relay
		// selection for it.
		if p.IsHub {
			if p.Endpoint == "" {
				p.Endpoint = st.RelayEndpoint
			}
			continue
		}
		// The relay host that serves this peer's per-node unicast port. In a
		// multi-instance topology each node may be served by its own relay
		// instance: the peer's RelayHostOverride names that instance, and
		// traffic must go there (not the network's primary relay). Peers
		// without an override are served by the network's primary relay.
		// Defaults match the plain single-instance behavior on the wire.
		relayHost := relayHostNorm
		if p.RelayHostOverride != "" {
			relayHost = p.RelayHostOverride
		}
		// Per-peer relay endpoint: with a per-node relay port (Phase 3) the
		// peer is reachable at relayHost:<peer's port> — the recipient's NAT
		// mapping for exactly that source port — instead of the shared
		// broadcast port. Legacy peers (RelayPort==0) keep the broadcast port.
		relayEP := st.RelayEndpoint
		if relayEP != "" && p.RelayPort > 0 {
			relayEP = net.JoinHostPort(relayHost, strconv.Itoa(p.RelayPort))
		}
		// Choose the best direct candidates for this peer: the global-IPv6
		// endpoint first (NAT-free), then the v4 self-advertised endpoint and
		// any LAN/same-subnet local endpoint, then the live relay mappings.
		direct := ""
		if st.RelayEndpoint == "" {
			direct = p.Endpoint
		} else {
			direct = endpointIfLocal(p, localSubs)
			// A peer that obtained a stable inbound mapping from its gateway
			// (EndpointMapped) is reachable directly even while its RelayFlow
			// is non-empty: a symmetric-NAT peer cannot be punched, but it
			// can be *called* once it holds a stable hole. Prefer the mapped
			// endpoint over the relay windows whenever it is not our own
			// address (same router = hairpin; the LAN path above already
			// covers that case). The relay-observed mappings remain as
			// trailing candidates in buildPeerCandidates.
			if direct == "" && p.Endpoint != "" && p.EndpointMapped && !sameHost(p.Endpoint, excludeHost) {
				direct = p.Endpoint
			}
			// A peer with no relay mapping (RelayFlow == "") is direct-only:
			// it never opens a flow toward the relay, so relaying to it is a
			// dead end (the server drops its frames). Its self-advertised v4
			// endpoint is then the only path — typical for a NAS behind a
			// router with a static UDP port-forward rule, which the probe
			// observes but which never relays. Surface it as a direct target
			// even though self-advertised endpoints are normally ignored as
			// stale pinholes when the relay is present.
			//
			// Exception: a peer behind our own NAT egress is a hairpin target,
			// where the handshake can succeed intermittently while most
			// unicast packets are dropped. Keep such siblings on the relay.
			if direct == "" && p.Endpoint != "" && p.RelayFlow == "" && !sameHost(p.Endpoint, excludeHost) {
				direct = p.Endpoint
			}
		}
		v6 := p.EndpointV6
		// With the relay present the self-advertised public endpoint is often
		// a stale pinhole, so the "direct" v4 target is only an on-LAN one.
		// The live NAT mappings the relay observed are retained as extra punch
		// targets for an already-triggered direct attempt, but never trigger
		// one: remote NAT/CGNAT mappings are asymmetric and flaky — a one-shot
		// handshake opened by our own outbound probe must not lock the peer
		// onto a hole that closes again.
		peerObs := observed
		if p.RelayFlow != "" {
			byHost, _, err := net.SplitHostPort(p.RelayFlow)
			if err == nil && byHost != "" {
				peerObs = peerObs[:0:0]
				for _, ep := range observed {
					h, _, e := net.SplitHostPort(ep)
					if e == nil && h == byHost {
						peerObs = append(peerObs, ep)
					}
				}
				peerObs = append(peerObs, p.RelayFlow)
			}
		}
		// Direct punching is pointless against a side that is offline: probe
		// only peers the server reports online (or whose state is unknown).
		if st.RelayEndpoint != "" && !p.Online {
			p.Endpoint = relayEP
			continue
		}
		// A direct attempt is worthwhile when there is a same-subnet (LAN)
		// candidate or a relay-observed NAT mapping (RelayFlow). LAN peers
		// have no NAT; RelayFlow is the peer's current live NAT mapping seen
		// by the relay, which is the best target for hole punching. We still
		// avoid using the self-advertised public endpoint (stale pinhole) or
		// IPv6 (flaky routes) as the *trigger*, but RelayFlow is authoritative.
		directOk := direct != "" || p.RelayFlow != ""
		dirKey := v6 + "|" + direct
		st2 := rt.peerDirect[p.ID]
		if st2 == nil {
			// First contact: prefer direct when a candidate exists.
			st2 = &peerDirect{mode: "relay", lastDir: dirKey, dirSince: now}
			if directOk {
				st2.mode = "direct"
			}
			rt.peerDirect[p.ID] = st2
		}
		st2.relay = st.RelayEndpoint
		// A one-way direct candidate is quarantined until the peer's
		// advertised candidate changes (e.g. its NAT/port-forward is fixed).
		if st2.badDirect != "" && st2.badDirect != dirKey {
			st2.badDirect = ""
		}

		// A locked direct path must keep proving itself: WireGuard rekeys
		// roughly every 120s on a working session, so a lock that saw no new
		// handshake for directLockStaleSec is stale (the CGNAT hole closed or
		// the mapping re-bound). Break it and return to the relay instead of
		// dying on the dead endpoint forever.
		hs := stats[p.PublicKey].LastHandshakeSec
		if st2.mode == "direct" && st2.locked && hs > 0 && now-hs >= directLockStaleSec {
			log.Printf("path %s: peer %s direct lock stale (%ds no handshake) -> relay", nid, p.ID, now-hs)
			st2.locked = false
			st2.cands = nil
			st2.dirSince = now
			st2.mode = "relay"
		}

		if st2.mode == "relay" {
			// Switch to direct on the first opportunity (candidates just
			// appeared) and re-probe periodically afterwards.
			if st.RelayEndpoint != "" && directOk && st2.badDirect != dirKey && (!st2.tried || now-st2.dirSince >= directRetrySec) {
				st2.mode = "direct"
				st2.tried = true
				st2.dirSince = now
				st2.lastDir = dirKey
				st2.cands = nil
				log.Printf("path %s: peer %s %s -> direct (%s|%s|obs)", nid, p.ID, "relay", v6, direct)
			}
		}
		if st2.mode == "direct" {
			switch {
			case !directOk:
				// Candidate disappeared; fall back to the relay.
				if st.RelayEndpoint != "" {
					log.Printf("path %s: peer %s direct -> relay (no direct candidate)", nid, p.ID)
				}
				st2.mode = "relay"
				st2.dirSince = now
			case st2.lastDir != dirKey:
				// Direct candidate changed; restart the direct timer and the
				// candidate probe window.
				st2.lastDir = dirKey
				st2.dirSince = now
				st2.cands = nil
			}
		}
		if st2.mode == "direct" && directOk {
			hs := stats[p.PublicKey].LastHandshakeSec
			// (Re)build the candidate window when it is missing or the direct
			// candidate changed. baseHS anchors "was there a new handshake
			// since probing started" so a relay-era handshake cannot falsely
			// lock a direct candidate.
			if len(st2.cands) == 0 {
				st2.cands = buildPeerCandidates(direct, v6, peerObs, excludeHost, localSubs)
				st2.candIdx = 0
				st2.parallelIdx = 0
				st2.candStart = now
				st2.baseHS = hs
				st2.locked = false
			}
			// A handshake whose sender is not this peer's relay instance
			// proves a working direct path: a relay-era handshake (endpoint
			// host == the relay instance serving this peer) means the peer is
			// still being reached through the server, so it must not lock a
			// candidate. Note this uses the peer's own relay host, which in a
			// multi-instance topology may differ from the network's primary.
			if !st2.locked && hs > st2.baseHS && relayReceiveDirect(stats[p.PublicKey].Endpoint, relayHost) {
				st2.locked = true
				st2.badDirect = ""
				// Find which candidate matched by checking the handshake endpoint.
				// For now, just report the current batch leader.
				if st2.candIdx < len(st2.cands) {
					log.Printf("path %s: peer %s direct handshake via %s (batch %d)", nid, p.ID, stats[p.PublicKey].Endpoint, st2.parallelIdx/parallelProbes+1)
				}
			}
			// Parallel batch probing: rotate to next batch after candProbeSec.
			if !st2.locked && now-st2.candStart >= candProbeSec {
				nextBatch := st2.parallelIdx + parallelProbes
				if nextBatch < len(st2.cands) {
					st2.parallelIdx = nextBatch
					st2.candStart = now
					st2.baseHS = hs
					endIdx := nextBatch + parallelProbes
					if endIdx > len(st2.cands) {
						endIdx = len(st2.cands)
					}
					log.Printf("path %s: peer %s probing batch %d/%d (candidates %d-%d)", nid, p.ID, nextBatch/parallelProbes+1, (len(st2.cands)+parallelProbes-1)/parallelProbes, nextBatch+1, endIdx)
				}
			}
			// Set endpoint to the first candidate in the current batch.
			// WireGuard will try to reach this endpoint, and if the NAT mapping
			// matches any candidate in the batch, the handshake succeeds.
			if st2.parallelIdx < len(st2.cands) {
				p.Endpoint = st2.cands[st2.parallelIdx]
			}
			// Fall back to the relay when the direct budget is exhausted or
			// every batch has been tried without a handshake.
			allBatchesTried := !st2.locked && st2.parallelIdx+parallelProbes >= len(st2.cands) && now-st2.candStart >= candProbeSec
			if st.RelayEndpoint != "" && !st2.locked && (now-st2.dirSince >= directGraceSec || allBatchesTried) {
				log.Printf("path %s: peer %s direct -> relay (no direct handshake in %ds)", nid, p.ID, now-st2.dirSince)
				st2.mode = "relay"
				st2.badDirect = st2.lastDir
				st2.dirSince = now
			}
		}
		if st2.mode == "relay" && st.RelayEndpoint != "" {
			p.Endpoint = relayEP
		}
	}
	return out
}

// hostNorm normalizes a host for comparison: strips IPv6 brackets and any
// link-local zone ("fe80::1%en0") and lowercases.
func hostNorm(h string) string {
	h = strings.Trim(strings.ToLower(h), "[]")
	if i := strings.Index(h, "%"); i >= 0 {
		h = h[:i]
	}
	return h
}

// sameHost reports whether an endpoint's host equals a normalized host. The
// endpoint may be a bare host or host:port; both forms are handled.
func sameHost(ep, host string) bool {
	h := ep
	if hh, _, err := net.SplitHostPort(ep); err == nil {
		h = hh
	} else if hh, _, err := net.SplitHostPort("[" + ep + "]"); err == nil {
		h = hh
	}
	return hostNorm(h) == hostNorm(host)
}

// relayReceiveDirect reports whether a handshake observed at wgEP qualifies as
// a direct connection: the sender must not be the relay host. With no relay
// configured there is nothing to distinguish, so it always qualifies.
func relayReceiveDirect(wgEP, relayHost string) bool {
	if relayHost == "" {
		return true
	}
	if wgEP == "" {
		return false
	}
	h, _, err := net.SplitHostPort(wgEP)
	if err != nil {
		h = wgEP
	}
	return hostNorm(h) != hostNorm(relayHost)
}

// buildPeerCandidates orders the direct endpoints to probe for one peer:
// the global-IPv6 endpoint first (no NAT), then the v4 self-advertised
// endpoint, then the live NAT mappings observed by the relay (the exact
// addresses a direct punch should hit), then the nearby-port window.
func buildPeerCandidates(direct, epV6 string, observed []string, excludeHost string, localSubs []string) []string {
	seen := make(map[string]struct{}, 4+len(observed))
	out := make([]string, 0, 4+len(observed))
	add := func(ep string) {
		if ep == "" {
			return
		}
		if _, dup := seen[ep]; dup {
			return
		}
		seen[ep] = struct{}{}
		out = append(out, ep)
	}
	filtered := observed[:0:0]
	for _, ep := range observed {
		host, _, err := net.SplitHostPort(ep)
		if err == nil && host == excludeHost {
			continue
		}
		filtered = append(filtered, ep)
	}
	// Bare endpoints first, in priority order: global IPv6 (no NAT), the v4
	// self-advertised endpoint, then every live relay-observed mapping.
	add(epV6)
	add(direct)
	for _, ep := range filtered {
		add(ep)
	}
	// Then the direct candidate's nearby-port window. The self-advertised
	// endpoint trails the live mappings so a peer whose real WirelessGuard
	// port is offset from its advertised one still gets probed: symmetric
	// NATs allocate ports per destination and the relay mapping is the
	// freshest observation, while the advertised endpoint may be a stale
	// pinhole.
	if direct != "" {
		for _, c := range buildCandidates(direct, localSubs) {
			add(c)
		}
	}
	// Last, the windows around each relay-observed mapping: these are the
	// freshest live endpoints and their offsets are the most likely to hit.
	for _, ep := range filtered {
		for _, c := range buildCandidates(ep, localSubs) {
			add(c)
		}
	}
	return out
}

// buildCandidates expands a direct endpoint into the ordered set of endpoints
// to probe. LAN/private endpoints are tried as-is (no probing window: they are
// either reachable or not, and a wrong port on the local segment buys nothing).
// Public endpoints get the observed port first, then a deterministic window of
// nearby ports (NATs tend to allocate consecutive ports per destination), so
// a symmetric-NAT peer whose real port is offset from the probe-observed one
// is still reached directly.
func buildCandidates(direct string, localSubs []string) []string {
	host, port, err := net.SplitHostPort(direct)
	if err != nil {
		return []string{direct}
	}
	base, err := strconv.Atoi(port)
	if err != nil || base <= 0 || base > 65535 {
		return []string{direct}
	}
	hostNoBrackets := strings.Trim(host, "[]")
	// IPv6 link-local addresses can carry a zone suffix ("fe80::1%en0") that
	// net.ParseIP does not understand; strip it before classification.
	hostNoZone := hostNoBrackets
	if i := strings.Index(hostNoZone, "%"); i >= 0 {
		hostNoZone = hostNoZone[:i]
	}
	ip := net.ParseIP(hostNoZone)
	if ip != nil {
		inLocal := false
		for _, sub := range localSubs {
			if _, n, err := net.ParseCIDR(sub); err == nil && n.Contains(ip) {
				inLocal = true
				break
			}
		}
		if inLocal || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.To4() == nil {
			// Single candidate: LAN addresses have no NAT to punch through,
			// and IPv6 (global and link-local) has no port-mapping window.
			return []string{direct}
		}
	}
	out := make([]string, 0, 1+2*maxPortDelta)
	out = append(out, direct)
	for delta := 1; delta <= maxPortDelta; delta++ {
		for _, d := range []int{-delta, delta} {
			cand := base + d
			if cand < 1 || cand > 65535 {
				continue
			}
			out = append(out, net.JoinHostPort(host, fmt.Sprint(cand)))
		}
	}
	return out
}

// maxPortDelta bounds how far from the observed port the candidate window
// reaches. Eight in each direction (17 candidates total, ~4s each ≈ 68s worst
// case) is generous for consecutive-allocating NATs while keeping the probe
// burst tame; directGraceSec caps the overall direct budget anyway.
const maxPortDelta = 8

// endpointIfLocal returns the peer's local endpoint when its IP falls inside
// one of our own private LAN subnets (same-segment direct path), and empty
// otherwise.
func endpointIfLocal(p *protocol.Node, localSubs []string) string {
	if p.LocalEndpoint == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(p.LocalEndpoint)
	if err != nil {
		return ""
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	for _, sub := range localSubs {
		_, n, err := net.ParseCIDR(sub)
		if err != nil {
			continue
		}
		if n.Contains(ip) {
			return p.LocalEndpoint
		}
	}
	return ""
}

// pollIntervalFor returns the peer poll interval scaled by network count.
// Base is 2 s; each extra network adds 0.5 s, capped at 10 s.
func pollIntervalFor(n int) time.Duration {
	if n <= 1 {
		return protocol.PollIntervalSeconds * time.Second
	}
	dur := time.Duration(int(protocol.PollIntervalSeconds*10)+5*(n-1)) * 100 * time.Millisecond
	if dur > 10*time.Second {
		dur = 10 * time.Second
	}
	return dur
}

// freshPeerSeenIDs returns peers whose WireGuard activity changed since the
// previous report and is still recent. The coordination server only uses this
// for WireGuard-only nodes; normal Snet members rely on their own heartbeat.
func freshPeerSeenIDs(peers []protocol.Node, stats map[string]PeerStats, marks map[string]peerSeenMark, now int64) []string {
	ids := make([]string, 0, len(peers))
	for _, p := range peers {
		ps := stats[p.PublicKey]
		if ps.LastHandshakeSec <= 0 || now-ps.LastHandshakeSec > 180 {
			continue
		}
		mark := peerSeenMark{
			lastHandshake: ps.LastHandshakeSec,
			rxBytes:       ps.RxBytes,
			txBytes:       ps.TxBytes,
		}
		if prev, ok := marks[p.ID]; ok && prev == mark {
			continue
		}
		marks[p.ID] = mark
		ids = append(ids, p.ID)
	}
	return ids
}

// reportPeerSeen tells the coordination server which WireGuard-only peers have
// fresh data-plane activity. Exported WireGuard clients never call the control
// API, so without this they remain permanently "offline" in the owner view.
// Reports are delta-gated: once a peer disconnects its counters/handshake stop
// changing and the server's LastSeen expires instead of being kept alive by a
// stale handshake window.
func (d *Daemon) reportPeerSeen(nid string, peers []protocol.Node, stats map[string]PeerStats, api *apiClient, token string) {
	now := time.Now().Unix()
	d.mu.Lock()
	last := d.peerSeenAt[nid]
	if now-last < 15 {
		d.mu.Unlock()
		return
	}
	d.peerSeenAt[nid] = now
	marks := d.peerSeenMarks[nid]
	if marks == nil {
		marks = make(map[string]peerSeenMark)
		d.peerSeenMarks[nid] = marks
	}
	ids := freshPeerSeenIDs(peers, stats, marks, now)
	d.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	if err := api.MarkNodesSeen(nid, token, ids); err != nil {
		// Allow the next poll to retry the same activity after a transient
		// server/network failure instead of waiting for counters to change.
		d.mu.Lock()
		if cur := d.peerSeenMarks[nid]; cur != nil {
			for _, id := range ids {
				delete(cur, id)
			}
		}
		d.mu.Unlock()
		log.Printf("report peer seen %s: %v", nid, err)
	}
}

func (d *Daemon) pollLoop(nid string) {
	n := len(d.cfg.Networks)
	if n < 1 {
		n = 1
	}
	ticker := time.NewTicker(pollIntervalFor(n))
	defer ticker.Stop()
	first := true
	for {
		if !first {
			d.mu.Lock()
			wake := d.routeWake
			d.mu.Unlock()
			select {
			case <-ticker.C:
			case <-wake:
			case <-d.ctx.Done():
				return
			}
		}
		first = false
		d.mu.Lock()
		rt := d.nets[nid]
		if rt == nil || rt.tun == nil {
			d.mu.Unlock()
			return
		}
		nc := d.cfg.Networks[nid]
		if nc == nil {
			d.mu.Unlock()
			return
		}
		api, server, err := d.apiForNetworkLocked(nid)
		if err != nil {
			d.mu.Unlock()
			return
		}
		token := nc.Token
		d.mu.Unlock()

		// The coordination call runs without holding d.mu so slow/jittery
		// links do not stall the control API (status/info/members).
		st, err := api.PeersState(nid, token, true)
		if err != nil {
			var se *httpStatusErr
			if errors.As(err, &se) && (se.code == 404 || se.code == 401) {
				// Never delete the network from a poll error: the server may
				// have rotated our token and an old server maps an invalid
				// token to 404. Let the authoritative device sync decide.
				d.syncMu.Lock()
				d.syncMu.Unlock()
				d.mu.Lock()
				cur := d.cfg.Networks[nid]
				if cur == nil {
					d.mu.Unlock()
					return
				}
				if cur.Token != token {
					d.mu.Unlock()
					continue
				}
				now := time.Now()
				if last := d.syncKick[nid]; now.Sub(last) >= 30*time.Second {
					d.syncKick[nid] = now
					go func(networkID string) {
						if syncErr := d.SyncNetworks(); syncErr != nil {
							log.Printf("poll peers %s: resync failed: %v", networkID, syncErr)
						}
					}(nid)
				}
				d.mu.Unlock()
				log.Printf("poll peers %s: membership/token changed (%v); keeping local config and resyncing", nid, err)
				continue
			}
			log.Printf("poll peers %s: %v", nid, err)
			continue
		}

		d.cachePeerSnapshot(nid, token, st)
		// The member-safe peer response carries this node's authoritative
		// role. Reconcile the cached owner flag so an ownership transfer made
		// in the admin console is visible without opening network details.
		// Otherwise the owner UI may never request the owner-only network info
		// that contains pending join requests.
		if st.Self != nil {
			d.reconcileOwnerRole(nid, st.Self.Role)
		}
		// Target gateway: resolve domain rules delegated to this node, apply
		// scoped IPv4/IPv6 egress rules and report the current prefixes.
		d.syncRouteEgress(nid, api, st)

		// Legacy path selection is only needed when Relay v2 is not active.
		// Skip its whoami probes and relay latency voting in relay-v2 mode.
		sel := ""
		observed := []string(nil)
		if st.RelayV2 == nil || !st.RelayV2.Enabled {
			// Cache the relay candidates (probeLoop uses the selected one for
			// whoami) and refresh the live peer-mapping list for direct punches.
			cands := st.RelayEndpoints
			if len(cands) == 0 && st.RelayEndpoint != "" {
				cands = []string{st.RelayEndpoint}
			}
			sel = d.selectRelay(nid, cands)
			d.mu.Lock()
			d.relayCands[nid] = cands
			d.relayEP[nid] = sel
			d.mu.Unlock()
			observed = d.refreshObserved(nid, sel)
		}

		d.mu.Lock()
		rt = d.nets[nid]
		if rt == nil || rt.tun == nil {
			d.mu.Unlock()
			return
		}
		nc = d.cfg.Networks[nid]
		if nc == nil {
			d.mu.Unlock()
			return
		}
		if nc.PlanID != st.PlanID || nc.PlanName != st.PlanName || nc.PlanExpiresAt != st.PlanExpiresAt ||
			nc.DNSDomain != st.DNSDomain || nc.DNSIP != st.DNSIP {
			nc.PlanID = st.PlanID
			nc.PlanName = st.PlanName
			nc.PlanExpiresAt = st.PlanExpiresAt
			nc.DNSDomain = st.DNSDomain
			nc.DNSIP = st.DNSIP
			if err := d.save(); err != nil {
				log.Printf("save plan for %s: %v", nid, err)
			}
		}
		// The owner may have changed the network subnet; the server re-allocated
		// our IP. Rebuild the tunnel on the new address (port unchanged).
		if st.Self != nil && st.Self.IP != "" && st.Self.IP != nc.IP {
			old := nc.IP
			nc.IP = st.Self.IP
			if st.Subnet != "" {
				nc.Subnet = st.Subnet
			}
			// Warn if the new subnet overlaps with another network on this device.
			for other, oc := range d.cfg.Networks {
				if other != nid && subnetsOverlap(nc.Subnet, oc.Subnet) {
					log.Printf("WARNING: network %s subnet %s overlaps with %s (%s)", nid, nc.Subnet, other, oc.Subnet)
					break
				}
			}
			if err := d.save(); err != nil {
				log.Printf("save after IP change %s: %v", nid, err)
			}
			log.Printf("network %s IP changed %s -> %s (subnet %s)", nid, old, nc.IP, nc.Subnet)
			if err := d.bringUp(nid); err != nil {
				log.Printf("rebuild after IP change %s: %v", nid, err)
			}
			rt = d.nets[nid]
			if rt == nil || rt.tun == nil {
				d.mu.Unlock()
				return
			}
		} else if st.Subnet != "" && st.Subnet != nc.Subnet {
			// Warn if the new subnet overlaps with another network on this device.
			for other, oc := range d.cfg.Networks {
				if other != nid && subnetsOverlap(st.Subnet, oc.Subnet) {
					log.Printf("WARNING: network %s subnet %s overlaps with %s (%s)", nid, st.Subnet, other, oc.Subnet)
					break
				}
			}
			nc.Subnet = st.Subnet
			if err := d.save(); err != nil {
				log.Printf("save subnet %s: %v", nid, err)
			}
		}
		// 同步服务器上的网络名称，保证客户端卡片与服务端显示一致。
		if st.Name != "" && st.Name != nc.Name {
			nc.Name = st.Name
			if err := d.save(); err != nil {
				log.Printf("save name %s: %v", nid, err)
			}
		}
		if st.Self != nil && st.Self.IPv6 != "" && st.Self.IPv6 != nc.IPv6 {
			nc.IPv6 = st.Self.IPv6
			if err := d.save(); err != nil {
				log.Printf("save ipv6 %s: %v", nid, err)
			}
		}
		if rt.tun != nil && nc.IPv6 != "" {
			if err := rt.tun.EnsureIPv6(nc.IPv6); err != nil {
				log.Printf("configure ipv6 %s (%s): %v", nid, nc.IPv6, err)
			}
		}
		if st.RelayV2 != nil && st.RelayV2.Enabled {
			if rt.path == nil {
				rt.path = NewPathManager(d.ctx, nid, nc, d.serverForConfigLocked(nc))
				go rt.path.Run()
			}
			subnets := d.DetectLocalSubnetsForServer(server)
			selfIP := ""
			if mappedIP := rt.path.MappedPublicIP(); mappedIP != "" {
				selfIP = mappedIP
				d.selfPub[nid] = selfIP
				if nc.PublicIP != mappedIP {
					nc.PublicIP = mappedIP
					if err := d.save(); err != nil {
						log.Printf("save relay-v2 public IP %s: %v", nid, err)
					}
				}
			}
			if selfIP == "" && st.Self != nil && st.Self.PublicIPv4 != "" {
				selfIP = st.Self.PublicIPv4
				d.selfPub[nid] = selfIP
			}
			if selfIP == "" {
				selfIP = d.selfPub[nid]
			}
			rt.path.UpdatePeersWithContext(st.Peers, subnets, selfIP)
			peers := rt.path.PreparePeers(st.Peers)
			// Inject the network's delegated relay routes: the CIDR an owner
			// delegated to a node must travel through that node's tunnel.
			d.pruneRouteEnabledLocked(nid, st.Routes)
			peers, skipped, sameLANskipped := d.planRelayRoutesLocked(nid, nc, st.Routes, peers, subnets, selfIP)
			d.routeApplyFallback[nid] = ""
			if err := rt.tun.ApplyPeers(peers, nc.Subnet, ""); err != nil {
				log.Printf("apply relay-v2 peers %s: %v", nid, err)
				d.noteApplyErrLocked(nid, err)
			} else {
				d.noteApplyErrLocked(nid, nil)
				d.logSkippedRoutesLocked(nid, skipped, sameLANskipped)
			}
			suffixSameLAN := d.sameLANPeers[nid]
			pm := rt.path
			nodeID := nc.NodeID
			token := nc.Token
			seenStats, _ := rt.tun.Stats()
			d.mu.Unlock()
			d.syncSuffixRouteState(nid, nc, st, suffixSameLAN, skipped)
			d.reportPeerSeen(nid, peers, seenStats, api, token)
			d.publishDirectEndpoints(nid, api, token, nodeID, pm, st.Self)
			d.syncDNSConfigs()
			continue
		}
		if rt.path != nil {
			rt.path.Close()
			rt.path = nil
		}
		// resolvePeerEndpoints picks, per peer, the endpoint to use. The relay
		// address fed in is the client-selected candidate (best measured RTT),
		// not merely the advertised primary; all per-peer relay decisions hang
		// off the selected relay so failover actually moves the data plane.
		st.RelayEndpoint = sel
		localSubs := d.DetectLocalSubnetsForServer(server)
		peers := d.resolvePeerEndpoints(nid, rt, st, localSubs, observed)
		// Inject the network's delegated relay routes into the peer routing
		// entries so the delegated CIDRs travel through their gateway node.
		d.pruneRouteEnabledLocked(nid, st.Routes)
		selfIP := ""
		if rt.path != nil {
			selfIP = rt.path.MappedPublicIP()
		}
		if selfIP == "" && st.Self != nil {
			selfIP = st.Self.PublicIPv4
		}
		if selfIP == "" {
			selfIP = d.selfPub[nid]
		}
		if selfIP == "" {
			selfIP = nc.PublicIP
		}
		peers, skipped, sameLANskipped := d.planRelayRoutesLocked(nid, nc, st.Routes, peers, localSubs, selfIP)
		// Per-peer WireGuard tunnel stats straight from the engine, so the
		// poll line distinguishes a real data-plane handshake from the
		// relay-group "online" guess (Cc, CJEB, KAYS... consumers poll peers
		// on every link and used to only see Online, which relays mark true
		// as soon as any relay group flow is registered, not when the WG
		// handshake actually completes end to end).
		pstats, _ := rt.tun.Stats()
		for i := range peers {
			ps := pstats[peers[i].PublicKey]
			hs := int64(0)
			if ps.LastHandshakeSec > 0 {
				hs = time.Now().Unix() - ps.LastHandshakeSec
			}
			log.Printf("poll peers %s: peer %d id=%s pub=%s endpoint=%s local=%s online=%v hs=%ds rx=%dB tx=%dB", nid, i, peers[i].ID, peers[i].PublicKey, peers[i].Endpoint, peers[i].LocalEndpoint, peers[i].Online, hs, ps.RxBytes, ps.TxBytes)
		}
		if len(peers) == 0 {
			log.Printf("poll peers %s: got 0 peers", nid)
		}
		d.routeApplyFallback[nid] = st.RelayEndpoint
		if err := rt.tun.ApplyPeers(peers, nc.Subnet, st.RelayEndpoint); err != nil {
			log.Printf("apply peers %s: %v", nid, err)
			d.noteApplyErrLocked(nid, err)
		} else {
			d.noteApplyErrLocked(nid, nil)
			d.logSkippedRoutesLocked(nid, skipped, sameLANskipped)
		}
		suffixSameLAN := d.sameLANPeers[nid]
		d.mu.Unlock()
		d.syncSuffixRouteState(nid, nc, st, suffixSameLAN, skipped)
		d.reportPeerSeen(nid, peers, pstats, api, token)
		d.syncDNSConfigs()
	}
}

const directPubSelfHealInterval = 10 * time.Second

// directPubNeedsServerSync reports whether the server's self view is missing
// or has a stale non-empty direct endpoint compared with what this process can
// publish now. Empty local values intentionally do not force a clear: a
// transient interface/probe failure must not erase a known-good endpoint.
func directPubNeedsServerSync(self *protocol.Node, ep4, ep6 string) bool {
	if self == nil {
		return false
	}
	if ep4 != "" && strings.TrimSpace(self.DirectEndpoint) != ep4 {
		return true
	}
	if ep6 != "" && strings.TrimSpace(self.DirectEndpointV6) != ep6 {
		return true
	}
	return false
}

func (d *Daemon) publishDirectEndpoints(nid string, api *apiClient, token, nodeID string, pm *PathManager, self *protocol.Node) {
	ep4, ep6, nat := pm.DirectEndpoints()
	sig := ep4 + "|" + ep6 + "|" + nat
	now := time.Now()
	d.mu.Lock()
	if d.directPub == nil {
		d.directPub = make(map[string]string)
	}
	if d.directPubPending == nil {
		d.directPubPending = make(map[string]string)
		d.directPubAt = make(map[string]time.Time)
	}
	if d.directPubSelfAt == nil {
		d.directPubSelfAt = make(map[string]time.Time)
	}
	if d.directPub[nid] == sig {
		delete(d.directPubPending, nid)
		if !directPubNeedsServerSync(self, ep4, ep6) {
			d.mu.Unlock()
			return
		}
		// Local cache says we already sent this signature, but the server
		// view does not reflect it (server restart/restore, lost update or
		// endpoint cleared by another path). Republish, throttled so a stale
		// peers response cannot cause a request on every poll.
		if last := d.directPubSelfAt[nid]; !last.IsZero() && now.Sub(last) < directPubSelfHealInterval {
			d.mu.Unlock()
			return
		}
		d.directPubSelfAt[nid] = now
	} else {
		// Hold a changed endpoint for a few seconds: a phone roaming between
		// Wi-Fi and cellular flips the source address repeatedly and publishing
		// every flip churns the peers' candidate lists for no benefit.
		if d.directPubPending[nid] != sig {
			d.directPubPending[nid] = sig
			d.directPubAt[nid] = now
			d.mu.Unlock()
			return
		}
		if now.Sub(d.directPubAt[nid]) < 3*time.Second {
			d.mu.Unlock()
			return
		}
		delete(d.directPubPending, nid)
	}
	d.directPub[nid] = sig
	d.mu.Unlock()
	log.Printf("path %s: publish direct endpoints v4=%q v6=%q nat=%s", nid, ep4, ep6, nat)
	if err := api.SetDirectEndpointsFor(nid, nodeID, token, ep4, ep6, nat); err != nil {
		log.Printf("publish direct endpoints %s: %v", nid, err)
		d.mu.Lock()
		delete(d.directPub, nid)
		d.mu.Unlock()
	}
}

// mappedEndpointFor returns "externalIP:externalPort" only when a NAT
// mapping exists for port, observedIP is non-empty, and the mapping's
// external IP equals the observed public IP. Otherwise it returns "".
func (d *Daemon) mappedEndpointFor(port int, observedIP string) string {
	m, ok := d.nat.mapping(port)
	if !ok || observedIP == "" || m.externalIP != observedIP {
		return ""
	}
	return net.JoinHostPort(m.externalIP, strconv.Itoa(m.externalPort))
}

// probeLoop periodically asks the coordination server's UDP echo for this
// node's public (NAT-observed) IP and advertises publicIP:wgPort as the
// endpoint, so remote peers can attempt a direct hole-punched connection.
func (d *Daemon) probeLoop(nid string) {
	ticker := time.NewTicker(protocol.ProbeIntervalSeconds * time.Second)
	defer ticker.Stop()
	lastIP := ""
	lastLocal := ""
	lastV6 := ""
	lastMapped := ""
	for {
		select {
		case <-ticker.C:
		}
		d.mu.Lock()
		rt := d.nets[nid]
		if rt == nil {
			d.mu.Unlock()
			return
		}
		if rt.path != nil {
			// Relay v2 owns the data plane for now. Keep the loop alive so
			// direct probing resumes if the server disables Relay v2.
			d.mu.Unlock()
			continue
		}
		nc := d.cfg.Networks[nid]
		if nc == nil {
			d.mu.Unlock()
			return
		}
		serverAddr := d.serverForConfigLocked(nc)
		relayAddr := d.relayEP[nid]
		port := nc.Port
		d.mu.Unlock()

		localEP, _ := d.localEndpointForNetworkLocked(nid, port)
		// Prefer the in-band relay whoami (works over the already-live tunnel
		// data path); fall back to the dedicated UDP probe port.
		ip, err := d.probeSelfPublicIP(relayAddr, nid, nc.NodeID, nc.Token, serverAddr)
		if err != nil {
			log.Printf("probe public IP %s: %v", nid, err)
			// Keep whatever we last advertised; the relay group fetch keeps
			// punching regardless.
			if lastIP == "" {
				continue
			}
		}
		epV6 := ""
		if v6, ok := globalIPv6Endpoint(port); ok {
			epV6 = v6
		}

		if ip != "" {
			d.mu.Lock()
			d.selfPub[nid] = ip
			if nc.PublicIP != ip {
				nc.PublicIP = ip
				if err := d.save(); err != nil {
					log.Printf("save public IP %s: %v", nid, err)
				}
			}
			d.mu.Unlock()
		}
		// Automatic gateway mapping: when it is active and its external IP
		// equals this node's relay-observed public IP, advertise the mapped
		// endpoint and mark it so peers punch it before any relay window. A
		// mismatch means carrier-grade NAT above the router — the mapping is
		// unreachable from outside, so keep advertising the observed endpoint
		// and let peers rely on relay windows as before.
		mappedEP := d.mappedEndpointFor(port, ip)
		if ip == lastIP && localEP == lastLocal && epV6 == lastV6 && mappedEP == lastMapped {
			continue
		}
		lastIP = ip
		lastLocal = localEP
		lastV6 = epV6
		lastMapped = mappedEP
		api := newAPIClient(serverAddr, d.ctx)
		if ip != "" {
			ep := net.JoinHostPort(ip, fmt.Sprint(port))
			if mappedEP != "" {
				ep = mappedEP
			}
			if err := api.SetEndpointFor(nid, nc.NodeID, nc.Token, ep, localEP, mappedEP != ""); err != nil {
				log.Printf("set public endpoint %s: %v", nid, err)
				continue
			}
			log.Printf("public endpoint %s: %s (local %s)", nid, ep, localEP)
		}
		if epV6 != "" {
			if err := api.SetEndpointV6For(nid, nc.NodeID, nc.Token, epV6); err != nil {
				log.Printf("set v6 endpoint %s: %v", nid, err)
				continue
			}
			log.Printf("v6 endpoint %s: %s", nid, epV6)
		}
	}
}

// qualityLoop is the per-network health watchdog. Every qualityIntervalSec it
// samples the data plane per peer (handshake age + rx/tx byte deltas) and
// records liveness in rt.quality. When a peer is being served by the relay and
// its path looks dead for qualityDeadBatches consecutive samples — no traffic
// and an old handshake — the watchdog forces the relay to be re-evaluated (all
// candidates re-probed immediately) and re-arms a direct retry, so a relay
// that silently died is not allowed to strand the peer until its next
// scheduled re-probe.
func (d *Daemon) qualityLoop(nid string) {
	ticker := time.NewTicker(qualityIntervalSec * time.Second)
	defer ticker.Stop()
	last := make(map[string]PeerStats)
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
		}
		d.mu.Lock()
		rt := d.nets[nid]
		if rt == nil {
			d.mu.Unlock()
			return
		}
		if rt.path != nil {
			// Relay v2 owns the data plane for now. Keep the loop alive so
			// quality tracking resumes if the server disables Relay v2.
			d.mu.Unlock()
			continue
		}
		tun := rt.tun
		if rt.quality == nil {
			rt.quality = make(map[string]*peerQuality)
			rt.deadSince = make(map[string]int64)
		}
		if tun == nil {
			d.mu.Unlock()
			continue
		}
		stats, err := tun.Stats()
		if err != nil {
			d.mu.Unlock()
			continue
		}
		forced := d.qualityTick(nid, rt, stats, time.Now().Unix(), last)
		d.mu.Unlock()
		if forced && len(d.relayCands[nid]) > 0 {
			// Re-probe every candidate immediately, outside d.mu.
			d.selectRelay(nid, d.relayCands[nid])
		}
	}
}

// qualityTick updates rt.quality for every peer in stats from the byte/handshake
// snapshot, tracks relay-path death, and returns whether the watchdog tripped
// (a relay-served peer whose path stayed dead across the required batches), in
// which case the caller must re-select the relay and re-arm direct retries.
// Caller must hold d.mu. last maps peer public key -> previous snapshot.
func (d *Daemon) qualityTick(nid string, rt *netRuntime, stats map[string]PeerStats, now int64, last map[string]PeerStats) bool {
	if rt.quality == nil {
		rt.quality = make(map[string]*peerQuality)
		rt.deadSince = make(map[string]int64)
	}
	var forced bool
	for pub, ps := range stats {
		var lastPS PeerStats
		if le, ok := last[pub]; ok {
			lastPS = le
		} else {
			lastPS = ps
		}
		last[pub] = ps
		rx := ps.RxBytes - lastPS.RxBytes
		if rx < 0 {
			rx = 0
		}
		tx := ps.TxBytes - lastPS.TxBytes
		if tx < 0 {
			tx = 0
		}
		hsAge := now - ps.LastHandshakeSec
		if hsAge < 0 {
			hsAge = 0
		}
		active := rx > 0 || tx > 0 || hsAge < qualityHandshakeStaleSec
		q := rt.quality[pub]
		if q == nil {
			q = &peerQuality{}
			rt.quality[pub] = q
		}
		q.Active = active
		q.HandshakeAge = hsAge
		q.RxRate = rx
		q.TxRate = tx

		id := rt.peerIDs[pub]
		if id == "" {
			// Tests and legacy state may key peerDirect by public key.
			id = pub
		}
		pd, ok := rt.peerDirect[id]
		if !ok {
			delete(rt.deadSince, pub)
			continue
		}
		if pd.mode == "direct" {
			// A direct path can pass a handshake yet carry no return traffic
			// (e.g. the peer's advertised port is stable inbound, but its
			// Docker/NAT rewrites the reply source port). Direct staleness is
			// normally handled by handshake age, which stays fresh because the
			// handshake itself succeeds. Fall back to the relay when TX is
			// flowing and RX is completely absent for several samples.
			if tx >= directDeadMinBytes && rx == 0 {
				dead := rt.deadSince[pub]
				if dead == 0 {
					rt.deadSince[pub] = now
					continue
				}
				if now-dead < int64((qualityDeadBatches-1)*qualityIntervalSec) {
					continue
				}
				pd.mode = "relay"
				pd.locked = false
				pd.cands = nil
				pd.tried = true
				pd.badDirect = pd.lastDir
				pd.dirSince = now
				log.Printf("path %s: peer %s direct path one-way for %ds (tx=%dB rx=0) -> relay", nid, id, now-dead, tx)
				delete(rt.deadSince, pub)
				continue
			}
			delete(rt.deadSince, pub)
			continue
		}
		if pd.mode != "relay" {
			delete(rt.deadSince, pub)
			continue
		}
		if active {
			delete(rt.deadSince, pub)
			continue
		}
		dead := rt.deadSince[pub]
		if dead == 0 {
			rt.deadSince[pub] = now
			continue
		}
		if now-dead < int64((qualityDeadBatches-1)*qualityIntervalSec) {
			continue
		}
		// Relay path has been dead long enough: re-arm a direct attempt
		// (the state machine re-evaluates at the next poll) and force a
		// fresh relay selection so a different candidate (or a recovered
		// primary) can take over.
		pd.dirSince = 0
		pd.badDirect = ""
		d.relaySelAt[nid] = 0
		log.Printf("path %s: peer %s relay path dead for %ds hsa=%ds -> forcing relay re-select + direct retry", nid, id, now-dead, hsAge)
		delete(rt.deadSince, pub)
		forced = true
	}
	return forced
}

// probeSelfPublicIP learns this node's public IP, preferring an in-band relay
// whoami (which rides the same relay port the tunnel already uses) and falling
// back to the dedicated server UDP probe port.
func (d *Daemon) probeSelfPublicIP(relayAddr, nid, nodeID, token, serverAddr string) (string, error) {
	if relayAddr != "" {
		ep, err := relayWhoami(relayAddr)
		if err == nil && ep != "" {
			ip, _, err := net.SplitHostPort(ep)
			if err == nil {
				return ip, nil
			}
		}
		// Fall through to the dedicated probe on whoami failure.
	}
	return probePublicIP(serverProbeAddr(serverAddr), nid, nodeID, token)
}

// selectRelay picks the best relay candidate for a network's data plane by
// measuring whoami RTT to every candidate (throttled to relaySelectSec per
// network). It returns the endpoint to use; callers feed it to the peer
// resolver and probe loop. Selection logic:
//
//   - A single candidate is used without probing (happy path, no relay churn).
//   - The current selection is kept when its RTT stays within tolerance of
//     the best (1.5x + 20ms), so small latency noise does not flap the plane.
//   - A candidate that fails whoami (unreachable relay/dead socket) is treated
//     as infinitely far and skipped; if all fail, the previous selection is
//     kept and a later poll re-attempts.
//
// The measurement is a network round-trip, so it runs without holding d.mu.
func (d *Daemon) selectRelay(nid string, cands []string) string {
	if len(cands) == 0 {
		return ""
	}
	if len(cands) == 1 {
		// Single candidate: use it directly. Relay data plane is the primary
		// and only choice; probing would add pointless latency to every poll.
		return cands[0]
	}
	d.mu.Lock()
	now := time.Now().UnixMilli()
	if now-d.relaySelAt[nid] < int64(relaySelectSec*1000) {
		prev := d.relayEP[nid]
		d.mu.Unlock()
		return prev
	}
	cur := d.relayEP[nid]
	d.mu.Unlock()

	rinkey := func(ep string) string { return nid + "|" + ep }
	bestEP := ""
	bestRTT := int64(math.MaxInt64)
	for _, ep := range cands {
		start := time.Now()
		_, err := relayWhoami(ep)
		rtt := time.Since(start).Milliseconds()
		d.mu.Lock()
		if err != nil {
			// The candidate is unreachable right now. Drop any cached RTT so
			// pickRelayByRTT cannot mistake a dead relay for "within tolerance"
			// of the best (a stale number that no longer reflects reachability),
			// which would pin the data plane to a relay that just died.
			delete(d.relayRTT, rinkey(ep))
			d.mu.Unlock()
			continue
		}
		d.relayRTT[rinkey(ep)] = rtt
		// Drop RTT cache entries for candidates the server no longer
		// advertises (network changed), so selection never consults ghosts.
		for k := range d.relayRTT {
			if strings.HasPrefix(k, nid+"|") {
				known := false
				for _, c := range cands {
					if k == nid+"|"+c {
						known = true
						break
					}
				}
				if !known {
					delete(d.relayRTT, k)
				}
			}
		}
		d.mu.Unlock()
		if rtt < bestRTT {
			bestEP, bestRTT = ep, rtt
		}
	}
	if bestEP == "" {
		// Every candidate unreachable: keep whatever we had; a later poll
		// re-selects once connectivity returns.
		d.mu.Lock()
		prev := d.relayEP[nid]
		d.relaySelAt[nid] = now
		d.mu.Unlock()
		return prev
	}

	sel := pickRelayByRTT(cands, cur, bestEP, bestRTT, d.relayRTT, rinkey)
	if sel != cur {
		log.Printf("relay select %s: %s (%.0fms) over %s", nid, sel, float64(bestRTT), cur)
	}
	d.mu.Lock()
	if sel != d.relayEP[nid] {
		// The data plane endpoint changed; reset so the observed mapping list
		// (and the relay whoami probe) is re-learned against the new relay.
		d.obsList[nid] = nil
	}
	d.relayEP[nid] = sel
	d.relaySelAt[nid] = now
	d.mu.Unlock()
	return sel
}

// pickRelayByRTT is the pure selection policy: pick the best candidate by
// measured RTT, but keep the current relay when its RTT stays within tolerance
// of the best (1.5x + 20ms) so healthy sessions are not flapped by noise.
// rtts is a map (via rinkey) of candidate to last measured millisecond RTT;
// a missing/zero entry means the candidate was unreachable and never wins.
func pickRelayByRTT(cands []string, cur, bestEP string, bestRTT int64, rtts map[string]int64, rinkey func(string) string) string {
	if cur == "" {
		return bestEP
	}
	curRTT := rtts[rinkey(cur)]
	if curRTT <= 0 || curRTT > bestRTT*3/2+20 {
		return bestEP
	}
	return cur
}

// refreshObserved asks the relay for the current set of live peer mappings
// (throttled to observedRefreshSec per network) and caches the last good list.
func (d *Daemon) refreshObserved(nid, relayAddr string) []string {
	if relayAddr == "" {
		return nil
	}
	d.mu.Lock()
	last := d.obsAt[nid]
	now := time.Now().Unix()
	d.mu.Unlock()
	if now-last < observedRefreshSec {
		d.mu.Lock()
		obs := d.obsList[nid]
		d.mu.Unlock()
		return obs
	}
	obs, err := relayGroup(relayAddr)
	d.mu.Lock()
	if err == nil {
		d.obsList[nid] = obs
		d.obsAt[nid] = now
	} else {
		log.Printf("relay group %s: %v", nid, err)
		obs = d.obsList[nid]
	}
	d.mu.Unlock()
	return obs
}

// serverProbeAddr derives the UDP probe address (host:ProbePort) from the
// coordination server's base URL.
func serverProbeAddr(server string) string {
	if u, err := url.Parse(server); err == nil && u.Hostname() != "" {
		return net.JoinHostPort(u.Hostname(), fmt.Sprint(protocol.ProbePort))
	}
	return net.JoinHostPort(server, fmt.Sprint(protocol.ProbePort))
}

// probePublicIP sends one UDP probe to the server and returns the public IP
// the server observed for us.
func probePublicIP(probeAddr, nid, nodeID, token string) (string, error) {
	raddr, err := resolveUDPHostCached(probeAddr)
	if err != nil {
		return "", err
	}
	conn, err := dialUDPProtected("udp", nil, raddr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	payload, _ := json.Marshal(map[string]string{"networkId": nid, "nodeId": nodeID, "token": token})
	if _, err := conn.Write(payload); err != nil {
		return "", err
	}
	buf := getSmallBuf()
	defer putSmallBuf(buf)
	n, err := conn.Read(buf)
	if err != nil {
		return "", err
	}
	var resp struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.Unmarshal(buf[:n], &resp); err != nil {
		return "", err
	}
	ip, _, err := net.SplitHostPort(resp.Endpoint)
	if err != nil {
		return "", err
	}
	return ip, nil
}

// relayControl exchanges one control packet with a network's relay port.
// The relay answers control packets in-band and never forwards them; the
// request and reply share a single UDP exchange, so no relay protocol version
// negotiation is needed beyond the in-band prefix.
func relayControl(relayAddr string, req interface{}) ([]byte, error) {
	raddr, err := resolveUDPHostCached(relayAddr)
	if err != nil {
		return nil, err
	}
	conn, err := dialUDPProtected("udp", nil, raddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	full := append([]byte(protocol.RelayCtrlPrefix), payload...)
	if _, err := conn.Write(full); err != nil {
		return nil, err
	}
	buf := getLargeBuf()
	defer putLargeBuf(buf)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return nil, err
		}
		// The relay answers control packets exclusively with control packets,
		// but until every relay is upgraded an old one may fan peer WireGuard
		// traffic back at our probing socket first; skip that noise and wait
		// for the actual reply.
		if n >= len(protocol.RelayCtrlPrefix) &&
			strings.HasPrefix(string(buf[:n]), protocol.RelayCtrlPrefix) {
			return buf[len(protocol.RelayCtrlPrefix):n], nil
		}
	}
}

// relayWhoami asks the relay for the observed source endpoint ("ip:port") of a
// packet from this socket. Behind a cone NAT the public IP is authoritative
// even though the mapped port belongs to this ephemeral socket rather than the
// WireGuard port; that is why callers use the IP only.
func relayWhoami(relayAddr string) (string, error) {
	resp, err := relayControl(relayAddr, map[string]string{"op": protocol.RelayCtrlWhoami})
	if err != nil {
		return "", err
	}
	var out struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.Unmarshal(resp, &out); err != nil {
		return "", err
	}
	return out.Endpoint, nil
}

// relayGroup asks the relay for every other live endpoint on the network's
// relay port. Because the relay forwards our WireGuard tunnel as-is, each
// entry is a peer's current NAT-observed WireGuard endpoint — exactly the
// address a direct punch should target.
func relayGroup(relayAddr string) ([]string, error) {
	resp, err := relayControl(relayAddr, map[string]string{"op": protocol.RelayCtrlGroup})
	if err != nil {
		return nil, err
	}
	var out struct {
		Peers []string `json:"peers"`
	}
	if err := json.Unmarshal(resp, &out); err != nil {
		return nil, err
	}
	return out.Peers, nil
}

// globalIPv6 tries to find a routable global IPv6 address and returns it as
// the WireGuard endpoint "[v6]:port". Global IPv6 has no NAT, so a peer
// reachable over v6 needs neither hole punching nor port forwarding.
func globalIPv6(port int) string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || isVirtualInterfaceName(ifc.Name) {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, _, err := net.ParseCIDR(a.String())
			if err != nil {
				continue
			}
			ip16 := ipn.To16()
			if ip16 == nil {
				continue
			}
			ip, ok := netip.AddrFromSlice(ip16)
			if !ok || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsPrivate() || !ip.IsGlobalUnicast() {
				continue
			}
			return net.JoinHostPort(ipn.String(), fmt.Sprint(port))
		}
	}
	return ""
}

func globalIPv6Endpoint(port int) (string, bool) {
	ep := globalIPv6(port)
	return ep, ep != ""
}

// Leave stops and forgets a network's tunnel but keeps the server-side node
// so the owner can still see this device. Empty nid leaves all networks.
func (d *Daemon) Leave(nid string) error {
	d.mu.Lock()
	if nid == "" {
		ids := make([]string, 0, len(d.cfg.Networks))
		for id := range d.cfg.Networks {
			ids = append(ids, id)
			d.leaveLocked(id)
		}
		err := d.save()
		d.mu.Unlock()
		d.syncDNSConfigs()
		for _, id := range ids {
			go d.markNodeOfflineBestEffort(id)
		}
		return err
	}
	if _, ok := d.cfg.Networks[nid]; !ok {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	d.leaveLocked(nid)
	err := d.save()
	d.mu.Unlock()
	d.syncDNSConfigs()
	go d.markNodeOfflineBestEffort(nid)
	return err
}

// markNodeOfflineBestEffort tells the server this node is offline right away,
// instead of leaving peers to wait for the 60s LastSeen TTL. It is best-effort:
// leaving the tunnel still succeeds if the coordination server is unreachable.
func (d *Daemon) markNodeOfflineBestEffort(nid string) {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil || nc.Active || nc.Token == "" {
		d.mu.Unlock()
		return
	}
	api, _, err := d.apiForNetworkLocked(nid)
	token := nc.Token
	d.mu.Unlock()
	if err != nil {
		return
	}
	if err := api.MarkNodeOffline(nid, token); err != nil {
		log.Printf("mark node offline %s: %v", nid, err)
	}
}

func (d *Daemon) leaveLocked(nid string) {
	if rt := d.nets[nid]; rt != nil {
		rt.shutdown()
		delete(d.nets, nid)
	}
	if nc := d.cfg.Networks[nid]; nc != nil {
		nc.Active = false
		if nc.Port != 0 {
			d.nat.unclaim(nc.Port)
			d.nat.unclaimDirect(nc.Port)
		}
	}
	delete(d.netErrs, nid)
	delete(d.lanNATErrs, nid)
	delete(d.lanNATRoutes, nid)
	delete(d.retryPending, nid)
	delete(d.retryAttempts, nid)
	delete(d.suffixRoutes, nid)
	delete(d.suffixRoutesSig, nid)
	delete(d.learnedRoutePrefixes, nid)
	delete(d.plannedBasePeers, nid)
	delete(d.routeApplyFallback, nid)
	delete(d.routePrefixConflicts, nid)
	delete(d.sameLANPeers, nid)
	delete(d.routeSkipLogged, nid)
	delete(d.peerSnapshots, nid)
	delete(d.infoSnapshots, nid)
	d.applyLANNATLocked()
	d.applyRelayGatewayLocked()
	d.refreshOpenWRTInputRulesLocked()
	d.broadcastRouteWakeLocked()
}

// Poke sends a few UDP datagrams to a peer's virtual IP. The packets are
// routed through the WireGuard TUN, which forces the peer to re-handshake and
// refreshes both sides' NAT mappings when a direct path has gone stale.
func (d *Daemon) Poke(target string) error {
	ip := net.ParseIP(strings.TrimSpace(target))
	if ip == nil || ip.To4() == nil {
		return errors.New("目标必须是有效的 IPv4 地址")
	}
	d.mu.Lock()
	found := false
	for _, nc := range d.cfg.Networks {
		if nc == nil || !nc.Active || nc.Subnet == "" || nc.IP == target {
			continue
		}
		if _, subnet, err := net.ParseCIDR(nc.Subnet); err == nil && subnet.Contains(ip) {
			found = true
			break
		}
	}
	d.mu.Unlock()
	if !found {
		return errors.New("目标不在已连接的虚拟网络中")
	}
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return fmt.Errorf("唤醒失败：%w", err)
	}
	defer conn.Close()
	dst := &net.UDPAddr{IP: ip, Port: 9}
	for i := 0; i < 3; i++ {
		if _, err := conn.WriteToUDP([]byte{0}, dst); err != nil {
			return fmt.Errorf("唤醒失败：%w", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// Rejoin brings a network's tunnel back up.
// Rejoin brings a network's tunnel back up.
func (d *Daemon) Rejoin(nid string) error {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	// Read current state before we release the lock so we can decide whether
	// to probe. nil = unknown, &stateGone = gone, &stateOK = ok.
	currentState := d.serverState[nid]
	d.mu.Unlock()
	// Lazy probe: if the network was previously unknown or ok, check the server
	// now so the user cannot accidentally re-join a deleted network. Run it in
	// the background: over a slow/jittery physical link this HTTP round trip is
	// the dominant latency of Rejoin, and blocking the caller (a UI thread on
	// mobile) made the toggle feel unresponsive. The result lands in
	// d.serverState and is re-checked below; if the probe is still in flight
	// when we reach that check we optimistically proceed and re-check on the
	// next status render.
	if currentState == nil || *currentState == "ok" {
		done := make(chan struct{})
		go func() {
			defer close(done)
			d.pingServerState(nid)
		}()
		// Give the probe a bounded window so a slow network constrains the
		// wait instead of the full HTTP client timeout. This keeps the toggle
		// snappy while still catching a definitively-deleted network quickly.
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	nc = d.cfg.Networks[nid]
	if nc == nil {
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	if d.serverState[nid] != nil && *d.serverState[nid] == "gone" {
		return netGoneErr
	}
	// If already active but tunnel is missing (e.g. VPN service restarted),
	// re-bring-up instead of refusing.
	if nc.Active {
		if d.singleActiveNetwork {
			if d.enforceSingleActiveLocked(nid) {
				if err := d.save(); err != nil {
					log.Printf("save single active network: %v", err)
				}
			}
		}
		if rt := d.nets[nid]; rt != nil && rt.tun != nil {
			return fmt.Errorf("网络 %s 已激活", nid)
		}
		// Tunnel lost — bring it up again.
		if err := d.bringUp(nid); err != nil {
			log.Printf("rejoin bring up %s: %v", nid, err)
		}
		return nil
	}
	nc.Active = true
	if d.singleActiveNetwork {
		d.enforceSingleActiveLocked(nid)
	}
	if err := d.save(); err != nil {
		return err
	}
	if d.cfg.RelayAllowed() {
		d.applyRelayGatewayLocked()
	}
	if err := d.bringUp(nid); err != nil {
		log.Printf("bring up %s: %v", nid, err)
	}
	return nil
}

// Remove tears down the tunnel, deletes the node on the server, and forgets
// the network entirely.
func (d *Daemon) Remove(nid string) error {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	api, _, err := d.apiForNetworkLocked(nid)
	token := nc.Token
	nodeID := nc.NodeID
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := api.RemoveNode(nid, nodeID, token); err != nil {
		// 404: the node was already gone on the server (network deleted by owner).
		// 401: the node was kicked and its token invalidated — server-side cleanup
		// already happened. In either case proceed with local cleanup. Any other
		// error (network unreachable, 403, 500, ...) means the server could not
		// process the removal; keep the local config and surface the error so
		// the caller can retry.
		if se, ok := err.(*httpStatusErr); !ok || (se.code != 404 && se.code != 401) {
			return fmt.Errorf("remove node %s from server: %w", nid, err)
		}
	}
	d.mu.Lock()
	if !d.networkTokenCurrentLocked(nid, token) {
		d.mu.Unlock()
		return nil
	}
	d.leaveLocked(nid)
	delete(d.cfg.Networks, nid)
	delete(d.serverState, nid)
	err = d.save()
	d.mu.Unlock()
	d.syncDNSConfigs()
	return err
}

// SetOfficialHub enables or disables the coordination server's official relay
// Hub for a network this node owns. Disabling removes the Hub node, which also
// stops any public ingress that depends on it.
func (d *Daemon) SetOfficialHub(nid string, enabled bool) error {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	api, _, err := d.apiForNetworkLocked(nid)
	token := nc.Token
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if enabled {
		if err := api.EnableOfficialHub(nid, token); err != nil {
			var se *httpStatusErr
			if errors.As(err, &se) && se.code == 404 {
				return fmt.Errorf("服务端不支持中继HUB，请检查服务端版本")
			}
			return wrapNetGone(err)
		}
		return nil
	}
	info, err := api.NetworkInfo(nid, token)
	if err != nil {
		return wrapNetGone(err)
	}
	if info.HubNodeID == "" {
		return nil
	}
	for _, node := range info.Nodes {
		if node.ID == info.HubNodeID {
			return wrapNetGone(api.KickNode(nid, token, info.HubNodeID))
		}
	}
	return nil
}

// UpdateSettings updates the network name, subnet and/or join-approval
// requirement for a network this node owns. Changing the subnet re-allocates
// every member's IP on the server; this node itself picks the new IP up via
// the poll loop.
func (d *Daemon) UpdateSettings(nid, name, subnet string, approvalRequired *bool, opts ...shareOpt) error {
	var so shareOpt
	for _, o := range opts {
		if o.description != nil {
			so.description = o.description
		}
		if o.tags != nil {
			so.tags = o.tags
		}
		if o.visibility != nil {
			so.visibility = o.visibility
		}
		if o.dnsLabel != nil {
			so.dnsLabel = o.dnsLabel
		}
		if o.dnsEnabled != nil {
			so.dnsEnabled = o.dnsEnabled
		}
	}
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	if subnet != "" && subnet != nc.Subnet {
		for other, oc := range d.cfg.Networks {
			if other != nid && subnetsOverlap(subnet, oc.Subnet) {
				d.mu.Unlock()
				return fmt.Errorf("网段 %s 与已加入网络 %s（%s）冲突", subnet, other, oc.Subnet)
			}
		}
	}
	api, _, err := d.apiForNetworkLocked(nid)
	if err != nil {
		d.mu.Unlock()
		return err
	}
	token := nc.Token
	d.mu.Unlock()

	if err := api.UpdateNetworkSettings(nid, token, name, subnet, approvalRequired, so.description, so.tags, so.visibility, so.dnsLabel, so.dnsEnabled); err != nil {
		return wrapNetGone(err)
	}

	d.mu.Lock()
	cur := d.cfg.Networks[nid]
	if cur == nil || cur.Token != token {
		d.mu.Unlock()
		return nil
	}
	if name != "" {
		cur.Name = name
	}
	if subnet != "" {
		cur.Subnet = subnet
	}
	if so.dnsLabel != nil {
		cur.DNSDomain = strings.TrimSpace(*so.dnsLabel) + ".snet"
	}
	saveErr := d.save()
	d.mu.Unlock()
	if saveErr != nil {
		return saveErr
	}

	// Enabling .snet may auto-generate the subdomain and Hub DNS IP on the
	// server. Pull the authoritative values now so the very next status
	// refresh (and the quick-services enable flow) sees the new domain without
	// waiting for the background peer sync. This round trip also runs outside
	// d.mu so an unreachable server cannot stall Status.
	if so.dnsLabel != nil || so.dnsEnabled != nil {
		if st, perr := api.PeersState(nid, token, false); perr == nil {
			d.mu.Lock()
			if cur := d.cfg.Networks[nid]; cur != nil && cur.Token == token {
				cur.DNSDomain = st.DNSDomain
				cur.DNSIP = st.DNSIP
				saveErr = d.save()
			}
			d.mu.Unlock()
		}
	}
	return saveErr
}

// coordinationDomainSuffix returns the registrable domain of a coordination
// server URL. Public ingress domains may not use it or its subdomains.
func coordinationDomainSuffix(serverURL string) string {
	u, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if net.ParseIP(host) != nil {
		return ""
	}
	base, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || base == "" {
		return host
	}
	return strings.ToLower(base)
}

func ingressDomainHitsCoordination(serverURL, domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	s := coordinationDomainSuffix(serverURL)
	return s != "" && (d == s || strings.HasSuffix(d, "."+s))
}

// IngressRoutes returns public ingress mappings. includeDisabled is only
// valid for owner/admin callers and is used by the configuration dialog.
func (d *Daemon) IngressRoutes(nid string, includeDisabled ...bool) ([]protocol.IngressRoute, error) {
	return d.IngressRoutesContext(nil, nid, includeDisabled...)
}

func (d *Daemon) IngressRoutesContext(ctx context.Context, nid string, includeDisabled ...bool) ([]protocol.IngressRoute, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return nil, err
	}
	all := len(includeDisabled) > 0 && includeDisabled[0]
	return snap.api.IngressRoutes(nid, snap.token, all)
}

func (d *Daemon) CreateIngress(nid string, req protocol.CreateIngressReq) (protocol.IngressRoute, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return protocol.IngressRoute{}, err
	}
	if req.Domain != "" && ingressDomainHitsCoordination(snap.server, req.Domain) {
		return protocol.IngressRoute{}, fmt.Errorf("不能使用协调服务器域名或其子域名")
	}
	return snap.api.CreateIngress(nid, snap.token, req)
}

func (d *Daemon) UpdateIngress(nid, routeID string, req protocol.UpdateIngressReq) (protocol.IngressRoute, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return protocol.IngressRoute{}, err
	}
	if req.Domain != "" && ingressDomainHitsCoordination(snap.server, req.Domain) {
		return protocol.IngressRoute{}, fmt.Errorf("不能使用协调服务器域名或其子域名")
	}
	return snap.api.UpdateIngress(nid, snap.token, routeID, req)
}

func (d *Daemon) DeleteIngress(nid, routeID string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return snap.api.DeleteIngress(nid, snap.token, routeID)
}

func (d *Daemon) SetRouteIngressAllowed(nid, cidr string, allow bool) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return snap.api.SetRouteIngressAllowed(nid, snap.token, cidr, allow)
}

func (d *Daemon) SetIngressMappingConsent(nid, routeID string, allow bool) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return snap.api.SetIngressMappingConsent(nid, snap.token, routeID, allow)
}

func (d *Daemon) SetIngressAllowed(nid string, allow bool) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return snap.api.SetIngressAllowed(nid, snap.token, snap.nodeID, allow)
}

// SetNodeRole updates a peer node's role within a network this node owns.
func (d *Daemon) SetNodeRole(nid, nodeID, role string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	if err := snap.api.SetNodeRole(nid, snap.token, nodeID, role); err != nil {
		return wrapNetGone(err)
	}
	// Reflect an ownership transfer immediately. Without this the status
	// endpoint would keep reporting owner=true until the next peer poll
	// reconciles the role, and the UI would still show creator controls.
	if strings.EqualFold(role, "owner") {
		d.mu.Lock()
		if cur := d.cfg.Networks[nid]; cur != nil && cur.Token == snap.token {
			isSelf := nodeID == cur.NodeID
			if cur.Owner != isSelf {
				cur.Owner = isSelf
				if err := d.save(); err != nil {
					log.Printf("save local owner after transfer %s: %v", nid, err)
				}
			}
		}
		d.mu.Unlock()
	}
	return nil
}

// applyRelayGatewayLocked (re)configures the local relay gateway according to
// the current configuration and records the outcome. Caller must hold d.mu.
//
// When the gateway is disabled the previous error is cleared and the node
// stops advertising itself as a gateway. When it is enabled the forwarding
// and NAT rules are installed; a failure is kept in d.relayErr and reported
// to the coordination server, so the routes delegated to this node stay
// pending instead of blackholing traffic.
// applyLANNATLocked rebuilds local LAN NAT rules from the current per-network
// switches and active delegated routes. Caller must hold d.mu.
//
// PF on macOS can block for seconds while the anchor is loaded. The rule set is
// therefore snapshotted under d.mu and applied by one serialized goroutine;
// daemon status and unrelated UI operations must never wait on pfctl.
func (d *Daemon) applyLANNATLocked() {
	if !lanNATSupported() {
		return
	}
	nids := make([]string, 0, len(d.cfg.Networks))
	for nid := range d.cfg.Networks {
		nids = append(nids, nid)
	}
	sort.Strings(nids)
	specs := make([]lanNATSpec, 0, len(nids))
	for _, nid := range nids {
		nc := d.cfg.Networks[nid]
		if nc == nil || !nc.LANNAT || !nc.Active {
			delete(d.lanNATErrs, nid)
			continue
		}
		routes := d.lanNATRoutes[nid]
		if len(routes) == 0 {
			delete(d.lanNATErrs, nid)
			continue
		}
		rt := d.nets[nid]
		if rt == nil || rt.tun == nil {
			d.lanNATErrs[nid] = "隧道尚未就绪"
			continue
		}
		delete(d.lanNATErrs, nid)
		specs = append(specs, lanNATSpec{NetworkID: nid, TUN: rt.tun.InterfaceName(), Routes: append([]string(nil), routes...)})
	}
	if len(specs) == 0 {
		if d.lanNATClean && d.lanNATPendingKey == "" {
			return
		}
		if lanNATAsync() {
			d.lanNATSeq++
			seq := d.lanNATSeq
			d.lanNATPendingKey = ""
			d.lanNATClean = true
			go d.runLANNATAsync(seq, nil, nil, "")
			return
		}
		if err := teardownLANNAT(); err != nil {
			log.Printf("LAN NAT teardown failed: %v", err)
		} else {
			log.Printf("LAN NAT disabled: local rules cleared")
		}
		d.lanNATKey = ""
		d.lanNATClean = true
		return
	}
	ifaces := lanNATInterfaces()
	if len(ifaces) == 0 {
		for _, spec := range specs {
			d.lanNATErrs[spec.NetworkID] = "未检测到可用的本地 LAN 接口"
		}
		return
	}
	key := lanNATRuleKey(specs, ifaces)
	if key == d.lanNATKey || key == d.lanNATPendingKey {
		return
	}
	d.lanNATClean = false
	if lanNATAsync() {
		d.lanNATSeq++
		seq := d.lanNATSeq
		d.lanNATPendingKey = key
		go d.runLANNATAsync(seq, specs, ifaces, key)
		return
	}
	if err := setupLANNAT(specs, ifaces); err != nil {
		for _, spec := range specs {
			d.lanNATErrs[spec.NetworkID] = describeRelayGatewayError(err)
		}
		log.Printf("LAN NAT setup failed: %v", err)
		return
	}
	d.lanNATKey = key
	for _, spec := range specs {
		delete(d.lanNATErrs, spec.NetworkID)
	}
	log.Printf("LAN NAT active: %s interfaces=%v", lanNATSpecSummary(specs), ifaces)
}

func lanNATSpecSummary(specs []lanNATSpec) string {
	parts := make([]string, 0, len(specs))
	for _, spec := range specs {
		parts = append(parts, fmt.Sprintf("%s via %s routes=%v", spec.NetworkID, spec.TUN, spec.Routes))
	}
	return strings.Join(parts, "; ")
}

// runLANNATAsync serializes PF changes and publishes only the newest result.
// It never holds d.mu while executing pfctl or reading interfaces.
func (d *Daemon) runLANNATAsync(seq uint64, specs []lanNATSpec, ifaces []string, key string) {
	d.lanNATApplyMu.Lock()
	defer d.lanNATApplyMu.Unlock()

	d.mu.Lock()
	current := seq == d.lanNATSeq
	d.mu.Unlock()
	if !current {
		return
	}

	var err error
	if len(specs) == 0 {
		err = teardownLANNAT()
	} else {
		err = setupLANNAT(specs, ifaces)
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if seq != d.lanNATSeq {
		return
	}
	d.lanNATPendingKey = ""
	if err != nil {
		d.lanNATKey = ""
		d.lanNATClean = false
		if len(specs) == 0 {
			log.Printf("LAN NAT teardown failed: %v", err)
			return
		}
		for _, spec := range specs {
			d.lanNATErrs[spec.NetworkID] = describeRelayGatewayError(err)
		}
		log.Printf("LAN NAT setup failed: %v", err)
		return
	}
	if len(specs) == 0 {
		d.lanNATKey = ""
		d.lanNATClean = true
		log.Printf("LAN NAT disabled: local rules cleared")
		return
	}
	d.lanNATKey = key
	d.lanNATClean = false
	for _, spec := range specs {
		delete(d.lanNATErrs, spec.NetworkID)
	}
	log.Printf("LAN NAT active: %s interfaces=%v", lanNATSpecSummary(specs), ifaces)
}

// setRelayGatewayRoutesLocked records the active delegated CIDRs served by
// this node and reapplies the gateway rules when they change, so PF NAT can
// target the actual egress interface of each destination on macOS.
func (d *Daemon) setRelayGatewayRoutesLocked(nid string, routes []string) {
	clean := append([]string(nil), routes...)
	sort.Strings(clean)
	clean = dedupeSortedStrings(clean)
	old := d.relayGatewayRoutes[nid]
	if equalStringSlices(old, clean) {
		return
	}
	if d.relayGatewayRoutes == nil {
		d.relayGatewayRoutes = make(map[string][]string)
	}
	if len(clean) == 0 {
		delete(d.relayGatewayRoutes, nid)
	} else {
		d.relayGatewayRoutes[nid] = clean
	}
	d.applyRelayGatewayLocked()
}

func dedupeSortedStrings(items []string) []string {
	if len(items) < 2 {
		return items
	}
	out := items[:1]
	for _, item := range items[1:] {
		if item != out[len(out)-1] {
			out = append(out, item)
		}
	}
	return out
}

// relayGatewayPlanLocked builds the current relay gateway rule plan. Caller
// must hold d.mu.
func (d *Daemon) relayGatewayPlanLocked() relayGatewayPlan {
	subnets := relayGatewaySubnets(d.cfg.Networks)
	sort.Strings(subnets)
	subnets = dedupeSortedStrings(subnets)
	var destinations []string
	for _, routes := range d.relayGatewayRoutes {
		destinations = append(destinations, routes...)
	}
	sort.Strings(destinations)
	destinations = dedupeSortedStrings(destinations)
	var tunnels []string
	for _, rt := range d.nets {
		if rt == nil || rt.tun == nil {
			continue
		}
		if iface := strings.TrimSpace(rt.tun.InterfaceName()); iface != "" {
			tunnels = append(tunnels, iface)
		}
	}
	sort.Strings(tunnels)
	tunnels = dedupeSortedStrings(tunnels)
	return relayGatewayPlan{Subnets: subnets, Destinations: destinations, TunnelInterfaces: tunnels}
}

func relayGatewayPlanKey(plan relayGatewayPlan) string {
	return strings.Join(plan.Subnets, ",") + "|" + strings.Join(plan.Destinations, ",") + "|" + strings.Join(plan.TunnelInterfaces, ",")
}

func (d *Daemon) applyRelayGatewayLocked() {
	plan := d.relayGatewayPlanLocked()
	subnets := plan.Subnets
	if !d.cfg.RelayAllowed() || len(subnets) == 0 {
		d.relayErr = ""
		if d.relayGatewayClean {
			return
		}
		if d.relayGatewayKey == "" && d.relayGatewayPendingKey == "" {
			d.relayGatewaySubnets = nil
			d.relayGatewayClean = true
			return
		}
		oldPlan := relayGatewayPlan{Subnets: append([]string(nil), d.relayGatewaySubnets...)}
		if lanNATAsync() {
			d.relayGatewaySeq++
			seq := d.relayGatewaySeq
			d.relayGatewayPendingKey = ""
			d.relayGatewayClean = true
			go d.runRelayGatewayAsync(seq, oldPlan, "", false)
			return
		}
		_ = teardownRelayGateway(oldPlan.Subnets)
		d.relayGatewayKey = ""
		d.relayGatewaySubnets = nil
		d.relayGatewayClean = true
		log.Printf("relay gateway disabled: rules cleared")
		go d.publishRelayCapabilityAsync()
		return
	}
	key := relayGatewayPlanKey(plan)
	if key == d.relayGatewayKey || key == d.relayGatewayPendingKey {
		return
	}
	d.relayGatewayClean = false
	if lanNATAsync() {
		d.relayGatewaySeq++
		seq := d.relayGatewaySeq
		d.relayGatewayPendingKey = key
		go d.runRelayGatewayAsync(seq, plan, key, true)
		return
	}
	if err := setupRelayGateway(plan); err != nil {
		d.relayErr = describeRelayGatewayError(err)
		d.relayGatewayKey = ""
		d.relayGatewaySubnets = nil
		log.Printf("relay gateway setup failed: %v", err)
		go d.publishRelayCapabilityAsync()
		return
	}
	d.relayErr = ""
	d.relayGatewayKey = key
	d.relayGatewaySubnets = append([]string(nil), plan.Subnets...)
	d.relayGatewayClean = false
	log.Printf("relay gateway active: subnets=%v destinations=%v", plan.Subnets, plan.Destinations)
	go d.publishRelayCapabilityAsync()
}

// runRelayGatewayAsync applies a relay-gateway PF/IP-forwarding plan outside
// d.mu. Only the newest plan publishes its result.
func (d *Daemon) runRelayGatewayAsync(seq uint64, plan relayGatewayPlan, key string, enabled bool) {
	d.relayGatewayApplyMu.Lock()
	defer d.relayGatewayApplyMu.Unlock()
	d.mu.Lock()
	current := seq == d.relayGatewaySeq
	d.mu.Unlock()
	if !current {
		return
	}
	var err error
	if enabled {
		err = setupRelayGateway(plan)
	} else {
		err = teardownRelayGateway(plan.Subnets)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if seq != d.relayGatewaySeq {
		return
	}
	d.relayGatewayPendingKey = ""
	if err != nil {
		d.relayErr = describeRelayGatewayError(err)
		d.relayGatewayClean = false
		log.Printf("relay gateway apply failed: %v", err)
		go d.publishRelayCapabilityAsync()
		return
	}
	d.relayErr = ""
	if !enabled {
		d.relayGatewayKey = ""
		d.relayGatewaySubnets = nil
		d.relayGatewayClean = true
		log.Printf("relay gateway disabled: rules cleared")
		go d.publishRelayCapabilityAsync()
		return
	}
	d.relayGatewayKey = key
	d.relayGatewaySubnets = append([]string(nil), plan.Subnets...)
	d.relayGatewayClean = false
	log.Printf("relay gateway active: subnets=%v destinations=%v", plan.Subnets, plan.Destinations)
	go d.publishRelayCapabilityAsync()
}

// publishRelayCapabilityLocked reports this node's gateway capability to the
// coordination server for every joined network. Caller must hold d.mu.
//
// The report is sent for all networks because the switch is device-wide: a
// gateway that forwards for one network can forward for all of them.
func (d *Daemon) publishRelayCapabilityLocked() {
	// Callers hold d.mu; schedule the HTTP work asynchronously so a slow
	// coordination server never blocks Join/Create/status.
	d.publishRelayCapabilityAsync()
}

// publishRelayCapabilityAsync reports the gateway capability without blocking
// the caller. The HTTP calls run outside the daemon lock so a slow server
// cannot stall the control API or the daemon startup.
func (d *Daemon) publishRelayCapabilityAsync() {
	d.relayCapabilityMu.Lock()
	if d.relayCapabilityRunning {
		d.relayCapabilityPending = true
		d.relayCapabilityMu.Unlock()
		return
	}
	d.relayCapabilityRunning = true
	d.relayCapabilityMu.Unlock()
	go func() {
		for {
			d.publishRelayCapabilityOnce()
			d.relayCapabilityMu.Lock()
			if d.relayCapabilityPending {
				d.relayCapabilityPending = false
				d.relayCapabilityMu.Unlock()
				continue
			}
			d.relayCapabilityRunning = false
			d.relayCapabilityMu.Unlock()
			return
		}
	}()
}

func (d *Daemon) publishRelayCapabilityOnce() {
	d.mu.Lock()
	plan := d.relayGatewayPlanLocked()
	subnets := plan.Subnets
	key := relayGatewayPlanKey(plan)
	applied := relayGatewaySupported() && d.cfg.RelayAllowed() && d.relayErr == "" &&
		len(subnets) > 0 && d.relayGatewayPendingKey == "" && d.relayGatewayKey == key && !d.relayGatewayClean
	allow := applied
	relayErr := d.relayErr
	if !relayGatewaySupported() {
		relayErr = "当前系统不支持中继网络模式"
	}
	type target struct {
		nid    string
		token  string
		server string
	}
	var targets []target
	for nid, nc := range d.cfg.Networks {
		if nc == nil {
			continue
		}
		targets = append(targets, target{nid: nid, token: nc.Token, server: d.serverForConfigLocked(nc)})
	}
	d.mu.Unlock()
	for _, t := range targets {
		api, err := d.apiForServerLocked(t.server)
		if err != nil {
			log.Printf("report relay capability %s: %v", t.nid, err)
			continue
		}
		if err := api.SetRelayCapability(t.nid, t.token, allow, relayErr); err != nil {
			var se *httpStatusErr
			// Startup may briefly race a token refresh; 401 is retried by
			// the heartbeat after SyncNetworks and should not spam the log.
			if !errors.As(err, &se) || se.code != http.StatusUnauthorized {
				log.Printf("report relay capability %s: %v", t.nid, err)
			}
		}
	}
}

// SetRelayOptions updates the two relay switches of this device:
//
//   - allowRelay makes the device act as a relay gateway for the networks it
//     belongs to. The local gateway setup (IP forwarding + NAT) is applied
//     immediately and a failure is reported to the coordination server.
//   - useRelay controls whether the device honours the network's delegated
//     routes. It defaults to enabled.
//
// The new state is persisted and reported to the server.
// SetLANNAT enables or disables local-LAN NAT for one network. When enabling,
// the network must already have at least one active delegated route.
func (d *Daemon) SetLANNAT(nid string, enabled bool) error {
	if enabled && !lanNATSupported() {
		return errors.New("当前系统不支持 LAN NAT")
	}
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	nc.LANNAT = enabled
	if err := d.save(); err != nil {
		d.mu.Unlock()
		return err
	}
	d.applyLANNATLocked()
	async := lanNATAsync()
	d.mu.Unlock()
	// macOS applies PF rules on a serialized worker. Wait briefly for that
	// worker so the UI can report an actual failure instead of closing the
	// dialog before pfctl has run.
	if async {
		deadline := time.Now().Add(8 * time.Second)
		for {
			d.mu.Lock()
			pending := d.lanNATPendingKey != ""
			errMsg := d.lanNATErrs[nid]
			d.mu.Unlock()
			if !pending {
				if errMsg != "" {
					return errors.New(errMsg)
				}
				return nil
			}
			if time.Now().After(deadline) {
				return errors.New("LAN NAT 规则正在应用，请稍后查看状态")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	d.mu.Lock()
	errMsg := d.lanNATErrs[nid]
	d.mu.Unlock()
	if errMsg != "" {
		return errors.New(errMsg)
	}
	return nil
}

func (d *Daemon) SetRelayOptions(allowRelay, useRelay bool) error {
	if allowRelay && !relayGatewaySupported() {
		return errors.New("当前系统不支持中继网络模式")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg.AllowRelay = allowRelay
	u := useRelay
	d.cfg.UseRelay = &u
	if err := d.save(); err != nil {
		return err
	}
	d.applyRelayGatewayLocked()
	d.publishRelayCapabilityAsync()
	return nil
}

// relayCapabilityHeartbeat re-reports the gateway state periodically. The
// server also performs this reconciliation on every report, so a route that
// was delegated after the switch was enabled is promoted even when the local
// flags have not changed.
func (d *Daemon) relayCapabilityHeartbeat() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
			d.mu.Lock()
			d.applyRelayGatewayLocked()
			d.mu.Unlock()
			d.publishRelayCapabilityAsync()
		}
	}
}

// RelayOptions returns the current relay switches and the last gateway setup
// error, for the status API.
func (d *Daemon) RelayOptions() (allowRelay, useRelay bool, relayErr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg.RelayAllowed(), d.cfg.RelayUsed(), d.relayErr
}

// SetDeviceName changes this device's display name on every joined network.
// The name is persisted locally and re-reported on the next startup.
func (d *Daemon) SetDeviceName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("设备名称不能为空")
	}
	if len([]rune(name)) > 64 {
		return errors.New("设备名称不能超过 64 个字符")
	}
	d.mu.Lock()
	d.cfg.DeviceName = name
	d.hostnameCache = name
	type target struct {
		nid    string
		token  string
		server string
	}
	targets := make([]target, 0, len(d.cfg.Networks))
	for nid, nc := range d.cfg.Networks {
		if nc != nil {
			targets = append(targets, target{nid: nid, token: nc.Token, server: d.serverForConfigLocked(nc)})
		}
	}
	if err := d.save(); err != nil {
		d.mu.Unlock()
		return err
	}
	d.mu.Unlock()
	var firstErr error
	for _, t := range targets {
		api, err := d.apiForServerLocked(t.server)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("更新设备名称失败: %w", err)
			}
			continue
		}
		if err := api.RenameDeviceWithCapabilities(t.nid, t.token, name, d.capabilities()); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("更新设备名称失败: %w", err)
		}
	}
	return firstErr
}

// publishDeviceNameAsync re-sends the locally saved display name to every
// joined network. SetDeviceName persists the name locally; doing this on
// startup (and after SyncNetworks refreshes node tokens) makes the server-side
// device registry converge even when an earlier rename hit an offline or
// stale-token network.
func (d *Daemon) publishDeviceNameAsync() {
	d.mu.Lock()
	name := strings.TrimSpace(d.cfg.DeviceName)
	type target struct {
		nid    string
		token  string
		server string
	}
	targets := make([]target, 0, len(d.cfg.Networks))
	for nid, nc := range d.cfg.Networks {
		if nc != nil {
			targets = append(targets, target{nid: nid, token: nc.Token, server: d.serverForConfigLocked(nc)})
		}
	}
	d.mu.Unlock()
	if name == "" {
		return
	}
	for _, t := range targets {
		api, err := d.apiForServerLocked(t.server)
		if err != nil {
			log.Printf("report device name %s: %v", t.nid, err)
			continue
		}
		if err := api.RenameDeviceWithCapabilities(t.nid, t.token, name, d.capabilities()); err != nil {
			log.Printf("report device name %s: %v", t.nid, err)
		}
	}
}

// RenameNetworkDevice lets the network owner rename another member's device.
func (d *Daemon) RenameNetworkDevice(nid, nodeID, name string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.RenameNetworkDevice(nid, nodeID, snap.token, name))
}

// SetNodeIP lets the network owner change a member's virtual IPv4 address.
func (d *Daemon) SetNodeIP(nid, nodeID, ip string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.SetNodeIP(nid, nodeID, snap.token, ip))
}

// Gateways returns gateway candidates for a network the caller owns.
func (d *Daemon) Gateways(nid string) ([]protocol.GatewayInfo, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return nil, err
	}
	return snap.api.Gateways(nid, snap.token)
}

// WireGuardConfig exports a standard WireGuard configuration through the
// selected gateway node. The private key is persisted only in the local daemon
// config so it can be shown again from the device card.
func (d *Daemon) WireGuardConfig(nid, gatewayNodeID string) (string, string, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return "", "", err
	}
	cfg, nodeID, err := snap.api.WireGuardConfig(nid, snap.token, gatewayNodeID)
	if err != nil {
		return "", "", err
	}
	if nodeID != "" {
		d.mu.Lock()
		if cur := d.cfg.Networks[nid]; cur != nil && cur.Token == snap.token {
			if d.cfg.WireGuardExports == nil {
				d.cfg.WireGuardExports = make(map[string]WireGuardExport)
			}
			d.cfg.WireGuardExports[nid+"/"+nodeID] = WireGuardExport{
				NodeID:        nodeID,
				NetworkID:     nid,
				GatewayNodeID: gatewayNodeID,
				Config:        cfg,
				CreatedAt:     time.Now().UTC().Format(time.RFC3339),
			}
			if saveErr := d.save(); saveErr != nil {
				d.mu.Unlock()
				return "", "", saveErr
			}
		}
		d.mu.Unlock()
	}
	return cfg, nodeID, nil
}

// WireGuardExports returns locally saved exports for a network, newest first.
func (d *Daemon) WireGuardExports(nid string) []WireGuardExport {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]WireGuardExport, 0)
	for _, e := range d.cfg.WireGuardExports {
		if e.NetworkID == nid {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// routeHitsKnownControlPlaneLocked reports whether a route captures a
// coordination server or relay address already known as a literal IP.
// Hostname endpoints are checked by the server after resolution.
func (d *Daemon) routeHitsKnownControlPlaneLocked(nid, cidr string, nc *NetworkCfg) bool {
	if _, _, err := net.ParseCIDR(cidr); err != nil {
		return false
	}
	candidates := []string{nc.SnetServIP, nc.SnetServURL, d.cfg.DefaultServerIP, d.cfg.DefaultServerURL, d.relayEP[nid]}
	candidates = append(candidates, d.relayCands[nid]...)
	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		host := raw
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			host = u.Hostname()
		} else if h, _, err := net.SplitHostPort(raw); err == nil {
			host = strings.Trim(h, "[]")
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.To4() == nil {
			continue
		}
		if subnetsOverlap(cidr, ip.String()+"/32") {
			return true
		}
	}
	return false
}

// SetRoutes replaces the network's delegated relay routes. Only the network
// SetRoutes replaces the network's delegated relay routes. Only the network
// owner may delegate routes; the server keeps them pending until the target
// node confirms it can act as the gateway.
// Services returns the network's quick-access services.
func (d *Daemon) Services(nid string) ([]NetworkService, error) {
	return d.ServicesContext(nil, nid)
}

func (d *Daemon) ServicesContext(ctx context.Context, nid string) ([]NetworkService, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return nil, err
	}
	return snap.api.Services(nid, snap.token)
}

// SetServices replaces the network's quick-access services (owner only).
func (d *Daemon) SetServices(nid string, services []NetworkService) ([]NetworkService, error) {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return nil, fmt.Errorf("网络 %s 未找到", nid)
	}
	api, _, err := d.apiForNetworkLocked(nid)
	if err != nil {
		d.mu.Unlock()
		return nil, err
	}
	token := nc.Token
	d.mu.Unlock()
	return api.SetServices(nid, token, services)
}

func (d *Daemon) SetRoutes(nid string, routes []protocol.Route) error {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	for _, r := range routes {
		if strings.TrimSpace(r.Domain) != "" {
			if strings.TrimSpace(r.CIDR) != "" {
				d.mu.Unlock()
				return fmt.Errorf("目标路由必须二选一填写 IP/网段或域名")
			}
			if _, err := protocol.NormalizeRouteDomain(r.Domain); err != nil {
				d.mu.Unlock()
				return err
			}
			continue
		}
		if r.IncludeSubdomains {
			d.mu.Unlock()
			return fmt.Errorf("只有域名路由可以包含子域名")
		}
		cidr := strings.TrimSpace(r.CIDR)
		if !strings.Contains(cidr, "/") {
			cidr += "/32"
		}
		if d.routeHitsKnownControlPlaneLocked(nid, cidr, nc) {
			d.mu.Unlock()
			return fmt.Errorf("路由 %s 包含协调服务器或中继地址", cidr)
		}
	}
	api, _, err := d.apiForNetworkLocked(nid)
	if err != nil {
		d.mu.Unlock()
		return err
	}
	token := nc.Token
	d.mu.Unlock()

	if err := api.SetRoutes(nid, token, routes); err != nil {
		var se *httpStatusErr
		if errors.As(err, &se) && se.code == 404 {
			// An older server returns 404 for the unknown /routes endpoint.
			// Only GET /networks/{nid} returning 404 proves the network itself
			// is gone; otherwise report a version/capability mismatch instead
			// of telling the user to clean up a live network.
			if _, infoErr := api.NetworkInfo(nid, token); infoErr != nil {
				return wrapNetGone(infoErr)
			}
			return fmt.Errorf("服务端不支持该功能，请检查服务端版本")
		}
		return err
	}
	return nil
}

// planRelayRoutesLocked merges the network's enabled delegated relay routes
// into the peer routing entries. Caller must hold d.mu.
func (d *Daemon) planRelayRoutesLocked(nid string, nc *NetworkCfg, routes []protocol.Route, peers []protocol.Node, localSubnets []string, selfPublicIP string) ([]protocol.Node, []string, []string) {
	selfID := ""
	if nc != nil {
		selfID = nc.NodeID
	}
	if len(routes) == 0 {
		if d.sameLANPeers != nil {
			delete(d.sameLANPeers, nid)
		}
		delete(d.learnedRoutePrefixes, nid)
		delete(d.routePrefixConflicts, nid)
		d.setRelayGatewayRoutesLocked(nid, nil)
		d.plannedBasePeers[nid] = cloneProtocolNodes(peers)
		d.updateLANNATRoutesLocked(nid, nil)
		return peers, nil, nil
	}
	enabled := expandRelayRoutes(routes, func(route protocol.Route) bool {
		return d.cfg.RouteAllowed(nid, routeRuleKey(route))
	})
	sameLAN := sameLANPeerIDs(peers, localSubnets, selfPublicIP)
	// A confirmed LAN direct data path proves locality even when server
	// public-IP reports are stale or still empty after relay failures.
	if rt := d.nets[nid]; rt != nil && rt.path != nil {
		for id := range rt.path.ConfirmedLANPeerIDs() {
			sameLAN[id] = true
		}
	}
	if d.sameLANPeers == nil {
		d.sameLANPeers = make(map[string]map[string]bool)
	}
	d.sameLANPeers[nid] = sameLAN
	planner := NewRoutePlanner(selfID, true)
	planner.SetSameLANPeers(sameLAN)
	// A prefix already routed through another active local Snet tunnel cannot
	// also be installed on this one: the host route table has a single owner
	// per destination. Skip it here instead of failing ApplyPeers every poll
	// with a route conflict; when the owner is disabled/left, the broadcast
	// wake re-plans this network and it takes over.
	blocked := make(map[string]string)
	for otherNID, oc := range d.cfg.Networks {
		if otherNID == nid || oc == nil || !oc.Active {
			continue
		}
		otherRT := d.nets[otherNID]
		if otherRT == nil || otherRT.tun == nil {
			continue
		}
		for _, prefix := range otherRT.tun.PeerSubnets() {
			if cp := canonicalRoutePrefix(prefix); cp != "" {
				blocked[cp] = otherNID
			}
		}
	}
	planner.SetBlockedPrefixes(blocked)
	served := planner.ServedBySelf(enabled)
	d.setRelayGatewayRoutesLocked(nid, served)
	d.logRelayGatewayRolesLocked(nc, served)
	out := planner.Apply(peers, enabled)
	if conflicts := planner.Conflicts(); len(conflicts) > 0 {
		if d.routePrefixConflicts == nil {
			d.routePrefixConflicts = make(map[string]map[string]string)
		}
		d.routePrefixConflicts[nid] = conflicts
	} else {
		delete(d.routePrefixConflicts, nid)
	}
	d.plannedBasePeers[nid] = cloneProtocolNodes(out)
	out = mergeLearnedPeerRoutes(out, d.activeLearnedPrefixesLocked(nid))
	skipped := planner.Skipped()
	sameLANskipped := planner.SkippedSameLAN()
	d.updateLANNATRoutesLocked(nid, lanNATRemoteRoutes(enabled, selfID, skipped))
	return out, skipped, sameLANskipped
}

// updateLANNATRoutesLocked refreshes the destination list exposed to local
// LAN clients and rebuilds the rules only when the set changed.
func (d *Daemon) updateLANNATRoutesLocked(nid string, routes []string) {
	if !equalStringSlices(d.lanNATRoutes[nid], routes) {
		d.lanNATRoutes[nid] = routes
		d.applyLANNATLocked()
	}
}

// pruneRouteEnabledLocked drops preferences for routes that no longer exist
// on the network. Caller must hold d.mu.
func (d *Daemon) pruneRouteEnabledLocked(nid string, routes []protocol.Route) {
	valid := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		valid[nid+"|"+routeRuleKey(route)] = struct{}{}
	}
	prefix := nid + "|"
	changed := false
	prune := func(m map[string]bool) {
		for key := range m {
			if strings.HasPrefix(key, prefix) {
				if _, ok := valid[key]; !ok {
					delete(m, key)
					changed = true
				}
			}
		}
	}
	prune(d.cfg.RouteEnabled)
	if changed {
		if err := d.save(); err != nil {
			log.Printf("save pruned route preferences %s: %v", nid, err)
		}
	}
}

// SetRouteEnabled stores a per-rule local preference and reapplies the
// network's routing table. A disabled rule stays on the server; this device
// simply stops installing it locally. key is either a CIDR or "domain:<host>".
func (d *Daemon) SetRouteEnabled(nid, key string, enabled bool) error {
	key = strings.TrimSpace(key)
	if strings.HasPrefix(strings.ToLower(key), "domain:") {
		domain, err := protocol.NormalizeRouteDomain(strings.TrimPrefix(strings.ToLower(key), "domain:"))
		if err != nil {
			return fmt.Errorf("无效的域名路由: %w", err)
		}
		key = "domain:" + domain
	} else if _, _, err := net.ParseCIDR(key); err != nil {
		domain, derr := protocol.NormalizeRouteDomain(key)
		if derr != nil {
			return fmt.Errorf("无效的 CIDR: %w", err)
		}
		key = "domain:" + domain
	}
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	changed := d.cfg.SetRouteAllowed(nid, key, enabled)
	if !changed {
		d.mu.Unlock()
		return nil
	}
	if err := d.save(); err != nil {
		d.mu.Unlock()
		return err
	}
	suffixChanged := false
	if nc.Active {
		suffixChanged = d.reconcileSuffixRouteStateLocked(nid)
		d.broadcastRouteWakeLocked()
	}
	d.mu.Unlock()
	if suffixChanged {
		d.syncDNSConfigs()
	}
	return nil
}

// broadcastRouteWakeLocked wakes every active network poll loop so released
// or newly-enabled route prefixes are re-owned/re-planned immediately. Caller
// must hold d.mu.
func (d *Daemon) broadcastRouteWakeLocked() {
	if d.routeWake == nil {
		return
	}
	close(d.routeWake)
	d.routeWake = make(chan struct{})
}

// routeEnabledCopy annotates server routes with the local preference without
// mutating the server response. Caller must not hold d.mu.
func (d *Daemon) routeEnabledCopy(nid string, routes []protocol.Route, peers []protocol.Node) []protocol.Route {
	if len(routes) == 0 {
		return routes
	}
	d.mu.Lock()
	enabled := make([]bool, len(routes))
	for i, route := range routes {
		enabled[i] = d.cfg.RouteAllowed(nid, routeRuleKey(route))
	}
	nc := d.cfg.Networks[nid]
	selfID := ""
	if nc != nil {
		selfID = nc.NodeID
	}
	sameLAN, hasSameLANCache := d.sameLANPeers[nid]
	prefixConflicts := d.routePrefixConflicts[nid]
	d.mu.Unlock()
	if !hasSameLANCache && len(peers) > 0 {
		// The poll loop normally refreshes sameLANPeers before the UI fetches
		// routes; if this response arrives first, derive the set from the
		// response's own node list so the annotation is accurate immediately.
		server := ""
		selfIP := ""
		d.mu.Lock()
		if current := d.cfg.Networks[nid]; current != nil {
			server = d.serverForConfigLocked(current)
			selfIP = d.selfPub[nid]
			if selfIP == "" {
				selfIP = current.PublicIP
			}
		}
		d.mu.Unlock()
		if server != "" {
			sameLAN = sameLANPeerIDs(peers, d.DetectLocalSubnetsForServer(server), selfIP)
		}
	}
	out := make([]protocol.Route, len(routes))
	for i, route := range routes {
		out[i] = route
		value := enabled[i]
		out[i].Enabled = &value
		if route.Status != protocol.RouteStatusActive {
			continue
		}
		conflictCIDR := ""
		conflictOwner := ""
		conflictPrefix := ""
		checkConflict := func(prefix string) bool {
			if owner, ok := prefixConflicts[canonicalRoutePrefix(prefix)]; ok {
				conflictOwner = owner
				conflictPrefix = prefix
				return true
			}
			return false
		}
		if route.Domain != "" {
			for _, prefix := range routeResolvedPrefixes(route) {
				if localLANConflict(prefix) {
					conflictCIDR = prefix
					break
				}
				if checkConflict(prefix) {
					break
				}
			}
		} else {
			if localLANConflict(route.CIDR) {
				conflictCIDR = route.CIDR
			} else {
				checkConflict(route.CIDR)
			}
		}
		sameLANTarget := sameLAN[route.TargetNodeID] && isPublicEgressRoute(route)
		switch {
		case selfID != "" && route.TargetNodeID == selfID:
			out[i].LocalState = protocol.RouteLocalSelf
			out[i].LocalReason = "本机即该目标路由的网关，无需安装隧道路由"
		case sameLANTarget:
			out[i].LocalState = protocol.RouteLocalLANConflict
			out[i].LocalReason = "目标设备与本机在同一局域网，无需经 Snet 转发"
		case conflictOwner != "":
			out[i].LocalState = protocol.RouteLocalLANConflict
			out[i].LocalReason = fmt.Sprintf("目标 %s 已由本机网络 %s 接管，已跳过", conflictPrefix, conflictOwner)
		case conflictCIDR != "":
			out[i].LocalState = protocol.RouteLocalLANConflict
			out[i].LocalReason = fmt.Sprintf("目标 %s 与本地局域网冲突，已跳过", conflictCIDR)
		}
	}
	return out
}

// logSkippedRoutesLocked logs delegated routes that were deliberately not
// installed because they overlap the host's physical LAN. The per-route
// conflict is exposed to the UI through routeEnabledCopy; it must not put the
// whole network into an error state. The message is only written when the set
// changes, so the poll loop does not spam the log. Caller must hold d.mu.
func (d *Daemon) logSkippedRoutesLocked(nid string, skipped, sameLAN []string) {
	if len(skipped) == 0 {
		delete(d.routeSkipLogged, nid)
		return
	}
	sig := strings.Join(skipped, ", ") + "|" + strings.Join(sameLAN, ", ")
	if d.routeSkipLogged == nil {
		d.routeSkipLogged = make(map[string]string)
	}
	if d.routeSkipLogged[nid] == sig {
		return
	}
	d.routeSkipLogged[nid] = sig
	conflicts := d.routePrefixConflicts[nid]
	var lanSkipped, crossNetwork []string
	for _, prefix := range skipped {
		if owner, ok := conflicts[canonicalRoutePrefix(prefix)]; ok {
			crossNetwork = append(crossNetwork, fmt.Sprintf("%s（网络 %s）", prefix, owner))
		} else {
			lanSkipped = append(lanSkipped, prefix)
		}
	}
	if len(sameLAN) > 0 {
		log.Printf("network %s: 目标设备与本机在同一局域网，已跳过公网目标路由: %s", nid, strings.Join(sameLAN, ", "))
	}
	if lanSkipped := diffStrings(lanSkipped, sameLAN); len(lanSkipped) > 0 {
		log.Printf("network %s: 与本地局域网冲突，已跳过: %s", nid, strings.Join(lanSkipped, ", "))
	}
	if len(crossNetwork) > 0 {
		log.Printf("network %s: 目标前缀已由其他本机网络接管，已跳过: %s", nid, strings.Join(crossNetwork, ", "))
	}
}

func diffStrings(all, remove []string) []string {
	if len(remove) == 0 {
		return all
	}
	skip := make(map[string]bool, len(remove))
	for _, s := range remove {
		skip[s] = true
	}
	out := make([]string, 0, len(all))
	for _, s := range all {
		if !skip[s] {
			out = append(out, s)
		}
	}
	return out
}

// logRelayGatewayRolesLocked reports the subnets this node forwards as the
// network's relay gateway. The message is only written when the set changes,
// so the poll loop does not spam the log. Caller must hold d.mu.
func (d *Daemon) logRelayGatewayRolesLocked(nc *NetworkCfg, served []string) {
	if nc == nil {
		return
	}
	key := strings.Join(served, ",")
	if d.relayServed[nc.NodeID] == key {
		return
	}
	d.relayServed[nc.NodeID] = key
	if len(served) == 0 {
		log.Printf("relay gateway %s: no delegated subnet", nc.NodeID)
		return
	}
	log.Printf("relay gateway %s: forwarding %s towards the LAN", nc.NodeID, key)
}

// DetectLocalSubnets enumerates interfaces for the legacy global
// /ctl/local-subnets endpoint.
//
// Deprecated: this is a UI/diagnostic compatibility wrapper only and is not
// used for routing. Per-network code must call DetectLocalSubnetsForServer with
// that network's SnetServ.
func (d *Daemon) DetectLocalSubnets() []string {
	return d.DetectLocalSubnetsForServer(constants.DefaultServer)
}

func (d *Daemon) DetectLocalSubnetsForServer(serverAddr string) []string {
	seen := map[string]struct{}{}
	var result []string
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 {
				continue
			}
			if iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			if iface.Flags&net.FlagPointToPoint != 0 {
				continue
			}
			if isVirtualIface(iface.Name) {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				ipNet, ok := addr.(*net.IPNet)
				if !ok || ipNet.IP.To4() == nil {
					continue
				}
				ip := ipNet.IP.To4()
				if ip[0] == 127 || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
					continue
				}
				// LAN detection must not depend on RFC1918: organizations sometimes
				// use globally-scoped-looking ranges (e.g. 172.168.x.x) on a private
				// LAN. Containment in an actual local interface subnet is what makes
				// a peer local; the daemon excludes virtual/tunnel interfaces above.
				cidr := ipNetCIDR(ipNet)
				if cidr == "" {
					continue
				}
				if _, dup := seen[cidr]; dup {
					continue
				}
				seen[cidr] = struct{}{}
				result = append(result, cidr)
			}
		}
	}
	// Android's Wi-Fi interface is not always visible through net.Interfaces
	// once VpnService owns the default route. Even if enumeration fails, derive
	// the physical LAN prefix from the source address used to reach the
	// coordination server so same-LAN peers are still classified correctly.
	if runtime.GOOS == "windows" {
		result = mergeCIDRs(result, windowsRouteSubnets())
	}
	if d.singleActiveNetwork || runtime.GOOS == "android" {
		if ip, err := LocalIPForServer(serverAddr); err == nil {
			if cidr := localIPv4Subnet24(ip); cidr != "" {
				covered := false
				for _, existing := range result {
					if _, n, err := net.ParseCIDR(existing); err == nil {
						if parsed := net.ParseIP(ip); parsed != nil && n.Contains(parsed.To4()) {
							covered = true
							break
						}
					}
				}
				if !covered {
					result = append(result, cidr)
				}
			}
		}
	}
	return result
}

func localIPv4Subnet24(raw string) string {
	parsed := net.ParseIP(strings.TrimSpace(raw))
	if parsed == nil {
		return ""
	}
	v4 := parsed.To4()
	if v4 == nil || v4[0] == 127 || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() || v4.IsUnspecified() || v4.IsMulticast() {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.0/24", v4[0], v4[1], v4[2])
}

// isVirtualIface returns true for names known to be VPN tunnels or virtual
// bridges that should not be advertised as routable LAN subnets.
func isVirtualIface(name string) bool {
	n := strings.ToLower(name)
	prefixes := []string{"utun", "wg", "tun", "tap", "docker", "br-", "veth", "virbr", "lo", "snet", "wintun"}
	for _, p := range prefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return n == "docker0" || n == "lo0" || n == "lo"
}

// ipNetCIDR returns the CIDR string for an IPNet, computing the network base
// address from the mask.  Example: 192.168.1.100/255.255.255.0 -> "192.168.1.0/24".
func ipNetCIDR(n *net.IPNet) string {
	ip := n.IP.To4()
	if ip == nil {
		return ""
	}
	mask := n.Mask
	ones, bits := mask.Size()
	if bits != 32 {
		return ""
	}
	base := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		base[i] = ip[i] & mask[i]
	}
	return fmt.Sprintf("%s/%d", base.String(), ones)
}

// ApprovePending approves a member's join request on a network this node owns.
func (d *Daemon) ApprovePending(nid, pendingID string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return snap.api.ApprovePending(nid, snap.token, pendingID)
}

// DenyPending rejects a member's join request on a network this node owns.
func (d *Daemon) DenyPending(nid, pendingID string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return snap.api.DenyPending(nid, snap.token, pendingID)
}

// DeleteNetwork deletes a network on the server and forgets it locally.
func (d *Daemon) DeleteNetwork(nid string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	if err := snap.api.DeleteNetwork(nid, snap.token); err != nil {
		return wrapNetGone(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.networkTokenCurrentLocked(nid, snap.token) {
		return nil
	}
	d.leaveLocked(nid)
	delete(d.cfg.Networks, nid)
	return d.save()
}

// Kick removes another member from a network this node owns.
func (d *Daemon) Kick(nid, nodeID string) error {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return err
	}
	return wrapNetGone(snap.api.KickNode(nid, snap.token, nodeID))
}

// ResetCode issues a fresh pairing code for a network this node owns.
func (d *Daemon) ResetCode(nid string) (string, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return "", err
	}
	code, err := snap.api.ResetCode(nid, snap.token)
	return code, wrapNetGone(err)
}

// ErrInviteExpired reports that the invite link can no longer be rebuilt:
// the server lost the plaintext pairing code (it only stores a hash), e.g.
// after a restart. The owner has to rotate the link to get a working one.
var ErrInviteExpired = errors.New("邀请链接已失效，请重置邀请链接")

// inviteLinkLocked builds the shareable invite link of a network. The
// coordination server reference is always embedded (encrypted by protocol),
// so a joiner always reaches the network's server. Callers must hold d.mu.
func (d *Daemon) inviteLinkLocked(nid, code, name string) string {
	server := constants.DefaultServer
	if nc := d.cfg.Networks[nid]; nc != nil {
		server = serverForConfig(nc)
	}
	return protocol.BuildLink(nid, code, server, name)
}

// InviteLink returns the current invite link of a network this node owns.
// The pairing code and the network id stay internal: only the link is handed
// out, so joining always goes through an invite link.
func (d *Daemon) InviteLink(nid string) (protocol.InviteLinkResp, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return protocol.InviteLinkResp{}, err
	}
	info, err := snap.api.NetworkInfo(nid, snap.token)
	if err != nil {
		return protocol.InviteLinkResp{}, wrapNetGone(err)
	}
	if info.PairingCode == "" {
		return protocol.InviteLinkResp{}, ErrInviteExpired
	}
	return protocol.InviteLinkResp{
		NetworkID: info.ID,
		Name:      info.Name,
		Link:      protocol.BuildLink(info.ID, info.PairingCode, snap.server, info.Name),
	}, nil
}

// RotateInvite issues a fresh invite link for a network this node owns. Every
// link shared before the rotation stops working immediately.
func (d *Daemon) RotateInvite(nid string) (protocol.RotateInviteResp, error) {
	snap, err := d.networkAPISnapshot(nid)
	if err != nil {
		return protocol.RotateInviteResp{}, err
	}
	resp, err := snap.api.RotateInvite(nid, snap.token)
	if err != nil {
		return resp, wrapNetGone(err)
	}
	resp.Link = protocol.BuildLink(resp.NetworkID, resp.PairingCode, snap.server, resp.Name)
	return resp, nil
}

// Info fetches full network info from the server (owner details included).
func (d *Daemon) Info(nid string) (protocol.NetworkInfoResp, error) {
	return d.InfoContext(nil, nid)
}

func (d *Daemon) InfoContext(ctx context.Context, nid string) (protocol.NetworkInfoResp, error) {
	return d.InfoContextFresh(ctx, nid, false)
}

// InfoContextFresh returns the cached network detail immediately unless fresh
// is requested. Fresh requests still fall back to the last successful snapshot
// when the coordination server is slow or unreachable, keeping the members UI
// usable across unstable links.
func (d *Daemon) InfoContextFresh(ctx context.Context, nid string, fresh bool) (protocol.NetworkInfoResp, error) {
	if !fresh {
		if cached, at, ok := d.cachedInfoSnapshot(nid); ok {
			cached.Routes = d.routeEnabledCopy(nid, cached.Routes, cached.Nodes)
			log.Printf("network info %s: serving cached snapshot age=%s", nid, time.Since(at).Round(time.Second))
			return cached, nil
		}
	}
	resp, err := d.fetchInfoRemote(ctx, nid)
	if err != nil {
		if cached, at, ok := d.cachedInfoSnapshot(nid); ok {
			cached.Routes = d.routeEnabledCopy(nid, cached.Routes, cached.Nodes)
			log.Printf("network info %s: upstream failed (%v); serving cached snapshot age=%s", nid, err, time.Since(at).Round(time.Second))
			return cached, nil
		}
		return resp, err
	}
	if snap, snapErr := d.networkAPISnapshotContext(ctx, nid); snapErr == nil {
		d.cacheInfoSnapshot(nid, snap.token, resp)
	}
	resp.Routes = d.routeEnabledCopy(nid, resp.Routes, resp.Nodes)
	return resp, nil
}

func (d *Daemon) fetchInfoRemote(ctx context.Context, nid string) (protocol.NetworkInfoResp, error) {
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.NetworkInfoResp{}, err
	}
	api, token, deviceID, cachedOwner := snap.api, snap.token, snap.deviceID, snap.owner

	// Fast path for the owner: avoid two sequential server round-trips on
	// every owner view/modal open. Fall back to the member-safe endpoint only
	// when the server rejects owner access (e.g. after ownership transfer).
	if cachedOwner {
		if resp, ownerErr := api.NetworkInfo(nid, token); ownerErr == nil {
			return resp, nil
		} else {
			var se *httpStatusErr
			if !errors.As(ownerErr, &se) || (se.code != 401 && se.code != 403) {
				return resp, wrapNetGone(ownerErr)
			}
		}
	}

	// Member view (or owner demotion fallback): available to owners and
	// members and carries the authoritative owner device + node roles.
	resp, err := api.MemberNetworkInfo(nid, token)
	if err != nil {
		return resp, wrapNetGone(err)
	}
	isOwner := resp.OwnerDeviceID == deviceID
	if !isOwner {
		for _, node := range resp.Nodes {
			if node.DeviceID == deviceID && node.Role == "owner" {
				isOwner = true
				break
			}
		}
	}
	d.mu.Lock()
	if current := d.cfg.Networks[nid]; current != nil && current.Token == token && current.Owner != isOwner {
		current.Owner = isOwner
		if err := d.save(); err != nil {
			log.Printf("save owner flag %s: %v", nid, err)
		}
	}
	d.mu.Unlock()
	if isOwner {
		resp, err = api.NetworkInfo(nid, token)
	}
	if err != nil {
		return resp, wrapNetGone(err)
	}
	return resp, nil
}

// reconcileOwnerRole updates the cached owner flag from the server-reported
// self role. Returning it to the UI keeps owner-only features (notably pending
// join approval) available after an ownership transfer, even when the local
// config predates the transfer and the user has not opened network details.
func (d *Daemon) reconcileOwnerRole(nid, role string) {
	if role != "owner" && role != "member" {
		return
	}
	isOwner := role == "owner"
	d.mu.Lock()
	defer d.mu.Unlock()
	nc := d.cfg.Networks[nid]
	if nc == nil || nc.Owner == isOwner {
		return
	}
	nc.Owner = isOwner
	log.Printf("network %s: owner flag reconciled to %v from server role", nid, isOwner)
	if err := d.save(); err != nil {
		log.Printf("save reconciled owner %s: %v", nid, err)
	}
}

// Peers returns the live peer list for a network. Unlike Info it works for
// any member of the network (the server's /peers endpoint is member-scoped),
// so non-owner clients can show a read-only member list.
func (d *Daemon) Peers(nid string) (protocol.PeersResp, error) {
	return d.PeersContext(nil, nid)
}

func (d *Daemon) PeersContext(ctx context.Context, nid string) (protocol.PeersResp, error) {
	return d.PeersContextFresh(ctx, nid, false)
}

// PeersContextFresh returns the last successful member snapshot unless fresh
// is requested. Fresh requests bypass the cache, start a new upstream call and
// fall back to the snapshot only when upstream fails.
func (d *Daemon) PeersContextFresh(ctx context.Context, nid string, fresh bool) (protocol.PeersResp, error) {
	if !fresh {
		if cached, at, ok := d.cachedPeerSnapshot(nid); ok {
			cached.Routes = d.routeEnabledCopy(nid, cached.Routes, cached.Peers)
			log.Printf("peers %s: serving cached snapshot age=%s", nid, time.Since(at).Round(time.Second))
			return cached, nil
		}
	}
	snap, err := d.networkAPISnapshotContext(ctx, nid)
	if err != nil {
		return protocol.PeersResp{}, err
	}
	resp, err := snap.api.PeersState(nid, snap.token, true)
	if err != nil {
		if cached, at, ok := d.cachedPeerSnapshot(nid); ok {
			cached.Routes = d.routeEnabledCopy(nid, cached.Routes, cached.Peers)
			log.Printf("peers %s: upstream failed (%v); serving cached snapshot age=%s", nid, err, time.Since(at).Round(time.Second))
			return cached, nil
		}
		return resp, err
	}
	d.cachePeerSnapshot(nid, snap.token, resp)
	resp.Routes = d.routeEnabledCopy(nid, resp.Routes, resp.Peers)
	return resp, nil
}

// Pre-allocated string values so serverState can use *string to distinguish
// nil (unknown) from a real status, without allocating fresh strings on every
// probe.
var (
	stateOK   = "ok"
	stateGone = "gone"
)

// pingServerState probes whether the given network still exists on the
// server. The result is cached in d.serverState so the UI can render a
// "已删除" badge without having to re-probe on every status request. A 404
// from the server marks the network as gone; any other error (including
// transient network errors) leaves the previous state unchanged so we don't
// flap between ok/gone.
func (d *Daemon) pingServerState(nid string) {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return
	}
	api, _, err := d.apiForNetworkLocked(nid)
	token := nc.Token
	d.mu.Unlock()
	if err != nil {
		return
	}
	_, err = api.NetworkExists(nid, token)
	if err != nil {
		// A rotated or stale token must never delete the local network. The
		// authoritative membership list comes from SyncNetworks.
		var se *httpStatusErr
		if errors.As(err, &se) && (se.code == http.StatusNotFound || se.code == http.StatusUnauthorized) {
			return
		}
		return
	}
	d.mu.Lock()
	if current := d.cfg.Networks[nid]; current != nil && current.Token == token {
		if d.serverState == nil {
			d.serverState = make(map[string]*string)
		}
		d.serverState[nid] = &stateOK
	}
	d.mu.Unlock()
}

// pingAllServerStates probes every joined network once. Intended to run at
// daemon startup and after the user explicitly asks for a refresh; it does
// not run on a timer.
func (d *Daemon) pingAllServerStates() {
	d.mu.Lock()
	nids := make([]string, 0, len(d.cfg.Networks))
	for nid := range d.cfg.Networks {
		nids = append(nids, nid)
	}
	d.mu.Unlock()
	for _, nid := range nids {
		d.pingServerState(nid)
	}
}

// SetDeviceID replaces this machine's device identity (advanced; normally
// auto-generated and persisted at /usr/local/snet/device.id). The key and
// recovery token are preserved.
func (d *Daemon) SetDeviceID(id string) error {
	id = strings.TrimSpace(id)
	if !validDeviceID(id) {
		return fmt.Errorf("invalid device id (8-64 chars, alphanumeric, '-' or '_')")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg.DeviceID = id
	d.deviceIDFresh = false
	if d.deviceIDFile != "" {
		if err := SaveDeviceKeypair(d.deviceIDFile, id, d.cfg.PrivateKey, d.cfg.RecoveryToken); err != nil {
			return err
		}
	}
	return d.save()
}

// Claim adopts an ownerless (legacy) network as this device's owner.
func (d *Daemon) Claim(nid string) error {
	d.mu.Lock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.Unlock()
		return fmt.Errorf("网络 %s 未找到", nid)
	}
	api, _, err := d.apiForNetworkLocked(nid)
	token := nc.Token
	deviceID := d.cfg.DeviceID
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := api.ClaimNetwork(nid, token, deviceID); err != nil {
		return wrapNetGone(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if cur := d.cfg.Networks[nid]; cur != nil && cur.Token == token {
		cur.Owner = true
	}
	return d.save()
}

// Close tears down every running tunnel without persisting config changes, so
// a later start restores the previously active networks. Used by graceful
// daemon shutdown.
func (d *Daemon) Close() {
	d.cancel()
	if d.fileTransfers != nil {
		d.fileTransfers.closeAll()
	}
	if d.sshSessions != nil {
		d.sshSessions.closeAll()
	}
	if d.sshGateway != nil {
		d.sshGateway.stop()
	}
	d.mu.Lock()
	if d.retryStop != nil {
		close(d.retryStop)
		d.retryStop = nil
	}
	if d.keyRotationStop != nil {
		close(d.keyRotationStop)
		d.keyRotationStop = nil
	}
	d.netErrs = make(map[string]string)
	d.retryPending = make(map[string]struct{})
	d.retryAttempts = make(map[string]int)
	d.serverState = make(map[string]*string)
	for nid := range d.nets {
		d.leaveLocked(nid)
	}
	d.mu.Unlock()
	restoreLinuxDNS()
}

// HaltTunnels tears down every tunnel but keeps the daemon and the configured
// networks (including their Active flag) alive. Used on Android when the VPN
// service is stopped: the state-bar indicator must disappear and the TUN must
// be released, but the daemon stays resident so a subsequent toggle re-uses the
// already-loaded config and bound server connection instead of a full cold
// start. Unlike leaveLocked this leaves nc.Active untouched so BringUpActive
// can restore exactly the tunnels that were up before the halt.
func (d *Daemon) HaltTunnels() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for nid := range d.nets {
		rt := d.nets[nid]
		if rt != nil {
			rt.shutdown()
			delete(d.nets, nid)
		}
	}
	d.applyLANNATLocked()
}

// peerPathInfo exposes, per peer, the current routing path (direct vs relay),
// the mode duration, the direct candidate being tried, the relay fallback, and
// candidate-probe progress. It renders the daemon's path decisions observable
// so misrouting through a remote relay is diagnosable. Caller must hold d.mu.
func peerPathInfo(rt *netRuntime) map[string]any {
	out := make(map[string]any, len(rt.peerDirect))
	for id, pd := range rt.peerDirect {
		info := map[string]any{
			"mode":   pd.mode,
			"since":  pd.dirSince,
			"direct": pd.lastDir,
			"relay":  pd.relay,
		}
		if len(pd.cands) > 0 {
			info["candidates"] = len(pd.cands)
			info["batch"] = pd.parallelIdx/parallelProbes + 1
			info["totalBatches"] = (len(pd.cands) + parallelProbes - 1) / parallelProbes
		}
		info["locked"] = pd.locked
		out[id] = info
	}
	return out
}

// peerQualityInfo renders the per-peer health watchdog snapshot for the
// control API, alongside peerPaths.
func peerQualityInfo(rt *netRuntime) map[string]any {
	out := make(map[string]any, len(rt.quality))
	for id, q := range rt.quality {
		out[id] = map[string]any{
			"active":       q.Active,
			"handshakeAge": q.HandshakeAge,
			"rxRate":       q.RxRate,
			"txRate":       q.TxRate,
		}
	}
	return out
}

// Status snapshot for the control API.
func (d *Daemon) Status() (map[string]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	nets := make([]map[string]any, 0, len(d.cfg.Networks))
	var totalRx, totalTx uint64
	for nid, nc := range d.cfg.Networks {
		statePtr := d.serverState[nid]
		active := nc.Active
		// A "gone" network cannot be linked; reflect that in the active flag
		// so the UI toggle is disabled without having to teach the renderer
		// about serverState first.
		if statePtr != nil && *statePtr == "gone" {
			active = false
		}
		errMsg := ""
		if statePtr != nil && *statePtr == "gone" {
			errMsg = netGoneErr.Error()
		} else if e, ok := d.netErrs[nid]; ok {
			errMsg = e
		}
		state := "inactive"
		if errMsg != "" {
			state = "error"
		} else if active {
			state = "active"
		}
		entry := map[string]any{
			"networkId":     nid,
			"name":          nc.Name,
			"ip":            nc.IP,
			"subnet":        nc.Subnet,
			"port":          nc.Port,
			"active":        active,
			"owner":         nc.Owner,
			"serverState":   statePtr,
			"error":         errMsg,
			"state":         state,
			"interface":     "",
			"peerStats":     map[string]PeerStats{},
			"joinedAt":      nc.JoinedAt,
			"snetServUrl":   d.serverForConfigLocked(nc),
			"snetServId":    nc.SnetServID,
			"planId":        nc.PlanID,
			"planName":      nc.PlanName,
			"planExpiresAt": nc.PlanExpiresAt,
			"dnsDomain":     nc.DNSDomain,
			"dnsIp":         nc.DNSIP,
			"lanNat":        nc.LANNAT,
			"lanNatError":   d.lanNATErrs[nid],
			"lanNatRoutes":  append([]string(nil), d.lanNATRoutes[nid]...),
		}
		if nc.DNSDomain != "" {
			serverErr := ""
			if snap, ok := d.peerSnapshots[nid]; ok {
				serverErr = strings.TrimSpace(snap.resp.DNSError)
			}
			if strings.TrimSpace(nc.DNSIP) == "" {
				entry["dnsReachable"] = false
				entry["dnsError"] = serverErr
				if serverErr == "" {
					entry["dnsError"] = "中继 HUB DNS 未就绪"
				}
			} else {
				ready, probeErr, checkedAt, known, probing := d.hubDNSStatusLocked(nid, nc.DNSIP, nc.DNSDomain)
				if known {
					entry["dnsReachable"] = ready
					entry["dnsCheckedAt"] = checkedAt
					if !ready {
						if serverErr != "" {
							entry["dnsError"] = serverErr
						} else {
							entry["dnsError"] = probeErr
						}
					}
				}
				if probing {
					entry["dnsProbePending"] = true
				}
			}
		}
		if rt := d.nets[nid]; rt != nil {
			if rt.tun != nil {
				entry["interface"] = rt.tun.InterfaceName()
				entry["peerSubnets"] = rt.tun.PeerSubnets()
				if stats, err := rt.tun.Stats(); err == nil {
					entry["peerStats"] = stats
					for _, ps := range stats {
						if ps.RxBytes > 0 {
							totalRx += uint64(ps.RxBytes)
						}
						if ps.TxBytes > 0 {
							totalTx += uint64(ps.TxBytes)
						}
					}
				}
			}
			entry["peerPaths"] = peerPathInfo(rt)
			entry["peerQuality"] = peerQualityInfo(rt)
			if rt.path != nil {
				entry["relayPath"] = rt.path.Status()
			}
		}
		nets = append(nets, entry)
	}
	now := time.Now()
	var rxSpeed, txSpeed uint64
	if !d.lastStatusAt.IsZero() {
		elapsed := now.Sub(d.lastStatusAt).Seconds()
		if elapsed > 0 {
			if totalRx >= d.lastStatusRx {
				rxSpeed = uint64(float64(totalRx-d.lastStatusRx) / elapsed)
			}
			if totalTx >= d.lastStatusTx {
				txSpeed = uint64(float64(totalTx-d.lastStatusTx) / elapsed)
			}
		}
	}
	d.lastStatusAt = now
	d.lastStatusRx = totalRx
	d.lastStatusTx = totalTx

	pending := make([]map[string]any, 0, len(d.cfg.PendingJoins))
	for pid, pj := range d.cfg.PendingJoins {
		pending = append(pending, map[string]any{
			"pendingId": pid,
			"networkId": pj.NetworkID,
			"createdAt": pj.CreatedAt,
			"status":    pj.Status,
			"error":     pj.Err,
		})
	}
	platform := PlatformKind()
	upgradeSupported := UpgradeSupportedForPlatform(platform)
	if platform == PlatformOpenWRT {
		upgradeSupported = FirmwareUpdateSupported()
	}
	return map[string]any{
		"starting":              d.starting,
		"version":               buildinfo.Version,
		"commit":                buildinfo.Commit,
		"buildDate":             buildinfo.BuildDate,
		"platform":              platform,
		"target":                TargetKind(),
		"updateKind":            UpdateKind(),
		"upgradeSupported":      upgradeSupported,
		"lanNatSupported":       lanNATSupported(),
		"lanNatPending":         d.lanNATPendingKey != "",
		"deviceId":              d.cfg.DeviceID,
		"deviceName":            d.hostnameLocked(),
		"defaultServer":         d.cfg.DefaultServerURL,
		"language":              d.cfg.Language,
		"legalAcceptedVersion":  d.cfg.LegalAcceptedVersion,
		"legalAcceptedAt":       d.cfg.LegalAcceptedAt,
		"legalAcceptedPlatform": d.cfg.LegalAcceptedPlatform,
		"webPasswordSet":        d.cfg.WebPasswordHash != "",
		"wgPort":                d.cfg.WireguardPort,
		"rxSpeed":               rxSpeed,
		"txSpeed":               txSpeed,
		"networks":              nets,
		"pendingJoins":          pending,
		"natMapping":            d.nat.status(),
		// Relay switches: whether this device may act as a gateway for the
		// network, and whether it honours the network's delegated routes.
		"allowRelay":            d.cfg.RelayAllowed() && relayGatewaySupported(),
		"relayGatewaySupported": relayGatewaySupported(),
		"routeEgressSupported":  routeEgressAvailable(),
		"useRelay":              d.cfg.RelayUsed(),
		"relayError":            d.relayErr,
		"notice": map[string]any{
			"seq":  d.noticeSeq,
			"text": d.notice,
		},
	}, nil
}

// setNetworkGoneNoticeLocked records that a joined network no longer exists on
// the server. Callers must hold d.mu.
func (d *Daemon) setNetworkGoneNoticeLocked(name string) {
	if name == "" {
		name = "该网络"
	}
	d.noticeSeq++
	d.notice = fmt.Sprintf("网络「%s」已被删除或移除，已从本机清除", name)
}
