// nexxo-fp: 0d356a6e
import { expect, test, type Page } from '@playwright/test'
import { alice, enterPin, fillTransfer, mockApi, openAccount, pin } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const offer = (page: Page) => page.getByRole('dialog', { name: 'Now you can just ask your wallet' })
const card = (page: Page) => page.getByRole('complementary', { name: 'AI assistant' })
const film = (page: Page) => page.getByRole('dialog', { name: 'Try it with your own wallet' })

async function open(page: Page, endpoint: string | null = 'http://localhost:8082/mcp') {
  const api = await mockApi(page, { intro: true })
  api.user = alice
  await page.route('**/v1/agent-tokens', route => route.fulfill({ json: { endpoint, items: [] } }))
  await page.clock.install()
  await page.goto('/')
  await expect(button(page, 'Send money')).toBeVisible()
  return api
}

test('INTRO-01: the offer appears after 15 seconds and leads through the film to connecting', async ({ page }) => {
  const films: string[] = []
  page.on('request', request => { if (/\/assistant-[\w-]{8}\.mp4$/.test(request.url())) films.push(request.url()) })
  await open(page)
  await page.clock.runFor(13_000)
  await expect(offer(page)).toHaveCount(0)
  await page.clock.runFor(3000)
  await expect(offer(page)).toBeVisible()
  // The large file waits for the click.
  expect(films).toEqual([])
  await button(page, 'See how it works').click()
  await expect(film(page).locator('video')).toBeVisible()
  await expect.poll(() => films.length).toBeGreaterThan(0)
  // Chrome, Safari, Edge and Firefox play H.264. The Chromium of Playwright comes without it.
  if (await page.evaluate(() => document.createElement('video').canPlayType('video/mp4; codecs="avc1.640028"') !== '')) {
    await expect.poll(() => film(page).locator('video').evaluate((video: HTMLVideoElement) => video.videoWidth)).toBe(1920)
    await expect.poll(() => film(page).locator('video').evaluate((video: HTMLVideoElement) => video.currentTime)).toBeGreaterThan(0)
  } else await expect(film(page)).toContainText('could not be played')
  await button(page, 'Connect Claude').click()
  await expect(film(page)).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Connect an AI assistant' })).toBeVisible()
  await button(page, 'Watch the video').click()
  await expect(film(page)).toBeVisible()
})

for (const how of ['Not now', 'Close', 'Escape']) test(`INTRO-02: ${how} ends the offer for this browser`, async ({ page }) => {
  await open(page)
  await page.clock.runFor(16_000)
  await expect(offer(page)).toBeVisible()
  if (how === 'Escape') await page.keyboard.press('Escape')
  else await button(page, how).click()
  await expect(offer(page)).toHaveCount(0)
  await page.reload()
  await expect(button(page, 'Send money')).toBeVisible()
  await page.clock.runFor(30_000)
  await expect(offer(page)).toHaveCount(0)
  // From now on a small card asks instead. It leaves the page usable.
  await expect(card(page)).toBeVisible()
  await button(page, 'Send money').click()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

test('INTRO-06: the card opens the film on every visit until it is turned off', async ({ page }) => {
  await page.addInitScript(() => { if (localStorage.getItem('nexxo:intro') === null) localStorage.setItem('nexxo:intro', 'seen') })
  await open(page)
  await card(page).getByRole('button', { name: /Watch the video/ }).click()
  await expect(film(page)).toBeVisible()
  await film(page).getByRole('button', { name: 'Close', exact: true }).first().click()
  await expect(card(page)).toHaveCount(0)
  await page.reload()
  await expect(card(page)).toBeVisible()
  await button(page, 'Do not show again').click()
  await expect(card(page)).toHaveCount(0)
  await expect(page.locator('h1')).toBeFocused()
  await page.reload()
  await expect(button(page, 'Send money')).toBeVisible()
  await page.clock.runFor(30_000)
  await expect(card(page)).toHaveCount(0)
  await expect(offer(page)).toHaveCount(0)
  // The film stays in the account, and watching it there does not bring the card back.
  await openAccount(page, 'alice')
  await button(page, 'Connect an AI assistant').click()
  await button(page, 'Watch the video').click()
  await film(page).getByRole('button', { name: 'Close', exact: true }).first().click()
  await page.reload()
  await expect(button(page, 'Send money')).toBeVisible()
  await expect(card(page)).toHaveCount(0)
})

test('INTRO-06: the card stays inside a small screen and below its menu', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  await page.setViewportSize({ width: 320, height: 640 })
  await open(page)
  await expect(card(page)).toBeInViewport({ ratio: 1 })
  expect(await card(page).evaluate(node => node.getBoundingClientRect().height)).toBeLessThan(110)
  await page.setViewportSize({ width: 1280, height: 800 })
  expect(await card(page).evaluate(node => node.getBoundingClientRect().height)).toBeLessThan(110)
  await page.setViewportSize({ width: 320, height: 640 })
  await button(page, 'Open menu').click()
  await expect(card(page)).toHaveCount(0)
})

test('INTRO-03: it appears over a payment, chooses nothing by itself and gives the payment back', async ({ page }) => {
  const api = await open(page)
  await fillTransfer(page)
  await button(page, 'Review transfer').click()
  await enterPin(page, pin.slice(0, 3))
  await page.clock.runFor(16_000)
  await expect(offer(page)).toBeVisible()
  // The keys of somebody who is still typing reach neither the payment nor a button.
  await page.keyboard.type('915')
  await page.keyboard.press('Enter')
  await expect(offer(page)).toBeVisible()
  expect(api.posts).toBe(0)
  await button(page, 'See how it works').click()
  await expect(film(page)).toContainText('when you are done with this payment')
  await button(page, 'Connect Claude').click()
  const field = page.getByLabel('Transfer PIN', { exact: true })
  await expect(field).toHaveValue(pin.slice(0, 3))
  await expect(field).toBeFocused()
  await enterPin(page)
  await page.getByRole('button', { name: /^Send 120,000/ }).click()
  await expect(page.getByRole('dialog', { name: 'Transfer receipt' })).toBeVisible()
  expect(api.posts).toBe(1)
  await button(page, 'Done').click()
  await expect(page.getByRole('heading', { name: 'Connect an AI assistant' })).toBeVisible()
})

test('INTRO-04: a server without assistants offers nothing', async ({ page }) => {
  await open(page, null)
  await page.clock.runFor(30_000)
  await expect(offer(page)).toHaveCount(0)
})

test('INTRO-05: both screens fit small and large windows, and reduced motion shows a still', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await open(page)
  await page.clock.runFor(16_000)
  await expect(offer(page).locator('video')).toHaveCount(0)
  const sizes = [[320, 640], [390, 844], [844, 390], [1440, 900]] as const
  const fits = async (name: string, action: string) => {
    for (const [width, height] of sizes) {
      await page.setViewportSize({ width, height })
      await button(page, action).scrollIntoViewIfNeeded()
      await expect(button(page, action), `${name} at ${width}px`).toBeInViewport({ ratio: 1 })
      expect(await page.locator('dialog.promo').evaluate(node => node.scrollWidth <= node.clientWidth), `${name} at ${width}px`).toBe(true)
      // On a phone it fills the width, like every other dialog.
      if (width < 520) expect(await page.locator('dialog.promo').evaluate(node => node.getBoundingClientRect().width)).toBe(await page.evaluate(() => document.documentElement.clientWidth))
    }
  }
  await fits('offer', 'See how it works')
  await button(page, 'See how it works').click()
  await fits('film', 'Connect Claude')
})
