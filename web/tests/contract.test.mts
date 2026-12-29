// nexxo-fp: ecbf4ce6
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { activityPage, amount, balances, handle, identity, recipient, sendable, vnd, wallet } from '../src/api/contract.ts'
import { sessionSeconds } from '../src/api/http.ts'

test('only canonical integer strings in the transfer range are admitted', () => {
  for (const invalid of ['0', '01', ' 1', '1 ', '1\n', '-1', '1.0', '1e3', '1,000', '1000001', '１２', 1, null]) {
    assert.equal(amount(invalid), false)
  }
  for (const valid of ['1', '999999', '1000000']) assert.equal(amount(valid), true)
  assert.equal(vnd('9007199254740993'), '9,007,199,254,740,993 VND')
  assert.equal(vnd('0'), '0 VND')
})

test('handles and identity match the wire contract', () => {
  for (const invalid of ['ab', 'a'.repeat(21), 'alice ', 'Alice', 'a-b', '@alice', 'al\nice']) {
    assert.equal(handle(invalid), false)
  }
  assert.ok(handle('a2_') && handle('x'.repeat(20)))
  const user = { id: randomUUID(), handle: 'alice' }
  assert.deepEqual(identity({ user }), user)
  assert.throws(() => identity({ ...user }))
  assert.throws(() => identity({ user: { ...user, extra: 1 } }))
})

test('a recipient must be the one that was asked for, with an exact month', () => {
  const found = { handle: 'binh', since: '2026-01', paidBefore: false }
  assert.equal(recipient(found, 'binh'), true)
  for (const bad of [{ ...found, handle: 'bihn' }, { ...found, since: '2026-13' }, { ...found, since: '2026-01-02' },
    { ...found, paidBefore: 'no' }, { ...found, balance: '1' }, { handle: 'binh' }, null]) {
    assert.equal(recipient(bad, 'binh'), false)
  }
})

test('a missing or malformed session time gives no deadline', () => {
  const read = (value?: string) => sessionSeconds(new Response(null, { headers: value === undefined ? {} : { 'X-Session-Seconds': value } }))
  assert.equal(read('900'), 900)
  assert.equal(read('0'), 0)
  for (const value of [undefined, '', '-1', '1.5', 'soon', '1234567']) assert.equal(read(value), null)
})

test('reject inconsistent activity, cursors, seed and calendar dates', () => {
  const seed = {
    id: randomUUID(), direction: 'seed', counterparty: null,
    recordedAt: '2026-02-28T15:00:00Z', amount: '1000000',
  }
  const page = { balance: '1000000', currency: 'VND', items: [seed], next: null }
  assert.deepEqual(wallet(page), page)
  assert.throws(() => wallet({ ...page, balance: 1000000 }))
  assert.throws(() => wallet({ ...page, next: seed.id }))
  assert.throws(() => wallet({ ...page, items: [seed, seed] }))
  for (const invalid of [
    { ...seed, recordedAt: '2026-02-30T00:00:00Z' },
    { ...seed, counterparty: 'alice' }, { ...seed, amount: '1' }, { ...seed, direction: 'denied' },
  ]) assert.throws(() => wallet({ ...page, items: [invalid] }))
})

test('MIN-01: a new payment starts at 10,000 VND while an older amount stays readable', () => {
  for (const value of ['1', '9999', '09999', '1000001', '10000.0', 10000]) assert.equal(sendable(value), false)
  for (const value of ['10000', '10001', '1000000']) assert.equal(sendable(value), true)
  assert.equal(amount('1'), true)
})

test('HIST-01: selected entries need a cursor that is their last entry on a full page', () => {
  const entry = () => ({ id: randomUUID(), direction: 'out', counterparty: 'binh', recordedAt: '2026-01-03T11:28:00Z', amount: '1' })
  const full = Array.from({ length: 20 }, entry)
  assert.equal(activityPage({ items: full, next: full.at(-1)?.id }).items.length, 20)
  assert.deepEqual(activityPage({ items: [], next: null }), { items: [], next: null })
  const one = entry()
  for (const bad of [{ items: [one, one], next: null }, { items: [one], next: one.id }, { items: full, next: full[0]?.id },
    { items: [...full, entry()], next: null }, { items: [{ ...one, amount: '0' }], next: null }, { items: [one] }, null]) {
    assert.throws(() => activityPage(bad))
  }
})

test('HIST-01: balances must answer the periods that were asked for and add up exactly', () => {
  const edges = [1_767_312_000, 1_767_398_400, 1_767_484_800]
  const time = (at = 0) => new Date(at * 1000).toISOString().replace('.000Z', 'Z')
  const first = { from: time(edges[0]), to: time(edges[1]), sent: '0', received: '0', openingCredit: '1000000', count: 1, balance: '1000000' }
  const second = { from: time(edges[1]), to: time(edges[2]), sent: '120000', received: '9007199254740993', openingCredit: '0', count: 2, balance: '9007199255620993' }
  const answer = { currency: 'VND', opening: '0', periods: [first, second] }
  assert.deepEqual(balances(answer, edges), { opening: '0', periods: [first, second] })
  for (const bad of [{ ...answer, opening: '1' }, { ...answer, currency: 'USD' }, { ...answer, periods: [first] },
    { ...answer, periods: [first, { ...second, balance: '9007199255620992' }] }, { ...answer, periods: [first, { ...second, from: time(edges[0]) }] },
    { ...answer, periods: [{ ...first, count: -1 }, second] }, { ...answer, periods: [{ ...first, sent: 0 }, second] }]) {
    assert.throws(() => balances(bad, edges))
  }
})
