// nexxo-fp: b5105b62
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, mockApi, other, outgoing, pin } from './fixture.ts'

// Found by the independent review of WEB-004.
type Line = { to: string; amount: string }
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true })
const dialog = (page: Page) => page.getByRole('dialog')
const dinner: Line[] = [{ to: 'binh', amount: '250000' }, { to: 'chi', amount: '120000' }]
const payDinner = 'Pay 2 people 370,000 VND'

async function open(page: Page, items: { id: string }[] = []) {
  const api = await mockApi(page)
  api.user = alice
  const server = {
    keys: [] as string[], asked: [] as string[], paidBefore: false, lose: false, reuse: false,
    problems: {} as Record<string, string>, lookup: {} as Record<string, number>,
  }
  if (items.length) await page.route('**/v1/wallet', route => route.fulfill({ json: { balance: '1000000', currency: 'VND', items, next: items.at(-1)?.id } }))
  await page.route('**/v1/recipient', route => {
    const handle = route.request().headers()['x-recipient'] ?? ''
    server.asked.push(handle)
    const status = server.lookup[handle] ?? 200
    return route.fulfill({ status, json: status === 200 ? { handle, since: '2026-01', paidBefore: server.paidBefore } :
      { error: status === 404 ? 'recipient_not_found' : 'rate_limited' } })
  })
  await page.route('**/v1/batch-receipt', route => route.fulfill({ status: 404, json: { error: 'unresolved' } }))
  await page.route('**/v1/batches', route => {
    const request = route.request()
    const { lines, pin: given } = request.postDataJSON() as { lines: Line[]; pin?: string }
    const key = request.headers()['idempotency-key'] ?? ''
    server.keys.push(key)
    if (server.lose) return route.abort()
    if (server.reuse) return route.fulfill({ status: 409, json: { error: 'key_reused' } })
    const refusal = api.pin === null ? 'pin_not_set' : api.wrongPins > 4 ? 'pin_locked' : given === api.pin ? '' : 'pin_incorrect'
    if (refusal) return route.fulfill({ status: 403, json: { error: refusal } })
    const bad = lines.some(line => server.problems[line.to])
    return route.fulfill({ status: bad ? 422 : 201, json: {
      id: randomUUID(), actorId: alice.id, key, currency: 'VND', outcome: bad ? 'line_refused' : 'posted',
      total: lines.reduce((sum, line) => sum + Number(line.amount), 0).toString(),
      lines: lines.map(line => bad ? { ...line, problem: server.problems[line.to] ?? null } : { id: randomUUID(), ...line }),
    } })
  })
  await page.goto('/')
  await expect(button(page, 'Send money')).toBeVisible()
  await expect(page.getByText(items.length ? 'Received' : 'Opening credit').first()).toBeVisible()
  return { api, server }
}

async function review(page: Page, lines = dinner) {
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  for (const [index, line] of lines.entries()) {
    if (index > 1) await button(page, 'Add person').click()
    await field(page, 'Recipient ' + (index + 1)).fill(line.to)
    await field(page, 'Amount ' + (index + 1)).fill(line.amount)
  }
  await button(page, 'Review list').click()
}

test('BATCH-03: only the server can say that a payment is the first one', async ({ page }) => {
  // Binh paid Alice lately. Whether Alice ever paid Binh is in older entries that are not loaded.
  const income = Array.from({ length: 20 }, () => ({ ...outgoing, id: randomUUID(), direction: 'in' }))
  const { server } = await open(page, income)
  server.paidBefore = true
  await review(page)
  await expect(button(page, payDinner)).toBeEnabled()
  await expect(dialog(page).getByText(/first transfer/)).toHaveCount(0)
  expect(server.asked).toContain('binh')

  await button(page, 'Close').click()
  server.paidBefore = false
  await page.reload()
  await button(page, 'Continue list').click()
  await button(page, 'Review list').click()
  await expect(dialog(page)).toContainText('first transfer to binh (wallet opened January 2026), chi (wallet opened January 2026)')
})

test('BATCH-03: a list that cannot be sent stays on screen', async ({ page }) => {
  const { server } = await open(page)
  server.reuse = true
  await review(page)
  await enterPin(page)
  await button(page, payDinner).click()
  await expect(heading(page, 'Transfer needs attention')).toBeVisible()
  await expect(dialog(page).getByRole('listitem')).toHaveText([/binh.*250,000 VND/, /chi.*120,000 VND/])
  await page.reload()
  await expect(dialog(page).getByRole('listitem')).toHaveText([/binh.*250,000 VND/, /chi.*120,000 VND/])
})

test('BATCH-03: a list that the tab cannot store is not sent and stays on screen', async ({ page }) => {
  const { server } = await open(page)
  await page.evaluate(() => { Storage.prototype.setItem = () => { throw new Error('Quota exceeded') } })
  await review(page)
  await enterPin(page)
  await button(page, payDinner).click()
  await expect(heading(page, 'Transfer needs attention')).toBeVisible()
  await expect(dialog(page).getByRole('alert')).toContainText(/nothing was sent.*Copy the list first/)
  await expect(dialog(page).getByRole('listitem')).toHaveText([/binh/, /chi/])
  expect(server.keys).toHaveLength(0)
})

for (const reason of ['wrong', 'locked']) test(`PIN-01: a ${reason} PIN of a list is not reported on a single transfer`, async ({ page }) => {
  const { api } = await open(page)
  await review(page)
  await enterPin(page, '000001')
  if (reason === 'locked') api.wrongPins = 5
  await button(page, payDinner).click()
  await expect(dialog(page).getByText(reason === 'wrong' ? /Wrong PIN/ : /locked/i).first()).toBeVisible()
  api.wrongPins = 0
  await button(page, 'Edit list').click()
  await button(page, 'Back').click()
  await field(page, 'Recipient handle').fill('binh')
  await field(page, 'Recipient handle').press('Enter')
  await field(page, 'Amount in VND').fill('10000')
  await button(page, 'Review transfer').click()
  await expect(button(page, 'Send 10,000 VND')).toBeVisible()
  await expect(page.getByText(/Wrong PIN|locked/i)).toHaveCount(0)
})

test('PIN-01: choosing a PIN returns to the same list and its key', async ({ page }) => {
  const { api, server } = await open(page)
  await review(page)
  await enterPin(page)
  api.pin = null
  await button(page, payDinner).click()
  await button(page, 'Create PIN to continue').click()
  await field(page, 'New PIN').fill(pin)
  await field(page, 'Repeat new PIN').fill(pin)
  await field(page, 'Password').fill(randomUUID())
  await button(page, 'Save and continue').click()
  await expect(heading(page, 'Review list')).toBeVisible()
  await expect(dialog(page).getByRole('listitem')).toHaveText([/binh/, /chi/])
  await enterPin(page)
  await button(page, payDinner).click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(server.keys).toHaveLength(2)
  expect(new Set(server.keys).size).toBe(1)
})

test('BATCH-03: marks follow their lines, and a failed check of a refused name only warns', async ({ page }) => {
  const { server } = await open(page)
  server.problems = { chi: 'recipient_not_found', gone: 'recipient_not_found' }
  await review(page, [...dinner, { to: 'dung', amount: '10000' }, { to: 'gone', amount: '20000' }])
  await enterPin(page)
  await button(page, 'Pay 4 people 400,000 VND').click()
  await expect(dialog(page).getByText('Handle not found')).toHaveCount(2)
  await expect(page.getByRole('button', { name: /^Copy list ID/ })).toBeVisible()
  server.lookup = { chi: 429, gone: 404 }
  await button(page, 'Correct the list').click()
  await button(page, 'Remove line 1').click()
  await expect(field(page, 'Recipient 1')).toHaveAttribute('aria-invalid', 'true')
  await expect(field(page, 'Recipient 2')).not.toHaveAttribute('aria-invalid', 'true')
  await expect(field(page, 'Recipient 3')).toHaveAttribute('aria-invalid', 'true')
  await button(page, 'Remove line 3').click()
  server.problems = {}
  await expect.poll(() => server.asked.filter(name => name === 'chi').length).toBe(2)
  // The warning must not hide another mistake in the same line.
  for (const amount of ['250.000', '', '012']) {
    await field(page, 'Amount 1').fill(amount)
    await button(page, 'Review list').click()
    await expect(field(page, 'Amount 1')).toBeFocused()
    await expect(field(page, 'Amount 1')).toHaveAttribute('aria-invalid', 'true')
  }
  await field(page, 'Amount 1').fill('120000')
  await button(page, 'Review list').click()
  await expect(dialog(page).getByText(/Could not check chi/)).toBeVisible()
  await enterPin(page)
  await button(page, 'Pay 2 people 130,000 VND').click()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  expect(new Set(server.keys).size).toBe(2)
})

test('BATCH-03: an unknown list stays with its owner when the user changes', async ({ page }) => {
  const { api, server } = await open(page)
  await page.route('**/v1/login', route => {
    api.user = route.request().postDataJSON().handle === alice.handle ? alice : other
    return route.fulfill({ status: 200, json: { user: api.user } })
  })
  const login = async (handle: string) => {
    await expect(heading(page, 'Welcome back')).toBeVisible()
    await field(page, 'Handle').fill(handle)
    await field(page, 'Password').fill(randomUUID())
    await button(page, 'Sign in').click()
  }
  server.lose = true
  await review(page)
  await enterPin(page)
  await button(page, payDinner).click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  const lookups: string[] = []
  page.on('request', request => { if (request.url().endsWith('/v1/batch-receipt')) lookups.push(request.headers()['x-actor-id'] ?? '') })
  api.user = null
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await login(other.handle)
  await expect(button(page, 'Send money')).toBeVisible()
  await button(page, 'Send money').click()
  await expect(heading(page, 'Send money')).toBeVisible()
  await expect(page.getByText(/binh|250,000|Outcome unknown/)).toHaveCount(0)
  expect(lookups).toHaveLength(0)
  api.user = null
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await login(alice.handle)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await expect(dialog(page).getByRole('listitem')).toHaveText([/binh/, /chi/])
  expect(new Set(lookups)).toEqual(new Set([alice.id]))
  expect(server.keys).toHaveLength(1)
})
