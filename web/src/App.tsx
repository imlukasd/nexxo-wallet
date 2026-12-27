// nexxo-fp: f59a29d1
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { identity, type Identity } from './api/contract.ts'
import { readJSON, request, sessionSeconds } from './api/http.ts'
import { useAppearance } from './appearance.ts'
import { Brand } from './components.tsx'
import { Auth } from './features/auth/Auth.tsx'
import { Idle } from './features/auth/Idle.tsx'
import { dropDraft, tabStorage } from './features/transfer/draft.ts'
import { WalletScreen } from './features/wallet/WalletScreen.tsx'

// The server asks for one second when it is only busy, and for the rest of the
// minute when the limit is used up. Being busy is not the user's fault.
function retryNotice(after: string | null) {
  if (!after || !/^[1-9]\d{0,3}$/.test(after)) return 'Too many attempts. Please try again later.'
  return after === '1' ? 'The server is busy. Please try again in a moment.' :
    `Too many attempts. Please try again in ${after} seconds.`
}

type Access = 'checking' | 'ready' | 'error'
// When the server ends the session unless a wallet request extends it. Only the
// server knows this, because another tab may still be in use.
type Deadline = { at: number; warn: boolean }
const warning = 75_000

export function App() {
  const [user, setUser] = useState<Identity | null>(null)
  const [access, setAccess] = useState<Access>('checking')
  const [notice, setNotice] = useState('')
  const [generation, setGeneration] = useState(0)
  const [deadline, setDeadline] = useState<Deadline | null>(null)
  const endsAt = useRef(Infinity)
  const asking = useRef<Promise<void> | null>(null)
  const look = useAppearance()
  const ticket = useRef(0)
  // Incrementing the ticket revokes old operations before React hides the wallet.
  const isVerified = useCallback((value: number) => ticket.current === value, [])
  const writing = useRef(false)
  const verifyAfterWrite = useRef(false)
  const content = useRef<HTMLDivElement>(null)
  const focused = useRef<HTMLElement | null>(null)

  // Hiding the view makes the browser drop focus, so remember it first.
  const conceal = useCallback(() => {
    const element = document.activeElement
    if (element instanceof HTMLElement && content.current?.contains(element)) focused.current = element
    setAccess('checking')
  }, [])

  const schedule = useCallback((response: Response | null, warn = false) => {
    const seconds = response && sessionSeconds(response)
    endsAt.current = seconds === null ? Infinity : Date.now() + seconds * 1000
    setDeadline(seconds === null ? null : { at: endsAt.current, warn: warn && seconds * 1000 <= warning })
  }, [])

  // A different user mounts a new view, which disconnects the old element.
  useLayoutEffect(() => {
    if (access !== 'ready') return
    const element = focused.current
    focused.current = null
    // A dialog that opens again takes focus first, so return it to the same field.
    if (element?.isConnected && (document.activeElement === document.body || element.closest('dialog[open]'))) {
      element.focus({ preventScroll: true })
    }
  }, [access])

  const verify = useCallback(async () => {
    if (writing.current) {
      verifyAfterWrite.current = true
      conceal()
      return
    }
    const attempt = ++ticket.current
    conceal()
    try {
      const response = await fetch(request(location.origin, 'me'))
      const current = response.status === 401 ? null :
        response.status === 200 ? identity(await readJSON(response)) : undefined
      if (current === undefined) throw new Error('Session unavailable')
      if (attempt !== ticket.current) return
      if (!current && Date.now() >= endsAt.current) setNotice('You were signed out to protect your wallet. Sign in to continue.')
      schedule(current && response)
      setUser(current)
      setGeneration(attempt)
      setAccess('ready')
    } catch {
      if (attempt === ticket.current) setAccess('error')
    }
  }, [conceal, schedule])

  // Ask without reloading the wallet. A reload counts as use, so a page that
  // nobody touches must never cause one while its session is alive.
  const question = useCallback(async (actor: string) => {
    const attempt = ticket.current
    try {
      const response = await fetch(request(location.origin, 'me'))
      const current = response.status === 401 ? null : response.status === 200 ? identity(await readJSON(response)) : undefined
      if (current === undefined) throw new Error('Session unavailable')
      if (attempt !== ticket.current || writing.current) return
      if (current?.id === actor) {
        schedule(response, true)
        return
      }
    } catch {
      if (attempt !== ticket.current) return
      // The server rounds down, so the session can live up to a second longer.
      if (Date.now() < endsAt.current + 1000) setDeadline(old => old && { ...old, warn: true })
      else {
        // Hide the wallet. Only the user may try again, because that is use.
        ++ticket.current
        conceal()
        setAccess('error')
      }
      return
    }
    await verify()
  }, [conceal, schedule, verify])

  // One question at a time.
  const ask = useCallback((actor: string) => {
    if (writing.current) return Promise.resolve()
    asking.current ??= question(actor).finally(() => { asking.current = null })
    return asking.current
  }, [question])

  // Compare with the clock often: timers stand still while a computer sleeps.
  useEffect(() => {
    if (access !== 'ready' || !user || !deadline) return
    const timer = setInterval(() => {
      if (deadline.warn || Date.now() >= deadline.at - warning) void ask(user.id)
    }, 5000)
    return () => clearInterval(timer)
  }, [access, user, deadline, ask])

  async function stay(actor: string) {
    try {
      await fetch(request(location.origin, 'wallet', { actor }))
    } catch {
      // The next question shows whether it was extended.
    }
    // A question from before the extension would give the old answer.
    await asking.current
    await ask(actor)
  }

  useEffect(() => {
    const invalidate = () => { ++ticket.current }
    function hide() {
      if (writing.current) verifyAfterWrite.current = true
      else invalidate()
      conceal()
    }
    function restore() {
      if (document.hidden) hide()
      else void verify()
    }
    function show(event: PageTransitionEvent) {
      if (event.persisted) restore()
    }
    void verify()
    window.addEventListener('pagehide', hide)
    window.addEventListener('pageshow', show)
    window.addEventListener('focus', restore)
    document.addEventListener('visibilitychange', restore)
    return () => {
      invalidate()
      window.removeEventListener('pagehide', hide)
      window.removeEventListener('pageshow', show)
      window.removeEventListener('focus', restore)
      document.removeEventListener('visibilitychange', restore)
    }
  }, [verify, conceal])

  async function authenticate(mode: 'signup' | 'login', handle: string, password: string) {
    if (writing.current) return
    writing.current = true
    ++ticket.current
    setNotice('')
    try {
      const response = await fetch(request(location.origin, mode, { body: { handle, password } }))
      if (response.status === (mode === 'signup' ? 201 : 200)) {
        identity(await readJSON(response))
        verifyAfterWrite.current = true
      } else if (response.status === 401) setNotice('Invalid handle or password.')
      else if (response.status === 409) setNotice('This handle is not available. Please choose another.')
      else if (response.status === 429) setNotice(retryNotice(response.headers.get('Retry-After')))
      else if (response.status === 400) setNotice('Check your handle and password.')
      else throw new Error('Authentication unavailable')
    } catch {
      setNotice('Could not confirm the request. Check your connection and try signing in.')
      verifyAfterWrite.current = true
    } finally {
      writing.current = false
    }
    if (verifyAfterWrite.current) {
      verifyAfterWrite.current = false
      await verify()
    } else setAccess('ready')
  }

  // Resolves to what went wrong, or to nothing after a confirmed change.
  async function changePassword(actor: string, current: string, password: string) {
    if (writing.current) return 'Please try again in a moment.'
    writing.current = true
    setNotice('')
    let problem = ''
    try {
      const response = await fetch(request(location.origin, 'password', { actor, body: { current, password } }))
      if (response.status === 422) problem = 'Your current password is not correct.'
      else if (response.status === 429) problem = retryNotice(response.headers.get('Retry-After'))
      else if (response.status === 400) problem = 'Choose a different password with 15–128 characters.'
      else if (response.status === 401 || response.status === 403) {
        problem = 'Your password was not changed, because this sign-in has ended.'
        setNotice(problem)
        verifyAfterWrite.current = true
      } else if (response.status === 204) verifyAfterWrite.current = true
      else throw new Error('Password change not confirmed')
    } catch {
      problem = 'The change was not confirmed. If you are signed out, try your new password first, then the old one.'
      setNotice(problem)
      verifyAfterWrite.current = true
    } finally {
      writing.current = false
    }
    if (verifyAfterWrite.current) {
      verifyAfterWrite.current = false
      await verify()
    }
    return problem
  }

  // Resolves to what went wrong, or to nothing after the PIN was saved.
  async function savePin(actor: string, password: string, pin: string) {
    if (writing.current) return 'Please try again in a moment.'
    writing.current = true
    let problem = ''
    try {
      const response = await fetch(request(location.origin, 'pin', { actor, body: { password, pin } }))
      if (response.status === 422) problem = 'Your password is not correct.'
      else if (response.status === 429) problem = retryNotice(response.headers.get('Retry-After'))
      else if (response.status === 400) problem = 'That PIN is too easy to guess. Choose another one.'
      else if (response.status === 401 || response.status === 403) {
        problem = 'You were signed out, so your PIN was not saved.'
        setNotice(problem)
        verifyAfterWrite.current = true
      } else if (response.status !== 204) throw new Error('PIN not confirmed')
    } catch {
      // Saving the same PIN again is harmless, so there is nothing to recover.
      problem = 'We could not check that your PIN was saved. Please save it again.'
    } finally {
      writing.current = false
    }
    if (verifyAfterWrite.current) {
      verifyAfterWrite.current = false
      await verify()
    }
    return problem
  }

  async function logout(everywhere?: string) {
    if (writing.current) return
    writing.current = true
    ++ticket.current
    // Somebody else may use this device next. A session that merely ended keeps the list.
    if (user) dropDraft(tabStorage, user.id)
    setUser(null)
    setAccess('checking')
    setNotice('')
    try {
      const response = await fetch(request(location.origin, everywhere ? 'logout-all' : 'logout', { actor: everywhere, body: {} }))
      if (response.status !== 204) throw new Error('Logout not confirmed')
    } catch {
      setNotice('Sign-out was not confirmed. ' + (everywhere ? 'Other devices may still be signed in. Sign in and try again.' :
        'Check your session before leaving this device.'))
      verifyAfterWrite.current = true
    } finally {
      writing.current = false
    }
    if (verifyAfterWrite.current) {
      verifyAfterWrite.current = false
      await verify()
    } else setAccess('ready')
  }

  // The veil hides private content at once but keeps its scroll position and
  // running motion. Focus and assistive technology lose it like a hidden view.
  return <>
    {access !== 'ready' && <div className="waiting">
      <Brand />
      {access === 'checking' ? <p role="status">Checking your session…</p> : <>
        <p role="alert">{notice || 'Your session could not be verified.'}</p>
        <button type="button" className="submit" onClick={() => void verify()}>Try again</button>
      </>}
    </div>}
    {user && access === 'ready' && deadline?.warn && <Idle stay={() => stay(user.id)} leave={() => void logout()} />}
    <div ref={content} className={access === 'ready' ? undefined : 'veiled'}>
      {user ? <WalletScreen key={user.id} user={user} ready={access === 'ready'} suspended={access === 'error'} look={look}
        generation={generation} isVerified={isVerified} verify={verify} notice={notice} logout={() => logout()} logoutAll={() => logout(user.id)}
        changePassword={(current, password) => changePassword(user.id, current, password)}
        savePin={(password, pin) => savePin(user.id, password, pin)} /> :
        access !== 'checking' || generation > 0 ?
          <Auth notice={notice} look={look} resetNotice={() => setNotice('')} authenticate={authenticate} /> : null}
    </div>
  </>
}
