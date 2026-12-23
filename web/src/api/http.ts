// nexxo-fp: d99d2c31
import { fields } from './contract.ts'

export function request(origin: string, path: string, options: {
  actor?: string
  key?: string
  recipient?: string
  body?: object
} = {}) {
  const headers = new Headers({ Accept: 'application/json' })
  if (options.actor) headers.set('X-Actor-ID', options.actor)
  if (options.key) headers.set('Idempotency-Key', options.key)
  if (options.recipient) headers.set('X-Recipient', options.recipient)
  if (options.body) {
    headers.set('Content-Type', 'application/json')
    headers.set('X-Wallet-Request', '1')
  }
  return new Request(new URL('/v1/' + path, origin), {
    method: options.body ? 'POST' : 'GET',
    mode: 'same-origin',
    credentials: 'same-origin',
    redirect: 'error',
    cache: 'no-store',
    headers,
    body: options.body ? JSON.stringify(options.body) : undefined,
    signal: AbortSignal.timeout(15000),
  })
}

// In valid JSON each colon outside a string introduces one object member.
// Parsing collapses duplicate names (including escaped aliases), so the two
// counts differ exactly when a member was lost. Arrays contribute no keys.
export function parseJSON(source: string): unknown {
  let members = 0
  const data: unknown = JSON.parse(source, (_name, value: unknown) => {
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      members += Object.keys(value).length
    }
    return value
  })
  let quoted = false
  for (let i = 0; i < source.length; i++) {
    const char = source[i]
    if (quoted && char === '\\') i++
    else if (char === '"') quoted = !quoted
    else if (!quoted && char === ':') members--
  }
  if (members !== 0) throw new Error('Ambiguous JSON object')
  return data
}

export async function readJSON(response: Response): Promise<unknown> {
  if (!/^application\/json(?:;|$)/i.test(response.headers.get('Content-Type') ?? '')) return undefined
  try {
    return parseJSON(await response.text())
  } catch {
    return undefined
  }
}

// Milliseconds to add to this device's clock to get server time, within about a
// second. Go and any proxy send Date. Without it the device clock has to do.
export function clockSkew(response: Response) {
  const skew = Date.parse(response.headers.get('Date') ?? '') - Date.now()
  return Number.isNaN(skew) ? 0 : skew
}

// Seconds until the server ends an unused session. Asking does not extend it.
export function sessionSeconds(response: Response) {
  const value = response.headers.get('X-Session-Seconds') ?? ''
  return /^\d{1,5}$/.test(value) ? Number(value) : null
}

export function apiError(value: unknown, error: string) {
  return fields(value, 'error') && value.error === error
}
