#version 300 es
precision highp float;

in vec2 vUV;

uniform sampler2D uCurTex;
uniform sampler2D uAccumTex;
uniform float uPersistence;

out vec4 fragColor;

void main() {
    vec4 cur = texture(uCurTex, vUV);
    vec4 prev = texture(uAccumTex, vUV);
    float k = clamp(uPersistence, 0.0, 0.999);
    fragColor = vec4(mix(cur.rgb, prev.rgb, k), max(cur.a, prev.a));
}
