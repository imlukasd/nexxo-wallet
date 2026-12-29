// nexxo-fp: fcf0dbf8
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { agentList } from '../../api/contract.ts'
import { readJSON, request } from '../../api/http.ts'
import film from '../../assets/video/assistant.mp4'
import teaser from '../../assets/video/assistant-teaser.mp4'
import poster from '../../assets/video/assistant.webp'
import { IconButton } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { calm } from '../../motion.ts'

export type IntroStage = 'waiting' | 'offer' | 'film' | 'done'
const delay = 15_000
// Says only that this browser has seen the offer, nothing about the account.
const slot = 'nexxo:intro'

export function firstStage(): IntroStage {
  try {
    return localStorage.getItem(slot) === null ? 'waiting' : 'done'
  } catch {
    // Without storage it would come back after every reload.
    return 'done'
  }
}

// Offers the film about AI assistants 15 seconds after the wallet opened, whatever
// is on screen. It is a dialog of its own, so the one below keeps its state and focus.
export function Intro({ actor, ready, stage, later, change, connect }: {
  actor: string
  // False while the session is checked or about to end. That question comes first.
  ready: boolean
  stage: IntroStage
  // A payment is open below, so connecting waits until it is closed.
  later: boolean
  change: (stage: IntroStage) => void
  connect: () => void
}) {
  const [due, setDue] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setDue(true), delay)
    return () => clearTimeout(timer)
  }, [])

  const waiting = due && ready && stage === 'waiting'
  useEffect(() => {
    if (!waiting) return
    let current = true
    async function offer() {
      let available = false
      try {
        const response = await fetch(request(location.origin, 'agent-tokens', { actor }))
        const body = response.status === 200 ? await readJSON(response) : null
        available = agentList(body) && body.endpoint !== null
      } catch {
        // Nothing to offer now. The next visit asks again.
      }
      if (current) change(available ? 'offer' : 'done')
    }
    void offer()
    return () => { current = false }
  }, [waiting, actor, change])

  function leave(then?: () => void) {
    try {
      localStorage.setItem(slot, 'seen')
    } catch {
      // It stays closed until the page is loaded again.
    }
    change('done')
    then?.()
  }
  if (stage !== 'offer' && stage !== 'film') return null
  return <Stage film={stage === 'film'} later={later} watch={() => change('film')} close={() => leave()} connect={() => leave(connect)} />
}

function Stage({ film: playing, later, watch, close, connect }: {
  film: boolean; later: boolean; watch: () => void; close: () => void; connect: () => void
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const [failed, setFailed] = useState(false)
  useLayoutEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  // The heading, not a button: somebody may be typing, and Enter must not choose for them.
  useLayoutEffect(() => { heading.current?.focus({ preventScroll: true }) }, [playing])

  return <dialog ref={ref} className={playing ? 'intro film' : 'intro'} aria-labelledby="intro-title" onCancel={event => {
    event.preventDefault()
    close()
  }} onClose={event => { if (!event.currentTarget.open) close() }}>
    {playing ? <video key="film" src={film} poster={poster} controls autoPlay playsInline aria-label="Nexxo Wallet in Claude, 75 seconds"
      onError={() => setFailed(true)} /> :
      <button key="teaser" type="button" className="teaser" aria-label="Play the video" onClick={watch}>
        {calm() ? <img src={poster} alt="" /> : <video src={teaser} poster={poster} autoPlay muted loop playsInline aria-hidden="true" />}
        <span className="playBadge"><Icon name="play" size={26} /></span>
        <span className="length">1:15</span>
      </button>}
    <IconButton icon="close" label="Close" onClick={close} />
    <div className="panel">
      <h2 id="intro-title" ref={heading} tabIndex={-1}>{playing ? 'Try it with your own wallet' : 'Now you can just ask your wallet'}</h2>
      {playing ? <p>{failed ? 'The video could not be played. ' : ''}Connect Claude once, then ask in the chat.
        {later && ' We will open the steps when you are done with this payment.'}</p> :
        <p>“How much did I spend this month?” Claude answers from your wallet, and can prepare a transfer. Only you can send it, with your PIN.</p>}
      {playing ? <button type="button" className="submit" onClick={connect}>Connect Claude</button> :
        <button type="button" className="submit" onClick={watch}><Icon name="play" size={17} />See how it works</button>}
      <button type="button" className="naked" onClick={close}>{playing ? 'Close' : 'Not now'}</button>
    </div>
  </dialog>
}
