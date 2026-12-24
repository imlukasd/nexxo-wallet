// nexxo-fp: 42bc36b7
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, pin } from './fixture.ts'

// These cases come from the independent review.

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })

for (const state of ['pin_incorrect', 'pin_not_set'] as const) {
  test(`PIN-01: ${state} on a retry never claims that nothing was sent`, async ({ page }) => {
    const api = await mockApi(page)
    api.user = alice
    if (state === 'pin_not_set') api.pin = null
    await page.route('**/v1/pin', route => route.fulfill({ status: 503, json: { error: 'unavailable' } }), { times: 1 })
    // The first reply is lost. That request may still commit later.
    await page.route('**/v1/transfers', route => route.abort(), { times: 1 })
    await page.goto('/')
    await fillTransfer(page)
    await button(page, 'Review transfer').click()
    await enterPin(page)
    await button(page, 'Send 120,000 VND').click()
    await button(page, 'Retry same transfer').click()
    const dialog = page.getByRole('dialog')
    if (state === 'pin_incorrect') {
      await enterPin(page, '730164')
      await button(page, 'Retry same transfer').click()
      await expect(dialog.getByRole('alert')).toContainText('Wrong PIN')
    } else await expect(button(page, 'Create PIN to continue')).toBeVisible()
    await expect(dialog).toContainText('may already have been recorded')
    if (state === 'pin_not_set') {
      await button(page, 'Create PIN to continue').click()
      await expect(dialog.getByLabel('New PIN', { exact: true })).toBeVisible()
    }
    await expect(dialog).not.toContainText(/nothing (was|is) sent/i)
  })
}

for (const saved of [true, false]) {
  test(`PIN-02: returning to the tab while a PIN is ${saved ? 'saved' : 'refused'} brings the wallet back`, async ({ page }) => {
    const api = await mockApi(page)
    api.user = alice
    api.password = 'synthetic demo passphrase'
    let release = () => {}
    const held = new Promise<void>(resolve => { release = resolve })
    let arrived = () => {}
    const asked = new Promise<void>(resolve => { arrived = resolve })
    await page.route('**/v1/pin', async route => {
      if (route.request().method() === 'POST') {
        arrived()
        await held
      }
      await route.fallback()
    })
    await page.goto('/')
    await openAccount(page, 'alice')
    await button(page, 'Transfer PIN').click()
    const dialog = page.getByRole('dialog', { name: 'Transfer PIN' })
    await dialog.getByLabel('Password', { exact: true }).fill(saved ? api.password : 'not the passphrase')
    await dialog.getByLabel('New PIN', { exact: true }).fill('590273')
    await dialog.getByLabel('Repeat new PIN', { exact: true }).fill('590273')
    await dialog.getByRole('button', { name: 'Save PIN' }).click()
    await asked
    await page.evaluate(() => window.dispatchEvent(new Event('focus')))
    await expect(page.getByText('Checking your session')).toBeVisible()
    release()
    await expect(page.getByText('Checking your session')).toHaveCount(0)
    await expect(dialog).toContainText(saved ? 'PIN saved' : 'password is not correct')
    expect(api.pin).toBe(saved ? '590273' : pin)
  })
}

test('PIN-01: a busy server is not reported as too many attempts', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.route('**/v1/transfers', route => route.fulfill({
    status: 429, headers: { 'Retry-After': '1' }, json: { error: 'rate_limited' },
  }))
  await page.goto('/')
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(page.getByRole('dialog').getByRole('alert')).toContainText('server is busy')
})

test('PIN-01: leaving the PIN screen keeps the transfer and saves nothing', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.pin = null
  await page.goto('/')
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await button(page, 'Create PIN to continue').click()
  await page.getByLabel('New PIN', { exact: true }).fill(pin)
  await button(page, 'Back').click()
  await expect(page.locator('.reviewSum > span')).toHaveText('120,000 VND')
  await expect(button(page, 'Create PIN to continue')).toBeVisible()
  await expect(button(page, 'Send 120,000 VND')).toHaveCount(0)
  expect(api.pin).toBeNull()
  expect(api.posts).toBe(0)
})

test('PIN-01: a PIN chosen during a retry approves the same transfer', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.pin = null
  const keys: (string | undefined)[] = []
  page.on('request', request => {
    if (request.method() === 'POST' && request.url().endsWith('/v1/transfers')) keys.push(request.headers()['idempotency-key'])
  })
  await page.route('**/v1/pin', route => route.fulfill({ status: 503, json: { error: 'unavailable' } }), { times: 1 })
  await page.route('**/v1/transfers', route => route.abort(), { times: 1 })
  await page.goto('/')
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await button(page, 'Retry same transfer').click()
  await button(page, 'Create PIN to continue').click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).not.toContainText(/nothing (was|is) sent/i)
  await page.getByLabel('New PIN', { exact: true }).fill('590273')
  await page.getByLabel('Repeat new PIN', { exact: true }).fill('590273')
  await page.getByLabel('Password', { exact: true }).fill('synthetic demo passphrase')
  await button(page, 'Save and continue').click()
  await expect(dialog).toContainText('may already have been recorded')
  await expect(page.getByLabel('Transfer PIN', { exact: true })).toBeFocused()
  await enterPin(page, '590273')
  await button(page, 'Retry same transfer').click()
  await expect(page.getByRole('heading', { name: 'Transfer recorded', exact: true })).toBeVisible()
  expect(keys).toHaveLength(3)
  expect(new Set(keys).size).toBe(1)
  expect(api.wallet.balance).toBe('880000')
})
