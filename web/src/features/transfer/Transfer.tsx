// nexxo-fp: ab1ea60b
import { useRef, useState, type FormEvent } from 'react'
import { amount, handle, vnd, type Identity, type Outcome } from '../../api/contract.ts'
import { Arrow, Disclosure, Reference, Title } from '../../components.tsx'
import type { State } from './session.ts'

export type Draft = { actorId: string; to: string; amount: string }

type Props = {
  user: Identity
  draft: Draft
  review: (value: Draft) => void
  cancel: () => void
}

export function Editor({ user, draft, review, cancel }: Props) {
  const [to, setTo] = useState(draft.to)
  const [value, setValue] = useState(draft.amount)
  const [checked, setChecked] = useState(false)
  const recipient = useRef<HTMLInputElement>(null)
  const money = useRef<HTMLInputElement>(null)

  function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    if (!handle(to)) recipient.current?.focus()
    else if (!amount(value)) money.current?.focus()
    else review({ actorId: user.id, to, amount: value })
  }

  return <form onSubmit={submit} noValidate>
    <button type="button" className="text" onClick={cancel}><Arrow back /> Back to wallet</button>
    <Title>Send money</Title>
    <Disclosure />
    <label htmlFor="to">Recipient handle</label>
    <input ref={recipient} id="to" autoComplete="off" autoCapitalize="none" spellCheck={false}
      aria-invalid={checked && !handle(to)} aria-describedby="to-info" required
      onPaste={event => {
        if (/[\r\n]/.test(event.clipboardData.getData('text'))) {
          event.preventDefault()
          setTo('')
          setChecked(true)
        }
      }}
      value={to} onChange={event => setTo(event.target.value)} />
    <small id="to-info" className={checked && !handle(to) ? 'error' : ''}>
      Use 3–20 lowercase letters, numbers or underscores.
    </small>
    <label htmlFor="amount">Amount in VND</label>
    <input ref={money} id="amount" inputMode="numeric" autoComplete="off" aria-describedby="amount-info"
      aria-invalid={checked && !amount(value)} required
      onPaste={event => {
        if (/[\r\n]/.test(event.clipboardData.getData('text'))) {
          event.preventDefault()
          setValue('')
          setChecked(true)
        }
      }}
      value={value} onChange={event => setValue(event.target.value)} />
    <small id="amount-info" className={checked && !amount(value) ? 'error' : ''} aria-live="polite">
      {amount(value) ? vnd(value) : 'Enter 1 to 1,000,000 VND. Digits only, no leading zeros or separators.'}
    </small>
    <button className="primary wide">Review transfer <Arrow /></button>
  </form>
}

function Details({ user, to, digits }: { user: Identity; to: string; digits: string }) {
  return <>
    <p className="sum">{vnd(digits)}</p>
    <Disclosure />
    <dl>
      <div><dt>From</dt><dd>{user.handle}</dd></div>
      <div><dt>To</dt><dd>{to}</dd></div>
    </dl>
  </>
}

export function Review({ user, draft, edit, confirm }: {
  user: Identity; draft: Draft; edit: () => void; confirm: () => void
}) {
  return <>
    <button className="text" onClick={edit}><Arrow back /> Edit</button>
    <Title>Review transfer</Title>
    <Details user={user} to={draft.to} digits={draft.amount} />
    <p className="hint">Check the handle carefully. A confirmed transfer cannot be undone.</p>
    <button className="primary wide" onClick={confirm}>Send {vnd(draft.amount)} <Arrow /></button>
  </>
}

const explanations: Record<Outcome, string> = {
  posted: 'The transfer was recorded.',
  self_transfer: 'You cannot send money to your own wallet.',
  recipient_not_found: 'The recipient handle was not found.',
  insufficient_funds: 'There was not enough money in your wallet.',
}

export function Result({ state, user, check, retry, home, refreshError }: {
  state: State; user: Identity; check: () => void; retry: () => void; home: () => void; refreshError: boolean
}) {
  if (state.phase === 'posted' || state.phase === 'denied') {
    const posted = state.phase === 'posted'
    const receipt = state.receipt
    return <>
      <Title>{posted ? 'Transfer recorded' : 'Transfer declined'}</Title>
      {!posted && <p role="alert">{explanations[receipt.outcome]} No money moved.</p>}
      <Details user={user} to={receipt.to} digits={receipt.amount} />
      <Reference id={receipt.id} />
      {state.cleanupFailed && <p role="alert">The saved transfer could not be cleared. Keep this receipt and reload to check it again. Do not resend it.</p>}
      {refreshError && <p role="alert">{posted ? 'Transfer recorded. Balance refresh failed.' : 'Balance refresh failed.'}</p>}
      <button className="primary wide" onClick={home}>Back to wallet</button>
    </>
  }
  if (state.phase === 'blocked' || state.phase === 'rejected' || state.phase === 'reauth') {
    return <>
      <Title>{state.phase === 'blocked' ? 'Transfer needs attention' : 'Request interrupted'}</Title>
      <Disclosure />
      <p role="alert">{state.phase === 'reauth' ? 'Your session changed. Check for a saved transfer before continuing.' : state.note}</p>
      {state.phase !== 'rejected' && <button className="text wide" onClick={check}>Check again</button>}
      <button className="primary wide" onClick={home}>Back to wallet</button>
    </>
  }
  if (!('intent' in state)) return null
  const unknown = state.phase === 'unknown'
  return <>
    <Title>{unknown ? 'Outcome unknown' : state.phase === 'sending' ? 'Sending transfer…' : 'Checking receipt…'}</Title>
    <Details user={user} to={state.intent.to} digits={state.intent.amount} />
    {unknown && <>
      <p className="warning" role="status">This transfer may already have been recorded. {state.note}</p>
      <button className="primary wide" onClick={check}>Check again</button>
      <p className="hint">Retrying uses the same instructions and may send the money for the first time.</p>
      <button className="secondary wide" onClick={retry}>Retry same transfer</button>
      <button className="text wide" onClick={home}>View activity</button>
    </>}
  </>
}
