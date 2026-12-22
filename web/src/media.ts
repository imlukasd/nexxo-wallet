// nexxo-fp: 353ff0d0
import { useSyncExternalStore } from 'react'

// Below this width the sidebar becomes a drawer, as in wallet.css.
const query = '(max-width: 930px)'

export function useMobile() {
  return useSyncExternalStore(notify => {
    const list = matchMedia(query)
    list.addEventListener('change', notify)
    return () => list.removeEventListener('change', notify)
  }, () => matchMedia(query).matches)
}
