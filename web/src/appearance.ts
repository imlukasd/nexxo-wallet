// nexxo-fp: 30ff7d30
import { useLayoutEffect, useState } from 'react'
import { fields } from './api/contract.ts'
import bloom from './assets/covers/bloom.webp'
import butterfly from './assets/covers/butterfly.webp'
import pegasus from './assets/covers/pegasus.webp'
import type { Scene } from './dots/scenes.ts'

// One still picture of every scene, made by art/bake.mjs from the same films.
export const posters: Record<Scene, string> = { bloom, butterfly, pegasus }
export const covers = {
  bloom: { name: 'Bloom' },
  butterfly: { name: 'Butterfly' },
  pegasus: { name: 'Pegasus' },
}
export type Cover = keyof typeof covers
export const coverKeys: readonly Cover[] = ['bloom', 'butterfly', 'pegasus']
type Look = { dark: boolean; cover: Cover }

// Presentation only. Nothing about the account or its money is stored here.
const slot = 'nexxo:appearance'

function load(): Look {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(slot) ?? 'null')
    if (fields(saved, 'dark cover')) {
      // A cover that no longer exists must not take the theme with it.
      if (typeof saved.dark === 'boolean') return { dark: saved.dark, cover: coverKeys.find(key => key === saved.cover) ?? 'bloom' }
    }
  } catch {
    // Unreadable storage or an old value falls back to the default look.
  }
  return { dark: false, cover: 'bloom' }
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
