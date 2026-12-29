// nexxo-fp: cb8ccf91
import { useEffect, useId, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import type { Wallet } from '../../api/contract.ts'
import { covers, coverKeys, type Appearance, type Cover } from '../../appearance.ts'
import { Avatar, Brand, CoverArt, Disclosure, IconButton, useTilt } from '../../components.tsx'
import { Glyphs } from '../../Glyphs.tsx'
import { Icon, type IconName } from '../../icons.tsx'
import { useMobile } from '../../media.ts'
import { enter } from '../../motion.ts'
import { Rows, Scope, SearchField } from './Activity.tsx'
import { search, type Entry } from './ledger.ts'
import { ThemeSwitch } from './Shell.tsx'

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

// The account and the screens behind it share one frame, so the card stays while they change.
export function Settings({ handle, cover, children }: { handle: string; cover: Cover; children: ReactNode }) {
  const card = useRef<HTMLDivElement>(null)
  useTilt(card)
  return <div className="settingsGrid">
    <div className="stand"><div className="idCard" ref={card}>
      <CoverArt cover={cover} />
      <Glyphs cover={cover} host={card} />
      <Brand />
      <div className="idName"><Avatar handle={handle} />
        <div className="fill"><strong className="ell">@{handle}</strong><small>Demo account</small></div></div>
    </div></div>
    {children}
  </div>
}

function Group({ name, note, children }: { name: string; note?: string; children: ReactNode }) {
  const id = 'group-' + name.toLowerCase()
  return <section className="group" aria-labelledby={id}>
    <h3 id={id}>{name}</h3>
    <div className="groupRows">{children}</div>
    {note && <p>{note}</p>}
  </section>
}

// The label alone names the button. What it does to the account is its description.
function Setting({ icon, name, note, grave = false, open }: { icon: IconName; name: string; note?: string; grave?: boolean; open: () => void }) {
  const id = useId()
  return <button type="button" className={grave ? 'setting grave' : 'setting'} aria-labelledby={id} aria-describedby={note && id + 'note'} onClick={open}>
    <span className="settingIcon"><Icon name={icon} size={18} /></span>
    <span className="fill"><span id={id}>{name}</span>{note && <small id={id + 'note'}>{note}</small>}</span>
    {!grave && <Icon name="next" size={16} />}
  </button>
}

export function Account({ look, signOut, signOutAll, password, pin, assistant }: {
  look: Appearance; signOut: () => void; signOutAll: () => void; password: () => void; pin: () => void; assistant: () => void
}) {
  return <>
    <Group name="Security">
      <Setting icon="key" name="Change password" note="Signs out every other device" open={password} />
      <Setting icon="keypad" name="Transfer PIN" note="6 digits, asked each time you send money" open={pin} />
    </Group>
    <Group name="Connections">
      <Setting icon="assistant" name="Connect an AI assistant" note="It can prepare a transfer, only you can send it" open={assistant} />
    </Group>
    <Group name="Appearance">
      <ThemeSwitch look={look} />
      <div className="swatches split"><span>{covers[look.cover].name}</span>
        <div className="row">{coverKeys.map(key => <button type="button" key={key} className="swatch" aria-label={covers[key].name}
          title={covers[key].name} aria-pressed={key === look.cover} style={{ backgroundImage: `url("${covers[key].url}")` }}
          onClick={() => look.change({ cover: key })} />)}</div></div>
    </Group>
    <Group name="Session" note="Tabs share your sign-in. Signing out affects the current session across tabs.">
      <Setting icon="leave" name="Sign out" grave open={signOut} />
      <Setting icon="devices" name="Sign out on all devices" note="Also disconnects AI assistants" grave open={signOutAll} />
    </Group>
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
