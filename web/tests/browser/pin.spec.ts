// nexxo-fp: a8e44417
import { expect, test, type Page, type Request } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, pin } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const field = (page: Page, name = 'Transfer PIN') => page.getByLabel(name, { exact: true })
const send = (page: Page) => button(page, 'Send 120,000 VND').click()

// Collects what the page sent and fails if a PIN went anywhere but a request body.
async function open(page: Page) {
  const api = await mockApi(page)
  api.user = alice
  const sent: { key?: string; body: unknown }[] = []
  page.on('request', (request: Request) => {
    expect(request.url()).not.toContain(pin)
    if (request.method() === 'POST' && request.url().endsWith('/v1/transfers')) {
      sent.push({ key: request.headers()['idempotency-key'], body: request.postDataJSON() })
    }
  })
  await page.goto('/')
  return { api, sent }
}
const stored = (page: Page) => page.evaluate(() => JSON.stringify([{ ...sessionStorage }, { ...localStorage }]))
async function review(page: Page) {
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await expect(heading(page, 'Review transfer')).toBeVisible()
}

test('PIN-01: the first transfer sets a PIN without losing the draft', async ({ page }) => {
  const { api, sent } = await open(page)
  api.pin = null
  api.password = 'synthetic demo passphrase'
  await review(page)
  await button(page, 'Create PIN to continue').click()
  await expect(heading(page, 'Create your PIN')).toBeVisible()
  await expect(page.locator('.reviewSum')).toHaveCount(0)
  // A style of the film about assistants once made this text wider than its dialog.
  expect(await page.getByRole('dialog').evaluate(node => [...node.querySelectorAll('p')].filter(item =>
    item.getBoundingClientRect().right > node.getBoundingClientRect().right).length)).toBe(0)
  const save = async (password: string, first: string, second: string) => {
    await field(page, 'Password').fill(password)
    await field(page, 'New PIN').fill(first)
    await field(page, 'Repeat new PIN').fill(second)
    await button(page, 'Save and continue').click()
  }
  const alert = page.getByRole('dialog').getByRole('alert')
  await save(api.password, '123456', '123456')
  await expect(alert).toContainText('easy to guess')
  await save(api.password, pin, '482916')
  await expect(alert).toContainText('do not match')
  expect(api.pin).toBeNull()
  await save('not the passphrase', pin, pin)
  await expect(alert).toContainText('password is not correct')
  expect(api.pin).toBeNull()
  await save(api.password, pin, pin)
  await expect(heading(page, 'Review transfer')).toBeVisible()
  await expect(page.locator('.reviewSum > span')).toHaveText('120,000 VND')
  await expect(field(page)).toBeFocused()
  // Focus stays visible on one cell, before the first digit and after the last.
  const current = page.locator('.cell.next')
  const highlight = await page.evaluate(() => {
    const probe = document.body.appendChild(document.createElement('i'))
    probe.style.color = 'var(--highlight)'
    const color = getComputedStyle(probe).color
    probe.remove()
    return color
  })
  await expect(current).toHaveCSS('border-bottom-color', highlight)
  await page.keyboard.type(pin)
  await expect(page.locator('.cell.on')).toHaveCount(6)
  await expect(current).toHaveCSS('border-bottom-color', highlight)
  await expect(page.locator('.cell')).toHaveText(['', '', '', '', '', ''])
  await button(page, 'Show PIN').click()
  await expect(page.locator('.cell')).toHaveText([...pin])
  await button(page, 'Hide PIN').click()
  await expect(page.locator('.cell')).toHaveText(['', '', '', '', '', ''])
  await expect(field(page)).toHaveValue(pin)
  await field(page).fill('')
  await expect(page.locator('.cell.on')).toHaveCount(0)
  expect(api.posts).toBe(0)

  await enterPin(page)
  await send(page)
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(sent.map(item => item.body)).toEqual([{ to: 'binh', amount: '120000', pin }])
})

test('PIN-01: a missing or short PIN is caught before anything is sent', async ({ page }) => {
  const { sent } = await open(page)
  await review(page)
  for (const typed of ['', '48291']) {
    await enterPin(page, typed)
    await send(page)
    await expect(field(page)).toBeFocused()
    await expect(field(page)).toHaveAttribute('aria-invalid', 'true')
  }
  expect(sent).toHaveLength(0)
})

test('PIN-01: a wrong PIN keeps the draft and says how many tries are left', async ({ page }) => {
  const { api, sent } = await open(page)
  await review(page)
  await enterPin(page, '730164')
  await send(page)
  await expect(page.getByRole('dialog').getByRole('alert')).toContainText('4 tries left')
  await expect(heading(page, 'Review transfer')).toBeVisible()
  await expect(page.locator('.reviewSum > span')).toHaveText('120,000 VND')
  await expect(field(page)).toHaveValue('')
  await expect(field(page)).toBeFocused()
  // A refused first attempt is certain, so nothing waits for recovery.
  expect(await stored(page)).not.toContain('nexxo:pending')
  await enterPin(page)
  await send(page)
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(sent).toHaveLength(2)
  expect(api.wallet.balance).toBe('880000')
})

test('PIN-02: a locked PIN is explained and ends with a new one', async ({ page }) => {
  const { api, sent } = await open(page)
  await review(page)
  for (const left of ['4 tries left', '3 tries left', '2 tries left', '1 try left']) {
    await enterPin(page, '730164')
    await send(page)
    await expect(page.getByRole('dialog').getByRole('alert')).toContainText(left)
  }
  await enterPin(page, '730164')
  await send(page)
  await expect(page.getByRole('dialog').getByRole('alert')).toContainText('PIN is locked')
  await expect(field(page)).toHaveCount(0)
  await button(page, 'Choose a new PIN').click()
  await field(page, 'Password').fill('synthetic demo passphrase')
  await field(page, 'New PIN').fill('590273')
  await field(page, 'Repeat new PIN').fill('590273')
  await button(page, 'Save and continue').click()
  await enterPin(page, '590273')
  await send(page)
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(sent).toHaveLength(6)
  expect(api.wallet.balance).toBe('880000')
})

test('PIN-01: retrying an unknown transfer asks for the PIN only if the server needs it', async ({ page }) => {
  const { api, sent } = await open(page)
  // The first request never reaches the server, so nothing was decided.
  await page.route('**/v1/transfers', route => route.abort(), { times: 1 })
  await review(page)
  await enterPin(page)
  await send(page)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  const saved = await stored(page)
  expect(saved).toContain('nexxo:pending')
  expect(saved).not.toContain(pin)
  await button(page, 'Retry same transfer').click()
  await expect(field(page)).toBeVisible()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  expect(await stored(page)).toBe(saved)
  await enterPin(page)
  await button(page, 'Retry same transfer').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(sent.map(item => item.body)).toEqual([
    { to: 'binh', amount: '120000', pin }, { to: 'binh', amount: '120000' }, { to: 'binh', amount: '120000', pin },
  ])
  expect(new Set(sent.map(item => item.key)).size).toBe(1)
  expect(api.wallet.balance).toBe('880000')
})

test('PIN-01: a decided transfer is answered again without a PIN', async ({ page }) => {
  const { api, sent } = await open(page)
  api.loseReply = true
  await review(page)
  await enterPin(page)
  await send(page)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  api.loseReply = false
  api.wrongPins = 5
  await button(page, 'Retry same transfer').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(sent).toHaveLength(2)
  expect(sent[1]?.body).toEqual({ to: 'binh', amount: '120000' })
  expect(api.wallet.balance).toBe('880000')
})

test('PIN-01: an unknown PIN state never blocks a transfer', async ({ page }) => {
  const { sent } = await open(page)
  await page.route('**/v1/pin', route => route.fulfill({ status: 503, json: { error: 'unavailable' } }))
  await review(page)
  await enterPin(page)
  await send(page)
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(sent).toHaveLength(1)
})

test('PIN-02: the account panel replaces the PIN with the password', async ({ page }) => {
  const { api } = await open(page)
  api.password = 'synthetic demo passphrase'
  await openAccount(page, 'alice')
  await button(page, 'Transfer PIN').click()
  const dialog = page.getByRole('dialog', { name: 'Transfer PIN' })
  const save = async (password: string) => {
    await dialog.getByLabel('Password', { exact: true }).fill(password)
    await dialog.getByLabel('New PIN', { exact: true }).fill('590273')
    await dialog.getByLabel('Repeat new PIN', { exact: true }).fill('590273')
    await dialog.getByRole('button', { name: 'Save PIN' }).click()
  }
  await save('not the passphrase')
  await expect(dialog.getByRole('alert')).toContainText('password is not correct')
  expect(api.pin).toBe(pin)
  await save(api.password)
  await expect(dialog.getByRole('status')).toContainText('PIN saved')
  expect(api.pin).toBe('590273')
  await expect(dialog.getByLabel('New PIN', { exact: true })).toHaveValue('')
  await expect(dialog.getByLabel('Password', { exact: true })).toHaveValue('')
  expect(await stored(page)).not.toContain('590273')
})
