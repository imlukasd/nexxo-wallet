// nexxo-fp: 31924e90
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openActivity, outgoing, row, seed } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const entries = (page: Page) => page.locator('main .tx:not(.ghosted)')
const shown = (page: Page) => page.locator('.historic')
const at = (time: string, amount: string, counterparty = 'binh', direction = 'out') =>
  ({ ...outgoing, id: randomUUID(), recordedAt: time, amount, counterparty, direction })

// Three months of a wallet. Every time is noon in UTC, so the day is the same in most time zones.
async function open(page: Page) {
  await page.clock.install({ time: new Date('2026-03-10T13:00:00Z') })
  const api = await mockApi(page)
  api.user = alice
  api.wallet.items = [
    at('2026-03-10T12:00:00Z', '30000'), at('2026-03-09T12:00:00Z', '50000', 'chi', 'in'), at('2026-02-20T12:00:00Z', '20000', 'dung'),
    ...Array.from({ length: 25 }, () => at('2026-02-03T12:00:00Z', '10000', 'khoa')), { ...seed, recordedAt: '2026-01-02T12:00:00Z' },
  ]
  api.wallet.balance = '750000'
  await page.goto('/')
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('750,000 VND')
  return api
}
const navigate = (page: Page, name: string) => page.getByRole('navigation').getByRole('button', { name }).click()

test('HIST-01: activity can be limited to a period, and the totals cover all of it', async ({ page }) => {
  await open(page)
  await openActivity(page)
  await expect(entries(page)).toHaveCount(20)
  await button(page, 'Today').click()
  await expect(entries(page)).toHaveCount(1)
  await button(page, '7 days').click()
  await expect(entries(page)).toHaveCount(2)
  const totals = page.getByRole('region', { name: /^Totals for/ })
  await expect(totals).toContainText('+50,000')
  await expect(totals).toContainText('−30,000')

  // Older than everything that is loaded.
  await button(page, 'Custom').click()
  await page.getByRole('textbox', { name: 'From' }).fill('2026-02-01')
  await page.getByRole('textbox', { name: 'To' }).fill('2026-02-28')
  await expect(totals).toContainText('−270,000')
  await expect(totals).toContainText('26')
  await expect(entries(page)).toHaveCount(20)
  await expect(row(page, 'dung', 'Sent')).toHaveCount(1)
  await button(page, 'Load more').click()
  await expect(entries(page)).toHaveCount(26)
  await expect(entries(page).nth(20)).toBeFocused()

  await button(page, 'Received').click()
  await expect(page.getByText('Nothing in this selection')).toBeVisible()
  await page.getByRole('textbox', { name: 'To' }).fill('2026-01-01')
  await expect(page.getByText('Choose a first and a last day in this order.')).toBeVisible()
  await expect(entries(page)).toHaveCount(0)
  await button(page, 'Any time').click()
  await expect(entries(page)).toHaveCount(1)
})

test('HIST-01: a filter that cannot be answered says so and never shows other entries', async ({ page }) => {
  const api = await open(page)
  await openActivity(page)
  api.failRefresh = true
  await button(page, '7 days').click()
  await expect(entries(page)).toHaveCount(0)
  await expect(page.getByRole('region', { name: /^Totals for/ })).toContainText('Unavailable')
  api.failRefresh = false
  await button(page, 'Today').click()
  await expect(entries(page)).toHaveCount(1)
})

test('HIST-01: replay shows a balance by day, by month and by hour', async ({ page }) => {
  await open(page)
  await navigate(page, 'Balance replay')
  const title = page.locator('.boardTitle h2')
  await expect(title).toHaveText('March 2026')
  await expect(shown(page)).toHaveText('750,000 VND')
  await button(page, 'Previous day').click()
  await expect(shown(page)).toHaveText('780,000 VND')
  await expect(entries(page)).toHaveCount(1)
  await expect(row(page, 'chi', 'Received')).toBeVisible()

  await button(page, 'This day by hour').click()
  await expect(title).toHaveText('Monday, March 9')
  await expect(page.getByRole('slider')).toHaveAttribute('max', /^2[234]$/)

  await button(page, 'Months').click()
  await expect(title).toHaveText('2026')
  await button(page, 'Previous month').click()
  await expect(page.getByText('February 2026').first()).toBeVisible()
  await expect(shown(page)).toHaveText('730,000 VND')
  await expect(entries(page)).toHaveCount(20)
  await expect(page.locator('.tile.round')).toHaveText('26entries')

  await page.getByLabel('Go to date').fill('2026-01-02')
  await expect(page.getByText('January 2026').first()).toBeVisible()
  await expect(entries(page)).toContainText('Opening credit')
  await expect(button(page, 'Previous month')).toBeDisabled()
  await expect(button(page, 'Earlier year')).toBeDisabled()
  await button(page, 'Now').click()
  await expect(shown(page)).toHaveText('750,000 VND')
})

test('HIST-01: replay plays to the present, stops there and keeps a hidden balance hidden', async ({ page }) => {
  await open(page)
  await button(page, 'Hide balance').click()
  await navigate(page, 'Balance replay')
  await expect(page.locator('.board')).toHaveAttribute('aria-busy', 'false')
  await button(page, 'Play').click()
  await expect(button(page, 'Pause')).toBeVisible()
  await page.clock.runFor(8000)
  await expect(button(page, 'Play')).toBeVisible()
  await expect(button(page, 'Next day')).toBeDisabled()
  await expect(page.locator('main')).not.toContainText(/\d{2},\d{3}/)
  await expect(page.getByRole('slider')).not.toHaveAttribute('aria-valuetext', /VND/)
})

test('HIST-01: a failed read of the past can be tried again', async ({ page }) => {
  const api = await open(page)
  api.failRefresh = true
  await navigate(page, 'Balance replay')
  await expect(page.getByText('These balances could not be loaded.')).toBeVisible()
  await expect(shown(page)).toHaveText('Unavailable')
  api.failRefresh = false
  await button(page, 'Try again').click()
  await expect(shown(page)).toHaveText('750,000 VND')
})

for (const width of [1440, 1100, 768, 390, 320]) {
  test(`UX-05: overview, activity and replay fit ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await open(page)
    const wide = () => page.evaluate(() => {
      const limit = document.documentElement.clientWidth
      return [...document.querySelectorAll('main *')].filter(item => !item.closest('.dots,.sr') && item.getBoundingClientRect().right > limit + 1)
        .map(item => item.className || item.tagName)
    })
    expect(await wide()).toEqual([])
    for (const name of ['Activity', 'Balance replay']) {
      if (width < 931) await button(page, 'Open menu').click()
      await navigate(page, name)
      if (name === 'Activity') await button(page, 'Custom').click()
      await expect(entries(page).first()).toBeVisible()
      expect(await wide(), name).toEqual([])
    }
  })
}

test('MIN-01: less than 10,000 VND is refused before the review, for one person and in a list', async ({ page }) => {
  const api = await open(page)
  await fillTransfer(page, 'binh', '9999')
  await expect(page.getByText('The smallest transfer is 10,000 VND.')).toBeVisible()
  await button(page, 'Review transfer').click()
  await expect(page.getByLabel('Amount in VND')).toBeFocused()
  await page.getByLabel('Amount in VND').fill('10000')
  await button(page, 'Review transfer').click()
  await expect(page.getByRole('heading', { name: 'Review transfer' })).toBeVisible()
  await button(page, 'Back').click()
  await button(page, 'Back').click()
  await button(page, 'Pay several people').click()
  await page.getByLabel('Recipient 1').fill('binh')
  await page.getByLabel('Amount 1').fill('10000')
  await button(page, 'Add person').click()
  await page.getByLabel('Recipient 2').fill('chi')
  await page.getByLabel('Amount 2').fill('1')
  await button(page, 'Review list').click()
  await expect(page.getByText('The smallest transfer is 10,000 VND.')).toBeVisible()
  expect(api.posts).toBe(0)
})

test('MIN-01: a tab with an old small transfer that was never recorded can send again', async ({ page }) => {
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  await page.addInitScript(([slot, value]) => {
    if (slot && value && !sessionStorage.getItem('planted')) {
      sessionStorage.setItem('planted', '1')
      sessionStorage.setItem(slot, value)
    }
  }, ['nexxo:pending:' + alice.id, JSON.stringify({ version: 1, actor: alice.id, key: randomUUID(), to: 'binh', amount: '5000' })])
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Outcome unknown' })).toBeVisible()
  await button(page, 'Retry same transfer').click()
  await expect(page.getByText('Retry in a minute')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Outcome unknown' })).toBeVisible()

  await page.clock.runFor(60_000)
  await button(page, 'Retry same transfer').click()
  await expect(page.getByText('It was never recorded and nothing was paid.')).toBeVisible()
  await button(page, 'Edit transfer').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.getByLabel('Recipient handle').press('Enter')
  await page.getByLabel('Amount in VND').fill('10000')
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 10,000 VND').click()
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  expect(api.decision?.amount).toBe('10000')
  expect(api.posts).toBe(3)
})
