// nexxo-fp: 536a9c12
import { randomUUID } from 'node:crypto'
import { expect, test, type Locator, type Page } from '@playwright/test'
import { alice, mockApi, other, outgoing } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const headers = () => ({ 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() })
const settled = (page: Page) => page.evaluate(() => new Promise<void>(resolve =>
  requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))

// Hold the identity check open long enough for the browser to drop focus from
// the hidden view. A fast reply can otherwise hide the defect.
async function returnToWindow(page: Page) {
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  await page.route('**/v1/me', async route => {
    started.resolve()
    await release.promise
    await route.fallback()
  }, { times: 1 })
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await started.promise
  const checking = page.getByText('Checking your session…')
  await expect(checking).toBeVisible()
  await settled(page)
  expect(await page.evaluate(() => document.activeElement === document.body),
    'Private UI must not hold focus before the session is verified').toBe(true)
  release.resolve()
  await expect(checking).toHaveCount(0)
}

async function openEditor(page: Page) {
  await button(page, 'Send money').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.getByLabel('Amount in VND').fill('120000')
}

test('UX-02c: the amount field keeps focus after the session check', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await openEditor(page)
  const amount = page.getByLabel('Amount in VND')
  await expect(amount).toBeFocused()
  await returnToWindow(page)
  await expect(amount).toHaveValue('120000')
  await expect(amount).toBeFocused()
})

test('UX-02d: the send button keeps focus and is not activated', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await openEditor(page)
  await button(page, 'Review transfer').click()
  const send = button(page, 'Send 120,000 VND')
  await send.focus()
  await returnToWindow(page)
  await expect(send).toBeFocused()
  expect(api.posts).toBe(0)
})

test('UX-02e: the password field keeps focus while signed out', async ({ page }) => {
  await mockApi(page)
  await page.goto('/')
  const password = page.getByLabel('Password', { exact: true })
  const value = randomUUID()
  await password.fill(value)
  await returnToWindow(page)
  expect(await password.inputValue() === value).toBe(true)
  await expect(password).toBeFocused()
})

test('UX-02f: another user starts at their own wallet heading', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await openEditor(page)
  api.user = other
  await returnToWindow(page)
  await expect(page.getByText(other.handle, { exact: true })).toBeVisible()
  await expect(heading(page, 'Available balance')).toBeFocused()
  await expect(page.getByLabel('Amount in VND')).toHaveCount(0)
})

test('UX-02g: a transfer interrupted by the session check focuses its result', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  await page.goto('/')
  await openEditor(page)
  await button(page, 'Review transfer').click()
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  await page.route('**/v1/transfers', async route => {
    started.resolve()
    await release.promise
    await route.fallback()
  })
  await button(page, 'Send 120,000 VND').click()
  await started.promise
  await returnToWindow(page)
  // The first transaction is still in flight, so the lookup finds nothing.
  await expect(heading(page, 'Outcome unknown')).toBeFocused()
  release.resolve()
  await expect.poll(() => api.posts).toBe(1)
  await button(page, 'Check again').click()
  await expect(heading(page, 'Transfer recorded')).toBeFocused()
  expect(api.posts).toBe(1)
})

test('UX-02h: keyboard refresh keeps focus and does not repeat the read', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  const refresh = button(page, 'Refresh')
  await expect(refresh).toBeEnabled()
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  let reads = 0
  await page.route('**/v1/wallet', async route => {
    reads++
    started.resolve()
    await release.promise
    await route.fallback()
  })
  await refresh.focus()
  await page.keyboard.press('Enter')
  await started.promise
  await expect(refresh).toBeDisabled()
  await settled(page)
  await page.keyboard.press('Enter')
  await settled(page)
  release.resolve()
  await expect(refresh).toBeEnabled()
  expect(reads).toBe(1)
  await expect(refresh).toBeFocused()
})

test('UX-02i: a failed page load keeps focus on Load more', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.wallet.items.unshift(...Array.from({ length: 20 }, () => ({ ...outgoing, id: randomUUID() })))
  await page.goto('/')
  const more = button(page, 'Load more')
  await expect(more).toBeEnabled()
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  await page.route('**/v1/wallet?*', async route => {
    started.resolve()
    await release.promise
    await route.fulfill({ status: 503, json: { error: 'unavailable' }, headers: headers() })
  })
  await more.focus()
  await page.keyboard.press('Enter')
  await started.promise
  await expect(more).toBeDisabled()
  await settled(page)
  release.resolve()
  await expect(page.getByRole('alert')).toContainText('Could not load older activity.')
  await expect(more).toBeEnabled()
  await expect(more).toBeFocused()
})

test('UX-02j: a rejected sign-in keeps focus on the submit button', async ({ page }) => {
  await mockApi(page)
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  let attempts = 0
  await page.route('**/v1/login', async route => {
    attempts++
    started.resolve()
    await release.promise
    await route.fulfill({ status: 401, json: { error: 'unauthorized' }, headers: headers() })
  })
  await page.goto('/')
  await page.getByLabel('Handle', { exact: true }).fill(alice.handle)
  await page.getByLabel('Password', { exact: true }).fill(randomUUID())
  await button(page, 'Log in').focus()
  await page.keyboard.press('Enter')
  await started.promise
  await expect(button(page, 'Please wait…')).toBeDisabled()
  await settled(page)
  await page.keyboard.press('Enter')
  await settled(page)
  release.resolve()
  await expect(page.getByRole('alert')).toContainText('Invalid handle or password.')
  expect(attempts).toBe(1)
  await expect(button(page, 'Log in')).toBeFocused()
})

test('UX-02k: a lost reply can be recovered by keyboard alone at 320px', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  api.inFlight = true
  await page.setViewportSize({ width: 320, height: 640 })
  await page.goto('/')
  await expect(heading(page, 'Available balance')).toBeFocused()

  async function tabTo(target: Locator) {
    await expect(target).toBeVisible()
    for (let step = 0; step < 12; step++) {
      await page.keyboard.press('Tab')
      if (await target.evaluate(element => element === document.activeElement)) break
    }
    await expect(target).toBeFocused()
    await expect(target).toBeInViewport()
    expect(await target.evaluate(element => getComputedStyle(element).outlineStyle)).toBe('solid')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }

  await tabTo(button(page, 'Send money'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Send money')).toBeFocused()
  await tabTo(page.getByLabel('Recipient handle'))
  await page.keyboard.type('binh')
  await tabTo(page.getByLabel('Amount in VND'))
  await page.keyboard.type('120000')
  await tabTo(button(page, 'Review transfer'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Review transfer')).toBeFocused()
  await tabTo(button(page, 'Send 120,000 VND'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Outcome unknown')).toBeFocused()

  await tabTo(button(page, 'Check again'))
  await page.keyboard.press('Enter')
  await expect.poll(() => api.reads).toBe(1)
  await expect(heading(page, 'Outcome unknown')).toBeFocused()
  await tabTo(button(page, 'Retry same transfer'))
  await tabTo(button(page, 'View activity'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Available balance')).toBeFocused()
  await tabTo(button(page, 'View transfer'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Outcome unknown')).toBeFocused()

  api.inFlight = false
  await tabTo(button(page, 'Check again'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Transfer recorded')).toBeFocused()
  await tabTo(button(page, 'Copy ID'))
  await tabTo(button(page, 'Back to wallet'))
  await page.keyboard.press('Enter')
  await expect(heading(page, 'Available balance')).toBeFocused()
  await expect(button(page, 'Send money')).toBeVisible()
  expect(api.posts).toBe(1)
})
