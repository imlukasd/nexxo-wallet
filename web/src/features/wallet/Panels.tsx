// nexxo-fp: cb8ccf91
import { useEffect, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import type { Wallet } from '../../api/contract.ts'
import { covers, coverKeys, type Appearance } from '../../appearance.ts'
import { Avatar, Disclosure, IconButton } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { useMobile } from '../../media.ts'
import { enter } from '../../motion.ts'
import { Rows, Scope, SearchField } from './Activity.tsx'
import { search, type Entry } from './ledger.ts'

export function Panel({ title, wrap = false, close, back, children }: {
  // A title of our own may take two lines. A handle is cut instead.
  title: string; wrap?: boolean; close: () => void; back?: () => void; children: ReactNode
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (ref.current?.closest('dialog')?.open) enter(ref.current)
  }, [])
  useEffect(() => {
    document.title = title + ' · Nexxo Wallet'
    // A replaced panel takes the focused control with it.
    if (!ref.current?.closest('dialog')?.contains(document.activeElement)) {
      ref.current?.querySelector<HTMLElement>('header .icon')?.focus({ preventScroll: true })
    }
  }, [title])
  return <div className="panel" ref={ref}>
    <header className="row">
      {back && <IconButton icon="prev" label="Back" onClick={back} />}
      <h2 className={wrap ? 'fill' : 'fill ell'}>{title}</h2>
      <IconButton icon="close" label="Close" onClick={close} />
    </header>
    {children}
  </div>
}

export function Search({ data, list, hidden, open }: {
  data: Wallet | null; list: readonly Entry[]; hidden: boolean; open: (entry: Entry) => void
}) {
  const [query, setQuery] = useState('')
  const field = useRef<HTMLInputElement>(null)
  const mobile = useMobile()
  useEffect(() => {
    // On a phone this would raise the keyboard over the results.
    if (!mobile) field.current?.focus()
  }, [mobile])
  return <>
    <SearchField value={query} change={setQuery} focusRef={field} />
    <Scope data={data} />
    <div className="sheet"><Rows list={search(list, query)} hidden={hidden} open={open} failed={!data}
      empty={list.length ? 'No matching transfers' : undefined} /></div>
  </>
}

export function Receive({ handle }: { handle: string }) {
  const [status, setStatus] = useState('')
  const name = useRef<HTMLHeadingElement>(null)
  async function copy() {
    try {
      await navigator.clipboard.writeText(handle)
      setStatus('Copied')
    } catch {
      if (name.current) getSelection()?.selectAllChildren(name.current)
      setStatus('Handle selected. Use Copy on your device.')
    }
  }
  return <>
    <div className="heroMini"><small>Your handle</small><h2 ref={name}>{handle}</h2></div>
    <p>Share this handle with another Nexxo demo user. Refresh your wallet to see new money.</p>
    <button type="button" className="submit" onClick={() => void copy()}>
      <Icon name={status === 'Copied' ? 'check' : 'copy'} size={18} />Copy handle
    </button>
    <p role="status" className="note">{status}</p>
    <Disclosure />
  </>
}

export function Account({ handle, signOut, signOutAll, password, pin, assistant }: {
  handle: string; signOut: () => void; signOutAll: () => void; password: () => void; pin: () => void; assistant: () => void
}) {
  return <>
    <div className="row"><Avatar handle={handle} /><div>{handle}<small className="block">Demo account</small></div></div>
    <p>Tabs share your sign-in. Signing out affects the current session across tabs.</p>
    <button type="button" className="submit" onClick={signOut}>Sign out</button>
    <button type="button" className="naked" onClick={password}>Change password</button>
    <button type="button" className="naked" onClick={pin}>Transfer PIN</button>
    <button type="button" className="naked" onClick={assistant}>Connect an AI assistant</button>
    <button type="button" className="naked" onClick={signOutAll}>Sign out on all devices</button>
    <Disclosure />
  </>
}

export function Password({ handle, change }: {
  handle: string; change: (current: string, password: string) => Promise<string>
}) {
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState({ text: '', failed: false })
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const values = new FormData(form)
    const current = String(values.get('current')).normalize('NFC')
    const next = String(values.get('next')).normalize('NFC')
    const size = Array.from(next).length
    if (!current || size < 15 || size > 128 || next === current) {
      setStatus({ text: current ? 'Choose a different password with 15–128 characters.' : 'Enter your current password.', failed: true })
      form.querySelector<HTMLElement>(current ? '[name=next]' : '[name=current]')?.focus()
      return
    }
    setBusy(true)
    setStatus({ text: '', failed: false })
    const problem = await change(current, next)
    setBusy(false)
    setStatus({ text: problem || 'Password changed. Other devices are signed out.', failed: problem !== '' })
    if (!problem) form.reset()
  }
  return <form className="secret" onSubmit={event => void submit(event)} noValidate>
    <input hidden readOnly name="username" autoComplete="username" value={handle} />
    <label htmlFor="current">Current password</label>
    <div className="field"><Icon name="key" />
      <input id="current" name="current" type="password" autoComplete="current-password" required /></div>
    <label htmlFor="next">New password</label>
    <div className="field"><Icon name="key" />
      <input id="next" name="next" type="password" autoComplete="new-password" required aria-describedby="next-help" /></div>
    <p id="next-help" className="hint">15–128 characters. This signs out every other device.</p>
    <p role={status.failed ? 'alert' : 'status'} className={status.failed ? 'hint error' : 'hint'}>{status.text}</p>
    <button className="submit" aria-disabled={busy}>{busy ? 'Please wait…' : 'Change password'}</button>
  </form>
}

export function Covers({ look, done }: { look: Appearance; done: () => void }) {
  return <div className="covers">{coverKeys.map(key =>
    <button type="button" key={key} className="cover" aria-pressed={look.cover === key}
      style={{ backgroundImage: `linear-gradient(90deg,#0006,transparent),url("${covers[key].url}")` }}
      onClick={() => {
        look.change({ cover: key })
        done()
      }}>{covers[key].name}{look.cover === key && <Icon name="check" />}</button>)}
  </div>
}
