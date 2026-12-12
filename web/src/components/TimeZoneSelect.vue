<script setup lang="ts">
// The time zone of the times on every page (prompt 8.1): the browser's, the server's or the
// one of each host. Kept in this browser.
import { computed, useId } from 'vue'
import { useText } from '../i18n'
import { browserZone, serverZone, setZoneMode, zoneMode, zoneModes, type ZoneMode } from '../timezone'

const { t } = useText()
const id = useId()

const titles = computed<Record<ZoneMode, string>>(() => ({
  browser: t('timezone.browserTitle', { zone: browserZone() }),
  server: t('timezone.serverTitle', { zone: serverZone.value }),
  host: t('timezone.hostTitle'),
}))

function change(ev: Event) {
  setZoneMode((ev.target as HTMLSelectElement).value as ZoneMode)
}
</script>

<template>
  <div class="timezone">
    <label
      :for="id"
      class="visually-hidden"
    >{{ t('header.timezone') }}</label>
    <select
      :id="id"
      :value="zoneMode"
      :title="titles[zoneMode]"
      @change="change"
    >
      <option
        v-for="m in zoneModes"
        :key="m"
        :value="m"
        :title="titles[m]"
      >
        {{ t(`timezone.${m}`) }}
      </option>
    </select>
  </div>
</template>
