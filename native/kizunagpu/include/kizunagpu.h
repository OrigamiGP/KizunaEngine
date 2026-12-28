#ifndef KIZUNAGPU_H
#define KIZUNAGPU_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#if defined(__GNUC__) || defined(__clang__)
#define KZ_GPU_EXPORT __attribute__((visibility("default")))
#else
#define KZ_GPU_EXPORT
#endif

typedef struct KzGpuContext KzGpuContext;

typedef struct KzGpuStats {
    uint32_t epoch;
    uint32_t ready;
    uint32_t frames_rendered;
    uint32_t textures_resident;
    uint64_t texture_bytes;
    uint32_t last_frame_us;
    uint32_t gl_errors;
} KzGpuStats;

/* Pixel formats matching enginego/core/gpu.go (GpuPixelFormat). */
enum {
    KZ_GPU_FMT_RGBA8 = 0,
    KZ_GPU_FMT_R8    = 1,
};

/* Lifecycle */
KZ_GPU_EXPORT KzGpuContext* kz_gpu_create(void);
KZ_GPU_EXPORT void          kz_gpu_destroy(KzGpuContext* ctx);
KZ_GPU_EXPORT uint32_t      kz_gpu_get_epoch(KzGpuContext* ctx);
KZ_GPU_EXPORT int32_t       kz_gpu_is_ready(KzGpuContext* ctx);
KZ_GPU_EXPORT void          kz_gpu_resize(KzGpuContext* ctx, int32_t width, int32_t height);

/* Android ANativeWindow attachment (non-Android builds stub safely). */
KZ_GPU_EXPORT int32_t       kz_gpu_attach_native_window(KzGpuContext* ctx, void* native_window, int32_t width, int32_t height);
KZ_GPU_EXPORT void          kz_gpu_detach_native_window(KzGpuContext* ctx);

/* Zero-extra-copy texture upload staging API. */
KZ_GPU_EXPORT void*         kz_gpu_alloc_upload(uint32_t byte_len);
KZ_GPU_EXPORT void          kz_gpu_free_upload(void* ptr);
KZ_GPU_EXPORT int32_t       kz_gpu_commit_upload(
    KzGpuContext* ctx,
    uint32_t tex_id,
    uint32_t width,
    uint32_t height,
    uint32_t format,
    void* data,
    uint32_t byte_len);

/* Evict textures no longer tracked by Go LRU. */
KZ_GPU_EXPORT int32_t       kz_gpu_evict_textures(KzGpuContext* ctx, const uint32_t* ids, uint32_t count);

/* Submit an encoded KZDL v1 Display List for rendering and presentation. */
KZ_GPU_EXPORT int32_t       kz_gpu_submit_frame(KzGpuContext* ctx, const uint8_t* dl_bytes, uint32_t dl_len);

/* Diagnostics / telemetry snapshot. */
KZ_GPU_EXPORT void          kz_gpu_get_stats(KzGpuContext* ctx, KzGpuStats* out_stats);

#ifdef __cplusplus
}
#endif

#endif /* KIZUNAGPU_H */
