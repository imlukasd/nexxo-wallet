// nexxo-fp: f59a29d1
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { identity, type Identity } from './api/contract.ts'
import { readJSON, request } from './api/http.ts'
import { useAppearance } from './appearance.ts'
import { Brand } from './components.tsx'
import { Auth } from './features/auth/Auth.tsx'
import { WalletScreen } from './features/wallet/WalletScreen.tsx'

// The server asks for one second when it is only busy, and for the rest of the
// minute when the limit is used up. Being busy is not the user's fault.
function retryNotice(after: string | null) {
  if (!after || !/^[1-9]\d{0,3}$/.test(after)) return 'Too many attempts. Please try again later.'
  return after === '1' ? 'The server is busy. Please try again in a moment.' :
    `Too many attempts. Please try again in ${after} seconds.`
}

type Access = 'checking' | 'ready' | 'error'

export function App() {
  const [user, setUser] = useState<Identity | null>(null)
  const [access, setAccess] = useState<Access>('checking')
  const [notice, setNotice] = useState('')
  const [generation, setGeneration] = useState(0)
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
      setUser(current)
      setGeneration(attempt)
      setAccess('ready')
    } catch {
      if (attempt === ticket.current) setAccess('error')
    }
  }, [conceal])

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
      else if (response.status === 409) setNotice('This handle is already taken.')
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

  async function logout() {
    if (writing.current) return
    writing.current = true
    ++ticket.current
    setUser(null)
    setAccess('checking')
    setNotice('')
    try {
      const response = await fetch(request(location.origin, 'logout', { body: {} }))
      if (response.status !== 204) throw new Error('Logout not confirmed')
    } catch {
      setNotice('Sign-out was not confirmed. Check your session before leaving this device.')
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
    <div ref={content} className={access === 'ready' ? undefined : 'veiled'}>
      {user ? <WalletScreen key={user.id} user={user} ready={access === 'ready'} suspended={access === 'error'} look={look}
        generation={generation} isVerified={isVerified} verify={verify} logout={logout} notice={notice} /> :
        access !== 'checking' || generation > 0 ?
          <Auth notice={notice} look={look} resetNotice={() => setNotice('')} authenticate={authenticate} /> : null}
    </div>
  </>
}
