// nexxo-fp: 2ffa4263
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, other } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const slot = 'nexxo:pending:' + alice.id
const headers = () => ({ 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() })
const pending = (page: Page) => page.evaluate(name => sessionStorage.getItem(name), slot)
const settled = (page: Page) => page.evaluate(() => new Promise<void>(resolve =>
  requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))

async function send(page: Page) {
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
}

async function login(page: Page, handle: string) {
  await page.getByLabel('Handle', { exact: true }).fill(handle)
  await page.getByLabel('Password', { exact: true }).fill(randomUUID())
  await button(page, 'Sign in').click()
}

test('UX-01a: a late 404 cannot reopen a transfer that a newer lookup settled', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  await page.goto('/')
  await send(page)
  await expect(button(page, 'Check again')).toBeVisible()

  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  const finished = Promise.withResolvers<void>()
  await page.route('**/v1/receipt', async route => {
    started.resolve()
    await release.promise
    await route.fulfill({ status: 404, json: { error: 'unresolved' }, headers: headers() })
    finished.resolve()
  }, { times: 1 })
  await button(page, 'Check again').click()
  await started.promise
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  release.resolve()
  await finished.promise
  await settled(page)

  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  // The view ignores the old operation separately. Leaving the receipt also
  // exposes a transfer session that the late response moved back to unknown.
  await button(page, 'Done').click()
  await expect(button(page, 'Send money')).toBeVisible()
  expect(await pending(page) === null).toBe(true)
  expect(api.posts).toBe(1)
})

test('UX-01b: a failed save blocks the first submission', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.addInitScript(() => {
    const write = Storage.prototype.setItem
    Storage.prototype.setItem = function (key: string, value: string) {
      if (this === sessionStorage) throw new Error('Quota exceeded')
      write.call(this, key, value)
    }
  })
  await page.goto('/')
  await send(page)
  await expect(heading(page, 'Transfer needs attention')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('storage')
  await button(page, 'Back to wallet').click()
  await expect(button(page, 'View transfer')).toBeVisible()
  await expect(button(page, 'Send money')).toHaveCount(0)
  expect(api.posts).toBe(0)
})

test('UX-01c: a failed cleanup keeps the receipt and allows lookups only', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.addInitScript(() => {
    const remove = Storage.prototype.removeItem
    Storage.prototype.removeItem = function (key: string) {
      if (this === sessionStorage) throw new Error('Storage denied')
      remove.call(this, key)
    }
  })
  await page.goto('/')
  await send(page)
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('could not be cleared')
  expect(api.reads).toBe(0)

  await page.reload()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('could not be cleared')
  expect(api.reads).toBe(1)
  await button(page, 'Done').click()
  await expect(button(page, 'View transfer')).toBeVisible()
  await expect(button(page, 'Send money')).toHaveCount(0)
  expect(api.posts).toBe(1)
})

test('UX-01d: two reloads keep the original intent and never submit it again', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  api.inFlight = true
  const keys: (string | undefined)[] = []
  page.on('request', request => {
    if (/\/v1\/(transfers|receipt)$/.test(request.url())) keys.push(request.headers()['idempotency-key'])
  })
  await page.goto('/')
  await send(page)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  const saved = await pending(page)
  for (let reload = 1; reload <= 2; reload++) {
    await page.reload()
    await expect(heading(page, 'Outcome unknown')).toBeVisible()
    expect(api.reads).toBe(reload)
    expect(saved !== null && await pending(page) === saved).toBe(true)
  }
  api.inFlight = false
  await button(page, 'Check again').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(keys).toHaveLength(4)
  expect(keys[0] !== undefined && new Set(keys).size === 1).toBe(true)
  expect(api.posts).toBe(1)
})

test('UX-02a: an expired session hides a pending transfer from the next user', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  await page.route('**/v1/login', route => {
    api.user = route.request().postDataJSON().handle === alice.handle ? alice : other
    return route.fulfill({ status: 200, json: { user: api.user }, headers: headers() })
  })
  const lookups: string[] = []
  page.on('request', request => {
    if (!request.url().endsWith('/v1/receipt')) return
    lookups.push((api.user?.handle ?? 'signed out') + ' as ' +
      (request.headers()['x-actor-id'] === alice.id ? alice.handle : 'someone else'))
  })
  await page.goto('/')
  await send(page)
  await expect(button(page, 'Check again')).toBeVisible()
  const owned = api.wallet
  api.user = null
  await button(page, 'Check again').click()
  await expect(heading(page, 'Welcome back')).toBeVisible()
  await expect(page.getByText(/binh|120,000/)).toHaveCount(0)

  api.wallet = { ...owned, balance: '1000000', items: owned.items.slice(1) }
  await login(page, other.handle)
  await expect(page.getByText(other.handle, { exact: true })).toBeVisible()
  await expect(button(page, 'Send money')).toBeVisible()
  await expect(page.getByText('Opening credit')).toBeVisible()
  await expect(page.getByText(/binh|120,000/)).toHaveCount(0)
  expect(lookups).toEqual(['signed out as alice'])
  await openAccount(page, other.handle)
  await button(page, 'Sign out').click()
  await expect(heading(page, 'Welcome back')).toBeVisible()

  api.wallet = owned
  await login(page, alice.handle)
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(lookups).toEqual(['signed out as alice', 'alice as alice'])
  expect(api.posts).toBe(1)
})

test('UX-02b: logout from a stale tab hides the old wallet before the reply', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await expect(page.getByText('Opening credit')).toBeVisible()
  // Another tab replaced the shared cookie without this tab receiving focus.
  api.user = other
  const started = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  await page.route('**/v1/logout', async route => {
    started.resolve()
    await release.promise
    await route.fallback()
  })
  await openAccount(page, alice.handle)
  await button(page, 'Sign out').click()
  await started.promise
  await expect(page.getByText('Checking your session…')).toBeVisible()
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveCount(0)
  await expect(page.getByText('Opening credit')).toHaveCount(0)
  release.resolve()
  await expect(heading(page, 'Welcome back')).toBeVisible()
  await expect(page.getByText(alice.handle, { exact: true })).toHaveCount(0)
  await expect(page.getByText(other.handle, { exact: true })).toHaveCount(0)
  expect(api.user).toBeNull()
})
