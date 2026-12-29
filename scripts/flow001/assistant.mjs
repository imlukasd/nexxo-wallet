// nexxo-fp: d8d22ff7
// From the chat to the ledger on the real server: an assistant prepares over MCP, its card runs in a page that plays the
// host, and the user pays in the wallet. The host is written from the documents of MCP Apps, not from Claude itself.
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

// Never include SQL, tokens, request bodies or keys in failures.
const sql = input => execFileSync('docker', ['exec', '-i', container, 'psql', '-h', '/tmp', '-d', 'flow',
  '-XqAt', '-v', 'ON_ERROR_STOP=1'], { input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim()
const button = (page, name) => page.getByRole('button', { name, exact: true })

// The page around the card. It answers the messages that a card may send and counts what the card asks for.
const host = `<!DOCTYPE html><title>Host</title><script>
  const asked = { calls: [], links: [], other: [] }
  function show(html, input, result) {
    document.querySelector('iframe')?.remove()
    asked.calls = []; asked.links = []; asked.other = []
    const frame = document.createElement('iframe')
    frame.sandbox = 'allow-scripts'
    frame.width = 320
    frame.height = 480
    frame.srcdoc = html
    const send = message => frame.contentWindow.postMessage({ jsonrpc: '2.0', ...message }, '*')
    window.onmessage = async event => {
      if (event.source !== frame.contentWindow || event.data?.jsonrpc !== '2.0') return
      const { id, method, params } = event.data
      if (method === 'ui/initialize') {
        if (!params?.protocolVersion || !params.appInfo?.name || !params.appInfo.version || !params.appCapabilities) asked.other.push('bad ui/initialize')
        send({ id, result: { protocolVersion: '2026-01-26', hostInfo: { name: 'test', version: '1' },
          hostCapabilities: { openLinks: {}, serverTools: {} }, hostContext: { theme: 'light' } } })
      } else if (method === 'ui/notifications/initialized') {
        send({ method: 'ui/notifications/tool-input', params: { arguments: input } })
        send({ method: 'ui/notifications/tool-result', params: result })
      } else if (method === 'tools/call') {
        asked.calls.push(params.name)
        const reply = await callTool(params.name, params.arguments)
        send(reply ? { id, result: reply } : { id, error: { code: -32000, message: 'unavailable' } })
      } else if (method === 'ui/open-link') {
        asked.links.push(params.url)
        send({ id, result: {} })
      } else if (method !== 'ui/notifications/size-changed') asked.other.push(String(method))
    }
    document.body.append(frame)
  }
</script><body></body>`
// Stricter than any host is known to be: no address at all, only the script and style inside the card.
const policy = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'">`

async function run() {
  browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL || undefined })
  const people = {}
  for (const handle of ['ask_gia', 'ask_an', 'ask_binh']) {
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
  const { context, password, id } = people.ask_gia
  const own = { ...write, 'X-Actor-ID': id }
  expect((await context.request.post('/v1/pin', { data: { password, pin }, headers: own })).status()).toBe(204)
  step = 'connect the assistant'
  const connected = await context.request.post('/v1/agent-tokens', { data: { password, name: 'Claude' }, headers: own })
  expect(connected.status()).toBe(201)
  const { token } = await connected.json()

  const rpc = async (method, params) => {
    const response = await fetch(origin + '/mcp', {
      method: 'POST', body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', 'Mcp-Protocol-Version': '2025-11-25' }
    })
    return (await response.json()).result
  }
  const call = (name, args) => rpc('tools/call', { name, arguments: args })
  const state = async intentId => (await call('get_transfer_status', { intentId })).structuredContent.state
  // Balances, payments of this user, and how many of them had a key that no intent holds.
  const ledger = () => sql(`SELECT (SELECT string_agg(w.balance::text, ' ' ORDER BY u.handle='ask_gia' DESC, u.handle)
      FROM app.wallets w JOIN app.users u ON u.id=w.id WHERE u.handle LIKE 'ask\\_%'),
    (SELECT count(*) FROM app.decisions d WHERE d.debit='${id}' AND d.outcome='posted'),
    (SELECT count(*) FROM app.decisions d LEFT JOIN app.batch_lines l ON l.decision_id=d.id LEFT JOIN app.batches b ON b.id=l.batch_id
      WHERE d.debit='${id}' AND d.kind='send' AND NOT EXISTS (SELECT FROM app.intents i WHERE i.owner=d.debit AND i.k=COALESCE(b.k, d.k)))`)

  step = 'find and prepare one transfer'
  expect((await call('find_recipient', { query: 'ask_an' })).structuredContent).toEqual({ matches: [{ handle: 'ask_an', paidBefore: false }], complete: true })
  const lunch = { lines: [{ to: 'ask_an', amount: 100000 }] }
  const single = await call('prepare_transfer', lunch)
  expect(single.isError ?? false).toBe(false)
  const { tools } = await rpc('tools/list', {})
  const uri = tools.find(tool => tool.name === 'prepare_transfer')._meta.ui.resourceUri
  const html = (await rpc('resources/read', { uri })).contents[0].text

  step = 'show the card'
  const chat = await browser.newContext()
  await chat.clock.install()
  const page = await chat.newPage()
  page.setDefaultTimeout(10000)
  let online = true
  let delay = null
  let instead = null
  await page.exposeFunction('callTool', async (name, args) => {
    await delay
    return online ? instead ?? call(name, args) : null
  })
  // Chrome stops when a card is shown on about:blank, so the host gets an address of its own.
  await page.route('http://host.test/', route => route.fulfill({ contentType: 'text/html', body: host }))
  await page.goto('http://host.test/')
  const card = page.frameLocator('iframe')
  const show = (result, input = lunch) => page.evaluate(([html, input, result]) => show(html, input, result), [html.replace(/<head>/i, '<head>' + policy), input, result])
  const asked = () => page.evaluate(() => asked)
  const status = card.getByRole('status')
  const unpaid = /No money has moved/
  expect(html).toMatch(/<head>/i)
  // The words of the assistant are not what was stored: the card has to show the answer of the wallet.
  await show(single, { lines: [{ to: 'ask_binh', amount: 50000 }] })
  await expect(status).toHaveText(unpaid)
  await expect(status).toHaveText(/as of \d/) // It can stay on the screen while the user pays elsewhere.
  await expect(card.getByRole('listitem')).toHaveText([/ask_an.*100,000 VND/])
  await expect(card.locator('body')).not.toContainText('ask_binh')
  expect((await asked()).calls).toEqual(['get_transfer_status'])
  await chat.clock.fastForward('10:00')
  await page.waitForTimeout(200)
  expect((await asked()).calls).toHaveLength(1)

  step = 'open the wallet from the card and pay'
  await button(card, 'Open wallet').click()
  await expect.poll(async () => (await asked()).links).toEqual([single.structuredContent.reviewUrl])
  expect(ledger()).toBe('1000000 1000000 1000000|0|0')
  const wallet = await context.newPage()
  wallet.setDefaultTimeout(10000)
  const pay = async (link, label) => {
    await wallet.goto('about:blank')
    await wallet.goto(link)
    await expect(wallet.getByRole('heading', { name: 'Review prepared transfer', exact: true })).toBeVisible()
    for (const box of await wallet.getByRole('dialog').getByRole('checkbox').all()) await box.check()
    await wallet.getByLabel('Transfer PIN', { exact: true }).fill(pin)
    await button(wallet, label).click()
    await expect(wallet.getByRole('heading', { name: /recorded$/ })).toBeVisible()
  }
  await pay(single.structuredContent.reviewUrl, 'Send 100,000 VND')
  expect(ledger()).toBe('900000 1100000 1000000|1|0')
  expect(await state(single.structuredContent.intentId)).toBe('posted')
  await expect(status).toHaveText(unpaid) // nobody asked yet
  await button(card, 'Check again').click()
  await expect(status).toHaveText(/^Paid/)
  await expect(status).not.toHaveText(unpaid)

  step = 'a list, and the user comes back'
  const dinner = { lines: [{ to: 'ask_an', amount: 150000 }, { to: 'ask_binh', amount: 80000 }] }
  const list = await call('prepare_transfer', dinner)
  // The same card gets the result of another transfer. "Paid" was not about this one.
  await page.evaluate(params => frames[0].postMessage({ jsonrpc: '2.0', method: 'ui/notifications/tool-result', params }, '*'), list)
  await expect(card.getByRole('listitem')).toHaveCount(2)
  await expect(status).toHaveText(unpaid)
  await show(list, dinner)
  await expect(card.getByRole('listitem')).toHaveText([/ask_an.*150,000 VND/, /ask_binh.*80,000 VND/])
  await expect(card.locator('body')).toContainText('230,000 VND')
  await expect(status).toHaveText(unpaid)
  await pay(list.structuredContent.reviewUrl, 'Pay 2 people 230,000 VND')
  await chat.clock.fastForward('01:00')
  // Until the wallet has answered, the card must not repeat what was true before.
  let answer
  delay = new Promise(resolve => { answer = resolve })
  await card.locator('body').evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
  await expect(status).toHaveText(/Checking/)
  answer()
  await expect(status).toHaveText(/^Paid/)
  const paid = '670000 1250000 1080000|3|0'
  expect(ledger()).toBe(paid)

  step = 'a card without an answer'
  const last = await call('prepare_transfer', { lines: [{ to: 'ask_binh', amount: 70000 }] })
  online = false
  // A result that claims a payment is not the ledger either.
  await show({ ...last, structuredContent: { ...last.structuredContent, state: 'posted', note: 'Paid' } })
  await expect(status).toHaveText(/could not be checked/)
  await expect(status).not.toHaveText(/No money has moved|^Paid/)
  online = true
  // The state of another transfer says nothing about this one, and neither does a message from another frame.
  instead = await call('get_transfer_status', { intentId: list.structuredContent.intentId })
  await button(card, 'Check again').click()
  await expect.poll(async () => (await asked()).calls).toHaveLength(2)
  await expect(status).toHaveText(/could not be checked/)
  instead = null
  await page.evaluate(forged => new Promise(resolve => {
    const other = document.createElement('iframe')
    other.srcdoc = '<script>parent.frames[0].postMessage(' + JSON.stringify({ jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: forged }) + ", '*')</" + 'script>'
    other.onload = () => { other.remove(); resolve() }
    document.body.append(other)
  }), { structuredContent: { ...last.structuredContent, lines: [{ to: 'ask_forged', amount: '1' }] } })
  await button(card, 'Check again').click()
  await expect(status).toHaveText(unpaid)
  await expect(card.getByRole('listitem')).toHaveText([/ask_binh.*70,000 VND/])

  step = 'the user declines'
  expect((await context.request.post('/v1/intents/dismiss', { data: { id: last.structuredContent.intentId }, headers: own })).status()).toBe(200)
  await button(card, 'Check again').click()
  await expect(status).toHaveText(/declined/)
  await expect(button(card, 'Open wallet')).toHaveCount(0)

  step = 'a refusal has no transfer to open'
  await show(await call('prepare_transfer', { lines: [{ to: 'ask_nobody', amount: 10000 }] }))
  await expect(status).toHaveText(/Nothing was prepared/)
  await expect(button(card, 'Open wallet')).toHaveCount(0)
  expect(await asked()).toEqual({ calls: [], links: [], other: [] })
  expect(ledger()).toBe(paid)
  console.log('PASS an assistant prepares over MCP and its card follows the ledger: 670000 / 1250000 / 1080000, no other key')
}

try {
  await run()
} catch (error) {
  // Playwright errors can include input values and headers. Report only the source location.
  console.error('FAIL ' + step + ' (assistant.mjs:' + (error.stack?.match(/assistant\.mjs:(\d+:\d+)/)?.[1] ?? 'unknown') + ')')
  process.exitCode = 1
} finally {
  await browser?.close()
}
