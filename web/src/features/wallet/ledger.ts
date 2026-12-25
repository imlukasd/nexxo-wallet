// nexxo-fp: b0073f36
import { type Movement, type Wallet, vnd } from '../../api/contract.ts'

// `after` is the wallet balance right after this entry, or null if it cannot be derived.
export type Entry = Movement & { after: string | null }
export type Filter = 'all' | 'sent' | 'received'

const signed = (item: Movement) => item.direction === 'out' ? -BigInt(item.amount) : BigInt(item.amount)

// The API returns the balance and the first page from one snapshot, newest
// first. Undoing each entry in turn therefore gives the exact earlier balance.
// Data that cannot add up gives no derived balance rather than a wrong one.
// With `exact`, only that many entries have a derived balance.
export function entries(data: History): Entry[] {
  let balance = BigInt(data.balance)
  let consistent = true
  const { exact = data.items.length } = data
  const list = data.items.map((item, index) => {
    if (index >= exact) return { ...item, after: null }
    const after = balance
    balance -= signed(item)
    if (balance < 0n) consistent = false
    return { ...item, after: after.toString() }
  })
  if (data.next === null && exact === data.items.length && balance !== 0n) consistent = false
  return consistent ? list : list.map(item => ({ ...item, after: null }))
}

// `readAt` is the server time of the first page. `exact` counts its entries if
// the older ones cannot be derived from its balance.
export type History = Wallet & { readAt?: number; exact?: number }

// A payment can take its place in the history and become visible seconds later,
// so the first page may have missed it. The gap is normally milliseconds. This
// covers one request that uses all its 3 seconds and assumes that the clocks of
// the app and the database agree within about a second.
const settled = 5_000

// Older pages keep the balance of the first page, as the architecture requires.
export function append(first: History, older: Wallet): History {
  const known = new Set(first.items.map(item => item.id))
  if (older.items.some(item => known.has(item.id))) throw new Error('Overlapping history')
  const { readAt } = first
  const late = readAt !== undefined && older.items.some(item => Date.parse(item.recordedAt) > readAt - settled)
  return { ...first, items: [...first.items, ...older.items], next: older.next,
    ...(late && first.exact === undefined ? { exact: first.items.length } : {}) }
}

export function contacts(list: readonly Entry[]): string[] {
  return [...new Set(list.flatMap(item => item.counterparty ?? []))]
}

export const nameOf = (item: Movement) => item.counterparty ?? 'Opening credit'
export const verbOf = (item: Movement) =>
  item.direction === 'out' ? 'Sent' : item.direction === 'in' ? 'Received' : 'One-time credit'
export const signedVND = (item: Movement) => (item.direction === 'out' ? '−' : '+') + vnd(item.amount)

const clock = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit' })
const zoned = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })
const short = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' })
const long = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric' })

export function day(iso: string, now = new Date()) {
  const date = new Date(iso)
  const yesterday = new Date(now)
  yesterday.setDate(now.getDate() - 1)
  if (date.toDateString() === now.toDateString()) return 'Today'
  if (date.toDateString() === yesterday.toDateString()) return 'Yesterday'
  return (date.getFullYear() === now.getFullYear() ? short : long).format(date)
}
export const when = (iso: string) => day(iso) + ' · ' + clock.format(new Date(iso))
export const fullTime = (iso: string) => long.format(new Date(iso)) + ' · ' + clock.format(new Date(iso))
export const zonedTime = (iso: string) => long.format(new Date(iso)) + ' · ' + zoned.format(new Date(iso))

export function search(list: readonly Entry[], query: string, filter: Filter = 'all'): Entry[] {
  const text = query.trim().toLowerCase().replace(/^@/, '')
  const digits = text.replace(/[,\s]|vnd/g, '')
  return list.filter(item =>
    (filter === 'all' || item.direction === (filter === 'sent' ? 'out' : 'in')) &&
    (item.amount === digits ||
      [nameOf(item), verbOf(item), item.id, fullTime(item.recordedAt)].join(' ').toLowerCase().includes(text)))
}

// A nudge before paying the same person twice. Only the intent key makes a retry safe.
// `now` must be server time: a device clock can be minutes away from recordedAt.
export function sentRecently(list: readonly Entry[], to: string, amount: string, now = Date.now()) {
  return list.some(item => item.direction === 'out' && item.counterparty === to && item.amount === amount &&
    Math.abs(now - Date.parse(item.recordedAt)) < 600_000)
}

// Heights for the 1000 × 200 chart. Only the drawing leaves exact integers.
export function heights(balances: readonly string[]): number[] {
  const values = balances.map(BigInt)
  const low = values.reduce((a, b) => a < b ? a : b, values[0] ?? 0n)
  const high = values.reduce((a, b) => a > b ? a : b, values[0] ?? 0n)
  return values.map(value => high === low ? 100 : 187 - Number((value - low) * 17100n / (high - low)) / 100)
}
