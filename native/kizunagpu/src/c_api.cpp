#include "kizunagpu.h"
#include "gl_renderer.h"

#include <cstdlib>
#include <cstring>

struct KzGpuContext {
    kizunagpu::GlRenderer renderer;
};

extern "C" {

KZ_GPU_EXPORT KzGpuContext* kz_gpu_create(void) {
    return new KzGpuContext();
}

KZ_GPU_EXPORT void kz_gpu_destroy(KzGpuContext* ctx) {
    if (ctx == nullptr) {
        return;
    }
    ctx->renderer.Shutdown();
    delete ctx;
}

KZ_GPU_EXPORT uint32_t kz_gpu_get_epoch(KzGpuContext* ctx) {
    if (ctx == nullptr) {
        return 0;
    }
    return ctx->renderer.GetEpoch();
}

KZ_GPU_EXPORT int32_t kz_gpu_is_ready(KzGpuContext* ctx) {
    if (ctx == nullptr) {
        return 0;
    }
    return ctx->renderer.IsReady() ? 1 : 0;
}

KZ_GPU_EXPORT void kz_gpu_resize(KzGpuContext* ctx, int32_t width, int32_t height) {
    if (ctx == nullptr) {
        return;
    }
    ctx->renderer.Resize(width, height);
}

KZ_GPU_EXPORT int32_t kz_gpu_attach_native_window(
    KzGpuContext* ctx,
    void* native_window,
    int32_t width,
    int32_t height) {
    if (ctx == nullptr || native_window == nullptr) {
        return 0;
    }
    return ctx->renderer.AttachWindow(static_cast<ANativeWindow*>(native_window), width, height) ? 1 : 0;
}

KZ_GPU_EXPORT void kz_gpu_detach_native_window(KzGpuContext* ctx) {
    if (ctx == nullptr) {
        return;
    }
    ctx->renderer.DetachWindow();
}

KZ_GPU_EXPORT void* kz_gpu_alloc_upload(uint32_t byte_len) {
    if (byte_len == 0) {
        return nullptr;
    }
    return std::malloc(byte_len);
}

KZ_GPU_EXPORT void kz_gpu_free_upload(void* ptr) {
    if (ptr != nullptr) {
        std::free(ptr);
    }
}

KZ_GPU_EXPORT int32_t kz_gpu_commit_upload(
    KzGpuContext* ctx,
    uint32_t tex_id,
    uint32_t width,
    uint32_t height,
    uint32_t format,
    void* data,
    uint32_t byte_len) {
    if (ctx == nullptr) {
        if (data != nullptr) {
            std::free(data);
        }
        return 0;
    }
    return ctx->renderer.CommitUpload(tex_id, width, height, format, data, byte_len) ? 1 : 0;
}

KZ_GPU_EXPORT int32_t kz_gpu_evict_textures(
    KzGpuContext* ctx,
    const uint32_t* ids,
    uint32_t count) {
    if (ctx == nullptr) {
        return 0;
    }
    return ctx->renderer.EvictTextures(ids, count) ? 1 : 0;
}

KZ_GPU_EXPORT int32_t kz_gpu_submit_frame(
    KzGpuContext* ctx,
    const uint8_t* dl_bytes,
    uint32_t dl_len) {
    if (ctx == nullptr) {
        return 0;
    }
    return ctx->renderer.SubmitFrame(dl_bytes, dl_len) ? 1 : 0;
}

KZ_GPU_EXPORT void kz_gpu_get_stats(KzGpuContext* ctx, KzGpuStats* out_stats) {
    if (out_stats == nullptr) {
        return;
    }
    std::memset(out_stats, 0, sizeof(*out_stats));
    if (ctx == nullptr) {
        return;
    }
    ctx->renderer.GetStats(*out_stats);
}

} // extern "C"
