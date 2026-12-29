package com.kizuna.engine

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.res.AssetManager
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.util.Log
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.webkit.ConsoleMessage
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
 * 原生全屏横屏 ViNOS (HTML5 / PixiJS / KAG3) 视觉小说运行宿主。
 *
 * - 内置本地多线程 127.0.0.1 HTTP 服务器，完整支持 HTTP 206 Range 流媒体（流畅循环播放 MP4 动画）
 *   以及 .png -> .webp 透明回退与 Socket 异常隔离。
 * - 动态注入 KizunaVN.ttf（霞鹜文楷 Lite Medium）全站覆盖（含 CSS 与 PixiJS Canvas 文字），
 *   并把 Vinos.storage (localStorage) 与 localforage (存档缩略图) 统一落盘至 <gameDir>/savedata/，
 *   确保跨启动随机端口与卸载重装均不丢档。
 * - 追踪全部游离 new Audio()、Vinos.containers 音频与 DOM 音视频，确保切后台与退出回库 0 秒残留。
 */
class VinosActivity : Activity() {
    companion object {
        private const val TAG = "KizunaVinos"
        const val EXTRA_GAME_DIR = "kizuna.vinos.game_dir"
        const val EXTRA_GAME_TITLE = "kizuna.vinos.game_title"

        private const val PRELOAD_SCRIPT_PATH = "/__kizuna_preload.js"
        private const val BRIDGE_SCRIPT_PATH = "/__kizuna_bridge.js"
        private const val KIZUNA_FONT_PATH = "/__kizuna_font.ttf"
        private const val KIZUNA_FONT_ASSET = "flutter_assets/assets/fonts/KizunaVN.ttf"

        private const val KIZUNA_FONT_STYLE =
            "<style>" +
                "@font-face{font-family:'KizunaVN';src:url('/__kizuna_font.ttf') format('truetype');font-display:swap;}" +
                "@font-face{font-family:'LXGWWenKaiScreen';src:url('/__kizuna_font.ttf') format('truetype');font-display:swap;}" +
                "@font-face{font-family:'ume_minchoregular';src:url('/__kizuna_font.ttf') format('truetype');font-display:swap;}" +
                "@font-face{font-family:'Noto Sans';src:url('/__kizuna_font.ttf') format('truetype');font-display:swap;}" +
                "@font-face{font-family:'Noto Serif CJK JP';src:url('/__kizuna_font.ttf') format('truetype');font-display:swap;}" +
                "html,body{margin:0;padding:0;width:100%;height:100%;background:#000 !important;overflow:hidden;user-select:none;-webkit-user-select:none;}" +
                ".webview .wv-dialog-text,.webview .wv-dialog-name{line-height:1.26;}" +
                "body,.webview,.webview *,.wv-dialog,.wv-dialog *,.wv-name,.wv-name *,.wv-message,.wv-message *,.history,.history *,.gallery,.gallery *,.popup,.popup *,#slidemenu,#slidemenu *,.modal,.modal *{font-family:'KizunaVN',sans-serif !important;}" +
                "</style>\n"

        // Runs in <head> BEFORE any ViNOS script executes.
        private val PRELOAD_JS = """
(function() {
  var tracked = [];
  window.__kzTrackedAudios = tracked;
  var OrigAudio = window.Audio;
  if (typeof OrigAudio === "function") {
    function TrackedAudio(src) {
      var a = (src !== undefined) ? new OrigAudio(src) : new OrigAudio();
      try { tracked.push(a); } catch (_) {}
      return a;
    }
    TrackedAudio.prototype = OrigAudio.prototype;
    window.Audio = TrackedAudio;
  }

  var origCreateElement = document.createElement.bind(document);
  document.createElement = function(tagName, options) {
    var el = (options !== undefined) ? origCreateElement(tagName, options) : origCreateElement(tagName);
    try {
      var tag = String(tagName || "").toLowerCase();
      if (tag === "video") {
        el.playsInline = true;
        el.setAttribute("playsinline", "");
        el.setAttribute("webkit-playsinline", "");
      } else if (tag === "audio") {
        tracked.push(el);
      }
    } catch (_) {}
    return el;
  };

  window.VinosEventHandler = {
    onReady: function() {
      try { if (window.KizunaVinos) window.KizunaVinos.onReady(); } catch (_) {}
    },
    onExit: function() {
      try { if (window.KizunaVinos) window.KizunaVinos.exit(); } catch (_) {}
    },
    onRequestFullScreen: function(_fs) {},
    onURL: function(url) {
      try { if (window.KizunaVinos && url) window.KizunaVinos.openUrl(String(url)); } catch (_) {}
    },
    onError: function(msg, code, type, name) {
      try {
        var detail = (typeof msg === "object" && msg !== null) ? JSON.stringify(msg) : String(msg);
        console.error("[VinosError]", detail, code, type, name);
      } catch (_) {}
    },
    onSaved: function() {},
    onLoaded: function() {},
    onSelectUI: function() {},
    onOpenUI: function() {},
    onCloseUI: function() {},
    onAutoPlay: function() {},
    onLog: function() {},
    onCall: function() {},
    onReturn: function() {},
    onTrace: function() {},
    onEval: function() {}
  };

  try {
    if (document.fonts && typeof document.fonts.load === "function") {
      document.fonts.load("26px KizunaVN");
    }
  } catch (_) {}
})();
""".trimIndent()

        // Runs right after vinos-viewer.min.js & vinos-event-handler-windows.js, before vinosview.html inline script.
        private val BRIDGE_JS = """
(function() {
  function applyPixiFonts() {
    try {
      if (!window.Vinos) return;
      if (Vinos.defaultFontStyle) Vinos.defaultFontStyle.fontFamily = "KizunaVN";
      if (Vinos.defaultPixiFontStyle) Vinos.defaultPixiFontStyle.fontFamily = "KizunaVN";
      if (Vinos.product) {
        if (Vinos.product.selectTitleStyle) Vinos.product.selectTitleStyle.fontFamily = "KizunaVN";
        if (Vinos.product.selectOptionStyle) Vinos.product.selectOptionStyle.fontFamily = "KizunaVN";
      }
    } catch (_) {}
  }

  // 1. Disk-backed Vinos.storage (replaces origin-scoped localStorage)
  var diskStorage = {
    getItem: function(key) {
      try {
        if (!window.KizunaStorage) return window.localStorage.getItem(key);
        var raw = window.KizunaStorage.read(String(key));
        if (raw === null || raw === undefined) return null;
        return String(raw);
      } catch (e) {
        console.error("KizunaStorage.getItem error:", e);
        return null;
      }
    },
    setItem: function(key, val) {
      try {
        if (window.KizunaStorage) {
          window.KizunaStorage.write(String(key), String(val));
        }
      } catch (e) {
        console.error("KizunaStorage.setItem error:", e);
      }
    },
    removeItem: function(key) {
      try {
        if (window.KizunaStorage) {
          window.KizunaStorage.remove(String(key));
        }
      } catch (e) {
        console.error("KizunaStorage.removeItem error:", e);
      }
    }
  };

  // 2. Disk-backed localforage (isolated under lf_ prefix so thumbnail records never collide with save slots)
  if (window.localforage) {
    window.localforage.config = function() { return true; };
    window.localforage.getItem = function(key, cb) {
      var val = null;
      try {
        if (window.KizunaStorage) {
          var raw = window.KizunaStorage.read("lf_" + String(key));
          if (raw !== null && raw !== undefined && raw !== "") {
            val = JSON.parse(String(raw));
          }
        }
      } catch (e) {
        console.error("localforage.getItem error:", e);
      }
      if (typeof cb === "function") {
        setTimeout(function() { cb(null, val); }, 0);
        return;
      }
      return Promise.resolve(val);
    };
    window.localforage.setItem = function(key, val, cb) {
      try {
        if (window.KizunaStorage) {
          window.KizunaStorage.write("lf_" + String(key), JSON.stringify(val));
        }
      } catch (e) {
        console.error("localforage.setItem error:", e);
      }
      if (typeof cb === "function") {
        setTimeout(function() { cb(null, val); }, 0);
        return;
      }
      return Promise.resolve(val);
    };
    window.localforage.removeItem = function(key, cb) {
      try {
        if (window.KizunaStorage) {
          window.KizunaStorage.remove("lf_" + String(key));
        }
      } catch (e) {
        console.error("localforage.removeItem error:", e);
      }
      if (typeof cb === "function") {
        setTimeout(function() { cb(null); }, 0);
        return;
      }
      return Promise.resolve();
    };
  }

  function installDialogAutoFit() {
    var rafPending = false;
    function fitDialog() {
      rafPending = false;
      try {
        var textEl = document.querySelector("#dialog .wv-dialog-text");
        var dialogEl = document.getElementById("dialog");
        if (!textEl || !dialogEl) return;
        // Reset previous per-block shrink before measuring
        textEl.style.fontSize = "";
        textEl.style.lineHeight = "";
        var textRect = textEl.getBoundingClientRect();
        if (textRect.height <= 0 || textRect.width <= 0) return;

        // Compute the top of the bottom quickmenu buttons (excluding full-height left menu wedge)
        var maxBottom = dialogEl.getBoundingClientRect().bottom;
        var menuItems = document.querySelectorAll("#quickmenu .wv-menu-item");
        for (var i = 0; i < menuItems.length; i++) {
          var r = menuItems[i].getBoundingClientRect();
          if (r.height > 0 && r.top > textRect.top && r.top < maxBottom) {
            maxBottom = r.top;
          }
        }
        var avail = maxBottom - textRect.top - 2;
        if (avail <= 20) return;

        var msgEl = textEl.querySelector(".wv-message") || textEl;
        var needed = msgEl.getBoundingClientRect().bottom - textRect.top;
        if (needed > avail) {
          var ratio = avail / needed;
          if (ratio < 0.72) ratio = 0.72;
          textEl.style.fontSize = (ratio * 100).toFixed(1) + "%";
          textEl.style.lineHeight = "1.20";
        }
      } catch (_) {}
    }
    function scheduleFit() {
      if (rafPending) return;
      rafPending = true;
      window.requestAnimationFrame(fitDialog);
    }
    function attach() {
      var target = document.querySelector("#dialog .wv-dialog-text");
      if (!target || target.__kzFitAttached) return;
      target.__kzFitAttached = true;
      var obs = new MutationObserver(scheduleFit);
      obs.observe(target, { childList: true, subtree: true, characterData: true });
      window.addEventListener("resize", scheduleFit);
      scheduleFit();
    }
    document.addEventListener("DOMContentLoaded", attach);
    window.addEventListener("load", attach);
    attach();
  }

  // 3. Patch Vinos storage, high-DPI font clamp, base URL rewriting (http://./ -> origin/), and PixiJS font override
  if (window.Vinos) {
    Vinos.storage = diskStorage;
    // Remove desktop DEFAULT_MIN_FONTSIZE=14 floor so font scales 1:1 with vRatio on high-DPI phones (dpr >= 3).
    if (typeof Vinos.DEFAULT_MIN_FONTSIZE === "number" && Vinos.DEFAULT_MIN_FONTSIZE > 8) {
      Vinos.DEFAULT_MIN_FONTSIZE = 8;
    }
    applyPixiFonts();
    var origInit = Vinos.init;
    if (typeof origInit === "function") {
      Vinos.init = function(baseUrl, startScene, containerId, opts, onReadyCb) {
        var fixedUrl = String(baseUrl || "");
        fixedUrl = fixedUrl.replace(/^(?:https?|zip|local):\/\/\.\//i, window.location.origin + "/");
        var wrappedReady = function() {
          applyPixiFonts();
          if (typeof Vinos.resize === "function") Vinos.resize();
          installDialogAutoFit();
          if (typeof onReadyCb === "function") {
            return onReadyCb.apply(this, arguments);
          }
        };
        return origInit.call(this, fixedUrl, startScene, containerId, opts, wrappedReady);
      };
    }
  }
})();
""".trimIndent()

        private val PAUSE_AUDIO_JS = """
(function() {
  try {
    var list = [];
    if (Array.isArray(window.__kzTrackedAudios)) {
      for (var i = 0; i < window.__kzTrackedAudios.length; i++) list.push(window.__kzTrackedAudios[i]);
    }
    if (window.Vinos && Array.isArray(Vinos.containers)) {
      for (var c = 0; c < Vinos.containers.length; c++) {
        var au = Vinos.containers[c] && Vinos.containers[c].audio;
        if (Array.isArray(au)) {
          for (var j = 0; j < au.length; j++) list.push(au[j]);
        } else if (au) {
          list.push(au);
        }
      }
    }
    var domMedia = document.querySelectorAll("audio, video");
    for (var k = 0; k < domMedia.length; k++) list.push(domMedia[k]);

    var seen = [];
    for (var m = 0; m < list.length; m++) {
      var el = list[m];
      if (!el || seen.indexOf(el) >= 0) continue;
      seen.push(el);
      try {
        if (!el.paused) {
          el.__kzWasPlaying = true;
          el.pause();
        }
        el.muted = true;
      } catch (_) {}
    }
  } catch (_) {}
})();
""".trimIndent()

        private val RESUME_AUDIO_JS = """
(function() {
  try {
    var list = [];
    if (Array.isArray(window.__kzTrackedAudios)) {
      for (var i = 0; i < window.__kzTrackedAudios.length; i++) list.push(window.__kzTrackedAudios[i]);
    }
    if (window.Vinos && Array.isArray(Vinos.containers)) {
      for (var c = 0; c < Vinos.containers.length; c++) {
        var au = Vinos.containers[c] && Vinos.containers[c].audio;
        if (Array.isArray(au)) {
          for (var j = 0; j < au.length; j++) list.push(au[j]);
        } else if (au) {
          list.push(au);
        }
      }
    }
    var domMedia = document.querySelectorAll("audio, video");
    for (var k = 0; k < domMedia.length; k++) list.push(domMedia[k]);

    var seen = [];
    for (var m = 0; m < list.length; m++) {
      var el = list[m];
      if (!el || seen.indexOf(el) >= 0) continue;
      seen.push(el);
      try {
        el.muted = false;
        if (el.__kzWasPlaying) {
          el.__kzWasPlaying = false;
          var p = el.play();
          if (p && typeof p.catch === "function") p.catch(function() {});
        }
      } catch (_) {}
    }
  } catch (_) {}
})();
""".trimIndent()

        private val STOP_ALL_AUDIO_JS = """
(function() {
  try {
    if (window.Vinos && typeof Vinos.animationFrameId === "number") {
      try { window.cancelAnimationFrame(Vinos.animationFrameId); } catch (_) {}
      Vinos.isPause = true;
    }
    var list = [];
    if (Array.isArray(window.__kzTrackedAudios)) {
      for (var i = 0; i < window.__kzTrackedAudios.length; i++) list.push(window.__kzTrackedAudios[i]);
    }
    if (window.Vinos && Array.isArray(Vinos.containers)) {
      for (var c = 0; c < Vinos.containers.length; c++) {
        var au = Vinos.containers[c] && Vinos.containers[c].audio;
        if (Array.isArray(au)) {
          for (var j = 0; j < au.length; j++) list.push(au[j]);
        } else if (au) {
          list.push(au);
        }
      }
    }
    var domMedia = document.querySelectorAll("audio, video");
    for (var k = 0; k < domMedia.length; k++) list.push(domMedia[k]);

    for (var m = 0; m < list.length; m++) {
      var el = list[m];
      if (!el) continue;
      try {
        el.__kzWasPlaying = false;
        el.muted = true;
        el.pause();
        if (typeof el.removeAttribute === "function") el.removeAttribute("src");
        el.src = "";
        if (typeof el.load === "function") el.load();
      } catch (_) {}
    }
  } catch (_) {}
})();
""".trimIndent()
    }

    private var webView: WebView? = null
    private var server: LocalVinosHttpServer? = null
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
        if (!gameDir.isDirectory || !File(gameDir, "vinosview.html").isFile) {
            Toast.makeText(this, "vinosview.html not found in $dirPath", Toast.LENGTH_LONG).show()
            finish()
            return
        }

        val saveDir = File(gameDir, "savedata").apply { mkdirs() }
        val http = LocalVinosHttpServer(gameDir, assets)
        try {
            http.start()
        } catch (e: Exception) {
            Toast.makeText(this, "Failed to start local server: ${e.message}", Toast.LENGTH_LONG).show()
            finish()
            return
        }
        server = http

        val startUrl = "http://127.0.0.1:${http.port}/vinosview.html?v=1_3_15&scheme=http&from=Z2FtZS8="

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
            addJavascriptInterface(KizunaVinosBridge(this@VinosActivity), "KizunaVinos")
            webViewClient = object : WebViewClient() {
                override fun onRenderProcessGone(
                    view: WebView?,
                    detail: RenderProcessGoneDetail?,
                ): Boolean {
                    val port = server?.port ?: return true
                    view?.post {
                        view.loadUrl("http://127.0.0.1:$port/vinosview.html?v=1_3_15&scheme=http&from=Z2FtZS8=")
                    }
                    return true
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onCloseWindow(window: WebView?) {
                    finish()
                }

                override fun onConsoleMessage(consoleMessage: ConsoleMessage?): Boolean {
                    if (consoleMessage != null) {
                        val lvl = consoleMessage.messageLevel()
                        if (lvl == ConsoleMessage.MessageLevel.ERROR || lvl == ConsoleMessage.MessageLevel.WARNING) {
                            Log.w(TAG, "[JS:${lvl}] ${consoleMessage.message()} (${consoleMessage.sourceId()}:${consoleMessage.lineNumber()})")
                        }
                    }
                    return true
                }

                override fun onJsAlert(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean {
                    AlertDialog.Builder(this@VinosActivity)
                        .setMessage(message ?: "")
                        .setPositiveButton(android.R.string.ok) { _, _ -> result?.confirm() }
                        .setOnCancelListener { result?.cancel() }
                        .show()
                    return true
                }

                override fun onJsConfirm(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean {
                    AlertDialog.Builder(this@VinosActivity)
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
                    val input = EditText(this@VinosActivity).apply {
                        setText(defaultValue ?: "")
                    }
                    AlertDialog.Builder(this@VinosActivity)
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
        wv.loadUrl(startUrl)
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

    private class KizunaVinosBridge(private val activity: VinosActivity) {
        @JavascriptInterface
        fun onReady() {
            Log.i(TAG, "ViNOS engine ready")
        }

        @JavascriptInterface
        fun exit() {
            activity.runOnUiThread {
                activity.finish()
            }
        }

        @JavascriptInterface
        fun openUrl(url: String) {
            if (!url.startsWith("http://") && !url.startsWith("https://")) return
            activity.runOnUiThread {
                try {
                    activity.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                } catch (_: Throwable) {
                }
            }
        }
    }

    private class KizunaStorageBridge(private val saveDir: File) {
        private fun fileForKey(key: String): File {
            val safe = key.replace(Regex("[^A-Za-z0-9._-]"), "_")
            val name = if (safe.endsWith(".json")) safe else "$safe.json"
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

    private class LocalVinosHttpServer(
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
                        try {
                            handleClient(client)
                        } catch (_: Throwable) {
                        }
                    }
                }
            }, "kizuna-vinos-http").start()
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

                if (rawPath == PRELOAD_SCRIPT_PATH) {
                    val bytes = PRELOAD_JS.toByteArray(Charsets.UTF_8)
                    sendSimple(out, 200, "OK", if (method == "HEAD") ByteArray(0) else bytes, "application/javascript; charset=utf-8", bytes.size)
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
                val rel = decoded.trimStart('/').ifEmpty { "vinosview.html" }
                var file = File(rootDir, rel)
                // Transparent .png -> .webp and .ogv -> .mp4 fallback for slimmed WebP/MP4 assets.
                if (!file.isFile) {
                    val lower = rel.lowercase(Locale.ROOT)
                    if (lower.endsWith(".png")) {
                        val alt = File(rootDir, rel.substring(0, rel.length - 4) + ".webp")
                        if (alt.isFile) file = alt
                    } else if (lower.endsWith(".ogv")) {
                        val alt = File(rootDir, rel.substring(0, rel.length - 4) + ".mp4")
                        if (alt.isFile) file = alt
                    }
                }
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

                if (rel.equals("vinosview.html", ignoreCase = true)) {
                    var html = file.readText(Charsets.UTF_8)
                    val headInject = "$KIZUNA_FONT_STYLE<script src=\"$PRELOAD_SCRIPT_PATH\"></script>\n"
                    val headIdx = html.indexOf("</head>", ignoreCase = true)
                    html = if (headIdx >= 0) {
                        html.substring(0, headIdx) + headInject + html.substring(headIdx)
                    } else {
                        headInject + html
                    }
                    val bridgeTag = "\n    <script src=\"$BRIDGE_SCRIPT_PATH\"></script>"
                    val evIdx = html.indexOf("vinos-event-handler-windows.js", ignoreCase = true)
                    if (evIdx >= 0) {
                        val closeIdx = html.indexOf("</script>", evIdx, ignoreCase = true)
                        if (closeIdx >= 0) {
                            val pos = closeIdx + "</script>".length
                            html = html.substring(0, pos) + bridgeTag + html.substring(pos)
                        } else {
                            html += bridgeTag
                        }
                    } else {
                        val bodyIdx = html.lastIndexOf("</body>", ignoreCase = true)
                        html = if (bodyIdx >= 0) {
                            html.substring(0, bodyIdx) + bridgeTag + "\n" + html.substring(bodyIdx)
                        } else {
                            html + bridgeTag
                        }
                    }
                    val bytes = html.toByteArray(Charsets.UTF_8)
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
                "ks", "tjs", "txt", "csv", "vinos" -> "text/plain; charset=utf-8"
                "png" -> "image/png"
                "jpg", "jpeg" -> "image/jpeg"
                "gif" -> "image/gif"
                "webp" -> "image/webp"
                "svg" -> "image/svg+xml"
                "ico" -> "image/x-icon"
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
                "eot" -> "application/vnd.ms-fontobject"
                else -> "application/octet-stream"
            }
        }
    }
}
