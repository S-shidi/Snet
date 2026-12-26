package com.snet.android

import android.Manifest
import android.app.Activity
import android.content.ContentValues
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.media.projection.MediaProjectionManager
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.MediaStore
import android.provider.Settings
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.widget.Toast
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.appcompat.app.AppCompatDelegate
import androidx.core.os.LocaleListCompat
import androidx.core.content.FileProvider
import androidx.webkit.WebViewAssetLoader
import androidx.webkit.WebViewClientCompat
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicBoolean

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private val mainHandler = Handler(Looper.getMainLooper())
    private var vpnPermissionDenied = false
    private var notificationPermissionRequested = false
    private val apkDownloading = AtomicBoolean(false)
    @Volatile
    private var pendingInstallApk: File? = null
    @Volatile
    private var pendingLogText: String? = null
    private var pendingShareNid: String = ""
    private var pendingShareApproval: Boolean = false
    private var pendingShareRequestId: String = ""
    private var pendingNotificationPayload: String = ""
    private var notificationDeliverAttempts = 0
    private val notificationDeliveryRunnable = Runnable { deliverPendingNotification() }
    private var pendingInviteLink: String = ""
    private var inviteDeliverAttempts = 0
    private val inviteDeliveryRunnable = Runnable { deliverPendingInvite() }
    private var fileChooserCallback: ValueCallback<Array<Uri>>? = null
    private val fileChooserLauncher = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val cb = fileChooserCallback
        fileChooserCallback = null
        cb?.onReceiveValue(WebChromeClient.FileChooserParams.parseResult(result.resultCode, result.data))
    }
    private val screenCaptureLauncher = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val nid = pendingShareNid
        val requireApproval = pendingShareApproval
        val requestId = pendingShareRequestId
        pendingShareNid = ""
        pendingShareApproval = false
        pendingShareRequestId = ""
        val data = result.data
        if (result.resultCode == Activity.RESULT_OK && data != null && nid.isNotBlank()) {
            try {
                ScreenShareService.start(this, nid, result.resultCode, data, requireApproval, requestId)
            } catch (e: Throwable) {
                notifyScreenShareRequestEvent("request-approval-failed", nid, requestId, "启动屏幕共享失败: ${e.message ?: e.javaClass.simpleName}")
                Toast.makeText(this, "启动屏幕共享失败: ${e.message ?: e.javaClass.simpleName}", Toast.LENGTH_LONG).show()
            }
        } else if (nid.isNotBlank()) {
            notifyScreenShareRequestEvent("request-approval-cancelled", nid, requestId)
            Toast.makeText(this, "已取消屏幕录制授权", Toast.LENGTH_SHORT).show()
        }
    }
    private val restartVpnRunnable = Runnable {
        // A network switch-off may have stopped the service after this rebuild
        // was queued. Do not resurrect a placeholder TUN in that case.
        if (!SnetVpnService.isRunning) return@Runnable
        if (VpnService.prepare(this) == null) {
            SnetVpnService.restart(this)
        }
    }

    private val vpnPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            vpnPermissionDenied = false
            startVpnService()
        } else {
            vpnPermissionDenied = true
            Toast.makeText(this, getString(R.string.vpn_permission_denied), Toast.LENGTH_SHORT).show()
        }
    }

    private val notificationPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { /* A foreground VPN can still run; the notification is best-effort. */ }

    private val logSaveLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        val text = pendingLogText
        pendingLogText = null
        val uri = result.data?.data
        if (result.resultCode == Activity.RESULT_OK && uri != null && text != null) {
            try {
                contentResolver.openOutputStream(uri)?.use { it.write(text.toByteArray(Charsets.UTF_8)) }
                    ?: throw IllegalStateException("无法打开保存位置")
                toast(getString(R.string.export_logs) + " 已保存")
            } catch (e: Exception) {
                toast(getString(R.string.export_failed, e.message ?: ""))
            }
        }
    }

    private val scanLauncher = registerForActivityResult(ScanContract()) { result ->
        val contents = result.contents
        if (contents.isNullOrBlank()) {
            sendScanError(getString(R.string.scan_cancelled))
        } else {
            sendScanResult(contents)
        }
    }

    private val installPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) {
        val apk = pendingInstallApk ?: return@registerForActivityResult
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || packageManager.canRequestPackageInstalls()) {
            pendingInstallApk = null
            launchApkInstallIntent(apk)
        } else {
            sendUpgradeProgress("error", 0, 0, 0, getString(R.string.install_permission_missing_title), getString(R.string.install_permission_missing_message))
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        applyStoredLocale()
        setContentView(R.layout.activity_main)

        webView = findViewById(R.id.webview)
        configureWebView()
        captureNotificationIntent(intent)
        captureDeepLinkIntent(intent)
        // Load the local shell first. Starting the Go control plane can take a
        // few seconds on a cold device; waiting for it here left the WebView
        // black until SnetCore.start() returned. The shell retries its status
        // request and fills in as soon as the daemon is ready.
        webView.loadUrl("https://appassets.androidplatform.net/assets/index.html")
        // Cold start must not create a TUN or request VPN permission. It does
        // start the local control plane so create/join works before any VPN
        // exists; the status-bar key appears only after an explicit network
        // toggle/create/join.
        Thread {
            val err = SnetCore.start(filesDir.absolutePath, 0, 8081)
            if (err.isNotEmpty()) {
                runOnUiThread {
                    Toast.makeText(this, getString(R.string.local_service_start_failed, err), Toast.LENGTH_LONG).show()
                }
            }
        }.start()
    }

    private fun applyStoredLocale() {
        val pref = getSharedPreferences("snet", MODE_PRIVATE).getString("language", "auto") ?: "auto"
        val locales = when (pref) {
            "zh-CN" -> LocaleListCompat.forLanguageTags("zh-CN")
            "zh-TW" -> LocaleListCompat.forLanguageTags("zh-TW")
            "en" -> LocaleListCompat.forLanguageTags("en")
            else -> LocaleListCompat.getEmptyLocaleList()
        }
        AppCompatDelegate.setApplicationLocales(locales)
    }

    private fun setVpnActive(active: Boolean) {
        if (!active) {
            vpnPermissionDenied = false
            mainHandler.removeCallbacks(restartVpnRunnable)
            SnetVpnService.stop(this)
            return
        }
        // The WebView may call this on every status refresh. Once the service
        // is up, onNetworksChanged() owns route rebuilds; do not re-prompt for
        // VPN/notification permission or start the service again. After a
        // denial, wait for the user to toggle the network off/on instead of
        // re-opening the system VPN prompt on every poll.
        if (SnetVpnService.isRunning || vpnPermissionDenied || SnetVpnService.shouldThrottleStart()) return
        requestNotificationPermissionIfNeeded()
        maybeRequestIgnoreBatteryOptimizations()
        requestVpnPermission()
    }

    private fun requestVpnPermission() {
        val intent = VpnService.prepare(this)
        if (intent != null) {
            vpnPermissionLauncher.launch(intent)
        } else {
            startVpnService()
        }
    }

    private fun startVpnService() {
        SnetVpnService.start(this)
    }

    private fun requestNotificationPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            if (notificationPermissionRequested) return
            notificationPermissionRequested = true
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }

    private fun maybeRequestIgnoreBatteryOptimizations() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) return
        val pm = getSystemService(PowerManager::class.java)
        if (pm.isIgnoringBatteryOptimizations(packageName)) return

        val prefs = getSharedPreferences("snet", MODE_PRIVATE)
        if (prefs.getBoolean("battery_prompted", false)) return
        prefs.edit().putBoolean("battery_prompted", true).apply()

        AlertDialog.Builder(this)
            .setTitle(R.string.battery_title)
            .setMessage(R.string.battery_message)
            .setPositiveButton(R.string.battery_settings) { _, _ ->
                val request = Intent(
                    Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:$packageName")
                )
                try {
                    startActivity(request)
                } catch (_: Exception) {
                    startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
                }
            }
            .setNegativeButton(R.string.later, null)
            .show()
    }

    private fun notifyScreenShareRequestEvent(kind: String, nid: String, requestId: String, reason: String = "") {
        try {
            val payload = JSONObject().apply {
                put("kind", kind)
                if (nid.isNotBlank()) put("nid", nid)
                if (requestId.isNotBlank()) put("requestId", requestId)
                if (reason.isNotBlank()) put("reason", reason)
            }.toString()
            webView.evaluateJavascript(
                "window.snetOnScreenShareEvent && window.snetOnScreenShareEvent(" + JSONObject.quote(payload) + ")",
                null
            )
        } catch (_: Throwable) {
        }
    }

    private fun configureWebView() {
        val settings = webView.settings
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.mediaPlaybackRequiresUserGesture = false
        settings.allowFileAccess = false
        // File inputs for peer-to-peer file transfer return content:// URIs;
        // the WebView reads them through ContentResolver without file:// access.
        settings.allowContentAccess = true
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
        settings.loadWithOverviewMode = false
        settings.useWideViewPort = true
        webView.setBackgroundColor(Color.parseColor("#0D1017"))
        if (BuildConfig.DEBUG) {
            WebView.setWebContentsDebuggingEnabled(true)
        }
        webView.addJavascriptInterface(NetworkBridge(), "SnetAndroid")

        val assetLoader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()

        webView.webViewClient = object : WebViewClientCompat() {
            override fun shouldInterceptRequest(
                view: WebView,
                request: WebResourceRequest
            ): WebResourceResponse? = assetLoader.shouldInterceptRequest(request.url)

            override fun onPageFinished(view: WebView?, url: String?) {
                super.onPageFinished(view, url)
                scheduleNotificationDelivery()
                scheduleInviteDelivery()
            }
        }

        webView.webChromeClient = object : WebChromeClient() {
            override fun onShowFileChooser(
                webView: WebView?,
                filePathCallback: ValueCallback<Array<Uri>>?,
                fileChooserParams: FileChooserParams?
            ): Boolean {
                fileChooserCallback?.onReceiveValue(null)
                fileChooserCallback = filePathCallback
                val intent = fileChooserParams?.createIntent()
                if (intent == null) {
                    fileChooserCallback = null
                    filePathCallback?.onReceiveValue(null)
                    return false
                }
                return try {
                    fileChooserLauncher.launch(intent)
                    true
                } catch (e: Exception) {
                    fileChooserCallback = null
                    filePathCallback?.onReceiveValue(null)
                    false
                }
            }
        }

    }

    private fun sendScanResult(text: String) {
        webView.evaluateJavascript("window.__snetScanResult(" + JSONObject.quote(text) + ")", null)
    }

    private fun sendScanError(message: String) {
        webView.evaluateJavascript("window.__snetScanError(" + JSONObject.quote(message) + ")", null)
    }

    private fun sendUpgradeProgress(
        state: String,
        percent: Int,
        downloaded: Long,
        total: Long,
        message: String,
        error: String = ""
    ) {
        val payload = JSONObject().apply {
            put("state", state)
            put("percent", percent)
            put("downloaded", downloaded)
            put("total", total)
            put("message", message)
            if (error.isNotEmpty()) {
                put("error", error)
            }
        }
        runOnUiThread {
            webView.evaluateJavascript(
                "window.__snetUpgradeProgress && window.__snetUpgradeProgress($payload)",
                null
            )
        }
    }

    private fun parseUrlList(json: String): List<String> {
        if (json.isBlank()) return emptyList()
        return try {
            val arr = JSONArray(json)
            (0 until arr.length()).mapNotNull { i ->
                arr.optString(i, "").trim().takeIf { it.isNotEmpty() }
            }
        } catch (_: Exception) {
            emptyList()
        }
    }

    private fun sha256Hex(file: File): String {
        val digest = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                digest.update(buf, 0, n)
            }
        }
        return digest.digest().joinToString("") { "%02x".format(it) }
    }

    private fun candidateDownloadUrls(rawUrl: String): List<String> {
        val u = rawUrl.trim()
        if (u.isEmpty()) return emptyList()
        val ghproxy = "https://ghproxy.net/"
        if (u.startsWith("https://github.com/") || u.startsWith("https://objects.githubusercontent.com/")) {
            return listOf(u, ghproxy + u)
        }
        if (u.startsWith(ghproxy)) {
            val orig = u.removePrefix(ghproxy)
            if (orig.isNotEmpty()) return listOf(orig, u)
        }
        return listOf(u)
    }

    private fun downloadApkFromUrl(urlStr: String, destFile: File) {
        var currentUrl = urlStr
        var redirects = 0
        var conn: HttpURLConnection? = null
        try {
            while (redirects < 6) {
                val u = URL(currentUrl)
                conn = (u.openConnection() as HttpURLConnection).apply {
                    connectTimeout = 15_000
                    readTimeout = 30_000
                    instanceFollowRedirects = false
                    setRequestProperty("User-Agent", "Snet-Android-Updater")
                }
                val code = conn.responseCode
                if (code in listOf(
                        HttpURLConnection.HTTP_MOVED_PERM,
                        HttpURLConnection.HTTP_MOVED_TEMP,
                        HttpURLConnection.HTTP_SEE_OTHER,
                        307,
                        308
                    )
                ) {
                    val loc = conn.getHeaderField("Location") ?: throw Exception(getString(R.string.apk_redirect_missing))
                    conn.disconnect()
                    currentUrl = URL(u, loc).toString()
                    redirects++
                    continue
                }
                if (code != HttpURLConnection.HTTP_OK) {
                    throw Exception("HTTP $code")
                }
                val total = conn.contentLengthLong
                val partFile = File(destFile.parentFile, "${destFile.name}.part")
                sendUpgradeProgress("downloading", 0, 0L, if (total > 0) total else 0L, getString(R.string.apk_downloading))

                val header = ByteArray(4)
                var headerFilled = 0
                var downloaded = 0L
                var lastReportAt = 0L

                conn.inputStream.use { input ->
                    FileOutputStream(partFile).use { output ->
                        val buf = ByteArray(32 * 1024)
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            if (n == 0) continue
                            if (headerFilled < 4) {
                                val take = minOf(4 - headerFilled, n)
                                System.arraycopy(buf, 0, header, headerFilled, take)
                                headerFilled += take
                            }
                            output.write(buf, 0, n)
                            downloaded += n
                            val now = System.currentTimeMillis()
                            if (now - lastReportAt >= 80) {
                                lastReportAt = now
                                val pct = if (total > 0) ((downloaded * 95L) / total).toInt().coerceIn(0, 95) else 50
                                sendUpgradeProgress("downloading", pct, downloaded, if (total > 0) total else 0L, getString(R.string.apk_downloading))
                            }
                        }
                        output.flush()
                    }
                }
                if (downloaded < 64 * 1024) {
                    partFile.delete()
                    throw Exception(getString(R.string.apk_bad_size, downloaded))
                }
                if (total > 0 && downloaded != total) {
                    partFile.delete()
                    throw Exception(getString(R.string.apk_incomplete, downloaded, total))
                }
                if (headerFilled < 4 ||
                    header[0] != 'P'.code.toByte() ||
                    header[1] != 'K'.code.toByte() ||
                    header[2] != 0x03.toByte() ||
                    header[3] != 0x04.toByte()
                ) {
                    partFile.delete()
                    throw Exception(getString(R.string.apk_invalid))
                }
                if (destFile.exists()) destFile.delete()
                if (!partFile.renameTo(destFile)) {
                    partFile.copyTo(destFile, overwrite = true)
                    partFile.delete()
                }
                return
            }
            throw Exception(getString(R.string.apk_too_many_redirects))
        } finally {
            conn?.disconnect()
        }
    }

    private fun promptOrInstallApk(apkFile: File) {
        runOnUiThread {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !packageManager.canRequestPackageInstalls()) {
                pendingInstallApk = apkFile
                sendUpgradeProgress("installing", 98, apkFile.length(), apkFile.length(), getString(R.string.install_permission_needed))
                try {
                    val intent = Intent(
                        Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:$packageName")
                    )
                    installPermissionLauncher.launch(intent)
                } catch (e: Exception) {
                    sendUpgradeProgress("error", 0, 0, 0, getString(R.string.install_permission_open_failed, e.message ?: ""), e.message ?: getString(R.string.install_permission_failed))
                }
                return@runOnUiThread
            }
            launchApkInstallIntent(apkFile)
        }
    }

    private fun launchApkInstallIntent(apkFile: File) {
        try {
            val uri = FileProvider.getUriForFile(
                this@MainActivity,
                "$packageName.fileprovider",
                apkFile
            )
            val intent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(uri, "application/vnd.android.package-archive")
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            sendUpgradeProgress("restarting", 100, apkFile.length(), apkFile.length(), getString(R.string.apk_restarting))
            startActivity(intent)
        } catch (e: Exception) {
            sendUpgradeProgress("error", 0, 0, 0, getString(R.string.install_launch_failed, e.message ?: ""), e.message ?: getString(R.string.install_launcher_failed))
        }
    }

    private fun toast(message: String) {
        Toast.makeText(applicationContext, message, Toast.LENGTH_LONG).show()
    }

    inner class NetworkBridge {
        @JavascriptInterface
        fun setLanguage(language: String) {
            getSharedPreferences("snet", MODE_PRIVATE).edit().putString("language", language).apply()
            runOnUiThread { applyStoredLocale() }
        }

        @JavascriptInterface
        fun setVpnActive(active: Boolean) {
            runOnUiThread { this@MainActivity.setVpnActive(active) }
        }

        @JavascriptInterface
        fun getScreenShareState(): String = ScreenShareService.stateJson()

        @JavascriptInterface
        fun onNetworksChanged() {
            runOnUiThread {
                // Route refresh only. If the user has not started the VPN,
                // this must not create a TUN or show the status-bar key.
                if (!SnetVpnService.isRunning) return@runOnUiThread
                // Give the create/join HTTP response a moment to reach the
                // WebView before rebuilding the TUN; the daemon itself keeps
                // running, so this is only a route/address refresh.
                mainHandler.removeCallbacks(restartVpnRunnable)
                mainHandler.postDelayed(restartVpnRunnable, 600)
            }
        }

        @JavascriptInterface
        fun openNotificationSettings() {
            runOnUiThread {
                try {
                    val intent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                        Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
                    } else {
                        Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName"))
                    }
                    startActivity(intent)
                } catch (_: Throwable) {
                    try {
                        startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName")))
                    } catch (_: Throwable) {
                    }
                }
            }
        }

        @JavascriptInterface
        fun startScreenShare(nid: String, requireApproval: Boolean) {
            runOnUiThread {
                val target = nid.trim()
                if (target.isEmpty()) {
                    toast("缺少网络 ID")
                    return@runOnUiThread
                }
                if (ScreenShareService.isRunning) {
                    toast("屏幕共享已在进行中")
                    return@runOnUiThread
                }
                pendingShareNid = target
                pendingShareApproval = requireApproval
                try {
                    val mgr = getSystemService(MediaProjectionManager::class.java)
                    screenCaptureLauncher.launch(mgr.createScreenCaptureIntent())
                } catch (e: Throwable) {
                    pendingShareNid = ""
                    pendingShareApproval = false
                    toast("无法请求屏幕录制权限: ${e.message ?: e.javaClass.simpleName}")
                }
            }
        }

        @JavascriptInterface
        fun approveScreenShareRequest(nid: String, requestId: String) {
            runOnUiThread {
                val targetNid = nid.trim()
                val targetRequest = requestId.trim()
                if (targetNid.isEmpty() || targetRequest.isEmpty()) {
                    toast("缺少查看屏幕请求参数")
                    return@runOnUiThread
                }
                if (ScreenShareService.isRunning) {
                    Thread({
                        try {
                            val conn = URL("http://127.0.0.1:8081/ctl/screen-share/requests/approve").openConnection() as HttpURLConnection
                            conn.requestMethod = "POST"
                            conn.connectTimeout = 3000
                            conn.readTimeout = 8000
                            conn.doOutput = true
                            conn.setRequestProperty("Content-Type", "application/json")
                            conn.outputStream.use {
                                it.write(JSONObject().put("nid", targetNid).put("requestId", targetRequest).toString().toByteArray(Charsets.UTF_8))
                            }
                            if (conn.responseCode !in 200..299) {
                                throw IllegalStateException("HTTP ${conn.responseCode}")
                            }
                            conn.disconnect()
                            runOnUiThread {
                                toast("已同意查看屏幕请求")
                                notifyScreenShareRequestEvent("request-approved", targetNid, targetRequest)
                                webView.evaluateJavascript("window.snetRefresh && window.snetRefresh()", null)
                            }
                        } catch (e: Throwable) {
                            runOnUiThread {
                                notifyScreenShareRequestEvent("request-approval-failed", targetNid, targetRequest, "同意查看屏幕请求失败: ${e.message ?: e.javaClass.simpleName}")
                                toast("同意查看屏幕请求失败: ${e.message ?: e.javaClass.simpleName}")
                            }
                        }
                    }, "snet-share-approve").start()
                    return@runOnUiThread
                }
                pendingShareNid = targetNid
                pendingShareApproval = false
                pendingShareRequestId = targetRequest
                try {
                    val mgr = getSystemService(MediaProjectionManager::class.java)
                    screenCaptureLauncher.launch(mgr.createScreenCaptureIntent())
                } catch (e: Throwable) {
                    pendingShareNid = ""
                    pendingShareRequestId = ""
                    notifyScreenShareRequestEvent("request-approval-failed", targetNid, targetRequest, "无法请求屏幕录制权限: ${e.message ?: e.javaClass.simpleName}")
                    toast("无法请求屏幕录制权限: ${e.message ?: e.javaClass.simpleName}")
                }
            }
        }

        @JavascriptInterface
        fun stopScreenShare() {
            runOnUiThread {
                ScreenShareService.stop(this@MainActivity)
                mainHandler.postDelayed({ webView.evaluateJavascript("window.snetRefresh && window.snetRefresh()", null) }, 400)
            }
        }

        @JavascriptInterface
        fun openScreenShareViewer(nid: String, nodeId: String) {
            runOnUiThread {
                val targetNid = nid.trim()
                val sharer = nodeId.trim()
                if (targetNid.isEmpty() || sharer.isEmpty()) {
                    toast("缺少屏幕共享参数")
                    return@runOnUiThread
                }
                try {
                    val intent = Intent(this@MainActivity, ScreenShareViewerActivity::class.java).apply {
                        putExtra(ScreenShareViewerActivity.EXTRA_NID, targetNid)
                        putExtra(ScreenShareViewerActivity.EXTRA_SHARER, sharer)
                    }
                    startActivity(intent)
                } catch (e: Throwable) {
                    toast("无法打开观看窗口: ${e.message ?: e.javaClass.simpleName}")
                }
            }
        }

        @JavascriptInterface
        fun saveDiagnosticLog(text: String): String {
            val fileName = "snet-diagnostic-" + System.currentTimeMillis() + ".log"
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                return try {
                    val values = ContentValues().apply {
                        put(MediaStore.Downloads.DISPLAY_NAME, fileName)
                        put(MediaStore.Downloads.MIME_TYPE, "text/plain")
                        put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/Snet")
                    }
                    val uri = contentResolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
                        ?: throw IllegalStateException("无法创建下载文件")
                    contentResolver.openOutputStream(uri)?.use { it.write(text.toByteArray(Charsets.UTF_8)) }
                        ?: throw IllegalStateException("无法写入下载文件")
                    val shown = "下载/Snet/" + fileName
                    runOnUiThread { toast("诊断日志已保存到 " + shown) }
                    shown
                } catch (e: Exception) {
                    runOnUiThread { toast(getString(R.string.export_failed, e.message ?: "")) }
                    ""
                }
            }
            pendingLogText = text
            runOnUiThread {
                try {
                    val intent = Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
                        addCategory(Intent.CATEGORY_OPENABLE)
                        type = "text/plain"
                        putExtra(Intent.EXTRA_TITLE, fileName)
                    }
                    logSaveLauncher.launch(intent)
                } catch (e: Exception) {
                    pendingLogText = null
                    toast(getString(R.string.export_failed, e.message ?: ""))
                }
            }
            return "系统选择的保存位置"
        }

        @JavascriptInterface
        fun openExternal(url: String): Boolean {
            val trimmed = url.trim()
            if (!trimmed.startsWith("http://", ignoreCase = true) && !trimmed.startsWith("https://", ignoreCase = true)) {
                return false
            }
            val intent = Intent(Intent.ACTION_VIEW, Uri.parse(trimmed))
            if (intent.resolveActivity(packageManager) == null) {
                return false
            }
            runOnUiThread {
                try {
                    startActivity(intent)
                } catch (_: Exception) {
                    Toast.makeText(this@MainActivity, "无法打开浏览器", Toast.LENGTH_SHORT).show()
                }
            }
            return true
        }

        @JavascriptInterface
        fun startScan() {
            runOnUiThread {
                val options = ScanOptions()
                    .setDesiredBarcodeFormats(ScanOptions.QR_CODE)
                    .setPrompt(getString(R.string.scan_prompt))
                    .setBeepEnabled(false)
                    .setOrientationLocked(false)
                scanLauncher.launch(options)
            }
        }

        @JavascriptInterface
        fun downloadAndInstallApk(url: String, urlsJson: String, sha256: String) {
            val trimmed = url.trim()
            if (trimmed.isEmpty()) {
                sendUpgradeProgress("error", 0, 0, 0, getString(R.string.apk_url_empty), getString(R.string.apk_url_empty))
                return
            }
            if (!apkDownloading.compareAndSet(false, true)) {
                return
            }
            Thread {
                try {
                    val destFile = File(cacheDir, "snet-upgrade.apk")
                    val candidates = buildList {
                        parseUrlList(urlsJson).forEach { add(it) }
                        if (isEmpty()) candidateDownloadUrls(trimmed).forEach { add(it) }
                    }.distinct()
                    var lastErr: Exception? = null
                    var ok = false
                    for (cand in candidates) {
                        try {
                            downloadApkFromUrl(cand, destFile)
                            ok = true
                            break
                        } catch (e: Exception) {
                            lastErr = e
                        }
                    }
                    if (!ok) {
                        val msg = lastErr?.message ?: getString(R.string.network_request_failed)
                        sendUpgradeProgress("error", 0, 0, 0, getString(R.string.apk_download_failed, msg), msg)
                        return@Thread
                    }
                    val wantSHA = sha256.trim()
                    if (wantSHA.isNotEmpty()) {
                        val actualSHA = sha256Hex(destFile)
                        if (!actualSHA.equals(wantSHA, ignoreCase = true)) {
                            destFile.delete()
                            val msg = "安装包校验失败（SHA-256 不匹配）"
                            sendUpgradeProgress("error", 0, 0, 0, msg, msg)
                            return@Thread
                        }
                    }
                    sendUpgradeProgress("installing", 98, destFile.length(), destFile.length(), getString(R.string.apk_verifying))
                    promptOrInstallApk(destFile)
                } finally {
                    apkDownloading.set(false)
                }
            }.start()
        }
    }

    override fun onNewIntent(intent: Intent?) {
        super.onNewIntent(intent)
        if (intent != null) setIntent(intent)
        captureNotificationIntent(intent)
        captureDeepLinkIntent(intent)
        scheduleNotificationDelivery()
        scheduleInviteDelivery()
    }

    private fun captureDeepLinkIntent(intent: Intent?) {
        if (intent == null || intent.action != Intent.ACTION_VIEW) return
        val data = intent.data ?: return
        if (!data.scheme.equals("snet", ignoreCase = true)) return
        if (!data.host.equals("join", ignoreCase = true)) return
        pendingInviteLink = data.toString()
        inviteDeliverAttempts = 0
        intent.data = null
    }

    private fun scheduleInviteDelivery() {
        if (pendingInviteLink.isEmpty()) return
        mainHandler.removeCallbacks(inviteDeliveryRunnable)
        mainHandler.postDelayed(inviteDeliveryRunnable, 200)
    }

    private fun deliverPendingInvite() {
        val link = pendingInviteLink
        if (link.isEmpty() || !::webView.isInitialized || isFinishing || isDestroyed) return
        val script = "(function(){try{if(typeof window.snetOpenInvite==='function'){" +
            "window.snetOpenInvite(" + JSONObject.quote(link) + ");return 'ok';}}catch(e){}return 'wait';})()"
        webView.evaluateJavascript(script) { result ->
            if (result != null && result.contains("ok")) {
                if (pendingInviteLink == link) pendingInviteLink = ""
            } else if (inviteDeliverAttempts < 60) {
                inviteDeliverAttempts++
                mainHandler.removeCallbacks(inviteDeliveryRunnable)
                mainHandler.postDelayed(inviteDeliveryRunnable, 200)
            }
        }
    }

    private fun captureNotificationIntent(intent: Intent?) {
        if (intent == null) return
        val itemJson = intent.getStringExtra(SnetRequestNotifications.EXTRA_ITEM_JSON)?.trim().orEmpty()
        if (itemJson.isEmpty()) return
        val openAction = intent.getStringExtra(SnetRequestNotifications.EXTRA_OPEN_ACTION)?.trim().orEmpty().ifEmpty { "open" }
        intent.removeExtra(SnetRequestNotifications.EXTRA_ITEM_JSON)
        intent.removeExtra(SnetRequestNotifications.EXTRA_OPEN_ACTION)
        try {
            val item = JSONObject(itemJson)
            pendingNotificationPayload = JSONObject()
                .put("item", item)
                .put("action", openAction)
                .toString()
            notificationDeliverAttempts = 0
        } catch (_: Throwable) {
        }
    }

    private fun scheduleNotificationDelivery() {
        if (pendingNotificationPayload.isEmpty()) return
        mainHandler.removeCallbacks(notificationDeliveryRunnable)
        mainHandler.postDelayed(notificationDeliveryRunnable, 200)
    }

    private fun deliverPendingNotification() {
        val payload = pendingNotificationPayload
        if (payload.isEmpty() || !::webView.isInitialized || isFinishing || isDestroyed) return
        val script = "(function(){try{if(typeof window.snetOpenNotification==='function'){" +
            "window.snetOpenNotification(JSON.parse(" + JSONObject.quote(payload) + "));return 'ok';}}catch(e){}return 'wait';})()"
        webView.evaluateJavascript(script) { result ->
            if (result != null && result.contains("ok")) {
                if (pendingNotificationPayload == payload) pendingNotificationPayload = ""
            } else if (notificationDeliverAttempts < 60) {
                notificationDeliverAttempts++
                mainHandler.removeCallbacks(notificationDeliveryRunnable)
                mainHandler.postDelayed(notificationDeliveryRunnable, 200)
            }
        }
    }

    override fun onResume() {
        super.onResume()
        SnetVpnService.setActivityForeground(true, this)
        scheduleNotificationDelivery()
        scheduleInviteDelivery()
        ScreenShareService.setEventListener { payload ->
            runOnUiThread {
                if (!isFinishing && !isDestroyed) {
                    webView.evaluateJavascript(
                        "window.snetOnScreenShareEvent && window.snetOnScreenShareEvent(" + JSONObject.quote(payload) + ")",
                        null
                    )
                }
            }
        }
        mainHandler.post {
            if (!isFinishing && !isDestroyed) {
                webView.evaluateJavascript(
                    "window.snetOnScreenShareEvent && window.snetOnScreenShareEvent('{\"kind\":\"state-changed\"}')",
                    null
                )
            }
        }
        // The user may have granted VPN access from system settings after the
        // permission dialog was dismissed. Let the next status refresh retry.
        if (vpnPermissionDenied && VpnService.prepare(this) == null) {
            vpnPermissionDenied = false
        }
        val apk = pendingInstallApk
        if (apk != null && (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || packageManager.canRequestPackageInstalls())) {
            pendingInstallApk = null
            launchApkInstallIntent(apk)
        }
    }

    override fun onPause() {
        SnetVpnService.setActivityForeground(false)
        ScreenShareService.setEventListener(null)
        super.onPause()
    }

    override fun onDestroy() {
        ScreenShareService.setEventListener(null)
        mainHandler.removeCallbacks(restartVpnRunnable)
        mainHandler.removeCallbacks(notificationDeliveryRunnable)
        mainHandler.removeCallbacks(inviteDeliveryRunnable)
        webView.destroy()
        super.onDestroy()
    }
}
