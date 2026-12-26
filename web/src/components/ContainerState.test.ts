import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import ContainerState from './ContainerState.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

function mount(state: string, health?: string): HTMLElement {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(ContainerState, { state, health }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
  app.mount(root)
  return root
}

const tiles = (root: HTMLElement) =>
  [...root.querySelectorAll('.container-state-tile')].map((t) => [...t.classList].find((c) => c !== 'container-state-tile'))

describe('ContainerState', () => {
  it('shows state and health as two tiles with the words in the hint and, for phones, in a badge', () => {
    const root = mount('running', 'healthy')
    expect(tiles(root)).toEqual(['container-state-ok', 'container-state-ok'])
    // Every tile has a symbol: the state is never colour alone (docs/design.md, D-114).
    expect(root.querySelectorAll('.container-state-tile svg')).toHaveLength(2)
    expect(root.querySelector('.container-state-tiles')?.textContent).toContain('running, healthy')
    expect(root.querySelector('.container-state-words')?.textContent).toContain('running, healthy')
  })

  it('has one tile without health and its own tone for each state', () => {
    let root = mount('exited')
    expect(tiles(root)).toEqual(['container-state-quiet'])
    expect(root.querySelector('.container-state-words')?.textContent).toContain('exited')
    app?.unmount()
    document.body.replaceChildren()
    root = mount('running', 'unhealthy')
    expect(tiles(root)).toEqual(['container-state-ok', 'container-state-error'])
    expect(root.querySelector('.container-state-tiles')?.textContent).toContain('running, unhealthy')
  })

  it('shows no health for a stopped container, which Docker marks unhealthy', () => {
    const root = mount('exited', 'unhealthy')
    expect(tiles(root)).toEqual(['container-state-quiet'])
    expect(root.querySelector('.container-state-words')?.textContent).not.toContain('unhealthy')
  })

  it('shows a state it does not know as it comes, with a quiet tile', () => {
    const root = mount('frozen')
    expect(tiles(root)).toEqual(['container-state-quiet'])
    expect(root.querySelector('.container-state-words')?.textContent).toContain('frozen')
  })
})
