<script setup lang="ts">
// State and health of a container in a table. From 640 px on two small tiles, one
// for the state and one for the health, each with its own symbol and colour; the words are in
// the hint (UiTip). A running container without a health check has a grey second tile.
// On phones, where every row is a card with room to spare and there is no
// hover, the words stand in a badge as before. Different symbols keep the states apart without
// colour (docs/design.md).
import { computed } from 'vue'
import { liveHealth, stateTone } from '../hosts'
import { useText } from '../i18n'
import AppIcon, { type IconName } from './AppIcon.vue'
import UiBadge, { type Tone } from './ui/UiBadge.vue'
import UiTip from './ui/UiTip.vue'

const props = defineProps<{
  state: string
  health?: string
}>()

const { t, te } = useText()
const word = (group: string, v: string) => (te(`containers.${group}.${v}`) ? t(`containers.${group}.${v}`) : v)

type TileTone = 'ok' | 'warn' | 'error' | 'quiet'

const stateIcons: Record<string, IconName> = {
  running: 'ok',
  exited: 'stop',
  created: 'stop',
  paused: 'pause',
  restarting: 'refresh',
  dead: 'error',
  removing: 'minus',
}
const stateTones: Record<string, TileTone> = {
  running: 'ok',
  paused: 'warn',
  restarting: 'error',
  dead: 'error',
}
const healthIcons: Record<string, IconName> = { healthy: 'ok', unhealthy: 'rejected', starting: 'clock' }
const healthTones: Record<string, TileTone> = { healthy: 'ok', unhealthy: 'error', starting: 'warn' }

/** Only a running container has a health that holds: Docker marks a paused or stopped one unhealthy. */
const health = computed(() => liveHealth(props.state, props.health))

const tiles = computed(() => {
  const out: { key: string; icon: IconName; tone: TileTone }[] = [
    { key: 'state', icon: stateIcons[props.state] ?? 'minus', tone: stateTones[props.state] ?? 'quiet' },
  ]
  if (health.value) {
    out.push({ key: 'health', icon: healthIcons[health.value] ?? 'minus', tone: healthTones[health.value] ?? 'quiet' })
  } else if (props.state === 'running') {
    out.push({ key: 'health', icon: 'ok', tone: 'quiet' })
  }
  return out
})

/** "running, healthy": the state and, if there is one, the health. */
const text = computed(() => [word('states', props.state), health.value ? word('health', health.value) : ''].filter(Boolean).join(', '))

/** The hint of the tiles also says that a running container has no health check. */
const hint = computed(() => (props.state === 'running' && !health.value ? `${text.value}, ${t('containers.noHealth')}` : text.value))

const badgeTones: Record<ReturnType<typeof stateTone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
const badgeTone = computed(() => badgeTones[stateTone(props.state, props.health)])
</script>

<template>
  <span class="container-state">
    <span class="container-state-tiles">
      <UiTip :text="hint">
        <span
          v-for="tile in tiles"
          :key="tile.key"
          :class="['container-state-tile', `container-state-${tile.tone}`]"
        ><AppIcon :name="tile.icon" /></span>
      </UiTip>
    </span>
    <span class="container-state-words">
      <UiBadge
        :tone="badgeTone"
        :label="text"
        variant="plain"
      />
    </span>
  </span>
</template>

<style scoped>
.container-state-tiles :deep(.ui-tip) {
  gap: var(--space-1);
}

.container-state-tile {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.375rem;
  border-radius: var(--radius-sm);
}

.container-state-tile :deep(.icon) {
  width: 0.875rem;
  height: 0.875rem;
  stroke-width: 2.6;
}

.container-state-ok {
  background: var(--color-green-tint);
  color: var(--color-green-text);
}

.container-state-warn {
  background: var(--color-amber-tint);
  color: var(--color-amber-text);
}

.container-state-error {
  background: var(--color-red-tint);
  color: var(--color-red-text);
}

.container-state-quiet {
  background: var(--color-grey-tint);
  color: var(--color-grey-text);
}

.container-state-words {
  display: none;
}

@media (max-width: 639.98px) {
  .container-state-tiles {
    display: none;
  }

  .container-state-words {
    display: inline-flex;
  }
}
</style>
