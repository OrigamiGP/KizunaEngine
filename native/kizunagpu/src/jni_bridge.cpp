#include <jni.h>
#include <android/native_window_jni.h>

#include <cstdint>

#include "kizunagpu.h"

namespace {

inline KzGpuContext* FromHandle(jlong handle) {
    return reinterpret_cast<KzGpuContext*>(static_cast<uintptr_t>(handle));
}

} // namespace

extern "C" {

KZ_GPU_EXPORT jlong JNICALL
Java_com_kizuna_engine_GpuSurfaceBridge_nativeCreate(JNIEnv*, jclass) {
    KzGpuContext* ctx = kz_gpu_create();
    return static_cast<jlong>(reinterpret_cast<uintptr_t>(ctx));
}

KZ_GPU_EXPORT void JNICALL
Java_com_kizuna_engine_GpuSurfaceBridge_nativeDestroy(JNIEnv*, jclass, jlong handle) {
    kz_gpu_destroy(FromHandle(handle));
}

KZ_GPU_EXPORT jboolean JNICALL
Java_com_kizuna_engine_GpuSurfaceBridge_nativeAttachSurface(
    JNIEnv* env,
    jclass,
    jlong handle,
    jobject surface,
    jint width,
    jint height) {
    if (handle == 0 || surface == nullptr) {
        return JNI_FALSE;
    }
    ANativeWindow* win = ANativeWindow_fromSurface(env, surface);
    if (win == nullptr) {
        return JNI_FALSE;
    }
    const int32_t ok = kz_gpu_attach_native_window(FromHandle(handle), win, width, height);
    // AttachWindow acquires its own reference; release the JNI-acquired reference.
    ANativeWindow_release(win);
    return ok != 0 ? JNI_TRUE : JNI_FALSE;
}

KZ_GPU_EXPORT void JNICALL
Java_com_kizuna_engine_GpuSurfaceBridge_nativeDetachSurface(JNIEnv*, jclass, jlong handle) {
    if (handle == 0) {
        return;
    }
    kz_gpu_detach_native_window(FromHandle(handle));
}

KZ_GPU_EXPORT void JNICALL
Java_com_kizuna_engine_GpuSurfaceBridge_nativeResizeSurface(
    JNIEnv*,
    jclass,
    jlong handle,
    jint width,
    jint height) {
    if (handle == 0) {
        return;
    }
    kz_gpu_resize(FromHandle(handle), width, height);
}

KZ_GPU_EXPORT jint JNICALL
Java_com_kizuna_engine_GpuSurfaceBridge_nativeGetEpoch(JNIEnv*, jclass, jlong handle) {
    if (handle == 0) {
        return 0;
    }
    return static_cast<jint>(kz_gpu_get_epoch(FromHandle(handle)));
}

} // extern "C"
