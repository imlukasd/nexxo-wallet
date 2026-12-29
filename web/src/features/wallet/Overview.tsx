// nexxo-fp: 3fad863f
import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import type { Wallet } from '../../api/contract.ts'
import type { Cover } from '../../appearance.ts'
import { fit, IconButton, Money } from '../../components.tsx'
import { Dots } from '../../Dots.tsx'
import { Icon } from '../../icons.tsx'
import { roll } from '../../motion.ts'
import { Rows } from './Activity.tsx'
import type { Entry } from './ledger.ts'

type Props = {
  handle: string
  data: Wallet | null
  list: readonly Entry[]
  busy: boolean
  hidden: boolean
  locked: boolean
  cover: Cover
  title: RefObject<HTMLHeadingElement | null>
  covered: boolean
  toggleHidden: () => void
  expand: () => void
  copy: () => void
  chooseCover: () => void
  send: () => void
  receive: () => void
  open: (entry: Entry) => void
  // Tools beside the recent activity heading, then notices below the hero.
  tools: ReactNode
  children: ReactNode
}

export function Overview(props: Props) {
  const { data, list, busy, hidden, cover, title, covered } = props
  const host = useRef<HTMLElement>(null)
  // The balance this page showed last, in view and settled.
  const settled = useRef<string | null>(null)
  const [changes, setChanges] = useState(0)
  const balance = data?.balance ?? null
  // A receipt covers the page. The change waits until it can be seen.
  useLayoutEffect(() => {
    if (covered || balance === null) return
    const before = settled.current
    settled.current = balance
    const output = host.current?.querySelector('.money')
    if (before === null || before === balance || hidden || !output) return
    roll(output, before, balance)
    setChanges(count => count + 1)
  }, [balance, covered, hidden])

  return <>
    <section ref={host} aria-label="Balance" className="hero">
      <Dots scene={cover} host={host} paused={covered} ring={changes} />
      <div className="heroUI">
        <div className="split heroTop">
          <div className="row currency"><div className="expand"><IconButton icon="menu" label="Expand sidebar" onClick={props.expand} /></div>
            <Icon name="wallet" size={21} />Personal wallet</div>
          <div className="tools">
            <button type="button" title="Copy handle" className="handle" onClick={props.copy}>
              <span className="ell">@{props.handle}</span><Icon name="copy" size={16} />
            </button>
            <IconButton icon="picture" label="Change cover" onClick={props.chooseCover} />
          </div>
        </div>
        <div className="cash">
          <div className="label row">
            <div><h1 ref={title} tabIndex={-1}>Available balance</h1> · Demo VND</div>
            <IconButton icon={hidden ? 'hide' : 'eye'} size={18} label="Hide balance" pressed={hidden} onClick={props.toggleHidden} />
          </div>
          <output className={data ? 'money' : 'money quiet'} aria-label="Available balance" style={data ? fit(data.balance) : undefined}>
            {data ? <Money digits={data.balance} masked={hidden} /> : busy ? 'Loading…' : 'Unavailable'}
          </output>
          <div className="actions">
            <button type="button" className="pill white" aria-label={props.locked ? undefined : 'Send money'} onClick={props.send}>
              <Icon name={props.locked ? 'clock' : 'send'} size={18} />{props.locked ? 'View transfer' : 'Send'}
            </button>
            <button type="button" className="pill glass" onClick={props.receive}><Icon name="wallet" size={19} />Receive</button>
          </div>
        </div>
      </div>
    </section>
    {props.children}
    <div className="sectionhead split"><h2>Recent activity</h2>{props.tools}</div>
    <div className="sheet" aria-busy={busy}>
      <Rows list={list.slice(0, 6)} hidden={hidden} open={props.open} loading={busy && !data} failed={!busy && !data} />
    </div>
  </>
}
