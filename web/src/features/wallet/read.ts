// nexxo-fp: 302d1d00
import { useCallback, useEffect, useRef, useState } from 'react'
import { activityPage, balances, type Movement } from '../../api/contract.ts'

// Reads one path for the signed-in user and throws on every other answer.
export type Read = (path: string) => Promise<unknown>

// The figures between the given moments. They are kept only for the same question and the same state of the wallet.
export function useBalances(read: Read, edges: readonly number[] | null, version: string) {
  const path = edges && 'balances?edges=' + edges.join(',')
  const [answer, setAnswer] = useState<{ path: string; data: ReturnType<typeof balances> | null } | null>(null)
  const [turn, setTurn] = useState(0)
  useEffect(() => {
    if (!path) return
    let live = true
    const wanted = path.slice(path.indexOf('=') + 1).split(',').map(Number)
    read(path).then(value => balances(value, wanted)).then(
      data => { if (live) setAnswer({ path, data }) }, () => { if (live) setAnswer({ path, data: null }) })
    return () => { live = false }
  }, [read, path, version, turn])
  const current = answer?.path === path ? answer : null
  return { data: current?.data ?? null, failed: current !== null && current.data === null, again: useCallback(() => setTurn(old => old + 1), []) }
}

type List = { query: string; items: readonly Movement[]; next: string | null; failed: boolean }

// Entries that the server selected. `wait` lets somebody who moves quickly pass by without a question for every step.
export function useActivity(read: Read, query: string | null, version: string, wait = 0) {
  const [list, setList] = useState<List | null>(null)
  const [busy, setBusy] = useState(false)
  const [turn, setTurn] = useState(0)
  const asked = useRef(0)
  useEffect(() => {
    const number = ++asked.current
    if (query === null) return
    const current = () => asked.current === number
    const timer = setTimeout(() => {
      setBusy(true)
      read('activity' + (query && '?' + query)).then(activityPage).then(
        page => { if (current()) setList({ query, ...page, failed: false }) },
        () => { if (current()) setList({ query, items: [], next: null, failed: true }) },
      ).finally(() => { if (current()) setBusy(false) })
    }, wait)
    return () => clearTimeout(timer)
  }, [read, query, version, wait, turn])
  const shown = list?.query === query ? list : null

  async function more() {
    if (!shown?.next || busy) return
    const number = ++asked.current
    const current = () => asked.current === number
    setBusy(true)
    try {
      const page = activityPage(await read('activity?' + (shown.query && shown.query + '&') + 'before=' + shown.next))
      const known = new Set(shown.items.map(item => item.id))
      if (page.items.some(item => known.has(item.id))) throw new Error('Overlapping activity')
      if (current()) setList({ ...shown, items: [...shown.items, ...page.items], next: page.next, failed: false })
    } catch {
      if (current()) setList({ ...shown, failed: true })
    } finally {
      if (current()) setBusy(false)
    }
  }
  return { items: shown?.items ?? null, next: shown?.next ?? null, failed: shown?.failed ?? false, busy: busy || (query !== null && !shown),
    more, again: useCallback(() => setTurn(old => old + 1), []) }
}
