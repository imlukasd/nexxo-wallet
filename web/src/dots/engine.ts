// nexxo-fp: 8bd7aaf9
import bloom from '../assets/scenes/bloom.webm'
import butterfly from '../assets/scenes/butterfly.webm'
import pegasus from '../assets/scenes/pegasus.webm'
import { landing } from '../coin.ts'
import { calm } from '../motion.ts'
import { cells as cellSource, corners, looks, mostBoxes, paint, shape, type Scene } from './scenes.ts'

const films: Record<Scene, string> = { bloom, butterfly, pegasus }
// The film fades out near these, so text and controls stay readable.
const quiet = '.currency,.cash,.brand,.idName,.rArt .icon,.artWords,.artNotes'
export type Engine = { pause: (paused: boolean) => void; ring: () => void; stop: () => void }

function build(gl: WebGL2RenderingContext, source: string) {
  const program = gl.createProgram()
  for (const [kind, text] of [[gl.VERTEX_SHADER, corners], [gl.FRAGMENT_SHADER, source]] as const) {
    const shader = gl.createShader(kind)
    if (!shader) return null
    gl.shaderSource(shader, text)
    gl.compileShader(shader)
    gl.attachShader(program, shader)
  }
  gl.linkProgram(program)
  return program
}

// The scene moves for a while and then rests, so a wallet that is left open costs nothing.
// The mouse wakes it. Only the page before signing in keeps moving.
const awake = 12_000

export function start(frame: HTMLElement, host: HTMLElement, scene: Scene, options: { burst: boolean; endless: boolean; paused: boolean; still?: boolean },
  ready: () => void, lost: () => void): Engine | null {
  const { burst, endless } = options
  const { cross, loop, pose } = looks[scene]
  let paused = options.paused
  // A canvas of its own for every start: a context that was given back cannot be used again.
  const canvas = document.createElement('canvas')
  const wish: WebGLContextAttributes = { antialias: false, powerPreference: 'low-power' }
  const card = canvas.getContext('webgl2', { ...wish, failIfMajorPerformanceCaveat: true })
  const gl = card ?? canvas.getContext('webgl2', wish)
  if (!gl) return null
  // Thirty pictures a second are enough. Without a graphics card the processor draws them, so it gets fewer.
  const pace = card ? 30 : 80
  const still = options.still || calm()
  const ratio = Math.min(2, devicePixelRatio || 1)
  const seeing = build(gl, cellSource)
  const painting = build(gl, paint)
  if (!seeing || !painting) return null
  const cells = gl.createTexture()
  const picture = gl.createTexture()
  const buffer = gl.createFramebuffer()
  const together = gl.getExtension('KHR_parallel_shader_compile')
  const film = document.createElement('video')
  let places: Record<string, WebGLUniformLocation | null> = {}

  let width = 0, height = 0, across = 1, down = 1, size = 2, request = 0, previous = 0, live = true, begun = false
  let age = 0, shown = -1, budget = endless ? Infinity : burst ? 4800 : awake
  let x = 0, y = 0, touch = 0, touched = 0
  let wave = burst ? 0 : -1
  // The light leaves the seal when the coin has landed.
  let wait = burst ? landing : 0

  function draw() {
    if (!begun || !width || !gl) return
    gl.activeTexture(gl.TEXTURE1)
    if (film.readyState >= 2 && film.currentTime !== shown) {
      shown = film.currentTime
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, film)
    }
    gl.activeTexture(gl.TEXTURE0)
    gl.bindTexture(gl.TEXTURE_2D, null)
    gl.useProgram(seeing)
    gl.bindFramebuffer(gl.FRAMEBUFFER, buffer)
    gl.viewport(0, 0, across, down)
    gl.uniform1f(places.grown ?? null, still ? 2 : 1 - (1 - Math.min(1, age / 1300)) ** 3)
    gl.uniform1f(places.touch ?? null, touch)
    gl.uniform1f(places.wave ?? null, wait > 0 ? -1 : wave)
    gl.uniform2f(places.pointer ?? null, x * ratio / size, y * ratio / size)
    gl.drawArrays(gl.TRIANGLES, 0, 3)
    gl.useProgram(painting)
    gl.bindTexture(gl.TEXTURE_2D, cells)
    gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    gl.viewport(0, 0, canvas.width, canvas.height)
    gl.drawArrays(gl.TRIANGLES, 0, 3)
  }
  // A browser that refuses to play shows the first picture, which is fine.
  const play = () => { if (!still && !paused && budget > 0 && !(film.ended && !loop)) film.play().catch(() => {}) }
  function step(now: number) {
    request = 0
    const elapsed = previous ? now - previous : pace
    if (elapsed < pace - 4) return queue()
    previous = now
    const part = Math.min(elapsed, 90)
    budget -= elapsed
    touched -= elapsed
    age += elapsed
    touch += (Number(touched > 0) - touch) * (1 - Math.exp(-part / 160))
    if (wait > 0) wait -= elapsed
    else if (wave >= 0) wave = wave < 1 ? wave + elapsed / 1300 : -1
    draw()
    if (budget > 0 || touch > .01 || wave >= 0) queue()
    else {
      previous = 0
      film.pause()
    }
  }
  function queue() {
    if (!request && !paused && !still && live) request = requestAnimationFrame(step)
  }
  function measure() {
    if (!gl || !begun) return
    const outer = frame.getBoundingClientRect()
    // Not the box on screen: a dialog is still scaled while it opens.
    if (width !== frame.clientWidth || height !== frame.clientHeight) {
      width = frame.clientWidth
      height = frame.clientHeight
      const style = getComputedStyle(frame)
      // Whole pixels of the screen, so every square is as wide as the next.
      size = Math.max(1, Math.round((parseFloat(style.getPropertyValue('--cell')) || 2) * ratio)) * (cross ? 2 : 1)
      const [middle = .5, level = .5, zoom = 1] = style.getPropertyValue('--stage').trim().split(/\s+/).map(Number)
      canvas.width = Math.round(width * ratio)
      canvas.height = Math.round(height * ratio)
      across = Math.ceil(canvas.width / size) || 1
      down = Math.ceil(canvas.height / size) || 1
      const high = down * zoom, wide = high * shape
      const place = [across * middle - wide / 2, down * level - high / 2, wide, high] as const
      gl.activeTexture(gl.TEXTURE0)
      gl.bindTexture(gl.TEXTURE_2D, cells)
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, across, down, 0, gl.RGBA, gl.UNSIGNED_BYTE, null)
      for (const side of [gl.TEXTURE_MIN_FILTER, gl.TEXTURE_MAG_FILTER]) gl.texParameteri(gl.TEXTURE_2D, side, cross ? gl.LINEAR : gl.NEAREST)
      gl.bindFramebuffer(gl.FRAMEBUFFER, buffer)
      gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, cells, 0)
      gl.useProgram(painting)
      gl.uniform2f(places.area ?? null, canvas.width, canvas.height)
      gl.uniform2f(places.lattice ?? null, across, down)
      gl.uniform1f(places.size ?? null, size)
      gl.uniform1f(places.dot ?? null, Math.max(1, Math.round(ratio)))
      gl.uniform4f(places.spot ?? null, ...place)
      gl.useProgram(seeing)
      gl.uniform2f(places.grid ?? null, across, down)
      gl.uniform4f(places.place ?? null, ...place)
      if (burst) gl.uniform2f(places.source ?? null, across / 2, down)
    }
    const boxes = [...host.querySelectorAll(quiet)].slice(0, mostBoxes).flatMap(element => {
      const box = element.getBoundingClientRect()
      return [box.left - outer.left, box.top - outer.top, box.right - outer.left, box.bottom - outer.top].map(value => value * ratio / size)
    })
    gl.useProgram(seeing)
    gl.uniform1i(places.count ?? null, boxes.length / 4)
    if (boxes.length) gl.uniform4fv(places.boxes ?? null, boxes)
    draw()
  }

  function begin() {
    if (!gl || !seeing || !painting) return
    const seen = (name: string) => gl.getUniformLocation(seeing, name)
    const painted = (name: string) => gl.getUniformLocation(painting, name)
    places = {
      ...Object.fromEntries(['grid', 'place', 'grown', 'touch', 'wave', 'pointer', 'source', 'count', 'boxes'].map(name => [name, seen(name)])),
      area: painted('area'), lattice: painted('grid'), size: painted('size'), dot: painted('dot_'), spot: painted('place'),
    }
    gl.activeTexture(gl.TEXTURE1)
    gl.bindTexture(gl.TEXTURE_2D, picture)
    for (const [name, value] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]] as const) {
      gl.texParameteri(gl.TEXTURE_2D, name, value)
    }
    for (const program of [seeing, painting]) {
      gl.useProgram(program)
      gl.uniform1i(gl.getUniformLocation(program, 'film'), 1)
      gl.uniform1i(gl.getUniformLocation(program, 'cross_'), Number(cross))
    }
    begun = true
    frame.append(canvas)
    measure()
    watch()
    ready()
    play()
    queue()
  }
  // Asking for the result too early makes the page wait for the graphics driver.
  function settle() {
    if (!live || !gl || !seeing || !painting) return
    if (together && !(gl.getProgramParameter(seeing, together.COMPLETION_STATUS_KHR) && gl.getProgramParameter(painting, together.COMPLETION_STATUS_KHR))) {
      setTimeout(settle, 16)
      return
    }
    if (!gl.getProgramParameter(seeing, gl.LINK_STATUS) || !gl.getProgramParameter(painting, gl.LINK_STATUS)) return lost()
    if (film.readyState >= 2 && !film.seeking) return begin()
    film.addEventListener(still ? 'seeked' : 'loadeddata', begin, { signal: controller.signal, once: true })
  }

  const resize = new ResizeObserver(measure)
  function watch() {
    resize.disconnect()
    resize.observe(frame)
    for (const element of host.querySelectorAll(quiet)) resize.observe(element)
  }
  const controller = new AbortController()
  const passive = { signal: controller.signal, passive: true }
  host.addEventListener('pointermove', event => {
    if (event.pointerType === 'touch' || paused || still) return
    const outer = frame.getBoundingClientRect()
    x = event.clientX - outer.left
    y = event.clientY - outer.top
    touched = 1200
    budget = Math.max(budget, 3000)
    play()
    queue()
  }, passive)
  host.addEventListener('pointerleave', () => { touched = 0 }, passive)
  canvas.addEventListener('webglcontextlost', lost, passive)
  film.addEventListener('error', lost, passive)
  film.muted = film.playsInline = true
  film.loop = loop
  film.preload = 'auto'
  // Some browsers only decode a film that is part of the page.
  film.className = 'film'
  if (still) film.addEventListener('loadedmetadata', () => { film.currentTime = pose }, passive)
  film.src = films[scene]
  frame.append(film)
  settle()

  return {
    pause(next) {
      paused = next
      if (paused) {
        cancelAnimationFrame(request)
        request = previous = 0
        film.pause()
      } else if (budget > 0) {
        play()
        queue()
      }
    },
    ring() {
      const from = host.querySelector('.money')?.getBoundingClientRect()
      const outer = frame.getBoundingClientRect()
      if (!from || !begun) return
      gl.useProgram(seeing)
      gl.uniform2f(places.source ?? null, (from.left + from.width / 2 - outer.left) * ratio / size, (from.top + from.height / 2 - outer.top) * ratio / size)
      wave = 0
      budget = Math.max(budget, 6000)
      // The flower opens again when money has moved.
      if (!loop && !still) film.currentTime = 0
      play()
      queue()
    },
    stop() {
      live = false
      controller.abort()
      resize.disconnect()
      cancelAnimationFrame(request)
      canvas.remove()
      film.pause()
      film.removeAttribute('src')
      film.load()
      film.remove()
      gl.getExtension('WEBGL_lose_context')?.loseContext()
    },
  }
}
