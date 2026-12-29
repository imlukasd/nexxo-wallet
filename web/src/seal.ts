// nexxo-fp: 10bce443
// A flower of glyphs drawn from a transfer ID. Both people of a transfer have that ID, so they see the same
// seal. It helps to recognize a transfer. It proves nothing: anybody who knows the ID can draw it.

export const size = 19
// 0 empty, 1 dot, 2 ring, 3 square, 4 square with a core, 5 full square.
export type Cell = { column: number; row: number; level: number; accent: boolean }
export type Seal = { cells: readonly Cell[]; tone: number }
export const tones = 6

const middle = (size - 1) / 2

// Every place of the coin, from the center of the seal in steps of one cell.
export const places: readonly { column: number; row: number }[] = Array.from({ length: size * size },
  (_, at) => ({ column: at % size - middle, row: Math.floor(at / size) - middle }))
  .filter(({ column, row }) => Math.hypot(column, row) <= middle + .35)

// A small generator, so that every digit of the ID changes every choice below.
function numbers(id: string) {
  let state = 2166136261
  for (const char of id) state = Math.imul(state ^ char.charCodeAt(0), 16777619)
  return (count: number) => {
    state = state + 0x6d2b79f5 | 0
    let mixed = Math.imul(state ^ state >>> 15, state | 1)
    mixed ^= mixed + Math.imul(mixed ^ mixed >>> 7, mixed | 61)
    return ((mixed ^ mixed >>> 14) >>> 0) % count
  }
}

export function seal(id: string): Seal {
  const pick = numbers(id)
  const tone = pick(tones)
  // Four petals would make a cross, which already means something else.
  const petals = [3, 5, 6, 7, 8][pick(5)] ?? 5
  const turn = pick(2) * Math.PI
  const split = pick(3) * .18
  // A split petal loses its tip, so it starts longer.
  const reach = (.76 + pick(4) * .045) / (1 - split * .7)
  const waist = .28 + pick(4) * .08
  const slender = [.55, 1, 1.7][pick(3)] ?? 1
  const heart = 1 + pick(3) * .8
  const filling = pick(4)
  const behind = pick(3)
  const rim = pick(4)

  const cells = places.map(({ column, row }) => {
    const step = Math.hypot(column, row)
    const far = step / middle
    // From the top, and the same on the left and on the right. A flower with bent arms can look like a
    // swastika on a grid of squares. A shape with a mirror line never does.
    const angle = Math.atan2(Math.abs(column), -row)
    const wave = (.5 + .5 * Math.cos(petals * angle + turn)) * (1 - split * (.5 + .5 * Math.cos(2 * petals * angle)))
    const edge = reach * (waist + (1 - waist) * wave ** slender)
    let level = 0
    let accent = false
    if (step <= heart) {
      level = 5
      accent = true
    } else if (step <= heart + 1) {
      // A clear ring keeps the heart apart from the petals.
      level = 1
    } else if (far > .92) {
      const notch = Math.round(angle / Math.PI * 12)
      level = rim === 0 ? 1 : rim === 1 ? 2 : rim === 2 ? notch % 2 ? 5 : 1 : notch % 3 ? 1 : 5
      accent = rim === 3 && level === 5
    } else if (far < edge) {
      const tip = far / edge > .74
      level = filling === 0 ? 5 : filling === 1 ? tip ? 3 : 5 : filling === 2 ? tip ? 5 : 4 : 5
      accent = filling === 3 && tip
    } else if (behind && far < .84) {
      level = behind === 1 ? 1 : (column + row) % 2 ? 0 : 1
    }
    return { column, row, level, accent }
  }).filter(cell => cell.level)
  return { cells, tone }
}

// The outline of one glyph in units of a cell. Holes run the other way round, so one fill draws them all.
const box = (x: number, y: number, half: number, hole = false) => hole ?
  `M${x - half} ${y - half}v${2 * half}h${2 * half}v${-2 * half}z` : `M${x - half} ${y - half}h${2 * half}v${2 * half}h${-2 * half}z`
const disc = (x: number, y: number, radius: number, hole = false) => {
  const sweep = hole ? 0 : 1
  return `M${x - radius} ${y}a${radius} ${radius} 0 1 ${sweep} ${2 * radius} 0a${radius} ${radius} 0 1 ${sweep} ${-2 * radius} 0z`
}

export function glyph(level: number, x: number, y: number) {
  if (level === 1) return disc(x, y, .16)
  if (level === 2) return disc(x, y, .34) + disc(x, y, .19, true)
  if (level === 3) return box(x, y, .38) + box(x, y, .24, true)
  if (level === 4) return box(x, y, .4) + box(x, y, .27, true) + box(x, y, .13)
  return box(x, y, .41)
}

export const outline = (cells: readonly Cell[], accent: boolean) => cells.filter(cell => cell.accent === accent)
  .map(cell => glyph(cell.level, cell.column, cell.row)).join('')
