import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import UiTagField from './UiTagField.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

function mount(start: string[], max = 8) {
  const words = ref<string[]>(start)
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({
    render: () =>
      h(UiTagField, {
        modelValue: words.value,
        'onUpdate:modelValue': (v: string[]) => (words.value = v),
        label: 'Tags',
        suggestions: ['Wartung', 'Bug'],
        removeLabel: (w: string) => `Remove ${w}`,
        max,
      }),
  })
  app.mount(root)
  const input = root.querySelector('input')!
  const type = async (v: string) => {
    input.value = v
    input.dispatchEvent(new Event('input'))
    await nextTick()
  }
  return { root, input, words, type }
}

// D-167: the tags of a task as chips, with the browser's suggestions.
describe('UiTagField', () => {
  it('ends a word with a comma or a space and keeps the rest in the field', async () => {
    const f = mount([])
    await f.type('Wartung, e2e wart')
    expect(f.words.value).toEqual(['Wartung', 'e2e'])
    expect(f.input.value).toBe('wart')
  })

  it('takes the rest when the field is left, a word once whatever its case', async () => {
    const f = mount(['Bug'])
    await f.type('bug')
    f.input.dispatchEvent(new Event('blur'))
    await nextTick()
    expect(f.words.value).toEqual(['Bug'])
    expect(f.input.value).toBe('')
  })

  it('offers only the suggestions not chosen yet, those that hold the typed text', async () => {
    const f = mount(['Bug'])
    const options = () => [...f.root.querySelectorAll('[role="option"]')].map((o) => o.textContent)
    f.input.dispatchEvent(new Event('focus'))
    await nextTick()
    expect(f.input.getAttribute('role')).toBe('combobox')
    expect(f.input.getAttribute('aria-expanded')).toBe('true')
    expect(options()).toEqual(['Wartung'])
    await f.type('TUN')
    expect(options()).toEqual(['Wartung'])
    await f.type('x')
    expect(f.input.getAttribute('aria-expanded')).toBe('false')
  })

  it('takes a suggestion with the arrow keys and Enter, not the typed text', async () => {
    const f = mount([])
    await f.type('war')
    f.input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }))
    await nextTick()
    expect(f.input.getAttribute('aria-activedescendant')).toBe(f.root.querySelector('[role="option"]')!.id)
    f.input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }))
    await nextTick()
    expect(f.words.value).toEqual(['Wartung'])
    expect(f.input.value).toBe('')
  })

  it('closes the list when a typed word is taken with Enter', async () => {
    const f = mount([])
    await f.type('wart')
    f.input.dispatchEvent(new Event('focus'))
    await nextTick()
    expect(f.input.getAttribute('aria-expanded')).toBe('true')
    await f.type('neu')
    f.input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }))
    await nextTick()
    expect(f.words.value).toEqual(['neu'])
    expect(f.input.getAttribute('aria-expanded')).toBe('false')
  })

  it('takes a suggestion that is clicked', async () => {
    const f = mount([])
    await f.type('b')
    f.root.querySelector<HTMLElement>('[role="option"]')!.click()
    await nextTick()
    expect(f.words.value).toEqual(['Bug'])
  })

  it('takes a word away with its button, and the last one with Backspace in the empty field', async () => {
    const f = mount(['a', 'b', 'c'])
    await nextTick()
    f.root.querySelector<HTMLButtonElement>('button[aria-label="Remove b"]')!.click()
    await nextTick()
    expect(f.words.value).toEqual(['a', 'c'])
    f.input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Backspace' }))
    await nextTick()
    expect(f.words.value).toEqual(['a'])
  })

  it('takes no more words than max', async () => {
    const f = mount(['a'], 2)
    await f.type('b c d ')
    expect(f.words.value).toEqual(['a', 'b'])
  })
})
