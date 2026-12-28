// nexxo-fp: 47a03a01
import { useCallback, useEffect, useRef, useState, type RefObject } from 'react'
import { fields, preparedIntent, uuid, vnd, type IntentState, type PinReason, type PreparedIntent } from '../../api/contract.ts'
import { apiError, clockSkew, readJSON, request, retryNotice } from '../../api/http.ts'
import { Disclosure, Fact, Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { when } from '../wallet/ledger.ts'
import { ask, Lines, people, type Found } from './Batch.tsx'
import { Flow, type Funds } from './Flow.tsx'
import { PinGate, PinScreen, type SavePin } from './Pin.tsx'
import { month } from './Send.tsx'

// readAt is server time.
type Read = { intent: PreparedIntent; readAt: number }

// Transfers that an assistant prepared and that can still be paid.
export async function readWaiting(actor: string): Promise<readonly PreparedIntent[]> {
  const response = await fetch(request(location.origin, 'intents', { actor }))
  const body = await readJSON(response)
  if (response.status !== 200 || !fields(body, 'items') || !Array.isArray(body.items) || !body.items.every(preparedIntent)) {
    throw new Error('Prepared transfers unavailable')
  }
  return body.items
}

const payees = ({ lines }: PreparedIntent) => lines.length === 1 ? lines[0]?.to ?? '' : people(lines)

export function WaitingList({ items, hidden, open }: { items: readonly PreparedIntent[]; hidden: boolean; open: (id: string) => void }) {
  if (!items.length) return null
  return <section className="waitlist" aria-labelledby="waiting-title">
    <h2 id="waiting-title">Waiting for you</h2>
    <ul>{items.map(intent => {
      const what = (hidden ? 'a transfer' : vnd(intent.total)) + ' to ' + payees(intent)
      return <li key={intent.id} className="row"><Icon name="clock" />
        <span className="fill">{intent.preparedBy} prepared {what}. Open it to pay or decline.</span>
        <button type="button" className="link" aria-label={'Review ' + what} onClick={() => open(intent.id)}>Review</button></li>
    })}</ul>
  </section>
}

const refusals: Record<NonNullable<PreparedIntent['reason']>, string> = {
  insufficient_funds: 'There was not enough money in your wallet.',
  recipient_not_found: 'The recipient could not be found.',
  self_transfer: 'It would have paid your own wallet.',
  line_refused: 'Somebody in this list could not be paid.',
}
const endings: Record<Exclude<IntentState, 'awaiting' | 'refused'>, string> = {
  posted: 'This transfer was already paid. You can find it in your activity.',
  dismissed: 'You declined this transfer. Nothing can be paid with it any more.',
  expired: 'Its time is over. Ask your assistant to prepare it again.',
}

// The key and the lines come from the server and are paid as they are. There is
// no way to change them here, because one key belongs to one instruction.
export function Prepared({ actorId, id, funds, found, generation, reason, savePin, verify, answered, changed, close, confirm }: {
  actorId: string
  id: string
  funds: Funds
  found: Found
  generation: number
  reason?: PinReason
  savePin: SavePin
  verify: () => Promise<void>
  // The server said what this is, so a link to it is used up.
  answered: (id: string) => void
  changed: () => void
  close: () => void
  confirm: (intent: PreparedIntent & { key: string }, pin: string) => void
}) {
  const [read, setRead] = useState<Read | 'loading' | 'missing' | 'failed'>(uuid(id) ? 'loading' : 'missing')
  const [checking, setChecking] = useState(true)
  const [choosing, setChoosing] = useState<'first' | 'locked' | null>(null)
  const [fresh, setFresh] = useState(false)
  const [declining, setDeclining] = useState(false)
  const [problem, setProblem] = useState('')
  const latest = useRef(0)
  const refusedAccess = useRef(false)

  // Resolves to whether the answer is known.
  const load = useCallback(async () => {
    if (!uuid(id)) {
      answered(id)
      return false
    }
    const number = ++latest.current
    setChecking(true)
    let next: Read | 'missing' | 'failed' = 'failed'
    try {
      const response = await fetch(request(location.origin, 'intent?id=' + id, { actor: actorId }))
      const body = await readJSON(response)
      if (response.status === 200 && preparedIntent(body) && body.id === id) next = { intent: body, readAt: Date.now() + clockSkew(response) }
      else if (response.status === 404 && apiError(body, 'intent_not_found')) next = 'missing'
      else if ((response.status === 401 || response.status === 403) && !refusedAccess.current) {
        // Once is enough: checking the session loads this again.
        refusedAccess.current = true
        await verify()
      }
    } catch {
      // An older answer could miss a payment of the last minutes, so do not keep it.
    }
    if (number !== latest.current) return false
    setRead(next)
    setChecking(false)
    if (next !== 'failed') answered(id)
    return next !== 'failed'
  }, [actorId, id, verify, answered])
  // Another tab can have paid or declined it while this one was in the background.
  useEffect(() => {
    void load()
    const invalidate = () => { ++latest.current }
    return invalidate
  }, [load, generation])

  async function decline() {
    if (declining) return
    setDeclining(true)
    setProblem('')
    const unknown = 'We could not confirm that this transfer was declined. Check what it says now, then try again.'
    let failure = unknown
    try {
      const response = await fetch(request(location.origin, 'intents/dismiss', { actor: actorId, body: { id } }))
      const body = await readJSON(response)
      if (response.status === 200 && fields(body, 'state')) failure = ''
      else if (response.status === 429) failure = retryNotice(response.headers.get('Retry-After'))
    } catch {
      // It may have arrived. Reading the transfer again shows what happened.
    }
    // Never assume "declined": a payment in another tab can have been faster.
    setProblem(await load() ? failure : failure || unknown)
    setDeclining(false)
    changed()
  }

  if (choosing && typeof read === 'object') {
    return <Flow funds={funds} close={close} top={<span className="fill muted small">Transfer PIN</span>}>
      <PinScreen locked={choosing === 'locked'} to={payees(read.intent)} save={savePin} back={() => setChoosing(null)} done={() => {
        setFresh(true)
        setChoosing(null)
      }} />
    </Flow>
  }
  const top = <span className="fill muted small">Prepared transfer</span>
  if (typeof read !== 'object') {
    return <Flow funds={funds} close={close} top={top}>
      <header className="row"><Title dialog>{read === 'missing' ? 'Nothing to show' : 'Prepared transfer'}</Title></header>
      {read === 'loading' ? <p className="hint" role="status">Loading…</p> : <p className="caveat" role="alert"><Icon name="warning" />
        <span>{read === 'missing' ? 'This link does not open anything in your wallet.' : problem || 'We could not load this transfer. Nothing was sent.'}</span></p>}
      <div className="end">
        {read === 'failed' && <button type="button" className="submit" onClick={() => {
          setProblem('')
          void load()
        }}>Try again</button>}
        {read !== 'loading' && <button type="button" className={read === 'failed' ? 'naked' : 'submit'} onClick={close}>Done</button>}
        <Disclosure />
      </div>
    </Flow>
  }
  const { intent } = read
  const { key, state } = intent
  if (state !== 'awaiting' || key === null) {
    const paid = state === 'posted'
    return <Flow funds={funds} close={close} top={top}>
      <header className="row"><Title dialog>{paid ? 'Prepared transfer' : 'Nothing was paid'}</Title></header>
      <p className="caveat" role="status"><Icon name={paid ? 'check' : 'clock'} />
        <span>{state === 'refused' ? refusals[intent.reason ?? 'line_refused'] : endings[state === 'awaiting' ? 'expired' : state]}</span></p>
      <Lines lines={intent.lines} />
      <div className="end"><button type="button" className="submit" onClick={close}>Done</button><Disclosure /></div>
    </Flow>
  }
  return <Flow funds={funds} close={close} top={top}>
    <header className="row"><Title dialog>Review prepared transfer</Title></header>
    <Review actorId={actorId} read={read} funds={funds} found={found} reason={reason} fresh={fresh} checking={checking} declining={declining} problem={problem}
      decline={() => void decline()} choose={locked => {
        setFresh(false)
        setChoosing(locked ? 'locked' : 'first')
      }} confirm={pin => confirm({ ...intent, key }, pin)} />
  </Flow>
}

// The month in which each wallet was opened, for people this user has never paid.
// This is a hint: a failed check only leaves the month out.
function useOpened(actor: string, names: string, found: Found) {
  const [failed, setFailed] = useState<readonly string[]>([])
  const [, setCount] = useState(0)
  useEffect(() => {
    let current = true
    for (const name of names ? names.split(' ') : []) {
      if (found.has(name)) continue
      void ask(actor, name).catch(() => 'unavailable' as const).then(answer => {
        if (typeof answer === 'object') found.set(name, answer)
        if (!current) return
        if (typeof answer === 'object') setCount(count => count + 1)
        else setFailed(old => [...old, name])
      })
    }
    return () => { current = false }
  }, [actor, names, found])
  return (name: string) => {
    const answer = found.get(name)
    return typeof answer === 'object' && answer.since ? `wallet opened ${month.format(new Date(answer.since + '-01T00:00:00Z'))}` :
      failed.includes(name) ? 'could not check this wallet' : ''
  }
}

function Review({ actorId, read, funds, found, reason, fresh, checking, declining, problem, decline, choose, confirm }: {
  actorId: string
  read: Read
  funds: Funds
  found: Found
  reason?: PinReason
  fresh: boolean
  // Read again after the user came back. Paying waits for the answer.
  checking: boolean
  declining: boolean
  problem: string
  decline: () => void
  choose: (locked: boolean) => void
  confirm: (pin: string) => void
}) {
  const { intent, readAt } = read
  const { lines } = intent
  const strangers = lines.filter(line => line.lastPaidAt === null).map(line => line.to)
  // Any amount: the server says when, not how much. The loaded history may miss it.
  const recent = lines.filter(line => line.lastPaidAt !== null && readAt - Date.parse(line.lastPaidAt) < 600_000).map(line => line.to).join(', ')
  const opened = useOpened(actorId, strangers.join(' '), found)
  const first = strangers.map(name => name + (opened(name) && ` (${opened(name)})`)).join(', ')
  // A tick belongs to the names it was given for. They can change while this is open.
  const [knows, setKnows] = useState('')
  const [repeats, setRepeats] = useState('')
  const [asked, setAsked] = useState(false)
  const firstBox = useRef<HTMLInputElement>(null)
  const recentBox = useRef<HTMLInputElement>(null)
  const missing: RefObject<HTMLInputElement | null> | null = first && knows !== strangers.join(' ') ? firstBox :
    recent && repeats !== recent ? recentBox : null
  const after = funds.data ? BigInt(funds.data.balance) - BigInt(intent.total) : null
  const label = lines.length === 1 ? 'Send ' + vnd(intent.total) : `Pay ${people(lines)} ${vnd(intent.total)}`

  return <>
    <p className="hint by">Prepared by {intent.preparedBy}. No money has moved.</p>
    <Lines lines={lines} />
    <dl className="facts">
      <Fact name="Total">{vnd(intent.total)}</Fact>
      <Fact name="Estimated balance after">{funds.hidden ? 'Hidden' : after === null ? 'Unavailable' :
        after < 0n ? 'Not enough at last refresh' : vnd(after.toString())}</Fact>
      <Fact name="Can be paid until">{when(intent.expiresAt)}</Fact>
    </dl>
    <p className="hint">{lines.length > 1 && 'Everybody is paid or nobody is. '}Check every handle and amount. A confirmed payment cannot be undone. To
      change something, decline it and ask your assistant again.</p>
    {/* With a hidden balance this always shows, so that it says nothing about the balance. */}
    {(funds.hidden || (after !== null && after < 0n)) && <p className="caveat" role="status"><Icon name="warning" />
      <span>{funds.hidden ? 'Your balance is hidden, so check that it is enough.' : 'There may not be enough money.'} If the wallet refuses, this transfer
        ends and has to be prepared again.</span></p>}
    {first && <label className="repeat"><input ref={firstBox} type="checkbox" checked={knows === strangers.join(' ')}
      onChange={event => setKnows(event.target.checked ? strangers.join(' ') : '')} />
      <span>This is my first transfer to {first}. I checked with them that the handle is right.</span></label>}
    {recent && <label className="repeat"><input ref={recentBox} type="checkbox" checked={repeats === recent}
      onChange={event => setRepeats(event.target.checked ? recent : '')} />
      <span>I paid {recent} in the last 10 minutes. I want to pay again.</span></label>}
    {asked && missing && <p className="hint error" role="alert">Tick the box to continue.</p>}
    {checking && <p className="hint" role="status">Checking the latest payments…</p>}
    {problem && <p className="hint error" role="alert">{problem}</p>}
    <div className="end afterList">
      <PinGate actor={actorId} reason={reason} fresh={fresh} ready={!declining && !checking} consent={() => {
        if (!missing) return true
        setAsked(true)
        missing.current?.focus()
        return false
      }} label={label} choose={choose} submit={confirm} />
      <button type="button" className="naked" aria-disabled={declining} onClick={decline}>{declining ? 'Declining…' : 'Decline'}</button>
      <Disclosure />
    </div>
  </>
}
