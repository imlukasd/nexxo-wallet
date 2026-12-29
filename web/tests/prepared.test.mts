// nexxo-fp: e821380f
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import * as contract from '../src/api/contract.ts'
import { createTransferSession } from '../src/features/transfer/session.ts'

const origin = 'http://localhost:8082'
const actorId = randomUUID()
const pin = '482915'
const pendingSlot = 'nexxo:pending:' + actorId
const draftSlot = 'nexxo:draft:' + actorId

type Line = { to: string; amount: string }
const one: Line[] = [{ to: 'binh', amount: '50000' }]
const several: Line[] = [{ to: 'an_01', amount: '100000' }, { to: 'binh', amount: '50000' }]
// What the user was writing before the assistant prepared anything.
const own = JSON.stringify({ version: 1, actor: actorId, key: randomUUID(),
  lines: [{ to: 'mai', amount: '10000', problem: null }, { to: 'lan', amount: '', problem: null }] })

const reply = (status: number, body: unknown) => Response.json(body, { status })
const lost = null
const unresolved = () => reply(404, { error: 'unresolved' })

// An intent with one line is paid as a transfer, and with more as a batch.
const post = (lines: Line[]) => lines.length === 1 ? 'POST /v1/transfers' : 'POST /v1/batches'
const lookup = (lines: Line[]) => lines.length === 1 ? 'GET /v1/receipt' : 'GET /v1/batch-receipt'
const ask = 'GET /v1/intent'
const total = (lines: Line[]) => lines.reduce((sum, line) => sum + Number(line.amount), 0).toString()

// One browser tab that already holds a list the user is writing. Each request
// records what storage held at that moment.
function tab(lines: Line[], values = new Map([[draftSlot, own]]), review = { actorId, key: randomUUID(), prepared: randomUUID(), lines }) {
  const requests: { route: string; search: string; key: string | null; body: unknown; pending: string | null; draft: string | null }[] = []
  const replies: (Response | null)[] = []
  const storage = {
    getItem: (name: string) => values.get(name) ?? null,
    setItem(name: string, value: string) {
      assert.ok(!value.includes(pin), 'The PIN was stored')
      values.set(name, value)
    },
    removeItem(name: string) { values.delete(name) },
  }
  const open = (actor = actorId) => createTransferSession({
    actorId: actor, origin, storage,
    async send(request) {
      const url = new URL(request.url)
      requests.push({
        route: request.method + ' ' + url.pathname, search: url.search, key: request.headers.get('Idempotency-Key'),
        body: request.method === 'POST' ? await request.json() : null,
        pending: storage.getItem(pendingSlot), draft: storage.getItem(draftSlot),
      })
      const next = replies.shift()
      if (!next) throw new TypeError('Network connection lost')
      return next
    },
  })
  const posted = () => ({ id: randomUUID(), actorId, key: review.key, currency: 'VND', outcome: 'posted',
    ...(lines.length === 1 ? lines[0] : { total: total(lines), lines: lines.map(line => ({ id: randomUUID(), ...line })) }) })
  const denied = () => ({ id: randomUUID(), actorId, key: review.key, currency: 'VND', outcome: 'insufficient_funds',
    ...(lines.length === 1 ? lines[0] : { total: total(lines), lines: lines.map(line => ({ ...line, problem: null })) }) })
  const intent = (state: string) => ({
    id: review.prepared, key: state === 'awaiting' ? review.key : null, state, reason: state === 'refused' ? 'insufficient_funds' : null,
    preparedBy: 'Claude', total: total(lines), currency: 'VND', lines: lines.map(line => ({ ...line, lastPaidAt: null })),
    transactionIds: state === 'posted' ? lines.map(() => randomUUID()) : [],
    createdAt: '2026-12-28T03:00:00Z', expiresAt: '2026-12-28T03:30:00Z',
  })
  return { review, requests, replies, values, open, posted, denied, intent, routes: () => requests.map(request => request.route),
    pending: () => values.get(pendingSlot), draft: () => values.get(draftSlot) }
}
type Tab = ReturnType<typeof tab>

// A reload forgets everything except what storage holds.
const reload = (page: Tab) => tab(page.review.lines, new Map(page.values), page.review)
// The first request got no answer, and the user loaded the page again.
async function interrupted(lines: Line[]) {
  const page = tab(lines)
  page.replies.push(lost)
  await page.open().confirm(page.review, pin)
  assert.deepEqual(page.routes(), [post(lines)])
  const reopened = reload(page)
  return { ...reopened, session: reopened.open() }
}

for (const lines of [one, several]) {
  const kind = lines.length === 1 ? 'one person' : 'a list'

  test(`PREP-04: ${kind} is paid with the key of the intent and the user's own list stays`, async () => {
    const page = tab(lines)
    page.replies.push(reply(201, page.posted()))
    const session = page.open()
    await Promise.all([session.confirm(page.review, pin), session.confirm(page.review, pin)])

    assert.deepEqual(page.routes(), [post(lines)], 'Two confirmations must produce exactly one POST to the route for this many people')
    const sent = page.requests[0]
    assert.equal(sent?.key, page.review.key, 'Another key can pay the intent a second time')
    assert.deepEqual(sent.body, lines.length === 1 ? { ...lines[0], pin } : { lines, pin })
    assert.deepEqual(JSON.parse(sent.pending ?? 'null'), { version: 3, actor: actorId, key: page.review.key, prepared: page.review.prepared, lines })
    assert.equal(sent.draft, own, 'The own list was gone while the intent was sent')
    assert.equal(session.state.phase, 'posted')
    assert.equal(page.pending(), undefined)
    assert.equal(page.draft(), own)
  })

  test(`PREP-04: ${kind}: a stored refusal is final and does not replace the user's own list`, async () => {
    const page = tab(lines)
    page.replies.push(reply(422, page.denied()))
    const session = page.open()
    await session.confirm(page.review, pin)
    assert.equal(session.state.phase, 'denied')
    assert.equal(page.pending(), undefined)
    assert.equal(page.draft(), own)

    // The same refusal, found after a reload. Only the saved record can tell that this was an intent.
    const reopened = await interrupted(lines)
    reopened.replies.push(reply(200, reopened.denied()))
    await reopened.session.checkReceipt()
    assert.deepEqual(reopened.routes(), [lookup(lines)])
    assert.equal(reopened.session.state.phase, 'denied')
    assert.equal(reopened.pending(), undefined)
    assert.equal(reopened.draft(), own)
  })

  test(`PREP-04: ${kind}: a lost reply is found again after a reload`, async () => {
    const reopened = await interrupted(lines)
    reopened.replies.push(reply(200, reopened.posted()))
    await reopened.session.checkReceipt()
    assert.deepEqual(reopened.routes(), [lookup(lines)])
    assert.equal(reopened.requests[0]?.key, reopened.review.key)
    assert.equal(reopened.session.state.phase, 'posted')
    assert.equal(reopened.pending(), undefined)
    assert.equal(reopened.draft(), own)
  })

  test(`PREP-04: ${kind}: a first request that was certainly not stored returns to the same intent`, async () => {
    for (const [status, error, phase] of [[403, 'pin_incorrect', 'refused'], [403, 'pin_not_set', 'refused'],
      [400, 'invalid_request', 'rejected'], [429, 'rate_limited', 'rejected']] as const) {
      const page = tab(lines)
      page.replies.push(reply(status, { error }), reply(201, page.posted()))
      const session = page.open()
      await session.confirm(page.review, '000001')
      const state = session.snapshot()
      assert.equal(state.phase, phase, error)
      assert.equal(Reflect.get(state, 'prepared'), page.review.prepared, 'The page cannot tell which intent to show again')
      assert.equal(page.pending(), undefined, error)
      assert.equal(page.draft(), own, error)
      await session.confirm(page.review, pin)
      assert.equal(session.state.phase, 'posted', error)
      assert.deepEqual(page.requests.map(request => request.key), [page.review.key, page.review.key], error)
    }
  })

  test(`PREP-04: ${kind}: a closed intent ends the attempt, also on a retry, and frees the tab`, async () => {
    const page = tab(lines)
    page.replies.push(reply(403, { error: 'intent_closed' }))
    const first = page.open()
    await first.confirm(page.review, pin)
    assert.equal(first.state.phase, 'closed')
    assert.equal(page.pending(), undefined)
    assert.equal(page.draft(), own)

    const reopened = await interrupted(lines)
    const { session } = reopened
    reopened.replies.push(unresolved(), reply(200, reopened.intent('awaiting')), reply(403, { error: 'intent_closed' }))
    await session.checkReceipt()
    assert.equal(session.state.phase, 'unknown')
    await session.retrySameTransfer(pin)
    assert.equal(session.state.phase, 'closed')
    assert.equal(reopened.pending(), undefined, 'The closed payment still blocks this tab')
    assert.equal(reopened.draft(), own)

    session.dismiss()
    await session.confirm({ actorId, to: 'chi', amount: '10000' }, pin)
    assert.equal(reopened.routes().at(-1), 'POST /v1/transfers', 'Another transfer cannot start')
  })

  test(`PREP-04: ${kind}: an intent whose time is over ends an unknown attempt without a PIN`, async () => {
    for (const state of ['expired', 'dismissed']) {
      const reopened = await interrupted(lines)
      reopened.replies.push(unresolved(), reply(200, reopened.intent(state)))
      await reopened.session.checkReceipt()
      assert.deepEqual(reopened.routes(), [lookup(lines), ask], state)
      assert.equal(reopened.requests[1]?.search, '?id=' + reopened.review.prepared)
      assert.equal(reopened.session.state.phase, 'closed', state)
      assert.equal(reopened.pending(), undefined, state)
      assert.equal(reopened.draft(), own, state)
    }
  })

  test(`PREP-04: ${kind}: a payment that commits between the two questions is shown as paid`, async () => {
    const reopened = await interrupted(lines)
    reopened.replies.push(unresolved(), reply(200, reopened.intent('posted')), reply(200, reopened.posted()))
    await reopened.session.checkReceipt()
    assert.deepEqual(reopened.routes(), [lookup(lines), ask, lookup(lines)])
    assert.equal(reopened.session.state.phase, 'posted')
    assert.equal(reopened.pending(), undefined)
  })

  test(`PREP-04: ${kind}: nothing else than a closed state of this intent ends an unknown attempt`, async () => {
    const answers: [string, (intent: Tab['intent']) => Response | null][] = [
      ['still open', intent => reply(200, intent('awaiting'))],
      ['paid, but its receipt is not visible', intent => reply(200, intent('posted'))],
      ['no answer', () => lost],
      ['unavailable', () => reply(503, { error: 'unavailable' })],
      ['not found', () => reply(404, { error: 'intent_not_found' })],
      ['another user signed in', () => reply(403, { error: 'forbidden' })],
      ['another intent', intent => reply(200, { ...intent('expired'), id: randomUUID() })],
      ['other content', intent => reply(200, { ...intent('expired'), total: '7', lines: [{ to: 'chi', amount: '7', lastPaidAt: null }] })],
      ['an incomplete answer', () => reply(200, { state: 'expired' })],
    ]
    for (const [name, answer] of answers) {
      const reopened = await interrupted(lines)
      const before = reopened.pending()
      assert.ok(before)
      reopened.replies.push(unresolved(), answer(reopened.intent), unresolved())
      await reopened.session.checkReceipt()
      assert.equal(reopened.routes()[1], ask, name)
      assert.ok(!['closed', 'idle', 'posted', 'denied'].includes(reopened.session.state.phase), name + ' was shown as ' + reopened.session.state.phase)
      assert.equal(reopened.pending(), before, name + ' discarded the payment')
      assert.ok(!reopened.routes().some(route => route.startsWith('POST')), name + ' sent money')
      assert.equal(reopened.draft(), own, name)
    }
  })

  test(`PREP-04: ${kind}: two tabs ask with the same key`, async () => {
    const first = tab(lines)
    const second = tab(lines, new Map())
    first.replies.push(reply(201, first.posted()))
    await first.open().confirm(first.review, pin)
    second.replies.push(reply(201, first.posted()))
    const session = second.open()
    await session.confirm(first.review, pin)
    assert.equal(first.requests[0]?.key, first.review.key)
    assert.equal(second.requests[0]?.key, first.review.key)
    assert.equal(session.state.phase, 'posted')
  })

  test(`PREP-04: ${kind}: a conflict blocks the tab, and an expired intent does not lift that`, async () => {
    const page = tab(lines)
    page.replies.push(reply(409, { error: 'key_reused' }))
    const session = page.open()
    await session.confirm(page.review, pin)
    assert.equal(session.state.phase, 'blocked')
    const reopened = reload(page)
    const again = reopened.open()
    reopened.replies.push(unresolved(), reply(200, page.intent('expired')))
    await again.checkReceipt()
    assert.equal(again.state.phase, 'blocked')
    assert.ok(reopened.pending())
    assert.equal(reopened.draft(), own)
  })
}

test('PREP-04: intent_closed does not end a payment that no assistant prepared', async () => {
  const page = tab(one)
  page.replies.push(lost, reply(403, { error: 'intent_closed' }))
  const session = page.open()
  await session.confirm({ actorId, to: 'binh', amount: '50000' }, pin)
  const before = page.pending()
  await session.retrySameTransfer(pin)
  assert.notEqual(session.state.phase, 'closed')
  assert.equal(page.pending(), before)
})

test('PREP-04: an incomplete intent is neither sent nor recovered', async () => {
  const many = Array.from({ length: 21 }, (_, index) => ({ to: 'person_' + index, amount: '1' }))
  const good = tab(several).review
  for (const [name, change] of Object.entries({
    'no key': { key: null }, 'a damaged key': { key: 'x' }, 'a damaged ID': { prepared: '1' }, 'nobody': { lines: [] },
    'too many': { lines: many }, 'somebody twice': { lines: [...one, ...one] },
    'too much': { lines: [{ to: 'binh', amount: '600000' }, { to: 'chi', amount: '400001' }] },
  })) {
    const page = tab(several)
    const session = page.open()
    await session.confirm({ ...good, ...change } as typeof good, pin)
    assert.equal(session.state.phase, 'rejected', name)

    const { actorId: actor, ...rest } = { ...good, ...change }
    const damaged = tab(several, new Map([[draftSlot, own], [pendingSlot, JSON.stringify({ version: 3, actor, ...rest })]]))
    const restored = damaged.open()
    await restored.checkReceipt()
    assert.equal(restored.state.phase, 'blocked', name)
    assert.deepEqual([...page.routes(), ...damaged.routes()], [], name)
    assert.equal(damaged.draft(), own)
  }
})

test('PREP-04: another user can neither confirm nor see the intent', async () => {
  const page = tab(several)
  const session = page.open(randomUUID())
  await session.confirm(page.review, pin)
  assert.equal(session.state.phase, 'reauth')
  assert.deepEqual(page.routes(), [])
})

test('PREP-04: only a complete and consistent intent is accepted', () => {
  assert.equal(typeof contract.preparedIntent, 'function', 'No prepared intent in the contract')
  const { intent } = tab(several)
  const open = intent('awaiting')
  const paid = intent('posted')
  for (const state of ['awaiting', 'posted', 'refused', 'dismissed', 'expired']) assert.ok(contract.preparedIntent(intent(state)), state)
  assert.ok(contract.preparedIntent(tab(one).intent('awaiting')))
  const [first, second] = open.lines
  for (const [name, value] of Object.entries({
    'a missing field': { ...open, preparedBy: undefined },
    'an extra field': { ...open, note: '' },
    'an open intent without its key': { ...open, key: null },
    'a closed intent with a key': { ...intent('expired'), key: randomUUID() },
    'an unknown state': { ...open, state: 'confirmed' },
    'a refusal without a reason': { ...intent('refused'), reason: null },
    'a reason without a refusal': { ...open, reason: 'insufficient_funds' },
    'a wrong sum': { ...open, total: '149999' },
    'another currency': { ...open, currency: 'USD' },
    'nobody': { ...open, lines: [], total: '0' },
    'a repeated recipient': { ...open, lines: [first, first], total: '200000' },
    'a line without the last payment': { ...open, lines: [first, { to: 'binh', amount: '50000' }] },
    'a damaged time': { ...open, lines: [first, { ...second, lastPaidAt: 'yesterday' }] },
    'an end that is no time': { ...open, expiresAt: 'soon' },
    'a payment without its entries': { ...paid, transactionIds: [] },
    'entries without a payment': { ...open, transactionIds: paid.transactionIds },
    'no name': { ...open, preparedBy: '' },
    'nothing': null,
  })) assert.ok(!contract.preparedIntent(value), name + ' was accepted')
})
