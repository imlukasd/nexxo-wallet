// nexxo-fp: de6ed9c6
import { expect, test, type Page } from '@playwright/test'
import { alice, mockApi } from './fixture.ts'

// OAUTH-03: the page where the user decides about an assistant that wants to sign in.
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const password = (page: Page) => page.getByLabel('Password', { exact: true })
const prepare = (page: Page) => page.getByRole('checkbox', { name: /prepare transfers/ })
const passphrase = 'synthetic demo passphrase'
const query = 'response_type=code&client_id=https%3A%2F%2Fclaude.ai%2Foauth%2Fclaude-code-client-metadata&state=s%26t&scope=wallet%3Aread+transfers%3Aprepare'
const local = 'http://localhost:48549/callback'
const claudeCode = { client: 'Claude Code', host: 'localhost:48549', local: true, prepare: true, valid: true, refuseUrl: local + '?error=access_denied&state=s%26t' }
const claude = { client: 'Claude', host: 'claude.ai', local: false, prepare: true, valid: true, refuseUrl: 'https://claude.ai/api/mcp/auth_callback?error=access_denied' }

// Answers like the server. The page of the assistant only notes who arrives.
async function open(page: Page, review: object = claudeCode, signedIn = true) {
  const api = await mockApi(page)
  if (signedIn) api.user = alice
  const server = { status: 200, answer: 'approve' as 'approve' | 'lose' | 'full' | 'down', asked: [] as string[], sent: [] as unknown[], arrived: [] as string[], wallet: 0 }
  page.on('request', request => { if (new URL(request.url()).pathname === '/v1/wallet') server.wallet++ })
  await page.route('**/v1/agent-approval**', async route => {
    const request = route.request()
    const reply = (status: number, json: object) => route.fulfill({ status, json, headers: { 'Cache-Control': 'no-store' } })
    if (!api.user) return reply(401, { error: 'unauthorized' })
    expect(request.headers()['x-actor-id']).toBe(alice.id)
    if (request.method() === 'GET') {
      server.asked.push(new URL(request.url()).search.slice(1))
      return server.status === 200 ? reply(200, review) : reply(server.status, { error: server.status === 400 ? 'unknown_client' : 'unavailable' })
    }
    expect(request.headers()['x-wallet-request']).toBe('1')
    const body = request.postDataJSON()
    server.sent.push(body)
    if (body.password !== passphrase) return reply(422, { error: 'wrong_password' })
    if (server.answer === 'lose') return route.abort()
    if (server.answer === 'down') return reply(503, { error: 'unavailable' })
    if (server.answer === 'full') return reply(409, { error: 'too_many_tokens' })
    return reply(200, { redirectUrl: local + '?code=one-time&state=s%26t' })
  })
  for (const address of ['http://localhost:48549/**', 'https://claude.ai/**']) {
    await page.route(address, route => {
      server.arrived.push(route.request().url())
      return route.fulfill({ contentType: 'text/html', body: '<title>Assistant</title>' })
    })
  }
  await page.goto('/authorize?' + query)
  return server
}

test('OAUTH-03: the page says who asks, where the answer goes and what it allows', async ({ page }) => {
  const server = await open(page)
  await expect(page.getByRole('heading', { name: 'Connect Claude Code' })).toBeVisible()
  const main = page.getByRole('main')
  await expect(main).toContainText('@alice')
  await expect(main).toContainText('localhost:48549')
  await expect(main).toContainText('a program on this computer')
  await expect(main).toContainText('only if you just started this')
  await expect(main).toContainText('see your balance and your transfers')
  await expect(main).toContainText('cannot send money')
  await expect(main).toContainText('the company that runs the assistant receives')
  await expect(main).toContainText('30 days')
  await expect(prepare(page)).not.toBeChecked()
  // The server gets the request exactly as it came, and nothing of the wallet is loaded.
  expect(server.asked).toEqual([query])
  expect(server.wallet).toBe(0)
  expect(server.sent).toHaveLength(0)
})

test('OAUTH-03: a hosted assistant is no program on this computer', async ({ page }) => {
  await open(page, claude)
  await expect(page.getByRole('heading', { name: 'Connect Claude', exact: true })).toBeVisible()
  await expect(page.getByRole('main')).toContainText('claude.ai')
  await expect(page.getByRole('main')).not.toContainText('a program on this computer')
})

for (const [name, tick] of [['reading alone', false], ['reading and preparing', true]] as const) {
  test('OAUTH-03: the user allows ' + name, async ({ page }) => {
    const server = await open(page)
    if (tick) await prepare(page).check()
    await password(page).fill(passphrase)
    await password(page).press('Enter')
    await expect(page).toHaveTitle('Assistant')
    expect(server.sent).toEqual([{ request: query, password: passphrase, prepare: tick }])
    expect(server.arrived).toEqual([local + '?code=one-time&state=s%26t'])
    // Neither the password nor the code stays behind, also not for the back button.
    await page.goto('/')
    const kept = await page.evaluate(() => JSON.stringify([{ ...sessionStorage }, { ...localStorage }, history.state]))
    expect(kept).not.toContain('one-time')
    expect(kept).not.toContain(passphrase)
  })
}

test('OAUTH-03: preparing is offered only if the assistant asked for it', async ({ page }) => {
  await open(page, { ...claudeCode, prepare: false })
  await expect(password(page)).toBeVisible()
  await expect(prepare(page)).toHaveCount(0)
})

test('OAUTH-03: refusing needs no password and tells the assistant', async ({ page }) => {
  const server = await open(page)
  await button(page, 'Don’t allow').click()
  await expect(page).toHaveTitle('Assistant')
  expect(server.arrived).toEqual([claudeCode.refuseUrl])
  expect(server.sent).toHaveLength(0)
})

test('OAUTH-03: signing in first keeps the request', async ({ page }) => {
  const server = await open(page, claudeCode, false)
  await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible()
  expect(server.asked).toHaveLength(0)
  await page.getByLabel('Handle').fill('alice')
  await password(page).fill(passphrase)
  await password(page).press('Enter')
  await expect(page.getByRole('heading', { name: 'Connect Claude Code' })).toBeVisible()
  expect(server.asked).toEqual([query])
  // The password of the sign-in is not taken over.
  await expect(password(page)).toHaveValue('')
})

test('OAUTH-03: an unknown client is sent nowhere', async ({ page }) => {
  const server = await open(page, {}, false)
  server.status = 400
  await page.getByLabel('Handle').fill('alice')
  await password(page).fill(passphrase)
  await password(page).press('Enter')
  await expect(page.getByRole('alert')).toContainText('does not know')
  await expect(button(page, 'Allow')).toHaveCount(0)
  await expect(password(page)).toHaveCount(0)
  expect(server.arrived).toHaveLength(0)
  await page.getByRole('link', { name: 'Open your wallet' }).click()
  await expect(page).toHaveURL('/')
})

test('OAUTH-03: a request that cannot be accepted goes back by itself', async ({ page }) => {
  const server = await open(page, { ...claudeCode, valid: false, refuseUrl: local + '?error=invalid_target' })
  await expect(page).toHaveTitle('Assistant')
  expect(server.arrived).toEqual([local + '?error=invalid_target'])
  expect(server.sent).toHaveLength(0)
})

test('OAUTH-03: a mistake is named and connects nothing', async ({ page }) => {
  const server = await open(page)
  const alert = page.getByRole('alert')
  await prepare(page).check()
  await button(page, 'Allow').click()
  await expect(alert).toContainText('password')
  await expect(password(page)).toBeFocused()
  expect(server.sent).toHaveLength(0)
  await password(page).fill('not the passphrase')
  await button(page, 'Allow').click()
  await expect(alert).toContainText('password is not correct')
  await expect(prepare(page)).toBeChecked()
  server.answer = 'full'
  await password(page).fill(passphrase)
  await button(page, 'Allow').click()
  await expect(alert).toContainText('5 connections')
  for (const answer of ['lose', 'down'] as const) {
    server.answer = answer
    await button(page, 'Allow').click()
    // Without a code the assistant has nothing, so trying again is safe.
    await expect(alert).toContainText('Nothing is connected')
  }
  expect(server.arrived).toHaveLength(0)
  server.answer = 'approve'
  await button(page, 'Allow').click()
  await expect(page).toHaveTitle('Assistant')
})

test('OAUTH-03: two clicks ask once', async ({ page }) => {
  const server = await open(page)
  await password(page).fill(passphrase)
  await button(page, 'Allow').dblclick()
  await expect(page).toHaveTitle('Assistant')
  expect(server.sent).toHaveLength(1)
})

test('OAUTH-03: a server that does not answer can be asked again', async ({ page }) => {
  const server = await open(page, claudeCode, false)
  server.status = 503
  await page.getByLabel('Handle').fill('alice')
  await password(page).fill(passphrase)
  await password(page).press('Enter')
  await expect(page.getByRole('alert')).toBeVisible()
  server.status = 200
  await button(page, 'Try again').click()
  await expect(page.getByRole('heading', { name: 'Connect Claude Code' })).toBeVisible()
})

test('OAUTH-03: the page works with a keyboard and fits 320px', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  const server = await open(page)
  await expect(button(page, 'Allow')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true)
  await prepare(page).focus()
  await page.keyboard.press('Space')
  await expect(prepare(page)).toBeChecked()
  await page.keyboard.press('Tab')
  await expect(password(page)).toBeFocused()
  await page.keyboard.type(passphrase)
  await page.keyboard.press('Tab')
  await expect(button(page, 'Allow')).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveTitle('Assistant')
  expect(server.sent).toHaveLength(1)
})
