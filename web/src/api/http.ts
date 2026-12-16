// nexxo-fp: d99d2c31
import { fields } from './contract.ts'

export function request(origin: string, path: string, options: {
  actor?: string
  key?: string
  body?: object
} = {}) {
  const headers = new Headers({ Accept: 'application/json' })
  if (options.actor) headers.set('X-Actor-ID', options.actor)
  if (options.key) headers.set('Idempotency-Key', options.key)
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

export async function readJSON(response: Response): Promise<unknown> {
  if (!/^application\/json(?:;|$)/i.test(response.headers.get('Content-Type') ?? '')) return undefined
  try {
    return await response.json()
  } catch {
    return undefined
  }
}

export function apiError(value: unknown, error: string) {
  return fields(value, 'error') && value.error === error
}
