// nexxo-fp: 2b868d37
import { Fragment, useEffect, useRef, useState, type RefObject } from 'react'
import { grouped, vnd, type Wallet } from '../../api/contract.ts'
import { Avatar, IconButton } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { anyTime, dateValue, spanName, spanOf, type Range, type RangeName } from './calendar.ts'
import { day, nameOf, search, signedVND, verbOf, when, withBalances, type Entry, type Filter } from './ledger.ts'
import { useActivity, useBalances, type Read } from './read.ts'

const clock = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit' })

export function Rows({ list, hidden, open, byDay = false, loading = false, failed = false, empty = 'No activity to show.' }: {
  list: readonly Entry[]
  hidden: boolean
  open: (entry: Entry) => void
  // One heading for each day instead of a date in every row.
  byDay?: boolean
  loading?: boolean
  failed?: boolean
  empty?: string
}) {
  if (loading) return <div role="status">
    <span className="sr">Loading activity…</span>
    {[0, 1, 2].map(row => <div key={row} className="tx ghosted" aria-hidden="true"><span className="row"><i /><b /></span></div>)}
  </div>
  if (!list.length) return <div className="empty">{failed ? 'Activity is unavailable. Refresh to try again.' : empty}</div>
  return list.map((item, index) => {
    const date = day(item.recordedAt)
    const time = clock.format(new Date(item.recordedAt))
    const earlier = list[index - 1]
    return <Fragment key={item.id}>
      {byDay && (!earlier || day(earlier.recordedAt) !== date) && <h2 className="day">{date}</h2>}
      <button type="button" className="tx" onClick={() => open(item)}>
        <span className="row"><Avatar handle={item.counterparty} direction={item.direction} />
          <span className="ell">{nameOf(item)}<small className="ell">{verbOf(item)}<span className="xsdate"><span className="dot"> · </span>{byDay ? time : date}</span></small></span>
        </span>
        <time className="date" dateTime={item.recordedAt}>{byDay ? time : when(item.recordedAt)}</time>
        <span className={item.direction === 'out' ? 'amt' : 'amt plus'}>{hidden ? <Dots /> : signedVND(item)}</span>
        <Icon name="next" size={16} />
      </button>
    </Fragment>
  })
}

export const Dots = () => <><span aria-hidden="true">••••</span><span className="sr">Amount hidden</span></>

export function SearchField({ value, change, focusRef }: {
  value: string; change: (value: string) => void; focusRef?: RefObject<HTMLInputElement | null>
}) {
  return <div className="field fill"><Icon name="search" />
    <input ref={focusRef} type="search" aria-label="Search activity" placeholder="Handle, amount, date or transfer ID"
      autoComplete="off" autoCapitalize="none" spellCheck={false} value={value} onChange={event => change(event.target.value)} />
  </div>
}

// The search sees only what is loaded, so say how far that reaches.
export function Scope({ data }: { data: { next: string | null; items: readonly unknown[] } | null }) {
  if (!data?.next) return null
  return <p className="scope">Searching your {data.items.length} newest entries.</p>
}

const filters: readonly { key: Filter; name: string }[] = [
  { key: 'all', name: 'All' }, { key: 'sent', name: 'Sent' }, { key: 'received', name: 'Received' },
]
const ranges: readonly { key: RangeName; name: string }[] = [
  { key: 'any', name: 'Any time' }, { key: 'today', name: 'Today' }, { key: 'week', name: '7 days' }, { key: 'month', name: '30 days' },
  { key: 'thisMonth', name: 'This month' }, { key: 'custom', name: 'Custom' },
]
// The server adds up at most 400 days in one question.
const longest = 400 * 86400

export function Activity({ read, version, data, list, busy, hidden, refresh, more, open }: {
  read: Read
  version: string
  data: Wallet | null
  list: readonly Entry[]
  busy: boolean
  hidden: boolean
  refresh: () => void
  more: () => void
  open: (entry: Entry) => void
}) {
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [range, setRange] = useState<Range>(anyTime)
  const sheet = useRef<HTMLDivElement>(null)
  const focusIndex = useRef<number | null>(null)

  const span = spanOf(range, new Date())
  const missing = range.name === 'custom' && !span
  // Time and direction are answered by the server over the whole history. Without them the loaded wallet is enough.
  const narrowed = !missing && (span !== null || filter !== 'all')
  const wanted = narrowed ? new URLSearchParams({
    ...(span && { from: String(span[0]), to: String(span[1]) }), ...(filter !== 'all' && { direction: filter === 'sent' ? 'out' : 'in' }),
  }).toString() : null
  const found = useActivity(read, wanted, version)
  const summed = span !== null && span[1] - span[0] <= longest ? span : null
  const totals = useBalances(read, summed, version)
  const base = narrowed ? withBalances(found.items ?? [], list) : missing ? [] : list
  const shown = search(base, query)
  const next = narrowed ? found.next : missing ? null : data?.next ?? null
  const loading = narrowed ? found.busy : busy

  // After loading, continue from the first row that was not there before.
  useEffect(() => {
    if (loading || focusIndex.current === null) return
    sheet.current?.querySelectorAll<HTMLElement>('.tx')[focusIndex.current]?.focus()
    focusIndex.current = null
  }, [data, loading])

  const total = totals.data?.periods[0]
  const figure = (digits: string | undefined, sign: string) => hidden ? '••••' : digits === undefined ? totals.failed ? 'Unavailable' : '–' : (digits === '0' ? '' : sign) + grouped(digits)
  return <>
    <div className="filters row">
      <SearchField value={query} change={setQuery} />
      <IconButton icon="refresh" size={17} label="Refresh" busy={busy} onClick={refresh} />
      <div className="segment" role="group" aria-label="Show"
        style={{ '--at': filters.findIndex(item => item.key === filter), '--of': filters.length }}>
        {filters.map(item => <button type="button" key={item.key} aria-pressed={item.key === filter}
          className={item.key === filter ? 'current' : ''} onClick={() => setFilter(item.key)}>{item.name}</button>)}
      </div>
    </div>
    <div className="chips" role="group" aria-label="Period">
      {ranges.map(item => <button type="button" key={item.key} className="chip" aria-pressed={item.key === range.name}
        onClick={() => setRange(item.key === 'custom' ? { from: dateValue(new Date((span?.[0] ?? Date.now() / 1000) * 1000)), to: dateValue(new Date()), name: 'custom' } : { ...anyTime, name: item.key })}>{item.name}</button>)}
      {range.name === 'custom' && <div className="row dates">
        <label className="chip dateChip"><span>From</span><input type="date" value={range.from} max={range.to || undefined}
          onChange={event => setRange({ ...range, from: event.target.value })} /></label>
        <label className="chip dateChip"><span>To</span><input type="date" value={range.to} min={range.from || undefined}
          onChange={event => setRange({ ...range, to: event.target.value })} /></label>
      </div>}
    </div>
    {missing && <p className="hint error" role="status">Choose a first and a last day in this order.</p>}
    {summed && span && <section className="bento three" aria-label={'Totals for ' + spanName(span)}>
      <div className="tile mint"><span>Money in</span><strong>{figure(total?.received, '+')}</strong>
        <small>{total && total.openingCredit !== '0' && !hidden ? `Plus ${vnd(total.openingCredit)} opening credit` : 'VND'}</small></div>
      <div className="tile night"><span>Money out</span><strong>{figure(total?.sent, '−')}</strong><small>VND</small></div>
      <div className="tile"><span>{spanName(span)}</span><strong>{total?.count ?? '–'}</strong><small>{total?.count === 1 ? 'entry' : 'entries'}</small></div>
    </section>}
    {span && !summed && <p className="scope">Totals cover at most 400 days.</p>}
    {query && <Scope data={narrowed ? { next: found.next, items: base } : data} />}
    <div className="sheet" aria-busy={loading} ref={sheet}>
      <Rows list={shown} hidden={hidden} open={open} byDay loading={narrowed ? !found.items && !found.failed : busy && !data}
        failed={narrowed ? found.failed && !base.length : !busy && !data} empty={query && base.length ? 'No matching transfers' : narrowed ? 'Nothing in this selection' : undefined} />
    </div>
    {narrowed && found.failed && base.length > 0 && <p className="caveat" role="alert"><Icon name="warning" /><span>Could not load more entries.</span></p>}
    {next && <button type="button" className="ghost more" aria-disabled={loading} onClick={() => {
      // Busy buttons stay focusable, so their handlers must ignore repeated activation.
      if (loading) return
      focusIndex.current = shown.length
      if (narrowed) void found.more()
      else more()
    }}>Load more</button>}
  </>
}
