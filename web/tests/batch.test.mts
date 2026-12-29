// nexxo-fp: e519157f
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import * as contract from '../src/api/contract.ts'
import { createTransferSession } from '../src/features/transfer/session.ts'

const origin = 'http://localhost:8082'
const actorId = randomUUID()
const pendingSlot = 'nexxo:pending:' + actorId
const draftSlot = 'nexxo:draft:' + actorId
const uuidV4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/
const dinner = [{ to: 'binh', amount: '250000' }, { to: 'chi', amount: '120000' }, { to: 'dung', amount: '30000' }]
const post = 'POST /v1/batches'
const lookup = 'GET /v1/batch-receipt'

type Line = { to: string; amount: string }
const sum = (lines: Line[]) => lines.reduce((total, line) => total + Number(line.amount), 0).toString()
const posted = (key: string, lines = dinner) => ({
  id: randomUUID(), actorId, key, outcome: 'posted', total: sum(lines), currency: 'VND',
  lines: lines.map(line => ({ id: randomUUID(), ...line })),
})
const refused = (key: string, bad: Record<string, string> = {}, lines = dinner) => ({
  id: randomUUID(), actorId, key, outcome: Object.keys(bad).length ? 'line_refused' : 'insufficient_funds',
  total: sum(lines), currency: 'VND', lines: lines.map(line => ({ ...line, problem: bad[line.to] ?? null })),
})
const reply = (status: number, body: unknown) => Response.json(body, { status })

// One browser tab. Each request records what storage held at that moment.
function tab(values = new Map<string, string>()) {
  const requests: { route: string; key: string | null; body: unknown; pending: string | null; draft: string | null }[] = []
  const replies: Response[] = []
  const refuse = new Set<string>()
  const storage = {
    getItem: (name: string) => values.get(name) ?? null,
    setItem(name: string, value: string) {
      if (refuse.has('set ' + name)) throw new Error('Quota exceeded')
      values.set(name, value)
    },
    removeItem(name: string) { values.delete(name) },
  }
  const clock = { now: 0 }
  const open = (actor = actorId) => createTransferSession({
    actorId: actor, origin, storage, now: () => clock.now,
    async send(request) {
      requests.push({
        route: request.method + ' ' + new URL(request.url).pathname, key: request.headers.get('Idempotency-Key'),
        body: request.method === 'POST' ? await request.json() : null,
        pending: storage.getItem(pendingSlot), draft: storage.getItem(draftSlot),
      })
      const next = replies.shift()
      if (!next) throw new TypeError('Network connection lost')
      return next
    },
  })
  const saved = (slot: string): unknown => JSON.parse(storage.getItem(slot) ?? 'null')
  return { open, clock, requests, replies, refuse, storage, values, saved, routes: () => requests.map(request => request.route) }
}

function drafted(lines = dinner) {
  const key = randomUUID()
  const page = tab()
  page.storage.setItem(draftSlot, JSON.stringify({ version: 1, actor: actorId, key, lines: lines.map(line => ({ ...line, problem: null })) }))
  return { ...page, key, review: { actorId, key, lines } }
}
const interrupted = (lines = dinner) => {
  const page = drafted(lines)
  page.storage.removeItem(draftSlot)
  page.storage.setItem(pendingSlot, JSON.stringify({ version: 2, actor: actorId, key: page.key, lines }))
  return page
}

test('BATCH-03: a list moves from the draft to one pending record before the only POST', async () => {
  const page = drafted()
  const session = page.open()
  await Promise.all([session.confirm(page.review, '482915'), session.confirm(page.review, '482915')])

  assert.deepEqual(page.routes(), [post], 'Two confirmations must produce exactly one POST')
  const sent = page.requests[0]
  assert.equal(sent?.key, page.key, 'The key belongs to the draft')
  assert.deepEqual(sent.body, { lines: dinner, pin: '482915' })
  assert.deepEqual(JSON.parse(sent.pending ?? 'null'), { version: 2, actor: actorId, key: page.key, lines: dinner })
  assert.equal(sent.draft, null, 'A list that is being paid must not stay a draft')
  assert.ok(![...page.values.values()].some(value => value.includes('482915')), 'The PIN was stored')
  assert.equal(session.state.phase, 'unknown')

  const answer = posted(page.key)
  page.replies.push(reply(200, answer))
  const reopened = page.open()
  await reopened.checkReceipt()
  assert.deepEqual(page.routes(), [post, lookup])
  assert.equal(page.requests[1]?.key, page.key)
  assert.equal(reopened.state.phase, 'posted')
  assert.deepEqual(reopened.state.receipt, { id: answer.id, outcome: 'posted', total: '400000', currency: 'VND', lines: answer.lines })
  assert.equal(page.values.size, 0, 'A paid list left something behind')
})

test('BATCH-03: a refusal gives every line back, marks the bad ones and starts a new key', async () => {
  for (const [name, bad] of [['bad lines', { chi: 'recipient_not_found' }], ['too little money', {}]] as const) {
    for (const lost of [false, true]) {
      const page = drafted()
      const session = page.open()
      if (!lost) page.replies.push(reply(422, refused(page.key, bad)))
      await session.confirm(page.review, '482915')
      if (lost) {
        page.replies.push(reply(200, refused(page.key, bad)))
        await session.checkReceipt()
      }
      assert.equal(session.state.phase, 'denied', name)
      assert.equal(page.saved(pendingSlot), null)
      const draft = page.saved(draftSlot) as { key: string; lines: unknown }
      assert.deepEqual(draft.lines, dinner.map(line => ({ ...line, problem: (bad as Record<string, string>)[line.to] ?? null })))
      assert.match(draft.key, uuidV4)
      assert.notEqual(draft.key, page.key, 'A refusal is final for its key')

      session.dismiss()
      const lines = dinner.filter(line => line.to !== 'chi')
      page.replies.push(reply(201, posted(draft.key, lines)))
      await session.confirm({ actorId, key: draft.key, lines }, '482915')
      assert.equal(session.state.phase, 'posted')
      assert.equal(page.requests.at(-1)?.key, draft.key)
      assert.equal(page.values.size, 0)
    }
  }
})

test('BATCH-03: a first request that was certainly not stored returns the same draft', async () => {
  for (const [status, error, phase] of [[403, 'pin_incorrect', 'refused'], [403, 'pin_not_set', 'refused'], [400, 'invalid_request', 'rejected'],
    [429, 'rate_limited', 'rejected'], [401, 'unauthorized', 'reauth']] as const) {
    const page = drafted()
    const before = page.saved(draftSlot)
    const session = page.open()
    page.replies.push(reply(status, { error }))
    await session.confirm(page.review, '000001')
    assert.deepEqual(page.routes(), [post], error)
    assert.equal(session.state.phase, phase, error)
    assert.deepEqual(page.saved(draftSlot), before, error)
    assert.equal(page.saved(pendingSlot), null, error)
  }
})

test('BATCH-03: nothing short of the stored result opens a list whose result is unknown', async () => {
  for (const [status, error] of [[404, 'unresolved'], [503, 'unavailable'], [429, 'rate_limited']] as const) {
    const page = interrupted()
    const before = page.storage.getItem(pendingSlot)
    const session = page.open()
    page.replies.push(reply(status, { error }))
    await session.checkReceipt()
    assert.equal(session.state.phase, 'unknown', error)
    await session.confirm({ actorId, key: randomUUID(), lines: dinner.slice(1) }, '482915')
    await session.confirm({ actorId, to: 'binh', amount: '10000' }, '482915')
    assert.deepEqual(page.routes(), [lookup], 'Another payment started while the first is unknown')
    assert.equal(page.storage.getItem(pendingSlot), before)
    assert.equal(page.saved(draftSlot), null, 'The unknown list can be edited')
  }
  for (const [status, error] of [[400, 'invalid_request'], [403, 'pin_incorrect'], [429, 'rate_limited'], [503, 'unavailable']] as const) {
    const page = interrupted()
    const before = page.storage.getItem(pendingSlot)
    const session = page.open()
    page.replies.push(reply(404, { error: 'unresolved' }), reply(status, { error }))
    await session.checkReceipt()
    await session.retrySameTransfer('000001')
    assert.deepEqual(page.routes(), [lookup, post])
    assert.equal(page.requests[1]?.key, page.key)
    assert.deepEqual(page.requests[1]?.body, { lines: dinner, pin: '000001' })
    assert.equal(session.state.phase, 'unknown', 'Refusing a retry settles nothing')
    assert.equal(page.storage.getItem(pendingSlot), before)
    assert.equal(page.saved(draftSlot), null)
  }
})

test('BATCH-03: a duplicated tab asks with the same key', async () => {
  const first = drafted()
  const second = tab(new Map(first.values))
  await first.open().confirm(first.review, '482915')
  second.replies.push(reply(201, posted(first.key)))
  const session = second.open()
  await session.confirm(first.review, '482915')
  assert.equal(first.requests[0]?.key, first.key)
  assert.equal(second.requests[0]?.key, first.key)
  assert.equal(session.state.phase, 'posted')
  assert.equal(second.values.size, 0)
})

test('BATCH-03: another list is never shown as the result', async () => {
  const swapped = [{ to: 'binh', amount: '120000' }, { to: 'chi', amount: '250000' }, { to: 'dung', amount: '30000' }]
  const answers: [string, (key: string) => unknown][] = [
    ['swapped amounts', key => posted(key, swapped)],
    ['another order', key => posted(key, dinner.toReversed())],
    ['a missing line', key => posted(key, dinner.slice(0, 2))],
    ['another recipient', key => posted(key, dinner.map(line => line.to === 'chi' ? { ...line, to: 'chii' } : line))],
    ['another total', key => ({ ...posted(key), total: '400001' })],
    ['another key', () => posted(randomUUID())],
    ['another payer', key => ({ ...posted(key), actorId: randomUUID() })],
    ['another currency', key => ({ ...posted(key), currency: 'USD' })],
    ['a refusal of another list', key => refused(key, {}, swapped)],
  ]
  for (const [name, answer] of answers) {
    for (const status of [200, 201]) {
      const page = status === 200 ? interrupted() : drafted()
      const session = page.open()
      page.replies.push(reply(status, answer(page.key)))
      await (status === 200 ? session.checkReceipt() : session.confirm(page.review, '482915'))
      assert.equal(page.requests.length, 1, name)
      assert.ok(['unknown', 'blocked'].includes(session.state.phase), name + ' was shown as ' + session.state.phase)
      assert.ok(!session.state.receipt, name)
      assert.ok(page.saved(pendingSlot), name + ' discarded the list')
      assert.equal(page.saved(draftSlot), null, name + ' opened the list')
    }
  }
})

test('BATCH-03: a key that was used for another list blocks sending', async () => {
  const page = drafted()
  const session = page.open()
  page.replies.push(reply(409, { error: 'key_reused' }))
  await session.confirm(page.review, '482915')
  assert.equal(session.state.phase, 'blocked')
  await session.retrySameTransfer('482915')
  await session.confirm({ actorId, key: randomUUID(), lines: dinner }, '482915')
  assert.deepEqual(page.routes(), [post])
  assert.ok(page.saved(pendingSlot))
})

test('BATCH-03: nothing is sent or lost when storage refuses', async () => {
  const page = drafted()
  const before = page.saved(draftSlot)
  page.refuse.add('set ' + pendingSlot)
  const session = page.open()
  await session.confirm(page.review, '482915')
  assert.equal(session.state.phase, 'blocked')
  assert.deepEqual(page.routes(), [])
  assert.deepEqual(page.saved(draftSlot), before)

  // The refusal arrived, but the list cannot be saved for editing. It stays where it is.
  const full = drafted()
  const other = full.open()
  full.refuse.add('set ' + draftSlot)
  full.replies.push(reply(422, refused(full.key, { chi: 'recipient_not_found' })))
  await other.confirm(full.review, '482915')
  assert.equal(other.state.phase, 'denied')
  assert.ok(full.saved(pendingSlot), 'The only copy of the list was deleted')
})

test('BATCH-03: a reload between the answer and the cleanup shows no paid draft', async () => {
  const page = interrupted()
  page.storage.setItem(draftSlot, JSON.stringify({ version: 1, actor: actorId, key: page.key, lines: dinner.map(line => ({ ...line, problem: null })) }))
  page.replies.push(reply(200, posted(page.key)))
  const session = page.open()
  await session.checkReceipt()
  assert.equal(session.state.phase, 'posted')
  assert.equal(page.values.size, 0)
})

test('BATCH-03: one tab has one open payment of either kind, and a transfer leaves the draft alone', async () => {
  const single = tab()
  const key = randomUUID()
  single.storage.setItem(pendingSlot, JSON.stringify({ version: 1, actor: actorId, key, to: 'binh', amount: '120000' }))
  const session = single.open()
  single.replies.push(reply(404, { error: 'unresolved' }))
  await session.checkReceipt()
  await session.confirm({ actorId, key: randomUUID(), lines: dinner }, '482915')
  assert.deepEqual(single.routes(), ['GET /v1/receipt'])

  const page = drafted()
  const before = page.saved(draftSlot)
  const other = page.open()
  const send = other.confirm({ actorId, to: 'binh', amount: '120000' }, '482915')
  const own = (page.saved(pendingSlot) as { key: string }).key
  assert.notEqual(own, page.key)
  await send
  page.replies.push(reply(200, { id: randomUUID(), actorId, key: own, outcome: 'posted', to: 'binh', amount: '120000', currency: 'VND' }))
  await other.checkReceipt()
  assert.equal(other.state.phase, 'posted')
  assert.deepEqual(page.saved(draftSlot), before)

  // The same draft can still be paid afterwards.
  other.dismiss()
  page.replies.push(reply(201, posted(page.key)))
  await other.confirm(page.review, '482915')
  assert.equal(other.state.phase, 'posted')
  assert.equal(page.requests.at(-1)?.key, page.key)
})

test('MIN-01: a new list needs 10,000 VND for everybody, but one that was sent before that rule is still recovered', async () => {
  const lines: Line[] = [{ to: 'binh', amount: '9999' }, { to: 'chi', amount: '10000' }]
  const page = drafted(lines)
  const session = page.open()
  await session.confirm(page.review, '482915')
  assert.equal(session.state.phase, 'rejected')
  assert.deepEqual(page.routes(), [])
  const old = interrupted(lines)
  old.replies.push(reply(200, posted(old.key, lines)))
  const restored = old.open()
  await restored.checkReceipt()
  assert.equal(restored.state.phase, 'posted')
})

test('MIN-01: an old list below the minimum that was never recorded becomes a draft again', async () => {
  const lines: Line[] = [{ to: 'binh', amount: '9999' }, { to: 'chi', amount: '10000' }]
  const page = interrupted(lines)
  const session = page.open()
  page.replies.push(reply(404, { error: 'unresolved' }), reply(400, { error: 'invalid_request' }), reply(400, { error: 'invalid_request' }))
  await session.checkReceipt()
  await session.retrySameTransfer()
  assert.equal(session.state.phase, 'unknown')
  assert.ok(page.saved(pendingSlot))
  page.clock.now = 60_000
  await session.retrySameTransfer()
  assert.equal(session.state.phase, 'rejected')
  assert.equal(page.saved(pendingSlot), null)
  // The same key: if the server knew it after all, a corrected list could not be paid on top.
  assert.deepEqual(page.saved(draftSlot), { version: 1, actor: actorId, key: page.key, lines: lines.map(line => ({ ...line, problem: null })) })
})

test('BATCH-03: an invalid list is neither sent nor recovered', async () => {
  const many = Array.from({ length: 21 }, (_, index) => ({ to: 'person_' + index, amount: '10000' }))
  const lists: Line[][] = [[], dinner.slice(0, 1), many, [...dinner, { to: 'binh', amount: '10000' }],
    [{ to: 'binh', amount: '600000' }, { to: 'chi', amount: '400001' }], [{ to: 'binh', amount: '0' }, { to: 'chi', amount: '10000' }],
    [{ to: 'Binh', amount: '10000' }, { to: 'chi', amount: '10000' }]]
  for (const lines of lists) {
    const page = drafted(lines)
    const session = page.open()
    await session.confirm(page.review, '482915')
    assert.equal(session.state.phase, 'rejected')
    const damaged = interrupted(lines)
    const restored = damaged.open()
    await restored.checkReceipt()
    assert.equal(restored.state.phase, 'blocked')
    assert.deepEqual([...page.routes(), ...damaged.routes()], [])
  }
  const largest = many.slice(1).map(line => ({ ...line, amount: '50000' }))
  const page = drafted(largest)
  page.replies.push(reply(201, posted(page.key, largest)))
  const session = page.open()
  await session.confirm(page.review, '482915')
  assert.equal(session.state.phase, 'posted')
})

test('BATCH-03: another user can neither confirm nor see the list', async () => {
  const page = drafted()
  const session = page.open(randomUUID())
  await session.confirm(page.review, '482915')
  assert.equal(session.state.phase, 'reauth')
  assert.deepEqual(page.routes(), [])
  assert.ok(page.saved(draftSlot))
})

test('BATCH-03: only a complete and consistent receipt of a batch is accepted', () => {
  assert.equal(typeof contract.batchReceipt, 'function', 'No batch receipt in the contract')
  const key = randomUUID()
  const paid = posted(key)
  const denied = refused(key, { chi: 'recipient_not_found', dung: 'self_transfer' })
  for (const value of [paid, denied, refused(key)]) assert.ok(contract.batchReceipt(value), value.outcome)
  const [first, ...rest] = paid.lines
  const [bad, ...others] = denied.lines
  for (const [name, value] of Object.entries({
    'a missing field': { ...paid, currency: undefined },
    'an extra field': { ...paid, note: '' },
    'a wrong sum': { ...paid, total: '399999' },
    'a repeated payment ID': { ...paid, lines: [first, ...rest.map(line => ({ ...line, id: first?.id }))] },
    'a repeated recipient': { ...paid, lines: [first, first] , total: '500000' },
    'one line': { ...paid, lines: [first], total: '250000' },
    'a paid line without an ID': { ...paid, lines: dinner },
    'a paid line with a problem': { ...paid, lines: paid.lines.map(line => ({ ...line, problem: null })) },
    'a refusal without a reason': { ...denied, lines: denied.lines.map(line => ({ ...line, problem: null })) },
    'a reason without a refusal': { ...denied, outcome: 'insufficient_funds' },
    'an unknown reason': { ...denied, lines: [{ ...bad, problem: 'blocked' }, ...others] },
    'an outcome of a transfer': { ...denied, outcome: 'recipient_not_found' },
    'a refusal with a payment ID': { ...denied, lines: paid.lines },
    'a list that is no list': { ...paid, lines: { 0: first } },
    'nothing': null,
  })) assert.ok(!contract.batchReceipt(value), name + ' was accepted')
})
