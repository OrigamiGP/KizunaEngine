#include "gl_renderer.h"

#include <algorithm>
#include <chrono>
#include <cmath>
#include <cstdlib>
#include <cstring>
#include <utility>

#include <EGL/eglext.h>
#include <android/log.h>

#ifndef EGL_OPENGL_ES3_BIT
#define EGL_OPENGL_ES3_BIT EGL_OPENGL_ES3_BIT_KHR
#endif

#include "generated_shaders.h"

namespace kizunagpu {
namespace {

constexpr const char* kLogTag = "KizunaGPU";
constexpr uint32_t kMaxQueuedFrames = 3;
constexpr float kPi = 3.14159265358979323846f;

#define LOGI(...) __android_log_print(ANDROID_LOG_INFO, kLogTag, __VA_ARGS__)
#define LOGW(...) __android_log_print(ANDROID_LOG_WARN, kLogTag, __VA_ARGS__)
#define LOGE(...) __android_log_print(ANDROID_LOG_ERROR, kLogTag, __VA_ARGS__)

inline float Clamp01(float v) {
    return std::max(0.0f, std::min(1.0f, v));
}

} // namespace

GlRenderer::GlRenderer()
    : tex_table_(256ull * 1024ull * 1024ull) {
    gl_thread_ = std::thread(&GlRenderer::ThreadMain, this);
}

GlRenderer::~GlRenderer() {
    Shutdown();
}

bool GlRenderer::AttachWindow(ANativeWindow* window, int32_t width, int32_t height) {
    if (window == nullptr) {
        return false;
    }
    ANativeWindow_acquire(window);
    SyncLatch latch;
    {
        std::lock_guard<std::mutex> lk(queue_mu_);
        if (shutting_down_) {
            ANativeWindow_release(window);
            return false;
        }
        Task t;
        t.kind = TaskKind::Attach;
        t.window = window;
        t.width = width;
        t.height = height;
        t.latch = &latch;
        tasks_.push_back(std::move(t));
    }
    queue_cv_.notify_one();

    std::unique_lock<std::mutex> slk(latch.mu);
    latch.cv.wait(slk, [&]() { return latch.done; });
    return latch.ok;
}

void GlRenderer::DetachWindow() {
    SyncLatch latch;
    {
        std::lock_guard<std::mutex> lk(queue_mu_);
        if (shutting_down_) {
            return;
        }
        // Mark detached immediately so concurrent callers stop queueing new work.
        active_epoch_.store(0, std::memory_order_release);
        Task t;
        t.kind = TaskKind::Detach;
        t.latch = &latch;
        tasks_.push_back(std::move(t));
    }
    queue_cv_.notify_one();
    space_cv_.notify_all();

    std::unique_lock<std::mutex> slk(latch.mu);
    latch.cv.wait(slk, [&]() { return latch.done; });
}

void GlRenderer::Resize(int32_t width, int32_t height) {
    if (width <= 0 || height <= 0) {
        return;
    }
    std::lock_guard<std::mutex> lk(queue_mu_);
    if (shutting_down_) {
        return;
    }
    Task t;
    t.kind = TaskKind::Resize;
    t.width = width;
    t.height = height;
    tasks_.push_back(std::move(t));
    queue_cv_.notify_one();
}

void GlRenderer::Shutdown() {
    {
        std::lock_guard<std::mutex> lk(queue_mu_);
        if (shutting_down_) {
            return;
        }
        shutting_down_ = true;
        active_epoch_.store(0, std::memory_order_release);
        DrainDiscardTasksLocked();
        Task t;
        t.kind = TaskKind::Shutdown;
        tasks_.push_back(std::move(t));
    }
    queue_cv_.notify_all();
    space_cv_.notify_all();
    if (gl_thread_.joinable()) {
        gl_thread_.join();
    }
}

bool GlRenderer::CommitUpload(
    uint32_t tex_id,
    uint32_t width,
    uint32_t height,
    uint32_t format,
    void* data,
    uint32_t byte_len) {
    if (data == nullptr) {
        return false;
    }
    if (tex_id == 0 || width == 0 || height == 0 || byte_len == 0) {
        std::free(data);
        return false;
    }
    const uint64_t bpp = (format == KZ_GPU_FMT_R8) ? 1ull : 4ull;
    const uint64_t expected = static_cast<uint64_t>(width) * static_cast<uint64_t>(height) * bpp;
    if (byte_len < expected) {
        std::free(data);
        return false;
    }

    std::lock_guard<std::mutex> lk(queue_mu_);
    if (shutting_down_ || active_epoch_.load(std::memory_order_acquire) == 0) {
        std::free(data);
        return false;
    }
    Task t;
    t.kind = TaskKind::Upload;
    t.tex_id = tex_id;
    t.width = static_cast<int32_t>(width);
    t.height = static_cast<int32_t>(height);
    t.format = format;
    t.upload_data = data;
    t.upload_len = byte_len;
    tasks_.push_back(std::move(t));
    queue_cv_.notify_one();
    return true;
}

bool GlRenderer::EvictTextures(const uint32_t* ids, uint32_t count) {
    if (ids == nullptr || count == 0) {
        return true;
    }
    std::lock_guard<std::mutex> lk(queue_mu_);
    if (shutting_down_) {
        return false;
    }
    Task t;
    t.kind = TaskKind::Evict;
    t.evict_ids.assign(ids, ids + count);
    tasks_.push_back(std::move(t));
    queue_cv_.notify_one();
    return true;
}

bool GlRenderer::SubmitFrame(const uint8_t* dl_bytes, uint32_t dl_len) {
    if (dl_bytes == nullptr || dl_len < kDlHeaderSize) {
        return false;
    }
    std::unique_lock<std::mutex> lk(queue_mu_);
    space_cv_.wait(lk, [&]() {
        return shutting_down_ ||
               active_epoch_.load(std::memory_order_acquire) == 0 ||
               queued_frames_ < kMaxQueuedFrames;
    });
    if (shutting_down_ || active_epoch_.load(std::memory_order_acquire) == 0) {
        return false;
    }
    Task t;
    t.kind = TaskKind::Frame;
    t.dl_bytes.assign(dl_bytes, dl_bytes + dl_len);
    tasks_.push_back(std::move(t));
    ++queued_frames_;
    queue_cv_.notify_one();
    return true;
}

void GlRenderer::GetStats(KzGpuStats& out) const {
    const uint32_t ep = active_epoch_.load(std::memory_order_acquire);
    out.epoch = ep;
    out.ready = (ep != 0) ? 1u : 0u;
    out.frames_rendered = frames_rendered_.load(std::memory_order_relaxed);
    out.textures_resident = textures_resident_.load(std::memory_order_relaxed);
    out.texture_bytes = texture_bytes_.load(std::memory_order_relaxed);
    out.last_frame_us = last_frame_us_.load(std::memory_order_relaxed);
    out.gl_errors = gl_errors_.load(std::memory_order_relaxed);
}

void GlRenderer::DrainDiscardTasksLocked() {
    while (!tasks_.empty()) {
        Task& front = tasks_.front();
        if (front.upload_data != nullptr) {
            std::free(front.upload_data);
            front.upload_data = nullptr;
        }
        if (front.window != nullptr) {
            ANativeWindow_release(front.window);
            front.window = nullptr;
        }
        if (front.latch != nullptr) {
            SyncLatch* latch = front.latch;
            std::lock_guard<std::mutex> slk(latch->mu);
            latch->ok = false;
            latch->done = true;
            latch->cv.notify_all();
        }
        tasks_.pop_front();
    }
    queued_frames_ = 0;
}

void GlRenderer::ThreadMain() {
    for (;;) {
        Task task;
        {
            std::unique_lock<std::mutex> lk(queue_mu_);
            queue_cv_.wait(lk, [&]() { return !tasks_.empty(); });
            task = std::move(tasks_.front());
            tasks_.pop_front();
            if (task.kind == TaskKind::Frame && queued_frames_ > 0) {
                --queued_frames_;
                space_cv_.notify_one();
            }
        }

        switch (task.kind) {
            case TaskKind::Attach: {
                const bool ok = HandleAttach(task.window, task.width, task.height);
                // HandleAttach takes ownership or releases task.window.
                if (task.latch != nullptr) {
                    std::lock_guard<std::mutex> slk(task.latch->mu);
                    task.latch->ok = ok;
                    task.latch->done = true;
                    task.latch->cv.notify_all();
                }
                break;
            }
            case TaskKind::Detach: {
                HandleDetach();
                if (task.latch != nullptr) {
                    std::lock_guard<std::mutex> slk(task.latch->mu);
                    task.latch->ok = true;
                    task.latch->done = true;
                    task.latch->cv.notify_all();
                }
                break;
            }
            case TaskKind::Resize:
                HandleResize(task.width, task.height);
                break;
            case TaskKind::Upload:
                HandleUpload(task);
                break;
            case TaskKind::Evict:
                HandleEvict(task.evict_ids);
                break;
            case TaskKind::Frame:
                HandleFrame(task.dl_bytes);
                break;
            case TaskKind::Shutdown:
                HandleDetach();
                return;
        }
    }
}

bool GlRenderer::HandleAttach(ANativeWindow* window, int32_t width, int32_t height) {
    // Cleanly tear down any previous EGL state / surface first.
    HandleDetach();

    window_ = window;
    if (window_ == nullptr) {
        return false;
    }

    egl_display_ = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    if (egl_display_ == EGL_NO_DISPLAY) {
        LOGE("eglGetDisplay failed");
        DestroyEgl();
        return false;
    }

    EGLint major = 0, minor = 0;
    if (!eglInitialize(egl_display_, &major, &minor)) {
        LOGE("eglInitialize failed: 0x%x", eglGetError());
        DestroyEgl();
        return false;
    }

    const EGLint config_attribs[] = {
        EGL_RENDERABLE_TYPE, EGL_OPENGL_ES3_BIT,
        EGL_SURFACE_TYPE, EGL_WINDOW_BIT,
        EGL_RED_SIZE, 8,
        EGL_GREEN_SIZE, 8,
        EGL_BLUE_SIZE, 8,
        EGL_ALPHA_SIZE, 8,
        EGL_NONE,
    };
    EGLint num_configs = 0;
    if (!eglChooseConfig(egl_display_, config_attribs, &egl_config_, 1, &num_configs) || num_configs < 1) {
        LOGE("eglChooseConfig(ES3) failed: 0x%x", eglGetError());
        DestroyEgl();
        return false;
    }

    const EGLint ctx_attribs[] = {
        EGL_CONTEXT_CLIENT_VERSION, 3,
        EGL_NONE,
    };
    egl_context_ = eglCreateContext(egl_display_, egl_config_, EGL_NO_CONTEXT, ctx_attribs);
    if (egl_context_ == EGL_NO_CONTEXT) {
        LOGE("eglCreateContext(ES3) failed: 0x%x", eglGetError());
        DestroyEgl();
        return false;
    }

    egl_surface_ = eglCreateWindowSurface(egl_display_, egl_config_, window_, nullptr);
    if (egl_surface_ == EGL_NO_SURFACE) {
        LOGE("eglCreateWindowSurface failed: 0x%x", eglGetError());
        DestroyEgl();
        return false;
    }

    if (!eglMakeCurrent(egl_display_, egl_surface_, egl_surface_, egl_context_)) {
        LOGE("eglMakeCurrent failed: 0x%x", eglGetError());
        DestroyEgl();
        return false;
    }

    // Let Flutter's SurfaceProducer BufferQueue pace frames without double VSync stalls.
    eglSwapInterval(egl_display_, 0);

    EGLint sw = 0, sh = 0;
    eglQuerySurface(egl_display_, egl_surface_, EGL_WIDTH, &sw);
    eglQuerySurface(egl_display_, egl_surface_, EGL_HEIGHT, &sh);
    surface_w_ = (width > 0) ? width : (sw > 0 ? sw : ANativeWindow_getWidth(window_));
    surface_h_ = (height > 0) ? height : (sh > 0 ? sh : ANativeWindow_getHeight(window_));
    if (surface_w_ <= 0) surface_w_ = 1280;
    if (surface_h_ <= 0) surface_h_ = 720;

    if (!InitGlResources()) {
        LOGE("InitGlResources failed");
        HandleDetach();
        return false;
    }

    ++epoch_counter_;
    if (epoch_counter_ == 0) {
        epoch_counter_ = 1;
    }
    active_epoch_.store(epoch_counter_, std::memory_order_release);
    LOGI("Attached surface %dx%d (EGL %d.%d, epoch=%u)", surface_w_, surface_h_, major, minor, epoch_counter_);
    return true;
}

void GlRenderer::HandleDetach() {
    active_epoch_.store(0, std::memory_order_release);
    if (egl_display_ != EGL_NO_DISPLAY && egl_context_ != EGL_NO_CONTEXT && egl_surface_ != EGL_NO_SURFACE) {
        if (eglMakeCurrent(egl_display_, egl_surface_, egl_surface_, egl_context_)) {
            DestroyGlResources();
        }
    }
    DestroyEgl();
    textures_resident_.store(0, std::memory_order_relaxed);
    texture_bytes_.store(0, std::memory_order_relaxed);
    motion_valid_ = false;
    motion_read_idx_ = 0;
    fbo_w_ = 0;
    fbo_h_ = 0;
}

void GlRenderer::HandleResize(int32_t width, int32_t height) {
    surface_w_ = width;
    surface_h_ = height;
}

void GlRenderer::HandleUpload(const Task& task) {
    if (task.upload_data == nullptr) {
        return;
    }
    if (egl_context_ == EGL_NO_CONTEXT || active_epoch_.load(std::memory_order_acquire) == 0) {
        std::free(task.upload_data);
        return;
    }

    const uint32_t w = static_cast<uint32_t>(task.width);
    const uint32_t h = static_cast<uint32_t>(task.height);
    const bool is_r8 = (task.format == KZ_GPU_FMT_R8);
    const GLint internal_fmt = is_r8 ? GL_R8 : GL_RGBA8;
    const GLenum src_fmt = is_r8 ? GL_RED : GL_RGBA;
    const uint64_t bytes = static_cast<uint64_t>(w) * static_cast<uint64_t>(h) * (is_r8 ? 1ull : 4ull);

    GLuint gl_tex = 0;
    bool reuse_storage = false;
    if (const TextureEntry* existing = tex_table_.FindAndTouch(task.tex_id)) {
        gl_tex = existing->gl_handle;
        reuse_storage = (existing->width == w && existing->height == h && existing->format == task.format);
    }
    if (gl_tex == 0) {
        glGenTextures(1, &gl_tex);
    }

    glBindTexture(GL_TEXTURE_2D, gl_tex);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);

    if (reuse_storage) {
        glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, static_cast<GLsizei>(w), static_cast<GLsizei>(h), src_fmt, GL_UNSIGNED_BYTE, task.upload_data);
    } else {
        glTexImage2D(GL_TEXTURE_2D, 0, internal_fmt, static_cast<GLsizei>(w), static_cast<GLsizei>(h), 0, src_fmt, GL_UNSIGNED_BYTE, task.upload_data);
    }
    glBindTexture(GL_TEXTURE_2D, 0);
    std::free(task.upload_data);

    TextureEntry entry;
    entry.tex_id = task.tex_id;
    entry.gl_handle = gl_tex;
    entry.width = w;
    entry.height = h;
    entry.format = task.format;
    entry.bytes = bytes;

    auto evicted = tex_table_.Put(entry);
    for (const auto& victim : evicted) {
        if (victim.gl_handle != 0) {
            GLuint hdl = victim.gl_handle;
            glDeleteTextures(1, &hdl);
        }
    }

    textures_resident_.store(tex_table_.Count(), std::memory_order_relaxed);
    texture_bytes_.store(tex_table_.UsedBytes(), std::memory_order_relaxed);
    CheckGlErrors("HandleUpload");
}

void GlRenderer::HandleEvict(const std::vector<uint32_t>& ids) {
    if (egl_context_ == EGL_NO_CONTEXT) {
        return;
    }
    for (uint32_t id : ids) {
        TextureEntry removed;
        if (tex_table_.Remove(id, &removed) && removed.gl_handle != 0) {
            GLuint hdl = removed.gl_handle;
            glDeleteTextures(1, &hdl);
        }
    }
    textures_resident_.store(tex_table_.Count(), std::memory_order_relaxed);
    texture_bytes_.store(tex_table_.UsedBytes(), std::memory_order_relaxed);
}

void GlRenderer::HandleFrame(const std::vector<uint8_t>& dl_bytes) {
    if (egl_context_ == EGL_NO_CONTEXT || egl_surface_ == EGL_NO_SURFACE ||
        active_epoch_.load(std::memory_order_acquire) == 0) {
        return;
    }

    const auto t0 = std::chrono::steady_clock::now();

    DisplayList dl;
    const ParseStatus status = ParseDisplayList(dl_bytes.data(), dl_bytes.size(), dl);
    if (status != ParseStatus::Ok) {
        LOGW("ParseDisplayList failed: status=%d len=%zu", static_cast<int>(status), dl_bytes.size());
        return;
    }

    if (!EnsureFbos(dl.canvas_width, dl.canvas_height)) {
        LOGE("EnsureFbos(%ux%u) failed", dl.canvas_width, dl.canvas_height);
        return;
    }

    if ((dl.flags & kFrameFlagResetMotionBlur) != 0) {
        motion_valid_ = false;
    }

    // Refresh physical surface size in case ANativeWindow resized asynchronously.
    EGLint q_w = 0, q_h = 0;
    if (eglQuerySurface(egl_display_, egl_surface_, EGL_WIDTH, &q_w) &&
        eglQuerySurface(egl_display_, egl_surface_, EGL_HEIGHT, &q_h) &&
        q_w > 0 && q_h > 0) {
        surface_w_ = q_w;
        surface_h_ = q_h;
    }

    glDisable(GL_DEPTH_TEST);
    glDisable(GL_STENCIL_TEST);
    glDisable(GL_CULL_FACE);
    glDisable(GL_SCISSOR_TEST);
    glBindVertexArray(vao_);

    BindTarget(PassTarget::Screen, dl.canvas_width, dl.canvas_height);

    for (const Command& cmd : dl.commands) {
        switch (cmd.op) {
            case CmdOp::Clear:
                glClearColor(cmd.clear.r, cmd.clear.g, cmd.clear.b, cmd.clear.a);
                glClear(GL_COLOR_BUFFER_BIT);
                break;

            case CmdOp::BeginPass:
                BindTarget(cmd.begin_pass.target, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::EndPass:
                BindTarget(PassTarget::Screen, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::CopyPass:
                ExecuteCopyPass(cmd.copy_pass.src_target, cmd.copy_pass.dst_target, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::DrawQuad:
                ExecuteDrawQuad(cmd.draw_quad, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::BlurPass:
                ExecuteBlurPass(cmd.blur_pass, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::Transition:
                ExecuteTransition(cmd.transition, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::MotionBlur:
                ExecuteMotionBlur(cmd.motion_blur, dl.canvas_width, dl.canvas_height);
                break;

            case CmdOp::SolidOverlay:
                ExecuteSolidOverlay(cmd.overlay, dl.canvas_width, dl.canvas_height);
                break;
        }
    }

    glBindVertexArray(0);
    CheckGlErrors("HandleFrame");

    if (!eglSwapBuffers(egl_display_, egl_surface_)) {
        const EGLint err = eglGetError();
        gl_errors_.fetch_add(1, std::memory_order_relaxed);
        LOGW("eglSwapBuffers failed: 0x%x", err);
        if (err == EGL_CONTEXT_LOST || err == EGL_BAD_SURFACE || err == EGL_BAD_NATIVE_WINDOW) {
            HandleDetach();
        }
        return;
    }

    const auto t1 = std::chrono::steady_clock::now();
    const auto us = std::chrono::duration_cast<std::chrono::microseconds>(t1 - t0).count();
    last_frame_us_.store(static_cast<uint32_t>(std::max<int64_t>(0, us)), std::memory_order_relaxed);
    frames_rendered_.fetch_add(1, std::memory_order_relaxed);
}

bool GlRenderer::InitGlResources() {
    static const float kUnitQuad[8] = {
        0.0f, 0.0f,
        1.0f, 0.0f,
        0.0f, 1.0f,
        1.0f, 1.0f,
    };

    glGenVertexArrays(1, &vao_);
    glGenBuffers(1, &vbo_);
    glBindVertexArray(vao_);
    glBindBuffer(GL_ARRAY_BUFFER, vbo_);
    glBufferData(GL_ARRAY_BUFFER, sizeof(kUnitQuad), kUnitQuad, GL_STATIC_DRAW);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 2 * sizeof(float), nullptr);
    glBindVertexArray(0);
    glBindBuffer(GL_ARRAY_BUFFER, 0);

    // 1x1 opaque white fallback texture.
    const uint8_t white_px[4] = {255, 255, 255, 255};
    glGenTextures(1, &white_tex_);
    glBindTexture(GL_TEXTURE_2D, white_tex_);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, 1, 1, 0, GL_RGBA, GL_UNSIGNED_BYTE, white_px);
    glBindTexture(GL_TEXTURE_2D, 0);

    // Quad shader
    quad_prog_.prog = LinkProgram(kShaderQuadVert, kShaderQuadFrag);
    if (quad_prog_.prog == 0) return false;
    quad_prog_.uQuadSize   = glGetUniformLocation(quad_prog_.prog, "uQuadSize");
    quad_prog_.uMatRow0    = glGetUniformLocation(quad_prog_.prog, "uMatRow0");
    quad_prog_.uMatRow1    = glGetUniformLocation(quad_prog_.prog, "uMatRow1");
    quad_prog_.uCanvasSize = glGetUniformLocation(quad_prog_.prog, "uCanvasSize");
    quad_prog_.uFlipY      = glGetUniformLocation(quad_prog_.prog, "uFlipY");
    quad_prog_.uUvRect     = glGetUniformLocation(quad_prog_.prog, "uUvRect");
    quad_prog_.uTex        = glGetUniformLocation(quad_prog_.prog, "uTex");
    quad_prog_.uTint       = glGetUniformLocation(quad_prog_.prog, "uTint");
    quad_prog_.uAlpha      = glGetUniformLocation(quad_prog_.prog, "uAlpha");
    quad_prog_.uIsR8       = glGetUniformLocation(quad_prog_.prog, "uIsR8");

    // Blur shader
    blur_prog_.prog = LinkProgram(kShaderFullscreenVert, kShaderBlurFrag);
    if (blur_prog_.prog == 0) return false;
    blur_prog_.uFlipY     = glGetUniformLocation(blur_prog_.prog, "uFlipY");
    blur_prog_.uTex       = glGetUniformLocation(blur_prog_.prog, "uTex");
    blur_prog_.uDirection = glGetUniformLocation(blur_prog_.prog, "uDirection");
    blur_prog_.uRadius    = glGetUniformLocation(blur_prog_.prog, "uRadius");
    blur_prog_.uSigma     = glGetUniformLocation(blur_prog_.prog, "uSigma");

    // Transition shader
    trans_prog_.prog = LinkProgram(kShaderFullscreenVert, kShaderTransitionFrag);
    if (trans_prog_.prog == 0) return false;
    trans_prog_.uFlipY     = glGetUniformLocation(trans_prog_.prog, "uFlipY");
    trans_prog_.uPrevTex   = glGetUniformLocation(trans_prog_.prog, "uPrevTex");
    trans_prog_.uCurTex    = glGetUniformLocation(trans_prog_.prog, "uCurTex");
    trans_prog_.uMaskTex   = glGetUniformLocation(trans_prog_.prog, "uMaskTex");
    trans_prog_.uTransType = glGetUniformLocation(trans_prog_.prog, "uTransType");
    trans_prog_.uProgress  = glGetUniformLocation(trans_prog_.prog, "uProgress");
    trans_prog_.uParam0    = glGetUniformLocation(trans_prog_.prog, "uParam0");
    trans_prog_.uParam1    = glGetUniformLocation(trans_prog_.prog, "uParam1");

    // Motion blur shader
    motion_prog_.prog = LinkProgram(kShaderFullscreenVert, kShaderMotionBlurFrag);
    if (motion_prog_.prog == 0) return false;
    motion_prog_.uFlipY       = glGetUniformLocation(motion_prog_.prog, "uFlipY");
    motion_prog_.uCurTex      = glGetUniformLocation(motion_prog_.prog, "uCurTex");
    motion_prog_.uAccumTex    = glGetUniformLocation(motion_prog_.prog, "uAccumTex");
    motion_prog_.uPersistence = glGetUniformLocation(motion_prog_.prog, "uPersistence");

    // Solid/noise overlay shader (reuses quad.vert for arbitrary rects)
    solid_prog_.prog = LinkProgram(kShaderQuadVert, kShaderSolidFrag);
    if (solid_prog_.prog == 0) return false;
    solid_prog_.uQuadSize      = glGetUniformLocation(solid_prog_.prog, "uQuadSize");
    solid_prog_.uMatRow0       = glGetUniformLocation(solid_prog_.prog, "uMatRow0");
    solid_prog_.uMatRow1       = glGetUniformLocation(solid_prog_.prog, "uMatRow1");
    solid_prog_.uCanvasSize    = glGetUniformLocation(solid_prog_.prog, "uCanvasSize");
    solid_prog_.uFlipY         = glGetUniformLocation(solid_prog_.prog, "uFlipY");
    solid_prog_.uUvRect        = glGetUniformLocation(solid_prog_.prog, "uUvRect");
    solid_prog_.uColor         = glGetUniformLocation(solid_prog_.prog, "uColor");
    solid_prog_.uEnableNoise   = glGetUniformLocation(solid_prog_.prog, "uEnableNoise");
    solid_prog_.uNoiseStrength = glGetUniformLocation(solid_prog_.prog, "uNoiseStrength");
    solid_prog_.uSeed          = glGetUniformLocation(solid_prog_.prog, "uSeed");

    CheckGlErrors("InitGlResources");
    return true;
}

void GlRenderer::DestroyGlResources() {
    auto all_tex = tex_table_.ClearAll();
    for (const auto& entry : all_tex) {
        if (entry.gl_handle != 0) {
            GLuint hdl = entry.gl_handle;
            glDeleteTextures(1, &hdl);
        }
    }
    DestroyAllFbos();

    auto del_prog = [](GLuint& p) {
        if (p != 0) {
            glDeleteProgram(p);
            p = 0;
        }
    };
    del_prog(quad_prog_.prog);
    del_prog(blur_prog_.prog);
    del_prog(trans_prog_.prog);
    del_prog(motion_prog_.prog);
    del_prog(solid_prog_.prog);

    if (white_tex_ != 0) {
        glDeleteTextures(1, &white_tex_);
        white_tex_ = 0;
    }
    if (vbo_ != 0) {
        glDeleteBuffers(1, &vbo_);
        vbo_ = 0;
    }
    if (vao_ != 0) {
        glDeleteVertexArrays(1, &vao_);
        vao_ = 0;
    }
}

void GlRenderer::DestroyEgl() {
    if (egl_display_ != EGL_NO_DISPLAY) {
        eglMakeCurrent(egl_display_, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
        if (egl_surface_ != EGL_NO_SURFACE) {
            eglDestroySurface(egl_display_, egl_surface_);
            egl_surface_ = EGL_NO_SURFACE;
        }
        if (egl_context_ != EGL_NO_CONTEXT) {
            eglDestroyContext(egl_display_, egl_context_);
            egl_context_ = EGL_NO_CONTEXT;
        }
        eglTerminate(egl_display_);
        egl_display_ = EGL_NO_DISPLAY;
    }
    egl_config_ = nullptr;
    if (window_ != nullptr) {
        ANativeWindow_release(window_);
        window_ = nullptr;
    }
}

bool GlRenderer::EnsureFbos(uint32_t canvas_w, uint32_t canvas_h) {
    if (fbo_w_ == canvas_w && fbo_h_ == canvas_h && fbo_stage_.fbo != 0) {
        return true;
    }
    DestroyAllFbos();
    if (!CreateFbo(fbo_stage_, canvas_w, canvas_h) ||
        !CreateFbo(fbo_trans_prev_, canvas_w, canvas_h) ||
        !CreateFbo(fbo_scratch_a_, canvas_w, canvas_h) ||
        !CreateFbo(fbo_scratch_b_, canvas_w, canvas_h) ||
        !CreateFbo(fbo_blur_temp_, canvas_w, canvas_h) ||
        !CreateFbo(fbo_motion_[0], canvas_w, canvas_h) ||
        !CreateFbo(fbo_motion_[1], canvas_w, canvas_h)) {
        DestroyAllFbos();
        return false;
    }
    fbo_w_ = canvas_w;
    fbo_h_ = canvas_h;
    motion_valid_ = false;
    motion_read_idx_ = 0;
    return true;
}

bool GlRenderer::CreateFbo(Fbo& fbo, uint32_t w, uint32_t h) {
    glGenTextures(1, &fbo.tex);
    glBindTexture(GL_TEXTURE_2D, fbo.tex);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, static_cast<GLsizei>(w), static_cast<GLsizei>(h), 0, GL_RGBA, GL_UNSIGNED_BYTE, nullptr);
    glBindTexture(GL_TEXTURE_2D, 0);

    glGenFramebuffers(1, &fbo.fbo);
    glBindFramebuffer(GL_FRAMEBUFFER, fbo.fbo);
    glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, fbo.tex, 0);
    const GLenum status = glCheckFramebufferStatus(GL_FRAMEBUFFER);
    if (status != GL_FRAMEBUFFER_COMPLETE) {
        LOGE("FBO incomplete: 0x%x (%ux%u)", status, w, h);
        glBindFramebuffer(GL_FRAMEBUFFER, 0);
        DestroyFbo(fbo);
        return false;
    }
    glViewport(0, 0, static_cast<GLsizei>(w), static_cast<GLsizei>(h));
    glClearColor(0.0f, 0.0f, 0.0f, 0.0f);
    glClear(GL_COLOR_BUFFER_BIT);
    glBindFramebuffer(GL_FRAMEBUFFER, 0);

    fbo.w = w;
    fbo.h = h;
    return true;
}

void GlRenderer::DestroyFbo(Fbo& fbo) {
    if (fbo.fbo != 0) {
        glDeleteFramebuffers(1, &fbo.fbo);
        fbo.fbo = 0;
    }
    if (fbo.tex != 0) {
        glDeleteTextures(1, &fbo.tex);
        fbo.tex = 0;
    }
    fbo.w = 0;
    fbo.h = 0;
}

void GlRenderer::DestroyAllFbos() {
    DestroyFbo(fbo_stage_);
    DestroyFbo(fbo_trans_prev_);
    DestroyFbo(fbo_scratch_a_);
    DestroyFbo(fbo_scratch_b_);
    DestroyFbo(fbo_blur_temp_);
    DestroyFbo(fbo_motion_[0]);
    DestroyFbo(fbo_motion_[1]);
    fbo_w_ = 0;
    fbo_h_ = 0;
}

GlRenderer::Fbo* GlRenderer::ResolveFbo(PassTarget target) {
    switch (target) {
        case PassTarget::Stage:     return &fbo_stage_;
        case PassTarget::TransPrev: return &fbo_trans_prev_;
        case PassTarget::ScratchA:  return &fbo_scratch_a_;
        case PassTarget::ScratchB:  return &fbo_scratch_b_;
        case PassTarget::Screen:
        default:
            return nullptr;
    }
}

void GlRenderer::BindTarget(PassTarget target, uint32_t canvas_w, uint32_t canvas_h) {
    current_target_ = target;
    if (Fbo* fbo = ResolveFbo(target)) {
        glBindFramebuffer(GL_FRAMEBUFFER, fbo->fbo);
        glViewport(0, 0, static_cast<GLsizei>(canvas_w), static_cast<GLsizei>(canvas_h));
        current_flip_y_ = 1.0f;
    } else {
        glBindFramebuffer(GL_FRAMEBUFFER, 0);
        glViewport(0, 0, surface_w_, surface_h_);
        current_flip_y_ = -1.0f;
    }
}

void GlRenderer::ApplyBlendMode(BlendMode mode) {
    switch (mode) {
        case BlendMode::Copy:
            glDisable(GL_BLEND);
            break;
        case BlendMode::Add:
            glEnable(GL_BLEND);
            glBlendFuncSeparate(GL_SRC_ALPHA, GL_ONE, GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
            break;
        case BlendMode::Multiply:
            glEnable(GL_BLEND);
            glBlendFuncSeparate(GL_DST_COLOR, GL_ONE_MINUS_SRC_ALPHA, GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
            break;
        case BlendMode::Premul:
            glEnable(GL_BLEND);
            glBlendFuncSeparate(GL_ONE, GL_ONE_MINUS_SRC_ALPHA, GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
            break;
        case BlendMode::Normal:
        default:
            glEnable(GL_BLEND);
            glBlendFuncSeparate(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA, GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
            break;
    }
}

void GlRenderer::ExecuteDrawQuad(const DrawQuadCmd& cmd, uint32_t canvas_w, uint32_t canvas_h) {
    if (cmd.alpha <= 0.0001f || cmd.dst_w <= 0.0f || cmd.dst_h <= 0.0f) {
        return;
    }

    GLuint tex_handle = 0;
    int is_r8 = 0;
    if ((cmd.flags & kQuadFlagSourcePass) != 0) {
        const PassTarget src_pass = static_cast<PassTarget>(cmd.tex_id);
        // Prevent feedback loop when sampling the currently bound offscreen FBO.
        if (src_pass == current_target_ && current_target_ != PassTarget::Screen) {
            return;
        }
        if (Fbo* fbo = ResolveFbo(src_pass)) {
            tex_handle = fbo->tex;
        }
    } else {
        const TextureEntry* entry = tex_table_.FindAndTouch(cmd.tex_id);
        if (entry == nullptr || entry->gl_handle == 0) {
            return;
        }
        tex_handle = entry->gl_handle;
        is_r8 = (entry->format == KZ_GPU_FMT_R8) ? 1 : 0;
    }
    if (tex_handle == 0) {
        return;
    }

    const auto mat = ComputeQuadMatrix2D(cmd);
    const float tr = static_cast<float>((cmd.tint_rgba >> 24) & 0xFFu) / 255.0f;
    const float tg = static_cast<float>((cmd.tint_rgba >> 16) & 0xFFu) / 255.0f;
    const float tb = static_cast<float>((cmd.tint_rgba >> 8) & 0xFFu) / 255.0f;
    const float ta = static_cast<float>(cmd.tint_rgba & 0xFFu) / 255.0f;

    ApplyBlendMode(cmd.blend_mode);
    glUseProgram(quad_prog_.prog);
    glUniform2f(quad_prog_.uQuadSize, cmd.dst_w, cmd.dst_h);
    glUniform3f(quad_prog_.uMatRow0, mat[0], mat[1], mat[2]);
    glUniform3f(quad_prog_.uMatRow1, mat[3], mat[4], mat[5]);
    glUniform2f(quad_prog_.uCanvasSize, static_cast<float>(canvas_w), static_cast<float>(canvas_h));
    glUniform1f(quad_prog_.uFlipY, current_flip_y_);
    glUniform4f(quad_prog_.uUvRect, cmd.src_u0, cmd.src_v0, cmd.src_u1, cmd.src_v1);
    glUniform4f(quad_prog_.uTint, tr, tg, tb, ta);
    glUniform1f(quad_prog_.uAlpha, Clamp01(cmd.alpha));
    glUniform1i(quad_prog_.uIsR8, is_r8);

    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, tex_handle);
    const bool nearest = (cmd.flags & kQuadFlagNearest) != 0;
    if (nearest) {
        glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
        glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    }
    glUniform1i(quad_prog_.uTex, 0);

    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);

    if (nearest) {
        glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
        glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
    }
}

void GlRenderer::ExecuteCopyPass(PassTarget src, PassTarget dst, uint32_t canvas_w, uint32_t canvas_h) {
    if (src == dst) {
        return;
    }
    Fbo* src_fbo = ResolveFbo(src);
    if (src_fbo == nullptr || src_fbo->tex == 0) {
        return;
    }

    const PassTarget saved = current_target_;
    BindTarget(dst, canvas_w, canvas_h);

    DrawQuadCmd q{};
    q.flags = kQuadFlagSourcePass;
    q.tex_id = static_cast<uint32_t>(src);
    q.blend_mode = BlendMode::Copy;
    q.src_u0 = 0.0f; q.src_v0 = 0.0f; q.src_u1 = 1.0f; q.src_v1 = 1.0f;
    q.dst_x = 0.0f;  q.dst_y = 0.0f;
    q.dst_w = static_cast<float>(canvas_w);
    q.dst_h = static_cast<float>(canvas_h);
    q.pivot_x = q.dst_w * 0.5f;
    q.pivot_y = q.dst_h * 0.5f;
    q.scale_x = 1.0f; q.scale_y = 1.0f;
    q.alpha = 1.0f;
    q.tint_rgba = 0xFFFFFFFFu;
    ExecuteDrawQuad(q, canvas_w, canvas_h);

    BindTarget(saved, canvas_w, canvas_h);
}

void GlRenderer::RunSeparableBlur(const Fbo& src, Fbo& dst, float radius, float sigma) {
    // Pass 1: Horizontal src -> fbo_blur_temp_
    glDisable(GL_BLEND);
    glUseProgram(blur_prog_.prog);
    glUniform1f(blur_prog_.uFlipY, 1.0f);
    glUniform1f(blur_prog_.uRadius, radius);
    glUniform1f(blur_prog_.uSigma, sigma);
    glUniform1i(blur_prog_.uTex, 0);

    glBindFramebuffer(GL_FRAMEBUFFER, fbo_blur_temp_.fbo);
    glViewport(0, 0, static_cast<GLsizei>(fbo_w_), static_cast<GLsizei>(fbo_h_));
    glUniform2f(blur_prog_.uDirection, 1.0f / static_cast<float>(fbo_w_), 0.0f);
    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, src.tex);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);

    // Pass 2: Vertical fbo_blur_temp_ -> dst
    glBindFramebuffer(GL_FRAMEBUFFER, dst.fbo);
    glViewport(0, 0, static_cast<GLsizei>(fbo_w_), static_cast<GLsizei>(fbo_h_));
    glUniform2f(blur_prog_.uDirection, 0.0f, 1.0f / static_cast<float>(fbo_h_));
    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, fbo_blur_temp_.tex);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
}

void GlRenderer::ExecuteBlurPass(const BlurPassCmd& cmd, uint32_t canvas_w, uint32_t canvas_h) {
    Fbo* src = ResolveFbo(cmd.src_target);
    Fbo* dst = ResolveFbo(cmd.dst_target);
    if (src == nullptr || dst == nullptr) {
        return;
    }
    const PassTarget saved = current_target_;
    if (cmd.radius <= 0.01f) {
        if (src != dst) {
            ExecuteCopyPass(cmd.src_target, cmd.dst_target, canvas_w, canvas_h);
        }
        return;
    }
    RunSeparableBlur(*src, *dst, cmd.radius, cmd.sigma);
    BindTarget(saved, canvas_w, canvas_h);
}

void GlRenderer::ExecuteTransition(const TransitionCmd& cmd, uint32_t canvas_w, uint32_t canvas_h) {
    Fbo* prev_fbo = ResolveFbo(cmd.prev_target);
    Fbo* cur_fbo = ResolveFbo(cmd.cur_target);
    if (prev_fbo == nullptr || cur_fbo == nullptr) {
        return;
    }

    const PassTarget saved = current_target_;
    const float u = Clamp01(cmd.progress);

    GLuint prev_tex = prev_fbo->tex;
    GLuint cur_tex = cur_fbo->tex;
    int shader_type = static_cast<int>(cmd.type);

    // Blur3 (op=9 type=40, rinjin.exe CTransTexture3DBlur3 @ 0x5dce5b..0x5dceaf):
    //   prev blurs OUT with radius = max_r * u (0 -> 24)
    //   cur  blurs IN  with radius = max_r * (1 - u) (24 -> 0)
    // producing the exact native rack-focus cross-dissolve.
    if (cmd.type == TransitionType::Blur3) {
        const float max_r = (cmd.param0 > 0.01f) ? cmd.param0 : 24.0f;
        const float r_prev = max_r * u;
        const float r_cur = max_r * (1.0f - u);
        if (r_prev > 0.1f) {
            RunSeparableBlur(*prev_fbo, fbo_scratch_a_, r_prev, 0.0f);
            prev_tex = fbo_scratch_a_.tex;
        }
        if (r_cur > 0.1f) {
            RunSeparableBlur(*cur_fbo, fbo_scratch_b_, r_cur, 0.0f);
            cur_tex = fbo_scratch_b_.tex;
        }
        shader_type = static_cast<int>(TransitionType::Fade);
    }

    GLuint mask_tex = white_tex_;
    if (cmd.type == TransitionType::BitmapFade && cmd.mask_tex_id != 0) {
        if (const TextureEntry* entry = tex_table_.FindAndTouch(cmd.mask_tex_id)) {
            if (entry->gl_handle != 0) {
                mask_tex = entry->gl_handle;
            }
        }
    }

    // Guard against read-write FBO feedback loop when dst aliases prev or cur.
    Fbo* dst_fbo = ResolveFbo(cmd.dst_target);
    const bool use_temp_swap = (dst_fbo != nullptr) && (dst_fbo->tex == prev_tex || dst_fbo->tex == cur_tex);

    if (use_temp_swap) {
        glBindFramebuffer(GL_FRAMEBUFFER, fbo_blur_temp_.fbo);
        glViewport(0, 0, static_cast<GLsizei>(canvas_w), static_cast<GLsizei>(canvas_h));
        current_flip_y_ = 1.0f;
    } else {
        BindTarget(cmd.dst_target, canvas_w, canvas_h);
    }

    glDisable(GL_BLEND);
    glUseProgram(trans_prog_.prog);
    glUniform1f(trans_prog_.uFlipY, use_temp_swap ? 1.0f : current_flip_y_);
    glUniform1i(trans_prog_.uTransType, shader_type);
    glUniform1f(trans_prog_.uProgress, u);
    glUniform1f(trans_prog_.uParam0, cmd.param0);
    glUniform1f(trans_prog_.uParam1, cmd.param1);

    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, prev_tex);
    glUniform1i(trans_prog_.uPrevTex, 0);

    glActiveTexture(GL_TEXTURE1);
    glBindTexture(GL_TEXTURE_2D, cur_tex);
    glUniform1i(trans_prog_.uCurTex, 1);

    glActiveTexture(GL_TEXTURE2);
    glBindTexture(GL_TEXTURE_2D, mask_tex);
    glUniform1i(trans_prog_.uMaskTex, 2);

    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);

    if (use_temp_swap) {
        std::swap(*dst_fbo, fbo_blur_temp_);
    }
    BindTarget(saved, canvas_w, canvas_h);
}

void GlRenderer::ExecuteMotionBlur(const MotionBlurCmd& cmd, uint32_t canvas_w, uint32_t canvas_h) {
    Fbo* src_fbo = ResolveFbo(cmd.src_target);
    if (src_fbo == nullptr) {
        return;
    }

    const PassTarget saved = current_target_;
    const bool reset = (cmd.flags & kMotionBlurFlagReset) != 0;
    const bool active = (cmd.flags & kMotionBlurFlagActive) != 0;

    if (!active) {
        motion_valid_ = false;
        if (cmd.src_target != cmd.dst_target) {
            ExecuteCopyPass(cmd.src_target, cmd.dst_target, canvas_w, canvas_h);
        }
        return;
    }

    if (reset || !motion_valid_) {
        // Seed persistent accumulation buffer with current frame.
        glDisable(GL_BLEND);
        glBindFramebuffer(GL_FRAMEBUFFER, fbo_motion_[motion_read_idx_].fbo);
        glViewport(0, 0, static_cast<GLsizei>(canvas_w), static_cast<GLsizei>(canvas_h));
        glUseProgram(motion_prog_.prog);
        glUniform1f(motion_prog_.uFlipY, 1.0f);
        glUniform1f(motion_prog_.uPersistence, 0.0f);
        glActiveTexture(GL_TEXTURE0);
        glBindTexture(GL_TEXTURE_2D, src_fbo->tex);
        glUniform1i(motion_prog_.uCurTex, 0);
        glActiveTexture(GL_TEXTURE1);
        glBindTexture(GL_TEXTURE_2D, src_fbo->tex);
        glUniform1i(motion_prog_.uAccumTex, 1);
        glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);

        motion_valid_ = true;
        if (cmd.src_target != cmd.dst_target) {
            ExecuteCopyPass(cmd.src_target, cmd.dst_target, canvas_w, canvas_h);
        } else {
            BindTarget(saved, canvas_w, canvas_h);
        }
        return;
    }

    // Ping-pong accumulate: src + motion[read] -> motion[write]
    const int write_idx = 1 - motion_read_idx_;
    glDisable(GL_BLEND);
    glBindFramebuffer(GL_FRAMEBUFFER, fbo_motion_[write_idx].fbo);
    glViewport(0, 0, static_cast<GLsizei>(canvas_w), static_cast<GLsizei>(canvas_h));
    glUseProgram(motion_prog_.prog);
    glUniform1f(motion_prog_.uFlipY, 1.0f);
    glUniform1f(motion_prog_.uPersistence, std::max(0.0f, std::min(0.999f, cmd.persistence)));

    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, src_fbo->tex);
    glUniform1i(motion_prog_.uCurTex, 0);

    glActiveTexture(GL_TEXTURE1);
    glBindTexture(GL_TEXTURE_2D, fbo_motion_[motion_read_idx_].tex);
    glUniform1i(motion_prog_.uAccumTex, 1);

    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
    motion_read_idx_ = write_idx;

    // Present accumulated buffer to dst_target.
    BindTarget(cmd.dst_target, canvas_w, canvas_h);
    glDisable(GL_BLEND);
    glUseProgram(motion_prog_.prog);
    glUniform1f(motion_prog_.uFlipY, current_flip_y_);
    glUniform1f(motion_prog_.uPersistence, 0.0f);
    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, fbo_motion_[motion_read_idx_].tex);
    glUniform1i(motion_prog_.uCurTex, 0);
    glActiveTexture(GL_TEXTURE1);
    glBindTexture(GL_TEXTURE_2D, fbo_motion_[motion_read_idx_].tex);
    glUniform1i(motion_prog_.uAccumTex, 1);
    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);

    BindTarget(saved, canvas_w, canvas_h);
}

void GlRenderer::ExecuteSolidOverlay(const SolidOverlayCmd& cmd, uint32_t canvas_w, uint32_t canvas_h) {
    if (cmd.a <= 0.0001f || cmd.dst_w <= 0.0f || cmd.dst_h <= 0.0f) {
        return;
    }
    ApplyBlendMode(cmd.blend_mode);
    glUseProgram(solid_prog_.prog);
    glUniform2f(solid_prog_.uQuadSize, cmd.dst_w, cmd.dst_h);
    glUniform3f(solid_prog_.uMatRow0, 1.0f, 0.0f, cmd.dst_x);
    glUniform3f(solid_prog_.uMatRow1, 0.0f, 1.0f, cmd.dst_y);
    glUniform2f(solid_prog_.uCanvasSize, static_cast<float>(canvas_w), static_cast<float>(canvas_h));
    glUniform1f(solid_prog_.uFlipY, current_flip_y_);
    glUniform4f(solid_prog_.uUvRect, 0.0f, 0.0f, 1.0f, 1.0f);
    glUniform4f(solid_prog_.uColor, cmd.r, cmd.g, cmd.b, Clamp01(cmd.a));
    glUniform1i(solid_prog_.uEnableNoise, (cmd.flags & kOverlayFlagNoise) != 0 ? 1 : 0);
    glUniform1f(solid_prog_.uNoiseStrength, Clamp01(cmd.noise_strength));
    glUniform1f(solid_prog_.uSeed, cmd.seed);

    glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
}

GLuint GlRenderer::CompileShader(GLenum type, const char* src) {
    GLuint sh = glCreateShader(type);
    if (sh == 0) {
        return 0;
    }
    glShaderSource(sh, 1, &src, nullptr);
    glCompileShader(sh);
    GLint ok = GL_FALSE;
    glGetShaderiv(sh, GL_COMPILE_STATUS, &ok);
    if (ok != GL_TRUE) {
        char log[1024];
        GLsizei len = 0;
        glGetShaderInfoLog(sh, sizeof(log) - 1, &len, log);
        log[len] = '\0';
        LOGE("Shader compile failed (type=0x%x): %s", type, log);
        glDeleteShader(sh);
        return 0;
    }
    return sh;
}

GLuint GlRenderer::LinkProgram(const char* vs_src, const char* fs_src) {
    GLuint vs = CompileShader(GL_VERTEX_SHADER, vs_src);
    if (vs == 0) return 0;
    GLuint fs = CompileShader(GL_FRAGMENT_SHADER, fs_src);
    if (fs == 0) {
        glDeleteShader(vs);
        return 0;
    }
    GLuint prog = glCreateProgram();
    glAttachShader(prog, vs);
    glAttachShader(prog, fs);
    glLinkProgram(prog);
    glDeleteShader(vs);
    glDeleteShader(fs);

    GLint ok = GL_FALSE;
    glGetProgramiv(prog, GL_LINK_STATUS, &ok);
    if (ok != GL_TRUE) {
        char log[1024];
        GLsizei len = 0;
        glGetProgramInfoLog(prog, sizeof(log) - 1, &len, log);
        log[len] = '\0';
        LOGE("Program link failed: %s", log);
        glDeleteProgram(prog);
        return 0;
    }
    return prog;
}

void GlRenderer::CheckGlErrors(const char* where) {
    GLenum err = GL_NO_ERROR;
    while ((err = glGetError()) != GL_NO_ERROR) {
        gl_errors_.fetch_add(1, std::memory_order_relaxed);
        LOGW("GL error 0x%x in %s", err, where);
    }
}

} // namespace kizunagpu
