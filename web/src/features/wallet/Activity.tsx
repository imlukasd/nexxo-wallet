// nexxo-fp: 2b868d37
import { Fragment, useEffect, useRef, useState, type RefObject } from 'react'
import type { Wallet } from '../../api/contract.ts'
import { Avatar, IconButton } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { day, nameOf, search, signedVND, verbOf, when, type Entry, type Filter } from './ledger.ts'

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

// Search and filters see only what the wallet has loaded, so say how far that reaches.
export function Scope({ data }: { data: Wallet | null }) {
  if (!data?.next) return null
  return <p className="scope">Searching your {data.items.length} newest entries.</p>
}

const filters: readonly { key: Filter; name: string }[] = [
  { key: 'all', name: 'All' }, { key: 'sent', name: 'Sent' }, { key: 'received', name: 'Received' },
]

export function Activity({ data, list, busy, hidden, refresh, more, open }: {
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
  const sheet = useRef<HTMLDivElement>(null)
  const focusIndex = useRef<number | null>(null)
  const shown = search(list, query, filter)

  // After loading, continue from the first row that was not there before.
  useEffect(() => {
    if (busy || focusIndex.current === null) return
    sheet.current?.querySelectorAll<HTMLElement>('.tx')[focusIndex.current]?.focus()
    focusIndex.current = null
  }, [data, busy])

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
    {(query || filter !== 'all') && <Scope data={data} />}
    <div className="sheet" aria-busy={busy} ref={sheet}>
      <Rows list={shown} hidden={hidden} open={open} byDay loading={busy && !data} failed={!busy && !data}
        empty={list.length ? 'No matching transfers' : undefined} />
    </div>
    {data?.next && <button type="button" className="ghost more" aria-disabled={busy} onClick={() => {
      // Busy buttons stay focusable, so their handlers must ignore repeated activation.
      if (busy) return
      focusIndex.current = shown.length
      more()
    }}>Load more</button>}
  </>
}
