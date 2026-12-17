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
