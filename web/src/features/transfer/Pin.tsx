// nexxo-fp: 3dc8583f
import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react'
import { pinState, type PinReason, type PinState } from '../../api/contract.ts'
import { readJSON, request } from '../../api/http.ts'
import { IconButton, Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { reveal } from '../../motion.ts'

// Resolves to what went wrong, or to nothing after the PIN was saved.
export type SavePin = (password: string, pin: string) => Promise<string>

const digits = (value: string) => /^\d{6}$/.test(value)
// The server refuses the same PINs.
const weak = (pin: string) => /^(\d)\1{5}$/.test(pin) || '0123456789'.includes(pin) || '9876543210'.includes(pin)

// Six cells show how many digits are typed, or the digits on request. The input itself stays one field, so
// pasting, deleting and screen readers work as usual.
function PinField({ name, label, invalid, hint }: { name: string; label: string; invalid?: boolean; hint?: string }) {
  const input = useRef<HTMLInputElement>(null)
  const [typed, setTyped] = useState('')
  const [hidden, setHidden] = useState(true)
  useEffect(() => {
    const form = input.current?.form
    const clear = () => {
      setTyped('')
      setHidden(true)
    }
    form?.addEventListener('reset', clear)
    return () => form?.removeEventListener('reset', clear)
  }, [])
  return <><label htmlFor={'pin-' + name}>{label}</label>
    <div className="pinField">
      <input ref={input} id={'pin-' + name} name={name} type={hidden ? 'password' : 'text'} inputMode="numeric" autoComplete="off" maxLength={6}
        required aria-invalid={invalid} aria-describedby={hint} onChange={event => setTyped(event.target.value)} />
      {[0, 1, 2, 3, 4, 5].map(cell => <span key={cell} aria-hidden="true"
        className={'cell' + (cell < typed.length ? hidden ? ' on' : ' on shown' : '') + (cell === Math.min(typed.length, 5) ? ' next' : '')}>
        {hidden ? '' : typed[cell]}</span>)}
      <IconButton icon={hidden ? 'eye' : 'hide'} size={18} label={hidden ? 'Show PIN' : 'Hide PIN'} onClick={() => setHidden(!hidden)} />
    </div></>
}

// Sets the first PIN, replaces one and ends a lock. All three need the password.
export function PinSetup({ save, saved, label = 'Save PIN', note }: {
  save: SavePin; saved?: () => void; label?: string; note?: string
}) {
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState({ text: '', failed: false })
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const values = new FormData(form)
    const password = String(values.get('password')).normalize('NFC')
    const next = String(values.get('next'))
    const problem = !digits(next) ? ['next', 'Your PIN needs 6 digits.'] :
      weak(next) ? ['next', 'That PIN is too easy to guess. Avoid ones like 111111 or 123456.'] :
      next !== values.get('repeat') ? ['repeat', 'The two PINs do not match. Try again.'] :
      !password ? ['password', 'Enter your account password.'] : null
    if (problem) {
      setStatus({ text: problem[1] ?? '', failed: true })
      form.querySelector<HTMLElement>(`[name=${problem[0]}]`)?.focus()
      return
    }
    setBusy(true)
    setStatus({ text: '', failed: false })
    const failure = await save(password, next)
    setBusy(false)
    setStatus({ text: failure || 'PIN saved. Use it the next time you send money.', failed: failure !== '' })
    if (failure) return
    form.reset()
    saved?.()
  }
  return <form className="secret" onSubmit={event => void submit(event)} noValidate>
    <PinField name="next" label="New PIN" hint="pin-rule" />
    <p id="pin-rule" className="hint">6 digits. Avoid easy ones like 123456.</p>
    <PinField name="repeat" label="Repeat new PIN" />
    <label htmlFor="pin-password">Password</label>
    <div className="field"><Icon name="key" />
      <input id="pin-password" name="password" type="password" autoComplete="current-password" required aria-describedby="pin-why" /></div>
    <p id="pin-why" className="hint">The password you sign in with, so we know it’s you.</p>
    <p role={status.failed ? 'alert' : 'status'} className={status.failed ? 'hint error' : 'hint'}>{status.text}</p>
    <div className="end">
      <button className="submit" aria-disabled={busy}>{busy ? 'Please wait…' : label}</button>
      {note && <p className="hint">{note}</p>}
    </div>
  </form>
}

// A screen of its own, because choosing a PIN is not part of checking a transfer.
export function PinScreen({ locked, to, save, back, done }: {
  locked: boolean; to: string; save: SavePin; back: () => void; done: () => void
}) {
  const intro = useRef<HTMLParagraphElement>(null)
  useLayoutEffect(() => reveal(intro.current?.parentElement), [])
  return <>
    <header className="row"><IconButton icon="prev" label="Back" onClick={back} />
      <Title dialog>{locked ? 'Choose a new PIN' : 'Create your PIN'}</Title></header>
    <p ref={intro} className="intro">{locked ? 'Your old PIN no longer works. Pick 6 new digits that only you know.' :
      'Pick 6 digits that only you know. We’ll ask for them each time you send money, to keep your money safe.'}</p>
    <PinSetup save={save} saved={done} label="Save and continue" note={`Next, you’ll go back to your transfer to ${to}.`} />
  </>
}

const left = (tries: number) => tries === 1 ? '1 try left' : tries + ' tries left'

// Asks for the PIN of one transfer, or offers to choose one if there is none to enter.
// The state is a hint. If it cannot be read, the server still decides.
export function PinGate({ actor, reason, earlier, fresh, ready, consent = () => true, label, choose, submit }: {
  actor: string
  // Why the server refused the last request of this transfer.
  reason?: PinReason
  // An earlier attempt is still open, so never say that nothing was sent.
  earlier?: boolean
  // The PIN was chosen a moment ago, so an earlier refusal no longer counts.
  fresh: boolean
  ready: boolean
  // Asked last. False keeps the typed PIN, because the page explains what is missing.
  consent?: () => boolean
  label: string
  choose: (locked: boolean) => void
  submit: (pin: string) => void
}) {
  const [state, setState] = useState<PinState | 'checking' | 'unavailable'>(fresh ? { state: 'active', triesLeft: 5 } : 'checking')
  const [invalid, setInvalid] = useState(false)
  const form = useRef<HTMLFormElement>(null)
  const start = useRef<HTMLButtonElement>(null)
  const refused = fresh ? undefined : reason
  const missing = refused === 'pin_not_set' || refused === 'pin_locked' ||
    (typeof state === 'object' && state.state !== 'active')
  const asked = !missing && (refused !== undefined || state !== 'checking')
  const focus = refused !== undefined || fresh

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
    if (focus) (asked ? form.current?.querySelector('input') : start.current)?.focus({ preventScroll: true })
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
    if (!consent()) return
    event.currentTarget.reset()
    submit(pin)
  }
  if (missing) {
    const locked = refused === 'pin_locked' || (typeof state === 'object' && state.state === 'locked')
    return <>
      {locked ? <p className="caveat" role="alert"><Icon name="warning" />
        <span>Your PIN is locked after 5 wrong tries, to protect your money. Choose a new one to continue.</span></p> :
        <p className="hint">You need a PIN to send money. It only takes a moment to create.</p>}
      <button ref={start} type="button" className="submit" onClick={() => choose(locked)}>
        {locked ? 'Choose a new PIN' : 'Create PIN to continue'}</button>
    </>
  }
  const tries = typeof state === 'object' ? ' ' + left(state.triesLeft) + '.' : ''
  return <form ref={form} className="secret" onSubmit={enter} onChange={() => setInvalid(false)} noValidate>
    {asked && <PinField name="pin" label="Transfer PIN" invalid={invalid || refused === 'pin_incorrect'} hint="pin-info" />}
    <p id="pin-info" role={invalid || refused ? 'alert' : undefined} className={invalid || refused ? 'hint error' : 'hint'}>
      {invalid ? 'Enter all 6 digits of your PIN.' : refused === 'pin_incorrect' ? 'Wrong PIN.' + (earlier ? '' : ' Nothing was sent.') + tries :
        refused ? 'Enter your PIN to continue.' :
        fresh ? 'Your new PIN is ready. Enter it to continue.' :
        typeof state === 'object' && state.triesLeft < 5 ? left(state.triesLeft) + ' before your PIN is locked.' : ''}</p>
    <button className="submit" aria-disabled={!ready || !asked}>{label}</button>
  </form>
}
