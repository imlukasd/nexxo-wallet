// nexxo-fp: b5e401bf
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, mockApi, other, outgoing, pin } from './fixture.ts'

type Line = { to: string; amount: string }
type Api = Awaited<ReturnType<typeof mockApi>>
type State = 'awaiting' | 'posted' | 'refused' | 'dismissed' | 'expired'
type Intent = {
  id: string; key: string; owner: string; state: State; preparedBy: string; lines: Line[]
  lastPaid: Record<string, string>; expiresAt: string; receipt: Record<string, unknown> | null
}

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true })
const dialog = (page: Page) => page.getByRole('dialog')
const waiting = (page: Page) => page.getByRole('region', { name: 'Waiting for you' })
const title = 'Review prepared transfer'
const link = (intent: Intent) => '/#intent=' + intent.id
const slots = (page: Page) => page.evaluate(id => ({
  draft: sessionStorage.getItem('nexxo:draft:' + id), pending: sessionStorage.getItem('nexxo:pending:' + id),
}), alice.id)
const clean = { draft: null, pending: null }

const longAgo = '2026-01-03T11:28:00Z'
const one: Line[] = [{ to: 'binh', amount: '50000' }]
const several: Line[] = [{ to: 'an_01', amount: '100000' }, { to: 'binh', amount: '50000' }]
const cases = [
  { kind: 'one person', lines: one, pay: 'Send 50,000 VND', done: 'Transfer recorded', left: '950,000 VND' },
  { kind: 'a list', lines: several, pay: 'Pay 2 people 150,000 VND', done: 'Payments recorded', left: '850,000 VND' },
]

function prepare(lines: Line[], change: Partial<Intent> = {}): Intent {
  return { id: randomUUID(), key: randomUUID(), owner: alice.id, state: 'awaiting', preparedBy: 'Claude', lines,
    lastPaid: Object.fromEntries(lines.map(line => [line.to, longAgo])),
    expiresAt: new Date(Date.now() + 1_800_000).toISOString(), receipt: null, ...change }
}

// The server side of intents. Tabs can share one, so a second payment would show.
function intentServer(intents: Intent[]) {
  return {
    intents, posts: [] as { path: string; key: string; body: Record<string, unknown> }[], dismissals: [] as string[], lists: 0, reads: 0,
    // Lose the request before the server saw it, or the reply after it decided.
    lose: '' as '' | 'request' | 'reply', loseDismissal: false, failList: false,
  }
}
type Server = ReturnType<typeof intentServer>

function shown(intent: Intent) {
  const { id, state, preparedBy, lines, receipt } = intent
  return {
    id, key: state === 'awaiting' ? intent.key : null, state, reason: state === 'refused' ? receipt?.outcome : null, preparedBy,
    total: lines.reduce((sum, line) => sum + Number(line.amount), 0).toString(), currency: 'VND',
    lines: lines.map(line => ({ ...line, lastPaidAt: intent.lastPaid[line.to] ?? null })),
    transactionIds: state !== 'posted' ? [] : lines.map(() => randomUUID()),
    createdAt: new Date(Date.parse(intent.expiresAt) - 1_800_000).toISOString(), expiresAt: intent.expiresAt,
  }
}

function decide(api: Api, intent: Intent) {
  const total = intent.lines.reduce((sum, line) => sum + BigInt(line.amount), 0n)
  const enough = total <= BigInt(api.wallet.balance)
  const base = { id: randomUUID(), actorId: intent.owner, key: intent.key, currency: 'VND', outcome: enough ? 'posted' : 'insufficient_funds' }
  const lines = intent.lines.map(line => enough ? { id: randomUUID(), ...line } : { ...line, problem: null })
  intent.state = enough ? 'posted' : 'refused'
  intent.receipt = intent.lines.length === 1 ? { ...base, ...intent.lines[0] } : { ...base, total: total.toString(), lines }
  if (!enough) return
  api.wallet.balance = (BigInt(api.wallet.balance) - total).toString()
  for (const line of intent.lines) {
    api.wallet.items.unshift({ ...outgoing, id: intent.lines.length === 1 ? base.id : randomUUID(), amount: line.amount,
      counterparty: line.to, recordedAt: new Date().toISOString() })
  }
}

// Requests under the key of an intent are answered here, all others by mockApi.
async function mockIntents(page: Page, api: Api, server: Server) {
  await page.route(/\/v1\/(intents|intent|intents\/dismiss|transfers|receipt|batches|batch-receipt)(\?.*)?$/, route => {
    const request = route.request()
    const url = new URL(request.url())
    const headers = request.headers()
    const reply = (status: number, json: object) => route.fulfill({ status, json,
      headers: { 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID(), Date: new Date().toUTCString() } })
    const user = api.user
    if (!user) return reply(401, { error: 'unauthorized' })
    if (headers['x-actor-id'] !== user.id) return reply(403, { error: 'forbidden' })
    const mine = server.intents.filter(intent => intent.owner === user.id)
    if (url.pathname === '/v1/intents') {
      server.lists++
      return server.failList ? reply(503, { error: 'unavailable' }) :
        reply(200, { items: mine.filter(intent => intent.state === 'awaiting').map(shown) })
    }
    if (url.pathname === '/v1/intent') {
      server.reads++
      const found = mine.find(intent => intent.id === url.searchParams.get('id'))
      return found ? reply(200, shown(found)) : reply(404, { error: 'intent_not_found' })
    }
    if (url.pathname === '/v1/intents/dismiss') {
      expect(headers['x-wallet-request']).toBe('1')
      const { id } = request.postDataJSON()
      server.dismissals.push(id)
      const found = mine.find(intent => intent.id === id)
      if (!found) return reply(404, { error: 'intent_not_found' })
      if (server.loseDismissal) return route.abort()
      if (found.state === 'awaiting') found.state = 'dismissed'
      return reply(200, { state: found.state })
    }
    const key = headers['idempotency-key'] ?? ''
    const intent = mine.find(item => item.key === key)
    if (request.method() === 'GET') return !intent ? route.fallback() : intent.receipt ? reply(200, intent.receipt) : reply(404, { error: 'unresolved' })
    const body = request.postDataJSON()
    server.posts.push({ path: url.pathname, key, body })
    if (!intent) return route.fallback()
    if (server.lose === 'request') return route.abort()
    const { pin: given, ...content } = body
    expect(url.pathname).toBe(intent.lines.length === 1 ? '/v1/transfers' : '/v1/batches')
    if (JSON.stringify(content) !== JSON.stringify(intent.lines.length === 1 ? intent.lines[0] : { lines: intent.lines })) return reply(409, { error: 'key_reused' })
    if (!intent.receipt) {
      const refusal = api.pin === null ? 'pin_not_set' : api.wrongPins > 4 ? 'pin_locked' : given === undefined ? 'pin_required' :
        given === api.pin ? '' : 'pin_incorrect'
      if (refusal === 'pin_incorrect') api.wrongPins++
      if (refusal) return reply(403, { error: refusal })
      if (intent.state !== 'awaiting') return reply(403, { error: 'intent_closed' })
      decide(api, intent)
    }
    if (server.lose === 'reply') return route.abort()
    return reply(intent.state === 'posted' ? 201 : 422, intent.receipt ?? {})
  })
}

async function open(page: Page, intents: Intent[], path = '/', user: typeof alice | null = alice) {
  const api = await mockApi(page)
  api.user = user
  const server = intentServer(intents)
  await mockIntents(page, api, server)
  await page.goto(path)
  return { api, server }
}
// Something the user was writing before opening an intent.
const own: Line[] = [{ to: 'mai', amount: '10000' }, { to: 'lan', amount: '20000' }]
async function writeList(page: Page) {
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  for (const [index, line] of own.entries()) {
    await field(page, 'Recipient ' + (index + 1)).fill(line.to)
    await field(page, 'Amount ' + (index + 1)).fill(line.amount)
  }
  await button(page, 'Close').click()
  await expect(button(page, 'Continue list')).toBeVisible()
  const { draft } = await slots(page)
  expect(draft).toContain('mai')
  return draft
}
async function expectReview(page: Page, lines: Line[]) {
  await expect(heading(page, title)).toBeVisible()
  const rows = dialog(page).getByRole('listitem')
  await expect(rows).toHaveCount(lines.length)
  for (const [index, line] of lines.entries()) await expect(rows.nth(index)).toContainText(line.to)
}
const review = (page: Page) => waiting(page).getByRole('button', { name: /^Review/ })

for (const { kind, lines, pay, done, left } of cases) {
  test(`PREP-05: ${kind}: a link survives signing in, shows who prepared what and pays it once`, async ({ page }) => {
    const intent = prepare(lines)
    const { server } = await open(page, [intent], link(intent), null)
    await expect(button(page, 'Sign in')).toBeVisible()
    await expect(page.locator('body')).not.toContainText('Claude')
    await field(page, 'Handle').fill('alice')
    await field(page, 'Password').fill('synthetic demo passphrase')
    await button(page, 'Sign in').click()

    await expectReview(page, lines)
    await expect(dialog(page)).toContainText('Prepared by Claude')
    await expect(dialog(page)).toContainText('50,000 VND')
    await expect(dialog(page).locator('dl > div').filter({ hasText: 'Estimated balance after' }).locator('dd')).toHaveText(left)
    expect(new URL(page.url()).hash, 'The link would open again with every reload').toBe('')
    expect(server.posts, 'Opening a link sent a request').toHaveLength(0)

    await enterPin(page)
    await button(page, pay).click()
    await expect(heading(page, done)).toBeVisible()
    expect(server.posts).toEqual([{ path: lines.length === 1 ? '/v1/transfers' : '/v1/batches', key: intent.key,
      body: lines.length === 1 ? { ...lines[0], pin } : { lines, pin } }])
    expect(await slots(page)).toEqual(clean)
    await button(page, 'Done').click()
    await expect(field(page, 'Available balance')).toHaveText(left)
    await expect(waiting(page)).toHaveCount(0)
  })

  test(`PREP-05: ${kind}: a wrong PIN returns to the same intent and never to a new transfer`, async ({ page }) => {
    const intent = prepare(lines)
    const { api, server } = await open(page, [intent])
    const draft = await writeList(page)
    await review(page).click()
    await expectReview(page, lines)
    await enterPin(page, '730164')
    await button(page, pay).click()

    await expect(dialog(page).getByRole('alert')).toContainText('Wrong PIN')
    await expectReview(page, lines)
    await enterPin(page)
    await button(page, pay).click()
    await expect(heading(page, done)).toBeVisible()
    expect(server.posts.map(({ key }) => key), 'Another key could pay the intent twice').toEqual([intent.key, intent.key])
    expect(api.wallet.items.filter(item => item.direction === 'out')).toHaveLength(lines.length)
    expect(await slots(page)).toEqual({ draft, pending: null })
    await button(page, 'Done').click()
    await button(page, 'Continue list').click()
    await expect(field(page, 'Recipient 1')).toHaveValue('mai')
    await expect(field(page, 'Amount 2')).toHaveValue('20000')
  })

  test(`PREP-05: ${kind}: an intent that ended after a lost request frees the tab without a PIN`, async ({ page }) => {
    const intent = prepare(lines)
    const { api, server } = await open(page, [intent])
    const draft = await writeList(page)
    await review(page).click()
    server.lose = 'request'
    await enterPin(page)
    await button(page, pay).click()
    await expect(heading(page, 'Outcome unknown')).toBeVisible()
    server.lose = ''
    intent.state = 'expired'
    api.wrongPins = 5
    await page.reload()

    await expect(heading(page, 'Nothing was paid')).toBeVisible()
    await expect(dialog(page)).toContainText('declined or its time is over')
    await expect(field(page, 'Transfer PIN')).toHaveCount(0)
    expect(server.posts).toHaveLength(1)
    expect(await slots(page)).toEqual({ draft, pending: null })
    await button(page, 'Done').click()
    await button(page, 'Send money').click()
    await expect(heading(page, 'Send money')).toBeVisible()
  })

  test(`PREP-05: ${kind}: too little money is final and offers no correction`, async ({ page }) => {
    const intent = prepare(lines)
    const { api, server } = await open(page, [intent])
    const draft = await writeList(page)
    api.wallet.balance = '10'
    await review(page).click()
    await enterPin(page)
    await button(page, pay).click()
    await expect(dialog(page)).toContainText('No money moved')
    await expect(button(page, 'Correct the list')).toHaveCount(0)
    expect(server.posts).toHaveLength(1)
    expect(await slots(page)).toEqual({ draft, pending: null })
    await button(page, 'Done').click()
    await expect(waiting(page)).toHaveCount(0)
  })
}

test('PREP-05: a lost reply is found by its receipt and the paid intent is not offered again', async ({ page }) => {
  const intent = prepare(several)
  const { server } = await open(page, [intent])
  await review(page).click()
  server.lose = 'reply'
  await enterPin(page)
  await button(page, 'Pay 2 people 150,000 VND').click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await page.reload()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  await button(page, 'Done').click()
  await expect(field(page, 'Available balance')).toHaveText('850,000 VND')
  await expect(waiting(page)).toHaveCount(0)
  expect(server.posts).toHaveLength(1)
})

test('PREP-05: two tabs pay one intent once and show the same result', async ({ page, context }) => {
  const intent = prepare(one)
  const { api, server } = await open(page, [intent], '/')
  const second = await context.newPage()
  const copy = await mockApi(second)
  copy.user = alice
  copy.wallet = api.wallet
  await mockIntents(second, api, server)
  await second.goto(link(intent))
  await expectReview(second, one)
  await page.bringToFront()
  await review(page).click()
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()

  // The second tab may already know, or it sends the same key and gets the same receipt.
  await second.bringToFront()
  const again = button(second, 'Send 50,000 VND')
  await expect(again.or(dialog(second).getByText('already paid')).first()).toBeVisible()
  if (await again.isVisible()) {
    await enterPin(second)
    await again.click()
    await expect(heading(second, 'Transfer recorded')).toBeVisible()
  }
  expect(new Set(server.posts.map(({ key }) => key))).toEqual(new Set([intent.key]))
  expect(api.wallet.balance).toBe('950000')
})

test('PREP-05: declining is final, says so only when it is known, and never hides a payment', async ({ page }) => {
  const [first, second, third] = [prepare(one), prepare(several), prepare([{ to: 'chi', amount: '7000' }])]
  const { server } = await open(page, [first, second, third])
  await expect(review(page)).toHaveCount(3)
  await review(page).nth(0).click()
  await button(page, 'Decline').click()
  await expect(dialog(page)).toContainText('You declined this transfer')
  await expect(field(page, 'Transfer PIN')).toHaveCount(0)
  expect(server.dismissals).toEqual([first.id])
  await button(page, 'Done').click()
  await expect(review(page)).toHaveCount(2)

  // Another tab was faster.
  await review(page).nth(0).click()
  await expectReview(page, several)
  second.state = 'posted'
  await button(page, 'Decline').click()
  await expect(dialog(page)).toContainText('already paid')
  await expect(dialog(page)).not.toContainText('You declined')
  await button(page, 'Done').click()

  await review(page).click()
  server.loseDismissal = true
  await button(page, 'Decline').click()
  await expect(dialog(page).getByRole('alert')).toContainText('could not confirm')
  await expect(dialog(page)).not.toContainText('You declined')
  expect(server.posts).toHaveLength(0)
})

test('PREP-05: a first payment and a recent one each need their own confirmation', async ({ page }) => {
  const recent = new Date(Date.now() - 240_000).toISOString()
  // The loaded history shows neither payment. Only the server knows about the recent one.
  const intent = prepare(several, { lastPaid: { binh: recent } })
  const { api, server } = await open(page, [intent])
  api.recipient = { since: '2026-11', paidBefore: false }
  await review(page).click()
  const first = dialog(page).getByRole('checkbox', { name: /first transfer to an_01/ })
  const again = dialog(page).getByRole('checkbox', { name: /paid binh in the last 10 minutes/ })
  await expect(first).not.toBeChecked()
  await expect(dialog(page)).toContainText('November 2026')
  await enterPin(page)
  await button(page, 'Pay 2 people 150,000 VND').click()
  await expect(first).toBeFocused()
  await first.check()
  await button(page, 'Pay 2 people 150,000 VND').click()
  await expect(again).toBeFocused()
  expect(server.posts).toHaveLength(0)
  await expect(field(page, 'Transfer PIN'), 'The typed PIN was lost').toHaveValue(pin)
  await again.check()
  await button(page, 'Pay 2 people 150,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(1)
})

test('PREP-05: a known recipient needs no extra confirmation', async ({ page }) => {
  await open(page, [prepare(several)])
  await review(page).click()
  await expectReview(page, several)
  await expect(dialog(page).getByRole('checkbox')).toHaveCount(0)
})

test('PREP-05: choosing a PIN returns to the same intent', async ({ page }) => {
  const intent = prepare(one)
  const { api, server } = await open(page, [intent])
  api.pin = null
  await review(page).click()
  await button(page, 'Create PIN to continue').click()
  await field(page, 'New PIN').fill(pin)
  await field(page, 'Repeat new PIN').fill(pin)
  await field(page, 'Password').fill('synthetic demo passphrase')
  await button(page, 'Save and continue').click()
  await expectReview(page, one)
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(server.posts.map(({ key }) => key)).toEqual([intent.key])
})

test("PREP-05: another user's intent, an unknown one and a damaged link show nothing", async ({ page }) => {
  const foreign = prepare([{ to: 'secret_name', amount: '77777' }], { owner: other.id, preparedBy: 'Their assistant' })
  const { server } = await open(page, [foreign])
  for (const path of [link(foreign), '/#intent=' + randomUUID(), '/#intent=x', '/#intent=']) {
    await page.goto('about:blank')
    await page.goto(path)
    await expect(field(page, 'Available balance')).toBeVisible()
    await expect(dialog(page), path).toContainText('This link does not open anything in your wallet')
    for (const secret of ['secret_name', '77,777', 'Their assistant']) await expect(page.locator('body')).not.toContainText(secret)
    await expect(field(page, 'Transfer PIN')).toHaveCount(0)
    expect(new URL(page.url()).hash).toBe('')
    await button(page, 'Done').click()
  }
  await expect(waiting(page)).toHaveCount(0)
  expect(server.posts).toHaveLength(0)
})

test('PREP-05: a closed intent says what happened and asks for no PIN', async ({ page }) => {
  for (const [state, text] of [['posted', 'already paid'], ['refused', 'not enough money'], ['dismissed', 'You declined this transfer'],
    ['expired', 'time is over']] as const) {
    const intent = prepare(one, { state, receipt: state === 'refused' ? { outcome: 'insufficient_funds' } : null })
    await page.unrouteAll()
    await page.goto('about:blank')
    const { server } = await open(page, [intent], link(intent))
    await expect(dialog(page), state).toContainText(text)
    await expect(field(page, 'Transfer PIN')).toHaveCount(0)
    await expect(button(page, 'Decline')).toHaveCount(0)
    if (state !== 'posted') await expect(dialog(page)).toContainText('Nothing was paid')
    expect(server.posts).toHaveLength(0)
  }
})

test('PREP-05: a link does not replace a payment whose result is unknown', async ({ page }) => {
  const [paid, next] = [prepare(one), prepare(several)]
  const { server } = await open(page, [paid, next])
  await review(page).nth(0).click()
  server.lose = 'request'
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  const { pending } = await slots(page)
  await page.evaluate(hash => { location.hash = hash }, '#intent=' + next.id)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await expect(heading(page, title)).toHaveCount(0)
  await button(page, 'Close').click()
  await expect(waiting(page)).toContainText('150,000 VND')
  await review(page).last().click()
  await expect(heading(page, 'Outcome unknown'), 'A second payment could start').toBeVisible()
  expect((await slots(page)).pending).toBe(pending)
  expect(server.posts).toHaveLength(1)
})

test('PREP-05: a link waits until the open dialog is closed', async ({ page }) => {
  const intent = prepare(several)
  await open(page, [intent])
  await button(page, 'Send money').click()
  await field(page, 'Recipient handle').fill('chi')
  await page.evaluate(hash => { location.hash = hash }, '#intent=' + intent.id)
  await expect(field(page, 'Recipient handle')).toHaveValue('chi')
  await expect(heading(page, title)).toHaveCount(0)
  await button(page, 'Close').click()
  await expectReview(page, several)
})

test('PREP-05: the list of waiting intents never keeps the session alive', async ({ page }) => {
  await page.clock.install()
  const { server } = await open(page, [prepare(one)])
  await expect(review(page)).toHaveCount(1)
  const before = server.lists
  await page.clock.runFor(600_000)
  expect(server.lists, 'Asking again counts as use and disables the automatic sign-out').toBe(before)
  await button(page, 'Refresh').click()
  await expect.poll(() => server.lists).toBe(before + 1)
})

test('PREP-05: a list that cannot be loaded is said and does not stop the wallet', async ({ page }) => {
  const { server } = await open(page, [prepare(one)])
  await expect(review(page)).toHaveCount(1)
  server.failList = true
  await button(page, 'Refresh').click()
  await expect(page.getByText('Could not check for transfers that wait for you.')).toBeVisible()
  await expect(field(page, 'Available balance')).toHaveText('1,000,000 VND')
  await button(page, 'Send money').click()
  await expect(heading(page, 'Send money')).toBeVisible()
})

test('PREP-05: twenty people fit a 320px screen and an intent is paid by keyboard', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  const lines = Array.from({ length: 20 }, (_, index) => ({ to: 'a_very_long_name_' + (index + 10), amount: '50000' }))
  const { server } = await open(page, [prepare(lines, { preparedBy: 'A name with exactly forty characters 123' })])
  const fits = async () => {
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    if (await dialog(page).count()) expect(await dialog(page).evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true)
  }
  await expect(review(page)).toHaveCount(1)
  await fits()
  await review(page).focus()
  await page.keyboard.press('Enter')
  await expectReview(page, lines)
  expect(await page.evaluate(() => document.activeElement?.closest('dialog') !== null), 'The focus stayed behind the dialog').toBe(true)
  await fits()
  await field(page, 'Transfer PIN').focus()
  await page.keyboard.type(pin)
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  await fits()
  expect(server.posts).toHaveLength(1)
})

test('PREP-05: an intent whose result is unknown is never described as unpaid', async ({ page }) => {
  const [paid, next] = [prepare(one), prepare(several)]
  const { server } = await open(page, [paid, next])
  await review(page).nth(0).click()
  server.lose = 'reply'
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await button(page, 'Close').click()
  await expect(review(page), 'The open payment is offered as if nothing had happened').toHaveCount(1)
  await expect(waiting(page)).toContainText('150,000 VND')
  await expect(waiting(page)).not.toContainText(/paid yet|no money has moved/i)
})

test('PREP-05: a payment waits until the latest payments of others are known', async ({ page }) => {
  const intent = prepare(one)
  const { server } = await open(page, [intent])
  await expect(review(page)).toHaveCount(1)
  // Paid in another window after this page had read the list.
  intent.lastPaid.binh = new Date(Date.now() - 5000).toISOString()
  let down = true
  await page.route(/\/v1\/intent\?/, route => down ? route.fulfill({ status: 503, json: { error: 'unavailable' } }) : route.fallback())
  await review(page).click()
  await expect(dialog(page).getByRole('alert')).toContainText('could not load')
  await expect(button(page, 'Send 50,000 VND')).toHaveCount(0)
  down = false
  await button(page, 'Try again').click()
  const again = dialog(page).getByRole('checkbox', { name: /paid binh in the last 10 minutes/ })
  await expect(again).not.toBeChecked()
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(again).toBeFocused()
  expect(server.posts).toHaveLength(0)
})

test('PREP-05: only a payment of the last ten minutes asks again', async ({ page }) => {
  const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString()
  await open(page, [prepare(several, { lastPaid: { an_01: ago(570), binh: ago(630) } })])
  await review(page).click()
  await expect(dialog(page).getByRole('checkbox', { name: /paid an_01 in the last 10 minutes/ })).toBeVisible()
  await expect(dialog(page).getByRole('checkbox')).toHaveCount(1)
})

test('PREP-05: a link survives a session that ended in an open tab', async ({ page }) => {
  const intent = prepare(one)
  const { api } = await open(page, [intent])
  await expect(review(page)).toHaveCount(1)
  api.user = null
  await page.evaluate(hash => { location.hash = hash }, '#intent=' + intent.id)
  await expect(button(page, 'Sign in')).toBeVisible()
  await field(page, 'Handle').fill('alice')
  await field(page, 'Password').fill('synthetic demo passphrase')
  await button(page, 'Sign in').click()
  await expectReview(page, one)
  expect(new URL(page.url()).hash).toBe('')
})

test('PREP-05: a link that waits for an unknown payment says so and survives a reload', async ({ page }) => {
  const [paid, next] = [prepare(one), prepare(several)]
  const { server } = await open(page, [paid, next])
  await review(page).nth(0).click()
  server.lose = 'reply'
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await page.evaluate(hash => { location.hash = hash }, '#intent=' + next.id)
  await button(page, 'Close').click()
  await expect(page.getByText('A prepared transfer from a link waits until then.')).toBeVisible()
  await page.reload()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await button(page, 'Done').click()
  await expectReview(page, several)
  await button(page, 'Close').click()
  await page.reload()
  await expect(field(page, 'Available balance')).toBeVisible()
  await expect(dialog(page), 'A link that was closed opened again').toHaveCount(0)
})

test('PREP-05: loading older activity does not lose the waiting list', async ({ page }) => {
  const { api } = await open(page, [prepare(one)])
  await expect(review(page)).toHaveCount(1)
  api.wallet.items = Array.from({ length: 25 }, () => ({ ...outgoing, id: randomUUID() }))
  let release = () => {}
  const held = new Promise<void>(resolve => { release = resolve })
  await page.route('**/v1/intents', async route => {
    await held
    await route.fulfill({ status: 503, json: { error: 'unavailable' } })
  })
  await button(page, 'Refresh').click()
  await page.getByRole('navigation').getByRole('button', { name: 'Balance replay' }).click()
  const older = page.waitForResponse(/before=/)
  await button(page, 'Load older').click()
  await older
  release()
  await expect(page.getByText('Could not check for transfers that wait for you.')).toBeVisible()
})

test('PREP-05: too little money is said before the PIN, because a refusal is final', async ({ page }) => {
  const intent = prepare(one)
  const { api } = await open(page, [intent])
  api.wallet.balance = '10'
  await button(page, 'Refresh').click()
  await expect(field(page, 'Available balance')).toHaveText('10 VND')
  await review(page).click()
  await expect(dialog(page)).toContainText('There may not be enough money. If the wallet refuses, this transfer ends')
  await button(page, 'Close').click()
  await button(page, 'Hide balance').click()
  await review(page).click()
  await expect(dialog(page), 'A hidden balance was given away').not.toContainText('There may not be enough money')
  await expect(dialog(page)).toContainText('If the wallet refuses, this transfer ends')
})

for (const blocked of [false, true]) test(`PREP-05: a list that this tab cannot store survives a prepared payment${blocked ? ' that was blocked first' : ''}`, async ({ page }) => {
  await page.addInitScript(() => {
    const save = Storage.prototype.setItem
    Storage.prototype.setItem = function (key, value) {
      if (key.startsWith('nexxo:draft:')) throw new Error('full')
      save.call(this, key, value)
    }
  })
  const intent = prepare(one)
  const { api } = await open(page, [intent])
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  await field(page, 'Recipient 1').fill('mai')
  await field(page, 'Amount 1').fill('10000')
  await button(page, 'Close').click()
  if (blocked) await page.route('**/v1/transfers', route => route.fulfill({ status: 409, json: { error: 'key_reused' } }))
  await review(page).click()
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  if (blocked) {
    await expect(heading(page, 'Transfer needs attention')).toBeVisible()
    decide(api, intent)
    await button(page, 'Check again').click()
  }
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await button(page, 'Done').click()
  await button(page, 'Continue list').click()
  await expect(field(page, 'Recipient 1')).toHaveValue('mai')
})

test('PREP-05: closing declines nothing, and a limit on declining is not a decline', async ({ page }) => {
  const { server } = await open(page, [prepare(one)])
  await review(page).click()
  await expectReview(page, one)
  await page.keyboard.press('Escape')
  await expect(dialog(page)).toHaveCount(0)
  await review(page).click()
  await expectReview(page, one)
  await button(page, 'Close').click()
  expect(server.dismissals).toHaveLength(0)
  await page.route('**/v1/intents/dismiss', route => route.fulfill({ status: 429, headers: { 'Retry-After': '30' }, json: { error: 'rate_limited' } }))
  await review(page).click()
  await button(page, 'Decline').click()
  await expect(dialog(page).getByRole('alert')).toContainText(/30 seconds/)
  await expect(dialog(page)).not.toContainText('You declined')
  await expect(field(page, 'Transfer PIN')).toBeVisible()
})

test('PREP-05: an open review asks the server nothing by itself', async ({ page }) => {
  await page.clock.install()
  const { server } = await open(page, [prepare(one)])
  await review(page).click()
  await expectReview(page, one)
  await expect(field(page, 'Transfer PIN')).toBeVisible()
  const seen: string[] = []
  page.on('request', request => { seen.push(new URL(request.url()).pathname) })
  const { reads, lists } = server
  await page.clock.runFor(600_000)
  expect([server.reads, server.lists]).toEqual([reads, lists])
  expect(seen.filter(path => path !== '/v1/me')).toEqual([])
})

test('PREP-05: paying waits while the transfer is read again after a return to the tab', async ({ page }) => {
  const intent = prepare(one)
  const { server } = await open(page, [intent])
  await review(page).click()
  await expectReview(page, one)
  await expect(field(page, 'Transfer PIN')).toBeVisible()
  let release = () => {}
  const held = new Promise<void>(resolve => { release = resolve })
  await page.route(/\/v1\/intent\?/, async route => {
    await held
    await route.fallback()
  })
  intent.lastPaid.binh = new Date(Date.now() - 5000).toISOString()
  await page.evaluate(() => { window.dispatchEvent(new Event('focus')) })
  await expect(dialog(page).getByText('Checking the latest payments…')).toBeVisible()
  await enterPin(page)
  await page.keyboard.press('Enter')
  await expect(button(page, 'Send 50,000 VND')).toHaveAttribute('aria-disabled', 'true')
  release()
  await expect(dialog(page).getByRole('checkbox', { name: /paid binh in the last 10 minutes/ })).toBeVisible()
  await expect(button(page, 'Send 50,000 VND')).toHaveAttribute('aria-disabled', 'false')
  expect(server.posts).toHaveLength(0)
})
