package com.kizuna.engine

import android.content.pm.ActivityInfo
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Process
import android.util.Log
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.VideoView
import org.libsdl.app.SDLActivity
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction
import java.nio.charset.StandardCharsets
import java.util.concurrent.CountDownLatch

/**
 * 原生 NScripter / ONScripter（OnscripterYuri libonsyuri.so + SDL2）运行宿主。
 *
 * 运行在独立进程 :onsyuri，支持：
 * - 自动探测脚本编码（UTF-8 / GBK）并优先使用作品 default.ttf，缺失时自动注入纯简体 KizunaVN.ttf；
 * - 同步内嵌全屏 VideoView 承接 playVideoAndroid（支持自动回退同名 .mp4、点击跳过与切后台暂停）；
 * - 退出返回游戏库时于 onStop/onDestroy 立即回收独立进程，杜绝音频与 SDL 全局状态残留。
 */
class OnsyuriHostActivity : SDLActivity() {
    companion object {
        private const val TAG = "OnsyuriHost"
        const val EXTRA_GAME_DIR = "kizuna.onsyuri.game_dir"
        const val EXTRA_GAME_TITLE = "kizuna.onsyuri.game_title"
        private const val BUNDLED_FONT_ASSET = "DroidSansFallback.ttf"
        private const val CACHED_FONT_NAME = "KizunaVN.ttf"
    }

    private var onsArgs: Array<String> = emptyArray()

    @Volatile
    private var activeVideoOverlay: FrameLayout? = null

    @Volatile
    private var activeVideoView: VideoView? = null

    @Volatile
    private var activeVideoLatch: CountDownLatch? = null

    private external fun nativeInitJavaCallbacks(): Int

    override fun getLibraries(): Array<String> = arrayOf(
        "lua",
        "jpeg",
        "bz2",
        "SDL2",
        "SDL2_image",
        "SDL2_mixer",
        "SDL2_ttf",
        "onsyuri",
    )

    override fun getMainSharedObject(): String = "libonsyuri.so"

    override fun getArguments(): Array<String> = onsArgs

    override fun onCreate(savedInstanceState: Bundle?) {
        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }

        onsArgs = buildLaunchArguments()
        super.onCreate(savedInstanceState)

        try {
            nativeInitJavaCallbacks()
        } catch (t: Throwable) {
            Log.e(TAG, "nativeInitJavaCallbacks failed", t)
        }
        enterImmersiveMode()
    }

    private fun buildLaunchArguments(): Array<String> {
        val rawDir = intent?.getStringExtra(EXTRA_GAME_DIR)?.trim().orEmpty()
        if (rawDir.isEmpty()) {
            return arrayOf("--fullscreen", "--render-font-outline")
        }
        val normalizedDir = if (rawDir.endsWith("/")) rawDir else "$rawDir/"
        val gameDir = File(rawDir)
        val args = ArrayList<String>(10)
        args.add("--root")
        args.add(normalizedDir)

        val fontPath = resolveFontPath(gameDir)
        if (fontPath != null) {
            args.add("--font")
            args.add(fontPath)
        }

        val encFlag = detectScriptEncodingFlag(gameDir)
        args.add(encFlag)
        args.add("--render-font-outline")
        args.add("--fullscreen")
        Log.i(TAG, "Launching onsyuri with args: $args")
        return args.toTypedArray()
    }

    private fun resolveFontPath(gameDir: File): String? {
        val localFont = File(gameDir, "default.ttf")
        if (localFont.isFile && localFont.length() > 0L) {
            return localFont.absolutePath
        }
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
            null
        }
    }

    private fun detectScriptEncodingFlag(gameDir: File): String {
        val plainCandidates = listOf("0.txt", "00.txt")
        for (name in plainCandidates) {
            val f = File(gameDir, name)
            if (f.isFile && f.length() > 0L) {
                val sample = readSample(f, 65536, xor84 = false)
                if (looksLikeUtf8(sample)) {
                    return "--enc:utf8"
                }
                return "--enc:gbk"
            }
        }
        val dat = File(gameDir, "nscript.dat")
        if (dat.isFile && dat.length() > 0L) {
            val sample = readSample(dat, 65536, xor84 = true)
            if (looksLikeUtf8(sample)) {
                return "--enc:utf8"
            }
        }
        return "--enc:gbk"
    }

    private fun readSample(file: File, maxBytes: Int, xor84: Boolean): ByteArray {
        return try {
            val len = minOf(file.length(), maxBytes.toLong()).toInt()
            val buf = ByteArray(len)
            FileInputStream(file).use { fis ->
                var off = 0
                while (off < len) {
                    val n = fis.read(buf, off, len - off)
                    if (n <= 0) break
                    off += n
                }
                val slice = if (off == len) buf else buf.copyOf(off)
                if (xor84) {
                    for (i in slice.indices) {
                        slice[i] = (slice[i].toInt() xor 0x84).toByte()
                    }
                }
                slice
            }
        } catch (_: Exception) {
            ByteArray(0)
        }
    }

    private fun looksLikeUtf8(data: ByteArray): Boolean {
        if (data.isEmpty()) return false
        var end = data.size
        // Trim any partial multi-byte UTF-8 sequence at the tail of the sample.
        var trimmed = 0
        while (end > 0 && trimmed < 4 && (data[end - 1].toInt() and 0xC0) == 0x80) {
            end--
            trimmed++
        }
        if (end > 0 && (data[end - 1].toInt() and 0x80) != 0) {
            end--
        }
        var hasHighByte = false
        for (i in 0 until end) {
            if ((data[i].toInt() and 0x80) != 0) {
                hasHighByte = true
                break
            }
        }
        if (!hasHighByte) return true
        val decoder = StandardCharsets.UTF_8.newDecoder()
            .onMalformedInput(CodingErrorAction.REPORT)
            .onUnmappableCharacter(CodingErrorAction.REPORT)
        return try {
            decoder.decode(ByteBuffer.wrap(data, 0, end))
            true
        } catch (_: CharacterCodingException) {
            false
        }
    }

    // JNI callback from libonsyuri.so: direct POSIX fopen handles public storage.
    @Suppress("unused")
    fun getFD(pathbyte: ByteArray, mode: Int): Int = -1

    // JNI callback from libonsyuri.so: direct POSIX mkdir handles public storage.
    @Suppress("unused")
    fun mkdir(pathbyte: ByteArray): Int = -1

    // JNI callback from libonsyuri.so on the SDL thread; blocks until playback ends or user skips.
    @Suppress("unused")
    fun playVideo(pathbyte: ByteArray) {
        val rawPath = String(pathbyte, StandardCharsets.UTF_8).replace('\\', '/')
        val videoFile = resolveVideoFile(rawPath) ?: run {
            Log.w(TAG, "playVideo: file not found for $rawPath")
            return
        }
        Log.i(TAG, "playVideo: playing ${videoFile.absolutePath}")
        val latch = CountDownLatch(1)
        activeVideoLatch = latch

        runOnUiThread {
            if (isFinishing || isDestroyed) {
                dismissVideoOverlay()
                return@runOnUiThread
            }
            val root = findViewById<ViewGroup>(android.R.id.content) ?: run {
                dismissVideoOverlay()
                return@runOnUiThread
            }
            val overlay = FrameLayout(this).apply {
                setBackgroundColor(Color.BLACK)
                isClickable = true
                isFocusable = true
            }
            val videoView = VideoView(this).apply {
                layoutParams = FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    Gravity.CENTER,
                )
            }
            overlay.addView(videoView)
            overlay.setOnClickListener {
                dismissVideoOverlay()
            }
            videoView.setOnClickListener {
                dismissVideoOverlay()
            }
            videoView.setOnCompletionListener {
                dismissVideoOverlay()
            }
            videoView.setOnErrorListener { _, what, extra ->
                Log.w(TAG, "VideoView error what=$what extra=$extra for ${videoFile.absolutePath}")
                dismissVideoOverlay()
                true
            }
            activeVideoOverlay = overlay
            activeVideoView = videoView
            root.addView(
                overlay,
                ViewGroup.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                ),
            )
            try {
                videoView.setVideoURI(Uri.fromFile(videoFile))
                videoView.start()
            } catch (e: Exception) {
                Log.e(TAG, "VideoView start failed", e)
                dismissVideoOverlay()
            }
        }

        try {
            latch.await()
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
            runOnUiThread { dismissVideoOverlay() }
        }
    }

    private fun resolveVideoFile(path: String): File? {
        val exact = File(path)
        val dot = path.lastIndexOf('.')
        if (dot > path.lastIndexOf('/')) {
            val mp4 = File(path.substring(0, dot) + ".mp4")
            if (mp4.isFile && mp4.length() > 0L) {
                return mp4
            }
        }
        if (exact.isFile && exact.length() > 0L) {
            return exact
        }
        return null
    }

    private fun dismissVideoOverlay() {
        val vv = activeVideoView
        activeVideoView = null
        try {
            vv?.stopPlayback()
        } catch (_: Exception) {
        }
        val overlay = activeVideoOverlay
        activeVideoOverlay = null
        if (overlay != null) {
            (overlay.parent as? ViewGroup)?.removeView(overlay)
        }
        val latch = activeVideoLatch
        activeVideoLatch = null
        latch?.countDown()
        enterImmersiveMode()
    }

    override fun onPause() {
        try {
            activeVideoView?.pause()
        } catch (_: Exception) {
        }
        super.onPause()
    }

    override fun onResume() {
        super.onResume()
        enterImmersiveMode()
        try {
            activeVideoView?.start()
        } catch (_: Exception) {
        }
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

    override fun onStop() {
        super.onStop()
        if (isFinishing) {
            dismissVideoOverlay()
            Process.killProcess(Process.myPid())
        }
    }

    override fun onDestroy() {
        dismissVideoOverlay()
        super.onDestroy()
        Process.killProcess(Process.myPid())
    }
}
