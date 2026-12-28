#version 300 es
precision highp float;

in vec2 vUV;

uniform sampler2D uTex;
uniform vec4 uTint;
uniform float uAlpha;
uniform int uIsR8;

out vec4 fragColor;

void main() {
    vec4 texel = texture(uTex, vUV);
    if (uIsR8 != 0) {
        texel = vec4(texel.r, texel.r, texel.r, 1.0);
    }
    vec4 c = texel * uTint;
    c.a *= uAlpha;
    fragColor = c;
}
