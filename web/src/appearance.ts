// nexxo-fp: 30ff7d30
import { useLayoutEffect, useState } from 'react'
import { fields } from './api/contract.ts'
import bloom from './assets/covers/bloom.webp'
import silk from './assets/covers/silk.webp'
import tide from './assets/covers/tide.webp'

export const covers = {
  silk: { name: 'Daybreak', url: silk },
  tide: { name: 'Blue hour', url: tide },
  bloom: { name: 'In bloom', url: bloom },
}
export type Cover = keyof typeof covers
export const coverKeys: readonly Cover[] = ['silk', 'tide', 'bloom']
type Look = { dark: boolean; cover: Cover }

// Presentation only. Nothing about the account or its money is stored here.
const slot = 'nexxo:appearance'

function load(): Look {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(slot) ?? 'null')
    if (fields(saved, 'dark cover')) {
      const cover = coverKeys.find(key => key === saved.cover)
      if (cover && typeof saved.dark === 'boolean') return { dark: saved.dark, cover }
    }
  } catch {
    // Unreadable storage or an old value falls back to the default look.
  }
  return { dark: false, cover: 'silk' }
}

export function useAppearance() {
  const [look, setLook] = useState(load)
  useLayoutEffect(() => {
    const root = document.documentElement
    root.classList.toggle('dark', look.dark)
    root.dataset.cover = look.cover
  }, [look])

  function change(patch: Partial<Look>) {
    const next = { ...look, ...patch }
    setLook(next)
    try {
      localStorage.setItem(slot, JSON.stringify(next))
    } catch {
      // The choice lasts until the page closes.
    }
  }
  return { ...look, change }
}
export type Appearance = ReturnType<typeof useAppearance>
