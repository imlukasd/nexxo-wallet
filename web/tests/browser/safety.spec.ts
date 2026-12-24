// nexxo-fp: 7252481f
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, other, outgoing, row } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const balance = (page: Page) => page.getByLabel('Available balance', { exact: true })
const responseHeaders = () => ({ 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() })

async function openReview(page: Page) {
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
}

test('a login response delayed across focus restoration cannot reveal the old account', async ({ page }) => {
  const api = await mockApi(page)
  const held = Promise.withResolvers<void>()
  const submitted = Promise.withResolvers<void>()
  await page.route('**/v1/login', async route => {
    submitted.resolve()
    await held.promise
    await route.fulfill({ status: 200, json: { user: alice }, headers: responseHeaders() })
  })
  await page.goto('/')
  await page.getByLabel('Handle', { exact: true }).fill(alice.handle)
  await page.getByLabel('Password', { exact: true }).fill(randomUUID())
  await button(page, 'Sign in').click()
  await submitted.promise
  api.user = other
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  held.resolve()
  await expect(page.getByText(other.handle, { exact: true })).toBeVisible()
  await expect(balance(page)).toHaveText('1,000,000 VND')
})

test('failed logout rechecks identity and does not claim revocation', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.failLogout = true
  await page.goto('/')
  await openAccount(page, 'alice')
  await button(page, 'Sign out').click()
  await expect(page.getByRole('alert')).toContainText('Sign-out was not confirmed')
  await expect(button(page, 'alice Demo account')).toBeVisible()
})

test('persistent wallet denial does not loop on a valid identity', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  let attempts = 0
  await page.route('**/v1/wallet', route => {
    attempts++
    return route.fulfill({ status: 403, json: { error: 'forbidden' }, headers: responseHeaders() })
  })
  await page.goto('/')
  await expect.poll(() => attempts).toBe(2)
  await expect(button(page, 'Refresh')).toBeEnabled()
  await expect(page.getByRole('alert')).toContainText('Wallet access')
  expect(attempts).toBe(2)
})

test('session expiry and same-user login recover a lost transfer without a second POST', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  await page.goto('/')
  await openReview(page)
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(button(page, 'Check again')).toBeVisible()
  api.user = null
  await button(page, 'Check again').click()
  await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible()
  await expect(page.getByText(/binh/)).toHaveCount(0)
  await page.getByLabel('Handle', { exact: true }).fill('alice')
  await page.getByLabel('Password', { exact: true }).fill(randomUUID())
  await button(page, 'Sign in').click()
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  expect(api.posts).toBe(1)
})

test('older wallet read cannot replace a newer response after focus', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  const finished = Promise.withResolvers<void>()
  await page.route('**/v1/wallet', async route => {
    started.resolve()
    await release.promise
    await route.fulfill({ status: 200, json: api.wallet, headers: responseHeaders() })
    finished.resolve()
  }, { times: 1 })
  await page.goto('/')
  await started.promise
  const original = api.wallet
  api.wallet = { ...original, balance: '880000', items: [outgoing, ...original.items] }
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(balance(page)).toHaveText('880,000 VND')
  api.wallet = original
  release.resolve()
  await finished.promise
  await expect(row(page, 'binh', 'Sent')).toHaveCount(1)
  await expect(balance(page)).toHaveText('880,000 VND')
})

test('multiline paste cannot silently change the amount', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await button(page, 'Send money').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.keyboard.press('Enter')
  const amount = page.getByLabel('Amount in VND')
  await amount.fill('123')
  const prevented = await amount.evaluate(input => {
    const clipboardData = new DataTransfer()
    clipboardData.setData('text/plain', '12\n000')
    return !input.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }))
  })
  expect(prevented).toBe(true)
  await expect(amount).toHaveValue('')
  await expect(amount).toHaveAttribute('aria-invalid', 'true')
  await button(page, 'Review transfer').click()
  await expect(amount).toBeFocused()
  expect(api.posts).toBe(0)
})

test('a blocked storage read prevents even the first submission', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.addInitScript(() => {
    Object.defineProperty(window, 'sessionStorage', { get() { throw new Error('Unavailable') } })
  })
  await page.goto('/')
  await expect(page.getByRole('alert')).toContainText('storage')
  await button(page, 'Back to wallet').click()
  await expect(button(page, 'Send money')).toHaveCount(0)
  expect(api.posts).toBe(0)
})

for (const width of [320, 390, 768, 1440]) {
  test(`layout, long amounts, visible focus and reduced motion at ${width}px`, async ({ page }) => {
    const api = await mockApi(page)
    api.user = { ...alice, handle: 'abcdefghijklmnopqrst' }
    api.wallet.balance = '900719925474099312345678'
    api.wallet.items = []
    await page.setViewportSize({ width, height: 800 })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/')
    await expect(balance(page)).toHaveText('900,719,925,474,099,312,345,678 VND')
    await expect(page.getByText('No activity to show.')).toBeVisible()
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)
    expect(await fits()).toBe(true)
    await expect(page.getByRole('heading', { name: 'Available balance' })).toBeFocused()
    // The switch that hides the balance sits between its heading and Send.
    await page.keyboard.press('Tab')
    await expect(button(page, 'Hide balance')).toBeFocused()
    await page.keyboard.press('Tab')
    const send = button(page, 'Send money')
    await expect(send).toBeFocused()
    expect(await send.evaluate(element => getComputedStyle(element).outlineStyle)).toBe('solid')
    await page.keyboard.press('Enter')
    // A phone starts at the heading, so its keyboard does not cover the step.
    const start = width <= 930 ? page.getByRole('heading', { name: 'Send money' }) : page.getByLabel('Recipient handle')
    await expect(start).toBeFocused()
    await expect(page.locator('.transfer')).toHaveCSS('animation-name', 'none')
    await page.getByLabel('Recipient handle').fill('another_long_handle1')
    await page.getByLabel('Recipient handle').press('Enter')
    await page.getByLabel('Amount in VND').fill('1000000')
    await page.keyboard.press('Enter')
    await expect(button(page, 'Send 1,000,000 VND')).toBeVisible()
    expect(await fits()).toBe(true)
    expect(await page.getByRole('dialog').evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true)
    await enterPin(page)
    await button(page, 'Send 1,000,000 VND').click()
    await expect(button(page, 'Copy transfer ID ' + api.decision?.id)).toBeVisible()
    expect(await fits()).toBe(true)
  })
}
