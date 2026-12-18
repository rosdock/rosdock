<script setup lang="ts">
// Icons drawn for rosdock: 24×24, stroke only, colour from the text. Always beside a text,
// never the only carrier of a meaning (prompt 9). The paths are in icons.ts.
import { paths, type IconName as Name } from '../icons'

export type IconName = Name

defineProps<{ name: IconName }>()
</script>

<template>
  <svg
    class="icon"
    viewBox="0 0 24 24"
    width="24"
    height="24"
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    focusable="false"
  ><path :d="paths[name]" /></svg>
</template>
