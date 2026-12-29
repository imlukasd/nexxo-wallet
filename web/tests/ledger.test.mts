// nexxo-fp: 060aaaea
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import test from 'node:test'
import { append, contacts, entries, search, sentRecently, withBalances } from '../src/features/wallet/ledger.ts'
import type { Movement, Wallet } from '../src/api/contract.ts'

const at = '2026-01-03T11:28:00Z'
const move = (direction: 'in' | 'out', counterparty: string, amount: string): Movement =>
  ({ id: randomUUID(), direction, counterparty, amount, recordedAt: at })
const seed = (): Movement => ({ id: randomUUID(), direction: 'seed', counterparty: null, amount: '1000000', recordedAt: at })
const page = (balance: string, items: Movement[], next: string | null = null): Wallet => ({ balance, currency: 'VND', items, next })

test('each entry carries the exact balance that followed it', () => {
  const data = page('950000', [move('in', 'chi', '70000'), move('out', 'binh', '120000'), seed()])
  assert.deepEqual(entries(data).map(item => item.after), ['950000', '880000', '1000000'])
})

test('balances above the safe integer range stay exact', () => {
  const data = page('900719925474099312345679', [move('in', 'chi', '1'), move('out', 'binh', '1')], randomUUID())
  assert.deepEqual(entries(data).map(item => item.after), ['900719925474099312345679', '900719925474099312345678'])
})

test('history that cannot add up shows no derived balance', () => {
  const overdrawn = page('10', [move('in', 'chi', '20')], randomUUID())
  const unexplained = page('1000001', [seed()])
  for (const data of [overdrawn, unexplained]) assert.deepEqual(entries(data).map(item => item.after), [null])
  assert.deepEqual(entries(page('0', [])), [])
})

test('an older page keeps the first balance and cannot overlap', () => {
  const first = page('1000001', [move('in', 'chi', '1')], randomUUID())
  const older = page('5000000', [seed()])
  const merged = append(first, older)
  assert.equal(merged.balance, '1000001')
  assert.equal(merged.next, null)
  assert.deepEqual(entries(merged).map(item => item.after), ['1000001', '1000000'])
  assert.throws(() => append(first, first), /Overlapping/)
})

// Payments to a busy wallet can become visible after newer ones. Page one was
// read without such a credit, so undoing it there would give a wrong balance.
test('an older page with an entry from just before the first read shows no derived balance', () => {
  const readAt = Date.parse(at)
  const recorded = (item: Movement, secondsBefore: number): Movement =>
    ({ ...item, recordedAt: new Date(readAt - secondsBefore * 1000).toISOString() })
  const first = { ...page('1030000', [recorded(move('in', 'chi', '20000'), 1)], randomUUID()), readAt }
  const late = recorded(move('in', 'binh', '50000'), 2)
  const old = recorded(move('in', 'dung', '10000'), 60)
  const two = append(first, page('1080000', [late, old], randomUUID()))
  assert.deepEqual(entries(two).map(item => item.after), ['1030000', null, null])
  const all = append(two, page('1080000', [recorded(seed(), 120)]))
  assert.equal(all.balance, '1030000')
  assert.deepEqual(entries(all).map(item => item.after), ['1030000', null, null, null])
})

test('an older page recorded well before the first read keeps its exact balances', () => {
  const readAt = Date.parse(at)
  const recorded = (item: Movement, secondsBefore: number): Movement =>
    ({ ...item, recordedAt: new Date(readAt - secondsBefore * 1000).toISOString() })
  const first = { ...page('1030000', [recorded(move('in', 'chi', '20000'), 1)], randomUUID()), readAt }
  const all = append(first, page('1030000', [recorded(move('in', 'dung', '10000'), 6), recorded(seed(), 120)]))
  assert.deepEqual(entries(all).map(item => item.after), ['1030000', '1010000', '1000000'])
})

test('search covers handles, exact amounts, IDs and direction filters', () => {
  const list = entries(page('950000', [move('in', 'chi', '70000'), move('out', 'binh', '120000'), seed()]))
  const names = (query: string, filter?: 'all' | 'sent' | 'received') => search(list, query, filter).map(item => item.counterparty)
  assert.deepEqual(names('@BIN'), ['binh'])
  assert.deepEqual(names('120,000 VND'), ['binh'])
  assert.deepEqual(names('70000'), ['chi'])
  assert.deepEqual(names(list[1]?.id ?? 'missing'), ['binh'])
  assert.deepEqual(names('', 'received'), ['chi'])
  assert.deepEqual(names('', 'sent'), ['binh'])
  assert.equal(names('').length, 3)
  assert.deepEqual(contacts(list), ['chi', 'binh'])
})

test('the repeat warning needs the same recipient, amount and a recent send', () => {
  const list = entries(page('880000', [move('out', 'binh', '120000'), seed()]))
  const now = Date.parse(at)
  assert.equal(sentRecently(list, 'binh', '120000', now + 599_000), true)
  assert.equal(sentRecently(list, 'binh', '120000', now + 601_000), false)
  assert.equal(sentRecently(list, 'binh', '120001', now), false)
  assert.equal(sentRecently(list, 'chi', '120000', now), false)
})

test('an entry that was read by time has a balance only when the loaded history knows it', () => {
  const list = entries(page('950000', [move('in', 'chi', '70000'), move('out', 'binh', '120000'), seed()]))
  const old = move('in', 'dung', '50000')
  const known = { ...(list[1] ?? assert.fail()), after: null }
  assert.deepEqual(withBalances([known, old], list).map(item => item.after), ['880000', null])
})
