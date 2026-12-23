// nexxo-fp: ecbf4ce6
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { amount, handle, identity, recipient, vnd, wallet } from '../src/api/contract.ts'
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
