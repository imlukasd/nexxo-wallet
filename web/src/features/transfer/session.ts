// nexxo-fp: 7ba0926e
import { amount, fields, handle, intentKey, receipt, uuid, type Receipt } from '../../api/contract.ts'
import { apiError, readJSON, request } from '../../api/http.ts'

type SessionOptions = {
  actorId: string
  origin: string
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
  send: (request: Request) => Promise<Response>
  isCurrent?: () => boolean
}

type Review = Readonly<{ actorId: string; to: string; amount: string }>
type Intent = Readonly<{ version: 1; actor: string; key: string; to: string; amount: string }>
type Decision = Omit<Receipt, 'key' | 'actorId'>
type TransferState =
  | { phase: 'idle' }
  | { phase: 'sending' | 'checking' | 'unknown'; intent: Intent; note?: string }
  | { phase: 'denied' | 'posted'; receipt: Decision; cleanupFailed: boolean }
  | { phase: 'blocked' | 'rejected'; note: string }
  | { phase: 'reauth' }

export type State = TransferState

function validIntent(value: unknown, actorId: string): value is Intent {
  return fields(value, 'version actor key to amount') && value.version === 1 &&
    value.actor === actorId && uuid(value.actor) && intentKey(value.key) &&
    handle(value.to) && amount(value.amount)
}

const admission = new Map([
  [400, 'invalid_request'], [401, 'unauthorized'], [403, 'forbidden'],
  [413, 'too_large'], [415, 'unsupported_media'], [429, 'rate_limited'],
])
const storageError = 'Transfer storage is unavailable or invalid. Check activity before starting another transfer.'
const conflict = 'The receipt does not match this transfer. Sending is blocked. Check activity and the original instructions.'
const lookupOnly = 'Only receipt checks are available for this transfer. Check activity before continuing.'
// A fallback for the current document if storage stops accepting writes.
const restricted = new Map<string, string>()

export function createTransferSession(options: SessionOptions) {
  const { actorId, storage, origin, send, isCurrent = () => true } = options
  const slot = 'nexxo:pending:' + actorId
  const guard = slot + ':lookup-only'
  let state: State = { phase: 'idle' }
  let revision = 0

  function restore(): Intent | null {
    const raw = storage.getItem(slot)
    if (raw === null) return null
    const value: unknown = JSON.parse(raw)
    if (!validIntent(value, actorId)) throw new Error('Invalid pending record')
    return Object.freeze(value)
  }

  function unchanged(intent: Intent) {
    const current = restore()
    return current?.key === intent.key && current.to === intent.to && current.amount === intent.amount
  }

  function clear(intent: Intent) {
    try {
      if (!unchanged(intent)) return false
      storage.removeItem(slot)
      if (storage.getItem(slot) !== null) return false
      restricted.delete(intent.key)
      if (storage.getItem(guard) !== null) storage.removeItem(guard)
      return true
    } catch {
      return false
    }
  }

  function restrict(intent: Intent, id = '') {
    const known = restricted.get(intent.key) || id
    restricted.set(intent.key, known)
    try {
      if (unchanged(intent)) storage.setItem(guard, JSON.stringify({ key: intent.key, id: known }))
    } catch {
      // Keep the known result on screen even when the tab cannot persist the guard.
    }
  }

  function restriction(intent: Intent) {
    const raw = storage.getItem(guard)
    if (raw !== null) {
      const marker: unknown = JSON.parse(raw)
      if (!fields(marker, 'key id') || !intentKey(marker.key) ||
          (marker.id !== '' && !uuid(marker.id))) throw new Error('Invalid recovery marker')
      if (marker.key === intent.key) restricted.set(intent.key, marker.id)
    }
    return restricted.get(intent.key)
  }

  function settle(intent: Intent, result: Receipt) {
    const { id, outcome, to, amount, currency } = result
    const cleanupFailed = !clear(intent)
    if (cleanupFailed) restrict(intent, id)
    state = {
      phase: outcome === 'posted' ? 'posted' : 'denied',
      receipt: { id, outcome, to, amount, currency },
      cleanupFailed,
    }
  }

  async function attempt(intent: Intent, action: 'first' | 'retry' | 'lookup', known?: string) {
    const lookup = action === 'lookup'
    const attemptId = ++revision
    state = { phase: lookup ? 'checking' : 'sending', intent }
    const current = () => isCurrent() && revision === attemptId
    const uncertain = (note?: string): State => known === undefined
      ? { phase: 'unknown', intent, note }
      : { phase: 'blocked', note: lookupOnly }
    try {
      const response = await send(request(origin, lookup ? 'receipt' : 'transfers', {
        actor: intent.actor, key: intent.key,
        body: lookup ? undefined : { to: intent.to, amount: intent.amount },
      }))
      const data = await readJSON(response)
      if (!current()) return
      const status = response.status
      if (status === 401 || status === 403) {
        if (action === 'first' && apiError(data, admission.get(status) ?? '')) clear(intent)
        state = { phase: 'reauth' }
        return
      }
      if (status === 409 || (data && typeof data === 'object' && 'currency' in data && data.currency !== 'VND')) {
        restrict(intent, known)
        state = { phase: 'blocked', note: conflict }
        return
      }
      if (receipt(data) && (lookup ? status === 200 : status === 201 || status === 422)) {
        if (data.actorId !== actorId || data.key !== intent.key || data.to !== intent.to ||
            data.amount !== intent.amount || (known && data.id !== known) ||
            (!lookup && (status === 201) !== (data.outcome === 'posted'))) {
          restrict(intent, known)
          state = { phase: 'blocked', note: conflict }
          return
        }
        settle(intent, data)
        return
      }
      const code = admission.get(status)
      const note = status === 429 ? 'Too many attempts. Wait before trying again.' : undefined
      // Rejection of a retry cannot settle the earlier attempt.
      if (action === 'first' && code && apiError(data, code)) {
        state = clear(intent)
          ? { phase: 'rejected', note: note ?? 'Request rejected. Review the details and try again.' }
          : { phase: 'blocked', note: storageError }
        return
      }
      state = uncertain(note)
    } catch {
      if (current()) state = uncertain()
    }
  }

  async function confirm(review: Review) {
    if (!isCurrent() || (state.phase !== 'idle' && state.phase !== 'rejected')) return
    if (review.actorId !== actorId || !uuid(actorId)) {
      state = { phase: 'reauth' }
      return
    }
    if (!amount(review.amount) || !handle(review.to)) {
      state = { phase: 'rejected', note: 'Check the recipient and amount.' }
      return
    }
    try {
      const existing = restore()
      if (existing) {
        state = { phase: 'blocked', note: lookupOnly }
        return
      }
      const intent: Intent = Object.freeze({
        version: 1, actor: actorId, key: crypto.randomUUID(), to: review.to, amount: review.amount,
      })
      storage.setItem(slot, JSON.stringify(intent))
      if (!unchanged(intent)) throw new Error('Storage verification failed')
      // attempt changes phase synchronously, before the first await.
      return attempt(intent, 'first')
    } catch {
      state = { phase: 'blocked', note: storageError }
    }
  }

  async function checkReceipt() {
    if (!isCurrent() || !['idle', 'unknown', 'reauth', 'blocked'].includes(state.phase)) return
    try {
      const intent = restore()
      if (state.phase === 'unknown' && !unchanged(state.intent)) throw new Error('Intent changed')
      if (intent) return attempt(intent, 'lookup', restriction(intent))
      if (state.phase === 'reauth') state = { phase: 'idle' }
    } catch {
      state = { phase: 'blocked', note: storageError }
    }
  }

  async function retrySameTransfer() {
    if (!isCurrent() || state.phase !== 'unknown') return
    try {
      if (!unchanged(state.intent) || restriction(state.intent) !== undefined) throw new Error('Intent changed')
      return attempt(state.intent, 'retry')
    } catch {
      state = { phase: 'blocked', note: storageError }
    }
  }

  return {
    // A live view may change between calls. Narrow only a single captured snapshot.
    get state(): Readonly<{ phase: State['phase']; receipt?: Decision }> {
      return 'receipt' in state ? state : { phase: state.phase }
    },
    snapshot: () => state,
    confirm, checkReceipt, retrySameTransfer,
    dismiss() {
      if (state.phase === 'rejected' ||
          ((state.phase === 'posted' || state.phase === 'denied') && !state.cleanupFailed)) {
        state = { phase: 'idle' }
      }
    },
  }
}
