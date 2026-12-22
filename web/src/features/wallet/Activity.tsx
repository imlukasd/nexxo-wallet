// nexxo-fp: 2b868d37
import { useEffect, useRef } from 'react'
import { type Wallet, vnd } from '../../api/contract.ts'
import { Reference } from '../../components.tsx'

const time = new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short' })

export function Activity({ data, busy, refresh, more }: {
  data: Wallet | null; busy: boolean; refresh: () => void; more: () => void
}) {
  const list = useRef<HTMLDivElement>(null)
  const focusIndex = useRef<number | null>(null)
  useEffect(() => {
    if (busy || focusIndex.current === null) return
    list.current?.querySelectorAll('summary')[focusIndex.current]?.focus()
    focusIndex.current = null
  }, [data, busy])

  // Busy buttons stay focusable, so their handlers must ignore repeated activation.
  return <section className="activity" aria-labelledby="activity-label">
    <div className="row">
      <h2 id="activity-label">Activity</h2>
      <button className="text" aria-disabled={busy} onClick={() => { if (!busy) refresh() }}>
        <svg width="17" height="17" viewBox="0 0 20 20" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.7">
          <path d="M17 8a7.2 7.2 0 1 0 0 5M17 2v6h-6" />
        </svg>Refresh
      </button>
    </div>
    <div aria-busy={busy} ref={list}>
      {data?.items.length === 0 && <p>No activity to show.</p>}
      {data?.items.map(item => {
        const debit = item.direction === 'out'
        const label = item.direction === 'seed' ? 'Opening credit' :
          (debit ? 'Sent to ' : 'Received from ') + item.counterparty
        return <details key={item.id}>
          <summary>
            <span>{label}<time dateTime={item.recordedAt}>{time.format(new Date(item.recordedAt))}</time></span>
            <span className={debit ? 'debit' : 'credit'}>{debit ? '−' : '+'}{vnd(item.amount)}</span>
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16"><path d="m3 6 5 5 5-5" stroke="currentColor" strokeWidth="1.5" fill="none"/></svg>
          </summary>
          <Reference id={item.id} />
        </details>
      })}
      {data?.next && <button className="secondary more" aria-disabled={busy} onClick={() => {
        if (busy) return
        focusIndex.current = data.items.length
        more()
      }}>Load more</button>}
    </div>
    {busy && <p role="status">Updating activity…</p>}
  </section>
}
