// nexxo-fp: f676f4f5
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, mockApi, other, outgoing } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const slot = 'nexxo:pending:' + alice.id
const headers = () => ({ 'Cache-Control': 'no-store', 'X-Request-ID': randomUUID() })
const focus = (page: Page) => page.evaluate(() => window.dispatchEvent(new Event('focus')))
const pending = (page: Page) => page.evaluate(name => sessionStorage.getItem(name) !== null, slot)

async function confirm(page: Page) {
  await page.goto('/')
  await button(page, 'Send money').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.getByLabel('Amount in VND').fill('120000')
  await button(page, 'Review transfer').click()
  await button(page, 'Send 120,000 VND').click()
}

test('P1-01: repeated checks cannot redirect a lost transfer', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  const traffic: string[] = []
  let originalKey: string | undefined
  let sameKey = false
  await page.route('**/v1/transfers', route => {
    const request = route.request()
    const key = request.headers()['idempotency-key']
    if (!originalKey) originalKey = key
    else sameKey = key === originalKey
    const recipient = request.postDataJSON().to
    traffic.push(recipient === 'binh' ? 'original POST' : recipient === 'chi' ? 'redirected POST' : 'unexpected POST')
    return route.abort()
  })
  await page.route('**/v1/receipt', route => {
    traffic.push('GET')
    return route.fulfill({ status: 404, headers: headers(), json: { error: 'unresolved' } })
  })
  await confirm(page)
  await expect(button(page, 'Check again')).toBeVisible()
  await page.evaluate(name => {
    const raw = sessionStorage.getItem(name)
    if (!raw) throw new Error('No saved intent')
    const snapshot = JSON.parse(raw)
    if (snapshot.to !== 'binh') throw new Error('Unexpected original recipient')
    sessionStorage.setItem(name, JSON.stringify({ ...snapshot, to: 'chi' }))
  }, slot)
  await button(page, 'Check again').click()
  await expect(page.getByRole('heading', { name: 'Transfer needs attention' })).toBeVisible()
  const check = button(page, 'Check again')
  if (await check.isVisible()) await check.click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(/Transfer needs attention|Outcome unknown/)
  const retry = button(page, 'Retry same transfer')
  const offered = await retry.isVisible()
  if (offered) {
    await retry.click()
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(/Transfer needs attention|Outcome unknown/)
  }
  expect(traffic.filter(action => action !== 'GET'), 'Redacted traffic: ' + traffic.join(', ') +
    '. Same key on second write: ' + sameKey).toEqual(['original POST'])
  expect(offered).toBe(false)
})

test('P1-02: a late 201 cannot clear recovery while the next identity is unverified', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  const postStarted = Promise.withResolvers<void>()
  const releasePost = Promise.withResolvers<void>()
  const meStarted = Promise.withResolvers<void>()
  const releaseMe = Promise.withResolvers<void>()
  let posts = 0
  let wrongLookup = false
  const id = randomUUID()
  await page.route('**/v1/transfers', async route => {
    posts++
    const key = route.request().headers()['idempotency-key']
    if (!key) throw new Error('Missing intent key')
    const decision = { id, key, actorId: alice.id, to: 'binh', amount: '120000', currency: 'VND', outcome: 'posted' }
    api.decision = decision
    postStarted.resolve()
    await releasePost.promise
    await route.fulfill({ status: 201, headers: headers(), json: decision })
  })
  page.on('request', request => {
    if (!request.url().endsWith('/v1/receipt')) return
    const sent = request.headers()
    if (api.user !== alice || sent['x-actor-id'] !== alice.id ||
        sent['idempotency-key'] !== api.decision?.key) wrongLookup = true
  })

  await confirm(page)
  await postStarted.promise
  expect(await pending(page)).toBe(true)
  await page.route('**/v1/me', async route => {
    meStarted.resolve()
    await releaseMe.promise
    await route.fallback()
  })
  api.user = other
  await focus(page)
  await meStarted.promise
  await expect(page.getByText('Checking your session…')).toBeVisible()
  const arrived = page.waitForResponse('**/v1/transfers')
  releasePost.resolve()
  const response = await arrived
  expect(response.status()).toBe(201)
  await response.finished()
  // Give the browser a render turn to process the late body while /me is still held.
  await page.evaluate(() => new Promise<void>(resolve =>
    requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
  const preserved = await pending(page)
  releaseMe.resolve()
  await expect(page.getByText(other.handle, { exact: true })).toBeVisible()
  await expect(page.getByText(/binh|Transfer recorded/)).toHaveCount(0)
  // Activity also renders IDs for the other user's own entries.
  expect((await page.locator('code').allTextContents()).includes(id)).toBe(false)
  expect(api.reads).toBe(0)

  api.user = alice
  api.wallet.balance = '880000'
  api.wallet.items.unshift({ ...outgoing, id })
  await focus(page)
  await expect(page.getByText(alice.handle, { exact: true }).first()).toBeVisible()
  expect.soft(preserved, 'Pending record disappeared while /me was held').toBe(true)
  expect(posts).toBe(1)
  await expect.poll(() => api.reads, { message: 'Alice must look up her original receipt' }).toBeGreaterThan(0)
  expect(wrongLookup).toBe(false)
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  expect((await page.locator('code:visible').allTextContents()).includes(id)).toBe(true)
  expect(await pending(page)).toBe(false)
  expect(posts).toBe(1)
})

test('P2-01: duplicate outcomes must not display a successful receipt', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.route('**/v1/transfers', route => {
    const key = route.request().headers()['idempotency-key']
    const last = JSON.stringify({ id: randomUUID(), actorId: alice.id, key, to: 'binh',
      amount: '120000', currency: 'VND', outcome: 'posted' })
    return route.fulfill({
      status: 201, contentType: 'application/json', headers: headers(),
      body: '{"outcome":"insufficient_funds",' + last.slice(1),
    })
  })
  await confirm(page)
  const title = page.getByRole('heading', { level: 1 })
  await expect(title).toHaveText(/Transfer recorded|Outcome unknown|Transfer declined/)
  expect(await title.textContent()).toBe('Outcome unknown')
  expect(await pending(page)).toBe(true)
  await expect(page.locator('code')).toHaveCount(0)
  await expect(button(page, 'Check again')).toBeVisible()
})

test('P3-01: Check again restores an empty wallet session after a temporary read failure', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.addInitScript(name => {
    const read = Storage.prototype.getItem
    let failOnce = true
    Storage.prototype.getItem = function (key: string) {
      if (this === sessionStorage && key === name && failOnce) {
        failOnce = false
        throw new Error('Temporary storage denial')
      }
      return read.call(this, key)
    }
  }, slot)
  await page.goto('/')
  await expect(page.getByRole('alert')).toContainText('storage')
  expect(await pending(page)).toBe(false)
  await button(page, 'Check again').click()
  await expect(button(page, 'Send money')).toBeVisible()
  expect(api.posts).toBe(0)
  expect(api.reads).toBe(0)
  await button(page, 'Send money').click()
  await expect(page.getByLabel('Recipient handle')).toBeVisible()
})
