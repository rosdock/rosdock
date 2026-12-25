<script setup lang="ts">
// Editor for the text of a file (D-188): CodeMirror 6 with line numbers, the undo history, search
// and the colours of its language, bundled, nothing from the internet. It lives in a shadow root:
// there CodeMirror gives its styles to the document as a constructed style sheet, which the
// strict CSP (style-src 'self') allows, where it would otherwise add a <style> element that the
// CSP blocks. Tab moves the focus on, as in any field (prompt 9); indenting is with spaces.
// The line ends of the text stay as they came: \r\n if every line ends so, else \n, with a lone
// \r shown as a character (D-188: the text is written exactly as it came).
import { Compartment, EditorState, type Extension } from '@codemirror/state'
import { EditorView, drawSelection, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, keymap, lineNumbers } from '@codemirror/view'
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { HighlightStyle, StreamLanguage, bracketMatching, syntaxHighlighting } from '@codemirror/language'
import { json } from '@codemirror/lang-json'
import { yaml } from '@codemirror/lang-yaml'
import { dockerFile } from '@codemirror/legacy-modes/mode/dockerfile'
import { nginx } from '@codemirror/legacy-modes/mode/nginx'
import { properties } from '@codemirror/legacy-modes/mode/properties'
import { shell } from '@codemirror/legacy-modes/mode/shell'
import { toml } from '@codemirror/legacy-modes/mode/toml'
import { tags } from '@lezer/highlight'
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { lineSeparatorOf, type CodeLanguage } from '../../editor'

const model = defineModel<string>({ default: '' })
const props = withDefaults(
  defineProps<{
    /** Name of the editor for screen readers. */
    label: string
    language?: CodeLanguage
    readonly?: boolean
  }>(),
  { language: '', readonly: false },
)

const languages: Record<CodeLanguage, () => Extension> = {
  '': () => [],
  yaml: () => yaml(),
  json: () => json(),
  shell: () => StreamLanguage.define(shell),
  dockerfile: () => StreamLanguage.define(dockerFile),
  nginx: () => StreamLanguage.define(nginx),
  ini: () => StreamLanguage.define(properties),
  toml: () => StreamLanguage.define(toml),
}

// The colours of the design (D-106), readable on the sunken surface.
const colours = HighlightStyle.define([
  { tag: [tags.comment, tags.meta], color: 'var(--color-text-muted)', fontStyle: 'italic' },
  { tag: [tags.keyword, tags.operatorKeyword, tags.definitionKeyword, tags.modifier], color: 'var(--color-navy)', fontWeight: '600' },
  { tag: [tags.propertyName, tags.attributeName, tags.definition(tags.propertyName)], color: 'var(--color-blue-text)' },
  { tag: [tags.string, tags.special(tags.string), tags.regexp], color: 'var(--color-green-text)' },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], color: 'var(--color-amber-text)' },
  { tag: [tags.variableName, tags.labelName, tags.typeName, tags.className], color: 'var(--color-red-text)' },
  { tag: [tags.heading, tags.strong], fontWeight: '600' },
  { tag: tags.invalid, color: 'var(--color-red-text)', textDecoration: 'underline' },
])

const theme = EditorView.theme({
  '&': {
    color: 'var(--color-text)',
    backgroundColor: 'var(--color-surface)',
    border: '1px solid var(--color-line-control)',
    borderRadius: 'var(--radius)',
    fontSize: 'var(--text-mono)',
    minHeight: '16rem',
    maxHeight: '70vh',
  },
  '&.cm-focused': { outline: '2px solid var(--color-focus)', outlineOffset: '1px' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.5', overflow: 'auto' },
  '.cm-content': { caretColor: 'var(--color-text)', padding: 'var(--space-2) 0' },
  '.cm-gutters': { backgroundColor: 'var(--color-surface-sunken)', color: 'var(--color-text-muted)', borderRight: '1px solid var(--color-line)' },
  '.cm-activeLine': { backgroundColor: 'var(--color-navy-tint)' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--color-navy-tint)', color: 'var(--color-text)' },
  '.cm-selectionBackground, &.cm-focused .cm-selectionBackground, ::selection': { backgroundColor: 'var(--color-blue-tint)' },
  '.cm-searchMatch': { backgroundColor: 'var(--color-amber-tint)', outline: '1px solid var(--color-amber-line)' },
  '.cm-panels': { backgroundColor: 'var(--color-surface-sunken)', color: 'var(--color-text)' },
  '.cm-panel input, .cm-panel button': { fontFamily: 'var(--font-sans)', fontSize: 'var(--text-sm)' },
})

const host = ref<HTMLDivElement>()
const languageSlot = new Compartment()
const editable = new Compartment()
const lineEnds = new Compartment()
let view: EditorView | undefined

const editableOf = (ro: boolean) => [EditorState.readOnly.of(ro), EditorView.editable.of(!ro)]

onMounted(() => {
  const root = host.value!.attachShadow({ mode: 'open' })
  view = new EditorView({
    root,
    parent: root,
    state: EditorState.create({
      doc: model.value,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        drawSelection(),
        highlightActiveLine(),
        bracketMatching(),
        highlightSelectionMatches(),
        search({ top: true }),
        keymap.of([...defaultKeymap, ...historyKeymap, ...searchKeymap]),
        syntaxHighlighting(colours),
        theme,
        languageSlot.of(languages[props.language]()),
        editable.of(editableOf(props.readonly)),
        lineEnds.of(EditorState.lineSeparator.of(lineSeparatorOf(model.value))),
        EditorView.contentAttributes.of({ 'aria-label': props.label, 'aria-multiline': 'true' }),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) {
            model.value = u.state.sliceDoc()
          }
        }),
      ],
    }),
  })
})
onBeforeUnmount(() => view?.destroy())

// A text from outside (another file, the state of the repository) replaces the one shown.
watch(model, (text) => {
  if (view && text !== view.state.sliceDoc()) {
    // The line ends of the new text first, so that it is split by them.
    const sep = lineSeparatorOf(text)
    if (view.state.lineBreak !== sep) {
      view.dispatch({ effects: lineEnds.reconfigure(EditorState.lineSeparator.of(sep)) })
    }
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } })
  }
})
watch(() => props.language, (l) => view?.dispatch({ effects: languageSlot.reconfigure(languages[l]()) }))
watch(() => props.readonly, (ro) => view?.dispatch({ effects: editable.reconfigure(editableOf(ro)) }))

/** focus puts the cursor into the text. */
defineExpose({ focus: () => view?.focus() })
</script>

<template>
  <div
    ref="host"
    class="ui-code-editor"
  />
</template>

<style scoped>
.ui-code-editor {
  display: block;
  min-width: 0;
}
</style>
