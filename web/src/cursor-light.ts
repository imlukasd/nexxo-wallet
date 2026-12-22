// nexxo-fp: 9b61cfac
import { useEffect, type RefObject } from 'react'
import { calm } from './motion.ts'

const size = 360
const radius = 154
const pitch = 16
// The lattice dims near these, so text and controls stay readable.
const quiet = '.money,.actions,.label,.tools,.currency,.spark,.artPicker,.brand'

type Box = { left: number; right: number; top: number; bottom: number }

// Paints a small lattice of crosses around the mouse, locked to the photo.
// It draws only while the pointer moves or the light fades.
export function useCursorLight(host: RefObject<HTMLElement | null>, enabled: boolean) {
  useEffect(() => {
    const area = host.current
    const canvas = area?.querySelector('canvas')
    const context = canvas?.getContext('2d')
    if (!enabled || !area || !canvas || !context) return
    const ratio = Math.min(2, devicePixelRatio || 1)
    canvas.width = canvas.height = size * ratio
    context.scale(ratio, ratio)
    let boxes: Box[] = []
    let x = 0, y = 0, targetX = 0, targetY = 0, alpha = 0, frame = 0, previous = 0
    let inside = false

    function render(time: number) {
      frame = 0
      if (!canvas || !context) return
      const elapsed = Math.max(1, Math.min(36, time - previous || 16))
      previous = time
      const follow = 1 - Math.exp(-elapsed / 37)
      x += (targetX - x) * follow
      y += (targetY - y) * follow
      alpha += (Number(inside) - alpha) * (1 - Math.exp(-elapsed / (inside ? 48 : 58)))
      context.clearRect(0, 0, size, size)
      if (!inside && alpha < .012) {
        alpha = 0
        canvas.style.opacity = '0'
        return
      }
      const left = Math.round(x - size / 2)
      const top = Math.round(y - size / 2)
      canvas.style.transform = `translate3d(${left}px,${top}px,0)`
      canvas.style.opacity = String(alpha)
      context.fillStyle = 'white'
      for (let i = Math.ceil(left / pitch) * pitch; i < left + size; i += pitch) {
        for (let j = Math.ceil(top / pitch) * pitch; j < top + size; j += pitch) {
          const distance = Math.hypot(i - x, j - y) / radius
          if (distance >= 1) continue
          const strength = 1 - distance * distance * (3 - 2 * distance)
          const arm = .7 + 3.1 * strength
          let light = 1
          for (const box of boxes) {
            const dx = Math.max(box.left - i, 0, i - box.right)
            const dy = Math.max(box.top - j, 0, j - box.bottom)
            light = Math.min(light, .16 + .84 * Math.min(1, (dx * dx + dy * dy) / 1156))
          }
          context.globalAlpha = Math.sqrt(strength) * .96 * light
          context.fillRect(i - left + .5 - arm, j - top - .02, 2 * arm, 1.04)
          context.fillRect(i - left - .02, j - top + .5 - arm, 1.04, 2 * arm)
        }
      }
      if (Math.abs(x - targetX) + Math.abs(y - targetY) > .12 || Math.abs(alpha - Number(inside)) > .009) queue()
    }
    function queue() {
      if (!frame) frame = requestAnimationFrame(render)
    }
    function measure() {
      if (!area) return
      const origin = area.getBoundingClientRect()
      boxes = [...area.querySelectorAll(quiet)].map(element => {
        const box = element.getBoundingClientRect()
        return {
          left: box.left - origin.left, right: box.right - origin.left,
          top: box.top - origin.top, bottom: box.bottom - origin.top,
        }
      })
    }
    function move(event: PointerEvent) {
      if (!area || calm() || event.pointerType === 'touch') return
      const origin = area.getBoundingClientRect()
      targetX = event.clientX - origin.left
      targetY = event.clientY - origin.top
      if (!inside) {
        x = targetX
        y = targetY
        measure()
      }
      inside = true
      queue()
    }
    function hide() {
      inside = false
      if (alpha) queue()
    }

    const resize = new ResizeObserver(measure)
    resize.observe(area)
    const controller = new AbortController()
    const options = { signal: controller.signal, passive: true }
    area.addEventListener('pointerenter', move, options)
    area.addEventListener('pointermove', move, options)
    area.addEventListener('pointerleave', hide, options)
    area.addEventListener('pointercancel', hide, options)
    window.addEventListener('blur', hide, options)
    window.addEventListener('scroll', hide, options)
    return () => {
      resize.disconnect()
      controller.abort()
      cancelAnimationFrame(frame)
      canvas.style.opacity = '0'
    }
  }, [host, enabled])
}
