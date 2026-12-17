// nexxo-fp: abe28e1f
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { grouped, wallet, type Identity, type Wallet } from '../../api/contract.ts'
import { readJSON, request } from '../../api/http.ts'
import { Arrow, Brand, Disclosure } from '../../components.tsx'
import { createTransferSession } from '../transfer/session.ts'
import { Editor, Result, Review, type Draft } from '../transfer/Transfer.tsx'
import { Activity } from './Activity.tsx'

type Props = {
  user: Identity
  ready: boolean
  generation: number
  isVerified: (generation: number) => boolean
  verify: () => Promise<void>
  logout: () => Promise<void>
  notice: string
}
type View = 'wallet' | 'edit' | 'review' | 'result'

// Accessing sessionStorage itself can throw under browser privacy policies.
const storage = {
  getItem: (name: string) => sessionStorage.getItem(name),
  setItem: (name: string, value: string) => sessionStorage.setItem(name, value),
  removeItem: (name: string) => sessionStorage.removeItem(name),
}

export function WalletScreen({ user, ready, generation, isVerified, verify, logout, notice }: Props) {
  const active = useRef<number | null>(null)
  const needsRecovery = useRef(true)
  const sequence = useRef(0)
  const checkingAccess = useRef(false)
  const [data, setData] = useState<Wallet | null>(null)
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [view, setView] = useState<View>('wallet')
  const [draft, setDraft] = useState<Draft>({ actorId: user.id, to: '', amount: '' })
  const [session] = useState(() => createTransferSession({
    actorId: user.id, storage, origin: location.origin, send: req => fetch(req),
    isCurrent: () => active.current !== null && isVerified(active.current),
  }))
  const [state, setState] = useState(session.snapshot)
  const homeTitle = useRef<HTMLHeadingElement>(null)

  useLayoutEffect(() => {
    if (!ready) return
    active.current = generation
    return () => {
      active.current = null
      if (session.interrupt()) needsRecovery.current = true
    }
  }, [generation, ready, session])

  const currentSession = useCallback(() =>
    active.current === generation && isVerified(generation), [generation, isVerified])

  const refresh = useCallback(async (previous?: Wallet) => {
    if (!currentSession()) return
    const number = ++sequence.current
    setBusy(true)
    setError('')
    const current = () => number === sequence.current && currentSession()
    try {
      const path = previous?.next ? 'wallet?before=' + previous.next : 'wallet'
      const response = await fetch(request(location.origin, path, { actor: user.id }))
      if (!current()) return
      if (response.status === 401 || response.status === 403) {
        setData(null)
        setError('Wallet access could not be confirmed. Refresh or sign in again.')
        if (!checkingAccess.current) {
          checkingAccess.current = true
          await verify()
        }
        return
      }
      if (response.status !== 200) throw new Error('Wallet unavailable')
      const page = wallet(await readJSON(response))
      if (!current()) return
      if (previous) {
        const ids = new Set(previous.items.map(item => item.id))
        if (page.items.some(item => ids.has(item.id))) throw new Error('Overlapping history')
        page.items = [...previous.items, ...page.items]
      }
      checkingAccess.current = false
      setData(page)
    } catch {
      if (current()) setError(previous ? 'Could not load older activity.' : 'Balance refresh failed.')
    } finally {
      if (current()) setBusy(false)
    }
  }, [user.id, verify, currentSession])

  const run = useCallback(async (operation: () => Promise<void>) => {
    if (!currentSession()) return
    const task = operation()
    const pending = session.snapshot()
    if (pending.phase === 'idle') {
      setState(pending)
      setView('wallet')
      return
    }
    setView('result')
    setState(pending)
    await task
    if (!currentSession()) return
    const next = session.snapshot()
    setState(next)
    if (next.phase === 'reauth') {
      await verify()
    } else if (next.phase === 'posted' || next.phase === 'denied') {
      if (next.phase === 'posted') setData(null)
      void refresh()
    }
  }, [session, refresh, verify, currentSession])

  useEffect(() => {
    if (!ready || !currentSession()) return
    if (needsRecovery.current) {
      needsRecovery.current = false
      void run(session.checkReceipt)
    }
    void refresh()
    const invalidate = () => { ++sequence.current }
    return invalidate
  }, [ready, currentSession, run, session, refresh])

  useEffect(() => {
    if (view === 'wallet') {
      document.title = 'Wallet · Nexxo'
      homeTitle.current?.focus()
    }
  }, [view])

  function home() {
    session.dismiss()
    setState(session.snapshot())
    setView('wallet')
    setDraft({ actorId: user.id, to: '', amount: '' })
  }

  const locked = state.phase !== 'idle'
  return <div className="shell">
    <header>
      <Brand />
      <div className="account">
        <span>{user.handle}</span>
        <button className="text" onClick={() => void logout()}>Log out</button>
      </div>
    </header>
    {notice && <p role="alert">{notice}</p>}
    <main>
      {view === 'wallet' ? <>
        <section className="balance">
          <div>
            <h1 ref={homeTitle} tabIndex={-1}>Available balance</h1>
            <output aria-label="Available balance">
              {data ? <>{grouped(data.balance)} <span>VND</span></> : busy ? 'Loading…' : 'Unavailable'}
            </output>
            <Disclosure />
          </div>
          {locked ? <button className="secondary" onClick={() => setView('result')}>View transfer</button> :
            <button className="primary" onClick={() => setView('edit')}>Send money <Arrow /></button>}
        </section>
        {locked && <p className="warning" role="status">Check your previous transfer before starting another.</p>}
        {error && <p role="alert">{error} {data && 'Showing the last available data.'}</p>}
        <Activity data={data} busy={busy} refresh={() => void refresh()} more={() => {
          if (data?.next) void refresh(data)
        }} />
      </> : <section className="transfer" key={view}>
        {view === 'edit' && <Editor user={user} draft={draft} cancel={home}
          review={value => { setDraft(value); setView('review') }} />}
        {view === 'review' && <Review user={user} draft={draft} edit={() => setView('edit')}
          confirm={() => void run(() => session.confirm(draft))} />}
        {view === 'result' && <Result state={state} user={user} check={() => void run(session.checkReceipt)}
          retry={() => void run(session.retrySameTransfer)} home={home} refreshError={Boolean(error)} />}
      </section>}
    </main>
    <footer>
      <p>Tabs share your sign-in. Logging out affects the current session across tabs.</p>
      <p>Pending transfers are saved in this tab, including on shared devices. Closing it or clearing storage can lose recovery details. Check activity before sending again.</p>
    </footer>
  </div>
}
