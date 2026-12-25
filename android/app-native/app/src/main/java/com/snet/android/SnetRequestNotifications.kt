package com.snet.android

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.widget.Toast
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Consumes the daemon notification center event stream in the background and
 * mirrors pending requests and results as Android notifications with direct
 * accept/decline/approve actions. Action buttons call back into snetd through
 * its local control API; tapping a notification opens MainActivity with a
 * deep-link payload that the shared Web UI locates.
 */
object SnetRequestNotifications {
    private const val TAG = "SnetRequestNotify"
    private const val CHANNEL_REQUESTS = "snet_requests"
    private const val CHANNEL_REQUESTS_SILENT = "snet_requests_silent"
    private const val CHANNEL_RESULTS = "snet_results"
    private const val CHANNEL_RESULTS_SILENT = "snet_results_silent"
    private const val NOTIFY_ID_BASE = 0x70000000
    private const val CTL_BASE = "http://127.0.0.1:8081"

    const val ACTION_NOTIFICATION_ACTION = "com.snet.android.action.NOTIFICATION_ACTION"
    const val EXTRA_ITEM_ID = "notificationItemId"
    const val EXTRA_ACTION = "notificationAction"
    const val EXTRA_ITEM_JSON = "notificationItemJson"
    const val EXTRA_OPEN_ACTION = "notificationOpenAction"

    @Volatile private var started = false
    @Volatile private var generation = 0L
    @Volatile private var appContext: Context? = null
    @Volatile private var seq = 0L
    private var worker: Thread? = null
    private val foreground = AtomicBoolean(false)
    private val active = ConcurrentHashMap<String, JSONObject>()
    private val posted = ConcurrentHashMap<String, Int>()
    private val settingsLock = Any()
    private var settings = defaultSettings()
    private val mainHandler = Handler(Looper.getMainLooper())

    private fun defaultSettings(): JSONObject = JSONObject()
        .put("enabled", true)
        .put("fileTransfer", true)
        .put("screenShare", true)
        .put("networkApproval", true)
        .put("results", true)
        .put("onlyWhenAway", true)
        .put("sound", true)

    fun start(context: Context) {
        val app = context.applicationContext
        appContext = app
        ensureChannels(app)
        synchronized(this) {
            if (started) return
            started = true
            generation++
            val gen = generation
            seq = 0L
            worker = Thread({ loop(gen) }, "snet-notifications").also {
                it.isDaemon = true
                it.start()
            }
        }
    }

    fun stop() {
        started = false
        generation++
        worker?.interrupt()
        worker = null
        val ctx = appContext ?: return
        cancelAllPosted(ctx)
        active.clear()
    }

    fun onForegroundChanged(context: Context?, isForeground: Boolean) {
        if (context != null) appContext = context.applicationContext
        foreground.set(isForeground)
        val ctx = appContext ?: return
        if (isForeground) {
            cancelAllPosted(ctx)
        } else {
            postActivePending(ctx)
        }
    }

    fun performAction(context: Context, itemId: String, action: String) {
        val ctx = context.applicationContext
        appContext = ctx
        cancelPosted(ctx, itemId)
        active.remove(itemId)
        try {
            val body = JSONObject().put("id", itemId).put("action", action)
            ctlPost("/ctl/notifications/action", body)
            val label = when (action) {
                "accept" -> "已接受"
                "approve" -> "已同意"
                "decline", "deny" -> "已拒绝"
                else -> "已处理"
            }
            mainHandler.post { Toast.makeText(ctx, label, Toast.LENGTH_SHORT).show() }
        } catch (t: Throwable) {
            Log.w(TAG, "notification action $action failed: ${t.message}")
            SnetCore.appendLog("[notify] action $action failed: ${t.message}")
            mainHandler.post { Toast.makeText(ctx, "请求已处理或已过期", Toast.LENGTH_SHORT).show() }
        }
    }

    private fun ensureChannels(ctx: Context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val nm = ctx.getSystemService(NotificationManager::class.java) ?: return
        val requests = NotificationChannel(CHANNEL_REQUESTS, "请求与审批", NotificationManager.IMPORTANCE_HIGH)
        requests.description = "文件互传、远程屏幕与网络审批请求"
        requests.enableVibration(true)
        nm.createNotificationChannel(requests)
        val requestsSilent = NotificationChannel(CHANNEL_REQUESTS_SILENT, "请求与审批（静音）", NotificationManager.IMPORTANCE_HIGH)
        requestsSilent.description = "文件互传、远程屏幕与网络审批请求（不提示音）"
        requestsSilent.setSound(null, null)
        requestsSilent.enableVibration(false)
        nm.createNotificationChannel(requestsSilent)
        val results = NotificationChannel(CHANNEL_RESULTS, "通知与结果", NotificationManager.IMPORTANCE_DEFAULT)
        results.description = "请求处理结果与完成提醒"
        nm.createNotificationChannel(results)
        val resultsSilent = NotificationChannel(CHANNEL_RESULTS_SILENT, "通知与结果（静音）", NotificationManager.IMPORTANCE_DEFAULT)
        resultsSilent.description = "请求处理结果与完成提醒（不提示音）"
        resultsSilent.setSound(null, null)
        resultsSilent.enableVibration(false)
        nm.createNotificationChannel(resultsSilent)
    }

    private fun loop(gen: Long) {
        var failures = 0
        while (started && generation == gen) {
            try {
                val ctx = appContext ?: break
                val snap = JSONObject(ctlGet("/ctl/notifications/requests"))
                val snapSeq = snap.optLong("seq", 0L)
                if (seq == 0L || snapSeq < seq) seq = snapSeq
                snap.optJSONObject("settings")?.let { updateSettings(ctx, it) }
                val liveIds = HashSet<String>()
                val liveItems = ArrayList<JSONObject>()
                val arr = snap.optJSONArray("active") ?: JSONArray()
                for (i in 0 until arr.length()) {
                    val item = arr.optJSONObject(i) ?: continue
                    val id = item.optString("id").trim()
                    if (id.isEmpty() || item.optString("state") != "pending") continue
                    liveIds.add(id)
                    liveItems.add(item)
                }
                synchronized(active) {
                    active.clear()
                    for (item in liveItems) active[item.optString("id").trim()] = item
                }
                for (id in posted.keys.toList()) {
                    if (!liveIds.contains(id)) cancelPosted(ctx, id)
                }
                if (foreground.get()) cancelAllPosted(ctx) else postActivePending(ctx)
                val rawEvents = ctlGet("/ctl/notifications/events?after=$seq&wait=5")
                failures = 0
                if (!started || generation != gen) return
                if (rawEvents.isBlank()) continue
                val events = JSONArray(rawEvents)
                for (i in 0 until events.length()) {
                    val ev = events.optJSONObject(i) ?: continue
                    val evSeq = ev.optLong("seq", 0L)
                    if (evSeq > seq) seq = evSeq
                    val item = ev.optJSONObject("item") ?: continue
                    val id = item.optString("id").trim()
                    if (id.isEmpty()) continue
                    if (ev.optString("type") == "resolved") {
                        if (item.optString("state") == "pending") synchronized(active) { active.remove(id) }
                        cancelPosted(ctx, id)
                        continue
                    }
                    if (ev.optString("type") != "added") continue
                    if (item.optString("state") == "pending") {
                        synchronized(active) { active[id] = item }
                    }
                    handleAdded(ctx, item)
                }
            } catch (_: InterruptedException) {
                return
            } catch (t: Throwable) {
                if (!started || generation != gen) return
                failures++
                try {
                    Thread.sleep(if (seq == 0L) 700L else minOf(5000L, 800L * failures))
                } catch (_: InterruptedException) {
                    return
                }
            }
        }
    }

    private fun updateSettings(ctx: Context, next: JSONObject) {
        var disabled = false
        synchronized(settingsLock) {
            val wasEnabled = settings.optBoolean("enabled", true)
            settings = next
            disabled = wasEnabled && !next.optBoolean("enabled", true)
        }
        if (disabled) {
            cancelAllPosted(ctx)
        } else {
            synchronized(active) {
                for ((id, item) in active) {
                    if (!allowed(item)) cancelPosted(ctx, id)
                }
            }
        }
    }

    private fun currentSettings(): JSONObject = synchronized(settingsLock) { JSONObject(settings.toString()) }

    private fun allowed(item: JSONObject): Boolean {
        val s = currentSettings()
        if (!s.optBoolean("enabled", true)) return false
        val kind = item.optString("kind")
        if (kind == "notification-test") return true
        val isResult = item.optString("state") == "result" || kind.endsWith("-result")
        if (isResult && !s.optBoolean("results", true)) return false
        if (kind.startsWith("file-transfer") && !s.optBoolean("fileTransfer", true)) return false
        if (kind.startsWith("screen-share") && !s.optBoolean("screenShare", true)) return false
        if (kind.startsWith("network-approval") && !s.optBoolean("networkApproval", true)) return false
        return true
    }

    private fun allowedInForeground(item: JSONObject): Boolean {
        if (!foreground.get()) return true
        if (item.optString("kind") == "notification-test") return true
        return !currentSettings().optBoolean("onlyWhenAway", true)
    }

    private fun handleAdded(ctx: Context, item: JSONObject) {
        val id = item.optString("id").trim()
        if (id.isEmpty()) return
        if (item.optString("state") == "pending" && posted.containsKey(id)) return
        if (!allowed(item) || !allowedInForeground(item)) return
        if (!canPostNotifications(ctx)) return
        post(ctx, item)
    }

    private fun canPostNotifications(ctx: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        return ContextCompat.checkSelfPermission(ctx, android.Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
    }

    private fun postActivePending(ctx: Context) {
        if (!started) return
        val s = currentSettings()
        if (!s.optBoolean("enabled", true)) return
        if (!canPostNotifications(ctx)) return
        val items = synchronized(active) { active.values.map { JSONObject(it.toString()) } }
        for (item in items) {
            val id = item.optString("id").trim()
            if (id.isEmpty() || posted.containsKey(id)) continue
            if (!allowed(item) || !allowedInForeground(item)) continue
            post(ctx, item)
        }
    }

    private fun post(ctx: Context, item: JSONObject) {
        try {
            val id = item.optString("id").trim()
            if (id.isEmpty()) return
            val kind = item.optString("kind")
            val isRequest = item.optString("state") == "pending"
            val isResult = item.optString("state") == "result" || kind.endsWith("-result")
            val sound = currentSettings().optBoolean("sound", true)
            val channel = when {
                isRequest && sound -> CHANNEL_REQUESTS
                isRequest -> CHANNEL_REQUESTS_SILENT
                sound -> CHANNEL_RESULTS
                else -> CHANNEL_RESULTS_SILENT
            }
            val nm = ctx.getSystemService(NotificationManager::class.java) ?: return
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            val itemJson = item.toString()

            val openIntent = Intent(ctx, MainActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
                putExtra(EXTRA_ITEM_JSON, itemJson)
                putExtra(EXTRA_OPEN_ACTION, "open")
            }
            val openPi = PendingIntent.getActivity(ctx, requestCode(id, "open"), openIntent, flags)

            val builder = NotificationCompat.Builder(ctx, channel)
                .setSmallIcon(R.mipmap.ic_launcher)
                .setContentTitle(item.optString("title").ifBlank { "Snet" })
                .setContentText(item.optString("body"))
                .setStyle(NotificationCompat.BigTextStyle().bigText(item.optString("body")))
                .setCategory(if (isRequest) NotificationCompat.CATEGORY_EVENT else NotificationCompat.CATEGORY_STATUS)
                .setPriority(if (isRequest) NotificationCompat.PRIORITY_HIGH else NotificationCompat.PRIORITY_DEFAULT)
                .setAutoCancel(true)
                .setOnlyAlertOnce(true)
                .setSilent(!sound)
                .setContentIntent(openPi)

            when (kind) {
                "file-transfer-request" -> {
                    addServiceAction(ctx, builder, id, itemJson, "decline", "拒绝", flags)
                    addServiceAction(ctx, builder, id, itemJson, "accept", "接受", flags)
                }
                "network-approval" -> {
                    addServiceAction(ctx, builder, id, itemJson, "deny", "拒绝", flags)
                    addServiceAction(ctx, builder, id, itemJson, "approve", "批准", flags)
                }
                "screen-share-viewer" -> {
                    addServiceAction(ctx, builder, id, itemJson, "deny", "拒绝", flags)
                    addServiceAction(ctx, builder, id, itemJson, "approve", "同意", flags)
                }
                "screen-share-request" -> {
                    addServiceAction(ctx, builder, id, itemJson, "deny", "拒绝", flags)
                    val approveIntent = Intent(ctx, MainActivity::class.java).apply {
                        addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
                        putExtra(EXTRA_ITEM_JSON, itemJson)
                        putExtra(EXTRA_OPEN_ACTION, "approve-screen-request")
                    }
                    val approvePi = PendingIntent.getActivity(ctx, requestCode(id, "approve"), approveIntent, flags)
                    builder.addAction(0, "同意", approvePi)
                }
            }
            val notificationId = notificationId(id)
            nm.notify(notificationId, builder.build())
            if (isRequest && !isResult && kind != "notification-test") {
                posted[id] = notificationId
            }
        } catch (t: Throwable) {
            Log.w(TAG, "post notification failed: ${t.message}")
        }
    }

    private fun addServiceAction(
        ctx: Context,
        builder: NotificationCompat.Builder,
        itemId: String,
        itemJson: String,
        action: String,
        label: String,
        flags: Int,
    ) {
        val intent = Intent(ctx, SnetVpnService::class.java).apply {
            this.action = ACTION_NOTIFICATION_ACTION
            putExtra(EXTRA_ITEM_ID, itemId)
            putExtra(EXTRA_ITEM_JSON, itemJson)
            putExtra(EXTRA_ACTION, action)
        }
        val pi = PendingIntent.getService(ctx, requestCode(itemId, action), intent, flags)
        builder.addAction(0, label, pi)
    }

    private fun requestCode(id: String, action: String): Int = (id.hashCode() * 31 + action.hashCode()) and 0x3FFFFFFF

    private fun notificationId(id: String): Int = NOTIFY_ID_BASE + (id.hashCode() and 0x0FFFFFFF)

    fun cancelPosted(ctx: Context, itemId: String) {
        posted.remove(itemId)
        try {
            ctx.getSystemService(NotificationManager::class.java)?.cancel(notificationId(itemId))
        } catch (_: Throwable) {
        }
    }

    private fun cancelAllPosted(ctx: Context) {
        val ids = posted.keys.toList()
        posted.clear()
        try {
            val nm = ctx.getSystemService(NotificationManager::class.java)
            for (id in ids) nm?.cancel(notificationId(id))
        } catch (_: Throwable) {
        }
    }

    private fun ctlGet(path: String): String {
        val conn = URL(CTL_BASE + path).openConnection() as HttpURLConnection
        conn.requestMethod = "GET"
        conn.connectTimeout = 2500
        conn.readTimeout = 12000
        conn.useCaches = false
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
        val conn = URL(CTL_BASE + path).openConnection() as HttpURLConnection
        conn.requestMethod = "POST"
        conn.connectTimeout = 4000
        conn.readTimeout = 10000
        conn.doOutput = true
        conn.useCaches = false
        conn.setRequestProperty("Content-Type", "application/json")
        try {
            conn.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
            val code = conn.responseCode
            if (code !in 200..299) {
                val stream = if (code in 200..299) conn.inputStream else conn.errorStream
                val text = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
                throw IllegalStateException("HTTP $code: $text")
            }
        } finally {
            conn.disconnect()
        }
    }
}
