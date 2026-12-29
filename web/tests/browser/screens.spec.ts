// nexxo-fp: 996821c5
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openActivity, outgoing, row } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const balance = (page: Page) => page.getByLabel('Available balance', { exact: true })

async function open(page: Page, options = {}) {
  const api = await mockApi(page, options)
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
  await enterPin(page)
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
  await expect(page.getByText(/in the last 10 minutes/)).toBeVisible()
  await page.waitForTimeout(500)
  await expect(send).toBeDisabled()
  await send.click({ force: true })
  expect(api.posts).toBe(0)
  await page.getByRole('checkbox').check()
  await enterPin(page)
  await send.click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(api.posts).toBe(1)
})

for (const [name, minutes] of [['fast', 15], ['slow', -15]] as const) {
  test(`the repeat warning works on a device with a ${name} clock`, async ({ page }) => {
    await page.clock.setFixedTime(Date.now() + minutes * 60_000)
    const api = await open(page)
    api.wallet.items[0] = { ...outgoing, recordedAt: new Date().toISOString() }
    await page.reload()
    await fillTransfer(page)
    await button(page, 'Review transfer').click()
    await expect(page.getByText(/in the last 10 minutes/)).toBeVisible()
    await expect(button(page, 'Send 120,000 VND')).toBeDisabled()
  })
}

test('review says when recent transfers could not be checked, then warns once they load', async ({ page }) => {
  const api = await open(page)
  api.wallet.items[0] = { ...outgoing, recordedAt: new Date().toISOString() }
  api.failRefresh = true
  await page.reload()
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await expect(page.getByText(/Could not check your recent transfers/)).toBeVisible()
  // Not knowing is a hint, never a block.
  await expect(button(page, 'Send 120,000 VND')).toBeEnabled()
  api.failRefresh = false
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(page.getByText(/in the last 10 minutes/)).toBeVisible()
  await expect(page.getByText(/Could not check your recent transfers/)).toHaveCount(0)
  await expect(button(page, 'Send 120,000 VND')).toBeDisabled()
  expect(api.posts).toBe(0)
})

test('closing the tab asks first only while a transfer has no final answer', async ({ page }) => {
  const api = await open(page)
  const leaves = () => page.evaluate(() => window.dispatchEvent(new Event('beforeunload', { cancelable: true })))
  expect(await leaves()).toBe(true)
  api.loseReply = true
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  expect(await leaves()).toBe(true)
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await expect(page.getByText(/Keep this tab open/)).toBeVisible()
  const asked = page.waitForEvent('dialog', { timeout: 5000 })
  await page.close({ runBeforeUnload: true })
  const dialog = await asked
  expect(dialog.type()).toBe('beforeunload')
  await dialog.dismiss()
  await button(page, 'Check again').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  expect(await leaves()).toBe(true)
  expect(api.posts).toBe(1)
})

for (const [wait, message] of [
  ['1', 'The server is busy. Please try again in a moment.'],
  ['42', 'Too many attempts. Please try again in 42 seconds.'],
  ['soon', 'Too many attempts. Please try again later.'],
] as const) {
  test(`a refused sign-in with Retry-After ${wait} says what to do`, async ({ page }) => {
    await mockApi(page)
    await page.route('**/v1/login', route => route.fulfill({
      status: 429, json: { error: 'rate_limited' }, headers: { 'Retry-After': wait },
    }))
    await page.goto('/')
    await page.getByLabel('Handle', { exact: true }).fill('alice')
    await page.getByLabel('Password', { exact: true }).fill('synthetic demo passphrase')
    await button(page, 'Sign in').click()
    await expect(page.getByRole('alert')).toHaveText(message)
  })
}

// The mask once shared a class name with the moving scene, which pulled it to the top of the cover.
test('a hidden balance stays where the balance was', async ({ page }) => {
  await open(page)
  const place = () => page.evaluate(() => [...document.querySelectorAll('.hero .money, .hero .label')].map(item => {
    const outer = item.getBoundingClientRect()
    const range = document.createRange()
    range.selectNodeContents(item.querySelector('.maskDots') ?? item)
    const text = range.getBoundingClientRect()
    return { top: Math.round(outer.top), height: Math.round(outer.height), inside: text.width > 0 && text.top >= outer.top - 12 && text.bottom <= outer.bottom + 12 }
  }))
  const before = await place()
  expect(before.length).toBeGreaterThan(1)
  await button(page, 'Hide balance').click()
  await expect(page.locator('.hero .money .maskDots')).toBeVisible()
  expect(await place()).toEqual(before)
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
  await page.clock.install({ time: new Date('2026-01-03T15:00:00Z') })
  await open(page)
  await page.getByRole('navigation').getByRole('button', { name: 'Balance replay', exact: true }).press('Enter')
  const shown = page.locator('.historic')
  await expect(shown).toHaveText('880,000 VND')
  await button(page, 'Previous day').click()
  await expect(shown).toHaveText('1,000,000 VND')
  await expect(page.locator('main .tx:not(.ghosted)')).toContainText('Opening credit')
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
  // Without the mark that the other tests leave in localStorage. This server has no assistants to offer.
  await open(page, { intro: true })
  await button(page, 'Dark').click()
  await button(page, 'Change cover').click()
  await button(page, 'Butterfly').click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.reload()
  await expect(page.locator('html')).toHaveClass('dark')
  await expect(page.locator('html')).toHaveAttribute('data-cover', 'butterfly')
  expect(await page.evaluate(() => Object.entries(localStorage))).toEqual([['nexxo:appearance', '{"dark":true,"cover":"butterfly"}']])
  await page.evaluate(() => localStorage.setItem('nexxo:appearance', '{"dark":"yes","cover":"../x"}'))
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-cover', 'bloom')
  await expect(page.locator('html')).not.toHaveClass('dark')
  // A cover from an earlier version is gone, but the theme that was chosen with it stays.
  await page.evaluate(() => localStorage.setItem('nexxo:appearance', '{"dark":true,"cover":"tide"}'))
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-cover', 'bloom')
  await expect(page.locator('html')).toHaveClass('dark')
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
