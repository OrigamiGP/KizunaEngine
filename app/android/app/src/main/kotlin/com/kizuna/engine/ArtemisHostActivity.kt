package com.kizuna.engine

import android.app.NativeActivity
import android.content.pm.ActivityInfo
import android.os.Build
import android.os.Bundle
import android.os.Process
import android.view.View
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import com.ies_net.artemis.debug.NativeInput
import java.io.File

/**
 * 原生 Artemis Engine（artemis-compat libartemis.so）运行宿主。
 *
 * 运行在独立进程 :artemis，通过重写 getExternalFilesDir() 将游戏目录直接提供给
 * ANativeActivity_onCreate -> activity->externalDataPath，使原生引擎直接读取该目录下的
 * root.pfs 补丁链并将存档保存在同一游戏目录内。退出时清理独立进程，避免 C++ 全局状态残留。
 */
class ArtemisHostActivity : NativeActivity() {
    companion object {
        const val EXTRA_GAME_DIR = "kizuna.artemis.game_dir"
        const val EXTRA_GAME_TITLE = "kizuna.artemis.game_title"
    }

    override fun getExternalFilesDir(type: String?): File? {
        val dirPath = intent?.getStringExtra(EXTRA_GAME_DIR)
        if (!dirPath.isNullOrBlank()) {
            val dir = File(dirPath)
            if (dir.isDirectory) {
                return dir
            }
        }
        return super.getExternalFilesDir(type)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }
        NativeInput.install(this)
        super.onCreate(savedInstanceState)
        enterImmersiveMode()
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
        // 退出返回游戏库时，Android 12–16 会延迟数秒才回调 onDestroy()；
        // 独立进程 :artemis 在 isFinishing 时于 onStop() 立即回收，杜绝音频与状态残留。
        if (isFinishing) {
            Process.killProcess(Process.myPid())
        }
    }

    override fun onDestroy() {
        super.onDestroy()
        // 独立进程 :artemis 退出时彻底回收，避免二次启动残留 GL / Lua 全局状态。
        Process.killProcess(Process.myPid())
    }
}
