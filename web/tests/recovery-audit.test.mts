// nexxo-fp: f5a7c413
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { readJSON } from '../src/api/http.ts'
import { createTransferSession } from '../src/features/transfer/session.ts'

const actorId = randomUUID()
const draft = { actorId, to: 'binh', amount: '120000' }
const slot = 'nexxo:pending:' + actorId

function raw(status: number, body: string) {
  return new Response(body, {
    status,
    headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() },
  })
}

function fixture() {
  const records = new Map<string, string>()
  const traffic: Request[] = []
  const replies: ((request: Request) => Response)[] = []
  const storage = {
    readable: true,
    getItem(name: string) {
      if (!this.readable) throw new Error('Storage temporarily unavailable')
      return records.get(name) ?? null
    },
    setItem(name: string, value: string) { records.set(name, value) },
    removeItem(name: string) { records.delete(name) },
  }
  const open = () => createTransferSession({
    actorId, storage, origin: 'http://localhost:8082',
    async send(request) {
      traffic.push(request)
      const reply = replies.shift()
      if (!reply) throw new TypeError('Simulated connection loss')
      return reply(request)
    },
  })
  return { open, records, storage, traffic, replies }
}

const unresolved = () => raw(404, '{"error":"unresolved"}')

for (const field of ['to', 'amount', 'key', 'actor'] as const) {
  test('P1-01: changing the ' + field + ' field cannot enable a replacement submission', async () => {
    const tab = fixture()
    const session = tab.open()
    await session.confirm(draft)
    assert.equal(session.state.phase, 'unknown')
    const saved = tab.records.get(slot)
    assert.ok(saved)
    const changed = { to: 'chi', amount: '120001', key: randomUUID(), actor: randomUUID() }
    tab.records.set(slot, JSON.stringify({ ...JSON.parse(saved), [field]: changed[field] }))
    await session.checkReceipt()
    assert.equal(session.state.phase, 'blocked')

    tab.replies.push(unresolved, unresolved)
    await session.checkReceipt()
    await session.retrySameTransfer()
    const first = tab.traffic[0]
    assert.ok(first)
    assert.equal(tab.traffic.filter(req => req.method === 'POST').length, 1, 'A contradiction permitted another POST')
    assert.ok(tab.traffic.every(req => req.headers.get('X-Actor-ID') === actorId &&
      req.headers.get('Idempotency-Key') === first.headers.get('Idempotency-Key')), 'Lookup used a changed identity')
    assert.equal(session.state.phase, 'blocked')
  })
}

test('P1-01: a subsequent re-read must not forget a detected contradiction on reload', async () => {
  const tab = fixture()
  const first = tab.open()
  await first.confirm(draft)
  const saved = tab.records.get(slot)
  assert.ok(saved)
  tab.records.set(slot, JSON.stringify({ ...JSON.parse(saved), to: 'chi' }))
  await first.checkReceipt()
  assert.equal(first.state.phase, 'blocked')
  const reopened = tab.open()
  tab.replies.push(unresolved)
  await reopened.checkReceipt()
  await reopened.retrySameTransfer()
  assert.equal(tab.traffic.filter(req => req.method === 'POST').length, 1)
})

test('P3-01: a temporary initial read error can clear after a successful empty read', async () => {
  const tab = fixture()
  tab.storage.readable = false
  const session = tab.open()
  await session.checkReceipt()
  assert.equal(session.state.phase, 'blocked')
  await session.confirm(draft)
  assert.equal(tab.traffic.length, 0)
  tab.storage.readable = true
  await session.checkReceipt()
  assert.equal(session.state.phase, 'idle')
  assert.equal(tab.traffic.length, 0)
  await session.confirm(draft)
  assert.equal(tab.traffic.length, 1)
  assert.equal(tab.traffic[0]?.method, 'POST')
})

test('P3-01: missing storage after possible submission must never unlock a second draft', async () => {
  const tab = fixture()
  const session = tab.open()
  await session.confirm(draft)
  tab.records.delete(slot)
  await session.checkReceipt()
  await session.checkReceipt()
  session.dismiss()
  await session.confirm({ ...draft, to: 'chi' })
  assert.equal(session.state.phase, 'blocked')
  assert.equal(tab.traffic.filter(req => req.method === 'POST').length, 1)
})

test('P3-01: restored storage containing a real pending record requires a read, never an automatic write', async () => {
  const tab = fixture()
  await tab.open().confirm(draft)
  const session = tab.open()
  tab.storage.readable = false
  await session.checkReceipt()
  tab.storage.readable = true
  tab.replies.push(unresolved)
  await session.checkReceipt()
  assert.deepEqual(tab.traffic.map(req => req.method), ['POST', 'GET'])
  assert.equal(session.state.phase, 'unknown')
})

for (const [field, first] of [
  ['outcome', 'insufficient_funds'],
  ['actorId', randomUUID()],
  ['key', randomUUID()],
  ['id', randomUUID()],
  ['outco\\u006de', 'self_transfer'],
] as const) {
  test('P2-01: reject duplicate ' + field + ' before a 201 can settle', async () => {
    const tab = fixture()
    const session = tab.open()
    tab.replies.push(request => {
      const key = request.headers.get('Idempotency-Key')
      const last = JSON.stringify({ ...draft, key, id: randomUUID(), currency: 'VND', outcome: 'posted' })
      return raw(201, '{"' + field + '":' + JSON.stringify(first) + ',' + last.slice(1))
    })
    await session.confirm(draft)
    assert.equal(session.state.phase, 'unknown')
    assert.ok(!session.state.receipt && tab.records.has(slot), 'Ambiguity must preserve the pending intent')
  })
}

test('P2-01: an ambiguous receipt lookup keeps the original pending transfer', async () => {
  const tab = fixture()
  const session = tab.open()
  await session.confirm(draft)
  const saved = tab.records.get(slot)
  assert.ok(saved)
  tab.replies.push(request => {
    const key = request.headers.get('Idempotency-Key')
    const last = JSON.stringify({ ...draft, key, id: randomUUID(), currency: 'VND', outcome: 'posted' })
    return raw(200, '{"outcome":"self_transfer",' + last.slice(1))
  })
  await session.checkReceipt()
  assert.equal(session.state.phase, 'unknown')
  assert.ok(tab.records.get(slot) === saved)
  assert.deepEqual(tab.traffic.map(req => req.method), ['POST', 'GET'])
})

test('P2-01: duplicate identity fields inside a nested object are ambiguous', async () => {
  const body = '{"user":{"id":"' + randomUUID() + '","id":"' + actorId + '","handle":"alice"}}'
  assert.ok((await readJSON(raw(200, body))) === undefined, 'A duplicate user ID was accepted')
})

test('P2-01: repeated names in sibling objects and punctuation inside strings are valid', async () => {
  const valid = { items: [{ text: 'colon: "key": {}, \\ path' }, { text: 'again' }] }
  assert.deepEqual(await readJSON(raw(200, JSON.stringify(valid))), valid)
})
