// nexxo-fp: aac94465
import { useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { handle } from '../../api/contract.ts'
import { coverKeys, covers, type Appearance } from '../../appearance.ts'
import { Brand, CoverArt, Disclosure, IconButton, Title } from '../../components.tsx'
import { useCursorLight } from '../../cursor-light.ts'
import { Icon } from '../../icons.tsx'
import { reveal } from '../../motion.ts'

type Props = {
  notice: string
  look: Appearance
  resetNotice: () => void
  authenticate: (mode: 'signup' | 'login', handle: string, password: string) => Promise<void>
}

// The frame of the pages outside the wallet.
export function Access({ look, children }: { look: Appearance; children: ReactNode }) {
  const art = useRef<HTMLDivElement>(null)
  useCursorLight(art, true)
  return <div className="app"><main className="access">
    <div className="accessArt" ref={art}>
      <CoverArt cover={look.cover} />
      <canvas className="mesh" aria-hidden="true" />
      <Brand />
      <div className="artPicker split" role="group" aria-label="Wallet cover">
        <div><small>Wallet cover</small><p className="coverName">{covers[look.cover].name}</p></div>
        <div className="tools">{coverKeys.map(key => <button type="button" key={key} aria-label={covers[key].name}
          title={covers[key].name} aria-pressed={key === look.cover} style={{ backgroundImage: `url("${covers[key].url}")` }}
          onClick={() => look.change({ cover: key })} />)}</div>
      </div>
    </div>
    <div className="accessPane">
      <div className="accessTop split"><span>Demo wallet</span>
        <IconButton icon={look.dark ? 'sun' : 'moon'} label="Dark theme" pressed={look.dark}
          onClick={() => look.change({ dark: !look.dark })} /></div>
      <section className="authForm">{children}</section>
      <div className="accessBottom"><Disclosure /></div>
    </div>
  </main></div>
}

export function Auth({ authenticate, notice, look, resetNotice }: Props) {
  const [signup, setSignup] = useState(false)
  const [hidden, setHidden] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const name = useRef<HTMLInputElement>(null)
  const secret = useRef<HTMLInputElement>(null)
  const form = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => { reveal(form.current, signup ? 1 : -1) }, [signup])

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy || !name.current || !secret.current) return
    resetNotice()
    // The field shows an @, so accept one when it is typed or pasted as well.
    const login = name.current.value.replace(/^@/, '')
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

  return <Access look={look}>
    <div ref={form}>
      <form key={signup ? 'signup' : 'login'} onSubmit={submit} noValidate>
        <Title>{signup ? 'Create your wallet' : 'Welcome back'}</Title>
        <p>{signup ? 'Start with 1,000,000 demo VND.' : 'Sign in with your Nexxo handle.'}</p>
        <label htmlFor="handle">Handle</label>
        <div className="field"><span className="at" aria-hidden="true">@</span>
          <input ref={name} id="handle" name="username" autoComplete="username" autoCapitalize="none"
            spellCheck={false} required aria-invalid={error === 'handle'} aria-describedby="handle-help"
            onChange={() => setError('')} /></div>
        <div id="handle-help" className={error === 'handle' ? 'hint error' : 'hint'}>
          {signup || error === 'handle' ? 'Use 3–20 lowercase letters, numbers or underscores.' : ''}</div>
        <label htmlFor="password">Password</label>
        <div className="field"><Icon name="key" />
          <input ref={secret} name="password" id="password" type={hidden ? 'password' : 'text'}
            autoComplete={signup ? 'new-password' : 'current-password'} required aria-invalid={error === 'password'}
            aria-describedby="password-help" onChange={() => setError('')} />
          <IconButton icon={hidden ? 'eye' : 'hide'} size={18} label={hidden ? 'Show password' : 'Hide password'}
            onClick={() => setHidden(!hidden)} /></div>
        <div id="password-help" className={error === 'password' ? 'hint error' : 'hint'}>
          {signup ? '15–128 characters. Spaces are welcome. A lost password cannot be reset.' : error === 'password' ? 'Enter your password.' : ''}</div>
        {notice && <p className="caveat" role="alert"><Icon name="warning" /><span>{notice}</span></p>}
        <button className="submit" aria-disabled={busy}>{busy ? 'Please wait…' : signup ? 'Create wallet' : 'Sign in'}</button>
        <div className="alternate">{signup ? 'Already have a wallet?' : 'New to Nexxo?'}{' '}
          <button type="button" className="link" disabled={busy} onClick={() => {
            setSignup(!signup)
            setError('')
            setHidden(true)
            resetNotice()
          }}>{signup ? 'Sign in' : 'Create wallet'}</button></div>
      </form>
    </div>
  </Access>
}
