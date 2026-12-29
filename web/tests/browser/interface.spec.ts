// nexxo-fp: f9a30455
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, openActivity, outgoing } from './fixture.ts'

// A machine without a graphics card, like CI, draws WebGL in software only on request.
test.use({ launchOptions: { args: ['--enable-unsafe-swiftshader'] } })

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
const balance = (page: Page) => page.getByLabel('Available balance', { exact: true })
const dialog = (page: Page) => page.getByRole('dialog')
const burst = (page: Page) => page.locator('.burst')

async function open(page: Page) {
  const api = await mockApi(page)
  api.user = alice
  api.wallet.items.unshift(outgoing)
  api.wallet.balance = '880000'
  await page.goto('/')
  await expect(balance(page)).toHaveText('880,000 VND')
  return api
}

// Counts what reaches the graphics card, whatever draws it.
async function countDraws(page: Page) {
  await page.addInitScript(() => {
    const target = window as unknown as { draws: number }
    target.draws = 0
    const draw = WebGL2RenderingContext.prototype.drawArrays
    WebGL2RenderingContext.prototype.drawArrays = function (...values) {
      target.draws++
      draw.apply(this, values)
    }
  })
  return () => page.evaluate(() => (window as unknown as { draws: number }).draws)
}

test('UX-03a: the account groups its actions and signs out last', async ({ page }) => {
  await open(page)
  await openAccount(page, 'alice')
  for (const name of ['Security', 'Connections', 'Appearance', 'Session']) {
    await expect(dialog(page).getByRole('region', { name, exact: true })).toBeVisible()
  }
  await expect(dialog(page).getByRole('region', { name: 'Session' }).getByRole('button')).toHaveText([/^Sign out/, /^Sign out on all devices/])
  await expect(dialog(page).getByRole('button').last()).toHaveAccessibleName('Sign out on all devices')
  for (const name of ['Change password', 'Transfer PIN', 'Connect an AI assistant']) {
    await button(page, name).click()
    await expect(dialog(page).getByRole('heading', { name, exact: true })).toBeVisible()
    await button(page, 'Back').click()
    await expect(heading(page, 'Your account')).toBeVisible()
  }
  await dialog(page).getByRole('button', { name: 'Dark', exact: true }).click()
  await dialog(page).getByRole('button', { name: 'Butterfly', exact: true }).click()
  await expect(heading(page, 'Your account')).toBeVisible()
  await expect(page.locator('html')).toHaveClass('dark')
  await expect(page.locator('html')).toHaveAttribute('data-cover', 'butterfly')
})

test('UX-03a: the account fits a 320px screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  await open(page)
  await button(page, 'Account').click()
  await expect(dialog(page).getByRole('region', { name: 'Session' })).toBeAttached()
  expect(await dialog(page).evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true)
  await button(page, 'Sign out on all devices').scrollIntoViewIfNeeded()
  await expect(button(page, 'Sign out on all devices')).toBeInViewport({ ratio: 1 })
})

test('UX-03b: every activity filter fits inside its group', async ({ page }) => {
  await open(page)
  await openActivity(page)
  for (const width of [1440, 1160, 931, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 800 })
    const spill = await page.getByRole('group', { name: 'Show' }).evaluate(group => {
      const outer = group.getBoundingClientRect()
      return [...group.querySelectorAll('button')].filter(item => {
        const box = item.getBoundingClientRect()
        const range = document.createRange()
        range.selectNodeContents(item)
        const text = range.getBoundingClientRect()
        return box.left < outer.left + 2 || box.right > outer.right - 2 || text.left < box.left + 8 || text.right > box.right - 8
      }).map(item => item.textContent)
    })
    expect(spill, `Filters that do not fit at ${width}px`).toEqual([])
  }
})

test('UX-03c: the cover moves, then rests within fifteen seconds until it is used', async ({ page }) => {
  const draws = await countDraws(page)
  await page.clock.install()
  await open(page)
  // The frames are loaded first.
  await page.clock.runFor(700)
  await expect(page.locator('.hero .dots canvas')).toBeVisible()
  await page.clock.runFor(1000)
  const early = await draws()
  expect(early, 'The cover never moved').toBeGreaterThan(20)
  await page.clock.runFor(14_000)
  const rested = await draws()
  await page.clock.runFor(60_000)
  expect(await draws(), 'The cover still moves after fifteen seconds').toBe(rested)

  const box = await page.getByRole('region', { name: 'Balance' }).boundingBox()
  if (!box) throw new Error('No balance on the page')
  await page.mouse.move(box.x + box.width * .7, box.y + box.height * .3)
  await page.mouse.move(box.x + box.width * .72, box.y + box.height * .35)
  await page.clock.runFor(500)
  const used = await draws()
  expect(used, 'The cover ignores the pointer').toBeGreaterThan(rested)
  // The pointer stays where it is, which is not use.
  await page.clock.runFor(5000)
  const settled = await draws()
  await page.clock.runFor(60_000)
  expect(await draws()).toBe(settled)
})

test('UX-03c: an open dialog stops the cover behind it', async ({ page }) => {
  const draws = await countDraws(page)
  await page.clock.install()
  await open(page)
  // The frames are loaded first.
  await page.clock.runFor(700)
  await expect(page.locator('.hero .dots canvas')).toBeVisible()
  await button(page, 'Send money').click()
  await expect(page.getByLabel('Recipient handle')).toBeVisible()
  await page.clock.runFor(100)
  const behind = await draws()
  expect(behind).toBeGreaterThan(0)
  await page.clock.runFor(2000)
  expect(await draws()).toBe(behind)
})

test('UX-03d: reduced motion shows a still cover', async ({ page }) => {
  const draws = await countDraws(page)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.clock.install()
  await open(page)
  await expect(page.locator('.hero .dots canvas')).toBeVisible()
  await page.clock.runFor(300)
  const still = await draws()
  expect(still).toBeGreaterThan(0)
  await page.clock.runFor(5000)
  expect(await draws()).toBe(still)
  // One frame for the picture and at most a few for its first layout.
  expect(still).toBeLessThan(6)
})

for (const [name, spoil] of [
  ['no WebGL', () => {
    const real = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function (this: HTMLCanvasElement, kind: string, ...rest: unknown[]) {
      return kind === 'webgl2' ? null : Reflect.apply(real, this, [kind, ...rest])
    } as typeof real
  }],
  ['a graphics card that gives up', () => {
    const real = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function (this: HTMLCanvasElement, kind: string, ...rest: unknown[]) {
      const context: unknown = Reflect.apply(real, this, [kind, ...rest])
      if (context instanceof WebGL2RenderingContext) setTimeout(() => context.getExtension('WEBGL_lose_context')?.loseContext(), 50)
      return context
    } as typeof real
  }],
] as const) {
  test(`UX-03d: with ${name} a still picture stays and the wallet works`, async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', error => errors.push(error.message))
    await page.addInitScript(spoil)
    const api = await open(page)
    await expect(page.locator('.hero .dots')).toBeAttached()
    await expect(page.locator('.hero .dots canvas')).toHaveCount(0)
    await expect(page.locator('.hero img.art')).toBeVisible()
    await fillTransfer(page)
    await button(page, 'Review transfer').click()
    await enterPin(page)
    await button(page, 'Send 120,000 VND').click()
    await expect(heading(page, 'Transfer recorded')).toBeVisible()
    await expect(burst(page)).toHaveCount(1)
    expect(api.posts).toBe(1)
    expect(errors).toEqual([])
  })
}

// Keeps every text the balance ever had, and what moved inside it.
async function watchBalance(page: Page) {
  await page.evaluate(() => {
    const target = window as unknown as { texts: string[]; rolls: number; marks: string[] }
    Object.assign(target, { texts: [], rolls: 0, marks: [] })
    const read = () => {
      const output = document.querySelector('output')
      if (!output) return
      target.texts.push(output.textContent ?? '')
      target.marks.push(output.innerHTML)
    }
    new MutationObserver(read).observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })
    const animate = Element.prototype.animate
    Element.prototype.animate = function (...values) {
      if (this.closest('output')) target.rolls++
      return animate.apply(this, values)
    }
  })
  return () => page.evaluate(() => {
    const { texts, rolls, marks } = window as unknown as { texts: string[]; rolls: number; marks: string[] }
    return { texts: [...new Set(texts)], rolls, marks }
  })
}

test('UX-03e: the balance rolls to the new figure and never shows another one', async ({ page }) => {
  await open(page)
  const seen = await watchBalance(page)
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await expect(balance(page)).toHaveText('760,000 VND')
  expect((await seen()).rolls, 'It rolled behind the receipt, where nobody sees it').toBe(0)
  await button(page, 'Done').click()
  await expect.poll(async () => (await seen()).rolls).toBeGreaterThan(0)
  await page.waitForTimeout(1200)
  expect((await seen()).texts.filter(text => !['880,000 VND', 'Loading…', '760,000 VND'].includes(text))).toEqual([])
  await expect(balance(page)).toHaveText('760,000 VND')
})

test('UX-03e: a hidden balance changes without moving or leaving a figure', async ({ page }) => {
  const api = await open(page)
  await button(page, 'Hide balance').click()
  const seen = await watchBalance(page)
  api.wallet.balance = '1000000'
  api.wallet.items.shift()
  await button(page, 'Refresh').click()
  await expect(page.locator('main .tx')).toHaveCount(1)
  await page.waitForTimeout(300)
  const { rolls, texts, marks } = await seen()
  expect(rolls).toBe(0)
  expect(texts.filter(text => /\d/.test(text))).toEqual([])
  expect(marks.filter(mark => /\d{3}/.test(mark))).toEqual([])
  // Showing it again is not a movement of money.
  await button(page, 'Hide balance').click()
  await expect(balance(page)).toHaveText('1,000,000 VND')
  expect((await seen()).rolls).toBe(0)
})

test('UX-03f: only a recorded transfer is celebrated', async ({ page }) => {
  const api = await open(page)
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page, '111222')
  await button(page, 'Send 120,000 VND').click()
  await expect(page.getByText(/Wrong PIN/)).toBeVisible()
  await expect(burst(page)).toHaveCount(0)

  api.loseReply = true
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(heading(page, 'Outcome unknown')).toBeVisible()
  await expect(burst(page)).toHaveCount(0)
  await button(page, 'Check again').click()
  await expect(heading(page, 'Transfer recorded')).toBeVisible()
  await expect(burst(page)).toHaveCount(1)
  await button(page, 'Done').click()

  // The receipt of an old transfer is a record, not an event.
  await page.locator('main .tx').first().click()
  await expect(heading(page, 'Money sent')).toBeVisible()
  await expect(burst(page)).toHaveCount(0)
})

test('UX-03f: a declined transfer is not celebrated', async ({ page }) => {
  const api = await open(page)
  api.outcome = 'insufficient_funds'
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page)
  await button(page, 'Send 120,000 VND').click()
  await expect(heading(page, 'Transfer declined')).toBeVisible()
  await expect(burst(page)).toHaveCount(0)
})

test('UX-03f: a prepared transfer that ended is not celebrated', async ({ page }) => {
  await open(page)
  const id = randomUUID()
  const intent = {
    id, key: randomUUID() as string | null, state: 'awaiting', reason: null, preparedBy: 'Claude', total: '50000', currency: 'VND',
    lines: [{ to: 'binh', amount: '50000', lastPaidAt: '2026-01-03T11:28:00Z' }], transactionIds: [],
    createdAt: new Date().toISOString(), expiresAt: new Date(Date.now() + 1_800_000).toISOString(),
  }
  await page.route('**/v1/intent?*', route => route.fulfill({ json: intent }))
  await page.route('**/v1/receipt', route => route.fulfill({ status: 404, json: { error: 'unresolved' } }))
  await page.route('**/v1/transfers', route => {
    Object.assign(intent, { state: 'expired', key: null })
    return route.fulfill({ status: 403, json: { error: 'intent_closed' } })
  })
  await page.evaluate(id => { location.hash = '#intent=' + id }, id)
  await expect(heading(page, 'Review prepared transfer')).toBeVisible()
  await enterPin(page)
  await button(page, 'Send 50,000 VND').click()
  await expect(heading(page, 'Nothing was paid')).toBeVisible()
  await expect(burst(page)).toHaveCount(0)
})

// The brightest twentieth of the pixels behind each text decides, with the text itself removed.
async function contrast(page: Page, selector: string) {
  const box = await page.locator(selector).first().boundingBox()
  if (!box) throw new Error('Nothing to measure at ' + selector)
  const style = await page.addStyleTag({ content: `.heroUI *, .accessArt * { color: transparent !important; text-shadow: none !important;
    -webkit-text-stroke-color: transparent !important; transition: none !important }` })
  const image = (await page.screenshot({ clip: box })).toString('base64')
  await style.evaluate(element => (element as Element).remove())
  return page.evaluate(async source => {
    const picture = new Image()
    picture.src = 'data:image/png;base64,' + source
    await picture.decode()
    const canvas = document.createElement('canvas')
    canvas.width = picture.width
    canvas.height = picture.height
    const pen = canvas.getContext('2d')
    if (!pen) throw new Error('No canvas')
    pen.drawImage(picture, 0, 0)
    const { data } = pen.getImageData(0, 0, canvas.width, canvas.height)
    const linear = (value: number) => value <= .04045 ? value / 12.92 : ((value + .055) / 1.055) ** 2.4
    const light: number[] = []
    for (let at = 0; at < data.length; at += 4) {
      light.push(.2126 * linear((data[at] ?? 0) / 255) + .7152 * linear((data[at + 1] ?? 0) / 255) + .0722 * linear((data[at + 2] ?? 0) / 255))
    }
    light.sort((a, b) => a - b)
    return 1.05 / ((light[Math.floor(light.length * .95)] ?? 1) + .05)
  }, image)
}

for (const [width, height] of [[1440, 900], [390, 844]] as const) {
  test(`UX-03g: text on every cover is readable at ${width}px`, async ({ page }) => {
    const draws = await countDraws(page)
    await page.setViewportSize({ width, height })
    await page.clock.install()
    const poor: string[] = []
    for (const cover of ['bloom', 'butterfly', 'pegasus']) {
      await page.addInitScript(cover => localStorage.setItem('nexxo:appearance', JSON.stringify({ dark: false, cover })), cover)
      if (cover === 'bloom') await open(page)
      else await page.reload()
      await expect(balance(page)).toHaveText('880,000 VND')
      for (const time of [900, 5000]) {
        await page.clock.runFor(time)
        for (const [selector, least] of [['.money', 3], ['.label h1', 4.5], ['.currency', 4.5], ['.hero .handle .ell', 4.5]] as const) {
          const ratio = await contrast(page, selector)
          if (ratio < least) poor.push(`${cover} ${time}ms ${selector} ${ratio.toFixed(2)} < ${least}`)
        }
      }
      expect(await draws(), 'Nothing was drawn').toBeGreaterThan(0)
    }
    expect(poor).toEqual([])
  })
}

for (const [width, height] of [[1440, 900], [900, 1000], [390, 844]] as const) {
  test(`UX-05: the flight before signing in never ends and leaves its words readable at ${width}px`, async ({ page }) => {
    const draws = await countDraws(page)
    await page.setViewportSize({ width, height })
    await page.clock.install()
    await mockApi(page)
    await page.goto('/')
    await expect(heading(page, 'Welcome back')).toBeVisible()
    await expect(page.locator('.accessArt .dots canvas')).toBeVisible()
    const poor: string[] = []
    for (const time of [900, 1300]) {
      await page.clock.runFor(time)
      for (const [selector, least] of [['.artWords', 3], ...(width > 740 ? [['.artNotes', 4.5] as const] : [])] as const) {
        const ratio = await contrast(page, selector)
        if (ratio < least) poor.push(`${time}ms ${selector} ${ratio.toFixed(2)} < ${least}`)
      }
    }
    expect(poor).toEqual([])
    await page.clock.runFor(20_000)
    const later = await draws()
    await page.clock.runFor(1000)
    expect(await draws(), 'The flight stopped').toBeGreaterThan(later + 20)
  })
}
