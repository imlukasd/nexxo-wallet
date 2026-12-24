// nexxo-fp: c6a0bac6
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { createTransferSession } from '../src/features/transfer/session.ts'

const origin = 'http://localhost:8082'
const pin = '482915'
const reasons = ['pin_not_set', 'pin_required', 'pin_incorrect', 'pin_locked'] as const

function scenario() {
  const actorId = randomUUID()
  const values = new Map<string, string>()
  const requests: Request[] = []
  const replies: (Response | null)[] = []
  const session = createTransferSession({
    actorId, origin,
    storage: {
      getItem: name => values.get(name) ?? null,
      setItem(name, value) {
        assert.ok(!value.includes(pin), 'PIN was stored')
        values.set(name, value)
      },
      removeItem(name) { values.delete(name) },
    },
    async send(request) {
      requests.push(request)
      const reply = replies.shift()
      if (!reply) throw new TypeError('Network connection lost')
      return reply
    },
  })
  const review = { actorId, to: 'binh', amount: '120000' }
  const key = (index: number) => requests[index]?.headers.get('Idempotency-Key')
  const posted = (index: number) => Response.json({ id: randomUUID(), actorId, key: key(index), to: review.to,
    amount: review.amount, currency: 'VND', outcome: 'posted' }, { status: 201 })
  const refused = (error: string) => Response.json({ error }, { status: 403 })
  const pending = () => values.get('nexxo:pending:' + actorId)
  return { session, review, requests, replies, key, posted, refused, pending }
}

for (const reason of reasons) {
  test(`a first transfer refused with ${reason} is certain and can be confirmed again`, async () => {
    const tab = scenario()
    tab.replies.push(tab.refused(reason))
    await tab.session.confirm(tab.review, '730164')
    assert.deepEqual(tab.session.snapshot(), { phase: 'refused', reason })
    assert.equal(tab.pending(), undefined, 'Refused transfer still pending')
    await tab.session.confirm(tab.review, pin)
    assert.deepEqual(await tab.requests[1]?.json(), { to: 'binh', amount: '120000', pin })
  })

  test(`a retry refused with ${reason} keeps the key of the unknown transfer`, async () => {
    const tab = scenario()
    await tab.session.confirm(tab.review, pin)
    assert.equal(tab.session.state.phase, 'unknown')
    const saved = tab.pending()
    assert.ok(saved)
    tab.replies.push(tab.refused(reason))
    await tab.session.retrySameTransfer()
    const state = tab.session.snapshot()
    assert.equal(state.phase, 'unknown')
    assert.ok('reason' in state && state.reason === reason, 'Missing reason of the refusal')
    assert.equal(tab.pending(), saved)
    assert.deepEqual(await tab.requests[1]?.json(), { to: 'binh', amount: '120000' })

    // Only this reply settles the transfer. The key never changed.
    tab.replies.push(tab.posted(0))
    await tab.session.retrySameTransfer(pin)
    assert.equal(tab.session.state.phase, 'posted')
    assert.deepEqual(await tab.requests[2]?.json(), { to: 'binh', amount: '120000', pin })
    assert.equal(new Set([0, 1, 2].map(tab.key)).size, 1)
  })
}

test('an ended session is still told apart from a refused PIN', async () => {
  const tab = scenario()
  tab.replies.push(tab.refused('forbidden'))
  await tab.session.confirm(tab.review, pin)
  assert.equal(tab.session.state.phase, 'reauth')
})
