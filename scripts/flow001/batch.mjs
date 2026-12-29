// nexxo-fp: aa481e01
// A list of people on the real server: refused, corrected, paid with a lost reply and asked again from a second tab.
// The evaluator reuses this launcher, so these names must differ from the ones in test/evals.
import { execFileSync } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { createRequire } from 'node:module'

const { chromium, expect } = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
const [, , port, container] = process.argv
const origin = 'http://localhost:' + port
const write = { Origin: origin, 'X-Wallet-Request': '1' }
const pin = '482915'
let step = 'start browser'
let browser

// Never include SQL, cookies, request bodies or keys in failures.
const sql = input => execFileSync('docker', ['exec', '-i', container, 'psql', '-h', '/tmp', '-d', 'flow',
  '-XqAt', '-v', 'ON_ERROR_STOP=1'], { input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim()
const button = (page, name) => page.getByRole('button', { name, exact: true })
const field = (page, name) => page.getByLabel(name, { exact: true })
const heading = (page, name) => expect(page.getByRole('heading', { name, exact: true })).toBeVisible()

async function pay(page, label) {
  await button(page, 'Review list').click()
  await field(page, 'Transfer PIN').fill(pin)
  await button(page, label).click()
}

async function run() {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  const people = {}
  for (const handle of ['gia', 'hoa', 'khoa']) {
    step = 'sign up ' + handle
    const context = await browser.newContext({ baseURL: origin })
    // The offer to watch the film would cover the page after 15 seconds.
    await context.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
    const password = randomUUID()
    const response = await context.request.post('/v1/signup', { data: { handle, password }, headers: write })
    expect(response.status()).toBe(201)
    people[handle] = { context, password, id: (await response.json()).user.id }
  }
  const { context, password, id } = people.gia
  const state = () => sql(`SELECT (SELECT string_agg(u.handle || '=' || w.balance, ' ' ORDER BY u.handle)
    FROM app.wallets w JOIN app.users u ON u.id=w.id WHERE u.handle IN ('gia','hoa','khoa')),
    (SELECT string_agg(outcome, ',' ORDER BY outcome) FROM app.batches WHERE debit='${id}')`)
  expect((await context.request.post('/v1/pin', { data: { password, pin }, headers: { ...write, 'X-Actor-ID': id } })).status()).toBe(204)

  step = 'a refused line'
  const page = await context.newPage()
  page.setDefaultTimeout(10000)
  const sent = []
  let lose = false
  // The page believes this name exists, so the refusal comes from the server.
  await page.route(origin + '/v1/recipient', async route => await route.request().headerValue('x-recipient') === 'nobody_here' ?
    route.fulfill({ json: { handle: 'nobody_here', since: '2026-01', paidBefore: false } }) : route.continue())
  await page.route(origin + '/v1/batches', async route => {
    const response = await route.fetch({ maxRetries: 0, maxRedirects: 0 })
    sent.push({ key: await route.request().headerValue('idempotency-key'), status: response.status() })
    return lose ? route.abort('failed') : route.fulfill({ response })
  })
  await page.goto('/')
  await button(page, 'Send money').click()
  await button(page, 'Pay several people').click()
  for (const [index, [to, amount]] of [['hoa', '250000'], ['nobody_here', '30000']].entries()) {
    await field(page, 'Recipient ' + (index + 1)).fill(to)
    await field(page, 'Amount ' + (index + 1)).fill(amount)
  }
  await pay(page, 'Pay 2 people 280,000 VND')
  await heading(page, 'Nobody was paid')
  await expect(page.getByRole('dialog').getByRole('listitem').filter({ hasText: 'nobody_here' })).toContainText('Handle not found')
  expect(state()).toBe('gia=1000000 hoa=1000000 khoa=1000000|line_refused')
  await button(page, 'Correct the list').click()
  await expect(field(page, 'Recipient 1')).toHaveValue('hoa')
  await field(page, 'Recipient 2').fill('khoa')

  step = 'a second tab copies the draft'
  const copied = await page.evaluate(() => ({ ...sessionStorage }))
  const second = await context.newPage()
  second.setDefaultTimeout(10000)
  await second.addInitScript(values => {
    for (const [name, value] of Object.entries(values)) sessionStorage.setItem(name, value)
  }, copied)
  await second.goto('/')
  await button(second, 'Continue list').click()

  step = 'a lost 201 and the same request again'
  lose = true
  await pay(page, 'Pay 2 people 280,000 VND')
  await heading(page, 'Outcome unknown')
  const paid = 'gia=720000 hoa=1250000 khoa=1030000|line_refused,posted'
  expect(state()).toBe(paid)
  lose = false
  await button(page, 'Retry same list').click()
  await heading(page, 'Payments recorded')
  expect(state()).toBe(paid)
  expect(sent.map(({ status }) => status)).toEqual([422, 201, 201])
  expect(sent[0].key === sent[1].key).toBe(false)
  expect(sent[1].key === sent[2].key).toBe(true)

  step = 'the second tab changes the paid list'
  await field(second, 'Amount 2').fill('40000')
  const [answer] = await Promise.all([
    second.waitForResponse(response => response.url() === origin + '/v1/batches'),
    pay(second, 'Pay 2 people 290,000 VND'),
  ])
  expect(answer.status()).toBe(409)
  await heading(second, 'Transfer needs attention')
  await expect(second.getByRole('dialog').getByRole('listitem')).toHaveText([/hoa.*250,000 VND/, /khoa.*40,000 VND/])
  expect(state()).toBe(paid)
  console.log('PASS list on a real server: refused, corrected, lost 201, replay, changed copy: 720000 / 1250000 / 1030000, one paid batch')
}

try {
  await run()
} catch (error) {
  // Playwright errors can include input values and headers. Report only the source location.
  console.error('FAIL ' + step + ' (batch.mjs:' + (error.stack?.match(/batch\.mjs:(\d+:\d+)/)?.[1] ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
}
