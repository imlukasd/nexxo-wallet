// nexxo-fp: cb8ccf91
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import type { Wallet } from '../../api/contract.ts'
import { covers, coverKeys, type Appearance } from '../../appearance.ts'
import { Avatar, Disclosure, IconButton } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { useMobile } from '../../media.ts'
import { enter } from '../../motion.ts'
import { Rows, Scope, SearchField } from './Activity.tsx'
import { search, type Entry } from './ledger.ts'

export function Panel({ title, close, back, children }: {
  title: string; close: () => void; back?: () => void; children: ReactNode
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
      <h2 className="fill ell">{title}</h2>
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

export function Account({ handle, signOut }: { handle: string; signOut: () => void }) {
  return <>
    <div className="row"><Avatar handle={handle} /><div>{handle}<small className="block">Demo account</small></div></div>
    <p>Tabs share your sign-in. Signing out affects the current session across tabs.</p>
    <button type="button" className="submit" onClick={signOut}>Sign out</button>
    <Disclosure />
  </>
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
