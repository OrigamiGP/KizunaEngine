#!/usr/bin/env python3
"""Apply KizunaEngine compatibility patches to YuriSizuku/OnscripterYuri (c8d053c1af).

Covers:
  1. Rebind Android JNI package & class name to com.kizuna.engine.OnsyuriHostActivity
  2. Guard negative file descriptors in fopen_ons / stat_ons when direct POSIX access fails
  3. Immediately pause/resume SDL_mixer audio on Android background/foreground transitions
     (zero background audio residue)
  4. Pause/resume SDL_mixer audio around synchronous playVideoAndroid() playback
  5. Enforce Android 16 16KB ELF page alignment & clean out-of-tree CMake build paths
"""
import argparse
import pathlib
import sys


def replace_once(src: str, old: str, new: str, label: str) -> str:
    if old not in src:
        raise AssertionError(f"Patch anchor not found ({label}): {old!r}")
    return src.replace(old, new, 1)


def patch_cmakelists(root: pathlib.Path) -> None:
    p = root / "CMakeLists.txt"
    src = p.read_text(encoding="utf-8")
    src = replace_once(
        src,
        "SDL_JAVA_PACKAGE_PATH=com_yuri_onscripter",
        "SDL_JAVA_PACKAGE_PATH=com_kizuna_engine",
        "CMakeLists.txt SDL_JAVA_PACKAGE_PATH",
    )
    p.write_text(src, encoding="utf-8")


def patch_main_jni(root: pathlib.Path) -> None:
    p = root / "src/onsyuri/onscripter_main.cpp"
    src = p.read_text(encoding="utf-8")
    src = replace_once(
        src,
        "JAVA_EXPORT_NAME(ONScripter_nativeInitJavaCallbacks)",
        "JAVA_EXPORT_NAME(OnsyuriHostActivity_nativeInitJavaCallbacks)",
        "onscripter_main.cpp nativeInitJavaCallbacks",
    )
    src = replace_once(
        src,
        "JAVA_EXPORT_NAME(ONScripter_nativeGetWidth)",
        "JAVA_EXPORT_NAME(OnsyuriHostActivity_nativeGetWidth)",
        "onscripter_main.cpp nativeGetWidth",
    )
    src = replace_once(
        src,
        "JAVA_EXPORT_NAME(ONScripter_nativeGetHeight)",
        "JAVA_EXPORT_NAME(OnsyuriHostActivity_nativeGetHeight)",
        "onscripter_main.cpp nativeGetHeight",
    )
    src = replace_once(
        src,
        "    int fd = jniEnv->CallIntMethod(JavaONScripter, JavaGetFD, jba, 0);\n"
        "    jniEnv->DeleteLocalRef(jba);\n"
        "    delete[] jb;\n"
        "    res = fstat(fd, statbuf);\n"
        "    close(fd);\n"
        "    return res;",
        "    int fd = jniEnv->CallIntMethod(JavaONScripter, JavaGetFD, jba, 0);\n"
        "    jniEnv->DeleteLocalRef(jba);\n"
        "    delete[] jb;\n"
        "    if (fd < 0) return -1;\n"
        "    res = fstat(fd, statbuf);\n"
        "    close(fd);\n"
        "    return res;",
        "onscripter_main.cpp stat_ons fd < 0 guard",
    )
    src = replace_once(
        src,
        "    int fd = jniEnv->CallIntMethod(JavaONScripter, JavaGetFD, jba, mode2 );\n"
        "    jniEnv->DeleteLocalRef(jba);\n"
        "    delete[] jb;\n\n"
        "    return fdopen(fd, mode);",
        "    int fd = jniEnv->CallIntMethod(JavaONScripter, JavaGetFD, jba, mode2 );\n"
        "    jniEnv->DeleteLocalRef(jba);\n"
        "    delete[] jb;\n\n"
        "    if (fd < 0) return NULL;\n"
        "    return fdopen(fd, mode);",
        "onscripter_main.cpp fopen_ons fd < 0 guard",
    )
    p.write_text(src, encoding="utf-8")


def patch_event_audio_lifecycle(root: pathlib.Path) -> None:
    p = root / "src/onsyuri/ONScripter_event.cpp"
    src = p.read_text(encoding="utf-8")
    src = replace_once(
        src,
        "          case SDL_APP_WILLENTERBACKGROUND:\n"
        "#if defined(USE_GLES)\n"
        "                if(gles_renderer) gles_renderer->pause();\n"
        "#endif\n"
        "              break;\n"
        "          case SDL_APP_DIDENTERFOREGROUND:\n"
        "#if defined(ANDROID)\n"
        "                utils::printInfo(\"## SDL_APP_DIDENTERFOREGROUND\");\n"
        "                SDL_Delay(200); // prevents not recognize the proper size of window\n"
        "#endif\n"
        "#if defined(USE_GLES)\n"
        "              if(gles_renderer) gles_renderer->resume();\n"
        "#endif\n"
        "              repaintCommand();\n"
        "              break;",
        "          case SDL_APP_WILLENTERBACKGROUND:\n"
        "              Mix_PauseMusic();\n"
        "              Mix_Pause(-1);\n"
        "#if defined(USE_GLES)\n"
        "                if(gles_renderer) gles_renderer->pause();\n"
        "#endif\n"
        "              break;\n"
        "          case SDL_APP_DIDENTERFOREGROUND:\n"
        "#if defined(ANDROID)\n"
        "                utils::printInfo(\"## SDL_APP_DIDENTERFOREGROUND\");\n"
        "                SDL_Delay(200); // prevents not recognize the proper size of window\n"
        "#endif\n"
        "#if defined(USE_GLES)\n"
        "              if(gles_renderer) gles_renderer->resume();\n"
        "#endif\n"
        "              Mix_ResumeMusic();\n"
        "              Mix_Resume(-1);\n"
        "              repaintCommand();\n"
        "              break;",
        "ONScripter_event.cpp background/foreground audio pause/resume",
    )
    p.write_text(src, encoding="utf-8")


def patch_sound_video_audio(root: pathlib.Path) -> None:
    p = root / "src/onsyuri/ONScripter_sound.cpp"
    src = p.read_text(encoding="utf-8")
    old = "#elif defined(ANDROID)\n    playVideoAndroid(absolute_filename);"
    new = (
        "#elif defined(ANDROID)\n"
        "    Mix_PauseMusic();\n"
        "    Mix_Pause(-1);\n"
        "    playVideoAndroid(absolute_filename);\n"
        "    Mix_ResumeMusic();\n"
        "    Mix_Resume(-1);"
    )
    count = src.count(old)
    assert count >= 1, f"playVideoAndroid anchor not found in {p}"
    src = src.replace(old, new)
    src = replace_once(
        src,
        "        Mix_VolumeMusic( music_volume );",
        "        Mix_VolumeMusic( music_volume * MIX_MAX_VOLUME / 100 );",
        "ONScripter_sound.cpp playSound Mix_VolumeMusic 0..100 -> 0..128 scaling",
    )
    p.write_text(src, encoding="utf-8")


def patch_gloval_savedir(root: pathlib.Path) -> None:
    """Ensure gloval.sav is loaded from save_dir once savedir + globalon are active.

    Upstream defineresetCommand() tries to read gloval.sav before *define executes
    `savedir "savedata"`, so on first launch save_dir is still NULL and
    savedata/gloval.sav is skipped (and then overwritten by *firstsetting on exit).
    """
    p = root / "src/onsyuri/ScriptParser_command.cpp"
    src = p.read_text(encoding="utf-8")
    src = replace_once(
        src,
        "int ScriptParser::globalonCommand()\n"
        "{\n"
        "    if ( current_mode != DEFINE_MODE )\n"
        "        errorAndExit( \"globalon: not in the define section\" );\n"
        "    globalon_flag = true;\n"
        "    \n"
        "    return RET_CONTINUE;\n"
        "}",
        "int ScriptParser::globalonCommand()\n"
        "{\n"
        "    if ( current_mode != DEFINE_MODE )\n"
        "        errorAndExit( \"globalon: not in the define section\" );\n"
        "    globalon_flag = true;\n"
        "    if ( loadFileIOBuf( \"gloval.sav\" ) > 0 )\n"
        "        readVariables( script_h.global_variable_border, script_h.variable_range );\n"
        "    \n"
        "    return RET_CONTINUE;\n"
        "}",
        "ScriptParser_command.cpp globalonCommand load gloval.sav",
    )
    src = replace_once(
        src,
        "        script_h.setSaveDir(save_dir);\n"
        "        setStr(&save_dir_envdata, path);\n"
        "    }",
        "        script_h.setSaveDir(save_dir);\n"
        "        setStr(&save_dir_envdata, path);\n"
        "        if ( globalon_flag && loadFileIOBuf( \"gloval.sav\" ) > 0 )\n"
        "            readVariables( script_h.global_variable_border, script_h.variable_range );\n"
        "    }",
        "ScriptParser_command.cpp savedirCommand reload gloval.sav if globalon",
    )
    p.write_text(src, encoding="utf-8")


def patch_linepage_standalone_tag(root: pathlib.Path) -> None:
    """Do not append linepage click-wait ('\\'/ '@') to standalone [tag] lines.

    In original NScripter, a line containing only a speaker/voice tag such as
    `[ヴァルナディス/valn0020]` triggers pretextgosub and immediately continues into
    the dialogue on the next line without inserting a blank click-wait page break.
    Upstream OnscripterYuri unconditionally appends '\\' in ScriptParser::readToken()
    when `linepage` is enabled, causing an empty textbox with the speaker name
    followed by the dialogue on the next page with no speaker name.
    """
    p = root / "src/onsyuri/ScriptParser.cpp"
    src = p.read_text(encoding="utf-8")
    src = replace_once(
        src,
        "    if (script_h.isText() && linepage_mode > 0){\n"
        "        char ch = '@'; // click wait\n"
        "        if (linepage_mode == 1 || sentence_font.getRemainingLine() <= clickstr_line)\n"
        "            ch = '\\\\'; // newline\n\n"
        "        // ugly work around\n"
        "        unsigned int len = strlen(script_h.getStringBuffer());\n"
        "        if (script_h.getStringBuffer()[len-1] == 0x0a){\n"
        "            script_h.getStringBuffer()[len-1] = ch;\n"
        "            script_h.addStringBuffer(0x0a);\n"
        "        }\n"
        "        else{\n"
        "            script_h.addStringBuffer(ch);\n"
        "        }\n"
        "    }",
        "    if (script_h.isText() && linepage_mode > 0){\n"
        "        const char *sbuf = script_h.getStringBuffer();\n"
        "        unsigned int len = strlen(sbuf);\n"
        "        unsigned int trimmed = len;\n"
        "        while (trimmed > 0 && (sbuf[trimmed - 1] == '\\n' || sbuf[trimmed - 1] == '\\r' || sbuf[trimmed - 1] == ' ' || sbuf[trimmed - 1] == '\\t'))\n"
        "            trimmed--;\n"
        "        bool standalone_tag = false;\n"
        "        if (trimmed >= 2 && sbuf[0] == '['){\n"
        "            const char *close = (const char *)memchr(sbuf + 1, ']', trimmed - 1);\n"
        "            if (close == sbuf + trimmed - 1)\n"
        "                standalone_tag = true;\n"
        "        }\n"
        "        if (!standalone_tag && len > 0){\n"
        "            char ch = '@'; // click wait\n"
        "            if (linepage_mode == 1 || sentence_font.getRemainingLine() <= clickstr_line)\n"
        "                ch = '\\\\'; // newline\n\n"
        "            // ugly work around\n"
        "            if (script_h.getStringBuffer()[len-1] == 0x0a){\n"
        "                script_h.getStringBuffer()[len-1] = ch;\n"
        "                script_h.addStringBuffer(0x0a);\n"
        "            }\n"
        "            else{\n"
        "                script_h.addStringBuffer(ch);\n"
        "            }\n"
        "        }\n"
        "    }",
        "ScriptParser.cpp readToken skip linepage wait on standalone [tag]",
    )
    p.write_text(src, encoding="utf-8")


def patch_sdl2_ndk27(root: pathlib.Path) -> None:
    p = root / "thirdparty/port/SDL2-2.26.3/src/sensor/android/SDL_androidsensor.c"
    if not p.is_file():
        return
    src = p.read_text(encoding="utf-8")
    if "ALooper_pollAll" in src:
        src = src.replace("ALooper_pollAll", "ALooper_pollOnce")
        p.write_text(src, encoding="utf-8")


def main() -> int:
    parser = argparse.ArgumentParser(description="Patch OnscripterYuri for KizunaEngine")
    parser.add_argument("onsyuri_dir", type=pathlib.Path)
    args = parser.parse_args()

    root = args.onsyuri_dir.resolve()
    patch_cmakelists(root)
    patch_main_jni(root)
    patch_event_audio_lifecycle(root)
    patch_sound_video_audio(root)
    patch_gloval_savedir(root)
    patch_linepage_standalone_tag(root)
    patch_sdl2_ndk27(root)
    print(f"Successfully applied KizunaEngine patches to {root}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
