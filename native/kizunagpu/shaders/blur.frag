#version 300 es
precision highp float;

in vec2 vUV;

uniform sampler2D uTex;
uniform vec2 uDirection; // (1/width, 0) for horizontal pass, (0, 1/height) for vertical pass
uniform float uRadius;
uniform float uSigma;

out vec4 fragColor;

void main() {
    if (uRadius <= 0.01) {
        fragColor = texture(uTex, vUV);
        return;
    }
    float sigma = (uSigma > 0.01) ? uSigma : max(0.5, uRadius / 2.5);
    float invTwoSigmaSq = 1.0 / (2.0 * sigma * sigma);
    float stepPx = max(1.0, uRadius / 12.0);

    vec4 accum = vec4(0.0);
    float weightSum = 0.0;

    for (int i = -12; i <= 12; ++i) {
        float offsetPx = float(i) * stepPx;
        float w = exp(-(offsetPx * offsetPx) * invTwoSigmaSq);
        vec2 uv = clamp(vUV + uDirection * offsetPx, vec2(0.0), vec2(1.0));
        vec4 s = texture(uTex, uv);
        // Premultiply RGB by alpha during blur so transparent borders never bleed black halos.
        accum += vec4(s.rgb * s.a, s.a) * w;
        weightSum += w;
    }

    vec4 res = accum / max(weightSum, 1e-6);
    if (res.a > 1e-5) {
        res.rgb /= res.a;
    }
    fragColor = res;
}
