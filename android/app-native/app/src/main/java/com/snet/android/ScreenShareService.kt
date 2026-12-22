package com.snet.android

import android.app.Activity
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.hardware.display.DisplayManager
import android.media.projection.MediaProjection
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.DisplayMetrics
import android.util.Log
import android.view.Display
import android.view.WindowManager
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import org.json.JSONArray
import org.json.JSONObject
import org.webrtc.DefaultVideoDecoderFactory
import org.webrtc.DefaultVideoEncoderFactory
import org.webrtc.EglBase
import org.webrtc.IceCandidate
import org.webrtc.MediaConstraints
import org.webrtc.PeerConnection
import org.webrtc.PeerConnectionFactory
import org.webrtc.ScreenCapturerAndroid
import org.webrtc.SdpObserver
import org.webrtc.SessionDescription
import org.webrtc.SurfaceTextureHelper
import org.webrtc.VideoSource
import org.webrtc.VideoTrack
import java.io.BufferedReader
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.max
import kotlin.math.min

/**
 * Android MediaProjection -> WebRTC mesh screen sharer.
 *
 * The service talks only to the local snetd control proxy on 127.0.0.1:8081
 * (never directly to a coordination server), so network tokens stay inside
 * the Go daemon. Media travels end-to-end encrypted over WebRTC direct paths
 * with a TURN relay fallback; no media or recording touches the server.
 */
class ScreenShareService : Service() {
    companion object {
        private const val TAG = "SnetScreenShare"
        private const val CHANNEL_ID = "snet_screen_share"
        private const val CHANNEL_REQUEST_ID = "snet_screen_share_requests"
        private const val NOTIFICATION_ID = 0x51A7
        private const val NOTIFICATION_REQUEST_BASE = 0x5200
        const val ACTION_STOP = "com.snet.android.action.SCREEN_SHARE_STOP"
        const val ACTION_APPROVE_VIEWER = "com.snet.android.action.SCREEN_SHARE_APPROVE_VIEWER"
        const val ACTION_DENY_VIEWER = "com.snet.android.action.SCREEN_SHARE_DENY_VIEWER"
        const val EXTRA_NID = "nid"
        const val EXTRA_RESULT_CODE = "resultCode"
        const val EXTRA_RESULT_DATA = "resultData"
        const val EXTRA_REQUIRE_APPROVAL = "requireApproval"
        const val EXTRA_REQUEST_ID = "requestId"
        const val EXTRA_VIEWER_ID = "viewerId"

        @Volatile
        var isRunning: Boolean = false
            private set

        @Volatile
        private var lastStartError: String = ""

        @Volatile
        private var currentInstance: ScreenShareService? = null

        @Volatile
        private var eventListener: ((String) -> Unit)? = null

        fun setEventListener(listener: ((String) -> Unit)?) {
            eventListener = listener
        }

        fun stateJson(): String {
            val svc = currentInstance
            if (svc == null || !isRunning) {
                return JSONObject()
                    .put("running", false)
                    .put("nid", "")
                    .put("requireApproval", false)
                    .put("pending", JSONArray())
                    .put("viewers", JSONArray())
                    .put("error", lastStartError)
                    .toString()
            }
            return svc.snapshotJson()
        }

        private fun dispatchEvent(payload: String) {
            val listener = eventListener ?: return
            Handler(Looper.getMainLooper()).post { eventListener?.invoke(payload) }
        }

        fun start(context: Context, nid: String, resultCode: Int, data: Intent, requireApproval: Boolean = false, requestId: String = "") {
            lastStartError = ""
            val intent = Intent(context, ScreenShareService::class.java).apply {
                putExtra(EXTRA_NID, nid)
                putExtra(EXTRA_RESULT_CODE, resultCode)
                putExtra(EXTRA_RESULT_DATA, data)
                putExtra(EXTRA_REQUIRE_APPROVAL, requireApproval)
                putExtra(EXTRA_REQUEST_ID, requestId)
            }
            ContextCompat.startForegroundService(context, intent)
        }

        fun stop(context: Context) {
            if (!isRunning) {
                try { context.stopService(Intent(context, ScreenShareService::class.java)) } catch (_: Throwable) {}
                return
            }
            val intent = Intent(context, ScreenShareService::class.java).setAction(ACTION_STOP)
            try {
                context.startService(intent)
            } catch (_: Throwable) {
                try {
                    ContextCompat.startForegroundService(context, intent)
                } catch (_: Throwable) {
                    try { context.stopService(Intent(context, ScreenShareService::class.java)) } catch (_: Throwable) {}
                }
            }
        }
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val stopping = AtomicBoolean(false)
    private val sessionStarted = AtomicBoolean(false)
    private val peers = ConcurrentHashMap<String, PeerConnection>()
    private val remoteSet = ConcurrentHashMap.newKeySet<String>()
    private val pendingCandidates = ConcurrentHashMap<String, MutableList<IceCandidate>>()
    private var iceServers: List<PeerConnection.IceServer> = emptyList()
    private var nid = ""
    private var requestId = ""
    private var requireApproval = false
    private val pendingRequests = ConcurrentHashMap<String, String>()
    private val activeViewers = ConcurrentHashMap<String, String>()
    @Volatile private var capturedContentW = 0
    @Volatile private var capturedContentH = 0
    @Volatile private var capturedContentVisible = true
    private var displayManager: DisplayManager? = null
    private var displayListener: DisplayManager.DisplayListener? = null
    @Volatile private var targetShortEdge = 720
    @Volatile private var lastDisplaySpecKey = ""
    @Volatile private var lastCaptureKey = ""
    private val displayChangeRunnable = Runnable {
        Thread({ applyDisplayFormat(targetShortEdge) }, "snet-screen-display").start()
    }
    private data class DisplaySpec(val captureW: Int, val captureH: Int, val outW: Int, val outH: Int)

    private var eglBase: EglBase? = null
    private var factory: PeerConnectionFactory? = null
    private var videoSource: VideoSource? = null
    private var videoTrack: VideoTrack? = null
    private var capturer: ScreenCapturerAndroid? = null
    private var surfaceHelper: SurfaceTextureHelper? = null
    private var projectionCallback: MediaProjection.Callback? = null
    private var eventsThread: Thread? = null
    private var heartbeatThread: Thread? = null
    @Volatile private var eventsAfter = 0L
    private var adaptiveThread: Thread? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            shutdown(true, asyncCleanup = true)
            return START_NOT_STICKY
        }
        if (intent?.action == ACTION_APPROVE_VIEWER || intent?.action == ACTION_DENY_VIEWER) {
            val viewerId = intent.getStringExtra(EXTRA_VIEWER_ID).orEmpty().trim()
            if (!isRunning || nid.isEmpty() || viewerId.isEmpty()) {
                stopSelf()
                return START_NOT_STICKY
            }
            val approve = intent.action == ACTION_APPROVE_VIEWER
            Thread({
                try {
                    val path = if (approve) "/ctl/screen-share/approve-viewer" else "/ctl/screen-share/deny-viewer"
                    ctlText("POST", path, JSONObject().put("nid", nid).put("nodeId", viewerId))
                    pendingRequests.remove(viewerId)
                    cancelViewerRequestNotification(viewerId)
                    notifyEvent("viewer-request-resolved", viewerId)
                } catch (t: Throwable) {
                    Log.w(TAG, "approval action failed: ${t.message}")
                    SnetCore.appendLog("[screen-share] approval failed: ${t.message}")
                }
            }, "snet-screen-approval").start()
            return START_STICKY
        }
        if (isRunning) return START_STICKY
        val shareNid = intent?.getStringExtra(EXTRA_NID)?.trim().orEmpty()
        val resultCode = intent?.getIntExtra(EXTRA_RESULT_CODE, Activity.RESULT_CANCELED) ?: Activity.RESULT_CANCELED
        val resultData: Intent? = if (Build.VERSION.SDK_INT >= 33) {
            intent?.getParcelableExtra(EXTRA_RESULT_DATA, Intent::class.java)
        } else {
            @Suppress("DEPRECATION")
            intent?.getParcelableExtra(EXTRA_RESULT_DATA)
        }
        if (shareNid.isEmpty() || resultCode != Activity.RESULT_OK || resultData == null) {
            stopSelf()
            return START_NOT_STICKY
        }
        nid = shareNid
        requestId = intent?.getStringExtra(EXTRA_REQUEST_ID)?.trim().orEmpty()
        requireApproval = intent?.getBooleanExtra(EXTRA_REQUIRE_APPROVAL, false) ?: false
        activeViewers.clear()
        pendingRequests.clear()
        currentInstance = this
        startForegroundNotification()
        isRunning = true
        notifyEvent("state-changed")
        Thread {
            try {
                startSharing(resultData, requestId)
            } catch (t: Throwable) {
                val reason = "启动屏幕共享失败：${t.message ?: t.javaClass.simpleName}"
                lastStartError = reason
                Log.e(TAG, "start sharing failed", t)
                SnetCore.appendLog("[screen-share] start failed: ${t.javaClass.simpleName}: ${t.message}")
                notifyEvent("start-failed", reason = reason)
                mainHandler.post { shutdown(true) }
            }
        }.start()
        return START_STICKY
    }

    override fun onDestroy() {
        shutdown(true)
        super.onDestroy()
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        // Keep the foreground share alive when the task is swiped away; the
        // user stops it explicitly from the notification or in-app switch.
    }

    private fun snapshotJson(): String {
        val pending = JSONArray()
        for ((id, name) in pendingRequests) {
            pending.put(JSONObject().put("nodeId", id).put("deviceName", name))
        }
        val viewers = JSONArray()
        for ((id, name) in activeViewers) {
            viewers.put(JSONObject().put("nodeId", id).put("deviceName", name))
        }
        return JSONObject()
            .put("running", isRunning)
            .put("nid", nid)
            .put("requireApproval", requireApproval)
            .put("pending", pending)
            .put("viewers", viewers)
            .put("error", lastStartError)
            .toString()
    }

    private fun notifyEvent(kind: String, viewerId: String = "", deviceName: String = "", reason: String = "") {
        val obj = JSONObject().put("kind", kind)
        if (viewerId.isNotEmpty()) obj.put("viewerId", viewerId)
        if (deviceName.isNotEmpty()) obj.put("deviceName", deviceName)
        if (reason.isNotEmpty()) obj.put("reason", reason)
        dispatchEvent(obj.toString())
    }

    private fun startForegroundNotification() {
        val nm = getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val ch = NotificationChannel(CHANNEL_ID, "屏幕共享", NotificationManager.IMPORTANCE_LOW)
            ch.description = "Snet 屏幕共享进行中"
            nm.createNotificationChannel(ch)
            val req = NotificationChannel(CHANNEL_REQUEST_ID, "屏幕观看审批请求", NotificationManager.IMPORTANCE_HIGH)
            req.description = "成员请求观看你的屏幕时提醒审批"
            nm.createNotificationChannel(req)
        }
        val stopIntent = Intent(this, ScreenShareService::class.java).setAction(ACTION_STOP)
        val flags = PendingIntent.FLAG_UPDATE_CURRENT or (if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0)
        val stopPi = PendingIntent.getService(this, 1, stopIntent, flags)
        val openIntent = packageManager.getLaunchIntentForPackage(packageName)
        val openPi = if (openIntent != null) PendingIntent.getActivity(this, 2, openIntent, flags) else null
        val notif = NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.mipmap.ic_launcher)
            .setContentTitle("Snet 正在共享屏幕")
            .setContentText("仅画面共享，可随时点击停止")
            .setOngoing(true)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .addAction(0, "停止共享", stopPi)
            .apply { if (openPi != null) setContentIntent(openPi) }
            .build()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIFICATION_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION)
        } else {
            startForeground(NOTIFICATION_ID, notif)
        }
    }

    private fun startSharing(resultData: Intent, shareRequestId: String) {
        PeerConnectionFactory.initialize(
            PeerConnectionFactory.InitializationOptions.builder(applicationContext)
                .setEnableInternalTracer(false)
                .createInitializationOptions()
        )
        val egl = EglBase.create()
        eglBase = egl
        val encoderFactory = DefaultVideoEncoderFactory(egl.eglBaseContext, true, true)
        val decoderFactory = DefaultVideoDecoderFactory(egl.eglBaseContext)
        val pcFactory = PeerConnectionFactory.builder()
            .setVideoEncoderFactory(encoderFactory)
            .setVideoDecoderFactory(decoderFactory)
            .createPeerConnectionFactory()
        factory = pcFactory

        val source = pcFactory.createVideoSource(true)
        videoSource = source
        val track = pcFactory.createVideoTrack("snet-screen", source)
        videoTrack = track
        source.setIsScreencast(true)
        val spec = computeDisplaySpec(targetShortEdge)
        lastDisplaySpecKey = specKey(spec)
        lastCaptureKey = "${spec.captureW}x${spec.captureH}"
        adaptOutput(spec.outW, spec.outH, 30)

        val helper = SurfaceTextureHelper.create("SnetScreenShare", egl.eglBaseContext)
        surfaceHelper = helper
        val cb = object : MediaProjection.Callback() {
            override fun onStop() {
                SnetCore.appendLog("[screen-share] projection stopped by system")
                if (!stopping.get()) mainHandler.post { shutdown(true) }
            }
            override fun onCapturedContentResize(width: Int, height: Int) {
                if (width <= 0 || height <= 0) return
                capturedContentW = width
                capturedContentH = height
                SnetCore.appendLog("[screen-share] captured content resized ${width}x${height}")
                mainHandler.removeCallbacks(displayChangeRunnable)
                mainHandler.postDelayed(displayChangeRunnable, 150)
            }
            override fun onCapturedContentVisibilityChanged(isVisible: Boolean) {
                capturedContentVisible = isVisible
                SnetCore.appendLog("[screen-share] captured content visible=$isVisible")
                notifyEvent("state-changed")
            }
        }
        projectionCallback = cb
        val cap = ScreenCapturerAndroid(resultData, cb)
        capturer = cap
        cap.initialize(helper, applicationContext, source.capturerObserver)
        // Match the virtual display to the device's real orientation/aspect
        // ratio so portrait phones are not letterboxed into a 16:9 stream.
        cap.startCapture(spec.captureW, spec.captureH, 30)
        registerDisplayListener()

        val startResp = if (shareRequestId.isNotEmpty()) {
            JSONObject(ctlText("POST", "/ctl/screen-share/requests/approve",
                JSONObject().put("nid", nid).put("requestId", shareRequestId)))
        } else {
            JSONObject(ctlText("POST", "/ctl/screen-share/start",
                JSONObject().put("nid", nid).put("requireApproval", requireApproval)))
        }
        val session = startResp.optJSONObject("session") ?: JSONObject()
        sessionStarted.set(true)
        SnetCore.appendLog("[screen-share] started session=${session.optString("id")} nid=$nid approval=$requireApproval request=$shareRequestId")
        notifyEvent("state-changed")
        iceServers = parseIceServers(startResp.optJSONArray("iceServers"))
        eventsThread = Thread({ eventLoop() }, "snet-screen-events").also { it.isDaemon = true; it.start() }
        heartbeatThread = Thread({ heartbeatLoop() }, "snet-screen-hb").also { it.isDaemon = true; it.start() }
        adaptiveThread = Thread({ adaptiveLoop() }, "snet-screen-adapt").also { it.isDaemon = true; it.start() }
    }

    private fun specKey(s: DisplaySpec): String = "${s.captureW}x${s.captureH}/${s.outW}x${s.outH}"

    private fun round16(v: Int): Int = max(16, ((v + 8) / 16) * 16)

    private fun rawDisplaySize(): Pair<Int, Int> {
        try {
            val dm = getSystemService(DisplayManager::class.java)
            val display = dm?.getDisplay(Display.DEFAULT_DISPLAY)
            if (display != null) {
                val metrics = DisplayMetrics()
                @Suppress("DEPRECATION")
                display.getRealMetrics(metrics)
                if (metrics.widthPixels > 0 && metrics.heightPixels > 0) {
                    return Pair(metrics.widthPixels, metrics.heightPixels)
                }
            }
        } catch (_: Throwable) {
        }
        try {
            val wm = getSystemService(WindowManager::class.java)
            if (wm != null && Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                val bounds = wm.currentWindowMetrics.bounds
                if (bounds.width() > 0 && bounds.height() > 0) return Pair(bounds.width(), bounds.height())
            }
        } catch (_: Throwable) {
        }
        return Pair(1080, 2400)
    }

    private fun fitShortEdge(width: Int, height: Int, shortEdge: Int): Pair<Int, Int> {
        val shortSide = min(width, height).toDouble()
        if (shortSide <= 0.0) return Pair(720, 1280)
        val scale = shortEdge / shortSide
        var ow = width * scale
        var oh = height * scale
        val longSide = max(ow, oh)
        if (longSide > 1920.0) {
            val shrink = 1920.0 / longSide
            ow *= shrink
            oh *= shrink
        }
        return Pair(round16(ow.toInt()), round16(oh.toInt()))
    }

    private fun fitCapture(width: Int, height: Int, maxLong: Int = 1920): Pair<Int, Int> {
        val longSide = max(width, height).toDouble()
        if (longSide <= 0.0) return Pair(1080, 1920)
        val scale = min(1.0, maxLong / longSide)
        return Pair(round16((width * scale).toInt()), round16((height * scale).toInt()))
    }

    private fun computeDisplaySpec(shortEdge: Int): DisplaySpec {
        val cw = capturedContentW
        val ch = capturedContentH
        val (w, h) = if (cw > 0 && ch > 0) Pair(cw, ch) else rawDisplaySize()
        val (outW, outH) = fitShortEdge(w, h, shortEdge)
        val (capW, capH) = fitCapture(w, h)
        return DisplaySpec(capW, capH, outW, outH)
    }

    @Synchronized
    private fun applyDisplayFormat(shortEdge: Int) {
        if (stopping.get()) return
        try {
            val spec = computeDisplaySpec(shortEdge)
            val key = specKey(spec)
            val captureKey = "${spec.captureW}x${spec.captureH}"
            if (key == lastDisplaySpecKey && captureKey == lastCaptureKey) return
            val rotateCapture = captureKey != lastCaptureKey
            lastDisplaySpecKey = key
            lastCaptureKey = captureKey
            adaptOutput(spec.outW, spec.outH, 30)
            if (rotateCapture) {
                // Only recreate the VirtualDisplay when the real display's
                // orientation/size changed. Output-only changes (720p -> 1080p)
                // must not tear down capture.
                capturer?.changeCaptureFormat(spec.captureW, spec.captureH, 30)
            }
            SnetCore.appendLog("[screen-share] display format -> ${spec.outW}x${spec.outH} (capture ${spec.captureW}x${spec.captureH}, rotate=$rotateCapture)")
        } catch (t: Throwable) {
            Log.w(TAG, "apply display format: ${t.message}")
            SnetCore.appendLog("[screen-share] display format failed: ${t.message}")
        }
    }

    private fun registerDisplayListener() {
        try {
            val dm = getSystemService(DisplayManager::class.java) ?: return
            displayManager = dm
            val listener = object : DisplayManager.DisplayListener {
                override fun onDisplayAdded(displayId: Int) {}
                override fun onDisplayRemoved(displayId: Int) {}
                override fun onDisplayChanged(displayId: Int) {
                    if (displayId == Display.DEFAULT_DISPLAY && !stopping.get()) {
                        // Coalesce bursty mode/refresh/orientation callbacks from
                        // app switches before touching the VirtualDisplay.
                        mainHandler.removeCallbacks(displayChangeRunnable)
                        mainHandler.postDelayed(displayChangeRunnable, 200)
                    }
                }
            }
            displayListener = listener
            dm.registerDisplayListener(listener, mainHandler)
        } catch (t: Throwable) {
            Log.w(TAG, "display listener: ${t.message}")
        }
    }

    private fun unregisterDisplayListener() {
        try {
            displayListener?.let { displayManager?.unregisterDisplayListener(it) }
        } catch (_: Throwable) {
        }
        mainHandler.removeCallbacks(displayChangeRunnable)
        displayListener = null
        displayManager = null
    }

    private fun requestNotificationId(viewerId: String): Int {
        return NOTIFICATION_REQUEST_BASE + (viewerId.hashCode() and 0x0FFF)
    }

    private fun postViewerRequestNotification(viewerId: String, name: String) {
        try {
            val nm = getSystemService(NotificationManager::class.java)
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or (if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0)
            val approveIntent = Intent(this, ScreenShareService::class.java)
                .setAction(ACTION_APPROVE_VIEWER)
                .putExtra(EXTRA_VIEWER_ID, viewerId)
            val denyIntent = Intent(this, ScreenShareService::class.java)
                .setAction(ACTION_DENY_VIEWER)
                .putExtra(EXTRA_VIEWER_ID, viewerId)
            val approvePi = PendingIntent.getService(this, 100 + requestNotificationId(viewerId), approveIntent, flags)
            val denyPi = PendingIntent.getService(this, 200 + requestNotificationId(viewerId), denyIntent, flags)
            val openIntent = packageManager.getLaunchIntentForPackage(packageName)
            val openPi = if (openIntent != null) PendingIntent.getActivity(this, 300 + requestNotificationId(viewerId), openIntent, flags) else null
            val notif = NotificationCompat.Builder(this, CHANNEL_REQUEST_ID)
                .setSmallIcon(R.mipmap.ic_launcher)
                .setContentTitle("屏幕观看请求")
                .setContentText("${name.ifEmpty { viewerId }} 请求观看你的屏幕")
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_EVENT)
                .setAutoCancel(true)
                .addAction(0, "拒绝", denyPi)
                .addAction(0, "同意", approvePi)
                .apply { if (openPi != null) setContentIntent(openPi) }
                .build()
            nm.notify(requestNotificationId(viewerId), notif)
        } catch (t: Throwable) {
            Log.w(TAG, "viewer request notification: ${t.message}")
        }
    }

    private fun cancelViewerRequestNotification(viewerId: String) {
        try {
            getSystemService(NotificationManager::class.java)?.cancel(requestNotificationId(viewerId))
        } catch (_: Throwable) {
        }
    }

    private fun adaptOutput(width: Int, height: Int, fps: Int) {
        try {
            videoSource?.adaptOutputFormat(width, height, fps)
        } catch (t: Throwable) {
            Log.w(TAG, "adaptOutputFormat: ${t.message}")
        }
    }

    private fun parseIceServers(arr: JSONArray?): List<PeerConnection.IceServer> {
        if (arr == null) return emptyList()
        val out = ArrayList<PeerConnection.IceServer>()
        for (i in 0 until arr.length()) {
            val obj = arr.optJSONObject(i) ?: continue
            val urls = ArrayList<String>()
            val raw = obj.opt("urls")
            when (raw) {
                is JSONArray -> for (j in 0 until raw.length()) {
                    val u = raw.optString(j, "").trim()
                    if (u.isNotEmpty()) urls.add(u)
                }
                is String -> if (raw.isNotBlank()) urls.add(raw.trim())
            }
            if (urls.isEmpty()) continue
            val b = PeerConnection.IceServer.builder(urls)
            val user = obj.optString("username", "")
            val pass = obj.optString("credential", "")
            if (user.isNotEmpty()) b.setUsername(user)
            if (pass.isNotEmpty()) b.setPassword(pass)
            out.add(b.createIceServer())
        }
        return out
    }

    private fun eventLoop() {
        var failures = 0
        while (!stopping.get()) {
            try {
                val raw = ctlText("GET", "/ctl/screen-share/events?nid=${urlEnc(nid)}&after=$eventsAfter&wait=6", null)
                val arr = JSONArray(raw)
                failures = 0
                for (i in 0 until arr.length()) {
                    val ev = arr.optJSONObject(i) ?: continue
                    val seq = ev.optLong("seq", 0L)
                    if (seq > eventsAfter) eventsAfter = seq
                    when (ev.optString("kind")) {
                        "signal" -> handleSignal(ev.optString("viewerId"), ev.optString("signalKind"), ev.optString("payload"))
                        "viewer-request" -> {
                            val viewerId = ev.optString("viewerId")
                            val name = ev.optString("deviceName")
                            if (viewerId.isNotEmpty()) {
                                pendingRequests[viewerId] = name
                                postViewerRequestNotification(viewerId, name)
                                notifyEvent("viewer-request", viewerId, name)
                            }
                        }
                        "viewer-request-resolved" -> {
                            val viewerId = ev.optString("viewerId")
                            if (viewerId.isNotEmpty()) {
                                pendingRequests.remove(viewerId)
                                cancelViewerRequestNotification(viewerId)
                                notifyEvent("viewer-request-resolved", viewerId)
                            }
                        }
                        "viewer-joined" -> {
                            val viewerId = ev.optString("viewerId")
                            if (viewerId.isNotEmpty()) {
                                activeViewers[viewerId] = ev.optString("deviceName").ifEmpty { viewerId }
                                notifyEvent("state-changed")
                            }
                        }
                        "viewer-left" -> {
                            val viewerId = ev.optString("viewerId")
                            removePeer(viewerId)
                            if (viewerId.isNotEmpty() && activeViewers.remove(viewerId) != null) {
                                notifyEvent("state-changed")
                            }
                        }
                        "ended" -> {
                            SnetCore.appendLog("[screen-share] ended: ${ev.optString("reason")}")
                            mainHandler.post { shutdown(true) }
                            return
                        }
                    }
                }
            } catch (t: Throwable) {
                if (stopping.get()) return
                failures++
                Log.w(TAG, "events failure $failures: ${t.message}")
                if (failures == 1 || failures % 10 == 0) {
                    SnetCore.appendLog("[screen-share] signaling retry ($failures): ${t.message}")
                }
                try { Thread.sleep(minOf(5000L, 500L * failures)) } catch (_: InterruptedException) { return }
            }
        }
    }

    private fun heartbeatLoop() {
        var failures = 0
        while (!stopping.get()) {
            try {
                ctlText("POST", "/ctl/screen-share/heartbeat", JSONObject().put("nid", nid))
                failures = 0
            } catch (t: Throwable) {
                if (stopping.get()) return
                failures++
                if (failures == 1 || failures % 10 == 0) {
                    SnetCore.appendLog("[screen-share] heartbeat retry ($failures): ${t.message}")
                }
            }
            try { Thread.sleep(6000) } catch (_: InterruptedException) { return }
        }
    }

    private fun adaptiveLoop() {
        // Start at 720p/30. Only promote to 1080p/30 after every viewer has a
        // stable connected PeerConnection; WebRTC's own bandwidth estimation
        // scales resolution/fps down when the network degrades.
        var ticks = 0
        while (!stopping.get()) {
            try { Thread.sleep(3000) } catch (_: InterruptedException) { return }
            ticks++
            val current = peers.values.toList()
            if (current.isEmpty()) continue
            val allConnected = current.all { it.connectionState() == PeerConnection.PeerConnectionState.CONNECTED }
            if (ticks >= 4 && allConnected && targetShortEdge != 1080) {
                targetShortEdge = 1080
                applyDisplayFormat(1080)
            } else if (!allConnected && ticks % 2 == 0 && targetShortEdge != 720) {
                targetShortEdge = 720
                applyDisplayFormat(720)
            }
        }
    }

    private fun handleSignal(viewerId: String, kind: String, payload: String) {
        if (viewerId.isEmpty() || payload.isEmpty()) return
        try {
            when (kind) {
                "offer" -> {
                    val obj = JSONObject(payload)
                    val sdp = obj.optString("sdp", "")
                    if (sdp.isEmpty()) return
                    val pc = getOrCreatePeer(viewerId)
                    remoteSet.remove(viewerId)
                    val desc = SessionDescription(SessionDescription.Type.OFFER, sdp)
                    pc.setRemoteDescription(object : SdpObserver {
                        override fun onCreateSuccess(sdp: SessionDescription?) {}
                        override fun onSetSuccess() {
                            remoteSet.add(viewerId)
                            flushPendingCandidates(viewerId)
                            val constraints = MediaConstraints()
                            pc.createAnswer(object : SdpObserver {
                                override fun onCreateSuccess(answer: SessionDescription?) {
                                    if (answer == null) return
                                    pc.setLocalDescription(object : SdpObserver {
                                        override fun onCreateSuccess(sdp: SessionDescription?) {}
                                        override fun onSetSuccess() {
                                            try {
                                                val out = JSONObject()
                                                    .put("type", "answer")
                                                    .put("sdp", answer.description)
                                                sendSignal(viewerId, "answer", out.toString())
                                            } catch (t: Throwable) { Log.w(TAG, "send answer: ${t.message}") }
                                        }
                                        override fun onCreateFailure(error: String?) { Log.w(TAG, "setLocal fail: $error") }
                                        override fun onSetFailure(error: String?) { Log.w(TAG, "setLocal fail: $error") }
                                    }, answer)
                                }
                                override fun onSetSuccess() {}
                                override fun onCreateFailure(error: String?) { Log.w(TAG, "createAnswer fail: $error") }
                                override fun onSetFailure(error: String?) {}
                            }, constraints)
                        }
                        override fun onCreateFailure(error: String?) {}
                        override fun onSetFailure(error: String?) { Log.w(TAG, "setRemote fail: $error") }
                    }, desc)
                }
                "candidate" -> {
                    val obj = JSONObject(payload)
                    val candidate = IceCandidate(
                        obj.optString("sdpMid", "0"),
                        obj.optInt("sdpMLineIndex", 0),
                        obj.optString("candidate", "")
                    )
                    if (candidate.sdp.isEmpty()) return
                    val list = pendingCandidates.getOrPut(viewerId) { ArrayList() }
                    synchronized(list) {
                        if (!remoteSet.contains(viewerId) || !peers.containsKey(viewerId)) {
                            list.add(candidate)
                        } else {
                            peers[viewerId]?.addIceCandidate(candidate)
                        }
                    }
                }
                "bye" -> removePeer(viewerId)
            }
        } catch (t: Throwable) {
            Log.w(TAG, "signal $kind from $viewerId: ${t.message}")
        }
    }

    private fun flushPendingCandidates(viewerId: String) {
        val list = pendingCandidates.remove(viewerId) ?: return
        val pc = peers[viewerId] ?: return
        synchronized(list) {
            for (c in list) pc.addIceCandidate(c)
        }
    }

    private fun getOrCreatePeer(viewerId: String): PeerConnection {
        peers[viewerId]?.let { return it }
        val cfg = PeerConnection.RTCConfiguration(iceServers)
        cfg.sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
        cfg.bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE
        cfg.continualGatheringPolicy = PeerConnection.ContinualGatheringPolicy.GATHER_CONTINUALLY
        val pc = factory?.createPeerConnection(cfg, object : PeerConnection.Observer {
            override fun onSignalingChange(state: PeerConnection.SignalingState?) {}
            override fun onIceConnectionChange(state: PeerConnection.IceConnectionState?) {
                if (state == PeerConnection.IceConnectionState.FAILED) {
                    Log.w(TAG, "viewer $viewerId ICE failed")
                }
            }
            override fun onIceConnectionReceivingChange(receiving: Boolean) {}
            override fun onIceGatheringChange(state: PeerConnection.IceGatheringState?) {}
            override fun onIceCandidate(candidate: IceCandidate?) {
                if (candidate == null || candidate.sdp.isNullOrEmpty()) return
                try {
                    val out = JSONObject()
                        .put("candidate", candidate.sdp)
                        .put("sdpMid", candidate.sdpMid ?: "0")
                        .put("sdpMLineIndex", candidate.sdpMLineIndex)
                    sendSignal(viewerId, "candidate", out.toString())
                } catch (t: Throwable) { Log.w(TAG, "send candidate: ${t.message}") }
            }
            override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>?) {}
            override fun onAddStream(stream: org.webrtc.MediaStream?) {}
            override fun onRemoveStream(stream: org.webrtc.MediaStream?) {}
            override fun onDataChannel(channel: org.webrtc.DataChannel?) {}
            override fun onRenegotiationNeeded() {}
        }) ?: throw IllegalStateException("PeerConnection creation failed")
        videoTrack?.let { track ->
            try { pc.addTrack(track, listOf("snet-screen")) } catch (t: Throwable) { Log.w(TAG, "addTrack: ${t.message}") }
        }
        peers[viewerId] = pc
        return pc
    }

    private fun removePeer(viewerId: String) {
        pendingCandidates.remove(viewerId)
        remoteSet.remove(viewerId)
        val pc = peers.remove(viewerId) ?: return
        try { pc.close() } catch (_: Throwable) {}
        try { pc.dispose() } catch (_: Throwable) {}
    }

    private fun sendSignal(viewerId: String, kind: String, payload: String) {
        try {
            val body = JSONObject()
                .put("nid", nid)
                .put("to", viewerId)
                .put("kind", kind)
                .put("payload", payload)
            ctlText("POST", "/ctl/screen-share/signal", body)
        } catch (t: Throwable) {
            Log.w(TAG, "sendSignal $kind to $viewerId: ${t.message}")
        }
    }

    private fun shutdown(sendStop: Boolean, asyncCleanup: Boolean = false) {
        if (!stopping.compareAndSet(false, true)) return
        isRunning = false
        notifyEvent("stopping")
        if (asyncCleanup) {
            try { stopForeground(STOP_FOREGROUND_REMOVE) } catch (_: Throwable) {}
            Thread({
                finishShutdown(sendStop)
                stopSelf()
            }, "snet-screen-stop").start()
            return
        }
        finishShutdown(sendStop)
        if (sendStop) stopSelf()
    }

    private fun finishShutdown(sendStop: Boolean) {
        if (currentInstance === this) currentInstance = null
        eventsThread?.interrupt()
        heartbeatThread?.interrupt()
        adaptiveThread?.interrupt()
        unregisterDisplayListener()
        for (viewerId in pendingRequests.keys.toList()) cancelViewerRequestNotification(viewerId)
        pendingRequests.clear()
        activeViewers.clear()
        if (sendStop && nid.isNotEmpty() && sessionStarted.getAndSet(false)) {
            val stopNid = nid
            Thread({
                try {
                    ctlText("POST", "/ctl/screen-share/stop", JSONObject().put("nid", stopNid))
                } catch (_: Throwable) {
                }
            }, "snet-screen-stop-api").start()
        }
        for (id in peers.keys.toList()) removePeer(id)
        try { capturer?.stopCapture() } catch (_: Throwable) {}
        val cb = projectionCallback
        if (cb != null) {
            try { capturer?.getMediaProjection()?.unregisterCallback(cb) } catch (_: Throwable) {}
        }
        try { capturer?.getMediaProjection()?.stop() } catch (_: Throwable) {}
        projectionCallback = null
        try { capturer?.dispose() } catch (_: Throwable) {}
        try { videoTrack?.dispose() } catch (_: Throwable) {}
        try { videoSource?.dispose() } catch (_: Throwable) {}
        try { surfaceHelper?.dispose() } catch (_: Throwable) {}
        try { factory?.dispose() } catch (_: Throwable) {}
        try { eglBase?.release() } catch (_: Throwable) {}
        capturer = null; videoTrack = null; videoSource = null; surfaceHelper = null; factory = null; eglBase = null
        try { stopForeground(STOP_FOREGROUND_REMOVE) } catch (_: Throwable) {}
        notifyEvent("state-changed")
    }

    private fun ctlText(method: String, path: String, body: JSONObject?): String {
        val conn = URL("http://127.0.0.1:8081$path").openConnection() as HttpURLConnection
        conn.requestMethod = method
        conn.connectTimeout = 5000
        conn.readTimeout = 15000
        conn.useCaches = false
        try {
            if (body != null) {
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/json")
                conn.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
            }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val text = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            if (code !in 200..299) throw IllegalStateException("HTTP $code: $text")
            return text
        } finally {
            conn.disconnect()
        }
    }

    private fun urlEnc(v: String): String = URLEncoder.encode(v, "UTF-8")
}
