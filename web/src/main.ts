import { createApp } from 'vue'
import App from './App.vue'
import { i18n } from './i18n'
import { router } from './router'
import './design/fonts.css'
import './design/tokens.css'
import './design/base.css'
import './design/markdown.css'

const app = createApp(App)
app.use(i18n)
app.use(router)
await router.isReady()
app.mount('#app')

// Installable as an app (prompt 9). Only in a secure context, which the browser checks.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  void navigator.serviceWorker.register(serviceWorkerURL(), { scope: '/' })
}

// The CSP demands Trusted Types for script URLs (ui.Policy). The policy "rosdock-sw" lets
// exactly the service worker of rosdock through and nothing else.
function serviceWorkerURL(): string {
  const tt = (window as { trustedTypes?: TrustedTypes }).trustedTypes
  if (!tt) {
    return '/sw.js'
  }
  const policy = tt.createPolicy('rosdock-sw', {
    createScriptURL: (url: string) => {
      if (url !== '/sw.js') {
        throw new TypeError('rosdock-sw: only /sw.js')
      }
      return url
    },
  })
  // A TrustedScriptURL is accepted where the DOM types expect a string.
  return policy.createScriptURL('/sw.js') as string
}

interface TrustedTypes {
  createPolicy(name: string, rules: { createScriptURL: (url: string) => string }): { createScriptURL(url: string): unknown }
}
