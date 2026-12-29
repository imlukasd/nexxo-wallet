// nexxo-fp: 71c3b439
import type { ReactNode } from 'react'

// One bar for every balance. All of them start at zero, so twice the height is twice the money.
export function Bars({ balances, chosen, last, active, marks, children }: {
  balances: readonly string[]
  chosen: number
  // The periods after this one have not begun.
  last: number
  active: (index: number) => boolean
  marks?: readonly string[]
  children?: ReactNode
}) {
  const most = balances.reduce((high, value) => BigInt(value) > high ? BigInt(value) : high, 1n)
  return <div className="chart">
    <div className="bars">
      {balances.map((value, index) => <i key={index} style={{ '--tall': Number(BigInt(value) * 1000n / most) / 10 + '%' }}
        className={index > last ? 'ahead' : (index === chosen ? 'chosen ' : '') + (active(index) ? 'moved' : '')} />)}
      {children}
    </div>
    {marks && <div className="marks" aria-hidden="true">{marks.map((mark, index) => <span key={index}>{mark && <b>{mark}</b>}</span>)}</div>}
  </div>
}
