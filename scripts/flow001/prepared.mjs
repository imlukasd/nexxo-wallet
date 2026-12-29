// nexxo-fp: 4a627586
// Transfers that an assistant prepared, on the real server: paid from a link and from the list, after a wrong PIN and a lost
// reply, from two tabs, declined and expired. The evaluator reuses this launcher, so these names must differ from test/evals.
import { execFileSync } from 'node:child_process'
import { createHash, randomUUID } from 'node:crypto'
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
const review = page => page.getByRole('region', { name: 'Waiting for you' }).getByRole('button', { name: /^Review/ })
const title = 'Review prepared transfer'

async function pay(page, label, digits = pin) {
  await field(page, 'Transfer PIN').fill(digits)
  await button(page, label).click()
}

async function run() {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  const people = {}
  for (const handle of ['prep_uyen', 'prep_vinh', 'prep_xuan']) {
    step = 'sign up ' + handle
    const context = await browser.newContext({ baseURL: origin })
    // The offer to watch the film would cover the page after 15 seconds.
    await context.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
    const password = randomUUID()
    const signUp = () => context.request.post('/v1/signup', { data: { handle, password }, headers: write })
    let response = await signUp()
    // The scenarios before this one share the limit of 10 sign-ups a minute.
    if (response.status() === 429) {
      await new Promise(resolve => setTimeout(resolve, Number(response.headers()['retry-after']) * 1000))
      response = await signUp()
    }
    expect(response.status()).toBe(201)
    people[handle] = { context, password, id: (await response.json()).user.id }
  }
  const { context, password, id } = people.prep_uyen
  expect((await context.request.post('/v1/pin', { data: { password, pin }, headers: { ...write, 'X-Actor-ID': id } })).status()).toBe(204)

  step = 'prepare as the assistant'
  // Call the function under its own role, so this scenario does not depend on the tool.
  const digest = createHash('sha256').update(randomUUID()).digest('hex')
  sql(`INSERT INTO app.agent_tokens (user_id, token_digest, name, auth_version)
    SELECT id, decode('${digest}', 'hex'), 'Claude', auth_version FROM app.users WHERE id='${id}'`)
  const prepare = lines => {
    const [outcome, intent] = sql(`SET ROLE wallet_agent; SELECT outcome, intent_id FROM app.agent_prepare(decode('${digest}', 'hex'),
      ARRAY[${lines.map(([to]) => `'${to}'`)}]::text[], ARRAY[${lines.map(([, amount]) => amount)}]::bigint[])`).split('|')
    expect(outcome).toBe('created')
    return intent
  }
  const states = () => sql(`SELECT string_agg(state, ',' ORDER BY created_at) FROM app.intent_states WHERE owner='${id}'`)
  // Balances, and every payment of this user under the key of an intent or under any other key.
  const ledger = () => sql(`SELECT (SELECT string_agg(w.balance::text, ' ' ORDER BY u.handle)
      FROM app.wallets w JOIN app.users u ON u.id=w.id WHERE u.handle LIKE 'prep\\_%'),
    (SELECT count(*) FROM app.decisions d WHERE d.debit='${id}' AND d.outcome='posted'),
    (SELECT count(*) FROM app.decisions d LEFT JOIN app.batch_lines l ON l.decision_id=d.id LEFT JOIN app.batches b ON b.id=l.batch_id
      WHERE d.debit='${id}' AND d.kind='send' AND NOT EXISTS (SELECT FROM app.intents i WHERE i.owner=d.debit AND i.k=COALESCE(b.k, d.k)))`)
  const untouched = '1000000 1000000 1000000|0|0'

  const single = prepare([['prep_vinh', 50000]])
  const list = prepare([['prep_vinh', 100000], ['prep_xuan', 30000]])
  expect(ledger()).toBe(untouched)

  step = 'somebody else opens the link'
  const stranger = await people.prep_xuan.context.newPage()
  stranger.setDefaultTimeout(10000)
  await stranger.goto('/#intent=' + single)
  await expect(stranger.getByRole('dialog')).toContainText('This link does not open anything in your wallet')
  await expect(stranger.locator('body')).not.toContainText('50,000')

  step = 'open the link before signing in'
  const own = await browser.newContext({ baseURL: origin })
  // The offer to watch the film would cover the page after 15 seconds.
  await own.addInitScript(() => localStorage.setItem('nexxo:intro', 'seen'))
  const page = await own.newPage()
  page.setDefaultTimeout(10000)
  await page.goto('/#intent=' + single)
  await field(page, 'Handle').fill('prep_uyen')
  await field(page, 'Password').fill(password)
  await button(page, 'Sign in').click()
  await heading(page, title)
  await expect(page.getByRole('dialog')).toContainText('Prepared by Claude')
  expect(ledger()).toBe(untouched)

  step = 'a wrong PIN and then the right one for one person'
  // Neither recipient was paid before, so the page asks once for each intent.
  const first = () => page.getByRole('dialog').getByRole('checkbox', { name: /first transfer/ })
  await first().check()
  await pay(page, 'Send 50,000 VND', '730164')
  await expect(page.getByRole('dialog').getByRole('alert')).toContainText('Wrong PIN')
  await heading(page, title)
  expect(ledger()).toBe(untouched)
  if (!await first().isChecked()) await first().check()
  await pay(page, 'Send 50,000 VND')
  await heading(page, 'Transfer recorded')
  expect(ledger()).toBe('950000 1050000 1000000|1|0')
  expect(states()).toBe('posted,awaiting')
  await button(page, 'Done').click()

  step = 'a second tab opens the list'
  const second = await own.newPage()
  second.setDefaultTimeout(10000)
  await second.goto('/#intent=' + list)
  await heading(second, title)

  step = 'a list whose reply is lost'
  let lose = true
  await page.route(origin + '/v1/batches', async route => {
    const response = await route.fetch({ maxRetries: 0, maxRedirects: 0 })
    return lose ? route.abort('failed') : route.fulfill({ response })
  })
  await page.bringToFront()
  await review(page).click()
  await expect(page.getByRole('dialog').getByRole('listitem')).toHaveText([/prep_vinh.*100,000 VND/, /prep_xuan.*30,000 VND/])
  for (const box of await page.getByRole('dialog').getByRole('checkbox').all()) await box.check()
  await pay(page, 'Pay 2 people 130,000 VND')
  await heading(page, 'Outcome unknown')
  const paid = '820000 1150000 1030000|3|0'
  expect(ledger()).toBe(paid)
  lose = false
  await page.reload()
  await heading(page, 'Payments recorded')
  await button(page, 'Done').click()
  await expect(review(page)).toHaveCount(0)

  step = 'the second tab declines what was paid'
  await second.bringToFront()
  const decline = button(second, 'Decline')
  const known = second.getByRole('dialog').getByText('already paid')
  await expect(decline.or(known).first()).toBeVisible()
  if (await decline.isVisible()) await decline.click()
  await expect(known).toBeVisible()
  expect(ledger()).toBe(paid)

  step = 'an intent that ends after its request was lost'
  const late = prepare([['prep_xuan', 7000]])
  await page.bringToFront()
  await page.route(origin + '/v1/transfers', route => route.abort('failed'))
  await button(page, 'Refresh').click()
  await review(page).click()
  await heading(page, title)
  for (const box of await page.getByRole('dialog').getByRole('checkbox').all()) await box.check()
  await pay(page, 'Send 7,000 VND')
  await heading(page, 'Outcome unknown')
  sql(`UPDATE app.intents SET expires_at=now() WHERE id='${late}'`)
  await button(page, 'Check again').click()
  await heading(page, 'Nothing was paid')
  await button(page, 'Done').click()

  step = 'decline'
  prepare([['prep_vinh', 9000]])
  await button(page, 'Refresh').click()
  await review(page).click()
  await button(page, 'Decline').click()
  await expect(page.getByRole('dialog')).toContainText('You declined this transfer')
  expect(states()).toBe('posted,posted,expired,dismissed')
  expect(ledger()).toBe(paid)
  console.log('PASS prepared transfers on a real server: link, wrong PIN, lost 201, two tabs, expired, declined: 820000 / 1150000 / 1030000, no other key')
}

try {
  await run()
} catch (error) {
  // Playwright errors can include input values and headers. Report only the source location.
  console.error('FAIL ' + step + ' (prepared.mjs:' + (error.stack?.match(/prepared\.mjs:(\d+:\d+)/)?.[1] ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
}
