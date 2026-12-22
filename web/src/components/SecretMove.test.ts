import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import type { MoveOffer, SecretPlace } from '../stacks'
import SecretMove from './SecretMove.vue'

// The answers of the server, resolved by the test in the order it wants.
const pending: { place: SecretPlace; resolve: (o: MoveOffer) => void }[] = []
vi.mock('../stacks', async (orig) => ({
  ...(await orig<typeof import('../stacks')>()),
  moveOffer: (place: SecretPlace) => new Promise<MoveOffer>((resolve) => pending.push({ place, resolve })),
}))

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
  pending.length = 0
})

const place = (path: string): SecretPlace => ({ host: 'h', stack: 's', path, line: 5 })

describe('SecretMove', () => {
  it('keeps the offer of the last opening when an earlier answer comes late (review of the move dialog)', async () => {
    const root = document.createElement('div')
    document.body.append(root)
    const move = ref<{ open: (p: SecretPlace) => Promise<void> }>()
    app = createApp({ render: () => h(SecretMove, { ref: move }) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
    app.mount(root)
    await nextTick()

    const first = move.value?.open(place('a.yaml'))
    const second = move.value?.open(place('b.yaml'))
    expect(pending).toHaveLength(2)
    pending[1]?.resolve({ movable: true, name: 'B_PASSWORD' })
    await second
    pending[0]?.resolve({ movable: true, name: 'A_PASSWORD' })
    await first
    await nextTick()

    const input = document.querySelector('input')
    expect(input?.value).toBe('B_PASSWORD')
    expect(document.body.textContent).toContain('b.yaml')
    expect(document.body.textContent).not.toContain(en.stacks.move.checking)
  })
})
