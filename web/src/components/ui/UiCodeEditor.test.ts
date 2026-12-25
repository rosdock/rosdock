import { afterEach, describe, expect, it } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, type App } from 'vue'
import { EditorView } from '@codemirror/view'
import { undo } from '@codemirror/commands'
import UiCodeEditor from './UiCodeEditor.vue'

// D-188: the text comes back exactly as it came, line ends included, after an edit too.

let app: App | undefined

async function editorWith(text: string) {
  const model = ref(text)
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp(defineComponent({
    render: () => h(UiCodeEditor, { label: 'text', modelValue: model.value, 'onUpdate:modelValue': (v: string) => (model.value = v) }),
  }))
  app.mount(root)
  await nextTick()
  const shadow = root.querySelector('.ui-code-editor')!.shadowRoot!
  const view = EditorView.findFromDOM(shadow.querySelector('.cm-editor') as HTMLElement)!
  return { model, view }
}

afterEach(() => {
  app?.unmount()
  app = undefined
  document.body.replaceChildren()
})

describe('UiCodeEditor', () => {
  it('keeps CRLF after an edit', async () => {
    const { model, view } = await editorWith('a: 1\r\nb: 2\r\n')
    view.dispatch({ changes: { from: view.state.doc.length, insert: 'c: 3' } })
    expect(model.value).toBe('a: 1\r\nb: 2\r\nc: 3')
  })
  it('keeps a lone CR and mixed line ends', async () => {
    const { model, view } = await editorWith('a\r\nb\nc\rd')
    view.dispatch({ changes: { from: 0, insert: 'x' } })
    expect(model.value).toBe('xa\r\nb\nc\rd')
  })
  it('takes the line ends of a new text from outside', async () => {
    const { model, view } = await editorWith('a\nb\n')
    model.value = 'c\r\nd\r\n'
    await nextTick()
    expect(view.state.sliceDoc()).toBe('c\r\nd\r\n')
    view.dispatch({ changes: { from: view.state.doc.length, insert: 'e' } })
    expect(model.value).toBe('c\r\nd\r\ne')
  })
  it('never undoes into the text of another file', async () => {
    const { model, view } = await editorWith('first\n')
    view.dispatch({ changes: { from: 0, insert: 'x' } })
    model.value = 'second\n'
    await nextTick()
    undo(view)
    expect(model.value).toBe('second\n')
    expect(view.state.sliceDoc()).toBe('second\n')
  })
})
