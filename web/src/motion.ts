// nexxo-fp: 84bf6817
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
