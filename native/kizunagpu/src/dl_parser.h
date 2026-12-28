#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <vector>

namespace kizunagpu {

constexpr uint16_t kDlVersion = 1;
constexpr size_t kDlHeaderSize = 24;
constexpr size_t kCmdHeaderSize = 8;

constexpr uint16_t kFrameFlagResetMotionBlur = 1u << 0;

constexpr uint16_t kQuadFlagSourcePass = 1u << 0;
constexpr uint16_t kQuadFlagNearest    = 1u << 1;

constexpr uint16_t kMotionBlurFlagReset  = 1u << 0;
constexpr uint16_t kMotionBlurFlagActive = 1u << 1;

constexpr uint16_t kOverlayFlagNoise = 1u << 0;

enum class PixelFormat : uint32_t {
    RGBA8 = 0,
    R8    = 1,
};

enum class BlendMode : uint32_t {
    Normal   = 0,
    Add      = 1,
    Multiply = 2,
    Copy     = 3,
    Premul   = 4,
};

enum class PassTarget : uint32_t {
    Stage     = 0,
    TransPrev = 1,
    Screen    = 2,
    ScratchA  = 3,
    ScratchB  = 4,
};

enum class TransitionType : uint32_t {
    None       = 0,
    Fade       = 1,
    BitmapFade = 2,
    Blur3      = 40,
    Zoom3      = 53,
    Zyami      = 54,
};

enum class CmdOp : uint16_t {
    Clear        = 1,
    BeginPass    = 2,
    EndPass      = 3,
    CopyPass     = 4,
    DrawQuad     = 5,
    BlurPass     = 6,
    Transition   = 7,
    MotionBlur   = 8,
    SolidOverlay = 9,
};

struct ClearCmd {
    float r = 0.0f, g = 0.0f, b = 0.0f, a = 1.0f;
};

struct BeginPassCmd {
    PassTarget target = PassTarget::Stage;
};

struct CopyPassCmd {
    PassTarget src_target = PassTarget::Stage;
    PassTarget dst_target = PassTarget::Screen;
};

struct DrawQuadCmd {
    uint16_t flags = 0;
    uint32_t tex_id = 0;
    BlendMode blend_mode = BlendMode::Normal;
    float src_u0 = 0.0f, src_v0 = 0.0f, src_u1 = 1.0f, src_v1 = 1.0f;
    float dst_x = 0.0f, dst_y = 0.0f, dst_w = 0.0f, dst_h = 0.0f;
    float pivot_x = 0.0f, pivot_y = 0.0f;
    float scale_x = 1.0f, scale_y = 1.0f;
    float rot_rad = 0.0f;
    float alpha = 1.0f;
    uint32_t tint_rgba = 0xFFFFFFFFu;
};

struct BlurPassCmd {
    PassTarget src_target = PassTarget::ScratchA;
    PassTarget dst_target = PassTarget::ScratchA;
    float radius = 0.0f;
    float sigma = 0.0f;
};

struct TransitionCmd {
    TransitionType type = TransitionType::Fade;
    PassTarget prev_target = PassTarget::TransPrev;
    PassTarget cur_target = PassTarget::Stage;
    PassTarget dst_target = PassTarget::Stage;
    uint32_t mask_tex_id = 0;
    float progress = 0.0f;
    float param0 = 0.0f;
    float param1 = 0.0f;
};

struct MotionBlurCmd {
    uint16_t flags = 0;
    PassTarget src_target = PassTarget::Stage;
    PassTarget dst_target = PassTarget::Screen;
    float persistence = 0.0f;
    uint32_t passes = 1;
    float pass_alpha = 0.0f;
};

struct SolidOverlayCmd {
    uint16_t flags = 0;
    BlendMode blend_mode = BlendMode::Normal;
    float dst_x = 0.0f, dst_y = 0.0f, dst_w = 0.0f, dst_h = 0.0f;
    float r = 0.0f, g = 0.0f, b = 0.0f, a = 0.0f;
    float noise_strength = 0.0f;
    float seed = 0.0f;
};

struct Command {
    CmdOp op = CmdOp::Clear;
    uint16_t flags = 0;
    ClearCmd clear;
    BeginPassCmd begin_pass;
    CopyPassCmd copy_pass;
    DrawQuadCmd draw_quad;
    BlurPassCmd blur_pass;
    TransitionCmd transition;
    MotionBlurCmd motion_blur;
    SolidOverlayCmd overlay;
};

struct DisplayList {
    uint16_t version = 0;
    uint16_t flags = 0;
    uint32_t canvas_width = 0;
    uint32_t canvas_height = 0;
    std::vector<Command> commands;
};

enum class ParseStatus : int32_t {
    Ok                = 0,
    ShortStream       = 1,
    BadMagic          = 2,
    UnsupportedVer    = 3,
    InvalidDimensions = 4,
    TruncatedCmd      = 5,
    BadPayloadLen     = 6,
    UnknownOp         = 7,
    TrailingBytes     = 8,
    NullInput         = 9,
};

ParseStatus ParseDisplayList(const uint8_t* data, size_t len, DisplayList& out);

// Returns row-major 2x3 affine matrix [a, b, tx, c, d, ty] matching Go core.GpuQuadMatrix2D.
std::array<float, 6> ComputeQuadMatrix2D(const DrawQuadCmd& cmd);

// Transforms a local quad coordinate (lx, ly) using ComputeQuadMatrix2D.
std::array<float, 2> TransformQuadPoint(const DrawQuadCmd& cmd, float lx, float ly);

} // namespace kizunagpu
