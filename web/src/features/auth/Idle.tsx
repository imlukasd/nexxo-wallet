// nexxo-fp: c0e4d92d
import { useLayoutEffect, useRef, useState } from 'react'

// Above every other dialog, because a half-written transfer may be open.
export function Idle({ stay, leave }: { stay: () => Promise<void>; leave: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState(false)
  useLayoutEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  async function answer() {
    if (busy) return
    setBusy(true)
    await stay()
    // Still open: the 12-hour limit is near or the server did not answer.
    setBusy(false)
    setFailed(true)
  }
  return <dialog ref={ref} role="alertdialog" aria-labelledby="idle-title" aria-describedby="idle-text" onCancel={event => {
    event.preventDefault()
    void answer()
  }}>
    <div className="panel">
      <h2 id="idle-title">Still there?</h2>
      <p id="idle-text">To protect your wallet, you will be signed out in about a minute.</p>
      <p role="alert" className="hint error">{failed && 'This session could not be extended. You may have to sign in again.'}</p>
      <button type="button" className="submit" aria-disabled={busy} autoFocus onClick={() => void answer()}>Stay signed in</button>
      <button type="button" className="naked" onClick={leave}>Sign out</button>
    </div>
  </dialog>
}
