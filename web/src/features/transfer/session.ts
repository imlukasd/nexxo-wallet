// nexxo-fp: 7ba0926e
import { amount, batchReceipt, fields, handle, intentKey, payable, pinReason, receipt, uuid,
  type BatchReceipt, type Line, type PinReason, type Receipt } from '../../api/contract.ts'
import { apiError, parseJSON, readJSON, request } from '../../api/http.ts'
import { dropDraft, newDraft, saveDraft } from './draft.ts'

type SessionOptions = {
  actorId: string
  origin: string
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
  send: (request: Request) => Promise<Response>
  isCurrent?: () => boolean
}

// A list brings the key of its draft. A single transfer gets one when it is confirmed.
type Review = Readonly<{ actorId: string; to: string; amount: string } | { actorId: string; key: string; lines: readonly Line[] }>
// Both kinds share one slot, so a tab has one open payment. A page from before
// batches cannot read version 2 and blocks instead of starting another payment.
type Intent = Readonly<{ version: 1; actor: string; key: string; to: string; amount: string }
  | { version: 2; actor: string; key: string; lines: readonly Line[] }>
type Settled<T> = T extends unknown ? Omit<T, 'key' | 'actorId'> : never
export type BatchDecision = Settled<BatchReceipt>
type Decision = Settled<Receipt> | BatchDecision
type TransferState =
  | { phase: 'idle' }
  | { phase: 'sending' | 'checking' | 'unknown'; intent: Intent; note?: string; reason?: PinReason }
  // The PIN did not approve a first request. Nothing was sent and nothing is pending.
  | { phase: 'refused'; reason: PinReason; batch?: true }
  | { phase: 'denied' | 'posted'; receipt: Decision; cleanupFailed: boolean }
  // A list is long, so the page keeps it readable when it can no longer be sent.
  | { phase: 'blocked'; note: string; lines?: readonly Line[]; initialReadFailed?: boolean }
  | { phase: 'rejected'; note: string; batch?: true }
  | { phase: 'reauth' }

export type State = TransferState

function validIntent(value: unknown, actorId: string): value is Intent {
  return ((fields(value, 'version actor key to amount') && value.version === 1 && handle(value.to) && amount(value.amount)) ||
    (fields(value, 'version actor key lines') && value.version === 2 && payable(value.lines))) &&
    value.actor === actorId && uuid(value.actor) && intentKey(value.key)
}

type Content = Readonly<Line | { lines: readonly Line[] }>
const plain = ({ to, amount }: Line): Line => ({ to, amount })
const content = (from: Content): Content => 'lines' in from ? { lines: from.lines.map(plain) } : plain(from)
// The order of the lines belongs to the instruction, as it does for the server.
const same = (a: Content, b: Content) => JSON.stringify(content(a)) === JSON.stringify(content(b))

const admission = new Map([
  [400, 'invalid_request'], [401, 'unauthorized'], [403, 'forbidden'],
  [413, 'too_large'], [415, 'unsupported_media'], [429, 'rate_limited'],
])
const storageError = 'Transfer storage is unavailable or invalid. Check activity before starting another transfer.'
const unsent = 'This tab could not save the payment in its storage, so nothing was sent. Reload before you try again.'
const conflict = 'The receipt does not match this transfer. Sending is blocked. Check activity and the original instructions.'
const lookupOnly = 'Only receipt checks are available for this transfer. Check activity before continuing.'
class StorageReadError extends Error {}
type Pending = { original: Intent; lookupOnlyId?: string; markerConflict?: boolean }
// The adapter survives account switches within this document. Index by actor,
// since even the key in the stored payment can be the field that changed.
const pendingByTab = new WeakMap<SessionOptions['storage'], Map<string, Pending>>()

export function createTransferSession(options: SessionOptions) {
  const { actorId, storage, origin, send, isCurrent = () => true } = options
  const slot = 'nexxo:pending:' + actorId
  const guard = slot + ':lookup-only'
  const pending = pendingByTab.get(storage) ?? new Map<string, Pending>()
  pendingByTab.set(storage, pending)
  let state: State = { phase: 'idle' }
  let revision = 0

  function read(name: string) {
    try {
      return storage.getItem(name)
    } catch {
      throw new StorageReadError()
    }
  }

  function restore(): Intent | null {
    const original = pending.get(actorId)?.original
    const raw = read(slot)
    if (raw === null && !original) {
      if (read(guard) !== null) throw new Error('Missing guarded intent')
      return null
    }
    try {
      const value = raw === null ? null : parseJSON(raw)
      if (!validIntent(value, actorId)) throw new Error('Invalid pending record')
      if (original && (original.key !== value.key || !same(original, value))) {
        throw new Error('Intent changed')
      }
      if (original) return original
      // A record was observed even if the following marker read fails.
      // Keep this evidence across React remounts in the same tab.
      const restored = Object.freeze(value)
      pending.set(actorId, { original: restored })
      return restored
    } catch (error) {
      // A contradictory record must never become the next trusted baseline.
      if (original && !pending.get(actorId)?.markerConflict) restrict(original)
      throw error
    }
  }

  function stuck(note: string, intent: object | undefined = pending.get(actorId)?.original): State {
    return { phase: 'blocked', note, ...(intent && 'lines' in intent && { lines: intent.lines as readonly Line[] }) }
  }

  function unchanged(intent: Intent) {
    return restore() === intent
  }

  function clear(intent: Intent) {
    try {
      if (!unchanged(intent)) return false
      storage.removeItem(slot)
      if (storage.getItem(slot) !== null) return false
      if (storage.getItem(guard) !== null) storage.removeItem(guard)
      pending.delete(actorId)
      return true
    } catch {
      return false
    }
  }

  function restrict(intent: Intent, id = '') {
    const known = pending.get(actorId)?.lookupOnlyId || id
    pending.set(actorId, { original: intent, lookupOnlyId: known })
    try {
      storage.setItem(guard, JSON.stringify({ key: intent.key, id: known, ...content(intent) }))
    } catch {
      // Keep the known result on screen even when the tab cannot persist the guard.
    }
  }

  function restriction(intent: Intent) {
    const saved = pending.get(actorId)
    const previous = saved?.lookupOnlyId
    const raw = read(guard)
    if (raw !== null) {
      // Keep evidence before decoding. A later empty read cannot undo a conflict.
      pending.set(actorId, { original: intent, lookupOnlyId: previous ?? '', markerConflict: true })
      const marker = parseJSON(raw)
      // Older tabs only recorded the key and known decision ID.
      if ((!fields(marker, 'key id') && !fields(marker, 'lines' in intent ? 'key id lines' : 'key id to amount')) ||
          marker.key !== intent.key || (marker.id !== '' && !uuid(marker.id)) ||
          ('to' in marker && !same(intent, marker as Line)) ||
          ('lines' in marker && !(payable(marker.lines) && same(intent, { lines: marker.lines })))) throw new Error('Invalid recovery marker')
      if (previous && marker.id && marker.id !== previous) throw new Error('Decision changed')
      const id = previous || marker.id
      pending.set(actorId, { original: intent, lookupOnlyId: id })
      return id
    }
    if (saved?.markerConflict) throw new Error('Recovery marker disappeared')
    return previous
  }

  // Nothing was stored under this key. A list becomes a draft again before its
  // only other copy is deleted.
  function release(intent: Intent) {
    return (!('lines' in intent) || saveDraft(storage, { ...newDraft(actorId, intent.lines.map(line => ({ ...line, problem: null }))), key: intent.key })) &&
      clear(intent)
  }

  function settle(intent: Intent, result: Receipt | BatchReceipt) {
    const { id } = result
    let receipt: Decision
    let moved = true
    if ('lines' in result) {
      const { outcome, total, currency } = result
      // A refusal is final for its key, so the list goes on under a new one.
      // A paid list must not come back as a draft.
      moved = result.outcome === 'posted' ? dropDraft(storage, actorId) : saveDraft(storage, newDraft(actorId, result.lines))
      receipt = { id, outcome, total, currency, lines: result.lines } as BatchDecision
    } else {
      const { outcome, to, amount, currency } = result
      receipt = { id, outcome, to, amount, currency }
    }
    const cleanupFailed = !(moved && clear(intent))
    if (cleanupFailed) restrict(intent, id)
    state = { phase: receipt.outcome === 'posted' ? 'posted' : 'denied', receipt, cleanupFailed }
  }

  async function attempt(intent: Intent, action: 'first' | 'retry' | 'lookup', extra: { known?: string; pin?: string } = {}) {
    const { known, pin } = extra
    const lookup = action === 'lookup'
    const batch = 'lines' in intent
    const kind = batch && { batch }
    const attemptId = ++revision
    state = { phase: lookup ? 'checking' : 'sending', intent }
    const current = () => isCurrent() && revision === attemptId
    const uncertain = (note?: string): State => known === undefined
      ? { phase: 'unknown', intent, note }
      : stuck(lookupOnly, intent)
    try {
      const path = batch ? lookup ? 'batch-receipt' : 'batches' : lookup ? 'receipt' : 'transfers'
      const response = await send(request(origin, path, {
        actor: intent.actor, key: intent.key,
        body: lookup ? undefined : { ...content(intent), pin },
      }))
      const data = await readJSON(response)
      if (!current()) return
      const status = response.status
      const reason = status === 403 && !lookup ? pinReason(data) : undefined
      if (reason) {
        // Refusing a retry settles nothing, so its key stays in use.
        state = action === 'retry' ? { phase: 'unknown', intent, reason } :
          release(intent) ? { phase: 'refused', reason, ...kind } : stuck(storageError, intent)
        return
      }
      if (status === 401 || status === 403) {
        if (action === 'first' && apiError(data, admission.get(status) ?? '')) release(intent)
        state = { phase: 'reauth' }
        return
      }
      if (status === 409 || (data && typeof data === 'object' && 'currency' in data && data.currency !== 'VND')) {
        restrict(intent, known)
        state = stuck(conflict, intent)
        return
      }
      const answer = (batch ? batchReceipt(data) : receipt(data)) ? data as Receipt | BatchReceipt : null
      if (answer && (lookup ? status === 200 : status === 201 || status === 422)) {
        if (answer.actorId !== actorId || answer.key !== intent.key || !same(intent, answer) || (known && answer.id !== known) ||
            (!lookup && (status === 201) !== (answer.outcome === 'posted'))) {
          restrict(intent, known)
          state = stuck(conflict, intent)
          return
        }
        settle(intent, answer)
        return
      }
      const code = admission.get(status)
      // One second means a busy server, not a limit that this user reached.
      const note = status !== 429 ? undefined : response.headers.get('Retry-After') === '1' ?
        'The server is busy. Try again in a moment.' : 'Too many attempts. Wait before trying again.'
      // Rejection of a retry cannot settle the earlier attempt.
      if (action === 'first' && code && apiError(data, code)) {
        state = release(intent)
          ? { phase: 'rejected', note: note ?? 'Request rejected. Review the details and try again.', ...kind }
          : stuck(storageError, intent)
        return
      }
      state = uncertain(note)
    } catch {
      if (current()) state = uncertain()
    }
  }

  async function confirm(review: Review, pin?: string) {
    if (!isCurrent() || !['idle', 'rejected', 'refused'].includes(state.phase)) return
    if (review.actorId !== actorId || !uuid(actorId)) {
      state = { phase: 'reauth' }
      return
    }
    const batch = 'lines' in review
    if (batch ? !intentKey(review.key) || !payable(review.lines.map(plain)) : !amount(review.amount) || !handle(review.to)) {
      state = { phase: 'rejected', note: batch ? 'Check the recipients and amounts.' : 'Check the recipient and amount.', ...(batch && { batch }) }
      return
    }
    let note = storageError
    try {
      const existing = restore()
      if (existing) {
        state = stuck(lookupOnly, existing)
        return
      }
      // No earlier payment is open, and this one is sent last.
      note = batch ? unsent + ' Copy the list first, a reload may lose it.' : unsent
      const intent: Intent = Object.freeze(batch ? { version: 2, actor: actorId, key: review.key, lines: review.lines.map(plain) } :
        { version: 1, actor: actorId, key: crypto.randomUUID(), to: review.to, amount: review.amount })
      storage.setItem(slot, JSON.stringify(intent))
      pending.set(actorId, { original: intent })
      if (!unchanged(intent)) throw new Error('Storage verification failed')
      // The list moves: from here on it is an open payment and no longer a draft.
      if (batch && !dropDraft(storage, actorId)) throw new Error('Draft remains')
      // attempt changes phase synchronously, before the first await.
      return attempt(intent, 'first', { pin })
    } catch {
      state = stuck(note, review)
    }
  }

  async function checkReceipt() {
    if (!isCurrent() || !['idle', 'unknown', 'reauth', 'blocked'].includes(state.phase)) return
    const initial = state.phase === 'idle' || (state.phase === 'blocked' && state.initialReadFailed === true)
    try {
      const intent = restore()
      if (intent) return attempt(intent, 'lookup', { known: restriction(intent) })
      if (initial || state.phase === 'reauth') state = { phase: 'idle' }
    } catch (error) {
      state = { ...stuck(storageError), phase: 'blocked', note: storageError,
        initialReadFailed: initial && !pending.has(actorId) && error instanceof StorageReadError }
    }
  }

  // The first retry goes without a PIN: a decided transfer needs none.
  async function retrySameTransfer(pin?: string) {
    if (!isCurrent() || state.phase !== 'unknown') return
    try {
      if (!unchanged(state.intent) || restriction(state.intent) !== undefined) throw new Error('Intent changed')
      return attempt(state.intent, 'retry', { pin })
    } catch {
      state = stuck(storageError, state.intent)
    }
  }

  return {
    // A live view may change between calls. Narrow only a single captured snapshot.
    get state(): Readonly<{ phase: State['phase']; receipt?: Decision }> {
      return 'receipt' in state ? state : { phase: state.phase }
    },
    snapshot: () => state,
    confirm, checkReceipt, retrySameTransfer,
    interrupt() {
      if (state.phase !== 'sending' && state.phase !== 'checking') return false
      ++revision
      state = { phase: 'unknown', intent: state.intent }
      return true
    },
    dismiss() {
      if (state.phase === 'rejected' || state.phase === 'refused' ||
          ((state.phase === 'posted' || state.phase === 'denied') && !state.cleanupFailed)) {
        state = { phase: 'idle' }
      }
    },
  }
}
