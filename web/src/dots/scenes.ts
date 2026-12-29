// nexxo-fp: 298c0b81
// A scene is a short film that is never shown as it is. The first pass reads it once for every cell
// and dithers it to sixteen colours. The second draws the cells as sharp squares, whatever the size
// of the screen. The butterfly keeps its soft picture under fine lines and small crosses instead.

export const sceneNames = ['bloom', 'butterfly', 'pegasus'] as const
export type Scene = typeof sceneNames[number]

// pose is the second of the still picture. A film that does not loop stays on its last frame.
export const looks: Record<Scene, { ground: string; cross: boolean; loop: boolean; pose: number }> = {
  bloom: { ground: '#03030a', cross: false, loop: false, pose: 3.9 },
  butterfly: { ground: '#120d05', cross: true, loop: true, pose: .4 },
  pegasus: { ground: '#03030a', cross: false, loop: true, pose: .1 },
}
// Every film has this shape.
export const shape = 1024 / 720

export const corners = `#version 300 es
void main() {
  vec2 at = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(at * 2. - 1., 0, 1);
}`

export const mostBoxes = 8
export const cells = `#version 300 es
precision highp float;
uniform sampler2D film;
// All places are counted in cells, from the top left.
uniform vec2 grid, pointer, source;
uniform vec4 place;
uniform float grown, touch, wave;
uniform bool cross_;
uniform vec4 boxes[${mostBoxes}];
uniform int count;
out vec4 cell;

const vec3 palette[16] = vec3[16](
  vec3(0, 0, 0), vec3(29, 43, 83), vec3(126, 37, 83), vec3(0, 135, 81), vec3(171, 82, 54), vec3(95, 87, 79), vec3(194, 195, 199), vec3(255, 241, 232),
  vec3(255, 0, 77), vec3(255, 163, 0), vec3(255, 236, 39), vec3(0, 228, 54), vec3(41, 173, 255), vec3(131, 118, 156), vec3(255, 119, 168), vec3(255, 204, 170));

float hash(vec2 p) {
  p = fract(p * vec2(123.34, 456.21));
  p += dot(p, p + 45.32);
  return fract(p.x * p.y);
}
// The order in which the dots of an eight by eight tile light up.
float order(vec2 p) {
  float v = 0., weight = 1.;
  vec2 q = mod(p, 8.);
  for (int i = 0; i < 3; i++) {
    vec2 bit = floor(mod(q, 2.));
    weight *= .25;
    v += weight * (bit.x == bit.y ? (bit.x == 0. ? 0. : 1.) : (bit.x == 1. ? 2. : 3.));
    q = floor(q * .5);
  }
  return v + .0078;
}
void main() {
  vec2 id = vec2(gl_FragCoord.x, grid.y - gl_FragCoord.y);
  vec2 at = (id - place.xy) / place.zw, far = place.xy + place.zw;
  float mask = step(0., at.x) * step(at.x, 1.) * step(0., at.y) * step(at.y, 1.);
  // Where the film ends inside the frame it dissolves into the ground.
  if (place.x > .5) mask *= smoothstep(.02, .30, at.x);
  if (far.x < grid.x - .5) mask *= smoothstep(.99, .80, at.x);
  if (place.y > .5) mask *= smoothstep(.01, .14, at.y);
  if (far.y < grid.y - .5) mask *= smoothstep(.99, .72, at.y);
  mask *= smoothstep(0., .25, grown * 1.5 - distance(id / grid, vec2(.68, .5)) - hash(floor(id)) * .18);
  // Words and controls keep a quiet ground: light parts are dimmed there, a dark sky stays as it is.
  float open = 1.;
  for (int i = 0; i < count; i++) {
    vec2 gap = max(max(boxes[i].xy - id, id - boxes[i].zw), 0.);
    open = min(open, smoothstep(0., cross_ ? grid.x * .19 : clamp(grid.x * .12, 22., 56.), length(gap)));
  }
  float near = exp(-pow(distance(id, pointer) / 26., 2.)) * touch;
  float ring = wave < 0. ? 0. : exp(-pow((distance(id, source) / grid.x - wave * .95) * 13., 2.)) * (1. - smoothstep(.55, 1., wave));
  if (cross_) { cell = vec4(near * .35 + ring * .7, 0, 0, mask * mix(.10, 1., open)); return; }

  vec2 step_ = .25 / place.zw;
  vec3 c = (texture(film, at + step_).rgb + texture(film, at - step_).rgb + texture(film, at + step_ * vec2(1, -1)).rgb + texture(film, at + step_ * vec2(-1, 1)).rgb) * .25;
  c = clamp((c - .5) * 1.22 + .49, 0., 1.);
  c = c * (1. + near * .7 + ring * 1.2) + vec3(.10, .11, .20) * (near * .5 + ring);
  c *= min(1., mix(.10, 1., open * open) / max(dot(c, vec3(.3, .59, .11)), .001));
  c = (c + (order(floor(id)) - .5) * .34) * mask;
  int best = 0;
  float least = 9.;
  for (int i = 0; i < 16; i++) {
    vec3 d = c - palette[i] / 255.;
    float off = dot(d * d, vec3(.9, 1.2, .9));
    if (off < least) { least = off; best = i; }
  }
  cell = best == 0 ? vec4(0) : vec4(palette[best] / 255., 1);
}`

export const paint = `#version 300 es
precision highp float;
uniform highp sampler2D cells;
uniform sampler2D film;
uniform vec2 area, grid;
uniform vec4 place;
uniform float size, dot_;
uniform bool cross_;
out vec4 color;
vec3 seen(vec2 at) { return texture(film, (at / size - place.xy) / place.zw).rgb; }
void main() {
  vec2 at = vec2(gl_FragCoord.x, area.y - gl_FragCoord.y);
  if (!cross_) {
    vec2 id = floor(at / size);
    color = texelFetch(cells, ivec2(id.x, grid.y - 1. - id.y), 0);
    return;
  }
  vec4 state = texture(cells, vec2(at.x, area.y - at.y) / size / grid);
  vec3 c = seen(at);
  c *= 1. + state.r;
  // Lines of an old screen, then a cross in every cell that has light.
  c *= mod(floor(at.y / dot_), 3.) == 2. ? .52 : 1.;
  vec2 net = vec2(8, 12) * dot_, from = floor(at / net) * net, inside = abs(floor((at - from) / dot_) - vec2(4, 6));
  vec3 lit = seen(from + net * .5);
  float light = dot(lit, vec3(.3, .59, .11)) * (1. + state.r);
  float reach = smoothstep(.48, .80, light);
  if (reach > 0. && ((inside.x < .5 && inside.y <= 6. * reach) || (inside.y < .5 && inside.x <= 4. * reach))) c = mix(c, min(lit * 1.25 + .16, 1.), .72);
  color = vec4(c * state.a, state.a);
}`
