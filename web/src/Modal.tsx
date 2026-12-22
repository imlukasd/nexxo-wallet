// nexxo-fp: f4da0762
import { Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { calm, ease } from './motion.ts'

type Props = {
  label: string
  className: string
  // Changes with every screen inside the same dialog.
  stage: string
  open: boolean
  // A request to leave, which the owner can answer with a question.
  dismiss: () => void
  // The browser closed the dialog without asking, for example on a second
  // Escape. Return false to keep it on screen.
  forced: () => boolean
  children: ReactNode
}

export function Modal({ label, className, stage, open, dismiss, forced, children }: Props) {
  const ref = useRef<HTMLDialogElement>(null)
  const outside = useRef(false)
  const place = useRef<{ stage: string; top: number } | null>(null)
  const last = useRef({ label, className, children })
  const [gone, setGone] = useState(!open)
  // Each opening mounts new content. Otherwise a quick reopening would reuse the
  // screen that is still fading out, and its heading would not take focus.
  const [round, setRound] = useState({ open, count: 0 })
  if (round.open !== open) setRound({ open, count: round.count + (open ? 1 : 0) })

  useLayoutEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) dialog.showModal()
    if (!open && dialog.open) dialog.close()
  }, [open])

  // Keep the final screen while it fades out, then drop it.
  useLayoutEffect(() => {
    if (open) last.current = { label, className, children }
  })
  useEffect(() => {
    if (open) {
      setGone(false)
      return
    }
    const timer = setTimeout(() => setGone(true), 180)
    return () => clearTimeout(timer)
  }, [open])

  // A taller or shorter screen moves the centered dialog. Glide to the new place.
  useLayoutEffect(() => {
    const dialog = ref.current
    if (!open || !dialog) {
      place.current = null
      return
    }
    const previous = place.current
    if (previous && previous.stage !== stage) dialog.scrollTop = 0
    const top = dialog.offsetTop
    place.current = { stage, top }
    if (!previous || previous.stage === stage) return
    const offset = previous.top - top
    if (!calm() && Math.abs(offset) > 2 && Math.abs(offset) < 140) {
      dialog.animate([{ translate: `0 ${offset}px` }, { translate: '0 0' }], { duration: 235, easing: ease })
    }
  })

  const shown = open ? { label, className, children } : gone ? { label: '', className: '', children: null } : last.current
  return <dialog ref={ref} className={shown.className} aria-label={shown.label} inert={!open}
    onCancel={event => {
      event.preventDefault()
      dismiss()
    }}
    onClose={() => {
      const dialog = ref.current
      if (open && dialog && !dialog.open && !forced()) dialog.showModal()
    }}
    onPointerDown={event => { outside.current = event.target === event.currentTarget }}
    onClick={event => { if (outside.current && event.target === event.currentTarget) dismiss() }}>
    <Fragment key={round.count}>{shown.children}</Fragment>
  </dialog>
}
