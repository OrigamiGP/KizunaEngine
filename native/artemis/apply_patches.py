#!/usr/bin/env python3
"""Apply KizunaEngine compatibility patches to SIRENA-Core/artemis-compat (f5b0c73ab2).

Covers:
  1. Multi-segment numeric Z-Order layer sorting (compositor.cpp)
  2. Immediate synchronous OpenSL audio silence on Android onPause/onStop (audio.cpp, native_activity.cpp)
  3. Legacy iMel plain-text .iet/.txt script compatibility:
     - Trimmed comments (indented //, ;, /* */), indented [lua]/[/lua], indented [tag] inside [if]
     - Inline [tag] splitting on plain-text scenario lines + \x01TEXT -> print tag dispatch
     - ParseIetInstruction whitespace tolerance after '=' (e.g. x= -400)
     - Dynamic [calllua function="$var"] and Lua tag filter $var value resolution
     - [macroadd] global label registration (AsbRunner::RegisterMacroFile)
     - BootFramework executing system/first.iet via AsbRunner with hooks bound beforehand
     - Initial g.system_init="0" / g.reset="0" defaults before LoadSystemData()
     - 16-bit e:random() (0..32767) matching Windows MSVC RAND_MAX
     - get_layer_info missing-layer "0" defaults for uninitialized targets (preserving reuse semantics)
     - DispatchClick standalone type="rollover" touch-hover delivery before click
     - [font] / [/font] / [fontinit] per-layer style stack preserving layer rect geometry
"""
import argparse
import pathlib
import re
import shutil
import sys


def replace_once(src: str, old: str, new: str, label: str) -> str:
    if old not in src:
        raise AssertionError(f"Patch anchor not found ({label}): {old!r}")
    return src.replace(old, new, 1)


def patch_compositor_zcmp(root: pathlib.Path) -> None:
    p = root / "src/render/compositor.cpp"
    src = p.read_text(encoding="utf-8")
    m = re.search(r"int ZCmp\(std::string_view a, std::string_view b\)\s*\{.*?\n\}", src, re.S)
    assert m, "ZCmp function not found in compositor.cpp"
    new_zcmp = """int ZCmp(std::string_view a, std::string_view b) {
    auto parse_seg = [](std::string_view s, bool &has_num, long long &val, std::string_view &rest) {
        size_t i = 0;
        bool neg = false;
        if (i < s.size() && s[i] == '-' && i + 1 < s.size() && s[i + 1] >= '0' && s[i + 1] <= '9') {
            neg = true;
            ++i;
        }
        size_t d0 = i;
        long long v = 0;
        while (i < s.size() && s[i] >= '0' && s[i] <= '9') {
            int digit = s[i] - '0';
            if (v <= (std::numeric_limits<long long>::max() - digit) / 10) v = v * 10 + digit;
            ++i;
        }
        has_num = (i > d0);
        val = neg ? -v : v;
        rest = s.substr(i);
    };
    bool first = true;
    while (!a.empty() || !b.empty()) {
        if (a.empty()) return -1;
        if (b.empty()) return 1;
        const size_t da = a.find('.');
        const size_t db = b.find('.');
        const std::string_view sa = (da == a.npos) ? a : a.substr(0, da);
        const std::string_view sb = (db == b.npos) ? b : b.substr(0, db);
        bool na = false, nb = false;
        long long va = 0, vb = 0;
        std::string_view ra, rb;
        parse_seg(sa, na, va, ra);
        parse_seg(sb, nb, vb, rb);
        if (na != nb) {
            if (first) return na ? 1 : -1;
            return na ? -1 : 1;
        }
        if (na && va != vb) return va < vb ? -1 : 1;
        if (ra != rb) return ra < rb ? -1 : 1;
        a = (da == a.npos) ? std::string_view() : a.substr(da + 1);
        b = (db == b.npos) ? std::string_view() : b.substr(db + 1);
        first = false;
    }
    return 0;
}"""
    p.write_text(src[:m.start()] + new_zcmp + src[m.end():], encoding="utf-8")


def patch_compositor_tween_lifecycle(root: pathlib.Path) -> None:
    p = root / "src/render/compositor.cpp"
    src = p.read_text(encoding="utf-8")

    # 1) [anime id=... mode="init"] starts a fresh CG/BG surface on `id`: cancel any
    #    stale running lytweens (e.g. a 20s pan/scroll from the previous zoomed CG)
    #    without snapping them to FinalValue(), so subsequent lyprop left/top takes effect.
    src = replace_once(
        src,
        "    AnimeState &st = anime_[id];\n"
        "    if (mode == \"init\") {\n"
        "        st = AnimeState();\n",
        "    AnimeState &st = anime_[id];\n"
        "    if (mode == \"init\") {\n"
        "        tweens_.erase(std::remove_if(tweens_.begin(), tweens_.end(),\n"
        "                                     [&](const Tween &tw) { return tw.id == id; }),\n"
        "                      tweens_.end());\n"
        "        st = AnimeState();\n",
        "compositor.cpp SetAnimeFrame init clears stale tweens",
    )

    # 2) DeleteLayer (both GL and host builds) must drop active tweens & anime entries
    #    for `id` and its subtree `id.*` so deleted layers cannot keep mutating recreated ids.
    cleanup_snippet = (
        "    tweens_.erase(std::remove_if(tweens_.begin(), tweens_.end(), [&](const Tween &tw) {\n"
        "        return tw.id == id || tw.id.compare(0, prefix.size(), prefix) == 0;\n"
        "    }), tweens_.end());\n"
        "    for (auto ait = anime_.begin(); ait != anime_.end();) {\n"
        "        if (ait->first == id || ait->first.compare(0, prefix.size(), prefix) == 0)\n"
        "            ait = anime_.erase(ait);\n"
        "        else\n"
        "            ++ait;\n"
        "    }\n"
    )
    old_del_gl = (
        "    const std::string prefix = id + \".\";\n"
        "    for (auto it = layers_.begin(); it != layers_.end();) {\n"
        "        if (it->id == id ||\n"
        "            it->id.compare(0, prefix.size(), prefix) == 0) {\n"
        "            if (it->texture) glDeleteTextures(1, &it->texture);\n"
        "            InvalidateLayerIndex();\n"
        "            it = layers_.erase(it);\n"
        "        } else {\n"
        "            ++it;\n"
        "        }\n"
        "    }\n"
    )
    src = replace_once(src, old_del_gl, old_del_gl + cleanup_snippet, "compositor.cpp DeleteLayer GL cleanup")

    old_del_host = (
        "    const std::string prefix = id + \".\";\n"
        "    for (auto it = layers_.begin(); it != layers_.end();) {\n"
        "        if (it->id == id ||\n"
        "            it->id.compare(0, prefix.size(), prefix) == 0) {\n"
        "            InvalidateLayerIndex();\n"
        "            it = layers_.erase(it);\n"
        "        } else {\n"
        "            ++it;\n"
        "        }\n"
        "    }\n"
    )
    src = replace_once(src, old_del_host, old_del_host + cleanup_snippet, "compositor.cpp DeleteLayer host cleanup")

    p.write_text(src, encoding="utf-8")


def patch_android_audio_pause(root: pathlib.Path) -> None:
    ap = root / "src/audio/audio.cpp"
    asrc = ap.read_text(encoding="utf-8")
    asrc = replace_once(
        asrc,
        "    bool paused = false;\n",
        "    std::atomic<bool> paused{false};\n",
        "audio.cpp paused atomic",
    )
    ap.write_text(asrc, encoding="utf-8")

    np = root / "src/jni/native_activity.cpp"
    nsrc = np.read_text(encoding="utf-8")
    replacements = [
        (
            "std::atomic<bool> g_activity_paused{true};\n",
            "std::atomic<bool> g_activity_paused{true};\n"
            "std::mutex g_pause_ctx_mutex;\n"
            "artc::EngineContext *g_pause_ctx = nullptr;\n"
            "void PauseAudioImmediate() {\n"
            "    std::lock_guard<std::mutex> lk(g_pause_ctx_mutex);\n"
            "    if (g_pause_ctx && g_pause_ctx->Started()) {\n"
            "        g_pause_ctx->lua().PauseAudio();\n"
            "    }\n"
            "}\n",
        ),
        (
            "    artc::EngineContext::SetCurrent(ctx.get());\n",
            "    artc::EngineContext::SetCurrent(ctx.get());\n"
            "    {\n"
            "        std::lock_guard<std::mutex> lk(g_pause_ctx_mutex);\n"
            "        g_pause_ctx = ctx.get();\n"
            "    }\n",
        ),
        (
            "            ctx->ResetSession();\n",
            "            {\n"
            "                std::lock_guard<std::mutex> lk(g_pause_ctx_mutex);\n"
            "                ctx->ResetSession();\n"
            "            }\n",
        ),
        (
            "    // exit: release GL state and window refs\n    ctx->Shutdown();\n",
            "    // exit: release GL state and window refs\n"
            "    {\n"
            "        std::lock_guard<std::mutex> lk(g_pause_ctx_mutex);\n"
            "        g_pause_ctx = nullptr;\n"
            "    }\n"
            "    ctx->Shutdown();\n",
        ),
        (
            "    activity->callbacks->onPause = [](ANativeActivity *) {\n"
            "        g_activity_paused.store(true, std::memory_order_release);\n"
            "    };\n"
            "    activity->callbacks->onStop = [](ANativeActivity *) {\n"
            "        g_activity_paused.store(true, std::memory_order_release);\n"
            "    };\n",
            "    activity->callbacks->onPause = [](ANativeActivity *) {\n"
            "        g_activity_paused.store(true, std::memory_order_release);\n"
            "        PauseAudioImmediate();\n"
            "    };\n"
            "    activity->callbacks->onStop = [](ANativeActivity *) {\n"
            "        g_activity_paused.store(true, std::memory_order_release);\n"
            "        PauseAudioImmediate();\n"
            "    };\n",
        ),
    ]
    for old_s, new_s in replacements:
        nsrc = replace_once(nsrc, old_s, new_s, "native_activity.cpp pause")
    np.write_text(nsrc, encoding="utf-8")


def patch_iet_parser(root: pathlib.Path) -> None:
    p = root / "src/script/iet_parser.cpp"
    src = p.read_text(encoding="utf-8")
    old_eq = (
        "        if (!read_token(key)) { ++i; continue; }\n"
        "        if (i < body.size() && body[i] == '=') {\n"
        "            ++i;\n"
        "            std::string val;\n"
    )
    new_eq = (
        "        if (!read_token(key)) { ++i; continue; }\n"
        "        size_t j = i;\n"
        "        while (j < body.size() && std::isspace(static_cast<unsigned char>(body[j]))) ++j;\n"
        "        if (j < body.size() && body[j] == '=') {\n"
        "            i = j + 1;\n"
        "            while (i < body.size() && std::isspace(static_cast<unsigned char>(body[i]))) ++i;\n"
        "            std::string val;\n"
    )
    src = replace_once(src, old_eq, new_eq, "iet_parser.cpp skip space around =")
    p.write_text(src, encoding="utf-8")


def patch_asb_parser(root: pathlib.Path) -> None:
    hp = root / "src/script/asb_parser.h"
    hsrc = hp.read_text(encoding="utf-8")
    hsrc = replace_once(
        hsrc,
        "    bool LoadBootAnchor(const std::string &file);\n",
        "    bool LoadBootAnchor(const std::string &file);\n"
        "    bool RegisterMacroFile(const std::string &file);\n"
        "    size_t CallDepth() const { return callstack_.size(); }\n",
        "asb_parser.h RegisterMacroFile/CallDepth",
    )
    hp.write_text(hsrc, encoding="utf-8")

    cp = root / "src/script/asb_parser.cpp"
    csrc = cp.read_text(encoding="utf-8")

    # 1) Add RegisterMacroFile implementation right after LoadBootAnchor
    anchor_boot = (
        "void AsbRunner::IndexLoadedLabels() {\n"
    )
    reg_macro_impl = """bool AsbRunner::RegisterMacroFile(const std::string &file) {
    if (!packs_ || file.empty()) return false;
    std::vector<uint8_t> image;
    if (!packs_->Read(file, image)) {
        Log(kLogWarn, "macroadd: not found in packs: " + file);
        return false;
    }
    AsbScript parsed;
    bool ok = ParseAsb(image, &parsed);
    if (!ok) {
        std::string decoded;
        DecodeToUtf8(std::string(image.begin(), image.end()), TextCharset(), decoded);
        ok = ParseIetScript(PreprocessScript(decoded), &parsed);
    }
    if (!ok) {
        Log(kLogWarn, "macroadd: parse failed: " + file);
        return false;
    }
    for (const auto &kv : parsed.labels) {
        global_labels_[kv.first] = file;
    }
    if (lua_) {
        for (const AsbLine &line : parsed.lines) {
            if (!line.is_label && line.command == "\\x02LUA") {
                for (const auto &kv : line.attrs) {
                    if (kv.first == "code") lua_->DoString(kv.second, file + ":lua");
                }
            }
        }
    }
    Log(kLogInfo, "macroadd: indexed " + std::to_string(parsed.labels.size()) +
                      " labels from " + file);
    return true;
}

"""
    csrc = replace_once(csrc, anchor_boot, reg_macro_impl + anchor_boot, "asb_parser.cpp RegisterMacroFile")

    # 2) ExecuteOneLine: resolve $var in calllua/jump/call & dispatch \x01TEXT -> print
    old_calllua = (
        '        lua.CallEvent(attr("function"), params, false);\n'
        '    }\n'
        '    else if (line.command == "jump" || line.command == "call") {\n'
        '        const std::string file = attr("file").empty() ? current_file_ : attr("file");\n'
        '        const bool ok = line.command == "call" ? Call(file, attr("label")) : Jump(file, attr("label"));\n'
    )
    new_calllua = (
        '        lua.CallEvent(lua.ResolveValue(attr("function")), params, false);\n'
        '    }\n'
        '    else if (line.command == "\\x01TEXT") {\n'
        '        std::string text = attr("text");\n'
        '        if (!text.empty() && text.front() == \'[\') {\n'
        '            size_t depth = 0, k = 0;\n'
        '            bool in_quote = false;\n'
        '            for (; k < text.size(); ++k) {\n'
        '                const char c = text[k];\n'
        '                if (in_quote) { if (c == \'"\') in_quote = false; continue; }\n'
        '                if (c == \'"\') { in_quote = true; continue; }\n'
        '                if (c == \'[\') ++depth;\n'
        '                else if (c == \']\') { --depth; if (depth == 0) { ++k; break; } }\n'
        '            }\n'
        '            if (depth == 0 && k > 2) {\n'
        '                std::string tag_name;\n'
        '                std::vector<std::pair<std::string, std::string>> tag_attrs;\n'
        '                ParseIetInstruction(text.substr(1, k - 2), tag_name, tag_attrs);\n'
        '                if (!tag_name.empty()) lua.DispatchTag(tag_name, tag_attrs, true);\n'
        '                text = text.substr(k);\n'
        '            }\n'
        '        }\n'
        '        if (!text.empty()) {\n'
        '            lua.DispatchTag("print", {{"data", text}}, true);\n'
        '        }\n'
        '    }\n'
        '    else if (line.command == "jump" || line.command == "call") {\n'
        '        const std::string raw_file = lua.ResolveValue(attr("file"));\n'
        '        const std::string file = raw_file.empty() ? current_file_ : raw_file;\n'
        '        const std::string label = lua.ResolveValue(attr("label"));\n'
        '        const bool ok = line.command == "call" ? Call(file, label) : Jump(file, label);\n'
    )
    csrc = replace_once(csrc, old_calllua, new_calllua, "asb_parser.cpp calllua/jump/call $var and TEXT->print")

    # 3) ParseIetScript: multi-line [tag ... ] accumulator, trimmed comments/blocks, inline [tag] splitting
    old_parse_head = """    size_t pos = 0;
    bool in_lua = false;
    bool in_block_comment = false;
    std::string lua_code;"""
    new_parse_head = """    size_t pos = 0;
    bool in_lua = false;
    bool in_block_comment = false;
    bool in_multiline_tag = false;
    bool tag_in_quote = false;
    size_t tag_depth = 0;
    std::string tag_buf;
    std::string lua_code;
    auto strip_inline_slash_comment = [](const std::string &s) -> std::string {
        bool iq = false;
        size_t end = s.size();
        for (size_t idx = 0; idx < s.size(); ++idx) {
            if (s[idx] == '"') { iq = !iq; continue; }
            if (!iq && idx + 1 < s.size() && s[idx] == '/' && s[idx + 1] == '/') {
                end = idx;
                break;
            }
        }
        while (end > 0 && (s[end - 1] == ' ' || s[end - 1] == '\\t')) --end;
        return s.substr(0, end);
    };
    auto update_bracket_depth = [](const std::string &s, bool &iq, size_t &depth) {
        for (char c : s) {
            if (iq) { if (c == '"') iq = false; continue; }
            if (c == '"') { iq = true; continue; }
            if (c == '[') ++depth;
            else if (c == ']' && depth > 0) --depth;
        }
    };"""
    csrc = replace_once(csrc, old_parse_head, new_parse_head, "asb_parser.cpp ParseIetScript multiline state")

    old_loop_body = """        if (in_lua) {
            if (line == "[/lua]") {
                AsbLine l;
                l.command = "\\x02LUA";
                l.attrs.emplace_back("code", lua_code);
                emit(std::move(l));
                in_lua = false;
            } else {
                lua_code += line;
                lua_code += '\\n';
            }
            continue;
        }
        // /* */ block comment (macro.iet comments out its deprecated macros
        // this way — including a second, dead *終端 definition).
        if (in_block_comment) {
            if (line.find("*/") != std::string::npos) in_block_comment = false;
            continue;
        }
        if (line.rfind("/*", 0) == 0) {
            if (line.find("*/") == std::string::npos) in_block_comment = true;
            continue;
        }
        // comment / blank
        const std::string trimmed = line.substr(0, 2);
        if (line.empty() || trimmed == "//") continue;
        if (line.size() > 1 && line[0] == '*') {
            AsbLine l;
            l.is_label = true;
            l.command = line.substr(1);
            out->labels.emplace_back(l.command, out->lines.size());
            out->lines.push_back(std::move(l));
            continue;
        }
        if (line == "[lua]") { in_lua = true; lua_code.clear(); continue; }
        if (line.size() >= 2 && line.front() == '[') {
            // Split the physical line into its bracket groups: text .iet
            // scripts put a whole one-line branch on a single line
            // ([if estimate=…][var …][/if]), and tolerate a trailing `//`
            // comment after the last group (system/system.iet adv_save ends
            // branches with `[ui_return]\t// uiに戻る` — treating that as
            // scenario text silently drops the tag).
            size_t j = 0;
            std::vector<std::string> groups;
            bool balanced = true;
            while (j < line.size() && line[j] == '[') {
                size_t depth = 0, k = j;
                bool in_quote = false;
                for (; k < line.size(); ++k) {
                    const char c = line[k];
                    if (in_quote) { if (c == '"') in_quote = false; continue; }
                    if (c == '"') { in_quote = true; continue; }
                    if (c == '[') ++depth;
                    else if (c == ']') { --depth; if (depth == 0) { ++k; break; } }
                }
                if (depth != 0) { balanced = false; break; }
                groups.push_back(line.substr(j + 1, k - j - 2));
                j = k;
                while (j < line.size() && (line[j] == ' ' || line[j] == '\\t')) ++j;
            }
            std::string rest = line.substr(j);
            const size_t a = rest.find_first_not_of(" \\t");
            rest = (a == std::string::npos) ? std::string() : rest.substr(a);
            if (balanced && !groups.empty() &&
                (rest.empty() || rest.rfind("//", 0) == 0)) {
                for (const auto &g : groups) {
                    AsbLine l;
                    ParseIetBracket(g, &l);
                    emit(std::move(l));
                }
                continue;
            }
        }
        // scenario text line (message layer, M3 next batch)
        AsbLine l;
        l.command = "\\x01TEXT";
        l.attrs.emplace_back("text", line);
        emit(std::move(l));"""

    new_loop_body = """        const size_t lead = line.find_first_not_of(" \\t");
        std::string tline = (lead == std::string::npos) ? std::string() : line.substr(lead);
        bool closed_multiline = false;
        if (in_multiline_tag) {
            if (!tline.empty() && (tline.front() == '[' || tline.front() == '*')) {
                // Previous unclosed single-line tag typo (e.g. shipped `[ev ev_com_30a`
                // missing trailing `]`): flush as tag so subsequent dialogue/labels are preserved.
                if (tag_buf.size() >= 2 && tag_buf.front() == '[') {
                    AsbLine recovered;
                    ParseIetBracket(tag_buf.substr(1), &recovered);
                    emit(std::move(recovered));
                }
                in_multiline_tag = false;
                tag_in_quote = false;
                tag_depth = 0;
                tag_buf.clear();
            } else {
                const std::string piece = strip_inline_slash_comment(tline);
                if (!piece.empty() && piece[0] != ';') {
                    if (!tag_buf.empty()) tag_buf += ' ';
                    tag_buf += piece;
                    update_bracket_depth(piece, tag_in_quote, tag_depth);
                }
                if (tag_depth > 0) continue;
                in_multiline_tag = false;
                closed_multiline = true;
                tline = std::move(tag_buf);
                tag_buf.clear();
            }
        }
        if (!closed_multiline) {
            if (in_lua) {
                if (tline == "[/lua]") {
                    AsbLine l;
                    l.command = "\\x02LUA";
                    l.attrs.emplace_back("code", lua_code);
                    emit(std::move(l));
                    in_lua = false;
                } else {
                    lua_code += line;
                    lua_code += '\\n';
                }
                continue;
            }
            // /* */ block comment (macro.iet comments out its deprecated macros
            // this way — including a second, dead *終端 definition).
            // Preserve any trailing tag on the same line after `*/` (e.g. `*/[/if]`).
            if (in_block_comment) {
                const size_t end_bc = line.find("*/");
                if (end_bc == std::string::npos) continue;
                in_block_comment = false;
                const std::string after = line.substr(end_bc + 2);
                const size_t a0 = after.find_first_not_of(" \\t");
                if (a0 == std::string::npos) continue;
                tline = after.substr(a0);
            }
            while (tline.rfind("/*", 0) == 0) {
                const size_t end_bc = tline.find("*/", 2);
                if (end_bc == std::string::npos) {
                    in_block_comment = true;
                    tline.clear();
                    break;
                }
                const std::string after = tline.substr(end_bc + 2);
                const size_t a0 = after.find_first_not_of(" \\t");
                tline = (a0 == std::string::npos) ? std::string() : after.substr(a0);
            }
            if (in_block_comment) continue;
            // comment / blank (handle indented // and ; comments as well as column-0)
            if (tline.empty() || tline.rfind("//", 0) == 0 || tline[0] == ';') continue;
            if (tline.size() > 1 && tline[0] == '*') {
                AsbLine l;
                l.is_label = true;
                l.command = tline.substr(1);
                out->labels.emplace_back(l.command, out->lines.size());
                out->lines.push_back(std::move(l));
                continue;
            }
            if (tline == "[lua]") { in_lua = true; lua_code.clear(); continue; }
            if (tline == "@") { AsbLine l; l.command = "@"; emit(std::move(l)); continue; }
            // Start of a multi-line bracket tag (e.g. [font\\n  face = "..."\\n]).
            // Never enter multi-line mode when the line ends with ']' or has an
            // unclosed quote typo (e.g. shipped `[var name="t.menu data="0"]`).
            if (tline.front() == '[') {
                const std::string first_piece = strip_inline_slash_comment(tline);
                bool iq = false;
                size_t d = 0;
                update_bracket_depth(first_piece, iq, d);
                if (d > 0 && !iq && !first_piece.empty() && first_piece.back() != ']') {
                    in_multiline_tag = true;
                    tag_in_quote = iq;
                    tag_depth = d;
                    tag_buf = first_piece;
                    continue;
                }
            }
        }
        if (tline.size() >= 2 && tline.front() == '[') {
            // Split the physical line into its bracket groups: text .iet
            // scripts put a whole one-line branch on a single line
            // ([if estimate=…][var …][/if]), and tolerate a trailing `//`
            // comment after the last group.
            size_t j = 0;
            std::vector<std::string> groups;
            bool balanced = true;
            while (j < tline.size() && tline[j] == '[') {
                size_t depth = 0, k = j;
                bool in_quote = false;
                for (; k < tline.size(); ++k) {
                    const char c = tline[k];
                    if (in_quote) { if (c == '"') in_quote = false; continue; }
                    if (c == '"') { in_quote = true; continue; }
                    if (c == '[') ++depth;
                    else if (c == ']') { --depth; if (depth == 0) { ++k; break; } }
                }
                if (depth != 0) { balanced = false; break; }
                groups.push_back(tline.substr(j + 1, k - j - 2));
                j = k;
                while (j < tline.size() && (tline[j] == ' ' || tline[j] == '\\t')) ++j;
            }
            std::string rest = tline.substr(j);
            const size_t a = rest.find_first_not_of(" \\t");
            rest = (a == std::string::npos) ? std::string() : rest.substr(a);
            if (balanced && !groups.empty() &&
                (rest.empty() || rest.rfind("//", 0) == 0)) {
                for (const auto &g : groups) {
                    AsbLine l;
                    ParseIetBracket(g, &l);
                    emit(std::move(l));
                }
                continue;
            }
            // Fallback for a single-line tag with an unbalanced quote typo
            // (e.g. `[var name="t.menu data="0"]`): parse as a tag instead of
            // leaking it as scenario TEXT.
            if (!balanced) {
                const std::string stripped = strip_inline_slash_comment(tline);
                if (stripped.size() >= 3 && stripped.back() == ']') {
                    AsbLine l;
                    ParseIetBracket(stripped.substr(1, stripped.size() - 2), &l);
                    emit(std::move(l));
                    continue;
                }
            }
        }
        // Scenario text line: split inline [tag ...] groups (e.g. [ruby], [行末])
        // into alternating TEXT and tag AsbLines so queued print_message tags
        // drain before trailing [行末] executes. Only split when a '[' appears
        // after index 0 so a lone leading "[r]text" keeps a single TEXT line.
        if (line.size() < 2 || line.find('[', 1) == std::string::npos) {
            AsbLine l;
            l.command = "\\x01TEXT";
            l.attrs.emplace_back("text", line);
            emit(std::move(l));
        } else {
            size_t i = 0;
            while (i < line.size()) {
                if (line[i] != '[') {
                    size_t start = i;
                    while (i < line.size() && line[i] != '[') ++i;
                    AsbLine l;
                    l.command = "\\x01TEXT";
                    l.attrs.emplace_back("text", line.substr(start, i - start));
                    emit(std::move(l));
                } else {
                    size_t depth = 0, k = i;
                    bool in_quote = false;
                    for (; k < line.size(); ++k) {
                        const char c = line[k];
                        if (in_quote) { if (c == '"') in_quote = false; continue; }
                        if (c == '"') { in_quote = true; continue; }
                        if (c == '[') ++depth;
                        else if (c == ']') { --depth; if (depth == 0) { ++k; break; } }
                    }
                    if (depth == 0 && k > i + 2) {
                        AsbLine l;
                        ParseIetBracket(line.substr(i + 1, k - i - 2), &l);
                        emit(std::move(l));
                        i = k;
                    } else {
                        AsbLine l;
                        l.command = "\\x01TEXT";
                        l.attrs.emplace_back("text", line.substr(i));
                        emit(std::move(l));
                        break;
                    }
                }
            }
        }"""

    csrc = replace_once(csrc, old_loop_body, new_loop_body, "asb_parser.cpp ParseIetScript loop")
    cp.write_text(csrc, encoding="utf-8")


def patch_lua_engine(root: pathlib.Path) -> None:
    hp = root / "src/script/lua_engine.h"
    hsrc = hp.read_text(encoding="utf-8")
    hsrc = replace_once(
        hsrc,
        "#include <memory>\n",
        "#include <memory>\n#include <optional>\n",
        "lua_engine.h include optional",
    )
    hsrc = replace_once(
        hsrc,
        "    bool TagNoOp(const std::string &tag, TagAttrs &m);\n",
        "    bool TagMacroAdd(const std::string &tag, TagAttrs &m);\n"
        "    bool TagNoOp(const std::string &tag, TagAttrs &m);\n",
        "lua_engine.h TagMacroAdd",
    )
    hsrc = replace_once(
        hsrc,
        "    void StoreLyevent(const std::string &id,\n"
        "                      const std::vector<std::pair<std::string, std::string>> &attrs) {\n"
        "        std::string ty = \"click\";\n"
        "        bool handler = false;\n"
        "        const std::string *mode = nullptr;\n"
        "        for (const auto &kv : attrs) {\n"
        "            if (kv.first == \"type\") ty = kv.second;\n"
        "            else if (kv.first == \"mode\") mode = &kv.second;\n"
        "            else if (kv.first == \"function\" || kv.first == \"click\" ||\n"
        "                     kv.first == \"over\" || kv.first == \"out\" ||\n"
        "                     kv.first == \"handler\")\n"
        "                handler = true;\n"
        "        }\n"
        "        auto &e = lyevents_[id][ty];\n"
        "        if (handler || !e.has_handler) e.attrs = attrs;\n"
        "        e.has_handler = e.has_handler || handler;\n"
        "        if (mode) {\n"
        "            e.enabled = *mode != \"disable\";\n"
        "            e.mode_seq = ++lyevent_seq_;\n"
        "        }\n"
        "    }\n",
        "    void StoreLyevent(const std::string &id,\n"
        "                      const std::vector<std::pair<std::string, std::string>> &attrs) {\n"
        "        std::string ty = \"click\";\n"
        "        bool has_type = false;\n"
        "        bool handler = false;\n"
        "        const std::string *mode = nullptr;\n"
        "        for (const auto &kv : attrs) {\n"
        "            if (kv.first == \"type\" && !kv.second.empty()) { ty = kv.second; has_type = true; }\n"
        "            else if (kv.first == \"mode\") mode = &kv.second;\n"
        "            else if (kv.first == \"function\" || kv.first == \"click\" ||\n"
        "                     kv.first == \"over\" || kv.first == \"out\" ||\n"
        "                     kv.first == \"handler\")\n"
        "                handler = true;\n"
        "        }\n"
        "        const std::string pre = id + \".\";\n"
        "        auto clear_hover_if_under = [&]() {\n"
        "            if (!hover_id_.empty() && (hover_id_ == id || hover_id_.compare(0, pre.size(), pre) == 0)) {\n"
        "                hover_id_.clear();\n"
        "            }\n"
        "        };\n"
        "        if (mode && *mode == \"reset\") {\n"
        "            for (auto it = lyevents_.begin(); it != lyevents_.end();) {\n"
        "                if (it->first == id || it->first.compare(0, pre.size(), pre) == 0) {\n"
        "                    if (has_type) {\n"
        "                        it->second.erase(ty);\n"
        "                        if (it->second.empty()) it = lyevents_.erase(it);\n"
        "                        else ++it;\n"
        "                    } else {\n"
        "                        it = lyevents_.erase(it);\n"
        "                    }\n"
        "                } else {\n"
        "                    ++it;\n"
        "                }\n"
        "            }\n"
        "            clear_hover_if_under();\n"
        "            return;\n"
        "        }\n"
        "        auto &e = lyevents_[id][ty];\n"
        "        if (handler || !e.has_handler) e.attrs = attrs;\n"
        "        e.has_handler = e.has_handler || handler;\n"
        "        if (mode) {\n"
        "            e.enabled = *mode != \"disable\";\n"
        "            e.mode_seq = ++lyevent_seq_;\n"
        "            if (*mode == \"init\" || *mode == \"disable\") clear_hover_if_under();\n"
        "        }\n"
        "    }\n",
        "lua_engine.h StoreLyevent reset/hover clear",
    )
    hsrc = replace_once(
        hsrc,
        "    std::map<std::string, std::map<std::string, std::string>> font_of_;\n",
        "    std::map<std::string, std::map<std::string, std::string>> font_of_;\n"
        "    std::map<std::string, std::vector<std::optional<std::map<std::string, std::string>>>> font_stack_;\n",
        "lua_engine.h font_stack_",
    )
    hp.write_text(hsrc, encoding="utf-8")

    # lua_tags_layer.cpp: allow mode=enable/disable/reset/init updates on non-click lyevents and clear stale hover_id_ on lydel
    lp = root / "src/script/lua_tags_layer.cpp"
    lsrc = lp.read_text(encoding="utf-8")
    lsrc = replace_once(
        lsrc,
        "    const std::string ty = m.count(\"type\") && !m[\"type\"].empty() ? m[\"type\"] : \"click\";\n"
        "    if (ty != \"click\" && lyevents_.count(m[\"id\"]) &&\n"
        "        lyevents_.at(m[\"id\"]).count(ty))\n"
        "        return true;\n"
        "    StoreLyevent(m[\"id\"], {m.begin(), m.end()});\n",
        "    StoreLyevent(m[\"id\"], {m.begin(), m.end()});\n",
        "lua_tags_layer.cpp TagLyEvent allow non-click mode updates",
    )
    lsrc = replace_once(
        lsrc,
        "    for (auto it = lyevents_.begin(); it != lyevents_.end();) {\n",
        "    if (!hover_id_.empty() && (hover_id_ == lid || hover_id_.compare(0, pre.size(), pre) == 0)) {\n"
        "        hover_id_.clear();\n"
        "    }\n"
        "    for (auto it = lyevents_.begin(); it != lyevents_.end();) {\n",
        "lua_tags_layer.cpp TagLyDel clear hover_id_",
    )
    lp.write_text(lsrc, encoding="utf-8")

    # lua_tag_dispatch.cpp: wire macroadd -> TagMacroAdd and /font -> TagFontClose
    dp = root / "src/script/lua_tag_dispatch.cpp"
    dsrc = dp.read_text(encoding="utf-8")
    dsrc = replace_once(
        dsrc,
        '        {"macroadd", &LuaEngine::TagNoOp},        {"macrodel", &LuaEngine::TagNoOp},\n',
        '        {"macroadd", &LuaEngine::TagMacroAdd},    {"macrodel", &LuaEngine::TagNoOp},\n',
        "lua_tag_dispatch.cpp macroadd",
    )
    dsrc = replace_once(
        dsrc,
        '        {"font_close", &LuaEngine::TagFontClose},\n',
        '        {"font_close", &LuaEngine::TagFontClose},\n'
        '        {"/font", &LuaEngine::TagFontClose},\n',
        "lua_tag_dispatch.cpp /font",
    )
    dp.write_text(dsrc, encoding="utf-8")

    # lua_tags_nav.cpp: implement TagMacroAdd
    np = root / "src/script/lua_tags_nav.cpp"
    nsrc = np.read_text(encoding="utf-8")
    nsrc = replace_once(
        nsrc,
        '#include "script/lua_engine.h"\n',
        '#include "script/lua_engine.h"\n#include "script/asb_parser.h"\n',
        "lua_tags_nav.cpp include asb_parser.h",
    )
    nsrc = replace_once(
        nsrc,
        "bool LuaEngine::TagNoOp(const std::string &tag, TagAttrs &m) {\n",
        "bool LuaEngine::TagMacroAdd(const std::string &tag, TagAttrs &m) {\n"
        "    (void)tag;\n"
        "    if (script_runner_ && !m[\"file\"].empty()) {\n"
        "        script_runner_->RegisterMacroFile(ResolvePackPath(m[\"file\"]));\n"
        "    }\n"
        "    return true;\n"
        "}\n\n"
        "bool LuaEngine::TagNoOp(const std::string &tag, TagAttrs &m) {\n",
        "lua_tags_nav.cpp TagMacroAdd",
    )
    np.write_text(nsrc, encoding="utf-8")

    # lua_tags_var.cpp: get_layer_info missing layer defaults for never-set target var
    vp = root / "src/script/lua_tags_var.cpp"
    vsrc = vp.read_text(encoding="utf-8")
    old_gli = (
        "                    if (std::string(lid).find(\"zmask\") != std::string::npos ||\n"
        "                        std::string(lid).find(\".mw.tb\") != std::string::npos)\n"
        "                        Log(kLogInfo, std::string(\"layer_info: \") + lid + \" left=\" +\n"
        "                                          std::to_string((int)info.left) + \" width=\" +\n"
        "                                          std::to_string((int)info.width));\n"
        "                }\n"
    )
    new_gli = (
        "                    if (std::string(lid).find(\"zmask\") != std::string::npos ||\n"
        "                        std::string(lid).find(\".mw.tb\") != std::string::npos)\n"
        "                        Log(kLogInfo, std::string(\"layer_info: \") + lid + \" left=\" +\n"
        "                                          std::to_string((int)info.left) + \" width=\" +\n"
        "                                          std::to_string((int)info.width));\n"
        "                } else if (!vars_.count(nm + \".width\")) {\n"
        "                    vars_[nm] = \"0\";\n"
        "                    vars_[nm + \".left\"] = \"0\";\n"
        "                    vars_[nm + \".top\"] = \"0\";\n"
        "                    vars_[nm + \".width\"] = \"0\";\n"
        "                    vars_[nm + \".height\"] = \"0\";\n"
        "                }\n"
    )
    vsrc = replace_once(vsrc, old_gli, new_gli, "lua_tags_var.cpp get_layer_info missing defaults")
    vp.write_text(vsrc, encoding="utf-8")

    # lua_tags_text.cpp: TagFont / TagFontInit / TagFontClose font stack preserving layer rect
    tp = root / "src/script/lua_tags_text.cpp"
    tsrc = tp.read_text(encoding="utf-8")
    old_tf = (
        "    // [fontdefault] supplies fallbacks for any attribute the tag omits.\n"
        "    std::map<std::string, std::string> merged = font_defaults_;\n"
        "    for (const auto &kv : m) merged[kv.first] = kv.second;\n"
    )
    new_tf = (
        "    // Inherit existing layer rect/style on nested [font] overrides (e.g. color/size\n"
        "    // wrappers around [print] followed by [/font]); fall back to [fontdefault].\n"
        "    std::map<std::string, std::string> merged = font_defaults_;\n"
        "    if (!msg_layer_.empty()) {\n"
        "        auto &stack = font_stack_[msg_layer_];\n"
        "        if (stack.size() >= 64) stack.erase(stack.begin());\n"
        "        auto existing = font_of_.find(msg_layer_);\n"
        "        if (existing != font_of_.end()) {\n"
        "            stack.push_back(existing->second);\n"
        "            merged = existing->second;\n"
        "        } else {\n"
        "            stack.push_back(std::nullopt);\n"
        "        }\n"
        "    }\n"
        "    for (const auto &kv : m) merged[kv.first] = kv.second;\n"
    )
    tsrc = replace_once(tsrc, old_tf, new_tf, "lua_tags_text.cpp TagFont stack push")
    tsrc = replace_once(
        tsrc,
        "    if (!msg_layer_.empty()) font_of_.erase(msg_layer_);\n"
        "    return true;\n"
        "}\n"
        "\n"
        "bool LuaEngine::TagFontClose(const std::string &tag, TagAttrs &m) {\n"
        "    if (!compositor_) return false;\n"
        "    if (!msg_layer_.empty()) font_of_.erase(msg_layer_);\n"
        "    return true;\n"
        "}\n",
        "    if (!msg_layer_.empty()) {\n"
        "        font_of_.erase(msg_layer_);\n"
        "        font_stack_.erase(msg_layer_);\n"
        "    }\n"
        "    return true;\n"
        "}\n"
        "\n"
        "bool LuaEngine::TagFontClose(const std::string &tag, TagAttrs &m) {\n"
        "    if (!compositor_) return false;\n"
        "    if (!msg_layer_.empty()) {\n"
        "        auto it = font_stack_.find(msg_layer_);\n"
        "        if (it != font_stack_.end() && !it->second.empty()) {\n"
        "            if (it->second.back().has_value()) {\n"
        "                font_of_[msg_layer_] = std::move(*it->second.back());\n"
        "            } else {\n"
        "                font_of_.erase(msg_layer_);\n"
        "            }\n"
        "            it->second.pop_back();\n"
        "        }\n"
        "    }\n"
        "    return true;\n"
        "}\n",
        "lua_tags_text.cpp TagFontInit/TagFontClose stack pop",
    )
    tp.write_text(tsrc, encoding="utf-8")

    # lua_engine.cpp: g.system_init/g.reset defaults, 16-bit l_random, DispatchClick rollover, FilterTag $var
    ep = root / "src/script/lua_engine.cpp"
    esrc = ep.read_text(encoding="utf-8")

    esrc = replace_once(
        esrc,
        '    vars_["t.os"] = osName;\n',
        '    // Official Artemis defaults for boot global flags before LoadSystemData().\n'
        '    vars_["g.system_init"] = "0";\n'
        '    vars_["g.reset"] = "0";\n'
        '    vars_["t.os"] = osName;\n',
        "lua_engine.cpp g.system_init/g.reset defaults",
    )

    esrc = replace_once(
        esrc,
        "    lua_pushinteger(L, static_cast<lua_Integer>(rand()));\n",
        "    // Windows MSVC RAND_MAX is 32767 (16-bit); legacy iMel rand(no) divides by 32768.\n"
        "    lua_pushinteger(L, static_cast<lua_Integer>(rand() & 0x7FFF));\n",
        "lua_engine.cpp 16-bit l_random",
    )

    esrc = replace_once(
        esrc,
        "    std::string ty;\n"
        "    for (const auto &kv : attrs)\n"
        "        if (kv.first == \"type\") ty = kv.second;\n"
        "    if (ty.empty()) ty = \"click\";\n"
        "    if (ty != \"click\" && self->lyevents_.count(id) &&\n"
        "        self->lyevents_.at(id).count(ty))\n"
        "        return 0;\n"
        "    self->StoreLyevent(id, attrs);\n",
        "    self->StoreLyevent(id, attrs);\n",
        "lua_engine.cpp l_lyevent allow non-click mode updates",
    )

    old_click_over = """    if (id != hover_id_)
        for (const auto &kv : attrs) {   // over (pressed phase)
            if (kv.first != "over" || kv.second.empty()) continue;
            // The new target may belong to another button group. Clear both
            // cursor spellings before its rollover, so stale definitions are
            // never evaluated by button2_rollover/btn_nonactive.
            DoString("if btn then btn.cursor=nil end; btn_cursor=nil",
                     "clear-stale-button-cursor");
            CallEvent(kv.second, attrs, false);
        }"""
    new_click_over = """    if (id != hover_id_) {
        bool fired_over = false;
        for (const auto &kv : attrs) {   // over (pressed phase)
            if (kv.first != "over" || kv.second.empty()) continue;
            // The new target may belong to another button group. Clear both
            // cursor spellings before its rollover, so stale definitions are
            // never evaluated by button2_rollover/btn_nonactive.
            DoString("if btn then btn.cursor=nil end; btn_cursor=nil",
                     "clear-stale-button-cursor");
            CallEvent(kv.second, attrs, false);
            fired_over = true;
        }
        // Legacy iMel button2.lua registers rollover as a separate lyevent on the
        // same layer id instead of carrying an `over=` attr on the click event.
        if (!fired_over) {
            std::vector<std::pair<std::string, std::string>> over_attrs;
            if (FindLayerEvent(id, "rollover", &over_attrs)) {
                DoString("if btn then btn.cursor=nil end; btn_cursor=nil",
                         "clear-stale-button-cursor");
                for (const auto &kv : over_attrs) {
                    if (kv.first == "function" && !kv.second.empty()) {
                        CallEvent(kv.second, over_attrs, false);
                        break;
                    }
                }
            }
        }
    }"""
    esrc = replace_once(esrc, old_click_over, new_click_over, "lua_engine.cpp DispatchClick standalone rollover")

    old_ft_fn = (
        "        for (const auto &kv : attrs) {\n"
        "            lua_pushlstring(L_, kv.second.data(), kv.second.size());\n"
        "            lua_setfield(L_, -2, kv.first.c_str());\n"
        "        }\n"
    )
    new_ft_fn = (
        "        for (const auto &kv : attrs) {\n"
        "            const std::string resolved = ResolveValue(kv.second);\n"
        "            lua_pushlstring(L_, resolved.data(), resolved.size());\n"
        "            lua_setfield(L_, -2, kv.first.c_str());\n"
        "        }\n"
    )
    assert esrc.count(old_ft_fn) == 2, f"Expected 2 FilterTag attr loops, found {esrc.count(old_ft_fn)}"
    esrc = esrc.replace(old_ft_fn, new_ft_fn)

    ep.write_text(esrc, encoding="utf-8")


def patch_engine_context(root: pathlib.Path) -> None:
    p = root / "src/core/engine_context.cpp"
    src = p.read_text(encoding="utf-8")
    old_boot = """bool EngineContext::BootFramework(bool drain_boot_queue) {
    if (!lua_) {
        Log(kLogError, "engine: BootFramework() before Start()");
        return false;
    }
    runner_ = std::make_unique<AsbRunner>();
    runner_->SetPackSource(packs_.get());
    runner_->SetLuaEngine(lua_.get());

    IetRunner iet(packs_.get(), lua_.get());
    if (!iet.Run("system/first.iet")) {
        Log(kLogError, "engine: system/first.iet missing; boot aborted");
        return false;
    }
    // Park the script runner on the boot script so bare-label tags queued by
    // the boot chain resolve in first.iet (see AsbRunner::LoadBootAnchor).
    runner_->LoadBootAnchor("system/first.iet");
    // CLI harness order: drain the boot jumps before the frame-loop handlers
    // exist (the estag03 "call" is user-triggered and is not queued here).
    if (drain_boot_queue) {
        while (lua_->HasQueuedTag()) {
            std::string name;
            std::vector<std::pair<std::string, std::string>> attrs;
            if (!lua_->PopQueuedTag(&name, &attrs)) break;
            if (name == "jump") {
                std::string file, label;
                for (const auto &kv : attrs) {
                    if (kv.first == "file") file = kv.second;
                    else if (kv.first == "label") label = kv.second;
                }
                Log(kLogInfo, "boot queued [" + name + "] file=" + file +
                                  " label=" + label);
                runner_->Jump(file, label);
            } else {
                lua_->DispatchTag(name, attrs, false);
            }
        }
    }

    lua_->SetScriptRunner(runner_.get());
    AsbRunner *r = runner_.get();
    lua_->SetJumpHandler([r](const std::string &file, const std::string &label) {
        r->Jump(file, label);
    });
    lua_->SetCallHandler([r](const std::string &file, const std::string &label) {
        r->Call(file, label);
    });
    lua_->SetStopHandler([r](const std::string &tag) {
        // [stop] halts the script until an explicit jump/call re-enters it;
        // [return] pops the call frame.
        if (tag == "stop") {
            r->Halt();
            return;
        }
        if (!r->Return()) r->Halt();
    });
    Log(kLogInfo, "engine: boot sequence finished");
    return true;
}"""

    new_boot = """bool EngineContext::BootFramework(bool drain_boot_queue) {
    if (!lua_) {
        Log(kLogError, "engine: BootFramework() before Start()");
        return false;
    }
    runner_ = std::make_unique<AsbRunner>();
    runner_->SetPackSource(packs_.get());
    runner_->SetLuaEngine(lua_.get());

    // Bind script flow hooks BEFORE running system/first.iet so [macroadd],
    // [call file="system/msg.iet"], [if]/[elseif], and [jump] all execute
    // identically to the official Artemis engine during boot.
    lua_->SetScriptRunner(runner_.get());
    AsbRunner *r = runner_.get();
    lua_->SetJumpHandler([r](const std::string &file, const std::string &label) {
        r->Jump(file, label);
    });
    lua_->SetCallHandler([r](const std::string &file, const std::string &label) {
        r->Call(file, label);
    });
    lua_->SetStopHandler([r](const std::string &tag) {
        if (tag == "stop") {
            r->Halt();
            return;
        }
        if (!r->Return()) r->Halt();
    });

    if (!runner_->Jump("system/first.iet", "")) {
        Log(kLogError, "engine: system/first.iet missing; boot aborted");
        return false;
    }
    for (int step = 0;
         step < 8192 && runner_->Loaded() && !runner_->Halted() && !lua_->IsWaiting() &&
         (runner_->CurrentFile() == "system/first.iet" || runner_->CallDepth() > 0);
         ++step) {
        runner_->ExecuteLine(*lua_);
    }

    if (drain_boot_queue) {
        while (!lua_->IsWaiting() && lua_->HasQueuedTag()) {
            std::string name;
            std::vector<std::pair<std::string, std::string>> attrs;
            if (!lua_->PopQueuedTag(&name, &attrs)) break;
            if (name == "jump" || name == "call") {
                std::string file, label;
                for (const auto &kv : attrs) {
                    if (kv.first == "file") file = kv.second;
                    else if (kv.first == "label") label = kv.second;
                }
                Log(kLogInfo, "boot queued [" + name + "] file=" + file +
                                  " label=" + label);
                if (name == "call") runner_->Call(file, label);
                else runner_->Jump(file, label);
            } else {
                lua_->DispatchTag(name, attrs, false);
            }
        }
    }
    Log(kLogInfo, "engine: boot sequence finished");
    return true;
}"""
    src = replace_once(src, old_boot, new_boot, "engine_context.cpp BootFramework via AsbRunner")
    p.write_text(src, encoding="utf-8")


def install_regression_tests(root: pathlib.Path, script_dir: pathlib.Path) -> None:
    test_src = script_dir / "legacy_iet_regressions.cpp"
    assert test_src.is_file(), f"Missing {test_src}"
    shutil.copy2(test_src, root / "tests/legacy_iet_regressions.cpp")
    cm = root / "tests/CMakeLists.txt"
    csrc = cm.read_text(encoding="utf-8")
    if "legacy_iet_regressions" not in csrc:
        csrc += (
            "\nadd_executable(legacy_iet_regressions legacy_iet_regressions.cpp)\n"
            "target_link_libraries(legacy_iet_regressions PRIVATE artemis::core)\n"
            "add_test(NAME legacy_iet_regressions COMMAND legacy_iet_regressions)\n"
        )
        cm.write_text(csrc, encoding="utf-8")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("artemis_dir", type=pathlib.Path)
    parser.add_argument("--with-tests", action="store_true")
    args = parser.parse_args()

    root = args.artemis_dir.resolve()
    patch_compositor_zcmp(root)
    patch_compositor_tween_lifecycle(root)
    patch_android_audio_pause(root)
    patch_iet_parser(root)
    patch_asb_parser(root)
    patch_lua_engine(root)
    patch_engine_context(root)
    if args.with_tests:
        install_regression_tests(root, pathlib.Path(__file__).resolve().parent)
    print(f"Applied all KizunaEngine artemis-compat patches cleanly to {root}")


if __name__ == "__main__":
    main()
