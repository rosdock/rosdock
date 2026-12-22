<script setup lang="ts">
// Field for a few words such as tags (D-167): each word is a chip with a button that takes
// it away; a word ends with Enter, a comma, a space or when the field is left. While typing
// a list below the field offers the suggestions not chosen yet that hold the typed text
// (UiTextField); one taken from it is a word at once, any other word stays allowed. Words count
// once, whatever their case. The texts come from the page, like every building block.
import { computed, ref } from 'vue'
import UiButton from './UiButton.vue'
import UiTextField from './UiTextField.vue'

const model = defineModel<string[]>({ default: () => [] })

const props = withDefaults(
  defineProps<{
    label: string
    hint?: string
    suggestions?: string[]
    /** The name of the button that takes a word away, such as "Remove tag Bug". */
    removeLabel: (word: string) => string
    /** The most words; more are not taken. */
    max?: number
  }>(),
  { hint: undefined, suggestions: () => [], max: Infinity },
)

const text = ref('')
/** The words taken, in lower case, to leave them out of the suggestions in one step each. */
const taken = computed(() => new Set(model.value.map((x) => x.toLowerCase())))
const offered = computed(() => props.suggestions.filter((s) => !taken.value.has(s.toLowerCase())))

/** add takes the words of s that are new, as long as there is room. */
function add(s: string) {
  const next = [...model.value]
  for (const w of s.split(/[\s,]+/)) {
    if (w && next.length < props.max && !next.some((x) => x.toLowerCase() === w.toLowerCase())) {
      next.push(w)
    }
  }
  if (next.length !== model.value.length) {
    model.value = next
  }
}

/** While typing, what stands before a comma or space is done; the rest stays in the field. */
function typed(v: string) {
  const i = Math.max(v.lastIndexOf(','), v.search(/\s\S*$/))
  if (i < 0) {
    text.value = v
    return
  }
  add(v.slice(0, i + 1))
  text.value = v.slice(i + 1).trimStart()
}

/** commit takes what is left in the field: on Enter, on leaving it, on picking a suggestion. */
function commit() {
  add(text.value)
  text.value = ''
}

function enter(e: KeyboardEvent) {
  if (text.value.trim()) {
    e.preventDefault() // a word, not the form
    commit()
  }
}

function backspace() {
  if (text.value === '' && model.value.length) {
    model.value = model.value.slice(0, -1)
  }
}

function remove(w: string) {
  model.value = model.value.filter((x) => x !== w)
}

defineExpose({ commit })
</script>

<template>
  <div class="ui-tag-field">
    <UiTextField
      :model-value="text"
      :label="label"
      :hint="hint"
      :suggestions="offered"
      autocomplete="off"
      @update:model-value="typed"
      @pick="commit"
      @keydown.enter="enter"
      @keydown.backspace="backspace"
      @change="commit"
      @blur="commit"
    />
    <ul
      v-if="model.length"
      class="ui-tag-field-words"
    >
      <li
        v-for="w in model"
        :key="w"
        class="ui-tag-field-word"
      >
        <span>{{ w }}</span>
        <UiButton
          variant="quiet"
          size="sm"
          icon="close"
          :label="removeLabel(w)"
          @click="remove(w)"
        />
      </li>
    </ul>
  </div>
</template>

<style scoped>
.ui-tag-field {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
}

.ui-tag-field-words {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.ui-tag-field-word {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding-left: var(--space-3);
  border: 1px solid var(--color-line-control);
  border-radius: var(--radius-full);

  /* The form may stand on the page background, where the grey of a chip would vanish. */
  background: var(--color-surface);
  font-family: var(--font-mono);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
}
</style>
