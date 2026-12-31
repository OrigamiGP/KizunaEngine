// legacy_iet_regressions.cpp — verifies KizunaEngine's 9 artemis-compat engine fixes
// for legacy iMel plain-text .iet/.txt titles using 100% synthetic fixtures.
#include "core/engine_context.h"
#include "log/logger.h"
#include "pack/sha1.h"
#include "render/compositor.h"
#include "script/asb_parser.h"
#include "script/iet_parser.h"
#include "script/lua_engine.h"
#include "script/preprocess.h"

#include <chrono>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <string>
#include <vector>

namespace fs = std::filesystem;

namespace {

int failures = 0;

void Check(bool ok, const char *what) {
    if (!ok) {
        ++failures;
        std::cerr << "FAIL: " << what << "\n";
    }
}

void Put32(std::vector<uint8_t> &out, uint32_t v) {
    out.push_back(v & 0xFF);
    out.push_back((v >> 8) & 0xFF);
    out.push_back((v >> 16) & 0xFF);
    out.push_back((v >> 24) & 0xFF);
}

struct FileSpec {
    std::string name;
    std::string data;
};

std::vector<uint8_t> BuildPack(const std::vector<FileSpec> &files) {
    std::vector<uint8_t> records;
    for (const auto &f : files) {
        Put32(records, static_cast<uint32_t>(f.name.size()));
        records.insert(records.end(), f.name.begin(), f.name.end());
        Put32(records, 0);
        Put32(records, 0);
        Put32(records, static_cast<uint32_t>(f.data.size()));
    }
    const uint32_t index_size = static_cast<uint32_t>(records.size()) + 4;
    const uint32_t data_start = 7 + index_size;
    std::vector<uint8_t> data;
    size_t record_pos = 0;
    for (const auto &f : files) {
        const uint32_t off = data_start + static_cast<uint32_t>(data.size());
        const size_t field = record_pos + 4 + f.name.size() + 4;
        records[field + 0] = off & 0xFF;
        records[field + 1] = (off >> 8) & 0xFF;
        records[field + 2] = (off >> 16) & 0xFF;
        records[field + 3] = (off >> 24) & 0xFF;
        data.insert(data.end(), f.data.begin(), f.data.end());
        record_pos += 4 + f.name.size() + 12;
    }
    std::vector<uint8_t> hashed;
    Put32(hashed, static_cast<uint32_t>(files.size()));
    hashed.insert(hashed.end(), records.begin(), records.end());
    std::vector<uint8_t> key(20);
    artc::Sha1(hashed.data(), hashed.size(), key.data());
    size_t offset = 0;
    for (const auto &f : files) {
        for (size_t i = 0; i < f.data.size(); ++i)
            data[offset + i] ^= key[i % key.size()];
        offset += f.data.size();
    }
    std::vector<uint8_t> out;
    out.push_back('p');
    out.push_back('f');
    out.push_back('8');
    Put32(out, index_size);
    Put32(out, static_cast<uint32_t>(files.size()));
    out.insert(out.end(), records.begin(), records.end());
    out.insert(out.end(), data.begin(), data.end());
    return out;
}

} // namespace

int main() {
    // 1) ParseIetInstruction tolerates whitespace before & after '=' (e.g. face = "a.ttf", x= -400)
    {
        std::string tag;
        std::vector<std::pair<std::string, std::string>> attrs;
        artc::ParseIetInstruction("ev ev01 face   = \"a.ttf\" x= -400 y=-100", tag, attrs);
        std::string fv, xv, yv;
        for (const auto &kv : attrs) {
            if (kv.first == "face") fv = kv.second;
            if (kv.first == "x") xv = kv.second;
            if (kv.first == "y") yv = kv.second;
        }
        Check(tag == "ev" && fv == "a.ttf" && xv == "-400" && yv == "-100",
              "ParseIetInstruction parses whitespace around '='");
    }

    // 1b) ParseIetScript joins multi-line [font ... ] tags with inline // comments
    {
        const std::string raw =
            "[chgmsg id=\"600.2.100\"]\n"
            "\t[font\n"
            "\t\tface         = \"image/font/KizunaVN.ttf\"\n"
            "\t\tleft         = \"352\"\t//372\n"
            "\t\twidth        = \"320\"\t// 280\n"
            "\t\tsize         = \"20\"\n"
            "\t]\n"
            "[/chgmsg]\n";
        artc::AsbScript script;
        Check(artc::ParseIetScript(raw, &script), "ParseIetScript parses multi-line [font] tag");
        bool saw_font = false, saw_text = false;
        std::string fface, fleft, fwidth, fsize;
        for (const auto &ln : script.lines) {
            if (ln.command == "\x01TEXT") saw_text = true;
            if (ln.command == "font") {
                saw_font = true;
                for (const auto &kv : ln.attrs) {
                    if (kv.first == "face") fface = kv.second;
                    if (kv.first == "left") fleft = kv.second;
                    if (kv.first == "width") fwidth = kv.second;
                    if (kv.first == "size") fsize = kv.second;
                }
            }
        }
        Check(saw_font && !saw_text && fface == "image/font/KizunaVN.ttf" &&
                  fleft == "352" && fwidth == "320" && fsize == "20",
              "multi-line [font] parses attrs cleanly with zero TEXT leakage");

        // 1c) Malformed quote on a single-line tag (e.g. [var name="t.menu data="0"])
        //     must never enter multi-line mode and swallow subsequent labels like *last.
        const std::string broken_quote =
            "[var name=\"t.menu data=\"0\"]\n"
            "[return]\n"
            "*last\n"
            "[return]\n";
        artc::AsbScript bq_script;
        Check(artc::ParseIetScript(broken_quote, &bq_script),
              "ParseIetScript survives broken quote in single-line tag");
        bool saw_last_label = false, bq_text = false;
        for (const auto &kv : bq_script.labels)
            if (kv.first == "last") saw_last_label = true;
        for (const auto &ln : bq_script.lines)
            if (ln.command == "\x01TEXT") bq_text = true;
        Check(saw_last_label && !bq_text,
              "broken-quote single-line tag preserves *last label and leaks zero TEXT");

        // 1d) Trailing tag after `*/` block-comment close (e.g. `*/[/if]`) must be parsed,
        //     and an unclosed single-line tag typo (e.g. `[ev ev_com_30a` missing `]`)
        //     followed by `[name ...]` must recover cleanly instead of swallowing the file.
        const std::string bc_and_unclosed =
            "[if estimate=\"$t.a == 0\"]\n"
            "/* commented branch\n"
            "*/[/if]\n"
            "[ev ev_com_30a\n"
            "[name Hero]\n"
            "Dialogue survived!\n"
            "*last\n"
            "[return]\n";
        artc::AsbScript bcu_script;
        Check(artc::ParseIetScript(bc_and_unclosed, &bcu_script),
              "ParseIetScript handles trailing tag after */ and unclosed [ev typo");
        bool saw_if_closed = false, saw_ev = false, saw_name = false, saw_dialogue = false, saw_bcu_last = false;
        for (const auto &kv : bcu_script.labels)
            if (kv.first == "last") saw_bcu_last = true;
        for (const auto &ln : bcu_script.lines) {
            if (ln.command == "if") {
                for (const auto &kv : ln.attrs)
                    if (kv.first == "\x0bindex" && kv.second == "1") saw_if_closed = true;
            }
            if (ln.command == "ev") saw_ev = true;
            if (ln.command == "name") saw_name = true;
            if (ln.command == "\x01TEXT") {
                for (const auto &kv : ln.attrs)
                    if (kv.first == "text" && kv.second == "Dialogue survived!") saw_dialogue = true;
            }
        }
        Check(saw_if_closed && saw_ev && saw_name && saw_dialogue && saw_bcu_last,
              "trailing */[/if] and unclosed [ev typo preserve /if target, ev, name, dialogue, and *last");
    }

    // 2) ParseIetScript trims indented comments, ; comments, indented [lua]/[/lua],
    //    indented [tag], and splits inline tags on plain-text scenario lines.
    {
        const std::string raw =
            "\t// indented slash comment\n"
            "\t; indented semicolon comment\n"
            "; leading semicolon comment\n"
            "\t[lua]\n"
            "\tfunction helper_ok() return 42 end\n"
            "\t[/lua]\n"
            "[if estimate=\"$t.flag == 1\"]\n"
            "\t[var name=\"t.taken\" data=\"1\"]\n"
            "[/if]\n"
            "Hello [ruby text=\"hi\"]world[/ruby]![eol]\n";
        artc::AsbScript script;
        Check(artc::ParseIetScript(raw, &script), "ParseIetScript parses indented/inline fixture");
        bool saw_lua = false, saw_comment_text = false, saw_var = false;
        std::vector<std::string> cmds;
        for (const auto &ln : script.lines) {
            cmds.push_back(ln.command);
            if (ln.command == "\x02LUA") saw_lua = true;
            if (ln.command == "var") saw_var = true;
            if (ln.command == "\x01TEXT") {
                for (const auto &kv : ln.attrs) {
                    if (kv.first == "text" &&
                        (kv.second.find("comment") != std::string::npos))
                        saw_comment_text = true;
                }
            }
        }
        Check(saw_lua, "indented [lua]/[/lua] closes cleanly");
        Check(saw_var, "indented [var] inside [if] parses as tag, not TEXT");
        Check(!saw_comment_text, "indented // and ; comments never leak as TEXT");
        // Expect inline sequence: \x01TEXT("Hello "), ruby, \x01TEXT("world"), /ruby, \x01TEXT("!"), eol
        bool found_eol = false, found_ruby = false;
        for (const auto &c : cmds) {
            if (c == "eol") found_eol = true;
            if (c == "ruby") found_ruby = true;
        }
        Check(found_ruby && found_eol, "inline [ruby] and trailing [eol] split off plain-text line");
    }

    // 3) Full BootFramework + macroadd + g.system_init=="0" + dynamic calllua +
    //    FilterTag $var + 16-bit random + get_layer_info + standalone rollover + font stack
    const auto dir = fs::temp_directory_path() /
                     ("artc_legacy_iet_" +
                      std::to_string(std::chrono::steady_clock::now().time_since_epoch().count()));
    fs::create_directories(dir);
    const std::string pack_path = (dir / "root.pfs").string();

    const std::string first_iet = R"([lua]
function initLua(e)
    assert(e:var("g.system_init") == "0", "g.system_init must default to '0'")
    e:tag{"var", name="g.system_init", data="1"}
    -- 16-bit random check
    for i = 1, 64 do
        local r = e:random()
        assert(r >= 0 and r <= 32767, "e:random() must be 16-bit 0..32767")
    end
    -- Missing layer get_layer_info returns "0" on first query
    e:tag{"var", name="t.missing_ly", system="get_layer_info", id="nonexistent.1"}
    assert(tonumber(e:var("t.missing_ly.width")) == 0, "missing layer width must be numeric 0")

    -- Tag filter $var expansion + \x01TEXT -> print dispatch
    printed_lines = {}
    eol_count = 0
    bgm_seen = ""
    tags = {
        bgm = function(e, p) bgm_seen = p.file; return 1 end,
        print = function(e, p) printed_lines[#printed_lines + 1] = p.data; return 1 end,
        eol = function(e, p) eol_count = eol_count + 1; return 1 end,
    }
    e:setTagFilter(tags)

    -- Register macros from macro.iet
    e:tag{"macroadd", file="system/macro.iet"}
end
function dyn_cb(e, p)
    dyn_called = true
end
function on_over(e, p)
    touch_cursor = p.com
end
function on_click(e, p)
    clicked_cursor = touch_cursor
end
[/lua]
[calllua function="initLua"]
[call file="system/msg.iet"]
[if estimate="$g.reset == 0"]
	[jump file="system/logo.iet"]
[elseif estimate="$g.reset == 1"]
	[var name="t.wrong_branch" data="1"]
[/if]
[stop]
)";

    const std::string macro_iet =
        "*my_macro\n"
        "[var name=\"t.macro_ran\" data=\"1\"]\n"
        "[return]\n"
        "*last\n"
        "[return]\n";

    const std::string msg_iet =
        "[var name=\"t.msg_ran\" data=\"1\"]\n"
        "[return]\n";

    const std::string logo_iet =
        "[var name=\"t.tmp.bgm\" data=\"bgm17\"]\n"
        "[bgm file=\"$t.tmp.bgm\"]\n"
        "[var name=\"t.dyn\" data=\"dyn_cb\"]\n"
        "[calllua function=\"$t.dyn\"]\n"
        "[my_macro]\n"
        "First line[eol]\n"
        "[stop]\n";

    {
        const auto bytes = BuildPack({
            {"system.ini", "[ANDROID]\nWIDTH=1280\nHEIGHT=720\n"},
            {"system/first.iet", first_iet},
            {"system/macro.iet", macro_iet},
            {"system/msg.iet", msg_iet},
            {"system/logo.iet", logo_iet},
        });
        std::ofstream out(pack_path, std::ios::binary | std::ios::trunc);
        out.write(reinterpret_cast<const char *>(bytes.data()),
                  static_cast<std::streamsize>(bytes.size()));
    }

    artc::EngineContext ctx;
    Check(ctx.Open(pack_path, "android") && ctx.Start(false), "open & start synthetic legacy pack");
    Check(ctx.BootFramework(true), "BootFramework runs first.iet via AsbRunner");
    Check(ctx.runner().CurrentFile() == "system/logo.iet",
          "BootFramework jumped to system/logo.iet via [if estimate='$g.reset == 0']");

    // Step logo.iet to [stop]
    for (int i = 0; i < 64 && ctx.runner().Loaded() && !ctx.runner().Halted(); ++i) {
        ctx.runner().ExecuteLine(ctx.lua());
    }

    Check(ctx.lua().DoString(R"(
        assert(e:var("t.msg_ran") == "1", "msg.iet ran during boot")
        assert(e:var("t.wrong_branch") == "", "elseif branch in first.iet was NOT taken")
        assert(bgm_seen == "bgm17", "FilterTag resolved $t.tmp.bgm -> bgm17")
        assert(dyn_called == true, "calllua resolved $t.dyn -> dyn_cb")
        assert(e:var("t.macro_ran") == "1", "macroadd registered *my_macro")
        assert(#printed_lines == 1 and printed_lines[1] == "First line", "plain text dispatched print")
        assert(eol_count == 1, "inline [eol] dispatched after print")
    )", "verify legacy boot/text/macro/filter"),
          "all legacy boot/text/macro/filter assertions passed");

    // 4) Standalone rollover event survives group disable -> enable & fires before click,
    //    and mode="reset" clears all event types under the subtree.
    Check(ctx.lua().DoString(R"(
        e:tag{"lyc", id="500.1.0", width=100, height=50, color="FFFFFFFF"}
        e:tag{"lyprop", id="500.1.0", left=10, top=10}
        e:tag{"lyevent", id="500.1.0", type="click", mode="init", handler="calllua", ["function"]="on_click", lua="on_click", com="btn_page2"}
        e:tag{"lyevent", id="500.1.0", type="rollover", mode="init", handler="calllua", ["function"]="on_over", com="btn_page2"}
        e:tag{"lyevent", id="500.1.0", type="click", mode="disable"}
        e:tag{"lyevent", id="500.1.0", type="rollover", mode="disable"}
        e:tag{"lyevent", id="500", type="click", mode="disable"}
        e:tag{"lyevent", id="500", type="rollover", mode="disable"}
        e:tag{"lyevent", id="500", type="click", mode="enable"}
        e:tag{"lyevent", id="500", type="rollover", mode="enable"}
    )", "register standalone rollover+click with disable/enable"),
          "registered standalone rollover+click button with group disable->enable");
    for (auto &l : const_cast<std::vector<artc::Layer> &>(ctx.compositor().Layers())) {
        if (l.id == "500.1.0") {
            l.texture = 1;
            if (l.w <= 0) l.w = 100;
            if (l.h <= 0) l.h = 50;
        }
    }
    ctx.lua().ClickAt(50.f, 30.f);
    ctx.lua().RunEnterFrame();
    Check(ctx.lua().DoString(R"(
        assert(touch_cursor == "btn_page2", "standalone rollover re-enabled after group disable->enable")
        assert(clicked_cursor == "btn_page2", "click handler observed cursor set by rollover")
        touch_cursor = nil; clicked_cursor = nil
        e:tag{"lyevent", id="500", mode="reset"}
    )", "verify touch rollover and reset"),
          "standalone rollover fires after group disable->enable and reset clears events");
    ctx.lua().ClickAt(50.f, 30.f);
    ctx.lua().RunEnterFrame();
    Check(ctx.lua().DoString(R"(
        assert(touch_cursor == nil and clicked_cursor == nil, "mode=reset cleared all 500.* events")
    )", "verify mode=reset"),
          "mode=reset removed all click & rollover handlers under 500");

    // 5) Font stack: [font size=32 color=...] ... [/font] preserves base layer geometry
    {
        std::vector<std::string> print_logs;
        artc::SetLogSink([&](int, const std::string &m) {
            if (m.find("print: layer=adv ") != std::string::npos) print_logs.push_back(m);
        });
        Check(ctx.lua().DoString(R"(
            e:setTagFilter(nil)
            e:tag{"fontdefault", left=590, top=310, width=1180, height=620, size=24}
            e:tag{"chgmsg", id="adv", layered="0"}
            e:tag{"fontinit"}
            e:tag{"font", left=294, top=568, width=760, height=152, size=30}
            e:tag{"font", size=32, color="FFCC00"}
            e:tag{"print", data="A"}
            e:tag{"/font"}
            e:tag{"print", data="B"}
            e:tag{"/chgmsg"}
        )", "font stack push/pop"),
              "font stack push/pop executes without error");
        artc::SetLogSink(nullptr);
        Check(print_logs.size() == 2 &&
                  print_logs[0].find("wrap=760(rect) size=32") != std::string::npos &&
                  print_logs[1].find("wrap=760(rect) size=30") != std::string::npos,
              "nested [font] inherits width=760 and [/font] restores width=760 size=30");
    }

    // 6) [anime mode="init"] and [lydel] cancel stale running lytweens so switching
    //    from a zoomed/scrolling CG to a normal CG does not drag the new CG off-screen.
    {
        auto &comp = ctx.compositor();
        comp.SetAnimeFrame("1.0.0.0.0", "init", "", 0, -1, {}, 1000.0);
        comp.AddTween("1.0.0.0.0",
                      {{"param", "left"}, {"from", "-328"}, {"to", "72"}, {"time", "20000"}},
                      1000.0);
        comp.AddTween("1.0.0.0.0",
                      {{"param", "top"}, {"from", "-326"}, {"to", "-326"}, {"time", "20000"}},
                      1000.0);
        comp.SetProps("1.0.0.0.0",
                      {{"anchorx", "640"}, {"anchory", "480"}, {"xscale", "130"}, {"yscale", "130"}});
        comp.Update(3000.0);
        const auto mid = comp.GetLayerInfo("1.0.0.0.0");
        Check(mid.found && mid.top < -300.f, "panning CG tween moves layer during scroll");

        // Switch to a new normal full-screen CG via anime mode=init + lyprop left=0, top=0
        comp.SetAnimeFrame("1.0.0.0.0", "init", "", 0, -1, {}, 4000.0);
        comp.SetProps("1.0.0.0.0", {{"anchorx", "640"}, {"anchory", "360"},
                                    {"xscale", "100"}, {"yscale", "100"},
                                    {"left", "0"}, {"top", "0"}});
        comp.Update(6000.0);
        const auto after = comp.GetLayerInfo("1.0.0.0.0");
        Check(after.found && after.left == 0.f && after.top == 0.f,
              "anime mode=init cancels stale lytweens so new CG stays at (0,0)");

        // DeleteLayer also clears subtree tweens
        comp.AddTween("1.0.0.0.0",
                      {{"param", "left"}, {"from", "-200"}, {"to", "200"}, {"time", "10000"}},
                      6000.0);
        comp.DeleteLayer("1.0.0");
        comp.SetProps("1.0.0.0.0", {{"left", "0"}, {"top", "0"}});
        comp.Update(8000.0);
        const auto after_del = comp.GetLayerInfo("1.0.0.0.0");
        Check(after_del.found && after_del.left == 0.f,
              "DeleteLayer clears subtree tweens before layer id is recreated");
    }

    ctx.Shutdown();
    fs::remove_all(dir);
    return failures ? 1 : 0;
}
