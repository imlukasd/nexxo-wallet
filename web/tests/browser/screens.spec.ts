// nexxo-fp: 996821c5
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { expect, test, type Page } from '@playwright/test'
import { alice, fillTransfer, mockApi, openActivity, outgoing, row } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const balance = (page: Page) => page.getByLabel('Available balance', { exact: true })

async function open(page: Page) {
  const api = await mockApi(page)
  api.user = alice
  api.wallet.items.unshift(outgoing)
  api.wallet.balance = '880000'
  await page.goto('/')
  await expect(balance(page)).toHaveText('880,000 VND')
  return api
}

test('leaving a draft asks first, keeps it on request and sends nothing', async ({ page }) => {
  const api = await open(page)
  await fillTransfer(page, 'chi', '50000')
  await page.keyboard.press('Escape')
  await expect(button(page, 'Keep editing')).toBeFocused()
  await button(page, 'Keep editing').click()
  await expect(page.getByLabel('Amount in VND')).toHaveValue('50000')
  await button(page, 'Close').click()
  await button(page, 'Discard transfer').click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await button(page, 'Send money').click()
  await expect(page.getByLabel('Recipient handle')).toHaveValue('')
  expect(api.posts).toBe(0)
})

test('Enter sends the handle that was typed, never a similar contact', async ({ page }) => {
  await open(page)
  await button(page, 'Send money').click()
  const input = page.getByLabel('Recipient handle')
  await input.fill('bin')
  await expect(page.getByRole('dialog').getByRole('button', { name: /^(\w )?binh/ })).toBeVisible()
  await input.press('Enter')
  await expect(button(page, 'Change recipient, bin')).toBeVisible()
  await button(page, 'Change recipient, bin').click()
  await input.fill('Binh')
  await input.press('Enter')
  await expect(input).toHaveAttribute('aria-invalid', 'true')
  await input.fill('@alice')
  await input.press('Enter')
  await expect(page.getByText('This is your own wallet.')).toBeVisible()
  await expect(page.getByLabel('Amount in VND')).toHaveCount(0)
})

test('a balance that looks too low is a hint and the server still decides', async ({ page }) => {
  const api = await open(page)
  api.outcome = 'insufficient_funds'
  await fillTransfer(page, 'binh', '900000')
  await expect(page.getByText(/more than your last loaded balance/)).toBeVisible()
  await button(page, 'Review transfer').click()
  await button(page, 'Send 900,000 VND').click()
  await expect(heading(page, 'Transfer declined')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText('No money moved')
  await expect(button(page, 'Save receipt')).toHaveCount(0)
  expect(api.posts).toBe(1)
})

test('a quick repeat of the same payment needs an explicit second consent', async ({ page }) => {
  const api = await open(page)
  api.wallet.items[0] = { ...outgoing, recordedAt: new Date().toISOString() }
  await page.reload()
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  const send = button(page, 'Send 120,000 VND')
  await expect(page.getByText(/in the last two minutes/)).toBeVisible()
  await page.waitForTimeout(500)
  await expect(send).toBeDisabled()
  await send.click({ force: true })
  expect(api.posts).toBe(0)
  await page.getByRole('checkbox').check()
  await send.click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(api.posts).toBe(1)
})

test('hiding the balance masks every amount until a receipt is revealed', async ({ page }) => {
  await open(page)
  await button(page, 'Hide balance').click()
  await expect(page.getByText(/880,000|120,000/)).toHaveCount(0)
  await row(page, 'binh', 'Sent').click()
  const slip = page.getByRole('dialog')
  await expect(slip.getByText(/880,000|120,000/)).toHaveCount(0)
  await button(page, 'Reveal receipt').click()
  await expect(slip.getByText('−120,000 VND')).toBeVisible()
  await expect(slip.getByText('880,000')).toHaveCount(0)
})

test('the saved receipt is a PNG, prints on its own and leaves out the balance', async ({ page }) => {
  await open(page)
  await row(page, 'binh', 'Sent').click()
  await expect(page.getByRole('dialog').getByText('880,000 VND')).toBeVisible()
  await button(page, 'Save receipt').click()
  const link = page.getByRole('link', { name: 'Download PNG' })
  const [download] = await Promise.all([page.waitForEvent('download'), link.click()])
  expect(download.suggestedFilename()).toBe(`Nexxo-Demo-${outgoing.id}.png`)
  const bytes = await readFile(await download.path())
  expect(bytes.subarray(1, 4).toString()).toBe('PNG')
  expect(bytes.readUInt32BE(16)).toBe(1280)
  await page.evaluate(() => { window.print = () => { document.body.dataset.printed = document.querySelector('.printOnly')?.textContent ?? '' } })
  await button(page, 'PDF').click()
  const printed = await page.locator('body').getAttribute('data-printed')
  expect(printed).toContain(outgoing.id)
  expect(printed).toContain('no cash value')
  expect(printed).not.toContain('880,000')
  await page.evaluate(() => window.dispatchEvent(new Event('afterprint')))
  await expect(page.locator('.printOnly')).toHaveCount(0)
})

test('balance replay walks the derived balances by keyboard', async ({ page }) => {
  await open(page)
  // A mouse would start the replay at the point under it.
  await button(page, 'Open balance replay').press('Enter')
  const shown = page.locator('.historic')
  await expect(shown).toHaveText('880,000 VND')
  await button(page, 'Previous transfer').click()
  await expect(shown).toHaveText('1,000,000 VND')
  await expect(page.locator('main .tx')).toContainText('Opening credit')
  const slider = page.getByRole('slider')
  await slider.focus()
  await page.keyboard.press('ArrowRight')
  await expect(shown).toHaveText('880,000 VND')
  await page.keyboard.press('Escape')
  await expect(balance(page)).toHaveText('880,000 VND')
})

test('activity search and filters state how far they reach', async ({ page }) => {
  const api = await open(page)
  api.wallet.items.unshift(...Array.from({ length: 20 }, () =>
    ({ ...outgoing, id: randomUUID(), direction: 'in', counterparty: 'chi', amount: '1' })))
  api.wallet.balance = '880020'
  await button(page, 'Refresh').click()
  await openActivity(page)
  await expect(row(page, 'chi', 'Received')).toHaveCount(20)
  await page.getByRole('searchbox').fill('binh')
  await expect(page.getByText('No matching transfers')).toBeVisible()
  await expect(page.getByText('Searching your 20 newest entries.')).toBeVisible()
  await button(page, 'Load more').click()
  await expect(row(page, 'binh', 'Sent')).toBeFocused()
  await expect(page.getByText(/newest entries/)).toHaveCount(0)
  await page.getByRole('searchbox').fill('')
  await button(page, 'Sent').click()
  await expect(page.locator('main .tx')).toHaveCount(1)
})

test('theme and cover persist without account data, and bad values fall back', async ({ page }) => {
  await open(page)
  await button(page, 'Dark').click()
  await button(page, 'Change cover').click()
  await button(page, 'Blue hour').click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.reload()
  await expect(page.locator('html')).toHaveClass('dark')
  await expect(page.locator('html')).toHaveAttribute('data-cover', 'tide')
  expect(await page.evaluate(() => Object.entries(localStorage))).toEqual([['nexxo:appearance', '{"dark":true,"cover":"tide"}']])
  await page.evaluate(() => localStorage.setItem('nexxo:appearance', '{"dark":"yes","cover":"../x"}'))
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-cover', 'silk')
  await expect(page.locator('html')).not.toHaveClass('dark')
})

test('a failed session check closes the modal so that trying again works', async ({ page }) => {
  await open(page)
  await fillTransfer(page)
  let down = true
  await page.route('**/v1/me', route => down ? route.abort() : route.fallback())
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(page.getByRole('alert')).toContainText('could not be verified')
  down = false
  await button(page, 'Try again').click()
  await expect(page.getByLabel('Amount in VND')).toHaveValue('120000')
})

test('the phone drawer isolates the page and returns focus', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await open(page)
  await button(page, 'Open menu').click()
  await expect(button(page, 'Collapse sidebar')).toBeFocused()
  await expect(page.locator('main')).toHaveAttribute('inert', '')
  await page.keyboard.press('Escape')
  await expect(button(page, 'Open menu')).toBeFocused()
  await expect(page.locator('aside')).toHaveAttribute('inert', '')
  await button(page, 'Open menu').click()
  await openActivity(page)
  await expect(heading(page, 'Activity')).toBeFocused()
})
