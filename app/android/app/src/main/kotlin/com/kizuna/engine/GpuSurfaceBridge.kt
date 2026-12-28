package com.kizuna.engine

import android.util.Log
import android.view.Surface
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodChannel
import io.flutter.view.TextureRegistry

/**
 * Bridges Flutter's TextureRegistry.SurfaceProducer lifecycle to libkizunagpu.so.
 *
 * Each created surface allocates an independent KzGpuContext on the native GL
 * thread and attaches the SurfaceProducer's ANativeWindow. When Flutter/Android
 * tears down or recreates the surface (backgrounding, low memory, display mode
 * changes), onSurfaceCleanup synchronously detaches the ANativeWindow before
 * returning, and onSurfaceAvailable re-attaches the new surface with an
 * incremented gpuEpoch so Go/Dart automatically re-uploads resident textures.
 */
class GpuSurfaceBridge(private val textureRegistry: TextureRegistry) {
    companion object {
        private const val TAG = "KizunaGPU"
        private const val CHANNEL = "kizuna/gpu_surface"

        @Volatile
        private var nativeLoaded: Boolean = false

        init {
            try {
                System.loadLibrary("kizunagpu")
                nativeLoaded = true
                Log.i(TAG, "Loaded libkizunagpu.so successfully")
            } catch (t: Throwable) {
                nativeLoaded = false
                Log.e(TAG, "Failed to load libkizunagpu.so: ${t.message}")
            }
        }

        @JvmStatic
        private external fun nativeCreate(): Long

        @JvmStatic
        private external fun nativeDestroy(handle: Long)

        @JvmStatic
        private external fun nativeAttachSurface(
            handle: Long,
            surface: Surface,
            width: Int,
            height: Int,
        ): Boolean

        @JvmStatic
        private external fun nativeDetachSurface(handle: Long)

        @JvmStatic
        private external fun nativeResizeSurface(handle: Long, width: Int, height: Int)

        @JvmStatic
        private external fun nativeGetEpoch(handle: Long): Int
    }

    private class SurfaceSession(
        val producer: TextureRegistry.SurfaceProducer,
        val nativeHandle: Long,
        var width: Int,
        var height: Int,
        var disposed: Boolean = false,
    )

    private val lock = Any()
    private val sessions = HashMap<Long, SurfaceSession>()
    private var channel: MethodChannel? = null

    fun register(messenger: BinaryMessenger) {
        val ch = MethodChannel(messenger, CHANNEL)
        ch.setMethodCallHandler { call, result ->
            when (call.method) {
                "isAvailable" -> result.success(nativeLoaded)
                "createSurface" -> {
                    val width = (call.argument<Number>("width")?.toInt() ?: 1280).coerceAtLeast(1)
                    val height = (call.argument<Number>("height")?.toInt() ?: 720).coerceAtLeast(1)
                    createSurface(width, height, result)
                }
                "resizeSurface" -> {
                    val textureId = call.argument<Number>("textureId")?.toLong()
                    val width = (call.argument<Number>("width")?.toInt() ?: 0)
                    val height = (call.argument<Number>("height")?.toInt() ?: 0)
                    if (textureId == null || width <= 0 || height <= 0) {
                        result.error("BAD_ARGS", "Invalid resizeSurface arguments", null)
                    } else {
                        resizeSurface(textureId, width, height)
                        result.success(true)
                    }
                }
                "disposeSurface" -> {
                    val textureId = call.argument<Number>("textureId")?.toLong()
                    if (textureId != null) {
                        disposeSurface(textureId)
                    }
                    result.success(true)
                }
                "getEpoch" -> {
                    val textureId = call.argument<Number>("textureId")?.toLong()
                    val epoch = if (textureId != null) getEpoch(textureId) else 0
                    result.success(epoch)
                }
                else -> result.notImplemented()
            }
        }
        channel = ch
    }

    private fun createSurface(width: Int, height: Int, result: MethodChannel.Result) {
        if (!nativeLoaded) {
            result.error("UNAVAILABLE", "libkizunagpu.so failed to load", null)
            return
        }
        try {
            val producer = textureRegistry.createSurfaceProducer()
            producer.setSize(width, height)
            val textureId = producer.id()
            val handle = nativeCreate()
            if (handle == 0L) {
                producer.release()
                result.error("CREATE_FAILED", "nativeCreate returned 0", null)
                return
            }

            val session = SurfaceSession(
                producer = producer,
                nativeHandle = handle,
                width = width,
                height = height,
            )

            producer.setCallback(object : TextureRegistry.SurfaceProducer.Callback {
                override fun onSurfaceAvailable() {
                    synchronized(lock) {
                        if (session.disposed) return
                        try {
                            val surface = session.producer.surface
                            val ok = nativeAttachSurface(
                                session.nativeHandle,
                                surface,
                                session.width,
                                session.height,
                            )
                            val ep = nativeGetEpoch(session.nativeHandle)
                            Log.i(TAG, "onSurfaceAvailable tex=$textureId ok=$ok epoch=$ep size=${session.width}x${session.height}")
                        } catch (t: Throwable) {
                            Log.e(TAG, "onSurfaceAvailable attach failed tex=$textureId: ${t.message}")
                        }
                    }
                }

                override fun onSurfaceCleanup() {
                    synchronized(lock) {
                        if (session.disposed) return
                        Log.i(TAG, "onSurfaceCleanup tex=$textureId detaching synchronously")
                        nativeDetachSurface(session.nativeHandle)
                    }
                }
            })

            val initialSurface = producer.surface
            val attached = nativeAttachSurface(handle, initialSurface, width, height)
            if (!attached) {
                producer.setCallback(null)
                nativeDestroy(handle)
                producer.release()
                result.error("ATTACH_FAILED", "nativeAttachSurface failed", null)
                return
            }

            synchronized(lock) {
                sessions[textureId] = session
            }
            val epoch = nativeGetEpoch(handle)
            Log.i(TAG, "Created GPU surface tex=$textureId handle=0x${handle.toString(16)} epoch=$epoch size=${width}x${height}")
            result.success(
                mapOf(
                    "textureId" to textureId,
                    "nativeHandle" to handle,
                    "epoch" to epoch,
                ),
            )
        } catch (t: Throwable) {
            Log.e(TAG, "createSurface exception: ${t.message}", t)
            result.error("CREATE_EXCEPTION", t.message ?: t.toString(), null)
        }
    }

    private fun resizeSurface(textureId: Long, width: Int, height: Int) {
        synchronized(lock) {
            val session = sessions[textureId] ?: return
            if (session.disposed) return
            if (session.width == width && session.height == height) return
            session.width = width
            session.height = height
            session.producer.setSize(width, height)
            nativeResizeSurface(session.nativeHandle, width, height)
            Log.i(TAG, "Resized GPU surface tex=$textureId -> ${width}x${height}")
        }
    }

    private fun getEpoch(textureId: Long): Int {
        synchronized(lock) {
            val session = sessions[textureId] ?: return 0
            if (session.disposed) return 0
            return nativeGetEpoch(session.nativeHandle)
        }
    }

    private fun disposeSurface(textureId: Long) {
        val session = synchronized(lock) {
            sessions.remove(textureId)?.also { it.disposed = true }
        } ?: return
        teardownSession(textureId, session)
    }

    fun disposeAll() {
        channel?.setMethodCallHandler(null)
        channel = null
        val all = synchronized(lock) {
            val copy = sessions.entries.map { it.key to it.value }
            for ((_, s) in copy) {
                s.disposed = true
            }
            sessions.clear()
            copy
        }
        for ((texId, session) in all) {
            teardownSession(texId, session)
        }
    }

    private fun teardownSession(textureId: Long, session: SurfaceSession) {
        try {
            session.producer.setCallback(null)
        } catch (_: Throwable) {
        }
        try {
            nativeDetachSurface(session.nativeHandle)
            nativeDestroy(session.nativeHandle)
        } catch (t: Throwable) {
            Log.e(TAG, "Native teardown error tex=$textureId: ${t.message}")
        }
        try {
            session.producer.release()
        } catch (_: Throwable) {
        }
        Log.i(TAG, "Disposed GPU surface tex=$textureId")
    }
}
