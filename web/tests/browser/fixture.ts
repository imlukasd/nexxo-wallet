// nexxo-fp: b9a5b89f
import { randomUUID } from 'node:crypto'
import { expect, type Page } from '@playwright/test'

const press = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: true }).click()

// Navigation shared by the suites. Each step still uses the visible controls.
export async function fillTransfer(page: Page, to = 'binh', amount = '120000') {
  await press(page, 'Send money')
  await page.getByLabel('Recipient handle').fill(to)
  await page.getByLabel('Recipient handle').press('Enter')
  await page.getByLabel('Amount in VND').fill(amount)
}

export const pin = '482915'
export const enterPin = (page: Page, value = pin) => page.getByLabel('Transfer PIN', { exact: true }).fill(value)

export async function openAccount(page: Page, handle: string) {
  await press(page, handle + ' Demo account')
  await expect(page.getByRole('heading', { name: 'Your account' })).toBeVisible()
}

export const openActivity = (page: Page) => page.getByRole('navigation').getByRole('button', { name: 'Activity' }).click()
export const row = (page: Page, handle: string, verb: 'Sent' | 'Received') =>
  page.locator('main').getByRole('button', { name: new RegExp(`^(\\w )?${handle} ?${verb}`) })

export const alice = { id: randomUUID(), handle: 'alice' }
export const other = { id: randomUUID(), handle: 'another_user' }
export const seed = {
  direction: 'seed', id: randomUUID(), counterparty: null,
  recordedAt: '2026-01-02T10:20:00Z', amount: '1000000',
}
export const outgoing = {
  direction: 'out', id: randomUUID(), counterparty: 'binh',
  recordedAt: '2026-01-03T11:28:00Z', amount: '120000',
}

// The offer to watch the film appears after 15 seconds and would cover a slow test. Only its own suite wants it.
export async function mockApi(page: Page, { intro = false } = {}) {
  if (!intro) await page.addInitScript(() => { localStorage.setItem('nexxo:intro', 'seen') })
  const model = {
    user: null as typeof alice | null,
    posts: 0, reads: 0, badRequests: 0,
    decision: null as null | { id: ReturnType<typeof randomUUID>; actorId: string; key: string; outcome: string; to: string; amount: string; currency: string },
    outcome: 'posted',
    // The transfer PIN of this user, or none yet. Five wrong tries in a row lock it.
    pin: pin as string | null, wrongPins: 0, password: null as string | null,
    // Seconds until the session ends, as GET /v1/me reports it. A wallet read extends it.
    seconds: null as number | null, extended: 0,
    recipient: null as null | 'missing' | 'unavailable' | { since: string; paidBefore: boolean },
    loseReply: false, inFlight: false, failRefresh: false, failLogout: false,
    wallet: { balance: '1000000', currency: 'VND', items: [seed] as (typeof seed | typeof outgoing)[], next: null as string | null },
  }
  await page.route('**/v1/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const headers = request.headers()
    const reply = (status: number, body?: object) => route.fulfill({
      status, json: body, headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID(), Date: new Date().toUTCString(),
        ...(url.pathname === '/v1/me' && model.seconds !== null ? { 'X-Session-Seconds': String(model.seconds) } : {}) },
    })
    if (request.method() === 'POST' && (headers['x-wallet-request'] !== '1' ||
        headers.origin !== 'http://localhost:8082' || !headers['content-type']?.startsWith('application/json'))) {
      model.badRequests++
      return reply(403, { error: 'forbidden' })
    }
    const endpoint = request.method() + ' ' + url.pathname
    if (endpoint === 'POST /v1/login' || endpoint === 'POST /v1/signup') {
      model.user = alice
      return reply(url.pathname.endsWith('signup') ? 201 : 200, { user: model.user })
    }
    if (endpoint === 'POST /v1/logout') {
      if (model.failLogout) return reply(503, { error: 'unavailable' })
      model.user = null
      return reply(204)
    }
    if (!model.user) return reply(401, { error: 'unauthorized' })
    if (endpoint === 'GET /v1/me') return reply(200, { user: model.user })
    if (headers['x-actor-id'] !== model.user.id) return reply(403, { error: 'forbidden' })
    if (endpoint === 'GET /v1/pin') {
      return reply(200, { state: model.pin === null ? 'none' : model.wrongPins < 5 ? 'active' : 'locked', triesLeft: 5 - model.wrongPins })
    }
    if (endpoint === 'POST /v1/pin') {
      const body = request.postDataJSON()
      if (model.password !== null && body.password !== model.password) return reply(422, { error: 'wrong_password' })
      model.pin = body.pin
      model.wrongPins = 0
      return reply(204)
    }
    if (request.method() === 'GET' && url.pathname === '/v1/recipient') {
      const handle = headers['x-recipient']
      if (model.recipient === 'missing') return reply(404, { error: 'recipient_not_found' })
      if (model.recipient === 'unavailable') return reply(429, { error: 'rate_limited' })
      return reply(200, { handle, since: '2026-01', paidBefore: true, ...model.recipient })
    }
    if (endpoint === 'GET /v1/wallet') {
      if (model.extended) model.seconds = model.extended
      if (model.failRefresh) return reply(503, { error: 'unavailable' })
      const before = url.searchParams.get('before')
      const index = model.wallet.items.findIndex(row => row.id === before)
      if (before !== null && index < 0) return reply(400, { error: 'invalid_request' })
      const items = model.wallet.items.slice(index + 1, index + 21)
      const next = model.wallet.items.length > index + 21 ? items.at(-1)?.id : null
      return reply(200, { ...model.wallet, items, next })
    }
    // The two reads below select over the whole history, as the server does.
    const at = (row: { recordedAt: string }) => Date.parse(row.recordedAt) / 1000
    if (endpoint === 'GET /v1/activity') {
      if (model.failRefresh) return reply(503, { error: 'unavailable' })
      const asked = url.searchParams
      const chosen = model.wallet.items.filter(row => at(row) >= Number(asked.get('from') ?? 0) && at(row) < Number(asked.get('to') ?? Infinity) &&
        (!asked.has('direction') || row.direction === asked.get('direction')))
      const index = chosen.findIndex(row => row.id === asked.get('before'))
      if (asked.has('before') && index < 0) return reply(400, { error: 'invalid_request' })
      const items = chosen.slice(index + 1, index + 21)
      return reply(200, { items, next: chosen.length > index + 21 ? items.at(-1)?.id : null })
    }
    if (endpoint === 'GET /v1/balances') {
      if (model.failRefresh) return reply(503, { error: 'unavailable' })
      const edges = (url.searchParams.get('edges') ?? '').split(',').map(Number)
      const sum = (from: number, to: number, direction: string) => model.wallet.items
        .filter(row => at(row) >= from && at(row) < to && row.direction === direction).reduce((total, row) => total + BigInt(row.amount), 0n)
      const net = (from: number, to: number) => sum(from, to, 'in') + sum(from, to, 'seed') - sum(from, to, 'out')
      const time = (edge: number) => new Date(edge * 1000).toISOString().replace('.000Z', 'Z')
      return reply(200, {
        currency: 'VND', opening: String(net(0, edges[0] ?? 0)),
        periods: edges.slice(1).map((to, index) => {
          const from = edges[index] ?? 0
          return { from: time(from), to: time(to), sent: String(sum(from, to, 'out')), received: String(sum(from, to, 'in')),
            openingCredit: String(sum(from, to, 'seed')), count: model.wallet.items.filter(row => at(row) >= from && at(row) < to).length, balance: String(net(0, to)) }
        }),
      })
    }
    // Nothing was prepared for this user. The suite about intents answers these itself.
    if (endpoint === 'GET /v1/intents') return reply(200, { items: [] })
    const key = headers['idempotency-key']
    if (!key || url.search) return reply(400, { error: 'invalid_request' })
    if (endpoint === 'GET /v1/receipt') {
      model.reads++
      if (model.inFlight || key !== model.decision?.key || model.user.id !== model.decision.actorId) {
        return reply(404, { error: 'unresolved' })
      }
      return reply(200, model.decision)
    }
    if (endpoint !== 'POST /v1/transfers') return route.abort()
    model.posts++
    const { to, amount, pin: given } = request.postDataJSON()
    if (model.decision && (key !== model.decision.key || to !== model.decision.to ||
        amount !== model.decision.amount || model.user.id !== model.decision.actorId)) {
      model.badRequests++
      return route.abort()
    }
    // The minimum comes after the lookup of the key and before the PIN, as on the server.
    if (!model.decision && Number(amount) < 10_000) return reply(400, { error: 'invalid_request' })
    if (!model.decision) {
      // A new transfer needs the PIN. A decided one was answered with or without it.
      const refusal = model.pin === null ? 'pin_not_set' : model.wrongPins > 4 ? 'pin_locked' :
        given === undefined ? 'pin_required' : given === model.pin ? '' : 'pin_incorrect'
      if (refusal === 'pin_incorrect') model.wrongPins++
      if (refusal) return reply(403, { error: refusal })
      model.wrongPins = 0
      model.decision = { key, id: randomUUID(), to, amount, actorId: model.user.id, currency: 'VND', outcome: model.outcome }
      if (model.outcome === 'posted') {
        model.wallet.balance = (BigInt(model.wallet.balance) - BigInt(amount)).toString()
        model.wallet.items.unshift({ ...outgoing, amount, counterparty: to, id: model.decision.id })
      }
    }
    if (model.loseReply) return route.abort()
    return reply(model.outcome === 'posted' ? 201 : 422, model.decision)
  })
  return model
}
