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

const Host = {
  setup(_: unknown, { expose }: { expose: (e: object) => void }) {
    const move = ref<{ open: (p: SecretPlace) => Promise<void> }>()
    expose({ move })
    return () => h(SecretMove, { ref: move })
  },
}

async function mountMove() {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp(Host)
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
  const host = app.mount(root) as unknown as { move: { open: (p: SecretPlace) => Promise<void> } | undefined }
  await nextTick()
  return { get value() { return host.move } }
}

describe('SecretMove', () => {
  it('keeps the offer of the last opening when an earlier answer comes late (review of the move dialog)', async () => {
    const move = await mountMove()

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

  it('says that rosdock, not Compose, fills the password of a configuration file in (D-165)', async () => {
    const move = await mountMove()

    const opened = move.value?.open(place('conf/app.yml'))
    pending[0]?.resolve({ movable: true, name: 'DB_PASSWORD', on_deploy: true })
    await opened
    await nextTick()
    const text = document.body.textContent ?? ''
    expect(text).toContain('not Docker Compose but rosdock')
    expect(text).toContain('conf/app.yml')
    expect(text).not.toContain('Docker Compose fills the password in when it starts the stack')
  })
})
