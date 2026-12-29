// nexxo-fp: 1d317674
import { expect, test, type Page } from '@playwright/test'
import { alice, mockApi } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })

// A frame that still grows takes the button away from the pointer, and the click is lost.
test('UX-03: a screen that needs more room has its buttons in place at once', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  await page.goto('/')
  await page.getByRole('button', { name: 'alice Demo account' }).click()
  await button(page, 'Transfer PIN').click()
  await expect(page.getByRole('heading', { name: 'Transfer PIN', exact: true })).toBeVisible()
  await page.waitForTimeout(500)

  const frames = await page.evaluate(async () => {
    const dialog = document.querySelector('dialog')
    const back = document.querySelector<HTMLElement>('dialog [aria-label="Back"]')
    if (!dialog || !back) return []
    const measure = () => ({ top: dialog.offsetTop, height: dialog.offsetHeight })
    const seen = [measure()]
    back.click()
    const end = performance.now() + 700
    while (performance.now() < end) {
      await new Promise(requestAnimationFrame)
      const frame = measure()
      if (seen.at(-1)?.height !== frame.height || seen.at(-1)?.top !== frame.top) seen.push(frame)
    }
    return seen
  })
  await expect(page.getByRole('heading', { name: 'Your account', exact: true })).toBeVisible()
  expect(frames, 'One place before and one after').toHaveLength(2)
  expect(frames[1]?.height).toBeGreaterThan((frames[0]?.height ?? 0) + 20)
})
