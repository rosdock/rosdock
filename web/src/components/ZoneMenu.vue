<script setup lang="ts">
// The small button in the top bar with the chosen time zone (D-108). It opens a panel with the
// time zone of the times (prompt 8.1) and the language; both are kept in this browser. The hint
// under a zone is its description, not part of its name.
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { languageName, languages, setLanguage } from '../i18n'
import { browserZone, serverZone, setZoneMode, zoneMode, zoneModes, type ZoneMode } from '../timezone'
import AppIcon from './AppIcon.vue'

const { t, locale } = useI18n()
const route = useRoute()
const id = useId()
const open = ref(false)
const root = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

/** The zone the times are shown in, as the button says it. */
const shown = computed(() => {
  switch (zoneMode.value) {
    case 'server':
      return serverZone.value
    case 'host':
      return t('header.hostZone')
    default:
      return browserZone()
  }
})

const hints = computed<Record<ZoneMode, string>>(() => ({
  browser: t('timezone.browserTitle', { zone: browserZone() }),
  server: t('timezone.serverTitle', { zone: serverZone.value }),
  host: t('timezone.hostTitle'),
}))

function outside(e: PointerEvent) {
  if (root.value && !root.value.contains(e.target as Node)) {
    open.value = false
  }
}

function key(e: KeyboardEvent) {
  if (e.key === 'Escape' && open.value) {
    open.value = false
    button.value?.focus()
  }
}

/** The panel closes when the focus leaves it, by Tab as well (found by the AI review). */
function leave(e: FocusEvent) {
  if (root.value && !root.value.contains(e.relatedTarget as Node | null)) {
    open.value = false
  }
}

watch(open, (now) => {
  if (now) {
    document.addEventListener('pointerdown', outside)
  } else {
    document.removeEventListener('pointerdown', outside)
  }
})
watch(() => route.fullPath, () => (open.value = false))
onBeforeUnmount(() => document.removeEventListener('pointerdown', outside))
</script>

<template>
  <div
    ref="root"
    class="zone-menu"
    @keydown="key"
    @focusout="leave"
  >
    <button
      ref="button"
      type="button"
      class="zone-button"
      :aria-expanded="open"
      :aria-controls="`${id}-panel`"
      @click="open = !open"
    >
      <AppIcon name="clock" />
      <span class="visually-hidden">{{ t('header.prefs') }}:</span>
      <span class="zone-text">{{ shown }}</span>
      <span
        class="zone-lang"
        :lang="locale"
      >{{ locale.toUpperCase() }}</span>
      <AppIcon name="chevronDown" />
    </button>
    <div
      v-show="open"
      :id="`${id}-panel`"
      class="zone-panel"
      role="group"
      tabindex="-1"
      :aria-label="t('header.prefs')"
    >
      <fieldset>
        <legend>{{ t('header.timezone') }}</legend>
        <label
          v-for="m in zoneModes"
          :key="m"
          class="zone-choice"
        >
          <input
            type="radio"
            :name="`${id}-zone`"
            :value="m"
            :checked="zoneMode === m"
            :aria-describedby="`${id}-${m}`"
            @change="setZoneMode(m)"
          >
          <span>
            {{ t(`timezone.${m}`) }}
            <span
              :id="`${id}-${m}`"
              class="zone-hint"
              aria-hidden="true"
            >{{ hints[m] }}</span>
          </span>
        </label>
      </fieldset>
      <fieldset>
        <legend>{{ t('header.language') }}</legend>
        <label
          v-for="lang in languages"
          :key="lang"
          class="zone-choice"
        >
          <input
            type="radio"
            :name="`${id}-lang`"
            :value="lang"
            :checked="locale === lang"
            @change="setLanguage(lang)"
          >
          <span :lang="lang">{{ languageName(lang) }}</span>
        </label>
      </fieldset>
    </div>
  </div>
</template>

<style scoped>
.zone-menu {
  position: relative;
}

.zone-button {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-width: var(--control-min);
  min-height: var(--control-height);
  margin: 0;
  padding: 0 var(--space-3);
  border: 1px solid transparent;
  border-radius: var(--radius);
  background: transparent;
  color: var(--color-text-muted);
  font: inherit;
  font-size: var(--text-sm);
  font-weight: var(--weight-normal);
  white-space: nowrap;
  cursor: pointer;
}

.zone-button:hover,
.zone-button[aria-expanded='true'] {
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.zone-text {
  max-width: 14rem;
  overflow: hidden;
  text-overflow: ellipsis;
}

.zone-lang {
  font-weight: var(--weight-strong);
}

.zone-panel {
  position: absolute;
  top: calc(100% + var(--space-1));
  right: 0;
  z-index: 30;
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  width: min(20rem, calc(100vw - 2 * var(--space-3)));
  padding: var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  box-shadow: var(--shadow-overlay);
}

.zone-panel:focus {
  outline: none;
}

fieldset {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  margin: 0;
  padding: 0;
  border: 0;
  min-width: 0;
}

legend {
  margin-bottom: var(--space-1);
  padding: 0;
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  color: var(--color-text-muted);
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.zone-choice {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  min-height: var(--control-height);
  margin: 0;
  padding: var(--space-1) var(--space-2);
  font-weight: var(--weight-medium);
  border-radius: var(--radius);
  cursor: pointer;
  white-space: normal;
}

.zone-choice:hover {
  background: var(--color-navy-tint);
}

.zone-choice input {
  flex: none;
  width: 1rem;
  min-height: 0;
  height: 1.5em;
  margin: 0;
  padding: 0;
  accent-color: var(--color-navy);
}

.zone-hint {
  display: block;
  font-size: var(--text-xs);
  font-weight: var(--weight-normal);
  color: var(--color-text-muted);
}

/* Narrow: only the symbol and the language, the zone is in the panel; the panel spans the
   screen below the top bar instead of hanging from the button. */
@media (max-width: 639.98px) {
  .zone-panel {
    position: fixed;
    top: 3.25rem;
    right: var(--space-3);
    left: var(--space-3);
    width: auto;
  }

  .zone-text {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
}
</style>
