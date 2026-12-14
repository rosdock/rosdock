<script setup lang="ts">
// Machine tokens for Ansible and monitoring (prompt 5.8): created after a reconfirmation,
// shown once, stored only as a hash; rights, scope, client ranges, expiry (D-52).
import { computed, onMounted, ref, useId } from 'vue'
import { del, get, post } from '../api'
import TimeText from '../components/TimeText.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiCheckGroup from '../components/ui/UiCheckGroup.vue'
import UiCode from '../components/ui/UiCode.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { splitURLs } from '../agents'
import { errorText } from '../format'
import { useText } from '../i18n'

interface Token {
  id: string
  name: string
  rights: string[]
  scope_all: boolean
  scope_sites: string[]
  scope_names: string[]
  allowed_cidrs: string[]
  expires: string
  created: string
  created_by: string
  last_used?: string
  revoked?: string
}
interface TokenList {
  tokens: Token[]
  rights: string[]
  max_days: number
  default_days: number
}

const { t, te, locale } = useText()
const id = useId()
const data = ref<TokenList | null>(null)
const error = ref<unknown>(null)
const actionError = ref('')

async function load() {
  try {
    data.value = await get<TokenList>('/api/tokens')
    error.value = null
  } catch (e) {
    error.value = e
  }
}
onMounted(load)

const active = computed(() => (data.value?.tokens ?? []).filter((x) => !x.revoked))
const revoked = computed(() => (data.value?.tokens ?? []).filter((x) => x.revoked))
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('tokens.name'), mono: true },
  { key: 'rights', label: t('tokens.rights'), mono: true },
  { key: 'scope', label: t('tokens.scope'), wrap: true },
  { key: 'expires', label: t('tokens.expires') },
  { key: 'last_used', label: t('tokens.lastUsed') },
  { key: 'revoke', label: t('tokens.revoke'), hideLabel: true },
])

function scopeText(x: Token): string {
  if (x.scope_all) {
    return t('tokens.scopeAll')
  }
  return [...x.scope_sites.map((s) => t('tokens.scopeSite', { site: s })), ...x.scope_names].join(', ')
}

async function revoke(x: Token) {
  actionError.value = ''
  try {
    await del<void>(`/api/tokens/${encodeURIComponent(x.id)}`)
    await load()
  } catch (e) {
    actionError.value = errorText(e, t, te, locale.value)
  }
}

// Creating a token.
const dialog = ref<DialogHandle>()
const name = ref('')
const rights = ref<string[]>([])
const scope = ref<'all' | 'some'>('some')
const sites = ref('')
const patterns = ref('')
const cidrs = ref('')
const days = ref('90')
const formError = ref('')
const created = ref('')

function openCreate() {
  name.value = ''
  rights.value = ['agent:read']
  scope.value = 'some'
  sites.value = ''
  patterns.value = ''
  cidrs.value = ''
  days.value = String(data.value?.default_days ?? 90)
  formError.value = ''
  created.value = ''
  dialog.value?.open()
}

async function submit() {
  formError.value = ''
  try {
    const r = await post<{ token: string }>('/api/confirm/tokens', {
      name: name.value.trim(),
      rights: rights.value,
      scope_all: scope.value === 'all',
      scope_sites: scope.value === 'all' ? [] : splitURLs(sites.value),
      scope_names: scope.value === 'all' ? [] : splitURLs(patterns.value),
      allowed_cidrs: splitURLs(cidrs.value),
      expires_days: Number(days.value),
    })
    created.value = r.token
    void load()
  } catch (e) {
    formError.value = errorText(e, t, te, locale.value)
  }
}

function close() {
  dialog.value?.close()
  created.value = ''
}
</script>

<template>
  <section class="page tokens">
    <UiPageHeader :title="t('tokens.title')">
      {{ t('tokens.intro') }}
      <template #actions>
        <UiButton
          variant="primary"
          icon="plus"
          @click="openCreate"
        >
          {{ t('tokens.create') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="actionError"
      tone="error"
      role="alert"
    >
      {{ actionError }}
    </UiNotice>
    <template v-if="data">
      <UiEmpty
        v-if="!active.length"
        icon="key"
        :title="t('tokens.emptyTitle')"
      >
        {{ t('tokens.empty') }}
      </UiEmpty>
      <UiBox
        v-else
        flush
      >
        <UiTable
          :columns="columns"
          :rows="active"
          :row-key="(x) => x.id"
          :caption="t('tokens.title')"
        >
          <template #cell-name="{ row }">
            {{ t('tokens.actor', { name: row.name }) }}
          </template>
          <template #cell-rights="{ row }">
            <span class="tokens-rights">
              <span
                v-for="r in row.rights"
                :key="r"
              >{{ r }}</span>
            </span>
          </template>
          <template #cell-scope="{ row }">
            {{ scopeText(row) }}
            <span
              v-if="row.allowed_cidrs.length"
              class="quiet"
            >· {{ t('tokens.from', { cidrs: row.allowed_cidrs.join(', ') }) }}</span>
          </template>
          <template #cell-expires="{ row }">
            <TimeText :iso="row.expires" />
          </template>
          <template #cell-last_used="{ row }">
            <TimeText :iso="row.last_used" />
          </template>
          <template #cell-revoke="{ row }">
            <UiButton
              variant="danger"
              size="sm"
              @click="revoke(row)"
            >
              {{ t('tokens.revoke') }}
            </UiButton>
          </template>
        </UiTable>
      </UiBox>
      <UiDetails
        v-if="revoked.length"
        :summary="t('tokens.revoked', { count: revoked.length })"
      >
        <ul class="tokens-revoked">
          <li
            v-for="x in revoked"
            :key="x.id"
          >
            <code>{{ t('tokens.actor', { name: x.name }) }}</code> · <TimeText :iso="x.revoked" />
          </li>
        </ul>
      </UiDetails>
    </template>

    <UiDialog
      ref="dialog"
      :title="t('tokens.create')"
      wide
      @close="close"
    >
      <div
        v-if="created"
        class="tokens-created"
      >
        <UiNotice tone="warn">
          {{ t('tokens.once') }}
        </UiNotice>
        <UiCode
          :code="created"
          :copy-label="t('tokens.copy')"
          :copied-label="t('invite.copied')"
          primary
        />
      </div>
      <form
        v-else
        :id="`${id}-form`"
        class="tokens-form"
        @submit.prevent="submit"
      >
        <UiTextField
          v-model="name"
          :label="t('tokens.name')"
          :hint="t('tokens.nameHint')"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          required
        />
        <UiCheckGroup :label="t('tokens.rights')">
          <UiCheck
            v-for="r in data?.rights ?? []"
            :key="r"
            v-model="rights"
            :value="r"
            :label="t(`tokens.right.${r.replace(':', '_')}`)"
            :hint="r"
          />
        </UiCheckGroup>
        <UiCheckGroup :label="t('tokens.scope')">
          <UiCheck
            v-model="scope"
            type="radio"
            :name="`${id}-scope`"
            value="some"
            :label="t('tokens.scopeSome')"
          />
          <UiCheck
            v-model="scope"
            type="radio"
            :name="`${id}-scope`"
            value="all"
            :label="t('tokens.scopeAll')"
          />
        </UiCheckGroup>
        <template v-if="scope === 'some'">
          <UiTextField
            v-model="sites"
            :label="t('tokens.sites')"
            autocomplete="off"
            spellcheck="false"
          />
          <UiTextField
            v-model="patterns"
            :label="t('tokens.patterns')"
            :placeholder="t('tokens.patternsPlaceholder')"
            autocomplete="off"
            spellcheck="false"
          />
        </template>
        <UiTextField
          v-model="cidrs"
          :label="t('tokens.cidrs')"
          :placeholder="t('tokens.cidrsPlaceholder')"
          autocomplete="off"
          spellcheck="false"
        />
        <UiTextField
          v-model="days"
          :label="t('tokens.days', { max: data?.max_days ?? 365 })"
          type="number"
          min="1"
          :max="data?.max_days ?? 365"
          width="8rem"
          required
        />
        <UiNotice
          v-if="formError"
          tone="error"
          role="alert"
        >
          {{ formError }}
        </UiNotice>
      </form>
      <template #actions>
        <UiButton
          v-if="created"
          variant="primary"
          @click="close"
        >
          {{ t('common.close') }}
        </UiButton>
        <template v-else>
          <UiButton
            variant="quiet"
            @click="close"
          >
            {{ t('common.cancel') }}
          </UiButton>
          <UiButton
            variant="primary"
            type="submit"
            :form="`${id}-form`"
          >
            {{ t('tokens.createSubmit') }}
          </UiButton>
        </template>
      </template>
    </UiDialog>
  </section>
</template>

<style scoped>
.tokens {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.tokens-rights {
  display: inline-flex;
  flex-direction: column;
}

.tokens-revoked {
  margin: 0;
  padding-left: var(--space-5);
}

.tokens-created,
.tokens-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
