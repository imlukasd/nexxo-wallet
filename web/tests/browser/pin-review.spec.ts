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
    } else await expect(dialog.getByLabel('New PIN', { exact: true })).toBeVisible()
    await expect(dialog).toContainText('may already have been recorded')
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
