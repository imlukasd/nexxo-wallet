// nexxo-fp: f002b624
import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type FormEvent, type ReactNode } from 'react'
import { amount, grouped, handle, minTransfer, recipient, sendable, vnd, type PinReason, type Recipient } from '../../api/contract.ts'
import { apiError, readJSON, request } from '../../api/http.ts'
import { Disclosure, Fact, IconButton, Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { useMobile } from '../../media.ts'
import { reveal } from '../../motion.ts'
import { contacts, sentRecently, type Entry } from '../wallet/ledger.ts'
import { Contact } from '../wallet/People.tsx'
import { Flow, Payee, type Funds } from './Flow.tsx'
import { PinGate, PinScreen, type SavePin } from './Pin.tsx'

export type Draft = { to: string; amount: string }
export type Step = 0 | 1 | 2
const steps = ['Recipient', 'Amount', 'Review'] as const
export const handleRule = 'Use 3–20 lowercase letters, numbers or underscores.'
const amountRule = 'Enter 10,000 to 1,000,000 VND. Digits only, no leading zeros or separators.'
export const amountHint = (value: string) => amount(value) ? 'The smallest transfer is 10,000 VND.' : amountRule

type Props = {
  actorId: string
  funds: Funds
  list: readonly Entry[]
  skew: number
  draft: Draft
  step: Step
  leaving: boolean
  change: (draft: Draft) => void
  go: (step: Step) => void
  several: () => void
  leave: () => void
  resume: () => void
  discard: () => void
  // Why the PIN did not approve the last attempt.
  reason?: PinReason
  savePin: SavePin
  confirm: (pin: string) => void
}

type Lookup = 'checking' | 'missing' | 'unavailable' | Recipient

// Ask once per choice. This is a hint: the transfer resolves the handle again,
// so a failed or slow lookup never blocks one.
function useLookup(actor: string, to: string, chosen: boolean): Lookup {
  const [found, setFound] = useState<{ to: string; result: Lookup } | null>(null)
  useEffect(() => {
    if (!chosen) return
    let current = true
    async function look(): Promise<Lookup> {
      const response = await fetch(request(location.origin, 'recipient', { actor, recipient: to }), { signal: AbortSignal.timeout(3000) })
      const body = await readJSON(response)
      if (response.status === 404 && apiError(body, 'recipient_not_found')) return 'missing'
      return response.status === 200 && recipient(body, to) ? body : 'unavailable'
    }
    look().catch((): Lookup => 'unavailable').then(result => { if (current) setFound({ to, result }) })
    return () => {
      current = false
      setFound(null)
    }
  }, [actor, to, chosen])
  return found?.to === to ? found.result : 'checking'
}

export const month = new Intl.DateTimeFormat('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' })

export function Send(props: Props) {
  const { actorId, funds, list, skew, draft, step, leaving, change, go, several, leave, resume, discard, reason, savePin, confirm } = props
  const body = useRef<HTMLDivElement>(null)
  const previous = useRef<Step | null>(null)
  const mobile = useMobile()
  // Choosing a PIN takes the place of the review and returns to it.
  const [choosing, setChoosing] = useState<'first' | 'locked' | null>(null)
  const [fresh, setFresh] = useState(false)
  const lookup = useLookup(actorId, draft.to, step > 0)

  useLayoutEffect(() => {
    const from = previous.current
    previous.current = step
    if (from === null || from === step) return
    const direction = from > step ? -1 : 1
    // Between amount and review the recipient card stays still.
    if (from && step) {
      for (const part of body.current?.querySelectorAll('header h2,.amountField,.reviewSum,.facts,.presets,.hint,.end,.repeat') ?? []) {
        reveal(part, direction)
      }
    } else reveal(body.current, direction)
  }, [step])

  useEffect(() => {
    if (leaving || choosing) return
    // On a phone, opening the keyboard first would hide the step.
    // The review puts its own focus on the PIN after a refusal.
    if (step === 2 && (reason || fresh)) return
    const field = mobile || step === 2 ? null : body.current?.querySelector<HTMLElement>('input:not([type=checkbox])')
    const target = field ?? body.current?.querySelector<HTMLElement>('h2')
    target?.focus({ preventScroll: true })
  }, [step, leaving, choosing, fresh, mobile, reason])

  return <Flow funds={funds} ref={body} close={leave} inert={leaving}
    top={choosing ? <span className="fill muted small">Transfer PIN</span> : <ol className="steps fill" aria-label="Steps">{steps.map((name, index) =>
      <li key={name} className={index < step ? 'past' : index === step ? 'here' : ''}
        aria-current={index === step ? 'step' : undefined}>{name}</li>)}</ol>}
    overlay={leaving && <div className="discard" role="group" aria-labelledby="discard-title"><div>
      <Icon name="edit" size={25} /><h2 id="discard-title">Discard transfer?</h2><p>The recipient and amount will be cleared.</p>
      <button type="button" className="submit" autoFocus onClick={resume}>Keep editing</button>
      <button type="button" className="naked" onClick={discard}>Discard transfer</button>
    </div></div>}>
    {choosing ? <PinScreen locked={choosing === 'locked'} to={draft.to} save={savePin} back={() => setChoosing(null)}
      done={() => {
        setFresh(true)
        setChoosing(null)
      }} /> : <>
    <header className="row">
      {(step > 0 || handle(draft.to)) && <IconButton icon="prev" label="Back"
        onClick={() => go(step === 0 ? 1 : step === 1 ? 0 : 1)} />}
      <Title dialog focus={false}>{step === 2 ? 'Review transfer' : 'Send money'}</Title>
    </header>
    {step === 0 && <Recipient key="to" funds={funds} list={list} several={several} choose={to => {
      change({ ...draft, to })
      go(1)
    }} />}
    {step === 1 && <Amount key="amount" funds={funds} list={list} draft={draft} lookup={lookup} change={change} go={go} />}
    {step === 2 && <Review key="review" funds={funds} list={list} skew={skew} draft={draft} lookup={lookup} go={go}
      gate={ready => <PinGate actor={actorId} reason={reason} fresh={fresh} ready={ready} label={'Send ' + vnd(draft.amount)}
        choose={locked => {
          setFresh(false)
          setChoosing(locked ? 'locked' : 'first')
        }} submit={confirm} />} />}
    </>}
  </Flow>
}

// A pasted line break is dropped by the input, which could join two numbers.
export function multiline(event: ClipboardEvent, reject: () => void) {
  if (!/[\r\n]/.test(event.clipboardData.getData('text'))) return
  event.preventDefault()
  reject()
}

function Recipient({ funds, list, several, choose }: {
  funds: Funds; list: readonly Entry[]; several: () => void; choose: (to: string) => void
}) {
  const [text, setText] = useState('')
  const [checked, setChecked] = useState(false)
  const field = useRef<HTMLInputElement>(null)
  // The field shows an @, so accept one when it is typed or pasted as well.
  const to = text.replace(/^@/, '')
  const own = to === funds.handle
  const known = contacts(list)
  const matches = known.filter(name => name.includes(to.toLowerCase()))
  const invalid = checked && !handle(to)

  function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    // Enter takes exactly what was typed and never a suggestion.
    if (handle(to) && !own) choose(to)
    else field.current?.focus()
  }
  return <form onSubmit={submit} noValidate>
    <div className="lookup"><div className="field"><Icon name="search" />
      <input ref={field} aria-label="Recipient handle" aria-describedby="to-info" aria-invalid={invalid} required
        placeholder="Enter or search a handle" autoComplete="off" autoCapitalize="none" spellCheck={false}
        value={text} onPaste={event => multiline(event, () => {
          setText('')
          setChecked(true)
        })} onChange={event => {
          setText(event.target.value)
          setChecked(false)
        }} />
    </div></div>
    <p id="to-info" className={invalid ? 'hint error' : 'hint'} aria-live="polite">{own ? 'This is your own wallet.' :
      checked || (text && !handle(to)) ? handleRule : ''}</p>
    {!text && <button type="button" className="ghost several" onClick={several}><Icon name="people" size={17} />Pay several people</button>}
    {handle(to) && !own && !known.includes(to) && <>
      <div className="listTitle">New recipient</div>
      <div className="choices"><button className="opt row">
        <span className="avatar fresh" aria-hidden="true"><Icon name="send" size={17} /></span>
        <span className="fill"><span className="ell">{to}</span><small>Not in your loaded history. Check the spelling.</small></span>
        <Icon name="next" size={16} />
      </button></div>
    </>}
    {matches.length > 0 && <>
      <div className="listTitle split"><span>{to ? 'Matching contacts' : 'Recent contacts'}</span>
        <small>Demo VND · no cash value</small></div>
      <div className="choices">{matches.map(name => <Contact key={name} handle={name} list={list}
        hidden={funds.hidden} choose={() => choose(name)} />)}</div>
    </>}
    {!known.length && !text && <div className="choices"><div className="empty">
      <Icon name="people" size={24} /><h3>No contacts yet</h3><p>Ask the other person for their exact handle.</p>
    </div></div>}
    {!matches.length && <div className="end"><Disclosure /></div>}
  </form>
}

function Missing({ to }: { to: string }) {
  return <p className="hint error" role="alert">No wallet is named {to}. Check the spelling.</p>
}

function Amount({ funds, list, draft, lookup, change, go }: {
  funds: Funds; list: readonly Entry[]; draft: Draft; lookup: Lookup; change: (draft: Draft) => void; go: (step: Step) => void
}) {
  const [checked, setChecked] = useState(false)
  const field = useRef<HTMLInputElement>(null)
  const value = draft.amount
  const valid = sendable(value)
  const invalid = !valid && (checked || value !== '')
  const balance = funds.data ? BigInt(funds.data.balance) : null
  const left = valid && balance !== null ? balance - BigInt(value) : null
  const last = list.find(item => item.direction === 'out' && item.counterparty === draft.to)?.amount
  const presets = [...new Set(['50000', '100000', '200000', ...(last && !funds.hidden ? [last] : [])])]

  function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    if (valid && lookup !== 'missing') go(2)
    else field.current?.focus()
  }
  // Only a hint from the last loaded balance. The server decides when the transfer is sent.
  const hint = balance !== null && balance < minTransfer && !funds.hidden ? 'You need at least 10,000 VND to send money.' : !valid ? amountHint(value) : left === null || funds.hidden ? vnd(value) :
    left < 0n ? `${vnd(value)} · more than your last loaded balance` : `${vnd(value)} · ${vnd(left.toString())} left after sending`

  return <form onSubmit={submit} noValidate>
    <Payee handle={draft.to} note="Recipient" change={() => go(0)} />
    {lookup === 'missing' && <Missing to={draft.to} />}
    <label className={'amountField' + (value ? ' filled' : '') + (value.length > 10 ? ' tiny' : value.length > 7 ? ' compact' : '')}>
      <input ref={field} aria-label="Amount in VND" aria-describedby="amount-info" aria-invalid={invalid} required
        inputMode="numeric" autoComplete="off" placeholder="0" value={value}
        onPaste={event => multiline(event, () => {
          change({ ...draft, amount: '' })
          setChecked(true)
        })} onChange={event => {
          change({ ...draft, amount: event.target.value })
          setChecked(false)
        }} /><span className="currencySign" aria-hidden="true">VND</span>
    </label>
    <p id="amount-info" className={'hint' + (invalid ? ' error' : left !== null && left < 0n && !funds.hidden ? ' caution' : '')}
      aria-live="polite">{hint}</p>
    <div className="presets row" role="group" aria-label="Quick amounts">{presets.map(digits =>
      <button type="button" key={digits} className={digits === value ? 'chosen' : ''}
        disabled={balance !== null && BigInt(digits) > balance} onClick={() => {
          change({ ...draft, amount: digits })
          field.current?.focus({ preventScroll: true })
        }}>{digits === last && !funds.hidden ? 'Last · ' : ''}{grouped(digits)}</button>)}</div>
    <div className="end"><Disclosure />
      <button className={valid && lookup !== 'missing' ? 'submit' : 'submit unready'}>Review transfer</button></div>
  </form>
}

function Review({ funds, list, skew, draft, lookup, go, gate }: {
  funds: Funds; list: readonly Entry[]; skew: number; draft: Draft; lookup: Lookup; go: (step: Step) => void; gate: (ready: boolean) => ReactNode
}) {
  const [settled, setSettled] = useState(false)
  // History can arrive while this step is open, so only the time is frozen.
  const [opened] = useState(() => Date.now())
  const repeated = sentRecently(list, draft.to, draft.amount, opened + skew)
  const [accepted, setAccepted] = useState(false)
  const ready = settled && (!repeated || accepted) && lookup !== 'missing' && lookup !== 'checking'
  // This button replaces the previous one in place. A second tap must not cross steps.
  useEffect(() => {
    const timer = setTimeout(() => setSettled(true), 420)
    return () => clearTimeout(timer)
  }, [])
  const after = funds.data ? BigInt(funds.data.balance) - BigInt(draft.amount) : null

  return <>
    <Payee handle={draft.to} note="Recipient" change={() => go(0)} />
    <div className="reviewSum split"><span>{vnd(draft.amount)}</span>
      <button type="button" className="link" onClick={() => go(1)}><Icon name="edit" size={16} />Edit</button></div>
    <dl className="facts">
      <Fact name="From">{funds.handle}</Fact>
      <Fact name="To">{draft.to}</Fact>
      {typeof lookup === 'object' && <Fact name="Wallet opened">{month.format(new Date(lookup.since + '-01T00:00:00Z'))}</Fact>}
      <Fact name="Estimated balance after">{funds.hidden ? 'Hidden' : after === null ? 'Unavailable' :
        after < 0n ? 'Not enough at last refresh' : vnd(after.toString())}</Fact>
    </dl>
    {lookup === 'missing' && <Missing to={draft.to} />}
    {lookup === 'checking' && <p className="hint" role="status">Checking this recipient…</p>}
    {lookup === 'unavailable' && <p className="hint caution" role="status">Could not check this recipient. Make sure the handle is right.</p>}
    {typeof lookup === 'object' && !lookup.paidBefore && <p className="hint caution" role="status">
      This is your first transfer to {draft.to}. Confirm the handle with them first.</p>}
    <p className="hint">Check the handle carefully. A confirmed transfer cannot be undone.</p>
    {!funds.data && !funds.busy && <p className="hint caution" role="status">Could not check your recent transfers. Make sure you have not sent this already.</p>}
    {repeated && <label className="repeat"><input type="checkbox" checked={accepted}
      onChange={event => setAccepted(event.target.checked)} />
      <span>You sent {vnd(draft.amount)} to {draft.to} in the last 10 minutes. I want to send it again.</span></label>}
    <div className="end"><Disclosure />{gate(ready)}</div>
  </>
}
