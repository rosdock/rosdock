// How the graph draws what the layout of graph.ts places (D-79, D-101): the same on the screen
// (HostGraph.vue) and in the export (exportsvg.ts), so that an exported picture looks like the
// page.
import type { Box } from './graph'
import { stateLook } from './routes'
import type { GraphContainer } from './view'

/** tint is a light fill of a network's colour. */
export const tint = (c: string) => `${c}1f`

/** boxStroke is the border of a box: the network's colour for hubs and nodes, else grey. */
export function boxStroke(b: Box): string {
  return b.kind === 'hub' || b.kind === 'sub' || b.kind === 'node' ? (b.net?.color ?? '#8a8f98') : '#b8c4ce'
}

/** The mark of a card's reach: none for a proxy, which is the way in itself. */
export const reachMark = (c: GraphContainer) => (c.reach?.state ? stateLook[c.reach.state] : null)

/** Open routes and ports get a hatch: red from the internet, amber from nearer. */
export function hatch(c: GraphContainer): '' | 'far' | 'near' {
  if (c.reach?.state !== 'open') {
    return ''
  }
  return c.reach.exposure === 'internet' ? 'far' : 'near'
}

/** nameChars: the name gets less room when the card shows marks at its top right. */
export const nameChars = (c: GraphContainer) => (reachMark(c) ? 22 : 25)

/** stateText is the state of a container in words; a sleeping one is started on demand. */
export function stateText(c: GraphContainer, t: (key: string) => string, te: (key: string) => boolean): string {
  if (c.sleeping) {
    return t('routes.sleeping')
  }
  const key = `containers.states.${c.state}`
  return te(key) ? t(key) : c.state
}

/** cloudPath draws the cloud into its box. */
export function cloudPath(c: { x: number; y: number; w: number; h: number }): string {
  const { w, h } = c
  return (
    `M${c.x + w * 0.22},${c.y + h} H${c.x + w * 0.8} a${h * 0.42},${h * 0.42} 0 0 0 ${h * 0.1},${-h * 0.8}` +
    ` a${h * 0.5},${h * 0.5} 0 0 0 ${-w * 0.2},${-h * 0.12} a${h * 0.55},${h * 0.55} 0 0 0 ${-w * 0.34},${h * 0.06}` +
    ` a${h * 0.45},${h * 0.45} 0 0 0 ${-w * 0.22},${h * 0.4} a${h * 0.4},${h * 0.4} 0 0 0 ${w * 0.04},${h * 0.46} Z`
  )
}
