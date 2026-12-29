// nexxo-fp: 4ec864c2
import type { ReactNode, Ref } from 'react'
import type { Wallet } from '../../api/contract.ts'
import { Avatar, Brand, fit, IconButton, Money } from '../../components.tsx'
import { Icon } from '../../icons.tsx'

export type Funds = { handle: string; data: Wallet | null; busy: boolean; hidden: boolean }

// The shell shared by the three steps and by a transfer that is still open.
export function Flow({ funds, top, inert, close, closable = true, ref, overlay, coin = false, children }: {
  funds: Funds
  top: ReactNode
  inert?: boolean
  close: () => void
  closable?: boolean
  ref?: Ref<HTMLDivElement>
  overlay?: ReactNode
  // Room for the coin that shows how the transfer stands.
  coin?: boolean
  children: ReactNode
}) {
  const { data } = funds
  return <div className="flowGrid">
    <div className="sourceArt"><Brand />
      {coin && <div className="coinStage" />}
      <div className="funds">
        <div className="row"><Icon name="wallet" size={18} /><span className="ell">@{funds.handle}</span></div>
        <div className="sourceMoney" style={data ? fit(data.balance) : undefined}>
          {data ? <Money digits={data.balance} masked={funds.hidden} /> : funds.busy ? 'Loading…' : 'Unavailable'}
        </div>
        <span>Balance · Demo VND</span>
      </div>
    </div>
    <section className="flowForm">
      <div className="flowTop row" inert={inert}>{top}
        {closable && <IconButton icon="close" label="Close" onClick={close} />}
      </div>
      <div className="flowBody" ref={ref} inert={inert}>{children}</div>
      {overlay}
    </section>
  </div>
}

export function Payee({ handle, note, change }: { handle: string; note: string; change?: () => void }) {
  const body = <><Avatar handle={handle} /><span className="fill ell">{handle}<small>{note}</small></span></>
  return change ? <button type="button" className="payTo row" onClick={change} aria-label={'Change recipient, ' + handle}>
    {body}<span className="change">Change</span></button> : <div className="payTo row">{body}</div>
}
