// nexxo-fp: 44455ccc
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { approvalReview, approved, type ApprovalReview, type Identity } from '../../api/contract.ts'
import { apiError, readJSON, request, retryNotice } from '../../api/http.ts'
import type { Appearance } from '../../appearance.ts'
import { Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { Access } from './Auth.tsx'

// The address of the page is not kept in the history, because the password was typed here.
const leave = (address: string) => { location.replace(address) }

// An assistant sent the browser here. Its request stays in the address, and the
// server alone decides what it means and where an answer may go.
export function Authorize({ user, look, verify, logout }: {
  user: Identity; look: Appearance; verify: () => Promise<void>; logout: () => Promise<void>
}) {
  const [review, setReview] = useState<ApprovalReview | 'unknown' | null>(null)
  const [busy, setBusy] = useState(true)
  const [problem, setProblem] = useState('')
  const form = useRef<HTMLFormElement>(null)
  const query = location.search.slice(1)

  const load = useCallback(async () => {
    setBusy(true)
    setProblem('')
    try {
      const response = await fetch(request(location.origin, 'agent-approval?' + query, { actor: user.id }))
      if (response.status === 401 || response.status === 403) {
        await verify()
        throw new Error('Not confirmed')
      }
      const body = await readJSON(response)
      if (response.status === 400 && apiError(body, 'unknown_client')) setReview('unknown')
      else if (response.status !== 200 || !approvalReview(body)) throw new Error('Review unavailable')
      else if (body.valid) setReview(body)
      else {
        // The assistant asked for something this wallet does not do. It has to hear that itself.
        leave(body.refuseUrl)
        return
      }
    } catch {
      setProblem('We could not load this request.')
    }
    setBusy(false)
  }, [query, user.id, verify])
  useEffect(() => { void load() }, [load])

  async function allow(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const values = new FormData(event.currentTarget)
    const password = String(values.get('password')).normalize('NFC')
    if (!password) {
      setProblem('Enter your account password.')
      form.current?.querySelector<HTMLElement>('[name=password]')?.focus()
      return
    }
    setBusy(true)
    setProblem('')
    // Without the answer the assistant has no code, so nothing can come of it.
    let text = 'We did not get an answer. Nothing is connected yet, so you can try again.'
    try {
      const response = await fetch(request(location.origin, 'agent-approval', {
        actor: user.id, body: { request: query, password, prepare: values.has('prepare') },
      }))
      const body = await readJSON(response)
      if (response.status === 200 && approved(body)) {
        form.current?.reset()
        leave(body.redirectUrl)
        return
      }
      if (response.status === 401 || response.status === 403) {
        await verify()
        text = 'Your sign-in could not be confirmed. Nothing is connected yet.'
      } else if (response.status === 422) text = 'Your password is not correct.'
      else if (response.status === 429) text = retryNotice(response.headers.get('Retry-After'))
      else if (response.status === 409 && apiError(body, 'too_many_tokens')) {
        text = 'You already have 5 connections. Open your wallet in another tab and disconnect one first.'
      }
    } catch {
      // The text above says it.
    }
    setProblem(text)
    setBusy(false)
  }

  const alert = problem && <p role="alert" className="hint error">{problem}</p>
  if (review === null) return <Access look={look}>
    {busy ? <p role="status">Checking this request…</p> : <>
      {alert}
      <button type="button" className="submit" onClick={() => void load()}>Try again</button>
    </>}
  </Access>
  if (review === 'unknown') return <Access look={look}>
    <Title>Not connected</Title>
    <p role="alert">Your wallet does not know the app that sent you here, so nothing was shared. If somebody sent you this link, do not use it.</p>
    <a className="link" href="/">Open your wallet</a>
  </Access>
  return <Access look={look}>
    <form className="consent" ref={form} onSubmit={event => void allow(event)} noValidate>
      <Title>{'Connect ' + review.client}</Title>
      <p>To the wallet of <b>@{user.handle}</b>. The answer goes to <b>{review.host}</b>{review.local ? ', a program on this computer.' : '.'}</p>
      <p className="caveat"><Icon name="warning" /><span>Allow this only if you just started this in {review.client} yourself.</span></p>
      <div className="facts">
        <p>It can see your balance and your transfers, with names and amounts. It cannot send money.</p>
        <p>To answer you, the company that runs the assistant receives this data. Disconnecting does not delete it there.</p>
        <p>The connection ends after 30 days, when you disconnect it, or when you change your password or sign out on all devices.</p>
      </div>
      {review.prepare && <label className="repeat"><input type="checkbox" name="prepare" />
        <span>Also let it look up names and prepare transfers. Only you can confirm them, with your PIN.</span></label>}
      <label htmlFor="consent-password">Password</label>
      <div className="field"><Icon name="key" />
        <input id="consent-password" name="password" type="password" autoComplete="current-password" required aria-describedby="consent-why" /></div>
      <p id="consent-why" className="hint">The password you sign in with, so we know it’s you.</p>
      {alert}
      <button className="submit" aria-disabled={busy}>{busy ? 'Please wait…' : 'Allow'}</button>
      <div className="alternate">
        <button type="button" className="link" disabled={busy} onClick={() => leave(review.refuseUrl)}>Don’t allow</button>
        <button type="button" className="link" disabled={busy} onClick={() => void logout()}>Use another wallet</button>
      </div>
    </form>
  </Access>
}
