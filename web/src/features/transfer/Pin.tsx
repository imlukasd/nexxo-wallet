// nexxo-fp: 3dc8583f
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { pinState, type PinReason, type PinState } from '../../api/contract.ts'
import { readJSON, request } from '../../api/http.ts'
import { Icon } from '../../icons.tsx'

// Resolves to what went wrong, or to nothing after the PIN was saved.
export type SavePin = (password: string, pin: string) => Promise<string>

const digits = (value: string) => /^\d{6}$/.test(value)
// The server refuses the same PINs.
const weak = (pin: string) => /^(\d)\1{5}$/.test(pin) || '0123456789'.includes(pin) || '9876543210'.includes(pin)

function PinField({ name, label, invalid, hint }: { name: string; label: string; invalid?: boolean; hint?: string }) {
  return <><label htmlFor={'pin-' + name}>{label}</label>
    <div className="field"><Icon name="key" />
      <input id={'pin-' + name} name={name} type="password" inputMode="numeric" autoComplete="off" maxLength={6}
        required aria-invalid={invalid} aria-describedby={hint} /></div></>
}

// Sets the first PIN, replaces one and ends a lock. All three need the password.
export function PinSetup({ save, saved }: { save: SavePin; saved?: () => void }) {
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState({ text: '', failed: false })
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const values = new FormData(form)
    const password = String(values.get('password')).normalize('NFC')
    const next = String(values.get('next'))
    const problem = !password ? ['password', 'Enter your password.'] :
      !digits(next) ? ['next', 'Use exactly six digits.'] :
      weak(next) ? ['next', 'That PIN is easy to guess. Avoid one repeated digit and straight runs.'] :
      next !== values.get('repeat') ? ['repeat', 'The two PINs do not match.'] : null
    if (problem) {
      setStatus({ text: problem[1] ?? '', failed: true })
      form.querySelector<HTMLElement>(`[name=${problem[0]}]`)?.focus()
      return
    }
    setBusy(true)
    setStatus({ text: '', failed: false })
    const failure = await save(password, next)
    setBusy(false)
    setStatus({ text: failure || 'PIN saved. Use it for every transfer.', failed: failure !== '' })
    if (failure) return
    form.reset()
    saved?.()
  }
  return <form className="secret" onSubmit={event => void submit(event)} noValidate>
    <label htmlFor="pin-password">Password</label>
    <div className="field"><Icon name="key" />
      <input id="pin-password" name="password" type="password" autoComplete="current-password" required /></div>
    <PinField name="next" label="New PIN" hint="pin-rule" />
    <p id="pin-rule" className="hint">Six digits. You enter it for every transfer.</p>
    <PinField name="repeat" label="Repeat new PIN" />
    <p role={status.failed ? 'alert' : 'status'} className={status.failed ? 'hint error' : 'hint'}>{status.text}</p>
    <button className="submit" aria-disabled={busy}>{busy ? 'Please wait…' : 'Save PIN'}</button>
  </form>
}

const left = (tries: number) => tries === 1 ? '1 try left' : tries + ' tries left'

// Asks for the PIN of one transfer, or for a new PIN if there is none to enter.
// The state is a hint. If it cannot be read, the server still decides.
export function PinGate({ actor, reason, earlier, ready, label, save, submit }: {
  actor: string
  // Why the server refused the last request of this transfer.
  reason?: PinReason
  // An earlier attempt is still open, so never say that nothing was sent.
  earlier?: boolean
  ready: boolean
  label: string
  save: SavePin
  submit: (pin: string) => void
}) {
  const [state, setState] = useState<PinState | 'checking' | 'unavailable'>('checking')
  const [replaced, setReplaced] = useState(false)
  const [invalid, setInvalid] = useState(false)
  const form = useRef<HTMLFormElement>(null)
  const refused = replaced ? undefined : reason
  const missing = refused === 'pin_not_set' || refused === 'pin_locked' ||
    (typeof state === 'object' && state.state !== 'active')
  const asked = !missing && (refused !== undefined || state !== 'checking')
  const focus = refused !== undefined || replaced

  useEffect(() => {
    let current = true
    async function look() {
      const response = await fetch(request(location.origin, 'pin', { actor }), { signal: AbortSignal.timeout(3000) })
      const body = await readJSON(response)
      return response.status === 200 && pinState(body) ? body : 'unavailable'
    }
    void look().catch(() => 'unavailable' as const).then(result => { if (current) setState(result) })
    return () => { current = false }
  }, [actor])
  useEffect(() => {
    if (asked && focus) form.current?.querySelector('input')?.focus({ preventScroll: true })
  }, [asked, focus])

  function enter(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const pin = String(new FormData(event.currentTarget).get('pin'))
    if (!ready || !asked) return
    if (!digits(pin)) {
      setInvalid(true)
      form.current?.querySelector('input')?.focus()
      return
    }
    event.currentTarget.reset()
    submit(pin)
  }
  if (missing) {
    const locked = refused === 'pin_locked' || (typeof state === 'object' && state.state === 'locked')
    return <>
      {locked ? <p className="caveat" role="alert"><Icon name="warning" />
        <span>Your PIN is locked after five wrong tries. Set a new one with your password to send again.</span></p> :
        <p className="hint">Set a transfer PIN first.{earlier ? '' : ' Nothing is sent yet.'}</p>}
      <PinSetup save={save} saved={() => {
        setState({ state: 'active', triesLeft: 5 })
        setReplaced(true)
      }} />
    </>
  }
  const tries = typeof state === 'object' ? ' ' + left(state.triesLeft) + '.' : ''
  return <form ref={form} className="secret" onSubmit={enter} onChange={() => setInvalid(false)} noValidate>
    {asked && <PinField name="pin" label="Transfer PIN" invalid={invalid || refused === 'pin_incorrect'} hint="pin-info" />}
    <p id="pin-info" role={invalid || refused ? 'alert' : undefined} className={invalid || refused ? 'hint error' : 'hint'}>
      {invalid ? 'Enter the six digits of your PIN.' : refused === 'pin_incorrect' ? 'Wrong PIN.' + (earlier ? '' : ' Nothing was sent.') + tries :
        refused ? 'Enter your PIN to continue.' :
        typeof state === 'object' && state.triesLeft < 5 ? left(state.triesLeft) + ' before your PIN is locked.' : ''}</p>
    <button className="submit" aria-disabled={!ready || !asked}>{label}</button>
  </form>
}
