// nexxo-fp: 3a1405a9
import { useState } from 'react'
import { sum, vnd } from '../../api/contract.ts'
import { Disclosure, Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { Lines, people } from './Batch.tsx'
import { Flow, Payee, type Funds } from './Flow.tsx'
import { PinGate, PinScreen, type SavePin } from './Pin.tsx'
import type { State } from './session.ts'

type OpenState = Exclude<State, { phase: 'idle' | 'posted' | 'denied' | 'refused' }>

// A transfer without a final answer. The wording never claims that it failed.
export function Status({ state, actor, funds, check, retry, savePin, edit, close, activity }: {
  state: OpenState
  actor: string
  funds: Funds
  check: () => void
  retry: (pin?: string) => void
  savePin: SavePin
  edit: () => void
  close: () => void
  activity: () => void
}) {
  const waiting = state.phase === 'sending' || state.phase === 'checking'
  const title = state.phase === 'sending' ? 'Sending transfer…' : state.phase === 'checking' ? 'Checking receipt…' :
    state.phase === 'unknown' ? 'Outcome unknown' : state.phase === 'closed' ? 'Nothing was paid' : state.phase === 'blocked' ? 'Transfer needs attention' : 'Request interrupted'
  // An assistant can also prepare a list with one person, which reads like a transfer.
  const batch = 'intent' in state && 'lines' in state.intent && state.intent.lines.length > 1
  const again = batch ? 'Retry same list' : 'Retry same transfer'
  const [choosing, setChoosing] = useState<'first' | 'locked' | null>(null)
  const [fresh, setFresh] = useState(false)
  if (choosing && state.phase === 'unknown') {
    return <Flow funds={funds} close={close} top={<span className="fill muted small">Transfer PIN</span>}>
      <PinScreen locked={choosing === 'locked'} to={'lines' in state.intent ? people(state.intent.lines) : state.intent.to} save={savePin} back={() => setChoosing(null)} done={() => {
        setFresh(true)
        setChoosing(null)
      }} />
    </Flow>
  }
  return <Flow funds={funds} coin close={close} closable={!waiting} top={<span className="fill muted small">Transfer status</span>}>
    <header className="row"><Title dialog>{title}</Title></header>
    {'intent' in state && <>
      {'to' in state.intent && <Payee handle={state.intent.to} note="Recipient" />}
      <div className={waiting ? 'reviewSum waitingSum' : 'reviewSum'}>{vnd('lines' in state.intent ? sum(state.intent.lines).toString() : state.intent.amount)}</div>
    </>}
    {waiting && <p className="hint">{state.phase === 'sending' ? 'Keep this tab open until the wallet confirms the result.' :
      'Looking for the original receipt. Nothing is sent again.'}</p>}
    {waiting && 'lines' in state.intent && <Lines lines={state.intent.lines} />}
    {state.phase === 'unknown' && <>
      <p className="caveat" role="status"><Icon name="warning" />
        <span>{batch ? 'These payments may' : 'This transfer may'} already have been recorded. Keep this tab open so it can check again. {state.note}</span></p>
      {/* A long list would push the warning out of sight. */}
      {'lines' in state.intent && <Lines lines={state.intent.lines} />}
      <div className="end">
        <button type="button" className="submit" onClick={check}>Check again</button>
        <p className="hint">Retrying uses the same instructions and may send the money for the first time.</p>
        {state.reason ? <PinGate actor={actor} reason={state.reason} earlier fresh={fresh} ready label={again}
          choose={locked => setChoosing(locked ? 'locked' : 'first')} submit={pin => {
            setFresh(false)
            retry(pin)
          }} /> :
          <button type="button" className="finish" onClick={() => retry()}>{again}</button>}
        <button type="button" className="naked" onClick={activity}>View activity</button>
        <Disclosure />
      </div>
    </>}
    {state.phase === 'closed' && <>
      <p className="caveat" role="status"><Icon name="clock" />
        <span>This prepared transfer was declined or its time is over. No money moved, and none will.</span></p>
      <div className="end"><button type="button" className="submit" onClick={close}>Done</button><Disclosure /></div>
    </>}
    {(state.phase === 'blocked' || state.phase === 'rejected' || state.phase === 'reauth') && <>
      <p className="caveat" role="alert"><Icon name="warning" /><span>{state.phase === 'reauth' ?
        'Your session changed. Check for a saved transfer before continuing.' : state.note}</span></p>
      {state.phase === 'blocked' && state.lines && <>
        <p className="hint">This is the list you confirmed.</p>
        <Lines lines={state.lines} />
      </>}
      <div className="end">
        {state.phase === 'rejected' ? <button type="button" className="submit" onClick={edit}>{state.prepared ? 'Back to review' : state.batch ? 'Edit list' : 'Edit transfer'}</button> :
          <button type="button" className="submit" onClick={check}>Check again</button>}
        <button type="button" className="naked" onClick={close}>Back to wallet</button>
        <Disclosure />
      </div>
    </>}
    {waiting && <div className="end"><Disclosure /></div>}
  </Flow>
}
