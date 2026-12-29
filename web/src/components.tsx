// nexxo-fp: 1692176c
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import { grouped } from './api/contract.ts'
import { covers, type Cover } from './appearance.ts'
import { Icon, type IconName } from './icons.tsx'
import { calm } from './motion.ts'

declare module 'react' {
  interface CSSProperties {
    [property: `--${string}`]: string | number | undefined
  }
}

export function Brand() {
  return <span className="brand">
    <svg aria-hidden="true" className="mark" width="36" height="36" viewBox="0 0 40 40">
      <rect width="40" height="40" rx="11" />
      <path d="M7 31V15q0-6 6-6h2v14q0 8-8 8ZM14 9h4q4 0 6 5l3 17h-5q-4 0-5-5zM25 31V17q0-8 8-8v16q0 6-6 6Z" />
    </svg>Nexxo
  </span>
}

export function Disclosure() {
  return <p className="demoLine">Demo VND · no cash value</p>
}

// The heading names the page for the tab title and receives focus when it appears.
export function Title({ children, dialog = false, focus = true, className }: {
  children: string; dialog?: boolean; focus?: boolean; className?: string
}) {
  const ref = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    document.title = children + ' · Nexxo Wallet'
    if (focus) ref.current?.focus({ preventScroll: true })
  }, [children, focus])
  const Heading = dialog ? 'h2' : 'h1'
  return <Heading ref={ref} tabIndex={-1} className={className}>{children}</Heading>
}

export function IconButton({ icon, label, onClick, size, disabled, pressed, busy }: {
  icon: IconName; label: string; onClick: () => void
  size?: number; disabled?: boolean; pressed?: boolean; busy?: boolean
}) {
  return <button type="button" className={'icon' + (busy ? ' busy' : '')} aria-label={label} title={label}
    disabled={disabled} aria-pressed={pressed} aria-disabled={busy} onClick={() => { if (!busy) onClick() }}>
    <Icon name={icon} size={size} />
  </button>
}

// Users have no photo or display name, so the handle provides the initial and tone.
export function Avatar({ handle, direction }: { handle: string | null; direction?: 'in' | 'out' | 'seed' }) {
  const tone = Array.from(handle ?? '').reduce((sum, char) => (sum * 7 + char.charCodeAt(0)) % 1009, 0) % 6
  return <span aria-hidden="true" className={'avatar tone-' + tone}>
    {handle ? handle.replace(/^_+/, '').charAt(0).toUpperCase() || '_' : <Icon name="wallet" size={18} />}
    {direction && <span className={direction === 'out' ? 'pin' : 'pin in'}>
      <Icon name={direction === 'out' ? 'up' : 'down'} size={11} />
    </span>}
  </span>
}

export function Money({ digits, masked = false }: { digits: string; masked?: boolean }) {
  if (masked) return <><span aria-hidden="true" className="dots">••••••</span><span className="sr">Hidden</span></>
  const text = grouped(digits)
  // Counted from the right, so a longer balance keeps its last digits in place.
  return <>{[...text].map((char, at) => <span key={at - text.length} className="digit"><span>{char}</span></span>)}
    <span className="unit"> VND</span></>
}

// A card leans towards the mouse, which shows it as an object of its own.
export function useTilt(card: RefObject<HTMLElement | null>) {
  useEffect(() => {
    const element = card.current
    if (!element || calm()) return
    const controller = new AbortController()
    const options = { signal: controller.signal, passive: true }
    const lean = (across: number, down: number) => {
      element.style.setProperty('--across', across.toFixed(3))
      element.style.setProperty('--down', down.toFixed(3))
    }
    element.addEventListener('pointermove', event => {
      if (event.pointerType !== 'mouse') return
      const box = element.getBoundingClientRect()
      lean((event.clientX - box.left) / box.width - .5, (event.clientY - box.top) / box.height - .5)
    }, options)
    element.addEventListener('pointerleave', () => lean(0, 0), options)
    return () => controller.abort()
  }, [card])
}

// Long balances shrink to stay on one line.
export const fit = (digits: string) => ({ '--fit': Math.min(1, 10.5 / grouped(digits).length) })

// Decode a new cover before it fades in over the old one.
export function CoverArt({ cover }: { cover: Cover }) {
  const [layers, setLayers] = useState([cover])
  const current = layers.at(-1)
  useLayoutEffect(() => {
    if (current === cover) return
    let live = true
    const show = () => { if (live) setLayers(old => [...old.filter(key => key !== cover), cover]) }
    const image = new Image()
    image.src = covers[cover].url
    image.decode().then(show, show)
    return () => { live = false }
  }, [cover, current])
  return <>{layers.map((key, index) =>
    <img key={key} className={index ? 'art incoming' : 'art'} alt="" src={covers[key].url}
      onAnimationEnd={index ? () => setLayers([key]) : undefined} />)}</>
}

export function Fact({ name, children }: { name: string; children: ReactNode }) {
  return <div className="split item"><dt>{name}</dt><dd>{children}</dd></div>
}

export function CopyID({ id, of = 'transfer', copied }: { id: string; of?: string; copied: (message: string) => void }) {
  const [done, setDone] = useState(false)
  const text = useRef<HTMLElement>(null)
  useEffect(() => {
    if (!done) return
    const timer = setTimeout(() => setDone(false), 1800)
    return () => clearTimeout(timer)
  }, [done])
  async function copy() {
    try {
      await navigator.clipboard.writeText(id)
      setDone(true)
      copied(`${of[0]?.toUpperCase()}${of.slice(1)} ID copied`)
    } catch {
      if (text.current) getSelection()?.selectAllChildren(text.current)
      copied('ID selected. Use Copy on your device.')
    }
  }
  return <button type="button" className="ref" aria-label={`Copy ${of} ID ${id}`} onClick={() => void copy()}>
    <code ref={text}>{id}</code><Icon name={done ? 'check' : 'copy'} size={16} />
  </button>
}
