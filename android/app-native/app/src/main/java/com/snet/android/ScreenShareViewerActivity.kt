package com.snet.android

import android.graphics.Color
import android.os.Build
import android.os.Bundle
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.appcompat.app.AppCompatActivity
import androidx.webkit.WebViewAssetLoader
import androidx.webkit.WebViewClientCompat
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Dedicated Android viewer window for a network member's screen share.
 * It reuses the shared Web UI viewer route in its own Activity so the main
 * Snet screen is not replaced or covered by the video.
 */
class ScreenShareViewerActivity : AppCompatActivity() {
    companion object {
        const val EXTRA_NID = "nid"
        const val EXTRA_SHARER = "sharer"
    }

    private lateinit var webView: WebView
    private var viewerNid: String = ""
    private val left = AtomicBoolean(false)

    @Suppress("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val nid = intent.getStringExtra(EXTRA_NID)?.trim().orEmpty()
        val sharer = intent.getStringExtra(EXTRA_SHARER)?.trim().orEmpty()
        if (nid.isEmpty() || sharer.isEmpty()) {
            finish()
            return
        }
        viewerNid = nid
        webView = WebView(this)
        webView.setBackgroundColor(Color.BLACK)
        val settings = webView.settings
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.mediaPlaybackRequiresUserGesture = false
        settings.allowFileAccess = false
        settings.allowContentAccess = false
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
        settings.loadWithOverviewMode = false
        settings.useWideViewPort = true
        if (BuildConfig.DEBUG) {
            WebView.setWebContentsDebuggingEnabled(true)
        }
        webView.addJavascriptInterface(ViewerBridge(), "SnetAndroid")
        val assetLoader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()
        webView.webViewClient = object : WebViewClientCompat() {
            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? =
                assetLoader.shouldInterceptRequest(request.url)
        }
        setContentView(webView)
        val url = "https://appassets.androidplatform.net/assets/index.html?viewer=screen-share&nid=" +
            URLEncoder.encode(nid, "UTF-8") + "&sharer=" + URLEncoder.encode(sharer, "UTF-8")
        webView.loadUrl(url)
    }

    private fun leaveOnce() {
        if (!left.compareAndSet(false, true) || viewerNid.isEmpty()) return
        val target = viewerNid
        Thread({
            try {
                val conn = URL("http://127.0.0.1:8081/ctl/screen-share/leave").openConnection() as HttpURLConnection
                conn.requestMethod = "POST"
                conn.connectTimeout = 2500
                conn.readTimeout = 2500
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/json")
                conn.outputStream.use { it.write(JSONObject().put("nid", target).toString().toByteArray(Charsets.UTF_8)) }
                conn.responseCode
                conn.disconnect()
            } catch (_: Throwable) {
            }
        }, "snet-screen-viewer-leave").start()
    }

    override fun onDestroy() {
        leaveOnce()
        try {
            webView.evaluateJavascript("window.dispatchEvent(new Event('pagehide'))", null)
            webView.loadUrl("about:blank")
            webView.removeAllViews()
            webView.destroy()
        } catch (_: Throwable) {
        }
        super.onDestroy()
    }

    inner class ViewerBridge {
        @JavascriptInterface
        fun closeScreenShareViewer() {
            runOnUiThread { finish() }
        }

        @JavascriptInterface
        fun saveDiagnosticLog(text: String): String = ""

        @JavascriptInterface
        fun openExternal(url: String): Boolean = false
    }
}
