// nexxo-fp: 278c91af
import { useEffect, useLayoutEffect, useRef } from 'react'
import { strike, type Fate } from './coin.ts'
import { ease } from './motion.ts'

// Above the dialog, so the coin can cross from the balance to the receipt while the screens below it change.
// It never delays an answer or takes a click.
export function Coin({ fate }: { fate: Fate | null }) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const coin = useRef<ReturnType<typeof strike> | null>(null)
  useLayoutEffect(() => {
    if (!canvas.current) return
    coin.current ??= strike(canvas.current)
    coin.current.go(fate, () => {
      document.querySelector('dialog[open] .medal')?.animate(
        [{ transform: 'scale(1.09)' }, { transform: 'scale(.97)', offset: .45 }, { transform: 'none' }], { duration: 340, easing: ease })
    })
  }, [fate])
  useEffect(() => {
    const fit = () => coin.current?.fit()
    window.addEventListener('resize', fit)
    return () => {
      window.removeEventListener('resize', fit)
      coin.current?.stop()
    }
  }, [])
  return <canvas ref={canvas} className="coin" popover="manual" aria-hidden="true" />
}
