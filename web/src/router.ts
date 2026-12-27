import { createRouter, createWebHistory, type RouteLocationNormalized } from 'vue-router'
import { setHooks } from './api'
import { disconnect } from './events'
import { loadSession, session } from './session'
import { reloadFor } from './update'
import { problem } from './problem'

declare module 'vue-router' {
  interface RouteMeta {
    /** Reachable without a session: the login page. */
    public?: boolean
    /** Topics of the event stream this page needs besides nav (architecture 7.5). */
    topics?: string[]
  }
}

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', name: 'login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/', name: 'overview', component: () => import('./views/OverviewView.vue'), meta: { topics: ['hosts', 'findings', 'updates'] } },
    { path: '/sites/:site', name: 'site', component: () => import('./views/SiteView.vue'), meta: { topics: ['hosts', 'findings', 'updates'] } },
    { path: '/machines', name: 'machines', component: () => import('./views/MachinesView.vue'), meta: { topics: ['hosts'] } },
    { path: '/machines/:machine', name: 'machine', component: () => import('./views/MachineView.vue'), meta: { topics: ['hosts'] } },
    { path: '/hosts', name: 'hosts', component: () => import('./views/HostsView.vue'), meta: { topics: ['hosts', 'findings', 'updates'] } },
    { path: '/domains', name: 'domains', component: () => import('./views/DomainsView.vue'), meta: { topics: ['hosts'] } },
    {
      path: '/hosts/:host',
      component: () => import('./views/HostView.vue'),
      meta: { topics: ['hosts', 'findings', 'updates'] },
      children: [
        { path: '', name: 'host', component: () => import('./views/HostContainers.vue') },
        { path: 'stacks', name: 'host-stacks', component: () => import('./views/HostStacks.vue') },
        { path: 'volumes', name: 'host-volumes', component: () => import('./views/HostVolumes.vue') },
        { path: 'images', name: 'host-images', component: () => import('./views/HostImages.vue') },
        { path: 'networks', name: 'host-networks', component: () => import('./views/HostNetworks.vue') },
        { path: 'routes', name: 'host-routes', component: () => import('./views/HostRoutes.vue') },
        { path: 'domains', name: 'host-domains', component: () => import('./views/HostDomains.vue') },
        { path: 'graph', name: 'host-graph', component: () => import('./views/HostGraph.vue') },
        { path: 'ip-plan', name: 'host-ip-plan', component: () => import('./views/HostIPPlan.vue') },
        { path: 'metrics', name: 'host-metrics', component: () => import('./views/HostMetrics.vue') },
        { path: 'findings', name: 'host-findings', component: () => import('./views/HostFindings.vue') },
      ],
    },
    { path: '/hosts/:host/settings', name: 'host-settings', component: () => import('./views/HostSettingsView.vue'), meta: { topics: ['hosts'] } },
    {
      path: '/hosts/:host/containers/:container',
      name: 'container',
      component: () => import('./views/ContainerView.vue'),
      meta: { topics: ['hosts', 'updates', 'jobs'] },
    },
    {
      path: '/hosts/:host/stacks/:stack',
      name: 'stack',
      component: () => import('./views/StackView.vue'),
      meta: { topics: ['hosts'] },
    },
    {
      path: '/hosts/:host/stacks/:stack/files',
      name: 'stack-files',
      component: () => import('./views/StackFilesView.vue'),
      meta: { topics: ['hosts', 'repo'] },
    },
    { path: '/hosts/:host/new-stack', name: 'new-stack', component: () => import('./views/NewStackView.vue'), meta: { topics: ['hosts', 'repo'] } },
    {
      path: '/hosts/:host/new-stack/:stack',
      name: 'new-stack-files',
      component: () => import('./views/StackFilesView.vue'),
      meta: { topics: ['hosts', 'repo'] },
    },
    { path: '/jobs/:id', name: 'job', component: () => import('./views/JobView.vue'), meta: { topics: ['jobs'] } },
    { path: '/findings', name: 'findings', component: () => import('./views/FindingsView.vue'), meta: { topics: ['findings'] } },
    { path: '/tasks', name: 'tasks', component: () => import('./views/TasksView.vue'), meta: { topics: ['repo'] } },
    { path: '/tasks/new', name: 'task-new', component: () => import('./views/TaskEditView.vue'), meta: { topics: ['repo'] } },
    { path: '/tasks/:id', name: 'task', component: () => import('./views/TaskView.vue'), meta: { topics: ['repo'] } },
    { path: '/tasks/:id/edit', name: 'task-edit', component: () => import('./views/TaskEditView.vue'), meta: { topics: ['repo'] } },
    { path: '/updates', name: 'updates', component: () => import('./views/UpdatesView.vue'), meta: { topics: ['updates', 'hosts'] } },
    { path: '/updates/images', name: 'all-images', component: () => import('./views/AllImagesView.vue'), meta: { topics: ['updates', 'hosts'] } },
    { path: '/agents', name: 'agents', component: () => import('./views/AgentsView.vue'), meta: { topics: ['agents'] } },
    { path: '/agents/:name', name: 'agent', component: () => import('./views/AgentView.vue'), meta: { topics: ['agents'] } },
    { path: '/archive', name: 'archive', component: () => import('./views/ArchiveView.vue'), meta: { topics: ['repo'] } },
    { path: '/archive/:host/:name', name: 'archive-entry', component: () => import('./views/ArchiveEntryView.vue'), meta: { topics: ['repo'] } },
    { path: '/archive/:host/:name/files', name: 'archive-files', component: () => import('./views/StackFilesView.vue'), meta: { topics: ['repo'] } },
    { path: '/repo', name: 'repo', component: () => import('./views/RepoView.vue'), meta: { topics: ['repo', 'agents'] } },
    { path: '/tokens', name: 'tokens', component: () => import('./views/TokensView.vue') },
    { path: '/audit', name: 'audit', component: () => import('./views/AuditView.vue'), meta: { topics: ['audit'] } },
    { path: '/settings', name: 'settings', component: () => import('./views/SettingsView.vue') },
    { path: '/settings/ip-plan', name: 'settings-ip-plan', component: () => import('./views/IPPlanSettingsView.vue') },
    { path: '/settings/routes', name: 'settings-routes', component: () => import('./views/RouteSettingsView.vue') },
    { path: '/settings/thresholds', name: 'settings-thresholds', component: () => import('./views/ThresholdSettingsView.vue') },
    { path: '/settings/watch', name: 'settings-watch', component: () => import('./views/WatchSettingsView.vue') },
    { path: '/settings/encryption', name: 'settings-encryption', component: () => import('./views/EncryptionSettingsView.vue') },
    { path: '/settings/integrations', name: 'settings-integrations', component: () => import('./views/IntegrationSettingsView.vue') },
    { path: '/settings/registries', name: 'settings-registries', component: () => import('./views/RegistrySettingsView.vue') },
    { path: '/:rest(.*)*', name: 'not-found', component: () => import('./views/NotFoundView.vue') },
  ],
})

/**
 * safeNext accepts only a path of this site as the target after the login. Control
 * characters are refused too: browsers drop tabs and line breaks from a URL, so "/\t/x"
 * would become "//x".
 */
export function safeNext(next: unknown): string {
  return typeof next === 'string' &&
    next.startsWith('/') &&
    !next.startsWith('//') &&
    !next.includes('\\') &&
    ![...next].some((c) => c < ' ' || c === '\u007f')
    ? next
    : '/'
}

function loginFor(to: RouteLocationNormalized) {
  return { name: 'login', query: to.fullPath === '/' ? {} : { next: to.fullPath } }
}

let checked = false

router.beforeEach(async (to, from) => {
  if (from.matched.length > 0 && reloadFor(safeNext(to.fullPath))) {
    return false
  }
  if (!checked) {
    checked = true
    try {
      await loadSession()
    } catch (e) {
      problem.error = e
      return true
    }
  }
  if (to.meta.public) {
    return session.info ? safeNext(to.query.next) : true
  }
  return session.info ? true : loginFor(to)
})

setHooks({
  unauthorized: () => {
    session.info = null
    disconnect()
    const current = router.currentRoute.value
    if (!current.meta.public) {
      void router.push(loginFor(current))
    }
  },
})
