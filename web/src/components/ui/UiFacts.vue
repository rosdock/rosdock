<script setup lang="ts">
// List of facts (D-106): label and value side by side, on phones below each other. A value
// is text; a slot named after the key takes anything else (links, badges, times). Facts
// without a value are left out, so that a new agent does not show five dashes (D-110).
import { computed } from 'vue'

export interface Fact {
  key: string
  label: string
  value?: string | number | null
  /** Technical values (versions, IDs) in the monospace font. */
  mono?: boolean
}

const props = defineProps<{ facts: Fact[] }>()
const slots = defineSlots<Record<string, (props: { fact: Fact }) => unknown>>()

const shown = computed(() => props.facts.filter((f) => Object.hasOwn(slots, f.key) || (f.value !== undefined && f.value !== null && f.value !== '')))
</script>

<template>
  <dl class="ui-facts">
    <div
      v-for="fact in shown"
      :key="fact.key"
      class="ui-fact"
    >
      <dt>{{ fact.label }}</dt>
      <dd :class="{ mono: fact.mono }">
        <slot
          :name="fact.key"
          :fact="fact"
        >
          {{ fact.value }}
        </slot>
      </dd>
    </div>
  </dl>
</template>

<style scoped>
.ui-facts {
  display: grid;

  /* Labels take what they need, up to 40 %; a long one wraps and leaves the value room. */
  grid-template-columns: fit-content(40%) minmax(0, 1fr);
  gap: var(--space-2) var(--space-4);
  margin: 0;
}

.ui-fact {
  display: contents;
}

dt {
  min-width: 5.5rem;
  color: var(--color-text-muted);
}

dd {
  margin: 0;
  min-width: 0;
}

@media (max-width: 379.98px) {
  .ui-facts {
    grid-template-columns: minmax(0, 1fr);
    gap: 0;
  }

  dd {
    margin-bottom: var(--space-2);
  }
}
</style>
