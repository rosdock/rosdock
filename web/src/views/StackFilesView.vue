<script setup lang="ts">
// The editor of a stack (B2.3, prompt 6.5, D-188): the files of the stack in the repository,
// opened one at a time and saved together in one commit. The server saves only what nobody changed
// since it was read (a conflict shows both versions), what gitleaks finds nothing in or what has a
// reason, and what the host checked with docker compose config (D-183). A file with passwords is
// never shown here; it has a page of its own. A deleted file can be restored.
// The same page edits an entry of the archive (D-189): without the check of a host, as the stack
// runs nowhere, without deploying, and a finding of gitleaks cannot be saved with a reason there.
// And it holds the files of a new stack (D-189) while they are only on the page: saving checks
// them on the host and creates the stack, asking for the values its .env still needs.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import { debounce, formatBytes } from '../agents'
import { ApiError } from '../api'
import StackDeploy from '../components/StackDeploy.vue'
import StackValues from '../components/StackValues.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCodeEditor from '../components/ui/UiCodeEditor.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextDiff from '../components/ui/UiTextDiff.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { blocked, type DeployState } from '../deploy'
import {
  diffText, getFile, getStackFiles, languageOf, own, restoreFile, saveFiles, saveInput, saved,
  type Conflict, type DeletedFile, type EditorFile, type Leak, type OpenFile, type SaveInput, type SaveResult, type StackFiles,
} from '../editor'
import { on } from '../events'
import { errorText, formatTime } from '../format'
import { useText } from '../i18n'
import { createStack, draftOf, dropDraft, putConnect, putDraft, stackNameWhy, stackTaken, valueWhy, type CreateResult, type Draft, type PlanNote } from '../newstack'
import { archivePath, getArchiveFile, getArchiveFiles, restoreArchived, saveArchived } from '../remove'
import { MORE, UNCHECKED, getStack, getStacks, type StackPage } from '../stacks'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const host = computed(() => String(route.params.host ?? ''))
/** archive is true for an entry of the archive, at /archive/:host/:name/files. */
const archive = computed(() => route.name === 'archive-files')
/** fresh is true for a new stack, at /hosts/:host/new-stack/:stack: its files wait in the page. */
const fresh = computed(() => route.name === 'new-stack-files')
const name = computed(() => String((archive.value ? route.params.name : route.params.stack) ?? ''))
/** The routes of the files: those of a stack, or those of an entry of the archive. */
const api = computed(() => archive.value
  ? {
      files: () => getArchiveFiles(host.value, name.value),
      file: (p: string) => getArchiveFile(host.value, name.value, p),
      save: (input: SaveInput) => saveArchived(host.value, name.value, input),
      restore: (p: string) => restoreArchived(host.value, name.value, p),
    }
  : {
      files: () => getStackFiles(host.value, name.value),
      file: (p: string) => getFile(host.value, name.value, p),
      save: (input: SaveInput) => saveFiles(host.value, name.value, input),
      restore: (p: string, why?: Record<string, string>) => restoreFile(host.value, name.value, p, why),
    })

const list = ref<StackFiles | null>(null)
const stack = ref<StackPage | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
/** The new stack whose files wait here; lost when the page was loaded again, as they were only in
 *  it. */
const draft = ref<Draft | null>(null)
/** The files of a new stack are not here (any more): '' while they are, 'gone' without them,
 *  'created' when the repository has the stack already, such as after going back. */
const lost = ref<'' | 'gone' | 'created'>('')
/** Whether the host of a new stack takes a deploy (D-184). */
const hostDeploy = ref<DeployState | undefined>()

/** Counts the stacks and entries shown, so that an answer for an earlier one lands nowhere. */
let shown = 0

/** loadFresh opens the files of a new stack once, and asks whether its host takes a deploy. */
async function loadFresh() {
  const d = draftOf(host.value, name.value)
  const mine = shown
  if (!d) {
    if (list.value) {
      return
    }
    lost.value = 'gone'
    try {
      if ((await stackTaken(host.value, name.value)) === 'repo' && mine === shown) {
        lost.value = 'created'
      }
    } catch {
      // Then only the files are said to be gone.
    }
    return
  }
  if (!list.value) {
    draft.value = d
    list.value = { commit: '', files: [], deleted: [] }
    files.value = Object.fromEntries(d.files.map((f) => [f.path, { path: f.path, oid: '', read: '', text: f.content }]))
    current.value = (d.files.find((f) => /^(docker-)?compose\.ya?ml$/.test(f.path)) ?? d.files[0])?.path ?? ''
    needed.value = d.needed ?? []
    values.value = d.values ?? {}
  }
  try {
    const page = await getStacks(host.value)
    if (mine === shown) {
      hostDeploy.value = page.deploy
    }
  } catch {
    // Without the answer the page only offers no deploying.
  }
}

async function load() {
  if (fresh.value) {
    return loadFresh()
  }
  const mine = shown
  try {
    const [files, page] = await Promise.all([api.value.files(), archive.value ? null : getStack(host.value, name.value)])
    if (mine !== shown) {
      return
    }
    list.value = files
    stack.value = page
    error.value = null
    missing.value = false
  } catch (e) {
    if (mine === shown) {
      missing.value = e instanceof ApiError && e.status === 404
      error.value = e
    }
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('repo', later)
  window.addEventListener('beforeunload', unsaved)
})
onBeforeUnmount(() => {
  // An answer that comes after the page was left lands nowhere, and leads nowhere.
  shown++
  off?.()
  window.removeEventListener('beforeunload', unsaved)
})
watch([host, name, archive, fresh], () => {
  shown++
  list.value = null
  stack.value = null
  files.value = {}
  current.value = ''
  draft.value = null
  lost.value = ''
  hostDeploy.value = undefined
  needed.value = []
  values.value = {}
  clearResult()
  void load()
})

// The files opened, by path: what was read and what is typed. Saving sends those that differ.
const files = ref<Record<string, OpenFile>>({})
const current = ref('')
const opening = ref('')
const openError = ref('')
/** fileAt is the file opened at a path; a path such as constructor is no property of every object. */
const fileAt = (p: string) => own(files.value, p)
const open = computed(() => (current.value ? fileAt(current.value) : undefined))
const changed = (f: OpenFile) => !!f.deleted || !f.oid || f.text !== f.read
const pending = computed(() => Object.values(files.value).filter(changed))
const dirty = computed(() => pending.value.length > 0)

/** state names what happens to a file of the list when saving. */
function stateOf(f: EditorFile): 'deleting' | 'changed' | 'new' | '' {
  const o = fileAt(f.path)
  if (!o) {
    return ''
  }
  if (o.deleted) {
    return 'deleting'
  }
  if (!o.oid) {
    return 'new'
  }
  return o.text !== o.read ? 'changed' : ''
}
const added = computed(() => Object.values(files.value).filter((f) => !f.oid && !f.deleted))
/** rows are the files of the list and the new ones not saved yet, by their path, so a new file
 *  closed can be opened again. */
const rows = computed<EditorFile[]>(() => {
  const known = new Set(list.value?.files.map((f) => f.path))
  const fresh = added.value
    .filter((f) => !known.has(f.path))
    .map((f) => ({ path: f.path, size: new TextEncoder().encode(f.text).length, editable: true }))
  return [...(list.value?.files ?? []), ...fresh].sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0))
})

async function openFile(path: string) {
  openError.value = ''
  if (fileAt(path) && !fileAt(path)!.deleted) {
    current.value = path
    return
  }
  opening.value = path
  const mine = shown
  try {
    const c = await api.value.file(path)
    if (mine !== shown) {
      return
    }
    files.value = { ...files.value, [path]: { path, oid: c.oid, read: c.content, text: c.content } }
    current.value = path
  } catch (e) {
    if (mine === shown) {
      openError.value = errorText(e, t, te, locale.value)
    }
  } finally {
    opening.value = ''
  }
}

function deleteFile(f: EditorFile) {
  if (!f.oid) {
    return
  }
  files.value = { ...files.value, [f.path]: { path: f.path, oid: f.oid, read: '', text: '', deleted: true } }
  if (current.value === f.path) {
    current.value = ''
  }
}

/** undo forgets what was typed in the file, or that it is to be deleted. */
function undo(path: string) {
  const next = { ...files.value }
  delete next[path]
  files.value = next
  if (current.value === path) {
    current.value = ''
  }
}

function discardAll() {
  files.value = {}
  current.value = ''
  clearResult()
}

// A new file: a path in the folder of the stack; the server says whether it takes the name.
const newDialog = ref<DialogHandle>()
const newPath = ref('')
const newError = ref('')
function startNew() {
  newPath.value = ''
  newError.value = ''
  newDialog.value?.open()
}
function addNew() {
  const p = newPath.value.trim().replace(/^\.?\/+/, '')
  if (!p || p.endsWith('/') || p.split('/').some((s) => s === '' || s === '.' || s === '..')) {
    newError.value = t('editor.new.form')
    return
  }
  if (fileAt(p) || list.value?.files.some((f) => f.path === p)) {
    newError.value = t('editor.new.exists')
    return
  }
  files.value = { ...files.value, [p]: { path: p, oid: '', read: '', text: '' } }
  current.value = p
  newDialog.value?.close()
}

// Another name for a new stack, such as when the host has the name meanwhile: the files go with
// it as typed, and the values given.
const renameDialog = ref<DialogHandle>()
const renameTo = ref('')
const renameError = ref('')
const renaming = ref(false)
/** The networks were planned for the name: the names of the hub networks and the number carry
 *  it, so another name would join the networks meant for a stack of this one (D-95). */
const plannedFor = computed(() => (draft.value?.nets?.changes ?? []).some((n) => n.code === 'net.joined'))
function startRename() {
  renameTo.value = name.value
  renameError.value = ''
  renameDialog.value?.open()
}
async function rename() {
  const to = renameTo.value
  const why = stackNameWhy(to)
  if (why) {
    renameError.value = t(`stackName.why.${why}`)
    return
  }
  if (renaming.value || !draft.value) {
    return
  }
  if (plannedFor.value && to !== name.value) {
    renameError.value = t('newStack.rename.planned', { stack: name.value })
    return
  }
  renaming.value = true
  renameError.value = ''
  const mine = shown
  try {
    const at = to === name.value ? '' : await stackTaken(host.value, to)
    if (mine !== shown) {
      return
    }
    if (at) {
      renameError.value = t(`newStack.taken.${at}`)
      return
    }
    putDraft({
      ...draft.value, stack: to, needed: needed.value, values: values.value,
      files: pending.value.filter((f) => !f.deleted).map((f) => ({ path: f.path, content: f.text })),
    })
    renameDialog.value?.close()
    if (to !== name.value) {
      files.value = {}
      await router.replace({ name: 'new-stack-files', params: { host: host.value, stack: to } })
    }
  } catch (e) {
    if (mine === shown) {
      renameError.value = errorText(e, t, te, locale.value)
    }
  } finally {
    renaming.value = false
  }
}

// Saving and what came of it.
const busy = ref(false)
const result = ref<SaveResult | null>(null)
const failure = ref('')
/** A conflict with what the repository has now; missing says why that cannot be shown:
 *  gone (deleted there), secret (it holds passwords now), refused (no text the editor takes) or
 *  unread (reading failed, to try again). Only gone may be overwritten by what was typed. */
type Missing = '' | 'gone' | 'secret' | 'refused' | 'unread'
const conflicts = ref<{ c: Conflict; theirs: string | null; missing: Missing }[]>([])
/** The texts the findings of gitleaks were found in: a reason covers only them. */
const leakSeen = ref(new Map<string, string>())
const leaks = ref<Leak[]>([])
const reasons = ref<Record<string, string>>({})
/** The deleted file whose restoring found something gitleaks takes for a password. */
const restoring = ref('')

function clearResult() {
  result.value = null
  failure.value = ''
  conflicts.value = []
  leaks.value = []
  reasons.value = {}
  restoring.value = ''
}

const leakFiles = computed(() => [...new Set(leaks.value.map((l) => l.path))])
const linesOf = (p: string) => leaks.value.filter((l) => l.path === p)
const leakText = (l: Leak) =>
  l.rule === UNCHECKED ? t('stacks.adopt.unchecked') : l.rule === MORE ? t('stacks.adopt.moreLeaks') : t('stacks.adopt.leakLine', { line: l.line, rule: l.rule })

/** The files of a new stack cannot change while it is created: it leaves the page then. */
const locked = computed(() => fresh.value && busy.value)

const deployer = ref<InstanceType<typeof StackDeploy>>()
const deployable = computed(() => {
  const d = fresh.value ? hostDeploy.value : stack.value?.deploy
  return !!d && !blocked(d)
})

// The values the .env of a new stack still needs: the server names them, the fields keep them.
const needed = ref<string[]>([])
const values = ref<Record<string, string>>({})
const fields = ref<InstanceType<typeof StackValues>>()

/** given are the values typed for the names asked for: an empty field sends nothing, and the
 *  server asks again for what is still missing. */
const given = (): Record<string, string> => Object.fromEntries(needed.value.map((n) => [n, values.value[n] ?? '']).filter(([, v]) => v !== ''))

/** create sends the files of the new stack, as typed, with the values given. */
function create(why: Record<string, string>): Promise<CreateResult> {
  const v = given()
  return createStack(host.value, name.value, {
    files: pending.value.filter((f) => !f.deleted).map((f) => ({ path: f.path, oid: '', content: f.text })),
    ...(Object.keys(v).length ? { values: v } : {}),
    ...(Object.keys(why).length ? { reasons: why } : {}),
    source: draft.value!.source,
    ...copyOf(),
  })
}

/** copyOf names the stack a copy was made of, for the names it moved into its .env (D-165).
 *  A host name holds no slash, so the first one ends it. */
function copyOf(): { from?: { host: string; stack: string } } {
  const d = draft.value!
  const at = d.from?.indexOf('/') ?? -1
  return d.source === 'copy' && at > 0 ? { from: { host: d.from!.slice(0, at), stack: d.from!.slice(at + 1) } } : {}
}

/** netText is a change or warning of planning the networks, in the words of the page. */
const netText = (n: PlanNote) => t(`newStack.nets.notes.${n.code.replaceAll('.', '_')}`, n.params ?? {})

/** created leaves for the page of the new stack, which says that it does not run yet and, if
 *  asked, opens deploying. */
async function created(deployAfter: boolean) {
  files.value = {}
  current.value = ''
  // The commands for the hubs go to the page of the stack, which shows them once (D-95).
  putConnect(host.value, name.value, draft.value?.nets?.connect ?? [])
  dropDraft()
  const query = deployAfter && deployable.value ? { created: '1', deploy: '1' } : { created: '1' }
  await router.push({ name: 'stack', params: { host: host.value, stack: name.value }, query })
}

async function save(deployAfter = false) {
  if (busy.value || !list.value || !dirty.value) {
    return
  }
  // A file changed since its findings is checked again; a reason given covers only what was shown.
  // The archive takes no reason: a finding has to go from the file.
  const unchanged = (p: string) => fileAt(p)?.text === leakSeen.value.get(p)
  const missingReason = archive.value
    ? undefined
    : leakFiles.value.find((p) => unchanged(p) && !(own(reasons.value, p) ?? '').trim() && fileAt(p) && changed(fileAt(p)!))
  if (missingReason) {
    failure.value = t('editor.leaks.reasonMissing', { path: missingReason })
    return
  }
  if (fresh.value && Object.values(given()).some((v) => valueWhy(v) !== '')) {
    failure.value = t('newStack.valuesFirst')
    void fields.value?.focusFirst()
    return
  }
  busy.value = true
  const why = archive.value ? {} : Object.fromEntries(Object.entries(reasons.value).filter(([p]) => unchanged(p)))
  // What is sent, by path: typing on while saving runs stays a change not saved.
  const sent = new Map(pending.value.map((f) => [f.path, f.text]))
  clearResult()
  const mine = shown
  try {
    const res = fresh.value ? await create(why) : await api.value.save(saveInput(list.value.commit, pending.value, why))
    if (mine !== shown) {
      return
    }
    await settle(res, why, sent)
    if (fresh.value) {
      await afterCreate(res as CreateResult, deployAfter)
    } else if (saved(res)) {
      await afterSave(res, sent)
      if (deployAfter && deployable.value) {
        deployer.value?.open()
      }
    }
  } catch (e) {
    if (mine === shown) {
      failure.value = errorText(e, t, te, locale.value)
    }
  } finally {
    busy.value = false
  }
}

/** afterCreate asks for the values still needed, or leaves for the new stack once it is saved. */
async function afterCreate(res: CreateResult, deployAfter: boolean) {
  if (res.missing?.length) {
    // The server names only what is still missing: the names asked before stay with their
    // values, as the files may have changed in between.
    // A name asked before without a value is no longer needed unless the server names it again.
    needed.value = [...new Set([...needed.value.filter((n) => own(values.value, n)), ...res.missing])]
    await nextTick()
    void fields.value?.focusFirst()
    return
  }
  if (saved(res)) {
    await created(deployAfter)
  }
}

/** settle shows what saving or restoring said, and what the person may do next. */
async function settle(res: SaveResult, why: Record<string, string>, sent = new Map<string, string>()) {
  result.value = res
  leaks.value = res.leaks
  reasons.value = Object.fromEntries(leakFiles.value.map((p) => [p, own(why, p) ?? '']))
  leakSeen.value = new Map(leakFiles.value.map((p) => [p, sent.get(p) ?? fileAt(p)?.text ?? '']))
  if (res.conflicts.length) {
    // What the repository has now, beside what was typed; read for the page still shown.
    const mine = shown
    const read = await Promise.all(res.conflicts.map((c) => theirsOf(c)))
    if (mine === shown) {
      conflicts.value = read
    }
  }
}

/** theirsOf reads what the repository has now at the path of a conflict. */
async function theirsOf(c: Conflict): Promise<{ c: Conflict; theirs: string | null; missing: Missing }> {
  if (!c.oid) {
    return { c, theirs: null, missing: 'gone' }
  }
  try {
    return { c, theirs: (await api.value.file(c.path)).content, missing: '' }
  } catch (e) {
    if (e instanceof ApiError && e.code === 'editor.refused') {
      return { c, theirs: null, missing: e.params.why === 'secret' ? 'secret' : 'refused' }
    }
    return { c, theirs: null, missing: 'unread' }
  }
}

/** readAgain tries once more to read what the repository has now. */
async function readAgain(c: Conflict) {
  const mine = shown
  const x = await theirsOf(c)
  if (mine !== shown) {
    return
  }
  conflicts.value = conflicts.value.map((y) => (y.c.path === c.path ? x : y))
}

/** afterSave takes what was sent as the state read, with the object the commit holds for it: never
 *  one of a list read later, which may hold a change of someone else already. The files stay
 *  open; what was typed while saving ran stays a change. */
async function afterSave(res: SaveResult, sent: Map<string, string>) {
  await load()
  const next: Record<string, OpenFile> = {}
  for (const f of Object.values(files.value)) {
    if (f.deleted && res.deleted.includes(f.path)) {
      continue
    }
    const oid = own(res.objects ?? {}, f.path)
    const text = sent.get(f.path)
    if (oid && text !== undefined && res.saved.includes(f.path)) {
      next[f.path] = { path: f.path, oid, read: text, text: f.text }
    } else {
      next[f.path] = f
    }
  }
  files.value = next
  if (current.value && !next[current.value]) {
    current.value = ''
  }
}

/** keepMine saves what was typed over what the repository has now, at the next saving. */
function keepMine(c: Conflict) {
  const f = fileAt(c.path)
  if (!f) {
    return
  }
  files.value = { ...files.value, [c.path]: { ...f, oid: c.oid ?? '', read: f.deleted ? '' : (conflicts.value.find((x) => x.c.path === c.path)?.theirs ?? '') } }
  conflicts.value = conflicts.value.filter((x) => x.c.path !== c.path)
}
/** takeTheirs drops what was typed and opens what the repository has now. */
function takeTheirs(c: Conflict) {
  const theirs = conflicts.value.find((x) => x.c.path === c.path)?.theirs
  if (theirs != null && c.oid) {
    files.value = { ...files.value, [c.path]: { path: c.path, oid: c.oid, read: theirs, text: theirs } }
  } else {
    undo(c.path)
  }
  conflicts.value = conflicts.value.filter((x) => x.c.path !== c.path)
}

async function restore(d: DeletedFile) {
  if (busy.value) {
    return
  }
  const reason = restoring.value === d.path ? (own(reasons.value, d.path) ?? '').trim() : ''
  if (restoring.value === d.path && !reason) {
    failure.value = t('editor.leaks.reasonMissing', { path: d.path })
    return
  }
  busy.value = true
  clearResult()
  const mine = shown
  try {
    const why = reason ? { [d.path]: reason } : undefined
    const res = await api.value.restore(d.path, why)
    if (mine !== shown) {
      return
    }
    if (archive.value && res.leaks.length && !saved(res)) {
      // The archive takes no reason, and a deleted file cannot be changed: it stays deleted.
      failure.value = t('editor.deleted.archiveLeak', { path: d.path })
      return
    }
    await settle(res, why ?? {})
    if (res.leaks.length && !saved(res)) {
      restoring.value = d.path
    }
    if (saved(res)) {
      await load()
    }
  } catch (e) {
    if (mine === shown) {
      failure.value = errorText(e, t, te, locale.value)
    }
  } finally {
    busy.value = false
  }
}

// Leaving with changes not saved asks first.
function unsaved(e: BeforeUnloadEvent) {
  if (dirty.value) {
    e.preventDefault()
  }
}
function leaving() {
  if (dirty.value && !window.confirm(t(fresh.value ? 'newStack.leave' : 'editor.leave'))) {
    return false
  }
  // The files of a new stack left behind are gone: they were only on the page. Those that went
  // with another name stay, for the page of that name.
  if (fresh.value && draftOf(host.value, name.value)) {
    dropDraft()
  }
}
onBeforeRouteLeave(leaving)
// Another stack or entry on the same page, by a typed address or the history.
onBeforeRouteUpdate(leaving)

const base = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
const stackLink = computed(() => `${base.value}/stacks/${encodeURIComponent(name.value)}`)
const path = computed(() => fresh.value ? [
  { label: t('nav.hosts'), to: '/hosts' },
  { label: host.value, to: base.value },
  { label: t('host.tabs.stacks'), to: `${base.value}/stacks` },
  { label: t('newStack.crumb'), to: `${base.value}/new-stack` },
  { label: name.value },
] : archive.value ? [
  { label: t('archive.title'), to: '/archive' },
  { label: name.value, to: archivePath(host.value, name.value) },
  { label: t('editor.crumb') },
] : [
  { label: t('nav.hosts'), to: '/hosts' },
  { label: host.value, to: base.value },
  { label: t('host.tabs.stacks'), to: `${base.value}/stacks` },
  { label: name.value, to: stackLink.value },
  { label: t('editor.crumb') },
])

const columns = computed<Column[]>(() => [
  { key: 'path', label: t('stacks.file'), mono: true, wrap: true },
  { key: 'state', label: t('editor.state') },
  { key: 'size', label: t('stacks.size'), align: 'end', mono: true },
  { key: 'actions', label: t('stacks.adopt.actions'), hideLabel: true, action: true },
])
const deletedColumns = computed<Column[]>(() => [
  { key: 'path', label: t('stacks.file'), mono: true, wrap: true },
  { key: 'at', label: t('editor.deleted.at') },
  { key: 'actions', label: t('stacks.adopt.actions'), hideLabel: true, action: true },
])
const rowTone = (f: EditorFile) => (stateOf(f) === 'deleting' ? 'warn' : undefined)
const hasSecret = computed(() => list.value?.files.some((f) => f.why === 'secret'))
const savedText = computed(() => {
  const r = result.value
  if (!r?.commit) {
    return ''
  }
  return t(archive.value ? 'editor.archiveSaved' : 'editor.saved', { saved: r.saved.length, deleted: r.deleted.length })
})
</script>

<template>
  <section class="page stack-files">
    <UiPageHeader
      :title="fresh ? t('newStack.editorTitle', { stack: name }) : t('editor.title', { stack: name })"
      variant="detail"
      icon="edit"
      :path="path"
    >
      <template #actions>
        <UiButton
          v-if="list && fresh"
          icon="edit"
          :disabled="busy"
          @click="startRename"
        >
          {{ t('newStack.rename.button') }}
        </UiButton>
        <UiButton
          v-if="list"
          icon="plus"
          :disabled="locked"
          @click="startNew"
        >
          {{ t('editor.new.button') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t(archive ? 'errors.archive.not_found' : 'editor.missing') : errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="lost === 'created'"
      tone="info"
      role="status"
    >
      {{ t('newStack.lostCreated', { stack: name }) }}
      <RouterLink :to="stackLink">
        {{ t('newStack.toStack') }}
      </RouterLink>
    </UiNotice>
    <UiNotice
      v-else-if="lost"
      tone="warn"
      role="alert"
    >
      {{ t('newStack.lost') }}
      <RouterLink :to="`${base}/new-stack`">
        {{ t('newStack.again') }}
      </RouterLink>
    </UiNotice>
    <template v-if="list">
      <UiNotice
        v-if="fresh && draft?.nets?.warnings.length"
        tone="warn"
      >
        <span class="lines">
          <span
            v-for="(n, i) in draft.nets.warnings"
            :key="`warn-${i}`"
          >{{ netText(n) }}</span>
        </span>
      </UiNotice>
      <UiNotice tone="info">
        <span
          v-if="fresh && draft"
          class="lines"
        >
          <span>{{ t('newStack.editorIntro', { host }) }}</span>
          <span v-if="draft.from">{{ t(`newStack.from.${draft.source}`, { from: draft.from }) }}</span>
          <span v-if="draft.skipped.length">{{ t('newStack.skipped', { files: draft.skipped.join(', ') }) }}</span>
          <span v-if="draft.truncated">{{ t('newStack.truncated') }}</span>
          <span
            v-for="(n, i) in draft.nets?.changes ?? []"
            :key="`net-${i}`"
          >{{ netText(n) }}</span>
          <span v-if="draft.nets?.connect.length">{{ t('newStack.nets.connectLater') }}</span>
        </span>
        <template v-else>
          {{ archive ? t('editor.archiveIntro') : t('editor.intro') }}
        </template>
      </UiNotice>
      <UiBox
        flush
        :title="t('stacks.files')"
      >
        <UiTable
          :columns="columns"
          :rows="rows"
          :row-key="(f) => f.path"
          :row-tone="rowTone"
          :caption="t('stacks.files')"
        >
          <template #cell-state="{ row }">
            <span class="lines">
              <UiBadge
                v-if="stateOf(row) === 'deleting'"
                variant="plain"
                tone="warn"
                icon="trash"
                :label="t('editor.states.deleting')"
              />
              <UiBadge
                v-else-if="stateOf(row) === 'new'"
                variant="plain"
                tone="info"
                icon="file"
                :label="t('editor.states.new')"
              />
              <UiBadge
                v-else-if="stateOf(row) === 'changed'"
                variant="plain"
                tone="info"
                icon="edit"
                :label="t('editor.states.changed')"
              />
              <span
                v-else-if="!row.editable && row.why"
                class="quiet"
              >{{ archive && row.why === 'secret' ? t('editor.archiveSecretWhy') : t(`editor.why.${row.why}`) }}</span>
              <span
                v-if="row.settings"
                class="quiet"
              >{{ t('editor.settingsFile') }}</span>
              <span
                v-if="row.executable"
                class="quiet"
              >{{ t('editor.executable') }}</span>
            </span>
          </template>
          <template #cell-size="{ row }">
            {{ formatBytes(row.size, locale) }}
          </template>
          <template #cell-actions="{ row }">
            <span class="stack-files-actions">
              <template v-if="stateOf(row) === 'deleting'">
                <UiButton
                  size="sm"
                  icon="history"
                  @click="undo(row.path)"
                >
                  {{ t('editor.keep') }}
                </UiButton>
              </template>
              <template v-else-if="row.editable">
                <UiButton
                  size="sm"
                  icon="edit"
                  :busy="opening === row.path"
                  :disabled="current === row.path"
                  @click="openFile(row.path)"
                >
                  {{ t('editor.open') }}
                </UiButton>
                <UiButton
                  v-if="stateOf(row) === 'new'"
                  size="sm"
                  variant="quiet"
                  icon="history"
                  :disabled="locked"
                  @click="undo(row.path)"
                >
                  {{ t('editor.drop') }}
                </UiButton>
                <UiButton
                  v-else
                  size="sm"
                  variant="quiet"
                  icon="trash"
                  @click="deleteFile(row)"
                >
                  {{ t('editor.delete') }}
                </UiButton>
              </template>
            </span>
          </template>
        </UiTable>
        <UiBox
          v-if="hasSecret || list.truncated"
          part
        >
          <p
            v-if="hasSecret"
            class="quiet stack-files-note"
          >
            {{ archive ? t('editor.archiveSecretHint') : t('editor.secretHint') }}
          </p>
          <p
            v-if="list.truncated"
            class="quiet stack-files-note"
          >
            {{ t('editor.truncated') }}
          </p>
        </UiBox>
      </UiBox>
      <UiNotice
        v-if="openError"
        tone="error"
        role="alert"
      >
        {{ openError }}
      </UiNotice>
      <UiBox
        v-if="open"
        :title="open.path"
        :meta="open.oid ? undefined : t('editor.states.new')"
      >
        <template #actions>
          <UiButton
            v-if="changed(open)"
            size="sm"
            variant="quiet"
            icon="history"
            :disabled="locked"
            @click="undo(open.path)"
          >
            {{ open.oid ? t('editor.undo') : t('editor.drop') }}
          </UiButton>
          <UiButton
            size="sm"
            variant="quiet"
            icon="close"
            @click="current = ''"
          >
            {{ t('editor.close') }}
          </UiButton>
        </template>
        <UiCodeEditor
          :key="open.path"
          v-model="open.text"
          :label="t('editor.textOf', { path: open.path })"
          :language="languageOf(open.path)"
          :readonly="locked"
        />
      </UiBox>
      <UiEmpty
        v-else-if="!dirty"
        icon="file"
        :title="t('editor.none')"
        :level="2"
      />

      <UiNotice
        v-if="savedText"
        tone="ok"
        role="status"
      >
        <span class="lines">
          <span>{{ savedText }}</span>
          <span v-if="result!.hidden.length">{{ t('editor.savedHidden', { files: result!.hidden.join(', ') }) }}</span>
        </span>
      </UiNotice>
      <UiNotice
        v-if="result?.unchanged"
        tone="info"
        role="status"
      >
        {{ t('editor.unchanged') }}
      </UiNotice>
      <UiNotice
        v-if="result && !result.commit && (result.error || result.error_hidden)"
        tone="error"
        role="alert"
        :title="t('editor.composeTitle')"
      >
        <span class="lines">
          <span>{{ result.error_hidden ? t('editor.composeHidden') : t('editor.composeText') }}</span>
          <code
            v-if="result.error"
            class="stack-files-error"
          >{{ result.error }}</code>
        </span>
      </UiNotice>
      <UiNotice
        v-if="failure"
        tone="error"
        role="alert"
      >
        {{ failure }}
      </UiNotice>

      <UiBox
        v-if="conflicts.length"
        :title="t('editor.conflicts.title')"
      >
        <template #intro>
          {{ t('editor.conflicts.intro') }}
        </template>
        <div
          v-for="x in conflicts"
          :key="x.c.path"
          class="stack-files-conflict"
        >
          <h3 class="stack-files-path">
            {{ x.c.path }}
          </h3>
          <p v-if="x.theirs == null">
            {{ t(`editor.conflicts.${x.missing || 'gone'}`) }}
          </p>
          <UiTextDiff
            v-else-if="fileAt(x.c.path) && !fileAt(x.c.path)!.deleted"
            :diff="diffText(x.theirs, fileAt(x.c.path)!.text)"
            :name="x.c.path"
            :old-label="t('editor.conflicts.theirs')"
            :new-label="t('editor.conflicts.mine')"
          />
          <p v-else>
            {{ t('editor.conflicts.changedDeleted') }}
          </p>
          <span class="stack-files-actions">
            <UiButton
              v-if="x.missing === 'unread'"
              size="sm"
              icon="refresh"
              @click="readAgain(x.c)"
            >
              {{ t('editor.conflicts.readAgain') }}
            </UiButton>
            <UiButton
              v-if="x.missing === '' || x.missing === 'gone'"
              size="sm"
              icon="edit"
              @click="keepMine(x.c)"
            >
              {{ x.c.oid ? t('editor.conflicts.keepMine') : t('editor.conflicts.keepNew') }}
            </UiButton>
            <UiButton
              size="sm"
              icon="download"
              @click="takeTheirs(x.c)"
            >
              {{ x.c.oid && x.theirs != null ? t('editor.conflicts.takeTheirs') : t('editor.conflicts.dropMine') }}
            </UiButton>
          </span>
        </div>
      </UiBox>

      <UiBox
        v-if="leakFiles.length"
        :title="t('editor.leaks.title')"
      >
        <template #intro>
          {{ archive ? t('editor.leaks.archiveIntro') : t('editor.leaks.intro') }}
        </template>
        <div
          v-for="p in leakFiles"
          :key="p"
          class="stack-files-conflict"
        >
          <h3 class="stack-files-path">
            {{ p }}
          </h3>
          <ul class="stack-files-lines">
            <li
              v-for="l in linesOf(p)"
              :key="`${l.line}-${l.rule}`"
            >
              {{ leakText(l) }}
            </li>
          </ul>
          <UiTextArea
            v-if="!archive"
            v-model="reasons[p]"
            :label="t('stacks.adopt.reason', { path: p })"
            :hint="t('editor.leaks.reasonHint')"
            maxlength="500"
          />
        </div>
      </UiBox>

      <UiBox
        v-if="list.deleted.length"
        flush
        :title="t('editor.deleted.title')"
      >
        <UiTable
          :columns="deletedColumns"
          :rows="list.deleted"
          :row-key="(d) => d.path"
          :caption="t('editor.deleted.title')"
        >
          <template #cell-at="{ row }">
            {{ formatTime(row.at, locale) }}
          </template>
          <template #cell-actions="{ row }">
            <UiButton
              size="sm"
              icon="history"
              :busy="busy && restoring === row.path"
              :disabled="busy || dirty"
              @click="restore(row)"
            >
              {{ restoring === row.path ? t('editor.deleted.restoreWith') : t('editor.deleted.restore') }}
            </UiButton>
          </template>
        </UiTable>
        <UiBox
          v-if="dirty"
          part
        >
          <p class="quiet stack-files-note">
            {{ t('editor.deleted.saveFirst') }}
          </p>
        </UiBox>
      </UiBox>

      <UiBox
        v-if="needed.length"
        :title="t('newStack.values')"
      >
        <StackValues
          ref="fields"
          v-model="values"
          :names="needed"
        />
      </UiBox>

      <div
        v-if="dirty"
        class="stack-files-bar"
      >
        <span>{{ t('editor.pending', { count: pending.length }) }}</span>
        <span class="stack-files-actions">
          <UiButton
            v-if="!fresh"
            variant="quiet"
            icon="history"
            :disabled="busy"
            @click="discardAll"
          >
            {{ t('editor.discardAll') }}
          </UiButton>
          <UiButton
            v-if="deployable"
            icon="refresh"
            :busy="busy"
            @click="save(true)"
          >
            {{ t('editor.saveDeploy') }}
          </UiButton>
          <UiButton
            variant="primary"
            icon="git"
            :busy="busy"
            @click="save()"
          >
            {{ t('editor.save') }}
          </UiButton>
        </span>
      </div>

      <UiDialog
        ref="newDialog"
        :title="t('editor.new.title')"
        @close="newDialog?.close()"
      >
        <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
        <form
          id="stack-files-new"
          @submit.prevent="addNew"
        >
          <UiTextField
            v-model="newPath"
            :label="t('editor.new.path')"
            :hint="t('editor.new.hint')"
            :error="newError || undefined"
            autocomplete="off"
            required
            wide
          />
        </form>
        <template #actions>
          <UiButton
            variant="quiet"
            @click="newDialog?.close()"
          >
            {{ t('common.cancel') }}
          </UiButton>
          <UiButton
            variant="primary"
            type="submit"
            form="stack-files-new"
          >
            {{ t('editor.new.add') }}
          </UiButton>
        </template>
      </UiDialog>
      <UiDialog
        v-if="fresh"
        ref="renameDialog"
        :title="t('newStack.rename.title')"
        @close="renameDialog?.close()"
      >
        <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
        <form
          id="stack-files-rename"
          @submit.prevent="rename"
        >
          <p>{{ t('newStack.rename.intro') }}</p>
          <UiNotice
            v-if="plannedFor"
            tone="warn"
          >
            {{ t('newStack.rename.planned', { stack: name }) }}
          </UiNotice>
          <UiTextField
            v-model="renameTo"
            :label="t('stackName.label')"
            :hint="t('stackName.hint')"
            :error="renameError || undefined"
            :disabled="renaming"
            autocomplete="off"
            spellcheck="false"
            required
            wide
          />
        </form>
        <template #actions>
          <UiButton
            variant="quiet"
            @click="renameDialog?.close()"
          >
            {{ t('common.cancel') }}
          </UiButton>
          <UiButton
            variant="primary"
            type="submit"
            form="stack-files-rename"
            :busy="renaming"
          >
            {{ t('newStack.rename.submit') }}
          </UiButton>
        </template>
      </UiDialog>
      <StackDeploy
        v-if="deployable && stack"
        ref="deployer"
        :host="host"
        :stack="name"
        :stacks-dir="stack.scan.stacks_dir"
      />
    </template>
  </section>
</template>

<style scoped>
.stack-files {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.stack-files-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--space-2);
}

.stack-files-note {
  margin: 0;
}

.stack-files-conflict {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.stack-files-conflict + .stack-files-conflict {
  margin-top: var(--space-4);
}

.stack-files-path {
  margin: 0;
  font-family: var(--font-mono);
  font-size: var(--text-md);
  overflow-wrap: anywhere;
}

.stack-files-lines {
  margin: 0;
  padding-left: var(--space-5);
}

.stack-files-error {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.stack-files-bar {
  position: sticky;
  bottom: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface);
}
</style>
