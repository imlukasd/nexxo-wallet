// nexxo-fp: aac94465
import { useRef, useState, type FormEvent } from 'react'
import { handle } from '../../api/contract.ts'
import { Arrow, Brand, Disclosure, Title } from '../../components.tsx'

type Props = {
  notice: string
  resetNotice: () => void
  authenticate: (mode: 'signup' | 'login', handle: string, password: string) => Promise<void>
}

export function Auth({ authenticate, notice, resetNotice }: Props) {
  const [signup, setSignup] = useState(false)
  const [hidden, setHidden] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const name = useRef<HTMLInputElement>(null)
  const secret = useRef<HTMLInputElement>(null)
  const action = signup ? 'Create account' : 'Log in'

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy || !name.current || !secret.current) return
    resetNotice()
    const login = name.current.value
    const password = secret.current.value.normalize('NFC')
    const size = Array.from(password).length
    if (!handle(login)) {
      setError('handle')
      name.current.focus()
      return
    }
    if (!password || (signup && (size < 15 || size > 128))) {
      setError('password')
      secret.current.focus()
      return
    }
    setBusy(true)
    setError('')
    await authenticate(signup ? 'signup' : 'login', login, password)
    setBusy(false)
  }

  return <main className="auth">
    <div className="auth-main">
      <Brand />
      <form key={action} onSubmit={submit} noValidate>
        <Title>{action}</Title>
        <p className="intro">{signup ? 'Start with 1,000,000 demo VND. Choose a unique demo passphrase.' : 'Enter your details to open your wallet.'}</p>
        <label htmlFor="handle">Handle</label>
        <input ref={name} id="handle" name="username" autoComplete="username" autoCapitalize="none"
          spellCheck={false} required aria-invalid={error === 'handle'} aria-describedby="handle-help"
          onChange={() => setError('')} />
        <small id="handle-help" className={error === 'handle' ? 'error' : ''}>
          {signup || error === 'handle' ? 'Use 3–20 lowercase letters, numbers or underscores.' : ''}
        </small>
        <label htmlFor="password">Password</label>
        <div className="password">
          <input ref={secret} name="password" id="password" type={hidden ? 'password' : 'text'}
            autoComplete={signup ? 'new-password' : 'current-password'} required aria-invalid={error === 'password'}
            aria-describedby="password-help" onChange={() => setError('')} />
          <button type="button" className="text" aria-label={hidden ? 'Show password' : 'Hide password'}
            onClick={() => setHidden(!hidden)}>{hidden ? 'Show' : 'Hide'}</button>
        </div>
        <small id="password-help" className={error === 'password' ? 'error' : ''}>
          {signup ? '15–128 characters. Spaces are welcome.' : error === 'password' ? 'Enter your password.' : ''}
        </small>
        {notice && <p role="alert">{notice}</p>}
        <button className="primary wide" aria-disabled={busy}>{busy ? 'Please wait…' : action}<Arrow /></button>
        <div className="switch">{signup ? 'Already have an account?' : 'New to Nexxo?'}
          <button type="button" className="text" disabled={busy} onClick={() => {
            setSignup(!signup)
            setError('')
            setHidden(true)
            resetNotice()
          }}>{signup ? 'Log in' : 'Create account'}</button>
        </div>
      </form>
      <Disclosure />
    </div>
    <aside className="paper">
      <div>
        <p className="eyebrow">Opening balance</p>
        <p className="opening">1,000,000 <span>VND</span></p>
        <p>Each new wallet starts with a one-time credit of simulated VND.</p>
      </div>
      <svg aria-hidden="true" viewBox="0 0 600 480" preserveAspectRatio="none">
        {Array.from({ length: 66 }, (_, i) =>
          <path key={i} d={`M-5 ${190 + i * 4} C200 ${480 - i * 6},390 ${-200 + i * 12},605 ${90 + i * 5}`}/>)}
      </svg>
      <Disclosure />
    </aside>
  </main>
}
