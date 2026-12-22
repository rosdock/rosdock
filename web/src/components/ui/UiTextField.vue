<script setup lang="ts">
// Text field with label, hint and error (UiField). Search fields get a magnifier and can
// hide their label behind a placeholder; screen readers still read it. With suggestions it is
// a combobox (D-167): a list below the field shows those that hold the typed text, the arrow
// keys move through it, Enter or a click takes one, Escape closes it; any other value can
// still be typed. The list is our own, not the datalist of the browser, which looks different
// in every browser and finds only the start of a word.
import { computed, ref, useAttrs, useId } from 'vue'
import { parts, suggest } from '../../suggest'
import AppIcon from '../AppIcon.vue'
import UiField from './UiField.vue'

// class and style go to the field, every other attribute (inputmode, listeners) to the input
// itself; keydown of the page runs after our own (key).
defineOptions({ inheritAttrs: false })

const model = defineModel<string>({ default: '' })

const props = withDefaults(
  defineProps<{
    label: string
    type?: 'text' | 'search' | 'password' | 'number' | 'url' | 'datetime-local' | 'date' | 'time'
    placeholder?: string
    hint?: string
    error?: string
    inline?: boolean
    hideLabel?: boolean
    autocomplete?: string
    required?: boolean
    /** Width of the field, as a CSS length, at most the space there is; full width without it. */
    width?: string
    /** As wide as its place (UiField). */
    wide?: boolean
    /** Values offered in a list while typing; others stay allowed. */
    suggestions?: string[]
  }>(),
  { type: 'text', placeholder: undefined, hint: undefined, error: undefined, autocomplete: undefined, width: undefined, suggestions: undefined },
)
/** pick: a suggestion was taken, after the value changed to it. */
const emit = defineEmits<{ pick: [value: string] }>()

const listId = useId()
const attrs = useAttrs()
const outer = computed(() => ({ class: attrs.class, style: attrs.style }))
const inner = computed(() => Object.fromEntries(Object.entries(attrs).filter(([k]) => k !== 'class' && k !== 'style' && k !== 'onKeydown')))

const combo = computed(() => !!props.suggestions?.length)
const open = ref(false)
const active = ref(-1)
const shown = computed(() => (combo.value ? suggest(props.suggestions ?? [], model.value).map((v) => ({ v, ...parts(v, model.value) })) : []))
/** Open while there is something to choose: not when the field holds the one suggestion already. */
const expanded = computed(() => open.value && shown.value.length > 0 && !(shown.value.length === 1 && shown.value[0]!.v.toLowerCase() === model.value.trim().toLowerCase()))
const optionId = (i: number) => `${listId}-${i}`

function show() {
  if (combo.value) {
    open.value = true
  }
}

function close() {
  open.value = false
  active.value = -1
}

function pick(v: string) {
  model.value = v
  close()
  emit('pick', v)
}

function typed() {
  active.value = -1
  show()
}

/** ours handles a key for the list; true when the page must not see it. */
function ours(e: KeyboardEvent): boolean {
  const n = shown.value.length
  switch (e.key) {
    case 'ArrowDown':
      e.preventDefault()
      if (!expanded.value) {
        show()
        active.value = n ? 0 : -1
      } else {
        active.value = Math.min(active.value + 1, n - 1)
      }
      return false
    case 'ArrowUp':
      if (expanded.value) {
        e.preventDefault()
        active.value = Math.max(active.value - 1, 0)
      }
      return false
    case 'Enter': {
      const o = expanded.value ? shown.value[active.value] : undefined
      if (o) {
        // The suggestion, not the form and not what the page does with the typed text.
        e.preventDefault()
        pick(o.v)
        return true
      }
      return false
    }
    case 'Escape':
      if (expanded.value) {
        // Only the list closes, not a dialog around the field.
        e.preventDefault()
        e.stopPropagation()
        close()
        return true
      }
      return false
    case 'Tab':
      close()
      return false
  }
  return false
}

function key(e: KeyboardEvent) {
  if (combo.value && ours(e)) {
    return
  }
  const page = attrs.onKeydown as ((e: KeyboardEvent) => void) | ((e: KeyboardEvent) => void)[] | undefined
  for (const f of [page ?? []].flat()) {
    f(e)
  }
  if (e.key === 'Enter') {
    // What was typed is done; the list would only cover what lies below the field.
    close()
  }
}
</script>

<template>
  <UiField
    v-slot="{ id, describedBy, invalid }"
    v-bind="outer"
    :label="label"
    :hint="hint"
    :error="error"
    :inline="inline"
    :hide-label="hideLabel"
    :wide="wide"
  >
    <div
      class="ui-text-field"
      :style="width ? { width } : undefined"
    >
      <AppIcon
        v-if="type === 'search'"
        name="search"
        class="ui-text-field-icon"
      />
      <input
        v-bind="inner"
        :id="id"
        v-model="model"
        :type="type"
        :class="['ui-control', { 'ui-text-field-search': type === 'search', 'ui-text-field-combo': combo }]"
        :placeholder="placeholder"
        :autocomplete="combo ? 'off' : autocomplete"
        :required="required"
        :aria-describedby="describedBy"
        :aria-invalid="invalid || undefined"
        :role="combo ? 'combobox' : undefined"
        :aria-autocomplete="combo ? 'list' : undefined"
        :aria-expanded="combo ? expanded : undefined"
        :aria-controls="combo ? listId : undefined"
        :aria-activedescendant="expanded && active >= 0 ? optionId(active) : undefined"
        @keydown="key"
        @input="typed"
        @click="show"
        @focus="show"
        @blur="close"
      >
      <AppIcon
        v-if="combo"
        name="chevronDown"
        class="ui-text-field-chevron"
      />
      <!-- [html-validate-disable-next prefer-native-element -- the list of a combobox: our own, since a datalist finds only the start of a word and looks different in every browser] -->
      <ul
        v-if="combo"
        v-show="expanded"
        :id="listId"
        role="listbox"
        class="ui-text-field-list"
      >
        <li
          v-for="(o, i) in shown"
          :id="optionId(i)"
          :key="o.v"
          role="option"
          :aria-selected="i === active"
          :class="['ui-text-field-option', { 'ui-text-field-option-active': i === active }]"
          @mousedown.prevent
          @mousemove="active = i"
          @click="pick(o.v)"
        >
          <span>{{ o.before }}<mark v-if="o.match">{{ o.match }}</mark>{{ o.after }}</span>
        </li>
      </ul>
    </div>
  </UiField>
</template>

<style scoped>
.ui-text-field {
  position: relative;
  display: flex;
  min-width: 0;
  max-width: 100%;
}

.ui-text-field .ui-control {
  width: 100%;
}

.ui-text-field-icon {
  position: absolute;
  top: 50%;
  left: var(--space-3);
  width: 1rem;
  height: 1rem;
  color: var(--color-text-muted);
  transform: translateY(-50%);
  pointer-events: none;
}

.ui-text-field-search {
  padding-left: var(--space-8);
}

/* The arrow says that there is a list to choose from, as in a select. */
.ui-text-field-combo {
  padding-right: var(--space-8);
}

.ui-text-field-chevron {
  position: absolute;
  top: 50%;
  right: var(--space-2);
  width: 1rem;
  height: 1rem;
  color: var(--color-text-muted);
  transform: translateY(-50%);
  pointer-events: none;
}

.ui-text-field-list {
  position: absolute;
  top: calc(100% + var(--space-1));
  right: 0;
  left: 0;
  z-index: 20;
  max-height: 15rem;
  margin: 0;
  padding: var(--space-1);
  overflow-y: auto;
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface);
  box-shadow: var(--shadow-overlay);
  list-style: none;
}

.ui-text-field-option {
  display: flex;
  align-items: center;
  min-height: var(--control-height);
  padding: var(--space-1) var(--space-3);
  border-radius: var(--radius);
  overflow-wrap: anywhere;
  cursor: pointer;
}

.ui-text-field-option-active {
  background: var(--color-navy-tint);
  box-shadow: inset 3px 0 0 var(--color-navy);
}

.ui-text-field-option mark {
  background: none;
  color: inherit;
  font-weight: var(--weight-strong);
}
</style>
