// nexxo-fp: 2778f372
// Exercise the production bundle without intercepting requests or recording browser data.
import { execFileSync } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { createRequire } from 'node:module'

const { chromium, expect } = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
const [, , port, container] = process.argv
const origin = 'http://localhost:' + port
const button = (page, name) => page.getByRole('button', { name, exact: true })
const actorHeader = id => ({ 'X-Actor-ID': id })
let step = 'start browser'
let posts = 0
let blocked = 0
const pin = '482915'

// Use a separate observer. Never include SQL, cookies, request bodies or keys in failures.
function sql(input) {
  return execFileSync('docker', ['exec', '-i', container, 'psql', '-h', '/tmp', '-d', 'flow',
    '-XqAt', '-v', 'ON_ERROR_STOP=1'], { input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim()
}

async function startup({ api, page }) {
  const failures = []
  for (const [path, expected] of [['/healthz', 200], ['/readyz', 200], ['/v1/me', 401], ['/', 200]]) {
    const response = path === '/' ? await page.goto(path) : await api.get(path, { maxRedirects: 0 })
    const actual = response.status()
    if (actual !== expected) failures.push(path + ' expected ' + expected + ', got ' + actual)
  }
  if (failures.length) {
    console.error(failures.join('\n'))
    throw new Error()
  }
  const missing = await api.get('/v1/unknown', { maxRedirects: 0 })
  expect(missing.status()).toBe(404)
}

async function rollback(api) {
  step = 'failed signup rolls back provisioned credit'
  // A sequence survives rollback and proves that the fault fired after provisioning.
  sql(`
    SET ROLE wallet_owner;
    CREATE SEQUENCE app.flow_probe;
    CREATE FUNCTION app.fail_signup() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog AS $$
    BEGIN
      IF EXISTS (SELECT FROM app.decisions WHERE kind='seed' AND credit=NEW.user_id) THEN
        PERFORM nextval('app.flow_probe');
      END IF;
      RAISE EXCEPTION 'test session failure';
    END $$;
    REVOKE EXECUTE ON FUNCTION app.fail_signup() FROM PUBLIC;
    CREATE TRIGGER flow_fault BEFORE INSERT ON app.sessions
      FOR EACH ROW EXECUTE FUNCTION app.fail_signup();
  `)
  const result = await api.post('/v1/signup', {
    headers: { Origin: origin, 'X-Wallet-Request': '1' },
    data: { handle: 'rollback', password: randomUUID() },
  })
  expect(result.status()).toBe(503)
  expect(result.headers()['set-cookie'] === undefined).toBe(true)
  expect(sql(`SELECT is_called, (SELECT count(*) FROM app.users),
    (SELECT count(*) FROM app.accounts WHERE owner_id IS NOT NULL),
    (SELECT count(*) FROM app.decisions), (SELECT count(*) FROM app.sessions)
    FROM app.flow_probe`)).toBe('t|0|0|0|0')
  sql('DROP TRIGGER flow_fault ON app.sessions; DROP FUNCTION app.fail_signup(); DROP SEQUENCE app.flow_probe')
  console.log('PASS session failure after seed: zero users, wallets, credits, sessions or cookies')
}

async function clickFor(page, label, path, status) {
  const [response] = await Promise.all([
    page.waitForResponse(r => r.url() === origin + path && r.request().method() === 'POST'),
    button(page, label).click(),
  ])
  expect(response.status()).toBe(status)
  return response
}

async function authenticate(person, signup) {
  const { page, handle, password } = person
  step = signup ? 'signup and opening balance' : 'login as original participant'
  if (signup) await button(page, 'Create wallet').click()
  await page.getByLabel('Handle', { exact: true }).fill(handle)
  await page.getByLabel('Password', { exact: true }).fill(password)
  const result = signup ? await clickFor(page, 'Create wallet', '/v1/signup', 201)
    : await clickFor(page, 'Sign in', '/v1/login', 200)
  const { user } = await result.json()
  expect(user.handle).toBe(handle)
  if (signup) person.id = user.id
  else expect(user.id).toBe(person.id)
  await expect(button(page, handle + ' Demo account')).toBeVisible()
}

async function profile(browser, handle) {
  const context = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await context.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  context.setDefaultTimeout(10000)
  context.on('request', r => {
    if (r.method() === 'POST' && r.url() === origin + '/v1/transfers') posts++
  })
  // The page runs under the server's own content policy here, unlike in the mocked suite.
  context.on('console', message => { if (/Content Security Policy/i.test(message.text())) blocked++ })
  return { page: await context.newPage(), api: context.request, handle, password: randomUUID() }
}

async function history(person, id) {
  const { page, api, handle } = person
  const sender = handle === 'alice'
  const balance = !id ? '1000000' : sender ? '880000' : '1120000'
  const response = await api.get('/v1/wallet', { headers: actorHeader(person.id) })
  expect(response.status()).toBe(200)
  const data = await response.json()
  expect(data.balance).toBe(balance)
  expect(data.currency).toBe('VND')
  expect(data.next).toBeNull()
  expect(data.items).toHaveLength(id ? 2 : 1)
  expect(data.items.at(-1)).toMatchObject({ direction: 'seed', amount: '1000000', counterparty: null })
  expect(data.items.every(item => !('key' in item))).toBe(true)
  await expect(page.getByLabel('Available balance', { exact: true }))
    .toHaveText(BigInt(balance).toLocaleString('en-US') + ' VND')
  const rows = page.locator('main .tx')
  await expect(rows).toHaveCount(id ? 2 : 1)
  await expect(rows.filter({ hasText: 'Opening credit' })).toHaveCount(1)
  if (!id) return
  expect(data.items[0]).toMatchObject({ id, amount: '120000', direction: sender ? 'out' : 'in',
    counterparty: sender ? 'binh' : 'alice' })
  const entry = rows.filter({ hasText: sender ? 'binhSent' : 'aliceReceived' })
  await expect(entry).toHaveCount(1)
  await expect(entry.locator('.amt')).toHaveText((sender ? '−' : '+') + '120,000 VND')
  await entry.click()
  const slip = page.getByRole('dialog', { name: 'Receipt' })
  await expect(slip.getByRole('heading')).toHaveText(sender ? 'Money sent' : 'Money received')
  await expect(slip.locator('code')).toHaveText(id)
  await expect(slip.locator('dd').last()).toHaveText(BigInt(balance).toLocaleString('en-US') + ' VND')
  await slip.getByRole('button', { name: 'Close' }).click()
}

function ledger(id) {
  expect(sql(`SELECT (SELECT count(*) FROM app.users),
    (SELECT count(*) FROM app.accounts WHERE owner_id IS NOT NULL),
    count(*) FILTER (WHERE kind='seed'), count(*) FILTER (WHERE kind='send')
    FROM app.decisions`)).toBe(id ? '2|2|2|1' : '2|2|2|0')
  if (!id) return
  expect(sql(`SELECT d.id FROM app.decisions d JOIN app.users a ON a.id=d.debit
    JOIN app.users b ON b.id=d.credit WHERE d.kind='send' AND d.outcome='posted'
    AND a.handle='alice' AND b.handle='binh' AND d.amount=120000`)).toBe(id)
}

async function payment(alice) {
  step = 'review and confirm exactly one payment'
  const { page } = alice
  await button(page, 'Send money').click()
  await page.getByLabel('Recipient handle').fill('binh')
  await page.getByLabel('Recipient handle').press('Enter')
  await page.getByLabel('Amount in VND').fill('120000')
  await button(page, 'Review transfer').click()
  await expect(page.locator('dd')).toHaveText(['alice', 'binh',
    new Date().toLocaleString('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' }), '880,000 VND'])
  await expect(page.getByText('This is your first transfer to binh')).toBeVisible()
  await expect(page.locator('.reviewSum > span')).toHaveText('120,000 VND')
  expect(posts).toBe(0)
  // The first transfer is the moment to choose a PIN.
  await button(page, 'Create PIN to continue').click()
  await page.getByLabel('Password', { exact: true }).fill(alice.password)
  await page.getByLabel('New PIN', { exact: true }).fill(pin)
  await page.getByLabel('Repeat new PIN', { exact: true }).fill(pin)
  await clickFor(page, 'Save and continue', '/v1/pin', 204)
  await page.getByLabel('Transfer PIN', { exact: true }).fill(pin)
  const response = await clickFor(page, 'Send 120,000 VND', '/v1/transfers', 201)
  const key = await response.request().headerValue('idempotency-key')
  const receipt = await response.json()
  expect(Boolean(key) && key === receipt.key).toBe(true)
  expect(receipt).toMatchObject({ actorId: alice.id, to: 'binh', amount: '120000',
    currency: 'VND', outcome: 'posted' })
  expect(receipt.id).toMatch(/^[0-9a-f-]{36}$/)
  await expect(page.getByRole('heading', { name: 'Transfer recorded' })).toBeVisible()
  await expect(page.locator('code')).toHaveText(receipt.id)
  await assets(page)
  await button(page, 'Done').click()
  return receipt
}

async function assets(page) {
  step = 'fonts, pictures, caching and receipt download under the server policy'
  await button(page, 'Save receipt').click()
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('link', { name: 'Download PNG' }).click()])
  expect(await download.failure()).toBeNull()
  await button(page, 'Back').click()
  const loaded = await page.evaluate(async () => {
    const icon = await fetch(document.querySelector('link[rel=icon]').href)
    return [[...document.fonts].some(font => font.family === 'Inter' && font.status === 'loaded'),
      document.querySelector('.hero .dots :is(canvas, img)') !== null, icon.headers.get('content-type')]
  })
  expect(loaded).toEqual([true, true, 'image/svg+xml'])
  const cached = await page.evaluate(async () => {
    const urls = [...new Set(performance.getEntriesByType('resource').map(entry => entry.name))]
      .filter(url => new URL(url).pathname.startsWith('/assets/') && !url.endsWith('/mark.svg'))
    const policy = async url => (await fetch(url, { cache: 'reload' })).headers.get('cache-control')
    return { kinds: [...new Set(urls.map(url => url.split('.').pop()))].sort(),
      assets: [...new Set(await Promise.all(urls.map(policy)))], page: await policy('/'), wallet: await policy('/v1/wallet') }
  })
  expect(cached).toEqual({ kinds: ['css', 'js', 'webm', 'webp', 'woff2'],
    assets: ['public, max-age=31536000, immutable'], page: 'no-store', wallet: 'no-store' })
  expect(blocked).toBe(0)
  console.log('PASS ' + step)
}

async function verifyPair(alice, binh, receipt) {
  await history(alice, receipt.id)
  await history(binh, receipt.id)
  const headers = { ...actorHeader(alice.id), 'Idempotency-Key': receipt.key }
  const lookup = await alice.api.get('/v1/receipt', { headers })
  expect(lookup.status()).toBe(200)
  expect(await lookup.json()).toEqual(receipt)
  const denied = await binh.api.get('/v1/receipt', { headers: { ...headers, ...actorHeader(binh.id) } })
  expect(denied.status()).toBe(404)
  ledger(receipt.id)
  expect(posts).toBe(1)
  console.log('PASS ' + step + ': 880000 / 1120000, one send, matching IDs, sender-only receipt')
  await past(alice)
}

// The page checks every answer against its question, so a figure on the screen came from an answer that adds up.
async function past({ page }) {
  step = 'activity by date and balance replay from the ledger'
  const go = name => page.getByRole('navigation').getByRole('button', { name }).click()
  const rows = page.locator('main .tx:not(.ghosted)')
  const tiles = page.locator('.tile strong')
  await go('Activity')
  await button(page, 'Today').click()
  await expect(tiles).toHaveText(['0', '−120,000', '2'])
  await expect(rows).toHaveCount(2)
  await button(page, 'Sent').click()
  await expect(rows).toHaveCount(1)
  await go('Balance replay')
  for (const unit of ['Hours', 'Days', 'Months']) {
    await button(page, unit).click()
    await expect(page.locator('.historic')).toHaveText('880,000 VND')
  }
  await expect(tiles).toHaveText(['0', '−120,000', '+880,000', '2'])
  await expect(rows).toHaveCount(2)
  await go('Overview')
  console.log('PASS ' + step)
}

// Three people have a wallet by now. The page pays two of them with one PIN.
async function several(browser, alice, binh) {
  const chi = await profile(browser, 'chi')
  await chi.page.goto('/')
  await authenticate(chi, true)
  step = 'one PIN pays two people'
  const { page } = alice
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  for (const [index, [to, amount]] of [['binh', '250000'], ['chi', '30000']].entries()) {
    await page.getByLabel('Recipient ' + (index + 1), { exact: true }).fill(to)
    await page.getByLabel('Amount ' + (index + 1), { exact: true }).fill(amount)
  }
  await button(page, 'Review list').click()
  await page.getByLabel('Transfer PIN', { exact: true }).fill(pin)
  const response = await clickFor(page, 'Pay 2 people 280,000 VND', '/v1/batches', 201)
  const receipt = await response.json()
  await expect(page.getByRole('heading', { name: 'Payments recorded' })).toBeVisible()
  expect(receipt.lines.map(({ to, amount }) => [to, amount])).toEqual([['binh', '250000'], ['chi', '30000']])
  expect(sql(`SELECT string_agg(u.handle || '=' || w.balance, ' ' ORDER BY u.handle)
    FROM app.wallets w JOIN app.users u ON u.id=w.id`)).toBe('alice=600000 binh=1370000 chi=1030000')
  expect(sql(`SELECT (SELECT count(*) FROM app.batches WHERE outcome='posted'),
    count(*) FILTER (WHERE kind='send') FROM app.decisions`)).toBe('1|3')
  const headers = { ...actorHeader(alice.id), 'Idempotency-Key': receipt.key }
  const lookup = await alice.api.get('/v1/batch-receipt', { headers })
  expect(await lookup.json()).toEqual(receipt)
  expect((await binh.api.get('/v1/batch-receipt', { headers: { ...headers, ...actorHeader(binh.id) } })).status()).toBe(404)
  await button(page, 'Done').click()
  await expect(page.getByLabel('Available balance', { exact: true })).toHaveText('600,000 VND')
  await button(binh.page, 'Refresh').click()
  await expect(binh.page.getByLabel('Available balance', { exact: true })).toHaveText('1,370,000 VND')
  console.log('PASS ' + step + ': 600000 / 1370000 / 1030000, one batch, sender-only receipt')
}

async function run(browser) {
  const alice = await profile(browser, 'alice')
  const binh = await profile(browser, 'binh')
  step = 'empty disposable database'
  expect(sql('SELECT count(*) FROM app.decisions')).toBe('0')
  step = 'local startup, readiness, session and UI'
  await startup(alice)
  await rollback(alice.api)
  for (const person of [alice, binh]) {
    await person.page.goto('/')
    await authenticate(person, true)
    await history(person)
  }
  expect(alice.id).not.toBe(binh.id)
  step = 'session and expected actor mismatch'
  const rejected = await binh.api.post('/v1/transfers', {
    headers: { Origin: origin, 'X-Wallet-Request': '1', ...actorHeader(alice.id), 'Idempotency-Key': randomUUID() },
    data: { to: 'binh', amount: '120000' },
  })
  expect(rejected.status()).toBe(403)
  ledger()
  const receipt = await payment(alice)
  step = 'recipient refresh'
  await button(binh.page, 'Refresh').click()
  await verifyPair(alice, binh, receipt)
  step = 'reload'
  for (const person of [alice, binh]) await person.page.reload()
  await verifyPair(alice, binh, receipt)
  for (const person of [alice, binh]) {
    step = 'logout and revoke session'
    await button(person.page, person.handle + ' Demo account').click()
    await clickFor(person.page, 'Sign out', '/v1/logout', 204)
    expect((await person.api.get('/v1/me')).status()).toBe(401)
    await authenticate(person, false)
  }
  step = 'sign in again'
  await verifyPair(alice, binh, receipt)
  await several(browser, alice, binh)
  expect(blocked).toBe(0)
}

let browser
try {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  await run(browser)
} catch (error) {
  // Playwright errors can include input values and headers. Report only the source location.
  const line = error.stack?.match(/payment\.mjs:(\d+:\d+)/)?.[1]
  console.error('FAIL ' + step + ' (payment.mjs:' + (line ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
}
