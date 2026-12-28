#pragma once

#include <cstdint>
#include <list>
#include <unordered_map>
#include <vector>

namespace kizunagpu {

struct TextureEntry {
    uint32_t tex_id = 0;
    uint32_t gl_handle = 0;
    uint32_t width = 0;
    uint32_t height = 0;
    uint32_t format = 0; // 0=RGBA8, 1=R8
    uint64_t bytes = 0;
};

// Pure C++ LRU table tracking resident GPU textures and VRAM usage.
// Kept decoupled from OpenGL calls so host unit tests can verify eviction,
// updates, and context-loss resets under ASan/UBSan without an EGL context.
class TextureLruTable {
public:
    explicit TextureLruTable(uint64_t budget_bytes = 256ull * 1024ull * 1024ull);

    // Inserts or updates entry for tex_id and returns any evicted entries
    // whose GL handles the caller should delete.
    std::vector<TextureEntry> Put(const TextureEntry& entry);

    // Looks up tex_id and promotes it to MRU if found.
    const TextureEntry* FindAndTouch(uint32_t tex_id);

    // Removes tex_id if present and writes its entry to out_removed.
    bool Remove(uint32_t tex_id, TextureEntry* out_removed = nullptr);

    // Clears all entries and returns them so caller can delete GL handles.
    std::vector<TextureEntry> ClearAll();

    uint32_t Count() const { return static_cast<uint32_t>(index_.size()); }
    uint64_t UsedBytes() const { return used_bytes_; }
    uint64_t BudgetBytes() const { return budget_bytes_; }

private:
    uint64_t budget_bytes_ = 0;
    uint64_t used_bytes_ = 0;
    std::list<TextureEntry> order_; // front = MRU, back = LRU
    std::unordered_map<uint32_t, std::list<TextureEntry>::iterator> index_;
};

} // namespace kizunagpu
