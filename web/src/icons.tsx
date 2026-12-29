// nexxo-fp: 34c5b40a
const paths = {
  menu: 'M3 5h18v14H3zM10 5v14',
  home: 'M3 10l9-7 9 7v9q0 2-2 2h-5v-7h-4v7H5q-2 0-2-2z',
  activity: 'M5 3h14v18l-3-2-4 2-4-2-3 2ZM9 8h6M9 12h5',
  replay: 'M3 9a9 9 0 1 1 1 8M3 4v5h5M10 8.5l5.5 3.5-5.5 3.5Z',
  people: 'M15 20v-2a5 5 0 0 0-5-5H7a5 5 0 0 0-5 5v2M12 7a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0M16 4a3.5 3.5 0 0 1 0 6.5M18 14q4 1 4 6',
  sun: 'M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1',
  moon: 'M21 14A9 9 0 0 1 10 3a9 9 0 1 0 11 11Z',
  more: 'M5 12h.3m6.6 0h.3m6.6 0h.3',
  search: 'M17.5 10.5a7 7 0 1 1-14 0 7 7 0 1 1 14 0ZM16 16l5 5',
  copy: 'M9 9h11v12H9zM5 16H3V3h12v2',
  eye: 'M2 12q10-16 20 0-10 16-20 0ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
  hide: 'M3 3l18 18M10 4.5Q17 3 22 12l-3 4M15 19Q7 21 2 12l3-4',
  send: 'M3 10 21 3l-7 18-3-8-8-3Zm8 3L21 3',
  down: 'M18 6 6 18m0-10v10h10',
  up: 'M6 18 18 6M8 6h10v10',
  next: 'm9 6 6 6-6 6',
  prev: 'm15 6-6 6 6 6',
  close: 'M6 6l12 12M6 18 18 6',
  check: 'm5 12 5 5L20 6',
  play: 'M6 4v16l13-8Z',
  stop: 'M9 5v14m6-14v14',
  wallet: 'M20 8V6H5a2 2 0 0 1 0-4h12v4M3 4v14q0 2 2 2h15v-4M21 10h-5a2 2 0 1 0 0 4h5z',
  picture: 'M3 6q0-3 3-3h12q3 0 3 3v12q0 3-3 3H6q-3 0-3-3ZM3 16l6-5 5 5 3-3 4 3M17 8a1.4 1.4 0 1 1-2.8 0 1.4 1.4 0 1 1 2.8 0',
  clock: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18ZM12 7v5l3 2',
  edit: 'M15 5l4 4M4 20l4.5-1L20 7.5a2 2 0 0 0 0-3l-.5-.5a2 2 0 0 0-3 0L5 15.5Z',
  warning: 'M12 8v5m0 3v.1M10 4 2 18q-.5 2 2 2h16q2.5 0 2-2L14 4q-2-3-4 0Z',
  download: 'M12 3v12m-5-5 5 5 5-5M4 15v4q0 2 2 2h12q2 0 2-2v-4',
  printer: 'M6 8V3h12v5M6 17H3V8h18v9h-3M6 14h12v7H6zm11-3h1',
  key: 'M14 8a5.5 5.5 0 1 0-3 5L14 16h3v3h3v-3l-6-6ZM7 7h.01',
  lock: 'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3',
  keypad: 'M6 6h.01M12 6h.01M18 6h.01M6 12h.01M12 12h.01M18 12h.01M12 18h.01',
  assistant: 'M11 4l1.8 5.2L18 11l-5.2 1.8L11 18l-1.8-5.2L4 11l5.2-1.8ZM19 16v5M16.5 18.5h5',
  leave: 'M14 4h5v16h-5M10 8l-4 4 4 4M6 12h9',
  devices: 'M3 5h13v9H3zM7 18h5M18 9h3v11h-5v-3',
  refresh: 'M20 9.5A8.5 8.5 0 1 0 20.4 14M20.5 4v5.5H15',
}
export type IconName = keyof typeof paths

export function Icon({ name, size = 19 }: { name: IconName; size?: number }) {
  return <svg className={'i-' + name} width={size} height={size} viewBox="0 0 24 24" aria-hidden="true" fill="none"
    stroke="currentColor" strokeWidth={name === 'more' || name === 'keypad' ? 3 : name === 'up' || name === 'down' ? 2.5 : 1.75}
    strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>
}
