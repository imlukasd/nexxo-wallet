// nexxo-fp: 66e3448f
export type Identity = { id: string; handle: string }
export type Movement = {
  id: string
  amount: string
  recordedAt: string
} & ({ direction: 'seed'; counterparty: null } | { direction: 'in' | 'out'; counterparty: string })
export type Wallet = { balance: string; currency: 'VND'; items: Movement[]; next: string | null }
export type Outcome = 'posted' | 'recipient_not_found' | 'insufficient_funds' | 'self_transfer'
export type Receipt = {
  id: string
  actorId: string
  key: string
  to: string
  amount: string
  currency: 'VND'
  outcome: Outcome
}

export function fields(value: unknown, names: string): value is Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false
  const keys = names.split(' ')
  return Object.keys(value).length === keys.length && keys.every(key => Object.hasOwn(value, key))
}

export function uuid(value: unknown): value is string {
  return typeof value === 'string' && /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(value)
}

export function intentKey(value: unknown): value is string {
  return uuid(value) && value[14] === '4' && /^[89ab]$/.test(value.charAt(19))
}

export function handle(value: unknown): value is string {
  return typeof value === 'string' && /^[a-z0-9_]{3,20}$/.test(value)
}

export function amount(value: unknown): value is string {
  return typeof value === 'string' && /^([1-9][0-9]{0,5}|1000000)$/.test(value)
}

// The least a new payment can be. Receipts and history from before this rule can hold less.
export const minTransfer = 10_000n
export function sendable(value: unknown): value is string {
  return amount(value) && BigInt(value) >= minTransfer
}

// The month the wallet was opened, and whether this user has paid it before.
export type Recipient = { handle: string; since: string; paidBefore: boolean }
export function recipient(value: unknown, name: string): value is Recipient {
  return fields(value, 'handle since paidBefore') && value.handle === name && typeof value.paidBefore === 'boolean' &&
    typeof value.since === 'string' && /^\d{4}-(0[1-9]|1[0-2])$/.test(value.since)
}

export type PinState = { state: 'none' | 'active' | 'locked'; triesLeft: number }
export function pinState(value: unknown): value is PinState {
  return fields(value, 'state triesLeft') && ['none', 'active', 'locked'].includes(String(value.state)) &&
    Number.isInteger(value.triesLeft) && Number(value.triesLeft) >= 0 && Number(value.triesLeft) <= 5
}

function moment(value: unknown): value is string {
  return typeof value === 'string' && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/.test(value) && !Number.isNaN(Date.parse(value))
}

// AI assistants that this user connected. Without an endpoint the server has none.
export type AgentConnection = { id: string; name: string; createdAt: string; expiresAt: string; lastUsedAt: string | null; canPrepare: boolean }
function agentConnection(value: Record<string, unknown>) {
  return uuid(value.id) && typeof value.name === 'string' && moment(value.createdAt) && moment(value.expiresAt) &&
    (value.lastUsedAt === null || moment(value.lastUsedAt)) && typeof value.canPrepare === 'boolean'
}
export type AgentList = { endpoint: string | null; items: AgentConnection[] }
export function agentList(value: unknown): value is AgentList {
  return fields(value, 'endpoint items') && (value.endpoint === null || typeof value.endpoint === 'string') &&
    Array.isArray(value.items) && value.items.every(item => fields(item, 'id name createdAt expiresAt lastUsedAt canPrepare') && agentConnection(item))
}

export type NewAgentToken = AgentConnection & { token: string }
export function newAgentToken(value: unknown): value is NewAgentToken {
  return fields(value, 'id name createdAt expiresAt lastUsedAt canPrepare token') && agentConnection(value) &&
    typeof value.token === 'string' && /^nxw_[A-Za-z0-9_-]{43}$/.test(value.token)
}

// An assistant that wants to sign in, as the server understood its request.
// Both addresses come from the server, never from the request itself.
export type ApprovalReview = { client: string; host: string; local: boolean; prepare: boolean; valid: boolean; refuseUrl: string }
const webAddress = (value: unknown): value is string => typeof value === 'string' && /^https?:\/\//.test(value)
export function approvalReview(value: unknown): value is ApprovalReview {
  return fields(value, 'client host local prepare valid refuseUrl') && typeof value.client === 'string' && typeof value.host === 'string' &&
    typeof value.local === 'boolean' && typeof value.prepare === 'boolean' && typeof value.valid === 'boolean' && webAddress(value.refuseUrl)
}
export function approved(value: unknown): value is { redirectUrl: string } {
  return fields(value, 'redirectUrl') && webAddress(value.redirectUrl)
}

// Why a new transfer was refused. A refusal says nothing about an earlier
// request with the same key.
const pinReasons = ['pin_not_set', 'pin_required', 'pin_incorrect', 'pin_locked'] as const
export type PinReason = typeof pinReasons[number]
export function pinReason(value: unknown): PinReason | undefined {
  return pinReasons.find(reason => fields(value, 'error') && value.error === reason)
}

export function identity(value: unknown): Identity {
  if (fields(value, 'user') && fields(value.user, 'id handle') &&
      uuid(value.user.id) && handle(value.user.handle)) {
    return { id: value.user.id, handle: value.user.handle }
  }
  throw new Error('Invalid identity')
}

function movement(value: unknown): value is Movement {
  if (!fields(value, 'id direction amount recordedAt counterparty') || !uuid(value.id) ||
      typeof value.recordedAt !== 'string' ||
      !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|\+00:00)$/.test(value.recordedAt) ||
      Number.isNaN(Date.parse(value.recordedAt)) ||
      new Date(value.recordedAt).toISOString().slice(0, 10) !== value.recordedAt.slice(0, 10)) return false
  if (value.direction === 'seed') return value.counterparty === null && value.amount === '1000000'
  return (value.direction === 'out' || value.direction === 'in') && handle(value.counterparty) && amount(value.amount)
}

export function wallet(value: unknown): Wallet {
  if (fields(value, 'balance currency items next') && value.currency === 'VND' &&
      typeof value.balance === 'string' && /^(0|[1-9][0-9]*)$/.test(value.balance) &&
      Array.isArray(value.items) && value.items.length <= 20 && value.items.every(movement) &&
      new Set(value.items.map(item => item.id)).size === value.items.length &&
      (value.next === null || (uuid(value.next) && value.items.length === 20 && value.items.at(-1)?.id === value.next))) {
    return { balance: value.balance, currency: 'VND', items: value.items, next: value.next }
  }
  throw new Error('Invalid wallet')
}

// Entries that were selected by time or direction. There is no balance beside them.
export type ActivityPage = { items: Movement[]; next: string | null }
export function activityPage(value: unknown): ActivityPage {
  if (fields(value, 'items next') && Array.isArray(value.items) && value.items.length <= 20 && value.items.every(movement) &&
      new Set(value.items.map(item => item.id)).size === value.items.length &&
      (value.next === null || (uuid(value.next) && value.items.length === 20 && value.items.at(-1)?.id === value.next))) {
    return { items: value.items, next: value.next }
  }
  throw new Error('Invalid activity')
}

export type Period = { from: string; to: string; sent: string; received: string; openingCredit: string; count: number; balance: string }
export type Balances = { opening: string; periods: Period[] }
const whole = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9][0-9]*)$/.test(value)
// The figures must be about the periods that were asked for, and each balance must follow from the one before.
export function balances(value: unknown, edges: readonly number[]): Balances {
  if (!fields(value, 'currency opening periods') || value.currency !== 'VND' || !whole(value.opening) ||
      !Array.isArray(value.periods) || value.periods.length !== edges.length - 1) throw new Error('Invalid balances')
  const at = (moment: unknown, index: number) => typeof moment === 'string' && Date.parse(moment) === (edges[index] ?? NaN) * 1000
  let balance = BigInt(value.opening)
  const periods = value.periods.map((item: unknown, index): Period => {
    if (!fields(item, 'from to sent received openingCredit count balance') || !at(item.from, index) || !at(item.to, index + 1) ||
        !whole(item.sent) || !whole(item.received) || !whole(item.openingCredit) || !whole(item.balance) ||
        !Number.isSafeInteger(item.count) || Number(item.count) < 0) throw new Error('Invalid balances')
    balance += BigInt(item.received) + BigInt(item.openingCredit) - BigInt(item.sent)
    if (balance !== BigInt(item.balance)) throw new Error('Balances do not add up')
    return { from: String(item.from), to: String(item.to), sent: item.sent, received: item.received, openingCredit: item.openingCredit, count: Number(item.count), balance: item.balance }
  })
  return { opening: value.opening, periods }
}

export function receipt(value: unknown): value is Receipt {
  return fields(value, 'id actorId key to amount currency outcome') && uuid(value.id) &&
    uuid(value.actorId) && intentKey(value.key) && handle(value.to) && amount(value.amount) &&
    value.currency === 'VND' && (value.outcome === 'posted' || value.outcome === 'insufficient_funds' ||
    value.outcome === 'recipient_not_found' || value.outcome === 'self_transfer')
}

export type Line = { to: string; amount: string }
export const maxLines = 20
export const maxTotal = 1_000_000n
export function sum(lines: readonly Line[]) {
  return lines.reduce((total, line) => total + BigInt(line.amount), 0n)
}

// What one key and one PIN may pay: 2 to 20 different people, within the limit.
export function payable(value: unknown): value is Line[] {
  return Array.isArray(value) && value.length >= 2 && value.length <= maxLines &&
    value.every(line => fields(line, 'to amount') && handle(line.to) && amount(line.amount)) &&
    new Set(value.map(line => line.to)).size === value.length && sum(value) <= maxTotal
}

export type Problem = 'recipient_not_found' | 'self_transfer'
export function problem(value: unknown): value is Problem {
  return value === 'recipient_not_found' || value === 'self_transfer'
}

// What an assistant may prepare: one person, or a list that one PIN can pay.
export function preparable(value: unknown): value is Line[] {
  return payable(value) || (Array.isArray(value) && value.length === 1 &&
    value.every(line => fields(line, 'to amount') && handle(line.to) && amount(line.amount)))
}

const intentStates = ['awaiting', 'posted', 'refused', 'dismissed', 'expired'] as const
const intentReasons = ['insufficient_funds', 'recipient_not_found', 'self_transfer', 'line_refused'] as const
export type IntentState = typeof intentStates[number]
export type PreparedIntent = {
  id: string
  // Pays this intent. Only an open one still has it.
  key: string | null
  state: IntentState
  reason: typeof intentReasons[number] | null
  preparedBy: string
  total: string
  currency: 'VND'
  lines: (Line & { lastPaidAt: string | null })[]
  transactionIds: string[]
  createdAt: string
  expiresAt: string
}
export function preparedIntent(value: unknown): value is PreparedIntent {
  if (!fields(value, 'id key state reason preparedBy total currency lines transactionIds createdAt expiresAt') || !uuid(value.id) ||
      typeof value.preparedBy !== 'string' || value.preparedBy === '' || value.currency !== 'VND' ||
      !moment(value.createdAt) || !moment(value.expiresAt) || !Array.isArray(value.lines) || !Array.isArray(value.transactionIds) ||
      !value.lines.every(line => fields(line, 'to amount lastPaidAt') && (line.lastPaidAt === null || moment(line.lastPaidAt)))) return false
  const lines = value.lines.map(({ to, amount }) => ({ to, amount }))
  return preparable(lines) && value.total === sum(lines).toString() && intentStates.some(state => state === value.state) &&
    (value.state === 'awaiting' ? intentKey(value.key) : value.key === null) &&
    (value.state === 'refused' ? intentReasons.some(reason => reason === value.reason) : value.reason === null) &&
    value.transactionIds.length === (value.state === 'posted' ? lines.length : 0) && value.transactionIds.every(uuid)
}

type BatchHead = { id: string; actorId: string; key: string; total: string; currency: 'VND' }
export type BatchReceipt = BatchHead & (
  | { outcome: 'posted'; lines: (Line & { id: string })[] }
  | { outcome: 'insufficient_funds' | 'line_refused'; lines: (Line & { problem: Problem | null })[] })

// All lines were paid or none was. Anything in between is no answer.
export function batchReceipt(value: unknown): value is BatchReceipt {
  if (!fields(value, 'id actorId key outcome total currency lines') || !uuid(value.id) || !uuid(value.actorId) ||
      !intentKey(value.key) || value.currency !== 'VND' || !Array.isArray(value.lines)) return false
  const lines: unknown[] = value.lines
  const plain = lines.map(line => line && typeof line === 'object' && 'to' in line && 'amount' in line ?
    { to: line.to, amount: line.amount } : null)
  if (!payable(plain) || value.total !== sum(plain).toString()) return false
  if (value.outcome === 'posted') {
    const ids = lines.map(line => fields(line, 'id to amount') && uuid(line.id) ? line.id : null)
    return !ids.includes(null) && new Set(ids).size === ids.length
  }
  const problems = lines.map(line => fields(line, 'to amount problem') ? line.problem : undefined)
  return problems.every(reason => reason === null || problem(reason)) &&
    (value.outcome === 'line_refused' ? problems.some(problem) : value.outcome === 'insufficient_funds' && !problems.some(problem))
}

const numberFormat = new Intl.NumberFormat('en-US')
export function grouped(digits: string) {
  return numberFormat.format(BigInt(digits))
}

export function vnd(digits: string) {
  return grouped(digits) + ' VND'
}
