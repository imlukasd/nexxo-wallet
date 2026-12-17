// nexxo-fp: 551df0f5
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { createTransferSession } from '../src/features/transfer/session.ts'

test('a contradictory marker seen on reload cannot be forgotten when the marker disappears', async () => {
  const actorId = randomUUID()
  const slot = 'nexxo:pending:' + actorId
  const values = new Map<string, string>()
  let posts = 0
  // A new storage adapter simulates a fresh document over the same tab data.
  const reload = () => createTransferSession({
    actorId, origin: 'http://localhost:8082',
    storage: {
      getItem: name => values.get(name) ?? null,
      setItem(name, value) { values.set(name, value) },
      removeItem(name) { values.delete(name) },
    },
    async send(request) {
      if (request.method === 'POST') {
        posts++
        throw new TypeError('Response lost')
      }
      return Response.json({ error: 'unresolved' }, {
        status: 404, headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() },
      })
    },
  })
  const first = reload()
  await first.confirm({ actorId, to: 'binh', amount: '120000' })
  const saved = values.get(slot)
  assert.ok(saved)
  values.set(slot, JSON.stringify({ ...JSON.parse(saved), to: 'chi' }))
  await first.checkReceipt()
  const next = reload()
  await next.checkReceipt()
  assert.equal(next.state.phase, 'blocked')
  values.delete(slot + ':lookup-only')
  await next.checkReceipt()
  await next.retrySameTransfer()
  assert.equal(posts, 1)
  assert.equal(next.state.phase, 'blocked')
})

test('a valid pending record seen before a guard read error prevents empty recovery', async () => {
  const actorId = randomUUID()
  const slot = 'nexxo:pending:' + actorId
  let fault = true
  const session = createTransferSession({
    actorId, origin: 'http://localhost:8082',
    storage: {
      getItem(name) {
        if (!fault) return null
        if (name !== slot) throw new Error('Guard unavailable')
        return JSON.stringify({ version: 1, actor: actorId, key: randomUUID(), to: 'binh', amount: '120000' })
      },
      setItem() {},
      removeItem() {},
    },
    async send() { throw new Error('Offline') },
  })
  await session.checkReceipt()
  assert.equal(session.state.phase, 'blocked')
  fault = false
  await session.checkReceipt()
  assert.equal(session.state.phase, 'blocked')
})

test('a remount before the first check preserves the original instruction', async () => {
  const actorId = randomUUID()
  const slot = 'nexxo:pending:' + actorId
  const records = new Map<string, string>()
  const storage = {
    getItem: (name: string) => records.get(name) ?? null,
    setItem: (name: string, value: string) => { records.set(name, value) },
    removeItem: (name: string) => { records.delete(name) },
  }
  let posts = 0
  const open = () => createTransferSession({
    actorId, origin: 'http://localhost:8082', storage,
    async send(request) {
      if (request.method === 'POST') posts++
      throw new TypeError('Response lost')
    },
  })
  await open().confirm({ actorId, to: 'binh', amount: '120000' })
  const saved = records.get(slot)
  assert.ok(saved)
  records.set(slot, JSON.stringify({ ...JSON.parse(saved), to: 'chi' }))
  const session = open()
  await session.checkReceipt()
  await session.retrySameTransfer()
  assert.equal(posts, 1)
  assert.equal(session.state.phase, 'blocked')
})

for (const fault of ['key', 'missing']) {
  test('P1-01: failed guard persistence and a ' + fault + ' change survive account switching', async () => {
    const actorId = randomUUID()
    const slot = 'nexxo:pending:' + actorId
    const values = new Map<string, string>()
    const storage = {
      getItem: (name: string) => values.get(name) ?? null,
      setItem(name: string, value: string) {
        if (name.endsWith(':lookup-only')) throw new Error('Quota exhausted')
        values.set(name, value)
      },
      removeItem(name: string) { values.delete(name) },
    }
    const traffic: string[] = []
    const open = (actor = actorId) => createTransferSession({
      actorId: actor, origin: 'http://localhost:8082', storage,
      async send(request) {
        traffic.push(request.method)
        if (request.method === 'POST') throw new TypeError('Response lost')
        return Response.json({ error: 'unresolved' }, {
          status: 404, headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() },
        })
      },
    })
    const first = open()
    await first.confirm({ actorId, to: 'binh', amount: '120000' })
    const saved = values.get(slot)
    assert.ok(saved)
    if (fault === 'missing') values.delete(slot)
    else values.set(slot, JSON.stringify({ ...JSON.parse(saved), key: randomUUID() }))
    await first.checkReceipt()
    assert.equal(first.state.phase, 'blocked')

    const other = open(randomUUID())
    await other.checkReceipt()
    assert.equal(other.state.phase, 'idle')
    const alice = open()
    await alice.checkReceipt()
    await alice.retrySameTransfer()
    await alice.confirm({ actorId, to: 'chi', amount: '120000' })
    assert.equal(alice.state.phase, 'blocked')
    assert.deepEqual(traffic, ['POST'])
  })
}
