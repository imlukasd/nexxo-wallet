// nexxo-fp: 84bf6817
import { grouped } from './api/contract.ts'

export const ease = 'cubic-bezier(.2,.78,.21,1)'
export const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches

export function enter(element: Element | null | undefined, delay = 0) {
  if (!element || calm()) return
  element.animate([{ opacity: 0, transform: 'translateY(5px)' }, { opacity: 1, transform: 'none' }],
    { duration: 200, delay, easing: 'cubic-bezier(.2,.8,.2,1)', fill: 'backwards' })
}

// Steps slide in from the side they come from: 1 moves forward, -1 back.
export function reveal(element: Element | null | undefined, direction: 1 | -1 = 1) {
  if (!element || calm()) return
  element.animate([{ opacity: 0, transform: `translate3d(${direction * 13}px,0,0)` }, { opacity: 1, transform: 'none' }],
    { duration: 245, easing: ease })
}

// Every changed digit leaves in the direction of the change and the new one follows. The text is the new
// balance from the first frame, so no figure appears that the wallet never had.
export function roll(output: Element, before: string, after: string, quick = false) {
  if (calm()) return
  const way = BigInt(after) > BigInt(before) ? 1 : -1
  const digits = [...output.querySelectorAll<HTMLElement>('.digit')]
  const old = grouped(before).padStart(digits.length)
  digits.forEach((digit, index) => {
    const was = old[old.length - digits.length + index] ?? ''
    const face = digit.firstElementChild
    if (!face || was === face.textContent) return
    digit.dataset.was = was
    const timing: KeyframeAnimationOptions = { duration: quick ? 300 : 560, delay: quick ? index * 14 : 130 + index * 32, easing: ease, fill: 'both' }
    const leaving = digit.animate([{ opacity: 1, transform: 'none' }, { opacity: 0, transform: `translateY(${way * -.5}em)` }],
      { ...timing, duration: quick ? 170 : 300, pseudoElement: '::before' })
    const coming = face.animate([{ opacity: 0, transform: `translateY(${way * .5}em)` }, { opacity: 1, transform: 'none' }], timing)
    coming.onfinish = coming.oncancel = () => {
      delete digit.dataset.was
      leaving.cancel()
      coming.oncancel = null
      coming.cancel()
    }
  })
}
