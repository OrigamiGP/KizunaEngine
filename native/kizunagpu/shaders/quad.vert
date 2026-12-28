#version 300 es

layout(location = 0) in vec2 aUnitPos;

uniform vec2 uQuadSize;
uniform vec3 uMatRow0;
uniform vec3 uMatRow1;
uniform vec2 uCanvasSize;
uniform float uFlipY;
uniform vec4 uUvRect;

out vec2 vUV;

void main() {
    vec2 localPos = aUnitPos * uQuadSize;
    float wx = dot(uMatRow0, vec3(localPos, 1.0));
    float wy = dot(uMatRow1, vec3(localPos, 1.0));
    float ndcX = (wx / uCanvasSize.x) * 2.0 - 1.0;
    float ndcY = uFlipY * ((wy / uCanvasSize.y) * 2.0 - 1.0);
    gl_Position = vec4(ndcX, ndcY, 0.0, 1.0);
    vUV = mix(uUvRect.xy, uUvRect.zw, aUnitPos);
}
