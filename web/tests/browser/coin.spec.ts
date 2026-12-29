// nexxo-fp: 5b7cab6f
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openActivity, other, outgoing, seed } from './fixture.ts'

test.use({ launchOptions: { args: ['--enable-unsafe-swiftshader'] } })

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const dialog = (page: Page) => page.getByRole('dialog')
const coin = (page: Page, fate?: string) => page.locator(fate ? `canvas[data-fate=${fate}]` : 'canvas[data-fate]')
const medal = (page: Page) => page.locator('.medal .seal')
const picture = (page: Page, selector: string) => page.locator(selector).first().evaluate(seal =>
  seal.getAttribute('class') + [...seal.querySelectorAll('path')].map(path => path.getAttribute('d')).join('|'))

// The test moves the time once the coin is there, so a slow machine sees the same moments as a fast one.
async function open(page: Page) {
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('1,000,000 VND')
  return api
}

// The server answers only when the test says so.
async function hold(page: Page, path = '**/v1/transfers') {
  let release = () => {}
  const answered = new Promise<void>(resolve => { release = resolve })
  await page.route(path, async route => {
    await answered
    await route.fallback()
  })
  return release
}

async function send(page: Page) {
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
}

test('UX-04a: the coin spins without a seal until the server has answered, then lands on it', async ({ page }) => {
  await open(page)
  const answer = await hold(page)
  await send(page)
  await expect(coin(page, 'sending')).toBeVisible()
  await page.clock.runFor(4000)
  await expect(coin(page, 'sending')).toBeVisible()
  // As when the keyboard of a phone closes.
  await page.setViewportSize({ width: 1180, height: 640 })
  await page.clock.runFor(300)
  await expect(coin(page, 'sending')).toBeVisible()
  await expect(page.locator('.seal')).toHaveCount(0)

  answer()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await page.clock.runFor(1000)
  await expect(coin(page)).toHaveCount(0)
  await expect(medal(page)).toHaveCSS('opacity', '1')
})

test('UX-04b: the coin holds nobody up', async ({ page }) => {
  await open(page)
  const answer = await hold(page)
  await send(page)
  await expect(coin(page, 'sending')).toBeVisible()
  // With the time stopped, the coin stays in the air for as long as this test looks at it.
  await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 1000)
  answer()
  await expect(coin(page, 'posted')).toBeVisible()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await expect(dialog(page).getByText('−120,000 VND')).toBeVisible()
  await button(page, 'Done').click()
  await expect(dialog(page)).toHaveCount(0)
  await expect(coin(page)).toHaveCount(0)
})

test('UX-04c: a declined transfer gets no seal', async ({ page }) => {
  const api = await open(page)
  api.outcome = 'insufficient_funds'
  await send(page)
  await expect(heading(page, 'Transfer declined')).toBeVisible()
  await expect(coin(page, 'posted')).toHaveCount(0)
  await expect(page.locator('.seal')).toHaveCount(0)
  await page.clock.runFor(1000)
  await expect(coin(page)).toHaveCount(0)
})

test('UX-04d: without a clear answer the coin rests on its edge, and lands when the receipt is found', async ({ page }) => {
  await page.addInitScript(() => {
    const target = window as unknown as { strokes: number }
    target.strokes = 0
    const clear = CanvasRenderingContext2D.prototype.clearRect
    CanvasRenderingContext2D.prototype.clearRect = function (...values) {
      target.strokes++
      clear.apply(this, values)
    }
  })
  const strokes = () => page.evaluate(() => (window as unknown as { strokes: number }).strokes)
  const api = await open(page)
  api.loseReply = true
  await send(page)
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await expect(coin(page, 'unknown')).toBeVisible()
  await expect(page.locator('.seal')).toHaveCount(0)
  await page.clock.runFor(4000)
  const rested = await strokes()
  expect(rested).toBeGreaterThan(20)
  await page.clock.runFor(5000)
  expect(await strokes(), 'The coin still moves').toBe(rested)

  await button(page, 'Check again').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await page.clock.runFor(1000)
  await expect(coin(page)).toHaveCount(0)
  await expect(medal(page)).toHaveCSS('opacity', '1')
})

test('UX-04e: reduced motion shows the seal at once', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await open(page)
  const answer = await hold(page)
  await send(page)
  await expect(heading(page, 'Sending transfer…')).toBeVisible()
  await expect(coin(page)).toHaveCount(0)
  answer()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await expect(coin(page)).toHaveCount(0)
  await expect(medal(page)).toHaveCSS('opacity', '1')
})

test('UX-04f: both people see one seal, and another transfer has another', async ({ page }) => {
  const api = await mockApi(page)
  const second = { ...outgoing, id: randomUUID() }
  const receipt = async (index: number) => {
    await page.locator('main .tx').nth(index).click()
    await expect(medal(page)).toBeVisible()
    const seen = await picture(page, '.medal .seal')
    await button(page, 'Close').click()
    return seen
  }
  api.user = alice
  api.wallet.items = [outgoing, second, seed]
  api.wallet.balance = '760000'
  await page.goto('/')
  const [sent, another] = [await receipt(0), await receipt(1)]
  expect(sent).not.toBe(another)

  api.user = other
  api.wallet.items = [{ ...outgoing, direction: 'in', counterparty: 'alice' }, seed]
  api.wallet.balance = '1120000'
  await page.reload()
  await expect(page.locator('main .tx').first()).toContainText('Received')
  expect(await receipt(0)).toBe(sent)
})

test('UX-04g: one list gives everybody the seal of their own transfer', async ({ page }) => {
  const api = await open(page)
  const paid = [{ id: randomUUID(), to: 'binh', amount: '250000' }, { id: randomUUID(), to: 'chi', amount: '120000' }]
  await page.route('**/v1/batches', route => {
    api.wallet.balance = '630000'
    for (const line of paid) api.wallet.items.unshift({ ...outgoing, id: line.id, amount: line.amount, counterparty: line.to })
    return route.fulfill({ status: 201, json: { id: randomUUID(), actorId: alice.id, key: route.request().headers()['idempotency-key'],
      outcome: 'posted', total: '370000', currency: 'VND', lines: paid } })
  })
  const answer = await hold(page, '**/v1/batches')
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  for (const [index, line] of paid.entries()) {
    await page.getByLabel('Recipient ' + (index + 1), { exact: true }).fill(line.to)
    await page.getByLabel('Amount ' + (index + 1), { exact: true }).fill(line.amount)
  }
  await button(page, 'Review list').click()
  await enterPin(page)
  await button(page, 'Pay 2 people 370,000 VND').click()
  await expect(coin(page, 'sending')).toBeVisible()
  await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 1000)
  answer()
  await expect(heading(page, 'Payments recorded')).toBeVisible()
  await expect(coin(page, 'posted')).toBeVisible()
  const list = dialog(page).getByRole('listitem').locator('.seal')
  await expect(list).toHaveCount(2)
  await page.clock.runFor(1000)
  await expect(coin(page)).toHaveCount(0)
  const first = await picture(page, 'dialog li .seal')
  await button(page, 'Done').click()

  await openActivity(page)
  await page.locator('main .tx', { hasText: 'binh' }).first().click()
  expect(await picture(page, '.medal .seal')).toBe(first)
})

test('UX-04h: the land under the balance rests, wakes for a step and shows only real balances', async ({ page }) => {
  await page.addInitScript(() => {
    const target = window as unknown as { draws: number }
    target.draws = 0
    const draw = WebGL2RenderingContext.prototype.drawArrays
    WebGL2RenderingContext.prototype.drawArrays = function (...values) {
      target.draws++
      draw.apply(this, values)
    }
  })
  const draws = () => page.evaluate(() => (window as unknown as { draws: number }).draws)
  await page.clock.install()
  const api = await mockApi(page)
  api.user = alice
  api.wallet.items = [{ ...outgoing, id: randomUUID(), amount: '80000' }, outgoing, seed]
  api.wallet.balance = '800000'
  await page.goto('/')
  await button(page, 'Open balance replay').press('Enter')
  const shown = page.locator('.historic')
  await expect(shown).toHaveText('800,000 VND')
  await page.mouse.move(5, 5)
  await expect(page.locator('.hero .glyphs canvas')).toBeVisible()
  await expect(page.locator('.hero .glyphs')).toHaveCSS('opacity', '1')
  await page.clock.runFor(5000)
  const rested = await draws()
  await page.clock.runFor(20_000)
  expect(await draws(), 'The land still moves').toBe(rested)

  await shown.evaluate(output => {
    const target = window as unknown as { texts: string[] }
    target.texts = []
    new MutationObserver(() => target.texts.push(output.textContent ?? '')).observe(output, { subtree: true, childList: true, characterData: true })
  })
  await button(page, 'Previous transfer').click()
  await expect(shown).toHaveText('880,000 VND')
  await page.clock.runFor(500)
  expect(await draws(), 'The step moved nothing').toBeGreaterThan(rested + 5)
  await button(page, 'Previous transfer').click()
  await expect(shown).toHaveText('1,000,000 VND')
  await page.clock.runFor(600)
  const texts = await page.evaluate(() => (window as unknown as { texts: string[] }).texts)
  expect(texts.filter(text => !['880,000 VND', '1,000,000 VND'].includes(text))).toEqual([])
})
