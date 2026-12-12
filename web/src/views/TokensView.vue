<script setup lang="ts">
// Machine tokens for Ansible and monitoring (prompt 5.8): created after a reconfirmation,
// shown once, stored only as a hash; rights, scope, client ranges, expiry (D-52).
import { computed, onMounted, ref, useId } from 'vue'
import { del, get, post } from '../api'
import AppIcon from '../components/AppIcon.vue'
import TimeText from '../components/TimeText.vue'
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
const dialog = ref<HTMLDialogElement | null>(null)
const name = ref('')
const rights = ref<string[]>([])
const scope = ref<'all' | 'some'>('some')
const sites = ref('')
const patterns = ref('')
const cidrs = ref('')
const days = ref(90)
const formError = ref('')
const created = ref('')
const copied = ref(false)

function openCreate() {
  name.value = ''
  rights.value = ['agent:read']
  scope.value = 'some'
  sites.value = ''
  patterns.value = ''
  cidrs.value = ''
  days.value = data.value?.default_days ?? 90
  formError.value = ''
  created.value = ''
  copied.value = false
  dialog.value?.showModal()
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

async function copy() {
  try {
    await navigator.clipboard.writeText(created.value)
    copied.value = true
  } catch {
    copied.value = false
  }
}

function close() {
  dialog.value?.close()
  created.value = ''
}
</script>

<template>
  <section class="page">
    <div class="page-head">
      <h1>{{ t('tokens.title') }}</h1>
      <button
        type="button"
        @click="openCreate"
      >
        <AppIcon name="plus" /> {{ t('tokens.create') }}
      </button>
    </div>
    <p class="muted">
      {{ t('tokens.intro') }}
    </p>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <p
      v-if="actionError"
      class="error"
      role="alert"
    >
      {{ actionError }}
    </p>
    <template v-if="data">
      <p
        v-if="!active.length"
        class="muted"
      >
        {{ t('tokens.empty') }}
      </p>
      <table
        v-else
        class="table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('tokens.name') }}
            </th>
            <th scope="col">
              {{ t('tokens.rights') }}
            </th>
            <th scope="col">
              {{ t('tokens.scope') }}
            </th>
            <th scope="col">
              {{ t('tokens.expires') }}
            </th>
            <th scope="col">
              {{ t('tokens.lastUsed') }}
            </th>
            <th scope="col">
              <span class="visually-hidden">{{ t('tokens.revoke') }}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="x in active"
            :key="x.id"
          >
            <th
              scope="row"
              :data-label="t('tokens.name')"
            >
              <code>{{ t('tokens.actor', { name: x.name }) }}</code>
            </th>
            <td :data-label="t('tokens.rights')">
              <code
                v-for="r in x.rights"
                :key="r"
                class="block"
              >{{ r }}</code>
            </td>
            <td :data-label="t('tokens.scope')">
              {{ scopeText(x) }}
              <span
                v-if="x.allowed_cidrs.length"
                class="hint"
              > · {{ t('tokens.from', { cidrs: x.allowed_cidrs.join(', ') }) }}</span>
            </td>
            <td :data-label="t('tokens.expires')">
              <TimeText :iso="x.expires" />
            </td>
            <td :data-label="t('tokens.lastUsed')">
              <TimeText :iso="x.last_used" />
            </td>
            <td :data-label="t('tokens.revoke')">
              <button
                type="button"
                class="secondary"
                @click="revoke(x)"
              >
                {{ t('tokens.revoke') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
      <details v-if="revoked.length">
        <summary>{{ t('tokens.revoked', { count: revoked.length }) }}</summary>
        <ul>
          <li
            v-for="x in revoked"
            :key="x.id"
          >
            <code>{{ t('tokens.actor', { name: x.name }) }}</code> · <TimeText :iso="x.revoked" />
          </li>
        </ul>
      </details>
    </template>

    <dialog
      ref="dialog"
      class="dialog wide"
      :aria-labelledby="`${id}-title`"
      @cancel.prevent="close"
    >
      <h2 :id="`${id}-title`">
        {{ t('tokens.create') }}
      </h2>
      <div v-if="created">
        <p class="banner warn">
          <AppIcon name="warn" /> {{ t('tokens.once') }}
        </p>
        <code class="wrap block">{{ created }}</code>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            @click="copy"
          >
            <AppIcon name="copy" /> {{ copied ? t('invite.copied') : t('tokens.copy') }}
          </button>
          <button
            type="button"
            @click="close"
          >
            {{ t('common.close') }}
          </button>
        </div>
      </div>
      <form
        v-else
        @submit.prevent="submit"
      >
        <label :for="`${id}-name`">{{ t('tokens.name') }}</label>
        <input
          :id="`${id}-name`"
          v-model="name"
          type="text"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          required
        >
        <fieldset>
          <legend>{{ t('tokens.rights') }}</legend>
          <label
            v-for="r in data?.rights ?? []"
            :key="r"
            class="check"
          >
            <input
              v-model="rights"
              type="checkbox"
              :value="r"
            >
            <code>{{ r }}</code> – {{ t(`tokens.right.${r.replace(':', '_')}`) }}
          </label>
        </fieldset>
        <fieldset>
          <legend>{{ t('tokens.scope') }}</legend>
          <label class="check">
            <input
              v-model="scope"
              type="radio"
              value="some"
            > {{ t('tokens.scopeSome') }}
          </label>
          <label class="check">
            <input
              v-model="scope"
              type="radio"
              value="all"
            > {{ t('tokens.scopeAll') }}
          </label>
          <template v-if="scope === 'some'">
            <label :for="`${id}-sites`">{{ t('tokens.sites') }}</label>
            <input
              :id="`${id}-sites`"
              v-model="sites"
              type="text"
              autocomplete="off"
              spellcheck="false"
            >
            <label :for="`${id}-patterns`">{{ t('tokens.patterns') }}</label>
            <input
              :id="`${id}-patterns`"
              v-model="patterns"
              type="text"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('tokens.patternsPlaceholder')"
            >
          </template>
        </fieldset>
        <label :for="`${id}-cidrs`">{{ t('tokens.cidrs') }}</label>
        <input
          :id="`${id}-cidrs`"
          v-model="cidrs"
          type="text"
          autocomplete="off"
          spellcheck="false"
          :placeholder="t('tokens.cidrsPlaceholder')"
        >
        <label :for="`${id}-days`">{{ t('tokens.days', { max: data?.max_days ?? 365 }) }}</label>
        <input
          :id="`${id}-days`"
          v-model.number="days"
          type="number"
          min="1"
          :max="data?.max_days ?? 365"
          required
        >
        <p
          v-if="formError"
          class="error"
          role="alert"
        >
          {{ formError }}
        </p>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            @click="close"
          >
            {{ t('common.cancel') }}
          </button>
          <button type="submit">
            {{ t('tokens.createSubmit') }}
          </button>
        </div>
      </form>
    </dialog>
  </section>
</template>
