#version 300 es
precision highp float;

in vec2 vUV;

uniform vec4 uColor;
uniform int uEnableNoise;
uniform float uNoiseStrength;
uniform float uSeed;

out vec4 fragColor;

float hashNoise(vec2 p) {
    return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453123);
}

void main() {
    if (uEnableNoise != 0) {
        float n = hashNoise(floor(gl_FragCoord.xy) + vec2(uSeed * 17.3, uSeed * 9.1));
        vec3 rgb = mix(uColor.rgb, vec3(n), clamp(uNoiseStrength, 0.0, 1.0));
        fragColor = vec4(rgb, uColor.a);
        return;
    }
    fragColor = uColor;
}
