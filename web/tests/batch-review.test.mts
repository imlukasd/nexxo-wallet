// nexxo-fp: cd2d8530
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { createTransferSession } from '../src/features/transfer/session.ts'

// Found by the independent review of WEB-004.
const actorId = randomUUID()
const pendingSlot = 'nexxo:pending:' + actorId
const draftSlot = 'nexxo:draft:' + actorId
const lines = [{ to: 'binh', amount: '250000' }, { to: 'chi', amount: '120000' }]
const reply = (status: number, body: unknown) => Response.json(body, { status })
const posted = (key: string) => ({ id: randomUUID(), actorId, key, outcome: 'posted', total: '370000', currency: 'VND',
  lines: lines.map(line => ({ id: randomUUID(), ...line })) })

function tab(pending: boolean) {
  const key = randomUUID()
  const values = new Map([pending ? [pendingSlot, JSON.stringify({ version: 2, actor: actorId, key, lines })] :
    [draftSlot, JSON.stringify({ version: 1, actor: actorId, key, lines: lines.map(line => ({ ...line, problem: null })) })]] as [string, string][])
  const refuse = new Set<string>()
  const replies: (Response | undefined)[] = []
  const sent: string[] = []
  const open = () => createTransferSession({
    actorId, origin: 'http://localhost:8082',
    storage: {
      getItem: name => values.get(name) ?? null,
      setItem(name, value) {
        if (refuse.has('set')) throw new Error('Quota exceeded')
        values.set(name, value)
      },
      removeItem(name) { if (!refuse.has('remove ' + name)) values.delete(name) },
    },
    async send(request) {
      sent.push(request.method + ' ' + request.headers.get('Idempotency-Key'))
      const next = replies.shift()
      if (!next) throw new TypeError('Network connection lost')
      return next
    },
  })
  return { key, values, refuse, replies, sent, open, review: { actorId, key, lines } }
}

test('BATCH-03: a list that can no longer be sent stays readable', async () => {
  const used = tab(false)
  used.replies.push(reply(409, { error: 'key_reused' }))
  const first = used.open()
  await first.confirm(used.review, '482915')
  assert.deepEqual(Reflect.get(first.snapshot(), 'lines'), lines)

  const full = tab(false)
  full.refuse.add('set')
  const second = full.open()
  await second.confirm(full.review, '482915')
  assert.equal(second.state.phase, 'blocked')
  assert.deepEqual(Reflect.get(second.snapshot(), 'lines'), lines)
  assert.deepEqual(full.sent, [])
})

test('BATCH-03: a paid list whose cleanup fails keeps its receipt and is only looked up again', async () => {
  for (const stuck of [draftSlot, pendingSlot]) {
    const page = tab(true)
    // The draft of a list that is already pending can only be a leftover.
    page.values.set(draftSlot, JSON.stringify({ version: 1, actor: actorId, key: page.key, lines: lines.map(line => ({ ...line, problem: null })) }))
    page.refuse.add('remove ' + stuck)
    const receipt = posted(page.key)
    page.replies.push(reply(200, receipt), reply(200, receipt))
    const session = page.open()
    await session.checkReceipt()
    const state = session.snapshot()
    assert.ok(state.phase === 'posted' && state.cleanupFailed, stuck)
    assert.ok(page.values.has(pendingSlot), 'The only record of the payment was deleted')
    session.dismiss()
    assert.equal(session.state.phase, 'posted')
    const reopened = page.open()
    await reopened.confirm(page.review, '482915')
    assert.equal(reopened.state.phase, 'blocked')
    await page.open().checkReceipt()
    assert.deepEqual(page.sent, ['GET ' + page.key, 'GET ' + page.key])
  }
})

test('BATCH-03: every other answer to a retry leaves the list locked', async () => {
  const wrong = { ...posted(randomUUID()), total: '1' }
  for (const [status, body, phase] of [[401, { error: 'unauthorized' }, 'reauth'], [403, { error: 'forbidden' }, 'reauth'],
    [409, { error: 'key_reused' }, 'blocked'], [500, 'broken', 'unknown'], [200, wrong, 'unknown'], [201, wrong, 'unknown']] as const) {
    const page = tab(true)
    const before = page.values.get(pendingSlot)
    page.replies.push(reply(404, { error: 'unresolved' }), reply(status, body))
    const session = page.open()
    await session.checkReceipt()
    await session.retrySameTransfer('482915')
    assert.equal(session.state.phase, phase, String(status))
    assert.equal(page.values.get(pendingSlot), before, String(status))
    assert.ok(!page.values.has(draftSlot), String(status))
  }
})

test('BATCH-03: an unclear answer to the first request locks the list', async () => {
  const answers = [() => reply(500, { error: 'internal' }), () => new Response('<h1>Bad gateway</h1>', { status: 502 }),
    (key: string) => reply(201, { ...posted(key), lines: 'none' }), (key: string) => reply(200, posted(key)), (key: string) => reply(422, posted(key))]
  for (const [index, answer] of answers.entries()) {
    const page = tab(false)
    page.replies.push(answer(page.key))
    const session = page.open()
    await session.confirm(page.review, '482915')
    assert.ok(['unknown', 'blocked'].includes(session.state.phase), String(index))
    assert.ok(page.values.has(pendingSlot) && !page.values.has(draftSlot), String(index))
  }
})
