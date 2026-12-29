// nexxo-fp: ea3755da
import { useEffect, useRef, useState, type RefObject } from 'react'
import { covers, type Cover } from './appearance.ts'
import { useCursorLight } from './cursor-light.ts'
import { landing } from './coin.ts'
import { calm } from './motion.ts'

// The glyphs fade out near these, so text and controls stay readable.
const quiet = '.currency,.heroTop .tools,.heroTop>.handle,.cash,.spark,.brand,.artPicker,.idName,.rArt .icon,.timeline,.runbar .row,.runbar .handle'
const most = 8
// The balance is read at this many places along the page.
const samples = 96

// One triangle covers the canvas.
const corners = `#version 300 es
void main() {
  vec2 at = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(at * 2. - 1., 0, 1);
}`

// Each cell reads the photo once and shows its light as a dot, a ring, a square, a square with a core or a full square.
const paint = `#version 300 es
precision highp float;
uniform sampler2D photo;
uniform vec2 area, image, focus, detail;
uniform float cell, time, grown, touch, wave;
uniform vec2 pointer, source;
uniform vec4 boxes[${most}];
uniform int count;
uniform float sky[${samples}], ridge, head, lean;
uniform vec4 plot;
out vec4 color;

float hash(vec2 p) {
  p = fract(p * vec2(123.34, 456.21));
  p += dot(p, p + 45.32);
  return fract(p.x * p.y);
}
float noise(vec2 p) {
  vec2 i = floor(p), f = fract(p);
  f = f * f * (3. - 2. * f);
  return mix(mix(hash(i), hash(i + vec2(1, 0)), f.x), mix(hash(i + vec2(0, 1)), hash(i + 1.), f.x), f.y);
}
// The same crop as object-fit: cover.
vec2 crop(vec2 at) {
  vec2 drawn = image * max(area.x / image.x, area.y / image.y);
  return (at + (drawn - area) * focus) / drawn;
}
float light(vec3 c) { return dot(c, vec3(.3, .59, .11)); }
// How far down the line of the balance runs above this place.
float skyline(float x) {
  float t = clamp((x - plot.x) / plot.z, 0., 1.) * ${samples - 1}.;
  int i = int(floor(t));
  return plot.y + mix(sky[i], sky[min(i + 1, ${samples - 1})], fract(t)) * plot.w;
}

void main() {
  vec2 at = vec2(gl_FragCoord.x, area.y - gl_FragCoord.y);
  vec2 id = floor(at / cell), middle = (id + .5) * cell, inside = at - middle;

  float wind = noise(id * .05 + vec2(time * .4, time * .13)) - .5;
  vec2 uv = crop(middle + vec2(wind * 2.6, wind) * cell);
  vec3 seen = textureLod(photo, uv, detail.x).rgb;
  vec2 far = vec2(.09, .16);
  float around = .25 * (light(textureLod(photo, uv + far, detail.y).rgb) + light(textureLod(photo, uv - far, detail.y).rgb) +
    light(textureLod(photo, uv + far * vec2(1, -1), detail.y).rgb) + light(textureLod(photo, uv - far * vec2(1, -1), detail.y).rgb));
  float subject = (light(seen) - around) * 2.3 + max(0., seen.r - seen.g) * 1.25;
  float cloud = noise(id * vec2(.045, .17) + vec2(time * .22, 0)) * .65 + noise(id * vec2(.11, .4) - vec2(time * .1, 0)) * .35;
  float level = subject * 4.1 + smoothstep(.52, .86, cloud) * 1.7 + .32;

  float near = exp(-pow(distance(middle, pointer) / (cell * 9.), 2.)) * touch;
  float reach = distance(middle, source) / area.x;
  float ring = wave < 0. ? 0. : exp(-pow((reach - wave * .95) * 13., 2.)) * (1. - smoothstep(.55, 1., wave));

  // The photo gives way to the land under the balance. What came after the chosen moment is only dotted in.
  float turned = 0., spark = 0.;
  if (ridge > 0.) {
    turned = smoothstep(0., .25, ridge * 1.5 - abs(middle.x - head) / area.x * .8 - hash(id + 7.) * .22);
    float below = (middle.y - skyline(middle.x)) / cell;
    float deep = clamp(below / max(1., (area.y - plot.y) / cell), 0., 1.);
    float ground = below < .35 ? 0. : 4.6 - deep * 5.6 + (cloud - .5) * 1.8 - step(1.6, below) * .5;
    float past = 1. - smoothstep(0., cell * 3., middle.x - head);
    ground = mix(min(ground, below < .35 ? 0. : .7), ground, past);
    spark = exp(-pow((middle.x - head) / (cell * 4.5), 2.)) * (1. - deep * .8) * step(.35, below);
    level = mix(level, ground + spark * 1.9, turned);
    ring *= mix(1., .5 * step(.35, below), turned);
  }
  level = clamp(level + near * 2.2 + ring * 3.6, 0., 5.);

  float shown = smoothstep(0., .22, grown * 1.5 - distance(middle / area, vec2(.78, .4)) - hash(id) * .16);
  for (int i = 0; i < count; i++) {
    vec2 gap = max(max(boxes[i].xy - middle, middle - boxes[i].zw), 0.);
    shown *= smoothstep(.5, 7.5, length(gap) / cell);
  }

  float unit = cell * .5, edge = max(abs(inside.x), abs(inside.y)), radius = length(inside), soft = .5;
  #define FILL(size, d) (1. - smoothstep(unit * size - soft, unit * size + soft, d))
  float glyph = 0.;
  if (level > 4.1) glyph = FILL(.76, edge);
  else if (level > 3.1) glyph = max(FILL(.76, edge) - FILL(.5, edge), FILL(.24, edge));
  else if (level > 2.15) glyph = FILL(.68, edge) - FILL(.44, edge);
  else if (level > 1.15) glyph = FILL(.58, radius) - FILL(.32, radius);
  else if (level > .3) glyph = FILL(.2, radius) * .75;

  vec3 ink = mix(min(seen * 1.5 + .12, 1.), vec3(1), .26);
  if (level > 2.15 && hash(id + floor(time * .8)) > .986) ink = vec3(1., .74, .42);
  // Orange where money left, green where it came in.
  ink = mix(ink, lean > 0. ? vec3(1., .72, .42) : vec3(.62, 1., .82), spark * turned * .85);
  float solid = glyph * shown * (.6 + .4 * smoothstep(.3, 3., level));
  float veil = shown * .26 * smoothstep(.3, 2.4, level);
  color = vec4(ink * solid, solid + (1. - solid) * veil);
}`

// The balance over time, for the replay. Heights are those of the line in Plot.
export type Skyline = { points: readonly number[]; index: number; out: boolean }
type Engine = { pause: (paused: boolean) => void; ring: () => void; land: (next: Skyline | undefined) => void }

// The same bends as the line, read at even steps.
function trace({ points }: Skyline) {
  return Array.from({ length: samples }, (_, at) => {
    const spot = at / (samples - 1) * (points.length - 1)
    const left = points[Math.floor(spot)] ?? 100
    const right = points[Math.ceil(spot)] ?? left
    // The curve of Plot: both handles lie .26 of the way in, at the height of their own end.
    let t = spot % 1
    const goal = t
    for (let turn = 0; turn < 4; turn++) {
      const x = 3 * (1 - t) ** 2 * t * .26 + 3 * (1 - t) * t * t * .74 + t ** 3
      const slope = 3 * (1 - t) ** 2 * .26 + 6 * (1 - t) * t * .48 + 3 * t * t * .26
      t -= (x - goal) / slope
    }
    return (left + (right - left) * t * t * (3 - 2 * t)) / 200
  })
}

function build(gl: WebGL2RenderingContext) {
  const program = gl.createProgram()
  for (const [kind, text] of [[gl.VERTEX_SHADER, corners], [gl.FRAGMENT_SHADER, paint]] as const) {
    const shader = gl.createShader(kind)
    if (!shader) return null
    gl.shaderSource(shader, text)
    gl.compileShader(shader)
    gl.attachShader(program, shader)
  }
  gl.linkProgram(program)
  return gl.getProgramParameter(program, gl.LINK_STATUS) ? program : null
}

// Draws until its motion is spent. Then it asks for no more frames, so a wallet that is left open costs nothing.
function start(frame: HTMLElement, host: HTMLElement, photo: HTMLImageElement, burst: boolean, paused: boolean, land: Skyline | undefined, lost: () => void): (Engine & { stop: () => void }) | null {
  // A canvas of its own for every start: a context that was given back cannot be used again.
  const canvas = document.createElement('canvas')
  const wish: WebGLContextAttributes = { antialias: false, powerPreference: 'low-power' }
  const card = canvas.getContext('webgl2', { ...wish, failIfMajorPerformanceCaveat: true })
  // Without a graphics card the processor draws every pixel, so it gets half of the frames.
  const slow = !card
  const gl = card ?? canvas.getContext('webgl2', wish)
  const program = gl && build(gl)
  if (!gl || !program) return null
  const still = calm()
  const ratio = Math.min(2, devicePixelRatio || 1)
  const place = (name: string) => gl.getUniformLocation(program, name)
  const spots = {
    time: place('time'), grown: place('grown'), touch: place('touch'), wave: place('wave'), pointer: place('pointer'),
    source: place('source'), area: place('area'), boxes: place('boxes'), count: place('count'), detail: place('detail'),
    sky: place('sky'), ridge: place('ridge'), head: place('head'), lean: place('lean'), plot: place('plot'),
  }
  gl.useProgram(program)
  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture())
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, photo)
  gl.generateMipmap(gl.TEXTURE_2D)
  // The coarse copies have few pixels. Without blending between them their edges show as straight cuts.
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
  const focus = getComputedStyle(frame).getPropertyValue('--focus').split(' ').map(part => parseFloat(part) / 100)
  const cell = parseFloat(getComputedStyle(frame).getPropertyValue('--cell')) || 9
  gl.uniform2f(place('image'), photo.naturalWidth, photo.naturalHeight)
  gl.uniform2f(place('focus'), focus[0] ?? .5, focus[1] ?? .5)
  gl.uniform1f(place('cell'), cell * ratio)

  let width = 0, height = 0, request = 0, previous = 0, odd = false
  let time = 3, age = 0, speed = 1, budget = 2000
  let x = 0, y = 0, touch = 0, touched = 0
  let wave = burst ? 0 : -1
  // The light leaves the seal when the coin has landed.
  let wait = burst ? landing : 0
  let skyline = land, ridge = land ? 1 : 0, head = -1, goal = 0

  function draw() {
    if (!width || !gl) return
    gl.uniform1f(spots.time, time)
    gl.uniform1f(spots.grown, still ? 1 : 1 - (1 - Math.min(1, age / 1500)) ** 3)
    gl.uniform1f(spots.touch, touch)
    gl.uniform1f(spots.wave, wait > 0 ? -1 : wave)
    gl.uniform1f(spots.ridge, 1 - (1 - ridge) ** 2)
    gl.uniform1f(spots.head, head * ratio)
    gl.uniform2f(spots.pointer, x * ratio, y * ratio)
    gl.drawArrays(gl.TRIANGLES, 0, 3)
  }
  function step(now: number) {
    request = 0
    odd = !odd
    if (slow && odd) return queue()
    const elapsed = previous ? now - previous : 16
    previous = now
    // A slow frame must not jump, but it spends its whole time.
    const part = Math.min(elapsed, 50)
    budget -= elapsed
    touched -= elapsed
    age += elapsed
    speed += (Number(budget > 0) - speed) * (1 - Math.exp(-part / 420))
    touch += (Number(touched > 0) - touch) * (1 - Math.exp(-part / 140))
    time += part / 1000 * speed
    if (wait > 0) wait -= elapsed
    else if (wave >= 0) wave = wave < 1 ? wave + elapsed / 1300 : -1
    ridge = Math.max(0, Math.min(1, ridge + (skyline ? 1 : -1) * part / 950))
    head += (goal - head) * (1 - Math.exp(-part / 110))
    draw()
    if (budget > 0 || speed > .02 || touch > .01 || wave >= 0 || Math.abs(goal - head) > .5 || (ridge > 0 && ridge < 1)) queue()
    else previous = 0
  }
  function queue() {
    if (!request && !paused && !still) request = requestAnimationFrame(step)
  }
  function measure() {
    if (!gl) return
    const outer = frame.getBoundingClientRect()
    const boxes = [...host.querySelectorAll(quiet)].slice(0, most).flatMap(element => {
      const box = element.getBoundingClientRect()
      return [box.left - outer.left, box.top - outer.top, box.right - outer.left, box.bottom - outer.top]
    })
    // Not the box on screen: a dialog is still scaled while it opens.
    if (width !== frame.clientWidth || height !== frame.clientHeight) {
      width = frame.clientWidth
      height = frame.clientHeight
      canvas.width = Math.round(width * ratio)
      canvas.height = Math.round(height * ratio)
      gl.viewport(0, 0, canvas.width, canvas.height)
      gl.uniform2f(spots.area, canvas.width, canvas.height)
      // Which copy of the photo is as coarse as one cell, and which is a blur of its surroundings.
      const scale = Math.min(photo.naturalWidth / (width || 1), photo.naturalHeight / (height || 1))
      gl.uniform2f(spots.detail, Math.log2(Math.max(1, cell * scale)) - .6, Math.log2(Math.max(1, height * scale * .16)))
    }
    if (wave < 0 || burst) gl.uniform2f(spots.source, canvas.width / 2, canvas.height)
    survey()
    gl.uniform1i(spots.count, boxes.length / 4)
    if (boxes.length) gl.uniform4fv(spots.boxes, boxes.map(value => value * ratio))
    draw()
  }

  // Where the line stands. Its own animation must not count, so this reads the layout and not the screen.
  function survey() {
    const plot = host.querySelector<HTMLElement>('.plot.scrub')
    if (!gl || !skyline || !plot) return
    let left = 0, top = 0
    for (let box: HTMLElement | null = plot; box && box !== host; box = box.offsetParent as HTMLElement | null) {
      left += box.offsetLeft
      top += box.offsetTop
    }
    gl.uniform4f(spots.plot, left * ratio, top * ratio, plot.clientWidth * ratio, plot.clientHeight * ratio)
    gl.uniform1fv(spots.sky, trace(skyline))
    gl.uniform1f(spots.lean, skyline.out ? 1 : -1)
    goal = left + plot.clientWidth * (skyline.points.length > 1 ? skyline.index / (skyline.points.length - 1) : 1)
    if (head < 0 || still) head = goal
  }

  const resize = new ResizeObserver(measure)
  function watch() {
    resize.disconnect()
    resize.observe(frame)
    for (const element of host.querySelectorAll(quiet)) resize.observe(element)
  }
  const controller = new AbortController()
  const options = { signal: controller.signal, passive: true }
  host.addEventListener('pointermove', event => {
    if (event.pointerType === 'touch' || paused || still) return
    const outer = frame.getBoundingClientRect()
    x = event.clientX - outer.left
    y = event.clientY - outer.top
    touched = 1200
    budget = Math.max(budget, 700)
    queue()
  }, options)
  host.addEventListener('pointerleave', () => { touched = 0 }, options)
  canvas.addEventListener('webglcontextlost', lost, options)

  frame.append(canvas)
  // Now, because the observer answers only after the page was painted once without the glyphs.
  measure()
  watch()
  queue()
  return {
    pause(next) {
      paused = next
      if (paused) {
        cancelAnimationFrame(request)
        request = previous = 0
      } else {
        watch()
        if (budget > 0 || speed > .02) queue()
      }
    },
    ring() {
      const from = host.querySelector('.money')?.getBoundingClientRect()
      const outer = frame.getBoundingClientRect()
      if (!from) return
      gl.uniform2f(spots.source, (from.left + from.width / 2 - outer.left) * ratio, (from.top + from.height / 2 - outer.top) * ratio)
      wave = 0
      budget = Math.max(budget, 1300)
      queue()
    },
    land(next) {
      const before = skyline
      skyline = next
      if (still) ridge = next ? 1 : 0
      if (!before && next) head = -1
      if (next) {
        budget = Math.max(budget, 900)
        // The step that was just taken sends its own small wave through the land.
        if (before && before.index !== next.index && !still) {
          wave = 0
          const [across, down] = [next.index / Math.max(1, next.points.length - 1), next.points[next.index] ?? 100]
          const plot = host.querySelector('.plot.scrub')?.getBoundingClientRect()
          const outer = frame.getBoundingClientRect()
          if (plot) gl.uniform2f(spots.source, (plot.left - outer.left + plot.width * across) * ratio, (plot.top - outer.top + plot.height * down / 200) * ratio)
        }
      } else budget = Math.max(budget, 1300)
      watch()
      measure()
      queue()
    },
    stop() {
      controller.abort()
      resize.disconnect()
      cancelAnimationFrame(request)
      canvas.remove()
      gl.getExtension('WEBGL_lose_context')?.loseContext()
    },
  }
}

// The photo below this layer is the whole picture on its own. Without WebGL it stays, with the light of the cursor.
export function Glyphs({ cover, host, paused = false, burst = false, ring, skyline }: {
  cover: Cover
  host: RefObject<HTMLElement | null>
  paused?: boolean
  // A wave that leaves the seal of a receipt once.
  burst?: boolean
  // A new value sends a wave from the balance.
  ring?: number
  skyline?: Skyline
}) {
  const frame = useRef<HTMLDivElement>(null)
  const engine = useRef<Engine | null>(null)
  const resting = useRef(paused)
  const view = useRef(skyline)
  const [plain, setPlain] = useState(false)
  useCursorLight(host, plain && !paused && !burst)

  useEffect(() => {
    if (plain || !frame.current || !host.current) return
    const [inner, outer] = [frame.current, host.current]
    let running: ReturnType<typeof start> = null
    let live = true
    // The photo of the page itself, so it is not loaded and decoded a second time. A receipt has it as a background.
    // While a new cover fades in, the old photo is still there too.
    const wanted = new Image()
    wanted.src = covers[cover].url
    const image = [...outer.querySelectorAll<HTMLImageElement>('img.art')].find(photo => photo.src === wanted.src) ?? wanted
    const fail = () => { if (live) setPlain(true) }
    const begin = () => {
      if (!live) return
      running = start(inner, outer, image, burst, resting.current, view.current, fail)
      engine.current = running
      if (!running) fail()
    }
    // Building the shader can block the page, so the balance goes first. A receipt already has its content.
    const prepare = () => {
      if (burst || !('requestIdleCallback' in window)) begin()
      else requestIdleCallback(begin, { timeout: 600 })
    }
    if (image.complete && image.naturalWidth) prepare()
    else {
      image.addEventListener('load', prepare, { once: true })
      image.addEventListener('error', fail, { once: true })
    }
    return () => {
      live = false
      image.removeEventListener('load', prepare)
      image.removeEventListener('error', fail)
      engine.current = null
      running?.stop()
    }
  }, [cover, host, burst, plain])
  useEffect(() => {
    resting.current = paused
    engine.current?.pause(paused)
  }, [paused])
  useEffect(() => {
    if (view.current === skyline) return
    view.current = skyline
    engine.current?.land(skyline)
  }, [skyline])
  useEffect(() => { if (ring) engine.current?.ring() }, [ring])

  return <>
    <div ref={frame} className={burst ? 'glyphs burst' : 'glyphs'} aria-hidden="true" />
    {plain && !burst && <canvas className="mesh" aria-hidden="true" />}
  </>
}
