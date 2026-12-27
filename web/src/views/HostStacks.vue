<script setup lang="ts">
// The stacks of a host (prompt 6.3, D-150), a tab of the host page: every Compose project with
// what runs of it, where its folder is and whether its files are the same as in rosdock's
// repository. All stacks that are not in it yet can be taken over at once (D-161), and a new one
// starts here (D-189).
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { debounce } from '../agents'
import StackScan from '../components/StackScan.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { blocked } from '../deploy'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { adoptStack, canAdopt, getStack, getStacks, proposal, stackLook, type Stack, type StacksPage } from '../stacks'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<StacksPage | null>(null)
const error = ref<unknown>(null)

async function load() {
  try {
    page.value = await getStacks(host.value)
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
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

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('stacks.name') },
  { key: 'state', label: t('stacks.state') },
  { key: 'containers', label: t('stacks.containers') },
  { key: 'dir', label: t('stacks.dir'), mono: true, wrap: true },
])
const base = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
/** Why the host takes no deploy (D-184), once it has a stack in the repository. */
const deployBlocked = computed(() => {
  const d = page.value?.deploy
  return blocked(d) && page.value?.stacks.some((s) => s.state !== 'not-in-repo') ? d : ''
})
const rowTone = (s: Stack) => (s.state === 'changed-on-host' ? 'warn' : undefined)
const key = (s: Stack) => `${s.name}/${s.dir ?? ''}`

// Taking over every stack that is not in the repository yet (D-161): each with the proposal of
// prompt 6.4, one commit each. A stack in which gitleaks finds something that looks like a
// password needs a decision on its own page, so it is skipped and named.
const notInRepo = computed(() => page.value?.stacks.filter((s) => s.state === 'not-in-repo' && !s.outside && !!s.dir) ?? [])
const confirmAll = ref<DialogHandle>()
const all = ref<{ taken: string[]; plain: string[]; decide: string[]; failed: { name: string; text: string }[] } | null>(null)
const allBusy = ref(false)
async function adoptAll() {
  if (allBusy.value) {
    return
  }
  allBusy.value = true
  const out = { taken: [] as string[], plain: [] as string[], decide: [] as string[], failed: [] as { name: string; text: string }[] }
  try {
    for (const s of notInRepo.value) {
      try {
        const one = await getStack(host.value, s.name)
        const input = proposal(one.stack, one.env_mode)
        if (!canAdopt(one.stack, one.scan) || input.paths.length === 0) {
          out.decide.push(s.name)
          continue
        }
        const res = await adoptStack(host.value, s.name, input)
        ;(res.leaks.length ? out.decide : out.taken).push(s.name)
        out.plain.push(...res.plain.map((p) => `${s.name}/${p}`))
      } catch (e) {
        out.failed.push({ name: s.name, text: errorText(e, t, te, locale.value) })
      }
    }
  } finally {
    all.value = out
    allBusy.value = false
    confirmAll.value?.close()
    void load()
  }
}
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.stacks') }}
    </h2>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiBox part>
        <p class="stacks-intro">
          {{ t('stacks.intro') }}
          <RouterLink to="/archive">
            {{ t('stacks.toArchive') }}
          </RouterLink>
        </p>
        <StackScan
          :host="host"
          :scan="page.scan"
          :stacks="page.stacks"
          @done="load"
        />
        <p class="stacks-all">
          <UiButton
            icon="plus"
            :to="`${base}/new-stack`"
          >
            {{ t('stacks.new') }}
          </UiButton>
          <UiButton
            v-if="notInRepo.length && page.scan.at && !page.scan.code"
            icon="git"
            @click="confirmAll?.open()"
          >
            {{ t('stacks.adopt.all', { count: notInRepo.length }) }}
          </UiButton>
        </p>
      </UiBox>
      <UiNotice
        v-if="deployBlocked"
        tone="info"
      >
        {{ t(`stacks.deploy.blocked.${deployBlocked}`) }}
      </UiNotice>
      <UiNotice
        v-if="all"
        :tone="all.failed.length || all.plain.length ? 'warn' : 'ok'"
        role="status"
      >
        <span class="lines">
          <span>{{ t('stacks.adopt.allDone', { count: all.taken.length }) }}</span>
          <span v-if="all.plain.length">{{ t('stacks.adopt.donePlain', { files: all.plain.join(', ') }) }}</span>
          <span v-if="all.decide.length">{{ t('stacks.adopt.allDecide', { names: all.decide.join(', ') }) }}</span>
          <span
            v-for="f in all.failed"
            :key="f.name"
          >{{ f.name }}: {{ f.text }}</span>
        </span>
      </UiNotice>
      <UiEmpty
        v-if="page.stacks.length === 0"
        icon="layers"
        :title="t('stacks.empty')"
      >
        {{ t('stacks.emptyText') }}
      </UiEmpty>
      <UiTable
        v-else
        :columns="columns"
        :rows="page.stacks"
        :row-key="key"
        :row-tone="rowTone"
        :caption="t('host.tabs.stacks')"
      >
        <template #cell-name="{ row }">
          <span class="lines">
            <span v-if="row.outside">{{ row.name }}</span>
            <RouterLink
              v-else
              :to="`${base}/stacks/${encodeURIComponent(row.name)}`"
            >
              {{ row.name }}
            </RouterLink>
            <span
              v-if="row.project"
              class="quiet"
            >{{ t('stacks.project', { project: row.project }) }}</span>
          </span>
        </template>
        <template #cell-state="{ row }">
          <UiBadge
            variant="plain"
            :tone="stackLook[row.state].tone"
            :icon="stackLook[row.state].icon"
            :label="t(`stacks.states.${row.state}`)"
          />
        </template>
        <template #cell-containers="{ row }">
          <span v-if="row.containers">{{ t('stacks.running', { running: row.running, total: row.containers }) }}</span>
          <span
            v-else
            class="quiet"
          >{{ t('stacks.noContainers') }}</span>
        </template>
        <template #cell-dir="{ row }">
          <span class="lines">
            <span>{{ row.dir ?? '–' }}</span>
            <span
              v-if="row.outside && row.dir"
              class="quiet stacks-note"
            >{{ t('stacks.outside') }}</span>
          </span>
        </template>
      </UiTable>
      <UiBox
        v-if="page.no_compose?.length"
        part
      >
        <UiDetails :summary="t('stacks.noCompose', { count: page.no_compose.length })">
          <p>{{ t('stacks.noComposeText') }}</p>
          <ul>
            <li
              v-for="c in page.no_compose"
              :key="c"
            >
              <RouterLink :to="`${base}/containers/${encodeURIComponent(c)}`">
                {{ c }}
              </RouterLink>
            </li>
          </ul>
        </UiDetails>
      </UiBox>
    </template>
    <UiDialog
      ref="confirmAll"
      :title="t('stacks.adopt.allTitle')"
      @close="confirmAll?.close()"
    >
      <p>{{ t('stacks.adopt.allText', { count: notInRepo.length, names: notInRepo.map((s) => s.name).join(', ') }) }}</p>
      <UiNotice
        v-if="page?.env_mode === 'plaintext'"
        tone="warn"
      >
        {{ t('stacks.adopt.envPlain') }}
      </UiNotice>
      <template #actions>
        <UiButton
          variant="quiet"
          @click="confirmAll?.close()"
        >
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="primary"
          icon="git"
          :busy="allBusy"
          @click="adoptAll"
        >
          {{ t('stacks.adopt.allSubmit') }}
        </UiButton>
      </template>
    </UiDialog>
  </section>
</template>

<style scoped>
.stacks-intro {
  margin: 0 0 var(--space-3);
}

.stacks-all {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin: var(--space-3) 0 0;
}

.lines {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.stacks-note {
  font-family: var(--font-sans);
}
</style>
