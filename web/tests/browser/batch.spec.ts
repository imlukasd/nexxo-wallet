// nexxo-fp: 16182802
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, mockApi, openAccount, other, outgoing, pin } from './fixture.ts'

type Line = { to: string; amount: string }
type Api = Awaited<ReturnType<typeof mockApi>>
type Decision = { id: string; actorId: string; key: string; outcome: string; total: string; currency: string; lines: object[] }

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true })
const dialog = (page: Page) => page.getByRole('dialog')
const slots = (page: Page) => page.evaluate(id => ({
  draft: sessionStorage.getItem('nexxo:draft:' + id), pending: sessionStorage.getItem('nexxo:pending:' + id),
}), alice.id)
const dinner: Line[] = [{ to: 'binh', amount: '250000' }, { to: 'chi', amount: '120000' }]

// The batch side of the server. Tabs can share one, so a second payment would show.
function batchServer() {
  return {
    missing: new Set<string>(), lookups: 'answer' as 'answer' | 'fail', asked: [] as string[],
    posts: [] as { key: string; lines: Line[] }[], reads: 0, decisions: new Map<string, Decision>(),
    // Lose the request before the server saw it, or the reply after it decided.
    lose: '' as '' | 'request' | 'reply', inFlight: false,
    answer: (decision: Decision): object => decision,
  }
}

async function mockBatches(page: Page, api: Api, server = batchServer()) {
  const headers = () => ({ 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID(), Date: new Date().toUTCString() })
  await page.route('**/v1/recipient', route => {
    const handle = route.request().headers()['x-recipient'] ?? ''
    server.asked.push(handle)
    if (server.lookups === 'fail') return route.fulfill({ status: 429, json: { error: 'rate_limited' }, headers: { ...headers(), 'Retry-After': '30' } })
    return server.missing.has(handle) ? route.fulfill({ status: 404, json: { error: 'recipient_not_found' }, headers: headers() }) :
      route.fulfill({ status: 200, json: { handle, since: '2026-01', paidBefore: true }, headers: headers() })
  })
  await page.route(/\/v1\/batch(es|-receipt)$/, route => {
    const request = route.request()
    const sent = request.headers()
    const key = sent['idempotency-key'] ?? ''
    const reply = (status: number, json: object) => route.fulfill({ status, json, headers: headers() })
    if (!api.user) return reply(401, { error: 'unauthorized' })
    if (sent['x-actor-id'] !== api.user.id) return reply(403, { error: 'forbidden' })
    const known = server.decisions.get(key)
    if (request.method() === 'GET') {
      server.reads++
      return !known || server.inFlight || known.actorId !== api.user.id ? reply(404, { error: 'unresolved' }) : reply(200, server.answer(known))
    }
    const { lines, pin: given } = request.postDataJSON() as { lines: Line[]; pin?: string }
    server.posts.push({ key, lines })
    if (server.lose === 'request') return route.abort()
    if (known && JSON.stringify(known.lines.map(line => ({ to: Reflect.get(line, 'to'), amount: Reflect.get(line, 'amount') }))) !== JSON.stringify(lines)) {
      return reply(409, { error: 'key_reused' })
    }
    if (!known && given !== api.pin) {
      api.wrongPins++
      return reply(403, { error: given === undefined ? 'pin_required' : 'pin_incorrect' })
    }
    const decision = known ?? decide(api, server, key, lines)
    server.decisions.set(key, decision)
    if (server.lose === 'reply') return route.abort()
    return reply(decision.outcome === 'posted' ? 201 : 422, server.answer(decision))
  })
  return server
}

function decide(api: Api, server: ReturnType<typeof batchServer>, key: string, lines: Line[]): Decision {
  const total = lines.reduce((sum, line) => sum + BigInt(line.amount), 0n)
  const bad = lines.some(line => server.missing.has(line.to))
  const outcome = bad ? 'line_refused' : total > BigInt(api.wallet.balance) ? 'insufficient_funds' : 'posted'
  const base = { id: randomUUID(), actorId: api.user?.id ?? '', key, outcome, total: total.toString(), currency: 'VND' }
  if (outcome !== 'posted') {
    return { ...base, lines: lines.map(line => ({ ...line, problem: server.missing.has(line.to) ? 'recipient_not_found' : null })) }
  }
  const paid = lines.map(line => ({ id: randomUUID(), ...line }))
  api.wallet.balance = (BigInt(api.wallet.balance) - total).toString()
  for (const line of paid) api.wallet.items.unshift({ ...outgoing, id: line.id, amount: line.amount, counterparty: line.to, recordedAt: new Date().toISOString() })
  return { ...base, lines: paid }
}

async function open(page: Page) {
  const api = await mockApi(page)
  api.user = alice
  const server = await mockBatches(page, api)
  await page.goto('/')
  await expect(page.getByText('Opening credit')).toBeVisible()
  return { api, server }
}

async function compose(page: Page, lines = dinner) {
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  await expect(heading(page, 'Pay several people')).toBeVisible()
  await fill(page, lines)
}
async function fill(page: Page, lines: Line[]) {
  for (const [index, line] of lines.entries()) {
    if (index > 1) await button(page, 'Add person').click()
    await field(page, 'Recipient ' + (index + 1)).fill(line.to)
    await field(page, 'Amount ' + (index + 1)).fill(line.amount)
  }
}
async function expectLines(page: Page, lines: Line[]) {
  for (const [index, line] of lines.entries()) {
    await expect(field(page, 'Recipient ' + (index + 1))).toHaveValue(line.to)
    await expect(field(page, 'Amount ' + (index + 1))).toHaveValue(line.amount)
  }
  await expect(field(page, 'Recipient ' + (lines.length + 1))).toHaveCount(0)
}
async function pay(page: Page, label = 'Pay 2 people 370,000 VND', code = pin) {
  await button(page, 'Review list').click()
  await expect(heading(page, 'Review list')).toBeVisible()
  await enterPin(page, code)
  await button(page, label).click()
}

test('BATCH-03: every line, the total and the balance left are shown before one PIN pays the list', async ({ page }) => {
  const { server } = await open(page)
  await compose(page)
  await button(page, 'Review list').click()
  await expect(heading(page, 'Review list')).toBeVisible()
  const lines = dialog(page).getByRole('listitem')
  await expect(lines).toHaveCount(2)
  await expect(lines.nth(0)).toContainText(/binh.*250,000 VND/)
  await expect(lines.nth(1)).toContainText(/chi.*120,000 VND/)
  const fact = (name: string) => dialog(page).locator('dl > div').filter({ hasText: name }).locator('dd')
  await expect(fact('Total')).toHaveText('370,000 VND')
  await expect(fact('Estimated balance after')).toHaveText('630,000 VND')
  expect(server.posts).toHaveLength(0)

  await enterPin(page)
  await button(page, 'Pay 2 people 370,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  await expect(dialog(page).getByRole('listitem')).toHaveCount(2)
  await expect(dialog(page).getByRole('listitem').nth(0)).toContainText(/binh.*250,000 VND/)
  expect(server.posts).toHaveLength(1)
  expect(server.posts[0]?.lines).toEqual(dinner)
  expect(await slots(page)).toEqual({ draft: null, pending: null })

  await button(page, 'Done').click()
  await expect(field(page, 'Available balance')).toHaveText('630,000 VND')
  await page.reload()
  await expect(field(page, 'Available balance')).toHaveText('630,000 VND')
  await expect(button(page, 'Continue list')).toHaveCount(0)
  expect(server.posts).toHaveLength(1)
})

test('BATCH-03: names are checked while typing, once each, and an unknown one stops the list', async ({ page }) => {
  const { api, server } = await open(page)
  // A person in the loaded history exists, so asking again would waste the limit.
  api.wallet.items.unshift({ ...outgoing, counterparty: 'chi' })
  await page.reload()
  await expect(page.getByText('Opening credit')).toBeVisible()
  server.missing.add('nobody')
  await compose(page, [])
  await field(page, 'Recipient 1').pressSequentially('nobody', { delay: 60 })
  await expect(page.getByText('No wallet is named nobody. Check the spelling.')).toBeVisible()
  expect(server.asked).toEqual(['nobody'])
  await field(page, 'Amount 1').fill('250000')
  await field(page, 'Recipient 2').fill('chi')
  await field(page, 'Amount 2').fill('120000')
  await button(page, 'Review list').click()
  await expect(heading(page, 'Pay several people')).toBeVisible()
  await expect(field(page, 'Recipient 1')).toBeFocused()

  await field(page, 'Recipient 1').fill('binh')
  await expect(page.getByText(/No wallet is named/)).toHaveCount(0)
  await button(page, 'Review list').click()
  await expect(heading(page, 'Review list')).toBeVisible()
  await button(page, 'Edit list').click()
  await button(page, 'Review list').click()
  await enterPin(page)
  await button(page, 'Pay 2 people 370,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.asked).toEqual(['nobody', 'binh'])
})

test('BATCH-03: a name that cannot be checked warns and does not stop the list', async ({ page }) => {
  const { server } = await open(page)
  server.lookups = 'fail'
  await compose(page)
  await button(page, 'Review list').click()
  await expect(page.getByText(/Could not check binh/)).toBeVisible()
  await enterPin(page)
  await button(page, 'Pay 2 people 370,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
})

test('BATCH-03: mistakes are named at their line before anything is sent', async ({ page }) => {
  const { server } = await open(page)
  await compose(page)
  const stays = async (message: RegExp) => {
    await button(page, 'Review list').click()
    await expect(dialog(page).getByText(message).first()).toBeVisible()
    await expect(heading(page, 'Pay several people')).toBeVisible()
  }
  await field(page, 'Recipient 2').fill('binh')
  await stays(/binh is already in this list/)
  await field(page, 'Recipient 2').fill('alice')
  await stays(/This is your own wallet/)
  await field(page, 'Recipient 2').fill('chi')
  await field(page, 'Amount 2').fill('012')
  await stays(/Enter 10,000 to 1,000,000 VND/)
  await expect(field(page, 'Amount 2')).toBeFocused()
  await field(page, 'Amount 2').fill('750001')
  await stays(/at most 1,000,000 VND/)
  await button(page, 'Remove line 2').click()
  await stays(/at least 2 people/)
  expect(server.posts).toHaveLength(0)

  // An empty line is no mistake.
  await button(page, 'Add person').click()
  await field(page, 'Recipient 2').fill('chi')
  await field(page, 'Amount 2').fill('120000')
  await button(page, 'Add person').click()
  await pay(page)
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts[0]?.lines).toEqual(dinner)
})

test('BATCH-03: a refusal keeps every line and marks the bad one, and the corrected list has a new key', async ({ page }) => {
  const { server } = await open(page)
  const list = [...dinner, { to: 'gone', amount: '30000' }]
  await compose(page, list)
  await button(page, 'Review list').click()
  // The name was found while typing. The server decides later.
  server.missing.add('gone')
  await enterPin(page)
  await button(page, 'Pay 3 people 400,000 VND').click()
  await expect(heading(page, 'Nobody was paid')).toBeVisible()
  await expect(dialog(page).getByRole('listitem').filter({ hasText: 'gone' })).toContainText('not found')
  await expect(dialog(page).getByRole('listitem').filter({ hasText: 'binh' })).not.toContainText('not found')

  await page.reload()
  await button(page, 'Continue list').click()
  await expectLines(page, list)
  await expect(field(page, 'Recipient 3')).toHaveAttribute('aria-invalid', 'true')
  await expect(field(page, 'Recipient 1')).not.toHaveAttribute('aria-invalid', 'true')
  await field(page, 'Recipient 3').fill('dung')
  await expect(field(page, 'Recipient 3')).not.toHaveAttribute('aria-invalid', 'true')
  await pay(page, 'Pay 3 people 400,000 VND')
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(2)
  expect(server.posts[0]?.key === server.posts[1]?.key).toBe(false)
  expect(server.posts[1]?.lines).toEqual([...dinner, { to: 'dung', amount: '30000' }])
})

test('BATCH-03: too little money refuses the whole list and opens it for correction', async ({ page }) => {
  const { api, server } = await open(page)
  api.wallet.balance = '300000'
  await compose(page)
  await pay(page)
  await expect(heading(page, 'Nobody was paid')).toBeVisible()
  await expect(dialog(page).getByRole('alert')).toContainText('not enough money')
  await button(page, 'Correct the list').click()
  await expectLines(page, dinner)
  await field(page, 'Amount 1').fill('100000')
  await pay(page, 'Pay 2 people 220,000 VND')
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(new Set(server.posts.map(sent => sent.key)).size).toBe(2)
})

test('BATCH-03: a draft survives closing the dialog and a reload, half-typed lines included', async ({ page }) => {
  const { server } = await open(page)
  const list = [{ to: 'binh', amount: '250000' }, { to: 'ch', amount: '' }, { to: 'dung', amount: '30000' }]
  await compose(page, list)
  await button(page, 'Close').click()
  await expect(button(page, 'Continue list')).toBeVisible()
  await page.reload()
  await button(page, 'Continue list').click()
  await expectLines(page, list)
  await button(page, 'Remove line 2').click()
  await expectLines(page, [{ to: 'binh', amount: '250000' }, { to: 'dung', amount: '30000' }])
  await page.reload()
  await button(page, 'Continue list').click()
  await expectLines(page, [{ to: 'binh', amount: '250000' }, { to: 'dung', amount: '30000' }])
  await button(page, 'Clear list').click()
  await expectLines(page, [{ to: '', amount: '' }, { to: '', amount: '' }])
  await page.reload()
  await expect(page.getByText('Opening credit')).toBeVisible()
  await expect(button(page, 'Continue list')).toHaveCount(0)
  expect(server.posts).toHaveLength(0)
})

test('BATCH-03: a wrong PIN keeps the list and its key', async ({ page }) => {
  const { server } = await open(page)
  await compose(page)
  await pay(page, undefined, '000001')
  await expect(heading(page, 'Review list')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('Wrong PIN. Nothing was sent.')
  await enterPin(page)
  await button(page, 'Pay 2 people 370,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(2)
  expect(server.posts[0]?.key === server.posts[1]?.key).toBe(true)
})

test('BATCH-03: a lost reply locks the list through 404 and reload until the result is known', async ({ page }) => {
  const { server } = await open(page)
  server.lose = 'reply'
  server.inFlight = true
  await compose(page)
  await pay(page)
  const locked = async () => {
    await expect(heading(page, 'Outcome unknown')).toBeVisible()
    await expect(dialog(page).getByRole('listitem')).toHaveCount(2)
    await expect(dialog(page).getByRole('textbox')).toHaveCount(0)
    for (const name of ['Edit list', 'Correct the list', 'Continue list']) await expect(button(page, name)).toHaveCount(0)
    await expect(page.getByText(/Payments recorded|Nobody was paid|declined/)).toHaveCount(0)
    expect((await slots(page)).draft).toBeNull()
  }
  await locked()
  await button(page, 'Check again').click()
  await expect.poll(() => server.reads).toBe(1)
  await locked()
  await page.reload()
  await expect.poll(() => server.reads).toBe(2)
  await locked()
  // Looking at the wallet does not open another payment either.
  await button(page, 'Close').click()
  await expect(button(page, 'Send money')).toHaveCount(0)
  await button(page, 'View transfer').click()
  server.inFlight = false
  await button(page, 'Check again').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(1)
  expect(await slots(page)).toEqual({ draft: null, pending: null })
})

test('BATCH-03: a retry sends the same key and the same list for the first time', async ({ page }) => {
  const { server } = await open(page)
  server.lose = 'request'
  await compose(page)
  await pay(page)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  server.lose = ''
  await button(page, 'Retry same list').click()
  // Nothing was decided yet, so the server asks for the PIN.
  await enterPin(page)
  await button(page, 'Retry same list').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(3)
  expect(new Set(server.posts.map(sent => JSON.stringify(sent))).size).toBe(1)
  expect(server.decisions.size).toBe(1)
})

test('BATCH-03: a duplicated tab that confirms the same draft pays once', async ({ page, context }) => {
  const { api, server } = await open(page)
  await compose(page)
  const copied = await page.evaluate(() => ({ ...sessionStorage }))
  const second = await context.newPage()
  await second.addInitScript(values => {
    for (const [name, value] of Object.entries(values)) sessionStorage.setItem(name, String(value))
  }, copied)
  const api2 = await mockApi(second)
  api2.user = alice
  api2.wallet = api.wallet
  await mockBatches(second, api2, server)
  await second.goto('/')
  await button(second, 'Continue list').click()
  await expectLines(second, dinner)

  await pay(page)
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  await pay(second)
  await expect(heading(second, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(2)
  expect(server.decisions.size).toBe(1)
  expect(api.wallet.balance).toBe('630000')
})

test('BATCH-03: an answer about another list is shown neither as paid nor as failed', async ({ page }) => {
  const { server } = await open(page)
  server.answer = decision => ({ ...decision, lines: decision.lines.map((line, index) =>
    ({ ...line, amount: Reflect.get(decision.lines[1 - index] ?? {}, 'amount') })) })
  await compose(page)
  await pay(page)
  await expect(heading(page, 'Transfer needs attention')).toBeVisible()
  await expect(page.getByText(/Payments recorded|Nobody was paid/)).toHaveCount(0)
  await expect(button(page, 'Retry same list')).toHaveCount(0)
  await page.reload()
  await expect(heading(page, 'Transfer needs attention')).toBeVisible()
  await expect(button(page, 'Continue list')).toHaveCount(0)
  expect(server.posts).toHaveLength(1)
})

async function login(page: Page, handle: string) {
  await field(page, 'Handle').fill(handle)
  await field(page, 'Password').fill(randomUUID())
  await button(page, 'Sign in').click()
}

test('BATCH-03: an ended session hides the draft from the next user and keeps it for its owner', async ({ page }) => {
  const { api } = await open(page)
  await page.route('**/v1/login', route => {
    api.user = route.request().postDataJSON().handle === alice.handle ? alice : other
    return route.fulfill({ status: 200, json: { user: api.user } })
  })
  await compose(page)
  api.user = null
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(heading(page, 'Welcome back')).toBeVisible()
  await login(page, other.handle)
  await expect(button(page, 'Send money')).toBeVisible()
  await expect(button(page, 'Continue list')).toHaveCount(0)
  await expect(page.getByText(/binh|250,000/)).toHaveCount(0)
  await openAccount(page, other.handle)
  await button(page, 'Sign out').click()
  await expect(heading(page, 'Welcome back')).toBeVisible()

  await login(page, alice.handle)
  await button(page, 'Continue list').click()
  await expectLines(page, dinner)
})

test('BATCH-03: signing out removes the draft', async ({ page }) => {
  await open(page)
  await compose(page)
  expect((await slots(page)).draft).not.toBeNull()
  await button(page, 'Close').click()
  await openAccount(page, alice.handle)
  await button(page, 'Sign out').click()
  await expect(heading(page, 'Welcome back')).toBeVisible()
  expect((await slots(page)).draft).toBeNull()
})

test('BATCH-03: a damaged or foreign draft is ignored', async ({ page }) => {
  const { server } = await open(page)
  const line = { to: 'binh', amount: '1', problem: null }
  const draft = { version: 1, actor: alice.id, key: randomUUID(), lines: [line] }
  for (const value of ['{', JSON.stringify({ ...draft, actor: other.id }), JSON.stringify({ ...draft, key: 'x' }),
    JSON.stringify({ ...draft, lines: Array.from({ length: 21 }, () => line) }), JSON.stringify({ ...draft, lines: [{ to: 1, amount: '1', problem: null }] })]) {
    await page.evaluate(([id, saved]) => sessionStorage.setItem('nexxo:draft:' + id, saved ?? ''), [alice.id, value])
    await page.reload()
    await expect(page.getByText('Opening credit')).toBeVisible()
    await expect(button(page, 'Continue list')).toHaveCount(0)
  }
  await compose(page)
  await pay(page)
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.posts).toHaveLength(1)
})

test('BATCH-03: repeating a recent payment needs an explicit consent', async ({ page }) => {
  const { api, server } = await open(page)
  api.wallet.items.unshift({ ...outgoing, counterparty: 'chi', amount: '120000', recordedAt: new Date().toISOString() })
  await page.reload()
  await expect(page.getByText('Opening credit')).toBeVisible()
  await compose(page)
  await button(page, 'Review list').click()
  await expect(page.getByRole('checkbox')).toBeVisible()
  await expect(dialog(page).getByText(/chi.*last 10 minutes/)).toBeVisible()
  await enterPin(page)
  await button(page, 'Pay 2 people 370,000 VND').click()
  expect(server.posts).toHaveLength(0)
  await page.getByRole('checkbox').check()
  await button(page, 'Pay 2 people 370,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
})

test('BATCH-03: twenty people fit a 320px screen and the list works by keyboard', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  const { server } = await open(page)
  const fits = async () => {
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    expect(await dialog(page).evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true)
  }
  const long = Array.from({ length: 20 }, (_, index) => ({ to: 'a_very_long_name_' + (index + 10), amount: '50000' }))
  await compose(page, [])
  await field(page, 'Recipient 1').focus()
  for (const [index, line] of long.entries()) {
    if (index > 1) {
      await button(page, 'Add person').focus()
      await page.keyboard.press('Enter')
    }
    await expect(field(page, 'Recipient ' + (index + 1))).toBeFocused()
    await page.keyboard.type(line.to)
    await page.keyboard.press('Tab')
    await expect(field(page, 'Amount ' + (index + 1))).toBeFocused()
    await page.keyboard.type(line.amount)
    if (index === 0) await field(page, 'Recipient 2').focus()
  }
  await expect(button(page, 'Add person')).toBeDisabled()
  await fits()
  await button(page, 'Remove line 20').focus()
  await page.keyboard.press('Enter')
  await expect(field(page, 'Recipient 20')).toHaveCount(0)
  expect(await page.evaluate(() => document.activeElement !== document.body)).toBe(true)
  await button(page, 'Review list').focus()
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Review list')).toBeVisible()
  await fits()
  await enterPin(page)
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  await fits()
  expect(server.posts).toHaveLength(1)
  expect(server.posts[0]?.lines).toHaveLength(19)
})
