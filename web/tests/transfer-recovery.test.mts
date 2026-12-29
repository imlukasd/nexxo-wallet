// nexxo-fp: 0d9362be
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { createTransferSession } from '../src/features/transfer/session.ts'

const origin = 'http://localhost:8082'
const actorId = randomUUID()
const review = { actorId, to: 'missing_recipient', amount: '120000' }
const pendingKey = `nexxo:pending:${actorId}`
const uuidV4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

function response(status: number, body: unknown) {
  return Response.json(body, {
    status,
    headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() },
  })
}

// Record requests before responding. Keep keys, bodies and private fields out of assertion output.
function scenario(options: { loseDenial?: boolean } = {}) {
  const values = new Map<string, string>()
  const requests: Request[] = []
  const snapshots: (string | null)[] = []
  const replies: Response[] = []
  const withheld: Response[] = []
  const storage = {
    getItem: (name: string) => values.get(name) ?? null,
    setItem(name: string, value: string) { values.set(name, value) },
    removeItem(name: string) { values.delete(name) },
  }
  function openTabSession(userId = actorId) {
    return createTransferSession({
      actorId: userId,
      origin,
      storage,
      async send(request) {
        requests.push(request)
        snapshots.push(storage.getItem(pendingKey))
        if (options.loseDenial && request.method === 'POST') {
          const key = request.headers.get('Idempotency-Key')
          if (key) withheld.push(response(422, denial(key)))
          throw new TypeError('Connection lost after settlement')
        }
        const reply = replies.shift()
        if (!reply) throw new TypeError('Network connection lost')
        return reply
      },
    })
  }
  function restorePending() {
    const key = randomUUID()
    storage.setItem(pendingKey, JSON.stringify({
      version: 1, actor: actorId, key, to: review.to, amount: review.amount,
    }))
    return key
  }
  function checkTraffic(expected: string[], key: string) {
    assert.equal(requests.length, expected.length, 'Unexpected number of transfer requests')
    for (const [index, request] of requests.entries()) {
      const route = `${request.method} ${new URL(request.url).pathname}`
      assert.ok(route === expected[index], `Unexpected method or path at request ${index + 1}`)
      assert.ok(request.url === origin + new URL(request.url).pathname, 'Expected same origin and no query')
      assert.ok(request.headers.get('X-Actor-ID') === actorId, 'Wrong actor')
      assert.ok(request.headers.get('Idempotency-Key') === key, 'Intent key changed')
    }
  }
  return { openTabSession, restorePending, checkTraffic, requests, replies, storage, snapshots, withheld }
}

function denial(key: string) {
  return {
    id: randomUUID(), actorId, key, outcome: 'recipient_not_found',
    to: review.to, amount: review.amount, currency: 'VND',
  }
}

const post = 'POST /v1/transfers'
const lookup = 'GET /v1/receipt'

test('a double confirmation persists one intent before POST and survives a lost 422', async () => {
  const tab = scenario({ loseDenial: true })
  const session = tab.openTabSession()
  await Promise.all([session.confirm(review), session.confirm(review)])

  assert.equal(tab.requests.length, 1, 'Two confirmations must produce exactly one POST')
  const request = tab.requests[0]
  assert.ok(request)
  const key = request.headers.get('Idempotency-Key')
  assert.ok(key && uuidV4.test(key), 'Missing or invalid intent key')
  tab.checkTraffic([post], key)
  assert.ok(request.headers.get('X-Wallet-Request') === '1', 'Missing write header')
  assert.ok(request.headers.get('Content-Type')?.startsWith('application/json'), 'Expected JSON')
  const body: unknown = await request.json().catch(() => undefined)
  assert.ok(matches(body, { to: review.to, amount: review.amount }), 'Unexpected transfer body')

  const saved = tab.snapshots[0]
  assert.ok(saved, 'Missing snapshot at the instant of POST')
  assert.ok(matches(JSON.parse(saved), {
    version: 1, actor: actorId, key, to: review.to, amount: review.amount,
  }), 'Expected only the five pending fields')
  assert.equal(session.state.phase, 'unknown')
  assert.ok(tab.storage.getItem(pendingKey) === saved, 'Network loss discarded the intent')

  const withheld = tab.withheld[0]
  assert.ok(withheld && withheld.status === 422, 'Expected a withheld denial')
  const receipt: unknown = await withheld.json()
  assert.ok(receipt && typeof receipt === 'object' && 'id' in receipt && typeof receipt.id === 'string')
  const reopened = tab.openTabSession()
  tab.replies.push(response(200, receipt))
  await reopened.checkReceipt()
  tab.checkTraffic([post, lookup], key)
  assert.equal(reopened.state.phase, 'denied')
  assert.ok(reopened.state.receipt?.id === receipt.id, 'Wrong denial ID')
  assert.equal(reopened.state.receipt?.outcome, 'recipient_not_found')
  assert.ok(tab.storage.getItem(pendingKey) === null, 'Settled intent still pending')
})

function matches(value: unknown, expected: Record<string, string | number>) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false
  return Object.keys(value).length === Object.keys(expected).length &&
    Object.entries(expected).every(([name, field]) =>
      Object.hasOwn(value, name) && Reflect.get(value, name) === field
    )
}

test('a provisional 404 preserves the original intent until Check again finds the denial', async () => {
  const tab = scenario()
  const key = tab.restorePending()
  const saved = tab.storage.getItem(pendingKey)
  const session = tab.openTabSession()
  tab.replies.push(response(404, { error: 'unresolved' }))
  await session.checkReceipt()
  tab.checkTraffic([lookup], key)
  assert.equal(session.state.phase, 'unknown')
  assert.ok(tab.storage.getItem(pendingKey) === saved, '404 discarded the pending transfer')

  await session.confirm({ ...review, to: 'binh' })
  tab.checkTraffic([lookup], key)
  assert.ok(tab.storage.getItem(pendingKey) === saved, 'A new draft replaced the pending transfer')

  const receipt = denial(key)
  tab.replies.push(response(200, receipt))
  await session.checkReceipt()
  tab.checkTraffic([lookup, lookup], key)
  assert.equal(session.state.phase, 'denied')
  assert.ok(session.state.receipt?.id === receipt.id, 'Wrong denial ID after 404')
  assert.ok(tab.storage.getItem(pendingKey) === null, 'Matching denial did not clear pending')
})

test('a receipt with a different key blocks retry even if all visible fields match', async () => {
  const tab = scenario()
  const key = tab.restorePending()
  const session = tab.openTabSession()
  const saved = tab.storage.getItem(pendingKey)
  tab.replies.push(response(200, { ...denial(randomUUID()), outcome: 'posted' }))
  await session.checkReceipt()
  tab.checkTraffic([lookup], key)
  assert.equal(session.state.phase, 'blocked')
  assert.ok(!session.state.receipt, 'Unverified receipt exposed')
  await session.retrySameTransfer()
  tab.checkTraffic([lookup], key)
  assert.ok(tab.storage.getItem(pendingKey) === saved, 'Mismatch discarded the original intent')
})

test('only an explicit retry after 404 reuses the original intent and fields', async () => {
  const tab = scenario()
  const key = tab.restorePending()
  const session = tab.openTabSession()
  tab.replies.push(response(404, { error: 'unresolved' }))
  await session.checkReceipt()
  tab.checkTraffic([lookup], key)

  const receipt = denial(key)
  tab.replies.push(response(422, receipt))
  await session.retrySameTransfer()
  tab.checkTraffic([lookup, post], key)
  const retry = tab.requests[1]
  assert.ok(retry)
  const body: unknown = await retry.json().catch(() => undefined)
  assert.ok(matches(body, { to: review.to, amount: review.amount }), 'Retry changed transfer body')
  assert.equal(session.state.phase, 'denied')
  assert.ok(session.state.receipt?.id === receipt.id, 'Wrong retry decision ID')
  assert.ok(tab.storage.getItem(pendingKey) === null, 'Retry left a settled intent pending')
})

// A tab can hold a transfer from before the minimum of 10,000 VND. The server looks for a decision before it
// refuses the amount, so its 400 is final once no earlier request can still be running.
function small(amount = '5000') {
  const values = new Map<string, string>()
  const replies: (Response | null)[] = []
  const requests: Request[] = []
  const clock = { now: 0 }
  const key = randomUUID()
  values.set(pendingKey, JSON.stringify({ version: 1, actor: actorId, key, to: 'binh', amount }))
  const session = createTransferSession({
    actorId, origin, now: () => clock.now,
    storage: {
      getItem: name => values.get(name) ?? null,
      setItem(name, value) { values.set(name, value) },
      removeItem(name) { values.delete(name) },
    },
    async send(request) {
      requests.push(request)
      const reply = replies.shift()
      if (!reply) throw new TypeError('Network connection lost')
      return reply
    },
  })
  async function retry(at: number, reply: Response | null) {
    clock.now = at * 1000
    replies.push(reply)
    await session.retrySameTransfer()
    return session.state.phase
  }
  async function look(reply: Response) {
    replies.push(reply)
    await session.checkReceipt()
    return session.state.phase
  }
  return { session, key, requests, replies, retry, look, pending: () => values.get(pendingKey) }
}
const tooSmall = () => response(400, { error: 'invalid_request' })
const unresolved = () => response(404, { error: 'unresolved' })

test('MIN-01: an old transfer below the minimum that was never recorded frees the tab', async () => {
  const tab = small()
  assert.equal(await tab.look(unresolved()), 'unknown')
  assert.equal(await tab.retry(1, tooSmall()), 'unknown', 'The first request can still be running')
  assert.ok(tab.pending(), 'The transfer was dropped too early')
  const early = tab.session.snapshot()
  assert.match('note' in early ? early.note ?? '' : '', /10,000 VND/)

  assert.equal(await tab.retry(61, tooSmall()), 'rejected')
  const late = tab.session.snapshot()
  assert.match('note' in late ? late.note ?? '' : '', /never recorded/)
  assert.equal(tab.pending(), undefined)

  tab.session.dismiss()
  assert.equal(tab.session.state.phase, 'idle')
  await tab.session.confirm({ actorId, to: 'binh', amount: '10000' }, '482915')
  const next = tab.requests.at(-1)?.headers.get('Idempotency-Key')
  assert.ok(next && uuidV4.test(next) && next !== tab.key, 'A new transfer needs its own key')
  assert.equal(tab.requests.length, 4)
})

test('MIN-01: an old small transfer that was recorded late still shows its receipt', async () => {
  const tab = small()
  await tab.look(unresolved())
  assert.equal(await tab.retry(1, tooSmall()), 'unknown')
  const receipt = { id: randomUUID(), actorId, key: tab.key, outcome: 'posted', to: 'binh', amount: '5000', currency: 'VND' }
  assert.equal(await tab.look(response(200, receipt)), 'posted')
  assert.equal(tab.session.state.receipt?.id, receipt.id)
})

test('MIN-01: a retry without an answer starts the wait again, and a refused one does not', async () => {
  const tab = small()
  await tab.look(unresolved())
  assert.equal(await tab.retry(50, null), 'unknown')
  assert.equal(await tab.retry(61, tooSmall()), 'unknown', 'The lost retry can still be running')
  assert.equal(await tab.retry(109, tooSmall()), 'unknown')
  assert.equal(await tab.retry(110, tooSmall()), 'rejected')
})

test('MIN-01: no other refusal of a retry frees the tab', async () => {
  for (const [name, amount, reply] of [
    ['an allowed amount', '10000', tooSmall()],
    ['a limit', '5000', response(429, { error: 'rate_limited' })],
    ['another 400', '5000', response(400, { error: 'other' })],
    ['a server error', '5000', response(503, { error: 'unavailable' })],
  ] as const) {
    const tab = small(amount)
    await tab.look(unresolved())
    assert.equal(await tab.retry(3600, reply), 'unknown', name)
    assert.ok(tab.pending(), name)
  }
})
