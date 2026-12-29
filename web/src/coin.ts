// nexxo-fp: d9ea29b1
import { glyph, places, seal, size, type Cell } from './seal.ts'
import { calm } from './motion.ts'

// What the coin tells about the money. It spins while the server has not answered. It lands on its seal only
// for an answer that money moved. Without a clear answer it stays on its edge, and without a payment it
// falls apart into the balance it came from.
export type Fate = 'sending' | 'checking' | 'unknown' | 'posted' | 'returned'

// From the answer to the moment the seal lies still.
export const landing = 940

type Point = { x: number; y: number }
type Colour = readonly [number, number, number]
type Target = { element: Element; cells: readonly Cell[]; at: ReadonlyMap<string, Cell>; ink: Colour; accent: Colour }

const white: Colour = [255, 255, 255]
const gold: Colour = [255, 193, 112]
const ash: Colour = [196, 205, 201]
const middle = (size - 1) / 2
const turn = Math.PI * 2
const key = (column: number, row: number) => column + ' ' + row

// The N of Nexxo is on both sides until the server has given the transfer its ID.
const letter = ['#...#', '##..#', '#.#.#', '#..##', '#...#']
const blank = places.map(({ column, row }) => {
  const far = Math.hypot(column, row) / middle
  const stroke = letter[Math.floor((row + 5) / 2)]?.[Math.floor((column + 5) / 2)] === '#'
  return { level: far > .9 ? 4 : stroke ? 5 : far > .74 ? 0 : 1, accent: stroke }
})
// The other side is seen from behind, so its letter must not be mirrored.
const reverse = places.map(({ column, row }) => blank[places.findIndex(place => place.column === -column && place.row === row)])

const clamp = (value: number) => Math.max(0, Math.min(1, value))
const mix = (from: number, to: number, part: number) => from + (to - from) * part
const smooth = (part: number) => part * part * (3 - 2 * part)
const settle = (part: number) => 1 - (1 - part) ** 3
const tint = (from: Colour, to: Colour, part: number): Colour =>
  [mix(from[0], to[0], part), mix(from[1], to[1], part), mix(from[2], to[2], part)]
const css = (colour: Colour) => `rgb(${colour.map(Math.round).join(' ')})`
function read(value: string): Colour {
  const [red = 0, green = 0, blue = 0] = (value.match(/[\d.]+/g) ?? []).map(Number)
  return [red, green, blue]
}
const center = (element: Element) => {
  const box = element.getBoundingClientRect()
  return { x: box.left + box.width / 2, y: box.top + box.height / 2, radius: Math.min(box.width, box.height) / 2 }
}

// One outline for each shape. The coin moves them and squeezes them as it turns.
let shapes: Path2D[] | null = null

export function strike(canvas: HTMLCanvasElement) {
  const pen = canvas.getContext('2d')
  // Every glyph leaves at its own moment and on its own curve.
  const grains = places.map(({ column, row }, at) => {
    const chance = Math.abs(Math.sin(at * 127.1 + 11.7) * 43758.5453) % 1
    return { column, row, chance, home: { x: 0, y: 0 } as Point, bend: (chance - .5) * 1.5 }
  })
  let fate: Fate | null = null
  let request = 0, previous = 0, ratio = 1
  let angle = 0, speed = 0, time = 0, gathered = 0, grey = 0, shown = 0
  let since = 0, stopAt = 0, startAngle = 0
  let at = { x: 0, y: 0, radius: 0 }
  let from = at
  let targets: Target[] = []
  let landed: (() => void) | undefined

  function finish() {
    cancelAnimationFrame(request)
    request = previous = 0
    for (const { element } of targets) element.removeAttribute('data-awaited')
    targets = []
    fate = null
    if (canvas.matches(':popover-open')) canvas.hidePopover()
    canvas.removeAttribute('data-fate')
    pen?.clearRect(0, 0, canvas.width, canvas.height)
  }

  function fit() {
    ratio = Math.min(2, devicePixelRatio || 1)
    canvas.width = Math.round(innerWidth * ratio)
    canvas.height = Math.round(innerHeight * ratio)
  }

  function open() {
    fit()
    // The latest element of the top layer is above the others, so this follows the dialog.
    if (canvas.matches(':popover-open')) canvas.hidePopover()
    canvas.showPopover()
  }

  // The balance the money leaves. The glyphs start on its digits.
  function leave() {
    const box = document.querySelector('dialog[open] .sourceMoney')?.getBoundingClientRect()
    for (const grain of grains) {
      grain.home = box ? { x: box.left + box.width * ((grain.chance * 7.3) % 1), y: box.top + box.height * (.2 + .6 * ((grain.chance * 13.7) % 1)) } :
        { x: at.x, y: at.y }
    }
  }

  function draw() {
    if (!pen) return
    shapes ??= [1, 2, 3, 4, 5].map(level => new Path2D(glyph(level, 0, 0)))
    pen.setTransform(1, 0, 0, 1, 0, 0)
    pen.clearRect(0, 0, canvas.width, canvas.height)
    const landingPart = fate === 'posted' ? clamp(since / landing) : 0
    const falling = fate === 'returned' ? clamp(since / 720) : 0
    const cos = Math.cos(angle)
    const sin = Math.sin(angle)
    const front = cos >= 0
    // It leans a little and never twice the same way, until it comes to rest.
    const lean = (.2 + .12 * Math.sin(time * .83) + .06 * Math.sin(time * 1.91)) * (1 - settle(landingPart)) * (1 - grey * .4)
    const single = targets.length === 1 ? targets[0] : undefined
    // The answer is on the side that turns up next.
    const sealed = single && landingPart > .3 && front
    const pitch = at.radius / (middle + .6)
    const edge = .11

    const place = (grain: (typeof grains)[number], deep: number) => {
      const across = grain.column / middle
      const down = grain.row / middle
      const z = across * sin + deep * cos
      const near = 1 / (1 - z * .2)
      return { x: at.x + (across * cos - deep * sin) * at.radius * near, y: at.y + (down * Math.cos(lean) + z * Math.sin(lean)) * at.radius * near, z, near }
    }
    const mark = (level: number, x: number, y: number, wide: number, high: number, colour: string, alpha: number) => {
      const shape = shapes?.[level - 1]
      if (!shape || alpha <= .01) return
      pen.setTransform(wide * ratio, 0, 0, high * ratio, x * ratio, y * ratio)
      pen.globalAlpha = alpha
      pen.fillStyle = colour
      pen.fill(shape)
    }

    const plain = tint(white, ash, grey)
    const warm = tint(gold, ash, grey)
    // The rim behind the face gives the coin its thickness.
    const depth = (1 - settle(landingPart)) * gathered * (1 - falling)
    if (depth > .02) for (const grain of grains) {
      if (Math.hypot(grain.column, grain.row) / middle <= .9) continue
      for (const layer of [1, 2]) {
        const spot = place(grain, (front ? -1 : 1) * edge * layer)
        mark(1, spot.x, spot.y, pitch * 1.3, pitch * 1.3, css(plain), depth * .5 * shown)
      }
    }

    grains.forEach((grain, index) => {
      const cell = sealed ? single.at.get(key(grain.column, grain.row)) : (front ? blank : reverse)[index]
      const spot = place(grain, 0)
      let { x, y } = spot
      let alpha = shown * (.55 + .45 * clamp(.5 + spot.z))
      let level = cell?.level ?? 0
      let wide = pitch * spot.near * Math.max(.16, Math.abs(cos))
      let high = pitch * spot.near
      let colour = cell?.accent ? warm : plain

      // A band of light crosses the face as it turns.
      const shine = Math.max(0, Math.cos(angle * 2 + grain.column * .17 + grain.row * .06)) ** 10 * (1 - landingPart)
      if (level && level < 5 && shine > .35) level++

      if (single) {
        colour = tint(colour, cell?.accent ? single.accent : single.ink, clamp(landingPart * 3.2))
        alpha = mix(alpha, 1, landingPart)
      }

      // On its way from the balance, or back to it.
      const part = falling ? 1 - smooth(clamp(falling * 1.5 - grain.chance * .5)) : smooth(clamp(gathered * 1.6 - grain.chance * .6))
      if (part < 1) {
        const arc = Math.sin(part * Math.PI) * grain.bend * at.radius
        x = mix(grain.home.x, x, part) + arc
        y = mix(grain.home.y, y, part) - Math.abs(arc) * .3
        level = part < .55 ? 1 + (index % 3) : level
        wide = mix(pitch, wide, part)
        high = mix(pitch, high, part)
        alpha *= falling ? part : clamp(part * 4)
      }

      // One list pays everybody in the same moment, so the coin becomes a seal for each person.
      if (targets.length > 1 && landingPart) {
        const target = targets[index % targets.length]
        const goal = target?.cells[Math.floor(index / targets.length) * 7 % target.cells.length]
        if (target && goal) {
          const box = center(target.element)
          const flown = smooth(clamp(landingPart * 1.5 - grain.chance * .5))
          const small = box.radius / (middle + .5)
          const arc = Math.sin(flown * Math.PI) * grain.bend * 46
          x = mix(x, box.x + goal.column * small, flown) + arc
          y = mix(y, box.y + goal.row * small, flown) - Math.abs(arc) * .5
          wide = mix(wide, small * 1.6, flown)
          high = mix(high, small * 1.6, flown)
          colour = tint(colour, goal.accent ? target.accent : target.ink, clamp(landingPart * 3))
          level ||= goal.level
        }
      }
      if (level) mark(level, x, y, wide, high, css(colour), alpha)
    })
  }

  function step(now: number) {
    request = 0
    const passed = previous ? now - previous : 16
    previous = now
    // A slow frame must not jump, but it spends its whole time: a landing never takes longer than it should.
    const elapsed = Math.min(64, passed)
    const seconds = elapsed / 1000
    since += passed
    time += seconds
    shown = Math.min(1, shown + elapsed / 160)
    gathered = Math.min(1, gathered + elapsed / 760)

    const stage = document.querySelector('dialog[open] .coinStage')
    if (fate === 'posted') {
      const part = clamp(since / landing)
      const [only] = targets
      if (!targets.length || !targets.some(target => target.element.isConnected)) return finish()
      if (only && targets.length === 1) {
        const goal = center(only.element)
        const flown = smooth(clamp(part * 1.12))
        at = { x: mix(from.x, goal.x, flown), y: mix(from.y, goal.y, flown) - Math.sin(flown * Math.PI) * 46, radius: mix(from.radius, goal.radius, flown) }
        angle = mix(startAngle, stopAt, settle(part))
      } else angle += speed * seconds
      if (part === 1) {
        const done = landed
        finish()
        done?.()
        return
      }
    } else if (fate === 'returned') {
      angle += speed * seconds
      if (since >= 720) return finish()
    } else {
      if (!stage) return finish()
      at = center(stage)
      if (fate === 'unknown') {
        // Not flat on either side: nobody knows yet how it fell.
        angle += (stopAt - angle) * (1 - Math.exp(-elapsed / 260))
        grey = Math.min(1, grey + elapsed / 700)
      } else {
        const pace = fate === 'checking' ? 1.9 : 4.4
        speed += (pace + Math.sin(time * 1.3) * .8 - speed) * (1 - Math.exp(-elapsed / 300))
        angle += speed * seconds
        grey = Math.max(0, grey - elapsed / 400)
      }
    }
    draw()
    if (fate === 'unknown' && since > 2600) previous = 0
    else request = requestAnimationFrame(step)
  }

  return {
    go(next: Fate | null, done?: () => void) {
      if (next === fate) return
      const alive = fate !== null
      if (!next || !pen || calm() || !('showPopover' in canvas)) return finish()
      // An answer without a coin on its way shows its result at once.
      if (!alive && (next === 'posted' || next === 'returned')) return
      const stage = document.querySelector('dialog[open] .coinStage')
      if (next !== 'posted' && next !== 'returned') {
        if (!stage) return finish()
        at = center(stage)
      }
      if (!alive) {
        open()
        angle = next === 'unknown' ? 1.2 : 0
        speed = grey = shown = 0
        gathered = next === 'sending' ? 0 : 1
        leave()
      } else if (next === 'sending') {
        // A retry sends the same instruction again.
        gathered = 0
        leave()
      }
      since = 0
      from = at
      startAngle = angle
      landed = done
      if (next === 'unknown') stopAt = Math.ceil((angle - 1.2) / Math.PI) * Math.PI + 1.2
      if (next === 'posted') {
        const frame = document.querySelector('dialog[open]')?.getBoundingClientRect()
        targets = [...document.querySelectorAll('dialog[open] [data-seal]')].filter(element => {
          const box = element.getBoundingClientRect()
          return frame && box.top >= frame.top && box.bottom <= frame.bottom
        }).map(element => {
          const accent = element.querySelector('.accent')
          const { cells } = seal(element.getAttribute('data-seal') ?? '')
          return {
            element,
            cells,
            at: new Map(cells.map(cell => [key(cell.column, cell.row), cell])),
            ink: read(getComputedStyle(element).color),
            accent: read(accent ? getComputedStyle(accent).fill : ''),
          }
        })
        if (!targets.length) return finish()
        for (const { element } of targets) element.setAttribute('data-awaited', '')
        // At least one more full turn, then face up.
        stopAt = Math.ceil((angle + turn * .8) / turn) * turn
      }
      fate = next
      canvas.dataset.fate = next
      if (!request) request = requestAnimationFrame(step)
    },
    // A phone changes the size of the page when its keyboard or address bar goes away, often right after
    // the PIN. A coin that already rests needs one more frame.
    fit() {
      if (!fate) return
      fit()
      if (!request) request = requestAnimationFrame(step)
    },
    stop: finish,
  }
}
