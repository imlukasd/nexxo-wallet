// nexxo-fp: 0449cb55
import { useLayoutEffect, useRef } from 'react'
import { Avatar } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { Dots } from './Activity.tsx'
import { contacts, signedVND, verbOf, when, type Entry } from './ledger.ts'

export function Contact({ handle, list, hidden, choose }: {
  handle: string; list: readonly Entry[]; hidden: boolean; choose: () => void
}) {
  const last = list.find(item => item.counterparty === handle)
  return <button type="button" className="opt row" onClick={choose}>
    <Avatar handle={handle} />
    <span className="fill"><span className="ell">{handle}</span>
      {last && <small className="ell">{verbOf(last)} {hidden ? <Dots /> : signedVND(last).slice(1)}</small>}
    </span>
    <Icon name="next" size={16} />
  </button>
}

export function People({ list, hidden, busy, older, more, open }: {
  list: readonly Entry[]; hidden: boolean; busy: boolean; older: boolean; more: () => void; open: (handle: string) => void
}) {
  const names = contacts(list)
  return <>
    <div className="subhead"><h2>Shared history</h2></div>
    {names.length ? <div className="people">{names.map(name =>
      <Contact key={name} handle={name} list={list} hidden={hidden} choose={() => open(name)} />)}</div> :
      <div className="sheet"><div className="empty">{busy ? 'Loading people…' : 'People you send to or receive from appear here.'}</div></div>}
    {older && <button type="button" className="ghost more" aria-disabled={busy} onClick={() => { if (!busy) more() }}>
      Load older activity</button>}
  </>
}

export function Thread({ handle, list, hidden, older, open, send }: {
  handle: string; list: readonly Entry[]; hidden: boolean; older: boolean
  open: (entry: Entry) => void; send: (() => void) | undefined
}) {
  const scroller = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (scroller.current) scroller.current.scrollTop = scroller.current.scrollHeight
  }, [handle])
  return <>
    <div className="row"><Avatar handle={handle} /><span className="muted">@{handle}{older && ' · from loaded activity'}</span></div>
    <div className="thread" ref={scroller}>
      {list.filter(item => item.counterparty === handle).toReversed().map(item =>
        <button type="button" key={item.id} className={item.direction === 'out' ? 'bubble out' : 'bubble'} onClick={() => open(item)}>
          <small>{verbOf(item)}</small><h3>{hidden ? <Dots /> : signedVND(item)}</h3><small>{when(item.recordedAt)}</small>
        </button>)}
    </div>
    {send && <button type="button" className="submit" onClick={send}>Send to {handle}</button>}
  </>
}
