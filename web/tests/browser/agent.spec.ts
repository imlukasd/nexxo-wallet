// nexxo-fp: 6dfca460
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { alice, mockApi, openAccount } from './fixture.ts'

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true })
const title = 'Connect an AI assistant'
const address = 'http://localhost:8082/mcp'
const token = 'nxw_' + 'Ab3-_'.repeat(8) + 'xyz'
const passphrase = 'synthetic demo passphrase'

type Connection = { id: string; name: string; createdAt: string; expiresAt: string; lastUsedAt: string | null; canPrepare: boolean }
const connection = (name: string, lastUsedAt: string | null = null, canPrepare = true): Connection =>
  ({ id: randomUUID(), name, createdAt: '2026-12-01T03:00:00Z', expiresAt: '2026-12-31T03:00:00Z', lastUsedAt, canPrepare })

// Answers like the server: a wrong password changes nothing, and only the reply to the creation has the token.
async function open(page: Page, items: Connection[] = [], endpoint: string | null = address) {
  const api = await mockApi(page)
  api.user = alice
  const server = { items, endpoint, loseReply: false, failList: false, sent: [] as unknown[] }
  await page.route('**/v1/agent-tokens**', async route => {
    const request = route.request()
    expect(request.url()).not.toContain(token)
    expect(request.headers()['x-actor-id']).toBe(alice.id)
    const reply = (status: number, json?: object) => route.fulfill({ status, json, headers: { 'Cache-Control': 'no-store' } })
    if (request.method() === 'GET') return server.failList ? reply(503, { error: 'unavailable' }) : reply(200, { endpoint: server.endpoint, items: server.items })
    expect(request.headers()['x-wallet-request']).toBe('1')
    const body = request.postDataJSON()
    server.sent.push(body)
    if (request.url().endsWith('/revoke')) {
      server.items = server.items.filter(item => item.id !== body.id)
      return reply(204)
    }
    if (body.password !== passphrase) return reply(422, { error: 'wrong_password' })
    if (server.items.length === 5) return reply(409, { error: 'too_many_tokens' })
    const made = connection(body.name)
    server.items = [...server.items, made]
    return server.loseReply ? route.abort() : reply(201, { ...made, token })
  })
  await page.goto('/')
  await openAccount(page, 'alice')
  await button(page, title).click()
  await expect(page.getByRole('heading', { name: title })).toBeVisible()
  return server
}
async function create(page: Page, name = 'Claude', password = passphrase) {
  await field(page, 'Name').fill(name)
  await field(page, 'Password').fill(password)
  await button(page, 'Create connection').click()
}
const panel = (page: Page) => page.getByRole('dialog')

test('AGENT-03: the page says what an assistant sees before anything is created', async ({ page }) => {
  await open(page)
  await expect(panel(page)).toContainText('see your balance and your transfers')
  await expect(panel(page)).toContainText('prepare transfers, which only you can confirm with your PIN')
  await expect(panel(page)).toContainText('cannot send money')
  await expect(panel(page)).toContainText('the company that runs the assistant receives')
  await expect(panel(page)).toContainText('30 days')
})

test('AGENT-03: a token is shown once, can be copied and is kept nowhere', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const server = await open(page)
  await create(page)
  await expect(field(page, 'Address')).toHaveValue(address)
  await expect(field(page, 'Token')).toHaveValue(token)
  await expect(panel(page)).toContainText('only time')
  await expect(panel(page)).toContainText('read your wallet and prepare transfers')
  expect(server.sent).toEqual([{ password: passphrase, name: 'Claude' }])
  await button(page, 'Copy token').click()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(token)
  await button(page, 'Copy address').click()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(address)
  const kept = () => page.evaluate(() => JSON.stringify([{ ...sessionStorage }, { ...localStorage }, location.href, history.state]))
  expect(await kept()).not.toContain('nxw_')

  await button(page, 'Done').click()
  await expect(field(page, 'Token')).toHaveCount(0)
  await expect(panel(page).getByRole('listitem')).toContainText('Claude')
  await expect(field(page, 'Password')).toHaveValue('')
  // Closing the panel instead of pressing Done forgets it as well.
  await create(page, 'Second')
  await expect(field(page, 'Token')).toHaveValue(token)
  await button(page, 'Close').click()
  await openAccount(page, 'alice')
  await button(page, title).click()
  await expect(panel(page).getByRole('listitem')).toHaveCount(2)
  await expect(field(page, 'Token')).toHaveCount(0)
  expect(await page.content()).not.toContain('nxw_')
})

test('AGENT-03: a mistake is named and creates nothing', async ({ page }) => {
  const server = await open(page)
  const alert = panel(page).getByRole('alert')
  await create(page, '')
  await expect(alert).toContainText('name')
  await expect(field(page, 'Name')).toBeFocused()
  await create(page, 'Claude', '')
  await expect(alert).toContainText('password')
  expect(server.sent).toHaveLength(0)
  await create(page, 'Claude', 'not the passphrase')
  await expect(alert).toContainText('password is not correct')
  await expect(field(page, 'Name')).toHaveValue('Claude')
  await expect(panel(page).getByRole('listitem')).toHaveCount(0)
  await expect(field(page, 'Token')).toHaveCount(0)
})

test('OAUTH-03: the list says what each connection may do', async ({ page }) => {
  await open(page, [connection('Claude'), connection('Claude Code', null, false)])
  const rows = panel(page).getByRole('listitem')
  await expect(rows.nth(0)).toContainText('Reads and prepares transfers')
  await expect(rows.nth(1)).toContainText('Reads only')
  await expect(panel(page)).toContainText('without a token')
})

test('AGENT-03: a connection can be ended, and five are the limit', async ({ page }) => {
  const server = await open(page, [connection('Claude', '2026-12-27T02:00:00Z'), ...['b', 'c', 'd', 'e'].map(name => connection(name))])
  const rows = panel(page).getByRole('listitem')
  await expect(rows.first()).toContainText('Last used')
  await expect(rows.nth(1)).toContainText('Never used')
  await create(page, 'Sixth')
  await expect(panel(page).getByRole('alert')).toContainText('5 connections')
  const id = server.items[0]?.id
  await button(page, 'Disconnect Claude').click()
  await expect(rows).toHaveCount(4)
  expect(server.sent.at(-1)).toEqual({ id })
  // The focus does not fall out of the dialog together with the button.
  expect(await page.evaluate(() => document.activeElement?.closest('dialog') !== null)).toBe(true)
})

test('AGENT-03: a lost reply is not called a failure, and the unknown connection can be ended', async ({ page }) => {
  const server = await open(page)
  server.loseReply = true
  await create(page)
  await expect(panel(page).getByRole('alert')).toContainText('may have been created')
  await expect(panel(page).getByRole('listitem')).toContainText('Claude')
  await expect(field(page, 'Token')).toHaveCount(0)
  await button(page, 'Disconnect Claude').click()
  await expect(panel(page).getByRole('listitem')).toHaveCount(0)
})

test('AGENT-03: an unavailable list or feature is said plainly', async ({ page }) => {
  await open(page, [], null)
  await expect(panel(page)).toContainText('not available on this server')
  await expect(button(page, 'Create connection')).toHaveCount(0)
  await page.unrouteAll()
  const server = await open(page, [connection('Claude')])
  server.failList = true
  await button(page, 'Back').click()
  await button(page, title).click()
  await expect(panel(page).getByRole('alert')).toContainText('could not load')
  await expect(panel(page)).not.toContainText('No connections')
})

test('AGENT-03: the panel fits a 320px screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  const api = await mockApi(page)
  api.user = alice
  await page.route('**/v1/agent-tokens**', route => route.request().method() === 'GET' ?
    route.fulfill({ json: { endpoint: address, items: [connection('A name with exactly forty characters 123')] } }) :
    route.fulfill({ status: 201, json: { ...connection('Claude'), token } }))
  await page.goto('/')
  await button(page, 'Account').click()
  await button(page, title).click()
  const fits = () => panel(page).evaluate(node => [node, ...node.querySelectorAll('*')].every(item => item.scrollWidth <= item.clientWidth + 1 ||
    item instanceof HTMLInputElement || getComputedStyle(item).display === 'inline' || getComputedStyle(item).textOverflow === 'ellipsis' || item instanceof SVGElement))
  await expect(button(page, 'Create connection')).toBeVisible()
  expect(await fits()).toBe(true)
  await create(page)
  await expect(field(page, 'Token')).toBeVisible()
  expect(await fits()).toBe(true)
})
