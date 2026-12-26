// The main navigation (D-108): eleven areas at the side, on phones four of them at the bottom
// and the others under "More". A page below an area marks that area: a host marks "Hosts".
import type { IconName } from './components/AppIcon.vue'

export interface NavArea {
  to: string
  /** Key of the label under nav. */
  label: string
  icon: IconName
  /** Further paths that belong to the area, such as /sites for the overview. */
  also?: readonly string[]
  /** On phones under "More" instead of in the bar at the bottom. */
  more?: boolean
}

export const areas: readonly NavArea[] = [
  { to: '/', label: 'overview', icon: 'home', also: ['/sites'] },
  { to: '/hosts', label: 'hosts', icon: 'box', also: ['/domains'] },
  { to: '/machines', label: 'machines', icon: 'machine', more: true },
  { to: '/findings', label: 'findings', icon: 'flag', more: true },
  { to: '/tasks', label: 'tasks', icon: 'task', more: true },
  { to: '/updates', label: 'updates', icon: 'refresh' },
  { to: '/agents', label: 'agents', icon: 'server', more: true },
  { to: '/repo', label: 'repo', icon: 'git', more: true, also: ['/archive'] },
  { to: '/tokens', label: 'tokens', icon: 'key', more: true },
  { to: '/audit', label: 'audit', icon: 'list' },
  { to: '/settings', label: 'settings', icon: 'settings', more: true },
]

/** current says how a page relates to an area: the area's own page, a page in it, or neither. */
export function current(path: string, area: NavArea): 'page' | 'true' | undefined {
  if (path === area.to) {
    return 'page'
  }
  const roots = [...(area.to === '/' ? [] : [area.to]), ...(area.also ?? [])]
  return roots.some((r) => path.startsWith(`${r}/`) || path === r) ? 'true' : undefined
}
