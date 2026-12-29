// nexxo-fp: 0ad4e3de
import { useEffect, useRef, useState, type RefObject } from 'react'
import { posters } from './appearance.ts'
import { start, type Engine } from './dots/engine.ts'
import { looks, type Scene } from './dots/scenes.ts'

// A film that is drawn as squares of sixteen colours. Without WebGL one picture of it stands still.
export function Dots({ scene, host, paused = false, burst = false, endless = false, ring }: {
  scene: Scene
  host: RefObject<HTMLElement | null>
  paused?: boolean
  // A wave that leaves the seal of a receipt once.
  burst?: boolean
  endless?: boolean
  // A new value sends a wave from the balance.
  ring?: number
}) {
  const frame = useRef<HTMLDivElement>(null)
  const engine = useRef<Engine | null>(null)
  const resting = useRef(paused)
  const [plain, setPlain] = useState(false)
  const [shown, setShown] = useState<Scene | null>(null)

  useEffect(() => {
    if (plain || !frame.current || !host.current) return
    const [inner, outer] = [frame.current, host.current]
    let running: Engine | null = null
    let live = true
    const fail = () => { if (live) setPlain(true) }
    const begin = () => {
      if (!live) return
      running = start(inner, outer, scene, { burst, endless, paused: resting.current }, () => setShown(scene), fail)
      engine.current = running
      if (!running) fail()
    }
    // The balance goes first. A receipt already has its content.
    if (burst || !('requestIdleCallback' in window)) begin()
    else requestIdleCallback(begin, { timeout: 600 })
    return () => {
      live = false
      engine.current = null
      running?.stop()
    }
  }, [scene, host, burst, endless, plain])
  useEffect(() => {
    resting.current = paused
    engine.current?.pause(paused)
  }, [paused])
  useEffect(() => { if (ring) engine.current?.ring() }, [ring])

  return <div ref={frame} aria-hidden="true" data-scene={scene} style={{ background: looks[scene].ground }}
    className={'dots' + (burst ? ' burst' : '') + (shown === scene ? ' drawn' : '')}>
    {plain && <img className="art" alt="" src={posters[scene]} />}
  </div>
}
