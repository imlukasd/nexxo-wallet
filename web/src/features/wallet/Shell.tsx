// nexxo-fp: 169ea233
import type { RefObject } from 'react'
import type { Appearance } from '../../appearance.ts'
import { Avatar, Brand, IconButton } from '../../components.tsx'
import { Icon, type IconName } from '../../icons.tsx'

export type Page = 'overview' | 'activity' | 'replay' | 'people'
export const pageNames: Record<Page, string> = {
  overview: 'Overview', activity: 'Activity', replay: 'Balance replay', people: 'People',
}
const pages: readonly { page: Page; icon: IconName }[] = [
  { page: 'overview', icon: 'home' }, { page: 'activity', icon: 'activity' },
  { page: 'replay', icon: 'replay' }, { page: 'people', icon: 'people' },
]

type SidebarProps = {
  handle: string
  page: Page
  recent: readonly string[]
  look: Appearance
  inert: boolean
  rail: RefObject<HTMLElement | null>
  go: (page: Page) => void
  toggle: () => void
  search: () => void
  thread: (handle: string) => void
  account: () => void
}

export function Sidebar({ handle, page, recent, look, inert, rail, go, toggle, search, thread, account }: SidebarProps) {
  return <aside ref={rail} inert={inert} aria-label="Wallet menu">
    <div className="rail">
      <div className="split">
        <Brand />
        <IconButton icon="menu" label="Collapse sidebar" onClick={toggle} />
      </div>
      <button type="button" className="search left" aria-keyshortcuts="/" onClick={search}>
        <Icon name="search" size={17} />Search<kbd aria-hidden="true">/</kbd>
      </button>
      <nav aria-label="Wallet">
        {pages.map(item => <button type="button" key={item.page} aria-current={item.page === page ? 'page' : undefined}
          className={item.page === page ? 'navbtn active' : 'navbtn'} onClick={() => go(item.page)}>
          <Icon name={item.icon} />{pageNames[item.page]}
        </button>)}
      </nav>
      {recent.length > 0 && <>
        <div className="recent">Recent contacts</div>
        <div>{recent.map(name => <button type="button" key={name} className="navbtn person" onClick={() => thread(name)}>
          <Avatar handle={name} /><span className="ell">{name}</span>
        </button>)}</div>
      </>}
      <div className="spacer" />
      <ThemeSwitch look={look} />
      <button type="button" className="row profile left" onClick={account}>
        <Avatar handle={handle} /><span className="fill"><span className="ell">{handle}</span><small>Demo account</small></span><Icon name="more" />
      </button>
    </div>
  </aside>
}

export function ThemeSwitch({ look }: { look: Appearance }) {
  return <div className="segment theme" role="group" aria-label="Theme" style={{ '--at': look.dark ? 1 : 0, '--of': 2 }}>
    <button type="button" className={look.dark ? '' : 'current'} aria-pressed={!look.dark}
      onClick={() => look.change({ dark: false })}><Icon name="sun" size={16} />Light</button>
    <button type="button" className={look.dark ? 'current' : ''} aria-pressed={look.dark}
      onClick={() => look.change({ dark: true })}><Icon name="moon" size={16} />Dark</button>
  </div>
}

export function MobileBar({ handle, toggle, search, account }: {
  handle: string; toggle: () => void; search: () => void; account: () => void
}) {
  return <div className="mobile split">
    <div className="row"><IconButton icon="menu" label="Open menu" onClick={toggle} /><Brand /></div>
    <div className="row">
      <IconButton icon="search" label="Search" onClick={search} />
      <button type="button" aria-label="Account" onClick={account}><Avatar handle={handle} /></button>
    </div>
  </div>
}
