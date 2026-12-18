<script setup lang="ts">
// A link out of rosdock (a changelog, the address of a route): it opens in a new tab, tells
// the other site nothing about rosdock (no referrer, no window.opener) and is marked with a
// symbol, so nobody mistakes it for a page of rosdock; on hover it shows its address. Only http
// and https are linked; any other address shows as plain text.
import { computed } from 'vue'
import AppIcon from '../AppIcon.vue'

const props = defineProps<{
  href: string
  /** For screen readers: "opens in a new tab". */
  newTab: string
}>()
const safe = computed(() => /^https?:\/\/[^\s]+$/i.test(props.href))
</script>

<template>
  <a
    v-if="safe"
    class="ui-external-link"
    :href="href"
    :title="href"
    target="_blank"
    rel="noopener noreferrer"
    referrerpolicy="no-referrer"
  ><slot /><AppIcon
    class="ui-external-link-icon"
    name="external"
  /><span class="visually-hidden"> ({{ newTab }})</span></a>
  <span v-else><slot /></span>
</template>

<style scoped>
.ui-external-link {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  overflow-wrap: anywhere;
}

.ui-external-link-icon {
  flex: none;
  width: 0.9em;
  height: 0.9em;
}
</style>
