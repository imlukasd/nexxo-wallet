// nexxo-fp: b3ab86fb
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const idle = (page: Page) => page.getByRole('alertdialog', { name: 'Still there?' })

// The page must ask the server how long the session lasts: another tab may have
// used it, and the page's own clock says nothing about that.
test('AUTH-04: an unused page warns, stays signed in on request and otherwise closes', async ({ page }) => {
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  api.seconds = 900
  await page.goto('/')
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('1,000,000 VND')
  await fillTransfer(page)

  // The clock moves little after each question, because it also runs the
  // 15-second request timeout. Another tab was used meanwhile, so the first question changes nothing.
  api.seconds = 500
  const answer = page.waitForResponse('**/v1/me')
  await page.clock.runFor(828_000)
  // Nothing on the page shows this answer. Without waiting, the next jump would time the question out.
  await (await answer).finished()
  await expect(idle(page)).toBeHidden()
  api.seconds = 59
  await page.clock.runFor(432_000)
  await expect(idle(page)).toBeVisible()
  await expect(button(page, 'Stay signed in')).toBeFocused()

  api.extended = 900
  await button(page, 'Stay signed in').click()
  await expect(idle(page)).toBeHidden()
  await expect(page.getByLabel('Amount in VND')).toHaveValue('120000')

  api.extended = 0
  api.seconds = 58
  await page.clock.runFor(828_000)
  await expect(idle(page)).toBeVisible()
  // Another tab was used after the warning.
  api.seconds = 800
  await page.clock.runFor(6000)
  await expect(idle(page)).toBeHidden()
  api.seconds = 58
  await page.clock.runFor(732_000)
  await expect(idle(page)).toBeVisible()
  // At the 12-hour limit a wallet read no longer extends the session.
  await button(page, 'Stay signed in').click()
  await expect(idle(page).getByRole('alert')).toContainText('could not be extended')
  await expect(idle(page)).toHaveCSS('opacity', '1')
})

// The server rounds the time down, and here it always hides the largest fraction.
// The last check used to come while the session was still alive. It then reloaded the wallet,
// which kept an abandoned page signed in.
test('AUTH-04: an abandoned page is signed out and never extends itself', async ({ page }) => {
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  const now = () => page.evaluate(() => Date.now())
  let end = await now() + 900_000, uses = 0
  await page.route('**/v1/me', async route => {
    const time = await now()
    if (time < end) {
      api.seconds = Math.floor((end - time) / 1000)
      end = time + api.seconds * 1000 + 950
    } else api.user = null
    return route.fallback()
  })
  await page.route('**/v1/wallet', async route => {
    if (api.user) {
      uses++
      end = await now() + 900_000
    }
    return route.fallback()
  })
  await page.goto('/')
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('1,000,000 VND')
  await page.clock.runFor(820_000)
  // Small steps let each answer arrive close to the time of its question.
  for (let step = 0; step < 600 && !await button(page, 'Sign in').isVisible(); step++) await page.clock.runFor(200)
  expect(uses).toBe(1)
  await expect(button(page, 'Sign in')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('You were signed out to protect your wallet')
  await expect(page.getByText('1,000,000 VND')).toHaveCount(0)
})

test('AUTH-04: staying signed in waits for an older question and reports the new answer', async ({ page }) => {
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  api.seconds = 60
  await page.goto('/')
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('1,000,000 VND')
  await page.clock.runFor(5000)
  await expect(idle(page)).toBeVisible()
  let release = () => {}
  let held = false
  await page.route('**/v1/me', async route => {
    if (held) return route.fallback()
    held = true
    await new Promise<void>(resolve => { release = resolve })
    return route.fulfill({ json: { user: alice }, headers: { 'X-Session-Seconds': '50' } })
  })
  await page.clock.runFor(5000)
  await expect.poll(() => held).toBe(true)
  api.extended = 900
  const extended = page.waitForResponse('**/v1/wallet')
  await button(page, 'Stay signed in').click()
  await extended
  await expect(idle(page).getByRole('alert')).toHaveText('')
  release()
  await expect(idle(page)).toBeHidden()
})

test('AUTH-04: without an answer at the end the wallet is hidden until the user tries again', async ({ page }) => {
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  api.seconds = 60
  await page.goto('/')
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('1,000,000 VND')
  await page.clock.runFor(5000)
  await expect(idle(page)).toBeVisible()
  // The server answers again as soon as the wallet is hidden. A deadline computed here would differ from
  // the one of the page by the time that a slow machine needs between the two.
  const failed = page.getByRole('alert').filter({ hasText: 'could not be verified' })
  let down = true, questions = 0, uses = 0
  await page.route('**/v1/me', route => {
    questions++
    return down ? route.fulfill({ status: 503, json: { error: 'unavailable' } }) : route.fallback()
  })
  await page.route('**/v1/wallet', route => {
    uses++
    return route.fallback()
  })
  // Each step waits for its answer. Otherwise the time would run on after the wallet was hidden.
  for (let step = 0; step < 14 && !await failed.isVisible(); step++) {
    await page.clock.runFor(5000)
    await failed.waitFor({ timeout: 250 }).catch(() => {})
  }
  await expect(failed).toBeVisible()
  down = false
  questions = 0
  await expect(page.getByLabel('Available balance', { exact: true })).toBeHidden()
  await page.clock.runFor(30_000)
  // Requests arrive in order, so after this one nothing that the page asked by itself is still on its way.
  await page.evaluate(() => fetch('/v1/pin'))
  expect([questions, uses]).toEqual([0, 0])
  await button(page, 'Try again').click()
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('1,000,000 VND')
  await expect.poll(() => uses).toBe(1)
})

test('AUTH-05: changing the password reports every outcome and keeps this device signed in', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  let status = 422
  const bodies: unknown[] = []
  await page.route('**/v1/password', route => {
    bodies.push(route.request().postDataJSON())
    expect(route.request().headers()['x-actor-id']).toBe(alice.id)
    if (status === 0) {
      api.user = null
      return route.abort()
    }
    return route.fulfill({ status, json: status === 204 ? undefined : { error: status === 422 ? 'wrong_password' : 'rate_limited' },
      headers: { 'Retry-After': '30' } })
  })
  await page.goto('/')
  await openAccount(page, 'alice')
  await button(page, 'Change password').click()
  const dialog = page.getByRole('dialog', { name: 'Change password' })
  const submit = async (current: string, next: string) => {
    await dialog.getByLabel('Current password').fill(current)
    await dialog.getByLabel('New password').fill(next)
    await dialog.getByRole('button', { name: 'Change password' }).click()
  }
  await submit('the old passphrase', 'too short')
  await submit('the old passphrase', 'the old passphrase')
  await expect(dialog.getByRole('alert')).toContainText('Choose a different password')
  await expect(dialog.getByLabel('New password')).toBeFocused()
  expect(bodies).toHaveLength(0)
  await submit('not the passphrase', 'a brand new passphrase')
  await expect(dialog.getByRole('alert')).toContainText('current password is not correct')
  status = 429
  await submit('the old passphrase', 'a brand new passphrase')
  await expect(dialog.getByRole('alert')).toContainText('30 seconds')
  status = 204
  await submit('the old passphrase', 'a brand new passphrase')
  await expect(dialog.getByRole('status')).toContainText('Other devices are signed out')
  await expect(dialog.getByLabel('New password')).toHaveValue('')
  expect(bodies.at(-1)).toEqual({ current: 'the old passphrase', password: 'a brand new passphrase' })

  // The reply is lost: the page cannot know which password counts now.
  status = 0
  await submit('a brand new passphrase', 'the newest passphrase')
  await expect(button(page, 'Sign in')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('try your new password first')
})

test('AUTH-05: a password change after the session ended says that nothing changed', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.route('**/v1/password', route => {
    api.user = null
    return route.fulfill({ status: 401, json: { error: 'unauthorized' } })
  })
  await page.goto('/')
  await openAccount(page, 'alice')
  await button(page, 'Change password').click()
  const dialog = page.getByRole('dialog', { name: 'Change password' })
  await dialog.getByLabel('Current password').fill('the old passphrase')
  await dialog.getByLabel('New password').fill('a brand new passphrase')
  await dialog.getByRole('button', { name: 'Change password' }).click()
  await expect(button(page, 'Sign in')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('was not changed')
})

test('AUTH-05: signing out on all devices is confirmed by the server', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  let status = 503
  await page.route('**/v1/logout-all', route => {
    if (status === 204) api.user = null
    return route.fulfill({ status, json: status === 204 ? undefined : { error: 'unavailable' } })
  })
  await page.goto('/')
  await openAccount(page, 'alice')
  await button(page, 'Sign out on all devices').click()
  await expect(page.getByRole('alert')).toContainText('Sign-out was not confirmed')
  status = 204
  await openAccount(page, 'alice')
  await button(page, 'Sign out on all devices').click()
  await expect(button(page, 'Sign in')).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
})

test('SEND-01: an unknown recipient is caught before anything is sent', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.recipient = 'missing'
  await page.goto('/')
  await fillTransfer(page, 'bihn')
  await expect(page.getByRole('alert')).toContainText('No wallet is named bihn')
  await button(page, 'Review transfer').click()
  await expect(page.getByLabel('Amount in VND')).toBeVisible()
  // Choosing again asks again.
  api.recipient = { since: '2025-11', paidBefore: false }
  await button(page, 'Change recipient, bihn').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.getByLabel('Recipient handle').press('Enter')
  await button(page, 'Review transfer').click()
  await expect(page.getByText('This is your first transfer to binh')).toBeVisible()
  await expect(page.getByText('November 2025')).toBeVisible()
  expect(api.posts).toBe(0)
})

test('SEND-01: a failed lookup warns but does not block a transfer', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.recipient = 'unavailable'
  await page.goto('/')
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await expect(page.getByText('Could not check this recipient')).toBeVisible()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(page.getByRole('heading', { name: /sent|recorded/i })).toBeVisible()
  expect(api.posts).toBe(1)
})

test('SEND-01: a slow lookup holds the transfer for a moment, then only warns', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.route('**/v1/recipient', () => { /* never answered */ })
  await page.goto('/')
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await expect(page.getByText('Checking this recipient…')).toBeVisible()
  await expect(button(page, 'Send 120,000 VND')).toHaveAttribute('aria-disabled', 'true')
  await expect(page.getByText('Could not check this recipient')).toBeVisible()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(page.getByRole('heading', { name: /sent|recorded/i })).toBeVisible()
  expect(api.posts).toBe(1)
})
