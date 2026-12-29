// nexxo-fp: 55a8c938
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { vnd, type Outcome } from '../../api/contract.ts'
import type { Cover } from '../../appearance.ts'
import { Avatar, Brand, CopyID, Fact, IconButton, Title } from '../../components.tsx'
import { Glyphs } from '../../Glyphs.tsx'
import { Icon } from '../../icons.tsx'
import { calm, ease, reveal } from '../../motion.ts'
import { Seal } from '../../Seal.tsx'
import { fullTime, type Entry } from '../wallet/ledger.ts'

const explanations: Record<Exclude<Outcome, 'posted'>, string> = {
  self_transfer: 'You cannot send money to your own wallet.',
  recipient_not_found: 'The recipient handle was not found.',
  insufficient_funds: 'There was not enough money in your wallet.',
}

export function useArrival(done: boolean) {
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const slip = ref.current
    if (!slip?.closest('dialog')?.open) return
    if (!done) {
      reveal(slip, -1)
      return
    }
    if (calm()) return
    slip.animate([{ opacity: 0, transform: 'translateY(15px) scale(.975)' }, { opacity: 1, transform: 'none' }],
      { duration: 310, easing: ease })
    slip.querySelector('.rFacts')?.animate([{ opacity: 0, transform: 'translateY(7px)' }, { opacity: 1, transform: 'none' }],
      { duration: 245, delay: 90, fill: 'backwards', easing: ease })
  }, [done])
  return ref
}

export function Paper({ title, top, close, tick, total, tone, person, list, celebrate, id, children }: {
  title: string; top: ReactNode; close: () => void; tick: 'check' | 'close'; total: ReactNode
  tone: string; person: ReactNode; list?: ReactNode; children: ReactNode
  // The transfer that moved the money. Nothing else has a seal.
  id?: string
  // The cover to light up. Only for an answer of the server that money moved just now.
  celebrate?: Cover
}) {
  const art = useRef<HTMLDivElement>(null)
  return <div className="paper">
    <div className="rArt split" ref={art}>{celebrate && <Glyphs cover={celebrate} host={art} burst />}{top}<IconButton icon="close" label="Close" onClick={close} /></div>
    <div className="rSummary">
      {id ? <div className="medal"><Seal id={id} /><span className="tick"><Icon name="check" size={16} /></span></div> :
        <span className={tick === 'check' ? 'tick' : 'tick no'}><Icon name={tick} size={27} /></span>}
      <Title dialog>{title}</Title>
      <div className={'total ' + tone}>{total}</div>
      <div className="rPerson row">{person}</div>
    </div>
    <div className="perforation" />
    {list}
    <dl className="rFacts">{children}</dl>
  </div>
}

const SealNote = ({ other }: { other: string }) => <p className="sealNote">The seal is drawn from the transfer ID. {other} sees the same one.</p>
export const Demo = () => <Fact name="Currency">Demo VND · no cash value</Fact>
const Hidden = () => <><span aria-hidden="true">••••••</span><span className="sr">Hidden</span></>

// The answer to a transfer from this tab. Date and balance arrive with the next wallet read.
export function Outcome({ receipt, entry, cover, refreshing, hidden, cleanupFailed, refreshFailed, close, save, print, history }: {
  receipt: { id: string; outcome: Outcome; to: string; amount: string }
  entry: Entry | undefined
  cover: Cover
  refreshing: boolean
  hidden: boolean
  cleanupFailed: boolean
  refreshFailed: boolean
  close: () => void
  save: (entry: Entry) => void
  print: (entry: Entry) => void
  history: (() => void) | undefined
}) {
  const slip = useArrival(true)
  const [status, setStatus] = useState('')
  const posted = receipt.outcome === 'posted'
  const later = refreshing ? 'Loading…' : 'Unavailable'
  return <div className="slip" ref={slip}>
    <Paper title={posted ? 'Transfer recorded' : 'Transfer declined'} top={<Brand />} close={close} celebrate={posted ? cover : undefined} id={posted ? receipt.id : undefined}
      tick={posted ? 'check' : 'close'} tone={posted ? '' : 'muted'} total={(posted ? '−' : '') + vnd(receipt.amount)}
      person={<><Avatar handle={receipt.to} /><span className="ell">To {receipt.to}</span></>}>
      <Fact name="Status">{posted ? 'Recorded' : 'Declined'}</Fact>
      {posted && <Fact name="Date">{entry ? fullTime(entry.recordedAt) : later}</Fact>}
      <Demo />
      <Fact name="Transfer ID"><CopyID id={receipt.id} copied={setStatus} /></Fact>
      {posted && <Fact name="Balance after">{hidden ? <Hidden /> : entry ? entry.after ? vnd(entry.after) : 'Unavailable' : later}</Fact>}
    </Paper>
    {posted && <SealNote other={receipt.to} />}
    <div className="rControls">
      {receipt.outcome !== 'posted' && <p className="caveat" role="alert"><Icon name="warning" />
        <span>{explanations[receipt.outcome]} No money moved.</span></p>}
      {cleanupFailed && <p className="caveat" role="alert"><Icon name="warning" />
        <span>The saved transfer could not be cleared. Keep this receipt and reload to check it again. Do not resend it.</span></p>}
      {refreshFailed && <p className="caveat" role="alert"><Icon name="warning" />
        <span>{posted ? 'Transfer recorded. Balance refresh failed.' : 'Balance refresh failed.'}</span></p>}
      <div className="row rActions">
        {posted && <>
          <button type="button" className="submit" aria-disabled={!entry} onClick={() => { if (entry) save(entry) }}>
            <Icon name="download" />Save receipt</button>
          <IconButton icon="printer" label="Print or save as PDF" disabled={!entry} onClick={() => { if (entry) print(entry) }} />
        </>}
        <button type="button" className={posted ? 'finish' : 'submit'} onClick={close}>Done</button>
      </div>
      {history && <div className="rLinks split">
        <button type="button" onClick={history}><Icon name="clock" size={16} />History with {receipt.to}</button></div>}
      <div className="rStatus" role="status">{status}</div>
    </div>
  </div>
}

export function PastReceipt({ entry, hidden, back, close, save, print, history, again }: {
  entry: Entry
  hidden: boolean
  back: (() => void) | undefined
  close: () => void
  save: () => void
  print: () => void
  history: ((handle: string) => void) | undefined
  again: ((draft: { to: string; amount: string }) => void) | undefined
}) {
  const slip = useArrival(false)
  const [status, setStatus] = useState('')
  const [shown, setShown] = useState(false)
  const masked = hidden && !shown
  const { counterparty: other, direction } = entry
  const out = direction === 'out'
  return <div className="slip" ref={slip}>
    <Paper title={direction === 'seed' ? 'Opening credit' : out ? 'Money sent' : 'Money received'} close={close} tick="check" id={entry.id}
      top={back ? <IconButton icon="prev" label="Back to history" onClick={back} /> : <Brand />}
      tone={out ? '' : 'plus'} total={masked ? <Hidden /> : (out ? '−' : '+') + vnd(entry.amount)}
      person={<><Avatar handle={other} /><span className="ell">{other ? (out ? 'To ' : 'From ') + other : 'One-time demo credit'}</span></>}>
      <Fact name="Status">Recorded</Fact>
      <Fact name="Date">{fullTime(entry.recordedAt)}</Fact>
      <Demo />
      <Fact name="Transfer ID"><CopyID id={entry.id} copied={setStatus} /></Fact>
      <Fact name="Balance after">{hidden ? <Hidden /> : entry.after ? vnd(entry.after) : 'Unavailable'}</Fact>
    </Paper>
    {other && <SealNote other={other} />}
    <div className="rControls">
      <div className="row rActions">
        {masked ? <button type="button" className="submit" onClick={() => setShown(true)}><Icon name="eye" />Reveal receipt</button> : <>
          <button type="button" className="submit" onClick={save}><Icon name="download" />Save receipt</button>
          <IconButton icon="printer" label="Print or save as PDF" onClick={print} />
        </>}
      </div>
      {other && <div className="rLinks split">
        {history && <button type="button" onClick={() => history(other)}><Icon name="clock" size={16} />History with {other}</button>}
        {again && !masked && <button type="button" onClick={() => again({ to: other, amount: entry.amount })}>
          <Icon name="send" size={16} />{out ? 'Send again' : 'Send back'}</button>}
      </div>}
      <div className="rStatus" role="status">{status}</div>
    </div>
  </div>
}
