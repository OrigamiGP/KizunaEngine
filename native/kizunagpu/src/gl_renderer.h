#pragma once

#include <atomic>
#include <condition_variable>
#include <cstdint>
#include <deque>
#include <mutex>
#include <thread>
#include <vector>

#include <EGL/egl.h>
#include <GLES3/gl3.h>
#include <android/native_window.h>

#include "dl_parser.h"
#include "kizunagpu.h"
#include "texture_lru.h"

namespace kizunagpu {

class GlRenderer {
public:
    GlRenderer();
    ~GlRenderer();

    GlRenderer(const GlRenderer&) = delete;
    GlRenderer& operator=(const GlRenderer&) = delete;

    // Lifecycle (thread-safe; Attach/Detach synchronize with GL thread).
    bool AttachWindow(ANativeWindow* window, int32_t width, int32_t height);
    void DetachWindow();
    void Resize(int32_t width, int32_t height);
    void Shutdown();

    // Asynchronous GL command submission (strict FIFO order).
    bool CommitUpload(uint32_t tex_id, uint32_t width, uint32_t height, uint32_t format, void* data, uint32_t byte_len);
    bool EvictTextures(const uint32_t* ids, uint32_t count);
    bool SubmitFrame(const uint8_t* dl_bytes, uint32_t dl_len);

    // Lock-free / lightweight telemetry.
    uint32_t GetEpoch() const { return active_epoch_.load(std::memory_order_acquire); }
    bool IsReady() const { return active_epoch_.load(std::memory_order_acquire) != 0; }
    void GetStats(KzGpuStats& out) const;

private:
    struct Fbo {
        GLuint fbo = 0;
        GLuint tex = 0;
        uint32_t w = 0;
        uint32_t h = 0;
    };

    struct SyncLatch {
        std::mutex mu;
        std::condition_variable cv;
        bool done = false;
        bool ok = false;
    };

    enum class TaskKind {
        Attach,
        Detach,
        Resize,
        Upload,
        Evict,
        Frame,
        Shutdown,
    };

    struct Task {
        TaskKind kind = TaskKind::Frame;
        ANativeWindow* window = nullptr;
        int32_t width = 0;
        int32_t height = 0;
        uint32_t tex_id = 0;
        uint32_t format = 0;
        void* upload_data = nullptr;
        uint32_t upload_len = 0;
        std::vector<uint32_t> evict_ids;
        std::vector<uint8_t> dl_bytes;
        SyncLatch* latch = nullptr;
    };

    struct QuadProg {
        GLuint prog = 0;
        GLint uQuadSize = -1;
        GLint uMatRow0 = -1;
        GLint uMatRow1 = -1;
        GLint uCanvasSize = -1;
        GLint uFlipY = -1;
        GLint uUvRect = -1;
        GLint uTex = -1;
        GLint uTint = -1;
        GLint uAlpha = -1;
        GLint uIsR8 = -1;
    };

    struct BlurProg {
        GLuint prog = 0;
        GLint uFlipY = -1;
        GLint uTex = -1;
        GLint uDirection = -1;
        GLint uRadius = -1;
        GLint uSigma = -1;
    };

    struct TransProg {
        GLuint prog = 0;
        GLint uFlipY = -1;
        GLint uPrevTex = -1;
        GLint uCurTex = -1;
        GLint uMaskTex = -1;
        GLint uTransType = -1;
        GLint uProgress = -1;
        GLint uParam0 = -1;
        GLint uParam1 = -1;
    };

    struct MotionProg {
        GLuint prog = 0;
        GLint uFlipY = -1;
        GLint uCurTex = -1;
        GLint uAccumTex = -1;
        GLint uPersistence = -1;
    };

    struct SolidProg {
        GLuint prog = 0;
        GLint uQuadSize = -1;
        GLint uMatRow0 = -1;
        GLint uMatRow1 = -1;
        GLint uCanvasSize = -1;
        GLint uFlipY = -1;
        GLint uUvRect = -1;
        GLint uColor = -1;
        GLint uEnableNoise = -1;
        GLint uNoiseStrength = -1;
        GLint uSeed = -1;
    };

    void ThreadMain();
    void DrainDiscardTasksLocked();

    // GL-thread-only methods.
    bool HandleAttach(ANativeWindow* window, int32_t width, int32_t height);
    void HandleDetach();
    void HandleResize(int32_t width, int32_t height);
    void HandleUpload(const Task& task);
    void HandleEvict(const std::vector<uint32_t>& ids);
    void HandleFrame(const std::vector<uint8_t>& dl_bytes);

    bool InitGlResources();
    void DestroyGlResources();
    void DestroyEgl();

    bool EnsureFbos(uint32_t canvas_w, uint32_t canvas_h);
    bool CreateFbo(Fbo& fbo, uint32_t w, uint32_t h);
    void DestroyFbo(Fbo& fbo);
    void DestroyAllFbos();

    Fbo* ResolveFbo(PassTarget target);
    void BindTarget(PassTarget target, uint32_t canvas_w, uint32_t canvas_h);
    void ApplyBlendMode(BlendMode mode);

    void ExecuteDrawQuad(const DrawQuadCmd& cmd, uint32_t canvas_w, uint32_t canvas_h);
    void ExecuteCopyPass(PassTarget src, PassTarget dst, uint32_t canvas_w, uint32_t canvas_h);
    void ExecuteBlurPass(const BlurPassCmd& cmd, uint32_t canvas_w, uint32_t canvas_h);
    void RunSeparableBlur(const Fbo& src, Fbo& dst, float radius, float sigma);
    void ExecuteTransition(const TransitionCmd& cmd, uint32_t canvas_w, uint32_t canvas_h);
    void ExecuteMotionBlur(const MotionBlurCmd& cmd, uint32_t canvas_w, uint32_t canvas_h);
    void ExecuteSolidOverlay(const SolidOverlayCmd& cmd, uint32_t canvas_w, uint32_t canvas_h);

    GLuint CompileShader(GLenum type, const char* src);
    GLuint LinkProgram(const char* vs_src, const char* fs_src);
    void CheckGlErrors(const char* where);

    std::mutex queue_mu_;
    std::condition_variable queue_cv_;
    std::condition_variable space_cv_;
    std::deque<Task> tasks_;
    uint32_t queued_frames_ = 0;
    bool shutting_down_ = false;
    std::thread gl_thread_;

    // Telemetry atomics.
    std::atomic<uint32_t> active_epoch_{0};
    std::atomic<uint32_t> frames_rendered_{0};
    std::atomic<uint32_t> textures_resident_{0};
    std::atomic<uint64_t> texture_bytes_{0};
    std::atomic<uint32_t> last_frame_us_{0};
    std::atomic<uint32_t> gl_errors_{0};

    // GL-thread-only state.
    uint32_t epoch_counter_ = 0;
    ANativeWindow* window_ = nullptr;
    EGLDisplay egl_display_ = EGL_NO_DISPLAY;
    EGLConfig egl_config_ = nullptr;
    EGLContext egl_context_ = EGL_NO_CONTEXT;
    EGLSurface egl_surface_ = EGL_NO_SURFACE;
    int32_t surface_w_ = 0;
    int32_t surface_h_ = 0;

    GLuint vao_ = 0;
    GLuint vbo_ = 0;
    GLuint white_tex_ = 0;

    QuadProg quad_prog_;
    BlurProg blur_prog_;
    TransProg trans_prog_;
    MotionProg motion_prog_;
    SolidProg solid_prog_;

    uint32_t fbo_w_ = 0;
    uint32_t fbo_h_ = 0;
    Fbo fbo_stage_;
    Fbo fbo_trans_prev_;
    Fbo fbo_scratch_a_;
    Fbo fbo_scratch_b_;
    Fbo fbo_blur_temp_;
    Fbo fbo_motion_[2];
    int motion_read_idx_ = 0;
    bool motion_valid_ = false;

    PassTarget current_target_ = PassTarget::Screen;
    float current_flip_y_ = -1.0f;

    TextureLruTable tex_table_;
};

} // namespace kizunagpu
