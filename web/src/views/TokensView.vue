<script setup lang="ts">
// Machine tokens for Ansible and monitoring (prompt 5.8): created after a reconfirmation,
// shown once, stored only as a hash; rights, scope, client ranges, expiry (D-52). An expiry
// shows its date while the days are typed; no expiry is a choice of its own with a warning,
// marked in the list, and a token unused for a long time is marked too (D-113).
import { computed, onMounted, ref, useId } from 'vue'
import { del, get, post } from '../api'
import TimeText from '../components/TimeText.vue'
import UiBadge from '../components/ui/UiBadge.vue'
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
import { errorText, formatTimeParts } from '../format'
import { useText } from '../i18n'
import { resolveZone, serverZone, zoneMode } from '../timezone'

interface Token {
  id: string
  name: string
  rights: string[]
  scope_all: boolean
  scope_sites: string[]
  scope_names: string[]
  allowed_cidrs: string[]
  /** Missing: the token never expires (D-113). */
  expires?: string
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

/** A token unused for this many days, or never used since then, is marked in the list. */
const IDLE_DAYS = 90
const DAY = 24 * 60 * 60 * 1000
function idle(x: Token): boolean {
  return Date.now() - new Date(x.last_used ?? x.created).getTime() > IDLE_DAYS * DAY
}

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
const expiry = ref<'days' | 'never'>('days')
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
  expiry.value = 'days'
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
      never_expires: expiry.value === 'never',
      expires_days: expiry.value === 'never' ? 0 : Number(days.value),
    })
    created.value = r.token
    void load()
  } catch (e) {
    formError.value = errorText(e, t, te, locale.value)
  }
}

/** The day the token will expire, while the days are typed; empty while they are not valid. */
const expiresOn = computed(() => {
  const n = Number(days.value)
  if (!Number.isInteger(n) || n < 1 || n > (data.value?.max_days ?? 365)) {
    return ''
  }
  const end = new Date(Date.now() + n * DAY).toISOString()
  const zone = resolveZone(zoneMode.value, serverZone.value, undefined)
  return t('tokens.expiresOn', { date: formatTimeParts(end, locale.value, zone.timeZone)[0] })
})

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
            <TimeText
              v-if="row.expires"
              :iso="row.expires"
            />
            <UiBadge
              v-else
              tone="warn"
              variant="plain"
              :label="t('tokens.never')"
            />
          </template>
          <template #cell-last_used="{ row }">
            <span class="tokens-used">
              <TimeText :iso="row.last_used" />
              <UiBadge
                v-if="idle(row)"
                tone="warn"
                variant="plain"
                :label="t('tokens.idle', { days: IDLE_DAYS })"
              />
            </span>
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
      <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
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
        <UiCheckGroup :label="t('tokens.validity')">
          <UiCheck
            v-model="expiry"
            type="radio"
            :name="`${id}-expiry`"
            value="days"
            :label="t('tokens.validityDays')"
          />
          <UiCheck
            v-model="expiry"
            type="radio"
            :name="`${id}-expiry`"
            value="never"
            :label="t('tokens.never')"
          />
        </UiCheckGroup>
        <UiTextField
          v-if="expiry === 'days'"
          v-model="days"
          :label="t('tokens.days', { max: data?.max_days ?? 365 })"
          :hint="expiresOn || undefined"
          type="number"
          min="1"
          :max="data?.max_days ?? 365"
          width="8rem"
          required
        />
        <UiNotice
          v-else
          tone="warn"
        >
          {{ t('tokens.neverWarning') }}
        </UiNotice>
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

.tokens-rights,
.tokens-used {
  display: inline-flex;
  flex-direction: column;
}

.tokens-used {
  align-items: flex-start;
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
