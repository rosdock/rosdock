<script setup lang="ts">
// Search over everything (prompt 9, D-100): Ctrl+K or ⌘K, or the field in the top bar (D-108).
// The server searches hosts, sites, machines, guests, stacks, containers, networks and IP
// addresses; at most 8 hits per group, each group says how many there are in all.
// Its own dialog, not UiDialog: the field is the head of it (a command palette, no title),
// and it opens near the top, so the hits have room below.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useRouter } from 'vue-router'
import { debounce } from '../agents'
import { errorText } from '../format'
import { useText } from '../i18n'
import { search, SEARCH_MIN, type Hit, type SearchGroup } from '../view'
import AppIcon from './AppIcon.vue'
import UiButton from './ui/UiButton.vue'
import UiNotice from './ui/UiNotice.vue'

const { t, te, locale } = useText()
const router = useRouter()
const id = useId()
const dialog = ref<HTMLDialogElement | null>(null)
const input = ref<HTMLInputElement | null>(null)
const q = ref('')
const groups = ref<SearchGroup[]>([])
const error = ref<unknown>(null)
const active = ref(0)
/** answered is the text the shown groups belong to: "nothing found" only for that text. */
const answered = ref('')
let seq = 0

const flat = computed(() => groups.value.flatMap((g) => g.hits))

async function run() {
  const text = q.value.trim()
  const n = ++seq
  if ([...text].length < SEARCH_MIN) {
    groups.value = []
    error.value = null
    answered.value = ''
    return
  }
  try {
    const r = await search(text)
    if (n === seq) {
      groups.value = r.groups
      error.value = null
      active.value = 0
      answered.value = text
    }
  } catch (e) {
    if (n === seq) {
      // No hits of an earlier search under the error: Enter would open one of them.
      groups.value = []
      error.value = e
    }
  }
}
const later = debounce(() => void run(), 200)
watch(q, later)

async function open() {
  dialog.value?.showModal()
  await nextTick()
  input.value?.select()
}

function close() {
  dialog.value?.close()
}

/** target is the page a hit leads to. */
function target(h: Hit): string {
  const enc = encodeURIComponent
  const host = `/hosts/${enc(h.host ?? '')}`
  switch (h.kind) {
    case 'host':
      return `/hosts/${enc(h.name)}`
    case 'site':
      return `/sites/${enc(h.name)}`
    case 'machine':
      return `/machines/${enc(h.name)}`
    case 'guest':
      return `/machines/${enc(h.machine ?? '')}`
    case 'container':
      return `${host}/containers/${enc(h.name)}`
    case 'stack':
      return `${host}/graph?stack=${enc(h.name)}`
    case 'network':
      return `${host}/graph?network=${enc(h.name)}`
    case 'address':
      return h.detail?.includes('/') ? `${host}/graph?network=${enc(h.name)}` : `${host}/containers/${enc(h.name)}`
    case 'task':
      return `/tasks/${enc(h.detail ?? '')}`
  }
}

async function go(h: Hit | undefined) {
  if (!h) {
    return
  }
  close()
  await router.push(target(h))
}

function key(e: KeyboardEvent) {
  const n = flat.value.length
  if (e.key === 'ArrowDown' && n) {
    active.value = (active.value + 1) % n
    e.preventDefault()
  } else if (e.key === 'ArrowUp' && n) {
    active.value = (active.value - 1 + n) % n
    e.preventDefault()
  } else if (e.key === 'Enter') {
    void go(flat.value[active.value])
    e.preventDefault()
  }
}

function hotkey(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    void open()
  }
}
onMounted(() => window.addEventListener('keydown', hotkey))
onBeforeUnmount(() => window.removeEventListener('keydown', hotkey))

function indexOf(h: Hit): number {
  return flat.value.indexOf(h)
}

function where(h: Hit): string {
  if (h.kind === 'guest') {
    return t('search.onMachine', { machine: h.machine ?? '' })
  }
  if (h.kind === 'address') {
    return t('search.addressOn', { detail: h.detail ?? '', host: h.host ?? '' })
  }
  return h.host ? t('search.onHost', { host: h.host }) : ''
}

defineExpose({ open })
</script>

<template>
  <button
    type="button"
    class="search-button"
    :aria-label="t('search.open')"
    aria-keyshortcuts="Control+K Meta+K"
    @click="open"
  >
    <AppIcon name="search" />
    <span class="search-label">{{ t('search.title') }}</span>
    <kbd class="search-key">{{ t('search.key') }}</kbd>
  </button>
  <dialog
    ref="dialog"
    class="search-dialog"
    :aria-label="t('search.title')"
  >
    <div class="search-head">
      <label
        :for="`${id}-q`"
        class="visually-hidden"
      >{{ t('search.title') }}</label>
      <span class="search-field">
        <AppIcon
          name="search"
          class="search-field-icon"
        />
        <input
          :id="`${id}-q`"
          ref="input"
          v-model="q"
          type="search"
          class="ui-control search-input"
          autocomplete="off"
          role="combobox"
          aria-autocomplete="list"
          :aria-expanded="flat.length > 0"
          :aria-controls="`${id}-list`"
          :aria-activedescendant="flat.length ? `${id}-hit-${active}` : undefined"
          :placeholder="t('search.placeholder')"
          @keydown="key"
        >
      </span>
      <UiButton
        variant="quiet"
        icon="close"
        :label="t('common.close')"
        @click="close"
      />
    </div>
    <p
      v-if="[...q.trim()].length > 0 && [...q.trim()].length < SEARCH_MIN"
      class="search-hint"
    >
      {{ t('search.tooShort', { count: SEARCH_MIN }) }}
    </p>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <p
      v-else-if="[...q.trim()].length >= SEARCH_MIN && groups.length === 0 && answered === q.trim()"
      class="search-hint"
      role="status"
    >
      {{ t('search.none') }}
    </p>
    <!-- [html-validate-disable-next prefer-native-element -- the hits of the search field (combobox pattern), chosen with the arrow keys, in groups and with name and place; a select cannot show that] -->
    <div
      :id="`${id}-list`"
      role="listbox"
      class="search-list"
      :aria-label="t('search.results')"
    >
      <div
        v-for="g in groups"
        :key="g.kind"
        role="group"
        :aria-labelledby="`${id}-g-${g.kind}`"
        class="search-group"
      >
        <h3
          :id="`${id}-g-${g.kind}`"
          class="search-group-title"
        >
          {{ t(`search.kind.${g.kind}`) }}
          <span
            v-if="g.total > g.hits.length"
            class="search-group-more"
          >{{ t('search.more', { shown: g.hits.length, total: g.total }) }}</span>
        </h3>
        <div
          v-for="h in g.hits"
          :id="`${id}-hit-${indexOf(h)}`"
          :key="`${h.kind}:${h.host}:${h.name}:${h.detail}`"
          role="option"
          :class="['search-hit', { 'search-hit-active': indexOf(h) === active }]"
          :aria-selected="indexOf(h) === active"
          @click="go(h)"
          @mousemove="active = indexOf(h)"
        >
          <span class="search-name">{{ h.name }}</span>
          <span class="search-where">{{ where(h) }}</span>
        </div>
      </div>
    </div>
  </dialog>
</template>

<style scoped>
/* Looks like a field, opens the dialog (D-108); on phones only the magnifier. */
.search-button {
  display: inline-flex;
  flex: 0 1 20rem;
  align-items: center;
  gap: var(--space-2);
  min-width: var(--control-min);
  min-height: var(--control-height);
  margin: 0;
  padding: 0 var(--space-3);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface-sunken);
  color: var(--color-text-muted);
  font: inherit;
  font-size: var(--text-sm);
  font-weight: var(--weight-normal);
  cursor: text;
}

.search-button:hover {
  border-color: var(--color-line-control);
}

.search-label {
  flex: 1;
  text-align: start;
}

.search-key {
  padding: 0 var(--space-1);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
  font-size: var(--text-xs);
}

/* The dialog: the look of UiDialog, near the top of the page. */
.search-dialog {
  width: min(100% - 2rem, 44rem);
  max-height: calc(100% - 6rem);
  margin: 4rem auto auto;
  padding: var(--space-3) var(--space-4) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  color: var(--color-text);
  box-shadow: var(--shadow-overlay);
}

.search-dialog[open] {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.search-dialog::backdrop {
  background: rgb(18 52 75 / 50%);
  background: color-mix(in srgb, var(--color-navy-dark) 50%, transparent);
}

.search-head {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.search-field {
  position: relative;
  display: flex;
  flex: 1;
  min-width: 0;
}

.search-field-icon {
  position: absolute;
  top: 50%;
  left: var(--space-3);
  width: 1rem;
  height: 1rem;
  color: var(--color-text-muted);
  transform: translateY(-50%);
  pointer-events: none;
}

.search-input {
  width: 100%;
  padding-left: var(--space-8);
}

/* Without the clear button of the browser: it would stand right beside the close button. */
.search-input::-webkit-search-cancel-button {
  display: none;
  appearance: none;
}

.search-hint {
  margin: 0;
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

/* Only the hits scroll; the field stays in sight. */
.search-list {
  min-height: 0;
  overflow-y: auto;
}

.search-group-title {
  margin: var(--space-3) 0 var(--space-1);
  font-family: var(--font-sans);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  letter-spacing: 0.02em;
  text-transform: uppercase;
  color: var(--color-text-muted);
}

.search-group-more {
  margin-inline-start: var(--space-2);
  font-weight: var(--weight-normal);
  letter-spacing: normal;
  text-transform: none;
}

.search-hit {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 var(--space-3);
  min-height: var(--control-height);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius);
  cursor: pointer;
}

.search-hit-active {
  background: var(--color-navy-tint);
  box-shadow: inset 3px 0 0 var(--color-navy);
}

.search-name {
  font-weight: var(--weight-medium);
}

.search-where {
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

@media (max-width: 639.98px) {
  .search-dialog {
    max-height: calc(100% - 2rem);
    margin-top: var(--space-4);
  }

  .search-button {
    flex: none;
    justify-content: center;
    padding: 0;
    width: var(--control-height);
    border-color: transparent;
    background: transparent;
    cursor: pointer;
  }

  .search-label,
  .search-key {
    display: none;
  }
}
</style>
