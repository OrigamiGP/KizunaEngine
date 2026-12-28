cmake_minimum_required(VERSION 3.22)
project(kizunagpu LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

option(KIZUNAGPU_BUILD_TESTS "Build host C++17 unit tests (parser, affine math, LRU)" OFF)
option(KIZUNAGPU_ENABLE_SANITIZERS "Enable ASan + UBSan for host unit tests" OFF)

# Generate embedded GLSL ES 3.00 header directly from shaders/*.{vert,frag}
# so CI glslangValidator checks and C++ runtime share a single source of truth.
set(SHADER_DIR "${CMAKE_CURRENT_SOURCE_DIR}/shaders")
set(GENERATED_DIR "${CMAKE_CURRENT_BINARY_DIR}/generated")
file(MAKE_DIRECTORY "${GENERATED_DIR}")
set(GENERATED_SHADERS_H "${GENERATED_DIR}/generated_shaders.h")

function(kz_read_shader var_name filename)
    set(full_path "${SHADER_DIR}/${filename}")
    set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${full_path}")
    file(READ "${full_path}" content)
    set(${var_name} "${content}" PARENT_SCOPE)
endfunction()

kz_read_shader(SRC_QUAD_VERT       "quad.vert")
kz_read_shader(SRC_QUAD_FRAG       "quad.frag")
kz_read_shader(SRC_FULLSCREEN_VERT "fullscreen.vert")
kz_read_shader(SRC_BLUR_FRAG       "blur.frag")
kz_read_shader(SRC_TRANSITION_FRAG "transition.frag")
kz_read_shader(SRC_MOTION_FRAG     "motion_blur.frag")
kz_read_shader(SRC_SOLID_FRAG      "solid.frag")

file(WRITE "${GENERATED_SHADERS_H}"
"// Auto-generated from shaders/*.vert and shaders/*.frag by CMake.\n"
"#pragma once\n\n"
"namespace kizunagpu {\n\n"
"static constexpr const char* kShaderQuadVert = R\"KZGLSL(${SRC_QUAD_VERT})KZGLSL\";\n\n"
"static constexpr const char* kShaderQuadFrag = R\"KZGLSL(${SRC_QUAD_FRAG})KZGLSL\";\n\n"
"static constexpr const char* kShaderFullscreenVert = R\"KZGLSL(${SRC_FULLSCREEN_VERT})KZGLSL\";\n\n"
"static constexpr const char* kShaderBlurFrag = R\"KZGLSL(${SRC_BLUR_FRAG})KZGLSL\";\n\n"
"static constexpr const char* kShaderTransitionFrag = R\"KZGLSL(${SRC_TRANSITION_FRAG})KZGLSL\";\n\n"
"static constexpr const char* kShaderMotionBlurFrag = R\"KZGLSL(${SRC_MOTION_FRAG})KZGLSL\";\n\n"
"static constexpr const char* kShaderSolidFrag = R\"KZGLSL(${SRC_SOLID_FRAG})KZGLSL\";\n\n"
"} // namespace kizunagpu\n"
)

# Platform-independent core library (parser, 2D affine math, LRU table).
add_library(kizunagpu_core STATIC
    src/dl_parser.cpp
    src/texture_lru.cpp
)
target_include_directories(kizunagpu_core PUBLIC
    "${CMAKE_CURRENT_SOURCE_DIR}/include"
    "${CMAKE_CURRENT_SOURCE_DIR}/src"
)
target_compile_options(kizunagpu_core PRIVATE -Wall -Wextra -Werror)

if(ANDROID)
    add_library(kizunagpu SHARED
        src/gl_renderer.cpp
        src/c_api.cpp
        src/jni_bridge.cpp
    )
    target_include_directories(kizunagpu PRIVATE
        "${CMAKE_CURRENT_SOURCE_DIR}/include"
        "${CMAKE_CURRENT_SOURCE_DIR}/src"
        "${GENERATED_DIR}"
    )
    target_compile_options(kizunagpu PRIVATE
        -Wall -Wextra -Werror
        -fvisibility=hidden
    )
    target_link_libraries(kizunagpu PRIVATE
        kizunagpu_core
        EGL
        GLESv3
        android
        log
    )
    target_link_options(kizunagpu PRIVATE
        -Wl,-z,max-page-size=16384
        -Wl,--gc-sections
    )
endif()

if(KIZUNAGPU_BUILD_TESTS)
    add_executable(kizunagpu_test
        tests/kizunagpu_test.cpp
    )
    target_link_libraries(kizunagpu_test PRIVATE kizunagpu_core)
    target_compile_options(kizunagpu_test PRIVATE -Wall -Wextra -Werror)
    if(KIZUNAGPU_ENABLE_SANITIZERS)
        target_compile_options(kizunagpu_core PRIVATE -fsanitize=address,undefined -fno-omit-frame-pointer)
        target_compile_options(kizunagpu_test PRIVATE -fsanitize=address,undefined -fno-omit-frame-pointer)
        target_link_options(kizunagpu_test PRIVATE -fsanitize=address,undefined)
    endif()
    enable_testing()
    add_test(NAME kizunagpu_unit_tests COMMAND kizunagpu_test)
endif()
