// nexxo-fp: 2eaecbec
import { expect, test } from '@playwright/test'
import { alice, mockApi, openAccount } from './fixture.ts'

// From the independent review: the server also answers 503 when the database made the token but its answer got lost.
test('AGENT-03: a server error does not deny a connection that may exist', async ({ page }) => {
  const api = await mockApi(page)
  api.user = alice
  let list = true
  await page.route('**/v1/agent-tokens', route => {
    if (route.request().method() === 'GET' && list) return route.fulfill({ json: { endpoint: 'http://localhost:8082/mcp', items: [] } })
    list = false
    return route.fulfill({ status: 503, json: { error: 'unavailable' } })
  })
  await page.goto('/')
  await openAccount(page, 'alice')
  await page.getByRole('button', { name: 'Connect an AI assistant' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Claude')
  await page.getByLabel('Password', { exact: true }).fill('synthetic demo passphrase')
  await page.getByRole('button', { name: 'Create connection' }).click()
  await expect(page.getByRole('dialog').getByRole('alert')).toContainText('may have been created')
  await expect(page.getByRole('dialog')).not.toContainText('No connection was created')
})
