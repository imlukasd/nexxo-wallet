// nexxo-fp: 6d3753a6
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { createTransferSession } from '../src/features/transfer/session.ts'

const actorId = randomUUID()
const draft = { actorId, to: 'binh', amount: '120000' }
function scenario() {
  const stored = new Map<string, string>()
  const sent: Request[] = []
  const queue: Promise<Response>[] = []
  const open = (actor = actorId) => createTransferSession({
    actorId: actor, origin: 'http://localhost:8082',
    storage: {
      getItem: name => stored.get(name) ?? null,
      setItem: (name, value) => { stored.set(name, value) },
      removeItem: name => { stored.delete(name) },
    },
    async send(request) {
      sent.push(request)
      const reply = queue.shift()
      if (!reply) throw new TypeError('Simulated transport loss')
      return reply
    },
  })
  return { sent, open, stored, queue }
}

function reply(status: number, data: unknown) {
  return Response.json(data, {
    status, headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() },
  })
}

test('another actor cannot read or confirm an earlier draft', async () => {
  const tab = scenario()
  await tab.open().confirm(draft)
  const other = tab.open(randomUUID())
  await other.checkReceipt()
  assert.equal(other.state.phase, 'idle')
  await other.confirm(draft)
  assert.equal(other.state.phase, 'reauth')
  assert.equal(tab.sent.length, 1)
  assert.equal(tab.stored.size, 1)
})

test('a pending check serializes retry and the next read cannot replace a terminal result', async () => {
  const tab = scenario()
  await tab.open().confirm(draft)
  const session = tab.open()
  const deferred = Promise.withResolvers<Response>()
  tab.queue.push(deferred.promise)
  const lookup = session.checkReceipt()
  await session.retrySameTransfer()
  await session.checkReceipt()
  assert.equal(tab.sent.length, 2)
  const id = randomUUID()
  const key = tab.sent[0]?.headers.get('Idempotency-Key')
  deferred.resolve(reply(200, { ...draft, currency: 'VND', outcome: 'posted', key, id }))
  await lookup
  tab.queue.push(Promise.resolve(reply(404, { error: 'unresolved' })))
  await session.checkReceipt()
  assert.equal(tab.sent.length, 2)
  assert.equal(session.state.phase, 'posted')
  assert.ok(session.state.receipt?.id === id)
})

test('admission errors on retry do not erase an earlier uncertainty', async () => {
  for (const [status, error] of [
    [400, 'invalid_request'], [401, 'unauthorized'], [403, 'forbidden'], [429, 'rate_limited'],
  ] as const) {
    const tab = scenario()
    const first = tab.open()
    await first.confirm(draft)
    const denied = reply(status, { error })
    if (status === 429) denied.headers.set('Retry-After', '10')
    tab.queue.push(Promise.resolve(denied))
    await first.retrySameTransfer()
    assert.equal(tab.stored.size, 1)
    await tab.open().checkReceipt()
    assert.equal(tab.sent.length, 3)
    assert.equal(tab.sent.at(-1)?.method, 'GET')
    const key = tab.sent[0]?.headers.get('Idempotency-Key')
    assert.ok(key && tab.sent.every(req => req.headers.get('Idempotency-Key') === key))
  }
})

test('corrupt storage, non-JSON responses and mismatched fields cannot manufacture success', async () => {
  const tab = scenario()
  const first = tab.open()
  tab.queue.push(Promise.resolve(new Response('<html></html>', { status: 201 })))
  await first.confirm(draft)
  assert.equal(first.state.phase, 'unknown')
  const key = tab.sent[0]?.headers.get('Idempotency-Key')
  for (const field of [{ actorId: randomUUID() }, { amount: '120001' }, { to: 'chi' }]) {
    const session = tab.open()
    tab.queue.push(Promise.resolve(reply(200, {
      ...draft, outcome: 'posted', id: randomUUID(), key, currency: 'VND', ...field,
    })))
    await session.checkReceipt()
    assert.equal(session.state.phase, 'blocked')
  }
  tab.stored.set('nexxo:pending:' + actorId, '{')
  const reopened = tab.open()
  await reopened.checkReceipt()
  await reopened.confirm(draft)
  assert.equal(reopened.state.phase, 'blocked')
  assert.equal(tab.sent.length, 4)
})
