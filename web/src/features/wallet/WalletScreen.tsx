// nexxo-fp: abe28e1f
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { wallet, type Identity, type PreparedIntent } from '../../api/contract.ts'
import { clockSkew, readJSON, request } from '../../api/http.ts'
import type { Appearance } from '../../appearance.ts'
import { Disclosure, IconButton } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { useMobile } from '../../media.ts'
import { Coin } from '../../Coin.tsx'
import type { Fate } from '../../coin.ts'
import { Modal } from '../../Modal.tsx'
import { enter } from '../../motion.ts'
import { Batch, BatchOutcome, people, type Found } from '../transfer/Batch.tsx'
import { dropDraft, filled, newDraft, readDraft, saveDraft, tabStorage as storage, type BatchDraft } from '../transfer/draft.ts'
import { Export, usePrint } from '../transfer/Export.tsx'
import { PinSetup, type SavePin } from '../transfer/Pin.tsx'
import { Prepared, readWaiting, WaitingList } from '../transfer/Prepared.tsx'
import { Send, type Draft, type Step } from '../transfer/Send.tsx'
import { createTransferSession, type State } from '../transfer/session.ts'
import { Outcome, PastReceipt } from '../transfer/Slip.tsx'
import { Status } from '../transfer/Status.tsx'
import { Activity } from './Activity.tsx'
import { Assistant } from './Assistant.tsx'
import { firstStage, Intro } from './Intro.tsx'
import { append, contacts, entries, type Entry, type History } from './ledger.ts'
import { Overview } from './Overview.tsx'
import { Replay } from './Replay.tsx'
import { Account, Covers, Panel, Password, Receive, Search, Settings } from './Panels.tsx'
import { People, Thread } from './People.tsx'
import { MobileBar, pageNames, Sidebar, type Page } from './Shell.tsx'

type Props = {
  user: Identity
  ready: boolean
  // A modal would block the page that offers to verify the session again.
  suspended: boolean
  // The question whether to stay signed in is open or about to open.
  ending: boolean
  generation: number
  isVerified: (generation: number) => boolean
  verify: () => Promise<void>
  logout: () => Promise<void>
  logoutAll: () => Promise<void>
  changePassword: (current: string, password: string) => Promise<string>
  savePin: SavePin
  notice: string
  look: Appearance
}
type View =
  | { kind: 'send' | 'batch' | 'result' | 'search' | 'receive' | 'account' | 'password' | 'pin' | 'assistant' | 'covers' }
  | { kind: 'thread'; handle: string }
  | { kind: 'prepared'; id: string }
  | { kind: 'receipt'; entry: Entry; from?: string }
  | { kind: 'export'; entry: Entry; back: View }
type Screen = { label: string; className: string; stage: string; body: ReactNode }

const blank: Draft = { to: '', amount: '' }
// Only what the server said for certain counts as paid or as not paid.
const fates: Record<State['phase'], Fate | null> = {
  idle: null, sending: 'sending', checking: 'checking', unknown: 'unknown', posted: 'posted',
  denied: 'returned', closed: 'returned', refused: 'returned', rejected: 'returned', blocked: null, reauth: null,
}
const names = { search: 'Search activity', receive: 'Receive money', account: 'Your account', password: 'Change password', pin: 'Transfer PIN', assistant: 'Connect an AI assistant', covers: 'Wallet cover' }

// The prepared transfer that this tab is paying, or has an answer about.
const preparedBy = (state: State) => 'intent' in state ? 'prepared' in state.intent ? state.intent.prepared : undefined :
  'prepared' in state ? state.prepared : undefined

function dropLink(id: string) {
  if (location.hash === '#intent=' + id) history.replaceState(history.state, '', location.pathname + location.search)
}

export function WalletScreen({ user, ready, suspended, ending, generation, isVerified, verify, logout, logoutAll, changePassword, savePin, notice, look }: Props) {
  const active = useRef<number | null>(null)
  const needsRecovery = useRef(true)
  const sequence = useRef(0)
  const asked = useRef(0)
  // A blocked state no longer names the prepared transfer, so remember it here.
  const aside = useRef(false)
  const checkingAccess = useRef(false)
  const [data, setData] = useState<History | null>(null)
  const [skew, setSkew] = useState(0)
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [session] = useState(() => createTransferSession({
    actorId: user.id, storage, origin: location.origin, send: req => fetch(req),
    isCurrent: () => active.current !== null && isVerified(active.current),
  }))
  const [state, setState] = useState(session.snapshot)

  const [page, setPage] = useState<Page>('overview')
  const [view, setView] = useState<View | null>(null)
  const [draft, setDraft] = useState(blank)
  const [step, setStep] = useState<Step>(0)
  const [leaving, setLeaving] = useState(false)
  const [batch, setBatch] = useState(() => readDraft(storage, user.id) ?? newDraft(user.id))
  const [reviewing, setReviewing] = useState(false)
  const [unsaved, setUnsaved] = useState(false)
  const [found] = useState<Found>(() => new Map())
  const [waitingFor, setWaitingFor] = useState<readonly PreparedIntent[]>([])
  const [unasked, setUnasked] = useState(false)
  // The intent of a link, until nothing else is open.
  const [linked, setLinked] = useState<string | null>(null)
  const [hidden, setHidden] = useState(false)
  const [collapsed, setCollapsed] = useState(false)
  const [drawer, setDrawer] = useState(false)
  const [toast, setToast] = useState({ text: '', shown: false })
  const [intro, setIntro] = useState(firstStage)
  // The film led to connecting while a payment was open.
  const [connecting, setConnecting] = useState(false)
  const mobile = useMobile()
  const title = useRef<HTMLHeadingElement>(null)
  const rail = useRef<HTMLElement>(null)
  const main = useRef<HTMLElement>(null)
  const receiptPaper = usePrint(user.handle)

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

  // Asking counts as use of the session, so this only runs together with the
  // balance and never by itself.
  const lookForIntents = useCallback(async () => {
    // Its own number: loading older activity must not discard this answer.
    const number = ++asked.current
    const current = () => number === asked.current && currentSession()
    try {
      const next = await readWaiting(user.id)
      if (!current()) return
      setWaitingFor(next)
      setUnasked(false)
    } catch {
      if (current()) setUnasked(true)
    }
  }, [user.id, currentSession])

  const refresh = useCallback(async (previous?: History) => {
    if (!currentSession()) return
    const number = ++sequence.current
    setBusy(true)
    setError('')
    const current = () => number === sequence.current && currentSession()
    if (!previous) void lookForIntents()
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
      const received = wallet(await readJSON(response))
      if (!current()) return
      const skew = clockSkew(response)
      const next = previous ? append(previous, received) : { ...received, readAt: Date.now() + skew }
      checkingAccess.current = false
      setSkew(skew)
      setData(next)
    } catch {
      if (current()) setError(previous ? 'Could not load older activity.' : 'Balance refresh failed.')
    } finally {
      if (current()) setBusy(false)
    }
  }, [user.id, verify, currentSession, lookForIntents])

  // Figures beside the wallet: one period or one selection. They never change what the wallet shows.
  const read = useCallback(async (path: string) => {
    if (!currentSession()) throw new Error('No session')
    const response = await fetch(request(location.origin, path, { actor: user.id }))
    if (!currentSession()) throw new Error('No session')
    if (response.status === 401 || response.status === 403) void verify()
    if (response.status !== 200) throw new Error('Not available')
    return readJSON(response)
  }, [user.id, verify, currentSession])

  const run = useCallback(async (operation: () => Promise<void>, prepared = false) => {
    if (!currentSession()) return
    const before = session.snapshot()
    if (prepared || preparedBy(before)) aside.current = true
    else if (before.phase === 'idle') aside.current = false
    const task = operation()
    const pending = session.snapshot()
    setState(pending)
    if (pending.phase === 'idle') {
      setView(open => open?.kind === 'result' ? null : open)
      return
    }
    setView({ kind: 'result' })
    await task
    if (!currentSession()) return
    const next = session.snapshot()
    setState(next)
    // The session moves a list out of the draft and, after a refusal, back into it.
    // One that could not be saved exists only here, and a prepared transfer never touches it.
    if (!aside.current) setBatch(readDraft(storage, user.id) ?? newDraft(user.id))
    if (next.phase === 'reauth') {
      await verify()
    } else if (next.phase === 'refused') {
      // Back to the review with the same draft. It asks for the PIN again.
      // What was prepared must not come back as an ordinary transfer, which would get another key.
      setReviewing(next.batch === true)
      setView(next.prepared ? { kind: 'prepared', id: next.prepared } : { kind: next.batch ? 'batch' : 'send' })
    } else if (next.phase === 'closed') {
      void refresh()
    } else if (next.phase === 'posted' || next.phase === 'denied') {
      if (next.phase === 'posted') setData(null)
      void refresh()
    }
  }, [session, refresh, verify, currentSession, user.id])

  useEffect(() => {
    if (!ready || !currentSession()) return
    if (needsRecovery.current) {
      needsRecovery.current = false
      void run(session.checkReceipt)
    }
    void refresh()
    const invalidate = () => {
      ++sequence.current
      ++asked.current
    }
    return invalidate
  }, [ready, currentSession, run, session, refresh])

  // The fragment never reaches the server. It stays in the address until the
  // server has answered for it or the user closes it, so it survives a reload
  // and signing in again. Opening a link sends no payment.
  useEffect(() => {
    function read() {
      const link = /^#intent=(.*)$/.exec(location.hash)
      if (link) setLinked(link[1] ?? '')
    }
    read()
    window.addEventListener('hashchange', read)
    return () => window.removeEventListener('hashchange', read)
  }, [])
  // Wait for an open dialog and for a payment without an answer. The snapshot
  // already knows about a payment that was found a moment ago.
  useEffect(() => {
    if (linked !== null && view?.kind === 'prepared' && view.id === linked) {
      setLinked(null)
      dropLink(linked)
    }
    if (!ready || view || linked === null || session.snapshot().phase !== 'idle') return
    setLinked(null)
    setView({ kind: 'prepared', id: linked })
  }, [ready, view, linked, session, state])

  // An open payment is never replaced. The steps to connect follow once it is closed.
  const paying = view?.kind === 'send' || view?.kind === 'batch' || view?.kind === 'prepared' || view?.kind === 'result'
  useEffect(() => {
    if (!connecting || paying || linked !== null) return
    setConnecting(false)
    setView({ kind: 'assistant' })
  }, [connecting, paying, linked])

  const list = useMemo(() => data ? entries(data) : [], [data])
  const loaded = data !== null
  // Every refresh of the wallet also reads the figures beside it again.
  const version = String(data?.readAt)
  const locked = state.phase !== 'idle' && state.phase !== 'refused'
  const closed = view === null
  const unanswered = 'intent' in state

  // Only this tab holds the key that can look the transfer up again.
  useEffect(() => {
    if (!unanswered) return
    const ask = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener('beforeunload', ask)
    return () => window.removeEventListener('beforeunload', ask)
  }, [unanswered])

  // Name the page again whenever a dialog hands it back.
  useEffect(() => {
    if (closed) document.title = pageNames[page] + ' · Nexxo Wallet'
  }, [closed, page])

  useEffect(() => { title.current?.focus({ preventScroll: true }) }, [])

  useLayoutEffect(() => {
    main.current?.querySelectorAll('.sheet .tx:nth-child(-n+7)').forEach((row, index) => enter(row, index * 21))
  }, [page, loaded])

  useEffect(() => {
    if (!toast.shown) return
    const timer = setTimeout(() => setToast(old => ({ ...old, shown: false })), 2100)
    return () => clearTimeout(timer)
  }, [toast])

  function go(next: Page) {
    setDrawer(false)
    window.scrollTo(0, 0)
    if (next === page) return
    setPage(next)
    // The control that was used may leave with the old page or the drawer.
    requestAnimationFrame(() => {
      if (mobile || document.activeElement === document.body) title.current?.focus({ preventScroll: true })
      enter(main.current?.querySelector('.page'))
    })
  }
  function show(next: View) {
    setDrawer(false)
    setView(next)
  }
  function toggleSide() {
    if (!mobile) {
      setCollapsed(!collapsed)
      return
    }
    setDrawer(!drawer)
    requestAnimationFrame(() => {
      (drawer ? main.current : rail.current)?.querySelector<HTMLElement>('.icon')?.focus({ preventScroll: true })
    })
  }
  // A refused PIN belongs to the payment that was tried, not to the next one.
  function forget() {
    session.dismiss()
    setState(session.snapshot())
  }
  // A new intent starts only when no earlier one is waiting for its answer.
  function compose(next: Draft = blank) {
    if (locked) {
      show({ kind: 'result' })
      return
    }
    forget()
    setDraft(next)
    setStep(next.to ? 1 : 0)
    setLeaving(false)
    show({ kind: 'send' })
  }
  function openBatch() {
    if (locked) {
      show({ kind: 'result' })
      return
    }
    forget()
    setReviewing(false)
    show({ kind: 'batch' })
  }
  function openPrepared(id: string) {
    if (locked) {
      show({ kind: 'result' })
      return
    }
    forget()
    show({ kind: 'prepared', id })
  }
  function keepBatch(next: BatchDraft) {
    setBatch(next)
    setUnsaved(!(next.lines.some(filled) ? saveDraft(storage, next) : dropDraft(storage, user.id)))
  }
  function home() {
    session.dismiss()
    setState(session.snapshot())
    setView(null)
    setDraft(blank)
    setLeaving(false)
  }
  // Leaving a transfer also releases its settled state and its draft.
  function leave() {
    const fromTransfer = view?.kind === 'send' || view?.kind === 'batch' || view?.kind === 'prepared' || view?.kind === 'result' ||
      (view?.kind === 'export' && view.back.kind === 'result')
    if (view?.kind === 'prepared') dropLink(view.id)
    if (fromTransfer) home()
    else setView(null)
  }
  const waiting = state.phase === 'sending' || state.phase === 'checking'
  function dismiss() {
    if (view?.kind === 'send' && leaving) setLeaving(false)
    else if (view?.kind === 'send' && draft.amount) setLeaving(true)
    else if (view?.kind !== 'result' || !waiting) leave()
  }
  async function copyHandle() {
    try {
      await navigator.clipboard.writeText(user.handle)
      setToast({ text: 'Handle copied', shown: true })
    } catch {
      show({ kind: 'receive' })
    }
  }

  useEffect(() => {
    function key(event: KeyboardEvent) {
      if (view || !ready || event.defaultPrevented) return
      const typing = event.target instanceof Element && event.target.closest('input:not([type=range]),textarea,select')
      if (event.key === 'Escape') {
        if (drawer) toggleSide()
        else if (page === 'replay') go('overview')
      } else if (event.key === '/' && !typing && !event.ctrlKey && !event.metaKey && !event.altKey) {
        event.preventDefault()
        show({ kind: 'search' })
      }
    }
    document.addEventListener('keydown', key)
    return () => document.removeEventListener('keydown', key)
  })

  const funds = { handle: user.handle, data, busy, hidden }
  const openEntry = (entry: Entry) => show({ kind: 'receipt', entry })
  const more = () => { if (data?.next) void refresh(data) }
  const canThread = (handle: string) => list.some(item => item.counterparty === handle)

  function screen(current: View): Screen {
    const panel = (kind: keyof typeof names, body: ReactNode, back?: () => void): Screen =>
      ({ label: names[kind], className: '', stage: kind, body: <Panel key={kind} title={names[kind]} wrap={kind === 'assistant'} close={dismiss} back={back}>{body}</Panel> })
    const setting = (kind: 'account' | 'password' | 'pin' | 'assistant', body: ReactNode, back?: () => void): Screen => {
      const inner = panel(kind, body, back)
      return { ...inner, className: 'settings', body: <Settings key="settings" handle={user.handle} cover={look.cover}>{inner.body}</Settings> }
    }
    switch (current.kind) {
      case 'search': return panel('search', <Search data={data} list={list} hidden={hidden} open={openEntry} />)
      case 'receive': return panel('receive', <Receive handle={user.handle} />)
      case 'account': return setting('account', <Account look={look} signOut={() => void logout()}
        signOutAll={() => void logoutAll()} password={() => show({ kind: 'password' })} pin={() => show({ kind: 'pin' })}
        assistant={() => show({ kind: 'assistant' })} />)
      case 'password': return setting('password', <Password handle={user.handle} change={changePassword} />,
        () => show({ kind: 'account' }))
      case 'pin': return setting('pin', <PinSetup save={savePin} />, () => show({ kind: 'account' }))
      case 'assistant': return setting('assistant', <Assistant actor={user.id} verify={verify} watch={() => setIntro('film')} />, () => show({ kind: 'account' }))
      case 'covers': return panel('covers', <Covers look={look} done={dismiss} />)
      case 'thread': return {
        label: current.handle, className: '', stage: 'thread',
        body: <Panel key="thread" title={current.handle} close={dismiss}><Thread handle={current.handle} list={list} hidden={hidden}
          older={Boolean(data?.next)} open={entry => show({ kind: 'receipt', entry, from: current.handle })}
          send={locked ? undefined : () => compose({ to: current.handle, amount: '' })} /></Panel>,
      }
      case 'receipt': return {
        label: 'Receipt', className: 'receipt', stage: 'receipt',
        body: <PastReceipt key={current.entry.id} entry={current.entry} hidden={hidden} close={dismiss}
          back={current.from === undefined ? undefined : () => show({ kind: 'thread', handle: current.from ?? '' })}
          save={() => show({ kind: 'export', entry: current.entry, back: current })}
          print={() => receiptPaper.print(current.entry)}
          history={handle => show({ kind: 'thread', handle })} again={locked ? undefined : compose} />,
      }
      case 'export': return {
        label: 'Save receipt', className: 'export', stage: 'export',
        body: <Export key="export" user={user.handle} item={current.entry} cover={look.cover} close={dismiss}
          back={() => show(current.back)} print={() => receiptPaper.print(current.entry)} />,
      }
      case 'send': return {
        label: 'Send money', className: 'transfer', stage: 'send' + step + leaving,
        body: <Send key="send" actorId={user.id} funds={funds} list={list} skew={skew} draft={draft} step={step} leaving={leaving} change={setDraft} go={setStep} several={openBatch}
          leave={dismiss} resume={() => setLeaving(false)} discard={home}
          reason={state.phase === 'refused' ? state.reason : undefined} savePin={savePin}
          confirm={pin => void run(() => session.confirm({ actorId: user.id, ...draft }, pin))} />,
      }
      case 'batch': return {
        label: 'Pay several people', className: 'transfer', stage: 'batch' + reviewing,
        body: <Batch key="batch" actorId={user.id} funds={funds} list={list} skew={skew} found={found} draft={batch} unsaved={unsaved} reviewing={reviewing}
          change={lines => keepBatch({ ...batch, lines })} clear={undo => keepBatch(undo ?? newDraft(user.id))} review={setReviewing}
          back={() => compose()} leave={dismiss} reason={state.phase === 'refused' ? state.reason : undefined} savePin={savePin}
          confirm={pin => void run(() => session.confirm({ actorId: user.id, key: batch.key, lines: batch.lines.filter(filled) }, pin))} />,
      }
      case 'prepared': {
        return {
          label: 'Prepared transfer', className: 'transfer', stage: 'prepared',
          body: <Prepared key={'prepared' + current.id} actorId={user.id} id={current.id} funds={funds} found={found} generation={generation} reason={state.phase === 'refused' ? state.reason : undefined} savePin={savePin}
            verify={verify} answered={dropLink} changed={() => void refresh()} close={dismiss}
            confirm={({ id, key, lines }, pin) => void run(() => session.confirm({ actorId: user.id, key, prepared: id, lines }, pin), true)} />,
        }
      }
      case 'result': {
        if ('receipt' in state) {
          if ('lines' in state.receipt) return {
            label: 'Payment result', className: 'receipt success', stage: 'outcome',
            body: <BatchOutcome key={state.receipt.id} receipt={state.receipt} cover={look.cover} hidden={hidden} cleanupFailed={state.cleanupFailed}
              refreshFailed={error !== ''} close={home} correct={state.prepared ? undefined : () => {
                session.dismiss()
                setState(session.snapshot())
                setReviewing(false)
                show({ kind: 'batch' })
              }} />,
          }
          const { to, id } = state.receipt
          return {
            label: 'Transfer receipt', className: 'receipt success', stage: 'outcome',
            body: <Outcome key={id} receipt={state.receipt} cover={look.cover} entry={list.find(item => item.id === id)} refreshing={busy} hidden={hidden}
              cleanupFailed={state.cleanupFailed} refreshFailed={error !== ''} close={home}
              save={entry => show({ kind: 'export', entry, back: current })} print={receiptPaper.print}
              history={canThread(to) && !state.cleanupFailed ? () => {
                home()
                show({ kind: 'thread', handle: to })
              } : undefined} />,
          }
        }
        return {
          label: 'Transfer status', className: 'transfer', stage: state.phase,
          body: state.phase !== 'idle' && state.phase !== 'refused' && <Status key="status" state={state} actor={user.id} savePin={savePin} funds={funds} close={home}
            check={() => void run(session.checkReceipt)} retry={pin => void run(() => session.retrySameTransfer(pin))}
            edit={() => {
              session.dismiss()
              setState(session.snapshot())
              // After a reload the form is empty, so it starts with the recipient.
              setStep(draft.to ? 1 : 0)
              setReviewing(false)
              show(state.phase !== 'rejected' ? { kind: 'send' } : state.prepared ? { kind: 'prepared', id: state.prepared } :
                { kind: state.batch ? 'batch' : 'send' })
            }} activity={() => {
              home()
              go('activity')
            }} />,
        }
      }
    }
  }
  const current = view && screen(view)
  const refreshButton = <IconButton icon="refresh" size={17} label="Refresh" busy={busy} onClick={() => void refresh()} />
  const notices = <>
    {notice && <p className="caveat" role="alert"><Icon name="warning" /><span>{notice}</span></p>}
    {locked && closed && <p className="caveat" role="status"><Icon name="clock" />
      <span>Check your previous transfer before starting another.{linked !== null && ' A prepared transfer from a link waits until then.'}</span></p>}
    <WaitingList items={waitingFor.filter(item => item.id !== preparedBy(state))} hidden={hidden} open={openPrepared} />
    {unasked && <p className="caveat" role="status"><Icon name="warning" />
      <span>Could not check for transfers that wait for you.</span></p>}
    {!locked && closed && batch.lines.some(filled) && <p className="caveat" role="status"><Icon name="people" />
      <span className="fill">You have an unsent list for {people(batch.lines.filter(filled))}.</span>
      <button type="button" className="link" onClick={openBatch}>Continue list</button></p>}
    {error && view?.kind !== 'result' && <p className="caveat" role="alert"><Icon name="warning" />
      <span>{error} {data && 'Showing the last available data.'}</span></p>}
  </>

  return <div className={'app' + (mobile ? drawer ? ' open' : '' : collapsed ? ' closed' : '')}>
    <button type="button" className="veil" aria-label="Close menu" onClick={toggleSide} />
    <Sidebar handle={user.handle} page={page} recent={contacts(list).slice(0, 4)} look={look} rail={rail}
      inert={mobile ? !drawer : collapsed} go={go} toggle={toggleSide} search={() => show({ kind: 'search' })}
      thread={handle => show({ kind: 'thread', handle })} account={() => show({ kind: 'account' })} />
    <main ref={main} inert={mobile && drawer}>
      <MobileBar handle={user.handle} toggle={toggleSide} search={() => show({ kind: 'search' })}
        account={() => show({ kind: 'account' })} />
      {page === 'overview' ? <div className="page" key="overview">
        <Overview handle={user.handle} data={data} list={list} busy={busy} hidden={hidden} locked={locked} cover={look.cover}
          title={title} covered={!closed} toggleHidden={() => setHidden(!hidden)}
          expand={toggleSide} copy={() => void copyHandle()} chooseCover={() => show({ kind: 'covers' })} send={() => compose()}
          receive={() => show({ kind: 'receive' })} open={openEntry}
          tools={<div className="tools">{refreshButton}
            <IconButton icon="search" label="Search activity" onClick={() => show({ kind: 'search' })} />
            <button type="button" className="ghost" onClick={() => go('activity')}>View all</button></div>}>
          {notices}
        </Overview>
      </div> : <div className="page" key={page}>
        <div className="pagehead split">
          <div className="row">
            <div className="expand"><IconButton icon="menu" label="Expand sidebar" onClick={toggleSide} /></div>
            <h1 ref={title} tabIndex={-1}>{pageNames[page]}</h1>
          </div>
          <button type="button" className="ghost" aria-label={locked ? undefined : 'Send money'} onClick={() => compose()}>
            <Icon name={locked ? 'clock' : 'send'} size={16} />{locked ? 'View transfer' : 'Send'}
          </button>
        </div>
        {notices}
        {page === 'activity' ? <Activity read={read} version={version} data={data} list={list} busy={busy} hidden={hidden} open={openEntry}
          refresh={() => void refresh()} more={more} /> :
          page === 'replay' ? <Replay read={read} version={version} list={list} hidden={hidden} covered={!closed} open={openEntry} /> :
          <People list={list} hidden={hidden} busy={busy} older={Boolean(data?.next)} more={more}
            open={handle => show({ kind: 'thread', handle })} />}
      </div>}
      <footer className="fineprint">
        <Disclosure />
        <p>Tabs share your sign-in. Pending transfers and unsent lists are saved in this tab, including on shared devices. Closing it or
          clearing storage can lose recovery details. Check activity before sending again.</p>
      </footer>
    </main>
    <Modal label={current?.label ?? ''} className={current?.className ?? ''} stage={current?.stage ?? ''}
      open={!closed && !suspended} dismiss={dismiss} forced={() => {
        if (view?.kind === 'result' && waiting) return false
        leave()
        return true
      }}>{current?.body}</Modal>
    {!suspended && <Intro actor={user.id} ready={ready && !ending} stage={intro} later={paying} aside={mobile && drawer}
      change={setIntro} connect={() => setConnecting(true)} home={() => title.current?.focus({ preventScroll: true })} />}
    <Coin fate={closed || suspended ? null : fates[state.phase]} />
    <div role="status" className={toast.shown ? 'toast show' : 'toast'}>{toast.text}</div>
    {receiptPaper.page}
  </div>
}
