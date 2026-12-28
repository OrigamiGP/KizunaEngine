#include "texture_lru.h"

namespace kizunagpu {

TextureLruTable::TextureLruTable(uint64_t budget_bytes)
    : budget_bytes_(budget_bytes == 0 ? (256ull * 1024ull * 1024ull) : budget_bytes) {}

std::vector<TextureEntry> TextureLruTable::Put(const TextureEntry& entry) {
    std::vector<TextureEntry> evicted;
    if (entry.tex_id == 0) {
        return evicted;
    }

    auto it = index_.find(entry.tex_id);
    if (it != index_.end()) {
        used_bytes_ -= it->second->bytes;
        *(it->second) = entry;
        used_bytes_ += entry.bytes;
        order_.splice(order_.begin(), order_, it->second);
    } else {
        order_.push_front(entry);
        index_[entry.tex_id] = order_.begin();
        used_bytes_ += entry.bytes;
    }

    while (used_bytes_ > budget_bytes_ && order_.size() > 1) {
        const TextureEntry victim = order_.back();
        // Never evict the entry we just inserted/updated at the front.
        if (victim.tex_id == entry.tex_id) {
            break;
        }
        order_.pop_back();
        index_.erase(victim.tex_id);
        used_bytes_ -= victim.bytes;
        evicted.push_back(victim);
    }
    return evicted;
}

const TextureEntry* TextureLruTable::FindAndTouch(uint32_t tex_id) {
    auto it = index_.find(tex_id);
    if (it == index_.end()) {
        return nullptr;
    }
    order_.splice(order_.begin(), order_, it->second);
    return &(*it->second);
}

bool TextureLruTable::Remove(uint32_t tex_id, TextureEntry* out_removed) {
    auto it = index_.find(tex_id);
    if (it == index_.end()) {
        return false;
    }
    if (out_removed != nullptr) {
        *out_removed = *(it->second);
    }
    used_bytes_ -= it->second->bytes;
    order_.erase(it->second);
    index_.erase(it);
    return true;
}

std::vector<TextureEntry> TextureLruTable::ClearAll() {
    std::vector<TextureEntry> all;
    all.reserve(order_.size());
    for (const auto& e : order_) {
        all.push_back(e);
    }
    order_.clear();
    index_.clear();
    used_bytes_ = 0;
    return all;
}

} // namespace kizunagpu
