#version 300 es
precision highp float;

in vec2 vUV;

uniform sampler2D uPrevTex;
uniform sampler2D uCurTex;
uniform sampler2D uMaskTex;

// Transition types matching core/gpu.go (and NekoSDK4th op=9):
//   0  = None
//   1  = Fade
//   2  = BitmapFade (grayscale rule mask)
//   40 = Blur3 (prev & cur already pre-blurred by BlurPass before this shader -> Fade)
//   53 = Zoom3 (1.0->1.5 prev + 1.5->1.0 cur)
//   54 = ZyamiZyami1 (TV-static noise dissolve)
uniform int uTransType;
uniform float uProgress;
uniform float uParam0;
uniform float uParam1;

out vec4 fragColor;

float hashNoise(vec2 p) {
    return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453123);
}

void main() {
    float u = clamp(uProgress, 0.0, 1.0);

    if (uTransType == 0) {
        fragColor = texture(uCurTex, vUV);
        return;
    }

    if (uTransType == 2) {
        // CTrans3DBitmapFade: grayscale rule mask wipe with smooth feather band.
        vec4 prevCol = texture(uPrevTex, vUV);
        vec4 curCol = texture(uCurTex, vUV);
        float m = texture(uMaskTex, vUV).r;
        if (uParam1 > 0.5) {
            m = 1.0 - m;
        }
        float soft = clamp((uParam0 > 0.001) ? uParam0 : 0.15, 0.001, 0.5);
        float edge = mix(-soft, 1.0 + soft, u);
        float blend = clamp((edge - m) / soft, 0.0, 1.0);
        fragColor = mix(prevCol, curCol, blend);
        return;
    }

    if (uTransType == 53) {
        // CTrans3DZoom3 (rinjin.exe 0x50e645 / 0x5cf976):
        //   scalePrev = 1.0 + delta * sin(u * PI / 2)
        //   scaleCur  = (1.0 + delta) - delta * sin(u * PI / 2)
        float delta = (uParam0 > 0.001) ? uParam0 : 0.5;
        float s = sin(u * 1.57079632679);
        float scalePrev = 1.0 + delta * s;
        float scaleCur = (1.0 + delta) - delta * s;
        vec2 uvPrev = clamp((vUV - vec2(0.5)) / scalePrev + vec2(0.5), vec2(0.0), vec2(1.0));
        vec2 uvCur = clamp((vUV - vec2(0.5)) / scaleCur + vec2(0.5), vec2(0.0), vec2(1.0));
        vec4 prevCol = texture(uPrevTex, uvPrev);
        vec4 curCol = texture(uCurTex, uvCur);
        fragColor = mix(prevCol, curCol, u);
        return;
    }

    if (uTransType == 54) {
        // CTrans3DZyamiZyami1 (rinjin.exe 0x59d99c): TV-static noise dissolve.
        vec4 prevCol = texture(uPrevTex, vUV);
        vec4 curCol = texture(uCurTex, vUV);
        float grain = max(1.0, uParam0);
        vec2 cell = floor(gl_FragCoord.xy / grain);
        float n = hashNoise(cell + vec2(uParam1 * 13.7, uParam1 * 7.3));
        float mask = step(n, u);
        float staticAmp = sin(u * 3.14159265359) * 0.25;
        vec4 baseCol = mix(prevCol, curCol, mask);
        fragColor = vec4(mix(baseCol.rgb, vec3(n), staticAmp), mix(prevCol.a, curCol.a, mask));
        return;
    }

    // Default (Fade=1 and pre-blurred Blur3=40): linear crossfade.
    vec4 prevCol = texture(uPrevTex, vUV);
    vec4 curCol = texture(uCurTex, vUV);
    fragColor = mix(prevCol, curCol, u);
}
