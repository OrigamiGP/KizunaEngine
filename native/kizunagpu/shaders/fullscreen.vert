#version 300 es

layout(location = 0) in vec2 aUnitPos;

uniform float uFlipY;

out vec2 vUV;

void main() {
    float ndcX = aUnitPos.x * 2.0 - 1.0;
    float ndcY = uFlipY * (aUnitPos.y * 2.0 - 1.0);
    gl_Position = vec4(ndcX, ndcY, 0.0, 1.0);
    vUV = aUnitPos;
}
