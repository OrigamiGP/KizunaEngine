#include "dl_parser.h"
#include "texture_lru.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>

namespace {

int g_failures = 0;

#define EXPECT_TRUE(cond)                                                              \
    do {                                                                               \
        if (!(cond)) {                                                                 \
            std::fprintf(stderr, "FAIL %s:%d: %s\n", __FILE__, __LINE__, #cond);       \
            ++g_failures;                                                              \
        }                                                                              \
    } while (0)

#define EXPECT_EQ(a, b)                                                                \
    do {                                                                               \
        if (!((a) == (b))) {                                                           \
            std::fprintf(stderr, "FAIL %s:%d: %s != %s\n", __FILE__, __LINE__, #a, #b);\
            ++g_failures;                                                              \
        }                                                                              \
    } while (0)

#define EXPECT_NEAR(a, b, eps)                                                         \
    do {                                                                               \
        if (std::fabs((a) - (b)) > (eps)) {                                            \
            std::fprintf(stderr, "FAIL %s:%d: |%f - %f| > %f\n",                       \
                         __FILE__, __LINE__, static_cast<double>(a),                   \
                         static_cast<double>(b), static_cast<double>(eps));            \
            ++g_failures;                                                              \
        }                                                                              \
    } while (0)

class TestEncoder {
public:
    void Begin(uint32_t w, uint32_t h, uint16_t flags) {
        buf_.clear();
        cmd_count_ = 0;
        buf_.push_back('K');
        buf_.push_back('Z');
        buf_.push_back('D');
        buf_.push_back('L');
        PushU16(kizunagpu::kDlVersion);
        PushU16(flags);
        PushU32(w);
        PushU32(h);
        PushU32(0); // cmd_count patched in Finish()
        PushU32(0); // reserved
    }

    void PushCmdHeader(kizunagpu::CmdOp op, uint16_t flags, uint32_t payload_len) {
        PushU16(static_cast<uint16_t>(op));
        PushU16(flags);
        PushU32(payload_len);
        ++cmd_count_;
    }

    void PushU16(uint16_t v) {
        buf_.push_back(static_cast<uint8_t>(v & 0xFFu));
        buf_.push_back(static_cast<uint8_t>((v >> 8) & 0xFFu));
    }

    void PushU32(uint32_t v) {
        buf_.push_back(static_cast<uint8_t>(v & 0xFFu));
        buf_.push_back(static_cast<uint8_t>((v >> 8) & 0xFFu));
        buf_.push_back(static_cast<uint8_t>((v >> 16) & 0xFFu));
        buf_.push_back(static_cast<uint8_t>((v >> 24) & 0xFFu));
    }

    void PushF32(float f) {
        uint32_t bits = 0;
        std::memcpy(&bits, &f, sizeof(bits));
        PushU32(bits);
    }

    std::vector<uint8_t> Finish() {
        buf_[16] = static_cast<uint8_t>(cmd_count_ & 0xFFu);
        buf_[17] = static_cast<uint8_t>((cmd_count_ >> 8) & 0xFFu);
        buf_[18] = static_cast<uint8_t>((cmd_count_ >> 16) & 0xFFu);
        buf_[19] = static_cast<uint8_t>((cmd_count_ >> 24) & 0xFFu);
        return buf_;
    }

private:
    std::vector<uint8_t> buf_;
    uint32_t cmd_count_ = 0;
};

void TestParseAllNineCommands() {
    using namespace kizunagpu;

    TestEncoder enc;
    enc.Begin(1280, 720, kFrameFlagResetMotionBlur);

    // 1. Clear
    enc.PushCmdHeader(CmdOp::Clear, 0, 16);
    enc.PushF32(0.1f); enc.PushF32(0.2f); enc.PushF32(0.3f); enc.PushF32(1.0f);

    // 2. BeginPass
    enc.PushCmdHeader(CmdOp::BeginPass, 0, 8);
    enc.PushU32(static_cast<uint32_t>(PassTarget::ScratchA));
    enc.PushU32(0);

    // 3. DrawQuad
    enc.PushCmdHeader(CmdOp::DrawQuad, kQuadFlagNearest, 68);
    enc.PushU32(42);
    enc.PushU32(static_cast<uint32_t>(BlendMode::Add));
    enc.PushF32(0.1f); enc.PushF32(0.2f); enc.PushF32(0.9f); enc.PushF32(0.8f);
    enc.PushF32(100.0f); enc.PushF32(50.0f); enc.PushF32(640.0f); enc.PushF32(480.0f);
    enc.PushF32(123.0f); enc.PushF32(77.0f);
    enc.PushF32(1.75f); enc.PushF32(-1.25f);
    enc.PushF32(0.5235988f);
    enc.PushF32(0.65f);
    enc.PushU32(0xFFEEDD88u);

    // 4. BlurPass
    enc.PushCmdHeader(CmdOp::BlurPass, 0, 16);
    enc.PushU32(static_cast<uint32_t>(PassTarget::ScratchA));
    enc.PushU32(static_cast<uint32_t>(PassTarget::ScratchA));
    enc.PushF32(10.0f);
    enc.PushF32(4.0f);

    // 5. EndPass
    enc.PushCmdHeader(CmdOp::EndPass, 0, 0);

    // 6. CopyPass
    enc.PushCmdHeader(CmdOp::CopyPass, 0, 8);
    enc.PushU32(static_cast<uint32_t>(PassTarget::Stage));
    enc.PushU32(static_cast<uint32_t>(PassTarget::TransPrev));

    // 7. Transition (Zoom3 = 53)
    enc.PushCmdHeader(CmdOp::Transition, 0, 36);
    enc.PushU32(static_cast<uint32_t>(TransitionType::Zoom3));
    enc.PushU32(static_cast<uint32_t>(PassTarget::TransPrev));
    enc.PushU32(static_cast<uint32_t>(PassTarget::Stage));
    enc.PushU32(static_cast<uint32_t>(PassTarget::Stage));
    enc.PushU32(105);
    enc.PushF32(0.5f);
    enc.PushF32(0.5f);
    enc.PushF32(17.0f);
    enc.PushU32(0);

    // 8. MotionBlur
    enc.PushCmdHeader(CmdOp::MotionBlur, kMotionBlurFlagActive | kMotionBlurFlagReset, 20);
    enc.PushU32(static_cast<uint32_t>(PassTarget::Stage));
    enc.PushU32(static_cast<uint32_t>(PassTarget::Screen));
    enc.PushF32(0.77542f);
    enc.PushU32(3);
    enc.PushF32(100.0f / 255.0f);

    // 9. SolidOverlay
    enc.PushCmdHeader(CmdOp::SolidOverlay, kOverlayFlagNoise, 44);
    enc.PushU32(static_cast<uint32_t>(BlendMode::Multiply));
    enc.PushF32(10.0f); enc.PushF32(20.0f); enc.PushF32(1260.0f); enc.PushF32(700.0f);
    enc.PushF32(1.0f); enc.PushF32(0.8f); enc.PushF32(0.6f); enc.PushF32(0.4f);
    enc.PushF32(0.35f);
    enc.PushF32(99.5f);

    const auto bytes = enc.Finish();
    DisplayList dl;
    EXPECT_EQ(ParseDisplayList(bytes.data(), bytes.size(), dl), ParseStatus::Ok);
    EXPECT_EQ(dl.version, kDlVersion);
    EXPECT_EQ(dl.flags, kFrameFlagResetMotionBlur);
    EXPECT_EQ(dl.canvas_width, 1280u);
    EXPECT_EQ(dl.canvas_height, 720u);
    EXPECT_EQ(dl.commands.size(), 9u);

    EXPECT_EQ(dl.commands[0].op, CmdOp::Clear);
    EXPECT_NEAR(dl.commands[0].clear.b, 0.3f, 1e-6f);

    EXPECT_EQ(dl.commands[1].op, CmdOp::BeginPass);
    EXPECT_EQ(dl.commands[1].begin_pass.target, PassTarget::ScratchA);

    const auto& q = dl.commands[2].draw_quad;
    EXPECT_EQ(dl.commands[2].op, CmdOp::DrawQuad);
    EXPECT_EQ(q.flags, kQuadFlagNearest);
    EXPECT_EQ(q.tex_id, 42u);
    EXPECT_EQ(q.blend_mode, BlendMode::Add);
    EXPECT_NEAR(q.pivot_x, 123.0f, 1e-6f);
    EXPECT_NEAR(q.scale_y, -1.25f, 1e-6f);
    EXPECT_EQ(q.tint_rgba, 0xFFEEDD88u);

    EXPECT_EQ(dl.commands[3].op, CmdOp::BlurPass);
    EXPECT_NEAR(dl.commands[3].blur_pass.radius, 10.0f, 1e-6f);
    EXPECT_NEAR(dl.commands[3].blur_pass.sigma, 4.0f, 1e-6f);

    EXPECT_EQ(dl.commands[4].op, CmdOp::EndPass);
    EXPECT_EQ(dl.commands[5].op, CmdOp::CopyPass);
    EXPECT_EQ(dl.commands[5].copy_pass.dst_target, PassTarget::TransPrev);

    EXPECT_EQ(dl.commands[6].op, CmdOp::Transition);
    EXPECT_EQ(dl.commands[6].transition.type, TransitionType::Zoom3);
    EXPECT_EQ(dl.commands[6].transition.mask_tex_id, 105u);
    EXPECT_NEAR(dl.commands[6].transition.progress, 0.5f, 1e-6f);

    EXPECT_EQ(dl.commands[7].op, CmdOp::MotionBlur);
    EXPECT_EQ(dl.commands[7].motion_blur.flags, kMotionBlurFlagActive | kMotionBlurFlagReset);
    EXPECT_NEAR(dl.commands[7].motion_blur.persistence, 0.77542f, 1e-6f);

    EXPECT_EQ(dl.commands[8].op, CmdOp::SolidOverlay);
    EXPECT_EQ(dl.commands[8].overlay.flags, kOverlayFlagNoise);
    EXPECT_EQ(dl.commands[8].overlay.blend_mode, BlendMode::Multiply);
    EXPECT_NEAR(dl.commands[8].overlay.seed, 99.5f, 1e-6f);
}

void TestParseMalformedStreams() {
    using namespace kizunagpu;

    DisplayList dl;
    EXPECT_EQ(ParseDisplayList(nullptr, 100, dl), ParseStatus::NullInput);

    TestEncoder enc;
    enc.Begin(1280, 720, 0);
    enc.PushCmdHeader(CmdOp::Clear, 0, 16);
    enc.PushF32(0); enc.PushF32(0); enc.PushF32(0); enc.PushF32(1);
    const auto valid = enc.Finish();

    // Short header
    EXPECT_EQ(ParseDisplayList(valid.data(), 10, dl), ParseStatus::ShortStream);

    // Bad magic
    {
        auto bad = valid;
        bad[0] = 'X';
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::BadMagic);
    }
    // Unsupported version
    {
        auto bad = valid;
        bad[4] = 99;
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::UnsupportedVer);
    }
    // Zero canvas dimension
    {
        auto bad = valid;
        bad[8] = bad[9] = bad[10] = bad[11] = 0;
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::InvalidDimensions);
    }
    // Truncated payload
    EXPECT_EQ(ParseDisplayList(valid.data(), valid.size() - 3, dl), ParseStatus::TruncatedCmd);

    // Wrong payload size
    {
        auto bad = valid;
        bad[kDlHeaderSize + 4] = 12;
        bad.resize(bad.size() - 4);
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::BadPayloadLen);
    }
    // Unknown opcode
    {
        auto bad = valid;
        bad[kDlHeaderSize] = 0xE7;
        bad[kDlHeaderSize + 1] = 0x03; // 999
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::UnknownOp);
    }
    // Trailing garbage
    {
        auto bad = valid;
        bad.push_back(0xDE);
        bad.push_back(0xAD);
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::TrailingBytes);
    }
    // Inflated command count (overflow/OOM guard)
    {
        auto bad = valid;
        bad[16] = 0xFF; bad[17] = 0xFF; bad[18] = 0xFF; bad[19] = 0x7F;
        EXPECT_EQ(ParseDisplayList(bad.data(), bad.size(), dl), ParseStatus::TruncatedCmd);
    }
}

void TestAffineMatrixParityWithGo() {
    using namespace kizunagpu;

    // Identity
    DrawQuadCmd q{};
    q.dst_x = 100.0f; q.dst_y = 50.0f; q.dst_w = 200.0f; q.dst_h = 100.0f;
    q.pivot_x = 100.0f; q.pivot_y = 50.0f;
    q.scale_x = 1.0f; q.scale_y = 1.0f;
    auto p0 = TransformQuadPoint(q, 0.0f, 0.0f);
    auto p1 = TransformQuadPoint(q, 200.0f, 100.0f);
    EXPECT_NEAR(p0[0], 100.0f, 1e-4f);
    EXPECT_NEAR(p0[1], 50.0f, 1e-4f);
    EXPECT_NEAR(p1[0], 300.0f, 1e-4f);
    EXPECT_NEAR(p1[1], 150.0f, 1e-4f);

    // Center 2x scale keeps center fixed at (200, 100).
    q.scale_x = 2.0f; q.scale_y = 2.0f;
    auto pc = TransformQuadPoint(q, 100.0f, 50.0f);
    auto ptl = TransformQuadPoint(q, 0.0f, 0.0f);
    EXPECT_NEAR(pc[0], 200.0f, 1e-4f);
    EXPECT_NEAR(pc[1], 100.0f, 1e-4f);
    EXPECT_NEAR(ptl[0], 0.0f, 1e-4f);
    EXPECT_NEAR(ptl[1], 0.0f, 1e-4f);

    // Custom op=15 pivot (20, 10) with +90 deg CW rotation in Y-down space.
    DrawQuadCmd qrot{};
    qrot.dst_x = 100.0f; qrot.dst_y = 50.0f; qrot.dst_w = 200.0f; qrot.dst_h = 100.0f;
    qrot.pivot_x = 20.0f; qrot.pivot_y = 10.0f;
    qrot.scale_x = 1.0f; qrot.scale_y = 1.0f;
    qrot.rot_rad = 1.57079632679f; // pi/2
    auto pp = TransformQuadPoint(qrot, 20.0f, 10.0f);
    auto pr = TransformQuadPoint(qrot, 30.0f, 10.0f);
    EXPECT_NEAR(pp[0], 120.0f, 1e-4f);
    EXPECT_NEAR(pp[1], 60.0f, 1e-4f);
    EXPECT_NEAR(pr[0], 120.0f, 1e-4f);
    EXPECT_NEAR(pr[1], 70.0f, 1e-4f);

    // Horizontal mirror flip around center.
    DrawQuadCmd qflip{};
    qflip.dst_x = 100.0f; qflip.dst_y = 50.0f; qflip.dst_w = 200.0f; qflip.dst_h = 100.0f;
    qflip.pivot_x = 100.0f; qflip.pivot_y = 50.0f;
    qflip.scale_x = -1.0f; qflip.scale_y = 1.0f;
    auto pf = TransformQuadPoint(qflip, 0.0f, 0.0f);
    EXPECT_NEAR(pf[0], 300.0f, 1e-4f);
    EXPECT_NEAR(pf[1], 50.0f, 1e-4f);
}

void TestTextureLruTable() {
    using namespace kizunagpu;

    TextureLruTable lru(1024);

    // Ignore tex_id == 0.
    EXPECT_TRUE(lru.Put(TextureEntry{0, 1, 16, 16, 0, 512}).empty());
    EXPECT_EQ(lru.Count(), 0u);

    // Insert 2 x 512B textures -> fits exactly in 1024B budget.
    EXPECT_TRUE(lru.Put(TextureEntry{1, 101, 16, 8, 0, 512}).empty());
    EXPECT_TRUE(lru.Put(TextureEntry{2, 102, 16, 8, 0, 512}).empty());
    EXPECT_EQ(lru.Count(), 2u);
    EXPECT_EQ(lru.UsedBytes(), 1024u);

    // Touch tex 1 -> makes tex 2 LRU.
    const auto* e1 = lru.FindAndTouch(1);
    EXPECT_TRUE(e1 != nullptr && e1->gl_handle == 101u);

    // Insert tex 3 (512B) -> must evict tex 2 (gl_handle 102).
    auto ev = lru.Put(TextureEntry{3, 103, 16, 8, 0, 512});
    EXPECT_EQ(ev.size(), 1u);
    EXPECT_EQ(ev[0].tex_id, 2u);
    EXPECT_EQ(ev[0].gl_handle, 102u);
    EXPECT_EQ(lru.Count(), 2u);
    EXPECT_EQ(lru.UsedBytes(), 1024u);
    EXPECT_TRUE(lru.FindAndTouch(2) == nullptr);

    // Update tex 1 in-place with larger size (768B) -> evicts tex 3.
    ev = lru.Put(TextureEntry{1, 101, 24, 8, 0, 768});
    EXPECT_EQ(ev.size(), 1u);
    EXPECT_EQ(ev[0].tex_id, 3u);
    EXPECT_EQ(lru.Count(), 1u);
    EXPECT_EQ(lru.UsedBytes(), 768u);

    // Explicit removal and ClearAll.
    TextureEntry removed{};
    EXPECT_TRUE(lru.Remove(1, &removed));
    EXPECT_EQ(removed.gl_handle, 101u);
    EXPECT_EQ(lru.Count(), 0u);
    EXPECT_EQ(lru.UsedBytes(), 0u);

    lru.Put(TextureEntry{10, 210, 8, 8, 0, 256});
    lru.Put(TextureEntry{11, 211, 8, 8, 0, 256});
    auto all = lru.ClearAll();
    EXPECT_EQ(all.size(), 2u);
    EXPECT_EQ(lru.Count(), 0u);
    EXPECT_EQ(lru.UsedBytes(), 0u);
}

} // namespace

int main() {
    TestParseAllNineCommands();
    TestParseMalformedStreams();
    TestAffineMatrixParityWithGo();
    TestTextureLruTable();

    if (g_failures != 0) {
        std::fprintf(stderr, "FAILED: %d assertions failed\n", g_failures);
        return 1;
    }
    std::printf("PASS: all kizunagpu C++17 host unit tests succeeded\n");
    return 0;
}
