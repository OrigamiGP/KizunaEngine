package com.kizuna.engine

import android.animation.Animator
import android.animation.AnimatorListenerAdapter
import android.animation.ValueAnimator
import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.pm.ActivityInfo
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.SurfaceTexture
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.Process
import android.os.SystemClock
import android.util.Log
import android.util.TypedValue
import android.view.Gravity
import android.view.MotionEvent
import android.view.Surface
import android.view.TextureView
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.view.animation.AccelerateDecelerateInterpolator
import android.view.animation.AnticipateOvershootInterpolator
import android.view.animation.OvershootInterpolator
import android.widget.FrameLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.window.OnBackInvokedCallback
import android.window.OnBackInvokedDispatcher
import org.json.JSONObject
import org.yuris.kernel.DialogPresenter
import org.yuris.kernel.NativeHost
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.atomic.AtomicInteger
import kotlin.math.abs
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/**
 * 原生 YU-RIS（NotFaceGUI/yuris-kernel libyu_host_android.so）运行宿主。
 *
 * 运行在独立进程 :yuris，支持：
 * - 自动提取并锁定内嵌纯简体 KizunaVN.ttf，原生兼容 uif_config.json / sjis_ext.bin / .sd 存档；
 * - 优先 wgpu 零拷贝上屏（TextureView + Surface），GPU 不可用时自动无缝回退 soft CPU 渲染；
 * - 完整直触控、双指滚动、虚拟光标切换、右侧悬浮控制条（收起 / 触控↔鼠标 / CTRL / ESC / 退出）；
 * - 切后台立即调用 nativeSuspend() 静音闸门，退出时于 onStop/onDestroy 回收独立进程保证音频 0 残留。
 */
class YurisHostActivity : Activity(), TextureView.SurfaceTextureListener {
    companion object {
        private const val TAG = "YurisHost"
        const val EXTRA_GAME_DIR = "kizuna.yuris.game_dir"
        const val EXTRA_GAME_TITLE = "kizuna.yuris.game_title"

        private const val BUNDLED_FONT_ASSET = "DroidSansFallback.ttf"
        private const val CACHED_FONT_NAME = "KizunaVN.ttf"

        private const val TICK_FINISHED = 1
        private const val TICK_HOST_SHUTDOWN = 4

        private const val EV_DOWN = 1
        private const val EV_UP = 0
        private const val EV_WHEEL_U = 3
        private const val EV_WHEEL_D = 4
        private const val EV_CTRL_DOWN = 10
        private const val EV_CTRL_UP = 11
        private const val EV_ESC_DOWN = 12
        private const val EV_ESC_UP = 13

        private const val PANEL_WIDTH_DP = 54
        private const val PANEL_HEIGHT_DP = 264
        private const val PANEL_TOP_DP = 16
        private const val PANEL_RIGHT_DP = 20
        private const val PANEL_INTRO_HIDE_MS = 4500L
        private const val EDGE_HINT_AUTO_HIDE_MS = 6000L
        private const val PANEL_EDGE_SWIPE_DP = 8f
    }

    private lateinit var textureView: TextureView
    private lateinit var dialogPresenter: DialogPresenter
    private lateinit var uiHandler: Handler
    private var bootOverlay: FrameLayout? = null
    private var bootLabel: TextView? = null
    private var overlayView: OverlayView? = null
    private var controlPanel: ControlPanel? = null

    @Volatile private var running = false
    @Volatile private var sessionReady = false
    @Volatile private var pumping = false
    @Volatile private var gameFinished = false
    @Volatile private var tickFailed = false
    @Volatile private var gpuBackendChosen = false
    @Volatile private var zeroCopyPresent = false
    @Volatile private var needsAttach = false
    @Volatile private var nativeSurface: Surface? = null
    @Volatile private var statusLine = ""

    private var renderThread: Thread? = null

    private val pendingInputs = ConcurrentLinkedQueue<Int>()
    private val pendingCount = AtomicInteger(0)

    @Volatile private var pointerX = 0
    @Volatile private var pointerY = 0
    @Volatile private var pointerDirty = false
    @Volatile private var clearCursorAfterRelease = false
    private var cursorClearPending = false

    @Volatile private var presentLeft = 0
    @Volatile private var presentTop = 0
    @Volatile private var presentWidth = 0
    @Volatile private var presentHeight = 0

    @Volatile private var mouseMode = false
    private var pressedSent = false
    private var downX = 0f
    private var downY = 0f
    private var virtualX = -1f
    private var virtualY = -1f
    private var dragging = false
    private var dragLastX = 0f
    private var dragLastY = 0f
    private var scrolling = false
    private var wheelAccum = 0f
    private var ctrlHeld = false
    private var suppressTouch = false
    private var touchSlopPx = 16

    private var panelOpen = false
    private var panelHideDelayMs = 0L
    private var edgeHintVisible = false
    private var edgeHintSlide = 1f
    private var edgeHintAnimator: ValueAnimator? = null
    private var edgeHintAnimGen = 0
    private var initialPanelShown = false
    private var platformBackCallback: Any? = null

    private val presentPaint = Paint(Paint.FILTER_BITMAP_FLAG)

    private val panelAutoHide = Runnable {
        if (panelOpen) collapsePanel()
    }
    private val edgeHintAutoHide = Runnable {
        if (!panelOpen) hideEdgeHint()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }

        uiHandler = Handler(Looper.getMainLooper())
        dialogPresenter = DialogPresenter(this)
        touchSlopPx = (16f * resources.displayMetrics.density).roundToInt()

        textureView = TextureView(this).apply {
            surfaceTextureListener = this@YurisHostActivity
            addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ ->
                updateSystemGestureExclusion()
            }
            setOnTouchListener { _, event -> handleSurfaceTouch(event) }
        }

        val container = ShellContainer(this)
        container.addView(
            textureView,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )

        val ov = OverlayView(this).apply {
            isClickable = false
            isFocusable = false
        }
        overlayView = ov
        container.addView(
            ov,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )

        val panel = ControlPanel(this)
        controlPanel = panel
        val panelParams = FrameLayout.LayoutParams(
            dp(PANEL_WIDTH_DP),
            dp(PANEL_HEIGHT_DP),
            Gravity.TOP or Gravity.END,
        ).apply {
            setMargins(0, dp(PANEL_TOP_DP), dp(PANEL_RIGHT_DP), 0)
        }
        panel.visibility = View.GONE
        panel.translationX = panelHiddenTranslationX()
        container.addView(panel, panelParams)

        val overlay = FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            isClickable = true
            isFocusable = true
        }
        val spinner = ProgressBar(this).apply { isIndeterminate = true }
        overlay.addView(
            spinner,
            FrameLayout.LayoutParams(dp(48), dp(48), Gravity.CENTER).apply {
                bottomMargin = dp(32)
            },
        )
        val label = TextView(this).apply {
            text = "正在启动游戏…"
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            gravity = Gravity.CENTER
        }
        overlay.addView(
            label,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.CENTER,
            ).apply {
                topMargin = dp(56)
            },
        )
        bootOverlay = overlay
        bootLabel = label
        container.addView(
            overlay,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )

        setContentView(container)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val cb = OnBackInvokedCallback { handleBackGesture() }
            platformBackCallback = cb
            onBackInvokedDispatcher.registerOnBackInvokedCallback(
                OnBackInvokedDispatcher.PRIORITY_DEFAULT,
                cb,
            )
        }
        startBootProgressPolling()
        textureView.post { enterImmersiveMode() }
    }

    override fun onSurfaceTextureAvailable(surfaceTexture: SurfaceTexture, width: Int, height: Int) {
        nativeSurface = Surface(surfaceTexture)
        Log.i(TAG, "surface available ${width}x${height}")
        if (mouseMode && virtualX < 0f && width > 0 && height > 0) {
            virtualX = width / 2f
            virtualY = height / 2f
            pointerX = virtualX.toInt()
            pointerY = virtualY.toInt()
            pointerDirty = true
            overlayView?.invalidate()
        }
        if (sessionReady && renderThread?.isAlive == true) {
            needsAttach = true
            pumping = true
        } else {
            startRenderLoop()
        }
    }

    override fun onSurfaceTextureSizeChanged(surfaceTexture: SurfaceTexture, width: Int, height: Int) {
        NativeHost.nativeResizeSurface(max(1, width), max(1, height))
        updateSystemGestureExclusion()
    }

    override fun onSurfaceTextureDestroyed(surfaceTexture: SurfaceTexture): Boolean {
        pumping = false
        zeroCopyPresent = false
        nativeSurface?.release()
        nativeSurface = null
        return true
    }

    override fun onSurfaceTextureUpdated(surfaceTexture: SurfaceTexture) = Unit

    override fun onPause() {
        super.onPause()
        if (ctrlHeld) setCtrlHeld(false)
        if (panelOpen) collapsePanel()
        try {
            NativeHost.nativeSuspend()
        } catch (_: Throwable) {
        }
        pumping = false
    }

    override fun onResume() {
        super.onResume()
        enterImmersiveMode()
        try {
            NativeHost.nativeResume()
        } catch (_: Throwable) {
        }
        if (sessionReady && renderThread?.isAlive == true) {
            pumping = true
        } else if (::textureView.isInitialized && textureView.isAvailable) {
            startRenderLoop()
        }
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus && window.decorView.isAttachedToWindow) {
            enterImmersiveMode()
        }
    }

    @Suppress("DEPRECATION")
    override fun onBackPressed() {
        handleBackGesture()
    }

    override fun onStop() {
        super.onStop()
        if (isFinishing) {
            teardownAndKillProcess()
        }
    }

    override fun onDestroy() {
        dialogPresenter.dismissAll()
        hideBootLoading()
        uiHandler.removeCallbacks(panelAutoHide)
        uiHandler.removeCallbacks(edgeHintAutoHide)
        edgeHintAnimator?.cancel()
        edgeHintAnimator = null
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            (platformBackCallback as? OnBackInvokedCallback)?.let { cb ->
                try {
                    onBackInvokedDispatcher.unregisterOnBackInvokedCallback(cb)
                } catch (_: Throwable) {
                }
            }
            platformBackCallback = null
        }
        stopRenderLoop()
        try {
            NativeHost.nativeSuspend()
            NativeHost.nativeShutdown()
        } catch (_: Throwable) {
        }
        super.onDestroy()
        Process.killProcess(Process.myPid())
    }

    private fun teardownAndKillProcess() {
        running = false
        pumping = false
        try {
            NativeHost.nativeSuspend()
            NativeHost.nativeShutdown()
        } catch (_: Throwable) {
        }
        Process.killProcess(Process.myPid())
    }

    private fun handleBackGesture() {
        when {
            panelOpen -> collapsePanel()
            edgeHintVisible -> openPanel()
            else -> showEdgeHint(EDGE_HINT_AUTO_HIDE_MS)
        }
    }

    private fun confirmExitToLibrary() {
        collapsePanel()
        if (isFinishing || isDestroyed) return
        AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
            .setTitle("返回游戏库")
            .setMessage("确认退出当前游戏并返回游戏库吗？未保存的进度将会丢失。")
            .setPositiveButton("退出") { _, _ ->
                finish()
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun startRenderLoop() {
        if (running) return
        running = true
        pumping = true
        renderThread = Thread({ renderLoop() }, "yu-render").also { it.start() }
    }

    private fun stopRenderLoop() {
        running = false
        val thread = renderThread
        renderThread = null
        if (thread != null) {
            Thread({
                try {
                    thread.join(2000)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                }
            }, "yu-render-reaper").apply { isDaemon = true }.start()
        }
    }

    private fun resolveFontPath(): String {
        val cached = File(cacheDir, CACHED_FONT_NAME)
        if (cached.isFile && cached.length() > 0L) {
            return cached.absolutePath
        }
        return try {
            assets.open(BUNDLED_FONT_ASSET).use { input ->
                val tmp = File(cacheDir, "$CACHED_FONT_NAME.tmp")
                FileOutputStream(tmp).use { output ->
                    input.copyTo(output, 65536)
                }
                if (cached.exists()) cached.delete()
                if (!tmp.renameTo(cached)) {
                    tmp.copyTo(cached, overwrite = true)
                    tmp.delete()
                }
            }
            cached.absolutePath
        } catch (e: Exception) {
            Log.e(TAG, "Failed to extract bundled font $BUNDLED_FONT_ASSET", e)
            ""
        }
    }

    private fun buildConfigJson(gameDir: File, fontPath: String, backend: String): String {
        val saveDir = File(gameDir, "save")
        if (!saveDir.exists()) {
            saveDir.mkdirs()
        }
        return JSONObject().apply {
            put("data_root", gameDir.absolutePath)
            put("save_root", saveDir.absolutePath)
            put("entry", "SYSTEM_START")
            put("backend", backend)
            put("gpu_backend", "auto")
            put("movie_backend", "auto")
            put("compat_mode", "auto")
            put("cache_dir", cacheDir.absolutePath)
            put("audio", true)
            put("fps", 60)
            put("bilinear_scale", true)
            put("png_backend", "libpng")
            put("font_lock", true)
            put("font_fallback", true)
            if (fontPath.isNotEmpty()) {
                put("font_file", fontPath)
            }
        }.toString()
    }

    private fun isEmulator(): Boolean {
        val fp = Build.FINGERPRINT.orEmpty()
        val hw = Build.HARDWARE.orEmpty()
        val prod = Build.PRODUCT.orEmpty()
        return fp.contains("generic") ||
            fp.contains("emulator") ||
            hw.contains("ranchu") ||
            hw.contains("goldfish") ||
            prod.contains("sdk") ||
            prod.contains("emulator")
    }

    private fun renderLoop() {
        if (!sessionReady) {
            NativeHost.nativeInitAndroidContext(applicationContext)
            Log.i(TAG, "yuris-kernel so: ${NativeHost.nativeVersion()}")

            val rawDir = intent?.getStringExtra(EXTRA_GAME_DIR)?.trim().orEmpty()
            if (rawDir.isEmpty()) {
                statusLine = "ERR: 未提供游戏目录"
                hideBootLoading()
                drawError()
                return
            }
            val gameDir = File(rawDir)
            val fontPath = resolveFontPath()

            val preferredBackend = if (isEmulator()) "soft" else "wgpu"
            var init = NativeHost.nativeInitJson(buildConfigJson(gameDir, fontPath, preferredBackend))
            Log.i(TAG, "init($preferredBackend): $init")

            if (init.startsWith("ERR") && preferredBackend == "wgpu") {
                Log.w(TAG, "wgpu init failed, falling back to soft backend: $init")
                try {
                    NativeHost.nativeShutdown()
                } catch (_: Throwable) {
                }
                init = NativeHost.nativeInitJson(buildConfigJson(gameDir, fontPath, "soft"))
                Log.i(TAG, "init(soft fallback): $init")
            }

            if (init.startsWith("ERR")) {
                hideBootLoading()
                statusLine = init
                val dialogs = NativeHost.nativePendingDialogs()
                if (dialogs.isNotEmpty()) {
                    dialogPresenter.publish(dialogs)
                    dialogPresenter.setAllDismissedListener { runOnUiThread { finish() } }
                } else {
                    drawError()
                }
                return
            }

            if (init.contains("backend=wgpu")) {
                gpuBackendChosen = true
                val surf = nativeSurface
                if (surf != null && surf.isValid) {
                    val attached = NativeHost.nativeAttachSurface(surf)
                    zeroCopyPresent = (attached == 0)
                    NativeHost.nativeResizeSurface(
                        max(1, textureView.width),
                        max(1, textureView.height),
                    )
                    Log.i(TAG, "zero-copy present=${zeroCopyPresent}")
                }
            }
            sessionReady = true
        }

        var pixels = IntArray(0)
        var frameW = 0
        var frameH = 0
        var bitmap: Bitmap? = null
        var releasedByHost = false
        var lastDialogJson = ""
        var dialogPending = false
        var bootHidden = false

        val frameNanos = 1_000_000_000L / 60L
        var nextFrameNanos = System.nanoTime()

        while (running) {
            if (!pumping) {
                if (!running) break
                if (NativeHost.nativeTakeShutdownRequest() == TICK_HOST_SHUTDOWN) {
                    releasedByHost = true
                    break
                }
                SystemClock.sleep(30)
                continue
            }

            if (needsAttach && gpuBackendChosen) {
                needsAttach = false
                val surf = nativeSurface
                if (surf != null && surf.isValid) {
                    val attached = NativeHost.nativeAttachSurface(surf)
                    zeroCopyPresent = (attached == 0)
                    NativeHost.nativeResizeSurface(
                        max(1, textureView.width),
                        max(1, textureView.height),
                    )
                    Log.i(TAG, "zero-copy re-attach=${zeroCopyPresent}")
                }
            }

            if (frameW > 0 && frameH > 0 && !dialogPending) {
                injectPendingInputs(frameW, frameH)
            }

            val tickResult = NativeHost.nativeTick()
            if (tickResult == TICK_HOST_SHUTDOWN) {
                dialogPresenter.dismissAll()
                releasedByHost = true
                break
            }
            if (tickResult == TICK_FINISHED) {
                Log.i(TAG, "game finished cleanly")
                dialogPresenter.dismissAll()
                gameFinished = true
                break
            }
            if (tickResult != 0) {
                statusLine = NativeHost.nativeStatus()
                Log.e(TAG, "tick failed: $statusLine")
                tickFailed = true
                break
            }

            val dialogJson = NativeHost.nativePendingDialogs()
            if (dialogJson != lastDialogJson) {
                lastDialogJson = dialogJson
                val pending = dialogJson.isNotEmpty()
                if (pending && !dialogPending) {
                    pendingInputs.clear()
                    pendingCount.set(0)
                    pointerDirty = false
                }
                dialogPending = pending
                dialogPresenter.publish(dialogJson)
            }
            if (dialogPending) {
                pendingInputs.clear()
                pendingCount.set(0)
                pointerDirty = false
                clearCursorAfterRelease = false
                cursorClearPending = false
            }

            val size = NativeHost.nativeFrameSize()
            if (size.size >= 2 && (size[0] != frameW || size[1] != frameH)) {
                frameW = size[0]
                frameH = size[1]
                pixels = IntArray(0)
                bitmap = null
            }

            if (!bootHidden && frameW > 0 && frameH > 0) {
                bootHidden = true
                hideBootLoading()
            }

            if (!zeroCopyPresent) {
                if (frameW > 0 && frameH > 0 &&
                    (bitmap == null || bitmap.width != frameW || bitmap.height != frameH)
                ) {
                    pixels = IntArray(frameW * frameH)
                    bitmap = Bitmap.createBitmap(frameW, frameH, Bitmap.Config.ARGB_8888)
                }
                val bmp = bitmap
                if (bmp != null && pixels.isNotEmpty()) {
                    NativeHost.nativeCopyFrame(pixels)
                    bmp.setPixels(pixels, 0, frameW, 0, 0, frameW, frameH)
                    present(bmp)
                }
            } else {
                if (bitmap != null || pixels.isNotEmpty()) {
                    pixels = IntArray(0)
                    bitmap = null
                }
                updatePresentRect(textureView.width, textureView.height, frameW, frameH)
            }

            nextFrameNanos += frameNanos
            val remaining = nextFrameNanos - System.nanoTime()
            if (remaining > 0L) {
                sleepUntil(nextFrameNanos)
            } else if (-remaining > frameNanos) {
                nextFrameNanos = System.nanoTime()
            }
        }

        val failureDialogsJson = if (tickFailed) NativeHost.nativePendingDialogs() else ""
        if (!releasedByHost) {
            try {
                NativeHost.nativeShutdown()
            } catch (_: Throwable) {
            }
        }
        sessionReady = false

        if (tickFailed) {
            hideBootLoading()
            if (failureDialogsJson.isNotEmpty()) {
                dialogPresenter.publish(failureDialogsJson)
                dialogPresenter.setAllDismissedListener { runOnUiThread { finish() } }
            } else {
                drawError()
            }
        } else if (gameFinished) {
            runOnUiThread { finish() }
        }
    }

    private fun startBootProgressPolling() {
        val poll = object : Runnable {
            override fun run() {
                if (bootOverlay == null) return
                try {
                    val json = NativeHost.nativeBootProgress()
                    if (!json.isNullOrEmpty()) {
                        val obj = JSONObject(json)
                        val detail = obj.optString("detail", "")
                        if (!obj.optBoolean("active", false)) {
                            bootLabel?.text = "正在准备画面…"
                        } else if (detail.isNotEmpty()) {
                            bootLabel?.text = detail
                        }
                    }
                } catch (_: Throwable) {
                }
                uiHandler.postDelayed(this, 150L)
            }
        }
        uiHandler.post(poll)
    }

    private fun hideBootLoading() {
        if (Looper.myLooper() != Looper.getMainLooper()) {
            runOnUiThread { hideBootLoading() }
            return
        }
        bootOverlay?.visibility = View.GONE
        bootOverlay = null
        bootLabel = null
        if (sessionReady && !initialPanelShown && !isFinishing && !isDestroyed) {
            initialPanelShown = true
            uiHandler.postDelayed({
                if (running && !panelOpen && !isFinishing && !isDestroyed) {
                    openPanel(PANEL_INTRO_HIDE_MS)
                }
            }, 350L)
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

    private fun updateSystemGestureExclusion() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) return
        val w = textureView.width
        val h = textureView.height
        if (w <= 0 || h <= 0) return
        val left = w - max(1, dpf(PANEL_RIGHT_DP + 16f).roundToInt())
        val top = dpf(PANEL_TOP_DP + 4f).roundToInt()
        val bottom = dpf(PANEL_TOP_DP + 84f).roundToInt()
        val rects = listOf(Rect(left, top, w, bottom))
        textureView.systemGestureExclusionRects = rects
        (textureView.parent as? View)?.systemGestureExclusionRects = rects
    }

    private fun handleSurfaceTouch(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                suppressTouch = false
                if (panelOpen) {
                    collapsePanel()
                    suppressTouch = true
                    return true
                }
                if (ctrlHeld) {
                    setCtrlHeld(false)
                    suppressTouch = true
                    return true
                }
                scrolling = false
                dragging = false
                pressedSent = false
                wheelAccum = 0f
                downX = event.x
                downY = event.y
                dragLastX = downX
                dragLastY = downY
                if (!mouseMode) {
                    pointerX = event.x.toInt()
                    pointerY = event.y.toInt()
                    pointerDirty = true
                }
                return true
            }
            MotionEvent.ACTION_POINTER_DOWN -> {
                scrolling = true
                if (!mouseMode && pressedSent) {
                    enqueueInput(EV_UP)
                    pressedSent = false
                }
                dragging = false
                wheelAccum = 0f
                dragLastY = averageY(event)
                return true
            }
            MotionEvent.ACTION_MOVE -> {
                if (suppressTouch) return true
                if (scrolling || event.pointerCount >= 2) {
                    scrolling = true
                    val y = averageY(event)
                    wheelAccum += dragLastY - y
                    dragLastY = y
                    val notch = 24f * resources.displayMetrics.density
                    while (wheelAccum >= notch) {
                        enqueueInput(EV_WHEEL_U)
                        wheelAccum -= notch
                    }
                    while (wheelAccum <= -notch) {
                        enqueueInput(EV_WHEEL_D)
                        wheelAccum += notch
                    }
                    return true
                }
                if (mouseMode) {
                    val dx = event.x - dragLastX
                    val dy = event.y - dragLastY
                    if (!dragging && (abs(dx) > 2f || abs(dy) > 2f)) {
                        dragging = true
                    }
                    if (dragging) {
                        moveVirtualCursor(dx, dy)
                    }
                } else {
                    pointerX = event.x.toInt()
                    pointerY = event.y.toInt()
                    pointerDirty = true
                    if (!dragging && hypot((pointerX - downX).toDouble(), (pointerY - downY).toDouble()) > touchSlopPx) {
                        dragging = true
                    }
                    if (dragging && !pressedSent) {
                        enqueueInput(EV_DOWN)
                        pressedSent = true
                    }
                }
                dragLastX = event.x
                dragLastY = event.y
                return true
            }
            MotionEvent.ACTION_UP -> {
                if (suppressTouch) {
                    suppressTouch = false
                    return true
                }
                if (scrolling) {
                    scrolling = false
                    return true
                }
                if (mouseMode) {
                    if (!dragging) {
                        pointerX = virtualX.toInt()
                        pointerY = virtualY.toInt()
                        pointerDirty = true
                        enqueueInput(EV_DOWN)
                        enqueueInput(EV_UP)
                    }
                } else {
                    if (dragging && pressedSent) {
                        enqueueInput(EV_UP)
                    } else if (!dragging) {
                        pointerX = event.x.toInt()
                        pointerY = event.y.toInt()
                        pointerDirty = true
                        enqueueInput(EV_DOWN)
                        enqueueInput(EV_UP)
                    }
                    clearCursorAfterRelease = true
                }
                dragging = false
                pressedSent = false
                return true
            }
            MotionEvent.ACTION_CANCEL -> {
                suppressTouch = false
                scrolling = false
                dragging = false
                if (!mouseMode) {
                    if (pressedSent) enqueueInput(EV_UP)
                    pressedSent = false
                    clearCursorAfterRelease = true
                }
                return true
            }
            else -> return true
        }
    }

    private fun injectPendingInputs(frameW: Int, frameH: Int) {
        val pLeft = presentLeft
        val pTop = presentTop
        val pWidth = max(1, presentWidth)
        val pHeight = max(1, presentHeight)
        val moved = pointerDirty
        if (moved) pointerDirty = false
        val anyInput = moved || !pendingInputs.isEmpty()

        if (cursorClearPending && !mouseMode) {
            cursorClearPending = false
            if (!anyInput) {
                NativeHost.nativeSetCursor(-1, -1)
            }
        }
        if (anyInput) {
            val relX = pointerX - pLeft
            val relY = pointerY - pTop
            val vx = (relX * frameW / pWidth).coerceIn(0, frameW - 1)
            val vy = (relY * frameH / pHeight).coerceIn(0, frameH - 1)
            NativeHost.nativeSetCursor(vx, vy)
        }
        while (true) {
            val kind = pendingInputs.poll() ?: break
            pendingCount.decrementAndGet()
            when (kind) {
                EV_DOWN -> NativeHost.nativeSetInput("MOUSE_L", true)
                EV_UP -> NativeHost.nativeSetInput("MOUSE_L", false)
                EV_WHEEL_U -> {
                    NativeHost.nativeSetInput("MOUSE_U", true)
                    NativeHost.nativeSetInput("MOUSE_U", false)
                }
                EV_WHEEL_D -> {
                    NativeHost.nativeSetInput("MOUSE_D", true)
                    NativeHost.nativeSetInput("MOUSE_D", false)
                }
                EV_CTRL_DOWN -> NativeHost.nativeSetInput("KEY_CTRL", true)
                EV_CTRL_UP -> NativeHost.nativeSetInput("KEY_CTRL", false)
                EV_ESC_DOWN -> NativeHost.nativeSetInput("KEY_ESC", true)
                EV_ESC_UP -> NativeHost.nativeSetInput("KEY_ESC", false)
            }
        }
        if (clearCursorAfterRelease && !mouseMode) {
            clearCursorAfterRelease = false
            cursorClearPending = true
        }
    }

    private fun updatePresentRect(windowW: Int, windowH: Int, viewportW: Int, viewportH: Int) {
        if (windowW <= 0 || windowH <= 0 || viewportW <= 0 || viewportH <= 0) return
        val scale = min(windowW.toFloat() / viewportW, windowH.toFloat() / viewportH)
        val dw = (viewportW * scale).roundToInt()
        val dh = (viewportH * scale).roundToInt()
        presentLeft = (windowW - dw) / 2
        presentTop = (windowH - dh) / 2
        presentWidth = dw
        presentHeight = dh
    }

    private fun present(bitmap: Bitmap) {
        val canvas = try {
            textureView.lockCanvas()
        } catch (_: Exception) {
            return
        } ?: return
        try {
            updatePresentRect(canvas.width, canvas.height, bitmap.width, bitmap.height)
            canvas.drawColor(Color.BLACK)
            canvas.drawBitmap(
                bitmap,
                null,
                Rect(presentLeft, presentTop, presentLeft + presentWidth, presentTop + presentHeight),
                presentPaint,
            )
        } finally {
            textureView.unlockCanvasAndPost(canvas)
        }
    }

    private fun drawError() {
        val canvas = try {
            textureView.lockCanvas()
        } catch (_: Exception) {
            return
        } ?: return
        try {
            canvas.drawColor(Color.BLACK)
            val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = Color.WHITE
                textSize = dpf(16f)
                textAlign = Paint.Align.CENTER
            }
            val msg = statusLine.ifEmpty { "YU-RIS 启动失败" }
            canvas.drawText(msg, canvas.width / 2f, canvas.height / 2f, paint)
        } finally {
            textureView.unlockCanvasAndPost(canvas)
        }
    }

    private fun averageY(event: MotionEvent): Float {
        var sum = 0f
        val n = max(1, event.pointerCount)
        for (i in 0 until event.pointerCount) sum += event.getY(i)
        return sum / n
    }

    private fun enqueueInput(kind: Int) {
        if (pendingCount.incrementAndGet() > 512) {
            if (pendingInputs.poll() != null) {
                pendingCount.decrementAndGet()
            }
        }
        pendingInputs.add(kind)
    }

    private fun toggleMouseMode() {
        mouseMode = !mouseMode
        if (mouseMode) {
            if (virtualX < 0f) {
                virtualX = textureView.width / 2f
                virtualY = textureView.height / 2f
            }
            pointerX = virtualX.toInt()
            pointerY = virtualY.toInt()
            pointerDirty = true
        } else {
            clearCursorAfterRelease = true
        }
        overlayView?.invalidate()
        controlPanel?.invalidate()
    }

    private fun moveVirtualCursor(dx: Float, dy: Float) {
        val w = max(1, textureView.width).toFloat()
        val h = max(1, textureView.height).toFloat()
        virtualX = (virtualX + dx).coerceIn(0f, w - 1f)
        virtualY = (virtualY + dy).coerceIn(0f, h - 1f)
        pointerX = virtualX.toInt()
        pointerY = virtualY.toInt()
        pointerDirty = true
        overlayView?.invalidate()
    }

    private fun setCtrlHeld(held: Boolean) {
        if (ctrlHeld == held) return
        ctrlHeld = held
        enqueueInput(if (held) EV_CTRL_DOWN else EV_CTRL_UP)
        controlPanel?.invalidate()
    }

    private fun pulseEsc() {
        enqueueInput(EV_ESC_DOWN)
        enqueueInput(EV_ESC_UP)
    }

    private fun panelHiddenTranslationX(): Float = dpf(PANEL_WIDTH_DP + PANEL_RIGHT_DP + 8f)

    private fun showEdgeHint(hideDelayMs: Long) {
        uiHandler.removeCallbacks(edgeHintAutoHide)
        edgeHintVisible = true
        animateEdgeHint(0f)
        if (hideDelayMs > 0L) {
            uiHandler.postDelayed(edgeHintAutoHide, hideDelayMs)
        }
    }

    private fun hideEdgeHint() {
        uiHandler.removeCallbacks(edgeHintAutoHide)
        if (!edgeHintVisible) {
            edgeHintSlide = 1f
            return
        }
        animateEdgeHint(1f)
    }

    private fun animateEdgeHint(target: Float) {
        val gen = ++edgeHintAnimGen
        edgeHintAnimator?.cancel()
        val ov = overlayView
        if (ov == null) {
            edgeHintSlide = target
            edgeHintVisible = target < 0.5f
            return
        }
        edgeHintAnimator = ValueAnimator.ofFloat(edgeHintSlide, target).apply {
            duration = 240L
            interpolator = AccelerateDecelerateInterpolator()
            addUpdateListener { anim ->
                edgeHintSlide = anim.animatedValue as Float
                ov.invalidate()
            }
            addListener(object : AnimatorListenerAdapter() {
                override fun onAnimationEnd(animation: Animator) {
                    if (gen != edgeHintAnimGen) return
                    if (target > 0.5f) {
                        edgeHintVisible = false
                        edgeHintSlide = 1f
                    } else {
                        edgeHintSlide = 0f
                    }
                    ov.invalidate()
                }
            })
            start()
        }
    }

    private fun openPanel(autoHideMs: Long = 0L) {
        val panel = controlPanel ?: return
        if (panelOpen) return
        showEdgeHint(0L)
        panelHideDelayMs = autoHideMs
        panelOpen = true
        uiHandler.removeCallbacks(panelAutoHide)
        panel.animate().cancel()
        panel.visibility = View.VISIBLE
        panel.translationY = 0f
        panel.translationX = panelHiddenTranslationX()
        panel.alpha = 0.7f
        panel.scaleX = 0.94f
        panel.scaleY = 0.94f
        panel.animate()
            .translationX(0f)
            .alpha(1f)
            .scaleX(1f)
            .scaleY(1f)
            .setDuration(420L)
            .setInterpolator(OvershootInterpolator(1.6f))
            .start()
        panel.invalidate()
        overlayView?.invalidate()
        if (autoHideMs > 0L) {
            resetPanelAutoHide(autoHideMs)
        }
    }

    private fun collapsePanel() {
        val panel = controlPanel ?: return
        if (!panelOpen) return
        panelOpen = false
        uiHandler.removeCallbacks(panelAutoHide)
        panel.animate().cancel()
        panel.animate()
            .translationX(panelHiddenTranslationX())
            .alpha(0f)
            .scaleX(0.96f)
            .scaleY(0.96f)
            .setDuration(360L)
            .setInterpolator(AnticipateOvershootInterpolator(1.0f))
            .withEndAction {
                if (!panelOpen) {
                    panel.visibility = View.GONE
                    showEdgeHint(EDGE_HINT_AUTO_HIDE_MS)
                }
            }
            .start()
        panel.invalidate()
        overlayView?.invalidate()
    }

    private fun resetPanelAutoHide(holdMs: Long = panelHideDelayMs) {
        uiHandler.removeCallbacks(panelAutoHide)
        if (panelOpen && holdMs > 0L) {
            uiHandler.postDelayed(panelAutoHide, holdMs)
        }
    }

    private fun sleepUntil(deadlineNanos: Long) {
        while (true) {
            val remaining = deadlineNanos - System.nanoTime()
            if (remaining <= 0L) return
            val millis = remaining / 1_000_000L
            val nanos = (remaining % 1_000_000L).toInt()
            try {
                if (millis > 0L || nanos > 0) Thread.sleep(millis, nanos)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return
            }
        }
    }

    private fun dpf(value: Float): Float = value * resources.displayMetrics.density
    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).roundToInt()

    private inner class ShellContainer(context: Context) : FrameLayout(context) {
        private var edgeDownX = 0f
        private var edgeDownY = 0f
        private var trackingEdge = false

        private fun inPanelEdgeZone(x: Float, y: Float): Boolean {
            val left = width - dpf(PANEL_RIGHT_DP + 16f)
            val top = dpf(PANEL_TOP_DP + 4f)
            val bottom = dpf(PANEL_TOP_DP + 84f)
            return x >= left && y >= top && y <= bottom
        }

        override fun onInterceptTouchEvent(event: MotionEvent): Boolean {
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    trackingEdge = !panelOpen && inPanelEdgeZone(event.x, event.y)
                    edgeDownX = event.x
                    edgeDownY = event.y
                }
                MotionEvent.ACTION_MOVE -> {
                    if (trackingEdge) {
                        val dx = event.x - edgeDownX
                        val dy = event.y - edgeDownY
                        if (dx < -dpf(PANEL_EDGE_SWIPE_DP) && abs(dx) > abs(dy) * 0.75f) {
                            trackingEdge = false
                            if (!edgeHintVisible) {
                                showEdgeHint(EDGE_HINT_AUTO_HIDE_MS)
                            } else {
                                openPanel()
                            }
                            return true
                        }
                        if (hypot(dx.toDouble(), dy.toDouble()) > touchSlopPx) {
                            trackingEdge = false
                        }
                    }
                }
                MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> trackingEdge = false
            }
            return false
        }
    }

    private inner class OverlayView(context: Context) : View(context) {
        private val fill = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
            color = Color.WHITE
        }
        private val edge = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeWidth = dpf(1.5f)
            color = 0xCC000000.toInt()
        }
        private val hint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
            color = 0x66FFFFFF
        }
        private val arrow = Path()

        init {
            setWillNotDraw(false)
        }

        override fun onDraw(canvas: Canvas) {
            if (edgeHintVisible) {
                val w = dpf(4.5f)
                val h = dpf(48f)
                val slide = edgeHintSlide * dpf(PANEL_RIGHT_DP + 16f)
                val x = width - dpf(7f) - w + slide
                val y = dpf(PANEL_TOP_DP + 20f)
                canvas.drawRoundRect(x, y, x + w, y + h, w / 2f, w / 2f, hint)
            }
            if (!mouseMode || virtualX < 0f) return
            val x = virtualX
            val y = virtualY
            arrow.reset()
            arrow.moveTo(x, y)
            arrow.lineTo(x, y + dpf(20f))
            arrow.lineTo(x + dpf(5.5f), y + dpf(15f))
            arrow.lineTo(x + dpf(9f), y + dpf(21.5f))
            arrow.lineTo(x + dpf(12.5f), y + dpf(19.5f))
            arrow.lineTo(x + dpf(9f), y + dpf(13f))
            arrow.lineTo(x + dpf(15f), y + dpf(13f))
            arrow.close()
            canvas.drawPath(arrow, fill)
            canvas.drawPath(arrow, edge)
        }
    }

    private inner class ControlPanel(context: Context) : View(context) {
        private val buttons = 5
        private val btnCollapse = 0
        private val btnMode = 1
        private val btnCtrl = 2
        private val btnEsc = 3
        private val btnExit = 4

        private val panelPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
            color = 0x66141A22
        }
        private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeWidth = dpf(1f)
            color = 0x26FFFFFF
        }
        private val activePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
        }
        private val textPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = 0xCCFFFFFF.toInt()
            textAlign = Paint.Align.CENTER
            textSize = dpf(10.5f)
        }
        private val panelRect = RectF()
        private val rowRect = RectF()
        private var pressedIndex = -1
        private var downX = 0f
        private var downY = 0f
        private var swipeCollapse = false

        init {
            isClickable = true
            isFocusable = false
        }

        private fun pad() = dpf(6f)
        private fun gap() = dpf(5f)
        private fun buttonHeight(h: Float) = (h - pad() * 2f - gap() * (buttons - 1)) / buttons

        private fun hitIndex(x: Float, y: Float): Int {
            if (width <= 0 || height <= 0) return -1
            if (x < pad() || x > width - pad()) return -1
            val bh = buttonHeight(height.toFloat())
            for (i in 0 until buttons) {
                val top = pad() + i * (bh + gap())
                if (y in top..(top + bh)) return i
            }
            return -1
        }

        override fun onDraw(canvas: Canvas) {
            if (width <= 0 || height <= 0) return
            panelRect.set(0f, 0f, width.toFloat(), height.toFloat())
            canvas.drawRoundRect(panelRect, dpf(14f), dpf(14f), panelPaint)
            canvas.drawRoundRect(panelRect, dpf(14f), dpf(14f), strokePaint)
            val bh = buttonHeight(height.toFloat())
            for (i in 0 until buttons) {
                val top = pad() + i * (bh + gap())
                rowRect.set(pad(), top, width - pad(), top + bh)
                val active = (i == btnCtrl && ctrlHeld) || (i == btnMode && mouseMode)
                val pressed = (i == pressedIndex)
                if (active || pressed) {
                    activePaint.color = if (active) 0x386BD5FF else 0x24FFFFFF
                    canvas.drawRoundRect(rowRect, dpf(10f), dpf(10f), activePaint)
                }
                val label = when (i) {
                    btnCollapse -> "收起"
                    btnMode -> if (mouseMode) "鼠标" else "触控"
                    btnCtrl -> "快进"
                    btnEsc -> "菜单"
                    btnExit -> "退出"
                    else -> ""
                }
                textPaint.color = when {
                    i == btnExit -> 0xFFFF8A80.toInt()
                    active -> 0xF2EAF8FF.toInt()
                    else -> 0xCCFFFFFF.toInt()
                }
                val fm = textPaint.fontMetrics
                val baseline = rowRect.centerY() - (fm.ascent + fm.descent) / 2f
                canvas.drawText(label, rowRect.centerX(), baseline, textPaint)
            }
        }

        override fun onTouchEvent(event: MotionEvent): Boolean {
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.x
                    downY = event.y
                    swipeCollapse = false
                    pressedIndex = hitIndex(downX, downY)
                    resetPanelAutoHide()
                    invalidate()
                    return true
                }
                MotionEvent.ACTION_MOVE -> {
                    val dx = event.x - downX
                    val dy = event.y - downY
                    if (dx > dpf(18f) && dx > abs(dy) * 1.2f) {
                        swipeCollapse = true
                        pressedIndex = -1
                        invalidate()
                        return true
                    }
                    if (pressedIndex >= 0 && hypot(dx.toDouble(), dy.toDouble()) > touchSlopPx) {
                        pressedIndex = -1
                        invalidate()
                    }
                    return true
                }
                MotionEvent.ACTION_UP -> {
                    val idx = pressedIndex
                    pressedIndex = -1
                    invalidate()
                    if (swipeCollapse) {
                        swipeCollapse = false
                        collapsePanel()
                        return true
                    }
                    if (idx >= 0 && hitIndex(event.x, event.y) == idx) {
                        when (idx) {
                            btnCollapse -> collapsePanel()
                            btnMode -> {
                                toggleMouseMode()
                                resetPanelAutoHide()
                            }
                            btnCtrl -> {
                                setCtrlHeld(!ctrlHeld)
                                resetPanelAutoHide()
                            }
                            btnEsc -> {
                                pulseEsc()
                                resetPanelAutoHide()
                            }
                            btnExit -> confirmExitToLibrary()
                        }
                    }
                    return true
                }
                MotionEvent.ACTION_CANCEL -> {
                    pressedIndex = -1
                    swipeCollapse = false
                    invalidate()
                    return true
                }
            }
            return true
        }
    }
}
