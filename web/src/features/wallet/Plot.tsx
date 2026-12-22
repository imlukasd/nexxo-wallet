// nexxo-fp: 0076758e
import type { ReactNode } from 'react'

// Rounded joins that never invent a peak between two money movements.
function trace(points: readonly number[], x: (index: number) => number) {
  return points.reduce((path, y, index) => {
    const before = points[index - 1]
    if (before === undefined) return `M${x(index)} ${y}`
    const offset = (x(index) - x(index - 1)) * .26
    return `${path}C${x(index - 1) + offset} ${before} ${x(index) - offset} ${y} ${x(index)} ${y}`
  }, '')
}

export function Plot({ points, index, large = false, children, onPick }: {
  points: readonly number[]
  index: number
  large?: boolean
  children?: ReactNode
  onPick?: (index: number | null) => void
}) {
  // One entry has no slope, so draw it as a level line that ends at the marker.
  const only = points[0]
  const drawn = points.length === 1 && only !== undefined ? [only, only] : points
  const x = (at: number) => at * 1000 / (drawn.length - 1)
  const path = trace(drawn, x)
  return <div className={large ? 'plot scrub' : 'plot'}
    onPointerMove={onPick && (event => {
      if (event.pointerType !== 'mouse') return
      const box = event.currentTarget.getBoundingClientRect()
      const part = Math.max(0, Math.min(1, (event.clientX - box.left) / box.width))
      onPick(Math.round(part * (points.length - 1)))
    })}
    onPointerLeave={onPick && (() => onPick(null))}>
    <svg viewBox="0 0 1000 200" aria-hidden="true" preserveAspectRatio="none">
      <defs><linearGradient id="wash" x1="0" y1="0" x2="0" y2="1">
        <stop stopColor="white" stopOpacity=".32" /><stop offset="1" stopColor="white" stopOpacity="0" />
      </linearGradient></defs>
      <path d={path + ' L1000 200 H0Z'} fill="url(#wash)" />
      <path d={path} stroke="white" strokeWidth={large ? 2 : 1.65} strokeLinecap="round" fill="none"
        vectorEffect="non-scaling-stroke" />
    </svg>
    <i className="cross" style={{
      left: points.length > 1 ? x(index) / 10 + '%' : '100%', '--height': (points[index] ?? 100) / 2 + '%',
    }} />
    {children}
  </div>
}
