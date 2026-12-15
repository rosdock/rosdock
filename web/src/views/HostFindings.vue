<script setup lang="ts">
// The findings of a host (D-122): a tab of the host page, errors first, the hidden ones below.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import FindingList from '../components/FindingList.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import { on } from '../events'
import { getHostFindings, type FindingsPage } from '../findings'
import { errorText } from '../format'
import { useText } from '../i18n'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<FindingsPage | null>(null)
const error = ref<unknown>(null)

async function load() {
  const h = host.value
  try {
    const p = await getHostFindings(h)
    if (h !== host.value) {
      return // a late answer for the host shown before
    }
    page.value = p
    error.value = null
  } catch (e) {
    if (h === host.value) {
      error.value = e
    }
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('findings', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(host, () => {
  page.value = null
  void load()
})
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.findings') }}
    </h2>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <FindingList
        v-if="page.findings.length"
        :items="page.findings"
        :hidden="page.hidden"
        @changed="load"
      />
      <UiEmpty
        v-else
        icon="ok"
        :title="t('findings.noneHost')"
      >
        {{ t('findings.noneText') }}
      </UiEmpty>
      <UiBox
        v-if="page.hidden.length"
        part
        :title="t('findings.hiddenTitle')"
        :level="3"
      >
        <FindingList
          :items="page.hidden"
          :level="4"
          @changed="load"
        />
      </UiBox>
    </template>
  </section>
</template>
