#include "dl_parser.h"

#include <cmath>
#include <cstring>

namespace kizunagpu {
namespace {

constexpr uint32_t kPayloadClear        = 16;
constexpr uint32_t kPayloadBeginPass    = 8;
constexpr uint32_t kPayloadEndPass      = 0;
constexpr uint32_t kPayloadCopyPass     = 8;
constexpr uint32_t kPayloadDrawQuad     = 68;
constexpr uint32_t kPayloadBlurPass     = 16;
constexpr uint32_t kPayloadTransition   = 36;
constexpr uint32_t kPayloadMotionBlur   = 20;
constexpr uint32_t kPayloadSolidOverlay = 44;

inline uint16_t ReadU16LE(const uint8_t* p) {
    return static_cast<uint16_t>(p[0]) | (static_cast<uint16_t>(p[1]) << 8);
}

inline uint32_t ReadU32LE(const uint8_t* p) {
    return static_cast<uint32_t>(p[0]) |
           (static_cast<uint32_t>(p[1]) << 8) |
           (static_cast<uint32_t>(p[2]) << 16) |
           (static_cast<uint32_t>(p[3]) << 24);
}

inline float ReadF32LE(const uint8_t* p) {
    const uint32_t bits = ReadU32LE(p);
    float v = 0.0f;
    std::memcpy(&v, &bits, sizeof(v));
    return v;
}

} // namespace

ParseStatus ParseDisplayList(const uint8_t* data, size_t len, DisplayList& out) {
    out = DisplayList{};
    if (data == nullptr) {
        return ParseStatus::NullInput;
    }
    if (len < kDlHeaderSize) {
        return ParseStatus::ShortStream;
    }
    if (data[0] != 'K' || data[1] != 'Z' || data[2] != 'D' || data[3] != 'L') {
        return ParseStatus::BadMagic;
    }
    out.version = ReadU16LE(data + 4);
    if (out.version != kDlVersion) {
        return ParseStatus::UnsupportedVer;
    }
    out.flags = ReadU16LE(data + 6);
    out.canvas_width = ReadU32LE(data + 8);
    out.canvas_height = ReadU32LE(data + 12);
    if (out.canvas_width == 0 || out.canvas_height == 0) {
        return ParseStatus::InvalidDimensions;
    }
    const uint32_t cmd_count = ReadU32LE(data + 16);
    const size_t max_possible = (len - kDlHeaderSize) / kCmdHeaderSize;
    if (cmd_count > max_possible) {
        return ParseStatus::TruncatedCmd;
    }

    out.commands.reserve(cmd_count);
    size_t off = kDlHeaderSize;
    for (uint32_t i = 0; i < cmd_count; ++i) {
        if (off + kCmdHeaderSize > len) {
            return ParseStatus::TruncatedCmd;
        }
        const uint16_t raw_op = ReadU16LE(data + off);
        const uint16_t flags = ReadU16LE(data + off + 2);
        const uint32_t payload_len = ReadU32LE(data + off + 4);
        off += kCmdHeaderSize;
        if (payload_len > len - off) {
            return ParseStatus::TruncatedCmd;
        }
        const uint8_t* p = data + off;
        off += payload_len;

        Command cmd{};
        cmd.op = static_cast<CmdOp>(raw_op);
        cmd.flags = flags;

        switch (cmd.op) {
            case CmdOp::Clear:
                if (payload_len != kPayloadClear) return ParseStatus::BadPayloadLen;
                cmd.clear.r = ReadF32LE(p + 0);
                cmd.clear.g = ReadF32LE(p + 4);
                cmd.clear.b = ReadF32LE(p + 8);
                cmd.clear.a = ReadF32LE(p + 12);
                break;

            case CmdOp::BeginPass:
                if (payload_len != kPayloadBeginPass) return ParseStatus::BadPayloadLen;
                cmd.begin_pass.target = static_cast<PassTarget>(ReadU32LE(p + 0));
                break;

            case CmdOp::EndPass:
                if (payload_len != kPayloadEndPass) return ParseStatus::BadPayloadLen;
                break;

            case CmdOp::CopyPass:
                if (payload_len != kPayloadCopyPass) return ParseStatus::BadPayloadLen;
                cmd.copy_pass.src_target = static_cast<PassTarget>(ReadU32LE(p + 0));
                cmd.copy_pass.dst_target = static_cast<PassTarget>(ReadU32LE(p + 4));
                break;

            case CmdOp::DrawQuad:
                if (payload_len != kPayloadDrawQuad) return ParseStatus::BadPayloadLen;
                cmd.draw_quad.flags      = flags;
                cmd.draw_quad.tex_id     = ReadU32LE(p + 0);
                cmd.draw_quad.blend_mode = static_cast<BlendMode>(ReadU32LE(p + 4));
                cmd.draw_quad.src_u0     = ReadF32LE(p + 8);
                cmd.draw_quad.src_v0     = ReadF32LE(p + 12);
                cmd.draw_quad.src_u1     = ReadF32LE(p + 16);
                cmd.draw_quad.src_v1     = ReadF32LE(p + 20);
                cmd.draw_quad.dst_x      = ReadF32LE(p + 24);
                cmd.draw_quad.dst_y      = ReadF32LE(p + 28);
                cmd.draw_quad.dst_w      = ReadF32LE(p + 32);
                cmd.draw_quad.dst_h      = ReadF32LE(p + 36);
                cmd.draw_quad.pivot_x    = ReadF32LE(p + 40);
                cmd.draw_quad.pivot_y    = ReadF32LE(p + 44);
                cmd.draw_quad.scale_x    = ReadF32LE(p + 48);
                cmd.draw_quad.scale_y    = ReadF32LE(p + 52);
                cmd.draw_quad.rot_rad    = ReadF32LE(p + 56);
                cmd.draw_quad.alpha      = ReadF32LE(p + 60);
                cmd.draw_quad.tint_rgba  = ReadU32LE(p + 64);
                break;

            case CmdOp::BlurPass:
                if (payload_len != kPayloadBlurPass) return ParseStatus::BadPayloadLen;
                cmd.blur_pass.src_target = static_cast<PassTarget>(ReadU32LE(p + 0));
                cmd.blur_pass.dst_target = static_cast<PassTarget>(ReadU32LE(p + 4));
                cmd.blur_pass.radius     = ReadF32LE(p + 8);
                cmd.blur_pass.sigma      = ReadF32LE(p + 12);
                break;

            case CmdOp::Transition:
                if (payload_len != kPayloadTransition) return ParseStatus::BadPayloadLen;
                cmd.transition.type        = static_cast<TransitionType>(ReadU32LE(p + 0));
                cmd.transition.prev_target = static_cast<PassTarget>(ReadU32LE(p + 4));
                cmd.transition.cur_target  = static_cast<PassTarget>(ReadU32LE(p + 8));
                cmd.transition.dst_target  = static_cast<PassTarget>(ReadU32LE(p + 12));
                cmd.transition.mask_tex_id = ReadU32LE(p + 16);
                cmd.transition.progress    = ReadF32LE(p + 20);
                cmd.transition.param0      = ReadF32LE(p + 24);
                cmd.transition.param1      = ReadF32LE(p + 28);
                break;

            case CmdOp::MotionBlur:
                if (payload_len != kPayloadMotionBlur) return ParseStatus::BadPayloadLen;
                cmd.motion_blur.flags       = flags;
                cmd.motion_blur.src_target  = static_cast<PassTarget>(ReadU32LE(p + 0));
                cmd.motion_blur.dst_target  = static_cast<PassTarget>(ReadU32LE(p + 4));
                cmd.motion_blur.persistence = ReadF32LE(p + 8);
                cmd.motion_blur.passes      = ReadU32LE(p + 12);
                cmd.motion_blur.pass_alpha  = ReadF32LE(p + 16);
                break;

            case CmdOp::SolidOverlay:
                if (payload_len != kPayloadSolidOverlay) return ParseStatus::BadPayloadLen;
                cmd.overlay.flags          = flags;
                cmd.overlay.blend_mode     = static_cast<BlendMode>(ReadU32LE(p + 0));
                cmd.overlay.dst_x          = ReadF32LE(p + 4);
                cmd.overlay.dst_y          = ReadF32LE(p + 8);
                cmd.overlay.dst_w          = ReadF32LE(p + 12);
                cmd.overlay.dst_h          = ReadF32LE(p + 16);
                cmd.overlay.r              = ReadF32LE(p + 20);
                cmd.overlay.g              = ReadF32LE(p + 24);
                cmd.overlay.b              = ReadF32LE(p + 28);
                cmd.overlay.a              = ReadF32LE(p + 32);
                cmd.overlay.noise_strength = ReadF32LE(p + 36);
                cmd.overlay.seed           = ReadF32LE(p + 40);
                break;

            default:
                return ParseStatus::UnknownOp;
        }
        out.commands.push_back(cmd);
    }
    if (off != len) {
        return ParseStatus::TrailingBytes;
    }
    return ParseStatus::Ok;
}

std::array<float, 6> ComputeQuadMatrix2D(const DrawQuadCmd& cmd) {
    const float cos_r = std::cos(cmd.rot_rad);
    const float sin_r = std::sin(cmd.rot_rad);
    const float a = cos_r * cmd.scale_x;
    const float b = -sin_r * cmd.scale_y;
    const float c = sin_r * cmd.scale_x;
    const float d = cos_r * cmd.scale_y;
    const float tx = cmd.dst_x + cmd.pivot_x - (a * cmd.pivot_x + b * cmd.pivot_y);
    const float ty = cmd.dst_y + cmd.pivot_y - (c * cmd.pivot_x + d * cmd.pivot_y);
    return {a, b, tx, c, d, ty};
}

std::array<float, 2> TransformQuadPoint(const DrawQuadCmd& cmd, float lx, float ly) {
    const auto m = ComputeQuadMatrix2D(cmd);
    return {
        m[0] * lx + m[1] * ly + m[2],
        m[3] * lx + m[4] * ly + m[5],
    };
}

} // namespace kizunagpu
