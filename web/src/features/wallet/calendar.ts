// nexxo-fp: 1b9c1202
// The calendar of the person at this device. The server only gets moments, so no time zone is guessed there.
export type Unit = 'hours' | 'days' | 'months'

export const midnight = (date: Date, days = 0) => new Date(date.getFullYear(), date.getMonth(), date.getDate() + days)
const seconds = (date: Date) => Math.floor(date.getTime() / 1000)

// The page that holds a date: its day, its month or its year.
export function pageOf(unit: Unit, date: Date) {
  return unit === 'hours' ? midnight(date) : new Date(date.getFullYear(), unit === 'days' ? date.getMonth() : 0, 1)
}

export function turn(unit: Unit, page: Date, by: number) {
  return unit === 'hours' ? midnight(page, by) :
    unit === 'days' ? new Date(page.getFullYear(), page.getMonth() + by, 1) : new Date(page.getFullYear() + by, 0, 1)
}

// Where the periods of a page begin, and where the last one ends. A day has 23 or 25 hours when the clocks change.
export function edgesOf(unit: Unit, page: Date): number[] {
  const end = seconds(turn(unit, page, 1))
  const edges: number[] = []
  if (unit === 'hours') for (let at = seconds(page); at < end; at += 3600) edges.push(at)
  else for (let step = 0; ; step++) {
    const at = seconds(unit === 'days' ? midnight(page, step) : new Date(page.getFullYear(), step, 1))
    if (at >= end) break
    edges.push(at)
  }
  return [...edges, end]
}

// The period that holds a moment, or the nearest one.
export function periodAt(edges: readonly number[], moment: number) {
  const next = edges.findIndex(edge => edge > moment)
  return next < 0 ? edges.length - 2 : Math.max(0, next - 1)
}

const format = (options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat('en-US', options)
const [weekday, monthDay, monthOnly, year, hour, time, shortDay, narrow] = [
  format({ weekday: 'long', month: 'long', day: 'numeric' }), format({ month: 'short', day: 'numeric' }), format({ month: 'long' }),
  format({ year: 'numeric' }), format({ hour: 'numeric' }), format({ hour: 'numeric', minute: '2-digit' }),
  format({ weekday: 'short', month: 'short', day: 'numeric' }), format({ month: 'short' }),
]

export const titleOf = (unit: Unit, page: Date) => unit === 'months' ? year.format(page) :
  unit === 'days' ? monthOnly.format(page) + ' ' + year.format(page) : weekday.format(page)

export function nameOfPeriod(unit: Unit, edge: number) {
  const date = new Date(edge * 1000)
  return unit === 'hours' ? time.format(date) + ' – ' + time.format(new Date((edge + 3600) * 1000)) :
    unit === 'days' ? shortDay.format(date) : monthOnly.format(date) + ' ' + year.format(date)
}

// Few marks below the bars. The rest stay empty.
export function markOf(unit: Unit, edge: number) {
  const date = new Date(edge * 1000)
  if (unit === 'months') return narrow.format(date)
  if (unit === 'days') return date.getDate() % 7 === 1 ? String(date.getDate()) : ''
  return date.getHours() % 6 === 0 ? hour.format(date) : ''
}

export type RangeName = 'any' | 'today' | 'week' | 'month' | 'thisMonth' | 'custom'
export type Range = { name: RangeName; from: string; to: string }
export const anyTime: Range = { name: 'any', from: '', to: '' }

// The value of a date field, in local time.
export const dateValue = (date: Date) =>
  [String(date.getFullYear()).padStart(4, '0'), ...[date.getMonth() + 1, date.getDate()].map(part => String(part).padStart(2, '0'))].join('-')
export function readDate(value: string) {
  const parts = /^(\d{4})-(\d\d)-(\d\d)$/.exec(value)
  if (!parts) return null
  const date = new Date(Number(parts[1]), Number(parts[2]) - 1, Number(parts[3]))
  return dateValue(date) === value && date.getTime() >= 0 ? date : null
}

// Both days of a range belong to it, so it ends where the day after begins.
export function spanOf({ name, from, to }: Range, now: Date): readonly [number, number] | null {
  const tomorrow = seconds(midnight(now, 1))
  switch (name) {
    case 'today': return [seconds(midnight(now)), tomorrow]
    case 'week': return [seconds(midnight(now, -6)), tomorrow]
    case 'month': return [seconds(midnight(now, -29)), tomorrow]
    case 'thisMonth': return [seconds(pageOf('days', now)), seconds(turn('days', now, 1))]
    case 'custom': {
      const [first, last] = [readDate(from), readDate(to)]
      return first && last && first <= last ? [seconds(first), seconds(midnight(last, 1))] : null
    }
    default: return null
  }
}

export function spanName([from, to]: readonly [number, number]) {
  const [first, last] = [new Date(from * 1000), midnight(new Date(to * 1000), -1)]
  return dateValue(first) === dateValue(last) ? monthDay.format(first) : monthDay.format(first) + ' – ' + monthDay.format(last)
}
