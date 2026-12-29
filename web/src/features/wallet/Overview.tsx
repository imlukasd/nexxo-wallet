// nexxo-fp: 3fad863f
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react'
import { vnd, type Wallet } from '../../api/contract.ts'
import type { Cover } from '../../appearance.ts'
import { CoverArt, fit, IconButton, Money } from '../../components.tsx'
import { Glyphs } from '../../Glyphs.tsx'
import { Icon } from '../../icons.tsx'
import { calm, enter, roll } from '../../motion.ts'
import { Rows } from './Activity.tsx'
import { fullTime, heights, nameOf, signedVND, type Entry } from './ledger.ts'
import { Plot } from './Plot.tsx'

type Props = {
  handle: string
  data: Wallet | null
  list: readonly Entry[]
  busy: boolean
  hidden: boolean
  locked: boolean
  cover: Cover
  // Overview and replay share one hero, so the chart can travel between them.
  replay: boolean
  origin: RefObject<DOMRect | null>
  title: RefObject<HTMLHeadingElement | null>
  covered: boolean
  toggleHidden: () => void
  expand: () => void
  copy: () => void
  chooseCover: () => void
  send: () => void
  receive: () => void
  swap: (replay: boolean) => void
  more: () => void
  open: (entry: Entry) => void
  // Tools beside the recent activity heading, then notices below the hero.
  tools: ReactNode
  children: ReactNode
}

export function Overview(props: Props) {
  const { data, list, busy, hidden, cover, replay, origin, title, covered, expand, open } = props
  const host = useRef<HTMLElement>(null)
  const lower = useRef<HTMLDivElement>(null)
  // The chosen point survives a refresh because it is an entry, not a position.
  const [picked, setPicked] = useState<string | null>(null)
  const [introduced, setIntroduced] = useState(replay)
  // The balance this page showed last, in view and settled.
  const settled = useRef<string | null>(null)
  const [changes, setChanges] = useState(0)
  const balance = data?.balance ?? null
  // A receipt covers the page. The change waits until it can be seen.
  useLayoutEffect(() => {
    if (balance === null || covered || replay) return
    const before = settled.current
    settled.current = balance
    const output = host.current?.querySelector('.money')
    if (before === null || before === balance || hidden || !output) return
    roll(output, before, balance)
    setChanges(count => count + 1)
  }, [balance, covered, replay, hidden])

  const line = list.filter(item => item.after !== null).toReversed()
  const points = heights(line.map(item => item.after ?? '0'))
  const found = line.findIndex(item => item.id === picked)
  const index = found < 0 ? line.length - 1 : found

  const shape = points.join()
  const out = line[index]?.direction === 'out'
  const skyline = useMemo(() => replay && shape ? { points: shape.split(',').map(Number), index, out } : undefined, [replay, shape, index, out])

  useLayoutEffect(() => {
    const from = origin.current
    origin.current = null
    if (!from || !host.current) return
    const plot = host.current.querySelector('.plot')
    const to = plot?.getBoundingClientRect()
    if (plot && to?.width && from.width && !calm()) {
      plot.animate([
        { transform: `translate(${from.x - to.x}px,${from.y - to.y}px) scale(${from.width / to.width},${from.height / to.height})` },
        { transform: 'none' },
      ], { duration: 410, easing: 'cubic-bezier(.22,.8,.18,1)' })
    }
    enter(lower.current, 65)
    for (const part of host.current.querySelectorAll('.heroTop,.cash,.timeline,.runbar')) enter(part, 45)
  }, [replay, origin])

  function swap(open: boolean) {
    setIntroduced(true)
    if (!open) setPicked(null)
    props.swap(open)
  }
  const expander = <div className="expand"><IconButton icon="menu" label="Expand sidebar" onClick={expand} /></div>
  const selected = line[index]

  return <>
    <section ref={host} aria-label="Balance"
      className={'hero' + (replay ? ' wide' : '') + (data && !introduced ? ' intro' : '')}>
      <CoverArt cover={cover} />
      <Glyphs cover={cover} host={host} paused={covered} ring={changes} skyline={skyline} />
      <div className="heroUI">
        {replay ? <Replay line={line} points={points} index={index} hidden={hidden} paused={covered}
          pick={setPicked} close={() => swap(false)} title={title} expander={expander} busy={busy && !data} /> : <>
          <div className="split heroTop">
            <div className="row currency">{expander}<Icon name="wallet" size={21} />Personal wallet</div>
            <div className="tools">
              <button type="button" title="Copy handle" className="handle" onClick={props.copy}>
                <span className="ell">@{props.handle}</span><Icon name="copy" size={16} />
              </button>
              <IconButton icon="picture" label="Change cover" onClick={props.chooseCover} />
            </div>
          </div>
          <div className="split low">
            <div className="cash">
              <div className="label row">
                <div><h1 ref={title} tabIndex={-1}>Available balance</h1> · Demo VND</div>
                <IconButton icon={hidden ? 'hide' : 'eye'} size={18} label="Hide balance" pressed={hidden}
                  onClick={props.toggleHidden} />
              </div>
              <output className={data ? 'money' : 'money quiet'} aria-label="Available balance"
                style={data ? fit(data.balance) : undefined}>
                {data ? <Money digits={data.balance} masked={hidden} /> : busy ? 'Loading…' : 'Unavailable'}
              </output>
              <div className="actions">
                <button type="button" className="pill white" aria-label={props.locked ? undefined : 'Send money'} onClick={props.send}>
                  <Icon name={props.locked ? 'clock' : 'send'} size={18} />{props.locked ? 'View transfer' : 'Send'}
                </button>
                <button type="button" className="pill glass" onClick={props.receive}><Icon name="wallet" size={19} />Receive</button>
              </div>
            </div>
            {selected && <button type="button" className="spark" aria-label="Open balance replay" onClick={() => swap(true)}>
              <Plot points={points} index={index} onPick={hidden ? undefined : at => setPicked(at === null ? null : line[at]?.id ?? null)} />
              <div className="split">
                <span className="ell">{found < 0 ? 'Balance replay' : nameOf(selected) + '   ' + signedVND(selected)}</span>
                <span className="playdot"><Icon name="play" size={14} /></span>
              </div>
            </button>}
          </div>
        </>}
      </div>
    </section>
    {props.children}
    <div ref={lower}>
      {replay ? <>
        <div className="sectionhead split"><h2>Selected transfer</h2>
          <div className="tools">
            {selected && <span className="muted small">{index + 1} of {line.length}</span>}
            {data?.next && <button type="button" className="ghost" aria-disabled={busy} onClick={() => { if (!busy) props.more() }}>Load older</button>}
          </div>
        </div>
        <div className="sheet">{selected ? <Rows list={[selected]} hidden={hidden} open={open} /> :
          <div className="empty">{busy && !data ? 'Loading history…' : 'No balance history to replay'}</div>}</div>
      </> : <>
        <div className="sectionhead split"><h2>Recent activity</h2>{props.tools}</div>
        <div className="sheet" aria-busy={busy}>
          <Rows list={list.slice(0, 6)} hidden={hidden} open={open} loading={busy && !data} failed={!busy && !data} />
        </div>
      </>}
    </div>
  </>
}

function Replay({ line, points, index, hidden, paused, pick, close, title, expander, busy }: {
  line: readonly Entry[]
  points: readonly number[]
  index: number
  hidden: boolean
  paused: boolean
  busy: boolean
  pick: (id: string | null) => void
  close: () => void
  title: RefObject<HTMLHeadingElement | null>
  expander: ReactNode
}) {
  const [playing, setPlaying] = useState(false)
  const last = line.length - 1
  const item = line[index]
  const nextID = line[index + 1]?.id

  useEffect(() => {
    if (!playing) return
    if (paused || nextID === undefined) {
      setPlaying(false)
      return
    }
    const timer = setTimeout(() => pick(nextID), 820)
    return () => clearTimeout(timer)
  }, [playing, paused, nextID, pick])

  function scrub(at: number) {
    setPlaying(false)
    pick(line[at]?.id ?? null)
  }
  const after = item?.after ?? null

  // Steps roll the figure. While somebody drags quickly it only follows.
  const output = useRef<HTMLDivElement>(null)
  const moved = useRef({ after, at: 0 })
  useLayoutEffect(() => {
    const before = moved.current
    if (before.after === after) return
    const now = performance.now()
    moved.current = { after, at: now }
    if (output.current && before.after && after && !hidden && now - before.at > 420) roll(output.current, before.after, after, true)
  }, [after, hidden])
  return <>
    <div className="heroTop split">
      <div className="row currency">{expander}<Icon name="replay" size={21} /><h1 ref={title} tabIndex={-1}>Balance replay</h1></div>
      <button type="button" className="handle" onClick={close}><Icon name="close" size={16} />Close</button>
    </div>
    <div className="timeline">
      <div className="small">{item ? fullTime(item.recordedAt) : '\u00a0'}</div>
      <div ref={output} className={after ? 'historic' : 'historic quiet'} style={after ? fit(after) : undefined}>
        {after ? <Money digits={after} masked={hidden} /> : busy ? 'Loading…' : 'Unavailable'}
      </div>
    </div>
    {item && after && <>
      <Plot points={points} index={index} large>
        <input type="range" min={0} max={last} value={index} disabled={last === 0} aria-label="Move through your transfers"
          aria-valuetext={fullTime(item.recordedAt) + (hidden ? '' : ' ' + vnd(after))}
          onChange={event => scrub(Number(event.target.value))} />
      </Plot>
      <div className="runbar split">
        <div className="row">
          <button type="button" className="white play" disabled={last === 0} onClick={() => {
            if (!playing && index === last) pick(line[0]?.id ?? null)
            setPlaying(!playing)
          }}><Icon name={playing ? 'stop' : 'play'} size={15} />{playing ? 'Pause' : 'Replay'}</button>
          <IconButton icon="prev" label="Previous transfer" disabled={index === 0} onClick={() => scrub(index - 1)} />
          <IconButton icon="next" label="Next transfer" disabled={index === last} onClick={() => scrub(index + 1)} />
        </div>
        <button type="button" className="handle" onClick={() => scrub(last)}>Latest</button>
      </div>
    </>}
  </>
}
