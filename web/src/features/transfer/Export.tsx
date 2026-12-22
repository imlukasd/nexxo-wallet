// nexxo-fp: 5af1108d
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal, flushSync } from 'react-dom'
import { vnd, type Movement } from '../../api/contract.ts'
import { covers, type Cover } from '../../appearance.ts'
import { Brand, Fact, IconButton, Title } from '../../components.tsx'
import { Icon } from '../../icons.tsx'
import { reveal } from '../../motion.ts'
import { zonedTime } from '../wallet/ledger.ts'

// This list is complete on purpose. The balance and the intent key never leave the wallet.
function portable(user: string, item: Movement): [string, string][] {
  const other = item.counterparty ?? 'Demo opening credit'
  const out = item.direction === 'out'
  return [['From', out ? user : other], ['To', out ? other : user],
    ['Date', zonedTime(item.recordedAt)], ['Transfer ID', item.id]]
}

export function usePrint(user: string) {
  const [item, setItem] = useState<Movement | null>(null)
  useEffect(() => {
    const clear = () => setItem(null)
    window.addEventListener('afterprint', clear)
    return () => window.removeEventListener('afterprint', clear)
  }, [])
  return {
    print(next: Movement) {
      flushSync(() => setItem(next))
      window.print()
    },
    page: item && createPortal(<section className="printOnly"><Brand />
      <h2>Demo transfer receipt</h2><h1>{vnd(item.amount)}</h1>
      <dl>{portable(user, item).map(([name, value]) => <Fact key={name} name={name}>{value}</Fact>)}</dl>
      <p>Demo VND · no cash value</p>
    </section>, document.body),
  }
}

async function draw(cover: Cover, amount: string, rows: [string, string][]) {
  const canvas = document.createElement('canvas')
  const pen = canvas.getContext('2d')
  if (!pen) throw new Error('Canvas unavailable')
  const photo = new Image()
  photo.src = covers[cover].url
  await Promise.all([photo.decode(), document.fonts.ready])
  const width = 640
  const height = 443 + rows.length * 61
  canvas.width = width * 2
  canvas.height = height * 2
  pen.scale(2, 2)
  const text = (value: string, x: number, y: number, size: number, ink: string, align: CanvasTextAlign = 'left') => {
    pen.font = size + 'px Inter, sans-serif'
    pen.fillStyle = ink
    pen.textAlign = align
    pen.fillText(value, x, y)
  }
  pen.fillStyle = 'white'
  pen.fillRect(0, 0, width, height)
  const tall = photo.height * width / photo.width
  pen.drawImage(photo, 0, (146 - tall) / 2, width, tall)
  pen.fillStyle = '#0b292645'
  pen.fillRect(0, 0, width, 146)
  pen.fillStyle = 'white'
  pen.fillRect(0, 146, width, height - 146)
  text('Nexxo', 38, 58, 32, 'white')
  text('DEMO RECEIPT', 600, 54, 16, 'white', 'right')
  text('Transfer recorded', 320, 210, 22, '#126446', 'center')
  text(amount, 320, 286, 52, '#151b1a', 'center')
  pen.strokeStyle = '#d8e0dd'
  rows.forEach(([name, value], index) => {
    const y = 336 + index * 61
    pen.beginPath()
    pen.moveTo(38, y)
    pen.lineTo(602, y)
    pen.stroke()
    text(name, 38, y + 38, 19, '#626a67')
    text(value, 602, y + 38, 20, '#151b1a', 'right')
  })
  text('Demo VND · no cash value', 320, height - 42, 19, '#5c625f', 'center')
  return canvas
}

// Scale the finished image once at high quality. Letting CSS shrink the canvas
// would leave the small text jagged.
function preview(source: HTMLCanvasElement, target: HTMLCanvasElement) {
  const frame = target.parentElement?.getBoundingClientRect()
  const scale = frame ? Math.min((frame.width - 24) / source.width, (frame.height - 24) / source.height) : .3
  const density = Math.min(3, devicePixelRatio || 1)
  target.width = Math.round(source.width * scale * density)
  target.height = Math.round(source.height * scale * density)
  target.style.width = target.width / density + 'px'
  target.style.height = target.height / density + 'px'
  const pen = target.getContext('2d')
  if (!pen) return
  pen.imageSmoothingQuality = 'high'
  pen.drawImage(source, 0, 0, target.width, target.height)
}

export function Export({ user, item, cover, back, close, print }: {
  user: string; item: Movement; cover: Cover; back: () => void; close: () => void; print: () => void
}) {
  const panel = useRef<HTMLDivElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const [file, setFile] = useState('')
  const [failed, setFailed] = useState(false)
  useLayoutEffect(() => {
    if (panel.current?.closest('dialog')?.open) reveal(panel.current)
  }, [])

  // The preview is the canvas itself, because the content policy admits no blob images.
  useEffect(() => {
    const target = canvas.current
    if (!target) return
    let url = ''
    let live = true
    draw(cover, vnd(item.amount), portable(user, item)).then(image => {
      if (!live) return
      preview(image, target)
      image.toBlob(blob => {
        if (!live) return
        if (!blob) return setFailed(true)
        url = URL.createObjectURL(blob)
        setFile(url)
      }, 'image/png')
    }, () => { if (live) setFailed(true) })
    return () => {
      live = false
      if (url) URL.revokeObjectURL(url)
    }
  }, [user, item, cover])

  return <div className="panel" ref={panel}>
    <header className="row">
      <IconButton icon="prev" label="Back" onClick={back} /><Title dialog className="fill">Save receipt</Title>
      <IconButton icon="close" label="Close" onClick={close} />
    </header>
    <div className="proof">
      <canvas ref={canvas} role="img" aria-label={'Receipt for transfer ' + item.id} hidden={!file} />
      {!file && <span role="status">{failed ? 'Could not prepare the image. Try PDF.' : 'Preparing receipt…'}</span>}
    </div>
    <div className="split privacy"><small>Balance excluded</small></div>
    <div className="row">
      {file ? <a className="submit" href={file} download={`Nexxo-Demo-${item.id}.png`}><Icon name="download" />Download PNG</a> :
        <button type="button" className="submit" disabled><Icon name="download" />Download PNG</button>}
      <button type="button" className="finish" onClick={print}><Icon name="printer" size={18} />PDF</button>
    </div>
  </div>
}
