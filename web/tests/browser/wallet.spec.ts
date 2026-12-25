// nexxo-fp: 85bfbd44
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, openActivity, other, outgoing, row } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const balance = (page: Page) => page.getByLabel('Available balance', { exact: true })

async function review(page: Page, to = 'binh') {
  await fillTransfer(page, to)
  await button(page, 'Review transfer').click()
  await expect(page.getByRole('heading', { name: 'Review transfer' })).toBeFocused()
  await expect(page.locator('dd').filter({ hasText: to })).toHaveText(to)
}

test('keyboard signup, validation, receipt, activity and logout', async ({ page }) => {
  const api = await mockApi(page)
  await page.goto('/')
  await button(page, 'Create wallet').click()
  await page.getByLabel('Handle', { exact: true }).fill('alice')
  await page.getByLabel('Password', { exact: true }).fill(randomUUID())
  await page.keyboard.press('Enter')
  await expect(balance(page)).toHaveText('1,000,000 VND')
  await button(page, 'Send money').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.keyboard.press('Enter')
  const input = page.getByLabel('Amount in VND')
  await input.fill('120,000')
  await page.keyboard.press('Enter')
  await expect(input).toHaveAttribute('aria-invalid', 'true')
  await expect(input).toBeFocused()
  await input.fill('120000')
  await page.keyboard.press('Enter')
  expect(api.posts).toBe(0)
  await enterPin(page)
  await button(page, 'Send 120,000 VND').dblclick()
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  expect(api.posts).toBe(1)
  expect(api.badRequests).toBe(0)
  const id = api.decision?.id
  if (!id) throw new Error('Missing decision')
  await expect(page.getByText(id, { exact: true })).toBeVisible()
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', {
      value: { async writeText(value: string) { document.body.dataset.copied = value } },
    })
  })
  await button(page, 'Copy transfer ID ' + id).click()
  await expect(page.getByText('Transfer ID copied', { exact: true })).toBeVisible()
  expect(await page.locator('body').getAttribute('data-copied') === id).toBe(true)
  await button(page, 'Done').click()
  await expect(balance(page)).toHaveText('880,000 VND')
  await expect(row(page, 'binh', 'Sent')).toHaveCount(1)
  await openAccount(page, 'alice')
  await button(page, 'Sign out').click()
  await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible()
  await expect(balance(page)).toHaveCount(0)
})

test('lost reply, provisional 404, reload and manual check do not submit twice', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  api.inFlight = true
  api.outcome = 'recipient_not_found'
  await page.goto('/')
  await review(page, 'missing_recipient')
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(button(page, 'Check again')).toBeVisible()
  await page.reload()
  await expect(button(page, 'Retry same transfer')).toBeVisible()
  expect(api.reads).toBeGreaterThan(0)
  await expect(page.getByText(/first time/)).toBeVisible()
  api.inFlight = false
  await button(page, 'Check again').click()
  await expect(page.getByRole('heading', { name: 'Transfer declined' })).toBeVisible()
  expect(api.posts).toBe(1)
  await button(page, 'Done').click()
  await expect(balance(page)).toHaveText('1,000,000 VND')
  await expect(page.getByText('No activity to show.')).toHaveCount(0)
  await expect(page.locator('main').getByText('missing_recipient')).toHaveCount(0)
})

test('focus restoration isolates users, then recovers the original posted transfer', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  await page.goto('/')
  await review(page)
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(button(page, 'Check again')).toBeVisible()
  const original = api.wallet
  api.user = other
  api.wallet = { ...original, balance: '1000000', items: original.items.slice(1) }
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(page.getByText(other.handle, { exact: true })).toBeVisible()
  await expect(page.getByText(/binh/)).toHaveCount(0)
  expect(api.reads).toBe(0)
  api.user = alice
  api.wallet = original
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  expect(api.posts).toBe(1)
})

test('confirmed payment survives a broken wallet refresh', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await review(page)
  api.failRefresh = true
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(page.getByText('Transfer recorded. Balance refresh failed.')).toBeVisible()
  expect(api.posts).toBe(1)
})

test('lost committed 422 restores the denial on the first lookup despite refresh failure', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  api.loseReply = true
  api.outcome = 'recipient_not_found'
  await page.goto('/')
  await review(page, 'missing_recipient')
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(button(page, 'Check again')).toBeVisible()
  api.failRefresh = true
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Transfer declined' })).toBeVisible()
  await expect(page.getByText('Balance refresh failed.')).toBeVisible()
  await expect(page.getByText(/No money moved/)).toBeVisible()
  expect(api.reads).toBe(1)
  expect(api.posts).toBe(1)
})

test('manual retry can execute an interrupted send for the first time', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  let original: string | undefined
  await page.route('**/v1/transfers', route => {
    original = route.request().headers()['idempotency-key']
    return route.abort()
  }, { times: 1 })
  await page.goto('/')
  await review(page)
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await button(page, 'Check again').click()
  await expect(button(page, 'Retry same transfer')).toBeVisible()
  expect(api.posts).toBe(0)
  expect(api.reads).toBe(1)
  // Nothing was decided, so the server asks for the PIN before the first execution.
  await button(page, 'Retry same transfer').click()
  await enterPin(page)
  expect(api.decision).toBeNull()
  await button(page, 'Retry same transfer').click()
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  expect(Boolean(original && original === api.decision?.key)).toBe(true)
  expect(api.posts).toBe(2)
  expect(api.wallet.balance).toBe('880000')
})

test('a stale draft cannot spend from a replacement cookie', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await review(page)
  api.user = other
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(page.getByText(other.handle, { exact: true })).toBeVisible()
  await expect(balance(page)).toHaveText('1,000,000 VND')
  await expect(page.getByText(/binh/)).toHaveCount(0)
  expect(api.posts).toBe(0)
})

test('next uses the last visible ID, refresh includes later movements', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  const credit = () => ({ ...outgoing, id: randomUUID(), direction: 'in', amount: '1' })
  api.wallet.items.unshift(...Array.from({ length: 20 }, credit))
  api.wallet.balance = '1000020'
  await page.goto('/')
  await openActivity(page)
  await expect(row(page, 'binh', 'Received')).toHaveCount(20)
  api.wallet.items.unshift(credit())
  api.wallet.balance = '1000021'
  await button(page, 'Load more').click()
  await expect(page.getByText('Opening credit')).toBeVisible()
  await expect(page.locator('main .tx').last()).toBeFocused()
  await expect(row(page, 'binh', 'Received')).toHaveCount(20)
  await expect(button(page, 'Load more')).toHaveCount(0)
  // The older page came from a later snapshot. The first balance must stay with its rows.
  await page.getByRole('navigation').getByRole('button', { name: 'Overview' }).click()
  await expect(balance(page)).toHaveText('1,000,020 VND')
  await button(page, 'Refresh').click()
  await expect(balance(page)).toHaveText('1,000,021 VND')
  await openActivity(page)
  await expect(row(page, 'binh', 'Received')).toHaveCount(20)
  await expect(page.getByText('Opening credit')).toHaveCount(0)
})

test('a credit that becomes visible late leaves no wrong balance on older entries', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  const credit = (counterparty: string, amount = '1') =>
    ({ ...outgoing, id: randomUUID(), direction: 'in', counterparty, amount, recordedAt: new Date().toISOString() })
  const credits = Array.from({ length: 44 }, () => credit('binh'))
  credits[0] = credit('newest')
  credits[30] = credit('older')
  api.wallet.items.unshift(...credits)
  api.wallet.balance = '1000044'
  await page.goto('/')
  await openActivity(page)
  await expect(page.locator('main .tx')).toHaveCount(20)
  // It took its place in the history before the first page was read.
  api.wallet.items.splice(25, 0, credit('late', '50000'))
  api.wallet.balance = '1050044'
  await button(page, 'Load more').click()
  await expect(page.locator('main .tx')).toHaveCount(40)
  const after = page.getByRole('dialog').locator('.item').filter({ hasText: 'Balance after' }).locator('dd')
  await row(page, 'newest', 'Received').click()
  await expect(after).toHaveText('1,000,044 VND')
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
  await row(page, 'older', 'Received').click()
  await expect(after).toHaveText('Unavailable')
})
