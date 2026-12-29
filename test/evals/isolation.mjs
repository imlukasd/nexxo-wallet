// nexxo-fp: 686c4e8d
import { randomUUID } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'

const { chromium, expect } = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
const [, , port, container] = process.argv
const origin = 'http://localhost:' + port
const write = { Origin: origin, 'X-Wallet-Request': '1' }
const pin = '482915'
let step = 'start'
let browser

// Raw sends and their legs, including denials and unrelated accounts.
function rows() {
  const sql = `SELECT count(*) FILTER (WHERE kind='send'),
    (SELECT count(*) FROM app.postings WHERE entry_id IN
      (SELECT id FROM app.decisions WHERE kind='send'))
    FROM app.decisions;`
  const out = execFileSync('docker', ['exec', '-i', container, 'psql', '-h', '/tmp', '-d', 'flow',
    '-XqAt', '-v', 'ON_ERROR_STOP=1'], { input: sql, encoding: 'utf8', stdio: 'pipe' })
  return out.trim().split('|').map(Number)
}

// Never dump requests, passwords, receipts or browser state on assertion errors.
async function run() {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  const shared = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await shared.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  const people = {}
  step = 'signup'
  for (const handle of ['dana', 'emil', 'fay']) {
    const creds = { handle, password: randomUUID() }
    const own = await browser.newContext({ baseURL: origin })
    // The offer to watch the film would cover the page after 15 seconds.
    await own.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
    const res = await own.request.post('/v1/signup', { data: creds, headers: write })
    expect(res.status()).toBe(201)
    people[handle] = { creds, own, id: (await res.json()).user.id }
    const saved = await own.request.post('/v1/pin', { data: { password: creds.password, pin }, headers: { ...write, 'X-Actor-ID': people[handle].id } })
    expect(saved.status()).toBe(204)
  }
  const { dana, emil, fay } = people
  // Replaces the cookie shared by all tabs of this context without a focus event.
  async function signIn(who) {
    const res = await shared.request.post('/v1/login', { data: who.creds, headers: write })
    expect(res.status()).toBe(200)
    expect((await res.json()).user.id).toBe(who.id)
  }
  const send = (who, key, data) => who.own.request.post('/v1/transfers', {
    headers: { ...write, 'X-Actor-ID': who.id, 'Idempotency-Key': key }, data,
  })
  async function balances(...want) {
    const got = []
    for (const who of [dana, emil, fay]) {
      const res = await who.own.request.get('/v1/wallet', { headers: { 'X-Actor-ID': who.id } })
      expect(res.status()).toBe(200)
      got.push((await res.json()).balance)
    }
    expect(got).toEqual(want)
  }
  step = 'distinct balances'
  expect((await send(dana, randomUUID(), { to: 'emil', amount: '120000', pin })).status()).toBe(201)
  await balances('880000', '1120000', '1000000')
  const before = rows()

  const page = await shared.newPage()
  page.setDefaultTimeout(10000)
  const posts = []
  page.on('request', r => { if (r.url() === origin + '/v1/transfers') posts.push(r) })
  const button = name => page.getByRole('button', { name, exact: true })
  const danaBalance = page.getByText(/(?<![\d,.])880[,.]000/).filter({ visible: true })
  async function review() {
    await signIn(dana)
    await page.goto('/')
    await expect(danaBalance.first()).toBeVisible()
    await button('Send money').click()
    await page.getByLabel('Recipient handle').fill('fay')
    await page.getByLabel('Recipient handle').press('Enter')
    await page.getByLabel('Amount in VND').fill('50000')
    await button('Review transfer').click()
    await expect(button('Send 50,000 VND')).toBeVisible()
  }

  step = 'focus after another tab signs in'
  await review()
  const second = await shared.newPage()
  await second.goto('/')
  await signIn(emil)
  await second.close()
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(button('Send 50,000 VND')).toBeHidden()
  await expect(danaBalance).toHaveCount(0)
  expect(posts).toHaveLength(0)
  expect(rows()).toEqual(before)

  step = 'confirm a stale draft without focus'
  await review()
  await page.getByLabel('Transfer PIN', { exact: true }).fill(pin)
  await signIn(emil)
  const [denied] = await Promise.all([
    page.waitForResponse(r => r.url() === origin + '/v1/transfers'),
    button('Send 50,000 VND').click(),
  ])
  const key = await denied.request().headerValue('idempotency-key')
  expect(await denied.request().headerValue('x-actor-id')).toBe(dana.id)
  expect(denied.request().postDataJSON()).toEqual({ to: 'fay', amount: '50000', pin })
  expect(denied.status()).toBe(403)
  expect(await denied.json()).toEqual({ error: 'forbidden' })
  await expect(danaBalance).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toHaveCount(0)
  expect(rows()).toEqual(before)
  await balances('880000', '1120000', '1000000')

  step = 'reload as the other user and return'
  await page.reload()
  await expect(page.getByText(/1[,.]120[,.]000/).first()).toBeVisible()
  await expect(danaBalance).toHaveCount(0)
  await signIn(dana)
  await page.reload()
  await page.waitForLoadState('networkidle')
  expect(posts).toHaveLength(1)
  expect(rows()).toEqual(before)

  step = 'same intent from the original actor'
  const accepted = await send(dana, key, { to: 'fay', amount: '50000', pin })
  expect(accepted.status()).toBe(201)
  expect(await accepted.json()).toMatchObject({ actorId: dana.id, key, to: 'fay', amount: '50000', outcome: 'posted' })
  expect(rows()).toEqual([before[0] + 1, before[1] + 2])
  await balances('830000', '1120000', '1050000')
  console.log('PASS AUTH-03 browser: focus hid the draft, stale confirm got 403, no extra send, original actor settled once')
}

try {
  await run()
} catch (err) {
  const line = err.stack?.match(/isolation\.mjs:(\d+:\d+)/)?.[1]
  console.error('FAIL AUTH-03 browser at ' + step + ' (isolation.mjs:' + (line ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
}
