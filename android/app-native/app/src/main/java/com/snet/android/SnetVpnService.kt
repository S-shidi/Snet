package com.snet.android

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.system.OsConstants
import android.util.Log
import android.widget.Toast
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import com.snet.android.snetbind.SocketProtector
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.Inet6Address
import java.net.URL
import java.net.URLEncoder
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Owns the Android TUN interface and hands its fd to the gomobile daemon.
 *
 * Network addresses/routes are read from the daemon config immediately before
 * establish(). When the WebView reports a membership change, the service is
 * restarted with the new routes.
 */
class SnetVpnService : VpnService() {

    @Volatile
    private var tun: ParcelFileDescriptor? = null
    private lateinit var vpnThread: HandlerThread
    private lateinit var watchdog: Handler
    private var lastPeerRoutes: Set<Pair<String, Int>> = emptySet()
    private var inactiveChecks = 0
    private var v6Ticks = 0
    private var routeTicks = 0
    private var requestTicks = 0
    private val requestPolling = AtomicBoolean(false)
    private var lastRouteSig = ""
    private var lastLocalV6 = ""
    private var lastPhysicalDNS = ""
    private var activeDNS: Pair<String, String>? = null
    @Volatile
    private var lastEstablishError: String = ""
    // VpnService.protect(fd) bypasses the Snet VPN for daemon sockets that
    // carry tunnel transport, control-plane, relay/direct and DNS traffic.
    private val socketProtector = object : SocketProtector {
        override fun protect(fd: Int): Boolean {
            val svc = current ?: return true
            if (svc.tun == null) return true
            return try {
                svc.protect(fd)
            } catch (_: Throwable) {
                false
            }
        }
    }
    private val watchdogRunnable = object : Runnable {
        override fun run() {
            if (!isRunning) return
            if (hasActiveNetwork(this@SnetVpnService)) {
                inactiveChecks = 0
            } else {
                inactiveChecks++
                // Two consecutive misses tolerate a config write in progress.
                if (inactiveChecks >= 2) {
                    diag("no active network; stopping VPN")
                    stopVpn()
                    stopSelf()
                    return
                }
            }
            val dns = configuredDNS()
            if (dns != activeDNS) {
                diag("DNS config changed; rebuilding VPN")
                rebuildVpn()
                return
            }
            v6Ticks++
            if (v6Ticks >= 5) {
                v6Ticks = 0
                updateLocalIPv6()
                updatePhysicalDNS()
            }
            routeTicks++
            if (routeTicks >= 3) {
                routeTicks = 0
                val sig = currentRouteSignature()
                if (sig.isNotEmpty() && sig != lastRouteSig) {
                    diag("route/address config changed; rebuilding VPN\nold=${lastRouteSig}\nnew=$sig")
                    lastRouteSig = sig
                    rebuildVpn(sig)
                    return
                }
            }
            watchdog.postDelayed(this, 2000)
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            SnetRequestNotifications.ACTION_NOTIFICATION_ACTION -> {
                val itemId = intent.getStringExtra(SnetRequestNotifications.EXTRA_ITEM_ID).orEmpty().trim()
                val action = intent.getStringExtra(SnetRequestNotifications.EXTRA_ACTION).orEmpty().trim()
                if (itemId.isNotEmpty() && action.isNotEmpty()) {
                    Thread({
                        SnetRequestNotifications.performAction(applicationContext, itemId, action)
                    }, "snet-notify-action").start()
                }
                return START_STICKY
            }
            ACTION_DENY_SCREEN_REQUEST -> {
                val nid = intent.getStringExtra(EXTRA_SCREEN_REQUEST_NID).orEmpty().trim()
                val requestId = intent.getStringExtra(EXTRA_SCREEN_REQUEST_ID).orEmpty().trim()
                if (nid.isNotEmpty() && requestId.isNotEmpty()) {
                    cancelScreenRequestNotification(requestId)
                    Thread({
                        try {
                            ctlPost("/ctl/screen-share/requests/deny", JSONObject().put("nid", nid).put("requestId", requestId))
                        } catch (_: Throwable) {
                        }
                    }, "snet-screen-request-deny").start()
                }
                return START_STICKY
            }
            ACTION_DISCONNECT -> {
                postToWorker {
                    stopVpn()
                    stopSelf()
                }
                return START_NOT_STICKY
            }
            ACTION_RESTART -> {
                postToWorker {
                    if (!hasActiveNetwork(this)) {
                        stopVpn()
                        stopSelf()
                        return@postToWorker
                    }
                    rebuildVpn()
                }
                return START_STICKY
            }
        }
        // All daemon status/route/TUN work runs on the dedicated worker
        // thread; blocking the Android main looper here made startup freeze.
        postToWorker { handleStartCommand() }
        return START_STICKY
    }

    private fun postToWorker(block: () -> Unit) {
        if (::watchdog.isInitialized) {
            watchdog.post(block)
        } else {
            Handler(Looper.getMainLooper()).post(block)
        }
    }

    private fun handleStartCommand() {
        if (!hasActiveNetwork(this)) {
            stopVpn()
            stopSelf()
            return
        }
        if (tun != null) return
        startVpn()
    }

    private fun startVpn(): Int {
        markStartAttempt()
        diag("startVpn requested")
        val data = configuredNetworkData()
        val desiredSig = routeSignature(data)
        try {
            startForeground(NOTIFICATION_ID, buildNotification())
        } catch (e: Throwable) {
            diag("startForeground failed", e)
            toast(getString(R.string.vpn_start_failed, e.message ?: e.javaClass.simpleName))
            stopSelf()
            return START_NOT_STICKY
        }

        val pfd = establishTunnel(data)
        if (pfd == null) {
            val detail = lastEstablishError.ifBlank { "系统未返回 TUN 接口" }
            diag("startVpn failed: $detail")
            toast(getString(R.string.vpn_create_tun_failed) + ": " + detail)
            stopSelf()
            return START_NOT_STICKY
        }
        tun = pfd
        SnetCore.setSocketProtector(socketProtector)
        updatePhysicalDNS()

        val err = SnetCore.start(filesDir.absolutePath, pfd.fd, CTL_PORT)
        if (err.isNotEmpty()) {
            diag("SnetCore.start failed: $err")
            toast(getString(R.string.vpn_start_failed, err))
            SnetCore.clearTun()
            pfd.close()
            tun = null
            stopSelf()
            return START_NOT_STICKY
        }

        isRunning = true
        SnetRequestNotifications.onForegroundChanged(this, activityForeground)
        SnetRequestNotifications.start(this)
        inactiveChecks = 0
        v6Ticks = 0
        routeTicks = 0
        // Keep the signature that triggered this build. Reading the daemon
        // status immediately after swapping the TUN can transiently miss
        // peerSubnets and would otherwise trigger an endless rebuild loop.
        lastRouteSig = desiredSig
        updateLocalIPv6()
        watchdog.removeCallbacks(watchdogRunnable)
        watchdog.postDelayed(watchdogRunnable, 2000)
        diag("snetd started with TUN fd ${pfd.fd}")
        return START_STICKY
    }

    /**
     * Rebuild the TUN after network membership/routes changed, without
     * stopping snetd or its ctl proxy. The daemon swaps its duplicated fd and
     * rebuilds tunnels; an in-flight /ctl/create or /ctl/join request is not
     * interrupted.
     */
    private fun rebuildVpn(desiredSig: String? = null): Int {
        val old = tun ?: return startVpn()
        val data = configuredNetworkData()
        val signature = desiredSig ?: routeSignature(data)
        startForeground(NOTIFICATION_ID, buildNotification())

        val pfd = establishTunnel(data)
        if (pfd == null) {
            diag("rebuild TUN failed; keeping previous interface: $lastEstablishError")
            return START_STICKY
        }
        tun = pfd
        SnetCore.setSocketProtector(socketProtector)
        updatePhysicalDNS()

        val err = SnetCore.start(filesDir.absolutePath, pfd.fd, CTL_PORT)
        if (err.isNotEmpty()) {
            diag("rebuild SnetCore.start failed: $err")
            pfd.close()
            tun = old
            return START_STICKY
        }

        old.close()
        isRunning = true
        inactiveChecks = 0
        v6Ticks = 0
        routeTicks = 0
        lastRouteSig = signature
        updateLocalIPv6()
        watchdog.removeCallbacks(watchdogRunnable)
        watchdog.postDelayed(watchdogRunnable, 2000)
        diag("TUN rebuilt with fd ${pfd.fd} routes=$signature")
        return START_STICKY
    }

    private fun diag(message: String, error: Throwable? = null) {
        val full = if (error != null) {
            "$message: ${error.javaClass.simpleName}: ${error.message ?: "(no message)"}"
        } else message
        if (error != null) Log.e(TAG, full, error) else Log.i(TAG, full)
        try {
            SnetCore.appendLog("[vpn] $full")
        } catch (_: Throwable) {
        }
    }

    private fun baseBuilder(dns: Pair<String, String>?): Builder {
        val builder = Builder()
            .setSession("Snet")
            // 1200 keeps the outer WireGuard packet within the IPv6 minimum
            // path MTU used on mobile carriers (1280):
            //   1200 (inner) + 40 (outer IPv6) + 8 (UDP) + 32 (WireGuard) = 1280.
            .setMtu(1200)
            .setBlocking(false)
            // Keep carrier IPv6 reachable for apps inside the IPv4 overlay and
            // for snetd's own direct sockets.
            .allowFamily(OsConstants.AF_INET6)
        if (dns != null) {
            builder.addDnsServer(dns.first)
            if (Build.VERSION.SDK_INT >= 28 && dns.second.isNotEmpty()) {
                builder.addSearchDomain(dns.second)
            }
        } else {
            builder.addDnsServer("1.1.1.1")
            builder.addDnsServer("8.8.8.8")
        }
        // The app itself must be routed through the VPN so the Go daemon can
        // reach peer virtual IPs (file transfer and quick-service probes).
        // Its underlying transport/control/DNS sockets are exempted
        // individually with VpnService.protect(fd) via socketProtector.
        return builder
    }

    private fun establishTunnel(data: Pair<Set<Pair<String, Int>>, Set<Pair<String, Int>>>): ParcelFileDescriptor? {
        lastEstablishError = ""
        try {
            val prepare = VpnService.prepare(applicationContext)
            if (prepare != null) {
                lastEstablishError = "需要重新授权 VPN，或已有其他 VPN/Always-on VPN 正在占用"
                diag("establishTunnel blocked: $lastEstablishError")
                return null
            }
        } catch (e: Throwable) {
            lastEstablishError = "检查 VPN 授权失败: ${e.message ?: e.javaClass.simpleName}"
            diag("prepare check failed", e)
            return null
        }
        val dns = configuredDNS()
        activeDNS = dns
        var firstErr: String? = null
        // Try the richest configuration first, then progressively drop optional
        // IPv6/delegated parts. Some Android devices reject an IPv6 address on
        // a VpnService.Builder with "Cannot set address"; the IPv4 config must
        // remain fully functional instead of repeatedly rebuilding the TUN.
        val attempts = listOf(
            "full" to { b: Builder -> addConfiguredNetworks(b, data, includeV6Addresses = true, includeV6Routes = true) },
            "ipv4-addresses+all-routes" to { b: Builder -> addConfiguredNetworks(b, data, includeV6Addresses = false, includeV6Routes = true) },
            "ipv4-only" to { b: Builder -> addConfiguredNetworks(b, data, includeV6Addresses = false, includeV6Routes = false) },
            "primary-ipv4" to { b: Builder -> if (addPrimaryNetwork(b)) 1 else 0 },
        )
        for ((mode, configure) in attempts) {
            try {
                val builder = baseBuilder(dns)
                val added = configure(builder)
                if (added <= 0) {
                    diag("TUN establish skipped mode=$mode: no usable addresses")
                    continue
                }
                val pfd = builder.establish()
                if (pfd != null) {
                    if (mode == "full") {
                        diag("TUN established (full, addresses=$added, routes=${routeSignature(data)})")
                    } else {
                        // Log a concise summary, not the full periodic signature.
                        diag("TUN established ($mode, addresses=$added, routes=${data.second.size})")
                    }
                    return pfd
                }
                val msg = "establish 返回空（可能是 VPN 权限、其他 VPN 占用或系统拒绝路由配置）"
                if (firstErr == null) firstErr = msg
                diag("TUN establish mode=$mode returned null")
            } catch (e: Throwable) {
                val msg = "mode=$mode: ${e.message ?: e.javaClass.simpleName}"
                if (firstErr == null) firstErr = msg
                diag("TUN establish mode=$mode failed", e)
            }
        }
        lastEstablishError = (firstErr ?: "没有可用的虚拟地址配置") + "；所有 TUN 回退配置均失败"
        diag("TUN establish failed: $lastEstablishError")
        return null
    }

    private fun configuredDNS(): Pair<String, String>? {
        val config = File(filesDir, "config.json")
        if (!config.exists()) return null
        return try {
            val networks = JSONObject(config.readText()).optJSONObject("networks") ?: return null
            val keys = networks.keys()
            while (keys.hasNext()) {
                val network = networks.optJSONObject(keys.next()) ?: continue
                if (!network.optBoolean("active", true)) continue
                val ip = network.optString("dnsIp", "").trim()
                val domain = network.optString("dnsDomain", "").trim()
                if (ip.isNotEmpty()) return ip to domain
            }
            null
        } catch (e: Exception) {
            Log.w(TAG, "cannot read DNS config", e)
            null
        }
    }

    private fun addConfiguredNetworks(
        builder: Builder,
        data: Pair<Set<Pair<String, Int>>, Set<Pair<String, Int>>>,
        includeV6Addresses: Boolean,
        includeV6Routes: Boolean,
    ): Int {
        var added = 0
        data.first.forEach { (addr, prefix) ->
            if ((includeV6Addresses || !addr.contains(":")) && addAddressSafe(builder, addr, prefix)) {
                added++
            }
        }
        data.second.forEach { (route, prefix) ->
            if (includeV6Routes || !route.contains(":")) {
                addRouteSafe(builder, route, prefix)
            }
        }
        return added
    }

    private fun isIpLiteral(raw: String): Boolean {
        val s = raw.trim()
        if (s.isEmpty()) return false
        if (s.contains(":")) return true
        return Regex("^\\d{1,3}(\\.\\d{1,3}){3}$").matches(s)
    }

    private fun addAddressSafe(builder: Builder, raw: String, prefix: Int): Boolean {
        val s = raw.trim()
        if (!isIpLiteral(s)) {
            diag("skip non-IP virtual address: $s")
            return false
        }
        try {
            val addr = InetAddress.getByName(s)
            val max = if (addr is Inet6Address) 128 else 32
            if (prefix !in 0..max) {
                diag("skip invalid address prefix $s/$prefix")
                return false
            }
            if (addr.isAnyLocalAddress || addr.isLoopbackAddress || addr.isMulticastAddress) {
                diag("skip unusable virtual address $s")
                return false
            }
            builder.addAddress(addr, prefix)
            return true
        } catch (e: Throwable) {
            diag("cannot add address $s/$prefix", e)
            return false
        }
    }

    private fun addRouteSafe(builder: Builder, raw: String, prefix: Int) {
        val s = raw.trim()
        if (!isIpLiteral(s)) {
            diag("skip non-IP route: $s")
            return
        }
        try {
            val addr = InetAddress.getByName(s)
            val max = if (addr is Inet6Address) 128 else 32
            if (prefix !in 0..max) {
                diag("skip invalid route prefix $s/$prefix")
                return
            }
            if (addr.isAnyLocalAddress || addr.isMulticastAddress) {
                diag("skip unusable route $s/$prefix")
                return
            }
            // Never install a default route via VpnService.Builder: Snet is a
            // split tunnel controlled by explicit virtual/delegated prefixes.
            if (prefix == 0) {
                diag("skip default route $s/$prefix")
                return
            }
            builder.addRoute(addr, prefix)
        } catch (e: Throwable) {
            diag("cannot add route $s/$prefix", e)
        }
    }

    private fun addPrimaryNetwork(builder: Builder): Boolean {
        val config = File(filesDir, "config.json")
        if (!config.exists()) return false
        return try {
            val networks = JSONObject(config.readText()).optJSONObject("networks") ?: return false
            val keys = networks.keys()
            while (keys.hasNext()) {
                val network = networks.optJSONObject(keys.next()) ?: continue
                if (!network.optBoolean("active", true)) continue
                val ip = network.optString("ip", "").trim()
                if (ip.isEmpty() || !isIpLiteral(ip)) continue
                if (!addAddressSafe(builder, ip, 32)) continue
                val subnet = network.optString("subnet", "").trim()
                if (subnet.isNotEmpty()) {
                    val parts = subnet.split("/", limit = 2)
                    val prefix = parts.getOrNull(1)?.toIntOrNull() ?: 24
                    parts.getOrNull(0)?.takeIf { it.isNotBlank() }?.let { addRouteSafe(builder, it, prefix) }
                }
                return true
            }
            false
        } catch (e: Throwable) {
            diag("cannot read primary network config", e)
            false
        }
    }

    private fun configuredNetworkData(): Pair<Set<Pair<String, Int>>, Set<Pair<String, Int>>> {
        val addresses = linkedSetOf<Pair<String, Int>>()
        val routes = linkedSetOf<Pair<String, Int>>()
        val config = File(filesDir, "config.json")
        if (config.exists()) {
            try {
                val networks = JSONObject(config.readText()).optJSONObject("networks")
                if (networks != null) {
                    val keys = networks.keys()
                    while (keys.hasNext()) {
                        val network = networks.optJSONObject(keys.next()) ?: continue
                        if (!network.optBoolean("active", true)) continue
                        val ip = network.optString("ip", "").trim()
                        if (ip.isNotEmpty()) addresses.add(ip to 32)
                        val ipv6 = network.optString("ipv6", "").trim()
                        if (ipv6.isNotEmpty()) addresses.add(ipv6 to 128)
                        val subnet = network.optString("subnet", "").trim()
                        if (subnet.isNotEmpty()) {
                            val parts = subnet.split("/", limit = 2)
                            val prefix = parts.getOrNull(1)?.toIntOrNull() ?: 24
                            if (parts[0].isNotEmpty() && prefix in 0..32) {
                                routes.add(parts[0] to prefix)
                            }
                        }
                    }
                }
            } catch (e: Exception) {
                Log.w(TAG, "cannot read network config", e)
            }
        }
        // Delegated peer routes include domain egress IPv4 /32 and IPv6 /128
        // prefixes; rebuild VpnService routes when they change. If the daemon
        // status request fails transiently, keep the last known peer routes
        // instead of treating them as removed and rebuilding the TUN in a loop.
        var parsedPeerRoutes: Set<Pair<String, Int>>? = null
        try {
            val status = JSONObject(SnetCore.getStatus())
            val networks = status.optJSONArray("networks")
            if (networks != null) {
                val parsed = linkedSetOf<Pair<String, Int>>()
                for (i in 0 until networks.length()) {
                    val network = networks.optJSONObject(i) ?: continue
                    if (!network.optBoolean("active", true)) continue
                    val subnets = network.optJSONArray("peerSubnets") ?: continue
                    for (j in 0 until subnets.length()) {
                        val cidr = subnets.optString(j, "").trim()
                        if (cidr.isEmpty()) continue
                        val parts = cidr.split("/", limit = 2)
                        val prefix = parts.getOrNull(1)?.toIntOrNull() ?: continue
                        val host = parts.getOrNull(0)?.trim().orEmpty()
                        if (host.isNotEmpty() && prefix in 1..128) {
                            parsed.add(host to prefix)
                        }
                    }
                }
                parsedPeerRoutes = parsed
            }
        } catch (e: Exception) {
            Log.w(TAG, "cannot read delegated routes from daemon status", e)
        }
        if (parsedPeerRoutes != null) {
            lastPeerRoutes = parsedPeerRoutes
            routes.addAll(parsedPeerRoutes)
        } else if (lastPeerRoutes.isNotEmpty()) {
            routes.addAll(lastPeerRoutes)
        }
        return addresses to routes
    }

    private fun routeSignature(data: Pair<Set<Pair<String, Int>>, Set<Pair<String, Int>>>): String {
        return (data.first + data.second).map { "${it.first}/${it.second}" }.sorted().joinToString(",")
    }

    private fun currentRouteSignature(): String {
        return routeSignature(configuredNetworkData())
    }

    override fun onCreate() {
        super.onCreate()
        vpnThread = HandlerThread("snet-vpn").also { it.start() }
        watchdog = Handler(vpnThread.looper)
        current = this
    }

    override fun onRevoke() {
        stopVpn()
        super.onRevoke()
    }

    override fun onDestroy() {
        if (current === this) current = null
        if (::watchdog.isInitialized) watchdog.removeCallbacksAndMessages(null)
        stopVpn()
        if (::vpnThread.isInitialized) vpnThread.quitSafely()
        super.onDestroy()
    }

    /**
     * The VPN is IPv4-only and Go's interface enumeration can miss the
     * carrier's global IPv6, so read it from the underlying network and hand it
     * to the daemon. Without this the node never advertises a v6 endpoint and
     * every IPv6 direct attempt is skipped.
     */
    private fun globalIPv6Of(cm: ConnectivityManager, network: Network?): String? {
        if (network == null) return null
        val caps = cm.getNetworkCapabilities(network) ?: return null
        if (caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return null
        if (!caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) return null
        val lp = cm.getLinkProperties(network) ?: return null
        for (link in lp.linkAddresses) {
            val ip = link.address
            if (ip !is Inet6Address) continue
            if (ip.isLoopbackAddress || ip.isLinkLocalAddress) continue
            val raw = ip.address
            if (raw.isNotEmpty() && (raw[0].toInt() and 0xfe) == 0xfc) continue // ULA fc00::/7
            return ip.hostAddress
        }
        return null
    }

    private fun updatePhysicalDNS() {
        try {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return
            val servers = linkedSetOf<String>()
            fun collect(network: Network?) {
                if (network == null) return
                val caps = cm.getNetworkCapabilities(network) ?: return
                if (caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return
                if (!caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) return
                val lp = cm.getLinkProperties(network) ?: return
                for (addr in lp.dnsServers) {
                    val host = addr.hostAddress?.trim().orEmpty()
                    if (host.isNotEmpty() && !addr.isLoopbackAddress) servers.add(host)
                }
            }
            collect(cm.activeNetwork)
            for (network in cm.allNetworks) collect(network)
            val joined = servers.joinToString(",")
            SnetCore.setPhysicalDNS(joined)
            if (joined != lastPhysicalDNS) {
                lastPhysicalDNS = joined
                diag("physical DNS=${joined.ifBlank { "(none)" }}")
            }
        } catch (e: Exception) {
            Log.w(TAG, "physical DNS lookup failed", e)
        }
    }

    private fun updateLocalIPv6() {
        try {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return
            // Prefer the default network: the v6 socket will use its source
            // address, so publishing an address from another interface would
            // advertise an endpoint the peer cannot reach.
            val active = cm.activeNetwork
            val host = globalIPv6Of(cm, active)
                ?: cm.allNetworks.firstNotNullOfOrNull { if (it != active) globalIPv6Of(cm, it) else null }
            if (host != null) {
                if (host != lastLocalV6) {
                    lastLocalV6 = host
                    Log.i(TAG, "local IPv6: $host")
                }
                SnetCore.setLocalIPv6(host)
                return
            }
            if (lastLocalV6 != "") {
                lastLocalV6 = ""
                Log.i(TAG, "local IPv6: none (underlying network)")
            }
            SnetCore.setLocalIPv6("")
        } catch (e: Exception) {
            Log.w(TAG, "local IPv6 lookup failed", e)
        }
    }

    private fun pollScreenShareRequests() {
        if (!isRunning || !requestPolling.compareAndSet(false, true)) return
        Thread({
            try {
                val config = File(filesDir, "config.json")
                if (!config.exists()) return@Thread
                val networks = JSONObject(config.readText()).optJSONObject("networks") ?: return@Thread
                val activeNids = ArrayList<String>()
                val keys = networks.keys()
                while (keys.hasNext()) {
                    val nid = keys.next()
                    val net = networks.optJSONObject(nid) ?: continue
                    if (net.optBoolean("active", true) && net.optString("ip", "").isNotBlank()) activeNids.add(nid)
                }
                val current = HashSet<String>()
                for (nid in activeNids) {
                    try {
                        val raw = ctlGet("/ctl/screen-share/requests?nid=" + URLEncoder.encode(nid, "UTF-8"))
                        val obj = JSONObject(raw)
                        val incoming = obj.optJSONArray("incoming") ?: JSONArray()
                        for (i in 0 until incoming.length()) {
                            val req = incoming.optJSONObject(i) ?: continue
                            val id = req.optString("id").trim()
                            if (id.isEmpty()) continue
                            current.add(id)
                            if (!shownRequestNotifications.containsKey(id)) {
                                shownRequestNotifications[id] = nid
                                postScreenRequestNotification(nid, id, req.optString("requesterName").ifEmpty { req.optString("requesterNodeId") })
                            }
                        }
                    } catch (_: Throwable) {
                    }
                }
                for ((id, _) in shownRequestNotifications) {
                    if (!current.contains(id)) {
                        cancelScreenRequestNotification(id)
                    }
                }
            } finally {
                requestPolling.set(false)
            }
        }, "snet-screen-request-poll").start()
    }

    private fun channelIdForRequests(): String {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val manager = getSystemService(NotificationManager::class.java)
            val channel = NotificationChannel(CHANNEL_SCREEN_REQUEST, "查看屏幕请求", NotificationManager.IMPORTANCE_HIGH)
            channel.description = "成员请求查看你的屏幕"
            manager.createNotificationChannel(channel)
        }
        return CHANNEL_SCREEN_REQUEST
    }

    private fun requestNotificationId(requestId: String): Int = NOTIFICATION_SCREEN_REQUEST_BASE + (requestId.hashCode() and 0x0FFF)

    private fun postScreenRequestNotification(nid: String, requestId: String, name: String) {
        try {
            val manager = getSystemService(NotificationManager::class.java)
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or (if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0)
            val open = PendingIntent.getActivity(
                this,
                400 + requestNotificationId(requestId),
                Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
                flags
            )
            val deny = PendingIntent.getService(
                this,
                500 + requestNotificationId(requestId),
                Intent(this, SnetVpnService::class.java)
                    .setAction(ACTION_DENY_SCREEN_REQUEST)
                    .putExtra(EXTRA_SCREEN_REQUEST_NID, nid)
                    .putExtra(EXTRA_SCREEN_REQUEST_ID, requestId),
                flags
            )
            val display = name.ifEmpty { "某成员" }
            val notif = NotificationCompat.Builder(this, channelIdForRequests())
                .setSmallIcon(R.mipmap.ic_launcher)
                .setContentTitle("查看屏幕请求")
                .setContentText("$display 请求查看你的屏幕")
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_EVENT)
                .setAutoCancel(true)
                .setContentIntent(open)
                .addAction(0, "拒绝", deny)
                .addAction(0, "打开", open)
                .build()
            manager.notify(requestNotificationId(requestId), notif)
        } catch (t: Throwable) {
            Log.w(TAG, "screen request notification: ${t.message}")
        }
    }

    private fun cancelScreenRequestNotification(requestId: String) {
        shownRequestNotifications.remove(requestId)
        try {
            getSystemService(NotificationManager::class.java)?.cancel(requestNotificationId(requestId))
        } catch (_: Throwable) {
        }
    }

    private fun ctlGet(path: String): String {
        val conn = URL("http://127.0.0.1:8081$path").openConnection() as HttpURLConnection
        conn.requestMethod = "GET"
        conn.connectTimeout = 2500
        conn.readTimeout = 4000
        return try {
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val text = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            if (code !in 200..299) throw IllegalStateException("HTTP $code: $text")
            text
        } finally {
            conn.disconnect()
        }
    }

    private fun ctlPost(path: String, body: JSONObject) {
        val conn = URL("http://127.0.0.1:8081$path").openConnection() as HttpURLConnection
        conn.requestMethod = "POST"
        conn.connectTimeout = 2500
        conn.readTimeout = 4000
        conn.doOutput = true
        conn.setRequestProperty("Content-Type", "application/json")
        try {
            conn.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
            if (conn.responseCode !in 200..299) throw IllegalStateException("HTTP ${conn.responseCode}")
        } finally {
            conn.disconnect()
        }
    }

    private fun stopVpn() {
        diag("stopVpn")
        if (::watchdog.isInitialized) watchdog.removeCallbacks(watchdogRunnable)
        inactiveChecks = 0
        v6Ticks = 0
        SnetCore.setLocalIPv6("")
        val err = SnetCore.clearTun()
        if (err.isNotEmpty()) {
            Log.w(TAG, "SnetCore.stop: $err")
        }
        tun?.close()
        tun = null
        isRunning = false
        SnetRequestNotifications.stop()
        stopForeground(STOP_FOREGROUND_REMOVE)
    }

    private fun buildNotification(): Notification {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val manager = getSystemService(NotificationManager::class.java)
            val channel = NotificationChannel(
                CHANNEL_ID,
                getString(R.string.vpn_notification_channel),
                NotificationManager.IMPORTANCE_LOW
            )
            manager.createNotificationChannel(channel)
        }

        val disconnect = PendingIntent.getService(
            this,
            1,
            Intent(this, SnetVpnService::class.java).setAction(ACTION_DISCONNECT),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val open = PendingIntent.getActivity(
            this,
            2,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.ic_lock_lock)
            .setContentTitle(getString(R.string.vpn_notification_title))
            .setContentText(getString(R.string.vpn_notification_text))
            .setContentIntent(open)
            .setOngoing(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .addAction(android.R.drawable.ic_menu_close_clear_cancel, getString(R.string.disconnect), disconnect)
            .build()
    }

    private fun toast(message: String) {
        Handler(Looper.getMainLooper()).post {
            Toast.makeText(applicationContext, message, Toast.LENGTH_LONG).show()
        }
    }

    companion object {
        private const val TAG = "SnetVpnService"
        private const val CHANNEL_ID = "snet_vpn"
        private const val NOTIFICATION_ID = 1001
        private const val CTL_PORT = 8081
        private const val ACTION_DISCONNECT = "com.snet.android.action.DISCONNECT"
        private const val ACTION_RESTART = "com.snet.android.action.RESTART"
        private const val ACTION_DENY_SCREEN_REQUEST = "com.snet.android.action.DENY_SCREEN_REQUEST"
        private const val EXTRA_SCREEN_REQUEST_NID = "screenRequestNid"
        private const val EXTRA_SCREEN_REQUEST_ID = "screenRequestId"
        private const val CHANNEL_SCREEN_REQUEST = "snet_screen_share_requests"
        private const val NOTIFICATION_SCREEN_REQUEST_BASE = 0x5600

        @Volatile
        private var current: SnetVpnService? = null

        @Volatile
        var activityForeground: Boolean = false
            private set

        private val shownRequestNotifications = ConcurrentHashMap<String, String>()

        fun setActivityForeground(foreground: Boolean, context: Context? = null) {
            activityForeground = foreground
            SnetRequestNotifications.onForegroundChanged(context, foreground)
        }

        @Volatile
        var isRunning: Boolean = false
            private set

        @Volatile
        private var lastStartAttemptAt: Long = 0L

        fun markStartAttempt() { lastStartAttemptAt = System.currentTimeMillis() }

        fun shouldThrottleStart(): Boolean = System.currentTimeMillis() - lastStartAttemptAt < 8_000L

        fun start(context: Context) {
            // Never create a placeholder TUN on cold start or after the last
            // network was switched off. The status refresh starts the service
            // only when the daemon has an active network with a real address.
            if (isRunning || shouldThrottleStart() || !hasActiveNetwork(context)) return
            ContextCompat.startForegroundService(
                context,
                Intent(context, SnetVpnService::class.java)
            )
        }

        private fun hasActiveNetwork(context: Context): Boolean {
            val config = File(context.filesDir, "config.json")
            if (!config.exists()) return false
            return try {
                val networks = JSONObject(config.readText()).optJSONObject("networks") ?: return false
                val keys = networks.keys()
                while (keys.hasNext()) {
                    val network = networks.optJSONObject(keys.next()) ?: continue
                    if (network.optBoolean("active", true) && network.optString("ip", "").isNotBlank()) {
                        return true
                    }
                }
                false
            } catch (_: Exception) {
                false
            }
        }

        fun restart(context: Context) {
            if (!isRunning) return
            ContextCompat.startForegroundService(
                context,
                Intent(context, SnetVpnService::class.java).setAction(ACTION_RESTART)
            )
        }

        fun stop(context: Context) {
            lastStartAttemptAt = 0L
            context.stopService(Intent(context, SnetVpnService::class.java))
        }
    }
}
