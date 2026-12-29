// nexxo-fp: 76a5d128
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { agentList, newAgentToken, type AgentList, type NewAgentToken } from '../../api/contract.ts'
import { apiError, readJSON, request, retryNotice } from '../../api/http.ts'
import { IconButton } from '../../components.tsx'
import { Icon, type IconName } from '../../icons.tsx'
import { day } from './ledger.ts'

const signedOut = 'Your sign-in could not be confirmed. Sign in again.'
const validName = (name: string) => name !== '' && Array.from(name).length <= 40

// Only this component holds a new token. Closing the panel forgets it.
export function Assistant({ actor, verify, watch }: { actor: string; verify: () => Promise<void>; watch: () => void }) {
  const [list, setList] = useState<AgentList | null>(null)
  const [made, setMade] = useState<NewAgentToken | null>(null)
  const [busy, setBusy] = useState(true)
  const [problem, setProblem] = useState('')
  const connections = useRef<HTMLHeadingElement>(null)

  const load = useCallback(async () => {
    const response = await fetch(request(location.origin, 'agent-tokens', { actor }))
    if (response.status === 401 || response.status === 403) {
      await verify()
      return
    }
    const body = await readJSON(response)
    if (response.status !== 200 || !agentList(body)) throw new Error('Connections unavailable')
    setList(body)
  }, [actor, verify])
  const reload = useCallback(async () => {
    setBusy(true)
    try {
      await load()
    } catch {
      setProblem(old => old || 'We could not load your connections.')
    } finally {
      setBusy(false)
    }
  }, [load])
  useEffect(() => { void reload() }, [reload])

  // Resolves to true once the change is known to have happened.
  async function change(path: string, body: object, unknown: string, settle: (response: Response) => Promise<string>) {
    if (busy) return false
    setBusy(true)
    setProblem('')
    let text = unknown
    try {
      const response = await fetch(request(location.origin, path, { actor, body }))
      if (response.status === 401 || response.status === 403) {
        setProblem(signedOut)
        setBusy(false)
        await verify()
        return false
      }
      text = response.status === 429 ? retryNotice(response.headers.get('Retry-After')) : await settle(response)
    } catch {
      // The request may have arrived. The list below shows what happened.
    }
    setProblem(text)
    await reload()
    return text === ''
  }

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = event.currentTarget
    const values = new FormData(form)
    const name = String(values.get('name')).trim()
    const password = String(values.get('password')).normalize('NFC')
    if (!validName(name) || !password) {
      setProblem(validName(name) ? 'Enter your account password.' : 'Give this connection a name with up to 40 characters.')
      form.querySelector<HTMLElement>(validName(name) ? '[name=password]' : '[name=name]')?.focus()
      return
    }
    const unknown = 'We did not get an answer. The connection may have been created. If it is in the list, disconnect it and create a new one.'
    const done = await change('agent-tokens', { password, name }, unknown, async response => {
      const body = await readJSON(response)
      if (response.status === 201 && newAgentToken(body)) {
        setMade(body)
        return ''
      }
      if (response.status === 400) return 'Use a name with letters, numbers and spaces only.'
      if (response.status === 422) return 'Your password is not correct.'
      if (response.status === 409 && apiError(body, 'too_many_tokens')) return 'You already have 5 connections. Disconnect one first.'
      // Also for 503: the database may have made the token before its answer got lost.
      return unknown
    })
    if (done) form.reset()
  }

  async function disconnect(id: string) {
    await change('agent-tokens/revoke', { id }, 'We could not confirm that this connection has ended. Please try again.', async response => {
      if (response.status !== 204) throw new Error('Not confirmed')
      return Promise.resolve('')
    })
    // The button that was used may be gone.
    connections.current?.focus({ preventScroll: true })
  }

  const alert = problem && <p role="alert" className="hint error">{problem}</p>
  if (made && list?.endpoint) return <>
    <p>Add these two where your assistant asks for a remote MCP server.</p>
    <Copy label="Address" value={list.endpoint} />
    <Copy label="Token" value={made.token} />
    <p className="hint">The assistant sends the token as the header <code>Authorization: Bearer</code>.</p>
    <p className="caveat"><Icon name="warning" /><span>This is the only time we show the token. Whoever has it can read your wallet and prepare transfers until you disconnect it.</span></p>
    {alert}
    <button type="button" className="submit" onClick={() => setMade(null)}>Done</button>
  </>
  const items = list?.items ?? []
  return <>
    <p>Ask Claude or another assistant about your balance, history and totals, or let it prepare a transfer.</p>
    {list?.endpoint && <button type="button" className="link" onClick={watch}><Icon name="play" size={16} />Watch the video</button>}
    <div className="facts">
      <Term icon="eye">It can see your balance and your transfers, with names and amounts.</Term>
      <Term icon="lock">It can look up names and prepare transfers, which only you can confirm with your PIN. It cannot send money.</Term>
      <Term icon="devices">To answer you, the company that runs the assistant receives this data. Disconnecting does not delete it there.</Term>
      <Term icon="clock">A connection ends after 30 days, or when you change your password or sign out on all devices.</Term>
    </div>
    {list?.endpoint && <div className="way">
      <h3>Claude and Claude Code</h3>
      <p>They connect without a token. Add this address there and allow it on the page that opens.</p>
      <Copy label="Address" value={list.endpoint} />
    </div>}
    {list?.endpoint === null && <p className="hint">Connections are not available on this server.</p>}
    {list?.endpoint && <form className="secret way" onSubmit={event => void create(event)} noValidate>
      <h3>Another assistant</h3>
      <p>Create a token here and paste it there.</p>
      <label htmlFor="agent-name">Name</label>
      <div className="field"><Icon name="edit" />
        <input id="agent-name" name="name" autoComplete="off" maxLength={40} placeholder="Claude" required /></div>
      <label htmlFor="agent-password">Password</label>
      <div className="field"><Icon name="key" />
        <input id="agent-password" name="password" type="password" autoComplete="current-password" required aria-describedby="agent-why" /></div>
      <p id="agent-why" className="hint">The password you sign in with, so we know it’s you.</p>
      {alert}
      <button className="submit" aria-disabled={busy}>{busy ? 'Please wait…' : 'Create connection'}</button>
    </form>}
    {!list?.endpoint && alert}
    {!list && !busy && <button type="button" className="submit" onClick={() => {
      setProblem('')
      void reload()
    }}>Try again</button>}
    {list && <>
      <h3 className="linksTitle" ref={connections} tabIndex={-1}>Your connections</h3>
      {items.length === 0 && <p className="hint">No connections yet.</p>}
      <ul className="links">{items.map(item => <li key={item.id} className="split">
        <div className="fill"><div className="ell">{item.name}</div>
          <small className="block">{item.lastUsedAt ? 'Last used ' + day(item.lastUsedAt) : 'Never used'} · Ends {day(item.expiresAt)}</small>
          <small className="block">{item.canPrepare ? 'Reads and prepares transfers' : 'Reads only'}</small></div>
        <IconButton icon="close" label={'Disconnect ' + item.name} disabled={busy} onClick={() => void disconnect(item.id)} />
      </li>)}</ul>
    </>}
  </>
}

const Term = ({ icon, children }: { icon: IconName; children: string }) =>
  <div className="term"><Icon name={icon} size={18} /><p>{children}</p></div>

function Copy({ label, value }: { label: string; value: string }) {
  const field = useRef<HTMLInputElement>(null)
  const [status, setStatus] = useState('')
  async function copy() {
    try {
      await navigator.clipboard.writeText(value)
      setStatus(label + ' copied')
    } catch {
      field.current?.select()
      setStatus(label + ' selected. Use Copy on your device.')
    }
  }
  const id = 'agent-' + label.toLowerCase()
  return <div className="secret">
    <label htmlFor={id}>{label}</label>
    <div className="field"><input ref={field} id={id} readOnly value={value} spellCheck={false} />
      <IconButton icon="copy" size={18} label={'Copy ' + label.toLowerCase()} onClick={() => void copy()} /></div>
    <p role="status" className="hint">{status}</p>
  </div>
}
