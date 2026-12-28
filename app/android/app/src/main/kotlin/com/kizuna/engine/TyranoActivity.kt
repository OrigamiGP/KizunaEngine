package com.kizuna.engine

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.pm.ActivityInfo
import android.content.res.AssetManager
import android.graphics.Color
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.JsPromptResult
import android.webkit.JsResult
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.EditText
import android.widget.Toast
import android.window.OnBackInvokedCallback
import android.window.OnBackInvokedDispatcher
import java.io.BufferedInputStream
import java.io.BufferedReader
import java.io.File
import java.io.IOException
import java.io.InputStreamReader
import java.io.OutputStream
import java.io.RandomAccessFile
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URLDecoder
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 原生全屏横屏 TyranoScript / HTML5 视觉小说运行宿主。
 *
 * - 内置本地多线程 127.0.0.1 HTTP 服务器，完整支持 HTTP 206 Range 流媒体（流畅循环播放 MP4）。
 * - 动态向 index.html 注入 /__kizuna_bridge.js，把 TyranoScript 的 file/web 存档统一落盘至
 *   <gameDir>/savedata/<key>.sav，与 PC 存档格式互通且卸载重装不丢档。
 */
class TyranoActivity : Activity() {
    companion object {
        const val EXTRA_GAME_DIR = "kizuna.tyrano.game_dir"
        const val EXTRA_GAME_TITLE = "kizuna.tyrano.game_title"
        private const val BRIDGE_SCRIPT_PATH = "/__kizuna_bridge.js"
        private const val KIZUNA_FONT_PATH = "/__kizuna_font.ttf"
        private const val KIZUNA_FONT_ASSET = "flutter_assets/assets/fonts/KizunaVN.ttf"
        private const val KIZUNA_FONT_STYLE = "<style>@font-face{font-family:'KizunaVN';src:url('/__kizuna_font.ttf') format('truetype');font-display:swap;}body,.tyrano_base,.message_inner,.message_inner *,.message_outer,.chara_name_area,.chara_name_area *,.glink_button,.glink_button *,.button_menu,.menu_item,.menu_item *,.log_body,.log_body *,.save_list_item_text,.save_list_item_text *{font-family:'KizunaVN',sans-serif !important;}</style>\n"
        private val BRIDGE_JS = """
(function() {
  function applyFontOverride() {
    try {
      if (window.TYRANO && TYRANO.kag && TYRANO.kag.config) {
        TYRANO.kag.config.userFace = "KizunaVN";
      }
      if (window.tyrano && tyrano.plugin && tyrano.plugin.kag && tyrano.plugin.kag.config) {
        tyrano.plugin.kag.config.userFace = "KizunaVN";
      }
    } catch (_) {}
  }
  function patchStorage() {
    applyFontOverride();
    if (!window.KizunaStorage) return;
    var jq = window.jQuery;
    if (!jq) return;
    jq.setStorageFile = function(key, val) {
      try {
        window.KizunaStorage.write(String(key), escape(JSON.stringify(val)));
      } catch (e) { console.error("KizunaStorage write error:", e); }
    };
    jq.getStorageFile = function(key) {
      try {
        var raw = window.KizunaStorage.read(String(key));
        if (raw === null || raw === undefined || raw === "" || raw === "null") return null;
        return unescape(raw);
      } catch (e) {
        console.error("KizunaStorage read error:", e);
        return null;
      }
    };
    jq.removeStorageFile = function(key) {
      try { window.KizunaStorage.remove(String(key)); } catch (e) {}
    };
    jq.setStorageWeb = function(key, val) {
      try {
        var enc = escape(JSON.stringify(val));
        window.KizunaStorage.write(String(key), enc);
        try { localStorage.setItem(key, enc); } catch (_) {}
      } catch (e) { console.error("KizunaStorage web write error:", e); }
    };
    jq.getStorageWeb = function(key) {
      try {
        var raw = window.KizunaStorage.read(String(key));
        if (raw !== null && raw !== undefined && raw !== "" && raw !== "null") {
          return unescape(raw);
        }
        var ls = localStorage.getItem(key);
        if (ls === null || ls === undefined || ls === "null") return null;
        return unescape(ls);
      } catch (e) { return null; }
    };
    jq.removeStorageWeb = function(key) {
      try { window.KizunaStorage.remove(String(key)); } catch (_) {}
      try { localStorage.removeItem(key); } catch (_) {}
    };
    jq.setStorageCompress = function(key, val) {
      jq.setStorageFile(key, val);
    };
    jq.getStorageCompress = function(key) {
      return jq.getStorageFile(key);
    };
    jq.removeStorageCompress = function(key) {
      jq.removeStorageFile(key);
    };
  }
  patchStorage();
  document.addEventListener("DOMContentLoaded", patchStorage);
  window.addEventListener("load", patchStorage);
})();
""".trimIndent()

        private val PAUSE_AUDIO_JS = """
(function() {
  try {
    if (window.Howler) {
      if (typeof Howler.mute === "function") Howler.mute(true);
      if (Howler.ctx && Howler.ctx.state === "running" && typeof Howler.ctx.suspend === "function") {
        Howler.ctx.suspend();
      }
    }
    var media = document.querySelectorAll("audio, video");
    for (var i = 0; i < media.length; i++) {
      try {
        if (!media[i].paused) {
          media[i].dataset.__kzWasPlaying = "1";
          media[i].pause();
        }
        media[i].muted = true;
      } catch (_) {}
    }
  } catch (_) {}
})();
""".trimIndent()

        private val RESUME_AUDIO_JS = """
(function() {
  try {
    if (window.Howler) {
      if (typeof Howler.mute === "function") Howler.mute(false);
      if (Howler.ctx && Howler.ctx.state === "suspended" && typeof Howler.ctx.resume === "function") {
        Howler.ctx.resume();
      }
    }
    var media = document.querySelectorAll("audio, video");
    for (var i = 0; i < media.length; i++) {
      try {
        media[i].muted = false;
        if (media[i].dataset.__kzWasPlaying === "1") {
          delete media[i].dataset.__kzWasPlaying;
          media[i].play();
        }
      } catch (_) {}
    }
  } catch (_) {}
})();
""".trimIndent()

        private val STOP_ALL_AUDIO_JS = """
(function() {
  try {
    if (window.Howler) {
      if (typeof Howler.mute === "function") Howler.mute(true);
      if (typeof Howler.stop === "function") Howler.stop();
      if (typeof Howler.unload === "function") Howler.unload();
      if (Howler.ctx && typeof Howler.ctx.close === "function") {
        Howler.ctx.close();
      }
    }
    var media = document.querySelectorAll("audio, video");
    for (var i = 0; i < media.length; i++) {
      try {
        media[i].muted = true;
        media[i].pause();
        media[i].removeAttribute("src");
        media[i].load();
      } catch (_) {}
    }
  } catch (_) {}
})();
""".trimIndent()
    }

    private var webView: WebView? = null
    private var server: LocalGameHttpServer? = null
    private var lastBackPressMs: Long = 0L
    private var tornDown: Boolean = false
    private var backCallback: Any? = null

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }

        val dirPath = intent.getStringExtra(EXTRA_GAME_DIR)
        if (dirPath.isNullOrBlank()) {
            Toast.makeText(this, "Missing game directory", Toast.LENGTH_SHORT).show()
            finish()
            return
        }
        val gameDir = File(dirPath)
        if (!gameDir.isDirectory || !File(gameDir, "index.html").isFile) {
            Toast.makeText(this, "index.html not found in $dirPath", Toast.LENGTH_LONG).show()
            finish()
            return
        }

        val saveDir = File(gameDir, "savedata").apply { mkdirs() }
        val http = LocalGameHttpServer(gameDir, assets)
        try {
            http.start()
        } catch (e: Exception) {
            Toast.makeText(this, "Failed to start local server: ${e.message}", Toast.LENGTH_LONG).show()
            finish()
            return
        }
        server = http

        val wv = WebView(this).apply {
            setBackgroundColor(Color.BLACK)
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.mediaPlaybackRequiresUserGesture = false
            settings.useWideViewPort = true
            settings.loadWithOverviewMode = true
            settings.allowFileAccess = true
            settings.cacheMode = WebSettings.LOAD_NO_CACHE
            settings.mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
            addJavascriptInterface(KizunaStorageBridge(saveDir), "KizunaStorage")
            webViewClient = object : WebViewClient() {
                override fun onRenderProcessGone(
                    view: WebView?,
                    detail: RenderProcessGoneDetail?,
                ): Boolean {
                    // Prevent app-level crash if Android reclaims WebView renderer; reload cleanly.
                    val port = server?.port ?: return true
                    view?.post { view.loadUrl("http://127.0.0.1:$port/index.html") }
                    return true
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onCloseWindow(window: WebView?) {
                    finish()
                }

                override fun onJsAlert(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean {
                    AlertDialog.Builder(this@TyranoActivity)
                        .setMessage(message ?: "")
                        .setPositiveButton(android.R.string.ok) { _, _ -> result?.confirm() }
                        .setOnCancelListener { result?.cancel() }
                        .show()
                    return true
                }

                override fun onJsConfirm(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean {
                    AlertDialog.Builder(this@TyranoActivity)
                        .setMessage(message ?: "")
                        .setPositiveButton(android.R.string.ok) { _, _ -> result?.confirm() }
                        .setNegativeButton(android.R.string.cancel) { _, _ -> result?.cancel() }
                        .setOnCancelListener { result?.cancel() }
                        .show()
                    return true
                }

                override fun onJsPrompt(
                    view: WebView?,
                    url: String?,
                    message: String?,
                    defaultValue: String?,
                    result: JsPromptResult?,
                ): Boolean {
                    val input = EditText(this@TyranoActivity).apply {
                        setText(defaultValue ?: "")
                    }
                    AlertDialog.Builder(this@TyranoActivity)
                        .setMessage(message ?: "")
                        .setView(input)
                        .setPositiveButton(android.R.string.ok) { _, _ ->
                            result?.confirm(input.text?.toString() ?: "")
                        }
                        .setNegativeButton(android.R.string.cancel) { _, _ -> result?.cancel() }
                        .setOnCancelListener { result?.cancel() }
                        .show()
                    return true
                }
            }
        }
        webView = wv
        setContentView(wv)
        enterImmersiveMode()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val cb = OnBackInvokedCallback { handleBackPress() }
            backCallback = cb
            onBackInvokedDispatcher.registerOnBackInvokedCallback(
                OnBackInvokedDispatcher.PRIORITY_DEFAULT,
                cb,
            )
        }
        wv.loadUrl("http://127.0.0.1:${http.port}/index.html")
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) {
            enterImmersiveMode()
        }
    }

    @Suppress("DEPRECATION")
    private fun enterImmersiveMode() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window.setDecorFitsSystemWindows(false)
            window.insetsController?.let { controller ->
                controller.hide(WindowInsets.Type.statusBars() or WindowInsets.Type.navigationBars())
                controller.systemBarsBehavior =
                    WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            }
        } else {
            window.decorView.systemUiVisibility = (
                View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                    or View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                    or View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                    or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                    or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                    or View.SYSTEM_UI_FLAG_FULLSCREEN
                )
        }
    }

    override fun onPause() {
        super.onPause()
        if (isFinishing) {
            teardownWebView()
            return
        }
        webView?.let { wv ->
            try {
                wv.evaluateJavascript(PAUSE_AUDIO_JS, null)
            } catch (_: Throwable) {
            }
            wv.onPause()
        }
    }

    override fun onResume() {
        super.onResume()
        if (!tornDown) {
            webView?.let { wv ->
                wv.onResume()
                try {
                    wv.evaluateJavascript(RESUME_AUDIO_JS, null)
                } catch (_: Throwable) {
                }
            }
        }
        enterImmersiveMode()
    }

    override fun onStop() {
        if (isFinishing) {
            teardownWebView()
        }
        super.onStop()
    }

    override fun finish() {
        teardownWebView()
        super.finish()
    }

    private fun handleBackPress() {
        val now = SystemClock.uptimeMillis()
        if (now - lastBackPressMs < 2000L) {
            finish()
            return
        }
        lastBackPressMs = now
        Toast.makeText(this, "再按一次返回退出游戏", Toast.LENGTH_SHORT).show()
    }

    @Deprecated("Back press handling for Activity")
    override fun onBackPressed() {
        handleBackPress()
    }

    private fun teardownWebView() {
        if (tornDown) return
        tornDown = true
        val wv = webView
        webView = null
        if (wv != null) {
            try {
                wv.evaluateJavascript(STOP_ALL_AUDIO_JS, null)
            } catch (_: Throwable) {
            }
            try {
                wv.onPause()
                wv.stopLoading()
                wv.loadUrl("about:blank")
                (wv.parent as? ViewGroup)?.removeView(wv)
                wv.removeAllViews()
                wv.destroy()
            } catch (_: Throwable) {
            }
        }
        server?.stop()
        server = null
    }

    override fun onDestroy() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            (backCallback as? OnBackInvokedCallback)?.let { cb ->
                try {
                    onBackInvokedDispatcher.unregisterOnBackInvokedCallback(cb)
                } catch (_: Throwable) {
                }
            }
            backCallback = null
        }
        teardownWebView()
        super.onDestroy()
    }

    private class KizunaStorageBridge(private val saveDir: File) {
        private fun fileForKey(key: String): File {
            val safe = key.replace(Regex("[^A-Za-z0-9._-]"), "_")
            val name = if (safe.endsWith(".sav")) safe else "$safe.sav"
            return File(saveDir, name)
        }

        @JavascriptInterface
        fun write(key: String, data: String) {
            synchronized(this) {
                if (!saveDir.exists()) saveDir.mkdirs()
                val target = fileForKey(key)
                val tmp = File(saveDir, "${target.name}.tmp")
                tmp.writeText(data, Charsets.UTF_8)
                if (!tmp.renameTo(target)) {
                    target.writeText(data, Charsets.UTF_8)
                    tmp.delete()
                }
            }
        }

        @JavascriptInterface
        fun read(key: String): String? {
            synchronized(this) {
                val target = fileForKey(key)
                if (!target.isFile) return null
                return target.readText(Charsets.UTF_8)
            }
        }

        @JavascriptInterface
        fun remove(key: String) {
            synchronized(this) {
                val target = fileForKey(key)
                if (target.exists()) target.delete()
            }
        }
    }

    private class LocalGameHttpServer(
        private val rootDir: File,
        private val assetManager: AssetManager,
    ) {
        private val canonicalRoot: String = rootDir.canonicalPath
        private val cachedFontBytes: ByteArray? by lazy {
            try {
                assetManager.open(KIZUNA_FONT_ASSET).use { it.readBytes() }
            } catch (_: Exception) {
                null
            }
        }
        private var socket: ServerSocket? = null
        private val pool: ExecutorService = Executors.newCachedThreadPool()
        @Volatile
        private var running = false
        var port: Int = 0
            private set

        fun start() {
            val srv = ServerSocket(0, 64, InetAddress.getByName("127.0.0.1"))
            socket = srv
            port = srv.localPort
            running = true
            Thread({
                while (running) {
                    val client = try {
                        srv.accept()
                    } catch (_: Exception) {
                        break
                    }
                    pool.execute {
                        // Chromium WebView routinely cancels in-flight HTTP 206 Range video
                        // requests when switching scenes, causing Broken pipe / Connection reset.
                        // Swallow socket I/O errors cleanly so worker threads never crash the app.
                        try {
                            handleClient(client)
                        } catch (_: Throwable) {
                        }
                    }
                }
            }, "kizuna-tyrano-http").start()
        }

        fun stop() {
            running = false
            try { socket?.close() } catch (_: Exception) {}
            socket = null
            pool.shutdownNow()
        }

        private fun handleClient(client: Socket) {
            client.use { sock ->
                sock.soTimeout = 15000
                val reader = BufferedReader(InputStreamReader(BufferedInputStream(sock.getInputStream()), Charsets.ISO_8859_1))
                val out = sock.getOutputStream()
                val reqLine = reader.readLine() ?: return
                val parts = reqLine.split(" ")
                if (parts.size < 2) return
                val method = parts[0].uppercase(Locale.ROOT)
                var rawPath = parts[1]
                val qIdx = rawPath.indexOf('?')
                if (qIdx >= 0) rawPath = rawPath.substring(0, qIdx)

                var rangeHeader: String? = null
                while (true) {
                    val line = reader.readLine() ?: break
                    if (line.isEmpty()) break
                    val colon = line.indexOf(':')
                    if (colon > 0) {
                        val name = line.substring(0, colon).trim().lowercase(Locale.ROOT)
                        if (name == "range") {
                            rangeHeader = line.substring(colon + 1).trim()
                        }
                    }
                }

                if (method != "GET" && method != "HEAD") {
                    sendSimple(out, 405, "Method Not Allowed", ByteArray(0), "text/plain")
                    return
                }

                if (rawPath == BRIDGE_SCRIPT_PATH) {
                    val bytes = BRIDGE_JS.toByteArray(Charsets.UTF_8)
                    sendSimple(out, 200, "OK", if (method == "HEAD") ByteArray(0) else bytes, "application/javascript; charset=utf-8", bytes.size)
                    return
                }

                if (rawPath == KIZUNA_FONT_PATH) {
                    val bytes = cachedFontBytes
                    if (bytes != null) {
                        sendSimple(out, 200, "OK", if (method == "HEAD") ByteArray(0) else bytes, "font/ttf", bytes.size)
                    } else {
                        sendSimple(out, 404, "Not Found", ByteArray(0), "text/plain")
                    }
                    return
                }

                val decoded = try {
                    URLDecoder.decode(rawPath, "UTF-8")
                } catch (_: Exception) {
                    rawPath
                }
                val rel = decoded.trimStart('/').ifEmpty { "index.html" }
                val file = File(rootDir, rel)
                val canonical = try {
                    file.canonicalPath
                } catch (_: Exception) {
                    sendSimple(out, 403, "Forbidden", ByteArray(0), "text/plain")
                    return
                }
                if (canonical != canonicalRoot && !canonical.startsWith(canonicalRoot + File.separator)) {
                    sendSimple(out, 403, "Forbidden", ByteArray(0), "text/plain")
                    return
                }
                if (!file.isFile) {
                    sendSimple(out, 404, "Not Found", ByteArray(0), "text/plain")
                    return
                }

                // Inject unified KizunaVN font style & KizunaStorage bridge right before </head> of index.html
                if (rel.equals("index.html", ignoreCase = true)) {
                    val html = file.readText(Charsets.UTF_8)
                    val tag = "$KIZUNA_FONT_STYLE<script src=\"$BRIDGE_SCRIPT_PATH\"></script>\n"
                    val injected = when {
                        html.contains("</head>", ignoreCase = true) -> {
                            val idx = html.indexOf("</head>", ignoreCase = true)
                            html.substring(0, idx) + tag + html.substring(idx)
                        }
                        else -> tag + html
                    }
                    val bytes = injected.toByteArray(Charsets.UTF_8)
                    sendSimple(out, 200, "OK", if (method == "HEAD") ByteArray(0) else bytes, "text/html; charset=utf-8", bytes.size)
                    return
                }

                val mime = mimeType(file.name)
                val total = file.length()
                if (rangeHeader != null && rangeHeader.startsWith("bytes=")) {
                    val spec = rangeHeader.removePrefix("bytes=").split(",")[0].trim()
                    val dash = spec.indexOf('-')
                    if (dash >= 0) {
                        val sStr = spec.substring(0, dash).trim()
                        val eStr = spec.substring(dash + 1).trim()
                        var start: Long
                        var end: Long
                        if (sStr.isEmpty()) {
                            val suffix = eStr.toLongOrNull() ?: 0L
                            start = (total - suffix).coerceAtLeast(0L)
                            end = total - 1L
                        } else {
                            start = sStr.toLongOrNull() ?: 0L
                            end = if (eStr.isEmpty()) total - 1L else (eStr.toLongOrNull() ?: (total - 1L))
                        }
                        if (start >= total || start > end) {
                            val hdr = "HTTP/1.1 416 Range Not Satisfiable\r\nContent-Range: bytes */$total\r\nConnection: close\r\n\r\n"
                            out.write(hdr.toByteArray(Charsets.ISO_8859_1))
                            out.flush()
                            return
                        }
                        if (end >= total) end = total - 1L
                        val len = end - start + 1L
                        val hdr = buildString {
                            append("HTTP/1.1 206 Partial Content\r\n")
                            append("Content-Type: ").append(mime).append("\r\n")
                            append("Accept-Ranges: bytes\r\n")
                            append("Content-Range: bytes ").append(start).append('-').append(end).append('/').append(total).append("\r\n")
                            append("Content-Length: ").append(len).append("\r\n")
                            append("Cache-Control: no-store\r\n")
                            append("Connection: close\r\n\r\n")
                        }
                        out.write(hdr.toByteArray(Charsets.ISO_8859_1))
                        if (method != "HEAD") {
                            streamFile(file, start, len, out)
                        }
                        out.flush()
                        return
                    }
                }

                val hdr = buildString {
                    append("HTTP/1.1 200 OK\r\n")
                    append("Content-Type: ").append(mime).append("\r\n")
                    append("Accept-Ranges: bytes\r\n")
                    append("Content-Length: ").append(total).append("\r\n")
                    append("Cache-Control: no-store\r\n")
                    append("Connection: close\r\n\r\n")
                }
                out.write(hdr.toByteArray(Charsets.ISO_8859_1))
                if (method != "HEAD") {
                    streamFile(file, 0L, total, out)
                }
                out.flush()
            }
        }

        private fun sendSimple(
            out: OutputStream,
            code: Int,
            reason: String,
            body: ByteArray,
            mime: String,
            lengthOverride: Int = body.size,
        ) {
            try {
                val hdr = buildString {
                    append("HTTP/1.1 ").append(code).append(' ').append(reason).append("\r\n")
                    append("Content-Type: ").append(mime).append("\r\n")
                    append("Content-Length: ").append(lengthOverride).append("\r\n")
                    append("Cache-Control: no-store\r\n")
                    append("Connection: close\r\n\r\n")
                }
                out.write(hdr.toByteArray(Charsets.ISO_8859_1))
                if (body.isNotEmpty()) out.write(body)
                out.flush()
            } catch (_: IOException) {
            }
        }

        private fun streamFile(file: File, offset: Long, length: Long, out: OutputStream) {
            try {
                RandomAccessFile(file, "r").use { raf ->
                    raf.seek(offset)
                    val buf = ByteArray(65536)
                    var remaining = length
                    while (remaining > 0L) {
                        val toRead = if (remaining > buf.size) buf.size else remaining.toInt()
                        val n = raf.read(buf, 0, toRead)
                        if (n <= 0) break
                        out.write(buf, 0, n)
                        remaining -= n
                    }
                }
            } catch (_: IOException) {
                // Client closed connection mid-stream (normal for HTML5 <video> seeking/switching).
            }
        }

        private fun mimeType(name: String): String {
            return when (name.substringAfterLast('.', "").lowercase(Locale.ROOT)) {
                "html", "htm" -> "text/html; charset=utf-8"
                "js", "mjs" -> "application/javascript; charset=utf-8"
                "css" -> "text/css; charset=utf-8"
                "json" -> "application/json; charset=utf-8"
                "ks", "tjs", "txt", "csv" -> "text/plain; charset=utf-8"
                "png" -> "image/png"
                "jpg", "jpeg" -> "image/jpeg"
                "gif" -> "image/gif"
                "webp" -> "image/webp"
                "svg" -> "image/svg+xml"
                "mp4", "m4v" -> "video/mp4"
                "webm" -> "video/webm"
                "ogv" -> "video/ogg"
                "mp3" -> "audio/mpeg"
                "ogg", "oga" -> "audio/ogg"
                "m4a" -> "audio/mp4"
                "wav" -> "audio/wav"
                "ttf" -> "font/ttf"
                "otf" -> "font/otf"
                "woff" -> "font/woff"
                "woff2" -> "font/woff2"
                else -> "application/octet-stream"
            }
        }
    }
}
