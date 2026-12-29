// nexxo-fp: f9fe1df7
import { memo } from 'react'
import { outline, seal, size } from './seal.ts'

// The transfer ID stands next to every seal as text, so a screen reader misses nothing.
export const Seal = memo(function Seal({ id }: { id: string }) {
  const { cells, tone } = seal(id)
  return <svg className={'seal ink-' + tone} viewBox={`${-size / 2} ${-size / 2} ${size} ${size}`} aria-hidden="true" data-seal={id}>
    <path d={outline(cells, false)} fill="currentColor" />
    <path d={outline(cells, true)} className="accent" />
  </svg>
})
