// nexxo-fp: 05fd9df6
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { createTransferSession } from '../src/features/transfer/session.ts'

const actorId = randomUUID()
const review = { actorId, to: 'binh', amount: '120000' }

function fixture(mode: 'conflict' | 'cleanup' | 'currency' | 'unavailable') {
  const values = new Map<string, string>()
  const original = { ...review, key: '', currency: 'VND', outcome: 'posted', id: randomUUID() }
  let posts = 0
  let returnOtherId = false
  const storage = {
    getItem: (name: string) => values.get(name) ?? null,
    setItem(name: string, value: string) {
      if (mode === 'unavailable') throw new Error('Storage denied')
      values.set(name, value)
    },
    removeItem(name: string) {
      if (mode === 'cleanup') throw new Error('Removal denied')
      values.delete(name)
    },
  }
  function open() {
    return createTransferSession({
      actorId, origin: 'http://localhost:8082', storage,
      async send(request) {
        const reply = (status: number, data: unknown) => Response.json(data, {
          status, headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() },
        })
        if (request.method === 'GET') {
          if (returnOtherId) return reply(200, { ...original, id: randomUUID() })
          return reply(503, { error: 'unavailable' })
        }
        posts++
        original.key = request.headers.get('Idempotency-Key') ?? ''
        if (mode === 'conflict') return reply(409, { error: 'key_reused' })
        if (mode === 'currency') return reply(201, { ...original, currency: 'USD' })
        return reply(201, original)
      },
    })
  }
  return { open, posts: () => posts, changeId() { returnOtherId = true } }
}

for (const mode of ['conflict', 'cleanup', 'currency'] as const) {
  test(mode + ' prevents resubmission across reload even when lookup fails', async () => {
    const tab = fixture(mode)
    const first = tab.open()
    await first.confirm(review)
    assert.equal(first.state.phase, mode === 'cleanup' ? 'posted' : 'blocked')
    const next = tab.open()
    await next.checkReceipt()
    await next.retrySameTransfer()
    assert.equal(tab.posts(), 1)
  })
}

test('remember the confirmed decision ID on failed cleanup', async () => {
  const tab = fixture('cleanup')
  await tab.open().confirm(review)
  tab.changeId()
  const next = tab.open()
  await next.checkReceipt()
  assert.equal(next.state.phase, 'blocked')
})

test('refuse to submit when storage cannot persist a pending transfer', async () => {
  const tab = fixture('unavailable')
  const first = tab.open()
  await first.confirm(review)
  assert.equal(first.state.phase, 'blocked')
  assert.equal(tab.posts(), 0)
})
