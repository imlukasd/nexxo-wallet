// nexxo-fp: cf9b07ef
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { amount, handle, maxLines, maxTotal, payable, recipient, sendable, sum, vnd, type Line, type PinReason, type Problem } from '../../api/contract.ts'
import { apiError, readJSON, request } from '../../api/http.ts'
import type { Cover } from '../../appearance.ts'
import { Avatar, Brand, CopyID, Disclosure, Fact, IconButton, Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { Seal } from '../../Seal.tsx'
import { sentRecently, type Entry } from '../wallet/ledger.ts'
import { blankLine, filled, type BatchDraft, type DraftLine } from './draft.ts'
import { Flow, type Funds } from './Flow.tsx'
import { PinGate, PinScreen, type SavePin } from './Pin.tsx'
import { amountHint, handleRule, month, multiline } from './Send.tsx'
import type { BatchDecision } from './session.ts'
import { Demo, Paper, useArrival } from './Slip.tsx'

export const people = (lines: readonly unknown[]) => lines.length === 1 ? '1 person' : lines.length + ' people'

export function Lines({ lines }: { lines: readonly (Line & { problem?: Problem | null; id?: string })[] }) {
  return <ul className="payees">{lines.map(line => <li key={line.to} className={line.problem ? 'row bad' : 'row'}>
    <Avatar handle={line.to} />
    <span className="fill"><span className="name">{line.to}</span>
      {line.problem && <small>{line.problem === 'self_transfer' ? 'Your own wallet' : 'Handle not found'}</small>}</span>
    <span className="sumOf">{vnd(line.amount)}</span>{line.id && <Seal id={line.id} />}</li>)}</ul>
}

type Answer = 'missing' | 'unavailable' | { paidBefore: boolean; since?: string }
type Check = Answer | 'checking'
export type Found = Map<string, Answer>

export async function ask(actor: string, name: string): Promise<Answer> {
  const response = await fetch(request(location.origin, 'recipient', { actor, recipient: name }), { signal: AbortSignal.timeout(3000) })
  const body = await readJSON(response)
  if (response.status === 404 && apiError(body, 'recipient_not_found')) return 'missing'
  return response.status === 200 && recipient(body, name) ? { paidBefore: body.paidBefore, since: body.since } : 'unavailable'
}

// The server answers 30 of these a minute, shared with single transfers. So
// wait until the name is finished, never ask about somebody this user has paid in the loaded history and
// keep who was found for as long as this wallet is open. Handles never change.
// Only a name that the server refused later is asked again. This is a hint: the
// server resolves every name when the list is sent.
function useNames(actor: string, lines: readonly DraftLine[], list: readonly Entry[], own: string, found: Found) {
  const [answers, setAnswers] = useState<ReadonlyMap<string, Answer>>(() =>
    new Map([...found].filter(([name]) => !lines.some(line => line.to === name && line.problem))))
  const asked = useRef(new Set<string>())
  // Money from somebody says nothing about paying them, and older entries may not be loaded.
  const paid = new Set(list.filter(entry => entry.direction === 'out').map(entry => entry.counterparty))
  const open = [...new Set(lines.map(line => line.to))].filter(name => handle(name) && name !== own && !paid.has(name) && !answers.has(name)).join(' ')
  const look = useCallback(() => {
    for (const name of open ? open.split(' ') : []) {
      if (asked.current.has(name)) continue
      asked.current.add(name)
      void ask(actor, name).catch((): Answer => 'unavailable').then(answer => {
        if (typeof answer === 'object') found.set(name, answer)
        setAnswers(old => new Map(old).set(name, answer))
      })
    }
  }, [actor, open, found])
  useEffect(() => {
    const timer = setTimeout(look, 400)
    return () => clearTimeout(timer)
  }, [look])
  const check = (name: string): Check => paid.has(name) ? { paidBefore: true } : answers.get(name) ?? 'checking'
  return { check, look }
}

// Only what is certain is shown while typing. Rules about an unfinished field wait for the review button.
function mistake(line: DraftLine, index: number, lines: readonly DraftLine[], own: string, check: (name: string) => Check, finished: boolean): { field: string; text: string; warning?: boolean } | null {
  const { to } = line
  if (to === own) return { field: 'to', text: 'This is your own wallet.' }
  if (handle(to) && lines.findIndex(other => other.to === to) < index) return { field: 'to', text: to + ' is already in this list.' }
  const refused = { field: 'to', text: `No wallet is named ${to}. Check the spelling.` }
  if (handle(to) && (check(to) === 'missing' || (line.problem && check(to) === 'checking'))) return refused
  if (finished && filled(line) && !handle(to)) return { field: 'to', text: handleRule }
  if (finished && filled(line) && !sendable(line.amount)) return { field: 'amount', text: amountHint(line.amount) }
  // The server's mark stays visible, but a check that failed cannot confirm it. Last, so it hides no other mistake.
  if (handle(to) && line.problem && check(to) === 'unavailable') return { ...refused, warning: true }
  return null
}

export function Batch({ actorId, funds, list, skew, found, draft, unsaved, reviewing, change, clear, review, back, leave, reason, savePin, confirm }: {
  actorId: string
  funds: Funds
  list: readonly Entry[]
  skew: number
  found: Found
  draft: BatchDraft
  // This tab cannot store the list, so a reload would lose it.
  unsaved: boolean
  reviewing: boolean
  change: (lines: readonly DraftLine[]) => void
  clear: (undo?: BatchDraft) => void
  review: (open: boolean) => void
  back: () => void
  leave: () => void
  reason?: PinReason
  savePin: SavePin
  confirm: (pin: string) => void
}) {
  const [choosing, setChoosing] = useState<'first' | 'locked' | null>(null)
  const [fresh, setFresh] = useState(false)
  const { check, look } = useNames(actorId, draft.lines, list, funds.handle, found)
  const lines = draft.lines.filter(filled)
  return <Flow funds={funds} close={leave} top={<span className="fill muted small">{choosing ? 'Transfer PIN' : 'One PIN, everybody or nobody'}</span>}>
    {choosing ? <PinScreen locked={choosing === 'locked'} to={people(lines)} save={savePin} back={() => setChoosing(null)} done={() => {
      setFresh(true)
      setChoosing(null)
    }} /> : <>
      <header className="row"><IconButton icon="prev" label="Back" onClick={reviewing ? () => review(false) : back} />
        <Title dialog>{reviewing ? 'Review list' : 'Pay several people'}</Title></header>
      {reviewing ? <Review funds={funds} list={list} skew={skew} lines={lines.map(({ to, amount }) => ({ to, amount }))} check={check} resumed={fresh || reason !== undefined} edit={() => review(false)}
        gate={(ready, consent) => <PinGate actor={actorId} reason={reason} fresh={fresh} ready={ready} consent={consent}
          label={`Pay ${people(lines)} ${vnd(sum(lines).toString())}`} choose={locked => {
            setFresh(false)
            setChoosing(locked ? 'locked' : 'first')
          }} submit={confirm} />} /> :
        <Compose funds={funds} draft={draft} unsaved={unsaved} check={check} look={look} change={change} clear={clear} done={() => review(true)} />}
    </>}
  </Flow>
}

function Compose({ funds, draft, unsaved, check, look, change, clear, done }: {
  funds: Funds
  draft: BatchDraft
  unsaved: boolean
  check: (name: string) => Check
  look: () => void
  change: (lines: readonly DraftLine[]) => void
  clear: (undo?: BatchDraft) => void
  done: () => void
}) {
  const [finished, setFinished] = useState(false)
  const [cleared, setCleared] = useState<BatchDraft | null>(null)
  const form = useRef<HTMLFormElement>(null)
  const next = useRef<string | null>(null)
  const { lines } = draft
  const used = lines.filter(filled)
  const mistakes = lines.map((line, index) => mistake(line, index, lines, funds.handle, check, finished))
  const total = sum(used.filter(line => amount(line.amount)))
  const left = funds.data ? BigInt(funds.data.balance) - total : null
  const listError = total > maxTotal ? 'One list can pay at most 1,000,000 VND.' : finished && used.length < 2 ? 'A list needs at least 2 people.' : ''

  // A control that disappears must not take the focus with it.
  useLayoutEffect(() => {
    if (next.current) form.current?.querySelector<HTMLElement>(`[name="${next.current}"]`)?.focus()
    next.current = null
  })
  function edit(index: number, part: Partial<Line>) {
    setCleared(null)
    // A mark belongs to the name that the server refused.
    change(lines.map((line, at) => at === index ? { ...line, ...part, problem: part.to === undefined ? line.problem : null } : line))
  }
  function submit(event: FormEvent) {
    event.preventDefault()
    setFinished(true)
    const found = lines.map((line, index) => mistake(line, index, lines, funds.handle, check, true))
    const first = found.findIndex(wrong => wrong && !wrong.warning)
    if (first >= 0) {
      form.current?.querySelector<HTMLElement>(`[name="${found[first]?.field}-${first}"]`)?.focus()
    } else if (payable(used.map(({ to, amount }) => ({ to, amount })))) done()
    else form.current?.querySelector<HTMLElement>('[name="amount-0"]')?.focus()
  }
  return <form ref={form} className="batch" onSubmit={submit} noValidate>
    <ol className="lines">{lines.map((line, index) => {
      const wrong = mistakes[index]
      const number = index + 1
      return <li key={index}><div className="row">
        <div className="field"><span className="at" aria-hidden="true">@</span>
          <input name={'to-' + index} aria-label={'Recipient ' + number} aria-invalid={wrong?.field === 'to'} aria-describedby={'line-' + index}
            placeholder="handle" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={64} value={line.to} onBlur={look}
            onPaste={event => multiline(event, () => edit(index, { to: '' }))}
            onChange={event => edit(index, { to: event.target.value.replace(/^@/, '') })} /></div>
        <div className="field sumField">
          <input name={'amount-' + index} aria-label={'Amount ' + number} aria-invalid={wrong?.field === 'amount'} aria-describedby={'line-' + index}
            placeholder="VND" inputMode="numeric" autoComplete="off" maxLength={64} value={line.amount}
            onPaste={event => multiline(event, () => edit(index, { amount: '' }))}
            onChange={event => edit(index, { amount: event.target.value })} /></div>
        <IconButton icon="close" size={16} label={'Remove line ' + number} onClick={() => {
          next.current = 'add'
          setCleared(null)
          change(lines.length === 1 ? [blankLine] : lines.filter((_, at) => at !== index))
        }} /></div>
        <p id={'line-' + index} className="hint error" aria-live="polite">{wrong?.text}</p>
      </li>
    })}</ol>
    <div className="row lineTools">
      <button type="button" name="add" className="ghost" disabled={lines.length >= maxLines} onClick={() => {
        next.current = 'to-' + lines.length
        change([...lines, blankLine])
      }}>Add person</button>
      {cleared ? <button type="button" className="link" onClick={() => {
        clear(cleared)
        setCleared(null)
      }}>Undo</button> : used.length > 0 && <button type="button" className="link" onClick={() => {
        next.current = 'add'
        setFinished(false)
        setCleared(draft)
        clear()
      }}>Clear list</button>}
    </div>
    <div className="end">
      {unsaved && <p className="hint caution" role="status">This tab cannot save your list. A reload would lose it.</p>}
      <p className={listError ? 'hint error' : left !== null && left < 0n && !funds.hidden ? 'hint caution' : 'hint'} aria-live="polite">
        {listError || `Total ${vnd(total.toString())}` + (left === null || funds.hidden ? '' : left < 0n ? ' · more than your last loaded balance' :
          ` · ${vnd(left.toString())} left after paying`)}</p>
      <button className="submit">Review list</button>
      <Disclosure />
    </div>
  </form>
}

function Review({ funds, list, skew, lines, check, resumed, edit, gate }: {
  funds: Funds; list: readonly Entry[]; skew: number; lines: readonly Line[]; check: (name: string) => Check
  // Back from a refused PIN or a new one, so show that part and not the first line.
  resumed: boolean; edit: () => void; gate: (ready: boolean, consent: () => boolean) => ReactNode
}) {
  const [opened] = useState(() => Date.now())
  const [accepted, setAccepted] = useState(false)
  const [asked, setAsked] = useState(false)
  const box = useRef<HTMLInputElement>(null)
  const end = useRef<HTMLDivElement>(null)
  useEffect(() => { if (resumed) end.current?.scrollIntoView({ block: 'end' }) }, [resumed])
  const total = sum(lines)
  const after = funds.data ? BigInt(funds.data.balance) - total : null
  const names = (keep: (answer: Check) => boolean) => lines.filter(line => keep(check(line.to))).map(line => line.to).join(', ')
  const missing = names(answer => answer === 'missing')
  const unchecked = names(answer => answer === 'unavailable')
  const first = lines.flatMap(({ to }) => {
    const answer = check(to)
    if (typeof answer !== 'object' || answer.paidBefore) return []
    return answer.since ? `${to} (wallet opened ${month.format(new Date(answer.since + '-01T00:00:00Z'))})` : to
  }).join(', ')
  const checking = names(answer => answer === 'checking') !== ''
  const repeated = lines.filter(line => sentRecently(list, line.to, line.amount, opened + skew))

  return <>
    <Lines lines={lines} />
    <dl className="facts">
      <Fact name="Total">{vnd(total.toString())}</Fact>
      <Fact name="Estimated balance after">{funds.hidden ? 'Hidden' : after === null ? 'Unavailable' :
        after < 0n ? 'Not enough at last refresh' : vnd(after.toString())}</Fact>
    </dl>
    <button type="button" className="link editList" onClick={edit}><Icon name="edit" size={16} />Edit list</button>
    {missing && <p className="hint error" role="alert">No wallet is named {missing}. Edit the list.</p>}
    {checking && <p className="hint" role="status">Checking these names…</p>}
    {unchecked && <p className="hint caution" role="status">Could not check {unchecked}. Make sure the spelling is right.</p>}
    {first && <p className="hint caution" role="status">This is your first transfer to {first}. Confirm the handles with them first.</p>}
    {!funds.data && !funds.busy && <p className="hint caution" role="status">Could not check your recent transfers. Make sure you have not paid this already.</p>}
    <p className="hint">Everybody is paid or nobody is. Confirmed payments cannot be undone.</p>
    {repeated.length > 0 && <label className="repeat"><input ref={box} type="checkbox" checked={accepted}
      onChange={event => setAccepted(event.target.checked)} />
      <span>You sent {repeated.map(line => `${vnd(line.amount)} to ${line.to}`).join(', ')} in the last 10 minutes. I want to pay again.</span></label>}
    {asked && !accepted && <p className="hint error" role="alert">Tick the box to pay again.</p>}
    <div ref={end} className="end afterList">{gate(!missing && !checking, () => {
      if (!repeated.length || accepted) return true
      setAsked(true)
      box.current?.focus()
      return false
    })}<Disclosure /></div>
  </>
}

// The answer to a list. The lines come from the server and were compared with what was sent.
export function BatchOutcome({ receipt, cover, hidden, cleanupFailed, refreshFailed, close, correct }: {
  receipt: BatchDecision
  cover: Cover
  hidden: boolean
  cleanupFailed: boolean
  refreshFailed: boolean
  close: () => void
  // Only the user's own list can be corrected here.
  correct?: () => void
}) {
  const slip = useArrival(true)
  const [status, setStatus] = useState('')
  const posted = receipt.outcome === 'posted'
  return <div className="slip" ref={slip}>
    <Paper title={posted ? 'Payments recorded' : 'Nobody was paid'} top={<Brand />} close={close} tick={posted ? 'check' : 'close'}
      tone={posted ? '' : 'muted'} total={(posted ? '−' : '') + vnd(receipt.total)} person={<span>{people(receipt.lines)}</span>}
      list={<Lines lines={receipt.lines} />} celebrate={posted ? cover : undefined}>
      <Fact name="Status">{posted ? 'Recorded' : 'Declined'}</Fact>
      <Demo />
      <Fact name="List ID"><CopyID id={receipt.id} of="list" copied={setStatus} /></Fact>
    </Paper>
    <div className="rControls">
      {!posted && <p className="caveat" role="alert"><Icon name="warning" /><span>{receipt.outcome === 'insufficient_funds' ?
        'There was not enough money in your wallet for the whole list.' : 'The marked people cannot be paid.'} No money moved.</span></p>}
      {cleanupFailed && <p className="caveat" role="alert"><Icon name="warning" />
        <span>The saved list could not be cleared. Keep this result and reload to check it again. Do not resend it.</span></p>}
      {refreshFailed && <p className="caveat" role="alert"><Icon name="warning" />
        <span>{posted ? 'Your payments are recorded. ' : ''}Balance refresh failed.</span></p>}
      {posted && !hidden && <p className="hint">Everybody sees an ordinary transfer from you. Each one has its own receipt in your activity.</p>}
      <div className="row rActions">
        {!posted && !cleanupFailed && correct && <button type="button" className="submit" onClick={correct}>Correct the list</button>}
        <button type="button" className={posted || cleanupFailed || !correct ? 'submit' : 'finish'} onClick={close}>Done</button>
      </div>
      <div className="rStatus" role="status">{status}</div>
    </div>
  </div>
}
