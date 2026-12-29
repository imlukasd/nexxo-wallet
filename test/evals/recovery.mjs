// nexxo-fp: 03755963
import { randomUUID } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { isDeepStrictEqual } from 'node:util'

const { chromium, expect } = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
const [, , port, container] = process.argv
const origin = 'http://localhost:' + port
const write = { Origin: origin, 'X-Wallet-Request': '1' }
const pin = '482915'
let step = 'start'
let browser

// Never dump requests, passwords, receipts or browser state on assertion errors.
async function run() {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  const ui = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await ui.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  const other = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await other.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  const page = await ui.newPage()
  page.setDefaultTimeout(10000)
  step = 'signup'
  const creds = { handle: 'alice', password: randomUUID() }
  async function account(context, path, data, status) {
    const res = await context.request.post('/v1/' + path, { data, headers: write })
    expect(res.status()).toBe(status)
    return (await res.json()).user.id
  }
  const a = await account(ui, 'signup', creds, 201)
  const b = await account(other, 'signup', { handle: 'binh', password: randomUUID() }, 201)
  const saved = await ui.request.post('/v1/pin', { data: { password: creds.password, pin }, headers: { ...write, 'X-Actor-ID': a } })
  expect(saved.status()).toBe(204)
  const button = name => page.getByRole('button', { name, exact: true })
  const payload = { to: 'binh', amount: '120000' }
  let posts = 0
  let first
  let key
  step = 'withhold a committed 201'
  await page.route(origin + '/v1/transfers', async route => {
    posts++
    if (posts !== 1) return route.abort()
    const req = route.request()
    key = await req.headerValue('idempotency-key')
    if (!key || !isDeepStrictEqual(req.postDataJSON(), { ...payload, pin })) return route.abort()
    const upstream = await route.fetch({ maxRetries: 0, maxRedirects: 0 })
    if (upstream.status() === 201) first = await upstream.json()
    await route.abort('failed')
  })
  await page.goto('/')
  await button('Send money').click()
  await page.getByLabel('Recipient handle').fill(payload.to)
  await page.getByLabel('Recipient handle').press('Enter')
  await page.getByLabel('Amount in VND').fill(payload.amount)
  await button('Review transfer').click()
  await page.getByLabel('Transfer PIN', { exact: true }).fill(pin)
  await button('Send 120,000 VND').click()
  await expect(page.getByRole('heading', { name: 'Outcome unknown' })).toBeVisible()
  expect(first).toMatchObject({ actorId: a, key, ...payload, currency: 'VND', outcome: 'posted' })
  expect(first.id).toMatch(/^[a-f0-9-]{36}$/)
  step = 'same tab reload and GET receipt'
  const [lookup] = await Promise.all([
    page.waitForResponse(r => r.url() === origin + '/v1/receipt' && r.request().method() === 'GET'),
    page.reload(),
  ])
  expect(lookup.status()).toBe(200)
  expect(await lookup.request().headerValue('idempotency-key')).toBe(key)
  expect(await lookup.json()).toEqual(first)
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  await expect(page.locator('code')).toHaveText(first.id)
  expect(posts).toBe(1)

  async function verify() {
    for (const [ctx, id, balance, direction, counterparty] of [
      [ui, a, '880000', 'out', 'binh'], [other, b, '1120000', 'in', 'alice'],
    ]) {
      const wallet = await ctx.request.get('/v1/wallet', { headers: { 'X-Actor-ID': id } })
      expect(wallet.status()).toBe(200)
      const data = await wallet.json()
      expect(data).toMatchObject({ balance, currency: 'VND', next: null })
      expect(data.items).toHaveLength(2)
      expect(data.items[0]).toMatchObject({ id: first.id, direction, counterparty, amount: payload.amount })
      expect(data.items[1].direction).toBe('seed')
    }
    const sql = `SELECT count(*) FILTER (WHERE kind='send'),
      (SELECT count(*) FROM app.postings WHERE entry_id IN
        (SELECT id FROM app.decisions WHERE kind='send'))
      FROM app.decisions;`
    const rows = execFileSync('docker', ['exec', '-i', container, 'psql', '-h', '/tmp', '-d', 'flow',
      '-XqAt', '-v', 'ON_ERROR_STOP=1'], { input: sql, encoding: 'utf8', stdio: 'pipe' })
    expect(rows.trim()).toBe('1|2')
  }
  await verify()
  step = 'explicit replay before and after fresh login'
  for (const fresh of [false, true]) {
    if (fresh) expect(await account(ui, 'login', creds, 200)).toBe(a)
    const replay = await ui.request.post('/v1/transfers', {
      headers: { ...write, 'X-Actor-ID': a, 'Idempotency-Key': key }, data: payload,
    })
    expect(replay.status()).toBe(201)
    expect(await replay.json()).toEqual(first)
    await verify()
  }
  expect(posts).toBe(1)
  console.log('PASS ID-01 browser: withheld 201, GET recovery, both replays, one send, two legs, 880000 / 1120000')
}

try {
  await run()
} catch (err) {
  const line = err.stack?.match(/recovery\.mjs:(\d+:\d+)/)?.[1]
  console.error('FAIL ID-01 browser at ' + step + ' (recovery.mjs:' + (line ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
}
