// nexxo-fp: 3f4588a1
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { grouped, vnd } from '../../api/contract.ts'
import { fit, IconButton, Money } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { calm, enter, roll } from '../../motion.ts'
import { Rows } from './Activity.tsx'
import { Bars } from './Bars.tsx'
import { dateValue, edgesOf, markOf, nameOfPeriod, pageOf, periodAt, readDate, titleOf, turn, type Unit } from './calendar.ts'
import { withBalances, type Entry } from './ledger.ts'
import { useActivity, useBalances, type Read } from './read.ts'

const units: readonly Unit[] = ['hours', 'days', 'months']
const words: Record<Unit, { name: string; one: string; page: string }> = {
  hours: { name: 'Hours', one: 'hour', page: 'day' }, days: { name: 'Days', one: 'day', page: 'month' }, months: { name: 'Months', one: 'month', page: 'year' },
}
const finer: Record<Unit, Unit | null> = { months: 'days', days: 'hours', hours: null }

export function Replay({ read, version, list, hidden, covered, open }: {
  read: Read
  // Changes with the wallet, so the figures are read again after a transfer.
  version: string
  list: readonly Entry[]
  hidden: boolean
  covered: boolean
  open: (entry: Entry) => void
}) {
  const [unit, setUnit] = useState<Unit>('days')
  const [page, setPage] = useState(() => pageOf('days', new Date()))
  // Nothing chosen means the latest period of the page.
  const [picked, setPicked] = useState<number | null>(null)
  const [playing, setPlaying] = useState(false)
  const now = Date.now() / 1000
  const edges = useMemo(() => edgesOf(unit, page), [unit, page])
  const { data, failed, again } = useBalances(read, edges, version)
  const last = periodAt(edges, now)
  const index = Math.min(picked ?? last, last)
  const { name, one, page: whole } = words[unit]
  const period = data?.periods[index]
  const [from, to] = [edges[index] ?? 0, edges[index + 1] ?? 0]
  const running = from <= now && now < to
  const movements = useActivity(read, playing ? null : `from=${from}&to=${to}`, version, 260)
  const first = data?.periods.findIndex(item => item.count > 0) ?? -1

  useEffect(() => {
    if (!playing) return
    if (covered || !data || index >= last) {
      setPlaying(false)
      return
    }
    const timer = setTimeout(() => setPicked(index + 1), unit === 'months' ? 620 : 300)
    return () => clearTimeout(timer)
  }, [playing, covered, data, index, last, unit])

  // Steps roll the figure. While somebody drags quickly it only follows.
  const output = useRef<HTMLOutputElement>(null)
  const moved = useRef({ balance: '', at: 0 })
  const balance = period?.balance ?? ''
  useLayoutEffect(() => {
    const before = moved.current
    if (before.balance === balance) return
    const at = performance.now()
    moved.current = { balance, at }
    if (output.current && before.balance && balance && !hidden && at - before.at > 420) roll(output.current, before.balance, balance, true)
  }, [balance, hidden])
  const chart = useRef<HTMLDivElement>(null)
  const loaded = data !== null
  useLayoutEffect(() => {
    if (!loaded || calm()) return
    chart.current?.querySelectorAll('.bars i').forEach((bar, at) =>
      bar.animate([{ transform: 'scaleY(.04)' }, { transform: 'none' }], { duration: 420, delay: at * 9, easing: 'cubic-bezier(.2,.78,.21,1)', fill: 'backwards' }))
  }, [loaded, unit, page])
  const tiles = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => { tiles.current?.querySelectorAll('.tile').forEach((tile, at) => enter(tile, at * 40)) }, [unit])

  function show(next: Unit, date: Date, moment?: number) {
    const start = pageOf(next, date)
    setPlaying(false)
    setUnit(next)
    setPage(start)
    setPicked(moment === undefined ? null : periodAt(edgesOf(next, start), moment))
  }
  function pick(at: number) {
    setPlaying(false)
    setPicked(at)
  }
  // Another unit keeps the moment that is on the screen.
  const moment = running ? now : from
  const later = (edges.at(-1) ?? 0) <= now
  // An empty wallet has no earlier page. The figures say when that is.
  const earlier = !data || data.opening !== '0'
  const deeper = finer[unit]
  const figure = (digits: string, sign = '') => !data ? '–' : hidden ? '••••' : (digits === '0' ? '' : sign) + grouped(digits)
  const net = period ? BigInt(period.balance) - BigInt(data?.periods[index - 1]?.balance ?? data?.opening ?? '0') : 0n
  const when = running ? 'Balance now' : 'Balance at the end of this ' + one

  return <div className="replay">
    <section className="card board" aria-label="Balance over time" aria-busy={!data && !failed}>
      <div className="split boardTop">
        <div className="segment" role="group" aria-label="View by" style={{ '--at': units.indexOf(unit), '--of': 3 }}>
          {units.map(item => <button type="button" key={item} aria-pressed={item === unit} className={item === unit ? 'current' : ''}
            onClick={() => { if (item !== unit) show(item, new Date(moment * 1000), moment) }}>{words[item].name}</button>)}
        </div>
        <div className="row">
          <label className="chip dateChip"><span className="sr">Go to date</span>
            <input type="date" max={dateValue(new Date())} value={dateValue(new Date(from * 1000))} onChange={event => {
              const date = readDate(event.target.value)
              if (date && date.getTime() / 1000 <= now) show(unit, date, date.getTime() / 1000)
            }} /></label>
          <button type="button" className="chip" disabled={running && picked === null} onClick={() => show(unit, new Date())}>Now</button>
        </div>
      </div>

      <div className="split boardTitle">
        <h2>{titleOf(unit, page)}</h2>
        <div className="row">
          <IconButton icon="prev" label={'Earlier ' + whole} disabled={!earlier} onClick={() => show(unit, turn(unit, page, -1))} />
          <IconButton icon="next" label={'Later ' + whole} disabled={!later} onClick={() => show(unit, turn(unit, page, 1))} />
        </div>
      </div>

      <div className="boardFigure">
        <p><strong>{nameOfPeriod(unit, from)}</strong><span>{when}</span></p>
        <output ref={output} className={period ? 'historic' : 'historic quiet'} aria-label={when} style={period ? fit(period.balance) : undefined}>
          {period ? <Money digits={period.balance} masked={hidden} /> : failed ? 'Unavailable' : 'Loading…'}
        </output>
      </div>

      <div ref={chart} className="boardChart">
        <Bars balances={data?.periods.map(item => item.balance) ?? edges.slice(1).map(() => '0')} chosen={index} last={last}
          active={at => (data?.periods[at]?.count ?? 0) > 0} marks={edges.slice(0, -1).map(edge => markOf(unit, edge))}>
          <input type="range" min={0} max={edges.length - 2} value={index} disabled={!data} aria-label={`Move through the ${name.toLowerCase()}`}
            aria-valuetext={nameOfPeriod(unit, from) + (hidden || !period ? '' : ' ' + vnd(period.balance))}
            onChange={event => pick(Math.min(last, Number(event.target.value)))} />
        </Bars>
      </div>

      <div className="split boardTools">
        <div className="row">
          <button type="button" className="pill ink" disabled={!data || first < 0} onClick={() => {
            if (!playing && index >= last) setPicked(Math.max(0, first))
            setPlaying(!playing)
          }}><Icon name={playing ? 'stop' : 'play'} size={15} />{playing ? 'Pause' : 'Play'}</button>
          <IconButton icon="prev" label={'Previous ' + one} disabled={index === 0} onClick={() => pick(index - 1)} />
          <IconButton icon="next" label={'Next ' + one} disabled={index >= last} onClick={() => pick(index + 1)} />
        </div>
        {deeper && <button type="button" className="chip" onClick={() => show(deeper, new Date(moment * 1000))}>
          {unit === 'days' ? 'This day by hour' : 'This month by day'}<Icon name="next" size={14} /></button>}
      </div>
    </section>

    {failed && <p className="caveat" role="alert"><Icon name="warning" /><span className="fill">These balances could not be loaded.</span>
      <button type="button" className="link" onClick={again}>Try again</button></p>}

    <div className="bento four" ref={tiles}>
      <div className="tile mint"><span>Money in</span><strong>{figure(period?.received ?? '0', '+')}</strong>
        <small>{period && period.openingCredit !== '0' && !hidden ? `Plus ${vnd(period.openingCredit)} opening credit` : 'VND'}</small></div>
      <div className="tile night"><span>Money out</span><strong>{figure(period?.sent ?? '0', '−')}</strong><small>VND</small></div>
      <div className="tile"><span>Change</span><strong>{figure((net < 0n ? -net : net).toString(), net < 0n ? '−' : '+')}</strong><small>VND</small></div>
      <div className="tile round"><strong>{period?.count ?? '–'}</strong><span>{period?.count === 1 ? 'entry' : 'entries'}</span></div>
    </div>

    <div className="sectionhead split"><h2>{running ? 'So far this ' + one : nameOfPeriod(unit, from)}</h2></div>
    <div className="sheet" aria-busy={movements.busy}>
      <Rows list={withBalances(movements.items ?? [], list)} hidden={hidden} open={open} byDay
        loading={!movements.items && !movements.failed} failed={movements.failed && !movements.items?.length} empty={`Nothing moved in this ${one}.`} />
    </div>
    {movements.next && <button type="button" className="ghost more" aria-disabled={movements.busy} onClick={() => void movements.more()}>Load more</button>}
  </div>
}
