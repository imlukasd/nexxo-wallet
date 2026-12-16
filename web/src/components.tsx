// nexxo-fp: 1692176c
import { useEffect, useRef, useState } from 'react'

export function Brand() {
  return <span className="brand">
    <svg aria-hidden="true" width="30" height="30" viewBox="0 0 32 32" fill="currentColor">
      <path d="M2 27V5h6l15 16V5h7v22h-6L9 11v16z" />
      <path d="M11 27V16l10 11zm10-22v11L11 5z" opacity=".52"/>
    </svg>Nexxo
  </span>
}

export function Arrow({ back = false }: { back?: boolean }) {
  return <svg aria-hidden="true" className={back ? 'back' : ''} width="20" height="20" viewBox="0 0 20 20" fill="none">
    <path d="M2.5 10h15M11 3.5l6.5 6.5-6.5 6.5" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" />
  </svg>
}

export function Disclosure() {
  return <p className="disclosure">Demo VND · no cash value</p>
}

export function Title({ children }: { children: string }) {
  const ref = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    document.title = children + ' · Nexxo Wallet'
    ref.current?.focus()
  }, [children])
  return <h1 ref={ref} tabIndex={-1}>{children}</h1>
}

export function Reference({ id }: { id: string }) {
  const [status, setStatus] = useState('')
  async function copy() {
    try {
      await navigator.clipboard.writeText(id)
      setStatus('Copied')
    } catch {
      setStatus('Select the ID to copy it manually.')
    }
  }
  return <div className="reference">
    <div><span>Transaction ID</span><code>{id}</code></div>
    <button type="button" className="text" onClick={copy}>Copy ID</button>
    <small role="status">{status}</small>
  </div>
}
