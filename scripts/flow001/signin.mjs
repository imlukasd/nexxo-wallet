// nexxo-fp: 91b2cc0d
// OAUTH-03 on the real server: an assistant with nothing but the address of /mcp sends the user to the wallet, gets a code on a
// loopback port and works until the user disconnects it. Written from the MCP specification and from what Claude Code sent.
import { execFileSync } from 'node:child_process'
import { createHash, randomBytes, randomUUID } from 'node:crypto'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'

const { chromium, expect } = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
const [, , port, container] = process.argv
const origin = 'http://localhost:' + port
const write = { Origin: origin, 'X-Wallet-Request': '1' }
let step = 'start browser'
let browser
let listener

// Never include SQL, codes, tokens or request bodies in failures.
const sql = input => execFileSync('docker', ['exec', '-i', container, 'psql', '-h', '/tmp', '-d', 'flow',
  '-XqAt', '-v', 'ON_ERROR_STOP=1'], { input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim()
const button = (page, name) => page.getByRole('button', { name, exact: true })
const field = (page, name) => page.getByLabel(name, { exact: true })

async function run() {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  const password = randomUUID()
  const outside = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await outside.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  for (const handle of ['sign_gia', 'sign_an']) {
    step = 'sign up ' + handle
    const signUp = () => outside.request.post('/v1/signup', { data: { handle, password }, headers: write })
    let response = await signUp()
    // The scenarios before this one share the limit of 10 sign-ups a minute.
    if (response.status() === 429) {
      await new Promise(resolve => setTimeout(resolve, Number(response.headers()['retry-after']) * 1000))
      response = await signUp()
    }
    expect(response.status()).toBe(201)
  }

  step = 'find the sign-in'
  const mcp = (token, method, params = {}) => fetch(origin + '/mcp', {
    method: 'POST', body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
    headers: { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', 'Mcp-Protocol-Version': '2025-11-25', ...token && { Authorization: 'Bearer ' + token } }
  })
  const refused = await mcp('', 'tools/list')
  expect(refused.status).toBe(401)
  const [, address] = /resource_metadata="([^"]+)"/.exec(refused.headers.get('www-authenticate'))
  const door = await (await fetch(address)).json()
  const server = await (await fetch(door.authorization_servers[0] + '/.well-known/oauth-authorization-server')).json()

  let arrive
  listener = createServer((request, response) => {
    const url = new URL(request.url, 'http://localhost')
    response.setHeader('Content-Type', 'text/html')
    response.end('<title>Back at the assistant</title>')
    if (url.pathname === '/callback') arrive(Object.fromEntries(url.searchParams))
  })
  await new Promise(resolve => listener.listen(0, 'localhost', resolve))
  const redirect = `http://localhost:${listener.address().port}/callback`
  const client = 'https://claude.ai/oauth/claude-code-client-metadata'
  const attempt = () => {
    const verifier = randomBytes(32).toString('base64url')
    const state = randomUUID()
    const url = server.authorization_endpoint + '?' + new URLSearchParams({
      response_type: 'code', client_id: client, code_challenge: createHash('sha256').update(verifier).digest('base64url'),
      code_challenge_method: 'S256', redirect_uri: redirect, state, scope: door.scopes_supported.join(' '), resource: door.resource
    })
    return { verifier, state, url, arrived: new Promise(resolve => { arrive = resolve }) }
  }
  const trade = form => fetch(server.token_endpoint, { method: 'POST', body: new URLSearchParams({ ...form, client_id: client, resource: door.resource }) })
  const exchange = async ({ verifier, arrived }) => {
    const response = await trade({ grant_type: 'authorization_code', code: (await arrived).code, code_verifier: verifier, redirect_uri: redirect })
    expect(response.status).toBe(200)
    return response.json()
  }

  step = 'sign in on the way'
  const context = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await context.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  const page = await context.newPage()
  page.setDefaultTimeout(10000)
  const blocked = []
  page.on('console', message => { if (/Content Security Policy/i.test(message.text())) blocked.push(message.text()) })
  let current = attempt()
  await page.goto(current.url)
  await field(page, 'Handle').fill('sign_gia')
  await field(page, 'Password').fill(password)
  await field(page, 'Password').press('Enter')
  const ask = page.getByRole('heading', { name: 'Connect Claude Code' })
  await expect(ask).toBeVisible()

  step = 'refuse'
  await button(page, 'Don’t allow').click()
  await expect(page).toHaveTitle('Back at the assistant')
  const no = await current.arrived
  expect([no.error, no.state === current.state, no.iss, 'code' in no]).toEqual(['access_denied', true, origin, false])

  step = 'allow reading'
  current = attempt()
  await page.goto(current.url)
  await field(page, 'Password').fill(password)
  await button(page, 'Allow').click()
  await expect(page).toHaveTitle('Back at the assistant')
  const yes = await current.arrived
  expect([yes.state === current.state, yes.iss, Object.keys(yes).length]).toEqual([true, origin, 3])
  const reader = await exchange(current)
  expect(reader.scope).toBe('wallet:read')
  const tools = async token => (await (await mcp(token, 'tools/list')).json()).result.tools.length
  const call = async (token, name, args = {}) => (await (await mcp(token, 'tools/call', { name, arguments: args })).json()).result
  expect(await tools(reader.access_token)).toBe(3)
  expect((await call(reader.access_token, 'get_balance')).structuredContent.balance).toBe('1000000')

  step = 'allow preparing'
  current = attempt()
  await page.goto(current.url)
  await page.getByRole('checkbox', { name: /prepare transfers/ }).check()
  await field(page, 'Password').fill(password)
  await button(page, 'Allow').click()
  await expect(page).toHaveTitle('Back at the assistant')
  const both = await exchange(current)
  expect(await tools(both.access_token)).toBe(6)
  const prepared = await call(both.access_token, 'prepare_transfer', { lines: [{ to: 'sign_an', amount: 50000 }] })
  expect(prepared.isError ?? false).toBe(false)
  const renewed = await (await trade({ grant_type: 'refresh_token', refresh_token: both.refresh_token })).json()
  expect((await call(renewed.access_token, 'get_balance')).structuredContent.balance).toBe('1000000')

  step = 'disconnect on the page'
  await page.goto('/')
  await button(page, 'sign_gia Demo account').click()
  await button(page, 'Connect an AI assistant').click()
  const rows = page.getByRole('dialog').getByRole('listitem')
  await expect(rows).toHaveCount(2)
  await expect(rows.nth(0)).toContainText('Reads only')
  await expect(rows.nth(1)).toContainText('Reads and prepares transfers')
  await button(page, 'Disconnect Claude Code').nth(1).click()
  await expect(rows).toHaveCount(1)
  expect((await mcp(renewed.access_token, 'tools/list')).status).toBe(401)
  const gone = await trade({ grant_type: 'refresh_token', refresh_token: renewed.refresh_token })
  expect([gone.status, (await gone.json()).error]).toEqual([400, 'invalid_grant'])
  expect(await tools(reader.access_token)).toBe(3)

  step = 'read the ledger'
  expect(sql(`SELECT count(*) FROM app.decisions d JOIN app.users u ON u.id=d.debit WHERE d.kind='send' AND u.handle LIKE 'sign\\_%'`)).toBe('0')
  expect(blocked).toEqual([])
  console.log('PASS OAUTH-03 signed in through the browser, refused, read, prepared and disconnected')
}

try {
  await run()
} catch (error) {
  // Playwright errors can include input values and headers. Report only the source location.
  console.error('FAIL ' + step + ' (signin.mjs:' + (error.stack?.match(/signin\.mjs:(\d+:\d+)/)?.[1] ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
  listener?.close()
}
