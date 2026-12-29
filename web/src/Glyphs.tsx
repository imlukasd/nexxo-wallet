// nexxo-fp: ea3755da
import { useEffect, useRef, useState, type RefObject } from 'react'
import { covers, type Cover } from './appearance.ts'
import { useCursorLight } from './cursor-light.ts'
import { calm } from './motion.ts'

// The glyphs fade out near these, so text and controls stay readable.
const quiet = '.currency,.heroTop .tools,.cash,.spark,.brand,.artPicker,.idName,.rArt .icon'
const most = 8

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
  float solid = glyph * shown * (.6 + .4 * smoothstep(.3, 3., level));
  float veil = shown * .26 * smoothstep(.3, 2.4, level);
  color = vec4(ink * solid, solid + (1. - solid) * veil);
}`

type Engine = { pause: (paused: boolean) => void; ring: () => void }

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
function start(frame: HTMLElement, host: HTMLElement, photo: HTMLImageElement, burst: boolean, paused: boolean, lost: () => void): (Engine & { stop: () => void }) | null {
  // A canvas of its own for every start: a context that was given back cannot be used again.
  const canvas = document.createElement('canvas')
  const gl = canvas.getContext('webgl2', { antialias: false, powerPreference: 'low-power' })
  const program = gl && build(gl)
  if (!gl || !program) return null
  const still = calm()
  const ratio = Math.min(2, devicePixelRatio || 1)
  const place = (name: string) => gl.getUniformLocation(program, name)
  const spots = {
    time: place('time'), grown: place('grown'), touch: place('touch'), wave: place('wave'), pointer: place('pointer'),
    source: place('source'), area: place('area'), boxes: place('boxes'), count: place('count'), detail: place('detail'),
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

  let width = 0, height = 0, request = 0, previous = 0
  let time = 3, age = 0, speed = 1, budget = 2000
  let x = 0, y = 0, touch = 0, touched = 0
  let wave = burst ? 0 : -1

  function draw() {
    if (!width || !gl) return
    gl.uniform1f(spots.time, time)
    gl.uniform1f(spots.grown, still ? 1 : 1 - (1 - Math.min(1, age / 1500)) ** 3)
    gl.uniform1f(spots.touch, touch)
    gl.uniform1f(spots.wave, wave)
    gl.uniform2f(spots.pointer, x * ratio, y * ratio)
    gl.drawArrays(gl.TRIANGLES, 0, 3)
  }
  function step(now: number) {
    request = 0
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
    if (wave >= 0) wave = wave < 1 ? wave + elapsed / 1300 : -1
    draw()
    if (budget > 0 || speed > .02 || touch > .01 || wave >= 0) queue()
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
    gl.uniform2f(spots.source, canvas.width / 2, canvas.height)
    gl.uniform1i(spots.count, boxes.length / 4)
    if (boxes.length) gl.uniform4fv(spots.boxes, boxes.map(value => value * ratio))
    draw()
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
export function Glyphs({ cover, host, paused = false, burst = false, ring }: {
  cover: Cover
  host: RefObject<HTMLElement | null>
  paused?: boolean
  // A wave that leaves the seal of a receipt once.
  burst?: boolean
  // A new value sends a wave from the balance.
  ring?: number
}) {
  const frame = useRef<HTMLDivElement>(null)
  const engine = useRef<Engine | null>(null)
  const resting = useRef(paused)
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
      running = start(inner, outer, image, burst, resting.current, fail)
      engine.current = running
      if (!running) fail()
    }
    if (image.complete && image.naturalWidth) begin()
    else {
      image.addEventListener('load', begin, { once: true })
      image.addEventListener('error', fail, { once: true })
    }
    return () => {
      live = false
      image.removeEventListener('load', begin)
      image.removeEventListener('error', fail)
      engine.current = null
      running?.stop()
    }
  }, [cover, host, burst, plain])
  useEffect(() => {
    resting.current = paused
    engine.current?.pause(paused)
  }, [paused])
  useEffect(() => { if (ring) engine.current?.ring() }, [ring])

  return <>
    <div ref={frame} className={burst ? 'glyphs burst' : 'glyphs'} aria-hidden="true" />
    {plain && !burst && <canvas className="mesh" aria-hidden="true" />}
  </>
}
